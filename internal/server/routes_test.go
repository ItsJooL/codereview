package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/state"
)

func setupTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()

	for _, cmd := range [][]string{
		{"git", "init", "--initial-branch=main"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
	} {
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Dir = dir
		c.Run()
	}

	os.WriteFile(filepath.Join(dir, "test.txt"), []byte("hello"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()

	repoInfo, err := git.DiscoverRepo(dir)
	if err != nil {
		t.Fatalf("discover repo: %v", err)
	}

	stateDir := filepath.Join(t.TempDir(), ".state")

	srv := New(ServerOpts{
		Port:     0,
		NoOpen:   true,
		StateDir: stateDir,
	}, repoInfo)

	return srv
}

func submissionBody(t *testing.T, srv *Server, payload state.ReviewPayload) string {
	t.Helper()
	if payload.SubmissionID == "" {
		payload.SubmissionID = "test-submission"
	}
	if payload.ContextKey == "" {
		payload.ContextKey = srv.effectiveContextKey(srv.RepoInfo(), srv.GetBaseRef())
	}
	if payload.SnapshotID == "" {
		snapshot, err := srv.ComparisonSnapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		payload.SnapshotID = snapshot.ID
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := canonicalSubmissionJSONDigest(raw)
	if err != nil {
		t.Fatal(err)
	}
	payload.SubmissionDigest = digest
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestHandleInfo(t *testing.T) {
	srv := setupTestServer(t)

	req := httptest.NewRequest("GET", "/api/info", nil)
	w := httptest.NewRecorder()
	srv.handleInfo(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var info map[string]interface{}
	json.NewDecoder(w.Body).Decode(&info)

	if info["status"] != "ok" {
		t.Errorf("expected status ok, got %v", info["status"])
	}
	if info["branch"] == nil {
		t.Error("expected branch in response")
	}
	if info["csrfToken"] == nil {
		t.Error("expected csrfToken in response")
	}
	if timeout, ok := info["requestTimeoutMs"].(float64); !ok || timeout <= 30_000 {
		t.Errorf("requestTimeoutMs = %v, want configured large-repository default", info["requestTimeoutMs"])
	}
}

func TestCheckpointsDisclosesFirstParentTimeline(t *testing.T) {
	srv := setupTestServer(t)
	response := httptest.NewRecorder()
	srv.mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/checkpoints", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("checkpoint status = %d, want 200: %s", response.Code, response.Body.String())
	}
	var result map[string]interface{}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result["timeline"] != "first-parent" {
		t.Fatalf("timeline = %#v, want first-parent", result["timeline"])
	}
}

func TestSubmitRejectsMissingVerdict(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(`{}`))
	req.Header.Set("X-CSRF-Token", srv.CSRFToken())
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("missing verdict status = %d, want 400", resp.Code)
	}
}

func TestJSONErrorRedactsOperationalDetails(t *testing.T) {
	w := httptest.NewRecorder()
	jsonError(w, "get diff: git diff --secret /private/path: fatal", http.StatusInternalServerError)
	if strings.Contains(w.Body.String(), "--secret") || strings.Contains(w.Body.String(), "/private/path") || !strings.Contains(w.Body.String(), "git_operation_failure") {
		t.Fatalf("operational error leaked details: %s", w.Body.String())
	}
}

func TestPathContainedByRepoRejectsSymlinkEscape(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.png"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(repo, "escape.png")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if pathContainedByRepo(repo, "escape.png") {
		t.Fatal("symlink escape was accepted")
	}
}

func TestDiffRequiresSnapshotButDoesNotReprobeCheckout(t *testing.T) {
	srv := setupTestServer(t)
	missing := httptest.NewRecorder()
	srv.mux.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/diff/test.txt?a=HEAD&b=HEAD", nil))
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing snapshot status = %d, want 400", missing.Code)
	}
	snapshot, err := srv.ComparisonSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.RepoInfo().Root, "test.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	read := httptest.NewRecorder()
	srv.mux.ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/api/diff/test.txt?a=HEAD&b=working-tree&snapshot="+snapshot.ID, nil))
	if read.Code != http.StatusOK {
		t.Fatalf("read after agent mutation status = %d, want 200: %s", read.Code, read.Body.String())
	}
}

func TestMiddlewareSecurityHeadersAndCSRF(t *testing.T) {
	srv := setupTestServer(t)

	getReq := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	getResp := httptest.NewRecorder()
	srv.mux.ServeHTTP(getResp, getReq)
	if getResp.Header().Get("Content-Security-Policy") == "" || getResp.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("security headers missing: %v", getResp.Header())
	}

	postReq := httptest.NewRequest(http.MethodPost, "/api/reload", bytes.NewBufferString(`{"base":"main"}`))
	postResp := httptest.NewRecorder()
	srv.mux.ServeHTTP(postResp, postReq)
	if postResp.Code != http.StatusForbidden {
		t.Fatalf("expected mutation without CSRF to be forbidden, got %d", postResp.Code)
	}
}

