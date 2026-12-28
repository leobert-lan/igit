package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GitHubDriver 实现 GitHub Personal Access Token 平台驱动。
type GitHubDriver struct{}

func (d *GitHubDriver) Type() ProviderType { return ProviderGitHub }

func (d *GitHubDriver) TokenGuide(baseURL string) TokenGuide {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://github.com"
	}
	return TokenGuide{
		Title:          "GitHub Personal Access Token (PAT)",
		CreateURL:      base + "/settings/tokens/new?scopes=repo&description=igit",
		FineGrainedURL: base + "/settings/personal-access-tokens/new",
		ScopesHint:     "Classic PAT 勾选 repo；Fine-grained PAT 勾选 Administration (Read & write) 与 Contents (Read & write)",
		Notes:          "同一枚 PAT 可同时用于 API 建仓与 HTTPS Git 推送；如偏好 SSH 推送，可在目标设置中切换协议为 ssh。",
	}
}

func (d *GitHubDriver) apiBase(profile ProviderProfile) string {
	base := strings.TrimRight(strings.TrimSpace(profile.BaseURL), "/")
	if base == "" || strings.EqualFold(base, "https://github.com") || strings.EqualFold(base, "http://github.com") {
		return "https://api.github.com"
	}
	if isLocalTestHost(base) {
		return base
	}
	if strings.HasSuffix(strings.ToLower(base), "/api/v3") {
		return base
	}
	return base + "/api/v3"
}

func (d *GitHubDriver) webBase(profile ProviderProfile) string {
	base := strings.TrimRight(strings.TrimSpace(profile.BaseURL), "/")
	if base == "" {
		return "https://github.com"
	}
	return base
}

func (d *GitHubDriver) authHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization":        "Bearer " + strings.TrimSpace(token),
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
	}
}

func (d *GitHubDriver) Verify(ctx context.Context, profile ProviderProfile, token string) (*VerifyResult, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return &VerifyResult{OK: false, Message: "未配置 GitHub Personal Access Token"}, fmt.Errorf("未配置 GitHub Personal Access Token")
	}
	apiURL := d.apiBase(profile) + "/user"
	code, hdrs, body, err := doJSON(ctx, http.MethodGet, apiURL, d.authHeaders(token), nil, 8*time.Second)
	if err != nil {
		return &VerifyResult{OK: false, Message: fmt.Sprintf("连接 GitHub API 失败: %v", err)}, err
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		msg := fmt.Sprintf("GitHub Token 鉴权失败或权限不足 (HTTP %d)", code)
		return &VerifyResult{OK: false, Message: msg}, fmt.Errorf("%s", msg)
	}
	if code != http.StatusOK {
		msg := fmt.Sprintf("GitHub API 响应异常 (HTTP %d): %s", code, snippet(body))
		return &VerifyResult{OK: false, Message: msg}, fmt.Errorf("%s", msg)
	}
	var u struct {
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	_ = json.Unmarshal(body, &u)
	var scopes []string
	if raw := strings.TrimSpace(hdrs.Get("X-OAuth-Scopes")); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			if sc := strings.TrimSpace(s); sc != "" {
				scopes = append(scopes, sc)
			}
		}
	}
	msg := fmt.Sprintf("GitHub 认证成功 (%s)", u.Login)
	if len(scopes) > 0 {
		msg += " · scopes: " + strings.Join(scopes, ", ")
	}
	return &VerifyResult{
		OK:          true,
		Username:    u.Login,
		DisplayName: u.Name,
		Scopes:      scopes,
		Message:     msg,
		BaseURL:     d.webBase(profile),
	}, nil
}

func (d *GitHubDriver) ListOwners(ctx context.Context, profile ProviderProfile, token string) ([]OwnerOption, error) {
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

	if v, err := d.Verify(ctx, profile, token); err == nil && v.Username != "" {
		add(v.Username, "user", v.Username+" (个人)")
	} else if profile.Username != "" {
		add(profile.Username, "user", profile.Username+" (个人)")
	}
	if profile.DefaultOwner != "" {
		add(profile.DefaultOwner, "org", profile.DefaultOwner+" (默认)")
	}

	if strings.TrimSpace(token) != "" {
		code, _, body, err := doJSON(ctx, http.MethodGet, d.apiBase(profile)+"/user/orgs?per_page=100", d.authHeaders(token), nil, 6*time.Second)
		if err == nil && code == http.StatusOK {
			var orgs []struct {
				Login string `json:"login"`
			}
			if json.Unmarshal(body, &orgs) == nil {
				for _, o := range orgs {
					add(o.Login, "org", o.Login+" (组织)")
				}
			}
		}
	}
	return out, nil
}

