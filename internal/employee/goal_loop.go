// Package employee implements the AI Employee design (see
// docs/superpowers/specs/2026-06-23-ai-employee-design.md).
//
// This file implements Phase 3 of the spec: the GoalLoop state machine.
// The GoalLoop is the per-tier runtime that decides what the employee should
// do next. Three operations form the core cycle:
//
//	ASSESS → PLAN → EXECUTE → REFLECT
//	   ↑                        │
//	   └────────────────────────┘
//
// Tier 1 (reactive) skips PLAN and runs ASSESS → EXECUTE → REFLECT directly.
// Tier 2 (propose) runs the full cycle but pauses for human signoff between
// PLAN and EXECUTE. Tier 3 (autonomous, phase 2) would run the full cycle
// without the signoff gate.
//
// See spec lines 277-323 for the state-machine diagram and tier behaviour.
//
// BLOCKER NOTE: This file references Constitution, AutonomyTier,
// Tier1Reactive/Tier2Propose/Tier3Autonomous, ConstitutionalConstraints,
// EscalationTrigger, and EscalationOn* types defined in constitution.go
// (Phase 1). Those types are also referenced by enforcement.go (Phase 4) and
// enforcement_test.go. Until Phase 1 lands, this file will not compile.
// The shapes used here match spec lines 126-194 and the test fixture in
// enforcement_test.go (testConstitution).
package employee

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/gate"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/runtime"
	"github.com/bhodgens/meept/pkg/id"
)

// DefaultMaxConsecutiveFailures is the spec default for the consecutive-failure
// threshold that triggers goal at_risk/broken marking and employee auto-pause
// (spec lines 588-591).
const DefaultMaxConsecutiveFailures = 3

// goalLoopIDPrefix is the prefix for goal-loop run IDs (used in audit trails).
const goalLoopIDPrefix = "gloop_"

// ---------------------------------------------------------------------------
// G3: Plan ownership and execution authority
// ---------------------------------------------------------------------------

// CanExecutePlan reports whether the employee has authority to execute the
// given plan (G3). The employee may execute when:
//   - planRef.ApproverID is "system" (auto-approved tier-1 plans)
//   - planRef.ApproverID matches one of the employee's escalates_to entries
//   - planRef.ApproverID matches the employee's own ID (self-approved tier-3)
//   - planRef.ApproverID is empty (no approver recorded — backward compat)
func (l *GoalLoop) CanExecutePlan(planRef PlanRef) bool {
	l.mu.Lock()
	c := l.constitution
	l.mu.Unlock()

	if planRef.ApproverID == "" || planRef.ApproverID == "system" {
		return true
	}
	if c == nil {
		return false
	}
	// Check if the approver is the employee itself (tier-3 self-approval).
	if planRef.ApproverID == l.employeeID {
		return true
	}
	// Check if the approver matches one of the escalates_to entries.
	if slices.Contains(c.EscalatesTo, planRef.ApproverID) {
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// G7: Implicit Plan prompt and parser
// ---------------------------------------------------------------------------

// ImplicitPlanPrompt is the template used for tier-1 ASSESS→EXECUTE where the
// LLM's response becomes an implicit single-step plan (spec line 288).
// The placeholders are filled by buildImplicitPlanPrompt.
const ImplicitPlanPrompt = `Given trigger: %s
Current state: %s

You are a tier-1 reactive employee. Propose a single action in the following JSON format:
` + "```json" + `
{"action": "the single action to take", "reasoning": "why this action"}
` + "```" + `

Keep the action concise and specific. If no action is needed, return:
` + "```json" + `
{"action": "", "reasoning": "no action needed"}
` + "```"

// implicitPlanResponse is the JSON schema expected from the implicit plan
// prompt.
type implicitPlanResponse struct {
	Action    string `json:"action"`
	Reasoning string `json:"reasoning"`
}

// parseImplicitPlanResponse parses the LLM's JSON response from the implicit
// plan prompt. Returns the action string and reasoning, or an error if the
// response is unparseable.
func parseImplicitPlanResponse(content string) (action, reasoning string, err error) {
	content = strings.TrimSpace(content)
	// Strip markdown code fences if present.
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var parsed implicitPlanResponse
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return "", "", fmt.Errorf("parse implicit plan response: %w", err)
	}
	return parsed.Action, parsed.Reasoning, nil
}

// buildImplicitPlanPrompt fills the ImplicitPlanPrompt template with the
// trigger description and current state summary.
func buildImplicitPlanPrompt(trigger TriggerEvent, stateSummary string) string {
	triggerDesc := trigger.Source
	if trigger.Topic != "" {
		triggerDesc += "/" + trigger.Topic
	}
	return fmt.Sprintf(ImplicitPlanPrompt, triggerDesc, stateSummary)
}

// ---------------------------------------------------------------------------
// Trigger + candidate types
// ---------------------------------------------------------------------------

// TriggerEvent represents an external stimulus that wakes the GoalLoop. Sources
// are typically "cron", "webhook", "bus", or "manual". Topic is the cron
// schedule, webhook path, or bus topic that fired. Payload is the opaque
// event body (webhook JSON, bus message, etc.).
type TriggerEvent struct {
	Source string `json:"source"`
	Topic  string `json:"topic,omitempty"`
	// TriggerRef is the round's actual trigger identity (bus_event plus
	// topic, cron source, etc.). Execute publishes it when the active
	// goal has no TriggerRef of its own. Empty means the caller did not
	// stamp one — Execute must not invent a label.
	TriggerRef string    `json:"trigger_ref,omitempty"`
	Payload    []byte    `json:"payload,omitempty"`
	FiredAt    time.Time `json:"fired_at"`
}

// CandidatePlan is a potential plan produced by the ASSESS step. The LLM in
// ASSESS proposes one or more candidates; each becomes a Plan via PlanCreator
// (tier 2+) or is executed inline (tier 1).
type CandidatePlan struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Prompt      string `json:"prompt"`
}

// PlanRef is a lightweight handle to a created Plan. It decouples GoalLoop
// from internal/plan.Plan (avoiding a direct import cycle) while carrying the
// fields the loop needs for execution and reflection.
type PlanRef struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Prompt string `json:"prompt,omitempty"`
	// ApproverID records who approved this plan (G3: plan ownership and
	// execution authority). The GoalLoop only executes plans where
	// ApproverID matches the employee's escalates_to OR ApproverID is
	// "system" (for auto-approved tier-1 plans).
	ApproverID string `json:"approver_id,omitempty"`
	// GoalID is the owning goal this plan pursues (C3/C6). Stamped from the
	// loop's active goal at Plan() time; empty when the loop has no active
	// goal (legacy-legal).
	GoalID string `json:"goal_id,omitempty"`
	// ResultTopic is the execution-result bus topic stamped when the round
	// starts. Empty means employee.result. The only other legal value is
	// bot.result. Execute and ApproveAndExecute read this field. They do
	// not read GoalLoop.resultTopic.
	ResultTopic string `json:"result_topic,omitempty"`
	// TurnID is the originating chat.submit turn id (issue #172 turn-stamp
	// gap). ResumeApprovedPlan loads it off the plan row via the Manager's
	// PlanTurnIDLookup seam and carries it here so Execute stamps the
	// running/idle turn-state edges with the ORIGINAL turn id — the
	// correlation a sweep-resumed quick-plan task's terminal relay needs
	// (no live registry edge survives the parked turn's completion). Empty
	// on legacy rows and every non-resume lane: those keep the pre-fix
	// empty-identity edges.
	TurnID string `json:"turn_id,omitempty"`
}

// PlanBrief is the title, description, and persisted candidate prompt of a
// stored plan. Resume paths hand Execute a PlanRef that carries only the id;
// the brief is what the employee actually executes against. internal/employee
// must not import internal/plan, so the daemon supplies this through
// PlanBriefLookup.
type PlanBrief struct {
	Title       string
	Description string
	// Prompt is the candidate goal prompt persisted at plan-creation time
	// (issue #148 resume-prompt-loss). When non-empty a resumed execution
	// carries the EXACT same user message as a same-process approve; empty
	// on legacy rows falls back to the title/description mandate.
	Prompt string
	// ResultTopic is the execution-result bus topic persisted with the plan.
	// Empty means the lookup did not carry the column (or the row predates
	// the stamp). Resume and ApproveAndExecute then fall through to the
	// plan-row getter. A miss uses employee.result and does not invent
	// bot.result.
	ResultTopic string
}

// PlanBriefLookup resolves a plan's title and description by id.
// ok=false means the plan is unknown. A non-nil error is a lookup failure.
// Either case is non-fatal for Execute (generic-mandate fallback).
type PlanBriefLookup func(ctx context.Context, planID string) (PlanBrief, bool, error)

// ---------------------------------------------------------------------------
// Dependency interfaces
// ---------------------------------------------------------------------------

// PlanCreator abstracts plan creation. The concrete implementation wraps
// internal/plan.PlanManager.CreatePlan so this package does not import
// internal/plan directly (cycle risk via internal/config → internal/bus →
// ...). Implementations should translate the parameters into the
// PlanManager.CreatePlan signature.
//
// The context may carry a timeout for approval-expiry semantics (spec line
// 592). If the underlying PlanManager does not yet support approval_timeout,
// implementations should document this as future work.
type PlanCreator interface {
	CreatePlan(ctx context.Context, title, description, projectID, sessionID string) (PlanRef, error)
}

// PlanCreatorWithGoal is the optional atomic goal-linkage half of plan
// creation: implementations persist Plan.GoalID in the SAME write as the plan
// row (the daemon's planCreatorAdapter maps it to PlanManager.
// CreatePlanWithGoal). The GoalLoop prefers it over the create-then-SetPlanGoal
// patch write, which silently dropped the linkage when the second write failed
// (bughunt LOW). Fall back to PlanCreator + PlanGoalSetter when absent.
type PlanCreatorWithGoal interface {
	CreatePlanWithGoal(ctx context.Context, title, description, projectID, sessionID, goalID string) (PlanRef, error)
}

// PlanGoalSetter is the optional second half of the plan-creation contract
// (goal-completion leaf 02, C6): implementations that can persist the goal
// linkage on the created plan row (e.g. the daemon's PlanManager adapter,
// which writes Plan.GoalID through its store) implement it so the GoalLoop
// can stamp Plan.GoalID after CreatePlan returns. The GoalLoop type-asserts
// the planner to this interface and skips the call when the planner cannot
// persist the linkage.
type PlanGoalSetter interface {
	SetPlanGoal(ctx context.Context, planID, goalID string) error
}

// PlanPromptSetter is the optional prompt-persistence seam (issue #148
// resume-prompt-loss): implementations that can store the candidate goal
// prompt on the created plan row (the daemon's PlanManager adapter writes
// Plan.Prompt through internal/plan) let a RESUMED ApproveAndExecute —
// which receives only PlanRef{ID} — rehydrate the exact prompt the live
// approve would have executed. The GoalLoop type-asserts the planner to
// this interface and skips the call when the planner cannot persist the
// prompt (the title/description mandate fallback then applies).
type PlanPromptSetter interface {
	SetPlanPrompt(ctx context.Context, planID, prompt string) error
}

// PlanResultTopicSetter persists the round's result-topic stamp on the
// stored plan. Implementations that cannot store it are skipped: the live
// PlanRef still carries the stamp, and a later load miss uses
// employee.result rather than inventing bot.result.
type PlanResultTopicSetter interface {
	SetPlanResultTopic(ctx context.Context, planID, topic string) error
}

// PlanResultTopicLookup loads the stamp back onto a PlanRef that arrived
// with only an id (Resume, ApproveAndExecute). ok=false means the plan is
// unknown. A non-nil error is a lookup failure. Either case is a load miss.
type PlanResultTopicLookup interface {
	PlanResultTopic(ctx context.Context, planID string) (topic string, ok bool, err error)
}

// PlanTurnIDLookup loads the originating chat.submit turn id (issue #172
// turn-stamp gap) off a plan row for ResumeApprovedPlan. ok=false or a
// non-nil error is a load miss (legacy/pre-seam row) — the resume keeps
// the empty-identity turn edges exactly as before. The concrete adapter
// wraps *plan.PlanManager.GetPlan so this package never imports
// internal/plan (cycle risk).
type PlanTurnIDLookup interface {
	PlanTurnID(ctx context.Context, planID string) (turnID string, ok bool, err error)
}

// Reflector is the LLM chatter used for ASSESS and REFLECT prompts. It is
// satisfied by llm.Chatter; the indirection allows tests to inject a stub.
type Reflector interface {
	Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error)
}

// PauseFunc pauses the employee when called. Injected by the caller (typically
// wired to EmployeeManager.Pause or BotManager.PauseBot). Used by the failure
// counter after N consecutive failures (spec lines 588-591).
type PauseFunc func(employeeID string, reason string) error

// GoalLookup retrieves the active goal for an employee, if any. The GoalLoop
// uses this to attach health updates to the right goal. Returning (nil, nil)
// is valid: the loop runs without a goal (pure tier-1 reactive mode).
type GoalLookup interface {
	ActiveGoal(ctx context.Context, employeeID string) (*Goal, error)
}

// DecideSkip carries the reason a round was short-circuited before doing
// any work (goal-completion finding #3). It is set by decideTier2/
// decideTier3 when the MaxActivePlans cap blocks the round and cleared at
// the start of every Decide. The Manager reads it after Decide to report
// status "skipped" instead of "completed".
type DecideSkip struct {
	// Reason is a stable machine-readable token: DecideSkipMaxActivePlans.
	Reason string
	// ActiveCount and Max are the cap state at skip time (for logs/UX).
	ActiveCount int
	Max         int
}

// DecideSkipMaxActivePlans is the skip reason used when the employee's
// MaxActivePlans cap (pending + executing plans) blocked the round.
const DecideSkipMaxActivePlans = "max_active_plans"

// ---------------------------------------------------------------------------
// GoalLoop
// ---------------------------------------------------------------------------

