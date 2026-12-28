package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/provider"
	"github.com/leobert-lan/igit/internal/state"
)

// SharePlan 描述针对某个本地仓库分享到指定平台前的完整预检与默认建议。
type SharePlan struct {
	RepoID               string                         `json:"repo_id"`
	RepoName             string                         `json:"repo_name"`
	RepoPath             string                         `json:"repo_path"`
	CurrentBranch        string                         `json:"current_branch"`
	LocalBranches        []string                       `json:"local_branches"`
	HasCommits           bool                           `json:"has_commits"`
	IsDirty              bool                           `json:"is_dirty"`
	ExistingRemotes      []gitinfo.RemoteDetail         `json:"existing_remotes"`
	Profile              ProviderSummary                `json:"profile"`
	VaultInitialized     bool                           `json:"vault_initialized"`
	VaultLocked          bool                           `json:"vault_locked"`
	SuggestedOwner       string                         `json:"suggested_owner"`
	SuggestedName        string                         `json:"suggested_name"`
	SuggestedDescription string                         `json:"suggested_description,omitempty"`
	SuggestedPrivate     bool                           `json:"suggested_private"`
	SuggestedRemoteName  string                         `json:"suggested_remote_name"`
	SuggestedProtocol    string                         `json:"suggested_protocol"`
	SuggestedNamespace   string                         `json:"suggested_namespace,omitempty"`
	SuggestedGroup       string                         `json:"suggested_group,omitempty"`
	SuggestedTargetOrg   string                         `json:"suggested_target_org,omitempty"`
	SuggestedDisplayName string                         `json:"suggested_display_name,omitempty"`
	SuggestedSyncerMeta  bool                           `json:"suggested_syncer_meta"`
	Owners               []provider.OwnerOption         `json:"owners,omitempty"`
	RemoteCheck          *provider.RemoteRepoCheck      `json:"remote_check,omitempty"`
	ExistingSyncerMeta   *provider.SyncerMetadataEnvelope `json:"existing_syncer_meta,omitempty"`
	PublicZoneWarning    string                         `json:"public_zone_warning,omitempty"`
}

// ShareExecuteRequest 描述执行一键分享（建仓 + 绑远端 + 安全推送 + 可选 syncer-meta）的完整参数。
type ShareExecuteRequest struct {
	RepoID               string `json:"repo_id"`
	ProfileID            string `json:"profile_id"`
	Owner                string `json:"owner"`
	RepoName             string `json:"repo_name"`
	Description          string `json:"description,omitempty"`
	Private              bool   `json:"private"`
	RemoteName           string `json:"remote_name"`
	Protocol             string `json:"protocol,omitempty"`              // "https" | "ssh"
	OnRemoteRepoExists   string `json:"on_remote_repo_exists,omitempty"` // "abort" | "attach"
	OverwriteLocalRemote bool   `json:"overwrite_local_remote,omitempty"`
	PushMode             string `json:"push_mode,omitempty"` // "current" | "all" | "none"
	PushTags             bool   `json:"push_tags,omitempty"`
	AllowPublicConfirmed bool   `json:"allow_public_confirmed,omitempty"`

	// AndroidGit & syncer-meta 规约字段
	Namespace         string `json:"namespace,omitempty"`
	Group             string `json:"group,omitempty"`
	TargetOrg         string `json:"target_org,omitempty"`
	DisplayName       string `json:"display_name,omitempty"`
	IncludeSyncerMeta bool   `json:"include_syncer_meta,omitempty"`
}

// ShareResult 描述分享执行完成后的汇总结果。
type ShareResult struct {
	ProfileID        string              `json:"profile_id"`
	ProfileName      string              `json:"profile_name"`
	ProviderType     config.ProviderType `json:"provider_type"`
	RemoteName       string              `json:"remote_name"`
	RemoteURL        string              `json:"remote_url"`
	WebURL           string              `json:"web_url,omitempty"`
	RemotePath       string              `json:"remote_path,omitempty"`
	RepoCreated      bool                `json:"repo_created"`
	RepoAttached     bool                `json:"repo_attached"`
	Pushed           bool                `json:"pushed"`
	PushOutput       string              `json:"push_output,omitempty"`
	SyncerMetaPushed bool                `json:"syncer_meta_pushed"`
	SyncerMetaCommit string              `json:"syncer_meta_commit,omitempty"`
	Warnings         []string            `json:"warnings,omitempty"`
}

