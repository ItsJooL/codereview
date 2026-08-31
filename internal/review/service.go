package review

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/state"
)

// Service handles review business logic, separated from HTTP transport.
type Service struct {
	mu       sync.RWMutex
	submitMu sync.Mutex
	repoInfo *git.RepoInfo
	Store    state.SessionStore
	baseRef  string
}

// ChangedFilesReport separates reviewable files from collapsed untracked
// directory summaries. Git reports those directories as one record when a
// repository is large; exposing the distinction prevents the UI from trying
// to request a diff for a directory and keeps initial loads bounded.
type ChangedFilesReport struct {
	Files                []git.FileEntry
	UntrackedDirectories []string
	ListingTruncated     bool
}

type UntrackedDirectoryReport struct {
	Files     []git.FileEntry
	Truncated bool
}

// ExpandUntrackedDirectoryContext resolves one collapsed directory on demand.
// The global navigator uses Git's cheap `normal` status mode; this explicit
// operation is the only place where recursive untracked enumeration occurs.
func (s *Service) ExpandUntrackedDirectoryContext(ctx context.Context, directory string) (UntrackedDirectoryReport, error) {
	repoInfo := s.repoSnapshot()
	raw, truncated, err := git.RunBytesContextPartial(ctx, repoInfo.Root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", directory)
	if err != nil {
		return UntrackedDirectoryReport{}, err
	}
	files := make([]git.FileEntry, 0)
	for _, entry := range git.UntrackedStatusEntries(raw) {
		if entry.Directory {

			files = append(files, git.FileEntry{Path: entry.Path, FileKey: git.FileKeyForRepo(repoInfo, entry.Path), Status: git.FileAdded, Repo: repoInfo.Root, IsDirectory: true})
			continue
		}
		file := git.FileEntry{Path: entry.Path, FileKey: git.FileKeyForRepo(repoInfo, entry.Path), Status: git.FileAdded, Repo: repoInfo.Root}
		file.IsBinary = workingTreeFileIsBinary(repoInfo.Root, file.Path)
		if info, statErr := os.Stat(filepath.Join(repoInfo.Root, filepath.FromSlash(file.Path))); statErr == nil && !info.IsDir() {
			file.BinarySize = info.Size()
		}
		files = append(files, file)
	}
	return UntrackedDirectoryReport{Files: files, Truncated: truncated}, nil
}

// NewService creates a new review service.
func NewService(repoInfo *git.RepoInfo, store state.SessionStore, baseRef string) *Service {
	return &Service{
		repoInfo: cloneRepoInfo(repoInfo),
		Store:    store,
		baseRef:  baseRef,
	}
}

func cloneRepoInfo(info *git.RepoInfo) *git.RepoInfo {
	if info == nil {
		return &git.RepoInfo{}
	}
	copy := *info
	return &copy
}

func (s *Service) repoSnapshot() git.RepoInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return *s.repoInfo
}

// SetRepoInfo changes the repository used by subsequent operations.
func (s *Service) SetRepoInfo(info *git.RepoInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repoInfo = cloneRepoInfo(info)
}

// GetBaseRef returns the configured base ref.
func (s *Service) GetBaseRef() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.baseRef
}

// SetBaseRef updates the base branch reference.
func (s *Service) SetBaseRef(ref string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.baseRef = ref
}

// GetBaseBranch returns the configured or detected base branch.
func (s *Service) GetBaseBranch() string {
	s.mu.RLock()
	baseRef := s.baseRef
	info := *s.repoInfo
	s.mu.RUnlock()
	if baseRef != "" {
		return baseRef
	}
	return detectDefaultBranch(info)
}

// DetectDefaultBranch tries common default branch names.
func (s *Service) DetectDefaultBranch() string {
	return detectDefaultBranch(s.repoSnapshot())
}

func detectDefaultBranch(info git.RepoInfo) string {
	for _, branch := range []string{"main", "master", "develop", "development"} {
		_, err := git.Run(info.Root, "rev-parse", "--verify", branch)
		if err == nil {
			return branch
		}
	}
	return info.Branch
}

// GetChangedFiles returns files changed between base and the actual end state
// (committed + staged + unstaged). Uses -z for NUL-delimited output to handle
// filenames with spaces and rename pairs correctly.
func (s *Service) GetChangedFiles(base, head string) ([]git.FileEntry, error) {
	return s.GetChangedFilesContext(context.Background(), base, head)
}