// GoalLoop is the per-employee runtime that drives the ASSESS → PLAN →
// EXECUTE → REFLECT cycle. One loop per employee, driven by the existing
// scheduler.
//
// All dependencies are injected via the constructor or With* options, making
// the loop fully mock-friendly for table-driven tests.
//
// Concurrency: the loop holds a mutex only over in-memory snapshot fields
// (consecutive failures, last result). All I/O (LLM calls, plan creation,
// bot execution) happens outside the lock per CLAUDE.md mutex-scope rule.
type GoalLoop struct {
	employeeID   string
	constitution *Constitution
	goalStore    *GoalStore
	runner       bot.BotExecutor
	planner      PlanCreator
	auditor      *PostTurnAuditor
	reflector    Reflector
	logger       *slog.Logger

	// bus is the optional MessageBus for execution observability events
	// (employee.result via agent.TopicEmployeeResult and running/idle edges
	// via agent.TopicTurnState). Nil = unwired/no-op. Guarded by mu; set
	// once via SetBus and snapshotted under lock so publishes happen outside
	// the lock (mutexio invariant).
	bus *bus.MessageBus

	// resultTopic is the deprecated per-round loop flag. triggerViaGoalLoop
	// still writes it so a later round resets the marker. Execute does not
	// read it: the publish topic is plan.ResultTopic, stamped when the
	// round's PlanRef is built. Guarded by mu.
	resultTopic string

	// Configurable thresholds.
	maxConsecutiveFailures int

	// retryPolicy bounds per-round retries of executor.ExecuteBot inside
	// Execute (goal_loop_retry.go). Default DefaultRetryPolicy (2 retries,
	// 1s backoff doubling) — the retired bot runner's semantics. Guarded
	// by mu; overridden via WithRetryPolicy (zero value = no retry).
	retryPolicy RetryPolicy

	// External callbacks.
	pauseFn    PauseFunc
	goalLookup GoalLookup
	// planBriefLookup fills an empty PlanRef.Prompt from the stored plan's
	// title and description. Nil means Execute keeps the generic mandate,
	// byte-identical to the pre-brief path. Set once via SetPlanBriefLookup;
	// snapshotted under mu and called outside the lock (store I/O).
	planBriefLookup PlanBriefLookup
	statusFn        func() string // returns "running"|"paused"|"error"|"" (empty=unknown)

	// emitMetricFn is the telemetry callback injected by the Manager
	// (same pattern as pauseFn). When non-nil, Reflect emits the
	// employee.goal.health gauge (spec line 673) tagged by goal_id and
	// employee_id. Nil means telemetry is disabled — the loop runs fine
	// without it.
	emitMetricFn EmitMetricFunc

	// G1: recovery threshold — consecutive successes required for
	// broken→at_risk→healthy transitions.
	consecutiveSuccessesForRecovery int

	// escalationGate, when non-nil, routes tier-3 candidates to plan
	// signoff instead of immediate execution (leaf 01 of the tier-3
	// autonomous GoalLoop plan). Nil default = pure autonomy.
	escalationGate EscalationGate

	// parker, when non-nil, parks the episode on provider waits
	// (tree 03 leaf 03, D9) and re-dispatches it on resume. Nil means
	// parking is disabled and reflector errors keep their legacy
	// failure behaviour. Set once via WithEpisodeParker at wiring time;
	// read-only afterwards (no mutex handoff on the hot path).
	parker *EpisodeParker

	// auditStore, when non-nil, receives an AuditFinding record whenever
	// decideTier3 escalates a candidate to plan signoff (leaf 03).
	auditStore *AuditStore

	// chainStore, when set, receives one auditlog gate_result record after
	// every completed quality-gate run (tamper-evident-audit-log leaf 02).
	// Emit failures are logged and swallowed; the gate flow is never gated
	// on the chain. Set once via SetChainStore at wiring time.
	chainStore ChainEmitter

	// Quality-gate wiring (leaf 08: quality-gated autonomy). gateBackend
	// is the ExecutionBackend used to run gate commands and hash the
	// workspace (nil falls back to a local backend inside RunGate);
	// gateWorkdir is the employee's project directory; gateState carries
	// the cross-round skip-on-unchanged memory.
	gateBackend runtime.ExecutionBackend
	gateWorkdir string
	// gateCfg is the loop-level quality-gate config (SetGateConfig).
	// Nil/empty Command = no loop-level gate. Per-goal Goal.Gate wins
	// when both are set. defaultGate is employees.defaults.gate.
	gateCfg     *GateConfig
	defaultGate *GateConfig
	gateEnabled bool // global kill switch; default true so tests keep working

	// Human-approval goal gate wiring (audit HITL-1). goalGatePark wraps
	// agent.GateParker.ParkGate (GateKind "goal") — injected via
	// SetGoalGateParker at daemon wiring time; nil = approval gates degrade
	// to at_risk (never a silent completion). approvalGatePassedGoal is the
	// transient re-entry marker (goal id) set by ResumeGoalGateApproval so
	// the re-run of Reflect treats the approval gate as satisfied; guarded
	// by mu, always cleared at resume end.
	goalGatePark           goalGateParkFn
	approvalGatePassedGoal string

	// Mutable state (guarded by mu).
	mu                   sync.Mutex
	consecutiveFailures  int
	consecutiveSuccesses int // G1: tracks consecutive successful turns for recovery
	lastResult           *bot.BotExecutionResult
	lastAssessmentTime   time.Time
	// lastGateState / lastGateFailedOutput carry the quality-gate memory
	// across rounds (leaf 08). Empty LastFailedOutput means the gate (if
	// any) is not in a failed state. Guarded by mu.
	lastGateState        GateState
	lastGateFailedOutput string

	// roundTriggerRef is the trigger that started the current round
	// (TriggerEvent.TriggerRef, set by Decide). Execute publishes it when
	// the active goal has no TriggerRef. Empty = direct Execute with no
	// round trigger; the result omits trigger_ref. Guarded by mu.
	roundTriggerRef string

	// spendRecorder writes a round's token/cent cost onto the bot state
	// row the daily budget reads. Nil = unwired (tests that never set a
	// budget checker). Guarded by mu; called outside the lock.
	spendRecorder func(tokens, cents int)

	// lastDecideSkip carries the skip signal from the most recent Decide
	// round (goal-completion finding #3): non-nil when the round was
	// short-circuited before doing work (e.g. MaxActivePlans cap). Cleared
	// at the start of every round. Guarded by mu.
	lastDecideSkip *DecideSkip

	// Speak routing (leaf 11: harness-routed speak). speakRouter delivers
	// the round's final output as a SpeakNotify on employee.notify when
	// the round produced non-empty text; speakSessionID/speakConversationID
	// identify the (usually synthetic) goal-round conversation in the
	// payload. speakNotifiedRound carries the "already notified this round"
	// dedup memory so a tool notify and the final text yield ONE notify.
	// speakRouter defaults to a nil-safe no-op router, so a loop without
	// injected wiring is nil-safe (log + skip, never panic).
	speakRouter         *agent.SpeakRouter
	speakSessionID      string
	speakConversationID string
	speakNotifiedRound  bool

	// promptMask carries the session-scoped PII mask lane over the
	// reflector-bound sends (bughunt C20: Assess / Reflect carry the
	// constitution + raw execution results to the model unmasked — the
	// main chat turn's mask lane never reached these employee-side sends).
	// Nil (unwired / feature off) = byte-identical passthrough. Set once
	// via SetPiiPromptMaskHook at wiring time; read-only afterwards.
	promptMask PromptMaskHook

	// Steer-of-episode state (leaf 04, contract C5). pendingSteer holds
	// steer TriggerEvents queued by Steer while no Decide re-entry has
	// consumed them yet; lastDrainedSteer is the most recent drain (test +
	// observability seam). Guarded by steerMu (NOT mu: the drain sites run
	// under the manager's invoke mutex, and mu is held across in-round
	// snapshot reads — a second lock would risk ordering violations).
	steerMu          sync.Mutex
	pendingSteer     []TriggerEvent
	lastDrainedSteer *TriggerEvent
}

// SetBus wires the MessageBus used for execution observability events
// (employee.result plus running/idle turn-state edges). It is nil-safe:
// a nil bus is a legal value meaning "publish nowhere" and downgrades all
// emissions to no-ops. Guarded by mu; the bus pointer is snapshotted under
// lock at publish time so no I/O happens while the lock is held.
func (l *GoalLoop) SetBus(b *bus.MessageBus) {
	l.mu.Lock()
	l.bus = b
	l.mu.Unlock()
}

// SetResultTopic writes the deprecated per-round loop flag. Execute does
// not read it. The publish topic is plan.ResultTopic, stamped when the
// round's PlanRef is built. Kept so existing callers and the per-round
// flag test can still reset the marker. Nil-safe on a nil loop.
func (l *GoalLoop) SetResultTopic(topic string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.resultTopic = topic
	l.mu.Unlock()
}

// SetSpendRecorder installs the completion-path writer for a round's
// token and cent cost. Nil is ignored (typed-nil guard) so an unwired
// loop keeps the previous recorder. The callback must not re-enter the
// loop (it persists bot state).
func (l *GoalLoop) SetSpendRecorder(fn func(tokens, cents int)) {
	if l == nil || fn == nil {
		return
	}
	l.mu.Lock()
	l.spendRecorder = fn
	l.mu.Unlock()
}

// EmitMetricFunc is the callback signature for emitting telemetry from the
// GoalLoop. It mirrors Manager.emitMetric so the loop can delegate without
// holding a direct Manager reference.
type EmitMetricFunc func(name string, value float64, tags map[string]string)

// EscalationGate reports whether a candidate must be routed to plan signoff
// instead of immediate execution. Returns (true, triggerReason) to escalate
// (tier-3 → tier-2 pending-plan path); (false, "") for immediate autonomous
// execution. The reason is carried into the escalation audit record.
type EscalationGate func(c *Constitution, candidate CandidatePlan) (bool, string)

// WithEscalationGate injects the escalation gate used by decideTier3. Nil is
// ignored (typed-nil guard): a loop with no gate runs in full autonomy mode
// and never escalates. Leaf 02 of the tier-3 plan populates this.
func (l *GoalLoop) WithEscalationGate(g EscalationGate) *GoalLoop {
	if g != nil {
		l.mu.Lock()
		l.escalationGate = g
		l.mu.Unlock()
	}
	return l
}

// escalationGateSnapshot returns the configured gate under lock (nil = no
// escalation, pure autonomy).
func (l *GoalLoop) escalationGateSnapshot() EscalationGate {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.escalationGate
}

// WithAuditStore injects the AuditStore used to persist an audit finding
// when decideTier3 escalates a candidate to plan signoff. Nil is ignored
// (typed-nil guard per CLAUDE.md). Leaf 03 of the tier-3 plan.
func (l *GoalLoop) WithAuditStore(s *AuditStore) *GoalLoop {
	if s != nil {
		l.mu.Lock()
		l.auditStore = s
		l.mu.Unlock()
	}
	return l
}

// WithGateBackend injects the ExecutionBackend used to run the quality-gate
// command and compute the workspace hash (leaf 08). Nil is ignored; RunGate
// then falls back to a local backend. The backend should honor require_sandbox
// from the runtime config when the caller resolves it.
func (l *GoalLoop) WithGateBackend(b runtime.ExecutionBackend) *GoalLoop {
	if b != nil {
		l.gateBackend = b
	}
	return l
}

// WithGateWorkdir sets the workspace directory the quality gate runs in and
// hashes (typically the employee's project directory). Empty means no
// workspace — a configured gate cannot run without one.
func (l *GoalLoop) WithGateWorkdir(dir string) *GoalLoop {
	if dir != "" {
		l.gateWorkdir = dir
	}
	return l
}

// GateFeedbackBlock returns the failed-gate output block appended to the next
// PLAN/ASSESS prompt as feedback, or "" when there is no pending failure.
func (l *GoalLoop) GateFeedbackBlock() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastGateFailedOutput == "" {
		return ""
	}
	return "\n# quality gate feedback\n\nThe previous round's completion check FAILED. " +
		"Address this before claiming success:\n\n```\n" +
		l.lastGateFailedOutput + "\n```\n"
}

// NewGoalLoop constructs a GoalLoop for the given employee. The constitution
// may be nil during pre-wiring; Decide will return an error until one is set.
// The goalStore may be nil for pure reactive (tier-1) employees that do not
// track goals. The logger defaults to slog.Default() if nil.
func NewGoalLoop(employeeID string, c *Constitution, store *GoalStore, logger *slog.Logger) *GoalLoop {
	if logger == nil {
		logger = slog.Default()
	}
	return &GoalLoop{
		employeeID:                      employeeID,
		constitution:                    c,
		goalStore:                       store,
		logger:                          logger.With("component", "goal-loop", "employee_id", employeeID),
		maxConsecutiveFailures:          DefaultMaxConsecutiveFailures,
		retryPolicy:                     DefaultRetryPolicy,
		consecutiveSuccessesForRecovery: DefaultConsecutiveSuccessesForRecovery,
		gateEnabled:                     true,
	}
}

// WithRetryPolicy overrides the per-round executor retry policy used by
// Execute (goal_loop_retry.go). Default is DefaultRetryPolicy (2 retries,
// 1s exponential backoff) — the retired bot runner's semantics. A
// zero-value policy (MaxRetries=0) disables retry: every ExecuteBot failure
// feeds ConsecutiveFailures after a single attempt (opt-out lever for tests
// and latency-sensitive deployments).
func (l *GoalLoop) WithRetryPolicy(p RetryPolicy) *GoalLoop {
	l.mu.Lock()
	l.retryPolicy = p
	l.mu.Unlock()
	return l
}

// WithExecutor injects the BotExecutor used by Execute. Required for the loop
// to run; Decide returns an error if the executor is unset.
func (l *GoalLoop) WithExecutor(r bot.BotExecutor) *GoalLoop {
	if r != nil {
		l.runner = r
	}
	return l
}

