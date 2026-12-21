package gitinfo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// RefBadge 表示挂在某次提交上的结构化引用标签。
type RefBadge struct {
	Kind      string `json:"kind"` // "head" | "local" | "remote" | "tag"
	Name      string `json:"name"`
	IsCurrent bool   `json:"is_current,omitempty"`
}

// GraphCommit 表示提交树 DAG 中的单条提交节点。
type GraphCommit struct {
	SHA     string     `json:"sha"`
	Short   string     `json:"short"`
	Parents []string   `json:"parents"`
	Author  string     `json:"author"`
	Email   string     `json:"email,omitempty"`
	Date    string     `json:"date"`
	Age     string     `json:"age"`
	Subject string     `json:"subject"`
	Refs    []RefBadge `json:"refs,omitempty"`
}

// CommitLogOptions 控制提交树查询范围、过滤与分页。
type CommitLogOptions struct {
	Scope  string // "all" (默认) | "head" | "branch:<name>"
	Query  string // 按提交说明或 SHA 前缀检索
	Author string // 按作者过滤
	Path   string // 仓库内相对路径过滤
	Skip   int
	Limit  int // 默认 100，最大 300
}

// CommitLogResult 返回分页后的提交树节点。
type CommitLogResult struct {
	Commits []GraphCommit `json:"commits"`
	HasMore bool          `json:"has_more"`
	Skip    int           `json:"skip"`
	Limit   int           `json:"limit"`
}

// CommitFileStat 表示某次提交中单个文件的变更状态与行统计。
type CommitFileStat struct {
	Status    string `json:"status"` // A, M, D, R, C, T, U
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	IsBinary  bool   `json:"is_binary,omitempty"`
}

// CommitInfo 表示单次提交的完整元信息与变更文件清单（Diff 按单文件按需读取）。
type CommitInfo struct {
	SHA      string           `json:"sha"`
	Short    string           `json:"short"`
	Parents  []string         `json:"parents"`
	Author   string           `json:"author"`
	Email    string           `json:"email,omitempty"`
	Date     string           `json:"date"`
	Age      string           `json:"age"`
	Subject  string           `json:"subject"`
	Body     string           `json:"body,omitempty"`
	Refs     []RefBadge       `json:"refs,omitempty"`
	Files    []CommitFileStat `json:"files"`
	TotalAdd int              `json:"total_add"`
	TotalDel int              `json:"total_del"`
}

// ValidateBranchName 校验分支或标签名称合法性，拒绝选项注入与非法字符。
func ValidateBranchName(dir, gitExe, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("名称不能为空")
	}
	if strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n\x00") {
		return fmt.Errorf("非法的引用名称: %s", name)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "check-ref-format", "--branch", name)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("无效分支名称: %s", name)
	}
	return nil
}

// ValidateTagName 校验 Git Tag 名称合法性。
func ValidateTagName(dir, gitExe, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("标签名不能为空")
	}
	if strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n\x00") {
		return fmt.Errorf("非法的标签名称: %s", name)
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "check-ref-format", "refs/tags/"+name)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("无效标签名称: %s", name)
	}
	return nil
}

// ValidateRefArg 校验一般只读引用参数（分支/远端分支/Tag/SHA），防止选项注入。
func ValidateRefArg(ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return errors.New("引用不能为空")
	}
	if strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\r\n\x00") {
		return fmt.Errorf("非法的引用参数: %s", ref)
	}
	return nil
}

// ValidateRemoteName 校验远端名称，防止参数注入。
func ValidateRemoteName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("远端名称不能为空")
	}
	if strings.HasPrefix(name, "-") || strings.Contains(name, "..") || strings.ContainsAny(name, " \t\r\n/\\:\x00") {
		return fmt.Errorf("非法的远端名称: %s", name)
	}
	return nil
}