func (s *Service) GetChangedFilesContext(ctx context.Context, base, head string) ([]git.FileEntry, error) {
	report, err := s.GetChangedFilesReportContext(ctx, base, head)
	if err != nil {
		return nil, err
	}
	return report.Files, nil
}

// GetChangedFilesReportContext returns the bounded file navigator model for a
// repository. Untracked directories are intentionally returned as summaries;
// callers can expand them explicitly instead of paying the cost up front.
func (s *Service) GetChangedFilesReportContext(ctx context.Context, base, head string) (ChangedFilesReport, error) {
	return s.getChangedFilesReportContext(ctx, base, head, true)
}

// GetChangedFilesFastReportContext builds the initial navigator without
// reading every changed blob. Diff statistics and eager binary sniffing are
// useful decoration, but they turn a path listing into a full-content scan on
// large repositories. The selected-file diff remains authoritative and
// computes the necessary content details on demand.
func (s *Service) GetChangedFilesFastReportContext(ctx context.Context, base, head string) (ChangedFilesReport, error) {
	return s.getChangedFilesReportContext(ctx, base, head, false)
}

// GetChangedFilesFastReportWithOptionsContext builds a bounded navigator for
// either a commit range or the mutable working tree. A working-tree head is
// represented by an empty head ref for compatibility with Git's diff syntax.
func (s *Service) GetChangedFilesFastReportWithOptionsContext(ctx context.Context, base, head string, includeWorkingTree bool) (ChangedFilesReport, error) {
	return s.getChangedFilesReportContextWithOptions(ctx, base, head, false, includeWorkingTree)
}

func (s *Service) getChangedFilesReportContext(ctx context.Context, base, head string, includeMetadata bool) (ChangedFilesReport, error) {
	return s.getChangedFilesReportContextWithOptions(ctx, base, head, includeMetadata, true)
}

func (s *Service) getChangedFilesReportContextWithOptions(ctx context.Context, base, head string, includeMetadata, includeWorkingTree bool) (ChangedFilesReport, error) {
	repoInfo := s.repoSnapshot()
	repoRoot := repoInfo.Root

	diffArgs := []string{"diff", "--name-status", "-z", base}
	if !includeWorkingTree && head != "" && head != "working-tree" && head != "working" {
		diffArgs = append(diffArgs, head)
	}
	raw, diffTruncated, err := git.RunBytesContextPartial(ctx, repoRoot, diffArgs...)
	if err != nil {
		return ChangedFilesReport{}, err
	}

	files := git.ParseNameStatusZ(raw, repoRoot)
	report := ChangedFilesReport{Files: files, ListingTruncated: diffTruncated}

	var untracked []byte
	var statusTruncated bool
	if includeWorkingTree {
		untracked, statusTruncated, err = git.RunBytesContextPartial(ctx, repoRoot, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
		if err != nil {
			return ChangedFilesReport{}, err
		}
	}
	report.ListingTruncated = report.ListingTruncated || statusTruncated
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		seen[file.Path] = true
	}
	for _, entry := range git.UntrackedStatusEntries(untracked) {
		path := entry.Path
		if path == "" || seen[path] {
			continue
		}
		files = append(files, git.FileEntry{Path: path, FileKey: git.FileKeyForRepo(repoInfo, path), Status: git.FileAdded, Repo: repoRoot, IsDirectory: entry.Directory})
		if entry.Directory {
			report.UntrackedDirectories = append(report.UntrackedDirectories, path)
		}
		seen[path] = true
	}
	for i := range files {
		if files[i].Repo == "" {
			files[i].Repo = repoRoot
		}
		if files[i].FileKey == "" {
			files[i].FileKey = git.FileKeyForRepo(repoInfo, files[i].Path)
		}
	}
	if len(files) == 0 {
		report.Files = files
		return report, nil
	}

	if submodulePaths, submoduleErr := git.DiscoverSubmodulePathsContext(ctx, repoRoot); submoduleErr == nil {
		for i := range files {
			if submodulePaths[filepath.ToSlash(files[i].Path)] {
				files[i].IsSubmodule = true
				files[i].IsDirectory = false
			}
		}
	}
	if !includeMetadata {
		report.Files = files
		return report, nil
	}

	numstatRaw, err := git.RunContext(ctx, repoRoot, "diff", "--numstat", base)
	if err == nil {
		s.markDiffStats(files, numstatRaw)
		s.markBinaryFiles(files, numstatRaw)
	}

	submodules, _ := git.DiscoverSubmodulesContext(ctx, repoRoot)
	submoduleMap := make(map[string]bool, len(submodules))
	for _, sub := range submodules {
		submoduleMap[filepath.ToSlash(sub.Path)] = true
	}

	for i := range files {
		if submoduleMap[filepath.ToSlash(files[i].Path)] {
			files[i].IsSubmodule = true
		}
		if !files[i].IsDirectory && !files[i].IsBinary && files[i].Status == git.FileAdded {
			files[i].IsBinary = workingTreeFileIsBinary(repoRoot, files[i].Path)
		}
		if !files[i].IsDirectory && (files[i].IsBinary || files[i].Status == git.FileAdded) {
			if info, statErr := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(files[i].Path))); statErr == nil && !info.IsDir() {
				files[i].BinarySize = info.Size()
			}
		}
	}

	report.Files = files
	return report, nil
}

