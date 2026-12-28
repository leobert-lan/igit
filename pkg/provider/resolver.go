package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/leobert-lan/igit/pkg/gittransport"
	"github.com/leobert-lan/igit/pkg/vault"
)

// RemoteSpec 描述一次同步操作面向的目标远端（支持直连 URL 或 manifest 的 providerRef + remotePath）。
type RemoteSpec struct {
	Name         string       // 本地 git remote 别名，如 "origin" / "gitea" / "android"
	URL          string       // .git/config 当前 URL（可为空或含过期内网 IP）
	ProviderRef  string       // manifest 声明的逻辑平台引用（可选）
	ProviderType ProviderType // manifest 声明的平台类型提示（可选）
	RemotePath   string       // manifest 声明的规范相对仓库路径（可选，不含反代子路径）
	Protocol     string       // "" | "https" | "ssh"（可选，留空跟随本机 profile 或 URL）
	AndroidMeta  *AndroidMeta // 推送 AndroidGit 时的元数据（可选）
}

// AuthOverride 允许调用方为单次操作注入临时凭据或协议覆盖。
type AuthOverride struct {
	User          string
	Token         string
	SSHPassphrase string
	SSHKeyPath    string
	AuthMode      string // "" | "auto" | "pat" | "ssh"
}

// RemoteTransportConfig 是解析完毕、可直接交由 pkg/gittransport 执行的单次命令传输配置。
type RemoteTransportConfig struct {
	RemoteName       string
	CleanURL         string                   // 规范化干净 URL（不含密码，可用于校验/更新 .git/config 或 clone）
	EffectiveURL     string                   // 本次传输实际目标 URL（可能含临时协议改写或最新动态 IP）
	EffectiveIsHTTPS bool
	ProviderID       string                   // 无匹配配置（降级模式）时为空
	ProviderType     ProviderType             // 无匹配配置时为空
	Zone             TrustZone
	BypassProxy      bool
	AllowInsecureSSL bool
	Auth             gittransport.AuthContext // 已组装凭据、insteadOf、代理绕过、AndroidGit 六件套与脱敏表
}

// TransportResolver 供 Stratum L5 等常驻端注入的只读传输解析与探活接口：
// - 有本机配置时自动匹配 Provider、解封 Vault/SSH 缓存、拼装协议参数；
// - 没有任何本机配置时平滑降级为标准 SSH/HTTPS 直连，绝不强迫初始化保险库。
type TransportResolver interface {
	Resolve(ctx context.Context, spec RemoteSpec, forPush bool, override *AuthOverride) (*RemoteTransportConfig, error)
	ResolveCleanURL(spec RemoteSpec) (string, error)
	Probe(ctx context.Context, repoDir, gitExe string, spec RemoteSpec, expectedBranch string) (*gittransport.ProbeResult, error)
}

type defaultResolver struct {
	store    *ConfigStore
	vaultSes *vault.VaultSession
	sshCache *vault.SSHPassphraseCache
}

// NewResolver 创建标准 TransportResolver；store / vaultSes / sshCache 均允许为 nil（自动安全降级）。
func NewResolver(store *ConfigStore, vaultSes *vault.VaultSession, sshCache *vault.SSHPassphraseCache) TransportResolver {
	if vaultSes == nil {
		vaultSes = vault.NewVaultSession()
	}
	if sshCache == nil {
		sshCache = vault.NewSSHPassphraseCache()
	}
	return &defaultResolver{
		store:    store,
		vaultSes: vaultSes,
		sshCache: sshCache,
	}
}

func (r *defaultResolver) resolveProfile(snap *SharedConfig, spec RemoteSpec) (*ProviderProfile, bool) {
	if snap == nil {
		return nil, false
	}
	if spec.ProviderRef != "" || spec.ProviderType != "" {
		if p, ok := findProviderInSlice(snap.Providers, spec.ProviderRef, spec.ProviderType); ok {
			return p, true
		}
	}
	if spec.URL != "" {
		if p, ok := MatchProviderForRemoteURL(snap.Providers, spec.URL); ok {
			return p, true
		}
	}
	return nil, false
}

func (r *defaultResolver) ResolveCleanURL(spec RemoteSpec) (string, error) {
	var snap *SharedConfig
	if r.store != nil {
		snap = r.store.Snapshot()
	}
	if strings.TrimSpace(spec.RemotePath) != "" && (strings.TrimSpace(spec.ProviderRef) != "" || spec.ProviderType != "") {
		prof, ok := r.resolveProfile(snap, spec)
		if !ok {
			return "", fmt.Errorf("未在本机找到匹配的平台配置 (providerRef=%q, type=%q)", spec.ProviderRef, spec.ProviderType)
		}
		drv, err := ForType(prof.Type)
		if err != nil {
			return "", err
		}
		u, err := drv.ResolveManifestURL(*prof, spec.RemotePath, spec.Protocol)
		if err != nil {
			return "", err
		}
		return gittransport.StripURLCredentials(u), nil
	}
	if strings.TrimSpace(spec.URL) != "" {
		return gittransport.StripURLCredentials(strings.TrimSpace(spec.URL)), nil
	}
	return "", errors.New("缺少远端 URL 或 providerRef+remotePath")
}

