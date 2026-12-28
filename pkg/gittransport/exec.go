package gittransport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultWaitDelay 是进程超时后等待孙进程关闭管道的兜底时长，避免 CombinedOutput 永久阻塞。
const DefaultWaitDelay = 3 * time.Second

// AuthContext 传递给 Git 命令执行器的非交互鉴权、代理与环境上下文。
type AuthContext struct {
	User            string
	Token           string
	SSHPassphrase   string
	RemoteURL       string            // 原远端 URL（支持临时覆盖 HTTPS 用户名或协议改写）
	RewriteToURL    string            // 临时协议改写或动态端点改写目标 URL（-c url.<to>.insteadOf=<from>）
	ProbeAskPass    bool              // 无 SSH 口令时挂载探测模式 SSH_ASKPASS，避免非交互阻塞并捕获真实提示
	AskPassExe      string            // 可选：覆盖 askpass 程序路径（主要供单测使用，默认 os.Executable()）
	SSHCommand      string            // 可选：显式指定 GIT_SSH_COMMAND（仅当环境未配置时生效）
	ExtraGitConfigs []string          // 可选：额外追加的 git -c 参数（如 AndroidGit 预认证、代理绕过等）
	ExtraEnv        map[string]string // 可选：额外环境变量（NO_PROXY/no_proxy 自动追加合并）
	Redactions      []string          // 可选：错误输出中需要额外脱敏的敏感片段
	WaitDelay       time.Duration     // 可选：管道关闭宽限时长（默认 3s）
}

// AllSecrets 返回所有需要在错误与日志中脱敏的敏感字符串。
func (a AuthContext) AllSecrets() []string {
	out := make([]string, 0, 2+len(a.Redactions))
	if a.Token != "" {
		out = append(out, a.Token)
	}
	if a.SSHPassphrase != "" {
		out = append(out, a.SSHPassphrase)
	}
	for _, r := range a.Redactions {
		if r != "" {
			out = append(out, r)
		}
	}
	return out
}

// BuildGitPrefixArgs 构造置于 -C 之前的 -c 配置参数：
// 1. 显式传入 Token 时禁用系统 credential.helper，避免 macOS Keychain / Windows GCM 截胡或弹窗；
// 2. 非交互且无 Token 时清空 core.askPass，防止外部图形弹窗阻塞后台进程；
// 3. 若启用临时协议/地址改写，注入 url.<to>.insteadOf=<from>，绝不脏 .git/config；
// 4. 若有效 HTTPS URL 内嵌旧用户名且本次指定不同用户名，通过临时 insteadOf 覆盖本次请求用户名。
func BuildGitPrefixArgs(auth AuthContext, nonInteractive bool) []string {
	var args []string
	if auth.Token != "" {
		args = append(args, "-c", "credential.helper=")
	} else if nonInteractive {
		args = append(args, "-c", "core.askPass=")
	}
	effectiveURL := auth.RemoteURL
	if auth.RewriteToURL != "" && auth.RemoteURL != "" && auth.RewriteToURL != auth.RemoteURL {
		args = append(args, "-c", fmt.Sprintf("url.%s.insteadOf=%s", auth.RewriteToURL, auth.RemoteURL))
		effectiveURL = auth.RewriteToURL
	}
	if auth.User != "" && effectiveURL != "" {
		urlUser, _, isHTTPS := ParseRemoteURL(effectiveURL)
		if isHTTPS && urlUser != "" && urlUser != auth.User {
			if rewritten, err := BuildRemoteURLWithUser(effectiveURL, auth.User); err == nil && rewritten != effectiveURL {
				args = append(args, "-c", fmt.Sprintf("url.%s.insteadOf=%s", rewritten, effectiveURL))
			}
		}
	}
	if len(auth.ExtraGitConfigs) > 0 {
		args = append(args, auth.ExtraGitConfigs...)
	}
	return args
}

