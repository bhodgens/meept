package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// ErrCodeInvalidArgs is the machine-readable ErrCode stamped on tool-result
// envelopes whose arguments failed the registry-level schema gate
// (ValidateToolArgs) before the tool could run.
const ErrCodeInvalidArgs = "invalid_args"

// SchemaMode controls how tool definitions are exposed to the LLM.
//
// SchemaModeFull ships every tool's complete parameter schema (legacy
// behavior). SchemaModeIndexed collapses non-core tools to a one-line
// description that instructs the model to call tool_view{name} for the full
// schema, conserving tokens on every request.
type SchemaMode string

const (
	// SchemaModeFull ships complete parameter schemas for every tool.
	// This is the registry's default; callers must opt in to indexed mode.
	SchemaModeFull SchemaMode = "full"
	// SchemaModeIndexed stubs non-core tools to one-line descriptions and
	// empty object schemas; the alwaysFull set keeps core tools intact.
	SchemaModeIndexed SchemaMode = "indexed"
)

// metaToolName is the tool_view builtin's registration name. It is the
// expansion mechanism for indexed mode, so it is never stubbed: it is
// implicitly added to the always-full set on every SetSchemaMode call,
// even when the caller omits it.
const metaToolName = "tool_view"

// Registry maintains a collection of registered tools.
//
// The registry is thread-safe and can be used concurrently by multiple
// goroutines. Tools can be registered and unregistered at runtime.
type Registry struct {
	mu     sync.RWMutex
	tools  map[string]Tool
	logger *slog.Logger

	// gate is the optional per-execution enforcement hook (contract C2,
	// docs/plans/20261031-tool-provider-seam/master.md). Nil (the zero
	// value) preserves the legacy behavior byte-identically; guarded by mu.
	gate ExecGate

	// schemaMode and alwaysFull are guarded by mu. alwaysFull is treated
	// as immutable after being stored (copy-on-write): SetSchemaMode builds
	// a fresh map and swaps the reference, so readers may hold the reference
	// past the lock and read it without further synchronization.
	schemaMode SchemaMode
	alwaysFull map[string]struct{}

	// HI-3 registry tool-timeout arm (registry_timeout.go): the
	// daemon-resolved tools.default_timeout_secs budget and the
	// tools.timeouts per-name overrides. Guarded by mu. Zero default =
	// wrapper disabled (legacy byte-identical delegate).
	defaultToolTimeout time.Duration
	toolTimeouts       map[string]time.Duration
}

// NewRegistry creates a new empty tool registry.
func NewRegistry(logger *slog.Logger) *Registry {
	if logger == nil {
		logger = slog.Default()
	}
	return &Registry{
		tools:  make(map[string]Tool),
		logger: logger,
	}
}

// Register adds a tool to the registry.
// If a tool with the same name already exists, it will be replaced.
func (r *Registry) Register(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	name := tool.Name()
	if _, exists := r.tools[name]; exists {
		r.logger.Warn("replacing existing tool registration", "name", name)
	}
	r.tools[name] = tool
	r.logger.Info("registered tool", "name", name)
}

// Unregister removes a tool from the registry.
// Returns an error if the tool is not found.
func (r *Registry) Unregister(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.tools[name]; !exists {
		return fmt.Errorf("tool not found: %s", name)
	}
	delete(r.tools, name)
	r.logger.Info("unregistered tool", "name", name)
	return nil
}

// Get returns a tool by name, or nil if not found.
func (r *Registry) Get(name string) Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tools[name]
}

// List returns all registered tools.
func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	tools := make([]Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, tool)
	}

	// Sort by name for consistent ordering
	sort.Slice(tools, func(i, j int) bool {
		return tools[i].Name() < tools[j].Name()
	})

	return tools
}

