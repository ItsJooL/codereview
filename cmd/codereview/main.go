package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/logging"
	"itsjool.com/code-review/internal/mcp"
	"itsjool.com/code-review/internal/server"
	"itsjool.com/code-review/internal/state"
)

var version = "dev"

func envOrDefault(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func envIntOrDefault(name string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", name, value, err)
	}
	return parsed, nil
}

func main() {
	port := flag.Int("port", 0, "Port to listen on (0 = random)")
	noOpen := flag.Bool("no-open", false, "Do not open browser")
	mcpMode := flag.Bool("mcp", false, "Run as MCP stdio server")
	base := flag.String("base", "", "Base branch to compare against")
	stateDir := flag.String("state-dir", "", "Custom state directory")
	targetPath := flag.String("path", "", "Path to git repository (defaults to current directory)")
	depth := flag.Int("depth", 1, "Depth for multi-repo scanning")
	defaultSubmoduleDepth, err := envIntOrDefault("CODEREVIEW_SUBMODULE_DEPTH", git.DefaultSubmoduleDepth)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	defaultMaxDiscoveryContexts, err := envIntOrDefault("CODEREVIEW_MAX_DISCOVERY_CONTEXTS", git.DefaultMaxDiscoverySize)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	submoduleDepth := flag.Int("submodule-depth", defaultSubmoduleDepth, "Maximum nested submodule depth to discover")
	maxDiscoveryContexts := flag.Int("max-discovery-contexts", defaultMaxDiscoveryContexts, "Maximum repository/worktree/submodule contexts to discover")
	repositoryKey := flag.String("repository-key", "", "Stable repository/worktree/submodule key to select from a workspace")
	outputFile := flag.String("output", "", "Write review output to file (e.g., review.md)")
	logLevel := flag.String("log-level", envOrDefault("CODEREVIEW_LOG_LEVEL", "off"), "Diagnostic log level: off, error, warn, info, or debug")
	maxGitOutput := flag.String("max-git-output", envOrDefault("CODEREVIEW_MAX_GIT_OUTPUT", "32MiB"), "Maximum buffered Git output per command (1B to 1GiB; e.g., 128MiB)")
	requestTimeout := flag.String("request-timeout", envOrDefault("CODEREVIEW_REQUEST_TIMEOUT", "5m"), "Maximum time for a Git/API operation (1s to 30m; e.g., 10m)")
	listWorktrees := flag.Bool("list-worktrees", false, "List all worktrees and exit")
	createWorktree := flag.String("create-worktree", "", "Create a new worktree for the given branch")
	worktreePath := flag.String("worktree-path", "", "Path for the new worktree (used with --create-worktree)")
	removeWorktree := flag.String("remove-worktree", "", "Remove a worktree by path")
	pruneWorktrees := flag.Bool("prune-worktrees", false, "Prune stale worktree references")
	showHelp := flag.Bool("help", false, "Show help")
	showVersion := flag.Bool("version", false, "Show version")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "codereview – Human-in-the-loop code review engine\n\n")
		fmt.Fprintf(os.Stderr, "Usage: codereview [options]\n\n")
		fmt.Fprintf(os.Stderr, "Options:\n")
		flag.PrintDefaults()
	}

	flag.Parse()
	if _, err := logging.ParseLevel(*logLevel); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	maxGitOutputLimit, err := git.ParseGitOutputSize(*maxGitOutput)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	if err := git.SetMaxGitOutputLimit(maxGitOutputLimit); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	parsedRequestTimeout, err := time.ParseDuration(*requestTimeout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: invalid request timeout %q: %v\n", *requestTimeout, err)
		os.Exit(2)
	}
	if err := server.ValidateRequestTimeout(parsedRequestTimeout); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}
	if err := git.ValidateDiscoveryLimits(git.DiscoveryLimits{RepoDepth: *depth, SubmoduleDepth: *submoduleDepth, MaxContexts: *maxDiscoveryContexts}); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(2)
	}

	if *showVersion {
		fmt.Printf("codereview %s\n", version)
		os.Exit(0)
	}

	if *showHelp {
		flag.Usage()
		os.Exit(0)
	}

	if *mcpMode {
		if err := mcp.RunMCP(context.Background(), mcp.MCPOpts{
			BaseRef:              *base,
			StateDir:             *stateDir,
			NoOpen:               *noOpen,
			LogLevel:             *logLevel,
			RequestTimeout:       parsedRequestTimeout,
			WorkspaceDepth:       *depth,
			SubmoduleDepth:       *submoduleDepth,
			MaxDiscoveryContexts: *maxDiscoveryContexts,
		}); err != nil {
			fmt.Fprintf(os.Stderr, "MCP error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	cwd := *targetPath
	if cwd == "" && len(flag.Args()) > 0 {
		cwd = flag.Args()[0]
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	repoInfo, workspaceRoot, err := resolveCLIRepositoryWithLimits(cwd, *depth, *repositoryKey, *submoduleDepth, *maxDiscoveryContexts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	if *listWorktrees {
		worktrees, err := git.DiscoverWorktrees(repoInfo.Root)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		for _, wt := range worktrees {
			status := ""
			if wt.IsDetached {
				status = " (detached)"
			}
			if wt.IsBare {
				status = " (bare)"
			}
			fmt.Printf("%s  %s  %s%s\n", wt.Path, wt.Branch, wt.HeadSHA[:min(8, len(wt.HeadSHA))], status)
		}
		os.Exit(0)
	}

	if *createWorktree != "" {
		if err := git.CreateWorktree(repoInfo.Root, *createWorktree, *worktreePath); err != nil {
			fmt.Fprintf(os.Stderr, "Error creating worktree: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Created worktree for branch '%s'\n", *createWorktree)
		os.Exit(0)
	}

	if *removeWorktree != "" {
		if err := git.RemoveWorktree(repoInfo.Root, *removeWorktree); err != nil {
			fmt.Fprintf(os.Stderr, "Error removing worktree: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Removed worktree: %s\n", *removeWorktree)
		os.Exit(0)
	}

	if *pruneWorktrees {
		if err := git.PruneWorktrees(repoInfo.Root); err != nil {
			fmt.Fprintf(os.Stderr, "Error pruning worktrees: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("Pruned stale worktree references")
		os.Exit(0)
	}

	fmt.Fprintf(os.Stderr, "Repository: %s\n", repoInfo.Root)
	fmt.Fprintf(os.Stderr, "Branch: %s\n", repoInfo.Branch)
	if repoInfo.IsWorktree {
		fmt.Fprintln(os.Stderr, "Worktree: yes")
	}

	srv := server.New(server.ServerOpts{
		Port:                 *port,
		NoOpen:               *noOpen,
		BaseRef:              *base,
		StateDir:             *stateDir,
		WorkspaceRoot:        workspaceRoot,
		WorkspaceDepth:       *depth,
		SubmoduleDepth:       *submoduleDepth,
		MaxDiscoveryContexts: *maxDiscoveryContexts,
		LogLevel:             *logLevel,
		RequestTimeout:       parsedRequestTimeout,
	}, repoInfo)

	if err := srv.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
	url := "http://" + srv.Addr()
	fmt.Fprintf(os.Stderr, "Review UI: %s\n", url)
	if !*noOpen {
		if err := mcp.OpenBrowser(srv.Addr()); err != nil {

			fmt.Fprintf(os.Stderr, "Warning: could not open browser: %v\n", err)
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigCh
		fmt.Fprintln(os.Stderr, "Shutting down...")
		srv.Shutdown(context.Background())
	}()

	payload := srv.Wait()

	md := generateMarkdown(payload)

	fmt.Print(md)

	if *outputFile != "" {
		if err := os.WriteFile(*outputFile, []byte(md), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error writing output file: %v\n", err)
			os.Exit(1)
		} else {
			fmt.Fprintf(os.Stderr, "Review written to: %s\n", *outputFile)
		}
	}

	cacheDir := *stateDir
	if cacheDir == "" {
		cacheDir = filepath.Join(os.Getenv("HOME"), ".cache", "code-review")
	}
	fmt.Fprintf(os.Stderr, "Session data: %s\n", cacheDir)
}

func resolveCLIRepository(cwd string, depth int, repositoryKey string) (*git.RepoInfo, string, error) {
	return resolveCLIRepositoryWithLimits(cwd, depth, repositoryKey, git.DefaultSubmoduleDepth, git.DefaultMaxDiscoverySize)
}

func resolveCLIRepositoryWithLimits(cwd string, depth int, repositoryKey string, submoduleDepth, maxContexts int) (*git.RepoInfo, string, error) {
	if repositoryKey == "" {
		if info, err := git.DiscoverRepo(cwd); err == nil {
			return info, "", nil
		}
	}
	workspaceRoot, err := filepath.Abs(filepath.Clean(cwd))
	if err != nil {
		return nil, "", fmt.Errorf("resolve workspace root: %w", err)
	}
	if depth < 1 {
		depth = 1
	}
	tree, _, err := git.DiscoverRepositoryTreeWithLimits(workspaceRoot, git.DiscoveryLimits{
		RepoDepth:      depth,
		SubmoduleDepth: submoduleDepth,
		MaxContexts:    maxContexts,
	})
	if err != nil {
		return nil, "", err
	}
	var node *git.RepositoryNode
	if repositoryKey != "" {
		node = findCLIRepositoryNode(tree, repositoryKey)
	} else {
		node = firstCLIRepositoryNode(tree)
	}
	if node == nil || !node.Initialized || node.Info == nil {
		return nil, "", fmt.Errorf("requested repository is not an initialized discovered workspace context")
	}
	return node.Info, workspaceRoot, nil
}

func findCLIRepositoryNode(nodes []git.RepositoryNode, key string) *git.RepositoryNode {
	for i := range nodes {
		if nodes[i].Key == key {
			return &nodes[i]
		}
		if child := findCLIRepositoryNode(nodes[i].Children, key); child != nil {
			return child
		}
	}
	return nil
}

func firstCLIRepositoryNode(nodes []git.RepositoryNode) *git.RepositoryNode {
	for i := range nodes {
		if nodes[i].Initialized && nodes[i].Info != nil && !nodes[i].IsSubmodule {
			return &nodes[i]
		}
		if child := firstCLIRepositoryNode(nodes[i].Children); child != nil {
			return child
		}
	}
	return nil
}

func generateMarkdown(payload state.ReviewPayload) string {
	var b strings.Builder

	b.WriteString("# Code Review\n\n")
	b.WriteString(fmt.Sprintf("**Verdict:** %s\n\n", payload.Verdict))

	if payload.Summary != "" {
		b.WriteString("## Summary\n\n")
		b.WriteString(payload.Summary + "\n\n")
	}

	unique := deduplicateComments(payload.Comments)
	if len(unique) > 0 {
		b.WriteString(fmt.Sprintf("## Comments (%d)\n\n", len(unique)))
		for _, c := range unique {
			b.WriteString(fmt.Sprintf("### %s:%d\n", c.FilePath, c.LineNumber))
			b.WriteString(fmt.Sprintf("**Line type:** %s\n\n", c.LineType))
			if c.CodeSnippet != "" {
				b.WriteString("```\n")
				b.WriteString(c.CodeSnippet + "\n")
				b.WriteString("```\n\n")
			}
			b.WriteString(c.Content + "\n\n")
		}
	}
	return b.String()
}

func deduplicateComments(comments []state.LineComment) []state.LineComment {
	seen := make(map[string]bool)
	unique := make([]state.LineComment, 0, len(comments))
	for _, c := range comments {
		key := fmt.Sprintf("%s:%d:%s:%s", c.FilePath, c.LineNumber, c.LineType, c.Content)
		if !seen[key] {
			seen[key] = true
			unique = append(unique, c)
		}
	}
	return unique
}
