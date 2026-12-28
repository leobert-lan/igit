package gui

import (
	"bytes"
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
	"github.com/leobert-lan/igit/internal/provider"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func doAuthedJSON(t *testing.T, handler http.Handler, tok, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, &buf)
	req.Host = "127.0.0.1"
	req.Header.Set("Origin", "http://127.0.0.1")
	req.Header.Set("X-IGIT-Token", tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestGUIVaultProvidersShareAndAssets(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git binary not available")
	}

	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	repoDir := filepath.Join(tmp, "gui_share_repo")
	bareDir := filepath.Join(tmp, "gui_gitea.git")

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
	runGit(repoDir, "config", "user.name", "GUITester")
	runGit(repoDir, "config", "user.email", "gui@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "app.go"), []byte("package app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "add", "app.go")
	runGit(repoDir, "commit", "-m", "initial")

	giteaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.2"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user":
			if r.Header.Get("Authorization") != "token secret_gui_pat" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/orgs":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"username": "software"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/software/gui_share_repo":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orgs/software":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orgs/software/repos":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      "gui_share_repo",
				"clone_url": bareDir,
				"html_url":  "http://gitea.example.local:3000/software/gui_share_repo",
				"owner":     map[string]any{"username": "software"},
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
		ID:     "gui-repo-1",
		Name:   "gui_share_repo",
		Path:   repoDir,
		Kind:   "repo",
		Branch: "main",
		Group:  "software",
		Note:   "GUI 分享测试",
	}
	st.Repos = []*state.Repo{repo}
	_ = st.Save()

	svc := service.New(home, cfgPath, stPath, cfg, st)
	srv, err := New(svc)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	tok := srv.Token()

	// 1. 验证新增的前端静态资源已内嵌且可访问
	for _, asset := range []string{"/components/vault_modal.js", "/components/share_modal.js"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+asset, nil)
		req.Host = "127.0.0.1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("expected embedded asset %s HTTP 200, got %d", asset, rec.Code)
		}
	}

	// 2. 初始化受保护保险库
	rec := doAuthedJSON(t, h, tok, http.MethodPost, "/api/vault/init", map[string]any{
		"protected": true, "password": "gui-pass-99", "auto_lock_minutes": 15,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("vault init failed: %d %s", rec.Code, rec.Body.String())
	}

	// 3. 保存 Gitea 目标并验证
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/providers/save", map[string]any{
		"id":            "gitea",
		"name":          "Private Gitea",
		"type":          "gitea",
		"base_url":      giteaSrv.URL,
		"default_owner": "software",
		"token":         "secret_gui_pat",
		"auto_verify":   true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("provider save failed: %d %s", rec.Code, rec.Body.String())
	}

	// 确认 /api/providers 绝不回传明文 Token
	rec = doAuthedJSON(t, h, tok, http.MethodGet, "/api/providers", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "secret_gui_pat") {
		t.Fatalf("providers API unexpected or leaked secret: %d %s", rec.Code, rec.Body.String())
	}

	// 4. 锁定保险库后测试目标应返回 HTTP 423 Locked + code: vault_locked
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/vault/lock", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("vault lock failed: %d", rec.Code)
	}
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/providers/test", map[string]any{"id": "gitea"})
	if rec.Code != http.StatusLocked || !strings.Contains(rec.Body.String(), `"vault_locked"`) {
		t.Fatalf("expected HTTP 423 vault_locked, got %d %s", rec.Code, rec.Body.String())
	}

	// 5. 解锁并执行 Share Prepare + Execute（附带 syncer-meta）
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/vault/unlock", map[string]any{"password": "gui-pass-99"})
	if rec.Code != http.StatusOK {
		t.Fatalf("vault unlock failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/share/prepare", map[string]any{
		"repo_id": repo.ID, "profile_id": "gitea",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"suggested_name":"gui_share_repo"`) {
		t.Fatalf("share prepare unexpected: %d %s", rec.Code, rec.Body.String())
	}

	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/share/execute", map[string]any{
		"repo_id":             repo.ID,
		"profile_id":          "gitea",
		"owner":               "software",
		"repo_name":           "gui_share_repo",
		"description":         "GUI 分享测试",
		"private":             true,
		"remote_name":         "gitea",
		"push_mode":           "current",
		"group":               "software",
		"include_syncer_meta": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("share execute failed: %d %s", rec.Code, rec.Body.String())
	}
	var shareRes service.ShareResult
	if err := json.Unmarshal(rec.Body.Bytes(), &shareRes); err != nil {
		t.Fatal(err)
	}
	if !shareRes.RepoCreated || !shareRes.Pushed || !shareRes.SyncerMetaPushed {
		t.Fatalf("unexpected share result: %+v", shareRes)
	}

	// 校验远端裸仓 syncer-meta 可解密
	if env, err := provider.ReadSyncerMetaFromRef(t.Context(), bareDir, "", "refs/heads/"+provider.SyncerMetaBranchName, ""); err != nil || env.Project != "gui_share_repo" {
		t.Fatalf("remote syncer-meta check failed: %+v (%v)", env, err)
	}

	// 6. 关闭保护模式 API 测试
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/vault/protection", map[string]any{
		"protected": false, "password": "gui-pass-99",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"protected":false`) {
		t.Fatalf("disable protection failed: %d %s", rec.Code, rec.Body.String())
	}

	// 7. Gitea 账号密码签发 PAT API（含 2FA OTP 响应码校验）
	mintSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/gitea/api/v1/users/alice/tokens":
			if r.Header.Get("X-Gitea-OTP") == "" {
				w.Header().Set("X-Gitea-OTP", "required")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"two-factor otp required"}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "igit-gui", "sha1": "gui_minted_pat"})
		case r.Method == http.MethodGet && r.URL.Path == "/gitea/api/v1/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/gitea/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.6"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mintSrv.Close()

	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/providers/gitea/mint-token", map[string]any{
		"id": "gitea-mint", "base_url": mintSrv.URL + "/gitea", "username": "alice", "password": "pw",
	})
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), `"gitea_otp_required"`) {
		t.Fatalf("expected gitea_otp_required 401, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, tok, http.MethodPost, "/api/providers/gitea/mint-token", map[string]any{
		"id": "gitea-mint", "base_url": mintSrv.URL + "/gitea", "username": "alice", "password": "pw", "otp": "654321",
	})
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "gui_minted_pat") {
		t.Fatalf("mint-token failed or leaked raw token: %d %s", rec.Code, rec.Body.String())
	}
}
