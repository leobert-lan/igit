package service

import (
	"fmt"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/provider"
	"github.com/leobert-lan/igit/internal/security"
	"github.com/leobert-lan/igit/internal/state"
)

// RemoteAuthOverride 允许前端在一次远端操作中传入临时（或验证后自动保存的）凭据与协议覆盖。
type RemoteAuthOverride struct {
	Remote        string `json:"remote,omitempty"`           // 目标远端名；留空表示应用于当前需要鉴权的远端
	User          string `json:"user,omitempty"`             // HTTPS 用户名
	Token         string `json:"token,omitempty"`            // HTTPS 密码或访问令牌
	SSHPassphrase string `json:"ssh_passphrase,omitempty"`   // SSH 私钥口令或 SSH 密码
	SSHKeyPath    string `json:"ssh_key_path,omitempty"`     // SSH 私钥路径（可选，空则按 host 兜底）
	SSHPersist    string `json:"ssh_persist,omitempty"`      // "session"(默认) | "vault" | "once"
	AddToSSHAgent bool   `json:"add_to_ssh_agent,omitempty"` // 验证通过后是否同步 ssh-add 到系统 ssh-agent
	AuthMode      string `json:"auth_mode,omitempty"`        // 本次临时指定推拉方式: "auto" | "pat" | "ssh"
	SaveAuthMode  string `json:"save_auth_mode,omitempty"`   // "" | "remote" | "provider"（成功后保存方式A偏好）
	SaveScope     string `json:"save_scope,omitempty"`       // "" (仅本次) | "repo" | "host"
	SaveUser      bool   `json:"save_user,omitempty"`        // 是否同时保存 HTTPS 用户名
}

// AuthChallenge 描述一次远端操作触发的凭据请求上下文，供 GUI 弹出凭据输入框。
type AuthChallenge struct {
	Operation          string   `json:"operation"` // "push" | "fetch" | "pull" | "tag_push" | "commit_push"
	RepoID             string   `json:"repo_id"`
	Remote             string   `json:"remote"`
	URL                string   `json:"url"`
	EffectiveURL       string   `json:"effective_url,omitempty"`
	Host               string   `json:"host,omitempty"`
	User               string   `json:"user,omitempty"`
	IsHTTPS            bool     `json:"is_https"`
	EffectiveIsHTTPS   bool     `json:"effective_is_https"`
	Kind               string   `json:"kind"` // "https" | "ssh_passphrase"
	HasSavedToken      bool     `json:"has_saved_token"`
	Prompt             string   `json:"prompt,omitempty"`
	Detail             string   `json:"detail"`
	SSHKeyPath         string   `json:"ssh_key_path,omitempty"`
	SSHKeyDisplay      string   `json:"ssh_key_display,omitempty"`
	SSHAgentAvailable  bool     `json:"ssh_agent_available,omitempty"`
	VaultInitialized   bool     `json:"vault_initialized"`
	VaultUnlocked      bool     `json:"vault_unlocked"`
	AltPATProviderID   string   `json:"alt_pat_provider_id,omitempty"`
	AltPATProviderName string   `json:"alt_pat_provider_name,omitempty"`
	AltPATAvailable    bool     `json:"alt_pat_available,omitempty"`
	AltHTTPSURL        string   `json:"alt_https_url,omitempty"`
	AltSSHURL          string   `json:"alt_ssh_url,omitempty"`
	CompletedRemotes   []string `json:"completed_remotes,omitempty"`
	RemainingRemotes   []string `json:"remaining_remotes,omitempty"`
	Committed          bool     `json:"committed,omitempty"`
	CommitOutput       string   `json:"commit_output,omitempty"`
}

// AuthRequiredError 是结构化错误，标识远端操作因缺少或失效凭据而中止，前端应弹出凭据输入框并重试。
type AuthRequiredError struct {
	Challenge AuthChallenge
	Err       error
}

func (e *AuthRequiredError) Error() string {
	if e.Challenge.Detail != "" {
		return e.Challenge.Detail
	}
	if e.Err != nil {
		return gitinfo.CleanAskPassOutput(e.Err.Error())
	}
	return "远端需要身份验证"
}

