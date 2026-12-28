//go:build windows

package gittransport

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32DLL         = syscall.NewLazyDLL("kernel32.dll")
	procGetShortPathW   = kernel32DLL.NewProc("GetShortPathNameW")
)

func winShortPath(p string) (string, bool) {
	ptr, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, 32768)
	n, _, _ := procGetShortPathW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if n == 0 || int(n) >= len(buf) {
		return "", false
	}
	res := syscall.UTF16ToString(buf[:n])
	if res == "" || strings.ContainsAny(res, " \t") {
		return "", false
	}
	return res, true
}

// prepareAskPassPath 在 Windows 上处理带空格可执行文件路径（如 C:\Program Files\Stratum\stratum.exe）：
// 1. 优先尝试 Win32 GetShortPathNameW 8.3 短路径（无空格、零临时文件）；
// 2. 若所在卷禁用 8.3 短名，则在无空格临时目录创建极简 .cmd 转发器并在命令结束后清理。
func prepareAskPassPath(exe string) (string, func()) {
	clean := filepath.Clean(strings.TrimSpace(exe))
	if clean == "" || !strings.ContainsAny(clean, " \t") {
		return clean, nil
	}
	if short, ok := winShortPath(clean); ok {
		return short, nil
	}

	// 选择尽量无空格的临时目录创建一次性转发脚本
	tempBase := os.TempDir()
	if strings.ContainsAny(tempBase, " \t") {
		if shortTmp, ok := winShortPath(tempBase); ok {
			tempBase = shortTmp
		}
	}
	f, err := os.CreateTemp(tempBase, "gt-askpass-*.cmd")
	if err != nil {
		return clean, nil
	}
	shimPath := f.Name()
	script := fmt.Sprintf("@echo off\r\n\"%s\" %%*\r\n", clean)
	if _, werr := f.WriteString(script); werr != nil {
		_ = f.Close()
		_ = os.Remove(shimPath)
		return clean, nil
	}
	_ = f.Close()
	return shimPath, func() {
		_ = os.Remove(shimPath)
	}
}

func windowsOpenSSHAgentPipeAvailable() bool {
	_, err := os.Stat(`\\.\pipe\openssh-ssh-agent`)
	return err == nil
}
