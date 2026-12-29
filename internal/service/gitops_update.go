package service

import (
	"fmt"
	"sort"
	"strings"

	"github.com/leobert-lan/igit/internal/gitinfo"
)

// UpdateRequest 描述智能更新（Fetch + Pull/Merge/Rebase）参数。
//
// 典型 JSON 请求体：
//
//	{"repo_id":"abc","strategy":"smart","prune":false,"auto_stash":false}
type UpdateRequest struct {
	Remote    string              `json:"remote,omitempty"`     // 指定远端；留空按上游或首个远端自动推断
	Strategy  string              `json:"strategy,omitempty"`   // "smart"(默认: FF优先，分叉时Merge) | "ff-only" | "merge" | "rebase"
	Prune     bool                `json:"prune,omitempty"`      // Fetch 时清理远端已删分支 (--prune)
	AutoStash bool                `json:"auto_stash,omitempty"` // 脏工作区时自动 Stash -> 更新 -> 恢复
	SkipFetch bool                `json:"skip_fetch,omitempty"` // 跳过 Fetch（用于 dirty_blocked 确认后直接整合）
	Auth      *RemoteAuthOverride `json:"auth,omitempty"`
}

// UpdateResult 描述智能更新的执行状态与拓扑统计。
//
// Status 契约枚举：
//   - "up_to_date"         : 远端无新提交（Ahead 可能 > 0）
//   - "fast_forward"       : 线性快进完成（--ff-only）
//   - "merged"             : 本地与远端分叉，已完成合并
//   - "rebased"            : 已将本地提交变基至远端最新节点
//   - "conflict"           : 合并或变基产生冲突，需进入改动面板解决
//   - "dirty_blocked"      : 远端有新提交但本地未提交改动阻塞整合（Fetch 已落盘）
//   - "diverged_blocked"   : ff-only 策略下本地与远端已分叉（Fetch 已落盘）
//   - "fetched_only"       : 仅完成 Fetch（游离 HEAD 或无对应远端分支）
//   - "stash_pop_conflict" : 更新成功，但自动恢复 Stash 时产生冲突
type UpdateResult struct {
	Status      string   `json:"status"`
	Remote      string   `json:"remote,omitempty"`
	Upstream    string   `json:"upstream,omitempty"`
	Strategy    string   `json:"strategy"`
	Fetched     bool     `json:"fetched"`
	Ahead       int      `json:"ahead"`
	Behind      int      `json:"behind"`
	AutoStashed bool     `json:"auto_stashed,omitempty"`
	Output      string   `json:"output,omitempty"`
	Conflicts   []string `json:"conflicts,omitempty"`
}

func normalizeUpdateStrategy(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "smart":
		return "smart", nil
	case "ff-only", "ff":
		return "ff-only", nil
	case "merge":
		return "merge", nil
	case "rebase":
		return "rebase", nil
	default:
		return "", fmt.Errorf("不支持的更新策略: %s", raw)
	}
}

func matchRemoteForUpstream(remotes []gitinfo.RemoteDetail, upstream string) (gitinfo.RemoteDetail, bool) {
	if upstream == "" || len(remotes) == 0 {
		return gitinfo.RemoteDetail{}, false
	}
	// 按远端名长度降序匹配，避免前缀包含歧义
	sorted := append([]gitinfo.RemoteDetail(nil), remotes...)
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i].Name) > len(sorted[j].Name)
	})
	for _, rd := range sorted {
		if strings.HasPrefix(upstream, rd.Name+"/") {
			return rd, true
		}
	}
	return gitinfo.RemoteDetail{}, false
}

func isDirtyOverwriteError(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "would be overwritten") ||
		strings.Contains(low, "unstaged changes") ||
		strings.Contains(low, "uncommitted changes") ||
		strings.Contains(low, "local changes")
}

