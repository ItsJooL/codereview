package server

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/logging"
	"itsjool.com/code-review/internal/review"
	"itsjool.com/code-review/internal/state"
)

// ErrStaleReviewContext indicates that a client attempted to write state
// captured for a different active repository or comparison generation.
var ErrStaleReviewContext = errors.New("stale review context")

const (
	// DefaultRequestTimeout allows slow Git snapshots in large repositories to
	// complete without making requests effectively unbounded.
	DefaultRequestTimeout = 5 * time.Minute
	MaxRequestTimeout     = 30 * time.Minute
	// Browser/EventSource connections can briefly disappear during desktop
	// portal startup, browser reloads, and Wayland focus changes. Keep the
	// server alive long enough for the browser's automatic reconnect to win.
	DefaultBrowserDisconnectGracePeriod = 5 * time.Second
)

// ValidateRequestTimeout validates the configurable deadline used for Git
// snapshot work and the browser's API requests.
func ValidateRequestTimeout(timeout time.Duration) error {
	if timeout < time.Second || timeout > MaxRequestTimeout {
		return fmt.Errorf("request timeout must be between 1s and 30m")
	}
	return nil
}

// Include underscore/dot-prefixed generated chunks as well as ordinary files.
// Svelte/Vite commonly emits shared chunks beginning with `_`; the plain
// `web/*` pattern silently omits those files and causes the SPA fallback to
// serve index.html as text/html for a module request.
//
//go:embed all:web/*
var webAssets embed.FS

// ServerOpts holds configuration for the HTTP server.
type ServerOpts struct {
	Port                 int
	NoOpen               bool
	BaseRef              string
	StateDir             string
	NoAutoShutdown       bool
	WorkspaceRoot        string
	WorkspaceDepth       int
	SubmoduleDepth       int
	MaxDiscoveryContexts int
	ReviewPaths          []string
	AgentMessage         string
	LogLevel             string
	LogWriter            io.Writer
	Logger               *slog.Logger
	RequestTimeout       time.Duration
	HeadRef              string
	ComparisonMode       string
	IncludeWorkingTree   bool
}

type reviewContext struct {
	repoInfo  *git.RepoInfo
	reviewSvc *review.Service
	baseRef   string
	snapshot  *git.ComparisonSnapshot
}

type repositoryRegistry struct {
	root                 string
	depth                int
	submoduleDepth       int
	maxDiscoveryContexts int
	tree                 []git.RepositoryNode
	report               git.DiscoveryReport
	byKey                map[string]*git.RepositoryNode
	byRoot               map[string]*git.RepositoryNode
}

type snapshotFlight struct {
	root     string
	baseRef  string
	done     chan struct{}
	snapshot git.ComparisonSnapshot
	err      error
}

// Server is the HTTP review server.
type Server struct {
	opts      ServerOpts
	csrfToken string
	store     *state.Store
	mux       *http.ServeMux
	server    *http.Server
	listener  net.Listener

	mu              sync.Mutex
	ctx             reviewContext
	repoOps         sync.RWMutex
	registryMu      sync.Mutex
	registry        *repositoryRegistry
	snapshotMu      sync.Mutex
	snapshotFlight  *snapshotFlight
	workspaceRoot   string
	workspaceMode   bool
	reviewPaths     []string
	agentMessage    string
	logger          *slog.Logger
	requestTimeout  time.Duration
	requestSequence atomic.Uint64

	submitMu         sync.Mutex
	submitted        bool
	submitOnce       sync.Once
	submitCh         chan state.ReviewPayload
	shutdownCh       chan struct{}
	connections      int
	shutdownTimer    *time.Timer
	hasEverConnected bool
	shutdownGrace    time.Duration
}

