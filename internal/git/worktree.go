package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ErrNotAGitRepo is returned when the path is not inside a git repository.
var ErrNotAGitRepo = fmt.Errorf("not a git repository")

// DiscoverRepo detects the git repository containing path.
func DiscoverRepo(path string) (*RepoInfo, error) {
	return DiscoverRepoContext(context.Background(), path)
}

// DiscoverRepoContext detects a repository while honoring cancellation.
func DiscoverRepoContext(ctx context.Context, path string) (*RepoInfo, error) {
	inside, err := RunContext(ctx, path, "rev-parse", "--is-inside-work-tree")
	if err != nil || inside != "true" {
		return nil, ErrNotAGitRepo
	}

	root, err := RunContext(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}

	gitDir, err := RunContext(ctx, path, "rev-parse", "--git-dir")
	if err != nil {
		return nil, err
	}
	gitDir = absPath(root, gitDir)

	commonDir, err := RunContext(ctx, path, "rev-parse", "--git-common-dir")
	if err != nil {
		commonDir = gitDir
	}
	commonDir = absPath(root, commonDir)

	branch, err := RunContext(ctx, path, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		branch = "HEAD"
	}

	headSHA, err := RunContext(ctx, path, "rev-parse", "HEAD")
	if err != nil {
		headSHA = ""
	}

	isWorktree := gitDir != filepath.Join(root, ".git")

	return &RepoInfo{
		Root:       root,
		GitDir:     gitDir,
		CommonDir:  commonDir,
		IsWorktree: isWorktree,
		Branch:     branch,
		HeadSHA:    headSHA,
	}, nil
}

// DiscoverMultiRepo scans child directories for git repositories.
func DiscoverMultiRepo(path string, depth int) ([]RepoInfo, error) {
	var repos []RepoInfo
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		childPath := filepath.Join(path, entry.Name())
		info, err := DiscoverRepo(childPath)
		if err != nil {
			continue
		}
		repos = append(repos, *info)

		if depth > 1 {
			children, err := DiscoverMultiRepo(childPath, depth-1)
			if err == nil {
				repos = append(repos, children...)
			}
		}
	}

	return repos, nil
}

// DiscoverRepositoryTree discovers repositories in a workspace and their
// initialized submodules. repoDepth controls nested workspace repositories;
// submoduleDepth controls nested submodule repositories. A submodule node is
// retained even when it is uninitialized, but has no repository info/children.
func DiscoverRepositoryTree(path string, repoDepth, submoduleDepth int) ([]RepositoryNode, error) {
	return DiscoverRepositoryTreeContext(context.Background(), path, repoDepth, submoduleDepth)
}

// DiscoverRepositoryTreeContext discovers repository, worktree, and
// submodule nodes while honoring cancellation from the caller.
func DiscoverRepositoryTreeContext(ctx context.Context, path string, repoDepth, submoduleDepth int) ([]RepositoryNode, error) {
	limits := DiscoveryLimits{RepoDepth: repoDepth, SubmoduleDepth: submoduleDepth, MaxContexts: DefaultMaxDiscoverySize}
	tree, _, err := DiscoverRepositoryTreeWithLimitsContext(ctx, path, limits)
	return tree, err
}

// DiscoverRepositoryTreeWithLimits discovers a bounded repository tree.
func DiscoverRepositoryTreeWithLimits(path string, limits DiscoveryLimits) ([]RepositoryNode, DiscoveryReport, error) {
	return DiscoverRepositoryTreeWithLimitsContext(context.Background(), path, limits)
}

// DiscoverRepositoryTreeWithLimitsContext discovers repositories, worktrees,
// and nested submodules while honoring cancellation and explicit bounds.
func DiscoverRepositoryTreeWithLimitsContext(ctx context.Context, path string, limits DiscoveryLimits) ([]RepositoryNode, DiscoveryReport, error) {
	if err := ValidateDiscoveryLimits(limits); err != nil {
		return nil, DiscoveryReport{}, err
	}
	state := &discoveryState{limits: limits, report: newDiscoveryReport(limits)}
	tree, err := discoverRepositoryTreeContext(ctx, path, state)
	state.report.DiscoveredContexts = state.discovered
	return tree, state.report, err
}