func (e *AuthRequiredError) Unwrap() error { return e.Err }

func lookupHostUser(hostUsers map[string]string, host string) string {
	if host == "" || hostUsers == nil {
		return ""
	}
	if u := hostUsers[host]; u != "" {
		return u
	}
	return hostUsers[strings.ToLower(host)]
}

func remoteDisplayURL(rd gitinfo.RemoteDetail, forPush bool) string {
	if forPush {
		if rd.PushURL != "" {
			return rd.PushURL
		}
		return rd.FetchURL
	}
	if rd.FetchURL != "" {
		return rd.FetchURL
	}
	return rd.PushURL
}

type resolvedRemoteAuth struct {
	GitExe           string
	Auth             gitinfo.GitAuthContext
	Applied          bool
	EffectiveIsHTTPS bool
	EffectiveURL     string
	UsedSavedSecret  bool
	SSHKeyID         string
	SSHSource        string // "session" | "vault" | "override" | ""
	MatchedProvider  *config.ProviderProfile
}

func overrideMatchesRemote(ov *RemoteAuthOverride, remoteName string) bool {
	if ov == nil {
		return false
	}
	r := strings.TrimSpace(ov.Remote)
	return r == "" || strings.EqualFold(r, remoteName)
}

func (s *Service) resolveAuthDetailed(repoID string, rd gitinfo.RemoteDetail, forPush bool, ov *RemoteAuthOverride) (resolvedRemoteAuth, error) {
	var cfgCopy config.Config
	var matchedProf *config.ProviderProfile
	var repoSnap *state.Repo
	remoteURL := remoteDisplayURL(rd, forPush)

	s.Read(func(cfg *config.Config, st *state.State) {
		cfgCopy = *cfg
		if p, ok := cfg.MatchProviderForRemoteURL(remoteURL); ok {
			cp := *p
			matchedProf = &cp
		}
		for _, r := range st.Repos {
			if r.ID == repoID {
				repoSnap = cloneRepo(r)
				break
			}
		}
	})

	ovMatches := overrideMatchesRemote(ov, rd.Name)

	// 1. 决定最终生效的认证/传输偏好（单次 override > 远端覆盖 > 平台偏好 > 默认跟随 URL）
	authMode, _ := cfgCopy.ResolveEffectiveAuthMode(repoID, rd.Name, matchedProf)
	applied := false
	if ovMatches && ov.AuthMode != "" {
		if m := config.NormalizeGitAuthMode(ov.AuthMode); m != "" {
			authMode = m
			applied = true
		}
	}

	effectiveIsHTTPS := rd.IsHTTPS
	rewriteToURL := ""
	baseURL := ""
	isAndroid := false
	if matchedProf != nil {
		baseURL = matchedProf.BaseURL
		isAndroid = matchedProf.Type == config.ProviderAndroidGit
	}

	if !isAndroid {
		if authMode == config.GitAuthModePAT && !rd.IsHTTPS {
			if u, ok := gitinfo.RewriteRemoteURLProtocol(remoteURL, "https", baseURL); ok && u != "" && u != remoteURL {
				effectiveIsHTTPS = true
				rewriteToURL = u
			}
		} else if authMode == config.GitAuthModeSSH && rd.IsHTTPS {
			if u, ok := gitinfo.RewriteRemoteURLProtocol(remoteURL, "ssh", baseURL); ok && u != "" && u != remoteURL {
				effectiveIsHTTPS = false
				rewriteToURL = u
			}
		}
	}

	effectiveURL := remoteURL
	if rewriteToURL != "" {
		effectiveURL = rewriteToURL
	}

	res := resolvedRemoteAuth{
		GitExe:           cfgCopy.GitExe,
		EffectiveIsHTTPS: effectiveIsHTTPS,
		EffectiveURL:     effectiveURL,
		MatchedProvider:  matchedProf,
	}

	// 2. 严格按最终协议分流：HTTPS 走 Token/PAT，SSH 走 SSH Key，两者彻底不串台
	if effectiveIsHTTPS {
		var user string
		// 若由 SSH 远端透明改写为 HTTPS，绝不沿用 SSH 的 "git" 用户名
		if rd.IsHTTPS && rewriteToURL == "" {
			user = rd.User
		}
		if user == "" {
			user = lookupHostUser(cfgCopy.HostUsers, rd.Host)
		}
		if user == "" && matchedProf != nil && matchedProf.Username != "" {
			user = matchedProf.Username
		}

		overrideHasToken := ovMatches && strings.TrimSpace(ov.Token) != ""
		token := cfgCopy.ResolveToken(repoID, rd.Name, rd.Host)
		if token == "" && matchedProf != nil && strings.TrimSpace(matchedProf.EncryptedToken) != "" && !overrideHasToken {
			dec, err := s.openSecret(matchedProf.EncryptedToken)
			if err != nil {
				return res, err
			}
			token = dec
		}

		auth := gitinfo.GitAuthContext{
			User:         user,
			Token:        token,
			RemoteURL:    remoteURL,
			RewriteToURL: rewriteToURL,
			ProbeAskPass: false,
		}
		usedSaved := auth.Token != ""
		if ovMatches {
			if u := strings.TrimSpace(ov.User); u != "" {
				auth.User = u
				applied = true
			}
			if tok := strings.TrimSpace(ov.Token); tok != "" {
				auth.Token = tok
				usedSaved = false
				applied = true
			}
		}

		if matchedProf != nil {
			if auth.User == "" && auth.Token != "" {
				switch matchedProf.Type {
				case config.ProviderGitea:
					auth.User = "token"
				case config.ProviderGitHub:
					auth.User = "x-access-token"
				case config.ProviderGitee:
					auth.User = "oauth2"
				}
			}
			if drv, err := provider.ForType(matchedProf.Type); err == nil {
				var meta *provider.AndroidMetaHeaders
				if matchedProf.Type == config.ProviderAndroidGit && forPush && repoSnap != nil {
					grp := strings.TrimSpace(repoSnap.Group)
					org := matchedProf.DefaultOwner
					if grp == "" {
						grp = provider.ClassifyAndroidGroup("", repoSnap.Name)
					}
					if org == "" {
						org = grp
					}
					meta = &provider.AndroidMetaHeaders{
						Group:       grp,
						TargetOrg:   org,
						DisplayName: repoSnap.Name,
						Description: strings.TrimSpace(repoSnap.Note),
					}
				}
				profForAuth := *matchedProf
				if auth.User != "" {
					profForAuth.Username = auth.User
				}
				cfgs, envMap, redacts := drv.BuildPushGitConfigs(profForAuth, auth.Token, meta)
				auth.ExtraGitConfigs = append(auth.ExtraGitConfigs, cfgs...)
				auth.Redactions = append(auth.Redactions, redacts...)
				if len(envMap) > 0 {
					if auth.ExtraEnv == nil {
						auth.ExtraEnv = make(map[string]string, len(envMap))
					}
					for k, v := range envMap {
						auth.ExtraEnv[k] = v
					}
				}
			}
		}

		res.Auth = auth
		res.Applied = applied
		res.UsedSavedSecret = usedSaved
		return res, nil
	}

	// SSH 分支：不读取 PAT，不因配过 PAT 而触发保险库解锁
	auth := gitinfo.GitAuthContext{
		RemoteURL:    remoteURL,
		RewriteToURL: rewriteToURL,
		ProbeAskPass: true,
	}
	if ovMatches && ov.SSHPassphrase != "" {
		auth.SSHPassphrase = ov.SSHPassphrase
		auth.ProbeAskPass = false
		res.SSHKeyID = security.NormalizeSSHKeyID(ov.SSHKeyPath)
		res.SSHSource = "override"
		applied = true
	} else {
		keyID, pass, src, vErr := s.lookupSSHPassphraseForRemote(&cfgCopy, rd.Host)
		if vErr != nil {
			return res, vErr
		}
		if pass != "" {
			auth.SSHPassphrase = pass
			auth.ProbeAskPass = false
			res.SSHKeyID = keyID
			res.SSHSource = src
			res.UsedSavedSecret = true
		}
	}

	res.Auth = auth
	res.Applied = applied
	return res, nil
}

