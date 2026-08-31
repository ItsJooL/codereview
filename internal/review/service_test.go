package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/state"
)

func TestParseFileStatus(t *testing.T) {
	tests := []struct {
		input    string
		expected git.FileStatus
	}{
		{"A", git.FileAdded},
		{"D", git.FileDeleted},
		{"R", git.FileRenamed},
		{"M", git.FileModified},
		{"", git.FileModified},
		{"X", git.FileModified},
	}

	for _, tt := range tests {
		result := ParseFileStatus(tt.input)
		if result != tt.expected {
			t.Errorf("ParseFileStatus(%q) = %d, want %d", tt.input, result, tt.expected)
		}
	}
}

func TestGenerateCommentID(t *testing.T) {
	id1 := GenerateCommentID()
	id2 := GenerateCommentID()

	if id1 == id2 {
		t.Errorf("expected unique IDs, got same: %s", id1)
	}
	if len(id1) < 10 {
		t.Errorf("expected reasonably long ID, got %s", id1)
	}
}

func TestAutoResolveComments(t *testing.T) {

	session := &state.ReviewSession{
		ID: "test",
		Comments: []state.LineComment{
			{ID: "1", FilePath: "test.go", CheckpointSHA: "abc123", LineNumber: 10, LineType: "new"},
			{ID: "2", FilePath: "test.go", CheckpointSHA: "", LineNumber: 20, LineType: "new", Resolved: true},
			{ID: "3", FilePath: "test.go", CheckpointSHA: "abc123", LineNumber: 30, LineType: "new"},
		},
		Files: make(map[string]state.FileReviewState),
	}

	svc := &Service{
		repoInfo: &git.RepoInfo{Root: "/nonexistent"},
		Store:    nil,
	}

	svc.AutoResolveComments(session)

	if session.Comments[1].ResolvedBy != "" {
		t.Error("already resolved comment should not be modified")
	}
}

func TestUpdateFileStates(t *testing.T) {
	session := &state.ReviewSession{
		ID:    "test",
		Files: make(map[string]state.FileReviewState),
	}

	comments := []state.LineComment{
		{FilePath: "test.go"},
	}

	svc := &Service{
		repoInfo: &git.RepoInfo{Root: "/nonexistent"},
	}

	svc.UpdateFileStates(session, comments, "head-sha")

	if state, ok := session.Files["test.go"]; !ok {
		t.Error("expected test.go in files")
	} else if state.LastReviewedSha != "head-sha" {
		t.Errorf("expected head-sha, got %s", state.LastReviewedSha)
	}
}

func TestAppendNewComments(t *testing.T) {
	session := &state.ReviewSession{
		ID:       "test",
		Files:    make(map[string]state.FileReviewState),
		Comments: []state.LineComment{},
	}

	comments := []state.LineComment{
		{FilePath: "test.go", LineNumber: 10, Content: "test"},
	}

	svc := &Service{
		repoInfo: &git.RepoInfo{Root: "/nonexistent"},
	}

	svc.AppendNewComments(session, comments, "head-sha")

	if len(session.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(session.Comments))
	}

	c := session.Comments[0]
	if c.ID == "" {
		t.Error("expected comment ID")
	}
	if c.CheckpointSHA != "head-sha" {
		t.Errorf("expected checkpoint SHA 'head-sha', got '%s'", c.CheckpointSHA)
	}
	if c.SessionID != "test" {
		t.Errorf("expected session ID 'test', got '%s'", c.SessionID)
	}
}

func TestAppendNewCommentsDeduplication(t *testing.T) {

	session := &state.ReviewSession{
		ID:    "test",
		Files: make(map[string]state.FileReviewState),
		Comments: []state.LineComment{
			{ID: "existing-1", FilePath: "test.go", LineNumber: 10, Content: "original", CheckpointSHA: "old-sha"},
		},
	}

	svc := &Service{
		repoInfo: &git.RepoInfo{Root: "/nonexistent"},
	}

	comments := []state.LineComment{
		{ID: "existing-1", FilePath: "test.go", LineNumber: 10, Content: "updated", CheckpointSHA: "new-sha"},
		{FilePath: "test.go", LineNumber: 20, Content: "brand new"},
	}

	svc.AppendNewComments(session, comments, "head-sha")

	if len(session.Comments) != 2 {
		t.Fatalf("expected 2 comments (no duplication), got %d", len(session.Comments))
	}

	if session.Comments[0].ID != "existing-1" {
		t.Errorf("expected ID 'existing-1', got '%s'", session.Comments[0].ID)
	}
	if session.Comments[0].Content != "updated" {
		t.Errorf("expected content 'updated', got '%s'", session.Comments[0].Content)
	}
	if session.Comments[0].CheckpointSHA != "new-sha" {
		t.Errorf("expected checkpoint 'new-sha', got '%s'", session.Comments[0].CheckpointSHA)
	}

	if session.Comments[1].ID == "" {
		t.Error("expected new comment to have ID")
	}
	if session.Comments[1].ID == "existing-1" {
		t.Error("new comment should not reuse existing ID")
	}
	if session.Comments[1].Content != "brand new" {
		t.Errorf("expected content 'brand new', got '%s'", session.Comments[1].Content)
	}
}

