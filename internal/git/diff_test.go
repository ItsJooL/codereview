package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetDiffWithContextHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := GetDiffWithContextContext(ctx, t.TempDir(), "HEAD", "", "file.txt", "3"); err == nil {
		t.Fatal("expected canceled diff lookup to fail")
	}
}

func TestBoundDiffMarksOversizedResponseWithExplicitFallback(t *testing.T) {
	lines := make([]DiffLine, 0, maxDiffResponseLines+1)
	for i := 0; i <= maxDiffResponseLines; i++ {
		line := i + 1
		lines = append(lines, DiffLine{Type: DiffLineAdded, NewNum: &line, Content: "generated"})
	}
	diff := &FileDiff{Path: "generated.lock", Hunks: []Hunk{{ID: "h-generated", Lines: lines}}}

	bounded := boundDiff(diff)
	if !bounded.Truncated {
		t.Fatal("oversized diff did not declare truncation")
	}
	if len(bounded.Hunks) != 1 || len(bounded.Hunks[0].Lines) != maxDiffResponseLines {
		t.Fatalf("bounded lines = %d, want %d", len(bounded.Hunks[0].Lines), maxDiffResponseLines)
	}
	if bounded.Hunks[0].ID != "h-generated" {
		t.Fatalf("hunk identity changed: %q", bounded.Hunks[0].ID)
	}
}

