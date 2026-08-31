package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/server"
	"itsjool.com/code-review/internal/state"
)

const (
	runPending      = "pending"
	runAwaitingUser = "awaiting_user"
	runCompleted    = "completed"
	runCancelled    = "cancelled"
	runFailed       = "failed"
)

type reviewRequest struct {
	WorkingDirectory   string
	WorkspaceRoot      string
	RepositoryKey      string
	IncludeSubmodules  bool
	BaseRef            string
	HeadRef            string
	ComparisonMode     string
	IncludeWorkingTree bool
	Message            string
	Pathspecs          []string
	WorkspaceDepth     int
	MaxContexts        int
	SelectedContextKey string
}

type reviewRun struct {
	mu            sync.RWMutex
	id            string
	ctx           context.Context
	request       reviewRequest
	status        string
	reviewURL     string
	server        *server.Server
	cancel        context.CancelFunc
	result        *state.CodeReviewResult
	err           string
	cancelReason  string
	snapshot      git.ComparisonSnapshot
	repo          *git.RepoInfo
	workspaceRoot string
	startedAt     time.Time
}

type reviewRunManager struct {
	mu     sync.RWMutex
	runs   map[string]*reviewRun
	parent context.Context
	opts   MCPOpts
	mcp    *Server
}

func newReviewRunManager(parent context.Context, opts MCPOpts, mcp *Server) *reviewRunManager {
	return &reviewRunManager{runs: make(map[string]*reviewRun), parent: parent, opts: opts, mcp: mcp}
}

func (m *reviewRunManager) start(arguments map[string]interface{}) (map[string]interface{}, error) {
	request, err := parseReviewRequest(arguments, m.opts)
	if err != nil {
		return nil, err
	}
	repoInfo, resolvedRoot, err := resolveReviewRepositoryWithDepth(m.parent, request.WorkingDirectory, request.WorkspaceRoot, request.RepositoryKey, request.IncludeSubmodules, m.opts.SubmoduleDepth, request.WorkspaceDepth, request.MaxContexts)
	if err != nil {
		return nil, err
	}
	request.SelectedContextKey = request.RepositoryKey
	if request.SelectedContextKey == "" {
		request.SelectedContextKey = git.ReviewContextKey(*repoInfo)
	}
	id, err := newRunID()
	if err != nil {
		return nil, fmt.Errorf("create review run id: %w", err)
	}
	runCtx, cancel := context.WithCancel(m.parent)
	serverOpts := server.ServerOpts{
		Port:                 0,
		NoOpen:               m.opts.NoOpen,
		NoAutoShutdown:       true,
		BaseRef:              request.BaseRef,
		StateDir:             runStateDir(m.opts.StateDir, id),
		ReviewPaths:          request.Pathspecs,
		AgentMessage:         request.Message,
		WorkspaceRoot:        resolvedRoot,
		WorkspaceDepth:       request.WorkspaceDepth,
		SubmoduleDepth:       m.opts.SubmoduleDepth,
		MaxDiscoveryContexts: request.MaxContexts,
		LogLevel:             m.opts.LogLevel,
		RequestTimeout:       m.opts.RequestTimeout,
		HeadRef:              request.HeadRef,
		ComparisonMode:       request.ComparisonMode,
		IncludeWorkingTree:   request.IncludeWorkingTree,
	}
	httpServer := server.New(serverOpts, repoInfo)
	if err := httpServer.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start review server: %w", err)
	}
	snapshot, err := httpServer.ComparisonSnapshot(runCtx)
	if err != nil {
		_ = httpServer.Shutdown(context.Background())
		cancel()
		return nil, fmt.Errorf("capture comparison snapshot: %w", err)
	}
	run := &reviewRun{id: id, ctx: runCtx, request: request, status: runAwaitingUser, reviewURL: "http://" + httpServer.Addr(), server: httpServer, cancel: cancel, startedAt: time.Now(), snapshot: snapshot, repo: repoInfo, workspaceRoot: resolvedRoot}
	m.mu.Lock()
	m.runs[id] = run
	m.mu.Unlock()
	go m.await(run, repoInfo, resolvedRoot, snapshot)
	if !m.opts.NoOpen {
		if err := m.open(run.reviewURL); err != nil {
			m.cancelRun(run, "browser_open_failed")
			return nil, fmt.Errorf("open browser: %w", err)
		}
	}
	return runSummary(run), nil
}

