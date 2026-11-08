// Package builtin provides built-in tool implementations for meept.
package builtin

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/tools"
)

// scopeIdentity reads the session memory-scope identity the agent loop
// injects into every tool-execution context (leaf 03-agent-recall-wiring
// T3/T4). Zero value (no injection) = scope-blind legacy behavior,
// byte-identical: no filter, and stamps fall through to Manager.Store's
// global backfill.
func scopeIdentity(ctx context.Context) tools.ScopeIdentity {
	return tools.ScopeIdentityFromContext(ctx)
}

// scopeSearchOptions folds an identity into C2 filter options for the
// Manager search surfaces. Empty MaxScope = no options = unfiltered.
// A declared-GLOBAL identity maps to the USER purview - exactly the
// mapping the loop/dispatcher injection path applies
// (internal/agent/scope_wiring.go memoryScopeOptions: the C2 predicate
// treats a global-scope caller as identity-less and would hide every
// project row from the chief-of-staff's TOOL recall while its loop recall
// spans projects; bughunt 2026-11-06 memory F-2).
func scopeSearchOptions(ctx context.Context) []memory.SearchOption {
	id := scopeIdentity(ctx)
	if id.MaxScope == "" {
		return nil
	}
	filterScope := memory.Scope(id.MaxScope)
	if filterScope == memory.ScopeGlobal {
		filterScope = memory.ScopeUser
	}
	return []memory.SearchOption{
		memory.WithScopeFilter(filterScope, id.ProjectID, id.UserID),
		memory.WithMultiUserEnabled(id.MultiUser),
	}
}

// stampScope computes the write stamp for a memory tool store: an explicit
// scope argument is honored verbatim when it names a valid vocabulary term
// (the writer's intent; recall-time maxScope is the enforcement boundary),
// otherwise the session's own scope (project when bound, global when
// unbound). Identity keys ride the metadata so the C2 predicate can match
// the row later.
func stampScope(ctx context.Context, meta map[string]any, explicit string) (memory.Scope, map[string]any) {
	id := scopeIdentity(ctx)

	scope := memory.ScopeGlobal
	switch explicit {
	case string(memory.ScopeProject), string(memory.ScopeUser), string(memory.ScopeGlobal):
		scope = memory.Scope(explicit)
	case "":
		// Default: the session's own scope — project when the session is
		// bound, global when unbound (an unbound writer has no project
		// identity to stamp; legacy rows stay visible).
		if id.ProjectID != "" {
			scope = memory.ScopeProject
		}
	default:
		// Invalid vocabulary: fail safe to the session scope (project when
		// bound, else global) rather than erroring the store.
		if id.ProjectID != "" {
			scope = memory.ScopeProject
		}
	}

	if meta == nil {
		meta = make(map[string]any)
	}
	if _, exists := meta["scope"]; !exists {
		meta["scope"] = string(scope)
	}
	if scope == memory.ScopeProject && id.ProjectID != "" {
		if _, exists := meta["project_id"]; !exists {
			meta["project_id"] = id.ProjectID
		}
	}
	if scope == memory.ScopeUser && id.UserID != "" {
		if _, exists := meta["user_id"]; !exists {
			meta["user_id"] = id.UserID
		}
	}
	return scope, meta
}

// MemoryStoreTool stores information in long-term memory.
type MemoryStoreTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryStoreTool creates a new memory store tool.
func NewMemoryStoreTool(manager *memory.Manager) *MemoryStoreTool {
	return &MemoryStoreTool{manager: manager}
}

func (t *MemoryStoreTool) Name() string { return "memory_store" }

func (t *MemoryStoreTool) Category() string { return "memory" }

func (t *MemoryStoreTool) Description() string {
	return "Store information in long-term memory for future reference. Use this to save important facts, decisions, learnings, or context that should be remembered across conversations."
}

func (t *MemoryStoreTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropContent: {
				Type:        schemaTypeString,
				Description: "The content to store in memory. Should be clear and self-contained.",
			},
			schemaPropType: {
				Type:        schemaTypeString,
				Description: "Memory type: 'episodic' for conversations/interactions, 'task' for technical knowledge.",
				Enum:        []string{schemaMemoryEpisodic, schemaMemoryTask},
			},
			schemaPropCategory: {
				Type:        schemaTypeString,
				Description: "Optional category to organize the memory (e.g., 'conversation', 'code', 'decision').",
			},
			"stable": {
				Type:        schemaTypeBoolean,
				Description: "Optional: true marks this memory as standing (rarely-changing) context (persona facts, standing project context). Stable memories render in the cacheable 'Memory (standing)' section; default false (volatile per-turn recall).",
			},
			"scope": {
				Type:        schemaTypeString,
				Description: "Optional recall scope: 'project' (default — visible to this project's sessions), 'user' (visible across the user's projects), 'global' (visible everywhere). Cross-project facts should be explicit.",
				Enum:        []string{"project", "user", "global"},
			},
		},
		Required: []string{"content", "type"},
	}
}

