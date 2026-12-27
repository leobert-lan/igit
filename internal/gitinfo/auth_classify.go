package gitinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
)

var registeredAskPassExe atomic.Value // string

// RegisterSelfAskPass 注册当前 igit 主程序路径供 GIT_ASKPASS / SSH_ASKPASS 使用。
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

const askPassPromptMarker = "[IGIT_ASKPASS_PROMPT]"

// AuthFailureKind 标识远端鉴权失败的具体类型。
type AuthFailureKind string

const (
	AuthFailureNone          AuthFailureKind = ""
	AuthFailureHTTPS         AuthFailureKind = "https"          // 需要 HTTPS 用户名与密码/令牌
	AuthFailureSSHPassphrase AuthFailureKind = "ssh_passphrase" // 需要 SSH 私钥口令或 SSH 登录密码
)

// AuthFailureInfo 描述从 git 远端命令输出中解析出的鉴权失败上下文。
type AuthFailureInfo struct {
	Kind       AuthFailureKind `json:"kind"`
	Prompt     string          `json:"prompt,omitempty"`
	Detail     string          `json:"detail,omitempty"`
	SSHKeyPath string          `json:"ssh_key_path,omitempty"`
}

// ExtractAskPassPrompt 提取内部 askpass 探测标记中的原始提示文本。
func ExtractAskPassPrompt(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if idx := strings.Index(line, askPassPromptMarker); idx >= 0 {
			return strings.TrimSpace(line[idx+len(askPassPromptMarker):])
		}
	}
	return ""
}

