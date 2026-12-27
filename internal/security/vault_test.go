package security

import (
	"errors"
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

	// 初始化主密码保护
	hdr, err := sess.InitProtected("pass-1234", 15)
	if err != nil {
		t.Fatalf("InitProtected failed: %v", err)
	}
	if !hdr.IsInitialized() || !hdr.IsProtected() {
		t.Fatalf("expected initialized protected header, got %+v", hdr)
	}

	// 加密两条密钥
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

	// 锁定后拒绝解密
	sess.Lock()
	if _, err := sess.OpenSecret(hdr, c1); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked after Lock, got %v", err)
	}

	// 错误密码失败
	if err := sess.UnlockWithPassword(hdr, "wrong-pass"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("expected ErrVaultWrongPassword, got %v", err)
	}

	// 正确密码解锁并还原密钥
	if err := sess.UnlockWithPassword(hdr, "pass-1234"); err != nil {
		t.Fatalf("UnlockWithPassword failed: %v", err)
	}
	p1, err := sess.OpenSecret(hdr, c1)
	if err != nil || p1 != "ghp_secret_one" {
		t.Fatalf("OpenSecret 1 got (%q, %v)", p1, err)
	}

	// 修改主密码：无需重加密已有密文 c1/c2
	hdr2, err := sess.ChangePassword(hdr, "pass-1234", "new-pass-9999")
	if err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}
	sess.Lock()
	if err := sess.UnlockWithPassword(hdr2, "pass-1234"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("old password should fail after change, got %v", err)
	}
	if err := sess.UnlockWithPassword(hdr2, "new-pass-9999"); err != nil {
		t.Fatalf("new password unlock failed: %v", err)
	}
	if p2, err := sess.OpenSecret(hdr2, c2); err != nil || p2 != "gitee_secret_two" {
		t.Fatalf("c2 should remain decryptable after password change, got (%q, %v)", p2, err)
	}

	// 关闭保护模式 -> 必须验证当前主密码
	if _, err := sess.DisableProtection(hdr2, "wrong"); !errors.Is(err, ErrVaultWrongPassword) {
		t.Fatalf("DisableProtection should reject wrong password, got %v", err)
	}
	hdrUnprot, err := sess.DisableProtection(hdr2, "new-pass-9999")
	if err != nil {
		t.Fatalf("DisableProtection failed: %v", err)
	}
	if hdrUnprot.IsProtected() {
		t.Fatalf("expected unprotected mode")
	}

	// 全新会话在关闭保护模式下应免密自动解封且能解密原有密文
	freshSess := NewVaultSession()
	if p1Fresh, err := freshSess.OpenSecret(hdrUnprot, c1); err != nil || p1Fresh != "ghp_secret_one" {
		t.Fatalf("unprotected auto-unlock failed: (%q, %v)", p1Fresh, err)
	}

	// 重新开启保护模式 -> 再次要求主密码，且旧密文依然有效
	hdrReprot, err := freshSess.EnableProtection(hdrUnprot, "reprotect-777", 10)
	if err != nil {
		t.Fatalf("EnableProtection failed: %v", err)
	}
	freshSess.Lock()
	if _, err := freshSess.OpenSecret(hdrReprot, c1); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked after re-enabling protection, got %v", err)
	}
	if err := freshSess.UnlockWithPassword(hdrReprot, "reprotect-777"); err != nil {
		t.Fatalf("Unlock after re-enable failed: %v", err)
	}
	if p2Reprot, err := freshSess.OpenSecret(hdrReprot, c2); err != nil || p2Reprot != "gitee_secret_two" {
		t.Fatalf("c2 should decrypt after re-enable, got (%q, %v)", p2Reprot, err)
	}
}

func TestVaultAutoLockTTL(t *testing.T) {
	withFastKDF(t)

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	sess := NewVaultSession()
	sess.nowFn = func() time.Time { return now }

	hdr, err := sess.InitProtected("ttl-pass", 5)
	if err != nil {
		t.Fatalf("InitProtected failed: %v", err)
	}
	enc, err := sess.SealSecret(hdr, "my-secret")
	if err != nil {
		t.Fatalf("SealSecret failed: %v", err)
	}

	// 4 分钟内仍处于解锁态且访问刷新 lastUsedAt
	now = now.Add(4 * time.Minute)
	if _, err := sess.OpenSecret(hdr, enc); err != nil {
		t.Fatalf("expected unlocked at 4m, got %v", err)
	}

	// 再过 4 分钟（距上次访问 4m，总计 8m）仍应解锁
	now = now.Add(4 * time.Minute)
	if st := sess.Status(hdr); !st.Unlocked || st.RemainingSeconds <= 0 {
		t.Fatalf("expected still unlocked after sliding window refresh, got %+v", st)
	}

	// 再过 6 分钟（距上次访问 6m > 5m）应自动锁定
	now = now.Add(6 * time.Minute)
	if st := sess.Status(hdr); st.Unlocked {
		t.Fatalf("expected auto-locked after idle TTL, got %+v", st)
	}
	if _, err := sess.OpenSecret(hdr, enc); !errors.Is(err, ErrVaultLocked) {
		t.Fatalf("expected ErrVaultLocked after idle TTL, got %v", err)
	}
}

func TestVaultLegacyFallback(t *testing.T) {
	sess := NewVaultSession()
	legacyEnc, err := Encrypt("legacy-pat-token")
	if err != nil {
		t.Fatalf("legacy Encrypt failed: %v", err)
	}
	// 即便没有初始化保险库，旧密文仍可正常回退解密
	got, err := sess.OpenSecret(nil, legacyEnc)
	if err != nil || got != "legacy-pat-token" {
		t.Fatalf("expected legacy fallback decrypt, got (%q, %v)", got, err)
	}
}
