// Package daemon provides the main daemon lifecycle management.
package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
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
	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
	"github.com/bhodgens/meept/internal/jevgate"
	"github.com/bhodgens/meept/internal/learning"
	"github.com/bhodgens/meept/internal/ledger"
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
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/secrets"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/security/pii"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/bhodgens/meept/internal/validator"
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

	// n8n promotion subsystem (plan 20261224-n8n-promotion leaf 09).
	// ALL nil when [n8n].enabled=false (the shipped default): no client,
	// no sweepers, and the bridge's promote_workflow branch fails the
	// plan with a visible "n8n not configured" reason. Constructed by
	// initializeN8nPromotion (n8n_wiring.go), released by
	// stopN8nPromotion.
	N8nClient   *n8n.Client
	N8nRegistry *promotion.Registry
	// N8nPromotionSweeper drives pending promote plans none->tested
	// (C4 preview stage); nil-safe everywhere.
	N8nPromotionSweeper *promotion.PreviewSweeper
	// N8nPlanSource is the sink-store PlanSource seam shared by the
	// sweeper, the bridge publish branch, and the n8n.* RPC verbs.
	N8nPlanSource *n8nPlanSource
	// N8nScan snapshots the resolved C6 scan policy the components were
	// wired with (n8n.* RPC verbs reuse it — never re-read config).
	N8nScan promotion.ScanConfig
	// n8nStopped (F6c) flips true at the TOP of stopN8nPromotion. The
	// stop path is close-only afterwards — it never nils the handle
	// fields — because live n8n.* RPC handlers read those fields without
	// synchronisation: a concurrent nil-write is a data race (caught by
	// -race), and a nil-after-close read would panic instead of error.
	// n8nOps.Configured() consults this flag, so post-stop verbs keep the
	// not-configured refusal posture while in-flight handlers see closed,
	// non-nil handles whose DB/socket errors surface per-step.
	n8nStopped atomic.Bool
	// n8nLoops joins the daemon-owned n8n goroutines (drift ticker,
	// boot recovery pass) during stopN8nPromotion BEFORE the registry
	// Close, so a tick never queries a closed handle (F6b). The sweeper
	// loop joins through its own Done channel.
	n8nLoops sync.WaitGroup

	SecurityOrchestrator *intsecurity.Orchestrator
	FenceChecker         *intsecurity.FenceChecker
	AgentLoop            *agent.AgentLoop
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
	// SessionHotStore is the underlying hot SQLite store when persistence is
	// healthy (nil on the in-memory degraded fallback). SessionStore may be
	// the archive.ArchivedStore facade wrapping it.
	SessionHotStore session.Store
	// SessionArchive is the sessions.db aging Manager (session-fidelity
	// C-H3). Nil on the memory fallback or when the archive manager failed
	// to construct; the maintenance ticker and session.rollover RPC no-op /
	// report unconfigured when nil.
	SessionArchive *archive.Manager
	// SessionArchiveDir is the resolved archive directory (config
	// session.aging.archive_dir, defaulting to <data_dir>/archive).
	SessionArchiveDir string
	// SessionAgingConfig is the resolved [session.aging] block.
	SessionAgingConfig config.AgingConfig
	// SessionAgingInterval overrides the ticker period in tests; zero means
	// SessionAgingConfig.IntervalHours (default 24h).
	SessionAgingInterval time.Duration
	// N8nBootRecoverySettle overrides the n8n boot-recovery settle wait in
	// tests; zero means the production default (n8nBootRecoverySettleDefault,
	// 5s). A Components field rather than package state so a gating test
	// cannot shorten the boot window for a concurrently running one
	// (delta-C C-08).
	N8nBootRecoverySettle time.Duration
	// SessionAgingTickerDone closes when the aging maintenance ticker exits
	// (daemon Stop). Nil when the ticker was never started (aging disabled).
	SessionAgingTickerDone chan struct{}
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
	// when daemon.turn_journal_enabled is false (ships TRUE since
	// 2026-12-21, ruling #259 seed 3b) or the store failed to open:
	// nil = opted out or open failure (Warn; legacy pipeline path).
	// Owned here so stopComponents closes the handle after the pipeline stops.
	TurnJournal turnjournal.JournalStore

	// EffectsLedger is the external-effect idempotency ledger
	// (effects.SQLiteLedger over <data_dir>/effects.db). Nil when the
	// ledger failed to open -- every wired tool then falls back to its
	// legacy unclaimed path via its nil checks (same degradation posture
	// as ParkStore). Owned here so stopComponents closes the handle after
	// the tools and reconciler have stopped.
	EffectsLedger effects.Ledger

	// ToolIdempotency: tool-call dedupe layer (issue #298,
	// tools.idempotency.enabled). Nil = flag off/store failed (legacy
	// path); stopComponents closes the store handle.
	ToolIdempotency *agent.ToolIdempotency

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

	// llmSessionResolver is the session-fidelity C-D1 canonical-session
	// seam: conversationID -> sessionID via the session store, so
	// llm_calls never records a conv-* id. internal/llm stays
	// session-import-free; unwired clients record unresolved conv-* as "".
	llmSessionResolver func(conversationID string) string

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

	// ModelMetadataStore persists discovered model metadata across restarts
	// (issue #599, $MEEPT_HOME/model_metadata.db). Loaded read-only at boot
	// even when network discovery is disabled; nil when the store failed to
	// open (degrade to memory-only).
	ModelMetadataStore *llm.SQLiteModelMetadataStore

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

	// ConfirmPending is the #304 confirm-pending registry (parked
	// NeedsConfirm tool calls awaiting operator confirmation through
	// tool_calls.confirm). Nil only when the template loop is unwired
	// (no sink armed; executors keep the legacy hard-deny posture).
	ConfirmPending *agent.ConfirmPendingRegistry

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
	// autoProjectSweeper, when non-nil, runs the auto-project cleanup
	// sweep on every archive/delete event (project-model proposal §2.4):
	// archive keeps the session (resumable) but the sweep reaps projects
	// no other session references and whose tree is clean; delete is the
	// decisive moment for the deleted session's own project. The
	// referencer is the Components predicate (any session, live or
	// archived, bound to the project). Best-effort: a sweep failure is
	// logged, never propagated to the archive/delete caller. It runs
	// ASYNC and bounded (scheduleAutoProjectSweep) — the sweep shells out
	// to git per candidate, so running it inline on the lifecycle hook
	// blocked the user's archive/delete RPC on a slow or hung git.
	autoProjectSweeper    projectAutoSweeper
	autoProjectReferencer func(projectID string) bool
	// sweepSlots coalesces the async sweep: capacity 1, so at most ONE
	// sweep is in flight per daemon. A second archive/delete while a
	// sweep runs is answered by that sweep's own pass (the referencer
	// re-reads the session store), and a queued duplicate would only
	// repeat the same work. Nil (hooks built without wiring) spawns one
	// bounded sweep per event without coalescing.
	sweepSlots chan struct{}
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
	// AUTO-PROJECT cleanup tie-in (project-model proposal §2.4): every
	// archive/delete sweeps auto-minted projects with no remaining
	// session references and clean trees. Archive is included — an
	// archived session still references its project (the referencer
	// scans all sessions), so only true orphans reap here. The sweep
	// runs ASYNC and bounded (scheduleAutoProjectSweep), never inline:
	// it shells out to git and must not block the archive/delete caller.
	h.scheduleAutoProjectSweep()
	h.coordinator.OnSessionEvent(ctx, sessionID, string(event))
	if alternateID != "" && alternateID != sessionID {
		// Dispatch under the accounting identity too: the sticky/teardown
		// snapshot keys on it and the deleted row can no longer feed the
		// coordinator's identity resolver.
		h.coordinator.OnSessionEvent(ctx, alternateID, string(event))
	}
}

