package git

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// ValidatePathspecs verifies that path filters stay inside the selected
// repository. Pathspecs are interpreted by the review application rather than
// passed to a shell, so absolute paths and parent traversal are never valid.
func ValidatePathspecs(specs []string) error {
	for _, raw := range specs {
		spec := strings.TrimSpace(filepath.ToSlash(raw))
		if spec == "" {
			return fmt.Errorf("pathspec cannot be empty")
		}
		if filepath.IsAbs(filepath.FromSlash(spec)) || strings.HasPrefix(spec, "/") {
			return fmt.Errorf("pathspec %q must be repository-relative", raw)
		}
		clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(spec)))
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("pathspec %q escapes the repository", raw)
		}
	}
	return nil
}

// MatchPathspecs reports whether repository-relative path matches any
// pathspec. A literal directory matches the directory and all descendants;
// wildcard patterns use Git-like slash-aware * and recursive ** semantics.
func MatchPathspecs(path string, specs []string) bool {
	candidate := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	for _, raw := range specs {
		spec := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(raw))))
		if spec == "." {
			return true
		}
		if !strings.ContainsAny(spec, "*?") {
			if candidate == spec || strings.HasPrefix(candidate, spec+"/") {
				return true
			}
			continue
		}
		if pathspecRegexp(spec).MatchString(candidate) {
			return true
		}
	}
	return false
}

func pathspecRegexp(spec string) *regexp.Regexp {
	var pattern strings.Builder
	pattern.WriteString("^")
	for i := 0; i < len(spec); i++ {
		switch spec[i] {
		case '*':
			if i+1 < len(spec) && spec[i+1] == '*' {
				if i+2 < len(spec) && spec[i+2] == '/' {
					pattern.WriteString("(?:.*/)?")
					i += 2
				} else {
					pattern.WriteString(".*")
					i++
				}
			} else {
				pattern.WriteString("[^/]*")
			}
		case '?':
			pattern.WriteString("[^/]")
		default:
			pattern.WriteString(regexp.QuoteMeta(string(spec[i])))
		}
	}
	pattern.WriteString("$")
	return regexp.MustCompile(pattern.String())
}