func (t *MemoryStoreTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	content, _ := args["content"].(string)
	if content == "" {
		return nil, fmt.Errorf("content is required")
	}

	memTypeStr, _ := args["type"].(string)
	if memTypeStr == "" {
		memTypeStr = schemaMemoryEpisodic
	}

	var memType memory.MemoryType
	switch memTypeStr {
	case schemaMemoryEpisodic:
		memType = memory.MemoryTypeEpisodic
	case schemaMemoryTask:
		memType = memory.MemoryTypeTask
	default:
		return nil, fmt.Errorf("invalid memory type: %s (use 'episodic' or 'task')", memTypeStr)
	}

	category, _ := args["category"].(string)

	// Stable flag (leaf 03 C6): memory_store accepts an optional "stable"
	// arg and stamps metadata["stable"]; recall assembly splits on it
	// (stable items render under the cacheable "Memory (standing)"
	// section, volatile items stay in the budgeted fence). Absent/false
	// leaves metadata unset = volatile, the historical behavior.
	var meta map[string]any
	if stable, ok := args["stable"].(bool); ok && stable {
		meta = map[string]any{"stable": true}
	}

	// Scope stamp (leaf 03-agent-recall-wiring T3): explicit "scope" arg
	// honored verbatim; default = the session's own scope (project when
	// the session is bound, global otherwise). The session identity (and
	// project_id/user_id keys) come from the loop-injected context.
	explicitScope, _ := args["scope"].(string)
	scope, meta2 := stampScope(ctx, meta, explicitScope)
	meta = meta2

	mem := memory.Memory{
		Content:  content,
		Type:     memType,
		Category: category,
		Scope:    scope,
		Metadata: meta,
	}

	id, err := t.manager.Store(ctx, mem)
	if err != nil {
		return nil, fmt.Errorf("failed to store memory: %w", err)
	}

	return map[string]any{
		"success":          true,
		schemaPropMemoryID: id,
		schemaPropType:     memTypeStr,
		schemaPropCategory: category,
	}, nil
}

// MemorySearchTool searches memories by query.
type MemorySearchTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemorySearchTool creates a new memory search tool.
func NewMemorySearchTool(manager *memory.Manager) *MemorySearchTool {
	return &MemorySearchTool{manager: manager}
}

func (t *MemorySearchTool) Name() string { return "memory_search" }

func (t *MemorySearchTool) Category() string { return "memory" }

func (t *MemorySearchTool) Description() string {
	return "Search memories for relevant past context. Use this to find information that was previously stored, such as past conversations, decisions, or learnings."
}

func (t *MemorySearchTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropQuery: {
				Type:        schemaTypeString,
				Description: "Search query to find relevant memories.",
			},
			schemaPropType: {
				Type:        schemaTypeString,
				Description: "Optional: filter to 'episodic' or 'task' memories only.",
				Enum:        []string{schemaMemoryEpisodic, schemaMemoryTask, ""},
			},
			schemaPropLimit: {
				Type:        schemaTypeInteger,
				Description: "Maximum number of results to return (default 10, max 50).",
			},
			"min_relevance": {
				Type:        schemaTypeNumber,
				Description: "Minimum relevance score 0.0-1.0 (default 0.1; scores are query-dependent, so short queries legitimately score low).",
			},
		},
		Required: []string{"query"},
	}
}

func (t *MemorySearchTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	query, _ := args["query"].(string)
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}

	limit := 10
	if l, ok := args["limit"].(float64); ok && l > 0 {
		limit = min(int(l), 50)
	}

	// Default floor 0.1, not 0.3: normalized BM25 scores are query-dependent
	// and short queries ("codeword") legitimately score the true match at
	// 0.15–0.25. The old 0.3 default made memory_search return empty for
	// exactly the queries where recall matters most, so agents concluded
	// nothing was stored. With limit 10 the agent sees ranked results and
	// judges relevance itself.
	minRelevance := 0.1
	if mr, ok := args["min_relevance"].(float64); ok {
		minRelevance = mr
	}

	memQuery := memory.MemoryQuery{
		Query:        query,
		Limit:        limit,
		MinRelevance: minRelevance,
	}

	// Apply type filter if specified
	if memTypeStr, ok := args["type"].(string); ok && memTypeStr != "" {
		switch memTypeStr {
		case schemaMemoryEpisodic:
			memQuery.Type = memory.MemoryTypeEpisodic
		case schemaMemoryTask:
			memQuery.Type = memory.MemoryTypeTask
		}
	}

	// Use graph-aware search for better ranking (alpha=0.3 = 30% PageRank influence)
	// + scope filter (leaf 03-agent-recall-wiring T3): results are narrowed
	// by the session's resolved scope identity when the loop injected one;
	// no identity = unfiltered legacy behavior.
	results, err := t.manager.SearchWithGraph(ctx, memQuery, 0.3, scopeSearchOptions(ctx)...)
	if err != nil {
		return nil, fmt.Errorf("memory search failed: %w", err)
	}

	// Format results for output
	formatted := make([]map[string]any, 0, len(results))
	for _, r := range results {
		formatted = append(formatted, map[string]any{
			"id":               r.Memory.ID,
			schemaPropContent:  r.Memory.Content,
			schemaPropType:     string(r.Memory.Type),
			schemaPropCategory: r.Memory.Category,
			"relevance":        r.RelevanceScore,
			"source":           r.Source,
		})
	}

	return map[string]any{
		"results":       formatted,
		schemaPropCount: len(formatted),
		schemaPropQuery: query,
	}, nil
}

// MemoryGetContextTool retrieves contextually relevant memories.
type MemoryGetContextTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryGetContextTool creates a new memory context tool.
func NewMemoryGetContextTool(manager *memory.Manager) *MemoryGetContextTool {
	return &MemoryGetContextTool{manager: manager}
}

