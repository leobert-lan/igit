package gitinfo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// StashItem 表示单条贮藏记录。
type StashItem struct {
	Ref     string `json:"ref"` // 例如 stash@{0}
	Index   int    `json:"index"`
	Age     string `json:"age"`
	Message string `json:"message"`
}

// TagItem 表示单个 Git Tag。
type TagItem struct {
	Name    string `json:"name"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Age     string `json:"age"`
	Subject string `json:"subject"`
}

var validStashRefRe = regexp.MustCompile(`^stash@\{\d+\}$`)

func validateStashRef(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if !validStashRefRe.MatchString(ref) {
		return "", fmt.Errorf("无效 Stash 引用: %s", ref)
	}
	return ref, nil
}

// GetStashes 列出仓库所有 stash 记录。
func GetStashes(dir, gitExe string) ([]StashItem, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"stash", "list", "--format=%gd\x1f%ar\x1f%gs")
	out, err := cmd.Output()
	if err != nil {
		return []StashItem{}, nil
	}
	items := []StashItem{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 3)
		for len(parts) < 3 {
			parts = append(parts, "")
		}
		ref := strings.TrimSpace(parts[0])
		idx := len(items)
		if l := strings.IndexByte(ref, '{'); l >= 0 {
			if r := strings.IndexByte(ref, '}'); r > l {
				if n, nerr := strconv.Atoi(ref[l+1 : r]); nerr == nil {
					idx = n
				}
			}
		}
		items = append(items, StashItem{
			Ref:     ref,
			Index:   idx,
			Age:     strings.TrimSpace(parts[1]),
			Message: strings.TrimSpace(parts[2]),
		})
	}
	return items, nil
}

// GetStashDiff 读取某条 stash 的 Unified Diff。
func GetStashDiff(dir, gitExe, ref string) (string, bool, error) {
	cleanRef, err := validateStashRef(ref)
	if err != nil {
		return "", false, err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", false, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"stash", "show", "-p", "--include-untracked", "--no-color", cleanRef)
	out, err := cmd.Output()
	if err != nil {
		// 兼容旧版 git 或不含 untracked 的 stash
		fallback := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
			"stash", "show", "-p", "--no-color", cleanRef)
		out, err = fallback.Output()
		if err != nil {
			return "", false, fmt.Errorf("读取 stash diff 失败: %v", err)
		}
	}
	truncated := false
	if len(out) > maxDiffBytes {
		out = out[:maxDiffBytes]
		truncated = true
	}
	return string(out), truncated, nil
}

// GitStashPush 将当前工作区改动存入 stash。
func GitStashPush(dir, gitExe, message string, includeUntracked bool) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmdArgs := []string{"-C", dir, "stash", "push"}
	if includeUntracked {
		cmdArgs = append(cmdArgs, "-u")
	}
	if m := strings.TrimSpace(message); m != "" {
		cmdArgs = append(cmdArgs, "-m", m)
	}
	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("Stash 保存失败: %s", msg)
		}
		return "", fmt.Errorf("Stash 保存失败: %v", err)
	}
	return msg, nil
}

// GitStashApply 应用或弹出指定 stash。
func GitStashApply(dir, gitExe, ref string, pop bool) (string, error) {
	cleanRef, err := validateStashRef(ref)
	if err != nil {
		return "", err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	sub := "apply"
	if pop {
		sub = "pop"
	}
	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "stash", sub, cleanRef)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("Stash %s 失败: %s", sub, msg)
		}
		return "", fmt.Errorf("Stash %s 失败: %v", sub, err)
	}
	return msg, nil
}

// GitStashDrop 删除指定 stash。
func GitStashDrop(dir, gitExe, ref string) (string, error) {
	cleanRef, err := validateStashRef(ref)
	if err != nil {
		return "", err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "stash", "drop", cleanRef)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("删除 Stash 失败: %s", msg)
		}
		return "", fmt.Errorf("删除 Stash 失败: %v", err)
	}
	return msg, nil
}

// GetTags 按创建时间倒序读取仓库本地 Git Tag 列表。
func GetTags(dir, gitExe string) ([]TagItem, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const fmtStr = "%(refname:short)\x1f%(objectname:short)\x1f%(creatordate:iso-strict)\x1f%(creatordate:relative)\x1f%(contents:subject)"
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"for-each-ref", "--sort=-creatordate", "--format="+fmtStr, "refs/tags")
	out, err := cmd.Output()
	if err != nil {
		return []TagItem{}, nil
	}
	items := []TagItem{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 5)
		for len(parts) < 5 {
			parts = append(parts, "")
		}
		items = append(items, TagItem{
			Name:    strings.TrimSpace(parts[0]),
			Commit:  strings.TrimSpace(parts[1]),
			Date:    strings.TrimSpace(parts[2]),
			Age:     strings.TrimSpace(parts[3]),
			Subject: strings.TrimSpace(parts[4]),
		})
	}
	return items, nil
}

// GitCreateTag 创建轻量或附注标签（支持指向指定提交/分支）。
func GitCreateTag(dir, gitExe, name, targetRef, message string) error {
	if err := ValidateTagName(dir, gitExe, name); err != nil {
		return err
	}
	targetRef = strings.TrimSpace(targetRef)
	if targetRef != "" {
		if err := ValidateRefArg(targetRef); err != nil {
			return err
		}
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmdArgs := []string{"-C", dir, "tag"}
	if m := strings.TrimSpace(message); m != "" {
		cmdArgs = append(cmdArgs, "-a", name, "-m", m)
	} else {
		cmdArgs = append(cmdArgs, name)
	}
	if targetRef != "" {
		cmdArgs = append(cmdArgs, targetRef)
	}
	cmd := nonInteractiveGitCmd(ctx, exe, cmdArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("创建标签失败: %s", msg)
		}
		return fmt.Errorf("创建标签失败: %v", err)
	}
	return nil
}

// GitDeleteTag 删除本地标签。
func GitDeleteTag(dir, gitExe, name string) error {
	if err := ValidateRefArg(name); err != nil {
		return err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "tag", "-d", name)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("删除标签失败: %s", msg)
		}
		return fmt.Errorf("删除标签失败: %v", err)
	}
	return nil
}

// SetRemoteURL 更新已有远端的 URL。
func SetRemoteURL(dir, gitExe, name, rawURL string) error {
	if err := ValidateRemoteName(name); err != nil {
		return err
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || strings.HasPrefix(rawURL, "-") {
		return errors.New("远端 URL 无效")
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "remote", "set-url", name, rawURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("修改远端 URL 失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// SetRemotePushURL 更新已有远端的 push URL。
func SetRemotePushURL(dir, gitExe, name, rawURL string) error {
	if err := ValidateRemoteName(name); err != nil {
		return err
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || strings.HasPrefix(rawURL, "-") {
		return errors.New("远端 URL 无效")
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "remote", "set-url", "--push", name, rawURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("修改远端 push URL 失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// RenameRemote 重命名已有远端。
func RenameRemote(dir, gitExe, oldName, newName string) error {
	if err := ValidateRemoteName(oldName); err != nil {
		return err
	}
	if err := ValidateRemoteName(newName); err != nil {
		return err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := nonInteractiveGitCmd(ctx, exe, "-C", dir, "remote", "rename", oldName, newName)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("重命名远端失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// GitFetchCapturedOpts 非交互抓取（支持 --prune 清理远端已删分支）。
func GitFetchCapturedOpts(dir, gitExe, remote string, prune bool, auth GitAuthContext) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := append(buildAuthGitPrefixArgs(auth, true), "-C", dir, "fetch")
	if prune {
		cmdArgs = append(cmdArgs, "--prune")
	}
	if remote != "" {
		if err := ValidateRemoteName(remote); err != nil {
			return "", err
		}
		cmdArgs = append(cmdArgs, remote)
	}
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.allSecrets()...)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("fetch 失败: %s", msg)
		}
		return "", fmt.Errorf("fetch 失败: %v", err)
	}
	return msg, nil
}

// GitPushTagCaptured 非交互推送指定标签至远端。
func GitPushTagCaptured(dir, gitExe, remote, tagName string, auth GitAuthContext) (string, error) {
	if err := ValidateRemoteName(remote); err != nil {
		return "", err
	}
	if err := ValidateRefArg(tagName); err != nil {
		return "", err
	}
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmdArgs := append(buildAuthGitPrefixArgs(auth, true), "-C", dir, "push", remote, "refs/tags/"+tagName)
	cmd := exec.CommandContext(ctx, exe, cmdArgs...)
	attachNonInteractiveEnv(cmd, auth)
	out, err := cmd.CombinedOutput()
	msg := sanitizeAuthLeak(strings.TrimSpace(string(out)), auth.allSecrets()...)
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("推送标签失败: %s", msg)
		}
		return "", fmt.Errorf("推送标签失败: %v", err)
	}
	return msg, nil
}

func sanitizeAuthLeak(msg string, secrets ...string) string {
	if msg == "" {
		return msg
	}
	for _, secret := range secrets {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	return msg
}