func isPrivateOrInternalRemote(rawURL string, cfg *config.Config) (bool, string) {
	if cfg != nil {
		if m, ok := cfg.MatchProviderForRemoteURL(rawURL); ok {
			if m.Zone != config.ZonePublicCloud {
				return true, fmt.Sprintf("已关联私有/摆渡目标 [%s] (%s)", m.Name, rawURL)
			}
			return false, ""
		}
	}
	_, host, _ := gitinfo.ParseRemoteURL(rawURL)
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

func detectPublicZoneWarning(r *state.Repo, remotes []gitinfo.RemoteDetail, prof config.ProviderProfile, cfg *config.Config, hasSyncerMeta bool) string {
	if prof.Zone != config.ZonePublicCloud {
		return ""
	}
	var reasons []string
	for _, rd := range remotes {
		u := rd.PushURL
		if u == "" {
			u = rd.FetchURL
		}
		if priv, why := isPrivateOrInternalRemote(u, cfg); priv {
			reasons = append(reasons, fmt.Sprintf("%s: %s", rd.Name, why))
		}
	}
	if hasSyncerMeta {
		reasons = append(reasons, "仓库包含 syncer-meta 内网摆渡元数据分支")
	}
	if len(reasons) == 0 {
		return ""
	}
	return fmt.Sprintf("安全提示：目标 [%s] 属于公网平台，但当前仓库 %s；请确认允许发布到公网。", prof.Name, strings.Join(reasons, "；"))
}

func suggestRemoteName(remotes []gitinfo.RemoteDetail, prof config.ProviderProfile) string {
	exists := map[string]bool{}
	for _, rd := range remotes {
		exists[strings.ToLower(rd.Name)] = true
	}
	if !exists["origin"] {
		return "origin"
	}
	base := prof.ResolvedRemoteName()
	if !exists[strings.ToLower(base)] {
		return base
	}
	for i := 2; i <= 20; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !exists[strings.ToLower(cand)] {
			return cand
		}
	}
	return base
}

func splitNamespaceToHierarchy(ns, defaultGroup, repoName string) (root, group string, subgroups []string) {
	cleanNS := strings.Trim(strings.ReplaceAll(strings.TrimSpace(ns), "\\", "/"), "/")
	if cleanNS == "" {
		g := strings.TrimSpace(defaultGroup)
		if g == "" {
			g = "other"
		}
		return g, g, nil
	}
	segs := strings.Split(cleanNS, "/")
	switch len(segs) {
	case 1:
		return segs[0], segs[0], nil
	case 2:
		return segs[0], segs[1], nil
	default:
		return segs[0], segs[1], segs[2:]
	}
}

