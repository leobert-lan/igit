package gitinfo

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	sshKeyQuotedRe   = regexp.MustCompile(`(?i)passphrase\s+for\s+(?:key\s+)?['"]([^'"]+)['"]`)
	sshKeyUnquotedRe = regexp.MustCompile(`(?i)passphrase\s+for\s+(?:key\s+)?([^\s:'"]+)`)
)

// ExtractSSHKeyPath 从 OpenSSH / ssh-add 的口令提示或错误输出中提取私钥文件路径。
func ExtractSSHKeyPath(prompt, detail string) string {
	for _, text := range []string{prompt, detail} {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if m := sshKeyQuotedRe.FindStringSubmatch(text); len(m) >= 2 {
			if p := strings.TrimSpace(m[1]); p != "" {
				return p
			}
		}
		if m := sshKeyUnquotedRe.FindStringSubmatch(text); len(m) >= 2 {
			p := strings.TrimRight(strings.TrimSpace(m[1]), ":：")
			if p != "" && (strings.Contains(p, "/") || strings.Contains(p, "\\") || strings.HasPrefix(p, "~")) {
				return p
			}
		}
	}
	return ""
}

// ShortSSHKeyPath 将私钥完整路径中的用户主目录缩写为 ~，便于界面简洁展示。
func ShortSSHKeyPath(keyID string) string {
	s := strings.TrimSpace(keyID)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "host:") {
		return s[5:]
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return s
	}
	cleanHome := filepath.Clean(home)
	cleanPath := filepath.Clean(s)
	if strings.EqualFold(cleanPath, cleanHome) {
		return "~"
	}
	sep := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(strings.ToLower(cleanPath), strings.ToLower(cleanHome+sep)) {
			return "~" + cleanPath[len(cleanHome):]
		}
		return cleanPath
	}
	if strings.HasPrefix(cleanPath, cleanHome+sep) {
		return "~" + cleanPath[len(cleanHome):]
	}
	return cleanPath
}

// RewriteRemoteURLProtocol 在 SSH 与 HTTPS 之间转换 Git 远端 URL（支持反代子路径与非标准 SSH 端口）。
// providerBaseURL 可选，例如 "https://github.com" 或 "http://192.168.0.119/gitea"。
func RewriteRemoteURLProtocol(rawURL, targetProto, providerBaseURL string) (string, bool) {
	rawURL = strings.TrimSpace(rawURL)
	targetProto = strings.ToLower(strings.TrimSpace(targetProto))
	if rawURL == "" || (targetProto != "https" && targetProto != "ssh") {
		return "", false
	}

	// 1. 当前是 HTTP(S)
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		if targetProto == "https" {
			return rawURL, true
		}
		u, err := url.Parse(rawURL)
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		host := u.Hostname()
		repoPath := strings.TrimLeft(u.Path, "/")
		// 若提供平台 BaseURL 带反向代理子路径（如 /gitea），切回 SSH 时剥离该 HTTP 子路径
		if pb := strings.TrimSpace(providerBaseURL); pb != "" {
			if pu, perr := url.Parse(pb); perr == nil && strings.EqualFold(pu.Hostname(), host) {
				sub := strings.Trim(pu.Path, "/")
				if sub != "" && strings.HasPrefix(strings.ToLower(repoPath), strings.ToLower(sub)+"/") {
					repoPath = repoPath[len(sub)+1:]
				}
			}
		}
		if repoPath == "" {
			return "", false
		}
		return fmt.Sprintf("git@%s:%s", host, repoPath), true
	}

	// 2. 当前是 ssh://[user@]host[:port]/owner/repo.git 或 SCP user@host:owner/repo.git
	var host, repoPath string
	if strings.HasPrefix(rawURL, "ssh://") {
		u, err := url.Parse(rawURL)
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		host = u.Hostname()
		repoPath = strings.TrimLeft(u.Path, "/")
	} else if strings.Contains(rawURL, "@") && strings.Contains(rawURL, ":") && !strings.Contains(rawURL, "://") {
		afterAt := rawURL[strings.Index(rawURL, "@")+1:]
		colon := strings.Index(afterAt, ":")
		if colon <= 0 {
			return "", false
		}
		host = strings.TrimSpace(afterAt[:colon])
		repoPath = strings.TrimLeft(strings.TrimSpace(afterAt[colon+1:]), "/")
	} else {
		return "", false
	}

	if host == "" || repoPath == "" {
		return "", false
	}
	if targetProto == "ssh" {
		return rawURL, true
	}

	// SSH -> HTTP(S)
	if pb := strings.TrimSpace(providerBaseURL); pb != "" {
		if pu, perr := url.Parse(pb); perr == nil && (pu.Scheme == "http" || pu.Scheme == "https") && strings.EqualFold(pu.Hostname(), host) {
			pu.User = nil
			sub := strings.Trim(pu.Path, "/")
			origin := strings.ToLower(pu.Scheme) + "://" + pu.Host
			if sub != "" {
				if strings.HasPrefix(strings.ToLower(repoPath), strings.ToLower(sub)+"/") {
					return origin + "/" + repoPath, true
				}
				return origin + "/" + sub + "/" + repoPath, true
			}
			return origin + "/" + repoPath, true
		}
	}
	return fmt.Sprintf("https://%s/%s", host, repoPath), true
}

