// Package daemon provides the main daemon lifecycle management.
package daemon

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/activity"
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/agents"
	"github.com/bhodgens/meept/internal/auditlog"
	authpkg "github.com/bhodgens/meept/internal/auth"
	bkpkg "github.com/bhodgens/meept/internal/backup"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/browser"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/calendar"
	"github.com/bhodgens/meept/internal/cluster"
	"github.com/bhodgens/meept/internal/code/ast"
	"github.com/bhodgens/meept/internal/code/lsp"
	codetools "github.com/bhodgens/meept/internal/code/tools"
	"github.com/bhodgens/meept/internal/comm/slack"
	"github.com/bhodgens/meept/internal/comm/telegram"
	"github.com/bhodgens/meept/internal/comm/web"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/debug"
	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/gatecapture"
	"github.com/bhodgens/meept/internal/githubsvc"
	"github.com/bhodgens/meept/internal/groups"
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
	"github.com/bhodgens/meept/internal/memory/vector"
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
	"github.com/bhodgens/meept/internal/security/ssrf"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/shadow/adapters"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/storage"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/toolprov"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/tools/guard"
	"github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/bhodgens/meept/internal/validator"
	"github.com/bhodgens/meept/internal/voice"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
	"github.com/bhodgens/meept/internal/weather"
	"github.com/bhodgens/meept/internal/worker"
	"github.com/bhodgens/meept/internal/workspace"
	"github.com/bhodgens/meept/pkg/id"
	"github.com/bhodgens/meept/pkg/models"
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
	c.ctx, c.cancel = context.WithCancel(ctx)

	// Single shared SpillService for every digest/spill consumer (issue
	// #238): the type carries only immutable config (root override +
	// logger; spill.go: "No goroutines, no locks: every Spill call is
	// independent file I/O"), so one instance is safe to share. Hoisted
	// above the earliest use so the template loop, the registry
	// config, and the shell tool all see the same handle. Never nil.
	spillSvc := llm.NewSpillService("")

	// Agent-groups boot hook (leaf 02, task T4): structural validation of
	// the [security.groups] section BEFORE any component wiring — a
	// cyclic group chain or dangling policy reference fails boot with a
	// named defect (fail closed). Leaf 04 extends the same hook with the
	// C6 live-registry tool-name leg. The registry is built just below
	// (tools.NewRegistry), but the LIVE check does NOT run here: since
	// commit 479666b7 it lives in Components.Start, AFTER every
	// registration path has returned (builtin, scheduler, ledger,
	// platform, employee messaging, voice). A construction-time check
	// would reject policy tool names that are only registered later in
	// Start (a real false positive), so Start is the single leg that can
	// see the fully-populated registry — that order constraint is why
	// NewComponents deliberately leaves the C6 leg inert.
	if err := validateGroupsConfig(cfg); err != nil {
		logger.Error("FATAL: groups config invalid", "error", err)
		return nil, err
	}

	// Groups resolver (agent-groups leaf 04): built ONCE from the loaded
	// config and shared by the registry (loop resolution records + the
	// filterTools dispatch intersection). The normalizer injects the
	// agent-grant vocabulary ("shell_execute" -> "shell") so
	// internal/groups never imports internal/agent.
	//
	// Time-boxed overrides (agent-groups leaf 07, C8): the reader loads
	// $MEEPT_HOME/group_overrides.json5 at boot with its clock injected
	// (EnvGroupsNow: MEEPT_GROUPS_NOW for the e2e gate, wall-clock in
	// production). A malformed FILE or entry FAILS BOOT (named error,
	// fail-closed — same posture as validateGroupsConfig); expired
	// entries are skipped with ONE Warn. The loaded set feeds the
	// resolver's per-subject ExtraAllowsFor seam: deny still beats
	// override and the spec stays the ceiling (resolve.go owns that
	// precedence). The seam answers through the QUERY clock each
	// resolution, so entries expire mid-window without a resolver
	// rebuild.
	groupsOverrides, groupsErr := groups.LoadOverrides(groupsOverridesPath(), groups.OverrideLoadOptions{
		Now:  EnvGroupsNow,
		Warn: func(msg string) { logger.Warn(msg) },
	})
	if groupsErr != nil {
		logger.Error("FATAL: groups overrides invalid", "error", groupsErr)
		return nil, groupsErr
	}
	groupsResolver := groups.NewResolver(
		groupsPoliciesFromConfig(cfg.Security.Groups.Policies),
		groupsBindingsFromConfig(cfg.Security.Groups.Bindings),
		cfg.Security.Groups.DefaultManaged,
		&groups.ResolverOptions{
			NormalizeToolName: agent.CanonicalToolName,
			ExtraAllowsFor: func(subject string) []string {
				return groupsOverrides.AllowsFor(subject, EnvGroupsNow())
			},
		},
	)

	// OTLP metrics export (metrics.otlp) -- opt-in, default OFF. The knob
	// is read here, BEFORE construction, so there is no construction-baked
	// config seam: Enabled gates the constructor entirely. Disabled boots
	// log exactly one Warn line and construct nothing (zero steady-state
	// noise, zero goroutines). Enabled boots construct the exporter with
	// the stdlib HTTP JSON sink and Start() it immediately; shutdown is
	// handled in stopComponents.
	c.wireOTLPExporter(logger)

	// OTLP trace export (metrics.otlp_traces, leaf 07-langfuse-sink) --
	// opt-in, default OFF, same posture. Enabled boots also subscribe the
	// span producer to turn.terminal (typed) + task.step_completed (raw);
	// disabled boots construct nothing at all (zero network activity).
	// Leaf 03: the LLM-call observer attaches LATER, right after the llm
	// client exists (below, after SetUsageStore wiring) -- the client is
	// not constructed yet here. c.otlpTraceSubs carries the producer.
	c.TraceExporter, _, c.otlpTraceSubs = wireOTLPTraces(cfg.Metrics.OTLPTraces, msgBus, nil, logger)

	// Install the env-script resolver for config expansion (see
	// internal/llm/envscript.go): process env first, then the executable
	// `env` script in the meept home. Must happen BEFORE the first
	// LoadProvidersConfig so expansion at boot consults the script. The
	// script is never synced (config-sync refuses it -- remote code execution
	// at boot).
	llm.SetEnvScriptResolver(llm.NewEnvScriptResolver())
	// Same seam for the CONFIG package's expander (internal/config
	// cannot import internal/llm — cycle via tools/mcp): without this,
	// models.json5 apiKey references expanded via plain os.LookupEnv only
	// and a daemon launched outside a sourcing shell (zsh/GUI/launchd)
	// booted with EMPTY provider keys (HTTP 401 "Token not provided",
	// callbrief AgnesAI failure 2026-12-02). *llm.envScriptResolver
	// satisfies config.EnvVarResolver structurally.
	config.SetEnvVarResolver(llm.NewEnvScriptResolver())

	// Load models configuration - fail explicitly if not found
	var configPath string
	var err error
	if len(modelsCfg) > 0 && modelsCfg[0] != nil {
		c.ModelsConfig = modelsCfg[0]
		configPath = "<injected>"
	} else {
		c.ModelsConfig, configPath, err = loadModelsConfigWithPath(logger)
		if err != nil {
			logger.Error("FATAL: Failed to load models configuration",
				"error", err,
				"searched_paths", []string{"config/models.json5", "~/.meept/models.json5"},
				"hint", "Copy config/models.json5 to ~/.meept/models.json5 or run daemon from project directory",
			)
			return nil, fmt.Errorf("models configuration required: %w", err)
		}
	}
	c.ModelsConfigPath = configPath
	logger.Info("Loaded models configuration",
		"path", configPath,
		"default_model", c.ModelsConfig.Model,
		"small_model", c.ModelsConfig.SmallModel,
		"providers", getProviderNames(c.ModelsConfig),
	)

	// Initialize shared OAuth token store and refresh manager.
	// This must happen before LLM client creation so that the TokenResolver
	// can be injected into the provider manager for OAuth-backed endpoints.
	c.initializeOAuth(cfg, logger)

	// Create security checker
	secCfg := security.Config{
		AllowedPaths:                cfg.Security.AllowedPaths,
		BlockedPaths:                cfg.Security.BlockedPaths,
		BlockFinancial:              cfg.Security.BlockFinancial,
		RequireConfirmationHigh:     cfg.Security.RequireConfirmationHigh,
		RequireConfirmationCritical: cfg.Security.RequireConfirmationCritical,
	}
	// C5 file backstop (agent-groups 03-mutation-gate): arm the
	// groups-backstop stage when default_managed=true so non-admin agents
	// are denied file/shell access to the users store, agent definitions,
	// and the groups config section. Carried by ConfigSnapshot into every
	// per-session checker clone. admin_agents drive the admin exemption.
	if cfg.Security.Groups.DefaultManaged {
		admins := make(map[string]struct{}, len(cfg.Security.Groups.AdminAgents))
		for _, a := range cfg.Security.Groups.AdminAgents {
			if a != "" {
				admins[a] = struct{}{}
			}
		}
		secCfg.GroupsBackstop = security.GroupsBackstopConfig{
			Enabled:     true,
			Home:        config.MeeptHome(),
			UsersFile:   cfg.MultiUser.UsersFile,
			AdminAgents: admins,
		}
		logger.Info("groups backstop armed (default_managed=true)",
			"admin_agents", cfg.Security.Groups.AdminAgents,
			"users_file", cfg.MultiUser.UsersFile)
	}
	c.SecurityChecker = security.NewPermissionChecker(secCfg)

	// Create security orchestrator for input sanitization, output monitoring, and shell scanning
	c.SecurityOrchestrator = createSecurityOrchestrator(cfg, logger)

	// Fence sandboxing (agent-groups leaf 01): there is NO shared mutable
	// FenceChecker anymore. Every session-scoped loop gets a FRESH,
	// session-owned fence instance (rooted at the session's working
	// directory) injected at loop-creation time via the factory below;
	// enforcement itself is the central FenceStage inside
	// pkg/security.PermissionChecker.CheckPermissionForAgent.
	// c.FenceChecker stays nil (kept for compile compatibility of
	// out-of-tree embedders).

	// Create LLM client with budget tracking
	// Semantic cache tier wiring (llm-serving-tiers leaf 02 T5,
	// wiring-followups-final leaf 05): the ONE shared embedding provider
	// is hoisted ahead of the client build so the semantic cache tier and
	// the memory-stack blocks below reuse the SAME handle - never a
	// duplicate vector.NewProviderFromConfig construction.
	var embedder vector.Provider
	if cfg.Memory.Embeddings.Enabled {
		emb, embErr := vector.NewProviderFromConfig(cfg.Memory.Embeddings)
		if embErr != nil {
			logger.Warn("Failed to create embedding provider, vector search disabled", "error", embErr)
		} else {
			embedder = emb
		}
	}
	llmCfg := createLLMConfig(c.ModelsConfig, logger)
	var budgetTracker *llm.Budget
	// Decision-model irreversibility gate (decision-model leaf 03). Built in
	// the resolver block below when decision_gate_enabled; registered onto
	// the hook registry at the hook-wiring block. Nil = feature off.
	var decisionGate *builtin.DecisionGateHook
	// Gate capture store (jev-command-gate leaf 02, Contract C4): the
	// two-chokepoint capture sink. Built lazily below when EITHER chokepoint
	// source exists (a decision gate OR a shell permission table); nil =
	// capture disabled, every consumer nil-guards. Open failure is logged
	// and degrades to no capture - never blocks boot.
	var gateCap *gateCaptureStore
	// JeV command-score gate (jev-command-gate leaf 01 T5 + wiring-gap
	// leaf 04, issue #87). Built in the resolver block below ONLY when
	// [security.jev_command_gate].enabled; registered onto the hook
	// registry at the hook-wiring block. Nil = feature off (the opt-in
	// default) -- construction and registration both no-op.
	var jevScoreGate *jevgate.ScoreGateHook
	// Shared decision-model client (acp-permission-decision leaf 03,
	// Contract C): ONE *llm.DecisionClient instance serves both consumers --
	// the tool-call gate hook above and the ACP permission lane below --
	// constructed in the resolver block when EITHER is enabled. The
	// interface type holds *llm.DecisionClient (satisfies both seams); nil
	// when neither consumer needs it (zero overhead, no slot resolved).
	var decisionClient acp.Decisioner
	if llmCfg != nil {
		// Create budget tracker from config. llmBudgetConfigFromConfig applies the
		// single global switch (llm.budget.enabled) and is the only place budget
		// values cross from meept.json5 into enforcement: switch off -> zero
		// config -> the tracker is unlimited.
		budgetTracker = llm.NewBudget(llmBudgetConfigFromConfig(cfg.LLM.Budget), logger.With("component", "budget"))
		// Advisory budget wiring (s-r parity tree, leaf 08, Contract C7): a
		// "steer"-configured budget never refuses a turn; instead it emits one
		// BudgetAdvisorySignal per breach episode. Bridge the llm-side seam onto
		// the EXISTING agent.quota_wait topic with class "budget_advisory" (same
		// posture as the budget park events above) - never a new topic, never a
		// new WS type, and nil-safe when the bus is absent.
		if msgBus != nil {
			budgetTracker.SetAdvisoryPublisher(func(sig llm.BudgetAdvisorySignal) {
				payload := map[string]any{
					"class":    sig.Class,
					"limit":    sig.Limit,
					"used":     sig.Used,
					"cap":      sig.Cap,
					"scope":    sig.Scope,
					"agent_id": "budget",
				}
				msg, err := models.NewBusMessage(models.MessageTypeEvent, "budget", payload)
				if err != nil {
					logger.Warn("budget advisory signal marshal failed — signal dropped", "limit", sig.Limit, "error", err)
					return
				}
				msg.Topic = "agent.quota_wait"
				msgBus.Publish("agent.quota_wait", msg)
			})
		}

		// Start periodic cleanup of stale task/session entries (TTL=24h, run hourly)
		c.BudgetCleanupStop = budgetTracker.StartPeriodicCleanup(24*time.Hour, 1*time.Hour)
		logger.Info("Budget periodic cleanup started", "ttl", "24h", "frequency", "1h")

		// Create token cache if enabled
		var tokenCache *llm.TokenCacheCoordinator
		if cfg.LLM.Cache.Enabled {
			cacheCfg := llm.DefaultCacheConfig()
			cacheCfg.L2DBPath = filepath.Join(cfg.Daemon.DataDir, "token_cache.db")
			// Apply config from TOML if specified
			if cfg.LLM.Cache.L1MaxEntries > 0 {
				cacheCfg.L1MaxEntries = cfg.LLM.Cache.L1MaxEntries
			}
			if cfg.LLM.Cache.L2Enabled {
				cacheCfg.L2Enabled = true
			}
			if cfg.LLM.Cache.DefaultTTLMin > 0 {
				cacheCfg.DefaultTTL = time.Duration(cfg.LLM.Cache.DefaultTTLMin) * time.Minute
			}
			// Metrics store for cache.hit / cache.miss / cache.eviction
			// (context-reduction L02). Built BEFORE the coordinator so it
			// is passed at construction -- never a nil store on the stock
			// wiring. The handle is exposed on Components.MetricsStore so
			// daemon.New reuses it for every other consumer instead of
			// opening a second connection to the same SQLite file. A load
			// failure degrades to a nil store (cache metrics dark, cache
			// itself fully functional) rather than blocking startup -- the
			// same posture as every other metrics-store consumer.
			metricsStore, mErr := metrics.NewStore(&metrics.StoreConfig{
				DatabasePath:  filepath.Join(cfg.Daemon.DataDir, "metrics.db"),
				BatchSize:     100,
				FlushInterval: 10 * time.Second,
			})
			if mErr != nil {
				logger.Warn("Cache metrics store unavailable: cache.hit/cache.miss will not be recorded", "error", mErr)
			} else {
				c.MetricsStore = metricsStore
			}
			var err error
			tokenCache, err = llm.NewTokenCacheCoordinatorWithMetrics(cacheCfg, c.MetricsStore)
			if err != nil {
				logger.Warn("Failed to create token cache", "error", err)
			} else {
				logger.Info("Token cache initialized",
					"l1_max_entries", cacheCfg.L1MaxEntries,
					"l2_enabled", cacheCfg.L2Enabled,
					"db_path", cacheCfg.L2DBPath,
					"default_ttl", cacheCfg.DefaultTTL,
					"metrics_enabled", c.MetricsStore != nil,
				)
			}
		}

		// Build client options
		clientOpts := []llm.ClientOption{
			llm.WithLogger(logger),
			llm.WithBudget(budgetTracker),
		}
		if tokenCache != nil {
			clientOpts = append(clientOpts, llm.WithTokenCache(tokenCache))
		}
		// Semantic cache tier (llm-serving-tiers leaf 02 T5 + wiring-
		// followups-final leaf 05): nil (disabled default or degraded
		// embedder resolution) leaves clientOpts byte-identical -
		// WithSemanticCache ignores a nil cache by contract.
		if semanticCache := buildSemanticCacheTier(cfg, embedder, logger); semanticCache != nil {
			clientOpts = append(clientOpts, llm.WithSemanticCache(semanticCache))
		}
		c.LLMClient = llm.NewClient(llmCfg, clientOpts...)

		// Tree 02 wiring (leaves 03+05): failure-policy retry budget and
		// the adaptive 429 pacer. Both default-safe: ShortRetries <= 0
		// clamps to 3 inside the client; a disabled pacer is never
		// constructed, so wiring is inert when llm.failure_policy.pacing
		// is off (D15 default).
		fp := cfg.LLM.FailurePolicy
		c.LLMClient.SetFailurePolicyConfig(&llm.FailurePolicyConfig{
			Horizon:                fp.Horizon,
			BaseThrottle:           fp.BaseThrottle,
			BaseQuota402Extra:      fp.BaseQuota402Extra,
			PollFloor:              fp.PollFloor,
			ShortRetries:           fp.ShortRetries,
			PacingEnabled:          fp.Pacing.Enabled,
			PacingTarget429PerHour: fp.Pacing.Target429PerHour,
			PacingMinInterval:      fp.Pacing.MinInterval,
			PacingMaxInterval:      fp.Pacing.MaxInterval,
		})
		// Session affinity (session-affinity tree leaf 02): the
		// OpenAI-compatible client sends llm.session_affinity.header
		// on every request by default (DefaultConfig() enables it);
		// Anthropic (leaf 03) and Codex are wired separately.
		sa := cfg.LLM.SessionAffinity
		c.LLMClient.SetSessionAffinityConfig(&llm.AffinityConfig{
			Enabled:         sa.Enabled,
			Header:          sa.Header,
			AnthropicHeader: sa.AnthropicHeader,
			IdleRelease:     sa.IdleRelease,
			TeardownTimeout: sa.TeardownTimeout,
		})
		// AKV payload client (context-engineering 06-03, C10): map
		// [llm.akv] onto the client-level setter (SetSessionAffinityConfig
		// pattern). Zero value = disabled — the drop/reposition fields are
		// never constructed; capability is probed per (host, session) when
		// enabled.
		c.LLMClient.SetAKVConfig(llm.AKVConfig{
			Enabled:         cfg.LLM.AKV.Enabled,
			K:               cfg.LLM.AKV.K,
			RepositionStart: cfg.LLM.AKV.RepositionStart,
			RepositionEvery: cfg.LLM.AKV.RepositionEvery,
		})
		if fp.Pacing.Enabled {
			llmMetricsStore, mErr := llm.NewMetricsStoreForPacing(filepath.Join(cfg.Daemon.DataDir, "llm_metrics.db"))
			if mErr != nil {
				logger.Warn("Adaptive pacing disabled: metrics store unavailable", "error", mErr)
			} else {
				c.LLMClient.SetPacer(llm.NewAdaptivePacer(llmMetricsStore, llm.PacingConfig{
					Enabled:          true,
					Target429PerHour: fp.Pacing.Target429PerHour,
					MinInterval:      fp.Pacing.MinInterval,
					MaxInterval:      fp.Pacing.MaxInterval,
				}))
				logger.Info("Adaptive 429 pacing enabled",
					"target_429_per_hour", fp.Pacing.Target429PerHour,
					"min_interval", fp.Pacing.MinInterval.String(),
					"max_interval", fp.Pacing.MaxInterval.String(),
				)
			}
		}

		c.TokenCache = tokenCache

		// Leaf 03 (llm-hop-tracing, C7): with the trace exporter armed, attach
		// the llm-call observer bridge onto the client so every completed call
		// becomes an llm.call span. The client fires the observer from its own
		// async goroutine (never the request path); nil-guarded, and the
		// disabled posture (no subs) attaches nothing. Secondary clients
		// (Anthropic/Codex set below when the manager builds them) go through
		// the same seam.
		if c.otlpTraceSubs != nil && c.LLMClient != nil {
			c.LLMClient.SetLLMCallObserver(c.otlpTraceSubs.llmCallObserver())
		}

		logger.Info("LLM client initialized successfully",
			"provider", llmCfg.ProviderID,
			"model", llmCfg.ModelID,
			"base_url", llmCfg.BaseURL,
			"budget_hourly_token_limit", cfg.LLM.Budget.HourlyTokenLimit,
			"budget_daily_token_limit", cfg.LLM.Budget.DailyTokenLimit,
			"budget_hourly_cost_limit", cfg.LLM.Budget.HourlyCostLimit,
			"budget_daily_cost_limit", cfg.LLM.Budget.DailyCostLimit,
			"budget_per_task_limit", cfg.LLM.Budget.PerTaskTokenLimit,
			"budget_per_session_limit", cfg.LLM.Budget.PerSessionTokenLimit,
			"budget_aggressiveness", cfg.LLM.Budget.Aggressiveness,
		)

		// Create LLM resolver for skill model resolution (must be initialized
		// before auxiliary clients so they can use alias-based model selection)
		providersCfg, err := llm.LoadProvidersConfigDefault()
		if err != nil {
			logger.Warn("Failed to load providers config for resolver", "error", err)
		} else {
			c.LLMResolver = llm.NewResolver(providersCfg, logger.With("component", "resolver"))
			// Quota-aware rotation (quota-reset-resilience): gate candidate
			// skipping on llm.quota_retry.
			quotaCfg := llm.ConfigFromSchema(&cfg.LLM.QuotaRetry)
			c.LLMResolver.SetQuotaConfig(&quotaCfg)
			// Unrated-model policy (review-hardening leaf 11, finding K):
			// llm.unrated_policy = warn (default) | floor | exclude. An
			// empty/unknown value parses to warn — the pre-leaf outcome —
			// with a startup warn naming the typo (fail-open, never a
			// boot-fail).
			unratedPolicy, unratedOK := llm.ParseUnratedPolicy(cfg.LLM.UnratedPolicy)
			if !unratedOK {
				logger.Warn("llm.unrated_policy value not recognized; falling back to \"warn\"",
					"value", cfg.LLM.UnratedPolicy)
			}
			c.LLMResolver.SetUnratedPolicy(unratedPolicy)
			logger.Debug("LLM resolver initialized")

			// Decision-model irreversibility gate (decision-model tree leaf
			// 03, docs/plans/decision-model/03-irreversibility-gate.md) +
			// the ACP permission decision lane (acp-permission-decision
			// leaf 03, Contract C). The ONE shared *llm.DecisionClient is
			// constructed when EITHER consumer needs it: the gate hook is
			// opt-in on decision_gate_enabled; the ACP lane opts in on
			// [acp] permission_mode == "decision" (and only arms when
			// [acp] enabled is also true). Neither on => no client built at
			// all (zero overhead). Either on with an unconfigured
			// decision_model slot => Available()==false => the gate stays
			// inert (fail-open) and the ACP lane fails closed per-session
			// (unavailable) -- both without behavior change for installs
			// that opted out. Registration onto the hook registry happens
			// below at the hook-wiring block.
			acpWantsDecision := cfg.ACP.Enabled && (cfg.ACP.PermissionMode == "decision" || cfg.ACP.ResolveRank)
			jevGateEnabled := cfg.Security.JevCommandGate.Enabled
			if providersCfg.DecisionGateEnabled || acpWantsDecision || jevGateEnabled {
				decisionClient = llm.NewDecisionClient(c.LLMResolver, logger.With("component", "decision-client"))
			}
			if providersCfg.DecisionGateEnabled {
				decisionGate = builtin.NewDecisionGateHook(
					decisionClient,
					providersCfg.DecisionEscalationThreshold,
					providersCfg.DecisionGateTools,
					logger,
				)
				decisionGate.SetEnabled(true)
				logger.Info("decision gate armed",
					"threshold", providersCfg.DecisionEscalationThreshold,
					"tools", providersCfg.DecisionGateTools,
				)
			}
			// Gate capture store (jev-command-gate leaf 02, Contract C4).
			// Built when the decision gate armed (chokepoint-1 source) or
			// the jev score gate is enabled (its RecordScore/Escalated
			// seam rides this same store); the permission-table side
			// attaches its arm when the table is wired further down.
			// Best-effort: an open failure logs and leaves capture
			// disabled.
			if (decisionGate != nil || jevGateEnabled) && gateCap == nil {
				gc, gcErr := newGateCaptureStore(gatecapture.DefaultDBPath(), logger)
				if gcErr != nil {
					logger.Warn("gate capture store unavailable; capture disabled",
						"error", gcErr, "path", gatecapture.DefaultDBPath())
				} else {
					gateCap = gc
					c.GateCapture = gc
					logger.Info("gate capture store open", "path", gatecapture.DefaultDBPath())
				}
			}
			// JeV graded command-safety score gate (issue #87;
			// docs/plans/20261031-jev-command-gate leaf 01 T5 +
			// docs/plans/20261103-wiring-gap-remediation/04-jev-gate-wiring.md).
			// Constructed ONLY when [security.jev_command_gate].enabled
			// (opt-in default false = zero behavior change; a nil field is
			// the registration block's "not registered" signal). The scorer
			// is the SAME shared *llm.DecisionClient the decision gate and
			// ACP lane use (its ScoreCommand satisfies jevgate.ScoreClient);
			// jevGateEnabled above already pulled the client into
			// existence. Degraded posture never boot-fails: an unconfigured
			// decision_model slot leaves the client Available()==false, and
			// the hook then escalates every shell call per-branch
			// (fail-closed Contract C3) -- the operator opted in, so ASK is
			// the safe render. A type-assert miss leaves a nil scorer,
			// which BeforeToolCall also routes to ASK. The capture store is
			// both the hook's ConfirmFlow and its Recorder (leaf-02
			// gatecapture_wiring.go adapters); typed-nil guard per
			// internal/daemon/AGENTS.md -- a nil *gateCaptureStore must
			// never be boxed into the interface fields.
			if jevGateEnabled {
				var scorer jevgate.ScoreClient
				if sc, ok := decisionClient.(jevgate.ScoreClient); ok {
					scorer = sc
				}
				var confirmFlow jevgate.ConfirmFlow
				var recorder jevgate.Recorder
				if gateCap != nil {
					confirmFlow = gateCap
					recorder = gateCap
				}
				jevScoreGate = jevgate.NewScoreGateHook(
					scorer,
					jevScoreGateConfigFromConfig(&cfg.Security.JevCommandGate),
					confirmFlow,
					logger,
				)
				jevScoreGate.SetRecorder(recorder)
				c.JevScoreGate = jevScoreGate
				logger.Info("jev score gate armed",
					"score_threshold", cfg.Security.JevCommandGate.ScoreThreshold,
					"confidence_threshold", cfg.Security.JevCommandGate.ConfidenceThreshold,
				)
			}
		}

		// Create pricing syncer for dynamic model pricing
		pricingSyncer := llm.NewPricingSyncer(llm.PricingSyncerConfig{
			OpenRouterURL: "https://openrouter.ai/api/v1/models",
			SyncInterval:  6 * time.Hour,
			Logger:        logger.With("component", "pricing-sync"),
		})
		c.PricingSyncer = pricingSyncer

		// Wire pricing syncer into resolver for live cost enrichment
		if c.LLMResolver != nil {
			c.LLMResolver.SetPricingSyncer(pricingSyncer)
		}

		// Runtime manager construction happens HERE, before the teardown
		// wiring below: the llama teardown adapter captures the manager
		// POINTER at construction. Constructing it later (its old position
		// was after the provider block) left the adapter holding a nil
		// manager for the daemon's lifetime -- Handles() could never resolve
		// a snapshot key to a live runtime and every erase fell to
		// CloudTeardown's no-op (session-affinity leaf-07 live-gate finding:
		// hermetic unit tests pass with an explicitly-constructed manager;
		// only the real wiring order exposes the nil).
		c.ContainerManager = llm.NewRuntimeManager(logger)

		// Contract-2 bus seam (llama-hang-watchdog leaf 03): the manager
		// publishes runtime.health events (verdict tri-state, hang
		// detection + watchdog re-arm) through this closure, which is the
		// ONLY bridge from internal/llm to the bus -- the manager itself
		// stays bus-free and the setter is nil-safe. msgBus is the
		// NewComponents parameter, live at this point; the payload map the
		// manager builds already carries exactly the Contract-2 keys
		// (endpoint_key/verdict/model/detail/ts), so it is marshaled
		// unchanged into the BusMessage.
		c.ContainerManager.SetHealthEventPublisher(func(topic string, payload map[string]any) {
			blob, err := json.Marshal(payload)
			if err != nil {
				logger.Error("runtime health event marshal failed", "topic", topic, "error", err)
				return
			}
			msgBus.Publish(topic, &models.BusMessage{
				ID:        id.Generate("runtime-health-"),
				Type:      models.MessageTypeEvent,
				Topic:     topic,
				Source:    "runtime-manager",
				Timestamp: time.Now().UTC(),
				Payload:   blob,
			})
		})

		// Session teardown (session-affinity leaf 06, master Contract 6):
		// the coordinator subscribes to the session store's lifecycle hook
		// and fans archive/delete/idle events out to the adapters. Keyed on
		// the resolver's session→endpoint snapshot -- the SAME key the sticky
		// map remembers (leaf 01's WithTaskScope accounting session id), so
		// the lookup always matches what was served. The llama adapter
		// reference-counts over the snapshot: only the LAST session on an
		// endpoint triggers an erase.
		if c.LLMResolver != nil {
			endpointsFn := c.LLMResolver.SessionEndpoints
			teardownTimeout := cfg.LLM.SessionAffinity.TeardownTimeout
			adapters := []llm.TeardownAdapter{
				llm.NewLlamaServerTeardown(c.ContainerManager, endpointsFn, teardownTimeout, logger.With("component", "llama-teardown")),
				// Dispatch-registry fallback (llama-swap-runtime 03-verification):
				// the sticky snapshot records SUCCESSES only; a session whose
				// proxy dispatches failed still erases via the dispatch-time
				// registry the RuntimeManager keeps. Snapshot-hit sessions never
				// reach it (the coordinator's own dispatch resolves first).
				llm.SwapDispatchTeardownAdapter(c.ContainerManager, logger.With("component", "swap-dispatch-teardown")),
				llm.NewCloudTeardown(logger.With("component", "cloud-teardown")),
			}
			c.TeardownCoordinator = llm.NewTeardownCoordinator(adapters, endpointsFn, teardownTimeout, logger.With("component", "teardown-coordinator"))
			// Dispatch-registry fallback (llama-swap-runtime 03-verification):
			// the sticky snapshot records SUCCESSES only; a session whose
			// proxy dispatches failed (4xx/5xx upstream) still erases via the
			// dispatch-time registry the RuntimeManager keeps. The registry
			// keys on the dispatch scope ids (session/conversation AND task);
			// a miss by id falls to the session's task lineage via the task
			// store (resolved lazily — the registry is constructed later in
			// boot than this wiring).
			coordinator := c.TeardownCoordinator
			coordinator.SetEndpointFallback(func(id string) (string, bool) {
				if key, ok := c.ContainerManager.SwapDispatchEndpointForSession(id); ok {
					return key, true
				}
				if c.TaskRegistry != nil {
					if tasks, err := c.TaskRegistry.GetTasksForSession(context.Background(), id); err == nil {
						for _, t := range tasks {
							if t == nil {
								continue
							}
							if key, ok := c.ContainerManager.SwapDispatchEndpointForSession(t.ID); ok {
								return key, true
							}
						}
					}
				}
				return "", false
			})
		}

		// Context-length discovery (llm-resilience-forest tree 05 leaf 01,
		// DECISIONS.md D13). Constructed ONLY when enabled: disabled is the
		// default and must mean zero behavior change (no syncer, no
		// network traffic, no fetcher registrations). NO fetcher is ever
		// registered for OpenAI or Anthropic (D13: their endpoints expose
		// no context length).
		if cfg.LLM.ContextDiscovery.Enabled {
			discovery := llm.NewContextDiscovery(llm.ContextDiscoveryConfig{
				Enabled:              true,
				Interval:             cfg.LLM.ContextDiscovery.Interval,
				AllowContextOverride: cfg.LLM.ContextDiscovery.AllowContextOverride,
			}, nil)
			discovery.SetLogger(logger.With("component", "context-discovery"))
			// Ollama: local, no auth.
			discovery.SetEndpoint(llm.ProviderIDOllama, "http://localhost:11434", "")
			discovery.RegisterFetcher(llm.ProviderIDOllama, func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
				return llm.FetchOllamaContexts(ctx, discovery.Client(), logger, baseURL, apiKey)
			})
			// OpenRouter: same fetch the pricing sync uses; single fetch
			// per tick keeps it inside the pricing-sync politeness budget.
			if orDef, ok := llm.GetProviderByID("openrouter"); ok {
				discovery.SetEndpoint("openrouter", orDef.BaseURL, os.Getenv(orDef.APIKeyEnvVar))
				discovery.RegisterFetcher("openrouter", func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
					return llm.FetchOpenRouterContexts(ctx, discovery.Client(), logger, baseURL, apiKey)
				})
			}
			// LM Studio (tree 05 leaf 03): local, no auth (AuthEnvVar with
			// unset APIKeyEnvVar). Base URL from the registry entry
			// (http://localhost:1234/v1 default); the fetcher reads
			// /v1/models for ids and /api/v0/models for context metadata.
			if lmsDef, ok := llm.GetProviderByID(llm.ProviderIDLMStudio); ok {
				discovery.SetEndpoint(llm.ProviderIDLMStudio, lmsDef.BaseURL, "")
				discovery.RegisterFetcher(llm.ProviderIDLMStudio, llm.NewLMStudioFetcher(discovery.Client(), logger))
			}
			// vllm + llama-server first-class discovery (review-hardening
			// leaf 10, finding J): same canonical-provider registration
			// shape as lmstudio — static default endpoints, tolerant
			// fetchers (unreachable server -> empty map, no merge).
			if vllmDef, ok := llm.GetProviderByID(llm.ProviderIDVLLM); ok {
				discovery.SetEndpoint(llm.ProviderIDVLLM, vllmDef.BaseURL, "")
				discovery.RegisterFetcher(llm.ProviderIDVLLM, llm.NewVLLMFetcher(discovery.Client(), logger))
			}
			if lsDef, ok := llm.GetProviderByID(llm.ProviderIDLlamaServer); ok {
				discovery.SetEndpoint(llm.ProviderIDLlamaServer, lsDef.BaseURL, "")
				discovery.RegisterFetcher(llm.ProviderIDLlamaServer, llm.NewLlamaServerFetcher(discovery.Client(), logger))
			}
			// llama.cpp local-models: the /props fetch uses the base URL
			// the RuntimeManager resolved for the shared endpoint (spec:
			// endpoint resolution, not provider config). The accessor is
			// consulted per sync tick; when the endpoint is not yet up the
			// fetcher returns an empty map, which is the correct tolerant
			// behavior (nothing discovered, nothing merged).
			discovery.SetEndpoint(llm.LocalModelsProviderID, "pending", "")
			discovery.RegisterFetcher(llm.LocalModelsProviderID, func(ctx context.Context, baseURL, apiKey string) (map[string]int, error) {
				if baseURL == "pending" || c.ContainerManager == nil {
					return map[string]int{}, nil
				}
				base, ok := c.ContainerManager.EndpointBaseURL(llm.LocalModelsProviderID)
				if !ok {
					return map[string]int{}, nil
				}
				modelKeys := c.ContainerManager.ModelKeys(llm.LocalModelsProviderID)
				return llm.FetchLocalModelsContexts(ctx, discovery.Client(), logger, base, modelKeys), nil
			})
			if c.LLMResolver != nil {
				discovery.SetResolver(c.LLMResolver)
			}
			c.ContextDiscovery = discovery
			logger.Info("Context discovery enabled",
				"interval", cfg.LLM.ContextDiscovery.Interval,
				"allow_context_override", cfg.LLM.ContextDiscovery.AllowContextOverride)
		}

		// Construct routing decision logger and wire it into the resolver.
		// Decisions are persisted to SQLite for later mining (Phase 4
		// student-learns-routing). Best-effort: if the logger fails to
		// construct, the resolver continues without persistence.
		routingLogger, rlErr := llm.NewRoutingLogger(
			filepath.Join(cfg.Daemon.DataDir, "routing.db"),
			logger.With("component", "routing-log"),
		)
		if rlErr != nil {
			logger.Warn("Failed to create routing decision logger", "error", rlErr)
		} else {
			c.RoutingLogger = routingLogger
			if c.LLMResolver != nil {
				c.LLMResolver.SetRoutingLogger(routingLogger)
			}
			logger.Debug("Routing decision logger initialized")
		}

		// Data posture (sovereign-router-parity leaf 05, Contract C4):
		// wire the secret scanner into the resolver's position-1 posture
		// filter. A SEPARATE scanner instance from the tools-side one
		// below (that one guards file/shell tool I/O at the tool
		// boundary; this one guards the OUTBOUND prompt at the routing
		// boundary — the leaf review checklist requires the existing
		// tools-side wiring untouched). The narrow structural seam is
		// required: internal/llm cannot import internal/security
		// (security -> preferences -> tools -> llm cycle; documented in
		// posture.go). Nil would mean the gate fail-opens; the scanner is
		// always constructible, so the gate is live on every install —
		// the OPT-IN dimension is the per-model data_posture key, not the
		// scanner: with no key anywhere every model is Private and the
		// filter allows everything (byte-identical flag-off).
		if c.LLMResolver != nil {
			c.LLMResolver.SetPostureScanner(intsecurity.NewSecretScanner())
			logger.Debug("Posture scanner wired into resolver")
		}

		// Create auxiliary LLM clients for classifier and summarizer
		// Use resolver for alias-based model selection (enables fallback rotation)
		classifierRef := c.ModelsConfig.ClassifierModel
		if classifierRef == "" {
			classifierRef = c.ModelsConfig.SmallModel
		}
		c.ClassifierClient = createAuxiliaryLLMClientWithResolver(
			c.ModelsConfig,
			classifierRef,
			c.LLMResolver,
			logger.With("component", "classifier-llm"),
			budgetTracker,
			c.MetricsStore,
		)
		// Re-resolve the classifier model's ModelConfig so downstream token
		// caps can be derived from its declared max_output. Best-effort: when
		// resolution fails, caps fall back to the classification floor.
		if c.LLMResolver != nil {
			if aliasCfg, err := c.LLMResolver.ResolveForAlias(classifierRef, ""); err == nil {
				c.ClassifierModelConfig = aliasCfg
				logger.Info("Resolved model alias", "alias", classifierRef, "model", aliasCfg.ModelID)
			}
		}
		if c.ClassifierClient != nil {
			logger.Info("Classifier LLM client initialized", "model", classifierRef)
		} else {
			logger.Info("Classifier will use main LLM client", "reason", "no classifier_model or small_model configured")
		}

		summarizerRef := c.ModelsConfig.SummarizerModel
		if summarizerRef == "" {
			summarizerRef = c.ModelsConfig.SmallModel
		}
		c.SummarizerClient = createAuxiliaryLLMClientWithResolver(
			c.ModelsConfig,
			summarizerRef,
			c.LLMResolver,
			logger.With("component", "summarizer-llm"),
			budgetTracker,
			c.MetricsStore,
		)
		if c.SummarizerClient != nil {
			logger.Info("Summarizer LLM client initialized", "model", summarizerRef)
		} else {
			logger.Info("Summarizer will use main LLM client", "reason", "no summarizer_model or small_model configured")
		}

		// Dedicated transcript summarizer: built ONLY when summarize
		// mode is enabled AND a distinct model ref is configured. Empty
		// summarize_model keeps the chain default (SummarizerClient).
		if cfg.Transcript.SummarizeEnabled && cfg.Transcript.SummarizeModel != "" {
			c.TranscriptSummarizerClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				cfg.Transcript.SummarizeModel,
				c.LLMResolver,
				logger.With("component", "transcript-summarizer-llm"),
				budgetTracker,
				c.MetricsStore,
			)
		}

		// Dedicated extraction model for the json_extract tool. Built ONLY
		// when extract_model names a model; nil leaves json_extract
		// reporting not-configured (no silent chat-model fallback).
		if c.ModelsConfig.ExtractModel != "" {
			c.ExtractClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.ExtractModel,
				c.LLMResolver,
				logger.With("component", "extract-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.ExtractClient != nil {
				logger.Info("Extract LLM client initialized", "model", c.ModelsConfig.ExtractModel)
			} else {
				logger.Warn("Extract model unresolvable; json_extract disabled", "model", c.ModelsConfig.ExtractModel)
			}
		}

		// Dedicated memory model for ambient epistemic extraction +
		// distill summarization. Built ONLY when memory_model names a
		// model; nil leaves those paths on the general chat client
		// (byte-identical to the pre-slot behavior).
		if c.ModelsConfig.MemoryModel != "" {
			c.MemoryModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.MemoryModel,
				c.LLMResolver,
				logger.With("component", "memory-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.MemoryModelClient != nil {
				logger.Info("Memory model LLM client initialized", "model", c.ModelsConfig.MemoryModel)
			} else {
				logger.Warn("Memory model unresolvable; extraction/distill falls back to the general chat client", "model", c.ModelsConfig.MemoryModel)
			}
		}

		// Dedicated planner model for the strategic planner (issue #53
		// direction 4). Built ONLY when planner_model names a model; nil
		// leaves the planner loop on the general chat client (byte-identical
		// to the pre-slot behavior).
		if c.ModelsConfig.PlannerModel != "" {
			c.PlannerModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.PlannerModel,
				c.LLMResolver,
				logger.With("component", "planner-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.PlannerModelClient != nil {
				logger.Info("Planner model LLM client initialized", "model", c.ModelsConfig.PlannerModel)
			} else {
				logger.Warn("Planner model unresolvable; planner falls back to its agent default", "model", c.ModelsConfig.PlannerModel)
			}
		}

		// Fresh-context critic slots (plan-20261101-fresh-context-critic
		// contract C9). Same construction shape as planner_model above: a
		// slot that is empty or does not resolve leaves the client nil, which
		// the wiring site reads as "no dedicated chatter" - never a boot
		// failure. critic_model nil = round 1 uses the planner chatter (C2);
		// hostile_critic_model nil = the hostile pass is SKIPPED (C5), and
		// the same-model skip is a runtime check, not a wiring-level one.
		if c.ModelsConfig.CriticModel != "" {
			c.CriticModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.CriticModel,
				c.LLMResolver,
				logger.With("component", "critic-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.CriticModelClient != nil {
				logger.Info("Critic model LLM client initialized", "model", c.ModelsConfig.CriticModel)
			} else {
				logger.Warn("Critic model unresolvable; critic round 1 falls back to the planner chatter", "model", c.ModelsConfig.CriticModel)
			}
		}
		if c.ModelsConfig.HostileCriticModel != "" {
			c.HostileCriticModelClient = createAuxiliaryLLMClientWithResolver(
				c.ModelsConfig,
				c.ModelsConfig.HostileCriticModel,
				c.LLMResolver,
				logger.With("component", "hostile-critic-model-llm"),
				budgetTracker,
				c.MetricsStore,
			)
			if c.HostileCriticModelClient != nil {
				logger.Info("Hostile critic model LLM client initialized", "model", c.ModelsConfig.HostileCriticModel)
			} else {
				logger.Warn("Hostile critic model unresolvable; hostile second pass is skipped", "model", c.ModelsConfig.HostileCriticModel)
			}
		}
	} else {
		logger.Error("FATAL: No LLM configured - chat will not work",
			"hint", "Check models.json5 configuration and ensure model exists",
		)
		return nil, fmt.Errorf("LLM configuration required but model resolution failed")
	}

	// Create tool registry (builtin tools registered after all dependencies are available)
	c.ToolRegistry = tools.NewRegistry(logger)
	// HI-3 (leaf 03): arm the registry tool-execution timeout from the
	// root [tools] section — tools.default_timeout_secs (default 120) as
	// the registry-wide budget, tools.timeouts as per-name overrides.
	// Unset block resolves to the same defaults, so the wrapper is on by
	// default; default_timeout_secs = 0 disables it (legacy delegate).
	if d := cfg.Tools.DefaultToolTimeout(); d > 0 {
		c.ToolRegistry.SetDefaultToolTimeout(d)
	}
	for name := range cfg.Tools.Timeouts {
		if d, ok := cfg.Tools.ToolTimeout(name); ok {
			c.ToolRegistry.SetToolTimeout(name, d)
		}
	}

	// Initialize skills system. The hot-reload watcher rides the
	// NewComponents msgBus parameter directly (leaf 03's skills/change
	// publishes need the live bus; c.msgBus is only set later in Start-time
	// employee wiring, too late for a boot-time watcher).
	if cfg.Skills.Enabled {
		c.initializeSkillsWithBus(cfg, logger, msgBus)
	}

	// Initialize templates system (shares the skills enabled flag since
	// templates use the same discovery pattern).
	c.initializeTemplates(cfg, logger)

	// Create shadow training manager early (before agent loop) so it can be injected
	if cfg.Shadow.Enabled {
		shadowCfg := convertShadowConfig(cfg.Shadow)
		shadowMgr, err := shadow.NewManager(shadow.ManagerConfig{
			Config:     shadowCfg,
			PrimaryLLM: c.LLMClient,
			Logger:     logger.With("component", "shadow"),
		})
		if err != nil {
			logger.Error("Failed to create shadow manager", "error", err)
		} else {
			c.ShadowManager = shadowMgr
			logger.Info("Shadow training manager initialized",
				"data_dir", shadowCfg.DataDir,
				"teacher_model", shadowCfg.Teacher.Model,
			)

			// Wire Ollama activator for hot-swap. The activator wraps
			// OllamaAdapter.CreateModelWithAdapter (which bakes LoRA weights
			// into a new Ollama model) behind the shadow.OllamaActivator
			// interface so the shadow manager doesn't depend on the
			// concrete adapters package.
			if shadowCfg.Adapters.Enabled && shadowCfg.Adapters.HotSwapEnabled {
				ollamaAdapter := adapters.NewOllamaAdapter(
					shadowCfg.Adapters.OllamaEndpoint, nil,
				)
				shadowMgr.SetOllamaActivator(&shadowOllamaActivator{
					adapter: ollamaAdapter,
				})
				logger.Info("Shadow hot-swap Ollama activator wired",
					"endpoint", shadowCfg.Adapters.OllamaEndpoint,
				)
			}
		}
	}

	// Load the llm-side providers config ONCE, ahead of the pool build:
	// it feeds (a) the loopback-lifecycle set that raises the
	// no-api-key skip to WARN in buildProviderConfigs, (b) the boot
	// alias-reachability audit below, and (c) the runtime-lifecycle
	// scanning further down (former lifecycleCfg load, relocated here).
	llmProvidersCfg, llmProvidersCfgErr := llm.LoadProvidersConfigDefault()
	loopbackLifecycle := map[string]bool{}
	if llmProvidersCfgErr == nil {
		for providerID, provider := range llmProvidersCfg.Providers {
			if provider.Lifecycle != nil && llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
				loopbackLifecycle[providerID] = true
			}
		}
	}

	// Create multi-provider LLM manager if multiple providers configured
	providerCount := len(c.ModelsConfig.Providers)
	if providerCount > 1 {
		providerConfigs := buildProviderConfigs(c.ModelsConfig, logger, loopbackLifecycle)
		if len(providerConfigs) > 1 {
			pmCfg := llm.ProviderManagerConfig{
				Providers: providerConfigs,
				Budget:    budgetTracker,
				Logger:    logger.With("component", "provider-manager"),
			}
			// Inject the OAuth token resolver so that providers with
			// OAuthProvider set can resolve access tokens at chat time.
			if c.TokenStore != nil {
				pmCfg.TokenResolver = c.TokenStore
			}
			pm := llm.NewProviderManager(pmCfg)
			// Quota persistence (quota-reset-resilience): block quota'd
			// credentials across requests, capped by llm.quota_retry.max_wait.
			pm.SetQuotaMaxWait(cfg.LLM.QuotaRetry.MaxWait)
			// Session affinity (session-affinity tree leaf 02): propagate
			// llm.session_affinity onto every OpenAI-compatible chatter
			// (existing and future), mirroring SetQuotaMaxWait wiring.
			pm.SetSessionAffinityConfig(&llm.AffinityConfig{
				Enabled:         cfg.LLM.SessionAffinity.Enabled,
				Header:          cfg.LLM.SessionAffinity.Header,
				AnthropicHeader: cfg.LLM.SessionAffinity.AnthropicHeader,
				IdleRelease:     cfg.LLM.SessionAffinity.IdleRelease,
				TeardownTimeout: cfg.LLM.SessionAffinity.TeardownTimeout,
			})
			// AKV payload client (context-engineering 06-03, C10): the PM
			// propagates [llm.akv] onto every OpenAI-compatible chatter
			// (existing and future), mirroring the affinity propagation.
			pm.SetAKVConfig(llm.AKVConfig{
				Enabled:         cfg.LLM.AKV.Enabled,
				K:               cfg.LLM.AKV.K,
				RepositionStart: cfg.LLM.AKV.RepositionStart,
				RepositionEvery: cfg.LLM.AKV.RepositionEvery,
			})
			// Session-endpoint preference (session-affinity tree leaf 04,
			// master Contract 4): the resolver owns the sticky map; the PM
			// reports successful serves through the single reporting seam.
			// c.LLMResolver is constructed earlier in this function, so the
			// wire is always non-nil here.
			pm.SetStickyEndpointResolver(c.LLMResolver)
			// Serving-tier policy (llm-serving-tiers leaf 01 T5 arm-up,
			// issue #82): map llm.tiers onto llm.TierPolicy and install
			// via SetTierPolicy. Disabled default installs nil - the
			// rotation stays unbounded with zero metadata change.
			applyTierPolicyToProviderManager(pm, cfg)
			c.ProviderManager = pm
			pm.SetSwapDispatchFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
				if cm := c.ContainerManager; cm != nil {
					// First arg is providerID, dropped: the swap dispatch
					// resolution keys on baseURL only (the config id never
					// matches the manager's synthetic registration).
					cm.ObserveSwapDispatch(sessionID, taskID, modelID, baseURL)
				}
			})
			pm.SetSwapCompletionFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
				if cm := c.ContainerManager; cm != nil {
					// Completion twin (same nil-guard, providerID dropped
					// the same way): fires once per request when the
					// transport lane is done producing, so the idle-TTL
					// driver's baseline covers requests outliving the TTL.
					cm.ObserveSwapCompletion(sessionID, taskID, modelID, baseURL)
				}
			})

			// llm-hop-tracing fan-out (bughunt llm-daemon F-1): the boot
			// attach above only reaches the primary OpenAI-compatible
			// client; the manager seam puts the observer on EVERY
			// chatter (Anthropic/Codex included) and on providers added
			// later (OAuth registration, AddProvider). No-op when traces
			// are disabled (otlpTraceSubs nil).
			if c.otlpTraceSubs != nil {
				pm.SetLLMCallObserver(c.otlpTraceSubs.llmCallObserver())
			}

			// Dynamically register OAuth-backed LLM providers that have
			// stored tokens but are not already in the static config.
			c.registerOAuthProviders(pm, logger)

			// Boot alias-reachability audit (2026-10-23 outage fix):
			// every alias member is checked against the ACTUAL pool
			// membership -- the registered ids from buildProviderConfigs
			// plus any dynamically OAuth-registered ones (read back
			// through GetProviderHealth, which covers AddProvider'd
			// entries). The registered map OVERRIDES the static config
			// predicate, so OAuth-only providers count as reachable.
			// Report-only: findings are Info/Warn lines, never fatal.
			if llmProvidersCfgErr == nil && llmProvidersCfg != nil {
				registered := map[string]bool{}
				for _, pc := range providerConfigs {
					registered[pc.ProviderID] = true
				}
				for _, h := range pm.GetProviderHealth() {
					if h != nil && h.ProviderID != "" {
						registered[h.ProviderID] = true
					}
				}
				findings := llm.AuditAliasReachability(llmProvidersCfg, registered)
				llm.LogAliasAudit(logger.With("component", "alias-audit"), findings)
			} else {
				logger.Debug("Skipping boot alias-reachability audit: providers config unavailable",
					"error", llmProvidersCfgErr)
			}

			c.LLMProvider = pm
			logger.Info("Multi-provider LLM manager initialized",
				"providers", len(providerConfigs),
			)
		}
	}
	// Fall back to single client if no provider manager
	if c.LLMProvider == nil && c.LLMClient != nil {
		c.LLMClient.SetSwapDispatchFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
			// llama-swap dispatch feed, SINGLE-provider topology
			// (llama-swap-runtime 03-verification/01): no ProviderManager
			// exists, so the primary client is the only dispatch choke
			// point. DISPATCH-time (not success-only) so the idle-TTL
			// unload driver and the dispatch-fed teardown registry see
			// every attempt even when the proxy 4xx/5xxes. The manager's
			// observer no-ops on non-swap providers. First arg (providerID)
			// dropped: resolution keys on baseURL only.
			if cm := c.ContainerManager; cm != nil {
				cm.ObserveSwapDispatch(sessionID, taskID, modelID, baseURL)
			}
		})
		c.LLMClient.SetSwapCompletionFeed(func(_ string, sessionID, taskID, modelID, baseURL string) {
			// Completion twin, same single-provider topology: fires once
			// per finished request (success OR error) so the idle-TTL
			// driver's baseline covers requests outliving the TTL.
			// First arg (providerID) dropped, same as dispatch.
			if cm := c.ContainerManager; cm != nil {
				cm.ObserveSwapCompletion(sessionID, taskID, modelID, baseURL)
			}
		})
		c.LLMProvider = c.LLMClient
	}

	// (Runtime manager construction moved above the teardown wiring -- the
	// adapter captures the manager pointer at construction.)

	// Reuse the relocated load from above the pool build (audit + loopback
	// set) -- one LoadProvidersConfigDefault per boot, identical semantics.
	lifecycleCfg, lifecycleCfgErr := llmProvidersCfg, llmProvidersCfgErr
	if lifecycleCfgErr != nil {
		logger.Debug("No providers config available for runtime scanning", "error", lifecycleCfgErr)
	} else if ShouldUseLlamaSwap(cfg, c.ModelsConfig, lifecycleCfg) {
		// llama-swap mode (C3): ONE proxy endpoint replaces the per-provider
		// lifecycle loop for every ROUTABLE provider. Generate + atomic
		// write + RegisterConfig of the swap proxy; the in-use set gains
		// the generated model IDs inside registerLlamaSwapRuntime so
		// StartAll spawns the proxy. UNROUTABLE lifecycle providers
		// (spawn_command without a --port token: python sidecars like the
		// prompt-router) fall through to the direct registration loop
		// below — swap mode must not orphan them.
		registerLlamaSwapRuntime(c, cfg, lifecycleCfg, logger)
		registerDirectUnroutableRuntimes(c, lifecycleCfg, logger)
	} else {
		for providerID, provider := range lifecycleCfg.Providers {
			if provider.Lifecycle == nil {
				continue
			}

			// Localhost gate: only register lifecycle configs whose baseURL
			// host is a loopback address. This prevents accidental remote
			// process spawns when a user reuses a provider block for a
			// public endpoint.
			if !llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
				logger.Warn("Skipping runtime config: baseURL is not loopback",
					"provider", providerID,
					"base_url", provider.Options.BaseURL)
				continue
			}

			rtCfg, err := llm.ValidateAndNormalize(*provider.Lifecycle)
			if err != nil {
				// When the provider is configured to auto_start, the user
				// explicitly expects the runtime to come up. A validation
				// failure here will surface downstream as an opaque EOF on
				// the first chat request, so elevate to ERROR and make the
				// log line self-contained: the reader should know exactly
				// which config key to fix without grepping for context.
				msg := "Skipping invalid runtime config"
				modelPath := provider.Lifecycle.ModelPath
				if modelPath == "" && len(provider.Lifecycle.ModelPaths) > 0 {
					for _, p := range provider.Lifecycle.ModelPaths {
						modelPath = p
						break
					}
				}
				fields := []any{
					"provider", providerID,
					"auto_start", provider.Lifecycle.AutoStart,
					"model_path", modelPath,
					"error", err,
				}
				if provider.Lifecycle.AutoStart {
					msg = "Local LLM runtime skipped -- see model_path and error"
					logger.Error(msg, fields...)
				} else {
					logger.Warn(msg, fields...)
				}
				continue
			}

			baseURL := provider.Options.BaseURL
			rtCfg.EndpointKey = llm.ComputeEndpointKey(string(rtCfg.Type), baseURL)
			// Populate the authoritative model-key list from the provider's
			// models map. This lets the in-use gate match against the real
			// "provider/<model-id>" references even when the lifecycle block
			// uses the legacy singular `model_path` (which ValidateAndNormalize
			// mirrors under the synthetic "default" key in ModelPaths).
			if len(provider.Models) > 0 {
				rtCfg.ModelKeys = make([]string, 0, len(provider.Models))
				for modelID := range provider.Models {
					rtCfg.ModelKeys = append(rtCfg.ModelKeys, modelID)
				}
				sort.Strings(rtCfg.ModelKeys)
			}
			if err := c.ContainerManager.RegisterConfig(providerID, rtCfg, baseURL); err != nil {
				logger.Error("Failed to register runtime config", "provider", providerID, "error", err)
			}
		}

		// Compute the in-use model set from agent definitions and slot
		// assignments so Section 2's gate has input before StartAll runs.
		// All four slot fields are populated: model + small_model directly,
		// and classifier_model + summarizer_model (which may themselves be
		// alias names that BuildModelsInUse expands).
		agentRefs := loadAgentModelRefs(cfg, logger)
		slots := llm.ModelSlots{
			Model:           lifecycleCfg.Model,
			SmallModel:      lifecycleCfg.SmallModel,
			ClassifierModel: lifecycleCfg.ClassifierModel,
			SummarizerModel: lifecycleCfg.SummarizerModel,
			ExtractModel:    lifecycleCfg.ExtractModel,
			RefusalModel:    lifecycleCfg.RefusalModel,
			SupervisorModel: lifecycleCfg.SupervisorModel,
			DecisionModel:   lifecycleCfg.DecisionModel,
		}
		inUse := llm.BuildModelsInUse(agentRefs, slots, lifecycleCfg.ModelAliases, lifecycleCfg.DisabledProviders)
		// llama-swap union (llama-swap-runtime 03-verification): when the
		// swap endpoint is registered, its generated model IDs must survive
		// this overwrite — swapModelTargetLocked (the C4 unload/erase
		// target resolution) reads the in-use set under the llama-swap
		// provider prefix, and the plain BuildModelsInUse set keys only
		// directly-registered providers (none in swap mode).
		if cm := c.ContainerManager; cm != nil && cm.HasSwapEndpoint() {
			if inUse == nil {
				inUse = make(map[string]struct{})
			}
			for _, endpointKey := range cm.SwapEndpointKeys() {
				for _, id := range cm.LlamaSwapModelIDs(endpointKey) {
					inUse["llama-swap/"+id] = struct{}{}
				}
			}
		}
		if len(inUse) > 0 {
			c.ContainerManager.SetModelsInUse(inUse)
		}
		// LLM runtime start is intentionally NOT synchronous here.
		// Run() (daemon.go) starts runtimes in a background goroutine so a
		// slow-loading model (~90s llama.cpp warm start observed) cannot
		// delay pidfile/RPC socket readiness. Keep construction cheap:
		// registration + in-use set only.
	}

	// Create learning pipeline
	if cfg.SelfImprove.Enabled {
		lpCfg := selfimprove.DefaultLearningConfig()
		dataDir := cfg.SelfImprove.DataDir
		if dataDir == "" {
			dataDir = filepath.Join(cfg.Daemon.DataDir, "learning")
		}
		c.LearningPipeline = selfimprove.NewLearningPipeline(lpCfg, c.LLMClient, dataDir, logger.With("component", "learning"))
		// C7 gate (harness-eval leaf 08): patterns promote only from
		// judged-pass trajectories. Judgments live beside the eval run
		// records (~/.meept/eval/<id>.judgment.json); unknown or failed
		// judgments drop the pattern (unjudged rows are not lessons).
		c.LearningPipeline.SetJudgmentLoader(newEvalJudgmentLoader())
		if err := c.LearningPipeline.Initialize(context.Background()); err != nil {
			logger.Error("Failed to initialize learning pipeline", "error", err)
			c.LearningPipeline = nil
		} else {
			logger.Info("Learning pipeline initialized", "data_dir", dataDir)
		}

		// Create self-improve controller for full 5-phase cycles
		siDataPath := cfg.SelfImprove.DataDir
		if siDataPath == "" {
			siDataPath = filepath.Join(cfg.Daemon.DataDir, "selfimprove")
		}
		siCfg := selfimprove.DefaultConfig()
		siCfg.Enabled = true
		siCfg.DataPath = siDataPath
		siCfg.MaxIterationsPerCycle = cfg.SelfImprove.MaxIterationsPerCycle
		siCfg.MaxFixesPerCycle = cfg.SelfImprove.MaxFixesPerCycle
		// Map safety config fields from config to runtime SelfImprove config.
		siCfg.Safety.RequireHumanApproval = cfg.SelfImprove.Safety.RequireHumanApproval
		siCfg.Safety.RequireTestsPass = cfg.SelfImprove.Safety.RequireTestsPass
		siCfg.Safety.RequireBuildSuccess = true // sandbox Validate enforces this by default
		siCfg.Safety.ProtectedPatterns = cfg.SelfImprove.Safety.BlockedPaths
		siCfg.Safety.MaxConsecutiveFailures = 5 // use default; circuit breaker is defensive
		siCfg.Safety.MaxFailuresPerIssue = 3    // use default per-issue cap

		// FIX #0056 - Map detection config fields from schema to runtime
		siCfg.Detection.ScanPytest = cfg.SelfImprove.Detection.ScanPytest
		siCfg.Detection.ScanLint = cfg.SelfImprove.Detection.ScanLint
		siCfg.Detection.ScanTypeCheck = cfg.SelfImprove.Detection.ScanTypeCheck
		siCfg.Detection.ScanRuntimeLogs = cfg.SelfImprove.Detection.ScanRuntimeLogs
		siCfg.Detection.LogFile = cfg.SelfImprove.Detection.LogFile
		siCfg.Detection.LogLookbackHours = cfg.SelfImprove.Detection.LogLookbackHours
		siCfg.Detection.PytestArgs = cfg.SelfImprove.Detection.PytestArgs
		siCfg.Detection.MypyArgs = cfg.SelfImprove.Detection.MypyArgs
		siCfg.Detection.RuffArgs = cfg.SelfImprove.Detection.RuffArgs
		siCfg.Detection.CodeErrorPatterns = cfg.SelfImprove.Detection.CodeErrorPatterns
		siCfg.Detection.MaxCodeIssuesPerFile = cfg.SelfImprove.Detection.MaxCodeIssuesPerFile
		siCfg.Detection.DeduplicateTODOs = cfg.SelfImprove.Detection.DeduplicateTODOs

		c.SelfImproveCtrl = selfimprove.NewController(
			siCfg,
			msgBus,
			c.LLMClient,
			"",
			logger.With("component", "selfimprove"),
		)
		if err := c.SelfImproveCtrl.Initialize(context.Background()); err != nil {
			logger.Error("Failed to initialize self-improve controller", "error", err)
			c.SelfImproveCtrl = nil
		} else {
			logger.Info("Self-improve controller initialized", "data_path", siDataPath)
		}

		// Start scheduler if interval is configured
		if cfg.SelfImprove.AutoRunIntervalHours > 0 && c.SelfImproveCtrl != nil {
			interval := time.Duration(cfg.SelfImprove.AutoRunIntervalHours) * time.Hour
			c.SelfImproveSched = selfimprove.NewScheduler(
				c.SelfImproveCtrl,
				interval,
				logger.With("component", "selfimprove.scheduler"),
			)
			// Note: Scheduler.Start() is called in Components.Start(ctx) with proper context
		}
	}

	// Construct skill knowledge stores (WikiSkill raw trace layer + wiki
	// layer, arXiv:2608.27454). Runs regardless of SelfImprove.Enabled: the
	// wiki store is attached to the learning pipeline when one exists and
	// handed to the evolver below when the evolver is enabled. With
	// [skills.wiki] disabled this is a no-op (nil stores, no directories).
	c.TraceStore, c.WikiStore = wireSkillKnowledgeStores(cfg, c.LearningPipeline, logger.With("component", "skill-knowledge"))

	// Create learning capture recorder (LoRA learning pipeline).
	// Gated on both master switch and capture.enabled so operators can keep
	// adapters/training enabled while pausing passive capture.
	if cfg.Learning.Enabled && cfg.Learning.Capture.Enabled {
		ldataDir := cfg.Learning.DataDir
		if ldataDir == "" {
			ldataDir = filepath.Join(cfg.Daemon.DataDir, "learning")
		}
		cap, err := learning.NewCaptureRecorder(ldataDir)
		if err != nil {
			logger.Error("learning capture init failed", "error", err)
		} else {
			cap.Configure(cfg.Learning.Capture.IncludeTools)
			c.LearningCapture = cap
			logger.Info("learning capture initialized",
				"data_dir", ldataDir,
				"include_tools", cfg.Learning.Capture.IncludeTools,
			)
		}
	}

	// Load LoRA adapter registry for domain-routed inference (Phase 6).
	adapterRegistryPath := filepath.Join(cfg.Daemon.DataDir, "adapter_registry.json")
	if cfg.Learning.AdaptersDir != "" {
		adapterRegistryPath = filepath.Join(filepath.Dir(cfg.Learning.AdaptersDir), "adapter_registry.json")
	}
	adapterRegistry, err := llm.LoadAdapterRegistry(adapterRegistryPath)
	if err != nil {
		logger.Warn("failed to load adapter registry", "error", err, "path", adapterRegistryPath)
	} else if len(adapterRegistry.Adapters) > 0 {
		lfmLoader := llm.NewLFMLoader(cfg.Learning.Training.DefaultModel, "", logger.With("component", "lfm_loader"))
		if err := lfmLoader.LoadAllAdapters(adapterRegistry); err != nil {
			logger.Warn("failed to load adapters", "error", err)
		} else {
			c.AdapterRouter = llm.NewAdapterRouterFromLoader(lfmLoader)
			logger.Info("lora adapters loaded",
				"count", len(lfmLoader.Adapters),
				"fallback", lfmLoader.Fallback != nil,
			)
		}
	}

	// Create skill usage tracker and writer (closed-loop skill evolution).
	// Gated on cfg.Skills.Enabled (not cfg.SelfImprove.Enabled) so skill
	// tracking works even when self-improve is off.
	if cfg.Skills.Enabled {
		skillsDBPath := filepath.Join(cfg.Daemon.DataDir, "skills.db")
		tracker, err := lifecycle.NewUsageTracker(skillsDBPath, logger.With("component", "skill-usage"))
		if err != nil {
			logger.Error("Failed to create skill usage tracker", "error", err)
		} else {
			c.SkillUsageTracker = tracker
			logger.Info("Skill usage tracker initialized", "db", skillsDBPath)
		}

		skillsDir := filepath.Join(cfg.Daemon.DataDir, "skills")
		c.SkillWriter = lifecycle.NewWriter(skillsDir, logger.With("component", "skill-writer"))
		c.SkillVersioner = lifecycle.NewVersioner(skillsDir, logger.With("component", "skill-versioner"))
		if c.SkillVersioner != nil {
			c.SkillWriter.SetVersioner(c.SkillVersioner)
		}
		logger.Info("Skill writer + versioner initialized", "dir", skillsDir)
	}

	// Create result cache if enabled in config
	if cfg.Agent.Cache.Enabled {
		cacheConfig := agent.DefaultCacheConfig()

		// Override with config values if specified
		if cfg.Agent.Cache.MaxEntries > 0 {
			cacheConfig.MaxEntries = cfg.Agent.Cache.MaxEntries
		}
		if cfg.Agent.Cache.DefaultTTLSeconds > 0 {
			cacheConfig.DefaultTTL = time.Duration(cfg.Agent.Cache.DefaultTTLSeconds) * time.Second
		}
		if cfg.Agent.Cache.CleanupFreqSeconds > 0 {
			cacheConfig.CleanupFreq = time.Duration(cfg.Agent.Cache.CleanupFreqSeconds) * time.Second
		}
		if len(cfg.Agent.Cache.EnabledTools) > 0 {
			cacheConfig.EnabledTools = cfg.Agent.Cache.EnabledTools
		}

		c.ResultCache = agent.NewResultCache(cacheConfig, logger.With("component", "cache"))
		logger.Info("Result cache enabled", "max_entries", cacheConfig.MaxEntries)
	} else {
		logger.Info("Result cache disabled")
	}

	// Create agent validation components
	c.Watchdog = agent.NewWatchdog(cfg.Agent.Watchdog, logger.With("component", "watchdog"))
	logger.Info("Watchdog initialized",
		"enabled", cfg.Agent.Watchdog.Enabled,
		"timeout_min", cfg.Agent.Watchdog.TimeoutMinutes,
		"heartbeat_interval", cfg.Agent.Watchdog.HeartbeatIntervalSec,
	)

	c.HallucinationDetector = agent.NewHallucinationDetector(
		agent.DefaultHallucinationConfig(),
		logger.With("component", "hallucination-detector"),
	)
	logger.Info("Hallucination detector initialized")

	c.ArtifactManager = agent.NewArtifactManager(logger.With("component", "artifact-manager"))
	// Project root is set per-session when a project is bound, not from the
	// daemon's own CWD (which is wherever the daemon binary was launched).
	logger.Info("Artifact manager initialized")

	// Create TT-SR stream rule manager and load rules from all skills directories
	c.TTSRManager = agent.NewTTSRManager(logger)
	ttsrDirs := ttsrSkillsDirs()
	if err := c.TTSRManager.LoadRulesFromDirs(ttsrDirs); err != nil {
		logger.Warn("Failed to load TT-SR rules", "error", err)
	}

	// Create agent loop
	agentOpts := []agent.LoopOption{
		agent.WithMessageBus(msgBus),
		agent.WithLoopLogger(logger),
		// D11 slot priority (tree 04 leaf 03): the daemon loop is the
		// user-facing chat loop -- its llm.Chat turns acquire model
		// slots on the interactive lane when concurrency is capped.
		// Per-session clones inherit the flag via ConfigSnapshot.
		agent.WithInteractiveTurns(true),
		// Repeat-error breaker budget (agent.guards.repeat_error_limit):
		// the config is the source of truth; the option threads the
		// loaded value into the loop (<=0 raw values fall back to the
		// default 3 at the breaker). Per-session clones inherit it via
		// ConfigSnapshot; the registry path carries it through
		// RegistryConfig.Guards.
		agent.WithRepeatErrorBudget(cfg.Agent.Guards.RepeatErrorLimit),
	}

	// Quota episode tracker (quota-reset-resilience): shared singleton that
	// tracks provider quota episodes, fires 12h/20h/24h escalation events on
	// its background reaper, and drives the agent state machine
	// running -> quota_wait -> blocked -> idle. Shared with per-session
	// clones via AgentLoop.ConfigSnapshot and the agent registry below.
	quotaTracker := agent.NewQuotaEpisodeTracker(logger.With("component", "quota-tracker"))
	agentOpts = append(agentOpts, agent.WithQuotaTracker(quotaTracker))
	// Use provider manager if available, otherwise use client directly
	if c.LLMProvider != nil {
		agentOpts = append(agentOpts, agent.WithLLMChatter(c.LLMProvider))
	} else if c.LLMClient != nil {
		agentOpts = append(agentOpts, agent.WithLLMClient(c.LLMClient))
	}
	// Model resolver (decision-compaction lane + alias resolution): the
	// template loop's ContextFirewall derives its DecisionClient from
	// loop.resolver AT CONSTRUCTION -- without the resolver the client is
	// never Available() and selectSummarizerForCompressor always passes
	// the legacy summarizer through, silently killing the
	// compaction.decision_enabled lane for every clone too.
	if c.LLMResolver != nil {
		agentOpts = append(agentOpts, agent.WithResolver(c.LLMResolver))
	}
	// Compaction config must reach the loop BEFORE NewAgentLoop bakes the
	// ContextFirewall (the firewall's summarizer selection is
	// construction-time; the later SetCompactionConfig call only updates
	// the loop config, not the already-built firewall).
	agentOpts = append(agentOpts, agent.WithCompactionConfig(cfg.Compaction))
	// Append-only turn prompt (20261202-context-engineering C3): plain
	// config copy via WithAgentConfig merge — per-session clones inherit
	// it through WithAgentConfig in ConfigSnapshot.
	agentOpts = append(agentOpts, agent.WithAppendOnlyPromptConfig(cfg.Agent.AppendOnlyPrompt))
	// Scored membership selection (20261202-context-engineering C8,
	// leaves 05-01+05-02): construction-time wiring; the
	// SetSelectionConfig call below catches post-construction config
	// reloads.
	agentOpts = append(agentOpts, agent.WithSelectionConfig(cfg.Agent.Selection))
	// Tool digest-at-entry (20261202-context-engineering leaf 03-03):
	// construction-time wiring; the SetToolDigestConfig call below catches
	// post-construction config reloads.
	agentOpts = append(agentOpts, agent.WithToolDigestConfig(cfg.Agent.ToolDigest))
	// Break-even observation masking (20261202-context-engineering C4,
	// leaf 03-02): construction-time wiring; the SetPromptMaskingConfig
	// call below catches post-construction config reloads.
	agentOpts = append(agentOpts, agent.WithPromptMaskingConfig(cfg.Agent.PromptMasking))
	if c.SecurityChecker != nil {
		agentOpts = append(agentOpts, agent.WithSecurityChecker(c.SecurityChecker))
	}
	if c.SecurityOrchestrator != nil {
		agentOpts = append(agentOpts, agent.WithSecurityOrchestrator(c.SecurityOrchestrator))
		logger.Info("Agent loop configured with security orchestrator")
	}
	if c.ToolRegistry != nil {
		agentOpts = append(agentOpts, agent.WithToolRegistry(c.ToolRegistry))
	}
	if c.ShadowManager != nil {
		agentOpts = append(agentOpts, agent.WithShadowManager(c.ShadowManager))
		logger.Info("Agent loop configured with shadow training")
	}
	// Wire learning pipeline for pattern extraction
	if c.LearningPipeline != nil {
		lpAdapter := &learningPipelineAdapter{pipeline: c.LearningPipeline}
		agentOpts = append(agentOpts, agent.WithLearningPipeline(lpAdapter))
		logger.Info("Agent loop configured with learning pipeline")
	}
	// Wire LoRA learning capture recorder
	if c.LearningCapture != nil {
		agentOpts = append(agentOpts, agent.WithLearningCapture(c.LearningCapture))
		logger.Info("agent loop configured with learning capture")
	}
	// Wire LoRA adapter router for domain-routed inference
	if c.AdapterRouter != nil {
		agentOpts = append(agentOpts, agent.WithAdapterRouter(c.AdapterRouter))
		logger.Info("agent loop configured with adapter router")
	}
	// Wire skill usage tracker for closed-loop skill evolution
	if c.SkillUsageTracker != nil {
		utAdapter := &skillUsageTrackerAdapter{tracker: c.SkillUsageTracker}
		agentOpts = append(agentOpts, agent.WithUsageTracker(utAdapter))
		logger.Info("Agent loop configured with skill usage tracker")
	}
	// Wire turn-level trace persistence (WikiSkill raw layer): every
	// learning-eligible turn -- success AND failure -- records an immutable
	// trace through the shared store. Opt-in with [skills.wiki]; nil store
	// (wiki disabled) keeps the loop unwired.
	if c.TraceStore != nil {
		ts := c.TraceStore
		agentOpts = append(agentOpts, agent.WithTraceWriter(
			agent.NewTraceStoreWriter(func(p agent.TraceRecordPayload) (string, error) {
				return traceStorePersist(ts, p)
			}),
		))
		logger.Info("Agent loop configured with trace writer")
	}
	// Wire result cache
	if c.ResultCache != nil {
		agentOpts = append(agentOpts, agent.WithResultCache(c.ResultCache))
		logger.Info("Agent loop configured with result cache")
	}
	// Wire progress tracking
	if cfg.Agent.ProgressEnabled {
		agentOpts = append(agentOpts, agent.WithProgressEnabled(true))
		logger.Info("Agent loop configured with progress tracking")
	}
	// Wire watchdog for stuck/timeout monitoring
	if c.Watchdog != nil {
		agentOpts = append(agentOpts, agent.WithWatchdog(c.Watchdog))
		logger.Info("Agent loop configured with watchdog")
	}
	// Wire hallucination detection
	if c.HallucinationDetector != nil {
		agentOpts = append(agentOpts, agent.WithHallucinationDetector(c.HallucinationDetector))
		logger.Info("Agent loop configured with hallucination detection")
	}
	// Wire artifact manager for CLAUDE.md context injection
	if c.ArtifactManager != nil {
		agentOpts = append(agentOpts, agent.WithArtifactManager(c.ArtifactManager))
		logger.Info("Agent loop configured with artifact manager")
	}
	// Wire TT-SR stream rule enforcement
	if c.TTSRManager != nil {
		agentOpts = append(agentOpts, agent.WithTTSRManager(c.TTSRManager))
		logger.Info("Agent loop configured with TT-SR stream rule enforcement",
			"rules", len(c.TTSRManager.Rules()),
		)
	}
	// Wire immediate self-reflection (Turbo Thread E)
	// Leaf 03 (voice-comms-fixes): reflection used to receive c.LLMClient —
	// the main chat client resolved from c.ModelsConfig, whose ${VAR}
	// expansion is process-env-only (internal/config ExpandEnvVars). Under a
	// launchd-spawned daemon the cloud key in models.json5 expanded to
	// empty, so every per-turn reflection call hit the default cloud model
	// unauthenticated and logged "reflection failed: HTTP 401 ... Token not
	// provided" once per turn. The auxiliary clients are resolver-built
	// (env-script expansion + noAuth local runtimes); prefer them.
	if rcClassifier := reflectionClassifierClient(c); cfg.ReflectionCollector.Enabled && rcClassifier != nil {
		reflectionLoader := agent.NewDaemonPlannerTemplateLoader("config/prompts")
		reflectionCollector := agent.NewReflectionCollector(
			cfg.ReflectionCollector,
			rcClassifier,
			"", // classifierModel -- empty = use Client's configured model
			reflectionLoader,
			".meept/improvements.md",
			logger.With("component", "reflection-collector"),
		)
		agentOpts = append(agentOpts, agent.WithReflectionCollector(reflectionCollector))
		c.ReflectionCollector = reflectionCollector
		logger.Info("Agent loop configured with reflection collector",
			"inactivity_minutes", cfg.ReflectionCollector.InactivityMinutes,
			"timer_interval_minutes", cfg.ReflectionCollector.TimerIntervalMinutes,
		)
	}
	// Always set an agent ID for security checks - use "default" when multi-agent is disabled
	agentOpts = append(agentOpts, agent.WithAgentID("default"))

	// Wire typed event system and hooks
	hookRegistry := agent.NewHookRegistry(logger.With("component", "hook-registry"))
	emitter := agent.NewEventEmitter("default", msgBus, logger.With("component", "event-emitter"))

	// Register security hooks if security orchestrator is available
	if c.SecurityOrchestrator != nil {
		if beforeTC := agent.NewSecurityBeforeToolCall(c.SecurityOrchestrator, logger.With("hook", "security-before-tool")); beforeTC != nil {
			hookRegistry.RegisterBeforeToolCall("security-before-tool", agent.HookPriorityCritical, beforeTC)
			logger.Info("Registered security BeforeToolCall hook with comprehensive logging")
		}
		if transformCtx := agent.NewSecurityTransformContext(c.SecurityOrchestrator, logger.With("hook", "security-transform")); transformCtx != nil {
			hookRegistry.RegisterTransformContext("security-transform", agent.HookPriorityCritical, transformCtx)
			logger.Info("Registered security TransformContext hook with comprehensive logging")
		}
	}

	// Register the inter-agent taint hook (agent-boundary-hardening leaf 02,
	// contract C5-A): gated on [security.taint] enabled, HookPriorityCritical
	// peer registered directly AFTER security-before-tool (equal-priority
	// peers keep insertion order). Typed-nil guards at every seam: a nil
	// hook (constructor refuses a nil tracker) skips registration, never
	// panics. Disabled config = absent, byte-identical daemon behavior.
	c.TaintTracker = newTaintTrackerIfEnabled(cfg, logger)
	if c.Security.Taint.Enabled && c.TaintTracker != nil {
		taintHook := agent.NewTaintBeforeToolCall(c.TaintTracker, logger.With("hook", "inter-agent-taint"), buildTaintHookConfig(&c.Security))
		if taintHook != nil {
			hookRegistry.RegisterBeforeToolCall("inter-agent-taint", agent.HookPriorityCritical, taintHook)
			logger.Info("Registered inter-agent taint BeforeToolCall hook",
				"mode", c.Security.AgentHandoffMode,
			)
		}
	}

	// Register secret obfuscation hook to protect secrets from LLM exposure.
	secretObfuscator := intsecurity.NewSecretObfuscator()
	// Resolve through config so MEEPT_HOME applies (isolated rigs never read
	// the operator's ~/.meept/secrets.json5).
	secretsPath := config.MeeptPath("secrets.json5")
	if err := secretObfuscator.LoadFromConfig(secretsPath); err != nil {
		logger.Warn("failed to load secrets config", "path", secretsPath, "error", err)
	}
	if secretHook := agent.NewSecretObfuscationHook(secretObfuscator, logger.With("hook", "secret-obfuscation")); secretHook != nil {
		hookRegistry.RegisterTransformContext("secret-obfuscation", agent.HookPriorityCritical, secretHook)
		logger.Info("Registered secret obfuscation hook")
	}

	// PII unmasking proxy restore lane ([security.pii], pii leaf 02).
	// Opt-in default-off: no config, no store, no registration -
	// byte-identical daemon behavior. When enabled: a durable session-
	// scoped swap store under MEEPT_HOME/pii_swap backs the Swapper, the
	// restore hook rides the loop's ScanOutput choke point (output side),
	// and the pii-restore TransformContext registration sits immediately
	// AFTER secret-obfuscation (C5-B order, pinned by
	// internal/agent/pii_hook_order_test.go). Typed-nil guards at both
	// seams: a failed store open or a nil hook skips registration, never
	// panics.
	c.AgentLoopPiiCfg = cfg.Security.Pii
	if cfg.Security.Pii.Enabled {
		swapStore, err := pii.NewSwapStore(config.MeeptPath("pii_swap"))
		if err != nil {
			logger.Warn("pii swap store unavailable; pii restore lane disabled",
				"error", err,
			)
		} else {
			c.PiiSwapStore = swapStore
			// Restore window (research D4): 0 = session lifetime. The
			// window is stamped per row at Put time and enforced in the
			// store's Resolve paths.
			swapStore.SetRestoreWindow(cfg.Security.Pii.RestoreWindow)
			detectorCfg := pii.Config{Enabled: true, Classes: cfg.Security.Pii.Classes}
			swapper := pii.NewSwapperWithDetector(swapStore, pii.NewDetector(detectorCfg))
			restoreHook := agent.NewPiiRestoreHook(swapper, secretObfuscator, cfg.Security.Pii, logger.With("hook", "pii-restore"))
			if restoreHook != nil {
				// C5-B: registered directly after secret-obfuscation
				// (equal HookPriorityCritical peers keep insertion order).
				hookRegistry.RegisterTransformContext("pii-restore", agent.HookPriorityCritical, restoreHook)
				logger.Info("Registered pii restore hook",
					"classes", len(cfg.Security.Pii.Classes),
					"secret_restore", cfg.Security.Pii.SecretRestore,
				)
			}
			// C19: remember the hook so the agent registry construction
			// below can thread it into every registry-built loop.
			c.PiiRestoreHook = restoreHook
			agentOpts = append(agentOpts, func(l *agent.AgentLoop) {
				l.SetPiiRestoreHook(restoreHook)
			})
		}
	}

	// Decision-model irreversibility gate (decision-model leaf 03): deny
	// destructive tool calls when the decision model's confidence is below
	// decision_escalation_threshold; the loop converts the deny into the
	// phase-1 confirmation shape. High priority (after security-critical,
	// before normal hooks). Nil (feature off / no resolver) = not registered.
	if decisionGate != nil {
		hookRegistry.RegisterBeforeToolCall("decision-gate", agent.HookPriorityHigh, decisionGate)
		logger.Info("Registered decision gate BeforeToolCall hook")
		if gateCap != nil {
			// CHOKEPOINT 1 (jev-command-gate leaf 02, Contract C4):
			// decision-gate deny -> human resolves. Nil-tolerant capture;
			// wiring it never changes the deny/confirm flow.
			decisionGate.SetGateCapture(gateCap)
		}
	}

	// JeV graded command-safety score gate (issue #87): registered as the
	// decision-gate's BeforeToolCallHook peer at the same High priority
	// (equal-priority peers keep insertion order, so it runs AFTER
	// decision-gate and after the security-critical hooks). A nil field is
	// the ONLY registration source: disabled default = no registration =
	// zero behavior (04-jev-gate-wiring.md pins this).
	if c.JevScoreGate != nil {
		hookRegistry.RegisterBeforeToolCall("jev-score-gate", agent.HookPriorityHigh, c.JevScoreGate)
		logger.Info("Registered jev score gate BeforeToolCall hook")
	}

	agentOpts = append(agentOpts, agent.WithEventEmitter(emitter), agent.WithHookRegistry(hookRegistry))
	c.AgentEventEmitter = emitter

	// Note: memvid and taskStore are wired AFTER their initialization below
	// workingDir is empty at init; set per-session when a project is bound.
	// Wire SKILL.state mode (WikiSkill state layer, arXiv:2608.26263).
	// Opt-in: no-op unless [skills.state] is enabled. The runtime is built
	// inside a LoopOption closure because it needs the loop's chatter and
	// tool-execution seam, which exist only once NewAgentLoop applies the
	// options gathered here (the loop does not exist before that call --
	// this is the ~:1076 options block, deliberately placed at its tail).
	// The WithSkillStateRuntime option then stores it mutex-guarded on the
	// loop, and ConfigSnapshot propagates it to per-session clones.
	if cfg.Skills.State.Enabled {
		agentOpts = append(agentOpts, func(l *agent.AgentLoop) {
			stateRuntime := agent.NewSkillStateRuntime(
				l,
				agent.SkillStateConfig{
					MaxStateChars: cfg.Skills.State.MaxStateChars,
					MaxIterations: 0, // 0 = runtime default (25)
				},
				logger.With("component", "skill-state"),
			).WithToolRunner(l.ExecuteSkillToolCalls)
			// State-run traces: adapt the shared TraceStore through the
			// exported payload seam (traceRecordMirror is unexported).
			if c.TraceStore != nil {
				ts := c.TraceStore
				stateRuntime = stateRuntime.WithStateTraceWriter(
					agent.NewTraceStoreWriter(func(p agent.TraceRecordPayload) (string, error) {
						return traceStorePersist(ts, p)
					}),
				)
			}
			c.SkillStateRuntime = stateRuntime
			if c.PiiRestoreHook != nil {
				stateRuntime.SetPiiMaskHook(c.PiiRestoreHook)
			}
			agent.WithSkillStateRuntime(stateRuntime)(l)
			logger.Info("Agent loop configured with skill state runtime",
				"max_state_chars", cfg.Skills.State.MaxStateChars,
				"trace_writer", c.TraceStore != nil,
			)
		})
	}
	c.AgentLoop = agent.NewAgentLoop("daemon", "", agentOpts...)
	// Loop-carried group resolution (agent-groups leaf 04 T1, wiring
	// remediation GRP-2): the template loop executes plain chat turns, so it
	// must carry the SAME group policy record the registry lane stamps at
	// createLoop (registry.go:783-790) — under security.groups.default_managed
	// a nil record skipped the executor's call-time gate entirely, making the
	// template lane a bypass the leaf's security posture claims to close.
	// Managed=false records are stamped too (the gate reads Managed and skips
	// explicitly), and an empty-table resolver is the no-op legacy posture
	// (D7), mirroring the registry lane. Session clones inherit the record via
	// ConfigSnapshot; the executor is re-pointed by SetGroupResolution.
	if groupsResolver != nil {
		res := groupsResolver.ResolveForAgent("daemon", nil, nil)
		c.AgentLoop.SetGroupResolution(&res)
		logger.Info("groups resolution wired to daemon template loop",
			"managed", res.Managed,
			"allowed_tools", len(res.AllowedTools),
		)
	}
	// Memory-scope multiuser bit (leaf 03-agent-recall-wiring, Flag 3):
	// the daemon-wide multiuser.enabled flag ORs into the scope resolution
	// so an identity gap under enabled multiuser fails closed.
	c.AgentLoop.SetMultiUserScopeEnabled(cfg.MultiUser.Enabled)
	// Wire the global refusal-fallback default (refusal-fallback tree 02+03):
	// the loop package cannot import internal/config, so the models.json5
	// refusal_model slot is mirrored onto the loop here. Per-agent spec
	// RefusalModel outranks it (loop-side precedence); both empty = off.
	if c.ModelsConfig != nil && c.ModelsConfig.RefusalModel != "" {
		c.AgentLoop.SetGlobalRefusalModel(c.ModelsConfig.RefusalModel)
		logger.Info("Global refusal fallback configured", "ref", c.ModelsConfig.RefusalModel)
	}
	// Wire the global supervisor judge default (refusal-supervisor branch
	// 03 leaf 01, A1/D2): the loop package cannot import internal/config,
	// so the models.json5 supervisor_model slot is mirrored onto the loop
	// here. Per-agent spec supervisor_model outranks it
	// (supervisorRefForSpec); empty slot = the classifier lane serves.
	if c.ModelsConfig != nil && c.ModelsConfig.SupervisorModel != "" {
		c.AgentLoop.SetGlobalSupervisorModel(c.ModelsConfig.SupervisorModel)
		logger.Info("global supervisor model configured", "ref", c.ModelsConfig.SupervisorModel)
	}
	// Wire the refusal-supervisor judge lane (refusal-supervisor daemon
	// wiring leaf, gh #231 — mirrors the SetGlobalRefusalModel /
	// SetGlobalSupervisorModel twins above): the loop package cannot
	// import internal/config, so the loaded meept.json5
	// [refusal_supervisor] block is mirrored onto the template loop here.
	// Per-session clones inherit it via ConfigSnapshot (the snapshot
	// closure beside WithGlobalSupervisorModel); registry-built
	// specialists inherit it via RegistryConfig.RefusalSupervisor fed
	// below (the GlobalSupervisorModel mirror site). Flag-off contract:
	// a disabled/absent block arms the SLOT with a non-nil disabled
	// config — the lane's !cfg.Enabled guard keeps flag-off
	// byte-identical — while an UNTIMED-nil slot (never wired) is the
	// historical OFF shape. Wiring runs UNCONDITIONALLY so a live rig
	// flipping the flag gets the judge lane; the config zero value is
	// itself the disabled posture (C-RS1).
	c.AgentLoop.SetRefusalSupervisorConfig(cfg.RefusalSupervisor)
	if cfg.RefusalSupervisor.Enabled {
		logger.Info("refusal supervisor judge lane configured",
			"model", cfg.RefusalSupervisor.Model,
			"actions", strings.Join(cfg.RefusalSupervisor.ResolvedActions(), ","),
		)
	}
	// Wire the user-authored persona (SOUL.md). Startup policy:
	//   - missing file  → seed the shipped default, proceed
	//   - invalid file  → refuse component creation (daemon start fails)
	// Runtime policy lives in SoulProvider: invalid edits keep the last
	// accepted copy and log; the watcher follows the components ctx so
	// daemon shutdown also stops the watcher.
	soulPath := agent.SoulPath()
	seeded, err := agent.SeedSoulIfMissing(soulPath)
	if err != nil {
		return nil, fmt.Errorf("soul seed: %w", err)
	}
	if seeded {
		logger.Info("soul.md seeded with shipped default", "path", soulPath)
	}
	soul, err := agent.NewSoulProvider(soulPath, logger.With("component", "soul"))
	if err != nil {
		return nil, fmt.Errorf("%w (fix or delete %s to restore the shipped default)", err, soulPath)
	}
	c.Soul = soul
	c.AgentLoop.SetSoulProvider(soul)
	// Context firewall / schema-mode / compaction wiring continues below.
	// Wire context firewall settings from LLM config
	c.AgentLoop.SetContextFirewallConfig(cfg.LLM.ContextFirewall)
	// Wire the context assembler's TierBudgetProvider adapter (leaf 03
	// T6): constructs branch-B store handles AFTER the memory manager and
	// registers them on the loop. Opt-in: agent.context_assembler.enabled
	// (default false) leaves the loop untouched.
	WireContextAssembler(c, cfg)
	// Wire tool-schema mode (leaf 02): [agent.tools].schema_mode resolves
	// per-model > provider > global, indexed default-on; also applies on
	// later registry attach via applySchemaModeWithLock.
	c.AgentLoop.SetSchemaModeConfig(cfg.Agent.Tools)
	applyGBNFConstrainedFromConfig(cfg.Agent.Tools)
	c.AgentLoop.SetCompactionConfig(cfg.Compaction)
	c.AgentLoop.SetToolDigestConfig(cfg.Agent.ToolDigest)
	// Digest-at-entry + spill recall (20261202-context-engineering leaf
	// 03-03): [agent.tool_digest] config plus a SpillService handle for
	// the loop — the ONE shared daemon instance (issue #238, hoisted at
	// the top of NewComponents), shared with the registry loops and the
	// shell tool's spill writer. Opt-in; flag-off leaves the legacy
	// truncation path untouched.
	c.AgentLoop.SetToolDigestService(spillSvc)
	// Append-only turn prompt (20261202-context-engineering C3): same
	// wiring shape as SetCompactionConfig (idempotent merge; the
	// WithAppendOnlyPromptConfig option above already carried it at
	// construction — this catches post-construction config reloads).
	c.AgentLoop.SetAppendOnlyPromptConfig(cfg.Agent.AppendOnlyPrompt)
	// Scored membership selection (20261202-context-engineering C8):
	// same wiring shape — the WithSelectionConfig option above already
	// carried it at construction; this catches post-construction config
	// reloads. Opt-in; flag-off keeps GetWindowedMessages byte-identical.
	c.AgentLoop.SetSelectionConfig(cfg.Agent.Selection)
	// Break-even observation masking (20261202-context-engineering C4,
	// leaf 03-02): same wiring shape — the WithPromptMaskingConfig option
	// above already carried it at construction; this catches
	// post-construction config reloads. Opt-in; flag-off keeps the pass
	// inert (Decide is never called).
	c.AgentLoop.SetPromptMaskingConfig(cfg.Agent.PromptMasking)

	// Wire shadow hot-swap callback so that successful adapter activations
	// propagate the baked model ref into the agent loop's modelOverride.
	// The callback receives the bare baked name (e.g. "qwen2.5:7b-shadow-")
	// and we prepend the Ollama provider prefix here, since the daemon
	// knows which provider Ollama is registered under.
	if c.ShadowManager != nil && cfg.Shadow.Enabled && cfg.Shadow.Adapters.HotSwapEnabled {
		agentLoop := c.AgentLoop
		c.ShadowManager.SetHotSwapCallback(func(bakedName string) {
			bakedRef := shadowOllamaProviderID + "/" + bakedName
			agentLoop.SetPersistentModelOverride(bakedRef)
			logger.Info("shadow hot-swap activated",
				"baked_ref", bakedRef,
			)
		})
		logger.Info("Shadow hot-swap callback wired to agent loop")
	}

	// Note: RepoMap generator wiring to AgentLoop is deferred to after
	// RepoMapGen creation (see below). The scheduler is also wired there.

	// Wire notification event emitter for desktop notifications
	// Default rate limit: 60 notifications per minute. Will be overridden
	// if the config specifies a different MaxPerMinute value.
	notificationEmitter := NewEventEmitter(100, 60, logger.With("component", "notification-emitter"))

	// Apply rate limit from config if specified
	if cfg.Notifications.MaxPerMinute > 0 {
		notificationEmitter.SetRateLimit(cfg.Notifications.MaxPerMinute)
	}

	// Apply Do Not Disturb mode from config
	if cfg.Notifications.DoNotDisturb {
		notificationEmitter.SetDoNotDisturb(true)
	}

	c.NotificationEmitter = notificationEmitter
	c.AgentLoop.SetNotificationPublisher(&notificationAdapter{emitter: c.NotificationEmitter})

	// Wire push notification service (bot-to-user push over bus + channels).
	// The ChannelRegistry routes push messages to registered delivery
	// channels (HTTP WebSocket, TUI, Telegram, CLI). The HTTPPushChannel
	// uses the EventEmitter as its notifier bridge.
	pushRegistry := services.NewChannelRegistry(logger.With("component", "push-channels"))
	c.PushChannels = pushRegistry
	if c.NotificationEmitter != nil {
		httpCh, err := services.NewHTTPPushChannel(
			pushNotifierAdapter{emitter: c.NotificationEmitter},
			logger.With("component", "push-channel-http"),
		)
		if err != nil {
			logger.Warn("failed to create HTTP push channel", "error", err)
		} else {
			pushRegistry.Register(httpCh)
		}
	}
	c.PushService = services.NewPushServiceWithChannels(msgBus, pushRegistry,
		logger.With("component", "push-service"))

	// Slack approval channel (hitl-notifications leaf 01): registers on the
	// push registry ONLY when [comm.slack] enabled=true (default-off
	// invariant, pinned by slack_wiring_test.go). The interactions handler
	// rides on Components so the HTTP server build site (daemon.go) can
	// wire it via http.WithSlackInteractions; the notifier fan-in and the
	// resolver connection happen after the ACP manager exists below.
	if slackCh, slackHandler := wireSlackChannel(cfg, logger); slackCh != nil {
		pushRegistry.Register(slackCh)
		c.SlackChannel = slackCh
		c.SlackInteractions = slackHandler
		logger.Info("slack approval channel enabled",
			"channel", "push-channel-slack",
			"allowed_users", len(c.SlackInteractions.Config().AllowedUserIDs),
		)
	}
	// Quota notifier (quota-reset-resilience): subscribes to agent.quota_wait
	// and auto-starts its event pump -- no explicit Start call needed. Nil
	// push service is guarded internally (events still consumed, delivery
	// skipped), so this is safe even before channels register.
	c.QuotaNotifier = services.NewQuotaNotifier(msgBus, c.PushService,
		logger.With("component", "quota-notifier"))

	// Wire BotContext for bot-to-user push notifications (Task 8, dormant wiring closure)
	// BotContextImpl implements bot.BotContext interface, exposing PushNotification
	c.BotContext = services.NewBotContext(c.PushService,
		logger.With("component", "bot-context"))

	// Proactive notification bot stack (automation plan 2026-06-21
	// Plans 1.x/3.x; deadcode wave-2 WIRE). Gated on
	// [notifications].enabled (default false — additive opt-in like
	// [intake]): disabled means zero new surfaces and the existing
	// HTTP+Slack push channels above stay byte-identical. Enabled adds
	// NotificationBot + CostTracker + prefs + push history + the
	// Telegram push channel ALONGSIDE the existing registrations.
	wireNotificationBot(c)

	// Configurable MCP security-alert channel (issues #166/#167). Wired
	// unconditionally and independent of [notifications].enabled so the
	// MCP gate seam exists whenever security_channel is set; default ""
	// is a no-op and keeps boot byte-identical.
	wireSecurityNotifier(c, msgBus)

	// Start progress synthesizer for tiered agent activity summaries.
	// Subscribes to all agent events via wildcard and republishes condensed
	// SynthesizedProgressEvent messages on the "agent.progress.synthesized" topic.
	progressSynthesizer := agent.NewProgressSynthesizer(msgBus, c.LLMClient, logger.With("component", "progress-synthesizer"))
	progressSub := msgBus.Subscribe("progress-synthesizer", "agent.event.*")
	go func() {
		for {
			select {
			case <-c.ctx.Done():
				msgBus.Unsubscribe(progressSub)
				return
			case msg, ok := <-progressSub.Channel:
				if !ok {
					return
				}
				var event agent.AgentEvent
				if err := json.Unmarshal(msg.Payload, &event); err != nil {
					continue
				}
				synthesized := progressSynthesizer.Synthesize(event)
				if synthesized == nil {
					continue
				}
				payload, err := json.Marshal(synthesized)
				if err != nil {
					continue
				}
				synthMsg := &models.BusMessage{
					ID:        msg.ID + "-synth",
					Type:      models.MessageTypeEvent,
					Source:    "progress-synthesizer",
					Timestamp: synthesized.Timestamp,
					Payload:   payload,
				}
				msgBus.PublishExternalOnly("agent.progress.synthesized", synthMsg)
			}
		}
	}()
	logger.Info("Progress synthesizer started, subscribed to agent.event.*")

	// Chat handler created later after dispatcher (if multi-agent enabled)

	// Create status handler with budget tracking
	statusOpts := []StatusHandlerOption{}
	if budgetTracker != nil {
		statusOpts = append(statusOpts, WithBudgetTracker(budgetTracker))
	}
	c.StatusHandler = NewStatusHandler(msgBus, logger, statusOpts...)
	// Surface the deterministic (cached-fetch) gate in `status` so
	// meept-bench can verify the mode is live before running suites
	// (phase-2-3 P2.3). Env override consulted to match tool-call-time
	// gating exactly.
	c.StatusHandler.deterministicTools = cfg.Agent.Tools.DeterministicTools || builtin.DeterministicToolsEnvEnabled()

	// Create vector shard manager for semantic search
	var vectorSearcher memory.VectorSearcher
	if cfg.Memory.Embeddings.Enabled {
		// Create embedding provider: hoisted above the LLM client build
		// for the semantic cache tier (wiring-followups-final leaf 05)
		// and reused here - a duplicate construction is forbidden (the
		// ONE-shared-provider constraint). embedder == nil means
		// construction failed and was already warned at the hoist site.
		if embedder == nil {
			logger.Warn("Embedding provider unavailable, vector search disabled")
		} else {
			// Parse shard types from config
			var shardTypes []vector.ShardType
			for _, st := range cfg.Memory.Embeddings.ShardTypes {
				switch st {
				case "consolidated":
					shardTypes = append(shardTypes, vector.ConsolidatedShard)
				case "recent":
					shardTypes = append(shardTypes, vector.RecentShard)
				case "project":
					shardTypes = append(shardTypes, vector.ProjectShard)
				case "code":
					shardTypes = append(shardTypes, vector.CodeShard)
				case "archive":
					shardTypes = append(shardTypes, vector.ArchiveShard)
				case "bridge":
					shardTypes = append(shardTypes, vector.BridgeShard)
				}
			}

			// Create shard manager
			shardMgr, err := vector.NewShardManager(vector.ShardManagerConfig{
				BasePath:     shardBasePath(cfg.Daemon.DataDir, cfg.Memory.Embeddings.ShardBasePath),
				MaxRAMShards: cfg.Memory.Embeddings.MaxRAMShards,
				Embedder:     embedder,
				Logger:       logger.With("component", "vector-shards"),
			})
			if err != nil {
				logger.Warn("Failed to create shard manager, vector search disabled", "error", err)
			} else {
				// Create adapter to implement VectorSearcher interface
				vectorSearcher = memory.NewShardManagerVectorSearcher(shardMgr, shardTypes,
					memory.WithBridgeCap(cfg.Memory.Bridges.KB))
				logger.Info("Vector shard manager initialized",
					"base_path", cfg.Memory.Embeddings.ShardBasePath,
					"max_ram_shards", cfg.Memory.Embeddings.MaxRAMShards,
					"shard_types", cfg.Memory.Embeddings.ShardTypes,
				)
			}
		}
	}

	// Create memory manager
	// Wire the embedder into ManagerConfig so it is available via
	// MemoryManager.Embedder() for downstream consumers (clustering,
	// session embedding worker, etc.). embedder is a vector.Provider which
	// satisfies memory.EmbeddingProvider (structural typing).
	//
	// The manager's LLM (consolidation summarization + distill
	// summarization) prefers the dedicated memory_model client when set;
	// otherwise the general chat client -- byte-identical to the
	// pre-slot behavior. Typed-nil guard: only a non-nil client may
	// occupy the interface field.
	memoryLLM := c.LLMProvider
	if c.MemoryModelClient != nil {
		memoryLLM = c.MemoryModelClient
	}
	c.MemoryManager = memory.NewManager(memory.ManagerConfig{
		Config:            cfg.Memory,
		MemvidConfig:      cfg.Memvid,
		DistributedConfig: cfg.DistributedMemory,
		Logger:            logger.With("component", "memory"),
		Sanitizer:         c.SecurityOrchestrator.InputSanitizer(),
		SecurityConfig:    cfg.Memory.Security,
		LLM:               memoryLLM,
		Embedder:          embedder,
		VectorStore:       vectorSearcher,
	})
	if err := c.MemoryManager.Initialize(context.Background()); err != nil {
		logger.Error("Failed to initialize memory manager", "error", err)
		// Non-fatal: daemon can run without memory
	} else {
		logger.Info("Memory manager initialized",
			"backend", c.MemoryManager.Backend(),
			"distributed", c.MemoryManager.IsDistributed(),
		)
		// Create memory handler to respond to memory.query and memory.recent bus messages.
		// Wire security orchestrator for retrieval-time re-sanitization and boundary
		// marker wrapping (Phase 5 memory retrieval protection).
		c.MemoryHandler = memory.NewHandlerWithSecurity(c.MemoryManager, msgBus, c.SecurityOrchestrator, logger.With("component", "memory-handler"))

		// Open the typed user-memory FactStore (harness-eval leaf 12, C6).
		// Lives beside the other daemon sqlite databases. Failure is
		// non-fatal: the store stays nil and every consumer is nil-safe
		// (tool returns an honest empty result, extraction skips).
		if factStore, factErr := c.MemoryManager.OpenFactStore(filepath.Join(cfg.Daemon.DataDir, "memory_facts.db")); factErr != nil {
			logger.Error("Failed to open memory fact store", "error", factErr)
		} else {
			logger.Info("Memory fact store opened", "path", filepath.Join(cfg.Daemon.DataDir, "memory_facts.db"))
			// Session-end fact extraction (C6): extract typed facts from
			// the turn's dialogue after the session closes. Errors are
			// logged, never fatal -- extraction is advisory.
			wireMemoryFactExtraction(c.AgentLoop, factStore, logger)
		}

		// Wire prefetch callback to agent loop (Hermes pattern)
		// This enables background prefetching of memory context at turn completion
		prefetchCallback := func(query string, maxItems int) {
			c.MemoryManager.QueuePrefetch(query, maxItems)
		}
		c.AgentLoop.SetPrefetchCallback(prefetchCallback)
		logger.Info("Prefetch callback wired to agent loop")

		// Start prefetch service
		c.MemoryManager.StartPrefetchService(context.Background())
		logger.Info("Memory prefetch service started")

		// Wire epistemic detector and ambient extraction hook. Both are
		// no-ops when the LLM client is unavailable or ambient extraction
		// is disabled in the user's config. The detector runs after every
		// Store of an epistemic memory type; the hook runs after every
		// agent turn. See internal/daemon/epistemic_wiring.go.
		//
		// Preference order: dedicated memory_model client (when the slot
		// resolved) > LLMProvider > LLMClient. Empty slot = byte-identical
		// to the pre-slot behavior.
		epistemicChatter := c.LLMProvider
		if c.MemoryModelClient != nil {
			epistemicChatter = c.MemoryModelClient
		}
		if epistemicChatter == nil {
			epistemicChatter = c.LLMClient
		}
		wireEpistemicDetector(c.MemoryManager, epistemicChatter, cfg.Memory, logger)
		c.AmbientExtractor = buildAmbientExtractor(c.MemoryManager, epistemicChatter, cfg.Memory, logger)

		// Bridge subsystem (branch 09). Opens the bridge shard under the
		// daemon data dir and wires the consolidator's generation +
		// verification components. All of it stays dormant unless
		// memory.bridges.enabled is true (default off); see
		// bridges_wiring.go.
		bridgeChatter := epistemicChatter
		wireBridges(c.MemoryManager, bridgeChatter, cfg.Memory, cfg.Daemon.DataDir, logger)

		// ShardManager hybrid search (memory.vector_hybrid, plan
		// docs/plans/2026-06-07-sharded-vector-memory.md "Wire ShardManager
		// for hybrid search"). Opt-in, default false: nil wiring keeps the
		// legacy Manager.SearchHybrid path byte-identical. Requires the
		// embeddings stack (the manager's ShardManager vector adapter).
		// RPC handler registration happens in daemon.go over svcRegistry —
		// this site only constructs the searcher.
		if cfg.Memory.VectorHybrid.Enabled {
			vh, vhErr := newVectorHybridWiring(c.MemoryManager, cfg.Memory.VectorHybrid.Alpha, cfg.MultiUser.Enabled, logger.With("component", "vector-hybrid"))
			if vhErr != nil {
				logger.Warn("vector hybrid search not wired", "error", vhErr)
			} else {
				c.VectorHybrid = vh
			}
		}
	}

	// L0 raw-conversation tier (tree 01 L3). Gated on memory.l0_enabled
	// (default false -- nothing records). Wires the session-end record +
	// enqueue hook, the consolidator prune closure, and returns the
	// DistillWorker for queue registration below. The enqueuer is the
	// daemon's own persistent queue (satisfies memory.JobEnqueuer); nil
	// queue just means L1 jobs are never enqueued (recording continues).

	// Knowledge-asset consolidation passes (tree 04 L4): watched-dir sync
	// + code index on the consolidation tick. Best-effort; nil when
	// disabled. The store handle is closed in stopComponents.
	c.KnowledgeStore = wireKnowledgeAssets(c, cfg, logger)

	wireFileWatcherHook(c.AgentLoop, *cfg, msgBus, logger)
	// Wire HTTP hooks from config (each entry becomes a session lifecycle hook)
	wireHTTPHooks(c.AgentLoop, *cfg, msgBus, logger)

	// Wire session lifecycle hooks (publishes session_start/session_end bus events)
	wireSessionLifecycleHooks(c.AgentLoop, logger, msgBus)

	// Wire the user-instruction subsystem: store, handler, listener,
	// scheduler, and context injector. Components are constructed but NOT
	// started here; Start is called during the daemon Start lifecycle so
	// that the rollback mechanism can clean them up on failure.
	// See internal/daemon/instruction_wiring.go.
	instrResult := wireInstructions(msgBus, c.Scheduler, c.ToolRegistry, c.LearningPipeline, logger)
	c.InstructionStore = instrResult.Store
	c.InstructionHandler = instrResult.Handler
	c.InstructionListener = instrResult.Listener
	c.InstructionScheduler = instrResult.Scheduler
	c.InstructionContextInjector = instrResult.ContextInjector
	c.InstructionParser = instrResult.Parser
	c.InstructionVerifier = instrResult.Verifier
	// Boot-order fix (07-bench/09 audit F2): the InstructionScheduler is
	// constructed LATER (wireInstructionScheduler, right after the daemon
	// scheduler is assigned below) -- c.Scheduler is still nil here, and
	// constructing it at this point silently disarmed cron-type user
	// instructions on every boot.

	// Attach the ContextInjector to the agent loop so the system prompt is
	// enriched with standing instructions and learned patterns.
	if c.AgentLoop != nil && instrResult.ContextInjector != nil {
		c.AgentLoop.SetContextInjector(instrResult.ContextInjector)
		// The injector renders the no-cap skill listing (branch 04); it
		// needs the lazy loader's cache, and its episode ranking needs
		// the loader's index embedder (wired in initializeSkills above).
		if c.SkillLoader != nil {
			instrResult.ContextInjector.SetSkillLoader(c.SkillLoader)
		}
		logger.Info("context injector wired to agent loop")
	}
	// Store the memvid client from memory manager if active, or create standalone
	if c.MemoryManager.IsMemvidActive() {
		c.MemvidClient = c.MemoryManager.MemvidClient()
		logger.Info("Using memvid client from memory manager", "endpoint", cfg.Memvid.Endpoint)
	} else if cfg.Memvid.Enabled {
		c.MemvidClient = memvid.NewClient(memvid.ClientConfig{
			Endpoint: cfg.Memvid.Endpoint,
			Zone:     "default",
			Timeout:  time.Duration(cfg.Memvid.Timeout) * time.Second,
		})
		logger.Info("Standalone memvid client initialized", "endpoint", cfg.Memvid.Endpoint)
	}

	// Create distributed memory sync manager if enabled
	if c.MemoryManager.IsDistributed() && c.MemvidClient != nil {
		syncMgr, err := memsync.NewSyncManager(memsync.SyncManagerConfig{
			Config:       cfg.DistributedMemory,
			LocalManager: c.MemoryManager,
			MemvidClient: c.MemvidClient,
			MessageBus:   msgBus,
			Logger:       logger.With("component", "sync"),
		})
		if err != nil {
			logger.Error("Failed to create sync manager", "error", err)
		} else {
			c.SyncManager = syncMgr
			c.SyncHandler = memsync.NewHandler(syncMgr, msgBus, logger.With("component", "sync-handler"))
			logger.Info("Distributed memory sync enabled",
				"mode", cfg.DistributedMemory.Mode,
				"hydrate_on_claim", cfg.DistributedMemory.Sync.HydrateOnClaim,
				"distill_on_complete", cfg.DistributedMemory.Sync.DistillOnComplete,
			)
		}
	}

	// Create dual store (local.db + gossip.db) for cluster-aware memory routing.
	// This powers merged local/gossip memory queries via memory.GossipPublisher.
	if cfg.Cluster.Enabled {
		gossipDataDir := filepath.Join(cfg.Daemon.DataDir, "gossip")
		nodeID := cfg.Cluster.NodeID
		if nodeID == "" {
			nodeID = "local"
		}
		ds, err := memory.NewDualStore(gossipDataDir, nodeID, logger.With("component", "dualstore"))
		if err != nil {
			logger.Warn("Failed to create dual store (cluster features may be limited)", "error", err)
		} else {
			c.DualStore = ds
			if c.MemoryManager != nil {
				c.MemoryManager.SetDualStore(ds)
			}
			logger.Info("Dual store initialized", "data_dir", gossipDataDir)
		}
	}

	// Cluster user pooling (multiuser leaf 03): pool multiuser accounts
	// across cluster peers over the gossip event channel. Active only when
	// BOTH clustering and multiuser are enabled; multiuser also constructs
	// the shared auth users store here so HTTP auth (daemon.go) and the
	// sync pool merge into ONE store instance.
	if cfg.Cluster.Enabled && c.DualStore != nil {
		nodeID := cfg.Cluster.NodeID
		if nodeID == "" {
			nodeID = "local"
		}
		multiuserEnabled := cfg.MultiUser.Enabled
		usersFile := cfg.MultiUser.UsersFile
		if usersFile == "" {
			usersFile = filepath.Join(cfg.Daemon.DataDir, "users.json5")
		}
		var usersStore *authpkg.Store
		if multiuserEnabled {
			store, sErr := authpkg.NewStore(usersFile)
			// Hosted-portal finding (meept issue #242), same class as the
			// daemon.go HTTP wiring: with multiuser explicitly enabled, a
			// broken users store must not silently downgrade auth to
			// legacy keys. Fail component construction.
			if sErr != nil || store == nil {
				logger.Error("multi-user enabled but users store failed to open; refusing to silently downgrade auth",
					"users_file", usersFile, "error", sErr)
				return nil, fmt.Errorf("multiuser.enabled is set but the users store failed to load (%s): %w", usersFile, sErr)
			}
			usersStore = store
			c.AuthUsersStore = store
			logger.Info(fmt.Sprintf("multi-user authentication enabled (%d users)", store.UserCount()))
		}
		usersSync := bkpkg.NewUsersSync(
			bkpkg.UsersSyncConfig{
				Enabled:   multiuserEnabled && usersStore != nil,
				UsersFile: usersFile,
			},
			usersStore,
			nodeID,
			func(eventType models.ClusterEventType, payload any) error {
				if c.ClusterEngine == nil {
					return fmt.Errorf("users sync: cluster engine not running")
				}
				return c.ClusterEngine.PublishClusterEvent(eventType, payload)
			},
			func() map[string]struct{} {
				if c.ClusterEngine == nil {
					return nil
				}
				active := make(map[string]struct{})
				for _, peer := range c.ClusterEngine.Peers() {
					active[peer.NodeID] = struct{}{}
				}
				return active
			},
			logger,
		)
		c.UsersSync = usersSync
		logger.Info("Cluster users sync configured",
			"enabled", multiuserEnabled && usersStore != nil,
			"node_id", nodeID)
	}

	// Create session store (SQLite-backed for persistence).
	// Pass the embedder's configured dimension so the vec0 schema matches
	// the actual embedding size (OpenAI=1536, Ollama=768, etc). Without
	// this, StoreEmbedding rejects every vector with a dimension mismatch.
	sessionsDB := filepath.Join(cfg.Daemon.DataDir, "sessions.db")
	storeOpts := []session.Option{}
	if embedder != nil {
		storeOpts = append(storeOpts, session.WithEmbeddingDim(embedder.Dimension()))
	}
	if cfg.Session.SQLiteBusyTimeoutMs > 0 {
		storeOpts = append(storeOpts, session.WithBusyTimeoutMs(cfg.Session.SQLiteBusyTimeoutMs))
	}
	sessionStore, err := session.NewSQLiteStore(sessionsDB, logger, storeOpts...)
	if embedder != nil {
		logger.Info("Session store embedding dimension wired",
			"embedding_dim", embedder.Dimension(),
			"embedding_model", cfg.Memory.Embeddings.Model,
		)
	}
	if err != nil {
		// HI-2 (finding B): the old path logged a Warn and swapped in an
		// in-memory store, so the daemon served chat that silently forgot
		// every session at exit. Default (daemon.allow_in_memory=false)
		// now REFUSES boot with an error naming the failed path; the
		// explicit opt-in keeps the old fallback but loudly: ERROR log,
		// DegradedPersistence set, surfaced in every status payload.
		if !cfg.Daemon.AllowInMemory {
			logger.Error("Failed to create SQLite session store; refusing to boot on a silent in-memory fallback",
				"sessions_db", sessionsDB,
				"error", err,
				"hint", "fix the store path/permissions, or set daemon.allow_in_memory=true to boot degraded with an explicit in-memory session store",
			)
			return nil, fmt.Errorf("session store (SQLite) at %s failed to open: %w — refusing to boot with a non-durable in-memory session store; fix the path or set daemon.allow_in_memory=true", sessionsDB, err)
		}
		logger.Error("Failed to create SQLite session store; booting DEGRADED on the in-memory fallback (daemon.allow_in_memory=true; sessions will NOT survive daemon restart)",
			"sessions_db", sessionsDB, "error", err)
		c.SessionStore = session.NewMemoryStore(logger)
		c.DegradedPersistence = true
		if c.StatusHandler != nil {
			c.StatusHandler.degradedPersistence = true
		}
	} else {
		if c.DualStore != nil {
			sessionStore.SetTurnGossipPublisher(c.DualStore)
		}
		// Durable session substrate (dsh-convergence leaves 02+04, wiring
		// remediation DSH-2): the projection registry and the storage
		// record-change emitter were defined with typed-nil setter seams but
		// never constructed in production, so session_projection_cache rows
		// were never written and storage.record.changed had no publisher
		// path. Wire both here on the LIVE components bus (the same handle
		// every other boot-time publisher uses). Best-effort by contract: a
		// construction failure logs and leaves the seam unwired (the store's
		// nil guards make both no-ops), never fails boot.
		if msgBus != nil {
			if cache, cacheErr := session.NewSessionProjectionCache(sessionStore.DB()); cacheErr == nil {
				projReg := session.NewSessionProjectionRegistry(cache)
				if _, regErr := session.RegisterSessionSummary(projReg); regErr != nil {
					logger.Warn("session projection summary unit not registered", "error", regErr)
				} else {
					sessionStore.SetProjectionRegistry(projReg)
					logger.Info("session projection registry wired", "unit", "session-summary")
				}
			} else {
				logger.Warn("session projection cache unavailable; projections unwired", "error", cacheErr)
			}
			sessionStore.SetStorageEventEmitter(storage.NewChangeEmitter(msgBus))
		} else {
			logger.Warn("no message bus; session projections + storage events unwired")
		}
		c.SessionStore = sessionStore
	}

	// Session teardown wiring (session-affinity leaf 06). The coordinator
	// is constructed in the LLM block above (resolver must exist first:
	// the endpoint snapshot is its teardown key source); here it becomes
	// the store's lifecycle hook -- session archive → hook → coordinator →
	// adapter → erase -- and the leaf-05 idle reaper starts feeding it
	// SessionEventIdle. The hook adapter is the tiny structural bridge:
	// llm.TeardownCoordinator.OnSessionEvent takes a plain string event
	// (internal/llm must not import internal/session), so this closure
	// converts session.SessionEvent -> coordinator. Typed-nil safe: a nil
	// coordinator is skipped (the store without a hook is the normal state
	// per Contract 5).
	if c.TeardownCoordinator != nil && c.SessionStore != nil {
		coordinator := c.TeardownCoordinator
		// session_id/conversation_id duality (root AGENTS.md): the store
		// fires lifecycle events with the PRIMARY session id while the
		// sticky/teardown snapshot keys on the ACCOUNTING (conversation)
		// id -- wire the primary->conversation seam so a miss retries under
		// the alternate identity instead of silently dropping the teardown.
		// NOTE: on the DELETE path this resolver is structurally blind
		// (the store removes the row before firing the hook), so the
		// store captures the conversation id under its lock and hands it
		// to teardownStoreHook via SessionLifecycleHookWithAlternate;
		// this resolver covers archive/idle events where the row lives.
		coordinator.SetIdentityResolver(func(sessionID string) (string, bool) {
			s := c.SessionStore.Get(sessionID)
			if s == nil || s.ConversationID == "" || s.ConversationID == sessionID {
				return "", false
			}
			return s.ConversationID, true
		})
		// The activity tracker is SHARED with the LLM call path and with
		// the store lifecycle hook (delete evicts the session's entry so
		// the map stays bounded). Constructed BEFORE the hook wiring so
		// both teardownStoreHook instances carry it.
		activityTracker := session.NewActivityTracker()
		storeHook := teardownStoreHook{coordinator: coordinator, tracker: activityTracker}
		c.SessionStore.SetLifecycleHook(storeHook)
		// The tracker is SHARED with the LLM call path: the
		// ProviderManager feed (SetSessionActivityCallback below) records
		// every successful scoped LLM call here, and the reaper reads the
		// same data. A tracker fed by nothing would make idle reaping
		// dormant (leaf 05 wiring note).
		idleReaper := session.NewIdleReaper(activityTracker, storeHook, logger.With("component", "idle-reaper"))
		idleReaper.SetIdleRelease(cfg.LLM.SessionAffinity.IdleRelease)
		idleReaper.Start()
		c.TeardownIdleReaper = idleReaper
		// Feed: PM success seam (leaf 04's reportSessionEndpoint) →
		// RecordActivity. ClientID is unused by the reaper; the endpoint
		// identity goes to the log for operational tracing only.
		if pm := c.ProviderManager; pm != nil {
			pm.SetSessionActivityCallback(func(sessionID, endpointKey, providerID, modelID string) {
				activityTracker.RecordActivity(sessionID, "")
				logger.Debug("session LLM activity",
					"session_id", sessionID,
					"endpoint_key", endpointKey,
					"provider", providerID,
					"model", modelID,
				)
			})
			// llama-swap dispatch feed (llama-swap-runtime 03-verification):
			// DISPATCH-time (not success-only) so the idle-TTL unload driver
			// and the dispatch-fed teardown registry see every attempt. The
			// manager's closure no-ops on non-swap providers. Wired already
			// in the provider block above (the ContainerManager feed) — no
			// duplicate wiring here.
		}
		logger.Info("session teardown wired",
			"idle_release", cfg.LLM.SessionAffinity.IdleRelease.String(),
			"teardown_timeout", cfg.LLM.SessionAffinity.TeardownTimeout.String(),
		)
	}

	// Parked-turn persistence (durability for D9 universal parking):
	// quota/throttle-parked chat turns and goal-loop episodes survive
	// daemon restarts via a dedicated parks.db. Deliberately NOT the
	// session store's handle: the parker writes from resume goroutines,
	// and a separate WAL database keeps lock contention off the chat
	// hot path. Best-effort like every parker side channel -- a failed
	// open logs a warning and every parker runs memory-only (the exact
	// pre-persistence behaviour).
	parksDB := filepath.Join(cfg.Daemon.DataDir, "parks.db")
	parkStore, parkStoreErr := agent.NewSQLiteParkStore(parksDB, logger.With("component", "park-store"))
	if parkStoreErr != nil {
		logger.Warn("Failed to create park store -- parked turns will NOT survive restarts",
			"error", parkStoreErr)
	} else {
		c.ParkStore = parkStore
		// Gate checkpoint parker (hitl-notifications leaf 02): built
		// beside the park store so ParkKindGate rows land in the same
		// parks.db. Nil-safe: absent store degrades checkpointing off
		// (gate_park_wiring.go).
		c.wireGateParker()
	}

	// Turn journal store (turn-journal tree leaf 02, master C6): the
	// durable step ledger over a dedicated turnjournal.db, constructed
	// beside parks.db with the same best-effort posture. Flag OFF
	// (the default, docs/agents/opt-in-defaults.md) never opens the
	// file and logs exactly one Info line; a failed open logs Warn and
	// disables (the step pipeline's nil hooks keep legacy behaviour).
	if cfg.Daemon.TurnJournalEnabled {
		turnJournalDB := filepath.Join(cfg.Daemon.DataDir, "turnjournal.db")
		turnJournal, tjErr := turnjournal.NewSQLiteJournal(turnJournalDB, logger.With("component", "turn-journal"))
		if tjErr != nil {
			logger.Warn("Failed to create turn journal -- turns will NOT be journaled",
				"error", tjErr)
		} else {
			c.TurnJournal = turnJournal
		}
	} else {
		logger.Info("turn journal disabled (daemon.turn_journal_enabled=false)")
	}

	// External-effect idempotency ledger (effects tree leaf 02): durable
	// record of irreversible external effects over a dedicated effects.db.
	// Deliberately NOT the park/session store handles -- same rationale as
	// parks.db. Best-effort like the park store: a failed open logs a
	// warning and every wired tool keeps its legacy unclaimed path (the
	// exact pre-effects behaviour).
	effectsDB := filepath.Join(cfg.Daemon.DataDir, "effects.db")
	effectsLedger, effectsLedgerErr := effects.NewSQLiteLedger(effectsDB, logger.With("component", "effects-ledger"))
	if effectsLedgerErr != nil {
		logger.Warn("Failed to create effects ledger -- external effects will NOT be idempotency-claimed",
			"error", effectsLedgerErr)
	} else {
		c.EffectsLedger = effectsLedger
		c.EffectsReconciler = NewEffectsReconciler(effectsLedger, logger.With("component", "effects-reconciler"))
	}

	// Effects ledger wiring (effects tree leaf 02): when the ledger opened
	// successfully, push delivery claims its effect key first so duplicate
	// pushes are idempotent no-ops. PushService's nil check keeps the
	// legacy path when the ledger is degraded/absent.
	// Boot-order fix (07-bench/09 audit F1): these two calls used to run
	// ~570 lines EARLIER (next to PushService construction) where
	// c.EffectsLedger was still nil on every boot -- push idempotency and
	// backup-push effect claiming never armed. Both setters are
	// nil-guarded, so calling them here (after the ledger open, or with a
	// nil ledger on the degraded path) keeps the same degradation posture;
	// bkpkg.SetEffectsLedger is a process-wide injection and idempotent
	// for the same ledger value.
	c.PushService.SetEffectsLedger(c.EffectsLedger)

	// Backup push ledger wiring: same degradation posture -- when the
	// ledger is nil the backup scheduler keeps its legacy unclaimed push.
	bkpkg.SetEffectsLedger(c.EffectsLedger)

	// Centralized execution gate (wave A leaf 02-gate.md): G1 security
	// scan per category, G2 audit-chain emission, G3 effects reservation
	// for mutating tools, G4 fail-closed posture. Wired BEFORE
	// registerBuiltinTools so SetGate precedes any Execute.
	//
	// All-or-nothing: the gate arms ONLY when the rule engine builds.
	// A live engine is mandatory because G1 fail-closes non-shell
	// categories on a nil engine - arming the gate without an engine
	// would block every non-shell tool call. Engine build failure =>
	// ERROR log + legacy ungated registry (never a half-gate).
	// G2 audit is best-effort by design: a failed chain store logs a
	// warning and arms the gate without emission, exactly like every
	// other auditlog wiring site.
	// bughunt D3: ONE shared audit-chain store over tool_audit_chain.db
	// for BOTH audit lanes (the tool gate's G2 emission here and the
	// groups RPC surface's membership-change auditing in daemon.go, which
	// reads components.ToolGateAudit). Two separate pools over one file,
	// each MaxOpenConns(1), lost rows under cross-pool concurrent
	// appends (deferred-tx BUSY_SNAPSHOT / seq UNIQUE). G2 audit is
	// best-effort by design: a failed open logs a warning and arms the
	// gate without emission, exactly like every other auditlog wiring
	// site.
	var gateAuditErr error
	c.ToolGateAudit, gateAuditErr = auditlog.OpenStore(
		filepath.Join(cfg.Daemon.DataDir, "tool_audit_chain.db"),
		logger.With("component", "tool-gate-audit"))
	if gateAuditErr != nil {
		logger.Warn("tool gate: audit chain store unavailable; G2 emission degraded",
			"error", gateAuditErr)
		c.ToolGateAudit = nil
	}
	gateAudit := c.ToolGateAudit

	engineDB := cfg.Security.AuditDBPath
	if engineDB == "" {
		homeDir, _ := os.UserHomeDir()
		engineDB = filepath.Join(homeDir, ".meept", "audit.db")
	}
	securityEngine, engineErr := intsecurity.NewEngine(engineDB, &cfg.Security, logger.With("component", "tool-gate-engine"))
	if engineErr != nil {
		logger.Error("tool gate: security rule engine unavailable; registry runs UNGATED (legacy path)",
			"error", engineErr, "db", engineDB)
	} else {
		c.ToolGate = NewExecGate(GateConfig{
			Orch:   c.SecurityOrchestrator,
			Engine: securityEngine,
			Audit:  gateAudit,
			Ledger: c.EffectsLedger,
			PostureLookup: func(name string) (toolprov.RiskClass, bool) {
				// Real posture source (03-migrate.md T4): provider
				// factories record a reverse index at RegisterAll
				// time, so every tool that arrived through the seam
				// reports its provider's declared risk class here.
				// A miss (native direct-registered tools) returns
				// false and the gate keeps the fail-closed default.
				if _, class, ok := toolprov.ProviderForTool(name); ok {
					return class, true
				}
				return "", false
			},
		})
		c.ToolGate.SetLogger(logger.With("component", "tool-gate"))
		c.ToolRegistry.SetGate(c.ToolGate)
		SetProviderConfigFilter(func(name string) bool {
			return slices.Contains(cfg.ToolProviders.EnabledNames(toolprov.Names()), name)
		})
		logger.Info("tool gate wired",
			"audit_chain", gateAudit != nil,
			"effects_ledger", c.EffectsLedger != nil,
			"engine_db", engineDB)
	}

	// Create session handler with summarizer if LLM is available
	sessionOpts := []session.HandlerOption{}
	var summarizer *session.Summarizer
	var summarizerLLM *llm.Client
	if c.LLMClient != nil {
		summarizerLLM = c.SummarizerClient
		if summarizerLLM == nil {
			summarizerLLM = c.LLMClient
		}
		summarizerOpts := []session.SummarizerOption{}
		if cfg.Session.SummaryPromptTruncationLimit > 0 {
			summarizerOpts = append(summarizerOpts, session.WithPromptTruncationLimit(cfg.Session.SummaryPromptTruncationLimit))
		}
		summarizer = session.NewSummarizer(summarizerLLM, logger.With("component", "summarizer"), summarizerOpts...)
		sessionOpts = append(sessionOpts, session.WithSummarizer(summarizer))
		logger.Info("Session summarizer enabled",
			"model_source", func() string {
				if c.SummarizerClient != nil {
					return "summarizer_model"
				}
				return "main_model"
			}(),
		)
	} else {
		logger.Warn("Session summarizer disabled - no LLM client available")
	}

	// Create branch manager if branching is enabled
	var branchMgr *session.BranchManager
	if cfg.Session.Branching {
		// Guard against typed-nil interface: only pass summarizer if non-nil.
		var branchSummarizer session.BranchSummarizer
		if summarizer != nil {
			branchSummarizer = summarizer
		}
		branchMgr = session.NewBranchManager(c.SessionStore, branchSummarizer, cfg.Session, logger.With("component", "branch-manager"))
		sessionOpts = append(sessionOpts, session.WithBranchManager(branchMgr))
		logger.Info("Branch manager enabled",
			"summary_threshold", cfg.Session.BranchSummaryThreshold,
		)
	}

	// Create session refresher for periodic title updates
	var refresher *session.SessionRefresher
	if summarizerLLM != nil {
		refresher = session.NewSessionRefresher(summarizerLLM, logger.With("component", "refresher"))
		sessionOpts = append(sessionOpts, session.WithRefresher(refresher))
		logger.Debug("Session refresher enabled for periodic title updates")
	}

	c.SessionHandler = session.NewHandler(c.SessionStore, msgBus, logger.With("component", "session"), sessionOpts...)

	// Wire session store to agent loop for persistence
	if c.AgentLoop != nil && c.SessionStore != nil && cfg.Session.Persistence {
		c.AgentLoop.SetSessionStore(c.SessionStore, cfg.Session)
		logger.Info("Session persistence wired to agent loop",
			"restore_message_limit", cfg.Session.RestoreMessageLimit,
		)
	}

	// Wire session refresher to agent loop for periodic title updates
	if refresher != nil && c.AgentLoop != nil {
		c.AgentLoop.SetSessionRefresher(refresher)
		logger.Debug("Session refresher wired to agent loop")
	}

	// Wire branch manager to agent loop for in-memory cache coordination
	// Reuse the same BranchManager instance created above.
	if c.AgentLoop != nil && cfg.Session.Persistence && cfg.Session.Branching && branchMgr != nil {
		c.AgentLoop.SetBranchManager(branchMgr)
		logger.Info("Branch navigation wired to agent loop")
	}

	// Start session embedding background worker.
	// Only started when both the session store and an embedding provider are
	// available. When the worker is nil (no embedder), semantic search on
	// session messages gracefully falls back to keyword-only mode.
	if c.SessionStore != nil && embedder != nil {
		c.EmbeddingWorker = session.NewEmbeddingWorker(
			c.ctx,
			c.SessionStore,
			embedder,
			logger.With("component", "embedding-worker"),
			session.EmbeddingWorkerConfig{
				Batch:    20,
				Interval: 60 * time.Second,
			},
		)
		if c.EmbeddingWorker != nil {
			c.EmbeddingWorker.Start()
			logger.Info("Session embedding worker started",
				"batch", 20,
				"interval", "60s",
				"catch_up", "enabled (batch=200, interval=5s when queue is large)",
			)
		}
	} else {
		logger.Info("Session embedding worker disabled (no embedding provider or session store)")
	}

	// Create project manager if projects feature is enabled
	if cfg.Projects.Enabled {
		projDBPath := filepath.Join(cfg.Daemon.DataDir, "projects.db")
		projStore, projErr := project.NewStore(projDBPath, logger.With("component", "project-store"))
		if projErr != nil {
			logger.Warn("Failed to create project store", "error", projErr)
		} else {
			// Create a direct connection for recents queries
			var recents *project.RecentsStore
			{
				recentsDB, rerr := sql.Open("sqlite", projDBPath+"?cache=shared&_pragma=foreign_keys(1)") // modernc _pragma form (bughunt 2026-11-07)
				if rerr == nil {
					recentsDB.SetMaxOpenConns(1)
					recents = project.NewRecentsStore(recentsDB)
				}
			}

			pm := project.NewProjectManager(projStore, recents, cfg.Projects, logger.With("component", "project-manager"))
			c.ProjectManager = pm
			// Wire the RPC session handler to the project manager so
			// session.create binds like the services path: explicit
			// project_id, else the client's detection-context CWD resolved
			// into a project, else UNBOUND. Projects are scoped per session --
			// the handler never consults the global active project.
			if c.SessionHandler != nil {
				c.SessionHandler.SetProjectResolver(sessionProjectResolver{pm: pm})
			}
			// Wire session store into project manager for bulk path updates on rename.
			if c.SessionStore != nil {
				pm.SetSessionStore(c.SessionStore)
			}
			logger.Info("Project manager initialized",
				"base_dir", cfg.Projects.BaseDir,
				"auto_detect", cfg.Projects.AutoDetect,
			)

			// Clean up orphaned worktrees from previous runs
			if cfg.Projects.CleanupOrphanedWorktrees {
				if cleaned, cleanErr := projStore.CleanupOrphanedWorktrees(context.Background()); cleanErr != nil {
					logger.Warn("Failed to cleanup orphaned worktrees", "error", cleanErr)
				} else if cleaned > 0 {
					logger.Info("Cleaned up orphaned worktrees", "count", cleaned)
				}
			}
		}
	}

	// Create job queue
	queueDB := cfg.Queue.DBPath
	if queueDB == "" {
		queueDB = filepath.Join(cfg.Daemon.DataDir, "queue.db")
	}
	jobQueue, err := queue.NewPersistentQueue(queueDB, msgBus, logger)
	if err != nil {
		logger.Warn("Failed to create job queue", "error", err)
	} else {
		c.Queue = jobQueue
		// HI-5 (leaf 13): arm the hard claim partition from
		// queue.hard_claims (default false = today's soft preference).
		// Set before any worker polls, so no claim ever sees a
		// half-initialized mode.
		jobQueue.Store().SetHardClaims(cfg.Queue.HardClaims)
		c.QueueHandler = queue.NewHandler(jobQueue, msgBus, logger)
	}

	// L0 raw-conversation tier (tree 01 L3) -- wired AFTER the persistent
	// queue exists: the capture path enqueues memory.l1_extract jobs
	// through c.Queue, so wiring it before queue creation silently ran
	// with a nil enqueuer (L0 lines recorded, zero distill jobs ever
	// enqueued -- observed live 2026-10-13). Gated on memory.l0_enabled
	// (default false -- nothing records). The enqueuer is the daemon's
	// own persistent queue (satisfies memory.JobEnqueuer); nil queue
	// just means L1 jobs are never enqueued (recording continues).
	var l0Enqueuer memory.JobEnqueuer
	if c.Queue != nil {
		if pq, ok := c.Queue.(*queue.PersistentQueue); ok {
			l0Enqueuer = pq
		}
	}
	// Same chatter preference as the epistemic path: memory_model client >
	// LLMProvider > LLMClient (SHARED-CONVENTIONS §2.2 memory_model slot).
	distillChatter := c.LLMProvider
	if c.MemoryModelClient != nil {
		distillChatter = c.MemoryModelClient
	}
	if distillChatter == nil {
		distillChatter = c.LLMClient
	}
	l0c := buildL0Components(c.MemoryManager, l0Enqueuer, cfg.Memory, logger)
	c.DistillWorker = wireL0Distill(l0c, c.MemoryManager, distillChatter, cfg.Memory, cfg.Agent, logger)

	// Memory-tier policy engine (wiring-gap leaf 03-tierpolicy-daemon
	// T4). Same AFTER-queue placement rule as the L0 wiring above: the
	// engine's compression path enqueues through c.Queue, so a wiring
	// point before queue creation would have shipped the nil-enqueuer
	// defect the L0 twin hit live (2026-10-13). memory.tiers defaults
	// false (opt-in-defaults rule): the disabled posture is (nil, no
	// goroutine, zero cost); an enabled config with a nil manager is a
	// wiring ERROR (typed-nil guard, internal/daemon/AGENTS.md) logged
	// at warn - boot continues, the engine is simply absent.
	if pq, ok := c.Queue.(*queue.PersistentQueue); ok || c.Queue == nil {
		eng, wired, engErr := BuildTierPolicyEngine(
			NewTiersConfigAdapter(cfg.Memory.Tiers),
			assemblerWorkConfigValue(c),
			c.MemoryManager,
			pq,
			logger.With("component", "tierpolicy"),
			c.workingStore, // A3-5: the engine tick drains the ring's eviction queue
		)
		if engErr != nil {
			logger.Warn("memory.tiers engine wiring failed -- policy tick disabled",
				"error", engErr)
		} else if wired {
			c.TiersEngine = WrapEngine(eng)
			logger.Info("memory.tiers engine wired",
				"interval_seconds", cfg.Memory.Tiers.IntervalSeconds,
				"retention_days", cfg.Memory.Tiers.RetentionDays,
				"dry_run", cfg.Memory.Tiers.DryRun,
			)
		} else if c.workingStore != nil && c.MemoryManager != nil {
			// A3-5 (tiers-disabled branch): the context-assembler ring
			// exists but the tier-policy engine does NOT (memory.tiers
			// off — the shipped default — or wiring declined). The ring
			// still evicts into its bounded queue and drop-oldest still
			// bites, so the drain must run on its own cadence.
			armWorkingTierFlush(c, cfg, logger)
		}
	}

	// Turn-terminal memory capture (option C, plan
	// docs/plans/20261013-turn-terminal-capture): the turn.terminal
	// subscriber replaces the retired session-end l0_record hook and the
	// loop-level epistemic hook -- both were loop-local seams that
	// dispatched/task-scoped loops never received. Recording pieces come
	// from l0c (nil = L0 recording disabled); ambient extraction from the
	// epistemic-built extractor (nil = ambient disabled); the message
	// source is the daemon session store. Same AFTER-queue placement rule
	// as above (live-gate lesson, commit c941327e).
	//
	// Recall outcome telemetry (leaf 04, contract C5): the outcome writer
	// rides the SAME subscriber. Its drain seam closes over the daemon's
	// loop sources (singleton + per-session manager) so the turn.terminal
	// capture can read the injected-memory snapshot the recall render
	// sites staged pre-render. The manager may not exist yet at this
	// wiring point (constructed in wireAgentLoopManager), so the closure
	// reads the component fields at CALL time, not wiring time.
	recallOutcomes := memory.NewRecallOutcomeLogger(memoryDataDirFor(c.MemoryManager), logger)
	if recallOutcomes != nil {
		recallOutcomes.SetLoopSource(func(conversationID string) []memory.RecallOutcomeRecord {
			loops := []*agent.AgentLoop{c.AgentLoop}
			if c.AgentLoopManager != nil {
				for _, loop := range c.AgentLoopManager.List() {
					loops = append(loops, loop)
				}
			}
			return agent.DrainRecallOutcomeSnapshot(conversationID, loops...)
		})
	}
	WireMemoryCapture(msgBus, c.SessionStore,
		l0cRecorder(l0c), l0cEnqueuer(l0c), c.AmbientExtractor, logger, recallOutcomes)

	// Working-tier ring producer (wiring-gap leaf 03-tierpolicy-daemon
	// T5): the turn.terminal subscriber that actually FILLS the ring
	// WireContextAssembler built. Wiring point matches the assembler's:
	// after WireContextAssembler (line ~2370, which sets c.workingStore)
	// and after the session store exists. Nil store -> nil subscriber
	// (the ring is simply absent, exactly the pre-leaf posture).
	c.WorkingProducer = WireWorkingProducer(msgBus, c.SessionStore, c.workingStore, logger)

	// Background progressive summarizer (context-engineering C6): the
	// turn.terminal subscriber feeding llm.ProgressiveCompactor. Opt-in:
	// with the flag off (default) the compactor constructs nil and this
	// wires nothing — byte-identical pre-lane behavior. The summarizer
	// takes the loop's chatter (the same Chatter the compactor loop builds
	// at loop.go — normal routing/quota/slot rules, no bypass lane).
	if cfg.Compaction.Progressive.Enabled && c.LLMProvider != nil {
		pc := llm.NewProgressiveCompactor(
			llm.ProgressiveConfig{
				Enabled:             true,
				TauSoft:             cfg.Compaction.Progressive.TauSoft,
				TauHard:             cfg.Compaction.Progressive.TauHard,
				SummaryCapTokens:    cfg.Compaction.Progressive.SummaryCapTokens,
				TailBudgetTokens:    cfg.Compaction.Progressive.TailBudgetTokens,
				PrefixSoftCapTokens: cfg.Compaction.Progressive.PrefixSoftCapTokens,
				MaxInflight:         cfg.Compaction.Progressive.MaxInflight,
			},
			progressiveSegmentStore{store: c.SessionStore},
			c.LLMProvider,
			logger,
		)
		c.ProgressiveProducer = WireProgressiveCompactor(msgBus, c.SessionStore, pc, logger)
		// KV rewind (context-engineering 06-01, C9): each completed block
		// erases the session's llama-tier slot and rewarms the NEW prefix
		// through the warm lane. Opt-in ([llm.kv_rewind].enabled, default
		// false): the disabled path makes ZERO HTTP calls. Best-effort by
		// contract — a rewind failure never fails the publish path. The
		// hook resolves the session's sticky endpoint (llama-tier) via the
		// resolver snapshot; a session with no endpoint (or a cloud one)
		// rewinds nothing.
		if cfg.LLM.KVRewind.Enabled && c.ContainerManager != nil {
			c.ContainerManager.SetKVRewindConfig(&llm.KVRewindConfig{
				Enabled:   cfg.LLM.KVRewind.Enabled,
				VerifyVia: cfg.LLM.KVRewind.VerifyVia,
			})
			resolver := c.LLMResolver
			c.ContainerManager.SetOnRewind(func(endpointKey string, err error) {
				if err != nil {
					logger.Warn("kv_rewind: failed", "endpoint_key", endpointKey, "error", err)
					return
				}
				logger.Info("kv_rewind: slot erased + prefix rewarm planted",
					"endpoint_key", endpointKey, "verify_via", cfg.LLM.KVRewind.VerifyVia)
			})
			pc.SetRewindSink(func(sessionID string, prefix []llm.ChatMessage) {
				// Resolve the session's endpoint from the resolver's sticky
				// snapshot (read-only — never perturbs rotation state).
				if resolver == nil {
					return
				}
				endpoints := resolver.SessionEndpoints()
				endpointKey := endpoints[sessionID]
				if endpointKey == "" {
					return
				}
				if rErr := c.ContainerManager.RewindAndWarm(context.Background(), endpointKey, prefix); rErr != nil {
					logger.Warn("kv rewind failed on block publish", "endpoint_key", endpointKey, "error", rErr)
				}
			})
		}
		// Firewall demotion (context-engineering 04-03 T4): every loop
		// carrying the lane demotes its utilization-driven inline Compact
		// trigger — the progressive lane owns the compaction decision.
		// Covers the template loop AND every registered agent loop
		// (per-session clones build their own firewall in NewAgentLoop).
		if c.AgentLoop != nil {
			c.AgentLoop.SetProgressiveCompactor(pc)
		}
		if c.AgentLoopManager != nil {
			for _, loop := range c.AgentLoopManager.List() {
				if loop != nil {
					loop.SetProgressiveCompactor(pc)
				}
			}
		}
	}

	// Create task registry (before agent registry so task store can be shared)
	tasksDB := filepath.Join(cfg.Daemon.DataDir, "tasks.db")
	taskRegistry, err := task.NewRegistry(tasksDB, msgBus, logger)
	if err != nil {
		logger.Warn("Failed to create task registry", "error", err)
	} else {
		c.TaskRegistry = taskRegistry
		c.TaskStore = taskRegistry.Store()
		c.StepStore = taskRegistry.StepStore()
		c.TaskHandler = task.NewHandler(taskRegistry, msgBus, logger)
		c.AmendmentMgr = taskRegistry.AmendmentManager()
		// HI-1 D3 (plan 20261218-review-hardening): mirror the operator's
		// agent.completion_strict onto the registry's CompleteJob gate.
		// Both ship default-true; an explicit false restores the legacy
		// count-only auto-complete (rollback flag).
		taskRegistry.SetCompletionStrict(cfg.Agent.CompletionStrict)

		// Mission-control-foundation leaf 02 (C1): the llm_calls GoalID
		// resolver. The client stamps task_id/cost_usd at every
		// recordUsageStore site; goal_id derives through the stored
		// closure so internal/llm never imports internal/task
		// (package-boundary rule). Errors and unknown tasks resolve to
		// "" (a task without a goal link is legitimate, not a failure).
		// The client caches resolutions (bounded, negatives TTL'd), so
		// the tasks.db hit rate is one-per-linked-task, not per-call.
		if taskStore := c.TaskStore; taskStore != nil {
			c.llmGoalResolver = func(taskID string) string {
				if taskID == "" {
					return ""
				}
				t, err := taskStore.GetByID(taskID)
				if err != nil || t == nil {
					return ""
				}
				return t.GoalID
			}
			// Primary + every auxiliary client built so far (classifier,
			// summarizer, extract, memory/planner/critic models, transcript
			// summarizer). ProviderManager-internal chatters are reached
			// through the primary entry below; clients built later go
			// through attachLLMGoalResolver at their construction site.
			c.attachLLMGoalResolver(c.LLMClient,
				c.ClassifierClient, c.SummarizerClient, c.TranscriptSummarizerClient,
				c.ExtractClient, c.MemoryModelClient, c.PlannerModelClient,
				c.CriticModelClient, c.HostileCriticModelClient)
			if pm, ok := c.LLMProvider.(*llm.ProviderManager); ok {
				if entry := pm.GetPrimaryProvider(); entry != nil {
					if cli, ok := entry.Chatter.(*llm.Client); ok {
						c.attachLLMGoalResolver(cli)
					}
				}
			}
		}

		// Wire up queue with task cancellation callback for interrupt-aware job claiming
		if c.Queue != nil && taskRegistry.InterruptManager() != nil {
			c.Queue.(*queue.PersistentQueue).SetTaskCancelledCallback(func(taskID string) (bool, string) {
				token, exists := taskRegistry.InterruptManager().Get(taskID)
				if !exists {
					return false, ""
				}
				if token.IsTriggered() {
					return true, string(token.Reason())
				}
				return false, ""
			})
			logger.Info("Queue interrupt-aware claiming enabled")
		}
	}

	// Initialize MCP manager and register MCP tools
	if cfg.MCP.Enabled {
		c.MCPManager = mcp.NewManager(logger.With("component", "mcp"))

		// Load MCP servers config
		mcpCfg, err := config.LoadMCPConfig(cfg.MCP.ConfigFile)
		switch {
		case err != nil:
			logger.Warn("failed to load MCP config", "error", err, "path", cfg.MCP.ConfigFile)
		case len(mcpCfg.Servers) > 0:
			// Populate the configs map (including disabled entries) so
			// AllServerStatuses can report on every configured server,
			// even before any server has been started.
			c.MCPManager.SetConfigs(mcpCfg.Servers)

			logger.Info("starting MCP servers", "count", len(mcpCfg.Servers))
			started := 0
			for _, serverCfg := range mcpCfg.Servers {
				// Skip disabled servers before calling StartServer; the
				// manager now rejects disabled configs and we do not
				// want to log a noisy error for each one.
				if !serverCfg.IsEnabled() {
					logger.Debug("skipping disabled MCP server", "name", serverCfg.Name)
					continue
				}
				// Issue #166: a pin refusal is a security event. Log the
				// exact hazard, then route it through the configured
				// notification channel (nil seam = log only).
				pinErr := mcp.ValidateVersionPin(serverCfg.Name, serverCfg.Command)
				if pinErr != nil {
					logger.Error(pinErr.Error(), "component", "mcp", "server", serverCfg.Name)
					if c.SecurityNotify != nil {
						c.SecurityNotify(pinErr.Error(), "mcp:"+serverCfg.Name)
					}
					continue
				}
				if err := c.MCPManager.StartServer(ctx, serverCfg); err != nil {
					logger.Error("failed to start MCP server",
						"name", serverCfg.Name,
						"error", err,
					)
					continue
				}
				started++
			}

			// Issue #167: default-on, notification-only npm/PyPI
			// version check. Runs once at boot, then every configured
			// interval on the daemon-lifetime context. The gate is
			// applied inside StartUpdateCheckerIfEnabled: when
			// check_mcp_updates is false the checker returns without
			// issuing any registry request. c.SecurityNotify is nil
			// when the configured channel is off, in which case the
			// checker logs only.
			mcp.StartUpdateCheckerIfEnabled(ctx, cfg.MCP.CheckUpdates,
				mcpCfg.Servers,
				time.Duration(cfg.MCP.UpdateCheckIntervalHours)*time.Hour,
				c.SecurityNotify, logger.With("component", "mcp"))

			// Register MCP tools with the tool registry whenever at least
			// one server started. The registry is safe to call with zero
			// active servers but we preserve the existing conditional
			// behaviour to avoid noise.
			if started > 0 {
				registerMCPTools(c.ToolRegistry, c.MCPManager, newMCPSanitizer(c.SecurityOrchestrator), logger)
			}

			// Launch the periodic health monitor using the daemon-lifetime
			// context so it cancels on shutdown.
			c.MCPManager.StartHealthMonitor(ctx)

			// Emit a startup summary computed from the configured servers
			// and the manager's current status snapshot.
			var enabledCount, activeCount, errorCount, disabledCount int
			for _, serverCfg := range mcpCfg.Servers {
				if !serverCfg.IsEnabled() {
					disabledCount++
					continue
				}
				enabledCount++
				_, stats, ok := c.MCPManager.ServerStatus(serverCfg.Name)
				if !ok {
					continue
				}
				switch stats.State {
				case mcp.StateActive:
					activeCount++
				case mcp.StateError:
					errorCount++
				}
			}
			logger.Info("MCP servers: " + fmt.Sprintf(
				"%d enabled, %d active, %d errors, %d disabled (configure at ~/.meept/mcp_servers.json5)",
				enabledCount, activeCount, errorCount, disabledCount,
			))
		default:
			logger.Info("MCP enabled but no servers configured")
		}
	}

	// Create shared pending changes registry for preview/accept workflow
	pendingChangesRegistry := builtin.NewPendingChangesRegistry()
	c.PendingChanges = pendingChangesRegistry

	// EditGuard (plans/edit-tool-safety-net C3): arm the process-wide edit
	// safety net next to the registry it protects. The guard dir lives under
	// the same resolved data dir the change journal uses
	// (journal DB = <DataDir>/changes.db; default DataDir = ~/.meept).
	// Without this call guard.Default stays nil and every guard call no-ops
	// (R6) — CLI-only surfaces keep working unguarded.
	guard.InitGuard(filepath.Join(cfg.Daemon.DataDir, "editguard"))
	logger.Info("EditGuard armed", "dir", filepath.Join(cfg.Daemon.DataDir, "editguard"))

	// Create the change journal so every accepted change can be reverted
	// later (`meept changes revert`). Default ON, stored under the daemon
	// data directory; a failure to open is logged but not fatal -- resolve
	// simply runs without journaling.
	changeJournal, err := builtin.NewJournal(builtin.JournalConfig{
		DBPath: filepath.Join(cfg.Daemon.DataDir, "changes.db"),
	}, logger)
	if err != nil {
		logger.Error("Change journal disabled: failed to open database", "error", err)
		changeJournal = nil
	}
	c.ChangeJournal = changeJournal

	// Create runtime manager for backend-based command execution.
	//
	// Posture distinction (fail-closed leaf):
	//   - [runtime] enabled: backend selection goes through ResolveBackend.
	//     With require_sandbox=true and no qualifying sandbox backend, the
	//     shell tool is wired to a REFUSING backend (every command errors
	//     wrapping runtime.ErrSandboxRequired) -- never silent local exec.
	//   - [runtime] disabled: behavior is entirely unchanged from before
	//     this leaf -- no manager, shell tool falls back to direct local
	//     exec. This is a deliberate, documented posture, not a degrade.
	var containerMgr *runtime.ContainerManager
	if cfg.Runtime.Enabled {
		runtimeCfg := buildRuntimeConfig(cfg.Runtime, logger)
		mgr, mgrErr := runtime.NewContainerManager(runtimeCfg, logger)
		if mgrErr != nil {
			logger.Error("Failed to create runtime manager", "error", mgrErr,
				"hint", "check [runtime] docker configuration; with require_sandbox=true commands will be refused")
			// Manager errors that belong to the sandbox-required class (a
			// seatbelt policy armed on a host that cannot enforce it, an
			// invalid [runtime.seatbelt] block) must fail closed like a
			// ResolveBackend refusal, not degrade to direct exec. The
			// startup hint above already promises refusal; this makes the
			// wiring match it.
			runtimeWireSandboxLater = &runtimeWire{
				resolveErr: fmt.Errorf("creating runtime manager: %w", mgrErr),
				require:    errors.Is(mgrErr, runtime.ErrSandboxRequired),
				enabled:    true,
			}
		} else {
			containerMgr = mgr
			resolved, resolveErr := runtime.ResolveBackend(
				containerMgr, runtimeCfg.Sandbox, logger)
			if resolveErr != nil {
				if errors.Is(resolveErr, runtime.ErrSandboxRequired) && runtimeCfg.Sandbox.RequireSandbox {
					logger.Error("sandbox required but unavailable: command execution will be REFUSED",
						"order", string(runtimeCfg.Sandbox.Order),
						"error", resolveErr,
					)
				} else {
					logger.Warn("backend resolution failed; shell tool will use direct exec",
						"error", resolveErr)
				}
				runtimeWireSandboxLater = &runtimeWire{
					resolveErr: resolveErr,
					require:    errors.Is(resolveErr, runtime.ErrSandboxRequired),
					enabled:    true,
				}
			} else if resolved == nil {
				runtimeWireSandboxLater = &runtimeWire{resolveErr: nil, enabled: true}
			} else {
				logger.Info("Resolved execution backend",
					"backend", resolved.Name(),
					"order", string(runtimeCfg.Sandbox.Order),
					"require_sandbox", runtimeCfg.Sandbox.RequireSandbox)
				runtimeWireSandboxLater = &runtimeWire{resolved: resolved, enabled: true}
			}
		}
	}

	// Create PTY manager for interactive terminal sessions
	if cfg.PTY.Enabled {
		c.PTYManager = pty.NewManager(pty.WithMaxSessions(cfg.PTY.MaxSessions))
		if c.PTYManager != nil {
			logger.Info("PTY manager initialized", "max_sessions", cfg.PTY.MaxSessions)
		}
	}

	// Register builtin tools now that all dependencies are available
	var taskStore *task.Store
	if c.TaskRegistry != nil {
		taskStore = c.TaskRegistry.Store()
	}
	// job-tools: capture the declarative shell permission table and the
	// registered shell tool built inside registerBuiltinTools so the
	// scheduler's execution-time guard reuses the SAME table and risk
	// classifier as agent-dispatched shell calls (never a second table).
	// Both stay nil when no table was configured / no tool registered.
	var jobGuardPermTable *intsecurity.PermissionTable
	var jobGuardShellTool *builtin.ShellExecuteTool
	// Transcript summarize chatter: the dedicated summarize_model client
	// when one was built, else the summarizer chain default (both nil
	// when no model resolved -- the tool's config error stays honest).
	transcriptChatter := c.TranscriptSummarizerClient
	if transcriptChatter == nil {
		transcriptChatter = c.SummarizerClient
	}
	// Knowledge-asset store data dir ([memory.knowledge], tree 04): a
	// dedicated directory under the daemon data dir, opened lazily inside
	// registerBuiltinTools only when enabled.
	knowledgeDataDir := filepath.Join(cfg.Daemon.DataDir, "knowledge")
	registerBuiltinTools(c.ToolRegistry, c.SecurityChecker, c.SecurityOrchestrator, c.MemoryManager, taskStore, pendingChangesRegistry, changeJournal, containerMgr, c.PTYManager, c.LLMClient, c.LLMProvider, logger, cfg.Media, c.LLMResolver, cfg.Security.SSRF, cfg.Browser, cfg.Transcript, transcriptChatter, c.SkillWriter, c.SkillRegistry, c.TokenStore, c.MCPManager, cfg.Memory.Knowledge, knowledgeDataDir, c.KnowledgeStore, &c.KnowledgeStore, cfg.Security.ShellPermissions, &gateCap, securityEngine, cfg.Agent.ToolTimeoutProbeEnabled, &jobGuardPermTable, &jobGuardShellTool, spillSvc)
	// Bughunt A1-4: registerBuiltinTools may have OPENED the capture store
	// lazily (permission table wired without a decision gate — the default
	// opt-in shape). Adopt the threaded-out handle onto Components so the
	// shutdown path owns and closes it; the decision-gate path already
	// assigned c.GateCapture at construction.
	if gateCap != nil && c.GateCapture == nil {
		c.GateCapture = gateCap
	}

	// GitHub PR/CI tools ([github] block, github-pr-ci tree): register
	// next to the other builtin tools, gated on enabled + a resolvable
	// token source. Runs after registerBuiltinTools because it needs
	// c.EffectsLedger and c.InstructionStore (both set earlier in this
	// function); no-op with one debug log when the block is disabled
	// (the default). Fail-soft: a registration error logs and leaves
	// the remaining daemon surface untouched (github_wiring.go).
	c.wireGitHubTools()

	// json_extract (dedicated extraction model from the extract_model
	// slot). Registered even when ExtractClient is nil: the tool's
	// Execute reports the actionable config error instead of the model
	// never seeing the tool. Wired here (not inside
	// registerBuiltinTools) because the dedicated client lives on
	// Components, outside that function's scope.
	extractTool := builtin.NewJSONExtractTool(c.ExtractClient, 60*time.Second)
	c.ToolRegistry.Register(extractTool)
	if c.ExtractClient != nil {
		logger.Info("json_extract tool registered", "model", c.ModelsConfig.ExtractModel)
	} else {
		logger.Info("json_extract tool registered (extraction model not configured)", "hint", "set extract_model in models.json5")
	}

	// Deterministic (cached-fetch) tool variant for meept-bench
	// reproducibility (phase-2-3 P2.3): when enabled, web tools are
	// re-registered as cache-gated wrappers; off => no-op.
	applyDeterministicToolsFromConfig(c.ToolRegistry, cfg.Agent.Tools)

	// Legacy fixture migration (#230 follow-up): the deterministic cache
	// switched its fixture stems from sha1 to sha256; convert any v1
	// (40-hex) entries in the live cache directory at boot so older
	// captures keep serving. Best-effort — a migration failure logs
	// WARN and boot continues, never fails startup. Idempotent (the
	// v1 file is retained; already-migrated URLs are skipped), so the
	// call is safe on every boot and config reload that reaches here.
	if n, err := builtin.MigrateLegacyCacheEntries(builtin.DeterministicCacheDir()); err != nil {
		logger.Warn("legacy deterministic-cache migration failed (continuing)", "error", err)
	} else if n > 0 {
		logger.Info("migrated legacy deterministic-cache fixtures to sha256", "entries", n)
	}

	// Codemode sandbox tool (token-efficiency branch 02 leaf 02): register
	// the `codemode` builtin only when [agent.tools].codemode_enabled is on
	// (default false => tool ABSENT from the shared registry, byte-identical
	// to pre-codemode). The matching agent-side grant (unioning codemode
	// into each scoped agent's filtered allow-list) is wired below via
	// agent.RegistryConfig.CodemodeEnabled at the NewAgentRegistry site.
	applyCodemodeToolsFromConfig(c.ToolRegistry, cfg.Agent.Tools)

	// C6 tool-name validation runs in Start, after scheduler, ledger,
	// platform, and voice tools register. Those names are not in the
	// registry yet at this point. An early check here rejected a valid
	// secretary policy (schedule_*, ledger_*, inbox, voice_call).
	// msgBus (the NewComponents parameter): c.msgBus is only stored later
	// in this function, so the relay notifier takes the local directly.
	acpMgr, acpErr := applyACPFromConfig(cfg.ACP, decisionClient, msgBus)
	if acpErr != nil {
		return nil, acpErr
	}
	c.ACPManager = acpMgr
	// Dev-setup-safety audit F-02: a permissive posture auto-approves every
	// external permission request. Warn by name and consequence. Only fires
	// when ACP is enabled, so the default boot stays byte-identical.
	if acpMgr != nil && cfg.ACP.PermissionMode == "permissive" {
		logger.Warn("SECURITY: acp.permission_mode=permissive auto-approves every external permission request; set it to human, deny, or decision",
			"component", "acp",
			"permission_mode", cfg.ACP.PermissionMode)
	}
	if acpMgr != nil && acpMgr.HasDecisionClient() {
		// applyACPFromConfig stays log-free (zero-log contract); the single
		// Info line for the armed lane lives here (acp-permission-decision
		// leaf 03).
		logger.Info("acp permission decision lane armed", "threshold", cfg.ACP.DecisionThreshold)
	}
	if acpMgr != nil && acpMgr.HasPermissionRelay() {
		// One single lowercase Info line for the armed human relay (leaf 03,
		// Contract C) -- same shape as the decision-lane line above.
		logger.Info("acp human permission relay armed",
			"mode", cfg.ACP.PermissionMode,
			"escalate", cfg.ACP.DecisionEscalateToHuman,
			"timeout_s", cfg.ACP.RelayTimeout,
		)
	}
	// Slack approval channel <-> relay seams (hitl-notifications leaf 01):
	// fan the channel's notifier into the armed relay and connect the
	// interaction handler's resolve path to the manager. Both are no-ops
	// when the channel is disabled (nil) or the relay is not armed - the
	// relay's fail-closed [acp] relay_timeout stays the only timeout
	// authority and the relay semantics are untouched.
	fanSlackNotifierIntoRelay(acpMgr, c.SlackChannel)
	wireSlackResolver(c.SlackInteractions, acpMgr)
	RegisterACPTools(c.ToolRegistry, c.ACPManager)
	if gateCap != nil && acpMgr != nil {
		// CHOKEPOINT 2 RESOLUTION (jev-command-gate leaf 02, Contract C4):
		// the permission-table ask's human answer arrives through the ACP
		// relay resolve path. Match armed asks against the pending request's
		// summary (which carries the command text) at resolve time.
		//
		// Bughunt A1-4: with registerBuiltinTools threading its lazily
		// opened store back through the out-param, this branch now fires on
		// the DEFAULT boot shape (permission table configured, no decision
		// gate): before the fix gateCap stayed nil here and the resolver
		// lane never armed — asks armed but nothing resolved them.
		wireGateCaptureResolve(acpMgr, gateCap)
	}

	// External acp turn producer (acp-employees dim 3A): when the [acp]
	// kill switch armed a manager, the singleton daemon loop gets the
	// shared ACPExecutor so executor: acp agent definitions route their
	// turns through the harness. Disabled ([acp] enabled=false -> nil
	// manager): nothing is injected and the loop branch fails loudly
	// only for a spec that actually declares executor: acp.
	if acpMgr != nil && acpMgr.Enabled() {
		if exec := agent.NewACPExecutor(acpMgr); exec != nil {
			c.AgentLoop.SetACPExecutor(exec)
			logger.Info("acp executor wired into the agent loop")
		}
	}

	// Hermes gateway interop (hermes-interop leaf 02): the `hermes`
	// builtin tool when [hermes] enabled=true and the API key resolves
	// from hermes.api_key_env; nil-safe no-op otherwise.
	RegisterHermesTools(c.ToolRegistry, cfg.Hermes)

	// Register /remember tool for agents to propose improvements (Thread E)
	c.ToolRegistry.Register(builtin.NewRememberTool(".meept/improvements.md"))
	logger.Info("Registered /remember tool")

	// Register reply_to_user (leaf 11: harness-routed speak). The reply
	// carrier is injected per turn by the agent loop (agent.ReplyFuncSetter
	// seam), so the tool registers without wiring: the loop classifies each
	// run (bubble ack / notify / isolated-child error) via its SpeakRouter.
	c.ToolRegistry.Register(builtin.NewReplyToUserTool(nil))
	logger.Info("Registered reply_to_user tool")

	// Initialize code intelligence if enabled
	if cfg.CodeIntel.Enabled {
		c.initializeCodeIntel(cfg, pendingChangesRegistry, logger)
	}

	// Initialize DAP debugging support
	c.initializeDebugTools(c.ToolRegistry, c.SecurityChecker, logger)

	// Initialize calendar integration if enabled
	if cfg.Calendar.Enabled {
		c.initializeCalendar(cfg, msgBus, logger)
	}

	// Wire memvid client and task store to the main agent loop now that they're available
	if c.MemvidClient != nil {
		c.AgentLoop.SetMemvidClient(c.MemvidClient)
		logger.Debug("Wired memvid client to main agent loop")
	}
	if taskStore != nil {
		c.AgentLoop.SetTaskStore(taskStore)
		logger.Debug("Wired task store to main agent loop")
	}
	// Wire skill discovery to the main agent loop
	if c.CapabilityIndex != nil {
		c.AgentLoop.SetCapabilityIndex(c.CapabilityIndex)
		logger.Info("Agent loop configured with capability index",
			"keywords", c.CapabilityIndex.KeywordCount(),
		)
	}
	if c.SkillLoader != nil {
		c.AgentLoop.SetSkillLoader(c.SkillLoader)
		logger.Info("Agent loop configured with skill loader",
			"cache_size", c.SkillLoader.CacheSize(),
		)
	}
	// Wire MCP server awareness for system prompt context
	if c.MCPManager != nil {
		c.AgentLoop.SetMCPServerLister(func() []agent.MCPServerInfo {
			serverNames := c.MCPManager.ListServers()
			infos := make([]agent.MCPServerInfo, 0, len(serverNames))
			for _, name := range serverNames {
				info := agent.MCPServerInfo{
					Name:      name,
					Connected: c.MCPManager.IsServerConnected(name),
				}
				if client := c.MCPManager.GetClient(name); client != nil {
					info.ToolCount = len(client.ListTools())
				}
				infos = append(infos, info)
			}
			return infos
		})
		logger.Info("Agent loop configured with MCP server awareness")
	}

	// Create agent registry if multi-agent is enabled
	if cfg.MultiAgent.Enabled {

		var taskStore *task.Store
		if c.TaskRegistry != nil {
			taskStore = c.TaskRegistry.Store()
		}

		c.AgentRegistry = agent.NewAgentRegistry(agent.RegistryConfig{
			MemvidClient: c.MemvidClient,
			// PromptMasking (context-engineering leaf 03-02): task-scoped
			// loops (GetForTask/createLoop) must carry the masking config —
			// the template-loop-only wiring leaves them inert.
			PromptMasking: cfg.Agent.PromptMasking,
			// ToolDigest (context-engineering leaf 03-03): task-scoped
			// loops must carry the digest-at-entry config AND a SpillService
			// handle — the same shared service the template loop uses (the
			// single hoisted instance, issue #238), else the digest hook
			// stays inert on every dispatched turn.
			ToolDigest:      cfg.Agent.ToolDigest,
			ToolDigestSpill: spillSvc,
			TaskStore:       taskStore,
			LLMClient:       c.LLMClient,
			// Late discovery (leaf 03-agent-recall-wiring): definitions
			// seeded into the discovery tiers after boot join at first
			// dispatch. Daemon-only opt-in — test registries never rescan.
			AllowLateDiscovery: true,
			// SharedChatter: the ProviderManager when multi-provider wiring
			// is on (session-affinity/leaf-07 finding). Without it every
			// registry-built loop ran on the single default client, whose
			// requestModelOverride rejects a cross-provider WithResolvedModel --
			// alias rotation and the session-endpoint reporting seam never
			// engaged for dispatched turns (both session-affinity e2e suites
			// observed this live). Nil when no manager exists (single-provider
			// installs keep the historical single-client chain).
			SharedChatter: func() llm.Chatter {
				if pm, ok := c.LLMProvider.(*llm.ProviderManager); ok && pm != nil {
					return pm
				}
				return nil
			}(),
			Resolver:        c.LLMResolver,
			MessageBus:      msgBus,
			SecurityChecker: c.SecurityChecker,
			ToolRegistry:    c.ToolRegistry,
			ShadowManager:   c.ShadowManager,
			Logger:          logger,
			// Groups resolver (agent-groups leaf 04): loop resolution
			// records + the filterTools dispatch intersection for every
			// registry-built agent. Nil resolver is impossible here (New
			// always returns non-nil), and an empty-table resolver is the
			// no-op legacy posture (D7).
			GroupsResolver: groupsResolver,
			// Decision-log level (agent-groups leaf 04): the C2 decision
			// lines on dispatched/specialist turns honor the knob too.
			DecisionLogLevel: cfg.Security.Groups.DecisionLogLevel,
			// Codemode grant (token-efficiency branch 02 leaf 02): pass
			// [agent.tools].codemode_enabled into the registry so filterTools
			// unions the codemode tool into each scoped agent's filtered
			// allow-list when the gate is on. Default false keeps the grant
			// off (tool absent from filtered registries even if it were
			// registered elsewhere).
			CodemodeEnabled: cfg.Agent.Tools.CodemodeEnabled,
			// Meta-pair grant (bughunt agent-core F-2): pass
			// [agent.tools].dynamic_tool_exposure into the registry so
			// filterTools unions tool_search/tool_view into each scoped
			// agent's filtered registry — the row-4 hard gate's recovery
			// path must exist for the gate to be fair.
			DynamicExposureEnabled: cfg.Agent.Tools.DynamicToolExposure,
			// Hook registry inheritance: registry-built specialists must
			// enforce the same security-before-tool deny, decision gate,
			// and transform hooks as the daemon template loop.
			HookRegistry: hookRegistry,
			// PII restore lane inheritance (bughunt C19): registry-built
			// specialists/delegate children must mask provider-bound
			// context and restore [PII:*] tokens exactly like the daemon
			// template loop. Nil (feature off) = legacy hook-less behavior.
			PiiRestore: c.PiiRestoreHook,
			// Compaction config carried BEFORE loop construction so each
			// registry-built loop's ContextFirewall bakes the
			// decision-compaction lane (resolver + decision_enabled).
			Compaction:            cfg.Compaction,
			BundledAgentsPath:     resolveBundledPath("config/agents"),
			BundledPromptsPath:    resolveBundledPath("config/prompts"),
			Watchdog:              c.Watchdog,
			HallucinationDetector: c.HallucinationDetector,
			ArtifactManager:       c.ArtifactManager,
			TTSRManager:           c.TTSRManager,
			QuotaTracker:          quotaTracker,
			Queues:                cfg.Agent.Queues,
			Guards:                cfg.Agent.Guards,
			DB:                    getQueueDB(c),
			// Dedicated planner_model slot (issue #53 direction 4): the
			// registry builds the planner loop on this client when the
			// models.json5 slot resolved; nil keeps the shared chain
			// (pre-slot behavior, byte-identical). Typed-nil guard: only
			// assign when the concrete client is non-nil, so the Chatter
			// interface never carries a nil *llm.Client (the same hazard
			// json_extract guards against).
			PlannerChatter: func() llm.Chatter {
				if c.PlannerModelClient != nil {
					return c.PlannerModelClient
				}
				return nil
			}(),
			// Global supervisor_model slot (refusal-supervisor branch 03
			// leaf 01, A1/D2): registry-built specialists inherit the
			// global models.json5 supervisor_model so their
			// supervisorRefForSpec precedence matches the daemon
			// template's. Empty slot = the classifier lane serves (the
			// wiring stays silent — no-op byte-identical).
			GlobalSupervisorModel: func() string {
				if c.ModelsConfig != nil {
					return c.ModelsConfig.SupervisorModel
				}
				return ""
			}(),
			// Refusal-supervisor block (refusal-supervisor daemon wiring
			// leaf, gh #231): registry-built specialists inherit the loaded
			// [refusal_supervisor] config so the judge lane arms identically
			// to the daemon template's (the SetRefusalSupervisorConfig call
			// beside the SetGlobalSupervisorModel twin above). Zero value =
			// disabled posture; the lane's !cfg.Enabled guard keeps flag-off
			// byte-identical on every specialist turn.
			RefusalSupervisor: cfg.RefusalSupervisor,
			// Global refusal_model slot (#229 follow-up, bughunt F5 twin):
			// registry-built specialists inherit the global models.json5
			// refusal_model exactly as the SetGlobalRefusalModel mirror
			// above feeds the template loop — without it every dispatched
			// specialist's one-hop refusal fallback stayed inert even with
			// the slot configured. Empty slot = fallback off (spec
			// RefusalModel still outranks it; fallback-sorted-id behavior
			// unchanged).
			GlobalRefusalModel: func() string {
				if c.ModelsConfig != nil {
					return c.ModelsConfig.RefusalModel
				}
				return ""
			}(),
		})
		logger.Info("Agent registry initialized", "specs", len(c.AgentRegistry.ListSpecs()))

		// Steering queue wiring (steering-fix, 07-bench residual): the daemon
		// singleton template loop was constructed EARLIER in boot (above) with
		// neither WithAgentRegistry nor WithMessageQueue, so every direct-mode
		// chat turn (ChatHandler.sessionLoop -> GetOrCreateWired clone of this
		// template) ran with a nil registry and nil queue -- RunOnceWithParts'
		// per-turn queue registration guard never fired and chat.steer /
		// chat.followup failed with ErrQueueNotFound for every conversation
		// (production rig p5, runs 4-6). Late-attach the shared registry here,
		// immediately after construction: SetAgentRegistry also mints the
		// template's steering/follow-up queue, and ConfigSnapshot carries both
		// (WithAgentRegistry + queue) onto every session clone at turn time.
		// Boot-order safe: no turn can be running at this point.
		c.AgentLoop.SetAgentRegistry(c.AgentRegistry)

		// Wire tool-schema mode for task-scoped loops (chat-dispatch-ux
		// leaf 04): the registry pushes the resolved mode into the shared
		// tool registry so specialist loops inherit the same indexed
		// stubbing the primary loop gets via SetSchemaModeConfig above.
		// Must run after registry construction -- c.AgentRegistry is nil at
		// the primary-loop wiring site (components.go:1422).
		c.AgentRegistry.SetSchemaModeConfig(cfg.Agent.Tools)

		// Decision-log level (agent-groups leaf 04, T3-adjacent): the
		// security.groups.decision_log_level knob gates the C2
		// permission decision-audit lines on the PRIMARY loop's executor.
		// Session clones inherit via ConfigSnapshot's executor-level
		// wiring; registry loops get the same value through their own
		// executor construction below.
		c.AgentLoop.SetExecutorDecisionLogLevel(cfg.Security.Groups.DecisionLogLevel)

		// External acp turn producer (acp-employees dim 3A): mirror the
		// singleton loop's wiring onto the registry so executor: acp
		// roster loops (dispatcher-routed specialists) route through the
		// same shared harness manager. Per-session clones inherit it via
		// ConfigSnapshot. Disabled ([acp] off -> nil manager): no
		// injection; the loop branch fails loudly only for an executor:
		// acp spec.
		if c.ACPManager != nil && c.ACPManager.Enabled() {
			c.AgentRegistry.SetACPExecutor(agent.NewACPExecutor(c.ACPManager))
			logger.Info("acp executor wired into the agent registry")
		}

		// Backward-compat notice: if a legacy ~/.meept/agents.json5 exists,
		// warn the user that it is no longer read. One-time log per startup.
		if homeDir, err := os.UserHomeDir(); err == nil {
			legacyPath := filepath.Join(homeDir, ".meept", "agents.json5")
			if _, statErr := os.Stat(legacyPath); statErr == nil {
				logger.Warn("legacy agents.json5 is no longer read; define agents via AGENT.md files",
					"path", legacyPath,
					"hint", "move definitions to ~/.meept/agents/*/AGENT.md",
				)
			}
		}

		// Wire skill discovery to registry so all specialist agents get it
		if c.CapabilityIndex != nil {
			c.AgentRegistry.SetCapabilityIndex(c.CapabilityIndex)
		}
		if c.SkillLoader != nil {
			c.AgentRegistry.SetSkillLoader(c.SkillLoader)
		}
		// Wire learning + evolution components so dispatcher-routed
		// specialist loops record traces, skill outcomes, and patterns
		// exactly like the primary loop (WikiSkill raw layer).
		if c.TraceStore != nil {
			ts := c.TraceStore
			c.AgentRegistry.SetTraceWriter(
				agent.NewTraceStoreWriter(func(p agent.TraceRecordPayload) (string, error) {
					return traceStorePersist(ts, p)
				}),
			)
		}
		if c.SkillUsageTracker != nil {
			c.AgentRegistry.SetUsageTracker(&skillUsageTrackerAdapter{tracker: c.SkillUsageTracker})
		}
		if c.LearningPipeline != nil {
			c.AgentRegistry.SetLearningPipeline(&learningPipelineAdapter{pipeline: c.LearningPipeline})
		}

		// Build capabilities map from agent specs and skill metadata
		capBuilder := agent.NewCapabilitiesBuilder(c.SkillIndex, logger.With("component", "capabilities-builder"))
		if c.CapabilityIndex != nil {
			// Branch 01 #103 / C1: give the builder the shared capability index so
			// a turn-boundary refreshIfNeeded() can reuse CapabilityIndex.Rebuild
			// to re-derive the capability map after a mid-session skill write.
			// Without it the refresh re-scans the skill index but cannot update the
			// capability matching (a no-op beyond the skill index).
			capBuilder.WithCapabilityIndex(c.CapabilityIndex)
		}
		// Wire the refresh-capable builder onto the main loop so each per-turn
		// prompt build (assembleSystemPrompt -> SetCapabilitiesBuilder) settles a
		// dirty skill index. No-ops unless c.SkillIndex is non-nil (discovery
		// succeeded); a loop without skills keeps the default inert refresh.
		if c.SkillIndex != nil && c.AgentLoop != nil {
			c.AgentLoop.SetCapabilitiesBuilder(capBuilder)
			logger.Info("Agent loop wired with skill-index refresh builder",
				"component", "capabilities-builder",
			)
		}
		capMap, err := capBuilder.Build(c.AgentRegistry.ListSpecs())
		if err != nil {
			logger.Warn("Failed to build capabilities map", "error", err)
		} else {
			c.CapabilitiesMap = capMap
			c.AgentRegistry.SetCapabilitiesMap(capMap)
			logger.Info("Capabilities map built",
				"agents", capMap.Count(),
				"intent_types", len(capMap.AllIntentTypes()),
				"keywords", len(capMap.AllKeywords()),
			)
		}

		// Create capability matcher for fast routing
		var capMatcher *agent.CapabilityMatcher
		if cfg.Agents.CapabilityMatchEnabled && c.CapabilitiesMap != nil {
			capMatcher = agent.NewCapabilityMatcher(agent.CapabilityMatcherConfig{
				CapabilitiesMap: c.CapabilitiesMap,
				CapabilityIndex: c.CapabilityIndex,
				Logger:          logger.With("component", "capability-matcher"),
			})
			if c.CapabilityIndex != nil {
				logger.Debug("Capability matcher initialized with capability index",
					"keywords", c.CapabilityIndex.KeywordCount(),
				)
			} else {
				logger.Debug("Capability matcher initialized without capability index")
			}
		} else if !cfg.Agents.CapabilityMatchEnabled {
			logger.Info("Capability matcher disabled by config (agents.capability_match_enabled=false) -- using LLM classifier + keyword table fallback")
		}

		// Create dispatcher with capability matcher
		c.Dispatcher = agent.NewDispatcher(agent.DispatcherConfig{
			Registry:              c.AgentRegistry,
			MemvidClient:          c.MemvidClient,
			PiiMask:               c.PiiRestoreHook,
			MemoryMgr:             c.MemoryManager,
			TaskStore:             taskStore,
			TaskRegistry:          c.TaskRegistry,
			AmendmentManager:      c.AmendmentMgr,
			SkillRegistry:         c.SkillRegistry,
			SkillExecutor:         c.SkillExecutor,
			TemplateRegistry:      c.TemplateRegistry,
			Logger:                logger.With("component", "dispatcher"),
			CapabilityMatcher:     capMatcher,
			LLMClient:             c.LLMClient,
			ClassifierClient:      c.ClassifierClient,
			ClassifierModelConfig: c.ClassifierModelConfig,
			// Alias failover (leaf 03 of classifier-reliability): rotate the
			// classifier alias chain on classification failures.
			Resolver:           c.LLMResolver,
			ClassifierAlias:    c.ModelsConfig.ClassifierModel,
			ClassifierModel:    c.ModelsConfig.ClassifierModel,
			ClassifierTimeout:  15 * time.Second, // Generous timeout for classifier; avoids cascade to weak keyword fallback.
			SessionMaxAge:      30 * time.Minute,
			AmbiguityThreshold: cfg.Orchestrator.AmbiguityThreshold,
			// Classifier fail-fast (classifier-observability leaf 02):
			// honest primary-classifier errors for testing when enabled.
			ClassifierFailFast: cfg.Orchestrator.ClassifierFailFast,
			// Stage-0 embedding prefilter (classifier-observability
			// follow-up): direct-route confident inputs without the
			// analyzer + router LLM calls.
			PrefilterConfig: cfg.Orchestrator.Prefilter,
			// One-way session-state upgrade to quickplan (docs/plans/
			// quickplan-session-upgrade/): default off.
			SessionStateUpgrade: cfg.Orchestrator.Classifier.SessionStateUpgrade,
		})
		// Trivial fast lane (04-clutter/02, F-ORCH-5):
		// orchestrator.trivial_fast_lane defaults true; the setter is
		// the config mirror (the lane's classifier latch is inverted so
		// the zero value is already on -- this call only matters to turn
		// it OFF for byte-identical legacy routing).
		c.Dispatcher.SetTrivialFastLane(cfg.Orchestrator.TrivialFastLane)

		// Session drift detector (issue #41): watches the per-session
		// intent-embedding sequence fed by the prefilter's Door-1 path.
		// Default off, log-only -- the detector is constructed only when
		// config enables it, and the dispatcher treats the signal as
		// observational.
		if cfg.Orchestrator.SessionDrift.Enabled {
			drift := agent.NewSessionDriftDetector(cfg.Orchestrator.SessionDrift, logger.With("component", "session-drift"))
			if drift.Enabled() {
				c.Dispatcher.SetDriftDetector(drift)
				logger.Info("session drift detector enabled (log-only)",
					"window", drift.WindowSize(),
					"threshold", drift.Threshold(),
				)
			}
		}

		// Tool-failure burst detector (issue #43): watches the
		// per-session dispatch outcome stream resolved by the
		// re-route detector in recordDispatch. Default off,
		// log-only. Blocked on real outcome data from the outcome
		// loop (#40) before its signal is trusted.
		// F29: held in a var so the tactical task-failure path can be
		// wired further down, after the scheduler is constructed.
		var burstDetector *metrics.BurstDetector
		if cfg.Orchestrator.BurstDetection.Enabled {
			burst := metrics.NewBurstDetector(metrics.BurstDetectionConfig{
				Enabled:    cfg.Orchestrator.BurstDetection.Enabled,
				WindowSize: cfg.Orchestrator.BurstDetection.WindowSize,
				Threshold:  cfg.Orchestrator.BurstDetection.Threshold,
				LogOnly:    cfg.Orchestrator.BurstDetection.LogOnly,
			}, logger.With("component", "burst-detector"))
			if burst.Enabled() {
				c.Dispatcher.SetBurstDetector(burst)
				burstDetector = burst
				logger.Info("tool-failure burst detector enabled (log-only)",
					"window", burst.WindowSize(),
					"threshold", burst.Threshold(),
				)
			}
		}

		logger.Info("Dispatcher initialized", "has_capability_matcher", capMatcher != nil)

		// Wire thread router for thread-based context partitioning.
		// The ThreadRouter needs a ThreadRoutable (session.Store satisfies it)
		// to perform silent migration and thread lookups.
		if c.SessionStore != nil {
			threadRouter := agent.NewThreadRouter(
				agent.WithThreadRouterSessionStore(c.SessionStore),
				agent.WithThreadRouterLogger(logger.With("component", "thread-router")),
			)
			c.Dispatcher.SetThreadRouter(threadRouter)
			logger.Info("ThreadRouter wired to dispatcher")
		}

		// Wire session store onto the dispatcher so RouteToAgent can look
		// up a session's project_path. The loop manager is wired below in
		// wireAgentLoopManager (which constructs c.AgentLoopManager); the
		// SetAgentLoopManager call happens there alongside the ChatHandler
		// wiring. Here we only wire what is available now.
		if c.SessionStore != nil {
			c.Dispatcher.SetSessionStore(c.SessionStore)
		}
		// daemon.default_working_dir is the documented last resort, consulted
		// only after the session's own binding (worktree > project >
		// detection-context CWD) comes up empty. There is no global
		// active-project fallback: projects are scoped per session. Empty
		// (the default) keeps the actionable ErrNoWorkingDir.
		c.Dispatcher.SetDefaultWorkingDir(cfg.Daemon.DefaultWorkingDir)

		// Wire the multiuser bit for memory-scope resolution (leaf
		// 03-agent-recall-wiring, Flag 3 fail-closed).
		c.Dispatcher.SetMultiUserScopeEnabled(cfg.MultiUser.Enabled)

		// Register platform tools now that agent registry is available.
		// Inter-agent messaging (send_agent_message, inbox) is wired later,
		// after EmployeeMessageStore exists. Calling it here no-ops and the
		// tools never register.
		registerPlatformTools(c.ToolRegistry, c.AgentRegistry, c.StatusHandler, c.MCPManager, msgBus, logger)

		// Register template tools if template registry is available
		registerTemplateTools(c.ToolRegistry, c.TemplateRegistry, logger)

		// Create chat handler with dispatcher for multi-agent routing
		c.ChatHandler = agent.NewChatHandler(c.AgentLoop, c.Dispatcher, msgBus, logger)

		// Wire the notification publisher (Plan 4.3 finding: the field was
		// settable but never wired, so every publishNotification call was a
		// silent no-op). Same adapter the agent loop uses.
		if c.NotificationEmitter != nil {
			c.ChatHandler.SetNotificationPublisher(&notificationAdapter{emitter: c.NotificationEmitter})
		}

		// Legacy sync chat opt-in (async-turn-migration leaf 07): the
		// default is async-everywhere -- chat.submit acks immediately and
		// results arrive via turn.terminal. Only an explicit
		// orchestrator.sync_chat_enabled=true makes task-dispatched turns
		// block the chat RPC again (stall-based ceiling, stub possible).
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
		// turns and auto-resume at the reset time. The watcher starts with
		// the handler (ChatHandler.Start).
		c.ChatHandler.SetQuotaResumeConfig(cfg.LLM.QuotaRetry.MaxWait)

		// Park-event bus (tree 03 leaf 04, D9): the chat-side quota watcher
		// publishes its park/resume events on the EXISTING agent.quota_wait
		// topic -- the same ParkTurnEvent the throttle parker emits below --
		// so the TUI/GUI agents-tab wait labels see every parked turn class.
		if c.ChatHandler.QuotaResumeWatcher() != nil {
			c.ChatHandler.QuotaResumeWatcher().SetParkEventBus(msgBus)
		}
		// Budget-park persistence + events (F5, tree 04 leaf 04): the
		// budget watcher's parked chat turns persist under kind=chat,
		// owner "budget" (C-K1 identity — disjoint from the quota
		// watcher's and throttle parker's rows on the same kind), and its
		// park/resume lifecycle publishes on the same agent.quota_wait
		// topic with class "budget". Wired before ChatHandler.Start
		// (below) re-arms persisted turns. Nil-safe: no ParkStore keeps
		// the memory-only behaviour; no watcher (budget unconfigured) is
		// a no-op.
		if bw := c.ChatHandler.BudgetResumeWatcher(); bw != nil {
			bw.SetParkEventBus(msgBus)
			if c.ParkStore != nil {
				bw.SetParkPersistence(c.ParkStore, agent.ParkKindChat)
				bw.SetPersistenceOwner(agent.ParkOwnerBudget)
			}
			// C-A2 (tree 20261110 leaf 02): opt-in queue park backend
			// for the budget watcher's own persistence path.
			if be := c.parkQueueBackend(agent.ParkKindChat, agent.ParkOwnerBudget); be != nil {
				bw.SetParkBackend(be)
			}
		}
		// Parked-turn persistence (chat kind): quota-parked chat turns
		// survive restarts and auto-resume on the next boot. Nil-safe
		// when the park store is absent (memory-only fallback).
		if c.ParkStore != nil && c.ChatHandler.QuotaResumeWatcher() != nil {
			c.ChatHandler.QuotaResumeWatcher().SetParkPersistence(c.ParkStore)
			// C-K1 (tree 04 leaf 01): the quota watcher's rows are stamped
			// owner "quota-watcher" and its restart re-arm loads ONLY its
			// own rows — the chat kind is shared with the throttle parker
			// below (C1 double-execution), owner scoping is the partition.
			c.ChatHandler.QuotaResumeWatcher().SetPersistenceOwner(agent.ParkOwnerQuotaWatcher)
			// C-A2 (tree 20261110 leaf 02): opt-in queue park backend —
			// when [parking] queue_backend is on, quota parks persist as
			// parked_turn queue jobs (the backend REPLACES the store path;
			// the ParkStore above still derives park keys). Flag off =
			// no SetBackend call = byte-identical sqlite path.
			if be := c.parkQueueBackend(agent.ParkKindChat, agent.ParkOwnerQuotaWatcher); be != nil {
				c.ChatHandler.QuotaResumeWatcher().SetParkBackend(be)
			}
		}

		// Throttle parking (llm-resilience-forest tree 03 leaf 02, D4/D8):
		// the loop parks ThrottleBackoffError turns on a TurnParker whose
		// resume callback routes by class (throttle → loop resume; other
		// classes → the handler's fallback). MaxWait mirrors the quota
		// deferral cap; the failure-policy schedule comes from
		// llm.failure_policy (installed below alongside the retry knobs).
		// The parker's park/resume/give-up events publish on the same
		// agent.quota_wait topic (leaf 04 SetParkEventBus wiring).
		throttleParker := agent.NewTurnParker(logger, nil, cfg.LLM.QuotaRetry.MaxWait)
		throttleParker.SetPollInterval(cfg.LLM.QuotaRetry.DeferCheckInterval)
		throttleParker.SetParkEventBus(msgBus)
		// AUDIT FIX C2 (bughunt 2026-09-03): the parker was wired but never
		// Started -- Park() only appends, resume happens solely in the ticker
		// goroutine Start() spawns, so every parked throttle turn sat forever
		// (dropped at shutdown) while the caller saw ("", nil) success.
		// Start here with the wiring ctx, mirroring goalTurnParker.Start.
		//
		// The resume callback is nil at this point (SetThrottleParker below
		// installs the class router), and Start no-ops silently when the
		// callback is nil (parked_turn.go) -- so start AFTER wiring.
		// Parked-turn persistence: the chat parker's rows are scoped
		// kind=chat in parks.db. Wired before Start (below) so the first
		// Start re-arms chat turns parked before this boot. Nil-safe:
		// when the park store failed to open, parking stays memory-only.
		if c.ParkStore != nil {
			throttleParker.SetParkPersistence(c.ParkStore, agent.ParkKindChat)
			// C-K1 (tree 04 leaf 01): owner "throttle" — the throttle
			// parker shares ParkKindChat with the quota watcher's inner
			// parker; the owner column partitions the re-arm so a quota
			// row can never re-enter this parker (and vice versa). Wired
			// before Start (re-arm happens in Start).
			throttleParker.SetPersistenceOwner(agent.ParkOwnerThrottle)
		}
		// C-A2 (tree 20261110 leaf 02): opt-in queue park backend for the
		// throttle parker (same owner partition over the queue rows).
		if be := c.parkQueueBackend(agent.ParkKindChat, agent.ParkOwnerThrottle); be != nil {
			throttleParker.SetBackend(be)
		}
		c.ChatHandler.SetThrottleParker(throttleParker)
		throttleParker.Start(c.ctx)
		agent.SetFailurePolicyDefaults(llm.FailurePolicyConfig{
			Horizon:                cfg.LLM.FailurePolicy.Horizon,
			BaseThrottle:           cfg.LLM.FailurePolicy.BaseThrottle,
			BaseQuota402Extra:      cfg.LLM.FailurePolicy.BaseQuota402Extra,
			PollFloor:              cfg.LLM.FailurePolicy.PollFloor,
			ShortRetries:           cfg.LLM.FailurePolicy.ShortRetries,
			PacingEnabled:          cfg.LLM.FailurePolicy.Pacing.Enabled,
			PacingTarget429PerHour: cfg.LLM.FailurePolicy.Pacing.Target429PerHour,
			PacingMinInterval:      cfg.LLM.FailurePolicy.Pacing.MinInterval,
			PacingMaxInterval:      cfg.LLM.FailurePolicy.Pacing.MaxInterval,
		})
		logger.Info("ChatHandler initialized with dispatcher")

		// Subscribe to dispatcher.stats requests. This is the bus surface for
		// external clients: an MCP/CLI client publishes {"topic":
		// "dispatcher.stats"} via the "bus.publish" RPC (server.go) and gets
		// the response on "dispatcher.stats.result". The in-process chat path
		// ("show me dispatcher stats") uses handleStatsQuery directly
		// (dispatcher.go handlePlatformIntrospection) and does not go
		// through the bus. Not a dead listener -- do not remove.
		statsSub := msgBus.Subscribe("dispatcher-stats-handler", "dispatcher.stats")
		go func() {
			for {
				select {
				case <-c.ctx.Done():
					msgBus.Unsubscribe(statsSub)
					return
				case msg, ok := <-statsSub.Channel:
					if !ok {
						return
					}
					stats := c.Dispatcher.GetStats()
					payload, _ := json.Marshal(&stats)
					resp := &models.BusMessage{
						ID:        msg.ID + "-response",
						Type:      models.MessageTypeResponse,
						Topic:     "dispatcher.stats.result",
						Source:    "dispatcher-stats-handler",
						Timestamp: time.Now().UTC(),
						Payload:   payload,
						ReplyTo:   msg.ID,
					}
					msgBus.Publish("dispatcher.stats.result", resp)
				}
			}
		}()

		// Create orchestrator components if task registry and queue are available
		if c.TaskRegistry != nil && c.Queue != nil {
			stepStore := c.TaskRegistry.StepStore()
			orchTaskStore := c.TaskRegistry.Store()

			// Pair manager for the strategic planner's spec_pair flow. The
			// collab engine below builds its own collabPairMgr later in this
			// block, but strategic pair sessions (compound intent →
			// spec_pair mode) need one wired HERE -- without it
			// planPairSession returns "pair manager not configured", which
			// used to silently degrade compound requests to a chat-default
			// fallback step (e2e T1 misroute, 2026-09-10). A dedicated
			// instance is correct: sessions are keyed by task and this
			// manager only sees orchestrator-created pair sessions.
			strategicPairMgr := agent.NewPairManager(agent.PairManagerConfig{
				Registry:  c.AgentRegistry,
				TaskStore: orchTaskStore,
				StepStore: stepStore,
				Bus:       msgBus,
				Logger:    logger.With("component", "strategic-pair-manager"),
			})

			strategicPlanner := agent.NewStrategicPlanner(agent.StrategicPlannerConfig{
				Registry:       c.AgentRegistry,
				TaskStore:      orchTaskStore,
				StepStore:      stepStore,
				Bus:            msgBus,
				Logger:         logger.With("component", "strategic"),
				PairManager:    strategicPairMgr,
				MaxPlanSteps:   cfg.Orchestrator.MaxPlanSteps,
				PlannerTimeout: time.Duration(cfg.Orchestrator.PlannerTimeout) * time.Second,
				// Approval gate threshold (06-planning/03): operator-
				// configurable; 0 disables the gate (the planner no longer
				// clamps 0 back to the default).
				ApprovalStepThreshold: cfg.Orchestrator.TaskApprovalStepThreshold,
				InterviewAmbiguity:    cfg.Orchestrator.InterviewAmbiguityThreshold,
				TemplateLoader:        agent.NewDaemonPlannerTemplateLoader("config/prompts"),
			})
			// Tool-hint validation (issue #58 capability 3): gate the
			// planner's tool_hint passthrough on the real tool registry.
			// A hint the planner hallucinates (e.g. a fabricated tool name)
			// previously routed nowhere useful; dropping it lets the
			// executor's tool-hint table pick. Nil registry → validation
			// stays off (legacy behavior).
			if c.ToolRegistry != nil {
				names := make(map[string]bool)
				for _, n := range c.ToolRegistry.Names() {
					names[n] = true
				}
				strategicPlanner.SetValidToolNames(names)
			}
			if c.PiiRestoreHook != nil {
				strategicPlanner.SetPiiMaskHook(c.PiiRestoreHook)
			}

			reviewManager := agent.NewReviewManager(agent.ReviewManagerConfig{
				Registry:  c.AgentRegistry,
				StepStore: stepStore,
				TaskStore: orchTaskStore,
				Bus:       msgBus,
				Logger:    logger.With("component", "review"),
				Policy:    agent.ReviewPolicyFromConfig(cfg.Agent.Review),
				// #137: the reviewer lane resolves the step's session workdir
				// through this store (resolveStepWorkingDir). Without it the
				// resolver returns ("", none) on every real review and the
				// workdir inheritance ships only in tests. Same store the
				// TacticalScheduler takes just below.
				SessionStore: c.SessionStore,
			})
			c.ReviewManager = reviewManager
			// #137: the reviewer lane resolves the step's session workdir
			// through this store (resolveStepWorkingDir). Without it the
			// resolver returns ("", none) on every real review and the
			// workdir inheritance shipped only in tests
			// (review_workdir_test.go injects the store). Late-armed via
			// the setter, the same pattern the TacticalScheduler uses
			// just below — the store handle is fully built by this point.
			reviewManager.SetSessionStore(c.SessionStore)
			// C3 blame wiring (leaf 02-trace-stamping): the review emitter
			// resolves reviewed_model_id through Store.ResolveReviewedModel
			// off the step-scoped trace. Late-armed: MetricsStore is built
			// earlier in boot (degrading to nil when its open fails) and
			// this block composes the manager. Nil store => the payload
			// keeps the configured model ref (fallback-only posture).
			reviewManager.SetMetricsStore(c.MetricsStore)

			// L6 (owner ruling 2026-11-27): the non-step review producers
			// publish their verdicts through the same collector lane as
			// the step review. The registry seam propagates to every
			// loop's adversarial verification hook; the strategic pair
			// manager emits its round reviews (collabPairMgr is wired at
			// its own construction site below).
			strategicPairMgr.SetReviewVerdictEmitter(reviewManager)
			c.AgentRegistry.SetReviewVerdictEmitter(reviewManager)

			// Create escalation manager for automatic re-planning on failures
			c.EscalationManager = agent.NewEscalationManager(agent.EscalationManagerConfig{
				Config:    agent.DefaultEscalationConfig(),
				Planner:   strategicPlanner,
				TaskStore: orchTaskStore,
				// Failed-step errors feed the failure-aware replan
				// context (issue #58 capability 2).
				StepStore: stepStore,
				Bus:       msgBus,
				Logger:    logger.With("component", "escalation"),
			})
			logger.Info("Escalation manager initialized")

			// Claim-vs-evidence validation (e2e run 7, 2026-09-11 rkl3Th):
			// the TacticalScheduler's ValidateStep gate has existed since
			// its introduction but was never WIRED -- ValidatorManager was
			// constructed nowhere in the daemon, so fabricated evidence in
			// step results passed silently. A step-scoped filesystem
			// validator constrained to the session's project root turns the
			// gate on: any file_exists/file_hash evidence in a code-hinted
			// step must resolve on disk. Bounded: paths outside the project
			// are REJECTED as evidence, not followed.
			// The manager's tool-hint table (code/file_write/file_read →
			// filesystem validator, shell → shell validator, …) comes from
			// validator.NewValidatorManager; the filesystem validator
			// checks evidence subjects against the REAL filesystem, so a
			// fabricated file_exists (run 7) fails the gate unless the
			// artifact exists. Relative evidence paths resolve against the
			// validator process working directory -- scratch-daemon runs
			// set this to the project dir, so step-relative paths check
			// the right tree.
			c.ValidatorManager = validator.NewValidatorManagerWithLogger(
				logger.With("component", "step-validator"))

			tacticalScheduler := agent.NewTacticalScheduler(agent.TacticalSchedulerConfig{
				StepStore:           stepStore,
				TaskStore:           orchTaskStore,
				Queue:               c.Queue,
				Registry:            c.AgentRegistry,
				Bus:                 msgBus,
				Logger:              logger.With("component", "tactical"),
				ReviewManager:       reviewManager,
				EscalationManager:   c.EscalationManager,
				ValidatorManager:    c.ValidatorManager,
				MaxHandoffSteps:     cfg.Orchestrator.MaxHandoffSteps,
				HandoffUseAmendment: cfg.Orchestrator.HandoffUseAmendment,
				AmendmentManager:    c.AmendmentMgr,
				// HI-1 (plan 20261218-review-hardening): operator mirror of
				// agent.completion_strict (default true) onto the D1/D2
				// strict completion semantics in OnJobCompleted.
				CompletionStrict: &cfg.Agent.CompletionStrict,
			})
			// Interactive stamp origin lookup (tree 04 leaf 02, D11).
			tacticalScheduler.SetSessionStore(c.SessionStore)

			// Bounded retry ticker for semaphore-blocked steps
			// (usability 02-routing/04 T2, W12/F-ORCH-28): every
			// reschedule caller is event-driven, so a wave that blocks
			// with no in-flight steps never retries. The sweep fires
			// only for EXECUTING tasks (C7 exempt states stay inert).
			// orchestrator.step_retry_interval (default 15s; 0 disables).
			if cfg.Orchestrator.StepRetryInterval > 0 {
				tacticalScheduler.SetStepRetryInterval(time.Duration(cfg.Orchestrator.StepRetryInterval) * time.Second)
			}

			// Output-filter chain (output-filters tree, leaf 04): built
			// from the daemon config snapshot and wired ONLY when
			// output_filters.enabled -- a disabled config leaves the
			// completion path byte-identical to the pre-filter behavior.
			// Also wires the filter-retry cap source from the same config.
			wireOutputFilterChain(c, cfg, tacticalScheduler, logger.With("component", "tactical"))

			// F29 (2026-09-17 bughunt): the tactical task-failure path
			// must also feed the burst detector -- hard failures mark
			// dispatch_log 'failed_replan' directly and never pass
			// through the dispatcher's Signal-A ok/corrected resolution,
			// so without this wiring real failure bursts were invisible
			// to the detector. Log-only end to end.
			if burstDetector != nil {
				tacticalScheduler.SetBurstDetector(burstDetector)
			}

			// Context-window provider (allotment tree leaf 02): resolves an
			// executor agent's model to its configured context limit so
			// ScheduleReadySteps can split oversized ready waves into
			// allotment-sized continuation batches. agentID -> model ref
			// mirrors the registry's model selection (explicit spec.Model
			// wins, then the default model ref); resolution to a number is
			// the resolver's ResolveRef -> ModelConfig.ContextLimit. Fully
			// nil-safe: unknown ref / resolver absent / window unknown all
			// yield 0 = legacy (non-batched) scheduling.
			tacticalScheduler.SetContextWindowProvider(func(agentID string) int {
				resolver := c.LLMResolver
				if resolver == nil {
					return 0
				}
				ref := ""
				if c.AgentRegistry != nil {
					if spec, ok := c.AgentRegistry.GetSpec(agentID); ok {
						ref = spec.Model
					}
				}
				if ref == "" && c.ModelsConfig != nil {
					ref = c.ModelsConfig.Model // default model ref fallback
				}
				if ref == "" {
					return 0
				}
				if mc := resolver.ResolveRef(ref); mc != nil {
					return mc.ContextLimit
				}
				return 0
			})

			// Quota-health producer (agent-routing tree leaf 02 deferred
			// follow-up): feeds TacticalScheduler.selectAgent's advisory
			// routing.warning with real Resolver state. Agent→model mirrors
			// the context-window provider above (explicit spec.Model wins,
			// then the agent's own alias via modelRefForAgent's precedence,
			// else the default model ref); the adapter itself is nil-safe so
			// an absent resolver or unknown agent leaves routing untouched.
			tacticalScheduler.SetAgentHealthSource(agent.NewAgentHealthAdapter(
				func(agentID string) (agent.AgentModelBinding, bool) {
					return agentModelBindingFor(c.LLMResolver, c.AgentRegistry, c.ModelsConfig, agentID)
				},
				c.LLMResolver,
			))

			// Create bus pair orchestrator for channel-based agent pairing (Option C)
			busPairOrchestrator := agent.NewPairOrchestrator(agent.PairOrchestratorDeps{
				Registry: c.AgentRegistry,
				Bus:      msgBus,
				Logger:   logger.With("component", "bus-pair-orchestrator"),
			})

			// Create collaboration engine with pair programming and differential drivers
			collabPairMgr := agent.NewPairManager(agent.PairManagerConfig{
				Registry:  c.AgentRegistry,
				TaskStore: orchTaskStore,
				StepStore: stepStore,
				Bus:       msgBus,
				Logger:    logger.With("component", "collab-pair-manager"),
			})
			// L6: collab pair rounds emit verdicts like the strategic lane.
			collabPairMgr.SetReviewVerdictEmitter(reviewManager)

			collabWorkspace := agent.NewWorkspaceManager(agent.DefaultWorkspaceConfig(), logger.With("component", "collab-workspace"))

			collabEngine := agent.NewCollaborationEngine(agent.CollaborationEngineDeps{
				Bus:         msgBus,
				Registry:    c.AgentRegistry,
				Workspaces:  collabWorkspace,
				PairManager: collabPairMgr,
				Logger:      logger.With("component", "collaboration-engine"),
			})
			collabEngine.RegisterMode("pair_programming", agent.NewPairProgrammingDriver(agent.PairProgrammingDriverDeps{
				Registry:  c.AgentRegistry,
				Workspace: collabWorkspace,
				Bus:       msgBus,
				Logger:    logger.With("component", "pair-programming-driver"),
				Handoff:   newCollabHandoffBoundary(cfg, c.TaintTracker, logger),
			}))
			collabEngine.RegisterMode("differential", agent.NewDifferentialDriver(agent.DifferentialDriverDeps{
				Registry:    c.AgentRegistry,
				Workspace:   collabWorkspace,
				PairManager: collabPairMgr,
				Bus:         msgBus,
				Logger:      logger.With("component", "differential-driver"),
				Handoff:     newCollabHandoffBoundary(cfg, c.TaintTracker, logger),
			}))
			collabEngine.RegisterMode("team_parallel", agent.NewParallelTeamDriver(agent.ParallelTeamDriverDeps{
				Registry:    c.AgentRegistry,
				Workspace:   collabWorkspace,
				PairManager: collabPairMgr,
				Bus:         msgBus,
				Logger:      logger.With("component", "parallel-team-driver"),
				Handoff:     newCollabHandoffBoundary(cfg, c.TaintTracker, logger),
			}))
			c.CollaborationEngine = collabEngine
			logger.Info("Collaboration engine initialized", "modes", "pair_programming,differential,team_parallel")

			// Wire collaboration engine into chat handler for IntentCollaborate routing
			if c.ChatHandler != nil {
				c.ChatHandler.SetCollaborationEngine(collabEngine)
			}

			// Create team orchestrator for N-agent parallel team sessions
			teamOrch := agent.NewTeamOrchestrator(agent.TeamOrchestratorDeps{
				CollabEngine: collabEngine,
				Bus:          msgBus,
				Logger:       logger.With("component", "team-orchestrator"),
			})
			c.TeamOrchestrator = teamOrch

			// Create Ralph loop for automatic replanning on incomplete tasks
			ralphLoopCfg := agent.DefaultRalphLoopConfig()
			ralphLoopCfg.MaxReplanExtensions = cfg.Orchestrator.MaxReplanExtensions
			ralphLoop := agent.NewRalphLoop(ralphLoopCfg, nil, c.TaskStore, c.StepStore, c.PlanManager, msgBus, logger.With("component", "ralph-loop"))
			c.RalphLoop = ralphLoop

			c.Orchestrator = agent.NewOrchestrator(agent.OrchestratorDeps{
				Strategic:           strategicPlanner,
				Tactical:            tacticalScheduler,
				BusPairOrchestrator: busPairOrchestrator,
				CollaborationEngine: collabEngine,
				RalphLoop:           ralphLoop,
				Bus:                 msgBus,
				Logger:              logger.With("component", "orchestrator"),
				FenceChecker:        c.FenceChecker,
				Registry:            c.AgentRegistry,
				TemplateReg:         agent.NewDaemonPlannerTemplateLoader("config/prompts"),
				StepStore:           stepStore,
			})

			// Wire the structured handoff path: when the orchestrator has its
			// handoff dependencies (templateReg + registry), install the callback
			// that replaces the tactical scheduler's legacy 500-char truncation.
			// HandoffPropagator() returns nil when deps are missing; the tactical
			// scheduler then falls back to its built-in legacy path.
			if handoffFn := c.Orchestrator.HandoffPropagator(); handoffFn != nil {
				tacticalScheduler.SetHandoffPropagator(handoffFn)
				logger.Info("Structured handoff propagation enabled")
			} else {
				logger.Warn("Structured handoff disabled; using legacy 500-char truncation",
					"reason", "orchestrator handoff deps not wired (templateReg or registry is nil)")
			}

			// Wire planPhaseSink: persists phase declarations produced by the
			// multi-phase planner into the plan store. Converts PlanPhaseSpec
			// → plan.PlanPhase and calls CreatePhase for each.
			if c.PlanManager != nil {
				strategicPlanner.SetPlanPhaseSink(func(taskID string, phases []agent.PlanPhaseSpec) {
					for i, p := range phases {
						phaseRecord := plan.NewPlanPhase(taskID, p.Name, i, len(p.Steps))
						// Populate produces/consumes artifacts. agent.Artifact
						// is a type alias for plan.Artifact, so this assignment
						// is zero-cost.
						phaseRecord.Produces = p.Produces
						phaseRecord.Consumes = p.Consumes
						if err := c.PlanManager.CreatePhase(context.Background(), phaseRecord); err != nil {
							logger.Warn("planPhaseSink: failed to persist phase",
								"task_id", taskID,
								"phase", p.Name,
								"error", err,
							)
						}
					}
				})
			}

			logger.Info("Orchestrator initialized with strategic and tactical layers")

			// Register collaboration tools (workspace_yield and initiate_collaboration)
			registerCollaborationTools(c.ToolRegistry, collabEngine, logger)

			// Register team tools with preset support
			registerTeamTools(c.ToolRegistry, teamOrch, msgBus, logger, c.getDispatchSubmitter)
		}
	}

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

// registerConfigSyncReloadHooks wires reload hooks on the ConfigSyncer so
// that runtime components react to config changes pulled from the git repo.
//
// Hooks fire asynchronously in the ConfigSyncer's pull goroutine after a
// successful merge. Each hook receives the commit hash that introduced the
// change. Hooks are nil-guarded at the component level: if a component was
// never constructed (e.g. MCP disabled), the hook logs and returns nil.
//
// Scope: full hot-reload of every component is out of scope for T5.7. The
// hooks registered here cover the high-value, low-risk cases:
//   - mcp_servers.json5: re-read from disk and call MCPManager.Reload
//   - meept.json5:      log a warning (full daemon reconfiguration requires restart)
//   - models.json5:     log a warning (LLMResolver has no Reload method)
//   - backup.json5:     log a warning (BackupScheduler reads config at start)
func registerConfigSyncReloadHooks(c *Components, syncer *config.ConfigSyncer, dataDir string, logger *slog.Logger) {
	// MCP servers: full reload via MCPManager.Reload.
	syncer.RegisterReloadHook("mcp_servers.json5", func(commitHash string) error {
		if c.MCPManager == nil {
			logger.Debug("config sync: mcp_servers.json5 changed but MCPManager is nil; skipping reload")
			return nil
		}
		mcpPath := filepath.Join(dataDir, "mcp_servers.json5")
		mcpCfg, err := config.LoadMCPConfig(mcpPath)
		if err != nil {
			return fmt.Errorf("reload mcp_servers.json5: %w", err)
		}
		if err := c.MCPManager.Reload(context.Background(), mcpCfg.Servers); err != nil {
			return fmt.Errorf("reload mcp_servers.json5: manager reload failed: %w", err)
		}
		logger.Info("config sync: hot-reloaded MCP servers",
			"commit", commitHash, "servers", len(mcpCfg.Servers))
		return nil
	})

	// meept.json5 (main daemon config): full hot-reload is out of scope.
	// Surface a prominent warning so the operator knows a restart is needed.
	syncer.RegisterReloadHook("meept.json5", func(commitHash string) error {
		logger.Warn("config sync: meept.json5 changed on disk; daemon restart required for full effect",
			"commit", commitHash)
		return nil
	})

	// models.json5: LLMResolver has no Reload method. Surface a warning.
	syncer.RegisterReloadHook("models.json5", func(commitHash string) error {
		logger.Warn("config sync: models.json5 changed on disk; daemon restart required for LLM resolver to pick up changes",
			"commit", commitHash)
		return nil
	})

	// backup.json5: BackupScheduler reads config at construction time.
	// Surface a warning.
	syncer.RegisterReloadHook("backup.json5", func(commitHash string) error {
		logger.Warn("config sync: backup config changed on disk; daemon restart required for backup scheduler to pick up changes",
			"commit", commitHash)
		return nil
	})
}

// Start starts all components that need background processing.
// D15 FIX: Tracks started handlers and rolls them back on error.
func (c *Components) Start(ctx context.Context) error {
	var startedHandlers []string
	started := false // success flag: prevents rollback when Start completes normally

	// rollback stops all handlers that were successfully started.
	// Only fires when started == false (i.e., Start returned an error).
	// Also cancels the lifecycle context so context-bound goroutines
	// (PricingSyncer, etc.) exit even without a Stop method.
	defer func() {
		if started {
			return
		}
		if c == nil {
			return
		}
		// Cancel the lifecycle context first so context-bound goroutines
		// (PricingSyncer, which has no Stop method) exit promptly.
		if c.cancel != nil {
			c.cancel()
		}
		for _, name := range slices.Backward(startedHandlers) {
			c.Logger.Debug("rolling back handler", "handler", name)
			var stopErr error
			switch name {
			case "chat":
				if c.ChatHandler != nil {
					stopErr = c.ChatHandler.Stop(ctx)
				}
			case "status":
				if c.StatusHandler != nil {
					stopErr = c.StatusHandler.Stop(ctx)
				}
			case "session":
				if c.SessionHandler != nil {
					stopErr = c.SessionHandler.Stop(ctx)
				}
			case "queue":
				if c.QueueHandler != nil {
					stopErr = c.QueueHandler.Stop(ctx)
				}
			case "task":
				if c.TaskHandler != nil {
					stopErr = c.TaskHandler.Stop(ctx)
				}
			case "worker":
				if c.WorkerHandler != nil {
					stopErr = c.WorkerHandler.Stop(ctx)
				}
			case "memory":
				if c.MemoryHandler != nil {
					stopErr = c.MemoryHandler.Stop(ctx)
				}
			case "instructions":
				if c.InstructionHandler != nil {
					c.InstructionHandler.Stop()
				}
			case "cache":
				if c.ResultCache != nil {
					c.ResultCache.Stop()
				}
			case "pending":
				if c.PendingChanges != nil {
					c.PendingChanges.Stop()
				}
			case "change-journal":
				if c.ChangeJournal != nil {
					stopErr = c.ChangeJournal.Close()
				}
			case "pool":
				if c.WorkerPool != nil {
					stopErr = c.WorkerPool.Stop(ctx)
				}
			case "scheduler":
				if c.Scheduler != nil {
					stopErr = c.Scheduler.Stop(ctx)
				}
			case "orchestrator":
				if c.Orchestrator != nil {
					stopErr = c.Orchestrator.Stop(ctx)
				}
			case "team":
				if c.TeamOrchestrator != nil {
					stopErr = c.TeamOrchestrator.Stop(ctx)
				}
			case "watchdog":
				if c.Watchdog != nil {
					c.Watchdog.Stop()
				}
			case "selfimprove":
				if c.SelfImproveSched != nil {
					c.SelfImproveSched.Stop()
				}
			case "skillevolver":
				if c.SkillEvolverSched != nil {
					c.SkillEvolverSched.Stop()
				}
			case "calendar":
				if c.CalendarReminder != nil {
					c.CalendarReminder.Stop()
				}
			case "refresh":
				if c.RefreshManager != nil {
					c.RefreshManager.Stop()
				}
			case "syncmgr":
				if c.SyncManager != nil {
					stopErr = c.SyncManager.Stop()
				}
			case "sync":
				if c.SyncHandler != nil {
					stopErr = c.SyncHandler.Stop(ctx)
				}
			case "web":
				if c.WebServer != nil {
					stopErr = c.WebServer.Shutdown(ctx)
				}
			case "telegram":
				if c.TelegramBot != nil {
					c.TelegramBot.Stop()
				}
			case "bot":
				if c.BotManager != nil {
					c.BotManager.StopAll()
				}
			case "employee":
				if c.EmployeeManager != nil {
					c.EmployeeManager.StopAll()
				}
			case "cluster":
				if c.ClusterEngine != nil {
					stopErr = c.ClusterEngine.Stop()
				}
			case "clustergit":
				if c.ClusterGitSync != nil {
					stopErr = c.ClusterGitSync.Stop()
				}
			case "clustercrm":
				if c.GRPCTransport != nil {
					stopErr = c.GRPCTransport.Stop()
				}
			case "config_sync":
				if c.ConfigSyncer != nil {
					c.ConfigSyncer.Stop()
				}
			case "backup":
				if c.BackupScheduler != nil {
					c.BackupScheduler.Stop()
				}
			case "sync_puller":
				if c.SyncPuller != nil {
					c.SyncPuller.Stop()
				}
			case "tierpolicy":
				if c.TiersEngine != nil {
					c.TiersEngine.Stop()
				}
			case "working_tier_flush":
				// A3-5: join the standalone drain's stop on rollback.
				if c.workingTierFlushStop != nil {
					c.workingTierFlushStop()
				}
			}
			if stopErr != nil {
				c.Logger.Warn("component stop error during rollback", "handler", name, "error", stopErr)
			}
		}
	}()

	// Start soul watcher (SOUL.md hot reload). First so a persona change
	// during startup races nothing; the watcher is context-bound (no Stop
	// method -- the deferred c.cancel() reaps it on rollback/shutdown).
	if c.Soul != nil {
		if err := c.Soul.StartWatching(ctx); err != nil {
			return fmt.Errorf("start soul watcher: %w", err)
		}
		startedHandlers = append(startedHandlers, "soul")
	}

	// Start the memory-tier policy engine (wiring-gap leaf 03-
	// tierpolicy-daemon T4): the background tick is the ONLY owner of
	// Evaluate/Execute (never chat-path code). Placement AFTER the
	// components exist, before the request handlers: a failed Start is
	// a hard error (an enabled policy that never ticks is a silent
	// silent-skip defect, the exact class this leaf closes). The engine
	// handle is nil on every disabled boot - guard makes it a no-op.
	if c.TiersEngine != nil {
		if err := c.TiersEngine.Start(ctx); err != nil {
			return fmt.Errorf("start memory.tiers engine: %w", err)
		}
		startedHandlers = append(startedHandlers, "tierpolicy")
		c.Logger.Info("memory.tiers engine started",
			"running", c.TiersEngine.Running())
	} else if c.workingTierFlushSetup != nil {
		// A3-5: tiers off but the ring exists — the standalone eviction
		// drain rides the daemon lifecycle ctx (c.cancel + the rollback
		// case below reap it). The setup closure arms the loop and parks
		// its stop func on the component.
		c.workingTierFlushSetup(ctx)
		startedHandlers = append(startedHandlers, "working_tier_flush")
		// D-3 log truth: StartWorkingTierFlush returns nil without arming
		// any goroutine when the episodic store is absent — logging
		// "started" there would be false. Only the non-nil stop func is a
		// real start; otherwise the setup was a no-op and we say so.
		if c.workingTierFlushStop != nil {
			c.Logger.Info("working-tier eviction flush started (tiers disabled)")
		} else {
			c.Logger.Info("working-tier eviction flush not armed (no episodic store)")
		}
	}

	// Voice sidecar Start (leaf 14): text server up + voice_call tool
	// registered via the toolprov provider seam. Runs after the ordinary
	// component Start machinery so the loop manager is live before the
	// first talk loop can clone a session loop. Failure rolls back through
	// the ordinary started-handlers path.
	// Without this call the C1 text socket listener never binds, the
	// ChildProc spawn handshake blocks, and every inbound webhook hangs
	// (bughunt 2026-11-06: restore after the token-efficiency sweep).
	if c.Voice != nil {
		if err := c.Voice.Start(ctx, func(dial builtin.DialerFunc, agentID builtin.AgentIDFunc) {
			builtin.SetVoiceProvider(dial, agentID, c.SecretBroker)
			// Guided intake (uptractor-ports leaf 05): arm the
			// intake_save ledger seams when an employee_leg row opts in.
			// Nil ledger store / no row = tool unregistered
			// (off-by-absence); tools_allowed still governs execution.
			armIntakeSave(c.EmployeeLedger, c.Voice.Config(), c.Logger)
			// local-leg leaf 08 T4: arm the voice_call tool's local seam
			// when the leg exists (nil seam = the tool fails closed with
			// the disabled-leg error, exactly the voice.local.enabled=false
			// posture). The override arg rides LocalLeg.Open's variadic
			// voiceOverride into the open frame (CL4 top layer).
			if c.Voice.Local != nil {
				local := c.Voice.Local
				builtin.SetVoiceLocalFunc(func(ctx context.Context, employeeID, label, ttsVoice string) (string, string, error) {
					call, err := local.Open(ctx, employeeID, label, ttsVoice)
					if err != nil {
						return "", "", err
					}
					return call.CallID, call.SessionID, nil
				})
			}
			// Contact chain (leaf 02): assemble the fallback chain over
			// the live wiring and arm the tool seam before registration.
			// Degrade posture: a build failure logs + leaves the contact
			// tool unregistered (opt-in, never a boot failure).
			if c.Config.Contact.DefaultChannels != nil {
				chain, cerr := BuildContactChain(c.Config, c.Voice, c.EffectsLedger, c.Voice.auditStore, c.SecretBroker.Value, c.Logger)
				if cerr != nil {
					c.Logger.Warn("contact chain degraded: contact tool unregistered", "error", cerr)
				} else {
					// Issue #165 follow-up: arm the out-of-allowlist
					// confirmation gate through the real security checker.
					// Nil checker (fail-soft wiring) leaves the in-allowlist
					// path byte-identical.
					chain.ContactPermissionChecker = c.SecurityChecker
					// Decision 3: surface the deferred HITL confirmation
					// omission through the operator notification channel.
					chain.SecurityNotify = c.SecurityNotify
					c.Voice.Contact = chain
					builtin.SetContactChain(chain)
					// Caller-authz (leaf 02): arm the inbound caller
					// resolver over the SAME contacts.db handle the chain
					// uses (one store, one system of record). Until this
					// runs (and on a degraded chain), the answer site
					// resolves fail-soft to Info{Number} — every call still
					// answers; unresolved = unapproved (O2).
					c.Voice.SetCallerResolver(daemonCallerResolver(chain.Store, c.Logger))
				}
			}
			names := enabledToolProviderNames(c.Config, []string{"voice"}, c.Logger)
			if len(names) == 0 {
				c.Logger.Debug("voice provider disabled by [tool_providers]; no voice_call tool registered")
				return
			}
			if _, err := toolprov.RegisterAll(c.ToolRegistry, names); err != nil {
				c.Logger.Error("voice_call tool registration failed", "error", err)
				return
			}
			c.Logger.Info("voice_call tool registered (employee outbound dial, gated by allowlist + effects ledger)")
		}); err != nil {
			return err
		}
		startedHandlers = append(startedHandlers, "voice")
	}

	// C6 live-registry check. This is an order constraint, not a race.
	// Every registration path must have returned before this line:
	// builtin tools, scheduler provider, ledger tools, platform tools,
	// employee messaging (after EmployeeMessageStore exists), and voice.
	// A check before that set rejects names that are registered later.
	//
	// Hazard note (conditional registration vs fatal check): several of
	// the registration paths above are CONDITIONAL or DEGRADABLE —
	// employee messaging registers send_agent_message/inbox only when its
	// store built (non-fatal on failure, components.go ~5330), voice
	// swallows voice_call registration errors, intake_save registers only
	// when [intake] is enabled, and mcp_* tools register per configured
	// server. A policy naming one of those is INDISTINGUISHABLE from a
	// typo at this check, so a failure here must not pretend certainty:
	// the error wraps a hint listing the known conditional families so
	// ops can distinguish a typo from a degraded/absent optional
	// dependency. The check's semantics are unchanged — an unregistered
	// name still fails boot.
	if c.Config != nil && c.ToolRegistry != nil {
		if err := revalidateGroupsPolicyTools(nil, groupsPoliciesFromConfig(c.Config.Security.Groups.Policies), c.ToolRegistry, agent.CanonicalToolName); err != nil {
			err = fmt.Errorf("%w\nhint: a name may also be missing because its registration is CONDITIONAL: "+
				"employee messaging (send_agent_message, inbox) registers only when its store builds (non-fatal on failure); "+
				"voice_call registers only when the voice provider is enabled and its registration succeeded; "+
				"intake_save registers only when [intake] is enabled; mcp_* tools register per configured MCP server. "+
				"Check the boot log above for the corresponding degradation warning before treating this as a typo",
				err)
			c.Logger.Error("FATAL: groups config policy tool names invalid (live registry)", "error", err)
			return err
		}
	}

	// Start chat handler
	if err := c.ChatHandler.Start(ctx); err != nil {
		return err
	}
	startedHandlers = append(startedHandlers, "chat")

	// Start status handler
	if err := c.StatusHandler.Start(ctx); err != nil {
		return err
	}
	startedHandlers = append(startedHandlers, "status")

	// Start session handler
	if err := c.SessionHandler.Start(ctx); err != nil {
		return err
	}
	startedHandlers = append(startedHandlers, "session")

	// Start memory handler
	if c.MemoryHandler != nil {
		if err := c.MemoryHandler.Start(ctx); err != nil {
			c.Logger.Error("Failed to start memory handler", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "memory")
		}
	}

	// Start instruction handler (bus subscriptions for instruction.add,
	// instruction.list, instruction.delete, instruction.execute,
	// instruction.preview). Lifecycle is context-bound via SubscriptionHandler.
	if c.InstructionHandler != nil {
		c.InstructionHandler.Start(ctx)
		c.Logger.Info("Instruction handler started")
		startedHandlers = append(startedHandlers, "instructions")
	}

	// Start instruction listener (post_hook + event trigger matching).
	// Lifecycle is context-bound via SubscriptionHandler.
	if c.InstructionListener != nil {
		c.InstructionListener.Start(ctx)
		c.Logger.Info("Instruction listener started")
	}

	// Start instruction scheduler (syncs cron-type instructions to the job
	// scheduler). Only started if both the instruction scheduler and the
	// daemon scheduler are available.
	if c.InstructionScheduler != nil {
		if err := c.InstructionScheduler.Start(ctx); err != nil {
			c.Logger.Warn("Failed to start instruction scheduler", "error", err)
		} else {
			c.Logger.Info("Instruction scheduler started")
		}
	}

	// Start the github CI re-arm ticker: when the github_* tools are
	// registered AND the instruction scheduler is live, a parked
	// github_ci_wait writes its re-arm row to the instruction store at
	// park time. The cron row is only visible to SyncCronInstructions on
	// a re-sync, and that ran at Start above -- so without a ticker a
	// mid-life park would not re-check until the next daemon boot. This
	// 30s re-sync closes that window. No-op when either dependency is
	// absent (github disabled, no scheduler).
	c.startGitHubReArmTicker()

	// Start the tools-spill sweep: one synchronous pass at startup, then
	// a 6h ticker (internal/daemon/spill_wiring.go). Errors log, never
	// fail startup; the ticker exits when the lifecycle ctx cancels and
	// stopComponents waits on ToolSpillTickerDone.
	c.startToolSpillSweep()

	// Start result cache cleanup goroutine
	if c.ResultCache != nil {
		c.ResultCache.Start()
		c.Logger.Debug("Result cache cleanup started")
		startedHandlers = append(startedHandlers, "cache")
	}

	// Start pending-changes background expiration
	if c.PendingChanges != nil {
		c.PendingChanges.Start(5 * time.Minute)
		c.Logger.Debug("Pending changes expiration started", "interval", "5m")
		startedHandlers = append(startedHandlers, "pending")
	}

	// Change journal needs no background lifecycle (write-through on accept);
	// its DB handle is closed during stopComponents.
	if c.ChangeJournal != nil {
		c.Logger.Debug("Change journal ready", "path", "changes.db in data dir")
	}

	// Start queue handler
	if c.QueueHandler != nil {
		if err := c.QueueHandler.Start(ctx); err != nil {
			c.Logger.Error("Failed to start queue handler", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "queue")
		}
	}

	// Start task handler
	if c.TaskHandler != nil {
		if err := c.TaskHandler.Start(ctx); err != nil {
			c.Logger.Error("Failed to start task handler", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "task")
		}
	}

	// Start worker handler
	if c.WorkerHandler != nil {
		if err := c.WorkerHandler.Start(ctx); err != nil {
			c.Logger.Error("Failed to start worker handler", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "worker")
		}
	}

	// Tree 03 leaf 03 (D9): every worker requeues jobs on provider
	// waits using the SAME failure-policy config the LLM clients
	// received (cfg.LLM.FailurePolicy mapped identically), so job
	// requeue schedules and client backoff schedules agree. Applied to
	// the pool's startup workers below via workerPoolPolicy; AddWorker
	// workers read the nil-safe package defaults, which mirror the
	// normalized config values.
	var workerPoolPolicy *llm.FailurePolicyConfig
	if c.WorkerPool != nil && c.Config != nil {
		fp := c.Config.LLM.FailurePolicy
		workerPoolPolicy = &llm.FailurePolicyConfig{
			Horizon:                fp.Horizon,
			BaseThrottle:           fp.BaseThrottle,
			BaseQuota402Extra:      fp.BaseQuota402Extra,
			PollFloor:              fp.PollFloor,
			ShortRetries:           fp.ShortRetries,
			PacingEnabled:          fp.Pacing.Enabled,
			PacingTarget429PerHour: fp.Pacing.Target429PerHour,
			PacingMinInterval:      fp.Pacing.MinInterval,
			PacingMaxInterval:      fp.Pacing.MaxInterval,
		}
	}

	// Start worker pool
	if c.WorkerPool != nil {
		poolSize := c.Config.Workers.PoolSize
		if poolSize <= 0 {
			poolSize = 4
		}

		// Add agent-specific workers before Start so they are picked up by
		// the pool's startup loop (which assigns wg and calls worker.Start).
		// Exclude the dispatcher -- it routes jobs but does not execute them.
		agentIDs := agent.ExecutorAgentIDs()
		workersPerAgent := 1
		agentWorkerCount := 0
		for _, agentID := range agentIDs {
			wk, err := c.WorkerPool.AddWorker(c.Config.Workers.DefaultCaps, agentID)
			if err != nil {
				c.Logger.Error("Failed to add agent-specific worker",
					"agent_id", agentID, "error", err)
				continue
			}
			wk.SetProviderPolicy(workerPoolPolicy)
			agentWorkerCount++
		}

		// Reserve one general worker slot for unrouted jobs; the remainder of
		// poolSize is consumed by the agent-specific workers.
		generalWorkers := poolSize
		if generalWorkers > 1 {
			generalWorkers = generalWorkers / 2
			generalWorkers = max(generalWorkers, 1)
		}

		if err := c.WorkerPool.Start(ctx, generalWorkers); err != nil {
			c.Logger.Error("Failed to start worker pool", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "pool")
			// The startup loop created `generalWorkers` workers; give them
			// the policy too (Start assigns them before returning).
			for _, wk := range c.WorkerPool.GetWorkers() {
				wk.SetProviderPolicy(workerPoolPolicy)
			}
		}

		c.Logger.Info("Started agent-specific workers",
			"agent_count", agentWorkerCount,
			"workers_per_agent", workersPerAgent,
			"general_workers", generalWorkers,
		)
	}

	// Start scheduler
	if c.Scheduler != nil {
		if err := c.Scheduler.Start(ctx); err != nil {
			c.Logger.Error("Failed to start scheduler", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "scheduler")
		}
	}

	// Start orchestrator
	if c.Orchestrator != nil {
		if err := c.Orchestrator.Start(ctx); err != nil {
			c.Logger.Error("Failed to start orchestrator", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "orchestrator")
		}
	}

	// Start team orchestrator
	if c.TeamOrchestrator != nil {
		if err := c.TeamOrchestrator.Start(ctx); err != nil {
			c.Logger.Error("Failed to start team orchestrator", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "team")
		}
	}

	// Start watchdog monitor for agent stuck/timeout detection
	if c.Watchdog != nil {
		c.Watchdog.Start(ctx)
		startedHandlers = append(startedHandlers, "watchdog")
	}

	// Start self-improve scheduler (if configured)
	if c.SelfImproveSched != nil {
		go c.SelfImproveSched.Start(ctx)
		c.Logger.Info("Self-improve scheduler started")
		startedHandlers = append(startedHandlers, "selfimprove")
	}

	// Start skill evolver scheduler (if configured)
	if c.SkillEvolverSched != nil {
		go c.SkillEvolverSched.Start(ctx)
		c.Logger.Info("Skill evolver scheduler started")
		startedHandlers = append(startedHandlers, "skillevolver")
	}

	// Start calendar reminder watcher (if configured)
	if c.CalendarReminder != nil {
		go c.CalendarReminder.Start(ctx)
		c.Logger.Info("Calendar reminder watcher started")
		startedHandlers = append(startedHandlers, "calendar")
	}

	// Start OAuth token refresh manager (background goroutine).
	if c.RefreshManager != nil {
		intervalStr := c.Config.OAuth.RefreshInterval
		if intervalStr == "" {
			intervalStr = "5m"
		}
		interval, err := time.ParseDuration(intervalStr)
		if err != nil {
			c.Logger.Warn("invalid oauth refresh_interval, using default 5m", "value", intervalStr, "error", err)
			interval = 5 * time.Minute
		}
		c.RefreshManager.Start(ctx, interval)
		c.Logger.Info("OAuth token refresh manager started", "interval", interval)
		startedHandlers = append(startedHandlers, "refresh")
	}

	// Start periodic pricing sync (if configured)
	// PricingSyncer has no Stop() method; lifecycle is tied to ctx cancellation.
	// Rollback relies on c.cancel() being called (see deferred rollback above).
	if c.PricingSyncer != nil {
		go func() {
			stop := c.PricingSyncer.StartPeriodicSync(ctx)
			defer close(stop)
			<-ctx.Done()
		}()
		c.Logger.Info("Pricing syncer started")
	}

	// Start context-length discovery (if enabled). Like PricingSyncer, the
	// syncer has no Stop() method: the ticker loop exits via ctx
	// cancellation, so rollback relies on c.cancel() (deferred above).
	if c.ContextDiscovery != nil {
		c.ContextDiscovery.Start(ctx)
		c.Logger.Info("Context discovery syncer started")
	}

	// Start sync manager and handler
	if c.SyncManager != nil {
		if err := c.SyncManager.Start(ctx); err != nil {
			c.Logger.Error("Failed to start sync manager", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "syncmgr")
		}
	}
	if c.SyncHandler != nil {
		if err := c.SyncHandler.Start(ctx); err != nil {
			c.Logger.Error("Failed to start sync handler", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "sync")
		}
	}

	// Start web server (in background goroutine - it blocks)
	if c.WebServer != nil {
		go func() {
			if err := c.WebServer.Start(ctx); err != nil {
				c.Logger.Error("Web server error", "error", err)
			}
		}()
		c.Logger.Info("Web server started")
		startedHandlers = append(startedHandlers, "web")
	}

	// Start Telegram bot
	if c.TelegramBot != nil {
		go func() {
			c.Logger.Info("Starting Telegram bot")
			if err := c.TelegramBot.Start(ctx); err != nil && ctx.Err() == nil {
				c.Logger.Error("Telegram bot error", "error", err)
			}
		}()
		startedHandlers = append(startedHandlers, "telegram")
	}

	// Start bot framework
	if c.BotManager != nil {
		if err := c.BotManager.StartAll(ctx); err != nil {
			c.Logger.Error("Failed to start bots", "error", err)
		} else {
			c.Logger.Info("Bot framework started")
			startedHandlers = append(startedHandlers, "bot")
			// Start the event-action router once the bots are up so bus-event
			// triggers actually reach the handler. Nil-guarded (bots+employees
			// disabled) and startOnce-guarded (no double-start on reload).
			c.botRouterStartOnce.Do(func() {
				if router := c.BotRouter; router != nil {
					router.Start(ctx)
				}
			})
		}
	}

	// Start the proactive notification bot's event loop (Plans 1.x/3.x
	// wiring; passive no-op when the stack is kill-switched off —
	// NotificationBot is nil there).
	startNotificationBot(c, ctx)
	if c.NotificationBot != nil {
		startedHandlers = append(startedHandlers, "notification-bot")
	}

	// Start employee framework (AI Employee Design spec). Prime the
	// constitution cache and prepare the manager for runtime. The
	// underlying bot manager is started above; this method only primes
	// employee-specific state.
	if c.EmployeeManager != nil {
		if err := c.EmployeeManager.StartAll(ctx); err != nil {
			c.Logger.Error("Failed to start employee framework", "error", err)
		} else {
			c.Logger.Info("Employee framework started")
			startedHandlers = append(startedHandlers, "employee")
		}
		// Register each employee's PreExecChecker with the PermissionChecker
		// so Checkpoint 1 (constitution gate) fires on the active path.
		// See docs/superpowers/specs/2026-06-23-ai-employee-design.md (Gap A).
		if c.SecurityChecker != nil {
			// Thread the [voice] unapproved_caller_allowed_tools list
			// (plan 20261110-caller-authz, step 1c / decision O3) into
			// every employee checker. Nil/empty config list falls back to
			// the checker's built-in default (message lane preserved).
			var callerOpts []employee.PreExecOption
			if c.Config != nil && len(c.Config.Voice.UnapprovedCallerAllowedTools) > 0 {
				callerOpts = append(callerOpts,
					employee.WithUnapprovedCallerAllowedTools(c.Config.Voice.UnapprovedCallerAllowedTools))
			}
			// C26 (bughunt): wire the store-backed budget checker so the
			// constitution's DailyBudgetCents / MaxInvocationsPerDay
			// enforce on the goal-round path. Counters ride the bot
			// states row the CostTracker already persists, so restart
			// re-arms respect them. Nil store => nil checker => the noop
			// default stays (limits unset are unenforced by design).
			if budgetChecker := employee.NewBotStoreBudgetChecker(c.EmployeeManager.BotStore(), c.Logger); budgetChecker != nil {
				callerOpts = append(callerOpts, employee.WithBudgetChecker(budgetChecker))
				c.EmployeeManager.SetRoundBudgetChecker(budgetChecker)
			}
			c.EmployeeManager.RegisterPreExecCheckers(c.SecurityChecker, callerOpts...)
			c.Logger.Info("Employee pre-exec checkers registered with permission checker")
		}

		// Construct PostTurnAuditor + PeriodicAuditor from config (spec
		// lines 358-441, Gap G1). Both use the small model resolved from
		// employees.audit.model. The auditors are wired to the Manager
		// and to each other's auto-pause callbacks.
		if c.LLMResolver != nil && c.EmployeeAuditStore != nil {
			modelAlias := ""
			if c.Config != nil {
				modelAlias = c.Config.Employees.Audit.Model
			}
			driftThreshold := 0.3
			if c.Config != nil && c.Config.Employees.Audit.DriftPauseThreshold > 0 {
				driftThreshold = c.Config.Employees.Audit.DriftPauseThreshold
			}
			// Resolve the audit model. When the user sets an explicit
			// alias, try ResolveForAlias first. When empty (the default),
			// skip straight to SmallModel() -- the natural default for an
			// audit/checkpoint model -- then DefaultModel() as a final
			// fallback.
			var modelCfg *llm.ModelConfig
			if modelAlias != "" {
				if resolved, err := c.LLMResolver.ResolveForAlias(modelAlias, ""); err == nil && resolved != nil {
					modelCfg = resolved
				}
			}
			if modelCfg == nil {
				if small := c.LLMResolver.SmallModel(); small != nil {
					modelCfg = small
				} else if def := c.LLMResolver.DefaultModel(); def != nil {
					modelCfg = def
				}
			}
			if modelCfg != nil {
				auditChatter := llm.NewClient(modelCfg, llm.WithLogger(
					c.Logger.With("component", "employee-audit-llm")))
				// Leaf 02 (mcf): late-built client — attach the goal
				// resolver so its llm_calls rows carry goal attribution.
				c.attachLLMGoalResolver(auditChatter)
				auditStore := c.EmployeeManager.AuditStore()
				postTurn := employee.NewPostTurnAuditor(auditChatter, auditStore, "")
				periodic := employee.NewPeriodicAuditor(auditChatter, auditStore, driftThreshold)

				// Wire auto-pause callbacks to Manager.PauseWithReason so
				// critical findings + drift both auto-pause and publish
				// the employee.paused bus event (spec line 383).
				autoPauseFn := employee.AutoPauseFunc(func(employeeID, reason string) error {
					return c.EmployeeManager.PauseWithReason(context.Background(), employeeID, reason, "auto_pause")
				})
				postTurn.SetAutoPause(autoPauseFn)
				periodic.SetAutoPause(autoPauseFn)

				// C20 (bughunt): thread the shared PII mask lane over the
				// audit sends — the audit prompts carry the constitution +
				// raw turn output to the model. Nil hook (feature off) is
				// a no-op (setter nil-guard).
				if c.PiiRestoreHook != nil {
					postTurn.SetPromptMaskHook(c.PiiRestoreHook)
					periodic.SetPromptMaskHook(c.PiiRestoreHook)
				}

				// E4: wire the bus publisher to PostTurnAuditor so it
				// publishes employee.critical_finding events (in addition
				// to the autoPause callback). The subscriber wired in
				// NewComponents listens and calls HandleCriticalFinding.
				postTurn.SetBusPublisher(c.empBusPub)

				// Wire TurnCollector so the periodic audit job has turns
				// to review (spec line 389). The collector reads from
				// PostTurnAuditor's in-memory turn cache.
				c.EmployeeManager.SetTurnCollector(func(employeeID string, limit int, lookback time.Duration) []employee.TurnRecord {
					return postTurn.RecentTurns(employeeID, limit, lookback)
				})

				// Wire OnFindingAttached so findings are linked to goals
				// via Goal.AttachFinding (spec line 382). The callback
				// loads the goal, attaches the finding, and persists.
				if c.EmployeeGoalStore != nil {
					gs := c.EmployeeGoalStore
					postTurn.SetOnFindingAttached(func(goalID, findingID string) {
						goal, err := gs.Get(context.Background(), goalID)
						if err != nil || goal == nil {
							return // goal not found; finding unlinked
						}
						goal.AttachFinding(findingID)
						if err := gs.Update(context.Background(), goal); err != nil {
							c.Logger.Warn("failed to persist finding attachment",
								"goal_id", goalID, "finding_id", findingID, "error", err)
						}
					})
				}

				c.EmployeeManager.SetPostTurnAuditor(postTurn)
				c.EmployeeManager.SetPeriodicAuditor(periodic)
				logAlias := modelAlias
				if logAlias == "" {
					logAlias = "small-model-default"
				}
				c.Logger.Info("Employee audit checkpoints wired",
					"model_alias", logAlias,
					"drift_threshold", driftThreshold,
					"post_turn", true,
					"periodic", true,
				)
			} else {
				c.Logger.Warn("Employee audit: no model resolved; Checkpoints 2 and 3 dormant",
					"alias", modelAlias)
			}
		}

		// Wire PlanDisposer so ApprovePlan/RejectPlan route to the existing
		// plan.PlanManager signoff path (spec lines 294-306). This is
		// outside the auditor block since PlanManager availability is
		// independent of the audit LLM.
		if c.PlanManager != nil {
			c.EmployeeManager.SetPlanDisposer(&planDisposerAdapter{pm: c.PlanManager})
			c.EmployeeManager.SetPlanLookup(&planLookupAdapter{pm: c.PlanManager})
			c.EmployeeManager.SetPlanStateLookup(&planStateLookupAdapter{pm: c.PlanManager})
		}

		// Wire known agent IDs for hire-time validation (spec line 597,
		// 621). The agent registry, existing employees, and plain bots form
		// the set of valid escalation targets.
		if c.AgentRegistry != nil {
			ids := make(map[string]struct{})
			for _, spec := range c.AgentRegistry.ListSpecs() {
				ids[spec.ID] = struct{}{}
			}
			if emps, err := c.EmployeeManager.ListEmployees(ctx, ""); err == nil {
				for _, e := range emps {
					ids[e.ID] = struct{}{}
				}
			} else {
				c.Logger.Warn("hire-time known agent IDs: employee roster unavailable", "error", err)
			}
			// L13 (bughunt 2026-11-19): plain bots are valid escalation
			// approvers too. isAuthorizedApprover admits any caller ID listed
			// in escalates_to, but ListEmployees skips constitution-less bots
			// (4ee85f4b), so the employee roster alone hard-failed a hire whose
			// constitution names a plain bot. Union the bot roster into the
			// known set; cycle detection treats these as leaf nodes.
			if c.BotManager != nil {
				if bots, err := c.BotManager.ListBots(ctx); err == nil {
					for _, b := range bots {
						ids[b.ID] = struct{}{}
					}
				} else {
					c.Logger.Warn("hire-time known agent IDs: bot roster unavailable", "error", err)
				}
			}
			c.EmployeeManager.SetKnownAgentIDs(ids)
		}

		// Wire known tool names for hire-time validation (spec line 596).
		if c.ToolRegistry != nil {
			names := make(map[string]struct{})
			for _, name := range c.ToolRegistry.Names() {
				names[name] = struct{}{}
			}
			c.EmployeeManager.SetKnownToolNames(names)
		}

		// Schedule employee background jobs: per-employee assess,
		// global periodic audit, and plan approval timeout sweeper.
		// Spec lines 40, 430, 591.
		if c.Scheduler != nil {
			// Live-voice-call gate: a voice-bound employee's assessment
			// shares the call's session, so a scheduled tick mid-call
			// would inject assessment turns into the live conversation
			// (speak through the call, trip barge-in, contend with the
			// operator). Skip those ticks while any call is live for the
			// employee. Captures the wiring built earlier in this boot
			// (nil when voice is disabled → nil predicate → no gate).
			if vw := c.Voice; vw != nil && vw.Registry != nil {
				registry := vw.Registry
				c.EmployeeManager.SetVoiceCallLiveFunc(func(employeeID string) bool {
					for _, inst := range registry.Live() {
						if inst.EmployeeID == employeeID {
							return true
						}
					}
					return false
				})
			}
			schedAdapter := employeeSchedulerAdapter{sched: c.Scheduler}
			if n, err := c.EmployeeManager.ScheduleAssessJobs(ctx, schedAdapter, 15*time.Minute); err != nil {
				c.Logger.Warn("Failed to schedule employee assess jobs", "error", err)
			} else if n > 0 {
				c.Logger.Info("Employee assess jobs scheduled", "count", n)
			}

			auditInterval := 6 * time.Hour
			if c.Config != nil {
				if d := c.Config.Employees.Audit.PeriodicInterval; d > 0 {
					auditInterval = d
				}
			}
			if err := c.EmployeeManager.SchedulePeriodicAudit(ctx, schedAdapter, auditInterval); err != nil {
				c.Logger.Warn("Failed to schedule periodic audit", "error", err)
			}

			approvalTimeout := 7 * 24 * time.Hour
			if c.Config != nil {
				if d := c.Config.Employees.Audit.ApprovalTimeout; d > 0 {
					approvalTimeout = d
				}
			}
			if err := c.EmployeeManager.ScheduleApprovalTimeoutSweeper(ctx, schedAdapter, approvalTimeout); err != nil {
				c.Logger.Warn("Failed to schedule approval timeout sweeper", "error", err)
			}

			// Schedule findings retention pruning (spec line 154: default 90 days).
			retentionDays := 90
			if c.Config != nil {
				if d := c.Config.Employees.Audit.FindingsRetentionDays; d > 0 {
					retentionDays = d
				}
			}
			if err := c.EmployeeManager.ScheduleFindingsRetention(ctx, schedAdapter, retentionDays); err != nil {
				c.Logger.Warn("Failed to schedule findings retention", "error", err)
			}

			// GitHub ticket intake ([intake] block, github-intake-factory
			// tree): schedule the ticket->goal poll here — NOT beside the
			// github tool wiring — because the scheduler, employee
			// manager, and effects ledger only exist from this point of
			// the boot sequence on. Gated on enabled (default-off), same
			// fail-closed posture; no-op with one debug log when
			// disabled. RunAtInterval is idempotent per name.
			wireIntakePoller(c)

			// Schedule daily recents pruning (TTL + cap).
			if c.ProjectManager != nil {
				recentsStore := c.ProjectManager.RecentsStore()
				if recentsStore != nil {
					if c.Config != nil {
						project.SchedulePruneJob(schedAdapter, recentsStore, c.Config.ProjectsRecent)
						c.Logger.Info("Scheduled project recents prune job",
							"ttl_days", c.Config.ProjectsRecent.TTLDays,
							"max_entries", c.Config.ProjectsRecent.MaxEntries,
						)
					}
				}
			}
		}

		// Construct and register GoalLoops for each employee that has a
		// constitution (spec lines 277-323, Gap G3+G4). This wires the
		// scheduler/webhook Trigger → GoalLoop.Decide bridge so that
		// scheduled assessments and webhook triggers run the full
		// ASSESS → PLAN → EXECUTE → REFLECT cycle instead of returning
		// a synthesized placeholder.
		//
		// Placement: AFTER auditor wiring (so PostTurnAuditor is available
		// for loop.WithAuditor) and AFTER scheduler wiring (so the
		// ScheduleAssessJobs callbacks fire into a registered loop).
		// Coordinate with Gap G1 agent: both edit this EmployeeManager
		// block; this GoalLoop block is at the end to avoid diff conflicts.
		{
			goalStore := c.EmployeeGoalStore
			postTurn := c.EmployeeManager.PostTurnAuditor()

			// Resolve the small-model chatter for the Reflector. Uses
			// the same fallback chain as the auditor wiring above: alias
			// first (for users who define "small" in model_aliases),
			// then SmallModel() (the small_model config key), then
			// DefaultModel() as a last resort.
			var reflector llm.Chatter
			if c.LLMResolver != nil {
				var modelCfg *llm.ModelConfig
				if resolved, err := c.LLMResolver.ResolveForAlias("small", ""); err == nil && resolved != nil {
					modelCfg = resolved
				} else if small := c.LLMResolver.SmallModel(); small != nil {
					modelCfg = small
				} else if def := c.LLMResolver.DefaultModel(); def != nil {
					modelCfg = def
				}
				if modelCfg != nil {
					goalLoopCLI := llm.NewClient(modelCfg, llm.WithLogger(
						c.Logger.With("component", "employee-goal-loop-llm")))
					// Leaf 02 (mcf): late-built client — goal
					// attribution on its llm_calls rows too.
					c.attachLLMGoalResolver(goalLoopCLI)
					reflector = goalLoopCLI
				}
			}

			// Build a BotExecutor adapter. The bot.Manager doesn't expose
			// its BotExecutor directly; we wrap the manager's RunOnce-style
			// path via an adapter that calls into the agent loop. When no
			// executor can be wired (e.g. no AgentLoop), GoalLoop.Execute
			// returns a clear "no executor" error and tier-1 employees
			// surface that at Decide time.
			//
			// Regression RG-1 (2026-11-27 wave): the goal-loop lane must
			// chain the SAME per-session fence factory the chat/dispatch/
			// step-job/manager sites mint through (single-factory rule) —
			// without it employeeTurnClone's fence arm is dead on this lane
			// and employee goal-loop clones run on the template's glob-only
			// checker. The closure captures the same cfg.Security values the
			// five sibling sites capture; the gate stays behind
			// FenceEnabled so fence-off postures are byte-identical.
			var executor bot.BotExecutor
			if c.AgentLoop != nil {
				executor = &agentLoopBotExecutorAdapter{
					agentLoop: c.AgentLoop,
					botMgr:    c.BotManager,
					logger:    c.Logger.With("component", "employee-executor"),
					sessions:  c.SessionStore,
				}
				if c.Config != nil && c.Config.Security.FenceEnabled {
					executorFenceAllowRead := c.Config.Security.FenceAllowRead
					executor.(*agentLoopBotExecutorAdapter).WithEmployeeFenceFactory(
						func(rootPath string, noFence bool, sessionID string) security.FenceStage {
							return agent.NewSessionFenceStage(rootPath, executorFenceAllowRead, noFence, sessionID, c.Logger)
						})
				}
			}

			// Speak router (harness-eval leaf 11): routes detached goal-
			// round final text to employee.notify over the bus. Built once
			// and shared by every GoalLoop; nil when no bus is available.
			var speakRouter *agent.SpeakRouter
			if c.msgBus != nil {
				speakRouter = agent.NewSpeakRouter(agent.BusSpeakPublisher(c.msgBus, "employee-goal-loop"))
				// Bridge employee.notify into the push service so
				// Telegram/TUI/menubar channels receive detached-run
				// notifications (the WS bridge covers browsers).
				wireSpeakPushBridge(c.msgBus, c.PushService, c.Logger.With("component", "speak-push-bridge"))
			}

			// Build the PlanCreator adapter from the existing plan
			// manager wiring. When no plan manager is available, tier-2+
			// employees will error at Decide time (documented behaviour).
			var planner employee.PlanCreator
			if c.PlanManager != nil {
				planner = newPlanCreatorAdapter(c.PlanManager, c.Logger)
			}

			// Tree 03 leaf 03 (D9): ONE shared TurnParker + EpisodeParker
			// serve every goal loop. The parker starts disabled (nil
			// resume) and is armed below with a resume callback that
			// routes each resumed record to the parked employee's
			// registered GoalLoop via the Manager lookup -- no second
			// parker is ever created. maxWait mirrors the quota wiring
			// (llm.quota_retry.max_wait) so goal episodes soft-stop on
			// the same schedule as chat turns.
			policyCfg := llm.FailurePolicyConfig{}
			if c.Config != nil {
				fp := c.Config.LLM.FailurePolicy
				policyCfg = llm.FailurePolicyConfig{
					Horizon:                fp.Horizon,
					BaseThrottle:           fp.BaseThrottle,
					BaseQuota402Extra:      fp.BaseQuota402Extra,
					PollFloor:              fp.PollFloor,
					ShortRetries:           fp.ShortRetries,
					PacingEnabled:          fp.Pacing.Enabled,
					PacingTarget429PerHour: fp.Pacing.Target429PerHour,
					PacingMinInterval:      fp.Pacing.MinInterval,
					PacingMaxInterval:      fp.Pacing.MaxInterval,
				}
			}
			goalTurnParker := agent.NewTurnParker(
				c.Logger.With("component", "goal-episode-parker"),
				func(ctx context.Context, rec agent.ParkedTurnRecord) {
					loop := c.EmployeeManager.GetGoalLoop(rec.AgentID)
					if loop == nil {
						c.Logger.Warn("parked goal episode resume: no loop registered",
							"employee_id", rec.AgentID, "class", rec.Class)
						return
					}
					// Serialize against trigger rounds (bughunt 2026-11-21):
					// the same per-employee mutex triggerViaGoalLoop holds
					// across Decide. Without it, a resume landing mid-trigger
					// runs two concurrent rounds for one employee and their
					// persistEmployeeExchange writes interleave in the
					// standing emp-sess transcript. Leaf-only lock order —
					// see AcquireInvokeMutexForResume's doc comment.
					invokeMu := c.EmployeeManager.AcquireInvokeMutexForResume(rec.AgentID)
					invokeMu.Lock()
					defer invokeMu.Unlock()
					loop.ResumeGoalEpisode(ctx, rec)
				},
				c.Config.LLM.QuotaRetry.MaxWait,
			)
			// Park-event bus (tree 03 leaf 04, D9): goal-episode parks and
			// resumes emit the same ParkTurnEvent on agent.quota_wait as the
			// chat parkers, so the agents-tab wait labels cover employees.
			goalTurnParker.SetParkEventBus(c.msgBus)
			// Parked-turn persistence (episode kind): parked episodes survive
			// daemon restarts -- saved at park, deleted at resume, re-armed on
			// the next start. The key override carries the H4 dedup identity
			// (employee + phase + trigger, FiredAt excluded) so a re-parked
			// episode overwrites its own row instead of accumulating
			// duplicates across restarts. The payload shape is the
			// employee-local goalTurnPayload, decoded leniently here so
			// malformed payloads still persist under a fallback key.
			if c.ParkStore != nil {
				goalTurnParker.SetParkPersistence(c.ParkStore, agent.ParkKindEpisode)
				// C-K1 (tree 04 leaf 01): owner "episode" — the episode
				// kind is already exclusive to this parker, but the owner
				// stamp makes every row self-describing and future-proofs
				// the re-arm partition (backfill maps legacy episode rows
				// here by kind).
				goalTurnParker.SetPersistenceOwner(agent.ParkOwnerEpisode)
				// Key mirrors the employee parker's H4 identity:
				// employee + phase + trigger (source|topic), FiredAt excluded
				// -- nil triggers (reflect/approve phases) normalize to "nil",
				// exactly like employee.triggerKey. Loops are one-episode-at-
				// a-time per employee, so this is unique per live park.
				goalTurnParker.SetParkKey(func(rec agent.ParkedTurnRecord) string {
					var p struct {
						Phase   string `json:"phase"`
						Trigger *struct {
							Source string `json:"source"`
							Topic  string `json:"topic"`
						} `json:"trigger"`
					}
					if uerr := json.Unmarshal(rec.TurnPayload, &p); uerr != nil {
						// Lenient decode: a malformed legacy payload still
						// persists under the nil-trigger fallback key.
						p.Phase = ""
						p.Trigger = nil
					}
					triggerID := "nil"
					if p.Trigger != nil {
						triggerID = p.Trigger.Source + "|" + p.Trigger.Topic
					}
					return rec.AgentID + "|" + p.Phase + "|" + triggerID
				})
			}
			// C-A2 (tree 20261110 leaf 02): opt-in queue park backend
			// for the episode parker (wired before goalTurnParker.Start
			// below; nil = no call = byte-identical sqlite path).
			if be := c.parkQueueBackend(agent.ParkKindEpisode, agent.ParkOwnerEpisode); be != nil {
				goalTurnParker.SetBackend(be)
			}
			goalEpisodeParker := employee.NewEpisodeParker(goalTurnParker, policyCfg,
				c.Logger.With("component", "goal-episode-parker"))

			// Enumerate employees with constitutions and register a loop
			// for each. Uses a fresh context (not the boot context) so
			// lookups don't race with Start cancellation.
			//
			// Skip silently when no bot manager is wired. With the default
			// config (employees.enabled=true, bots.enabled=false), the
			// employee Manager is constructed with a nil botManager and
			// every ListEmployees call returns errNotConfigured. That's
			// the expected state when the user hasn't set up bots yet --
			// logging WARN here is noise. Once bots are enabled and
			// employees are configured via `meept agents create`, this
			// block runs for real.
			registerCtx := context.Background()
			// Issue #182: the shared singletons this pass captures,
			// bundled so the hire-time registrar seam rebuilds the
			// identical loop for a freshly-hired employee.
			goalLoopW := &goalLoopWiring{
				executor:      executor,
				goalStore:     goalStore,
				planner:       planner,
				reflector:     reflector,
				speakRouter:   speakRouter,
				postTurn:      postTurn,
				episodeParker: goalEpisodeParker,
				turnParker:    goalTurnParker,
			}
			// Hire-time registration seam: agents.create employees get
			// their GoalLoop without a daemon restart (goal_loop_hire.go).
			c.wireGoalLoopHireRegistration(goalLoopW)
			if c.BotManager == nil {
				c.Logger.Debug("Employee GoalLoop wiring: skipped (bots not configured)")
			} else if emps, err := c.EmployeeManager.ListEmployees(registerCtx, ""); err == nil {
				registered := 0
				for _, emp := range emps {
					if !emp.HasConstitution() {
						continue
					}
					// Issue #182: the per-employee construction lives in
					// registerGoalLoopFor (goal_loop_hire.go) so the hire path
					// registers the identical loop at runtime.
					if c.registerGoalLoopFor(goalLoopW, registerCtx, emp) {
						registered++
					}
				}
				if registered > 0 {
					c.Logger.Info("Employee GoalLoops registered",
						"count", registered,
						"executor", executor != nil,
						"planner", planner != nil,
						"reflector", reflector != nil,
						"auditor", postTurn != nil,
					)
					// Arm the shared episode parker now that at least
					// one loop is registered (parking is inert until a
					// loop is wired; the resume callback above resolves
					// the loop by employee ID).
					goalTurnParker.Start(ctx)
					startedHandlers = append(startedHandlers, "goal-episode-parker")
				}
			} else if err != nil {
				c.Logger.Warn("Employee GoalLoop wiring: failed to list employees", "error", err)
			}
		}
	}

	// Gate checkpoint pump (hitl-notifications leaf 02): subscribes the
	// plan.submitting (park) / plan.approved (resume) pumps and Starts
	// the gate parker — its re-arm loads gate rows parked before this
	// boot, so a late approval still resumes after a restart. Wired
	// after the employee subsystem so a session-less/sink plan is
	// distinguishable and the park store + parker both exist. No-op when
	// the gate parker or bus is absent (gate_park_wiring.go).
	c.StartGateParkPump(ctx)

	// Employee plan-resume subscriber (tree 20261113-escalation-resume-
	// and-hardening leaf 02): subscribe "employee-plan-resume" on
	// plan.approved so an approved plan resumes its employee GoalLoop
	// (Contract C1 via the resumeApprovedPlan seam). Wired alongside the
	// gate park pump: both consume the same plan.approved fan-out, the
	// seam needs EmployeeManager, and nil seams keep the subscriber
	// unarmed (employee_resume_wiring.go).
	c.wireEmployeeResume(ctx)
	c.startEmployeeResumeSubscriber(ctx)
	// Approved-plan resume sweep (stranded-approval fix): boot-time
	// reconciliation of approved-but-unexecuted plans + periodic retry for
	// resumes skipped while an employee's goal loop was busy mid-round.
	// Armed with the subscriber because it consumes the same resume seam
	// and covers the shapes the in-memory plan.approved event misses
	// (employee_resume_wiring.go).
	c.startApprovedPlanResumeSweep(ctx)

	// Wire the chat-path goal anchor (goal-completion leaf 03 Task 2):
	// the dispatcher resolves a session's goal at plan-creation time via
	// agent.GoalAnchorStore. Wired here (after the employee subsystem)
	// because the adapter needs EmployeeGoalStore + the live roster; nil
	// components keep the anchor inert and plans goal-less. The
	// goal-anchor RPC seam (agents.goals.bind_session) is wired at RPC
	// registration in daemon.go.
	if c.Dispatcher != nil && c.EmployeeGoalStore != nil && c.SessionStore != nil {
		if sqliteStore, ok := c.SessionStore.(*session.SQLiteStore); ok {
			c.Dispatcher.SetGoalAnchor(newGoalAnchorAdapter(
				sqliteStore,
				c.EmployeeGoalStore,
				managerEmployeeSource{m: c.EmployeeManager},
				c.Logger.With("component", "goal-anchor"),
			))
			c.Logger.Info("chat-path goal anchor wired to dispatcher")
		} else {
			c.Logger.Warn("goal anchor unavailable: session store is not the SQLite store")
		}
	}

	// Start gossip engine (cluster mode)
	if c.ClusterEngine != nil {
		if err := c.ClusterEngine.Start(ctx); err != nil {
			c.Logger.Error("Failed to start gossip engine", "error", err)
		} else {
			startedHandlers = append(startedHandlers, "cluster")
			// D16: Guard against nil ClusterConfig (initialization decoupling)
			clusterID := "unknown"
			nodeID := "unknown"
			if c.ClusterConfig != nil {
				clusterID = c.ClusterConfig.ClusterID
				nodeID = c.ClusterConfig.NodeID
			}
			c.Logger.Info("Gossip engine started",
				"cluster_id", clusterID,
				"node_id", nodeID,
			)
		}
	}

	// Start git sync loop (cluster mode)
	if c.ClusterGitSync != nil {
		if err := c.ClusterGitSync.Start(ctx); err != nil {
			c.Logger.Error("Failed to start git sync", "error", err)
		} else {
			c.Logger.Info("Git sync loop started")
			startedHandlers = append(startedHandlers, "clustergit")
		}
	}

	// Start cluster resource model gRPC transport (spec 2026-07-01 §3.2)
	if c.GRPCTransport != nil {
		grpcPort := 0
		if c.ClusterConfig != nil {
			grpcPort = c.ClusterConfig.Network.WireGuardPort + 2
		}
		if grpcPort == 0 {
			grpcPort = 51822 // WireGuard default + 2
		}
		// Prefer the configured gossip listen address (bind host restriction);
		// fall back to ":port" on all interfaces for backward compatibility.
		// Cluster traffic runs inside a trusted network (WireGuard); node
		// signatures authenticate events but this port should not be
		// internet-exposed.
		var grpcAddr string
		if c.ClusterConfig != nil && c.ClusterConfig.Network.GossipListenAddr != "" {
			if host, _, err := net.SplitHostPort(c.ClusterConfig.Network.GossipListenAddr); err == nil && host != "" {
				grpcAddr = net.JoinHostPort(host, fmt.Sprintf("%d", grpcPort))
			}
		}
		if grpcAddr == "" {
			grpcAddr = fmt.Sprintf(":%d", grpcPort)
		}
		if err := c.GRPCTransport.Start(ctx, grpcAddr); err != nil {
			c.Logger.Error("Failed to start cluster gRPC transport", "addr", grpcAddr, "error", err)
		} else {
			c.Logger.Info("Cluster gRPC transport started", "addr", grpcAddr)
			startedHandlers = append(startedHandlers, "clustercrm")
		}
	}

	// Start reflection collector periodic timer (Thread E)
	if c.ReflectionCollector != nil && c.Config.ReflectionCollector.Enabled {
		interval := time.Duration(c.Config.ReflectionCollector.TimerIntervalMinutes) * time.Minute
		if interval <= 0 {
			interval = 30 * time.Minute
		}
		reflectionTicker := time.NewTicker(interval)
		// Daemon-lifetime goroutine: the reflection timer must outlive the
		// caller's request/boot context -- it exits via c.ctx.Done() (the
		// components lifecycle context cancelled on Stop), mirroring the
		// detached health-check runs in internal/daemon/AGENTS.md.
		go func() { //nolint:gosec // daemon-lifetime goroutine must outlive request
			defer reflectionTicker.Stop()
			for {
				select {
				case <-reflectionTicker.C:
					tickCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
					c.ReflectionCollector.ReflectInactiveSessions(tickCtx)
					cancel()
				case <-c.ctx.Done():
					return
				}
			}
		}()
		c.Logger.Info("Reflection collector timer started",
			"interval_minutes", c.Config.ReflectionCollector.TimerIntervalMinutes,
		)
	}

	// Start backup scheduler if enabled and configured
	if c.BackupScheduler != nil {
		go c.BackupScheduler.Start(c.ctx)
		c.Logger.Info("Backup scheduler started",
			"schedule", c.Config.Backup.Schedule,
			"retention_days", c.Config.Backup.RetentionDays,
			"repo", c.Config.Backup.RepoURL)
		startedHandlers = append(startedHandlers, "backup")
	}

	// Start config syncer if enabled (Phase 5: Config Sync)
	if c.ConfigSyncer != nil {
		c.ConfigSyncer.Start(c.ctx)
		c.Logger.Info("Config syncer started",
			"repo", c.ConfigSyncer.RepoURL(),
			"pull_schedule", c.ConfigSyncer.PullSchedule().String())
		startedHandlers = append(startedHandlers, "config_sync")
	}

	// Start peer sync puller if enabled (merges peer backups into gossip DB)
	if c.SyncPuller != nil {
		go c.SyncPuller.Start(c.ctx)
		c.Logger.Info("Peer sync puller started",
			"pull_schedule", c.Config.PeerSync.PullSchedule.String())
		startedHandlers = append(startedHandlers, "sync_puller")
	}

	// Start the cluster users exchange loop (multiuser leaf 03). The loop
	// publishes local users and reconciles foreign users against the live
	// gossip peer set on its cadence; with multi-user disabled it exits
	// each cycle as a no-op.
	if c.UsersSync != nil {
		go c.UsersSync.Run(c.ctx)
		c.Logger.Info("Cluster users sync started")
		startedHandlers = append(startedHandlers, "users_sync")
	}

	started = true // signal success so the deferred rollback does not fire
	return nil
}

// escalationGateForTier returns an EscalationGate wrapping ShouldEscalate
// for tier-3 autonomous constitutions, or nil for any other tier (tier-1/2
// loops never consult the gate). Extracted from the GoalLoop registration
// block so the wiring is unit-testable without a full daemon Components.
func escalationGateForTier(c *employee.Constitution, employeeID string, logger *slog.Logger) employee.EscalationGate {
	if c == nil || c.AutonomyTier != employee.Tier3Autonomous {
		return nil
	}
	// hireSnapshot is the constitution this gate was built from (hire /
	// boot time). It is only a FALLBACK: decideTier3 passes the loop's
	// LIVE constitution on every decision — the same pointer SetConstitution
	// replaces on amend/rehire-over-live-loop. Binding the gate to the
	// snapshot instead made a rehire over a live tier-3 loop a split-brain
	// charter: Assess/Decide enforced the NEW charter while escalation kept
	// enforcing the OLD one (bughunt 2026-12-08 M8).
	hireSnapshot := c
	log := logger.With("component", "escalation-gate", "employee_id", employeeID)
	return func(live *employee.Constitution, cand employee.CandidatePlan) (bool, string) {
		constitution := hireSnapshot
		if live != nil {
			constitution = live
		}
		escalate, reason := employee.ShouldEscalate(constitution, cand)
		if escalate {
			log.Info("candidate escalated to plan signoff",
				"candidate", cand.Title, "reason", reason)
		}
		return escalate, reason
	}
}

// Stop stops all components. It is idempotent -- safe to call multiple times.
// Only the first call executes the shutdown sequence; subsequent calls return
// nil immediately.
func (c *Components) Stop(ctx context.Context) error {
	var stopErr error
	c.stopOnce.Do(func() {
		stopErr = c.stopComponents(ctx)
	})
	return stopErr
}

// stopComponents is the actual shutdown logic, invoked once by Stop().
func (c *Components) stopComponents(ctx context.Context) error {
	// Cancel lifecycle context to unblock background goroutines
	if c.cancel != nil {
		c.cancel()
	}

	// Flush and stop the OTLP metrics exporter first (metrics.otlp): the
	// final batch must reach the receiver before the process tears down.
	// Nil on every disabled boot -- the guard makes this a no-op there.
	c.stopOTLPExporter()

	// Drop the activity ring reference and unsubscribe the live-tail bus
	// bridge (activity.* live tail) so the bridge's reader goroutines exit
	// instead of leaking across in-process restarts.
	stopActivityRing(c, c.msgBus)

	// Flush and stop the OTLP trace exporter + unsubscribe the span
	// producer (metrics.otlp_traces): same shutdown-first posture. Nil on
	// every disabled boot.
	stopOTLPTraces(c.msgBus, c.TraceExporter, c.otlpTraceSubs)

	// Stop budget periodic cleanup goroutine
	if c.BudgetCleanupStop != nil {
		close(c.BudgetCleanupStop)
		c.Logger.Info("Budget periodic cleanup stopped")
	}

	var lastErr error

	// Stop web server first (external API)
	if c.WebServer != nil {
		if err := c.WebServer.Shutdown(ctx); err != nil {
			c.Logger.Error("Failed to stop web server", "error", err)
			lastErr = err
		}
	}

	// Stop Telegram bot
	if c.TelegramBot != nil {
		c.TelegramBot.Stop()
		c.Logger.Info("Telegram bot stopped")
	}

	// Wait for the Slack channel's in-flight publish goroutines to drain
	// (SlackChannel.Wait) before teardown proceeds. The notifier posts
	// permission cards on a per-call goroutine guarded by an internal
	// WaitGroup; without this join, a shutdown racing an in-flight
	// chat.postMessage/chat.update could post to a torn-down client.
	// Nil on every Slack-disabled boot (wireSlackChannel leaves it unset).
	if c.SlackChannel != nil {
		c.SlackChannel.Wait()
		c.Logger.Info("Slack channel in-flight posts drained")
	}

	// Stop peer sync puller before closing its gossip DB handle (which
	// happens when the DualStore closes below). Stop() also cleans up
	// temp files used during merge operations.
	if c.SyncPuller != nil {
		c.SyncPuller.Stop()
		c.Logger.Info("Peer sync puller stopped")
	}

	// Stop backup scheduler and config syncer. The scheduler's Start loop
	// is context-bound, but Stop() also closes its stopCh for a clean
	// shutdown without relying solely on context cancellation.
	if c.BackupScheduler != nil {
		c.BackupScheduler.Stop()
		c.Logger.Info("Backup scheduler stopped")
	}
	if c.ConfigSyncer != nil {
		c.ConfigSyncer.Stop()
		c.Logger.Info("Config syncer stopped")
	}

	// Stop quota notifier pump + tracker reaper (quota-reset-resilience).
	// Both are optional for daemon lifetime (goroutines exit with the
	// process) but stop cleanly here for test/shutdown determinism.
	if c.QuotaNotifier != nil {
		c.QuotaNotifier.Stop()
		// Cleanup prunes the dedup map (deadcode wave-2: Cleanup had zero
		// callers; wiring it here bounds memory across in-process
		// restarts and keeps the shutdown path the single teardown seam).
		c.QuotaNotifier.Cleanup()
		c.Logger.Info("Quota notifier stopped")
	}

	// Stop the secrets egress proxy listener (deadcode wave-3: Stop had
	// zero callers). The proxy's own goroutine is lifecycle-ctx bound, but
	// Stop() is the graceful path — it drains in-flight requests within
	// the shutdown grace before the process tears down. Nil on every
	// proxy-disabled boot (wireSecretsProxy leaves it unset).
	if c.SecretsProxy != nil {
		c.SecretsProxy.Stop()
		c.Logger.Info("Secrets egress proxy stopped")
	}

	// Stop the gate checkpoint parker (hitl-notifications leaf 02):
	// surviving gate rows stay in the park store and re-arm on the next
	// Start (Stop only logs the count). Nil on checkpointing-off boots.
	c.stopGateParker()

	// Detach the employee plan-resume subscriber (tree
	// 20261113-escalation-resume-and-hardening leaf 02) beside the gate
	// parker: the pump goroutine exits on context cancel, this only
	// unsubscribes so late approvals cannot queue mid-shutdown. No-op
	// when the subscriber was never armed.
	c.stopEmployeeResumeSubscriber()

	// Stop the approved-plan resume sweep (stranded-approval fix): joins
	// the sweep goroutine so an in-flight pass completes before shutdown
	// proceeds. No-op when the sweep was never armed.
	c.stopApprovedPlanResumeSweep()

	// Stop the async-turn liveness reaper (async-turn-migration leaf 06)
	// next to the other handler-side background loops. Nil when the
	// orchestrator.turn_watchdog config is disabled. Stop() joins the
	// reap goroutine (no leak) and is safe even if Start never ran.
	if c.TurnWatchdog != nil {
		c.TurnWatchdog.Stop()
		c.Logger.Info("Turn watchdog stopped")
	}

	// Stop sync handler and manager first (depends on queue events)
	if c.SyncHandler != nil {
		if err := c.SyncHandler.Stop(ctx); err != nil {
			c.Logger.Error("Failed to stop sync handler", "error", err)
			lastErr = err
		}
	}
	if c.SyncManager != nil {
		if err := c.SyncManager.Stop(); err != nil {
			c.Logger.Error("Failed to stop sync manager", "error", err)
			lastErr = err
		}
	}

	// Close dual store (closes local.db and gossip.db connections).
	if c.DualStore != nil {
		if err := c.DualStore.Close(); err != nil {
			c.Logger.Error("Failed to close dual store", "error", err)
			lastErr = err
		} else {
			c.Logger.Info("Dual store closed")
		}
	}

	// Stop orchestrator before scheduler and queue
	if c.Orchestrator != nil {
		if err := c.Orchestrator.Stop(ctx); err != nil {
			c.Logger.Error("Failed to stop orchestrator", "error", err)
			lastErr = err
		}
	}

	// Stop team orchestrator
	if c.TeamOrchestrator != nil {
		if err := c.TeamOrchestrator.Stop(ctx); err != nil {
			c.Logger.Error("Failed to stop team orchestrator", "error", err)
			lastErr = err
		}
	}

	// Stop watchdog monitor
	if c.Watchdog != nil {
		c.Watchdog.Stop()
	}

	// Stop employee framework before bot framework (the employee layer
	// wraps the bot layer). Stores are closed here; the manager's
	// in-flight invocations drain via the bot manager's StopAll below.
	if c.EmployeeManager != nil {
		// Anchor job first (bughunt D4): cancel the hourly ticker's ctx
		// so it exits before the stores close, instead of reading a
		// closed pool forever. Nil-safe (no chain store = no anchor job).
		if c.EmployeeStopAnchor != nil {
			c.EmployeeStopAnchor()
			c.EmployeeStopAnchor = nil
			c.Logger.Info("Employee audit anchor job stopped")
		}
		c.EmployeeManager.StopAll()
		c.Logger.Info("Employee framework stopped")
	}
	if c.ConstitutionStore != nil {
		if err := c.ConstitutionStore.Close(); err != nil {
			c.Logger.Error("Failed to close constitution store", "error", err)
			lastErr = err
		}
	}
	if c.EmployeeGoalStore != nil {
		if err := c.EmployeeGoalStore.Close(); err != nil {
			c.Logger.Error("Failed to close employee goal store", "error", err)
			lastErr = err
		}
	}
	if c.EmployeeAuditStore != nil {
		if err := c.EmployeeAuditStore.Close(); err != nil {
			c.Logger.Error("Failed to close employee audit store", "error", err)
			lastErr = err
		}
	}

	// Stop bot framework before scheduler
	if c.BotManager != nil {
		c.BotManager.StopAll()
		c.Logger.Info("Bot framework stopped")
	}

	// Stop the proactive notification bot's event loop (Plans 1.x/3.x
	// wiring). Nil-safe: no-op when the stack is kill-switched off.
	stopNotificationBot(c)
	if c.BotStore != nil {
		if err := c.BotStore.Close(); err != nil {
			c.Logger.Error("Failed to close bot store", "error", err)
			lastErr = err
		}
	}

	// Stop scheduler first to prevent new job executions
	if c.Scheduler != nil {
		if err := c.Scheduler.Stop(ctx); err != nil {
			c.Logger.Error("Failed to stop scheduler", "error", err)
			lastErr = err
		}
	}

	// Stop worker pool to prevent new work
	if c.WorkerPool != nil {
		if err := c.WorkerPool.Stop(ctx); err != nil {
			c.Logger.Error("Failed to stop worker pool", "error", err)
			lastErr = err
		}
	}

	// Stop handlers
	if c.WorkerHandler != nil {
		if err := c.WorkerHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	if c.TaskHandler != nil {
		if err := c.TaskHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	if c.QueueHandler != nil {
		if err := c.QueueHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	if c.ChatHandler != nil {
		if err := c.ChatHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	// Close the park store AFTER the parkers have stopped (ChatHandler.Stop
	// above joined the quota watcher; the goal-episode parker is joined by
	// the manager wiring). Rows stay on disk by design: parked turns
	// re-arm on the next boot -- keep, never drop, per the durability goal.
	if c.ParkStore != nil {
		if err := c.ParkStore.Close(); err != nil {
			c.Logger.Error("Failed to close park store", "error", err)
			lastErr = err
		} else {
			c.Logger.Info("Park store closed")
		}
		c.ParkStore = nil
	}

	// Close the turn journal AFTER the step pipeline has stopped (the
	// worker pool above joined it). Rows stay on disk: open runs re-arm
	// on the next boot via leaf 03's rehydrate -- keep, never drop.
	if c.TurnJournal != nil {
		if err := c.TurnJournal.Close(); err != nil {
			c.Logger.Error("Failed to close turn journal", "error", err)
			lastErr = err
		} else {
			c.Logger.Info("Turn journal closed")
		}
		c.TurnJournal = nil
	}

	// Close the effects ledger AFTER the tools and reconciler have stopped
	// (mirrors the park-store ordering). Rows stay on disk: pending effects
	// re-surface on the next boot's startup reconcile -- keep, never drop.
	if c.EffectsLedger != nil {
		if err := c.EffectsLedger.Close(); err != nil {
			c.Logger.Error("Failed to close effects ledger", "error", err)
			lastErr = err
		} else {
			c.Logger.Info("Effects ledger closed")
		}
		c.EffectsLedger = nil
		c.EffectsReconciler = nil
	}

	// Close the shared tool-audit chain store (bughunt D3) AFTER the tool
	// gate and the groups RPC surface have stopped. ONE handle for both
	// lanes over tool_audit_chain.db — close it exactly once (a second
	// Close over the same pool would fail with sql.ErrConnDone). Rows
	// stay on disk.
	if c.ToolGateAudit != nil {
		if err := c.ToolGateAudit.Close(); err != nil {
			c.Logger.Error("Failed to close tool audit chain store", "error", err)
			if lastErr == nil {
				lastErr = err
			}
		} else {
			c.Logger.Info("Tool audit chain store closed")
		}
		c.ToolGateAudit = nil
	}

	// Close the pii swap store AFTER the loops have stopped ([security.pii],
	// pii leaf 02). Rows stay on disk (session-scoped restore survives a
	// daemon restart within the same session).
	if c.PiiSwapStore != nil {
		if err := c.PiiSwapStore.Close(); err != nil {
			c.Logger.Error("Failed to close pii swap store", "error", err)
			lastErr = err
		} else {
			c.Logger.Info("Pii swap store closed")
		}
		c.PiiSwapStore = nil
	}

	// Stop the github CI re-arm ticker and close the GitHub client pool
	// (pool is inert -- a per-token client cache -- but Close drops the
	// cached go-github clients so the process does not hold them past
	// tool shutdown). No-op when the github block was not enabled.
	c.stopGitHubReArmTicker()

	// Stop the tools-spill sweep ticker: the lifecycle ctx cancellation
	// above unblocked it; wait briefly for the goroutine to exit so no
	// sweep I/O races the process teardown. No-op when never started.
	c.stopToolSpillSweep()

	if c.StatusHandler != nil {
		if err := c.StatusHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	if c.SessionHandler != nil {
		if err := c.SessionHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	if c.MemoryHandler != nil {
		if err := c.MemoryHandler.Stop(ctx); err != nil {
			lastErr = err
		}
	}

	// Stop instruction handler and listener (bus subscriptions).
	if c.InstructionHandler != nil {
		c.InstructionHandler.Stop()
		c.Logger.Info("Instruction handler stopped")
	}
	if c.InstructionListener != nil {
		c.InstructionListener.Stop()
		c.Logger.Info("Instruction listener stopped")
	}

	// Stop dispatcher background goroutines (e.g. semantic index BuildIndex).
	// Safe to call even when no EmbeddingClient was configured.
	if c.Dispatcher != nil {
		c.Dispatcher.Stop()
		c.Logger.Info("Dispatcher stopped")
	}

	// Voice sidecar Stop (leaf 14): child FIRST (it holds the text socket
	// connection and can be mid-call), then the text server listener,
	// then the call store - children before stores. Runs before the
	// session store close below so the binding's terminal call-row writes
	// still find the store open.
	if c.Voice != nil {
		c.Voice.Stop(ctx)
		// Contact chain (D2): the contacts.db handle is owned on the
		// voice block — close it AFTER the voice stack has fully stopped
		// (its paths resolve callers through this store) and alongside the
		// employee-ledger close below. Previously
		// ContactChainWiring.Close had zero production callers and the
		// handle leaked per restart. No-op when the chain never built
		// (degraded-contact-tool boot).
		if c.Voice.Contact != nil {
			c.Voice.Contact.Close()
			c.Voice.Contact = nil
		}
		c.Voice = nil
		c.Logger.Info("voice sidecar stopped")
	}

	// Close the employee ledger AFTER the voice stack and tools have
	// stopped (same ordering rationale as the effects ledger; leaf
	// 03-voice/01 owns the handle on Components). Rows stay on disk.
	//
	// bughunt D1 (HIGH): this close previously ran ~70 lines EARLIER,
	// before the Voice.Stop block above, while the comment here claimed
	// the opposite order. Live-call release hooks (VoiceEmployeeWiring.
	// ReleaseHook -> runCallBrief -> appendBriefRecordsFn) append brief
	// rows to this store: with the store already closed those appends
	// failed with sql.ErrConnDone (warn-only) and the commitments were
	// permanently lost. Keep the close strictly AFTER c.Voice.Stop —
	// pinned by TestStopComponentsClosesEmployeeLedgerAfterVoiceStop.
	if c.EmployeeLedger != nil {
		if err := c.EmployeeLedger.Close(); err != nil {
			c.Logger.Error("Failed to close employee ledger", "error", err)
			if lastErr == nil {
				lastErr = err
			}
		} else {
			c.Logger.Info("Employee ledger closed")
		}
		c.EmployeeLedger = nil
	}
	// SMS store close (plan 20261110-telnyx-texting leaf 03/02): AFTER
	// the voice stack (the callstore ordering precedent — the webhook
	// consumers stop before their store), so a late in-flight webhook
	// write still finds an open handle. Nil on every disabled boot.
	if c.SMSStore != nil {
		if err := c.SMSStore.Close(); err != nil {
			c.Logger.Warn("sms store close failed", "error", err)
		} else {
			c.Logger.Info("sms store closed")
		}
		c.SMSStore = nil
	}

	// Close stores
	if c.TaskRegistry != nil {
		if err := c.TaskRegistry.Close(); err != nil {
			lastErr = err
		}
	}

	if c.Queue != nil {
		if err := c.Queue.Close(); err != nil {
			lastErr = err
		}
	}

	// Stop the session embedding worker before closing the session store.
	if c.EmbeddingWorker != nil {
		c.EmbeddingWorker.Stop()
		c.Logger.Info("Session embedding worker stopped")
	}

	// Stop the session teardown idle reaper (session-affinity leaf 06)
	// before closing the session store: Stop joins its goroutine, so no
	// idle tick can fire into a closed store.
	if c.TeardownIdleReaper != nil {
		c.TeardownIdleReaper.Stop()
		c.Logger.Info("session idle reaper stopped")
	}

	// Stop the memory-tier policy engine (wiring-gap leaf 03-
	// tierpolicy-daemon T4) BEFORE the memory manager closes: the tick's
	// pass reads episodic rows and the demotion path writes them, so an
	// engine ticking into a closed store would error (or worse, race the
	// close). Stop is ctx-cancel-safe + idempotent; the context cancel
	// above already unblocks the loop, this closes the stopChan cleanly.
	if c.TiersEngine != nil {
		c.TiersEngine.Stop()
		c.Logger.Info("memory.tiers engine stopped")
	}

	// A3-5: stop the standalone working-tier eviction drain BEFORE the
	// memory manager closes (same rule as the engine above: the flush
	// writes episodic rows). The lifecycle ctx cancel already unblocks
	// the loop; this closes it deterministically. Nil on every boot
	// without the ring — no-op there (flag-off byte-identical).
	if c.workingTierFlushStop != nil {
		c.workingTierFlushStop()
		c.workingTierFlushStop = nil
		c.Logger.Info("working-tier eviction flush stopped")
	}
	c.workingTierFlushSetup = nil

	// Unsubscribe the working-tier producer (leaf T5) before the session
	// store and the agent loop tear down: the producer reads the store
	// from its goroutine, so a terminal event arriving mid-shutdown could
	// otherwise race the store close. Unsubscribe stops the reader
	// goroutine; in-flight appends are best-effort and safe (the ring is
	// process-local and dies with it).
	if c.WorkingProducer != nil {
		// nil-guard: c.msgBus is only parked on Components inside the
		// employee wiring branch; a boot with the assembler on and
		// employees off would panic here (the A3-5 production pin found
		// this). The bus Unsubscribe is a no-op with no bus to unsubscribe from.
		if c.msgBus != nil {
			c.msgBus.Unsubscribe(c.WorkingProducer)
		}
		c.WorkingProducer = nil
		c.Logger.Info("working-tier producer unsubscribed")
	}

	// Unsubscribe the progressive summarizer subscriber (C6) with the same
	// posture as the working producer: before the session store closes, so
	// a terminal event mid-shutdown cannot race the store; in-flight
	// background jobs are best-effort and die with the process.
	if c.ProgressiveProducer != nil {
		if c.msgBus != nil {
			c.msgBus.Unsubscribe(c.ProgressiveProducer)
		}
		c.ProgressiveProducer = nil
		c.Logger.Info("progressive summarizer producer unsubscribed")
	}

	if c.SessionStore != nil {
		if err := c.SessionStore.Close(); err != nil {
			lastErr = err
		}
	}

	if c.MemoryManager != nil {
		if err := c.MemoryManager.Close(); err != nil {
			c.Logger.Error("Failed to close memory manager", "error", err)
			lastErr = err
		}
		// The bridge store owns its own sqlite handle (bridge.vec.db);
		// close it after the manager (invalidation may still reference
		// the store during manager teardown).
		if bs := c.MemoryManager.BridgeStore(); bs != nil {
			if err := bs.Close(); err != nil {
				c.Logger.Warn("Failed to close bridge store", "error", err)
			}
		}
	}

	// Close the knowledge-asset consolidation store AFTER the memory
	// manager (the consolidator's tick passes write through this handle;
	// manager teardown stops the consolidator). The tools' own lazy
	// handle is separate and closed by its owner (registerBuiltinTools
	// keeps it function-local -- the process exit reclaims the WAL).
	if c.KnowledgeStore != nil {
		if err := c.KnowledgeStore.Close(); err != nil {
			c.Logger.Warn("Failed to close knowledge store", "error", err)
		}
		c.KnowledgeStore = nil
	}

	// Bughunt A1-4 fix (shutdown leg): the gate-capture store handle is
	// now threaded back to NewComponents (and onto c.GateCapture for BOTH
	// construction paths), so shutdown owns and closes it — the lazily
	// opened permission-table-only store used to be an orphaned sqlite
	// handle that never saw Close. Nil on capture-disabled boots.
	if c.GateCapture != nil {
		if err := c.GateCapture.Close(); err != nil {
			c.Logger.Warn("Failed to close gate capture store", "error", err)
		}
		c.GateCapture = nil
	}

	// Stop managed per-session AgentLoops and the agent worker pool before
	// stopping the singleton loop. Managed loops are created on demand by
	// AgentLoopManager.GetOrCreate; drain them so in-flight work completes.
	if c.AgentLoopManager != nil {
		for sid, loop := range c.AgentLoopManager.List() {
			loop.Stop()
			c.AgentLoopManager.Remove(sid)
		}
		c.Logger.Info("agent loop manager drained")
	}
	if c.AgentWorkerPool != nil {
		c.AgentWorkerPool.Stop()
		c.Logger.Info("agent worker pool stopped")
	}

	// Wait for in-flight reflection/learning goroutines to finish before
	// closing the LLM client. Without this, a reflection goroutine could
	// call Chat() on a closed client and panic (use-after-close).
	if c.AgentLoop != nil {
		c.AgentLoop.Stop()
	}

	if c.LLMClient != nil {
		c.LLMClient.Close()
	}

	// D17: Close auxiliary LLM clients to prevent TCP connection leaks
	// on daemon restart. These are created for specialized tasks and
	// must be explicitly closed to release resources.
	if c.ClassifierClient != nil {
		c.ClassifierClient.Close()
	}
	if c.SummarizerClient != nil {
		c.SummarizerClient.Close()
	}

	// Close routing decision logger (Phase 2 self-improvement loop).
	if c.RoutingLogger != nil {
		if err := c.RoutingLogger.Close(); err != nil {
			c.Logger.Error("Failed to close routing logger", "error", err)
			lastErr = err
		}
	}

	if c.AgentRegistry != nil {
		c.AgentRegistry.Close()
	}

	if c.ShadowManager != nil {
		if err := c.ShadowManager.Close(); err != nil {
			c.Logger.Error("Failed to close shadow manager", "error", err)
			lastErr = err
		}
	}

	// Close learning pipeline
	if c.LearningPipeline != nil {
		if err := c.LearningPipeline.Close(); err != nil {
			c.Logger.Error("Failed to close learning pipeline", "error", err)
			lastErr = err
		}
	}

	// Close skill usage tracker
	if c.SkillUsageTracker != nil {
		if err := c.SkillUsageTracker.Close(); err != nil {
			c.Logger.Error("Failed to close skill usage tracker", "error", err)
			lastErr = err
		}
	}

	// Stop skill evolver scheduler
	if c.SkillEvolverSched != nil {
		c.SkillEvolverSched.Stop()
		c.Logger.Info("Skill evolver scheduler stopped")
	}

	// Close the evolver's dedicated plan-sink store (its lifecycle context
	// first, so in-flight sink writes unblock). Owned solely by the evolver
	// wiring -- the shared plan store is closed by the daemon, not here.
	if c.EvolverPlanCancel != nil {
		c.EvolverPlanCancel()
	}
	if c.EvolverPlanStore != nil {
		if err := c.EvolverPlanStore.Close(); err != nil {
			c.Logger.Error("Failed to close evolver plan sink store", "error", err)
			lastErr = err
		}
	}

	// Stop self-improve scheduler and controller
	if c.SelfImproveSched != nil {
		c.SelfImproveSched.Stop()
		c.Logger.Info("Self-improve scheduler stopped")
	}
	if c.SelfImproveCtrl != nil {
		if err := c.SelfImproveCtrl.Stop(); err != nil {
			c.Logger.Error("Failed to stop self-improve controller", "error", err)
			lastErr = err
		}
	}

	// Stop all MCP server connections
	if c.MCPManager != nil {
		c.MCPManager.StopAll()
	}

	if c.ACPManager != nil {
		c.ACPManager.StopAll()
	}

	// Stop all LSP server connections
	if c.LSPManager != nil {
		if err := c.LSPManager.StopAll(ctx); err != nil {
			c.Logger.Error("Failed to stop LSP servers", "error", err)
			lastErr = err
		}
	}

	// Stop all debug sessions
	if c.DebugManager != nil {
		if err := c.DebugManager.Close(); err != nil {
			c.Logger.Error("Failed to stop debug manager", "error", err)
			lastErr = err
		}
	}

	// Stop all PTY sessions. Without this, child processes (debuggers, REPLs,
	// long-running shells) survive daemon shutdown, get reparented to init,
	// and run indefinitely. Their readLoop/waitLoop goroutines also leak.
	if c.PTYManager != nil {
		if err := c.PTYManager.Close(); err != nil {
			c.Logger.Error("Failed to close PTY manager", "error", err)
			lastErr = err
		}
	}

	// Stop cluster components (gossip engine, git sync, cluster queue)
	if c.ClusterEngine != nil {
		if err := c.ClusterEngine.Stop(); err != nil {
			c.Logger.Error("Failed to stop gossip engine", "error", err)
			lastErr = err
		}
	}
	if c.ClusterGitSync != nil {
		if err := c.ClusterGitSync.Stop(); err != nil {
			c.Logger.Error("Failed to stop git sync", "error", err)
			lastErr = err
		}
	}
	if c.ClusterQueue != nil {
		if err := c.ClusterQueue.Close(); err != nil {
			c.Logger.Error("Failed to stop cluster queue", "error", err)
			lastErr = err
		}
	}
	// Stop the WireGuard manager. Its Stop() is currently a no-op but is
	// provided as a future-cleanup hook; wire it now so any future work that
	// adds real cleanup (interface teardown, peer revert) runs on shutdown.
	if c.ClusterWireGuard != nil {
		if err := c.ClusterWireGuard.Stop(); err != nil {
			c.Logger.Error("Failed to stop WireGuard manager", "error", err)
			lastErr = err
		}
	}
	// Stop cluster resource model gRPC transport
	if c.GRPCTransport != nil {
		if err := c.GRPCTransport.Stop(); err != nil {
			c.Logger.Error("Failed to stop cluster gRPC transport", "error", err)
			lastErr = err
		}
	}
	// Close CAS store (resources manager)
	if c.ResourceManager != nil && c.ResourceManager.Store() != nil {
		if err := c.ResourceManager.Store().Close(); err != nil {
			c.Logger.Error("Failed to close CAS store", "error", err)
			lastErr = err
		}
	}

	// Stop calendar reminder watcher
	if c.CalendarReminder != nil {
		c.CalendarReminder.Stop()
		c.Logger.Debug("Calendar reminder watcher stopped")
	}

	// Stop OAuth token refresh manager
	if c.RefreshManager != nil {
		c.RefreshManager.Stop()
		c.Logger.Debug("OAuth token refresh manager stopped")
	}

	// Stop result cache cleanup goroutine
	if c.ResultCache != nil {
		c.ResultCache.Stop()
		c.Logger.Debug("Result cache cleanup stopped")
	}

	// Stop pending-changes background expiration goroutine
	if c.PendingChanges != nil {
		c.PendingChanges.Stop()
		c.Logger.Debug("Pending changes expiration stopped")
	}

	// Close the change journal database handle last-ish: revert/list reads
	// and accept-time writes all go through this single connection.
	if c.ChangeJournal != nil {
		if err := c.ChangeJournal.Close(); err != nil {
			c.Logger.Warn("Change journal close failed", "error", err)
		} else {
			c.Logger.Debug("Change journal closed")
		}
	}

	return lastErr
}

// loadModelsConfigWithPath loads models config and returns the path it was loaded from.
// Priority: user config ($MEEPT_HOME/models.json5, default ~/.meept/models.json5)
// > project config (config/models.json5)
func loadModelsConfigWithPath(logger *slog.Logger) (*config.ModelsConfig, string, error) {
	// Honor MEEPT_HOME (config.MeeptPath is THE resolution point, AGENTS.md).
	// Previously this used os.UserHomeDir() directly, so an isolated rig
	// launched with MEEPT_HOME still read the operator's real
	// ~/.meept/models.json5 -- the daemon honored MEEPT_HOME for certs,
	// sockets and logs but silently leaked into the user's model config
	// (found 2026-09-12 while standing up a clean researcher-path rig).
	homePath := config.MeeptPath("models.json5")
	if _, err := os.Stat(homePath); err == nil {
		logger.Debug("Found models config", "path", homePath)
		cfg, err := config.LoadModelsConfig(homePath)
		if err != nil {
			return nil, "", fmt.Errorf("failed to load %s: %w", homePath, err)
		}
		return cfg, homePath, nil
	}

	// Fall back to project-local config
	localPath := "config/models.json5"
	if _, err := os.Stat(localPath); err == nil {
		logger.Debug("Found models config", "path", localPath)
		cfg, err := config.LoadModelsConfig(localPath)
		if err != nil {
			return nil, "", fmt.Errorf("failed to load %s: %w", localPath, err)
		}
		return cfg, localPath, nil
	}

	return nil, "", fmt.Errorf("models.json5 not found in ~/.meept/ or config/")
}

// getProviderNames returns a list of configured provider names.
func getProviderNames(cfg *config.ModelsConfig) []string {
	names := make([]string, 0, len(cfg.Providers))
	for name := range cfg.Providers {
		names = append(names, name)
	}
	return names
}

// getQueueDB extracts the *sql.DB from the job queue for queue persistence.
// Returns nil if the queue is not a PersistentQueue or has no DB.
func getQueueDB(c *Components) *sql.DB {
	if c.Queue == nil {
		return nil
	}
	if pq, ok := c.Queue.(*queue.PersistentQueue); ok {
		return pq.DB()
	}
	return nil
}

// parkQueueBackend returns the C-A2 queue park backend (tree 20261110-
// parked-turns-as-jobs leaf 02) for one parker when [parking]
// queue_backend is enabled AND a persistent job queue is available —
// parked turns then persist as "parked_turn" queue jobs (wake =
// next_retry_at, owner = claimed_by) instead of parks.db rows. Returns
// nil when the flag is off (the default): callers skip the SetBackend
// call entirely, so the sqlite park path stays byte-identical (opt-in
// defaults invariant, docs/agents/opt-in-defaults.md).
func (c *Components) parkQueueBackend(kind agent.ParkKind, owner string) *agent.QueueParkBackend {
	if c.Config == nil || !c.Config.Parking.QueueBackend {
		return nil
	}
	pq, ok := c.Queue.(*queue.PersistentQueue)
	if !ok {
		return nil
	}
	return agent.NewQueueParkBackend(pq.Store(), kind, owner)
}

// createLLMConfig creates an LLM model config from the models configuration.
// Returns the config and logs detailed information about the resolution.
func createLLMConfig(cfg *config.ModelsConfig, logger *slog.Logger) *llm.ModelConfig {
	if cfg == nil {
		logger.Error("Cannot create LLM config: models configuration is nil")
		return nil
	}

	// Find the default model
	modelRef := cfg.Model
	if modelRef == "" {
		logger.Error("Cannot create LLM config: no default model specified in config")
		return nil
	}

	return resolveModelRef(cfg, modelRef, logger)
}

// createAuxiliaryLLMClientWithResolver creates an LLM client for an auxiliary role
// with support for alias-based model fallback. If the modelRef is an alias defined
// in model_aliases, it uses the resolver to get the current model with automatic
// failover. If modelRef is empty or resolution fails, returns nil.
func createAuxiliaryLLMClientWithResolver(
	cfg *config.ModelsConfig,
	modelRef string,
	resolver *llm.Resolver,
	logger *slog.Logger,
	budget *llm.Budget,
	metricsStore *metrics.Store,
) *llm.Client {
	if modelRef == "" {
		return nil
	}

	// Check if modelRef is an alias - try to resolve it first
	var llmCfg *llm.ModelConfig
	if resolver != nil {
		aliasCfg, err := resolver.ResolveForAlias(modelRef, "")
		if err == nil {
			// modelRef is an alias, use the resolved model
			logger.Info("Resolved model alias", "alias", modelRef, "model", aliasCfg.ModelID)
			llmCfg = aliasCfg
		} else {
			// Not an alias or alias resolution failed, try direct model reference
			logger.Debug("Model alias resolution failed, trying direct reference", "error", err)
			llmCfg = resolveModelRef(cfg, modelRef, logger)
		}
	} else {
		// No resolver available, use direct model reference
		llmCfg = resolveModelRef(cfg, modelRef, logger)
	}

	if llmCfg == nil {
		return nil
	}

	opts := []llm.ClientOption{llm.WithLogger(logger)}
	if budget != nil {
		opts = append(opts, llm.WithBudget(budget))
	}
	cli := llm.NewClient(llmCfg, opts...)
	// Attach the app-level metrics store so auxiliary clients (classifier,
	// summarizer, extract, etc.) record their calls into llm_calls like the
	// main client does (daemon.go daemon usageStore wiring). Without this,
	// classifier/intent requests were invisible to llm_calls — the exact
	// "how many requests and when" visibility gap for routing latency.
	// nil-safe: no store = byte-identical prior behavior.
	if metricsStore != nil {
		cli.SetUsageStore(metricsStore)
	}
	return cli
}

// attachLLMGoalResolver applies the taskID->goalID resolver (mission-control
// foundation leaf 02) to the given clients. Nil-safe on both sides: an
// unwired resolver (no task store) leaves every client byte-identical to the
// pre-leaf posture (goal_id "" rows).
func (c *Components) attachLLMGoalResolver(clis ...*llm.Client) {
	if c == nil || c.llmGoalResolver == nil {
		return
	}
	for _, cli := range clis {
		if cli != nil {
			cli.SetGoalResolver(c.llmGoalResolver)
		}
	}
}

// resolveModelRef resolves a "provider/model-id" reference into an LLM config.
func resolveModelRef(cfg *config.ModelsConfig, modelRef string, logger *slog.Logger) *llm.ModelConfig {
	logger.Info("Resolving model", "model_ref", modelRef)

	// Parse provider/model format
	var targetProvider, targetModel string
	if parts := splitModelRef(modelRef); len(parts) == 2 {
		targetProvider = parts[0]
		targetModel = parts[1]
		logger.Debug("Parsed model reference", "provider", targetProvider, "model", targetModel)
	} else {
		targetModel = modelRef
		logger.Debug("Model reference has no provider prefix, searching all providers", "model", targetModel)
	}

	// Search for the model in providers
	for providerID, provider := range cfg.Providers {
		// If provider is specified, only check that provider
		if targetProvider != "" && providerID != targetProvider {
			continue
		}

		for id, model := range provider.Models {
			if id != targetModel && model.Name != targetModel {
				continue
			}
			caps := make(map[string]bool)
			for _, capName := range model.Capabilities {
				caps[capName] = true
			}

			apiKey := provider.Options.APIKey
			//nolint:gosec // field name, not a secret
			// FIX #0004 - hasKey is true if provider is NoAuth OR has a valid API key
			hasKey := provider.Options.NoAuth || (apiKey != "" && apiKey != "${GALA_API_KEY}")

			logger.Info("Resolved model configuration",
				"provider", providerID,
				"model_id", id,
				"model_name", model.Name,
				"base_url", provider.Options.BaseURL,
				"has_api_key", hasKey,
				"capabilities", model.Capabilities,
				"context_limit", model.ContextLimit,
				"max_output", model.MaxOutput,
			)

			// Only warn if API key is missing AND provider is not marked as NoAuth
			if !hasKey && !provider.Options.NoAuth {
				logger.Warn("API key not set or not expanded",
					"expected_env", "GALA_API_KEY",
					"hint", "Set GALA_API_KEY environment variable",
				)
			}

			return &llm.ModelConfig{
				BaseURL:              provider.Options.BaseURL,
				ModelID:              model.Name, // Use the actual model name, not the config key
				APIKey:               apiKey,
				CostPerMillionInput:  model.InputCost,
				CostPerMillionOutput: model.OutputCost,
				MaxTokens:            model.MaxOutput,
				Temperature:          model.Temperature,
				ContextLimit:         model.ContextLimit,
				Capabilities:         caps,
				ProviderID:           providerID,
				Timeout:              time.Duration(provider.Options.Timeout) * time.Second,
			}
		}
	}

	// Model not found - log all available models
	var available []string
	for providerID, provider := range cfg.Providers {
		for id := range provider.Models {
			available = append(available, providerID+"/"+id)
		}
	}
	logger.Error("Model not found in any provider",
		"requested", modelRef,
		"available_models", available,
	)

	return nil
}

// splitModelRef splits "provider/model" into parts.
func splitModelRef(ref string) []string {
	for i, c := range ref {
		if c == '/' {
			return []string{ref[:i], ref[i+1:]}
		}
	}
	return []string{ref}
}

// createSecurityOrchestrator creates a security orchestrator from configuration.
func createSecurityOrchestrator(cfg *config.Config, logger *slog.Logger) *intsecurity.Orchestrator {
	orchCfg := intsecurity.OrchestratorConfig{
		SanitizeInputs:     cfg.Security.SanitizeInputs,
		SanitizeStrictness: intsecurity.ParseStrictnessLevel(cfg.Security.SanitizeStrictness),
		// G-SEC F7 (leaf 09): security.injection_mode tier. Empty/unset ->
		// InjectionModeUnset -> today's behavior byte-identical.
		InjectionMode:     intsecurity.ParseInjectionMode(cfg.Security.InjectionMode),
		MonitorOutput:     cfg.Security.MonitorOutput,
		RedactOutput:      cfg.Security.RedactOutput,
		ScanShellCommands: cfg.Security.ScanShellCommands,
		TirithBinary:      cfg.Security.TirithBinary,
		EnableAuditLog:    cfg.Security.EnableAuditLog,
		AuditDBPath:       cfg.Security.AuditDBPath,
	}

	orch := intsecurity.NewOrchestrator(orchCfg, logger)

	// Wire taint tracking if enabled
	if cfg.Security.Taint.Enabled {
		taintTracker := taint.NewExtendedTracker(logger.With("component", "taint-tracker"))
		orch.SetTaintTracker(taintTracker)
		logger.Info("Taint tracking wired into security orchestrator")
	}

	return orch
}

// newTaintTrackerIfEnabled builds the shared ExtendedTracker for the
// inter-agent taint lane ([security.taint], leaf 02). Nil when disabled —
// every consumer treats a nil tracker as "lane off" (typed-nil discipline:
// labeling, scanning, and the hook all skip silently).
func newTaintTrackerIfEnabled(cfg *config.Config, logger *slog.Logger) *taint.ExtendedTracker {
	if cfg == nil || !cfg.Security.Taint.Enabled {
		return nil
	}
	return taint.NewExtendedTracker(logger.With("component", "taint-tracker"))
}

// buildTaintHookConfig maps [security] config onto the taint hook config:
// sink knobs pass through unchanged; the per-handoff segment check mode is
// wired from security.agent_handoff_mode (R0 decision D3: "off"/"" ->
// TaintModeMonitor, "block" -> TaintModeEnforce). The shipped code default
// is TaintModeMonitor (audit-first); an explicit config value of "block"
// is what arms enforcement.
func buildTaintHookConfig(sec *config.SecurityConfig) agent.TaintHookConfig {
	hookCfg := agent.TaintHookConfig{
		BlockUserInputShell: sec.Taint.Sinks.BlockUserInputShell,
		BlockSecretNetwork:  sec.Taint.Sinks.BlockSecretNetwork,
		BlockUntrustedAgent: sec.Taint.Sinks.BlockUntrustedAgent,
		BlockExternalShell:  sec.Taint.Sinks.BlockExternalShell,
	}
	if sec.AgentHandoffMode == "block" {
		hookCfg.Mode = agent.TaintModeEnforce
	}
	return hookCfg
}

// jevScoreGateConfigFromConfig maps the [security.jev_command_gate] knob
// (config.JevGateConfig) onto jevgate.ScoreGateConfig field-for-field
// (issue #87; the schema struct mirrors these names, see
// internal/config/schema.go JevGateConfig). SecurityConfig.Validate already
// normalizes the thresholds when Enabled, so zero/unset values never reach
// here on an armed boot; jevgate's effectiveThreshold/effectiveConfFloor
// clamp anything that does.
func jevScoreGateConfigFromConfig(g *config.JevGateConfig) jevgate.ScoreGateConfig {
	if g == nil {
		return jevgate.DefaultScoreGateConfig()
	}
	return jevgate.ScoreGateConfig{
		Enabled:         g.Enabled,
		ScoreThreshold:  g.ScoreThreshold,
		ConfidenceFloor: g.ConfidenceThreshold,
	}
}

// newCollabHandoffBoundary builds the collaboration drivers' handoff seam
// from config (leaf 02): the shared taint tracker (nil when [security.taint]
// is disabled -> labeling/scanning skip silently) plus the inter-agent
// deny-pattern boundary (D2). Nil result keeps drivers at pre-taint
// behavior.
func newCollabHandoffBoundary(cfg *config.Config, tracker *taint.ExtendedTracker, logger *slog.Logger) *agent.HandoffBoundary {
	if cfg == nil {
		return nil
	}
	if tracker == nil && cfg.Security.AgentHandoffMode == "off" {
		// Nothing to do at all: no labeling, no scanning.
		return nil
	}
	var boundary *intsecurity.InterAgentBoundary
	if cfg.Security.AgentHandoffMode != "off" {
		boundary = intsecurity.NewInterAgentBoundary(logger.With("component", "inter-agent-boundary"))
	}
	return agent.NewHandoffBoundary(tracker, boundary, cfg.Security.AgentHandoffMode, logger)
}

// shadowOllamaProviderID is the provider name under which baked adapter models
// are registered in Ollama. Used to construct "ollama/<baked-name>" refs that
// the resolver can route to.
const shadowOllamaProviderID = "ollama"

// shadowOllamaActivator adapts *adapters.OllamaAdapter to the
// shadow.OllamaActivator interface. OllamaAdapter.CreateModelWithAdapter has
// the exact signature the interface wants, but a different method name; this
// thin wrapper bridges that gap so the shadow package doesn't need to import
// the adapters package.
type shadowOllamaActivator struct {
	adapter *adapters.OllamaAdapter
}

func (a *shadowOllamaActivator) ActivateAdapter(ctx context.Context, baseName, adapterName, adapterPath string) error {
	return a.adapter.CreateModelWithAdapter(ctx, baseName, adapterName, adapterPath)
}

// convertShadowConfig converts config.ShadowConfig to shadow.Config.
func convertShadowConfig(cfg config.ShadowConfig) *shadow.Config {
	return &shadow.Config{
		Enabled: cfg.Enabled,
		DataDir: cfg.DataDir,
		Shadowing: shadow.ShadowingConfig{
			Mode:          shadow.ShadowMode(cfg.Shadowing.Mode),
			MinComplexity: shadow.Complexity(cfg.Shadowing.MinComplexity),
			Domains:       cfg.Shadowing.Domains,
			TaskTypes:     cfg.Shadowing.TaskTypes,
			SampleRate:    cfg.Shadowing.SampleRate,
			QueueSize:     cfg.Shadowing.QueueSize,
			WorkerCount:   cfg.Shadowing.WorkerCount,
		},
		Teacher: shadow.TeacherConfig{
			Model:             cfg.Teacher.Model,
			FallbackModel:     cfg.Teacher.FallbackModel,
			Temperature:       cfg.Teacher.Temperature,
			MaxTokens:         cfg.Teacher.MaxTokens,
			TimeoutSeconds:    cfg.Teacher.TimeoutSeconds,
			MaxDailyQueries:   cfg.Teacher.MaxDailyQueries,
			MaxDailyCost:      cfg.Teacher.MaxDailyCost,
			RequestsPerMinute: cfg.Teacher.RequestsPerMinute,
		},
		Quality: shadow.QualityConfig{
			Method:               shadow.QualityMethod(cfg.Quality.Method),
			HighQualityThreshold: cfg.Quality.HighQualityThreshold,
			TrainableThreshold:   cfg.Quality.TrainableThreshold,
			PreferenceMargin:     cfg.Quality.PreferenceMargin,
			HeuristicWeights: shadow.HeuristicWeights{
				Relevance:    cfg.Quality.HeuristicWeights.Relevance,
				Completeness: cfg.Quality.HeuristicWeights.Completeness,
				Correctness:  cfg.Quality.HeuristicWeights.Correctness,
				Style:        cfg.Quality.HeuristicWeights.Style,
			},
			EvalPromptTemplate: cfg.Quality.EvalPromptTemplate,
		},
		Examples: shadow.ExamplesConfig{
			Enabled:          cfg.Examples.Enabled,
			MaxPerCategory:   cfg.Examples.MaxPerCategory,
			MinQuality:       cfg.Examples.MinQuality,
			DefaultCount:     cfg.Examples.DefaultCount,
			MaxCount:         cfg.Examples.MaxCount,
			SimilarityWeight: cfg.Examples.SimilarityWeight,
			RecencyWeight:    cfg.Examples.RecencyWeight,
			QualityWeight:    cfg.Examples.QualityWeight,
			MaxContextTokens: cfg.Examples.MaxContextTokens,
		},
		Export: shadow.ExportConfig{
			OutputDir:                cfg.Export.OutputDir,
			Formats:                  cfg.Export.Formats,
			MinRecords:               cfg.Export.MinRecords,
			IncludeLowQuality:        cfg.Export.IncludeLowQuality,
			Deduplicate:              cfg.Export.Deduplicate,
			DedupSimilarityThreshold: cfg.Export.DedupSimilarityThreshold,
		},
		Adapters: shadow.AdaptersConfig{
			Enabled:        cfg.Adapters.Enabled,
			OllamaEndpoint: cfg.Adapters.OllamaEndpoint,
			AutoTrain:      cfg.Adapters.AutoTrain,
			TrainThreshold: cfg.Adapters.TrainThreshold,
			TrainSchedule:  cfg.Adapters.TrainSchedule,
			AdapterDir:     cfg.Adapters.AdapterDir,
			HotSwapEnabled: cfg.Adapters.HotSwapEnabled,
			EvalThreshold:  cfg.Adapters.EvalThreshold,
			LoRA: shadow.LoRAConfig{
				Rank:                 cfg.Adapters.LoRA.Rank,
				Alpha:                cfg.Adapters.LoRA.Alpha,
				Dropout:              cfg.Adapters.LoRA.Dropout,
				TargetModules:        cfg.Adapters.LoRA.TargetModules,
				LearningRate:         cfg.Adapters.LoRA.LearningRate,
				Epochs:               cfg.Adapters.LoRA.Epochs,
				BatchSize:            cfg.Adapters.LoRA.BatchSize,
				GradientAccumulation: cfg.Adapters.LoRA.GradientAccumulation,
				WarmupRatio:          cfg.Adapters.LoRA.WarmupRatio,
				MaxGradNorm:          cfg.Adapters.LoRA.MaxGradNorm,
			},
			DPO: shadow.DPOConfig{
				Beta:     cfg.Adapters.DPO.Beta,
				LossType: cfg.Adapters.DPO.LossType,
			},
		},
	}
}

// registerSkillAuthoringTools constructs and registers the agent-facing
// skill authoring tools (skill-authoring-and-media-ingest leaves 02/03).
// skillCtx must carry a non-nil writer and registry: both handles come from
// the skills system initialized earlier in NewComponents (initializeSkills
// runs at components.go:869 and assigns SkillWriter at :1183, before
// registerBuiltinTools executes at :2237). The wiring test
// TestSkillAuthoringToolsRegisteredWithLiveHandles proves the handles are
// live by executing the tools end-to-end. Registration is unconditional:
// self-modification risk is governed by the security engine (skills_create /
// skills_patch seed HIGH), not by an enable flag.
func registerSkillAuthoringTools(
	registry *tools.Registry,
	skillCtx skillAuthoringContext,
	logger *slog.Logger,
) {
	createTool := builtin.NewSkillCreateTool(skillCtx.writer, logger)
	if skillCtx.registry != nil {
		createTool.SetRegistry(skillCtx.registry)
	}
	registry.Register(createTool)

	registry.Register(builtin.NewSkillPatchTool(skillCtx.registry, skillCtx.writer, logger))
}

// skillAuthoringContext bundles the skill-system handles the authoring
// tools need. A nil-field construction is a programming error at the call
// site (the wiring test fails loudly); the tools themselves still nil-guard
// at Execute time.
type skillAuthoringContext struct {
	writer   *lifecycle.Writer
	registry *skills.Registry
}

// registerBuiltinTools registers all builtin tools with the registry.
// gateCap is the leaf-02 capture sink for chokepoint 2 (permission-table
// ask); securityEngine receives its arm side when both are non-nil. Both
// may be nil (capture disabled) - nil-guards everywhere, flow unchanged.
func registerBuiltinTools(
	registry *tools.Registry,
	checker *security.PermissionChecker,
	secOrch *intsecurity.Orchestrator,
	memoryMgr *memory.Manager,
	taskStore *task.Store,
	pendingChangesRegistry *builtin.PendingChangesRegistry,
	changeJournal *builtin.Journal,
	containerMgr *runtime.ContainerManager,
	ptyMgr *pty.Manager,
	llmClient *llm.Client,
	summarizerChatter llm.Chatter,
	logger *slog.Logger,
	mediaCfg config.MediaConfig,
	resolver *llm.Resolver,
	ssrfCfg config.SSRFConfig,
	browserCfg config.BrowserConfig,
	transcriptCfg config.TranscriptConfig,
	summarizerClient *llm.Client,
	skillWriter *lifecycle.Writer,
	skillRegistry *skills.Registry,
	tokenStore llm.TokenResolver,
	mcpManager *mcp.Manager,
	knowledgeCfg config.KnowledgeConfig,
	knowledgeDataDir string,
	knowledgeConsolidationStore *knowledge.Store,
	knowledgeStoreOut **knowledge.Store,
	shellPermCfg config.ShellPermissionsConfig,
	gateCap **gateCaptureStore,
	securityEngine *intsecurity.Engine,
	probeTimeoutEnabled bool,
	permTableOut **intsecurity.PermissionTable,
	shellToolOut **builtin.ShellExecuteTool,
	spillSvc *llm.SpillService,
) {
	readCache := builtin.NewReadCache(30)

	// timeout_probe (tool-surface 01, e2e F9): registration is gated on the
	// opt-in flag so production registries never carry the instrumentation
	// tool. The harness sets agent.tool_timeout_probe_enabled to exercise the
	// declared TOOL_TIMEOUT path through the live executor.
	if probeTimeoutEnabled {
		registry.Register(builtin.NewTimeoutProbeTool())
		logger.Debug("timeout_probe tool registered (agent.tool_timeout_probe_enabled)")
	}

	// Filesystem tools
	// NOTE (agent-groups leaf 01 T3): per-tool SetFenceChecker wiring is
	// REMOVED -- fence enforcement moved into the central FenceStage inside
	// security.PermissionChecker.CheckPermissionForAgent (pkg/security).
	// Every loop's executor consults the fence centrally, so tools no
	// longer each need (or get) a fence checker instance.
	//
	// Issue #157: the #138 per-session path jail that originally hung off
	// this per-tool field is NOT dead anymore -- it was RE-HOMED onto the
	// session FenceStage (agent.NewSessionFenceStage, wired at the
	// SetSessionFenceFactory sites above), so the jail semantics (in-jail
	// short-circuit, out-of-jail refusal past AllowRead) engage centrally
	// on every session loop without any per-tool wiring. The tools'
	// checkPathJailed helpers stay nil-safe and inert here BY DESIGN; do
	// not re-add per-tool fence checkers.
	secretScanner := intsecurity.NewSecretScanner()
	readFileTool := builtin.NewReadFileTool(checker, readCache)
	readFileTool.SetSecretScanner(secretScanner)
	writeFileTool := builtin.NewWriteFileTool(checker)
	if secOrch != nil {
		readFileTool.SetSecurityOrchestrator(secOrch)
		writeFileTool.SetSecurityOrchestrator(secOrch)
	}
	if pendingChangesRegistry != nil {
		writeFileTool.SetPendingChangesRegistry(pendingChangesRegistry)
	}
	registry.Register(readFileTool)
	registry.Register(writeFileTool)
	// Use the shared pending changes registry passed by the caller so that
	// file_edit, file_write, ast_edit, and lsp_rename all share the same registry.
	pendingChanges := pendingChangesRegistry

	fileEditTool := builtin.NewFileEditTool(checker, readCache)
	if pendingChanges != nil {
		fileEditTool.SetPendingChangesRegistry(pendingChanges)
	}
	if secOrch != nil {
		fileEditTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(fileEditTool)

	deleteFileTool := builtin.NewDeleteFileTool(checker)
	if secOrch != nil {
		deleteFileTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(deleteFileTool)
	if pendingChanges != nil {
		registry.Register(builtin.NewResolveTool(pendingChanges))
	} else {
		// Fallback: create a resolve tool with a local registry
		localPC := builtin.NewPendingChangesRegistry()
		registry.Register(builtin.NewResolveTool(localPC))
	}
	// Wire the change journal into every resolve tool (typed-nil guarded
	// inside SetJournal) so accepted changes are revertible via
	// `meept changes revert <id>`.
	if changeJournal != nil {
		for _, tool := range registry.List() {
			if rt, ok := tool.(*builtin.ResolveTool); ok {
				rt.SetJournal(changeJournal)
			}
		}
	}
	listDirTool := builtin.NewListDirectoryTool(checker)
	fileFindTool := builtin.NewFileFindTool(checker)
	fileGrepTool := builtin.NewFileGrepTool(checker)
	if secOrch != nil {
		listDirTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(listDirTool)
	registry.Register(fileFindTool)
	registry.Register(fileGrepTool)

	// Shell tool with security orchestrator for Tirith scanning.
	// Pass empty workingDir -- the shell tool resolves ~ (user home) as
	// default. The daemon's CWD is NOT the user's project directory.
	shellTool := builtin.NewShellExecuteTool("", 60*time.Second, ptyMgr)
	if secOrch != nil {
		shellTool.SetSecurityOrchestrator(secOrch)
		logger.Debug("Shell tool configured with security orchestrator")
	}
	if shellPermCfg.Preset != "" || len(shellPermCfg.Rules) > 0 {
		permTable, err := intsecurity.BuildPermissionTable(shellPermCfg.Preset, shellRulesFromConfig(shellPermCfg.Rules))
		if err != nil {
			logger.Error("shell permission table disabled: config invalid", "error", err)
		} else {
			shellTool.SetPermissionTable(permTable)
			// job-tools: hand the SAME table to the scheduler guard builder;
			// never build a second permission table.
			if permTableOut != nil {
				*permTableOut = permTable
			}
			logger.Info("Shell permission table wired",
				"preset", shellPermCfg.Preset, "rules", len(shellPermCfg.Rules))
			// CHOKEPOINT 2 (jev-command-gate leaf 02, Contract C4): the
			// permission-table ask arm. The store is opened lazily here too
			// (a table without a decision gate is a valid capture source).
			// Best-effort: open failure logs and capture stays disabled.
			//
			// Bughunt A1-4 fix: gateCap is an OUT-_PARAM pointer (like the
			// neighbouring knowledgeStoreOut), not a by-value sink. Assigned
			// by value, this lazy open never reached the NewComponents
			// caller: gateCap at the call site stayed nil on the default
			// (permission-table-only) boot, wireGateCaptureResolve never
			// ran, no permission_table_ask row was ever RESOLVED, and the
			// orphan store was never Closed. Threading it back keeps the
			// chokepoint-2 lane wired and the handle owned.
			if *gateCap == nil && securityEngine != nil {
				gc, gcErr := newGateCaptureStore(gatecapture.DefaultDBPath(), logger)
				if gcErr != nil {
					logger.Warn("gate capture store unavailable; capture disabled",
						"error", gcErr, "path", gatecapture.DefaultDBPath())
				} else {
					*gateCap = gc
					logger.Info("gate capture store open", "path", gatecapture.DefaultDBPath())
				}
			}
			if *gateCap != nil && securityEngine != nil {
				securityEngine.SetGateAskCapture(*gateCap)
			}
		}
	}
	shellTool.SetSecretScanner(secretScanner)
	if runtimeWireSandboxLater != nil {
		wire := runtimeWireSandboxLater
		switch {
		case wire.resolveErr != nil && wire.require:
			// Fail closed: refuse every command rather than degrade to
			// unsandboxed direct exec.
			shellTool.SetRefusingBackend(wire.resolveErr)
			logger.Error("Shell tool wired to REFUSING backend (sandbox required, unavailable)",
				"error", wire.resolveErr)
		case wire.resolveErr != nil:
			// Non-require resolution failure: preserve pre-leaf posture
			// (no manager wiring => direct exec) -- logged at startup.
		case wire.resolved != nil:
			shellTool.SetBackend(wire.resolved)
			logger.Info("Shell tool wired to resolved backend", "backend", wire.resolved.Name())
		default:
			// Resolution produced no backend: leave direct-exec posture.
		}
		runtimeWireSandboxLater = nil // consume; avoid stale reuse on re-init
	}
	if containerMgr != nil && !shellTool.BackendWired() {
		// Legacy path: manager built without sandbox resolution (e.g. tests
		// constructing components directly) still gets default-backend wiring.
		shellTool.SetRuntimeManager(containerMgr)
		logger.Info("Shell tool wired to runtime manager", "backend", containerMgr.DefaultBackend())
	}
	if ptyMgr != nil {
		logger.Info("Shell tool wired to PTY manager")
	}
	// Tool-layer spill: oversized shell output is tail-truncated and the full
	// combined output is spilled to $MEEPT_HOME/spill/tools/<session>/<id>.txt
	// via the shared SpillService (leaf 01; the sibling leaf 02 owns the TTL
	// sweep of this tree). Best-effort -- a spill failure never fails a command.
	// Uses the single hoisted daemon-wide instance (issue #238).
	shellTool.SetSpillWriter(spillSvc)
	registry.Register(shellTool)
	// job-tools: hand the registered shell tool to the scheduler guard builder
	// so it reuses the tool's exported risk classifier (no duplicated logic).
	if shellToolOut != nil {
		*shellToolOut = shellTool
	}

	// Git tools for commit workflow (workingDir set per-session)
	gitOverviewTool := builtin.NewGitOverviewTool("")
	gitSplitTool := builtin.NewGitSplitTool("")
	gitCommitTool := builtin.NewGitCommitTool("")
	registry.Register(gitOverviewTool)
	registry.Register(gitSplitTool)
	registry.Register(gitCommitTool)
	registry.Register(builtin.NewGitValidateTool())

	// Centralized SSRF guard for web tools ([security.ssrf], enabled by
	// default). When disabled the tools fall back to the legacy built-in
	// checks and a startup warning is logged.
	var webSSRFGuard *ssrf.Guard
	if ssrfCfg.Enabled {
		g, err := ssrf.NewGuard(ssrf.GuardConfig{
			AllowedHosts: ssrfCfg.AllowedHosts,
			AllowedCIDRs: ssrfCfg.AllowedCIDRs,
			BlockedCIDRs: ssrfCfg.BlockedCIDRs,
			MaxRedirects: ssrfCfg.MaxRedirects,
		})
		if err != nil {
			logger.Error("SSRF guard configuration invalid; web tools fall back to legacy checks", "error", err)
		} else {
			webSSRFGuard = g
		}
	} else {
		logger.Warn("SSRF guard disabled ([security.ssrf] enabled=false): web_fetch/web_search use legacy checks and are less protected against SSRF")
	}

	// Web fetch tool
	webFetchTool := builtin.NewWebFetchTool(30*time.Second, 100000)
	if secOrch != nil {
		webFetchTool.SetSecurityOrchestrator(secOrch)
	}
	if webSSRFGuard != nil {
		webFetchTool.SetSSRFGuard(webSSRFGuard)
	}
	registry.Register(webFetchTool)

	// PDF reading tool (plan 20260905-research-audit-tools, Contract A):
	// text-layer extraction for PDF URLs/files; scanned PDFs return an
	// explicit no-text-layer note rather than binary garbage.
	pdfReadTool := builtin.NewPDFReadTool(100000, webSSRFGuard)
	if secOrch != nil {
		pdfReadTool.SetSecurityOrchestrator(secOrch)
	}
	registry.Register(pdfReadTool)

	// spreadsheet_write (plan 20260905-research-audit-tools, Contract C):
	// CSV/XLSX output for audit data; writes pass through the session
	// working-dir fence.
	registry.Register(builtin.NewSpreadsheetWriteTool())

	// Office tools (dsh-convergence leaf 06, contract C11.2-C11.5): the
	// model-facing office_docx / office_pptx / office_workbook authoring
	// tools, registered at the daemon seam exactly like the spreadsheet
	// precedent above. Each is the backing tool of a requires-tools-gated
	// skill in config/skills/office; execution of the skill is refused when
	// the tool is unavailable (internal/skills executor checkRequiredTools).
	registry.Register(builtin.NewOfficeDocxTool())
	registry.Register(builtin.NewOfficePptxTool())
	registry.Register(builtin.NewOfficeWorkbookTool())

	// Web search tool (MCP-first: searxng when connected; DuckDuckGo
	// direct-scrape fallback). The MCP manager is built earlier in
	// NewComponents (components.go:2159), so the provider can be attached
	// here; a nil manager leaves the tool on the DuckDuckGo-only path.
	webSearchTool := builtin.NewWebSearchTool(15 * time.Second)
	if webSSRFGuard != nil {
		webSearchTool.SetSSRFGuard(webSSRFGuard)
	}
	ensureMCPSearchProvider(webSearchTool, mcpManager)
	registry.Register(webSearchTool)

	// Browser automation tools ([browser], disabled by default). When
	// enabled, a per-session headless Chrome family is registered behind
	// the centralized SSRF guard. Disabled => tools absent from registry.
	if browserCfg.Enabled {
		browserMgr, err := browser.NewManager(browser.Config{
			Enabled:    true,
			ChromePath: browserCfg.ChromePath,
			Headless:   browserCfg.HeadlessEnabled(),
			MaxPages:   browserCfg.MaxPages,
		}, webSSRFGuard, logger)
		if err != nil {
			logger.Error("browser tools disabled: manager init failed", "error", err)
		} else {
			for _, bt := range builtin.NewBrowserTools(browserMgr) {
				registry.Register(bt)
			}
			logger.Info("browser automation tools registered", "headless", browserCfg.HeadlessEnabled(), "max_pages", browserCfg.MaxPages)
		}
	}

	// transcript_fetch ([transcript], disabled by default -- external
	// Python dependency, opt-in like [browser]). Disabled => the tool is
	// absent from the registry. Configured fields (python path, module,
	// timeout) flow straight into the tool's subprocess invocation.
	if transcriptCfg.Enabled {
		tool := builtin.NewTranscriptFetchTool(builtin.TranscriptConfig{
			PythonPath:        transcriptCfg.PythonPath,
			ModuleName:        transcriptCfg.ModuleName,
			TimeoutSeconds:    transcriptCfg.TimeoutSeconds,
			FallbackOutputDir: transcriptCfg.FallbackOutputDir,
		}, logger)
		// Summarize gating: a chatter is injected ONLY when
		// summarize_enabled (SetSummarizer is not called otherwise, so
		// summarize=true yields the tool's honest nil-chatter config
		// error). The threaded client is the chain default
		// (SummarizerClient) or the dedicated summarize_model client
		// when one was built -- selected at the NewComponents call site.
		// A nil client leaves the chatter unset and the tool's config
		// error is the honest runtime answer.
		if transcriptCfg.SummarizeEnabled {
			if summarizerClient != nil {
				tool.SetSummarizer(summarizerClient)
			}
			modelRef := "summarizer chain"
			if transcriptCfg.SummarizeModel != "" {
				modelRef = transcriptCfg.SummarizeModel
			}
			logger.Info("transcript summarize enabled", "model", modelRef)
		}
		registry.Register(tool)
		logger.Info("transcript_fetch tool registered",
			"python_path", transcriptCfg.PythonPath,
			"module_name", transcriptCfg.ModuleName,
			"timeout_seconds", transcriptCfg.TimeoutSeconds,
			"fallback_output_dir", transcriptCfg.FallbackOutputDir,
		)
	}

	// Knowledge-asset tools ([memory.knowledge], tree 04, disabled by
	// default). Disabled => the tools are absent from the registry
	// entirely (SHARED-CONVENTIONS §2.5: nothing enters prompts). The
	// consolidation-side store (knowledgeStore, opened by
	// wireKnowledgeAssets earlier in NewComponents) is shared when
	// available; otherwise (consolidation passes skipped -- no
	// ingest_dir/code_dirs -- or failed open) a fallback handle is opened
	// HERE and parked on knowledgeStoreOut so stopComponents closes it at
	// daemon shutdown (a function-local defer would close it as soon as
	// this function returns). A failed open is non-fatal: the tools stay
	// unregistered, an honest Error is logged.
	if knowledgeCfg.Enabled {
		knowledgeStore := knowledgeConsolidationStore
		if knowledgeStore == nil {
			ks, kErr := knowledge.New(knowledgeDataDir, knowledgeCfg.MaxPages, logger.With("component", "knowledge-store"))
			if kErr != nil {
				logger.Error("knowledge tools disabled: store open failed", "error", kErr, "data_dir", knowledgeDataDir)
				// Not fatal here -- only the knowledge tool family is skipped.
				// Previously this was a bare `return` that aborted the WHOLE
				// registerBuiltinTools call, silently gutting the rest of the
				// registry (memory, task, scheduler, image/video, tool_view).
				// Leave knowledgeStore nil; the guard below skips this family
				// while every later registration still happens (bughunt H2).
				knowledgeStore = nil
			} else {
				knowledgeStore = ks
				if knowledgeStoreOut != nil {
					*knowledgeStoreOut = ks
				}
			}
		}
		if knowledgeStore != nil {
			toolStore := knowledge.NewToolStore(knowledgeStore)
			registry.Register(builtin.NewKnowledgeSearchTool(toolStore))
			registry.Register(builtin.NewKnowledgeReadTool(toolStore))
			registry.Register(builtin.NewKnowledgeIngestTool(toolStore))
			// knowledge_impact completes the family (tree 04 L4): the
			// code-index impact surface, bound to the same store.
			registerKnowledgeImpactTool(registry, knowledgeStore)
			logger.Info("knowledge tools registered", "data_dir", knowledgeDataDir, "max_pages", knowledgeCfg.MaxPages)
		}
	}

	// skills_create / skills_patch (skill authoring). Unconditionally
	// registered: the writer and registry come from the skills system,
	// initialized earlier in NewComponents, so the handles are live here.
	// Self-modification risk is governed by the security engine's HIGH
	// seed rules, not by an enable flag.
	registerSkillAuthoringTools(registry, skillAuthoringContext{
		writer:   skillWriter,
		registry: skillRegistry,
	}, logger)
	logger.Info("skill authoring tools registered", "tools", []string{"skills_create", "skills_patch"})

	// Image/video generation (models.json5 refs)
	media := config.EffectiveMediaConfig(mediaCfg)
	timeout := time.Duration(media.TimeoutSeconds) * time.Second
	imageTool := builtin.NewGenerateImageTool(resolver, media.OutputDir, timeout)
	videoTool := builtin.NewGenerateVideoTool(resolver, media.OutputDir, timeout)
	if tokenStore != nil {
		imageTool.SetTokenResolver(tokenStore)
		videoTool.SetTokenResolver(tokenStore)
	}
	registry.Register(imageTool)
	registry.Register(videoTool)

	// Memory tools (only if memory manager is available AND successfully initialized)
	if memoryMgr != nil && memoryMgr.IsInitialized() {
		registry.Register(builtin.NewMemoryStoreTool(memoryMgr))
		registry.Register(builtin.NewMemorySearchTool(memoryMgr))
		// memory_fact_search (harness-eval leaf 12, contract C6): typed
		// user-memory fact retrieval over the FactStore.
		registry.Register(builtin.NewMemoryFactSearchTool(memoryMgr))
		registry.Register(builtin.NewMemoryGetContextTool(memoryMgr))
		registry.Register(builtin.NewMemoryGetVersionTool(memoryMgr))
		registry.Register(builtin.NewMemoryVoteTool(memoryMgr))
		registry.Register(builtin.NewMemoryGetVersionHistoryTool(memoryMgr))

		// Memory curation tools (retain/recall/reflect)
		registry.Register(builtin.NewMemoryRetainTool(memoryMgr))
		registry.Register(builtin.NewMemoryRecallTool(memoryMgr))
		// Memory reflect tool requires LLM client
		if llmClient != nil {
			reflectTool := builtin.NewMemoryReflectTool(memoryMgr, llmClient)
			// Wire the knowledge graph so the reflect tool can surface
			// contradiction/superseded epistemic edges in its output.
			if g := memoryMgr.Graph(); g != nil {
				reflectTool.SetGraph(g)
			}
			registry.Register(reflectTool)
			logger.Debug("Registered memory_reflect tool")
		}
		logger.Debug("Registered memory curation tools")

		logger.Debug("Registered memory tools")

		// Epistemic memory tools (Path A: explicit retention + destructive actions)
		registry.Register(builtin.NewRetainClaimTool(memoryMgr))
		registry.Register(builtin.NewListExpiredClaimsTool(memoryMgr))
		registry.Register(builtin.NewRetainDecisionTool(memoryMgr))
		registry.Register(builtin.NewRetainPredictionTool(memoryMgr))
		registry.Register(builtin.NewMarkSupersededTool(memoryMgr, memoryMgr.Graph()))
		registry.Register(builtin.NewMarkResolvedTool(memoryMgr))
		registry.Register(builtin.NewRecordReviewTool(memoryMgr))
		registry.Register(builtin.NewRejectClaimTool(memoryMgr))
		registry.Register(builtin.NewPurgeAutoClaimsTool(memoryMgr))
		logger.Debug("Registered epistemic memory tools")
	} else if memoryMgr != nil {
		logger.Warn("Memory tools not registered: memory manager not initialized")
	}

	// Task tools (only if task store is available)
	if taskStore != nil {
		registry.Register(builtin.NewTaskCreateTool(taskStore))
		registry.Register(builtin.NewTaskGetTool(taskStore))
		registry.Register(builtin.NewTaskListTool(taskStore))
		registry.Register(builtin.NewTaskUpdateTool(taskStore))
		// task_summarize: optional LLM summary of a task.
		if summarizerChatter != nil {
			if st := builtin.NewTaskSummarizeTool(summarizerChatter); st != nil {
				st.SetStore(taskStore)
				registry.Register(st)
			}
		}
		logger.Debug("Registered task tools")
	}

	// tool_view (leaf 02): exposes full parameter schemas on demand so
	// indexed schema mode can stub non-core tools in GetDefinitions(). The
	// registry itself always returns full-fidelity tools via Get(name), so
	// expansions never lose schema data. LRU size 0 -> builtin default 32.
	registry.Register(builtin.NewToolViewTool(registry, 0))

	// tool_search (leaf 04): the search meta-tool for indexed/predicted
	// exposure. It scans the FULL registry (the role ceiling), never the
	// filtered active subset, so unlisted-but-in-ceiling tools stay
	// discoverable. The daemon registers it against the full registry; the
	// exposure engine (leaf 05) re-bounds it to a ceiling-filtered view via
	// SetScope when dynamic exposure is on.
	registry.Register(builtin.NewToolSearchTool(registry))

	logger.Info("Registered builtin tools", "count", registry.Count())
}

// detectProjectLanguage probes for common project manifest files and returns
// the primary language, or an empty string when no indicator is found.
func detectProjectLanguage(dir string) string {
	indicators := []struct {
		file string
		lang string
	}{
		{"go.mod", "go"},
		{"package.json", "javascript"},
		{"Cargo.toml", "rust"},
		{"pyproject.toml", "python"},
		{"requirements.txt", "python"},
		{"pom.xml", "java"},
		{"build.gradle", "java"},
		{"build.gradle.kts", "java"},
		{"CMakeLists.txt", "c++"},
		{"Makefile", "make"},
		{"mix.exs", "elixir"},
		{"Gemfile", "ruby"},
	}
	for _, ind := range indicators {
		if _, err := os.Stat(filepath.Join(dir, ind.file)); err == nil {
			return ind.lang
		}
	}
	return ""
}

// registerPlatformTools registers platform introspection tools.
// Called after AgentRegistry is created since platform_agents needs it.
func registerPlatformTools(
	registry *tools.Registry,
	agentRegistry *agent.AgentRegistry,
	statusHandler *StatusHandler,
	mcpManager *mcp.Manager,
	msgBus *bus.MessageBus,
	logger *slog.Logger,
) {
	// Platform status tool - uses StatusHandler.getStatus
	var statusFunc func() map[string]any
	if statusHandler != nil {
		statusFunc = func() map[string]any {
			return map[string]any{
				KeyStatus:        StateRunning,
				"uptime_seconds": time.Since(statusHandler.startTime).Seconds(),
				"version":        "0.2.0-go",
			}
		}
	}
	registry.Register(builtin.NewPlatformStatusTool(statusFunc))

	// Project info tool - resolves current project metadata at call time.
	// The closure receives a workingDir string: when non-empty (set via
	// SetWorkingDirFunc from a session-scoped loop), it probes THAT directory;
	// when empty, it returns "no project bound" -- the daemon's own CWD is
	// almost never the user's project, so probing it is misleading.
	projectInfoFunc := func(workingDir string) map[string]any {
		if workingDir == "" {
			return map[string]any{"status": "no project bound"}
		}
		wd := workingDir
		info := map[string]any{
			"name": filepath.Base(wd),
			"path": wd,
		}
		if branch, err := exec.Command("git", "-C", wd, "branch", "--show-current").Output(); err == nil {
			info["branch"] = strings.TrimSpace(string(branch))
		}
		if statusOut, err := exec.Command("git", "-C", wd, "status", "--porcelain").Output(); err == nil {
			info["dirty"] = strings.TrimSpace(string(statusOut)) != ""
		}
		if lang := detectProjectLanguage(wd); lang != "" {
			info["language"] = lang
		}
		return info
	}
	registry.Register(builtin.NewProjectInfoTool(projectInfoFunc))

	// Platform agents tool
	platformAgentsTool := builtin.NewPlatformAgentsTool(agentRegistry)
	registry.Register(platformAgentsTool)

	// Platform tools tool
	registry.Register(builtin.NewPlatformToolsTool(registry))

	// Delegate task tool (for multi-agent routing)
	registry.Register(builtin.NewDelegateTaskTool(agentRegistry))

	// Request handoff tool (dynamic mid-task agent re-routing)
	agentExistFn := func(agentID string) bool {
		_, ok := agentRegistry.GetSpec(agentID)
		return ok
	}
	handoffTool := builtin.NewRequestHandoffTool(msgBus, agentExistFn)
	// Unknown-target errors list the roster so the calling agent can
	// self-correct (named-agent routing follow-up -- roster agents outside
	// the capability table, executor: acp employees included).
	handoffTool.SetAgentLister(func() []string {
		var names []string
		for _, spec := range agentRegistry.ListSpecs() {
			if spec != nil && spec.Enabled {
				names = append(names, spec.ID)
			}
		}
		return names
	})
	registry.Register(handoffTool)

	// Request review tool (inline review during agent execution)
	registry.Register(builtin.NewRequestReviewTool(agentRegistry, nil))

	// MCP servers tool - lists connected MCP servers
	if mcpManager != nil {
		registry.Register(builtin.NewMCPServersTool(func() []builtin.MCPServerInfo {
			serverNames := mcpManager.ListServers()
			infos := make([]builtin.MCPServerInfo, 0, len(serverNames))
			for _, name := range serverNames {
				info := builtin.MCPServerInfo{
					Name:      name,
					Connected: mcpManager.IsServerConnected(name),
				}
				if client := mcpManager.GetClient(name); client != nil {
					info.ToolCount = len(client.ListTools())
				}
				infos = append(infos, info)
			}
			return infos
		}))
	}

	logger.Debug("Registered platform tools")
}

// registerTemplateTools registers template-related tools if the template
// registry is available. These tools allow agents to discover, invoke, and
// manage prompt templates at runtime.
func registerTemplateTools(
	registry *tools.Registry,
	templateRegistry *templates.Registry,
	logger *slog.Logger,
) {
	if templateRegistry == nil {
		logger.Debug("Template tools not registered: no template registry")
		return
	}

	registry.Register(builtin.NewTemplateInvokeTool(templateRegistry))
	registry.Register(builtin.NewTemplateListTool(templateRegistry))
	registry.Register(builtin.NewTemplateClearTool(templateRegistry))

	logger.Debug("Registered template tools", "template_count", templateRegistry.Count())
}

// registerCollaborationTools registers workspace_yield and initiate_collaboration tools,
// wiring their callbacks into the CollaborationEngine.
func registerCollaborationTools(
	registry *tools.Registry,
	collabEngine *agent.CollaborationEngine,
	logger *slog.Logger,
) {
	if collabEngine == nil {
		logger.Debug("Collaboration tools not registered: no collaboration engine")
		return
	}

	// Workspace yield tool for pair programming turn management
	yieldTool := builtin.NewWorkspaceYieldTool()
	yieldTool.SetCallback(func(ctx context.Context, action, feedback string) error {
		// The yield callback is a no-op at the tool level; the PairProgrammingDriver
		// manages turn state directly via its own TurnManager. The callback exists
		// so the driver can intercept yields when wired through the engine.
		return nil
	})
	registry.Register(yieldTool)

	// Initiate collaboration tool for agent-initiated sessions
	collabTool := builtin.NewInitiateCollaborationTool()
	collabTool.SetCallback(collabEngine.HandleInitiatedCollaboration)
	registry.Register(collabTool)

	logger.Debug("Registered collaboration tools", "tools", "workspace_yield,initiate_collaboration")
}

// setDispatchSubmitter sets the dispatch submitter used by the team.assign
// node-prefix routing. Thread-safe; called by wireClusterResources.
func (c *Components) setDispatchSubmitter(ds rpc.DispatchSubmitter) {
	c.dispatchSubmitterMu.Lock()
	defer c.dispatchSubmitterMu.Unlock()
	c.dispatchSubmitter = ds
}

// getDispatchSubmitter returns the current dispatch submitter. Thread-safe.
func (c *Components) getDispatchSubmitter() rpc.DispatchSubmitter {
	c.dispatchSubmitterMu.RLock()
	defer c.dispatchSubmitterMu.RUnlock()
	return c.dispatchSubmitter
}

// registerTeamTools registers all team tools (including preset teams) with the
// tool registry, wiring their callbacks into the TeamOrchestrator.
// dispatchSubmitterFn is an optional callback that returns the current
// dispatch submitter; when non-nil and an agent ID has the "node:" prefix,
// the task is routed via gRPC dispatch (spec §2.3 α).
func registerTeamTools(
	registry *tools.Registry,
	teamOrch *agent.TeamOrchestrator,
	msgBus *bus.MessageBus,
	logger *slog.Logger,
	dispatchSubmitterFn func() rpc.DispatchSubmitter,
) {
	if teamOrch == nil {
		logger.Debug("Team tools not registered: no team orchestrator")
		return
	}

	callbacks := &builtin.TeamCallbacks{
		CreateTeam: func(ctx context.Context, config builtin.TeamCreateConfig) (string, error) {
			req := agent.TeamStartRequest{
				TaskID:          config.TaskDescription,
				LeadAgent:       config.LeadAgent,
				Roster:          config.Roster,
				TaskDescription: config.TaskDescription,
				MaxConcurrent:   config.MaxConcurrent,
			}
			// Generate a session ID
			req.SessionID = id.Generate("team-")

			// Publish to team.start bus topic so the TeamOrchestrator picks it up
			payload, err := json.Marshal(req)
			if err != nil {
				return "", fmt.Errorf("failed to marshal team start request: %w", err)
			}
			busMsg := &models.BusMessage{
				ID:        id.Generate("team-create-"),
				Type:      models.MessageTypeEvent,
				Topic:     agent.TopicTeamStart,
				Source:    "daemon-team-tools",
				Timestamp: time.Now().UTC(),
				Payload:   payload,
			}
			msgBus.Publish(agent.TopicTeamStart, busMsg)
			logger.Debug("Published team.start event", "session_id", req.SessionID)

			return req.SessionID, nil
		},
		CreatePresetTeam: func(ctx context.Context, presetName string, taskDescription string, maxConcurrentOverride int) (string, error) {
			teamCfg, err := agent.ApplyPreset(presetName, taskDescription)
			if err != nil {
				return "", fmt.Errorf("invalid preset: %w", err)
			}
			if maxConcurrentOverride > 0 {
				teamCfg.MaxConcurrent = maxConcurrentOverride
			}

			req := agent.TeamStartRequest{
				SessionID:       id.Generate("team-"),
				TaskID:          taskDescription,
				LeadAgent:       teamCfg.LeadAgent,
				Roster:          teamCfg.Roster,
				TaskDescription: taskDescription,
				MaxConcurrent:   teamCfg.MaxConcurrent,
				MemberTimeout:   teamCfg.MemberTimeout,
			}

			// Publish to team.start bus topic so the TeamOrchestrator picks it up
			payload, err := json.Marshal(req)
			if err != nil {
				return "", fmt.Errorf("failed to marshal preset team start request: %w", err)
			}
			busMsg := &models.BusMessage{
				ID:        id.Generate("team-preset-"),
				Type:      models.MessageTypeEvent,
				Topic:     agent.TopicTeamStart,
				Source:    "daemon-team-tools",
				Timestamp: time.Now().UTC(),
				Payload:   payload,
			}
			msgBus.Publish(agent.TopicTeamStart, busMsg)
			logger.Debug("Published team.start event for preset", "session_id", req.SessionID, "preset", presetName)

			return req.SessionID, nil
		},
		AssignTask: func(ctx context.Context, teamID string, assignment builtin.TaskAssignment) error {
			// Cluster dispatch: detect "node:<nodeID>:<agentID>" prefix
			// and route to the remote daemon via gRPC dispatch (spec §2.3 α).
			if strings.HasPrefix(assignment.AgentID, "node:") {
				nodeID, remainingAgentID, ok := rpc.SplitNodePrefixedAgentID(assignment.AgentID)
				if ok && nodeID != "" && remainingAgentID != "" {
					if dispatchSubmitterFn != nil {
						ds := dispatchSubmitterFn()
						if ds != nil {
							_, err := rpc.DispatchTaskViaNode(ctx, ds, nodeID, remainingAgentID, assignment.Subtask)
							return err
						}
					}
					return fmt.Errorf("dispatch feature not enabled: cannot route to node %s", nodeID)
				}
				return fmt.Errorf("invalid node-prefixed agent ID: %s", assignment.AgentID)
			}
			return teamOrch.AssignSubtask(ctx, teamID, agent.SubtaskAssignment{
				AgentID:  assignment.AgentID,
				Subtask:  assignment.Subtask,
				Priority: assignment.Priority,
			})
		},
		GetStatus: func(ctx context.Context, teamID string) (*builtin.TeamStatusResult, error) {
			state, err := teamOrch.Status(ctx, teamID)
			if err != nil {
				return nil, err
			}

			memberResults := make(map[string]*builtin.MemberStatusInfo, len(state.MemberResults))
			for agentID, mr := range state.MemberResults {
				memberResults[agentID] = &builtin.MemberStatusInfo{
					AgentID: mr.AgentID,
					Status:  string(mr.Status),
					Output:  mr.Output,
					Error:   mr.Error,
				}
			}

			return &builtin.TeamStatusResult{
				SessionID:     state.SessionID,
				LeadAgent:     state.LeadAgent,
				Phase:         state.Phase,
				MemberResults: memberResults,
			}, nil
		},
		SendMessage: func(ctx context.Context, teamID string, msg builtin.TeamMessage) error {
			return teamOrch.BroadcastMessage(ctx, teamID, agent.TeamBroadcastMessage{
				Content:     msg.Content,
				TargetAgent: msg.TargetAgent,
				MessageType: msg.MessageType,
			})
		},
		SubmitResult: func(ctx context.Context, teamID string, result builtin.MemberResult) error {
			return teamOrch.ReceiveResult(ctx, teamID, agent.TeamMemberResultSubmission{
				AgentID:   result.AgentID,
				Output:    result.Output,
				Status:    result.Status,
				Artifacts: result.Artifacts,
			})
		},
	}

	builtin.RegisterTeamTools(registry, callbacks)

	logger.Debug("Registered team tools with preset support",
		"tools", "platform_team_create,team_preset_create,team_assign,team_status,team_message,team_result",
	)
}

// registerMCPTools registers all tools from MCP servers with the tool registry.
// When sanitizer is non-nil, each MCPTool is configured to scrub result content
// for injection patterns before it reaches the LLM.
func registerMCPTools(
	registry *tools.Registry,
	mcpManager *mcp.Manager,
	sanitizer mcp.Sanitizer,
	logger *slog.Logger,
) {
	if mcpManager == nil {
		return
	}

	// Get all LLM tool definitions from MCP servers
	defs := mcpManager.AllLLMDefinitions()
	if len(defs) == 0 {
		logger.Debug("No MCP tools to register")
		return
	}

	// Register each tool
	for _, def := range defs {
		// Extract server name from the prefixed tool name
		serverName := ""
		if idx := findDot(def.Function.Name); idx > 0 {
			serverName = def.Function.Name[:idx]
		}

		tool := mcp.NewMCPTool(def, mcpManager, serverName)
		if sanitizer != nil {
			tool.SetSanitizer(sanitizer)
		}
		registry.Register(tool)
	}

	logger.Info("Registered MCP tools", "count", len(defs))
}

// newMCPSanitizer adapts a *intsecurity.Orchestrator to the mcp.Sanitizer
// interface. Returns nil when orch is nil or has no InputSanitizer, so the
// caller can pass the result directly to registerMCPTools / SetSanitizer
// without an additional nil-guard.
func newMCPSanitizer(orch *intsecurity.Orchestrator) mcp.Sanitizer {
	if orch == nil || orch.InputSanitizer() == nil {
		return nil
	}
	return mcp.NewSecuritySanitizer(func(text string) mcp.SanitizeResult {
		r := orch.InputSanitizer().Sanitize(text)
		return mcp.SanitizeResult{
			CleanText:       r.CleanText,
			WasModified:     r.WasModified,
			ThreatsDetected: len(r.ThreatsDetected),
		}
	})
}

// findDot finds the index of the first dot in a string.
func findDot(s string) int {
	for i, c := range s {
		if c == '.' {
			return i
		}
	}
	return -1
}

// buildProviderConfigs converts ModelsConfig providers to LLM ModelConfig slice.
//
// Model pick per provider is DETERMINISTIC (a former range-over-map with a
// break picked a random model whenever a provider declared several): the
// provider option defaultModel wins when it names a model present in
// provider.Models; otherwise the sorted-first model id is used. Map
// iteration order is never consulted.
func buildProviderConfigs(cfg *config.ModelsConfig, logger *slog.Logger, loopbackLifecycle map[string]bool) []*llm.ModelConfig {
	if cfg == nil || len(cfg.Providers) == 0 {
		return nil
	}

	// Build a set of disabled providers
	disabled := make(map[string]bool)
	for _, p := range cfg.DisabledProviders {
		disabled[p] = true
	}

	// Sorted provider ids so priority assignment is deterministic too.
	providerIDs := make([]string, 0, len(cfg.Providers))
	for providerID := range cfg.Providers {
		providerIDs = append(providerIDs, providerID)
	}
	sort.Strings(providerIDs)

	var configs []*llm.ModelConfig
	priority := 0

	for _, providerID := range providerIDs {
		provider := cfg.Providers[providerID]
		if disabled[providerID] {
			// Debug stays: disabling a provider is an explicit operator
			// choice, not a silent drop (2026-10-23 outage review).
			logger.Debug("Skipping disabled provider", "provider", providerID)
			continue
		}

		// Skip if no API key and provider requires one (FIX #0004 - allow NoAuth providers).
		// WARN when the provider carries a Lifecycle block on a loopback
		// baseURL: that is an intended local runtime that will NEVER serve
		// failover while skipped -- a silent Debug line here is exactly how
		// the 2026-10-23 outage hid a healthy-looking local model from the
		// pool. Cloud providers without a key stay Debug (common template
		// state: the operator simply has not set that env var).
		if provider.Options.APIKey == "" && !provider.Options.NoAuth {
			if loopbackLifecycle[providerID] {
				logger.Warn("Skipping local-runtime provider without API key -- it will never serve failover; add options.noAuth:true (or apiKey)",
					"provider", providerID,
					"base_url", provider.Options.BaseURL,
					"fix", "set options.noAuth: true in models.json5",
				)
			} else {
				logger.Debug("Skipping provider without API key", "provider", providerID)
			}
			continue
		}

		if len(provider.Models) == 0 {
			continue
		}

		// Deterministic model pick (FROZEN INTERFACE): defaultModel when
		// it names an existing model, else sorted-first model id.
		modelIDs := make([]string, 0, len(provider.Models))
		for modelID := range provider.Models {
			modelIDs = append(modelIDs, modelID)
		}
		sort.Strings(modelIDs)

		pick := modelIDs[0]
		pickReason := "sorted_first"
		if provider.Options.DefaultModel != "" {
			if _, exists := provider.Models[provider.Options.DefaultModel]; exists {
				pick = provider.Options.DefaultModel
				pickReason = "default_model_option"
			} else {
				logger.Debug("Provider defaultModel not found among its models; falling back to sorted-first",
					"provider", providerID,
					"default_model", provider.Options.DefaultModel,
					"fallback", modelIDs[0],
				)
			}
		}
		model := provider.Models[pick]

		caps := make(map[string]bool)
		for _, capName := range model.Capabilities {
			caps[capName] = true
		}

		configs = append(configs, &llm.ModelConfig{
			ProviderID:           providerID,
			BaseURL:              provider.Options.BaseURL,
			ModelID:              model.Name,
			APIKey:               provider.Options.APIKey,
			CostPerMillionInput:  model.InputCost,
			CostPerMillionOutput: model.OutputCost,
			MaxTokens:            model.MaxOutput,
			Temperature:          model.Temperature,
			ContextLimit:         model.ContextLimit,
			Capabilities:         caps,
			TransientRetries:     model.TransientRetries,
		})

		logger.Debug("Added provider config",
			"provider", providerID,
			"model", pick,
			"pick_reason", pickReason,
			"priority", priority,
		)
		priority++
	}

	return configs
}

// skillUsageTrackerAdapter wraps lifecycle.UsageTrackerImpl to implement the
// agent package's local lifecycleUsageTracker interface. The adapter translates
// between agent.lifecycleOutcome (local int) and lifecycle.Outcome (lifecycle
// package's int) since they are structurally incompatible named types.
type skillUsageTrackerAdapter struct {
	tracker *lifecycle.UsageTrackerImpl
}

func (a *skillUsageTrackerAdapter) RecordInjection(skillName string) error {
	return a.tracker.RecordInjection(skillName)
}

func (a *skillUsageTrackerAdapter) RecordOutcome(skillName string, outcome agent.LifecycleOutcome, sessionID string) error {
	var lcOutcome lifecycle.Outcome
	switch outcome {
	case agent.LifecycleOutcomePositive:
		lcOutcome = lifecycle.OutcomePositive
	case agent.LifecycleOutcomeNegative:
		lcOutcome = lifecycle.OutcomeNegative
	default:
		lcOutcome = lifecycle.OutcomeNeutral
	}
	return a.tracker.RecordOutcome(skillName, lcOutcome, sessionID)
}

func (a *skillUsageTrackerAdapter) RecordLowMatchQuery(ctx context.Context, query string, bestScore float64) error {
	return a.tracker.RecordLowMatchQuery(ctx, query, bestScore)
}

// runLoRAConsolidate processes raw research captures into domain datasets
// using the LoRA learning pipeline (internal/learning). Used by the scheduled
// learning job and mirrors `meept learning consolidate`.
func runLoRAConsolidate(cfg config.LearningConfig) error {
	learningDir := cfg.DataDir
	if learningDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("lora consolidate: home dir: %w", err)
		}
		learningDir = filepath.Join(home, ".meept", "learning")
	}
	rawPath := filepath.Join(learningDir, "raw_captures.jsonl")
	datasetsDir := filepath.Join(learningDir, "datasets")
	if err := os.MkdirAll(datasetsDir, 0o755); err != nil {
		return fmt.Errorf("lora consolidate: mkdir datasets: %w", err)
	}

	minQuality := cfg.Capture.MinQualityScore
	if minQuality <= 0 {
		minQuality = 0.6
	}
	maxMB := cfg.Retention.MaxDatasetSizeMB
	if maxMB <= 0 {
		maxMB = 100
	}
	maxBytes := int64(maxMB) * 1024 * 1024

	stats, err := learning.Consolidate(rawPath, datasetsDir, minQuality, maxBytes)
	if err != nil {
		return fmt.Errorf("lora consolidate: %w", err)
	}

	versionsDir := filepath.Join(learningDir, "versions")
	keep := cfg.Retention.KeepVersions
	for _, domain := range stats.DomainsTouched {
		if _, err := learning.CreateSnapshot(domain, datasetsDir, versionsDir); err != nil {
			// Non-fatal: consolidation already succeeded.
			continue
		}
		if _, err := learning.PruneOldVersions(domain, versionsDir, keep); err != nil {
			continue
		}
	}

	meta, err := learning.LoadMetadata(learningDir)
	if err != nil {
		meta = &learning.LearningMetadata{}
	}
	meta.LastConsolidatedAt = time.Now().UTC()
	meta, err = learning.RefreshDomainStats(learningDir, meta)
	if err != nil {
		return fmt.Errorf("lora consolidate: refresh domain stats: %w", err)
	}
	// Keep RawCapturesCount in sync with the immutable log (CLI parity).
	if n, err := countJSONLLines(rawPath); err == nil {
		meta.RawCapturesCount = n
	}
	// Preserve LastAutoTrain across refresh (RefreshDomainStats keeps other fields).
	if err := learning.SaveMetadata(learningDir, meta); err != nil {
		return fmt.Errorf("lora consolidate: save metadata: %w", err)
	}

	// Auto-train: when manual_only is false, enqueue domains past threshold.
	// Training runs asynchronously so the scheduler job is not blocked for hours.
	if !cfg.Training.ManualOnly {
		threshold := cfg.Training.AutoTrainThreshold
		if threshold <= 0 {
			threshold = 500
		}
		model := cfg.Training.DefaultModel
		if model == "" {
			model = "lfm2.5-8b"
		}
		// Reload meta so LastAutoTrain is current.
		if m2, err := learning.LoadMetadata(learningDir); err == nil {
			meta = m2
		}
		for _, domain := range learning.DomainsReadyForTrain(meta, threshold) {
			count := 0
			if ds, ok := meta.DomainStats[domain]; ok {
				count = ds.ExampleCount
			}
			_ = learning.EnqueueAutoTrain(learningDir, learning.PendingAutoTrain{
				Domain:       domain,
				Model:        model,
				ExampleCount: count,
			})
		}
		// Fire-and-forget: process pending train queue in the background.
		go processPendingAutoTrains(learningDir, cfg)
	}

	return nil
}

// processPendingAutoTrains drains the pending auto-train queue by invoking
// scripts/train_lora.py (same path as `meept learning train`). Best-effort:
// failures are marked on metadata and leave the domain retryable.
func processPendingAutoTrains(learningDir string, cfg config.LearningConfig) {
	pending, err := learning.ListPendingAutoTrain(learningDir)
	if err != nil || len(pending) == 0 {
		return
	}
	adaptersDir := cfg.AdaptersDir
	if adaptersDir == "" {
		home, _ := os.UserHomeDir()
		adaptersDir = filepath.Join(home, ".meept", "adapters")
	}
	datasetsDir := filepath.Join(learningDir, "datasets")
	scriptPath := filepath.Join("scripts", "train_lora.py")
	if _, err := os.Stat(scriptPath); err != nil {
		// Try absolute path relative to executable workdir is project root.
		return
	}

	for _, p := range pending {
		_ = learning.MarkAutoTrainStarted(learningDir, p.Domain, p.Model, p.ExampleCount)
		datasetPath := filepath.Join(datasetsDir, p.Domain+".jsonl")
		if _, err := os.Stat(datasetPath); err != nil {
			_ = learning.MarkAutoTrainFailed(learningDir, p.Domain, p.Model, p.ExampleCount)
			_ = learning.ClearPendingAutoTrain(learningDir, p.Domain, p.Model)
			continue
		}
		// Versioned output dir (mirror CLI nextAdapterVersion logic).
		ver := nextAdapterVersionDir(adaptersDir, p.Domain, p.Model)
		outputDir := filepath.Join(adaptersDir, p.Domain, fmt.Sprintf("%s-v%d", p.Model, ver))
		_ = os.MkdirAll(outputDir, 0o755)

		trainArgs := []string{
			scriptPath,
			"--model", p.Model,
			"--dataset", datasetPath,
			"--output", outputDir,
		}
		configName := map[string]string{
			"lfm2.5-8b":   "lora_lfm2.5_8b.yaml",
			"lfm2.5-1.2b": "lora_lfm2.5_1.2b.yaml",
		}[p.Model]
		if configName != "" {
			cfgPath := filepath.Join("config", "training", configName)
			if _, err := os.Stat(cfgPath); err == nil {
				trainArgs = append(trainArgs, "--config", cfgPath)
			}
		}
		cmd := exec.Command("python", trainArgs...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			_ = learning.MarkAutoTrainFailed(learningDir, p.Domain, p.Model, p.ExampleCount)
			_ = learning.ClearPendingAutoTrain(learningDir, p.Domain, p.Model)
			continue
		}
		// Post-training hook for registry regeneration.
		hookPath := filepath.Join("hooks", "on_adapter_trained.sh")
		if _, err := os.Stat(hookPath); err == nil {
			hook := exec.Command("bash", hookPath, p.Domain, p.Model, outputDir, adaptersDir, datasetsDir)
			_ = hook.Run()
		}
		_ = learning.MarkAutoTrainCompleted(learningDir, p.Domain, p.Model, p.ExampleCount)
		_ = learning.ClearPendingAutoTrain(learningDir, p.Domain, p.Model)
	}
}

// nextAdapterVersionDir returns the next free -vN under adaptersDir/domain for model.
func nextAdapterVersionDir(adaptersDir, domain, model string) int {
	domainDir := filepath.Join(adaptersDir, domain)
	entries, err := os.ReadDir(domainDir)
	if err != nil {
		return 1
	}
	prefix := model + "-v"
	maxVer := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		numStr := strings.TrimPrefix(name, prefix)
		n := 0
		valid := true
		for _, c := range numStr {
			if c < '0' || c > '9' {
				valid = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if valid && n > maxVer {
			maxVer = n
		}
	}
	return maxVer + 1
}

// countJSONLLines counts non-empty lines in a JSONL file. Missing file → 0.
func countJSONLLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	defer f.Close()
	count := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			count++
		}
	}
	return count, sc.Err()
}

// learningPipelineAdapter wraps selfimprove.LearningPipeline to implement agent.LearningPipeline.
type learningPipelineAdapter struct {
	pipeline *selfimprove.LearningPipeline
}

func (a *learningPipelineAdapter) Judge(ctx context.Context, trajectory agent.Trajectory) (*agent.JudgmentResult, error) {
	// Convert agent.Trajectory to selfimprove.Trajectory
	steps := make([]selfimprove.TrajectoryStep, len(trajectory.Steps))
	for i, s := range trajectory.Steps {
		steps[i] = selfimprove.TrajectoryStep{
			Action:  s.Action,
			Input:   s.Input,
			Output:  s.Output,
			Success: s.Success,
		}
	}

	siTrajectory := selfimprove.Trajectory{
		ID:        trajectory.ID,
		SessionID: trajectory.SessionID,
		Domain:    trajectory.Domain,
		Steps:     steps,
		Outcome: selfimprove.TrajectoryOutcome{
			Success:       trajectory.Outcome.Success,
			Quality:       trajectory.Outcome.Quality,
			Feedback:      trajectory.Outcome.Feedback,
			TaskCompleted: trajectory.Outcome.TaskCompleted,
		},
	}

	result, err := a.pipeline.Judge(ctx, siTrajectory)
	if err != nil {
		return nil, err
	}

	return &agent.JudgmentResult{
		Quality:     result.Quality,
		ShouldLearn: result.ShouldStore,
		Reason:      result.Reason,
	}, nil
}

func (a *learningPipelineAdapter) Distill(ctx context.Context, trajectory agent.Trajectory, judgment *agent.JudgmentResult) ([]*agent.LearnedPattern, error) {
	// Convert agent.Trajectory to selfimprove.Trajectory
	steps := make([]selfimprove.TrajectoryStep, len(trajectory.Steps))
	for i, s := range trajectory.Steps {
		steps[i] = selfimprove.TrajectoryStep{
			Action:  s.Action,
			Input:   s.Input,
			Output:  s.Output,
			Success: s.Success,
		}
	}

	siTrajectory := selfimprove.Trajectory{
		ID:        trajectory.ID,
		SessionID: trajectory.SessionID,
		Domain:    trajectory.Domain,
		Steps:     steps,
		Outcome: selfimprove.TrajectoryOutcome{
			Success:       trajectory.Outcome.Success,
			Quality:       trajectory.Outcome.Quality,
			Feedback:      trajectory.Outcome.Feedback,
			TaskCompleted: trajectory.Outcome.TaskCompleted,
		},
	}

	siJudgment := &selfimprove.JudgmentResult{
		Quality:          judgment.Quality,
		Correctness:      judgment.Quality, // Approximate from Quality
		Efficiency:       judgment.Quality, // Approximate from Quality
		Generalizability: 0.7,              // Default: assume moderate generalizability
		ShouldStore:      judgment.ShouldLearn,
		Reason:           judgment.Reason,
	}

	patterns, err := a.pipeline.Distill(ctx, siTrajectory, siJudgment)
	if err != nil {
		return nil, err
	}

	result := make([]*agent.LearnedPattern, len(patterns))
	for i, p := range patterns {
		result[i] = &agent.LearnedPattern{
			ID:          p.ID,
			Type:        string(p.Type),
			Domain:      p.Domain,
			Description: p.Description,
			Pattern:     p.Pattern,
			Confidence:  p.Confidence,
		}
	}

	return result, nil
}

func (a *learningPipelineAdapter) StorePattern(ctx context.Context, pattern *agent.LearnedPattern) error {
	siPattern := &selfimprove.LearnedPattern{
		ID:          pattern.ID,
		Type:        selfimprove.PatternType(pattern.Type),
		Domain:      pattern.Domain,
		Description: pattern.Description,
		Pattern:     pattern.Pattern,
		Confidence:  pattern.Confidence,
	}
	return a.pipeline.StorePattern(ctx, siPattern)
}

func (a *learningPipelineAdapter) Retrieve(ctx context.Context, query, domain string, k int) ([]*agent.LearnedPattern, error) {
	patterns, err := a.pipeline.Retrieve(ctx, query, domain, k)
	if err != nil {
		return nil, err
	}

	result := make([]*agent.LearnedPattern, len(patterns))
	for i, p := range patterns {
		result[i] = &agent.LearnedPattern{
			ID:          p.ID,
			Type:        string(p.Type),
			Domain:      p.Domain,
			Description: p.Description,
			Pattern:     p.Pattern,
			Confidence:  p.Confidence,
		}
	}

	return result, nil
}

// initializeCodeIntel sets up code intelligence (AST and LSP).
func (c *Components) initializeCodeIntel(cfg *config.Config, pendingChangesRegistry *builtin.PendingChangesRegistry, logger *slog.Logger) {
	logger.Info("Initializing code intelligence")

	// Initialize AST parser manager
	astConfig := ast.ParserConfig{
		CacheEnabled: cfg.CodeIntel.AST.CacheEnabled,
		CacheMaxSize: cfg.CodeIntel.AST.CacheMaxSize,
		CacheTTL:     time.Duration(cfg.CodeIntel.AST.CacheTTLMinutes) * time.Minute,
	}

	c.ASTParser = ast.NewParserManager(astConfig)
	logger.Info("AST parser manager initialized",
		"cache_enabled", astConfig.CacheEnabled,
		"cache_max_size", astConfig.CacheMaxSize,
	)

	// Register AST tools
	if tool, err := codetools.NewASTParseTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST parse tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewASTSymbolsTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST symbols tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewASTQueryTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST query tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewASTEditTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST edit tool", "error", err)
	} else {
		if pendingChangesRegistry != nil {
			tool.SetPendingChangesRegistry(pendingChangesRegistry)
		}
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewResolveASTEditTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize resolve AST edit tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	logger.Debug("Registered AST tools")

	// Initialize LSP manager if servers are configured.
	// rootURI is empty at init; set per-session when a project is bound.
	// The daemon's own CWD is never the user's workspace.
	if len(cfg.CodeIntel.LSP.Servers) > 0 {
		rootURI := ""

		lspOpts := []lsp.ManagerOption{
			lsp.WithManagerLogger(logger.With("component", "lsp")),
			lsp.WithRootURI(rootURI),
		}

		c.LSPManager = lsp.NewManager(cfg.CodeIntel.LSP, lspOpts...)
		logger.Info("LSP manager initialized",
			"configured_servers", len(cfg.CodeIntel.LSP.Servers),
			"auto_start", cfg.CodeIntel.LSP.AutoStartServers,
		)

		// Register LSP tools
		if tool, err := codetools.NewLSPDefinitionTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP definition tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPReferencesTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP references tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPHoverTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP hover tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPSymbolsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP symbols tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPDiagnosticsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP diagnostics tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPRenameTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP rename tool", "error", err)
		} else {
			if pendingChangesRegistry != nil {
				tool.SetPendingChangesRegistry(pendingChangesRegistry)
			}
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPRenameFilesTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP rename files tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPCodeActionsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP code actions tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPTypeDefinitionTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP type definition tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPImplementationTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP implementation tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPDocumentSymbolsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP document symbols tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPFormatTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP format tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := builtin.NewLSPNavigateTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP navigate tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		logger.Debug("Registered LSP tools")

		// Wire LSP writethrough notifier into file tools
		lspNotifier := builtin.NewLSPWriteNotifier(c.LSPManager, cfg.CodeIntel.LSP, logger.With("component", "lsp-writethrough"))
		if lspNotifier != nil {
			if tool := c.ToolRegistry.Get("file_write"); tool != nil {
				if wt, ok := tool.(interface {
					SetLSPNotifier(builtin.LSPWriteNotifier)
				}); ok {
					wt.SetLSPNotifier(lspNotifier)
					logger.Debug("Wired LSP writethrough into file_write tool")
				}
			}
			if tool := c.ToolRegistry.Get("file_edit"); tool != nil {
				if wt, ok := tool.(interface {
					SetLSPNotifier(builtin.LSPWriteNotifier)
				}); ok {
					wt.SetLSPNotifier(lspNotifier)
					logger.Debug("Wired LSP writethrough into file_edit tool")
				}
			}
		}

		// Wire AST block resolver into file_edit tool
		if tool := c.ToolRegistry.Get("file_edit"); tool != nil {
			if et, ok := tool.(interface {
				SetBlockResolver(builtin.BlockResolver)
			}); ok {
				blockResolver := builtin.NewASTBlockResolver(c.ASTParser, context.Background())
				et.SetBlockResolver(blockResolver)
				logger.Debug("Wired AST block resolver into file_edit tool")
			}
		}
	} else {
		logger.Info("LSP tools not registered (no servers configured)")
	}

	logger.Info("Code intelligence initialized")
}

// initializeDebugTools sets up DAP debugging support.
func (c *Components) initializeDebugTools(registry *tools.Registry, checker *security.PermissionChecker, logger *slog.Logger) {
	c.DebugManager = debug.NewManager()
	debugTool := builtin.NewDebugTool(c.DebugManager, checker)
	registry.Register(debugTool)
	logger.Info("Debug tools registered")
}

// initializeOAuth creates the shared encrypted token store and refresh manager.
// The refresh manager is NOT started here; it is started in Components.Start(ctx).
func (c *Components) initializeOAuth(cfg *config.Config, logger *slog.Logger) {
	if !cfg.OAuth.Enabled {
		logger.Debug("OAuth token management disabled")
		return
	}

	oauthLogger := logger.With("component", "oauth")

	// Resolve encryption key: user-provided (config or env) or machine-derived.
	userKey := cfg.OAuth.EncryptionKey
	if userKey == "" {
		userKey = os.Getenv("MEEPT_OAUTH_ENCRYPTION_KEY")
	}
	enc, err := authpkg.NewEncryptionKey(userKey)
	if err != nil {
		oauthLogger.Warn("failed to create encryption key; OAuth tokens will not be available", "error", err)
		return
	}

	// Create the token store.
	tokenDir := cfg.OAuth.TokenDir
	if tokenDir == "" {
		tokenDir = filepath.Join(os.Getenv("HOME"), ".meept", "oauth")
	} else {
		tokenDir = os.ExpandEnv(tokenDir)
	}
	tokenStore := authpkg.NewTokenStoreDir(tokenDir, enc)
	if err := tokenStore.Init(); err != nil {
		oauthLogger.Warn("failed to init token store directory", "path", tokenDir, "error", err)
		return
	}

	// Apply per-provider config overrides from the OAuth config section.
	if len(cfg.OAuth.Providers) > 0 {
		for providerID, entry := range cfg.OAuth.Providers {
			if entry.ClientID != "" || entry.ClientSecret != "" {
				oauthLogger.Debug("provider config override applied",
					"provider", providerID,
					"has_client_id", entry.ClientID != "",
					"has_client_secret", entry.ClientSecret != "",
				)
			}
		}
	}

	// Create the refresh manager (started in Components.Start).
	marginStr := cfg.OAuth.RefreshMargin
	if marginStr == "" {
		marginStr = "10m"
	}
	margin, err := time.ParseDuration(marginStr)
	if err != nil {
		oauthLogger.Warn("invalid refresh_margin, using default 10m", "value", marginStr, "error", err)
		margin = 10 * time.Minute
	}

	c.TokenStore = tokenStore
	c.RefreshManager = authpkg.NewRefreshManager(tokenStore, authpkg.WithRefreshMargin(margin))
	oauthLogger.Info("OAuth token management initialized",
		"token_dir", tokenDir,
		"refresh_margin", margin,
	)
}

// registerOAuthProviders checks the token store for OAuth providers that have
// stored tokens and are configured as LLM endpoints. For each such provider, a
// ModelConfig is created and added to the provider manager dynamically.
func (c *Components) registerOAuthProviders(pm *llm.ProviderManager, logger *slog.Logger) {
	if c.TokenStore == nil {
		return
	}

	// List stored tokens to discover which OAuth providers are authenticated.
	stored, err := c.TokenStore.List()
	if err != nil {
		logger.Warn("failed to list OAuth tokens; skipping dynamic provider registration", "error", err)
		return
	}

	// Build a set of provider IDs already present in the static models config
	// to avoid duplicates.
	existingProviders := make(map[string]bool)
	if c.ModelsConfig != nil {
		for providerID := range c.ModelsConfig.Providers {
			existingProviders[providerID] = true
		}
	}

	priority := 100 // Dynamic providers get lower priority than static ones.
	for _, info := range stored {
		// Only register providers that have LLM endpoint configuration
		// (i.e., they appear in the OAuthProviders registry with a BaseURL).
		providerCfg, err := authpkg.ResolveProviderConfig(info.Provider)
		if err != nil {
			continue
		}
		if providerCfg.BaseURL == "" {
			// Not an LLM provider (e.g. google-calendar is calendar-only).
			continue
		}
		if existingProviders[info.Provider] {
			continue
		}

		modelCfg := &llm.ModelConfig{
			ProviderID:    info.Provider,
			BaseURL:       providerCfg.BaseURL,
			ModelID:       info.Provider, // Use provider ID as model ID placeholder
			OAuthProvider: info.Provider,
			ExtraHeaders:  providerCfg.ExtraHeaders,
		}

		pm.AddProvider(modelCfg, priority)
		priority++
		logger.Info("registered OAuth-backed LLM provider",
			"provider", info.Provider,
			"base_url", providerCfg.BaseURL,
		)
	}
}

// initializeCalendar sets up Google Calendar integration including OAuth token management,
// calendar tools, and optional reminder watcher.
func (c *Components) initializeCalendar(cfg *config.Config, msgBus *bus.MessageBus, logger *slog.Logger) {
	calLogger := logger.With("component", "calendar")

	// Use the shared OAuth token store created by initializeOAuth.
	if c.TokenStore == nil {
		calLogger.Warn("oauth token store not available; skipping calendar initialization")
		return
	}

	// Resolve a valid access token via the shared token store.
	accessToken, err := calendar.GetAccessToken(context.Background(), c.TokenStore)
	if err != nil {
		calLogger.Warn("no valid calendar token found; run 'meept config oauth connect google-calendar' to authenticate", "error", err)
		return
	}

	calendarID := cfg.Calendar.CalendarID
	if calendarID == "" {
		calendarID = "primary"
	}

	calClient, err := calendar.NewClient(calendar.ClientConfig{
		AccessToken: accessToken,
		CalendarID:  calendarID,
	}, calLogger)
	if err != nil {
		calLogger.Error("failed to create calendar client", "error", err)
		return
	}
	c.CalendarClient = calClient

	// Register calendar tools
	c.ToolRegistry.Register(builtin.NewCalendarListTool(calClient))
	c.ToolRegistry.Register(builtin.NewCalendarCreateTool(calClient))
	c.ToolRegistry.Register(builtin.NewCalendarQuickAddTool(calClient))
	c.ToolRegistry.Register(builtin.NewCalendarTodayTool(calClient))
	calLogger.Info("calendar tools registered", "calendar_id", calendarID)

	// Start reminder watcher if enabled
	if cfg.Calendar.ReminderEnabled {
		checkInterval := cfg.Calendar.ReminderCheckInterval
		if checkInterval <= 0 {
			checkInterval = 5 * time.Minute
		}
		advanceMinutes := cfg.Calendar.ReminderAdvanceMinutes
		if advanceMinutes <= 0 {
			advanceMinutes = 10
		}

		var publish func(string, map[string]any)
		if msgBus != nil {
			publish = func(topic string, data map[string]any) {
				msg, _ := models.NewBusMessage(models.MessageTypeEvent, "calendar", data)
				msgBus.Publish(topic, msg)
			}
		}

		watcher := calendar.NewReminderWatcher(calClient, publish, calendar.ReminderWatcherConfig{
			Interval:       checkInterval,
			AdvanceMinutes: advanceMinutes,
		}, calLogger)

		c.CalendarReminder = watcher
		// Note: CalendarReminder.Start() is called in Components.Start(ctx) with proper context
		calLogger.Info("calendar reminder watcher configured",
			"check_interval", checkInterval,
			"advance_minutes", advanceMinutes,
		)
	}
}

// initializeSkills sets up the skills system with lazy loading. The
// hot-reload watcher publishes skills/change onto the bus stored at
// construction time (c.msgBus may be nil until Start-time wiring; a nil bus
// means watch+reload without the TUI/GUI refresh event). The bus-aware
// initializeSkillsWithBus below is the single entry point (line 1743).
//
// initializeSkillsWithBus is initializeSkills with an explicit bus handle
// for the skill hot-reload watcher (04-tool-surface leaf 03).
func (c *Components) initializeSkillsWithBus(cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
	// Build discovery options
	discoveryOpts := []skills.DiscoveryOption{
		skills.WithDiscoveryLogger(logger.With("component", "skills-discovery")),
	}
	// Build base tiers (DefaultTiers may include Hermes auto-discovery)
	baseTiers := skills.DefaultTiers()

	// Override Hermes tier based on config
	if !cfg.Skills.AutoDiscoverHermes {
		// Remove any auto-discovered Hermes tier
		filtered := make([]skills.DiscoveryTier, 0, len(baseTiers))
		for _, t := range baseTiers {
			if t.Priority == skills.PriorityHermes {
				continue
			}
			filtered = append(filtered, t)
		}
		baseTiers = filtered
	} else if cfg.Skills.HermesSkillsDir != "" && cfg.Skills.HermesSkillsDir != "~/.hermes/skills" {
		// Replace auto-discovered Hermes tier with configured path
		for i := range baseTiers {
			if baseTiers[i].Priority == skills.PriorityHermes {
				baseTiers[i].Path = cfg.Skills.HermesSkillsDir
				break
			}
		}
		// If no Hermes tier was auto-discovered but config specifies a dir, add it
		found := false
		for _, t := range baseTiers {
			if t.Priority == skills.PriorityHermes {
				found = true
				break
			}
		}
		if !found {
			if info, err := os.Stat(cfg.Skills.HermesSkillsDir); err == nil && info.IsDir() {
				baseTiers = append(baseTiers, skills.DiscoveryTier{
					Path:     cfg.Skills.HermesSkillsDir,
					Priority: skills.PriorityHermes,
				})
			}
		}
	}

	// Always pass tiers (with Hermes config overrides) to discovery
	if len(cfg.Skills.SearchPaths) > 0 {
		customTiers := make([]skills.DiscoveryTier, len(cfg.Skills.SearchPaths))
		for i, path := range cfg.Skills.SearchPaths {
			customTiers[i] = skills.DiscoveryTier{
				Path:     path,
				Priority: skills.PriorityUser, // Same priority as user-global
			}
		}
		discoveryOpts = append(discoveryOpts, skills.WithTiers(
			append(baseTiers, customTiers...),
		))
	} else {
		discoveryOpts = append(discoveryOpts, skills.WithTiers(baseTiers))
	}

	hermesTierCount := 0
	for _, t := range baseTiers {
		if t.Priority == skills.PriorityHermes {
			hermesTierCount++
		}
	}

	// Add ClaudeSource to discover skills from ~/.claude/skills/, but ONLY when
	// explicitly enabled (skills.claude_skills_enabled, default false).
	// Claude uses a different skill format, so it is wired separately from the
	// file tiers rather than as a tier. Leaving it on by default injected
	// unrelated Claude skills into agent turns on a name-only match.
	if cfg.Skills.ClaudeSkillsEnabled {
		discoveryOpts = append(discoveryOpts, skills.WithSources(skills.NewClaudeSource(logger)))
		logger.Info("Claude skill discovery enabled", "path", "~/.claude/skills")
	} else {
		logger.Debug("Claude skill discovery disabled", "config_key", "skills.claude_skills_enabled")
	}
	logger.Info("Skills discovery tiers configured",
		"total_tiers", len(baseTiers),
		"hermes_enabled", hermesTierCount > 0,
		"auto_discover_hermes", cfg.Skills.AutoDiscoverHermes,
	)

	// Create discovery
	discovery := skills.NewDiscovery(discoveryOpts...)

	// Discover metadata only (lightweight index, no bodies)
	indexEntries, err := discovery.DiscoverMetadataOnly()
	if err != nil {
		logger.Warn("Skill metadata discovery failed", "error", err)
	} else {
		// Create skill index from metadata
		c.SkillIndex = skills.NewSkillIndex()
		c.SkillIndex.IndexAll(indexEntries)
		logger.Info("Skill index built",
			"count", c.SkillIndex.Count(),
			"tags", len(c.SkillIndex.AllTags()),
			"capabilities", len(c.SkillIndex.AllCapabilities()),
		)

		// Branch 01 #103 / C1: install the rescan source so a turn-boundary
		// SkillIndex.Refresh() (settled by CapabilitiesBuilder.refreshIfNeeded)
		// re-reads the on-disk skill tiers. Without this the bare index holds no
		// discovery source and Refresh would only clear the dirty flag, leaving
		// mid-session skill writes invisible until a restart. Discovery is
		// lightweight (metadata-only, no bodies) and runs off the index mutex.
		c.SkillIndex.SetRescanSource(discovery.DiscoverMetadataOnly)

		// Embedding-rank ordering of the model-facing skill listing
		// (token-efficiency branch 04 leaf 02; Q4 user ruling: always
		// rank, never hide/cap). Opt-in: [skills.ranking].enabled false
		// (the default) wires NOTHING — the listing stays alphabetical,
		// byte-identical to leaf 01. Enabled without a base_url degrades
		// to alphabetical with a warning; ranking itself is order-only
		// and any embedding failure never fails an episode.
		if cfg.Skills.Ranking.Enabled {
			if strings.TrimSpace(cfg.Skills.Ranking.BaseURL) == "" {
				logger.Warn("skills.ranking enabled but base_url empty; skill listing stays alphabetical")
			} else {
				timeout := 2 * time.Second
				if cfg.Skills.Ranking.TimeoutSeconds > 0 {
					timeout = time.Duration(cfg.Skills.Ranking.TimeoutSeconds) * time.Second
				}
				c.SkillIndex.SetEmbedder(agent.NewSkillRankingEmbedder(
					cfg.Skills.Ranking.BaseURL, cfg.Skills.Ranking.Model, timeout,
				))
				logger.Info("Skill ranking embedder wired",
					"base_url", cfg.Skills.Ranking.BaseURL,
					"model", cfg.Skills.Ranking.Model,
					"timeout", timeout.String(),
				)
			}
		}

		// Build capability index for metadata-driven skill matching
		c.CapabilityIndex = skills.BuildCapabilityIndex(
			c.SkillIndex,
			skills.WithCapabilityLogger(logger.With("component", "capability-index")),
		)
		logger.Info("Capability index built",
			"skills", c.CapabilityIndex.SkillCount(),
			"keywords", c.CapabilityIndex.KeywordCount(),
		)

		// Create lazy loader with LRU cache
		cacheSize := 50 // Default cache size
		if cfg.Skills.CacheSize > 0 {
			cacheSize = cfg.Skills.CacheSize
		}
		c.SkillLoader = skills.NewLazySkillLoader(
			c.SkillIndex,
			skills.WithLoaderLogger(logger.With("component", "skills-loader")),
			skills.WithCacheSize(cacheSize),
		)
		logger.Debug("Skills lazy loader initialized", "cache_size", cacheSize)
	}

	// Create registry (for backwards compatibility)
	// Register skills from metadata (bodies will be loaded on-demand)
	c.SkillRegistry = skills.NewRegistry(
		skills.WithRegistryLogger(logger.With("component", "skills-registry")),
	)

	// Load full skills for registry (for backwards compatibility with existing
	// code that walks the registry eagerly at startup). A fully lazy registry
	// would require reworking every RegisterAll consumer -- the SkillIndex
	// above is already metadata-only, and SkillLoader already provides
	// on-demand loading for new consumers, which covers the common hot path.
	// Full lazy conversion of the registry is tracked as a separate concern
	// in docs/bugs-and-gaps.md (issue #33, scope-deferred).
	discovered, err := discovery.Discover()
	if err != nil {
		logger.Warn("Skill discovery failed", "error", err)
	} else {
		c.SkillRegistry.RegisterAll(discovered)
		logger.Info("Skills loaded into registry", "count", len(discovered))
	}

	// Wire registry into skill writer so archive/restore keeps registry in sync.
	if c.SkillWriter != nil {
		c.SkillWriter.SetRegistry(c.SkillRegistry)
	}

	// Hot-reload watcher (04-tool-surface leaf 03, contract B3): watch the
	// two canonical discovery roots (project .meept/skills + user
	// ~/.meept/skills); on a change under <root>/<skill>/SKILL.md or
	// <root>/<skill>.md invalidate the loader cache, re-discover metadata,
	// rebuild the index, and publish skills/change AFTER the commit. The
	// bus publish reuses the watcher's typed TopicSkillChange topic (TUI/GUI
	// refresh is fire-and-forget). The watcher follows the components ctx so
	// daemon shutdown also stops it. Best-effort: a watcher construction
	// failure logs and continues (skills still work; they just need a
	// restart to pick up changes).
	if c.SkillLoader != nil && c.SkillIndex != nil {
		var watchedRoots []string
		for _, t := range baseTiers {
			if t.Priority == skills.PriorityProject || t.Priority == skills.PriorityUser {
				watchedRoots = append(watchedRoots, t.Path)
			}
		}
		if len(watchedRoots) > 0 {
			watcher, err := skills.NewSkillWatcher(skills.SkillWatcherConfig{
				Roots:  watchedRoots,
				Loader: c.SkillLoader,
				Discover: func(ctx context.Context) ([]*skills.SkillIndexEntry, error) {
					entries, err := discovery.DiscoverMetadataOnly()
					if err != nil {
						return entries, err
					}
					// Hot-reload surfaces the same durable catalog through the
					// existing skills.list RPC (registry.List), which otherwise
					// stays frozen at the boot population: the watcher's metadata
					// rescan updates the index (loader/context) but never the
					// backwards-compat registry, so a skill written to a discovery
					// root is invisible to skills.list until a restart. Re-run the
					// body-bearing discovery and swap the registry to the fresh
					// set — the same population the boot path performs (leaf 03
					// hot-reload contract: visible WITHOUT a restart). Best-effort:
					// a registry re-discover failure logs and leaves the previous
					// registry in place (the index still hot-reloads).
					if c.SkillRegistry != nil {
						if full, ferr := discovery.Discover(); ferr == nil {
							c.SkillRegistry.Clear()
							c.SkillRegistry.RegisterAll(full)
						} else {
							logger.Warn("skill watcher: registry re-discover failed", "error", ferr)
						}
					}
					return entries, nil
				},
				Index:  c.SkillIndex,
				Bus:    msgBus,
				Logger: logger.With("component", "skills-watcher"),
			})
			if err != nil {
				logger.Warn("skill hot-reload watcher not armed", "error", err)
			} else {
				c.SkillWatcher = watcher
				logger.Info("skill hot-reload watcher armed", "roots", len(watchedRoots))
			}
		}
	}

	// Wire the skill writer's post-write change notifier into the branch-1
	// index dirty flag (C1): every skill write marks the index dirty so the
	// next-turn refresh re-reads the on-disk tiers. SkillIndex is nil when
	// discovery failed above, in which case the writer simply stays un-wired
	// (writes still land on disk; the index was never populated anyway).
	if c.SkillWriter != nil && c.SkillIndex != nil {
		idx := c.SkillIndex
		c.SkillWriter.SetChangeNotifier(func(skillName string) {
			idx.MarkDirty()
		})
	}

	// Construct skill evolver + scheduler (closed-loop skill evolution).
	// Requires: usage tracker, writer, registry, capability index, verifier,
	// learning pipeline -- all constructed above. Gated on cfg.Skills.Evolver.Enabled.
	// NOTE: extracted to initializeSkillEvolver and invoked AFTER NewComponents'
	// tracker/writer/PlanManager construction (see daemon.go) -- when this block
	// lived inline it executed BEFORE c.SkillUsageTracker/c.SkillWriter were
	// assigned, so the nil-gate was always false and the evolver never
	// constructed (found by the wiki smoke test, 2026-08-29).
	if c.SkillUsageTracker != nil && c.SkillWriter != nil {
		c.initializeSkillEvolver(cfg, logger)
	}

	// Create executor if we have a resolver
	if c.LLMResolver != nil {
		executorOpts := []skills.ExecutorOption{
			skills.WithExecutorLogger(logger.With("component", "skills-executor")),
		}
		if c.LLMClient != nil {
			executorOpts = append(executorOpts, skills.WithClient(c.LLMClient))
		}

		// Add lazy loader to executor
		if c.SkillLoader != nil {
			executorOpts = append(executorOpts, skills.WithLazyLoader(c.SkillLoader))
		}

		// Wire Hermes compatibility options
		if cfg.Skills.ValidatePrerequisites {
			executorOpts = append(executorOpts,
				skills.WithValidatePrerequisites(true),
				skills.WithPrerequisiteChecker(skills.NewDefaultPrerequisiteChecker(logger.With("component", "skills-prereqs"))),
			)
		}
		// requires-tools gating (skills-discovery-02): consult the LIVE tool
		// registry at execution time, not a snapshot -- builtin tools
		// register after initializeSkills and MCP tools come and go with
		// their servers. A skill listing unavailable tools fails before any
		// LLM call (checkRequiredTools runs pre-flight in the executor).
		if c.ToolRegistry != nil {
			executorOpts = append(executorOpts,
				skills.WithToolAvailability(func(toolName string) bool {
					return c.ToolRegistry.Get(toolName) != nil
				}),
			)
		}
		executorOpts = append(executorOpts,
			skills.WithToolMapper(skills.NewHermesToolMapper(logger.With("component", "skills-toolmapper"))),
		)

		c.SkillExecutor = skills.NewExecutor(c.LLMResolver, executorOpts...)
		logger.Info("Skills executor initialized with Hermes compatibility",
			"validate_prerequisites", cfg.Skills.ValidatePrerequisites,
		)
	} else {
		logger.Warn("Skills executor not created - no LLM resolver available")
	}

}

// initializeTemplates sets up the templates system with discovery and registry.
func (c *Components) initializeTemplates(_ *config.Config, logger *slog.Logger) {
	// Templates share the skills enabled flag since they use the same
	// discovery mechanism. Templates can still be useful even without skills.
	discoveryOpts := []templates.DiscoveryOption{
		templates.WithDiscoveryLogger(logger.With("component", "templates-discovery")),
	}

	// Create discovery
	c.TemplateDiscovery = templates.NewDiscovery(discoveryOpts...)

	// Create registry
	c.TemplateRegistry = templates.NewRegistry(
		templates.WithRegistryLogger(logger.With("component", "templates-registry")),
	)

	// Discover and load templates
	if err := c.TemplateRegistry.LoadFromDiscovery(c.TemplateDiscovery); err != nil {
		logger.Warn("Template discovery failed", "error", err)
	} else {
		logger.Info("Templates loaded into registry",
			"count", c.TemplateRegistry.Count(),
		)
	}
}

// persistenceStatus maps the DegradedPersistence flag to the status key
// value (HI-2): "degraded" when the session store is the in-memory
// fallback (sessions do not survive restart), "durable" for the normal
// SQLite-backed store.
func persistenceStatus(degraded bool) string {
	if degraded {
		return "degraded"
	}
	return "durable"
}

// StatusHandler handles status.request messages on the bus.
type StatusHandler struct {
	bus           *bus.MessageBus
	logger        *slog.Logger
	startTime     time.Time
	cancel        context.CancelFunc
	budgetTracker *llm.Budget
	// deterministicTools mirrors the [agent.tools].deterministic_tools
	// gate (OR'd with the MEEPT_DETERMINISTIC_TOOLS env override) so the
	// `status` payload can disclose cached-fetch mode to meept-bench.
	deterministicTools bool
	// degradedPersistence mirrors Components.DegradedPersistence (HI-2):
	// the bus status.response payload (what the RPC proxy's "status"
	// method returns) carries "persistence":"degraded" when the session
	// store fell back to in-memory after an explicit
	// daemon.allow_in_memory opt-in.
	degradedPersistence bool
}

// StatusHandlerOption is a functional option for configuring StatusHandler.
type StatusHandlerOption func(*StatusHandler)

// WithBudgetTracker sets the budget tracker for status reporting.
func WithBudgetTracker(budget *llm.Budget) StatusHandlerOption {
	return func(h *StatusHandler) {
		h.budgetTracker = budget
	}
}

// NewStatusHandler creates a new status handler.
func NewStatusHandler(msgBus *bus.MessageBus, logger *slog.Logger, opts ...StatusHandlerOption) *StatusHandler {
	h := &StatusHandler{
		bus:       msgBus,
		logger:    logger,
		startTime: time.Now(),
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Start begins listening for status requests.
func (h *StatusHandler) Start(ctx context.Context) error {
	ctx, h.cancel = context.WithCancel(ctx)
	sub := h.bus.Subscribe("status-handler", "status.request")

	go func() {
		for {
			select {
			case <-ctx.Done():
				h.bus.Unsubscribe(sub)
				return
			case msg, ok := <-sub.Channel:
				if !ok {
					return
				}
				h.handleStatusRequest(msg)
			}
		}
	}()

	return nil
}

// Stop stops the handler.
func (h *StatusHandler) Stop(ctx context.Context) error {
	if h.cancel != nil {
		h.cancel()
	}
	return nil
}

// handleStatusRequest responds to a status request.
func (h *StatusHandler) handleStatusRequest(msg *models.BusMessage) {
	uptime := time.Since(h.startTime).Seconds()

	response := map[string]any{
		KeyStatus:         StateRunning,
		"uptime_seconds":  uptime,
		"version":         "0.2.0-go",
		"bus_subscribers": len(h.bus.Stats()),
		// Deterministic (cached-fetch) tool mode, for meept-bench suite
		// preflight (phase-2-3 P2.3).
		"deterministic_tools": h.deterministicTools,
		// HI-2: durability state. Always explicit so a degraded boot
		// (in-memory session fallback via daemon.allow_in_memory) can
		// never be mistaken for a durable one by clients.
		"persistence": persistenceStatus(h.degradedPersistence),
	}

	// Include token usage from budget tracker if available
	if h.budgetTracker != nil {
		budgetStatus := h.budgetTracker.GetStatus()
		response["tokens_used"] = budgetStatus.HourlyUsed
		response["budget"] = map[string]any{
			"hourly_used":        budgetStatus.HourlyUsed,
			"hourly_limit":       budgetStatus.HourlyLimit,
			"hourly_remaining":   budgetStatus.HourlyRemaining,
			"daily_used":         budgetStatus.DailyUsed,
			"daily_limit":        budgetStatus.DailyLimit,
			"daily_remaining":    budgetStatus.DailyRemaining,
			"rpm_current":        budgetStatus.RPMCurrent,
			"rpm_limit":          budgetStatus.RPMLimit,
			"within_budget":      budgetStatus.WithinBudget,
			"within_cost_budget": budgetStatus.WithinCostBudget,
		}
	} else {
		response["tokens_used"] = 0
	}

	payload, _ := json.Marshal(response)

	respMsg := &models.BusMessage{
		ID:        id.Generate("status-resp-"),
		Type:      models.MessageTypeResponse,
		Topic:     "status.response",
		Source:    "status-handler",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
		ReplyTo:   msg.ID,
	}

	h.bus.Publish("status.response", respMsg)
}

// AgentJobProcessor processes jobs using the agent loop, with optional
// multi-agent dispatch via the agent registry.
type AgentJobProcessor struct {
	agentLoop    *agent.AgentLoop
	registry     *agent.AgentRegistry
	taskStore    *task.Store
	sessionStore session.Store
	logger       *slog.Logger
	// orchestrator (optional, via WithOrchestrator) is the per-phase
	// worktree consumption surface (phase-frontier-parallel Contract C):
	// resolveStepWorkingDirFor prefers orchestrator.PhaseWorktree over the
	// session precedence. Nil = phase worktrees never participate (all
	// pre-leaf-04 behavior).
	orchestrator *agent.Orchestrator
	// fenceFactory (issue #137, via WithSessionFenceFactory) mints the
	// per-session fence stage carrying the #138 path jail. The step-job
	// lane previously armed ONLY the additive group fence, so a task-
	// scoped step loop (the bench lane) wrote anywhere the daemon-wide
	// allowed_paths globs reached — a hallucinated $RIG/repo path sailed
	// through while the intended narrow jail is the per-task worktree.
	// Nil (default/tests) leaves the pre-#137 group-only posture byte-
	// identical.
	fenceFactory func(rootPath string, noFence bool, sessionID string) security.FenceStage
	// bus carries job-level quota surfacing (leaf 06): step jobs that fail
	// terminal on a provider quota block publish the EXISTING agent.quota_wait
	// event so the user hears the real cause. Nil (the default for processors
	// built without WithBus) keeps publishing silent.
	bus *bus.MessageBus
	// toolEvidence captures TOOL-issued evidence from tool.execution.complete
	// bus events, keyed by conversation ID (claim-vs-evidence validation,
	// e2e run 7 rkl3Th): the step-job result can then carry a tool_evidence
	// envelope the tactical validation gate can ACTUALLY check against the
	// filesystem -- the model's narrated report was never evidence.
	toolEvidence *toolEvidenceCollector
	// evidenceSub is the tool.execution.complete subscription opened by
	// WithBus; kept on the processor so the subscription goroutine has a
	// stable owner. Nil when no bus was provided.
	evidenceSub *bus.Subscriber
	// turnContextObserver, when non-nil, is called with the EXACT context the
	// queued job's turn is about to run under, immediately before the RunOnce
	// call. Tests only; production never sets it. It exists because the
	// autonomous-marker wiring (stepJobTurnContext -> Process -> RunOnce) was
	// otherwise only pinned by a test that calls stepJobTurnContext in
	// isolation: dropping the assignment anywhere between the marker and the
	// loop left every test green. With this seam a pin sees what the loop
	// actually receives (F14 follow-up).
	turnContextObserver func(ctx context.Context)
	// turnJournal, when non-nil, journals every step-job turn's
	// boundaries into turnjournal.db (turn-journal tree leaf 02, master
	// contracts C2/C4): run_started before the turn, step_started /
	// step_completed around it, run_closed at the terminal state; and
	// restores a journaled completed step's result without re-invoking
	// the LLM (skip seam). Nil (flag off, store failed to open, or a
	// non-step-job lane) keeps the legacy path byte-identical. All calls
	// are best-effort: the writer never fails the turn.
	turnJournal *agent.TurnJournalHooks
}

// NewAgentJobProcessor creates a new agent job processor.
func NewAgentJobProcessor(agentLoop *agent.AgentLoop, logger *slog.Logger) *AgentJobProcessor {
	return &AgentJobProcessor{
		agentLoop: agentLoop,
		logger:    logger,
	}
}

// WithRegistry sets the agent registry for multi-agent job dispatch.
func (p *AgentJobProcessor) WithRegistry(registry *agent.AgentRegistry) *AgentJobProcessor {
	p.registry = registry
	return p
}

// WithSessionStore sets the session store used to resolve step-job working
// directories from session project bindings.
func (p *AgentJobProcessor) WithSessionStore(ss session.Store) *AgentJobProcessor {
	p.sessionStore = ss
	return p
}

// WithTaskStore sets the task store used to look up a step job's linked
// sessions when resolving the working directory.
func (p *AgentJobProcessor) WithTaskStore(ts *task.Store) *AgentJobProcessor {
	p.taskStore = ts
	return p
}

// WithSessionFenceFactory wires the #137 step-job fence arm (issue #137):
// the same mint the ChatHandler/Dispatcher sites receive (the daemon
// routes it through agent.NewSessionFenceStage so the #138 jail engages).
// Nil keeps the group-only posture.
func (p *AgentJobProcessor) WithSessionFenceFactory(f func(rootPath string, noFence bool, sessionID string) security.FenceStage) *AgentJobProcessor {
	p.fenceFactory = f
	return p
}

// WithBus sets the message bus used for job-level quota surfacing (leaf 06):
// a step job failing terminal on a provider quota block publishes the
// EXISTING agent.quota_wait event. Nil bus (the default) keeps the event
// silent -- processors built without a bus must stay fully functional.
func (p *AgentJobProcessor) WithBus(b *bus.MessageBus) *AgentJobProcessor {
	p.bus = b
	// Claim-vs-evidence validation (run 7): subscribe to the executor's
	// tool-completion events and collect tool-issued Evidence per
	// conversation. The collector drains per step job in Process.
	if p.toolEvidence == nil {
		p.toolEvidence = newToolEvidenceCollector()
	}
	if p.evidenceSub == nil {
		sub := b.Subscribe("agent-job-processor-evidence", "tool.execution.complete")
		p.evidenceSub = sub
		p.toolEvidence.wg.Add(1)
		p.toolEvidence.wg.Go(func() {
			for msg := range sub.Channel {
				p.toolEvidence.absorb(msg.Payload)
			}
		})
	}
	return p
}

// evidenceSub is the tool.execution.complete subscription opened by
// WithBus; kept on the processor for unsubscribe symmetry.
// (Declared separately so the zero-value processor stays usable without
// a bus -- every use is nil-guarded.)

// toolEvidenceCollector accumulates tool-issued evidence payloads per
// conversation ID. absorb() is best-effort: malformed payloads are
// dropped, never fatal. Drained by the daemon job processor at step-job
// completion time. Not safe for concurrent drain -- Process calls drain
// on its own worker goroutine while absorb() runs on the subscription
// goroutine, so a mutex guards the map.
type toolEvidenceCollector struct {
	invocations map[string]map[string]toolInvocation
	mu          sync.Mutex
	byConv      map[string][]map[string]any
	wg          sync.WaitGroup
}

func newToolEvidenceCollector() *toolEvidenceCollector {
	return &toolEvidenceCollector{byConv: make(map[string][]map[string]any)}
}

// absorb parses one tool.execution.complete payload and files any
// evidence entries under the payload's conversation_id.
func (c *toolEvidenceCollector) absorb(payload json.RawMessage) {
	var invocation toolInvocation
	if err := json.Unmarshal(payload, &invocation); err == nil {
		c.recordInvocation(invocation)
	}
	var ev struct {
		ConversationID string            `json:"conversation_id"`
		ToolName       string            `json:"tool_name"`
		Success        bool              `json:"success"`
		Evidence       []models.Evidence `json:"evidence"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil || ev.ConversationID == "" || !ev.Success {
		return
	}
	if len(ev.Evidence) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range ev.Evidence {
		c.byConv[ev.ConversationID] = append(c.byConv[ev.ConversationID], map[string]any{
			"type":    string(e.Type),
			"subject": e.Subject,
			"value":   e.Value,
			"source":  e.Source,
			"tool":    ev.ToolName,
		})
	}
}

// drain takes (and clears) the evidence collected for one conversation.
func (c *toolEvidenceCollector) drain(conversationID string) []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	got := c.byConv[conversationID]
	delete(c.byConv, conversationID)
	return got
}

// WithOrchestrator sets the orchestrator reference used for per-phase
// worktree consumption (phase-frontier-parallel Contract C). Nil-guarded:
// a nil orchestrator leaves resolution entirely on the session precedence.
func (p *AgentJobProcessor) WithOrchestrator(o *agent.Orchestrator) *AgentJobProcessor {
	if o != nil {
		p.orchestrator = o
	}
	return p
}

// WithTurnJournal installs the turn-journal hooks (turn-journal tree
// leaf 02, master C6). Nil hooks (flag off / store failed to open)
// keeps the legacy path byte-identical: every call site nil-checks.
func (p *AgentJobProcessor) WithTurnJournal(hooks *agent.TurnJournalHooks) *AgentJobProcessor {
	if hooks != nil {
		p.turnJournal = hooks
	}
	return p
}

// restoreJournaledStep implements the skip seam (master C4): when the
// journal already holds a step_completed row for (taskID, stepID), the
// recorded result envelope is returned WITHOUT re-invoking the LLM
// (research F3/D2 -- a journaled result is reused, never re-executed),
// and the empty-response parked-turn probe still runs so a park
// recorded before the crash keeps routing through the provider-wait
// requeue. Best-effort: a journal read failure logs and reports
// ok=false -- the step then executes normally (fail-open toward doing
// the work; the queue's own dedup stays authoritative per research F4).
func (p *AgentJobProcessor) restoreJournaledStep(ctx context.Context, job *queue.Job, taskID, stepID, conversationID string) (any, bool) {
	skip, _, err := p.turnJournal.PlanResume(ctx, taskID, []turnjournal.StepRef{{StepID: stepID, StepIndex: 0}})
	if err != nil {
		p.logger.Warn("turn journal: resume plan read failed; executing step normally",
			"task_id", taskID,
			"step_id", stepID,
			"error", err,
		)
		return nil, false
	}
	payload, ok := skip[stepID]
	if !ok {
		return nil, false
	}
	p.logger.Info("turn journal: restoring journaled step result without LLM re-invocation",
		"job_id", job.ID,
		"task_id", taskID,
		"step_id", stepID,
	)
	// The parked-turn sentinel check rides along: if the loop is STILL
	// parked from an earlier attempt on this conversation, prefer the
	// provider-wait requeue over reporting a restored result.
	if agentLoop := p.agentLoop; agentLoop != nil && agentLoop.GetState() == agent.StateQuotaWait {
		if parkedErr := p.parkedTurnQuotaError(agentLoop, job); parkedErr != nil {
			return parkedErr, true
		}
	}
	var envelope map[string]any
	if err := json.Unmarshal(payload, &envelope); err != nil || envelope == nil {
		// An unparseable blob cannot safely stand in for a step result:
		// log and re-execute (fail-open), never fabricate.
		p.logger.Warn("turn journal: recorded step result unparseable; re-executing step",
			"task_id", taskID,
			"step_id", stepID,
			"error", err,
		)
		return nil, false
	}
	return envelope, true
}

// resolveStepWorkingDirFor resolves the working directory for a step job,
// preferring the step's provisioned per-phase worktree (Contract C) over
// the session precedence chain. stepID (may be "") selects the phase via
// the step record; when no phase worktree applies -- no step/phase, serial
// mode, provisioner never cached a path -- resolution falls back to
// resolveStepWorkingDir, extended with the payload's SessionID hint
// (finding: the dispatch step lane never injected the session working dir
// into the tool context because LinkedSessions held a conversation id the
// store could not always resolve; the payload now carries the origin
// session explicitly, mirroring the inline chat lane's injection).
//
// Mutex scope: PhaseWorktree reads a sync.Map (lock-free); the store read
// happens WITHOUT holding any lock, matching mutexio constraints.
func (p *AgentJobProcessor) resolveStepWorkingDirFor(job *queue.Job, stepID, sessionID string) string {
	if p.orchestrator != nil && stepID != "" && p.taskStore != nil {
		if step, err := p.taskStore.StepStore().GetByID(stepID); err == nil && step != nil && step.Phase != "" {
			if wt := p.orchestrator.PhaseWorktree(job.TaskID, step.Phase); wt != "" {
				return wt
			}
		}
	}
	if wd := p.resolveStepWorkingDir(job); wd != "" {
		return wd
	}
	// Payload-hinted origin session: the step job payload carries the
	// session provenance (audit R4) resolved at schedule time. Look it up
	// by primary ID and conversation ID (LinkedSessions may hold either
	// form -- same dual lookup as resolveStepWorkingDir's link chain).
	// Thread-scoped hints ("conv-...-thread-<topic>-<n>", the thread
	// router's live output shape) unwrap back to the owning session the
	// same way the LinkedSessions chain does (usability 02-routing/04
	// T3, R4/A4 -- the payload-hint path used to miss them).
	if sessionID != "" && p.sessionStore != nil {
		if sess := session.ResolveThreadConversationID(sessionID,
			p.sessionStore.GetByConversationID, p.sessionStore.Get); sess != nil {
			if wd, _ := session.ResolveWorkingDir(sess); wd != "" {
				return wd
			}
		}
	}
	return ""
}

// resolveStepWorkingDir finds the working directory for a step job:
//
//  1. task -> LinkedSessions -> session.WorktreePath
//  2. task -> LinkedSessions -> session.ProjectPath
//  3. task -> LinkedSessions -> session CWD (DetectionContext.CWD,
//     recorded from `meept chat --cwd`)
//  4. fallback: session whose ConversationID or ID equals the task's
//     linked session id, using the same WorktreePath > ProjectPath > CWD
//     order
//
// The daemon's own working directory is never consulted (AGENTS.md:
// os.Getwd() is not a sanctioned fallback in daemon code). Returns ""
// when nothing resolvable; callers fall back to the loop default.
func (p *AgentJobProcessor) resolveStepWorkingDir(job *queue.Job) string {
	if p.sessionStore == nil || job.TaskID == "" {
		return ""
	}

	var projectPath string
	var cwdPath string
	if p.taskStore != nil {
		if t, err := p.taskStore.GetByID(job.TaskID); err == nil && t != nil {
			for _, sessID := range t.LinkedSessions {
				// LinkedSessions store conversation IDs (conv-…), not primary
				// session IDs (session-…) -- tasks are linked from the chat
				// path, which keys on conversation. Try both lookups
				// (meept-bench: project.set bound the worktree to the
				// session, but Get() missed it and step jobs ran in the
				// daemon's cwd). ResolveThreadConversationID additionally
				// unwraps thread-scoped conv ids ("conv-…-thread-…") back to
				// the owning session: the thread router used to hand those
				// to task links, and a plain dual lookup missed them
				// (task-state-04 e2e).
				sess := session.ResolveThreadConversationID(sessID,
					p.sessionStore.GetByConversationID, p.sessionStore.Get)
				if sess == nil {
					continue
				}
				if sess.WorktreePath != "" {
					return sess.WorktreePath
				}
				if sess.ProjectPath != "" && projectPath == "" {
					projectPath = sess.ProjectPath
				}
				if sess.DetectionContext != nil && sess.DetectionContext.CWD != "" && cwdPath == "" {
					cwdPath = sess.DetectionContext.CWD
				}
			}
		}
	}
	if projectPath != "" {
		return projectPath
	}
	if cwdPath != "" {
		return cwdPath
	}

	// Fallback: job.TaskID doubling as a session/conversation key.
	for _, key := range []string{job.TaskID} {
		if sess := p.sessionStore.GetByConversationID(key); sess != nil {
			if sess.WorktreePath != "" {
				return sess.WorktreePath
			}
			if sess.ProjectPath != "" {
				return sess.ProjectPath
			}
			if sess.DetectionContext != nil {
				return sess.DetectionContext.CWD
			}
			return ""
		}
		if sess := p.sessionStore.Get(key); sess != nil {
			if sess.WorktreePath != "" {
				return sess.WorktreePath
			}
			if sess.ProjectPath != "" {
				return sess.ProjectPath
			}
			if sess.DetectionContext != nil {
				return sess.DetectionContext.CWD
			}
			return ""
		}
	}
	return ""
}

// stepJobTurnContext returns the execution context for a queued job's turn.
//
// Step jobs run headless -- no human sees their intermediate state and no later
// interactive turn belongs to the task -- so their turn carries the AUTONOMOUS
// marker and staging tools (file_write, file_edit) write directly instead of
// staging a pending change that would silently expire unaccepted (e2e run 8,
// 2026-09-11).
//
// The marker goes on the JOB'S CONTEXT, never on the loop. The loop selection
// in Process can hand us the process-wide interactive loop that ChatHandler
// serves (agent id absent from the registry, or step job without an agent id),
// and the old `agentLoop.SetAutonomous(true)` was a one-way latch: after a
// single step job every later interactive chat turn wrote files directly,
// bypassing the pending-change preview/accept workflow (audit 2026-09-12,
// F14). Nothing on the loop is mutated, so no cleanup can be missed.
func stepJobTurnContext(ctx context.Context, isStepJob bool) context.Context {
	if !isStepJob {
		return ctx
	}
	return tools.ContextWithAutonomous(ctx)
}

// stepJobTraceContext stamps the STEP-SCOPED trace id onto a step job's turn
// context -- leaf 02 of model-rating-metrics-plan (contract C3, the stamping
// half of the serving-model join). The trace is exactly "stp-"+stepID: the
// loop's existing seam (internal/agent/loop.go, TraceIDFromContext ->
// llm.WithTraceID) threads it onto every implementer LLM call, and
// ReviewManager.enrichedReviewPayload joins the blame rule
// (metrics.Store.ResolveReviewedModel) against the same id.
//
// Request-scoped like its sibling above: the value lives on the JOB'S
// CONTEXT (agent.WithTraceContext, the same channel the turn mint seam in
// handler.go uses), never on the loop -- the loop object is shared by
// concurrent turns and jobs. An empty step id returns ctx unchanged (the
// tracectx guard: no scope = no sentinel value), mirroring the
// pre-leaf posture for non-step jobs and payload-less dispatches.
func stepJobTraceContext(ctx context.Context, stepID string) context.Context {
	if stepID == "" {
		return ctx
	}
	return agent.WithTraceContext(ctx, "stp-"+stepID)
}

// Process executes a job using the appropriate agent loop.
// If the job has an AgentID and a registry is configured, it dispatches to
// the agent-specific loop. Otherwise it falls back to the main loop.
func (p *AgentJobProcessor) Process(ctx context.Context, job *queue.Job) (any, error) {
	// Try step-based payload first (from orchestrator)
	var stepPayload struct {
		StepID             string   `json:"step_id"`
		TaskID             string   `json:"task_id"`
		Description        string   `json:"description"`
		ToolHint           string   `json:"tool_hint,omitempty"`
		MemoryRefs         []string `json:"memory_refs,omitempty"`
		AccumulatedContext string   `json:"accumulated_context,omitempty"`
		SessionID          string   `json:"session_id,omitempty"`
	}

	// Try legacy payload format
	var legacyPayload struct {
		Prompt    string `json:"prompt"`
		SessionID string `json:"session_id,omitempty"`
	}

	isStepJob := false
	if err := json.Unmarshal(job.Payload, &stepPayload); err == nil && stepPayload.StepID != "" {
		isStepJob = true
	}

	if !isStepJob {
		if err := json.Unmarshal(job.Payload, &legacyPayload); err != nil {
			return nil, fmt.Errorf("failed to parse job payload: %w", err)
		}
	}

	// Determine which agent loop to use. Use GetForTask so two concurrent
	// task-scoped jobs for the same agent get distinct loops with isolated
	// conversation state. Empty taskID defaults to "_default" inside GetForTask,
	// preserving the previous single-loop behavior for non-task jobs.
	var agentLoop *agent.AgentLoop
	fallbackLoop := false // GetForTask unavailable: the shared-loop fallback
	if job.AgentID != "" && p.registry != nil {
		loop, err := p.registry.GetForTask(job.AgentID, job.TaskID)
		if err != nil {
			p.logger.Warn("Agent not found, falling back to main loop",
				"agent_id", job.AgentID,
				"task_id", job.TaskID,
				"job_id", job.ID,
				"error", err,
			)
			agentLoop = p.agentLoop
			fallbackLoop = true
		} else {
			// Resolve the working directory from the task's linked session's
			// project binding (set via project.set). Without this, step-job
			// loops run in the daemon's default cwd instead of the caller's
			// project -- found by meept-bench: file writes landed outside the
			// benchmark worktree. Per-phase worktrees (phase-frontier-parallel
			// Contract C) take precedence over the session chain when the
			// orchestrator provisioned one for this step's phase.
			if wd := p.resolveStepWorkingDirFor(job, stepPayload.StepID, stepPayload.SessionID); wd != "" {
				loop.SetWorkingDir(wd)
				// Memory-scope identity (leaf 03-agent-recall-wiring): the
				// step job's origin session binds the loop's project +
				// multiuser identity the memory tools stamp/filter with —
				// task-scoped loops would otherwise stay scope-blind while
				// session loops are filtered (three-site rule).
				// (#137: hoisted out of the inner block — the fence arm
				// below reads the session's per-session --nofence flag.)
				var sess *session.Session
				if p.sessionStore != nil && stepPayload.SessionID != "" {
					sess = p.sessionStore.Get(stepPayload.SessionID)
					if sess == nil {
						sess = p.sessionStore.GetByConversationID(stepPayload.SessionID)
					}
					if sess != nil {
						loop.SetProjectID(sess.ProjectID)
						loop.SetScopeUserID(sess.OwnerID)
					}
				}
				// Session path jail (issue #137) + group fence roots
				// (agent-groups leaf 04 F6): the step-job lane is the
				// bench/step lane the #137 transcripts ran on, and it
				// previously armed ONLY the additive group fence, so a
				// hallucinated path inside the daemon-wide allowed_paths
				// glob (e.g. $RIG/repo instead of the per-task worktree)
				// was written silently. ComposeSessionFence arms the
				// #138 jail rooted at the resolved per-task worktree
				// (in-jail short-circuits, out-of-jail refused even when
				// the glob admits) AND keeps the group fs_roots additive
				// (D1). nil factory (tests, fence disabled) falls back to
				// the exact pre-#137 group-only posture.
				var stepNoFence bool
				if sess != nil {
					stepNoFence = sess.NoFence
				}
				// #137 follow-on: the mint keys the per-session scratch
				// root on the resolved session's PRIMARY id (falls back
				// to the payload hint when no row resolved — an odd/empty
				// id arms nothing, worktree-only posture).
				stepFenceSessionID := stepPayload.SessionID
				if sess != nil {
					stepFenceSessionID = sess.ID
				}
				gf := agent.ComposeSessionFence(loop.Security(), p.fenceFactory, wd, stepNoFence, stepFenceSessionID, loop.GroupResolution())
				if gf == nil {
					gf = agent.InjectGroupFence(loop.Security(), loop.GroupResolution())
				}
				if gf != nil && gf != loop.Security() {
					loop.SetSecurityChecker(gf)
				}
				p.logger.Info("Step job working dir resolved",
					"job_id", job.ID,
					"task_id", job.TaskID,
					"working_dir", wd,
					"phase_worktree", wd != p.resolveStepWorkingDir(job),
				)
			}
			agentLoop = loop
		}
	} else {
		agentLoop = p.agentLoop
		fallbackLoop = true
	}

	if agentLoop == nil {
		return nil, fmt.Errorf("no agent loop available")
	}

	// Step-job dir binding on the shared-loop fallback (usability
	// remediation 02-routing/04 T3, R5/A3/A4): dir injection used to live
	// ONLY inside the GetForTask success branch, so a fallback step job
	// ran in whatever dir the process-wide interactive loop happened to
	// carry -- the daemon CWD in production -- writing artifacts outside
	// the user's project. Three rules, all BEFORE the loop boundary:
	//  1. the resolved session dir rides the turn context
	//     (tools.ContextWithWorkingDir);
	//  2. the turn runs on a per-job scoped loop cloned from the shared
	//     loop, because executeToolCalls re-injects the LOOP's own dir
	//     into every tool context -- a ctx-only bind would be overwritten
	//     at the tool boundary; the shared loop is never mutated;
	//  3. when the job carries session provenance but NOTHING resolves a
	//     dir, refuse with the actionable ErrNoWorkingDir sentinel
	//     instead of silently running unbound.
	if isStepJob && fallbackLoop {
		if wd := p.resolveStepWorkingDirFor(job, stepPayload.StepID, stepPayload.SessionID); wd != "" {
			ctx = tools.ContextWithWorkingDir(ctx, wd)
			stepConvID := fmt.Sprintf("step-%s-%s", stepPayload.TaskID, stepPayload.StepID)
			if scoped := agent.NewAgentLoop(stepConvID, wd, agentLoop.ConfigSnapshot()...); scoped != nil {
				if p.sessionStore != nil && stepPayload.SessionID != "" {
					sess := session.ResolveThreadConversationID(stepPayload.SessionID,
						p.sessionStore.GetByConversationID, p.sessionStore.Get)
					if sess != nil {
						scoped.SetProjectID(sess.ProjectID)
						scoped.SetScopeUserID(sess.OwnerID)
					}
					// Issue #137: the fallback scoped loop carries the
					// same per-task worktree jail as the GetForTask
					// branch — it runs the step's tools, so it must be
					// fenced to the same root.
					var noFence bool
					if sess != nil {
						noFence = sess.NoFence
					}
					// #137 follow-on: same scratch-keying rule as the
					// GetForTask branch (primary id when resolved).
					fenceSessionID := stepPayload.SessionID
					if sess != nil {
						fenceSessionID = sess.ID
					}
					if gf := agent.ComposeSessionFence(scoped.Security(), p.fenceFactory, wd, noFence, fenceSessionID, scoped.GroupResolution()); gf != nil && gf != scoped.Security() {
						scoped.SetSecurityChecker(gf)
					}
				}
				defer scoped.Close()
				p.logger.Info("Step job fallback bound to session dir",
					"job_id", job.ID,
					"task_id", job.TaskID,
					"working_dir", wd,
				)
				agentLoop = scoped
			}
		} else if stepPayload.SessionID != "" {
			return nil, fmt.Errorf("step job %s (task %s, session hint %s) has no resolvable working directory: %w (bind a project to this session with project.set, or re-dispatch from the project directory)",
				job.ID, stepPayload.TaskID, stepPayload.SessionID, tools.ErrNoWorkingDir)
		}
	}

	// Autonomous marker for step jobs (e2e run 8, 2026-09-11): a step job
	// runs headless -- no human sees its intermediate state and no later
	// interactive turn belongs to this task -- so the preview/accept
	// workflow can never complete. Mark the JOB's turn context autonomous so
	// staging tools (file_write, file_edit) write directly instead of
	// staging a pending change that silently expires unaccepted (run 8: the
	// write staged, the step reported success with fabricated file evidence,
	// and the artifact never existed).
	//
	// The marker MUST NOT be applied to the loop: `agentLoop` above can be
	// p.agentLoop -- the same pointer ChatHandler serves interactive turns on
	// -- and a loop-level latch stayed set forever, silently disabling the
	// pending-change preview for every later chat turn (audit 2026-09-12,
	// F14). Context scope is per-turn and cannot leak.
	ctx = stepJobTurnContext(ctx, isStepJob)

	// Step-scoped trace (leaf 02, model-rating-metrics-plan C3): stamp
	// "stp-"+stepID on the JOB'S ctx so the loop's seam threads it onto
	// every implementer LLM call (llm.WithTraceID -> llm_calls.trace_id)
	// and the review emitter's blame join resolves the serving model from
	// the same id. Empty step id leaves the ctx unchanged. MUST sit before
	// the RunOnce below and beside (not inside) stepJobTurnContext: the
	// judge lane (ReviewStep) never receives this ctx, so its calls stay
	// structurally excluded from the blame join by agent_id + trace.
	ctx = stepJobTraceContext(ctx, stepPayload.StepID)

	// Build prompt and conversation ID with context
	var prompt, conversationID string
	if isStepJob {
		// Build context section from step's MemoryRefs and AccumulatedContext
		var contextSection string
		if len(stepPayload.MemoryRefs) > 0 || stepPayload.AccumulatedContext != "" {
			var sb strings.Builder
			sb.WriteString("## Context for this Step\n\n")
			if len(stepPayload.MemoryRefs) > 0 {
				sb.WriteString("**Available Memories:**\n")
				for i, ref := range stepPayload.MemoryRefs {
					fmt.Fprintf(&sb, "%d. Memory: `%s`\n", i+1, ref)
				}
				sb.WriteString("\n")
			}
			if stepPayload.AccumulatedContext != "" {
				sb.WriteString("**Results from Prior Steps:**\n\n")
				sb.WriteString(stepPayload.AccumulatedContext)
				sb.WriteString("\n\n")
			}
			contextSection = sb.String()
		}

		// Prepend context to the step description
		if contextSection != "" {
			prompt = contextSection + "\n## Your Task\n\n" + stepPayload.Description
		} else {
			prompt = stepPayload.Description
		}

		conversationID = fmt.Sprintf("step-%s-%s", stepPayload.TaskID, stepPayload.StepID)
		p.logger.Info("Processing step job",
			"job_id", job.ID,
			"step_id", stepPayload.StepID,
			"task_id", stepPayload.TaskID,
			"agent_id", job.AgentID,
			"memory_refs", len(stepPayload.MemoryRefs),
			"has_context", stepPayload.AccumulatedContext != "",
		)
	} else {
		prompt = legacyPayload.Prompt
		if prompt == "" {
			return nil, fmt.Errorf("job payload missing prompt")
		}
		conversationID = legacyPayload.SessionID
		if conversationID == "" {
			conversationID = job.ID
		}
		p.logger.Info("Processing job",
			"job_id", job.ID,
			"prompt_len", len(prompt),
			"agent_id", job.AgentID,
		)
	}

	// Execute
	if p.turnContextObserver != nil {
		// Test seam: observe the context the loop is about to receive. Placed
		// HERE (not next to stepJobTurnContext) on purpose -- the pin must fail
		// if the marker assignment is moved below the RunOnce call.
		p.turnContextObserver(ctx)
	}

	// Turn-journal boundaries (turn-journal tree leaf 02, master C2/C4):
	// run_started before the turn (idempotent per writer), then the skip
	// seam -- a journaled step_completed row for THIS step restores its
	// recorded result WITHOUT re-invoking the LLM (research F3/D2), so a
	// daemon killed after the journal write but before the queue
	// completion resumes at the recorded value instead of re-executing.
	// Skip restoration returns the journaled result envelope directly;
	// the queue's own completion dedup (CompleteAttempt/CompletionIsFresh)
	// stays authoritative for the queue side (research F4). Best-effort
	// everywhere: nil hooks (flag off) skip all of this byte-identically.
	if isStepJob && p.turnJournal != nil {
		p.turnJournal.OnRunStart(ctx, stepPayload.TaskID, conversationID, job.Payload)
		if restored, ok := p.restoreJournaledStep(ctx, job, stepPayload.TaskID, stepPayload.StepID, conversationID); ok {
			return restored, nil
		}
		p.turnJournal.OnStepStart(ctx, stepPayload.TaskID, conversationID, stepPayload.StepID, 0)
	}

	// Per-turn routing difficulty (sovereign-router-parity leaf 07,
	// R7): the dispatch's classified level rides the task's
	// turn_difficulty metadata (written by StrategicPlanner.Plan from
	// the plan request). Arm the executing loop one-shot — the async
	// twin of the dispatcher's RouteToAgent arm — so the step's FIRST
	// alias resolve runs the sticky difficulty predicate. Unset
	// metadata or a level <= 0 arms nothing (R7 inert). The arm is
	// one-shot (consumeTurnDifficulty clears it on first use), so a
	// shared loop never carries a stale level into later jobs. Read
	// failure is warn-and-continue: routing difficulty must never
	// block a step job.
	if isStepJob && p.taskStore != nil {
		if tk, tkErr := p.taskStore.GetByID(job.TaskID); tkErr == nil && tk != nil && len(tk.Metadata) > 0 {
			var meta map[string]any
			if mErr := json.Unmarshal(tk.Metadata, &meta); mErr == nil {
				if dAny, ok := meta["turn_difficulty"]; ok {
					switch dVal := dAny.(type) {
					case float64:
						agentLoop.ArmTurnDifficulty(int(dVal))
					case int:
						agentLoop.ArmTurnDifficulty(dVal)
					}
				}
			} else {
				p.logger.Warn("Failed to parse task metadata for turn difficulty",
					"task_id", job.TaskID, "error", mErr)
			}
		}
	}

	// Identity canonicalization (20261121-interactive-usability leaf 01,
	// fix 1): arm the turn's session-level queue aliases BEFORE RunOnce.
	// The step job executes under the EPHEMERAL step-task-... conversation
	// id, which no session-store lookup can derive, so chat.steer /
	// chat.followup / chat.queue_status addressed by the session's identity
	// missed the queue registration (the 404 class). The task's linked
	// session(s) are the canonical alias keys: RunOnceWithParts consumes
	// the arm at RegisterActiveQueue time and registers the SAME queue
	// entry under them, unregistered with the primary at turn end.
	// Read-only store lookups; failures are warn-and-continue (steering
	// must never block a step job).
	if isStepJob && p.sessionStore != nil && p.taskStore != nil {
		if tk, tkErr := p.taskStore.GetByID(job.TaskID); tkErr == nil && tk != nil && len(tk.LinkedSessions) > 0 {
			aliases := make([]string, 0, len(tk.LinkedSessions))
			for _, link := range tk.LinkedSessions {
				if link == "" || link == conversationID {
					continue
				}
				aliases = append(aliases, link)
			}
			agentLoop.ArmQueueAliases(aliases)
			if len(aliases) > 0 {
				p.logger.Debug("Step job queue aliases armed",
					"job_id", job.ID,
					"task_id", job.TaskID,
					"conversation_id", conversationID,
					"alias_count", len(aliases),
				)
			}
		} else if tkErr != nil {
			p.logger.Warn("Step job queue alias lookup failed; steering aliases not armed",
				"job_id", job.ID,
				"task_id", job.TaskID,
				"error", tkErr,
			)
		}
	}

	// llama-swap dispatch scope (llama-swap-runtime 03-verification/01):
	// step jobs dispatch under the step-* conversation id; the origin
	// session scope must ride the LLM dispatch so the dispatch registry
	// keys the session→endpoint binding on an id the teardown coordinator
	// can resolve. Restore after the turn.
	if isStepJob && stepPayload.SessionID != "" {
		restore := agentLoop.PushTurnScope(stepPayload.TaskID, stepPayload.SessionID)
		defer restore()
	}
	response, err := agentLoop.RunOnce(ctx, prompt, conversationID)
	if err != nil {
		// Job-level quota surfacing (leaf 06): the primary loop parks quota
		// waits via QuotaResumeWatcher and the goal loop has its own parker,
		// but a step job whose RunOnce still escapes a *llm.QuotaResetError
		// (every rotation candidate blocked) previously surfaced as a bare
		// "agent execution failed" -- the user never heard the word quota
		// (finding F6). Classify, publish the EXISTING agent.quota_wait
		// event (WS-classified agent_progress per AGENTS.md), and stamp the
		// error text with the user-facing sentence -- TacticalScheduler.
		// OnJobFailed stores the returned error string verbatim as the step
		// Result (tactical.go SetResult), so the chat reply quotes it.
		// Quota is NOT an alias failure: no RecordAliasFailure, no retry or
		// block mutation here -- the loop already did its rotation/parking
		// before the error escaped.
		if quotaErr, ok := errors.AsType[*llm.QuotaResetError](err); ok {
			p.publishQuotaWait(job, stepPayload.TaskID, quotaErr)
			unblockAt := quotaErr.ResetAt
			if unblockAt.IsZero() {
				unblockAt = time.Now().Add(quotaErr.RetryAfter)
			}
			// Append ONLY the sentence here: the legacy
			// "agent execution failed: %w" wrap below stays the single
			// prefix source (non-quota errors byte-identical, no doubled
			// prefix on the quota path).
			err = fmt.Errorf("%w (quota wait: %s/%s is rate-limited until %s. your request is saved and will need a re-ask once the limit resets.)",
				err, quotaErr.ProviderID, quotaErr.ModelID, unblockAt.Format(time.RFC3339))
		}
		p.logger.Error("Agent execution failed",
			"job_id", job.ID,
			"agent_id", job.AgentID,
			"error", err,
		)
		return nil, fmt.Errorf("agent execution failed: %w", err)
	}
	// Defense in depth: a no-op turn (LLM failure previously surfaced as
	// ("", nil)) must not be reported as a completed job -- the planner
	// would advance past a step that never did any work.
	//
	// H1 (daemon audit 2026-09-08): ("", nil) with err==nil is ALSO the
	// loop's PARKED-TURN sentinel -- a ThrottleBackoffError the loop parked
	// on its TurnParker (StateQuotaWait, parkThrottledTurn) returns exactly
	// that shape. Treating a parked turn as a hard failure failed the step,
	// discarded the output, and left the parker to re-run the turn later --
	// side effects re-executed hours after the step was marked failed
	// (violates D9 "queue jobs PARK"). The parked case must ride the
	// provider-wait path instead: return a quota-shaped error the worker's
	// requeueOnProviderWait already honors (requeue at the parker's resume
	// time, no retry consumed, no failure recorded, single completion).
	if strings.TrimSpace(response) == "" {
		if parkedErr := p.parkedTurnQuotaError(agentLoop, job); parkedErr != nil {
			return nil, parkedErr
		}
		p.logger.Error("Agent execution produced empty response",
			"job_id", job.ID,
			"agent_id", job.AgentID,
		)
		return nil, fmt.Errorf("agent execution produced empty response (job %s, agent %s)", job.ID, job.AgentID)
	}

	result := map[string]any{
		"job_id":   job.ID,
		"response": response,
		KeyStatus:  "completed",
		// ralph-loop evidence contract: a completed job with a non-empty
		// response counts as evidence (ralph_loop.go checks Evidence).
		"success":  true,
		"evidence": []string{fmt.Sprintf("job %s completed by agent %s: %s", job.ID, job.AgentID, truncateEvidence(response))},
	}
	// Claim-vs-evidence validation (e2e run 7 rkl3Th): project the
	// TOOL-issued evidence collected from tool.execution.complete events
	// into the step-job result. The tactical validation gate reads
	// tool_evidence (not the model's narrated evidence array, which run 7
	// proved can be fabricated wholesale) and checks every
	// file_exists/file_hash entry against the real filesystem. A
	// successful file-tool turn yields entries; the run-7 hallucination
	// (zero tool calls) yields none -- exactly the contrast the gate needs.
	if isStepJob && p.toolEvidence != nil {
		result["execution_conversation_id"] = conversationID
		result["tool_invocations"] = p.toolEvidence.drainInvocations(conversationID)
		if tev := p.toolEvidence.drain(conversationID); len(tev) > 0 {
			result["tool_evidence"] = tev
		}
		// Parsed REPORT claims (the model's own accomplished/evidence
		// narration), for the gate's claim-vs-evidence contrast. Parse
		// failure leaves claims empty -- narration without a parseable
		// report is just prose, not structured claims.
		// (Successor-hint projection lives below, ungated -- leaf 03.)
		if report := agent.ExtractReport(response); report != nil {
			claims := make([]string, 0, len(report.Accomplished))
			claims = append(claims, report.Accomplished...)
			result["claims"] = claims
		}
	}
	if isStepJob {
		result["step_id"] = stepPayload.StepID
		result["task_id"] = stepPayload.TaskID
		// Journal the step's completed boundary with the serialized
		// envelope (research F3: the memoized replay value), then close
		// the run ONLY on the terminal success path -- the quota-park
		// and error returns above leave the run open so leaf 03's
		// rehydrate sees an interrupted turn and resumes at this step
		// (leaf T4 invariant: QuotaResetError parks, never short-retries
		// and never closes).
		if p.turnJournal != nil {
			p.turnJournal.OnStepComplete(ctx, stepPayload.TaskID, conversationID,
				stepPayload.StepID, 0, agent.MarshalTurnResult(result))
			p.turnJournal.OnRunClose(ctx, stepPayload.TaskID)
		}
		// Successor hint projection (agent-routing tree leaf 03): the
		// finished turn's report-level ADVISORY suggested_next_hint rides
		// the envelope so tactical.OnJobCompleted can persist it and emit
		// routing.telemetry. Trimmed and defensively truncated to 64
		// chars -- it is model output, and the envelope must not become a
		// channel for unbounded prose. Extracted ONLY from the structured
		// report field, never from nested response prose; an unparseable
		// or hint-less report omits the key entirely. NOTE: this lives
		// OUTSIDE the toolEvidence gate above -- the hint must survive even
		// when the processor runs without a bus/evidence collector wired.
		if report := agent.ExtractReport(response); report != nil {
			if hint := strings.TrimSpace(report.SuggestedNextHint); hint != "" {
				// Rune-safe truncation: byte-slicing hint[:64] can split a
				// multi-byte rune and put invalid UTF-8 in the envelope.
				if runes := []rune(hint); len(runes) > 64 {
					hint = string(runes[:64])
				}
				result["suggested_next_hint"] = hint
			}
		}
	}

	return result, nil
}

// Ensure AgentJobProcessor implements worker.JobProcessor
var _ worker.JobProcessor = (*AgentJobProcessor)(nil)

// parkedTurnRequeueFallbackDelay is the requeue gate used when the loop is
// parked but its TurnParker exposes no schedulable resume time (nil parker,
// empty queue, or a record already due). Short by design: the job comes
// back, finds the turn still parked, and re-sentinels at the (then known)
// resume time. Mirrors the worker's claim-poll cadence rather than the
// quota-reset horizon -- it bounds staleness, not the wait itself.
const parkedTurnRequeueFallbackDelay = time.Minute

// parkedTurnQuotaError converts a parked turn into the provider-wait error
// the worker's requeue machinery already honors (H1, daemon audit
// 2026-09-08). Called from Process when RunOnce returned ("", nil): that
// shape is the loop's parked-turn sentinel -- the loop hit a
// ThrottleBackoffError, parked the turn on its TurnParker (StateQuotaWait /
// "throttle_wait"), and will re-run it via RunOnceWithParts at the resume
// time. Failing the job here would mark the step failed, discard the
// eventual output, and still let the parker re-execute the turn later.
//
// The returned *llm.QuotaResetError is a SENTINEL, not a provider report:
// internal/worker.requeueOnProviderWait reads ResetAt (the parker's
// scheduled resume), requeues the job at that time WITHOUT consuming a
// retry, and returns before any Complete/Fail -- so the job can never
// double-complete. internal/agent.tactical's isQuotaClassFailure also
// classifies the rendered text quota-class ("quota limit exceeded"), so any
// consumer that bypasses the worker's requeue still routes through the
// existing quota-deferral machinery instead of failing the step. Give-up
// semantics stay intact: when the resume time exceeds the worker's
// failure-policy horizon (24h default) the requeue is refused and the
// legacy fail path runs unchanged -- with a message that names the park
// instead of a bare empty-response error.
//
// Returns nil when the loop is NOT in StateQuotaWait: a genuinely empty
// response keeps the existing hard-failure defense (planner must not
// advance past a step that never did work).
func (p *AgentJobProcessor) parkedTurnQuotaError(loop *agent.AgentLoop, job *queue.Job) error {
	if loop == nil {
		return nil
	}
	if loop.GetState() != agent.StateQuotaWait {
		// Same predicate the loop itself uses to distinguish a parked
		// ("", nil) from a real empty turn (loop.go turnParked check):
		// state, not string shape, is the source of truth.
		return nil
	}
	now := time.Now()
	resetAt := now.Add(parkedTurnRequeueFallbackDelay)
	if parker := loop.TurnParker(); parker != nil {
		if at, ok := parker.Next(llm.FailureThrottle); ok && at.After(now) {
			resetAt = at
		}
	}
	return &llm.QuotaResetError{
		ProviderID: "daemon",
		ModelID:    "loop-parked-turn",
		Code:       "parked_turn_requeued",
		Message: fmt.Sprintf("agent turn parked on provider wait (job %s, agent %s); the loop's turn parker "+
			"resumes it -- job requeued at the parked resume time instead of failing",
			job.ID, job.AgentID),
		ResetAt: resetAt,
		// Matches the daemon's default quota MaxWait posture; the worker
		// compares ResetAt against ITS failure-policy horizon, so this
		// field only bounds the sentinel's own rendering.
		MaxWait: 24 * time.Hour,
	}
}

// publishQuotaWait emits the job-level quota event (leaf 06) on the EXISTING
// agent.quota_wait topic -- the same topic the loop parkers use, so the WS
// "agent.quota" prefix classification keeps treating it as agent_progress
// (AGENTS.md invariant; zero new topics). Payload follows the leaf contract:
// class="quota_wait", conversation_id/session_id from the task's linked
// sessions (empty keys omitted), agent_id/task_id, RFC3339 unblock_at
// (ResetAt, else now+RetryAfter), lowercase user-facing message, plus
// provider_id/model_id (the QuotaNotifier consumer reads both). Best-effort
// like every parker side channel: a task-store or marshal failure logs at
// warn and never alters the failure itself. Nil-receiver-safe on the bus:
// processors built without WithBus stay silent.
func (p *AgentJobProcessor) publishQuotaWait(job *queue.Job, taskID string, quotaErr *llm.QuotaResetError) {
	if p == nil || p.bus == nil || quotaErr == nil {
		return
	}

	payload := map[string]any{
		"class":       "quota_wait",
		"agent_id":    job.AgentID,
		"provider_id": quotaErr.ProviderID,
		"model_id":    quotaErr.ModelID,
	}
	if taskID != "" {
		payload["task_id"] = taskID
	} else if job.TaskID != "" {
		payload["task_id"] = job.TaskID
	}

	// Address via the task's linked sessions (same lookup pattern as
	// resolveStepWorkingDir: LinkedSessions hold conversation IDs, so try
	// the conversation lookup first, then the bare ID).
	if p.sessionStore != nil {
		linkedID := taskID
		if linkedID == "" {
			linkedID = job.TaskID
		}
		if linkedID != "" && p.taskStore != nil {
			if t, err := p.taskStore.GetByID(linkedID); err == nil && t != nil {
				for _, sessID := range t.LinkedSessions {
					sess := p.sessionStore.GetByConversationID(sessID)
					if sess == nil {
						sess = p.sessionStore.Get(sessID)
					}
					if sess == nil {
						continue
					}
					if sess.ConversationID != "" {
						payload["conversation_id"] = sess.ConversationID
					}
					if sess.ID != "" {
						payload["session_id"] = sess.ID
					}
					break
				}
			}
		}
	}

	unblockAt := quotaErr.ResetAt
	if unblockAt.IsZero() {
		unblockAt = time.Now().Add(quotaErr.RetryAfter)
	}
	if !unblockAt.IsZero() {
		payload["unblock_at"] = unblockAt.Format(time.RFC3339)
	}
	payload["message"] = fmt.Sprintf("quota wait: %s/%s is rate-limited until %s. your request is saved and will need a re-ask once the limit resets.",
		quotaErr.ProviderID, quotaErr.ModelID, unblockAt.Format(time.RFC3339))

	msg, err := models.NewBusMessage(models.MessageTypeEvent, job.AgentID, payload)
	if err != nil {
		p.logger.Warn("quota_wait event marshal failed -- event dropped",
			"job_id", job.ID,
			"agent_id", job.AgentID,
			"error", err,
		)
		return
	}
	msg.Topic = "agent.quota_wait"
	p.bus.Publish("agent.quota_wait", msg)
	p.logger.Info("Published job-level quota_wait event",
		"job_id", job.ID,
		"agent_id", job.AgentID,
		"provider", quotaErr.ProviderID,
		"model", quotaErr.ModelID,
		"unblock_at", unblockAt.Format(time.RFC3339),
	)
}

// webHandlerAdapter adapts AgentLoop and StatusHandler to the web.Handler interface.
type webHandlerAdapter struct {
	agentLoop      *agent.AgentLoop
	statusHandler  *StatusHandler
	runtimeManager *llm.RuntimeManager
}

// Chat handles a chat request via the web handler.
func (h *webHandlerAdapter) Chat(ctx context.Context, message string) (string, error) {
	if h.agentLoop == nil {
		return "", fmt.Errorf("agent loop not available")
	}
	// Use AgentLoop.RunOnce for synchronous chat
	conversationID := id.Generate("web-")
	return h.agentLoop.RunOnce(ctx, message, conversationID)
}

// Status returns the daemon status via the web handler.
func (h *webHandlerAdapter) Status(ctx context.Context) (map[string]any, error) {
	status := map[string]any{
		KeyStatus: StateRunning,
		"version": "0.3.0-go",
		// HI-2: durability state on GET /api/v1/status (same key/value
		// shape as the RPC status payload).
		"persistence": persistenceStatus(h.statusHandler != nil && h.statusHandler.degradedPersistence),
	}

	if h.statusHandler != nil {
		uptime := time.Since(h.statusHandler.startTime).Seconds()
		status["uptime_seconds"] = uptime
		status["bus_subscribers"] = len(h.statusHandler.bus.Stats())

		if h.statusHandler.budgetTracker != nil {
			budgetStatus := h.statusHandler.budgetTracker.GetStatus()
			status["tokens_used"] = budgetStatus.HourlyUsed
			status["budget"] = map[string]any{
				"hourly_used":        budgetStatus.HourlyUsed,
				"hourly_limit":       budgetStatus.HourlyLimit,
				"hourly_remaining":   budgetStatus.HourlyRemaining,
				"daily_used":         budgetStatus.DailyUsed,
				"daily_limit":        budgetStatus.DailyLimit,
				"daily_remaining":    budgetStatus.DailyRemaining,
				"rpm_current":        budgetStatus.RPMCurrent,
				"rpm_limit":          budgetStatus.RPMLimit,
				"within_budget":      budgetStatus.WithinBudget,
				"within_cost_budget": budgetStatus.WithinCostBudget,
			}
		}
	}

	// Add runtime health info if available
	if h.runtimeManager != nil {
		runtimeStatuses := h.runtimeManager.Status()
		if len(runtimeStatuses) > 0 {
			runtimeInfo := make(map[string]any)
			for _, rs := range runtimeStatuses {
				runtimeInfo[rs.ProviderID] = map[string]any{
					"running": rs.Running,
					"healthy": rs.Healthy,
					"pid":     rs.PID,
				}
			}
			status["runtimes"] = runtimeInfo
		}
	}

	return status, nil
}

// memorySearcherAdapter wraps memory.Manager to implement web.MemorySearcher.
type memorySearcherAdapter struct {
	mgr *memory.Manager
}

// Search implements web.MemorySearcher.
func (a *memorySearcherAdapter) Search(ctx context.Context, query string, limit int) ([]web.MemorySearchResult, error) {
	results, err := a.mgr.Search(ctx, memory.MemoryQuery{
		Query: query,
		Limit: limit,
	})
	if err != nil {
		return nil, err
	}

	webResults := make([]web.MemorySearchResult, len(results))
	for i, r := range results {
		createdAt := ""
		if !r.Memory.CreatedAt.IsZero() {
			createdAt = r.Memory.CreatedAt.Format(time.RFC3339)
		}

		webResults[i] = web.MemorySearchResult{
			ID:        r.Memory.ID,
			Content:   r.Memory.Content,
			Type:      string(r.Memory.Type),
			Category:  r.Memory.Category,
			CreatedAt: createdAt,
			Score:     r.RelevanceScore,
			Metadata:  r.Memory.Metadata,
		}
	}

	return webResults, nil
}

// skillsListerAdapter wraps skills.Registry to implement web.SkillsLister.
type skillsListerAdapter struct {
	registry *skills.Registry
}

// List implements web.SkillsLister.
func (a *skillsListerAdapter) List() []web.SkillInfo {
	skillList := a.registry.List()
	webSkills := make([]web.SkillInfo, len(skillList))

	for i, s := range skillList {
		webSkills[i] = web.SkillInfo{
			Name:        s.Name,
			Description: s.Description,
			Tags:        s.Tags,
			Priority:    s.Priority,
		}
	}

	return webSkills
}

// jobsListerAdapter wraps scheduler.Scheduler to implement web.JobsLister.
type jobsListerAdapter struct {
	scheduler *scheduler.Scheduler
}

// ListJobs implements web.JobsLister.
func (a *jobsListerAdapter) ListJobs() ([]web.JobInfo, error) {
	jobs := a.scheduler.ListJobs()
	webJobs := make([]web.JobInfo, len(jobs))

	for i, j := range jobs {
		nextRun := ""
		if j.NextRun != nil {
			nextRun = j.NextRun.Format(time.RFC3339)
		}

		lastRun := ""
		if j.LastRun != nil {
			lastRun = j.LastRun.Format(time.RFC3339)
		}

		status := "active"
		if !j.Enabled {
			status = "paused"
		} else if j.IsRunning {
			status = StateRunning
		}

		webJobs[i] = web.JobInfo{
			ID:       j.ID,
			Name:     j.Name,
			Schedule: j.Schedule,
			NextRun:  nextRun,
			LastRun:  lastRun,
			Status:   status,
			Paused:   !j.Enabled,
		}
	}

	return webJobs, nil
}

// agentListerAdapter wraps agent.AgentRegistry to implement web.AgentLister.
// It exposes the live registry-driven agent roster to the web API so that
// GET /api/v1/agents returns the same set that the dispatcher routes to,
// instead of the static fallback in defaultAgentList().
type agentListerAdapter struct {
	registry *agent.AgentRegistry
}

// ListAgents implements web.AgentLister.
func (a *agentListerAdapter) ListAgents(ctx context.Context) ([]web.AgentEntry, error) {
	if a.registry == nil {
		return nil, fmt.Errorf("agent registry not available")
	}

	specs := a.registry.ListSpecs()
	out := make([]web.AgentEntry, 0, len(specs))
	for _, spec := range specs {
		if spec == nil {
			continue
		}
		// Skip disabled specs -- they are not part of the active roster.
		if !spec.Enabled {
			continue
		}
		out = append(out, web.AgentEntry{
			ID:          spec.ID,
			Name:        spec.Name,
			Role:        string(spec.Role),
			Description: spec.Description,
			Enabled:     spec.Enabled,
		})
	}

	// Stable order by agent ID for deterministic API output.
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// DelegateTask implements web.AgentLister by routing through the agent
// registry's synchronous RunAgent path.
func (a *agentListerAdapter) DelegateTask(ctx context.Context, agentID, message string) (web.DelegateResult, error) {
	if a.registry == nil {
		return web.DelegateResult{AgentID: agentID, Status: "error", Error: "agent registry not available"}, nil
	}

	if _, ok := a.registry.GetSpec(agentID); !ok {
		return web.DelegateResult{AgentID: agentID, Status: "error", Error: "agent not found: " + agentID}, nil
	}

	conversationID := id.Generate("web-delegate-")
	response, err := a.registry.RunAgent(ctx, agentID, message, conversationID)
	if err != nil {
		// Contract of web.DelegateTask: agent-side failures are reported in
		// the DelegateResult.Status/Error fields for the web client, not as
		// a transport error (only registry absence is a hard error above).
		return web.DelegateResult{AgentID: agentID, Status: "error", Error: err.Error()}, nil //nolint:nilerr // error is surfaced via DelegateResult.Status per the web.DelegateTask contract
	}

	return web.DelegateResult{AgentID: agentID, Status: "ok", Response: response}, nil
}

// Ensure adapters implement their interfaces.
var (
	_ web.MemorySearcher = (*memorySearcherAdapter)(nil)
	_ web.SkillsLister   = (*skillsListerAdapter)(nil)
	_ web.JobsLister     = (*jobsListerAdapter)(nil)
	_ web.AgentLister    = (*agentListerAdapter)(nil)
	_ web.Handler        = (*webHandlerAdapter)(nil)
)

// ttsrSkillsDirs returns the skills directories to scan for TT-SR rules,
// in priority order (system-wide -> user-global -> project-local).
// Non-existent directories are silently skipped by LoadRulesFromDirs.
func ttsrSkillsDirs() []string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		homeDir = "~"
	}

	return []string{
		filepath.Join(homeDir, ".config", "meept", "skills"),
		filepath.Join(homeDir, ".meept", "skills"),
		".meept/skills",
	}
}

// notificationAdapter wraps EventEmitter to implement agent.NotificationPublisher.
type notificationAdapter struct {
	emitter *EventEmitter
}

func (a *notificationAdapter) PublishTaskNotification(taskID, agentID string, notifType string, title, message string) {
	// Convert string to NotificationType
	var nType NotificationType
	switch notifType {
	case "success":
		nType = NotificationTypeSuccess
	case "warning":
		nType = NotificationTypeWarning
	case "error":
		nType = NotificationTypeError
	default:
		nType = NotificationTypeInfo
	}
	a.emitter.PublishTaskNotification(taskID, agentID, nType, title, message)
}

func (a *notificationAdapter) PublishSessionNotification(sessionID, agentID string, notifType string, title, message string) {
	// Convert string to NotificationType
	var nType NotificationType
	switch notifType {
	case "success":
		nType = NotificationTypeSuccess
	case "warning":
		nType = NotificationTypeWarning
	case "error":
		nType = NotificationTypeError
	default:
		nType = NotificationTypeInfo
	}
	a.emitter.PublishNotification(sessionID, agentID, nType, title, message)
}

// discoverProjectFiles walks the base directory and returns a list of tracked source files.
// It prefers git ls-files output when available, otherwise falls back to a directory walk.
func discoverProjectFiles(baseDir string, logger *slog.Logger) []string {
	// Try git ls-files first (respects .gitignore)
	if files, err := gitLsFiles(baseDir); err == nil && len(files) > 0 {
		logger.Debug("discovered project files via git", "count", len(files))
		return files
	}

	// Fallback: walk directory for common source extensions
	var files []string
	exts := map[string]bool{
		".go": true, ".rs": true, ".ts": true, ".tsx": true, ".js": true,
		".jsx": true, ".py": true, ".java": true, ".cpp": true, ".hpp": true,
		".c": true, ".h": true, ".kt": true, ".swift": true, ".m": true,
		".scala": true, ".rb": true, ".elixir": true,
	}
	err := filepath.WalkDir(baseDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// Unreadable entries are skipped: discovery is best-effort and a
			// single inaccessible path must not fail the whole listing.
			return nil //nolint:nilerr // intentional skip of unreadable walk entries (best-effort discovery)
		}
		if d.IsDir() {
			return nil
		}
		if exts[filepath.Ext(path)] {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		logger.Warn("failed to discover project files", "error", err)
		return nil
	}
	logger.Debug("discovered project files via directory walk", "count", len(files))
	return files
}

// gitLsFiles runs git ls-files in the given directory.
func gitLsFiles(dir string) ([]string, error) {
	cmd := exec.CommandContext(context.Background(), "git", "ls-files", "-z")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for f := range strings.SplitSeq(string(out[:len(out)-1]), "\x00") {
		if f != "" {
			files = append(files, filepath.Join(dir, f))
		}
	}
	return files, nil
}

// loadAgentModelRefs loads the default agent definitions and returns a slice
// of AgentModelRef values suitable for BuildModelsInUse. Best-effort: on
// failure, returns nil (the in-use gate degrades to "start everything").
func loadAgentModelRefs(cfg *config.Config, logger *slog.Logger) []llm.AgentModelRef {
	discovery := agents.NewDiscovery(
		agents.WithDiscoveryLogger(logger),
		agents.WithBundledPath("config/agents"),
	)
	defs, err := discovery.Discover()
	if err != nil {
		logger.Debug("Failed to discover agent definitions for in-use computation", "error", err)
		return nil
	}
	if len(defs) == 0 {
		return nil
	}
	out := make([]llm.AgentModelRef, 0, len(defs))
	for _, def := range defs {
		if def == nil {
			continue
		}
		out = append(out, llm.AgentModelRef{Model: def.Model, Enabled: def.IsEnabled()})
	}
	return out
}

// generateRandomSecretKey generates a random hex-encoded secret key of the
// specified byte length. Returns the key string and any error encountered.
func generateRandomSecretKey(byteLen int) (string, error) {
	b := make([]byte, byteLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// truncateEvidence bounds an agent response for the ralph-loop evidence
// field: ralph_loop only checks non-emptiness, but full responses can be
// kilobytes and they end up in task metadata.
func truncateEvidence(s string) string {
	const max = 300
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// sessionProjectResolver adapts *project.ProjectManager onto the narrow
// session.ProjectResolver surface the RPC session.create handler needs to
// bind a new session to its OWN project. Package session must not import
// package project, so the adapter lives here.
//
// Binding is per-session by construction: GetProject resolves an explicit
// project id, CreateOrResolveProject resolves the client's detection-context
// CWD. Neither ever consults the global active project.
type sessionProjectResolver struct {
	pm *project.ProjectManager
}

// GetProject returns the binding for an explicit project id, or nil when the
// manager is absent or the project is unknown.
func (r sessionProjectResolver) GetProject(ctx context.Context, id string) (*session.ProjectBinding, error) {
	if r.pm == nil {
		return nil, nil //nolint:nilnil // absent manager is the documented "no binding" contract, not an error
	}
	p, err := r.pm.Get(ctx, id)
	if err != nil || p == nil {
		return nil, err
	}
	return &session.ProjectBinding{ID: p.ID, Path: p.LocalPath}, nil
}

// CreateOrResolveProject resolves a filesystem path into a project binding,
// registering the project when it is unknown. This is what lets the RPC
// session.create path bind exactly like the services path.
func (r sessionProjectResolver) CreateOrResolveProject(ctx context.Context, path string) (*session.ProjectBinding, error) {
	if r.pm == nil {
		return nil, nil //nolint:nilnil // absent manager is the documented "no binding" contract, not an error
	}
	p, err := r.pm.CreateOrResolve(ctx, path)
	if err != nil || p == nil {
		return nil, err
	}
	return &session.ProjectBinding{ID: p.ID, Path: p.LocalPath}, nil
}

// jobShellGuardClassifier adapts the registered builtin shell tool's exported
// risk accessor to the shared guard's classifier seam. Both the agent-dispatched
// shell tool and scheduler-fired shell jobs therefore classify a command with
// the SAME logic — the execution-time check cannot drift from the tool's.
func jobShellGuardClassifier(tool *builtin.ShellExecuteTool) intsecurity.ShellGuardClassifier {
	if tool == nil {
		return nil
	}
	return func(command string) (intsecurity.RiskLevel, string) {
		switch tool.GetRiskLevel(command) {
		case security.RiskCritical:
			return intsecurity.RiskCritical, command
		case security.RiskHigh:
			return intsecurity.RiskHigh, command
		default:
			return intsecurity.RiskMedium, command
		}
	}
}

// shellRulesFromConfig converts the JSON5 [security.shell_permissions].rules
// map (prefix -> "allow"|"ask"|"deny") to the security-package rule type.
func shellRulesFromConfig(rules map[string]string) map[string]intsecurity.ShellRule {
	out := make(map[string]intsecurity.ShellRule, len(rules))
	for prefix, action := range rules {
		out[prefix] = intsecurity.ShellRule{Action: action}
	}
	return out
}