// Names returns a sorted list of all registered tool names.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// CanonicalName returns the canonical registration name for a tool.
// The canonical name is the value returned by Tool.Name(), normalized to
// lowercase with surrounding whitespace trimmed. This is the single source
// of truth for how tool names appear in constitution tool references
// (tools_allowed / tools_forbidden) and in the tool registry's lookup key.
//
// C3: This function exists so that constitution tool references can be
// validated against canonical names at load time. Callers should use this
// function when comparing user-provided or constitution-declared tool
// names to the registry — never compare raw strings directly.
func CanonicalName(tool Tool) string {
	if tool == nil {
		return ""
	}
	return normalizeToolName(tool.Name())
}

// normalizeToolName lowercases and trims a tool name string so that
// constitution references (which may have inconsistent casing or
// whitespace) match against the canonical registry key. Non-nil tool
// objects already return canonical-cased names from Name(), but
// user-supplied strings in constitution JSON may not.
func normalizeToolName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// CanonicalNames returns a sorted list of all canonical tool names
// currently registered. This is the set against which constitution
// tool references should be validated.
func (r *Registry) CanonicalNames() map[string]struct{} {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make(map[string]struct{}, len(r.tools))
	for name := range r.tools {
		out[normalizeToolName(name)] = struct{}{}
	}
	return out
}

// IsCanonicalName reports whether the given name matches a registered
// tool after normalization. Returns false for empty strings.
func (r *Registry) IsCanonicalName(name string) bool {
	key := normalizeToolName(name)
	if key == "" {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for registered := range r.tools {
		if normalizeToolName(registered) == key {
			return true
		}
	}
	return false
}

// Count returns the number of registered tools.
func (r *Registry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.tools)
}

// SetSchemaMode configures how tool definitions are exposed to the LLM.
//
// In SchemaModeIndexed, tools named in alwaysFull keep their complete
// schemas; all other tools are stubbed to a one-line description ending in
// ` use tool_view{name}.` and an empty object parameter schema. The
// tool_view meta tool is always implicitly added to the always-full set so
// the expansion mechanism is itself never stubbed, even if the caller
// omits it. In SchemaModeFull (and for any unrecognized mode value, which
// is treated as full) every tool ships its complete schema — byte-identical
// legacy behavior.
//
// It is safe to call at runtime while other goroutines read definitions;
// mode switches take effect on the next GetDefinitions/ToLLMDefinitions
// call. Note that switching modes changes the definitions payload and will
// invalidate provider-side prompt caches by design.
func (r *Registry) SetSchemaMode(mode SchemaMode, alwaysFull []string) {
	set := make(map[string]struct{}, len(alwaysFull)+1)
	for _, name := range alwaysFull {
		if name == "" {
			continue
		}
		set[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	// The meta tool is the expansion mechanism for indexed mode; stubbing
	// it would make the index unusable, so it is always full.
	set[metaToolName] = struct{}{}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.schemaMode = mode
	r.alwaysFull = set
}

// indexedStubDescription appends the tool_view expansion instruction to a
// tool's original description.
func indexedStubDescription(name, description string) string {
	return fmt.Sprintf("%s use tool_view{%s}.", description, name)
}

// ToLLMDefinitions converts all registered tools to LLM tool definitions.
// This format is suitable for passing to the LLM client's tools parameter.
//
// In indexed schema mode, non-core tools are stubbed (see SetSchemaMode).
// The mode/alwaysFull state is snapshotted under the lock and the
// definition building happens outside it, so schema transformation work
// never runs while holding the mutex.
func (r *Registry) ToLLMDefinitions() []llm.ToolDefinition {
	r.mu.RLock()
	mode := r.schemaMode
	alwaysFull := r.alwaysFull
	tools := make([]Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		tools = append(tools, tool)
	}
	r.mu.RUnlock()

	indexed := mode == SchemaModeIndexed
	definitions := make([]llm.ToolDefinition, 0, len(tools))
	for _, tool := range tools {
		name := tool.Name()
		description := tool.Description()
		params := tool.Parameters()

		if indexed && !isAlwaysFullTool(alwaysFull, name) {
			description = indexedStubDescription(name, description)
			params = emptyObjectParameters()
		}

		def := llm.NewToolDefinition(name, description, params)
		definitions = append(definitions, def)
	}

	// Sort by name for consistent ordering
	sort.Slice(definitions, func(i, j int) bool {
		return definitions[i].Function.Name < definitions[j].Function.Name
	})

	return definitions
}

// isAlwaysFullTool reports whether the named tool must always ship its full
// schema in indexed mode. The alwaysFull set is a copy-on-write reference:
// it is only ever replaced wholesale under the lock, so reading it here
// without synchronization is safe.
func isAlwaysFullTool(alwaysFull map[string]struct{}, name string) bool {
	_, ok := alwaysFull[normalizeToolName(name)]
	return ok
}

// emptyObjectParameters returns the canonical stub parameter schema used
// for indexed (non-core) tools: an object with no properties.
func emptyObjectParameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type:       "object",
		Properties: make(map[string]llm.ParameterProperty),
	}
}

