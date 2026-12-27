package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"grscan/internal/security"
)

const CurrentVersion = 1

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
type ProviderProfile struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Type              ProviderType      `json:"type"`
	Zone              TrustZone         `json:"zone"`
	BaseURL           string            `json:"base_url"`
	Username          string            `json:"username,omitempty"`
	DefaultOwner      string            `json:"default_owner,omitempty"`
	DefaultRemoteName string            `json:"default_remote_name,omitempty"`
	Protocol          string            `json:"protocol,omitempty"`      // "https" | "ssh"（建仓默认协议）
	GitAuthMode       string            `json:"git_auth_mode,omitempty"` // ""|"auto" | "pat" | "ssh"（日常推拉方式偏好）
	DefaultPrivate    *bool             `json:"default_private,omitempty"`
	EncryptedToken    string            `json:"encrypted_token,omitempty"`
	AutoCreateOrg     *bool             `json:"auto_create_org,omitempty"`
	SyncerMetaEnabled *bool             `json:"syncer_meta_enabled,omitempty"`
	EncryptedMetaKey  string            `json:"encrypted_meta_key,omitempty"`
	MaskRules         map[string]string `json:"mask_rules,omitempty"`
	BypassProxy       *bool             `json:"bypass_proxy,omitempty"`
	AllowInsecureSSL  bool              `json:"allow_insecure_ssl,omitempty"`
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
		return "http://192.168.1.100:8080"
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

func NormalizeProviderProfile(p ProviderProfile) ProviderProfile {
	p.Type = ProviderType(strings.ToLower(strings.TrimSpace(string(p.Type))))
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
	return p
}

// Config 是可手改的配置文件内容 ~/.igit/config.json
type Config struct {
	Version      int      `json:"version"`
	Roots        []string `json:"roots"`
	ExcludeNames []string `json:"exclude_names"`
	ExcludePaths []string `json:"exclude_paths"`
	MaxDepth     int      `json:"max_depth"`
	Jobs         int      `json:"jobs"`
	Fast         bool     `json:"fast"`
	Deep         bool     `json:"deep"`
	GitExe       string   `json:"git_exe"`

	// TigExe：tig 的完整路径。留空则从 PATH 里找。
	TigExe string `json:"tig_exe"`
	// TermCmd：拉起 tig 的终端命令模板，留空用系统默认方式。
	// 占位符 {dir} = 仓库目录，{cmd} = 完整的 tig 命令行（路径已按需加引号）。
	// 例：wt.exe -d "{dir}" {cmd}   或   wt.exe -w new -d "{dir}" {cmd}
	TermCmd string `json:"term_cmd"`

	// HostUsers：域名到默认 HTTPS 用户名的映射记忆（例如 gitlab.corp.com -> zhangsan）
	HostUsers map[string]string `json:"host_users,omitempty"`
	// HostTokens：域名到加密 Token 的映射 (AES-GCM 加密)
	HostTokens map[string]string `json:"host_tokens,omitempty"`
	// RepoTokens：仓库级远端专属加密 Token，key 为 "repo_id#remote_name"
	RepoTokens map[string]string `json:"repo_tokens,omitempty"`
	// RemoteAuthModes：仓库远端级推拉方式覆盖，key 为 "repo_id#remote_name"，值 "auto"|"pat"|"ssh"
	RemoteAuthModes map[string]string `json:"remote_auth_modes,omitempty"`
	// SSHPassphrases：保险库加密存储的 SSH 私钥口令，key 为规范化私钥路径或 "host:<host>"
	SSHPassphrases map[string]string `json:"ssh_passphrases,omitempty"`
	// SSHHostKeys：域名到最近使用 SSH 私钥标识的映射（非敏感元数据）
	SSHHostKeys map[string]string `json:"ssh_host_keys,omitempty"`

	// Vault：受保护密钥保险库配置头（主密码保护模式默认开启，可切换关闭）
	Vault *security.VaultHeader `json:"vault,omitempty"`
	// Providers：已配置的发布目标与平台账号（GitHub / Gitee / Gitea / AndroidGit）
	Providers []ProviderProfile `json:"providers,omitempty"`

	// ExportDir：导出文件的目标存储目录，留空默认为数据目录下的 exports
	ExportDir string `json:"export_dir,omitempty"`
	// AutoOpenExport：导出后是否自动打开目标目录，默认 true
	AutoOpenExport *bool `json:"auto_open_export,omitempty"`
}

func (c *Config) ShouldAutoOpenExport() bool {
	if c == nil || c.AutoOpenExport == nil {
		return true
	}
	return *c.AutoOpenExport
}

