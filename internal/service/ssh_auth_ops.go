package service

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/security"
	"github.com/leobert-lan/igit/internal/state"
)

// SSHKeyEntry 描述一把已缓存或存入保险库的 SSH 私钥口令条目（绝不包含明文口令）。
type SSHKeyEntry struct {
	KeyID       string   `json:"key_id"`
	DisplayPath string   `json:"display_path"`
	InSession   bool     `json:"in_session"`
	InVault     bool     `json:"in_vault"`
	Hosts       []string `json:"hosts,omitempty"`
}

// RemoteAuthSummary 描述单个远端当前的传输协议、凭据来源与可切换选项（供 GUI / REPL 准确展示）。
type RemoteAuthSummary struct {
	Protocol          string `json:"protocol"`                     // "https" | "ssh"（.git/config 原始协议）
	EffectiveProtocol string `json:"effective_protocol"`           // "https" | "ssh"（方式A生效后的实际协议）
	AuthMode          string `json:"auth_mode"`                    // "auto" | "pat" | "ssh"（当前生效策略）
	AuthModeSource    string `json:"auth_mode_source"`             // "remote" | "provider" | "default"
	RemoteAuthMode    string `json:"remote_auth_mode,omitempty"`   // 远端显式覆盖值（空串表示继承）
	TokenSource       string `json:"token_source"`                 // "repo" | "host" | "provider" | ""
	ProviderID        string `json:"provider_id,omitempty"`
	ProviderName      string `json:"provider_name,omitempty"`
	ProviderHasToken  bool   `json:"provider_has_token,omitempty"`
	ProviderAuthMode  string `json:"provider_auth_mode,omitempty"`
	PATState          string `json:"pat_state"`                    // "ready" | "vault_locked" | "none"
	SSHState          string `json:"ssh_state"`                    // "session" | "vault" | "vault_locked" | "none"
	SSHKeyID          string `json:"ssh_key_id,omitempty"`
	SSHKeyDisplay     string `json:"ssh_key_display,omitempty"`
	CanSwitchToHTTPS  bool   `json:"can_switch_to_https,omitempty"`
	CanSwitchToSSH    bool   `json:"can_switch_to_ssh,omitempty"`
	AltHTTPSURL       string `json:"alt_https_url,omitempty"`
	AltSSHURL         string `json:"alt_ssh_url,omitempty"`
}

// ListSSHKeys 返回所有已缓存在会话或保险库中的 SSH 私钥口令摘要，以及 ssh-agent 可用性。
func (s *Service) ListSSHKeys() ([]SSHKeyEntry, bool) {
	s.SyncFromDiskIfChanged()

	var vaultKeys []string
	hostByKey := map[string][]string{}
	seenHost := map[string]bool{}
	addHost := func(k, h string) {
		k = security.NormalizeSSHKeyID(k)
		h = strings.ToLower(strings.TrimSpace(h))
		if k == "" || h == "" {
			return
		}
		sig := k + "|" + h
		if seenHost[sig] {
			return
		}
		seenHost[sig] = true
		hostByKey[k] = append(hostByKey[k], h)
	}

	s.Read(func(cfg *config.Config, _ *state.State) {
		vaultKeys = cfg.ListSavedSSHKeys()
		for h, k := range cfg.SSHHostKeys {
			addHost(k, h)
		}
	})

	sessionKeys := s.sshCache.ListKeys()
	allMap := map[string]*SSHKeyEntry{}
	ensure := func(k string) *SSHKeyEntry {
		k = security.NormalizeSSHKeyID(k)
		if k == "" {
			return nil
		}
		if e, ok := allMap[k]; ok {
			return e
		}
		e := &SSHKeyEntry{
			KeyID:       k,
			DisplayPath: gitinfo.ShortSSHKeyPath(k),
		}
		allMap[k] = e
		return e
	}
	for _, k := range sessionKeys {
		if e := ensure(k); e != nil {
			e.InSession = true
		}
	}
	for _, k := range vaultKeys {
		if e := ensure(k); e != nil {
			e.InVault = true
		}
	}

	out := make([]SSHKeyEntry, 0, len(allMap))
	for k, e := range allMap {
		if hs := hostByKey[k]; len(hs) > 0 {
			sort.Strings(hs)
			e.Hosts = hs
		} else if strings.HasPrefix(k, "host:") {
			e.Hosts = []string{strings.TrimPrefix(k, "host:")}
		}
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].KeyID < out[j].KeyID })
	return out, gitinfo.SSHAgentAvailable()
}