// ParseDecorations 将 git log --decorate=full 的 %D 字段解析为结构化引用标签。
func ParseDecorations(raw string) []RefBadge {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]RefBadge, 0, len(parts))
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		if strings.HasPrefix(item, "HEAD -> ") {
			target := strings.TrimSpace(strings.TrimPrefix(item, "HEAD -> "))
			target = strings.TrimPrefix(target, "refs/heads/")
			out = append(out, RefBadge{Kind: "local", Name: target, IsCurrent: true})
			continue
		}
		if item == "HEAD" {
			out = append(out, RefBadge{Kind: "head", Name: "HEAD", IsCurrent: true})
			continue
		}
		if strings.HasPrefix(item, "tag: ") {
			tag := strings.TrimSpace(strings.TrimPrefix(item, "tag: "))
			tag = strings.TrimPrefix(tag, "refs/tags/")
			if tag != "" {
				out = append(out, RefBadge{Kind: "tag", Name: tag})
			}
			continue
		}
		if strings.HasPrefix(item, "refs/heads/") {
			name := strings.TrimPrefix(item, "refs/heads/")
			if name != "" {
				out = append(out, RefBadge{Kind: "local", Name: name})
			}
			continue
		}
		if strings.HasPrefix(item, "refs/remotes/") {
			name := strings.TrimPrefix(item, "refs/remotes/")
			if name == "" || strings.HasSuffix(name, "/HEAD") {
				continue
			}
			out = append(out, RefBadge{Kind: "remote", Name: name})
			continue
		}
		if strings.HasPrefix(item, "refs/stash") {
			continue
		}
		// 兼容短格式或未知引用
		if strings.HasSuffix(item, "/HEAD") {
			continue
		}
		out = append(out, RefBadge{Kind: "local", Name: item})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// GetCommitGraph 读取带父子拓扑、引用标签、多条件过滤与分页的提交树。
func GetCommitGraph(dir, gitExe string, opts CommitLogOptions) (*CommitLogResult, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 300 {
		limit = 300
	}
	skip := opts.Skip
	if skip < 0 {
		skip = 0
	}

	var safePath string
	if p := strings.TrimSpace(opts.Path); p != "" {
		if _, err := safeJoinUnder(dir, p); err != nil {
			return nil, err
		}
		safePath = filepath.ToSlash(p)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 若用户按完整/较长十六进制哈希搜索，优先尝试精确解析该提交
	q := strings.TrimSpace(opts.Query)
	if q != "" && len(q) >= 6 && isSafeHexRef(q) && skip == 0 && strings.TrimSpace(opts.Author) == "" && safePath == "" {
		revCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "rev-parse", "--verify", q+"^{commit}")
		if revOut, rerr := revCmd.Output(); rerr == nil {
			fullSHA := strings.TrimSpace(string(revOut))
			if fullSHA != "" {
				const fmtStr = "%H\x1f%h\x1f%P\x1f%an\x1f%ae\x1f%aI\x1f%ar\x1f%s\x1f%D"
				singleCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
					"log", "-n1", "--decorate=full", "--format="+fmtStr, fullSHA)
				if sOut, serr := singleCmd.Output(); serr == nil {
					items := parseGraphCommits(sOut)
					if len(items) > 0 {
						return &CommitLogResult{
							Commits: items,
							HasMore: false,
							Skip:    skip,
							Limit:   limit,
						}, nil
					}
				}
			}
		}
	}

	const fmtStr = "%H\x1f%h\x1f%P\x1f%an\x1f%ae\x1f%aI\x1f%ar\x1f%s\x1f%D"
	cmdArgs := []string{
		"--no-optional-locks", "-C", dir,
		"log",
		"--topo-order",
		"--parents",
		"--decorate=full",
		fmt.Sprintf("-n%d", limit+1),
	}
	if skip > 0 {
		cmdArgs = append(cmdArgs, fmt.Sprintf("--skip=%d", skip))
	}
	cmdArgs = append(cmdArgs, "--format="+fmtStr)

	if q != "" {
		cmdArgs = append(cmdArgs, "-i", "--fixed-strings", "--grep="+q)
	}
	if author := strings.TrimSpace(opts.Author); author != "" {
		cmdArgs = append(cmdArgs, "-i", "--fixed-strings", "--author="+author)
	}

	scope := strings.TrimSpace(opts.Scope)
	switch {
	case scope == "" || strings.EqualFold(scope, "all"):
		cmdArgs = append(cmdArgs, "--all")
	case strings.EqualFold(scope, "head"):
		cmdArgs = append(cmdArgs, "HEAD")
	case strings.HasPrefix(strings.ToLower(scope), "branch:"):
		ref := strings.TrimSpace(scope[len("branch:"):])
		if err := ValidateRefArg(ref); err != nil {
			return nil, err
		}
		cmdArgs = append(cmdArgs, ref)
	default:
		if err := ValidateRefArg(scope); err != nil {
			return nil, err
		}
		cmdArgs = append(cmdArgs, scope)
	}

	if safePath != "" {
		cmdArgs = append(cmdArgs, "--", safePath)
	}

	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	out, err := cmd.Output()
	if err != nil {
		// 空仓库（尚未提交）或当前视角无历史，返回空列表
		return &CommitLogResult{
			Commits: []GraphCommit{},
			HasMore: false,
			Skip:    skip,
			Limit:   limit,
		}, nil
	}

	commits := parseGraphCommits(out)
	hasMore := false
	if len(commits) > limit {
		hasMore = true
		commits = commits[:limit]
	}
	return &CommitLogResult{
		Commits: commits,
		HasMore: hasMore,
		Skip:    skip,
		Limit:   limit,
	}, nil
}