// SSHAgentAvailable 检测当前系统环境是否存在可用的 ssh-agent。
func SSHAgentAvailable() bool {
	if runtime.GOOS != "windows" && strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK")) == "" {
		return false
	}
	sshAdd, err := exec.LookPath("ssh-add")
	if err != nil || sshAdd == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sshAdd, "-l")
	err = cmd.Run()
	if err == nil {
		return true
	}
	var exitErr *exec.ExitError
	// ssh-add -l 返回 1 表示 agent 运行中但尚未加载任何密钥
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

// AddSSHKeyToAgent 将指定私钥使用口令非交互加载到系统 ssh-agent（依赖 SSH_ASKPASS）。
func AddSSHKeyToAgent(keyPath, passphrase, askPassExe string) error {
	keyPath = strings.TrimSpace(keyPath)
	if keyPath == "" || strings.HasPrefix(strings.ToLower(keyPath), "host:") {
		return errors.New("未识别到具体私钥文件路径，无法加载至 ssh-agent")
	}
	if keyPath == "~" || strings.HasPrefix(keyPath, "~/") || strings.HasPrefix(keyPath, "~\\") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			keyPath = filepath.Join(home, keyPath[1:])
		}
	}
	if _, err := os.Stat(keyPath); err != nil {
		return fmt.Errorf("私钥文件不存在: %s", keyPath)
	}
	if !SSHAgentAvailable() {
		return errors.New("当前环境未检测到运行中的 ssh-agent")
	}
	sshAdd, err := exec.LookPath("ssh-add")
	if err != nil {
		return errors.New("未找到 ssh-add 命令")
	}
	exe := resolveAskPassExe(GitAuthContext{AskPassExe: askPassExe})
	if exe == "" {
		return errors.New("无法解析 askpass 辅助程序")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sshAdd, keyPath)
	cmd.Stdin = nil
	ov := map[string]string{
		"SSH_ASKPASS":         exe,
		"SSH_ASKPASS_REQUIRE": "force",
		"IGIT_ASKPASS_MODE":   "reply",
		"IGIT_SSH_PASSPHRASE": passphrase,
	}
	if os.Getenv("DISPLAY") == "" {
		ov["DISPLAY"] = ":0"
	}
	cmd.Env = mergeEnv(os.Environ(), ov)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), passphrase)
		if msg != "" {
			return fmt.Errorf("ssh-add 失败: %s", msg)
		}
		return fmt.Errorf("ssh-add 失败: %v", err)
	}
	return nil
}
