package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestComparisonSnapshotChangesWhenWorkingTreeChanges(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	first, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.ContextKey != RepositoryKey(dir) || first.Version != 2 {
		t.Fatalf("snapshot identity metadata = %#v", first)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.WorkingState == second.WorkingState {
		t.Fatalf("snapshot did not change: %#v %#v", first, second)
	}
	thirdContent := []byte("three\n")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), thirdContent, 0600); err != nil {
		t.Fatal(err)
	}
	third, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == third.ID || second.WorkingState == third.WorkingState {
		t.Fatalf("snapshot did not change for same-status content mutation: %#v %#v", second, third)
	}
}

func TestReviewSnapshotUsesCheapGenerationIdentity(t *testing.T) {
	dir := setupTestRepo(t)
	writeAndCommit(t, dir, "tracked.txt", "base\n", "initial")
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("first dirty content\n"), 0600); err != nil {
		t.Fatal(err)
	}

	first, err := CaptureReviewSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.Version != 3 {
		t.Fatalf("review snapshot version = %d, want 3", first.Version)
	}

	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("second dirty content with the same status\n"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := CaptureReviewSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("cheap review generation changed after same-status content mutation: %q != %q", first.ID, second.ID)
	}
}

func TestReviewSnapshotSupportsExplicitCommitRangeWithoutWorkingTree(t *testing.T) {
	dir := setupTestRepo(t)
	writeAndCommit(t, dir, "range.txt", "one\n", "one")
	writeAndCommit(t, dir, "range.txt", "two\n", "two")
	first, err := CaptureReviewSnapshotWithOptions(context.Background(), dir, SnapshotOptions{
		BaseRef: "HEAD~1", HeadRef: "HEAD", ComparisonMode: "base_to_head", IncludeWorkingTree: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.BaseSHA == first.HeadSHA || first.IncludeWorkingTree || first.ComparisonMode != "base_to_head" {
		t.Fatalf("explicit commit range metadata = %#v", first)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated-dirty.txt"), []byte("dirty\n"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := CaptureReviewSnapshotWithOptions(context.Background(), dir, SnapshotOptions{
		BaseRef: "HEAD~1", HeadRef: "HEAD", ComparisonMode: "base_to_head", IncludeWorkingTree: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("commit-only snapshot changed because of working-tree dirt: %q != %q", first.ID, second.ID)
	}
}

func TestComparisonSnapshotDoesNotRequireOrRemoveIndexLock(t *testing.T) {
	dir := setupTestRepo(t)
	writeAndCommit(t, dir, "tracked.txt", "content\n", "initial")

	lockPath := filepath.Join(dir, ".git", "index.lock")
	if err := os.WriteFile(lockPath, []byte("stale lock fixture\n"), 0600); err != nil {
		t.Fatalf("create index lock fixture: %v", err)
	}

	if _, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD"); err != nil {
		t.Fatalf("snapshot should remain readable with an existing index lock: %v", err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("snapshot removed the existing index lock: %v", err)
	}
}

func TestComparisonSnapshotHandlesCollapsedUntrackedDirectory(t *testing.T) {
	dir := setupTestRepo(t)
	writeAndCommit(t, dir, "initial.txt", "initial\n", "initial")
	nested := filepath.Join(dir, ".worktrees", "ticket-id", "submodule", "generated")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		name := filepath.Join(nested, "file-"+strconv.Itoa(i)+".txt")
		if err := os.WriteFile(name, []byte("large-repository fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD"); err != nil {
		t.Fatalf("collapsed untracked directory made snapshot fail: %v", err)
	}
}

func TestComparisonSnapshotSupportsUnmergedIndex(t *testing.T) {
	dir := setupTestRepo(t)
	writeAndCommit(t, dir, ".gitmodules", "base\n", "base")
	if out, err := exec.Command("git", "-C", dir, "checkout", "-b", "ours").CombinedOutput(); err != nil {
		t.Fatalf("create ours branch: %v: %s", err, out)
	}
	writeAndCommit(t, dir, ".gitmodules", "ours\n", "ours")
	if out, err := exec.Command("git", "-C", dir, "checkout", "-b", "theirs", "HEAD~1").CombinedOutput(); err != nil {
		t.Fatalf("create theirs branch: %v: %s", err, out)
	}
	writeAndCommit(t, dir, ".gitmodules", "theirs\n", "theirs")
	merge := exec.Command("git", "-C", dir, "merge", "ours")
	if out, err := merge.CombinedOutput(); err == nil {
		t.Fatal("expected merge conflict")
	} else if !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("merge failed without a conflict: %v: %s", err, out)
	}

	snapshot, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatalf("snapshot with unmerged index: %v", err)
	}
	if !strings.HasPrefix(snapshot.IndexTree, "unmerged:") {
		t.Fatalf("IndexTree = %q, want unmerged identity", snapshot.IndexTree)
	}
	if out, err := exec.Command("git", "-C", dir, "add", ".gitmodules").CombinedOutput(); err != nil {
		t.Fatalf("resolve conflict: %v: %s", err, out)
	}
	resolved, err := CaptureComparisonSnapshot(context.Background(), dir, "HEAD")
	if err != nil {
		t.Fatalf("snapshot after resolving conflict: %v", err)
	}
	if strings.HasPrefix(resolved.IndexTree, "unmerged:") || resolved.ID == snapshot.ID {
		t.Fatalf("resolved index did not produce a new identity: %#v %#v", snapshot, resolved)
	}
}

func TestComparisonSnapshotSeparatesIdenticalRepositories(t *testing.T) {
	firstDir := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "test@example.com"}, {"config", "user.name", "Test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = firstDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(firstDir, "same.txt"), []byte("same\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "same.txt"}, {"commit", "-m", "same"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = firstDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	secondDir := filepath.Join(t.TempDir(), "identical-copy")
	if out, err := exec.Command("git", "clone", "--local", firstDir, secondDir).CombinedOutput(); err != nil {
		t.Fatalf("clone identical repository: %v: %s", err, out)
	}
	first, err := CaptureComparisonSnapshot(context.Background(), firstDir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CaptureComparisonSnapshot(context.Background(), secondDir, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.ContextKey == second.ContextKey {
		t.Fatalf("identical repositories were not context-bound: %#v %#v", first, second)
	}
}

func TestComparisonSnapshotChangesForDirtySubmoduleContent(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	writeAndCommit(t, child, "tracked.txt", "before\n", "child initial")
	addSubmodule(t, parent, child, "vendor/child")

	first, err := CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "vendor/child", "tracked.txt"), []byte("after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || first.WorkingState == second.WorkingState {
		t.Fatalf("snapshot ignored dirty submodule content: %#v %#v", first, second)
	}
}

func TestSnapshotProbeChangesForTrackedUntrackedAndSubmoduleContent(t *testing.T) {
	parent := setupTestRepo(t)
	writeAndCommit(t, parent, "tracked.txt", "base\n", "parent initial")
	child := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "base\n", "child initial")
	addSubmodule(t, parent, child, "vendor/child")

	probe := NewSnapshotProbe()
	first, err := probe.CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(parent, "tracked.txt"), []byte("dirty one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := probe.CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID {
		t.Fatal("probe did not detect tracked content mutation")
	}

	if err := os.WriteFile(filepath.Join(parent, "tracked.txt"), []byte("dirty two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	third, err := probe.CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == third.ID {
		t.Fatal("probe did not detect same-status tracked content mutation")
	}

	if err := os.WriteFile(filepath.Join(parent, "untracked.txt"), []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fourth, err := probe.CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if third.ID == fourth.ID {
		t.Fatal("probe did not detect untracked file addition")
	}
	if err := os.WriteFile(filepath.Join(parent, "untracked.txt"), []byte("two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fifth, err := probe.CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if fourth.ID == fifth.ID {
		t.Fatal("probe did not detect same-status untracked content mutation")
	}

	if err := os.WriteFile(filepath.Join(parent, "vendor/child", "child.txt"), []byte("dirty child\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sixth, err := probe.CaptureComparisonSnapshot(context.Background(), parent, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if fifth.ID == sixth.ID {
		t.Fatal("probe did not detect dirty submodule content mutation")
	}
}