type discoveryState struct {
	limits     DiscoveryLimits
	report     DiscoveryReport
	discovered int
}

func (s *discoveryState) consume() bool {
	if s.discovered >= s.limits.MaxContexts {
		s.report.Truncated = true
		if s.report.TruncationReason == "" {
			s.report.TruncationReason = "context_limit"
		}
		return false
	}
	s.discovered++
	return true
}

func (s *discoveryState) markDepthLimit() {
	s.report.Truncated = true
	if s.report.TruncationReason == "" {
		s.report.TruncationReason = "submodule_depth_limit"
	}
}

func discoverRepositoryTreeContext(ctx context.Context, path string, state *discoveryState) ([]RepositoryNode, error) {
	root, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}

	if info, err := DiscoverRepoContext(ctx, root); err == nil {
		if !state.consume() {
			return []RepositoryNode{}, nil
		}
		node := repositoryNodeContext(ctx, *info, "", "", 0, false, true, nil)
		if err := populateRepositoryChildrenContextWithState(ctx, &node, state, state.limits.SubmoduleDepth); err != nil {
			return nil, err
		}
		nested, err := discoverNestedWorkspaceReposWithState(ctx, root, state.limits.RepoDepth, node.Key, state)
		if err != nil {
			return nil, err
		}
		for i := range nested {
			if err := populateRepositoryChildrenContextWithState(ctx, &nested[i], state, state.limits.SubmoduleDepth); err != nil {
				return nil, err
			}
		}
		node.Children = append(node.Children, nested...)
		sort.Slice(node.Children, func(i, j int) bool { return node.Children[i].RelativePath < node.Children[j].RelativePath })
		return []RepositoryNode{node}, nil
	}

	repos, err := discoverWorkspaceReposWithState(ctx, root, state.limits.RepoDepth, state)
	if err != nil {
		return nil, err
	}
	for i := range repos {
		if err := populateRepositoryChildrenContextWithState(ctx, &repos[i], state, state.limits.SubmoduleDepth); err != nil {
			return nil, err
		}
	}
	return repos, nil
}

func populateRepositoryChildren(node *RepositoryNode, submoduleDepth int) error {
	return populateRepositoryChildrenContext(context.Background(), node, submoduleDepth)
}

func populateRepositoryChildrenContext(ctx context.Context, node *RepositoryNode, submoduleDepth int) error {
	state := &discoveryState{limits: DiscoveryLimits{SubmoduleDepth: submoduleDepth, MaxContexts: DefaultMaxDiscoverySize}}
	return populateRepositoryChildrenContextWithState(ctx, node, state, submoduleDepth)
}

func populateRepositoryChildrenContextWithState(ctx context.Context, node *RepositoryNode, state *discoveryState, submoduleDepth int) error {
	if err := populateSubmoduleChildrenContextWithState(ctx, node, state, submoduleDepth); err != nil {
		return err
	}
	return populateWorktreeChildrenContextWithState(ctx, node, state, submoduleDepth)
}

func populateWorktreeChildren(node *RepositoryNode, submoduleDepth int) error {
	return populateWorktreeChildrenContext(context.Background(), node, submoduleDepth)
}

func populateWorktreeChildrenContext(ctx context.Context, node *RepositoryNode, submoduleDepth int) error {
	state := &discoveryState{limits: DiscoveryLimits{SubmoduleDepth: submoduleDepth, MaxContexts: DefaultMaxDiscoverySize}}
	return populateWorktreeChildrenContextWithState(ctx, node, state, submoduleDepth)
}

