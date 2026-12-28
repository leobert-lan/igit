//go:build !windows

package gittransport

import (
	"path/filepath"
	"strings"
)

// prepareAskPassPath 在 macOS / Linux 上 Git 与 OpenSSH 均经 execv/execlp 直接拉起，无需 shell 分词，带空格路径天然安全。
func prepareAskPassPath(exe string) (string, func()) {
	return filepath.Clean(strings.TrimSpace(exe)), nil
}

func windowsOpenSSHAgentPipeAvailable() bool {
	return false
}
