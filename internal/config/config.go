package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/leobert-lan/igit/internal/security"
	pubprovider "github.com/leobert-lan/igit/pkg/provider"
	"github.com/leobert-lan/igit/pkg/vault"
)

const CurrentVersion = 1

// ProviderType / TrustZone / ProviderProfile 与 pkg/provider 共享完全一致的类型定义，确保跨项目零拷贝复用。
type (
	ProviderType    = pubprovider.ProviderType
	TrustZone       = pubprovider.TrustZone
	ProviderProfile = pubprovider.ProviderProfile
)

const (
	ProviderGitHub     = pubprovider.ProviderGitHub
	ProviderGitee      = pubprovider.ProviderGitee
	ProviderGitea      = pubprovider.ProviderGitea
	ProviderAndroidGit = pubprovider.ProviderAndroidGit

	ZonePublicCloud = pubprovider.ZonePublicCloud
	ZonePrivate     = pubprovider.ZonePrivate
	ZoneRelay       = pubprovider.ZoneRelay

	GitAuthModeAuto = pubprovider.GitAuthModeAuto
	GitAuthModePAT  = pubprovider.GitAuthModePAT
	GitAuthModeSSH  = pubprovider.GitAuthModeSSH
)

func NormalizeGitAuthMode(raw string) string              { return pubprovider.NormalizeGitAuthMode(raw) }
func DefaultZoneForType(t ProviderType) TrustZone         { return pubprovider.DefaultZoneForType(t) }
func DefaultBaseURLForType(t ProviderType) string         { return pubprovider.DefaultBaseURLForType(t) }
func DefaultRemoteNameForType(t ProviderType) string      { return pubprovider.DefaultRemoteNameForType(t) }
func DefaultDisplayNameForType(t ProviderType) string     { return pubprovider.DefaultDisplayNameForType(t) }
func NormalizeProviderProfile(p ProviderProfile) ProviderProfile {
	return pubprovider.NormalizeProviderProfile(p)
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
	TermCmd string `json:"term_cmd"`

	// HostUsers：域名到默认 HTTPS 用户名的映射记忆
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
	return pubprovider.ResolveDefaultHome()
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

// Save 原子写入（0700 目录 / 0600 文件 + Windows 保护型 NTFS DACL + PID 隔离临时文件），避免同机泄露与并发读锁冲突。
func Save(configPath string, c *Config) error {
	if c.Version == 0 {
		c.Version = CurrentVersion
	}
	dir := filepath.Dir(configPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = vault.RestrictDirToCurrentUser(dir)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := fmt.Sprintf("%s.%d.tmp", configPath, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	_ = vault.RestrictFileToCurrentUser(tmp)
	var renameErr error
	attempts := 1
	if runtime.GOOS == "windows" {
		attempts = 5
	}
	for i := 0; i < attempts; i++ {
		if renameErr = os.Rename(tmp, configPath); renameErr == nil {
			_ = vault.RestrictFileToCurrentUser(configPath)
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return renameErr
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

func (c *Config) GetRemoteAuthMode(repoID, remoteName string) string {
	if c == nil || c.RemoteAuthModes == nil {
		return ""
	}
	return NormalizeGitAuthMode(c.RemoteAuthModes[remotePrefKey(repoID, remoteName)])
}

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

// MatchProviderForRemoteURL 按远端 URL 匹配对应的 ProviderProfile（统一委托给 pkg/provider）。
func (c *Config) MatchProviderForRemoteURL(rawURL string) (*ProviderProfile, bool) {
	if c == nil || len(c.Providers) == 0 {
		return nil, false
	}
	return pubprovider.MatchProviderForRemoteURL(c.Providers, rawURL)
}
