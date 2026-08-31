package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDiscoverRepo_Standard(t *testing.T) {
	dir := setupTestRepo(t)
	info, err := DiscoverRepo(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Root != dir {
		t.Errorf("root mismatch: got %s, want %s", info.Root, dir)
	}
	if info.IsWorktree {
		t.Error("expected standard repo, got worktree")
	}
}

func TestDiscoverRepo_NotGitRepo(t *testing.T) {
	dir := t.TempDir()
	_, err := DiscoverRepo(dir)
	if err != ErrNotAGitRepo {
		t.Fatalf("expected ErrNotAGitRepo, got: %v", err)
	}
}

func TestDiscoverRepo_Subdir(t *testing.T) {
	dir := setupTestRepo(t)
	subdir := filepath.Join(dir, "src", "pkg")
	os.MkdirAll(subdir, 0755)

	info, err := DiscoverRepo(subdir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Root != dir {
		t.Errorf("expected root %s, got %s", dir, info.Root)
	}
}

func TestDiscoverMultiRepo(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"repo-a", "repo-b"} {
		child := filepath.Join(root, name)
		os.MkdirAll(child, 0755)
		exec.Command("git", "-C", child, "init").Run()
		exec.Command("git", "-C", child, "config", "user.email", "test@test.com").Run()
		exec.Command("git", "-C", child, "config", "user.name", "Test").Run()
	}
	os.MkdirAll(filepath.Join(root, "not-repo"), 0755)

	repos, err := DiscoverMultiRepo(root, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(repos) != 2 {
		t.Errorf("expected 2 repos, got %d", len(repos))
	}
}

func TestRepositoryKeyNormalizesAbsoluteRoot(t *testing.T) {
	dir := setupTestRepo(t)

	got := RepositoryKey(filepath.Join(dir, "."))
	if got != "repo:"+dir {
		t.Fatalf("RepositoryKey() = %q, want %q", got, "repo:"+dir)
	}
}

func TestReviewContextKeySeparatesLinkedWorktrees(t *testing.T) {
	main := RepoInfo{Root: "/workspace/main", CommonDir: "/workspace/.git", IsWorktree: true}
	feature := RepoInfo{Root: "/workspace/feature", CommonDir: "/workspace/.git", IsWorktree: true}
	if ReviewContextKey(main) == ReviewContextKey(feature) {
		t.Fatal("linked worktrees must not share a review context")
	}
}

func TestDiscoverRepositoryTreeIncludesLinkedWorktrees(t *testing.T) {
	repo := setupTestRepo(t)
	worktree := filepath.Join(t.TempDir(), "feature")
	if output, err := exec.Command("git", "-C", repo, "worktree", "add", "-b", "feature", worktree).CombinedOutput(); err != nil {
		t.Fatalf("add worktree: %v\n%s", err, output)
	}
	tree, err := DiscoverRepositoryTree(repo, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || len(tree[0].Children) != 1 {
		t.Fatalf("tree = %+v, want repository and one linked worktree", tree)
	}
	child := tree[0].Children[0]
	if child.Type != "worktree" || child.Root != worktree || child.ParentKey != tree[0].Key {
		t.Fatalf("worktree node = %+v", child)
	}
	if child.Key == tree[0].Key {
		t.Fatalf("worktree key collided with main repository: %q", child.Key)
	}
}

func TestDiscoverRepositoryTreeIncludesWorktreesForWorkspaceChildRepository(t *testing.T) {
	workspace := t.TempDir()
	repo := filepath.Join(workspace, "alpha")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	setupGitRepositoryAt(t, repo)
	worktree := filepath.Join(t.TempDir(), "alternate")
	if output, err := exec.Command("git", "-C", repo, "worktree", "add", "-b", "alternate", worktree).CombinedOutput(); err != nil {
		t.Fatalf("add worktree: %v\n%s", err, output)
	}
	tree, err := DiscoverRepositoryTree(workspace, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || len(tree[0].Children) != 1 || tree[0].Children[0].Root != worktree {
		t.Fatalf("workspace tree = %+v, want alpha with alternate worktree", tree)
	}
}

func setupGitRepositoryAt(t *testing.T, repo string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		if output, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "initial.txt"), []byte("initial\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", repo, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", repo, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
}

func TestFileKeyForRepoSeparatesLinkedWorktrees(t *testing.T) {
	main := RepoInfo{Root: "/workspace/main", CommonDir: "/workspace/.git", IsWorktree: true}
	feature := RepoInfo{Root: "/workspace/feature", CommonDir: "/workspace/.git", IsWorktree: true}
	if FileKeyForRepo(main, "same.txt") == FileKeyForRepo(feature, "same.txt") {
		t.Fatal("linked worktrees must not share a file key")
	}
}

func TestDiscoverRepositoryTreeIncludesNestedReposInsideRepoRoot(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "tools", "child")
	if err := os.MkdirAll(child, 0755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, child} {
		for _, args := range [][]string{{"init", "--quiet"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v in %s: %v\n%s", args, dir, err, output)
			}
		}
	}
	tree, err := DiscoverRepositoryTree(root, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || len(tree[0].Children) != 1 {
		t.Fatalf("expected root plus nested repository, got %+v", tree)
	}
	if tree[0].Children[0].Root != child || tree[0].Children[0].ParentKey != tree[0].Key {
		t.Fatalf("nested repository identity incorrect: %+v", tree[0].Children[0])
	}
}

func TestDiscoverRepositoryTreeFindsSiblingRepositoriesWithStableKeys(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"repo-a", "repo-b"} {
		child := filepath.Join(root, name)
		if err := os.MkdirAll(child, 0755); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("git", "-C", child, "init", "--quiet").Run(); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("git", "-C", child, "config", "user.email", "test@test.com").Run(); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command("git", "-C", child, "config", "user.name", "Test").Run(); err != nil {
			t.Fatal(err)
		}
	}

	nodes, err := DiscoverRepositoryTree(root, 1, 0)
	if err != nil {
		t.Fatalf("DiscoverRepositoryTree() error = %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("DiscoverRepositoryTree() returned %d nodes, want 2", len(nodes))
	}
	if nodes[0].Key == nodes[1].Key {
		t.Fatalf("repository keys collided: %q", nodes[0].Key)
	}
	if nodes[0].Depth != 0 || nodes[1].Depth != 0 {
		t.Fatalf("sibling depths = %d, %d; want both 0", nodes[0].Depth, nodes[1].Depth)
	}
}

func TestDiscoverRepositoryTreeReportsRepositoryWorkingState(t *testing.T) {
	repo := setupTestRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("base\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "add", "tracked.txt").Run(); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "commit", "-m", "tracked").Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "staged.txt"), []byte("staged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", repo, "add", "staged.txt").Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tracked.txt"), []byte("modified\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("untracked\n"), 0644); err != nil {
		t.Fatal(err)
	}

	tree, err := DiscoverRepositoryTree(repo, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	node := tree[0]
	if node.Type != "repository" || node.Branch == "" || node.HeadSHA == "" {
		t.Fatalf("missing repository identity: %+v", node)
	}
	if !node.Dirty || node.StagedCount != 1 || node.UnstagedCount != 1 || node.UntrackedCount != 1 {
		t.Fatalf("working state = %+v, want staged=1 unstaged=1 untracked=1 dirty", node)
	}
}
