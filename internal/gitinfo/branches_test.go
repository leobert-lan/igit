package gitinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func setupMultiRemoteTestRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	originBare := filepath.Join(root, "origin.git")
	upstreamBare := filepath.Join(root, "upstream.git")
	localDir := filepath.Join(root, "local")

	if err := os.MkdirAll(originBare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(upstreamBare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit(t, originBare, "init", "--bare")
	runGit(t, upstreamBare, "init", "--bare")

	runGit(t, localDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(localDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, localDir, "add", "README.md")
	runGit(t, localDir, "commit", "-m", "initial commit")

	runGit(t, localDir, "remote", "add", "origin", originBare)
	runGit(t, localDir, "remote", "add", "upstream", upstreamBare)
	runGit(t, localDir, "push", "-u", "origin", "main")
	runGit(t, localDir, "push", "upstream", "main")

	// 在 origin 上创建远程独有分支 dev 和 feat/ui
	runGit(t, localDir, "checkout", "-b", "dev")
	if err := os.WriteFile(filepath.Join(localDir, "dev.txt"), []byte("dev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, localDir, "add", "dev.txt")
	runGit(t, localDir, "commit", "-m", "dev commit")
	runGit(t, localDir, "push", "origin", "dev")

	runGit(t, localDir, "checkout", "-b", "feat/ui")
	runGit(t, localDir, "push", "origin", "feat/ui")

	// 在 upstream 上创建远程独有分支 release
	runGit(t, localDir, "checkout", "-b", "release")
	runGit(t, localDir, "push", "upstream", "release")

	// 切回 main，删除本地 dev / feat/ui / release，制造远程无本地追溯的场景
	runGit(t, localDir, "checkout", "main")
	runGit(t, localDir, "branch", "-D", "dev", "feat/ui", "release")

	// 创建纯本地分支（无上游）
	runGit(t, localDir, "branch", "local-only")

	return localDir
}

func TestGetBranchesAndCheckout(t *testing.T) {
	if ResolveGit("") == "" {
		t.Skip("git not available")
	}
	localDir := setupMultiRemoteTestRepo(t)

	ov, err := GetBranches(localDir, "")
	if err != nil {
		t.Fatalf("GetBranches failed: %v", err)
	}

	if ov.CurrentBranch != "main" {
		t.Fatalf("expected CurrentBranch=main, got %q", ov.CurrentBranch)
	}
	if len(ov.Locals) != 2 {
		t.Fatalf("expected 2 local branches, got %d: %+v", len(ov.Locals), ov.Locals)
	}

	// 验证 * 仅标在 main 上
	currentCount := 0
	for _, lb := range ov.Locals {
		if lb.IsCurrent {
			currentCount++
			if lb.Name != "main" {
				t.Errorf("expected current local branch main, got %s", lb.Name)
			}
			if lb.Upstream != "origin/main" {
				t.Errorf("expected main upstream origin/main, got %q", lb.Upstream)
			}
		}
	}
	if currentCount != 1 {
		t.Errorf("expected exactly 1 current branch, got %d", currentCount)
	}

	// 验证远程按远端分组且 origin 排第一
	if len(ov.RemoteGroups) != 2 {
		t.Fatalf("expected 2 remote groups, got %d", len(ov.RemoteGroups))
	}
	if ov.RemoteGroups[0].Remote != "origin" || ov.RemoteGroups[1].Remote != "upstream" {
		t.Fatalf("unexpected remote group order: %s, %s", ov.RemoteGroups[0].Remote, ov.RemoteGroups[1].Remote)
	}

	// 验证追溯状态
	originMap := map[string]RemoteBranch{}
	for _, rb := range ov.RemoteGroups[0].Branches {
		originMap[rb.FullName] = rb
	}
	if !originMap["origin/main"].HasLocalTracking || originMap["origin/main"].LocalBranch != "main" {
		t.Errorf("expected origin/main tracked by main, got %+v", originMap["origin/main"])
	}
	if originMap["origin/dev"].HasLocalTracking {
		t.Errorf("expected origin/dev to have no local tracking branch, got %+v", originMap["origin/dev"])
	}
	if originMap["origin/feat/ui"].ShortName != "feat/ui" || originMap["origin/feat/ui"].HasLocalTracking {
		t.Errorf("unexpected origin/feat/ui state: %+v", originMap["origin/feat/ui"])
	}

	// 测试基于远端分支创建本地追溯分支并 checkout
	if _, err := GitCheckoutRemoteTrack(localDir, "", "dev", "origin/dev"); err != nil {
		t.Fatalf("GitCheckoutRemoteTrack failed: %v", err)
	}
	ov2, err := GetBranches(localDir, "")
	if err != nil {
		t.Fatalf("GetBranches after track checkout failed: %v", err)
	}
	if ov2.CurrentBranch != "dev" {
		t.Fatalf("expected CurrentBranch=dev, got %q", ov2.CurrentBranch)
	}
	foundTrackedDev := false
	for _, rb := range ov2.RemoteGroups[0].Branches {
		if rb.FullName == "origin/dev" && rb.HasLocalTracking && rb.LocalBranch == "dev" {
			foundTrackedDev = true
		}
	}
	if !foundTrackedDev {
		t.Errorf("expected origin/dev to be tracked by local dev after checkout")
	}

	// 测试切回本地分支
	if _, err := GitCheckoutBranch(localDir, "", "local-only"); err != nil {
		t.Fatalf("GitCheckoutBranch failed: %v", err)
	}
	ov3, err := GetBranches(localDir, "")
	if err != nil {
		t.Fatalf("GetBranches after local checkout failed: %v", err)
	}
	if ov3.CurrentBranch != "local-only" {
		t.Fatalf("expected CurrentBranch=local-only, got %q", ov3.CurrentBranch)
	}
}
