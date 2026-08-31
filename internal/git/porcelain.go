package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"itsjool.com/code-review/internal/logging"
)

const (
	DefaultMaxGitOutput = 32 << 20
	MaxMaxGitOutput     = 1 << 30
	maxGitStderr        = 1 << 20
)

var errGitOutputLimit = errors.New("git command output exceeded the configured limit")

var configuredMaxGitOutput atomic.Int64

func init() {
	configuredMaxGitOutput.Store(DefaultMaxGitOutput)
}

// ParseGitOutputSize parses a positive byte count with an optional binary or
// decimal size suffix. Values above MaxMaxGitOutput are rejected because Git
// output is buffered in memory by the current command interface.
func ParseGitOutputSize(value string) (int64, error) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return 0, fmt.Errorf("Git output limit cannot be empty")
	}
	units := []struct {
		suffix string
		factor int64
	}{
		{"gib", 1 << 30},
		{"gb", 1_000_000_000},
		{"mib", 1 << 20},
		{"mb", 1_000_000},
		{"kib", 1 << 10},
		{"kb", 1_000},
		{"b", 1},
	}
	factor := int64(1)
	number := value
	for _, unit := range units {
		if strings.HasSuffix(value, unit.suffix) {
			factor = unit.factor
			number = strings.TrimSpace(strings.TrimSuffix(value, unit.suffix))
			break
		}
	}
	parsed, err := strconv.ParseFloat(number, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("invalid Git output limit %q (use a positive byte count such as 128MiB)", value)
	}
	limit := parsed * float64(factor)
	if limit > MaxMaxGitOutput || limit != float64(int64(limit)) {
		return 0, fmt.Errorf("Git output limit %q exceeds the maximum of 1GiB", value)
	}
	return int64(limit), nil
}

// SetMaxGitOutputLimit changes the per-command stdout limit used by Git
// operations in this process. It must be configured before serving requests.
func SetMaxGitOutputLimit(limit int64) error {
	if limit <= 0 || limit > MaxMaxGitOutput {
		return fmt.Errorf("Git output limit must be between 1 byte and 1GiB")
	}
	configuredMaxGitOutput.Store(limit)
	return nil
}

// MaxGitOutputLimit returns the current per-command Git stdout limit.
func MaxGitOutputLimit() int64 {
	return configuredMaxGitOutput.Load()
}

func maxGitOutputLimit() int {
	return int(MaxGitOutputLimit())
}

type boundedBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	remaining := b.limit - b.Len()
	if remaining <= 0 {
		b.exceeded = true
		return 0, errGitOutputLimit
	}
	if len(data) > remaining {
		_, _ = b.Buffer.Write(data[:remaining])
		b.exceeded = true
		return remaining, errGitOutputLimit
	}
	return b.Buffer.Write(data)
}

// WriteString prevents optimized writers such as strings.Reader from using
// bytes.Buffer's promoted WriteString implementation and bypassing Write.
func (b *boundedBuffer) WriteString(value string) (int, error) {
	return b.Write([]byte(value))
}

// ReadFrom is implemented explicitly because bytes.Buffer promotes its own
// ReadFrom method when embedded. os/exec prefers that method over Write,
// which would otherwise bypass the output limit and allow a huge Git response
// to accumulate in memory.
func (b *boundedBuffer) ReadFrom(reader io.Reader) (int64, error) {
	var total int64
	chunk := make([]byte, 32*1024)
	for {
		remaining := b.limit - b.Len()
		if remaining < 0 {
			remaining = 0
		}
		readSize := len(chunk)
		if remaining < readSize {

			readSize = remaining + 1
		}
		if readSize == 0 {
			readSize = 1
		}

		n, err := reader.Read(chunk[:readSize])
		if n > 0 {
			allowed := n
			if allowed > remaining {
				allowed = remaining
			}
			if allowed > 0 {
				_, _ = b.Buffer.Write(chunk[:allowed])
				total += int64(allowed)
			}
			if n > allowed {
				b.exceeded = true
				return total, errGitOutputLimit
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return total, nil
			}
			return total, err
		}
	}
}

