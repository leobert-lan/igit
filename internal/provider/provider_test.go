package provider

import (
	"context"
	"encoding/base64"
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
)

func TestGitHubDriverFlow(t *testing.T) {
	var createdPath string
	var createdBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghp_ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			w.Header().Set("X-OAuth-Scopes", "repo, read:org")
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice", "name": "Alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/user/orgs":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"login": "my-org"}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/alice/demo":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && (r.URL.Path == "/user/repos" || r.URL.Path == "/orgs/my-org/repos"):
			createdPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&createdBody)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      createdBody["name"],
				"clone_url": "https://github.com/my-org/demo.git",
				"ssh_url":   "git@github.com:my-org/demo.git",
				"html_url":  "https://github.com/my-org/demo",
				"owner":     map[string]any{"login": "my-org"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := &GitHubDriver{}
	prof := config.ProviderProfile{Type: config.ProviderGitHub, BaseURL: srv.URL}

	vr, err := drv.Verify(context.Background(), prof, "ghp_ok")
	if err != nil || !vr.OK || vr.Username != "alice" || len(vr.Scopes) != 2 {
		t.Fatalf("Verify unexpected: %+v, %v", vr, err)
	}
	owners, err := drv.ListOwners(context.Background(), prof, "ghp_ok")
	if err != nil || len(owners) < 2 {
		t.Fatalf("ListOwners unexpected: %+v, %v", owners, err)
	}
	chk, err := drv.CheckRepo(context.Background(), prof, "ghp_ok", CreateRepoRequest{Owner: "alice", Name: "demo"})
	if err != nil || chk.Exists {
		t.Fatalf("CheckRepo unexpected: %+v, %v", chk, err)
	}
	created, err := drv.CreateRepo(context.Background(), prof, "ghp_ok", CreateRepoRequest{
		Owner: "my-org", Name: "demo", Description: "hello", Private: true,
	})
	if err != nil || createdPath != "/orgs/my-org/repos" || created.Owner != "my-org" {
		t.Fatalf("CreateRepo unexpected: path=%s created=%+v err=%v", createdPath, created, err)
	}
	if createdBody["private"] != true || createdBody["auto_init"] != false {
		t.Fatalf("expected private=true, auto_init=false, got %+v", createdBody)
	}
}