// New creates a new server instance.
func New(opts ServerOpts, repoInfo *git.RepoInfo) *Server {

	if !opts.IncludeWorkingTree && opts.HeadRef == "" && opts.ComparisonMode == "" {
		opts.IncludeWorkingTree = true
	}
	if repoInfo == nil {
		repoInfo = &git.RepoInfo{}
	}

	fingerprintRoot := repoInfo.Root
	if repoInfo.IsWorktree && repoInfo.CommonDir != "" {
		fingerprintRoot = repoInfo.CommonDir
	}
	if evalRoot, err := filepath.EvalSymlinks(fingerprintRoot); err == nil {
		fingerprintRoot = evalRoot
	}
	fingerprint := state.ComputeFingerprint(fingerprintRoot)
	store := state.NewStore(opts.StateDir, fingerprint)
	reviewSvc := review.NewService(repoInfo, store, opts.BaseRef)
	requestTimeout := opts.RequestTimeout
	if ValidateRequestTimeout(requestTimeout) != nil {
		requestTimeout = DefaultRequestTimeout
	}
	logger := opts.Logger
	if logger == nil {
		level := opts.LogLevel
		if level == "" {
			level = "off"
		}
		logger, _ = logging.New(level, opts.LogWriter)
		if logger == nil {
			logger = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.Level(100)}))
		}
	}

	s := &Server{
		opts:      opts,
		csrfToken: GenerateToken(),
		store:     store,
		ctx: reviewContext{
			repoInfo:  repoInfo,
			reviewSvc: reviewSvc,
			baseRef:   opts.BaseRef,
		},
		workspaceRoot:  opts.WorkspaceRoot,
		workspaceMode:  opts.WorkspaceRoot != "",
		reviewPaths:    append([]string(nil), opts.ReviewPaths...),
		agentMessage:   opts.AgentMessage,
		logger:         logger,
		requestTimeout: requestTimeout,
		submitCh:       make(chan state.ReviewPayload, 1),
		shutdownCh:     make(chan struct{}),
		shutdownGrace:  DefaultBrowserDisconnectGracePeriod,
	}

	if s.workspaceRoot == "" && repoInfo.Root != "" {
		s.workspaceRoot = repoInfo.Root
	}
	if repoInfo != nil {
		_ = store.SetContext(s.effectiveContextKey(*repoInfo, opts.BaseRef))
	}
	if s.workspaceMode && s.opts.WorkspaceDepth <= 0 {
		s.opts.WorkspaceDepth = 1
	}
	if s.opts.SubmoduleDepth == 0 {
		s.opts.SubmoduleDepth = git.DefaultSubmoduleDepth
	}
	if s.opts.MaxDiscoveryContexts == 0 {
		s.opts.MaxDiscoveryContexts = git.DefaultMaxDiscoverySize
	}
	if git.ValidateDiscoveryLimits(git.DiscoveryLimits{
		RepoDepth:      s.opts.WorkspaceDepth,
		SubmoduleDepth: s.opts.SubmoduleDepth,
		MaxContexts:    s.opts.MaxDiscoveryContexts,
	}) != nil {
		s.opts.SubmoduleDepth = git.DefaultSubmoduleDepth
		s.opts.MaxDiscoveryContexts = git.DefaultMaxDiscoverySize
	}

	s.mux = http.NewServeMux()
	s.registerRoutes()

	return s
}

// Store returns the state store.
func (s *Server) Store() *state.Store {
	return s.store
}

// CSRFToken returns the CSRF token.
func (s *Server) CSRFToken() string {
	return s.csrfToken
}

// RepoInfo returns a copy of the current repo info (thread-safe).
func (s *Server) RepoInfo() git.RepoInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.ctx.repoInfo
}

// ReviewSvc returns the current review service.
// The service itself is safe for concurrent use.
func (s *Server) ReviewSvc() *review.Service {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx.reviewSvc
}

// GetBaseRef returns the current base ref (thread-safe).
func (s *Server) GetBaseRef() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx.baseRef
}

// SetBaseRef updates the base ref (thread-safe).
func (s *Server) SetBaseRef(ref string) {
	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ctx.baseRef = ref
	s.ctx.snapshot = nil
	s.invalidateRepositoryRegistry()
	s.ctx.reviewSvc.SetBaseRef(ref)
}

func (s *Server) repositoryDiscoverySpec() (string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := s.workspaceRoot
	if root == "" && s.ctx.repoInfo != nil {
		root = s.ctx.repoInfo.Root
	}
	depth := s.opts.WorkspaceDepth
	if !s.workspaceMode {
		depth = 0
	}
	return root, depth
}

