package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/server"
	"itsjool.com/code-review/internal/state"
)

// MCPOpts holds configuration for MCP mode.
type MCPOpts struct {
	BaseRef              string
	StateDir             string
	OpenBrowser          func(string) error
	NoOpen               bool
	LogLevel             string
	RequestTimeout       time.Duration
	SubmoduleDepth       int
	WorkspaceDepth       int
	MaxDiscoveryContexts int
}

// MCPContractVersion is the version of the hitl_review tool input and result
// contracts. Omitted input versions are treated as this version for existing
// clients; unsupported explicit versions are rejected.
const MCPContractVersion = 1

var (
	reviewInProgress atomic.Bool
)

// RunMCP starts the MCP server and handles tool calls.
func RunMCP(ctx context.Context, opts MCPOpts) error {
	return runMCPWithIO(ctx, opts, os.Stdin, os.Stdout)
}

func runMCPWithIO(ctx context.Context, opts MCPOpts, reader io.Reader, writer io.Writer) error {
	if opts.SubmoduleDepth == 0 {
		opts.SubmoduleDepth = git.DefaultSubmoduleDepth
	}
	if opts.MaxDiscoveryContexts == 0 {
		opts.MaxDiscoveryContexts = git.DefaultMaxDiscoverySize
	}
	mcpCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	srv := NewWithIO(reader, writer)
	runs := newReviewRunManager(mcpCtx, opts, srv)

	handler := func(reqCtx context.Context, req Request) HandlerResult {
		switch req.Method {
		case "initialize":
			return HandlerResult{
				Result: map[string]interface{}{
					"protocolVersion": "2024-11-05",
					"capabilities": map[string]interface{}{
						"tools": map[string]interface{}{},
					},
					"serverInfo": map[string]interface{}{
						"name":    "code-review",
						"version": "1.0.0",
					},
				},
			}

		case "notifications/initialized":
			return HandlerResult{IsNil: true}

		case "tools/list":
			return HandlerResult{
				Result: map[string]interface{}{
					"tools": []map[string]interface{}{
						{
							"name":        "hitl_review",
							"description": "Opens an interactive code review interface for the user to inspect diffs, test changes, and submit structured feedback.",
							"inputSchema": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"contractVersion": map[string]interface{}{
										"type":        "integer",
										"const":       MCPContractVersion,
										"description": "MCP workspace input contract version. Use 1.",
									},
									"workingDirectory": map[string]interface{}{
										"type":        "string",
										"description": "Absolute path to the git repository to review.",
									},
									"workspaceRoot": map[string]interface{}{
										"type":        "string",
										"description": "Absolute workspace root used for bounded repository discovery.",
									},
									"repositoryKey": map[string]interface{}{
										"type":        "string",
										"description": "Stable key of an initialized repository context returned by workspace discovery.",
									},
									"includeSubmodules": map[string]interface{}{
										"type":        "boolean",
										"description": "Whether initialized submodule contexts can be selected.",
									},
									"baseBranch": map[string]interface{}{
										"type":        "string",
										"description": "Base branch to compare against.",
									},
									"baseRef": map[string]interface{}{
										"type":        "string",
										"description": "Exact base ref or commit to compare against; preferred over baseBranch.",
									},
									"headRef": map[string]interface{}{
										"type":        "string",
										"description": "Optional exact head ref or commit. Defaults to HEAD.",
									},
									"comparisonMode": map[string]interface{}{
										"type":        "string",
										"enum":        []string{"base_to_head", "merge_base", "working_tree"},
										"description": "Comparison semantics for the frozen review snapshot.",
									},
									"includeWorkingTree": map[string]interface{}{
										"type":        "boolean",
										"description": "Include staged, unstaged, and untracked changes in the review target.",
									},
									"depth": map[string]interface{}{
										"type":        "integer",
										"minimum":     0,
										"description": "Maximum nested workspace repository depth.",
									},
									"maxContexts": map[string]interface{}{
										"type":        "integer",
										"minimum":     1,
										"description": "Maximum repository/worktree/submodule contexts to discover.",
									},
									"message": map[string]interface{}{
										"type":        "string",
										"description": "Summary from the AI agent.",
									},
									"paths": map[string]interface{}{
										"type":        "array",
										"items":       map[string]interface{}{"type": "string"},
										"description": "Optional repository-relative paths to review.",
									},
									"pathspecs": map[string]interface{}{
										"type":        "array",
										"items":       map[string]interface{}{"type": "string"},
										"description": "Optional repository-relative files, directories, or glob pathspecs.",
									},
								},
							},
							"outputSchema": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"schemaVersion":      map[string]interface{}{"type": "integer", "const": MCPContractVersion},
									"reviewRunId":        map[string]interface{}{"type": "string"},
									"workspaceRoot":      map[string]interface{}{"type": "string"},
									"contextKey":         map[string]interface{}{"type": "string"},
									"baseRef":            map[string]interface{}{"type": "string"},
									"headRef":            map[string]interface{}{"type": "string"},
									"comparisonMode":     map[string]interface{}{"type": "string"},
									"includeWorkingTree": map[string]interface{}{"type": "boolean"},
									"pointA":             map[string]interface{}{"type": "string"},
									"pointB":             map[string]interface{}{"type": "string"},
									"snapshotDigest":     map[string]interface{}{"type": "string"},
									"status":             map[string]interface{}{"type": "string", "enum": []string{"completed", "cancelled"}},
									"cancellationReason": map[string]interface{}{"type": "string"},
									"verdict":            map[string]interface{}{"type": "string"},
									"summary":            map[string]interface{}{"type": "string"},
									"agentMessage":       map[string]interface{}{"type": "string"},
									"repo":               map[string]interface{}{"type": "string"},
									"iteration":          map[string]interface{}{"type": "integer"},
									"filesReviewed":      map[string]interface{}{"type": "integer"},
									"coverage": map[string]interface{}{
										"type": "object",
										"properties": map[string]interface{}{
											"reviewedFileKeys": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
											"reviewedFiles":    map[string]interface{}{"type": "integer"},
										},
									},
									"findings": map[string]interface{}{
										"type": "array",
										"items": map[string]interface{}{
											"type": "object",
											"properties": map[string]interface{}{
												"filePath":    map[string]interface{}{"type": "string"},
												"repo":        map[string]interface{}{"type": "string"},
												"lineNumber":  map[string]interface{}{"type": "integer"},
												"lineType":    map[string]interface{}{"type": "string", "enum": []string{"old", "new", "block"}},
												"comment":     map[string]interface{}{"type": "string"},
												"codeSnippet": map[string]interface{}{"type": "string"},
											},
										},
									},
									"markdown":           map[string]interface{}{"type": "string"},
									"requestedPathspecs": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
								},
							},
						},
						{
							"name":        "hitl_discover_contexts",
							"description": "Lists bounded repository, worktree, and submodule review contexts before starting a review.",
							"inputSchema": map[string]interface{}{
								"type": "object",
								"properties": map[string]interface{}{
									"contractVersion":   map[string]interface{}{"type": "integer", "const": MCPContractVersion},
									"workingDirectory":  map[string]interface{}{"type": "string"},
									"workspaceRoot":     map[string]interface{}{"type": "string"},
									"includeSubmodules": map[string]interface{}{"type": "boolean"},
									"depth":             map[string]interface{}{"type": "integer", "minimum": 0},
									"maxContexts":       map[string]interface{}{"type": "integer", "minimum": 1},
								},
							},
							"outputSchema": map[string]interface{}{"type": "object"},
						},
						{
							"name":         "hitl_review_start",
							"description":  "Starts an interactive review and returns immediately with a review run ID and URL.",
							"inputSchema":  reviewInputSchema(),
							"outputSchema": lifecycleOutputSchema(),
						},
						{
							"name":         "hitl_review_status",
							"description":  "Gets the status and final result of a review run.",
							"inputSchema":  map[string]interface{}{"type": "object", "required": []string{"reviewRunId"}, "properties": map[string]interface{}{"reviewRunId": map[string]interface{}{"type": "string"}}},
							"outputSchema": lifecycleOutputSchema(),
						},
						{
							"name":         "hitl_review_cancel",
							"description":  "Cancels one active review run and releases its server.",
							"inputSchema":  map[string]interface{}{"type": "object", "required": []string{"reviewRunId"}, "properties": map[string]interface{}{"reviewRunId": map[string]interface{}{"type": "string"}}},
							"outputSchema": lifecycleOutputSchema(),
						},
						{
							"name":         "hitl_review_resume",
							"description":  "Reopens the browser for an awaiting review run after a browser close or lost tab.",
							"inputSchema":  map[string]interface{}{"type": "object", "required": []string{"reviewRunId"}, "properties": map[string]interface{}{"reviewRunId": map[string]interface{}{"type": "string"}}},
							"outputSchema": lifecycleOutputSchema(),
						},
					},
				},
			}

		case "tools/call":
			name := ""
			if params, ok := req.Params.(map[string]interface{}); ok {
				name, _ = params["name"].(string)
			}
			if name == "hitl_review_start" || name == "hitl_review_status" || name == "hitl_review_cancel" || name == "hitl_review_resume" {
				return handleLifecycleToolCall(reqCtx, req, runs)
			}
			return handleToolCall(reqCtx, req, opts, srv)

		default:
			return HandlerResult{
				Error: &RPCError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
			}
		}
	}

	err := srv.Run(mcpCtx, handler)
	srv.Wait()
	runs.cancelAll()
	return err
}

func reviewInputSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"contractVersion":    map[string]interface{}{"type": "integer", "const": MCPContractVersion},
			"workingDirectory":   map[string]interface{}{"type": "string"},
			"workspaceRoot":      map[string]interface{}{"type": "string"},
			"repositoryKey":      map[string]interface{}{"type": "string"},
			"includeSubmodules":  map[string]interface{}{"type": "boolean"},
			"baseRef":            map[string]interface{}{"type": "string"},
			"headRef":            map[string]interface{}{"type": "string"},
			"comparisonMode":     map[string]interface{}{"type": "string", "enum": []string{"base_to_head", "merge_base", "working_tree"}},
			"includeWorkingTree": map[string]interface{}{"type": "boolean"},
			"depth":              map[string]interface{}{"type": "integer", "minimum": 0},
			"maxContexts":        map[string]interface{}{"type": "integer", "minimum": 1},
			"message":            map[string]interface{}{"type": "string"},
			"pathspecs":          map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
			"paths":              map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		},
	}
}

func lifecycleOutputSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"reviewRunId": map[string]interface{}{"type": "string"},
		"status":      map[string]interface{}{"type": "string", "enum": []string{runPending, runAwaitingUser, runCompleted, runCancelled, runFailed}},
		"reviewUrl":   map[string]interface{}{"type": "string"},
		"result":      map[string]interface{}{"type": "object"},
		"error":       map[string]interface{}{"type": "string"},
	}}
}

