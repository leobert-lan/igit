package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func TestGitOpsAuthChallengeResponseStructure(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}

	// 启动一个总是要求 HTTP Basic Auth 的本地模拟远端
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="Git"`)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
	}))
	defer authSrv.Close()

	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "demo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "init", "-b", "main")
	runGitCmd(t, repoDir, "config", "user.name", "tester")
	runGitCmd(t, repoDir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "init")
	runGitCmd(t, repoDir, "tag", "v1.0.0")
	runGitCmd(t, repoDir, "remote", "add", "origin", authSrv.URL+"/demo.git")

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

	doPost := func(path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, &buf)
		req.Header.Set(tokenHeaderName, srv.Token())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	type authResp struct {
		Error         string                `json:"error"`
		Code          string                `json:"code"`
		AuthChallenge service.AuthChallenge `json:"auth_challenge"`
	}

	// 1. Push 无凭据 -> 401 + auth_required
	rec := doPost("/api/gitops/push", map[string]any{"repo_id": repoID, "remotes": []string{"origin"}})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("push expected 401, got %d body=%s", rec.Code, rec.Body.String())
	}
	var pushErr authResp
	if err := json.Unmarshal(rec.Body.Bytes(), &pushErr); err != nil {
		t.Fatal(err)
	}
	if pushErr.Code != "auth_required" || pushErr.AuthChallenge.Operation != "push" || pushErr.AuthChallenge.Remote != "origin" || pushErr.AuthChallenge.Kind != "https" || !pushErr.AuthChallenge.IsHTTPS {
		t.Fatalf("unexpected push auth challenge: %+v", pushErr)
	}

	// 2. Fetch 无凭据 -> 401 + auth_required
	rec = doPost("/api/gitops/fetch", map[string]any{"repo_id": repoID, "remote": "origin"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("fetch expected 401, got %d body=%s", rec.Code, rec.Body.String())
	}
	var fetchErr authResp
	_ = json.Unmarshal(rec.Body.Bytes(), &fetchErr)
	if fetchErr.Code != "auth_required" || fetchErr.AuthChallenge.Operation != "fetch" {
		t.Fatalf("unexpected fetch auth challenge: %+v", fetchErr)
	}

	// 3. Pull 无凭据 -> 401 + auth_required
	rec = doPost("/api/gitops/pull", map[string]any{"repo_id": repoID, "remote": "origin"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("pull expected 401, got %d body=%s", rec.Code, rec.Body.String())
	}
	var pullErr authResp
	_ = json.Unmarshal(rec.Body.Bytes(), &pullErr)
	if pullErr.Code != "auth_required" || pullErr.AuthChallenge.Operation != "pull" {
		t.Fatalf("unexpected pull auth challenge: %+v", pullErr)
	}

	// 4. Tag push 无凭据 -> 401 + auth_required
	rec = doPost("/api/gitops/tag/push", map[string]any{"repo_id": repoID, "remote": "origin", "name": "v1.0.0"})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("tag push expected 401, got %d body=%s", rec.Code, rec.Body.String())
	}
	var tagErr authResp
	_ = json.Unmarshal(rec.Body.Bytes(), &tagErr)
	if tagErr.Code != "auth_required" || tagErr.AuthChallenge.Operation != "tag_push" {
		t.Fatalf("unexpected tag push auth challenge: %+v", tagErr)
	}

	// 5. Commit + Push：提交成功，推送需凭据 -> 401 + committed=true
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = doPost("/api/gitops/commit", map[string]any{
		"repo_id":      repoID,
		"message":      "v2 change",
		"stage_all":    true,
		"push_remotes": []string{"origin"},
	})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("commit+push expected 401, got %d body=%s", rec.Code, rec.Body.String())
	}
	var cpErr authResp
	_ = json.Unmarshal(rec.Body.Bytes(), &cpErr)
	if cpErr.Code != "auth_required" || cpErr.AuthChallenge.Operation != "commit_push" || !cpErr.AuthChallenge.Committed {
		t.Fatalf("unexpected commit_push auth challenge: %+v", cpErr)
	}
}

func TestScopedStateChangeEventsAndSeqHeaders(t *testing.T) {
	srv, svc := newTestServer(t)
	h := srv.Handler()

	var (
		mu     sync.Mutex
		events []service.StateChangeEvent
	)
	unsub := svc.Subscribe(func(ev service.Event) {
		if ev.Type != "state_changed" {
			return
		}
		if sc, ok := ev.Data.(service.StateChangeEvent); ok {
			mu.Lock()
			events = append(events, sc)
			mu.Unlock()
		}
	})
	defer unsub()

	doPost := func(path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, &buf)
		req.Header.Set(tokenHeaderName, srv.Token())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	lastEvent := func() service.StateChangeEvent {
		mu.Lock()
		defer mu.Unlock()
		if len(events) == 0 {
			t.Fatal("expected at least 1 state_changed event")
		}
		return events[len(events)-1]
	}

	// 1. 单仓备注修改 -> scope="repo", kind="note", 且 X-IGIT-Seq-Start < seq <= X-IGIT-Seq-End
	rec := doPost("/api/repo/note", map[string]any{"repo_id": "/work/a", "note": "新备注"})
	if rec.Code != http.StatusOK {
		t.Fatalf("set note failed: %d %s", rec.Code, rec.Body.String())
	}
	startSeq, _ := strconv.ParseUint(rec.Header().Get(seqStartHeader), 10, 64)
	endSeq, _ := strconv.ParseUint(rec.Header().Get(seqEndHeader), 10, 64)
	ev := lastEvent()
	if ev.Scope != "repo" || ev.RepoID != "/work/a" || ev.Kind != "note" || ev.Source != "local" {
		t.Fatalf("unexpected note event: %+v", ev)
	}
	if !(ev.Seq > startSeq && ev.Seq <= endSeq) {
		t.Fatalf("event seq %d not within (%d, %d]", ev.Seq, startSeq, endSeq)
	}

	// 2. 单仓标签切换 -> scope="repo", kind="tag"
	rec = doPost("/api/repo/tag", map[string]any{"repo_id": "/work/a", "tag": "backend"})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle tag failed: %d %s", rec.Code, rec.Body.String())
	}
	ev = lastEvent()
	if ev.Scope != "repo" || ev.RepoID != "/work/a" || ev.Kind != "tag" {
		t.Fatalf("unexpected tag event: %+v", ev)
	}

	// 3. 工作区分组新建 -> scope="workspace", kind="group"
	rec = doPost("/api/groups", map[string]any{"name": "实验"})
	if rec.Code != http.StatusOK {
		t.Fatalf("create group failed: %d %s", rec.Code, rec.Body.String())
	}
	ev = lastEvent()
	if ev.Scope != "workspace" || ev.RepoID != "" || ev.Kind != "group" {
		t.Fatalf("unexpected group event: %+v", ev)
	}
}