// ResolveAuthForRemote 为指定仓库与远端解析鉴权上下文（严格按协议分流：HTTPS 走 Token/PAT，SSH 走 SSH Key；支持方式A临时改写）。
func (s *Service) ResolveAuthForRemote(repoID string, rd gitinfo.RemoteDetail, forPush bool, ov *RemoteAuthOverride) (string, gitinfo.GitAuthContext, bool, error) {
	res, err := s.resolveAuthDetailed(repoID, rd, forPush, ov)
	if err != nil {
		return res.GitExe, gitinfo.GitAuthContext{}, false, err
	}
	return res.GitExe, res.Auth, res.Applied, nil
}

func (s *Service) resolveAuthForRemote(repoID string, rd gitinfo.RemoteDetail, forPush bool) (string, gitinfo.GitAuthContext) {
	exe, auth, _, _ := s.ResolveAuthForRemote(repoID, rd, forPush, nil)
	return exe, auth
}

func (s *Service) persistVerifiedAuth(repoID string, rd gitinfo.RemoteDetail, res resolvedRemoteAuth, ov *RemoteAuthOverride) {
	if !overrideMatchesRemote(ov, rd.Name) {
		return
	}

	// 1. 按需持久化方式A的推拉偏好（远端级或平台级）
	if saveMode := strings.ToLower(strings.TrimSpace(ov.SaveAuthMode)); saveMode != "" && ov.AuthMode != "" {
		if norm := config.NormalizeGitAuthMode(ov.AuthMode); norm != "" {
			switch saveMode {
			case "remote":
				_ = s.SetRemoteAuthMode(repoID, rd.Name, norm)
			case "provider":
				if res.MatchedProvider != nil {
					pid := res.MatchedProvider.ID
					_ = s.MutateConfig(func(cfg *config.Config) error {
						for i := range cfg.Providers {
							if strings.EqualFold(cfg.Providers[i].ID, pid) {
								cfg.Providers[i].GitAuthMode = norm
								cfg.Providers[i] = config.NormalizeProviderProfile(cfg.Providers[i])
								break
							}
						}
						return nil
					})
				}
			}
		}
	}

	// 2. HTTPS 凭据持久化
	if res.EffectiveIsHTTPS {
		scope := strings.ToLower(strings.TrimSpace(ov.SaveScope))
		tok := strings.TrimSpace(ov.Token)
		user := strings.TrimSpace(ov.User)
		if scope != "repo" && scope != "host" {
			scope = ""
		}
		if scope == "" && !ov.SaveUser {
			return
		}
		if scope != "" && tok == "" && !ov.SaveUser {
			return
		}
		_ = s.ConfigureRemote(repoID, RemoteConfigInput{
			Remote:     rd.Name,
			User:       user,
			UpdateUser: (ov.SaveUser || scope != "") && user != "",
			Token: func() string {
				if scope != "" {
					return tok
				}
				return ""
			}(),
			Scope: scope,
		})
		return
	}

	// 3. SSH 口令持久化（默认写入会话缓存；可选存入保险库与加载至系统 ssh-agent）
	if ov.SSHPassphrase != "" {
		persist := strings.ToLower(strings.TrimSpace(ov.SSHPersist))
		if persist == "" {
			persist = "session"
		}
		keyID := strings.TrimSpace(ov.SSHKeyPath)
		if keyID == "" {
			keyID = res.SSHKeyID
		}
		if keyID == "" && rd.Host != "" {
			keyID = s.sshCache.HostKey(rd.Host)
		}
		if keyID == "" && rd.Host != "" {
			s.Read(func(cfg *config.Config, _ *state.State) {
				keyID = cfg.GetSSHHostKey(rd.Host)
			})
		}
		_, _, err := s.SaveSSHPassphrase(keyID, rd.Host, ov.SSHPassphrase, persist, ov.AddToSSHAgent)
		if err != nil && persist == "vault" {
			// 兜底：若验证后落盘保险库因锁定失败，仍保留本会话内存缓存，不丢口令
			_, _, _ = s.SaveSSHPassphrase(keyID, rd.Host, ov.SSHPassphrase, "session", ov.AddToSSHAgent)
		}
	}
}

