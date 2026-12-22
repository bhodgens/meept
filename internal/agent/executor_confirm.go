package agent

// executor_confirm.go — issue #304: the mid-turn HITL confirm sink.
//
// The executor's NeedsConfirm branch used to be a HARD deny ("action
// requires user confirmation") because nothing could answer back. This
// file adds the sink: a registry of PARKED tool calls carrying tool
// name + args + a confirmation id, keyed by that id. The executor parks
// a NeedsConfirm call here (when a sink is wired), returns an
// "awaiting operator confirmation" result so the model's turn ends
// cleanly, and the daemon exposes the parked rows on the attention feed
// resolved through the tool_calls.confirm RPC (approve = dispatch the
// staged call through the executor's normal path; reject = drop it).
//
// Shape deliberately mirrors PendingChangesRegistry
// (internal/tools/builtin/pending_changes.go): id + session + payload +
// createdAt, Get/Remove/GetBySessions aggregate read. NOT the same
// registry — a staged file change and a parked tool call share the
// review surface (the attention feed), never a lifecycle.

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/id"
)

// PendingToolCall is one parked tool call awaiting operator confirmation.
// Every field is exported so the daemon's RPC/feed layer can project it
// without reaching into this package's internals.
type PendingToolCall struct {
	// ID is the confirmation id ("conf-..." hex). It is the key every
	// surface shares: the park result names it, the attention feed item
	// references it, and tool_calls.confirm params carry it.
	ID string `json:"id"`
	// SessionID attributes the parked call to the session whose turn
	// produced it (empty when the executor had no session binding).
	SessionID string `json:"session_id"`
	// AgentID is the executor's agent id (attribution in feed items).
	AgentID string `json:"agent_id"`
	// ToolName + Args are the staged call. Args is the PARSED argument
	// map (what Execute would receive), never raw JSON.
	ToolName string         `json:"tool_name"`
	Args     map[string]any `json:"args,omitempty"`
	Call     llm.ToolCall   `json:"-"`
	// Action is the permission action the call mapped to (send_message
	// and friends) — surfaced for the operator's why text.
	Action string `json:"action,omitempty"`
	// Risk is the effective risk level string from the CheckResult.
	Risk string `json:"risk,omitempty"`
	// CreatedAt is the park time; the feed renders age from it.
	CreatedAt time.Time `json:"created_at"`
}

// ConfirmPendingRegistry holds parked tool calls awaiting operator
// confirmation. In-memory, session-scoped, bounded by operator action
// (approve/reject) — deliberately NOT durable: a daemon restart drops
// parked calls, and the parked turn dies with the process that would
// have executed them (same posture as PendingChangesRegistry).
type ConfirmPendingRegistry struct {
	mu     sync.RWMutex
	parked map[string]*PendingToolCall
}

// NewConfirmPendingRegistry creates an empty registry.
func NewConfirmPendingRegistry() *ConfirmPendingRegistry {
	return &ConfirmPendingRegistry{parked: make(map[string]*PendingToolCall)}
}

// Park stages a tool call for operator confirmation and returns the row
// carrying its confirmation id. The toolCall may carry a zero Function;
// the registry serializes what it needs into Args either way.
func (r *ConfirmPendingRegistry) Park(sessionID, agentID, toolName string, args map[string]any, toolCall llm.ToolCall, action, risk string) *PendingToolCall {
	row := &PendingToolCall{
		ID:        id.Generate("conf-"),
		SessionID: sessionID,
		AgentID:   agentID,
		ToolName:  toolName,
		Args:      args,
		Call:      toolCall,
		Action:    action,
		Risk:      risk,
		CreatedAt: time.Now().UTC(),
	}
	r.mu.Lock()
	r.parked[row.ID] = row
	r.mu.Unlock()
	return row
}

// Get returns the parked row for id (ok=false when unknown or already
// resolved).
func (r *ConfirmPendingRegistry) Get(id string) (*PendingToolCall, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	row, ok := r.parked[id]
	return row, ok
}

// Remove drops a parked row (resolve path: approve dispatches the call
// with the row removed first so a concurrent confirm cannot double-run;
// reject just drops).
func (r *ConfirmPendingRegistry) Remove(id string) {
	r.mu.Lock()
	delete(r.parked, id)
	r.mu.Unlock()
}

// GetBySessions is the aggregate read the attention feed uses: every
// parked row whose SessionID is in the set. Empty/nil ids = every parked
// row (the all-scope feed). Oldest first — the feed keeps a stable
// order.
func (r *ConfirmPendingRegistry) GetBySessions(sessionIDs []string) []*PendingToolCall {
	r.mu.RLock()
	rows := make([]*PendingToolCall, 0, len(r.parked))
	for _, row := range r.parked {
		if len(sessionIDs) == 0 {
			rows = append(rows, row)
			continue
		}
		for _, sid := range sessionIDs {
			if row.SessionID == sid {
				rows = append(rows, row)
				break
			}
		}
	}
	r.mu.RUnlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt.Before(rows[j].CreatedAt) })
	return rows
}

