package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// GiteaDriver 实现自托管 Gitea（含 Nginx 子路径反代、代理绕过、自签名证书、REQUIRE_SIGNIN_VIEW、非标 SSH 端口与账号密码换 PAT）驱动。
type GiteaDriver struct{}

// GiteaServerPath 规范化解析自建 Gitea 服务地址。
type GiteaServerPath struct {
	Scheme           string // "http" | "https"
	Host             string // 小写主机名
	Port             string // 非默认端口，如 "3000" / "8080"；默认 80/443 为空
	Suffix           string // 规范化子路径，如 "" 或 "/gitea"
	AllowInsecureSSL bool
}

// ParseGiteaServerPath 解析并规范化 Gitea 服务地址，支持子路径（/gitea）、自动去除末尾 /api/v1 与默认端口。
func ParseGiteaServerPath(rawURL string, allowInsecureSSL bool) (GiteaServerPath, error) {
	cleaned := strings.TrimSpace(rawURL)
	if cleaned == "" {
		return GiteaServerPath{}, fmt.Errorf("Gitea 服务地址 (base_url) 不能为空（例: http://192.0.2.10/gitea）")
	}
	if !strings.HasPrefix(strings.ToLower(cleaned), "http://") && !strings.HasPrefix(strings.ToLower(cleaned), "https://") {
		cleaned = "http://" + cleaned
	}
	u, err := url.Parse(cleaned)
	if err != nil || u.Hostname() == "" {
		return GiteaServerPath{}, fmt.Errorf("Gitea 服务地址无效: %s", rawURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return GiteaServerPath{}, fmt.Errorf("不支持的协议 %s，仅支持 http 或 https", scheme)
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	path := strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(strings.ToLower(path), "/api/v1") {
		path = strings.TrimRight(path[:len(path)-len("/api/v1")], "/")
	}
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return GiteaServerPath{
		Scheme:           scheme,
		Host:             host,
		Port:             port,
		Suffix:           path,
		AllowInsecureSSL: allowInsecureSSL,
	}, nil
}

func (s GiteaServerPath) hostWithPort() string {
	h := s.Host
	if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") {
		h = "[" + h + "]"
	}
	if s.Port != "" {
		return h + ":" + s.Port
	}
	return h
}

// OriginURL 返回不含子路径的源站地址（如 http://192.0.2.10 或 http://192.0.2.10:8080），供 git http.<origin>.proxy= 使用。
func (s GiteaServerPath) OriginURL() string {
	return s.Scheme + "://" + s.hostWithPort()
}

// BaseURL 返回含反代子路径的完整根地址（如 http://192.0.2.10/gitea）。
func (s GiteaServerPath) BaseURL() string {
	return s.OriginURL() + s.Suffix
}

// APIBaseURL 返回 Gitea v1 REST API 前缀（如 http://192.0.2.10/gitea/api/v1）。
func (s GiteaServerPath) APIBaseURL() string {
	return s.BaseURL() + "/api/v1"
}

func (s GiteaServerPath) effectivePort() string {
	if s.Port != "" {
		return s.Port
	}
	if s.Scheme == "https" {
		return "443"
	}
	return "80"
}

// MatchesHTTPURL 判断一个 HTTP(S) URL 是否与用户配置的外部反代端点（scheme/host/port/subpath）一致。
func (s GiteaServerPath) MatchesHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	rScheme := strings.ToLower(u.Scheme)
	if rScheme != "http" && rScheme != "https" {
		return false
	}
	if !strings.EqualFold(u.Hostname(), s.Host) {
		return false
	}
	rPort := u.Port()
	if rPort == "" {
		if rScheme == "https" {
			rPort = "443"
		} else {
			rPort = "80"
		}
	}
	if rScheme != s.Scheme || rPort != s.effectivePort() {
		return false
	}
	if s.Suffix != "" {
		p := u.Path
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if !strings.HasPrefix(strings.ToLower(p), strings.ToLower(s.Suffix)+"/") {
			return false
		}
	}
	return true
}

