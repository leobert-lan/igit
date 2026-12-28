package gitinfo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/leobert-lan/igit/internal/util"
)

// RepoOpState 描述仓库是否处于合并、变基、挑拣或回滚等进行中状态。
type RepoOpState struct {
	Kind          string   `json:"kind"` // "" | "merge" | "rebase" | "cherry-pick" | "revert"
	TargetRef     string   `json:"target_ref,omitempty"`
	ConflictCount int      `json:"conflict_count"`
	Conflicts     []string `json:"conflicts,omitempty"`
}

func resolveGitDirPath(dir, gitExe string) string {
	exe := ResolveGit(gitExe)
	if exe == "" {
		return filepath.Join(dir, ".git")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--no-optional-locks", "-C", dir, "rev-parse", "--git-dir")
	out, err := cmd.Output()
	if err != nil {
		return filepath.Join(dir, ".git")
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return filepath.Join(dir, ".git")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, filepath.FromSlash(p))
	}
	return filepath.Clean(p)
}

func pathExists(p string) bool {
	_, err := os.Stat(util.LongPath(p))
	return err == nil
}

func readFirstLineTrimmed(p string) string {
	b, err := os.ReadFile(util.LongPath(p))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

// GetRepoOpState 探测仓库进行中操作状态与未解决冲突清单（兼容 linked worktree / submodule）。
func GetRepoOpState(dir, gitExe string, changes *WorkingChanges) *RepoOpState {
	st := &RepoOpState{}
	gitDir := resolveGitDirPath(dir, gitExe)

	switch {
	case pathExists(filepath.Join(gitDir, "rebase-merge")) || pathExists(filepath.Join(gitDir, "rebase-apply")):
		st.Kind = "rebase"
		if headName := readFirstLineTrimmed(filepath.Join(gitDir, "rebase-merge", "head-name")); headName != "" {
			st.TargetRef = strings.TrimPrefix(headName, "refs/heads/")
		} else if headName := readFirstLineTrimmed(filepath.Join(gitDir, "rebase-apply", "head-name")); headName != "" {
			st.TargetRef = strings.TrimPrefix(headName, "refs/heads/")
		}
	case pathExists(filepath.Join(gitDir, "MERGE_HEAD")):
		st.Kind = "merge"
		if msg := readFirstLineTrimmed(filepath.Join(gitDir, "MERGE_MSG")); msg != "" {
			st.TargetRef = msg
		} else if sha := readFirstLineTrimmed(filepath.Join(gitDir, "MERGE_HEAD")); len(sha) >= 7 {
			st.TargetRef = sha[:7]
		}
	case pathExists(filepath.Join(gitDir, "CHERRY_PICK_HEAD")):
		st.Kind = "cherry-pick"
		if sha := readFirstLineTrimmed(filepath.Join(gitDir, "CHERRY_PICK_HEAD")); len(sha) >= 7 {
			st.TargetRef = sha[:7]
		}
	case pathExists(filepath.Join(gitDir, "REVERT_HEAD")):
		st.Kind = "revert"
		if sha := readFirstLineTrimmed(filepath.Join(gitDir, "REVERT_HEAD")); len(sha) >= 7 {
			st.TargetRef = sha[:7]
		}
	}

	if changes == nil {
		changes, _ = GetWorkingChanges(dir, gitExe)
	}
	if changes != nil && len(changes.Conflicts) > 0 {
		st.ConflictCount = len(changes.Conflicts)
		st.Conflicts = make([]string, 0, len(changes.Conflicts))
		for _, c := range changes.Conflicts {
			st.Conflicts = append(st.Conflicts, c.Path)
		}
	}
	return st
}
