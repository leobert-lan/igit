package service

import (
	"fmt"
	"strings"

	"grscan/internal/config"
	"grscan/internal/gitinfo"
	"grscan/internal/state"
)

func (s *Service) resolveAuthForRemote(repoID string, rd gitinfo.RemoteDetail) (string, gitinfo.GitAuthContext) {
	var gitExe string
	var auth gitinfo.GitAuthContext
	s.Read(func(cfg *config.Config, _ *state.State) {
		gitExe = cfg.GitExe
		user := rd.User
		if user == "" && rd.Host != "" && cfg.HostUsers != nil {
			user = cfg.HostUsers[rd.Host]
		}
		token := cfg.ResolveToken(repoID, rd.Name, rd.Host)
		auth = gitinfo.GitAuthContext{User: user, Token: token}
	})
	return gitExe, auth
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
	for _, rd := range targets {
		exe, auth := s.resolveAuthForRemote(r.ID, rd)
		out, ferr := gitinfo.GitFetchCapturedOpts(r.Path, exe, rd.Name, prune, auth)
		if ferr != nil {
			return "", ferr
		}
		if out != "" {
			msgs = append(msgs, out)
		}
	}
	_, _ = s.RefreshRepo(repoID)
	return strings.Join(msgs, "\n"), nil
}

// PullRepoFFOnly 在工作区干净且无分叉时执行 git pull --ff-only。
func (s *Service) PullRepoFFOnly(repoID, remoteName string) (string, error) {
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

	exe, auth := s.resolveAuthForRemote(r.ID, target)
	// 先做一次快速拓扑预检，若已分叉给出清晰拦截提示
	ahead, behind, hasRef, chkErr := gitinfo.CheckFastForwardStatus(r.Path, exe, target.Name, up.Branch)
	if chkErr == nil && hasRef && ahead > 0 && behind > 0 {
		return "", fmt.Errorf("本地与远端已分叉 (↑%d ↓%d)，--ff-only 已拦截合并", ahead, behind)
	}

	out, err := gitinfo.GitPullFFOnlyCaptured(r.Path, exe, target.Name, up.Branch, auth)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// PushRepo 向勾选的一个或多个远端推送当前分支。
func (s *Service) PushRepo(repoID string, remoteNames []string) (string, error) {
	return s.PushRepoOpts(repoID, remoteNames, false)
}

// PushRepoOpts 向勾选的一个或多个远端推送当前分支（可选附带 --tags）。
func (s *Service) PushRepoOpts(repoID string, remoteNames []string, withTags bool) (string, error) {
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
	for i, rd := range targets {
		exe, auth := s.resolveAuthForRemote(r.ID, rd)
		var extra []string
		if !up.HasUpstream && i == 0 {
			extra = append(extra, "-u")
		}
		if withTags {
			extra = append(extra, "--tags")
		}
		out, perr := gitinfo.GitPushCaptured(r.Path, exe, rd.Name, up.Branch, extra, auth)
		if perr != nil {
			return "", perr
		}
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