func TestAppendNewCommentsMultipleResubmissions(t *testing.T) {

	session := &state.ReviewSession{
		ID:       "test",
		Files:    make(map[string]state.FileReviewState),
		Comments: []state.LineComment{},
	}

	svc := &Service{
		repoInfo: &git.RepoInfo{Root: "/nonexistent"},
	}

	comments1 := []state.LineComment{
		{FilePath: "a.go", LineNumber: 1, Content: "comment A"},
		{FilePath: "b.go", LineNumber: 2, Content: "comment B"},
	}
	svc.AppendNewComments(session, comments1, "sha1")
	if len(session.Comments) != 2 {
		t.Fatalf("after first submit: expected 2, got %d", len(session.Comments))
	}

	idA := session.Comments[0].ID
	idB := session.Comments[1].ID

	comments2 := []state.LineComment{
		{ID: idA, FilePath: "a.go", LineNumber: 1, Content: "comment A"},
		{ID: idB, FilePath: "b.go", LineNumber: 2, Content: "comment B"},
	}
	svc.AppendNewComments(session, comments2, "sha2")
	if len(session.Comments) != 2 {
		t.Fatalf("after second submit: expected 2 (no duplication), got %d", len(session.Comments))
	}

	comments3 := []state.LineComment{
		{ID: idA, FilePath: "a.go", LineNumber: 1, Content: "comment A edited"},
		{ID: idB, FilePath: "b.go", LineNumber: 2, Content: "comment B"},
		{FilePath: "c.go", LineNumber: 3, Content: "comment C"},
	}
	svc.AppendNewComments(session, comments3, "sha3")
	if len(session.Comments) != 3 {
		t.Fatalf("after third submit: expected 3, got %d", len(session.Comments))
	}

	found := false
	for _, c := range session.Comments {
		if c.ID == idA && c.Content == "comment A edited" {
			found = true
		}
	}
	if !found {
		t.Error("expected comment A to be updated to 'comment A edited'")
	}
}

func TestReconcileCommentsRemovesDeletedComments(t *testing.T) {
	session := &state.ReviewSession{
		ID:    "test",
		Files: make(map[string]state.FileReviewState),
		Comments: []state.LineComment{
			{ID: "keep", FilePath: "a.go", Content: "keep"},
			{ID: "remove", FilePath: "b.go", Content: "remove"},
		},
	}

	svc := &Service{repoInfo: &git.RepoInfo{Root: "/nonexistent"}}
	svc.ReconcileComments(session, []state.LineComment{
		{ID: "keep", FilePath: "a.go", Content: "edited"},
	}, []string{"remove"}, "head-sha")

	if len(session.Comments) != 1 {
		t.Fatalf("expected one comment after deletion, got %d", len(session.Comments))
	}
	if session.Comments[0].ID != "keep" || session.Comments[0].Content != "edited" {
		t.Fatalf("expected kept comment to be updated, got %+v", session.Comments[0])
	}
}

