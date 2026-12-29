package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func newTestServer(t *testing.T) (*Server, *service.Service) {
	t.Helper()
	home := t.TempDir()
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("save cfg: %v", err)
	}
	st, err := state.Load(stPath)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Repos = []*state.Repo{
		{ID: "/work/a", Path: "/work/a", Name: "alpha", Branch: "main", PrimaryURL: "https://gitlab.corp/a.git", Dirty: true, Note: "支付"},
		{ID: "/work/b", Path: "/work/b", Name: "beta", Branch: "dev", PrimaryURL: "https://github.com/org/b.git", Group: "核心", Tags: []string{"go"}},
	}
	st.AddGroup("核心")
	if err := st.Save(); err != nil {
		t.Fatalf("save state: %v", err)
	}
	svc := service.New(home, cfgPath, stPath, cfg, st)
	srv, err := New(svc)
	if err != nil {
		t.Fatalf("gui.New: %v", err)
	}
	return srv, svc
}

func TestAuthGuardBlocksUnauthorizedAndForeignOrigin(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// Missing token -> 401
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/workspace", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Foreign Host -> 403
	req = httptest.NewRequest(http.MethodGet, "http://evil.example.com/api/workspace", nil)
	req.Header.Set(tokenHeaderName, srv.Token())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on foreign host, got %d", rec.Code)
	}

	// Foreign Origin on POST -> 403
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/groups", bytes.NewBufferString(`{"name":"x"}`))
	req.Header.Set(tokenHeaderName, srv.Token())
	req.Header.Set("Origin", "https://evil.site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on foreign origin, got %d", rec.Code)
	}

	// Entry URL with ?token=... sets HttpOnly cookie and strips token via 302
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/?token="+srv.Token()+"&q=gitlab", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect on entry token, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/?q=gitlab" {
		t.Fatalf("expected redirect to /?q=gitlab, got %q", loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected session cookie set, got %+v", cookies)
	}
}

func TestWorkspaceSearchAndGroupMoveUndoAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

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

	// GET /api/workspace
	rec := doReq(http.MethodGet, "/api/workspace", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("workspace status=%d body=%s", rec.Code, rec.Body.String())
	}
	var ws workspaceDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatalf("decode workspace: %v", err)
	}
	if len(ws.Repos) != 2 || len(ws.Groups) != 1 {
		t.Fatalf("unexpected workspace: repos=%d groups=%v", len(ws.Repos), ws.Groups)
	}

	// GET /api/search?q=gitlab+支付
	rec = doReq(http.MethodGet, "/api/search?q=gitlab+%E6%94%AF%E4%BB%98", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", rec.Code, rec.Body.String())
	}
	var sr struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sr)
	if sr.Total != 1 {
		t.Fatalf("expected 1 search hit, got %d (%s)", sr.Total, rec.Body.String())
	}

	// POST /api/groups/move + POST /api/groups/undo
	rec = doReq(http.MethodPost, "/api/groups/move", map[string]any{
		"repo_ids":     []string{"/work/a"},
		"target_group": "核心",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("move status=%d body=%s", rec.Code, rec.Body.String())
	}
	var moveRes service.MoveGroupResult
	_ = json.Unmarshal(rec.Body.Bytes(), &moveRes)
	if len(moveRes.Changes) != 1 || moveRes.Changes[0].PrevGroup != "" {
		t.Fatalf("unexpected move result: %+v", moveRes)
	}

	rec = doReq(http.MethodPost, "/api/groups/undo", map[string]any{
		"changes": moveRes.Changes,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("undo status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestEmbeddedAssetsServed(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	assets := []string{
		"/",
		"/styles.css",
		"/app.js",
		"/api.js",
		"/store.js",
		"/components/ui.js",
		"/components/syntax.js",
		"/components/markdown.js",
		"/components/file_preview.js",
		"/components/diff.js",
		"/components/file_tree.js",
		"/components/graph_svg.js",
		"/components/ignore_modal.js",
		"/components/commit_modal.js",
		"/components/auth_modal.js",
		"/views/sidebar.js",
		"/views/workspace.js",
		"/views/repo.js",
		"/views/repo_files.js",
		"/views/repo_changes.js",
		"/views/repo_graph.js",
		"/views/repo_branches.js",
		"/views/settings.js",
	}
	for _, p := range assets {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080"+p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("embedded asset %s failed: status=%d len=%d", p, rec.Code, rec.Body.Len())
		}
	}
}

func TestConfigRootsExcludesSettingsAndPruneOutsideAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	validRoot := t.TempDir()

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

	// Add root
	rec := doReq(http.MethodPost, "/api/config/roots/add", map[string]any{"path": validRoot})
	if rec.Code != http.StatusOK {
		t.Fatalf("add root failed: %d %s", rec.Code, rec.Body.String())
	}

	// Add exclude name
	rec = doReq(http.MethodPost, "/api/config/excludes", map[string]any{"action": "add_name", "value": ".gemini"})
	if rec.Code != http.StatusOK {
		t.Fatalf("add exclude failed: %d %s", rec.Code, rec.Body.String())
	}

	// Update settings
	rec = doReq(http.MethodPatch, "/api/config/settings", map[string]any{"jobs": 6, "max_depth": 8, "fast": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("update settings failed: %d %s", rec.Code, rec.Body.String())
	}

	// GET /api/config reflects changes & detects outside-root repos (/work/a, /work/b)
	rec = doReq(http.MethodGet, "/api/config", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get config failed: %d %s", rec.Code, rec.Body.String())
	}
	var snap service.ConfigSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Jobs != 6 || snap.MaxDepth != 8 || !snap.Fast {
		t.Fatalf("settings not persisted: %+v", snap)
	}
	if len(snap.OutsideRootRepos) != 2 {
		t.Fatalf("expected 2 outside root repos, got %v", snap.OutsideRootRepos)
	}

	// Prune outside root repos
	rec = doReq(http.MethodPost, "/api/state/prune-outside", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("prune outside failed: %d %s", rec.Code, rec.Body.String())
	}

	// Remove root
	rec = doReq(http.MethodPost, "/api/config/roots/remove", map[string]any{"path": validRoot})
	if rec.Code != http.StatusOK {
		t.Fatalf("remove root failed: %d %s", rec.Code, rec.Body.String())
	}
}
