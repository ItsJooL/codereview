package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetSubmoduleDiffIncludesCommittedAndDirtyChildChanges(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	writeAndCommit(t, child, "tracked.txt", "before\n", "child initial")

	cmd := exec.Command("git", "-c", "protocol.file.allow=always", "submodule", "add", child, "vendor/child")
	cmd.Dir = parent
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("add submodule: %v\n%s", err, output)
	}
	if err := exec.Command("git", "-C", parent, "commit", "-am", "add child").Run(); err != nil {
		t.Fatal(err)
	}

	childCheckout := filepath.Join(parent, "vendor/child")
	configureTestRepo(t, childCheckout)
	writeAndCommit(t, childCheckout, "tracked.txt", "after commit\n", "child committed change")
	if err := os.WriteFile(filepath.Join(childCheckout, "dirty.txt"), []byte("uncommitted\n"), 0644); err != nil {
		t.Fatal(err)
	}

	parentInfo, err := DiscoverRepo(parent)
	if err != nil {
		t.Fatal(err)
	}
	childInfo, err := DiscoverRepo(childCheckout)
	if err != nil {
		t.Fatal(err)
	}
	parentGitlink := mustRun(t, parent, "rev-parse", "HEAD:vendor/child")
	result, err := GetSubmoduleDiff(*parentInfo, RepositoryNode{
		Key:         "submodule:" + RepositoryKey(parent) + ":vendor/child",
		Root:        childInfo.Root,
		IsSubmodule: true,
		Initialized: true,
		Info:        childInfo,
		Submodule:   &SubmoduleInfo{Path: "vendor/child", SHA: mustRun(t, childCheckout, "rev-parse", "HEAD")},
	}, "HEAD")
	if err != nil {
		t.Fatalf("GetSubmoduleDiff() error = %v", err)
	}
	if !result.Dirty {
		t.Fatal("expected dirty child state")
	}
	if result.RecordedSHA != parentGitlink || result.BaseRecordedSHA != parentGitlink {
		t.Fatalf("parent gitlink state = recorded %q, base %q; want %q", result.RecordedSHA, result.BaseRecordedSHA, parentGitlink)
	}
	if len(result.Files) != 2 {
		t.Fatalf("got %d child files, want 2: %+v", len(result.Files), result.Files)
	}
	if result.Diffs["tracked.txt"] == nil || result.Diffs["dirty.txt"] == nil {
		t.Fatalf("missing structured child diffs: %+v", result.Diffs)
	}
}

func TestGetSubmoduleDiffReportsUninitializedChild(t *testing.T) {
	parent := setupTestRepo(t)
	result, err := GetSubmoduleDiff(*mustRepoInfo(t, parent), RepositoryNode{
		Key:         "submodule:missing",
		Root:        filepath.Join(parent, "missing"),
		IsSubmodule: true,
		Initialized: false,
		Submodule:   &SubmoduleInfo{Path: "missing", SHA: "abc"},
	}, "HEAD")
	if err != nil {
		t.Fatalf("GetSubmoduleDiff() error = %v", err)
	}
	if result.Initialized || result.UnavailableReason == "" {
		t.Fatalf("expected unavailable result, got %+v", result)
	}
}