func TestSecurityPolicyDisallowsRemoteImagesAndInlineScripts(t *testing.T) {
	srv := setupTestServer(t)
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/api/info", nil))
	policy := resp.Header().Get("Content-Security-Policy")
	if strings.Contains(policy, "script-src 'self' 'unsafe-inline'") || strings.Contains(policy, "img-src 'self' data: https:") {
		t.Fatalf("unsafe default CSP: %q", policy)
	}
}

func TestStaticHandlerServesRootAssetAndSPAFallback(t *testing.T) {
	srv := setupTestServer(t)
	for _, requestPath := range []string{"/", "/review/deep-link"} {
		resp := httptest.NewRecorder()
		srv.mux.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, requestPath, nil))
		if resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "<html") || !strings.Contains(resp.Body.String(), "code-review-request-timeout-ms") {
			t.Fatalf("%s = %d, want embedded index HTML", requestPath, resp.Code)
		}
	}
	api := httptest.NewRecorder()
	srv.mux.ServeHTTP(api, httptest.NewRequest(http.MethodGet, "/api/not-found", nil))
	if api.Code != http.StatusNotFound || strings.Contains(api.Body.String(), "<html") {
		t.Fatalf("API fallback = %d, want API 404", api.Code)
	}
}

func TestStaticHandlerServesUnderscorePrefixedGeneratedChunks(t *testing.T) {
	srv := setupTestServer(t)
	index, err := fs.ReadFile(webAssets, "web/index.html")
	if err != nil {
		t.Skip("frontend assets have not been built")
	}
	assetPattern := regexp.MustCompile(`(?:href="|import\(")(/[^"']+\.js)`)
	var assetPath string
	for _, match := range assetPattern.FindAllStringSubmatch(string(index), -1) {
		candidate := match[1]
		if strings.HasPrefix(candidate, "/_app/") && strings.HasPrefix(candidate[strings.LastIndex(candidate, "/")+1:], "_") {
			assetPath = candidate
			break
		}
	}
	if assetPath == "" {
		t.Skip("current frontend build has no underscore-prefixed generated chunk")
	}
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, assetPath, nil))
	if resp.Code != http.StatusOK {
		t.Fatalf("generated chunk status = %d, want 200", resp.Code)
	}
	if contentType := resp.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/javascript") {
		t.Fatalf("generated chunk content type = %q, want JavaScript", contentType)
	}
	if strings.HasPrefix(resp.Body.String(), "<!DOCTYPE html>") {
		t.Fatal("underscore-prefixed generated chunk fell back to index.html")
	}
}

