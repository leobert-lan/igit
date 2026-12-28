package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/leobert-lan/igit/pkg/vault"
)

// ResolveDefaultHome 确定 igit 默认数据目录：环境变量 IGIT_HOME > GRSCAN_HOME > ~/.igit (兼容 ~/.grscan)。
func ResolveDefaultHome() string {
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

// ResolveDefaultConfigPath 返回跨 OS 的 igit 主配置文件路径（~/.igit/config.json）。
func ResolveDefaultConfigPath() string {
	return filepath.Join(ResolveDefaultHome(), "config.json")
}

// SharedConfig 是 ~/.igit/config.json 的只读共享子集（Vault 头与 Providers 在同一文件内）。
// 仅解析跨应用共享字段，忽略 igit 私有的扫描根与排除目录等配置。
type SharedConfig struct {
	GitExe          string             `json:"git_exe,omitempty"`
	Vault           *vault.VaultHeader `json:"vault,omitempty"`
	Providers       []ProviderProfile  `json:"providers,omitempty"`
	HostUsers       map[string]string  `json:"host_users,omitempty"`
	HostTokens      map[string]string  `json:"host_tokens,omitempty"`
	RepoTokens      map[string]string  `json:"repo_tokens,omitempty"`
	RemoteAuthModes map[string]string  `json:"remote_auth_modes,omitempty"`
	SSHPassphrases  map[string]string  `json:"ssh_passphrases,omitempty"`
	SSHHostKeys     map[string]string  `json:"ssh_host_keys,omitempty"`
}

func emptySharedConfig() *SharedConfig {
	return &SharedConfig{
		HostUsers:       map[string]string{},
		HostTokens:      map[string]string{},
		RepoTokens:      map[string]string{},
		RemoteAuthModes: map[string]string{},
		SSHPassphrases:  map[string]string{},
		SSHHostKeys:     map[string]string{},
	}
}

func (c *SharedConfig) clone() *SharedConfig {
	if c == nil {
		return emptySharedConfig()
	}
	out := &SharedConfig{
		GitExe:          c.GitExe,
		Vault:           c.Vault.Clone(),
		Providers:       make([]ProviderProfile, len(c.Providers)),
		HostUsers:       cloneStrMap(c.HostUsers),
		HostTokens:      cloneStrMap(c.HostTokens),
		RepoTokens:      cloneStrMap(c.RepoTokens),
		RemoteAuthModes: cloneStrMap(c.RemoteAuthModes),
		SSHPassphrases:  cloneStrMap(c.SSHPassphrases),
		SSHHostKeys:     cloneStrMap(c.SSHHostKeys),
	}
	for i, p := range c.Providers {
		cp := p
		if len(p.MaskRules) > 0 {
			cp.MaskRules = cloneStrMap(p.MaskRules)
		}
		out.Providers[i] = cp
	}
	return out
}

func cloneStrMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// ConfigStore 是面向外部常驻进程（如 stratum daemon）的只读共享配置读取器：
// 1. 严格只读 ~/.igit/config.json，不跨进程写文件；
// 2. 支持叠加第二层本地覆盖文件（如 ~/.stratum/provider-overrides.json），优先级 localOverride > igitConfig；
// 3. 基于文件 ModTime 与 Size 自动热重载；任一文件不存在时均静默视为空配置，满足降级可用底线。
type ConfigStore struct {
	mu                sync.RWMutex
	igitConfigPath    string
	localOverridePath string

	baseModTime     time.Time
	baseSize        int64
	baseExists      bool
	overrideModTime time.Time
	overrideSize    int64
	overrideExists  bool

	cached *SharedConfig
}

// NewConfigStore 创建只读热重载配置存储。
// igitConfigPath 留空时默认使用 ResolveDefaultConfigPath()；localOverridePath 可留空。
func NewConfigStore(igitConfigPath, localOverridePath string) *ConfigStore {
	if strings.TrimSpace(igitConfigPath) == "" {
		igitConfigPath = ResolveDefaultConfigPath()
	}
	s := &ConfigStore{
		igitConfigPath:    strings.TrimSpace(igitConfigPath),
		localOverridePath: strings.TrimSpace(localOverridePath),
		cached:            emptySharedConfig(),
	}
	s.reloadIfChanged()
	return s
}

func statFileSig(path string) (modTime time.Time, size int64, exists bool) {
	if path == "" {
		return time.Time{}, 0, false
	}
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}, 0, false
	}
	return fi.ModTime(), fi.Size(), true
}

