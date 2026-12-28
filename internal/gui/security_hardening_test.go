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
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func TestSecurityHardeningHTTPHeadersOriginPreflightAndQueryToken(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 1. 静态根路径与 API 均包含完整安全响应头
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	for hdr, wantSub := range map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": "frame-ancestors 'none'",
	} {
		if got := rec.Header().Get(hdr); !strings.Contains(got, wantSub) {
			t.Fatalf("missing/weak header %s=%q (want %q)", hdr, got, wantSub)
		}
	}

	// 2. DNS Rebinding 伪造 Host 在根路径与 API 均返回 403
	for _, target := range []string{"http://evil.example:8080/", "http://evil.example:8080/api/workspace"} {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Header.Set(tokenHeaderName, srv.Token())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on foreign host for %s, got %d", target, w.Code)
		}
	}

	// 3. OPTIONS 预检请求一律 403
	req = httptest.NewRequest(http.MethodOptions, "http://127.0.0.1:8080/api/workspace", nil)
	req.Header.Set(tokenHeaderName, srv.Token())
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on OPTIONS preflight, got %d", rec.Code)
	}

	// 4. Sec-Fetch-Site: cross-site / same-site 一律 403
	for _, sfs := range []string{"cross-site", "same-site"} {
		req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/workspace", nil)
		req.Header.Set(tokenHeaderName, srv.Token())
		req.Header.Set("Sec-Fetch-Site", sfs)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 on Sec-Fetch-Site=%s, got %d", sfs, rec.Code)
		}
	}

	// 5. 同机异端口 Origin (http://127.0.0.1:3000 -> Host 127.0.0.1:8080) 必须拒绝 403
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/workspace", nil)
	req.Header.Set(tokenHeaderName, srv.Token())
	req.Header.Set("Origin", "http://127.0.0.1:3000")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-port localhost Origin, got %d", rec.Code)
	}

	// 6. API 路由禁用 ?token= 查询参数（必须 401）
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/workspace?token="+srv.Token(), nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when passing ?token= on API route, got %d", rec.Code)
	}

	// 7. 同源 Origin + 请求头令牌正常放行 200
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/workspace", nil)
	req.Header.Set(tokenHeaderName, srv.Token())
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid same-origin request, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSecurityHardeningSettingsRCEAndURLRedaction(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	doPatch := func(payload map[string]any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(payload)
		req := httptest.NewRequest(http.MethodPatch, "http://127.0.0.1:8080/api/config/settings", &buf)
		req.Header.Set(tokenHeaderName, srv.Token())
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. 全部恶意执行面参数必须被拒绝 (400)
	badPatches := []map[string]any{
		{"git_exe": "/bin/sh"},
		{"git_exe": `\\evil.example\share\git.exe`},
		{"git_exe": "../bin/git"},
		{"tig_exe": "cmd.exe"},
		{"tig_exe": `\\evil.example\share\tig.exe`},
		{"term_cmd": "sh -c 'id'"},
		{"term_cmd": "wt.exe -d \"{dir}\" {cmd}; whoami"},
		{"term_cmd": "cmd.exe /c calc.exe"},
		{"export_dir": `\\evil.example\share\exports`},
	}
	for _, p := range badPatches {
		rec := doPatch(p)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for malicious settings patch %v, got %d body=%s", p, rec.Code, rec.Body.String())
		}
	}

	// 2. 合法终端模板应放行 (200)
	if rec := doPatch(map[string]any{"term_cmd": `wt.exe -d "{dir}" {cmd}`}); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for safe term_cmd, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. UNC 扫描根目录被拒 (400)
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(map[string]any{"path": `\\evil.example\share\repos`})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/config/roots/add", &buf)
	req.Header.Set(tokenHeaderName, srv.Token())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for UNC scan root, got %d", rec.Code)
	}

	// 4. OpenBrowser 与 OpenDirInExplorer 拒绝危险协议与非法路径
	for _, badURL := range []string{"file:///etc/passwd", "javascript:alert(1)", "ms-msdt:/id", "http://127.0.0.1:8080/\r\nX"} {
		if err := OpenBrowser(badURL); err == nil {
			t.Fatalf("OpenBrowser must reject %q", badURL)
		}
	}
	for _, badDir := range []string{`\\evil.example\share`, "-rf", filepath.Join(t.TempDir(), "nonexistent")} {
		if err := OpenDirInExplorer(badDir); err == nil {
			t.Fatalf("OpenDirInExplorer must reject %q", badDir)
		}
	}
}

func TestRepoDetailStripsEmbeddedRemotePassword(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git not available")
	}
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "repo")
	_ = os.MkdirAll(repoDir, 0o755)
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	run("init", "-b", "main")
	run("remote", "add", "origin", "https://alice:super-secret-pass@example.com/alice/repo.git")

	home := filepath.Join(tmp, "home")
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	_ = config.Save(cfgPath, cfg)
	st, _ := state.Load(stPath)
	recRepo := gitinfo.Inspect(repoDir, gitinfo.KindRepo, "", false)
	st.Repos = []*state.Repo{recRepo}
	_ = st.Save()

	svc := service.New(home, cfgPath, stPath, cfg, st)
	srv, err := New(svc)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/repo/detail?id="+recRepo.ID, nil)
	req.Header.Set(tokenHeaderName, srv.Token())
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail failed: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-pass") {
		t.Fatalf("GET /api/repo/detail leaked embedded remote password: %s", rec.Body.String())
	}
}
