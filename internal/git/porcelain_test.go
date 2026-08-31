package git

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseGitOutputSize(t *testing.T) {
	tests := map[string]int64{
		"32":      32,
		"128MiB":  128 << 20,
		"256 MB":  256_000_000,
		"1GiB":    1 << 30,
		"1024KiB": 1024 << 10,
		"2.5MiB":  2_5 << 20 / 10,
	}
	for input, want := range tests {
		got, err := ParseGitOutputSize(input)
		if err != nil {
			t.Errorf("ParseGitOutputSize(%q): %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("ParseGitOutputSize(%q) = %d, want %d", input, got, want)
		}
	}
	for _, input := range []string{"", "-1", "0", "12XB", "2GiB"} {
		if _, err := ParseGitOutputSize(input); err == nil {
			t.Errorf("ParseGitOutputSize(%q) unexpectedly succeeded", input)
		}
	}
}

func TestSetMaxGitOutputLimit(t *testing.T) {
	original := MaxGitOutputLimit()
	t.Cleanup(func() { _ = SetMaxGitOutputLimit(original) })
	if err := SetMaxGitOutputLimit(64 << 20); err != nil {
		t.Fatal(err)
	}
	if got := MaxGitOutputLimit(); got != 64<<20 {
		t.Fatalf("MaxGitOutputLimit() = %d, want %d", got, 64<<20)
	}
}

func TestBoundedBufferReadFromHonorsLimit(t *testing.T) {
	var buffer boundedBuffer
	buffer.limit = 4

	_, err := io.Copy(&buffer, strings.NewReader("12345"))
	if !errors.Is(err, errGitOutputLimit) {
		t.Fatalf("io.Copy error = %v, want %v", err, errGitOutputLimit)
	}
	if buffer.Len() != 4 || !buffer.exceeded {
		t.Fatalf("buffer length/exceeded = %d/%v, want 4/true", buffer.Len(), buffer.exceeded)
	}
}

type chunkReader struct {
	data []byte
}

func (r *chunkReader) Read(target []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(target, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestBoundedBufferReadFromUsesLimitWhenReaderHasNoOptimizedWriter(t *testing.T) {
	var buffer boundedBuffer
	buffer.limit = 4
	reader := &chunkReader{data: []byte("12345")}

	_, err := buffer.ReadFrom(reader)
	if !errors.Is(err, errGitOutputLimit) {
		t.Fatalf("ReadFrom error = %v, want %v", err, errGitOutputLimit)
	}
	if buffer.Len() != 4 || !buffer.exceeded {
		t.Fatalf("buffer length/exceeded = %d/%v, want 4/true", buffer.Len(), buffer.exceeded)
	}
}

func TestRunContextHonorsCancellation(t *testing.T) {
	dir := setupTestRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := RunContext(ctx, dir, "status", "--porcelain")
	if err == nil {
		t.Fatal("expected canceled Git command to return an error")
	}
	if ctx.Err() == nil {
		t.Fatal("test context should be canceled")
	}
}

func setupTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %s", out)
	}
	configureTestRepo(t, dir)
	return dir
}

func configureTestRepo(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{
		{"config", "user.email", "test@test.com"},
		{"config", "user.name", "Test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
}

func TestRun(t *testing.T) {
	dir := setupTestRepo(t)
	result, err := Run(dir, "status", "--porcelain")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "" {
		t.Errorf("expected empty status, got: %s", result)
	}
}

func TestRunBytes(t *testing.T) {
	dir := setupTestRepo(t)
	data, err := RunBytes(dir, "status", "--porcelain")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(data) != 0 {
		t.Errorf("expected empty output, got %d bytes", len(data))
	}
}

func TestRunLines(t *testing.T) {
	dir := setupTestRepo(t)
	os.WriteFile(filepath.Join(dir, "test.txt"), []byte("hello"), 0644)
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()

	lines, err := RunLines(dir, "log", "--oneline")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(lines) != 1 {
		t.Errorf("expected 1 log line, got %d: %v", len(lines), lines)
	}
}

func TestRunError(t *testing.T) {
	dir := t.TempDir()
	_, err := Run(dir, "status")
	if err == nil {
		t.Fatal("expected error for non-git directory")
	}
}