func TestGiteeDriverFlow(t *testing.T) {
	var createdPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v5/user":
			if r.URL.Query().Get("access_token") != "gt_ok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice_cn", "name": "Leo"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v5/repos/alice_cn/app":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v5/user/repos":
			createdPath = r.URL.Path
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path":     "app",
				"name":     "app",
				"html_url": "https://gitee.com/alice_cn/app",
				"ssh_url":  "git@gitee.com:alice_cn/app.git",
				"owner":    map[string]any{"login": "alice_cn"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := &GiteeDriver{}
	prof := config.ProviderProfile{Type: config.ProviderGitee, BaseURL: srv.URL}
	vr, err := drv.Verify(context.Background(), prof, "gt_ok")
	if err != nil || !vr.OK || vr.Username != "alice_cn" {
		t.Fatalf("Verify unexpected: %+v, %v", vr, err)
	}
	created, err := drv.CreateRepo(context.Background(), prof, "gt_ok", CreateRepoRequest{
		Owner: "alice_cn", Name: "app", Private: true,
	})
	if err != nil || createdPath != "/api/v5/user/repos" || created.CloneURL != "https://gitee.com/alice_cn/app.git" {
		t.Fatalf("CreateRepo unexpected: path=%s created=%+v err=%v", createdPath, created, err)
	}
}

func TestGiteaDriverAutoCreatePrivateOrg(t *testing.T) {
	orgCreated := false
	repoCreatedUnderOrg := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user":
			if r.Header.Get("Authorization") != "token gitea_tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "gitea_admin"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orgs/firmware":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orgs":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["username"] == "firmware" && body["visibility"] == "private" {
				orgCreated = true
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orgs/firmware/repos":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["private"] == true && body["auto_init"] == false {
				repoCreatedUnderOrg = true
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      "mcu_ctrl",
				"clone_url": "http://gitea.example.local:3000/firmware/mcu_ctrl.git",
				"owner":     map[string]any{"username": "firmware"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := &GiteaDriver{}
	prof := config.ProviderProfile{Type: config.ProviderGitea, BaseURL: srv.URL}
	vr, err := drv.Verify(context.Background(), prof, "gitea_tok")
	if err != nil || !vr.OK || vr.ServerVersion != "1.22.0" {
		t.Fatalf("Verify unexpected: %+v, %v", vr, err)
	}
	created, err := drv.CreateRepo(context.Background(), prof, "gitea_tok", CreateRepoRequest{
		Owner: "firmware", Name: "mcu_ctrl", Private: true,
	})
	if err != nil || !orgCreated || !repoCreatedUnderOrg || created.Owner != "firmware" {
		t.Fatalf("Gitea CreateRepo unexpected: orgCreated=%v repoCreated=%v created=%+v err=%v", orgCreated, repoCreatedUnderOrg, created, err)
	}
}

func TestAndroidGitDriverProtocolAndHeaders(t *testing.T) {
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:secret123"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/ping":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Android Git Relay Server is running.\n"))
		case "/api/v1/repos/metadata":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"software/demo.git": map[string]any{"group": "software", "targetOrg": "software"},
			})
		case "/api/v1/repos/refs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"software/existing_tool.git": map[string]any{
					"heads": map[string]string{"main": "abc123"},
					"tags":  map[string]string{},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := &AndroidGitDriver{}
	prof := config.ProviderProfile{
		Type:     config.ProviderAndroidGit,
		BaseURL:  srv.URL,
		Username: "admin",
	}

	vr, err := drv.Verify(context.Background(), prof, "secret123")
	if err != nil || !vr.OK || vr.RepoCount != 1 {
		t.Fatalf("Verify unexpected: %+v, %v", vr, err)
	}

	// 检查精确路径命中与跨分组同名仓提示
	chkExact, err := drv.CheckRepo(context.Background(), prof, "secret123", CreateRepoRequest{
		TargetOrg: "software", Name: "existing_tool",
	})
	if err != nil || !chkExact.Exists || chkExact.MatchedBySlug {
		t.Fatalf("expected exact match, got %+v, %v", chkExact, err)
	}
	chkSlug, err := drv.CheckRepo(context.Background(), prof, "secret123", CreateRepoRequest{
		TargetOrg: "algorithm", Name: "existing_tool",
	})
	if err != nil || !chkSlug.Exists || !chkSlug.MatchedBySlug {
		t.Fatalf("expected slug match warning, got %+v, %v", chkSlug, err)
	}

	// 路径编码：无掩码默认原样，配了 namespace 按 __ 拼接，配了 mask 按规则代换
	if p := FormatAndroidRepoPath("", "igit", "software", nil); p != "software/igit.git" {
		t.Fatalf("unexpected simple path: %s", p)
	}
	if p := FormatAndroidRepoPath("acme_rd/firmware/proj", "ctrl", "firmware", map[string]string{"acme": "emca"}); p != "firmware/emca_rd__firmware__proj__ctrl.git" {
		t.Fatalf("unexpected masked namespace path: %s", p)
	}

	// Push git configs + env + redactions 检查
	cfgs, pushEnv, redactions := drv.BuildPushGitConfigs(prof, "secret123", &AndroidMetaHeaders{
		Namespace:   "team/sub",
		Group:       "software",
		TargetOrg:   "software",
		DisplayName: "igit",
		Description: "line1\nline2",
	})
	joined := strings.Join(cfgs, " ")
	for _, must := range []string{
		"Authorization: " + wantAuth,
		"X-Git-Namespace: team/sub",
		"X-Git-Group: software",
		"X-Git-Target-Org: software",
		"X-Git-Display-Name: igit",
		"X-Git-Description: line1 line2",
		"http.version=HTTP/1.1",
		"http.extraHeader=Expect:",
	} {
		if !strings.Contains(joined, must) {
			t.Fatalf("missing expected git config %q in %q", must, joined)
		}
	}
	if len(redactions) == 0 || pushEnv["NO_PROXY"] == "" {
		t.Fatalf("expected Basic Auth redactions and NO_PROXY env, got redactions=%v env=%v", redactions, pushEnv)
	}

	// BuildRemoteURL 绝不能内嵌密码
	cleanURL := drv.BuildRemoteURL(prof, CreateRepoRequest{TargetOrg: "software", Name: "igit"})
	if strings.Contains(cleanURL, "secret123") || !strings.HasSuffix(cleanURL, "/software/igit.git") {
		t.Fatalf("unexpected clean remote URL: %s", cleanURL)
	}
}

