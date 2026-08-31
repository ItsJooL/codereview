package state

// ReviewVerdict represents the outcome of a review.
type ReviewVerdict string

const (
	VerdictApproved    ReviewVerdict = "APPROVED"
	VerdictNeedsChange ReviewVerdict = "NEEDS_CHANGES"
	VerdictComments    ReviewVerdict = "COMMENTS_ONLY"
	VerdictCancelled   ReviewVerdict = "CANCELLED"
)

// LineComment represents a comment on a specific line.
type LineComment struct {
	ID                string         `json:"id"`
	FileKey           string         `json:"fileKey"`
	FilePath          string         `json:"filePath"`
	Repo              string         `json:"repo,omitempty"`
	LineNumber        int            `json:"lineNumber"`
	LineType          string         `json:"lineType"`
	Content           string         `json:"content"`
	CodeSnippet       string         `json:"codeSnippet"`
	CheckpointSHA     string         `json:"checkpointSha"`
	Resolved          bool           `json:"resolved"`
	ResolvedBy        string         `json:"resolvedBy,omitempty"`
	SessionID         string         `json:"sessionId"`
	CommentedBlobHash string         `json:"commentedBlobHash,omitempty"`
	Anchor            *CommentAnchor `json:"anchor,omitempty"`
}

// CommentAnchor is a durable finding identity. Display line numbers remain on
// LineComment, while reassociation uses this bounded content/context record.
type CommentAnchor struct {
	Version         int    `json:"version"`
	SnapshotID      string `json:"snapshotId"`
	FileKey         string `json:"fileKey"`
	Side            string `json:"side"`
	LineNumber      int    `json:"lineNumber"`
	HunkID          string `json:"hunkId,omitempty"`
	SurroundingHash string `json:"surroundingHash,omitempty"`
	BlobHash        string `json:"blobHash,omitempty"`
	MarkdownBlockID string `json:"markdownBlockId,omitempty"`
	Reassociation   string `json:"reassociation,omitempty"`
}

// FileReviewState tracks review progress for a single file.
type FileReviewState struct {
	LastReviewedSha       string `json:"lastReviewedSha"`
	LastReviewedBlobHash  string `json:"lastReviewedBlobHash"`
	LastReviewedTimestamp int64  `json:"lastReviewedTimestamp"`
	Status                string `json:"status"`
}

// ReviewSession is the full session data model.
type ReviewSession struct {
	SchemaVersion    int                        `json:"schemaVersion"`
	ReviewRunID      string                     `json:"reviewRunId"`
	ID               string                     `json:"id"`
	Timestamp        int64                      `json:"timestamp"`
	Iteration        int                        `json:"iteration"`
	Branch           string                     `json:"branch"`
	BaseRef          string                     `json:"baseRef"`
	ContextKey       string                     `json:"contextKey,omitempty"`
	SnapshotID       string                     `json:"snapshotId,omitempty"`
	HeadCommitSha    string                     `json:"headCommitSha"`
	TreeHash         string                     `json:"treeHash"`
	WorkspaceRoot    string                     `json:"workspaceRoot,omitempty"`
	Repos            map[string]RepoState       `json:"repos,omitempty"`
	Verdict          ReviewVerdict              `json:"verdict,omitempty"`
	Summary          string                     `json:"summary,omitempty"`
	SubmissionID     string                     `json:"submissionId,omitempty"`
	SubmissionDigest string                     `json:"submissionDigest,omitempty"`
	Files            map[string]FileReviewState `json:"files"`
	Comments         []LineComment              `json:"comments"`
	Draft            *ReviewDraft               `json:"draft,omitempty"`
}

// ReviewDraft contains recoverable in-progress review state. It is separate
// from the last finalized verdict so closing the browser does not lose work.
type ReviewDraft struct {
	ContextKey         string                     `json:"contextKey,omitempty"`
	SnapshotID         string                     `json:"snapshotId,omitempty"`
	Revision           int64                      `json:"revision,omitempty"`
	Verdict            ReviewVerdict              `json:"verdict,omitempty"`
	Summary            string                     `json:"summary,omitempty"`
	CheckpointA        string                     `json:"checkpointA,omitempty"`
	CheckpointB        string                     `json:"checkpointB,omitempty"`
	Reviewed           map[string]FileReviewState `json:"reviewed,omitempty"`
	Comments           []LineComment              `json:"comments,omitempty"`
	DisableAutoResolve bool                       `json:"disableAutoResolve,omitempty"`
}

