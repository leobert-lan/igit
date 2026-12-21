package gitinfo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// LocalBranch 描述单个本地分支。
type LocalBranch struct {
	Name      string
	IsCurrent bool
	Upstream  string // 例如 "origin/main"，无上游时为空
	Track     string // 例如 "ahead 1", "behind 2", "gone"
	Commit    string
	Subject   string
}

// RemoteBranch 描述单个远端跟踪分支。
type RemoteBranch struct {
	Remote           string // 例如 "origin"
	ShortName        string // 例如 "main" 或 "feat/foo"
	FullName         string // 例如 "origin/main"
	Commit           string
	Subject          string
	HasLocalTracking bool   // 本地是否存在追踪该远端分支的本地分支
	LocalBranch      string // 对应的本地追踪分支名（若存在）
	LocalNameExists  bool   // 本地是否已存在同名分支（但未追踪此远端分支）
}

// RemoteBranchGroup 按远端分组的远端分支集合。
type RemoteBranchGroup struct {
	Remote   string
	Branches []RemoteBranch
}

// BranchOverview 仓库完整分支概览。
type BranchOverview struct {
	CurrentBranch string // 当前所处本地分支名；游离 HEAD 时为空
	Detached      bool
	HeadCommit    string
	Locals        []LocalBranch
	RemoteGroups  []RemoteBranchGroup
}

// GetBranches 获取仓库的本地分支与按远端分组的远端分支，并标注追溯关系。
func GetBranches(dir, gitExe string) (*BranchOverview, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return nil, errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	ov := &BranchOverview{}

	// 1. 读取所有本地分支
	const localFmt = "%(HEAD)\x1f%(refname:short)\x1f%(upstream:short)\x1f%(upstream:track,nobracket)\x1f%(objectname:short)\x1f%(contents:subject)"
	localCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"for-each-ref", "--format="+localFmt, "refs/heads")
	localOut, err := localCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("获取本地分支失败: %v", err)
	}

	// upstreamToLocal: "origin/main" -> "main"
	upstreamToLocal := map[string]string{}
	localNameSet := map[string]bool{}

	sc := bufio.NewScanner(bytes.NewReader(localOut))
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 6)
		for len(parts) < 6 {
			parts = append(parts, "")
		}
		lb := LocalBranch{
			IsCurrent: strings.TrimSpace(parts[0]) == "*",
			Name:      strings.TrimSpace(parts[1]),
			Upstream:  strings.TrimSpace(parts[2]),
			Track:     strings.TrimSpace(parts[3]),
			Commit:    strings.TrimSpace(parts[4]),
			Subject:   strings.TrimSpace(parts[5]),
		}
		if lb.Name == "" {
			continue
		}
		if lb.IsCurrent {
			ov.CurrentBranch = lb.Name
		}
		localNameSet[lb.Name] = true
		if lb.Upstream != "" {
			if _, exists := upstreamToLocal[lb.Upstream]; !exists {
				upstreamToLocal[lb.Upstream] = lb.Name
			}
		}
		ov.Locals = append(ov.Locals, lb)
	}

	// 检查是否处于游离 HEAD
	if ov.CurrentBranch == "" {
		headCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "rev-parse", "--short", "HEAD")
		if hOut, hErr := headCmd.Output(); hErr == nil {
			hc := strings.TrimSpace(string(hOut))
			if hc != "" {
				ov.Detached = true
				ov.HeadCommit = hc
			}
		}
	}

	// 2. 获取已配置的远端名列表，用于精确切分 remote/branch
	remoteNames := listRemoteNames(ctx, exe, dir)
	// 按长度降序匹配，避免前缀包含歧义
	sortedRemotesForMatch := append([]string(nil), remoteNames...)
	sort.Slice(sortedRemotesForMatch, func(i, j int) bool {
		return len(sortedRemotesForMatch[i]) > len(sortedRemotesForMatch[j])
	})

	// 3. 读取所有远端分支
	const remoteFmt = "%(refname:short)\x1f%(symref)\x1f%(objectname:short)\x1f%(contents:subject)"
	remoteCmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir,
		"for-each-ref", "--format="+remoteFmt, "refs/remotes")
	remoteOut, err := remoteCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("获取远端分支失败: %v", err)
	}

	groupMap := map[string][]RemoteBranch{}
	groupOrder := []string{}
	addGroup := func(rName string) {
		if _, ok := groupMap[rName]; !ok {
			groupMap[rName] = nil
			groupOrder = append(groupOrder, rName)
		}
	}

	rsc := bufio.NewScanner(bytes.NewReader(remoteOut))
	for rsc.Scan() {
		line := rsc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 4)
		for len(parts) < 4 {
			parts = append(parts, "")
		}
		fullName := strings.TrimSpace(parts[0])
		symref := strings.TrimSpace(parts[1])
		commit := strings.TrimSpace(parts[2])
		subject := strings.TrimSpace(parts[3])

		if fullName == "" || symref != "" || strings.HasSuffix(fullName, "/HEAD") {
			continue
		}

		remoteName, shortName := splitRemoteBranch(fullName, sortedRemotesForMatch)
		if remoteName == "" || shortName == "" || shortName == "HEAD" {
			continue
		}

		rb := RemoteBranch{
			Remote:    remoteName,
			ShortName: shortName,
			FullName:  fullName,
			Commit:    commit,
			Subject:   subject,
		}
		if lbName, ok := upstreamToLocal[fullName]; ok {
			rb.HasLocalTracking = true
			rb.LocalBranch = lbName
		} else if localNameSet[shortName] {
			rb.LocalNameExists = true
		}

		addGroup(remoteName)
		groupMap[remoteName] = append(groupMap[remoteName], rb)
	}

	// 排序分组：origin 优先，其余按字典序
	sort.Slice(groupOrder, func(i, j int) bool {
		if groupOrder[i] == "origin" {
			return true
		}
		if groupOrder[j] == "origin" {
			return false
		}
		return groupOrder[i] < groupOrder[j]
	})

	for _, rName := range groupOrder {
		ov.RemoteGroups = append(ov.RemoteGroups, RemoteBranchGroup{
			Remote:   rName,
			Branches: groupMap[rName],
		})
	}

	return ov, nil
}

