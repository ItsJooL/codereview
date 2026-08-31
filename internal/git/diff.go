package git

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxDiffResponseLines = 5000
	maxDiffResponseBytes = 4 << 20
)

// GetDiff returns the structured diff for a file between two refs.
// If b is empty, compares against the working tree.
func GetDiff(dir, a, b, filePath string) (*FileDiff, error) {
	return GetDiffWithContextContext(context.Background(), dir, a, b, filePath, "3")
}

// GetDiffWithContext returns the structured diff with configurable context lines.
// If b is empty, compares against the working tree.
func GetDiffWithContext(dir, a, b, filePath, contextLines string) (*FileDiff, error) {
	return GetDiffWithContextContext(context.Background(), dir, a, b, filePath, contextLines)
}

// GetDiffWithContextContext is the cancellation-aware diff operation used by
// HTTP handlers. Large diffs must stop when the browser disconnects.
func GetDiffWithContextContext(ctx context.Context, dir, a, b, filePath, contextLines string) (*FileDiff, error) {
	args := []string{"diff", "--numstat"}
	if a != "" {
		args = append(args, a)
	}
	if b != "" {
		args = append(args, b)
	}
	args = append(args, "--", filePath)

	numstat, err := RunContext(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	if numstat == "" {
		if b == "" && isUntrackedFileContext(ctx, dir, filePath) {
			raw, err := runNoIndexDiffContext(ctx, dir, contextLines, filePath)
			if err != nil {
				return nil, err
			}
			fd := ParseUnifiedDiff(filePath, raw)
			fd.Status = FileAdded
			if strings.Contains(raw, "Binary files ") {
				fd.Status = FileBinary
				fd.IsBinary = true
				fd.BinarySize = workingFileSize(dir, filePath)
			}
			return boundDiff(fd), nil
		}
		if fullFile, ok := fullFileContextLines(contextLines); ok {
			fd, err := getUnchangedFullFileContext(ctx, dir, a, b, filePath, fullFile)
			if err != nil {
				return nil, err
			}
			return boundDiff(fd), nil
		}
		return &FileDiff{Path: filePath, Status: FileModified}, nil
	}

	fields := strings.Split(numstat, "\t")
	if len(fields) >= 2 && fields[0] == "-" && fields[1] == "-" {
		return &FileDiff{Path: filePath, Status: FileBinary, IsBinary: true, BinarySize: workingFileSize(dir, filePath)}, nil
	}

	diffArgs := []string{"diff", "--unified=" + contextLines}
	if a != "" {
		diffArgs = append(diffArgs, a)
	}
	if b != "" {
		diffArgs = append(diffArgs, b)
	}
	diffArgs = append(diffArgs, "--", filePath)

	raw, err := RunContext(ctx, dir, diffArgs...)
	if err != nil {
		return nil, err
	}

	fd := ParseUnifiedDiff(filePath, raw)
	fd.ContextLines, _ = strconv.Atoi(contextLines)
	fd.FullFile = fd.ContextLines >= 10000
	return boundDiff(fd), nil
}

func fullFileContextLines(contextLines string) (int, bool) {
	lines, err := strconv.Atoi(contextLines)
	return lines, err == nil && lines >= 10000
}

func getUnchangedFullFileContext(ctx context.Context, dir, a, b, filePath string, contextLines int) (*FileDiff, error) {
	oldContent, err := readFileAtRevision(ctx, dir, a, filePath)
	if err != nil {
		return nil, fmt.Errorf("read %s at %s: %w", filePath, a, err)
	}
	newContent, err := readWorkingOrRevisionFile(ctx, dir, b, filePath)
	if err != nil {
		return nil, fmt.Errorf("read %s at %s: %w", filePath, b, err)
	}
	if isBinaryContent(oldContent) || isBinaryContent(newContent) {
		return &FileDiff{Path: filePath, Status: FileBinary, IsBinary: true, BinarySize: int64(len(newContent))}, nil
	}

	oldLines := splitFileContent(oldContent)
	newLines := splitFileContent(newContent)
	hunk := Hunk{
		OldStart: 1,
		OldCount: len(oldLines),
		NewStart: 1,
		NewCount: len(newLines),
		Header:   fmt.Sprintf("@@ -1,%d +1,%d @@", len(oldLines), len(newLines)),
	}
	for i, content := range newLines {
		lineNumber := i + 1
		oldLine := lineNumber
		newLine := lineNumber
		hunk.Lines = append(hunk.Lines, DiffLine{Type: DiffLineContext, OldNum: &oldLine, NewNum: &newLine, Content: content})
	}
	hunk.ID = stableHunkID(hunk)
	return &FileDiff{Path: filePath, Status: FileModified, ContextLines: contextLines, FullFile: true, Hunks: []Hunk{hunk}}, nil
}

func readWorkingOrRevisionFile(ctx context.Context, dir, ref, filePath string) ([]byte, error) {
	if ref == "" || ref == "working-tree" || ref == "working" {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(filePath)))
	}
	return readFileAtRevision(ctx, dir, ref, filePath)
}

