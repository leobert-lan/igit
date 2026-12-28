package vault

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func withFastKDF(t *testing.T) {
	t.Helper()
	orig := defaultIterations
	defaultIterations = 10000
	t.Cleanup(func() { defaultIterations = orig })
}

func TestVaultProtectedLifecycleAndEnvelopeStability(t *testing.T) {
	withFastKDF(t)

	sess := NewVaultSession()
	st := sess.Status(nil)
	if st.Initialized || !st.Protected || st.Unlocked {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	hdr, err := sess.InitProtected("pass-1234", 15)
	if err != nil {
		t.Fatalf("InitProtected failed: %v", err)
	}
	if !hdr.IsInitialized() || !hdr.IsProtected() {
		t.Fatalf("expected initialized protected header, got %+v", hdr)
	}

	c1, err := sess.SealSecret(hdr, "ghp_secret_one")
	if err != nil {
		t.Fatalf("SealSecret 1 failed: %v", err)
	}
	if !IsVaultCiphertext(c1) || strings.Contains(c1, "ghp_secret_one") {
		t.Fatalf("unexpected ciphertext format: %q", c1)
	}
	c2, err := sess.SealSecret(hdr, "gitee_secret_two")
	if err != nil {
		t.Fatalf("SealSecret 2 failed: %v", err)
	}

	sess.Lock()
	if _, err := sess.OpenSecret(hdr, c1); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked after Lock, got %v", err)
	}
	if err := sess.UnlockWithPassword(hdr, "wrong-pass"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("expected ErrVaultWrongPassword, got %v", err)
	}
	if err := sess.UnlockWithPassword(hdr, "pass-1234"); err != nil {
		t.Fatalf("UnlockWithPassword failed: %v", err)
	}
	if p1, err := sess.OpenSecret(hdr, c1); err != nil || p1 != "ghp_secret_one" {
		t.Fatalf("OpenSecret 1 got (%q, %v)", p1, err)
	}

	// 修改密码不重加密密文，且 VerifyTag 稳定
	hdr2, err := sess.ChangePassword(hdr, "pass-1234", "new-pass-9999")
	if err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}
	sess.Lock()
	if err := sess.UnlockWithPassword(hdr2, "new-pass-9999"); err != nil {
		t.Fatalf("new password unlock failed: %v", err)
	}
	if p2, err := sess.OpenSecret(hdr2, c2); err != nil || p2 != "gitee_secret_two" {
		t.Fatalf("c2 failed after password change: (%q, %v)", p2, err)
	}

	// 重建保险库后 VerifyTag 变化，旧内存会话应自动失效
	freshInitSess := NewVaultSession()
	rebuiltHdr, err := freshInitSess.InitProtected("brand-new", 15)
	if err != nil {
		t.Fatalf("rebuild failed: %v", err)
	}
	if st := sess.Status(rebuiltHdr); st.Unlocked {
		t.Fatalf("session unlocked for old VerifyTag must not remain unlocked for rebuilt vault")
	}

	// 关闭保护与重新开启保护
	hdrUnprot, err := sess.DisableProtection(hdr2, "new-pass-9999")
	if err != nil {
		t.Fatalf("DisableProtection failed: %v", err)
	}
	freshSess := NewVaultSession()
	if p1Fresh, err := freshSess.OpenSecret(hdrUnprot, c1); err != nil || p1Fresh != "ghp_secret_one" {
		t.Fatalf("unprotected auto-unlock failed: (%q, %v)", p1Fresh, err)
	}
	hdrReprot, err := freshSess.EnableProtection(hdrUnprot, "reprotect-777", 10)
	if err != nil {
		t.Fatalf("EnableProtection failed: %v", err)
	}
	freshSess.Lock()
	if err := freshSess.UnlockWithPassword(hdrReprot, "reprotect-777"); err != nil {
		t.Fatalf("Unlock after re-enable failed: %v", err)
	}
	if p2Reprot, err := freshSess.OpenSecret(hdrReprot, c2); err != nil || p2Reprot != "gitee_secret_two" {
		t.Fatalf("c2 decrypt after re-enable failed: (%q, %v)", p2Reprot, err)
	}
}

func TestVaultAutoLockTTL(t *testing.T) {
	withFastKDF(t)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	sess := NewVaultSession()
	sess.nowFn = func() time.Time { return now }

	hdr, err := sess.InitProtected("ttl-pass", 5)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := sess.SealSecret(hdr, "my-secret")
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(4 * time.Minute)
	if _, err := sess.OpenSecret(hdr, enc); err != nil {
		t.Fatalf("expected unlocked at 4m: %v", err)
	}
	now = now.Add(6 * time.Minute)
	if _, err := sess.OpenSecret(hdr, enc); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked after idle TTL, got %v", err)
	}
}

func TestLegacyCryptoAndSSHCache(t *testing.T) {
	enc, err := EncryptLegacy("legacy-tok")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := DecryptLegacy(enc)
	if err != nil || dec != "legacy-tok" {
		t.Fatalf("DecryptLegacy failed: (%q, %v)", dec, err)
	}
	sess := NewVaultSession()
	if got, err := sess.OpenSecret(nil, enc); err != nil || got != "legacy-tok" {
		t.Fatalf("OpenSecret legacy fallback failed: (%q, %v)", got, err)
	}

	c := NewSSHPassphraseCache()
	keyPath := filepath.Join("/tmp", "ssh_test", "id_ed25519")
	c.Set(keyPath, "GitHub.com", "pass-1")
	if k, got, ok := c.LookupByHost("github.com"); !ok || k != NormalizeSSHKeyID(keyPath) || got != "pass-1" {
		t.Fatalf("LookupByHost failed: k=%q got=%q ok=%v", k, got, ok)
	}
	c.ClearAll()
	if len(c.ListKeys()) != 0 {
		t.Fatalf("expected empty cache after ClearAll")
	}
}
