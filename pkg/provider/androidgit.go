package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/leobert-lan/igit/pkg/gittransport"
)

// AndroidGitDriver 实现手机端 AndroidGit 摆渡网关驱动，严格对齐 AndroidGit 与 GitSyncer 规约。
type AndroidGitDriver struct{}

func (d *AndroidGitDriver) Type() ProviderType { return ProviderAndroidGit }

func (d *AndroidGitDriver) TokenGuide(baseURL string) TokenGuide {
	return TokenGuide{
		Title:      "AndroidGit 移动摆渡网关 (Basic Auth)",
		CreateURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		ScopesHint: "填写手机端 AndroidGit【系统设置】中的 Basic Auth 用户名与密码/令牌（如未开启鉴权可留空）",
		Notes:      "首次推送自动初始化裸仓，并自动注入 X-Git-* 元数据 Header、Preemptive Basic Auth、HTTP/1.1 稳定性参数与可选 syncer-meta 孤儿分支。",
	}
}

func (d *AndroidGitDriver) baseURL(profile ProviderProfile) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(profile.BaseURL), "/")
	if base == "" {
		return "", fmt.Errorf("AndroidGit 服务地址不能为空（例: http://192.0.2.20:8080）")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		base = "http://" + base
	}
	return base, nil
}

func (d *AndroidGitDriver) basicAuthHeader(username, token string) (headerVal string, b64 string) {
	if username == "" && token == "" {
		return "", ""
	}
	raw := username + ":" + token
	b64 = base64.StdEncoding.EncodeToString([]byte(raw))
	return "Basic " + b64, b64
}

func (d *AndroidGitDriver) authHeaders(profile ProviderProfile, token string) map[string]string {
	if auth, _ := d.basicAuthHeader(profile.Username, token); auth != "" {
		return map[string]string{"Authorization": auth}
	}
	return nil
}

func (d *AndroidGitDriver) httpOpts(profile ProviderProfile, timeout time.Duration) HTTPClientOptions {
	return HTTPClientOptions{
		Timeout:          timeout,
		BypassProxy:      profile.ShouldBypassProxy(),
		AllowInsecureSSL: profile.AllowInsecureSSL,
	}
}

func (d *AndroidGitDriver) Verify(ctx context.Context, profile ProviderProfile, token string) (*VerifyResult, error) {
	base, err := d.baseURL(profile)
	if err != nil {
		return &VerifyResult{OK: false, Message: err.Error()}, err
	}
	code, _, _, err := doJSONWithOpts(ctx, http.MethodGet, base+"/ping", d.authHeaders(profile, token), nil, d.httpOpts(profile, 4*time.Second))
	if err != nil {
		msg := fmt.Sprintf("无法连接 AndroidGit (%s): 请检查手机是否亮屏、服务已启动、IP 是否变化或开启了 AP 隔离 (%v)", base, err)
		return &VerifyResult{OK: false, Message: msg, BaseURL: base}, fmt.Errorf("%s", msg)
	}
	if code == http.StatusUnauthorized {
		msg := "AndroidGit 鉴权失败 (HTTP 401): 请核对 Basic Auth 用户名与密码/令牌"
		return &VerifyResult{OK: false, Message: msg, BaseURL: base}, fmt.Errorf("%s", msg)
	}
	if code == 507 {
		msg := "AndroidGit 设备剩余存储空间不足 (HTTP 507 Insufficient Storage)"
		return &VerifyResult{OK: false, Message: msg, BaseURL: base}, fmt.Errorf("%s", msg)
	}
	if code != http.StatusOK {
		msg := fmt.Sprintf("AndroidGit 响应异常 (HTTP %d)", code)
		return &VerifyResult{OK: false, Message: msg, BaseURL: base}, fmt.Errorf("%s", msg)
	}

	repoCount := 0
	if mCode, _, mBody, merr := doJSONWithOpts(ctx, http.MethodGet, base+"/api/v1/repos/metadata", d.authHeaders(profile, token), nil, d.httpOpts(profile, 5*time.Second)); merr == nil && mCode == http.StatusOK {
		var metaMap map[string]any
		if json.Unmarshal(mBody, &metaMap) == nil {
			repoCount = len(metaMap)
		}
	}
	msg := fmt.Sprintf("AndroidGit 在线 (%s · 现有 %d 个裸仓)", base, repoCount)
	return &VerifyResult{
		OK:        true,
		Username:  profile.Username,
		RepoCount: repoCount,
		Message:   msg,
		BaseURL:   base,
	}, nil
}