func (c *Config) ResolvedExportDir(home string) string {
	if c != nil && strings.TrimSpace(c.ExportDir) != "" {
		return c.ExportDir
	}
	if home != "" {
		return filepath.Join(home, "exports")
	}
	h, err := os.UserHomeDir()
	if err == nil {
		return filepath.Join(h, ".igit", "exports")
	}
	return "exports"
}

// DefaultExcludeNames 默认跳过的噪音目录名（命中即不再下钻）。
// 全部可配，改配置文件即可。
var DefaultExcludeNames = []string{
	"node_modules",
	"vendor",
	".cache",
	"__pycache__",
	"$Recycle.Bin",
	"System Volume Information",
	"Windows",
	"Program Files",
	"Program Files (x86)",
	"AppData",
	"Temp",
	"Cache",
	".gradle",
	".m2",
	".terraform",
}

func Default() *Config {
	c := &Config{
		Version:      CurrentVersion,
		Roots:        guessRoots(),
		ExcludeNames: append([]string{}, DefaultExcludeNames...),
		ExcludePaths: []string{},
		MaxDepth:     10,
		Jobs:         defaultJobs(),
		GitExe:       "",
		HostUsers:    map[string]string{},
		HostTokens:   map[string]string{},
		RepoTokens:   map[string]string{},
	}
	return c
}

func defaultJobs() int {
	n := runtime.NumCPU()
	if n < 4 {
		n = 4
	}
	if n > 16 {
		n = 16
	}
	return n
}

// guessRoots 收集一些常见的放代码的位置，只保留真实存在的。
func guessRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return []string{}
	}
	cands := []string{
		filepath.Join(home, "IdeaProjects"),
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "Documents"),
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "source"),
		filepath.Join(home, "sources"),
		filepath.Join(home, "repos"),
		filepath.Join(home, "projects"),
		filepath.Join(home, "code"),
		filepath.Join(home, "dev"),
		filepath.Join(home, "go", "src"),
	}
	out := []string{}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			out = append(out, c)
		}
	}
	return out
}

// ResolveHome 确定数据目录：命令行 > 环境变量 IGIT_HOME / GRSCAN_HOME > ~/.igit (兼容 ~/.grscan)
func ResolveHome(explicit string) string {
	if explicit != "" {
		return explicit
	}
	if v := strings.TrimSpace(os.Getenv("IGIT_HOME")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GRSCAN_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".igit"
	}
	igitDir := filepath.Join(home, ".igit")
	if _, err := os.Stat(igitDir); err == nil {
		return igitDir
	}
	grscanDir := filepath.Join(home, ".grscan")
	if _, err := os.Stat(grscanDir); err == nil {
		return grscanDir
	}
	return igitDir
}

func Paths(home string) (configPath, statePath string) {
	return filepath.Join(home, "config.json"), filepath.Join(home, "state.json")
}

// Load 读取配置；不存在则生成默认配置并落盘。
func Load(configPath string) (*Config, error) {
	b, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			c := Default()
			if werr := Save(configPath, c); werr == nil {
				return c, nil
			}
			return c, nil
		}
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.Version == 0 {
		c.Version = CurrentVersion
	}
	if c.MaxDepth <= 0 {
		c.MaxDepth = 10
	}
	if c.Jobs <= 0 {
		c.Jobs = defaultJobs()
	}
	if len(c.ExcludeNames) == 0 && len(c.Roots) == 0 {
		c.ExcludeNames = append([]string{}, DefaultExcludeNames...)
	}
	if c.HostUsers == nil {
		c.HostUsers = map[string]string{}
	}
	if c.HostTokens == nil {
		c.HostTokens = map[string]string{}
	}
	if c.RepoTokens == nil {
		c.RepoTokens = map[string]string{}
	}
	if c.RemoteAuthModes == nil {
		c.RemoteAuthModes = map[string]string{}
	}
	if c.SSHPassphrases == nil {
		c.SSHPassphrases = map[string]string{}
	}
	if c.SSHHostKeys == nil {
		c.SSHHostKeys = map[string]string{}
	}
	return &c, nil
}

// Save 原子写入（先写临时文件再重命名），避免中断写出半截 JSON。
func Save(configPath string, c *Config) error {
	if c.Version == 0 {
		c.Version = CurrentVersion
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := configPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, configPath)
}

// AddRoot 往配置里追加一个扫描根（去重）。
func AddRoot(c *Config, root string) (bool, string) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return false, root
	}
	for _, r := range c.Roots {
		if sameDir(r, abs) {
			return false, abs
		}
	}
	c.Roots = append(c.Roots, abs)
	return true, abs
}

func RemoveRoot(c *Config, root string) (bool, string) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return false, root
	}
	kept := c.Roots[:0]
	removed := false
	for _, r := range c.Roots {
		if sameDir(r, abs) {
			removed = true
			continue
		}
		kept = append(kept, r)
	}
	c.Roots = kept
	return removed, abs
}