func (s *Server) repositoryRegistryFor(ctx context.Context) (*repositoryRegistry, error) {
	root, depth := s.repositoryDiscoverySpec()
	submoduleDepth := s.opts.SubmoduleDepth
	maxDiscoveryContexts := s.opts.MaxDiscoveryContexts
	s.registryMu.Lock()
	if s.registry != nil && s.registry.root == root && s.registry.depth == depth && s.registry.submoduleDepth == submoduleDepth && s.registry.maxDiscoveryContexts == maxDiscoveryContexts {
		registry := s.registry
		s.registryMu.Unlock()
		return registry, nil
	}
	s.registryMu.Unlock()

	tree, report, err := git.DiscoverRepositoryTreeWithLimitsContext(ctx, root, git.DiscoveryLimits{
		RepoDepth:      depth,
		SubmoduleDepth: submoduleDepth,
		MaxContexts:    maxDiscoveryContexts,
	})
	if err != nil {
		return nil, err
	}
	registry := &repositoryRegistry{root: root, depth: depth, submoduleDepth: submoduleDepth, maxDiscoveryContexts: maxDiscoveryContexts, tree: tree, report: report, byKey: map[string]*git.RepositoryNode{}, byRoot: map[string]*git.RepositoryNode{}}
	var index func([]git.RepositoryNode)
	index = func(nodes []git.RepositoryNode) {
		for i := range nodes {
			node := &nodes[i]
			registry.byKey[node.Key] = node
			registry.byRoot[filepath.Clean(node.Root)] = node
			index(node.Children)
		}
	}
	index(registry.tree)
	s.registryMu.Lock()
	if s.registry == nil || s.registry.root != root || s.registry.depth != depth || s.registry.submoduleDepth != submoduleDepth || s.registry.maxDiscoveryContexts != maxDiscoveryContexts {
		s.registry = registry
	} else {
		registry = s.registry
	}
	s.registryMu.Unlock()
	return registry, nil
}

func (s *Server) invalidateRepositoryRegistry() {
	s.registryMu.Lock()
	s.registry = nil
	s.registryMu.Unlock()
}

// ComparisonSnapshot returns the context's frozen range identity, creating it
// on first use. Reloading/switching context invalidates the cached identity.
func (s *Server) ComparisonSnapshot(ctx context.Context) (git.ComparisonSnapshot, error) {
	ctx = logging.WithLogger(ctx, s.logger)
	s.mu.Lock()
	if s.ctx.snapshot != nil {
		snapshot := *s.ctx.snapshot
		s.mu.Unlock()
		return snapshot, nil
	}
	base := s.ctx.baseRef
	if base == "" {
		base = s.ctx.reviewSvc.GetBaseBranch()
	}
	root := s.ctx.repoInfo.Root
	s.mu.Unlock()
	return s.captureSnapshotOnce(ctx, root, base)
}

// RequireReviewSnapshot binds a read request to the generation already loaded
// by the browser without asking Git to scan the checkout again. Filesystem
// changes take effect only after an explicit Refresh.
func (s *Server) RequireReviewSnapshot(ctx context.Context, requested string) (git.ComparisonSnapshot, bool, error) {
	if requested == "" {
		return git.ComparisonSnapshot{}, false, fmt.Errorf("comparison snapshot is required")
	}
	snapshot, err := s.ComparisonSnapshot(ctx)
	if err != nil {
		return git.ComparisonSnapshot{}, false, err
	}
	return snapshot, requested != snapshot.ID, nil
}

// ValidateComparisonSnapshot checks a write against the active review
// generation. Reads intentionally do not call this method: a reviewer can
// continue working while an agent edits the checkout and chooses when to
// refresh. The generation probe is cheap and based on Git metadata/manifests;
// explicit writes remain the safety boundary for stale client state.
func (s *Server) ValidateComparisonSnapshot(ctx context.Context, requested string) (git.ComparisonSnapshot, bool, error) {
	ctx = logging.WithLogger(ctx, s.logger)
	s.mu.Lock()
	repo := *s.ctx.repoInfo
	base := s.ctx.baseRef
	if base == "" {
		base = s.ctx.reviewSvc.GetBaseBranch()
	}
	cached := s.ctx.snapshot
	s.mu.Unlock()
	if cached == nil {
		return git.ComparisonSnapshot{}, true, fmt.Errorf("comparison snapshot has not been initialized")
	}
	current, err := s.captureSnapshotOnce(ctx, repo.Root, base)
	if err != nil {
		return git.ComparisonSnapshot{}, false, err
	}
	return current, requested != cached.ID || current.ID != cached.ID, nil
}

