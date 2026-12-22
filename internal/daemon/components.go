// Package daemon provides the main daemon lifecycle management.
package daemon

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/activity"
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/auditlog"
	authpkg "github.com/bhodgens/meept/internal/auth"
	bkpkg "github.com/bhodgens/meept/internal/backup"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/calendar"
	"github.com/bhodgens/meept/internal/cluster"
	"github.com/bhodgens/meept/internal/code/ast"
	"github.com/bhodgens/meept/internal/code/lsp"
	"github.com/bhodgens/meept/internal/comm/slack"
	"github.com/bhodgens/meept/internal/comm/telegram"
	"github.com/bhodgens/meept/internal/comm/web"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/debug"
	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/githubsvc"
	"github.com/bhodgens/meept/internal/intake"
	"github.com/bhodgens/meept/internal/jevgate"
	"github.com/bhodgens/meept/internal/learning"
	"github.com/bhodgens/meept/internal/ledger"
	"github.com/bhodgens/meept/internal/lint"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/memory/knowledge"
	"github.com/bhodgens/meept/internal/memory/memvid"
	memsync "github.com/bhodgens/meept/internal/memory/sync"
	"github.com/bhodgens/meept/internal/memory/working"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/placement"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/preferences"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/pty"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/repomap"
	"github.com/bhodgens/meept/internal/resources"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/runtime"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/secrets"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/security/pii"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/toolprov"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/bhodgens/meept/internal/validator"
	"github.com/bhodgens/meept/internal/voice"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
	"github.com/bhodgens/meept/internal/weather"
	"github.com/bhodgens/meept/internal/worker"
	"github.com/bhodgens/meept/internal/workspace"
	"github.com/bhodgens/meept/pkg/security"
)

// Status map key and state value constants.
const (
	KeyStatus    = "status"
	StateRunning = "running"
)