func TestSyncerMetaPlumbingEndToEnd(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git binary not available")
	}
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "work")
	bareDir := filepath.Join(tmp, "remote.git")

	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
		return strings.TrimSpace(string(out))
	}

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(bareDir, "init", "--bare")
	runGit(workDir, "init", "-b", "main")
	runGit(workDir, "config", "user.name", "Test")
	runGit(workDir, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(workDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(workDir, "add", "README.md")
	runGit(workDir, "commit", "-m", "init")
	runGit(workDir, "remote", "add", "android", bareDir)

	// 制造一条未提交的脏文件，证明纯 Plumbing 绝不触碰工作区或 HEAD
	if err := os.WriteFile(filepath.Join(workDir, "dirty.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	headBefore := runGit(workDir, "rev-parse", "HEAD")

	env := &SyncerMetadataEnvelope{
		Root:      "personal",
		Group:     "software",
		Subgroups: []string{"tools"},
		Project:   "igit",
	}
	commitHash, err := BuildSyncerMetaCommit(context.Background(), workDir, "", env, "")
	if err != nil || len(commitHash) < 7 {
		t.Fatalf("BuildSyncerMetaCommit failed: hash=%q err=%v", commitHash, err)
	}

	if _, err := PushSyncerMetaBranch(workDir, "", "android", commitHash, gitinfo.GitAuthContext{}); err != nil {
		t.Fatalf("PushSyncerMetaBranch failed: %v", err)
	}

	// 校验工作区、HEAD 与未提交文件完好无损
	if headAfter := runGit(workDir, "rev-parse", "HEAD"); headAfter != headBefore {
		t.Fatalf("HEAD mutated: %s -> %s", headBefore, headAfter)
	}
	if _, err := os.Stat(filepath.Join(workDir, "dirty.txt")); err != nil {
		t.Fatalf("working tree dirty.txt touched: %v", err)
	}

	// 从远端裸仓读取并解密 syncer-meta，验证与 GitSyncer 兼容格式一致
	got, err := ReadSyncerMetaFromRef(context.Background(), bareDir, "", "refs/heads/"+SyncerMetaBranchName, "")
	if err != nil {
		t.Fatalf("ReadSyncerMetaFromRef failed: %v", err)
	}
	if got.Version != 1 || got.Root != "personal" || got.Group != "software" || got.Project != "igit" || len(got.Subgroups) != 1 || got.Subgroups[0] != "tools" {
		t.Fatalf("decrypted envelope mismatch: %+v", got)
	}
}

func TestGiteaReverseProxySubpathRequireSigninAndMintToken(t *testing.T) {
	var mintAttempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		// 模拟 私有实例 的 REQUIRE_SIGNIN_VIEW：/gitea/api/v1/version 未带 token 返回 403
		case r.Method == http.MethodGet && r.URL.Path == "/gitea/api/v1/version":
			if r.Header.Get("Authorization") != "token minted_pat_123" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"Only signed in user is allowed to call APIs."}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.6"})

		case r.Method == http.MethodGet && r.URL.Path == "/gitea/api/v1/user":
			if r.Header.Get("Authorization") != "token minted_pat_123" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice", "full_name": "Alice"})

		// 模拟账号密码签发 PAT（含 2FA 检测与老版本无 scopes 回退）
		case r.Method == http.MethodPost && r.URL.Path == "/gitea/api/v1/users/alice/tokens":
			wantBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:my_pwd"))
			if r.Header.Get("Authorization") != wantBasic {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-Gitea-OTP") == "" {
				w.Header().Set("X-Gitea-OTP", "required")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"user two-factor authentication required"}`))
				return
			}
			mintAttempts++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if mintAttempts == 1 && body["scopes"] != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"message":"unknown field: scopes"}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":             body["name"],
				"sha1":             "minted_pat_123",
				"token_last_eight": "_pat_123",
			})

		// 模拟建仓返回容器内部 ROOT_URL (internal-gitea.local) 与自定义 SSH 端口 2222
		case r.Method == http.MethodPost && r.URL.Path == "/gitea/api/v1/user/repos":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      "nginx_demo",
				"clone_url": "http://internal-gitea.local/gitea/alice/nginx_demo.git",
				"html_url":  "http://internal-gitea.local/gitea/alice/nginx_demo",
				"ssh_url":   "ssh://git@internal-gitea.local:2222/alice/nginx_demo.git",
				"owner":     map[string]any{"login": "alice"},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<html><center><h1>404 Not Found</h1></center><hr><center>nginx/1.18.0</center></html>"))
		}
	}))
	defer srv.Close()

	drv := &GiteaDriver{}
	prof := config.NormalizeProviderProfile(config.ProviderProfile{
		ID:      "gitea",
		Type:    config.ProviderGitea,
		BaseURL: srv.URL + "/gitea/api/v1/",
	})

	// 1. 2FA OTP 拦截识别
	if _, err := drv.MintAccessToken(context.Background(), prof, "alice", "my_pwd", "", "igit-test"); err == nil {
		t.Fatalf("expected OTP required error")
	} else if _, ok := err.(*GiteaOTPRequiredError); !ok {
		t.Fatalf("expected *GiteaOTPRequiredError, got %T: %v", err, err)
	}

	// 2. 带 OTP 签发 PAT（含老版本 scopes 自动回退）+ REQUIRE_SIGNIN_VIEW 下拿回版本号
	minted, err := drv.MintAccessToken(context.Background(), prof, "alice", "my_pwd", "123456", "igit-test")
	if err != nil || minted.Token != "minted_pat_123" || minted.Username != "alice" || minted.ServerVersion != "1.22.6" {
		t.Fatalf("MintAccessToken unexpected: %+v, %v", minted, err)
	}

	// 3. 建仓后自动将 internal-gitea.local 重写对齐到用户配置的反代地址，同时保留 SSH :2222 端口并对齐 host
	created, err := drv.CreateRepo(context.Background(), prof, minted.Token, CreateRepoRequest{
		Owner: "alice", Name: "nginx_demo", Private: true,
	})
	if err != nil {
		t.Fatalf("CreateRepo failed: %v", err)
	}
	wantClone := srv.URL + "/gitea/alice/nginx_demo.git"
	wantWeb := srv.URL + "/gitea/alice/nginx_demo"
	if created.CloneURL != wantClone || created.WebURL != wantWeb || created.AuthUsername != "alice" {
		t.Fatalf("reverse-proxy URL alignment mismatch: clone=%s (want %s) web=%s authUser=%s", created.CloneURL, wantClone, created.WebURL, created.AuthUsername)
	}
	if created.SSHURL != "ssh://git@127.0.0.1:2222/alice/nginx_demo.git" {
		t.Fatalf("expected SSH URL aligned host with :2222 preserved, got %s", created.SSHURL)
	}

	// 4. 代理绕过配置注入检查
	cfgs, env, _ := drv.BuildPushGitConfigs(prof, minted.Token, nil)
	if !strings.Contains(strings.Join(cfgs, " "), "http."+srv.URL+".proxy=") || env["NO_PROXY"] != "127.0.0.1" {
		t.Fatalf("expected Gitea proxy bypass config & NO_PROXY, got cfgs=%v env=%v", cfgs, env)
	}

	// 5. 漏填 /gitea 子路径时给出清晰 Nginx 404 指引
	badProf := config.ProviderProfile{Type: config.ProviderGitea, BaseURL: srv.URL}
	if _, err := drv.Verify(context.Background(), badProf, minted.Token); err == nil || !strings.Contains(err.Error(), "Nginx 返回 404") {
		t.Fatalf("expected Nginx subpath guidance on 404 HTML, got %v", err)
	}
}
