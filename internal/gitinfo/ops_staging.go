package gitinfo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/leobert-lan/igit/internal/util"
)

func nonInteractiveGitCmd(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	env := append([]string(nil), os.Environ()...)
	env = append(env,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_EDITOR=true",
		"GIT_SEQUENCE_EDITOR=true",
	)
	cmd.Env = env
	return cmd
}

func normalizeSafePaths(dir string, paths []string) ([]string, error) {
	out := make([]string, 0, len(paths))
	seen := map[string]bool{}
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if _, err := safeJoinUnder(dir, p); err != nil {
			return nil, err
		}
		slash := filepath.ToSlash(p)
		if !seen[slash] {
			seen[slash] = true
			out = append(out, slash)
		}
	}
	return out, nil
}

// GitStageFiles 将指定路径或全部改动加入暂存区。
func GitStageFiles(dir, gitExe string, paths []string, all bool) error {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var cmdArgs []string
	if all {
		cmdArgs = []string{"-C", dir, "add", "-A"}
	} else {
		clean, err := normalizeSafePaths(dir, paths)
		if err != nil {
			return err
		}
		if len(clean) == 0 {
			return errors.New("未指定待暂存文件")
		}
		cmdArgs = append([]string{"-C", dir, "add", "--"}, clean...)
	}

	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("暂存失败: %s", msg)
		}
		return fmt.Errorf("暂存失败: %v", err)
	}
	return nil
}

// GitUnstageFiles 将指定路径或全部暂存改动撤回工作区（兼容无 HEAD 初始仓库）。
func GitUnstageFiles(dir, gitExe string, paths []string, all bool) error {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	hasHead := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "rev-parse", "--verify", "HEAD").Run() == nil

	var cmdArgs []string
	if all {
		if hasHead {
			cmdArgs = []string{"-C", dir, "reset", "HEAD"}
		} else {
			cmdArgs = []string{"-C", dir, "rm", "-r", "--cached", "."}
		}
	} else {
		clean, err := normalizeSafePaths(dir, paths)
		if err != nil {
			return err
		}
		if len(clean) == 0 {
			return errors.New("未指定待取消暂存文件")
		}
		if hasHead {
			cmdArgs = append([]string{"-C", dir, "reset", "HEAD", "--"}, clean...)
		} else {
			cmdArgs = append([]string{"-C", dir, "rm", "--cached", "-r", "--"}, clean...)
		}
	}

	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("取消暂存失败: %s", msg)
		}
		return fmt.Errorf("取消暂存失败: %v", err)
	}
	return nil
}

// GitDiscardFiles 丢弃已跟踪文件的工作区修改，或删除指定的未跟踪文件。
func GitDiscardFiles(dir, gitExe string, trackedPaths, untrackedPaths []string) error {
	if len(trackedPaths) == 0 && len(untrackedPaths) == 0 {
		return errors.New("未指定要丢弃的文件")
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if len(trackedPaths) > 0 {
		clean, err := normalizeSafePaths(dir, trackedPaths)
		if err != nil {
			return err
		}
		if len(clean) > 0 {
			cmdArgs := append([]string{"-C", dir, "checkout", "--"}, clean...)
			cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
			if out, err := cmd.CombinedOutput(); err != nil {
				msg := strings.TrimSpace(string(out))
				if msg != "" {
					return fmt.Errorf("还原工作区改动失败: %s", msg)
				}
				return fmt.Errorf("还原工作区改动失败: %v", err)
			}
		}
	}

	if len(untrackedPaths) > 0 {
		baseAbs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		baseReal, err := filepath.EvalSymlinks(baseAbs)
		if err != nil {
			baseReal = baseAbs
		}
		for _, raw := range untrackedPaths {
			p := strings.TrimSpace(raw)
			if p == "" {
				continue
			}
			full, err := safeJoinUnder(dir, p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(baseReal, full)
			if err != nil || rel == "." || rel == ".git" || strings.HasPrefix(rel, ".git"+string(filepath.Separator)) {
				return fmt.Errorf("禁止删除受保护路径: %s", p)
			}
			if err := os.RemoveAll(util.LongPath(full)); err != nil {
				return fmt.Errorf("删除未跟踪文件失败 (%s): %v", p, err)
			}
		}
	}
	return nil
}

// CommitOptions 控制提交行为。
type CommitOptions struct {
	Amend    bool
	StageAll bool
}

// GitCommitOptions 执行灵活提交（支持仅提交暂存区、全量暂存提交、Amend 修订提交）。
func GitCommitOptions(dir, gitExe, message string, opts CommitOptions) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", errors.New("提交说明不能为空")
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if opts.StageAll {
		addCmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "add", "-A")
		if out, err := addCmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("暂存改动失败: %s (%v)", strings.TrimSpace(string(out)), err)
		}
	}

	cmdArgs := []string{"-C", dir, "commit", "-m", message}
	if opts.Amend {
		cmdArgs = append(cmdArgs, "--amend")
	}
	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("提交失败: %s", msg)
		}
		return "", fmt.Errorf("提交失败: %v", err)
	}
	return msg, nil
}

// GitHeadCommitMessage 获取最近一次 HEAD 提交的完整说明（供 Amend 预填）。
func GitHeadCommitMessage(dir, gitExe string) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "log", "-1", "--format=%B", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "", errors.New("当前仓库尚无历史提交")
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}
