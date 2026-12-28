package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/leobert-lan/igit/internal/state"
)

func initTestRepoWithCommit(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run("init", "-b", "main")
	run("config", "user.name", "Test")
	run("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.go")
	run("commit", "-m", "initial commit")
}

func newVaultTestService(t *testing.T, repos []*state.Repo) *Service {
	t.Helper()
	home := t.TempDir()
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(stPath)
	if err != nil {
		t.Fatal(err)
	}
	st.Repos = repos
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	return New(home, cfgPath, stPath, cfg, st)
}

func TestVaultProviderAndProtectionToggle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" && r.Header.Get("Authorization") == "Bearer ghp_valid" {
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice"})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	svc := newVaultTestService(t, nil)

	// 未初始化保险库时保存加密 Token 必须返回 VaultRequiredError(vault_uninitialized)
	_, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:      "github",
		Type:    config.ProviderGitHub,
		BaseURL: srv.URL,
		Token:   "ghp_valid",
	})
	var vErr *VaultRequiredError
	if !errors.As(err, &vErr) || vErr.Code != "vault_uninitialized" {
		t.Fatalf("expected vault_uninitialized, got %v", err)
	}

	// 初始化主密码保护保险库（默认保护开启）
	vs, err := svc.InitVault(true, "master-2026", 15)
	if err != nil || !vs.Initialized || !vs.Protected || !vs.Unlocked {
		t.Fatalf("InitVault unexpected: %+v, %v", vs, err)
	}

	// 保存并自动校验 GitHub Profile
	sum, vr, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:         "github",
		Type:       config.ProviderGitHub,
		BaseURL:    srv.URL,
		Token:      "ghp_valid",
		AutoVerify: true,
	})
	if err != nil || !sum.HasToken || !sum.TokenProtected || sum.Username != "alice" || vr == nil || !vr.OK {
		t.Fatalf("SaveProvider unexpected: sum=%+v vr=%+v err=%v", sum, vr, err)
	}

	// 锁定后 TestProvider 应返回 vault_locked
	svc.LockVault()
	if _, err := svc.TestProvider(context.Background(), "github"); !errors.As(err, &vErr) || vErr.Code != "vault_locked" {
		t.Fatalf("expected vault_locked, got %v", err)
	}

	// 关闭保护模式 -> 需验证主密码 -> 之后即便全新 Service 实例也可免密使用
	if _, err := svc.SetVaultProtection(false, "master-2026", 15); err != nil {
		t.Fatalf("SetVaultProtection(false) failed: %v", err)
	}
	cfgReload, err := config.Load(svc.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	stReload, err := state.Load(svc.StatePath())
	if err != nil {
		t.Fatal(err)
	}
	svc2 := New(svc.Home(), svc.ConfigPath(), svc.StatePath(), cfgReload, stReload)
	if vr2, err := svc2.TestProvider(context.Background(), "github"); err != nil || !vr2.OK {
		t.Fatalf("unprotected fresh service should auto-unlock and verify, got %+v, %v", vr2, err)
	}
}

