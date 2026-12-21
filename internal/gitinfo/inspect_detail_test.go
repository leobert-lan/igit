package gitinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func execGitDetail(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestInspectDetailChangesDiffCommitsAndSafePreview(t *testing.T) {
	if ResolveGit("") == "" {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	execGitDetail(t, dir, "init", "-b", "main")
	execGitDetail(t, dir, "config", "user.name", "tester")
	execGitDetail(t, dir, "config", "user.email", "tester@example.com")

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "-m", "initial commit")

	// Create staged, unstaged, and untracked changes
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\nhello staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "README.md")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() { println(1) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("untracked line\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	changes, err := GetWorkingChanges(dir, "")
	if err != nil {
		t.Fatalf("GetWorkingChanges: %v", err)
	}
	if len(changes.Staged) != 1 || len(changes.Unstaged) != 1 || len(changes.Untracked) != 1 {
		t.Fatalf("unexpected changes counts: %+v", changes)
	}

	// Diff checks
	dStaged, _, err := GetFileDiff(dir, "", "README.md", "staged")
	if err != nil || !strings.Contains(dStaged, "+hello staged") {
		t.Fatalf("staged diff failed: err=%v diff=%q", err, dStaged)
	}
	dUnstaged, _, err := GetFileDiff(dir, "", "main.go", "unstaged")
	if err != nil || !strings.Contains(dUnstaged, "+func main() { println(1) }") {
		t.Fatalf("unstaged diff failed: err=%v diff=%q", err, dUnstaged)
	}
	dUntracked, _, err := GetFileDiff(dir, "", "notes.txt", "untracked")
	if err != nil || !strings.Contains(dUntracked, "+untracked line") {
		t.Fatalf("untracked diff failed: err=%v diff=%q", err, dUntracked)
	}

	// Commits & detail
	commits, err := GetRecentCommits(dir, "", 10)
	if err != nil || len(commits) != 1 || commits[0].Subject != "initial commit" {
		t.Fatalf("unexpected commits: %+v err=%v", commits, err)
	}
	cd, err := GetCommitDetail(dir, "", commits[0].SHA)
	if err != nil || len(cd.Files) != 2 {
		t.Fatalf("unexpected commit detail: %+v err=%v", cd, err)
	}

	// Tree & README detection
	nodes, readme, _, err := ReadRepoTree(dir, 3, 100)
	if err != nil || readme != "README.md" || len(nodes) < 3 {
		t.Fatalf("unexpected tree: readme=%q len=%d err=%v", readme, len(nodes), err)
	}
	prev, err := ReadFilePreview(dir, "README.md")
	if err != nil || !prev.IsMarkdown || !strings.Contains(prev.Content, "Demo") {
		t.Fatalf("unexpected preview: %+v err=%v", prev, err)
	}

	// Path traversal must be rejected
	if _, err := ReadFilePreview(dir, "../outside.txt"); err == nil {
		t.Fatalf("expected error on path traversal")
	}
	if _, err := ReadFilePreview(dir, "/etc/passwd"); err == nil {
		t.Fatalf("expected error on absolute path")
	}
}
