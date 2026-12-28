package provider

import (
	"net/url"
	"strings"
)

// ProviderType 标识支持的发布/同步平台驱动类型。
type ProviderType string

const (
	ProviderGitHub     ProviderType = "github"
	ProviderGitee      ProviderType = "gitee"
	ProviderGitea      ProviderType = "gitea"
	ProviderAndroidGit ProviderType = "androidgit"
)

// TrustZone 标识平台的安全隔离区域，用于公网防误推校验。
type TrustZone string

const (
	ZonePublicCloud TrustZone = "public_cloud"
	ZonePrivate     TrustZone = "private"
	ZoneRelay       TrustZone = "relay"
)

// GitAuthMode 控制 Git 推拉时的协议/凭据选用偏好。
const (
	GitAuthModeAuto = "auto" // 跟随远端 URL 协议
	GitAuthModePAT  = "pat"  // 优先使用 PAT（SSH 远端临时走 HTTPS+PAT，不改 .git/config）
	GitAuthModeSSH  = "ssh"  // 优先使用 SSH（HTTPS 远端临时走 SSH，不改 .git/config）
)

// NormalizeGitAuthMode 规范化 Git 推拉偏好值；无效值返回空串。
func NormalizeGitAuthMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case GitAuthModeAuto:
		return GitAuthModeAuto
	case GitAuthModePAT:
		return GitAuthModePAT
	case GitAuthModeSSH:
		return GitAuthModeSSH
	default:
		return ""
	}
}

// ProviderProfile 描述一个已配置的发布/托管目标（GitHub / Gitee / 自托管 Gitea / AndroidGit）。
// JSON 字段与 ~/.igit/config.json 中的 providers[] 100% 字节级兼容。
type ProviderProfile struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Type              ProviderType      `json:"type"`
	Zone              TrustZone         `json:"zone"`
	BaseURL           string            `json:"base_url"`
	Username          string            `json:"username,omitempty"`
	DefaultOwner      string            `json:"default_owner,omitempty"`
	DefaultRemoteName string            `json:"default_remote_name,omitempty"`
	Protocol          string            `json:"protocol,omitempty"`      // "https" | "ssh"（建仓/重建默认协议）
	GitAuthMode       string            `json:"git_auth_mode,omitempty"` // ""|"auto" | "pat" | "ssh"（日常推拉方式偏好）
	DefaultPrivate    *bool             `json:"default_private,omitempty"`
	EncryptedToken    string            `json:"encrypted_token,omitempty"`
	AutoCreateOrg     *bool             `json:"auto_create_org,omitempty"`
	SyncerMetaEnabled *bool             `json:"syncer_meta_enabled,omitempty"`
	EncryptedMetaKey  string            `json:"encrypted_meta_key,omitempty"`
	MaskRules         map[string]string `json:"mask_rules,omitempty"`
	BypassProxy       *bool             `json:"bypass_proxy,omitempty"`
	AllowInsecureSSL  bool              `json:"allow_insecure_ssl,omitempty"`

	// 可选 SSH 端点覆盖字段（向后兼容 omitempty，主要用于自建 Gitea 非 22 端口或独立 SSH 主机的离线 URL 重建）
	SSHHost string `json:"ssh_host,omitempty"`
	SSHPort int    `json:"ssh_port,omitempty"`
	SSHUser string `json:"ssh_user,omitempty"`
}

func DefaultZoneForType(t ProviderType) TrustZone {
	switch t {
	case ProviderGitHub, ProviderGitee:
		return ZonePublicCloud
	case ProviderGitea:
		return ZonePrivate
	case ProviderAndroidGit:
		return ZoneRelay
	default:
		return ZonePrivate
	}
}

func DefaultBaseURLForType(t ProviderType) string {
	switch t {
	case ProviderGitHub:
		return "https://github.com"
	case ProviderGitee:
		return "https://gitee.com"
	case ProviderGitea:
		return ""
	case ProviderAndroidGit:
		return "http://192.0.2.20:8080"
	default:
		return ""
	}
}

func DefaultRemoteNameForType(t ProviderType) string {
	switch t {
	case ProviderGitHub:
		return "github"
	case ProviderGitee:
		return "gitee"
	case ProviderGitea:
		return "gitea"
	case ProviderAndroidGit:
		return "android"
	default:
		return "origin"
	}
}

func DefaultDisplayNameForType(t ProviderType) string {
	switch t {
	case ProviderGitHub:
		return "GitHub"
	case ProviderGitee:
		return "Gitee"
	case ProviderGitea:
		return "Gitea"
	case ProviderAndroidGit:
		return "AndroidGit"
	default:
		return string(t)
	}
}