func handleToolCall(ctx context.Context, req Request, opts MCPOpts, mcpSrv *Server) HandlerResult {
	params, ok := req.Params.(map[string]interface{})
	if !ok {
		return HandlerResult{
			Result: map[string]interface{}{
				"content": []map[string]interface{}{
					{"type": "text", "text": "error: invalid params"},
				},
				"isError": true,
			},
		}
	}
	name, _ := params["name"].(string)
	if name == "hitl_discover_contexts" {
		arguments := params
		if nested, nestedOK := params["arguments"].(map[string]interface{}); nestedOK {
			arguments = nested
		}
		return handleDiscoverContexts(ctx, arguments, opts)
	}
	if name != "" && name != "hitl_review" {
		return HandlerResult{
			Result: map[string]interface{}{
				"content": []map[string]interface{}{{"type": "text", "text": "error: unknown tool: " + name}},
				"isError": true,
			},
		}
	}
	arguments := params
	if nested, ok := params["arguments"].(map[string]interface{}); ok {
		arguments = nested
	}
	if err := validateContractVersion(arguments["contractVersion"]); err != nil {
		return toolError("error: " + err.Error())
	}

	if !reviewInProgress.CompareAndSwap(false, true) {
		return toolError("error: review already in progress. Use the lifecycle tools for independent runs.")
	}
	defer reviewInProgress.Store(false)

	request, err := parseReviewRequest(arguments, opts)
	if err != nil {
		return toolError("error: " + err.Error())
	}

	repoInfo, resolvedWorkspaceRoot, err := resolveReviewRepositoryWithDepth(ctx, request.WorkingDirectory, request.WorkspaceRoot, request.RepositoryKey, request.IncludeSubmodules, opts.SubmoduleDepth, request.WorkspaceDepth, request.MaxContexts)
	if err != nil {
		return toolError(fmt.Sprintf("error: %v", err))
	}
	request.SelectedContextKey = request.RepositoryKey
	if request.SelectedContextKey == "" {
		request.SelectedContextKey = git.ReviewContextKey(*repoInfo)
	}

	httpSrv := server.New(server.ServerOpts{
		Port:                 0,
		NoOpen:               opts.NoOpen,
		BaseRef:              request.BaseRef,
		StateDir:             opts.StateDir,
		ReviewPaths:          request.Pathspecs,
		AgentMessage:         request.Message,
		WorkspaceRoot:        resolvedWorkspaceRoot,
		WorkspaceDepth:       request.WorkspaceDepth,
		SubmoduleDepth:       opts.SubmoduleDepth,
		MaxDiscoveryContexts: request.MaxContexts,
		LogLevel:             opts.LogLevel,
		RequestTimeout:       opts.RequestTimeout,
		HeadRef:              request.HeadRef,
		ComparisonMode:       request.ComparisonMode,
		IncludeWorkingTree:   request.IncludeWorkingTree,
	}, repoInfo)

	if err := httpSrv.Start(); err != nil {
		return HandlerResult{
			Result: map[string]interface{}{
				"content": []map[string]interface{}{
					{"type": "text", "text": fmt.Sprintf("server error: %v", err)},
				},
				"isError": true,
			},
		}
	}
	defer func() {
		_ = httpSrv.Shutdown(context.Background())
	}()
	snapshot, err := httpSrv.ComparisonSnapshot(ctx)
	if err != nil {
		return toolError(fmt.Sprintf("error: capture comparison snapshot: %v", err))
	}

	if !opts.NoOpen {
		var openErr error
		if opts.OpenBrowser != nil {
			openErr = opts.OpenBrowser(httpSrv.Addr())
		} else {
			openErr = openBrowser(httpSrv.Addr())
		}
		if openErr != nil {
			return toolError(fmt.Sprintf("error: open browser: %v", openErr))
		}
	}

	progressToken := req.Meta["progressToken"]
	if progressToken == nil {
		if requestKey := requestIDKey(req.ID); requestKey != "" {
			progressToken = "review-" + requestKey
		} else {
			progressToken = fmt.Sprintf("review-%d", time.Now().UnixMilli())
		}
	}
	mcpSrv.SendProgress(progressToken, 0)
	startedWaiting := time.Now()
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				progress := int(time.Since(startedWaiting) / (30 * time.Second) * 10)
				if progress > 99 {
					progress = 99
				}
				mcpSrv.SendProgress(progressToken, progress)
			}
		}
	}()

	payload := httpSrv.WaitWithContext(ctx)
	if payload.Verdict == state.VerdictCancelled {
		_ = httpSrv.Shutdown(context.Background())
	}
	close(done)

	session, err := httpSrv.Store().LoadSession()
	if err != nil {
		return HandlerResult{
			Result: map[string]interface{}{
				"content": []map[string]interface{}{{"type": "text", "text": fmt.Sprintf("error: load review session: %v", err)}},
				"isError": true,
			},
		}
	}
	status := "completed"
	cancellationReason := ""
	if payload.Verdict == state.VerdictCancelled {
		status = "cancelled"
		if ctx.Err() != nil {
			cancellationReason = "request_cancelled"
		} else {
			cancellationReason = "browser_closed"
		}
	}
	runID := "sync-review"
	if session != nil && session.ReviewRunID != "" {
		runID = session.ReviewRunID
	}
	reviewResult := buildReviewResult(runID, repoInfo, resolvedWorkspaceRoot, snapshot, request, payload, session, status, cancellationReason)

	resultJSON, _ := json.Marshal(reviewResult)

	return HandlerResult{
		Result: map[string]interface{}{
			"structuredContent": reviewResult,
			"content": []map[string]interface{}{
				{"type": "text", "text": string(resultJSON)},
				{"type": "text", "text": formatMarkdown(payload)},
			},
		},
	}
}

