// Package tools provides tool registration and execution for the meept daemon.
//
// Tools are the primary mechanism by which the LLM agent interacts with the
// system. Each tool defines its parameters via JSON Schema and implements an
// Execute method that performs the actual work.
package tools

import (
	"context"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/pkg/models"
)

// Tool is the interface that all meept tools must implement.
//
// A tool provides metadata (name, description, parameters) that is sent to the
// LLM so it can decide when to invoke the tool, and an Execute method that
// performs the actual action.
//
//nolint:revive // stutter with package name is intentional for API clarity
type Tool interface {
	// Name returns the unique identifier for this tool.
	// Tool names should be snake_case (e.g., "file_read", "shell_execute").
	Name() string

	// Description returns a human-readable description of what the tool does.
	// This is included in the LLM prompt to help it decide when to use the tool.
	Description() string

	// Parameters returns the JSON Schema parameters for this tool.
	// The schema uses the OpenAI function calling format.
	Parameters() llm.FunctionParameters

	// Execute runs the tool with the given arguments.
	// Arguments are parsed from the JSON provided by the LLM.
	// Returns the result as a map, or an error if execution fails.
	Execute(ctx context.Context, args map[string]any) (any, error)

	// IsReadOnly reports whether the tool call with the given input is a
	// read-only operation that does not mutate any state. Read-only tools
	// can be safely parallelized and cached. The input map contains the
	// parsed tool arguments so implementations can make input-dependent
	// decisions (e.g., shell commands that only read vs. write).
	IsReadOnly(input map[string]any) bool

	// IsConcurrencySafe reports whether the tool call with the given input
	// can safely execute concurrently with other tool calls. Tools that
	// are concurrency-safe may be parallelized even if they are not
	// strictly read-only (e.g., independent file writes to different paths).
	IsConcurrencySafe(input map[string]any) bool

	// TimeoutMs declares this tool's cooperative execution budget.
	// 0 (the ToolDefaults default) means no declared timeout: the executor
	// delegates unchanged. A value > 0 arms a context deadline around the
	// dispatch (bounding the whole retry loop, so a retry storm cannot
	// outlive the declared budget); on expiry the executor substitutes a
	// structured TOOL_TIMEOUT result instead of leaking a raw
	// context.DeadlineExceeded. Opt-in per tool.
	TimeoutMs() time.Duration
}

// ToolDefaults provides default implementations for the safety-query methods
// on the Tool interface. Embed this struct in tool implementations to inherit
// conservative defaults (not read-only, not concurrency-safe) and override
// only the methods that apply.
type ToolDefaults struct{}

// IsReadOnly returns false by default. Tools that are always read-only should
// override this method to return true.
func (ToolDefaults) IsReadOnly(map[string]any) bool { return false }

// IsConcurrencySafe returns false by default. Tools that can safely execute
// concurrently should override this method to return true.
func (ToolDefaults) IsConcurrencySafe(map[string]any) bool { return false }

// TimeoutMs returns 0 by default: no declared timeout, the executor
// delegates unchanged. Tools that want a cooperative budget override this
// method with their declared duration (dsh convergence leaf 01-tool-timeout,
// contract B1).
func (ToolDefaults) TimeoutMs() time.Duration { return 0 }

// ToolResult is the standardized result envelope returned by tool execution.
//
//nolint:revive // stutter with package name is intentional for API clarity
type ToolResult struct {
	Success   bool              `json:"success"`
	Result    any               `json:"result,omitempty"`
	Error     string            `json:"error,omitempty"`
	Err       error             `json:"-"` // Original typed error (when available) so callers can use errors.Is/As
	Evidence  []models.Evidence `json:"evidence,omitempty"`
	Terminate bool              `json:"terminate,omitempty"` // Advisory: hint that result is final and needs no LLM follow-up
	// ErrCode is a machine-readable error class for failed results
	// (e.g. "invalid_args" for registry-level schema validation failures).
	// Zero value "" for every other path: purely additive, existing
	// constructors are untouched.
	ErrCode string `json:"err_code,omitempty"`
	// TaintLabel records the provenance taint of the result payload.
	// Tools that return data from untrusted sources (web fetches, shell
	// output, etc.) set this so downstream policy checks can apply
	// stricter rules. TaintNone (the zero value) means "no taint" and is
	// the default for tools that don't opt in. See internal/security/taint.
	TaintLabel taint.TaintLabel `json:"taint_label,omitempty"`
}

// NewSuccessResult creates a successful tool result.
func NewSuccessResult(result any) *ToolResult {
	return &ToolResult{
		Success: true,
		Result:  result,
	}
}

// NewSuccessResultWithTerminate creates a successful tool result that signals
// the agent loop to skip LLM follow-up processing.
func NewSuccessResultWithTerminate(result any) *ToolResult {
	return &ToolResult{
		Success:   true,
		Result:    result,
		Terminate: true,
	}
}

