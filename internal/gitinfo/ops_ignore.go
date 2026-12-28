package gitinfo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leobert-lan/igit/internal/util"
)

// IgnoreFileContent 表示忽略规则文件的读取结果。
type IgnoreFileContent struct {
	Target  string `json:"target"` // "gitignore" | "exclude"
	Label   string `json:"label"`  // ".gitignore" | ".git/info/exclude"
	Exists  bool   `json:"exists"`
	Content string `json:"content"`
}

// IgnoreCheckResult 表示 git check-ignore -v 的规则命中诊断结果。
type IgnoreCheckResult struct {
	Path    string `json:"path"`
	Ignored bool   `json:"ignored"`
	Source  string `json:"source,omitempty"`
	Line    int    `json:"line,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

// ResolveIgnoreTargetPath 将 "gitignore" 或 "exclude" 解析为磁盘绝对路径（兼容 linked worktree）。
func ResolveIgnoreTargetPath(dir, gitExe, target string) (absPath string, normTarget string, label string, err error) {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" || t == "gitignore" || t == ".gitignore" {
		return filepath.Join(dir, ".gitignore"), "gitignore", ".gitignore", nil
	}
	if t == "exclude" || t == ".git/info/exclude" {
		exe := ResolveGit(gitExe)
		if exe == "" {
			return "", "", "", errors.New("未找到 git 可执行文件")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "rev-parse", "--git-path", "info/exclude")
		out, gerr := cmd.Output()
		if gerr != nil {
			return "", "", "", fmt.Errorf("定位 info/exclude 失败: %v", gerr)
		}
		p := strings.TrimSpace(string(out))
		if p == "" {
			return "", "", "", errors.New("无法定位 .git/info/exclude")
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, filepath.FromSlash(p))
		}
		return filepath.Clean(p), "exclude", ".git/info/exclude", nil
	}
	return "", "", "", fmt.Errorf("不支持的忽略目标: %s", target)
}

// ReadIgnoreFile 读取 .gitignore 或 .git/info/exclude 原文。
func ReadIgnoreFile(dir, gitExe, target string) (*IgnoreFileContent, error) {
	full, normTarget, label, err := ResolveIgnoreTargetPath(dir, gitExe, target)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(util.LongPath(full))
	if err != nil {
		if os.IsNotExist(err) {
			return &IgnoreFileContent{
				Target:  normTarget,
				Label:   label,
				Exists:  false,
				Content: "",
			}, nil
		}
		return nil, err
	}
	return &IgnoreFileContent{
		Target:  normTarget,
		Label:   label,
		Exists:  true,
		Content: string(b),
	}, nil
}

// WriteIgnoreFile 写入保存 .gitignore 或 .git/info/exclude 原文。
func WriteIgnoreFile(dir, gitExe, target, content string) error {
	full, _, _, err := ResolveIgnoreTargetPath(dir, gitExe, target)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(util.LongPath(filepath.Dir(full)), 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %v", err)
	}
	// 统一为 \n 并在非空内容末尾补换行，保持规范 diff
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	if norm != "" && !strings.HasSuffix(norm, "\n") {
		norm += "\n"
	}
	if err := os.WriteFile(util.LongPath(full), []byte(norm), 0o644); err != nil {
		return fmt.Errorf("保存忽略文件失败: %v", err)
	}
	return nil
}

// AppendIgnoreToTarget 向 .gitignore 或 .git/info/exclude 去重追加规则。
func AppendIgnoreToTarget(dir, gitExe, target string, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	full, normTarget, _, err := ResolveIgnoreTargetPath(dir, gitExe, target)
	if err != nil {
		return nil, err
	}
	if normTarget == "gitignore" {
		return AppendIgnore(dir, patterns)
	}

	if err := os.MkdirAll(util.LongPath(filepath.Dir(full)), 0o755); err != nil {
		return nil, fmt.Errorf("创建 info 目录失败: %v", err)
	}

	existingRaw, rerr := os.ReadFile(util.LongPath(full))
	seen := map[string]bool{}
	if rerr == nil {
		sc := bufio.NewScanner(bytes.NewReader(existingRaw))
		for sc.Scan() {
			t := strings.TrimSpace(sc.Text())
			if t != "" && !strings.HasPrefix(t, "#") {
				seen[t] = true
				seen[filepath.ToSlash(t)] = true
			}
		}
	}

	toAdd := []string{}
	for _, p := range patterns {
		p = filepath.ToSlash(strings.TrimSpace(p))
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		toAdd = append(toAdd, p)
	}
	if len(toAdd) == 0 {
		return nil, nil
	}

	var buf bytes.Buffer
	if rerr == nil && len(existingRaw) > 0 && !bytes.HasSuffix(existingRaw, []byte("\n")) {
		buf.WriteString("\n")
	}
	for _, p := range toAdd {
		buf.WriteString(p + "\n")
	}
	f, err := os.OpenFile(util.LongPath(full), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("写入 info/exclude 失败: %v", err)
	}
	defer f.Close()
	if _, err := f.Write(buf.Bytes()); err != nil {
		return nil, fmt.Errorf("写入 info/exclude 失败: %v", err)
	}
	return toAdd, nil
}

// GitUntrackPaths 停止 Git 跟踪指定路径但保留本地磁盘文件（git rm --cached）。
func GitUntrackPaths(dir, gitExe string, paths []string) error {
	clean, err := normalizeSafePaths(dir, paths)
	if err != nil {
		return err
	}
	if len(clean) == 0 {
		return nil
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmdArgs := append([]string{"-C", dir, "rm", "--cached", "-r", "--ignore-unmatch", "--"}, clean...)
	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("解除跟踪失败: %s", msg)
		}
		return fmt.Errorf("解除跟踪失败: %v", err)
	}
	return nil
}

// CheckIgnore 诊断指定相对路径是否被忽略及命中的具体规则（git check-ignore -v）。
func CheckIgnore(dir, gitExe, relPath string) (*IgnoreCheckResult, error) {
	if _, err := safeJoinUnder(dir, relPath); err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(strings.TrimSpace(relPath))
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "check-ignore", "-v", "--", slash)
	out, err := cmd.Output()
	if err != nil {
		// exit code 1 表示未被任何规则忽略
		return &IgnoreCheckResult{Path: slash, Ignored: false}, nil
	}
	line := strings.TrimSpace(string(out))
	if line == "" {
		return &IgnoreCheckResult{Path: slash, Ignored: false}, nil
	}
	// 输出格式：<source>:<linenum>:<pattern>\t<pathname>
	res := &IgnoreCheckResult{Path: slash, Ignored: true}
	tabIdx := strings.IndexByte(line, '\t')
	meta := line
	if tabIdx >= 0 {
		meta = line[:tabIdx]
	}
	// 注意 Windows 路径可能含盘符冒号，从右往左或按 2 个冒号稳妥解析
	parts := strings.Split(meta, ":")
	if len(parts) >= 3 {
		res.Pattern = parts[len(parts)-1]
		if ln, perr := strconv.Atoi(parts[len(parts)-2]); perr == nil {
			res.Line = ln
			res.Source = strings.Join(parts[:len(parts)-2], ":")
		} else {
			res.Source = parts[0]
		}
	} else {
		res.Pattern = meta
	}
	return res, nil
}
