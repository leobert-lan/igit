package gitinfo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leobert-lan/igit/internal/util"
)

const (
	maxPreviewBytes = 256 * 1024 // 256 KB 单文件预览/Diff 上限
	maxDiffBytes    = 512 * 1024 // 512 KB Diff 上限
)

// ChangeItem 表示工作区中的一个改动条目。
type ChangeItem struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Code    string `json:"code"` // M, A, D, R, C, U, ??
	IsDir   bool   `json:"is_dir,omitempty"`
}

// WorkingChanges 按冲突/暂存/未暂存/未跟踪分组的工作区改动明细。
type WorkingChanges struct {
	Conflicts []ChangeItem `json:"conflicts"`
	Staged    []ChangeItem `json:"staged"`
	Unstaged  []ChangeItem `json:"unstaged"`
	Untracked []ChangeItem `json:"untracked"`
}

// CommitItem 表示最近提交历史中的单条记录。
type CommitItem struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	Age     string `json:"age"`
	Subject string `json:"subject"`
	Refs    string `json:"refs,omitempty"`
}

// CommitFileChange 表示某次提交中单个文件的变更类型。
type CommitFileChange struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// CommitDetail 表示单次提交的完整摘要与 Diff。
type CommitDetail struct {
	SHA       string             `json:"sha"`
	Short     string             `json:"short"`
	Author    string             `json:"author"`
	Date      string             `json:"date"`
	Subject   string             `json:"subject"`
	Body      string             `json:"body,omitempty"`
	Files     []CommitFileChange `json:"files"`
	Diff      string             `json:"diff"`
	Truncated bool               `json:"truncated,omitempty"`
}

// FileNode 表示仓库只读文件树中的一个节点。
type FileNode struct {
	Path  string `json:"path"` // 使用正斜杠的仓库内相对路径
	Name  string `json:"name"`
	IsDir bool   `json:"is_dir"`
	Depth int    `json:"depth"`
	Size  int64  `json:"size,omitempty"`
}

// FilePreview 表示仓库内单个文件的只读预览结果。
type FilePreview struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	IsMarkdown bool   `json:"is_markdown"`
	IsBinary   bool   `json:"is_binary"`
	Truncated  bool   `json:"truncated"`
	Size       int64  `json:"size"`
}

// GetWorkingChanges 获取仓库当前 staged / unstaged / untracked 明细。
func GetWorkingChanges(dir, gitExe string) (*WorkingChanges, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// -z 使用 NUL 分隔路径，避免中文路径被八进制转义；-uall 展开未跟踪文件
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "status", "--porcelain=v1", "-z", "-uall")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("读取工作区改动失败: %v", err)
	}

	res := &WorkingChanges{
		Conflicts: []ChangeItem{},
		Staged:    []ChangeItem{},
		Unstaged:  []ChangeItem{},
		Untracked: []ChangeItem{},
	}

	records := bytes.Split(out, []byte{0})
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if len(rec) < 4 {
			continue
		}
		x := rec[0]
		y := rec[1]
		p := string(rec[3:])
		oldPath := ""
		// 重命名/复制在 -z 模式下紧跟原路径记录
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			if i+1 < len(records) {
				i++
				oldPath = string(records[i])
			}
		}
		if isUnmergedXY(x, y) {
			res.Conflicts = append(res.Conflicts, ChangeItem{
				Path:    p,
				OldPath: oldPath,
				Code:    string([]byte{x, y}),
			})
			continue
		}
		if x == '?' && y == '?' {
			isDir := strings.HasSuffix(p, "/")
			res.Untracked = append(res.Untracked, ChangeItem{
				Path:  p,
				Code:  "??",
				IsDir: isDir,
			})
			continue
		}
		if x != ' ' && x != '?' && x != '!' {
			res.Staged = append(res.Staged, ChangeItem{
				Path:    p,
				OldPath: oldPath,
				Code:    string(x),
			})
		}
		if y != ' ' && y != '?' && y != '!' {
			res.Unstaged = append(res.Unstaged, ChangeItem{
				Path:    p,
				OldPath: oldPath,
				Code:    string(y),
			})
		}
	}
	return res, nil
}

func isUnmergedXY(x, y byte) bool {
	if x == 'U' || y == 'U' {
		return true
	}
	return (x == 'D' && y == 'D') || (x == 'A' && y == 'A')
}

