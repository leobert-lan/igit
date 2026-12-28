package gittransport

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// AskPassPromptMarker 是内部 askpass 探测模式输出到 stderr 的标记前缀。
const AskPassPromptMarker = "[IGIT_ASKPASS_PROMPT]"

// TransportErrorKind 标识 Git 传输与远端操作的结构化错误类别。
type TransportErrorKind string

const (
	ErrKindNone              TransportErrorKind = ""
	ErrKindUnreachable       TransportErrorKind = "unreachable"          // DNS/TCP/超时/连接拒绝/手机休眠断连
	ErrKindAuthHTTPS         TransportErrorKind = "auth_https"           // 401/403/HTTPS 凭据缺失或错误
	ErrKindAuthSSHPassphrase TransportErrorKind = "auth_ssh_passphrase"  // SSH 私钥需要口令或口令错误
	ErrKindAuthSSHKey        TransportErrorKind = "auth_ssh_key"         // SSH 公钥被拒且无口令提示
	ErrKindVaultLocked       TransportErrorKind = "vault_locked"         // 保险库未初始化或已锁定
	ErrKindSSHHostKeyUnknown TransportErrorKind = "ssh_host_key_unknown" // known_hosts 主机指纹未确认
	ErrKindStorageFull507    TransportErrorKind = "storage_full_507"     // AndroidGit HTTP 507 手机存储空间不足
	ErrKindTLSUntrusted      TransportErrorKind = "tls_untrusted"        // 自签名或无效 TLS 证书
	ErrKindNonFastForward    TransportErrorKind = "non_fast_forward"     // 远端拒绝非快进/已分叉
	ErrKindConflict          TransportErrorKind = "conflict"             // 本地合并冲突
	ErrKindOther             TransportErrorKind = "other"
)

// TransportError 是对外暴露的结构化传输错误，供调用方按 Kind 精准分流（标灰、弹凭据、弹指纹提示等）。
type TransportError struct {
	Kind         TransportErrorKind `json:"kind"`
	Remote       string             `json:"remote,omitempty"`
	EffectiveURL string             `json:"effective_url,omitempty"`
	ProviderID   string             `json:"provider_id,omitempty"`
	Prompt       string             `json:"prompt,omitempty"`       // Probe 模式捕获的原始提示
	SSHKeyPath   string             `json:"ssh_key_path,omitempty"` // 提取的私钥文件路径
	VaultCode    string             `json:"vault_code,omitempty"`   // "vault_uninitialized" | "vault_locked"
	HTTPStatus   int                `json:"http_status,omitempty"`
	Message      string             `json:"message"` // 已脱敏且清理内部标记的人类可读说明
	Cause        error              `json:"-"`
}

func (e *TransportError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Cause != nil {
		return CleanAskPassOutput(e.Cause.Error())
	}
	return string(e.Kind)
}

func (e *TransportError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// AuthFailureKind 标识远端鉴权失败的具体类型（兼容 igit 既有调用）。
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
		if idx := strings.Index(line, AskPassPromptMarker); idx >= 0 {
			return strings.TrimSpace(line[idx+len(AskPassPromptMarker):])
		}
	}
	return ""
}

