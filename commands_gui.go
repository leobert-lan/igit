package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/leobert-lan/igit/internal/gui"
)

func init() {
	guiOpener = openGUIFromREPL
}

func (ctx *appCtx) stopGUI() {
	if ctx == nil || ctx.guiSrv == nil {
		return
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = ctx.guiSrv.Shutdown(shutCtx)
	ctx.guiSrv = nil
}

func ensureGUIServer(ctx *appCtx, port int) (*gui.Server, bool, error) {
	if ctx.guiSrv != nil {
		return ctx.guiSrv, false, nil
	}
	srv, err := gui.New(ctx.service())
	if err != nil {
		return nil, false, err
	}
	if _, err := srv.Start(port); err != nil {
		return nil, false, err
	}
	ctx.guiSrv = srv
	return srv, true, nil
}

func openGUIFromREPL(ctx *appCtx, scopeExpr, grepQuery string, regex bool) int {
	srv, started, err := ensureGUIServer(ctx, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动 GUI 失败: %v\n", err)
		return 1
	}
	repoID := ""
	if scopeExpr == "" && grepQuery == "" && ctx.res != nil && ctx.res.TargetRepo() != nil {
		repoID = ctx.res.TargetRepo().ID
	}
	targetURL := srv.URL(scopeExpr, grepQuery, regex, repoID)
	if started {
		fmt.Printf("GUI 已启动: http://%s\n", srv.Addr())
	}
	fmt.Printf("打开链接: %s\n", targetURL)
	if err := gui.OpenBrowser(targetURL); err != nil {
		fmt.Printf("自动打开浏览器失败，请手动访问上述链接 (%v)\n", err)
	}
	return 0
}

func cmdGui(ctx *appCtx, a args) int {
	sub := ""
	if len(a.pos) > 0 {
		sub = strings.ToLower(strings.TrimSpace(a.pos[0]))
	}

	switch sub {
	case "stop", "close":
		if ctx.guiSrv == nil {
			fmt.Println("GUI 未运行。")
			return 0
		}
		ctx.stopGUI()
		fmt.Println("GUI 已关闭。")
		return 0

	case "status":
		if ctx.guiSrv == nil {
			fmt.Println("GUI 未运行。")
			return 0
		}
		fmt.Printf("GUI 运行中: http://%s\n", ctx.guiSrv.Addr())
		fmt.Printf("打开链接: %s\n", ctx.guiSrv.URL("", "", false, ""))
		return 0
	}

	port := a.int(0, "port", "p")
	noOpen := a.has("no_open", "noopen")

	scopeExpr := ""
	repoID := ""
	if ctx.res != nil && !ctx.res.Scope.IsRoot() {
		if target := ctx.res.TargetRepo(); target != nil {
			repoID = target.ID
		} else {
			scopeExpr = ctx.res.Scope.String()
		}
	}

	srv, started, err := ensureGUIServer(ctx, port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动 GUI 失败: %v\n", err)
		return 1
	}
	targetURL := srv.URL(scopeExpr, "", false, repoID)

	if ctx.repl {
		if started {
			fmt.Printf("GUI 已在后台启动: http://%s  (敲 gui stop 关闭)\n", srv.Addr())
		} else {
			fmt.Printf("GUI 运行中: http://%s\n", srv.Addr())
		}
		fmt.Printf("打开链接: %s\n", targetURL)
		if !noOpen {
			if err := gui.OpenBrowser(targetURL); err != nil {
				fmt.Printf("自动打开浏览器失败，请手动访问上述链接 (%v)\n", err)
			}
		}
		return 0
	}

	// 独立命令模式: 前台阻塞至 Ctrl+C
	defer ctx.stopGUI()
	fmt.Printf("igit GUI 运行中: http://%s\n", srv.Addr())
	fmt.Printf("打开链接: %s\n", targetURL)
	if !noOpen {
		if err := gui.OpenBrowser(targetURL); err != nil {
			fmt.Printf("自动打开浏览器失败，请手动访问上述链接 (%v)\n", err)
		}
	}
	fmt.Println("按 Ctrl+C 停止服务。")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	fmt.Println("\n正在关闭 GUI...")
	return 0
}