// SaveSSHPassphrase 保存 SSH 私钥口令到会话内存和/或保险库，并可选同步加载至系统 ssh-agent。
// persist: "session"（默认）| "vault" | "once"
func (s *Service) SaveSSHPassphrase(keyID, host, passphrase, persist string, addToAgent bool) (agentAdded bool, agentErr string, err error) {
	if passphrase == "" {
		return false, "", fmt.Errorf("SSH 口令不能为空")
	}
	k := security.NormalizeSSHKeyID(keyID)
	h := strings.ToLower(strings.TrimSpace(host))
	if k == "" && h != "" {
		k = "host:" + h
	}
	if k == "" {
		return false, "", fmt.Errorf("缺少 SSH 私钥路径或主机标识")
	}
	mode := strings.ToLower(strings.TrimSpace(persist))
	if mode == "" {
		mode = "session"
	}

	if mode == "session" || mode == "vault" {
		s.sshCache.Set(k, h, passphrase)
	} else if h != "" {
		s.sshCache.RecordHostKey(h, k)
	}

	if mode == "vault" {
		enc, serr := s.sealSecret(passphrase)
		if serr != nil {
			return false, "", serr
		}
		if merr := s.MutateConfig(func(cfg *config.Config) error {
			cfg.SetSSHPassphraseCipher(k, enc)
			if h != "" {
				cfg.SetSSHHostKey(h, k)
			}
			return nil
		}); merr != nil {
			return false, "", merr
		}
	} else if h != "" && !strings.HasPrefix(k, "host:") {
		// 记录非敏感的 host -> keyPath 映射，便于后续定位
		_ = s.MutateConfig(func(cfg *config.Config) error {
			if cfg.GetSSHHostKey(h) != k {
				cfg.SetSSHHostKey(h, k)
			}
			return nil
		})
	}

	if addToAgent && !strings.HasPrefix(k, "host:") {
		if aerr := gitinfo.AddSSHKeyToAgent(k, passphrase, ""); aerr != nil {
			agentErr = aerr.Error()
		} else {
			agentAdded = true
		}
	}
	return agentAdded, agentErr, nil
}

// DeleteSSHPassphrase 清除指定私钥在会话内存和/或保险库中的口令。
// scope: "session" | "vault" | "all"（默认）
func (s *Service) DeleteSSHPassphrase(keyID, scope string) error {
	k := security.NormalizeSSHKeyID(keyID)
	if k == "" {
		return fmt.Errorf("私钥标识不能为空")
	}
	sc := strings.ToLower(strings.TrimSpace(scope))
	if sc == "" {
		sc = "all"
	}
	if sc == "session" || sc == "all" {
		s.sshCache.Delete(k)
	}
	if sc == "vault" || sc == "all" {
		return s.MutateConfig(func(cfg *config.Config) error {
			cfg.SetSSHPassphraseCipher(k, "")
			return nil
		})
	}
	return nil
}

// ClearAllSSHSessionCache 立即清空内存中的所有 SSH 会话口令缓存。
func (s *Service) ClearAllSSHSessionCache() {
	if s.sshCache != nil {
		s.sshCache.ClearAll()
	}
}

// SetRemoteAuthMode 设置或清除指定仓库远端的推拉方式覆盖（"" 继承平台，"auto" | "pat" | "ssh"）。
func (s *Service) SetRemoteAuthMode(repoID, remoteName, mode string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	remoteName = strings.TrimSpace(remoteName)
	if remoteName == "" {
		return fmt.Errorf("远端名不能为空")
	}
	rawMode := strings.TrimSpace(mode)
	norm := config.NormalizeGitAuthMode(rawMode)
	if rawMode != "" && norm == "" {
		return fmt.Errorf("无效的推拉方式: %s", mode)
	}
	if err := s.MutateConfig(func(cfg *config.Config) error {
		cfg.SetRemoteAuthMode(r.ID, remoteName, norm)
		return nil
	}); err != nil {
		return err
	}
	return nil
}

