package git

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxSnapshotSubmoduleDepth = 8

// ComparisonSnapshot identifies exactly the Git state from which a review
// range was derived. It is a detection token: mutable working-tree requests
// must fail stale rather than being mixed into an older review generation.
type ComparisonSnapshot struct {
	Version            int    `json:"version"`
	ID                 string `json:"id"`
	ContextKey         string `json:"contextKey"`
	BaseRef            string `json:"baseRef"`
	BaseSHA            string `json:"baseSha"`
	HeadSHA            string `json:"headSha"`
	IndexTree          string `json:"indexTree"`
	WorkingState       string `json:"workingState"`
	HeadRef            string `json:"headRef,omitempty"`
	ComparisonMode     string `json:"comparisonMode,omitempty"`
	IncludeWorkingTree bool   `json:"includeWorkingTree"`
}

// SnapshotOptions defines the immutable comparison inputs for a review.
type SnapshotOptions struct {
	BaseRef            string
	HeadRef            string
	ComparisonMode     string
	IncludeWorkingTree bool
}

// CaptureReviewSnapshot captures the inexpensive generation identity used by
// the browser for a review session. It deliberately records refs, index state,
// Git's normal status output, and the changed-path manifest, but does not hash
// every working-tree file or recursively inspect child repositories. The
// result is a session marker: ordinary reads use it without probing the
// filesystem again, and the user explicitly starts a new generation with
// Refresh.
func CaptureReviewSnapshot(ctx context.Context, dir, baseRef string) (ComparisonSnapshot, error) {
	return CaptureReviewSnapshotWithOptions(ctx, dir, SnapshotOptions{
		BaseRef:            baseRef,
		HeadRef:            "HEAD",
		ComparisonMode:     "working_tree",
		IncludeWorkingTree: true,
	})
}

// CaptureReviewSnapshotWithOptions captures a frozen comparison generation
// using explicit base/head semantics. It keeps the legacy helper above
// working-tree based for existing HTTP and CLI callers.
func CaptureReviewSnapshotWithOptions(ctx context.Context, dir string, options SnapshotOptions) (ComparisonSnapshot, error) {
	if options.BaseRef == "" {
		options.BaseRef = "HEAD~1"
	}
	if options.HeadRef == "" {
		options.HeadRef = "HEAD"
	}
	if options.ComparisonMode == "" {
		if options.IncludeWorkingTree {
			options.ComparisonMode = "working_tree"
		} else {
			options.ComparisonMode = "base_to_head"
		}
	}
	contextKey := RepositoryKey(dir)
	base, err := RunContext(ctx, dir, "rev-parse", options.BaseRef)
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve base: %w", err)
	}
	if options.ComparisonMode == "merge_base" {
		base, err = RunContext(ctx, dir, "merge-base", options.BaseRef, options.HeadRef)
		if err != nil {
			return ComparisonSnapshot{}, fmt.Errorf("resolve merge base: %w", err)
		}
	}
	head, err := RunContext(ctx, dir, "rev-parse", options.HeadRef)
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	index, err := resolveIndexIdentity(ctx, dir)
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve index tree: %w", err)
	}
	var status []byte
	var statusTruncated bool
	if options.IncludeWorkingTree {
		status, statusTruncated, err = RunBytesContextPartial(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
		if err != nil {
			return ComparisonSnapshot{}, fmt.Errorf("resolve working state: %w", err)
		}
	}
	diffArgs := []string{"diff", "--name-status", "-z", "--no-renames", base}
	if !options.IncludeWorkingTree {
		diffArgs = append(diffArgs, head)
	}
	diffArgs = append(diffArgs, "--")
	changed, changedTruncated, err := RunBytesContextPartial(ctx, dir, diffArgs...)
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve changed paths: %w", err)
	}
	var workingInput bytes.Buffer
	workingInput.WriteString("status\x00")
	workingInput.Write(status)
	workingInput.WriteString("\x00changed\x00")
	workingInput.Write(changed)
	if statusTruncated {
		workingInput.WriteString("\x00status-truncated")
	}
	if changedTruncated {
		workingInput.WriteString("\x00changed-truncated")
	}
	working := fmt.Sprintf("%x", sha256.Sum256(workingInput.Bytes()))
	seed := fmt.Sprintf("v3\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%t", contextKey, options.BaseRef, options.HeadRef, base, head, index, working, options.ComparisonMode, options.IncludeWorkingTree)
	return ComparisonSnapshot{
		Version:            3,
		ID:                 fmt.Sprintf("%x", sha256.Sum256([]byte(seed))),
		ContextKey:         contextKey,
		BaseRef:            options.BaseRef,
		BaseSHA:            base,
		HeadSHA:            head,
		IndexTree:          index,
		WorkingState:       working,
		HeadRef:            options.HeadRef,
		ComparisonMode:     options.ComparisonMode,
		IncludeWorkingTree: options.IncludeWorkingTree,
	}, nil
}

