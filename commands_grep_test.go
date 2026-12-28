package main

import (
	"bufio"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/scope"
	"github.com/leobert-lan/igit/internal/state"
)

func TestParseGrepArgsPreservesNegationAndFlags(t *testing.T) {
	opt := parseGrepArgs([]string{"-a", "-E", "-group:归档", "--field=remote,note", "pay|order"})
	if !opt.all || !opt.regex {
		t.Fatalf("expected all=true regex=true, got %+v", opt)
	}
	if len(opt.fields) != 1 || opt.fields[0] != "remote,note" {
		t.Fatalf("unexpected fields: %+v", opt.fields)
	}
	if opt.query != "-group:归档 pay|order" {
		t.Fatalf("unexpected query: %q", opt.query)
	}
}

func TestCmdGrepPlainAndInteractiveJump(t *testing.T) {
	home := t.TempDir()
	cfgPath, stPath := config.Paths(home)
	st, _ := state.Load(stPath)
	st.Repos = []*state.Repo{
		{ID: "/work/pay", Path: "/work/pay", Name: "payment-gateway", Branch: "main", PrimaryURL: "https://gitlab.corp/pay.git", Group: "核心", Note: "回调幂等"},
		{ID: "/work/doc", Path: "/work/doc", Name: "docs", Branch: "main", PrimaryURL: "https://github.com/org/docs.git", Group: "文档"},
	}
	res, err := scope.Resolve(scope.Scope{Source: scope.SourceRoot}, st)
	if err != nil {
		t.Fatalf("resolve root: %v", err)
	}

	// Non-interactive --plain
	ctx := &appCtx{home: home, cfg: config.Default(), cfgPath: cfgPath, stPath: stPath, state: st, res: res}
	code := cmdGrep(ctx, parseArgs([]string{"--plain", "gitlab", "回调"}))
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}

	// Interactive REPL jump by index "1"
	ctxRepl := &appCtx{
		home:        home,
		cfg:         config.Default(),
		cfgPath:     cfgPath,
		stPath:      stPath,
		state:       st,
		res:         res,
		repl:        true,
		pipeScanner: bufio.NewScanner(strings.NewReader("1\n")),
	}
	code = cmdGrep(ctxRepl, parseArgs([]string{"gitlab"}))
	if code != 0 {
		t.Fatalf("expected exit 0, got %d", code)
	}
	if ctxRepl.res.TargetRepo() == nil || ctxRepl.res.TargetRepo().Name != "payment-gateway" {
		t.Fatalf("expected REPL scope moved to payment-gateway, got %+v", ctxRepl.res)
	}
}
