package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestEndToEndRepoDetailTagAndGitOps(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}

	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "remote.git")
	repoDir := filepath.Join(tmp, "demo")
	peerDir := filepath.Join(tmp, "peer")

	if err := os.MkdirAll(bareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, bareDir, "init", "--bare", "-b", "main")

	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "init", "-b", "main")
	runGitCmd(t, repoDir, "config", "user.name", "tester")
	runGitCmd(t, repoDir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo Repo\nHello igit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "initial")
	runGitCmd(t, repoDir, "remote", "add", "origin", bareDir)
	runGitCmd(t, repoDir, "push", "-u", "origin", "main")

	// Create a remote-only branch via a peer clone
	cmdClone := exec.Command("git", "clone", bareDir, peerDir)
	if out, err := cmdClone.CombinedOutput(); err != nil {
		t.Fatalf("clone peer failed: %v\n%s", err, string(out))
	}
	runGitCmd(t, peerDir, "config", "user.name", "peer")
	runGitCmd(t, peerDir, "config", "user.email", "peer@example.com")
	runGitCmd(t, peerDir, "checkout", "-b", "feat/remote-only")
	if err := os.WriteFile(filepath.Join(peerDir, "remote.txt"), []byte("from peer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, peerDir, "add", "-A")
	runGitCmd(t, peerDir, "commit", "-m", "peer feature")
	runGitCmd(t, peerDir, "push", "-u", "origin", "feat/remote-only")

	// Add an untracked noise file + a tracked edit in demo repo
	if err := os.WriteFile(filepath.Join(repoDir, "noise.log"), []byte("temp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo Repo\nHello igit v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	home := filepath.Join(tmp, "home")
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	_ = config.Save(cfgPath, cfg)
	st, _ := state.Load(stPath)
	inspected := gitinfo.Inspect(repoDir, gitinfo.KindRepo, "", true)
	st.Repos = []*state.Repo{inspected}
	_ = st.Save()

	svc := service.New(home, cfgPath, stPath, cfg, st)
	srv, err := New(svc)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	repoID := inspected.ID

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, &buf)
		req.Header.Set(tokenHeaderName, srv.Token())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Detail should choose smart_tab="changes" because repo is dirty
	rec := doReq(http.MethodGet, "/api/repo/detail?id="+url.QueryEscape(repoID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", rec.Code, rec.Body.String())
	}
	var det repoDetailDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &det); err != nil {
		t.Fatal(err)
	}
	if det.SmartTab != "changes" || det.DefaultFile != "README.md" {
		t.Fatalf("unexpected smart_tab=%q default_file=%q", det.SmartTab, det.DefaultFile)
	}

	// 2. Path traversal blocked on /api/repo/file
	rec = doReq(http.MethodGet, "/api/repo/file?id="+url.QueryEscape(repoID)+"&path=../secret.txt", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for path traversal, got %d", rec.Code)
	}

	// 3. Inline Tag toggle inside repo
	rec = doReq(http.MethodPost, "/api/repo/tag", map[string]any{"repo_id": repoID, "tag": "go"})
	if rec.Code != http.StatusOK {
		t.Fatalf("tag toggle failed: %d %s", rec.Code, rec.Body.String())
	}

	// 4. Ignore untracked file via GitOps
	rec = doReq(http.MethodPost, "/api/gitops/ignore", map[string]any{"repo_id": repoID, "patterns": []string{"noise.log"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("ignore failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Pull while dirty must be intercepted (409)
	rec = doReq(http.MethodPost, "/api/gitops/pull", map[string]any{"repo_id": repoID})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 pull while dirty, got %d %s", rec.Code, rec.Body.String())
	}

	// 6. Commit all changes
	rec = doReq(http.MethodPost, "/api/gitops/commit", map[string]any{"repo_id": repoID, "message": "update readme and ignore"})
	if rec.Code != http.StatusOK {
		t.Fatalf("commit failed: %d %s", rec.Code, rec.Body.String())
	}

	// 7. Push to origin
	rec = doReq(http.MethodPost, "/api/gitops/push", map[string]any{"repo_id": repoID, "remotes": []string{"origin"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("push failed: %d %s", rec.Code, rec.Body.String())
	}

	// 8. Fetch picks up origin/feat/remote-only
	rec = doReq(http.MethodPost, "/api/gitops/fetch", map[string]any{"repo_id": repoID})
	if rec.Code != http.StatusOK {
		t.Fatalf("fetch failed: %d %s", rec.Code, rec.Body.String())
	}

	// 9. Checkout without confirmed_twice=true must fail
	rec = doReq(http.MethodPost, "/api/gitops/checkout", map[string]any{
		"repo_id":         repoID,
		"branch":          "feat/remote-only",
		"remote_ref":      "origin/feat/remote-only",
		"confirmed_twice": false,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when confirmed_twice=false, got %d", rec.Code)
	}

	// 10. Checkout with confirmed_twice=true creates local tracking branch
	rec = doReq(http.MethodPost, "/api/gitops/checkout", map[string]any{
		"repo_id":         repoID,
		"branch":          "feat/remote-only",
		"remote_ref":      "origin/feat/remote-only",
		"confirmed_twice": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout failed: %d %s", rec.Code, rec.Body.String())
	}
	updatedRepo, _ := svc.GetRepoClone(repoID)
	if updatedRepo.Branch != "feat/remote-only" {
		t.Fatalf("expected branch feat/remote-only, got %q", updatedRepo.Branch)
	}

	// 11. Token config never leaks plaintext in detail API
	rec = doReq(http.MethodPost, "/api/gitops/remote/add", map[string]any{
		"repo_id": repoID,
		"name":    "mirror",
		"url":     "https://gitlab.example.com/org/demo.git",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("remote add failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/remote/config", map[string]any{
		"repo_id": repoID,
		"remote":  "mirror",
		"token":   "super-secret-token-xyz",
		"scope":   "repo",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("remote config failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodGet, "/api/repo/detail?id="+url.QueryEscape(repoID), nil)
	if strings.Contains(rec.Body.String(), "super-secret-token-xyz") {
		t.Fatalf("secret token leaked in detail response!")
	}
}
