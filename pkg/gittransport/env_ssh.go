package gittransport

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

// ResolveGit 定位 git 可执行文件；找不到或自定义路径未通过白名单校验则返回空串。
func ResolveGit(explicit string) string {
	if explicit != "" {
		clean, err := ValidateGitExe(explicit)
		if err != nil {
			return ""
		}
		if p, err := exec.LookPath(clean); err == nil {
			return p
		}
	}
	p, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	return p
}

// ResolveGitBundledSSH 在 Windows 上查找与给定 git.exe 同发行包的 usr\bin\ssh.exe；非 Windows 返回空串。
func ResolveGitBundledSSH(gitExe string) string {
	if runtime.GOOS != "windows" {
		return ""
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return ""
	}
	dir := filepath.Dir(filepath.Clean(exe))
	// 典型结构：<GitRoot>\cmd\git.exe 或 <GitRoot>\mingw64\bin\git.exe 或 <GitRoot>\bin\git.exe
	candidates := []string{
		filepath.Join(filepath.Dir(dir), "usr", "bin", "ssh.exe"),
		filepath.Join(filepath.Dir(filepath.Dir(dir)), "usr", "bin", "ssh.exe"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

// BuildProbeSSHCommand 仅当调用方与用户环境均未设置 GIT_SSH_COMMAND / GIT_SSH 时，
// 构造附带 ConnectTimeout（严禁注入 BatchMode=yes）的安全 SSH 命令。
func BuildProbeSSHCommand(gitExe string, connectTimeoutSec int, baseEnv []string) string {
	if connectTimeoutSec <= 0 {
		return ""
	}
	for _, item := range baseEnv {
		if idx := strings.IndexByte(item, '='); idx >= 0 {
			k := item[:idx]
			v := strings.TrimSpace(item[idx+1:])
			if v == "" {
				continue
			}
			if strings.EqualFold(k, "GIT_SSH_COMMAND") || strings.EqualFold(k, "GIT_SSH") {
				return ""
			}
		}
	}
	sshBin := "ssh"
	if runtime.GOOS == "windows" {
		// 若未检测到 Windows 原生 OpenSSH Agent 命名管道，优先复用 Git 自带 usr/bin/ssh.exe 以保持 SSH_ASKPASS_REQUIRE 语义一致
		if !windowsOpenSSHAgentPipeAvailable() {
			if bundled := ResolveGitBundledSSH(gitExe); bundled != "" {
				sshBin = filepath.ToSlash(bundled)
			}
		}
	}
	if strings.ContainsAny(sshBin, " \t") {
		sshBin = `"` + sshBin + `"`
	}
	return fmt.Sprintf("%s -o ConnectTimeout=%d", sshBin, connectTimeoutSec)
}

// LongPath 在 Windows 上为超长路径加 \\?\ 前缀，绕开 MAX_PATH 限制。
func LongPath(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\`) {
		return p
	}
	if !filepath.IsAbs(p) || len(p) < 200 {
		return p
	}
	return `\\?\` + p
}

// SafeJoinUnder 严格限制 relPath 必须落在 baseDir 子树内，阻止 .. 穿越与符号链接越界。
func SafeJoinUnder(baseDir, relPath string) (string, error) {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		return "", errors.New("路径不能为空")
	}
	if filepath.IsAbs(relPath) || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, `\`) {
		return "", errors.New("不允许绝对路径")
	}
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	baseReal, err := filepath.EvalSymlinks(baseAbs)
	if err != nil {
		baseReal = baseAbs
	}
	joined := filepath.Join(baseReal, filepath.FromSlash(relPath))
	clean := filepath.Clean(joined)

	relCheck, err := filepath.Rel(baseReal, clean)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errors.New("非法路径越界")
	}
	if realTarget, err := filepath.EvalSymlinks(clean); err == nil {
		relReal, rerr := filepath.Rel(baseReal, realTarget)
		if rerr != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
			return "", errors.New("禁止访问符号链接越界目标")
		}
		return realTarget, nil
	}
	return clean, nil
}

// MergeEnv 在基础环境变量上移除 unsetKeys 并覆盖 overrides（Windows 大小写不敏感去重）。
func MergeEnv(base []string, overrides map[string]string, unsetKeys ...string) []string {
	caseInsensitive := runtime.GOOS == "windows"
	normKey := func(k string) string {
		if caseInsensitive {
			return strings.ToUpper(k)
		}
		return k
	}
	dropKeys := make(map[string]bool, len(overrides)+len(unsetKeys))
	for k := range overrides {
		dropKeys[normKey(k)] = true
	}
	for _, k := range unsetKeys {
		dropKeys[normKey(k)] = true
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, item := range base {
		k := item
		if idx := strings.IndexByte(item, '='); idx >= 0 {
			k = item[:idx]
		}
		if dropKeys[normKey(k)] {
			continue
		}
		out = append(out, item)
	}
	for k, v := range overrides {
		if v == "" && (k == envAuthToken || k == envSSHPassphrase || k == legacyEnvAuthToken || k == legacyEnvSSHPassphrase) {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

// ExpandNoProxy 合并额外环境变量，针对 NO_PROXY / no_proxy 自动去重追加而非覆盖原有列表。
func ExpandNoProxy(base []string, extra map[string]string) map[string]string {
	if len(extra) == 0 {
		return nil
	}
	existing := make(map[string]string, len(base))
	for _, item := range base {
		if idx := strings.IndexByte(item, '='); idx >= 0 {
			k := item[:idx]
			existing[k] = item[idx+1:]
			if runtime.GOOS == "windows" {
				existing[strings.ToUpper(k)] = item[idx+1:]
			}
		}
	}
	out := make(map[string]string, len(extra))
	for k, v := range extra {
		if (strings.EqualFold(k, "NO_PROXY")) && strings.TrimSpace(v) != "" {
			cur := strings.TrimSpace(existing[k])
			if cur == "" && runtime.GOOS == "windows" {
				cur = strings.TrimSpace(existing[strings.ToUpper(k)])
			}
			if cur == "" {
				out[k] = strings.TrimSpace(v)
				continue
			}
			seen := map[string]bool{}
			var parts []string
			for _, seg := range strings.Split(cur+","+v, ",") {
				s := strings.TrimSpace(seg)
				if s != "" && !seen[strings.ToLower(s)] {
					seen[strings.ToLower(s)] = true
					parts = append(parts, s)
				}
			}
			out[k] = strings.Join(parts, ",")
			continue
		}
		out[k] = v
	}
	return out
}

// ParseRemoteURL 从远端 URL 中解析出用户名、主机名以及是否为 HTTP(S)。
func ParseRemoteURL(raw string) (user, host string, isHTTPS bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		u, err := url.Parse(raw)
		if err == nil {
			isHTTPS = true
			host = u.Host
			if u.User != nil {
				user = u.User.Username()
				if h := u.Hostname(); h != "" {
					host = h
				}
			} else if idx := strings.Index(host, "@"); idx >= 0 {
				user = host[:idx]
				host = host[idx+1:]
			}
			return user, host, isHTTPS
		}
	}
	if strings.HasPrefix(raw, "ssh://") {
		if u, err := url.Parse(raw); err == nil {
			if u.User != nil {
				user = u.User.Username()
			}
			host = u.Hostname()
			return user, host, false
		}
	}
	if strings.Contains(raw, "@") && strings.Contains(raw, ":") && !strings.Contains(raw, "://") {
		parts := strings.SplitN(raw, "@", 2)
		user = parts[0]
		hostPart := parts[1]
		if colon := strings.Index(hostPart, ":"); colon >= 0 {
			host = hostPart[:colon]
		} else {
			host = hostPart
		}
		return user, host, false
	}
	return "", "", false
}

// BuildRemoteURLWithUser 为 HTTPS URL 注入或替换用户名；newUser 为空时移除 URL 中的用户名。
func BuildRemoteURLWithUser(rawURL, newUser string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return "", fmt.Errorf("只支持为 HTTP/HTTPS 协议远端注入用户名: %s", rawURL)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	newUser = strings.TrimSpace(newUser)
	if newUser == "" {
		u.User = nil
	} else {
		u.User = url.User(newUser)
	}
	return u.String(), nil
}

// StripURLCredentials 移除 HTTP(S) URL 中的用户名与密码，确保绝不落盘明文凭据。
func StripURLCredentials(raw string) string {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// RewriteRemoteURLProtocol 在 SSH 与 HTTPS 之间转换 Git 远端 URL（支持反代子路径与非标准 SSH 端口）。
func RewriteRemoteURLProtocol(rawURL, targetProto, providerBaseURL string) (string, bool) {
	rawURL = strings.TrimSpace(rawURL)
	targetProto = strings.ToLower(strings.TrimSpace(targetProto))
	if rawURL == "" || (targetProto != "https" && targetProto != "ssh") {
		return "", false
	}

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
	exe := resolveAskPassExe(askPassExe)
	if exe == "" {
		return errors.New("无法解析 askpass 辅助程序")
	}
	safeExe, cleanup := prepareAskPassPath(exe)
	if cleanup != nil {
		defer cleanup()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sshAdd, keyPath)
	cmd.Stdin = nil
	cmd.WaitDelay = 3 * time.Second
	ov := map[string]string{
		"SSH_ASKPASS":         safeExe,
		"SSH_ASKPASS_REQUIRE": "force",
		EnvAskPassMode:        "reply",
		envSSHPassphrase:      passphrase,
	}
	if os.Getenv("DISPLAY") == "" {
		ov["DISPLAY"] = ":0"
	}
	cmd.Env = MergeEnv(os.Environ(), ov)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := SanitizeSecrets(strings.TrimSpace(string(out)), passphrase)
		if msg != "" {
			return fmt.Errorf("ssh-add 失败: %s", msg)
		}
		return fmt.Errorf("ssh-add 失败: %v", err)
	}
	return nil
}

// ValidateRemoteName 校验远端名，防止以 "-" 开头导致 Git 参数注入。
func ValidateRemoteName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("远端名不能为空")
	}
	if strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n") {
		return fmt.Errorf("非法远端名: %s", name)
	}
	return nil
}

// ValidateRefArg 校验 ref 参数，防止参数注入。
func ValidateRefArg(ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return errors.New("引用名不能为空")
	}
	if strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, "\r\n") {
		return fmt.Errorf("非法引用参数: %s", ref)
	}
	return nil
}