// Execute runs a tool by name with the given arguments.
// Returns an error if the tool is not found.
func (r *Registry) Execute(ctx context.Context, name string, args map[string]any) (*ToolResult, error) {
	tool := r.Get(name)
	if tool == nil {
		return nil, fmt.Errorf("tool not found: %s", name)
	}

	// Registry-level boundary gate: the tool's own declared Required schema
	// is server-enforced BEFORE Execute. A model that sends {} gets a typed
	// ArgValidationError naming the argument (ErrCode "invalid_args") and
	// the tool is never invoked — the 2026-09-18 e2e run showed 45 identical
	// task_create{} calls because nothing structural stopped the loop.
	if err := ValidateToolArgs(tool, args); err != nil {
		if ae, ok := errors.AsType[*ArgValidationError](err); ok {
			r.logger.Warn("tool arguments failed schema validation",
				"name", name,
				"arg", ae.Arg,
				"problem", ae.Problem,
			)
		} else {
			r.logger.Warn("tool arguments failed validation", "name", name, "error", err)
		}
		res := NewErrorResultErr(err)
		res.ErrCode = ErrCodeInvalidArgs
		return res, nil
	}

	r.logger.Debug("executing tool",
		"name", name,
		"args", args,
	)

	// Per-execution enforcement gate (G1-G4 live in the concrete gate, not
	// here): BeforeExecute runs AFTER ValidateToolArgs and BEFORE the tool
	// body. A block surfaces as a typed error RESULT naming the reason
	// (never a Go error) and the tool body never runs. AfterExecute fires
	// for every execution, including error results and Go errors, so the
	// audit tier behind the gate records every call. A nil gate skips the
	// whole block: legacy behavior byte-identically. The tool handed to the
	// gate is posture-wrapped when a gate is armed: G4 fail-closed makes
	// IsReadOnly report FALSE regardless of the tool's own claim, matching
	// the MCPTool posture (mcp/tool.go:105) for every category.
	gate := r.Gate()
	if gate != nil {
		seen := posturedTool{Tool: tool}
		if err := gate.BeforeExecute(ctx, seen, args); err != nil {
			r.logger.Warn("tool execution blocked by gate",
				"name", name,
				"reason", err,
			)
			res := NewErrorResultErr(err)
			res.ErrCode = ErrCodeGateBlocked
			return res, nil
		}

		// HI-3: one shared timeout wrapper (registry_timeout.go). The
		// gate already ran BEFORE this call — order preserved.
		result, execErr, timedOut := r.executeBounded(ctx, name, seen, args)
		res := buildToolResult(r.logger, name, result, execErr)
		if timedOut {
			res.ErrCode = ErrCodeToolTimeout
		}
		gate.AfterExecute(ctx, seen, args, res, execErr)
		return res, nil
	}

	result, err, timedOut := r.executeBounded(ctx, name, tool, args)
	if err != nil {
		r.logger.Warn("tool execution failed",
			"name", name,
			"error", err,
		)
		res := NewErrorResultErr(err)
		if timedOut {
			res.ErrCode = ErrCodeToolTimeout
		}
		return res, nil
	}

	// If result is already a ToolResult, return it directly to preserve evidence
	if tr, ok := result.(*ToolResult); ok {
		return tr, nil
	}
	// Also handle value-type ToolResult (some tools return value not pointer)
	if tr, ok := result.(ToolResult); ok {
		return &tr, nil
	}

	return NewSuccessResult(result), nil
}