// UpdateRepoWithAuth 执行智能更新：先 Fetch 同步远端引用，再依据拓扑与策略自动快进、合并或变基。
// 支持密钥保险库解锁（VaultRequiredError）与凭据挑战（AuthRequiredError）无缝续接。
func (s *Service) UpdateRepoWithAuth(repoID string, req UpdateRequest) (*UpdateResult, error) {
	strategy, err := normalizeUpdateStrategy(req.Strategy)
	if err != nil {
		return nil, err
	}

	r, ok := s.GetRepoClone(repoID)
	if !ok {
		return nil, fmt.Errorf("未找到仓库: %s", repoID)
	}
	gitExe := s.gitExe()

	if op := gitinfo.GetRepoOpState(r.Path, gitExe, nil); op.Kind != "" {
		return nil, fmt.Errorf("仓库正处于 %s 进行中状态，请先完成或中止当前操作", op.Kind)
	}

	remotes, err := gitinfo.GetRemotesDetailed(r.Path, gitExe)
	if err != nil {
		return nil, err
	}
	if len(remotes) == 0 {
		return nil, fmt.Errorf("尚未配置远端")
	}

	up, err := gitinfo.GetUpstreamInfo(r.Path, gitExe)
	if err != nil {
		return nil, err
	}

	var target gitinfo.RemoteDetail
	found := false
	if want := strings.TrimSpace(req.Remote); want != "" {
		for _, rd := range remotes {
			if strings.EqualFold(rd.Name, want) {
				target = rd
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("未找到远端: %s", want)
		}
	} else if up.HasUpstream {
		if rd, ok := matchRemoteForUpstream(remotes, up.Upstream); ok {
			target = rd
			found = true
		}
	}
	if !found {
		target = remotes[0]
	}

	upstreamRef := ""
	if up.Branch != "" && up.Branch != "HEAD" {
		if up.HasUpstream && strings.HasPrefix(up.Upstream, target.Name+"/") {
			upstreamRef = up.Upstream
		} else {
			upstreamRef = target.Name + "/" + up.Branch
		}
	}

	// 1. Fetch 阶段（除非已由上一步完成并显式 SkipFetch）
	fetchOut := ""
	fetched := false
	if !req.SkipFetch {
		res, aerr := s.resolveAuthDetailed(r.ID, target, false, req.Auth)
		if aerr != nil {
			return nil, aerr
		}
		out, ferr := gitinfo.GitFetchCapturedOpts(r.Path, res.GitExe, target.Name, req.Prune, res.Auth)
		if ferr != nil {
			return nil, s.buildAuthRequiredErr("update", r.ID, target, false, res, ferr, nil, []string{target.Name})
		}
		if res.Applied {
			s.persistVerifiedAuth(r.ID, target, res, req.Auth)
		}
		fetchOut = out
		fetched = true
	}

	// 游离 HEAD：仅完成 Fetch，不修改 HEAD
	if up.Branch == "" || up.Branch == "HEAD" || upstreamRef == "" {
		_, _ = s.RefreshRepo(repoID)
		return &UpdateResult{
			Status:   "fetched_only",
			Remote:   target.Name,
			Strategy: strategy,
			Fetched:  fetched,
			Output:   fetchOut,
		}, nil
	}

	// 2. 拓扑判定（Fetch 后的实时 ahead / behind）
	ahead, behind, hasRef, topErr := gitinfo.CheckBranchTopology(r.Path, gitExe, up.Branch, upstreamRef)
	if topErr != nil {
		_, _ = s.RefreshRepo(repoID)
		return nil, topErr
	}
	if !hasRef {
		_, _ = s.RefreshRepo(repoID)
		return &UpdateResult{
			Status:   "fetched_only",
			Remote:   target.Name,
			Upstream: upstreamRef,
			Strategy: strategy,
			Fetched:  fetched,
			Output:   fetchOut,
		}, nil
	}
	if behind == 0 {
		_, _ = s.RefreshRepo(repoID)
		return &UpdateResult{
			Status:   "up_to_date",
			Remote:   target.Name,
			Upstream: upstreamRef,
			Strategy: strategy,
			Fetched:  fetched,
			Ahead:    ahead,
			Behind:   0,
			Output:   fetchOut,
		}, nil
	}

	// ff-only 策略遇到分叉：拦截并返回结构化状态，Fetch 结果已保留
	if strategy == "ff-only" && ahead > 0 {
		_, _ = s.RefreshRepo(repoID)
		return &UpdateResult{
			Status:   "diverged_blocked",
			Remote:   target.Name,
			Upstream: upstreamRef,
			Strategy: strategy,
			Fetched:  fetched,
			Ahead:    ahead,
			Behind:   behind,
			Output:   fetchOut,
		}, nil
	}

	// 3. 脏工作区保护与可选 AutoStash
	changes, _ := gitinfo.GetWorkingChanges(r.Path, gitExe)
	hasTrackedDirty := changes != nil && (len(changes.Staged)+len(changes.Unstaged) > 0)
	hasAnyDirty := changes != nil && (len(changes.Staged)+len(changes.Unstaged)+len(changes.Untracked) > 0)

	// 分叉后需要执行三方合并或变基时，若工作区有未提交改动且未勾选 AutoStash，提前拦截避免未提交内容与冲突纠缠
	needsThreeWay := ahead > 0 && (strategy == "smart" || strategy == "merge" || strategy == "rebase")
	if hasTrackedDirty && needsThreeWay && !req.AutoStash {
		_, _ = s.RefreshRepo(repoID)
		return &UpdateResult{
			Status:   "dirty_blocked",
			Remote:   target.Name,
			Upstream: upstreamRef,
			Strategy: strategy,
			Fetched:  fetched,
			Ahead:    ahead,
			Behind:   behind,
			Output:   fetchOut,
		}, nil
	}

	autoStashed := false
	if hasAnyDirty && req.AutoStash {
		if _, serr := gitinfo.GitStashPush(r.Path, gitExe, "igit auto-stash before update", true); serr != nil {
			_, _ = s.RefreshRepo(repoID)
			return nil, serr
		}
		autoStashed = true
	}

	// 4. 整合阶段：依据拓扑与策略执行快进、合并或变基
	var (
		mergeRes  *gitinfo.MergeResult
		integErr  error
		okStatus  string
	)
	if ahead == 0 && (strategy == "smart" || strategy == "ff-only" || strategy == "rebase") {
		mergeRes, integErr = gitinfo.GitMerge(r.Path, gitExe, upstreamRef, "ff-only")
		okStatus = "fast_forward"
	} else if strategy == "rebase" {
		mergeRes, integErr = gitinfo.GitRebase(r.Path, gitExe, upstreamRef)
		okStatus = "rebased"
	} else {
		mergeRes, integErr = gitinfo.GitMerge(r.Path, gitExe, upstreamRef, "default")
		if ahead == 0 {
			okStatus = "fast_forward"
		} else {
			okStatus = "merged"
		}
	}

	if integErr != nil {
		// 若整合失败且未勾选 AutoStash，且报错源于本地改动覆盖冲突，返回结构化 dirty_blocked 供前端一键 Stash 重试
		if !autoStashed && hasAnyDirty && isDirtyOverwriteError(integErr) {
			_, _ = s.RefreshRepo(repoID)
			return &UpdateResult{
				Status:   "dirty_blocked",
				Remote:   target.Name,
				Upstream: upstreamRef,
				Strategy: strategy,
				Fetched:  fetched,
				Ahead:    ahead,
				Behind:   behind,
				Output:   integErr.Error(),
			}, nil
		}
		// 若此前执行了 AutoStash 但整合阶段意外报错（非冲突），尝试把 Stash 还原回去
		if autoStashed {
			_, _ = gitinfo.GitStashApply(r.Path, gitExe, "stash@{0}", true)
		}
		_, _ = s.RefreshRepo(repoID)
		return nil, integErr
	}

	outParts := []string{}
	if fetchOut != "" {
		outParts = append(outParts, fetchOut)
	}
	if mergeRes != nil && mergeRes.Output != "" {
		outParts = append(outParts, mergeRes.Output)
	}

	if mergeRes != nil && mergeRes.Status == "conflict" {
		// 发生合并/变基冲突时保留 AutoStash 在贮藏栈中，避免叠加冲突
		_, _ = s.RefreshRepo(repoID)
		return &UpdateResult{
			Status:      "conflict",
			Remote:      target.Name,
			Upstream:    upstreamRef,
			Strategy:    strategy,
			Fetched:     fetched,
			Ahead:       ahead,
			Behind:      behind,
			AutoStashed: autoStashed,
			Output:      strings.Join(outParts, "\n"),
			Conflicts:   mergeRes.Conflicts,
		}, nil
	}

	// 5. 若执行了 AutoStash 且整合成功，自动弹出恢复工作区改动
	finalStatus := okStatus
	if mergeRes != nil && mergeRes.Status == "up_to_date" {
		finalStatus = "up_to_date"
	}
	if autoStashed {
		popOut, popErr := gitinfo.GitStashApply(r.Path, gitExe, "stash@{0}", true)
		if popOut != "" {
			outParts = append(outParts, popOut)
		}
		if popErr != nil {
			outParts = append(outParts, popErr.Error())
			finalStatus = "stash_pop_conflict"
		}
	}

	_, _ = s.RefreshRepo(repoID)
	return &UpdateResult{
		Status:      finalStatus,
		Remote:      target.Name,
		Upstream:    upstreamRef,
		Strategy:    strategy,
		Fetched:     fetched,
		Ahead:       ahead,
		Behind:      behind,
		AutoStashed: autoStashed,
		Output:      strings.Join(outParts, "\n"),
	}, nil
}
