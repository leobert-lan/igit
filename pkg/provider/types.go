package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/leobert-lan/igit/pkg/gittransport"
)

// TokenGuide 提供创建平台访问令牌（PAT / 私人令牌 / Basic Auth）的引导链接与权限说明。
type TokenGuide struct {
	Title          string `json:"title"`
	CreateURL      string `json:"create_url,omitempty"`
	FineGrainedURL string `json:"fine_grained_url,omitempty"`
	ScopesHint     string `json:"scopes_hint"`
	Notes          string `json:"notes,omitempty"`
}

// VerifyResult 描述连通性与凭据校验结果。
type VerifyResult struct {
	OK            bool     `json:"ok"`
	Username      string   `json:"username,omitempty"`
	DisplayName   string   `json:"display_name,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	ServerVersion string   `json:"server_version,omitempty"`
	RepoCount     int      `json:"repo_count,omitempty"`
	Message       string   `json:"message"`
	BaseURL       string   `json:"base_url,omitempty"`
}

// OwnerOption 表示可选的远端归属命名空间（个人账号、组织或 AndroidGit 目标分组）。
type OwnerOption struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"` // "user" | "org" | "group"
	Label string `json:"label"`
}

// RemoteRepoCheck 描述远端同名仓库探测结果。
type RemoteRepoCheck struct {
	Exists        bool   `json:"exists"`
	CloneURL      string `json:"clone_url,omitempty"`
	SSHURL        string `json:"ssh_url,omitempty"`
	WebURL        string `json:"web_url,omitempty"`
	RemotePath    string `json:"remote_path,omitempty"`
	MatchedBySlug bool   `json:"matched_by_slug,omitempty"`
	Message       string `json:"message,omitempty"`
}

// CreateRepoRequest 描述远端建仓参数。
type CreateRepoRequest struct {
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Private     bool   `json:"private"`
	Protocol    string `json:"protocol,omitempty"` // "https" | "ssh"

	// AndroidGit 专属元数据字段
	Namespace   string `json:"namespace,omitempty"`
	Group       string `json:"group,omitempty"`
	TargetOrg   string `json:"target_org,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

// CreatedRepo 描述远端建仓（或 AndroidGit 路径规划）后的结果。
type CreatedRepo struct {
	Owner          string `json:"owner"`
	Name           string `json:"name"`
	AuthUsername   string `json:"auth_username,omitempty"`
	CloneURL       string `json:"clone_url"`
	SSHURL         string `json:"ssh_url,omitempty"`
	WebURL         string `json:"web_url,omitempty"`
	RemotePath     string `json:"remote_path,omitempty"`
	AlreadyExisted bool   `json:"already_existed,omitempty"`
	AutoCreated    bool   `json:"auto_created,omitempty"`
}

// AndroidMeta 封装推送 AndroidGit 时注入的 X-Git-* 元数据。
type AndroidMeta struct {
	Namespace   string `json:"namespace,omitempty"`
	Group       string `json:"group,omitempty"`
	TargetOrg   string `json:"target_org,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
}

// AndroidMetaHeaders 是 AndroidMeta 的兼容别名（供 igit 原有调用无缝复用）。
type AndroidMetaHeaders = AndroidMeta

// Driver 定义统一的发布目标协议适配接口。
type Driver interface {
	Type() ProviderType
	TokenGuide(baseURL string) TokenGuide
	Verify(ctx context.Context, profile ProviderProfile, token string) (*VerifyResult, error)
	ListOwners(ctx context.Context, profile ProviderProfile, token string) ([]OwnerOption, error)
	CheckRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*RemoteRepoCheck, error)
	CreateRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*CreatedRepo, error)
	BuildRemoteURL(profile ProviderProfile, req CreateRepoRequest) string
	// ResolveManifestURL 离线无歧义地将 manifest 中的规范 remotePath 与本机 profile 拼为干净 URL（不含密码）。
	ResolveManifestURL(profile ProviderProfile, remotePath, protocol string) (string, error)
	BuildPushGitConfigs(profile ProviderProfile, token string, meta *AndroidMeta) (configs []string, env map[string]string, redactions []string)
	ClassifyError(err error, output string) error
}