// ProbeRepo 使用轻量 /ping + /api/v1/repos/refs 探活 AndroidGit 仓库与分支最新 SHA（零 git 进程、支持未建仓识别）。
func (d *AndroidGitDriver) ProbeRepo(ctx context.Context, profile ProviderProfile, token, remotePath, expectedBranch string) (*gittransport.ProbeResult, error) {
	start := time.Now()
	base, err := d.baseURL(profile)
	if err != nil {
		return &gittransport.ProbeResult{}, &gittransport.TransportError{
			Kind:       gittransport.ErrKindOther,
			ProviderID: profile.ID,
			Message:    err.Error(),
			Cause:      err,
		}
	}

	// 1. /ping 快速探活
	pingCode, _, _, perr := doJSONWithOpts(ctx, http.MethodGet, base+"/ping", d.authHeaders(profile, token), nil, d.httpOpts(profile, 4*time.Second))
	if perr != nil {
		te := gittransport.ClassifyError(perr, perr.Error(), true)
		if te.Kind == gittransport.ErrKindOther {
			te.Kind = gittransport.ErrKindUnreachable
		}
		te.ProviderID = profile.ID
		te.EffectiveURL = base
		return &gittransport.ProbeResult{
			Reachable: false,
			LatencyMS: time.Since(start).Milliseconds(),
			Message:   te.Message,
		}, te
	}
	if pingCode == http.StatusUnauthorized || pingCode == http.StatusForbidden {
		te := &gittransport.TransportError{
			Kind:         gittransport.ErrKindAuthHTTPS,
			ProviderID:   profile.ID,
			EffectiveURL: base,
			HTTPStatus:   pingCode,
			Message:      fmt.Sprintf("AndroidGit 鉴权失败 (HTTP %d)", pingCode),
		}
		return &gittransport.ProbeResult{Reachable: true, LatencyMS: time.Since(start).Milliseconds(), Message: te.Message}, te
	}
	if pingCode == 507 {
		te := &gittransport.TransportError{
			Kind:         gittransport.ErrKindStorageFull507,
			ProviderID:   profile.ID,
			EffectiveURL: base,
			HTTPStatus:   507,
			Message:      "AndroidGit 手机存储空间不足 (HTTP 507)",
		}
		return &gittransport.ProbeResult{Reachable: true, LatencyMS: time.Since(start).Milliseconds(), Message: te.Message}, te
	}
	if pingCode != http.StatusOK {
		te := &gittransport.TransportError{
			Kind:         gittransport.ErrKindUnreachable,
			ProviderID:   profile.ID,
			EffectiveURL: base,
			HTTPStatus:   pingCode,
			Message:      fmt.Sprintf("AndroidGit /ping 响应异常 (HTTP %d)", pingCode),
		}
		return &gittransport.ProbeResult{Reachable: false, LatencyMS: time.Since(start).Milliseconds(), Message: te.Message}, te
	}

	// 2. /api/v1/repos/refs 查询目标仓存在性与分支 SHA
	normPath := normalizeAndroidPath(remotePath)
	res := &gittransport.ProbeResult{
		Reachable: true,
		LatencyMS: time.Since(start).Milliseconds(),
	}
	if normPath == "" {
		return res, nil
	}

	refsCode, _, refsBody, rerr := doJSONWithOpts(ctx, http.MethodGet, base+"/api/v1/repos/refs", d.authHeaders(profile, token), nil, d.httpOpts(profile, 5*time.Second))
	res.LatencyMS = time.Since(start).Milliseconds()
	if rerr != nil {
		te := gittransport.ClassifyError(rerr, rerr.Error(), true)
		te.ProviderID = profile.ID
		te.EffectiveURL = base
		return res, te
	}
	if refsCode == http.StatusUnauthorized || refsCode == http.StatusForbidden {
		te := &gittransport.TransportError{
			Kind:         gittransport.ErrKindAuthHTTPS,
			ProviderID:   profile.ID,
			EffectiveURL: base,
			HTTPStatus:   refsCode,
			Message:      fmt.Sprintf("AndroidGit 鉴权失败 (HTTP %d)", refsCode),
		}
		return res, te
	}
	if refsCode == 507 {
		te := &gittransport.TransportError{
			Kind:         gittransport.ErrKindStorageFull507,
			ProviderID:   profile.ID,
			EffectiveURL: base,
			HTTPStatus:   507,
			Message:      "AndroidGit 手机存储空间不足 (HTTP 507)",
		}
		return res, te
	}
	if refsCode != http.StatusOK {
		return res, nil
	}

	var refsMap map[string]struct {
		Heads map[string]string `json:"heads"`
		Tags  map[string]string `json:"tags"`
	}
	if err := json.Unmarshal(refsBody, &refsMap); err != nil {
		return res, nil
	}

	wantBranch := strings.TrimSpace(expectedBranch)
	for rawKey, entry := range refsMap {
		if !strings.EqualFold(normalizeAndroidPath(rawKey), normPath) {
			continue
		}
		res.RepoExists = true
		if wantBranch != "" {
			for bName, sha := range entry.Heads {
				cleanB := strings.TrimPrefix(strings.TrimSpace(bName), "refs/heads/")
				if cleanB == wantBranch && strings.TrimSpace(sha) != "" {
					res.BranchExists = true
					res.RemoteHeadSHA = strings.TrimSpace(sha)
					break
				}
			}
		} else {
			for _, sha := range entry.Heads {
				if strings.TrimSpace(sha) != "" {
					res.BranchExists = true
					res.RemoteHeadSHA = strings.TrimSpace(sha)
					break
				}
			}
		}
		break
	}
	return res, nil
}

