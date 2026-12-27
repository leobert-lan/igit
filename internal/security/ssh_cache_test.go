package security

import (
	"path/filepath"
	"testing"
)

func TestSSHPassphraseCacheLifecycle(t *testing.T) {
	c := NewSSHPassphraseCache()
	keyPath := filepath.Join("/tmp", "ssh_test", "id_ed25519")

	c.Set(keyPath, "GitHub.com", "pass-1")
	if got, ok := c.Get(keyPath); !ok || got != "pass-1" {
		t.Fatalf("Get failed: got=%q ok=%v", got, ok)
	}
	if k, got, ok := c.LookupByHost("github.com"); !ok || k != NormalizeSSHKeyID(keyPath) || got != "pass-1" {
		t.Fatalf("LookupByHost failed: k=%q got=%q ok=%v", k, got, ok)
	}

	// 覆盖更新
	c.Set(keyPath, "github.com", "pass-2")
	if got, ok := c.Get(keyPath); !ok || got != "pass-2" {
		t.Fatalf("updated Get failed: got=%q ok=%v", got, ok)
	}

	// host 兜底键
	c.Set("", "gitea.local", "host-pass")
	if k, got, ok := c.LookupByHost("gitea.local"); !ok || k != "host:gitea.local" || got != "host-pass" {
		t.Fatalf("host fallback lookup failed: k=%q got=%q ok=%v", k, got, ok)
	}

	if keys := c.ListKeys(); len(keys) != 2 {
		t.Fatalf("expected 2 cached keys, got %v", keys)
	}

	if !c.Delete(keyPath) || c.Has(keyPath) {
		t.Fatalf("Delete failed")
	}
	c.ClearAll()
	if keys := c.ListKeys(); len(keys) != 0 {
		t.Fatalf("expected 0 keys after ClearAll, got %v", keys)
	}
}
