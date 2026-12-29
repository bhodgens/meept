package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
)

// Sentinel errors for ConductInterview failure paths. Callers use errors.Is
// to distinguish "no interview needed" from infrastructure failures.
var (
	ErrInterviewNotNeeded      = errors.New("interview not needed: ambiguity below threshold or no analysis")
	ErrInterviewNoRegistry     = errors.New("interview skipped: agent registry not available")
	ErrInterviewPlannerMissing = errors.New("interview skipped: planner agent not available")
	ErrInterviewGenerationFail = errors.New("interview skipped: LLM question generation failed")

	// ErrPlannerUnavailable marks a planner INFRASTRUCTURE failure (no
	// registry wired / no planner agent spec) as opposed to an LLM
	// output problem. Gate T8 (01-safety/05): an unavailable planner can
	// never produce a plan, so the decomposition lanes must fail the
	// task honestly instead of degrading to generic fallback steps that
	// "complete" with a deflection. Degradation to fallback steps stays
	// for real planner-output failures (parse/transport) only.
	ErrPlannerUnavailable = errors.New("planner agent unavailable")

	// ErrPlannerEmptyPlan is returned when the planner LLM parses cleanly but
	// produces zero steps. The empty-plan guard (issue #53 direction 3)
	// matches on this sentinel with errors.Is to route to the deterministic
	// single-step degradation or the honest failure — never the generic
	// fallback steps.
	ErrPlannerEmptyPlan = errors.New("planner returned empty plan")

	// ErrPlannerParse wraps every parse-failure kind from parsePlanOutput
	// ("no JSON found in planner output", "failed to parse plan JSON: ...")
	// while excluding ErrPlannerEmptyPlan (which parses cleanly). The
	// plan-repair retry (issue #58 capability 1) matches on this sentinel
	// with errors.Is so a single repair pass fires only on malformed output —
	// never on transport/agent failures from plannerLoop.RunOnce and never on
	// the empty-plan degradation path.
	ErrPlannerParse = errors.New("planner output failed to parse")
)

// errPlannerNoPlanNotArtifact is the honest-failure reason (issue #53
// direction 3, pin 2): the planner produced no plan and the task description
// does not carry a single concrete artifact action, so there is nothing to
// execute deterministically.
var ErrPlannerNoPlanNotArtifact = errors.New("planner produced no plan; not a single-artifact task")

// PlanRequest is the input to the strategic planner.
type PlanRequest struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
	Input     string `json:"input"`
	Intent    string `json:"intent"`

	// Compound support (Phase 3)
	IsCompound   bool   `json:"is_compound,omitempty"`
	CompoundType string `json:"compound_type,omitempty"`

	// PlanningContext carries verified context from a Prometheus-style interview.
	PlanningCtx *plan.PlanningContext `json:"planning_ctx,omitempty"`

	// TrueAnalysis carries IntentGate-style pre-classification analysis.
	TrueAnalysis *TrueIntentAnalysis `json:"true_analysis,omitempty"`

	// Mode is the complexity-routing mode from Thread D (direct/plan/spec_plan/
	// spec_pair). The strategic planner uses this to short-circuit planning for
	// "direct" mode or select the spec-plan template for "spec_plan".
	Mode string `json:"mode,omitempty"`

	// SessionContext carries the pre-rendered "Session execution context"
	// block for quick_plan mode (quickplan-mode leaf 02 / master Contract
	// 6): active plan (ID/title/state), open tracked tasks, and prior
	// quickplan waves in the conversation. Empty for other modes and when
	// the session carries no such evidence.
	SessionContext string `json:"session_context,omitempty"`

	// ExecutorModelRef is the executor model reference ("provider/model-id",
	// e.g. "local/lfm-8b-mlx-4bit") resolved for this dispatch (allotment
	// tree leaf 02). It rides the plan request so the plan can carry the
	// executor model identity downstream, where the tactical scheduler's
	// ContextWindowProvider resolves the ref to a concrete context window.
	// Resolution to a number happens in the provider, never here. Empty =
	// no explicit model directive; the daemon's default-model fallback
	// applies at resolution time.
	ExecutorModelRef string `json:"executor_model_ref,omitempty"`

	// AssignedAgent carries the client-specified executor override
	// (chat.request agent_id, researcher-extract e2e 2026-09-15). When
	// non-empty, synthesized steps are stamped with this agent so the
	// tactical scheduler dispatches to the requested specialist instead of
	// re-picking agents per step from the tool-hint table. Empty = no
	// override; per-step selection proceeds.
	AssignedAgent string `json:"assigned_agent,omitempty"`

	// IsReplan marks a plan request produced by the escalation/replan path
	// (ReplanFailedTask). Complexity evaluation (issue #58 capability 4)
	// treats it as an explicit complexity signal: a task that already ran
	// and failed once gets the richer Complex-tier planning treatment.
	IsReplan bool `json:"is_replan,omitempty"`

	// ReplanAttempt carries the task's escalation level at replan time,
	// read from the escalation_level key on task metadata (tiered-iteration
	// leaf 01: the escalation manager writes the level there, making task
	// metadata the single source of truth). attempt >= 2 forces TierComplex
	// in tierForRequest. 0 = not a replan or level unknown — callers must
	// never guess a count.
	ReplanAttempt int `json:"replan_attempt,omitempty"`

	// RequestModel carries the client's per-request model ref (chat.request
	// "model"; week bughunt 2026-09-17 F18). Pre-fix it was dropped at
	// publishPlanRequest, so async task dispatch served the turn on the
	// default/alias chain instead of the requested model. The strategic
	// planner applies it to specialist execution via the task's
	// model_override metadata — the same channel the dispatcher's parsed
	// user directives use, which AgentLoop consumes one-shot per task run.
	// Empty = no request-level model; unchanged behavior.
	RequestModel string `json:"request_model,omitempty"`

	// Difficulty carries the classified per-turn routing difficulty
	// (sovereign-router-parity leaf 07 / Contract C11, R7): the
	// dispatch's Intent projected through llm.DeriveDifficulty. It rides
	// the plan request the same lane as RequestModel and lands on the
	// task's turn_difficulty metadata, which the step-job processor arms
	// on the executing loop one-shot (ArmTurnDifficulty). 0 = the intent
	// produced no level (DeriveDifficulty never returns 0 for real
	// signals; 0 here means unclassified) = R7 inert on the async lane.
	Difficulty int `json:"difficulty,omitempty"`

	// Unattended carries the C6 unattended posture of a scheduler-stamped
	// dispatch (leaf 03-unattended-perms multi-lane follow-up): the same
	// lane as RequestModel/Difficulty. StrategicPlanner.Plan merges it
	// into the task's unattended_posture metadata — the channel the
	// step-job processor reads to arm the task-scoped loop one-shot, the
	// async twin of RouteToAgent's sync arm. nil = an interactive plan
	// request: no metadata block is written, the step loop stays
	// privileged exactly as before (D2).
	Unattended *tools.UnattendedPosture `json:"unattended_posture,omitempty"`

	// M6/D3 (2026-11-27): the AutoSeal field and its requiresApproval
	// bypass are DELETED. The lexical verdict died with f182dea6; the
	// handler producer died with the M6 follow-up. Approval posture is
	// intent-driven: TrueIntentAnalysis.ApprovalRequested parks the plan,
	// the plan-contract lanes (quick_plan / compound-oneshot, tree
	// 20261125-plan-contract-quickplan) execute.
}

// plannerStep is the JSON structure expected from the planner LLM output.
type plannerStep struct {
	Description string `json:"description"`
	ToolHint    string `json:"tool_hint,omitempty"`
	DependsOn   []int  `json:"depends_on,omitempty"` // 0-indexed sequence references
}

// plannerOutput is the structured JSON output from the planner agent.
type plannerOutput struct {
	Steps []plannerStep `json:"steps"`
}

// PlanPhaseSpec is a planner-declared phase. Distinct from plan.PlanPhase
// (the persisted record) — this is the LLM's output shape before
// validation/persistence.
type PlanPhaseSpec struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Steps       []plannerStep `json:"steps"`
	Produces    []Artifact    `json:"produces"`
	Consumes    []Artifact    `json:"consumes"`
	DependsOn   []int         `json:"depends_on,omitempty"`
}

// plannerPhaseOutput is the JSON envelope returned by the multi-phase planner
// LLM call. parsePhaseOutput unmarshals into this, then runs validation and
// repair passes.
type plannerPhaseOutput struct {
	Phases []PlanPhaseSpec `json:"phases"`
}

const interviewAmbiguityThreshold = 0.6

// quickPlanUpgradeInstruction is appended to the quickplan planner prompt
// alongside the Session execution context block (quickplan-mode leaf 02 /
// master Contract 6). One-way: session evidence upgrades to quickplan;
// absence never downgrades an explicit quickplan.
const quickPlanUpgradeInstruction = `If the session shows an active plan or open tracked tasks, treat ` +
	`code/git-classified requests as continuations of that flow (quickplan ` +
	`execution) rather than fresh single-intent work. One-way: session ` +
	`evidence upgrades to quickplan; absence never downgrades an explicit ` +
	`quickplan.`

// StrategicPlanner decomposes tasks into steps using an LLM planner agent.
type StrategicPlanner struct {
	registry    *AgentRegistry
	taskStore   *task.Store
	stepStore   *task.StepStore
	bus         *bus.MessageBus
	logger      *slog.Logger
	pairManager *PairManager
	routing     *RoutingTable

	// mu serializes the interview-seam fields below (leaf 04): the sink
	// setter runs at daemon wiring time while DeliverInterviewAnswer and
	// the pause-point park run on orchestrator goroutines.
	mu sync.Mutex
	// interviewMessageSink persists interview questions as a session
	// message (leaf 04). Wired via SetInterviewMessageSink; nil =
	// persistence disabled (pause still parks).
	interviewMessageSink InterviewMessageSink
	// interviewWaiters parks unresolved interviews by task id, keyed for
	// the handler's conversation-scoped answer lookup. nil = none.
	interviewWaiters map[string]*interviewWaiter

	maxPlanSteps          int
	plannerTimeout        time.Duration
	approvalStepThreshold int
	simpleInputMaxChars   int
	pairInputMinChars     int
	interviewAmbiguity    float64
	metricsStore          *metrics.Store
	templateLoader        *plannerTemplateLoader
	maxPhases             int
	maxStepsPerPhase      int
	planPhaseSink         func(taskID string, phases []PlanPhaseSpec)
	planCompilerEnabled   bool
	// turnLivenessTouch is the C7 activity heartbeat (01-safety/04):
	// draft/seal/approval activity Touches the tracked turn via this
	// registry-edge seam. Set via SetTurnLivenessTouch; nil = no heartbeat.
	turnLivenessTouch func(taskID string)
	// TierComplex critique loop (tiered-iteration leaf 02). selfSealEnabled
	// gates the autonomous seal (plans.self_seal_enabled, default false —
	// ships dark); maxCritiqueRounds caps the draft-critique-refine rounds
	// (plans.complex_max_critique_rounds, default 2). Set via
	// SetSelfSealEnabled / SetCritiqueMaxRounds.
	selfSealEnabled   bool
	maxCritiqueRounds int
	// Dependency-cascade producer seam (issue #272): when RejectPlan
	// rejects a blocker, this func parks its still-PENDING dependent tasks
	// at StateBlocked. Wired by the daemon to the tactical scheduler's
	// blockPendingDependents AFTER both components exist; nil = no
	// dependents listing (legacy behavior — rejection still succeeds).
	depCascadeFunc func(blockerTaskID, reason string)
	// critiqueToolRegistry, when non-nil, feeds the tool-coverage
	// pre-check (leaf 03 ValidateToolHints). Same *tools.Registry the
	// daemon wires SetValidToolNames with; nil disables the check.
	critiqueToolRegistry *tools.Registry
	// critiqueChatter, when non-nil, is the raw LLM chatter the critique
	// loop's draft/critic/revise calls use instead of the planner agent
	// loop (reply-guard shaping is for user-facing replies, not
	// machine-to-machine plan documents). Test seam + future
	// dedicated-critic slot; nil = planner loop.
	critiqueChatter llm.Chatter
	// interviewOptionGates gates contract C8 (fresh-context-critic plan
	// leaf 06): when true, the interview parse also accepts option-shaped
	// questions (mechanism / trade_off / failure_condition, max 3
	// options, a recommended key drops the question) into a PARALLEL
	// OptionQuestions field, and the question-generation prompt allows
	// unranked options. Default false - ships dark; the string-question
	// path is byte-identical either way. Set via SetInterviewOptionGates.
	interviewOptionGates bool
	// freshCriticEnabled gates contract C3 (fresh-context-critic plan
	// leaf 02): when true, critique-loop round 1 runs on an isolated
	// child AgentLoop (no tools, no transcript) instead of the planner
	// loop. Default false - ships dark; the flag-off critic path is
	// byte-identical to the tiered-iteration loop. Set via
	// SetFreshCriticEnabled.
	freshCriticEnabled bool
	// criticChatter, when non-nil, is the round-1 fresh-critic child's
	// chatter (the "critic_model" slot, contract C2). Nil = the planner
	// chatter is allowed for round 1 only. Set via SetCriticChatter.
	criticChatter llm.Chatter
	// hostileCriticEnabled gates the hostile second pass (fresh-context-critic
	// plan leaf 03, contract C5): when true, the critique loop may run a
	// SECOND hostile child reader after round 1 - still only when the C5 gate
	// fully holds (hostile chatter wired AND a different model than the
	// planner). Default false - ships dark; the flag-off loop is
	// byte-identical. Set via SetHostileCriticEnabled.
	hostileCriticEnabled bool
	// hostileCriticChatter, when non-nil, is the hostile pass's own chatter
	// (the "hostile_critic_model" slot, contract C2). Nil = the pass is
	// SKIPPED (C5 no_model); it never falls back onto the planner chatter or
	// the round-1 critic chatter. Set via SetHostileCriticChatter.
	hostileCriticChatter llm.Chatter
	// validToolNames, when non-empty, gates parsePlanOutput's tool_hint
	// passthrough: hints outside the set are dropped (with a Warn) so the
	// executor's tool-hint table picks instead. Empty/nil = legacy behavior
	// (validation skipped). Guarded by validToolNamesMu; set via
	// SetValidToolNames.
	validToolNames   map[string]bool
	validToolNamesMu sync.RWMutex
	// interviewProbe, when non-nil, is invoked immediately before
	// ConductInterview. Test seam only — lets the interview-gate test
	// observe the call without an LLM.
	interviewProbe func()
	// piiMask is the session-scoped PII mask lane applied to user-derived
	// plan content before the critique loop's raw-chatter side send
	// (finding C21: the main-turn mask in loop.go never reaches this
	// send). Nil = masking disabled, byte-identical. Set via
	// SetPiiMaskHook. Session scope resolves through the planner loop's
	// sessionID at call time.
	piiMask *PiiRestoreHook
}