// NewErrorResult creates a failed tool result from a plain string.
// Use NewErrorResultErr when you have a typed error so callers can use
// errors.Is / errors.As on the returned *ToolResult.
func NewErrorResult(err string) *ToolResult {
	return &ToolResult{
		Success: false,
		Error:   err,
	}
}

// NewErrorResultErr creates a failed tool result that preserves the original
// typed error alongside its string representation. Callers can use the Err
// field with errors.Is / errors.As to inspect specific error types.
func NewErrorResultErr(err error) *ToolResult {
	if err == nil {
		return &ToolResult{Success: false}
	}
	return &ToolResult{
		Success: false,
		Error:   err.Error(),
		Err:     err,
	}
}

// ToolExecutor wraps a Tool and provides permission checking and auditing.
//
//nolint:revive // stutter with package name is intentional for API clarity
type ToolExecutor interface {
	// Execute runs a tool by name with the given arguments.
	// Returns the result or an error if the tool is not found or execution fails.
	Execute(ctx context.Context, toolName string, args map[string]any) (*ToolResult, error)
}

// PreviewResult describes a deferred action awaiting approval.
type PreviewResult struct {
	// Description is a human-readable summary of what the action will do.
	Description string `json:"description"`
	// Diff is an optional diff or preview content showing the proposed changes.
	Diff string `json:"diff,omitempty"`
	// ToolName is the name of the tool that produced this preview.
	ToolName string `json:"tool_name"`
	// ToolArgs are the original args for Apply/Discard.
	ToolArgs map[string]any `json:"tool_args"`
}

// Deferrable is an optional interface that tools implement to support a
// preview-then-apply workflow. When the agent loop encounters a tool that
// implements Deferrable, it calls Preview first. The result is staged until
// the agent explicitly resolves it via the "resolve" tool.
type Deferrable interface {
	// Preview describes what the tool would do without performing the action.
	Preview(ctx context.Context, args map[string]any) (PreviewResult, error)
	// Apply executes the deferred action.
	Apply(ctx context.Context, args map[string]any) (any, error)
	// Discard cleans up any staged state for the deferred action.
	Discard(ctx context.Context, args map[string]any) error
}

// Categorizer is an optional interface that tools can implement to declare
// their functional category. Tools that don't implement Categorizer are
// assigned to the "general" category.
type Categorizer interface {
	Category() string
}

// GetCategory returns the tool's category, or "general" if it doesn't implement Categorizer.
func GetCategory(t Tool) string {
	if c, ok := t.(Categorizer); ok {
		cat := c.Category()
		if cat != "" {
			return cat
		}
	}
	return "general"
}

// ResultSizer is an optional interface tools implement to declare a minimum
// token budget for their results. The agent loop never compresses a declared
// tool's result below this floor regardless of the dynamic budget. Note that
// the tools package does NOT cap the declared value here: the global ceiling
// (ToolResultMaxTokens) lives in internal/agent and importing agent from
// tools would be an import cycle, so the agent loop caps the floor at the
// ceiling at the consumption site.
type ResultSizer interface {
	// MaxResultTokens returns the minimum token budget this tool's results
	// should get before compression. Non-positive values are ignored.
	MaxResultTokens() int
}

// GetMaxResultTokens returns the tool's declared result-token floor, or 0
// when the tool does not implement ResultSizer or declares a non-positive
// floor. The returned value is the RAW declaration: the agent loop caps it
// at ToolResultMaxTokens (kept in internal/agent to avoid an import cycle).
func GetMaxResultTokens(t Tool) int {
	if s, ok := t.(ResultSizer); ok {
		floor := s.MaxResultTokens()
		if floor > 0 {
			return floor
		}
	}
	return 0
}

// PTYTool is a tool that supports interactive PTY sessions for real-time
// streaming (e.g. gdb, ipython, long-running servers).
type PTYTool interface {
	Tool

	// CreateSession creates a new PTY session.
	CreateSession(sessionID string, config PTYSessionConfig) (*PTYSessionInfo, error)

	// WriteToSession sends input to a PTY session.
	WriteToSession(sessionID string, input []byte) error

	// ReadFromSession reads output from a PTY session (context-aware).
	ReadFromSession(ctx context.Context, sessionID string) ([]byte, error)

	// CloseSession terminates a PTY session.
	CloseSession(sessionID string) error

	// SessionOutput returns a channel for streaming session output.
	SessionOutput(sessionID string) (<-chan []byte, error)
}

// PTYSessionConfig holds PTY session configuration.
type PTYSessionConfig struct {
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Dir     string            `json:"dir,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Rows    int               `json:"rows"`
	Cols    int               `json:"cols"`
	Timeout time.Duration     `json:"-"`
}

// PTYSessionInfo holds session metadata returned to clients.
type PTYSessionInfo struct {
	ID        string    `json:"id"`
	Cmd       string    `json:"cmd"`
	Args      []string  `json:"args,omitempty"`
	Dir       string    `json:"dir,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	Rows      int       `json:"rows"`
	Cols      int       `json:"cols"`
	IsRunning bool      `json:"is_running"`
}
