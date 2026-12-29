package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func TestEndToEndWorkbenchGraphStagingIgnoreMergeAndRemotes(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}

	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "remote.git")
	repoDir := filepath.Join(tmp, "demo")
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
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("line1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "initial")
	runGitCmd(t, repoDir, "remote", "add", "origin", bareDir)
	runGitCmd(t, repoDir, "push", "-u", "origin", "main")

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

	// Stage 1: Commit Graph + CommitInfo + Per-file Diff
	rec := doReq(http.MethodGet, "/api/repo/log?id="+url.QueryEscape(repoID)+"&scope=all", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("log failed: %d %s", rec.Code, rec.Body.String())
	}
	var logRes gitinfo.CommitLogResult
	if err := json.Unmarshal(rec.Body.Bytes(), &logRes); err != nil || len(logRes.Commits) != 1 {
		t.Fatalf("unexpected log result: %+v err=%v", logRes, err)
	}
	initSHA := logRes.Commits[0].SHA

	rec = doReq(http.MethodGet, "/api/repo/commit?id="+url.QueryEscape(repoID)+"&sha="+initSHA, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("commit info failed: %d %s", rec.Code, rec.Body.String())
	}
	var cInfo gitinfo.CommitInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &cInfo); err != nil || len(cInfo.Files) != 1 {
		t.Fatalf("unexpected commit info: %+v err=%v", cInfo, err)
	}

	rec = doReq(http.MethodGet, "/api/repo/commit/diff?id="+url.QueryEscape(repoID)+"&sha="+initSHA+"&path=app.txt", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "+line1") {
		t.Fatalf("commit file diff failed: %d %s", rec.Code, rec.Body.String())
	}

	// Stage 2: Selective stage / unstage / staged_only commit / head-message / amend / ignore
	if err := os.WriteFile(filepath.Join(repoDir, "f1.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "f2.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(http.MethodPost, "/api/gitops/stage", map[string]any{"repo_id": repoID, "paths": []string{"f1.txt"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("stage f1 failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/commit", map[string]any{
		"repo_id":     repoID,
		"message":     "add f1 only",
		"staged_only": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("staged_only commit failed: %d %s", rec.Code, rec.Body.String())
	}
	// f2.txt must remain untracked
	ch, _ := gitinfo.GetWorkingChanges(repoDir, "")
	if len(ch.Untracked) != 1 || ch.Untracked[0].Path != "f2.txt" {
		t.Fatalf("expected f2.txt still untracked, got %+v", ch)
	}

	// Save .gitignore via ignore/save + diagnose via ignore/check
	rec = doReq(http.MethodPost, "/api/gitops/ignore/save", map[string]any{
		"repo_id": repoID,
		"target":  "gitignore",
		"content": "*.bak\n",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("ignore save failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodGet, "/api/gitops/ignore/check?id="+url.QueryEscape(repoID)+"&path=test.bak", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ignored":true`) {
		t.Fatalf("ignore check failed: %d %s", rec.Code, rec.Body.String())
	}

	// Clean up untracked/gitignore before Stage 3 branch/merge test
	rec = doReq(http.MethodPost, "/api/gitops/commit", map[string]any{
		"repo_id":   repoID,
		"message":   "add ignore and f2",
		"stage_all": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("commit stage_all failed: %d %s", rec.Code, rec.Body.String())
	}

	// Stage 3: Branch create -> edit -> switch back -> edit -> merge conflict -> resolve -> continue
	rec = doReq(http.MethodPost, "/api/gitops/branch/create", map[string]any{
		"repo_id":  repoID,
		"name":     "feat/merge-test",
		"checkout": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("branch create failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("feat line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(http.MethodPost, "/api/gitops/commit", map[string]any{"repo_id": repoID, "message": "feat change", "stage_all": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("feat commit failed: %d %s", rec.Code, rec.Body.String())
	}

	// Switch back to main via stash_first on dirty worktree
	if err := os.WriteFile(filepath.Join(repoDir, "scratch.tmp"), []byte("stash me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(http.MethodPost, "/api/gitops/checkout", map[string]any{
		"repo_id":     repoID,
		"branch":      "main",
		"confirmed":   true,
		"stash_first": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout with stash_first failed: %d %s", rec.Code, rec.Body.String())
	}
	// Verify stash exists & stash diff works
	rec = doReq(http.MethodGet, "/api/repo/stash/diff?id="+url.QueryEscape(repoID)+"&ref=stash@{0}", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "stash me") {
		t.Fatalf("stash diff failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/stash/drop", map[string]any{"repo_id": repoID, "ref": "stash@{0}"})
	if rec.Code != http.StatusOK {
		t.Fatalf("stash drop failed: %d %s", rec.Code, rec.Body.String())
	}

	// Create diverging commit on main
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("main line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(http.MethodPost, "/api/gitops/commit", map[string]any{"repo_id": repoID, "message": "main change", "stage_all": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("main commit failed: %d %s", rec.Code, rec.Body.String())
	}

	// Merge triggers structured conflict
	rec = doReq(http.MethodPost, "/api/gitops/merge", map[string]any{
		"repo_id": repoID,
		"ref":     "feat/merge-test",
		"mode":    "no-ff",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"conflict"`) {
		t.Fatalf("expected structured merge conflict, got %d %s", rec.Code, rec.Body.String())
	}

	// Detail reports op_state.kind == "merge" & conflict count == 1
	rec = doReq(http.MethodGet, "/api/repo/detail?id="+url.QueryEscape(repoID), nil)
	var det repoDetailDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &det); err != nil {
		t.Fatal(err)
	}
	if det.OpState == nil || det.OpState.Kind != "merge" || det.OpState.ConflictCount != 1 {
		t.Fatalf("unexpected op_state in detail: %+v", det.OpState)
	}

	// Resolve conflict (ours) + continue merge
	rec = doReq(http.MethodPost, "/api/gitops/conflict/resolve", map[string]any{
		"repo_id":  repoID,
		"path":     "app.txt",
		"strategy": "ours",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("conflict resolve failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/op/continue", map[string]any{"repo_id": repoID})
	if rec.Code != http.StatusOK {
		t.Fatalf("op continue failed: %d %s", rec.Code, rec.Body.String())
	}

	// Remote rename migrates RepoToken cleanly
	rec = doReq(http.MethodPost, "/api/gitops/remote/config", map[string]any{
		"repo_id": repoID,
		"remote":  "origin",
		"token":   "top-secret-migrated-tok",
		"scope":   "repo",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("remote config failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/remote/rename", map[string]any{
		"repo_id":  repoID,
		"old_name": "origin",
		"new_name": "upstream",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("remote rename failed: %d %s", rec.Code, rec.Body.String())
	}
	var migratedTok, oldTok string
	svc.Read(func(c *config.Config, _ *state.State) {
		migratedTok = c.GetRepoToken(repoID, "upstream")
		oldTok = c.GetRepoToken(repoID, "origin")
	})
	if migratedTok != "top-secret-migrated-tok" || oldTok != "" {
		t.Fatalf("expected token migrated to upstream, got new=%q old=%q", migratedTok, oldTok)
	}

	// Tag create + push to upstream + delete
	rec = doReq(http.MethodPost, "/api/gitops/tag/create", map[string]any{
		"repo_id": repoID,
		"name":    "v2.0.0",
		"message": "release v2",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tag create failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/tag/push", map[string]any{
		"repo_id": repoID,
		"remote":  "upstream",
		"name":    "v2.0.0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tag push failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/gitops/tag/delete", map[string]any{
		"repo_id": repoID,
		"name":    "v2.0.0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tag delete failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSmartUpdateStrategiesDirtyAutoStashConflictAndVaultResume(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}

	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "origin.git")
	repoDir := filepath.Join(tmp, "local")
	peerDir := filepath.Join(tmp, "peer")
	for _, d := range []string{bareDir, repoDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	runGitCmd(t, bareDir, "init", "--bare", "-b", "main")
	runGitCmd(t, repoDir, "init", "-b", "main")
	runGitCmd(t, repoDir, "config", "user.name", "local")
	runGitCmd(t, repoDir, "config", "user.email", "local@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "init")
	runGitCmd(t, repoDir, "remote", "add", "origin", bareDir)
	runGitCmd(t, repoDir, "push", "-u", "origin", "main")

	// Clone a peer repo to push remote commits independently
	runGitCmd(t, tmp, "clone", bareDir, peerDir)
	runGitCmd(t, peerDir, "config", "user.name", "peer")
	runGitCmd(t, peerDir, "config", "user.email", "peer@example.com")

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
		t.Helper()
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

	// 0. Embedded favicon assets are served cleanly with correct MIME types
	for asset, wantCT := range map[string]string{
		"/favicon.svg": "image/svg+xml",
		"/favicon.ico": "image/x-icon",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+asset, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("expected embedded %s HTTP 200, got %d len=%d", asset, rec.Code, rec.Body.Len())
		}
		if gotCT := rec.Header().Get("Content-Type"); !strings.Contains(gotCT, wantCT) {
			t.Fatalf("expected %s Content-Type containing %q, got %q", asset, wantCT, gotCT)
		}
	}

	// 1. Up to date
	rec := doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID})
	if rec.Code != http.StatusOK {
		t.Fatalf("update up_to_date failed: %d %s", rec.Code, rec.Body.String())
	}
	var ures service.UpdateResult
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "up_to_date" {
		t.Fatalf("expected up_to_date, got %+v err=%v", ures, err)
	}

	// 2. Peer pushes commit -> smart Update fast-forwards cleanly
	if err := os.WriteFile(filepath.Join(peerDir, "peer1.txt"), []byte("from peer 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, peerDir, "add", "-A")
	runGitCmd(t, peerDir, "commit", "-m", "peer commit 1")
	runGitCmd(t, peerDir, "push", "origin", "main")

	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID, "strategy": "smart"})
	if rec.Code != http.StatusOK {
		t.Fatalf("update ff failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "fast_forward" || ures.Behind != 1 {
		t.Fatalf("expected fast_forward behind=1, got %+v err=%v", ures, err)
	}

	// 3. Diverge cleanly (different files): ff-only returns diverged_blocked, smart merges automatically
	if err := os.WriteFile(filepath.Join(repoDir, "local1.txt"), []byte("local 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "local diverge 1")

	if err := os.WriteFile(filepath.Join(peerDir, "peer2.txt"), []byte("peer 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, peerDir, "add", "-A")
	runGitCmd(t, peerDir, "commit", "-m", "peer diverge 2")
	runGitCmd(t, peerDir, "push", "origin", "main")

	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID, "strategy": "ff-only"})
	if rec.Code != http.StatusOK {
		t.Fatalf("update ff-only diverged failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "diverged_blocked" || ures.Ahead != 1 || ures.Behind != 1 {
		t.Fatalf("expected diverged_blocked (1,1), got %+v err=%v", ures, err)
	}

	// Dirty tracked file blocks three-way smart merge -> auto_stash + skip_fetch succeeds & restores dirty file
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("dirty local edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID, "strategy": "smart", "skip_fetch": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("update dirty_blocked failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "dirty_blocked" {
		t.Fatalf("expected dirty_blocked, got %+v err=%v", ures, err)
	}

	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{
		"repo_id":    repoID,
		"strategy":   "smart",
		"auto_stash": true,
		"skip_fetch": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update auto_stash failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "merged" || !ures.AutoStashed {
		t.Fatalf("expected merged with auto_stashed=true, got %+v err=%v", ures, err)
	}
	rawBase, _ := os.ReadFile(filepath.Join(repoDir, "base.txt"))
	if !strings.Contains(string(rawBase), "dirty local edit") {
		t.Fatalf("expected dirty edit restored after auto-stash update, got %q", string(rawBase))
	}
	// Restore clean base.txt and push merged state
	runGitCmd(t, repoDir, "checkout", "--", "base.txt")
	runGitCmd(t, repoDir, "push", "origin", "main")
	runGitCmd(t, peerDir, "pull", "--ff-only", "origin", "main")

	// 4. Rebase strategy on clean divergence
	if err := os.WriteFile(filepath.Join(repoDir, "local_rb.txt"), []byte("local rb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "local rebase commit")

	if err := os.WriteFile(filepath.Join(peerDir, "peer_rb.txt"), []byte("peer rb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, peerDir, "add", "-A")
	runGitCmd(t, peerDir, "commit", "-m", "peer rebase commit")
	runGitCmd(t, peerDir, "push", "origin", "main")

	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID, "strategy": "rebase"})
	if rec.Code != http.StatusOK {
		t.Fatalf("update rebase failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "rebased" {
		t.Fatalf("expected rebased, got %+v err=%v", ures, err)
	}
	runGitCmd(t, repoDir, "push", "origin", "main")
	runGitCmd(t, peerDir, "pull", "--ff-only", "origin", "main")

	// 5. Conflicting divergence returns structured conflict & sets op_state
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("local conflict\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "local conflict edit")

	if err := os.WriteFile(filepath.Join(peerDir, "base.txt"), []byte("peer conflict\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, peerDir, "add", "-A")
	runGitCmd(t, peerDir, "commit", "-m", "peer conflict edit")
	runGitCmd(t, peerDir, "push", "origin", "main")

	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID, "strategy": "smart"})
	if rec.Code != http.StatusOK {
		t.Fatalf("update conflict failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ures); err != nil || ures.Status != "conflict" || len(ures.Conflicts) == 0 {
		t.Fatalf("expected structured conflict, got %+v err=%v", ures, err)
	}
	// Abort merge to leave clean state
	rec = doReq(http.MethodPost, "/api/gitops/op/abort", map[string]any{"repo_id": repoID})
	if rec.Code != http.StatusOK {
		t.Fatalf("abort after conflict failed: %d %s", rec.Code, rec.Body.String())
	}

	// 6. Commit + Push with locked vault returns HTTP 423 vault_locked with committed=true (not swallowed into HTTP 400!)
	rec = doReq(http.MethodPost, "/api/vault/init", map[string]any{
		"protected": true, "password": "vault-pw-123", "auto_lock_minutes": 15,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("vault init failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/providers/save", map[string]any{
		"id": "gh", "name": "GitHub", "type": "github", "base_url": "https://github.com",
		"username": "alice", "token": "ghp_dummy", "auto_verify": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("provider save failed: %d %s", rec.Code, rec.Body.String())
	}
	runGitCmd(t, repoDir, "remote", "add", "gh", "https://github.com/alice/demo.git")
	_ = doReq(http.MethodPost, "/api/vault/lock", map[string]any{})

	// Update against locked provider remote returns HTTP 423 vault_locked
	rec = doReq(http.MethodPost, "/api/gitops/update", map[string]any{"repo_id": repoID, "remote": "gh"})
	if rec.Code != http.StatusLocked || !strings.Contains(rec.Body.String(), `"vault_locked"`) {
		t.Fatalf("expected 423 vault_locked on update with locked vault, got %d %s", rec.Code, rec.Body.String())
	}

	// Commit + push against locked provider remote returns HTTP 423 vault_locked + committed:true
	if err := os.WriteFile(filepath.Join(repoDir, "vault_commit.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doReq(http.MethodPost, "/api/gitops/commit", map[string]any{
		"repo_id":      repoID,
		"message":      "commit before locked push",
		"stage_all":    true,
		"push_remotes": []string{"gh"},
	})
	if rec.Code != http.StatusLocked || !strings.Contains(rec.Body.String(), `"vault_locked"`) || !strings.Contains(rec.Body.String(), `"committed":true`) {
		t.Fatalf("expected 423 vault_locked + committed:true on commit+push, got %d %s", rec.Code, rec.Body.String())
	}
}