func (r *defaultResolver) Resolve(_ context.Context, spec RemoteSpec, forPush bool, override *AuthOverride) (*RemoteTransportConfig, error) {
	snap := emptySharedConfig()
	if r.store != nil {
		snap = r.store.Snapshot()
	}
	prof, hasProf := r.resolveProfile(snap, spec)

	// 1. 计算 CleanURL 与原始 URL（支持 AndroidGit / Gitea 动态地址零脏改切换）
	origURL := strings.TrimSpace(spec.URL)
	cleanURL := ""
	if hasProf && strings.TrimSpace(spec.RemotePath) != "" {
		if drv, err := ForType(prof.Type); err == nil {
			if u, uerr := drv.ResolveManifestURL(*prof, spec.RemotePath, spec.Protocol); uerr == nil {
				cleanURL = gittransport.StripURLCredentials(u)
			}
		}
	}
	if cleanURL == "" {
		cleanURL = gittransport.StripURLCredentials(origURL)
	}
	if origURL == "" {
		origURL = cleanURL
	}
	if origURL == "" {
		return nil, &gittransport.TransportError{
			Kind:    gittransport.ErrKindOther,
			Remote:  spec.Name,
			Message: "缺少远端 URL 或 providerRef+remotePath",
		}
	}

	// 若 manifest+本机 profile 拼出的最新 CleanURL 与 .git/config 中记录的旧地址不同（如手机 IP 变更），通过 insteadOf 透明重定向
	workingURL := origURL
	rewriteToURL := ""
	if cleanURL != "" && cleanURL != origURL {
		rewriteToURL = cleanURL
		workingURL = cleanURL
	}

	urlUser, host, isHTTPS := gittransport.ParseRemoteURL(workingURL)

	// 2. 应用推拉协议偏好（override > provider > auto；AndroidGit 固定 HTTP(S)）
	authMode := GitAuthModeAuto
	if hasProf {
		authMode = prof.ResolvedGitAuthMode()
	}
	if override != nil && override.AuthMode != "" {
		if m := NormalizeGitAuthMode(override.AuthMode); m != "" {
			authMode = m
		}
	}

	effectiveIsHTTPS := isHTTPS
	baseURL := ""
	isAndroid := false
	if hasProf {
		baseURL = prof.BaseURL
		isAndroid = prof.Type == ProviderAndroidGit
	}
	if !isAndroid {
		if authMode == GitAuthModePAT && !isHTTPS {
			if u, ok := gittransport.RewriteRemoteURLProtocol(workingURL, "https", baseURL); ok && u != "" && u != workingURL {
				effectiveIsHTTPS = true
				rewriteToURL = u
				workingURL = u
			}
		} else if authMode == GitAuthModeSSH && isHTTPS {
			if rewritten, ok := rewriteHTTPSToSSHWithProfile(workingURL, prof); ok && rewritten != "" && rewritten != workingURL {
				effectiveIsHTTPS = false
				rewriteToURL = rewritten
				workingURL = rewritten
			}
		}
	}

	// 更新最终生效的 host
	if _, effHost, _ := gittransport.ParseRemoteURL(workingURL); effHost != "" {
		host = effHost
	}

	cfg := &RemoteTransportConfig{
		RemoteName:       spec.Name,
		CleanURL:         cleanURL,
		EffectiveURL:     workingURL,
		EffectiveIsHTTPS: effectiveIsHTTPS,
	}
	if hasProf {
		cfg.ProviderID = prof.ID
		cfg.ProviderType = prof.Type
		cfg.Zone = prof.Zone
		cfg.BypassProxy = prof.ShouldBypassProxy()
		cfg.AllowInsecureSSL = prof.AllowInsecureSSL
	}

	// 3. 严格按最终协议分流：HTTPS 走 Token/PAT，SSH 走 SSH Key，绝不串台
	if effectiveIsHTTPS {
		user := ""
		if isHTTPS && rewriteToURL == "" {
			user = urlUser
		}
		if user == "" {
			user = lookupMapFold(snap.HostUsers, host)
		}
		if user == "" && hasProf && prof.Username != "" {
			user = prof.Username
		}

		overrideHasToken := override != nil && strings.TrimSpace(override.Token) != ""
		token := ""
		if !overrideHasToken {
			// 先查 host 级旧版密文，再查匹配平台保险库密文
			if encHost := lookupMapFold(snap.HostTokens, host); encHost != "" {
				if dec, derr := r.openSecret(snap.Vault, encHost, spec.Name, workingURL, cfg.ProviderID); derr == nil {
					token = dec
				}
			}
			if token == "" && hasProf && strings.TrimSpace(prof.EncryptedToken) != "" {
				dec, derr := r.openSecret(snap.Vault, prof.EncryptedToken, spec.Name, workingURL, prof.ID)
				if derr != nil {
					return nil, derr
				}
				token = dec
			}
		}

		auth := gittransport.AuthContext{
			User:         user,
			Token:        token,
			RemoteURL:    origURL,
			RewriteToURL: rewriteToURL,
			ProbeAskPass: false,
		}
		if override != nil {
			if u := strings.TrimSpace(override.User); u != "" {
				auth.User = u
			}
			if tok := strings.TrimSpace(override.Token); tok != "" {
				auth.Token = tok
			}
		}

		if hasProf {
			if auth.User == "" && auth.Token != "" {
				switch prof.Type {
				case ProviderGitea:
					auth.User = "token"
				case ProviderGitHub:
					auth.User = "x-access-token"
				case ProviderGitee:
					auth.User = "oauth2"
				}
			}
			if drv, err := ForType(prof.Type); err == nil {
				var meta *AndroidMeta
				if prof.Type == ProviderAndroidGit && forPush {
					meta = resolveAndroidMeta(spec, prof)
				}
				profForAuth := *prof
				if auth.User != "" {
					profForAuth.Username = auth.User
				}
				cfgs, envMap, redacts := drv.BuildPushGitConfigs(profForAuth, auth.Token, meta)
				auth.ExtraGitConfigs = append(auth.ExtraGitConfigs, cfgs...)
				auth.Redactions = append(auth.Redactions, redacts...)
				if len(envMap) > 0 {
					auth.ExtraEnv = envMap
				}
			}
		}

		cfg.Auth = auth
		return cfg, nil
	}

	// SSH 分支：绝不因配置过 PAT 而触发保险库解锁
	auth := gittransport.AuthContext{
		RemoteURL:    origURL,
		RewriteToURL: rewriteToURL,
		ProbeAskPass: true,
	}
	if override != nil && override.SSHPassphrase != "" {
		auth.SSHPassphrase = override.SSHPassphrase
		auth.ProbeAskPass = false
	} else {
		pass, verr := r.lookupSSHPassphrase(snap, host, spec.Name, workingURL, cfg.ProviderID)
		if verr != nil {
			return nil, verr
		}
		if pass != "" {
			auth.SSHPassphrase = pass
			auth.ProbeAskPass = false
		}
	}
	cfg.Auth = auth
	return cfg, nil
}

