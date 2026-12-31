package agent

// delegate.go implements the C1 delegation seam: an async DelegateManager
// that supersedes the synchronous delegate_task tool while keeping it
// byte-compatible for existing callers. It spawns children (spawn/fork/acp),
// returns a ChildID + status "running" immediately, records each child in a
// per-session, sync.RWMutex-guarded registry keyed by childID, publishes an
// "agent.delegate.result" bus event on settlement, and exposes a bounded
// Join primitive so a turn can fan out several delegations then await them.
//
// Contract: .hermes/contracts/01-delegation.md (B1, M-C1); leaf
// docs/plans/20261102-dsh-convergence/01-delegation/01-spawn-async.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/id"
)

// maxDelegateDepth is the structural ceiling for a delegated child's nesting
// depth (the registry exposes no per-agent depth knob; guardedInvoke enforces
// the same class of cap for RLM subagents). Spawn clamps req.Depth to this
// ceiling and floors it at 1, mirroring dsh's depth cap posture.
const maxDelegateDepth = 4

// Budget clamps (2026-12-02 stall watchdog): a model-supplied budget may
// request a tighter guard than the daemon default but can never exceed
// these ceilings — an unbounded "budget" defeats the runaway guard it
// exists to provide. 10000 tool calls and a 24 h stall window bound any
// legitimate leaf with room to spare.
const (
	maxDelegateToolBudget   = 10000
	maxDelegateStallSeconds = 24 * 60 * 60
)

// delegateDepthKey carries the CALLING child's nesting depth in the
// tool-execution context (set by runChild on the child's own turn context), so
// a delegated child that itself calls delegate_task threads its depth into the
// next spawn (parent depth + 1) and the runtime nesting cap is real — depth
// above the structural ceiling is REFUSED, not clamped (C16: previously the
// depth was normalized then ignored).
type delegateDepthKey struct{}

// DepthFromContext returns the calling child's nesting depth from ctx (0 when
// unset — the caller is a top-level parent).
func delegateDepthFromContext(ctx context.Context) int {
	if v, ok := ctx.Value(delegateDepthKey{}).(int); ok && v > 0 {
		return v
	}
	return 0
}

// ContextWithDelegateDepth returns a context carrying the child's nesting
// depth, threaded into the child's own turn context so nested spawns chain.
func contextWithDelegateDepth(ctx context.Context, depth int) context.Context {
	return context.WithValue(ctx, delegateDepthKey{}, depth)
}

// delegateBudgetKey carries the SPAWN REQUEST's execution budget into the
// child's own run context (same pattern as delegateDepthKey): Spawn stamps
// it on the child ctx, the agent loop reads it at watchdog registration,
// and arms the per-child stall window + tool-call budget. A context
// without the stamp (direct RunAgent callers, non-delegate turns) leaves
// the legacy watchdog posture byte-identical.
type delegateBudgetKey struct{}

// ContextWithDelegateBudget stamps the child run ctx with its budget.
func ContextWithDelegateBudget(ctx context.Context, b *DelegateBudget) context.Context {
	if b == nil {
		return ctx
	}
	return context.WithValue(ctx, delegateBudgetKey{}, b)
}

// DelegateBudgetFromContext returns the stamped budget (nil when absent).
func DelegateBudgetFromContext(ctx context.Context) *DelegateBudget {
	if b, ok := ctx.Value(delegateBudgetKey{}).(*DelegateBudget); ok {
		return b
	}
	return nil
}

// ChildState is the lifecycle state of a delegated child.
type ChildState string

const (
	// ChildStatePending is a child that was registered but has not started yet.
	ChildStatePending ChildState = "pending"
	// ChildStateRunning is a child whose spawn was accepted and is executing.
	ChildStateRunning ChildState = "running"
	// ChildStateCompleted is a child that settled with a final response.
	ChildStateCompleted ChildState = "completed"
	// ChildStateInterrupted is a child that was cancelled via Cancel.
	ChildStateInterrupted ChildState = "interrupted"
	// ChildStateFailed is a child that settled with an error.
	ChildStateFailed ChildState = "failed"
)

// ChildDescriptor is a durable description of a child that leaf 06 persists
// for cold resume. Version must be current (see childDescriptorVersion); a
// future build's descriptor is rejected by Validate rather than silently
// resumed with wrong semantics. Version 1 (pre-seed) descriptors stay
// readable: they resume brief-only, exactly as before.
type ChildDescriptor struct {
	Version         int       `json:"version"`
	Mode            string    `json:"mode"`
	Provider        string    `json:"provider,omitempty"`
	Label           string    `json:"label,omitempty"`
	AgentProvider   string    `json:"agent_provider,omitempty"`
	AgentModel      string    `json:"agent_model,omitempty"`
	Reasoning       string    `json:"reasoning,omitempty"`
	ParentSessionID string    `json:"parent_session_id"`
	SeedPayload     string    `json:"seed_payload,omitempty"`
	CreatedAt       time.Time `json:"created_at"`

	// Context and OutputSchema carry the spawn request's caller context and
	// output-schema directive (C17) so a cold resume re-renders the brief
	// through the SAME childPrompt pipeline as a fresh spawn (spawn-context
	// render + Context prefix + output_schema instruction) instead of
	// replaying a raw SeedPayload with only a preamble. Empty for pre-C17
	// descriptors (brief-only resume, unchanged).
	Context      string          `json:"context,omitempty"`
	OutputSchema json.RawMessage `json:"output_schema,omitempty"`

	// SeedMessages is the bounded fork-seed snapshot (v2): the parent's
	// completed-turn prefix captured ONCE at spawn, serialized so a cold
	// resume replays the parent-context seed instead of only the brief.
	// Empty for spawn-mode children and for v1 descriptors.
	SeedMessages []llm.ChatMessage `json:"seed_messages,omitempty"`

	// Label is written by SetDescriptorFactory (B6). Reserved field,
	// populated by the same wiring seam leaf 06 ships.

	// Budget carries the spawn request's execution budget (v2-additive
	// field, 2026-12-02 stall watchdog): a cold resume re-arms the same
	// per-child stall window + tool-call guard. Absent (pre-feature
	// descriptors) = nil = daemon defaults, byte-identical resume.
	Budget *DelegateBudget `json:"budget,omitempty"`
}

// Validate reports whether the descriptor is well-formed and current. Full
// implementation (version + mode) lives in delegate_descriptor.go; kept here as
// a thin wrapper for symmetry with the struct it documents.
func (d ChildDescriptor) Validate() error { return validateChildDescriptor(d) }

