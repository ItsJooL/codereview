package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	git "itsjool.com/code-review/internal/git"
	"itsjool.com/code-review/internal/logging"
)

func TestRequestTimeoutValidation(t *testing.T) {
	if err := ValidateRequestTimeout(2 * time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, timeout := range []time.Duration{0, time.Second - 1, MaxRequestTimeout + time.Second} {
		if err := ValidateRequestTimeout(timeout); err == nil {
			t.Errorf("ValidateRequestTimeout(%s) unexpectedly succeeded", timeout)
		}
	}
}

func newTestLogger(t *testing.T, output *bytes.Buffer) *slog.Logger {
	t.Helper()
	logger, err := logging.New("debug", output)
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

func TestNewServerDiagnosticsAreOffByDefault(t *testing.T) {
	var output bytes.Buffer
	srv := New(ServerOpts{LogWriter: &output}, &git.RepoInfo{})
	srv.logger.Error("must not be emitted")
	if output.Len() != 0 {
		t.Fatalf("default server logger wrote %q", output.String())
	}
}

func TestRequestLoggingAddsIDAndRecordsResponse(t *testing.T) {
	srv := setupTestServer(t)
	var logs bytes.Buffer
	srv.logger = newTestLogger(t, &logs)

	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	resp := httptest.NewRecorder()
	srv.requestLoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := requestIDFromContext(r.Context()); got == "" {
			t.Fatal("request ID missing from context")
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("request deadline missing from context")
		}
		w.WriteHeader(http.StatusTeapot)
	})).ServeHTTP(resp, req)

	if got := resp.Header().Get("X-Request-ID"); got == "" {
		t.Fatal("request ID header missing")
	}
	if resp.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusTeapot)
	}
	logText := logs.String()
	if !strings.Contains(logText, "http request") || !strings.Contains(logText, "status=418") || !strings.Contains(logText, "request_id=") {
		t.Fatalf("request log missing fields: %q", logText)
	}
}

func TestRequestLoggingDoesNotLogQueryValues(t *testing.T) {
	srv := setupTestServer(t)
	var logs bytes.Buffer
	srv.logger = newTestLogger(t, &logs)

	req := httptest.NewRequest(http.MethodGet, "/api/diff/file.txt?snapshot=secret-snapshot&token=secret-token", nil)
	resp := httptest.NewRecorder()
	srv.requestLoggingMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	})).ServeHTTP(resp, req)

	if strings.Contains(logs.String(), "secret-snapshot") || strings.Contains(logs.String(), "secret-token") {
		t.Fatalf("request query values leaked into logs: %q", logs.String())
	}
}
