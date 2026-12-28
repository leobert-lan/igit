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

// GiteeDriver 实现 Gitee 私人令牌平台驱动。
type GiteeDriver struct{}

func (d *GiteeDriver) Type() ProviderType { return ProviderGitee }

func (d *GiteeDriver) TokenGuide(baseURL string) TokenGuide {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://gitee.com"
	}
	return TokenGuide{
		Title:      "Gitee 私人令牌 (Private Token)",
		CreateURL:  base + "/profile/personal_access_tokens",
		ScopesHint: "勾选 user_info 与 projects（如需在组织下建仓，额外勾选 groups）",
		Notes:      "私人令牌长期有效，无需配置 OAuth 回调，可同时用于 API 建仓与 HTTPS Git 推送。",
	}
}

func (d *GiteeDriver) apiBase(profile ProviderProfile) string {
	base := strings.TrimRight(strings.TrimSpace(profile.BaseURL), "/")
	if base == "" {
		base = "https://gitee.com"
	}
	if strings.HasSuffix(strings.ToLower(base), "/api/v5") {
		return base
	}
	return base + "/api/v5"
}

func (d *GiteeDriver) webBase(profile ProviderProfile) string {
	base := strings.TrimRight(strings.TrimSpace(profile.BaseURL), "/")
	if base == "" {
		return "https://gitee.com"
	}
	return strings.TrimSuffix(base, "/api/v5")
}

func (d *GiteeDriver) Verify(ctx context.Context, profile ProviderProfile, token string) (*VerifyResult, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return &VerifyResult{OK: false, Message: "未配置 Gitee 私人令牌"}, fmt.Errorf("未配置 Gitee 私人令牌")
	}
	apiURL := fmt.Sprintf("%s/user?access_token=%s", d.apiBase(profile), url.QueryEscape(token))
	code, _, body, err := doJSON(ctx, http.MethodGet, apiURL, nil, nil, 8*time.Second)
	if err != nil {
		err = sanitizeOutboundError(err, token, url.QueryEscape(token))
		return &VerifyResult{OK: false, Message: fmt.Sprintf("连接 Gitee API 失败: %v", err)}, err
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		msg := fmt.Sprintf("Gitee 私人令牌鉴权失败或权限不足 (HTTP %d)", code)
		return &VerifyResult{OK: false, Message: msg}, fmt.Errorf("%s", msg)
	}
	if code != http.StatusOK {
		msg := fmt.Sprintf("Gitee API 响应异常 (HTTP %d): %s", code, snippet(body))
		return &VerifyResult{OK: false, Message: msg}, fmt.Errorf("%s", msg)
	}
	var u struct {
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	_ = json.Unmarshal(body, &u)
	return &VerifyResult{
		OK:          true,
		Username:    u.Login,
		DisplayName: u.Name,
		Message:     fmt.Sprintf("Gitee 认证成功 (%s)", u.Login),
		BaseURL:     d.webBase(profile),
	}, nil
}

func (d *GiteeDriver) ListOwners(ctx context.Context, profile ProviderProfile, token string) ([]OwnerOption, error) {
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
		orgsURL := fmt.Sprintf("%s/user/orgs?access_token=%s&per_page=100", d.apiBase(profile), url.QueryEscape(strings.TrimSpace(token)))
		code, _, body, err := doJSON(ctx, http.MethodGet, orgsURL, nil, nil, 6*time.Second)
		if err == nil && code == http.StatusOK {
			var orgs []struct {
				Login string `json:"login"`
				Name  string `json:"name"`
			}
			if json.Unmarshal(body, &orgs) == nil {
				for _, o := range orgs {
					label := o.Login + " (组织)"
					if o.Name != "" && o.Name != o.Login {
						label = fmt.Sprintf("%s · %s (组织)", o.Login, o.Name)
					}
					add(o.Login, "org", label)
				}
			}
		}
	}
	return out, nil
}

func (d *GiteeDriver) CheckRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*RemoteRepoCheck, error) {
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
	checkURL := fmt.Sprintf("%s/repos/%s/%s?access_token=%s",
		d.apiBase(profile), url.PathEscape(owner), url.PathEscape(repoName), url.QueryEscape(strings.TrimSpace(token)))
	code, _, body, err := doJSON(ctx, http.MethodGet, checkURL, nil, nil, 8*time.Second)
	if err != nil {
		return nil, sanitizeOutboundError(err, token, url.QueryEscape(token))
	}
	switch code {
	case http.StatusOK:
		var info struct {
			HTMLURL string `json:"html_url"`
			SSHURL  string `json:"ssh_url"`
		}
		_ = json.Unmarshal(body, &info)
		cloneURL := info.HTMLURL
		if cloneURL != "" && !strings.HasSuffix(cloneURL, ".git") {
			cloneURL += ".git"
		}
		return &RemoteRepoCheck{
			Exists:     true,
			CloneURL:   cloneURL,
			SSHURL:     info.SSHURL,
			WebURL:     info.HTMLURL,
			RemotePath: owner + "/" + repoName,
			Message:    fmt.Sprintf("Gitee 仓库 %s/%s 已存在", owner, repoName),
		}, nil
	case http.StatusNotFound:
		return &RemoteRepoCheck{Exists: false, RemotePath: owner + "/" + repoName}, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("Gitee 鉴权失败或权限不足 (HTTP %d)", code)
	default:
		return nil, fmt.Errorf("检查 Gitee 仓库失败 (HTTP %d): %s", code, snippet(body))
	}
}