// Components holds all the daemon components.
type Components struct {
	ctx      context.Context    // lifecycle context, cancelled on Stop
	cancel   context.CancelFunc // cancels the lifecycle context
	stopOnce sync.Once          // ensures Stop() is idempotent

	Config                *config.Config
	ModelsConfig          *config.ModelsConfig
	ModelsConfigPath      string // resolved models.json5 path ("<injected>" when injected)
	LLMClient             *llm.Client
	ClassifierClient      *llm.Client      // Separate client for intent classification (nil = use LLMClient)
	ClassifierModelConfig *llm.ModelConfig // Resolved model config for the classifier endpoint (for token caps)
	SummarizerClient      *llm.Client      // Separate client for session summarization (nil = use LLMClient)
	// TranscriptSummarizerClient is the dedicated summarizer for
	// transcript_fetch's summarize mode. Non-nil ONLY when
	// [transcript] summarize_enabled is true AND summarize_model names a
	// model; nil means summarize mode uses SummarizerClient (chain
	// default) when enabled.
	TranscriptSummarizerClient *llm.Client
	// ExtractClient is the dedicated client for the json_extract tool
	// (extract_model slot in models.json5). Nil = json_extract reports
	// not-configured; the tool never falls back to the chat model.
	ExtractClient *llm.Client
	// MemoryModelClient is the dedicated client for ambient epistemic
	// extraction + distill summarization (memory_model slot in
	// models.json5). Nil = those paths use the general chat client
	// (LLMProvider/LLMClient).
	MemoryModelClient *llm.Client
	// PlannerModelClient is the dedicated client for the strategic
	// planner (planner_model slot in models.json5; issue #53 direction
	// 4). Non-nil only when planner_model names a resolvable model; nil =
	// the planner loop uses its agent default (general chat chain), the
	// pre-slot behavior.
	PlannerModelClient *llm.Client
	// CriticModelClient is the dedicated client for the fresh-context
	// plan critic round 1 (critic_model slot in models.json5; contract
	// C9 in plan-20261101-fresh-context-critic). Built ONLY when
	// critic_model names a resolvable model; nil = the critic round
	// falls back to the planner chatter (C2 allows that for round 1
	// only).
	CriticModelClient *llm.Client
	// HostileCriticModelClient is the dedicated client for the hostile
	// second-pass critic (hostile_critic_model slot; contract C9). Built
	// ONLY when hostile_critic_model names a resolvable model; nil = the
	// pass is SKIPPED (C5), never a planner-chatter fallback. Same-model
	// skip is a runtime (C5) check, not a wiring-level one.
	HostileCriticModelClient *llm.Client
	LLMResolver              *llm.Resolver
	ToolRegistry             *tools.Registry
	SecurityChecker          *security.PermissionChecker
	BudgetCleanupStop        chan struct{} // Stop channel for budget periodic cleanup
	// EvolverPlanStore backs the evolver-DEDICATED PlanManager (plan sink).
	// Owned by the evolver wiring, NOT the shared plan system: closed in
	// stopComponents, never by the daemon's plan-store shutdown.
	EvolverPlanStore  *plan.SQLiteStore
	EvolverPlanCancel context.CancelFunc // cancels the evolver sink lifecycle context
	// EvolverPlanCtx is the sink lifecycle context created with the store
	// above; the approval actuator (leaf 03) runs sink-scoped work on it.
	EvolverPlanCtx context.Context
	// EvolverPlanManager is the PlanManager the evolver parks its plans in:
	// the dedicated sink manager when available, else the shared manager
	// (fallback). The approval bridge resolves evolver plan IDs through it
	// FIRST -- evolver plans are stored in this manager's store, not the
	// shared one.
	EvolverPlanManager *plan.PlanManager
	// EvolverPlanApprovalBridge dispatches approved evolver plans (leaf 03):
	// subscribes to plan.approved and invokes the evolver's
	// ApplyApprovedPlan. Nil when the evolver/plan system is absent; wired
	// by wireEvolverApprovalBridge after initializeSkillEvolver.
	EvolverPlanApprovalBridge *EvolverApprovalBridge
	SecurityOrchestrator      *intsecurity.Orchestrator
	FenceChecker              *intsecurity.FenceChecker
	AgentLoop                 *agent.AgentLoop
	// TaintTracker backs the inter-agent taint lane ([security.taint],
	// agent-boundary-hardening leaf 02). Non-nil only when enabled; the
	// collaboration drivers' handoff seam and the inter-agent-taint hook
	// share this one tracker so segments recorded at handoff construction
	// are what the BeforeToolCall check consults.
	TaintTracker *taint.ExtendedTracker
	// Security snapshots the [security] section the components were
	// built with (wiring tests assert the handoff mode without
	// re-reading config).
	Security config.SecurityConfig
	// PiiSwapStore backs the PII-unmasking restore lane ([security.pii],
	// pii leaf 02). Non-nil only when the feature is enabled; owned here
	// so stopComponents closes the SQLite handle after the loop stopped.
	PiiSwapStore *pii.SwapStore
	// AgentLoopPiiCfg snapshots the [security.pii] section the loop was
	// wired with (wiring tests assert on it without re-reading config).
	AgentLoopPiiCfg config.PiiConfig
	// PiiRestoreHook is the shared PII-unmasking restore lane (bughunt C19).
	// Non-nil only when the feature is enabled; wired onto the agent
	// registry so registry-built loops mask/restore like the template lane.
	PiiRestoreHook *agent.PiiRestoreHook
	Soul           *agent.SoulProvider
	ChatHandler    *agent.ChatHandler
	StatusHandler  *StatusHandler
	SessionStore   session.Store
	// DegradedPersistence is true when the durable SQLite session store
	// failed to open at boot and daemon.allow_in_memory opted in to the
	// in-memory fallback (HI-2, finding B). When set, every status
	// surface carries "persistence":"degraded" so clients see the lost
	// durability instead of a silently memory-backed daemon. Zero value
	// (healthy boot) surfaces "durable" only on surfaces that wire the
	// getter; the RPC status omits the key when unwired.
	DegradedPersistence bool
	SessionHandler      *session.Handler
	EmbeddingWorker     *session.EmbeddingWorker

	// ParkStore persists parked turns (quota/throttle-parked chat turns
	// and goal-loop episodes) across daemon restarts
	// (agent.SQLiteParkStore over <data_dir>/parks.db). Nil when the
	// store failed to open -- parkers then run memory-only with their
	// legacy drop-at-shutdown behaviour. Owned here so stopComponents
	// closes the handle after the parkers have stopped.
	ParkStore *agent.SQLiteParkStore

	// GateParker checkpoints human-gate pauses (hitl-notifications leaf
	// 02, C5) through the dedicated ParkKindGate TurnParker over the
	// SAME ParkStore. Nil when the park store is unavailable (gate
	// checkpointing degrades to off: gates that must outlive the process
	// are useless memory-only) — the pump wiring is a no-op then.
	GateParker *agent.GateParker

	// TurnJournal is the turn-level durable journal store
	// (turnjournal.SQLiteJournal over <data_dir>/turnjournal.db). Nil
	// when daemon.turn_journal_enabled is false (default -- the file is
	// never opened) or the store failed to open (best-effort: Warn, the
	// step pipeline keeps its legacy path). Owned here so stopComponents
	// closes the handle after the pipeline has stopped.
	TurnJournal turnjournal.JournalStore

	// EffectsLedger is the external-effect idempotency ledger
	// (effects.SQLiteLedger over <data_dir>/effects.db). Nil when the
	// ledger failed to open -- every wired tool then falls back to its
	// legacy unclaimed path via its nil checks (same degradation posture
	// as ParkStore). Owned here so stopComponents closes the handle after
	// the tools and reconciler have stopped.
	EffectsLedger effects.Ledger

	// EmployeeLedger is the employee ledger store (leaf 03-voice/01,
	// buildLedger over <data_dir>/ledger/ledger.db). Nil when the store
	// failed to open -- the pinned degrade posture: the per-call brief
	// no-ops, ledger tools stay unregistered, the daemon boots unchanged.
	// Owned here so stopComponents closes the handle.
	EmployeeLedger *ledger.Store

	// EmployeeStopAnchor cancels the employee audit-chain anchor job's
	// context (bughunt D4). The job runs on a child of the wiring ctx
	// (context.Background() at the daemon call site), which no shutdown
	// path cancels — stopComponents calls this so the hourly ticker
	// exits instead of one leaked goroutine per restart. Nil when the
	// chain store never built.
	EmployeeStopAnchor context.CancelFunc

	// ToolGate is the daemon-side ExecGate wired into ToolRegistry via
	// SetGate (wave A leaf 02, plan docs/plans/20261031-tool-provider-seam).
	// Nil when construction degraded - the registry then runs the legacy
	// ungated path (all-or-nothing: never a half-gate).
	ToolGate *ExecGateImpl

	// ToolGateAudit is the ONE shared audit-chain store over
	// tool_audit_chain.db, feeding BOTH audit lanes: the tool gate's G2
	// emission (GateConfig.Audit) and the groups RPC surface's
	// membership-change auditing (NewGroupsHandler). bughunt D3: the two
	// lanes previously each opened their OWN *auditlog.Store pool over
	// the SAME file, each SetMaxOpenConns(1) — a deferred-tx Append
	// racing across the two pools lost rows (BUSY_SNAPSHOT / seq UNIQUE
	// contention). One store, one pool: appends serialize at the SQLite
	// layer and the chain stays contiguous. Nil when the open degraded
	// (both lanes run audit-less, exactly the pre-D3 degraded posture).
	// Owned here so stopComponents closes the handle ONCE (auditlog
	// Close is not idempotent across two handles over one pool).
	ToolGateAudit *auditlog.Store

	// GateCapture is the jev-command-gate leaf-02 capture sink
	// (internal/gatecapture): records human gate verdicts paired with prior
	// model scores at the two chokepoints (decision-gate deny resolved by
	// the human; shell permission-table ask answered by a confirmation).
	// Nil unless a chokepoint source armed (decision gate or shell
	// permission table) AND the store opened; capture is strictly additive
	// and never blocks a gate or confirmation flow.
	GateCapture *gateCaptureStore
	// JevScoreGate is the graded command-safety score gate
	// (internal/jevgate, docs/plans/20261031-jev-command-gate +
	// docs/plans/20261103-wiring-gap-remediation/04-jev-gate-wiring.md):
	// a fail-closed BeforeToolCallHook on shell calls behind the opt-in
	// [security.jev_command_gate] knob. Nil unless enabled=true AND the LLM
	// client/resolver built (degraded posture, never a boot-fail); the
	// registration block below treats nil as "unregistered" (zero
	// behavior). Issue #87: this field + construction + registration are
	// the wiring the leaf wave's commit message claimed but never landed.
	JevScoreGate *jevgate.ScoreGateHook
	// EffectsReconciler re-drives claimed/receipted effects on startup and
	// parked-turn resume. Nil when the ledger is nil (no ledger, no
	// reconcile -- nothing pending can exist).
	EffectsReconciler *EffectsReconciler

	// GitHubPool is the per-token GitHub client pool backing the github_*
	// tools when [github].enabled. Nil unless the github block is enabled
	// and a token source resolved. Owned here so the re-arm / RPC surfaces
	// can report it; it is inert (no open sockets) and needs no close.
	GitHubPool *githubsvc.ClientPool

	// IntakeWriteBack is the ticket outcome write-back built when the
	// [intake] block is enabled and the effects ledger is wired (nil
	// otherwise). The goal-health outcome seam reports through it;
	// SetDoneLabel has already been applied by wireIntakePoller.
	IntakeWriteBack *intake.WriteBack

	// IntakeProjector is the plan->GitHub-Projects projection built when
	// [intake].project_number > 0 and the effects ledger is wired (nil
	// otherwise). wireIntakePoller also arms the plan.executing /
	// plan.phase_state bus subscribers that drive it; a nil msgBus or
	// lifecycle ctx (the wiring gate fixture) constructs the projector
	// without subscriptions, so it stays inert rather than panicking.
	IntakeProjector *intake.Projector

	// GitHubReArmTickerDone closes when the periodic instruction re-sync
	// ticker exits (daemon Stop). Nil unless a ticker was started
	// (github enabled + live instruction scheduler).
	GitHubReArmTickerDone chan struct{}

	// ToolSpillTickerDone closes when the tools-spill sweep ticker exits
	// (daemon Stop). Nil unless startToolSpillSweep ran. Same lifecycle
	// shape as GitHubReArmTickerDone (never nil'd after close).
	ToolSpillTickerDone chan struct{}

	// Multi-agent orchestration components
	Queue         queue.Queue
	QueueHandler  *queue.Handler
	TaskRegistry  *task.Registry
	TaskStore     *task.Store
	StepStore     *task.StepStore
	TaskHandler   *task.Handler
	PlanManager   *plan.PlanManager
	AmendmentMgr  *task.AmendmentManager
	WorkerPool    *worker.Pool
	WorkerHandler *worker.Handler
	JobProcessor  worker.JobProcessor
	Orchestrator  *agent.Orchestrator
	ReviewManager *agent.ReviewManager
	// ValidatorManager backs the TacticalScheduler's step validation gate
	// (claim-vs-evidence, e2e run 7 rkl3Th). Nil before Initialize wires
	// it; constructed with the standard tool-hint table.
	ValidatorManager *validator.ValidatorManager

	// AgentLoopManager provides per-session AgentLoop instances for
	// session-scoped dispatch. Constructed at startup; nil if worker pool
	// is disabled. Distinct from the scheduler's WorkerPool above.
	AgentLoopManager *agent.Manager
	// AgentWorkerPool is the lazy goroutine pool that executes work for
	// session-scoped AgentLoops. Distinct from *worker.Pool above.
	AgentWorkerPool *WorkerPool

	// Collaboration engine for pair programming and differential modes
	CollaborationEngine *agent.CollaborationEngine
	// Team orchestrator for N-agent parallel team sessions
	TeamOrchestrator *agent.TeamOrchestrator
	// Ralph loop for automatic replanning on incomplete tasks
	RalphLoop *agent.RalphLoop

	// Agent validation watchdog
	Watchdog              *agent.Watchdog
	HallucinationDetector *agent.HallucinationDetector
	EscalationManager     *agent.EscalationManager
	ArtifactManager       *agent.ArtifactManager

	// Memory
	MemoryManager *memory.Manager
	MemoryHandler *memory.Handler
	// AmbientExtractor is the epistemic ambient-extraction engine built
	// from memory.epistemic.ambient_extraction config (see
	// epistemic_wiring.go buildAmbientExtractor). Nil unless ambient
	// extraction is enabled and a memory_model/LLM chatter resolved.
	// Consumed by the turn-terminal memory-capture subscriber
	// (memory_capture.go); the retired loop-level epistemic hook no longer
	// receives it.
	AmbientExtractor *memory.AmbientExtractor
	// DistillWorker consumes memory.l1_extract / memory.l2_scene queue
	// jobs (tree 01 layered async distillation). Nil unless
	// memory.l0_enabled is set. Routed through the worker pool's
	// processor via distillRouter (see l0_wiring.go).
	DistillWorker *memory.DistillWorker

	// VectorHybrid is the ShardManager-powered hybrid search surface
	// (memory.vector_hybrid, plan
	// docs/plans/2026-06-07-sharded-vector-memory.md). Nil unless
	// memory.vector_hybrid.enabled is set AND the embeddings stack is
	// wired — the legacy Manager.SearchHybrid path serves everything
	// when nil (see vector_hybrid_wiring.go).
	VectorHybrid *vectorHybridWiring

	// TiersEngine is the memory-tier policy engine (wiring-gap leaf
	// 03-tierpolicy-daemon T4): constructed AFTER the memory manager
	// and the persistent queue exist (same AFTER-queue rule as the L0
	// distill wiring), started in Components.Start, and stopped in
	// stopComponents BEFORE the memory manager closes. Nil whenever
	// memory.tiers.enabled is false (the default) or the enabled wiring
	// failed its typed-nil guard - zero cost either way.
	TiersEngine *EngineHandle

	// WorkingProducer is the turn-terminal producer feeding the
	// context assembler's working-tier ring (leaf T5). Nil unless the
	// context assembler is enabled AND the ring store was constructed;
	// stopped (unsubscribed) in stopComponents before the loop tears
	// down.
	WorkingProducer *bus.Subscriber

	// ProgressiveProducer is the turn-terminal subscriber feeding the
	// background progressive summarizer (context-engineering C6). Nil
	// unless the lane is enabled ([compaction.progressive].enabled) AND
	// the compactor constructed (enabled config + chatter + store);
	// unsubscribed in stopComponents before the session store tears down.
	ProgressiveProducer *bus.Subscriber

	// workingStore is the ring store WireContextAssembler built (nil
	// unless the assembler is enabled and construction succeeded). The
	// producer wiring reads it at CALL time - WireContextAssembler runs
	// before WireWorkingProducer in NewComponents (line ~2370 vs ~3928).
	workingStore *working.Store

	// assemblerConfig + assemblerWindow carry the leaf-05-04 ring
	// derivation inputs (C7) from WireContextAssembler to
	// assemblerWorkConfigValue (the tierpolicy engine build site, which
	// runs after the wiring in NewComponents). assemblerWindow resolves
	// through the loop's window-discovery precedence at wiring time
	// (ModelContextLimit override > served model ContextLimit > firewall
	// model limit; 0 = unresolved -> flat default ring).
	assemblerConfig config.ContextAssemblerConfig
	assemblerWindow int

	// A3-5: the standalone working-tier eviction drain for the
	// tiers-disabled branch. workingTierFlushSetup is armed at wiring
	// time (only when the ring exists and the engine does NOT) and
	// invoked in Components.Start with the daemon lifecycle ctx;
	// workingTierFlushStop is joined in stopComponents before the memory
	// manager closes. Both nil on every boot without the ring (the
	// flag-off posture is byte-identical: no closure, no goroutine).
	workingTierFlushSetup func(ctx context.Context)
	workingTierFlushStop  func()

	// KnowledgeStore is the consolidation-side knowledge-asset store
	// (tree 04): opened by wireKnowledgeAssets when memory.knowledge is
	// enabled with ingest_dir or code_dirs configured, holding the
	// watched-dir sync + code-index passes onto the consolidation tick.
	// Distinct from the lazy handle registerBuiltinTools opens for the
	// knowledge_* tools (WAL + busy_timeout makes the two-handle layout
	// safe); closed in stopComponents. Nil when disabled or failed open.
	KnowledgeStore *knowledge.Store

	// Memvid and multi-agent
	MemvidClient  *memvid.Client
	AgentRegistry *agent.AgentRegistry
	Dispatcher    *agent.Dispatcher

	// DelegateManager is the C1 async delegation seam (dsh-convergence leaf
	// 01) constructed by wireDSHConvergence after the agent registry +
	// dispatcher exist. It backs the subagent_send_message/interrupt/
	// list_children + workflow tools. Nil when the wiring did not run (disabled
	// boot). Distinct from the worker-pool AgentLoopManager above.
	DelegateManager *agent.DelegateManager
	// DelegateController is the builtin controller bound behind the delegate
	// tool group (leaf 03). Nil when DelegateManager construction was skipped.
	DelegateController *builtin.DelegateController
	// GoalRoundDriver is the autonomous continuation driver (C4c) built by
	// wireDSHConvergence over the live employee manager. It backs the
	// round-advance RPC/CLI surface (agents.goals.round.advance). Nil when
	// the employee framework or dsh wiring is absent.
	GoalRoundDriver *employee.GoalRoundDriver
	// PlanModeController is the per-session plan-mode toggle (leaf 04). It owns
	// the /plan command + exit_plan_mode tool + plan:policy prompt injection.
	// Nil when plan-mode wiring did not run.
	PlanModeController *builtin.PlanModeController

	// Shadow training
	ShadowManager *shadow.Manager

	// Learning pipeline
	LearningPipeline *selfimprove.LearningPipeline

	// Skill knowledge stores (WikiSkill raw + wiki layers). Both nil unless
	// [skills.wiki] is enabled; built by wireSkillKnowledgeStores.
	TraceStore *selfimprove.TraceStore
	WikiStore  *selfimprove.WikiStore

	// LoRA learning capture recorder
	LearningCapture *learning.CaptureRecorder

	// LoRA adapter router for domain-routed inference (Phase 6).
	AdapterRouter *llm.AdapterRouter

	// Self-reflection (Turbo Thread E)
	ReflectionCollector *agent.ReflectionCollector

	// Skill lifecycle (usage tracker + writer + versioner for closed-loop skill evolution)
	SkillUsageTracker *lifecycle.UsageTrackerImpl
	SkillWriter       *lifecycle.Writer
	SkillVersioner    *lifecycle.Versioner
	SkillEvolver      *lifecycle.Evolver
	SkillEvolverSched *lifecycle.EvolverScheduler

	// SkillStateRuntime routes SKILL.state-mode skills through the
	// state-layer execution path (arXiv:2608.26263). Nil unless
	// [skills.state] is enabled; bound to the daemon's template loop.
	SkillStateRuntime *agent.SkillStateRuntime

	// Self-improvement controller (full 5-phase cycle)
	SelfImproveCtrl  *selfimprove.Controller
	SelfImproveSched *selfimprove.Scheduler

	// LLM provider manager (for multi-provider failover)
	LLMProvider llm.Chatter

	// llmGoalResolver is the mission-control-foundation leaf 02 seam:
	// taskID -> goalID via the task store, set when the task registry
	// exists. The wiring site bulk-attaches it to the primary and every
	// auxiliary *llm.Client built so far, and attachLLMGoalResolver covers
	// clients built later (lazy voice-supervisor path). internal/llm
	// stays task-import-free; unwired clients keep goal_id "".
	llmGoalResolver func(taskID string) string

	// Token cache for LLM responses
	TokenCache *llm.TokenCacheCoordinator

	// MetricsStore is the app-level metrics.db store that the token cache
	// coordinator records cache.hit / cache.miss / cache.eviction into
	// (context-reduction L02). Non-nil only when [llm.cache] enabled=true:
	// the cache is the only component that derives its store need purely
	// from NewComponents config, so ownership follows the cache. When nil,
	// daemon.New still opens the store itself and wires everything exactly
	// as before (cache disabled => no behavior change). When non-nil,
	// daemon.New REUSES this handle instead of opening a second connection
	// to the same SQLite file.
	MetricsStore *metrics.Store

	// OTLPExporter ships agent metrics (turns, tool calls, token usage)
	// off-host to an OTLP receiver (metrics.otlp). Non-nil ONLY when
	// metrics.otlp.enabled=true: the default posture is opt-in (docs/
	// agents/opt-in-defaults.md) -- no exporter constructed, no network
	// traffic, one Warn line at boot. Started in NewComponents (config is
	// read BEFORE construction -- no construction-baked-config seam) and
	// stopped on the shutdown path in stopComponents.
	OTLPExporter *metrics.OTLPExporter

	// ActivityAggregator + ActivityRing back the activity.* RPC surface
	// (activity-views leaf 02). Constructed unconditionally by
	// wireActivityComponents over whatever store handles exist (nil
	// handles degrade record kinds, never boot); the ring is fed by the
	// bus bridge and drained by activity.recent. The ring reference is
	// dropped in stopComponents.
	ActivityAggregator *activity.Aggregator
	ActivityRing       *activity.Ring
	// activityBridgeSubs holds the live-tail bus subscriptions so
	// stopComponents can Unsubscribe them instead of leaking reader
	// goroutines across daemon restarts in-process (activity-views
	// leaf 05 salvage). Unexported: teardown-only.
	activityBridgeSubs []*bus.Subscriber

	// ExecutionStore is the durable bot/employee execution-run history
	// (issue #160 follow-up): a SQLite projection fed by bot.result /
	// employee.result, queryable via agents.executionRuns +
	// GET /api/v1/executions so clients see runs after reconnect/restart.
	// Nil when the store failed to open (degraded, never fails boot).
	ExecutionStore *activity.ExecutionStore
	// executionProjector owns the store's bus readers; stopComponents
	// Stops it (unsubscribe + drain) BEFORE closing the store, so no
	// buffered Append races store.Close (issue #160 M5). Unexported:
	// teardown-only.
	executionProjector *activity.ExecutionProjector

	// TraceExporter ships chat-turn/task-step spans to an OTLP receiver
	// (metrics.otlp_traces, leaf 07-langfuse-sink). Non-nil ONLY when
	// metrics.otlp_traces.enabled=true: the default posture is opt-in --
	// no exporter, no span producer, no bus subscriptions, zero network
	// traffic, one Warn line at boot. Wired in NewComponents next to the
	// metrics exporter (otlp_traces_wiring.go); the bus subscriptions and
	// the exporter are torn down on the shutdown path in stopComponents.
	TraceExporter *metrics.TraceExporter
	// otlpTraceSubs holds the trace producer's bus subscriptions (nil when
	// disabled). Unexported: the shutdown path is the only consumer.
	otlpTraceSubs *otlpTraceSubs

	// Pricing syncer for dynamic model pricing
	PricingSyncer *llm.PricingSyncer

	// TeardownCoordinator releases upstream provider resources when a
	// session ends (session-affinity leaf 06). Non-nil when the daemon
	// boot reached the LLM wiring; stopped by IdleReaperStop and swept by
	// ShutdownSweep on the shutdown path.
	TeardownCoordinator *llm.TeardownCoordinator
	// TeardownIdleReaper is the leaf-05 idle reaper wired to fire
	// SessionEventIdle through the teardown coordinator. Nil until
	// constructed; started in buildLLMComponents, stopped next to
	// SessionStore.Close().
	TeardownIdleReaper *session.IdleReaper

	// ContextDiscovery syncs provider context lengths into resolver
	// models (llm-resilience-forest tree 05 leaf 01). Nil when disabled
	// (the default).
	ContextDiscovery *llm.ContextDiscovery

	// RoutingLogger persists LLM routing decisions for training-data mining
	// (Phase 2 of self-improvement loop closure).
	RoutingLogger *llm.RoutingLogger

	// Local LLM runtime lifecycle manager
	ContainerManager *llm.RuntimeManager

	// ProviderManager is the multi-provider chatter (session-affinity
	// leaf 06): held on Components so the teardown wiring can attach the
	// session-activity feed after the session store exists (the PM is
	// constructed before the store in this function).
	ProviderManager *llm.ProviderManager

	// MCP integration
	MCPManager *mcp.Manager

	// ACP agent sessions
	ACPManager *acp.Manager

	// Scheduler with job dependencies
	Scheduler *scheduler.Scheduler

	// Skills
	SkillRegistry   *skills.Registry
	SkillExecutor   *skills.Executor
	SkillIndex      *skills.SkillIndex
	SkillLoader     *skills.LazySkillLoader
	SkillWatcher    *skills.SkillWatcher
	CapabilityIndex *skills.CapabilityIndex

	// TT-SR stream rule enforcement
	TTSRManager *agent.TTSRManager

	// Agent capabilities
	CapabilitiesMap *agent.CapabilitiesMap

	// Templates
	TemplateDiscovery *templates.Discovery
	TemplateRegistry  *templates.Registry

	// Distributed memory sync
	SyncManager *memsync.SyncManager
	SyncHandler *memsync.Handler

	// DualStore routes memory between local.db and gossip.db for
	// cluster-wide replicated memory queries.
	DualStore *memory.DualStore
	// GossipHandler processes incoming cluster gossip events.
	GossipHandler cluster.GossipHandler

	// Result cache for tool outputs
	ResultCache *agent.ResultCache

	// Pending changes registry (background-expiry managed by Start/Stop lifecycle)
	PendingChanges *builtin.PendingChangesRegistry

	// Change journal for applied file changes (revert support via
	// `meept changes`). Constructed alongside PendingChanges; nil only if
	// opening the database failed at startup (logged, non-fatal).
	ChangeJournal *builtin.Journal

	// Reflection engine for auto-lint/test fixing
	ReflectionEngine *agent.ReflectionEngine

	// Web API server
	WebServer *web.Server

	// Telegram bot
	TelegramBot     *telegram.Bot
	TelegramHandler *telegram.AgentHandler

	// Slack approval channel (hitl-notifications leaf 01). Both nil unless
	// [comm.slack] enabled=true validated clean at wiring time. The
	// interactions handler is handed to the unified HTTP server via
	// http.WithSlackInteractions in daemon.go.
	SlackChannel      *slack.SlackChannel
	Voice             *VoiceWiring
	SlackInteractions *slack.InteractionsHandler

	// SMSStore is the durable SMS store (plan 20261110-telnyx-texting
	// leaf 03/02, $MEEPT_HOME/sms/sms.db). Built when the messaging
	// block is enabled (or inbound_enabled is set); nil otherwise — the
	// messaging webhook then stays in the D3 parse-and-ack posture.
	// Owned here so stopComponents closes it AFTER the voice stack stops
	// (the callstore ordering precedent: consumers before stores).
	SMSStore *sms.Store

	// Code intelligence
	ASTParser  *ast.ParserManager
	LSPManager *lsp.Manager

	// Debug manager
	DebugManager *debug.Manager

	// Calendar integration
	CalendarClient   *calendar.Client
	CalendarReminder *calendar.ReminderWatcher

	// Bot framework
	BotManager *bot.Manager
	BotStore   *bot.Store
	// BotRouter routes bus events to bot triggers. Started once in Start
	// after the bot framework is up; nil when bots/employees are disabled.
	BotRouter          *bot.EventActionRouter
	botRouterStartOnce sync.Once // guards BotRouter.Start against double-start

	// Proactive notification bot stack (automation plan 2026-06-21
	// Plans 1.x/3.x; deadcode wave-2 WIRE). All nil when
	// [notifications].enabled is false (the default kill-switch).
	// Constructed by wireNotificationBot (notification_bot_wiring.go);
	// NotificationBot is started in Components.Start and stopped in
	// stopComponents.
	NotificationBot         *bot.NotificationBot
	CostTracker             *bot.CostTracker
	NotificationPrefs       *services.NotificationPreferences
	NotificationRateLimiter *services.NotificationRateLimiter
	PushHistory             *services.PushHistory
	PushChannels            *services.ChannelRegistry

	// SecurityNotifier is the configurable MCP security-alert dispatcher
	// (issues #166/#167): [notifications].security_channel selects "" (off),
	// "bot" (TriggerSecurityAlert) or "push" (QuotaNotifier/PushService).
	// Constructed unconditionally by wireSecurityNotifier so the narrow
	// MCP gate seam (SecurityNotify func field) exists even when the bot
	// stack kill-switch is off. Nil only when config is nil.
	SecurityNotifier *services.SecurityNotifier
	// SecurityNotify is the narrow seam the MCP gate (#166) will call.
	// It is a bound method value of SecurityNotifier (nil when unavailable)
	// so consumers need only a nil check, never a concrete dependency.
	SecurityNotify func(message, source string)

	// Employee framework (AI Employee Design spec). Wraps BotManager with
	// constitution enforcement, goal loops, and audit semantics. The
	// underlying bot.Manager is reused as the execution/storage layer.
	// May be nil when the employee subsystem is not configured; the RPC
	// handler layer handles nil gracefully (returns errNotConfigured).
	EmployeeManager *employee.Manager
	// momentRendererFor resolves the per-employee "# Moment" renderer
	// (plan 20261110-situational leaf 01-moment/02; buildAwareness in
	// awareness_wiring.go). nil when [awareness] is disabled — the D1
	// inert posture: no renderer is ever stamped, prompts stay
	// byte-identical. Keyed by the loop agent id / bound employee id.
	momentRendererFor func(employeeID string) func() string
	// WeatherFetcher is the upstream weather source for the shared
	// cache + refresh job (plan 20261110-situational leaf 03-weather/02).
	// NewComponents fills the production weather.New default when nil
	// and awareness is enabled; nil at registration time registers the
	// job anyway (it WARNs and skips each pass — frozen §W4 note).
	// Tests inject a counting fake.
	WeatherFetcher weather.Fetcher
	// WeatherCache is the ONE shared lat/lon-keyed weather cache per
	// daemon (master Q3: employees at one shop share a fetch). Built
	// when [awareness] is enabled; the moment resolver only peeks it
	// (cold cache -> no weather line, never a per-turn fetch) and the
	// weather-refresh job warms it. Nil = no Weather feed.
	WeatherCache *weather.Cache
	// EmployeeMessageStore persists inter-agent messages (leaf 10).
	// Nil when the employee stack is disabled.
	EmployeeMessageStore *employee.MessageStore
	ConstitutionStore    *employee.ConstitutionStore
	EmployeeGoalStore    *employee.GoalStore
	EmployeeAuditStore   *employee.AuditStore

	// empBusPub is the bus publisher adapter for the employee framework
	// (E4). Set in NewComponents so it's available in Start for wiring
	// to PostTurnAuditor.SetBusPublisher.
	empBusPub employee.BusPublisher

	// msgBus is the daemon message bus, stored for wiring paths that run
	// in Start (where the NewComponents parameter is out of scope) --
	// currently the leaf-11 speak router for GoalLoops.
	msgBus *bus.MessageBus

	// employee-plan-resume subscriber seams (tree
	// 20261113-escalation-resume-and-hardening, leaf 02, Contract C2).
	// resumeApprovedPlan is the frozen C1 seam: func(planID,
	// callerID string) error (the gate test's recorder pins this exact
	// two-arg shape), assigned from EmployeeManager at boot
	// (wireEmployeeResume); nil = the employee subsystem is absent and
	// the subscriber is not armed. employeeResumeSubscriber holds the
	// bus registration so Stop can detach it.
	resumeApprovedPlan       func(planID, callerID string) error
	employeeResumeSubscriber *bus.Subscriber

	// OAuth token management (shared across calendar, LLM providers, etc.)
	TokenStore     *authpkg.TokenStore
	RefreshManager *authpkg.RefreshManager

	// Project management
	ProjectManager *project.ProjectManager

	// Repository map for context enrichment
	RepoMapGen *repomap.RepoMapGenerator

	// Distributed cluster support
	ClusterEngine    *cluster.GossipEngine
	ClusterGitSync   *cluster.GitSync
	ClusterQueue     *queue.ClusterQueue
	ClusterConfig    *cluster.Config
	ClusterWireGuard *cluster.WireGuardManager

	// Cluster resource model (spec 2026-07-01)
	ResourceManager    *resources.Manager
	WorkspaceManager   *workspace.Manager
	ExecutorBridge     *cluster.ExecutorBridge
	GRPCTransport      *cluster.GRPCTransport
	PlacementScheduler *placement.PlacementScheduler
	DispatchHandler    *rpc.DispatchHandler
	ClusterMetrics     *cluster.Metrics

	// Secret containment (plans/containment-and-computer-use, leaves 03+04).
	// SecretBroker holds real secret values in memory; SecretsProxy is the
	// loopback egress proxy resolving MEEPT_SECRET placeholders. The proxy
	// is nil unless [secrets.proxy] enabled; the broker itself is also
	// populated lazily by wireGitHubTools when a [github] named-secret
	// token source needs it and the proxy has not built one yet.
	SecretBroker *secrets.Broker
	SecretsProxy *secrets.Proxy

	// dispatchSubmitterMu guards dispatchSubmitter for the team.assign
	// node-prefix routing (spec §2.3 α). The submitter is wired after
	// construction by wireClusterResources.
	dispatchSubmitterMu sync.RWMutex
	dispatchSubmitter   rpc.DispatchSubmitter

	// Git backup scheduler
	BackupScheduler *bkpkg.GitBackupScheduler

	// Config syncer for git-based config distribution
	ConfigSyncer *config.ConfigSyncer

	// Peer sync puller merges backups from peer nodes into the local
	// gossip DB on a schedule. Constructed only when PeerSync is enabled.
	SyncPuller *bkpkg.SyncPuller

	// UsersSync pools multiuser accounts across cluster peers over the
	// gossip event channel. Constructed only when the auth users store is
	// wired; its Enabled flag tracks multi-user mode.
	UsersSync *bkpkg.UsersSync

	// AuthUsersStore is the multi-user identity store shared between HTTP
	// authentication (daemon.go hands it to the HTTP server instead of
	// opening its own) and cluster user pooling. Nil when multi-user is
	// disabled or clustering is off.
	AuthUsersStore *authpkg.Store

	// PTY sessions for interactive tool streaming
	PTYManager *pty.Manager

	// Notification event emitter (shared between agent loop and HTTP server)
	NotificationEmitter *EventEmitter

	// Push notification service (bot-to-user push over bus + channels)
	PushService *services.PushService

	// QuotaNotifier subscribes to agent.quota_wait bus events and pushes
	// deduplicated quota notifications (quota-reset-resilience). Nil when
	// the bus is unavailable.
	QuotaNotifier *services.QuotaNotifier

	// TurnWatchdog is the async-turn liveness reaper (async-turn-migration
	// leaf 06). Constructed and started by the daemon composition next to
	// the SetTurnRegistry wiring; stopped in stopComponents. Nil when the
	// orchestrator.turn_watchdog config is disabled (zero goroutines).
	TurnWatchdog *agent.TurnWatchdog

	// Bot context for push notifications (bot-to-user delivery)
	BotContext *services.BotContextImpl

	// Agent typed event emitter (for metrics and visualization wiring)
	AgentEventEmitter *agent.EventEmitter

	// User instruction system (preferences, handler, listener, scheduler, injector)
	InstructionStore           *preferences.Store
	InstructionHandler         *agent.InstructionHandler
	InstructionListener        *agent.InstructionListener
	InstructionScheduler       *scheduler.InstructionScheduler
	InstructionContextInjector *agent.ContextInjector
	InstructionParser          *agent.InstructionParser
	InstructionVerifier        *preferences.InstructionVerifier

	Logger *slog.Logger
}