// CleanAskPassOutput 移除内部探测标记行，保留对用户可读的错误摘要。
func CleanAskPassOutput(output string) string {
	if !strings.Contains(output, AskPassPromptMarker) {
		return strings.TrimSpace(output)
	}
	lines := strings.Split(output, "\n")
	kept := make([]string, 0, len(lines))
	var prompt string
	for _, line := range lines {
		if idx := strings.Index(line, AskPassPromptMarker); idx >= 0 {
			if p := strings.TrimSpace(line[idx+len(AskPassPromptMarker):]); p != "" && prompt == "" {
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

// SanitizeSecrets 将输出或错误信息中的敏感凭据替换为 ***。
func SanitizeSecrets(msg string, secrets ...string) string {
	if msg == "" {
		return msg
	}
	for _, secret := range secrets {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	return msg
}

// ClassifyGitAuthError 判断 git 远端命令错误输出是否属于凭据缺失或鉴权失败（HTTPS / SSH 口令）。
func ClassifyGitAuthError(output string, isHTTPS bool) (AuthFailureInfo, bool) {
	cleaned := CleanAskPassOutput(output)
	low := strings.ToLower(output)

	// 1. 优先识别 askpass 探测捕获的真实提示
	if prompt := ExtractAskPassPrompt(output); prompt != "" {
		pLow := strings.ToLower(prompt)
		// SSH 首次连接未知主机指纹确认不属于密码输入，避免误导为口令弹窗
		if isSSHHostKeyPrompt(pLow) {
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

func isSSHHostKeyPrompt(pLow string) bool {
	return strings.Contains(pLow, "continue connecting") ||
		strings.Contains(pLow, "fingerprint") ||
		strings.Contains(pLow, "authenticity of host")
}

// ClassifyError 将原始错误与命令输出归纳为结构化的 *TransportError。
func ClassifyError(err error, output string, isHTTPS bool) *TransportError {
	if err == nil {
		return nil
	}
	var existing *TransportError
	if errors.As(err, &existing) {
		return existing
	}

	combined := strings.TrimSpace(output)
	if combined == "" {
		combined = err.Error()
	} else if !strings.Contains(combined, err.Error()) && !strings.HasPrefix(err.Error(), "exit status ") {
		combined = combined + "\n" + err.Error()
	}
	cleaned := CleanAskPassOutput(combined)
	low := strings.ToLower(combined)

	// 0. 上下文超时直接归类为网络不可达/超时
	if errors.Is(err, context.DeadlineExceeded) {
		return &TransportError{
			Kind:    ErrKindUnreachable,
			Message: cleaned,
			Cause:   err,
		}
	}

	// 1. 优先识别 Probe AskPass 提示（严格区分 known_hosts 指纹确认 vs 口令/密码）
	if prompt := ExtractAskPassPrompt(combined); prompt != "" {
		pLow := strings.ToLower(prompt)
		if isSSHHostKeyPrompt(pLow) {
			return &TransportError{
				Kind:    ErrKindSSHHostKeyUnknown,
				Prompt:  prompt,
				Message: cleaned,
				Cause:   err,
			}
		}
	}

	// 2. Host key verification failed
	if strings.Contains(low, "host key verification failed") ||
		strings.Contains(low, "remote host identification has changed") ||
		strings.Contains(low, "authenticity of host") {
		return &TransportError{
			Kind:    ErrKindSSHHostKeyUnknown,
			Prompt:  ExtractAskPassPrompt(combined),
			Message: cleaned,
			Cause:   err,
		}
	}

	// 3. HTTP 507 存储空间不足（AndroidGit）
	if strings.Contains(low, "returned error: 507") || strings.Contains(low, "http 507") || strings.Contains(low, "insufficient storage") {
		return &TransportError{
			Kind:       ErrKindStorageFull507,
			HTTPStatus: 507,
			Message:    cleaned,
			Cause:      err,
		}
	}

	// 4. TLS / 自签名证书校验失败
	for _, pat := range []string{
		"ssl certificate problem",
		"certificate verify failed",
		"self signed certificate",
		"self-signed certificate",
		"unable to get local issuer certificate",
		"x509: certificate",
		"server certificate verification failed",
	} {
		if strings.Contains(low, pat) {
			return &TransportError{
				Kind:    ErrKindTLSUntrusted,
				Message: cleaned,
				Cause:   err,
			}
		}
	}

	// 5. 鉴权失败（HTTPS 凭据 / SSH 口令）
	if info, ok := ClassifyGitAuthError(combined, isHTTPS); ok {
		kind := ErrKindAuthHTTPS
		httpStatus := 0
		if info.Kind == AuthFailureSSHPassphrase {
			kind = ErrKindAuthSSHPassphrase
		} else {
			if strings.Contains(low, "401") {
				httpStatus = 401
			} else if strings.Contains(low, "403") {
				httpStatus = 403
			}
		}
		return &TransportError{
			Kind:       kind,
			Prompt:     info.Prompt,
			SSHKeyPath: info.SSHKeyPath,
			HTTPStatus: httpStatus,
			Message:    info.Detail,
			Cause:      err,
		}
	}

	// 6. SSH 公钥被拒（无口令提示，多为未配置或未上传公钥）
	if !isHTTPS {
		for _, pat := range []string{
			"permission denied (publickey",
			"permission denied, please try again",
			"no such identity",
			"could not read from remote repository",
		} {
			if strings.Contains(low, pat) {
				// could not read from remote repository 可能是网络或仓库不存在，先排除网络/404
				if pat == "could not read from remote repository" && !strings.Contains(low, "permission denied") && !strings.Contains(low, "publickey") {
					continue
				}
				return &TransportError{
					Kind:    ErrKindAuthSSHKey,
					Message: cleaned,
					Cause:   err,
				}
			}
		}
	}

	// 7. 非快进 / 远端分支已分叉
	for _, pat := range []string{
		"non-fast-forward",
		"[rejected]",
		"fetch first",
		"not possible to fast-forward",
		"updates were rejected because the tip",
		"updates were rejected because the remote contains work",
	} {
		if strings.Contains(low, pat) && !strings.Contains(low, "deny updating a hidden ref") {
			return &TransportError{
				Kind:    ErrKindNonFastForward,
				Message: cleaned,
				Cause:   err,
			}
		}
	}

	// 8. 合并冲突
	for _, pat := range []string{
		"automatic merge failed",
		"merge conflict",
		"fix conflicts and then commit",
	} {
		if strings.Contains(low, pat) {
			return &TransportError{
				Kind:    ErrKindConflict,
				Message: cleaned,
				Cause:   err,
			}
		}
	}

	// 9. 网络不可达 / 超时 / 断连
	for _, pat := range []string{
		"could not resolve host",
		"could not resolve hostname",
		"could not connect to server",
		"failed to connect to",
		"connection refused",
		"connection timed out",
		"operation timed out",
		"timed out",
		"i/o timeout",
		"network is unreachable",
		"no route to host",
		"connection reset",
		"unexpected disconnect",
		"sideband packet",
		"remote end hung up",
		"name or service not known",
		"nodename nor servname",
		"temporary failure in name resolution",
		"proxyconnect",
		"couldn't connect to server",
	} {
		if strings.Contains(low, pat) {
			return &TransportError{
				Kind:    ErrKindUnreachable,
				Message: cleaned,
				Cause:   err,
			}
		}
	}

	return &TransportError{
		Kind:    ErrKindOther,
		Message: cleaned,
		Cause:   err,
	}
}