func populateWorktreeChildrenContextWithState(ctx context.Context, node *RepositoryNode, state *discoveryState, submoduleDepth int) error {
	if node.Info == nil {
		return nil
	}
	worktrees, err := DiscoverWorktreesContext(ctx, node.Root)
	if err != nil {
		return fmt.Errorf("discover worktrees for %s: %w", node.Root, err)
	}
	for _, worktree := range worktrees {
		if worktree.IsBare || worktree.Prunable || filepath.Clean(worktree.Path) == filepath.Clean(node.Root) {
			continue
		}
		if !state.consume() {
			break
		}
		info, err := DiscoverRepoContext(ctx, worktree.Path)
		if err != nil {
			return fmt.Errorf("inspect worktree %s: %w", worktree.Path, err)
		}
		relativePath, err := filepath.Rel(node.Root, info.Root)
		if err != nil {
			return fmt.Errorf("resolve worktree path %s: %w", info.Root, err)
		}

		child := RepositoryNode{
			Key:            ReviewContextKey(*info),
			Root:           info.Root,
			Type:           "worktree",
			ParentKey:      node.Key,
			RelativePath:   filepath.ToSlash(relativePath),
			Depth:          node.Depth + 1,
			IsSubmodule:    false,
			Initialized:    true,
			Info:           info,
			Branch:         info.Branch,
			HeadSHA:        info.HeadSHA,
			Detached:       worktree.IsDetached,
			Dirty:          worktree.Dirty,
			StagedCount:    worktree.StagedCount,
			UnstagedCount:  worktree.UnstagedCount,
			UntrackedCount: worktree.UntrackedCount,
		}
		if err := populateSubmoduleChildrenContextWithState(ctx, &child, state, submoduleDepth); err != nil {
			return err
		}
		node.Children = append(node.Children, child)
	}
	sort.Slice(node.Children, func(i, j int) bool { return node.Children[i].RelativePath < node.Children[j].RelativePath })
	return nil
}

func discoverNestedWorkspaceRepos(root string, depth int, parentKey string) ([]RepositoryNode, error) {
	return discoverNestedWorkspaceReposContext(context.Background(), root, depth, parentKey)
}

func discoverNestedWorkspaceReposContext(ctx context.Context, root string, depth int, parentKey string) ([]RepositoryNode, error) {
	state := &discoveryState{limits: DiscoveryLimits{RepoDepth: depth, MaxContexts: DefaultMaxDiscoverySize}}
	return discoverNestedWorkspaceReposWithState(ctx, root, depth, parentKey, state)
}

func discoverNestedWorkspaceReposWithState(ctx context.Context, root string, depth int, parentKey string, state *discoveryState) ([]RepositoryNode, error) {
	if depth < 1 {
		return []RepositoryNode{}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read nested repositories: %w", err)
	}
	var nodes []RepositoryNode
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		childPath := filepath.Join(root, entry.Name())
		info, discoverErr := DiscoverRepoContext(ctx, childPath)
		if discoverErr == nil && filepath.Clean(info.Root) == filepath.Clean(childPath) {
			if !state.consume() {
				break
			}
			relative, relErr := filepath.Rel(root, info.Root)
			if relErr != nil {
				return nil, relErr
			}
			node := repositoryNodeContext(ctx, *info, parentKey, relative, 1, false, true, nil)
			node.RepositoryPath = filepath.ToSlash(relative)
			nodes = append(nodes, node)
			continue
		}
		if depth > 1 {
			children, childErr := discoverNestedWorkspaceReposWithState(ctx, childPath, depth-1, parentKey, state)
			if childErr != nil {
				return nil, childErr
			}
			for i := range children {
				children[i].RelativePath = filepath.ToSlash(filepath.Join(entry.Name(), children[i].RelativePath))
				children[i].RepositoryPath = filepath.ToSlash(filepath.Join(entry.Name(), children[i].RepositoryPath))
				nodes = append(nodes, children[i])
			}
		}
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].RelativePath < nodes[j].RelativePath })
	return nodes, nil
}

