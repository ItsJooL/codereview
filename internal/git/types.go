package git

import (
	"path/filepath"
	"strings"
	"time"
)

// Commit represents a single git commit.
type Commit struct {
	SHA      string
	ShortSHA string
	Author   string
	Email    string
	Date     time.Time
	Message  string
	Parents  []string
}

// DiffLine represents a single line in a diff.
type DiffLine struct {
	Type    DiffLineType `json:"type"`
	OldNum  *int         `json:"oldNum,omitempty"`
	NewNum  *int         `json:"newNum,omitempty"`
	Content string       `json:"content"`
}

type DiffLineType string

const (
	DiffLineContext DiffLineType = "context"
	DiffLineAdded   DiffLineType = "added"
	DiffLineRemoved DiffLineType = "removed"
)

// Hunk represents a group of related diff lines.
type Hunk struct {
	ID       string     `json:"id"`
	OldStart int        `json:"oldStart"`
	OldCount int        `json:"oldCount"`
	NewStart int        `json:"newStart"`
	NewCount int        `json:"newCount"`
	Lines    []DiffLine `json:"lines"`
	Header   string     `json:"header"`
}

// FileDiff represents the diff for a single file.
type FileDiff struct {
	SnapshotID   string     `json:"snapshotId,omitempty"`
	ContextLines int        `json:"contextLines,omitempty"`
	FullFile     bool       `json:"fullFile,omitempty"`
	Truncated    bool       `json:"truncated,omitempty"`
	Path         string     `json:"path"`
	Repo         string     `json:"repo,omitempty"`
	OldPath      string     `json:"oldPath"`
	Status       FileStatus `json:"status"`
	IsBinary     bool       `json:"isBinary"`
	BinarySize   int64      `json:"binarySize,omitempty"`
	Hunks        []Hunk     `json:"hunks"`
	OldMode      string     `json:"oldMode,omitempty"`
	NewMode      string     `json:"newMode,omitempty"`
}

type FileStatus int

const (
	FileModified FileStatus = iota
	FileAdded
	FileDeleted
	FileRenamed
	FileBinary
)

func (fs FileStatus) String() string {
	switch fs {
	case FileAdded:
		return "A"
	case FileDeleted:
		return "D"
	case FileRenamed:
		return "R"
	case FileBinary:
		return "B"
	default:
		return "M"
	}
}

// Checkpoint represents a point in the commit timeline.
type Checkpoint struct {
	SHA      string    `json:"sha"`
	ShortSHA string    `json:"shortSha"`
	Message  string    `json:"message"`
	Author   string    `json:"author"`
	Date     time.Time `json:"date"`
	IsLatest bool      `json:"isLatest"`
}

// DiffStat represents line change statistics for a file.
type DiffStat struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// FileEntry represents a file in the review list.
type FileEntry struct {
	Path            string     `json:"path"`
	FileKey         string     `json:"fileKey,omitempty"`
	OldPath         string     `json:"oldPath,omitempty"`
	Status          FileStatus `json:"status"`
	DiffStat        DiffStat   `json:"diffStat"`
	IsUpdated       bool       `json:"isUpdated"`
	LastReviewedSha string     `json:"lastReviewedSha,omitempty"`
	IsSubmodule     bool       `json:"isSubmodule,omitempty"`
	Repo            string     `json:"repo,omitempty"`
	IsBinary        bool       `json:"isBinary,omitempty"`
	BinarySize      int64      `json:"binarySize,omitempty"`
	IsDirectory     bool       `json:"isDirectory,omitempty"`
}

// FileIdentity is the canonical, snapshot-bound identity of a reviewable
// path. Key is deliberately checkout-scoped: linked worktrees share Git
// objects but may contain different files and must never collide.
type FileIdentity struct {
	Key        string     `json:"key"`
	Repository string     `json:"repository"`
	Path       string     `json:"path"`
	OldPath    string     `json:"oldPath,omitempty"`
	Status     FileStatus `json:"status"`
	SnapshotID string     `json:"snapshotId,omitempty"`
}

// RepoInfo holds information about a discovered repository.
type RepoInfo struct {
	Root       string
	GitDir     string
	CommonDir  string
	IsWorktree bool
	Branch     string
	HeadSHA    string
}

// RepositoryNode is a repository or submodule in a discovered workspace tree.
// Info is nil for an uninitialized submodule that cannot be inspected locally.
type RepositoryNode struct {
	Key               string           `json:"key"`
	Root              string           `json:"root"`
	Type              string           `json:"type"`
	ParentKey         string           `json:"parentKey,omitempty"`
	RelativePath      string           `json:"relativePath"`
	RepositoryPath    string           `json:"repositoryPath,omitempty"`
	Depth             int              `json:"depth"`
	IsSubmodule       bool             `json:"isSubmodule"`
	Initialized       bool             `json:"initialized"`
	Branch            string           `json:"branch,omitempty"`
	HeadSHA           string           `json:"headSha,omitempty"`
	Detached          bool             `json:"detached,omitempty"`
	Dirty             bool             `json:"dirty,omitempty"`
	StagedCount       int              `json:"stagedCount,omitempty"`
	UnstagedCount     int              `json:"unstagedCount,omitempty"`
	UntrackedCount    int              `json:"untrackedCount,omitempty"`
	UnavailableReason string           `json:"unavailableReason,omitempty"`
	Info              *RepoInfo        `json:"info,omitempty"`
	Submodule         *SubmoduleInfo   `json:"submodule,omitempty"`
	Children          []RepositoryNode `json:"children,omitempty"`
}

// RepositoryKey returns the stable identity for a repository root.
func RepositoryKey(root string) string {
	cleanRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		cleanRoot = filepath.Clean(root)
	}
	if evalRoot, err := filepath.EvalSymlinks(cleanRoot); err == nil {
		cleanRoot = evalRoot
	}
	return "repo:" + cleanRoot
}

// ReviewContextKey identifies the persistent review context. Linked worktrees
// share Git objects but remain distinct checkouts with independent drafts,
// comments, coverage, and comparison snapshots.
func ReviewContextKey(info RepoInfo) string {
	return RepositoryKey(info.Root)
}

// ScopedFileKey creates a collision-resistant file identity for persisted
// review state. repoKey may be either a canonical key or a repository path.
func ScopedFileKey(repoKey, filePath string) string {
	if !strings.HasPrefix(repoKey, "repo:") && !strings.HasPrefix(repoKey, "submodule:") {
		repoKey = RepositoryKey(repoKey)
	}
	return repoKey + ":" + filepath.ToSlash(filepath.Clean(filePath))
}

func FileKeyForRepo(info RepoInfo, filePath string) string {
	return ScopedFileKey(RepositoryKey(info.Root), filePath)
}