func TestHandleRepositoriesReturnsActiveRepository(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/repositories", nil)
	resp := httptest.NewRecorder()
	srv.handleRepositories(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.Code)
	}
	var result struct {
		Contexts []struct {
			Root     string `json:"root"`
			IsActive bool   `json:"isActive"`
		} `json:"contexts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Contexts) != 1 || result.Contexts[0].Root == "" || !result.Contexts[0].IsActive {
		t.Fatalf("unexpected repository response: %+v", result)
	}
}

func TestHandleRepositoriesRefreshDiscoversNewWorktree(t *testing.T) {
	srv := setupTestServer(t)
	first := httptest.NewRecorder()
	srv.handleRepositories(first, httptest.NewRequest(http.MethodGet, "/api/repositories", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("initial repository status = %d: %s", first.Code, first.Body.String())
	}

	worktree := filepath.Join(t.TempDir(), "external-worktree")
	if output, err := exec.Command("git", "-C", srv.RepoInfo().Root, "worktree", "add", "-b", "external-worktree", worktree).CombinedOutput(); err != nil {
		t.Fatalf("add worktree: %v\n%s", err, output)
	}
	refreshed := httptest.NewRecorder()
	srv.handleRepositories(refreshed, httptest.NewRequest(http.MethodGet, "/api/repositories?refresh=1", nil))
	if refreshed.Code != http.StatusOK {
		t.Fatalf("refreshed repository status = %d: %s", refreshed.Code, refreshed.Body.String())
	}
	var result repositoryListResponse
	if err := json.NewDecoder(refreshed.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	for _, repository := range result.Contexts {
		if repository.Root == worktree && repository.Type == "worktree" {
			return
		}
	}
	t.Fatalf("refreshed repository response omitted %q: %+v", worktree, result.Contexts)
}

func TestHandleWorktreesReportsWorkingState(t *testing.T) {
	srv := setupTestServer(t)
	worktree := filepath.Join(t.TempDir(), "worktree-feature")
	if output, err := exec.Command("git", "-C", srv.RepoInfo().Root, "worktree", "add", "-b", "worktree-feature", worktree).CombinedOutput(); err != nil {
		t.Fatalf("add worktree: %v\n%s", err, output)
	}
	if err := os.WriteFile(filepath.Join(worktree, "dirty.txt"), []byte("dirty\n"), 0644); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	srv.handleWorktrees(response, httptest.NewRequest(http.MethodGet, "/api/worktrees", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("worktrees status = %d: %s", response.Code, response.Body.String())
	}
	var worktrees []struct {
		Path           string `json:"path"`
		Dirty          bool   `json:"dirty"`
		UntrackedCount int    `json:"untrackedCount"`
	}
	if err := json.NewDecoder(response.Body).Decode(&worktrees); err != nil {
		t.Fatal(err)
	}
	for _, item := range worktrees {
		if item.Path == worktree {
			if !item.Dirty || item.UntrackedCount != 1 {
				t.Fatalf("worktree state = %+v, want dirty with one untracked file", item)
			}
			return
		}
	}
	t.Fatalf("created worktree %q missing from response: %+v", worktree, worktrees)
}

func TestSwitchWorktreeRejectsRepositoryOutsideRegisteredWorktrees(t *testing.T) {
	srv := setupTestServer(t)
	outside := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
		if output, err := exec.Command("git", append([]string{"-C", outside}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	request := httptest.NewRequest(http.MethodPost, "/api/worktrees/switch", strings.NewReader(`{"path":"`+outside+`"}`))
	request.Header.Set("X-CSRF-Token", srv.CSRFToken())
	response := httptest.NewRecorder()
	srv.mux.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("outside worktree switch status = %d, want 400: %s", response.Code, response.Body.String())
	}
}

func TestWorktreeLifecycleCreatesAndRefusesDirtyRemoval(t *testing.T) {
	srv := setupTestServer(t)
	repo := srv.RepoInfo().Root
	if output, err := exec.Command("git", "-C", repo, "branch", "lifecycle-feature").CombinedOutput(); err != nil {
		t.Fatalf("create branch: %v\n%s", err, output)
	}
	worktree := filepath.Join(t.TempDir(), "lifecycle-feature")
	createRequest := httptest.NewRequest(http.MethodPost, "/api/worktrees/create", strings.NewReader(`{"branch":"lifecycle-feature","path":"`+worktree+`"}`))
	createRequest.Header.Set("X-CSRF-Token", srv.CSRFToken())
	createResponse := httptest.NewRecorder()
	srv.mux.ServeHTTP(createResponse, createRequest)
	if createResponse.Code != http.StatusCreated {
		t.Fatalf("create worktree status = %d: %s", createResponse.Code, createResponse.Body.String())
	}
	if err := os.WriteFile(filepath.Join(worktree, "dirty.txt"), []byte("dirty\n"), 0644); err != nil {
		t.Fatal(err)
	}
	removeRequest := httptest.NewRequest(http.MethodPost, "/api/worktrees/remove", strings.NewReader(`{"path":"`+worktree+`"}`))
	removeRequest.Header.Set("X-CSRF-Token", srv.CSRFToken())
	removeResponse := httptest.NewRecorder()
	srv.mux.ServeHTTP(removeResponse, removeRequest)
	if removeResponse.Code == http.StatusOK {
		t.Fatalf("dirty worktree removal succeeded: %s", removeResponse.Body.String())
	}
	if _, err := os.Stat(worktree); err != nil {
		t.Fatalf("dirty worktree was removed: %v", err)
	}
}

func TestRejectsTraversalInDiffPath(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/diff/..%2Fsecret?a=HEAD&b=HEAD", nil)
	resp := httptest.NewRecorder()
	srv.handleDiff(resp, req)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected traversal path to be rejected, got %d", resp.Code)
	}
}

func TestHandleDiffReturnsFullContentForUnchangedFullFileRequest(t *testing.T) {
	srv := setupTestServer(t)
	repo := srv.RepoInfo().Root
	if err := os.WriteFile(filepath.Join(repo, "unchanged.md"), []byte("# Title\n\nBody\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", repo, "add", "unchanged.md").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", repo, "commit", "-m", "add markdown").CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
	snapshot, err := srv.ComparisonSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/diff/unchanged.md?a=HEAD&b=working-tree&context=10000&snapshot="+snapshot.ID, nil)
	response := httptest.NewRecorder()
	srv.mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("unchanged full-file diff status = %d: %s", response.Code, response.Body.String())
	}
	var body struct {
		Diff git.FileDiff `json:"diff"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.Diff.FullFile || len(body.Diff.Hunks) != 1 || len(body.Diff.Hunks[0].Lines) != 3 {
		t.Fatalf("unchanged full-file response = %+v, want three context lines", body.Diff)
	}
	if body.Diff.Hunks[0].Lines[2].Content != "Body" {
		t.Fatalf("unchanged full-file content = %q, want Body", body.Diff.Hunks[0].Lines[2].Content)
	}
}

func TestPreviewRequiresGET(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/preview/image.png", nil)
	resp := httptest.NewRecorder()
	srv.handlePreview(resp, req)
	if resp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected preview POST to be rejected, got %d", resp.Code)
	}
}

func TestBrowserClosureSchedulesGracefulShutdown(t *testing.T) {
	srv := setupTestServer(t)
	srv.shutdownGrace = 20 * time.Millisecond
	srv.trackConnection()
	srv.untrackConnection()
	select {
	case <-srv.shutdownCh:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("server did not shut down within the configured browser grace period")
	}
}