func resolveReviewRepository(ctx context.Context, workingDir, workspaceRoot, repositoryKey string, includeSubmodules bool) (*git.RepoInfo, string, error) {
	return resolveReviewRepositoryWithLimits(ctx, workingDir, workspaceRoot, repositoryKey, includeSubmodules, git.DefaultSubmoduleDepth, git.DefaultMaxDiscoverySize)
}

func resolveReviewRepositoryWithLimits(ctx context.Context, workingDir, workspaceRoot, repositoryKey string, includeSubmodules bool, configuredSubmoduleDepth, maxContexts int) (*git.RepoInfo, string, error) {
	return resolveReviewRepositoryWithDepth(ctx, workingDir, workspaceRoot, repositoryKey, includeSubmodules, configuredSubmoduleDepth, 1, maxContexts)
}

func resolveReviewRepositoryWithDepth(ctx context.Context, workingDir, workspaceRoot, repositoryKey string, includeSubmodules bool, configuredSubmoduleDepth, workspaceDepth, maxContexts int) (*git.RepoInfo, string, error) {
	if workspaceRoot == "" {
		info, err := git.DiscoverRepoContext(ctx, workingDir)
		if err != nil {
			return nil, "", err
		}
		if repositoryKey != "" && repositoryKey != git.ReviewContextKey(*info) {
			return nil, "", fmt.Errorf("repository key does not match working directory")
		}
		return info, "", nil
	}

	root, err := filepath.Abs(filepath.Clean(workspaceRoot))
	if err != nil {
		return nil, "", fmt.Errorf("resolve workspace root: %w", err)
	}
	submoduleDepth := 0
	if includeSubmodules {
		submoduleDepth = configuredSubmoduleDepth
	}
	tree, _, err := git.DiscoverRepositoryTreeWithLimitsContext(ctx, root, git.DiscoveryLimits{
		RepoDepth:      workspaceDepth,
		SubmoduleDepth: submoduleDepth,
		MaxContexts:    maxContexts,
	})
	if err != nil {
		return nil, "", err
	}
	var selected *git.RepositoryNode
	if repositoryKey != "" {
		selected = findReviewRepositoryNode(tree, repositoryKey)
	} else if direct, directErr := git.DiscoverRepoContext(ctx, workingDir); directErr == nil {
		selected = findReviewRepositoryNodeByRoot(tree, direct.Root)
	} else {
		return nil, "", fmt.Errorf("working directory %q is not inside workspace %q; specify a discovered repositoryKey", workingDir, root)
	}
	if selected == nil || !selected.Initialized || selected.Info == nil {
		return nil, "", fmt.Errorf("requested repository is not an initialized discovered workspace context")
	}
	return selected.Info, root, nil
}

