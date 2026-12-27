package gitinfo

import (
	"strings"
	"testing"
)

func TestClassifyGitAuthError(t *testing.T) {
	cases := []struct {
		name     string
		output   string
		isHTTPS  bool
		wantOK   bool
		wantKind AuthFailureKind
		wantPrm  string
	}{
		{
			name:     "https terminal prompts disabled",
			output:   "push 失败: fatal: could not read Username for 'https://github.com': terminal prompts disabled",
			isHTTPS:  true,
			wantOK:   true,
			wantKind: AuthFailureHTTPS,
		},
		{
			name:     "https 401 auth failed",
			output:   "fetch 失败: remote: HTTP Basic: Access denied. fatal: Authentication failed for 'https://gitlab.example.com/a/b.git/'",
			isHTTPS:  true,
			wantOK:   true,
			wantKind: AuthFailureHTTPS,
		},
		{
			name:     "ssh passphrase via askpass probe",
			output:   "push 失败: [IGIT_ASKPASS_PROMPT]Enter passphrase for key '/Users/demo/.ssh/id_ed25519':\ngit@github.com: Permission denied (publickey).",
			isHTTPS:  false,
			wantOK:   true,
			wantKind: AuthFailureSSHPassphrase,
			wantPrm:  "Enter passphrase for key '/Users/demo/.ssh/id_ed25519':",
		},
		{
			name:     "ssh host key verification should not trigger password modal",
			output:   "push 失败: [IGIT_ASKPASS_PROMPT]The authenticity of host 'example.com' can't be established. Are you sure you want to continue connecting (yes/no/[fingerprint])?\nHost key verification failed.",
			isHTTPS:  false,
			wantOK:   false,
			wantKind: AuthFailureNone,
		},
		{
			name:     "non-fast-forward reject is not auth error",
			output:   "push 失败: ! [rejected] main -> main (non-fast-forward)",
			isHTTPS:  true,
			wantOK:   false,
			wantKind: AuthFailureNone,
		},
		{
			name:     "dns error is not auth error",
			output:   "fetch 失败: fatal: unable to access 'https://no-such-host.local/a.git/': Could not resolve host: no-such-host.local",
			isHTTPS:  true,
			wantOK:   false,
			wantKind: AuthFailureNone,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, ok := ClassifyGitAuthError(tc.output, tc.isHTTPS)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want %v (info=%+v)", ok, tc.wantOK, info)
			}
			if info.Kind != tc.wantKind {
				t.Fatalf("kind=%q want %q", info.Kind, tc.wantKind)
			}
			if tc.wantPrm != "" && info.Prompt != tc.wantPrm {
				t.Fatalf("prompt=%q want %q", info.Prompt, tc.wantPrm)
			}
			if strings.Contains(info.Detail, askPassPromptMarker) {
				t.Fatalf("detail leaked internal marker: %q", info.Detail)
			}
		})
	}
}

func TestBuildAuthGitPrefixArgsAndSanitize(t *testing.T) {
	args := buildAuthGitPrefixArgs(GitAuthContext{
		User:      "newuser",
		Token:     "tok123",
		RemoteURL: "https://olduser@example.com/org/repo.git",
	}, true)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-c credential.helper=") {
		t.Fatalf("expected credential.helper override, got %v", args)
	}
	if !strings.Contains(joined, "url.https://newuser@example.com/org/repo.git.insteadOf=https://olduser@example.com/org/repo.git") {
		t.Fatalf("expected insteadOf user override, got %v", args)
	}

	cleaned := sanitizeAuthLeak("fatal: token tok123 and pass mypass failed", "tok123", "mypass")
	if strings.Contains(cleaned, "tok123") || strings.Contains(cleaned, "mypass") {
		t.Fatalf("secret leaked after sanitize: %q", cleaned)
	}
}

func TestMergeEnvReplacesDuplicateKeys(t *testing.T) {
	base := []string{"PATH=/usr/bin", "GIT_TERMINAL_PROMPT=1", "DISPLAY=:99"}
	got := mergeEnv(base, map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GCM_INTERACTIVE":     "never",
	})
	promptCount := 0
	for _, kv := range got {
		if strings.HasPrefix(kv, "GIT_TERMINAL_PROMPT=") {
			promptCount++
			if kv != "GIT_TERMINAL_PROMPT=0" {
				t.Fatalf("unexpected prompt env: %s", kv)
			}
		}
	}
	if promptCount != 1 {
		t.Fatalf("expected exactly 1 GIT_TERMINAL_PROMPT, got %d in %v", promptCount, got)
	}
}