// ForType 返回对应平台类型的驱动实例。
func ForType(t ProviderType) (Driver, error) {
	switch ProviderType(strings.ToLower(strings.TrimSpace(string(t)))) {
	case ProviderGitHub:
		return &GitHubDriver{}, nil
	case ProviderGitee:
		return &GiteeDriver{}, nil
	case ProviderGitea:
		return &GiteaDriver{}, nil
	case ProviderAndroidGit, "android":
		return &AndroidGitDriver{}, nil
	default:
		return nil, fmt.Errorf("不支持的平台类型: %s", t)
	}
}

// AllTypes 返回内置支持的全部平台类型顺序。
func AllTypes() []ProviderType {
	return []ProviderType{
		ProviderGitHub,
		ProviderGitee,
		ProviderGitea,
		ProviderAndroidGit,
	}
}

// IsPrivateOrInternalRemote 判断远端 URL 是否指向私有或内网/摆渡目标（用于 TrustZone 公网防误推预警）。
func IsPrivateOrInternalRemote(rawURL string, profiles []ProviderProfile) (bool, string) {
	if m, ok := MatchProviderForRemoteURL(profiles, rawURL); ok {
		if m.Zone != ZonePublicCloud {
			return true, fmt.Sprintf("已关联私有/摆渡目标 [%s] (%s)", m.Name, rawURL)
		}
		return false, ""
	}
	_, host, _ := gittransport.ParseRemoteURL(rawURL)
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false, ""
	}
	if h == "github.com" || h == "gitee.com" || h == "gitlab.com" || h == "bitbucket.org" {
		return false, ""
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
		return true, fmt.Sprintf("已关联内网地址远端 (%s)", rawURL)
	}
	if strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".lan") || strings.Contains(h, "gitlab") || strings.Contains(h, "gitea") || !strings.Contains(h, ".") {
		return true, fmt.Sprintf("已关联私有远端 (%s)", rawURL)
	}
	return false, ""
}

// HTTPClientOptions 控制单个平台 HTTP 客户端的超时、代理绕过与自签名 TLS 行为。
type HTTPClientOptions struct {
	Timeout          time.Duration
	BypassProxy      bool
	AllowInsecureSSL bool
}

func validateOutboundIP(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("无效目标 IP")
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("禁止访问链路本地/云元数据地址 (%s)", ip.String())
	}
	if ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("禁止访问未指定或组播地址 (%s)", ip.String())
	}
	return nil
}

// ValidateOutboundURL 校验出站 HTTP(S) URL 协议并拦截字面链路本地/云元数据/未指定地址。
func ValidateOutboundURL(rawURL string) (*url.URL, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" || gittransport.HasControlChars(s) {
		return nil, fmt.Errorf("出站 URL 无效或包含控制字符")
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("出站 URL 无效: %s", rawURL)
	}
	sc := strings.ToLower(u.Scheme)
	if sc != "http" && sc != "https" {
		return nil, fmt.Errorf("仅允许 http/https 出站请求，拒绝协议: %s", u.Scheme)
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		if err := validateOutboundIP(ip); err != nil {
			return nil, err
		}
	}
	return u, nil
}

func sanitizeOutboundError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	// 强制清除 URL 查询串中可能带有的 access_token=<val>
	for {
		low := strings.ToLower(msg)
		idx := strings.Index(low, "access_token=")
		if idx < 0 {
			break
		}
		start := idx + len("access_token=")
		end := start
		for end < len(msg) && msg[end] != '&' && msg[end] != '"' && msg[end] != '\'' && msg[end] != ' ' && msg[end] != ')' {
			end++
		}
		if end == start || msg[start:end] == "***" {
			break
		}
		msg = msg[:start] + "***" + msg[end:]
	}
	msg = gittransport.SanitizeSecrets(msg, secrets...)
	if msg == err.Error() {
		return err
	}
	return fmt.Errorf("%s", msg)
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return newHTTPClientWithOpts(HTTPClientOptions{Timeout: timeout})
}

