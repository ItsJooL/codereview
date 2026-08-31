package git

import "strings"

// StatusEntry is one record from `git status --porcelain=v1 -z`.
// Directory entries are intentionally preserved when Git collapses an
// untracked directory with --untracked-files=normal. They are navigation
// summaries, not reviewable files.
type StatusEntry struct {
	X            byte
	Y            byte
	Path         string
	OriginalPath string
	Untracked    bool
	Directory    bool
}

// ParseStatusPorcelainZ parses Git's NUL-delimited porcelain-v1 status. Git
// emits rename/copy records as two paths in -z mode; the parser consumes both
// so a following record is never mistaken for a rename target.
func ParseStatusPorcelainZ(data []byte) []StatusEntry {
	parts := strings.Split(string(data), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	entries := make([]StatusEntry, 0, len(parts))
	for i := 0; i < len(parts); {
		record := parts[i]
		i++
		if len(record) < 4 || record[2] != ' ' {
			continue
		}
		entry := StatusEntry{X: record[0], Y: record[1], Path: record[3:]}
		entry.Untracked = entry.X == '?' && entry.Y == '?'
		entry.Directory = entry.Untracked && strings.HasSuffix(entry.Path, "/")
		entry.Path = strings.TrimSuffix(entry.Path, "/")
		if (entry.X == 'R' || entry.X == 'C' || entry.Y == 'R' || entry.Y == 'C') && i < len(parts) {
			entry.OriginalPath = entry.Path
			entry.Path = strings.TrimSuffix(parts[i], "/")
			i++
		}
		if entry.Path != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// UntrackedStatusEntries returns only untracked records from a porcelain
// status response. Keeping this filter in the Git package prevents each
// caller from subtly implementing different NUL/rename parsing.
func UntrackedStatusEntries(data []byte) []StatusEntry {
	all := ParseStatusPorcelainZ(data)
	result := make([]StatusEntry, 0, len(all))
	for _, entry := range all {
		if entry.Untracked {
			result = append(result, entry)
		}
	}
	return result
}
