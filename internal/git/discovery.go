package git

import "fmt"

const (
	DefaultSubmoduleDepth   = 8
	DefaultMaxDiscoverySize = 4096
	MaxSubmoduleDepth       = 32
	MaxDiscoverySize        = 10000
)

// DiscoveryLimits bounds repository-tree discovery. RepoDepth controls nested
// repositories in a workspace; SubmoduleDepth controls nested submodules;
// MaxContexts bounds the total number of returned repository/worktree/
// submodule nodes.
type DiscoveryLimits struct {
	RepoDepth      int
	SubmoduleDepth int
	MaxContexts    int
}

// DiscoveryReport describes the limits used and whether discovery stopped
// before all reachable contexts were inspected.
type DiscoveryReport struct {
	RepoDepth          int    `json:"repoDepth"`
	SubmoduleDepth     int    `json:"submoduleDepth"`
	MaxContexts        int    `json:"maxContexts"`
	DiscoveredContexts int    `json:"discoveredContexts"`
	Truncated          bool   `json:"truncated"`
	TruncationReason   string `json:"truncationReason,omitempty"`
}

// DefaultDiscoveryLimits returns the generous, safe defaults used by the
// server and non-MCP CLI entry points.
func DefaultDiscoveryLimits() DiscoveryLimits {
	return DiscoveryLimits{RepoDepth: 1, SubmoduleDepth: DefaultSubmoduleDepth, MaxContexts: DefaultMaxDiscoverySize}
}

// ValidateDiscoveryLimits validates explicit discovery configuration.
func ValidateDiscoveryLimits(limits DiscoveryLimits) error {
	if limits.RepoDepth < 0 {
		return fmt.Errorf("repository depth cannot be negative")
	}
	if limits.SubmoduleDepth < 0 || limits.SubmoduleDepth > MaxSubmoduleDepth {
		return fmt.Errorf("submodule depth must be between 0 and %d", MaxSubmoduleDepth)
	}
	if limits.MaxContexts <= 0 || limits.MaxContexts > MaxDiscoverySize {
		return fmt.Errorf("context limit must be between 1 and %d", MaxDiscoverySize)
	}
	return nil
}

func newDiscoveryReport(limits DiscoveryLimits) DiscoveryReport {
	return DiscoveryReport{
		RepoDepth:      limits.RepoDepth,
		SubmoduleDepth: limits.SubmoduleDepth,
		MaxContexts:    limits.MaxContexts,
	}
}
