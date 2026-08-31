package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func setupRepoWithCommits(t *testing.T) string {
	t.Helper()
	dir := setupTestRepo(t)

	for i, msg := range []string{"first", "second", "third"} {
		f := filepath.Join(dir, "file.txt")
		content := []byte(msg)
		if i > 0 {
			content = []byte("changed " + msg)
		}
		os.WriteFile(f, content, 0644)
		exec.Command("git", "-C", dir, "add", ".").Run()
		exec.Command("git", "-C", dir, "commit", "-m", msg).Run()
	}

	return dir
}

func TestGetCheckpoints(t *testing.T) {
	dir := setupRepoWithCommits(t)
	cps, err := GetCheckpoints(dir, "HEAD~2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(cps) != 4 {
		t.Fatalf("expected 4 checkpoints, got %d", len(cps))
	}

	if cps[0].SHA == "" || cps[0].Message != "merge-base" {
		t.Errorf("expected merge-base as CP0, got: %v", cps[0])
	}

	if !cps[len(cps)-1].IsLatest {
		t.Error("expected working tree as last checkpoint")
	}

	for i := 1; i < len(cps)-1; i++ {
		if cps[i].SHA == "working-tree" {
			t.Errorf("checkpoint %d should not be working tree", i)
		}
	}
}

func TestGetCheckpointsMergeCommit(t *testing.T) {
	dir := setupTestRepo(t)

	os.WriteFile(filepath.Join(dir, "main.txt"), []byte("main"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()

	initialSHA, _ := Run(dir, "rev-parse", "HEAD")

	exec.Command("git", "-C", dir, "checkout", "-b", "feature").Run()
	os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("feature"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "feature commit").Run()

	exec.Command("git", "-C", dir, "checkout", "main").Run()
	exec.Command("git", "-C", dir, "merge", "--no-ff", "feature", "-m", "merge feature").Run()

	os.WriteFile(filepath.Join(dir, "main2.txt"), []byte("main2"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "post-merge commit").Run()

	cps, err := GetCheckpoints(dir, initialSHA)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(cps) < 4 {
		t.Fatalf("expected at least 4 checkpoints, got %d", len(cps))
	}

	mergeIdx := -1
	postMergeIdx := -1
	for i, cp := range cps {
		if cp.Message == "merge feature" {
			mergeIdx = i
		}
		if cp.Message == "post-merge commit" {
			postMergeIdx = i
		}
	}

	if mergeIdx >= 0 && postMergeIdx >= 0 {
		if mergeIdx >= postMergeIdx {
			t.Error("merge commit should come before post-merge commit in first-parent order")
		}
	}

	for i := 1; i < len(cps)-1; i++ {
		if cps[i].SHA == "working-tree" {
			t.Errorf("checkpoint %d should not be working tree", i)
		}
	}
}

func TestGetMergeBase(t *testing.T) {
	dir := setupRepoWithCommits(t)
	base, err := GetMergeBase(dir, "HEAD~1", "HEAD")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if base == "" {
		t.Error("expected non-empty merge base")
	}
}

func TestGetFileTouchMap(t *testing.T) {
	dir := setupRepoWithCommits(t)
	cps, err := GetCheckpoints(dir, "HEAD~2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	touchMap, err := GetFileTouchMap(dir, cps)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(touchMap) == 0 {
		t.Fatal("expected non-empty touch map")
	}

	for _, cp := range cps {
		if cp.IsLatest || cp.SHA == "working-tree" || cp.SHA == "" {
			continue
		}
		files, ok := touchMap[cp.SHA]
		if !ok {
			t.Errorf("expected touchMap to contain entry for SHA %s", cp.SHA)
		}
		if !files["file.txt"] {
			t.Errorf("expected file.txt to be touched in commit %s", cp.SHA)
		}
	}
}

func TestParseCheckpointLineRejectsMalformedData(t *testing.T) {
	for _, line := range []string{"bad", "sha|short|author|email|not-a-date|message", "|short|author|email|2026-01-01T00:00:00Z|message"} {
		if _, err := parseCheckpointLine(line); err == nil {
			t.Fatalf("expected malformed checkpoint error for %q", line)
		}
	}
}
