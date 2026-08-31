// Package logging provides the process-wide diagnostic logging primitives.
package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
)

const maxDiagnosticValueLength = 4096

type contextKey uint8

const (
	loggerKey contextKey = iota
	requestIDKey
)

// ParseLevel parses the supported diagnostic log levels.
func ParseLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	case "off", "none", "disabled":

		return slog.Level(100), nil
	default:
		return 0, fmt.Errorf("invalid log level %q (want off, debug, info, warn, or error)", value)
	}
}

// New creates a text logger writing to writer. A nil writer defaults to stderr.
func New(level string, writer io.Writer) (*slog.Logger, error) {
	parsed, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	if writer == nil {
		writer = os.Stderr
	}
	return slog.New(slog.NewTextHandler(writer, &slog.HandlerOptions{Level: parsed})), nil
}

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// Logger returns the logger attached to ctx, or a discard logger when the
// caller is outside an instrumented request.
func Logger(ctx context.Context) *slog.Logger {
	if ctx == nil {
		return discardLogger
	}
	if logger, ok := ctx.Value(loggerKey).(*slog.Logger); ok && logger != nil {
		return logger
	}
	return discardLogger
}

// WithLogger attaches logger to ctx for downstream Git and HTTP operations.
func WithLogger(ctx context.Context, logger *slog.Logger) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, loggerKey, logger)
}

// WithRequestID attaches a request correlation ID to ctx.
func WithRequestID(ctx context.Context, requestID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestIDKey, requestID)
}

// RequestID returns the request correlation ID attached to ctx.
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	requestID, _ := ctx.Value(requestIDKey).(string)
	return requestID
}

// DiagnosticValue bounds untrusted command output before it enters a log
// record. It preserves the beginning, where Git normally puts the actionable
// error, and marks truncation explicitly.
func DiagnosticValue(value string) string {
	if len(value) <= maxDiagnosticValueLength {
		return value
	}
	return value[:maxDiagnosticValueLength] + "…[truncated]"
}