// WithPlanner injects the PlanCreator used by Plan. Required for tier 2+
// employees.
func (l *GoalLoop) WithPlanner(p PlanCreator) *GoalLoop {
	if p != nil {
		l.planner = p
	}
	return l
}

// WithAuditor injects the PostTurnAuditor used by Reflect. Optional; if unset,
// Reflect skips the post-turn audit checkpoint.
func (l *GoalLoop) WithAuditor(a *PostTurnAuditor) *GoalLoop {
	if a != nil {
		l.auditor = a
	}
	return l
}

// WithReflector injects the LLM chatter used for ASSESS and REFLECT prompts.
// Required for ASSESS to invoke the LLM.
func (l *GoalLoop) WithReflector(r Reflector) *GoalLoop {
	if r != nil {
		l.reflector = r
	}
	return l
}

// WithSpeakRouter wires the harness speak router (leaf 11). Typed-nil guard:
// a nil router is ignored, leaving the loop's default nil-safe no-op router
// in place (notify sites log + skip, never panic).
func (l *GoalLoop) WithSpeakRouter(router *agent.SpeakRouter) *GoalLoop {
	if router != nil {
		l.mu.Lock()
		l.speakRouter = router
		l.mu.Unlock()
	}
	return l
}

// SetSpeakContext binds the goal-round conversation identity carried in the
// employee.notify payload. Called by the Manager when a goal round starts;
// also clears the per-round notify dedup flag.
func (l *GoalLoop) SetSpeakContext(sessionID, conversationID string) {
	l.mu.Lock()
	l.speakSessionID = sessionID
	l.speakConversationID = conversationID
	l.speakNotifiedRound = false
	l.mu.Unlock()
}

// notifySpeakRound delivers the round's final output as a SpeakNotify
// (leaf 11). Best-effort and nil-safe:
//
//   - no router / no speaker → debug log + skip (never panic)
//   - empty text → no-op (a round with nothing to say must not notify)
//   - already notified this round → skip (tool notify + final text = ONE
//     notify per round; the flag is reset by SetSpeakContext / BeginRound)
func (l *GoalLoop) notifySpeakRound(ctx context.Context, text string) {
	l.mu.Lock()
	router := l.speakRouter
	sessionID := l.speakSessionID
	convID := l.speakConversationID
	already := l.speakNotifiedRound
	l.mu.Unlock()

	logger := l.logger
	if logger == nil {
		logger = slog.Default()
	}
	if router == nil {
		logger.Debug("goal loop notify skipped: no speak router")
		return
	}
	if strings.TrimSpace(text) == "" {
		logger.Debug("goal loop notify skipped: empty final text")
		return
	}
	if already {
		logger.Debug("goal loop notify skipped: already notified this round")
		return
	}
	if err := router.Deliver(ctx, agent.SpeakNotify, text, sessionID, convID); err != nil {
		logger.Warn("goal loop notify delivery failed (non-fatal)", "error", err)
		return
	}
	l.mu.Lock()
	l.speakNotifiedRound = true
	l.mu.Unlock()
}

// WithGoalLookup injects a goal-lookup strategy. Optional; if unset, the loop
// queries goalStore directly (if non-nil).
func (l *GoalLoop) WithGoalLookup(gl GoalLookup) *GoalLoop {
	if gl != nil {
		l.goalLookup = gl
	}
	return l
}

// WithMaxConsecutiveFailures overrides the default failure threshold (spec
// default: 3). Setting to 0 disables auto-pause on consecutive failures.
func (l *GoalLoop) WithMaxConsecutiveFailures(n int) *GoalLoop {
	if n > 0 {
		l.maxConsecutiveFailures = n
	}
	return l
}

// WithConsecutiveSuccessesForRecovery overrides the default recovery threshold
// (G1: spec default 3 consecutive successes for broken→at_risk→healthy).
func (l *GoalLoop) WithConsecutiveSuccessesForRecovery(n int) *GoalLoop {
	if n > 0 {
		l.consecutiveSuccessesForRecovery = n
	}
	return l
}

// WithPauseFunc injects the auto-pause callback used when the consecutive
// failure counter reaches the threshold. Optional; if unset, the counter
// increments but no pause action is taken (the goal is still marked broken).
func (l *GoalLoop) WithPauseFunc(fn PauseFunc) *GoalLoop {
	if fn != nil {
		l.pauseFn = fn
	}
	return l
}

// SetStatusFunc wires the status-checking callback used by Reflect to detect
// operator pauses mid-flight (spec line 615). The callback must return the
// employee's current status string ("running", "paused", "error", or "" for
// unknown). Nil is ignored (typed-nil guard per CLAUDE.md).
func (l *GoalLoop) SetStatusFunc(fn func() string) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	l.statusFn = fn
	l.mu.Unlock()
}

// SetEmitMetricFunc wires the telemetry callback used by Reflect to emit
// employee.goal.health (spec line 673). Nil is ignored (typed-nil guard per
// CLAUDE.md). The callback is invoked outside the loop's mutex.
func (l *GoalLoop) SetEmitMetricFunc(fn EmitMetricFunc) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	l.emitMetricFn = fn
	l.mu.Unlock()
}

// SetPlanBriefLookup wires the optional plan title/description lookup used
// when Execute is handed a PlanRef with an empty Prompt (resume paths pass
// only the plan id). Nil is ignored (setter nil-guard): an unwired loop keeps
// today's "[plan %s] execute per your mandate" fallback, byte-identical.
func (l *GoalLoop) SetPlanBriefLookup(fn PlanBriefLookup) {
	if l == nil || fn == nil {
		return
	}
	l.mu.Lock()
	l.planBriefLookup = fn
	l.mu.Unlock()
}

// SetConstitution atomically replaces the constitution. Safe to call
// concurrently with Decide; the next Assess/Plan/Execute/Reflect invocation
// will pick up the new constitution. Nil-safe on the receiver (typed-nil
// guard per CLAUDE.md).
func (l *GoalLoop) SetConstitution(c *Constitution) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.constitution = c
	l.mu.Unlock()
}

// Constitution returns the loop's currently installed constitution under
// the loop mutex. Used by the amend-delivery path's tests (issue #227
// part 1) and by any caller that needs to assert what a live loop will
// enforce on its next round.
func (l *GoalLoop) Constitution() *Constitution {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.constitution
}

// ---------------------------------------------------------------------------
// State machine: Assess / Plan / Execute / Reflect
// ---------------------------------------------------------------------------

// assessSystemPrompt is the system message for the ASSESS LLM call. It
// instructs the model to evaluate the current state and propose actions.
//
// Direct-instruction rule (live smoke defect 2026-10-25): the employee
// reflector is a small model (models.json5 small_model slot). Before this
// rule the prompt's only affirmative example was placeholder text while BOTH
// closing instructions ("If no action is needed..." / the task-footer
// "If no action is warranted...") invited an empty array, so a sampler
// trigger carrying {"instruction":"immediately execute: ..."} came back with
// {"candidates":[]} and tier-1 Decide silently no-op'd. The MUST-rule below
// is counterweighted against the empty-array invitation; the example carries
// real values so the "emit one candidate" branch has a concrete template
// (few-shot adherence matters at 1.2B scale).
const assessSystemPrompt = `You are the assessment module of an AI employee. Given the trigger event and your constitution, decide what actions (if any) should be taken.

Respond with ONLY a JSON object, no other text:
{
  "candidates": [
    {"title": "Report repo files", "description": "the trigger asked for this", "prompt": "list the files at the repo root and report them"}
  ]
}

Rules:
1. If the trigger payload contains a direct instruction for you to do or execute something, you MUST return exactly one candidate whose prompt is that instruction. Never return an empty candidates array for a direct instruction.
2. Only if the trigger asks for nothing actionable may you return {"candidates": []}.`

// reflectSystemPrompt is the system message for the REFLECT LLM call. It
// instructs the model to evaluate the execution outcome and update goal
// health.
const reflectSystemPrompt = `You are the reflection module of an AI employee. Given the execution outcome and your goal, assess whether the mandate is being met.

Respond as JSON:
{
  "health": "healthy" | "at_risk" | "broken",
  "reasoning": "..."
}`

// Assess is the first step of the GoalLoop cycle. It reads the current state,
// invokes the LLM with the trigger context, and returns one or more candidate
// plans representing what the employee should do (spec lines 287-296).
//
// For tier-1 employees, the LLM's response becomes an implicit single-step
// plan. For tier-2+, each candidate becomes a Plan via PlanCreator.
//
// ASSESS JSON parse failure (spec line 590): if the LLM produces invalid
// JSON, Assess falls back to tier-1 behaviour — wraps the raw output as a
// single candidate with the LLM text as the prompt, logs a warning finding,
// and returns successfully. The loop never crashes on a hallucinated schema.
func (l *GoalLoop) Assess(ctx context.Context, trigger TriggerEvent) ([]CandidatePlan, error) {
	l.mu.Lock()
	constitution := l.constitution
	reflector := l.reflector
	logger := l.logger
	l.mu.Unlock()

	if reflector == nil {
		return nil, errors.New("assess: no reflector (LLM) configured")
	}
	if constitution == nil {
		return nil, errors.New("assess: no constitution configured")
	}

	// Build the ASSESS prompt: constitution context + trigger payload.
	// C20: the trigger payload (steering text, user-derived content) and
	// constitution render into the prompt — mask through the wired PII
	// lane before the send (nil hook = byte-identical).
	userMsg := buildAssessUserPrompt(constitution, trigger)
	l.mu.Lock()
	maskHook := l.promptMask
	maskScope := l.speakSessionID
	l.mu.Unlock()
	userMsg = maskPromptText(maskHook, userMsg, maskScope)
	messages := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: assessSystemPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	messages = maskPromptMessages(maskHook, messages, maskScope)

	resp, err := reflector.Chat(ctx, messages, llm.WithTemperature(0.2), llm.WithMaxTokens(2048))
	if err != nil {
		// Tree 03 leaf 03 (D9): a provider wait parks the episode for
		// scheduled resume instead of failing it. The phase encodes the
		// tier so the resume re-enters the right decide path (tier-1/3
		// re-run assess+execute+reflect; tier-2 re-dispatches Assess).
		// Give-up (beyond the BackoffPlan horizon) propagates the
		// ORIGINAL error unchanged.
		phase := "assess"
		switch constitution.AutonomyTier {
		case Tier1Reactive:
			phase = "tier1"
		case Tier3Autonomous:
			phase = "tier3"
		}
		if parked, _ := l.maybeParkProviderWait(err, goalTurnPayload{
			Phase:   phase,
			Trigger: &trigger,
		}); parked {
			return nil, nil
		}
		return nil, fmt.Errorf("assess LLM call failed: %w", err)
	}
	l.recordSpend(responseTokens(resp), 0)

	candidates, parseErr := parseAssessResponse(resp.Content)
	if parseErr != nil {
		// Spec line 590: fall back to tier-1 behaviour — wrap the raw LLM
		// output as a single candidate and log a warning.
		logger.Warn("assess: LLM returned unparseable JSON, falling back to tier-1 behaviour",
			"error", parseErr,
			"raw_length", len(resp.Content))
		candidates = []CandidatePlan{{
			Title:       "reactive response (assess fallback)",
			Description: fmt.Sprintf("LLM produced unparseable assessment: %v", parseErr),
			Prompt:      resp.Content,
		}}
	}

	logger.Debug("assess complete",
		"candidates", len(candidates),
		"trigger_source", trigger.Source,
		"trigger_topic", trigger.Topic)
	return candidates, nil
}

// Plan creates a pending plan from a candidate via the PlanCreator. The plan
// enters PendingApproval state and routes to the employee's escalates_to for
// signoff (tier 2+ only). Returns the PlanRef on success.
//
// Callers without a trigger stamp employee.result. A bus_event round goes
// through planWithResultTopic so the stamp is copied at construction, not
// read off the loop flag later.
func (l *GoalLoop) Plan(ctx context.Context, candidate CandidatePlan) (PlanRef, error) {
	return l.planWithResultTopic(ctx, candidate, resultTopicForTrigger(""))
}

