package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/leobert-lan/igit/internal/security"
)

func TestProviderProfileCRUDAndMatching(t *testing.T) {
	c := Default()
	c.UpsertProvider(ProviderProfile{
		ID:       "github",
		Type:     ProviderGitHub,
		Username: "alice",
	})
	c.UpsertProvider(ProviderProfile{
		ID:       "gitea-private",
		Name:     "Private Gitea",
		Type:     ProviderGitea,
		BaseURL:  "http://192.0.2.50:3000/",
		Username: "alice",
	})
	c.UpsertProvider(ProviderProfile{
		ID:       "android",
		Name:     "Pixel 摆渡机",
		Type:     ProviderAndroidGit,
		BaseURL:  "http://192.0.2.20:8080",
		Username: "admin",
	})

	if p, ok := c.FindProvider("android"); !ok || p.Type != ProviderAndroidGit || !p.ShouldSyncerMeta() {
		t.Fatalf("FindProvider(android) unexpected: %+v, %v", p, ok)
	}
	if p, ok := c.FindProvider("gitea"); !ok || p.ID != "gitea-private" || !p.ShouldAutoCreateOrg() {
		t.Fatalf("FindProvider(gitea) unexpected: %+v, %v", p, ok)
	}

	// 同 IP 不同端口区分 Gitea 与 AndroidGit
	c.UpsertProvider(ProviderProfile{
		ID:      "android-same-ip",
		Type:    ProviderAndroidGit,
		BaseURL: "http://192.0.2.50:8080",
	})
	if m, ok := c.MatchProviderForRemoteURL("http://192.0.2.50:8080/software/demo.git"); !ok || m.ID != "android-same-ip" {
		t.Fatalf("expected port-exact match android-same-ip, got %+v (%v)", m, ok)
	}
	if m, ok := c.MatchProviderForRemoteURL("http://192.0.2.50:3000/software/demo.git"); !ok || m.ID != "gitea-private" {
		t.Fatalf("expected port-exact match gitea-private, got %+v (%v)", m, ok)
	}
	if m, ok := c.MatchProviderForRemoteURL("git@github.com:alice/igit.git"); !ok || m.Type != ProviderGitHub {
		t.Fatalf("expected SSH github match, got %+v (%v)", m, ok)
	}

	// Save & Load 持久化校验与最小权限 (0700/0600) 校验
	subDir := filepath.Join(t.TempDir(), "secure-home")
	tmp := filepath.Join(subDir, "config.json")
	c.Vault = &security.VaultHeader{
		Version:         1,
		Mode:            security.VaultModeProtected,
		WrappedDEK:      "wrapped",
		VerifyTag:       "tag",
		AutoLockMinutes: 15,
	}
	if err := Save(tmp, c); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(tmp); err != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("config.json must be 0600 (no group/other access), got mode=%v err=%v", fi.Mode().Perm(), err)
		}
		if di, err := os.Stat(subDir); err != nil || di.Mode().Perm()&0o077 != 0 {
			t.Fatalf("config dir must be 0700 (no group/other access), got mode=%v err=%v", di.Mode().Perm(), err)
		}
	}
	loaded, err := Load(tmp)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.Vault == nil || !loaded.Vault.IsProtected() || len(loaded.Providers) != 4 {
		t.Fatalf("loaded config mismatch: vault=%+v providers=%d", loaded.Vault, len(loaded.Providers))
	}
	if !loaded.DeleteProvider("android-same-ip") || len(loaded.Providers) != 3 {
		t.Fatalf("DeleteProvider failed")
	}
}

func TestProviderSubpathAndSSHMatching(t *testing.T) {
	c := Default()
	c.UpsertProvider(ProviderProfile{
		ID:      "gitea",
		Type:    ProviderGitea,
		BaseURL: "http://192.0.2.10:80/gitea/api/v1/",
	})
	p, ok := c.FindProvider("gitea")
	if !ok || p.BaseURL != "http://192.0.2.10/gitea" || !p.ShouldBypassProxy() {
		t.Fatalf("expected normalized base_url http://192.0.2.10/gitea & bypass_proxy=true, got %+v (%v)", p, ok)
	}

	// 同主机 /gitea/ 应命中，/sync/repo/ 不应误命中 Gitea
	if m, ok := c.MatchProviderForRemoteURL("http://192.0.2.10/gitea/alice/igit.git"); !ok || m.ID != "gitea" {
		t.Fatalf("expected /gitea/ remote to match gitea, got %+v (%v)", m, ok)
	}
	if m, ok := c.MatchProviderForRemoteURL("http://192.0.2.10/sync/repo/demo.git"); ok {
		t.Fatalf("expected /sync/repo/ on same host NOT to match /gitea profile, got %+v", m)
	}
	// 自定义 SSH 端口 ssh://git@192.0.2.10:2222/alice/igit.git 应按 host 命中
	if m, ok := c.MatchProviderForRemoteURL("ssh://git@192.0.2.10:2222/alice/igit.git"); !ok || m.ID != "gitea" {
		t.Fatalf("expected ssh://:2222 remote to match gitea, got %+v (%v)", m, ok)
	}
}
