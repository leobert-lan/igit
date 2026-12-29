package gitinfo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/leobert-lan/igit/internal/util"
)

// MergeResult 描述 merge / cherry-pick 执行结果，将冲突转化为一等结构化状态。
type MergeResult struct {
	Status    string   `json:"status"` // "ok" | "up_to_date" | "conflict"
	Output    string   `json:"output"`
	Conflicts []string `json:"conflicts,omitempty"`
}

// GitCreateBranch 新建分支（可选指定起点 ref 与是否立即切换）。
func GitCreateBranch(dir, gitExe, name, startPoint string, checkout bool) (string, error) {
	if err := ValidateBranchName(dir, gitExe, name); err != nil {
		return "", err
	}
	startPoint = strings.TrimSpace(startPoint)
	if startPoint != "" {
		if err := ValidateRefArg(startPoint); err != nil {
			return "", err
		}
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var cmdArgs []string
	if checkout {
		cmdArgs = []string{"-C", dir, "checkout", "-b", name}
	} else {
		cmdArgs = []string{"-C", dir, "branch", name}
	}
	if startPoint != "" {
		cmdArgs = append(cmdArgs, startPoint)
	}
	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("创建分支失败: %s", msg)
		}
		return "", fmt.Errorf("创建分支失败: %v", err)
	}
	return msg, nil
}

// GitRenameBranch 重命名本地分支。
func GitRenameBranch(dir, gitExe, oldName, newName string) (string, error) {
	if err := ValidateRefArg(oldName); err != nil {
		return "", err
	}
	if err := ValidateBranchName(dir, gitExe, newName); err != nil {
		return "", err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "branch", "-m", oldName, newName)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("重命名分支失败: %s", msg)
		}
		return "", fmt.Errorf("重命名分支失败: %v", err)
	}
	return msg, nil
}

// GitDeleteBranch 删除本地分支（默认 -d 安全删除，force=true 时使用 -D）。
func GitDeleteBranch(dir, gitExe, name string, force bool) (string, error) {
	if err := ValidateRefArg(name); err != nil {
		return "", err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	flag := "-d"
	if force {
		flag = "-D"
	}
	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "branch", flag, name)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("删除分支失败: %s", msg)
		}
		return "", fmt.Errorf("删除分支失败: %v", err)
	}
	return msg, nil
}

// GitMerge 将指定分支/引用合并到当前分支；若发生合并冲突返回结构化冲突状态而非裸错。
func GitMerge(dir, gitExe, ref, mode string) (*MergeResult, error) {
	if err := ValidateRefArg(ref); err != nil {
		return nil, err
	}
	if op := GetRepoOpState(dir, gitExe, nil); op.Kind != "" {
		return nil, fmt.Errorf("仓库正处于 %s 进行中状态，请先完成或中止当前操作", op.Kind)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := []string{"-C", dir, "merge", "--no-edit"}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "no-ff":
		cmdArgs = append(cmdArgs, "--no-ff")
	case "ff-only":
		cmdArgs = append(cmdArgs, "--ff-only")
	}
	cmdArgs = append(cmdArgs, ref)

	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err == nil {
		status := "ok"
		low := strings.ToLower(msg)
		if strings.Contains(low, "already up to date") || strings.Contains(low, "already up-to-date") {
			status = "up_to_date"
		}
		return &MergeResult{Status: status, Output: msg}, nil
	}

	op := GetRepoOpState(dir, gitExe, nil)
	if op.Kind == "merge" || op.ConflictCount > 0 {
		return &MergeResult{
			Status:    "conflict",
			Output:    msg,
			Conflicts: op.Conflicts,
		}, nil
	}
	if msg != "" {
		return nil, fmt.Errorf("合并失败: %s", msg)
	}
	return nil, fmt.Errorf("合并失败: %v", err)
}

// GitRebase 将当前分支变基至指定分支/引用；若发生冲突返回结构化冲突状态而非裸错。
func GitRebase(dir, gitExe, ref string) (*MergeResult, error) {
	if err := ValidateRefArg(ref); err != nil {
		return nil, err
	}
	if op := GetRepoOpState(dir, gitExe, nil); op.Kind != "" {
		return nil, fmt.Errorf("仓库正处于 %s 进行中状态，请先完成或中止当前操作", op.Kind)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "rebase", ref)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err == nil {
		status := "ok"
		low := strings.ToLower(msg)
		if strings.Contains(low, "is up to date") || strings.Contains(low, "up-to-date") {
			status = "up_to_date"
		}
		return &MergeResult{Status: status, Output: msg}, nil
	}

	op := GetRepoOpState(dir, gitExe, nil)
	if op.Kind == "rebase" || op.ConflictCount > 0 {
		return &MergeResult{
			Status:    "conflict",
			Output:    msg,
			Conflicts: op.Conflicts,
		}, nil
	}
	if msg != "" {
		return nil, fmt.Errorf("变基失败: %s", msg)
	}
	return nil, fmt.Errorf("变基失败: %v", err)
}

