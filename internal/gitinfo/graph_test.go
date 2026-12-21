package gitinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitGraphInfoAndPerFileDiff(t *testing.T) {
	if ResolveGit("") == "" {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	execGitDetail(t, dir, "init", "-b", "main")
	execGitDetail(t, dir, "config", "user.name", "Alice")
	execGitDetail(t, dir, "config", "user.email", "alice@example.com")

	// 1. Root commit with normal file + Chinese filename
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "说明.txt"), []byte("你好\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "-m", "init repo")
	execGitDetail(t, dir, "tag", "v0.1.0")

	// 2. Branch feat/x with rename + binary file
	execGitDetail(t, dir, "checkout", "-b", "feat/x")
	if err := os.Rename(filepath.Join(dir, "说明.txt"), filepath.Join(dir, "文档.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "--author=Bob <bob@example.com>", "-m", "feat: rename and add binary")

	// 3. Commit on main to create real divergence, then --no-ff merge
	execGitDetail(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("line1\nline2 updated\nline3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	execGitDetail(t, dir, "add", "-A")
	execGitDetail(t, dir, "commit", "-m", "docs: update readme")
	execGitDetail(t, dir, "merge", "--no-ff", "feat/x", "-m", "merge feat/x into main")

	// Graph query (--all)
	res, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Limit: 10})
	if err != nil {
		t.Fatalf("GetCommitGraph: %v", err)
	}
	if len(res.Commits) != 4 || res.HasMore {
		t.Fatalf("expected 4 commits hasMore=false, got len=%d hasMore=%v", len(res.Commits), res.HasMore)
	}
	// Top commit is merge commit with 2 parents and HEAD->main badge
	top := res.Commits[0]
	if len(top.Parents) != 2 {
		t.Fatalf("expected merge commit with 2 parents, got %v", top.Parents)
	}
	hasCurrentMain := false
	for _, rb := range top.Refs {
		if rb.Kind == "local" && rb.Name == "main" && rb.IsCurrent {
			hasCurrentMain = true
		}
	}
	if !hasCurrentMain {
		t.Fatalf("expected current main ref badge on top commit, got %+v", top.Refs)
	}

	// Pagination check
	p1, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Limit: 2, Skip: 0})
	if err != nil || len(p1.Commits) != 2 || !p1.HasMore {
		t.Fatalf("page1 unexpected: %+v err=%v", p1, err)
	}
	p2, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Limit: 2, Skip: 2})
	if err != nil || len(p2.Commits) != 2 || p2.HasMore {
		t.Fatalf("page2 unexpected: %+v err=%v", p2, err)
	}

	// Filter by author
	byBob, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Author: "Bob"})
	if err != nil || len(byBob.Commits) != 1 || !strings.Contains(byBob.Commits[0].Subject, "rename") {
		t.Fatalf("author filter failed: %+v err=%v", byBob, err)
	}
	featSHA := byBob.Commits[0].SHA

	// Filter by SHA prefix
	bySHA, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Query: featSHA[:8]})
	if err != nil || len(bySHA.Commits) != 1 || bySHA.Commits[0].SHA != featSHA {
		t.Fatalf("sha query failed: %+v err=%v", bySHA, err)
	}

	// Filter by path
	byPath, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Path: "README.md"})
	if err != nil || len(byPath.Commits) != 2 {
		t.Fatalf("path filter failed: len=%d err=%v", len(byPath.Commits), err)
	}

	// CommitInfo on rename + binary commit
	info, err := GetCommitInfo(dir, "", featSHA)
	if err != nil {
		t.Fatalf("GetCommitInfo feat: %v", err)
	}
	if len(info.Files) != 2 {
		t.Fatalf("expected 2 files in feat commit, got %+v", info.Files)
	}
	foundRename, foundBin := false, false
	for _, f := range info.Files {
		if f.Status == "R" && f.Path == "文档.txt" && f.OldPath == "说明.txt" {
			foundRename = true
		}
		if f.Path == "bin.dat" && f.IsBinary {
			foundBin = true
		}
	}
	if !foundRename || !foundBin {
		t.Fatalf("expected rename & binary stats, got %+v", info.Files)
	}

	// CommitInfo on root commit (--root)
	rootSHA := res.Commits[len(res.Commits)-1].SHA
	rootInfo, err := GetCommitInfo(dir, "", rootSHA)
	if err != nil || len(rootInfo.Files) != 2 || rootInfo.TotalAdd != 3 {
		t.Fatalf("root commit info unexpected: %+v err=%v", rootInfo, err)
	}

	// Per-file diff on README.md update commit
	upd, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "all", Query: "update readme"})
	if err != nil || len(upd.Commits) != 1 {
		t.Fatalf("query update readme failed: %+v err=%v", upd, err)
	}
	diff, trunc, bin, err := GetCommitFileDiff(dir, "", upd.Commits[0].SHA, "README.md", "")
	if err != nil || trunc || bin || !strings.Contains(diff, "+line2 updated") {
		t.Fatalf("per-file diff failed: err=%v trunc=%v bin=%v diff=%q", err, trunc, bin, diff)
	}

	// Per-file diff on binary file
	_, _, isBin, err := GetCommitFileDiff(dir, "", featSHA, "bin.dat", "")
	if err != nil || !isBin {
		t.Fatalf("expected binary flag on bin.dat diff, isBin=%v err=%v", isBin, err)
	}

	// Path traversal blocked
	if _, _, _, err := GetCommitFileDiff(dir, "", featSHA, "../secret", ""); err == nil {
		t.Fatalf("expected error on traversal path")
	}

	// Option injection blocked
	if _, err := GetCommitGraph(dir, "", CommitLogOptions{Scope: "branch:--exec=evil"}); err == nil {
		t.Fatalf("expected error on option-like branch scope")
	}
}