// SwitchRemoteProtocol 方式B：将仓库指定远端的 URL 在 SSH 与 HTTPS 之间持久化切换（修改 .git/config）。
func (s *Service) SwitchRemoteProtocol(repoID, remoteName, targetProto string) (oldURL, newURL string, err error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	targetProto = strings.ToLower(strings.TrimSpace(targetProto))
	if targetProto != "https" && targetProto != "ssh" {
		return "", "", fmt.Errorf("不支持的目标协议: %s", targetProto)
	}

	var gitExe string
	var cfgCopy config.Config
	s.Read(func(cfg *config.Config, _ *state.State) {
		gitExe = cfg.GitExe
		cfgCopy = *cfg
	})

	remotes, err := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	if err != nil {
		return "", "", err
	}
	var target *gitinfo.RemoteDetail
	for i := range remotes {
		if strings.EqualFold(remotes[i].Name, strings.TrimSpace(remoteName)) {
			target = &remotes[i]
			break
		}
	}
	if target == nil {
		return "", "", fmt.Errorf("未找到远端: %s", remoteName)
	}

	curURL := target.FetchURL
	if curURL == "" {
		curURL = target.PushURL
	}
	baseURL := ""
	if p, matched := cfgCopy.MatchProviderForRemoteURL(curURL); matched {
		if p.Type == config.ProviderAndroidGit {
			return "", "", fmt.Errorf("AndroidGit 仅支持 HTTP/HTTPS 协议")
		}
		baseURL = p.BaseURL
	}

	converted, ok := gitinfo.RewriteRemoteURLProtocol(curURL, targetProto, baseURL)
	if !ok || converted == "" {
		return "", "", fmt.Errorf("无法将该远端地址转换为 %s: %s", strings.ToUpper(targetProto), curURL)
	}
	if converted == curURL {
		return curURL, converted, nil
	}

	if err := gitinfo.SetRemoteURL(r.Path, gitExe, target.Name, converted); err != nil {
		return "", "", err
	}
	if target.PushURL != "" && target.PushURL != target.FetchURL {
		if pushConv, pok := gitinfo.RewriteRemoteURLProtocol(target.PushURL, targetProto, baseURL); pok && pushConv != "" {
			_ = gitinfo.SetRemotePushURL(r.Path, gitExe, target.Name, pushConv)
		}
	}
	_, _ = s.RefreshRepo(repoID)
	return curURL, converted, nil
}

// lookupSSHPassphraseForRemote 仅当内存中已缓存或保险库中确有该 host 的加密 SSH 口令时返回口令。
// 返回 vaultErr 时说明该 host 在保险库中存过 SSH 口令，但当前保险库尚未解锁。
func (s *Service) lookupSSHPassphraseForRemote(cfg *config.Config, host string) (keyID, passphrase, source string, vaultErr error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return "", "", "", nil
	}

	// 1. 优先查进程内存会话缓存（零开销，不触发保险库解锁）
	if k, pass, ok := s.sshCache.LookupByHost(h); ok {
		return k, pass, "session", nil
	}

	// 2. 按候选 keyID 查内存缓存与保险库密文
	cands := []string{}
	addCand := func(k string) {
		k = security.NormalizeSSHKeyID(k)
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
	addCand(s.sshCache.HostKey(h))
	addCand(cfg.GetSSHHostKey(h))
	addCand("host:" + h)

	for _, k := range cands {
		if pass, ok := s.sshCache.Get(k); ok {
			return k, pass, "session", nil
		}
	}
	for _, k := range cands {
		cipher := cfg.GetSSHPassphraseCipher(k)
		if cipher == "" {
			continue
		}
		plain, err := s.openSecret(cipher)
		if err != nil {
			var vErr *VaultRequiredError
			if errors.As(err, &vErr) {
				return k, "", "vault_locked", err
			}
			continue
		}
		if plain != "" {
			s.sshCache.Set(k, h, plain)
			return k, plain, "vault", nil
		}
	}
	return "", "", "", nil
}