// CleanAskPassOutput 移除内部探测标记行，保留对用户可读的错误摘要。
func CleanAskPassOutput(output string) string {
	if !strings.Contains(output, askPassPromptMarker) {
		return strings.TrimSpace(output)
	}
	lines := strings.Split(output, "\n")
	kept := make([]string, 0, len(lines))
	var prompt string
	for _, line := range lines {
		if idx := strings.Index(line, askPassPromptMarker); idx >= 0 {
			if p := strings.TrimSpace(line[idx+len(askPassPromptMarker):]); p != "" && prompt == "" {
				prompt = p
			}
			continue
		}
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	if prompt != "" {
		if len(kept) == 0 {
			return "需要身份验证: " + prompt
		}
		return fmt.Sprintf("需要身份验证 (%s): %s", prompt, strings.Join(kept, "\n"))
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// ClassifyGitAuthError 判断 git 远端命令错误输出是否属于凭据缺失或鉴权失败。
func ClassifyGitAuthError(output string, isHTTPS bool) (AuthFailureInfo, bool) {
	cleaned := CleanAskPassOutput(output)
	low := strings.ToLower(output)

	// 1. 优先识别 askpass 探测捕获的真实提示
	if prompt := ExtractAskPassPrompt(output); prompt != "" {
		pLow := strings.ToLower(prompt)
		// SSH 首次连接未知主机指纹确认不属于密码输入，避免误导为口令弹窗
		if strings.Contains(pLow, "continue connecting") || strings.Contains(pLow, "fingerprint") || strings.Contains(pLow, "authenticity of host") {
			return AuthFailureInfo{}, false
		}
		if strings.Contains(pLow, "passphrase") || strings.Contains(prompt, "口令") {
			return AuthFailureInfo{
				Kind:       AuthFailureSSHPassphrase,
				Prompt:     prompt,
				Detail:     cleaned,
				SSHKeyPath: ExtractSSHKeyPath(prompt, cleaned),
			}, true
		}
		if !isHTTPS && (strings.Contains(pLow, "password") || strings.Contains(prompt, "密码")) {
			return AuthFailureInfo{
				Kind:       AuthFailureSSHPassphrase,
				Prompt:     prompt,
				Detail:     cleaned,
				SSHKeyPath: ExtractSSHKeyPath(prompt, cleaned),
			}, true
		}
		if strings.Contains(pLow, "username") || strings.Contains(pLow, "password") || strings.Contains(prompt, "用户名") || strings.Contains(prompt, "密码") {
			return AuthFailureInfo{
				Kind:   AuthFailureHTTPS,
				Prompt: prompt,
				Detail: cleaned,
			}, true
		}
	}

	// 2. 识别 HTTPS / Git 凭据缺失与认证拒绝
	httpsPatterns := []string{
		"could not read username",
		"could not read password",
		"terminal prompts disabled",
		"authentication failed",
		"http basic: access denied",
		"invalid username or password",
		"invalid username or token",
		"bad credentials",
		"logon failed",
		"returned error: 401",
		"status 401",
		"authorization failed",
		"未能读取",
		"认证失败",
		"身份验证失败",
	}
	for _, pat := range httpsPatterns {
		if strings.Contains(low, pat) {
			kind := AuthFailureHTTPS
			sshKey := ""
			if !isHTTPS && strings.Contains(low, "passphrase") {
				kind = AuthFailureSSHPassphrase
				sshKey = ExtractSSHKeyPath("", cleaned)
			}
			return AuthFailureInfo{
				Kind:       kind,
				Detail:     cleaned,
				SSHKeyPath: sshKey,
			}, true
		}
	}

	if isHTTPS {
		httpsExtra := []string{
			"returned error: 403",
			"unauthorized",
			"access denied",
			"anonymous access",
			"permission to ",
		}
		for _, pat := range httpsExtra {
			if strings.Contains(low, pat) {
				return AuthFailureInfo{
					Kind:   AuthFailureHTTPS,
					Detail: cleaned,
				}, true
			}
		}
	}

	// 3. 识别 SSH 私钥口令提示或口令错误
	sshPassPatterns := []string{
		"enter passphrase for key",
		"bad passphrase",
		"incorrect passphrase",
		"passphrase for key",
	}
	for _, pat := range sshPassPatterns {
		if strings.Contains(low, pat) {
			return AuthFailureInfo{
				Kind:       AuthFailureSSHPassphrase,
				Detail:     cleaned,
				SSHKeyPath: ExtractSSHKeyPath("", cleaned),
			}, true
		}
	}

	return AuthFailureInfo{}, false
}

// mergeEnv 在基础环境变量上移除 unsetKeys 并覆盖 overrides，避免重复键导致跨平台行为不一致。
func mergeEnv(base []string, overrides map[string]string, unsetKeys ...string) []string {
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
		if v == "" && (k == "IGIT_AUTH_TOKEN" || k == "IGIT_SSH_PASSPHRASE") {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

// expandExtraEnv 合并额外环境变量，针对 NO_PROXY / no_proxy 自动追加而非覆盖原有列表。
func expandExtraEnv(base []string, extra map[string]string) map[string]string {
	if len(extra) == 0 {
		return nil
	}
	existing := make(map[string]string, len(base))
	for _, item := range base {
		if idx := strings.IndexByte(item, '='); idx >= 0 {
			existing[item[:idx]] = item[idx+1:]
		}
	}
	out := make(map[string]string, len(extra))
	for k, v := range extra {
		if (k == "NO_PROXY" || k == "no_proxy") && strings.TrimSpace(v) != "" {
			cur := strings.TrimSpace(existing[k])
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

func resolveAskPassExe(auth GitAuthContext) string {
	if strings.TrimSpace(auth.AskPassExe) != "" {
		return strings.TrimSpace(auth.AskPassExe)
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

// buildAuthGitPrefixArgs 构造置于 -C 之前的 -c 配置参数：
// 1. 当显式提供 Token 时禁用系统 credential.helper，避免 macOS Keychain / Windows GCM 截胡或覆盖用户刚输入的凭据；
// 2. 在非交互模式且未提供 Token 时清除外部 core.askPass，防止系统图形弹窗或外部脚本抢占/阻塞 GUI 凭据流；
// 3. 若启用协议临时改写（方式A：SSH <-> HTTPS），注入 url.<new>.insteadOf=<old>，不改动 .git/config；
// 4. 当有效 HTTPS 远端 URL 已内嵌旧用户名且本次指定了不同用户名时，通过临时 url.<new>.insteadOf=<old> 覆盖本次请求用户名。
func buildAuthGitPrefixArgs(auth GitAuthContext, nonInteractive bool) []string {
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
