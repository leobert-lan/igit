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
	cmd.WaitDelay = 3 * time.Second
	if auth.Token != "" || auth.SSHPassphrase != "" {
		injectGitAuth(cmd, auth)
		return
	}
	ov := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GCM_INTERACTIVE":     "never",
	}
	for k, v := range expandExtraEnv(os.Environ(), auth.ExtraEnv) {
		ov[k] = v
	}
	unset := []string{"GIT_ASKPASS", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "IGIT_ASKPASS_MODE", "IGIT_AUTH_USER", "IGIT_AUTH_TOKEN", "IGIT_SSH_PASSPHRASE"}
	if auth.ProbeAskPass {
		if exe := resolveAskPassExe(auth); exe != "" {
			ov["SSH_ASKPASS"] = exe
			ov["SSH_ASKPASS_REQUIRE"] = "force"
			ov["IGIT_ASKPASS_MODE"] = "probe"
			if os.Getenv("DISPLAY") == "" {
				ov["DISPLAY"] = ":0"
			}
		}
	}
	cmd.Env = mergeEnv(os.Environ(), ov, unset...)
}

// GitFetchCaptured 非交互执行 git fetch（强制关闭终端密码弹窗防卡死，带超时）。
func GitFetchCaptured(dir, gitExe, remote string, auth GitAuthContext) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := append(buildAuthGitPrefixArgs(auth, true), "-C", dir, "fetch")
	if remote != "" {
		cmdArgs = append(cmdArgs, remote)
	}
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.allSecrets()...)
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

	cmdArgs := append(buildAuthGitPrefixArgs(auth, true), "-C", dir, "pull", "--ff-only")
	if remote != "" {
		cmdArgs = append(cmdArgs, remote)
		if branch != "" {
			cmdArgs = append(cmdArgs, branch)
		}
	}
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.allSecrets()...)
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

	cmdArgs := append(buildAuthGitPrefixArgs(auth, true), "-C", dir, "push")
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
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.allSecrets()...)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("push 失败: %s", msg)
		}
		return "", fmt.Errorf("push 失败: %v", err)
	}
	return msg, nil
}

// GitPushRefspecsCaptured 非交互执行指定 refspecs 的 git push（供 share 与 syncer-meta 推送使用）。
func GitPushRefspecsCaptured(dir, gitExe, remote string, refspecs []string, extraArgs []string, auth GitAuthContext) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	cmdArgs := append(buildAuthGitPrefixArgs(auth, true), "-C", dir, "push")
	cmdArgs = append(cmdArgs, extraArgs...)
	if remote != "" {
		cmdArgs = append(cmdArgs, remote)
	}
	cmdArgs = append(cmdArgs, refspecs...)
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.allSecrets()...)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("push 失败: %s", msg)
		}
		return "", fmt.Errorf("push 失败: %v", err)
	}
	return msg, nil
}

// HasCommits 检查仓库是否已有至少一个提交（排除刚 git init 的空仓）。
func HasCommits(dir, gitExe string) bool {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-C", dir, "rev-parse", "--verify", "HEAD")
	return cmd.Run() == nil
}

// ListLocalBranchNames 返回仓库所有本地分支名（按字母排序）。
func ListLocalBranchNames(dir, gitExe string) ([]string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-C", dir, "for-each-ref", "--format=%(refname:short)", "refs/heads/")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("读取本地分支失败: %w", err)
	}
	var branches []string
	for _, line := range strings.Split(string(out), "\n") {
		if b := strings.TrimSpace(line); b != "" {
			branches = append(branches, b)
		}
	}
	return branches, nil
}

// SetLocalGitConfig 在指定仓库的本地 .git/config 写入配置项（如 http.<origin>.proxy ""）。
func SetLocalGitConfig(dir, gitExe, key, value string) error {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-C", dir, "config", "--local", key, value)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("写入本地 git config (%s) 失败: %s (%v)", key, strings.TrimSpace(string(out)), err)
	}
	return nil
}