func readFileAtRevision(ctx context.Context, dir, ref, filePath string) ([]byte, error) {
	return RunBytesContext(ctx, dir, "show", ref+":"+filePath)
}

func splitFileContent(content []byte) []string {
	if len(content) == 0 {
		return nil
	}
	text := string(content)
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func isBinaryContent(content []byte) bool {
	return bytes.IndexByte(content, 0) >= 0
}

func boundDiff(diff *FileDiff) *FileDiff {
	if diff == nil || diff.IsBinary {
		return diff
	}
	bounded := *diff
	bounded.Hunks = make([]Hunk, 0, len(diff.Hunks))
	remaining := maxDiffResponseLines
	remainingBytes := maxDiffResponseBytes
	for _, hunk := range diff.Hunks {
		if remaining <= 0 || remainingBytes <= 0 {
			bounded.Truncated = true
			break
		}
		copyHunk := hunk
		copyHunk.Lines = make([]DiffLine, 0, min(len(hunk.Lines), remaining))
		for _, line := range hunk.Lines {
			lineBytes := len(line.Content) + 1
			if len(copyHunk.Lines) >= remaining || lineBytes > remainingBytes {
				bounded.Truncated = true
				break
			}
			copyHunk.Lines = append(copyHunk.Lines, line)
			remainingBytes -= lineBytes
		}
		if len(copyHunk.Lines) > 0 {
			bounded.Hunks = append(bounded.Hunks, copyHunk)
		}
		remaining -= len(copyHunk.Lines)
		if bounded.Truncated || len(copyHunk.Lines) < len(hunk.Lines) {
			bounded.Truncated = true
			break
		}
	}
	return &bounded
}

func workingFileSize(dir, filePath string) int64 {
	info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(filePath)))
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}

func isUntrackedFile(dir, filePath string) bool {
	return isUntrackedFileContext(context.Background(), dir, filePath)
}

func isUntrackedFileContext(ctx context.Context, dir, filePath string) bool {
	out, err := RunContext(ctx, dir, "ls-files", "--others", "--exclude-standard", "--", filePath)
	return err == nil && out == filePath
}

func runNoIndexDiff(dir, contextLines, filePath string) (string, error) {
	return runNoIndexDiffContext(context.Background(), dir, contextLines, filePath)
}

func runNoIndexDiffContext(ctx context.Context, dir, contextLines, filePath string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--unified="+contextLines, "--", "/dev/null", filePath)
	cmd.Dir = dir
	var stdout, stderr boundedBuffer
	stdout.limit = maxGitOutputLimit()
	stderr.limit = maxGitStderr
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if stdout.exceeded || stderr.exceeded {
			return "", fmt.Errorf("git diff --no-index: %w", errGitOutputLimit)
		}
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			return "", fmt.Errorf("git diff --no-index: %w\n%s", err, stderr.String())
		}
	}
	if stdout.exceeded || stderr.exceeded {
		return "", fmt.Errorf("git diff --no-index: %w", errGitOutputLimit)
	}
	return stdout.String(), nil
}

// ParseUnifiedDiff parses raw unified diff output into a FileDiff.
func ParseUnifiedDiff(filePath, raw string) *FileDiff {
	fd := &FileDiff{Path: filePath, Status: FileModified}
	scanner := bufio.NewScanner(strings.NewReader(raw))

	var currentHunk *Hunk
	var oldLine, newLine int

	for scanner.Scan() {
		line := scanner.Text()

		if strings.HasPrefix(line, "old mode") {
			fd.OldMode = strings.TrimPrefix(line, "old mode ")
			continue
		}
		if strings.HasPrefix(line, "new mode") {
			fd.NewMode = strings.TrimPrefix(line, "new mode ")
			continue
		}

		if strings.HasPrefix(line, "--- ") {
			old := strings.TrimPrefix(line, "--- ")
			if old == "/dev/null" {
				fd.Status = FileAdded
			} else {
				fd.OldPath = strings.TrimPrefix(old, "a/")
			}
			continue
		}
		if strings.HasPrefix(line, "+++ ") {
			n := strings.TrimPrefix(line, "+++ ")
			if n == "/dev/null" {
				fd.Status = FileDeleted
			}
			continue
		}

		if strings.HasPrefix(line, "@@") {
			if currentHunk != nil {
				currentHunk.ID = stableHunkID(*currentHunk)
				fd.Hunks = append(fd.Hunks, *currentHunk)
			}
			currentHunk = parseHunkHeader(line)
			oldLine = currentHunk.OldStart
			newLine = currentHunk.NewStart
			continue
		}

		if currentHunk == nil || len(line) == 0 {
			continue
		}

		switch line[0] {
		case ' ':
			dl := DiffLine{Type: DiffLineContext, Content: line[1:], OldNum: ptr(oldLine), NewNum: ptr(newLine)}
			currentHunk.Lines = append(currentHunk.Lines, dl)
			oldLine++
			newLine++
		case '+':
			dl := DiffLine{Type: DiffLineAdded, Content: line[1:], NewNum: ptr(newLine)}
			currentHunk.Lines = append(currentHunk.Lines, dl)
			newLine++
		case '-':
			dl := DiffLine{Type: DiffLineRemoved, Content: line[1:], OldNum: ptr(oldLine)}
			currentHunk.Lines = append(currentHunk.Lines, dl)
			oldLine++
		}
	}

	if currentHunk != nil {
		currentHunk.ID = stableHunkID(*currentHunk)
		fd.Hunks = append(fd.Hunks, *currentHunk)
	}

	return fd
}

