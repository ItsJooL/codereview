package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/review"
	"itsjool.com/code-review/internal/state"
)

type submissionResponse struct {
	Status           string `json:"status"`
	SubmissionID     string `json:"submissionId"`
	SubmissionDigest string `json:"submissionDigest"`
	Iteration        int    `json:"iteration"`
}

func canonicalSubmissionDigest(payload state.ReviewPayload) (string, error) {
	payload.SubmissionDigest = ""
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal submission: %w", err)
	}
	return canonicalSubmissionJSONDigest(raw)
}

func canonicalSubmissionJSON(value map[string]any) ([]byte, error) {
	var canonical bytes.Buffer
	if err := writeCanonicalSubmissionJSON(&canonical, value); err != nil {
		return nil, fmt.Errorf("encode canonical submission: %w", err)
	}
	return canonical.Bytes(), nil
}

func writeCanonicalSubmissionJSON(out *bytes.Buffer, value any) error {
	switch value := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		if value {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case string:
		writeCanonicalJSONString(out, value)
	case float64:
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		out.Write(raw)
	case json.Number:
		if _, err := strconv.ParseFloat(string(value), 64); err != nil {
			return fmt.Errorf("invalid JSON number %q", value)
		}
		out.WriteString(string(value))
	case []any:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := writeCanonicalSubmissionJSON(out, item); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareJavaScriptStrings(keys[i], keys[j]) < 0
		})
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			writeCanonicalJSONString(out, key)
			out.WriteByte(':')
			if err := writeCanonicalSubmissionJSON(out, value[key]); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	default:
		return fmt.Errorf("unsupported JSON value %T", value)
	}
	return nil
}

func writeCanonicalJSONString(out *bytes.Buffer, value string) {
	const hex = "0123456789abcdef"
	out.WriteByte('"')
	for _, char := range value {
		switch char {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if char < 0x20 {
				out.WriteString(`\u00`)
				out.WriteByte(hex[char>>4])
				out.WriteByte(hex[char&0x0f])
			} else {
				out.WriteRune(char)
			}
		}
	}
	out.WriteByte('"')
}

func compareJavaScriptStrings(left, right string) int {
	leftUnits := utf16.Encode([]rune(left))
	rightUnits := utf16.Encode([]rune(right))
	for i := 0; i < len(leftUnits) && i < len(rightUnits); i++ {
		if leftUnits[i] < rightUnits[i] {
			return -1
		}
		if leftUnits[i] > rightUnits[i] {
			return 1
		}
	}
	switch {
	case len(leftUnits) < len(rightUnits):
		return -1
	case len(leftUnits) > len(rightUnits):
		return 1
	default:
		return 0
	}
}

func canonicalSubmissionJSONDigest(raw []byte) (string, error) {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("parse submission: %w", err)
	}
	delete(value, "submissionDigest")
	canonical, err := canonicalSubmissionJSON(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return fmt.Sprintf("%x", sum), nil
}

