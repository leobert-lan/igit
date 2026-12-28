package gittransport

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMaybeHandleAskPassNoSideEffectsWithoutEnv(t *testing.T) {
	t.Setenv(EnvAskPassMode, "")
	t.Setenv(LegacyEnvAskPassMode, "")

	var out, errBuf bytes.Buffer
	// 即使参数长得像 git 提示，没有环境变量触发也绝不劫持宿主子命令
	handled, code := handleAskPassWithIO([]string{"Password for 'https://github.com':"}, &out, &errBuf)
	if handled || code != 0 || out.Len() != 0 || errBuf.Len() != 0 {
		t.Fatalf("expected no-op without env, got handled=%v code=%d out=%q err=%q", handled, code, out.String(), errBuf.String())
	}
}

func TestMaybeHandleAskPassProbeAndReplyModes(t *testing.T) {
	// 1. Probe 模式
	t.Setenv(EnvAskPassMode, "probe")
	var out, errBuf bytes.Buffer
	handled, code := handleAskPassWithIO([]string{"Enter passphrase for key '/Users/alice/.ssh/id_ed25519':"}, &out, &errBuf)
	if !handled || code != 1 || out.Len() != 0 {
		t.Fatalf("probe unexpected: handled=%v code=%d out=%q", handled, code, out.String())
	}
	if !strings.Contains(errBuf.String(), AskPassPromptMarker+"Enter passphrase for key '/Users/alice/.ssh/id_ed25519':") {
		t.Fatalf("probe stderr missing marker: %q", errBuf.String())
	}

	// 2. Reply 模式（用户名 / 令牌 / SSH 口令 / 未知指纹确认）
	t.Setenv(EnvAskPassMode, "reply")
	t.Setenv(envAuthUser, "alice")
	t.Setenv(envAuthToken, "tok_xyz")
	t.Setenv(envSSHPassphrase, "ssh_secret")

	out.Reset()
	errBuf.Reset()
	handled, code = handleAskPassWithIO([]string{"Username for 'https://github.com':"}, &out, &errBuf)
	if !handled || code != 0 || out.String() != "alice" {
		t.Fatalf("username reply failed: handled=%v code=%d out=%q", handled, code, out.String())
	}

	out.Reset()
	errBuf.Reset()
	handled, code = handleAskPassWithIO([]string{"Password for 'https://alice@github.com':"}, &out, &errBuf)
	if !handled || code != 0 || out.String() != "tok_xyz" {
		t.Fatalf("token reply failed: handled=%v code=%d out=%q", handled, code, out.String())
	}

	out.Reset()
	errBuf.Reset()
	handled, code = handleAskPassWithIO([]string{"Enter passphrase for key '/tmp/k':"}, &out, &errBuf)
	if !handled || code != 0 || out.String() != "ssh_secret" {
		t.Fatalf("passphrase reply failed: handled=%v code=%d out=%q", handled, code, out.String())
	}

	// 未知主机指纹提示绝不回填密码，应打 probe 标记并 exit 1
	out.Reset()
	errBuf.Reset()
	handled, code = handleAskPassWithIO([]string{"Are you sure you want to continue connecting (yes/no/[fingerprint])?"}, &out, &errBuf)
	if !handled || code != 1 || out.Len() != 0 || !strings.Contains(errBuf.String(), AskPassPromptMarker) {
		t.Fatalf("host key prompt must fail safely: handled=%v code=%d out=%q err=%q", handled, code, out.String(), errBuf.String())
	}
}