// autoProjectReferencer reports whether any session (live or archived) is
// bound to projectID — the sweep's keep predicate. Scans the session store
// via ListFiltered(nil) (all origins, archived included). KNOWN LIMIT: the
// in-memory store's ListFiltered hides message-less sessions (its listing
// contract); a healthy boot's SQLite store lists every row, so a session
// minted but never conversed still pins its project in production. On a
// degraded in-memory boot the sweep could reap such a never-used mint —
// acceptable there because the degraded boot already loses project state
// on restart (per-install posture). Nil store = nothing referenced.
// Best-effort by contract: a list failure logs and reports "referenced"
// (fail-safe keeps the project).
func (c *Components) autoProjectReferencer(projectID string) bool {
	if c.SessionStore == nil {
		return false
	}
	sessions, err := c.SessionStore.ListFiltered(nil)
	if err != nil {
		slog.Warn("auto-project sweep: session list failed; treating project as referenced",
			"project_id", projectID,
			"error", err,
		)
		return true
	}
	for _, s := range sessions {
		if s != nil && s.ProjectID == projectID {
			return true
		}
	}
	return false
}

// compile-time proof the bridge satisfies the store's hook interface
// (and the richer alternate-identity shape).
var _ session.SessionLifecycleHook = teardownStoreHook{}
var _ session.SessionLifecycleHookWithAlternate = teardownStoreHook{}

