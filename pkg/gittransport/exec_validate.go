package gittransport

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// HasControlChars 判断字符串是否包含 ASCII 控制字符（< 0x20 或 0x7f）。
func HasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// IsUNCPath 判断路径是否为 Windows/SMB UNC 网络共享路径（\\server\share、//server/share、\\?\UNC\...）。
func IsUNCPath(p string) bool {
	s := strings.TrimSpace(p)
	if strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, `//`) {
		if strings.HasPrefix(strings.ToUpper(s), `\\?\UNC\`) {
			return true
		}
		// 仅允许本机盘符长路径 \\?\C:\...，拒绝其它 \\ 开头路径
		if strings.HasPrefix(s, `\\?\`) && len(s) >= 6 && s[5] == ':' {
			return false
		}
		return true
	}
	return false
}

func hasDotDotSegment(p string) bool {
	norm := strings.ReplaceAll(p, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func matchAllowedBase(base string, allowed []string) bool {
	b := strings.TrimSpace(base)
	for _, a := range allowed {
		if runtime.GOOS == "windows" {
			if strings.EqualFold(b, a) {
				return true
			}
		} else if b == a {
			return true
		}
	}
	return false
}

// ValidateToolPath 校验外部工具可执行文件路径（防任意二进制执行 RCE、UNC 路径与符号链接逃逸）：
// - 空字符串视为“沿用 PATH 默认”；
// - 裸命令名仅允许白名单内文件名；
// - 路径形式要求绝对路径、无控制字符、无 ..、非 UNC，Stat 确认为普通文件，且 EvalSymlinks 后仍非 UNC 并命中文件名白名单。
func ValidateToolPath(raw string, allowedBaseNames ...string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if HasControlChars(s) {
		return "", errors.New("可执行路径不能包含控制字符")
	}
	if IsUNCPath(s) {
		return "", errors.New("禁止使用 UNC 网络共享路径作为可执行文件")
	}
	if hasDotDotSegment(s) {
		return "", errors.New("可执行路径禁止包含 .. 跳级段")
	}
	if !strings.ContainsAny(s, `/\`) {
		if !matchAllowedBase(s, allowedBaseNames) {
			return "", fmt.Errorf("不允许的工具名 %q（白名单: %s）", s, strings.Join(allowedBaseNames, ", "))
		}
		return s, nil
	}
	if !filepath.IsAbs(s) {
		return "", errors.New("自定义可执行文件必须使用绝对路径")
	}
	clean := filepath.Clean(s)
	fi, err := os.Stat(LongPath(clean))
	if err != nil {
		return "", fmt.Errorf("可执行文件不存在: %s", clean)
	}
	if fi.IsDir() {
		return "", fmt.Errorf("可执行路径不能是目录: %s", clean)
	}
	realPath, err := filepath.EvalSymlinks(clean)
	if err != nil {
		realPath = clean
	}
	if IsUNCPath(realPath) {
		return "", errors.New("禁止符号链接指向 UNC 网络路径")
	}
	if !matchAllowedBase(filepath.Base(clean), allowedBaseNames) && !matchAllowedBase(filepath.Base(realPath), allowedBaseNames) {
		return "", fmt.Errorf("可执行文件名不在允许白名单内 (%s): %s", strings.Join(allowedBaseNames, ", "), filepath.Base(realPath))
	}
	return clean, nil
}

// ValidateGitExe 校验自定义 git 可执行文件路径。
func ValidateGitExe(raw string) (string, error) {
	return ValidateToolPath(raw, "git", "git.exe")
}

// ValidateTigExe 校验自定义 tig 可执行文件路径。
func ValidateTigExe(raw string) (string, error) {
	return ValidateToolPath(raw, "tig", "tig.exe")
}

// AllowedTerminalBins 定义 term_cmd 模板允许拉起的终端模拟器白名单（禁止任意命令/壳脚本 RCE）。
var AllowedTerminalBins = []string{
	"wt", "wt.exe",
	"mintty", "mintty.exe",
	"alacritty", "alacritty.exe",
	"wezterm", "wezterm-gui", "wezterm.exe", "wezterm-gui.exe",
	"kitty",
	"gnome-terminal", "konsole", "xfce4-terminal", "xterm", "terminator", "tilix", "x-terminal-emulator",
	"open",
}

// SplitTemplateTokens 将命令模板安全切分为参数数组（支持双引号与单引号，拒绝未闭合引号与控制字符）。
func SplitTemplateTokens(tmpl string) ([]string, error) {
	if HasControlChars(tmpl) {
		return nil, errors.New("终端命令模板不能包含控制字符或换行")
	}
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	hasToken := false

	for i := 0; i < len(tmpl); i++ {
		ch := tmpl[i]
		switch {
		case inSingle:
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
		case inDouble:
			if ch == '"' {
				inDouble = false
			} else {
				cur.WriteByte(ch)
			}
		default:
			switch ch {
			case '\'':
				inSingle = true
				hasToken = true
			case '"':
				inDouble = true
				hasToken = true
			case ' ', '\t':
				if hasToken {
					tokens = append(tokens, cur.String())
					cur.Reset()
					hasToken = false
				}
			default:
				cur.WriteByte(ch)
				hasToken = true
			}
		}
	}
	if inSingle || inDouble {
		return nil, errors.New("终端命令模板存在未闭合引号")
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

// ValidateTermCmdTemplate 校验终端命令模板（防通过 term_cmd 注入壳命令或 RCE）：
// - 拒绝壳链式元字符（;、&&、||、|、`、$(、>、<）；
// - 主可执行文件必须在 AllowedTerminalBins 白名单中（若为绝对路径则进一步校验非 UNC/无 ..）。
func ValidateTermCmdTemplate(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if HasControlChars(s) {
		return errors.New("终端命令模板不能包含控制字符或换行")
	}
	for _, bad := range []string{";", "&&", "||", "|", "`", "$(", ">", "<"} {
		if strings.Contains(s, bad) {
			return fmt.Errorf("终端命令模板禁止包含壳元字符 %q", bad)
		}
	}
	tokens, err := SplitTemplateTokens(s)
	if err != nil {
		return err
	}
	if len(tokens) == 0 {
		return nil
	}
	bin := tokens[0]
	if IsUNCPath(bin) || hasDotDotSegment(bin) {
		return errors.New("终端命令主程序禁止使用 UNC 或 .. 路径")
	}
	if strings.ContainsAny(bin, `/\`) {
		if !filepath.IsAbs(bin) {
			return errors.New("终端命令主程序如含路径必须为绝对路径")
		}
		if !matchAllowedBase(filepath.Base(bin), AllowedTerminalBins) {
			return fmt.Errorf("终端命令主程序 %q 不在允许的终端白名单内", filepath.Base(bin))
		}
	} else if !matchAllowedBase(bin, AllowedTerminalBins) {
		return fmt.Errorf("终端命令主程序 %q 不在允许的终端白名单内", bin)
	}
	return nil
}

// BuildTermCmdArgs 安全展开终端命令模板为直接可传入 exec.Command(bin, args...) 的参数数组（绝不经 sh -c / cmd /c）。
func BuildTermCmdArgs(tmpl, dir string, argv []string) (bin string, args []string, err error) {
	if err := ValidateTermCmdTemplate(tmpl); err != nil {
		return "", nil, err
	}
	tokens, err := SplitTemplateTokens(strings.TrimSpace(tmpl))
	if err != nil {
		return "", nil, err
	}
	if len(tokens) == 0 {
		return "", nil, errors.New("终端命令模板为空")
	}
	bin = tokens[0]
	for _, tok := range tokens[1:] {
		if tok == "{cmd}" {
			args = append(args, argv...)
			continue
		}
		if strings.Contains(tok, "{dir}") {
			tok = strings.ReplaceAll(tok, "{dir}", dir)
		}
		args = append(args, tok)
	}
	return bin, args, nil
}

// ValidateExternalURL 校验外部浏览器打开的链接仅允许干净的 http:// 或 https:// URL。
func ValidateExternalURL(rawURL string) (string, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return "", errors.New("URL 不能为空")
	}
	if HasControlChars(s) {
		return "", errors.New("URL 不能包含控制字符")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("URL 无效: %w", err)
	}
	sc := strings.ToLower(u.Scheme)
	if sc != "http" && sc != "https" {
		return "", fmt.Errorf("禁止打开非 HTTP(S) 协议链接: %s", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("URL 缺少主机名")
	}
	return u.String(), nil
}

// ValidateLocalDirPath 校验用于资源管理器打开或根目录注册的本地目录路径（禁 UNC / 控制字符 / 参数注入）。
func ValidateLocalDirPath(rawPath string) (string, error) {
	s := strings.TrimSpace(rawPath)
	if s == "" {
		return "", errors.New("目录路径不能为空")
	}
	if HasControlChars(s) {
		return "", errors.New("目录路径不能包含控制字符")
	}
	if IsUNCPath(s) {
		return "", errors.New("禁止访问 UNC 网络共享路径")
	}
	if strings.HasPrefix(s, "-") {
		return "", errors.New("目录路径不能以 - 开头")
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return "", err
	}
	clean := filepath.Clean(abs)
	if IsUNCPath(clean) {
		return "", errors.New("禁止访问 UNC 网络共享路径")
	}
	fi, err := os.Stat(LongPath(clean))
	if err != nil {
		return "", fmt.Errorf("目录不存在: %s", clean)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("路径不是目录: %s", clean)
	}
	return clean, nil
}