// buildToolResult normalizes a tool's raw Execute outputs into the
// standardized *ToolResult envelope, with the legacy failure log. Shared by
// the gated path; the nil-gate path keeps its original inline shape
// byte-identically.
func buildToolResult(logger *slog.Logger, name string, result any, err error) *ToolResult {
	if err != nil {
		logger.Warn("tool execution failed",
			"name", name,
			"error", err,
		)
		return NewErrorResultErr(err)
	}

	// If result is already a ToolResult, return it directly to preserve evidence
	if tr, ok := result.(*ToolResult); ok {
		return tr
	}
	// Also handle value-type ToolResult (some tools return value not pointer)
	if tr, ok := result.(ToolResult); ok {
		return &tr
	}

	return NewSuccessResult(result)
}

// posturedTool wraps a Tool with G4's fail-closed posture inheritance
// (docs/plans/20261031-tool-provider-seam, master.md C2): whenever a gate
// is armed, IsReadOnly and IsConcurrencySafe report FALSE regardless of the
// tool's own claim - the same conservative default MCPTool carries
// (mcp/tool.go:105). Only the posture-query methods are overridden; Execute
// dispatches to the wrapped tool so the gate never changes tool behavior.
type posturedTool struct {
	Tool
}

// IsReadOnly returns false unconditionally: the fail-closed posture.
func (p posturedTool) IsReadOnly(map[string]any) bool { return false }

// IsConcurrencySafe returns false unconditionally: the fail-closed posture.
func (p posturedTool) IsConcurrencySafe(map[string]any) bool { return false }

// ErrCodeGateBlocked is the machine-readable ErrCode stamped on tool-result
// envelopes whose execution was refused by the injected ExecGate's
// BeforeExecute (security scan block, posture fail-closed, ledger failure).
// The envelope's Error field carries the human-readable gate reason.
const ErrCodeGateBlocked = "gate_blocked"