func workingTreeFileIsBinary(repoRoot, path string) bool {
	file, err := os.Open(filepath.Join(repoRoot, filepath.FromSlash(path)))
	if err != nil {
		return false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 8192))
	return err == nil && bytes.IndexByte(data, 0) >= 0
}

func (s *Service) markDiffStats(files []git.FileEntry, numstat string) {
	byPath := make(map[string]*git.FileEntry, len(files))
	for i := range files {
		byPath[files[i].Path] = &files[i]
	}
	for _, line := range strings.Split(numstat, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[0] == "-" || parts[1] == "-" {
			continue
		}
		added, addErr := strconv.Atoi(parts[0])
		removed, removeErr := strconv.Atoi(parts[1])
		if addErr != nil || removeErr != nil {
			continue
		}
		if file := byPath[parts[2]]; file != nil {
			file.DiffStat = git.DiffStat{Added: added, Removed: removed}
		}
	}
}

func (s *Service) markBinaryFiles(files []git.FileEntry, numstat string) {
	binarySet := make(map[string]bool)
	for _, line := range strings.Split(numstat, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) >= 3 && parts[0] == "-" && parts[1] == "-" {
			binarySet[parts[2]] = true
		}
	}

	for i := range files {
		if binarySet[files[i].Path] {
			files[i].IsBinary = true
		}
	}
}

func splitOnNUL(data []byte) []string {
	var result []string
	start := 0
	for i, b := range data {
		if b == 0 {
			if i > start {
				result = append(result, string(data[start:i]))
			}
			start = i + 1
		}
	}
	if start < len(data) {
		result = append(result, string(data[start:]))
	}
	return result
}

// MarkUpdatedFiles flags files that changed since last review.
func (s *Service) MarkUpdatedFiles(files []git.FileEntry, session *state.ReviewSession) {
	repoRoot := s.repoSnapshot().Root
	if session == nil {
		return
	}
	for i, f := range files {
		key := f.FileKey
		fs, ok := session.Files[key]
		if !ok {
			fs, ok = session.Files[f.Path]
		}
		if ok {
			files[i].LastReviewedSha = fs.LastReviewedSha
			currentHash := GetFileBlobHashAt(repoRoot, f.Path, "working-tree")
			if currentHash != "" && fs.LastReviewedBlobHash != "" && currentHash != fs.LastReviewedBlobHash {
				files[i].IsUpdated = true
			}
		}
	}
}

// ProcessReviewSubmission handles the business logic of a review submission.
// Uses LoadAndModify for atomic persistence.
func (s *Service) ProcessReviewSubmission(payload state.ReviewPayload) (*state.ReviewSession, error) {
	return s.ProcessReviewSubmissionContext(context.Background(), payload)
}