// ParkedArgsJSON renders the staged args for the park result / feed why
// text. Unmarshalable args degrade to "{}" — the summary is advisory,
// never a failure path.
func ParkedArgsJSON(args map[string]any) string {
	if len(args) == 0 {
		return "{}"
	}
	b, err := json.Marshal(args)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ParkToolCall is the executor-side park helper: it stages the call when
// a sink is wired and returns the confirmation id. Nil registry returns
// "" — the caller must treat "" as "no sink, fail closed".
func (e *Executor) ParkToolCall(ctx context.Context, toolCall llm.ToolCall, toolName string, args map[string]any, action, risk string) string {
	if e == nil || e.confirmRegistry == nil {
		return ""
	}
	return e.confirmRegistry.Park(
		toolsSessionID(ctx), e.agentID, toolName, args, toolCall, action, risk,
	).ID
}

// ConfirmPending exposes the wired registry (nil when standalone).
func (e *Executor) ConfirmPending() *ConfirmPendingRegistry {
	if e == nil {
		return nil
	}
	return e.confirmRegistry
}

// ExecutorSetWorkingDirResolver arms the session->working-dir resolver on
// the loop's executor (loop-level seam for the daemon wiring; the
// approved-call path reads it through workingDirHint). Nil-safe.
func (l *AgentLoop) ExecutorSetWorkingDirResolver(fn func(sessionID string) string) {
	if l == nil || fn == nil {
		return
	}
	l.mu.RLock()
	exec := l.executor
	l.mu.RUnlock()
	if exec != nil {
		exec.SetWorkingDirResolver(fn)
	}
}

// confirmBypassCtxKey is the approve-path context stamp: a context
// carrying it re-enters Execute with the security confirm/deny stage
// bypassed (the operator's tool_calls.confirm approval IS the gate's
// resolution — #304). Everything else (fail-closed checker presence,
// registry gates, timeouts) stays armed. Unexported; the only producer
// is ExecuteApproved.
type confirmBypassCtxKey struct{}

// ContextWithConfirmBypass stamps ctx as an operator-approved dispatch.
func ContextWithConfirmBypass(ctx context.Context) context.Context {
	return context.WithValue(ctx, confirmBypassCtxKey{}, true)
}

// confirmBypassFromContext reports the stamp.
func confirmBypassFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(confirmBypassCtxKey{}).(bool)
	return v
}

// ExecuteApproved dispatches an operator-approved parked call through
// the executor's NORMAL tool path: registry lookup + the same retry/
// gate/streaming dispatch a live call takes. This is the tool_calls.confirm
// approve path (#304): the security NeedsConfirm verdict is NOT re-run —
// the operator's approval is that gate's resolution — but every other
// downstream gate (registry ExecGate, exposure plan, timeout, group
// network class) stays armed because the call re-enters Execute with a
// bypass-confirm context stamp. The context carries the parked row's
// session binding so session-scoped tool seams (working dir, session id)
// resolve as they would have in the original turn.
func (e *Executor) ExecuteApproved(ctx context.Context, row PendingToolCall) *ExecutionResult {
	if e == nil {
		return &ExecutionResult{ToolCallID: row.Call.ID, Success: false, Error: "executor not configured"}
	}
	// Re-arm the session seams the original turn carried (best-effort:
	// a parked row without a session id keeps the legacy sessionless
	// posture).
	if row.SessionID != "" {
		ctx = tools.ContextWithSessionID(ctx, row.SessionID)
	}
	if wd := e.workingDirHint(row.SessionID); wd != "" {
		ctx = tools.ContextWithWorkingDir(ctx, wd)
	}
	// The bypass stamp: the security stage inside Execute sees it and
	// skips the confirm/deny verdict (the approval already happened).
	ctx = ContextWithConfirmBypass(ctx)
	return e.Execute(ctx, row.Call)
}

// workingDirHint is a best-effort session->working-dir resolution for
// approved calls. The executor does not own the session store; empty is
// the honest answer and the tools' own ErrNoWorkingDir posture applies.
// The daemon may arm a richer resolver via SetWorkingDirResolver.
func (e *Executor) workingDirHint(sessionID string) string {
	if e == nil {
		return ""
	}
	e.mu.RLock()
	fn := e.workingDirResolver
	e.mu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn(sessionID)
}

// SetWorkingDirResolver arms the session->working-dir seam the confirm
// approve path uses to re-bind the original turn's directory on the
// approved call's context. Nil-safe per setter convention.
func (e *Executor) SetWorkingDirResolver(fn func(sessionID string) string) {
	if e == nil || fn == nil {
		return
	}
	e.mu.Lock()
	e.workingDirResolver = fn
	e.mu.Unlock()
}

// actionNameForTool resolves the ToolActionMap action for a tool (the
// fallback is the tool name itself — the same rule checkPermission
// uses), for the parked-call audit surface.
func actionNameForTool(toolName string) string {
	if action, ok := ToolActionMap[toolName]; ok {
		return action
	}
	return toolName
}

// toolsSessionID resolves the turn's session id from the tool context
// (the same injection internal/tools carries); empty when the turn
// carried no session binding.
func toolsSessionID(ctx context.Context) string {
	return tools.SessionIDFromContext(ctx)
}