func readSharedConfigFile(path string) *SharedConfig {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var sc SharedConfig
	if err := json.Unmarshal(b, &sc); err != nil {
		return nil
	}
	return &sc
}

func (s *ConfigStore) reloadIfChanged() {
	bMT, bSz, bEx := statFileSig(s.igitConfigPath)
	oMT, oSz, oEx := statFileSig(s.localOverridePath)

	s.mu.RLock()
	unchanged := s.cached != nil &&
		bEx == s.baseExists && bMT.Equal(s.baseModTime) && bSz == s.baseSize &&
		oEx == s.overrideExists && oMT.Equal(s.overrideModTime) && oSz == s.overrideSize
	s.mu.RUnlock()
	if unchanged {
		return
	}

	base := readSharedConfigFile(s.igitConfigPath)
	override := readSharedConfigFile(s.localOverridePath)
	merged := mergeSharedConfigs(base, override)

	s.mu.Lock()
	s.baseModTime, s.baseSize, s.baseExists = bMT, bSz, bEx
	s.overrideModTime, s.overrideSize, s.overrideExists = oMT, oSz, oEx
	s.cached = merged
	s.mu.Unlock()
}

func mergeSharedConfigs(base, override *SharedConfig) *SharedConfig {
	out := emptySharedConfig()
	if base != nil {
		out = base.clone()
	}
	if override == nil {
		for i := range out.Providers {
			out.Providers[i] = NormalizeProviderProfile(out.Providers[i])
		}
		return out
	}
	if strings.TrimSpace(override.GitExe) != "" {
		out.GitExe = strings.TrimSpace(override.GitExe)
	}
	if override.Vault.IsInitialized() {
		out.Vault = override.Vault.Clone()
	}
	for k, v := range override.HostUsers {
		out.HostUsers[k] = v
	}
	for k, v := range override.HostTokens {
		out.HostTokens[k] = v
	}
	for k, v := range override.RepoTokens {
		out.RepoTokens[k] = v
	}
	for k, v := range override.RemoteAuthModes {
		out.RemoteAuthModes[k] = v
	}
	for k, v := range override.SSHPassphrases {
		out.SSHPassphrases[k] = v
	}
	for k, v := range override.SSHHostKeys {
		out.SSHHostKeys[k] = v
	}

	// 按 ID 合并 ProviderProfile：覆盖层非空字段局部覆写底层字段，新增 ID 追加
	for _, ov := range override.Providers {
		ovID := strings.TrimSpace(ov.ID)
		if ovID == "" {
			ovID = strings.TrimSpace(string(ov.Type))
		}
		matchedIdx := -1
		for i := range out.Providers {
			if strings.EqualFold(out.Providers[i].ID, ovID) {
				matchedIdx = i
				break
			}
		}
		if matchedIdx < 0 {
			out.Providers = append(out.Providers, NormalizeProviderProfile(ov))
			continue
		}
		merged := mergeProviderProfile(out.Providers[matchedIdx], ov)
		out.Providers[matchedIdx] = NormalizeProviderProfile(merged)
	}
	for i := range out.Providers {
		out.Providers[i] = NormalizeProviderProfile(out.Providers[i])
	}
	return out
}