func TestClassifyErrorAllKinds(t *testing.T) {
	baseErr := errors.New("exit status 128")
	cases := []struct {
		name       string
		err        error
		output     string
		isHTTPS    bool
		wantKind   TransportErrorKind
		wantKey    string
		wantStatus int
	}{
		{
			name:     "deadline exceeded -> unreachable",
			err:      context.DeadlineExceeded,
			output:   "killed",
			isHTTPS:  true,
			wantKind: ErrKindUnreachable,
		},
		{
			name:     "dns failure -> unreachable",
			err:      baseErr,
			output:   "fatal: unable to access 'https://no-such.local/a.git/': Could not resolve host: no-such.local",
			isHTTPS:  true,
			wantKind: ErrKindUnreachable,
		},
		{
			name:       "https 401 -> auth_https",
			err:        baseErr,
			output:     "fatal: Authentication failed for 'https://github.com/a/b.git/' (returned error: 401)",
			isHTTPS:    true,
			wantKind:   ErrKindAuthHTTPS,
			wantStatus: 401,
		},
		{
			name:     "ssh passphrase probe -> auth_ssh_passphrase",
			err:      baseErr,
			output:   AskPassPromptMarker + "Enter passphrase for key '/Users/alice/.ssh/id_ed25519':\ngit@github.com: Permission denied (publickey).",
			isHTTPS:  false,
			wantKind: ErrKindAuthSSHPassphrase,
			wantKey:  "/Users/alice/.ssh/id_ed25519",
		},
		{
			name:     "ssh key denied without passphrase -> auth_ssh_key",
			err:      baseErr,
			output:   "git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.",
			isHTTPS:  false,
			wantKind: ErrKindAuthSSHKey,
		},
		{
			name:     "ssh unknown host key -> ssh_host_key_unknown",
			err:      baseErr,
			output:   AskPassPromptMarker + "The authenticity of host '192.0.2.10' can't be established. Are you sure you want to continue connecting (yes/no/[fingerprint])?\nHost key verification failed.",
			isHTTPS:  false,
			wantKind: ErrKindSSHHostKeyUnknown,
		},
		{
			name:       "androidgit 507 -> storage_full_507",
			err:        baseErr,
			output:     "error: RPC failed; HTTP 507 curl 22 The requested URL returned error: 507",
			isHTTPS:    true,
			wantKind:   ErrKindStorageFull507,
			wantStatus: 507,
		},
		{
			name:     "self-signed cert -> tls_untrusted",
			err:      baseErr,
			output:   "fatal: unable to access 'https://192.0.2.10/gitea/a/b.git/': SSL certificate problem: self signed certificate",
			isHTTPS:  true,
			wantKind: ErrKindTLSUntrusted,
		},
		{
			name:     "non-fast-forward -> non_fast_forward",
			err:      baseErr,
			output:   "! [rejected] main -> main (non-fast-forward)",
			isHTTPS:  true,
			wantKind: ErrKindNonFastForward,
		},
		{
			name:     "merge conflict -> conflict",
			err:      baseErr,
			output:   "CONFLICT (content): Merge conflict in README.md\nAutomatic merge failed; fix conflicts and then commit the result.",
			isHTTPS:  false,
			wantKind: ErrKindConflict,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			te := ClassifyError(tc.err, tc.output, tc.isHTTPS)
			if te == nil {
				t.Fatal("expected non-nil TransportError")
			}
			if te.Kind != tc.wantKind {
				t.Fatalf("Kind=%q want %q (msg=%q)", te.Kind, tc.wantKind, te.Message)
			}
			if tc.wantKey != "" && te.SSHKeyPath != tc.wantKey {
				t.Fatalf("SSHKeyPath=%q want %q", te.SSHKeyPath, tc.wantKey)
			}
			if tc.wantStatus != 0 && te.HTTPStatus != tc.wantStatus {
				t.Fatalf("HTTPStatus=%d want %d", te.HTTPStatus, tc.wantStatus)
			}
			if strings.Contains(te.Message, AskPassPromptMarker) {
				t.Fatalf("Message leaked internal probe marker: %q", te.Message)
			}
		})
	}
}

func TestBuildProbeSSHCommandRespectsUserEnvAndNoBatchMode(t *testing.T) {
	if got := BuildProbeSSHCommand("git", 5, []string{"GIT_SSH_COMMAND=ssh -i /custom/key"}); got != "" {
		t.Fatalf("must not override existing GIT_SSH_COMMAND, got %q", got)
	}
	cmd := BuildProbeSSHCommand("git", 5, []string{"PATH=/usr/bin"})
	if !strings.Contains(cmd, "-o ConnectTimeout=5") {
		t.Fatalf("expected ConnectTimeout=5, got %q", cmd)
	}
	if strings.Contains(strings.ToLower(cmd), "batchmode") {
		t.Fatalf("must NEVER inject BatchMode=yes, got %q", cmd)
	}
}

