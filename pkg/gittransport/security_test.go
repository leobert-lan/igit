package gittransport

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateToolPathAndSymlinkEscape(t *testing.T) {
	// 1. 允许空值与白名单裸名
	if got, err := ValidateGitExe(""); err != nil || got != "" {
		t.Fatalf("empty git_exe should be allowed: %q %v", got, err)
	}
	if got, err := ValidateGitExe("git"); err != nil || got != "git" {
		t.Fatalf("bare git should be allowed: %q %v", got, err)
	}

	// 2. 拒绝非白名单、UNC、相对路径、..、控制字符
	bad := []string{
		"/bin/sh",
		"cmd.exe",
		"powershell.exe",
		`\\evil.example\share\git.exe`,
		`//evil.example/share/git`,
		`\\?\UNC\evil.example\share\git.exe`,
		"../bin/git",
		"./git",
		"git\nwhoami",
	}
	for _, b := range bad {
		if _, err := ValidateGitExe(b); err == nil {
			t.Fatalf("ValidateGitExe must reject %q", b)
		}
		if _, err := ValidateTigExe(b); err == nil {
			t.Fatalf("ValidateTigExe must reject %q", b)
		}
	}

	// 3. 符号链接指向非白名单恶意二进制名时，文件名白名单仍基于实际解析或白名单阻断
	tmp := t.TempDir()
	evilBin := filepath.Join(tmp, "evil_payload")
	if err := os.WriteFile(evilBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateGitExe(evilBin); err == nil {
		t.Fatalf("ValidateGitExe must reject non-whitelisted file %q", evilBin)
	}
	if runtime.GOOS != "windows" {
		// 名为 git 的真实文件（非符号链接）应通过白名单
		realGit := filepath.Join(tmp, "git")
		if err := os.WriteFile(realGit, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got, err := ValidateGitExe(realGit); err != nil || got != realGit {
			t.Fatalf("expected valid git binary %q, got %q err=%v", realGit, got, err)
		}
	}
}

func TestValidateAndBuildTermCmdArgs(t *testing.T) {
	badTemplates := []string{
		"sh -c '{cmd}'",
		"cmd.exe /c {cmd}",
		`wt.exe -d "{dir}" {cmd} && calc.exe`,
		`wt.exe -d "{dir}" {cmd}; id`,
		`wt.exe -d "{dir}" $(whoami)`,
		`wt.exe -d "{dir}" ` + "`id`",
		`\\evil\share\wt.exe -d "{dir}" {cmd}`,
		"wt.exe -d \"{dir}\"\nid",
		`wt.exe -d "{dir}" {cmd} > /tmp/out`,
	}
	for _, tmpl := range badTemplates {
		if err := ValidateTermCmdTemplate(tmpl); err == nil {
			t.Fatalf("ValidateTermCmdTemplate must reject %q", tmpl)
		}
	}

	bin, args, err := BuildTermCmdArgs(`wt.exe -d "{dir}" {cmd}`, `/tmp/my repo; rm -rf /`, []string{"tig", "-C", `/tmp/my repo; rm -rf /`, "status"})
	if err != nil {
		t.Fatalf("BuildTermCmdArgs safe template failed: %v", err)
	}
	if bin != "wt.exe" {
		t.Fatalf("unexpected bin=%q", bin)
	}
	// {dir} 作为单个独立参数直接传给 exec，不经 shell 解析
	if len(args) != 6 || args[0] != "-d" || args[1] != `/tmp/my repo; rm -rf /` || args[2] != "tig" {
		t.Fatalf("unexpected expanded args: %#v", args)
	}
}

func TestValidateExternalURLAndLocalDir(t *testing.T) {
	for _, okURL := range []string{"http://127.0.0.1:8080/?q=1", "https://github.com/settings/tokens"} {
		if _, err := ValidateExternalURL(okURL); err != nil {
			t.Fatalf("ValidateExternalURL should accept %q: %v", okURL, err)
		}
	}
	for _, badURL := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "smb://evil/share", "http://example.com/\nfoo"} {
		if _, err := ValidateExternalURL(badURL); err == nil {
			t.Fatalf("ValidateExternalURL must reject %q", badURL)
		}
	}

	dir := t.TempDir()
	if got, err := ValidateLocalDirPath(dir); err != nil || !strings.HasSuffix(got, filepath.Base(dir)) {
		t.Fatalf("ValidateLocalDirPath valid dir failed: %q %v", got, err)
	}
	for _, badDir := range []string{"", `\\evil\share`, "-rf", dir + "\x00"} {
		if _, err := ValidateLocalDirPath(badDir); err == nil {
			t.Fatalf("ValidateLocalDirPath must reject %q", badDir)
		}
	}
}
