package gittransport

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

const (
	// EnvAskPassMode 触发宿主进程进入自举 AskPass 模式的环境变量（"reply" | "probe"）。
	EnvAskPassMode = "GITTRANSPORT_ASKPASS_MODE"
	// LegacyEnvAskPassMode 兼容 igit 旧版环境变量。
	LegacyEnvAskPassMode = "IGIT_ASKPASS_MODE"

	envAuthUser      = "GITTRANSPORT_AUTH_USER"
	envAuthToken     = "GITTRANSPORT_AUTH_TOKEN"
	envSSHPassphrase = "GITTRANSPORT_SSH_PASSPHRASE"

	legacyEnvAuthUser      = "IGIT_AUTH_USER"
	legacyEnvAuthToken     = "IGIT_AUTH_TOKEN"
	legacyEnvSSHPassphrase = "IGIT_SSH_PASSPHRASE"
)

var registeredAskPassExe atomic.Value // string

// RegisterSelfAskPass 注册宿主可执行文件路径供 GIT_ASKPASS / SSH_ASKPASS 使用。
// 自动忽略 Go 测试二进制（*.test / *.test.exe），避免测试进程被 git 递归拉起。
func RegisterSelfAskPass(exe string) {
	exe = strings.TrimSpace(exe)
	if exe == "" || isGoTestBinary(exe) {
		return
	}
	registeredAskPassExe.Store(exe)
}

func isGoTestBinary(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

// MaybeHandleAskPass 供宿主二进制在 main() 最顶部单行调用：
//
//	if handled, code := gittransport.MaybeHandleAskPass(os.Args[1:]); handled {
//	    os.Exit(code)
//	}
//
// 行为保证：
// 1. 仅当环境变量 GITTRANSPORT_ASKPASS_MODE（或兼容 IGIT_ASKPASS_MODE）非空时才进入 AskPass 模式，绝不误伤任何宿主子命令；
// 2. 非 AskPass 模式下仅注册 os.Executable()（自动跳过 *.test / *.test.exe），零 I/O 零副作用，返回 (false, 0)。
func MaybeHandleAskPass(args []string) (handled bool, exitCode int) {
	return handleAskPassWithIO(args, os.Stdout, os.Stderr)
}

func handleAskPassWithIO(args []string, stdout, stderr io.Writer) (bool, int) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv(EnvAskPassMode)))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(os.Getenv(LegacyEnvAskPassMode)))
	}
	if mode == "" {
		if exe, err := os.Executable(); err == nil {
			RegisterSelfAskPass(exe)
		}
		return false, 0
	}

	prompt := strings.TrimSpace(strings.Join(args, " "))
	low := strings.ToLower(prompt)

	if mode == "probe" {
		if prompt != "" {
			fmt.Fprintf(stderr, "%s%s\n", AskPassPromptMarker, prompt)
		}
		return true, 1
	}

	getFirstEnv := func(keys ...string) string {
		for _, k := range keys {
			if v := os.Getenv(k); v != "" {
				return v
			}
		}
		return ""
	}

	if strings.Contains(low, "passphrase") || strings.Contains(prompt, "口令") {
		pass := getFirstEnv(envSSHPassphrase, legacyEnvSSHPassphrase)
		if pass == "" {
			if prompt != "" {
				fmt.Fprintf(stderr, "%s%s\n", AskPassPromptMarker, prompt)
			}
			return true, 1
		}
		fmt.Fprint(stdout, pass)
		return true, 0
	}
	if strings.Contains(low, "username") || strings.Contains(prompt, "用户名") {
		fmt.Fprint(stdout, getFirstEnv(envAuthUser, legacyEnvAuthUser))
		return true, 0
	}
	if strings.Contains(low, "password") || strings.Contains(prompt, "密码") {
		if tok := getFirstEnv(envAuthToken, legacyEnvAuthToken); tok != "" {
			fmt.Fprint(stdout, tok)
			return true, 0
		}
		if pass := getFirstEnv(envSSHPassphrase, legacyEnvSSHPassphrase); pass != "" {
			fmt.Fprint(stdout, pass)
			return true, 0
		}
		if prompt != "" {
			fmt.Fprintf(stderr, "%s%s\n", AskPassPromptMarker, prompt)
		}
		return true, 1
	}
	if prompt != "" {
		fmt.Fprintf(stderr, "%s%s\n", AskPassPromptMarker, prompt)
	}
	return true, 1
}

func resolveAskPassExe(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit)
	}
	if v, ok := registeredAskPassExe.Load().(string); ok && v != "" {
		return v
	}
	exe, err := os.Executable()
	if err != nil || isGoTestBinary(exe) {
		return ""
	}
	return exe
}
