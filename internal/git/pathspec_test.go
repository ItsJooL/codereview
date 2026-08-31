package git

import "testing"

func TestMatchPathspecsSupportsFilesDirectoriesAndGlobs(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		specs []string
		match bool
	}{
		{name: "exact file", path: "cmd/main.go", specs: []string{"cmd/main.go"}, match: true},
		{name: "directory includes descendants", path: "cmd/internal/main.go", specs: []string{"cmd"}, match: true},
		{name: "directory does not include sibling", path: "docs/main.md", specs: []string{"cmd"}, match: false},
		{name: "single star", path: "cmd/main.go", specs: []string{"cmd/*.go"}, match: true},
		{name: "double star", path: "cmd/internal/main.go", specs: []string{"cmd/**/*.go"}, match: true},
		{name: "double star matches direct child", path: "cmd/main.go", specs: []string{"cmd/**/*.go"}, match: true},
		{name: "nonmatching glob", path: "cmd/main.ts", specs: []string{"cmd/**/*.go"}, match: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MatchPathspecs(tt.path, tt.specs); got != tt.match {
				t.Fatalf("MatchPathspecs(%q, %v) = %v, want %v", tt.path, tt.specs, got, tt.match)
			}
		})
	}
}

func TestValidatePathspecsRejectsAbsoluteAndTraversal(t *testing.T) {
	for _, spec := range []string{"/tmp/file", "../outside", "nested/../../outside"} {
		if err := ValidatePathspecs([]string{spec}); err == nil {
			t.Fatalf("ValidatePathspecs(%q) accepted repository escape", spec)
		}
	}
	if err := ValidatePathspecs([]string{"docs/**/*.md", "cmd"}); err != nil {
		t.Fatalf("valid pathspecs rejected: %v", err)
	}
}