func (m *reviewRunManager) await(run *reviewRun, repoInfo *git.RepoInfo, workspaceRoot string, snapshot git.ComparisonSnapshot) {
	payload := run.server.WaitWithContext(runContext(run))
	status := runCompleted
	reason := ""
	if payload.Verdict == state.VerdictCancelled {
		status = runCancelled
		run.mu.RLock()
		reason = run.cancelReason
		run.mu.RUnlock()
		if reason == "" && runContext(run).Err() != nil {
			reason = "request_cancelled"
		} else if reason == "" {
			reason = "browser_closed"
		}
	}
	session, err := run.server.Store().LoadSession()
	if err != nil {
		m.finish(run, runFailed, nil, err.Error())
		return
	}
	result := buildReviewResult(run.id, repoInfo, workspaceRoot, snapshot, run.request, payload, session, status, reason)
	m.finish(run, status, &result, "")
	if status != runAwaitingUser {
		_ = run.server.Shutdown(context.Background())
	}
}

func (m *reviewRunManager) finish(run *reviewRun, status string, result *state.CodeReviewResult, errText string) {
	run.mu.Lock()
	run.status = status
	run.result = result
	run.err = errText
	run.mu.Unlock()
}

func (m *reviewRunManager) open(url string) error {
	if m.opts.OpenBrowser != nil {
		return m.opts.OpenBrowser(url)
	}
	return openBrowser(url)
}

func (m *reviewRunManager) cancelRun(run *reviewRun, reason string) {
	run.mu.Lock()
	if run.status == runCompleted || run.status == runCancelled || run.status == runFailed {
		run.mu.Unlock()
		return
	}
	run.status = runCancelled
	run.cancelReason = reason
	run.mu.Unlock()
	run.cancel()
	_ = run.server.Shutdown(context.Background())
	_ = reason
}

func (m *reviewRunManager) get(id string) (*reviewRun, error) {
	m.mu.RLock()
	run := m.runs[id]
	m.mu.RUnlock()
	if run == nil {
		return nil, fmt.Errorf("review run %q not found", id)
	}
	return run, nil
}

func (m *reviewRunManager) cancelAll() {
	m.mu.RLock()
	runs := make([]*reviewRun, 0, len(m.runs))
	for _, run := range m.runs {
		runs = append(runs, run)
	}
	m.mu.RUnlock()
	for _, run := range runs {
		m.cancelRun(run, "mcp_shutdown")
	}
}

func (m *reviewRunManager) status(id string) (map[string]interface{}, error) {
	run, err := m.get(id)
	if err != nil {
		return nil, err
	}
	return runSummary(run), nil
}

func (m *reviewRunManager) cancel(id string) (map[string]interface{}, error) {
	run, err := m.get(id)
	if err != nil {
		return nil, err
	}
	m.cancelRun(run, "requested")
	return runSummary(run), nil
}

func (m *reviewRunManager) resume(id string) (map[string]interface{}, error) {
	run, err := m.get(id)
	if err != nil {
		return nil, err
	}
	run.mu.RLock()
	status := run.status
	url := run.reviewURL
	run.mu.RUnlock()
	if status != runAwaitingUser {
		return nil, fmt.Errorf("review run %q is %s and cannot be resumed", id, status)
	}
	if !m.opts.NoOpen {
		if err := m.open(url); err != nil {
			return nil, fmt.Errorf("open browser: %w", err)
		}
	}
	return runSummary(run), nil
}