func TestBoundDiffRejectsOversizedSingleLineWithoutPartialLineIdentity(t *testing.T) {
	line := 1
	diff := &FileDiff{Path: "generated.json", Hunks: []Hunk{{ID: "h-single", Lines: []DiffLine{{Type: DiffLineAdded, NewNum: &line, Content: strings.Repeat("x", maxDiffResponseBytes+1)}}}}}

	bounded := boundDiff(diff)
	if !bounded.Truncated || len(bounded.Hunks) != 0 {
		t.Fatalf("single-line fallback = %+v, want explicit truncation without a partial line", bounded)
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	raw := `--- a/main.go
+++ b/main.go
@@ -10,6 +10,7 @@ package main
 import (
 	"fmt"
 	"os"
+	"strings"
 )
 
 func main() {
@@ -20,3 +21,4 @@ func main() {
 	fmt.Println("hello")
+	fmt.Println("world")
 	os.Exit(0)
 }
`
	fd := ParseUnifiedDiff("main.go", raw)

	if fd.Path != "main.go" {
		t.Errorf("expected path main.go, got %s", fd.Path)
	}
	if fd.OldPath != "main.go" {
		t.Errorf("expected old path main.go, got %s", fd.OldPath)
	}
	if len(fd.Hunks) != 2 {
		t.Fatalf("expected 2 hunks, got %d", len(fd.Hunks))
	}

	h1 := fd.Hunks[0]
	if len(h1.Lines) != 7 {
		t.Errorf("hunk 1: expected 7 lines, got %d", len(h1.Lines))
	}
	addedCount := 0
	for _, l := range h1.Lines {
		if l.Type == DiffLineAdded {
			addedCount++
		}
	}
	if addedCount != 1 {
		t.Errorf("expected 1 added line in hunk 1, got %d", addedCount)
	}
}

func TestParseUnifiedDiffAdded(t *testing.T) {
	raw := `--- /dev/null
+++ b/newfile.go
@@ -0,0 +1,3 @@
+package main
+
+func main() {}
`
	fd := ParseUnifiedDiff("newfile.go", raw)

	if fd.Status != FileAdded {
		t.Errorf("expected FileAdded, got %v", fd.Status)
	}
	if len(fd.Hunks) != 1 {
		t.Fatalf("expected 1 hunk, got %d", len(fd.Hunks))
	}
	if len(fd.Hunks[0].Lines) != 3 {
		t.Errorf("expected 3 lines, got %d", len(fd.Hunks[0].Lines))
	}
}

func TestParseUnifiedDiffDeleted(t *testing.T) {
	raw := `--- a/oldfile.go
+++ /dev/null
@@ -1,3 +0,0 @@
-package main
-
-func main() {}
`
	fd := ParseUnifiedDiff("oldfile.go", raw)

	if fd.Status != FileDeleted {
		t.Errorf("expected FileDeleted, got %v", fd.Status)
	}
}

func TestSplitDiffAlign(t *testing.T) {
	old := []DiffLine{
		{Type: DiffLineContext, Content: "a"},
		{Type: DiffLineRemoved, Content: "b"},
		{Type: DiffLineRemoved, Content: "c"},
		{Type: DiffLineContext, Content: "d"},
	}
	new := []DiffLine{
		{Type: DiffLineContext, Content: "a"},
		{Type: DiffLineAdded, Content: "x"},
		{Type: DiffLineContext, Content: "d"},
	}

	pairs := SplitDiffAlign(old, new)

	if len(pairs) != 4 {
		t.Fatalf("expected 4 pairs, got %d", len(pairs))
	}

	if pairs[0][0].Content != "a" || pairs[0][1].Content != "a" {
		t.Errorf("pair 0: expected a-a, got %s-%s", pairs[0][0].Content, pairs[0][1].Content)
	}
	if pairs[1][0].Content != "b" || pairs[1][1].Content != "x" {
		t.Errorf("pair 1: expected b-x, got %s-%s", pairs[1][0].Content, pairs[1][1].Content)
	}
}

func TestTokenDiff(t *testing.T) {
	result := ComputeTokenDiff("hello world", "hello earth")
	if len(result) == 0 {
		t.Fatal("expected non-empty token diff")
	}
	foundChanged := false
	for _, td := range result {
		if td.IsChanged && (td.Text == "world" || td.Text == "earth") {
			foundChanged = true
		}
	}
	if !foundChanged {
		t.Error("expected world/earth to be marked as changed")
	}
}

func TestGetDiffAddedFile(t *testing.T) {
	dir := setupTestRepo(t)

	os.WriteFile(filepath.Join(dir, "existing.txt"), []byte("hello"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()

	os.WriteFile(filepath.Join(dir, "newfile.txt"), []byte("new content"), 0644)

	fd, err := GetDiff(dir, "HEAD", "", "newfile.txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fd == nil {
		t.Fatal("expected non-nil diff")
	}
	if fd.Status != FileAdded || len(fd.Hunks) == 0 {
		t.Fatalf("expected an added-file hunk, got status=%v hunks=%d", fd.Status, len(fd.Hunks))
	}
}

func TestGetDiffFullFileForUnchangedWorkingTreeFile(t *testing.T) {
	dir := setupTestRepo(t)
	content := "first line\nsecond line\nthird line\n"
	if err := os.WriteFile(filepath.Join(dir, "unchanged.md"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", dir, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", dir, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
	base, err := Run(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unrelated.txt"), []byte("unrelated\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", dir, "add", "unrelated.txt").CombinedOutput(); err != nil {
		t.Fatalf("git add unrelated file: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", dir, "commit", "-m", "unrelated change").CombinedOutput(); err != nil {
		t.Fatalf("git commit unrelated file: %v\n%s", err, output)
	}

	fd, err := GetDiffWithContextContext(context.Background(), dir, base, "", "unchanged.md", "10000")
	if err != nil {
		t.Fatalf("full-file lookup failed: %v", err)
	}
	if !fd.FullFile || len(fd.Hunks) != 1 || len(fd.Hunks[0].Lines) != 3 {
		t.Fatalf("unchanged full file = %+v, want one three-line full-file hunk", fd)
	}
	for i, line := range fd.Hunks[0].Lines {
		wantLine := i + 1
		if line.Type != DiffLineContext || line.OldNum == nil || *line.OldNum != wantLine || line.NewNum == nil || *line.NewNum != wantLine {
			t.Fatalf("line %d = %+v, want context old/new line %d", i, line, wantLine)
		}
	}
	if got := fd.Hunks[0].Lines[1].Content; got != "second line" {
		t.Fatalf("middle line = %q, want second line", got)
	}
}

func TestGetDiffFullFileForUnchangedCommitRange(t *testing.T) {
	dir := setupTestRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "unchanged.txt"), []byte("same\n"), 0644); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", dir, "add", ".").Run()
	if output, err := exec.Command("git", "-C", dir, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("initial commit: %v\n%s", err, output)
	}
	base, err := Run(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", dir, "commit", "--allow-empty", "-m", "second").CombinedOutput(); err != nil {
		t.Fatalf("second commit: %v\n%s", err, output)
	}
	head, err := Run(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	fd, err := GetDiffWithContextContext(context.Background(), dir, base, head, "unchanged.txt", "10000")
	if err != nil {
		t.Fatalf("full-file lookup failed: %v", err)
	}
	if !fd.FullFile || len(fd.Hunks) != 1 || len(fd.Hunks[0].Lines) != 1 || fd.Hunks[0].Lines[0].Content != "same" {
		t.Fatalf("unchanged commit-range full file = %+v", fd)
	}
}

func TestGetDiffKeepsOrdinaryUnchangedFileEmpty(t *testing.T) {
	dir := setupTestRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "unchanged.txt"), []byte("same\n"), 0644); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", dir, "add", ".").Run()
	if output, err := exec.Command("git", "-C", dir, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, output)
	}

	fd, err := GetDiff(dir, "HEAD", "", "unchanged.txt")
	if err != nil {
		t.Fatal(err)
	}
	if fd.FullFile || len(fd.Hunks) != 0 {
		t.Fatalf("ordinary unchanged diff = %+v, want empty non-full diff", fd)
	}
}

func TestParseUnifiedDiffAssignsStableHunkIDs(t *testing.T) {
	raw := "@@ -1,1 +1,1 @@\n-old\n+new\n"
	first := ParseUnifiedDiff("a.txt", raw)
	second := ParseUnifiedDiff("a.txt", raw)
	if len(first.Hunks) != 1 || first.Hunks[0].ID == "" || first.Hunks[0].ID != second.Hunks[0].ID {
		t.Fatalf("stable hunk IDs = %#v %#v", first.Hunks, second.Hunks)
	}
}

func TestParseUnifiedDiffPreservesOldAndNewHunkLineNumbers(t *testing.T) {
	raw := "@@ -3,2 +6,3 @@\n old first\n-old second\n+new second\n+new third\n"
	fd := ParseUnifiedDiff("a.txt", raw)
	if len(fd.Hunks) != 1 {
		t.Fatalf("expected one hunk, got %d", len(fd.Hunks))
	}
	lines := fd.Hunks[0].Lines
	if lines[0].OldNum == nil || *lines[0].OldNum != 3 || lines[0].NewNum == nil || *lines[0].NewNum != 6 {
		t.Fatalf("first line coordinates = old=%v new=%v, want old=3 new=6", lines[0].OldNum, lines[0].NewNum)
	}
	if lines[1].OldNum == nil || *lines[1].OldNum != 4 || lines[1].NewNum != nil {
		t.Fatalf("removed line coordinates = old=%v new=%v, want old=4 new=nil", lines[1].OldNum, lines[1].NewNum)
	}
	if lines[2].OldNum != nil || lines[2].NewNum == nil || *lines[2].NewNum != 7 {
		t.Fatalf("added line coordinates = old=%v new=%v, want old=nil new=7", lines[2].OldNum, lines[2].NewNum)
	}
}

func TestGetDiffUntrackedBinaryFile(t *testing.T) {
	dir := setupTestRepo(t)
	os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("tracked\n"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()
	os.WriteFile(filepath.Join(dir, "binary.bin"), []byte{0, 1, 2, 3}, 0644)

	fd, err := GetDiff(dir, "HEAD", "", "binary.bin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fd.Status != FileBinary || !fd.IsBinary {
		t.Fatalf("expected untracked binary file, got %+v", fd)
	}
}

func TestGetDiffDeletedFile(t *testing.T) {
	dir := setupTestRepo(t)

	os.WriteFile(filepath.Join(dir, "todelete.txt"), []byte("delete me"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()

	os.Remove(filepath.Join(dir, "todelete.txt"))

	fd, err := GetDiff(dir, "HEAD", "", "todelete.txt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fd == nil {
		t.Fatal("expected non-nil diff")
	}
}

func TestGetDiffBinaryFile(t *testing.T) {
	dir := setupTestRepo(t)

	os.WriteFile(filepath.Join(dir, "text.txt"), []byte("hello"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()

	binaryData := make([]byte, 100)
	for i := range binaryData {
		binaryData[i] = byte(i % 256)
	}
	os.WriteFile(filepath.Join(dir, "binary.bin"), binaryData, 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "add binary").Run()

	fd, err := GetDiff(dir, "HEAD~1", "HEAD", "binary.bin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !fd.IsBinary {
		t.Error("expected binary file to be detected")
	}
}
