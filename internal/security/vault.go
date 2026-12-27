package security

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// VaultMode 标识保险库保护模式。
type VaultMode string

const (
	VaultModeProtected   VaultMode = "protected"
	VaultModeUnprotected VaultMode = "unprotected"

	VaultHeaderVersion      = 1
	VaultKDFPBKDF2SHA256    = "pbkdf2-sha256"
	DefaultPBKDF2Iterations = 600000
	DefaultAutoLockMinutes  = 15

	vaultCipherPrefix = "v1:"
	vaultVerifyPlain  = "igit-vault-verify-v1"
	vaultDEKSize      = 32
	vaultSaltSize     = 16
)

var (
	ErrVaultUninitialized = errors.New("密钥保险库尚未初始化")
	ErrVaultLocked        = errors.New("密钥保险库已锁定，请先输入主密码解锁")
	ErrVaultWrongPassword = errors.New("主密码不正确")
	ErrVaultInvalidHeader = errors.New("密钥保险库配置损坏")
)

// defaultIterations 允许单测按需调小迭代次数，生产默认严格为 600,000。
var defaultIterations = DefaultPBKDF2Iterations

// VaultHeader 持久化在 config.json 中的信封加密头（绝不包含主密码或明文 DEK）。
type VaultHeader struct {
	Version         int       `json:"version"`
	Mode            VaultMode `json:"mode"`
	KDF             string    `json:"kdf,omitempty"`
	Iterations      int       `json:"iterations,omitempty"`
	Salt            string    `json:"salt,omitempty"`
	WrappedDEK      string    `json:"wrapped_dek"`
	VerifyTag       string    `json:"verify_tag"`
	AutoLockMinutes int       `json:"auto_lock_minutes"`
}

// Clone 深拷贝保险库头。
func (h *VaultHeader) Clone() *VaultHeader {
	if h == nil {
		return nil
	}
	cp := *h
	return &cp
}

// IsInitialized 判断保险库是否已初始化。
func (h *VaultHeader) IsInitialized() bool {
	return h != nil && strings.TrimSpace(h.WrappedDEK) != "" && strings.TrimSpace(h.VerifyTag) != ""
}

// IsProtected 判断保险库是否开启主密码保护（未初始化时默认视作开启保护）。
func (h *VaultHeader) IsProtected() bool {
	if h == nil || h.Mode == "" {
		return true
	}
	return h.Mode == VaultModeProtected
}

// VaultStatus 是返回给 REPL / GUI 的只读状态快照。
type VaultStatus struct {
	Initialized      bool      `json:"initialized"`
	Protected        bool      `json:"protected"`
	Unlocked         bool      `json:"unlocked"`
	Mode             VaultMode `json:"mode"`
	AutoLockMinutes  int       `json:"auto_lock_minutes"`
	RemainingSeconds int       `json:"remaining_seconds,omitempty"`
}

// Unlocker 抽象 DEK 解封策略，便于未来按需扩展本地生物识别等解锁器。
type Unlocker interface {
	Name() string
	Unlock(hdr *VaultHeader) ([]byte, error)
}

// PasswordUnlocker 使用用户主密码通过 PBKDF2-HMAC-SHA256 解封 DEK。
type PasswordUnlocker struct {
	Password string
}

func (u PasswordUnlocker) Name() string { return "password" }

func (u PasswordUnlocker) Unlock(hdr *VaultHeader) ([]byte, error) {
	if !hdr.IsInitialized() {
		return nil, ErrVaultUninitialized
	}
	if hdr.Mode != VaultModeProtected {
		return nil, fmt.Errorf("%w: 当前保险库并非密码保护模式", ErrVaultInvalidHeader)
	}
	if u.Password == "" {
		return nil, ErrVaultWrongPassword
	}
	kek, err := derivePasswordKEK(u.Password, hdr.Salt, hdr.Iterations)
	if err != nil {
		return nil, err
	}
	defer clear(kek)
	return unwrapAndVerifyDEK(kek, hdr)
}