func (d *GiteeDriver) CreateRepo(ctx context.Context, profile ProviderProfile, token string, req CreateRepoRequest) (*CreatedRepo, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("未配置 Gitee 私人令牌")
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
		"access_token": token,
		"name":         repoName,
		"path":         repoName,
		"description":  strings.TrimSpace(req.Description),
		"private":      req.Private,
		"auto_init":    false,
	}
	code, _, body, err := doJSON(ctx, http.MethodPost, createURL, nil, payload, 15*time.Second)
	if err != nil {
		return nil, fmt.Errorf("创建 Gitee 仓库请求失败: %w", sanitizeOutboundError(err, token, url.QueryEscape(token)))
	}
	if code == http.StatusCreated || code == http.StatusOK {
		var resp struct {
			HTMLURL string `json:"html_url"`
			SSHURL  string `json:"ssh_url"`
			Path    string `json:"path"`
			Name    string `json:"name"`
			Owner   struct {
				Login string `json:"login"`
			} `json:"owner"`
			Namespace struct {
				Path string `json:"path"`
			} `json:"namespace"`
		}
		_ = json.Unmarshal(body, &resp)
		resOwner := resp.Namespace.Path
		if resOwner == "" {
			resOwner = resp.Owner.Login
		}
		if resOwner == "" {
			resOwner = owner
		}
		resPath := resp.Path
		if resPath == "" {
			resPath = repoName
		}
		cloneURL := resp.HTMLURL
		if cloneURL != "" && !strings.HasSuffix(cloneURL, ".git") {
			cloneURL += ".git"
		}
		if cloneURL == "" {
			cloneURL = d.BuildRemoteURL(profile, CreateRepoRequest{Owner: resOwner, Name: resPath, Protocol: "https"})
		}
		sshURL := resp.SSHURL
		if sshURL == "" {
			sshURL = d.BuildRemoteURL(profile, CreateRepoRequest{Owner: resOwner, Name: resPath, Protocol: "ssh"})
		}
		return &CreatedRepo{
			Owner:        resOwner,
			Name:         resPath,
			AuthUsername: currentUser,
			CloneURL:     cloneURL,
			SSHURL:       sshURL,
			WebURL:       resp.HTMLURL,
			RemotePath:   resOwner + "/" + resPath,
		}, nil
	}
	if code == http.StatusUnprocessableEntity {
		return nil, fmt.Errorf("Gitee 仓库创建被拒 (HTTP 422，可能同名仓库已存在或路径不合法): %s", snippet(body))
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return nil, fmt.Errorf("Gitee 权限不足无法建仓 (HTTP %d，请确认私人令牌勾选了 projects/groups): %s", code, snippet(body))
	}
	return nil, fmt.Errorf("创建 Gitee 仓库失败 (HTTP %d): %s", code, snippet(body))
}

func (d *GiteeDriver) BuildRemoteURL(profile ProviderProfile, req CreateRepoRequest) string {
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

func (d *GiteeDriver) ResolveManifestURL(profile ProviderProfile, remotePath, protocol string) (string, error) {
	norm := NormalizeRemotePath(remotePath)
	if norm == "" {
		return "", fmt.Errorf("Gitee remotePath 不能为空")
	}
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if proto == "" {
		proto = profile.ResolvedProtocol()
	}
	base := d.webBase(profile)
	if proto == "ssh" {
		host := strings.TrimSpace(profile.SSHHost)
		if host == "" {
			host = "gitee.com"
			if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
				host = u.Hostname()
			}
		}
		return formatSSHURL(profile.ResolvedSSHUser(), host, profile.SSHPort, norm), nil
	}
	return base + "/" + norm, nil
}

func (d *GiteeDriver) BuildPushGitConfigs(_ ProviderProfile, _ string, _ *AndroidMeta) ([]string, map[string]string, []string) {
	return nil, nil, nil
}

func (d *GiteeDriver) ClassifyError(err error, output string) error {
	low := strings.ToLower(output)
	if strings.Contains(low, "deny updating a hidden ref") {
		return fmt.Errorf("Gitee 拒绝隐藏引用 (如 Gerrit refs/changes/*)，请仅推送标准分支与标签: %w", err)
	}
	return err
}