func TestShareEndToEndWithGuardrailAndSyncerMeta(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git binary not available")
	}
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "demo_app")
	bareGitea := filepath.Join(tmp, "gitea_bare.git")
	initTestRepoWithCommit(t, repoDir)
	if err := os.MkdirAll(bareGitea, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", bareGitea, "init", "--bare").CombinedOutput(); err != nil {
		t.Fatalf("init bare failed: %s (%v)", string(out), err)
	}

	// 模拟 Private Gitea API（建仓返回的 clone_url 指向本地 bareGitea，便于真实推送验证）
	giteaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.1"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/user/orgs":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"username": "software"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/software/demo_app":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orgs/software":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orgs/software/repos":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":      "demo_app",
				"clone_url": bareGitea,
				"html_url":  "http://gitea.example.local:3000/software/demo_app",
				"owner":     map[string]any{"username": "software"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer giteaSrv.Close()

	repo := &state.Repo{
		ID:    "demo-1",
		Name:  "demo_app",
		Path:  repoDir,
		Kind:  "repo",
		Group: "software",
		Note:  "内部工具项目",
	}
	svc := newVaultTestService(t, []*state.Repo{repo})
	if _, err := svc.InitVault(false, "", 15); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:           "gitea",
		Name:         "Private Gitea",
		Type:         config.ProviderGitea,
		BaseURL:      giteaSrv.URL,
		DefaultOwner: "software",
		Token:        "gitea_pat_secret",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:      "github",
		Name:    "GitHub",
		Type:    config.ProviderGitHub,
		BaseURL: "https://github.com",
		Token:   "ghp_secret",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 分享到 Private Gitea 并附带写入 syncer-meta 孤儿分支
	plan, err := svc.PrepareShare(context.Background(), repo.ID, "gitea")
	if err != nil {
		t.Fatalf("PrepareShare failed: %v", err)
	}
	if plan.SuggestedRemoteName != "origin" || !plan.SuggestedPrivate || plan.SuggestedDescription != "内部工具项目" {
		t.Fatalf("unexpected plan suggestions: %+v", plan)
	}

	res, err := svc.ExecuteShare(context.Background(), ShareExecuteRequest{
		RepoID:            repo.ID,
		ProfileID:         "gitea",
		Owner:             "software",
		RepoName:          "demo_app",
		Description:       "内部工具项目",
		Private:           true,
		RemoteName:        "gitea",
		PushMode:          "current",
		Group:             "software",
		IncludeSyncerMeta: true,
	})
	if err != nil {
		t.Fatalf("ExecuteShare failed: %v", err)
	}
	if !res.RepoCreated || !res.Pushed || !res.SyncerMetaPushed {
		t.Fatalf("unexpected share result: %+v", res)
	}
	if strings.Contains(res.RemoteURL, "gitea_pat_secret") {
		t.Fatalf("remote URL leaked secret: %s", res.RemoteURL)
	}

	// 验证 syncer-meta 在远端裸仓可被 GitSyncer 兼容解密
	env, err := provider.ReadSyncerMetaFromRef(context.Background(), bareGitea, "", "refs/heads/"+provider.SyncerMetaBranchName, "")
	if err != nil || env.Group != "software" || env.Project != "demo_app" {
		t.Fatalf("ReadSyncerMetaFromRef mismatch: %+v, %v", env, err)
	}

	// 2. 公网防误推验证：添加内网远端后再 PrepareShare 到 GitHub 应弹出 PublicZoneWarning，且未显式确认时 ExecuteShare 拦截
	if err := gitinfo.AddRemote(repoDir, "", "corp", "http://gitea.internal:3000/software/demo_app.git"); err != nil {
		t.Fatal(err)
	}
	ghPlan, err := svc.PrepareShare(context.Background(), repo.ID, "github")
	if err != nil {
		t.Fatalf("PrepareShare(github) failed: %v", err)
	}
	if ghPlan.PublicZoneWarning == "" {
		t.Fatalf("expected PublicZoneWarning when repo has private LAN remote")
	}
	if _, err := svc.ExecuteShare(context.Background(), ShareExecuteRequest{
		RepoID:    repo.ID,
		ProfileID: "github",
		Owner:     "alice",
		RepoName:  "demo_app",
		Private:   true,
	}); err == nil || !strings.Contains(err.Error(), "公网") {
		t.Fatalf("expected public zone guardrail block without confirmation, got %v", err)
	}
}

func TestAndroidRemoteAuthAndEndpointBatchUpdate(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git binary not available")
	}
	repoDir := filepath.Join(t.TempDir(), "mobile_repo")
	initTestRepoWithCommit(t, repoDir)
	if err := gitinfo.AddRemote(repoDir, "", "android", "http://192.0.2.20:8080/software/mobile_repo.git"); err != nil {
		t.Fatal(err)
	}

	repo := &state.Repo{
		ID:    "m-1",
		Name:  "mobile_repo",
		Path:  repoDir,
		Kind:  "repo",
		Group: "software",
		Note:  "手机同步测试",
	}
	svc := newVaultTestService(t, []*state.Repo{repo})
	if _, err := svc.InitVault(true, "vault-pass", 15); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:       "android",
		Type:     config.ProviderAndroidGit,
		BaseURL:  "http://192.0.2.20:8080",
		Username: "admin",
		Token:    "phone_pass",
	}); err != nil {
		t.Fatal(err)
	}

	rd := gitinfo.RemoteDetail{
		Name:     "android",
		FetchURL: "http://192.0.2.20:8080/software/mobile_repo.git",
		PushURL:  "http://192.0.2.20:8080/software/mobile_repo.git",
		Host:     "192.0.2.20",
		IsHTTPS:  true,
	}

	// 已解锁时自动注入 Preemptive Basic Auth + X-Git-* Headers
	_, auth, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil {
		t.Fatalf("ResolveAuthForRemote failed: %v", err)
	}
	wantB64 := base64.StdEncoding.EncodeToString([]byte("admin:phone_pass"))
	joined := strings.Join(auth.ExtraGitConfigs, " ")
	if !strings.Contains(joined, "Authorization: Basic "+wantB64) || !strings.Contains(joined, "X-Git-Group: software") {
		t.Fatalf("missing AndroidGit injected configs: %s", joined)
	}

	// 锁定时日常远端操作应返回 VaultRequiredError
	svc.LockVault()
	var vErr *VaultRequiredError
	if _, _, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil); !errors.As(err, &vErr) || vErr.Code != "vault_locked" {
		t.Fatalf("expected vault_locked when vault locked, got %v", err)
	}

	// 手机 IP 变动后一键更新端点并同步刷新匹配仓库的 remote URL
	updated, sum, err := svc.UpdateAndroidEndpoint("android", "http://198.51.100.20:8080", true)
	if err != nil || updated != 1 || sum.BaseURL != "http://198.51.100.20:8080" {
		t.Fatalf("UpdateAndroidEndpoint unexpected: updated=%d sum=%+v err=%v", updated, sum, err)
	}
	remotes, err := gitinfo.GetRemotesDetailed(repoDir, "")
	if err != nil || len(remotes) != 1 || remotes[0].FetchURL != "http://198.51.100.20:8080/software/mobile_repo.git" {
		t.Fatalf("expected remote URL rewritten to new phone IP, got %+v (%v)", remotes, err)
	}
}