func (t *MemoryGetContextTool) Name() string { return "memory_get_context" }

func (t *MemoryGetContextTool) Category() string { return "memory" }

func (t *MemoryGetContextTool) Description() string {
	return "Get contextually relevant memories for a query. This performs a smart search across all memory types to gather the most helpful context for understanding or responding to a topic."
}

func (t *MemoryGetContextTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropQuery: {
				Type:        schemaTypeString,
				Description: "The query or topic to get relevant context for.",
			},
			"max_items": {
				Type:        schemaTypeInteger,
				Description: "Maximum number of context items to return (default 10, max 30).",
			},
		},
		Required: []string{"query"},
	}
}

func (t *MemoryGetContextTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	query, _ := args["query"].(string)
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}

	maxItems := 10
	if m, ok := args["max_items"].(float64); ok && m > 0 {
		maxItems = min(int(m), 30)
	}

	// Scope filter (leaf 03-agent-recall-wiring T4): same predicate as
	// memory_search — session identity narrows recalled context.
	results, err := t.manager.GetRelevantContext(ctx, query, maxItems, scopeSearchOptions(ctx)...)
	if err != nil {
		return nil, fmt.Errorf("failed to get context: %w", err)
	}

	// Format results for output
	formatted := make([]map[string]any, 0, len(results))
	for _, r := range results {
		formatted = append(formatted, map[string]any{
			"id":               r.Memory.ID,
			schemaPropContent:  r.Memory.Content,
			schemaPropType:     string(r.Memory.Type),
			schemaPropCategory: r.Memory.Category,
			"relevance":        r.RelevanceScore,
		})
	}

	return map[string]any{
		"context":       formatted,
		schemaPropCount: len(formatted),
		schemaPropQuery: query,
	}, nil
}

// MemoryVoteTool records a usefulness vote (+1/-1) on a stored memory.
// Votes feed the usefulness score that drives opt-in consolidation eviction
// ordering (see [memory.usefulness] config).
type MemoryVoteTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryVoteTool creates a new memory vote tool.
func NewMemoryVoteTool(manager *memory.Manager) *MemoryVoteTool {
	return &MemoryVoteTool{manager: manager}
}

func (t *MemoryVoteTool) Name() string { return "memory_vote" }

func (t *MemoryVoteTool) Category() string { return "memory" }

func (t *MemoryVoteTool) Description() string {
	return "Vote on whether a stored memory was useful (+1) or harmful (-1) for your work. Votes with reasons shape which memories are kept vs. evicted during consolidation. Use after relying on a recalled memory."
}

func (t *MemoryVoteTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropMemoryID: {
				Type:        schemaTypeString,
				Description: "The ID of the memory to vote on.",
			},
			"delta": {
				Type:        schemaTypeInteger,
				Description: "+1 if the memory was useful, -1 if it was harmful or wrong.",
				Enum:        []string{"1", "-1"},
			},
			"reason": {
				Type:        schemaTypeString,
				Description: "Optional short reason for the vote (max 512 bytes).",
			},
		},
		Required: []string{schemaPropMemoryID, "delta"},
	}
}

func (t *MemoryVoteTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	memoryID, ok := args[schemaPropMemoryID].(string)
	if !ok || memoryID == "" {
		return nil, fmt.Errorf("memory_id is required")
	}

	var delta int
	switch v := args["delta"].(type) {
	case float64:
		delta = int(v)
	case int:
		delta = v
	default:
		return nil, fmt.Errorf("delta must be +1 or -1")
	}
	if delta != 1 && delta != -1 {
		return nil, fmt.Errorf("delta must be +1 or -1, got %d", delta)
	}

	reason, _ := args["reason"].(string)
	if len(reason) > memory.MaxReasonBytes {
		reason = reason[:memory.MaxReasonBytes]
	}

	if err := t.manager.RecordVote(memoryID, delta, reason); err != nil {
		return nil, fmt.Errorf("failed to record vote: %w", err)
	}

	votes, err := t.manager.NetVotes(ctx, []string{memoryID})
	if err != nil {
		votes = nil // evidence is best-effort; the vote itself persisted
	}
	net := 0
	if votes != nil {
		net = votes[memoryID]
	}

	return map[string]any{
		"success":   true,
		"voted":     delta,
		"net_votes": net,
		"message":   fmt.Sprintf("Recorded vote %+d on memory %s (net votes: %d)", delta, memoryID, net),
	}, nil
}

// TerminateHint implements tools.TerminatingTool for MemoryVoteTool:
// voting is confirmation-free and needs no LLM follow-up.
func (t *MemoryVoteTool) TerminateHint(args map[string]any) bool { return true }

// Ensure MemoryVoteTool implements the tool interfaces.
var (
	_ tools.Tool            = (*MemoryVoteTool)(nil)
	_ tools.TerminatingTool = (*MemoryVoteTool)(nil)
)

// Ensure tools implement the Tool interface
var (
	_ tools.Tool = (*MemoryStoreTool)(nil)
	_ tools.Tool = (*MemorySearchTool)(nil)
	_ tools.Tool = (*MemoryGetContextTool)(nil)
)

// TerminateHint implements tools.TerminatingTool for MemoryStoreTool.
// Memory store returns a simple confirmation that needs no LLM follow-up.
func (t *MemoryStoreTool) TerminateHint(args map[string]any) bool { return true }