func (s *Service) buildAuthRequiredErr(op, repoID string, rd gitinfo.RemoteDetail, forPush bool, res resolvedRemoteAuth, rawErr error, completed, remaining []string) error {
	if rawErr == nil {
		return nil
	}
	info, ok := gitinfo.ClassifyGitAuthError(rawErr.Error(), res.EffectiveIsHTTPS)
	if !ok {
		cleaned := gitinfo.CleanAskPassOutput(rawErr.Error())
		if cleaned != rawErr.Error() {
			return fmt.Errorf("%s", cleaned)
		}
		return rawErr
	}

	// 若未传 override 但旧的会话内存 SSH 缓存验证失败，自动清理失效缓存避免死循环
	if info.Kind == gitinfo.AuthFailureSSHPassphrase && res.SSHSource == "session" && res.SSHKeyID != "" {
		s.sshCache.Delete(res.SSHKeyID)
	}

	keyPath := strings.TrimSpace(info.SSHKeyPath)
	if keyPath == "" {
		keyPath = res.SSHKeyID
	}
	if keyPath == "" && rd.Host != "" {
		keyPath = s.sshCache.HostKey(rd.Host)
	}
	var cfgCopy config.Config
	s.Read(func(cfg *config.Config, _ *state.State) {
		cfgCopy = *cfg
		if keyPath == "" && rd.Host != "" {
			keyPath = cfg.GetSSHHostKey(rd.Host)
		}
	})
	if info.SSHKeyPath != "" && rd.Host != "" {
		s.sshCache.RecordHostKey(rd.Host, info.SSHKeyPath)
	}

	vStatus := s.GetVaultStatus()
	summary := s.InspectRemoteAuthStatus(repoID, rd, &cfgCopy)

	ch := AuthChallenge{
		Operation:         op,
		RepoID:            repoID,
		Remote:            rd.Name,
		URL:               remoteDisplayURL(rd, forPush),
		EffectiveURL:      res.EffectiveURL,
		Host:              rd.Host,
		User:              res.Auth.User,
		IsHTTPS:           rd.IsHTTPS,
		EffectiveIsHTTPS:  res.EffectiveIsHTTPS,
		Kind:              string(info.Kind),
		HasSavedToken:     res.UsedSavedSecret,
		Prompt:            info.Prompt,
		Detail:            info.Detail,
		SSHKeyPath:        keyPath,
		SSHKeyDisplay:     gitinfo.ShortSSHKeyPath(keyPath),
		VaultInitialized:  vStatus.Initialized,
		VaultUnlocked:     vStatus.Unlocked,
		AltHTTPSURL:       summary.AltHTTPSURL,
		AltSSHURL:         summary.AltSSHURL,
		CompletedRemotes:  completed,
		RemainingRemotes:  remaining,
	}
	if info.Kind == gitinfo.AuthFailureSSHPassphrase {
		ch.SSHAgentAvailable = gitinfo.SSHAgentAvailable()
		if summary.CanSwitchToHTTPS && summary.TokenSource != "" {
			ch.AltPATAvailable = true
			ch.AltPATProviderID = summary.ProviderID
			if summary.ProviderName != "" {
				ch.AltPATProviderName = summary.ProviderName
			} else if rd.Host != "" {
				ch.AltPATProviderName = rd.Host
			}
		}
	}

	return &AuthRequiredError{
		Challenge: ch,
		Err:       rawErr,
	}
}