// ClassifyAndroidGroup 对齐 AndroidGit repo_classifier_rules.json 默认规则，用于未指定分组时的自动建议。
func ClassifyAndroidGroup(namespace, repoName string) string {
	full := strings.ToLower(namespace + "/" + repoName)
	rules := []struct {
		group    string
		keywords []string
	}{
		{"firmware", []string{"embedded", "firmware", "mcu", "bsp", "嵌软", "嵌入式", "fpga", "driver", "rtos", "stm32", "arm", "soc", "hal", "uboot", "kernel", "hw_sw", "can_driver", "motor"}},
		{"algorithm", []string{"algo", "algorithm", "算法", "ai", "model", "cv", "nlp", "deeplearning", "nn", "torch", "tensor", "yolo", "inference", "matlab", "perception", "planning", "fusion"}},
		{"software", []string{"software", "sw", "软件", "app", "web", "service", "backend", "frontend", "server", "client", "api", "gui", "ui", "sys", "cloud", "lib", "util", "tool", "sdk"}},
	}
	for _, r := range rules {
		for _, kw := range r.keywords {
			if strings.Contains(full, kw) {
				return r.group
			}
		}
	}
	return "other"
}

// ApplyMaskRules 按确定性最长 key 优先对文本执行可选脱敏掩码代换（默认空规则不改动任何字符）。
func ApplyMaskRules(text string, rules map[string]string) string {
	if text == "" || len(rules) == 0 {
		return text
	}
	keys := make([]string, 0, len(rules))
	for k := range rules {
		if strings.TrimSpace(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	out := text
	for _, k := range keys {
		out = strings.ReplaceAll(out, k, rules[k])
	}
	return out
}

// FormatAndroidRepoPath 生成符合 AndroidGit 规约的相对裸仓路径（如 software/my-repo.git 或 algorithm/root__sub__repo.git）。
func FormatAndroidRepoPath(namespace, repoName, targetOrg string, maskRules map[string]string) string {
	cleanName := sanitizeRepoSlug(repoName)
	cleanNS := strings.Trim(strings.ReplaceAll(strings.TrimSpace(namespace), "\\", "/"), "/")
	cleanOrg := strings.Trim(strings.ReplaceAll(strings.TrimSpace(targetOrg), "\\", "/"), "/")

	var slugParts []string
	if cleanNS != "" {
		for _, seg := range strings.Split(cleanNS, "/") {
			if s := strings.TrimSpace(seg); s != "" {
				slugParts = append(slugParts, ApplyMaskRules(s, maskRules))
			}
		}
	}
	if cleanName != "" {
		slugParts = append(slugParts, ApplyMaskRules(cleanName, maskRules))
	}
	slug := strings.Join(slugParts, "__")
	if slug == "" {
		slug = "repo"
	}
	if !strings.HasSuffix(slug, ".git") {
		slug += ".git"
	}
	if cleanOrg != "" {
		return cleanOrg + "/" + slug
	}
	return slug
}

func normalizeAndroidPath(p string) string {
	return NormalizeRemotePath(p)
}

func androidSlugLeaf(p string) string {
	clean := normalizeAndroidPath(p)
	if idx := strings.LastIndex(clean, "/"); idx >= 0 {
		clean = clean[idx+1:]
	}
	return strings.ToLower(clean)
}

func (d *AndroidGitDriver) ListOwners(ctx context.Context, profile ProviderProfile, token string) ([]OwnerOption, error) {
	var out []OwnerOption
	seen := map[string]bool{}
	add := func(name, label string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			return
		}
		seen[strings.ToLower(name)] = true
		out = append(out, OwnerOption{Name: name, Kind: "group", Label: label})
	}

	if profile.DefaultOwner != "" {
		add(profile.DefaultOwner, profile.DefaultOwner+" (默认目标组织)")
	}
	if base, err := d.baseURL(profile); err == nil {
		code, _, body, derr := doJSONWithOpts(ctx, http.MethodGet, base+"/api/v1/repos/metadata", d.authHeaders(profile, token), nil, d.httpOpts(profile, 5*time.Second))
		if derr == nil && code == http.StatusOK {
			var metaMap map[string]struct {
				Group     string `json:"group"`
				TargetOrg string `json:"targetOrg"`
			}
			if json.Unmarshal(body, &metaMap) == nil {
				orgs := map[string]int{}
				for _, m := range metaMap {
					org := strings.TrimSpace(m.TargetOrg)
					if org == "" {
						org = strings.TrimSpace(m.Group)
					}
					if org != "" {
						orgs[org]++
					}
				}
				keys := make([]string, 0, len(orgs))
				for k := range orgs {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					add(k, fmt.Sprintf("%s (手机现有 %d 仓)", k, orgs[k]))
				}
			}
		}
	}
	for _, std := range []string{"software", "algorithm", "firmware", "other"} {
		add(std, std+" (标准分类)")
	}
	return out, nil
}

func (d *AndroidGitDriver) resolveTargetOrg(profile ProviderProfile, req CreateRepoRequest) string {
	for _, cand := range []string{req.TargetOrg, req.Owner, req.Group, profile.DefaultOwner} {
		if s := strings.TrimSpace(cand); s != "" {
			return s
		}
	}
	return ClassifyAndroidGroup(req.Namespace, req.Name)
}

func (d *AndroidGitDriver) CheckRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*RemoteRepoCheck, error) {
	base, err := d.baseURL(profile)
	if err != nil {
		return nil, err
	}
	targetOrg := d.resolveTargetOrg(profile, req)
	canonical := FormatAndroidRepoPath(req.Namespace, req.Name, targetOrg, profile.MaskRules)
	wantSlug := androidSlugLeaf(canonical)

	code, _, body, err := doJSONWithOpts(ctx, http.MethodGet, base+"/api/v1/repos/refs", d.authHeaders(profile, token), nil, d.httpOpts(profile, 6*time.Second))
	if err != nil {
		return nil, fmt.Errorf("探测 AndroidGit 仓库清单失败: %w", err)
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return nil, fmt.Errorf("AndroidGit 鉴权失败 (HTTP %d)", code)
	}
	if code == 507 {
		return nil, fmt.Errorf("AndroidGit 存储空间不足 (HTTP 507)")
	}
	if code != http.StatusOK {
		return &RemoteRepoCheck{Exists: false, RemotePath: canonical}, nil
	}

	var refsMap map[string]struct {
		Heads map[string]string `json:"heads"`
		Tags  map[string]string `json:"tags"`
	}
	if err := json.Unmarshal(body, &refsMap); err != nil {
		return &RemoteRepoCheck{Exists: false, RemotePath: canonical}, nil
	}

	keys := make([]string, 0, len(refsMap))
	for k := range refsMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var slugMatch string
	for _, rawKey := range keys {
		norm := normalizeAndroidPath(rawKey)
		if strings.EqualFold(norm, canonical) {
			return &RemoteRepoCheck{
				Exists:     true,
				CloneURL:   buildAndroidCleanURL(base, norm),
				RemotePath: norm,
				Message:    fmt.Sprintf("AndroidGit 已存在路径 %s", norm),
			}, nil
		}
		if slugMatch == "" && androidSlugLeaf(norm) == wantSlug {
			slugMatch = norm
		}
	}
	if slugMatch != "" {
		return &RemoteRepoCheck{
			Exists:        true,
			CloneURL:      buildAndroidCleanURL(base, slugMatch),
			RemotePath:    slugMatch,
			MatchedBySlug: true,
			Message:       fmt.Sprintf("AndroidGit 在其它分组下已存在同名仓 %s（新目标路径为 %s）", slugMatch, canonical),
		}, nil
	}
	return &RemoteRepoCheck{
		Exists:     false,
		CloneURL:   buildAndroidCleanURL(base, canonical),
		RemotePath: canonical,
	}, nil
}