func (s *Service) ProcessReviewSubmissionContext(ctx context.Context, payload state.ReviewPayload) (*state.ReviewSession, error) {
	s.submitMu.Lock()
	defer s.submitMu.Unlock()

	for filePath := range payload.ReviewedFiles {
		if !validRepoPath(filePath) {
			return nil, fmt.Errorf("process review: invalid file path %q", filePath)
		}
	}
	for _, comment := range payload.Comments {
		if !validRepoPath(comment.FilePath) {
			return nil, fmt.Errorf("process review: invalid comment file path %q", comment.FilePath)
		}
	}
	var result *state.ReviewSession
	repoInfo := s.repoSnapshot()
	repoRoot := repoInfo.Root

	err := s.Store.LoadAndModify(func(session *state.ReviewSession) error {
		head, err := git.RunContext(ctx, repoRoot, "rev-parse", "HEAD")
		if err != nil {
			return fmt.Errorf("resolve HEAD: %w", err)
		}

		if session.Iteration < 1 {
			session.Iteration = 1
		} else {
			session.Iteration++
		}
		session.Verdict = payload.Verdict
		session.Summary = payload.Summary
		session.SubmissionID = payload.SubmissionID
		session.SubmissionDigest = payload.SubmissionDigest
		session.ContextKey = payload.ContextKey
		session.SnapshotID = payload.SnapshotID
		session.Draft = nil
		session.Timestamp = time.Now().UnixMilli()
		session.HeadCommitSha = head

		treeHash, err := git.RunContext(ctx, repoRoot, "rev-parse", "HEAD^{tree}")
		if err != nil {
			return fmt.Errorf("resolve HEAD tree: %w", err)
		}
		session.TreeHash = treeHash

		branch, err := git.RunContext(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return fmt.Errorf("resolve branch: %w", err)
		}
		session.Branch = branch
		session.BaseRef = s.GetBaseBranch()
		session.WorkspaceRoot = repoRoot
		if session.Repos == nil {
			session.Repos = make(map[string]state.RepoState)
		}
		session.Repos[git.ReviewContextKey(repoInfo)] = state.RepoState{Branch: branch, HeadSHA: head, BaseRef: session.BaseRef}

		s.updateFileStatesAtContext(ctx, session, payload.Comments, head, repoRoot)
		s.updateReviewedFilesAtContext(ctx, session, payload.ReviewedFiles, payload.CheckpointB, repoRoot)

		s.reconcileCommentsAtContext(ctx, session, payload.Comments, payload.DeletedCommentIds, head, repoRoot)

		if !payload.DisableAutoResolve {
			s.autoResolveCommentsAtContext(ctx, session, repoRoot, head)
		}

		result = session
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("process review: %w", err)
	}
	if err := s.Store.ClearDraft(); err != nil {
		return nil, fmt.Errorf("clear finalized draft: %w", err)
	}

	return result, nil
}

// ReconcileComments applies a complete client comment snapshot atomically.
// Existing IDs are updated, missing IDs explicitly listed by the client are
// removed, and comments without IDs are assigned server IDs.
func (s *Service) ReconcileComments(session *state.ReviewSession, comments []state.LineComment, deletedIDs []string, head string) {
	s.reconcileCommentsAt(session, comments, deletedIDs, head, s.repoSnapshot().Root)
}

func (s *Service) reconcileCommentsAt(session *state.ReviewSession, comments []state.LineComment, deletedIDs []string, head, repoRoot string) {
	s.reconcileCommentsAtContext(context.Background(), session, comments, deletedIDs, head, repoRoot)
}

func (s *Service) reconcileCommentsAtContext(ctx context.Context, session *state.ReviewSession, comments []state.LineComment, deletedIDs []string, head, repoRoot string) {
	deleted := make(map[string]struct{}, len(deletedIDs))
	for _, id := range deletedIDs {
		if id != "" {
			deleted[id] = struct{}{}
		}
	}

	filtered := make([]state.LineComment, 0, len(session.Comments)+len(comments))
	for _, existing := range session.Comments {
		if _, ok := deleted[existing.ID]; !ok {
			filtered = append(filtered, existing)
		}
	}
	session.Comments = filtered
	active := make([]state.LineComment, 0, len(comments))
	for _, comment := range comments {
		if _, ok := deleted[comment.ID]; !ok {
			active = append(active, comment)
		}
	}
	s.appendNewCommentsAtContext(ctx, session, active, head, repoRoot)
}

// UpdateFileStates marks files as reviewed based on comments.
// Uses the comment's checkpoint SHA if available, otherwise falls back to head.
func (s *Service) UpdateFileStates(session *state.ReviewSession, comments []state.LineComment, head string) {
	s.updateFileStatesAt(session, comments, head, s.repoSnapshot().Root)
}

func (s *Service) updateFileStatesAt(session *state.ReviewSession, comments []state.LineComment, head, repoRoot string) {
	s.updateFileStatesAtContext(context.Background(), session, comments, head, repoRoot)
}

func (s *Service) updateFileStatesAtContext(ctx context.Context, session *state.ReviewSession, comments []state.LineComment, head, repoRoot string) {
	for _, c := range comments {
		sha := head
		if c.CheckpointSHA != "" {
			sha = c.CheckpointSHA
		}
		hash := GetFileBlobHashAtContext(ctx, repoRoot, c.FilePath, sha)
		key := c.FileKey
		if key == "" {
			key = c.FilePath
		}
		session.Files[key] = state.FileReviewState{
			LastReviewedSha:       sha,
			LastReviewedBlobHash:  hash,
			LastReviewedTimestamp: time.Now().UnixMilli(),
			Status:                "reviewed",
		}
	}
}

func (s *Service) updateReviewedFilesAt(session *state.ReviewSession, reviewed map[string]state.FileReviewState, endRef, repoRoot string) {
	s.updateReviewedFilesAtContext(context.Background(), session, reviewed, endRef, repoRoot)
}

func (s *Service) updateReviewedFilesAtContext(ctx context.Context, session *state.ReviewSession, reviewed map[string]state.FileReviewState, endRef, repoRoot string) {
	for fileKey, fileState := range reviewed {
		filePath := fileKey
		if contextKey := git.ReviewContextKey(s.repoSnapshot()); strings.HasPrefix(fileKey, contextKey+":") {
			filePath = strings.TrimPrefix(fileKey, contextKey+":")
		}
		if !validRepoPath(filePath) {
			continue
		}
		ref := fileState.LastReviewedSha
		if ref == "" {
			ref = endRef
		}
		if ref == "" {
			ref = "HEAD"
		}
		fileState.LastReviewedSha = ref
		fileState.LastReviewedBlobHash = GetFileBlobHashAtContext(ctx, repoRoot, filePath, ref)
		session.Files[fileKey] = fileState
	}
}

// AutoResolveComments resolves comments where the commented line's region has changed.
// It diffs the file between the comment's checkpoint and HEAD, then checks if the
// comment's line falls within a modified hunk.
func (s *Service) AutoResolveComments(session *state.ReviewSession) {
	repoRoot := s.repoSnapshot().Root
	head, err := git.Run(repoRoot, "rev-parse", "HEAD")
	if err != nil {
		return
	}
	s.autoResolveCommentsAt(session, repoRoot, head)
}

func (s *Service) autoResolveCommentsAt(session *state.ReviewSession, repoRoot, head string) {
	s.autoResolveCommentsAtContext(context.Background(), session, repoRoot, head)
}

func (s *Service) autoResolveCommentsAtContext(ctx context.Context, session *state.ReviewSession, repoRoot, head string) {

	for i, c := range session.Comments {
		if c.Resolved {
			continue
		}
		if c.CheckpointSHA == "" || c.CheckpointSHA == head {
			continue
		}
		if c.Anchor != nil && c.Anchor.SurroundingHash != "" {
			anchorRef := head
			if c.CheckpointSHA == "working-tree" || c.CheckpointSHA == "working" {
				anchorRef = "working-tree"
			}
			lines, err := fileLinesAtContext(ctx, repoRoot, c.FilePath, anchorRef)
			if err != nil {
				continue
			}
			matches := matchingLineNumbers(lines, c.CodeSnippet)
			if c.LineNumber > 0 && c.LineNumber <= len(lines) && lineHash(lines[c.LineNumber-1]) == c.Anchor.SurroundingHash {
				continue
			}
			if len(matches) == 1 {
				session.Comments[i].LineNumber = matches[0]
				session.Comments[i].Anchor.LineNumber = matches[0]
				session.Comments[i].Anchor.Reassociation = "relocated"
				continue
			}
			if len(matches) > 1 || c.LineNumber <= 0 || c.LineNumber > len(lines) {
				session.Comments[i].Anchor.Reassociation = "ambiguous"
				if c.LineNumber > len(lines) {
					session.Comments[i].Anchor.Reassociation = "stale"
				}
				continue
			}

			session.Comments[i].Resolved = true
			session.Comments[i].ResolvedBy = "auto"
			continue
		}

		if c.Anchor == nil {
			session.Comments[i].Anchor = &state.CommentAnchor{Version: 1, SnapshotID: c.CheckpointSHA, FileKey: c.FileKey, Side: c.LineType, LineNumber: c.LineNumber, BlobHash: c.CommentedBlobHash, Reassociation: "stale"}
			continue
		}
		if c.CheckpointSHA == "working-tree" || c.CheckpointSHA == "working" {
			if c.CommentedBlobHash == "" {
				continue
			}
			currentHash := GetWorkingTreeBlobHashContext(ctx, repoRoot, c.FilePath)
			if currentHash != "" && currentHash != c.CommentedBlobHash {
				session.Comments[i].Resolved = true
				session.Comments[i].ResolvedBy = "auto"
			}
			continue
		}

		fd, err := git.GetDiffWithContextContext(ctx, repoRoot, c.CheckpointSHA, head, c.FilePath, "0")
		if err != nil || fd == nil || len(fd.Hunks) == 0 {
			continue
		}

		if s.lineInModifiedRegion(fd, c.LineNumber, c.LineType) {
			session.Comments[i].Resolved = true
			session.Comments[i].ResolvedBy = "auto"
		}
	}
}

func lineHash(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func fileLinesAtContext(ctx context.Context, repoRoot, filePath, ref string) ([]string, error) {
	var data []byte
	var err error
	if ref == "working-tree" || ref == "working" {
		data, err = os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(filePath)))
	} else {
		var out string
		out, err = git.RunContext(ctx, repoRoot, "show", ref+":"+filePath)
		data = []byte(out)
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"), nil
}
func matchingLineNumbers(lines []string, snippet string) []int {
	var found []int
	for i, line := range lines {
		if line == snippet {
			found = append(found, i+1)
		}
	}
	return found
}

func (s *Service) lineInModifiedRegion(fd *git.FileDiff, lineNum int, lineType string) bool {
	for _, hunk := range fd.Hunks {
		var start, end int
		if lineType == "old" {
			start = hunk.OldStart
			end = hunk.OldStart + hunk.OldCount
		} else {
			start = hunk.NewStart
			end = hunk.NewStart + hunk.NewCount
		}

		if lineNum >= start && lineNum <= end {

			for _, line := range hunk.Lines {
				if line.Type == git.DiffLineAdded || line.Type == git.DiffLineRemoved {
					return true
				}
			}
		}
	}
	return false
}

// AppendNewComments adds new comments to the session and updates existing ones.
// Comments with an existing ID are updated in place; comments without an ID are new.
// Preserves the checkpoint SHA from the payload if set, otherwise uses head.
func (s *Service) AppendNewComments(session *state.ReviewSession, comments []state.LineComment, head string) {
	s.appendNewCommentsAt(session, comments, head, s.repoSnapshot().Root)
}

func (s *Service) appendNewCommentsAt(session *state.ReviewSession, comments []state.LineComment, head, repoRoot string) {
	s.appendNewCommentsAtContext(context.Background(), session, comments, head, repoRoot)
}

func (s *Service) appendNewCommentsAtContext(ctx context.Context, session *state.ReviewSession, comments []state.LineComment, head, repoRoot string) {

	existingIndex := make(map[string]int)
	for i, c := range session.Comments {
		if c.ID != "" {
			existingIndex[c.ID] = i
		}
	}

	for _, c := range comments {

		if c.CheckpointSHA == "" {
			c.CheckpointSHA = head
		}
		c.SessionID = session.ID
		if c.Repo == "" {
			c.Repo = repoRoot
		}
		if c.FileKey == "" {
			c.FileKey = git.ScopedFileKey(c.Repo, c.FilePath)
		}

		if c.ID != "" {

			if idx, ok := existingIndex[c.ID]; ok {
				session.Comments[idx] = c
			} else {

				session.Comments = append(session.Comments, c)
			}
		} else {

			c.ID = GenerateCommentID()
			session.Comments = append(session.Comments, c)
		}

		var hash string
		if c.CheckpointSHA == "working-tree" || c.CheckpointSHA == "working" {
			hash = GetWorkingTreeBlobHashContext(ctx, repoRoot, c.FilePath)
		} else {
			hash = GetFileBlobHashAtContext(ctx, repoRoot, c.FilePath, c.CheckpointSHA)
		}
		c.CommentedBlobHash = hash
		if c.Anchor == nil {
			anchorText := c.CodeSnippet
			if anchorText == "" {
				if lines, err := fileLinesAtContext(ctx, repoRoot, c.FilePath, c.CheckpointSHA); err == nil && c.LineNumber > 0 && c.LineNumber <= len(lines) {
					anchorText = lines[c.LineNumber-1]
				}
			}
			c.Anchor = &state.CommentAnchor{Version: 1, SnapshotID: c.CheckpointSHA, FileKey: c.FileKey, Side: c.LineType, LineNumber: c.LineNumber, SurroundingHash: lineHash(anchorText), BlobHash: hash, Reassociation: "exact"}
		}

		if c.ID != "" {
			for i := range session.Comments {
				if session.Comments[i].ID == c.ID {
					session.Comments[i].CommentedBlobHash = hash
					session.Comments[i].Anchor = c.Anchor
					break
				}
			}
		}
		fileKey := c.FileKey
		if fileKey == "" {
			fileKey = c.FilePath
		}
		session.Files[fileKey] = state.FileReviewState{
			LastReviewedSha:       c.CheckpointSHA,
			LastReviewedBlobHash:  hash,
			LastReviewedTimestamp: time.Now().UnixMilli(),
			Status:                "has_comments",
		}
	}
}

// ParseFileStatus converts a git status letter to FileStatus.
func ParseFileStatus(s string) git.FileStatus {
	switch s {
	case "A":
		return git.FileAdded
	case "D":
		return git.FileDeleted
	case "R":
		return git.FileRenamed
	default:
		return git.FileModified
	}
}

// GetFileBlobHash returns the blob hash for a file at HEAD.
func GetFileBlobHash(repoRoot, filePath string) string {
	return GetFileBlobHashAt(repoRoot, filePath, "HEAD")
}

// GetFileBlobHashAt returns the content hash for a file at a commit or the
// current working tree.
func GetFileBlobHashAt(repoRoot, filePath, ref string) string {
	return GetFileBlobHashAtContext(context.Background(), repoRoot, filePath, ref)
}

func GetFileBlobHashAtContext(ctx context.Context, repoRoot, filePath, ref string) string {
	if !validRepoPath(filePath) {
		return ""
	}
	if ref == "" || ref == "working-tree" || ref == "working" {
		return GetWorkingTreeBlobHashContext(ctx, repoRoot, filePath)
	}
	hash, err := git.RunContext(ctx, repoRoot, "ls-tree", ref, "--", filePath)
	if err != nil || hash == "" {
		return ""
	}
	parts := strings.Fields(hash)
	if len(parts) >= 3 {
		return parts[2]
	}
	return ""
}

// GetWorkingTreeBlobHash returns the blob hash for a file in the working tree.
// This uses `git hash-object` to compute the hash of the current file content.
func GetWorkingTreeBlobHash(repoRoot, filePath string) string {
	return GetWorkingTreeBlobHashContext(context.Background(), repoRoot, filePath)
}

func GetWorkingTreeBlobHashContext(ctx context.Context, repoRoot, filePath string) string {
	if !validRepoPath(filePath) {
		return ""
	}
	hash, err := git.RunContext(ctx, repoRoot, "hash-object", "--", filePath)
	if err != nil || hash == "" {
		return ""
	}
	return hash
}

func validRepoPath(filePath string) bool {
	if filePath == "" || strings.HasPrefix(filePath, "/") || strings.ContainsRune(filePath, '\x00') {
		return false
	}
	clean := path.Clean(filePath)
	return clean == filePath && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

// GetCommentFileHash returns the blob hash for a file at a specific commit.
func GetCommentFileHash(repoRoot, filePath, sha string) string {
	if !validRepoPath(filePath) {
		return ""
	}
	hash, err := git.Run(repoRoot, "ls-tree", sha, "--", filePath)
	if err != nil || hash == "" {
		return ""
	}
	parts := strings.Fields(hash)
	if len(parts) >= 3 {
		return parts[2]
	}
	return ""
}

// GenerateCommentID creates a collision-resistant comment ID using crypto/rand.
func GenerateCommentID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return fmt.Sprintf("cmt-%s", hex.EncodeToString(b))
}