func (s *Service) gitExe() string {
	var exe string
	s.Read(func(cfg *config.Config, _ *state.State) { exe = cfg.GitExe })
	return exe
}

// IgnoreAdd 将模式追加至仓库 .gitignore 并刷新状态。
func (s *Service) IgnoreAdd(repoID string, patterns []string) ([]string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	added, err := gitinfo.AppendIgnore(r.Path, patterns)
	if err != nil {
		return nil, err
	}
	_, _ = s.RefreshRepo(repoID)
	return added, nil
}

// CommitAll 执行 git add -A && git commit -m 并刷新状态。
func (s *Service) CommitAll(repoID, message string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", fmt.Errorf("提交说明不能为空")
	}
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitCommitAll(r.Path, s.gitExe(), message)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// FetchRepo 抓取指定远端或全部远端并刷新状态。
func (s *Service) FetchRepo(repoID, remoteName string) (string, error) {
	return s.FetchRepoOpts(repoID, remoteName, false)
}

// FetchRepoOpts 抓取指定远端或全部远端（支持 --prune）并刷新状态。
func (s *Service) FetchRepoOpts(repoID, remoteName string, prune bool) (string, error) {
	return s.FetchRepoWithAuth(repoID, remoteName, prune, nil)
}

// FetchRepoWithAuth 抓取指定远端或全部远端，支持临时凭据覆盖并在鉴权失败时返回结构化 AuthRequiredError。
func (s *Service) FetchRepoWithAuth(repoID, remoteName string, prune bool, override *RemoteAuthOverride) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()
	remotes, err := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	if err != nil {
		return "", err
	}
	if len(remotes) == 0 {
		return "", fmt.Errorf("尚未配置远端")
	}

	var targets []gitinfo.RemoteDetail
	if strings.TrimSpace(remoteName) != "" {
		for _, rd := range remotes {
			if strings.EqualFold(rd.Name, remoteName) {
				targets = append(targets, rd)
				break
			}
		}
		if len(targets) == 0 {
			return "", fmt.Errorf("未找到远端: %s", remoteName)
		}
	} else {
		targets = remotes
	}

	var msgs []string
	var completed []string
	for i, rd := range targets {
		res, aerr := s.resolveAuthDetailed(r.ID, rd, false, override)
		if aerr != nil {
			if len(completed) > 0 {
				_, _ = s.RefreshRepo(repoID)
			}
			return "", aerr
		}
		out, ferr := gitinfo.GitFetchCapturedOpts(r.Path, res.GitExe, rd.Name, prune, res.Auth)
		if ferr != nil {
			if len(completed) > 0 {
				_, _ = s.RefreshRepo(repoID)
			}
			remaining := make([]string, 0, len(targets)-i)
			for _, rem := range targets[i:] {
				remaining = append(remaining, rem.Name)
			}
			return "", s.buildAuthRequiredErr("fetch", r.ID, rd, false, res, ferr, completed, remaining)
		}
		if res.Applied {
			s.persistVerifiedAuth(r.ID, rd, res, override)
		}
		completed = append(completed, rd.Name)
		if out != "" {
			msgs = append(msgs, out)
		}
	}
	_, _ = s.RefreshRepo(repoID)
	return strings.Join(msgs, "\n"), nil
}