// ResolveCloneURL 将 Gitea 服务端返回的 clone_url 对齐至用户配置的外部 Nginx 反代地址。
func (s GiteaServerPath) ResolveCloneURL(serverCloneURL, owner, repoName string) string {
	raw := strings.TrimSpace(serverCloneURL)
	if raw != "" {
		if !strings.HasPrefix(strings.ToLower(raw), "http://") && !strings.HasPrefix(strings.ToLower(raw), "https://") {
			return raw
		}
		if s.MatchesHTTPURL(raw) {
			return raw
		}
	}
	o := strings.TrimSpace(owner)
	n := sanitizeRepoSlug(repoName)
	if o != "" && n != "" {
		return fmt.Sprintf("%s/%s/%s.git", s.BaseURL(), o, n)
	}
	return raw
}

// ResolveHTMLURL 将 Gitea 服务端返回的 html_url 对齐至用户配置的外部访问地址。
func (s GiteaServerPath) ResolveHTMLURL(serverHTMLURL, owner, repoName string) string {
	raw := strings.TrimSpace(serverHTMLURL)
	if raw != "" && s.MatchesHTTPURL(raw) {
		return raw
	}
	o := strings.TrimSpace(owner)
	n := sanitizeRepoSlug(repoName)
	if o != "" && n != "" {
		return fmt.Sprintf("%s/%s/%s", s.BaseURL(), o, n)
	}
	return raw
}

// ResolveSSHURL 对齐 Gitea 的 SSH 克隆地址：保留自定义 SSH 端口（如 :2222），并将主机名对齐至用户配置的 host。
func (s GiteaServerPath) ResolveSSHURL(serverSSHURL, owner, repoName string) string {
	return s.ResolveSSHURLWithProfile(ProviderProfile{}, serverSSHURL, owner, repoName)
}

// ResolveSSHURLWithProfile 结合 ProviderProfile 的 ssh_host / ssh_port / ssh_user 对齐或离线拼装 Gitea SSH URL。
func (s GiteaServerPath) ResolveSSHURLWithProfile(profile ProviderProfile, serverSSHURL, owner, repoName string) string {
	targetHost := strings.TrimSpace(profile.SSHHost)
	if targetHost == "" {
		targetHost = s.Host
	}
	raw := strings.TrimSpace(serverSSHURL)
	if strings.HasPrefix(strings.ToLower(raw), "ssh://") {
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			userPart := profile.ResolvedSSHUser()
			if u.User != nil && u.User.Username() != "" && strings.TrimSpace(profile.SSHUser) == "" {
				userPart = u.User.Username()
			}
			hostPart := targetHost
			if strings.Contains(hostPart, ":") && !strings.HasPrefix(hostPart, "[") {
				hostPart = "[" + hostPart + "]"
			}
			port := u.Port()
			if profile.SSHPort > 0 {
				if profile.SSHPort == 22 {
					port = ""
				} else {
					port = fmt.Sprintf("%d", profile.SSHPort)
				}
			}
			if port != "" && port != "22" {
				hostPart += ":" + port
			}
			p := u.Path
			if !strings.HasPrefix(p, "/") {
				p = "/" + p
			}
			return fmt.Sprintf("ssh://%s@%s%s", userPart, hostPart, p)
		}
	}
	if raw != "" && strings.Contains(raw, "@") && strings.Contains(raw, ":") && !strings.Contains(raw, "://") {
		at := strings.Index(raw, "@")
		colon := strings.Index(raw[at+1:], ":")
		if colon > 0 {
			userPart := raw[:at]
			if strings.TrimSpace(profile.SSHUser) != "" {
				userPart = strings.TrimSpace(profile.SSHUser)
			}
			pathPart := raw[at+1+colon+1:]
			return formatSSHURL(userPart, targetHost, profile.SSHPort, pathPart)
		}
	}
	o := strings.TrimSpace(owner)
	n := sanitizeRepoSlug(repoName)
	if o != "" && n != "" {
		return formatSSHURL(profile.ResolvedSSHUser(), targetHost, profile.SSHPort, o+"/"+n+".git")
	}
	return raw
}

// GiteaOTPRequiredError 标识 Gitea 账号启用了 2FA，需要输入 OTP 动态验证码。
type GiteaOTPRequiredError struct {
	Message string
}

func (e *GiteaOTPRequiredError) Error() string { return e.Message }

// MintedGiteaToken 描述通过账号密码一次性换取的 Gitea PAT 结果（密码绝不保留）。
type MintedGiteaToken struct {
	Token         string `json:"-"`
	TokenName     string `json:"token_name"`
	TokenLast8    string `json:"token_last_eight,omitempty"`
	Username      string `json:"username"`
	DisplayName   string `json:"display_name,omitempty"`
	ServerVersion string `json:"server_version,omitempty"`
	Message       string `json:"message"`
}

