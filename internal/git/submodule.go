package git

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// DiscoverSubmodulePathsContext returns the paths whose index entries are
// gitlinks (mode 160000). Unlike `git submodule status`, this is a cheap,
// authoritative read of the index and remains usable while .gitmodules has
// unresolved merge conflicts. It is intended for the fast file navigator,
// where we need to distinguish a submodule from an untracked directory
// without inspecting every child repository.
func DiscoverSubmodulePathsContext(ctx context.Context, dir string) (map[string]bool, error) {
	raw, err := RunBytesContext(ctx, dir, "ls-files", "--stage", "--full-name", "-z")
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool)
	for _, entry := range bytes.Split(raw, []byte{0}) {
		separator := bytes.IndexByte(entry, '\t')
		if separator < 0 {
			continue
		}
		metadata := string(entry[:separator])
		fields := strings.Fields(metadata)
		if len(fields) < 3 || fields[0] != "160000" {
			continue
		}
		path := filepath.ToSlash(string(entry[separator+1:]))
		if path != "" {
			paths[path] = true
		}
	}
	return paths, nil
}

// SubmoduleDiff describes the file-level state inside an initialized
// submodule. The recorded SHA is read from the parent gitlink; the child
// working tree is then inspected independently so dirty changes are not lost.
type SubmoduleDiff struct {
	Path                 string               `json:"path"`
	RepoKey              string               `json:"repoKey"`
	BaseRecordedSHA      string               `json:"baseRecordedSha,omitempty"`
	RecordedSHA          string               `json:"recordedSha"`
	HeadSHA              string               `json:"headSha,omitempty"`
	SnapshotID           string               `json:"snapshotId,omitempty"`
	ChildSnapshotID      string               `json:"childSnapshotId,omitempty"`
	Initialized          bool                 `json:"initialized"`
	Dirty                bool                 `json:"dirty"`
	UnavailableReason    string               `json:"unavailableReason,omitempty"`
	Files                []FileEntry          `json:"files,omitempty"`
	Diffs                map[string]*FileDiff `json:"diffs,omitempty"`
	RawDiff              string               `json:"rawDiff,omitempty"`
	UntrackedDirectories []string             `json:"untrackedDirectories,omitempty"`
	ListingTruncated     bool                 `json:"listingTruncated,omitempty"`
	DiffsDeferred        bool                 `json:"diffsDeferred,omitempty"`
}

const maxEagerSubmoduleDiffs = 256

// GetSubmoduleDiff reads a submodule's recorded-to-working-tree state without
// fetching or mutating either repository.
func GetSubmoduleDiff(parent RepoInfo, child RepositoryNode, base string) (*SubmoduleDiff, error) {
	return GetSubmoduleDiffContext(context.Background(), parent, child, base)
}

