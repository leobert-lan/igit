package service

import (
	"os"
	"testing"
	"time"

	"github.com/leobert-lan/igit/internal/config"
	"github.com/leobert-lan/igit/internal/search"
	"github.com/leobert-lan/igit/internal/state"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	home := t.TempDir()
	cfgPath, stPath := config.Paths(home)
	cfg := config.Default()
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("save cfg: %v", err)
	}
	st, err := state.Load(stPath)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	st.Repos = []*state.Repo{
		{ID: "/work/a", Path: "/work/a", Name: "alpha", Branch: "main", PrimaryURL: "https://gitlab.corp/a.git", Dirty: true, Note: "支付"},
		{ID: "/work/b", Path: "/work/b", Name: "beta", Branch: "dev", PrimaryURL: "https://gitlab.corp/b.git", Group: "核心", Tags: []string{"go"}},
		{ID: "/bak/a2", Path: "/bak/a2", Name: "alpha-bak", Branch: "main", PrimaryURL: "https://gitlab.corp/a"},
	}
	st.AddGroup("核心")
	if err := st.Save(); err != nil {
		t.Fatalf("save state: %v", err)
	}
	return New(home, cfgPath, stPath, cfg, st)
}

func TestGroupMoveAndUndo(t *testing.T) {
	svc := newTestService(t)

	res, err := svc.MoveReposToGroup([]string{"/work/a", "/work/b"}, "基础")
	if err != nil {
		t.Fatalf("move failed: %v", err)
	}
	if len(res.Changes) != 2 {
		t.Fatalf("expected 2 changes, got %d", len(res.Changes))
	}
	rA, _ := svc.GetRepoClone("/work/a")
	rB, _ := svc.GetRepoClone("/work/b")
	if rA.Group != "基础" || rB.Group != "基础" {
		t.Fatalf("unexpected groups after move: %q, %q", rA.Group, rB.Group)
	}

	restored, err := svc.UndoGroupChanges(res.Changes)
	if err != nil || restored != 2 {
		t.Fatalf("undo failed: restored=%d err=%v", restored, err)
	}
	rA, _ = svc.GetRepoClone("/work/a")
	rB, _ = svc.GetRepoClone("/work/b")
	if rA.Group != "" || rB.Group != "核心" {
		t.Fatalf("unexpected groups after undo: %q, %q", rA.Group, rB.Group)
	}
}

func TestTagToggleRenameDeleteAndNote(t *testing.T) {
	svc := newTestService(t)

	tags, active, err := svc.ToggleRepoTag("/work/a", "Go")
	if err != nil || !active || len(tags) != 1 || tags[0] != "go" {
		t.Fatalf("expected canonical tag 'go', got tags=%v active=%v err=%v", tags, active, err)
	}
	n, err := svc.RenameGlobalTag("go", "golang")
	if err != nil || n != 2 {
		t.Fatalf("expected 2 repos renamed, got n=%d err=%v", n, err)
	}
	n, err = svc.DeleteGlobalTag("golang")
	if err != nil || n != 2 {
		t.Fatalf("expected 2 repos updated on delete, got n=%d err=%v", n, err)
	}
	if err := svc.SetRepoNote("/work/a", "updated note"); err != nil {
		t.Fatalf("set note failed: %v", err)
	}
	rA, _ := svc.GetRepoClone("/work/a")
	if rA.Note != "updated note" {
		t.Fatalf("note mismatch: %q", rA.Note)
	}
}

func TestExternalSyncDetectionAndSearch(t *testing.T) {
	svc := newTestService(t)

	// Simulate an external process modifying state.json with a newer mtime
	time.Sleep(20 * time.Millisecond)
	ext, err := state.Load(svc.StatePath())
	if err != nil {
		t.Fatalf("ext load: %v", err)
	}
	for _, r := range ext.Repos {
		if r.ID == "/work/a" {
			r.Note = "外部进程写入备注"
		}
	}
	if err := ext.Save(); err != nil {
		t.Fatalf("ext save: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(svc.StatePath(), future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if !svc.SyncFromDiskIfChanged() {
		t.Fatalf("expected SyncFromDiskIfChanged to detect external write")
	}
	rA, _ := svc.GetRepoClone("/work/a")
	if rA.Note != "外部进程写入备注" {
		t.Fatalf("expected external note synced, got %q", rA.Note)
	}

	hits, _, err := svc.SearchInScope("", "is:dupe", search.Options{})
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 dupes, got %d", len(hits))
	}
}
