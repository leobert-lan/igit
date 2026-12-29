package gui

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func newPreviewTestServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "demo-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeRepoFile := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeRepoFile("docs/arch.png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4})
	writeRepoFile("docs/logo.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	writeRepoFile("docs/manual.pdf", []byte("%PDF-1.4\n%demo\n"))
	writeRepoFile("web/index.html", []byte("<html><script>alert(1)</script></html>"))
	writeRepoFile("web/app.js", []byte("alert(1)"))
	writeRepoFile(".git/config", []byte("[core]\n"))
	writeRepoFile("a/b/c/d/nested.txt", []byte("deep"))

	home := filepath.Join(tmp, "home")
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(stPath)
	if err != nil {
		t.Fatal(err)
	}
	repoID := "demo-repo-1"
	st.Repos = []*state.Repo{
		{ID: repoID, Path: repoDir, Name: "demo-repo", Branch: "main"},
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	svc := service.New(home, cfgPath, stPath, cfg, st)
	srv, err := New(svc)
	if err != nil {
		t.Fatal(err)
	}
	return srv, repoID, repoDir
}

func TestRepoRawMediaSecurityHeadersAllowlistAndRange(t *testing.T) {
	srv, repoID, _ := newPreviewTestServer(t)
	h := srv.Handler()

	doRaw := func(path string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/repo/raw?id="+repoID+"&path="+path, nil)
		req.Header.Set(tokenHeaderName, srv.Token())
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. PNG 正常流式返回 + 严格防嗅探与禁嵌帧头
	rec := doRaw("docs/arch.png", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("png raw failed: %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("unexpected png Content-Type: %q", ct)
	}
	if xfo := rec.Header().Get("X-Frame-Options"); xfo != "DENY" {
		t.Fatalf("expected X-Frame-Options=DENY for png, got %q", xfo)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("unexpected png CSP: %q", csp)
	}

	// 2. Range 分片请求返回 206（音视频拖动/PDF 流式加载基础）
	recRange := doRaw("docs/arch.png", map[string]string{"Range": "bytes=0-3"})
	if recRange.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", recRange.Code)
	}
	if !bytes.Equal(recRange.Body.Bytes(), []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("unexpected range body: %v", recRange.Body.Bytes())
	}

	// 3. SVG 必须叠加 sandbox CSP 与 DENY 防止脚本执行
	recSvg := doRaw("docs/logo.svg", nil)
	if recSvg.Code != http.StatusOK {
		t.Fatalf("svg raw failed: %d", recSvg.Code)
	}
	if ct := recSvg.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Fatalf("unexpected svg Content-Type: %q", ct)
	}
	svgCSP := recSvg.Header().Get("Content-Security-Policy")
	if !strings.Contains(svgCSP, "sandbox") || !strings.Contains(svgCSP, "frame-ancestors 'none'") {
		t.Fatalf("svg must carry sandbox CSP, got %q", svgCSP)
	}

	// 4. PDF 仅允许同源嵌帧且禁用脚本
	recPdf := doRaw("docs/manual.pdf", nil)
	if recPdf.Code != http.StatusOK {
		t.Fatalf("pdf raw failed: %d", recPdf.Code)
	}
	if ct := recPdf.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("unexpected pdf Content-Type: %q", ct)
	}
	if xfo := recPdf.Header().Get("X-Frame-Options"); xfo != "SAMEORIGIN" {
		t.Fatalf("expected SAMEORIGIN for pdf, got %q", xfo)
	}
	pdfCSP := recPdf.Header().Get("Content-Security-Policy")
	if !strings.Contains(pdfCSP, "frame-ancestors 'self'") || !strings.Contains(pdfCSP, "script-src 'none'") {
		t.Fatalf("unexpected pdf CSP: %q", pdfCSP)
	}

	// 5. HTML / JS 等可执行类型与非白名单必须被拒绝 (415)
	for _, blocked := range []string{"web/index.html", "web/app.js", "a/b/c/d/nested.txt", ".git/config"} {
		r := doRaw(blocked, nil)
		if r.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("expected 415 for %s, got %d", blocked, r.Code)
		}
	}

	// 6. 路径穿越即使后缀在白名单内也必须拒绝 (400)
	recTrav := doRaw("../outside.png", nil)
	if recTrav.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal png, got %d", recTrav.Code)
	}

	// 7. 未鉴权请求必须返回 401
	unauthReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/repo/raw?id="+repoID+"&path=docs/arch.png", nil)
	unauthRec := httptest.NewRecorder()
	h.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", unauthRec.Code)
	}
}

func TestRepoLazyTreeAndRevealValidationAPI(t *testing.T) {
	srv, repoID, _ := newPreviewTestServer(t)
	h := srv.Handler()

	// Lazy tree 读取深层目录
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/repo/tree?id="+repoID+"&dir=a/b/c", nil)
	req.Header.Set(tokenHeaderName, srv.Token())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("repo tree failed: %d %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Nodes []struct {
			Path    string `json:"path"`
			HasMore bool   `json:"has_more"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Nodes) != 1 || res.Nodes[0].Path != "a/b/c/d" || !res.Nodes[0].HasMore {
		t.Fatalf("unexpected lazy tree response: %+v", res)
	}

	// 拒绝 .git 与路径穿越
	for _, badDir := range []string{".git", "../"} {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/repo/tree?id="+repoID+"&dir="+badDir, nil)
		r.Header.Set(tokenHeaderName, srv.Token())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on bad dir %q, got %d", badDir, w.Code)
		}
	}

	// Reveal API 拒绝路径穿越与 .git 内部文件（不触发真实系统资源管理器）
	for _, badPath := range []string{"../evil.exe", ".git/config", "docs/missing.png"} {
		body, _ := json.Marshal(map[string]string{"repo_id": repoID, "path": badPath})
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/api/repo/reveal", bytes.NewReader(body))
		r.Header.Set(tokenHeaderName, srv.Token())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 on bad reveal path %q, got %d body=%s", badPath, w.Code, w.Body.String())
		}
	}

	// ValidateLocalFilePath 拒绝 UNC 与非法路径
	for _, badFile := range []string{`\\evil.example\share\a.png`, "-select", "bad\x00file", filepath.Join(t.TempDir(), "none.txt")} {
		if _, err := ValidateLocalFilePath(badFile); err == nil {
			t.Fatalf("ValidateLocalFilePath must reject %q", badFile)
		}
	}
}
