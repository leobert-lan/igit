package gitinfo

import (
	"path/filepath"
	"testing"
)

func TestExtractSSHKeyPath(t *testing.T) {
	cases := []struct {
		name   string
		prompt string
		detail string
		want   string
	}{
		{
			name:   "openssh single quoted",
			prompt: "Enter passphrase for key '/Users/alice/.ssh/id_ed25519':",
			want:   "/Users/alice/.ssh/id_ed25519",
		},
		{
			name:   "openssh double quoted in detail",
			detail: `Enter passphrase for key "/home/bob/.ssh/id_rsa":`,
			want:   "/home/bob/.ssh/id_rsa",
		},
		{
			name:   "ssh-add unquoted",
			prompt: "Enter passphrase for /Users/alice/.ssh/work_key:",
			want:   "/Users/alice/.ssh/work_key",
		},
		{
			name:   "windows path",
			prompt: `Enter passphrase for key 'C:\Users\alice\.ssh\id_ed25519':`,
			want:   `C:\Users\alice\.ssh\id_ed25519`,
		},
		{
			name:   "plain ssh password without key",
			prompt: "git@github.com's password:",
			want:   "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractSSHKeyPath(tc.prompt, tc.detail); got != tc.want {
				t.Fatalf("ExtractSSHKeyPath(%q, %q) = %q, want %q", tc.prompt, tc.detail, got, tc.want)
			}
		})
	}
}

func TestClassifyGitAuthErrorExtractsSSHKeyPath(t *testing.T) {
	out := "[IGIT_ASKPASS_PROMPT]Enter passphrase for key '/Users/alice/.ssh/id_ed25519':\ngit@github.com: Permission denied (publickey)."
	info, ok := ClassifyGitAuthError(out, false)
	if !ok || info.Kind != AuthFailureSSHPassphrase {
		t.Fatalf("expected ssh_passphrase failure, got ok=%v info=%+v", ok, info)
	}
	if info.SSHKeyPath != "/Users/alice/.ssh/id_ed25519" {
		t.Fatalf("expected extracted key path, got %q", info.SSHKeyPath)
	}
}

func TestRewriteRemoteURLProtocol(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		target  string
		baseURL string
		want    string
		wantOK  bool
	}{
		{
			name:    "github ssh scp to https",
			raw:     "git@github.com:leobert/igit.git",
			target:  "https",
			baseURL: "https://github.com",
			want:    "https://github.com/leobert/igit.git",
			wantOK:  true,
		},
		{
			name:    "github https to ssh",
			raw:     "https://github.com/leobert/igit.git",
			target:  "ssh",
			baseURL: "https://github.com",
			want:    "git@github.com:leobert/igit.git",
			wantOK:  true,
		},
		{
			name:    "gitea ssh custom port to subpath http",
			raw:     "ssh://git@192.168.0.119:2222/leobert/igit.git",
			target:  "https",
			baseURL: "http://192.168.0.119/gitea",
			want:    "http://192.168.0.119/gitea/leobert/igit.git",
			wantOK:  true,
		},
		{
			name:    "gitea subpath http back to ssh strips subpath",
			raw:     "http://192.168.0.119/gitea/leobert/igit.git",
			target:  "ssh",
			baseURL: "http://192.168.0.119/gitea",
			want:    "git@192.168.0.119:leobert/igit.git",
			wantOK:  true,
		},
		{
			name:   "local bare path cannot rewrite",
			raw:    filepath.Join("/tmp", "bare.git"),
			target: "https",
			want:   "",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := RewriteRemoteURLProtocol(tc.raw, tc.target, tc.baseURL)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("RewriteRemoteURLProtocol(%q, %q, %q) = (%q, %v), want (%q, %v)",
					tc.raw, tc.target, tc.baseURL, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