// teardownStoreHook adapts *llm.TeardownCoordinator onto the session
// store's session.SessionLifecycleHook interface. The coordinator's
// OnSessionEvent takes a plain string event because internal/llm must not
// import internal/session (session already imports llm for its
// summarizer bridge -- the import would cycle), so this tiny bridge
// converts the event kind. Archive, delete, and idle all funnel to the
// same async dispatch: every teardown-relevant moment releases the
// session's upstream resources.
//
// It also implements session.SessionLifecycleHookWithAlternate: on the
// delete path the store captures the session's conversation id UNDER ITS
// LOCK before removing the row and hands it over, because the
// post-delete identity resolver (a store Get) structurally cannot see a
// deleted row. With the alternate id in hand the hook dispatches under
// BOTH identities -- the snapshot keys on the accounting id, so that
// dispatch is the one that finds the endpoint.
type teardownStoreHook struct {
	coordinator *llm.TeardownCoordinator
	// tracker, when non-nil, is evicted for the session on delete so the
	// activity/idle-episode maps stay bounded (one entry per session ever
	// served otherwise).
	tracker *session.ActivityTracker
}

// OnSessionEvent implements session.SessionLifecycleHook.
func (h teardownStoreHook) OnSessionEvent(ctx context.Context, sessionID string, event session.SessionEvent) {
	h.dispatch(ctx, sessionID, "", event)
}