// planWithResultTopic is Plan with the round's result topic copied onto the
// PlanRef at construction and persisted when the planner can store it.
func (l *GoalLoop) planWithResultTopic(ctx context.Context, candidate CandidatePlan, topic string) (PlanRef, error) {
	l.mu.Lock()
	planner := l.planner
	logger := l.logger
	l.mu.Unlock()

	if planner == nil {
		return PlanRef{}, errors.New("plan: no PlanCreator configured (tier 2+ requires planner)")
	}

	// Build a session/project identifier for plan tracking. The GoalLoop does
	// not own a project context; we use the employee ID as a logical grouping.
	projectID := l.employeeID
	sessionID := id.Generate(goalLoopIDPrefix)

	// C6: the created plan traces to the loop's active goal, if any. The
	// lookup failure is non-fatal — a plan without goal linkage still
	// executes (empty GoalID is legacy-legal per C3).
	goal, goalErr := l.lookupActiveGoal(ctx)
	if goalErr != nil {
		logger.Debug("plan: goal lookup failed; creating plan without goal_id",
			"error", goalErr)
		goal = nil
	}

	// Atomic goal linkage first (bughunt LOW): CreatePlanWithGoal persists the
	// goal id in the same INSERT as the plan row, so a crash or store error
	// cannot leave a plan whose goal_id silently never landed.
	var ref PlanRef
	var err error
	if goal != nil {
		if withGoal, ok := planner.(PlanCreatorWithGoal); ok {
			ref, err = withGoal.CreatePlanWithGoal(ctx, candidate.Title, candidate.Description, projectID, sessionID, goal.ID)
		} else {
			ref, err = planner.CreatePlan(ctx, candidate.Title, candidate.Description, projectID, sessionID)
		}
	} else {
		ref, err = planner.CreatePlan(ctx, candidate.Title, candidate.Description, projectID, sessionID)
	}
	if err != nil {
		return PlanRef{}, fmt.Errorf("create plan: %w", err)
	}

	// Legacy patch path: only when the planner cannot link atomically.
	// Persist failure is now an ERROR log (previously Warn); the in-memory ref
	// still carries the linkage for this episode.
	if goal != nil {
		ref.GoalID = goal.ID
		if _, atomic := planner.(PlanCreatorWithGoal); !atomic {
			if setter, ok := planner.(PlanGoalSetter); ok {
				if setErr := setter.SetPlanGoal(ctx, ref.ID, goal.ID); setErr != nil {
					logger.Error("plan: failed to persist goal_id on plan row",
						"plan_id", ref.ID, "goal_id", goal.ID, "error", setErr)
				}
			}
		}
	}

	// Thread the candidate's prompt through the PlanRef so Execute can use it
	// as the user message to the BotExecutor.
	if candidate.Prompt != "" {
		ref.Prompt = candidate.Prompt
	} else {
		// Fall back to the title as a synthetic prompt if the candidate has no
		// explicit prompt field.
		ref.Prompt = candidate.Title
	}

	// Persist the prompt onto the plan row when the planner supports it
	// (issue #148): a resume that reaches ApproveAndExecute with only
	// PlanRef{ID} rehydrates this exact prompt through the brief lookup,
	// so the candidate's instruction survives approval routing that leaves
	// the process (or parks across a provider wait). Failure is a logged
	// non-fatal — the live approve still carries ref.Prompt in memory, and
	// the resume falls back to the title/description mandate.
	if setter, ok := planner.(PlanPromptSetter); ok && ref.Prompt != "" {
		if setErr := setter.SetPlanPrompt(ctx, ref.ID, ref.Prompt); setErr != nil {
			logger.Warn("plan: failed to persist candidate prompt on plan row",
				"plan_id", ref.ID, "error", setErr)
		}
	}

	// Stamp at construction, then persist if a store exists. The value is
	// the trigger's topic, not a later read of the loop flag.
	normalized, legal := normalizeResultTopic(topic)
	if !legal {
		warnIllegalResultTopic(logger, ref.ID, topic)
	}
	ref.ResultTopic = normalized
	persistResultTopic(ctx, planner, logger, ref.ID, ref.ResultTopic)

	logger.Info("plan created",
		"plan_id", ref.ID,
		"plan_state", ref.State,
		"title", candidate.Title)
	return ref, nil
}

// approvedPlanMandate is the user message when a resumed plan has no Prompt
// but the store still has its title and description. Stable so tests can
// assert substrings (plan id, title, description, both labels).
const approvedPlanMandate = "Approved plan %s\nTitle: %s\nDescription: %s\nExecute this approved plan. The title and description above are the mandate."

// userMessageForEmptyPrompt is the fallback when PlanRef.Prompt is empty.
// A nil lookup is today's generic mandate, byte-identical. A lookup hit
// carrying a persisted prompt (issue #148: the candidate prompt stored at
// plan-creation time) rehydrates the EXACT user message a same-process
// approve would have executed with. A hit without a prompt includes the
// plan id, title, and description (empty fields still keep their labels).
// A miss or error is logged and falls back to the generic mandate; Execute
// never fails because the brief could not be read.
func userMessageForEmptyPrompt(ctx context.Context, planID string, lookup PlanBriefLookup, logger *slog.Logger) string {
	generic := fmt.Sprintf("[plan %s] execute per your mandate", planID)
	if lookup == nil {
		return generic
	}
	brief, ok, err := lookup(ctx, planID)
	if err != nil || !ok {
		if logger != nil {
			logger.Warn("execute: plan brief unavailable; using generic mandate",
				"plan_id", planID, "found", ok, "error", err)
		}
		return generic
	}
	// Persisted candidate prompt wins: the resumed execution carries the
	// same prompt the live approve would have run (#148).
	if brief.Prompt != "" {
		return brief.Prompt
	}
	return fmt.Sprintf(approvedPlanMandate, planID, brief.Title, brief.Description)
}

// Execute runs the BotExecutor with the plan's prompt. For tier-1, the prompt
// comes directly from the ASSESS candidate. For tier-2+, the prompt is the
// approved plan's instruction.
//
// G3: Execute checks that the employee has authority to execute the plan
// via CanExecutePlan. If the approver does not match, execution is refused.
//
// The runner.BuildSystemPrompt path is not used here; the GoalLoop constructs
// the system prompt from the constitution via SynthesizedPrompt so that
// constraints and charter are injected.
func (l *GoalLoop) Execute(ctx context.Context, plan PlanRef) (*bot.BotExecutionResult, error) {
	l.mu.Lock()
	runner := l.runner
	constitution := l.constitution
	logger := l.logger
	briefLookup := l.planBriefLookup
	busRef := l.bus
	roundTriggerRef := l.roundTriggerRef
	l.mu.Unlock()

	// Publish on the plan stamp. Empty means employee.result. The only
	// other legal value is bot.result. Do not read l.resultTopic — a
	// later SetResultTopic must not retarget a round that already started.
	resultTopic, legalTopic := normalizeResultTopic(plan.ResultTopic)
	if !legalTopic {
		warnIllegalResultTopic(logger, plan.ID, plan.ResultTopic)
	}
	isBot := resultTopic == agent.TopicBotResult.Name
	resultSource := "employee"
	turnSource := "employee"
	if isBot {
		resultSource = "bot"
		turnSource = "bot"
	}

	// Validate before emitting "running": a round that cannot execute
	// must not leave observers stuck in the running state (issue-140
	// observability contract: every running edge needs a matching idle).
	if runner == nil {
		return nil, errors.New("execute: no BotExecutor configured")
	}

	// G3: Plan ownership check.
	if !l.CanExecutePlan(plan) {
		return nil, fmt.Errorf("execute: plan %s has approver %q; employee %q is not authorized to execute",
			plan.ID, plan.ApproverID, l.employeeID)
	}

	// Execution observability (branch 02): publish a running edge once the
	// round is actually executable; the success/failure block below always
	// publishes the matching result + idle edge. All publishes use a
	// snapshotted bus OUTSIDE the lock; a nil bus makes every emission a
	// no-op, so unwired loops stay byte-identical. The TurnID is the plan
	// row's originating chat.submit turn id (issue #172 turn-stamp gap):
	// the chat handler's terminal relay correlates the sweep-resumed
	// quick-plan task back to the ORIGINAL parked turn through the id on
	// this edge. Empty on legacy rows/non-resume lanes — pre-fix bytes.
	if busRef != nil {
		bus.PublishT(busRef, agent.TopicTurnState, turnSource, agent.TurnStateEvent{
			AgentID:   l.employeeID,
			State:     agent.TurnStateRunning,
			TurnID:    plan.TurnID,
			Timestamp: time.Now().UTC(),
		})
	}

	systemPrompt := SynthesizedPrompt(constitution, "")
	// Use the plan's prompt as the user message if available. An empty prompt
	// (resume paths pass only the plan id) is filled from the stored title
	// and description when a lookup is wired; otherwise the generic mandate
	// is byte-identical to the pre-brief fallback.
	userMessage := plan.Prompt
	if userMessage == "" {
		userMessage = userMessageForEmptyPrompt(ctx, plan.ID, briefLookup, logger)
	}

	start := time.Now()
	// Bounded per-round retry with exponential backoff around the executor
	// call (usability remediation C, matching the retired bot runner's
	// DefaultRetryPolicy). A transient failure retried into success never
	// reaches the failure counter; the FINAL attempt's error is what
	// Reflect sees, so a persistent failure burns the retries once and
	// still records exactly one failure per round. Context cancellation is
	// non-retriable. WithRetryPolicy(RetryPolicy{}) opts out.
	output, tokens, retryCostCents, err := l.executeBotWithRetry(ctx, runner, systemPrompt, userMessage)
	duration := time.Since(start)
	// L9: record the SUM of per-attempt costs from the retry loop (a failed
	// costly attempt + a successful cheap retry must both count). The old
	// code read executionCostCents(runner) once after the loop, capturing
	// only the final attempt and discarding prior attempts' provider spend.
	l.recordSpend(tokens, retryCostCents)

	result := &bot.BotExecutionResult{
		BotID:      l.employeeID,
		Output:     output,
		TokensUsed: tokens,
		Duration:   duration,
	}
	if err != nil {
		result.Success = false
		result.Error = err.Error()
		logger.Error("execute failed",
			"plan_id", plan.ID,
			"error", err,
			"duration", duration)
	} else {
		result.Success = true
		logger.Info("execute succeeded",
			"plan_id", plan.ID,
			"tokens", tokens,
			"duration", duration)
	}

	// Execution observability: emit one result event on the plan's stamped
	// topic (employee.result when the stamp is empty, bot.result only when
	// the round was stamped with that topic) plus the matching idle edge.
	// Use the bus snapshotted at entry; a nil bus makes both emissions
	// no-ops. The topic is the sole tier discriminator — the payload
	// carries no kind field. The live loop flag is not consulted.
	if busRef != nil {
		status := "completed"
		stopReason := agent.StopReasonEndTurn
		if !result.Success {
			status = "failed"
			stopReason = agent.StopReasonError
		}
		// Round identity (issue #160 M1): trigger_ref is the active goal's
		// TriggerRef when this round pursues a goal that has one. A bus
		// (or other) round with no goal ref stamps the round's actual
		// trigger instead, so the history row is not an empty worktype.
		// A direct Execute with neither publishes them absent. A
		// goal-lookup failure warns and still falls back to the round
		// trigger when one was stamped; the result is never dropped.
		triggerRef := ""
		if goal, goalErr := l.lookupActiveGoal(ctx); goalErr != nil {
			if roundTriggerRef == "" {
				logger.Warn("execute: active goal lookup for trigger_ref failed; publishing without trigger_ref",
					"plan_id", plan.ID, "error", goalErr)
			} else {
				logger.Warn("execute: active goal lookup for trigger_ref failed; using round trigger",
					"plan_id", plan.ID, "error", goalErr)
			}
		} else if goal != nil {
			triggerRef = goal.TriggerRef
		}
		if triggerRef == "" {
			triggerRef = roundTriggerRef
		}
		l.mu.Lock()
		sessionID := l.speakSessionID
		l.mu.Unlock()
		resultPayload := agent.ExecutionResultEvent{
			AgentID:    l.employeeID,
			Status:     status,
			Output:     result.Output,
			TokensUsed: result.TokensUsed,
			Error:      result.Error,
			DurationMS: int64(result.Duration / time.Millisecond),
			StopReason: stopReason,
			TriggerRef: triggerRef,
			SessionID:  sessionID,
			Timestamp:  time.Now().UTC(),
		}
		if isBot {
			bus.PublishT(busRef, agent.TopicBotResult, resultSource, resultPayload)
		} else {
			bus.PublishT(busRef, agent.TopicEmployeeResult, resultSource, resultPayload)
		}
		bus.PublishT(busRef, agent.TopicTurnState, turnSource, agent.TurnStateEvent{
			AgentID:    l.employeeID,
			State:      agent.TurnStateIdle,
			StopReason: stopReason,
			// Issue #172 turn-stamp gap: same originating turn id the
			// running edge carried — the relay's correlation anchor.
			TurnID:    plan.TurnID,
			Timestamp: time.Now().UTC(),
		})
	}

	return result, nil
}