func TestGetFileBlobHashAtWorkingTree(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}

	path := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(path, []byte("initial\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "file.txt"}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}

	if err := os.WriteFile(path, []byte("working tree\n"), 0644); err != nil {
		t.Fatal(err)
	}
	expected, err := git.Run(dir, "hash-object", "--", "file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := GetFileBlobHashAt(dir, "file.txt", "working-tree"); got != expected {
		t.Fatalf("working-tree hash = %q, want %q", got, expected)
	}
}

func TestAutoResolveWorkingTreeCommentWhenFileContentChanges(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	filePath := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(filePath, []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	oldHash := GetWorkingTreeBlobHash(dir, "file.txt")
	if err := os.WriteFile(filePath, []byte("after\n"), 0644); err != nil {
		t.Fatal(err)
	}
	session := &state.ReviewSession{Comments: []state.LineComment{{
		ID: "working-tree-comment", FilePath: "file.txt", CheckpointSHA: "working-tree",
		CommentedBlobHash: oldHash, LineNumber: 1, LineType: "new", CodeSnippet: "before",
		Anchor: &state.CommentAnchor{Version: 1, SurroundingHash: lineHash("before")},
	}}}
	svc := &Service{repoInfo: &git.RepoInfo{Root: dir}}
	svc.AutoResolveComments(session)
	if !session.Comments[0].Resolved || session.Comments[0].ResolvedBy != "auto" {
		t.Fatalf("working-tree comment was not auto-resolved after content changed: %+v", session.Comments[0])
	}
}

func TestGetChangedFilesIncludesUntrackedAndBinaryMetadata(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("new file\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked.bin"), []byte{0, 1, 2, 3}, 0644); err != nil {
		t.Fatal(err)
	}

	svc := NewService(&git.RepoInfo{Root: dir}, nil, "")
	files, err := svc.GetChangedFiles("HEAD", "HEAD")
	if err != nil {
		t.Fatalf("GetChangedFiles: %v", err)
	}
	byPath := make(map[string]git.FileEntry, len(files))
	for _, file := range files {
		byPath[file.Path] = file
	}
	if byPath["untracked.txt"].Status != git.FileAdded {
		t.Fatalf("untracked file was not reported as added: %+v", byPath)
	}
	if !byPath["untracked.bin"].IsBinary || byPath["untracked.bin"].BinarySize != 4 {
		t.Fatalf("untracked binary metadata missing: %+v", byPath["untracked.bin"])
	}
}

func TestGetChangedFilesReportCollapsesUntrackedDirectories(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "initial.txt"), []byte("initial\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", dir, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", dir, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
	nested := filepath.Join(dir, ".worktrees", "ticket-id", "submodule")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "generated.go"), []byte("package generated\n"), 0644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(&git.RepoInfo{Root: dir}, nil, "")
	report, err := svc.GetChangedFilesReportContext(context.Background(), "HEAD", "HEAD")
	if err != nil {
		t.Fatalf("GetChangedFilesReportContext: %v", err)
	}
	if len(report.UntrackedDirectories) != 1 || report.UntrackedDirectories[0] != ".worktrees" {
		t.Fatalf("untracked directories = %+v", report.UntrackedDirectories)
	}
	if len(report.Files) != 1 || !report.Files[0].IsDirectory || report.Files[0].Path != ".worktrees" {
		t.Fatalf("collapsed file entry = %+v", report.Files)
	}
	expanded, err := svc.ExpandUntrackedDirectoryContext(context.Background(), ".worktrees")
	if err != nil {
		t.Fatalf("ExpandUntrackedDirectoryContext: %v", err)
	}
	if len(expanded.Files) != 1 || expanded.Files[0].Path != ".worktrees/ticket-id/submodule/generated.go" || expanded.Truncated {
		t.Fatalf("expanded files = %+v", expanded)
	}
}

