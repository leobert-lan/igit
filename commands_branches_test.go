package main

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/scope"
	"github.com/leobert-lan/igit/internal/state"
	"github.com/leobert-lan/igit/internal/util"
)

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func setupBranchesCmdTestEnv(t *testing.T) (*appCtx, *state.Repo) {
	t.Helper()
	root := t.TempDir()
	originBare := filepath.Join(root, "origin.git")
	upstreamBare := filepath.Join(root, "upstream.git")
	localDir := filepath.Join(root, "demo-repo")

	for _, d := range []string{originBare, upstreamBare, localDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	runGitCmd(t, originBare, "init", "--bare")
	runGitCmd(t, upstreamBare, "init", "--bare")
	runGitCmd(t, localDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(localDir, "a.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, localDir, "add", "a.txt")
	runGitCmd(t, localDir, "commit", "-m", "init")
	runGitCmd(t, localDir, "remote", "add", "origin", originBare)
	runGitCmd(t, localDir, "remote", "add", "upstream", upstreamBare)
	runGitCmd(t, localDir, "push", "-u", "origin", "main")
	runGitCmd(t, localDir, "push", "upstream", "main")

	// 远端无本地追溯分支 origin/dev 和 upstream/hotfix
	runGitCmd(t, localDir, "checkout", "-b", "dev")
	runGitCmd(t, localDir, "push", "origin", "dev")
	runGitCmd(t, localDir, "checkout", "-b", "hotfix")
	runGitCmd(t, localDir, "push", "upstream", "hotfix")
	runGitCmd(t, localDir, "checkout", "main")
	runGitCmd(t, localDir, "branch", "-D", "dev", "hotfix")
	runGitCmd(t, localDir, "branch", "feature-local")

	r := &state.Repo{
		ID:     util.NormalizePath(localDir),
		Path:   localDir,
		Name:   "demo-repo",
		Branch: "main",
	}
	st := &state.State{Repos: []*state.Repo{r}}
	sc, err := scope.Parse("file:" + localDir)
	if err != nil {
		t.Fatalf("scope.Parse failed: %v", err)
	}
	res, err := scope.Resolve(sc, st)
	if err != nil {
		t.Fatalf("scope.Resolve failed: %v", err)
	}
	ctx := &appCtx{
		state: st,
		res:   res,
		cfg:   config.Default(),
		repl:  true,
	}
	return ctx, r
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = pw
	fn()
	pw.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, pr)
	pr.Close()
	return buf.String()
}

func TestCmdBranchesListOutput(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}
	ctx, _ := setupBranchesCmdTestEnv(t)

	out := captureStdout(t, func() {
		code := cmdBranches(ctx, args{pos: []string{"list"}})
		if code != 0 {
			t.Errorf("expected code 0, got %d", code)
		}
	})

	for _, want := range []string{
		"* main",
		"feature-local",
		"远端分支 - origin",
		"远端分支 - upstream",
		"origin/dev",
		"upstream/hotfix",
		"本地无追溯分支",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("branches list output missing %q:\n%s", want, out)
		}
	}
}

func TestCmdBranchesCheckoutRequiresTwoConfirmations(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}
	ctx, r := setupBranchesCmdTestEnv(t)

	// 1. 第 1 次确认拒绝 -> 不切换
	ctx.pipeScanner = bufio.NewScanner(strings.NewReader("n\n"))
	_ = captureStdout(t, func() {
		code := cmdBranches(ctx, args{pos: []string{"checkout", "feature-local"}})
		if code != 0 {
			t.Errorf("expected 0 on cancel, got %d", code)
		}
	})
	ov, _ := gitinfo.GetBranches(r.Path, "")
	if ov.CurrentBranch != "main" {
		t.Fatalf("should remain on main after 1st cancel, got %s", ov.CurrentBranch)
	}

	// 2. 第 1 次确认同意、第 2 次拒绝 -> 不切换
	ctx.pipeScanner = bufio.NewScanner(strings.NewReader("y\nn\n"))
	_ = captureStdout(t, func() {
		code := cmdBranches(ctx, args{pos: []string{"checkout", "feature-local"}})
		if code != 0 {
			t.Errorf("expected 0 on 2nd cancel, got %d", code)
		}
	})
	ov, _ = gitinfo.GetBranches(r.Path, "")
	if ov.CurrentBranch != "main" {
		t.Fatalf("should remain on main after 2nd cancel, got %s", ov.CurrentBranch)
	}

	// 3. 2 次确认均同意 -> 成功切换到本地分支
	ctx.pipeScanner = bufio.NewScanner(strings.NewReader("y\ny\n"))
	_ = captureStdout(t, func() {
		code := cmdBranches(ctx, args{pos: []string{"checkout", "feature-local"}})
		if code != 0 {
			t.Errorf("expected 0 on double confirm, got %d", code)
		}
	})
	ov, _ = gitinfo.GetBranches(r.Path, "")
	if ov.CurrentBranch != "feature-local" || r.Branch != "feature-local" {
		t.Fatalf("expected switched to feature-local, git=%s state=%s", ov.CurrentBranch, r.Branch)
	}

	// 4. 检出无本地追溯分支的远端分支 origin/dev（提醒 + 2 次确认）
	ctx.pipeScanner = bufio.NewScanner(strings.NewReader("y\ny\n"))
	out := captureStdout(t, func() {
		code := cmdBranches(ctx, args{pos: []string{"checkout", "origin/dev"}})
		if code != 0 {
			t.Errorf("expected 0 on remote track checkout, got %d", code)
		}
	})
	if !strings.Contains(out, "本地不存在对应远端分支 [origin/dev] 的追溯分支") {
		t.Errorf("expected missing local tracking reminder, got:\n%s", out)
	}
	if !strings.Contains(out, "[第 1/2 次确认]") || !strings.Contains(out, "[第 2/2 次确认]") {
		t.Errorf("expected two confirmation prompts, got:\n%s", out)
	}
	ov, _ = gitinfo.GetBranches(r.Path, "")
	if ov.CurrentBranch != "dev" || r.Branch != "dev" {
		t.Fatalf("expected switched to dev tracking origin/dev, git=%s state=%s", ov.CurrentBranch, r.Branch)
	}
}

func TestCompleteBranchesCommand(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}
	ctx, _ := setupBranchesCmdTestEnv(t)
	c := replCompleter{ctx: ctx}

	cmds := completed(c, "bran")
	if !strings.Contains(strings.Join(cmds, " "), "branches") {
		t.Errorf("expected bran to complete branches, got %v", cmds)
	}

	sub := completed(c, "branches checkout ")
	joined := strings.Join(sub, " ")
	for _, want := range []string{"main", "feature-local", "origin/dev", "upstream/hotfix"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected branches checkout completion to include %q, got %v", want, sub)
		}
	}
}