// Reflect evaluates the execution outcome and updates the goal's health
// (spec line 296). Failed executions mark the goal at_risk or broken after N
// consecutive failures (configurable, default 3).
//
// The reflection LLM is asked "did this help?" with the execution output and
// the goal mandate. The health verdict is applied to the active goal (if any)
// via the GoalStore.
func (l *GoalLoop) Reflect(ctx context.Context, plan PlanRef, result *bot.BotExecutionResult) (GoalHealth, error) {
	l.mu.Lock()
	constitution := l.constitution
	reflector := l.reflector
	store := l.goalStore
	logger := l.logger
	threshold := l.maxConsecutiveFailures
	pauseFn := l.pauseFn
	statusFn := l.statusFn
	emitMetricFn := l.emitMetricFn
	auditor := l.auditor
	l.mu.Unlock()

	// Spec line 615: operator pauses while invocation in flight → in-flight
	// invocation completes, but the post-turn REFLECT step is skipped and no
	// new invocations start until resumed.
	if statusFn != nil {
		if strings.EqualFold(statusFn(), "paused") {
			logger.Debug("skipping reflect: employee paused mid-flight")
			// Set goal health to unknown via best-effort persistence.
			if store != nil {
				if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
					goal.Assess(GoalUnknown, time.Now().UTC())
					if updateErr := store.Update(ctx, goal); updateErr != nil {
						logger.Warn("failed to persist goal health during pause",
							"goal_id", goal.ID, "error", updateErr)
					}
					// Emit goal.health metric (spec line 673).
					if emitMetricFn != nil {
						emitMetricFn("employee.goal.health", float64(GoalUnknown), map[string]string{
							"goal_id":     goal.ID,
							"employee_id": l.employeeID,
						})
					}
				}
			}
			return GoalUnknown, nil
		}
	}

	// Update consecutive failure/success counters (spec lines 588-591, G1).
	if result != nil && !result.Success {
		l.mu.Lock()
		l.consecutiveFailures++
		l.consecutiveSuccesses = 0 // reset success streak on failure
		count := l.consecutiveFailures
		l.mu.Unlock()
		logger.Warn("execution failed",
			"plan_id", plan.ID,
			"consecutive_failures", count,
			"threshold", threshold)
	} else {
		// G1: Track consecutive successes for health recovery.
		l.mu.Lock()
		l.consecutiveFailures = 0
		l.consecutiveSuccesses++
		successCount := l.consecutiveSuccesses
		recoveryThreshold := l.consecutiveSuccessesForRecovery
		l.mu.Unlock()
		logger.Debug("execution succeeded",
			"plan_id", plan.ID,
			"consecutive_successes", successCount,
			"recovery_threshold", recoveryThreshold)
	}

	// Run the post-turn auditor if configured (Checkpoint 2).
	if auditor != nil && result != nil {
		turn := TurnRecord{
			EmployeeID:   l.employeeID,
			PlanID:       plan.ID,
			FinalOutput:  result.Output,
			Constitution: constitution,
		}
		if _, auditErr := auditor.Audit(ctx, turn); auditErr != nil {
			logger.Warn("post-turn audit failed (non-fatal)", "error", auditErr)
		}
	}

	// Determine goal health using the G1 state machine.
	health := GoalHealthy
	if result == nil || !result.Success {
		// Failure path: use HealthDecayFunc for broken/at_risk.
		l.mu.Lock()
		count := l.consecutiveFailures
		l.mu.Unlock()
		health = HealthDecayFunc(count, threshold)
		if health == GoalBroken {
			// Auto-pause the employee (spec line 588).
			if pauseFn != nil {
				reason := fmt.Sprintf("consecutive failures: %d (threshold %d)", count, threshold)
				if pauseErr := pauseFn(l.employeeID, reason); pauseErr != nil {
					logger.Error("auto-pause failed", "error", pauseErr)
				}
			}
		}
	} else {
		// Success path: ask the LLM "did this help?" if available.
		// G1: Apply the recovery state machine for non-healthy goals.
		l.mu.Lock()
		successCount := l.consecutiveSuccesses
		recoveryThreshold := l.consecutiveSuccessesForRecovery
		l.mu.Unlock()

		if reflector != nil {
			assessed, err := l.reflectViaLLM(ctx, reflector, constitution, plan, result)
			if err != nil {
				logger.Warn("reflect LLM call failed, defaulting to healthy", "error", err)
				health = GoalHealthy
			} else {
				health = assessed
			}
		}

		// G1: If the goal is currently not healthy, apply the recovery
		// transition based on consecutive successes. The LLM's assessment
		// is the starting point, but the recovery is gated by the success
		// count.
		if health != GoalHealthy && health != GoalUnknown {
			health = HealthRecoveryFunc(successCount, recoveryThreshold, health)
		}

		// Leaf 08 (quality-gated autonomy): when a gate command is
		// configured AND there is an active goal that would be completed,
		// the model's judgment alone cannot mark the goal complete — the
		// gate MUST pass. A failed/skipped gate overrides the health to
		// at_risk and records the failure output as feedback for the next
		// round.
		gateCfg := l.gateConfigForGoal(ctx)
		// Audit HITL-1: a gate with Type "approval" is a HUMAN signoff
		// gate — the loop must not treat it as a command check. It parks
		// the turn through the gate checkpoint parker (GateKind "goal")
		// and stays parked until agents.goals.approve_gate resumes it.
		if gateCfg != nil && gateCfg.IsApproval() && health == GoalHealthy {
			// Audit HITL-1 re-entry: a goal-gate approval resume marks the
			// approval as granted — the gate passes without a fresh park.
			goalIDForGate := l.activeGoalID(ctx)
			if l.reflectApprovalGateApproved(goalIDForGate) {
				logger.Info("goal approval gate satisfied by operator approval",
					"goal_id", goalIDForGate)
			} else if parked := l.parkGateApproval(ctx, *gateCfg, plan, result); parked {
				// Parked: Reflect completes without a completion claim.
				// The resume (approve path) re-runs the completion by
				// re-entering Reflect via the goal gate resume payload.
				return GoalUnknown, nil
			} else {
				// Park refused (checkpointing disabled / encode failure):
				// degrade to the legacy at-risk verdict so the round does
				// NOT claim goal completion past an unapproved human gate.
				logger.Warn("goal approval gate park refused — marking at_risk",
					"goal_id", goalIDForGate)
				health = GoalAtRisk
			}
		} else if gateCfg != nil && gateCfg.EffectiveCommand() != "" && health == GoalHealthy {
			gateRes, gateErr := l.runCompletionGate(ctx, *gateCfg, logger)
			switch {
			case gateErr != nil:
				logger.Warn("quality gate could not run", "error", gateErr)
				health = GoalAtRisk
			case gateRes.Skipped:
				// Skip-on-unchanged (leaf 08): the workspace hasn't changed
				// since the last failure. INFO outcome line so operators can
				// tell a skip from a silent round (finding #2).
				logger.Info("quality gate skipped",
					"goal_id", l.activeGoalID(ctx),
					"gate_command", gateCfg.Command,
					"reason", gateRes.Reason)
				health = GoalAtRisk
			case gateRes.Passed:
				l.mu.Lock()
				l.lastGateFailedOutput = ""
				l.mu.Unlock()
			default:
				// Failed run: INFO outcome line without the raw output (it
				// may contain code — it lives in the feedback block and the
				// audit record's hash).
				logger.Info("quality gate failed",
					"goal_id", l.activeGoalID(ctx),
					"gate_command", gateCfg.Command,
					"output_len", len(gateRes.Output))
				health = GoalAtRisk
			}
		}
	}

	// Update the active goal's health in the store.
	// NOTE: Assess() acquires goal.mu; we must release it before store.Update
	// to avoid deadlock (store.Update calls goal.snapshot() which acquires RLock).
	if store != nil {
		if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
			now := time.Now().UTC()
			goal.Assess(health, now)
			// Update store after releasing goal lock to prevent deadlock
			if updateErr := store.Update(ctx, goal); updateErr != nil {
				logger.Warn("failed to persist goal health update", "goal_id", goal.ID, "error", updateErr)
			}
			// Emit goal.health metric (spec line 673).
			if emitMetricFn != nil {
				emitMetricFn("employee.goal.health", float64(health), map[string]string{
					"goal_id":     goal.ID,
					"employee_id": l.employeeID,
				})
			}
		}
	}

	l.mu.Lock()
	l.lastAssessmentTime = time.Now().UTC()
	l.lastResult = result
	l.mu.Unlock()

	// Leaf 11 (harness-routed speak): the goal round has no watching chat,
	// so its final output is delivered as a SpeakNotify on employee.notify.
	// Best-effort and nil-safe (no router / empty text / already-notified
	// this round all skip). Failures are logged, never fail the reflection.
	if result != nil {
		l.notifySpeakRound(ctx, result.Output)
	}

	logger.Info("reflect complete", "health", health.String(), "plan_id", plan.ID)
	return health, nil
}

// gateConfigForGoal resolves the effective quality-gate config.
// Order: global kill switch off → nil; else per-goal Gate from storage;
// else loop-level SetGateConfig; else employees.defaults.gate.
// Approval gates (Type "approval") resolve by their Type alone — a config
// carrying an empty command is still a gate when it is an approval gate
// (audit HITL-1).
func (l *GoalLoop) gateConfigForGoal(ctx context.Context) *GateConfig {
	l.mu.Lock()
	enabled := l.gateEnabled
	loopCfg := l.gateCfg
	def := l.defaultGate
	l.mu.Unlock()
	if !enabled {
		return nil
	}
	if g, err := l.lookupActiveGoal(ctx); err == nil && g != nil && g.Gate != nil &&
		(g.Gate.Command != "" || g.Gate.IsApproval()) {
		return g.Gate
	}
	if loopCfg != nil && (loopCfg.Command != "" || loopCfg.IsApproval()) {
		return loopCfg
	}
	if def != nil && (def.Command != "" || def.IsApproval()) {
		return def
	}
	return nil
}

// ---------------------------------------------------------------------------
// Human-approval goal gates (audit HITL-1)
// ---------------------------------------------------------------------------

// goalGateParkFn is the daemon-injected checkpoint callback (audit HITL-1).
// data carries the frozen GateParkData identity (GateKind "goal", GateID =
// goal id); the boolean result mirrors agent.GateParker.ParkGate — false
// when gate checkpointing is unavailable/refused. The seam is a function
// (not the *agent.GateParker) so package employee stays construction-free;
// the daemon injects exactly one wrapper around the shared GateParker (no
// second parker).
type goalGateParkFn func(data agent.GateParkData) bool

// goalGateResumePayload is the re-entry snapshot persisted in
// GateParkData.TurnReentry for a parked goal gate. On approval, the resume
// path re-runs Reflect with the recorded plan + result so the completion
// verdict (and any downstream completion bookkeeping) replays against the
// gate the human just approved.
type goalGateResumePayload struct {
	PlanID string                  `json:"plan_id,omitempty"`
	Prompt string                  `json:"prompt,omitempty"`
	Result *bot.BotExecutionResult `json:"result,omitempty"`
}

// normalizeReentryBlob coerces the outer TurnReentry map's "reentry" value
// into raw JSON bytes for the inner goalGateResumePayload decode (A6-10).
// The shape depends on the round-trip: json.RawMessage inline-marshals to a
// JSON object (decoded here as map[string]any), a persisted-then-decoded row
// may deliver it as a plain string holding JSON text, and direct in-process
// callers may pass []byte or a map. Anything unrecognizable yields nil (the
// outer-map fallback then decides).
func normalizeReentryBlob(v any) []byte {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		return t
	case json.RawMessage:
		return t
	case string:
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			return nil
		}
		return []byte(trimmed)
	case map[string]any:
		raw, err := json.Marshal(t)
		if err != nil {
			return nil
		}
		return raw
	default:
		return nil
	}
}

// SetPiiPromptMaskHook attaches the session-scoped PII mask lane used for
// the reflector-bound sends (bughunt C20). Nil is a no-op (setter
// nil-guard rule): with no hook the Assess/Reflect prompts pass through
// byte-identically. The session scope is the loop's goal-round
// conversation identity (speakSessionID, set by SetSpeakContext on every
// round entry) — the same scope the speak lane and the parker use.
func (l *GoalLoop) SetPiiPromptMaskHook(hook PromptMaskHook) {
	if l == nil || hook == nil {
		return
	}
	l.mu.Lock()
	l.promptMask = hook
	l.mu.Unlock()
}

// SetGoalGateParker wires the gate-checkpoint park seam (audit HITL-1).
// parkFn wraps agent.GateParker.ParkGate. Nil is ignored (typed-nil guard):
// approval gates then degrade to the park-refused behaviour (at_risk,
// never a silent completion). Set once at wiring time; read-only
// afterwards. Also exposes the park capability on the manager via the
// goalGateParkCapable interface (Manager wires its own copy).
func (l *GoalLoop) SetGoalGateParker(parkFn goalGateParkFn) {
	if parkFn == nil {
		return
	}
	l.mu.Lock()
	l.goalGatePark = parkFn
	l.mu.Unlock()
}

// ResumeGoalGateApproval completes a goal-gate approval resume (audit
// HITL-1). The daemon's resume path has ALREADY drained the parked row via
// GateParker.ResumeByKey("goal", ...) — delete-before-callback, at-most-once
// — and passes the drained row's TurnReentry here. The marker is armed and
// Reflect re-runs with the recorded plan + result: the approval gate passes
// on this re-entry (the human approved), so the completion verdict lands.
// An undecodable/missing plan id is logged and dropped (the round stays
// unapproved; a later round re-raises the gate).
func (l *GoalLoop) ResumeGoalGateApproval(ctx context.Context, reentry map[string]any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	logger := l.logger
	l.mu.Unlock()

	var p goalGateResumePayload
	if len(reentry) > 0 {
		// A6-10: parkGateApproval persists the INNER goalGateResumePayload
		// (the one carrying Result) nested under the "reentry" key of the
		// OUTER TurnReentry map. Decoding the outer map straight into the
		// payload shape always yielded Result=nil — the recorded execution
		// result (success/failure, output, tokens) was silently dropped and
		// Reflect replayed a FAILURE verdict for a round the human just
		// approved. Decode the nested payload first; a row whose inner
		// blob is missing or undecodable falls back to the outer map so
		// older parks (plan_id/prompt only) still resume with the shape
		// they carry (dual-read).
		raw, err := json.Marshal(reentry)
		if err != nil {
			logger.Warn("goal gate resume re-entry encode failed — dropping", "error", err)
			return
		}
		var outer struct {
			PlanID string          `json:"plan_id,omitempty"`
			Prompt string          `json:"prompt,omitempty"`
			Result json.RawMessage `json:"result,omitempty"`
			// Reentry is the nested payload. It arrives as json.RawMessage
			// on an in-process round-trip and as a plain JSON string after
			// the park row persists through SQLite, so it is decoded
			// leniently below.
			Reentry any `json:"reentry,omitempty"`
		}
		if err := json.Unmarshal(raw, &outer); err != nil {
			logger.Warn("goal gate resume payload undecodable — dropping", "error", err)
			return
		}
		inner := normalizeReentryBlob(outer.Reentry)
		if len(inner) > 0 {
			if err := json.Unmarshal(inner, &p); err != nil {
				logger.Warn("goal gate resume inner payload undecodable — falling back to outer map",
					"error", err)
				p = goalGateResumePayload{}
			}
		}
		if p.PlanID == "" {
			// Legacy/fallback row: the fields ride the outer map directly.
			p.PlanID = outer.PlanID
			p.Prompt = outer.Prompt
			if len(outer.Result) > 0 {
				var res bot.BotExecutionResult
				if err := json.Unmarshal(outer.Result, &res); err == nil {
					p.Result = &res
				} else {
					logger.Debug("goal gate resume outer result undecodable — resuming without result",
						"error", err)
				}
			}
		} else if p.Prompt == "" {
			// Inner payload carries no prompt override; prefer the outer
			// stamp (park writes both, identical — the fallback covers a
			// trimmed inner blob).
			p.Prompt = outer.Prompt
		}
	}
	if p.PlanID == "" {
		logger.Warn("goal gate resume payload missing plan id — dropping")
		return
	}
	plan := PlanRef{ID: p.PlanID, Prompt: p.Prompt}

	// Arm the approval-passed marker keyed by the ACTIVE GOAL id (the
	// gate branch compares against activeGoalID, not the plan id), then
	// clear it when the reflect completes (success or failure).
	goalID := l.activeGoalID(ctx)
	l.mu.Lock()
	l.approvalGatePassedGoal = goalID
	l.mu.Unlock()
	if _, reflectErr := l.Reflect(ctx, plan, p.Result); reflectErr != nil {
		logger.Warn("goal gate resume reflect failed (non-fatal)", "error", reflectErr)
	}
	l.mu.Lock()
	l.approvalGatePassedGoal = ""
	l.mu.Unlock()
}