func (s *Server) registerRoutes() {

	s.mux.HandleFunc("/api/info", securityHeadersMiddleware(jsonMiddleware(s.handleInfo)))
	s.mux.HandleFunc("/api/files", securityHeadersMiddleware(jsonMiddleware(s.handleFiles)))
	s.mux.HandleFunc("/api/untracked/", securityHeadersMiddleware(jsonMiddleware(s.handleUntrackedDirectory)))
	s.mux.HandleFunc("/api/diff/", securityHeadersMiddleware(jsonMiddleware(s.handleDiff)))
	s.mux.HandleFunc("/api/preview/", securityHeadersMiddleware(jsonMiddleware(s.handlePreview)))
	s.mux.HandleFunc("/api/checkpoints", securityHeadersMiddleware(jsonMiddleware(s.handleCheckpoints)))
	s.mux.HandleFunc("/api/session", securityHeadersMiddleware(jsonMiddleware(s.handleSession)))
	s.mux.HandleFunc("/api/draft", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleDraft))))
	s.mux.HandleFunc("/api/keepalive", securityHeadersMiddleware(s.handleKeepalive))
	s.mux.HandleFunc("/api/branches", securityHeadersMiddleware(jsonMiddleware(s.handleBranches)))
	s.mux.HandleFunc("/api/submodules", securityHeadersMiddleware(jsonMiddleware(s.handleSubmodules)))
	s.mux.HandleFunc("/api/submodule-diff/", securityHeadersMiddleware(jsonMiddleware(s.handleSubmoduleDiff)))
	s.mux.HandleFunc("/api/worktrees", securityHeadersMiddleware(jsonMiddleware(s.handleWorktrees)))
	s.mux.HandleFunc("/api/repositories", securityHeadersMiddleware(jsonMiddleware(s.handleRepositories)))
	s.mux.HandleFunc("/api/repository-tree", securityHeadersMiddleware(jsonMiddleware(s.handleRepositoryTree)))
	s.mux.HandleFunc("/api/repositories/switch", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleSwitchRepository))))

	s.mux.HandleFunc("/api/submit-review", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleSubmitReview))))
	s.mux.HandleFunc("/api/reload", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleReload))))
	s.mux.HandleFunc("/api/worktrees/create", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleCreateWorktree))))
	s.mux.HandleFunc("/api/worktrees/switch", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleSwitchWorktree))))
	s.mux.HandleFunc("/api/worktrees/remove", securityHeadersMiddleware(s.csrfMiddleware(jsonMiddleware(s.handleRemoveWorktree))))

	s.mux.HandleFunc("/", securityHeadersMiddleware(s.handleStatic))
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	snapshot, err := s.ComparisonSnapshot(r.Context())
	if err != nil {
		jsonError(w, "capture snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}

	info := map[string]interface{}{
		"status":           "ok",
		"version":          "dev",
		"root":             repoInfo.Root,
		"branch":           repoInfo.Branch,
		"head":             repoInfo.HeadSHA,
		"worktree":         repoInfo.IsWorktree,
		"csrfToken":        s.csrfToken,
		"effectiveBase":    s.GetBaseBranch(),
		"repoKey":          git.ReviewContextKey(repoInfo),
		"contextKey":       s.effectiveContextKey(repoInfo, s.GetBaseRef()),
		"agentMessage":     s.agentMessage,
		"snapshot":         snapshot,
		"requestTimeoutMs": s.requestTimeout.Milliseconds(),
	}

	json.NewEncoder(w).Encode(info)
}

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	reviewSvc := s.ReviewSvc()

	snapshot, err := s.ComparisonSnapshot(r.Context())
	if err != nil {
		jsonError(w, "capture snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}

	var fileReport review.ChangedFilesReport
	if s.opts.IncludeWorkingTree {
		fileReport, err = reviewSvc.GetChangedFilesFastReportContext(r.Context(), snapshot.BaseSHA, snapshot.HeadSHA)
	} else {
		fileReport, err = reviewSvc.GetChangedFilesFastReportWithOptionsContext(r.Context(), snapshot.BaseSHA, snapshot.HeadSHA, false)
	}
	if err != nil {
		jsonError(w, "get files: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if err := git.ValidatePathspecs(s.reviewPaths); err != nil {
		jsonErrorCode(w, "invalid_pathspec", err.Error(), http.StatusBadRequest)
		return
	}
	files := filterReviewPaths(fileReport.Files, s.reviewPaths)
	prevSession, _ := s.store.LoadSession()
	reviewSvc.MarkUpdatedFiles(files, prevSession)

	json.NewEncoder(w).Encode(map[string]any{
		"contextKey":           s.effectiveContextKey(repoInfo, s.GetBaseRef()),
		"snapshot":             snapshot,
		"files":                files,
		"untrackedDirectories": fileReport.UntrackedDirectories,
		"listingTruncated":     fileReport.ListingTruncated,
		"requestedPathspecs":   append([]string(nil), s.reviewPaths...),
		"pathFilterEmpty":      len(s.reviewPaths) > 0 && len(files) == 0,
	})
}

func filterReviewPaths(files []git.FileEntry, paths []string) []git.FileEntry {
	if len(paths) == 0 {
		return files
	}
	filtered := make([]git.FileEntry, 0, len(files))
	for _, file := range files {
		if git.MatchPathspecs(file.Path, paths) {
			filtered = append(filtered, file)
		}
	}
	return filtered
}

func (s *Server) handleUntrackedDirectory(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	requestedSnapshot := r.URL.Query().Get("snapshot")
	if requestedSnapshot == "" {
		jsonErrorCode(w, "snapshot_required", "snapshot is required for directory expansion", http.StatusBadRequest)
		return
	}
	_, stale, err := s.RequireReviewSnapshot(r.Context(), requestedSnapshot)
	if err != nil {
		jsonError(w, "capture snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if stale {
		jsonErrorCode(w, "stale_snapshot", "review context changed; reload before expanding this directory", http.StatusConflict)
		return
	}
	directory, err := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/api/untracked/"))
	if err != nil || !validRepoRelativePath(directory) || !pathContainedByRepo(repoInfo.Root, directory) {
		jsonError(w, "invalid untracked directory path", http.StatusBadRequest)
		return
	}
	info, err := os.Stat(filepath.Join(repoInfo.Root, filepath.FromSlash(directory)))
	if err != nil || !info.IsDir() {
		jsonError(w, "untracked path is not a directory", http.StatusBadRequest)
		return
	}
	report, err := s.ReviewSvc().ExpandUntrackedDirectoryContext(r.Context(), directory)
	if err != nil {
		jsonError(w, "expand untracked directory: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"snapshot": requestedSnapshot, "path": directory, "files": report.Files, "listingTruncated": report.Truncated})
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()

	fileKey, a, b, ok := s.parseDiffParams(w, r)
	if !ok {
		return
	}
	if info, statErr := os.Stat(filepath.Join(s.RepoInfo().Root, filepath.FromSlash(fileKey))); statErr == nil && info.IsDir() {
		jsonErrorCode(w, "directory_not_reviewable", "select a file inside this untracked directory", http.StatusBadRequest)
		return
	}
	requestedSnapshot := r.URL.Query().Get("snapshot")
	if requestedSnapshot == "" {
		jsonErrorCode(w, "snapshot_required", "snapshot is required for diff requests", http.StatusBadRequest)
		return
	}
	snapshot, stale, err := s.RequireReviewSnapshot(r.Context(), requestedSnapshot)
	if err != nil {
		jsonError(w, "capture snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if stale {
		jsonErrorCode(w, "stale_snapshot", "review context generation is no longer active; refresh before requesting a diff", http.StatusConflict)
		return
	}

	contextLines := r.URL.Query().Get("context")
	if contextLines == "" {
		contextLines = "3"
	}
	contextValue, parseErr := strconv.Atoi(contextLines)
	if parseErr != nil || contextValue < 0 || contextValue > 10000 {
		jsonError(w, "context must be an integer between 0 and 10000", http.StatusBadRequest)
		return
	}
	contextLines = strconv.Itoa(contextValue)

	var fd *git.FileDiff

	if b == "working-tree" || b == "working" {
		fd, err = s.getWorkingTreeDiff(r.Context(), fileKey, a, contextLines)
	} else {
		fd, err = git.GetDiffWithContextContext(r.Context(), repoInfo.Root, a, b, fileKey, contextLines)
	}

	if err != nil {
		jsonError(w, "get diff: "+err.Error(), http.StatusInternalServerError)
		return
	}
	fd.SnapshotID = snapshot.ID

	json.NewEncoder(w).Encode(map[string]any{"snapshot": snapshot, "diff": fd})
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	if r.Method != http.MethodGet {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	requestedSnapshot := r.URL.Query().Get("snapshot")
	if requestedSnapshot == "" {
		jsonErrorCode(w, "snapshot_required", "snapshot is required for preview requests", http.StatusBadRequest)
		return
	}
	_, stale, err := s.RequireReviewSnapshot(r.Context(), requestedSnapshot)
	if err != nil {
		jsonError(w, "capture snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if stale {
		jsonErrorCode(w, "stale_snapshot", "review context generation is no longer active; refresh before requesting a preview", http.StatusConflict)
		return
	}
	filePath := strings.TrimPrefix(r.URL.Path, "/api/preview/")
	unescaped, err := url.PathUnescape(filePath)
	if err != nil || !validRepoRelativePath(unescaped) {
		jsonError(w, "invalid preview path", http.StatusBadRequest)
		return
	}
	repoRoot := s.RepoInfo().Root
	if !pathContainedByRepo(repoRoot, unescaped) {
		jsonError(w, "preview path escapes repository", http.StatusBadRequest)
		return
	}
	preview, err := git.LoadBinaryPreview(repoRoot, unescaped)
	if err != nil {
		jsonError(w, "preview unavailable: "+err.Error(), http.StatusUnsupportedMediaType)
		return
	}
	json.NewEncoder(w).Encode(preview)
}

func (s *Server) handleCheckpoints(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	snapshot, err := s.ComparisonSnapshot(r.Context())
	if err != nil {
		jsonError(w, "capture snapshot: "+err.Error(), http.StatusInternalServerError)
		return
	}

	base := s.GetBaseBranch()
	cps, err := git.GetCheckpointsContext(r.Context(), repoInfo.Root, base)
	if err != nil {
		jsonError(w, "get checkpoints: "+err.Error(), http.StatusInternalServerError)
		return
	}

	fileTouchMap, err := git.GetFileTouchMapContext(r.Context(), repoInfo.Root, cps)
	if err != nil {
		jsonErrorCode(w, "timeline_unavailable", "get file touch map: "+err.Error(), http.StatusInternalServerError)
		return
	}
	result := map[string]interface{}{
		"checkpoints":  cps,
		"fileTouchMap": fileTouchMap,
		"timeline":     "first-parent",
		"snapshot":     snapshot,
	}
	json.NewEncoder(w).Encode(result)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	session, err := s.store.LoadSession()
	if err != nil {
		jsonError(w, "load session: "+err.Error(), http.StatusInternalServerError)
		return
	}

	activeContext := s.effectiveContextKey(s.RepoInfo(), s.GetBaseRef())
	json.NewEncoder(w).Encode(struct {
		*state.ReviewSession
		ActiveContextKey string `json:"activeContextKey"`
	}{ReviewSession: session, ActiveContextKey: activeContext})
}

func (s *Server) handleDraft(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	var draft state.ReviewDraft
	if err := json.NewDecoder(r.Body).Decode(&draft); err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if len(draft.Summary) > 10000 {
		jsonError(w, "summary too long (max 10000 characters)", http.StatusBadRequest)
		return
	}
	if len(draft.Comments) > 1000 {
		jsonError(w, "too many comments (max 1000)", http.StatusBadRequest)
		return
	}
	for _, comment := range draft.Comments {
		if !validRepoRelativePath(comment.FilePath) {
			jsonError(w, "invalid comment filePath", http.StatusBadRequest)
			return
		}
		if len(comment.Content) > 10000 {
			jsonError(w, "comment content too long (max 10000 characters)", http.StatusBadRequest)
			return
		}
	}
	if draft.Reviewed == nil {
		draft.Reviewed = make(map[string]state.FileReviewState)
	}
	if draft.Comments == nil {
		draft.Comments = []state.LineComment{}
	}
	if err := s.SaveDraftContext(r.Context(), draft); err != nil {
		if errors.Is(err, ErrStaleReviewContext) {
			jsonErrorCode(w, "stale_snapshot", "review context changed; reload before saving this draft", http.StatusConflict)
			return
		}
		jsonError(w, "save draft: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleSubmitReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)

	raw, err := io.ReadAll(r.Body)
	if err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	var payload state.ReviewPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if payload.Verdict == "" {
		jsonError(w, "verdict is required", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(payload.SubmissionID) == "" {
		jsonErrorCode(w, "submission_id_required", "submissionId is required", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(payload.SubmissionDigest) == "" {
		jsonErrorCode(w, "submission_digest_required", "submissionDigest is required", http.StatusBadRequest)
		return
	}
	digest, err := canonicalSubmissionJSONDigest(raw)
	if err != nil {
		jsonErrorCode(w, "invalid_submission", err.Error(), http.StatusBadRequest)
		return
	}
	if payload.SubmissionDigest != digest {
		jsonErrorCode(w, "submission_digest_mismatch", "submissionDigest does not match the submitted payload", http.StatusBadRequest)
		return
	}
	if payload.Verdict != state.VerdictApproved &&
		payload.Verdict != state.VerdictNeedsChange &&
		payload.Verdict != state.VerdictComments &&
		payload.Verdict != state.VerdictCancelled {
		jsonError(w, "invalid verdict", http.StatusBadRequest)
		return
	}

	if len(payload.Summary) > 10000 {
		jsonError(w, "summary too long (max 10000 characters)", http.StatusBadRequest)
		return
	}

	if len(payload.Comments) > 1000 {
		jsonError(w, "too many comments (max 1000)", http.StatusBadRequest)
		return
	}
	for _, c := range payload.Comments {
		if len(c.Content) > 10000 {
			jsonError(w, "comment content too long (max 10000 characters)", http.StatusBadRequest)
			return
		}
		if c.LineNumber < 0 {
			jsonError(w, "invalid line number", http.StatusBadRequest)
			return
		}
		if c.LineType != "" && c.LineType != "old" && c.LineType != "new" && c.LineType != "block" {
			jsonError(w, "invalid line type", http.StatusBadRequest)
			return
		}
	}

	s.submitMu.Lock()
	defer s.submitMu.Unlock()
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()

	activeContext := s.effectiveContextKey(s.RepoInfo(), s.GetBaseRef())
	if strings.TrimSpace(payload.ContextKey) == "" {
		jsonErrorCode(w, "context_key_required", "contextKey is required", http.StatusBadRequest)
		return
	}
	if payload.ContextKey != activeContext {
		jsonErrorCode(w, "stale_context", "review context changed; reload before submitting", http.StatusConflict)
		return
	}
	if strings.TrimSpace(payload.SnapshotID) == "" {
		jsonErrorCode(w, "snapshot_required", "snapshotId is required", http.StatusBadRequest)
		return
	}

	existing, loadErr := s.store.LoadSession()
	if loadErr != nil {
		jsonErrorCode(w, "persistence_failure", "load existing submission: "+loadErr.Error(), http.StatusInternalServerError)
		return
	}
	if existing.SubmissionID != "" {
		if existing.SubmissionID == payload.SubmissionID && existing.SubmissionDigest == digest {
			json.NewEncoder(w).Encode(submissionResponse{"ok", existing.SubmissionID, existing.SubmissionDigest, existing.Iteration})
			return
		}
		if existing.SubmissionID == payload.SubmissionID {
			jsonErrorCode(w, "submission_conflict", "submissionId has already been used for a different payload", http.StatusConflict)
			return
		}
	}
	// A finalized session records the last review, not a one-time lock for the
	// context. A new submission ID represents a subsequent review iteration;
	// the snapshot check below still prevents that review from writing stale
	// browser state.

	if _, stale, snapshotErr := s.ValidateComparisonSnapshot(r.Context(), payload.SnapshotID); snapshotErr != nil {
		jsonError(w, "validate comparison snapshot: "+snapshotErr.Error(), http.StatusInternalServerError)
		return
	} else if stale {
		jsonErrorCode(w, "stale_snapshot", "review context changed; reload before submitting", http.StatusConflict)
		return
	}

	payload.SubmissionDigest = digest
	session, err := s.ReviewSvc().ProcessReviewSubmissionContext(r.Context(), payload)
	if err != nil {
		jsonErrorCode(w, "persistence_failure", "process submission: "+err.Error(), http.StatusInternalServerError)
		return
	}

	s.submitted = true
	s.submitOnce.Do(func() {
		s.submitCh <- payload
	})

	json.NewEncoder(w).Encode(submissionResponse{"ok", session.SubmissionID, session.SubmissionDigest, session.Iteration})
}

func (s *Server) handleKeepalive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	s.trackConnection()
	defer s.untrackConnection()

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.shutdownCh:
			return
		default:
			fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
			timer := time.NewTimer(15 * time.Second)
			select {
			case <-r.Context().Done():
				timer.Stop()
				return
			case <-s.shutdownCh:
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}
}

func (s *Server) handleBranches(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	lines, err := git.RunLinesContext(r.Context(), repoInfo.Root, "branch", "--format=%(refname:short)")
	if err != nil {
		jsonError(w, "get branches: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(lines)
}

func (s *Server) handleSubmodules(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	submodules, err := git.DiscoverSubmodulesContext(r.Context(), repoInfo.Root)
	if err != nil {
		jsonError(w, "get submodules: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(submodules)
}

func (s *Server) handleRepositoryTree(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	root := s.workspaceRoot
	if root == "" {
		root = s.RepoInfo().Root
	}
	tree, _, err := git.DiscoverRepositoryTreeWithLimitsContext(r.Context(), root, git.DiscoveryLimits{
		RepoDepth:      s.opts.WorkspaceDepth,
		SubmoduleDepth: s.opts.SubmoduleDepth,
		MaxContexts:    s.opts.MaxDiscoveryContexts,
	})
	if err != nil {
		jsonError(w, "discover repository tree: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(tree)
}

func (s *Server) handleSubmoduleDiff(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	if r.Method != http.MethodGet {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	repoInfo := s.RepoInfo()
	requestedSnapshot := r.URL.Query().Get("snapshot")
	if requestedSnapshot == "" {
		jsonError(w, "missing comparison snapshot", http.StatusBadRequest)
		return
	}
	_, stale, snapshotErr := s.RequireReviewSnapshot(r.Context(), requestedSnapshot)
	if snapshotErr != nil {
		jsonError(w, "validate comparison snapshot: "+snapshotErr.Error(), http.StatusInternalServerError)
		return
	}
	if stale {
		jsonErrorCode(w, "stale_comparison", "review context generation is no longer active; refresh the review", http.StatusConflict)
		return
	}

	submodulePath := strings.TrimPrefix(r.URL.Path, "/api/submodule-diff/")
	unescaped, err := url.PathUnescape(submodulePath)
	if err != nil || !validRepoRelativePath(unescaped) {
		jsonError(w, "invalid submodule path", http.StatusBadRequest)
		return
	}
	submodulePath = unescaped
	submodules, err := git.DiscoverSubmodulesContext(r.Context(), repoInfo.Root)
	if err != nil {
		jsonError(w, "get submodules: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var selected *git.RepositoryNode
	tree, _, treeErr := git.DiscoverRepositoryTreeWithLimitsContext(r.Context(), repoInfo.Root, git.DiscoveryLimits{
		RepoDepth:      0,
		SubmoduleDepth: s.opts.SubmoduleDepth,
		MaxContexts:    s.opts.MaxDiscoveryContexts,
	})
	if treeErr == nil {
		selected = findSubmoduleNode(tree, submodulePath, "")
	}
	if selected == nil {
		for _, submodule := range submodules {
			if submodule.Path == submodulePath {
				selected = &git.RepositoryNode{
					Key:          "submodule:" + git.RepositoryKey(repoInfo.Root) + ":" + submodule.Path,
					Root:         filepath.Join(repoInfo.Root, filepath.FromSlash(submodule.Path)),
					RelativePath: submodule.Path,
					Initialized:  submodule.Initialized,
					IsSubmodule:  true,
					Submodule:    &submodule,
				}
				if submodule.Initialized {
					selected.Info, _ = git.DiscoverRepoContext(r.Context(), selected.Root)
				}
				break
			}
		}
	}
	if selected == nil {
		jsonError(w, "unknown submodule", http.StatusNotFound)
		return
	}

	base := s.GetBaseBranch()
	diff, err := git.GetSubmoduleDiffContext(r.Context(), repoInfo, *selected, base)
	if err != nil {
		jsonError(w, "get submodule diff: "+err.Error(), http.StatusInternalServerError)
		return
	}
	diff.SnapshotID = requestedSnapshot
	json.NewEncoder(w).Encode(diff)
}

func findSubmoduleNode(nodes []git.RepositoryNode, requested, prefix string) *git.RepositoryNode {
	for i := range nodes {
		nodePath := nodes[i].RepositoryPath
		if nodePath == "" {
			nodePath = filepath.ToSlash(filepath.Join(prefix, nodes[i].RelativePath))
		}
		if nodes[i].IsSubmodule && nodePath == requested {
			return &nodes[i]
		}
		if found := findSubmoduleNode(nodes[i].Children, requested, nodePath); found != nil {
			return found
		}
	}
	return nil
}

func (s *Server) handleWorktrees(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	repoInfo := s.RepoInfo()
	worktrees, err := git.DiscoverWorktreesContext(r.Context(), repoInfo.Root)
	if err != nil {
		jsonError(w, "get worktrees: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(worktrees)
}

type repositoryResponse struct {
	Key               string `json:"key"`
	Root              string `json:"root"`
	Type              string `json:"type"`
	ParentKey         string `json:"parentKey,omitempty"`
	RelativePath      string `json:"relativePath"`
	RepositoryPath    string `json:"repositoryPath,omitempty"`
	Depth             int    `json:"depth"`
	IsSubmodule       bool   `json:"isSubmodule"`
	Initialized       bool   `json:"initialized"`
	Branch            string `json:"branch"`
	HeadSHA           string `json:"headSha"`
	IsActive          bool   `json:"isActive"`
	IsWorktree        bool   `json:"isWorktree"`
	Detached          bool   `json:"detached,omitempty"`
	Dirty             bool   `json:"dirty,omitempty"`
	StagedCount       int    `json:"stagedCount,omitempty"`
	UnstagedCount     int    `json:"unstagedCount,omitempty"`
	UntrackedCount    int    `json:"untrackedCount,omitempty"`
	UnavailableReason string `json:"unavailableReason,omitempty"`
}

type repositoryListResponse struct {
	Contexts  []repositoryResponse `json:"contexts"`
	Discovery git.DiscoveryReport  `json:"discovery"`
}

func (s *Server) handleRepositories(w http.ResponseWriter, r *http.Request) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	if r.URL.Query().Get("refresh") == "1" {
		s.invalidateRepositoryRegistry()
	}
	active := s.RepoInfo()
	registry, err := s.repositoryRegistryFor(r.Context())
	if err != nil {
		jsonError(w, "discover repositories: "+err.Error(), http.StatusInternalServerError)
		return
	}
	result := flattenRepositoryResponses(registry.tree, active.Root)
	json.NewEncoder(w).Encode(repositoryListResponse{Contexts: result, Discovery: registry.report})
}

func flattenRepositoryResponses(nodes []git.RepositoryNode, activeRoot string) []repositoryResponse {
	result := make([]repositoryResponse, 0)
	var visit func([]git.RepositoryNode)
	visit = func(current []git.RepositoryNode) {
		for _, node := range current {
			response := repositoryResponse{
				Key:               node.Key,
				Root:              node.Root,
				Type:              node.Type,
				ParentKey:         node.ParentKey,
				RelativePath:      node.RelativePath,
				RepositoryPath:    node.RepositoryPath,
				Depth:             node.Depth,
				IsSubmodule:       node.IsSubmodule,
				Initialized:       node.Initialized,
				IsActive:          node.Root == activeRoot,
				Detached:          node.Detached,
				Dirty:             node.Dirty,
				StagedCount:       node.StagedCount,
				UnstagedCount:     node.UnstagedCount,
				UntrackedCount:    node.UntrackedCount,
				UnavailableReason: node.UnavailableReason,
			}
			if node.Info != nil {
				response.Branch = node.Branch
				response.HeadSHA = node.HeadSHA
				response.IsWorktree = node.Info.IsWorktree
			}
			result = append(result, response)
			visit(node.Children)
		}
	}
	visit(nodes)
	return result
}

func (s *Server) handleSwitchRepository(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	var req struct {
		Path string `json:"path"`
		Key  string `json:"key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Path == "" && req.Key == "") {
		jsonError(w, "repository path or key is required", http.StatusBadRequest)
		return
	}
	registry, err := s.repositoryRegistryFor(r.Context())
	if err != nil {
		jsonError(w, "discover repositories: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var selected *git.RepositoryNode
	if req.Key != "" {
		selected = registry.byKey[req.Key]
		if selected == nil || !selected.Initialized || selected.Info == nil {
			jsonError(w, "repository is not an initialized discovered repository", http.StatusBadRequest)
			return
		}
		if req.Path != "" && filepath.Clean(req.Path) != filepath.Clean(selected.Root) {
			jsonError(w, "repository key and path do not match", http.StatusBadRequest)
			return
		}
		req.Path = selected.Root
	}
	if selected == nil {
		selected = registry.byRoot[filepath.Clean(req.Path)]
	}
	if selected == nil || !selected.Initialized {
		jsonError(w, "repository is outside the workspace", http.StatusForbidden)
		return
	}

	newRepoInfo, err := git.DiscoverRepoContext(r.Context(), selected.Root)
	if err != nil {
		jsonError(w, "discover repository: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.switchRepoLocked(newRepoInfo); err != nil {
		jsonError(w, "switch repository: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":        "ok",
		"key":           git.ReviewContextKey(*newRepoInfo),
		"root":          newRepoInfo.Root,
		"branch":        newRepoInfo.Branch,
		"head":          newRepoInfo.HeadSHA,
		"effectiveBase": s.GetBaseBranch(),
	})
}

func (s *Server) isAllowedRepositoryPath(ctx context.Context, requested string) bool {
	registry, err := s.repositoryRegistryFor(ctx)
	if err != nil {
		return false
	}
	node := registry.byRoot[filepath.Clean(requested)]
	return node != nil && node.Initialized
}

func (s *Server) findRepositoryNode(ctx context.Context, key string) *git.RepositoryNode {
	registry, err := s.repositoryRegistryFor(ctx)
	if err != nil {
		return nil
	}
	return registry.byKey[key]
}

func findNodeByKey(nodes []git.RepositoryNode, key string) *git.RepositoryNode {
	for i := range nodes {
		if nodes[i].Key == key {
			return &nodes[i]
		}
		if child := findNodeByKey(nodes[i].Children, key); child != nil {
			return child
		}
	}
	return nil
}

func flattenRepositoryResponsesForServer(ctx context.Context, root string, depth int) []repositoryResponse {
	limits := git.DefaultDiscoveryLimits()
	limits.RepoDepth = depth
	tree, _, err := git.DiscoverRepositoryTreeWithLimitsContext(ctx, root, limits)
	if err != nil {
		return nil
	}
	return flattenRepositoryResponses(tree, "")
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

	var req struct {
		Base string `json:"base"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if req.Base != "" {
		if strings.HasPrefix(req.Base, "-") || strings.ContainsAny(req.Base, "\x00\r\n") {
			jsonError(w, "invalid base ref", http.StatusBadRequest)
			return
		}
		if err := s.ReloadBaseContext(r.Context(), req.Base); err != nil {
			jsonError(w, "reload base: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "base": s.GetBaseRef()})
}

func (s *Server) parseDiffParams(w http.ResponseWriter, r *http.Request) (fileKey, a, b string, ok bool) {
	fileKey = strings.TrimPrefix(r.URL.Path, "/api/diff/")
	unescaped, err := url.PathUnescape(fileKey)
	if err != nil || !validRepoRelativePath(unescaped) {
		jsonError(w, "invalid file path", http.StatusBadRequest)
		return "", "", "", false
	}
	fileKey = unescaped

	a = r.URL.Query().Get("a")
	b = r.URL.Query().Get("b")

	if !validGitRef(a) || !validGitRef(b) {
		jsonError(w, "invalid or missing a or b params", http.StatusBadRequest)
		return "", "", "", false
	}

	return fileKey, a, b, true
}

func validGitRef(ref string) bool {
	return ref != "" && len(ref) <= 512 && !strings.HasPrefix(ref, "-") && !strings.ContainsAny(ref, "\x00\r\n")
}

func validRepoRelativePath(filePath string) bool {
	if filePath == "" || strings.HasPrefix(filePath, "/") || strings.ContainsRune(filePath, '\x00') {
		return false
	}
	clean := path.Clean(filePath)
	return clean == filePath && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

func pathContainedByRepo(repoRoot, relative string) bool {
	root, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return false
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (s *Server) getWorkingTreeDiff(ctx context.Context, fileKey, ref, contextLines string) (*git.FileDiff, error) {
	repoInfo := s.RepoInfo()
	return git.GetDiffWithContextContext(ctx, repoInfo.Root, ref, "", fileKey, contextLines)
}

func jsonError(w http.ResponseWriter, message string, code int) {
	if code >= http.StatusInternalServerError {
		jsonErrorCode(w, "git_operation_failure", "operation failed; retry after reloading the review context", code)
		return
	}
	jsonErrorCode(w, "", message, code)
}

func jsonErrorCode(w http.ResponseWriter, errorCode, message string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	response := map[string]string{"error": message}
	if errorCode != "" {
		response["code"] = errorCode
	}
	json.NewEncoder(w).Encode(response)
}

func (s *Server) handleCreateWorktree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	repoInfo := s.RepoInfo()

	var req struct {
		Branch string `json:"branch"`
		Path   string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Branch == "" {
		jsonError(w, "branch is required", http.StatusBadRequest)
		return
	}
	if !validGitRef(req.Branch) || strings.ContainsAny(req.Path, "\x00\r\n") || strings.HasPrefix(req.Path, "-") {
		jsonError(w, "invalid branch or worktree path", http.StatusBadRequest)
		return
	}

	if err := git.CreateWorktreeContext(r.Context(), repoInfo.Root, req.Branch, req.Path); err != nil {
		jsonError(w, "create worktree: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.invalidateRepositoryRegistry()

	worktrees, err := git.DiscoverWorktreesContext(r.Context(), repoInfo.Root)
	if err != nil {
		jsonError(w, "get worktrees: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(worktrees)
}

func (s *Server) handleSwitchWorktree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Path == "" {
		jsonError(w, "path is required", http.StatusBadRequest)
		return
	}
	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	current := s.RepoInfo()
	worktrees, err := git.DiscoverWorktreesContext(r.Context(), current.Root)
	if err != nil {
		jsonError(w, "get worktrees: "+err.Error(), http.StatusInternalServerError)
		return
	}
	registered := false
	for _, worktree := range worktrees {
		if filepath.Clean(worktree.Path) == filepath.Clean(req.Path) && !worktree.IsBare && !worktree.Prunable {
			registered = true
			break
		}
	}
	if !registered {
		jsonError(w, "worktree is not registered with the active repository", http.StatusBadRequest)
		return
	}

	newRepoInfo, err := git.DiscoverRepoContext(r.Context(), req.Path)
	if err != nil {
		jsonError(w, "discover repo: "+err.Error(), http.StatusBadRequest)
		return
	}

	if err := s.switchRepoLocked(newRepoInfo); err != nil {
		jsonError(w, "switch worktree: "+err.Error(), http.StatusInternalServerError)
		return
	}

	info := map[string]interface{}{
		"status":        "ok",
		"key":           git.ReviewContextKey(*newRepoInfo),
		"root":          newRepoInfo.Root,
		"branch":        newRepoInfo.Branch,
		"head":          newRepoInfo.HeadSHA,
		"effectiveBase": s.GetBaseBranch(),
	}
	json.NewEncoder(w).Encode(info)
}

func (s *Server) handleRemoveWorktree(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	repoInfo := s.RepoInfo()

	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Path == "" {
		jsonError(w, "path is required", http.StatusBadRequest)
		return
	}
	worktrees, err := git.DiscoverWorktreesContext(r.Context(), repoInfo.Root)
	if err != nil {
		jsonError(w, "get worktrees: "+err.Error(), http.StatusInternalServerError)
		return
	}
	registered := false
	for _, worktree := range worktrees {
		if filepath.Clean(worktree.Path) == filepath.Clean(req.Path) && !worktree.IsBare && !worktree.Prunable {
			if filepath.Clean(req.Path) == filepath.Clean(repoInfo.Root) {
				jsonError(w, "cannot remove the active worktree", http.StatusBadRequest)
				return
			}
			if worktree.Locked {
				jsonError(w, "cannot remove a locked worktree; unlock it with git worktree unlock first", http.StatusBadRequest)
				return
			}
			registered = true
			break
		}
		if filepath.Clean(worktree.Path) == filepath.Clean(req.Path) && worktree.Prunable {
			jsonError(w, "cannot remove a missing/prunable worktree from this operation; run git worktree prune", http.StatusBadRequest)
			return
		}
	}
	if !registered {
		jsonError(w, "worktree is not registered with the active repository", http.StatusBadRequest)
		return
	}

	if err := git.RemoveWorktreeContext(r.Context(), repoInfo.Root, req.Path); err != nil {
		jsonError(w, "remove worktree: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.invalidateRepositoryRegistry()

	worktrees, err = git.DiscoverWorktreesContext(r.Context(), repoInfo.Root)
	if err != nil {
		jsonError(w, "get worktrees: "+err.Error(), http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(worktrees)
}