// ChildRecord is the per-session registry entry for a delegated child.
type ChildRecord struct {
	ChildID         string
	AgentID         string
	ParentSessionID string
	Mode            string
	Model           string
	Provider        string
	ReasoningEffort string
	ConversationID  string
	// State is the durable lifecycle state; see ChildState.
	State      ChildState
	CreatedAt  time.Time
	Result     string
	Err        string
	Descriptor ChildDescriptor
	// Depth is the runtime nesting depth of this child (1 = a top-level
	// spawn): parent depth (threaded through the spawn context) + 1,
	// refused beyond maxDelegateDepth. Recorded for observability; the
	// cap itself is enforced at Spawn (delegateDepthKey).
	Depth int
	// Budget is the effective per-child execution budget (nil = daemon
	// defaults only). Carried for delegate.status observability (the
	// orchestrator's ~1.5x steer heuristic reads WallMinutes; the tool
	// budget sizes the runaway guard).
	Budget *DelegateBudget
	// AbortReason is set at settle time when the watchdog cancelled the
	// child ("llm_stalled", "tool_stalled", "budget_exceeded"); empty
	// otherwise. Drives StopReasonStalled / StopReasonBudget classification.
	AbortReason string
	// StopReason is classified at SETTLE time, where the typed child error
	// (e.g. *llm.RefusalError) is still in scope — never by string-matching
	// the stored Err text. Empty for unsettled/terminal-free states; see
	// classifyStopReason.
	StopReason StopReason
	// Context and OutputSchema ride the spawn request so the resume brief
	// can be re-rendered through the same childPrompt pipeline as a fresh
	// spawn (no drift between fork and resume briefs).
	Context      string
	OutputSchema json.RawMessage
	// seed is the B2 history-seeded fork snapshot, captured ONCE at spawn
	// (not re-derived from the parent's newer history on resume). It rides
	// the child descriptor for cold resume (leaf 06 serializes it); here it
	// keeps the spawn-time snapshot stable in memory for the child run.
	seed []llm.ChatMessage
}

// ChildOptions carries the per-child model routing parameters resolved by the
// route resolver (B4); the identity resolver passes the request's values
// through unchanged.
type ChildOptions struct {
	Provider        string
	Model           string
	ReasoningEffort string
}

// DelegateBudget is the per-child execution budget stamped at spawn
// (2026-12-02 timing-efficiency work; plan-tree canon C1-Budgets). It arms
// the dispatch-layer stall watchdog and the runaway tool-call guard for
// THIS child only — every non-delegate loop keeps the legacy watchdog
// posture. Zero/negative fields disable their lane for the child.
//
// Rationale (measured on 10 plan-implementation campaigns): 36% of child
// wall sat in silent provider stalls over 1h that no timeout ended, and
// one leaf looped 16h / 3251 terminal calls. Progress-based aborts kill
// the hang without killing live work.
type DelegateBudget struct {
	// StallSeconds is the no-progress window on an OPEN LLM call (the
	// clock re-arms on every streamed delta). 0 = manager default
	// (daemon-configured, 1800s); negative = lane disabled for this child.
	StallSeconds int `json:"stall_seconds,omitempty"`
	// ToolCallBudget is the expected terminal/exec call count. Past it the
	// watchdog fires ONE observation alert; at 2x it cancels the child with
	// stop_reason "budget_exceeded". 0 = disabled.
	ToolCallBudget int `json:"tool_calls,omitempty"`
	// WallMinutes is the expected p50 finish time. OBSERVABILITY ONLY —
	// recorded on the child row for the orchestrator's ~1.5x steer
	// heuristic; nothing cancels on wall duration.
	WallMinutes int `json:"wall_minutes,omitempty"`
	// Thinking is the reasoning tier directive: "low" = mechanical leaf
	// (arm a low-effort per-turn reasoning override for the child),
	// "none" = explicit disable, "" / "full" = no override (inherit).
	Thinking string `json:"thinking,omitempty"`
}

