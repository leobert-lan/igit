package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/scope"
	"github.com/leobert-lan/igit/internal/state"
)

func TestREPLVaultProviderAndShareCommands(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git binary not available")
	}

	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	repoDir := filepath.Join(tmp, "my_tool")
	bareDir := filepath.Join(tmp, "gitea_remote.git")

	runGit := func(dir string, args ...string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	runGit(bareDir, "init", "--bare")
	runGit(repoDir, "init", "-b", "main")
	runGit(repoDir, "config", "user.name", "Tester")
	runGit(repoDir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "add", "README.md")
	runGit(repoDir, "commit", "-m", "init")

	giteaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user":
			if r.Header.Get("Authorization") != "token gitea_secret_pat" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/alice/my_tool":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/user/repos":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      "my_tool",
				"clone_url": bareDir,
				"html_url":  "http://gitea.example.local:3000/alice/my_tool",
				"owner":     map[string]any{"login": "alice"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer giteaSrv.Close()

	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	_ = config.Save(cfgPath, cfg)
	st, err := state.Load(stPath)
	if err != nil {
		t.Fatal(err)
	}
	repo := &state.Repo{
		ID:     "repo-1",
		Name:   "my_tool",
		Path:   repoDir,
		Kind:   "repo",
		Branch: "main",
		Group:  "software",
	}
	st.Repos = []*state.Repo{repo}
	_ = st.Save()

	ctx := &appCtx{
		home:    home,
		cfg:     cfg,
		cfgPath: cfgPath,
		stPath:  stPath,
		state:   st,
		res:     &scope.Resolved{Kind: scope.KindRepo, Repos: []*state.Repo{repo}},
	}

	// 1. 初始化受保护保险库
	if code := dispatch(ctx, "vault", parseArgs([]string{"init", "--password=pass-2026"})); code != 0 {
		t.Fatalf("vault init failed with code %d", code)
	}
	if !ctx.service().GetVaultStatus().Protected || !ctx.service().GetVaultStatus().Unlocked {
		t.Fatalf("expected protected & unlocked vault")
	}

	// 2. 添加 Private Gitea 目标并验证
	if code := dispatch(ctx, "provider", parseArgs([]string{
		"add", "gitea", "--url=" + giteaSrv.URL, "--token=gitea_secret_pat", "--verify",
	})); code != 0 {
		t.Fatalf("provider add gitea failed with code %d", code)
	}

	// 3. 锁定后在交互 REPL 下运行 share on gitea，验证自动引导解锁并完成分享推送
	if code := dispatch(ctx, "vault", parseArgs([]string{"lock"})); code != 0 {
		t.Fatalf("vault lock failed")
	}
	ctx.repl = true
	ctx.pipeScanner = bufio.NewScanner(strings.NewReader("pass-2026\n"))
	if code := dispatch(ctx, "share", parseArgs([]string{"on", "gitea", "-y"})); code != 0 {
		t.Fatalf("share on gitea failed with code %d", code)
	}

	remotes, err := gitinfo.GetRemotesDetailed(repoDir, "")
	if err != nil || len(remotes) != 1 || remotes[0].Name != "origin" {
		t.Fatalf("expected origin remote bound after share, got %+v (%v)", remotes, err)
	}

	// 4. 关闭保护模式后再次测试连通性
	if code := dispatch(ctx, "vault", parseArgs([]string{"protect", "off", "--password=pass-2026"})); code != 0 {
		t.Fatalf("vault protect off failed")
	}
	if ctx.service().GetVaultStatus().Protected {
		t.Fatalf("expected protection disabled")
	}
	if code := dispatch(ctx, "provider", parseArgs([]string{"test", "gitea"})); code != 0 {
		t.Fatalf("provider test after unprotected failed")
	}
}