func (r *defaultResolver) Probe(ctx context.Context, repoDir, gitExe string, spec RemoteSpec, expectedBranch string) (*gittransport.ProbeResult, error) {
	cfg, err := r.Resolve(ctx, spec, false, nil)
	if err != nil {
		return &gittransport.ProbeResult{Reachable: false, Message: err.Error()}, err
	}
	if cfg.ProviderType == ProviderAndroidGit {
		snap := emptySharedConfig()
		if r.store != nil {
			snap = r.store.Snapshot()
		}
		if prof, ok := r.resolveProfile(snap, spec); ok {
			rp := strings.TrimSpace(spec.RemotePath)
			if rp == "" {
				rp = extractAndroidRemotePath(cfg.CleanURL, prof.BaseURL)
			}
			drv := &AndroidGitDriver{}
			return drv.ProbeRepo(ctx, *prof, cfg.Auth.Token, rp, expectedBranch)
		}
	}

	target := cfg.EffectiveURL
	if strings.TrimSpace(repoDir) != "" && strings.TrimSpace(spec.Name) != "" && strings.TrimSpace(spec.URL) != "" {
		target = spec.Name
	}
	return gittransport.ProbeGitRemote(ctx, repoDir, gitExe, target, expectedBranch, cfg.Auth, cfg.EffectiveIsHTTPS)
}

func (r *defaultResolver) openSecret(hdr *vault.VaultHeader, cipher, remoteName, effURL, providerID string) (string, error) {
	plain, err := r.vaultSes.OpenSecret(hdr, cipher)
	if err == nil {
		return plain, nil
	}
	if errors.Is(err, vault.ErrVaultUninitialized) {
		return "", &gittransport.TransportError{
			Kind:         gittransport.ErrKindVaultLocked,
			Remote:       remoteName,
			EffectiveURL: effURL,
			ProviderID:   providerID,
			VaultCode:    "vault_uninitialized",
			Message:      err.Error(),
			Cause:        err,
		}
	}
	if errors.Is(err, vault.ErrVaultLocked) {
		return "", &gittransport.TransportError{
			Kind:         gittransport.ErrKindVaultLocked,
			Remote:       remoteName,
			EffectiveURL: effURL,
			ProviderID:   providerID,
			VaultCode:    "vault_locked",
			Message:      err.Error(),
			Cause:        err,
		}
	}
	return "", err
}