// MachineUnlocker 在用户关闭保护模式时，使用本机特征派生密钥自动解封 DEK。
type MachineUnlocker struct{}

func (u MachineUnlocker) Name() string { return "machine" }

func (u MachineUnlocker) Unlock(hdr *VaultHeader) ([]byte, error) {
	if !hdr.IsInitialized() {
		return nil, ErrVaultUninitialized
	}
	if hdr.Mode != VaultModeUnprotected {
		return nil, ErrVaultLocked
	}
	kek := deriveMachineVaultKEK()
	defer clear(kek)
	dek, err := unwrapAndVerifyDEK(kek, hdr)
	if err != nil {
		return nil, fmt.Errorf("本机自动解封失败(可能跨设备迁移了配置): %w", err)
	}
	return dek, nil
}

// VaultSession 维护当前进程内的 DEK 解锁会话（纯内存，不落盘）。
type VaultSession struct {
	mu         sync.RWMutex
	dek        []byte
	verifyTag  string
	lastUsedAt time.Time
	nowFn      func() time.Time
}

// NewVaultSession 创建进程内保险库会话。
func NewVaultSession() *VaultSession {
	return &VaultSession{nowFn: time.Now}
}

func (s *VaultSession) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func normalizeAutoLock(min int) int {
	if min < 0 {
		return DefaultAutoLockMinutes
	}
	return min
}

