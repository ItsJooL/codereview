package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreLoadSave(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir, "test")

	session, err := store.LoadSession()
	if err != nil {
		t.Fatalf("load error: %v", err)
	}
	if session.Files == nil {
		t.Error("expected initialized files map")
	}
	if session.Comments == nil {
		t.Error("expected initialized comments slice")
	}

	session.Branch = "main"
	session.HeadCommitSha = "abc123"
	session.Files["test.go"] = FileReviewState{
		Status: "unreviewed",
	}
	if err := store.SaveSession(session); err != nil {
		t.Fatalf("save error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "latest-session.json")); err != nil {
		t.Fatalf("latest session file not found: %v", err)
	}

	sessionsDir := filepath.Join(dir, "sessions")
	entries, _ := os.ReadDir(sessionsDir)
	if len(entries) == 0 {
		t.Fatal("expected at least one archive session file")
	}

	loaded, err := store.LoadSession()
	if err != nil {
		t.Fatalf("reload error: %v", err)
	}
	if loaded.Branch != "main" {
		t.Errorf("expected branch 'main', got '%s'", loaded.Branch)
	}
	if loaded.HeadCommitSha != "abc123" {
		t.Errorf("expected HEAD 'abc123', got '%s'", loaded.HeadCommitSha)
	}
	if _, ok := loaded.Files["test.go"]; !ok {
		t.Error("expected test.go in files")
	}
}

func TestSchemaMigrationNormalizesLegacySession(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"id":"legacy","verdict":"COMMENTS_ONLY"}`
	if err := os.WriteFile(filepath.Join(dir, "latest-session.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	session, err := NewStore(dir, "test").LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if session.SchemaVersion == 0 || session.ReviewRunID == "" {
		t.Fatalf("legacy session was not migrated: %+v", session)
	}
	if session.Files == nil || session.Comments == nil {
		t.Fatalf("legacy collections were not normalized: %+v", session)
	}
}

func TestStoreLoadAndModify(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir, "test")

	initial := &ReviewSession{
		ID:       "test-session",
		Branch:   "main",
		Files:    make(map[string]FileReviewState),
		Comments: []LineComment{},
	}
	if err := store.SaveSession(initial); err != nil {
		t.Fatalf("save error: %v", err)
	}

	err := store.LoadAndModify(func(s *ReviewSession) error {
		s.Summary = "updated summary"
		s.Comments = append(s.Comments, LineComment{
			ID:       "cmt-1",
			FilePath: "test.go",
			Content:  "test comment",
		})
		return nil
	})
	if err != nil {
		t.Fatalf("LoadAndModify error: %v", err)
	}

	loaded, err := store.LoadSession()
	if err != nil {
		t.Fatalf("load error: %v", err)
	}
	if loaded.Summary != "updated summary" {
		t.Errorf("expected summary 'updated summary', got '%s'", loaded.Summary)
	}
	if len(loaded.Comments) != 1 {
		t.Errorf("expected 1 comment, got %d", len(loaded.Comments))
	}
}

func TestSaveDraftDoesNotCreateArchives(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir, "test")
	for i := 0; i < 3; i++ {
		if err := store.SaveDraft(&ReviewDraft{Summary: "draft"}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "sessions"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("draft saves created archives: %d", len(entries))
	}
	loaded, err := store.LoadSession()
	if err != nil || loaded.Draft == nil || loaded.Draft.Summary != "draft" {
		t.Fatalf("draft was not preserved: %+v, %v", loaded, err)
	}
}

func TestStoreContextsKeepSessionsIsolated(t *testing.T) {
	store := NewStore(t.TempDir(), "fingerprint")
	if err := store.SetContext("repo:/workspace/one"); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSession(&ReviewSession{
		ID:       "one",
		Files:    map[string]FileReviewState{"same.txt": {Status: "reviewed"}},
		Comments: []LineComment{{ID: "comment-one"}},
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.SetContext("repo:/workspace/two"); err != nil {
		t.Fatal(err)
	}
	second, err := store.LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == "one" || len(second.Comments) != 0 {
		t.Fatalf("second context inherited first session: %+v", second)
	}
	if err := store.SaveSession(&ReviewSession{
		ID:       "two",
		Files:    map[string]FileReviewState{"same.txt": {Status: "has_comments"}},
		Comments: []LineComment{{ID: "comment-two"}},
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.SetContext("repo:/workspace/one"); err != nil {
		t.Fatal(err)
	}
	first, err := store.LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "one" || len(first.Comments) != 1 || first.Comments[0].ID != "comment-one" {
		t.Fatalf("first context was not restored: %+v", first)
	}
}

func TestComputeFingerprint(t *testing.T) {
	fp1 := ComputeFingerprint("/home/user/repo")
	fp2 := ComputeFingerprint("/home/user/repo")
	fp3 := ComputeFingerprint("/home/user/other")

	if fp1 != fp2 {
		t.Error("same path should produce same fingerprint")
	}
	if fp1 == fp3 {
		t.Error("different paths should produce different fingerprints")
	}
}

func TestHasPreviousSession(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir, "test")

	if store.HasPreviousSession() {
		t.Error("expected no previous session initially")
	}

	session := &ReviewSession{
		ID:    "test",
		Files: make(map[string]FileReviewState),
	}
	store.SaveSession(session)

	if !store.HasPreviousSession() {
		t.Error("expected previous session after save")
	}
}

func TestResetSessionRetainsArchiveButStartsFreshSession(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir, "test")
	if err := store.SaveSession(&ReviewSession{ID: "old", Files: map[string]FileReviewState{}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ResetSession(); err != nil {
		t.Fatal(err)
	}
	if store.HasPreviousSession() {
		t.Fatal("latest session should be reset")
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "sessions")); err != nil || len(entries) != 1 {
		t.Fatalf("expected archived session to remain, entries=%d err=%v", len(entries), err)
	}
	session, err := store.LoadSession()
	if err != nil || session.ID == "old" {
		t.Fatalf("expected fresh session after reset, session=%+v err=%v", session, err)
	}
}