// OnSessionEventWithAlternate implements
// session.SessionLifecycleHookWithAlternate: the store hands over the
// pre-delete-captured conversation id ("" when none was captured).
func (h teardownStoreHook) OnSessionEventWithAlternate(ctx context.Context, sessionID, alternateID string, event session.SessionEvent) {
	h.dispatch(ctx, sessionID, alternateID, event)
}

func (h teardownStoreHook) dispatch(ctx context.Context, sessionID, alternateID string, event session.SessionEvent) {
	if event == session.SessionEventDelete && h.tracker != nil {
		h.tracker.Evict(sessionID)
		if alternateID != "" {
			h.tracker.Evict(alternateID)
		}
	}
	h.coordinator.OnSessionEvent(ctx, sessionID, string(event))
	if alternateID != "" && alternateID != sessionID {
		// Dispatch under the accounting identity too: the sticky/teardown
		// snapshot keys on it and the deleted row can no longer feed the
		// coordinator's identity resolver.
		h.coordinator.OnSessionEvent(ctx, alternateID, string(event))
	}
}

// compile-time proof the bridge satisfies the store's hook interface
// (and the richer alternate-identity shape).
var _ session.SessionLifecycleHook = teardownStoreHook{}
var _ session.SessionLifecycleHookWithAlternate = teardownStoreHook{}

// buildRuntimeConfig maps [runtime] config into the runtime package's Config,
// normalizing env-policy defaults and warning loudly when the legacy
// inherit mode is selected: full environment inheritance forwards every
// daemon-process variable (including secrets) into agent-run shells.
func buildRuntimeConfig(rc config.RuntimeConfig, logger *slog.Logger) runtime.Config {
	config.NormalizeRuntimeDefaults(&rc)
	if rc.EnvPolicy.Mode == string(runtime.EnvModeInherit) {
		logger.Warn("runtime.env_mode=inherit disables child-environment allowlist; "+
			"daemon environment variables (including secrets) will be passed to agent-run shells",
			"env_mode", "inherit",
		)
	}
	return runtime.Config{
		DefaultBackend: rc.DefaultBackend,
		Docker: runtime.DockerConfig{
			Image:       rc.Docker.Image,
			VolumeBinds: rc.Docker.VolumeBinds,
			Timeout:     time.Duration(rc.Docker.TimeoutSeconds) * time.Second,
		},
		EnvPolicy: runtime.EnvPolicyConfig{
			Mode:      runtime.EnvMode(rc.EnvPolicy.Mode),
			Allowlist: rc.EnvPolicy.Allowlist,
			DenyGlobs: rc.EnvPolicy.DenyGlobs,
		},
		Sandbox: runtime.ResolverConfig{
			Order:          runtime.SandboxOrder(rc.Sandbox.Order),
			RequireSandbox: rc.Sandbox.RequireSandbox,
		},
		Bwrap: runtime.BwrapConfig{
			BinaryPath: rc.Bwrap.BinaryPath,
			ExtraArgs:  rc.Bwrap.ExtraArgs,
			TmpfsDirs:  rc.Bwrap.TmpfsDirs,
		},
		Seatbelt: runtime.SeatbeltConfig{
			Enabled:          rc.Seatbelt.Enabled,
			DenyRead:         rc.Seatbelt.DenyRead,
			AllowWrite:       rc.Seatbelt.AllowWrite,
			DenyWrite:        rc.Seatbelt.DenyWrite,
			BlockProcessInfo: rc.Seatbelt.BlockProcessInfo,
			DenyExec:         rc.Seatbelt.DenyExec,
		},
	}
}

// runtimeWire carries the outcome of sandbox-aware backend resolution from
// startup (where ContainerManager is built) to tool registration (where
// ShellExecuteTool is constructed). Both happen inside initializeComponents;
// the wire exists so each stage keeps its own local scope.
type runtimeWire struct {
	resolved   runtime.ExecutionBackend // non-nil => wire this backend directly
	resolveErr error                    // non-nil => resolution failed; refuse when require is set
	require    bool                     // true when resolveErr wraps runtime.ErrSandboxRequired under require_sandbox
	enabled    bool                     // mirrors [runtime].enabled at resolution time
}

// runtimeWireSandboxLater holds the deferred wiring decision for the shell
// tool; nil means [runtime] was disabled entirely (posture unchanged).
var runtimeWireSandboxLater *runtimeWire

// wireShellToolSandbox applies a resolution outcome to a shell tool:
//   - resolved backend present  => wired via SetRuntimeManager-equivalent
//     direct backend injection (tool executes through it);
//   - require + resolve error   => REFUSING backend installed (fail closed);
//   - enabled=false             => no-op, preserving the pre-leaf posture.
//
// Split out from startup so tests can drive every branch without building a
// full component set.
func wireShellToolSandbox(shellTool *builtin.ShellExecuteTool, resolveErr error, runtimeEnabled bool, logger *slog.Logger) {
	if !runtimeEnabled {
		return
	}
	if resolveErr != nil {
		shellTool.SetRefusingBackend(resolveErr)
		logger.Error("shell tool will REFUSE execution: no qualifying sandbox backend available",
			"error", resolveErr)
	}
}

// agentModelBindingFor resolves an agent id to the (model config, alias) pair
// the AgentHealthAdapter needs to ask the resolver's quota/endpoint health.
//
// It exists as a named helper (not an inline closure) so the adapter wiring
// is testable without booting the daemon, and it mirrors the registry's
// model selection -- modelRefForAgent's precedence: an explicit spec.Model
// wins, else the agent's own same-named alias, else the default model ref.
//
// ALIAS RESOLUTION IS THE POINT (bughunt wave M1). An alias is a bare name
// ("coder"), NOT a "provider/model" ref, so resolver.ResolveRef(alias) ->
// llm.ResolveModelRef returns nil for it (providers.go requires a "/" split)
// and the pre-fix closure returned (binding{}, false) for every agent whose
// AGENT.md declares no `model:` -- which is every shipped agent. The alias
// branch of AgentHealthAdapter was therefore unreachable in production and
// no routing.warning was ever emitted.
//
// The alias branch reads the alias's CURRENT member through the resolver's
// READ-ONLY accessors, never through ResolveForAlias: this lookup runs on
// every TacticalScheduler.selectAgent decision, and ResolveForAlias MUTATES
// alias health (it advances the rotation cursor and clears the
// cooldown/failure counters on every call), so using it as a probe would
// heal the very park it exists to detect.
//
// A failure to resolve is NOT "not parked": it surfaces as
// (binding{}, false), which the adapter reads conservatively as "route
// normally" -- the pre-existing semantic for an unresolvable model.
func agentModelBindingFor(resolver *llm.Resolver, registry *agent.AgentRegistry, modelsCfg *config.ModelsConfig, agentID string) (agent.AgentModelBinding, bool) {
	if resolver == nil {
		return agent.AgentModelBinding{}, false
	}

	ref := ""
	if registry != nil {
		if spec, ok := registry.GetSpec(agentID); ok {
			ref = spec.Model
		}
	}

	if ref == "" && agentID != "" && resolver.HasAlias(agentID) {
		// No explicit model on the spec: the registry's modelRefForAgent lets
		// the agent ride a same-named alias.
		mc, ok := aliasCurrentModel(resolver, agentID)
		if !ok {
			return agent.AgentModelBinding{}, false
		}
		return agent.AgentModelBinding{Config: mc, Alias: agentID}, true
	}

	if ref == "" && modelsCfg != nil {
		ref = modelsCfg.Model // default model ref fallback
	}
	if ref == "" {
		return agent.AgentModelBinding{}, false
	}

	// An explicit spec.Model may be a "provider/model" ref OR name an alias;
	// try the ref form first and fall through to the alias form when it does
	// not resolve (an alias-named Model is still a bare name to ResolveRef).
	if mc := resolver.ResolveRef(ref); mc != nil {
		alias := ""
		if resolver.HasAlias(ref) {
			alias = ref
		}
		return agent.AgentModelBinding{Config: mc, Alias: alias}, true
	}
	if resolver.HasAlias(ref) {
		if mc, ok := aliasCurrentModel(resolver, ref); ok {
			return agent.AgentModelBinding{Config: mc, Alias: ref}, true
		}
	}
	return agent.AgentModelBinding{}, false
}

// aliasCurrentModel returns the model an alias currently points at, WITHOUT
// touching resolver health state (GetAllModelsForAlias hands back a copy and
// GetAliasHealth only reads the rotation cursor).
//
// The returned model is the alias's current cursor entry, NOT a
// health-screened pick, and that is deliberate: this is a health PROBE. The
// caller asks "is the model this agent would serve under cooldown/quota?", so
// the reported model must be the current entry even when THAT one is blocked.
// ResolveForAlias would instead rotate past it (and mutate the cursor) on
// every call.
//
// ok is false when the alias is unknown or has no resolvable members.
func aliasCurrentModel(resolver *llm.Resolver, alias string) (*llm.ModelConfig, bool) {
	models, ok := resolver.GetAllModelsForAlias(alias)
	if !ok || len(models) == 0 {
		return nil, false
	}
	idx := 0
	if cur, _, _, ok := resolver.GetAliasHealth(alias); ok && cur >= 0 && cur < len(models) {
		idx = cur
	}
	mc := models[idx]
	if mc == nil {
		return nil, false
	}
	return mc, true
}

