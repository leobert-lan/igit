package provider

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
	"time"

	"github.com/leobert-lan/igit/pkg/gittransport"
	"github.com/leobert-lan/igit/pkg/vault"
)

func TestGiteaOfflineManifestURLResolutionWithSubpathAndSSHPort(t *testing.T) {
	drv := &GiteaDriver{}
	prof := NormalizeProviderProfile(ProviderProfile{
		ID:       "gitea-private",
		Type:     ProviderGitea,
		BaseURL:  "http://192.0.2.10/gitea",
		Protocol: "https",
		SSHHost:  "gitea-ssh.example.local",
		SSHPort:  2222,
		SSHUser:  "gitea",
	})

	httpsURL, err := drv.ResolveManifestURL(prof, "knowledge/arch-notes.git", "https")
	if err != nil || httpsURL != "http://192.0.2.10/gitea/knowledge/arch-notes.git" {
		t.Fatalf("unexpected Gitea HTTPS URL: %q (%v)", httpsURL, err)
	}

	// 防御性剥离误带入的 /gitea 子路径
	httpsDedup, err := drv.ResolveManifestURL(prof, "/gitea/knowledge/arch-notes", "https")
	if err != nil || httpsDedup != "http://192.0.2.10/gitea/knowledge/arch-notes.git" {
		t.Fatalf("unexpected dedup HTTPS URL: %q (%v)", httpsDedup, err)
	}

	// 非 22 端口走 ssh://user@host:port/owner/repo.git（绝不混入 /gitea）
	sshURL, err := drv.ResolveManifestURL(prof, "knowledge/arch-notes.git", "ssh")
	if err != nil || sshURL != "ssh://gitea@gitea-ssh.example.local:2222/knowledge/arch-notes.git" {
		t.Fatalf("unexpected Gitea custom SSH URL: %q (%v)", sshURL, err)
	}

	// 默认 22 端口走 SCP 风格
	prof22 := NormalizeProviderProfile(ProviderProfile{
		ID:      "gitea-default",
		Type:    ProviderGitea,
		BaseURL: "http://192.0.2.10/gitea",
	})
	ssh22, err := drv.ResolveManifestURL(prof22, "knowledge/arch-notes.git", "ssh")
	if err != nil || ssh22 != "git@192.0.2.10:knowledge/arch-notes.git" {
		t.Fatalf("unexpected Gitea default SSH URL: %q (%v)", ssh22, err)
	}
}

func TestAndroidGitProbeRepoAndErrors(t *testing.T) {
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("admin:pass123"))
	const wantSHA = "0123456789abcdef0123456789abcdef01234567"

	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode == "507" {
			w.WriteHeader(507)
			return
		}
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/ping":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		case "/api/v1/repos/refs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"knowledge/notes.git": map[string]any{
					"heads": map[string]string{"main": wantSHA},
					"tags":  map[string]string{},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := &AndroidGitDriver{}
	prof := NormalizeProviderProfile(ProviderProfile{
		ID:       "android",
		Type:     ProviderAndroidGit,
		BaseURL:  srv.URL,
		Username: "admin",
	})

	// 1. 仓库存在且分支存在 -> 拿到精确 RemoteHeadSHA
	pr, err := drv.ProbeRepo(context.Background(), prof, "pass123", "knowledge/notes.git", "main")
	if err != nil {
		t.Fatalf("ProbeRepo existing failed: %v", err)
	}
	if !pr.Reachable || !pr.RepoExists || !pr.BranchExists || pr.RemoteHeadSHA != wantSHA {
		t.Fatalf("unexpected probe result: %+v", pr)
	}

	// 2. 手机在线但仓库尚未首推建仓 -> Reachable=true, RepoExists=false, err==nil
	prNew, err := drv.ProbeRepo(context.Background(), prof, "pass123", "knowledge/brand-new.git", "main")
	if err != nil {
		t.Fatalf("ProbeRepo uncreated repo should not error: %v", err)
	}
	if !prNew.Reachable || prNew.RepoExists || prNew.RemoteHeadSHA != "" {
		t.Fatalf("unexpected uncreated repo probe result: %+v", prNew)
	}

	// 3. 鉴权失败 -> ErrKindAuthHTTPS
	_, err = drv.ProbeRepo(context.Background(), prof, "wrong", "knowledge/notes.git", "main")
	var te *gittransport.TransportError
	if !errors.As(err, &te) || te.Kind != gittransport.ErrKindAuthHTTPS || te.HTTPStatus != 401 {
		t.Fatalf("expected ErrKindAuthHTTPS(401), got %v", err)
	}

	// 4. 507 手机满盘 -> ErrKindStorageFull507
	mode = "507"
	_, err = drv.ProbeRepo(context.Background(), prof, "pass123", "knowledge/notes.git", "main")
	if !errors.As(err, &te) || te.Kind != gittransport.ErrKindStorageFull507 || te.HTTPStatus != 507 {
		t.Fatalf("expected ErrKindStorageFull507, got %v", err)
	}
}