// PrepareShare 在分享前执行本地状态预检、命名与元数据预填、公网防呆提示与远端查重。
func (s *Service) PrepareShare(ctx context.Context, repoID, profileQuery string) (*SharePlan, error) {
	s.SyncFromDiskIfChanged()
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	prof, ok := s.findProviderProfile(profileQuery)
	if !ok {
		return nil, fmt.Errorf("未找到平台配置: %s", profileQuery)
	}
	drv, err := provider.ForType(prof.Type)
	if err != nil {
		return nil, err
	}

	var cfgCopy config.Config
	s.Read(func(cfg *config.Config, _ *state.State) {
		cfgCopy = *cfg
	})
	gitExe := cfgCopy.GitExe

	remotes, _ := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	up, _ := gitinfo.GetUpstreamInfo(r.Path, gitExe)
	localBranches, _ := gitinfo.ListLocalBranchNames(r.Path, gitExe)
	hasCommits := gitinfo.HasCommits(r.Path, gitExe)

	vStatus := s.GetVaultStatus()
	token := ""
	metaKey := ""
	vaultLocked := false
	if prof.EncryptedToken != "" {
		tok, terr := s.openSecret(prof.EncryptedToken)
		if terr != nil {
			var vErr *VaultRequiredError
			if errors.As(terr, &vErr) {
				vaultLocked = true
			}
		} else {
			token = tok
		}
	}
	if prof.EncryptedMetaKey != "" && !vaultLocked {
		if mk, merr := s.openSecret(prof.EncryptedMetaKey); merr == nil {
			metaKey = mk
		}
	}

	existingMeta := provider.DetectExistingSyncerMeta(ctx, r.Path, gitExe, metaKey)

	sugOwner := prof.DefaultOwner
	if sugOwner == "" {
		sugOwner = prof.Username
	}
	sugGroup := strings.TrimSpace(r.Group)
	sugNS := ""
	if existingMeta != nil {
		if existingMeta.Group != "" {
			sugGroup = existingMeta.Group
		}
		parts := []string{}
		if existingMeta.Root != "" {
			parts = append(parts, existingMeta.Root)
		}
		if existingMeta.Group != "" && existingMeta.Group != existingMeta.Root {
			parts = append(parts, existingMeta.Group)
		}
		parts = append(parts, existingMeta.Subgroups...)
		sugNS = strings.Join(parts, "/")
	}
	if prof.Type == config.ProviderAndroidGit {
		if sugGroup == "" {
			sugGroup = provider.ClassifyAndroidGroup(sugNS, r.Name)
		}
		if sugOwner == "" {
			sugOwner = sugGroup
		}
	}
	sugTargetOrg := sugOwner
	if prof.Type == config.ProviderAndroidGit && sugGroup != "" && prof.DefaultOwner == "" {
		sugTargetOrg = sugGroup
	}

	plan := &SharePlan{
		RepoID:               r.ID,
		RepoName:             r.Name,
		RepoPath:             r.Path,
		CurrentBranch:        up.Branch,
		LocalBranches:        localBranches,
		HasCommits:           hasCommits,
		IsDirty:              r.Dirty,
		ExistingRemotes:      remotes,
		Profile:              toProviderSummary(prof),
		VaultInitialized:     vStatus.Initialized,
		VaultLocked:          vaultLocked,
		SuggestedOwner:       sugOwner,
		SuggestedName:        r.Name,
		SuggestedDescription: strings.TrimSpace(r.Note),
		SuggestedPrivate:     prof.ShouldDefaultPrivate(),
		SuggestedRemoteName:  suggestRemoteName(remotes, prof),
		SuggestedProtocol:    prof.ResolvedProtocol(),
		SuggestedNamespace:   sugNS,
		SuggestedGroup:       sugGroup,
		SuggestedTargetOrg:   sugTargetOrg,
		SuggestedDisplayName: r.Name,
		SuggestedSyncerMeta:  prof.ShouldSyncerMeta(),
		ExistingSyncerMeta:   existingMeta,
		PublicZoneWarning:    detectPublicZoneWarning(r, remotes, prof, &cfgCopy, existingMeta != nil),
	}

	if !vaultLocked && (token != "" || prof.Type == config.ProviderAndroidGit) {
		if owners, oerr := drv.ListOwners(ctx, prof, token); oerr == nil {
			plan.Owners = owners
			if plan.SuggestedOwner == "" && len(owners) > 0 {
				plan.SuggestedOwner = owners[0].Name
			}
		}
		chkReq := provider.CreateRepoRequest{
			Owner:     plan.SuggestedOwner,
			Name:      plan.SuggestedName,
			Namespace: plan.SuggestedNamespace,
			Group:     plan.SuggestedGroup,
			TargetOrg: plan.SuggestedTargetOrg,
		}
		if chk, cerr := drv.CheckRepo(ctx, prof, token, chkReq); cerr == nil {
			plan.RemoteCheck = chk
		}
	}

	return plan, nil
}

