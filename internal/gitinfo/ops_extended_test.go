package gitinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagingCommitAndIgnoreLifecycle(t *testing.T) {
	if ResolveGit("") == "" {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	execGitDetail(t, dir, "init", "-b", "main")
	execGitDetail(t, dir, "config", "user.name", "tester")
	execGitDetail(t, dir, "config", "user.email", "tester@example.com")

	// Unborn repo (no HEAD): stage & unstage must work cleanly
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := GitStageFiles(dir, "", []string{"a.txt"}, false); err != nil {
		t.Fatalf("stage unborn: %v", err)
	}
	if err := GitUnstageFiles(dir, "", []string{"a.txt"}, false); err != nil {
		t.Fatalf("unstage unborn: %v", err)
	}
	ch, _ := GetWorkingChanges(dir, "")
	if len(ch.Staged) != 0 || len(ch.Untracked) != 1 {
		t.Fatalf("expected unstaged back to untracked, got %+v", ch)
	}

	// Commit first file, then test selective staging + partial MM + discard + amend
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := GitStageFiles(dir, "", []string{"a.txt"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := GitCommitOptions(dir, "", "first commit", CommitOptions{}); err != nil {
		t.Fatalf("commit staged: %v", err)
	}
	ch, _ = GetWorkingChanges(dir, "")
	if len(ch.Untracked) != 1 || ch.Untracked[0].Path != "b.txt" {
		t.Fatalf("expected only b.txt untracked, got %+v", ch)
	}

	// Head message & Amend
	msg, err := GitHeadCommitMessage(dir, "")
	if err != nil || msg != "first commit" {
		t.Fatalf("head message unexpected: %q err=%v", msg, err)
	}
	if _, err := GitCommitOptions(dir, "", "first commit amended", CommitOptions{Amend: true}); err != nil {
		t.Fatalf("amend failed: %v", err)
	}
	msg2, _ := GitHeadCommitMessage(dir, "")
	if msg2 != "first commit amended" {
		t.Fatalf("expected amended msg, got %q", msg2)
	}

	// Modify tracked a.txt, discard it; delete untracked b.txt
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := GitDiscardFiles(dir, "", []string{"a.txt"}, []string{"b.txt"}); err != nil {
		t.Fatalf("discard failed: %v", err)
	}
	rawA, _ := os.ReadFile(filepath.Join(dir, "a.txt"))
	if string(rawA) != "v1\n" {
		t.Fatalf("expected a.txt restored to v1, got %q", string(rawA))
	}
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected b.txt deleted")
	}

	// Ignore: write .git/info/exclude, check-ignore, and untrack tracked file preserving disk copy
	if _, err := AppendIgnoreToTarget(dir, "", "exclude", []string{"*.tmp"}); err != nil {
		t.Fatalf("append exclude: %v", err)
	}
	excl, err := ReadIgnoreFile(dir, "", "exclude")
	if err != nil || !excl.Exists || !strings.Contains(excl.Content, "*.tmp") {
		t.Fatalf("read exclude unexpected: %+v err=%v", excl, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "debug.tmp"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	chk, err := CheckIgnore(dir, "", "debug.tmp")
	if err != nil || !chk.Ignored || chk.Pattern != "*.tmp" {
		t.Fatalf("check-ignore unexpected: %+v err=%v", chk, err)
	}
	if err := WriteIgnoreFile(dir, "", "gitignore", "a.txt\n"); err != nil {
		t.Fatalf("write gitignore: %v", err)
	}
	if err := GitUntrackPaths(dir, "", []string{"a.txt"}); err != nil {
		t.Fatalf("untrack a.txt: %v", err)
	}
	// Disk file must remain intact
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatalf("a.txt should remain on disk after untrack: %v", err)
	}
	// Path traversal blocked
	if err := GitDiscardFiles(dir, "", nil, []string{"../escape"}); err == nil {
		t.Fatalf("expected traversal rejection on discard")
	}
}

func TestMergeConflictOpStateWorktreeStashAndTags(t *testing.T) {
	if ResolveGit("") == "" {
		t.Skip("git not available")
	}
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "init", "-b", "main")
	execGitDetail(t, dir, "config", "user.name", "tester")
	execGitDetail(t, dir, "config", "user.email", "tester@example.com")

	if err := os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "-m", "base")

	// Branch lifecycle + unmerged delete protection
	if _, err := GitCreateBranch(dir, "", "feat/conflict", "", true); err != nil {
		t.Fatalf("create branch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("from feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "-m", "feat edit")

	execGitDetail(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "shared.txt"), []byte("from main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "-m", "main edit")

	// Safe delete must fail on unmerged branch
	if _, err := GitDeleteBranch(dir, "", "feat/conflict", false); err == nil {
		t.Fatalf("expected -d to reject unmerged branch")
	}

	// Merge triggers structured conflict state
	mRes, err := GitMerge(dir, "", "feat/conflict", "default")
	if err != nil {
		t.Fatalf("GitMerge returned error instead of conflict struct: %v", err)
	}
	if mRes.Status != "conflict" || len(mRes.Conflicts) != 1 || mRes.Conflicts[0] != "shared.txt" {
		t.Fatalf("expected structured conflict on shared.txt, got %+v", mRes)
	}

	// GetWorkingChanges routes UU to Conflicts (not Staged/Unstaged)
	ch, err := GetWorkingChanges(dir, "")
	if err != nil || len(ch.Conflicts) != 1 || len(ch.Staged) != 0 || len(ch.Unstaged) != 0 {
		t.Fatalf("expected 1 conflict and 0 staged/unstaged, got %+v err=%v", ch, err)
	}
	op := GetRepoOpState(dir, "", ch)
	if op.Kind != "merge" || op.ConflictCount != 1 {
		t.Fatalf("unexpected op state: %+v", op)
	}

	// Abort merge cleanly restores idle state
	if _, err := GitAbortOp(dir, ""); err != nil {
		t.Fatalf("abort merge: %v", err)
	}
	if op2 := GetRepoOpState(dir, "", nil); op2.Kind != "" {
		t.Fatalf("expected idle state after abort, got %+v", op2)
	}

	// Merge again, resolve with theirs, and continue
	mRes2, err := GitMerge(dir, "", "feat/conflict", "no-ff")
	if err != nil || mRes2.Status != "conflict" {
		t.Fatalf("expected conflict on second merge: %+v err=%v", mRes2, err)
	}
	if err := GitResolveConflict(dir, "", "shared.txt", "theirs"); err != nil {
		t.Fatalf("resolve theirs: %v", err)
	}
	if _, err := GitContinueOp(dir, "", "merge resolved with theirs"); err != nil {
		t.Fatalf("continue merge: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "shared.txt"))
	if string(raw) != "from feat\n" {
		t.Fatalf("expected shared.txt == 'from feat\\n', got %q", string(raw))
	}

	// Verify linked worktree op_state detection
	wtDir := filepath.Join(tmp, "wt")
	execGitDetail(t, dir, "worktree", "add", "-b", "wt-branch", wtDir, "HEAD~1")
	if err := os.WriteFile(filepath.Join(wtDir, "shared.txt"), []byte("wt line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, wtDir, "add", "-A")
	execGitDetail(t, wtDir, "commit", "-m", "wt edit")
	wtRes, err := GitMerge(wtDir, "", "main", "default")
	if err != nil || wtRes.Status != "conflict" {
		t.Fatalf("expected conflict in linked worktree: %+v err=%v", wtRes, err)
	}
	wtOp := GetRepoOpState(wtDir, "", nil)
	if wtOp.Kind != "merge" || wtOp.ConflictCount != 1 {
		t.Fatalf("linked worktree op state detection failed: %+v", wtOp)
	}
	if _, err := GitAbortOp(wtDir, ""); err != nil {
		t.Fatalf("abort worktree merge: %v", err)
	}

	// Stash push/list/diff/pop + Tag create/list/delete
	if err := os.WriteFile(filepath.Join(dir, "wip.txt"), []byte("wip content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := GitStashPush(dir, "", "save wip", true); err != nil {
		t.Fatalf("stash push: %v", err)
	}
	stashes, err := GetStashes(dir, "")
	if err != nil || len(stashes) != 1 || !strings.Contains(stashes[0].Message, "save wip") {
		t.Fatalf("unexpected stashes: %+v err=%v", stashes, err)
	}
	sDiff, _, err := GetStashDiff(dir, "", stashes[0].Ref)
	if err != nil || !strings.Contains(sDiff, "wip content") {
		t.Fatalf("unexpected stash diff: err=%v diff=%q", err, sDiff)
	}
	if _, err := GitStashApply(dir, "", stashes[0].Ref, true); err != nil {
		t.Fatalf("stash pop: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "wip.txt")); err != nil {
		t.Fatalf("expected wip.txt restored by stash pop: %v", err)
	}

	if err := GitCreateTag(dir, "", "v1.0.0", "", "release 1.0"); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	tags, err := GetTags(dir, "")
	if err != nil || len(tags) != 1 || tags[0].Name != "v1.0.0" {
		t.Fatalf("unexpected tags: %+v err=%v", tags, err)
	}
	if err := GitDeleteTag(dir, "", "v1.0.0"); err != nil {
		t.Fatalf("delete tag: %v", err)
	}
}