// Status 返回保险库当前实时状态；若处于 unprotected 模式且已初始化，会自动视为已解锁。
func (s *VaultSession) Status(hdr *VaultHeader) VaultStatus {
	if !hdr.IsInitialized() {
		return VaultStatus{
			Initialized:     false,
			Protected:       true,
			Unlocked:        false,
			Mode:            VaultModeProtected,
			AutoLockMinutes: DefaultAutoLockMinutes,
		}
	}
	autoLock := normalizeAutoLock(hdr.AutoLockMinutes)
	if !hdr.IsProtected() {
		// 未开启保护时尝试静默确认本机解封可用
		unlocked := s.EnsureUnlocked(hdr) == nil
		return VaultStatus{
			Initialized:     true,
			Protected:       false,
			Unlocked:        unlocked,
			Mode:            VaultModeUnprotected,
			AutoLockMinutes: autoLock,
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.isCachedValidLocked(hdr) {
		s.clearLocked()
		return VaultStatus{
			Initialized:     true,
			Protected:       true,
			Unlocked:        false,
			Mode:            VaultModeProtected,
			AutoLockMinutes: autoLock,
		}
	}
	rem := 0
	if autoLock > 0 {
		ttl := time.Duration(autoLock) * time.Minute
		left := ttl - s.now().Sub(s.lastUsedAt)
		if left > 0 {
			rem = int(left.Seconds())
		}
	}
	return VaultStatus{
		Initialized:      true,
		Protected:        true,
		Unlocked:         true,
		Mode:             VaultModeProtected,
		AutoLockMinutes:  autoLock,
		RemainingSeconds: rem,
	}
}

func (s *VaultSession) isCachedValidLocked(hdr *VaultHeader) bool {
	if len(s.dek) != vaultDEKSize || hdr == nil || s.verifyTag != hdr.VerifyTag {
		return false
	}
	if !hdr.IsProtected() {
		return true
	}
	autoLock := normalizeAutoLock(hdr.AutoLockMinutes)
	if autoLock > 0 {
		ttl := time.Duration(autoLock) * time.Minute
		if s.now().Sub(s.lastUsedAt) >= ttl {
			return false
		}
	}
	return true
}

func (s *VaultSession) clearLocked() {
	if len(s.dek) > 0 {
		clear(s.dek)
		s.dek = nil
	}
	s.verifyTag = ""
	s.lastUsedAt = time.Time{}
}

func (s *VaultSession) cacheDEKLocked(dek []byte, verifyTag string) {
	s.clearLocked()
	s.dek = make([]byte, len(dek))
	copy(s.dek, dek)
	s.verifyTag = verifyTag
	s.lastUsedAt = s.now()
}

// Lock 立即清零内存中的 DEK 并锁定保险库。
func (s *VaultSession) Lock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearLocked()
}

// InitProtected 初始化主密码保护模式的保险库，并在当前会话自动保持解锁状态。
func (s *VaultSession) InitProtected(password string, autoLockMin int) (*VaultHeader, error) {
	if len(password) < 4 {
		return nil, errors.New("主密码长度至少为 4 位")
	}
	dek, err := randomBytes(vaultDEKSize)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	hdr, err := wrapDEKWithPassword(dek, password, normalizeAutoLock(autoLockMin), "")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cacheDEKLocked(dek, hdr.VerifyTag)
	s.mu.Unlock()
	return hdr, nil
}

// InitUnprotected 初始化免密模式（关闭保护）的保险库，使用本机绑定密钥封装 DEK。
func (s *VaultSession) InitUnprotected(autoLockMin int) (*VaultHeader, error) {
	dek, err := randomBytes(vaultDEKSize)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	hdr, err := wrapDEKWithMachine(dek, normalizeAutoLock(autoLockMin), "")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cacheDEKLocked(dek, hdr.VerifyTag)
	s.mu.Unlock()
	return hdr, nil
}

// Unlock 使用指定 Unlocker 解封 DEK 并缓存至当前会话。
func (s *VaultSession) Unlock(hdr *VaultHeader, u Unlocker) error {
	if !hdr.IsInitialized() {
		return ErrVaultUninitialized
	}
	if u == nil {
		return errors.New("未提供解锁器")
	}
	dek, err := u.Unlock(hdr)
	if err != nil {
		return err
	}
	defer clear(dek)
	s.mu.Lock()
	s.cacheDEKLocked(dek, hdr.VerifyTag)
	s.mu.Unlock()
	return nil
}

// UnlockWithPassword 使用主密码解锁保险库。
func (s *VaultSession) UnlockWithPassword(hdr *VaultHeader, password string) error {
	return s.Unlock(hdr, PasswordUnlocker{Password: password})
}

// EnsureUnlocked 确保当前会话持有有效 DEK；unprotected 模式下自动本机解封，protected 模式下未解锁或超时返回 ErrVaultLocked。
func (s *VaultSession) EnsureUnlocked(hdr *VaultHeader) error {
	_, err := s.getDEK(hdr)
	return err
}

func (s *VaultSession) getDEK(hdr *VaultHeader) ([]byte, error) {
	if !hdr.IsInitialized() {
		return nil, ErrVaultUninitialized
	}
	s.mu.Lock()
	if s.isCachedValidLocked(hdr) {
		s.lastUsedAt = s.now()
		cp := make([]byte, len(s.dek))
		copy(cp, s.dek)
		s.mu.Unlock()
		return cp, nil
	}
	s.clearLocked()
	s.mu.Unlock()

	if !hdr.IsProtected() {
		if err := s.Unlock(hdr, MachineUnlocker{}); err != nil {
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cp := make([]byte, len(s.dek))
		copy(cp, s.dek)
		return cp, nil
	}
	return nil, ErrVaultLocked
}

// ChangePassword 校验旧主密码并用新主密码重新封装同一把 DEK（已有密文无需重加密）。
func (s *VaultSession) ChangePassword(hdr *VaultHeader, oldPassword, newPassword string) (*VaultHeader, error) {
	if !hdr.IsInitialized() {
		return nil, ErrVaultUninitialized
	}
	if !hdr.IsProtected() {
		return nil, errors.New("当前处于关闭保护模式，请使用开启保护设置新主密码")
	}
	if len(newPassword) < 4 {
		return nil, errors.New("新主密码长度至少为 4 位")
	}
	dek, err := (PasswordUnlocker{Password: oldPassword}).Unlock(hdr)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	next, err := wrapDEKWithPassword(dek, newPassword, normalizeAutoLock(hdr.AutoLockMinutes), hdr.VerifyTag)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cacheDEKLocked(dek, next.VerifyTag)
	s.mu.Unlock()
	return next, nil
}

// DisableProtection 校验当前主密码后关闭保护模式，改由本机绑定密钥自动解封同一把 DEK。
func (s *VaultSession) DisableProtection(hdr *VaultHeader, currentPassword string) (*VaultHeader, error) {
	if !hdr.IsInitialized() {
		return nil, ErrVaultUninitialized
	}
	if !hdr.IsProtected() {
		return hdr.Clone(), nil
	}
	dek, err := (PasswordUnlocker{Password: currentPassword}).Unlock(hdr)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	next, err := wrapDEKWithMachine(dek, normalizeAutoLock(hdr.AutoLockMinutes), hdr.VerifyTag)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cacheDEKLocked(dek, next.VerifyTag)
	s.mu.Unlock()
	return next, nil
}

// EnableProtection 从关闭保护模式切换回主密码保护模式，使用新主密码重新封装同一把 DEK。
func (s *VaultSession) EnableProtection(hdr *VaultHeader, newPassword string, autoLockMin int) (*VaultHeader, error) {
	if len(newPassword) < 4 {
		return nil, errors.New("主密码长度至少为 4 位")
	}
	if !hdr.IsInitialized() {
		return s.InitProtected(newPassword, autoLockMin)
	}
	if hdr.IsProtected() {
		return nil, errors.New("保险库已处于主密码保护模式，如需更换请修改主密码")
	}
	dek, err := (MachineUnlocker{}).Unlock(hdr)
	if err != nil {
		return nil, err
	}
	defer clear(dek)

	if autoLockMin < 0 {
		autoLockMin = hdr.AutoLockMinutes
	}
	next, err := wrapDEKWithPassword(dek, newPassword, normalizeAutoLock(autoLockMin), hdr.VerifyTag)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cacheDEKLocked(dek, next.VerifyTag)
	s.mu.Unlock()
	return next, nil
}

// SetAutoLock 更新自动锁定分钟数（0 表示当前进程内不自动超时）。
func (s *VaultSession) SetAutoLock(hdr *VaultHeader, autoLockMin int) (*VaultHeader, error) {
	if !hdr.IsInitialized() {
		return nil, ErrVaultUninitialized
	}
	if autoLockMin < 0 || autoLockMin > 1440 {
		return nil, errors.New("自动锁定时间范围应为 0~1440 分钟")
	}
	next := hdr.Clone()
	next.AutoLockMinutes = autoLockMin
	return next, nil
}

// IsVaultCiphertext 判断密文是否由新版信封保险库加密。
func IsVaultCiphertext(s string) bool {
	return strings.HasPrefix(s, vaultCipherPrefix)
}

// SealSecret 使用当前已解锁的 DEK 加密一条密钥，返回 "v1:<base64>"。
func (s *VaultSession) SealSecret(hdr *VaultHeader, plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	dek, err := s.getDEK(hdr)
	if err != nil {
		return "", err
	}
	defer clear(dek)

	sealed, err := sealBytes(dek, []byte(plaintext))
	if err != nil {
		return "", err
	}
	return vaultCipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// OpenSecret 解密由 SealSecret 加密的密文；若非 "v1:" 前缀则兼容回退旧版机器密钥解密。
func (s *VaultSession) OpenSecret(hdr *VaultHeader, ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	if !IsVaultCiphertext(ciphertext) {
		return Decrypt(ciphertext)
	}
	dek, err := s.getDEK(hdr)
	if err != nil {
		return "", err
	}
	defer clear(dek)

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, vaultCipherPrefix))
	if err != nil {
		return "", fmt.Errorf("密文解码失败: %w", err)
	}
	plain, err := openBytes(dek, raw)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// ---- 内部密码学辅助 ----

func randomBytes(n int) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func derivePasswordKEK(password, saltB64 string, iterations int) ([]byte, error) {
	salt, err := base64.StdEncoding.DecodeString(saltB64)
	if err != nil || len(salt) < 8 {
		return nil, fmt.Errorf("%w: 无效 salt", ErrVaultInvalidHeader)
	}
	if iterations <= 0 {
		iterations = defaultIterations
	}
	return pbkdf2.Key(sha256.New, password, salt, iterations, vaultDEKSize)
}

func deriveMachineVaultKEK() []byte {
	base := deriveKey()
	h := sha256.New()
	h.Write([]byte("igit-vault-machine-kek-v1|"))
	h.Write(base)
	return h.Sum(nil)
}

func makeVerifyTag(dek []byte) (string, error) {
	sealed, err := sealBytes(dek, []byte(vaultVerifyPlain))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func wrapDEKWithPassword(dek []byte, password string, autoLockMin int, existingVerifyTag string) (*VaultHeader, error) {
	salt, err := randomBytes(vaultSaltSize)
	if err != nil {
		return nil, err
	}
	saltB64 := base64.StdEncoding.EncodeToString(salt)
	iters := defaultIterations
	kek, err := derivePasswordKEK(password, saltB64, iters)
	if err != nil {
		return nil, err
	}
	defer clear(kek)

	wrapped, err := sealBytes(kek, dek)
	if err != nil {
		return nil, err
	}
	verifyTag := existingVerifyTag
	if verifyTag == "" {
		verifyTag, err = makeVerifyTag(dek)
		if err != nil {
			return nil, err
		}
	}
	return &VaultHeader{
		Version:         VaultHeaderVersion,
		Mode:            VaultModeProtected,
		KDF:             VaultKDFPBKDF2SHA256,
		Iterations:      iters,
		Salt:            saltB64,
		WrappedDEK:      base64.StdEncoding.EncodeToString(wrapped),
		VerifyTag:       verifyTag,
		AutoLockMinutes: autoLockMin,
	}, nil
}

func wrapDEKWithMachine(dek []byte, autoLockMin int, existingVerifyTag string) (*VaultHeader, error) {
	kek := deriveMachineVaultKEK()
	defer clear(kek)

	wrapped, err := sealBytes(kek, dek)
	if err != nil {
		return nil, err
	}
	verifyTag := existingVerifyTag
	if verifyTag == "" {
		verifyTag, err = makeVerifyTag(dek)
		if err != nil {
			return nil, err
		}
	}
	return &VaultHeader{
		Version:         VaultHeaderVersion,
		Mode:            VaultModeUnprotected,
		WrappedDEK:      base64.StdEncoding.EncodeToString(wrapped),
		VerifyTag:       verifyTag,
		AutoLockMinutes: autoLockMin,
	}, nil
}

func unwrapAndVerifyDEK(kek []byte, hdr *VaultHeader) ([]byte, error) {
	wrapped, err := base64.StdEncoding.DecodeString(hdr.WrappedDEK)
	if err != nil {
		return nil, fmt.Errorf("%w: wrapped_dek 解码失败", ErrVaultInvalidHeader)
	}
	dek, err := openBytes(kek, wrapped)
	if err != nil || len(dek) != vaultDEKSize {
		return nil, ErrVaultWrongPassword
	}
	tagBytes, err := base64.StdEncoding.DecodeString(hdr.VerifyTag)
	if err != nil {
		clear(dek)
		return nil, fmt.Errorf("%w: verify_tag 解码失败", ErrVaultInvalidHeader)
	}
	plain, err := openBytes(dek, tagBytes)
	if err != nil || string(plain) != vaultVerifyPlain {
		clear(dek)
		return nil, ErrVaultWrongPassword
	}
	return dek, nil
}