func runSummary(run *reviewRun) map[string]interface{} {
	run.mu.RLock()
	defer run.mu.RUnlock()
	contextKey := run.request.SelectedContextKey
	if contextKey == "" {
		contextKey = run.snapshot.ContextKey
	}
	result := map[string]interface{}{"reviewRunId": run.id, "status": run.status, "reviewUrl": run.reviewURL, "startedAt": run.startedAt.UTC().Format(time.RFC3339), "contextKey": contextKey, "baseRef": run.snapshot.BaseRef, "headRef": run.snapshot.HeadRef, "pointA": run.snapshot.BaseSHA, "pointB": run.snapshot.HeadSHA, "snapshotDigest": run.snapshot.ID, "includeWorkingTree": run.snapshot.IncludeWorkingTree}
	if run.err != "" {
		result["error"] = run.err
	}
	if run.result != nil {
		result["result"] = run.result
	}
	return result
}

func runContext(run *reviewRun) context.Context {
	return run.ctx
}

func parseReviewRequest(arguments map[string]interface{}, opts MCPOpts) (reviewRequest, error) {
	if err := validateContractVersion(arguments["contractVersion"]); err != nil {
		return reviewRequest{}, err
	}
	workingDir, _ := arguments["workingDirectory"].(string)
	if workingDir == "" {
		workingDir, _ = os.Getwd()
	}
	request := reviewRequest{WorkingDirectory: workingDir, IncludeSubmodules: boolArgument(arguments, "includeSubmodules"), WorkspaceDepth: opts.WorkspaceDepth, MaxContexts: opts.MaxDiscoveryContexts}
	request.WorkspaceRoot, _ = arguments["workspaceRoot"].(string)
	request.RepositoryKey, _ = arguments["repositoryKey"].(string)
	request.BaseRef, _ = arguments["baseRef"].(string)
	if request.BaseRef == "" {
		request.BaseRef, _ = arguments["baseBranch"].(string)
	}
	if request.BaseRef == "" {
		request.BaseRef = opts.BaseRef
	}
	request.HeadRef, _ = arguments["headRef"].(string)
	request.ComparisonMode, _ = arguments["comparisonMode"].(string)
	request.IncludeWorkingTree = request.ComparisonMode == "" || request.ComparisonMode == "working_tree"
	if value, ok := arguments["includeWorkingTree"].(bool); ok {
		request.IncludeWorkingTree = value
	}
	request.Message, _ = arguments["message"].(string)
	request.Pathspecs = stringArguments(arguments, "pathspecs")
	request.Pathspecs = append(request.Pathspecs, stringArguments(arguments, "paths")...)
	if err := git.ValidatePathspecs(request.Pathspecs); err != nil {
		return reviewRequest{}, err
	}
	if raw, ok := numberArgument(arguments, "depth"); ok {
		request.WorkspaceDepth = int(raw)
	}
	if request.WorkspaceDepth <= 0 {
		request.WorkspaceDepth = 1
	}
	if raw, ok := numberArgument(arguments, "maxContexts"); ok {
		request.MaxContexts = int(raw)
	}
	if request.MaxContexts <= 0 {
		request.MaxContexts = git.DefaultMaxDiscoverySize
	}
	if request.ComparisonMode != "" && request.ComparisonMode != "base_to_head" && request.ComparisonMode != "merge_base" && request.ComparisonMode != "working_tree" {
		return reviewRequest{}, fmt.Errorf("unsupported comparisonMode %q", request.ComparisonMode)
	}
	if !request.IncludeWorkingTree && request.ComparisonMode == "" {
		request.ComparisonMode = "base_to_head"
	}
	return request, nil
}