func (p ProviderProfile) ShouldDefaultPrivate() bool {
	if p.DefaultPrivate == nil {
		return true
	}
	return *p.DefaultPrivate
}

func (p ProviderProfile) ShouldAutoCreateOrg() bool {
	if p.AutoCreateOrg == nil {
		return p.Type == ProviderGitea
	}
	return *p.AutoCreateOrg
}

func (p ProviderProfile) ShouldSyncerMeta() bool {
	if p.SyncerMetaEnabled == nil {
		return p.Type == ProviderAndroidGit
	}
	return *p.SyncerMetaEnabled
}

func (p ProviderProfile) ShouldBypassProxy() bool {
	if p.BypassProxy != nil {
		return *p.BypassProxy
	}
	return p.Zone != ZonePublicCloud && p.Type != ProviderGitHub && p.Type != ProviderGitee
}

func (p ProviderProfile) ResolvedRemoteName() string {
	if s := strings.TrimSpace(p.DefaultRemoteName); s != "" {
		return s
	}
	return DefaultRemoteNameForType(p.Type)
}

func (p ProviderProfile) ResolvedProtocol() string {
	if strings.EqualFold(strings.TrimSpace(p.Protocol), "ssh") && p.Type != ProviderAndroidGit {
		return "ssh"
	}
	return "https"
}

func (p ProviderProfile) ResolvedGitAuthMode() string {
	if p.Type == ProviderAndroidGit {
		return GitAuthModeAuto
	}
	m := NormalizeGitAuthMode(p.GitAuthMode)
	if m == "" {
		return GitAuthModeAuto
	}
	return m
}

func (p ProviderProfile) ResolvedSSHUser() string {
	if s := strings.TrimSpace(p.SSHUser); s != "" {
		return s
	}
	return "git"
}

func NormalizeProviderProfile(p ProviderProfile) ProviderProfile {
	p.Type = ProviderType(strings.ToLower(strings.TrimSpace(string(p.Type))))
	if p.Type == "android" {
		p.Type = ProviderAndroidGit
	}
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		p.ID = string(p.Type)
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = DefaultDisplayNameForType(p.Type)
	}
	if p.Zone == "" {
		p.Zone = DefaultZoneForType(p.Type)
	}
	p.BaseURL = normalizeProviderBaseURL(p.Type, p.BaseURL)
	if p.BaseURL == "" {
		p.BaseURL = DefaultBaseURLForType(p.Type)
	}
	p.Username = strings.TrimSpace(p.Username)
	p.DefaultOwner = strings.TrimSpace(p.DefaultOwner)
	p.DefaultRemoteName = strings.TrimSpace(p.DefaultRemoteName)
	if p.DefaultRemoteName == "" {
		p.DefaultRemoteName = DefaultRemoteNameForType(p.Type)
	}
	p.Protocol = p.ResolvedProtocol()
	mode := p.ResolvedGitAuthMode()
	if mode == GitAuthModeAuto {
		p.GitAuthMode = ""
	} else {
		p.GitAuthMode = mode
	}
	p.SSHHost = strings.TrimSpace(p.SSHHost)
	p.SSHUser = strings.TrimSpace(p.SSHUser)
	if p.SSHPort < 0 {
		p.SSHPort = 0
	}
	return p
}

func isDefaultSchemePort(scheme, port string) bool {
	return (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
}

func effectiveSchemePort(scheme, port string) string {
	if port != "" {
		return port
	}
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func normalizeProviderBaseURL(pType ProviderType, raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		if pType == ProviderGitHub || pType == ProviderGitee {
			s = "https://" + s
		} else {
			s = "http://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return strings.TrimRight(s, "/")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if isDefaultSchemePort(scheme, port) {
		port = ""
	}
	hostPart := host
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		hostPart = "[" + host + "]"
	}
	if port != "" {
		hostPart += ":" + port
	}
	path := strings.TrimRight(u.Path, "/")
	if pType == ProviderGitea && strings.HasSuffix(strings.ToLower(path), "/api/v1") {
		path = strings.TrimRight(path[:len(path)-len("/api/v1")], "/")
	}
	return scheme + "://" + hostPart + path
}

type parsedRemoteCoord struct {
	scheme  string // "http" | "https" | "ssh"
	host    string
	port    string
	path    string // normalized with leading "/" when non-empty
	isHTTPS bool
}

func parseRemoteCoord(raw string) (parsedRemoteCoord, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return parsedRemoteCoord{}, false
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return parsedRemoteCoord{}, false
		}
		sc := strings.ToLower(u.Scheme)
		p := u.Path
		if p != "" && !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		return parsedRemoteCoord{
			scheme:  sc,
			host:    strings.ToLower(u.Hostname()),
			port:    u.Port(),
			path:    p,
			isHTTPS: sc == "http" || sc == "https",
		}, true
	}
	if strings.Contains(raw, "@") && strings.Contains(raw, ":") {
		rest := raw[strings.Index(raw, "@")+1:]
		if colon := strings.Index(rest, ":"); colon >= 0 {
			h := strings.ToLower(strings.TrimSpace(rest[:colon]))
			p := "/" + strings.TrimLeft(strings.TrimSpace(rest[colon+1:]), "/")
			if h != "" {
				return parsedRemoteCoord{
					scheme:  "ssh",
					host:    h,
					path:    p,
					isHTTPS: false,
				}, true
			}
		}
	}
	return parsedRemoteCoord{}, false
}

