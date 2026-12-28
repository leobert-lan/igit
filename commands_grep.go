package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/leobert-lan/igit/internal/scope"
	"github.com/leobert-lan/igit/internal/search"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/util"
)

type grepCLIOptions struct {
	query      string
	all        bool
	regex      bool
	invert     bool
	plain      bool
	jsonOut    bool
	fields     []string
	help       bool
}

func parseGrepArgs(raw []string) grepCLIOptions {
	var opt grepCLIOptions
	var terms []string

	for i := 0; i < len(raw); i++ {
		tok := raw[i]
		switch {
		case tok == "--":
			terms = append(terms, raw[i+1:]...)
			i = len(raw)
		case tok == "-h" || tok == "--help":
			opt.help = true
		case tok == "-a" || tok == "--all":
			opt.all = true
		case tok == "-E" || tok == "--regex":
			opt.regex = true
		case tok == "-v" || tok == "--invert":
			opt.invert = true
		case tok == "--plain":
			opt.plain = true
		case tok == "--json":
			opt.jsonOut = true
		case strings.HasPrefix(tok, "--field="):
			opt.fields = append(opt.fields, strings.TrimPrefix(tok, "--field="))
		case strings.HasPrefix(tok, "--fields="):
			opt.fields = append(opt.fields, strings.TrimPrefix(tok, "--fields="))
		case (tok == "--field" || tok == "--fields" || tok == "-f") && i+1 < len(raw):
			i++
			opt.fields = append(opt.fields, raw[i])
		default:
			// 保留诸如 -group:归档、-is:dirty 或引号短语作为 grep 查询表达式
			if strings.ContainsAny(tok, " \t") {
				terms = append(terms, `"`+tok+`"`)
			} else {
				terms = append(terms, tok)
			}
		}
	}
	opt.query = strings.TrimSpace(strings.Join(terms, " "))
	return opt
}

func cmdGrep(ctx *appCtx, a args) int {
	opt := parseGrepArgs(a.raw)
	if opt.help {
		return printCommandHelp("grep")
	}

	interactive := !opt.plain && !opt.jsonOut && (ctx.repl || isTerminal(os.Stdin))
	if opt.query == "" {
		if !interactive {
			fmt.Println("用法: igit grep <表达式> [--all] [-E] [-v] [--field=字段]")
			return 2
		}
		fmt.Println("元数据检索示例: gitlab 支付 | remote:corp -group:归档 | is:dirty | /pay|auth/")
		line, ok := readPromptLine(ctx, "grep> ")
		if !ok || strings.TrimSpace(line) == "" {
			return 0
		}
		opt.query = strings.TrimSpace(line)
	}

	var pool []*state.Repo
	scopeName := "/"
	if opt.all || ctx.res == nil || ctx.res.Scope.IsRoot() {
		pool = scope.Visible(ctx.state)
		scopeName = "/"
	} else {
		pool = ctx.res.Repos
		scopeName = ctx.res.Scope.TrailString()
	}

	dupes := search.ComputeDupeIDSet(scope.Visible(ctx.state))
	hits, err := search.Execute(pool, opt.query, search.Options{
		Regex:   opt.regex,
		Invert:  opt.invert,
		Fields:  opt.fields,
		DupeIDs: dupes,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "检索失败: %v\n", err)
		return 2
	}

	if opt.jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(hits)
		return 0
	}

	if len(hits) == 0 {
		fmt.Printf("作用域 %s 内未命中: %s\n", scopeName, opt.query)
		if !opt.all && ctx.res != nil && !ctx.res.Scope.IsRoot() {
			fmt.Println("  可加 --all 检索全盘可见仓库。")
		}
		return 0
	}

	useColor := isTerminal(os.Stdout)
	fmt.Printf("命中 %d 个仓库 · 作用域 %s\n\n", len(hits), scopeName)
	for i, h := range hits {
		r := h.Repo
		grp := r.Group
		if grp == "" {
			grp = "未分组"
		}
		statusBits := []string{}
		if r.Branch != "" {
			statusBits = append(statusBits, r.Branch)
		} else if r.Detached {
			statusBits = append(statusBits, "detached")
		}
		if r.Dirty {
			statusBits = append(statusBits, fmt.Sprintf("脏(%d)", r.Staged+r.Unstaged+r.Untracked))
		}
		if r.Ahead > 0 {
			statusBits = append(statusBits, fmt.Sprintf("↑%d", r.Ahead))
		}
		if r.Behind > 0 {
			statusBits = append(statusBits, fmt.Sprintf("↓%d", r.Behind))
		}
		fmt.Printf("  %2d) %s  [%s]  %s\n",
			i+1,
			util.PadRightDisplay(r.Name, 24),
			grp,
			strings.Join(statusBits, " "),
		)
		if len(h.Matches) > 0 {
			for _, fm := range h.Matches {
				fmt.Printf("      [%s] %s\n", fm.Field, formatGrepHighlight(fm, useColor))
			}
		} else {
			fmt.Printf("      [path] %s\n", r.Path)
		}
	}

	if !interactive {
		return 0
	}

	fmt.Println()
	promptText := "编号进入 | g 打开GUI | Enter 退出: "
	for {
		in, ok := readPromptLine(ctx, promptText)
		if !ok {
			return 0
		}
		in = strings.TrimSpace(in)
		if in == "" || strings.EqualFold(in, "q") || strings.EqualFold(in, "quit") {
			return 0
		}
		if strings.EqualFold(in, "g") || strings.EqualFold(in, "gui") {
			scopeExpr := ""
			if !opt.all && ctx.res != nil && !ctx.res.Scope.IsRoot() {
				scopeExpr = ctx.res.Scope.String()
			}
			return launchOrOpenGUI(ctx, scopeExpr, opt.query, opt.regex)
		}
		numStr := strings.TrimPrefix(in, "#")
		if idx, err := strconv.Atoi(numStr); err == nil && idx >= 1 && idx <= len(hits) {
			return enterRepo(ctx, hits[idx-1].Repo)
		}
		// 也支持直接输命中仓库名
		for _, h := range hits {
			if strings.EqualFold(h.Repo.Name, in) {
				return enterRepo(ctx, h.Repo)
			}
		}
		fmt.Printf("无效选择: %s\n", in)
	}
}

func formatGrepHighlight(fm search.FieldMatch, color bool) string {
	if !color || fm.Matched == "" {
		return fm.Before + "«" + fm.Matched + "»" + fm.After
	}
	return fm.Before + "\x1b[1;33m" + fm.Matched + "\x1b[0m" + fm.After
}

func grepCompletions() []string {
	return []string{
		"--all", "-E", "-v", "--plain", "--json", "--field=",
		"name:", "path:", "remote:", "branch:", "commit:", "author:", "note:", "group:", "tag:",
		"is:dirty", "is:clean", "is:unpushed", "is:ungrouped", "is:no-remote", "is:dupe", "is:missing",
	}
}

// launchOrOpenGUI 在 Phase 2 中由内嵌 Web GUI 接管实现。
var guiOpener func(ctx *appCtx, scopeExpr, grepQuery string, regex bool) int

func launchOrOpenGUI(ctx *appCtx, scopeExpr, grepQuery string, regex bool) int {
	if guiOpener != nil {
		return guiOpener(ctx, scopeExpr, grepQuery, regex)
	}
	fmt.Println("GUI 模块尚未初始化。")
	return 1
}