// DelegateRequest is the C1 request shape for spawning a delegated child.
type DelegateRequest struct {
	AgentID         string          `json:"agent_id"`
	Message         string          `json:"message"`
	Context         string          `json:"context,omitempty"`
	OutputSchema    json.RawMessage `json:"output_schema,omitempty"`
	Mode            string          `json:"mode,omitempty"` // "spawn"|"fork"|"acp" (default spawn)
	Model           string          `json:"model,omitempty"`
	Provider        string          `json:"provider,omitempty"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	Depth           int             `json:"depth,omitempty"` // max nesting, default 1
	// Budget arms the per-child stall watchdog + runaway tool-call guard
	// (nil = daemon defaults; see DelegateBudget).
	Budget *DelegateBudget `json:"budget,omitempty"`
}

// childWantsForkSeed reports whether the TARGET child agent's own
// configuration opts it into fork transcript seeding (DSH-1
// delegate_context knob). Only "full" opts in: "" and "task" (the
// default) keep the agent's ordinary fresh-brief posture, and any unknown
// value fails SAFE to "task" — the parent's fork request can never force
// transcript inheritance onto an agent that did not declare it.
func childWantsForkSeed(spec *AgentSpec) bool {
	return spec != nil && spec.DelegateContext == "full"
}

// DelegateResult is the C1 result shape; it expands the legacy platform.go
// shape with ChildID + Status so a spawn returns the child handle immediately.
type DelegateResult struct {
	AgentID    string     `json:"agent_id"`
	Success    bool       `json:"success"`
	Response   string     `json:"response,omitempty"`
	Error      string     `json:"error,omitempty"`
	ChildID    string     `json:"child_id,omitempty"` // steer/interrupt key
	Status     string     `json:"status,omitempty"`   // running|completed|interrupted
	StopReason StopReason `json:"stop_reason,omitempty"`
}

// ErrChildNotFound is returned by Lookup/Join/Cancel for an unknown child.
var ErrChildNotFound = fmt.Errorf("delegate: child not found")

// ErrJoinTimeout is returned by Join when a child does not settle within the
// requested bounded wait.
var ErrJoinTimeout = fmt.Errorf("delegate: join timeout")

// childEntry is the internal registry cell: the record plus the settle signal
// (closed exactly once on settlement) and the per-child run context cancel.
type childEntry struct {
	rec     ChildRecord
	settle  chan struct{}
	settled bool // guarded by DelegateManager.mu
	cancel  context.CancelFunc
	sess    *acp.Session // acp mode only; for B3 Send/Cancel
}

// DelegateManager owns async child delegation for a parent session. It is
// safe for concurrent use; every field that can change post-construction is
// guarded by mu (children map).
type DelegateManager struct {
	reg *AgentRegistry
	acp *acp.Manager

	// runFn is the child-execution seam (C10): it runs one child turn,
	// optionally with a model override. It defaults to RunAgent; the daemon
	// wiring (SetRunFunc) binds RunAgentWithModelRef so the RESOLVED route
	// (the allowlist-gated ChildOptions) actually gates the child's first
	// LLM call instead of being recorded as metadata only. Nil-safe: the
	// default closure never arms an override.
	runFn func(ctx context.Context, agentID, message, conversationID, modelRef string) (string, error)

	// modelRefResolver is the R3-3 route-resolution seam (SetModelRefResolver):
	// runChildTurn resolves the child's composed route through it BEFORE the
	// turn launches, fail-closed — an unresolvable ref errors the child turn
	// instead of silently degrading to the spec's own model pin. Nil-safe
	// (legacy pass-through). Immutable after daemon wiring.
	modelRefResolver func(ref string) (string, error)

	mu       sync.RWMutex
	children map[string]*childEntry // childID -> entry
	// resuming holds the in-flight resume claims (C11): childIDs between
	// Resume entry and run registration. Guarded by mu.
	resuming map[string]struct{}

	// Impossible-by-contract: these wiring seams are set once at daemon
	// startup (NewDelegateManager / Set*) and never mutated afterwards, so
	// they are read without the lock. All are nil-safe (default behavior).
	publisher  func(topic string, payload any)
	cancelHook func(childID string) error

	routeResolver     func(ChildOptions, DelegateRequest) (ChildOptions, error) // B4
	forkSeed          func(*Conversation) []llm.ChatMessage                     // B2
	descriptorFactory func(ChildRecord) ChildDescriptor                         // B6
	persist           func(ChildRecord) error                                   // B6

	// seedWriter installs the fork seed onto a child's conversation BEFORE
	// its first turn runs (DSH-1). Conversation seeding is loop-internal
	// state (the conversation cache lives on the AgentLoop), so the manager
	// cannot do it directly; the registry wires the adapter at construction
	// and the manager stays loop-free. Optional: nil leaves the seed riding
	// the rendered brief alone (no conversation pre-seed).
	seedWriter func(agentID, conversationID string, seed []llm.ChatMessage)

	// logger is optional (nil = slog.Default()); it carries the DSH-1
	// degradation line so a fork request on a task-scope child is visible.
	logger *slog.Logger

	// store is the daemon-owned durable child-descriptor store (B6), set once
	// via SetStore. When wired, settle() persists each child's descriptor here
	// (best-effort, never failing the child turn) so an interrupted child can
	// be cold-resumed after a restart. Optional: nil disables durable
	// persistence.
	store session.Store

	// abortReader surfaces the watchdog's recorded abort reason for a
	// worker id (wired by the daemon to Watchdog.LastAbortReason via
	// SetAbortReasonReader). Set once at startup like the other seams and
	// read without the lock. nil = no stall classification (legacy shape).
	abortReader func(workerID string) (string, bool)
}

// SetAbortReasonReader installs the watchdog abort-reason seam used at
// settle time to classify a cancelled child as stalled/budget-exceeded.
// Nil-guarded; nil keeps StopReason classification byte-identical.
func (m *DelegateManager) SetAbortReasonReader(f func(workerID string) (string, bool)) {
	m.abortReader = f
}

// ensureChildSessionRow backs a dedicated delegate child conversation with
// a sessions row stamped OriginAgent (owner decision 2026-12-08) and the
// delegate lineage link (parentSessionID, kind delegate, session-fidelity
// C-E1). The child's turn path never writes the store for its delegate-*
// conversation, so without this the row would never exist and the agent
// origin filter (origin_any=["agent"]) would return nothing. Mint-branch
// only, mirroring the employee standing-session seam (internal/daemon
// ensureEmployeeChatSession): an existing row — matched by id or
// conversation id — is returned untouched and never re-stamped. Best-effort:
// nil store or an error is logged and never fails the spawn.
func (m *DelegateManager) ensureChildSessionRow(conversationID, agentID string) bool {
	if m.store == nil || conversationID == "" {
		return false
	}
	if existing := m.store.Get(conversationID); existing != nil {
		return false
	}
	if existing := m.store.GetByConversationID(conversationID); existing != nil {
		return false
	}
	// Atomic C-A2 create (2026-12-28): Name and OriginAgent land in ONE
	// INSERT (no Ensure + SetOrigin second write), with conversation_id
	// reusing the delegate conversation id.
	if _, err := session.CreateSession(context.Background(), m.store, session.CreateParams{
		ID:                   conversationID,
		Name:                 "delegate: " + agentID,
		Origin:               session.OriginAgent,
		CreateConversationID: false,
	}); err != nil {
		m.log().Debug("delegate: child session row create failed",
			"conversation_id", conversationID, "agent_id", agentID, "error", err)
		return false
	}
	return true
}

// canonicalParentSessionID resolves a caller-supplied parent session id to
// the canonical sessions-row id. Spawn/Resume callers may pass either the
// session id or the conversation id (session_id vs conversation_id duality);
// the lineage columns (sessions.parent_session_id,
// child_descriptors.parent_session_id) must always name the primary session
// row id. Looks up by id first, then by conversation_id; an unknown id falls
// back to the input unchanged (a parent row may not exist yet).
func (m *DelegateManager) canonicalParentSessionID(parentSessionID string) string {
	if m.store == nil || parentSessionID == "" {
		return parentSessionID
	}
	if sess := m.store.Get(parentSessionID); sess != nil {
		return sess.ID
	}
	if sess := m.store.GetByConversationID(parentSessionID); sess != nil {
		return sess.ID
	}
	return parentSessionID
}

// stampChildSessionParent stamps the delegate lineage link on a freshly
// minted child session row (parentSessionID, kind "delegate", 0). Best-effort
// and mint-only, matching ensureChildSessionRow's posture; both production
// stores implement SetParent, and an older fake store without it simply keeps
// the origin-only behavior. The parent id is canonicalized (conversation-id
// callers resolve to the parent's session row id) so the lineage join never
// points at a conv-* id.
func (m *DelegateManager) stampChildSessionParent(conversationID, parentSessionID string) {
	if m.store == nil || conversationID == "" || parentSessionID == "" {
		return
	}
	setter, ok := m.store.(interface {
		SetParent(ctx context.Context, sessionID, parentID, kind string, parentMessageID int64) error
	})
	if !ok {
		return
	}
	canonicalParent := m.canonicalParentSessionID(parentSessionID)
	if err := setter.SetParent(context.Background(), conversationID, canonicalParent, session.ParentKindDelegate, 0); err != nil {
		m.log().Debug("delegate: child session lineage stamp failed",
			"conversation_id", conversationID, "parent_session_id", canonicalParent, "error", err)
	}
}

// NewDelegateManager constructs the manager. A nil registry disables child
// execution (children are still registered and can be settled through the
// test seam / external hooks); publisher and cancelHook are optional and
// nil-safe.
func NewDelegateManager(reg *AgentRegistry, publisher func(string, any), cancelHook func(string) error) *DelegateManager {
	m := &DelegateManager{
		reg:        reg,
		publisher:  publisher,
		cancelHook: cancelHook,
		children:   make(map[string]*childEntry),
		// C10 default run seam: plain RunAgent (no model override). The
		// daemon wiring upgrades it via SetRunFunc when route enforcement
		// is configured.
		runFn: func(ctx context.Context, agentID, message, conversationID, _ string) (string, error) {
			if reg == nil {
				return "", fmt.Errorf("delegate: no agent registry wired")
			}
			return reg.RunAgent(ctx, agentID, message, conversationID)
		},
		// B2: register the history-seeded fork slicer as the default so
		// every spawn path seeds Mode:"fork" without waiting for daemon
		// wiring. It is pure and nil-safe (nil conversation -> nil seed ->
		// fresh shared-transcript spawn), and a later SetForkSeed(nil)
		// still resets to that default no-op behavior.
		forkSeed: completedTurnPrefix,
	}
	return m
}

// SetRunFunc installs the child-execution seam (C10). The daemon binds
// reg.RunAgentWithModelRef here so a spawn's resolved route is enforced as a
// one-shot model override on the child's first LLM call. A nil f resets to
// the default RunAgent path (no override).
func (m *DelegateManager) SetRunFunc(f func(ctx context.Context, agentID, message, conversationID, modelRef string) (string, error)) {
	if f == nil {
		return
	}
	m.runFn = f
}

// SetModelRefResolver installs the delegate route-resolution seam (R3-3):
// runChildTurn resolves the child's recorded route through it BEFORE the turn
// launches, and an unresolvable ref FAILS the child turn instead of silently
// degrading to the spec's own model pin (the pre-C10 allowlist bypass).
// Satisfied structurally by *llm.Resolver's ResolveEscalationRef (an alias
// name or "provider/model" ref -> usable loop model ref, errors when unknown).
// nil keeps the legacy pass-through (the ref rides raw; tests and unwired
// registries never regress).
func (m *DelegateManager) SetModelRefResolver(f func(ref string) (string, error)) {
	if f == nil {
		return
	}
	m.modelRefResolver = f
}

// runChildTurn executes one child turn through the run seam with the
// record's resolved route as the model override (a no-op override when the
// route is empty — the identity-resolution default).
//
// R3-3 (fail-closed route resolution): when a resolver seam is wired, the
// composed ref is resolved BEFORE the turn runs; an unresolvable ref returns
// a clear route error so the child turn FAILS rather than silently running
// the spec model with the recorded route dropped (warn-and-degrade let a
// mistyped or since-removed route bypass the C10 allowlist gate silently).
func (m *DelegateManager) runChildTurn(ctx context.Context, rec ChildRecord, message string) (string, error) {
	modelRef := rec.Model
	if rec.Provider != "" && rec.Model != "" {
		// provider/model form — the resolver's direct-reference shape.
		modelRef = rec.Provider + "/" + rec.Model
	}
	if m.modelRefResolver != nil && modelRef != "" {
		resolved, err := m.modelRefResolver(modelRef)
		if err != nil {
			return "", fmt.Errorf("delegate: route %q for child %s does not resolve: %w", modelRef, rec.ChildID, err)
		}
		modelRef = resolved
	}
	if m.runFn == nil {
		if m.reg == nil {
			return "", fmt.Errorf("delegate: no agent registry wired")
		}
		return m.reg.RunAgent(ctx, rec.AgentID, message, rec.ConversationID)
	}
	return m.runFn(ctx, rec.AgentID, message, rec.ConversationID, modelRef)
}

// SetRouteResolver installs the B4 per-child route resolver. nil resets to the
// identity default (request values pass through unchanged).
func (m *DelegateManager) SetRouteResolver(f func(ChildOptions, DelegateRequest) (ChildOptions, error)) {
	m.routeResolver = f
}

// SetForkSeed installs the B2 fork-seed seam that materializes a parent
// transcript for IsolationSharedTranscript. nil keeps a fresh spawn default.
func (m *DelegateManager) SetForkSeed(f func(*Conversation) []llm.ChatMessage) {
	m.forkSeed = f
}

// SetForkSeedWriter installs the DSH-1 conversation-seed adapter (wired by
// AgentRegistry construction): the adapter stamps a fork child's seed onto
// its conversation before the first turn. nil keeps the brief-only path.
func (m *DelegateManager) SetForkSeedWriter(f func(agentID, conversationID string, seed []llm.ChatMessage)) {
	m.seedWriter = f
}

// log lazily resolves the manager's logger.
func (m *DelegateManager) log() *slog.Logger {
	if m.logger != nil {
		return m.logger
	}
	return slog.Default()
}

// parentConversationFromCtx extracts the calling loop's live conversation
// from the tool-execution context (tools.ContextWithConversation, injected
// by executeToolCallsUngated next to the session id). Legacy callers
// (unwired contexts, direct tool tests) yield nil — the fork path then
// degrades to a fresh brief exactly as before this carrier existed.
func parentConversationFromCtx(ctx context.Context) *Conversation {
	if v, ok := tools.ConversationFromContext(ctx).(*Conversation); ok {
		return v
	}
	return nil
}

// SetDescriptorFactory installs the B6 descriptor writer, stamped onto each
// child at spawn. nil keeps the built-in descriptor.
func (m *DelegateManager) SetDescriptorFactory(f func(ChildRecord) ChildDescriptor) {
	m.descriptorFactory = f
}

// SetPersist installs the B6 persistence hook called on settlement. nil makes
// persistence a no-op.
func (m *DelegateManager) SetPersist(f func(ChildRecord) error) {
	m.persist = f
}

// SetStore installs the daemon-owned durable child-descriptor store (B6). When
// set, every settled child's descriptor is persisted here (best-effort) and
// DelegateManager.Resume can cold-resume an interrupted child after a
// parent/daemon restart. nil disables durable persistence. It never replaces
// the SetPersist hook — if both are set, both run (store first, then hook).
func (m *DelegateManager) SetStore(store session.Store) {
	m.store = store
}

// SetACPManager injects the acp.Manager used for Mode=="acp" delegation
// children. A nil/absent ACP manager makes an acp child settle with
// "acp provider not wired".
func (m *DelegateManager) SetACPManager(acpMgr *acp.Manager) {
	m.acp = acpMgr
}

// Spawn validates the request, registers the child as running, and returns the
// child handle immediately; the child executes on a goroutine and settles
// (bus event + record update) asynchronously.
func (m *DelegateManager) Spawn(ctx context.Context, req DelegateRequest, parentSessionID string) (DelegateResult, error) {
	if req.AgentID == "" {
		return DelegateResult{}, fmt.Errorf("delegate: agent_id is required")
	}
	if req.Message == "" {
		return DelegateResult{}, fmt.Errorf("delegate: message is required")
	}

	mode := req.Mode
	if mode == "" {
		mode = "spawn"
	}
	if mode != "spawn" && mode != "fork" && mode != "acp" {
		return DelegateResult{}, fmt.Errorf("delegate: unsupported mode %q (want spawn|fork|acp)", mode)
	}

	// Resolve the per-child route (identity by default; B4 later).
	opts := ChildOptions{Provider: req.Provider, Model: req.Model, ReasoningEffort: req.ReasoningEffort}
	if resolve := m.routeResolver; resolve != nil {
		resolved, err := resolve(opts, req)
		if err != nil {
			return DelegateResult{AgentID: req.AgentID, Success: false, Error: fmt.Sprintf("route resolution failed: %v", err)}, nil
		}
		opts = resolved
	}

	// Budget: validated + clamped at the spawn boundary (fail-visible,
	// never silently permissive; same posture as the depth cap). The child
	// ctx carries it to the loop's watchdog registration.
	if b := req.Budget; b != nil {
		if b.ToolCallBudget < 0 || b.WallMinutes < 0 {
			return DelegateResult{AgentID: req.AgentID, Success: false,
				Error: "delegate: budget tool_calls/wall_minutes must not be negative"}, nil
		}
		if b.ToolCallBudget > maxDelegateToolBudget || b.StallSeconds > maxDelegateStallSeconds {
			bCopy := *b
			if bCopy.ToolCallBudget > maxDelegateToolBudget {
				bCopy.ToolCallBudget = maxDelegateToolBudget
			}
			if bCopy.StallSeconds > maxDelegateStallSeconds {
				bCopy.StallSeconds = maxDelegateStallSeconds
			}
			req.Budget = &bCopy
		}
	}

	// Validate the spec exists BEFORE any child exists. A nil registry skips
	// the check (unwired/test registries register children without execution).
	var childSpec *AgentSpec
	if m.reg != nil && mode != "acp" {
		spec, ok := m.reg.GetSpec(req.AgentID)
		if !ok {
			return DelegateResult{AgentID: req.AgentID, Success: false, Error: "agent not found: " + req.AgentID}, nil
		}
		childSpec = spec
	}

	// DSH-1 fork-seed gate: a Mode:"fork" request seeds the child from the
	// parent's completed-turn transcript ONLY when the TARGET child agent's
	// own configuration opts in (delegate_context: full). The default child
	// ("task" scope) is treated exactly like any meept agent given a task —
	// the fork request degrades to a fresh brief, with one Info line naming
	// the agent so the degradation is visible. The parent conversation is
	// extracted from the tool-execution context (tools.ContextWithConversation);
	// without it even a full-context child cannot seed (no source to slice).
	parentConv := parentConversationFromCtx(ctx)
	var forkSeedMsgs []llm.ChatMessage
	if mode == "fork" && childWantsForkSeed(childSpec) {
		forkSeedMsgs = m.forkSeed(parentConv)
		if forkSeedMsgs == nil && parentConv != nil && m.forkSeed != nil {
			m.log().Info("delegate fork: parent has no completed turn to seed; child starts fresh",
				"agent_id", req.AgentID)
		}
	} else if mode == "fork" {
		m.log().Info("delegate fork degraded to fresh brief: child agent delegate_context is task (default)",
			"agent_id", req.AgentID)
	}

	// Depth: the child's nesting depth is the CALLER's depth (threaded
	// through the tool-execution context) + 1. An explicit req.Depth (the
	// legacy pin field) may only request a shallower chain, never a deeper
	// one. Beyond the structural ceiling the spawn is REFUSED (never
	// clamped — a silently-narrower chain hides runaway nesting).
	parentDepth := max(delegateDepthFromContext(ctx), req.Depth)
	depth := parentDepth + 1
	if depth > maxDelegateDepth {
		return DelegateResult{AgentID: req.AgentID, Success: false,
			Error: fmt.Sprintf("delegate: max nesting depth %d exceeded (caller depth %d)", maxDelegateDepth, parentDepth),
		}, nil
	}

	childID := id.Generate("delegate-")
	conversationID := id.Generate("delegate-")
	now := time.Now()

	// Canonicalize the parent id BEFORE the child row/descriptor are built:
	// callers may pass the parent's conversation id (conv-*), but the
	// lineage columns must name the parent session row id so GetChildren /
	// GetAncestors joins resolve (session-fidelity C-E1).
	parentSessionID = m.canonicalParentSessionID(parentSessionID)

	// Agent-origin stamp (owner decision 2026-12-08): a spawn/fork child
	// runs in a DEDICATED conversation (delegate-*), so its backing
	// sessions row — minted here when absent — carries OriginAgent and
	// the TUI/GUI agent origin filter (origin_any=["agent"]) returns it.
	// Best-effort, mint-branch only: an existing row keeps its own origin,
	// and a store failure never fails the spawn. acp children run through
	// the persona manager's own session and mint nothing.
	if mode != "acp" && m.ensureChildSessionRow(conversationID, req.AgentID) {
		m.stampChildSessionParent(conversationID, parentSessionID)
	}

	rec := ChildRecord{
		ChildID:         childID,
		AgentID:         req.AgentID,
		ParentSessionID: parentSessionID,
		Mode:            mode,
		Model:           opts.Model,
		Provider:        opts.Provider,
		ReasoningEffort: opts.ReasoningEffort,
		ConversationID:  conversationID,
		State:           ChildStateRunning,
		CreatedAt:       now,
		Depth:           depth,
		Context:         req.Context,
		OutputSchema:    req.OutputSchema,
		Budget:          req.Budget,
	}
	rec.seed = forkSeedMsgs

	// Stamp the child descriptor (B6 hook if set, else the built-in). Either
	// way the fork seed snapshot is captured into the descriptor so cold
	// resume replays the parent-context seed, not just the brief.
	if df := m.descriptorFactory; df != nil {
		rec.Descriptor = df(rec)
		if rec.Descriptor.Version == 0 {
			rec.Descriptor.Version = 1
		}
	} else {
		rec.Descriptor = ChildDescriptor{
			Version:         1,
			Mode:            mode,
			Provider:        opts.Provider,
			AgentProvider:   opts.Provider,
			AgentModel:      opts.Model,
			Reasoning:       opts.ReasoningEffort,
			ParentSessionID: parentSessionID,
			SeedPayload:     req.Message,
			Context:         req.Context,
			OutputSchema:    req.OutputSchema,
			CreatedAt:       now,
		}
	}
	rec.Descriptor.captureSeed(rec.seed)

	m.mu.Lock()
	if m.children == nil {
		m.children = make(map[string]*childEntry)
	}
	// The child ctx DETACHES from the parent turn's cancellation
	// (WithoutCancel keeps the value chain - session ids, taint context -
	// but drops the cancel edge): a delegate child is an async job by
	// contract (spawn returns "running"; settlement arrives later on
	// agent.delegate.result). Inheriting the parent turn's ctx made every
	// settlement impossible by construction - the child died
	// "context cancelled" the moment the parent task completed (observed
	// e2e, inter-agent-coord T1/T2; delegate-seam masked it because its
	// turn-2 assertion reads scripted post-tool text, not the wire).
	// Explicit cancellation still works through e.cancel (Cancel /
	// subagent_interrupt); daemon shutdown terminates children with the
	// process.
	childCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	// The parent's turn-lease renewer must not ride along: the lease ends
	// with the parent turn, while the child outlives it (see
	// withoutTurnLeaseRenewer).
	childCtx = withoutTurnLeaseRenewer(childCtx)
	// Call attribution (session-fidelity C-D1): the child's own turn
	// carries its session row id + agent id, inheriting the parent turn's
	// task/goal scope when one was stamped on ctx.
	parentScope := llm.CallScopeFromContext(ctx)
	childScope := llm.CallScope{
		SessionID: conversationID,
		TaskID:    parentScope.TaskID,
		GoalID:    parentScope.GoalID,
		AgentID:   req.AgentID,
	}
	if childScope.SessionID == "" {
		childScope.SessionID = parentSessionID
	}
	childCtx = llm.WithCallScope(childCtx, childScope)
	// Budget stamp: the child's own turn context carries the spawn
	// request's execution budget so the agent loop arms the per-child
	// stall window + tool-call guard at watchdog registration (and the
	// thinking tier override). nil budget = no stamp = legacy posture.
	childCtx = ContextWithDelegateBudget(childCtx, req.Budget)
	e := &childEntry{rec: rec, settle: make(chan struct{}), cancel: cancel}
	m.children[childID] = e
	m.mu.Unlock()

	// Launch the child ONLY when a registry is wired; unwired/test children
	// remain pending settlement through the test seam / external hooks.
	if m.reg != nil {
		emitTurnStatePublisher(m.publisher, TurnStateEvent{
			AgentID:   req.AgentID,
			ChildID:   childID,
			SessionID: parentSessionID,
			State:     TurnStateRunning,
			Phase:     "spawn",
		})
		go m.runChild(contextWithDelegateDepth(childCtx, depth), req, childID, rec)
	} else {
		go func() {
			<-childCtx.Done()
		}()
	}

	return DelegateResult{AgentID: req.AgentID, ChildID: childID, Status: "running", Success: true}, nil
}

// runChild executes an agent-mode (spawn/fork) child and settles it. acp-mode
// children are routed to runACPChild.
func (m *DelegateManager) runChild(ctx context.Context, req DelegateRequest, childID string, rec ChildRecord) {
	defer func() {
		if r := recover(); r != nil {
			m.settle(childID, ChildStateFailed, "", fmt.Sprintf("delegate child panicked: %v", r))
		}
	}()

	if rec.Mode == "acp" {
		m.runACPChild(ctx, req, childID, rec)
		return
	}
	if m.reg == nil { // unwired registry: leave the child in flight
		return
	}

	spec, ok := m.reg.GetSpec(req.AgentID)
	if !ok {
		m.settle(childID, ChildStateFailed, "", "agent not found: "+req.AgentID)
		return
	}

	// DSH-1: materialize a full-context fork child's seed into its OWN
	// conversation BEFORE the first turn (the loop cache auto-vivifies on
	// RunOnce, so these pre-stamped messages are its history), and prepend
	// a fork preamble to the task brief so the child knows it continues
	// the parent's work. A task-scope child (nil seed) runs the plain
	// brief byte-identically. Best-effort: a nil seedWriter (unwired
	// adapter) leaves the conversation unseeded.
	fullMessage, err := m.childPrompt(rec, req)
	if err != nil {
		m.settle(childID, ChildStateFailed, "", err.Error())
		return
	}
	if len(rec.seed) > 0 {
		if m.seedWriter != nil {
			m.seedWriter(spec.ID, rec.ConversationID, rec.seed)
		}
		fullMessage = forkSeedPreamble(len(rec.seed)) + fullMessage
	}

	resp, err := m.runChildTurn(ctx, rec, fullMessage)
	if err != nil {
		// Typed error in scope: classify the stop reason HERE (a refusal
		// must survive as StopReasonRefusal, not be string-matched later).
		m.settleWithError(childID, ChildStateFailed, "", err.Error(), err)
		return
	}
	m.settle(childID, ChildStateCompleted, resp, "")
}

// runACPChild routes a Mode=="acp" child through the existing *acp.Manager
// (the tested, scrubbed lane) — it never builds a second ACP client.
func (m *DelegateManager) runACPChild(ctx context.Context, req DelegateRequest, childID string, rec ChildRecord) {
	if m.acp == nil {
		m.settle(childID, ChildStateFailed, "", "acp provider not wired")
		return
	}

	sess, err := m.acp.GetOrCreatePersona(ctx, req.AgentID, "", "", acp.PersonaOpts{})
	if err != nil {
		m.settle(childID, ChildStateFailed, "", fmt.Sprintf("acp session start failed: %v", err))
		return
	}

	m.mu.Lock()
	if e, ok := m.children[childID]; ok {
		e.sess = sess
	}
	m.mu.Unlock()

	fullMessage, err := m.childPrompt(rec, req)
	if err != nil {
		m.settle(childID, ChildStateFailed, "", err.Error())
		return
	}

	resp, _, err := sess.Send(ctx, fullMessage)
	if err != nil {
		m.settle(childID, ChildStateFailed, "", fmt.Sprintf("acp session send failed: %v", err))
		return
	}
	m.settle(childID, ChildStateCompleted, resp, "")
}

// forkSeedPreamble returns the fork-mode preamble naming the inherited
// turn count: the child's conversation already carries the parent's
// completed turns (conversation-seeded), so the preamble orients it and
// the task brief follows.
func forkSeedPreamble(turnMsgs int) string {
	return fmt.Sprintf("You are continuing prior work. Your conversation below already carries %d message(s) inherited from the parent's completed turns; treat them as your own history, then perform the NEW task that follows.\n\n", turnMsgs)
}

// childPrompt builds the child's full input message from the request, mirroring
// the legacy delegate_task prompt construction (structured spawn brief +
// optional caller context + optional output-schema directive). In fork mode it
// rides the seed captured ONCE at Spawn (DSH-1 gate: only a full-context
// child carries a non-nil seed; Spawn stashed it on the record so this
// re-render never recomputes from the parent's newer history).
func (m *DelegateManager) childPrompt(rec ChildRecord, req DelegateRequest) (string, error) {
	var fullMessage string
	switch rec.Mode {
	case "fork":
		spawn := BuildSpawnContext(IsolationSharedTranscript, req.Message, nil, nil, rec.seed)
		fullMessage = RenderSpawnContext(spawn)
	default: // spawn
		spawn := BuildSpawnContext(IsolationArtifactOnly, req.Message, nil, nil, nil)
		fullMessage = RenderSpawnContext(spawn)
	}

	if req.Context != "" {
		fullMessage = "Context: " + req.Context + "\n\n" + fullMessage
	}
	if len(req.OutputSchema) > 0 {
		fullMessage = fmt.Sprintf("%s\n\nIMPORTANT: Your response must be valid JSON matching this schema:\n```json\n%s\n```\nRespond with ONLY the JSON, no additional text.",
			fullMessage, string(req.OutputSchema))
	}
	return fullMessage, nil
}

// Children returns a snapshot (copies) of all children registered under a
// parent session, in no particular order.
func (m *DelegateManager) Children(parentSessionID string) []ChildRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ChildRecord, 0, len(m.children))
	for _, e := range m.children {
		if e.rec.ParentSessionID == parentSessionID {
			out = append(out, e.rec)
		}
	}
	return out
}

// AllChildren returns a snapshot (copies) of every registered child across
// ALL parent sessions, in no particular order. Read-only report surface for
// the delegate.status RPC (DSH-9d): the operator queries by session id OR
// agent id, so the manager needs the unfiltered view; callers filter. No
// secret material rides ChildRecord (the seed and the live session do not).
func (m *DelegateManager) AllChildren() []ChildRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ChildRecord, 0, len(m.children))
	for _, e := range m.children {
		out = append(out, e.rec)
	}
	return out
}

// Session returns the live ACP session recorded for an acp-mode child, if
// any. It backs the B3 child-control SendMessage path, which routes an acp
// child's message through its recorded session (never a second client).
func (m *DelegateManager) Session(childID string) (*acp.Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.children[childID]
	if !ok || e.sess == nil {
		return nil, false
	}
	return e.sess, true
}

// Lookup returns a copy of a child record by childID.
func (m *DelegateManager) Lookup(childID string) (ChildRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.children[childID]
	if !ok {
		return ChildRecord{}, false
	}
	return e.rec, true
}

// Join waits (bounded by timeout and ctx) for a child to settle and returns
// its final result. It returns ErrChildNotFound for an unknown child and a
// deadline/ctx error when the wait is exceeded.
func (m *DelegateManager) Join(ctx context.Context, parentSessionID, childID string, timeout time.Duration) (DelegateResult, error) {
	m.mu.RLock()
	e, ok := m.children[childID]
	if !ok || e.rec.ParentSessionID != parentSessionID {
		m.mu.RUnlock()
		return DelegateResult{}, ErrChildNotFound
	}
	settle := e.settle
	m.mu.RUnlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-settle:
		m.mu.RLock()
		rec := e.rec
		m.mu.RUnlock()
		return m.resultFromRecord(rec), nil
	case <-timer.C:
		return DelegateResult{}, ErrJoinTimeout
	case <-ctx.Done():
		return DelegateResult{}, ctx.Err()
	}
}

// Cancel interrupts a running child: it invokes the external cancel hook, the
// per-child run context, and any live ACP session, then marks the record
// interrupted and publishes settlement. The interrupted state is DURABLE: the
// descriptor is persisted with state=interrupted before the settle channel
// closes (C6 — previously Cancel mutated only the in-memory record, so a
// restart lost the interruption and a previously-persisted running row would
// re-execute a cancelled task).
func (m *DelegateManager) Cancel(childID string) error {
	m.mu.Lock()
	e, ok := m.children[childID]
	if !ok {
		m.mu.Unlock()
		return ErrChildNotFound
	}
	var cancel context.CancelFunc
	var sess *acp.Session
	var rec ChildRecord
	cancelled := false
	if !e.settled {
		e.settled = true
		e.rec.State = ChildStateInterrupted
		cancel = e.cancel
		sess = e.sess
		rec = e.rec
		cancelled = true
	}
	hook := m.cancelHook
	m.mu.Unlock()

	// Persist the interruption BEFORE closing the settle channel (same
	// ordering as settle(): a resume observer of the settled child must see
	// the durable interrupted row). Runs on the caller's goroutine but
	// outside the mutex (no I/O under lock — mutexio invariant); best-effort.
	if cancelled {
		m.persistRecord(rec)
		m.publishResult(rec)
		close(e.settle)
	}
	if cancel != nil {
		cancel()
	}
	if sess != nil {
		_ = sess.Cancel() // best-effort; the child's own failure path owns the record
	}
	if hook != nil {
		return hook(childID)
	}
	return nil
}

// SettleForTest is the unit-test seam that settles a child as if its run had
// completed. It is not used by production callers.
func (m *DelegateManager) SettleForTest(childID string, state ChildState, result, errStr string) {
	m.settle(childID, state, result, errStr)
}

// settle finalizes a child's record exactly once: it updates state/result/err
// under the write lock, closes the settle channel, then publishes the bus
// event and runs the persistence hook OUTSIDE the lock (no I/O under mutex).
//
// The typed error is classified HERE (settle time), where it is still in
// scope, and the resulting StopReason is stored on the record — the stored
// Err string is never string-matched (a *llm.RefusalError must survive as
// StopReasonRefusal even after errStr flattens it to text).
func (m *DelegateManager) settle(childID string, state ChildState, result, errStr string) {
	m.settleWithError(childID, state, result, errStr, nil)
}

// settleWithError is settle with the typed child error in scope, so the
// stop-reason classification sees the concrete error type (not its string).
func (m *DelegateManager) settleWithError(childID string, state ChildState, result, errStr string, typedErr error) {
	// Abort-reason lookup BEFORE taking m.mu (two-map-read hygiene, never
	// I/O under lock): a watchdog stall/budget cancel unwinds the loop
	// with a ctx error, and this is where that signal turns into a
	// classified stop reason. Only FAILED children consult it.
	abortReason := ""
	if state == ChildStateFailed && m.abortReader != nil {
		m.mu.RLock()
		e0, known := m.children[childID]
		var cid string
		if known {
			cid = e0.rec.ConversationID
		}
		m.mu.RUnlock()
		if known {
			// Key = the child's conversation id: the loop registers its
			// watchdog worker with stepID == conversationID, and the
			// watchdog records aborts under BOTH its worker key and the
			// step key. The conv id is the exact identity the delegate
			// knows (l.agentID may be canonicalized away from
			// rec.AgentID by the registry alias resolution).
			if r, found := m.abortReader(cid); found {
				abortReason = r
			}
		}
	}
	m.mu.Lock()
	e, ok := m.children[childID]
	if !ok || e.settled {
		m.mu.Unlock()
		return
	}
	e.settled = true
	e.rec.State = state
	e.rec.Result = result
	e.rec.Err = errStr
	e.rec.AbortReason = abortReason
	e.rec.StopReason = classifyStopReason(state, typedErr, abortReason)
	rec := e.rec
	m.mu.Unlock()

	m.publishResult(rec)
	// Turn-state edge for coordination observers (F1): idle (or
	// requires_action when the child needs input, i.e. a refusal) with the
	// classified stop reason. Outside the mutex (mutexio invariant),
	// publisher nil-guarded — unwired managers stay byte-identical.
	turnState := TurnStateIdle
	if rec.StopReason == StopReasonRefusal {
		turnState = TurnStateRequiresAction
	}
	emitTurnStatePublisher(m.publisher, TurnStateEvent{
		AgentID:    rec.AgentID,
		ChildID:    rec.ChildID,
		SessionID:  rec.ParentSessionID,
		State:      turnState,
		StopReason: rec.StopReason,
		Phase:      "settled",
	})
	// Persist BEFORE closing the settle channel: Join returns the moment the
	// channel closes, so a resume path (or a test) observing a settled child
	// must be able to rely on the durable descriptor already being saved.
	// Still outside the mutex (no I/O under lock - mutexio invariant); the
	// cost lands on the child's own goroutine, and persist stays best-effort.
	m.persistRecord(rec)
	close(e.settle)
}

// classifyStopReason maps a settled child state (plus the typed error when
// one is in scope, plus the watchdog abort reason when the stall/budget
// lanes cancelled the child) to the C2 stop-reason table:
//
//	completed, err==""   -> StopReasonEndTurn
//	interrupted          -> StopReasonCancelled
//	failed + watchdog "llm_stalled"/"tool_stalled" -> StopReasonStalled
//	failed + watchdog "budget_exceeded"            -> StopReasonBudget
//	failed + *llm.RefusalError -> StopReasonRefusal
//	failed, otherwise    -> StopReasonError
//	pending/running      -> "" (unsettled, omitted)
func classifyStopReason(state ChildState, typedErr error, abortReason string) StopReason {
	switch state {
	case ChildStateCompleted:
		// completion with a typed error cannot happen (runChild settles
		// Completed only on the success path); treat it as end_turn.
		return StopReasonEndTurn
	case ChildStateInterrupted:
		return StopReasonCancelled
	case ChildStateFailed:
		switch abortReason {
		case "llm_stalled", "tool_stalled":
			return StopReasonStalled
		case "budget_exceeded":
			return StopReasonBudget
		}
		if _, ok := errors.AsType[*llm.RefusalError](typedErr); ok {
			return StopReasonRefusal
		}
		return StopReasonError
	default:
		return ""
	}
}

// resultFromRecord maps a settled record to the C1 DelegateResult shape.
func (m *DelegateManager) resultFromRecord(rec ChildRecord) DelegateResult {
	status := string(rec.State)
	res := DelegateResult{
		AgentID:  rec.AgentID,
		ChildID:  rec.ChildID,
		Status:   status,
		Response: rec.Result,
		Error:    rec.Err,
		// Classify from the state; the settle-time classification (typed
		// error, e.g. refusal) wins when the record carries one.
		StopReason: rec.StopReason,
	}
	if res.StopReason == "" {
		res.StopReason = classifyStopReason(rec.State, nil, rec.AbortReason)
	}
	res.Success = status == string(ChildStateCompleted) && rec.Err == ""
	return res
}

// publishResult emits the agent.delegate.result bus event for a settled child.
func (m *DelegateManager) publishResult(rec ChildRecord) {
	if m.publisher == nil {
		return
	}
	payload := map[string]any{
		"child_id":          rec.ChildID,
		"status":            string(rec.State),
		"agent_id":          rec.AgentID,
		"response":          rec.Result,
		"error":             rec.Err,
		"parent_session_id": rec.ParentSessionID,
	}
	// C2 (inter-agent-coord): the classified stop reason rides the wire
	// alongside status - empty for pending/running, mapped for terminals.
	if rec.StopReason != "" {
		payload["stop_reason"] = string(rec.StopReason)
	}
	m.publisher("agent.delegate.result", payload)
}

// persistRecord runs the B6 persistence hook on completion. Failure is
// best-effort and never fails the child lifecycle (there is no logger on the
// manager to surface the error). When a durable store is wired (SetStore), the
// child's descriptor is persisted there FIRST; the SetPersist hook (if any)
// runs afterwards. A failed persist never fails the completed child turn
// (root AGENTS.md invariants).
func (m *DelegateManager) persistRecord(rec ChildRecord) {
	if m.store != nil {
		if err := m.saveDescriptorToStoreWithSession(rec); err != nil {
			m.log().Debug("delegate: persist child descriptor failed",
				"child_id", rec.ChildID, "error", err)
		}
	}
	if m.persist == nil {
		return
	}
	_ = m.persist(rec)
}

// saveDescriptorToStoreWithSession persists a child's descriptor into the
// durable store WITH the joinable child session id (child_descriptors
// session_id, session-fidelity C-E1). It mirrors saveDescriptorToStore so
// the spawn/settle path owns the lineage stamp without changing descriptor
// semantics; a validation/store error is returned best-effort and never
// fails the child turn.
func (m *DelegateManager) saveDescriptorToStoreWithSession(rec ChildRecord) error {
	if m.store == nil {
		return nil
	}
	d := descriptorFromRecord(rec)
	raw, err := MarshalChildDescriptor(d)
	if err != nil {
		return fmt.Errorf("persist child %s descriptor: %w", rec.ChildID, err)
	}
	return m.store.SaveChildDescriptor(context.Background(), session.ChildDescriptorRecord{
		ChildID:         rec.ChildID,
		ParentSessionID: rec.ParentSessionID,
		SessionID:       rec.ConversationID,
		AgentID:         rec.AgentID,
		State:           string(rec.State),
		DescriptorJSON:  raw,
		CreatedAt:       rec.CreatedAt,
	})
}