// InspectRemoteAuthStatus 汇总单个远端的协议、凭据来源与切换能力（绝不触发解锁、不返回明文）。
func (s *Service) InspectRemoteAuthStatus(repoID string, rd gitinfo.RemoteDetail, cfg *config.Config) RemoteAuthSummary {
	remoteURL := remoteDisplayURL(rd, true)
	proto := "ssh"
	if rd.IsHTTPS {
		proto = "https"
	}

	var prof *config.ProviderProfile
	if p, ok := cfg.MatchProviderForRemoteURL(remoteURL); ok {
		prof = p
	}

	authMode, modeSource := cfg.ResolveEffectiveAuthMode(repoID, rd.Name, prof)
	remoteOverride := cfg.GetRemoteAuthMode(repoID, rd.Name)

	baseURL := ""
	isAndroid := false
	if prof != nil {
		baseURL = prof.BaseURL
		isAndroid = prof.Type == config.ProviderAndroidGit
	}

	altHTTPS, canHTTPS := "", false
	altSSH, canSSH := "", false
	if !isAndroid {
		if !rd.IsHTTPS {
			if u, ok := gitinfo.RewriteRemoteURLProtocol(remoteURL, "https", baseURL); ok && u != remoteURL {
				altHTTPS = u
				canHTTPS = true
			}
		} else {
			if u, ok := gitinfo.RewriteRemoteURLProtocol(remoteURL, "ssh", baseURL); ok && u != remoteURL {
				altSSH = u
				canSSH = true
			}
		}
	}

	effectiveProto := proto
	if authMode == config.GitAuthModePAT && !rd.IsHTTPS && canHTTPS {
		effectiveProto = "https"
	} else if authMode == config.GitAuthModeSSH && rd.IsHTTPS && canSSH {
		effectiveProto = "ssh"
	}

	// PAT 状态
	tokenSource := ""
	patState := "none"
	vStatus := s.vault.Status(cfg.Vault)
	if cfg.GetRepoToken(repoID, rd.Name) != "" {
		tokenSource = "repo"
		patState = "ready"
	} else if rd.Host != "" && cfg.GetHostToken(rd.Host) != "" {
		tokenSource = "host"
		patState = "ready"
	} else if prof != nil && strings.TrimSpace(prof.EncryptedToken) != "" {
		tokenSource = "provider"
		if security.IsVaultCiphertext(prof.EncryptedToken) && !vStatus.Unlocked {
			patState = "vault_locked"
		} else {
			patState = "ready"
		}
	}

	// SSH 状态
	sshState := "none"
	sshKeyID := ""
	if rd.Host != "" {
		h := strings.ToLower(strings.TrimSpace(rd.Host))
		if k, _, ok := s.sshCache.LookupByHost(h); ok {
			sshState = "session"
			sshKeyID = k
		} else {
			cands := []string{
				s.sshCache.HostKey(h),
				cfg.GetSSHHostKey(h),
				"host:" + h,
			}
			for _, rawK := range cands {
				k := security.NormalizeSSHKeyID(rawK)
				if k == "" {
					continue
				}
				if sshKeyID == "" && !strings.HasPrefix(k, "host:") {
					sshKeyID = k
				}
				if s.sshCache.Has(k) {
					sshState = "session"
					sshKeyID = k
					break
				}
				if cipher := cfg.GetSSHPassphraseCipher(k); cipher != "" {
					sshKeyID = k
					if security.IsVaultCiphertext(cipher) && !vStatus.Unlocked {
						sshState = "vault_locked"
					} else {
						sshState = "vault"
					}
					break
				}
			}
		}
	}

	sum := RemoteAuthSummary{
		Protocol:          proto,
		EffectiveProtocol: effectiveProto,
		AuthMode:          authMode,
		AuthModeSource:    modeSource,
		RemoteAuthMode:    remoteOverride,
		TokenSource:       tokenSource,
		PATState:          patState,
		SSHState:          sshState,
		SSHKeyID:          sshKeyID,
		SSHKeyDisplay:     gitinfo.ShortSSHKeyPath(sshKeyID),
		CanSwitchToHTTPS:  canHTTPS,
		CanSwitchToSSH:    canSSH,
		AltHTTPSURL:       altHTTPS,
		AltSSHURL:         altSSH,
	}
	if prof != nil {
		sum.ProviderID = prof.ID
		sum.ProviderName = prof.Name
		sum.ProviderHasToken = strings.TrimSpace(prof.EncryptedToken) != ""
		sum.ProviderAuthMode = prof.ResolvedGitAuthMode()
	}
	return sum
}
