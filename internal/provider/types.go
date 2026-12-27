package provider

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"grscan/internal/config"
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

// AndroidMetaHeaders 封装推送 AndroidGit 时注入的 X-Git-* 元数据。
type AndroidMetaHeaders struct {
	Namespace   string
	Group       string
	TargetOrg   string
	DisplayName string
	Description string
}

// Driver 定义统一的发布目标协议适配接口。
type Driver interface {
	Type() config.ProviderType
	TokenGuide(baseURL string) TokenGuide
	Verify(ctx context.Context, profile config.ProviderProfile, token string) (*VerifyResult, error)
	ListOwners(ctx context.Context, profile config.ProviderProfile, token string) ([]OwnerOption, error)
	CheckRepo(ctx context.Context, profile config.ProviderProfile, token string, req CreateRepoRequest) (*RemoteRepoCheck, error)
	CreateRepo(ctx context.Context, profile config.ProviderProfile, token string, req CreateRepoRequest) (*CreatedRepo, error)
	BuildRemoteURL(profile config.ProviderProfile, req CreateRepoRequest) string
	BuildPushGitConfigs(profile config.ProviderProfile, token string, meta *AndroidMetaHeaders) (configs []string, env map[string]string, redactions []string)
	ClassifyError(err error, output string) error
}

// ForType 返回对应平台类型的驱动实例。
func ForType(t config.ProviderType) (Driver, error) {
	switch config.ProviderType(strings.ToLower(strings.TrimSpace(string(t)))) {
	case config.ProviderGitHub:
		return &GitHubDriver{}, nil
	case config.ProviderGitee:
		return &GiteeDriver{}, nil
	case config.ProviderGitea:
		return &GiteaDriver{}, nil
	case config.ProviderAndroidGit, "android":
		return &AndroidGitDriver{}, nil
	default:
		return nil, fmt.Errorf("不支持的平台类型: %s", t)
	}
}

// AllTypes 返回内置支持的全部平台类型顺序。
func AllTypes() []config.ProviderType {
	return []config.ProviderType{
		config.ProviderGitHub,
		config.ProviderGitee,
		config.ProviderGitea,
		config.ProviderAndroidGit,
	}
}

// HTTPClientOptions 控制单个平台 HTTP 客户端的超时、代理绕过与自签名 TLS 行为。
type HTTPClientOptions struct {
	Timeout          time.Duration
	BypassProxy      bool
	AllowInsecureSSL bool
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
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // 用户按实例显式开启自签名证书支持
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("重定向次数过多")
			}
			// 同主机（如 Nginx /gitea -> /gitea/ 或 http -> https）跳转时保留 Authorization 头
			if len(via) > 0 && strings.EqualFold(req.URL.Hostname(), via[0].URL.Hostname()) {
				if auth := via[0].Header.Get("Authorization"); auth != "" && req.Header.Get("Authorization") == "" {
					req.Header.Set("Authorization", auth)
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
		return 0, nil, nil, err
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
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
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
