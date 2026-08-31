package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMCPRequestResponse(t *testing.T) {

	reqJSON := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`
	var req Request
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}

	if req.JSONRPC != "2.0" {
		t.Errorf("expected jsonrpc 2.0, got %s", req.JSONRPC)
	}
	if req.Method != "initialize" {
		t.Errorf("expected method 'initialize', got '%s'", req.Method)
	}
	if req.ID != float64(1) {
		t.Errorf("expected id 1, got %v", req.ID)
	}
}

func TestMCPResponseEncoding(t *testing.T) {
	resp := Response{
		JSONRPC: "2.0",
		ID:      1,
		Result: map[string]interface{}{
			"protocolVersion": "2024-11-05",
		},
	}

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}

	var decoded Response
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if decoded.JSONRPC != "2.0" {
		t.Errorf("expected jsonrpc 2.0, got %s", decoded.JSONRPC)
	}
}

func TestCodeReviewToolSchemaIncludesScopeAndOutputContract(t *testing.T) {
	input := strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\",\"params\":{}}\n")
	var output bytes.Buffer
	if err := runMCPWithIO(context.Background(), MCPOpts{}, input, &output); err != nil {
		t.Fatalf("run MCP: %v", err)
	}
	var response Response
	if err := json.Unmarshal([]byte(strings.TrimSpace(output.String())), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	result, ok := response.Result.(map[string]interface{})
	if !ok {
		t.Fatalf("result type = %T", response.Result)
	}
	tools, ok := result["tools"].([]interface{})
	if !ok || len(tools) < 2 {
		t.Fatalf("tools = %#v", result["tools"])
	}
	tool, ok := tools[0].(map[string]interface{})
	if !ok {
		t.Fatalf("tool type = %T", tools[0])
	}
	schema := tool["inputSchema"].(map[string]interface{})
	properties := schema["properties"].(map[string]interface{})
	for _, name := range []string{"paths", "pathspecs", "workspaceRoot", "repositoryKey", "includeSubmodules", "baseRef", "headRef", "comparisonMode", "includeWorkingTree", "depth", "maxContexts", "contractVersion"} {
		if _, ok := properties[name]; !ok {
			t.Fatalf("input schema does not expose %s", name)
		}
	}
	if _, ok := tool["outputSchema"]; !ok {
		t.Fatal("tool does not expose outputSchema")
	}
	outputSchema := tool["outputSchema"].(map[string]interface{})
	outputProperties := outputSchema["properties"].(map[string]interface{})
	for _, name := range []string{"schemaVersion", "reviewRunId", "contextKey", "baseRef", "pointA", "pointB", "snapshotDigest", "coverage", "status", "cancellationReason"} {
		if _, ok := outputProperties[name]; !ok {
			t.Fatalf("output schema does not expose %s", name)
		}
	}
	foundDiscover := false
	foundLifecycle := map[string]bool{}
	for _, rawTool := range tools {
		candidate, ok := rawTool.(map[string]interface{})
		if ok && candidate["name"] == "hitl_discover_contexts" {
			foundDiscover = true
		}
		if ok {
			if name, ok := candidate["name"].(string); ok {
				foundLifecycle[name] = true
			}
		}
	}
	if !foundDiscover {
		t.Fatal("tools/list does not expose hitl_discover_contexts")
	}
	for _, name := range []string{"hitl_review_start", "hitl_review_status", "hitl_review_cancel", "hitl_review_resume"} {
		if !foundLifecycle[name] {
			t.Fatalf("tools/list does not expose %s", name)
		}
	}
}

func TestToolCallRejectsUnsupportedContractVersion(t *testing.T) {
	result := handleToolCall(context.Background(), Request{
		Params: map[string]interface{}{
			"name": "hitl_review",
			"arguments": map[string]interface{}{
				"contractVersion": 2,
			},
		},
	}, MCPOpts{NoOpen: true}, NewWithIO(strings.NewReader(""), &bytes.Buffer{}))
	response := result.Result.(map[string]interface{})
	if response["isError"] != true {
		t.Fatalf("unsupported contract version must be rejected: %#v", response)
	}
}

func TestValidateReviewPathsRejectsContextEscape(t *testing.T) {
	if err := validateReviewPaths([]string{"../outside.go"}); err == nil {
		t.Fatal("expected path outside selected repository to be rejected")
	}
	if err := validateReviewPaths([]string{"nested/file.go", "notes/plan.md"}); err != nil {
		t.Fatalf("repository-relative paths must be accepted: %v", err)
	}
}

func TestMCPServerSend(t *testing.T) {
	var buf bytes.Buffer
	srv := &Server{
		writer: json.NewEncoder(&buf),
	}

	resp := Response{
		JSONRPC: "2.0",
		ID:      1,
		Result:  "test",
	}
	srv.send(resp)

	var decoded Response
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if decoded.Result != "test" {
		t.Errorf("expected result 'test', got %v", decoded.Result)
	}
}

func TestMCPServerSendNotification(t *testing.T) {
	var buf bytes.Buffer
	srv := &Server{
		writer: json.NewEncoder(&buf),
	}

	srv.SendNotification("test/notification", map[string]string{"key": "value"})

	var decoded map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if decoded["method"] != "test/notification" {
		t.Errorf("expected method 'test/notification', got '%s'", decoded["method"])
	}
	if decoded["jsonrpc"] != "2.0" {
		t.Errorf("expected jsonrpc 2.0, got '%s'", decoded["jsonrpc"])
	}

	if _, ok := decoded["id"]; ok {
		t.Error("notification should not have id field")
	}
}

func TestRPCError(t *testing.T) {
	err := &RPCError{
		Code:    -32601,
		Message: "method not found",
	}

	if err.Code != -32601 {
		t.Errorf("expected code -32601, got %d", err.Code)
	}
	if err.Message != "method not found" {
		t.Errorf("expected message 'method not found', got '%s'", err.Message)
	}
}

func TestMCPServerRunInitialize(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	handler := func(_ context.Context, req Request) HandlerResult {
		if req.Method == "initialize" {
			return HandlerResult{
				Result: map[string]interface{}{
					"protocolVersion": "2024-11-05",
					"serverInfo": map[string]interface{}{
						"name":    "test",
						"version": "1.0.0",
					},
				},
			}
		}
		return HandlerResult{Error: &RPCError{Code: -32601, Message: "not found"}}
	}

	err := srv.Run(context.Background(), handler)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("expected at least one output line")
	}

	var resp Response
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("expected no error, got %v", resp.Error)
	}
	if resp.Result == nil {
		t.Error("expected result")
	}
}

func TestMCPServerRunNotification(t *testing.T) {

	input := `{"jsonrpc":"2.0","method":"notifications/initialized"}
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	handler := func(_ context.Context, req Request) HandlerResult {
		if req.Method == "notifications/initialized" {
			return HandlerResult{IsNil: true}
		}
		return HandlerResult{Error: &RPCError{Code: -32601, Message: "not found"}}
	}

	err := srv.Run(context.Background(), handler)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()

	if output.Len() > 0 {
		t.Errorf("expected no output for notification, got: %s", output.String())
	}
}