func discoverWorkspaceRepos(root string, depth int) ([]RepositoryNode, error) {
	return discoverWorkspaceReposContext(context.Background(), root, depth)
}

func discoverWorkspaceReposContext(ctx context.Context, root string, depth int) ([]RepositoryNode, error) {
	state := &discoveryState{limits: DiscoveryLimits{RepoDepth: depth, MaxContexts: DefaultMaxDiscoverySize}}
	return discoverWorkspaceReposWithState(ctx, root, depth, state)
}

func discoverWorkspaceReposWithState(ctx context.Context, root string, depth int, state *discoveryState) ([]RepositoryNode, error) {
	if depth < 1 {
		return []RepositoryNode{}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read workspace root: %w", err)
	}

	var nodes []RepositoryNode
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		childPath := filepath.Join(root, entry.Name())
		info, err := DiscoverRepoContext(ctx, childPath)
		if err == nil {
			if !state.consume() {
				break
			}
			relativePath, relErr := filepath.Rel(root, info.Root)
			if relErr != nil {
				return nil, fmt.Errorf("resolve repository path %s: %w", info.Root, relErr)
			}
			node := repositoryNodeContext(ctx, *info, "", relativePath, 0, false, true, nil)
			nodes = append(nodes, node)
			continue
		}
		if depth == 1 {
			continue
		}
		children, err := discoverWorkspaceReposWithState(ctx, childPath, depth-1, state)
		if err != nil {
			return nil, err
		}
		for i := range children {
			children[i].RelativePath = filepath.Join(entry.Name(), children[i].RelativePath)
			nodes = append(nodes, children[i])
		}
	}

	sort.Slice(nodes, func(i, j int) bool { return nodes[i].RelativePath < nodes[j].RelativePath })
	return nodes, nil
}

func repositoryNode(info RepoInfo, parentKey, relativePath string, depth int, isSubmodule, initialized bool, submodule *SubmoduleInfo) RepositoryNode {
	return repositoryNodeContext(context.Background(), info, parentKey, relativePath, depth, isSubmodule, initialized, submodule)
}

func repositoryNodeContext(ctx context.Context, info RepoInfo, parentKey, relativePath string, depth int, isSubmodule, initialized bool, submodule *SubmoduleInfo) RepositoryNode {
	info.Root = filepath.Clean(info.Root)
	key := RepositoryKey(info.Root)
	if !isSubmodule {
		key = ReviewContextKey(info)
	}
	nodeType := "repository"
	if isSubmodule {
		nodeType = "submodule"
	} else if info.IsWorktree {
		nodeType = "worktree"
	}
	node := RepositoryNode{
		Key:          key,
		Root:         info.Root,
		Type:         nodeType,
		ParentKey:    parentKey,
		RelativePath: filepath.ToSlash(relativePath),
		Depth:        depth,
		IsSubmodule:  isSubmodule,
		Initialized:  initialized,
		Info:         &info,
		Submodule:    submodule,
	}
	populateRepositoryStateContext(ctx, &node)
	return node
}

func populateRepositoryState(node *RepositoryNode) {
	populateRepositoryStateContext(context.Background(), node)
}

func populateRepositoryStateContext(ctx context.Context, node *RepositoryNode) {
	if node.Info == nil {
		return
	}
	node.Branch = node.Info.Branch
	node.HeadSHA = node.Info.HeadSHA
	node.Detached = node.Info.Branch == "HEAD"
	status, err := RunBytesContext(ctx, node.Root, "status", "--porcelain=v1", "--untracked-files=normal")
	if err != nil {
		node.UnavailableReason = fmt.Sprintf("inspect working state: %v", err)
		return
	}
	for _, line := range strings.Split(string(status), "\n") {
		if len(line) < 2 {
			continue
		}
		x, y := line[0], line[1]
		switch {
		case x == '?' && y == '?':
			node.UntrackedCount++
		default:
			if x != ' ' {
				node.StagedCount++
			}
			if y != ' ' {
				node.UnstagedCount++
			}
		}
	}
	node.Dirty = node.StagedCount > 0 || node.UnstagedCount > 0 || node.UntrackedCount > 0
}

