package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"itsjool.com/code-review/internal/state"
)

func TestVersion(t *testing.T) {
	if version == "" {
		t.Error("expected version string to be non-empty")
	}
}

func TestResolveCLIRepositorySelectsRequestedSiblingWorkspaceContext(t *testing.T) {
	workspace := t.TempDir()
	alpha := filepath.Join(workspace, "alpha")
	beta := filepath.Join(workspace, "beta")
	for _, repo := range []string{alpha, beta} {
		if err := os.MkdirAll(repo, 0755); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "--quiet"}, {"config", "user.email", "test@test.com"}, {"config", "user.name", "Test"}} {
			if output, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, output)
			}
		}
	}
	info, workspaceRoot, err := resolveCLIRepository(workspace, 1, "repo:"+beta)
	if err != nil {
		t.Fatal(err)
	}
	if info.Root != beta || workspaceRoot != workspace {
		t.Fatalf("resolved repo=%q workspace=%q, want %q %q", info.Root, workspaceRoot, beta, workspace)
	}
}

func TestGenerateMarkdown(t *testing.T) {
	payload := state.ReviewPayload{
		Verdict: state.VerdictApproved,
		Summary: "Looks good to me!",
		Comments: []state.LineComment{
			{
				FilePath:    "main.go",
				LineNumber:  10,
				LineType:    "new",
				Content:     "Nice function",
				CodeSnippet: "func foo() {}",
			},
		},
	}

	md := generateMarkdown(payload)
	if !strings.Contains(md, "**Verdict:** APPROVED") {
		t.Errorf("expected markdown to contain verdict, got: %s", md)
	}
	if !strings.Contains(md, "Looks good to me!") {
		t.Errorf("expected markdown to contain summary, got: %s", md)
	}
	if !strings.Contains(md, "main.go:10") {
		t.Errorf("expected markdown to contain comment location, got: %s", md)
	}
}

func TestGenerateMarkdownDeduplicatesFindingsBeforeWriting(t *testing.T) {
	payload := state.ReviewPayload{Verdict: state.VerdictNeedsChange, Comments: []state.LineComment{
		{ID: "one", FilePath: "main.go", LineNumber: 10, LineType: "new", Content: "same finding"},
		{ID: "two", FilePath: "main.go", LineNumber: 10, LineType: "new", Content: "same finding"},
	}}
	markdown := generateMarkdown(payload)
	if got := strings.Count(markdown, "### main.go:10"); got != 1 {
		t.Fatalf("duplicate finding count = %d, want 1: %s", got, markdown)
	}
}