func httpPortsMatch(rScheme, rPort, pScheme, pPort string) bool {
	if rScheme == pScheme {
		return effectiveSchemePort(rScheme, rPort) == effectiveSchemePort(pScheme, pPort)
	}
	rDef := rPort == "" || isDefaultSchemePort(rScheme, rPort)
	pDef := pPort == "" || isDefaultSchemePort(pScheme, pPort)
	return rDef && pDef
}

// MatchProviderForRemoteURL 按远端 URL 匹配对应的 ProviderProfile：
// - HTTP(S)：校验 host、有效端口以及反向代理子路径前缀（如 /gitea/），最长前缀优先；
// - SSH：按 host 或配置项 ssh_host 匹配（兼容自定义 SSH 端口）。
func MatchProviderForRemoteURL(profiles []ProviderProfile, rawURL string) (*ProviderProfile, bool) {
	if len(profiles) == 0 {
		return nil, false
	}
	rc, ok := parseRemoteCoord(rawURL)
	if !ok || rc.host == "" {
		return nil, false
	}

	var best *ProviderProfile
	bestScore := -1

	for _, rawP := range profiles {
		p := NormalizeProviderProfile(rawP)
		pc, pok := parseRemoteCoord(p.BaseURL)
		if rc.isHTTPS {
			if !pok || !strings.EqualFold(rc.host, pc.host) {
				continue
			}
			if !httpPortsMatch(rc.scheme, rc.port, pc.scheme, pc.port) {
				continue
			}
			pSuffix := strings.TrimRight(pc.path, "/")
			if pSuffix != "" {
				rPathLow := strings.ToLower(rc.path)
				pPrefLow := strings.ToLower(pSuffix) + "/"
				if !strings.HasPrefix(rPathLow, pPrefLow) && rPathLow != strings.ToLower(pSuffix) {
					continue
				}
			}
			score := 1000 + len(pSuffix)
			if rc.scheme == pc.scheme && effectiveSchemePort(rc.scheme, rc.port) == effectiveSchemePort(pc.scheme, pc.port) {
				score += 100
			}
			if score > bestScore {
				cp := p
				best = &cp
				bestScore = score
			}
		} else {
			hostMatched := (pok && strings.EqualFold(rc.host, pc.host)) || (p.SSHHost != "" && strings.EqualFold(rc.host, p.SSHHost))
			if !hostMatched {
				continue
			}
			score := 100
			if p.Type != ProviderAndroidGit {
				score += 50
			}
			if p.SSHHost != "" && strings.EqualFold(rc.host, p.SSHHost) {
				score += 20
			}
			if score > bestScore {
				cp := p
				best = &cp
				bestScore = score
			}
		}
	}

	if best != nil {
		return best, true
	}
	return nil, false
}

// NormalizeRemotePath 规范化 manifest 中的相对仓库路径（统一 /、去前导 /、补 .git 后缀）。
func NormalizeRemotePath(raw string) string {
	clean := strings.Trim(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"), "/")
	if clean == "" {
		return ""
	}
	if !strings.HasSuffix(clean, ".git") {
		clean += ".git"
	}
	return clean
}

// SplitOwnerRepoPath 从规范化的 "{owner}/{repo}.git" 拆出 owner 与 repo（去掉 .git）。
func SplitOwnerRepoPath(remotePath string) (owner, repo string) {
	clean := strings.Trim(strings.ReplaceAll(strings.TrimSpace(remotePath), "\\", "/"), "/")
	clean = strings.TrimSuffix(clean, ".git")
	if idx := strings.LastIndex(clean, "/"); idx > 0 {
		return clean[:idx], clean[idx+1:]
	}
	return "", clean
}