func populateSubmoduleChildren(node *RepositoryNode, remainingDepth int) error {
	return populateSubmoduleChildrenContext(context.Background(), node, remainingDepth)
}

func populateSubmoduleChildrenContext(ctx context.Context, node *RepositoryNode, remainingDepth int) error {
	state := &discoveryState{limits: DiscoveryLimits{SubmoduleDepth: remainingDepth, MaxContexts: DefaultMaxDiscoverySize}}
	return populateSubmoduleChildrenContextWithState(ctx, node, state, remainingDepth)
}

func populateSubmoduleChildrenContextWithState(ctx context.Context, node *RepositoryNode, state *discoveryState, remainingDepth int) error {
	if remainingDepth < 1 || node.Info == nil {
		return nil
	}
	submodules, err := DiscoverSubmodulesContext(ctx, node.Root)
	if err != nil {
		return fmt.Errorf("discover submodules for %s: %w", node.Root, err)
	}
	if remainingDepth == 1 && len(submodules) > 0 {
		state.markDepthLimit()
	}
	for _, submodule := range submodules {
		if !state.consume() {
			break
		}
		childRoot := filepath.Join(node.Root, filepath.FromSlash(submodule.Path))
		child := RepositoryNode{
			Key:            "submodule:" + node.Key + ":" + filepath.ToSlash(submodule.Path),
			Root:           childRoot,
			Type:           "submodule",
			ParentKey:      node.Key,
			RelativePath:   filepath.ToSlash(submodule.Path),
			RepositoryPath: filepath.ToSlash(filepath.Join(node.RepositoryPath, submodule.Path)),
			Depth:          node.Depth + 1,
			IsSubmodule:    true,
			Initialized:    submodule.Initialized,
			Submodule:      &submodule,
		}
		if !submodule.Initialized {
			child.UnavailableReason = "submodule is not initialized"
		}
		if submodule.Initialized {
			if info, err := DiscoverRepoContext(ctx, childRoot); err == nil {
				child.Info = info
				populateRepositoryStateContext(ctx, &child)
				if remainingDepth > 1 {
					if err := populateSubmoduleChildrenContextWithState(ctx, &child, state, remainingDepth-1); err != nil {
						return err
					}
				}

				if err := populateWorktreeChildrenContextWithState(ctx, &child, state, remainingDepth); err != nil {
					return err
				}
			} else {
				child.UnavailableReason = fmt.Sprintf("inspect submodule: %v", err)
			}
		}
		node.Children = append(node.Children, child)
	}
	sort.Slice(node.Children, func(i, j int) bool { return node.Children[i].RelativePath < node.Children[j].RelativePath })
	return nil
}

// DiscoverSubmodules returns information about submodules in the repository.
func DiscoverSubmodules(dir string) ([]SubmoduleInfo, error) {
	return DiscoverSubmodulesContext(context.Background(), dir)
}