func TestBrowserReconnectCancelsPendingShutdown(t *testing.T) {
	srv := setupTestServer(t)
	srv.shutdownGrace = 20 * time.Millisecond
	srv.trackConnection()
	srv.untrackConnection()
	time.Sleep(5 * time.Millisecond)
	srv.trackConnection()
	select {
	case <-srv.shutdownCh:
		t.Fatal("transient browser reconnect incorrectly shut down the server")
	case <-time.After(60 * time.Millisecond):
	}
	srv.untrackConnection()
	select {
	case <-srv.shutdownCh:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("server did not shut down after the reconnecting browser closed")
	}
}

func TestSwitchDetachedWorktreeReturnsEffectiveBase(t *testing.T) {
	srv := setupTestServer(t)
	detached := filepath.Join(t.TempDir(), "detached")
	if output, err := exec.Command("git", "-C", srv.RepoInfo().Root, "worktree", "add", "--detach", detached, "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("create detached worktree: %v\n%s", err, output)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/worktrees/switch", bytes.NewBufferString(`{"path":"`+detached+`"}`))
	req.Header.Set("X-CSRF-Token", srv.CSRFToken())
	response := httptest.NewRecorder()
	srv.handleSwitchWorktree(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("switch detached worktree status = %d: %s", response.Code, response.Body.String())
	}
	var result struct {
		Branch        string `json:"branch"`
		EffectiveBase string `json:"effectiveBase"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Branch != "HEAD" {
		t.Fatalf("detached branch = %q, want HEAD", result.Branch)
	}
	if result.EffectiveBase == "" || result.EffectiveBase == "HEAD" {
		t.Fatalf("detached effective base = %q, want a usable branch base", result.EffectiveBase)
	}
}

func TestWaitWithContextReturnsCancelledWhenServerShutsDown(t *testing.T) {
	srv := setupTestServer(t)
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	payload := srv.WaitWithContext(context.Background())
	if payload.Verdict != state.VerdictCancelled {
		t.Fatalf("WaitWithContext() verdict = %q, want CANCELLED", payload.Verdict)
	}
}

func TestSwitchRepositoryRejectsMismatchedKeyAndPath(t *testing.T) {
	srv := setupTestServer(t)
	key := git.ReviewContextKey(srv.RepoInfo())
	req := httptest.NewRequest(http.MethodPost, "/api/repositories/switch", bytes.NewBufferString(`{"key":"`+key+`","path":"/tmp/not-the-repository"}`))
	resp := httptest.NewRecorder()
	srv.handleSwitchRepository(resp, req)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected mismatched repository identity to be rejected, got %d", resp.Code)
	}
}

func TestSwitchRepositoryRejectsUndiscoveredPathInStandaloneMode(t *testing.T) {
	srv := setupTestServer(t)
	outside := t.TempDir()
	for _, args := range [][]string{{"init", "--quiet"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
		if output, err := exec.Command("git", append([]string{"-C", outside}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("setup outside repository: %v\n%s", err, output)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/repositories/switch", strings.NewReader(`{"path":"`+outside+`"}`))
	resp := httptest.NewRecorder()
	srv.handleSwitchRepository(resp, req)
	if resp.Code != http.StatusForbidden {
		t.Fatalf("undiscovered repository switch status = %d, want 403: %s", resp.Code, resp.Body.String())
	}
}

func TestStandaloneRepositorySelectorRetainsParentAfterSubmoduleSwitch(t *testing.T) {
	srv := setupTestServer(t)
	parent := srv.RepoInfo().Root
	child := filepath.Join(t.TempDir(), "child")
	for _, args := range [][]string{{"init", "--quiet", child}, {"-C", child, "config", "user.email", "test@test.com"}, {"-C", child, "config", "user.name", "Test"}} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("setup child repository: %v\n%s", err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(child, "child.txt"), []byte("child\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", child, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("stage child: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", child, "commit", "-m", "initial child").CombinedOutput(); err != nil {
		t.Fatalf("commit child: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", parent, "-c", "protocol.file.allow=always", "submodule", "add", child, "vendor/child").CombinedOutput(); err != nil {
		t.Fatalf("add submodule: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", parent, "commit", "-am", "add child submodule").CombinedOutput(); err != nil {
		t.Fatalf("commit submodule: %v\n%s", err, output)
	}

	listRepositories := func() []repositoryResponse {
		response := httptest.NewRecorder()
		srv.handleRepositories(response, httptest.NewRequest(http.MethodGet, "/api/repositories", nil))
		if response.Code != http.StatusOK {
			t.Fatalf("repository list status = %d: %s", response.Code, response.Body.String())
		}
		var result repositoryListResponse
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result.Contexts
	}

	repositories := listRepositories()
	var parentKey, submoduleKey string
	for _, repository := range repositories {
		switch repository.Type {
		case "repository":
			parentKey = repository.Key
		case "submodule":
			if repository.Initialized {
				submoduleKey = repository.Key
			}
		}
	}
	if parentKey == "" || submoduleKey == "" {
		t.Fatalf("expected parent and initialized submodule contexts: %+v", repositories)
	}

	switchContext := func(key string) {
		request := httptest.NewRequest(http.MethodPost, "/api/repositories/switch", strings.NewReader(`{"key":"`+key+`"}`))
		response := httptest.NewRecorder()
		srv.handleSwitchRepository(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("switch to %s status = %d: %s", key, response.Code, response.Body.String())
		}
	}

	switchContext(submoduleKey)
	afterSubmodule := listRepositories()
	var sawParent, sawActiveSubmodule bool
	for _, repository := range afterSubmodule {
		if repository.Key == parentKey {
			sawParent = true
		}
		if repository.Key == submoduleKey && repository.IsActive {
			sawActiveSubmodule = true
		}
	}
	if !sawParent || !sawActiveSubmodule {
		t.Fatalf("parent context was not retained after submodule switch: %+v", afterSubmodule)
	}

	switchContext(parentKey)
	for _, repository := range listRepositories() {
		if repository.Key == parentKey && !repository.IsActive {
			t.Fatalf("parent context did not become active after switching back: %+v", repository)
		}
	}
}

func TestFlattenRepositoryResponsesPreservesWorkspaceNodeMetadata(t *testing.T) {
	nodes := []git.RepositoryNode{{
		Key: "repo:alpha", Root: "/workspace/alpha", Type: "repository", RelativePath: "alpha",
		Branch: "feature", HeadSHA: "abcdef", Dirty: true, StagedCount: 1, UnstagedCount: 2, UntrackedCount: 3,
		Children: []git.RepositoryNode{{Key: "submodule:alpha:child", Root: "/workspace/alpha/child", Type: "submodule", ParentKey: "repo:alpha", RelativePath: "child", Initialized: false, UnavailableReason: "submodule is not initialized"}},
	}}
	responses := flattenRepositoryResponses(nodes, "/workspace/alpha")
	if len(responses) != 2 {
		t.Fatalf("responses = %d, want 2", len(responses))
	}
	if got := responses[0]; got.Type != "repository" || got.RelativePath != "alpha" || !got.Dirty || got.StagedCount != 1 || got.UnstagedCount != 2 || got.UntrackedCount != 3 || !got.IsActive {
		t.Fatalf("repository metadata lost: %+v", got)
	}
	if got := responses[1]; got.Type != "submodule" || got.UnavailableReason == "" || got.ParentKey != "repo:alpha" {
		t.Fatalf("submodule metadata lost: %+v", got)
	}
}

func TestSwitchRepoResetsConfiguredBaseRef(t *testing.T) {
	srv := setupTestServer(t)
	srv.SetBaseRef("feature-base")

	srv.SwitchRepo(&git.RepoInfo{Root: "/tmp/other-repo", Branch: "main"})

	if got := srv.GetBaseRef(); got == "feature-base" {
		t.Fatalf("expected worktree switch to discard old base ref, got %q", got)
	}
}

func TestSwitchRepoPreservesIndependentSessionContexts(t *testing.T) {
	srv := setupTestServer(t)
	first := srv.RepoInfo()
	if err := srv.Store().SaveSession(&state.ReviewSession{
		ID:       "first-session",
		Files:    map[string]state.FileReviewState{"same.txt": {Status: "reviewed"}},
		Comments: []state.LineComment{{ID: "first-comment"}},
	}); err != nil {
		t.Fatal(err)
	}

	secondDir := t.TempDir()
	for _, cmd := range [][]string{
		{"git", "init", "--quiet"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
	} {
		command := exec.Command(cmd[0], cmd[1:]...)
		command.Dir = secondDir
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("setup second repo: %v\n%s", err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(secondDir, "same.txt"), []byte("second\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "-C", secondDir, "add", ".").CombinedOutput(); err != nil {
		t.Fatalf("stage second repo: %v\n%s", err, output)
	}
	if output, err := exec.Command("git", "-C", secondDir, "commit", "-m", "initial").CombinedOutput(); err != nil {
		t.Fatalf("commit second repo: %v\n%s", err, output)
	}
	second, err := git.DiscoverRepo(secondDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.SwitchRepo(second); err != nil {
		t.Fatal(err)
	}
	current, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if current.ID == "first-session" || len(current.Comments) != 0 {
		t.Fatalf("second repository inherited first session: %+v", current)
	}
	if err := srv.SwitchRepo(&first); err != nil {
		t.Fatal(err)
	}
	current, err = srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if current.ID != "first-session" || len(current.Comments) != 1 {
		t.Fatalf("first repository session was not restored: %+v", current)
	}
}

func TestHandleFiles(t *testing.T) {
	srv := setupTestServer(t)
	repoInfo := srv.RepoInfo()

	exec.Command("git", "-C", repoInfo.Root, "checkout", "-b", "base-branch").Run()
	os.WriteFile(filepath.Join(repoInfo.Root, "base.txt"), []byte("base"), 0644)
	exec.Command("git", "-C", repoInfo.Root, "add", ".").Run()
	exec.Command("git", "-C", repoInfo.Root, "commit", "-m", "base commit").Run()

	exec.Command("git", "-C", repoInfo.Root, "checkout", "main").Run()
	os.WriteFile(filepath.Join(repoInfo.Root, "new.txt"), []byte("new"), 0644)
	exec.Command("git", "-C", repoInfo.Root, "add", ".").Run()
	exec.Command("git", "-C", repoInfo.Root, "commit", "-m", "add new").Run()

	srv.SetBaseRef("base-branch")

	req := httptest.NewRequest("GET", "/api/files", nil)
	w := httptest.NewRecorder()
	srv.handleFiles(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var response struct {
		Files []git.FileEntry `json:"files"`
	}
	json.NewDecoder(w.Body).Decode(&response)

	if len(response.Files) == 0 {
		t.Error("expected at least one changed file")
	}
}

func TestHandleSession(t *testing.T) {
	srv := setupTestServer(t)

	req := httptest.NewRequest("GET", "/api/session", nil)
	w := httptest.NewRecorder()
	srv.handleSession(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var session state.ReviewSession
	json.NewDecoder(w.Body).Decode(&session)

	if session.ID == "" {
		t.Error("expected session ID")
	}
}

func TestHandleBranches(t *testing.T) {
	srv := setupTestServer(t)

	req := httptest.NewRequest("GET", "/api/branches", nil)
	w := httptest.NewRecorder()
	srv.handleBranches(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var branches []string
	json.NewDecoder(w.Body).Decode(&branches)

	if len(branches) == 0 {
		t.Error("expected at least one branch")
	}
}

func TestLegacyCommentEndpointsAreNotRegistered(t *testing.T) {
	srv := setupTestServer(t)
	for _, path := range []string{"/api/comments", "/api/comments/comment-1"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		resp := httptest.NewRecorder()
		srv.mux.ServeHTTP(resp, req)
		if resp.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, resp.Code)
		}
	}
}

func TestSubmitReviewAcceptsMarkdownBlockComments(t *testing.T) {
	srv := setupTestServer(t)
	body := submissionBody(t, srv, state.ReviewPayload{Verdict: state.VerdictComments, Comments: []state.LineComment{{FilePath: "test.txt", LineNumber: 0, LineType: "block", Content: "review this section"}}})
	req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	w := httptest.NewRecorder()
	srv.mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected block comment submission to succeed, got %d: %s", w.Code, w.Body.String())
	}
}

func browserCanonicalJSON(value any) string {
	switch value := value.(type) {
	case []any:
		parts := make([]string, len(value))
		for i, item := range value {
			parts[i] = browserCanonicalJSON(item)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareJavaScriptStrings(keys[i], keys[j]) < 0
		})
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, browserJSONString(key)+":"+browserCanonicalJSON(value[key]))
		}
		return "{" + strings.Join(parts, ",") + "}"
	default:
		return browserJSONString(value)
	}
}

func browserJSONString(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("marshal browser JSON value: %v", err))
	}

	return strings.NewReplacer(
		`\u003c`, "<",
		`\u003e`, ">",
		`\u0026`, "&",
		`\u2028`, "\u2028",
		`\u2029`, "\u2029",
	).Replace(string(raw))
}

func browserSubmissionDigest(t *testing.T, payload state.ReviewPayload) string {
	t.Helper()
	payload.SubmissionDigest = ""
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	delete(value, "submissionDigest")
	sum := sha256.Sum256([]byte(browserCanonicalJSON(value)))
	return fmt.Sprintf("%x", sum)
}

func TestSubmitReviewAcceptsBrowserCanonicalDigestWithHTMLAndUnicode(t *testing.T) {
	srv := setupTestServer(t)
	snapshot, err := srv.ComparisonSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	payload := state.ReviewPayload{
		SubmissionID: "browser-html-unicode",
		ContextKey:   srv.effectiveContextKey(srv.RepoInfo(), srv.GetBaseRef()),
		SnapshotID:   snapshot.ID,
		Verdict:      state.VerdictComments,
		Summary:      "normal prose <tag> & Unicode \u2028 \u2029",
		ReviewedFiles: map[string]state.FileReviewState{
			"\uE000":     {},
			"\U00010000": {},
		},
		Comments: []state.LineComment{{
			ID:            "comment-html-unicode",
			FileKey:       "test.txt",
			FilePath:      "test.txt",
			LineNumber:    1,
			LineType:      "new",
			Content:       "Review a < b && c > d & preserve \u2028 \u2029",
			CodeSnippet:   "if a < b && c > d { return \"x\" }",
			CheckpointSHA: "",
			Resolved:      false,
			SessionID:     "",
		}},
	}
	payload.SubmissionDigest = browserSubmissionDigest(t, payload)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	w := httptest.NewRecorder()
	srv.mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("browser-generated digest was rejected, got %d: %s", w.Code, w.Body.String())
	}
}

func TestSubmitReviewIsIdempotent(t *testing.T) {
	srv := setupTestServer(t)
	body := submissionBody(t, srv, state.ReviewPayload{SubmissionID: "retry-1", Verdict: state.VerdictApproved, Summary: "Looks good", Comments: []state.LineComment{}})

	req1 := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-CSRF-Token", srv.csrfToken)
	w1 := httptest.NewRecorder()
	srv.mux.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected first submit to succeed, got %d: %s", w1.Code, w1.Body.String())
	}

	session1, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if session1.Iteration != 1 {
		t.Fatalf("expected iteration 1, got %d", session1.Iteration)
	}
	if session1.ContextKey == "" || session1.SnapshotID == "" {
		t.Fatalf("submission provenance was not persisted: context=%q snapshot=%q", session1.ContextKey, session1.SnapshotID)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-CSRF-Token", srv.csrfToken)
	w2 := httptest.NewRecorder()
	srv.mux.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected second submit to succeed idempotently, got %d: %s", w2.Code, w2.Body.String())
	}

	session2, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if session2.Iteration != 1 {
		t.Fatalf("expected iteration to remain 1 on duplicate submit, got %d", session2.Iteration)
	}
}

func TestSubmitReviewAllowsSubsequentReview(t *testing.T) {
	srv := setupTestServer(t)
	first := submissionBody(t, srv, state.ReviewPayload{
		SubmissionID: "review-1",
		Verdict:      state.VerdictApproved,
		Summary:      "Initial review",
		Comments:     []state.LineComment{},
	})
	second := submissionBody(t, srv, state.ReviewPayload{
		SubmissionID: "review-2",
		Verdict:      state.VerdictNeedsChange,
		Summary:      "Follow-up review",
		Comments:     []state.LineComment{},
	})

	for _, body := range []string{first, second} {
		req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", srv.csrfToken)
		resp := httptest.NewRecorder()
		srv.mux.ServeHTTP(resp, req)
		if resp.Code != http.StatusOK {
			t.Fatalf("subsequent review status = %d, want 200: %s", resp.Code, resp.Body.String())
		}
	}

	session, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if session.Iteration != 2 {
		t.Fatalf("expected subsequent review to increment iteration to 2, got %d", session.Iteration)
	}
	if session.SubmissionID != "review-2" || session.Summary != "Follow-up review" {
		t.Fatalf("latest review was not persisted: id=%q summary=%q", session.SubmissionID, session.Summary)
	}
}

func TestSubmitReviewRejectsStaleSnapshot(t *testing.T) {
	srv := setupTestServer(t)
	body := submissionBody(t, srv, state.ReviewPayload{Verdict: state.VerdictApproved, Comments: []state.LineComment{}})
	if err := os.WriteFile(filepath.Join(srv.RepoInfo().Root, "test.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusConflict {
		t.Fatalf("stale submission status = %d, want 409: %s", resp.Code, resp.Body.String())
	}
}

func TestSubmitReviewRejectsConflictingRetry(t *testing.T) {
	srv := setupTestServer(t)
	first := submissionBody(t, srv, state.ReviewPayload{SubmissionID: "retry-1", Verdict: state.VerdictApproved, Comments: []state.LineComment{}})
	second := submissionBody(t, srv, state.ReviewPayload{SubmissionID: "retry-1", Verdict: state.VerdictNeedsChange, Comments: []state.LineComment{}})
	for _, body := range []string{first, second} {
		req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", srv.csrfToken)
		resp := httptest.NewRecorder()
		srv.mux.ServeHTTP(resp, req)
		if body == first && resp.Code != http.StatusOK {
			t.Fatalf("first submission status = %d: %s", resp.Code, resp.Body.String())
		}
		if body == second && resp.Code != http.StatusConflict {
			t.Fatalf("conflicting retry status = %d, want 409: %s", resp.Code, resp.Body.String())
		}
	}
}

func TestDraftRoutePersistsRecoverableReviewState(t *testing.T) {
	srv := setupTestServer(t)
	body := `{"summary":"draft summary","checkpointA":"base","checkpointB":"working-tree","comments":[{"id":"draft-1","filePath":"test.txt","lineNumber":1,"lineType":"new","content":"draft"}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/draft", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("expected draft save to succeed, got %d: %s", resp.Code, resp.Body.String())
	}

	session, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if session.Draft == nil || session.Draft.Summary != "draft summary" || len(session.Draft.Comments) != 1 {
		t.Fatalf("draft was not persisted: %+v", session.Draft)
	}
	if session.Draft.SnapshotID == "" {
		t.Fatal("draft snapshot provenance was not persisted")
	}
}

func TestDraftRouteRejectsStaleSnapshot(t *testing.T) {
	srv := setupTestServer(t)
	snapshot, err := srv.ComparisonSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srv.RepoInfo().Root, "test.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"snapshotId":%q,"summary":"stale"}`, snapshot.ID)
	req := httptest.NewRequest(http.MethodPost, "/api/draft", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusConflict {
		t.Fatalf("stale draft status = %d, want 409: %s", resp.Code, resp.Body.String())
	}
}

func TestDraftRouteRequiresCSRF(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/draft", bytes.NewBufferString(`{"summary":"draft"}`))
	resp := httptest.NewRecorder()
	srv.mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", resp.Code)
	}
}

func TestCSRFMiddleware(t *testing.T) {
	srv := setupTestServer(t)

	handler := srv.csrfMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest("POST", "/test", nil)
	w := httptest.NewRecorder()
	handler(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF token, got %d", w.Code)
	}

	req = httptest.NewRequest("POST", "/test", nil)
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	w = httptest.NewRecorder()
	handler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with correct CSRF token, got %d", w.Code)
	}

	req = httptest.NewRequest("GET", "/test", nil)
	w = httptest.NewRecorder()
	handler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET without CSRF, got %d", w.Code)
	}
}