// StrategicPlannerConfig holds configuration for the strategic planner.
type StrategicPlannerConfig struct {
	Registry       *AgentRegistry
	TaskStore      *task.Store
	StepStore      *task.StepStore
	Bus            *bus.MessageBus
	Logger         *slog.Logger
	PairManager    *PairManager
	Routing        *RoutingTable
	MaxPlanSteps   int
	PlannerTimeout time.Duration
	// ApprovalStepThreshold is the minimum number of planned steps that
	// triggers the approval gate (even without an interview). 0 (or
	// negative) DISABLES the complexity gate; the default of 5 lives in
	// config.DefaultConfig (wired via OrchestratorConfig), not in the
	// constructor -- defaulting here would clamp an explicit 0 back to 5.
	ApprovalStepThreshold int
	// SimpleInputMaxChars is the threshold below which a request is
	// considered "simple" and may skip LLM decomposition. Defaults to 100.
	SimpleInputMaxChars int
	// PairInputMinChars is the threshold above which code/debug requests
	// are routed to pair sessions. Defaults to 200.
	PairInputMinChars int
	// InterviewAmbiguity overrides the hardcoded threshold (default 0.6).
	// 0 means use the default.
	InterviewAmbiguity float64
	// MetricsStore, when non-nil, receives planner outcome metrics.
	MetricsStore *metrics.Store
	// TemplateLoader, if non-nil, supplies markdown-overridable planner
	// prompts. If nil, the planner constructs a default loader.
	TemplateLoader *plannerTemplateLoader
	// MaxPhases caps the number of phases the multi-phase planner may
	// produce. Defaults to 12 when <= 0.
	MaxPhases int
	// MaxStepsPerPhase caps the number of steps per phase in multi-phase
	// planning. Defaults to 8 when <= 0.
	MaxStepsPerPhase int
	// PlanPhaseSink, when non-nil, receives the planner's phase declarations
	// for persistence (e.g., writing to plan.Store). Called after a
	// successful planMultiPhase decomposition.
	PlanPhaseSink func(taskID string, phases []PlanPhaseSpec)
}

// NewStrategicPlanner creates a new strategic planner.
func NewStrategicPlanner(cfg StrategicPlannerConfig) *StrategicPlanner {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.MaxPlanSteps <= 0 {
		cfg.MaxPlanSteps = 10
	}
	if cfg.PlannerTimeout <= 0 {
		cfg.PlannerTimeout = 120 * time.Second
	}
	// ApprovalStepThreshold: 0 (or negative) DISABLES the complexity gate
	// (06-planning/03). The default of 5 lives in config.DefaultConfig as
	// orchestrator.task_approval_step_threshold; defaulting here would
	// clamp an explicit 0 back to 5 and make the gate undeletable.
	if cfg.SimpleInputMaxChars <= 0 {
		cfg.SimpleInputMaxChars = 100
	}
	if cfg.PairInputMinChars <= 0 {
		cfg.PairInputMinChars = 200
	}
	if cfg.MaxPhases <= 0 {
		cfg.MaxPhases = 12
	}
	if cfg.MaxStepsPerPhase <= 0 {
		cfg.MaxStepsPerPhase = 8
	}
	if cfg.Routing == nil {
		cfg.Routing = NewDefaultRoutingTable()
	}

	// InterviewAmbiguity: 0 falls back to the legacy const (backward compat
	// for callers that don't pass the value via config).
	interviewAmb := cfg.InterviewAmbiguity
	if interviewAmb == 0 {
		interviewAmb = interviewAmbiguityThreshold
	}

	sp := &StrategicPlanner{
		registry:              cfg.Registry,
		taskStore:             cfg.TaskStore,
		stepStore:             cfg.StepStore,
		bus:                   cfg.Bus,
		logger:                cfg.Logger,
		pairManager:           cfg.PairManager,
		routing:               cfg.Routing,
		maxPlanSteps:          cfg.MaxPlanSteps,
		plannerTimeout:        cfg.PlannerTimeout,
		approvalStepThreshold: cfg.ApprovalStepThreshold,
		simpleInputMaxChars:   cfg.SimpleInputMaxChars,
		pairInputMinChars:     cfg.PairInputMinChars,
		interviewAmbiguity:    interviewAmb,
		metricsStore:          cfg.MetricsStore,
		templateLoader:        cfg.TemplateLoader,
		maxPhases:             cfg.MaxPhases,
		maxStepsPerPhase:      cfg.MaxStepsPerPhase,
		planPhaseSink:         cfg.PlanPhaseSink,
	}
	if sp.templateLoader == nil {
		sp.templateLoader = newPlannerTemplateLoader()
		sp.templateLoader.fallbacks["planner/decompose.md"] = defaultDecomposeFallback()
		sp.templateLoader.fallbacks["planner/interview.md"] = defaultInterviewFallback()
		sp.templateLoader.fallbacks["planner/decompose_spec.md"] = defaultDecomposeSpecFallback()
	}
	return sp
}

// SetDepCascadeFunc arms the dependency-cascade producer seam (issue #272):
// the daemon wires the tactical scheduler's blockPendingDependents here once
// both components exist, so RejectPlan parks a rejected blocker's still-
// PENDING dependent tasks at StateBlocked. Nil (never armed) = legacy
// behavior — rejection proceeds without a dependents listing. Nil-guarded
// per the repo's setter convention.
func (sp *StrategicPlanner) SetDepCascadeFunc(fn func(blockerTaskID, reason string)) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.depCascadeFunc = fn
}

// SetValidToolNames installs the set of tool names the planner is allowed to
// emit in step tool_hint fields (issue #58 capability 3). When the set is
// non-empty, parsePlanOutput drops unknown hints (with a Warn) so the
// executor's tool-hint table picks instead of routing on a hallucinated
// hint; a nil or empty set skips validation entirely (legacy behavior).
// Nil-guarded: a nil receiver or nil map is a no-op.
func (sp *StrategicPlanner) SetValidToolNames(names map[string]bool) {
	if sp == nil || names == nil {
		return
	}
	sp.validToolNamesMu.Lock()
	defer sp.validToolNamesMu.Unlock()
	sp.validToolNames = maps.Clone(names)
}

// validateToolHint applies the valid-tool-name gate to a single planner-
// emitted hint. Empty hints pass through unchanged (absence of a hint is not
// an error), and an unset/empty valid set skips validation (legacy behavior).
// A hint that resolves through the dialect table (config.ToolHintAgent:
// "code", "debug", "json", ...) is VALID even when it is not a literal tool
// name — those hints are the executor's routing vocabulary, and nulling them
// (the 2026-09-30 e2e finding) silently disabled every downstream
// tool-hint consumer including the output-filter chain's
// filtersEnabledFor gate.
func (sp *StrategicPlanner) validateToolHint(taskID, hint string) string {
	if hint == "" {
		return ""
	}
	if _, isDialect := config.ToolHintAgent(hint); isDialect {
		return hint
	}
	sp.validToolNamesMu.RLock()
	valid := sp.validToolNames
	sp.validToolNamesMu.RUnlock()
	if len(valid) == 0 {
		// Validation skipped: no valid-name set was wired.
		return hint
	}
	if valid[hint] {
		return hint
	}
	sp.logger.Warn("planner emitted unknown tool_hint",
		"task_id", taskID,
		"hint", hint,
	)
	return ""
}

// hintResearchVerbRe / hintWebEvidenceRe detect a research-shaped step
// description (02-routing/01, gate T2): a research operation verb plus
// web-oriented evidence. Both must fire -- "implement the research
// module" is code work, not a web-research step.
var hintResearchVerbRe = regexp.MustCompile(`(?i)\b(?:research|investigate|investigating|look up|browse)\b`)
var hintWebEvidenceRe = regexp.MustCompile(`(?i)\b(?:web|website|online|internet|https?|release notes|documentation|docs|news)\b`)

// fitToolHint validates a planner hint against the executor's capability
// fit (20261119-usability-remediation 02-routing/01, audit-routing R4/R6).
// A research-shaped step whose hint routes to an agent WITHOUT web_fetch
// (the coder) is remapped through the authoritative hint table
// (config.ToolHintAgent: research -> researcher) and a routing.warning
// mismatch event is published -- never a silent coder-without-web_fetch.
// Capability ground truth is the registry's AgentSpec (AGENT.md tools);
// when no registry is wired the mismatch cannot be confirmed, so the
// remap still fires WITH the explicit warning (observable, never silent).
// Capability-matched hints pass through byte-identical.
func (sp *StrategicPlanner) fitToolHint(taskID, description, hint string) string {
	if hint == "" {
		return hint
	}
	if !hintResearchVerbRe.MatchString(description) || !hintWebEvidenceRe.MatchString(description) {
		return hint
	}
	agentID, ok := config.ToolHintAgent(hint)
	if !ok {
		return hint
	}
	if sp.registry != nil {
		if spec, found := sp.registry.GetSpec(agentID); found && spec.HasTool("web_fetch") {
			// Executor already carries the capability: no remap, no warning.
			return hint
		}
	}
	researchAgent, ok := config.ToolHintAgent("research")
	if !ok {
		return hint
	}
	sp.logger.Warn("planner tool_hint capability mismatch: research-shaped step routed to agent without web_fetch",
		"task_id", taskID,
		"hint", hint,
		"agent_id", agentID,
		"remapped_hint", "research",
		"remapped_agent", researchAgent,
	)
	sp.publishEvent("routing.warning", map[string]any{
		"task_id":        taskID,
		"hint":           hint,
		"agent_id":       agentID,
		"reason":         "hint_capability_mismatch",
		"required_tool":  "web_fetch",
		"remapped_hint":  "research",
		"remapped_agent": researchAgent,
	})
	return "research"
}

// ConductInterview determines whether an interview is needed for the given plan
// request. If the TrueAnalysis indicates high ambiguity or broad scope, it uses
// the LLM to generate targeted interview questions. If interview answers are
// already present, it marks the interview as completed and returns.
//
// Returns a PlanningContext that may or may not have InterviewCompleted set to true.
// If the interview is incomplete, the caller should present the questions to the
// user and re-invoke ConductInterview once answers are collected.
func (sp *StrategicPlanner) ConductInterview(ctx context.Context, req PlanRequest) (*plan.PlanningContext, error) {
	// If we already have interview answers, mark as completed and return.
	if req.PlanningCtx != nil && len(req.PlanningCtx.InterviewAnswers) > 0 {
		req.PlanningCtx.InterviewCompleted = true
		sp.logger.Info("Interview completed with answers",
			"task_id", req.TaskID,
			"answer_count", len(req.PlanningCtx.InterviewAnswers),
		)
		return req.PlanningCtx, nil
	}

	// Skip interview if no true analysis or ambiguity is below threshold.
	if req.TrueAnalysis == nil {
		return nil, ErrInterviewNotNeeded
	}
	ambiguityThreshold := sp.interviewAmbiguity
	if ambiguityThreshold == 0 {
		ambiguityThreshold = interviewAmbiguityThreshold
	}
	if req.TrueAnalysis.Ambiguity < ambiguityThreshold && req.TrueAnalysis.Scope != "broad" {
		sp.logger.Debug("Skipping interview: low ambiguity",
			"task_id", req.TaskID,
			"ambiguity", req.TrueAnalysis.Ambiguity,
			"scope", req.TrueAnalysis.Scope,
		)
		return nil, ErrInterviewNotNeeded
	}

	// Need to generate interview questions. Get the planner agent.
	if sp.registry == nil {
		sp.logger.Warn("Agent registry not available for interview, skipping",
			"task_id", req.TaskID,
		)
		return nil, ErrInterviewNoRegistry
	}
	plannerLoop, err := sp.registry.Get(config.AgentIDPlanner)
	if err != nil {
		sp.logger.Warn("Planner agent not available for interview, skipping",
			"task_id", req.TaskID,
			"error", err,
		)
		return nil, ErrInterviewPlannerMissing
	}

	// Build the list of identified ambiguities.
	ambiguityList := "none"
	if len(req.TrueAnalysis.SuggestedQuestions) > 0 {
		ambiguityList = strings.Join(req.TrueAnalysis.SuggestedQuestions, "; ")
	}

	prompt, renderErr := sp.templateLoader.render("planner/interview.md", map[string]any{
		"Request":     req.Input,
		"Goal":        req.TrueAnalysis.Goal,
		"Ambiguity":   req.TrueAnalysis.Ambiguity,
		"Scope":       req.TrueAnalysis.Scope,
		"Category":    req.TrueAnalysis.Category,
		"Confidence":  req.TrueAnalysis.Confidence,
		"Ambiguities": ambiguityList,
	})
	if renderErr != nil {
		return nil, fmt.Errorf("render interview template: %w", renderErr)
	}
	// C8 (fresh-context-critic leaf 06): the option-gate instruction is
	// appended ONLY when interview_option_gates is on - flag off the
	// prompt is byte-identical to today. The template files themselves are
	// untouched (some are C10-adjacent; the flag is a planner-only
	// behavior).
	if gatesLine := interviewOptionGatePromptLine(sp.interviewOptionGatesFlag()); gatesLine != "" {
		prompt = prompt + "\n\n" + gatesLine
	}

	interviewCtx, cancel := context.WithTimeout(ctx, sp.plannerTimeout)
	defer cancel()

	conversationID := fmt.Sprintf("interview-%s-%s", req.TaskID, id.Generate(""))
	output, err := plannerLoop.RunOnce(interviewCtx, prompt, conversationID)
	if err != nil {
		sp.logger.Warn("Interview question generation failed, skipping",
			"task_id", req.TaskID,
			"error", err,
		)
		return nil, ErrInterviewGenerationFail
	}

	parseResult := sp.parseInterviewOutput(output)
	questions := parseResult.Questions
	if len(questions) == 0 {
		// Fallback to suggested questions from TrueAnalysis if LLM failed to produce JSON.
		if len(req.TrueAnalysis.SuggestedQuestions) > 0 {
			questions = req.TrueAnalysis.SuggestedQuestions
		} else {
			questions = []string{"Could you provide more details about what you'd like to accomplish?"}
		}
	}

	// Cap to 4 questions.
	if len(questions) > 4 {
		questions = questions[:4]
	}

	pctx := &plan.PlanningContext{
		InterviewQuestions: questions,
		InterviewCompleted: false,
		TrueGoal:           req.TrueAnalysis.Goal,
		Ambiguities:        req.TrueAnalysis.SuggestedQuestions,
	}
	// C8 (fresh-context-critic leaf 06): the parallel option-question
	// slice. Empty when the flag is off or the model emitted no
	// option-shaped entries; the legacy string slice above is unchanged.
	// NOTE: PlanningContext (internal/plan) is outside this leaf's file
	// ownership, so OptionQuestions is carried on the parse result here
	// rather than on PlanningContext; leaf 07 wiring can thread it from
	// parseInterviewOutput.
	_ = parseResult.OptionQuestions

	sp.logger.Info("Interview questions generated",
		"task_id", req.TaskID,
		"question_count", len(questions),
		"ambiguity", req.TrueAnalysis.Ambiguity,
	)

	sp.recordMetric("strategic_planner.interview_triggered", 1, nil)

	return pctx, nil
}