func newHTTPClientWithOpts(opts HTTPClientOptions) *http.Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	if opts.BypassProxy {
		tr.Proxy = nil
	}
	if opts.AllowInsecureSSL {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // 按实例显式开启自签名证书支持
	}
	// DNS 解析后逐个核验 IP，阻断 DNS Rebinding 指向云元数据 (169.254.169.254 / fe80::) 或组播/未指定地址
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			if err := validateOutboundIP(ip); err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("无法解析主机 %s", host)
		}
		for _, ipAddr := range ips {
			if err := validateOutboundIP(ipAddr.IP); err != nil {
				return nil, err
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("重定向次数过多")
			}
			if _, err := ValidateOutboundURL(req.URL.String()); err != nil {
				return err
			}
			if len(via) > 0 {
				sameHost := strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname())
				if sameHost {
					// 同主机（如 Nginx /gitea -> /gitea/ 或 http -> https）跳转时保留 Authorization 头
					if auth := via[0].Header.Get("Authorization"); auth != "" && req.Header.Get("Authorization") == "" {
						req.Header.Set("Authorization", auth)
					}
				} else {
					// 跨主机重定向强制剥离凭据，防止通过开放重定向窃取 Token
					req.Header.Del("Authorization")
					q := req.URL.Query()
					if q.Has("access_token") {
						q.Del("access_token")
						req.URL.RawQuery = q.Encode()
					}
				}
			}
			return nil
		},
	}
}

func doJSON(ctx context.Context, method, rawURL string, headers map[string]string, bodyObj any, timeout time.Duration) (int, http.Header, []byte, error) {
	return doJSONWithOpts(ctx, method, rawURL, headers, bodyObj, HTTPClientOptions{Timeout: timeout})
}

func doJSONWithOpts(ctx context.Context, method, rawURL string, headers map[string]string, bodyObj any, opts HTTPClientOptions) (int, http.Header, []byte, error) {
	if _, err := ValidateOutboundURL(rawURL); err != nil {
		return 0, nil, nil, err
	}
	var bodyReader io.Reader
	if bodyObj != nil {
		b, err := json.Marshal(bodyObj)
		if err != nil {
			return 0, nil, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
	if err != nil {
		return 0, nil, nil, sanitizeOutboundError(err)
	}
	req.Header.Set("User-Agent", "igit-cli/1.0")
	if bodyObj != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := newHTTPClientWithOpts(opts).Do(req)
	if err != nil {
		return 0, nil, nil, sanitizeOutboundError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, sanitizeOutboundError(err)
	}
	return resp.StatusCode, resp.Header, data, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 220 {
		return s[:220] + "..."
	}
	return s
}

func cleanHeaderValue(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func isLocalTestHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func sanitizeRepoSlug(name string) string {
	s := strings.TrimSpace(name)
	s = strings.TrimSuffix(s, ".git")
	s = strings.Trim(s, "/\\")
	return s
}

func formatSSHURL(user, host string, port int, remotePath string) string {
	u := strings.TrimSpace(user)
	if u == "" {
		u = "git"
	}
	h := strings.TrimSpace(host)
	p := NormalizeRemotePath(remotePath)
	if port > 0 && port != 22 {
		hostPart := h
		if strings.Contains(hostPart, ":") && !strings.HasPrefix(hostPart, "[") {
			hostPart = "[" + hostPart + "]"
		}
		return fmt.Sprintf("ssh://%s@%s:%d/%s", u, hostPart, port, p)
	}
	return fmt.Sprintf("%s@%s:%s", u, h, p)
}