func parseGraphCommits(raw []byte) []GraphCommit {
	items := []GraphCommit{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 9)
		for len(parts) < 9 {
			parts = append(parts, "")
		}
		var parents []string
		if pField := strings.TrimSpace(parts[2]); pField != "" {
			parents = strings.Fields(pField)
		} else {
			parents = []string{}
		}
		items = append(items, GraphCommit{
			SHA:     strings.TrimSpace(parts[0]),
			Short:   strings.TrimSpace(parts[1]),
			Parents: parents,
			Author:  strings.TrimSpace(parts[3]),
			Email:   strings.TrimSpace(parts[4]),
			Date:    strings.TrimSpace(parts[5]),
			Age:     strings.TrimSpace(parts[6]),
			Subject: strings.TrimSpace(parts[7]),
			Refs:    ParseDecorations(parts[8]),
		})
	}
	return items
}

// GetCommitInfo 读取单次提交的完整元信息及带增删行统计的变更文件清单（不含全量 Diff）。
func GetCommitInfo(dir, gitExe, sha string) (*CommitInfo, error) {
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
		"show", "-s", "--decorate=full",
		"--format=%H\x1f%h\x1f%P\x1f%an\x1f%ae\x1f%aI\x1f%ar\x1f%s\x1f%D\x1f%b", sha)
	metaOut, err := metaCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("读取提交信息失败: %v", err)
	}
	parts := strings.SplitN(string(metaOut), "\x1f", 10)
	for len(parts) < 10 {
		parts = append(parts, "")
	}
	parents := []string{}
	if pStr := strings.TrimSpace(parts[2]); pStr != "" {
		parents = strings.Fields(pStr)
	}
	info := &CommitInfo{
		SHA:     strings.TrimSpace(parts[0]),
		Short:   strings.TrimSpace(parts[1]),
		Parents: parents,
		Author:  strings.TrimSpace(parts[3]),
		Email:   strings.TrimSpace(parts[4]),
		Date:    strings.TrimSpace(parts[5]),
		Age:     strings.TrimSpace(parts[6]),
		Subject: strings.TrimSpace(parts[7]),
		Refs:    ParseDecorations(parts[8]),
		Body:    strings.TrimSpace(parts[9]),
		Files:   []CommitFileStat{},
	}

	// 1) --name-status -M -z 获取精准变更状态与重命名路径
	nsCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"show", "--name-status", "-M", "-z", "--root", "-m", "--first-parent", "--format=", sha)
	nsOut, _ := nsCmd.Output()
	files := parseNameStatusZ(nsOut)

	// 2) --numstat -M -z 补充增删行数与二进制标记
	numCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"show", "--numstat", "-M", "-z", "--root", "-m", "--first-parent", "--format=", sha)
	numOut, _ := numCmd.Output()
	statsMap := parseNumStatZ(numOut)

	for i := range files {
		key := files[i].Path
		if st, ok := statsMap[key]; ok {
			files[i].Additions = st.add
			files[i].Deletions = st.del
			files[i].IsBinary = st.binary
			info.TotalAdd += st.add
			info.TotalDel += st.del
		}
	}
	info.Files = files
	return info, nil
}