// Ensure MemoryStoreTool implements TerminatingTool
var _ tools.TerminatingTool = (*MemoryStoreTool)(nil)

// MemoryGetVersionTool retrieves a specific version of a memory by ID.
type MemoryGetVersionTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryGetVersionTool creates a new memory get version tool.
func NewMemoryGetVersionTool(manager *memory.Manager) *MemoryGetVersionTool {
	return &MemoryGetVersionTool{manager: manager}
}

func (t *MemoryGetVersionTool) Name() string { return "memory_get_version" }

func (t *MemoryGetVersionTool) Category() string { return "memory" }

func (t *MemoryGetVersionTool) Description() string {
	return "Retrieve a specific version of a memory by its ID. Use this to view the history of changes to a memory or to recover a previous version. If version is not specified, returns the current version."
}

func (t *MemoryGetVersionTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropMemoryID: {
				Type:        schemaTypeString,
				Description: "The ID of the memory to retrieve.",
			},
			"version": {
				Type:        schemaTypeInteger,
				Description: "Optional: specific version number to retrieve. If not specified, returns the current version.",
			},
		},
		Required: []string{"memory_id"},
	}
}

func (t *MemoryGetVersionTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	memoryID, ok := args["memory_id"].(string)
	if !ok || memoryID == "" {
		return nil, fmt.Errorf("memory_id is required")
	}

	// Get the memory by ID
	mem, err := t.manager.GetByID(ctx, memoryID)
	if err != nil {
		return nil, fmt.Errorf("failed to get memory: %w", err)
	}
	if mem == nil {
		return nil, fmt.Errorf("memory not found: %s", memoryID)
	}

	// If a specific version is requested, look it up from version history
	if versionRaw, ok := args["version"].(float64); ok {
		version := int(versionRaw)
		history, err := t.manager.GetVersionHistory(ctx, memoryID)
		if err != nil {
			return nil, fmt.Errorf("failed to get version history: %w", err)
		}
		for _, m := range history {
			if v, ok := m.Metadata["version"]; ok {
				if fmt.Sprintf("%v", v) == fmt.Sprintf("%d", version) {
					return map[string]any{
						"id":         m.ID,
						"content":    m.Content,
						"type":       string(m.Type),
						"category":   m.Category,
						"created_at": m.CreatedAt,
						"version":    version,
					}, nil
				}
			}
		}
		return nil, fmt.Errorf("version %d not found", version)
	}

	// Build result with version metadata
	result := map[string]any{
		"id":               mem.ID,
		schemaPropContent:  mem.Content,
		schemaPropType:     string(mem.Type),
		schemaPropCategory: mem.Category,
		"created_at":       mem.CreatedAt,
	}

	// Add version info if available in metadata
	if mem.Metadata != nil {
		if v, ok := mem.Metadata["version"]; ok {
			result["version"] = v
		}
		if parentID, ok := mem.Metadata["parent_id"]; ok {
			result["parent_id"] = parentID
		}
		if isCurrent, ok := mem.Metadata["is_current"]; ok {
			result["is_current"] = isCurrent
		}
	}

	return result, nil
}

// MemoryGetVersionHistoryTool retrieves the version history of a memory.
type MemoryGetVersionHistoryTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryGetVersionHistoryTool creates a new memory get version history tool.
func NewMemoryGetVersionHistoryTool(manager *memory.Manager) *MemoryGetVersionHistoryTool {
	return &MemoryGetVersionHistoryTool{manager: manager}
}

func (t *MemoryGetVersionHistoryTool) Name() string { return "memory_get_version_history" }

func (t *MemoryGetVersionHistoryTool) Category() string { return "memory" }

func (t *MemoryGetVersionHistoryTool) Description() string {
	return "Retrieve the version history of a memory by its ID. Returns all versions of the memory in chronological order, showing how it evolved over time. Each version includes its content, timestamp, and version metadata."
}

func (t *MemoryGetVersionHistoryTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropMemoryID: {
				Type:        schemaTypeString,
				Description: "The ID of the memory to retrieve version history for.",
			},
		},
		Required: []string{"memory_id"},
	}
}

func (t *MemoryGetVersionHistoryTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	memoryID, ok := args["memory_id"].(string)
	if !ok || memoryID == "" {
		return nil, fmt.Errorf("memory_id is required")
	}

	// Get version history
	memories, err := t.manager.GetVersionHistory(ctx, memoryID)
	if err != nil {
		return nil, fmt.Errorf("failed to get version history: %w", err)
	}

	if len(memories) == 0 {
		return map[string]any{
			schemaPropMemoryID: memoryID,
			"versions":         []any{},
			schemaPropMessage:  "No version history found",
		}, nil
	}

	// Build version history result
	versions := make([]map[string]any, 0, len(memories))
	for _, mem := range memories {
		version := map[string]any{
			"id":              mem.ID,
			schemaPropContent: mem.Content,
			"created_at":      mem.CreatedAt,
		}

		// Add version metadata if available
		if mem.Metadata != nil {
			if v, ok := mem.Metadata["version"]; ok {
				version["version"] = v
			}
			if parentID, ok := mem.Metadata["parent_id"]; ok {
				version["parent_id"] = parentID
			}
			if isCurrent, ok := mem.Metadata["is_current"]; ok {
				version["is_current"] = isCurrent
			}
			if agentID, ok := mem.Metadata["agent_id"]; ok {
				version["agent_id"] = agentID
			}
		}

		versions = append(versions, version)
	}

	return map[string]any{
		schemaPropMemoryID: memoryID,
		"version_count":    len(versions),
		"versions":         versions,
		"current_version":  getCurrentVersionFromList(versions),
	}, nil
}