// RepoState holds per-repo info in multi-repo sessions.
type RepoState struct {
	Branch  string `json:"branch"`
	HeadSHA string `json:"headSha"`
	BaseRef string `json:"baseRef,omitempty"`
}

// WorkspaceState holds the state of a multi-repo workspace.
type WorkspaceState struct {
	Root         string            `json:"root"`
	Repositories []RepositoryState `json:"repositories"`
	ActiveRepo   string            `json:"activeRepo"`
}

// RepositoryState holds the state of a single repository in a workspace.
type RepositoryState struct {
	Key     string `json:"key"`
	Root    string `json:"root"`
	Branch  string `json:"branch"`
	HeadSHA string `json:"headSha"`
	BaseRef string `json:"baseRef,omitempty"`
	IsBare  bool   `json:"isBare,omitempty"`
}

// ReviewPayload is what the frontend submits.
type ReviewPayload struct {
	SubmissionID       string                     `json:"submissionId,omitempty"`
	SubmissionDigest   string                     `json:"submissionDigest,omitempty"`
	ContextKey         string                     `json:"contextKey"`
	SnapshotID         string                     `json:"snapshotId"`
	Verdict            ReviewVerdict              `json:"verdict"`
	Summary            string                     `json:"summary"`
	Comments           []LineComment              `json:"comments"`
	ReviewedFiles      map[string]FileReviewState `json:"reviewedFiles,omitempty"`
	CheckpointA        string                     `json:"checkpointA,omitempty"`
	CheckpointB        string                     `json:"checkpointB,omitempty"`
	HeadCommitSha      string                     `json:"headCommitSha,omitempty"`
	TreeHash           string                     `json:"treeHash,omitempty"`
	DeletedCommentIds  []string                   `json:"deletedCommentIds,omitempty"`
	DisableAutoResolve bool                       `json:"disableAutoResolve,omitempty"`
}

// CodeReviewResult is what the MCP tool returns.
type CodeReviewResult struct {
	SchemaVersion      int            `json:"schemaVersion"`
	ReviewRunID        string         `json:"reviewRunId"`
	WorkspaceRoot      string         `json:"workspaceRoot,omitempty"`
	ContextKey         string         `json:"contextKey"`
	BaseRef            string         `json:"baseRef"`
	HeadRef            string         `json:"headRef,omitempty"`
	ComparisonMode     string         `json:"comparisonMode,omitempty"`
	IncludeWorkingTree bool           `json:"includeWorkingTree"`
	PointA             string         `json:"pointA"`
	PointB             string         `json:"pointB"`
	SnapshotDigest     string         `json:"snapshotDigest"`
	Verdict            ReviewVerdict  `json:"verdict"`
	Status             string         `json:"status"`
	CancellationReason string         `json:"cancellationReason,omitempty"`
	Summary            string         `json:"summary"`
	AgentMessage       string         `json:"agentMessage,omitempty"`
	Repo               string         `json:"repo,omitempty"`
	Iteration          int            `json:"iteration"`
	FilesReviewed      int            `json:"filesReviewed"`
	Coverage           ReviewCoverage `json:"coverage"`
	Findings           []Finding      `json:"findings"`
	Markdown           string         `json:"markdown"`
	RequestedPathspecs []string       `json:"requestedPathspecs,omitempty"`
	ContextType        string         `json:"contextType,omitempty"`
}

// ReviewCoverage records explicit review actions. Opening a file is not
// coverage; only entries in ReviewedFileKeys are counted.
type ReviewCoverage struct {
	ReviewedFileKeys []string `json:"reviewedFileKeys"`
	ReviewedFiles    int      `json:"reviewedFiles"`
}

// Finding represents a single review finding.
type Finding struct {
	FilePath    string `json:"filePath"`
	Repo        string `json:"repo,omitempty"`
	LineNumber  int    `json:"lineNumber"`
	LineType    string `json:"lineType"`
	Comment     string `json:"comment"`
	CodeSnippet string `json:"codeSnippet"`
}
