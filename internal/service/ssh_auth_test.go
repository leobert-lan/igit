package service

import (
	"context"
	"errors"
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
	"github.com/leobert-lan/igit/internal/state"
)

func TestSSHRemoteAndPATIsolationAndModeSwitch(t *testing.T) {
	if gitinfo.ResolveGit("") == "" {
		t.Skip("git binary not available")
	}
	tmp := t.TempDir()
	repoDir := filepath.Join(tmp, "demo_gh")
	initTestRepoWithCommit(t, repoDir)
	if out, err := exec.Command("git", "-C", repoDir, "remote", "add", "origin", "git@github.com:alice/igit.git").CombinedOutput(); err != nil {
		t.Fatalf("remote add failed: %s (%v)", string(out), err)
	}

	repo := &state.Repo{ID: "gh-1", Name: "demo_gh", Path: repoDir, Kind: "repo"}
	svc := newVaultTestService(t, []*state.Repo{repo})

	// 初始化主密码保护保险库并写入 GitHub PAT
	if _, err := svc.InitVault(true, "master-pass", 15); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:       "github",
		Name:     "GitHub",
		Type:     config.ProviderGitHub,
		BaseURL:  "https://github.com",
		Username: "alice",
		Token:    "ghp_super_secret",
	}); err != nil {
		t.Fatal(err)
	}
	// 锁定保险库：此时 SSH 远端在默认 auto 模式下绝对不应被 PAT 干扰，也不能触发 vault_locked！
	svc.LockVault()

	rd := gitinfo.RemoteDetail{
		Name:     "origin",
		FetchURL: "git@github.com:alice/igit.git",
		PushURL:  "git@github.com:alice/igit.git",
		User:     "git",
		Host:     "github.com",
		IsHTTPS:  false,
	}

	_, auth, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil {
		t.Fatalf("SSH remote in auto mode must NOT trigger vault unlock for PAT, got err: %v", err)
	}
	if auth.Token != "" {
		t.Fatalf("SSH remote in auto mode must NOT leak PAT token, got %q", auth.Token)
	}
	if !auth.ProbeAskPass {
		t.Fatalf("SSH remote without cached passphrase should enable ProbeAskPass")
	}
	if auth.RewriteToURL != "" {
		t.Fatalf("auto mode should not rewrite URL, got %q", auth.RewriteToURL)
	}

	// 存入 SSH 会话缓存后，同一主机的 SSH 远端自动复用口令且无需解锁保险库
	if _, _, err := svc.SaveSSHPassphrase("/tmp/fake_id_ed25519", "github.com", "ssh-pass-123", "session", false); err != nil {
		t.Fatalf("SaveSSHPassphrase session failed: %v", err)
	}
	_, auth2, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil {
		t.Fatalf("ResolveAuthForRemote with session SSH cache failed: %v", err)
	}
	if auth2.SSHPassphrase != "ssh-pass-123" || auth2.ProbeAskPass {
		t.Fatalf("expected cached ssh passphrase and ProbeAskPass=false, got %+v", auth2)
	}

	// 锁定保险库同时清空 SSH 会话内存缓存
	svc.LockVault()
	_, authAfterLock, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil || authAfterLock.SSHPassphrase != "" || !authAfterLock.ProbeAskPass {
		t.Fatalf("expected LockVault to clear SSH session cache, got auth=%+v err=%v", authAfterLock, err)
	}

	// 存入保险库后：锁定状态下返回 vault_locked；解锁后自动解封 SSH 口令
	if _, err := svc.UnlockVault("master-pass"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveSSHPassphrase("/tmp/fake_id_ed25519", "github.com", "ssh-vault-pass", "vault", false); err != nil {
		t.Fatalf("SaveSSHPassphrase vault failed: %v", err)
	}
	svc.LockVault()
	_, _, _, err = svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	var vErr *VaultRequiredError
	if !errors.As(err, &vErr) || vErr.Code != "vault_locked" {
		t.Fatalf("expected vault_locked when SSH passphrase stored in locked vault, got %v", err)
	}
	if _, err := svc.UnlockVault("master-pass"); err != nil {
		t.Fatal(err)
	}
	_, authVault, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil || authVault.SSHPassphrase != "ssh-vault-pass" {
		t.Fatalf("expected unlocked vault ssh passphrase, got auth=%+v err=%v", authVault, err)
	}

	// 方式A：在 GitHub 平台开启「优先 PAT」-> SSH 远端透明改写为 HTTPS 并使用 PAT，且绝不沿用 "git" 用户名！
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:          "github",
		Type:        config.ProviderGitHub,
		BaseURL:     "https://github.com",
		Username:    "alice",
		GitAuthMode: config.GitAuthModePAT,
	}); err != nil {
		t.Fatalf("enable provider PAT mode failed: %v", err)
	}
	_, authPAT, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil {
		t.Fatalf("ResolveAuthForRemote in provider PAT mode failed: %v", err)
	}
	if authPAT.RewriteToURL != "https://github.com/alice/igit.git" {
		t.Fatalf("expected RewriteToURL https://github.com/alice/igit.git, got %q", authPAT.RewriteToURL)
	}
	if authPAT.Token != "ghp_super_secret" || authPAT.User != "alice" {
		t.Fatalf("expected PAT token & user alice (not git), got user=%q token=%q", authPAT.User, authPAT.Token)
	}
	if authPAT.SSHPassphrase != "" || authPAT.ProbeAskPass {
		t.Fatalf("PAT mode must not mix SSH passphrase/probe, got %+v", authPAT)
	}

	// 若未填 GitHub 用户名但有 PAT，应自动兜底 x-access-token（绝不沿用 SSH 的 git）
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:          "github",
		Type:        config.ProviderGitHub,
		BaseURL:     "https://github.com",
		GitAuthMode: config.GitAuthModePAT,
	}); err != nil {
		t.Fatal(err)
	}
	_, authFallbackUser, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil || authFallbackUser.User != "x-access-token" || authFallbackUser.Token != "ghp_super_secret" {
		t.Fatalf("expected x-access-token fallback user, got user=%q token=%q err=%v", authFallbackUser.User, authFallbackUser.Token, err)
	}

	// 远端级覆盖回 auto -> 单独这个远端切回 SSH
	if err := svc.SetRemoteAuthMode(repo.ID, "origin", config.GitAuthModeAuto); err != nil {
		t.Fatal(err)
	}
	_, authBackSSH, _, err := svc.ResolveAuthForRemote(repo.ID, rd, true, nil)
	if err != nil || authBackSSH.RewriteToURL != "" || authBackSSH.Token != "" || authBackSSH.SSHPassphrase != "ssh-vault-pass" {
		t.Fatalf("remote override=auto should revert to SSH, got auth=%+v err=%v", authBackSSH, err)
	}

	// 方式B：直接修改 .git/config 将远端从 SSH 切为 HTTPS，再切回 SSH
	oldU, newU, err := svc.SwitchRemoteProtocol(repo.ID, "origin", "https")
	if err != nil || oldU != "git@github.com:alice/igit.git" || newU != "https://github.com/alice/igit.git" {
		t.Fatalf("SwitchRemoteProtocol(https) unexpected: old=%q new=%q err=%v", oldU, newU, err)
	}
	oldU2, newU2, err := svc.SwitchRemoteProtocol(repo.ID, "origin", "ssh")
	if err != nil || oldU2 != "https://github.com/alice/igit.git" || newU2 != "git@github.com:alice/igit.git" {
		t.Fatalf("SwitchRemoteProtocol(ssh) unexpected: old=%q new=%q err=%v", oldU2, newU2, err)
	}
}

