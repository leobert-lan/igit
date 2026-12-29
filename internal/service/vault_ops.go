package service

import (
	"errors"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/security"
	"github.com/leobert-lan/igit/internal/state"
)

// VaultRequiredError 是结构化错误，指示需要初始化或解锁保险库后方可继续使用受保护密钥。
type VaultRequiredError struct {
	Code      string               `json:"code"` // "vault_uninitialized" | "vault_locked"
	Status    security.VaultStatus `json:"vault_status"`
	Message   string               `json:"message"`
	Committed bool                 `json:"committed,omitempty"`
	Err       error                `json:"-"`
}

func (e *VaultRequiredError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "需要解锁密钥保险库"
}

func (e *VaultRequiredError) Unwrap() error { return e.Err }

func (s *Service) vaultHeaderClone() *security.VaultHeader {
	var hdr *security.VaultHeader
	s.Read(func(cfg *config.Config, _ *state.State) {
		hdr = cfg.Vault.Clone()
	})
	return hdr
}

// GetVaultStatus 返回保险库实时状态快照。
func (s *Service) GetVaultStatus() security.VaultStatus {
	s.SyncFromDiskIfChanged()
	return s.vault.Status(s.vaultHeaderClone())
}

// InitVault 初始化保险库（默认受保护模式；也可按需初始化为关闭保护的免密模式）。
func (s *Service) InitVault(protected bool, password string, autoLockMin int) (security.VaultStatus, error) {
	if autoLockMin < 0 {
		autoLockMin = security.DefaultAutoLockMinutes
	}
	var nextHdr *security.VaultHeader
	var err error
	if protected {
		nextHdr, err = s.vault.InitProtected(password, autoLockMin)
	} else {
		nextHdr, err = s.vault.InitUnprotected(autoLockMin)
	}
	if err != nil {
		return s.GetVaultStatus(), err
	}
	if err := s.MutateConfig(func(cfg *config.Config) error {
		cfg.Vault = nextHdr
		return nil
	}); err != nil {
		return s.GetVaultStatus(), err
	}
	st := s.vault.Status(nextHdr)
	s.broadcast(Event{Type: "vault_changed", Data: st})
	return st, nil
}

// UnlockVault 使用主密码解锁受保护保险库。
func (s *Service) UnlockVault(password string) (security.VaultStatus, error) {
	s.SyncFromDiskIfChanged()
	hdr := s.vaultHeaderClone()
	if !hdr.IsInitialized() {
		return s.vault.Status(hdr), &VaultRequiredError{
			Code:    "vault_uninitialized",
			Status:  s.vault.Status(hdr),
			Message: "密钥保险库尚未初始化，请先设置主密码",
			Err:     security.ErrVaultUninitialized,
		}
	}
	if !hdr.IsProtected() {
		if err := s.vault.EnsureUnlocked(hdr); err != nil {
			return s.vault.Status(hdr), err
		}
		st := s.vault.Status(hdr)
		s.broadcast(Event{Type: "vault_changed", Data: st})
		return st, nil
	}
	if err := s.vault.UnlockWithPassword(hdr, password); err != nil {
		return s.vault.Status(hdr), err
	}
	st := s.vault.Status(hdr)
	s.broadcast(Event{Type: "vault_changed", Data: st})
	return st, nil
}

// LockVault 立即清零内存 DEK 及会话内 SSH 口令缓存并锁定保险库。
func (s *Service) LockVault() security.VaultStatus {
	s.vault.Lock()
	if s.sshCache != nil {
		s.sshCache.ClearAll()
	}
	st := s.vault.Status(s.vaultHeaderClone())
	s.broadcast(Event{Type: "vault_changed", Data: st})
	return st
}