func stableHunkID(h Hunk) string {
	var b strings.Builder
	b.WriteString(h.Header)
	for _, line := range h.Lines {
		b.WriteByte('\x00')
		b.WriteString(string(line.Type))
		b.WriteByte(':')
		b.WriteString(line.Content)
	}
	return fmt.Sprintf("h-%x", sha256.Sum256([]byte(b.String())))[:18]
}

func parseHunkHeader(line string) *Hunk {
	h := &Hunk{Header: line}

	end := strings.LastIndex(line, " @@")
	if end == -1 {
		return h
	}
	inner := line[2:end]

	parts := strings.SplitN(inner, " +", 2)
	if len(parts) < 2 {
		return h
	}

	oldParts := strings.Split(parts[0], ",")
	if len(oldParts) >= 1 {
		h.OldStart, _ = strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(oldParts[0]), "-"))
	}
	if len(oldParts) >= 2 {
		h.OldCount, _ = strconv.Atoi(strings.TrimSpace(oldParts[1]))
	}

	newParts := strings.Split(parts[1], ",")
	if len(newParts) >= 1 {
		h.NewStart, _ = strconv.Atoi(strings.TrimSpace(newParts[0]))
	}
	if len(newParts) >= 2 {
		h.NewCount, _ = strconv.Atoi(strings.TrimSpace(newParts[1]))
	}

	return h
}

// SplitDiffAlign pairs old and new lines for side-by-side display.
func SplitDiffAlign(oldLines, newLines []DiffLine) [][]DiffLine {
	var result [][]DiffLine
	oi, ni := 0, 0

	for oi < len(oldLines) || ni < len(newLines) {
		if oi >= len(oldLines) {
			result = append(result, []DiffLine{{}, newLines[ni]})
			ni++
		} else if ni >= len(newLines) {
			result = append(result, []DiffLine{oldLines[oi], {}})
			oi++
		} else if oldLines[oi].Type == DiffLineRemoved && newLines[ni].Type == DiffLineAdded {
			result = append(result, []DiffLine{oldLines[oi], newLines[ni]})
			oi++
			ni++
		} else if oldLines[oi].Type == DiffLineRemoved {
			result = append(result, []DiffLine{oldLines[oi], {}})
			oi++
		} else if newLines[ni].Type == DiffLineAdded {
			result = append(result, []DiffLine{{}, newLines[ni]})
			ni++
		} else {
			result = append(result, []DiffLine{oldLines[oi], newLines[ni]})
			oi++
			ni++
		}
	}

	return result
}

// TokenDiffResult represents a single token in a word-level diff.
type TokenDiffResult struct {
	Text      string
	IsChanged bool
}

// ComputeTokenDiff computes word-level diff between two strings.
func ComputeTokenDiff(old, new string) []TokenDiffResult {
	oldWords := strings.Fields(old)
	newWords := strings.Fields(new)

	lcs := lcsWords(oldWords, newWords)

	var result []TokenDiffResult
	oi, ni, li := 0, 0, 0

	for oi < len(oldWords) || ni < len(newWords) {
		if li < len(lcs) && oi < len(oldWords) && oldWords[oi] == lcs[li] && ni < len(newWords) && newWords[ni] == lcs[li] {
			result = append(result, TokenDiffResult{Text: oldWords[oi], IsChanged: false})
			oi++
			ni++
			li++
		} else if oi < len(oldWords) && (li >= len(lcs) || oldWords[oi] != lcs[li]) {
			result = append(result, TokenDiffResult{Text: oldWords[oi], IsChanged: true})
			oi++
		} else if ni < len(newWords) {
			result = append(result, TokenDiffResult{Text: newWords[ni], IsChanged: true})
			ni++
		}
	}

	return result
}

func lcsWords(a, b []string) []string {
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else if dp[i-1][j] > dp[i][j-1] {
				dp[i][j] = dp[i-1][j]
			} else {
				dp[i][j] = dp[i][j-1]
			}
		}
	}

	result := make([]string, 0, dp[m][n])
	i, j := m, n
	for i > 0 && j > 0 {
		if a[i-1] == b[j-1] {
			result = append([]string{a[i-1]}, result...)
			i--
			j--
		} else if dp[i-1][j] > dp[i][j-1] {
			i--
		} else {
			j--
		}
	}
	return result
}

func ptr(i int) *int { return &i }
