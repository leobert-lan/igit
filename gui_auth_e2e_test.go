package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/gitinfo"
	"github.com/leobert-lan/igit/internal/gui"
	"github.com/leobert-lan/igit/internal/service"
	"github.com/leobert-lan/igit/internal/state"
)

func TestHandleAskPassModes(t *testing.T) {
	// 1. probe 模式：不回传凭据，输出结构化提示到 stderr 并返回非零
	t.Setenv("IGIT_ASKPASS_MODE", "probe")
	origStderr := os.Stderr
	rErr, wErr, _ := os.Pipe()
	os.Stderr = wErr
	code := handleAskPass([]string{"Enter passphrase for key '/tmp/id_ed25519':"})
	wErr.Close()
	os.Stderr = origStderr
	errBytes, _ := io.ReadAll(rErr)
	if code == 0 {
		t.Fatalf("expected non-zero exit code in probe mode")
	}
	if !strings.Contains(string(errBytes), "[IGIT_ASKPASS_PROMPT]Enter passphrase for key '/tmp/id_ed25519':") {
		t.Fatalf("unexpected probe stderr: %q", string(errBytes))
	}

	// 2. reply 模式：SSH passphrase
	t.Setenv("IGIT_ASKPASS_MODE", "reply")
	t.Setenv("IGIT_SSH_PASSPHRASE", "ssh-secret-42")
	origStdout := os.Stdout
	rOut, wOut, _ := os.Pipe()
	os.Stdout = wOut
	code = handleAskPass([]string{"Enter passphrase for key '/tmp/id_ed25519':"})
	wOut.Close()
	os.Stdout = origStdout
	outBytes, _ := io.ReadAll(rOut)
	if code != 0 || string(outBytes) != "ssh-secret-42" {
		t.Fatalf("expected ssh passphrase output, code=%d out=%q", code, string(outBytes))
	}
}