func TestHandleReload(t *testing.T) {
	srv := setupTestServer(t)

	body := `{"base":"main"}`
	req := httptest.NewRequest("POST", "/api/reload", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.handleReload(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var result map[string]string
	json.NewDecoder(w.Body).Decode(&result)

	if result["base"] != "main" {
		t.Errorf("expected base 'main', got '%s'", result["base"])
	}
}

func TestHandleReloadRejectsUnknownBaseRef(t *testing.T) {
	srv := setupTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/reload", bytes.NewBufferString(`{"base":"does-not-exist"}`))
	w := httptest.NewRecorder()
	srv.handleReload(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown base status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if got := srv.GetBaseRef(); got != "" {
		t.Fatalf("invalid base changed active ref to %q", got)
	}
}

func TestReloadBasePreservesDraftsPerContext(t *testing.T) {
	srv := setupTestServer(t)
	if output, err := exec.Command("git", "-C", srv.RepoInfo().Root, "branch", "feature").CombinedOutput(); err != nil {
		t.Fatalf("create feature branch: %v\n%s", err, output)
	}

	if err := srv.SaveDraft(state.ReviewDraft{
		Summary: "main draft summary",
	}); err != nil {
		t.Fatal(err)
	}

	if err := srv.ReloadBase("feature"); err != nil {
		t.Fatal(err)
	}

	sessionFeature, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if sessionFeature.Draft != nil {
		t.Fatalf("expected feature context draft to be nil, got %+v", sessionFeature.Draft)
	}

	if err := srv.SaveDraft(state.ReviewDraft{
		Summary: "feature draft summary",
	}); err != nil {
		t.Fatal(err)
	}

	if err := srv.ReloadBase("main"); err != nil {
		t.Fatal(err)
	}

	sessionMain, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if sessionMain.Draft == nil || sessionMain.Draft.Summary != "main draft summary" {
		t.Fatalf("expected main draft to be preserved, got %+v", sessionMain.Draft)
	}
}

func TestHandleDiff(t *testing.T) {
	srv := setupTestServer(t)
	repoInfo := srv.RepoInfo()

	os.WriteFile(filepath.Join(repoInfo.Root, "test.txt"), []byte("hello world"), 0644)
	exec.Command("git", "-C", repoInfo.Root, "add", ".").Run()
	exec.Command("git", "-C", repoInfo.Root, "commit", "-m", "update").Run()

	head, _ := git.Run(repoInfo.Root, "rev-parse", "HEAD")
	base, _ := git.Run(repoInfo.Root, "rev-parse", "HEAD~1")

	fd, err := git.GetDiffWithContext(repoInfo.Root, base, head, "test.txt", "3")
	if err != nil {
		t.Fatalf("get diff: %v", err)
	}

	if fd.Path != "test.txt" {
		t.Errorf("expected path 'test.txt', got '%s'", fd.Path)
	}
}

func TestJSONError(t *testing.T) {
	w := httptest.NewRecorder()
	jsonError(w, "test error", http.StatusBadRequest)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}

	var result map[string]string
	json.NewDecoder(w.Body).Decode(&result)

	if result["error"] != "test error" {
		t.Errorf("expected error 'test error', got '%s'", result["error"])
	}
}

func TestRepositoryKeyCanonicalizesSymlinks(t *testing.T) {
	tempDir := t.TempDir()
	realRepo := filepath.Join(tempDir, "real")
	if err := os.MkdirAll(realRepo, 0755); err != nil {
		t.Fatal(err)
	}
	symlinkRepo := filepath.Join(tempDir, "symlink")
	if err := os.Symlink(realRepo, symlinkRepo); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}

	keyReal := git.RepositoryKey(realRepo)
	keySymlink := git.RepositoryKey(symlinkRepo)
	if keyReal != keySymlink {
		t.Fatalf("expected symlinked repo path to produce same key %q, got %q", keyReal, keySymlink)
	}
}

func TestSubmitReviewHonorsDisableAutoResolve(t *testing.T) {
	srv := setupTestServer(t)
	body := submissionBody(t, srv, state.ReviewPayload{Verdict: state.VerdictNeedsChange, Summary: "changes needed", DisableAutoResolve: true, Comments: []state.LineComment{{FilePath: "test.txt", LineNumber: 1, LineType: "new", Content: "fix this"}}})
	req := httptest.NewRequest(http.MethodPost, "/api/submit-review", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", srv.csrfToken)
	w := httptest.NewRecorder()
	srv.mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected submit to succeed, got %d: %s", w.Code, w.Body.String())
	}

	session, err := srv.Store().LoadSession()
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Comments) != 1 || session.Comments[0].Resolved {
		t.Fatalf("expected comment to remain unresolved with disableAutoResolve: true, got %+v", session.Comments)
	}
}