// ResumeGoalGate re-enters a goal turn parked on its human-approval gate
// (audit HITL-1, manager-side drain path). The reentry map carries the
// drained row's TurnReentry payload; see ResumeGoalGateApproval.
func (l *GoalLoop) ResumeGoalGate(ctx context.Context, reentry map[string]any) {
	l.ResumeGoalGateApproval(ctx, reentry)
}

// parkGateApproval checkpoints the human-approval gate pause through the
// daemon's GateParker (the ONE park path — no second parker). Returns true
// when the turn is parked pending approval; the caller then skips the
// completion claim. Reflect context: called only when the effective gate
// config is an approval gate.
func (l *GoalLoop) parkGateApproval(ctx context.Context, cfg GateConfig, plan PlanRef, result *bot.BotExecutionResult) bool {
	l.mu.Lock()
	parkFn := l.goalGatePark
	logger := l.logger
	l.mu.Unlock()
	if parkFn == nil {
		return false
	}
	goal, err := l.lookupActiveGoal(ctx)
	if err != nil || goal == nil || goal.ID == "" {
		logger.Warn("goal approval gate without an active goal id — cannot park",
			"error", err)
		return false
	}
	reentry, mErr := json.Marshal(goalGateResumePayload{
		PlanID: plan.ID,
		Prompt: plan.Prompt,
		Result: result,
	})
	if mErr != nil {
		logger.Warn("goal approval gate re-entry encode failed", "error", mErr)
		return false
	}
	l.mu.Lock()
	sessionID := l.speakSessionID
	l.mu.Unlock()
	ok := parkFn(agent.GateParkData{
		GateKind:  "goal",
		GateID:    goal.ID,
		SessionID: sessionID,
		TurnReentry: map[string]any{
			"plan_id":     plan.ID,
			"prompt":      plan.Prompt,
			"reentry":     json.RawMessage(reentry),
			"employee_id": l.employeeID,
		},
		RequestedAt: time.Now().UTC(),
	})
	if ok {
		logger.Info("goal approval gate parked pending human signoff",
			"goal_id", goal.ID,
			"plan_id", plan.ID,
		)
	}
	return ok
}

// GoalGateParkCheckpoint is the exported park checkpoint used by tests and
// external drivers to place a goal gate row into the shared parker through
// the loop's wired seam (mirrors what parkGateApproval does inside
// Reflect). Returns false when the seam is unwired. Production flow goes
// through Reflect; this is the same GateParker.ParkGate underneath.
func (l *GoalLoop) GoalGateParkCheckpoint(data agent.GateParkData) bool {
	l.mu.Lock()
	parkFn := l.goalGatePark
	l.mu.Unlock()
	if parkFn == nil {
		return false
	}
	return parkFn(data)
}

// reflectApprovalGateApproved reports whether the current re-entry is an
// approval-gate resume for the given goal — the human already approved, so
// the gate passes without another prompt.
func (l *GoalLoop) reflectApprovalGateApproved(goalID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.approvalGatePassedGoal != "" && l.approvalGatePassedGoal == goalID
}

// runCompletionGate executes the configured quality gate via RunGate,
// threading GateState across rounds and recording failures as feedback.
// Output is only ever logged at debug level (it may contain code); the
// outcome itself is logged at INFO with goal id, gate command, outcome,
// and duration (goal-completion finding #2) — the audit record only
// stores a hash, so this line is the operator's trace of a gate run.
func (l *GoalLoop) runCompletionGate(ctx context.Context, cfg GateConfig, logger *slog.Logger) (*GateResult, error) {
	l.mu.Lock()
	prev := l.lastGateState
	workdir := l.gateWorkdir
	backend := l.gateBackend
	l.mu.Unlock()

	if workdir == "" {
		return nil, errors.New("gate configured but no workspace directory set")
	}
	gateStart := time.Now()
	res, state, err := RunGate(ctx, cfg, backend, workdir, &prev)
	if err != nil {
		return nil, err
	}
	// Tamper-evident audit chain (leaf 02): every completed gate run is
	// chained. Failures are logged, never fatal (master.md C5). The goal ID
	// comes from the loop's active goal; empty when none is active.
	goalID := l.activeGoalID(ctx)
	l.emitGateResult(ctx, goalID, *res, time.Since(gateStart))
	l.mu.Lock()
	l.lastGateState = state
	if res.Passed {
		l.lastGateFailedOutput = ""
	} else if res.Output != "" {
		l.lastGateFailedOutput = truncate(res.Output, 4096)
	}
	// On a SKIPPED run, keep the previous failure output as pending
	// feedback (the failure is still unresolved).
	l.mu.Unlock()

	// INFO outcome line (finding #2). The command is a config value (not
	// output) so it is safe here; the raw gate output stays debug-only.
	//
	// The message and outcome MUST derive from the result: this line used to be
	// a hardcoded "quality gate passed"/outcome:"passed" even for a FAILED or
	// SKIPPED gate, so the INFO stream carried a contradictory pair against the
	// correct line Reflect logs for the same run and an operator grepping
	// "passed" read failures as passes. Same wording as Reflect's lines.
	gateMessage := "quality gate passed"
	outcome := "passed"
	reason := ""
	switch {
	case res.Skipped:
		gateMessage, outcome = "quality gate skipped", "skipped"
		reason = res.Reason
	case !res.Passed:
		gateMessage, outcome = "quality gate failed", "failed"
	}
	logger.Info(gateMessage,
		"goal_id", goalID,
		"gate_command", cfg.Command,
		"duration_ms", time.Since(gateStart).Milliseconds(),
		"skipped", res.Skipped,
		"outcome", outcome,
		"reason", reason)
	logger.Debug("completion gate finished", "passed", res.Passed, "skipped", res.Skipped)
	return res, nil
}

// SetChainStore wires the audit chain emitter for gate-result records.
// Nil is ignored (setter nil-guard).
func (l *GoalLoop) SetChainStore(e ChainEmitter) {
	if e == nil {
		return
	}
	l.mu.Lock()
	l.chainStore = e
	l.mu.Unlock()
}

// activeGoalID returns the active goal's ID, or "" when none is active. The
// chain record omits goal_id in that case rather than inventing an ID.
func (l *GoalLoop) activeGoalID(ctx context.Context) string {
	goal, err := l.lookupActiveGoal(ctx)
	if err != nil || goal == nil {
		return ""
	}
	return goal.ID
}

// gateResultRecord maps a gate outcome to a chain record. The gate command
// output is reduced to its SHA-256 — never stored raw (master.md C4).
func gateResultRecord(goalID string, res gate.GateResult, dur time.Duration) auditlog.Record {
	payload := map[string]any{
		"goal_id":       goalID,
		"passed":        res.Passed,
		"skipped":       res.Skipped,
		"duration_ms":   dur.Milliseconds(),
		"output_sha256": auditlog.OutputSHA256(res.Output),
	}
	return auditlog.Record{
		Type:    "gate_result",
		Payload: auditlog.SanitizePayload(payload),
		At:      time.Now().UTC(),
	}
}

// emitGateResult chains a gate outcome. Failures are logged, never fatal
// (frozen policy, master.md C5).
func (l *GoalLoop) emitGateResult(ctx context.Context, goalID string, res gate.GateResult, dur time.Duration) {
	if l.chainStore == nil {
		return
	}
	if err := l.chainStore.Emit(gateResultRecord(goalID, res, dur)); err != nil {
		slog.Warn("audit chain gate emit failed", "err", err, "goal_id", goalID)
	}
}

// SetGateConfig installs the quality-gate config for this loop's active goal.
// A nil cfg or empty Command restores legacy (ungated) behaviour. Safe to
// call concurrently; takes effect from the next Reflect.
func (l *GoalLoop) SetGateConfig(cfg *GateConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cfg == nil || cfg.Command == "" {
		l.gateCfg = nil
		return
	}
	c := *cfg
	l.gateCfg = &c
}

// SetGateEnabled is the global kill switch. When false, no completion gate
// runs even if a command is set on the goal or as a default. NewGoalLoop
// defaults to true so unit tests that call SetGateConfig keep working.
func (l *GoalLoop) SetGateEnabled(on bool) {
	l.mu.Lock()
	l.gateEnabled = on
	l.mu.Unlock()
}

// SetDefaultGate installs employees.defaults.gate. Per-goal Gate and
// SetGateConfig take precedence when they have a command.
func (l *GoalLoop) SetDefaultGate(cfg *GateConfig) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cfg == nil || cfg.Command == "" {
		l.defaultGate = nil
		return
	}
	c := *cfg
	l.defaultGate = &c
}

// reflectViaLLM asks the reflector LLM to assess the execution outcome.
func (l *GoalLoop) reflectViaLLM(ctx context.Context, reflector Reflector, c *Constitution, plan PlanRef, result *bot.BotExecutionResult) (GoalHealth, error) {
	// C20: the execution result (raw tool output) renders into the
	// reflect prompt — mask through the wired PII lane before the send
	// (nil hook = byte-identical).
	l.mu.Lock()
	maskHook := l.promptMask
	maskScope := l.speakSessionID
	l.mu.Unlock()
	userMsg := buildReflectUserPrompt(c, result)
	userMsg = maskPromptText(maskHook, userMsg, maskScope)
	messages := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: reflectSystemPrompt},
		{Role: llm.RoleUser, Content: userMsg},
	}
	messages = maskPromptMessages(maskHook, messages, maskScope)
	resp, err := reflector.Chat(ctx, messages, llm.WithTemperature(0.1), llm.WithMaxTokens(1024))
	if err == nil {
		l.recordSpend(responseTokens(resp), 0)
	}
	if err != nil {
		// Tree 03 leaf 03 (D9): a provider wait during the post-execution
		// REFLECT step parks the episode for scheduled resume. Give-up
		// (beyond the BackoffPlan horizon) keeps the legacy warn-and-
		// default-to-healthy behaviour (the health default matches the
		// unparseable-response branch below — an LLM hiccup is never a
		// goal punishment).
		if parked, _ := l.maybeParkProviderWait(err, goalTurnPayload{
			Phase: "reflect",
			Plan:  l.activePlanRefSnapshot(plan),
			Result: &bot.BotExecutionResult{
				BotID:      result.BotID,
				Output:     result.Output,
				TokensUsed: result.TokensUsed,
				Success:    result.Success,
				Error:      result.Error,
				Duration:   result.Duration,
			},
		}); parked {
			return GoalUnknown, nil
		}
		return GoalUnknown, fmt.Errorf("reflect LLM call: %w", err)
	}
	health, err := parseReflectResponse(resp.Content)
	if err != nil {
		// Unparseable: default to GoalHealthy (don't punish for an LLM
		// hiccup). The parse error is deliberately swallowed — the spec
		// treats an unreadable reflect response as a healthy no-op turn.
		return GoalHealthy, nil //nolint:nilerr // deliberate: parse failure falls back to healthy rather than failing the turn
	}
	return health, nil
}

// activePlanRefSnapshot returns the in-flight plan reference for
// parked-episode snapshots: the approved plan ID + its execution prompt,
// with ApproverID preserved so a resumed ApproveAndExecute (if the
// resume path re-approves) still passes the G3 ownership check.
func (l *GoalLoop) activePlanRefSnapshot(plan PlanRef) *PlanRef {
	ref := plan
	return &ref
}

// executionCostReporter is an optional extension of bot.BotExecutor.
// Production adapters return tokens from ExecuteBot and do not implement
// this; a round that also knows its cent cost reports it so the daily
// budget row can move. A missing method means cents are unknown (0).
type executionCostReporter interface {
	ExecutionCostCents() int
}

// executionCostCents reads the optional cent cost off the executor that
// just ran. A nil runner or a plain BotExecutor reports 0.
func executionCostCents(runner bot.BotExecutor) int {
	r, ok := runner.(executionCostReporter)
	if !ok || r == nil {
		return 0
	}
	cents := r.ExecutionCostCents()
	if cents < 0 {
		return 0
	}
	return cents
}

// responseTokens is the best token count on a chat response. Providers
// that leave TotalTokens at 0 still fill the prompt + completion pair.
func responseTokens(resp *llm.Response) int {
	if resp == nil {
		return 0
	}
	if resp.Usage.TotalTokens > 0 {
		return resp.Usage.TotalTokens
	}
	n := resp.Usage.PromptTokens + resp.Usage.CompletionTokens
	if n < 0 {
		return 0
	}
	return n
}

// recordSpend forwards a round's token/cent cost to the wired recorder.
// Both <= 0 is a no-op (a zero cell must not look like spend). The
// callback does store I/O, so it runs outside l.mu.
func (l *GoalLoop) recordSpend(tokens, cents int) {
	if l == nil || (tokens <= 0 && cents <= 0) {
		return
	}
	l.mu.Lock()
	fn := l.spendRecorder
	l.mu.Unlock()
	if fn != nil {
		fn(tokens, cents)
	}
}

// roundTriggerIdentity is the label Execute publishes when the goal has
// no TriggerRef. An explicit TriggerRef wins; otherwise source plus
// topic (the bus trigger's topic) so the history row is not empty.
func roundTriggerIdentity(trigger TriggerEvent) string {
	if trigger.TriggerRef != "" {
		return trigger.TriggerRef
	}
	if trigger.Source == "" {
		return trigger.Topic
	}
	if trigger.Topic == "" {
		return trigger.Source
	}
	return trigger.Source + ":" + trigger.Topic
}

