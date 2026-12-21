package gitinfo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func attachNonInteractiveEnv(cmd *exec.Cmd, auth GitAuthContext) {
	if auth.Token != "" {
		injectGitAuth(cmd, auth)
		return
	}
	env := append([]string(nil), os.Environ()...)
	env = append(env, "GIT_TERMINAL_PROMPT=0")
	cmd.Env = env
}

// GitFetchCaptured 非交互执行 git fetch（强制关闭终端密码弹窗防卡死，带超时）。
func GitFetchCaptured(dir, gitExe, remote string, auth GitAuthContext) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := []string{"-C", dir, "fetch"}
	if remote != "" {
		cmdArgs = append(cmdArgs, remote)
	}
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.Token)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("fetch 失败: %s", msg)
		}
		return "", fmt.Errorf("fetch 失败: %v", err)
	}
	return msg, nil
}

// GitPullFFOnlyCaptured 非交互执行 git pull --ff-only。
func GitPullFFOnlyCaptured(dir, gitExe, remote, branch string, auth GitAuthContext) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := []string{"-C", dir, "pull", "--ff-only"}
	if remote != "" {
		cmdArgs = append(cmdArgs, remote)
		if branch != "" {
			cmdArgs = append(cmdArgs, branch)
		}
	}
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.Token)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("pull 失败: %s", msg)
		}
		return "", fmt.Errorf("pull 失败: %v", err)
	}
	return msg, nil
}

// GitPushCaptured 非交互执行 git push。
func GitPushCaptured(dir, gitExe, remote, branch string, extraArgs []string, auth GitAuthContext) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := []string{"-C", dir, "push"}
	if remote != "" {
		cmdArgs = append(cmdArgs, remote)
		if branch != "" {
			cmdArgs = append(cmdArgs, branch)
		}
	}
	cmdArgs = append(cmdArgs, extraArgs...)
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.Token)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("push 失败: %s", msg)
		}
		return "", fmt.Errorf("push 失败: %v", err)
	}
	return msg, nil
}