func parseNameStatusZ(out []byte) []CommitFileStat {
	if len(out) == 0 {
		return []CommitFileStat{}
	}
	// git show --format= 可能在开头带有换行符
	out = bytes.TrimLeft(out, "\r\n")
	tokens := bytes.Split(out, []byte{0})
	res := make([]CommitFileStat, 0, len(tokens)/2)
	for i := 0; i < len(tokens); {
		tok := strings.TrimSpace(string(tokens[i]))
		i++
		if tok == "" {
			continue
		}
		code := tok[:1]
		if (code == "R" || code == "C") && i+1 < len(tokens) {
			oldP := string(tokens[i])
			newP := string(tokens[i+1])
			i += 2
			res = append(res, CommitFileStat{
				Status:  code,
				Path:    newP,
				OldPath: oldP,
			})
		} else if i < len(tokens) {
			p := string(tokens[i])
			i++
			res = append(res, CommitFileStat{
				Status: code,
				Path:   p,
			})
		}
	}
	return res
}

type numStatEntry struct {
	add    int
	del    int
	binary bool
}

func parseNumStatZ(out []byte) map[string]numStatEntry {
	res := map[string]numStatEntry{}
	if len(out) == 0 {
		return res
	}
	out = bytes.TrimLeft(out, "\r\n")
	tokens := bytes.Split(out, []byte{0})
	for i := 0; i < len(tokens); {
		tok := string(tokens[i])
		i++
		if tok == "" {
			continue
		}
		// 格式1（普通）："<add>\t<del>\t<path>"
		// 格式2（重命名）："<add>\t<del>\t" 后接两个 NUL 分隔路径 "<old>\0<new>"
		cols := strings.SplitN(tok, "\t", 3)
		if len(cols) < 3 {
			continue
		}
		addStr := strings.TrimSpace(cols[0])
		delStr := strings.TrimSpace(cols[1])
		entry := numStatEntry{}
		if addStr == "-" || delStr == "-" {
			entry.binary = true
		} else {
			entry.add, _ = strconv.Atoi(addStr)
			entry.del, _ = strconv.Atoi(delStr)
		}
		pathPart := cols[2]
		if pathPart == "" {
			// 重命名条目，后面紧跟 oldPath 与 newPath
			if i+1 < len(tokens) {
				newPath := string(tokens[i+1])
				i += 2
				res[newPath] = entry
			}
		} else {
			res[pathPart] = entry
		}
	}
	return res
}

// GetCommitFileDiff 按需读取某次提交中单个文件的 Unified Diff。
func GetCommitFileDiff(dir, gitExe, sha, relPath, oldPath string) (diff string, truncated bool, isBinary bool, err error) {
	sha = strings.TrimSpace(sha)
	if !isSafeHexRef(sha) {
		return "", false, false, fmt.Errorf("无效提交哈希: %s", sha)
	}
	if _, err := safeJoinUnder(dir, relPath); err != nil {
		return "", false, false, err
	}
	relSlash := filepath.ToSlash(strings.TrimSpace(relPath))
	paths := []string{relSlash}
	if strings.TrimSpace(oldPath) != "" {
		if _, err := safeJoinUnder(dir, oldPath); err != nil {
			return "", false, false, err
		}
		oldSlash := filepath.ToSlash(strings.TrimSpace(oldPath))
		if oldSlash != relSlash {
			paths = []string{oldSlash, relSlash}
		}
	}

	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", false, false, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmdArgs := []string{
		"--no-optional-locks", "-C", dir,
		"show", "--no-color", "-M", "--root", "-m", "--first-parent", "--format=",
		sha, "--",
	}
	cmdArgs = append(cmdArgs, paths...)

	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	out, err := cmd.Output()
	if err != nil {
		return "", false, false, fmt.Errorf("读取提交文件 diff 失败: %v", err)
	}
	if len(out) > maxDiffBytes {
		out = out[:maxDiffBytes]
		truncated = true
	}
	text := string(out)
	if bytes.IndexByte(out, 0) >= 0 || strings.Contains(text, "\nBinary files ") || strings.HasPrefix(text, "Binary files ") {
		isBinary = true
	}
	return text, truncated, isBinary, nil
}