func findReviewRepositoryNode(nodes []git.RepositoryNode, key string) *git.RepositoryNode {
	for i := range nodes {
		if nodes[i].Key == key {
			return &nodes[i]
		}
		if child := findReviewRepositoryNode(nodes[i].Children, key); child != nil {
			return child
		}
	}
	return nil
}

func findReviewRepositoryNodeByRoot(nodes []git.RepositoryNode, root string) *git.RepositoryNode {
	for i := range nodes {
		if filepath.Clean(nodes[i].Root) == filepath.Clean(root) {
			return &nodes[i]
		}
		if child := findReviewRepositoryNodeByRoot(nodes[i].Children, root); child != nil {
			return child
		}
	}
	return nil
}

func firstInitializedReviewRepositoryNode(nodes []git.RepositoryNode) *git.RepositoryNode {
	for i := range nodes {
		if nodes[i].Initialized && nodes[i].Info != nil && !nodes[i].IsSubmodule {
			return &nodes[i]
		}
		if child := firstInitializedReviewRepositoryNode(nodes[i].Children); child != nil {
			return child
		}
	}
	return nil
}

func openBrowser(addr string) error {
	url := fmt.Sprintf("http://%s", addr)
	launchers := browserLaunchers(runtime.GOOS, os.Getenv("BROWSER"))
	var failures []string
	for _, launcher := range launchers {
		if _, err := exec.LookPath(launcher[0]); err != nil {
			continue
		}
		if err := startBrowserLauncher(launcher, url); err == nil {
			return nil
		} else {
			failures = append(failures, fmt.Sprintf("%s: %v", launcher[0], err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("all browser launchers failed (%s)", strings.Join(failures, "; "))
	}
	return fmt.Errorf("no browser launcher found for %s; install xdg-open or set BROWSER", runtime.GOOS)
}

// OpenBrowser exposes the platform-aware desktop launcher to the normal CLI
// as well as MCP mode. Keeping one implementation prevents the two entry
// points from drifting apart.
func OpenBrowser(addr string) error {
	return openBrowser(addr)
}

func browserLaunchers(platform, browser string) [][]string {
	launchers := make([][]string, 0, 3)
	if browser = strings.TrimSpace(browser); browser != "" {
		launchers = append(launchers, strings.Fields(browser))
	}
	switch platform {
	case "linux":
		launchers = append(launchers, []string{"xdg-open"}, []string{"gio", "open"})
	case "darwin":
		launchers = append(launchers, []string{"open"})
	case "windows":
		launchers = append(launchers, []string{"rundll32", "url.dll,FileProtocolHandler"})
	}
	return launchers
}

func startBrowserLauncher(launcher []string, url string) error {
	if len(launcher) == 0 {
		return fmt.Errorf("empty browser launcher")
	}
	args := make([]string, 0, len(launcher))
	placeholder := false
	for _, arg := range launcher[1:] {
		if arg == "%s" {
			args = append(args, url)
			placeholder = true
		} else {
			args = append(args, arg)
		}
	}
	if !placeholder {
		args = append(args, url)
	}
	cmd := exec.Command(launcher[0], args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return nil
	}
}

func toolError(message string) HandlerResult {
	return HandlerResult{Result: map[string]interface{}{
		"content": []map[string]interface{}{{"type": "text", "text": message}},
		"isError": true,
	}}
}

func validateContractVersion(raw interface{}) error {
	if raw == nil {
		return nil
	}
	version, ok := raw.(float64)
	if !ok {
		if integer, ok := raw.(int); ok {
			version = float64(integer)
		} else {
			return fmt.Errorf("contractVersion must be integer %d", MCPContractVersion)
		}
	}
	if version != MCPContractVersion {
		return fmt.Errorf("unsupported contractVersion %v; supported version is %d", raw, MCPContractVersion)
	}
	return nil
}

func validateReviewPaths(paths []string) error {
	return git.ValidatePathspecs(paths)
}

func formatMarkdown(payload state.ReviewPayload) string {
	md := fmt.Sprintf("## Review: %s\n\n", payload.Verdict)
	if payload.Summary != "" {
		md += payload.Summary + "\n\n"
	}
	if len(payload.Comments) > 0 {
		md += "### Findings\n\n"
		for _, c := range payload.Comments {
			md += fmt.Sprintf("- **%s:%d** (%s): %s\n", c.FilePath, c.LineNumber, c.LineType, c.Content)
		}
	}
	return md
}