// GetFileDiff 返回指定改动文件的 Unified Diff（staged / unstaged / untracked）。
func GetFileDiff(dir, gitExe, relPath, section string) (string, bool, error) {
	full, err := safeJoinUnder(dir, relPath)
	if err != nil {
		return "", false, err
	}
	section = strings.ToLower(strings.TrimSpace(section))

	if section == "untracked" {
		fi, err := os.Stat(util.LongPath(full))
		if err != nil {
			return "", false, err
		}
		if fi.IsDir() {
			return "(未跟踪目录)", false, nil
		}
		prev, err := readLimitedText(full, maxPreviewBytes)
		if err != nil {
			return "", false, err
		}
		if prev.IsBinary {
			return "(二进制文件，不展示 Diff)", false, nil
		}
		var sb strings.Builder
		sb.WriteString("@@ -0,0 +1 @@\n")
		sc := bufio.NewScanner(strings.NewReader(prev.Content))
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			sb.WriteString("+" + sc.Text() + "\n")
		}
		return sb.String(), prev.Truncated, nil
	}

	if section == "conflict" {
		// 冲突文件优先展示工作区原文（带 <<<<<<< / ======= / >>>>>>> 标记）便于审阅
		fi, serr := os.Stat(util.LongPath(full))
		if serr == nil && !fi.IsDir() {
			prev, rerr := readLimitedText(full, maxPreviewBytes)
			if rerr == nil {
				if prev.IsBinary {
					return "(二进制冲突文件，不展示文本差异)", false, nil
				}
				return prev.Content, prev.Truncated, nil
			}
		}
	}

	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", false, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmdArgs := []string{"--no-optional-locks", "-C", dir, "diff", "--no-color"}
	if section == "staged" {
		cmdArgs = append(cmdArgs, "--cached")
	}
	cmdArgs = append(cmdArgs, "--", filepath.ToSlash(relPath))

	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	out, err := cmd.Output()
	if err != nil {
		return "", false, fmt.Errorf("读取 diff 失败: %v", err)
	}
	truncated := false
	if len(out) > maxDiffBytes {
		out = out[:maxDiffBytes]
		truncated = true
	}
	return string(out), truncated, nil
}

// GetRecentCommits 获取仓库最近的 N 条提交记录。
func GetRecentCommits(dir, gitExe string, limit int) ([]CommitItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	const fmtStr = "%H\x1f%h\x1f%an\x1f%aI\x1f%ar\x1f%s\x1f%D"
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"log", fmt.Sprintf("-n%d", limit), "--format="+fmtStr)
	out, err := cmd.Output()
	if err != nil {
		// 空仓库（尚未有 commit）不报错，返回空切片
		return []CommitItem{}, nil
	}

	items := []CommitItem{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 2<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 7)
		for len(parts) < 7 {
			parts = append(parts, "")
		}
		items = append(items, CommitItem{
			SHA:     strings.TrimSpace(parts[0]),
			Short:   strings.TrimSpace(parts[1]),
			Author:  strings.TrimSpace(parts[2]),
			Date:    strings.TrimSpace(parts[3]),
			Age:     strings.TrimSpace(parts[4]),
			Subject: strings.TrimSpace(parts[5]),
			Refs:    strings.TrimSpace(parts[6]),
		})
	}
	return items, nil
}

// GetCommitDetail 读取指定提交的改动文件清单与 Diff。
func GetCommitDetail(dir, gitExe, sha string) (*CommitDetail, error) {
	sha = strings.TrimSpace(sha)
	if !isSafeHexRef(sha) {
		return nil, fmt.Errorf("无效提交哈希: %s", sha)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	metaCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"show", "-s", "--format=%H\x1f%h\x1f%an\x1f%aI\x1f%s\x1f%b", sha)
	metaOut, err := metaCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("读取提交信息失败: %v", err)
	}
	parts := strings.SplitN(string(metaOut), "\x1f", 6)
	for len(parts) < 6 {
		parts = append(parts, "")
	}
	detail := &CommitDetail{
		SHA:     strings.TrimSpace(parts[0]),
		Short:   strings.TrimSpace(parts[1]),
		Author:  strings.TrimSpace(parts[2]),
		Date:    strings.TrimSpace(parts[3]),
		Subject: strings.TrimSpace(parts[4]),
		Body:    strings.TrimSpace(parts[5]),
		Files:   []CommitFileChange{},
	}

	filesCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"show", "--name-status", "--format=", sha)
	if fOut, ferr := filesCmd.Output(); ferr == nil {
		sc := bufio.NewScanner(bytes.NewReader(fOut))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			cols := strings.Split(line, "\t")
			if len(cols) >= 2 {
				detail.Files = append(detail.Files, CommitFileChange{
					Status: cols[0],
					Path:   cols[len(cols)-1],
				})
			}
		}
	}

	diffCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"show", "--no-color", "--format=", sha)
	if dOut, derr := diffCmd.Output(); derr == nil {
		if len(dOut) > maxDiffBytes {
			dOut = dOut[:maxDiffBytes]
			detail.Truncated = true
		}
		detail.Diff = string(dOut)
	}
	return detail, nil
}