// lookupActiveGoal retrieves the active goal for this employee, preferring
// the injected GoalLookup, then falling back to GoalStore.ListActive.
func (l *GoalLoop) lookupActiveGoal(ctx context.Context) (*Goal, error) {
	l.mu.Lock()
	lookup := l.goalLookup
	store := l.goalStore
	l.mu.Unlock()

	if lookup != nil {
		return lookup.ActiveGoal(ctx, l.employeeID)
	}
	if store == nil {
		return nil, nil //nolint:nilnil // no goal store configured means "no active goal", the caller's defined no-work contract
	}
	goals, err := store.ListActive(ctx, l.employeeID)
	if err != nil {
		return nil, err
	}
	if len(goals) == 0 {
		return nil, nil //nolint:nilnil // zero active goals is a normal state: nil goal + nil error means "nothing to do"
	}
	return goals[0], nil
}

// ---------------------------------------------------------------------------
// Top-level dispatch: Decide
// ---------------------------------------------------------------------------

// Decide is the top-level entry point for the GoalLoop. It dispatches based on
// the employee's AutonomyTier (spec lines 287-301):
//
//   - Tier1Reactive: Assess(trigger) → if candidates, Execute immediately
//     (no Plan signoff). The LLM's response becomes an implicit single-step
//     plan.
//   - Tier2Propose: Assess → for each candidate, Plan (creates pending plan)
//     → returns. Execute is only called from ApproveAndExecute when the plan
//     is approved via signoff.
//   - Tier3Autonomous: same as Tier 2 but Execute immediately after Assess
//     (no approval), unless the escalation gate routes a candidate to plan
//     signoff.
//
// Decide returns nil on successful dispatch (including when ASSESS produces
// no candidates — a no-op is a valid outcome).
func (l *GoalLoop) Decide(ctx context.Context, trigger TriggerEvent) error {
	l.mu.Lock()
	constitution := l.constitution
	logger := l.logger
	l.mu.Unlock()

	if constitution == nil {
		return errors.New("decide: no constitution configured")
	}

	// Clear the skip signal at round entry (finding #3): only the current
	// round's outcome is observable, never a stale one from an earlier
	// trigger. The round's trigger identity is stamped in the same
	// critical section so Execute can publish it when the goal has none.
	l.mu.Lock()
	l.lastDecideSkip = nil
	l.roundTriggerRef = roundTriggerIdentity(trigger)
	l.mu.Unlock()

	tier := constitution.AutonomyTier
	switch tier {
	case Tier1Reactive:
		return l.decideTier1(ctx, trigger, logger)
	case Tier2Propose:
		return l.decideTier2(ctx, trigger, logger)
	case Tier3Autonomous:
		return l.decideTier3(ctx, trigger, logger)
	default:
		return fmt.Errorf("unknown autonomy tier: %d", tier)
	}
}

// decideTier1 implements tier-1 reactive behaviour: Assess → Execute (no Plan).
// G7: Tier-1 uses the implicit plan prompt → parser to produce a single action.
func (l *GoalLoop) decideTier1(ctx context.Context, trigger TriggerEvent, logger *slog.Logger) error {
	candidates, err := l.Assess(ctx, trigger)
	if err != nil {
		return fmt.Errorf("tier1 assess: %w", err)
	}
	if len(candidates) == 0 {
		// INFO (live smoke defect 2026-10-25): the zero-candidate no-op was
		// Debug-level and invisible at the daemon's INFO log level, making a
		// silently-dead tier-1 employee indistinguishable from a working
		// one. Keep it visible with the employee id and the count.
		logger.Info("tier1 assess produced no candidates; no-op",
			"employee_id", l.employeeID,
			"candidates", len(candidates),
			"trigger_source", trigger.Source,
			"trigger_topic", trigger.Topic)
		return nil
	}

	// Execute the first candidate directly. Tier-1 is reactive: single-step.
	// G3: tier-1 plans are auto-approved, so ApproverID is "system".
	// G7: The candidate prompt is derived from the implicit plan template
	// already (Assess uses the implicit plan prompt for tier-1).
	candidate := candidates[0]
	planRef := PlanRef{
		ID:          id.Generate(goalLoopIDPrefix),
		State:       "executing",
		Prompt:      candidate.Prompt,
		ApproverID:  "system",
		ResultTopic: resultTopicForTrigger(trigger.Source),
	}
	result, execErr := l.Execute(ctx, planRef)
	if execErr != nil {
		// Build a synthetic failure result so Reflect can track the counter.
		result = &bot.BotExecutionResult{
			BotID:   l.employeeID,
			Success: false,
			Error:   execErr.Error(),
		}
	}

	if _, reflectErr := l.Reflect(ctx, planRef, result); reflectErr != nil {
		logger.Warn("tier1 reflect failed (non-fatal)", "error", reflectErr)
	}
	return nil
}

// decideTier2 implements tier-2 propose behaviour: Assess → Plan (pending).
// Execute is deferred until ApproveAndExecute is called after signoff.
// G2: GoalLoop blocks ASSESS if the number of active plans is already at
// MaxActivePlans.
//
// Goal source note (C2): SourceImplicit goals are treated exactly like
// SourceTrigger goals here — plans on an implicit goal enter the same
// pending path with no additional signoff requirement, and CanExecutePlan
// accepts ApproverID "system" at every tier.
func (l *GoalLoop) decideTier2(ctx context.Context, trigger TriggerEvent, logger *slog.Logger) error {
	// G2: Multi-plan concurrency check.
	l.mu.Lock()
	constitution := l.constitution
	l.mu.Unlock()
	if constitution == nil {
		return errors.New("tier2: no constitution configured")
	}

	maxActive := constitution.MaxActivePlans
	if maxActive <= 0 {
		maxActive = DefaultMaxActivePlans
	}
	// Check if the active goal already has too many concurrent plans.
	if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
		if !goal.CanAddActivePlan(maxActive) {
			logger.Info("tier2 assess skipped: too many active plans",
				"max", maxActive,
				"active_count", len(goal.ActivePlans()),
				"skip_reason", DecideSkipMaxActivePlans)
			l.mu.Lock()
			l.lastDecideSkip = &DecideSkip{
				Reason:      DecideSkipMaxActivePlans,
				ActiveCount: len(goal.ActivePlans()),
				Max:         maxActive,
			}
			l.mu.Unlock()
			return nil
		}
	}

	candidates, err := l.Assess(ctx, trigger)
	if err != nil {
		return fmt.Errorf("tier2 assess: %w", err)
	}
	if len(candidates) == 0 {
		logger.Info("tier2 assess produced no candidates; no-op",
			"employee_id", l.employeeID,
			"candidates", len(candidates),
			"trigger_source", trigger.Source,
			"trigger_topic", trigger.Topic)
		return nil
	}

	if l.planner == nil {
		return errors.New("tier2: no PlanCreator configured")
	}

	// Warn if escalates_to is empty (spec edge case, line 620).
	if len(constitution.EscalatesTo) == 0 {
		logger.Warn("tier2 employee has empty escalates_to; plans will sit in pending_approval",
			"employee_id", l.employeeID)
	}

	store := l.goalStore
	for _, candidate := range candidates {
		// G2: Re-check the plan cap before each candidate to avoid
		// flooding the approval queue beyond MaxActivePlans. Pending
		// plans are tracked in ActivePlanIDs so the cap gates total
		// in-flight plans (pending + executing), not just executing.
		if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
			if !goal.CanAddActivePlan(maxActive) {
				logger.Debug("tier2 plan creation skipped: reached MaxActivePlans cap",
					"max", maxActive,
					"active_count", len(goal.ActivePlans()),
					"candidate", candidate.Title)
				break
			}
		}

		ref, planErr := l.planWithResultTopic(ctx, candidate, resultTopicForTrigger(trigger.Source))
		if planErr != nil {
			logger.Error("tier2 plan creation failed",
				"candidate", candidate.Title,
				"error", planErr)
			// Continue to next candidate; one failure shouldn't block others.
			continue
		}

		// G2: Add the pending plan to ActivePlanIDs immediately so the
		// cap accurately reflects total in-flight plans. This is removed
		// on rejection (Manager.RejectPlan) or after execution completes
		// (ApproveAndExecute). AddActivePlan dedups so the re-add in
		// ApproveAndExecute is a no-op. Hold the Goal's lock across
		// read-modify-write to prevent concurrent writers from clobbering.
		if store != nil {
			if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
				goal.AddActivePlan(ref.ID)
				updateErr := store.Update(ctx, goal)
				if updateErr != nil {
					logger.Warn("failed to track pending plan in ActivePlanIDs",
						"plan_id", ref.ID, "error", updateErr)
				}
			}
		}
	}
	return nil
}

// decideTier3 implements tier-3 autonomous behaviour: Assess → Execute
// immediately per candidate (no approval), unless the escalation gate routes
// the candidate to plan signoff (tier-2 pending-plan path). G2: MaxActivePlans
// cap is enforced before Assess and re-checked per candidate, mirroring
// decideTier2. G7: tier-3 plans are self-approved; ApproverID is "system".
//
// Goal source note (C2): SourceImplicit goals run the same path as
// SourceTrigger goals — no additional signoff gate is applied to plans
// anchored on an implicit goal.
func (l *GoalLoop) decideTier3(ctx context.Context, trigger TriggerEvent, logger *slog.Logger) error {
	// Read constitution under lock.
	l.mu.Lock()
	constitution := l.constitution
	l.mu.Unlock()
	if constitution == nil {
		return errors.New("tier3: no constitution configured")
	}

	// G2: Multi-plan concurrency check before ASSESS.
	maxActive := constitution.MaxActivePlans
	if maxActive <= 0 {
		maxActive = DefaultMaxActivePlans
	}
	if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
		if !goal.CanAddActivePlan(maxActive) {
			logger.Info("tier3 assess skipped: too many active plans",
				"max", maxActive,
				"active_count", len(goal.ActivePlans()),
				"skip_reason", DecideSkipMaxActivePlans)
			l.mu.Lock()
			l.lastDecideSkip = &DecideSkip{
				Reason:      DecideSkipMaxActivePlans,
				ActiveCount: len(goal.ActivePlans()),
				Max:         maxActive,
			}
			l.mu.Unlock()
			return nil
		}
	}

	candidates, err := l.Assess(ctx, trigger)
	if err != nil {
		return fmt.Errorf("tier3 assess: %w", err)
	}
	if len(candidates) == 0 {
		logger.Info("tier3 assess produced no candidates; no-op",
			"employee_id", l.employeeID,
			"candidates", len(candidates),
			"trigger_source", trigger.Source,
			"trigger_topic", trigger.Topic)
		return nil
	}

	gate := l.escalationGateSnapshot()
	store := l.goalStore

	// Leaf 03: audit store for tier-3 escalation records. Read under lock;
	// Create is invoked outside the mutex (mutex-scope rule).
	l.mu.Lock()
	auditStore := l.auditStore
	l.mu.Unlock()

	// Telemetry: emitMetricFn is read once under lock; the callback is
	// invoked outside the mutex (same pattern as Reflect).
	l.mu.Lock()
	emitMetricFn := l.emitMetricFn
	l.mu.Unlock()
	emitInvocation := func(outcome string) {
		if emitMetricFn != nil {
			emitMetricFn("employee.invocations", 1, map[string]string{
				"employee_id": l.employeeID,
				"tier":        "3",
				"outcome":     outcome,
			})
		}
	}

	for _, candidate := range candidates {
		// G2: Re-check the plan cap before each candidate to avoid
		// flooding beyond MaxActivePlans (pending + executing).
		if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
			if !goal.CanAddActivePlan(maxActive) {
				logger.Debug("tier3 candidate skipped: reached MaxActivePlans cap",
					"max", maxActive,
					"active_count", len(goal.ActivePlans()),
					"candidate", candidate.Title)
				break
			}
		}

		if gate != nil {
			// Escalation gate returns (escalate, triggerReason) so the
			// audit record can carry the constitution's reason (leaf 03).
			escalate, escalateReason := gate(constitution, candidate)
			if escalate {
				// Escalate to plan signoff (tier-2 path): create a pending
				// plan and track it in ActivePlanIDs, without executing.
				ref, planErr := l.planWithResultTopic(ctx, candidate, resultTopicForTrigger(trigger.Source))
				if planErr != nil {
					logger.Error("tier3 escalation plan creation failed",
						"candidate", candidate.Title,
						"error", planErr)
					continue
				}
				if store != nil {
					if goal, err := l.lookupActiveGoal(ctx); err == nil && goal != nil {
						goal.AddActivePlan(ref.ID)
						updateErr := store.Update(ctx, goal)
						if updateErr != nil {
							logger.Warn("failed to track escalated plan in ActivePlanIDs",
								"plan_id", ref.ID, "error", updateErr)
						}
					}
				}
				// Leaf 03: persist an audit finding for the escalation so
				// `meept agents audit` surfaces it. plan_id references the
				// just-created pending plan; evidence carries the trigger
				// Reason. Non-fatal on error — escalation itself succeeded.
				if auditStore != nil {
					auditErr := auditStore.Create(ctx, AuditFinding{
						EmployeeID:   l.employeeID,
						PlanID:       ref.ID,
						Severity:     SeverityInfo,
						Checkpoint:   CheckpointPreExec,
						ViolatedRule: "escalation_trigger",
						Evidence:     fmt.Sprintf("candidate %q escalated: %s", candidate.Title, escalateReason),
					})
					if auditErr != nil {
						logger.Warn("tier3 escalation audit write failed (non-fatal)",
							"plan_id", ref.ID, "error", auditErr)
					}
				}
				logger.Info("tier3 candidate escalated to plan signoff",
					"plan_id", ref.ID,
					"candidate", candidate.Title)
				// Leaf 03: dedicated escalation counter.
				if emitMetricFn != nil {
					emitMetricFn("employee.tier3.escalated", 1, map[string]string{
						"employee_id": l.employeeID,
					})
				}
				emitInvocation("escalated")
				continue
			}
		}

		// Pure autonomy: execute immediately with system approval
		// (G3 auto-approval, same as tier-1).
		planRef := PlanRef{
			ID:          id.Generate(goalLoopIDPrefix),
			State:       "executing",
			Prompt:      candidate.Prompt,
			ApproverID:  "system",
			ResultTopic: resultTopicForTrigger(trigger.Source),
		}
		result, execErr := l.Execute(ctx, planRef)
		if execErr != nil {
			// Build a synthetic failure result so Reflect can track
			// the counter.
			result = &bot.BotExecutionResult{
				BotID:   l.employeeID,
				Success: false,
				Error:   execErr.Error(),
			}
		}
		if result != nil && result.Success {
			emitInvocation("success")
		} else {
			emitInvocation("failure")
		}

		if _, reflectErr := l.Reflect(ctx, planRef, result); reflectErr != nil {
			logger.Warn("tier3 reflect failed (non-fatal)", "error", reflectErr)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// ApproveAndExecute
// ---------------------------------------------------------------------------

// ApproveAndExecute is called when a plan is approved via signoff. It runs
// Execute + Reflect and updates the active Goal's health (spec line 295).
//
// G3: The planRef.ApproverID must match the employee's escalates_to or be
// "system". Execute refuses to run otherwise.
//
// G2: The plan is added to ActivePlanIDs during execution and removed after
// Reflect completes.
//
// The planRef must carry the ID of the approved plan. After execution, the
// plan ID is appended to PlanHistory (G4: ring-buffer capped).
func (l *GoalLoop) ApproveAndExecute(ctx context.Context, planRef PlanRef) (*bot.BotExecutionResult, GoalHealth, error) {
	l.mu.Lock()
	logger := l.logger
	store := l.goalStore
	l.mu.Unlock()

	// Set the active plan ID BEFORE execution so concurrent observers see the
	// correct in-flight plan (spec: record ActivePlanID during execution, not
	// after). G2: add to ActivePlanIDs.
	// NOTE: AddActivePlan has internal locking that is released before returning,
	// so store.Update (which calls goal.snapshot()) won't deadlock.
	if store != nil {
		if goal, lookupErr := l.lookupActiveGoal(ctx); lookupErr == nil && goal != nil {
			goal.AddActivePlan(planRef.ID)
			// Update store after releasing goal lock to prevent deadlock
			if updateErr := store.Update(ctx, goal); updateErr != nil {
				logger.Warn("failed to add active plan on goal",
					"goal_id", goal.ID, "plan_id", planRef.ID, "error", updateErr)
			}
		}
	}

	// Load the stamp persisted at round start. Do not call SetResultTopic:
	// a later bus event must not retarget this plan. An empty incoming
	// ref is a resume; a load miss uses employee.result.
	planRef = l.loadStampedResultTopic(ctx, planRef)

	result, err := l.Execute(ctx, planRef)
	if err != nil {
		// Build a synthetic failure result so Reflect can track the counter.
		result = &bot.BotExecutionResult{
			BotID:   l.employeeID,
			Success: false,
			Error:   err.Error(),
		}
	}

	health, reflectErr := l.Reflect(ctx, planRef, result)
	if reflectErr != nil {
		logger.Warn("approve-and-execute reflect failed (non-fatal)", "error", reflectErr)
	}

	// After Reflect completes (success OR failure), remove the plan from
	// active list and append to history (G2 + G4).
	// NOTE: Same lock ordering fix as above - release goal lock before store.Update.
	if store != nil {
		if goal, lookupErr := l.lookupActiveGoal(ctx); lookupErr == nil && goal != nil {
			goal.RemoveActivePlan(planRef.ID)
			goal.AppendHistory(planRef.ID)
			// Update store after releasing goal lock to prevent deadlock
			if updateErr := store.Update(ctx, goal); updateErr != nil {
				logger.Warn("failed to remove active plan on goal",
					"goal_id", goal.ID, "error", updateErr)
			}
		}
	}

	return result, health, nil
}

// ---------------------------------------------------------------------------
// Accessors
// ---------------------------------------------------------------------------

// ConsecutiveFailures returns the current consecutive-failure count. Safe for
// concurrent use.
func (l *GoalLoop) ConsecutiveFailures() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.consecutiveFailures
}