func buildReviewResult(runID string, repoInfo *git.RepoInfo, workspaceRoot string, snapshot git.ComparisonSnapshot, request reviewRequest, payload state.ReviewPayload, session *state.ReviewSession, status, cancellationReason string) state.CodeReviewResult {
	iteration := 1
	if session != nil && session.Iteration > 0 {
		iteration = session.Iteration
	}
	reviewedKeys := make([]string, 0, len(payload.ReviewedFiles))
	for key := range payload.ReviewedFiles {
		reviewedKeys = append(reviewedKeys, key)
	}
	sort.Strings(reviewedKeys)
	result := state.CodeReviewResult{
		SchemaVersion: MCPContractVersion, ReviewRunID: runID, WorkspaceRoot: workspaceRoot,
		ContextKey: request.SelectedContextKey, BaseRef: snapshot.BaseRef, HeadRef: snapshot.HeadRef,
		ComparisonMode: snapshot.ComparisonMode, IncludeWorkingTree: snapshot.IncludeWorkingTree,
		PointA: snapshot.BaseSHA, PointB: snapshot.HeadSHA, SnapshotDigest: snapshot.ID,
		Verdict: payload.Verdict, Status: status, CancellationReason: cancellationReason,
		Summary: payload.Summary, AgentMessage: request.Message, Repo: repoInfo.Root,
		Iteration: iteration, FilesReviewed: len(reviewedKeys),
		Coverage: state.ReviewCoverage{ReviewedFileKeys: reviewedKeys, ReviewedFiles: len(reviewedKeys)},
		Findings: make([]state.Finding, 0, len(payload.Comments)), Markdown: formatMarkdown(payload),
		RequestedPathspecs: append([]string(nil), request.Pathspecs...),
	}
	for _, comment := range payload.Comments {
		result.Findings = append(result.Findings, state.Finding{FilePath: comment.FilePath, Repo: comment.Repo, LineNumber: comment.LineNumber, LineType: comment.LineType, Comment: comment.Content, CodeSnippet: comment.CodeSnippet})
	}
	return result
}

func newRunID() (string, error) {
	var data [12]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return "run-" + hex.EncodeToString(data[:]), nil
}

func runStateDir(base, id string) string {
	if base == "" {
		base = filepath.Join(os.TempDir(), "code-review-mcp-runs")
	}
	return filepath.Join(base, id)
}

func boolArgument(arguments map[string]interface{}, key string) bool {
	value, _ := arguments[key].(bool)
	return value
}

func numberArgument(arguments map[string]interface{}, key string) (float64, bool) {
	switch value := arguments[key].(type) {
	case float64:
		return value, true
	case int:
		return float64(value), true
	default:
		return 0, false
	}
}

func stringArguments(arguments map[string]interface{}, key string) []string {
	var result []string
	switch values := arguments[key].(type) {
	case []interface{}:
		for _, value := range values {
			if item, ok := value.(string); ok && item != "" {
				result = append(result, item)
			}
		}
	case []string:
		result = append(result, values...)
	}
	return result
}

func lifecycleToolResult(result map[string]interface{}) HandlerResult {
	data, err := json.Marshal(result)
	if err != nil {
		return toolError("error: encode lifecycle result")
	}
	return HandlerResult{Result: map[string]interface{}{"structuredContent": result, "content": []map[string]interface{}{{"type": "text", "text": string(data)}}}}
}

func handleLifecycleToolCall(ctx context.Context, req Request, manager *reviewRunManager) HandlerResult {
	params, ok := req.Params.(map[string]interface{})
	if !ok {
		return toolError("error: invalid params")
	}
	arguments := params
	if nested, nestedOK := params["arguments"].(map[string]interface{}); nestedOK {
		arguments = nested
	}
	name, _ := params["name"].(string)
	if name == "" {
		name, _ = arguments["tool"].(string)
	}
	switch name {
	case "hitl_review_start":
		result, err := manager.start(arguments)
		if err != nil {
			return toolError("error: " + err.Error())
		}
		return lifecycleToolResult(result)
	case "hitl_review_status":
		id, _ := arguments["reviewRunId"].(string)
		result, err := manager.status(id)
		if err != nil {
			return toolError("error: " + err.Error())
		}
		return lifecycleToolResult(result)
	case "hitl_review_cancel":
		id, _ := arguments["reviewRunId"].(string)
		result, err := manager.cancel(id)
		if err != nil {
			return toolError("error: " + err.Error())
		}
		return lifecycleToolResult(result)
	case "hitl_review_resume":
		id, _ := arguments["reviewRunId"].(string)
		result, err := manager.resume(id)
		if err != nil {
			return toolError("error: " + err.Error())
		}
		return lifecycleToolResult(result)
	default:
		return toolError("error: unknown lifecycle tool: " + name)
	}
}