// PullRepoFFOnly 在工作区干净且无分叉时执行 git pull --ff-only。
func (s *Service) PullRepoFFOnly(repoID, remoteName string) (string, error) {
	return s.PullRepoFFOnlyWithAuth(repoID, remoteName, nil)
}

// PullRepoFFOnlyWithAuth 执行 git pull --ff-only，支持临时凭据覆盖与结构化鉴权挑战。
func (s *Service) PullRepoFFOnlyWithAuth(repoID, remoteName string, override *RemoteAuthOverride) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()

	// 先检查实时工作区状态，防止脏工作区误拉取
	changes, err := gitinfo.GetWorkingChanges(r.Path, gitExe)
	if err == nil && changes != nil {
		if len(changes.Staged)+len(changes.Unstaged)+len(changes.Untracked) > 0 {
			return "", fmt.Errorf("工作区有未提交改动，已拦截 pull")
		}
	}

	remotes, err := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	if err != nil {
		return "", err
	}
	if len(remotes) == 0 {
		return "", fmt.Errorf("尚未配置远端")
	}

	up, err := gitinfo.GetUpstreamInfo(r.Path, gitExe)
	if err != nil {
		return "", err
	}
	if up.Branch == "" || up.Branch == "HEAD" {
		return "", fmt.Errorf("当前处于游离 HEAD 状态，无法 pull")
	}

	var target gitinfo.RemoteDetail
	found := false
	if strings.TrimSpace(remoteName) != "" {
		for _, rd := range remotes {
			if strings.EqualFold(rd.Name, remoteName) {
				target = rd
				found = true
				break
			}
		}
	} else if up.HasUpstream {
		for _, rd := range remotes {
			if strings.HasPrefix(up.Upstream, rd.Name+"/") {
				target = rd
				found = true
				break
			}
		}
	}
	if !found {
		target = remotes[0]
	}

	res, aerr := s.resolveAuthDetailed(r.ID, target, false, override)
	if aerr != nil {
		return "", aerr
	}
	// 先做一次快速拓扑预检，若已分叉给出清晰拦截提示
	ahead, behind, hasRef, chkErr := gitinfo.CheckFastForwardStatus(r.Path, res.GitExe, target.Name, up.Branch)
	if chkErr == nil && hasRef && ahead > 0 && behind > 0 {
		return "", fmt.Errorf("本地与远端已分叉 (↑%d ↓%d)，--ff-only 已拦截合并", ahead, behind)
	}

	out, err := gitinfo.GitPullFFOnlyCaptured(r.Path, res.GitExe, target.Name, up.Branch, res.Auth)
	if err != nil {
		return "", s.buildAuthRequiredErr("pull", r.ID, target, false, res, err, nil, []string{target.Name})
	}
	if res.Applied {
		s.persistVerifiedAuth(r.ID, target, res, override)
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// PushRepo 向勾选的一个或多个远端推送当前分支。
func (s *Service) PushRepo(repoID string, remoteNames []string) (string, error) {
	return s.PushRepoWithAuth(repoID, remoteNames, false, nil)
}

// PushRepoOpts 向勾选的一个或多个远端推送当前分支（可选附带 --tags）。
func (s *Service) PushRepoOpts(repoID string, remoteNames []string, withTags bool) (string, error) {
	return s.PushRepoWithAuth(repoID, remoteNames, withTags, nil)
}

// PushRepoWithAuth 向勾选的一个或多个远端推送当前分支，支持临时凭据覆盖并在鉴权失败时返回结构化 AuthRequiredError。
func (s *Service) PushRepoWithAuth(repoID string, remoteNames []string, withTags bool, override *RemoteAuthOverride) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()
	remotes, err := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	if err != nil {
		return "", err
	}
	if len(remotes) == 0 {
		return "", fmt.Errorf("尚未配置远端")
	}

	up, err := gitinfo.GetUpstreamInfo(r.Path, gitExe)
	if err != nil {
		return "", err
	}
	if up.Branch == "" || up.Branch == "HEAD" {
		return "", fmt.Errorf("当前处于游离 HEAD 状态，无法 push")
	}

	var targets []gitinfo.RemoteDetail
	if len(remoteNames) == 0 {
		targets = []gitinfo.RemoteDetail{remotes[0]}
	} else {
		for _, want := range remoteNames {
			for _, rd := range remotes {
				if strings.EqualFold(rd.Name, strings.TrimSpace(want)) {
					targets = append(targets, rd)
					break
				}
			}
		}
	}
	if len(targets) == 0 {
		return "", fmt.Errorf("未匹配到目标远端")
	}

	var msgs []string
	var completed []string
	for i, rd := range targets {
		res, aerr := s.resolveAuthDetailed(r.ID, rd, true, override)
		if aerr != nil {
			if len(completed) > 0 {
				_, _ = s.RefreshRepo(repoID)
			}
			return "", aerr
		}
		var extra []string
		if !up.HasUpstream && i == 0 {
			extra = append(extra, "-u")
		}
		if withTags {
			extra = append(extra, "--tags")
		}
		out, perr := gitinfo.GitPushCaptured(r.Path, res.GitExe, rd.Name, up.Branch, extra, res.Auth)
		if perr != nil {
			if len(completed) > 0 {
				_, _ = s.RefreshRepo(repoID)
			}
			remaining := make([]string, 0, len(targets)-i)
			for _, rem := range targets[i:] {
				remaining = append(remaining, rem.Name)
			}
			return "", s.buildAuthRequiredErr("push", r.ID, rd, true, res, perr, completed, remaining)
		}
		if res.Applied {
			s.persistVerifiedAuth(r.ID, rd, res, override)
		}
		completed = append(completed, rd.Name)
		if out != "" {
			msgs = append(msgs, out)
		}
	}
	_, _ = s.RefreshRepo(repoID)
	return strings.Join(msgs, "\n"), nil
}