// ResetFailureCounter zeroes the consecutive-failure counter. Called when an
// operator manually resumes the employee.
func (l *GoalLoop) ResetFailureCounter() {
	l.mu.Lock()
	l.consecutiveFailures = 0
	l.mu.Unlock()
}

// LastAssessmentTime returns when Reflect last ran. Zero if never.
func (l *GoalLoop) LastAssessmentTime() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastAssessmentTime
}

// EmployeeID returns the owning employee's identifier.
func (l *GoalLoop) EmployeeID() string {
	return l.employeeID
}

// LastDecideSkip reports why the most recent Decide round was
// short-circuited (goal-completion finding #3), or nil when the round ran
// normally. Read by Manager.triggerViaGoalLoop after Decide so a
// cap-blocked trigger reports status "skipped" instead of "completed".
// Safe for concurrent use.
func (l *GoalLoop) LastDecideSkip() *DecideSkip {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastDecideSkip == nil {
		return nil
	}
	skip := *l.lastDecideSkip
	return &skip
}

// ---------------------------------------------------------------------------
// Prompt builders
// ---------------------------------------------------------------------------

// buildAssessUserPrompt constructs the user message for the ASSESS LLM call.
func buildAssessUserPrompt(c *Constitution, trigger TriggerEvent) string {
	var sb strings.Builder
	sb.WriteString("# employee constitution\n\n")
	sb.WriteString("**purpose:** " + c.Purpose + "\n")
	sb.WriteString("**role:** " + c.Role + "\n\n")

	if len(c.Constraints.Never) > 0 {
		sb.WriteString("## prohibitions\n")
		for _, n := range c.Constraints.Never {
			sb.WriteString("- " + n + "\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString("# trigger event\n\n")
	sb.WriteString("**source:** " + trigger.Source + "\n")
	if trigger.Topic != "" {
		sb.WriteString("**topic:** " + trigger.Topic + "\n")
	}
	sb.WriteString("**fired_at:** " + trigger.FiredAt.UTC().Format(time.RFC3339) + "\n")
	if len(trigger.Payload) > 0 {
		sb.WriteString("**payload:**\n")
		sb.WriteString(truncate(string(trigger.Payload), 4000))
		sb.WriteString("\n")
	}

	// Steer-of-episode (leaf 04, contract C5): a steer trigger renders the
	// user's steering text as a first-class instruction line so the assess
	// LLM re-routes the running episode. Empty content renders nothing (an
	// empty steer payload is never a dangling "User steering:").
	if trigger.Source == "steer" {
		var sp steerTriggerPayload
		if err := json.Unmarshal(trigger.Payload, &sp); err == nil && strings.TrimSpace(sp.Content) != "" {
			sb.WriteString("\n**User steering: " + sp.Content + "**\n")
		}
	}

	sb.WriteString("\n# task\n\n")
	sb.WriteString("Given the trigger and your constitution, what should you do? ")
	sb.WriteString("Return candidates as a JSON object of the form ")
	sb.WriteString(`{"candidates": [{"title": "...", "description": "...", "prompt": "..."}]}. `)
	sb.WriteString("If the payload above contains a direct instruction, return exactly ")
	sb.WriteString("one candidate whose prompt executes that instruction. Only when the ")
	sb.WriteString("trigger asks for nothing actionable return an empty candidates array.\n")
	return sb.String()
}

// buildReflectUserPrompt constructs the user message for the REFLECT LLM call.
func buildReflectUserPrompt(c *Constitution, result *bot.BotExecutionResult) string {
	var sb strings.Builder
	sb.WriteString("# execution outcome\n\n")
	if result == nil {
		sb.WriteString("(no result — execution returned nil)\n")
	} else {
		fmt.Fprintf(&sb, "**success:** %v\n", result.Success)
		fmt.Fprintf(&sb, "**tokens used:** %d\n", result.TokensUsed)
		fmt.Fprintf(&sb, "**duration:** %s\n", result.Duration)
		if result.Error != "" {
			sb.WriteString("**error:** " + result.Error + "\n")
		}
		if result.Output != "" {
			sb.WriteString("\n## output\n\n")
			sb.WriteString(truncate(result.Output, 4000))
			sb.WriteString("\n")
		}
	}

	if c != nil {
		sb.WriteString("\n# constitution reminder\n\n")
		sb.WriteString("**purpose:** " + c.Purpose + "\n")
		if len(c.Constraints.Never) > 0 {
			sb.WriteString("## prohibitions\n")
			for _, n := range c.Constraints.Never {
				sb.WriteString("- " + n + "\n")
			}
		}
	}

	sb.WriteString("\n# task\n\n")
	sb.WriteString("Assess the goal health based on this execution outcome. ")
	sb.WriteString("Return JSON with health (healthy/at_risk/broken) and reasoning.\n")
	return sb.String()
}

// ---------------------------------------------------------------------------
// Response parsers
// ---------------------------------------------------------------------------

// assessLLMResponse is the JSON schema expected from the ASSESS LLM call.
// Candidates is a pointer so a MISSING key (model answered with the wrong
// shape, e.g. {"action":"none"}) is distinguishable from an explicit empty
// array: a missing key is a parse failure (tier-1 fallback wraps the raw
// answer as a candidate) instead of a silent zero-candidate no-op.
type assessLLMResponse struct {
	Candidates *[]CandidatePlan `json:"candidates"`
}

// parseAssessResponse parses the LLM's JSON response from ASSESS. Returns
// (nil, error) on unparseable output — the caller handles the tier-1 fallback.
//
// Tolerance (live smoke defect 2026-10-25): small reflector models wrap the
// answer in code fences (any case), prefix it with prose ("Sure, here is my
// assessment: ..."), or return the candidate array bare instead of the
// {"candidates": [...]} envelope. All three shapes are extracted by scanning
// for the first balanced JSON span; strict whole-string unmarshal previously
// turned them into parse errors — and, for a wrong-but-valid-JSON shape
// missing the candidates key, into a silent zero-candidate no-op.
func parseAssessResponse(content string) ([]CandidatePlan, error) {
	content = strings.TrimSpace(content)
	// Strip markdown code fences if present (case-insensitive ```json / ```JSON).
	lowered := strings.ToLower(content)
	switch {
	case strings.HasPrefix(lowered, "```json"):
		content = content[len("```json"):]
	case strings.HasPrefix(lowered, "```"):
		content = content[3:]
	}
	content = strings.TrimSpace(content)
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	span, ok := extractFirstJSONSpan(content)
	if !ok {
		return nil, fmt.Errorf("parse assess response: no JSON object or array found in %d bytes", len(content))
	}
	raw := span

	// Bare-array tolerance: [{"title":...}, ...] without the envelope.
	if strings.HasPrefix(raw, "[") {
		var arr []CandidatePlan
		if err := json.Unmarshal([]byte(raw), &arr); err == nil {
			out := make([]CandidatePlan, len(arr))
			copy(out, arr)
			return out, nil
		}
		// fall through to the envelope error below
	}

	var parsed assessLLMResponse
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("parse assess response: %w", err)
	}
	if parsed.Candidates == nil {
		return nil, fmt.Errorf("parse assess response: JSON lacks the required \"candidates\" key")
	}
	// Defensive copy of candidates (avoid aliasing caller-visible slice).
	if len(*parsed.Candidates) == 0 {
		return []CandidatePlan{}, nil
	}
	out := make([]CandidatePlan, len(*parsed.Candidates))
	copy(out, *parsed.Candidates)
	return out, nil
}

// extractFirstJSONSpan returns the first balanced JSON value (object or
// array) found in s, as a substring. Braces/brackets inside JSON string
// literals are ignored via quote+escape tracking (quotes at depth 0 are
// prose and do not open a literal). Returns ok=false when no balanced span
// exists (e.g. pure prose, or truncated JSON that never closes).
func extractFirstJSONSpan(s string) (string, bool) {
	depth := 0
	start := -1
	inStr, esc := false, false
	for i := range s {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			switch c {
			case '\\':
				esc = true
			case '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			if depth > 0 {
				inStr = true
			}
		case '{', '[':
			if depth == 0 {
				start = i
			}
			depth++
		case '}', ']':
			// Well-formed JSON pairs every closer with an opener; a closer
			// at depth 0 is prose noise — ignore it and wait for a real
			// opening brace/bracket.
			if depth > 0 {
				depth--
				if depth == 0 {
					return s[start : i+1], true
				}
			}
		}
	}
	return "", false
}

// reflectLLMResponse is the JSON schema expected from the REFLECT LLM call.
type reflectLLMResponse struct {
	Health    string `json:"health"`
	Reasoning string `json:"reasoning"`
}

// parseReflectResponse parses the LLM's JSON response from REFLECT into a
// GoalHealth value.
func parseReflectResponse(content string) (GoalHealth, error) {
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var parsed reflectLLMResponse
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return GoalUnknown, fmt.Errorf("parse reflect response: %w", err)
	}
	health, err := ParseGoalHealth(parsed.Health)
	if err != nil {
		return GoalUnknown, fmt.Errorf("invalid health %q: %w", parsed.Health, err)
	}
	return health, nil
}

// ---------------------------------------------------------------------------
// Future-work notes
// ---------------------------------------------------------------------------

// Approval timeout (spec line 592): PlanCreator.CreatePlan accepts a context,
// so a context-based timeout can be applied at the call site. However, the
// approval_timeout semantics (auto-reject after N days with no human signoff)
// require a background sweeper job that checks plan age against the configured
// timeout. That sweeper is out of scope for Phase 3 — it belongs in the Plan
// signoff workflow itself (internal/plan). When implemented, the sweeper
// should:
//   1. Query plans in PendingApproval older than approval_timeout.
//   2. Call PlanManager.CancelPlan(ctx, planID, "approval timeout").
//   3. Mark the associated goal as at_risk via GoalStore.Update.
//   4. Write an audit finding at SeverityWarning with checkpoint=pre_exec.