func TestDiscoverSubmodulesPreservesSpacesInPath(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	addSubmodule(t, parent, child, "vendor/child module")

	submodules, err := DiscoverSubmodulesContext(context.Background(), parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(submodules) != 1 || submodules[0].Path != "vendor/child module" {
		t.Fatalf("submodules = %+v, want path with spaces preserved", submodules)
	}
}

func TestDiscoverSubmodulePathsReadsGitlinksWithoutParsingGitmodules(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	addSubmodule(t, parent, child, "vendor/child module")

	paths, err := DiscoverSubmodulePathsContext(context.Background(), parent)
	if err != nil {
		t.Fatalf("DiscoverSubmodulePathsContext: %v", err)
	}
	if !paths["vendor/child module"] || len(paths) != 1 {
		t.Fatalf("gitlink paths = %+v, want only the submodule path", paths)
	}
}

func TestDiscoverSubmodulesSurvivesConflictedGitmodules(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	addSubmodule(t, parent, child, "vendor/child")
	base := mustRun(t, parent, "rev-parse", "HEAD")

	if output, err := exec.Command("git", "-C", parent, "checkout", "-b", "ours").CombinedOutput(); err != nil {
		t.Fatalf("create ours branch: %v: %s", err, output)
	}
	if err := os.WriteFile(filepath.Join(parent, ".gitmodules"), []byte("[submodule \"vendor/child\"]\n\tpath = vendor/ours\n\turl = "+child+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", parent, "commit", "-am", "ours").CombinedOutput(); err != nil {
		t.Fatalf("commit ours: %v: %s", err, output)
	}
	if output, err := exec.Command("git", "-C", parent, "checkout", "-b", "theirs", base).CombinedOutput(); err != nil {
		t.Fatalf("create theirs branch: %v: %s", err, output)
	}
	if err := os.WriteFile(filepath.Join(parent, ".gitmodules"), []byte("[submodule \"vendor/child\"]\n\tpath = vendor/theirs\n\turl = "+child+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", parent, "commit", "-am", "theirs").CombinedOutput(); err != nil {
		t.Fatalf("commit theirs: %v: %s", err, output)
	}
	merge := exec.Command("git", "-C", parent, "merge", "ours")
	if output, err := merge.CombinedOutput(); err == nil {
		t.Fatal("expected .gitmodules merge conflict")
	} else if !strings.Contains(string(output), "CONFLICT") {
		t.Fatalf("merge failed without a conflict: %v: %s", err, output)
	}

	submodules, err := DiscoverSubmodulesContext(context.Background(), parent)
	if err != nil {
		t.Fatalf("discover submodules with conflicted .gitmodules: %v", err)
	}
	if len(submodules) != 1 || submodules[0].Path != "vendor/child" {
		t.Fatalf("submodules = %+v, want index gitlink vendor/child", submodules)
	}
}

func TestDiscoverRepositoryTreeIncludesInitializedNestedSubmodules(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	grandchild := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	writeAndCommit(t, grandchild, "grandchild.txt", "grandchild\n", "grandchild initial")
	addSubmodule(t, child, grandchild, "vendor/grandchild")
	addSubmodule(t, parent, child, "vendor/child")
	if output, err := exec.Command("git", "-C", parent, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive").CombinedOutput(); err != nil {
		t.Fatalf("initialize nested fixture: %v\n%s", err, output)
	}
	tree, err := DiscoverRepositoryTree(parent, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || len(tree[0].Children) != 1 {
		t.Fatalf("parent tree = %+v", tree)
	}
	childNode := tree[0].Children[0]
	if !childNode.IsSubmodule || len(childNode.Children) != 1 || !childNode.Children[0].IsSubmodule {
		t.Fatalf("nested submodule tree = %+v", childNode)
	}
}

func TestDiscoverRepositoryTreeWithLimitsReportsSubmoduleDepth(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	grandchild := setupTestRepo(t)
	greatGrandchild := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	writeAndCommit(t, grandchild, "grandchild.txt", "grandchild\n", "grandchild initial")
	writeAndCommit(t, greatGrandchild, "great-grandchild.txt", "great-grandchild\n", "great-grandchild initial")
	addSubmodule(t, grandchild, greatGrandchild, "vendor/great-grandchild")
	addSubmodule(t, child, grandchild, "vendor/grandchild")
	addSubmodule(t, parent, child, "vendor/child")
	if output, err := exec.Command("git", "-C", parent, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive").CombinedOutput(); err != nil {
		t.Fatalf("initialize nested fixture: %v\n%s", err, output)
	}

	limited, report, err := DiscoverRepositoryTreeWithLimits(parent, DiscoveryLimits{RepoDepth: 0, SubmoduleDepth: 2, MaxContexts: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Truncated || report.TruncationReason != "submodule_depth_limit" {
		t.Fatalf("limited report = %+v, want submodule depth truncation", report)
	}
	if len(limited) != 1 || len(limited[0].Children) != 1 || len(limited[0].Children[0].Children) != 1 {
		t.Fatalf("limited tree = %+v, want two discovered submodule levels", limited)
	}
	if len(limited[0].Children[0].Children[0].Children) != 0 {
		t.Fatalf("limited tree discovered beyond configured depth: %+v", limited[0].Children[0].Children[0].Children)
	}

	full, fullReport, err := DiscoverRepositoryTreeWithLimits(parent, DiscoveryLimits{RepoDepth: 0, SubmoduleDepth: 8, MaxContexts: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if fullReport.Truncated {
		t.Fatalf("generous report unexpectedly truncated: %+v", fullReport)
	}
	deep := full[0].Children[0].Children[0].Children
	if len(deep) != 1 || deep[0].Submodule == nil || deep[0].Submodule.Path != "vendor/great-grandchild" {
		t.Fatalf("generous tree missing deepest submodule: %+v", full)
	}
}

func TestDiscoverRepositoryTreeWithLimitsPreservesContextsBeforeCountLimit(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	grandchild := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	writeAndCommit(t, grandchild, "grandchild.txt", "grandchild\n", "grandchild initial")
	addSubmodule(t, child, grandchild, "vendor/grandchild")
	addSubmodule(t, parent, child, "vendor/child")
	if output, err := exec.Command("git", "-C", parent, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive").CombinedOutput(); err != nil {
		t.Fatalf("initialize nested fixture: %v\n%s", err, output)
	}

	limited, report, err := DiscoverRepositoryTreeWithLimits(parent, DiscoveryLimits{RepoDepth: 0, SubmoduleDepth: 8, MaxContexts: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Truncated || report.TruncationReason != "context_limit" {
		t.Fatalf("count-limited report = %+v, want context truncation", report)
	}
	if len(limited) != 1 || len(limited[0].Children) != 1 {
		t.Fatalf("count-limited tree = %+v, want root and first child", limited)
	}
}

func TestDiscoverRepositoryTreeIncludesWorktreesOwnedBySubmodule(t *testing.T) {
	parent := setupTestRepo(t)
	child := setupTestRepo(t)
	writeAndCommit(t, child, "child.txt", "child\n", "child initial")
	addSubmodule(t, parent, child, "vendor/child")

	childCheckout := filepath.Join(parent, "vendor/child")
	childWorktree := filepath.Join(childCheckout, ".worktrees", "ticket-42")
	if output, err := exec.Command("git", "-C", childCheckout, "worktree", "add", "-b", "ticket-42", childWorktree).CombinedOutput(); err != nil {
		t.Fatalf("add submodule worktree: %v\n%s", err, output)
	}

	tree, err := DiscoverRepositoryTree(parent, 0, 1)
	if err != nil {
		t.Fatalf("discover repository tree: %v", err)
	}
	if len(tree) != 1 || len(tree[0].Children) != 1 {
		t.Fatalf("parent tree = %+v", tree)
	}
	childNode := tree[0].Children[0]
	if len(childNode.Children) != 1 {
		t.Fatalf("submodule children = %+v, want its linked worktree", childNode.Children)
	}
	worktreeNode := childNode.Children[0]
	if worktreeNode.Type != "worktree" || worktreeNode.Root != childWorktree || worktreeNode.ParentKey != childNode.Key {
		t.Fatalf("submodule worktree node = %+v", worktreeNode)
	}
}

func addSubmodule(t *testing.T, parent, child, path string) {
	t.Helper()
	cmd := exec.Command("git", "-c", "protocol.file.allow=always", "submodule", "add", child, path)
	cmd.Dir = parent
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("add submodule %s: %v\n%s", path, err, output)
	}
	if output, err := exec.Command("git", "-C", parent, "commit", "-am", "add "+path).CombinedOutput(); err != nil {
		t.Fatalf("commit submodule %s: %v\n%s", path, err, output)
	}
	configureTestRepo(t, filepath.Join(parent, path))
}

func writeAndCommit(t *testing.T, repo, name, content, message string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "add", name).Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "commit", "-m", message).Run(); err != nil {
		t.Fatal(err)
	}
}

func mustRepoInfo(t *testing.T, dir string) *RepoInfo {
	t.Helper()
	info, err := DiscoverRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func mustRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	result, err := Run(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