// ExecuteShare 执行完整的“远端建仓 → 绑定干净远端 → 安全推送 → 可选写入 syncer-meta 孤儿分支”流水线。
func (s *Service) ExecuteShare(ctx context.Context, req ShareExecuteRequest) (*ShareResult, error) {
	s.SyncFromDiskIfChanged()
	r, ok := s.GetRepoClone(req.RepoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", req.RepoID)
	}
	prof, ok := s.findProviderProfile(req.ProfileID)
	if !ok {
		return nil, fmt.Errorf("未找到平台配置: %s", req.ProfileID)
	}
	drv, err := provider.ForType(prof.Type)
	if err != nil {
		return nil, err
	}

	var cfgCopy config.Config
	s.Read(func(cfg *config.Config, _ *state.State) {
		cfgCopy = *cfg
	})
	gitExe := cfgCopy.GitExe

	pushMode := strings.ToLower(strings.TrimSpace(req.PushMode))
	if pushMode == "" {
		pushMode = "current"
	}
	if pushMode != "none" && !gitinfo.HasCommits(r.Path, gitExe) {
		return nil, fmt.Errorf("仓库 %s 尚无任何提交，请先 commit 后再分享推送（或选择仅建仓绑定）", r.Name)
	}

	remotes, _ := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	existingMeta := provider.DetectExistingSyncerMeta(ctx, r.Path, gitExe, "")
	if warn := detectPublicZoneWarning(r, remotes, prof, &cfgCopy, existingMeta != nil); warn != "" && !req.AllowPublicConfirmed {
		return nil, fmt.Errorf("%s（请显式确认后重试）", warn)
	}

	// 1. 从受保护保险库解封凭据（若锁定将返回结构化 VaultRequiredError）
	token := ""
	if prof.EncryptedToken != "" {
		token, err = s.openSecret(prof.EncryptedToken)
		if err != nil {
			return nil, err
		}
	} else if prof.Type != config.ProviderAndroidGit {
		return nil, fmt.Errorf("平台 [%s] 尚未配置访问令牌 (PAT)，请先在平台配置中设置", prof.Name)
	}
	metaKey := ""
	if prof.EncryptedMetaKey != "" {
		metaKey, err = s.openSecret(prof.EncryptedMetaKey)
		if err != nil {
			return nil, err
		}
	}

	repoName := strings.TrimSpace(req.RepoName)
	if repoName == "" {
		repoName = r.Name
	}
	owner := strings.TrimSpace(req.Owner)
	if owner == "" {
		owner = prof.DefaultOwner
	}
	if owner == "" {
		owner = prof.Username
	}
	remoteName := strings.TrimSpace(req.RemoteName)
	if remoteName == "" {
		remoteName = suggestRemoteName(remotes, prof)
	}
	if err := gitinfo.ValidateRemoteName(remoteName); err != nil {
		return nil, err
	}
	proto := strings.ToLower(strings.TrimSpace(req.Protocol))
	if proto == "" {
		proto = prof.ResolvedProtocol()
	}

	targetOrg := strings.TrimSpace(req.TargetOrg)
	group := strings.TrimSpace(req.Group)
	if prof.Type == config.ProviderAndroidGit {
		if targetOrg == "" {
			targetOrg = owner
		}
		if group == "" {
			group = strings.TrimSpace(r.Group)
		}
		if group == "" {
			group = targetOrg
		}
		if group == "" {
			group = provider.ClassifyAndroidGroup(req.Namespace, repoName)
		}
		if targetOrg == "" {
			targetOrg = group
		}
		owner = targetOrg
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = repoName
	}

	createReq := provider.CreateRepoRequest{
		Owner:       owner,
		Name:        repoName,
		Description: strings.TrimSpace(req.Description),
		Private:     req.Private,
		Protocol:    proto,
		Namespace:   strings.TrimSpace(req.Namespace),
		Group:       group,
		TargetOrg:   targetOrg,
		DisplayName: displayName,
	}

	// 2. 查重与远端建仓（AndroidGit 由服务端首次接收 push 自动 init --bare）
	onExists := strings.ToLower(strings.TrimSpace(req.OnRemoteRepoExists))
	if onExists == "" {
		onExists = "abort"
	}

	var result ShareResult
	result.ProfileID = prof.ID
	result.ProfileName = prof.Name
	result.ProviderType = prof.Type
	result.RemoteName = remoteName

	chk, chkErr := drv.CheckRepo(ctx, prof, token, createReq)
	var created *provider.CreatedRepo
	if chkErr == nil && chk != nil && chk.Exists {
		if onExists != "attach" {
			return nil, fmt.Errorf("%s（可改名、或选择“直接关联已有远端仓库”继续）", chk.Message)
		}
		result.RepoAttached = true
		created = &provider.CreatedRepo{
			Owner:          owner,
			Name:           repoName,
			CloneURL:       chk.CloneURL,
			SSHURL:         chk.SSHURL,
			WebURL:         chk.WebURL,
			RemotePath:     chk.RemotePath,
			AlreadyExisted: true,
		}
	} else {
		created, err = drv.CreateRepo(ctx, prof, token, createReq)
		if err != nil {
			return nil, err
		}
		result.RepoCreated = !created.AlreadyExisted
	}

	// 3. 选择干净的 Remote URL（绝不写入密码/Token）并绑定本地 git remote
	remoteURL := created.CloneURL
	if proto == "ssh" && created.SSHURL != "" && prof.Type != config.ProviderAndroidGit {
		remoteURL = created.SSHURL
	}
	if remoteURL == "" {
		remoteURL = drv.BuildRemoteURL(prof, createReq)
	}
	remoteURL = stripURLPassword(remoteURL)
	result.RemoteURL = remoteURL
	result.WebURL = created.WebURL
	result.RemotePath = created.RemotePath

	localRemoteExists := false
	for _, rd := range remotes {
		if strings.EqualFold(rd.Name, remoteName) {
			localRemoteExists = true
			break
		}
	}
	if localRemoteExists {
		if !req.OverwriteLocalRemote {
			return nil, fmt.Errorf("本地已存在名为 [%s] 的远端，请更换 remote 别名或允许覆盖其地址", remoteName)
		}
		if err := gitinfo.SetRemoteURL(r.Path, gitExe, remoteName, remoteURL); err != nil {
			return nil, err
		}
	} else {
		if err := gitinfo.AddRemote(r.Path, gitExe, remoteName, remoteURL); err != nil {
			return nil, err
		}
	}

	// 4. 构造安全推送鉴权上下文（动态注入 Token / 代理绕过 / AndroidGit Preemptive Basic Auth + X-Git-* Headers）
	// 同时为私有 Gitea / AndroidGit 在本地仓持久化 http.<origin>.proxy ""，确保终端手敲 git push 也不受系统代理拦截
	if (prof.Type == config.ProviderGitea || prof.Type == config.ProviderAndroidGit) && (strings.HasPrefix(remoteURL, "http://") || strings.HasPrefix(remoteURL, "https://")) {
		if u, uerr := url.Parse(remoteURL); uerr == nil && u.Host != "" {
			origin := strings.ToLower(u.Scheme) + "://" + u.Host
			if prof.ShouldBypassProxy() {
				_ = gitinfo.SetLocalGitConfig(r.Path, gitExe, fmt.Sprintf("http.%s.proxy", origin), "")
			}
			if prof.AllowInsecureSSL && strings.EqualFold(u.Scheme, "https") {
				_ = gitinfo.SetLocalGitConfig(r.Path, gitExe, fmt.Sprintf("http.%s.sslVerify", origin), "false")
			}
		}
	}

	var metaHeaders *provider.AndroidMetaHeaders
	if prof.Type == config.ProviderAndroidGit {
		metaHeaders = &provider.AndroidMetaHeaders{
			Namespace:   createReq.Namespace,
			Group:       createReq.Group,
			TargetOrg:   createReq.TargetOrg,
			DisplayName: createReq.DisplayName,
			Description: createReq.Description,
		}
	}
	extraCfgs, extraEnv, redactions := drv.BuildPushGitConfigs(prof, token, metaHeaders)

	// 解析真实 Git HTTP 登录用户名（绝不用组织名冒充 Gitea 登录名，避免 401）
	authUser := strings.TrimSpace(prof.Username)
	if authUser == "" && created != nil && strings.TrimSpace(created.AuthUsername) != "" {
		authUser = strings.TrimSpace(created.AuthUsername)
	}
	if authUser == "" && token != "" && prof.Type != config.ProviderAndroidGit {
		if vr, verr := drv.Verify(ctx, prof, token); verr == nil && vr != nil && strings.TrimSpace(vr.Username) != "" {
			authUser = strings.TrimSpace(vr.Username)
		}
	}
	if authUser != "" && strings.TrimSpace(prof.Username) == "" {
		resolvedUser := authUser
		_ = s.MutateConfig(func(cfg *config.Config) error {
			prof.Username = resolvedUser
			cfg.UpsertProvider(prof)
			return nil
		})
	}
	if authUser == "" {
		if prof.Type == config.ProviderGitea {
			authUser = "token"
		} else {
			authUser = owner
		}
	}

	var authCtx gitinfo.GitAuthContext
	if proto == "ssh" {
		// SSH 远端不混入 PAT；若平台开启方式A（优先 PAT）则透明走 HTTPS+PAT，否则走 SSH 口令缓存/探活
		if prof.ResolvedGitAuthMode() == config.GitAuthModePAT {
			if httpsURL, ok := gitinfo.RewriteRemoteURLProtocol(remoteURL, "https", prof.BaseURL); ok && httpsURL != "" && httpsURL != remoteURL {
				authCtx = gitinfo.GitAuthContext{
					User:            authUser,
					Token:           token,
					RemoteURL:       remoteURL,
					RewriteToURL:    httpsURL,
					ProbeAskPass:    false,
					ExtraGitConfigs: extraCfgs,
					ExtraEnv:        extraEnv,
					Redactions:      redactions,
				}
			}
		}
		if authCtx.RewriteToURL == "" {
			_, sshHost, _ := gitinfo.ParseRemoteURL(remoteURL)
			_, pass, _, vErr := s.lookupSSHPassphraseForRemote(&cfgCopy, sshHost)
			if vErr != nil {
				return &result, vErr
			}
			authCtx = gitinfo.GitAuthContext{
				SSHPassphrase: pass,
				RemoteURL:     remoteURL,
				ProbeAskPass:  pass == "",
			}
		}
	} else {
		authCtx = gitinfo.GitAuthContext{
			User:            authUser,
			Token:           token,
			RemoteURL:       remoteURL,
			ProbeAskPass:    false,
			ExtraGitConfigs: extraCfgs,
			ExtraEnv:        extraEnv,
			Redactions:      redactions,
		}
	}

	// 5. 安全非强制推送代码
	if pushMode != "none" {
		up, _ := gitinfo.GetUpstreamInfo(r.Path, gitExe)
		var refspecs []string
		var extraArgs []string
		if pushMode == "all" {
			branches, berr := gitinfo.ListLocalBranchNames(r.Path, gitExe)
			if berr != nil {
				return &result, berr
			}
			for _, b := range branches {
				if provider.IsGerritOrMetaRef(b) {
					continue
				}
				refspecs = append(refspecs, fmt.Sprintf("refs/heads/%s:refs/heads/%s", b, b))
			}
			if len(refspecs) == 0 {
				return nil, fmt.Errorf("未找到可推送的本地业务分支")
			}
			if !up.HasUpstream && up.Branch != "" && up.Branch != "HEAD" {
				extraArgs = append(extraArgs, "-u")
			}
		} else {
			if up.Branch == "" || up.Branch == "HEAD" {
				return nil, fmt.Errorf("当前处于游离 HEAD 状态，无法推送当前分支；请先切到具体分支或选择推送全部分支")
			}
			refspecs = []string{fmt.Sprintf("refs/heads/%s:refs/heads/%s", up.Branch, up.Branch)}
			if !up.HasUpstream {
				extraArgs = append(extraArgs, "-u")
			}
		}
		if req.PushTags {
			extraArgs = append(extraArgs, "--tags")
		}

		out, perr := gitinfo.GitPushRefspecsCaptured(r.Path, gitExe, remoteName, refspecs, extraArgs, authCtx)
		if perr != nil {
			_, _ = s.RefreshRepo(r.ID)
			return &result, drv.ClassifyError(perr, out)
		}
		result.Pushed = true
		result.PushOutput = out

		// 6. 按需通过纯 Git Plumbing 写入并定向推送 syncer-meta 孤儿分支（绝不触碰工作区与业务分支）
		if req.IncludeSyncerMeta {
			root, grp, subs := splitNamespaceToHierarchy(createReq.Namespace, createReq.Group, createReq.Name)
			env := &provider.SyncerMetadataEnvelope{
				Version:   1,
				Root:      root,
				Group:     grp,
				Subgroups: subs,
				Project:   createReq.Name,
				Masks:     prof.MaskRules,
			}
			metaCommit, merr := provider.BuildSyncerMetaCommit(ctx, r.Path, gitExe, env, metaKey)
			if merr != nil {
				result.Warnings = append(result.Warnings, "构造 syncer-meta 元数据分支失败: "+merr.Error())
			} else if _, mperr := provider.PushSyncerMetaBranch(r.Path, gitExe, remoteName, metaCommit, authCtx); mperr != nil {
				result.Warnings = append(result.Warnings, "推送 syncer-meta 元数据分支失败: "+mperr.Error())
			} else {
				result.SyncerMetaPushed = true
				result.SyncerMetaCommit = metaCommit
			}
		}
	}

	_, _ = s.RefreshRepo(r.ID)
	return &result, nil
}

func stripURLPassword(raw string) string {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}