// getCurrentVersionFromList finds the current version from a list of versions.
func getCurrentVersionFromList(versions []map[string]any) int {
	for _, v := range slices.Backward(versions) {
		var isCurrent int
		switch val := v["is_current"].(type) {
		case int:
			isCurrent = val
		case float64:
			isCurrent = int(val)
		default:
			continue
		}
		if isCurrent == 1 {
			switch ver := v["version"].(type) {
			case int:
				return ver
			case float64:
				return int(ver)
			}
		}
	}
	return len(versions)
}

// ============================================================================
// Memory Curation Tools (Hindsight Bank Pattern)
// ============================================================================

// MemoryRetainTool queues facts into a "Hindsight bank" for later recall.
type MemoryRetainTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryRetainTool creates a new memory retain tool.
func NewMemoryRetainTool(manager *memory.Manager) *MemoryRetainTool {
	return &MemoryRetainTool{manager: manager}
}

func (t *MemoryRetainTool) Name() string { return "memory_retain" }

func (t *MemoryRetainTool) Category() string { return "memory" }

func (t *MemoryRetainTool) Description() string {
	return "Queue a fact into the Hindsight bank for later recall. Use this to deliberately curate important knowledge that should be remembered, such as key decisions, learnings, preferences, or domain insights. Unlike automatic memory storage, retain is intentional and selective."
}

func (t *MemoryRetainTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropContent: {
				Type:        schemaTypeString,
				Description: "The fact to retain. Should be concise, self-contained, and clearly stated.",
			},
			"domain": {
				Type:        schemaTypeString,
				Description: "Optional domain label to organize retained facts (e.g., 'architecture', 'debugging', 'team-process').",
			},
			"importance": {
				Type:        schemaTypeString,
				Description: "Importance level: 'high' for critical knowledge, 'medium' for useful context, 'low' for nice-to-know.",
				Enum:        []string{"high", "medium", "low"},
			},
		},
		Required: []string{"content"},
	}
}

// MemoryRetainResult is returned after retaining a fact.
type MemoryRetainResult struct {
	Success      bool   `json:"success"`
	MemoryID     string `json:"memory_id,omitempty"`
	Domain       string `json:"domain,omitempty"`
	Importance   string `json:"importance,omitempty"`
	Message      string `json:"message"`
	HindsightLen int    `json:"hindsight_count,omitempty"`
}

func (t *MemoryRetainTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	content, _ := args["content"].(string)
	if content == "" {
		return nil, fmt.Errorf("content is required")
	}

	domain, _ := args["domain"].(string)
	importance, _ := args["importance"].(string)
	if importance == "" {
		importance = "medium"
	}

	// Store as task memory with special category for retained facts.
	// Scope stamp (leaf 03-agent-recall-wiring T3): same rule as
	// memory_store — explicit scope honored, default = the session's own
	// scope from the loop-injected identity.
	retainScope, retainMeta := stampScope(ctx, map[string]any{
		"retained":   true,
		"domain":     domain,
		"importance": importance,
	}, "")
	mem := memory.Memory{
		Content:  content,
		Type:     memory.MemoryTypeTask,
		Category: "hindsight:" + importance,
		Scope:    retainScope,
		Metadata: retainMeta,
	}

	id, err := t.manager.Store(ctx, mem)
	if err != nil {
		return nil, fmt.Errorf("failed to retain memory: %w", err)
	}

	// Count total retained facts for feedback
	stats := t.manager.Stats()

	return MemoryRetainResult{
		Success:      true,
		MemoryID:     id,
		Domain:       domain,
		Importance:   importance,
		Message:      fmt.Sprintf("Fact retained in hindsight bank (importance: %s)", importance),
		HindsightLen: stats.TaskCount,
	}, nil
}

// MemoryRecallTool searches the Hindsight bank for curated facts.
type MemoryRecallTool struct {
	tools.ToolDefaults
	manager *memory.Manager
}

// NewMemoryRecallTool creates a new memory recall tool.
func NewMemoryRecallTool(manager *memory.Manager) *MemoryRecallTool {
	return &MemoryRecallTool{manager: manager}
}

func (t *MemoryRecallTool) Name() string { return "memory_recall" }

func (t *MemoryRecallTool) Category() string { return "memory" }

func (t *MemoryRecallTool) Description() string {
	return "Search the Hindsight bank for curated facts. Use this to retrieve deliberately retained knowledge relevant to the current task. Recall returns facts that were intentionally saved, not automatic conversation history."
}

func (t *MemoryRecallTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			"query": {
				Type:        schemaTypeString,
				Description: "Search query for finding relevant retained facts.",
			},
			"domain": {
				Type:        schemaTypeString,
				Description: "Optional domain filter (e.g., 'architecture', 'debugging').",
			},
			"min_importance": {
				Type:        schemaTypeString,
				Description: "Minimum importance level to include.",
				Enum:        []string{"high", "medium", "low"},
			},
			"limit": {
				Type:        schemaTypeInteger,
				Description: "Maximum number of results to return.",
			},
		},
		Required: []string{"query"},
	}
}