func runContext(ctx context.Context, dir string, args ...string) ([]byte, []byte, error) {
	if ctx == nil {
		return nil, nil, fmt.Errorf("git %s: nil context", strings.Join(args, " "))
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnvironment()
	var stdout, stderr boundedBuffer
	stdout.limit = maxGitOutputLimit()
	stderr.limit = maxGitStderr
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	started := time.Now()
	err := cmd.Run()
	logGitOperation(ctx, dir, args, started, stdout.Bytes(), stderr.Bytes(), err, stdout.exceeded || stderr.exceeded)
	if stdout.exceeded || stderr.exceeded {
		return stdout.Bytes(), stderr.Bytes(), fmt.Errorf("git %s: %w", strings.Join(args, " "), errGitOutputLimit)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, stderr.Bytes(), fmt.Errorf("git %s: %w", strings.Join(args, " "), ctxErr)
		}
		return nil, stderr.Bytes(), err
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}

func gitEnvironment() []string {
	env := os.Environ()
	for i, value := range env {
		if strings.HasPrefix(value, "GIT_OPTIONAL_LOCKS=") {
			env[i] = "GIT_OPTIONAL_LOCKS=0"
			return env
		}
	}
	return append(env, "GIT_OPTIONAL_LOCKS=0")
}

func logGitOperation(ctx context.Context, dir string, args []string, started time.Time, stdout, stderr []byte, err error, outputLimit bool) {
	logger := logging.Logger(ctx)
	attrs := []any{
		"request_id", logging.RequestID(ctx),
		"repository", dir,
		"command", args,
		"duration_ms", time.Since(started).Milliseconds(),
		"stdout_bytes", len(stdout),
		"stderr_bytes", len(stderr),
	}
	if outputLimit {
		attrs = append(attrs, "category", "output_limit")
		if err != nil {
			attrs = append(attrs, "error", err.Error())
		}
		logger.ErrorContext(ctx, "git operation failed", attrs...)
		return
	}
	if err != nil {
		category := "command_error"
		if ctxErr := ctx.Err(); ctxErr != nil {
			category = ctxErr.Error()
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			category = fmt.Sprintf("exit_%d", exitErr.ExitCode())
		}
		attrs = append(attrs, "category", category, "error", err.Error())
		if len(stderr) > 0 {
			attrs = append(attrs, "stderr", logging.DiagnosticValue(string(stderr)))
		}
		logger.ErrorContext(ctx, "git operation failed", attrs...)
		return
	}
	logger.DebugContext(ctx, "git operation completed", attrs...)
}

// Run executes a git command and returns trimmed stdout.
func Run(dir string, args ...string) (string, error) {
	return RunContext(context.Background(), dir, args...)
}

// RunContext executes a Git command and honors cancellation from ctx.
func RunContext(ctx context.Context, dir string, args ...string) (string, error) {
	stdout, _, err := runContext(ctx, dir, args...)
	if err != nil {
		return "", fmt.Errorf("git operation failed: %w", err)
	}
	return strings.TrimSpace(string(stdout)), nil
}

// RunBytes executes a git command and returns raw stdout.
func RunBytes(dir string, args ...string) ([]byte, error) {
	return RunBytesContext(context.Background(), dir, args...)
}

// RunBytesContext executes a Git command and returns raw stdout while honoring ctx.
func RunBytesContext(ctx context.Context, dir string, args ...string) ([]byte, error) {
	stdout, _, err := runContext(ctx, dir, args...)
	if err != nil {
		return nil, fmt.Errorf("git operation failed: %w", err)
	}
	return stdout, nil
}

// RunBytesContextPartial is the bounded-listing variant for read-only
// navigators. If Git exceeds the configured stdout budget it returns the
// complete records available before the limit and truncated=true, allowing a
// caller to show a usable partial result with an explicit warning. Commands
// whose output is itself required for correctness (snapshots, diffs) should
// continue to use RunBytesContext and fail closed.
func RunBytesContextPartial(ctx context.Context, dir string, args ...string) (output []byte, truncated bool, err error) {
	stdout, _, runErr := runContext(ctx, dir, args...)
	if runErr != nil {
		if errors.Is(runErr, errGitOutputLimit) {
			return stdout, true, nil
		}
		return nil, false, fmt.Errorf("git operation failed: %w", runErr)
	}
	return stdout, false, nil
}

// RunLines executes a git command and returns non-empty lines.
func RunLines(dir string, args ...string) ([]string, error) {
	return RunLinesContext(context.Background(), dir, args...)
}

// RunLinesContext executes a Git command, splits non-empty lines, and honors ctx.
func RunLinesContext(ctx context.Context, dir string, args ...string) ([]string, error) {
	out, err := RunContext(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	lines := strings.Split(out, "\n")
	result := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			result = append(result, l)
		}
	}
	return result, nil
}

var _ io.Writer = (*boundedBuffer)(nil)