// parseInterviewQuestions extracts question strings from the LLM interview output.
func (sp *StrategicPlanner) parseInterviewQuestions(output string) []string {
	jsonStr := ExtractJSON(output)
	if jsonStr == "" {
		return nil
	}

	var result struct {
		Questions []string `json:"questions"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &result); err != nil {
		sp.logger.Warn("Failed to parse interview questions JSON", "error", err)
		return nil
	}
	return result.Questions
}

// InterviewOption is one unranked option on an interview question
// (contract C8, fresh-context-critic plan leaf 06).
type InterviewOption struct {
	Mechanism        string `json:"mechanism"`
	TradeOff         string `json:"trade_off"`
	FailureCondition string `json:"failure_condition"`
}

// InterviewOptionQuestion is an interview question that carries up to
// three unranked options. There is intentionally NO Recommended field:
// a question whose JSON carries a recommended key is a parse error for
// that question and is dropped, never defaulted.
type InterviewOptionQuestion struct {
	Question string            `json:"question"`
	Options  []InterviewOption `json:"options"` // len 1..3 when the flag is on
}

// SetInterviewOptionGates gates contract C8 (plans.interview_option_gates,
// default false - ships dark). Threaded from daemon.go next to
// SetSelfSealEnabled. Nil-guarded per the repo's setter convention.
func (sp *StrategicPlanner) SetInterviewOptionGates(enabled bool) {
	if sp == nil {
		return
	}
	sp.interviewOptionGates = enabled
}

// interviewOptionGatesFlag reads the C8 flag nil-safely.
func (sp *StrategicPlanner) interviewOptionGatesFlag() bool {
	if sp == nil {
		return false
	}
	return sp.interviewOptionGates
}

// interviewOptionGateMaxOptions caps the options per option question.
const interviewOptionGateMaxOptions = 3

// interviewOptionGatePromptLine is the C8 instruction appended to the
// question-generation prompt when interview_option_gates is on. Flag off
// returns "" so the prompt stays byte-identical to today.
func interviewOptionGatePromptLine(enabled bool) string {
	if !enabled {
		return ""
	}
	return "When a design choice has more than one defensible answer, emit up to three options. Do not rank them. Do not mark a recommended option. Each option names mechanism, trade_off, and failure_condition."
}

// interviewParseResult is the interview output parse result. Questions is
// today's legacy string slice (unchanged shape; existing callers keep
// compiling). OptionQuestions is the PARALLEL C8 slice: empty when the
// flag is off or the model emitted no option-shaped entries. The
// plan.PlanningContext struct lives in internal/plan (outside this leaf's
// file ownership), so the parallel field lives here with the parser.
type interviewParseResult struct {
	Questions       []string
	OptionQuestions []InterviewOptionQuestion
}

// interviewOutputEnvelope mirrors the interview reply envelope: entries are
// either legacy strings or C8 option objects.
type interviewOutputEnvelope struct {
	Questions []json.RawMessage `json:"questions"`
}

// interviewOptionEntry is one C8 option-shaped entry. Recommended is
// decoded ONLY to detect and reject it - it never selects anything.
type interviewOptionEntry struct {
	Question    string            `json:"question"`
	Options     []InterviewOption `json:"options"`
	Recommended json.RawMessage   `json:"recommended"`
}

// ParseInterviewQuestions is the exported parse seam for the interview
// string-question path. It returns today's string slice: flag off it is
// parseInterviewQuestions byte-identical; flag on, string entries land
// here and option-shaped entries never leak into the string slice.
func (sp *StrategicPlanner) ParseInterviewQuestions(output string) []string {
	return sp.parseInterviewOutput(output).Questions
}

// ParseInterviewOptionQuestions parses C8 option-shaped questions
// ({"question": "...", "options": [{"mechanism","trade_off","failure_condition"}]})
// from the interview output. Nil when the flag is off. A question
// carrying a recommended key is dropped, never defaulted. Options are
// capped at 3 (a 4th is truncated). String entries produce nothing here -
// they belong to the legacy slice.
func (sp *StrategicPlanner) ParseInterviewOptionQuestions(output string) []InterviewOptionQuestion {
	return sp.parseInterviewOutput(output).OptionQuestions
}

// parseInterviewOutput parses the interview reply into the legacy string
// slice and the parallel C8 option-question slice. Flag off, it is the
// legacy parseInterviewQuestions path byte-identical and OptionQuestions
// stays empty. Flag on, the envelope is decoded entry-by-entry: string
// entries go to Questions, option objects go to OptionQuestions (a
// recommended key drops that question; options cap at 3).
func (sp *StrategicPlanner) parseInterviewOutput(output string) interviewParseResult {
	if !sp.interviewOptionGatesFlag() {
		return interviewParseResult{Questions: sp.parseInterviewQuestions(output)}
	}

	result := interviewParseResult{Questions: []string{}}
	jsonStr := ExtractJSON(output)
	if jsonStr == "" {
		return result
	}

	var envelope interviewOutputEnvelope
	if err := json.Unmarshal([]byte(jsonStr), &envelope); err != nil {
		sp.logger.Warn("Failed to parse interview questions JSON", "error", err)
		return result
	}

	for _, raw := range envelope.Questions {
		var entry interviewOptionEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			// Not an object: a legacy string entry.
			var s string
			if strErr := json.Unmarshal(raw, &s); strErr == nil {
				result.Questions = append(result.Questions, s)
			}
			continue
		}
		if len(entry.Recommended) > 0 {
			// A recommended key is a parse error for that question:
			// dropped, not defaulted.
			sp.logger.Warn("Interview option question carries a recommended key; dropping question",
				"question", entry.Question,
			)
			continue
		}
		if entry.Question == "" || len(entry.Options) == 0 {
			continue
		}
		if len(entry.Options) > interviewOptionGateMaxOptions {
			entry.Options = entry.Options[:interviewOptionGateMaxOptions]
		}
		result.OptionQuestions = append(result.OptionQuestions, InterviewOptionQuestion{
			Question: entry.Question,
			Options:  entry.Options,
		})
	}
	if len(result.Questions) == 0 {
		result.Questions = nil
	}
	return result
}

// turnLoopStamps is the per-turn loop stamp block (issue #324): the
// request-model override, the classified turn difficulty, and the C6
// unattended posture — the three fields that arm the executing loop via
// the task's metadata channel (model_override / turn_difficulty /
// unattended_posture). ONE type, ONE toMetadata implementation: every
// producer (StrategicPlanner.Plan's merge, the approval-resume re-publish,
// the park-time capture) rides this shape, so the lanes cannot drift the
// block's field names, key spellings, or validity guards again — the
// drift WAS the bug class (a parked quick_plan contract resumed via
// planApproveResumer previously re-published with no posture/model at
// all).
type turnLoopStamps struct {
	// RequestModel is the client's per-request model ref (F18 channel).
	RequestModel string
	// Difficulty is the frozen C11 DeriveDifficulty level (R7 channel);
	// <= 0 = unclassified = inert.
	Difficulty int
	// Unattended is the scheduler-stamped C6 posture (nil = interactive).
	Unattended *tools.UnattendedPosture
}

// isZero reports whether the block would write nothing: the interactive
// posture (D2) — callers skip the metadata round-trip entirely so the
// task row stays byte-identical.
func (s turnLoopStamps) isZero() bool {
	return s.RequestModel == "" && s.Difficulty <= 0 &&
		(s.Unattended == nil || s.Unattended.Source == "")
}

// toMetadata merges the stamps into meta (in place; meta may be nil) and
// returns it. The guards are the single source of truth for every writer
// of this block:
//   - model_override: written only when no parsed user-directive override
//     is already present (the directive is the more specific instruction);
//   - turn_difficulty: written only when a level was classified (> 0);
//   - unattended_posture: written only for a stamped posture with a
//     Source; nested block shape is the reader contract in
//     UnattendedPostureFromTaskMetadata.
func (s turnLoopStamps) toMetadata(meta map[string]any) map[string]any {
	if meta == nil {
		meta = map[string]any{}
	}
	if s.RequestModel != "" {
		if _, hasDirective := meta["model_override"]; !hasDirective {
			meta["model_override"] = s.RequestModel
		}
	}
	if s.Difficulty > 0 {
		meta["turn_difficulty"] = s.Difficulty
	}
	if s.Unattended != nil && s.Unattended.Source != "" {
		meta["unattended_posture"] = map[string]any{
			"source":       s.Unattended.Source,
			"job_id":       s.Unattended.JobID,
			"permission":   s.Unattended.Permission,
			"session_root": s.Unattended.SessionRoot,
		}
	}
	return meta
}

// stampsFromPlanRequest projects a PlanRequest's stamp fields onto the
// shared block shape (the same three channels RequestModel/Difficulty/
// Unattended ride to reach Plan's merge site).
func stampsFromPlanRequest(req PlanRequest) turnLoopStamps {
	return turnLoopStamps{
		RequestModel: req.RequestModel,
		Difficulty:   req.Difficulty,
		Unattended:   req.Unattended,
	}
}

// requestModelDispatchCtxKey holds the client's per-request model ref on
// the dispatch ctx — the twin of unattendedDispatchCtxKey (the lanes that
// never build a DispatchResult carrying RequestModel, e.g. the parked
// quick_plan contract, capture it from the ctx at park time, issue #324).
type requestModelDispatchCtxKey struct{}

// ContextWithRequestModelForDispatch stamps the per-request model ref
// onto the dispatch ctx. An empty ref is not a stamp: ctx comes back
// unchanged (interactive/default-model lane, byte-identical).
func ContextWithRequestModelForDispatch(ctx context.Context, modelRef string) context.Context {
	if ctx == nil || modelRef == "" {
		return ctx
	}
	return context.WithValue(ctx, requestModelDispatchCtxKey{}, modelRef)
}

// RequestModelFromDispatchContext reads the model ref stamped by
// ContextWithRequestModelForDispatch. ok=false for every unstamped ctx.
func RequestModelFromDispatchContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	m, ok := ctx.Value(requestModelDispatchCtxKey{}).(string)
	if !ok || m == "" {
		return "", false
	}
	return m, true
}

// captureTurnStampsForDispatch builds the stamp block from a live
// dispatch: the posture and request-model ride the dispatch ctx (both
// threaded by the handler / ClassifyAndRoute), and the difficulty is the
// same frozen DeriveDifficulty projection publishPlanRequest uses — so a
// park-time capture and an original async dispatch record identical
// values.
func captureTurnStampsForDispatch(ctx context.Context, intent *Intent, inputLen int) turnLoopStamps {
	s := turnLoopStamps{
		Difficulty: llm.DeriveDifficulty(intent.SuggestedMode, intent.RequiresPlanning, inputLen),
	}
	if m, ok := RequestModelFromDispatchContext(ctx); ok {
		s.RequestModel = m
	}
	if p, ok := UnattendedPostureFromDispatchContext(ctx); ok {
		s.Unattended = &p
	}
	return s
}

// parkedTurnStamp is a captured stamp block plus its park time (the
// eviction order for the bounded dispatcher-side park record).
type parkedTurnStamp struct {
	stamps   turnLoopStamps
	parkedAt time.Time
}

// maxParkedTurnStamps bounds the never-approved-park leak: an approval
// that never arrives leaves at most this many records behind, oldest
// first evicted. Parked quick_plan contracts are operator-paced; 256
// concurrent parks is far past any real deployment.
const maxParkedTurnStamps = 256

// recordParkedTurnStamps stores the dispatch's stamp block for a plan
// row that just parked behind the approval gate (issue #324). Consumed
// once by takeParkedTurnStamps on the approve resume. In-memory by
// design (the plan package owns the row and carries no stamps column): a
// daemon restart before the operator approves loses the record and the
// resume degrades to today's derived-difficulty-only shape, never to
// wrong values.
func (d *Dispatcher) recordParkedTurnStamps(planID string, s turnLoopStamps) {
	if planID == "" {
		return
	}
	d.parkedTurnStampsMu.Lock()
	defer d.parkedTurnStampsMu.Unlock()
	if d.parkedTurnStamps == nil {
		d.parkedTurnStamps = make(map[string]parkedTurnStamp)
	}
	if len(d.parkedTurnStamps) >= maxParkedTurnStamps {
		oldestID := ""
		var oldest time.Time
		for id, rec := range d.parkedTurnStamps {
			if oldestID == "" || rec.parkedAt.Before(oldest) {
				oldestID, oldest = id, rec.parkedAt
			}
		}
		if oldestID != "" {
			delete(d.parkedTurnStamps, oldestID)
		}
	}
	d.parkedTurnStamps[planID] = parkedTurnStamp{stamps: s, parkedAt: time.Now()}
}

// peekParkedTurnStamps returns the stamp block recorded for a parked plan
// row WITHOUT consuming it. The approve resume reads through this so a
// publish failure after the read leaves the block in place for the next
// attempt (B-04: the old delete-on-read popped the block before the
// publish, so a marshal/registry/bus failure permanently destroyed the
// recorded posture/model/difficulty). Callers drop the record with
// takeParkedTurnStamps only once the re-publish has actually gone out.
func (d *Dispatcher) peekParkedTurnStamps(planID string) (turnLoopStamps, bool) {
	d.parkedTurnStampsMu.Lock()
	defer d.parkedTurnStampsMu.Unlock()
	rec, ok := d.parkedTurnStamps[planID]
	if !ok {
		return turnLoopStamps{}, false
	}
	return rec.stamps, true
}

// takeParkedTurnStamps pops the stamp block recorded for a parked plan
// row (delete-on-read: a re-drive after the resume must not re-apply a
// stale block, and rows never taken are bounded by maxParkedTurnStamps).
// The approve resume takes ONLY after a successful publish (B-04); the
// value it returns is discarded there — the read came from
// peekParkedTurnStamps.
func (d *Dispatcher) takeParkedTurnStamps(planID string) (turnLoopStamps, bool) {
	d.parkedTurnStampsMu.Lock()
	defer d.parkedTurnStampsMu.Unlock()
	rec, ok := d.parkedTurnStamps[planID]
	if !ok {
		return turnLoopStamps{}, false
	}
	delete(d.parkedTurnStamps, planID)
	return rec.stamps, true
}

// applyTurnStampsToRequest carries the recorded block onto a resumed
// PlanRequest. Posture and request model fill only an EMPTY field (the resume
// derives neither), while the recorded turn difficulty WINS over the resume's
// derived value: the resumed turn must re-arm the level the original dispatch
// actually classified (issue #324's "difficulty travels"), and the resume's
// own derivation stays the fallback for a lost record (daemon restart between
// park and approve), never a competing value (bughunt C-11 — the old
// fill-only rule made the carry inert because the resume pre-derived a
// non-zero level).
func (s turnLoopStamps) applyTurnStampsToRequest(req *PlanRequest) {
	if s.RequestModel != "" && req.RequestModel == "" {
		req.RequestModel = s.RequestModel
	}
	if s.Difficulty > 0 {
		req.Difficulty = s.Difficulty
	}
	if s.Unattended != nil && req.Unattended == nil {
		req.Unattended = s.Unattended
	}
}

// Plan decomposes a task into executable steps.
func (sp *StrategicPlanner) Plan(ctx context.Context, req PlanRequest) error {
	sp.logger.Info("Starting strategic planning",
		"task_id", req.TaskID,
		"session_id", req.SessionID,
		"intent", req.Intent,
		"mode", req.Mode,
	)

	// Set task state to planning
	t, err := sp.taskStore.GetByID(req.TaskID)
	if err != nil || t == nil {
		return fmt.Errorf("task not found: %s", req.TaskID)
	}

	// Per-turn loop stamps (issue #324 consolidation): the request-model
	// override (F18), the classified turn difficulty (R7), and the C6
	// unattended posture all merge onto the task's metadata in ONE block
	// write via turnLoopStamps.toMetadata — the single source of truth for
	// the block's keys and guards, shared with the approval-resume
	// re-publish so the two paths cannot drift again. Channels:
	//   - model_override: the SAME channel the dispatcher's parsed user
	//     directives use, which AgentLoop extracts one-shot at task-run
	//     start (extractModelOverrideFromMetadata). A directive already
	//     present in the metadata wins: it is the more specific instruction.
	//   - turn_difficulty: read by the step-job processor to arm the
	//     executing loop one-shot (ArmTurnDifficulty); level <= 0 never
	//     writes (unclassified = R7 inert).
	//   - unattended_posture: read by the step-job processor to arm the
	//     task-scoped loop before the step's tools run (the async twin of
	//     RouteToAgent's sync arm). A nil/source-less posture (every
	//     interactive plan) writes NO block: the metadata stays
	//     byte-identical (D2).
	stamps := stampsFromPlanRequest(req)
	if !stamps.isZero() {
		meta := map[string]any{}
		if len(t.Metadata) > 0 {
			if err := json.Unmarshal(t.Metadata, &meta); err != nil {
				sp.logger.Warn("Failed to parse task metadata for turn stamp merge",
					"task_id", req.TaskID, "error", err)
				meta = map[string]any{}
			}
		}
		meta = stamps.toMetadata(meta)
		if metaJSON, mErr := json.Marshal(meta); mErr == nil {
			t.Metadata = json.RawMessage(metaJSON)
			if err := sp.taskStore.Update(t); err != nil {
				sp.logger.Warn("Failed to persist turn stamps on task",
					"task_id", req.TaskID, "error", err)
			}
		}
	}

	t.SetState(task.StatePlanning)
	if err := sp.taskStore.Update(t); err != nil {
		sp.logger.Error("Failed to update task state to planning", "error", err)
	}

	// Copy parent MemoryRefs for context inheritance
	parentMemoryRefs := t.MemoryRefs

	mode := req.Mode
	if mode == "" {
		mode = sp.inferLegacyMode(req)
	}

	var steps []*task.TaskStep

	switch mode {
	case "spec_pair":
		// spec_pair has its own persistence path: the actor step is promoted
		// immediately (reviewer depends on it), no approval gate is applied,
		// and the task.planned event carries pair_session: true. For these
		// reasons it short-circuits the shared tail below.
		if _, pairErr := sp.handlePairSession(ctx, t, req, parentMemoryRefs); pairErr != nil {
			// e2e T1 (2026-09-10): the old code fell through to
			// createFallbackSteps here, whose single step carried
			// ToolHint="compound" — a hint with no toolHintAgent entry, so
			// selectAgent defaulted it to the chat agent, which deflected
			// without tools and the whole compound request "completed" with
			// zero work. A compound request that can't build its pair
			// session is an infrastructure failure: fail the task loudly
			// (the user sees the error) rather than completing with a
			// deflection. createFallbackSteps is STILL correct for direct
			// mode — only the spec_pair degradation is removed.

			// Immediate failure delivery (week bughunt 2026-09-17 F11):
			// persist StateFailed and publish task.failed NOW — pre-fix
			// the task stayed in planning with the error only logged, so
			// clients learned of the failure solely via the watchdog.
			t.SetState(task.StateFailed)
			if updateErr := sp.taskStore.Update(t); updateErr != nil {
				sp.logger.Error("Failed to persist failed state after pair-session setup error",
					"task_id", req.TaskID,
					"error", updateErr,
				)
			}
			sp.publishEvent("task.failed", map[string]any{
				KeyTaskID:                req.TaskID,
				"name":                   t.Name,
				string(MessageTypeError): pairErr.Error(),
				"linked_sessions":        t.LinkedSessions,
			})

			sp.logger.Error("Pair-session handling failed; failing compound task",
				"task_id", req.TaskID,
				"error", pairErr,
			)
			return fmt.Errorf("compound task %s failed to create pair session: %w", req.TaskID, pairErr)
		} else {
			// Pair-session path already persisted steps, updated task, and
			// published task.planned + orchestrator.schedule. Return now.
			return nil
		}
	case "direct":
		steps = sp.createFallbackSteps(req, parentMemoryRefs)
	case "quick_plan":
		// Tiered-iteration leaf 01/02: the tier is computed FIRST and
		// routed on. TierComplex dispatches to the critique-loop flow when
		// plans.self_seal_enabled is on; with the flag off (default, dark
		// launch) it falls back to single-shot with a Warn.
		tier := tierForRequest(req)
		sp.recordMetric("strategic_planner.tier", 1, map[string]string{"tier": string(tier)})
		sp.logPlanTierSelected(tier, req)
		if tier == TierComplex && sp.selfSealFlag() {
			flowResult, flowErr := sp.runCritiqueFlowForPlan(ctx, req)
			if flowErr != nil {
				return flowErr
			}
			if flowResult.Action == critiqueActionHandled {
				// Self-seal path persisted steps, updated task, and
				// published task.planned + orchestrator.schedule. Done.
				return nil
			}
			if flowResult.Action == critiqueActionAwaitSeal {
				// Leaf 10 (20261121 interactive-usability): quick_plan CAN
				// reach await_seal — the hostile-skip path (contract C5)
				// returns await_seal even in quick_plan so a skipped-hostile
				// draft never self-seals. The refined draft is already
				// stored on the task's metadata (the flow persists it); do
				// NOT fall through to single-shot, which would plan over it
				// and leave the seeded draft orphaned. Surface the honest
				// degradation and stop here.
				sp.logger.Warn("quick_plan critique flow awaits seal (hostile skip); single-shot skipped",
					"task_id", req.TaskID,
					"rounds_used", flowResult.RoundsUsed,
					"known_risks", flowResult.KnownRisks,
				)
				sp.recordMetric("strategic_planner.tier_complex_fallback", 1, map[string]string{"reason": "quick_plan_await_seal"})
				return nil
			}
			// fallback: the loop could not run and the legacy path is the
			// degradation the leaf wants.
		} else if tier == TierComplex {
			sp.logger.Warn("tier complex but self-seal disabled; single-shot",
				"task_id", req.TaskID,
				"tier", string(tier),
			)
			sp.recordMetric("strategic_planner.tier_complex_fallback", 1, map[string]string{"reason": "flow_disabled"})
		}
		// quickplan-mode leaf 02 / master Contract 2: clarify-if-needed
		// already happened upstream (dispatcher ambiguity gate); plan
		// without an interview and execute without an approval pause.
		steps, err = sp.planSinglePhase(ctx, req)
		if err != nil {
			// Empty-plan honest failure (issue #53 direction 3, pin 2):
			// propagate the sentinel so the task fails with its reason
			// instead of degrading to generic fallback steps.
			if errors.Is(err, ErrPlannerNoPlanNotArtifact) {
				return err
			}
			sp.logger.Warn("Quickplan single-phase plan failed, using fallback steps",
				"task_id", req.TaskID, "error", err)
			// Failure/replan outcome capture (classifier-outcome-loop leaf
			// 03, Signal B): the LLM plan degraded to fallback steps, so the
			// dispatch that routed this task is a failure-replan outcome.
			// Nil-guarded: no store, no write.
			if sp.metricsStore != nil {
				if markErr := sp.metricsStore.MarkTaskFailedReplan(req.TaskID); markErr != nil {
					sp.logger.Warn("failed to mark failed_replan outcome",
						"task_id", req.TaskID, "error", markErr)
				}
			}
			steps = sp.createFallbackSteps(req, parentMemoryRefs)
			// Leaf 05 (degraded-signals): the planner LLM failed here, so
			// the persisted plan_quality marker discloses the degradation
			// and the completion card renders the honesty note. Best-effort
			// (markPlanDegraded logs, never fails the plan).
			sp.markPlanDegraded(req.TaskID, "degraded: deterministic single-step")
		}
	case "plan":
		// Tiered-iteration leaf 01: same tier computation BEFORE the
		// compiler-flag branch. On TierComplex, mark the seeded draft's
		// metadata so the interactive surface knows more critique rounds
		// apply. The seed still happens either way.
		tier := tierForRequest(req)
		sp.recordMetric("strategic_planner.tier", 1, map[string]string{"tier": string(tier)})
		sp.logPlanTierSelected(tier, req)
		// Plan compiler pipeline (plan-compiler leaf 04): when enabled the
		// brainstorm draft IS the interview — seed the scaffold from the
		// request and return without ConductInterview or LLM decomposition.
		// The draft awaits plan.seal. Flag off ⇒ the legacy interview path
		// below runs byte-identical.
		if sp.planCompilerFlag() {
			if seedErr := sp.seedDraftFromRequest(req.TaskID, req.Input); seedErr != nil {
				sp.logger.Error("Failed to seed plan draft", "task_id", req.TaskID, "error", seedErr)
				return seedErr
			}
			if tier == TierComplex {
				if markErr := sp.markDraftComplexity(req.TaskID, tier); markErr != nil {
					sp.logger.Warn("Failed to mark draft complexity metadata",
						"task_id", req.TaskID, "error", markErr)
				}
				// Tiered-iteration leaf 02: on TierComplex the critique
				// rounds run NOW so the human reviews a refined draft plus
				// the critique summary, not a first attempt. The flow
				// always WAITS at the existing seal step in plan mode —
				// self-seal is the DEFAULT the user can override, never a
				// bypass. Fallback (draft/revise transport failure, no
				// planner available) degrades to the plain seeded draft
				// with a Warn — the seal step still happens, minus the
				// refinement rounds.
				flowResult, flowErr := sp.runCritiqueFlowForPlan(ctx, req)
				if flowErr != nil {
					sp.logger.Warn("Critique flow unavailable; seeded draft awaits seal as-is",
						"task_id", req.TaskID,
						"error", flowErr,
					)
					// Leaf-04 coverage: the flow itself errored (evidence
					// assembly is fail-open, so this is a store-level
					// failure) — the complex tier degraded to the plain
					// seeded draft. Emit the fallback metric so the
					// degradation is countable; the Warn above carries
					// the transport detail.
					sp.recordMetric("strategic_planner.tier_complex_fallback", 1, map[string]string{"reason": "flow_error"})
					return nil
				}
				if flowResult.Action == critiqueActionAwaitSeal {
					sp.logger.Info("Plan compiler pipeline: critique rounds done; awaiting seal",
						"task_id", req.TaskID,
						"rounds_used", flowResult.RoundsUsed,
						"known_risks", flowResult.KnownRisks,
					)
					return nil
				}
				sp.logger.Warn("Plan compiler pipeline: critique flow did not finish; draft awaits seal as seeded",
					"task_id", req.TaskID,
					"action", flowResult.Action,
				)
				return nil
			}
			sp.logger.Info("Plan compiler pipeline: brainstorm draft seeded",
				"task_id", req.TaskID,
			)
			return nil
		}
		if sp.interviewProbe != nil {
			sp.interviewProbe()
		}
		if sp.shouldInterview(req, mode) && sp.registry != nil {
			pctx, interviewErr := sp.ConductInterview(ctx, req)
			if interviewErr == nil && pctx != nil && !pctx.InterviewCompleted {
				return sp.awaitInterviewAnswers(ctx, t, req, pctx)
			}
			if pctx != nil && pctx.InterviewCompleted {
				req.PlanningCtx = pctx
			}
		}
		steps, err = sp.planSinglePhase(ctx, req)
		if err != nil {
			// Empty-plan honest failure (issue #53 direction 3, pin 2):
			// propagate the sentinel so the task fails with its reason
			// instead of degrading to generic fallback steps.
			if errors.Is(err, ErrPlannerNoPlanNotArtifact) {
				return err
			}
			// Gate T8 (01-safety/05): planner infrastructure failure
			// (no registry / no planner spec) can never produce a plan;
			// degrade-to-fallback would "complete" with a deflection.
			// Propagate so handlePlanRequest terminalizes the task.
			if errors.Is(err, ErrPlannerUnavailable) {
				return err
			}
			sp.logger.Warn("Single-phase plan failed, using fallback steps",
				"task_id", req.TaskID, "error", err)
			sp.recordMetric("strategic_planner.fallback", 1, map[string]string{"intent": req.Intent, "reason": "plan_failed"})
			steps = sp.createFallbackSteps(req, parentMemoryRefs)
		}
	case "spec_plan":
		// spec_plan always interviews when a registry is available.
		if sp.registry != nil {
			pctx, interviewErr := sp.ConductInterview(ctx, req)
			if interviewErr == nil && pctx != nil && !pctx.InterviewCompleted {
				return sp.awaitInterviewAnswers(ctx, t, req, pctx)
			}
			if pctx != nil && pctx.InterviewCompleted {
				req.PlanningCtx = pctx
			}
		}
		steps, err = sp.planMultiPhase(ctx, req)
		if err != nil {
			sp.logger.Warn("Multi-phase plan failed, falling back to single-phase",
				"task_id", req.TaskID, "error", err)
			steps, err = sp.planSinglePhase(ctx, req)
			if err != nil {
				sp.logger.Warn("Single-phase fallback failed, using generic fallback",
					"task_id", req.TaskID, "error", err)
				steps = sp.createFallbackSteps(req, parentMemoryRefs)
			}
		}
	default:
		// Unknown mode: degrade to direct-style fallback.
		steps = sp.createFallbackSteps(req, parentMemoryRefs)
	}

	// Plan-session context must reach the EXECUTING step, not only the
	// planner prompt (e2e run 8, 2026-09-11 T3): "did the change get made?"
	// classified git @0.9 and dispatched mode=direct, whose
	// createFallbackSteps step description is req.Input verbatim — the
	// committer loop received the bare question with no session facts and
	// answered with an interrogation ("file path? commit hash? directory
	// structure?"). Direct-mode tasks never see the planner LLM, and even
	// planner-built steps execute in fresh loops whose prompt is the step
	// description (daemon components.go step-job path), so the session
	// digest block rides on the step description itself. The idempotence
	// check guards against double-injection through replan paths.
	if req.SessionContext != "" && len(steps) > 0 && steps[0] != nil {
		if !strings.Contains(steps[0].Description, "## Session context") {
			steps[0].Description = req.SessionContext + "\n\n## Your Task\n\n" + steps[0].Description
			sp.logger.Info("Session context attached to first step",
				"task_id", req.TaskID,
				"step_id", steps[0].ID,
				"mode", mode,
			)
		}
	}

	// Step prompt path fidelity (03-context/02 T3, F-NEW-9): the planner's
	// decomposition can drop concrete details from the user prompt -- the
	// live 8B emitted "validate the requested file and report its
	// contents" for a prompt naming an explicit path, and the executor
	// answered with a clarification question for info already in the
	// prompt. When no step carries an explicit path that the full user
	// input names, append the verbatim user request to the FIRST step so
	// the executing loop always sees the original details. Idempotent
	// (marker check) and additive: a decomposition that already carries
	// the path is untouched.
	if len(steps) > 0 && steps[0] != nil {
		sp.ensureStepPromptFidelity(req, steps[0])
	}

	// Inject parent MemoryRefs to first step (if any exist and steps were created)
	if len(steps) > 0 && len(parentMemoryRefs) > 0 {
		for _, ref := range parentMemoryRefs {
			steps[0].AddMemoryRef(ref)
		}
		sp.logger.Info("Copied parent MemoryRefs to first step",
			"task_id", req.TaskID,
			"refs", len(parentMemoryRefs),
		)
	}

	// Approval gate: tasks that went through an interview (but are not yet
	// approved) OR plans that exceed the complexity threshold must be
	// presented to the user for sign-off before execution. ORDERING PIN
	// (06-planning/03 T4, F13c/P4): the triviality cap runs BEFORE the
	// gate counts -- a 21-step decomposition of a trivial input reaches
	// requiresApproval as <= 1 step, never as 21 with a post-gate
	// truncation. Genuinely complex work is never capped (the heuristic
	// is conservative; see capTrivialPlanSteps).
	steps = sp.capTrivialPlanSteps(req, steps)
	if sp.requiresApproval(req, steps) {
		return sp.awaitUserApproval(ctx, t, steps, req)
	}

	// Persist steps
	for _, step := range steps {
		if err := sp.stepStore.Create(step); err != nil {
			sp.logger.Error("Failed to persist step", "step_id", step.ID, "error", err)
			return fmt.Errorf("failed to persist steps: %w", err)
		}
	}

	// Generate specification from planned steps and store in task metadata
	spec := GenerateSpecFromSteps(steps)
	StoreSpecInTask(t, spec)
	sp.logger.Info("Generated task spec",
		"task_id", req.TaskID,
		"criteria_count", len(spec.Criteria),
	)

	// Update task job count. Counters reset too: on escalation re-plans
	// this Plan call runs on a task whose CompletedJobs/FailedJobs already
	// count the SUPERSEDED plan generation. Keeping them produced progress
	// > 100% (observed: 3 completed of 2 total, 150%) because the new
	// generation starts from zero steps.
	// H12: counter write is atomic (SetPlanCounters); the state change goes
	// through UpdateWithoutCounters — the full-row Update would write the
	// pre-Plan snapshot back over concurrent counter increments.
	if err := sp.taskStore.SetPlanCounters(req.TaskID, len(steps), 0, 0); err != nil {
		sp.logger.Error("Failed to set task counters after planning", "error", err)
	}
	t.SetState(task.StateExecuting)
	// Empty-plan guard (issue #53 direction 3): the guard's degraded marker
	// was persisted to the store mid-planning, but `t` still carries the
	// pre-guard metadata snapshot — a full-row write here would silently
	// drop the marker. Preserve-merge it before the update.
	if meta := sp.readPersistedPlanQuality(req.TaskID); meta != "" {
		t.Metadata = mergePlanQualityIntoMetadata(t.Metadata, meta)
	}
	if err := sp.taskStore.UpdateWithoutCounters(t); err != nil {
		sp.logger.Error("Failed to update task after planning", "error", err)
	}

	// Promote root steps (no dependencies) to ready
	promoted, err := sp.stepStore.PromoteReadySteps(req.TaskID)
	if err != nil {
		sp.logger.Error("Failed to promote ready steps", "error", err)
	} else {
		sp.logger.Info("Promoted root steps to ready",
			"task_id", req.TaskID,
			"promoted", len(promoted),
			"total_steps", len(steps),
		)
	}

	// Publish task.planned event for TUI
	sp.publishEvent("task.planned", map[string]any{
		KeyTaskID:     req.TaskID,
		"session_id":  req.SessionID,
		"total_steps": len(steps),
		"ready_steps": len(promoted),
		"mode":        mode,
	})

	// Publish orchestrator.schedule to trigger tactical scheduling
	sp.publishEvent("orchestrator.schedule", map[string]any{
		KeyTaskID: req.TaskID,
	})

	return nil
}

// handlePairSession wraps the spec_pair flow: create the pair steps,
// persist them, update task state, and publish events. It returns nil steps
// with nil error to signal "already handled" (the caller returns immediately).
// On error the caller falls back to the shared tail using fallback steps.
func (sp *StrategicPlanner) handlePairSession(ctx context.Context, t *task.Task, req PlanRequest, parentMemoryRefs []string) ([]*task.TaskStep, error) {
	sp.logger.Info("Using pair session for task",
		"task_id", req.TaskID,
		"intent", req.Intent,
	)
	pairSteps, pairErr := sp.planPairSession(ctx, req, parentMemoryRefs)
	if pairErr != nil {
		return nil, pairErr
	}

	// Persist steps
	for _, step := range pairSteps {
		if err := sp.stepStore.Create(step); err != nil {
			sp.logger.Error("Failed to persist step", "step_id", step.ID, "error", err)
			return nil, fmt.Errorf("failed to persist steps: %w", err)
		}
	}

	// H12: atomic counter set + counter-free state write (see the planning
	// path above).
	if err := sp.taskStore.SetPlanCounters(req.TaskID, len(pairSteps), 0, 0); err != nil {
		sp.logger.Error("Failed to set task counters after pair planning", "error", err)
	}
	t.SetState(task.StateExecuting)
	if err := sp.taskStore.UpdateWithoutCounters(t); err != nil {
		sp.logger.Error("Failed to update task after pair planning", "error", err)
	}

	// Promote actor step to ready (reviewer depends on it)
	promoted, err := sp.stepStore.PromoteReadySteps(req.TaskID)
	if err != nil {
		sp.logger.Error("Failed to promote pair steps", "error", err)
	}

	sp.publishEvent("task.planned", map[string]any{
		KeyTaskID:      req.TaskID,
		"session_id":   req.SessionID,
		"total_steps":  len(pairSteps),
		"ready_steps":  len(promoted),
		"pair_session": true,
		"mode":         "spec_pair",
	})

	sp.publishEvent("orchestrator.schedule", map[string]any{
		KeyTaskID: req.TaskID,
	})

	return pairSteps, nil
}

// inferLegacyMode reconstructs a mode for empty-Mode requests, preserving
// the pre-Thread-D heuristics during rollout. Once all callers populate
// Mode, this becomes dead code.
func (sp *StrategicPlanner) inferLegacyMode(req PlanRequest) string {
	// quickplan-mode leaf 02 / audit M3 (2026-09-10 bughunt): a quickplan
	// request that reaches the planner without an explicit Mode (legacy
	// producers, test callers, or any future path that skips Thread D mode
	// synthesis) must still plan as quick_plan — clarify-if-needed already
	// happened upstream and execution runs without an approval pause
	// (Contract 2). Without this case the quickplan intent fell through to
	// the input-length heuristic below and the preserved mode was silently
	// lost at the strategic layer.
	if IntentType(req.Intent) == IntentQuickPlan {
		return "quick_plan"
	}
	// Compound intents always used pair sessions pre-Thread-D. Both the
	// IsCompound flag (set by handler.publishPlanRequest) and the raw
	// intent string (set by legacy/test callers) trigger spec_pair, matching
	// the old shouldUsePairSession behavior.
	if req.IsCompound || req.Intent == string(IntentCompound) {
		return "spec_pair"
	}
	it := IntentType(req.Intent)
	switch it {
	case IntentChat, IntentRecall, IntentStatus, IntentReport, IntentPlatform, IntentSearch:
		return "direct"
	case IntentPlan, IntentArchitect:
		return "spec_plan"
	default:
		if len(req.Input) < sp.simpleInputMaxChars {
			return "direct"
		}
		return "plan"
	}
}

// shouldInterview decides whether to conduct a design interview before
// decomposition, based on the planning mode. spec_plan always interviews;
// plan interviews only when TrueAnalysis indicates ambiguity above the
// configured threshold; direct/spec_pair never do.
func (sp *StrategicPlanner) shouldInterview(req PlanRequest, mode string) bool {
	switch mode {
	case "spec_plan":
		return true
	case "plan":
		return req.TrueAnalysis != nil &&
			req.TrueAnalysis.Ambiguity >= sp.interviewAmbiguity
	default:
		return false
	}
}

// awaitInterviewAnswers publishes the interview-questions event, stores the
// planning context on the task metadata, and returns nil so Plan returns
// without proceeding to decomposition. The task remains in StatePlanning
// until the caller (TUI/HTTP) re-invokes Plan with answers.
func (sp *StrategicPlanner) awaitInterviewAnswers(ctx context.Context, t *task.Task, req PlanRequest, pctx *plan.PlanningContext) error {
	sp.publishEvent("task.interview", map[string]any{
		KeyTaskID:     req.TaskID,
		"session_id":  req.SessionID,
		"questions":   pctx.InterviewQuestions,
		"ambiguities": pctx.Ambiguities,
	})

	if pctxJSON, err := json.Marshal(pctx); err == nil {
		t.Metadata = json.RawMessage(pctxJSON)
		if err := sp.taskStore.Update(t); err != nil {
			sp.logger.Warn("Failed to update task with planning context", "error", err)
		}
	}

	sp.logger.Info("Interview questions sent, awaiting user answers",
		"task_id", req.TaskID,
		"question_count", len(pctx.InterviewQuestions),
	)

	// Leaf 04 (interactive-usability, master C-3): surface the pause on
	// the chat surfaces — persist the questions as an assistant session
	// message (metadata planner_interview = task_id), stamp the task's
	// waiting state, and park the answer waiter that routes the next
	// user message in this conversation back into Plan. The internal
	// state machine above is unchanged: the task still waits in
	// StatePlanning until answers resume it.
	sp.deliverPlannerInterview(t, req, pctx)
	return nil
}

// planMultiPhase is the multi-phase decomposition entry point. It renders
// the decompose_spec template, calls the planner LLM, parses the output with
// a 4-layer malformed-output defense (ExtractJSON → unmarshal → repair →
// cap), retries once on parse failure, and flattens phases into TaskSteps
// with inter-phase dependencies. On success, the planPhaseSink callback (if
// wired) receives the phase declarations for persistence.
func (sp *StrategicPlanner) planMultiPhase(ctx context.Context, req PlanRequest) ([]*task.TaskStep, error) {
	plannerLoop, err := sp.registry.Get(config.AgentIDPlanner)
	if err != nil {
		return nil, fmt.Errorf("planner agent not available: %w", err)
	}

	// Build context section (same logic as planSinglePhase).
	contextSection := sp.buildContextSection(req)

	prompt, err := sp.templateLoader.render("planner/decompose_spec.md", map[string]any{
		"MaxStepsPerPhase": sp.maxStepsPerPhase,
		"MaxPhases":        sp.maxPhases,
		"ContextSection":   contextSection,
		"Input":            req.Input,
	})
	if err != nil {
		if errors.Is(err, ErrTemplateNotFound) {
			// Template not found on disk and no fallback registered.
			sp.logger.Warn("decompose_spec template not available, falling back to planSinglePhase",
				"task_id", req.TaskID, "error", err,
			)
			return sp.planSinglePhase(ctx, req)
		}
		// Template was found but is malformed (parse error) or has a data
		// mismatch (execute error). This is a configuration error that should
		// not be silently masked by falling back to single-phase.
		sp.logger.Error("decompose_spec template is malformed, aborting multi-phase plan",
			"task_id", req.TaskID, "error", err,
		)
		return nil, fmt.Errorf("render decompose_spec template: %w", err)
	}

	// Append dynamic agent availability hints (same as planSinglePhase).
	if sp.registry != nil {
		if hintSection := BuildPlannerPromptHint(sp.registry); hintSection != "" {
			prompt += "\n\n## Dynamic Agent Availability\n" + hintSection
		}
	}

	planCtx, cancel := context.WithTimeout(ctx, sp.plannerTimeout)
	defer cancel()

	conversationID := fmt.Sprintf("plan-%s-%s", req.TaskID, id.Generate(""))
	// Session scope for the dispatch registry (see planSinglePhaseOnce).
	restoreScope := plannerLoop.PushTurnScope(req.TaskID, req.SessionID)
	defer restoreScope()
	output, err := plannerLoop.RunOnce(planCtx, prompt, conversationID)
	if err != nil {
		return nil, fmt.Errorf("planner failed: %w", err)
	}

	parsed, err := parsePhaseOutput(output, sp.maxPhases)
	if err != nil {
		// Layer C: one retry with feedback.
		sp.logger.Warn("phase parse failed, retrying with feedback",
			"task_id", req.TaskID, "error", err)
		retryPrompt := prompt + "\n\nPrevious attempt failed:\n" + err.Error()
		output2, retryErr := plannerLoop.RunOnce(planCtx, retryPrompt, conversationID+"-retry")
		if retryErr != nil {
			return nil, fmt.Errorf("planner retry failed: %w (original: %w)", retryErr, err)
		}
		parsed, err = parsePhaseOutput(output2, sp.maxPhases)
		if err != nil {
			return nil, fmt.Errorf("planner produced malformed phases after retry: %w", err)
		}
	}

	sp.recordMetric("strategic_planner.plan_generated", 1, map[string]string{
		"intent":  req.Intent,
		"outcome": "success",
		"mode":    "spec_plan",
	})

	steps := FlattenPlanPhasesToSteps(req.TaskID, parsed.Phases, sp.maxStepsPerPhase)

	if len(steps) == 0 {
		return nil, fmt.Errorf("planner produced no executable steps")
	}

	sp.recordMetric("strategic_planner.plan_steps", float64(len(steps)), map[string]string{
		"intent": req.Intent, "mode": "spec_plan",
	})

	// Persist phase metadata via sink (if wired).
	if sp.planPhaseSink != nil {
		sp.planPhaseSink(req.TaskID, parsed.Phases)
	}

	sp.logger.Info("Multi-phase plan generated",
		"task_id", req.TaskID,
		"phases", len(parsed.Phases),
		"steps", len(steps),
	)

	return steps, nil
}

// SetPlanPhaseSink registers a callback invoked after multi-phase plan
// generation. The callback receives the planner's phase declarations for
// persistence (e.g., writing to plan.Store). Nil-guarded per CLAUDE.md.
func (sp *StrategicPlanner) SetPlanPhaseSink(fn func(taskID string, phases []PlanPhaseSpec)) {
	if fn == nil {
		return
	}
	sp.planPhaseSink = fn
}

// SetMetricsStore installs (or replaces) the metrics store used for
// failure/replan outcome capture (classifier-outcome-loop leaf 03, Signal B
// at the quickplan-fallback site). The planner also accepts a store via
// StrategicPlannerConfig.MetricsStore; this setter covers the daemon wiring
// order where the store is created after NewComponents. nil is ignored per
// the CLAUDE.md setter convention.
func (sp *StrategicPlanner) SetMetricsStore(store *metrics.Store) {
	if store != nil {
		sp.metricsStore = store
	}
}

// SetInterviewProbe installs the interview observation seam (tests only).
func (sp *StrategicPlanner) SetInterviewProbe(fn func()) {
	if sp == nil {
		return
	}
	sp.interviewProbe = fn
}

// SetRegistry replaces the agent registry after construction (tests only).
func (sp *StrategicPlanner) SetRegistry(reg *AgentRegistry) {
	if sp == nil {
		return
	}
	sp.registry = reg
}

// buildContextSection produces the verified-context block used in planner
// prompts. It incorporates both TrueAnalysis and PlanningContext (interview)
// data.
func (sp *StrategicPlanner) buildContextSection(req PlanRequest) string {
	var contextSection string
	if req.TrueAnalysis != nil {
		var sb strings.Builder
		sb.WriteString("## Verified Context\n")
		if req.TrueAnalysis.Goal != "" {
			fmt.Fprintf(&sb, "True goal: %s\n", req.TrueAnalysis.Goal)
		}
		if req.TrueAnalysis.Scope != "" {
			fmt.Fprintf(&sb, "Scope: %s\n", req.TrueAnalysis.Scope)
		}
		if req.TrueAnalysis.Category != "" {
			fmt.Fprintf(&sb, "Category: %s\n", req.TrueAnalysis.Category)
		}
		contextSection = sb.String()
	}
	if req.PlanningCtx != nil && req.PlanningCtx.InterviewCompleted {
		var sb strings.Builder
		if contextSection != "" {
			sb.WriteString(contextSection)
		} else {
			sb.WriteString("## Verified Context\n")
		}
		if req.PlanningCtx.TrueGoal != "" {
			fmt.Fprintf(&sb, "True goal: %s\n", req.PlanningCtx.TrueGoal)
		}
		if len(req.PlanningCtx.Requirements) > 0 {
			sb.WriteString("Requirements:\n")
			for _, r := range req.PlanningCtx.Requirements {
				fmt.Fprintf(&sb, "- %s\n", r)
			}
		}
		if len(req.PlanningCtx.Constraints) > 0 {
			sb.WriteString("Constraints:\n")
			for k, v := range req.PlanningCtx.Constraints {
				fmt.Fprintf(&sb, "- %s: %s\n", k, v)
			}
		}
		contextSection = sb.String()
	}
	return contextSection
}

// planSinglePhase uses the planner agent to decompose the request.
// Renamed from generatePlan in Thread D Task 5 to fit the mode-switch nomenclature
// (direct/plan/spec_plan/spec_pair → createFallbackSteps/planSinglePhase/planMultiPhase/planPairSession).
func (sp *StrategicPlanner) planSinglePhase(ctx context.Context, req PlanRequest) ([]*task.TaskStep, error) {
	steps, err := sp.planSinglePhaseOnce(ctx, req)
	if err != nil {
		// Parse-repair retry (issue #58 capability 1): a malformed planner
		// response gets exactly ONE re-ask with the parse error appended to
		// the prompt. Only parse failures retry — transport/agent failures
		// from plannerLoop.RunOnce (wrapped "planner failed") and the
		// empty-plan sentinel (which parsed cleanly and takes the
		// degradation paths below) never re-enter the planner.
		if errors.Is(err, ErrPlannerParse) {
			repairSteps, repairErr := sp.retryPlanWithRepairPrompt(ctx, req, err)
			if repairErr == nil {
				return repairSteps, nil
			}
			// One retry maximum: the second failure is final. Fall through
			// with a wrapped error that carries the original parse failure
			// so the legacy failure paths see what they expect.
			err = fmt.Errorf("%w (plan-repair retry also failed: %w)", err, repairErr)
		}
		// Empty-plan guard (issue #53 direction 3): only the EMPTY-plan
		// sentinel takes the deterministic-first paths. Other planner
		// failures (malformed JSON, no JSON, planner down) keep the legacy
		// behavior untouched.
		if !errors.Is(err, ErrPlannerEmptyPlan) {
			return nil, err
		}
		if isSingleArtifactTask(req.Input) {
			// One real execution attempt beats a doomed replan loop:
			// deterministically build a single coder step carrying the task
			// description as-is.
			sp.logger.Info("Planner returned empty plan; degrading to deterministic single-step",
				"task_id", req.TaskID,
			)
			sp.recordMetric("strategic_planner.empty_plan_guard", 1, map[string]string{
				"intent":  req.Intent,
				"outcome": "deterministic_single_step",
			})
			sp.markPlanDegraded(req.TaskID, "degraded: deterministic single-step")
			// Leaf 05 (degraded-signals): the degraded-planning disclosure
			// rides the persisted plan_quality marker; the completion card
			// (formatTaskCompletedMessage) renders the honesty note from
			// it. The step description stays the task input verbatim
			// (pinned by TestEmptyPlanGuard_SingleArtifactDeterministicStep;
			// the note is user-facing relay copy, never prompt scaffolding).
			return sp.createDeterministicSingleStep(req), nil
		}
		// No artifact shape to lean on: leaf 06 (graceful errors) still
		// executes the task — degrade to ONE direct step carrying the
		// task description verbatim (the createFallbackSteps lane), with
		// the plan-quality marker recorded so the degraded planning is
		// visible. The turn completes with whatever the direct step
		// produces instead of hard-failing on the planner's empty plan;
		// the sentinel remains for callers that must distinguish the
		// degraded lane, but Plan no longer propagates it as a failure.
		sp.logger.Info("Planner produced no plan; degrading to one direct step",
			"task_id", req.TaskID,
		)
		sp.recordMetric("strategic_planner.empty_plan_guard", 1, map[string]string{
			"intent":  req.Intent,
			"outcome": "direct_step_fallback",
		})
		sp.markPlanDegraded(req.TaskID, "degraded: direct-step fallback (empty plan)")
		steps = sp.createFallbackSteps(req, nil)
	}
	return steps, nil
}

// planSinglePhaseOnce renders the decompose prompt, runs the planner agent
// once, and parses the output. The pre-#53 body's render/run/parse logic
// now lives in runPlannerOnceWithPrompt (shared with the parse-repair
// retry); with an empty extra section this path is byte-identical to it.
func (sp *StrategicPlanner) planSinglePhaseOnce(ctx context.Context, req PlanRequest) ([]*task.TaskStep, error) {
	return sp.runPlannerOnceWithPrompt(ctx, req, "")
}

// retryPlanWithRepairPrompt re-runs the planner once with the original prompt
// plus a repair instruction carrying the parse failure (issue #58 capability
// 1). It reuses planSinglePhaseOnce's prompt construction verbatim (same
// template, context section, and session context) so the only delta is the
// appended repair section.
func (sp *StrategicPlanner) retryPlanWithRepairPrompt(ctx context.Context, req PlanRequest, parseErr error) ([]*task.TaskStep, error) {
	sp.recordMetric("strategic_planner.plan_repair_retry", 1, map[string]string{
		"intent":  req.Intent,
		"outcome": "recovered",
	})
	sp.logger.Warn("Planner output failed to parse; retrying once with repair instruction",
		"task_id", req.TaskID,
		"error", parseErr,
	)

	steps, err := sp.runPlannerOnceWithPrompt(ctx, req, repairPromptSection(parseErr))
	if err != nil {
		sp.recordMetric("strategic_planner.plan_repair_retry", 1, map[string]string{
			"intent":  req.Intent,
			"outcome": "failed",
		})
		return nil, err
	}
	return steps, nil
}

// repairPromptSection builds the appended repair instruction. Unexported so
// the pin test can assert the exact wording.
func repairPromptSection(parseErr error) string {
	return fmt.Sprintf("Your previous response failed to parse: %s. Respond again with ONLY the JSON plan object.", parseErr)
}

// runPlannerOnceWithPrompt is planSinglePhaseOnce's render-and-run body with
// an optional extra prompt section appended after the session context. It
// exists so the parse-repair retry re-enters the planner exactly once
// without duplicating the template/context logic.
func (sp *StrategicPlanner) runPlannerOnceWithPrompt(ctx context.Context, req PlanRequest, extraSection string) ([]*task.TaskStep, error) {
	plannerLoop, err := sp.registry.Get(config.AgentIDPlanner)
	if err != nil {
		// Gate T8 (01-safety/05): wrap with the infrastructure sentinel
		// so the decomposition lanes fail honestly instead of falling
		// back to generic steps when no planner can ever run.
		return nil, fmt.Errorf("%w: planner agent not available: %w", ErrPlannerUnavailable, err)
	}

	// Build planning context section if available
	var contextSection string
	if req.TrueAnalysis != nil {
		var sb strings.Builder
		sb.WriteString("## Verified Context\n")
		if req.TrueAnalysis.Goal != "" {
			fmt.Fprintf(&sb, "True goal: %s\n", req.TrueAnalysis.Goal)
		}
		if req.TrueAnalysis.Scope != "" {
			fmt.Fprintf(&sb, "Scope: %s\n", req.TrueAnalysis.Scope)
		}
		if req.TrueAnalysis.Category != "" {
			fmt.Fprintf(&sb, "Category: %s\n", req.TrueAnalysis.Category)
		}
		contextSection = sb.String()
	}
	if req.PlanningCtx != nil && req.PlanningCtx.InterviewCompleted {
		var sb strings.Builder
		if contextSection != "" {
			sb.WriteString(contextSection)
		} else {
			sb.WriteString("## Verified Context\n")
		}
		if req.PlanningCtx.TrueGoal != "" {
			fmt.Fprintf(&sb, "True goal: %s\n", req.PlanningCtx.TrueGoal)
		}
		if len(req.PlanningCtx.Requirements) > 0 {
			sb.WriteString("Requirements:\n")
			for _, r := range req.PlanningCtx.Requirements {
				fmt.Fprintf(&sb, "- %s\n", r)
			}
		}
		if len(req.PlanningCtx.Constraints) > 0 {
			sb.WriteString("Constraints:\n")
			for k, v := range req.PlanningCtx.Constraints {
				fmt.Fprintf(&sb, "- %s: %s\n", k, v)
			}
		}
		contextSection = sb.String()
	}

	// Build prompt
	prompt, renderErr := sp.templateLoader.render("planner/decompose.md", map[string]any{
		"MaxSteps":       sp.maxPlanSteps,
		"ContextSection": contextSection,
		"Input":          req.Input,
	})
	if renderErr != nil {
		return nil, fmt.Errorf("render decompose template: %w", renderErr)
	}

	// Session execution context (same rules as planSinglePhaseOnce).
	if req.SessionContext != "" {
		prompt += "\n\n" + req.SessionContext
		if req.Mode == "quick_plan" {
			prompt += "\n" + quickPlanUpgradeInstruction
		}
	}
	if extraSection != "" {
		prompt += "\n\n" + extraSection
	}

	// Run with timeout. RunOnceWithParts (not RunOnce): the session-scope
	// WithTaskScope stamp lives in chatWithFailoverRaw, which RunOnce's
	// nil-opts path reaches too — the stamp needs the ACCOUNTING session id,
	// which RunOnceWithParts snapshots from the loop's turnAccountingSessionID.
	// RunOnce passes the same conversation id through, so the two differ only
	// in scope plumbing; the planner's LLM dispatch must carry the owning
	// session scope so session-bound surfaces (llama-swap teardown registry,
	// sticky endpoint map) see the planner's dispatch as the session's.
	// PushTurnScope stamps req's task/session ids onto the loop for the
	// duration of this dispatch (restore after).
	restoreScope := plannerLoop.PushTurnScope(req.TaskID, req.SessionID)
	defer restoreScope()
	planCtx, cancel := context.WithTimeout(ctx, sp.plannerTimeout)
	defer cancel()

	conversationID := fmt.Sprintf("plan-%s-%s", req.TaskID, id.Generate(""))
	output, err := plannerLoop.RunOnceWithParts(planCtx, prompt, nil, conversationID)
	if err != nil {
		sp.recordMetric("strategic_planner.plan_generated", 1, map[string]string{"intent": req.Intent, "outcome": "failure"})
		return nil, fmt.Errorf("planner failed: %w", err)
	}

	sp.recordMetric("strategic_planner.plan_generated", 1, map[string]string{"intent": req.Intent, "outcome": "success"})

	// Parse JSON output
	steps, parseErr := sp.parsePlanOutput(req.TaskID, output)
	// Client agent override (researcher-extract e2e, 2026-09-15): stamp
	// every synthesized step with the overridden executor so the tactical
	// scheduler dispatches to the requested specialist instead of
	// re-picking from the tool-hint table.
	if req.AssignedAgent != "" {
		for _, s := range steps {
			s.AgentID = req.AssignedAgent
		}
	}
	if parseErr != nil {
		return nil, parseErr
	}

	sp.recordMetric("strategic_planner.plan_steps", float64(len(steps)), map[string]string{"intent": req.Intent})
	return steps, nil
}

// parsePlanOutput extracts steps from the planner LLM output.
func (sp *StrategicPlanner) parsePlanOutput(taskID, output string) ([]*task.TaskStep, error) {
	// Try to find JSON in the output (LLM might wrap it in markdown)
	jsonStr := ExtractJSON(output)
	if jsonStr == "" {
		return nil, fmt.Errorf("%w: no JSON found in planner output", ErrPlannerParse)
	}

	var plan plannerOutput
	if err := json.Unmarshal([]byte(jsonStr), &plan); err != nil {
		return nil, fmt.Errorf("%w: failed to parse plan JSON: %w", ErrPlannerParse, err)
	}

	if len(plan.Steps) == 0 {
		return nil, fmt.Errorf("%w", ErrPlannerEmptyPlan)
	}

	// Cap to max steps
	if len(plan.Steps) > sp.maxPlanSteps {
		plan.Steps = plan.Steps[:sp.maxPlanSteps]
	}

	// Convert to TaskStep objects
	steps := make([]*task.TaskStep, len(plan.Steps))
	stepIDs := make([]string, len(plan.Steps))

	// First pass: create steps and collect IDs
	for i, ps := range plan.Steps {
		step := task.NewTaskStep(taskID, ps.Description, i)
		step.ToolHint = sp.fitToolHint(taskID, ps.Description, sp.validateToolHint(taskID, ps.ToolHint))
		steps[i] = step
		stepIDs[i] = step.ID
	}

	// Second pass: resolve dependency indices to step IDs
	for i, ps := range plan.Steps {
		if len(ps.DependsOn) > 0 {
			deps := make([]string, 0, len(ps.DependsOn))
			for _, depIdx := range ps.DependsOn {
				if depIdx >= 0 && depIdx < len(stepIDs) && depIdx != i {
					deps = append(deps, stepIDs[depIdx])
				} else {
					sp.logger.Debug("filtering invalid dependency index",
						"task_id", taskID,
						"step_index", i,
						"invalid_dep_index", depIdx,
						"valid_range", fmt.Sprintf("[0,%d)", len(stepIDs)),
					)
				}
			}
			steps[i].DependsOn = deps
		}
	}

	sp.logger.Info("Parsed plan output",
		"task_id", taskID,
		"steps", len(steps),
	)

	return steps, nil
}

// createFallbackSteps creates a single step when planning fails. When a
// verified PlanningContext is present, the interview's distilled requirements
// and constraints are prepended to the step description so the executing agent
// has the verified context that was collected during the interview phase.
func (sp *StrategicPlanner) createFallbackSteps(req PlanRequest, parentRefs []string) []*task.TaskStep {
	description := req.Input
	// If a verified PlanningContext with substantive content exists, prepend
	// a "## Verified Context" section so the executing agent doesn't lose the
	// interview results.
	if req.PlanningCtx != nil && req.PlanningCtx.InterviewCompleted {
		pctx := req.PlanningCtx
		hasContent := pctx.TrueGoal != "" || len(pctx.Requirements) > 0 || len(pctx.Constraints) > 0
		if hasContent {
			var sb strings.Builder
			sb.WriteString("## Verified Context\n")
			if pctx.TrueGoal != "" {
				fmt.Fprintf(&sb, "True goal: %s\n", pctx.TrueGoal)
			}
			if len(pctx.Requirements) > 0 {
				sb.WriteString("Requirements:\n")
				for _, r := range pctx.Requirements {
					fmt.Fprintf(&sb, "- %s\n", r)
				}
			}
			if len(pctx.Constraints) > 0 {
				sb.WriteString("Constraints:\n")
				for k, v := range pctx.Constraints {
					fmt.Fprintf(&sb, "- %s: %s\n", k, v)
				}
			}
			sb.WriteString("\n")
			sb.WriteString(description)
			description = sb.String()
		}
	}

	step := task.NewTaskStep(req.TaskID, description, 0)
	step.ToolHint = req.Intent
	// Client agent override (researcher-extract e2e precedent, extended by
	// agent-groups leaf 04): the dispatcher's routed agent (result.AgentID,
	// persisted on the task via WithAssignedAgent) must survive the
	// direct-mode fallback — without this the empty AgentID re-entered the
	// tool-hint table here, so a grouped agent pinned by the classifier
	// ("aastub" owns the code lane) executed on the bundled coder instead
	// and its group policy record never applied. Same override rule as
	// runPlannerOnceWithPrompt's synthesized steps: explicit routing wins
	// over the hint table.
	if req.AssignedAgent != "" {
		step.AgentID = req.AssignedAgent
	}
	// Copy parent refs
	for _, ref := range parentRefs {
		step.AddMemoryRef(ref)
	}
	return []*task.TaskStep{step}
}

// artifactActionVerbs are the concrete production actions that, paired with
// an artifact noun, identify a single-artifact task (issue #53 direction 3).
var artifactActionVerbs = map[string]bool{
	"create": true, "write": true, "make": true, "add": true,
	"generate": true, "produce": true, "draft": true,
}

// artifactNouns are the concrete file-like deliverables a single-artifact
// task produces. Matched as substrings so "config file", "docs/", and
// "readme.md" all count.
var artifactNouns = []string{
	"file", "doc", "document", "readme", "config", "configuration",
	"manifest", "yaml", "yml", "json", "toml", "markdown", "note",
	"report", "spec", "template", "script", "guide", "changelog", "diagram",
}

// isSingleArtifactTask reports whether the task description carries a single
// concrete artifact action: a create/write/make-style verb plus a
// file/doc/config-style noun (case-insensitive). This is the deterministic
// detector for the empty-plan guard; it deliberately stays small and
// explainable over being clever.
func isSingleArtifactTask(input string) bool {
	if strings.TrimSpace(input) == "" {
		return false
	}
	lower := strings.ToLower(input)
	hasAction := false
	for verb := range artifactActionVerbs {
		if strings.Contains(lower, verb) {
			hasAction = true
			break
		}
	}
	if !hasAction {
		return false
	}
	for _, noun := range artifactNouns {
		if strings.Contains(lower, noun) {
			return true
		}
	}
	return false
}

// createDeterministicSingleStep builds the deterministic one-step plan for
// the empty-plan guard: a single step assigned to the coder carrying the
// task description as-is (issue #53 direction 3, pin 1). No LLM re-entry.
func (sp *StrategicPlanner) createDeterministicSingleStep(req PlanRequest) []*task.TaskStep {
	step := task.NewTaskStep(req.TaskID, req.Input, 0)
	step.ToolHint = req.Intent
	step.AgentID = config.AgentIDCoder
	return []*task.TaskStep{step}
}

// markPlanDegraded records the plan-quality marker (e.g. 'degraded:
// deterministic single-step') in the task's persisted metadata under the
// 'plan_quality' key. Best-effort: a persistence failure is logged, never
// fatal (the guard's step is still better than a replan loop).
func (sp *StrategicPlanner) markPlanDegraded(taskID, marker string) {
	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		sp.logger.Warn("empty-plan guard: task vanished before degraded marker write",
			"task_id", taskID, "error", err,
		)
		return
	}
	meta := map[string]any{}
	if len(t.Metadata) > 0 {
		if err := json.Unmarshal(t.Metadata, &meta); err != nil {
			sp.logger.Warn("empty-plan guard: unparseable task metadata for degraded marker",
				"task_id", taskID, "error", err,
			)
			meta = map[string]any{}
		}
	}
	meta["plan_quality"] = marker
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		sp.logger.Warn("empty-plan guard: failed to marshal degraded marker",
			"task_id", taskID, "error", err,
		)
		return
	}
	t.Metadata = json.RawMessage(metaJSON)
	if err := sp.taskStore.Update(t); err != nil {
		sp.logger.Warn("empty-plan guard: failed to persist degraded marker",
			"task_id", taskID, "error", err,
		)
	}
}

// readPersistedPlanQuality reads the persisted 'plan_quality' metadata value
// for the task, returning "" when absent, unparsable, or on store errors.
func (sp *StrategicPlanner) readPersistedPlanQuality(taskID string) string {
	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil || len(t.Metadata) == 0 {
		return ""
	}
	meta := map[string]any{}
	if err := json.Unmarshal(t.Metadata, &meta); err != nil {
		return ""
	}
	if q, ok := meta["plan_quality"].(string); ok {
		return q
	}
	return ""
}

// mergePlanQualityIntoMetadata sets the 'plan_quality' key in the given
// metadata JSON (creating it when empty) and returns the merged JSON. On an
// unparseable payload the original metadata is returned unchanged — the
// merge is best-effort, never destructive.
func mergePlanQualityIntoMetadata(metadataJSON []byte, planQuality string) json.RawMessage {
	meta := map[string]any{}
	if len(metadataJSON) > 0 {
		if err := json.Unmarshal(metadataJSON, &meta); err != nil {
			return metadataJSON
		}
	}
	meta["plan_quality"] = planQuality
	merged, err := json.Marshal(meta)
	if err != nil {
		return metadataJSON
	}
	return json.RawMessage(merged)
}

// failTaskWithReason fails the task immediately with an honest reason
// (issue #53 direction 3, pin 2): persists StateFailed and publishes
// task.failed so clients learn of the failure directly (week bughunt
// 2026-09-17 F11 shape). Best-effort on persistence errors.
func (sp *StrategicPlanner) failTaskWithReason(taskID, reason string) {
	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		sp.logger.Warn("empty-plan guard: task vanished before honest-failure write",
			"task_id", taskID, "error", err,
		)
		sp.publishEvent("task.failed", map[string]any{
			KeyTaskID:                taskID,
			string(MessageTypeError): reason,
		})
		return
	}
	t.SetState(task.StateFailed)
	if updateErr := sp.taskStore.Update(t); updateErr != nil {
		sp.logger.Error("empty-plan guard: failed to persist failed state",
			"task_id", taskID, "error", updateErr,
		)
	}
	sp.publishEvent("task.failed", map[string]any{
		KeyTaskID:                taskID,
		"name":                   t.Name,
		string(MessageTypeError): reason,
		"linked_sessions":        t.LinkedSessions,
	})
}

// planPairSession creates a pair session for the task instead of
// independent steps. It creates two placeholder steps (actor + reviewer)
// and publishes a pair session creation event.
// Renamed from createPairSessionPlan in Thread D Task 5.
func (sp *StrategicPlanner) planPairSession(ctx context.Context, req PlanRequest, parentMemoryRefs []string) ([]*task.TaskStep, error) {
	if sp.pairManager == nil {
		return nil, fmt.Errorf("pair manager not configured")
	}
	session := sp.pairManager.CreateSession(
		req.TaskID,
		req.Input,
		sp.selectActorAgent(req.Intent),
		sp.selectReviewerAgent(req.Intent),
		DefaultPairMaxRounds,
	)

	// Extract criteria from the input (simple heuristic: split on sentences)
	criteria := sp.extractCriteria(req.Input)
	session.SetCriteria(criteria)

	// Create actor step (first round)
	actorStep := task.NewTaskStep(req.TaskID, fmt.Sprintf("[pair:actor] %s", req.Input), 0)
	actorStep.ToolHint = req.Intent
	actorStep.AgentID = session.ActorAgentID
	for _, ref := range parentMemoryRefs {
		actorStep.AddMemoryRef(ref)
	}
	session.AddStepID(actorStep.ID)

	// Create reviewer step (depends on actor)
	reviewerStep := task.NewTaskStep(req.TaskID, fmt.Sprintf("[pair:reviewer] review %s", req.Input), 1)
	reviewerStep.ToolHint = string(IntentReview)
	reviewerStep.AgentID = session.ReviewerAgentID
	reviewerStep.DependsOn = []string{actorStep.ID}
	for _, ref := range parentMemoryRefs {
		reviewerStep.AddMemoryRef(ref)
	}
	session.AddStepID(reviewerStep.ID)

	sp.logger.Info("Created pair session plan",
		"task_id", req.TaskID,
		"session_id", session.ID,
		"actor", session.ActorAgentID,
		"reviewer", session.ReviewerAgentID,
		"criteria", len(criteria),
	)

	sp.recordMetric("strategic_planner.pair_session", 1, map[string]string{"intent": req.Intent})

	// Publish pair session created event
	sp.publishEvent("pair.session_created", map[string]any{
		KeyTaskID:    req.TaskID,
		"session_id": session.ID,
		"actor":      session.ActorAgentID,
		"reviewer":   session.ReviewerAgentID,
		"max_rounds": session.MaxRounds,
		"criteria":   criteria,
	})

	return []*task.TaskStep{actorStep, reviewerStep}, nil
}

// selectActorAgent chooses the actor agent for a pair session based on intent.
func (sp *StrategicPlanner) selectActorAgent(intent string) string {
	rt := sp.routing
	if rt == nil {
		rt = NewDefaultRoutingTable()
	}
	return rt.ActorFor(intent)
}

// selectReviewerAgent chooses the reviewer agent for a pair session based on intent.
func (sp *StrategicPlanner) selectReviewerAgent(intent string) string {
	rt := sp.routing
	if rt == nil {
		rt = NewDefaultRoutingTable()
	}
	return rt.ReviewerFor(intent)
}

// abbrevRe matches common abbreviations that end with "." but should not be
// treated as sentence boundaries when followed by another sentence. Also
// matches decimal-number prefixes (digit followed by ".").
var abbrevRe = regexp.MustCompile(`(?i)\b(?:e\.g|i\.e|etc|vs|mr|mrs|ms|dr|prof|sr|jr|st|approx|fig|cf|al)\.\s+\S`)

// decimalPointRe matches a digit-prefixed decimal point followed by a digit,
// e.g. "3.14" — should not be treated as a sentence boundary.
var decimalPointRe = regexp.MustCompile(`\d\.\d`)

// sentenceSplitRe matches sentence-ending punctuation followed by whitespace,
// pipe, or newline. This is the primary split pattern used after protecting
// abbreviations and decimal points.
var sentenceSplitRe = regexp.MustCompile(`[.!?]\s+|\||\n`)

// splitSentenceBoundaries splits input on sentence boundaries. It avoids
// splitting on common abbreviations such as "e.g.", "i.e.", "Mr.", "etc." and
// on decimal numbers like "3.14". Pipe and newline always split.
func splitSentenceBoundaries(input string) []string {
	// Protect abbreviations and decimals by replacing their internal ". " with
	// a placeholder before splitting. This is the simplest RE2-compatible way
	// to exclude these patterns without lookahead support.
	protected := input
	protected = abbrevRe.ReplaceAllStringFunc(protected, func(match string) string {
		// Replace the ". " between abbreviation and next word with ".\u00A0"
		// (non-breaking space) so the sentence-split regex won't match it.
		return strings.Replace(match, ". ", ".\u00A0", 1)
	})
	protected = decimalPointRe.ReplaceAllStringFunc(protected, func(match string) string {
		return strings.Replace(match, ".", "\u2009", 1) // thin space as decimal sep
	})

	pieces := sentenceSplitRe.Split(protected, -1)

	// Restore protected characters.
	for i, p := range pieces {
		pieces[i] = strings.ReplaceAll(p, "\u00A0", " ")
		pieces[i] = strings.ReplaceAll(pieces[i], "\u2009", ".")
	}
	return pieces
}

// extractCriteria extracts simple criteria from a task description.
// Splits on sentence boundaries (avoiding common abbreviations) and filters
// trivially short items.
func (sp *StrategicPlanner) extractCriteria(input string) []string {
	// Split on regex sentence boundaries instead of naive ". " which breaks on
	// abbreviations such as "e.g.", "i.e.", and decimals like "3.14".
	pieces := splitSentenceBoundaries(input)

	var criteria []string
	for _, line := range pieces {
		trimmed := strings.TrimSpace(line)
		// Skip headers, empty lines, and trivially short items
		if len(trimmed) < 10 || strings.HasPrefix(trimmed, "#") {
			continue
		}
		criteria = append(criteria, trimmed)
	}

	// If no criteria extracted, use the whole input as one criterion
	if len(criteria) == 0 {
		criteria = []string{input}
	}

	return criteria
}

// ReplanFailedTask re-plans a failed task into smaller steps for retry.
// This is called by the EscalationManager when a task fails and needs to be
// broken down into more manageable pieces.
func (sp *StrategicPlanner) ReplanFailedTask(ctx context.Context, taskID, failureReason string) error {
	sp.logger.Info("Re-planning failed task",
		"task_id", taskID,
		"failure_reason", failureReason,
	)

	if sp.taskStore == nil {
		return fmt.Errorf("task store not available for re-planning")
	}

	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}

	// Get any completed steps to avoid re-doing them
	var completedSteps []*task.TaskStep
	if sp.stepStore != nil {
		var err error
		completedSteps, err = sp.stepStore.ListByTaskID(taskID)
		if err != nil {
			sp.logger.Error("Failed to list steps for re-plan", "error", err)
		}
	}

	// Classify the existing steps into completed (successfully terminal)
	// vs. uncompleted so the planner knows what's left to retry or finish.
	// Failed steps additionally feed the failure-aware block below
	// (issue #58 capability 2): the digest's first-line-only Failure line
	// carries the shape of the failure but not the concrete tool/args/
	// error text, so the planner kept re-emitting schema-invalid calls
	// (e2e 2026-09-23 GiqWsG).
	var completedDescs, remainingDescs []string
	var failedSteps []stepFailure
	for _, s := range completedSteps {
		if s.State.IsSuccessfullyTerminal() {
			completedDescs = append(completedDescs, s.Description)
			continue
		}
		remainingDescs = append(remainingDescs, s.Description)
		if s.State == task.StepFailed {
			failedSteps = append(failedSteps, stepFailure{
				Description: s.Description,
				Agent:       s.AgentID,
				Error:       s.Result,
			})
		}
	}

	// F-B4 (2026-09-18 e2e): the failure reason used to be embedded VERBATIM
	// into the replan prompt. A coder cycle-abort result — the full step
	// result, and transitively much of the loop's conversation — flowed
	// straight back into the next plan request; the escalation manager
	// replanned 3+ times, each replan replayed the transcript into a fresh
	// loop (27 unbacked-claims nudges, context regrowth to llama.cpp 500
	// "Context size has been exceeded"). The planner needs the failure's
	// shape, never the transcript: buildReplanDigest carries the task
	// description, the step split, and a first-line-only bounded reason.
	replanDesc := buildReplanDigest(t.Description, completedDescs, remainingDescs, failureReason)

	// Tiered-iteration leaf 01: read the escalation level the escalation
	// manager recorded on task metadata (single source of truth). 0 =
	// unknown level — never guessed.
	req := PlanRequest{
		TaskID:        taskID,
		Input:         replanDesc,
		Intent:        string(IntentPlan),
		ReplanAttempt: replanAttemptFromTask(t),
		// Complexity signal (issue #58): a replan is never trivial — the
		// first attempt already failed, so downstream routing must treat
		// the request as at least TierStandard.
		IsReplan: true,
	}

	// Failure-aware replan context (issue #58 capability 2): attach the
	// concrete per-failed-step error block AFTER the digest content by
	// reusing SessionContext — prompt templates already append this field,
	// so no template changes are needed. Empty when no step failed (e.g.
	// the escalation fired from a non-step failure signal).
	if failureBlock := buildFailureBlock(failedSteps); failureBlock != "" {
		req.SessionContext = failureBlock
	}

	return sp.Plan(ctx, req)
}

// requiresApproval returns true when the plan must be paused for user sign-off
// before execution. Triggers on either an un-approved completed interview OR a
// plan whose step count exceeds the configured complexity threshold.
func (sp *StrategicPlanner) requiresApproval(req PlanRequest, steps []*task.TaskStep) bool {
	// Quickplan executes to completion with no approval pause
	// (quickplan-mode leaf 02 / master Contract 2). An interview-approved
	// planning context still blocks when the user has not approved.
	if req.Mode == "quick_plan" {
		if req.PlanningCtx != nil && req.PlanningCtx.InterviewCompleted && !req.PlanningCtx.UserApproved {
			return true
		}
		return false
	}
	// Interview-completed but not yet user-approved.
	if req.PlanningCtx != nil && req.PlanningCtx.InterviewCompleted && !req.PlanningCtx.UserApproved {
		return true
	}
	// Complexity-based gate: many-step plans need review even without interview.
	if sp.approvalStepThreshold > 0 && len(steps) >= sp.approvalStepThreshold {
		return true
	}
	return false
}

// awaitUserApproval stores the generated plan steps in the task metadata,
// sets the task to StateAwaitingApproval, and publishes a pending_approval
// event so the TUI/transport layer can present the plan to the user.
func (sp *StrategicPlanner) awaitUserApproval(ctx context.Context, t *task.Task, steps []*task.TaskStep, req PlanRequest) error {
	// Build plan summary for the event payload.
	summaries := make([]map[string]string, 0, len(steps))
	for i, step := range steps {
		summaries = append(summaries, map[string]string{
			"sequence":    fmt.Sprintf("%d", i),
			"description": step.Description,
			"tool_hint":   step.ToolHint,
		})
	}

	// Serialize the steps into task metadata under the "pending_steps" key.
	if err := sp.storePendingSteps(t, steps); err != nil {
		sp.logger.Error("Failed to store pending steps for approval", "error", err)
		return fmt.Errorf("failed to store pending steps: %w", err)
	}

	// H12: atomic counter set + counter-free state write — the full-row
	// Update would erase concurrent counter increments with stale
	// snapshot values.
	if err := sp.taskStore.SetPlanCounters(req.TaskID, len(steps), 0, 0); err != nil {
		sp.logger.Error("Failed to set task counters for approval gate", "error", err)
	}
	t.SetState(task.StateAwaitingApproval)
	if err := sp.taskStore.UpdateWithoutCounters(t); err != nil {
		sp.logger.Error("Failed to update task to awaiting_approval", "error", err)
		return fmt.Errorf("failed to update task state: %w", err)
	}

	sp.logger.Info("Plan awaiting user approval",
		"task_id", req.TaskID,
		"steps", len(steps),
	)

	sp.recordMetric("strategic_planner.approval_gate", 1, nil)

	// C7 activity heartbeat: entering the approval gate is activity on
	// the tracked turn (the exemption keeps the parked turn safe; this
	// refreshes liveness so the post-approval executing window starts
	// fresh).
	sp.touchTurnLiveness(req.TaskID)

	sp.publishEvent("task.pending_approval", map[string]any{
		KeyTaskID:    req.TaskID,
		"session_id": req.SessionID,
		"steps":      summaries,
		"total":      len(steps),
	})

	return nil
}

// ApprovePlan resumes a plan that was paused at the approval gate.
// It loads the persisted steps, sets UserApproved on the planning context,
// transitions to StateExecuting, and triggers scheduling.
func (sp *StrategicPlanner) ApprovePlan(ctx context.Context, taskID string) error {
	sp.logger.Info("Approving plan", "task_id", taskID)

	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	if t.State != task.StateAwaitingApproval {
		return fmt.Errorf("task %s is in state %q, expected %q", taskID, t.State, task.StateAwaitingApproval)
	}

	// Extract pending steps from task metadata.
	steps, err := sp.extractPendingSteps(t)
	if err != nil {
		return fmt.Errorf("failed to extract pending steps for task %s: %w", taskID, err)
	}
	if len(steps) == 0 {
		return fmt.Errorf("no pending steps found for task %s", taskID)
	}

	// Mark the planning context as user-approved.
	if len(t.Metadata) > 0 {
		var meta map[string]json.RawMessage
		if json.Unmarshal(t.Metadata, &meta) == nil {
			if pctxRaw, ok := meta["planning_context"]; ok {
				var pctx plan.PlanningContext
				if json.Unmarshal(pctxRaw, &pctx) == nil {
					pctx.UserApproved = true
					if updated, err := json.Marshal(pctx); err == nil {
						meta["planning_context"] = updated
					}
				}
			}
			if merged, err := json.Marshal(meta); err == nil {
				t.Metadata = merged
			}
		}
	}

	// Remove the pending_steps key from metadata since steps will be persisted now.
	t.Metadata = removeMetadataKey(t.Metadata, "pending_steps")

	// Persist steps
	for _, step := range steps {
		if err := sp.stepStore.Create(step); err != nil {
			sp.logger.Error("Failed to persist step on approval", "step_id", step.ID, "error", err)
			return fmt.Errorf("failed to persist steps: %w", err)
		}
	}

	// Generate spec from planned steps.
	spec := GenerateSpecFromSteps(steps)
	StoreSpecInTask(t, spec)
	sp.logger.Info("Generated task spec on approval",
		"task_id", taskID,
		"criteria_count", len(spec.Criteria),
	)

	// Transition to executing.
	t.SetState(task.StateExecuting)
	if err := sp.taskStore.Update(t); err != nil {
		sp.logger.Error("Failed to update task after approval", "error", err)
		return fmt.Errorf("failed to update task: %w", err)
	}

	// Promote root steps (no dependencies) to ready.
	promoted, err := sp.stepStore.PromoteReadySteps(taskID)
	if err != nil {
		sp.logger.Error("Failed to promote ready steps on approval", "error", err)
	} else {
		sp.logger.Info("Promoted root steps after approval",
			"task_id", taskID,
			"promoted", len(promoted),
			"total_steps", len(steps),
		)
	}

	sp.publishEvent("task.approved", map[string]any{
		KeyTaskID:     taskID,
		"total_steps": len(steps),
		"ready_steps": len(promoted),
	})

	sp.publishEvent("orchestrator.schedule", map[string]any{
		KeyTaskID: taskID,
	})

	sp.logger.Info("Plan approved and scheduled", "task_id", taskID)
	// C7 activity heartbeat: the human approval decision is activity;
	// refresh liveness before the executing phase begins.
	sp.touchTurnLiveness(taskID)
	return nil
}

// RejectPlan cancels a plan that was awaiting approval.
// It sets the task to StateRejected and publishes a rejection event.
func (sp *StrategicPlanner) RejectPlan(ctx context.Context, taskID string, reason string) error {
	sp.logger.Info("Rejecting plan", "task_id", taskID, "reason", reason)

	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	if t.State != task.StateAwaitingApproval {
		return fmt.Errorf("task %s is in state %q, expected %q", taskID, t.State, task.StateAwaitingApproval)
	}

	// Clean up pending steps from metadata.
	t.Metadata = removeMetadataKey(t.Metadata, "pending_steps")

	t.SetState(task.StateRejected)
	if err := sp.taskStore.Update(t); err != nil {
		sp.logger.Error("Failed to update task after rejection", "error", err)
		return fmt.Errorf("failed to update task: %w", err)
	}

	// Dependency-cascade producer (issue #272): the rejected plan task is a
	// BLOCKER — every still-PENDING dependent task (Task.InheritedFrom ==
	// this task) can never start. Park them at StateBlocked through the
	// same LEGAL pending -> blocked producer the tactical failure
	// finalization sites use. Best-effort, after the rejection has landed;
	// unwired (nil seam, legacy callers/tests) = no dependents listing.
	if sp.depCascadeFunc != nil {
		sp.depCascadeFunc(taskID, "blocker plan rejected")
	}

	sp.publishEvent("task.rejected", map[string]any{
		KeyTaskID: taskID,
		"reason":  reason,
	})

	sp.logger.Info("Plan rejected", "task_id", taskID)
	return nil
}

// storePendingSteps serializes steps and stores them in the task metadata under the
// "pending_steps" key, merging with any existing metadata.
func (sp *StrategicPlanner) storePendingSteps(t *task.Task, steps []*task.TaskStep) error {
	pendingStepsData, err := json.Marshal(steps)
	if err != nil {
		return fmt.Errorf("failed to marshal pending steps: %w", err)
	}
	t.Metadata = mergeMetadata(t.Metadata, map[string]json.RawMessage{
		"pending_steps": pendingStepsData,
	})
	return nil
}

// extractPendingSteps deserializes steps from the task's "pending_steps" metadata key.
func (sp *StrategicPlanner) extractPendingSteps(t *task.Task) ([]*task.TaskStep, error) {
	if len(t.Metadata) == 0 {
		return nil, fmt.Errorf("task has no metadata")
	}

	var meta map[string]json.RawMessage
	if err := json.Unmarshal(t.Metadata, &meta); err != nil {
		return nil, fmt.Errorf("failed to parse task metadata: %w", err)
	}

	raw, ok := meta["pending_steps"]
	if !ok {
		return nil, fmt.Errorf("no pending_steps in metadata")
	}

	var steps []*task.TaskStep
	if err := json.Unmarshal(raw, &steps); err != nil {
		return nil, fmt.Errorf("failed to unmarshal pending steps: %w", err)
	}
	return steps, nil
}

// mergeMetadata merges a set of key-value pairs into existing JSON metadata.
// If existing is nil/empty, it creates a fresh object.
func mergeMetadata(existing json.RawMessage, kv map[string]json.RawMessage) json.RawMessage {
	var meta map[string]json.RawMessage
	if len(existing) > 0 {
		if json.Unmarshal(existing, &meta) != nil {
			meta = make(map[string]json.RawMessage)
		}
	} else {
		meta = make(map[string]json.RawMessage)
	}
	maps.Copy(meta, kv)
	merged, err := json.Marshal(meta)
	if err != nil {
		return existing
	}
	return merged
}

// removeMetadataKey removes a single key from the task's JSON metadata map.
func removeMetadataKey(existing json.RawMessage, key string) json.RawMessage {
	if len(existing) == 0 {
		return existing
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(existing, &meta) != nil {
		return existing
	}
	delete(meta, key)
	merged, err := json.Marshal(meta)
	if err != nil {
		return existing
	}
	return merged
}

func (sp *StrategicPlanner) publishEvent(topic string, data map[string]any) {
	if sp.bus == nil {
		return
	}

	msg, err := models.NewBusMessage(models.MessageTypeEvent, "strategic-planner", data)
	if err != nil {
		sp.logger.Error("Failed to create bus message", "error", err)
		return
	}

	// C6 (01-safety/03): task terminals (completed/failed/rejected) are
	// per-task-once: losing one breaks every awaiting client's state
	// machine, so they publish blocking (5s bounded wait, Error-logged on
	// timeout). All other planner events stay non-blocking.
	if bus.IsCriticalTopic(topic) {
		sp.bus.PublishBlocking(topic, msg)
		return
	}
	sp.bus.Publish(topic, msg)
}

// recordMetric emits a planner metric when a metrics store is configured.
// All calls are nil-guarded so the planner works without metrics.
func (sp *StrategicPlanner) recordMetric(name string, value float64, tags map[string]string) {
	if sp.metricsStore != nil {
		sp.metricsStore.Record(name, value, tags)
	}
}

// escalationLevelMetadataKey is the task.Metadata key the escalation
// manager writes the current escalation level under (tiered-iteration
// leaf 01). Task metadata is the single source of truth for replan
// attempts: the in-memory escalations map does not survive a daemon
// restart, and ReplanFailedTask has no EscalationManager handle.
const escalationLevelMetadataKey = "escalation_level"

// tierForRequest classifies a plan request for routing in Plan().
// EvaluatePlanComplexity stays pure (3 signals); the replan-attempt
// policy lives here: a second or later replan attempt forces TierComplex
// regardless of the evaluator's signal. ReplanAttempt 0 = unknown/not a
// replan — the evaluator's verdict stands.
func tierForRequest(req PlanRequest) ComplexityTier {
	if req.ReplanAttempt >= 2 {
		return TierComplex
	}
	return EvaluatePlanComplexity(req)
}

// logPlanTierSelected emits the leaf-04 structured plan-time log line:
// exactly ONE per plan request, naming the tier and the task id so the
// eval corpus can join log ground truth to request outcomes. The tier
// metric (strategic_planner.tier) is the machine counter; this line is
// the human/audit view of the same decision.
func (sp *StrategicPlanner) logPlanTierSelected(tier ComplexityTier, req PlanRequest) {
	sp.logger.Info("plan tier selected",
		"tier", string(tier),
		"replan_attempt", req.ReplanAttempt,
		"task_id", req.TaskID,
	)
}

// writeEscalationLevelToTask persists the current escalation level on the
// task's metadata so replan sites can read it back into PlanRequest
// without access to the EscalationManager's in-memory map.
func writeEscalationLevelToTask(ts *task.Store, t *task.Task, level int) error {
	if ts == nil || t == nil {
		return nil
	}
	t.Metadata = mergeMetadata(t.Metadata, map[string]json.RawMessage{
		escalationLevelMetadataKey: json.RawMessage(fmt.Sprintf("%d", level)),
	})
	if err := ts.Update(t); err != nil {
		return fmt.Errorf("persist escalation level on task %s: %w", t.ID, err)
	}
	return nil
}

// replanAttemptFromTask reads the escalation level recorded on the task's
// metadata. Returns 0 (unknown) when the key is absent or unparsable —
// callers must never guess a count.
func replanAttemptFromTask(t *task.Task) int {
	if t == nil || len(t.Metadata) == 0 {
		return 0
	}
	var meta map[string]json.RawMessage
	if json.Unmarshal(t.Metadata, &meta) != nil {
		return 0
	}
	raw, ok := meta[escalationLevelMetadataKey]
	if !ok {
		return 0
	}
	var level int
	if json.Unmarshal(raw, &level) != nil {
		return 0
	}
	if level < 0 {
		return 0
	}
	return level
}

// markDraftComplexity stamps a `complexity: <tier>` marker on the task's
// draft metadata so the interactive surface knows more critique rounds
// apply (tiered-iteration leaf 01, work item 2). Follows storeDraft's
// metadata-merge pattern; no-op for non-complex tiers.
func (sp *StrategicPlanner) markDraftComplexity(taskID string, tier ComplexityTier) error {
	if tier != TierComplex {
		return nil
	}
	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		return fmt.Errorf("task not found: %s", taskID)
	}
	t.Metadata = mergeMetadata(t.Metadata, map[string]json.RawMessage{
		"complexity": json.RawMessage(fmt.Sprintf("%q", string(tier))),
	})
	if err := sp.taskStore.Update(t); err != nil {
		return fmt.Errorf("persist draft complexity marker on task %s: %w", taskID, err)
	}
	return nil
}

// parsePhaseOutput extracts phases from planner LLM output and runs a
// validate-and-repair pass: drop empty phases, cap count, repair invalid
// enum kinds to "file", drop dangling depends_on indices, downgrade dangling
// consumes (references to nothing any phase produces) to optional.
//
// This is the core of the 4-layer malformed-output defense:
//  1. ExtractJSON — strips markdown fences / surrounding prose.
//  2. json.Unmarshal — structural validation.
//  3. Repair pass — normalizes or drops invalid entries.
//  4. Cap — enforces maxPhases ceiling.
//
// Returns an error if no phases survive the repair pass.
func parsePhaseOutput(raw string, maxPhases int) (*plannerPhaseOutput, error) {
	jsonStr := ExtractJSON(raw)
	if jsonStr == "" {
		return nil, fmt.Errorf("no JSON found in phase planner output")
	}
	var out plannerPhaseOutput
	if err := json.Unmarshal([]byte(jsonStr), &out); err != nil {
		return nil, fmt.Errorf("parse phase JSON: %w", err)
	}

	// Repair pass: drop empty phases, repair invalid kinds, remap depends_on.
	// We build an oldIndex→newIndex mapping so that depends_on indices stay
	// valid after phases are dropped.
	filtered := make([]PlanPhaseSpec, 0, len(out.Phases))
	oldToNew := make(map[int]int, len(out.Phases))
	for origIdx, p := range out.Phases {
		// Drop phases with no name AND no steps (LLM cruft).
		if p.Name == "" && len(p.Steps) == 0 {
			continue
		}
		oldToNew[origIdx] = len(filtered)
		// Repair invalid kinds on produces.
		for i := range p.Produces {
			if !p.Produces[i].IsValidKind() {
				p.Produces[i].Kind = "file"
			}
		}
		// Repair invalid kinds on consumes.
		for i := range p.Consumes {
			if !p.Consumes[i].IsValidKind() {
				p.Consumes[i].Kind = "file"
			}
		}
		// Remap depends_on indices: only keep deps that survived filtering,
		// and translate them to the new (filtered) index space.
		remappedDeps := make([]int, 0, len(p.DependsOn))
		for _, idx := range p.DependsOn {
			if newIdx, ok := oldToNew[idx]; ok {
				remappedDeps = append(remappedDeps, newIdx)
			}
		}
		p.DependsOn = remappedDeps
		filtered = append(filtered, p)
	}
	out.Phases = filtered

	// Cap phase count.
	if maxPhases > 0 && len(out.Phases) > maxPhases {
		out.Phases = out.Phases[:maxPhases]
		// Re-validate depends_on after truncation: drop indices that point
		// past the truncated list.
		for i := range out.Phases {
			validDeps := make([]int, 0, len(out.Phases[i].DependsOn))
			for _, idx := range out.Phases[i].DependsOn {
				if idx >= 0 && idx < len(out.Phases) {
					validDeps = append(validDeps, idx)
				}
			}
			out.Phases[i].DependsOn = validDeps
		}
	}

	// Repair dangling consumes: if a consume references a name that no phase
	// produces, downgrade it to optional so checkPhaseReady won't block.
	producedNames := make(map[string]struct{})
	for _, p := range out.Phases {
		for _, a := range p.Produces {
			producedNames[a.Name] = struct{}{}
		}
	}
	for i := range out.Phases {
		for j := range out.Phases[i].Consumes {
			if _, ok := producedNames[out.Phases[i].Consumes[j].Name]; !ok {
				out.Phases[i].Consumes[j].Required = false
			}
		}
	}

	if len(out.Phases) == 0 {
		return nil, fmt.Errorf("planner produced no valid phases")
	}
	return &out, nil
}

// checkPhaseReady returns an error if any required consume is missing from
// the store. Optional consumes are best-effort and never block.
func checkPhaseReady(phase *PlanPhaseSpec, store *artifactStore) error {
	for _, c := range phase.Consumes {
		if c.Required && !store.Has(c.Name) {
			return fmt.Errorf("phase %q requires %q but it wasn't produced",
				phase.Name, c.Name)
		}
	}
	return nil
}
