package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/pick"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/util"
)

type branchChoice struct {
	isRemote bool
	local    gitinfo.LocalBranch
	remote   gitinfo.RemoteBranch
}

func cmdBranches(ctx *appCtx, a args) int {
	r := targetRepoForOps(ctx, "branches", a)
	if r == nil {
		return 2
	}

	ov, err := gitinfo.GetBranches(r.Path, ctx.cfg.GitExe)
	if err != nil {
		fmt.Fprintf(os.Stderr, "获取分支信息失败: %v\n", err)
		return 1
	}

	sub := ""
	if len(a.pos) > 0 {
		sub = strings.ToLower(a.pos[0])
	}

	interactive := isInteractiveMode(ctx, a)

	switch sub {
	case "list", "show", "ls":
		printBranchOverview(r, ov)
		return 0

	case "checkout", "co":
		if len(a.pos) >= 2 {
			target := a.pos[1]
			choice, ok := findBranchChoice(ov, target)
			if !ok {
				fmt.Fprintf(os.Stderr, "未找到分支 [%s]。\n", target)
				printBranchOverview(r, ov)
				return 1
			}
			return checkoutBranchWithConfirm(ctx, r, ov, choice)
		}
		printBranchOverview(r, ov)
		if !interactive {
			fmt.Println("用法: igit branches checkout <分支名>")
			return 2
		}
		return pickBranchAndCheckout(ctx, r, ov)

	case "":
		printBranchOverview(r, ov)
		if interactive {
			return pickBranchAndCheckout(ctx, r, ov)
		}
		return 0

	default:
		// 容错：允许直接输入 `branches <分支名>` 触发 checkout（仍走 2 次确认）
		if choice, ok := findBranchChoice(ov, a.pos[0]); ok {
			return checkoutBranchWithConfirm(ctx, r, ov, choice)
		}
		fmt.Fprintf(os.Stderr, "未识别的子命令或分支: %s\n", a.pos[0])
		fmt.Println("用法: branches [list | checkout <分支名>]")
		return 2
	}
}

func printBranchOverview(r *state.Repo, ov *gitinfo.BranchOverview) {
	fmt.Printf("分支清单 (%s):\n", r.Name)
	if ov.Detached {
		fmt.Printf("  ⚠️ 当前处于游离 HEAD 状态 (%s)\n", ov.HeadCommit)
	}

	// 本地分支
	fmt.Printf("\n本地分支 (%d):\n", len(ov.Locals))
	if len(ov.Locals) == 0 {
		fmt.Println("  (无本地分支)")
	} else {
		maxName := 0
		for _, lb := range ov.Locals {
			if w := util.DisplayWidth(lb.Name); w > maxName {
				maxName = w
			}
		}
		if maxName > 36 {
			maxName = 36
		}
		for _, lb := range ov.Locals {
			mark := "  "
			if lb.IsCurrent {
				mark = "* "
			}
			trackTag := "[无上游追踪]"
			if lb.Upstream != "" {
				if lb.Track != "" {
					trackTag = fmt.Sprintf("[-> %s, %s]", lb.Upstream, lb.Track)
				} else {
					trackTag = fmt.Sprintf("[-> %s]", lb.Upstream)
				}
			}
			subject := truncateRunes(lb.Subject, 50)
			fmt.Printf("  %s%s  %-26s  %s %s\n",
				mark,
				util.PadRightDisplay(lb.Name, maxName),
				trackTag,
				lb.Commit,
				subject,
			)
		}
	}

	// 远端分支（按远端分开展示）
	if len(ov.RemoteGroups) == 0 {
		fmt.Println("\n远端分支: (无)")
		return
	}

	missingTrackingCount := 0
	for _, grp := range ov.RemoteGroups {
		fmt.Printf("\n远端分支 - %s (%d):\n", grp.Remote, len(grp.Branches))
		maxName := 0
		for _, rb := range grp.Branches {
			if w := util.DisplayWidth(rb.FullName); w > maxName {
				maxName = w
			}
		}
		if maxName > 40 {
			maxName = 40
		}
		for _, rb := range grp.Branches {
			var trackTag string
			if rb.HasLocalTracking {
				trackTag = fmt.Sprintf("[本地追溯: %s]", rb.LocalBranch)
			} else if rb.LocalNameExists {
				trackTag = fmt.Sprintf("[⚠️ 本地无追溯分支 · 同名 %s 已存在]", rb.ShortName)
				missingTrackingCount++
			} else {
				trackTag = "[⚠️ 本地无追溯分支]"
				missingTrackingCount++
			}
			subject := truncateRunes(rb.Subject, 45)
			fmt.Printf("    %s  %s  %s %s\n",
				util.PadRightDisplay(rb.FullName, maxName),
				util.PadRightDisplay(trackTag, 26),
				rb.Commit,
				subject,
			)
		}
	}

	if missingTrackingCount > 0 {
		fmt.Printf("\n💡 提示: 共有 %d 个远端分支在本地尚无对应追溯分支；检出时将自动提示并创建本地追溯分支。\n", missingTrackingCount)
	}
}