// InjectInteractiveEnv 为交互式终端 Git 命令注入可选 Token / SSH 口令与扩展环境变量。
func InjectInteractiveEnv(cmd *exec.Cmd, auth AuthContext) (cleanup func()) {
	baseEnv := os.Environ()
	if auth.Token == "" && auth.SSHPassphrase == "" {
		if len(auth.ExtraEnv) > 0 {
			cmd.Env = MergeEnv(baseEnv, ExpandNoProxy(baseEnv, auth.ExtraEnv))
		}
		return nil
	}
	exe := resolveAskPassExe(auth.AskPassExe)
	if exe == "" {
		if len(auth.ExtraEnv) > 0 {
			cmd.Env = MergeEnv(baseEnv, ExpandNoProxy(baseEnv, auth.ExtraEnv))
		}
		return nil
	}
	safeExe, clean := prepareAskPassPath(exe)
	ov := map[string]string{
		EnvAskPassMode:        "reply",
		"GIT_TERMINAL_PROMPT": "0",
		"GCM_INTERACTIVE":     "never",
	}
	for k, v := range ExpandNoProxy(baseEnv, auth.ExtraEnv) {
		ov[k] = v
	}
	var unset []string
	if auth.Token != "" {
		ov["GIT_ASKPASS"] = safeExe
		ov[envAuthUser] = auth.User
		ov[envAuthToken] = auth.Token
	} else {
		unset = append(unset, "GIT_ASKPASS", envAuthUser, envAuthToken, legacyEnvAuthUser, legacyEnvAuthToken)
	}
	if auth.SSHPassphrase != "" {
		ov["SSH_ASKPASS"] = safeExe
		ov["SSH_ASKPASS_REQUIRE"] = "force"
		ov[envSSHPassphrase] = auth.SSHPassphrase
		if os.Getenv("DISPLAY") == "" {
			ov["DISPLAY"] = ":0"
		}
	} else {
		unset = append(unset, "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", envSSHPassphrase, legacyEnvSSHPassphrase)
	}
	cmd.Env = MergeEnv(baseEnv, ov, unset...)
	return clean
}

// PrepareCmd 构造严格非交互、防卡死、大小写安全环境变量的 Git 命令。
// 调用方在命令结束后应调用返回的 cleanup（当非 nil 时）以清理 Windows 空格路径转发器。
func PrepareCmd(ctx context.Context, gitExe string, auth AuthContext, args ...string) (*exec.Cmd, func()) {
	fullArgs := append(BuildGitPrefixArgs(auth, true), args...)
	cmd := exec.CommandContext(ctx, gitExe, fullArgs...)
	wd := auth.WaitDelay
	if wd <= 0 {
		wd = DefaultWaitDelay
	}
	cmd.WaitDelay = wd

	baseEnv := os.Environ()
	ov := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GCM_INTERACTIVE":     "never",
		"GIT_EDITOR":          "true",
		"GIT_SEQUENCE_EDITOR": "true",
		"LC_MESSAGES":         "C",
	}
	unset := []string{
		"LC_ALL",
		"GIT_ASKPASS", "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE",
		EnvAskPassMode, LegacyEnvAskPassMode,
		envAuthUser, envAuthToken, envSSHPassphrase,
		legacyEnvAuthUser, legacyEnvAuthToken, legacyEnvSSHPassphrase,
	}

	for k, v := range ExpandNoProxy(baseEnv, auth.ExtraEnv) {
		ov[k] = v
	}
	if auth.SSHCommand != "" {
		ov["GIT_SSH_COMMAND"] = auth.SSHCommand
	}

	var cleanup func()
	if auth.Token != "" || auth.SSHPassphrase != "" {
		if exe := resolveAskPassExe(auth.AskPassExe); exe != "" {
			safeExe, clean := prepareAskPassPath(exe)
			cleanup = clean
			ov[EnvAskPassMode] = "reply"
			if auth.Token != "" {
				ov["GIT_ASKPASS"] = safeExe
				ov[envAuthUser] = auth.User
				ov[envAuthToken] = auth.Token
			}
			if auth.SSHPassphrase != "" {
				ov["SSH_ASKPASS"] = safeExe
				ov["SSH_ASKPASS_REQUIRE"] = "force"
				ov[envSSHPassphrase] = auth.SSHPassphrase
				if os.Getenv("DISPLAY") == "" {
					ov["DISPLAY"] = ":0"
				}
			}
		}
	} else if auth.ProbeAskPass {
		if exe := resolveAskPassExe(auth.AskPassExe); exe != "" {
			safeExe, clean := prepareAskPassPath(exe)
			cleanup = clean
			ov["SSH_ASKPASS"] = safeExe
			ov["SSH_ASKPASS_REQUIRE"] = "force"
			ov[EnvAskPassMode] = "probe"
			if os.Getenv("DISPLAY") == "" {
				ov["DISPLAY"] = ":0"
			}
		}
	}

	cmd.Env = MergeEnv(baseEnv, ov, unset...)
	return cmd, cleanup
}