// CheckoutBranch 执行分支切换（保留向后兼容签名）。
func (s *Service) CheckoutBranch(repoID, branch, remoteRef string, confirmedTwice bool) (string, error) {
	return s.CheckoutBranchOpts(repoID, branch, remoteRef, confirmedTwice, false)
}

// CheckoutBranchOpts 执行分支切换（支持先自动 Stash 工作区再切换）。
func (s *Service) CheckoutBranchOpts(repoID, branch, remoteRef string, confirmed bool, stashFirst bool) (string, error) {
	if !confirmed {
		return "", fmt.Errorf("分支切换必须经过确认")
	}
	branch = strings.TrimSpace(branch)
	remoteRef = strings.TrimSpace(remoteRef)
	if branch == "" {
		return "", fmt.Errorf("分支名不能为空")
	}
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()

	if stashFirst {
		if _, serr := gitinfo.GitStashPush(r.Path, gitExe, "auto-stash before checkout "+branch, true); serr != nil {
			return "", serr
		}
	}

	var (
		msg string
		err error
	)
	if remoteRef != "" {
		msg, err = gitinfo.GitCheckoutRemoteTrack(r.Path, gitExe, branch, remoteRef)
	} else {
		msg, err = gitinfo.GitCheckoutBranch(r.Path, gitExe, branch)
	}
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return msg, nil
}