func pickBranchAndCheckout(ctx *appCtx, r *state.Repo, ov *gitinfo.BranchOverview) int {
	var items []pick.MenuItem
	idx := 1

	for _, lb := range ov.Locals {
		badge := "[本地]"
		if lb.IsCurrent {
			badge = "[*当前]"
		}
		detail := "(无上游追踪)"
		if lb.Upstream != "" {
			if lb.Track != "" {
				detail = fmt.Sprintf("(-> %s, %s)", lb.Upstream, lb.Track)
			} else {
				detail = fmt.Sprintf("(-> %s)", lb.Upstream)
			}
		}
		items = append(items, pick.MenuItem{
			Key:    strconv.Itoa(idx),
			Label:  lb.Name,
			Badge:  badge,
			Detail: detail,
			Value:  branchChoice{isRemote: false, local: lb},
		})
		idx++
	}

	for _, grp := range ov.RemoteGroups {
		for _, rb := range grp.Branches {
			badge := fmt.Sprintf("[%s]", grp.Remote)
			var detail string
			if rb.HasLocalTracking {
				detail = fmt.Sprintf("(本地追溯: %s)", rb.LocalBranch)
			} else if rb.LocalNameExists {
				detail = fmt.Sprintf("⚠️ 本地无追溯分支 (同名本地分支 %s 已存在)", rb.ShortName)
			} else {
				detail = fmt.Sprintf("⚠️ 本地无追溯分支 (检出将新建本地分支 %s)", rb.ShortName)
			}
			items = append(items, pick.MenuItem{
				Key:    strconv.Itoa(idx),
				Label:  rb.FullName,
				Badge:  badge,
				Detail: detail,
				Value:  branchChoice{isRemote: true, remote: rb},
			})
			idx++
		}
	}

	if len(items) == 0 {
		fmt.Println("当前仓库没有可供切换的分支。")
		return 0
	}

	items = append(items, pick.MenuItem{
		Key:   "0",
		Label: "[取消 / 不切换]",
	})

	chosen, cancelled := selectMenu(
		ctx,
		"\n选择要 checkout 的分支 (方向键移动，回车确认，0/q 取消):",
		"请选择要切换的分支编号 (0/q 取消): ",
		items,
	)
	if cancelled || chosen == nil || chosen.Key == "0" || strings.EqualFold(chosen.Key, "q") {
		fmt.Println("已取消切换分支。")
		return 0
	}

	choice, ok := chosen.Value.(branchChoice)
	if !ok {
		return 0
	}
	return checkoutBranchWithConfirm(ctx, r, ov, choice)
}

