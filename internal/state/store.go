package state

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

var _ SessionStore = (*Store)(nil)

const (
	cacheBaseDir         = ".cache/code-review"
	sessionDir           = "sessions"
	maxSessions          = 50
	maxAgeDays           = 90
	currentSchemaVersion = 1
)

// Store manages session persistence with thread-safe access.
type Store struct {
	stateDir    string
	fingerprint string
	contextKey  string
	mu          sync.Mutex
}

// NewStore creates a store for the given state directory.
func NewStore(stateDir, fingerprint string) *Store {
	return &Store{
		stateDir:    stateDir,
		fingerprint: fingerprint,
	}
}

func (s *Store) baseDir() string {
	if s.stateDir != "" {
		return s.stateDir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, cacheBaseDir, s.fingerprint)
}

func (s *Store) scopedBaseDir() string {
	base := s.baseDir()
	if s.contextKey == "" {
		return base
	}
	return filepath.Join(base, "contexts", ComputeFingerprint(s.contextKey))
}

func (s *Store) sessionDir() string {
	return filepath.Join(s.scopedBaseDir(), sessionDir)
}

func (s *Store) latestSessionPath() string {
	return filepath.Join(s.scopedBaseDir(), "latest-session.json")
}

func (s *Store) activeDraftPath() string {
	return filepath.Join(s.scopedBaseDir(), "active-draft.json")
}

// SetContext selects the isolated repository or submodule session namespace.
// Existing sessions remain available when the context is selected again.
func (s *Store) SetContext(key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("session context cannot be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.contextKey = key
	return nil
}

// LoadSession loads the most recent session from disk. Thread-safe.
func (s *Store) LoadSession() (*ReviewSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadSessionInternal()
}

func (s *Store) loadSessionInternal() (*ReviewSession, error) {
	path := s.latestSessionPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s.loadDraft(&ReviewSession{
				SchemaVersion: currentSchemaVersion,
				ReviewRunID:   generateID(),
				ID:            generateID(),
				Files:         make(map[string]FileReviewState),
				Comments:      []LineComment{},
			})
		}
		return nil, fmt.Errorf("read session: %w", err)
	}

	var session ReviewSession
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, fmt.Errorf("parse session: %w", err)
	}

	if session.Files == nil {
		session.Files = make(map[string]FileReviewState)
	}
	if session.Comments == nil {
		session.Comments = []LineComment{}
	}

	if session.SchemaVersion == 0 {
		session.SchemaVersion = currentSchemaVersion
	}
	if session.ReviewRunID == "" {
		session.ReviewRunID = session.ID
		if session.ReviewRunID == "" {
			session.ReviewRunID = generateID()
		}
	}

	return s.loadDraft(&session)
}

func (s *Store) loadDraft(session *ReviewSession) (*ReviewSession, error) {
	data, err := os.ReadFile(s.activeDraftPath())
	if err == nil {
		var draft ReviewDraft
		if err := json.Unmarshal(data, &draft); err != nil {
			return nil, fmt.Errorf("parse active draft: %w", err)
		}
		session.Draft = &draft
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read active draft: %w", err)
	}
	return session, nil
}

// SaveDraft atomically replaces the active context draft without creating history.
func (s *Store) SaveDraft(draft *ReviewDraft) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.scopedBaseDir(), 0700); err != nil {
		return fmt.Errorf("create draft dir: %w", err)
	}
	data, err := json.MarshalIndent(draft, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal draft: %w", err)
	}
	if err := atomicWriteFile(s.activeDraftPath(), data); err != nil {
		return fmt.Errorf("write active draft: %w", err)
	}
	return nil
}

// ClearDraft removes the active draft only after a finalized session has been
// durably written. A failure is returned to callers so they never report a
// successful cleanup that did not happen.
func (s *Store) ClearDraft() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.activeDraftPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove active draft: %w", err)
	}
	return nil
}

// SaveSession persists the session to disk with GC. Thread-safe.
func (s *Store) SaveSession(session *ReviewSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveSessionInternal(session)
}

func (s *Store) saveSessionInternal(session *ReviewSession) error {
	if session.SchemaVersion == 0 {
		session.SchemaVersion = currentSchemaVersion
	}
	if session.ReviewRunID == "" {
		session.ReviewRunID = session.ID
	}

	if err := os.MkdirAll(s.sessionDir(), 0700); err != nil {
		return fmt.Errorf("create session dir: %w", err)
	}

	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal session: %w", err)
	}

	archiveName := fmt.Sprintf("session-%d.json", time.Now().UnixNano())
	archivePath := filepath.Join(s.sessionDir(), archiveName)
	if err := atomicWriteFile(archivePath, data); err != nil {
		return fmt.Errorf("write archive session: %w", err)
	}

	latestPath := s.latestSessionPath()
	if err := atomicWriteFile(latestPath, data); err != nil {
		return fmt.Errorf("write latest session: %w", err)
	}

	if err := s.gc(); err != nil {
		return fmt.Errorf("garbage collect sessions: %w", err)
	}

	return nil
}

func atomicWriteFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".session-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func (s *Store) gc() error {
	dir := s.sessionDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read session directory: %w", err)
	}

	type sessionFile struct {
		path    string
		modTime time.Time
	}

	var sessions []sessionFile
	cutoff := time.Now().AddDate(0, 0, -maxAgeDays)

	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "session-") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return fmt.Errorf("stat session %q: %w", e.Name(), err)
		}
		sessions = append(sessions, sessionFile{
			path:    filepath.Join(dir, e.Name()),
			modTime: info.ModTime(),
		})
	}

	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].modTime.After(sessions[j].modTime)
	})

	for i, s := range sessions {

		if i < maxSessions || s.modTime.After(cutoff) {
			continue
		}
		if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove expired session %q: %w", s.path, err)
		}
	}
	return nil
}

// HasPreviousSession checks if a previous session exists.
func (s *Store) HasPreviousSession() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := os.Stat(s.latestSessionPath())
	return err == nil
}

// ResetSession starts a fresh active session while retaining archived history.
// It is used when the server changes repository or comparison context, where
// carrying comments and file review hashes into the new context is unsafe.
func (s *Store) ResetSession() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.latestSessionPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reset latest session: %w", err)
	}
	if err := os.Remove(s.activeDraftPath()); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reset active draft: %w", err)
	}
	return nil
}

// LoadAndModify atomically loads a session, applies a mutation function, and saves.
// This prevents race conditions between concurrent requests.
func (s *Store) LoadAndModify(fn func(*ReviewSession) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	session, err := s.loadSessionInternal()
	if err != nil {
		return err
	}

	if err := fn(session); err != nil {
		return err
	}

	return s.saveSessionInternal(session)
}

// ComputeFingerprint returns a stable hash for a repo root path.
func ComputeFingerprint(root string) string {
	h := sha256.Sum256([]byte(root))
	return fmt.Sprintf("%x", h[:8])
}

func generateID() string {
	return fmt.Sprintf("session-%d", time.Now().UnixMilli())
}