// TestGUIEndToEndPushAuthChallengeAndEncryptedSave 使用真实的 git-http-backend（Basic Auth）
// 与真实编译的 igit 二进制（作为 GIT_ASKPASS）端到端验证：
// 1) 无凭据推送返回 401 auth_required；
// 2) 错误凭据重试失败且不落盘、不泄漏密码；
// 3) 正确凭据重试真正推送到远端并加密保存，后续免密推送直接成功。
func TestGUIEndToEndPushAuthChallengeAndEncryptedSave(t *testing.T) {
	gitExe := gitinfo.ResolveGit("")
	if gitExe == "" {
		t.Skip("git not available")
	}
	execPathOut, err := exec.Command(gitExe, "--exec-path").Output()
	if err != nil {
		t.Skipf("git --exec-path failed: %v", err)
	}
	httpBackend := filepath.Join(strings.TrimSpace(string(execPathOut)), "git-http-backend")
	if runtime.GOOS == "windows" {
		httpBackend += ".exe"
	}
	if _, err := os.Stat(httpBackend); err != nil {
		t.Skipf("git-http-backend not available at %s", httpBackend)
	}

	tmp := t.TempDir()

	// 编译真实的 igit 可执行文件，作为 GIT_ASKPASS 与测试对象一致
	binName := "igit-test-bin"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	igitBin := filepath.Join(tmp, binName)
	buildCmd := exec.Command("go", "build", "-o", igitBin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build igit failed: %v\n%s", err, string(out))
	}

	// 初始化带 http.receivepack=true 的 bare 仓库并挂到 Basic Auth git-http-backend
	bareRoot := filepath.Join(tmp, "srv")
	bareDir := filepath.Join(bareRoot, "demo.git")
	if err := os.MkdirAll(bareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		c := exec.Command(gitExe, append([]string{"-C", dir}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGit(bareDir, "init", "--bare", "-b", "main")
	runGit(bareDir, "config", "http.receivepack", "true")

	const wantUser = "alice"
	const wantPass = "pat_secret_987654"

	gitHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != wantUser || p != wantPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="TestGit"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		h := &cgi.Handler{
			Path: httpBackend,
			Dir:  bareRoot,
			Env: []string{
				"GIT_PROJECT_ROOT=" + bareRoot,
				"GIT_HTTP_EXPORT_ALL=1",
				"REMOTE_USER=" + u,
			},
		}
		h.ServeHTTP(w, r)
	}))
	defer gitHTTP.Close()

	// 初始化本地工作仓库，远端指向 Basic Auth HTTP 地址（故意带入一个旧用户名以同时测试用户名覆盖）
	repoDir := filepath.Join(tmp, "demo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "init", "-b", "main")
	runGit(repoDir, "config", "user.name", "tester")
	runGit(repoDir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "add", "-A")
	runGit(repoDir, "commit", "-m", "initial")
	remoteURL := strings.Replace(gitHTTP.URL, "http://", "http://wronguser@", 1) + "/demo.git"
	runGit(repoDir, "remote", "add", "origin", remoteURL)

	// 1. 直接验证 gitinfo.GitPushCaptured 使用真实编译的 igit 二进制作为 GIT_ASKPASS
	_, err = gitinfo.GitPushCaptured(repoDir, gitExe, "origin", "main", []string{"-u"}, gitinfo.GitAuthContext{
		User:       "wronguser",
		Token:      "bad-secret-pwd",
		RemoteURL:  remoteURL,
		AskPassExe: igitBin,
	})
	if err == nil {
		t.Fatal("expected wrong password push to fail")
	}
	if strings.Contains(err.Error(), "bad-secret-pwd") {
		t.Fatalf("wrong password leaked in error message: %v", err)
	}
	if info, ok := gitinfo.ClassifyGitAuthError(err.Error(), true); !ok || info.Kind != gitinfo.AuthFailureHTTPS {
		t.Fatalf("expected AuthFailureHTTPS, got ok=%v info=%+v err=%v", ok, info, err)
	}

	// 正确凭据（并且覆盖 URL 中的旧用户名 wronguser -> alice）应该真实推送成功
	if _, err := gitinfo.GitPushCaptured(repoDir, gitExe, "origin", "main", []string{"-u"}, gitinfo.GitAuthContext{
		User:       wantUser,
		Token:      wantPass,
		RemoteURL:  remoteURL,
		AskPassExe: igitBin,
	}); err != nil {
		t.Fatalf("expected push with valid askpass credentials to succeed, got: %v", err)
	}

	// 2. 启动真正的 igit gui 子进程做全链路 HTTP API 测试（此时 os.Executable() 就是 igit 本身！）
	home := filepath.Join(tmp, "igit_home")
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	_ = config.Save(cfgPath, cfg)
	st, _ := state.Load(stPath)
	inspected := gitinfo.Inspect(repoDir, gitinfo.KindRepo, gitExe, true)
	st.Repos = []*state.Repo{inspected}
	_ = st.Save()

	// 本地再加一个新提交准备测试 GUI 推送流程
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "add", "-A")
	runGit(repoDir, "commit", "-m", "v2")

	// 重置 remote URL 去掉用户名，模拟常规无用户名无令牌的仓库
	cleanURL := gitHTTP.URL + "/demo.git"
	runGit(repoDir, "remote", "set-url", "origin", cleanURL)

	// 直接起真实 igit gui 进程
	guiCmd := exec.Command(igitBin, "--home", home, "gui", "--port", "0", "--no-open")
	stdoutPipe, err := guiCmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := guiCmd.Start(); err != nil {
		t.Fatalf("start igit gui failed: %v", err)
	}
	defer func() {
		_ = guiCmd.Process.Kill()
		_ = guiCmd.Wait()
	}()

	// 读取控制台输出中的可打开链接（含地址与 session token）
	buf := make([]byte, 4096)
	var outStr string
	for !strings.Contains(outStr, "打开链接:") {
		n, rerr := stdoutPipe.Read(buf)
		if n > 0 {
			outStr += string(buf[:n])
		}
		if rerr != nil {
			t.Fatalf("failed to read gui URL from output %q: %v", outStr, rerr)
		}
	}
	var entryURL string
	for _, line := range strings.Split(outStr, "\n") {
		if idx := strings.Index(line, "http://"); idx >= 0 && strings.Contains(line, "token=") {
			entryURL = strings.TrimSpace(line[idx:])
			break
		}
	}
	if entryURL == "" {
		t.Fatalf("could not parse entry URL from %q", outStr)
	}

	// 从 entryURL 提取 baseURL 和 token
	parts := strings.SplitN(entryURL, "/?token=", 2)
	if len(parts) != 2 {
		t.Fatalf("unexpected entry URL: %s", entryURL)
	}
	baseURL := parts[0]
	sessToken := strings.SplitN(parts[1], "&", 2)[0]

	postJSON := func(path string, body any) (int, []byte) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-IGIT-Token", sessToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s failed: %v", path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// Step A: 无凭据推送 -> 401 auth_required
	status, raw := postJSON("/api/gitops/push", map[string]any{
		"repo_id": inspected.ID,
		"remotes": []string{"origin"},
	})
	if status != http.StatusUnauthorized || !strings.Contains(string(raw), `"auth_required"`) {
		t.Fatalf("step A expected 401 auth_required, got %d %s", status, string(raw))
	}

	// Step B: 错误密码重试（带 save_scope=repo）-> 仍返回 401，且绝不保存错误令牌
	status, raw = postJSON("/api/gitops/push", map[string]any{
		"repo_id": inspected.ID,
		"remotes": []string{"origin"},
		"auth": map[string]any{
			"remote":     "origin",
			"user":       wantUser,
			"token":      "wrong_secret_xyz",
			"save_scope": "repo",
			"save_user":  true,
		},
	})
	if status != http.StatusUnauthorized || !strings.Contains(string(raw), `"auth_required"`) {
		t.Fatalf("step B expected 401 auth_required, got %d %s", status, string(raw))
	}
	if strings.Contains(string(raw), "wrong_secret_xyz") {
		t.Fatalf("step B leaked secret in HTTP response: %s", string(raw))
	}
	reloadedCfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if tok := reloadedCfg.GetRepoToken(inspected.ID, "origin"); tok != "" {
		t.Fatalf("wrong token must not be persisted, got %q", tok)
	}

	// Step C: 正确凭据重试 + 保存 -> 200 成功，且自动加密保存令牌与用户名
	status, raw = postJSON("/api/gitops/push", map[string]any{
		"repo_id": inspected.ID,
		"remotes": []string{"origin"},
		"auth": map[string]any{
			"remote":     "origin",
			"user":       wantUser,
			"token":      wantPass,
			"save_scope": "repo",
			"save_user":  true,
		},
	})
	if status != http.StatusOK {
		t.Fatalf("step C expected 200 push success, got %d %s", status, string(raw))
	}
	reloadedCfg, err = config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if tok := reloadedCfg.GetRepoToken(inspected.ID, "origin"); tok != wantPass {
		t.Fatalf("expected verified token persisted, got %q", tok)
	}

	// Step D: 再做一次新提交，不传 auth 直接 push -> 自动复用加密令牌免密成功
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello v3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(repoDir, "add", "-A")
	runGit(repoDir, "commit", "-m", "v3")
	status, raw = postJSON("/api/gitops/push", map[string]any{
		"repo_id": inspected.ID,
		"remotes": []string{"origin"},
	})
	if status != http.StatusOK {
		t.Fatalf("step D expected 200 auto-auth push, got %d %s", status, string(raw))
	}

	// 确认 bare 远端确实收到了 v3 提交
	logOut, err := exec.Command(gitExe, "-C", bareDir, "log", "-1", "--format=%s", "main").Output()
	if err != nil || strings.TrimSpace(string(logOut)) != "v3" {
		t.Fatalf("expected bare repo HEAD to be v3, got %q err=%v", string(logOut), err)
	}

	// 防止未使用的 gui/service import 告警（保持验证编译一致）
	_ = gui.New
	_ = service.New
}