// SnapshotProbe reuses exact path identities between validations of one
// repository/base pair. Git status, the changed-path list, and filesystem
// metadata are still collected on every probe; a content hash is reused only
// when the path's status and metadata are unchanged. Gitlinks are always
// re-evaluated because changes inside a child repository are not represented
// by the parent directory's metadata.
//
// A probe is intentionally not safe for concurrent use. The server owns one
// probe per active context and serializes access through its in-flight probe.
type SnapshotProbe struct {
	entries map[string]snapshotPathState
}

type snapshotPathState struct {
	status  string
	size    int64
	modTime int64
	mode    uint32
	hash    string
}

// NewSnapshotProbe creates an empty incremental snapshot probe.
func NewSnapshotProbe() *SnapshotProbe {
	return &SnapshotProbe{entries: make(map[string]snapshotPathState)}
}

// CaptureComparisonSnapshot resolves all mutable range inputs at one point.
func CaptureComparisonSnapshot(ctx context.Context, dir, baseRef string) (ComparisonSnapshot, error) {
	return captureComparisonSnapshot(ctx, dir, baseRef, 0)
}

// CaptureComparisonSnapshot incrementally probes the same repository/base
// context. It retains the exact snapshot algorithm used by
// CaptureComparisonSnapshot while avoiding repeated content hashing for paths
// whose status and filesystem identity have not changed.
func (p *SnapshotProbe) CaptureComparisonSnapshot(ctx context.Context, dir, baseRef string) (ComparisonSnapshot, error) {
	if p == nil {
		return CaptureComparisonSnapshot(ctx, dir, baseRef)
	}
	return captureComparisonSnapshotWithProbe(ctx, dir, baseRef, 0, p)
}

func captureComparisonSnapshot(ctx context.Context, dir, baseRef string, submoduleDepth int) (ComparisonSnapshot, error) {
	return captureComparisonSnapshotWithProbe(ctx, dir, baseRef, submoduleDepth, nil)
}

func captureComparisonSnapshotWithProbe(ctx context.Context, dir, baseRef string, submoduleDepth int, probe *SnapshotProbe) (ComparisonSnapshot, error) {
	contextKey := RepositoryKey(dir)
	base, err := RunContext(ctx, dir, "rev-parse", baseRef)
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve base: %w", err)
	}
	head, err := RunContext(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve HEAD: %w", err)
	}
	index, err := resolveIndexIdentity(ctx, dir)
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve index tree: %w", err)
	}

	status, err := RunBytesContext(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("resolve working state: %w", err)
	}
	workingInput := bytes.NewBuffer(status)
	trackedChanges, err := RunBytesContext(ctx, dir, "diff", "--name-status", "-z", "--no-renames", base, "--")
	if err != nil {
		return ComparisonSnapshot{}, fmt.Errorf("hash tracked working state: %w", err)
	}
	trackedParts := splitNUL(trackedChanges)
	nextEntries := make(map[string]snapshotPathState, len(trackedParts)/2+8)
	for i := 0; i+1 < len(trackedParts); i += 2 {
		statusCode, filePath := trackedParts[i], trackedParts[i+1]
		workingInput.WriteString(statusCode)
		workingInput.WriteString("\x00")
		workingInput.WriteString(filePath)
		workingInput.WriteString("\x00")
		fileHash := "deleted"
		if statusCode == "" || statusCode[0] != 'D' {
			fileHash, err = probePathIdentity(ctx, dir, filePath, statusCode, submoduleDepth, probe)
			if err != nil {
				return ComparisonSnapshot{}, fmt.Errorf("hash tracked file %q: %w", filePath, err)
			}
		}
		if probe != nil {
			if metadata, ok := snapshotPathMetadata(dir, filePath); ok {
				nextEntries[filePath] = snapshotPathState{status: statusCode, size: metadata.size, modTime: metadata.modTime, mode: metadata.mode, hash: fileHash}
			}
		}
		workingInput.WriteString(strings.TrimSpace(fileHash))
		workingInput.WriteString("\x00")
	}
	for _, entry := range UntrackedStatusEntries(status) {
		filePath := entry.Path
		statusKey := "untracked"
		if entry.Directory {
			statusKey = "untracked-directory"
		}
		identity, reused := probeCachedPath(dir, filePath, statusKey, probe)
		if !reused {

			identity = untrackedPathIdentity(dir, filePath, entry.Directory)
		}
		if probe != nil {
			if metadata, ok := snapshotPathMetadata(dir, filePath); ok {
				nextEntries[filePath] = snapshotPathState{status: statusKey, size: metadata.size, modTime: metadata.modTime, mode: metadata.mode, hash: identity}
			}
		}
		workingInput.WriteString(filePath)
		workingInput.WriteString("\x00")
		workingInput.WriteString(identity)
		workingInput.WriteString("\x00")
	}
	working := fmt.Sprintf("%x", sha256.Sum256(workingInput.Bytes()))
	seed := fmt.Sprintf("v2\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s", contextKey, baseRef, base, head, index, working)
	if probe != nil {
		probe.entries = nextEntries
	}
	return ComparisonSnapshot{Version: 2, ID: fmt.Sprintf("%x", sha256.Sum256([]byte(seed))), ContextKey: contextKey, BaseRef: baseRef, BaseSHA: base, HeadSHA: head, IndexTree: index, WorkingState: working}, nil
}