// DiscoverSubmodulesContext returns submodule metadata while honoring
// cancellation and preserving spaces in submodule paths.
func DiscoverSubmodulesContext(ctx context.Context, dir string) ([]SubmoduleInfo, error) {
	lines, err := RunLinesContext(ctx, dir, "submodule", "status")
	if err != nil {

		if fallback, fallbackErr := discoverSubmodulesFromIndexContext(ctx, dir); fallbackErr == nil && len(fallback) > 0 {
			return fallback, nil
		}
		return nil, err
	}

	var submodules []SubmoduleInfo
	for _, line := range lines {
		if line == "" {
			continue
		}

		parts := strings.SplitN(strings.TrimSpace(line), " ", 2)
		if len(parts) < 2 {
			continue
		}

		rawSHA := parts[0]
		remainder := strings.TrimSpace(parts[1])
		path := remainder
		branch := ""
		if branchStart := strings.LastIndex(remainder, " ("); branchStart >= 0 && strings.HasSuffix(remainder, ")") {
			branch = strings.TrimSuffix(remainder[branchStart+2:], ")")
			path = strings.TrimSpace(remainder[:branchStart])
		}
		initialized := !strings.HasPrefix(rawSHA, "-")
		sha := strings.TrimLeft(rawSHA, "-+U ")
		isDirty := strings.HasPrefix(rawSHA, "+") || strings.HasPrefix(rawSHA, "U")

		if initialized && !isDirty {
			subDir := filepath.Join(dir, filepath.FromSlash(path))
			if statusOut, statusErr := RunContext(ctx, subDir, "status", "--porcelain"); statusErr == nil && len(strings.TrimSpace(statusOut)) > 0 {
				isDirty = true
			}
		}

		submodules = append(submodules, SubmoduleInfo{
			Path:        path,
			SHA:         sha,
			Branch:      branch,
			Initialized: initialized,
			IsDirty:     isDirty,
		})
	}

	return submodules, nil
}

func discoverSubmodulesFromIndexContext(ctx context.Context, dir string) ([]SubmoduleInfo, error) {
	raw, err := RunBytesContext(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]SubmoduleInfo)
	for _, record := range splitNUL(raw) {
		parts := strings.SplitN(record, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		metadata := strings.Fields(parts[0])
		if len(metadata) < 3 || metadata[0] != "160000" {
			continue
		}
		filePath := parts[1]

		if existing, ok := byPath[filePath]; ok && metadata[2] != "0" && existing.SHA != "" {
			continue
		}
		childDir := filepath.Join(dir, filepath.FromSlash(filePath))
		info, infoErr := DiscoverRepoContext(ctx, childDir)
		submodule := SubmoduleInfo{Path: filePath, SHA: metadata[1], Initialized: infoErr == nil}
		if infoErr == nil {
			submodule.Branch = info.Branch
			if status, statusErr := RunContext(ctx, childDir, "status", "--porcelain"); statusErr == nil {
				submodule.IsDirty = strings.TrimSpace(status) != ""
			}
			if head, headErr := RunContext(ctx, childDir, "rev-parse", "HEAD"); headErr == nil && head != submodule.SHA {
				submodule.IsDirty = true
			}
		}
		byPath[filePath] = submodule
	}
	paths := make([]string, 0, len(byPath))
	for filePath := range byPath {
		paths = append(paths, filePath)
	}
	sort.Strings(paths)
	result := make([]SubmoduleInfo, 0, len(paths))
	for _, filePath := range paths {
		result = append(result, byPath[filePath])
	}
	return result, nil
}

// DiscoverWorktrees returns information about all worktrees in the repository.
func DiscoverWorktrees(dir string) ([]WorktreeInfo, error) {
	return DiscoverWorktreesContext(context.Background(), dir)
}

