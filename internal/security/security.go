package security

import (
	"github.com/leobert-lan/igit/pkg/vault"
)

// 本包作为 pkg/vault 的薄兼容层，保持 igit 既有内部导入路径零变动，
// 所有密码学、信封保险库与 SSH 口令缓存实现统一由 pkg/vault 维护。

type (
	VaultMode          = vault.VaultMode
	VaultHeader        = vault.VaultHeader
	VaultStatus        = vault.VaultStatus
	Unlocker           = vault.Unlocker
	PasswordUnlocker   = vault.PasswordUnlocker
	MachineUnlocker    = vault.MachineUnlocker
	VaultSession       = vault.VaultSession
	SSHPassphraseCache = vault.SSHPassphraseCache
)

const (
	VaultModeProtected      = vault.VaultModeProtected
	VaultModeUnprotected    = vault.VaultModeUnprotected
	VaultHeaderVersion      = vault.VaultHeaderVersion
	VaultKDFPBKDF2SHA256    = vault.VaultKDFPBKDF2SHA256
	DefaultPBKDF2Iterations = vault.DefaultPBKDF2Iterations
	DefaultAutoLockMinutes  = vault.DefaultAutoLockMinutes
)

var (
	ErrVaultUninitialized = vault.ErrVaultUninitialized
	ErrVaultLocked        = vault.ErrVaultLocked
	ErrVaultWrongPassword = vault.ErrVaultWrongPassword
	ErrVaultInvalidHeader = vault.ErrVaultInvalidHeader
)

func Encrypt(plaintext string) (string, error)     { return vault.Encrypt(plaintext) }
func Decrypt(ciphertextB64 string) (string, error) { return vault.Decrypt(ciphertextB64) }
func NewVaultSession() *VaultSession               { return vault.NewVaultSession() }
func IsVaultCiphertext(s string) bool              { return vault.IsVaultCiphertext(s) }
func NormalizeSSHKeyID(raw string) string          { return vault.NormalizeSSHKeyID(raw) }
func NewSSHPassphraseCache() *SSHPassphraseCache   { return vault.NewSSHPassphraseCache() }