// MemoryRecallResult is returned after recalling facts.
type MemoryRecallResult struct {
	Success bool         `json:"success"`
	Results []MemoryFact `json:"results,omitempty"`
	Count   int          `json:"count"`
	Message string       `json:"message"`
}

// MemoryFact represents a recalled fact from the Hindsight bank.
type MemoryFact struct {
	ID          string `json:"id"`
	Content     string `json:"content"`
	Domain      string `json:"domain,omitempty"`
	Importance  string `json:"importance"`
	RetrievedAt string `json:"retrieved_at"`
}

func (t *MemoryRecallTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}

	query, _ := args["query"].(string)
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}

	domain, _ := args["domain"].(string)
	minImportance, _ := args["min_importance"].(string)
	var limitRaw int
	if v, ok := args["limit"].(float64); ok {
		limitRaw = int(v)
	}
	if limitRaw == 0 {
		limitRaw = 10
	}

	// Search task memories (hindsight facts are stored as task memories)
	// with the session scope filter (leaf 03-agent-recall-wiring T3).
	results, err := t.manager.Search(ctx, memory.MemoryQuery{
		Query: query,
		Type:  memory.MemoryTypeTask,
		Limit: limitRaw,
	}, scopeSearchOptions(ctx)...)
	if err != nil {
		return nil, fmt.Errorf("failed to recall memories: %w", err)
	}

	// Filter and convert results — only include retained hindsight facts
	facts := make([]MemoryFact, 0, len(results))
	for _, r := range results {
		// Skip non-hindsight memories: check category prefix or retained metadata flag
		isHindsight := strings.HasPrefix(r.Memory.Category, "hindsight")
		if !isHindsight && r.Memory.Metadata != nil {
			if retained, ok := r.Memory.Metadata["retained"].(bool); ok && retained {
				isHindsight = true
			}
		}
		if !isHindsight {
			continue
		}
		// Skip if importance filter applies
		if minImportance != "" && r.Memory.Metadata != nil {
			if imp, ok := r.Memory.Metadata["importance"].(string); ok {
				if importanceRank(imp) < importanceRank(minImportance) {
					continue
				}
			}
		}

		// Extract domain from metadata or category
		dom := domain
		if dom == "" && r.Memory.Metadata != nil {
			if d, ok := r.Memory.Metadata["domain"].(string); ok {
				dom = d
			}
		}

		// Extract importance
		imp := "medium"
		if r.Memory.Metadata != nil {
			if i, ok := r.Memory.Metadata["importance"].(string); ok {
				imp = i
			}
		}

		facts = append(facts, MemoryFact{
			ID:          r.Memory.ID,
			Content:     r.Memory.Content,
			Domain:      dom,
			Importance:  imp,
			RetrievedAt: time.Now().Format(time.RFC3339),
		})
	}

	return MemoryRecallResult{
		Success: true,
		Results: facts,
		Count:   len(facts),
		Message: fmt.Sprintf("Recalled %d facts from hindsight bank", len(facts)),
	}, nil
}

// importanceRank returns a numeric rank for importance (higher = more important).
func importanceRank(level string) int {
	switch level {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

// MemoryReflectTool performs meta-cognition on stored memories to generate
// insights. When a knowledge graph is attached via SetGraph, the tool also
// surfaces epistemic signals: contradicts/superseded/potential_contradicts
// edges, pending decision/prediction reviews, and auto claims awaiting
// triage.
type MemoryReflectTool struct {
	tools.ToolDefaults
	manager   *memory.Manager
	llmClient *llm.Client
	graph     memoryGraphInspector
}

// memoryGraphInspector is the minimal graph interface MemoryReflectTool
// needs to surface epistemic edges. Defined locally so the tool can accept
// either *memory.KnowledgeGraph or a test double without a hard dep.
type memoryGraphInspector interface {
	GetEdgesForMemory(ctx context.Context, memoryID string) (out, in []memory.MemoryEdge, err error)
}

// SetGraph attaches a graph inspector used to surface epistemic edges in
// the reflection output. Nil-safe per CLAUDE.md setter convention: callers
// may pass nil to detach the graph.
func (t *MemoryReflectTool) SetGraph(g memoryGraphInspector) {
	if g != nil {
		t.graph = g
	}
}

// NewMemoryReflectTool creates a new memory reflect tool.
func NewMemoryReflectTool(manager *memory.Manager, llmClient *llm.Client) *MemoryReflectTool {
	return &MemoryReflectTool{
		manager:   manager,
		llmClient: llmClient,
	}
}

func (t *MemoryReflectTool) Name() string { return "memory_reflect" }

func (t *MemoryReflectTool) Category() string { return "memory" }

func (t *MemoryReflectTool) Description() string {
	return "Perform meta-cognition on stored memories to generate insights, identify patterns, or synthesize learnings. Use this to reflect on accumulated knowledge and extract higher-level understanding from individual facts."
}

func (t *MemoryReflectTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			"domain": {
				Type:        schemaTypeString,
				Description: "Domain to reflect on (e.g., 'architecture', 'debugging', 'team-process').",
			},
			"prompt": {
				Type:        schemaTypeString,
				Description: "Specific reflection prompt or question to guide the analysis.",
			},
			"min_importance": {
				Type:        schemaTypeString,
				Description: "Minimum importance level to include in reflection.",
				Enum:        []string{"high", "medium", "low"},
			},
		},
		Required: []string{"prompt"},
	}
}