func TestMCPServerRunUnknownMethod(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":1,"method":"unknown/method","params":{}}
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	handler := func(_ context.Context, req Request) HandlerResult {
		return HandlerResult{Error: &RPCError{Code: -32601, Message: "method not found"}}
	}

	err := srv.Run(context.Background(), handler)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("expected at least one output line")
	}

	var resp Response
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.Error == nil {
		t.Error("expected error for unknown method")
	}
	if resp.Error.Code != -32601 {
		t.Errorf("expected error code -32601, got %d", resp.Error.Code)
	}
}

func TestMCPServerSuppressesResponsesForAnyNotification(t *testing.T) {
	input := `{"jsonrpc":"2.0","method":"custom/notification","params":{}}` + "\n"
	var output bytes.Buffer
	srv := NewWithIO(strings.NewReader(input), &output)
	err := srv.Run(context.Background(), func(_ context.Context, _ Request) HandlerResult {
		return HandlerResult{Error: &RPCError{Code: -32601, Message: "not found"}}
	})
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()
	if output.Len() != 0 {
		t.Fatalf("notification unexpectedly produced output: %s", output.String())
	}
}

func TestMCPServerRunMalformedJSON(t *testing.T) {
	input := `not valid json
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	handler := func(_ context.Context, req Request) HandlerResult {
		return HandlerResult{Result: "should not reach"}
	}

	err := srv.Run(context.Background(), handler)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("expected at least one output line for parse error")
	}

	var resp Response
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.Error == nil {
		t.Error("expected parse error")
	}
	if resp.Error.Code != -32700 {
		t.Errorf("expected parse error code -32700, got %d", resp.Error.Code)
	}
}

func TestMCPServerRunToolError(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"test"}}
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	handler := func(_ context.Context, req Request) HandlerResult {
		return HandlerResult{
			Result: map[string]interface{}{
				"content": []map[string]interface{}{
					{"type": "text", "text": "error: something failed"},
				},
				"isError": true,
			},
		}
	}

	err := srv.Run(context.Background(), handler)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) == 0 {
		t.Fatal("expected at least one output line")
	}

	var resp Response
	if err := json.Unmarshal([]byte(lines[0]), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.Error != nil {
		t.Errorf("expected no RPC error for tool-level error, got %v", resp.Error)
	}

	result, ok := resp.Result.(map[string]interface{})
	if !ok {
		t.Fatal("expected result to be a map")
	}
	if result["isError"] != true {
		t.Error("expected isError to be true")
	}
}

func TestMCPServerRunMultipleRequests(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	handler := func(_ context.Context, req Request) HandlerResult {
		switch req.Method {
		case "initialize":
			return HandlerResult{Result: map[string]interface{}{"protocolVersion": "2024-11-05"}}
		case "notifications/initialized":
			return HandlerResult{IsNil: true}
		case "tools/list":
			return HandlerResult{Result: map[string]interface{}{"tools": []interface{}{}}}
		default:
			return HandlerResult{Error: &RPCError{Code: -32601, Message: "not found"}}
		}
	}

	err := srv.Run(context.Background(), handler)
	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	srv.Wait()

	outputStr := strings.TrimSpace(output.String())
	lines := strings.Split(outputStr, "\n")

	var nonEmpty []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			nonEmpty = append(nonEmpty, l)
		}
	}

	if len(nonEmpty) != 2 {
		t.Fatalf("expected 2 responses (notification has none), got %d: %v", len(nonEmpty), nonEmpty)
	}

	for i, line := range nonEmpty {
		var resp Response
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Errorf("response %d: unmarshal error: %v", i, err)
		}
		if resp.JSONRPC != "2.0" {
			t.Errorf("response %d: expected jsonrpc 2.0, got %s", i, resp.JSONRPC)
		}
	}
}

func TestMCPServerCancellationIsRequestScoped(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{}}
{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}
`
	var output bytes.Buffer
	srv := &Server{
		reader: bufio.NewScanner(strings.NewReader(input)),
		writer: json.NewEncoder(&output),
	}

	started := make(chan struct{})
	handler := func(ctx context.Context, req Request) HandlerResult {
		if req.Method != "tools/call" {
			return HandlerResult{IsNil: true}
		}
		close(started)
		<-ctx.Done()
		return HandlerResult{Result: map[string]interface{}{"cancelled": true}}
	}

	if err := srv.Run(context.Background(), handler); err != nil {
		t.Fatalf("run error: %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("tool handler did not start")
	}
	srv.Wait()

	var response Response
	if err := json.Unmarshal([]byte(strings.TrimSpace(output.String())), &response); err != nil {
		t.Fatalf("decode response: %v; output=%q", err, output.String())
	}
	result, ok := response.Result.(map[string]interface{})
	if !ok || result["cancelled"] != true {
		t.Fatalf("expected cancelled result, got %#v", response.Result)
	}
}