func checkoutBranchWithConfirm(ctx *appCtx, r *state.Repo, ov *gitinfo.BranchOverview, choice branchChoice) int {
	currentLabel := ov.CurrentBranch
	if currentLabel == "" {
		if ov.Detached && ov.HeadCommit != "" {
			currentLabel = "HEAD@" + ov.HeadCommit
		} else {
			currentLabel = "(无)"
		}
	}

	// 1. 本地分支切换
	if !choice.isRemote {
		lb := choice.local
		if lb.IsCurrent {
			fmt.Printf("当前已处于本地分支 [%s]，无需切换。\n", lb.Name)
			return 0
		}
		warnIfDirty(r)

		if !confirmPrompt(ctx, fmt.Sprintf("[第 1/2 次确认] 确定要将仓库 %s 从 [%s] 切换到本地分支 [%s] 吗？ [y/N]: ", r.Name, currentLabel, lb.Name)) {
			fmt.Println("已取消切换分支。")
			return 0
		}
		if !confirmPrompt(ctx, fmt.Sprintf("[第 2/2 次确认] 再次确认执行 checkout -> [%s] (此操作将更新工作区文件)？ [y/N]: ", lb.Name)) {
			fmt.Println("已取消切换分支。")
			return 0
		}

		msg, err := gitinfo.GitCheckoutBranch(r.Path, ctx.cfg.GitExe, lb.Name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		if msg != "" {
			fmt.Println(msg)
		}
		refreshRepoState(ctx, r)
		fmt.Printf("✅ 已成功切换到本地分支 [%s]。\n", lb.Name)
		return 0
	}

	// 2. 远端分支切换
	rb := choice.remote
	if rb.HasLocalTracking {
		if rb.LocalBranch == ov.CurrentBranch {
			fmt.Printf("当前已处于追踪 [%s] 的本地分支 [%s]，无需切换。\n", rb.FullName, rb.LocalBranch)
			return 0
		}
		fmt.Printf("💡 提示: 远端分支 [%s] 已有本地追溯分支 [%s]，将直接切换到本地分支 [%s]。\n", rb.FullName, rb.LocalBranch, rb.LocalBranch)
		warnIfDirty(r)

		if !confirmPrompt(ctx, fmt.Sprintf("[第 1/2 次确认] 确定要将仓库 %s 从 [%s] 切换到本地追溯分支 [%s] (追踪 %s) 吗？ [y/N]: ", r.Name, currentLabel, rb.LocalBranch, rb.FullName)) {
			fmt.Println("已取消切换分支。")
			return 0
		}
		if !confirmPrompt(ctx, fmt.Sprintf("[第 2/2 次确认] 再次确认执行 checkout -> [%s] (此操作将更新工作区文件)？ [y/N]: ", rb.LocalBranch)) {
			fmt.Println("已取消切换分支。")
			return 0
		}

		msg, err := gitinfo.GitCheckoutBranch(r.Path, ctx.cfg.GitExe, rb.LocalBranch)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		if msg != "" {
			fmt.Println(msg)
		}
		refreshRepoState(ctx, r)
		fmt.Printf("✅ 已成功切换到本地追溯分支 [%s] (追踪 %s)。\n", rb.LocalBranch, rb.FullName)
		return 0
	}

	// 远端分支在本地无对应追溯分支：给出明确提醒
	fmt.Printf("⚠️ 提醒: 本地不存在对应远端分支 [%s] 的追溯分支。\n", rb.FullName)
	targetLocal := rb.ShortName
	if rb.LocalNameExists {
		suggested := fmt.Sprintf("%s-%s", rb.Remote, strings.ReplaceAll(rb.ShortName, "/", "-"))
		fmt.Printf("⚠️ 注意: 本地已存在同名分支 [%s]（但未追踪 [%s]），无法直接创建同名分支。\n", rb.ShortName, rb.FullName)
		inputName := strings.TrimSpace(readPrompt(ctx, fmt.Sprintf("请输入新建本地追溯分支名 (直接回车使用 [%s]，输入 q 取消): ", suggested)))
		if strings.EqualFold(inputName, "q") || strings.EqualFold(inputName, "quit") {
			fmt.Println("已取消切换分支。")
			return 0
		}
		if inputName != "" {
			targetLocal = inputName
		} else {
			targetLocal = suggested
		}
		for _, lb := range ov.Locals {
			if lb.Name == targetLocal {
				fmt.Fprintf(os.Stderr, "本地分支 [%s] 已存在，已取消操作。\n", targetLocal)
				return 1
			}
		}
	} else {
		fmt.Printf("💡 检出后将自动新建本地分支 [%s] 并设置上游追踪 [%s]。\n", targetLocal, rb.FullName)
	}

	warnIfDirty(r)

	if !confirmPrompt(ctx, fmt.Sprintf("[第 1/2 次确认] 确定基于远端 [%s] 新建本地追溯分支 [%s] 并切换吗？ [y/N]: ", rb.FullName, targetLocal)) {
		fmt.Println("已取消切换分支。")
		return 0
	}
	if !confirmPrompt(ctx, fmt.Sprintf("[第 2/2 次确认] 再次确认执行 checkout -b %s --track %s (此操作将更新工作区文件)？ [y/N]: ", targetLocal, rb.FullName)) {
		fmt.Println("已取消切换分支。")
		return 0
	}

	msg, err := gitinfo.GitCheckoutRemoteTrack(r.Path, ctx.cfg.GitExe, targetLocal, rb.FullName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	if msg != "" {
		fmt.Println(msg)
	}
	refreshRepoState(ctx, r)
	fmt.Printf("✅ 已新建并切换到本地追溯分支 [%s] (追踪 %s)。\n", targetLocal, rb.FullName)
	return 0
}

func warnIfDirty(r *state.Repo) {
	if r != nil && r.Dirty {
		fmt.Printf("⚠️ 警告: 当前工作区存在未提交改动 (暂存:%d, 未暂存:%d, 未跟踪:%d)，切换分支可能导致冲突或改动被带入目标分支！\n",
			r.Staged, r.Unstaged, r.Untracked)
	}
}

func findBranchChoice(ov *gitinfo.BranchOverview, name string) (branchChoice, bool) {
	name = strings.TrimSpace(name)
	if name == "" || ov == nil {
		return branchChoice{}, false
	}
	// 优先精确匹配本地分支
	for _, lb := range ov.Locals {
		if lb.Name == name {
			return branchChoice{isRemote: false, local: lb}, true
		}
	}
	// 再匹配远端分支完整名 (如 origin/dev)
	for _, grp := range ov.RemoteGroups {
		for _, rb := range grp.Branches {
			if rb.FullName == name {
				return branchChoice{isRemote: true, remote: rb}, true
			}
		}
	}
	// 最后尝试按远端短名唯一匹配 (当用户只敲了 dev 且本地没有 dev、只有一个远端有 dev)
	var matched []gitinfo.RemoteBranch
	for _, grp := range ov.RemoteGroups {
		for _, rb := range grp.Branches {
			if rb.ShortName == name {
				matched = append(matched, rb)
			}
		}
	}
	if len(matched) == 1 {
		return branchChoice{isRemote: true, remote: matched[0]}, true
	}
	return branchChoice{}, false
}

func branchCandidates(ctx *appCtx) []string {
	if ctx == nil || ctx.res == nil {
		return nil
	}
	r := ctx.res.TargetRepo()
	if r == nil {
		return nil
	}
	ov, err := gitinfo.GetBranches(r.Path, ctx.cfg.GitExe)
	if err != nil || ov == nil {
		return nil
	}
	out := make([]string, 0, len(ov.Locals))
	for _, lb := range ov.Locals {
		out = append(out, lb.Name)
	}
	for _, grp := range ov.RemoteGroups {
		for _, rb := range grp.Branches {
			out = append(out, rb.FullName)
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	if max <= 3 {
		return string(rs[:max])
	}
	return string(rs[:max-3]) + "..."
}