// GetSubmoduleDiffContext is the cancellation-aware submodule inspection
// operation used by HTTP handlers. The current parent gitlink and the base
// parent's gitlink are kept separately so callers can explain exactly which
// child revision is being reviewed.
func GetSubmoduleDiffContext(ctx context.Context, parent RepoInfo, child RepositoryNode, base string) (*SubmoduleDiff, error) {
	result := &SubmoduleDiff{
		Path:        child.RelativePath,
		RepoKey:     child.Key,
		Initialized: child.Initialized,
		Diffs:       make(map[string]*FileDiff),
	}
	if child.Submodule != nil {
		result.Path = child.Submodule.Path
		result.RecordedSHA = child.Submodule.SHA
	}
	if child.RepositoryPath != "" {
		result.Path = child.RepositoryPath
	}
	if !child.Initialized {
		result.UnavailableReason = "submodule is not initialized"
		return result, nil
	}
	if child.Root == "" || child.Info == nil {
		return nil, fmt.Errorf("submodule %q is initialized but has no local repository", result.Path)
	}
	if result.RecordedSHA == "" {
		return nil, fmt.Errorf("submodule %q has no recorded gitlink SHA", result.Path)
	}

	if parentSHA, parentErr := RunContext(ctx, parent.Root, "rev-parse", "--verify", ":"+filepath.ToSlash(result.Path)); parentErr == nil {
		result.RecordedSHA = parentSHA
	}
	result.BaseRecordedSHA = result.RecordedSHA
	if base != "" && result.Path != "" {
		if baseSHA, err := RunContext(ctx, parent.Root, "rev-parse", "--verify", base+":"+filepath.ToSlash(result.Path)); err == nil {
			result.BaseRecordedSHA = baseSHA
		}
	}
	diffBase := result.BaseRecordedSHA
	childSnapshot, err := CaptureComparisonSnapshot(ctx, child.Root, diffBase)
	if err != nil {
		return nil, fmt.Errorf("capture submodule snapshot: %w", err)
	}
	result.ChildSnapshotID = childSnapshot.ID

	head, err := RunContext(ctx, child.Root, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("resolve submodule HEAD: %w", err)
	}
	result.HeadSHA = head
	status, statusTruncated, err := RunBytesContextPartial(ctx, child.Root, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return nil, fmt.Errorf("inspect submodule worktree: %w", err)
	}
	result.ListingTruncated = statusTruncated
	result.Dirty = len(status) > 0

	nameStatus, nameStatusTruncated, err := RunBytesContextPartial(ctx, child.Root, "diff", "--name-status", "-z", diffBase)
	if err != nil {
		return nil, fmt.Errorf("list submodule changes: %w", err)
	}
	result.ListingTruncated = result.ListingTruncated || nameStatusTruncated
	entries := ParseNameStatusZ(nameStatus, child.Key)
	untracked, untrackedTruncated, err := RunBytesContextPartial(ctx, child.Root, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if err != nil {
		return nil, fmt.Errorf("list submodule untracked files: %w", err)
	}
	result.ListingTruncated = result.ListingTruncated || untrackedTruncated
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		seen[entry.Path] = true
	}
	for _, statusEntry := range UntrackedStatusEntries(untracked) {
		filePath := statusEntry.Path
		if filePath == "" || seen[filePath] {
			continue
		}
		entries = append(entries, FileEntry{Path: filePath, FileKey: ScopedFileKey(child.Key, filePath), Repo: child.Key, Status: FileAdded, IsDirectory: statusEntry.Directory})
		if statusEntry.Directory {
			result.UntrackedDirectories = append(result.UntrackedDirectories, filePath)
		}
		seen[filePath] = true
	}

	for index, entry := range entries {
		if entry.IsDirectory {
			result.Files = append(result.Files, entry)
			continue
		}
		if index < maxEagerSubmoduleDiffs {
			fd, err := GetDiffWithContextContext(ctx, child.Root, diffBase, "", entry.Path, "3")
			if err != nil {
				return nil, fmt.Errorf("get submodule diff for %s: %w", entry.Path, err)
			}
			fd.Repo = child.Key
			result.Diffs[entry.Path] = fd
			entry.IsBinary = fd.IsBinary
			entry.BinarySize = fd.BinarySize
		} else {

			result.DiffsDeferred = true
		}
		result.Files = append(result.Files, entry)
	}
	latestSnapshot, err := CaptureComparisonSnapshot(ctx, child.Root, diffBase)
	if err != nil {
		return nil, fmt.Errorf("validate submodule snapshot: %w", err)
	}
	if latestSnapshot.ID != childSnapshot.ID {
		return nil, fmt.Errorf("submodule changed while it was being inspected; retry")
	}
	return result, nil
}

// ParseNameStatusZ parses NUL-delimited git name-status output.
func ParseNameStatusZ(data []byte, repoKey string) []FileEntry {
	parts := splitNUL(data)
	files := make([]FileEntry, 0, len(parts)/2)
	for i := 0; i < len(parts); {
		if parts[i] == "" {
			i++
			continue
		}
		status := parts[i]
		if i+1 >= len(parts) {
			break
		}
		filePath := parts[i+1]
		entry := FileEntry{Path: filePath, FileKey: ScopedFileKey(repoKey, filePath), Repo: repoKey, Status: parseStatus(status)}
		i += 2
		if status[0] == 'R' || status[0] == 'C' {
			if i >= len(parts) {
				break
			}
			entry.OldPath = filePath
			entry.Path = parts[i]
			i++
		}
		files = append(files, entry)
	}
	return files
}

func parseStatus(status string) FileStatus {
	if status == "" {
		return FileModified
	}
	switch status[0] {
	case 'A', 'C':
		return FileAdded
	case 'D':
		return FileDeleted
	case 'R':
		return FileRenamed
	default:
		return FileModified
	}
}

func splitNUL(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	parts := strings.Split(string(data), "\x00")
	return parts[:len(parts)-1]
}