// DiscoverWorktreesContext returns worktree metadata while honoring
// cancellation from the caller (usually an HTTP request).
func DiscoverWorktreesContext(ctx context.Context, dir string) ([]WorktreeInfo, error) {
	lines, err := RunLinesContext(ctx, dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}

	var worktrees []WorktreeInfo
	var current *WorktreeInfo

	for _, line := range lines {
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, "worktree ") {

			path := strings.TrimPrefix(line, "worktree ")
			worktrees = append(worktrees, WorktreeInfo{Path: path})
			current = &worktrees[len(worktrees)-1]
		} else if current != nil {
			if strings.HasPrefix(line, "HEAD ") {
				current.HeadSHA = strings.TrimPrefix(line, "HEAD ")
			} else if strings.HasPrefix(line, "branch ") {
				current.Branch = strings.TrimPrefix(line, "branch refs/heads/")
			} else if line == "bare" {
				current.IsBare = true
			} else if line == "detached" {
				current.IsDetached = true
			} else if strings.HasPrefix(line, "locked") {
				current.Locked = true
			} else if strings.HasPrefix(line, "prunable") {
				current.Prunable = true
			}
		}
	}
	for i := range worktrees {
		if worktrees[i].IsBare || worktrees[i].Prunable {
			continue
		}
		info, err := DiscoverRepoContext(ctx, worktrees[i].Path)
		if err != nil {

			worktrees[i].Prunable = true
			continue
		}
		node := repositoryNodeContext(ctx, *info, "", "", 0, false, true, nil)
		worktrees[i].Dirty = node.Dirty
		worktrees[i].StagedCount = node.StagedCount
		worktrees[i].UnstagedCount = node.UnstagedCount
		worktrees[i].UntrackedCount = node.UntrackedCount
	}

	return worktrees, nil
}

// SubmoduleInfo holds information about a submodule.
type SubmoduleInfo struct {
	Path        string `json:"path"`
	SHA         string `json:"sha"`
	Branch      string `json:"branch"`
	Initialized bool   `json:"initialized"`
	IsDirty     bool   `json:"isDirty"`
}

// WorktreeInfo holds information about a worktree.
type WorktreeInfo struct {
	Path           string `json:"path"`
	HeadSHA        string `json:"headSha"`
	Branch         string `json:"branch"`
	IsBare         bool   `json:"isBare"`
	IsDetached     bool   `json:"isDetached"`
	Locked         bool   `json:"locked"`
	Prunable       bool   `json:"prunable"`
	Dirty          bool   `json:"dirty"`
	StagedCount    int    `json:"stagedCount"`
	UnstagedCount  int    `json:"unstagedCount"`
	UntrackedCount int    `json:"untrackedCount"`
}

// CreateWorktree creates a new worktree for the given branch.
// If worktreePath is empty, git will choose a default path.
func CreateWorktree(dir, branch, worktreePath string) error {
	return CreateWorktreeContext(context.Background(), dir, branch, worktreePath)
}

// CreateWorktreeContext creates a worktree while honoring cancellation.
func CreateWorktreeContext(ctx context.Context, dir, branch, worktreePath string) error {
	args := []string{"worktree", "add"}
	if worktreePath != "" {
		args = append(args, worktreePath)
	}
	args = append(args, branch)
	_, err := RunContext(ctx, dir, args...)
	return err
}

// CreateWorktreeFromCommit creates a new worktree at a specific commit (detached HEAD).
func CreateWorktreeFromCommit(dir, commitSHA, worktreePath string) error {
	return CreateWorktreeFromCommitContext(context.Background(), dir, commitSHA, worktreePath)
}

func CreateWorktreeFromCommitContext(ctx context.Context, dir, commitSHA, worktreePath string) error {
	if worktreePath == "" {
		return fmt.Errorf("worktree path is required for detached HEAD")
	}
	_, err := RunContext(ctx, dir, "worktree", "add", "--detach", worktreePath, commitSHA)
	return err
}

// RemoveWorktree removes a worktree by path.
func RemoveWorktree(dir, worktreePath string) error {
	return RemoveWorktreeContext(context.Background(), dir, worktreePath)
}

func RemoveWorktreeContext(ctx context.Context, dir, worktreePath string) error {
	_, err := RunContext(ctx, dir, "worktree", "remove", worktreePath)
	return err
}

// PruneWorktrees prunes stale worktree references.
func PruneWorktrees(dir string) error {
	return PruneWorktreesContext(context.Background(), dir)
}

func PruneWorktreesContext(ctx context.Context, dir string) error {
	_, err := RunContext(ctx, dir, "worktree", "prune")
	return err
}

func absPath(base, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(base, rel)
}