func TestMintAndSaveGiteaTokenAndProxyBypassAuth(t *testing.T) {
	mintCalled := 0
	giteaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/gitea/api/v1/users/alice/tokens":
			mintCalled++
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":             "igit-mint",
				"sha1":             "minted_gitea_secret",
				"token_last_eight": "a_secret",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/gitea/api/v1/user":
			if r.Header.Get("Authorization") != "token minted_gitea_secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"login": "alice"})
		case r.Method == http.MethodGet && r.URL.Path == "/gitea/api/v1/version":
			if r.Header.Get("Authorization") != "token minted_gitea_secret" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.22.6"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer giteaSrv.Close()

	svc := newVaultTestService(t, nil)
	if _, err := svc.InitVault(true, "vault-1234", 15); err != nil {
		t.Fatal(err)
	}
	svc.LockVault()

	// 保险库锁定时应先拦截，不向 Gitea 发起签发请求（避免产生孤儿 Token）
	var vErr *VaultRequiredError
	if _, _, err := svc.MintAndSaveGiteaToken(context.Background(), MintGiteaTokenInput{
		ID: "gitea", BaseURL: giteaSrv.URL + "/gitea", Username: "alice", Password: "raw_password",
	}); !errors.As(err, &vErr) || vErr.Code != "vault_locked" || mintCalled != 0 {
		t.Fatalf("expected vault_locked before minting, err=%v mintCalled=%d", err, mintCalled)
	}

	// 解锁后一次性签发并加密保存（配置文件绝不含明文密码）
	if _, err := svc.UnlockVault("vault-1234"); err != nil {
		t.Fatal(err)
	}
	sum, minted, err := svc.MintAndSaveGiteaToken(context.Background(), MintGiteaTokenInput{
		ID: "gitea", Name: "Private Gitea", BaseURL: giteaSrv.URL + "/gitea", Username: "alice", Password: "raw_password",
	})
	if err != nil || !sum.HasToken || sum.Username != "alice" || minted.ServerVersion != "1.22.6" {
		t.Fatalf("MintAndSaveGiteaToken unexpected: sum=%+v minted=%+v err=%v", sum, minted, err)
	}
	rawCfg, err := os.ReadFile(svc.ConfigPath())
	if err != nil || strings.Contains(string(rawCfg), "raw_password") || strings.Contains(string(rawCfg), "minted_gitea_secret") {
		t.Fatalf("config leaked password or plaintext token!")
	}

	// 验证日常 ResolveAuthForRemote 命中 /gitea 子路径并注入代理绕过
	rd := gitinfo.RemoteDetail{
		Name:     "gitea",
		FetchURL: giteaSrv.URL + "/gitea/alice/demo.git",
		PushURL:  giteaSrv.URL + "/gitea/alice/demo.git",
		Host:     "127.0.0.1",
		IsHTTPS:  true,
	}
	_, auth, _, err := svc.ResolveAuthForRemote("any", rd, true, nil)
	if err != nil {
		t.Fatalf("ResolveAuthForRemote failed: %v", err)
	}
	if auth.User != "alice" || auth.Token != "minted_gitea_secret" || auth.ExtraEnv["NO_PROXY"] != "127.0.0.1" {
		t.Fatalf("expected Gitea resolved auth + NO_PROXY, got %+v", auth)
	}
	if !strings.Contains(strings.Join(auth.ExtraGitConfigs, " "), "http."+giteaSrv.URL+".proxy=") {
		t.Fatalf("expected http.<origin>.proxy= config, got %v", auth.ExtraGitConfigs)
	}
}
