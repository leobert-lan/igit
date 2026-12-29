package service

import (
	"errors"
	"fmt"
	"strings"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
)

// StageFiles 暂存指定文件或全部改动。
func (s *Service) StageFiles(repoID string, paths []string, all bool) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.GitStageFiles(r.Path, s.gitExe(), paths, all); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// UnstageFiles 取消暂存指定文件或全部改动。
func (s *Service) UnstageFiles(repoID string, paths []string, all bool) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.GitUnstageFiles(r.Path, s.gitExe(), paths, all); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// DiscardFiles 丢弃已跟踪改动或删除未跟踪文件。
func (s *Service) DiscardFiles(repoID string, trackedPaths, untrackedPaths []string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.GitDiscardFiles(r.Path, s.gitExe(), trackedPaths, untrackedPaths); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// CommitRequest 描述精细提交参数。
type CommitRequest struct {
	Message     string
	Amend       bool
	StageAll    bool
	StagedOnly  bool
	PushRemotes []string
	Auth        *RemoteAuthOverride
}

// CommitResult 返回提交及可选推送输出。
type CommitResult struct {
	Output     string `json:"output"`
	PushOutput string `json:"push_output,omitempty"`
}

// CommitFlexible 执行提交（支持仅提交暂存、全量暂存提交、Amend 及提交后推送）。
func (s *Service) CommitFlexible(repoID string, req CommitRequest) (*CommitResult, error) {
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		return nil, fmt.Errorf("提交说明不能为空")
	}
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	stageAll := req.StageAll
	// 兼容旧版调用：未指定 staged_only 且非 amend 且未显式关闭 stage_all 时，默认沿用全量暂存提交
	if !req.StagedOnly && !req.Amend && !req.StageAll {
		stageAll = true
	}

	out, err := gitinfo.GitCommitOptions(r.Path, s.gitExe(), msg, gitinfo.CommitOptions{
		Amend:    req.Amend,
		StageAll: stageAll,
	})
	if err != nil {
		return nil, err
	}
	_, _ = s.RefreshRepo(repoID)

	res := &CommitResult{Output: out}
	if len(req.PushRemotes) > 0 {
		pushOut, perr := s.PushRepoWithAuth(repoID, req.PushRemotes, false, req.Auth)
		if perr != nil {
			var vaultErr *VaultRequiredError
			if errors.As(perr, &vaultErr) {
				cp := *vaultErr
				cp.Committed = true
				return res, &cp
			}
			var authErr *AuthRequiredError
			if errors.As(perr, &authErr) {
				authErr.Challenge.Operation = "commit_push"
				authErr.Challenge.Committed = true
				authErr.Challenge.CommitOutput = out
				return res, authErr
			}
			return res, fmt.Errorf("提交已成功，但推送失败: %w", perr)
		}
		res.PushOutput = pushOut
	}
	return res, nil
}

// GetHeadCommitMessage 读取仓库最近一次提交说明（用于 Amend 预填）。
func (s *Service) GetHeadCommitMessage(repoID string) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	return gitinfo.GitHeadCommitMessage(r.Path, s.gitExe())
}

// ReadIgnoreFile 读取 .gitignore 或 .git/info/exclude 内容。
func (s *Service) ReadIgnoreFile(repoID, target string) (*gitinfo.IgnoreFileContent, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	return gitinfo.ReadIgnoreFile(r.Path, s.gitExe(), target)
}