func TestConfigStoreDegradedModeHotReloadAndDynamicIPOverride(t *testing.T) {
	tmp := t.TempDir()
	igitCfgPath := filepath.Join(tmp, "igit-config.json")
	localOvPath := filepath.Join(tmp, "stratum-overrides.json")

	// 1. 两个配置文件都不存在时平滑降级：标准 SSH/HTTPS 远端直接可解析，绝不报错
	store := NewConfigStore(igitCfgPath, localOvPath)
	resolver := NewResolver(store, nil, nil)

	degraded, err := resolver.Resolve(context.Background(), RemoteSpec{
		Name: "origin",
		URL:  "git@github.com:example-org/demo-repo.git",
	}, true, nil)
	if err != nil {
		t.Fatalf("degraded mode must succeed without any config, got %v", err)
	}
	if degraded.EffectiveIsHTTPS || degraded.ProviderID != "" || !degraded.Auth.ProbeAskPass {
		t.Fatalf("unexpected degraded transport config: %+v", degraded)
	}

	// 2. 写入 igit-config.json（主密码保护保险库 + GitHub PAT + AndroidGit 旧 IP）
	vs := vault.NewVaultSession()
	hdr, err := vs.InitProtected("master-1234", 15)
	if err != nil {
		t.Fatal(err)
	}
	encGHTok, err := vs.SealSecret(hdr, "ghp_secret_abc")
	if err != nil {
		t.Fatal(err)
	}
	encAndroidPass, err := vs.SealSecret(hdr, "android_pwd")
	if err != nil {
		t.Fatal(err)
	}

	baseCfg := map[string]any{
		"version": 1,
		"roots":   []string{"/should/be/ignored"},
		"vault":   hdr,
		"providers": []ProviderProfile{
			{
				ID:             "github",
				Name:           "GitHub",
				Type:           ProviderGitHub,
				BaseURL:        "https://github.com",
				Username:       "example-org",
				EncryptedToken: encGHTok,
			},
			{
				ID:             "android",
				Name:           "AndroidGit",
				Type:           ProviderAndroidGit,
				BaseURL:        "http://192.0.2.20:8080",
				Username:       "admin",
				EncryptedToken: encAndroidPass,
			},
		},
	}
	rawBase, _ := json.MarshalIndent(baseCfg, "", "  ")
	if err := os.WriteFile(igitCfgPath, rawBase, 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. 保险库锁定状态：HTTPS 远端返回 ErrKindVaultLocked；SSH 远端绝不误触保险库！
	daemonVS := vault.NewVaultSession()
	daemonRes := NewResolver(store, daemonVS, nil)

	_, err = daemonRes.Resolve(context.Background(), RemoteSpec{
		Name: "origin",
		URL:  "https://github.com/example-org/demo-repo.git",
	}, true, nil)
	var te *gittransport.TransportError
	if !errors.As(err, &te) || te.Kind != gittransport.ErrKindVaultLocked || te.VaultCode != "vault_locked" {
		t.Fatalf("expected ErrKindVaultLocked for HTTPS PAT remote, got %v", err)
	}

	sshCfg, err := daemonRes.Resolve(context.Background(), RemoteSpec{
		Name: "origin",
		URL:  "git@github.com:example-org/demo-repo.git",
	}, true, nil)
	if err != nil || sshCfg.Auth.Token != "" {
		t.Fatalf("SSH remote must NOT require vault unlock or leak PAT, got cfg=%+v err=%v", sshCfg, err)
	}

	// 4. 在 daemon 内存解锁后，自动拿到 PAT 与 AndroidGit 凭据
	if err := daemonVS.UnlockWithPassword(store.VaultHeader(), "master-1234"); err != nil {
		t.Fatalf("daemon unlock failed: %v", err)
	}
	ghCfg, err := daemonRes.Resolve(context.Background(), RemoteSpec{
		Name: "origin",
		URL:  "https://github.com/example-org/demo-repo.git",
	}, true, nil)
	if err != nil || ghCfg.Auth.Token != "ghp_secret_abc" || ghCfg.Auth.User != "example-org" {
		t.Fatalf("unexpected unlocked GitHub config: %+v (%v)", ghCfg, err)
	}

	// 5. 写入 Stratum 本地覆盖文件更新 AndroidGit 手机 IP，验证热重载 + 动态 IP 透明重定向（不脏 manifest）
	ovCfg := map[string]any{
		"providers": []map[string]any{
			{
				"id":       "android",
				"base_url": "http://192.0.2.88:8080",
			},
		},
	}
	rawOv, _ := json.MarshalIndent(ovCfg, "", "  ")
	if err := os.WriteFile(localOvPath, rawOv, 0o644); err != nil {
		t.Fatal(err)
	}
	// 轻微拨动 mtime 确保触发热重载检查
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(localOvPath, future, future)

	andCfg, err := daemonRes.Resolve(context.Background(), RemoteSpec{
		Name:         "android",
		URL:          "http://192.0.2.20:8080/knowledge/notes.git", // 本地 .git/config 还是旧 IP
		ProviderRef:  "android-other-name",                            // 换机别名不存在，按唯一 ProviderType 回退匹配
		ProviderType: ProviderAndroidGit,
		RemotePath:   "knowledge/notes.git",
	}, true, nil)
	if err != nil {
		t.Fatalf("AndroidGit resolve with override failed: %v", err)
	}
	if andCfg.CleanURL != "http://192.0.2.88:8080/knowledge/notes.git" {
		t.Fatalf("expected overridden CleanURL, got %q", andCfg.CleanURL)
	}
	if andCfg.Auth.RewriteToURL != "http://192.0.2.88:8080/knowledge/notes.git" {
		t.Fatalf("expected transparent RewriteToURL to new IP, got %q", andCfg.Auth.RewriteToURL)
	}
	joinedCfgs := strings.Join(andCfg.Auth.ExtraGitConfigs, " ")
	if !strings.Contains(joinedCfgs, "X-Git-Target-Org: knowledge") || !strings.Contains(joinedCfgs, "http.version=HTTP/1.1") {
		t.Fatalf("missing AndroidGit headers/HTTP1.1 configs: %s", joinedCfgs)
	}
}

func TestSyncerMetaPlumbingEndToEnd(t *testing.T) {
	gitExe := gittransport.ResolveGit("")
	if gitExe == "" {
		t.Skip("git binary not available")
	}
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "work")
	bareDir := filepath.Join(tmp, "remote.git")
	_ = os.MkdirAll(workDir, 0o755)
	_ = os.MkdirAll(bareDir, 0o755)

	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitExe, append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}

	runGit(bareDir, "init", "--bare")
	runGit(workDir, "init", "-b", "main")
	runGit(workDir, "config", "user.name", "Tester")
	runGit(workDir, "config", "user.email", "tester@example.com")
	_ = os.WriteFile(filepath.Join(workDir, "README.md"), []byte("hello\n"), 0o644)
	runGit(workDir, "add", "README.md")
	runGit(workDir, "commit", "-m", "init")
	runGit(workDir, "remote", "add", "origin", bareDir)

	ctx := context.Background()
	commitHash, err := BuildSyncerMetaCommit(ctx, workDir, gitExe, &SyncerMetadataEnvelope{
		Root:    "knowledge",
		Group:   "knowledge",
		Project: "arch-notes",
	}, "")
	if err != nil || len(commitHash) < 40 {
		t.Fatalf("BuildSyncerMetaCommit failed: hash=%q err=%v", commitHash, err)
	}
	if _, err := PushSyncerMetaBranch(ctx, workDir, gitExe, "origin", commitHash, gittransport.AuthContext{}); err != nil {
		t.Fatalf("PushSyncerMetaBranch failed: %v", err)
	}
	env, err := ReadSyncerMetaFromRef(ctx, bareDir, gitExe, "refs/heads/"+SyncerMetaBranchName, "")
	if err != nil || env.Project != "arch-notes" || env.Group != "knowledge" {
		t.Fatalf("ReadSyncerMetaFromRef unexpected: env=%+v err=%v", env, err)
	}
}