func TestExpandNoProxyAndMergeEnv(t *testing.T) {
	base := []string{"NO_PROXY=localhost,127.0.0.1", "GIT_TERMINAL_PROMPT=1"}
	expanded := ExpandNoProxy(base, map[string]string{"NO_PROXY": "192.0.2.10,localhost"})
	if expanded["NO_PROXY"] != "localhost,127.0.0.1,192.0.2.10" {
		t.Fatalf("unexpected merged NO_PROXY: %q", expanded["NO_PROXY"])
	}
	merged := MergeEnv(base, map[string]string{"GIT_TERMINAL_PROMPT": "0", "NO_PROXY": expanded["NO_PROXY"]})
	count := 0
	for _, kv := range merged {
		if strings.HasPrefix(kv, "GIT_TERMINAL_PROMPT=") {
			count++
			if kv != "GIT_TERMINAL_PROMPT=0" {
				t.Fatalf("unexpected prompt env: %s", kv)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 GIT_TERMINAL_PROMPT, got %d", count)
	}
}

func TestProbeGitRemoteAndPushFetchEndToEnd(t *testing.T) {
	gitExe := ResolveGit("")
	if gitExe == "" {
		t.Skip("git binary not available")
	}

	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "remote.git")
	workDir := filepath.Join(tmp, "work")
	if err := os.MkdirAll(bareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	run := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command(gitExe, append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
		return strings.TrimSpace(string(out))
	}

	run(bareDir, "init", "--bare")
	run(workDir, "init", "-b", "main")
	run(workDir, "config", "user.name", "Tester")
	run(workDir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(workDir, "doc.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(workDir, "add", "doc.md")
	run(workDir, "commit", "-m", "initial")
	headSHA := run(workDir, "rev-parse", "HEAD")
	run(workDir, "remote", "add", "origin", bareDir)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. 远端空仓探活：Reachable=true, RepoExists=true, BranchExists=false, RemoteHeadSHA=""
	prEmpty, err := ProbeGitRemote(ctx, workDir, gitExe, "origin", "main", AuthContext{}, false)
	if err != nil {
		t.Fatalf("ProbeGitRemote empty failed: %v", err)
	}
	if !prEmpty.Reachable || !prEmpty.RepoExists || prEmpty.BranchExists || prEmpty.RemoteHeadSHA != "" {
		t.Fatalf("unexpected empty probe result: %+v", prEmpty)
	}

	// 2. PushRefspecs 推送 main
	if _, err := PushRefspecs(ctx, workDir, gitExe, "origin", []string{"refs/heads/main:refs/heads/main"}, nil, AuthContext{}, false); err != nil {
		t.Fatalf("PushRefspecs failed: %v", err)
	}

	// 3. 推送后探活：准确返回 RemoteHeadSHA == headSHA
	prAfter, err := ProbeGitRemote(ctx, workDir, gitExe, "origin", "main", AuthContext{}, false)
	if err != nil {
		t.Fatalf("ProbeGitRemote after push failed: %v", err)
	}
	if !prAfter.Reachable || !prAfter.RepoExists || !prAfter.BranchExists || prAfter.RemoteHeadSHA != headSHA {
		t.Fatalf("unexpected probe after push: %+v (want sha=%s)", prAfter, headSHA)
	}

	// 4. Fetch 验证
	if _, err := Fetch(ctx, workDir, gitExe, "origin", nil, true, AuthContext{}, false); err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}

	// 5. 不存在的本地裸仓路径探活：RepoExists=false
	prMissing, err := ProbeGitRemote(ctx, workDir, gitExe, filepath.Join(tmp, "does-not-exist.git"), "main", AuthContext{}, false)
	if err == nil || prMissing.RepoExists {
		t.Fatalf("expected missing repo error & RepoExists=false, got res=%+v err=%v", prMissing, err)
	}
}