func (d *AndroidGitDriver) CreateRepo(_ context.Context, profile ProviderProfile, _ string, req CreateRepoRequest) (*CreatedRepo, error) {
	base, err := d.baseURL(profile)
	if err != nil {
		return nil, err
	}
	repoName := sanitizeRepoSlug(req.Name)
	if repoName == "" {
		return nil, fmt.Errorf("仓库名不能为空")
	}
	targetOrg := d.resolveTargetOrg(profile, req)
	remotePath := FormatAndroidRepoPath(req.Namespace, repoName, targetOrg, profile.MaskRules)
	cleanURL := buildAndroidCleanURL(base, remotePath)
	return &CreatedRepo{
		Owner:       targetOrg,
		Name:        repoName,
		CloneURL:    cleanURL,
		WebURL:      base,
		RemotePath:  remotePath,
		AutoCreated: true,
	}, nil
}

func buildAndroidCleanURL(base, remotePath string) string {
	segs := strings.Split(strings.Trim(remotePath, "/"), "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.TrimRight(base, "/") + "/" + strings.Join(segs, "/")
}

func (d *AndroidGitDriver) BuildRemoteURL(profile ProviderProfile, req CreateRepoRequest) string {
	base, err := d.baseURL(profile)
	if err != nil {
		return ""
	}
	targetOrg := d.resolveTargetOrg(profile, req)
	remotePath := FormatAndroidRepoPath(req.Namespace, req.Name, targetOrg, profile.MaskRules)
	return buildAndroidCleanURL(base, remotePath)
}

// ResolveManifestURL 离线无歧义拼装 AndroidGit 干净 URL（忽略 protocol，恒为 HTTP(S)）。
func (d *AndroidGitDriver) ResolveManifestURL(profile ProviderProfile, remotePath, _ string) (string, error) {
	base, err := d.baseURL(profile)
	if err != nil {
		return "", err
	}
	norm := normalizeAndroidPath(remotePath)
	if norm == "" {
		return "", fmt.Errorf("AndroidGit remotePath 不能为空")
	}
	return buildAndroidCleanURL(base, norm), nil
}

// BuildPushGitConfigs 构造推送/拉取 AndroidGit 所需的 Preemptive Basic Auth、代理绕过、X-Git-* 元数据与 HTTP/1.1 稳定性参数。
func (d *AndroidGitDriver) BuildPushGitConfigs(profile ProviderProfile, token string, meta *AndroidMeta) ([]string, map[string]string, []string) {
	var cfgs []string
	var env map[string]string
	var redactions []string

	if profile.ShouldBypassProxy() {
		if base, err := d.baseURL(profile); err == nil {
			if u, uerr := url.Parse(base); uerr == nil && u.Hostname() != "" {
				origin := u.Scheme + "://" + u.Host
				cfgs = append(cfgs, "-c", fmt.Sprintf("http.%s.proxy=", origin))
				env = map[string]string{
					"NO_PROXY": u.Hostname(),
					"no_proxy": u.Hostname(),
				}
			}
		}
	}

	if profile.AllowInsecureSSL {
		if base, err := d.baseURL(profile); err == nil {
			if u, uerr := url.Parse(base); uerr == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" {
				origin := strings.ToLower(u.Scheme) + "://" + u.Host
				cfgs = append(cfgs, "-c", fmt.Sprintf("http.%s.sslVerify=false", origin))
			}
		}
	}

	if authVal, b64 := d.basicAuthHeader(profile.Username, token); authVal != "" {
		cfgs = append(cfgs, "-c", "http.extraHeader=Authorization: "+authVal)
		redactions = append(redactions, b64, authVal)
	}

	if meta != nil {
		if ns := cleanHeaderValue(meta.Namespace); ns != "" {
			cfgs = append(cfgs, "-c", "http.extraHeader=X-Git-Namespace: "+ns)
		}
		grp := cleanHeaderValue(meta.Group)
		org := cleanHeaderValue(meta.TargetOrg)
		if grp == "" && org != "" {
			grp = org
		}
		if org == "" && grp != "" {
			org = grp
		}
		if grp != "" {
			cfgs = append(cfgs, "-c", "http.extraHeader=X-Git-Group: "+grp)
		}
		if org != "" {
			cfgs = append(cfgs, "-c", "http.extraHeader=X-Git-Target-Org: "+org)
		}
		if dn := cleanHeaderValue(meta.DisplayName); dn != "" {
			cfgs = append(cfgs, "-c", "http.extraHeader=X-Git-Display-Name: "+dn)
		}
		if desc := cleanHeaderValue(meta.Description); desc != "" {
			cfgs = append(cfgs, "-c", "http.extraHeader=X-Git-Description: "+desc)
		}
	}

	cfgs = append(cfgs,
		"-c", "http.version=HTTP/1.1",
		"-c", "http.extraHeader=Expect:",
		"-c", "http.postBuffer=16777216",
		"-c", "http.lowSpeedLimit=0",
		"-c", "http.lowSpeedTime=999999",
		"-c", "pack.threads=4",
	)
	return cfgs, env, redactions
}