func sameDir(a, b string) bool {
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}


func (c *Config) GetHostToken(host string) string {
	if c == nil || c.HostTokens == nil {
		return ""
	}
	enc, ok := c.HostTokens[strings.ToLower(strings.TrimSpace(host))]
	if !ok || enc == "" {
		return ""
	}
	dec, err := security.Decrypt(enc)
	if err != nil {
		return ""
	}
	return dec
}

func (c *Config) SetHostToken(host, token string) error {
	if c.HostTokens == nil {
		c.HostTokens = map[string]string{}
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if token == "" {
		delete(c.HostTokens, h)
		return nil
	}
	enc, err := security.Encrypt(token)
	if err != nil {
		return err
	}
	c.HostTokens[h] = enc
	return nil
}

func (c *Config) GetRepoToken(repoID, remoteName string) string {
	if c == nil || c.RepoTokens == nil {
		return ""
	}
	k := fmt.Sprintf("%s#%s", repoID, strings.ToLower(strings.TrimSpace(remoteName)))
	enc, ok := c.RepoTokens[k]
	if !ok || enc == "" {
		return ""
	}
	dec, err := security.Decrypt(enc)
	if err != nil {
		return ""
	}
	return dec
}

func (c *Config) SetRepoToken(repoID, remoteName, token string) error {
	if c.RepoTokens == nil {
		c.RepoTokens = map[string]string{}
	}
	k := fmt.Sprintf("%s#%s", repoID, strings.ToLower(strings.TrimSpace(remoteName)))
	if token == "" {
		delete(c.RepoTokens, k)
		return nil
	}
	enc, err := security.Encrypt(token)
	if err != nil {
		return err
	}
	c.RepoTokens[k] = enc
	return nil
}

// ResolveToken 优先取仓库级远端 Token，未配则回退到 Host 级 Token。
func (c *Config) ResolveToken(repoID, remoteName, host string) string {
	if t := c.GetRepoToken(repoID, remoteName); t != "" {
		return t
	}
	if host != "" {
		if t := c.GetHostToken(host); t != "" {
			return t
		}
	}
	return ""
}

func remotePrefKey(repoID, remoteName string) string {
	return fmt.Sprintf("%s#%s", repoID, strings.ToLower(strings.TrimSpace(remoteName)))
}

// GetRemoteAuthMode 返回仓库远端级的显式推拉方式覆盖（空串表示继承平台/默认）。
func (c *Config) GetRemoteAuthMode(repoID, remoteName string) string {
	if c == nil || c.RemoteAuthModes == nil {
		return ""
	}
	return NormalizeGitAuthMode(c.RemoteAuthModes[remotePrefKey(repoID, remoteName)])
}

// SetRemoteAuthMode 设置或清除仓库远端级的推拉方式覆盖（空串表示清除覆盖、回到继承）。
func (c *Config) SetRemoteAuthMode(repoID, remoteName, mode string) {
	if c.RemoteAuthModes == nil {
		c.RemoteAuthModes = map[string]string{}
	}
	k := remotePrefKey(repoID, remoteName)
	norm := NormalizeGitAuthMode(mode)
	if norm == "" {
		delete(c.RemoteAuthModes, k)
		return
	}
	c.RemoteAuthModes[k] = norm
}

// ResolveEffectiveAuthMode 解析远端最终生效的推拉方式偏好及来源（"remote" | "provider" | "default"）。
func (c *Config) ResolveEffectiveAuthMode(repoID, remoteName string, prof *ProviderProfile) (mode, source string) {
	if m := c.GetRemoteAuthMode(repoID, remoteName); m != "" {
		return m, "remote"
	}
	if prof != nil {
		if m := prof.ResolvedGitAuthMode(); m != GitAuthModeAuto {
			return m, "provider"
		}
	}
	return GitAuthModeAuto, "default"
}

// GetSSHPassphraseCipher 读取指定私钥标识在保险库中的加密密文。
func (c *Config) GetSSHPassphraseCipher(keyID string) string {
	if c == nil || c.SSHPassphrases == nil {
		return ""
	}
	k := security.NormalizeSSHKeyID(keyID)
	if k == "" {
		return ""
	}
	return strings.TrimSpace(c.SSHPassphrases[k])
}

// SetSSHPassphraseCipher 保存或删除指定私钥标识的加密密文（空串删除）。
func (c *Config) SetSSHPassphraseCipher(keyID, cipher string) {
	if c.SSHPassphrases == nil {
		c.SSHPassphrases = map[string]string{}
	}
	k := security.NormalizeSSHKeyID(keyID)
	if k == "" {
		return
	}
	cipher = strings.TrimSpace(cipher)
	if cipher == "" {
		delete(c.SSHPassphrases, k)
		return
	}
	c.SSHPassphrases[k] = cipher
}

// ListSavedSSHKeys 返回已持久化到保险库的 SSH 私钥标识列表（有序）。
func (c *Config) ListSavedSSHKeys() []string {
	if c == nil || len(c.SSHPassphrases) == 0 {
		return nil
	}
	out := make([]string, 0, len(c.SSHPassphrases))
	for k, v := range c.SSHPassphrases {
		if strings.TrimSpace(v) != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// GetSSHHostKey 读取指定域名最近关联的 SSH 私钥标识。
func (c *Config) GetSSHHostKey(host string) string {
	if c == nil || c.SSHHostKeys == nil {
		return ""
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return ""
	}
	return security.NormalizeSSHKeyID(c.SSHHostKeys[h])
}

// SetSSHHostKey 记录指定域名关联的 SSH 私钥标识。
func (c *Config) SetSSHHostKey(host, keyID string) {
	if c.SSHHostKeys == nil {
		c.SSHHostKeys = map[string]string{}
	}
	h := strings.ToLower(strings.TrimSpace(host))
	k := security.NormalizeSSHKeyID(keyID)
	if h == "" {
		return
	}
	if k == "" {
		delete(c.SSHHostKeys, h)
		return
	}
	c.SSHHostKeys[h] = k
}

// FindProvider 按 ID、名称或平台别名（如 android -> androidgit）查找目标配置。
func (c *Config) FindProvider(query string) (*ProviderProfile, bool) {
	if c == nil {
		return nil, false
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, false
	}
	for i := range c.Providers {
		if strings.EqualFold(c.Providers[i].ID, q) {
			cp := NormalizeProviderProfile(c.Providers[i])
			return &cp, true
		}
	}
	for i := range c.Providers {
		if strings.EqualFold(c.Providers[i].Name, q) {
			cp := NormalizeProviderProfile(c.Providers[i])
			return &cp, true
		}
	}
	alias := q
	if alias == "android" {
		alias = string(ProviderAndroidGit)
	}
	for i := range c.Providers {
		if strings.EqualFold(string(c.Providers[i].Type), alias) {
			cp := NormalizeProviderProfile(c.Providers[i])
			return &cp, true
		}
	}
	return nil, false
}

// FindProvidersByType 返回指定平台类型的全部配置。
func (c *Config) FindProvidersByType(t ProviderType) []ProviderProfile {
	if c == nil {
		return nil
	}
	var out []ProviderProfile
	for _, p := range c.Providers {
		if strings.EqualFold(string(p.Type), string(t)) {
			out = append(out, NormalizeProviderProfile(p))
		}
	}
	return out
}

// UpsertProvider 按 ID 新增或更新平台配置。
func (c *Config) UpsertProvider(p ProviderProfile) {
	p = NormalizeProviderProfile(p)
	for i := range c.Providers {
		if strings.EqualFold(c.Providers[i].ID, p.ID) {
			c.Providers[i] = p
			return
		}
	}
	c.Providers = append(c.Providers, p)
}

// DeleteProvider 按 ID 删除平台配置。
func (c *Config) DeleteProvider(id string) bool {
	if c == nil {
		return false
	}
	kept := c.Providers[:0]
	removed := false
	for _, p := range c.Providers {
		if strings.EqualFold(p.ID, strings.TrimSpace(id)) {
			removed = true
			continue
		}
		kept = append(kept, p)
	}
	c.Providers = kept
	return removed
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
	// SCP 风格 git@host:owner/repo.git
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
// - HTTP(S)：校验 host、有效端口以及反向代理子路径前缀（如 /gitea/），同主机多服务互不误伤；
// - SSH（SCP 或 ssh://host:2222/...）：按 host 匹配（兼容自定义 SSH 端口）。
func (c *Config) MatchProviderForRemoteURL(rawURL string) (*ProviderProfile, bool) {
	if c == nil || len(c.Providers) == 0 {
		return nil, false
	}
	rc, ok := parseRemoteCoord(rawURL)
	if !ok || rc.host == "" {
		return nil, false
	}

	var best *ProviderProfile
	bestScore := -1

	for _, rawP := range c.Providers {
		p := NormalizeProviderProfile(rawP)
		pc, pok := parseRemoteCoord(p.BaseURL)
		if !pok || !strings.EqualFold(rc.host, pc.host) {
			continue
		}
		if rc.isHTTPS {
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
			// 更长的子路径前缀优先级更高（如 /gitea 优先于根路径 /）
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
			// SSH 远端按 host 匹配（优先非 AndroidGit 托管平台）
			score := 100
			if p.Type != ProviderAndroidGit {
				score += 50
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