func (r *defaultResolver) lookupSSHPassphrase(snap *SharedConfig, host, remoteName, effURL, providerID string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return "", nil
	}
	if _, pass, ok := r.sshCache.LookupByHost(h); ok {
		return pass, nil
	}
	var cands []string
	addCand := func(k string) {
		k = vault.NormalizeSSHKeyID(k)
		if k == "" {
			return
		}
		for _, prev := range cands {
			if prev == k {
				return
			}
		}
		cands = append(cands, k)
	}
	addCand(r.sshCache.HostKey(h))
	addCand(lookupMapFold(snap.SSHHostKeys, h))
	addCand("host:" + h)

	for _, k := range cands {
		if pass, ok := r.sshCache.Get(k); ok {
			return pass, nil
		}
	}
	for _, k := range cands {
		cipher := strings.TrimSpace(snap.SSHPassphrases[k])
		if cipher == "" {
			continue
		}
		plain, err := r.openSecret(snap.Vault, cipher, remoteName, effURL, providerID)
		if err != nil {
			return "", err
		}
		if plain != "" {
			r.sshCache.Set(k, h, plain)
			return plain, nil
		}
	}
	return "", nil
}

func rewriteHTTPSToSSHWithProfile(rawURL string, prof *ProviderProfile) (string, bool) {
	if prof != nil && prof.Type == ProviderGitea && (prof.SSHPort > 0 || prof.SSHHost != "" || prof.SSHUser != "") {
		if u, err := url.Parse(rawURL); err == nil && u.Hostname() != "" {
			repoPath := strings.TrimLeft(u.Path, "/")
			if sp, serr := ParseGiteaServerPath(prof.BaseURL, prof.AllowInsecureSSL); serr == nil && sp.Suffix != "" {
				sub := strings.Trim(sp.Suffix, "/")
				if sub != "" && strings.HasPrefix(strings.ToLower(repoPath), strings.ToLower(sub)+"/") {
					repoPath = repoPath[len(sub)+1:]
				}
			}
			drv := &GiteaDriver{}
			if res, rerr := drv.ResolveManifestURL(*prof, repoPath, "ssh"); rerr == nil && res != "" {
				return res, true
			}
		}
	}
	baseURL := ""
	if prof != nil {
		baseURL = prof.BaseURL
	}
	return gittransport.RewriteRemoteURLProtocol(rawURL, "ssh", baseURL)
}

func resolveAndroidMeta(spec RemoteSpec, prof *ProviderProfile) *AndroidMeta {
	if spec.AndroidMeta != nil {
		cp := *spec.AndroidMeta
		if cp.TargetOrg == "" && spec.RemotePath != "" {
			if first, _ := SplitOwnerRepoPath(spec.RemotePath); first != "" {
				cp.TargetOrg = first
			}
		}
		if cp.Group == "" {
			cp.Group = cp.TargetOrg
		}
		if cp.TargetOrg == "" {
			cp.TargetOrg = cp.Group
		}
		return &cp
	}
	if spec.RemotePath == "" && prof.DefaultOwner == "" {
		return nil
	}
	org, repo := SplitOwnerRepoPath(spec.RemotePath)
	if org == "" {
		org = prof.DefaultOwner
	}
	if org == "" {
		org = ClassifyAndroidGroup("", repo)
	}
	return &AndroidMeta{
		Group:       org,
		TargetOrg:   org,
		DisplayName: repo,
	}
}

func extractAndroidRemotePath(cleanURL, baseURL string) string {
	cu := strings.TrimRight(strings.TrimSpace(cleanURL), "/")
	bu := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if bu != "" && strings.HasPrefix(strings.ToLower(cu), strings.ToLower(bu)+"/") {
		raw := cu[len(bu)+1:]
		if unesc, err := url.PathUnescape(raw); err == nil {
			return normalizeAndroidPath(unesc)
		}
		return normalizeAndroidPath(raw)
	}
	if u, err := url.Parse(cu); err == nil {
		return normalizeAndroidPath(u.Path)
	}
	return ""
}

func lookupMapFold(m map[string]string, key string) string {
	if m == nil || key == "" {
		return ""
	}
	if v := m[key]; v != "" {
		return v
	}
	return m[strings.ToLower(key)]
}