func (s *Server) captureSnapshotOnce(ctx context.Context, root, base string) (git.ComparisonSnapshot, error) {
	s.snapshotMu.Lock()
	flight := s.snapshotFlight
	if flight == nil || flight.root != root || flight.baseRef != base {
		flight = &snapshotFlight{root: root, baseRef: base, done: make(chan struct{})}
		s.snapshotFlight = flight
		go func() {
			operationCtx, cancel := context.WithTimeout(context.Background(), s.requestTimeout)
			defer cancel()
			operationCtx = logging.WithLogger(operationCtx, logging.Logger(ctx))
			operationCtx = logging.WithRequestID(operationCtx, logging.RequestID(ctx))
			flight.snapshot, flight.err = git.CaptureReviewSnapshotWithOptions(operationCtx, root, git.SnapshotOptions{
				BaseRef:            base,
				HeadRef:            s.opts.HeadRef,
				ComparisonMode:     s.opts.ComparisonMode,
				IncludeWorkingTree: s.opts.IncludeWorkingTree,
			})
			if flight.err == nil {
				s.mu.Lock()
				currentBase := s.ctx.baseRef
				if currentBase == "" {
					currentBase = s.ctx.reviewSvc.GetBaseBranch()
				}
				if s.ctx.repoInfo != nil && s.ctx.repoInfo.Root == root && currentBase == base {
					s.ctx.snapshot = &flight.snapshot
				}
				s.mu.Unlock()
			}
			close(flight.done)
			s.snapshotMu.Lock()
			if s.snapshotFlight == flight {
				s.snapshotFlight = nil
			}
			s.snapshotMu.Unlock()
		}()
	}
	s.snapshotMu.Unlock()
	select {
	case <-flight.done:
		return flight.snapshot, flight.err
	case <-ctx.Done():
		return git.ComparisonSnapshot{}, ctx.Err()
	}
}

// GetBaseBranch returns the effective base branch (thread-safe).
// Falls back to detected default if no explicit base is set.
func (s *Server) GetBaseBranch() string {
	s.mu.Lock()
	svc := s.ctx.reviewSvc
	s.mu.Unlock()
	return svc.GetBaseBranch()
}

func (s *Server) effectiveContextKey(repoInfo git.RepoInfo, baseRef string) string {
	key := git.ReviewContextKey(repoInfo)
	if baseRef == "" {
		baseRef = s.GetBaseBranch()
	}
	if baseRef != "" {
		key += "@" + baseRef
	}
	return key
}

// SwitchRepo atomically updates the repository context.
func (s *Server) SwitchRepo(newRepoInfo *git.RepoInfo) error {
	if newRepoInfo == nil || newRepoInfo.Root == "" {
		return fmt.Errorf("repository info is required")
	}
	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	return s.switchRepoLocked(newRepoInfo)
}

func (s *Server) switchRepoLocked(newRepoInfo *git.RepoInfo) error {
	s.mu.Lock()
	oldRepoInfo := *s.ctx.repoInfo
	oldBaseRef := s.ctx.baseRef
	oldSnapshot := s.ctx.snapshot
	s.mu.Unlock()
	oldContext := s.effectiveContextKey(oldRepoInfo, oldBaseRef)

	s.mu.Lock()
	newInfo := *newRepoInfo
	s.ctx.repoInfo = &newInfo
	s.ctx.reviewSvc.SetRepoInfo(&newInfo)
	s.ctx.baseRef = ""
	s.ctx.snapshot = nil
	s.ctx.reviewSvc.SetBaseRef("")
	s.mu.Unlock()

	newContext := s.effectiveContextKey(newInfo, "")
	if err := s.store.SetContext(newContext); err != nil {
		s.mu.Lock()
		s.ctx.repoInfo = &oldRepoInfo
		s.ctx.baseRef = oldBaseRef
		s.ctx.snapshot = oldSnapshot
		s.ctx.reviewSvc.SetRepoInfo(&oldRepoInfo)
		s.ctx.reviewSvc.SetBaseRef(oldBaseRef)
		s.mu.Unlock()
		_ = s.store.SetContext(oldContext)
		return fmt.Errorf("persist repository context: %w", err)
	}
	s.invalidateRepositoryRegistry()
	return nil
}

