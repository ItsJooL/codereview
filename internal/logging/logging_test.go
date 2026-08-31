package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestParseLevel(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  slog.Level
	}{
		{name: "error", input: "error", want: slog.LevelError},
		{name: "warning alias", input: "warning", want: slog.LevelWarn},
		{name: "warn", input: "WARN", want: slog.LevelWarn},
		{name: "info", input: "info", want: slog.LevelInfo},
		{name: "debug", input: "debug", want: slog.LevelDebug},
		{name: "off", input: "off", want: slog.Level(100)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseLevel(tt.input)
			if err != nil {
				t.Fatalf("ParseLevel(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("ParseLevel(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
	if _, err := ParseLevel("verbose"); err == nil {
		t.Fatal("ParseLevel(verbose) unexpectedly succeeded")
	}
}

func TestNewLoggerWritesStructuredDiagnosticsAndTruncatesValues(t *testing.T) {
	var output bytes.Buffer
	logger, err := New("debug", &output)
	if err != nil {
		t.Fatal(err)
	}
	logger.Debug("git operation failed", "command", []string{"status", "--porcelain"}, "stderr", DiagnosticValue(strings.Repeat("x", maxDiagnosticValueLength+100)))
	if !strings.Contains(output.String(), "level=DEBUG") || !strings.Contains(output.String(), "git operation failed") {
		t.Fatalf("missing structured diagnostic: %q", output.String())
	}
	if strings.Contains(output.String(), strings.Repeat("x", maxDiagnosticValueLength+1)) {
		t.Fatal("diagnostic value was not bounded")
	}
}

func TestLoggerContextRoundTrip(t *testing.T) {
	logger, err := New("error", &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithLogger(t.Context(), logger)
	if Logger(ctx) != logger {
		t.Fatal("Logger did not return the context logger")
	}
	ctx = WithRequestID(ctx, "req-42")
	if got := RequestID(ctx); got != "req-42" {
		t.Fatalf("RequestID = %q, want req-42", got)
	}
}

func TestOffLoggerDoesNotWriteDiagnostics(t *testing.T) {
	var output bytes.Buffer
	logger, err := New("off", &output)
	if err != nil {
		t.Fatal(err)
	}
	logger.Error("must not be emitted")
	if output.Len() != 0 {
		t.Fatalf("off logger wrote %q", output.String())
	}
}
