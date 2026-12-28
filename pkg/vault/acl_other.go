//go:build !windows

package vault

import "os"

// RestrictFileToCurrentUser 在 Unix 上将敏感文件收紧为 0600（仅当前用户可读写）。
func RestrictFileToCurrentUser(path string) error {
	return os.Chmod(path, 0o600)
}

// RestrictDirToCurrentUser 在 Unix 上将敏感目录收紧为 0700（仅当前用户可访问）。
func RestrictDirToCurrentUser(path string) error {
	return os.Chmod(path, 0o700)
}