func mergeProviderProfile(base, ov ProviderProfile) ProviderProfile {
	res := base
	if ov.Name != "" {
		res.Name = ov.Name
	}
	if ov.Type != "" {
		res.Type = ov.Type
	}
	if ov.Zone != "" {
		res.Zone = ov.Zone
	}
	if ov.BaseURL != "" {
		res.BaseURL = ov.BaseURL
	}
	if ov.Username != "" {
		res.Username = ov.Username
	}
	if ov.DefaultOwner != "" {
		res.DefaultOwner = ov.DefaultOwner
	}
	if ov.DefaultRemoteName != "" {
		res.DefaultRemoteName = ov.DefaultRemoteName
	}
	if ov.Protocol != "" {
		res.Protocol = ov.Protocol
	}
	if ov.GitAuthMode != "" {
		res.GitAuthMode = ov.GitAuthMode
	}
	if ov.DefaultPrivate != nil {
		res.DefaultPrivate = ov.DefaultPrivate
	}
	if ov.EncryptedToken != "" {
		res.EncryptedToken = ov.EncryptedToken
	}
	if ov.AutoCreateOrg != nil {
		res.AutoCreateOrg = ov.AutoCreateOrg
	}
	if ov.SyncerMetaEnabled != nil {
		res.SyncerMetaEnabled = ov.SyncerMetaEnabled
	}
	if ov.EncryptedMetaKey != "" {
		res.EncryptedMetaKey = ov.EncryptedMetaKey
	}
	if len(ov.MaskRules) > 0 {
		res.MaskRules = cloneStrMap(ov.MaskRules)
	}
	if ov.BypassProxy != nil {
		res.BypassProxy = ov.BypassProxy
	}
	if ov.AllowInsecureSSL {
		res.AllowInsecureSSL = true
	}
	if ov.SSHHost != "" {
		res.SSHHost = ov.SSHHost
	}
	if ov.SSHPort > 0 {
		res.SSHPort = ov.SSHPort
	}
	if ov.SSHUser != "" {
		res.SSHUser = ov.SSHUser
	}
	return res
}

// Snapshot 返回最新合并后的只读配置快照（如有磁盘变更自动热重载）。
func (s *ConfigStore) Snapshot() *SharedConfig {
	if s == nil {
		return emptySharedConfig()
	}
	s.reloadIfChanged()
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cached.clone()
}

// VaultHeader 返回当前共享保险库配置头副本。
func (s *ConfigStore) VaultHeader() *vault.VaultHeader {
	return s.Snapshot().Vault
}

// FindProvider 按优先级查找平台配置：
// 1. 精确匹配 ID（不区分大小写）；
// 2. 精确匹配 Name（不区分大小写）；
// 3. 若 ref 为平台类型别名（如 "android"/"gitea"）或传入 hintType，且该类型仅配置了 1 个实例时自动回退匹配。
func (s *ConfigStore) FindProvider(ref string, hintType ProviderType) (*ProviderProfile, bool) {
	snap := s.Snapshot()
	return findProviderInSlice(snap.Providers, ref, hintType)
}

// MatchProviderForURL 根据远端 URL 匹配对应平台配置。
func (s *ConfigStore) MatchProviderForURL(rawURL string) (*ProviderProfile, bool) {
	snap := s.Snapshot()
	return MatchProviderForRemoteURL(snap.Providers, rawURL)
}

func findProviderInSlice(profiles []ProviderProfile, ref string, hintType ProviderType) (*ProviderProfile, bool) {
	if len(profiles) == 0 {
		return nil, false
	}
	q := strings.ToLower(strings.TrimSpace(ref))
	if q != "" {
		for _, p := range profiles {
			if strings.EqualFold(p.ID, q) {
				cp := NormalizeProviderProfile(p)
				return &cp, true
			}
		}
		for _, p := range profiles {
			if strings.EqualFold(p.Name, q) {
				cp := NormalizeProviderProfile(p)
				return &cp, true
			}
		}
	}

	targetType := ProviderType(strings.ToLower(strings.TrimSpace(string(hintType))))
	if targetType == "android" {
		targetType = ProviderAndroidGit
	}
	if targetType == "" && q != "" {
		alias := q
		if alias == "android" {
			alias = string(ProviderAndroidGit)
		}
		switch ProviderType(alias) {
		case ProviderGitHub, ProviderGitee, ProviderGitea, ProviderAndroidGit:
			targetType = ProviderType(alias)
		}
	}
	if targetType != "" {
		var matches []ProviderProfile
		for _, p := range profiles {
			if strings.EqualFold(string(p.Type), string(targetType)) {
				matches = append(matches, NormalizeProviderProfile(p))
			}
		}
		if len(matches) == 1 {
			cp := matches[0]
			return &cp, true
		}
	}
	return nil, false
}