// MemoryReflectResult contains reflection insights.
type MemoryReflectResult struct {
	Success   bool     `json:"success"`
	Insights  []string `json:"insights,omitempty"`
	Summary   string   `json:"summary"`
	FactsUsed int      `json:"facts_used"`
	Message   string   `json:"message"`
}

func (t *MemoryReflectTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if t.manager == nil {
		return nil, fmt.Errorf("memory manager not configured")
	}
	if t.llmClient == nil {
		return nil, fmt.Errorf("LLM client not configured for memory reflection")
	}

	prompt, _ := args["prompt"].(string)
	if prompt == "" {
		return nil, fmt.Errorf("prompt is required")
	}

	domain, _ := args["domain"].(string)
	minImportance, _ := args["min_importance"].(string)

	// Gather relevant memories
	queryStr := prompt
	if domain != "" {
		queryStr = domain + " " + prompt
	}

	results, err := t.manager.Search(ctx, memory.MemoryQuery{
		Query:    queryStr,
		Type:     memory.MemoryTypeTask,
		Category: "hindsight",
		Limit:    50,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to gather memories for reflection: %w", err)
	}

	// Filter by importance and domain
	var filteredMemories []memory.Memory
	for _, r := range results {
		// Filter by domain if specified
		if domain != "" && r.Memory.Metadata != nil {
			if d, ok := r.Memory.Metadata["domain"].(string); ok && d != domain {
				continue
			}
		}

		// Filter by importance
		if minImportance != "" && r.Memory.Metadata != nil {
			if imp, ok := r.Memory.Metadata["importance"].(string); ok {
				if importanceRank(imp) < importanceRank(minImportance) {
					continue
				}
			}
		}

		filteredMemories = append(filteredMemories, r.Memory)
	}

	// Gather epistemic signals. These are best-effort: any failure leaves
	// the corresponding slice empty. The LLM synthesis below gets both the
	// hindsight facts and the epistemic context.
	claimResults := t.searchEpistemic(ctx, memory.MemoryTypeClaim, prompt, 20)
	decisionResults := t.searchEpistemic(ctx, memory.MemoryTypeDecision, prompt, 10)
	predictionResults := t.searchEpistemic(ctx, memory.MemoryTypePrediction, prompt, 10)
	questionResults := t.searchEpistemic(ctx, memory.MemoryTypeQuestion, prompt, 10)

	// Surface contradicts/superseded/potential_contradicts edges from the
	// graph (when attached) for the top epistemic memories found above.
	contradictions := t.collectContradictionEdges(ctx, claimResults)

	// Pending reviews (decisions due, predictions past horizon) and auto
	// claims awaiting triage. All best-effort.
	pendingDecisions, pendingPredictions := t.collectPendingReviews(ctx)
	autoCandidates := t.collectAutoClaims(ctx)

	if len(filteredMemories) == 0 && len(claimResults) == 0 {
		return map[string]any{
			"success":               false,
			"message":               "No relevant memories found for reflection",
			"facts_used":            0,
			"epistemic":             map[string]any{},
			"contradictions":        contradictions,
			"pending_reviews":       map[string]any{"decisions": pendingDecisions, "predictions": pendingPredictions},
			"auto_claim_candidates": autoCandidates,
		}, nil
	}

	// Build context from memories
	var factsContext strings.Builder
	factsContext.WriteString("The following facts have been retained in the hindsight bank:\n\n")
	for i, mem := range filteredMemories {
		dom := ""
		if mem.Metadata != nil {
			if d, ok := mem.Metadata["domain"].(string); ok {
				dom = d
			}
		}
		imp := "medium"
		if mem.Metadata != nil {
			if i2, ok := mem.Metadata["importance"].(string); ok {
				imp = i2
			}
		}
		fmt.Fprintf(&factsContext, "[%d] (domain: %s, importance: %s) %s\n", i+1, dom, imp, mem.Content)
	}

	// Append epistemic context to the LLM prompt so the model can reason
	// about contradictions and pending reviews alongside the facts.
	if len(claimResults) > 0 || len(contradictions) > 0 || len(pendingDecisions) > 0 || len(pendingPredictions) > 0 {
		factsContext.WriteString("\nEpistemic context:\n")
		for _, r := range claimResults {
			fmt.Fprintf(&factsContext, "- [claim:%s] %s\n", r.Memory.ID, truncatePreview(r.Memory.Content, 100))
		}
		for _, c := range contradictions {
			fmt.Fprintf(&factsContext, "- [contradiction] %s -> %s (%s)\n", c["source_id"], c["target_id"], c["edge_type"])
		}
		for _, d := range pendingDecisions {
			fmt.Fprintf(&factsContext, "- [decision-due] %s\n", truncatePreview(d.Memory.Content, 100))
		}
		for _, p := range pendingPredictions {
			fmt.Fprintf(&factsContext, "- [prediction-due] %s\n", truncatePreview(p.Memory.Content, 100))
		}
	}

	// Call LLM for reflection
	messages := []llm.ChatMessage{
		{
			Role:    llm.RoleSystem,
			Content: "You are performing meta-cognition on retained memories. Analyze the provided facts and generate insights, identify patterns, or synthesize learnings based on the user's reflection prompt.",
		},
		{
			Role:    llm.RoleUser,
			Content: fmt.Sprintf("%s\n\n---\n\nReflection prompt: %s\n\nGenerate 3-5 key insights and a brief summary.", factsContext.String(), prompt),
		},
	}

	response, err := t.llmClient.Chat(ctx, messages)
	if err != nil {
		return nil, fmt.Errorf("failed to generate reflection: %w", err)
	}

	// Parse response into structured insights
	insights := parseInsightsFromResponse(response.Content)

	return map[string]any{
		"success":    true,
		"insights":   insights,
		"summary":    response.Content,
		"facts_used": len(filteredMemories),
		"message":    fmt.Sprintf("Generated reflection from %d facts and %d epistemic memories", len(filteredMemories), len(claimResults)),
		"epistemic": map[string]any{
			"claims":      claimResults,
			"decisions":   decisionResults,
			"predictions": predictionResults,
			"questions":   questionResults,
		},
		"contradictions":        contradictions,
		"pending_reviews":       map[string]any{"decisions": pendingDecisions, "predictions": pendingPredictions},
		"auto_claim_candidates": autoCandidates,
	}, nil
}

// searchEpistemic runs a best-effort search for epistemic memories of the
// given type, swallowing errors so reflection continues on partial data.
func (t *MemoryReflectTool) searchEpistemic(ctx context.Context, memType memory.MemoryType, prompt string, limit int) []memory.MemoryResult {
	if t.manager == nil {
		return nil
	}
	results, err := t.manager.Search(ctx, memory.MemoryQuery{
		Type:  memType,
		Query: prompt,
		Limit: limit,
	})
	if err != nil {
		return nil
	}
	return results
}

// collectContradictionEdges walks the graph edges for each claim and reports
// contradicts/superseded/potential_contradicts relationships. Best-effort.
func (t *MemoryReflectTool) collectContradictionEdges(ctx context.Context, claims []memory.MemoryResult) []map[string]any {
	if t.graph == nil || len(claims) == 0 {
		return nil
	}
	targetTypes := map[memory.EdgeType]struct{}{
		memory.EdgeTypeContradicts:          {},
		memory.EdgeTypeSuperseded:           {},
		memory.EdgeTypePotentialContradicts: {},
	}
	var out []map[string]any
	for _, r := range claims {
		outEdges, inEdges, err := t.graph.GetEdgesForMemory(ctx, r.Memory.ID)
		if err != nil {
			continue
		}
		for _, e := range outEdges {
			if _, ok := targetTypes[e.EdgeType]; ok {
				out = append(out, map[string]any{
					"source_id": e.SourceID,
					"target_id": e.TargetID,
					"edge_type": string(e.EdgeType),
					"weight":    e.Weight,
				})
			}
		}
		for _, e := range inEdges {
			if _, ok := targetTypes[e.EdgeType]; ok {
				out = append(out, map[string]any{
					"source_id": e.SourceID,
					"target_id": e.TargetID,
					"edge_type": string(e.EdgeType),
					"weight":    e.Weight,
				})
			}
		}
	}
	return out
}

// collectPendingReviews wraps Manager.ListPendingReviews and returns the
// decision/prediction slices as-is on success. Best-effort: errors return
// nil, nil.
func (t *MemoryReflectTool) collectPendingReviews(ctx context.Context) (decisions, predictions []memory.MemoryResult) {
	if t.manager == nil {
		return nil, nil
	}
	decisions, predictions, err := t.manager.ListPendingReviews(ctx, time.Now())
	if err != nil {
		return nil, nil
	}
	return decisions, predictions
}

// collectAutoClaims wraps Manager.ListAutoClaims and returns recent auto
// claims awaiting user triage. Best-effort: errors return nil.
func (t *MemoryReflectTool) collectAutoClaims(ctx context.Context) []memory.MemoryResult {
	if t.manager == nil {
		return nil
	}
	// Surface all auto claims created in the past 30 days.
	cutoff := time.Now().AddDate(0, 0, -30)
	auto, err := t.manager.ListAutoClaims(ctx, cutoff, 20)
	if err != nil {
		return nil
	}
	return auto
}

// parseInsightsFromResponse extracts bullet-point insights from LLM response.

// numberedInsightRegex matches numbered list items like "1." or "1)"
var numberedInsightRegex = regexp.MustCompile(`^\d+[\.\)]\s*`)

// parseInsightsFromResponse extracts bullet-point insights from LLM response.
func parseInsightsFromResponse(content string) []string {
	lines := strings.Split(content, "\n")
	insights := make([]string, 0, 5)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		// Look for numbered or bulleted insights
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "• ") {
			insights = append(insights, strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(line, "- "), "* "), "• "))
		} else if numberedInsightRegex.MatchString(line) {
			// Numbered list like "1." or "1)"
			insights = append(insights, numberedInsightRegex.ReplaceAllString(line, ""))
		}
	}

	if len(insights) == 0 {
		// Fall back to treating entire response as summary
		insights = append(insights, content)
	}

	return insights
}

// Ensure all curation tools implement the Tool interface.
var _ tools.Tool = (*MemoryRetainTool)(nil)
var _ tools.Tool = (*MemoryRecallTool)(nil)
var _ tools.Tool = (*MemoryReflectTool)(nil)