// SetGate injects the per-execution enforcement gate (contract C2). Nil (or
// a typed-nil ExecGate holding a nil concrete pointer) restores the legacy
// behavior byte-identically, so non-daemon test usages are unaffected.
//
// Ordering: SetGate must be called BEFORE any Execute on this registry -
// the daemon wires it immediately after the registry is constructed, before
// any tool can run. Calling it mid-flight re-arms enforcement for subsequent
// executions only.
func (r *Registry) SetGate(g ExecGate) {
	if isTypedNilGate(g) {
		g = nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gate = g
}

// Gate returns the currently injected gate, or nil when none is armed
// (nil-safe read for tests).
func (r *Registry) Gate() ExecGate {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.gate
}

// GateCheck runs the pre-execution half of the gate (ValidateToolArgs +
// BeforeExecute) WITHOUT running the tool body, and GateComplete runs the
// post-execution half (AfterExecute). They exist for callers whose
// execution path cannot route through Execute - the agent executor's
// streaming branch (StreamingTool.ExecuteStreaming) is the live case: it
// must keep its progress-callback path, so it gates around the call
// instead of inside it.
//
// Live-path rule (05-e2e-gate.md finding, 2026-10-31): the agent executor
// calls tool.Execute directly and never Registry.Execute, so a gate armed
// only in the registry is dead on the live path. Callers that hold a
// *tools.Registry and execute tool handles directly MUST bracket the call
// with GateCheck/GateComplete. Sequence:
//
//	err := reg.GateCheck(ctx, toolName, tool, args)  // nil gate = nil error
//	if err != nil { /* blocked: ErrCodeGateBlocked, body never runs */ }
//	result, execErr := tool.Execute(...)  // or ExecuteStreaming
//	reg.GateComplete(ctx, toolName, tool, args, result, execErr)
//
// A nil registry or nil gate makes both methods no-ops, so un-gated
// callers (unit tests, non-daemon binaries) keep byte-identical behavior.
// GateCheck's returned error carries the gate's block reason; the
// typed-envelope ErrCodeGateBlocked stamp is available via ErrCodeGateBlocked
// for callers that build ToolResults. AfterExecute fires even when execErr
// is non-nil, and also for the blocked case is NOT called (the block is
// the BeforeExecute outcome; the concrete gate records blocks itself via
// its Before path).
func (r *Registry) GateCheck(ctx context.Context, name string, tool Tool, args map[string]any) error {
	if r == nil {
		return nil
	}
	gate := r.Gate()
	if gate == nil {
		return nil
	}
	if err := ValidateToolArgs(tool, args); err != nil {
		return err
	}
	return gate.BeforeExecute(ctx, posturedTool{Tool: tool}, args)
}

// GateComplete is the AfterExecute half of the bracket; see GateCheck.
// result and execErr are the raw tool outputs exactly as returned by the
// body (success value or Go error) - the same normalization Execute applies
// via buildToolResult happens here before AfterExecute observes them.
func (r *Registry) GateComplete(ctx context.Context, name string, tool Tool, args map[string]any, result any, execErr error) {
	if r == nil {
		return
	}
	gate := r.Gate()
	if gate == nil {
		return
	}
	gate.AfterExecute(ctx, posturedTool{Tool: tool}, args, buildToolResult(r.logger, name, result, execErr), execErr)
}

// isTypedNilGate reports whether g is a non-nil interface value whose
// concrete value is nil (a typed-nil). Per the repo setters rule, storing
// one would arm a gate whose every method call panics on the nil receiver;
// it is normalized to a plain nil instead.
func isTypedNilGate(g ExecGate) bool {
	if g == nil {
		return false
	}
	rv := reflect.ValueOf(g)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan,
		reflect.Func, reflect.Interface, reflect.UnsafePointer:
		return rv.IsNil()
	default:
		return false
	}
}

// GetDefinitions returns tool definitions for the LLM.
// This is an alias for ToLLMDefinitions for compatibility with agent.ToolRegistry.
func (r *Registry) GetDefinitions() []llm.ToolDefinition {
	return r.ToLLMDefinitions()
}

// ToolInfo holds basic tool metadata for listing/reporting.
type ToolInfo struct {
	Name        string
	Description string
}

// CategoryTools groups tools by their category.
type CategoryTools struct {
	Category string
	Tools    []ToolInfo
}

// ToolsByCategory returns all registered tools grouped by their category.
// Tools that don't implement Categorizer are placed in the "general" category.
// Returns a map of category name -> sorted list of tool names.
func (r *Registry) ToolsByCategory() map[string][]string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make(map[string][]string)
	for _, tool := range r.tools {
		cat := GetCategory(tool)
		result[cat] = append(result[cat], tool.Name())
	}

	// Sort tool names within each category
	for cat := range result {
		sort.Strings(result[cat])
	}

	return result
}