func (d *GitHubDriver) CheckRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*RemoteRepoCheck, error) {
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

	checkURL := fmt.Sprintf("%s/repos/%s/%s", d.apiBase(profile), url.PathEscape(owner), url.PathEscape(repoName))
	code, _, body, err := doJSON(ctx, http.MethodGet, checkURL, d.authHeaders(token), nil, 8*time.Second)
	if err != nil {
		return nil, err
	}
	switch code {
	case http.StatusOK:
		var info struct {
			CloneURL string `json:"clone_url"`
			SSHURL   string `json:"ssh_url"`
			HTMLURL  string `json:"html_url"`
		}
		_ = json.Unmarshal(body, &info)
		return &RemoteRepoCheck{
			Exists:     true,
			CloneURL:   info.CloneURL,
			SSHURL:     info.SSHURL,
			WebURL:     info.HTMLURL,
			RemotePath: owner + "/" + repoName,
			Message:    fmt.Sprintf("GitHub 仓库 %s/%s 已存在", owner, repoName),
		}, nil
	case http.StatusNotFound:
		return &RemoteRepoCheck{Exists: false, RemotePath: owner + "/" + repoName}, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("GitHub 鉴权或权限失败 (HTTP %d)", code)
	default:
		return nil, fmt.Errorf("检查 GitHub 仓库失败 (HTTP %d): %s", code, snippet(body))
	}
}

func (d *GitHubDriver) CreateRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*CreatedRepo, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("未配置 GitHub Personal Access Token")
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

	createURL := d.apiBase(profile) + "/user/repos"
	if owner != "" && currentUser != "" && !strings.EqualFold(owner, currentUser) {
		createURL = fmt.Sprintf("%s/orgs/%s/repos", d.apiBase(profile), url.PathEscape(owner))
	}

	payload := map[string]any{
		"name":        repoName,
		"description": strings.TrimSpace(req.Description),
		"private":     req.Private,
		"auto_init":   false,
	}
	code, _, body, err := doJSON(ctx, http.MethodPost, createURL, d.authHeaders(token), payload, 15*time.Second)
	if err != nil {
		return nil, fmt.Errorf("创建 GitHub 仓库请求失败: %w", err)
	}
	if code == http.StatusCreated || code == http.StatusOK {
		var resp struct {
			CloneURL string `json:"clone_url"`
			SSHURL   string `json:"ssh_url"`
			HTMLURL  string `json:"html_url"`
			Owner    struct {
				Login string `json:"login"`
			} `json:"owner"`
			Name string `json:"name"`
		}
		_ = json.Unmarshal(body, &resp)
		resOwner := resp.Owner.Login
		if resOwner == "" {
			resOwner = owner
		}
		resName := resp.Name
		if resName == "" {
			resName = repoName
		}
		cloneURL := resp.CloneURL
		if cloneURL == "" {
			cloneURL = d.BuildRemoteURL(profile, CreateRepoRequest{Owner: resOwner, Name: resName, Protocol: "https"})
		}
		sshURL := resp.SSHURL
		if sshURL == "" {
			sshURL = d.BuildRemoteURL(profile, CreateRepoRequest{Owner: resOwner, Name: resName, Protocol: "ssh"})
		}
		return &CreatedRepo{
			Owner:        resOwner,
			Name:         resName,
			AuthUsername: currentUser,
			CloneURL:     cloneURL,
			SSHURL:       sshURL,
			WebURL:       resp.HTMLURL,
			RemotePath:   resOwner + "/" + resName,
		}, nil
	}
	if code == http.StatusUnprocessableEntity {
		return nil, fmt.Errorf("GitHub 仓库创建被拒 (HTTP 422，可能同名仓库已存在或名称不合法): %s", snippet(body))
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return nil, fmt.Errorf("GitHub 权限不足无法建仓 (HTTP %d，请确认 PAT 已勾选 repo 或 Administration: write): %s", code, snippet(body))
	}
	return nil, fmt.Errorf("创建 GitHub 仓库失败 (HTTP %d): %s", code, snippet(body))
}

func (d *GitHubDriver) BuildRemoteURL(profile ProviderProfile, req CreateRepoRequest) string {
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

func (d *GitHubDriver) ResolveManifestURL(profile ProviderProfile, remotePath, protocol string) (string, error) {
	norm := NormalizeRemotePath(remotePath)
	if norm == "" {
		return "", fmt.Errorf("GitHub remotePath 不能为空")
	}
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if proto == "" {
		proto = profile.ResolvedProtocol()
	}
	base := d.webBase(profile)
	if proto == "ssh" {
		host := strings.TrimSpace(profile.SSHHost)
		if host == "" {
			host = "github.com"
			if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
				host = u.Hostname()
			}
		}
		return formatSSHURL(profile.ResolvedSSHUser(), host, profile.SSHPort, norm), nil
	}
	return base + "/" + norm, nil
}

func (d *GitHubDriver) BuildPushGitConfigs(_ ProviderProfile, _ string, _ *AndroidMeta) ([]string, map[string]string, []string) {
	return nil, nil, nil
}

func (d *GitHubDriver) ClassifyError(err error, output string) error {
	low := strings.ToLower(output)
	if strings.Contains(low, "deny updating a hidden ref") {
		return fmt.Errorf("远端拒绝隐藏引用 (如 Gerrit refs/changes/*)，请仅推送标准分支与标签: %w", err)
	}
	return err
}
