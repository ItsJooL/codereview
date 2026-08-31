package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"itsjool.com/code-review/internal/state"
)

func TestMCPJSONRPCToolCallCompletesReview(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback sockets unavailable in this test environment: %v", err)
	}
	_ = probe.Close()
	repo := setupMCPRepo(t)
	var output bytes.Buffer
	input := strings.NewReader(fmt.Sprintf(
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{}}\n"+
			"{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\",\"params\":{}}\n"+
			"{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"tools/call\",\"params\":{\"name\":\"hitl_review\",\"arguments\":{\"workingDirectory\":%q,\"baseBranch\":\"HEAD\"}}}\n",
		repo,
	))

	ctx := context.Background()
	err = runMCPWithIO(ctx, MCPOpts{
		StateDir: t.TempDir(),
		OpenBrowser: func(addr string) error {
			t.Helper()
			go submitE2EReview(t, addr)
			return nil
		},
	}, input, &output)
	if err != nil {
		t.Fatalf("run MCP: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d JSON-RPC messages, want initialize/list/progress/call: %s", len(lines), output.String())
	}
	var call Response
	progressSeen := false
	for _, line := range lines {
		var progress struct {
			Method string         `json:"method"`
			Params ProgressParams `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &progress); err != nil {
			t.Fatal(err)
		}
		if progress.Method == "notifications/progress" && progress.Params.Progress == 0 {
			progressSeen = true
		}
		var response Response
		if err := json.Unmarshal([]byte(line), &response); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(response.ID) == "3" {
			call = response
		}
	}
	if !progressSeen {
		t.Fatalf("expected initial waiting progress: %s", output.String())
	}
	if call.Error != nil {
		t.Fatalf("tool call returned RPC error: %+v", call.Error)
	}
	callResult, ok := call.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("tool result type = %T", call.Result)
	}
	structured, err := json.Marshal(callResult["structuredContent"])
	if err != nil {
		t.Fatal(err)
	}
	var contract state.CodeReviewResult
	if err := json.Unmarshal(structured, &contract); err != nil {
		t.Fatalf("unmarshal versioned result: %v", err)
	}
	if contract.SchemaVersion != MCPContractVersion || contract.ReviewRunID == "" || contract.ContextKey == "" || contract.SnapshotDigest == "" || contract.PointA == "" || contract.PointB == "" || contract.Status != "completed" {
		t.Fatalf("incomplete MCP contract result: %#v", contract)
	}
	encoded, err := json.Marshal(call.Result)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), "APPROVED") || !strings.Contains(string(encoded), "e2e") || !strings.Contains(string(encoded), repo) {
		t.Fatalf("tool result omitted structured review: %s", encoded)
	}
}

func TestResolveReviewRepositorySelectsRequestedSiblingWorkspaceContext(t *testing.T) {
	workspace := t.TempDir()
	alpha := filepath.Join(workspace, "alpha")
	beta := filepath.Join(workspace, "beta")
	for _, repo := range []string{alpha, beta} {
		if err := os.MkdirAll(repo, 0755); err != nil {
			t.Fatal(err)
		}
		setupMCPRepoAt(t, repo)
	}
	info, workspaceRoot, err := resolveReviewRepository(context.Background(), workspace, workspace, "repo:"+beta, false)
	if err != nil {
		t.Fatal(err)
	}
	if info.Root != beta || workspaceRoot != workspace {
		t.Fatalf("resolved repo=%q workspace=%q, want %q %q", info.Root, workspaceRoot, beta, workspace)
	}
}

func TestMCPJSONRPCToolCallSelectsSiblingWorkspaceContext(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback sockets unavailable in this test environment: %v", err)
	}
	_ = probe.Close()
	workspace := t.TempDir()
	alpha := filepath.Join(workspace, "alpha")
	beta := filepath.Join(workspace, "beta")
	for _, repo := range []string{alpha, beta} {
		if err := os.MkdirAll(repo, 0755); err != nil {
			t.Fatal(err)
		}
		setupMCPRepoAt(t, repo)
	}
	var output bytes.Buffer
	input := strings.NewReader(fmt.Sprintf(
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"hitl_review\",\"arguments\":{\"workingDirectory\":%q,\"workspaceRoot\":%q,\"repositoryKey\":%q,\"baseBranch\":\"HEAD\"}}}\n",
		workspace, workspace, "repo:"+beta,
	))
	if err := runMCPWithIO(context.Background(), MCPOpts{
		StateDir: t.TempDir(),
		OpenBrowser: func(addr string) error {
			go submitE2EReview(t, addr)
			return nil
		},
	}, input, &output); err != nil {
		t.Fatalf("run MCP: %v", err)
	}
	if !strings.Contains(output.String(), beta) {
		t.Fatalf("MCP result did not select %q: %s", beta, output.String())
	}
}

func TestResolveReviewRepositoryFailsClosedWhenWorkingDirectoryIsOutsideWorkspace(t *testing.T) {
	workspace := t.TempDir()
	outside := t.TempDir()
	repo := filepath.Join(workspace, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	setupMCPRepoAt(t, repo)

	_, _, err := resolveReviewRepositoryWithLimits(context.Background(), outside, workspace, "", false, 1, 10)
	if err == nil || !strings.Contains(err.Error(), "inside workspace") {
		t.Fatalf("error = %v, want fail-closed workspace selection error", err)
	}
}

func TestReviewRunManagerStartsReportsAndCancelsIndependentRun(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback sockets unavailable in this test environment: %v", err)
	}
	_ = probe.Close()
	repo := setupMCPRepo(t)
	manager := newReviewRunManager(context.Background(), MCPOpts{NoOpen: true, StateDir: t.TempDir(), BaseRef: "HEAD"}, NewWithIO(strings.NewReader(""), &bytes.Buffer{}))
	started, err := manager.start(map[string]interface{}{"workingDirectory": repo, "baseRef": "HEAD"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	id, _ := started["reviewRunId"].(string)
	if id == "" || started["status"] != runAwaitingUser {
		t.Fatalf("start result = %#v", started)
	}
	status, err := manager.status(id)
	if err != nil || status["status"] != runAwaitingUser {
		t.Fatalf("status = %#v, err = %v", status, err)
	}
	if _, err := manager.cancel(id); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status, err = manager.status(id)
		if err == nil && status["result"] != nil {
			if status["status"] != runCancelled {
				t.Fatalf("final status = %#v", status)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("cancelled run never produced a final result: %#v", status)
}

func TestMCPToolCallReportsBrowserOpenFailure(t *testing.T) {
	repo := setupMCPRepo(t)
	var output bytes.Buffer
	input := strings.NewReader(fmt.Sprintf(
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"hitl_review\",\"arguments\":{\"workingDirectory\":%q,\"baseBranch\":\"HEAD\"}}}\n",
		repo,
	))
	if err := runMCPWithIO(context.Background(), MCPOpts{
		StateDir: t.TempDir(),
		OpenBrowser: func(string) error {
			return errors.New("browser unavailable")
		},
	}, input, &output); err != nil {
		t.Fatalf("run MCP: %v", err)
	}
	if !strings.Contains(output.String(), "open browser: browser unavailable") {
		t.Fatalf("browser-open failure was not returned: %s", output.String())
	}
}

func TestBrowserLaunchersPreferConfiguredBrowserAndSupportLinuxDesktopFallbacks(t *testing.T) {
	launchers := browserLaunchers("linux", "firefox --new-window")
	if len(launchers) != 3 || strings.Join(launchers[0], " ") != "firefox --new-window" || strings.Join(launchers[1], " ") != "xdg-open" || strings.Join(launchers[2], " ") != "gio open" {
		t.Fatalf("Linux browser launchers = %#v", launchers)
	}
	if got := browserLaunchers("plan9", ""); len(got) != 0 {
		t.Fatalf("unsupported-platform launchers = %#v, want none", got)
	}
}

func submitE2EReview(t *testing.T, addr string) {
	t.Helper()
	infoResp, err := http.Get("http://" + addr + "/api/info")
	if err != nil {
		t.Errorf("get info: %v", err)
		return
	}
	defer infoResp.Body.Close()
	var info struct {
		CSRFToken  string `json:"csrfToken"`
		ContextKey string `json:"contextKey"`
		Snapshot   struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	if err := json.NewDecoder(infoResp.Body).Decode(&info); err != nil {
		t.Errorf("decode info: %v", err)
		return
	}
	payload := map[string]any{
		"submissionId": "mcp-e2e-submission",
		"contextKey":   info.ContextKey,
		"snapshotId":   info.Snapshot.ID,
		"verdict":      "APPROVED",
		"summary":      "e2e",
		"comments":     []any{},
	}
	canonical, err := json.Marshal(payload)
	if err != nil {
		t.Errorf("marshal submission identity: %v", err)
		return
	}
	digest := sha256.Sum256(canonical)
	payload["submissionDigest"] = fmt.Sprintf("%x", digest)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Errorf("marshal submission: %v", err)
		return
	}
	body := bytes.NewReader(raw)
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/api/submit-review", body)
	if err != nil {
		t.Errorf("create submit request: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", info.CSRFToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Errorf("submit review: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Errorf("submit status %d: %s", resp.StatusCode, data)
	}
}

func setupMCPRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	setupMCPRepoAt(t, dir)
	return dir
}

func setupMCPRepoAt(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
		{"config", "commit.gpgsign", "false"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "review.txt"), []byte("review\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "add", ".")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, output)
	}
	cmd = exec.Command("git", "commit", "-m", "initial")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, output)
	}
}