// SaveIgnoreFile 保存 .gitignore 或 .git/info/exclude 全文并刷新仓库状态。
func (s *Service) SaveIgnoreFile(repoID, target, content string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.WriteIgnoreFile(r.Path, s.gitExe(), target, content); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// IgnoreAddAdvanced 追加规则至指定忽略文件，并支持对已跟踪路径执行 git rm --cached。
func (s *Service) IgnoreAddAdvanced(repoID, target string, patterns, untrackPaths []string) ([]string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()
	if len(untrackPaths) > 0 {
		if err := gitinfo.GitUntrackPaths(r.Path, gitExe, untrackPaths); err != nil {
			return nil, err
		}
	}
	added, err := gitinfo.AppendIgnoreToTarget(r.Path, gitExe, target, patterns)
	if err != nil {
		return nil, err
	}
	_, _ = s.RefreshRepo(repoID)
	return added, nil
}

// CheckIgnorePath 诊断指定相对路径的忽略规则命中情况。
func (s *Service) CheckIgnorePath(repoID, relPath string) (*gitinfo.IgnoreCheckResult, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	return gitinfo.CheckIgnore(r.Path, s.gitExe(), relPath)
}


// CreateBranch 新建本地分支（可选起点与立即切换）。
func (s *Service) CreateBranch(repoID, name, startPoint string, checkout bool) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitCreateBranch(r.Path, s.gitExe(), name, startPoint, checkout)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// RenameBranch 重命名本地分支。
func (s *Service) RenameBranch(repoID, oldName, newName string) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitRenameBranch(r.Path, s.gitExe(), oldName, newName)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// DeleteBranch 删除本地分支（默认安全删除，force=true 时强制删除）。
func (s *Service) DeleteBranch(repoID, name string, force bool) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitDeleteBranch(r.Path, s.gitExe(), name, force)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// MergeRef 将指定分支或引用合并至当前分支。
func (s *Service) MergeRef(repoID, ref, mode string) (*gitinfo.MergeResult, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	res, err := gitinfo.GitMerge(r.Path, s.gitExe(), ref, mode)
	if err != nil {
		return nil, err
	}
	_, _ = s.RefreshRepo(repoID)
	return res, nil
}

// CherryPickCommit 将指定提交挑拣到当前分支。
func (s *Service) CherryPickCommit(repoID, sha string) (*gitinfo.MergeResult, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	res, err := gitinfo.GitCherryPick(r.Path, s.gitExe(), sha)
	if err != nil {
		return nil, err
	}
	_, _ = s.RefreshRepo(repoID)
	return res, nil
}

// ResolveConflict 按指定策略解决单个冲突文件。
func (s *Service) ResolveConflict(repoID, relPath, strategy string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.GitResolveConflict(r.Path, s.gitExe(), relPath, strategy); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// ContinueRepoOp 继续完成当前进行中的合并/挑拣/变基。
func (s *Service) ContinueRepoOp(repoID, message string) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitContinueOp(r.Path, s.gitExe(), message)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// AbortRepoOp 中止当前进行中的合并/挑拣/变基。
func (s *Service) AbortRepoOp(repoID string) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitAbortOp(r.Path, s.gitExe())
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// SetRemoteURL 更新已有远端的地址。
func (s *Service) SetRemoteURL(repoID, name, rawURL string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.SetRemoteURL(r.Path, s.gitExe(), name, rawURL); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// RenameRemote 重命名远端，并同步迁移仓库级加密访问令牌（避免凭据丢失）。
func (s *Service) RenameRemote(repoID, oldName, newName string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	oldName = strings.TrimSpace(oldName)
	newName = strings.TrimSpace(newName)
	if err := gitinfo.RenameRemote(r.Path, s.gitExe(), oldName, newName); err != nil {
		return err
	}
	// 同步迁移 RepoTokens[repoID#oldName] -> RepoTokens[repoID#newName] 以及 RemoteAuthModes
	_ = s.MutateConfig(func(cfg *config.Config) error {
		if m := cfg.GetRemoteAuthMode(r.ID, oldName); m != "" {
			cfg.SetRemoteAuthMode(r.ID, newName, m)
			cfg.SetRemoteAuthMode(r.ID, oldName, "")
		}
		if tok := cfg.GetRepoToken(r.ID, oldName); tok != "" {
			if err := cfg.SetRepoToken(r.ID, newName, tok); err != nil {
				return err
			}
			return cfg.SetRepoToken(r.ID, oldName, "")
		}
		return nil
	})
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// StashPush 将工作区改动存入 Stash。
func (s *Service) StashPush(repoID, message string, includeUntracked bool) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitStashPush(r.Path, s.gitExe(), message, includeUntracked)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// StashApply 应用或弹出指定 Stash。
func (s *Service) StashApply(repoID, ref string, pop bool) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitStashApply(r.Path, s.gitExe(), ref, pop)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// StashDrop 删除指定 Stash。
func (s *Service) StashDrop(repoID, ref string) (string, error) {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return "", fmt.Errorf("未找到仓库: %s", repoID)
	}
	out, err := gitinfo.GitStashDrop(r.Path, s.gitExe(), ref)
	if err != nil {
		return "", err
	}
	_, _ = s.RefreshRepo(repoID)
	return out, nil
}

// CreateTag 创建本地 Git Tag。
func (s *Service) CreateTag(repoID, name, targetRef, message string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.GitCreateTag(r.Path, s.gitExe(), name, targetRef, message); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// DeleteTag 删除本地 Git Tag。
func (s *Service) DeleteTag(repoID, name string) error {
	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return fmt.Errorf("未找到仓库: %s", repoID)
	}
	if err := gitinfo.GitDeleteTag(r.Path, s.gitExe(), name); err != nil {
		return err
	}
	_, _ = s.RefreshRepo(repoID)
	return nil
}

// PushTag 将指定标签推送至指定远端（默认首个远端）。
func (s *Service) PushTag(repoID, remoteName, tagName string) (string, error) {
	return s.PushTagWithAuth(repoID, remoteName, tagName, nil)
}

// PushTagWithAuth 推送标签并支持临时凭据覆盖与结构化鉴权挑战。
func (s *Service) PushTagWithAuth(repoID, remoteName, tagName string, override *RemoteAuthOverride) (string, error) {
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
	var target gitinfo.RemoteDetail
	found := false
	if strings.TrimSpace(remoteName) != "" {
		for _, rd := range remotes {
			if strings.EqualFold(rd.Name, strings.TrimSpace(remoteName)) {
				target = rd
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("未找到远端: %s", remoteName)
		}
	} else {
		target = remotes[0]
	}
	res, aerr := s.resolveAuthDetailed(r.ID, target, true, override)
	if aerr != nil {
		return "", aerr
	}
	out, perr := gitinfo.GitPushTagCaptured(r.Path, res.GitExe, target.Name, tagName, res.Auth)
	if perr != nil {
		return "", s.buildAuthRequiredErr("tag_push", r.ID, target, true, res, perr, nil, []string{target.Name})
	}
	if res.Applied {
		s.persistVerifiedAuth(r.ID, target, res, override)
	}
	return out, nil
}