func resolveIndexIdentity(ctx context.Context, dir string) (string, error) {
	staged, err := RunBytesContext(ctx, dir, "ls-files", "--stage", "--full-name", "-z")
	if err != nil {
		return "", fmt.Errorf("read staged index: %w", err)
	}
	prefix := "index:"
	for _, entry := range bytes.Split(staged, []byte{0}) {
		separator := bytes.IndexByte(entry, '\t')
		if separator < 0 {
			continue
		}
		fields := bytes.Fields(entry[:separator])
		if len(fields) >= 3 && !bytes.Equal(fields[2], []byte("0")) {
			prefix = "unmerged:"
			break
		}
	}
	return fmt.Sprintf("%s%x", prefix, sha256.Sum256(staged)), nil
}

type snapshotPathStat struct {
	size    int64
	modTime int64
	mode    uint32
}

func snapshotPathMetadata(dir, filePath string) (snapshotPathStat, bool) {
	info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(filePath)))
	if err != nil {
		return snapshotPathStat{}, false
	}
	return snapshotPathStat{size: info.Size(), modTime: info.ModTime().UnixNano(), mode: uint32(info.Mode())}, true
}

func untrackedPathIdentity(dir, filePath string, directory bool) string {
	metadata, ok := snapshotPathMetadata(dir, filePath)
	if !ok {
		return "missing"
	}
	kind := "file"
	if directory {
		kind = "directory"
	}
	return fmt.Sprintf("%s:%d:%d:%d", kind, metadata.size, metadata.modTime, metadata.mode)
}

func probeCachedPath(dir, filePath, status string, probe *SnapshotProbe) (string, bool) {
	if probe == nil {
		return "", false
	}
	previous, exists := probe.entries[filePath]
	metadata, present := snapshotPathMetadata(dir, filePath)
	if !exists || !present || previous.status != status || previous.size != metadata.size || previous.modTime != metadata.modTime || previous.mode != metadata.mode {
		return "", false
	}
	return previous.hash, true
}

func probePathIdentity(ctx context.Context, dir, filePath, status string, submoduleDepth int, probe *SnapshotProbe) (string, error) {
	indexEntry, indexErr := RunContext(ctx, dir, "ls-files", "-s", "--", filePath)
	if indexErr == nil && strings.HasPrefix(strings.TrimSpace(indexEntry), "160000 ") {

		return trackedPathIdentity(ctx, dir, filePath, submoduleDepth)
	}
	if hash, reused := probeCachedPath(dir, filePath, status, probe); reused {
		return hash, nil
	}
	return RunContext(ctx, dir, "hash-object", "--no-filters", "--", filePath)
}

func trackedPathIdentity(ctx context.Context, dir, filePath string, submoduleDepth int) (string, error) {
	indexEntry, indexErr := RunContext(ctx, dir, "ls-files", "-s", "--", filePath)
	if indexErr == nil && strings.HasPrefix(strings.TrimSpace(indexEntry), "160000 ") {
		childDir := filepath.Join(dir, filepath.FromSlash(filePath))
		childHead, headErr := RunContext(ctx, childDir, "rev-parse", "HEAD")
		if headErr != nil {

			return indexEntry + "\x00uninitialized", nil
		}
		if submoduleDepth >= maxSnapshotSubmoduleDepth {
			status, statusErr := RunBytesContext(ctx, childDir, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
			if statusErr != nil {
				return "", fmt.Errorf("capture depth-limited child state: %w", statusErr)
			}
			statusHash := sha256.Sum256(status)
			return indexEntry + "\x00depth-limit\x00" + childHead + "\x00" + fmt.Sprintf("%x", statusHash), nil
		}
		childSnapshot, snapshotErr := captureComparisonSnapshot(ctx, childDir, childHead, submoduleDepth+1)
		if snapshotErr != nil {
			return "", fmt.Errorf("capture child snapshot: %w", snapshotErr)
		}
		return indexEntry + "\x00" + childSnapshot.ID, nil
	}

	return RunContext(ctx, dir, "hash-object", "--no-filters", "--", filePath)
}