// NewComponents creates all daemon components from configuration.
// NewComponents creates agent components. If modelsCfg is non-nil, it uses the
// injected config instead of loading from disk.
// The provided ctx controls the lifecycle of background goroutines spawned by
// Components; when ctx is cancelled they will exit.
func NewComponents(ctx context.Context, cfg *config.Config, msgBus *bus.MessageBus, logger *slog.Logger, modelsCfg ...*config.ModelsConfig) (*Components, error) {
	// Fail fast on an empty DataDir BEFORE any component derives sqlite
	// paths from it: filepath.Join("", "x.db") yields a CWD-relative path,
	// which litters whatever directory the process runs from with *.db
	// artifacts (AGENTS.md: daemon CWD is never the user's data location).
	// Callers must pass a resolved data dir (config defaults to ~/.meept).
	if cfg.Daemon.DataDir == "" {
		return nil, fmt.Errorf("daemon.data_dir must be set: components derive all database paths from it")
	}

	c := &Components{
		Config:   cfg,
		Logger:   logger,
		Security: cfg.Security,
	}

	spillSvc, groupsResolver, err := stageS00Prologue(c, ctx, cfg, msgBus, logger)
	if err != nil {
		return nil, err
	}

	err = stageS01ModelsSecurity(c, cfg, logger, modelsCfg)
	if err != nil {
		return nil, err
	}

	// stage S02: LLM client + budget tracker, token/semantic cache, the
	// decision/JeV gates, and every auxiliary slot client (verbatim carve of
	// the former inline block; the stage returns the handles read below).
	llmStage, err := stageS02LLM(c, cfg, logger, msgBus)
	if err != nil {
		return nil, err
	}
	embedder := llmStage.embedder
	budgetTracker := llmStage.budgetTracker
	decisionGate := llmStage.decisionGate
	gateCap := llmStage.gateCap
	decisionClient := llmStage.decisionClient

	// stage S03: tool registry + HI-3 timeouts, skills/templates, shadow
	// training, and the providers config load shared by the stages below.
	coreStage := stageS03ToolRegistry(c, cfg, logger, msgBus)
	llmProvidersCfg := coreStage.llmProvidersCfg
	llmProvidersCfgErr := coreStage.llmProvidersCfgErr
	loopbackLifecycle := coreStage.loopbackLifecycle

	// stage S04: multi-provider pool (OAuth registration + alias audit) or
	// the single-client fallback.
	stageS04Providers(c, cfg, logger, budgetTracker, loopbackLifecycle, llmProvidersCfg, llmProvidersCfgErr)

	// stage S05: llama-swap / per-provider runtime registration + in-use set.
	stageS05Runtime(c, cfg, logger, llmProvidersCfg, llmProvidersCfgErr)

	// stage S06: learning pipeline, skill knowledge stores, LoRA capture +
	// adapter registry, skill usage tracking, result cache, validation
	// components, TT-SR rules.
	stageS06Learning(c, cfg, logger, msgBus)

	// stage S07: the template loop's option list (bus/logger, slot priority,
	// guards, quota tracker, LLM chatter, resolver, construction-time config
	// mirrors and the optional dependencies built above). The loop itself is
	// constructed by the S08 stage below with these options.
	loopStage := stageS07AgentLoop(c, cfg, logger, msgBus)
	quotaTracker := loopStage.quotaTracker

	// stage S08: typed event emitter + hook registry (security, taint, secret
	// obfuscation, PII restore, decision + JeV gates), then the template loop
	// construction with its config mirrors. The stage keeps its inline failure
	// cleanup: a failed soul seed/provider returns here, at this position.
	hookRegistry, err := stageS08HooksAndGates(c, cfg, logger, msgBus, loopStage.agentOpts, decisionGate, gateCap, spillSvc, groupsResolver)
	if err != nil {
		return nil, err
	}

	// stage S09: shadow hot-swap callback, notification emitter (rate limit +
	// DND), push service + channel registry (HTTP, Slack), quota notifier, bot
	// context, notification bot, security notifier, progress synthesizer.
	stageS09ShadowNotify(c, cfg, logger, msgBus)

	// Chat handler created later after dispatcher (if multi-agent enabled)

	// stage S10: status handler + budget tracking, vector shard manager, memory
	// manager/handler/fact store with the epistemic/ambient/bridge wiring, the
	// knowledge-asset passes, HTTP + session-lifecycle hooks, the
	// user-instruction subsystem with its context injector, and memvid.
	stageS10StatusMemory(c, cfg, logger, msgBus, budgetTracker, embedder)

	// stage S11: distributed memory sync, the dual (local + gossip) store, and
	// cluster user pooling. The stage keeps its inline failure path: with
	// multiuser explicitly enabled, a broken users store returns an error from
	// the stage and the caller returns nil, err here -- the same boot position,
	// so a broken store can never silently downgrade auth (issue #242).
	if err := stageS11Cluster(c, cfg, logger, msgBus); err != nil {
		return nil, err
	}

	// stage S12: the SQLite session store and its persistence policy (embedding
	// dimension, busy timeout, gossip publisher, projection registry + storage
	// events) plus the session-affinity teardown wiring. The stage keeps its
	// inline refusal path: with daemon.allow_in_memory=false a failed store open
	// returns an error from the stage and the caller returns nil, err here -- the
	// same boot position -- so boot never silently downgrades to a non-durable
	// in-memory session store (HI-2 finding B).
	if err := stageS12SessionStore(c, cfg, logger, msgBus, embedder); err != nil {
		return nil, err
	}

	// stage S13: parked-turn store (parks.db) + gate parker, the turn journal,
	// the effects ledger with its reconciler, the push/backup-push idempotency
	// wiring, and the centralized execution gate armed before
	// registerBuiltinTools. Every store here is best-effort; a failed open
	// degrades instead of failing boot. The stage hands back the rule-engine
	// handle because registerBuiltinTools reuses it much later in the boot.
	securityEngine := stageS13ParksJournal(c, cfg, logger)

	// stage S14: the session handler (summarizer, branch manager, refresher) with
	// its agent-loop wiring, the session embedding worker, and the project
	// manager with the session-create project resolver.
	stageS14SessionHandler(c, cfg, logger, msgBus, embedder)

	// stage S15: the persistent job queue (hard-claim partition armed before any
	// worker polls, queue handler) and the memory tiers that enqueue through it:
	// the L0 raw-conversation distill wiring, the tier-policy engine (or the
	// standalone working-tier flush), the turn-terminal capture with its
	// outcome seam, the working-tier producer, and the progressive summarizer.
	stageS15JobQueue(c, cfg, logger, msgBus)

	// stage S16: the task registry (task/step stores, handler, amendment
	// manager, completion-strict mirror, llm_calls GoalID resolver,
	// interrupt-aware queue claiming) and the MCP manager (server start with
	// the version-pin refusal, update checker, builtin-tool registration,
	// health monitor, startup summary).
	stageS16TaskRegistryMCP(c, ctx, cfg, logger, msgBus)

	// stage S17: the pending-changes registry, the process-wide EditGuard, the
	// change journal, the runtime manager -- whose construction WRITES the
	// package-global runtimeWireSandboxLater that registerBuiltinTools reads
	// below -- and the PTY manager. The write and its position stay inside the
	// stage; do not hoist or reorder them.
	changesStage := stageS17ChangesRuntime(c, cfg, logger)
	pendingChangesRegistry := changesStage.pendingChanges
	changeJournal := changesStage.changeJournal
	containerMgr := changesStage.containerMgr

	// stage S18: tool registration -- registerBuiltinTools plus every
	// registration and tool-shaped side channel that follows it, in source
	// order (GitHub, json_extract, deterministic wrappers, codemode, ACP with
	// its permission seams, Hermes, /remember, reply_to_user, code-intel, DAP,
	// calendar, agent-loop wiring). Registration order is a contract: the tool
	// list the model sees is built here, and the ACP gate resolver arms only
	// after RegisterACPTools. The two scheduler-facing handles filled through
	// registerBuiltinTools' out-params come back for the scheduler block below.
	toolStage, err := stageS18ToolRegistration(c, cfg, logger, msgBus, securityEngine, pendingChangesRegistry, changeJournal, containerMgr, decisionClient, spillSvc, gateCap)
	if err != nil {
		return nil, err
	}
	taskStore := toolStage.taskStore
	jobGuardPermTable := toolStage.jobGuardPermTable
	jobGuardShellTool := toolStage.jobGuardShellTool

	// stage S19 (plan amendment 2026-12-21): the WHOLE multi-agent block --
	// the agent registry, dispatcher, ChatHandler, quota/budget/throttle
	// parking stack and the orchestrator/team/ralph/validator wiring -- as one
	// stage, because the planned S20 banners live inside the
	// `if cfg.MultiAgent.Enabled` body that S19 opens. The guard travels
	// inside the stage and evaluates here, on the same cfg value as before.
	stageS19MultiAgent(c, cfg, logger, msgBus, budgetTracker, quotaTracker, hookRegistry, groupsResolver, spillSvc)

	// Wire ReflectionEngine for auto-lint/test fixing (works with or without multi-agent)
	if cfg.Agent.Reflection.Enabled && c.LLMClient != nil {
		lintRegistry := lint.NewRegistry()
		testRunner := lint.NewTestRunner(logger)

		reflectionConfig := agent.ReflectionConfig{
			AutoLint: cfg.Agent.Reflection.AutoLint,
			AutoTest: cfg.Agent.Reflection.AutoTest,
		}

		c.ReflectionEngine = agent.NewReflectionEngineWithConfig(
			logger,
			lintRegistry,
			testRunner,
			c.LLMClient,
			reflectionConfig,
		)
		if c.PiiRestoreHook != nil {
			c.ReflectionEngine.SetPiiMaskHook(c.PiiRestoreHook)
		}
		if c.Orchestrator != nil {
			c.Orchestrator.SetReflectionEngine(c.ReflectionEngine)
		}

		logger.Info("ReflectionEngine initialized",
			"auto_lint", cfg.Agent.Reflection.AutoLint,
			"auto_test", cfg.Agent.Reflection.AutoTest,
			"orchestrator_wired", c.Orchestrator != nil,
		)
	}

	if c.Orchestrator == nil {
		// Create chat handler without dispatcher (single-agent mode)
		c.ChatHandler = agent.NewChatHandler(c.AgentLoop, nil, msgBus, logger)

		// Wire the notification publisher (Plan 4.3 finding) -- single-agent
		// construction site, same adapter as the multi-agent path above.
		if c.NotificationEmitter != nil {
			c.ChatHandler.SetNotificationPublisher(&notificationAdapter{emitter: c.NotificationEmitter})
		}

		// Legacy sync chat opt-in (async-turn-migration leaf 07) --
		// same contract as the multi-agent construction site above.
		c.ChatHandler.SetSyncMode(cfg.Orchestrator.SyncChatEnabled)
		c.ChatHandler.SetSyncWaitStall(cfg.Orchestrator.SyncWaitStall, cfg.Orchestrator.SyncWaitMax)

		// Wire step store for fetching step summaries in ACK and completion messages
		if c.TaskRegistry != nil {
			c.ChatHandler.SetStepStore(c.TaskRegistry.StepStore())
			c.ChatHandler.SetTaskStore(c.TaskRegistry.Store())
		}

		// Wire budget tracker for async dispatch pre-check (issues 0022/0039)
		if budgetTracker != nil {
			c.ChatHandler.SetBudget(budgetTracker)
		}

		// Quota deferral (quota-reset-resilience leaf 06): park quota-blocked
		// turns and auto-resume at the reset time.
		c.ChatHandler.SetQuotaResumeConfig(cfg.LLM.QuotaRetry.MaxWait)
	}

	// Initialize RepoMap generator for context enrichment
	if c.ProjectManager != nil {
		repoMapCfg := repomap.DefaultRepoMapConfig()
		repoMapCfg.CacheDir = filepath.Join(cfg.Daemon.DataDir, "repomap_cache")

		// Discover initial watched files from project base dir
		var watchedFiles []string
		if cfg.Projects.BaseDir != "" {
			watchedFiles = discoverProjectFiles(cfg.Projects.BaseDir, logger)
		}
		if len(watchedFiles) == 0 && cfg.Projects.AutoDetect {
			// Auto-detect from configured project directories only; the daemon's
			// own CWD is never the user's project.
			logger.Debug("repomap auto-detect: no files from BaseDir; skipping CWD fallback")
		}

		gen, err := repomap.NewRepoMapGenerator(repoMapCfg, logger.With("component", "repomap"), watchedFiles)
		if err != nil {
			logger.Warn("Failed to create RepoMap generator", "error", err)
		} else {
			c.RepoMapGen = gen

			// Wire into the Orchestrator for context enrichment
			if c.Orchestrator != nil {
				c.Orchestrator.SetRepoMapGenerator(c.RepoMapGen)
			}
			// Wire into the AgentLoop for repository context enrichment
			if c.AgentLoop != nil {
				c.AgentLoop.SetRepoMapGenerator(c.RepoMapGen)
				logger.Info("RepoMap generator wired into agent loop")
			}
			logger.Info("RepoMap generator initialized", "watched_files", len(watchedFiles))
		}
	}

	// Wire the per-session AgentLoop manager and its backing worker pool.
	// Must run AFTER all c.AgentLoop.Set* calls so the singleton loop is
	// fully configured first, and AFTER SessionStore + ProjectManager are
	// constructed. See internal/daemon/agent_manager_wiring.go.
	wireAgentLoopManager(c, cfg, logger)

	// Wire per-session AgentLoop manager and session store onto ChatHandler
	// so direct-mode requests route to session-scoped loops when available.
	// Must run AFTER wireAgentLoopManager (which constructs c.AgentLoopManager)
	// and AFTER both ChatHandler construction sites.
	if c.ChatHandler != nil && c.AgentLoopManager != nil {
		c.ChatHandler.SetAgentLoopManager(c.AgentLoopManager)
	}
	if c.ChatHandler != nil && c.SessionStore != nil {
		c.ChatHandler.SetSessionStore(c.SessionStore)
		c.ChatHandler.SetMessageSaver(c.SessionStore)
		// Leaf 04 (interactive-usability): interview questions persist as
		// assistant session messages through the SAME store lane, and the
		// chat handler routes the next user message in the conversation
		// into the planner's answer seam. The liveness touch keeps the
		// tracked turn alive for as long as the interview waits.
		if c.Orchestrator != nil {
			if sp := c.Orchestrator.Strategic(); sp != nil {
				// The planner hands the sink the CONVERSATION id
				// (deliverPlannerInterview passes req.SessionID as the
				// planner sees it, which on every standard session is
				// conv-...), while session_messages keys on the sessions
				// PRIMARY id. Saving under the conv id makes
				// ensureSessionRowInTx's upsert conflict on the
				// conversation_id UNIQUE index, do nothing, and the message
				// insert then fail the sessions(id) foreign key (787) — the
				// write silently failed on every real session (open items
				// follow-up, O3 e2e reconciliation). Resolve the conv id to
				// the owning session's primary id first; an unknown id (no
				// row) keeps the original key so the store's own failure
				// shape is preserved.
				sp.SetInterviewMessageSink(func(sessionID string, msg session.Message) error {
					if sess := c.SessionStore.GetByConversationID(sessionID); sess != nil {
						sessionID = sess.ID
					}
					return c.SessionStore.SaveMessages(sessionID, []session.Message{msg})
				})
				c.ChatHandler.SetPlannerInterview(sp)
			}
		}
	}

	// Turn-start working-directory binding (fresh-rig daemon11, 2026-09-13):
	// a chat turn whose session had no project and no client CWD ran with no
	// working directory at all, so every filesystem tool failed with the bare
	// "no path specified" and the model retried until the cycle guard aborted
	// the turn. ChatHandler resolves WorktreePath > ProjectPath >
	// DetectionContext.CWD at turn start. Project scoping is PER-SESSION:
	// there is no global active-project fallback, so a session that binds no
	// directory of its own falls to the configured default or fails
	// actionably. It never synthesizes a default project
	// (ProjectManager.EnsureDefault is not used for session binding) and never
	// falls back to the daemon's own process CWD (AGENTS.md: Daemon CWD is NOT
	// the user's project).
	if c.ChatHandler != nil {
		// daemon.default_working_dir: the last resort after the session's own
		// binding, so the setter is not inert.
		c.ChatHandler.SetDefaultWorkingDir(cfg.Daemon.DefaultWorkingDir)
	}
	// Wire the per-session fence factory onto the ChatHandler so each
	// session-scoped loop gets its OWN fence instance rooted at the
	// session's working directory and honors the per-session --nofence
	// override (agent-groups leaf 01: replaces the retired shared-
	// checker SetFenceController wiring, whose per-session RootPath
	// mutation raced concurrent sessions).
	if c.ChatHandler != nil && cfg.Security.FenceEnabled {
		fenceAllowRead := cfg.Security.FenceAllowRead
		c.ChatHandler.SetSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			// Issue #157: mint through agent.NewSessionFenceStage so the
			// per-session FenceStage carries the #138 jail narrowing
			// (in-jail short-circuits the allowlist; out-of-jail is
			// refused even if AllowRead admits it). This replaces the
			// retired per-tool fenceChecker wiring that left the jail
			// dead in production.
			return agent.NewSessionFenceStage(rootPath, fenceAllowRead, noFence, sessionID, logger)
		})
		logger.Info("Per-session fence factory wired (root set per session loop)")
	}

	// Wire the same manager onto the Dispatcher so the multi-agent
	// dispatch path (RouteToAgent) also resolves session-scoped loops
	// with the correct project working directory.
	if c.Dispatcher != nil && c.AgentLoopManager != nil {
		c.Dispatcher.SetAgentLoopManager(c.AgentLoopManager)
	}

	// Per-session fence factory on the Dispatcher too (agent-groups leaf
	// 01 T2, three-site rule): dispatched sessions resolve session loops
	// in resolveAgent, and BOTH loop-creation sites must bind the fence
	// per session.
	if c.Dispatcher != nil && cfg.Security.FenceEnabled {
		fenceAllowRead := cfg.Security.FenceAllowRead
		c.Dispatcher.SetSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			// Issue #157: same re-homed mint as the ChatHandler site —
			// the session FenceStage carries the #138 jail narrowing.
			return agent.NewSessionFenceStage(rootPath, fenceAllowRead, noFence, sessionID, logger)
		})
	}

	// Bughunt H4/S-3 (fifth site): the MANAGER itself arms the fence on
	// every loop GetOrCreateWired builds. The voice lane
	// (loopTurnRunner.Run -> GetOrCreateWired) and the employee clone
	// path took their loops from here with the template's UN-fenced base
	// checker — the e3a8a3e8 "every lane" claim missed these lanes. Same
	// mint, same gate as the ChatHandler/Dispatcher/step-job sites.
	if c.AgentLoopManager != nil && cfg.Security.FenceEnabled {
		fenceAllowRead := cfg.Security.FenceAllowRead
		c.AgentLoopManager.SetSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			return agent.NewSessionFenceStage(rootPath, fenceAllowRead, noFence, sessionID, logger)
		})
	}

	// Create job processor that uses the agent loop (with optional multi-agent registry)
	jobProc := NewAgentJobProcessor(c.AgentLoop, logger)
	// Issue #137: the step-job lane arms the same #138 session jail as the
	// chat/dispatch lanes (three-site rule → four: the step loops are what
	// the bench regression tasks run on). Same mint, same gate.
	if cfg.Security.FenceEnabled {
		jobFenceAllowRead := cfg.Security.FenceAllowRead
		jobProc.WithSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			return agent.NewSessionFenceStage(rootPath, jobFenceAllowRead, noFence, sessionID, logger)
		})
	}
	// Wire the job processor to the bus. Use the msgBus PARAMETER, not
	// c.msgBus: the field is only stored at Start-time wiring (line ~5483),
	// long after this site, so the field-guard here always saw nil in
	// production and the toolEvidenceCollector never subscribed - envelopes
	// never carried tool_evidence and the evidence-review gate fail-closed
	// every file-shaped step (07-bench acceptance run 4, 2026-11-21). The
	// parameter is the same live bus daemon.go created at line ~230.
	if msgBus != nil {
		// Job-level quota surfacing (leaf 06): step jobs failing terminal on
		// a provider quota block publish the existing agent.quota_wait event.
		jobProc.WithBus(msgBus)
	}
	if c.Orchestrator != nil {
		// Per-phase worktree consumption (phase-frontier-parallel Contract
		// C): step dispatch prefers the orchestrator's provisioned phase
		// worktree. Nil orchestrator (single-agent mode) keeps legacy
		// resolution.
		jobProc.WithOrchestrator(c.Orchestrator)
	}
	if c.AgentRegistry != nil {
		jobProc.WithRegistry(c.AgentRegistry)
	}
	if c.SessionStore != nil {
		jobProc.WithSessionStore(c.SessionStore)
	}
	if taskStore != nil {
		jobProc.WithTaskStore(taskStore)
	}
	// Turn-journal hooks onto the step pipeline (turn-journal tree leaf
	// 02, master C6): installed only when both the flag is on and the
	// store opened; nil hooks otherwise (byte-identical legacy step
	// path). A quota PARK leaves the run open by construction -- the
	// Process-side run_closed fires only on the terminal success return
	// (leaf T4 invariant).
	if c.TurnJournal != nil {
		jobProc.WithTurnJournal(agent.NewTurnJournalHooks(c.TurnJournal, logger.With("component", "turn-journal")))
	}
	c.JobProcessor = jobProc

	// BEGIN tree-01-L3 distill worker registration (APPEND-ONLY block --
	// the registration site is contended; add siblings as separate blocks).
	// When L0 is enabled, memory.l1_extract / memory.l2_scene jobs route to
	// the DistillWorker; every other job type falls through to the agent
	// processor unchanged. When L0 is disabled this is a no-op and
	// c.JobProcessor stays the bare agent processor.
	if c.DistillWorker != nil {
		c.JobProcessor = &distillRouter{agent: jobProc, distill: c.DistillWorker}
	}
	// END tree-01-L3 distill worker registration.

	// Create worker pool
	if c.Queue != nil && c.JobProcessor != nil {
		workerPool, err := worker.NewPool(worker.PoolConfig{
			Queue:       c.Queue,
			Processor:   c.JobProcessor,
			MessageBus:  msgBus,
			Logger:      logger,
			DefaultCaps: cfg.Workers.DefaultCaps,
			IdleTimeout: time.Duration(cfg.Workers.IdleTimeoutSeconds) * time.Second,
		})
		if err != nil {
			logger.Warn("Failed to create worker pool", "error", err)
		} else {
			c.WorkerPool = workerPool
			c.WorkerHandler = worker.NewHandler(workerPool, msgBus, logger)
		}
	}

	// Create scheduler with job dependencies for extended job types
	if cfg.Scheduler.Enabled {
		schedOpts := make([]scheduler.Option, 0, 3)
		schedOpts = append(schedOpts,
			scheduler.WithDataDir(cfg.Daemon.DataDir),
			scheduler.WithLogger(logger.With("component", "scheduler")),
		)

		// Build job dependencies for optimization, security, and learning jobs
		jobDeps := &scheduler.JobDependencies{
			Bus: msgBus,
		}
		// job-tools: inject the shared two-phase shell guard and the job
		// result sink so scheduler-fired shell jobs are fenced at execution
		// time and their settled results land in the scheduler's result lane.
		// All inputs are optional/nil-safe: with no security components the
		// guard skips every check (legacy behavior); the sink is always the
		// scheduler's own store adapter, which is the single result-lane
		// owner. Nothing here runs when [scheduler].enabled=false.
		guardOpts := make([]intsecurity.ShellGuardOption, 0, 1)
		if classifier := jobShellGuardClassifier(jobGuardShellTool); classifier != nil {
			guardOpts = append(guardOpts, intsecurity.WithShellGuardClassifier(classifier))
		}
		jobDeps.Guard = intsecurity.NewShellCommandGuard(
			c.FenceChecker,         // nil today (shared checker retired); guard skips fence
			jobGuardPermTable,      // the SAME table built for the shell tool
			c.SecurityOrchestrator, // Tirith shell scan
			guardOpts...,
		)
		// F15 wiring handoff (owner ruling 3b, part c): the execution-time
		// session fence for scheduler-fired shell jobs. The root is NOT a
		// boot-time constant — it is the creating session's working
		// directory, stamped into ShellJobConfig.SessionRoot by
		// schedule_create/cron_create at creation time and persisted on the
		// row — so the fence arms PER JOB through this factory (consulted
		// by NewShellJobWithDeps only when the row carries a non-empty
		// SessionRoot). Pre-existing rows (empty SessionRoot) and a
		// fence-disabled boot stay on the legacy unfenced posture
		// byte-identical; recovery rows re-arm through loadPersistedJobs →
		// CreateJobWithDeps with no separate wiring. The mint is the SAME
		// per-session stage the chat/dispatch lanes use
		// (agent.NewSessionFenceStage, jail semantics included); the job
		// lane passes an empty session id — scheduler-fired children get no
		// session scratch root.
		if cfg.Security.FenceEnabled {
			fenceAllowRead := cfg.Security.FenceAllowRead
			jobDeps.FenceFactory = func(sessionRoot string) scheduler.JobFence {
				if strings.TrimSpace(sessionRoot) == "" {
					return nil // unresolvable root → legacy posture (the seam also refuses empty)
				}
				return agent.NewSessionFenceStage(sessionRoot, fenceAllowRead, false, "", logger)
			}
		}
		// jobDeps.ResultSink stays nil: leaf A's createJob wires the sink
		// from the scheduler's OWN store (scheduler.go:1019-1023), which is
		// the single result-lane owner. The scheduler is always built with
		// this jobDeps via WithJobDependencies below, so every shell job
		// created through CreateJobWithDeps gets that store-backed sink.
		if c.MemoryManager != nil {
			jobDeps.MemoryManager = &scheduler.MemoryOptimizerAdapter{
				UpdateMetricsFn: c.MemoryManager.UpdateGraphMetrics,
				ConsolidateFn: func(ctx context.Context) error {
					_, err := c.MemoryManager.Consolidate(ctx)
					return err
				},
			}
		}
		// Learning job consolidates both self-improve patterns and the LoRA
		// research-capture pipeline (when enabled). Either may be nil.
		var learningFns []func(context.Context) error
		if c.LearningPipeline != nil {
			learningFns = append(learningFns, func(ctx context.Context) error {
				_, err := c.LearningPipeline.Consolidate(ctx)
				return err
			})
		}
		if cfg.Learning.Enabled {
			learningCfg := cfg.Learning
			learningFns = append(learningFns, func(ctx context.Context) error {
				return runLoRAConsolidate(learningCfg)
			})
		}
		if len(learningFns) > 0 {
			fns := learningFns
			jobDeps.LearningPipeline = &scheduler.LearningConsolidatorAdapter{
				ConsolidateFn: func(ctx context.Context) error {
					var firstErr error
					for _, fn := range fns {
						if err := fn(ctx); err != nil && firstErr == nil {
							firstErr = err
						}
					}
					return firstErr
				},
			}
		}
		schedOpts = append(schedOpts, scheduler.WithJobDependencies(jobDeps))

		sched, err := scheduler.NewScheduler(cfg.Scheduler, msgBus, schedOpts...)
		if err != nil {
			logger.Warn("Failed to create scheduler", "error", err)
		} else {
			c.Scheduler = sched
			logger.Info("Scheduler initialized",
				"timezone", cfg.Scheduler.Timezone,
			)
		}
	}

	// Instruction scheduler wiring (boot-order fix, 07-bench/09 audit F2):
	// must run AFTER c.Scheduler is assigned above. The old single
	// wireInstructions call site ran ~2,200 lines earlier where
	// c.Scheduler was still nil, so the nil guard skipped construction on
	// EVERY boot and cron-type user instructions were never scheduled.
	c.wireInstructionScheduler(logger.With("component", "instruction-wiring"))

	// HALO RLM trace-analysis activation (deadcode wave-2 WIRE): the
	// memory trace-store reader + agent.RLMAnalyzer +
	// selfimprove.IssueDetector.ScanTraces path, registered as a periodic
	// scheduler job. Gated on [selfimprove].trace_analysis.enabled
	// (default false): disabled = no job, no constructions, byte-identical
	// boot. Runs after the scheduler exists; must stay before Start (jobs
	// registered at construction are picked up by Scheduler.Start).
	c.wireTraceAnalysis(cfg, logger.With("component", "trace-analysis"))

	// Register scheduler tools now that scheduler exists (scheduler is nil at
	// initial registerBuiltinTools call because it is created after tools).
	// Tool-provider seam (03-migrate.md T1): the eight schedule_*/cron_create
	// tools arrive through the "scheduler" provider - same constructors, same
	// argument, same names; an unbound factory fails closed with zero tools.
	// [tool_providers] config filters the group (04-config.md T2).
	if c.Scheduler != nil && c.ToolRegistry != nil {
		builtin.SetSchedulerProvider(c.Scheduler, c.SecretBroker)
		names := enabledToolProviderNames(cfg, []string{"scheduler"}, logger)
		if len(names) == 0 {
			logger.Debug("scheduler provider disabled by [tool_providers]; skipping")
		} else if _, err := toolprov.RegisterAll(c.ToolRegistry, names); err != nil {
			logger.Error("scheduler tool registration failed", "error", err)
		} else {
			logger.Debug("Registered scheduler tools (deferred, via provider)")
		}
	}

	// Create web server if enabled
	if cfg.Web.Enabled {
		webCfg := web.ServerConfig{
			Addr:         fmt.Sprintf("%s:%d", cfg.Web.Host, cfg.Web.Port),
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 30 * time.Second,
			EnableCORS:   true,
		}

		// Create web handler adapter (implements web.Handler interface)
		webHandler := &webHandlerAdapter{
			agentLoop:      c.AgentLoop,
			statusHandler:  c.StatusHandler,
			runtimeManager: c.ContainerManager,
		}

		// Create authenticator
		// C-04 FIX: Require authentication when web server is enabled.
		// If no secret key is configured, generate a random one to prevent
		// unauthorized access.
		var auth web.Authenticator
		if cfg.Web.SecretKey != "" {
			auth = web.NewBearerAuth(cfg.Web.SecretKey)
		} else {
			// Generate a random secret key to prevent unauthorized access
			// This is a fail-closed default: web enabled without explicit
			// key configuration still requires auth with a random key
			// that can be retrieved from logs or via daemon status.
			// C-04 FIX (hardened): crypto/rand failure here must not
			// silently produce an empty bearer secret, which would leave
			// the web API effectively unauthenticated ("Bearer " matches
			// an empty key). Fail startup instead.
			randomKey, err := generateRandomSecretKey(32)
			if err != nil || randomKey == "" {
				logger.Error("web server cannot start: random secret key generation failed",
					"error", err)
				return nil, fmt.Errorf("web: generate random secret key: %w", err)
			}
			auth = web.NewBearerAuth(randomKey)
			logger.Warn("Web server using auto-generated secret key",
				"hint", "set web.secret_key in config to persist across restarts")
		}

		// Collect server options with adapters
		webOpts := []web.ServerOption{}

		// Wire memory searcher if available
		if c.MemoryManager != nil {
			webOpts = append(webOpts, web.WithMemorySearcher(&memorySearcherAdapter{mgr: c.MemoryManager}))
		}

		// Wire skills lister if available
		if c.SkillRegistry != nil {
			webOpts = append(webOpts, web.WithSkillsLister(&skillsListerAdapter{registry: c.SkillRegistry}))
		}

		// Wire jobs lister if available
		if c.Scheduler != nil {
			webOpts = append(webOpts, web.WithJobsLister(&jobsListerAdapter{scheduler: c.Scheduler}))
		}

		// Wire agent lister when the multi-agent registry is available so
		// /api/v1/agents reflects the live roster discovered from AGENT.md
		// files instead of the static fallback in defaultAgentList().
		if c.AgentRegistry != nil {
			webOpts = append(webOpts, web.WithAgentLister(&agentListerAdapter{registry: c.AgentRegistry}))
		}

		c.WebServer = web.NewServer(webCfg, webHandler, auth, logger.With("component", "web"), webOpts...)
		logger.Info("Web server configured",
			"addr", webCfg.Addr,
			"has_memory", c.MemoryManager != nil,
			"has_skills", c.SkillRegistry != nil,
			"has_jobs", c.Scheduler != nil,
			"has_agent_lister", c.AgentRegistry != nil,
		)
	}

	// Create Telegram bot if enabled
	if cfg.Telegram.Enabled {
		tgDataDir := filepath.Join(cfg.Daemon.DataDir, "telegram")
		tgHandler := telegram.NewAgentHandler(c.SessionStore, c.AgentLoop, tgDataDir, logger.With("component", "telegram-handler"))

		// Resolve token from environment variable if it starts with ${
		tgToken := cfg.Telegram.Token
		if strings.HasPrefix(tgToken, "${") && strings.HasSuffix(tgToken, "}") {
			envVar := tgToken[2 : len(tgToken)-1]
			tgToken = os.Getenv(envVar)
		}

		botCfg := telegram.BotConfig{
			Token:        tgToken,
			AllowedUsers: cfg.Telegram.AllowedUsers,
			AllowedChats: cfg.Telegram.AllowedChats,
			PollTimeout:  cfg.Telegram.PollTimeout,
		}

		bot, err := telegram.NewBot(botCfg, tgHandler.Handle, logger.With("component", "telegram"))
		if err != nil {
			logger.Error("failed to create telegram bot", "error", err)
		} else {
			bot.SetResetter(tgHandler)
			c.TelegramBot = bot
			c.TelegramHandler = tgHandler
			logger.Info("Telegram bot configured",
				"allowed_users", len(cfg.Telegram.AllowedUsers),
				"allowed_chats", len(cfg.Telegram.AllowedChats),
			)
		}
	}

	// Initialize bot persistence whenever bots OR employees are enabled.
	// The employee layer reuses bot.Manager/bot.Store (Hire/ListEmployees
	// fail-closed when botManager is nil). Previously this block was gated
	// on Bots.Enabled only, so employees.enabled=true with bots.enabled=
	// false registered 16 agents.* RPC methods that all returned empty or
	// "bot backend not configured".
	if cfg.Bots.Enabled || cfg.Employees.Enabled {
		botDataDir := cfg.Bots.DataDir
		if botDataDir == "" {
			botDataDir = filepath.Join(cfg.Daemon.DataDir, "bots")
		}
		if err := os.MkdirAll(botDataDir, 0o755); err != nil {
			logger.Error("failed to create bot data directory", "error", err, "path", botDataDir)
		} else {
			botStore, err := bot.NewStore(filepath.Join(botDataDir, "bots.db"))
			if err != nil {
				logger.Error("failed to create bot store", "error", err)
			} else {
				botRouter := bot.NewEventActionRouter(msgBus, newBotTriggerHandler(c, logger))
				botManager := bot.NewManager(botStore, botRouter)

				c.BotManager = botManager
				c.BotStore = botStore
				c.BotRouter = botRouter
				logger.Info("Bot framework initialized",
					"data_dir", botDataDir,
					"max_concurrent", cfg.Bots.MaxConcurrentBots,
					"for_employees", cfg.Employees.Enabled && !cfg.Bots.Enabled,
				)
			}
		}
	}

	// Initialize employee framework (AI Employee Design spec). The
	// employee layer is additive to the bot framework: it reuses the
	// bot.Manager and bot.Store for persistence/execution and layers
	// constitution, goal, and audit semantics on top. We initialize
	// when either employees or bots are enabled (spec: "employees layer
	// over bots").
	if cfg.Employees.Enabled || cfg.Bots.Enabled {
		// Inject the classifier or small-model client as the migrator LLM
		// so Migrate can propose richer constitutions from bot prompts.
		// Prefer ClassifierClient (already falls back to small_model
		// internally). Nil is fine -- the conservative path runs.
		var migratorOpt employee.WiringOption
		if c.ClassifierClient != nil {
			migratorOpt = employee.WithMigratorLLM(c.ClassifierClient)
		} else if c.LLMClient != nil {
			migratorOpt = employee.WithMigratorLLM(c.LLMClient)
		}
		wiring, err := employee.NewManagerFromConfig(
			ctx, cfg, c.BotManager, c.BotStore,
			logger.With("component", "employee-wiring"),
			migratorOpt,
		)
		if err != nil {
			logger.Error("failed to initialize employee framework", "error", err)
		} else {
			c.EmployeeManager = wiring.Manager
			c.ConstitutionStore = wiring.ConstitutionStore
			c.EmployeeGoalStore = wiring.GoalStore
			c.EmployeeAuditStore = wiring.AuditStore
			// Anchor-job teardown (bughunt D4): the hourly anchor ticker
			// runs on a child of the WIRING ctx, which no shutdown path
			// cancels — stopComponents calls StopAnchor so the goroutine
			// exits instead of reading a closed pool forever. Nil (and a
			// no-op at stop) when the chain store never built.
			c.EmployeeStopAnchor = wiring.StopAnchor

			// Inter-agent message store (loop-economics leaf 10).
			// Shares the shared DB when available, else employees dir.
			// Non-fatal on failure: messaging tools simply stay absent.
			var ms *employee.MessageStore
			if wiring.SharedDBPath != "" {
				db, dbErr := sql.Open("sqlite", wiring.SharedDBPath)
				if dbErr != nil {
					logger.Warn("employee messaging: shared db open failed", "error", dbErr)
				} else if m2, msErr := employee.NewMessageStoreFromDB(db, logger.With("component", "employee-messages")); msErr != nil {
					logger.Warn("employee messaging: migrate failed", "error", msErr)
					db.Close()
				} else {
					ms = m2
				}
			}
			if ms == nil {
				ms, err = employee.NewMessageStore(
					filepath.Join(wiring.EmployeesDataDir, "messages.db"),
					logger.With("component", "employee-messages"))
				if err != nil {
					logger.Warn("employee messaging: store init failed; messaging unavailable", "error", err)
					ms = nil
				}
			}
			if ms != nil {
				c.EmployeeMessageStore = ms
				// Must run after the store exists. The earlier call site
				// (before this block) saw a nil store and skipped
				// send_agent_message and inbox, so a policy naming them
				// failed the live-registry check.
				WireEmployeeMessagingForComponents(c)
			}

			// Wire the bus publisher so Pause publishes employee.paused
			// events (spec line 383). The bus is available here but not
			// stored in Components; inject it as an adapter now.
			// E4: also stored on Components so PostTurnAuditor can be
			// wired in Start (where msgBus is not in scope).
			empBusPub := employeeBusPublisher{
				bus:    msgBus,
				logger: logger.With("component", "employee-bus"),
			}
			c.EmployeeManager.SetBusPublisher(empBusPub)
			c.empBusPub = empBusPub
			// Store the bus for Start-time wiring (leaf-11 speak router).
			c.msgBus = msgBus

			// E4: subscribe to employee.critical_finding bus events.
			// PostTurnAuditor publishes these when it detects a critical
			// finding; the subscriber calls Manager.HandleCriticalFinding
			// which auto-pauses the employee. This decouples the auditor
			// from the lifecycle (avoids Manager → GoalLoop → BotRunner →
			// PostTurnAuditor → Manager circular dependency).
			critSub := msgBus.Subscribe("employee-critical-finding", "employee.critical_finding")
			go func() {
				for {
					select {
					case <-c.ctx.Done():
						msgBus.Unsubscribe(critSub)
						return
					case msg, ok := <-critSub.Channel:
						if !ok {
							return
						}
						var ev employee.CriticalFindingEvent
						if err := json.Unmarshal(msg.Payload, &ev); err != nil {
							logger.Warn("employee.critical_finding: unmarshal failed", "error", err)
							continue
						}
						c.EmployeeManager.HandleCriticalFinding(c.ctx, ev)
					}
				}
			}()

			logger.Info("Employee framework initialized",
				"data_dir", wiring.EmployeesDataDir,
				"shared_db", wiring.SharedDBPath != "",
				"constitution_store", wiring.ConstitutionStore != nil,
				"goal_store", wiring.GoalStore != nil,
				"audit_store", wiring.AuditStore != nil,
			)
		}
	}

	// Inter-agent messaging fallback (inter-agent-coord T4 root fix):
	// when the employee gate above did not build the store (employees AND
	// bots both disabled), build it from the daemon data dir so
	// send_agent_message/inbox register for plain agent sessions too -
	// they are agent-platform capabilities, not employee-only. The
	// in-gate wiring above keeps precedence (shared DB, roster
	// reachability).
	if c.EmployeeMessageStore == nil && c.ToolRegistry != nil {
		fbDir := filepath.Join(cfg.Daemon.DataDir, "employees")
		if mkErr := os.MkdirAll(fbDir, 0o755); mkErr == nil {
			if fbStore, fbErr := employee.NewMessageStore(
				filepath.Join(fbDir, "messages.db"),
				logger.With("component", "employee-messages")); fbErr == nil {
				c.EmployeeMessageStore = fbStore
				WireEmployeeMessagingForComponents(c)
			} else {
				logger.Warn("employee messaging: fallback store init failed; messaging unavailable", "error", fbErr)
			}
		}
	}

	// Situational awareness ([awareness] block, plan 20261110-situational
	// leaf 01-moment/02): build the moment.Provider + per-employee def
	// resolver (internal/daemon/awareness_wiring.go) and install the
	// renderer seam on the daemon template loop. Disabled (default) ->
	// buildAwareness returns (nil, nil) -> no renderer set anywhere ->
	// every prompt byte-identical to the pre-tree shape (D1 golden,
	// 00T-moment §3/§4). The template carries agent id "default" (not an
	// employee id), so its static resolution is normally inert — the real
	// consumer is the voice turn runner, which stamps per-employee
	// renderers on the session clones (voice_employee.go MomentResolver).
	// Ordered here because it needs c.EmployeeManager (BotDefinition
	// source) live; reads cfg.Awareness (default disabled).
	//
	// Leaves 02-daystate/02 + 03-weather/02 attach the feeds: the
	// composite daystate.Source (lazy store adapters — the ledger/voice/
	// activity handles land later in this constructor / daemon.go, and
	// unwired deps fail soft to zero contribution) and ONE shared
	// lat/lon-keyed weather.Cache (master Q3) that the resolver only
	// peeks; the weather-refresh job below is the sole warming path.
	if cfg.Awareness.Enabled && c.EmployeeManager != nil {
		awLogger := logger.With("component", "awareness-wiring")
		if c.WeatherFetcher == nil {
			c.WeatherFetcher = weather.New(weather.Config{})
		}
		acfg := cfg.Awareness
		config.NormalizeAwarenessDefaults(&acfg)
		c.WeatherCache = weather.NewCache(c.WeatherFetcher,
			time.Duration(acfg.RefreshMinutes)*time.Minute,
			awLogger.With("component", "weather-cache"))
		// The refresh pass fetches THROUGH the shared cache (Cache is
		// itself a Fetcher): its Fetch warms entries + dedupes within
		// TTL, and the moment resolver only peeks the same cache.
		c.WeatherFetcher = c.WeatherCache
		dsSrc := buildDayStateSource(c, aw2SchedulerLoc(cfg, awLogger), awLogger)
		if _, resolveMoment := buildAwareness(cfg, c.EmployeeManager, awLogger,
			aw2Feeds{DayState: dsSrc, WCache: c.WeatherCache}); resolveMoment != nil {
			c.momentRendererFor = resolveMoment
			c.AgentLoop.SetMomentRenderer(resolveMoment(c.AgentLoop.GetAgentID()))
			logger.Info("situational awareness wired (moment block opt-in enabled)",
				"refresh_minutes", cfg.Awareness.RefreshMinutes)
		}
	}

	// dsh-convergence daemon integration (leaf seams): wire the goal /
	// delegate / plan-mode tool providers and the plan-mode per-session
	// controller NOW that the agent registry, dispatcher, ACP manager, and
	// employee manager are all live. goal + delegate arrive through the
	// toolprov seam gated by [tool_providers] (mirroring the scheduler
	// registration at :4756); plan-mode is registered directly. All seams are
	// typed-nil guarded inside wireDSHConvergence.
	wireDSHConvergence(c, cfg, msgBus, logger)

	// Employee ledger (leaf 03-voice/01): ONE store at
	// <data_dir>/ledger/ledger.db built via buildLedger (pinned degrade
	// posture: open failure -> WARN + nil, everything downstream runs
	// unchanged — the per-call brief no-ops off-by-absence). Ordered
	// after the employee framework so activityChainDB(c) resolves the
	// shared audit-chain handle for the hook composition (04-02 folds
	// the audit row into it). When the store is live, register the
	// ledger tool surface here — the site that has the ToolRegistry
	// handle (03-voice/01 task 1: "return the store and register at the
	// site that has it").
	c.EmployeeLedger = buildLedger(cfg, msgBus, ledgerAuditChain(c, logger), logger.With("component", "ledger-wiring"))
	if c.EmployeeLedger != nil && c.ToolRegistry != nil {
		builtin.RegisterLedgerTools(c.ToolRegistry, c.EmployeeLedger, logger.With("component", "ledger-tools"))
	}
	// Ledger integrity job (leaf 04-ops/01): scheduled VerifyState pass
	// over [ledger] (auto_repair default false, interval_hours default
	// 168). Guarded: nil store (ledger disabled) -> no job registered.
	c.registerLedgerIntegrityJob(cfg, logger.With("component", "ledger-integrity-wiring"))

	// Voice sidecar ([voice] block, voice-sidecar leaf 14): the whole-
	// daemon wiring - call manager, registry, dialer, talk loops,
	// supervisor, child proc, text server, employee binding, and the two
	// Telnyx HTTP routes. Ordered AFTER the loop manager (loopTurnRunner
	// clones loops per session), the session store, the employee
	// framework (goal holds), and the effects ledger (dial reservation);
	// every field captured by WireVoice is assigned before this call
	// (pointer-capture order rule). Disabled boots (default) skip the
	// block entirely - zero goroutines, zero sockets. An ENABLED boot
	// with a broken voice config is a FATAL wiring error: answering
	// phones half-wired strands live callers.
	if cfg.Voice.Enabled {
		vdeps := WireVoiceDeps{
			Config:   cfg,
			Bus:      msgBus,
			Sessions: c.SessionStore,
			Loops:    c.AgentLoopManager,
			Template: c.AgentLoop,
			Effects:  c.EffectsLedger,
			Broker:   c.ensureSecretBroker(logger),
			// Employee definitions (voice-persona fix): the voice turn
			// runner stamps the bound employee's prompt + constitution
			// onto the session loop before every turn. Nil (employees and
			// bots both disabled) degrades to the template persona.
			Employees:   c.EmployeeManager,
			LLMResolver: c.LLMResolver,
			Logger:      logger,
			// Moment renderer seam (awareness leaf 01/02): set only when
			// [awareness] is enabled (nil otherwise -> the turn runner
			// stamps nothing, voice prompts byte-identical, D1).
			MomentResolver: c.momentRendererFor,
			// Bughunt H4/S-3: the voice turn runner arms the same #138 jail
			// mint the chat/dispatch lanes receive — belt-and-suspenders
			// beside the Manager-level arm above, so a voice clone can never
			// end up on the template's un-fenced checker. Same gate: fence
			// disabled (or nil factory) keeps the legacy posture.
			FenceFactory: func() func(rootPath string, noFence bool, sessionID string) security.FenceStage {
				if !cfg.Security.FenceEnabled {
					return nil
				}
				voiceAllowRead := cfg.Security.FenceAllowRead
				return func(rootPath string, noFence bool, sessionID string) security.FenceStage {
					return agent.NewSessionFenceStage(rootPath, voiceAllowRead, noFence, sessionID, logger)
				}
			}(),
		}
		// Contact-display store (contact-display leaf 02): a second
		// handle on the SAME contacts.db the chain uses (WAL +
		// busy_timeout make concurrent handles safe;
		// contact.NewStore's single-writer convention is per-handle).
		// The voice wiring resolves caller numbers through it at the
		// egress boundaries (ended event, status rows, relay header).
		// Fail-soft: an open failure leaves the seam unwired (every
		// surface renders the unknown-caller form) — never a boot error.
		vdeps.ContactDisplayStore = openContactDisplayStore(logger)
		// Ledger brief seams (leaf 03-voice/01): the ONE store built
		// above plus the prompt-in/text-out adapter over the daemon's
		// default LLM client (no new HTTP client; the leaf pins the
		// fallback). Nil store or nil client -> the per-call brief no-ops
		// off-by-absence at release.
		vdeps.LedgerStore = c.EmployeeLedger
		vdeps.BriefLLM = ledgerBriefLLMFunc(c.LLMClient)
		// C-O7 omni router classifier lane (leaf 04/03): the SAME
		// classifier alias client the intent lane uses (schema.go:3012
		// ClassifierModel; nil = auto fails open to NATIVE inside the
		// loop — a classifier-less install is loudly inert, never a
		// stalled call).
		vdeps.OmniClassifyClient = c.ClassifierClient
		// Audit chain: the employee wiring hands the Manager the chain DB
		// handle; voice dial audit rows append through a store opened over
		// the same pool (shared-DB convention, OpenStoreFromDB's Close is
		// a no-op on caller-owned handles).
		if chainDB := activityChainDB(c); chainDB != nil {
			if s, err := auditlog.OpenStoreFromDB(chainDB, logger.With("component", "voice-audit")); err == nil {
				vdeps.Audit = s
			} else {
				logger.Warn("voice wiring: audit chain store unavailable; dial audit rows degraded", "error", err)
			}
		}
		// Supervisor chatter (C6 fast endpoint): voice.supervisor_model
		// resolves to a DEDICATED client through the same
		// createAuxiliaryLLMClientWithResolver path the classifier chain
		// uses (bughunt M1); nil/empty falls back to the classifier
		// chatter below. nil chatter degrades the gate to allow-all with
		// a single construction warning (NewSupervisor logs it).
		//
		// DECIDE-SEAM SHAPE CHOICE (jev-voice-supervisor leaf 04, C2b):
		// when the resolved supervisor model's ModelConfig carries
		// decision_type "systemone", the wiring exposes a DECIDER (a
		// thin adapter over the SAME ModelConfig riding llm's shared
		// SystemOneNoul transport) instead of the text chatter — the
		// gate's Check() honors voice.SupervisorDecider via an interface
		// check and runs the probability path. A text-shaped model keeps
		// the *llm.Client chatter byte-identically. Both satisfy
		// voice.SupervisorChatter; the adapter also satisfies the decider
		// interface.
		vdeps.SupervisorChatterClient = func(modelRef string) *llm.Client {
			cli := createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				modelRef,
				c.LLMResolver,
				logger.With("component", "voice-supervisor-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			// Leaf 02 (mcf): lazily-built client, after the bulk
			// task-store wiring — attach the goal resolver here too.
			c.attachLLMGoalResolver(cli)
			return cli
		}
		vdeps.SupervisorDeciderFactory = func(modelRef string) voice.SupervisorDecider {
			cfg := resolveVoiceSupervisorModelConfig(c, modelRef, logger)
			if cfg == nil || cfg.DecisionType != "systemone" {
				return nil
			}
			logger.Info("voice supervisor model is decision-shaped; wiring the decide seam",
				"supervisor_model", modelRef,
				"decision_type", cfg.DecisionType)
			return &voiceSupervisorDecider{
				cfg:    cfg,
				logger: logger.With("component", "voice-supervisor-llm"),
			}
		}
		vdeps.SupervisorChatter = voiceSupervisorChatter(c)
		// SMS store + replay nonce (plan 20261110-telnyx-texting leaf
		// 03/02, §6): built when the messaging block is enabled OR the
		// inbound leg is explicitly on ($MEEPT_HOME/sms/sms.db, the §4
		// path). Fail-soft: an open failure logs + leaves the store nil
		// — the webhook stays in the D3 parse-and-ack posture, never a
		// boot failure. Owned on Components so stopComponents closes it
		// after the voice stack (callstore ordering precedent).
		if cfg.Voice.Messaging.Enabled || cfg.Voice.Messaging.InboundEnabled {
			smsDir := config.MeeptPath("sms")
			if err := os.MkdirAll(smsDir, 0o755); err != nil {
				logger.Warn("sms store: mkdir failed; messaging webhook stays parse-and-ack", "error", err)
			} else if st, err := sms.Open(filepath.Join(smsDir, "sms.db"), logger.With("component", "sms-store")); err != nil {
				logger.Warn("sms store: open failed; messaging webhook stays parse-and-ack", "error", err)
			} else {
				c.SMSStore = st
				vdeps.MessagingStore = st
				vdeps.MessagingNonces = voicetelnyx.NewNonceStore(6*time.Minute, 10000)
				logger.Info("sms store armed",
					"path", filepath.Join(smsDir, "sms.db"),
					"inbound_enabled", cfg.Voice.Messaging.InboundEnabled,
				)
			}
		}
		wiring, err := WireVoice(c.ctx, vdeps)
		if err != nil {
			if vdeps.ContactDisplayStore != nil {
				_ = vdeps.ContactDisplayStore.Close()
			}
			if c.SMSStore != nil {
				_ = c.SMSStore.Close()
				c.SMSStore = nil
			}
			logger.Error("FATAL: voice wiring failed", "error", err)
			return nil, err
		}
		if wiring == nil {
			// Degraded to disabled (missing secrets broker/token): the
			// daemon boots without voice; every call path stays refused.
			// Nobody owns the display store the vdeps block opened —
			// close it here (the wiring's Stop would have).
			if vdeps.ContactDisplayStore != nil {
				_ = vdeps.ContactDisplayStore.Close()
			}
			if c.SMSStore != nil {
				_ = c.SMSStore.Close()
				c.SMSStore = nil
			}
			c.Voice = nil
			logger.Warn("voice sidecar disabled: wiring degraded (see voice wiring WARN above)")
		} else {
			c.Voice = wiring
			logger.Info("voice sidecar wired",
				"max_concurrent_calls", cfg.Voice.MaxConcurrentCalls,
				"supervisor_enabled", cfg.Voice.SupervisorEnabled,
				"routes_armed", wiring.Routes != nil,
			)
		}
	}

	// Weather refresh job (plan 20261110-situational leaf 03-weather/02):
	// scheduled pass warming the shared c.WeatherCache for every trade-
	// listed employee location (gate §W4 guards inside: awareness
	// disabled, nil BotStore, or zero Weather.Trades defs register
	// NOTHING). Ordered after the voice block so c.Voice (and the day
	// state source's lazy call-count dep) is final; the cache is built
	// at the awareness site above only when enabled.
	c.registerWeatherRefreshJob(cfg, logger.With("component", "weather-refresh-wiring"))

	// Initialize backup scheduler (if configured and enabled)
	if cfg.Backup.IsValidated() {
		sched, err := bkpkg.NewGitBackupScheduler(cfg.Backup, logger)
		if err != nil {
			logger.Warn("Failed to create backup scheduler", "error", err)
		} else {
			sched.SetEffectsLedger(c.EffectsLedger)
			c.BackupScheduler = sched
			logger.Info("Backup scheduler configured",
				"enabled", true,
				"schedule", cfg.Backup.Schedule,
				"retention_days", cfg.Backup.RetentionDays,
				"repo", cfg.Backup.RepoURL,
				"effects_ledger", c.EffectsLedger != nil)
		}
	}

	// Initialize config syncer (Phase 5: Config Sync)
	if cfg.ConfigSync.IsValidated() {
		dataDir := cfg.Daemon.DataDir
		if dataDir == "" {
			home, _ := os.UserHomeDir()
			dataDir = filepath.Join(home, ".meept")
		}

		syncer, err := config.NewConfigSyncer(cfg.ConfigSync, cfg.Backup.NodeID, dataDir, logger)
		if err != nil {
			logger.Warn("Failed to create config syncer", "error", err)
		} else {
			c.ConfigSyncer = syncer
			registerConfigSyncReloadHooks(c, syncer, dataDir, logger)
			logger.Info("Config syncer configured",
				"enabled", true,
				"repo", cfg.ConfigSync.RepoURL,
				"pull_schedule", cfg.ConfigSync.PullSchedule.String())
		}
	}

	// Initialize peer sync puller (merges peer backups into gossip DB).
	// Requires PeerSync to be enabled AND the DualStore to be available
	// (the gossip DB lives there). When PeerSync.RepoURL is empty we
	// inherit from the backup config so operators only set repo_url once.
	if cfg.PeerSync.IsValidated() && c.DualStore != nil {
		syncCfg := cfg.PeerSync
		if syncCfg.RepoURL == "" {
			syncCfg.RepoURL = cfg.Backup.RepoURL
		}
		puller, err := bkpkg.NewSyncPuller(syncCfg, c.DualStore.LocalDB(), c.DualStore.GossipDB())
		if err != nil {
			logger.Warn("Failed to create peer sync puller", "error", err)
		} else {
			c.SyncPuller = puller
			logger.Info("Peer sync puller configured",
				"enabled", true,
				"peers", len(syncCfg.Peers),
				"pull_schedule", syncCfg.PullSchedule.String())
		}
	} else if cfg.PeerSync.IsValidated() && c.DualStore == nil {
		logger.Warn("Peer sync enabled but DualStore unavailable (cluster.enabled=false); sync puller not constructed")
	}

	return c, nil
}