func listRemoteNames(ctx context.Context, exe, dir string) []string {
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "remote")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var names []string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		name := strings.TrimSpace(sc.Text())
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func splitRemoteBranch(fullName string, knownRemotes []string) (remote, branch string) {
	for _, r := range knownRemotes {
		prefix := r + "/"
		if strings.HasPrefix(fullName, prefix) {
			return r, strings.TrimPrefix(fullName, prefix)
		}
	}
	parts := strings.SplitN(fullName, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "", ""
}

// GitCheckoutBranch 切换到已存在的本地分支。
func GitCheckoutBranch(dir, gitExe, branch string) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "-C", dir, "checkout", branch)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("checkout 失败: %s", msg)
		}
		return "", fmt.Errorf("checkout 失败: %v", err)
	}
	return msg, nil
}

// GitCheckoutRemoteTrack 基于远端分支新建本地追溯分支并切换过去。
func GitCheckoutRemoteTrack(dir, gitExe, localBranch, remoteRef string) (string, error) {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return "", errors.New("未找到 git 可执行文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, "-C", dir, "checkout", "-b", localBranch, "--track", remoteRef)
	out, err := cmd.CombinedOutput()
	msg := strings.TrimSpace(string(out))
	if err != nil {
		if msg != "" {
			return "", fmt.Errorf("创建并切换追溯分支失败: %s", msg)
		}
		return "", fmt.Errorf("创建并切换追溯分支失败: %v", err)
	}
	return msg, nil
}
