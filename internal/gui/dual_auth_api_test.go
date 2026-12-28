package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func TestDualAuthAndSSHKeyEndpoints(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}

	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "demo_dual")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "init", "-b", "main")
	runGitCmd(t, repoDir, "config", "user.name", "tester")
	runGitCmd(t, repoDir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", "-A")
	runGitCmd(t, repoDir, "commit", "-m", "init")
	runGitCmd(t, repoDir, "remote", "add", "origin", "git@github.com:alice/igit.git")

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

	// 1. 初始化受保护保险库并配置 GitHub PAT（默认 auto）
	rec := doReq(http.MethodPost, "/api/vault/init", map[string]any{
		"protected":         true,
		"password":          "secret-1234",
		"auto_lock_minutes": 15,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("vault init failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodPost, "/api/providers/save", map[string]any{
		"id":            "github",
		"name":          "GitHub",
		"type":          "github",
		"base_url":      "https://github.com",
		"username":      "alice",
		"token":         "ghp_test_token",
		"git_auth_mode": "auto",
		"auto_verify":   false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("provider save failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. 查看 repo detail：应准确报告 protocol=ssh, effective_protocol=ssh, token_source=provider, can_switch_to_https=true
	getOrigin := func() remoteStatusDTO {
		t.Helper()
		r := doReq(http.MethodGet, "/api/repo/detail?id="+url.QueryEscape(repoID), nil)
		if r.Code != http.StatusOK {
			t.Fatalf("detail failed: %d %s", r.Code, r.Body.String())
		}
		var det repoDetailDTO
		if err := json.Unmarshal(r.Body.Bytes(), &det); err != nil {
			t.Fatal(err)
		}
		if len(det.Remotes) != 1 {
			t.Fatalf("expected 1 remote, got %d", len(det.Remotes))
		}
		return det.Remotes[0]
	}

	rm := getOrigin()
	if rm.Protocol != "ssh" || rm.EffectiveProtocol != "ssh" || rm.TokenSource != "provider" || !rm.CanSwitchToHTTPS || rm.AltHTTPSURL != "https://github.com/alice/igit.git" {
		t.Fatalf("unexpected initial remote status: %+v", rm)
	}

	// 3. 方式A（单仓远端级）切为 pat -> protocol 仍为 ssh，effective_protocol 变为 https
	rec = doReq(http.MethodPost, "/api/gitops/remote/auth-mode", map[string]any{
		"repo_id": repoID,
		"remote":  "origin",
		"mode":    "pat",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("remote auth-mode failed: %d %s", rec.Code, rec.Body.String())
	}
	rm = getOrigin()
	if rm.Protocol != "ssh" || rm.EffectiveProtocol != "https" || rm.RemoteAuthMode != "pat" {
		t.Fatalf("expected SSH->PAT effective status, got %+v", rm)
	}

	// 4. SSH 密钥 API：保存至会话 & 保险库、锁定触发 423、删除与清空会话
	rec = doReq(http.MethodPost, "/api/ssh-keys/save", map[string]any{
		"key_id":     "/tmp/demo_ed25519",
		"host":       "github.com",
		"passphrase": "my-ssh-pass",
		"persist":    "vault",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("ssh key save vault failed: %d %s", rec.Code, rec.Body.String())
	}
	rm = getOrigin()
	if rm.SSHState != "session" {
		t.Fatalf("expected ssh_state=session right after saving to vault, got %+v", rm)
	}

	// 锁定保险库后，往保险库写 SSH 口令应返回 423 Locked
	_ = doReq(http.MethodPost, "/api/vault/lock", map[string]any{})
	rec = doReq(http.MethodPost, "/api/ssh-keys/save", map[string]any{
		"key_id":     "/tmp/demo_ed25519_2",
		"host":       "github.com",
		"passphrase": "another-pass",
		"persist":    "vault",
	})
	if rec.Code != http.StatusLocked {
		t.Fatalf("expected 423 Locked when saving ssh passphrase to locked vault, got %d %s", rec.Code, rec.Body.String())
	}

	// 删除 SSH 密钥条目
	rec = doReq(http.MethodPost, "/api/ssh-keys/delete", map[string]any{
		"key_id": "/tmp/demo_ed25519",
		"scope":  "all",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("ssh key delete failed: %d %s", rec.Code, rec.Body.String())
	}

	// 5. 方式B：将远端 URL 持久化切换为 HTTPS
	rec = doReq(http.MethodPost, "/api/gitops/remote/switch-protocol", map[string]any{
		"repo_id":  repoID,
		"remote":   "origin",
		"protocol": "https",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("switch-protocol failed: %d %s", rec.Code, rec.Body.String())
	}
	rm = getOrigin()
	if !rm.IsHTTPS || rm.Protocol != "https" || rm.FetchURL != "https://github.com/alice/igit.git" {
		t.Fatalf("expected remote switched to HTTPS, got %+v", rm)
	}
}