// AddRemote 为仓库添加远端并刷新。
func (s *Service) AddRemote(repoID, name, rawURL string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.AddRemote(r.Path, s.gitExe(), strings.TrimSpace(name), strings.TrimSpace(rawURL)); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// RemoveRemote 删除仓库远端并刷新。
func (s *Service) RemoveRemote(repoID, name string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.RemoveRemote(r.Path, s.gitExe(), strings.TrimSpace(name)); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// RemoteConfigInput 描述远端用户名与加密 Token 更新参数。
type RemoteConfigInput struct {
	Remote     string `json:"remote"`
	User       string `json:"user"`
	UpdateUser bool   `json:"update_user"`
	Token      string `json:"token"`
	Scope      string `json:"scope"` // "repo" | "host"
	ClearToken bool   `json:"clear_token"`
}

// ConfigureRemote 更新远端 HTTPS 用户名与加密访问令牌。
func (s *Service) ConfigureRemote(repoID string, in RemoteConfigInput) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()
	remotes, err := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	if err != nil {
		return err
	}
	var target *gitinfo.RemoteDetail
	for i := range remotes {
		if strings.EqualFold(remotes[i].Name, strings.TrimSpace(in.Remote)) {
			target = &remotes[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf("未找到远端: %s", in.Remote)
	}

	if in.UpdateUser && target.IsHTTPS {
		if _, _, err := gitinfo.SetRemoteUser(r.Path, gitExe, target.Name, in.User); err != nil {
			return err
		}
	}

	if in.ClearToken || strings.TrimSpace(in.Token) != "" || (in.UpdateUser && target.Host != "" && strings.TrimSpace(in.User) != "") {
		err = s.MutateConfig(func(cfg *config.Config) error {
			if in.UpdateUser && target.Host != "" && strings.TrimSpace(in.User) != "" {
				if cfg.HostUsers == nil {
					cfg.HostUsers = map[string]string{}
				}
				cfg.HostUsers[strings.ToLower(target.Host)] = strings.TrimSpace(in.User)
			}
			if in.ClearToken {
				if in.Scope == "host" && target.Host != "" {
					return cfg.SetHostToken(target.Host, "")
				}
				return cfg.SetRepoToken(r.ID, target.Name, "")
			}
			if tok := strings.TrimSpace(in.Token); tok != "" {
				if in.Scope == "host" && target.Host != "" {
					return cfg.SetHostToken(target.Host, tok)
				}
				return cfg.SetRepoToken(r.ID, target.Name, tok)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}

	_, _ = s.RefreshRepo(repoID)
	return nil
}
