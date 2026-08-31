package git

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// GetMergeBase finds the merge base between two refs.
func GetMergeBase(dir, ref1, ref2 string) (string, error) {
	return GetMergeBaseContext(context.Background(), dir, ref1, ref2)
}

func GetMergeBaseContext(ctx context.Context, dir, ref1, ref2 string) (string, error) {
	return RunContext(ctx, dir, "merge-base", ref1, ref2)
}

// GetCheckpoints returns the commit chain from merge-base to HEAD using
// first-parent ordering, plus a working tree node at the end.
// First-parent ordering ensures deterministic linear timeline even for
// merge commits.
func GetCheckpoints(dir, base string) ([]Checkpoint, error) {
	return GetCheckpointsContext(context.Background(), dir, base)
}

// GetCheckpointsContext returns the commit timeline while honoring request
// cancellation from the HTTP or MCP caller.
func GetCheckpointsContext(ctx context.Context, dir, base string) ([]Checkpoint, error) {
	head, err := RunContext(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("get HEAD: %w", err)
	}

	mergeBase, err := GetMergeBaseContext(ctx, dir, base, head)
	if err != nil {
		return nil, fmt.Errorf("get merge-base: %w", err)
	}

	lines, err := RunLinesContext(ctx, dir, "log", "--first-parent", "--format=%H|%h|%an|%ae|%aI|%s", mergeBase+"..HEAD")
	if err != nil {
		return nil, fmt.Errorf("get log: %w", err)
	}

	checkpoints := make([]Checkpoint, 0, len(lines)+2)
	for _, line := range lines {
		cp, err := parseCheckpointLine(line)
		if err != nil {
			return nil, fmt.Errorf("parse checkpoint: %w", err)
		}
		checkpoints = append(checkpoints, cp)
	}

	for i, j := 0, len(checkpoints)-1; i < j; i, j = i+1, j-1 {
		checkpoints[i], checkpoints[j] = checkpoints[j], checkpoints[i]
	}

	checkpoints = append([]Checkpoint{{
		SHA:      mergeBase,
		ShortSHA: shortSHA(mergeBase),
		Message:  "merge-base",
	}}, checkpoints...)

	checkpoints = append(checkpoints, Checkpoint{
		SHA:      "working-tree",
		ShortSHA: "working",
		Message:  "Working Tree",
		IsLatest: true,
	})

	return checkpoints, nil
}

// GetFileTouchMap returns a map of commit SHA -> set of files touched.
// It batches all checkpoint commits into a single git diff-tree process via stdin.
func GetFileTouchMap(dir string, checkpoints []Checkpoint) (map[string]map[string]bool, error) {
	return GetFileTouchMapContext(context.Background(), dir, checkpoints)
}

// GetFileTouchMapContext batches checkpoint file lookup and honors
// cancellation while bounding Git output through the package limits.
func GetFileTouchMapContext(ctx context.Context, dir string, checkpoints []Checkpoint) (map[string]map[string]bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := make(map[string]map[string]bool)
	var shas []string
	for _, cp := range checkpoints {
		if cp.IsLatest || cp.SHA == "working-tree" || cp.SHA == "" {
			continue
		}
		result[cp.SHA] = make(map[string]bool)
		shas = append(shas, cp.SHA)
	}
	if len(shas) == 0 {
		return result, nil
	}

	cmd := exec.CommandContext(ctx, "git", "diff-tree", "--stdin", "--name-only", "-r", "--root", "--format=COMMIT:%H")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(strings.Join(shas, "\n") + "\n")
	var stdout, stderr boundedBuffer
	stdout.limit = maxGitOutputLimit()
	stderr.limit = maxGitStderr
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := stdout.Bytes()
	if stdout.exceeded || stderr.exceeded {
		return nil, fmt.Errorf("git diff-tree: %w", errGitOutputLimit)
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("git diff-tree: %w", ctxErr)
		}
		return nil, fmt.Errorf("get file touch map: %w", err)
	}

	var currentSHA string
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "COMMIT:") {
			currentSHA = strings.TrimPrefix(line, "COMMIT:")
			if _, exists := result[currentSHA]; !exists {
				result[currentSHA] = make(map[string]bool)
			}
			continue
		}
		if currentSHA != "" && result[currentSHA] != nil {
			result[currentSHA][line] = true
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse file touch map: %w", err)
	}

	return result, nil
}

func parseCheckpointLine(line string) (Checkpoint, error) {
	parts := strings.SplitN(line, "|", 6)
	if len(parts) < 6 {
		return Checkpoint{}, fmt.Errorf("invalid log line: %s", line)
	}

	date, err := time.Parse(time.RFC3339, parts[4])
	if err != nil {
		return Checkpoint{}, fmt.Errorf("invalid commit timestamp %q: %w", parts[4], err)
	}
	if parts[0] == "" || parts[1] == "" {
		return Checkpoint{}, fmt.Errorf("missing commit SHA")
	}

	return Checkpoint{
		SHA:      parts[0],
		ShortSHA: parts[1],
		Author:   parts[2],
		Date:     date,
		Message:  parts[5],
	}, nil
}

func shortSHA(sha string) string {
	if len(sha) <= 8 {
		return sha
	}
	return sha[:8]
}