func (d *AndroidGitDriver) ClassifyError(err error, output string) error {
	if err == nil {
		return nil
	}
	low := strings.ToLower(output + " " + err.Error())
	switch {
	case strings.Contains(low, "507") || strings.Contains(low, "insufficient storage"):
		return fmt.Errorf("AndroidGit 手机存储空间不足 (HTTP 507)，请在手机端清理无用仓库或释放存储后重试: %w", err)
	case strings.Contains(low, "401") || strings.Contains(low, "unauthorized") || strings.Contains(low, "authentication failed"):
		return fmt.Errorf("AndroidGit Basic Auth 鉴权失败 (HTTP 401)，请检查平台设置中的用户名与密码: %w", err)
	case strings.Contains(low, "timed out") || strings.Contains(low, "could not connect") || strings.Contains(low, "connection reset"):
		return fmt.Errorf("AndroidGit 连接中断或超时（手机可能息屏休眠、Wi-Fi 断开或 IP 已变更）: %w", err)
	case strings.Contains(low, "unexpected disconnect") || strings.Contains(low, "sideband packet") || strings.Contains(low, "remote end hung up"):
		return fmt.Errorf("AndroidGit 传输意外中断（建议保持手机亮屏并开启传输保活锁后重试）: %w", err)
	default:
		return err
	}
}