func TestResolverProbeAndroidGitAndStandardGit(t *testing.T) {
	gitExe := gittransport.ResolveGit("")
	if gitExe == "" {
		t.Skip("git binary not available")
	}

	// 1. AndroidGit 通过 Resolver.Probe 直接拿 RemoteHeadSHA（零 git 进程）
	const androidSHA = "abcdef0123456789abcdef0123456789abcdef01"
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("u1:p1"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/ping":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/repos/refs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"knowledge/vault-notes.git": map[string]any{
					"heads": map[string]string{"main": androidSHA},
				},
			})
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	vs := vault.NewVaultSession()
	hdr, err := vs.InitUnprotected(15)
	if err != nil {
		t.Fatal(err)
	}
	encPass, err := vs.SealSecret(hdr, "p1")
	if err != nil {
		t.Fatal(err)
	}
	cfgObj := map[string]any{
		"vault": hdr,
		"providers": []ProviderProfile{
			{
				ID:             "android",
				Type:           ProviderAndroidGit,
				BaseURL:        srv.URL,
				Username:       "u1",
				EncryptedToken: encPass,
			},
		},
	}
	raw, _ := json.Marshal(cfgObj)
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewConfigStore(cfgPath, "")
	resolver := NewResolver(store, vault.NewVaultSession(), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	andRes, err := resolver.Probe(ctx, "", gitExe, RemoteSpec{
		Name:         "android",
		ProviderRef:  "android",
		ProviderType: ProviderAndroidGit,
		RemotePath:   "knowledge/vault-notes.git",
	}, "main")
	if err != nil {
		t.Fatalf("Resolver.Probe AndroidGit failed: %v", err)
	}
	if !andRes.Reachable || !andRes.RepoExists || !andRes.BranchExists || andRes.RemoteHeadSHA != androidSHA {
		t.Fatalf("unexpected AndroidGit Resolver.Probe result: %+v", andRes)
	}

	// 2. 标准 Git 远端（无 Provider 降级模式）通过 Resolver.Probe 拿 RemoteHeadSHA
	bareDir := filepath.Join(tmp, "std.git")
	workDir := filepath.Join(tmp, "work")
	_ = os.MkdirAll(bareDir, 0o755)
	_ = os.MkdirAll(workDir, 0o755)
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(gitExe, append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
		return strings.TrimSpace(string(out))
	}
	runGit(bareDir, "init", "--bare")
	runGit(workDir, "init", "-b", "main")
	runGit(workDir, "config", "user.name", "T")
	runGit(workDir, "config", "user.email", "t@example.com")
	_ = os.WriteFile(filepath.Join(workDir, "a.md"), []byte("hi\n"), 0o644)
	runGit(workDir, "add", "a.md")
	runGit(workDir, "commit", "-m", "c1")
	wantStdSHA := runGit(workDir, "rev-parse", "HEAD")
	runGit(workDir, "remote", "add", "origin", bareDir)
	runGit(workDir, "push", "origin", "main")

	stdRes, err := resolver.Probe(ctx, workDir, gitExe, RemoteSpec{
		Name: "origin",
		URL:  bareDir,
	}, "main")
	if err != nil {
		t.Fatalf("Resolver.Probe standard git failed: %v", err)
	}
	if !stdRes.Reachable || !stdRes.RepoExists || !stdRes.BranchExists || stdRes.RemoteHeadSHA != wantStdSHA {
		t.Fatalf("unexpected standard Resolver.Probe result: %+v (want sha=%s)", stdRes, wantStdSHA)
	}
}
