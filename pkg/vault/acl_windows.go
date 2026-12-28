//go:build windows

package vault

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func applyProtectedSDDL(path string, isDir bool) error {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return fmt.Errorf("获取当前用户 SID 失败: %w", err)
	}
	sidStr := tu.User.Sid.String()
	var sddl string
	if isDir {
		// 受保护型 DACL：阻断父目录继承，仅当前用户与 SYSTEM 拥有完全控制且子项继承
		sddl = fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)", sidStr)
	} else {
		sddl = fmt.Sprintf("D:P(A;;FA;;;%s)(A;;FA;;;SY)", sidStr)
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("构造保护型安全描述符失败: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("解析 DACL 失败: %w", err)
	}
	return windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	)
}

// RestrictFileToCurrentUser 在 Windows 上应用受保护型 NTFS DACL，剥离 Users/Everyone 继承权限。
func RestrictFileToCurrentUser(path string) error {
	return applyProtectedSDDL(path, false)
}

// RestrictDirToCurrentUser 在 Windows 上为敏感数据目录应用受保护型 NTFS DACL。
func RestrictDirToCurrentUser(path string) error {
	return applyProtectedSDDL(path, true)
}