// ChangeVaultPassword 修改保险库主密码（仅重封装 DEK，已有密文保持有效）。
func (s *Service) ChangeVaultPassword(oldPassword, newPassword string) error {
	s.SyncFromDiskIfChanged()
	var nextHdr *security.VaultHeader
	err := s.MutateConfig(func(cfg *config.Config) error {
		nh, cerr := s.vault.ChangePassword(cfg.Vault, oldPassword, newPassword)
		if cerr != nil {
			return cerr
		}
		cfg.Vault = nh
		nextHdr = nh
		return nil
	})
	if err != nil {
		return err
	}
	s.broadcast(Event{Type: "vault_changed", Data: s.vault.Status(nextHdr)})
	return nil
}

// SetVaultProtection 开启或关闭主密码保护模式。
// - protected=false: 校验 currentPassword 后切为本机免密自动解封；
// - protected=true: 若未初始化则直接初始化保护模式；若已关闭保护则用 password 重封装回主密码保护模式。
func (s *Service) SetVaultProtection(protected bool, password string, autoLockMin int) (security.VaultStatus, error) {
	s.SyncFromDiskIfChanged()
	var nextHdr *security.VaultHeader
	err := s.MutateConfig(func(cfg *config.Config) error {
		if !cfg.Vault.IsInitialized() {
			var ierr error
			if protected {
				nextHdr, ierr = s.vault.InitProtected(password, autoLockMin)
			} else {
				nextHdr, ierr = s.vault.InitUnprotected(autoLockMin)
			}
			if ierr != nil {
				return ierr
			}
			cfg.Vault = nextHdr
			return nil
		}
		if protected {
			nh, eerr := s.vault.EnableProtection(cfg.Vault, password, autoLockMin)
			if eerr != nil {
				return eerr
			}
			cfg.Vault = nh
			nextHdr = nh
			return nil
		}
		nh, derr := s.vault.DisableProtection(cfg.Vault, password)
		if derr != nil {
			return derr
		}
		cfg.Vault = nh
		nextHdr = nh
		return nil
	})
	if err != nil {
		return s.GetVaultStatus(), err
	}
	st := s.vault.Status(nextHdr)
	s.broadcast(Event{Type: "vault_changed", Data: st})
	return st, nil
}

// SetVaultAutoLock 更新自动锁定超时时间（分钟，0 表示当前进程不自动锁定）。
func (s *Service) SetVaultAutoLock(autoLockMin int) (security.VaultStatus, error) {
	s.SyncFromDiskIfChanged()
	var nextHdr *security.VaultHeader
	err := s.MutateConfig(func(cfg *config.Config) error {
		nh, serr := s.vault.SetAutoLock(cfg.Vault, autoLockMin)
		if serr != nil {
			return serr
		}
		cfg.Vault = nh
		nextHdr = nh
		return nil
	})
	if err != nil {
		return s.GetVaultStatus(), err
	}
	st := s.vault.Status(nextHdr)
	s.broadcast(Event{Type: "vault_changed", Data: st})
	return st, nil
}

func (s *Service) wrapVaultErr(err error, hdr *security.VaultHeader) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, security.ErrVaultUninitialized) {
		return &VaultRequiredError{
			Code:    "vault_uninitialized",
			Status:  s.vault.Status(hdr),
			Message: "密钥保险库尚未初始化，请先设置主密码（默认开启保护，可在设置中关闭）",
			Err:     err,
		}
	}
	if errors.Is(err, security.ErrVaultLocked) {
		return &VaultRequiredError{
			Code:    "vault_locked",
			Status:  s.vault.Status(hdr),
			Message: "密钥保险库已锁定，请输入主密码授权解锁",
			Err:     err,
		}
	}
	return err
}

func (s *Service) sealSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	hdr := s.vaultHeaderClone()
	enc, err := s.vault.SealSecret(hdr, plaintext)
	if err != nil {
		return "", s.wrapVaultErr(err, hdr)
	}
	return enc, nil
}

func (s *Service) openSecret(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	hdr := s.vaultHeaderClone()
	plain, err := s.vault.OpenSecret(hdr, ciphertext)
	if err != nil {
		return "", s.wrapVaultErr(err, hdr)
	}
	return plain, nil
}
