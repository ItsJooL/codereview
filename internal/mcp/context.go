package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	git "itsjool.com/code-review/internal/git"
)

type discoveredContext struct {
	Key               string   `json:"key"`
	Root              string   `json:"root"`
	Type              string   `json:"type"`
	RelativePath      string   `json:"relativePath"`
	Depth             int      `json:"depth"`
	IsSubmodule       bool     `json:"isSubmodule"`
	Initialized       bool     `json:"initialized"`
	Branch            string   `json:"branch,omitempty"`
	HeadSHA           string   `json:"headSha,omitempty"`
	Detached          bool     `json:"detached,omitempty"`
	Dirty             bool     `json:"dirty,omitempty"`
	UnavailableReason string   `json:"unavailableReason,omitempty"`
	CandidateBases    []string `json:"candidateBases,omitempty"`
}

type discoveryResult struct {
	WorkspaceRoot string              `json:"workspaceRoot"`
	Contexts      []discoveredContext `json:"contexts"`
	Report        git.DiscoveryReport `json:"report"`
}

func handleDiscoverContexts(ctx context.Context, arguments map[string]interface{}, opts MCPOpts) HandlerResult {
	if err := validateContractVersion(arguments["contractVersion"]); err != nil {
		return toolError("error: " + err.Error())
	}
	workingDir, _ := arguments["workingDirectory"].(string)
	if workingDir == "" {
		workingDir, _ = os.Getwd()
	}
	workspaceRoot, _ := arguments["workspaceRoot"].(string)
	includeSubmodules, _ := arguments["includeSubmodules"].(bool)
	depth := opts.WorkspaceDepth
	if raw, ok := arguments["depth"].(float64); ok {
		depth = int(raw)
	}
	if depth <= 0 {
		depth = 1
	}
	maxContexts := opts.MaxDiscoveryContexts
	if raw, ok := arguments["maxContexts"].(float64); ok {
		maxContexts = int(raw)
	}
	if maxContexts <= 0 {
		maxContexts = git.DefaultMaxDiscoverySize
	}
	root := workspaceRoot
	if root == "" {
		info, err := git.DiscoverRepoContext(ctx, workingDir)
		if err != nil {
			return toolError(fmt.Sprintf("error: discover repository: %v", err))
		}
		result := discoveryResult{
			WorkspaceRoot: info.Root,
			Contexts:      []discoveredContext{contextFromInfo(ctx, *info, info.Root, 0, false)},
			Report:        git.DiscoveryReport{RepoDepth: 0, SubmoduleDepth: 0, MaxContexts: 1, DiscoveredContexts: 1},
		}
		return discoveryToolResult(result)
	}
	root, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return toolError(fmt.Sprintf("error: resolve workspace root: %v", err))
	}
	submoduleDepth := 0
	if includeSubmodules {
		submoduleDepth = opts.SubmoduleDepth
	}
	tree, report, err := git.DiscoverRepositoryTreeWithLimitsContext(ctx, root, git.DiscoveryLimits{
		RepoDepth: depth, SubmoduleDepth: submoduleDepth, MaxContexts: maxContexts,
	})
	if err != nil {
		return toolError(fmt.Sprintf("error: discover contexts: %v", err))
	}
	result := discoveryResult{WorkspaceRoot: root, Contexts: flattenContexts(ctx, tree), Report: report}
	return discoveryToolResult(result)
}

func discoveryToolResult(result discoveryResult) HandlerResult {
	return HandlerResult{Result: map[string]interface{}{
		"structuredContent": result,
		"content":           []map[string]interface{}{{"type": "text", "text": mustJSON(result)}},
	}}
}

func flattenContexts(ctx context.Context, nodes []git.RepositoryNode) []discoveredContext {
	result := make([]discoveredContext, 0)
	var visit func([]git.RepositoryNode)
	visit = func(current []git.RepositoryNode) {
		for _, node := range current {
			item := discoveredContext{
				Key: node.Key, Root: node.Root, Type: node.Type, RelativePath: node.RelativePath,
				Depth: node.Depth, IsSubmodule: node.IsSubmodule, Initialized: node.Initialized,
				Branch: node.Branch, HeadSHA: node.HeadSHA, Detached: node.Detached,
				Dirty: node.Dirty, UnavailableReason: node.UnavailableReason,
				CandidateBases: candidateBases(ctx, node.Root),
			}
			if item.Initialized && node.Info != nil {
				item.Branch = node.Info.Branch
				item.HeadSHA = node.Info.HeadSHA
			}
			result = append(result, item)
			visit(node.Children)
		}
	}
	visit(nodes)
	return result
}

func contextFromInfo(ctx context.Context, info git.RepoInfo, root string, depth int, submodule bool) discoveredContext {
	return discoveredContext{
		Key: git.ReviewContextKey(info), Root: info.Root, Type: "repository", RelativePath: relativePath(root, info.Root),
		Depth: depth, IsSubmodule: submodule, Initialized: true, Branch: info.Branch, HeadSHA: info.HeadSHA,
		Detached: info.Branch == "HEAD", CandidateBases: candidateBases(ctx, info.Root),
	}
}

func candidateBases(ctx context.Context, root string) []string {
	result := make([]string, 0, 4)
	for _, candidate := range []string{"main", "master", "develop", "development"} {
		if _, err := git.RunContext(ctx, root, "rev-parse", "--verify", candidate+"^{commit}"); err == nil {
			result = append(result, candidate)
		}
	}
	return result
}

func relativePath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func mustJSON(value interface{}) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `{"error":"encode result"}`
	}
	return string(data)
}