// ProcessReviewSubmission serializes persistence with repository switching so
// an old repository cannot write into the new repository's session.
func (s *Server) ProcessReviewSubmission(payload state.ReviewPayload) (*state.ReviewSession, error) {
	return s.ProcessReviewSubmissionContext(context.Background(), payload)
}

func (s *Server) ProcessReviewSubmissionContext(ctx context.Context, payload state.ReviewPayload) (*state.ReviewSession, error) {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	return s.ReviewSvc().ProcessReviewSubmissionContext(ctx, payload)
}

// SaveDraft persists draft review state within the active repository/base context.
func (s *Server) SaveDraft(draft state.ReviewDraft) error {
	return s.SaveDraftContext(context.Background(), draft)
}

// SaveDraftContext persists a draft only when its repository and snapshot
// still describe the active review generation. Older clients may omit the
// snapshot; in that case the server stamps the current generation.
func (s *Server) SaveDraftContext(ctx context.Context, draft state.ReviewDraft) error {
	s.repoOps.RLock()
	defer s.repoOps.RUnlock()
	actualContext := s.effectiveContextKey(s.RepoInfo(), s.GetBaseRef())
	if draft.ContextKey != "" && draft.ContextKey != actualContext {
		return fmt.Errorf("%w: draft context %q; active context is %q", ErrStaleReviewContext, draft.ContextKey, actualContext)
	}
	draft.ContextKey = actualContext
	snapshot, err := s.ComparisonSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("capture draft snapshot: %w", err)
	}
	if draft.SnapshotID != "" && draft.SnapshotID != snapshot.ID {
		return fmt.Errorf("%w: draft snapshot %q; active snapshot is %q", ErrStaleReviewContext, draft.SnapshotID, snapshot.ID)
	}
	if draft.SnapshotID != "" {
		if _, stale, validateErr := s.ValidateComparisonSnapshot(ctx, draft.SnapshotID); validateErr != nil {
			return fmt.Errorf("validate draft snapshot: %w", validateErr)
		} else if stale {
			return fmt.Errorf("%w: draft snapshot %q no longer matches the working tree", ErrStaleReviewContext, draft.SnapshotID)
		}
	}
	draft.SnapshotID = snapshot.ID
	return s.store.SaveDraft(&draft)
}

// ReloadBase changes the comparison context and updates its session namespace.
func (s *Server) ReloadBase(ref string) error {
	return s.ReloadBaseContext(context.Background(), ref)
}

// ReloadBaseContext changes the comparison base only after proving that the
// requested name resolves to a commit. This keeps an invalid base from being
// accepted by the UI and failing later during an unrelated files request.
func (s *Server) ReloadBaseContext(ctx context.Context, ref string) error {
	s.repoOps.Lock()
	defer s.repoOps.Unlock()
	if ref != "" {
		s.mu.Lock()
		repoRoot := s.ctx.repoInfo.Root
		s.mu.Unlock()
		if _, err := git.RunContext(ctx, repoRoot, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}"); err != nil {
			return fmt.Errorf("base ref %q does not resolve to a commit: %w", ref, err)
		}
	}
	s.mu.Lock()
	oldBaseRef := s.ctx.baseRef
	oldSnapshot := s.ctx.snapshot
	repoInfo := *s.ctx.repoInfo
	oldEffectiveBase := oldBaseRef
	if oldEffectiveBase == "" {
		oldEffectiveBase = s.ctx.reviewSvc.GetBaseBranch()
	}
	s.ctx.baseRef = ref
	s.ctx.snapshot = nil
	s.ctx.reviewSvc.SetBaseRef(ref)
	s.mu.Unlock()

	oldContext := git.ReviewContextKey(repoInfo)
	if oldEffectiveBase != "" {
		oldContext += "@" + oldEffectiveBase
	}
	newContext := s.effectiveContextKey(repoInfo, ref)
	if err := s.store.SetContext(newContext); err != nil {
		s.mu.Lock()
		s.ctx.baseRef = oldBaseRef
		s.ctx.snapshot = oldSnapshot
		s.ctx.reviewSvc.SetBaseRef(oldBaseRef)
		s.mu.Unlock()
		_ = s.store.SetContext(oldContext)
		return fmt.Errorf("persist base context: %w", err)
	}
	return nil
}