// NewComponents creates all daemon components from configuration: the empty
// DataDir guard, the Components literal, then the ordered boot stages.
// Each stage lives in a components_boot_*.go sibling file; the order here is
// load-bearing, not cosmetic:
//   - S17 writes the package global runtimeWireSandboxLater BEFORE
//     registerBuiltinTools (S18) reads it, or the sandbox silently degrades;
//   - S11 refuses a broken users store when multiuser is enabled (#242) and
//     S12 refuses a non-durable in-memory session store (HI-2), so those
//     stages return errors the caller propagates at their original positions;
//   - S08, S23 and S25 keep their inline failure cleanup (soul, web key,
//     SMSStore) inside the stage, and the caller returns immediately.
//
// If modelsCfg is non-nil, it is used instead of loading models.json5 from
// disk. The provided ctx controls the lifecycle of background goroutines
// spawned by Components; when ctx is cancelled they will exit.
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
	// registerBuiltinTools. Posture (HI-2 matrix, #268): parks.db and
	// turnjournal.db are durable-REQUIRED — a failed open returns an error
	// from the stage and the caller returns nil, err here unless
	// daemon.allow_in_memory opted in (same contract as S12); effects.db
	// stays best-effort (nil ledger degrades to the legacy unclaimed path).
	// The stage hands back the rule-engine handle because
	// registerBuiltinTools reuses it much later in the boot.
	securityEngine, err := stageS13ParksJournal(c, cfg, logger)
	if err != nil {
		return nil, err
	}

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

	// stage S21 (leaf B09): reflection engine, RepoMap generator, per-session
	// AgentLoop manager + worker pool, ChatHandler/Dispatcher session wiring,
	// turn-start working-directory binding and the per-session fence factories.
	stageS21ReflectionFences(c, cfg, logger, msgBus, budgetTracker)

	// stage S22 (leaf B09): job processor + With* chain and the APPEND-ONLY
	// distill registration, worker pool, scheduler + job dependencies,
	// instruction scheduler, HALO trace analysis, scheduler tool provider.
	stageS22JobProcessor(c, cfg, logger, msgBus, taskStore, jobGuardPermTable, jobGuardShellTool)

	// stage S23 (leaf B10): web server, Telegram bot and bot persistence. This
	// is the one failing boot stage -- the web block's crypto/rand guard must
	// abort startup rather than serve behind an empty bearer key -- so the
	// caller returns (nil, err) at the original position, unwrapped.
	if err := stageS23WebTelegramBots(c, cfg, logger, msgBus); err != nil {
		return nil, err
	}

	// stage S24 (leaf B10): employee framework, inter-agent messaging fallback,
	// situational awareness, dsh-convergence provider wiring and the employee
	// ledger. Everything here is non-fatal; failures leave components nil.
	stageS24EmployeeFramework(ctx, c, cfg, logger, msgBus)

	// stage S25 (leaf B11): the voice sidecar block -- call manager, registry,
	// dialer, talk loops, supervisor, child proc, text server, employee
	// binding, Telnyx routes and the SMS store -- followed by the weather
	// refresh job, the backup scheduler, the config syncer and the peer sync
	// puller. The voice block is the tail's one failing path: an ENABLED boot
	// with a broken voice config is a FATAL wiring error, and the stage
	// performs its inline ContactDisplayStore/SMSStore teardown before
	// returning, so the caller returns (nil, err) here -- the original boot
	// position, unwrapped -- and a half-wired voice stack never serves.
	if err := stageS25VoiceAndSync(c, cfg, msgBus, logger, budgetTracker); err != nil {
		return nil, err
	}

	// Session import binding validation (finding A-1): armed LAST, once every
	// store a document's binding fields resolve against exists — projects
	// (S14), the multi-user identity store (S11), the employee manager and
	// goal store (S24). Import RPCs are only served after NewComponents
	// returns, so arming here still precedes the first possible import; a nil
	// store keeps that field's default-deny posture without weakening the
	// others.
	wireSessionImportBindings(c.SessionStore, c.ProjectManager, c.AuthUsersStore, c.EmployeeManager, c.EmployeeGoalStore)

	return c, nil
}