func isSafeHexRef(s string) bool {
	if len(s) < 4 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

var treeSkipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	".gradle":      true,
	".idea":        true,
	".vscode":      true,
	"__pycache__":  true,
	"target":       true,
	"dist":         true,
	"build":        true,
	".next":        true,
	".cache":       true,
}

// ReadRepoTree 返回仓库内有界只读文件树（用于快速识别仓库用途，不替代 IDE）。
func ReadRepoTree(dir string, maxDepth, maxEntries int) ([]FileNode, string, bool, error) {
	if maxDepth <= 0 {
		maxDepth = 3
	}
	if maxEntries <= 0 {
		maxEntries = 300
	}
	nodes := make([]FileNode, 0, 64)
	truncated := false
	readmePath := ""

	var walk func(curDir, relPrefix string, depth int)
	walk = func(curDir, relPrefix string, depth int) {
		if len(nodes) >= maxEntries {
			truncated = true
			return
		}
		entries, err := os.ReadDir(util.LongPath(curDir))
		if err != nil {
			return
		}
		// 目录优先，同级按名称排序（README 优先于其他普通文件便于第一眼看到）
		sort.Slice(entries, func(i, j int) bool {
			di, dj := entries[i].IsDir(), entries[j].IsDir()
			if di != dj {
				return di
			}
			ni, nj := strings.ToLower(entries[i].Name()), strings.ToLower(entries[j].Name())
			ri, rj := strings.HasPrefix(ni, "readme"), strings.HasPrefix(nj, "readme")
			if ri != rj {
				return ri
			}
			return ni < nj
		})

		for _, e := range entries {
			if len(nodes) >= maxEntries {
				truncated = true
				return
			}
			name := e.Name()
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			if e.IsDir() && treeSkipDirs[strings.ToLower(name)] {
				continue
			}
			rel := name
			if relPrefix != "" {
				rel = relPrefix + "/" + name
			}
			node := FileNode{
				Path:  rel,
				Name:  name,
				IsDir: e.IsDir(),
				Depth: depth,
			}
			if !e.IsDir() {
				if fi, err := e.Info(); err == nil {
					node.Size = fi.Size()
				}
				if depth == 0 && readmePath == "" && strings.HasPrefix(strings.ToLower(name), "readme") {
					readmePath = rel
				}
			}
			nodes = append(nodes, node)
			if e.IsDir() && depth+1 < maxDepth {
				walk(filepath.Join(curDir, name), rel, depth+1)
			}
		}
	}

	walk(dir, "", 0)
	return nodes, readmePath, truncated, nil
}

// ReadFilePreview 安全读取仓库内单个文件的只读文本预览，防止路径穿越和超大文件。
func ReadFilePreview(dir, relPath string) (*FilePreview, error) {
	full, err := safeJoinUnder(dir, relPath)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(util.LongPath(full))
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, errors.New("目标是目录而非文件")
	}
	prev, err := readLimitedText(full, maxPreviewBytes)
	if err != nil {
		return nil, err
	}
	prev.Path = filepath.ToSlash(relPath)
	prev.Size = fi.Size()
	low := strings.ToLower(prev.Path)
	prev.IsMarkdown = strings.HasSuffix(low, ".md") || strings.HasSuffix(low, ".markdown")
	return prev, nil
}

func readLimitedText(fullPath string, limit int64) (*FilePreview, error) {
	f, err := os.Open(util.LongPath(fullPath))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	buf, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	truncated := int64(len(buf)) > limit
	if truncated {
		buf = buf[:limit]
	}
	if bytes.IndexByte(buf, 0) >= 0 || !utf8.Valid(buf) {
		return &FilePreview{IsBinary: true, Truncated: truncated}, nil
	}
	return &FilePreview{
		Content:   string(buf),
		Truncated: truncated,
	}, nil
}

// safeJoinUnder 严格限制 relPath 必须落在 baseDir 子树内，阻止 .. 穿越与符号链接越界。
func safeJoinUnder(baseDir, relPath string) (string, error) {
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

	// 即使目标尚未存在（如已删除文件的 diff），先校验词法路径不越界
	relCheck, err := filepath.Rel(baseReal, clean)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", errors.New("非法路径越界")
	}
	// 若文件已存在，进一步解析符号链接确保未指向仓库外部
	if realTarget, err := filepath.EvalSymlinks(clean); err == nil {
		relReal, rerr := filepath.Rel(baseReal, realTarget)
		if rerr != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
			return "", errors.New("禁止访问符号链接越界目标")
		}
		return realTarget, nil
	}
	return clean, nil
}