// Start begins listening on the configured port.
func (s *Server) Start() error {
	addr := fmt.Sprintf("127.0.0.1:%d", s.opts.Port)
	var err error
	s.listener, err = net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}

	s.server = &http.Server{
		Handler:           s.requestLoggingMiddleware(s.mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := s.server.Serve(s.listener); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		}
	}()

	fmt.Fprintf(os.Stderr, "code-review server listening on http://%s\n", s.listener.Addr().String())
	return nil
}

// Addr returns the server's listening address.
func (s *Server) Addr() string {
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// Wait blocks until a review is submitted or the server is shut down.
func (s *Server) Wait() state.ReviewPayload {
	return s.WaitWithContext(context.Background())
}

// WaitWithContext returns a submitted payload, browser-shutdown cancellation,
// or context cancellation without leaving a caller blocked on WaitCh alone.
func (s *Server) WaitWithContext(ctx context.Context) state.ReviewPayload {
	select {
	case payload := <-s.submitCh:
		return payload
	case <-s.shutdownCh:
		return state.ReviewPayload{Verdict: state.VerdictCancelled}
	case <-ctx.Done():
		return state.ReviewPayload{Verdict: state.VerdictCancelled}
	}
}

// WaitCh returns the submit channel for use in select statements.
func (s *Server) WaitCh() <-chan state.ReviewPayload {
	return s.submitCh
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	select {
	case <-s.shutdownCh:
		return nil
	default:
		close(s.shutdownCh)
	}
	if s.server != nil {
		return s.server.Shutdown(ctx)
	}
	return nil
}

func (s *Server) trackConnection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connections++
	s.hasEverConnected = true
	if s.shutdownTimer != nil {
		s.shutdownTimer.Stop()
		s.shutdownTimer = nil
	}
}

func (s *Server) untrackConnection() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.connections--
	if s.connections <= 0 {
		s.connections = 0

		if s.opts.NoAutoShutdown || !s.hasEverConnected {
			return
		}

		if s.shutdownTimer != nil {
			return
		}
		grace := s.shutdownGrace
		if grace <= 0 {
			grace = DefaultBrowserDisconnectGracePeriod
		}
		s.shutdownTimer = time.AfterFunc(grace, func() {
			s.mu.Lock()
			shouldShutdown := s.connections == 0 && s.hasEverConnected && !s.opts.NoAutoShutdown
			s.shutdownTimer = nil
			s.mu.Unlock()
			if !shouldShutdown {
				return
			}
			fmt.Fprintln(os.Stderr, "All browser tabs closed — shutting down.")
			s.Shutdown(context.Background())
		})
	}
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	subFS, err := fs.Sub(webAssets, "web")
	if err != nil {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	path := r.URL.Path[1:]
	if path == "" {
		path = "index.html"
	}

	f, ferr := subFS.Open(path)
	if ferr != nil {

		path = "index.html"
	} else {
		f.Close()
	}
	if path == "index.html" {
		index, err := fs.ReadFile(subFS, path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		index = injectRequestTimeoutMeta(index, s.requestTimeout)
		http.ServeContent(w, r, path, time.Time{}, bytes.NewReader(index))
		return
	}

	request := r.Clone(r.Context())
	request.URL.Path = "/" + path
	http.FileServer(http.FS(subFS)).ServeHTTP(w, request)
}

func injectRequestTimeoutMeta(index []byte, timeout time.Duration) []byte {
	marker := []byte("</head>")
	position := bytes.Index(index, marker)
	if position < 0 {
		return index
	}
	meta := []byte(fmt.Sprintf("<meta name=\"code-review-request-timeout-ms\" content=\"%d\">", timeout.Milliseconds()))
	result := make([]byte, 0, len(index)+len(meta))
	result = append(result, index[:position]...)
	result = append(result, meta...)
	result = append(result, index[position:]...)
	return result
}