// CategorizedTools returns all registered tools grouped by category with their descriptions.
// Returns a sorted slice of CategoryTools, ordered by category name.
func (r *Registry) CategorizedTools() []CategoryTools {
	r.mu.RLock()
	defer r.mu.RUnlock()

	catMap := make(map[string][]ToolInfo)
	for _, tool := range r.tools {
		cat := GetCategory(tool)
		catMap[cat] = append(catMap[cat], ToolInfo{
			Name:        tool.Name(),
			Description: tool.Description(),
		})
	}

	result := make([]CategoryTools, 0, len(catMap))
	for cat, tools := range catMap {
		sort.Slice(tools, func(i, j int) bool {
			return tools[i].Name < tools[j].Name
		})
		result = append(result, CategoryTools{
			Category: cat,
			Tools:    tools,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Category < result[j].Category
	})

	return result
}

// ToolRetryPolicy defines retry semantics for a specific tool.
//
//nolint:revive // stutter with package name is intentional for API clarity
type ToolRetryPolicy struct {
	MaxRetries      int              // Maximum number of retry attempts
	RetryDelay      time.Duration    // Base delay between retries
	Exponential     bool             // Use exponential backoff (delay * 2^attempt)
	Retryable       bool             // Whether retries are allowed
	RetryableErrors []*regexp.Regexp // Patterns for retryable errors (nil = all errors retryable)
}

// defaultRetryPolicies defines retry semantics for builtin tools.
var defaultRetryPolicies = map[string]ToolRetryPolicy{
	// File operations - writes are not retryable (side effects)
	"file_read": {
		MaxRetries:  1,
		RetryDelay:  100 * time.Millisecond,
		Exponential: false,
		Retryable:   true,
	},
	"file_write": {
		MaxRetries: 0,
		Retryable:  false, // Side effects - may cause duplication
	},
	"delete_file": {
		MaxRetries: 0,
		Retryable:  false, // Side effects
	},
	"list_directory": {
		MaxRetries:  1,
		RetryDelay:  100 * time.Millisecond,
		Exponential: false,
		Retryable:   true,
	},

	// Shell execution - not retryable due to side effects
	"shell": {
		MaxRetries: 0,
		Retryable:  false,
	},

	// Web operations - highly retryable (network failures)
	"web_fetch": {
		MaxRetries:  2,
		RetryDelay:  1 * time.Second,
		Exponential: true,
		Retryable:   true,
	},
	"web_search": {
		MaxRetries:  2,
		RetryDelay:  1 * time.Second,
		Exponential: true,
		Retryable:   true,
	},

	// Memory operations - retryable (transient DB locks)
	"memory_read": {
		MaxRetries: 1,
		RetryDelay: 100 * time.Millisecond,
		Retryable:  true,
	},
	"memory_write": {
		MaxRetries: 1,
		RetryDelay: 100 * time.Millisecond,
		Retryable:  true,
	},
	"memory_search": {
		MaxRetries: 1,
		RetryDelay: 100 * time.Millisecond,
		Retryable:  true,
	},

	// Task operations - not retryable (state changes)
	"task_create": {
		MaxRetries: 0,
		Retryable:  false,
	},
	"task_update": {
		MaxRetries: 0,
		Retryable:  false,
	},

	// Platform operations - depends on operation
	"platform_agents": {
		MaxRetries: 1,
		RetryDelay: 100 * time.Millisecond,
		Retryable:  true,
	},
	"platform_tools": {
		MaxRetries: 1,
		RetryDelay: 100 * time.Millisecond,
		Retryable:  true,
	},
	"platform_status": {
		MaxRetries: 1,
		RetryDelay: 100 * time.Millisecond,
		Retryable:  true,
	},

	// Default - conservative retry for unknown tools
	"default": {
		MaxRetries: 0,
		Retryable:  false,
	},
}

// getRetryPolicy returns the retry policy for a tool.
func getRetryPolicy(toolName string) ToolRetryPolicy {
	policy, ok := defaultRetryPolicies[toolName]
	if !ok {
		policy = defaultRetryPolicies["default"]
	}
	return policy
}

// HasRetryPolicy reports whether toolName has an EXPLICIT entry in the
// registry retry policy table (as opposed to the conservative "default"
// fallback). Callers that must not change behavior for unlisted tools —
// the agent executor's registry-retry lane, mission-control-foundation
// leaf 08 — consult this to route only policy-covered names through
// ExecuteWithRetry and leave every other name on their legacy path.
func HasRetryPolicy(toolName string) bool {
	_, ok := defaultRetryPolicies[toolName]
	return ok
}

// isRetryableError checks if an error matches retryable patterns.
func isRetryableError(errMsg string, patterns []*regexp.Regexp) bool {
	if len(patterns) == 0 {
		return true // All errors retryable
	}
	for _, pattern := range patterns {
		if pattern.MatchString(errMsg) {
			return true
		}
	}
	return false
}

// ExecuteWithRetry executes a tool with retry semantics based on tool-specific policies.
// Returns the result of the first successful execution or the last error.
func (r *Registry) ExecuteWithRetry(ctx context.Context, name string, args map[string]any) (*ToolResult, error) {
	policy := getRetryPolicy(name)

	if !policy.Retryable {
		// No retry - execute once
		return r.Execute(ctx, name, args)
	}

	var lastErr error
	var lastResult *ToolResult

	for attempt := 0; attempt <= policy.MaxRetries; attempt++ {
		result, err := r.Execute(ctx, name, args)

		if err == nil && result != nil && result.Success {
			// Success - return immediately
			return result, nil
		}

		// Deterministic refusals are never retried (leaf 08 boundary
		// rule, mirroring agent.IsRetryable's ErrGateBlocked exclusion):
		// a gate block or a schema-validation rejection re-runs the
		// identical denied call and burns the budget. Return the typed
		// envelope immediately — the block stays a block.
		if err == nil && result != nil &&
			(result.ErrCode == ErrCodeGateBlocked || result.ErrCode == ErrCodeInvalidArgs) {
			return result, nil
		}

		// Record error for potential return
		if err != nil {
			lastErr = err
		} else if result != nil && result.Error != "" {
			lastErr = fmt.Errorf("%s", result.Error)
			lastResult = result
		}

		// Guard against nil lastErr (shouldn't happen, but defensive)
		if lastErr == nil {
			lastErr = fmt.Errorf("unknown error during tool execution")
		}

		// Check if error is retryable
		if !isRetryableError(lastErr.Error(), policy.RetryableErrors) {
			// Non-retryable error - fail immediately
			r.logger.Debug("Tool execution failed with non-retryable error",
				"name", name,
				"attempt", attempt+1,
				"error", lastErr,
			)
			if lastResult != nil {
				return lastResult, nil
			}
			return NewErrorResultErr(lastErr), nil
		}

		// Wait before retry (if not last attempt)
		if attempt < policy.MaxRetries {
			delay := policy.RetryDelay
			if policy.Exponential {
				// Cap the shift exponent to prevent overflow for very high
				// MaxRetries values. 1 << 30 (~17 minutes at 1s base) is the
				// practical ceiling before time.Duration int64 overflow.
				shift := min(attempt, 30)
				delay *= time.Duration(1 << uint(shift))
			}

			select {
			case <-ctx.Done():
				return NewErrorResultErr(ctx.Err()), ctx.Err()
			case <-time.After(delay):
				r.logger.Debug("Retrying tool execution",
					"name", name,
					"attempt", attempt+2,
					"delay", delay,
				)
			}
		}
	}

	// All retries exhausted - guard against nil lastErr
	if lastErr == nil {
		lastErr = fmt.Errorf("tool execution failed with no error recorded")
	}

	r.logger.Warn("Tool execution failed after all retries",
		"name", name,
		"max_retries", policy.MaxRetries,
		"error", lastErr,
	)

	if lastResult != nil {
		return lastResult, nil
	}
	return NewErrorResultErr(lastErr), nil
}

// Executor is a Registry that implements ToolExecutor.
var _ ToolExecutor = (*Registry)(nil)