// RunGit 执行非交互 Git 命令，自动脱敏输出并在失败时返回结构化 *TransportError。
func RunGit(ctx context.Context, gitExe string, auth AuthContext, isHTTPS bool, args ...string) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", &TransportError{
			Kind:    ErrKindOther,
			Message: "未找到 git 可执行文件",
			Cause:   errors.New("git binary not found"),
		}
	}
	cmd, cleanup := PrepareCmd(ctx, exe, auth, args...)
	if cleanup != nil {
		defer cleanup()
	}
	out, err := cmd.CombinedOutput()
	msg := SanitizeSecrets(strings.TrimSpace(string(out)), auth.AllSecrets()...)
	if err != nil {
		// 若 ctx 已超时，保留 DeadlineExceeded 供 ClassifyError 准确归类
		cause := err
		if ctx.Err() != nil {
			cause = ctx.Err()
		}
		te := ClassifyError(cause, msg, isHTTPS)
		if te.EffectiveURL == "" {
			if auth.RewriteToURL != "" {
				te.EffectiveURL = auth.RewriteToURL
			} else {
				te.EffectiveURL = auth.RemoteURL
			}
		}
		return msg, te
	}
	return msg, nil
}

// ProbeResult 描述一次轻量远端探活结果，含远端分支最新 SHA（用于零流量跳过无变化 Fetch）。
type ProbeResult struct {
	Reachable     bool   `json:"reachable"`
	RepoExists    bool   `json:"repo_exists"`
	BranchExists  bool   `json:"branch_exists"`
	RemoteHeadSHA string `json:"remote_head_sha,omitempty"`
	LatencyMS     int64  `json:"latency_ms,omitempty"`
	Message       string `json:"message,omitempty"`
}

// ProbeGitRemote 使用 git ls-remote --heads 对标准 SSH/HTTPS 远端执行轻量无锁探活。
// 若 expectedBranch 非空，仅探测 refs/heads/<expectedBranch> 并在分支存在时返回 RemoteHeadSHA。
func ProbeGitRemote(ctx context.Context, repoDir, gitExe, remoteOrURL, expectedBranch string, auth AuthContext, isHTTPS bool) (*ProbeResult, error) {
	start := time.Now()
	if strings.TrimSpace(remoteOrURL) == "" {
		return &ProbeResult{}, &TransportError{
			Kind:    ErrKindOther,
			Message: "远端名或 URL 不能为空",
		}
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return &ProbeResult{}, &TransportError{
			Kind:    ErrKindOther,
			Message: "未找到 git 可执行文件",
		}
	}

	probeAuth := auth
	if !isHTTPS && probeAuth.SSHCommand == "" {
		connectSec := 5
		if dl, ok := ctx.Deadline(); ok {
			rem := int(time.Until(dl).Seconds())
			if rem >= 1 && rem < connectSec {
				connectSec = rem
			}
		}
		if !hasRepoCoreSSHCommand(ctx, repoDir, exe) {
			probeAuth.SSHCommand = BuildProbeSSHCommand(exe, connectSec, os.Environ())
		}
	}

	var args []string
	args = append(args, "--no-optional-locks")
	if strings.TrimSpace(repoDir) != "" {
		args = append(args, "-C", repoDir)
	}
	args = append(args, "ls-remote", "--heads", remoteOrURL)
	wantRef := ""
	if b := strings.TrimSpace(expectedBranch); b != "" {
		if err := ValidateRefArg(b); err != nil {
			return &ProbeResult{}, &TransportError{Kind: ErrKindOther, Message: err.Error(), Cause: err}
		}
		wantRef = "refs/heads/" + b
		args = append(args, wantRef)
	}

	out, err := RunGit(ctx, exe, probeAuth, isHTTPS, args...)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		var te *TransportError
		errors.As(err, &te)
		res := &ProbeResult{
			LatencyMS: latency,
			Message:   err.Error(),
		}
		low := strings.ToLower(out + " " + err.Error())
		if strings.Contains(low, "repository not found") ||
			strings.Contains(low, "returned error: 404") ||
			strings.Contains(low, "does not appear to be a git repository") {
			res.Reachable = true
			res.RepoExists = false
			return res, err
		}
		if te != nil && te.Kind != ErrKindUnreachable && te.Kind != ErrKindOther {
			// 主机实际响应了（鉴权/证书/指纹/507 等），而非网络离线
			res.Reachable = true
		}
		return res, err
	}

	res := &ProbeResult{
		Reachable:  true,
		RepoExists: true,
		LatencyMS:  latency,
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		sha, ref := fields[0], fields[1]
		if wantRef == "" || ref == wantRef {
			res.BranchExists = true
			res.RemoteHeadSHA = sha
			break
		}
	}
	return res, nil
}