func TestGetChangedFilesFastReportReturnsNavigatorWithoutBlobMetadata(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "initial.txt"), []byte("initial\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", dir, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", dir, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
	if err := os.WriteFile(filepath.Join(dir, "changed.bin"), []byte{0, 1, 2, 3}, 0644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(&git.RepoInfo{Root: dir}, nil, "")
	report, err := svc.GetChangedFilesFastReportContext(context.Background(), "HEAD", "HEAD")
	if err != nil {
		t.Fatalf("GetChangedFilesFastReportContext: %v", err)
	}
	if len(report.Files) != 1 || report.Files[0].Path != "changed.bin" {
		t.Fatalf("fast navigator files = %+v", report.Files)
	}
	if report.Files[0].IsBinary {
		t.Fatal("fast navigator should not inspect blob content")
	}
}

func TestGetChangedFilesFastReportMarksChangedGitlinksAsSubmodules(t *testing.T) {
	parent := t.TempDir()
	child := t.TempDir()
	for _, dir := range []string{parent, child} {
		for _, args := range [][]string{{"init"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v in %s: %v\n%s", args, dir, err, output)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(child, "child.txt"), []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "child initial"}} {
		if output, err := exec.Command("git", append([]string{"-C", child}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("child git %v: %v\n%s", args, err, output)
		}
	}
	add := exec.Command("git", "-c", "protocol.file.allow=always", "submodule", "add", child, "vendor/child")
	add.Dir = parent
	if output, err := add.CombinedOutput(); err != nil {
		t.Fatalf("add submodule: %v\n%s", err, output)
	}
	for _, args := range [][]string{{"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
		if output, err := exec.Command("git", append([]string{"-C", filepath.Join(parent, "vendor", "child")}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("configure submodule git %v: %v\n%s", args, err, output)
		}
	}
	if output, err := exec.Command("git", "-C", parent, "commit", "-m", "add child").CombinedOutput(); err != nil {
		t.Fatalf("commit submodule: %v\n%s", err, output)
	}
	if err := os.WriteFile(filepath.Join(filepath.Join(parent, "vendor", "child"), "child.txt"), []byte("after\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", filepath.Join(parent, "vendor", "child"), "add", "child.txt").CombinedOutput(); err != nil {
		t.Fatalf("stage child change: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", filepath.Join(parent, "vendor", "child"), "commit", "-m", "child change").CombinedOutput(); err != nil {
		t.Fatalf("commit child change: %v\n%s", err, output)
	}

	info, err := git.DiscoverRepoContext(context.Background(), parent)
	if err != nil {
		t.Fatal(err)
	}
	report, err := NewService(info, nil, "").GetChangedFilesFastReportContext(context.Background(), "HEAD", "HEAD")
	if err != nil {
		t.Fatalf("GetChangedFilesFastReportContext: %v", err)
	}
	if len(report.Files) != 1 || report.Files[0].Path != "vendor/child" {
		t.Fatalf("fast report files = %+v", report.Files)
	}
	if !report.Files[0].IsSubmodule || report.Files[0].IsDirectory {
		t.Fatalf("changed gitlink entry = %+v, want submodule and not directory", report.Files[0])
	}
}

func TestProcessReviewSubmissionPersistsNoCommentFileWithWorkingTreeHash(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	filePath := filepath.Join(dir, "reviewed.txt")
	if err := os.WriteFile(filePath, []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filePath, []byte("after\n"), 0644); err != nil {
		t.Fatal(err)
	}

	store := state.NewStore(filepath.Join(dir, "state"), state.ComputeFingerprint(dir))
	svc := NewService(&git.RepoInfo{Root: dir, Branch: "main"}, store, "")
	_, err := svc.ProcessReviewSubmission(state.ReviewPayload{
		Verdict: state.VerdictApproved,
		ReviewedFiles: map[string]state.FileReviewState{
			"reviewed.txt": {LastReviewedSha: "working-tree", Status: "reviewed"},
		},
	})
	if err != nil {
		t.Fatalf("ProcessReviewSubmission: %v", err)
	}
	session, err := store.LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Comments) != 0 {
		t.Fatalf("expected no comments, got %d", len(session.Comments))
	}
	expected := GetWorkingTreeBlobHash(dir, "reviewed.txt")
	if got := session.Files["reviewed.txt"].LastReviewedBlobHash; got != expected {
		t.Fatalf("stored working-tree hash = %q, want %q", got, expected)
	}
}

func TestProcessReviewSubmissionIncrementsIteration(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "reviewed.txt"), []byte("content\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}

	store := state.NewStore(filepath.Join(dir, "state"), state.ComputeFingerprint(dir))
	svc := NewService(&git.RepoInfo{Root: dir, Branch: "main"}, store, "")
	first, err := svc.ProcessReviewSubmission(state.ReviewPayload{Verdict: state.VerdictApproved})
	if err != nil {
		t.Fatalf("first submission: %v", err)
	}
	second, err := svc.ProcessReviewSubmission(state.ReviewPayload{Verdict: state.VerdictNeedsChange})
	if err != nil {
		t.Fatalf("second submission: %v", err)
	}
	if first.Iteration != 1 || second.Iteration != 2 {
		t.Fatalf("iterations = %d, %d; want 1, 2", first.Iteration, second.Iteration)
	}
}

func TestAutoResolveCommentsAgainstRealGitHistory(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	filePath := filepath.Join(dir, "commented.txt")
	if err := os.WriteFile(filePath, []byte("old line\nunchanged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	base, err := git.Run(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("changed line\nunchanged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "change"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}

	svc := NewService(&git.RepoInfo{Root: dir}, nil, "")
	session := &state.ReviewSession{
		Files: make(map[string]state.FileReviewState),
		Comments: []state.LineComment{{
			ID: "changed-line", FilePath: "commented.txt", LineNumber: 1,
			LineType: "new", CheckpointSHA: base, CodeSnippet: "old line",
			Anchor: &state.CommentAnchor{Version: 1, SurroundingHash: lineHash("old line")},
		}},
	}
	svc.AutoResolveComments(session)
	if !session.Comments[0].Resolved || session.Comments[0].ResolvedBy != "auto" {
		t.Fatalf("expected changed-line comment to auto-resolve: %+v", session.Comments[0])
	}
}

func TestAutoResolveKeepsAnchorOpenForAdjacentChange(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	file := filepath.Join(dir, "anchor.txt")
	if err := os.WriteFile(file, []byte("target\nadjacent\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	base, err := git.Run(dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("target\nchanged adjacent\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "commit", "-am", "adjacent").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	session := &state.ReviewSession{Comments: []state.LineComment{{FilePath: "anchor.txt", LineNumber: 1, LineType: "new", CheckpointSHA: base, CodeSnippet: "target", Anchor: &state.CommentAnchor{Version: 1, SurroundingHash: lineHash("target")}}}}
	NewService(&git.RepoInfo{Root: dir}, nil, "").AutoResolveComments(session)
	if session.Comments[0].Resolved {
		t.Fatalf("adjacent edit auto-resolved anchored comment: %+v", session.Comments[0])
	}
}
