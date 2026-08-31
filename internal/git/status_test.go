package git

import (
	"testing"
)

func TestParseStatusPorcelainZPreservesCollapsedDirectories(t *testing.T) {
	data := []byte(" M tracked.txt\x00?? .worktrees/\x00?? notes with spaces/\x00")
	entries := ParseStatusPorcelainZ(data)
	if len(entries) != 3 {
		t.Fatalf("got %d entries: %+v", len(entries), entries)
	}
	if entries[0].Untracked || entries[0].Path != "tracked.txt" {
		t.Fatalf("tracked entry = %+v", entries[0])
	}
	if !entries[1].Untracked || !entries[1].Directory || entries[1].Path != ".worktrees" {
		t.Fatalf("worktree directory entry = %+v", entries[1])
	}
	if !entries[2].Directory || entries[2].Path != "notes with spaces" {
		t.Fatalf("spaced directory entry = %+v", entries[2])
	}
}

func TestParseStatusPorcelainZConsumesRenameTarget(t *testing.T) {
	data := []byte("R  old name.txt\x00new name.txt\x00?? newdir/\x00")
	entries := ParseStatusPorcelainZ(data)
	if len(entries) != 2 {
		t.Fatalf("got %d entries: %+v", len(entries), entries)
	}
	if entries[0].Path != "new name.txt" || entries[0].OriginalPath != "old name.txt" {
		t.Fatalf("rename entry = %+v", entries[0])
	}
	if entries[1].Path != "newdir" || !entries[1].Directory {
		t.Fatalf("following entry = %+v", entries[1])
	}
}