// GitCherryPick 挑拣指定提交至当前分支，冲突时返回结构化冲突状态。
func GitCherryPick(dir, gitExe, sha string) (*MergeResult, error) {
	sha = strings.TrimSpace(sha)
	if !isSafeHexRef(sha) {
		return nil, fmt.Errorf("无效提交哈希: %s", sha)
	}
	if op := GetRepoOpState(dir, gitExe, nil); op.Kind != "" {
		return nil, fmt.Errorf("仓库正处于 %s 进行中状态，请先完成或中止当前操作", op.Kind)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "cherry-pick", sha)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err == nil {
		return &MergeResult{Status: "ok", Output: msg}, nil
	}

	op := GetRepoOpState(dir, gitExe, nil)
	if op.Kind == "cherry-pick" || op.ConflictCount > 0 {
		return &MergeResult{
			Status:    "conflict",
			Output:    msg,
			Conflicts: op.Conflicts,
		}, nil
	}
	if msg != "" {
		return nil, fmt.Errorf("Cherry-pick 失败: %s", msg)
	}
	return nil, fmt.Errorf("Cherry-pick 失败: %v", err)
}

// GitResolveConflict 按策略（ours / theirs / mark）解决单个冲突文件并标记暂存。
func GitResolveConflict(dir, gitExe, relPath, strategy string) error {
	full, err := safeJoinUnder(dir, relPath)
	if err != nil {
		return err
	}
	slash := filepath.ToSlash(strings.TrimSpace(relPath))
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case "ours", "theirs":
		flag := "--" + strings.ToLower(strings.TrimSpace(strategy))
		coCmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "checkout", flag, "--", slash)
		if out, cerr := coCmd.CombinedOutput(); cerr != nil {
			// 若一侧删除了该文件（modify/delete 冲突），checkout --ours/--theirs 会提示无此条目，此时按 rm 解决
			low := strings.ToLower(string(out))
			if strings.Contains(low, "does not have") {
				rmCmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "rm", "-f", "--", slash)
				if rmOut, rmErr := rmCmd.CombinedOutput(); rmErr != nil {
					return fmt.Errorf("解决删除冲突失败: %s", strings.TrimSpace(string(rmOut)))
				}
				return nil
			}
			return fmt.Errorf("采用 %s 版本失败: %s", strategy, strings.TrimSpace(string(out)))
		}
		addCmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "add", "--", slash)
		if out, aerr := addCmd.CombinedOutput(); aerr != nil {
			return fmt.Errorf("标记已解决失败: %s", strings.TrimSpace(string(out)))
		}
		return nil

	case "mark":
		// 若文件已被手工删除，走 git rm；否则走 git add
		if _, serr := os.Stat(util.LongPath(full)); os.IsNotExist(serr) {
			rmCmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "rm", "--", slash)
			if out, rerr := rmCmd.CombinedOutput(); rerr != nil {
				return fmt.Errorf("标记删除已解决失败: %s", strings.TrimSpace(string(out)))
			}
			return nil
		}
		addCmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "add", "--", slash)
		if out, aerr := addCmd.CombinedOutput(); aerr != nil {
			return fmt.Errorf("标记已解决失败: %s", strings.TrimSpace(string(out)))
		}
		return nil

	default:
		return fmt.Errorf("不支持的冲突解决策略: %s", strategy)
	}
}

// GitContinueOp 在所有冲突解决后完成并继续当前进行中的合并/挑拣/变基/回滚。
func GitContinueOp(dir, gitExe, message string) (string, error) {
	op := GetRepoOpState(dir, gitExe, nil)
	if op.Kind == "" {
		return "", errors.New("当前没有进行中的合并或变基操作")
	}
	if op.ConflictCount > 0 {
		return "", fmt.Errorf("尚有 %d 个冲突文件未解决", op.ConflictCount)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var cmdArgs []string
	switch op.Kind {
	case "merge":
		if m := strings.TrimSpace(message); m != "" {
			cmdArgs = []string{"-C", dir, "commit", "-m", m}
		} else {
			cmdArgs = []string{"-C", dir, "commit", "--no-edit"}
		}
	case "cherry-pick":
		cmdArgs = []string{"-C", dir, "cherry-pick", "--continue"}
	case "rebase":
		cmdArgs = []string{"-C", dir, "rebase", "--continue"}
	case "revert":
		cmdArgs = []string{"-C", dir, "revert", "--continue"}
	default:
		return "", fmt.Errorf("不支持继续操作类型: %s", op.Kind)
	}

	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("继续操作失败: %s", msg)
		}
		return "", fmt.Errorf("继续操作失败: %v", err)
	}
	return msg, nil
}

// GitAbortOp 中止当前进行中的合并/挑拣/变基/回滚操作。
func GitAbortOp(dir, gitExe string) (string, error) {
	op := GetRepoOpState(dir, gitExe, nil)
	if op.Kind == "" {
		return "", errors.New("当前没有可中止的操作")
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var cmdArgs []string
	switch op.Kind {
	case "merge":
		cmdArgs = []string{"-C", dir, "merge", "--abort"}
	case "cherry-pick":
		cmdArgs = []string{"-C", dir, "cherry-pick", "--abort"}
	case "rebase":
		cmdArgs = []string{"-C", dir, "rebase", "--abort"}
	case "revert":
		cmdArgs = []string{"-C", dir, "revert", "--abort"}
	default:
		return "", fmt.Errorf("不支持中止操作类型: %s", op.Kind)
	}

	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("中止操作失败: %s", msg)
		}
		return "", fmt.Errorf("中止操作失败: %v", err)
	}
	return msg, nil
}