// TestModeATransparentSSHToHTTPSPushEndToEnd 真实验证方式A：
// 本地 .git/config 保留 SSH 远端（git@127.0.0.1:demo.git），开启方式A（优先 PAT）后，
// 通过 git -c url.<http>.insteadOf=<ssh> 实际推送到受 Basic Auth 保护的 git-http-backend，
// 且推完后 .git/config 里的 SSH 地址原封不动！
func TestModeATransparentSSHToHTTPSPushEndToEnd(t *testing.T) {
	gitExe := gitinfo.ResolveGit("")
	if gitExe == "" {
		t.Skip("git not available")
	}
	execPathOut, err := exec.Command(gitExe, "--exec-path").Output()
	if err != nil {
		t.Skip("git --exec-path failed")
	}
	httpBackend := filepath.Join(strings.TrimSpace(string(execPathOut)), "git-http-backend")
	if runtime.GOOS == "windows" {
		httpBackend += ".exe"
	}
	if _, err := os.Stat(httpBackend); err != nil {
		t.Skip("git-http-backend not available")
	}

	tmp := t.TempDir()
	// 编译真实 igit 供 GIT_ASKPASS 使用
	binName := "igit-modea-test"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	igitBin := filepath.Join(tmp, binName)
	buildCmd := exec.Command("go", "build", "-o", igitBin, "../..")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build igit failed: %v\n%s", err, string(out))
	}
	gitinfo.RegisterSelfAskPass(igitBin)

	bareRoot := filepath.Join(tmp, "srv")
	bareDir := filepath.Join(bareRoot, "alice", "demo.git")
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
	const wantPAT = "pat_mode_a_777"

	gitHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != wantUser || p != wantPAT {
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

	repoDir := filepath.Join(tmp, "work")
	initTestRepoWithCommit(t, repoDir)
	sshURL := "git@127.0.0.1:alice/demo.git"
	runGit(repoDir, "remote", "add", "origin", sshURL)

	repo := &state.Repo{ID: "modea-1", Name: "work", Path: repoDir, Kind: "repo"}
	svc := newVaultTestService(t, []*state.Repo{repo})
	if _, err := svc.InitVault(false, "", 15); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveProvider(context.Background(), SaveProviderInput{
		ID:          "local-gh",
		Name:        "LocalGH",
		Type:        config.ProviderGitHub,
		BaseURL:     gitHTTP.URL,
		Username:    wantUser,
		Token:       wantPAT,
		GitAuthMode: config.GitAuthModePAT,
	}); err != nil {
		t.Fatal(err)
	}

	// 直接调用 PushRepo：远端 .git/config 是 SSH，但应透明走 HTTP+PAT 推送成功！
	if _, err := svc.PushRepo(repo.ID, []string{"origin"}); err != nil {
		t.Fatalf("Mode A transparent push failed: %v", err)
	}

	// 验证 bare 仓收到了提交，且本地 .git/config 依然保持 SSH URL 未被改动
	logOut, err := exec.Command(gitExe, "-C", bareDir, "log", "-1", "--format=%s", "main").Output()
	if err != nil || strings.TrimSpace(string(logOut)) != "initial commit" {
		t.Fatalf("expected bare repo HEAD to have initial commit, got %q err=%v", string(logOut), err)
	}
	remotes, err := gitinfo.GetRemotesDetailed(repoDir, gitExe)
	if err != nil || len(remotes) != 1 || remotes[0].FetchURL != sshURL {
		t.Fatalf("expected .git/config remote URL untouched (%s), got %+v", sshURL, remotes)
	}
}