func (d *GiteaDriver) Type() ProviderType { return ProviderGitea }

func (d *GiteaDriver) TokenGuide(baseURL string) TokenGuide {
	createURL := ""
	if sp, err := ParseGiteaServerPath(baseURL, false); err == nil {
		createURL = sp.BaseURL() + "/user/settings/applications"
	}
	return TokenGuide{
		Title:      "Gitea 访问令牌 (Access Token / 账号密码换取)",
		CreateURL:  createURL,
		ScopesHint: "勾选 write:repository、write:organization（如需自动建私有组织）与 read:user",
		Notes:      "支持 Nginx 反向代理子路径（如 http://192.0.2.10/gitea）、自定义端口与自签名 HTTPS；也可直接用账号密码一次性签发 PAT。",
	}
}

func (d *GiteaDriver) serverPath(profile ProviderProfile) (GiteaServerPath, error) {
	return ParseGiteaServerPath(profile.BaseURL, profile.AllowInsecureSSL)
}

func (d *GiteaDriver) httpOpts(profile ProviderProfile, timeout time.Duration) HTTPClientOptions {
	return HTTPClientOptions{
		Timeout:          timeout,
		BypassProxy:      profile.ShouldBypassProxy(),
		AllowInsecureSSL: profile.AllowInsecureSSL,
	}
}

func (d *GiteaDriver) authHeaders(token string) map[string]string {
	t := strings.TrimSpace(token)
	if t == "" {
		return nil
	}
	authVal := t
	if !strings.HasPrefix(t, "token ") && !strings.HasPrefix(t, "Bearer ") {
		authVal = "token " + t
	}
	return map[string]string{
		"Authorization": authVal,
		"Accept":        "application/json",
	}
}

func extractGiteaError(code int, body []byte, sp GiteaServerPath) string {
	trimmed := strings.TrimSpace(string(body))
	var errObj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &errObj) == nil && strings.TrimSpace(errObj.Message) != "" {
		return strings.TrimSpace(errObj.Message)
	}
	low := strings.ToLower(trimmed)
	if strings.Contains(low, "<html") || strings.Contains(low, "nginx") {
		if code == http.StatusNotFound {
			if sp.Suffix == "" {
				return fmt.Sprintf("Nginx 返回 404，如 Gitea 部署在反向代理子路径下请填写完整路径（例: %s/gitea）", sp.OriginURL())
			}
			return fmt.Sprintf("Nginx 返回 404，请核对反代子路径 %s 是否正确", sp.BaseURL())
		}
		if code == http.StatusBadGateway || code == http.StatusServiceUnavailable {
			return fmt.Sprintf("反代网关返回 HTTP %d，请检查 Gitea 容器/服务是否正在运行", code)
		}
	}
	if trimmed != "" {
		return snippet(body)
	}
	return fmt.Sprintf("HTTP %d", code)
}

