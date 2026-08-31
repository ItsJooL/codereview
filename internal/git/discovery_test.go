package git

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultDiscoveryLimitsAreGenerousAndBounded(t *testing.T) {
	limits := DefaultDiscoveryLimits()
	if limits.RepoDepth != 1 || limits.SubmoduleDepth != 8 || limits.MaxContexts != 4096 {
		t.Fatalf("DefaultDiscoveryLimits() = %+v, want repo=1 submodules=8 contexts=4096", limits)
	}
}

func TestValidateDiscoveryLimits(t *testing.T) {
	tests := []struct {
		name    string
		limits  DiscoveryLimits
		wantErr string
	}{
		{name: "valid generous values", limits: DiscoveryLimits{RepoDepth: 1, SubmoduleDepth: 8, MaxContexts: 4096}},
		{name: "zero repo depth is valid", limits: DiscoveryLimits{RepoDepth: 0, SubmoduleDepth: 8, MaxContexts: 4096}},
		{name: "negative repository depth", limits: DiscoveryLimits{RepoDepth: -1, SubmoduleDepth: 8, MaxContexts: 4096}, wantErr: "repository depth"},
		{name: "negative submodule depth", limits: DiscoveryLimits{RepoDepth: 1, SubmoduleDepth: -1, MaxContexts: 4096}, wantErr: "submodule depth"},
		{name: "excessive submodule depth", limits: DiscoveryLimits{RepoDepth: 1, SubmoduleDepth: 33, MaxContexts: 4096}, wantErr: "submodule depth"},
		{name: "non-positive context limit", limits: DiscoveryLimits{RepoDepth: 1, SubmoduleDepth: 8, MaxContexts: 0}, wantErr: "context"},
		{name: "excessive context limit", limits: DiscoveryLimits{RepoDepth: 1, SubmoduleDepth: 8, MaxContexts: 10001}, wantErr: "context"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDiscoveryLimits(tt.limits)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateDiscoveryLimits() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ValidateDiscoveryLimits() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestDiscoveryReportJSONContract(t *testing.T) {
	report := DiscoveryReport{
		RepoDepth:          1,
		SubmoduleDepth:     8,
		MaxContexts:        4096,
		DiscoveredContexts: 3,
		Truncated:          true,
		TruncationReason:   "context_limit",
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"repoDepth", "submoduleDepth", "maxContexts", "discoveredContexts", "truncated", "truncationReason"} {
		if !strings.Contains(string(raw), `"`+field+`"`) {
			t.Fatalf("report JSON %s missing from %s", field, raw)
		}
	}
}