func hasRepoCoreSSHCommand(ctx context.Context, repoDir, gitExe string) bool {
	cCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var args []string
	if strings.TrimSpace(repoDir) != "" {
		args = append(args, "-C", repoDir)
	}
	args = append(args, "config", "--get", "core.sshCommand")
	out, err := exec.CommandContext(cCtx, gitExe, args...).Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// Fetch 执行 ctx 驱动的非交互 git fetch。
func Fetch(ctx context.Context, repoDir, gitExe, remote string, refspecs []string, prune bool, auth AuthContext, isHTTPS bool) (string, error) {
	args := []string{"-C", repoDir, "fetch"}
	if prune {
		args = append(args, "--prune")
	}
	if remote != "" {
		if err := ValidateRemoteName(remote); err != nil {
			return "", &TransportError{Kind: ErrKindOther, Message: err.Error(), Cause: err}
		}
		args = append(args, remote)
	}
	for _, rs := range refspecs {
		if s := strings.TrimSpace(rs); s != "" {
			if err := ValidateRefArg(s); err != nil {
				return "", &TransportError{Kind: ErrKindOther, Message: err.Error(), Cause: err}
			}
			args = append(args, s)
		}
	}
	return RunGit(ctx, gitExe, auth, isHTTPS, args...)
}

// PullFFOnly 执行 ctx 驱动的非交互 git pull --ff-only。
func PullFFOnly(ctx context.Context, repoDir, gitExe, remote, branch string, auth AuthContext, isHTTPS bool) (string, error) {
	args := []string{"-C", repoDir, "pull", "--ff-only"}
	if remote != "" {
		if err := ValidateRemoteName(remote); err != nil {
			return "", &TransportError{Kind: ErrKindOther, Message: err.Error(), Cause: err}
		}
		args = append(args, remote)
		if branch != "" {
			if err := ValidateRefArg(branch); err != nil {
				return "", &TransportError{Kind: ErrKindOther, Message: err.Error(), Cause: err}
			}
			args = append(args, branch)
		}
	}
	return RunGit(ctx, gitExe, auth, isHTTPS, args...)
}

// PushRefspecs 执行 ctx 驱动的非交互 git push（支持显式 refspecs 与额外参数如 -u / --tags）。
func PushRefspecs(ctx context.Context, repoDir, gitExe, remote string, refspecs, extraArgs []string, auth AuthContext, isHTTPS bool) (string, error) {
	args := []string{"-C", repoDir, "push"}
	args = append(args, extraArgs...)
	if remote != "" {
		if err := ValidateRemoteName(remote); err != nil {
			return "", &TransportError{Kind: ErrKindOther, Message: err.Error(), Cause: err}
		}
		args = append(args, remote)
	}
	for _, rs := range refspecs {
		if s := strings.TrimSpace(rs); s != "" {
			args = append(args, s)
		}
	}
	return RunGit(ctx, gitExe, auth, isHTTPS, args...)
}