func (d *GiteaDriver) Verify(ctx context.Context, profile ProviderProfile, token string) (*VerifyResult, error) {
	sp, err := d.serverPath(profile)
	if err != nil {
		return &VerifyResult{OK: false, Message: err.Error()}, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return &VerifyResult{OK: false, Message: "未配置 Gitea Access Token"}, fmt.Errorf("未配置 Gitea Access Token")
	}

	opts := d.httpOpts(profile, 8*time.Second)
	hdrs := d.authHeaders(token)

	code, _, body, err := doJSONWithOpts(ctx, http.MethodGet, sp.APIBaseURL()+"/user", hdrs, nil, opts)
	if err != nil {
		return &VerifyResult{OK: false, Message: fmt.Sprintf("无法连接 Gitea (%s): %v", sp.BaseURL(), err), BaseURL: sp.BaseURL()}, err
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		msg := fmt.Sprintf("Gitea Token 无效或权限不足 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
		return &VerifyResult{OK: false, Message: msg, BaseURL: sp.BaseURL()}, fmt.Errorf("%s", msg)
	}
	if code != http.StatusOK {
		msg := fmt.Sprintf("Gitea API 响应异常 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
		return &VerifyResult{OK: false, Message: msg, BaseURL: sp.BaseURL()}, fmt.Errorf("%s", msg)
	}
	var u struct {
		Login    string `json:"login"`
		Username string `json:"username"`
		FullName string `json:"full_name"`
	}
	_ = json.Unmarshal(body, &u)
	login := u.Login
	if login == "" {
		login = u.Username
	}

	// 开启 REQUIRE_SIGNIN_VIEW 的实例要求 /api/v1/version 也携带 Token
	version := ""
	vOpts := d.httpOpts(profile, 4*time.Second)
	if vCode, _, vBody, verr := doJSONWithOpts(ctx, http.MethodGet, sp.APIBaseURL()+"/version", hdrs, nil, vOpts); verr == nil && vCode == http.StatusOK {
		var vr struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(vBody, &vr) == nil {
			version = vr.Version
		}
	}

	msg := fmt.Sprintf("Gitea 认证成功 (%s)", login)
	if version != "" {
		msg += " · v" + version
	}
	return &VerifyResult{
		OK:            true,
		Username:      login,
		DisplayName:   u.FullName,
		ServerVersion: version,
		Message:       msg,
		BaseURL:       sp.BaseURL(),
	}, nil
}

// MintAccessToken 使用 Gitea 账号密码（及可选 2FA OTP）一次性调用 /api/v1/users/{user}/tokens 签发 PAT，密码不落盘。
func (d *GiteaDriver) MintAccessToken(ctx context.Context, profile ProviderProfile, username, password, otp, tokenName string) (*MintedGiteaToken, error) {
	sp, err := d.serverPath(profile)
	if err != nil {
		return nil, err
	}
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, fmt.Errorf("请输入 Gitea 用户名与密码")
	}
	tokenName = strings.TrimSpace(tokenName)
	if tokenName == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "local"
		}
		tokenName = fmt.Sprintf("igit-%s-%s", host, time.Now().Format("20060102-150405"))
	}

	basicVal := "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))
	hdrs := map[string]string{
		"Authorization": basicVal,
		"Accept":        "application/json",
	}
	if strings.TrimSpace(otp) != "" {
		hdrs["X-Gitea-OTP"] = strings.TrimSpace(otp)
	}

	opts := d.httpOpts(profile, 15*time.Second)
	postURL := fmt.Sprintf("%s/users/%s/tokens", sp.APIBaseURL(), url.PathEscape(username))
	scopes := []string{"write:repository", "write:organization", "write:user"}

	callMint := func(withScopes bool) (int, http.Header, []byte, error) {
		payload := map[string]any{"name": tokenName}
		if withScopes {
			payload["scopes"] = scopes
		}
		return doJSONWithOpts(ctx, http.MethodPost, postURL, hdrs, payload, opts)
	}

	code, respHdrs, body, err := callMint(true)
	if err != nil {
		return nil, fmt.Errorf("连接 Gitea 签发令牌失败 (%s): %w", sp.BaseURL(), err)
	}
	if (code == http.StatusBadRequest || code == http.StatusUnprocessableEntity) && strings.Contains(strings.ToLower(string(body)), "scope") {
		code, respHdrs, body, err = callMint(false)
		if err != nil {
			return nil, fmt.Errorf("连接 Gitea 签发令牌失败 (%s): %w", sp.BaseURL(), err)
		}
	}

	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		srvMsg := extractGiteaError(code, body, sp)
		lowMsg := strings.ToLower(srvMsg)
		if respHdrs.Get("X-Gitea-OTP") != "" || strings.Contains(lowMsg, "otp") || strings.Contains(lowMsg, "2fa") || strings.Contains(lowMsg, "two-factor") || strings.Contains(lowMsg, "passcode") {
			return nil, &GiteaOTPRequiredError{Message: "该 Gitea 账号启用了 2FA，请输入 2FA 动态验证码 (OTP) 后重试"}
		}
		return nil, fmt.Errorf("Gitea 账号密码认证失败 (HTTP %d): %s", code, srvMsg)
	}
	if code != http.StatusCreated && code != http.StatusOK {
		return nil, fmt.Errorf("签发 Gitea PAT 失败 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
	}

	var resp struct {
		Name           string `json:"name"`
		SHA1           string `json:"sha1"`
		TokenLastEight string `json:"token_last_eight"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || strings.TrimSpace(resp.SHA1) == "" {
		return nil, fmt.Errorf("Gitea 未返回有效令牌 (sha1 为空)，请尝试在网页手工生成 PAT")
	}

	vr, verr := d.Verify(ctx, profile, resp.SHA1)
	if verr != nil {
		return nil, fmt.Errorf("令牌已签发但校验失败: %w", verr)
	}
	login := vr.Username
	if login == "" {
		login = username
	}
	return &MintedGiteaToken{
		Token:         resp.SHA1,
		TokenName:     resp.Name,
		TokenLast8:    resp.TokenLastEight,
		Username:      login,
		DisplayName:   vr.DisplayName,
		ServerVersion: vr.ServerVersion,
		Message:       fmt.Sprintf("已签发 Gitea PAT (%s) · %s", resp.Name, vr.Message),
	}, nil
}

func (d *GiteaDriver) ListOwners(ctx context.Context, profile ProviderProfile, token string) ([]OwnerOption, error) {
	var out []OwnerOption
	seen := map[string]bool{}
	add := func(name, kind, label string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			return
		}
		seen[strings.ToLower(name)] = true
		out = append(out, OwnerOption{Name: name, Kind: kind, Label: label})
	}

	sp, err := d.serverPath(profile)
	if err != nil {
		return out, nil
	}
	if v, err := d.Verify(ctx, profile, token); err == nil && v.Username != "" {
		add(v.Username, "user", v.Username+" (个人)")
	} else if profile.Username != "" {
		add(profile.Username, "user", profile.Username+" (个人)")
	}
	if profile.DefaultOwner != "" {
		add(profile.DefaultOwner, "org", profile.DefaultOwner+" (默认)")
	}
	if strings.TrimSpace(token) != "" {
		opts := d.httpOpts(profile, 6*time.Second)
		const pageSize = 50
		for page := 1; page <= 20; page++ {
			orgsURL := fmt.Sprintf("%s/user/orgs?page=%d&limit=%d", sp.APIBaseURL(), page, pageSize)
			code, _, body, derr := doJSONWithOpts(ctx, http.MethodGet, orgsURL, d.authHeaders(token), nil, opts)
			if derr != nil || code != http.StatusOK {
				break
			}
			var orgs []struct {
				Username string `json:"username"`
				Name     string `json:"name"`
				FullName string `json:"full_name"`
			}
			if json.Unmarshal(body, &orgs) != nil || len(orgs) == 0 {
				break
			}
			for _, o := range orgs {
				n := strings.TrimSpace(o.Name)
				if n == "" {
					n = strings.TrimSpace(o.Username)
				}
				label := n + " (组织)"
				if o.FullName != "" && o.FullName != n {
					label = fmt.Sprintf("%s · %s (组织)", n, o.FullName)
				}
				add(n, "org", label)
			}
			if len(orgs) < pageSize {
				break
			}
		}
	}
	return out, nil
}

func (d *GiteaDriver) CheckRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*RemoteRepoCheck, error) {
	sp, err := d.serverPath(profile)
	if err != nil {
		return nil, err
	}
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = strings.TrimSpace(profile.DefaultOwner)
	}
	if owner == "" {
		owner = strings.TrimSpace(profile.Username)
	}
	repoName := sanitizeRepoSlug(req.Name)
	if owner == "" || repoName == "" {
		return &RemoteRepoCheck{Exists: false}, nil
	}

	checkURL := fmt.Sprintf("%s/repos/%s/%s", sp.APIBaseURL(), url.PathEscape(owner), url.PathEscape(repoName))
	code, _, body, err := doJSONWithOpts(ctx, http.MethodGet, checkURL, d.authHeaders(token), nil, d.httpOpts(profile, 8*time.Second))
	if err != nil {
		return nil, err
	}
	switch code {
	case http.StatusOK:
		var info struct {
			Name     string `json:"name"`
			CloneURL string `json:"clone_url"`
			SSHURL   string `json:"ssh_url"`
			HTMLURL  string `json:"html_url"`
			Owner    struct {
				Login    string `json:"login"`
				Username string `json:"username"`
			} `json:"owner"`
		}
		_ = json.Unmarshal(body, &info)
		resOwner := info.Owner.Login
		if resOwner == "" {
			resOwner = info.Owner.Username
		}
		if resOwner == "" {
			resOwner = owner
		}
		resName := info.Name
		if resName == "" {
			resName = repoName
		}
		return &RemoteRepoCheck{
			Exists:     true,
			CloneURL:   sp.ResolveCloneURL(info.CloneURL, resOwner, resName),
			SSHURL:     sp.ResolveSSHURLWithProfile(profile, info.SSHURL, resOwner, resName),
			WebURL:     sp.ResolveHTMLURL(info.HTMLURL, resOwner, resName),
			RemotePath: resOwner + "/" + resName,
			Message:    fmt.Sprintf("Gitea 仓库 %s/%s 已存在", resOwner, resName),
		}, nil
	case http.StatusNotFound:
		return &RemoteRepoCheck{Exists: false, RemotePath: owner + "/" + repoName}, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("Gitea 鉴权失败或权限不足 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
	default:
		return nil, fmt.Errorf("检查 Gitea 仓库失败 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
	}
}

func (d *GiteaDriver) CreateRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*CreatedRepo, error) {
	sp, err := d.serverPath(profile)
	if err != nil {
		return nil, err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("未配置 Gitea Access Token")
	}
	repoName := sanitizeRepoSlug(req.Name)
	if repoName == "" {
		return nil, fmt.Errorf("仓库名不能为空")
	}

	currentUser := strings.TrimSpace(profile.Username)
	if v, err := d.Verify(ctx, profile, token); err == nil && v.Username != "" {
		currentUser = v.Username
	}
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = strings.TrimSpace(profile.DefaultOwner)
	}
	if owner == "" {
		owner = currentUser
	}

	opts := d.httpOpts(profile, 15*time.Second)
	isOrg := owner != "" && currentUser != "" && !strings.EqualFold(owner, currentUser)
	if isOrg {
		orgURL := fmt.Sprintf("%s/orgs/%s", sp.APIBaseURL(), url.PathEscape(owner))
		orgCode, _, _, oerr := doJSONWithOpts(ctx, http.MethodGet, orgURL, d.authHeaders(token), nil, d.httpOpts(profile, 8*time.Second))
		if oerr == nil && orgCode == http.StatusNotFound && profile.ShouldAutoCreateOrg() {
			createOrgPayload := map[string]any{
				"username":   owner,
				"visibility": "private",
			}
			cCode, _, cBody, cerr := doJSONWithOpts(ctx, http.MethodPost, sp.APIBaseURL()+"/orgs", d.authHeaders(token), createOrgPayload, opts)
			if cerr != nil {
				return nil, fmt.Errorf("自动创建 Gitea 私有组织 [%s] 失败: %w", owner, cerr)
			}
			if cCode != http.StatusOK && cCode != http.StatusCreated && cCode != http.StatusConflict && cCode != http.StatusUnprocessableEntity {
				return nil, fmt.Errorf("自动创建 Gitea 私有组织 [%s] 失败 (HTTP %d，请确认 Token 具有 write:organization 权限): %s", owner, cCode, extractGiteaError(cCode, cBody, sp))
			}
		}
	}

	createURL := sp.APIBaseURL() + "/user/repos"
	if isOrg {
		createURL = fmt.Sprintf("%s/orgs/%s/repos", sp.APIBaseURL(), url.PathEscape(owner))
	}

	payload := map[string]any{
		"name":        repoName,
		"description": strings.TrimSpace(req.Description),
		"private":     req.Private,
		"auto_init":   false,
	}
	code, _, body, err := doJSONWithOpts(ctx, http.MethodPost, createURL, d.authHeaders(token), payload, opts)
	if err != nil {
		return nil, fmt.Errorf("创建 Gitea 仓库请求失败: %w", err)
	}
	if code == http.StatusCreated || code == http.StatusOK {
		var resp struct {
			CloneURL string `json:"clone_url"`
			SSHURL   string `json:"ssh_url"`
			HTMLURL  string `json:"html_url"`
			Name     string `json:"name"`
			Owner    struct {
				Login    string `json:"login"`
				Username string `json:"username"`
			} `json:"owner"`
		}
		_ = json.Unmarshal(body, &resp)
		resOwner := resp.Owner.Login
		if resOwner == "" {
			resOwner = resp.Owner.Username
		}
		if resOwner == "" {
			resOwner = owner
		}
		resName := resp.Name
		if resName == "" {
			resName = repoName
		}
		return &CreatedRepo{
			Owner:        resOwner,
			Name:         resName,
			AuthUsername: currentUser,
			CloneURL:     sp.ResolveCloneURL(resp.CloneURL, resOwner, resName),
			SSHURL:       sp.ResolveSSHURLWithProfile(profile, resp.SSHURL, resOwner, resName),
			WebURL:       sp.ResolveHTMLURL(resp.HTMLURL, resOwner, resName),
			RemotePath:   resOwner + "/" + resName,
		}, nil
	}
	if code == http.StatusConflict || code == http.StatusUnprocessableEntity {
		return nil, fmt.Errorf("Gitea 仓库已存在或名称不合法 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return nil, fmt.Errorf("Gitea 权限不足无法建仓 (HTTP %d，请确认 Token 勾选 write:repository / write:organization): %s", code, extractGiteaError(code, body, sp))
	}
	return nil, fmt.Errorf("创建 Gitea 仓库失败 (HTTP %d): %s", code, extractGiteaError(code, body, sp))
}

func (d *GiteaDriver) BuildRemoteURL(profile ProviderProfile, req CreateRepoRequest) string {
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = strings.TrimSpace(profile.DefaultOwner)
	}
	if owner == "" {
		owner = strings.TrimSpace(profile.Username)
	}
	repoName := sanitizeRepoSlug(req.Name)
	rp := repoName + ".git"
	if owner != "" {
		rp = owner + "/" + rp
	}
	u, _ := d.ResolveManifestURL(profile, rp, req.Protocol)
	return u
}

// ResolveManifestURL 离线无歧义拼装 Gitea 干净克隆 URL：
// - HTTPS 自动拼接 profile.BaseURL（含反代子路径如 /gitea）；
// - SSH 自动剥离反代子路径，并按 ssh_host / ssh_port / ssh_user 生成（非 22 端口走 ssh://user@host:port/owner/repo.git）。
func (d *GiteaDriver) ResolveManifestURL(profile ProviderProfile, remotePath, protocol string) (string, error) {
	sp, err := d.serverPath(profile)
	if err != nil {
		return "", err
	}
	norm := NormalizeRemotePath(remotePath)
	if norm == "" {
		return "", fmt.Errorf("Gitea remotePath 不能为空")
	}
	// 防御性剥离误带入的 HTTP 反代子路径前缀
	if sp.Suffix != "" {
		sub := strings.Trim(sp.Suffix, "/")
		if sub != "" && strings.HasPrefix(strings.ToLower(norm), strings.ToLower(sub)+"/") {
			norm = norm[len(sub)+1:]
		}
	}
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if proto == "" {
		proto = profile.ResolvedProtocol()
	}
	if proto == "ssh" {
		targetHost := strings.TrimSpace(profile.SSHHost)
		if targetHost == "" {
			targetHost = sp.Host
		}
		return formatSSHURL(profile.ResolvedSSHUser(), targetHost, profile.SSHPort, norm), nil
	}
	return sp.BaseURL() + "/" + norm, nil
}

// BuildPushGitConfigs 为自建/反代 Gitea 注入内网代理绕过与按实例自签名 TLS 跳过选项。
func (d *GiteaDriver) BuildPushGitConfigs(profile ProviderProfile, _ string, _ *AndroidMeta) ([]string, map[string]string, []string) {
	sp, err := d.serverPath(profile)
	if err != nil {
		return nil, nil, nil
	}
	var cfgs []string
	var env map[string]string
	if profile.ShouldBypassProxy() {
		cfgs = append(cfgs, "-c", fmt.Sprintf("http.%s.proxy=", sp.OriginURL()))
		env = map[string]string{
			"NO_PROXY": sp.Host,
			"no_proxy": sp.Host,
		}
	}
	if profile.AllowInsecureSSL && sp.Scheme == "https" {
		cfgs = append(cfgs, "-c", fmt.Sprintf("http.%s.sslVerify=false", sp.OriginURL()))
	}
	return cfgs, env, nil
}

func (d *GiteaDriver) ClassifyError(err error, output string) error {
	if err == nil {
		return nil
	}
	low := strings.ToLower(output + " " + err.Error())
	if strings.Contains(low, "ssl certificate") || strings.Contains(low, "certificate verify failed") {
		return fmt.Errorf("Gitea HTTPS 证书校验失败，如使用自签名证书请在平台设置中勾选「允许自签名 HTTPS 证书」: %w", err)
	}
	return err
}
