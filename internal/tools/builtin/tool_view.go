package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/models"
)

// DefaultToolViewLRUSize is the default capacity of the tool_view definition
// cache when the constructor receives a non-positive size.
const DefaultToolViewLRUSize = 32

// ToolViewTool returns the full parameter schema for a registered tool by
// name. It is the expansion mechanism for indexed schema mode: the registry
// stubs non-core tools to a one-line description, and the model calls
// tool_view{name} to load the complete definition on demand.
//
// Expansions are LRU-cached so repeated views of the same tool do not
// re-marshal large schemas. Cached values are captured from reg.Get(name) —
// the full-fidelity tool itself — so definitions are guaranteed complete even
// while the registry is in indexed mode (stubbing happens only in
// GetDefinitions/ToLLMDefinitions, a different path).
type ToolViewTool struct {
	tools.ToolDefaults
	reg *tools.Registry

	// activateHook, when set, is called after a successful tool_view result
	// with the viewed tool's name. The dynamic-tools exposure engine (leaf
	// 05/06) sets it to promote the tool into the episode's active set via
	// ExposurePlan.Promote (design §3.2). nil = legacy (no activation).
	// Guarded by mu alongside the LRU maps.
	activateHook func(name string)

	mu      sync.Mutex
	entries map[string][]byte // tool name -> JSON-marshalled definition
	order   []string          // LRU order; oldest first
	size    int               // capacity
}

// NewToolViewTool creates a new tool_view tool. lruSize <= 0 defaults to
// DefaultToolViewLRUSize (32).
func NewToolViewTool(reg *tools.Registry, lruSize int) *ToolViewTool {
	if lruSize <= 0 {
		lruSize = DefaultToolViewLRUSize
	}
	return &ToolViewTool{
		reg:     reg,
		entries: make(map[string][]byte, lruSize),
		order:   make([]string, 0, lruSize),
		size:    lruSize,
	}
}

// SetActivateHook installs the activation hook called after a successful
// tool_view result with the viewed tool's name (dynamic-tools leaf 05,
// design §3.2). The caller typically passes a closure over the episode's
// ExposurePlan so a viewed tool is promoted into the active set (append-only).
// A nil hook is the legacy posture: viewing never activates. Thread-safe;
// idempotent for a single-episode plan.
func (t *ToolViewTool) SetActivateHook(hook func(name string)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.activateHook = hook
}

func (t *ToolViewTool) Name() string { return "tool_view" }

func (t *ToolViewTool) Category() string { return "meta" }

func (t *ToolViewTool) Description() string {
	return "Return the full parameter schema for a named tool as JSON. " +
		"Use this to expand a tool whose schema was summarized to a one-line description before calling it."
}

func (t *ToolViewTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			schemaPropName: {
				Type:        schemaTypeString,
				Description: "The registered tool name to view, e.g. \"web_fetch\".",
			},
		},
		Required: []string{schemaPropName},
	}
}

// Execute expands a tool name to its full llm.ToolDefinition JSON.
//
// Mutex scope: the LRU map is snapshotted/mutated under t.mu, but JSON
// marshaling and the registry lookup happen outside it (mutexio).
func (t *ToolViewTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	name, _ := args["name"].(string)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}

	// bughunt config-tools F-1 (tool_view half): expand ONLY tools inside
	// this agent's role ceiling. The daemon-wide registration bound t.reg
	// to the FULL registry, so any agent could pull a full parameter
	// schema for a tool outside its ceiling; the shared LRU cache leaked
	// schemas across agents too. The executor injects the agent's
	// filtered registry into the call context (agent.ContextWithToolRegistry)
	// — when present it is the authoritative view: an out-of-ceiling name
	// is refused BEFORE the cache is consulted, and lookups go through the
	// filtered Get. Standalone callers (nil ctx value) keep the legacy
	// t.reg path.
	scope := agent.ToolRegistryFromContext(ctx)
	if scope != nil && scope.Get(name) == nil {
		return nil, fmt.Errorf("tool %q is outside this agent's tool ceiling", name)
	}

	t.mu.Lock()
	cached, ok := t.entries[name]
	t.mu.Unlock()
	if ok {
		result := t.viewResult(name, cached)
		t.fireActivate(name)
		return result, nil
	}

	if t.reg == nil {
		return nil, fmt.Errorf("tool registry not available")
	}

	tool := t.reg.Get(name)
	if tool == nil {
		return nil, fmt.Errorf("tool not found: %s", name)
	}

	// Build and marshal the full-fidelity definition outside the LRU lock.
	// reg.Get returns the live tool, so the definition is complete even in
	// indexed schema mode.
	def := llm.NewToolDefinition(tool.Name(), tool.Description(), tool.Parameters())
	raw, err := json.Marshal(def)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal tool definition for %s: %w", name, err)
	}

	t.mu.Lock()
	t.record(name, raw)
	t.mu.Unlock()

	result := t.viewResult(name, raw)
	t.fireActivate(name)
	return result, nil
}

// fireActivate snapshots the activation hook under the LRU lock and invokes
// it OUTSIDE the lock (mutexio: the hook promotes the tool into the episode's
// ExposurePlan, which takes its own mutex; running it while holding t.mu
// would nest the two lock domains). Nil-safe: a nil hook is the legacy
// posture (viewing never activates) and the call is a no-op.
func (t *ToolViewTool) fireActivate(name string) {
	t.mu.Lock()
	hook := t.activateHook
	t.mu.Unlock()
	if hook != nil {
		hook(name)
	}
}

// viewResult wraps the definition JSON in the standard tool-result envelope
// with an evidence record, mirroring the value-type ToolResult pattern used
// by other builtins (web_fetch).
func (t *ToolViewTool) viewResult(name string, raw []byte) tools.ToolResult {
	return tools.ToolResult{
		Success: true,
		Result:  string(raw),
		Evidence: []models.Evidence{
			models.NewEvidence(
				models.EvidenceAPIResponse,
				name,
				fmt.Sprintf("bytes=%d", len(raw)),
				t.Name(),
			),
		},
	}
}

// record inserts or refreshes an entry and evicts the least-recently-used
// item when over capacity. Caller must hold t.mu.
func (t *ToolViewTool) record(name string, raw []byte) {
	if _, exists := t.entries[name]; !exists && len(t.entries) >= t.size {
		oldest := t.order[0]
		delete(t.entries, oldest)
		t.order = t.order[1:]
	}
	if _, exists := t.entries[name]; !exists {
		t.order = append(t.order, name)
	} else {
		t.touchLocked(name)
	}
	t.entries[name] = raw
}

// touchLocked moves name to the most-recently-used end of the order slice.
// Caller must hold t.mu.
func (t *ToolViewTool) touchLocked(name string) {
	for i, n := range t.order {
		if n == name {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
	t.order = append(t.order, name)
}

// lruLen reports the current cache entry count. Test-only introspection.
func (t *ToolViewTool) lruLen() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.entries)
}

// IsReadOnly reports that viewing a tool schema never mutates state.
func (t *ToolViewTool) IsReadOnly(map[string]any) bool { return true }

// IsConcurrencySafe reports that concurrent views are safe.
func (t *ToolViewTool) IsConcurrencySafe(map[string]any) bool { return true }

// Ensure ToolViewTool implements the Tool interface.
var _ tools.Tool = (*ToolViewTool)(nil)
