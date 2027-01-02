// Package daemon provides the main daemon lifecycle management.
package daemon

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/calendar"
	"github.com/bhodgens/meept/internal/cluster"
	"github.com/bhodgens/meept/internal/comm/http"
	comprpkg "github.com/bhodgens/meept/internal/compress"
	"github.com/bhodgens/meept/internal/config"
	employeepkg "github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/eval"
	"github.com/bhodgens/meept/internal/groups"
	intakepkg "github.com/bhodgens/meept/internal/intake"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/registry"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/sysutil"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/tools/builtin"
	mcp "github.com/bhodgens/meept/internal/tools/mcp"
	"github.com/bhodgens/meept/internal/worker"
	"github.com/bhodgens/meept/pkg/constants"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// llmBudgetConfigFromConfig maps the meept.json5 llm.budget section onto the
// LLM budget tracker's config. This is the SINGLE place budget values cross
// from config into the enforcement layer.
//
// The global switch is llm.budget.enabled. When it is false the returned
// config is all-zero, which the llm.Budget tracker treats as "unlimited": no
// hourly/daily/per-task/per-session token or cost limit and no RPM rate limit.
// A zero limit always means unlimited; a value absent from the config never
// becomes a cap.
func llmBudgetConfigFromConfig(bc config.BudgetConfig) llm.BudgetConfig {
	if !bc.Enabled {
		return llm.BudgetConfig{}
	}
	return llm.BudgetConfig{
		HourlyLimit:         bc.HourlyTokenLimit,
		DailyLimit:          bc.DailyTokenLimit,
		DailyCostLimit:      bc.DailyCostLimit,
		HourlyCostLimit:     bc.HourlyCostLimit,
		RateLimitRPM:        bc.RateLimitRPM,
		Aggressiveness:      bc.Aggressiveness,
		PerTaskBudget:       bc.PerTaskTokenLimit,
		PerSessionBudget:    bc.PerSessionTokenLimit,
		PerTaskCostLimit:    bc.PerTaskCostLimit,
		PerSessionCostLimit: bc.PerSessionCostLimit,
		Mode:                llm.ParseBudgetMode(bc.Mode),
	}
}

// agentBudgetEnabled reports whether the hierarchical task/phase/turn budget
// should be wired. It is governed by the SAME single global switch as every
// other budget (llm.budget.enabled) plus a positive total; agent.budget has no
// enable flag of its own. A zero/absent total means "unlimited" - the
// hierarchy is never constructed.
func agentBudgetEnabled(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	return cfg.LLM.Budget.Enabled && cfg.Agent.Budget.Total > 0
}

// defaultPlanSweepInterval mirrors plan.defaultSynthesisReclaimInterval
// (5m): the stalled-executing sweep shares the synthesis reclaimer's
// cadence without importing the unexported constant.
const defaultPlanSweepInterval = 5 * time.Minute

// Daemon manages the meept daemon lifecycle.
//
//nolint:revive // stutter with package name is intentional for API clarity
type Daemon struct {
	config     *Config
	fullConfig *config.Config // Full configuration loaded from file
	bus        *bus.MessageBus
	registry   *registry.Registry
	rpc        *rpc.Server
	// reasoningHandler is the reasoning.* RPC handler constructed in New.
	// Held so ReloadModelsConfig can push the swapped *config.ModelsConfig
	// pointer onto it (issue #605). Nil when the RPC transport is disabled.
	reasoningHandler    *rpc.ReasoningHandler
	httpServer          *http.Server
	components          *Components // Agent, tools, LLM, etc.
	metricsStore        *metrics.Store
	metricsCollector    *metrics.Collector
	compressionStore    comprpkg.CCRStore
	compressionPipeline *comprpkg.Pipeline
	taskCollector       *metrics.TaskCollector
	logger              *slog.Logger

	// Plan system
	planStore   *plan.SQLiteStore
	planManager *plan.PlanManager
	planHandler *plan.PlanHandler

	status        atomic.Value // stores models.DaemonStatus
	startTime     time.Time
	pidFile       string
	shutdownOnce  atomic.Bool  // DAE-H1: per-instance guard (was package-level, broke test isolation)
	drainOverride atomic.Int64 // requested drain timeout (ns); 0 = ShutdownTimeout default

	// runCtx/runCancel is the lifecycle context for background goroutines
	// started by Run (the stalled-executing sweep ticker et al.). Derived
	// from Run's parent at boot and cancelled at the start of shutdown, so
	// those goroutines exit promptly on the SIGTERM path — the shipped
	// binary calls Run with context.Background(), which is never cancelled
	// by the signal handler (it calls shutdown() directly), so without this
	// the ticker outlives Run and keeps sweeping a closed plan store
	// (bughunt L7). Written once at Run entry, read only from Run/shutdown
	// on the same goroutine.
	runCtx    context.Context
	runCancel context.CancelFunc

	// kanbanSidecar supervises the daemon-spawned meept-kanban gateway
	// ([kanban].sidecar_enabled, DEFAULT TRUE — opt out with false =
	// nil = no process). Owned by StartKanbanSidecar, torn down by
	// stopKanbanSidecar in shutdown().
	kanbanSidecar *kanbanSupervisor

	// kanban holds the live [kanban].enabled wiring bundle (store,
	// projector, reconciler, human lane, pairing) built once in New.
	// nil = subsystem disabled: byte-identical boot (no goroutine, no
	// store file, no RPC registration). Torn down by stopKanban in
	// shutdown().
	kanban *kanbanServices

	// kanbanTuning is the test-only override for the supervisor timings,
	// read by StartKanbanSidecar before the loop goroutine exists.
	kanbanTuning *kanbanSidecarConfig
}

// Config holds daemon configuration.
type Config struct {
	SocketPath      string
	PIDFile         string
	StateDir        string
	WorkingDir      string
	ShutdownTimeout time.Duration
	LogLevel        slog.Level

	// LogStream is where the daemon writes its slog output. When set (the
	// daemon binary hands it the capped rotating writer), ALL daemon logging
	// flows through the cap; when nil (tests, callers that do not manage a
	// log file) it falls back to os.Stderr. Without this seam the daemon
	// wrote to os.Stderr unconditionally, so a detached spawn's inherited
	// raw fd on meept.log received the entire, uncapped log while the capped
	// writer also wrote the same file — the unbounded-growth shape
	// d8baa793 was written to stop (bughunt H3).
	LogStream io.Writer

	// Optional pre-loaded full config (used when --config flag is provided)
	FullConfig *config.Config

	// Optional pre-loaded models config (used by tests to avoid loading real config)
	ModelsConfig *config.ModelsConfig

	// Security settings
	AllowedPaths                []string
	BlockedPaths                []string
	BlockFinancial              bool
	RequireConfirmationHigh     bool
	RequireConfirmationCritical bool
}

// DefaultConfig returns the default daemon configuration.
func DefaultConfig() *Config {
	homeDir, _ := os.UserHomeDir()
	stateDir := filepath.Join(homeDir, ".meept")
	return &Config{
		SocketPath:      filepath.Join(stateDir, "meept.sock"),
		PIDFile:         filepath.Join(stateDir, "meept.pid"),
		StateDir:        stateDir,
		WorkingDir:      "", // set per-session; daemon CWD is not the user's project
		ShutdownTimeout: 10 * time.Second,
		LogLevel:        slog.LevelInfo,
	}
}

// New creates a new Daemon instance.
func New(cfg *Config) (daemon *Daemon, err error) {
	// drainRequest carries daemon.shutdown's drain_timeout_s from handler
	// registration time to Daemon construction below.
	var drainRequest atomic.Int64
	if cfg == nil {
		cfg = DefaultConfig()
	}

	// Ensure state directory exists
	if err := os.MkdirAll(cfg.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create state directory: %w", err)
	}

	// Set up logging
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	// Route the daemon's logging through the caller-provided capped writer
	// when one is supplied (the daemon binary hands it the logrotate cap);
	// fall back to os.Stderr otherwise. This is what makes the log cap the
	// only writer on meept.log in a detached spawn (bughunt H3).
	logDest := io.Writer(os.Stderr)
	if cfg.LogStream != nil {
		logDest = cfg.LogStream
	}
	logger := slog.New(slog.NewTextHandler(logDest, opts))

	// Use pre-loaded config if provided (e.g. from --config flag), otherwise load defaults
	var fullCfg *config.Config
	if cfg.FullConfig != nil {
		fullCfg = cfg.FullConfig
	} else {
		var err error
		fullCfg, err = config.LoadDefault()
		if err != nil {
			logger.Warn("Failed to load config, using defaults", "error", err)
			fullCfg = config.DefaultConfig()
		}
	}

	// Create message bus
	msgBus := bus.New(nil, logger)

	// Create registry
	reg := registry.New(logger)

	// Create RPC server (if enabled)
	var rpcServer *rpc.Server
	var proxy *rpc.ProxyHandler
	var chatSubmitHandler *rpc.SubmitHandler
	var reasoningHandler *rpc.ReasoningHandler
	if fullCfg.Transport.RPC.Enabled {
		rpcServer = rpc.New(&rpc.Config{
			SocketPath: cfg.SocketPath,
			// Leaf 08 (finding F): the peer-cred allowlist is now real
			// enforcement at the accept stage when a list is set.
			// enforce_allowed_uids=false is the log-only rollback flag.
			AllowedUIDs:        fullCfg.Transport.RPC.AllowedUIDs,
			EnforceAllowedUIDs: fullCfg.Transport.RPC.EnforceAllowedUIDs,
			PeerCredLog:        &fullCfg.Transport.RPC.PeerCredLog,
		}, msgBus, logger)

		// Async chat submit (leaf 02): the proxy's default submit handler
		// carries no turn registry; this shared one (constructed below,
		// after components) does, so submit dedupe and handler-side turn
		// tracking agree. Must be set BEFORE RegisterProxyMethods.
		proxy = rpc.NewProxyHandler(msgBus)

		// Stall-based sync-wait ceiling: keep the chat proxy alive at
		// least as long as the legacy sync wait's hard cap (plus 15s of
		// margin) so waitForTaskCompletion's graceful still-running reply
		// lands before the transport times out. Floor stays 120s for the
		// byte-identical legacy behavior (escape hatch / old configs).
		proxy.SetChatProxyTimeout(max(120*time.Second, fullCfg.Orchestrator.SyncWaitMax+15*time.Second))

		// Register proxy handlers that forward to bus subscribers
		proxy.RegisterProxyMethods(rpcServer)

		// Register security handlers (Go-native, high-performance)
		securityCfg := security.Config{
			AllowedPaths:                cfg.AllowedPaths,
			BlockedPaths:                cfg.BlockedPaths,
			BlockFinancial:              cfg.BlockFinancial,
			RequireConfirmationHigh:     cfg.RequireConfirmationHigh,
			RequireConfirmationCritical: cfg.RequireConfirmationCritical,
		}
		securityHandler := rpc.NewSecurityHandler(securityCfg)
		securityHandler.RegisterSecurityMethods(rpcServer)

		// Register dev handlers (model switching, testing, etc.)
		devHandler := rpc.NewDevHandler()
		devHandler.RegisterDevMethods(rpcServer)

		// Register RPC server as a component
		if err := reg.Register(rpcServer); err != nil {
			return nil, fmt.Errorf("failed to register RPC server: %w", err)
		}

		logger.Info("RPC transport enabled", "socket", cfg.SocketPath)
	} else {
		logger.Info("RPC transport disabled")
	}

	// Create agent components (LLM, tools, agent loop, chat handler)
	components, err := NewComponents(context.Background(), fullCfg, msgBus, logger, cfg.ModelsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create components: %w", err)
	}

	// Set default model info on RPC server for status reporting
	if rpcServer != nil && components.ModelsConfig != nil {
		rpcServer.SetDefaultModel(components.ModelsConfig.Model)
	}

	// Async-turn registry (async-turn-migration leaf 02/03): one shared
	// registry tracks submitted turns for the ChatHandler (Touch/Complete)
	// and the submit handler's idempotent-retry dedupe, so both surfaces
	// agree on which turn ids exist.
	var turnRegistry *agent.TurnRegistry
	if components != nil && components.ChatHandler != nil {
		turnRegistry = agent.NewTurnRegistry()
		components.ChatHandler.SetTurnRegistry(turnRegistry)

		// Leaf 04 (interactive-usability): the strategic planner's C7
		// liveness heartbeat — interview pauses (and draft/seal activity)
		// Touch the tracked turn through this seam so a long human wait
		// never reads as staleness. First production wiring of the seam;
		// nil-guarded on the orchestrator like every planner wiring site.
		// F-NIL-ORCH (harness selftest SIGSEGV): the Orchestrator is only
		// built when the orchestrator subsystem wires (components.go:4958);
		// a multiagent-disabled boot leaves it nil and Strategic() on the
		// nil receiver dereferenced o.strategic. Guard the receiver.
		if components.Orchestrator != nil {
			if sp := components.Orchestrator.Strategic(); sp != nil {
				sp.SetTurnLivenessTouch(func(taskID string) {
					if turnID := turnRegistry.TurnIDForTask(taskID); turnID != "" {
						turnRegistry.Touch(turnID)
					}
				})
			}
		}

		// Liveness watchdog + turn reaper (async-turn-migration leaf 06):
		// emits turn.terminal failed events for submitted turns that
		// stopped making progress, so every submitted turn eventually
		// reaches a terminal state. Started here with the handler wiring
		// and stopped in Components.stopComponents; disabled config
		// constructs nothing (zero goroutines).
		twCfg := fullCfg.Orchestrator.TurnWatchdog
		if twCfg.Enabled {
			watchdog := agent.NewTurnWatchdog(
				turnRegistry,
				components.ChatHandler.EmitTurnTerminal,
				logger.With("component", "turn-watchdog"),
			)
			// Leaf 04 (interactive-usability): the C7 exemption accessor now
			// also recognizes the planner-interview pause — a task carrying a
			// fresh planner_interview metadata block reports the
			// awaiting_interview sentinel and is exempt from staleness
			// reaping within the interview wait window.
			watchdog.SetTaskStateFunc(agent.TurnStateFunc(components.TaskStore))
			watchdog.Start(
				time.Duration(twCfg.IntervalSeconds)*time.Second,
				time.Duration(twCfg.StaleAfterSeconds)*time.Second,
			)
			components.TurnWatchdog = watchdog
			logger.Info("turn watchdog started",
				"interval_s", twCfg.IntervalSeconds,
				"stale_after_s", twCfg.StaleAfterSeconds,
			)
		}
	}

	// Wire the shared chat.submit handler (leaf 02, F17): the handler needs
	// only msgBus + the turn registry — NOT the RPC server. Construct it
	// unconditionally (when a registry exists) so the HTTP
	// /api/v1/chat/submit endpoint works on an HTTP-only daemon
	// (transport.rpc.enabled=false); pre-fix it was built only inside the
	// rpc gate and HTTP answered 503. The proxy/rpc registration stays
	// inside the rpc gate.
	if turnRegistry != nil {
		chatSubmitHandler = rpc.NewSubmitHandler(msgBus, turnRegistry, logger)
		// Session store: lets chat.submit resolve a submit's session_id to
		// the session's OWN conversation id (step-lane workdir injection
		// finding). Nil-safe: without a store the legacy minted-conv
		// behavior applies.
		if components.SessionStore != nil {
			chatSubmitHandler.SetSessionStore(components.SessionStore)
		}
	}
	if rpcServer != nil && proxy != nil {
		if chatSubmitHandler == nil {
			// Unreachable with the default ChatHandler wiring; a
			// registry-less fallback keeps the RPC method functional.
			chatSubmitHandler = rpc.NewSubmitHandler(msgBus, nil, logger)
		}
		proxy.SetSubmitHandler(chatSubmitHandler)
		rpcServer.RegisterHandler("chat.submit", chatSubmitHandler.Submit)
	}

	// groups.* surface (agent-groups 03-mutation-gate, C5): direct Go
	// handlers — no bus path. Registered AFTER components exist (this
	// block needs the live registry, the shared users store, and the tool
	// registry for C6 validation). bughunt D3: the groups audit lane
	// rides components.ToolGateAudit — the ONE shared audit-chain store
	// over tool_audit_chain.db (the tool gate's G2 lane shares the same
	// pool) — instead of opening a SECOND pool over the same file, whose
	// two MaxOpenConns(1) pools lost rows under cross-pool concurrent
	// appends. A degraded open (nil store) degrades auditing, never the
	// gate.
	// groupsHandlerForReasoning carries the handler out to the reasoning
	// registration block below (RG-8/R2-2: reasoning.set_budgets must
	// marshal + persist under the groups handler's mu -> cfgSaveMu
	// ordering — both handlers share fullCfg and meept.json5).
	var groupsHandlerForReasoning *rpc.GroupsHandler
	if rpcServer != nil && proxy != nil && fullCfg != nil && components != nil {
		groupsAudit := components.ToolGateAudit
		groupsHandler := rpc.NewGroupsHandler(fullCfg, defaultConfigFilePath(), components.AgentRegistry, components.AuthUsersStore, groupsAudit)
		if components.ToolRegistry != nil {
			// STALE-SNAPSHOT FIX (daemon wiring audit, fix 2): the eager
			// SetToolValidation snapshot here predates Components.Start —
			// the scheduler/ledger/platform/employee-messaging/voice tools
			// register during Start, so an eager set rejects valid
			// assignments (e.g. voice_call) forever. Wire the LAZY provider
			// instead: the C6 assignment-time check resolves CanonicalNames
			// from the LIVE registry per request, the same ordering the
			// Start-time boot check relies on.
			groupsHandler.SetKnownToolsProvider(components.ToolRegistry.CanonicalNames)
			groupsHandler.SetToolValidation(components.ToolRegistry.CanonicalNames(), agent.CanonicalToolName)
		}
		// Diagnosis surface (agent-groups leaf 06): the report-only
		// groups.check + per-entry explain attribution ride the same
		// handler through the shared groups.Explain/Check engine. The
		// normalizer injects the registry-backed grant vocabulary (same
		// seam the resolver construction in components uses) so the C6
		// tool-name leg validates against the live vocabulary.
		//
		// Employee ids (secretary) are not in the discovered AGENT.md
		// roster. The resolver is injected here so services never imports
		// internal/employee (that edge cycles through bot and comm/http).
		diag := services.NewGroupsService(fullCfg, "config/agents")
		// Issue #183 cross-package reader half: explain/check resolve
		// through this service on request threads while per-connection
		// groups.assign/remove mutate the SAME live config under the
		// handler's mutex. Route the service's table reads through the
		// handler's lock-held snapshot so the service never observes an
		// unsynchronized read (services cannot import rpc — the seam is
		// this injected func value).
		diag.SetGroupsSectionProvider(groupsHandler.GroupsView)
		diag.SetEmployeeExplainResolver(newGroupsEmployeeResolver(components.EmployeeManager))
		groupsHandler.SetDiagnosisService(diag)
		// Overrides reader seam (agent-groups leaf 07): groups.check
		// loads $MEEPT_HOME/group_overrides.json5 per request through the
		// same injected clock the resolver seam uses (MEEPT_GROUPS_NOW
		// pins it for the e2e gate). A load error surfaces to the caller
		// as a named check failure — never silent zero counts.
		groupsHandler.SetOverridesLoader(func() (groups.OverridesReader, error) {
			return groups.LoadOverrides(groupsOverridesPath(), groups.OverrideLoadOptions{
				Now: EnvGroupsNow,
			})
		})
		proxy.SetGroupsHandler(groupsHandler)
		proxy.RegisterGroupsMethods(rpcServer)
		logger.Info("Groups RPC handlers registered", "audit_chain", groupsAudit != nil)
		groupsHandlerForReasoning = groupsHandler
	}
	// NOTE: skills RPC handler registration moved AFTER
	// initializeSkillEvolver (below) — it captures components.SkillEvolver
	// in its closures, and the evolver is constructed only in the plan-system
	// wiring section. Registered at the old position, skills.evolve always
	// answered "skill evolver not configured" (found by the
	// continuity-regressions e2e suite, 2026-09-28).

	// Register routing-log handlers (Phase 4 wiring: meept routing CLI surface)
	if rpcServer != nil && components.RoutingLogger != nil {
		rpc.RegisterRoutingHandlers(rpcServer, components.RoutingLogger)
		logger.Info("Routing log RPC handlers registered")
	}

	// Register template handlers
	if rpcServer != nil && components.TemplateRegistry != nil {
		rpc.RegisterTemplateHandlers(rpcServer, components.TemplateRegistry, components.SkillExecutor)
		logger.Info("Template RPC handlers registered",
			"template_count", components.TemplateRegistry.Count(),
		)
	}

	// Register self-improve handlers (native Go, calling Controller directly)
	if rpcServer != nil {
		siHandler := rpc.NewSelfImproveHandler(components.SelfImproveCtrl)
		siHandler.RegisterSelfImproveMethods(rpcServer)
		if components.SelfImproveCtrl != nil {
			logger.Info("Self-improve RPC handlers registered")
		}

		// Register cache handler (native Go)
		cacheHandler := rpc.NewCacheHandler(components.TokenCache, logger)
		cacheHandler.RegisterCacheMethods(rpcServer)
		if components.TokenCache != nil {
			logger.Info("Token cache RPC handlers registered")
		}

		// Register queue (steer/follow-up) handlers (native Go, calling AgentRegistry directly)
		queueHandler := rpc.NewQueueHandler(components.AgentRegistry)
		// Identity canonicalization (20261121-interactive-usability leaf
		// 01): a raw session id (or thread-scoped conversation id) sent
		// as conversation_id resolves to the session's owning
		// conversation id before the queue lookup - the loop registers
		// under its RESOLVED conv id, so the single-key miss used to 404
		// every steer/followup from GUI-shaped clients.
		if components.SessionStore != nil {
			queueHandler.SetSessionStore(components.SessionStore)
		}
		queueHandler.RegisterQueueMethods(rpcServer)
		if components.AgentRegistry != nil {
			logger.Info("Queue RPC handlers registered")
		}

		// Register MCP management handlers (mcp.list, mcp.set_enabled).
		// The handler reads on-disk config fresh, mutates Enabled, persists
		// atomically via SaveMCPConfig, then calls Manager.Reload so newly
		// enabled servers start and newly disabled servers stop. A
		// tool-registry refresher is attached so toggled-on servers' tools
		// become visible to agents without a daemon restart, and toggled-off
		// servers' tools are unregistered.
		if components.MCPManager != nil {
			mcpRPCHandler := rpc.NewMCPHandler(components.MCPManager, fullCfg.MCP.ConfigFile)
			if refresher := newMCPToolRefresher(components.ToolRegistry, components.MCPManager, newMCPSanitizer(components.SecurityOrchestrator), logger); refresher != nil {
				mcpRPCHandler.SetToolRefresher(refresher)
			}
			mcpRPCHandler.RegisterMCPMethods(rpcServer)
			logger.Info("MCP RPC handlers registered")
		}

		// Always register acp.list even when the manager is nil so HTTP
		// GET /api/v1/acp/agents returns the disabled envelope, never 500.
		acpRPCHandler := rpc.NewACPHandler(components.ACPManager)
		// Approver-identity gate (audit M5): enforce by default;
		// [acp] approver_identity="off" is the documented escape hatch.
		acpRPCHandler.SetApproverEnforcement(fullCfg.ACP.ApproverIdentity != "off")
		acpRPCHandler.SetLogger(logger)
		acpRPCHandler.RegisterACPMethods(rpcServer)

		// Register scheduler RPC handlers (direct Go handlers override bus proxy)
		if components.Scheduler != nil {
			scheduler.RegisterRPCHandlers(rpcServer, components.Scheduler)
			logger.Info("Scheduler RPC handlers registered")
		}

		// Register backup/config-sync/peer-sync RPC handlers. Each method
		// nil-guards its dependency, so it is safe to register the handler
		// even when individual components are not configured; callers get
		// a "service not available" error instead of "method not found".
		backupSyncHandler := rpc.NewBackupSyncHandler(components.BackupScheduler, components.ConfigSyncer, components.SyncPuller)
		if components.UsersSync != nil {
			backupSyncHandler.SetUsersSync(components.UsersSync)
		}
		backupSyncHandler.RegisterBackupSyncMethods(rpcServer)
		logger.Info("Backup/sync RPC handlers registered",
			"backup", components.BackupScheduler != nil,
			"config_sync", components.ConfigSyncer != nil,
			"peer_sync", components.SyncPuller != nil)

		// Wire firewall stats getter (exposes context firewall metrics via RPC)
		if rpcServer != nil && components.AgentLoop != nil {
			rpcServer.FirewallStatsGetter = func() map[string]any {
				return components.AgentLoop.FirewallStats()
			}
			logger.Info("Firewall stats RPC getter registered")
		}

		// Wire egress secrets-proxy status getter
		// (plans/containment-and-computer-use/04-egress-proxy.md): exposes the
		// bound loopback address and leak-attempt counter via daemon.status.
		if rpcServer != nil {
			rpcServer.SecretsProxyStatusGetter = components.SecretsProxyStatus
		}

		// Wire the session-store durability state getter (HI-2, finding B):
		// "degraded" when boot fell back to the in-memory session store via
		// daemon.allow_in_memory. The flag is set inside NewComponents and
		// never mutated afterwards, so the closure is race-free.
		if rpcServer != nil {
			rpcServer.PersistenceGetter = func() string {
				if components.DegradedPersistence {
					return "degraded"
				}
				return "durable"
			}
		}

		// Wire dispatcher classification-method stats getter (exposes the
		// dispatcher's ByMethod dispatch counts via daemon.status for
		// classifier regression tracking).
		if rpcServer != nil && components.Dispatcher != nil {
			rpcServer.DispatcherStatsGetter = func() map[string]int {
				return components.Dispatcher.GetStats().ByMethod
			}
		}

		// Wire deterministic (cached-fetch) gate disclosure (phase-2-3
		// P2.3): lets meept-bench verify the mode is live via daemon.status
		// before running suites requiring tools.cached_fetch. Reads the
		// status handler's mirrored gate so env-override and config agree.
		if rpcServer != nil && components.StatusHandler != nil {
			rpcServer.DeterministicToolsGetter = func() bool {
				return components.StatusHandler.deterministicTools
			}
		}

		// Wire budget stats getter (FIX #0031/#0035 - exposes token budget via RPC).
		// Snapshot pass-through of the authoritative Budget.GetStatus()
		// (budget-status-consistency Contract 1): the booleans ride the
		// snapshot so the RPC handler never recomputes them from raw counters.
		if rpcServer != nil && components.LLMClient != nil {
			budget := components.LLMClient.Budget()
			if budget != nil {
				rpcServer.BudgetStatusSnapshotGetter = func() llm.BudgetStatusSnapshot {
					return llm.SnapshotFromStatus(budget.GetStatus())
				}
				// Expose the configured token limits (0 = disabled) so status
				// clients print usage against the limit instead of inferring a
				// bogus 100% from used+remaining.
				rpcServer.TokenLimitGetter = func() (int, int) {
					bs := budget.GetStatus()
					return bs.HourlyLimit, bs.DailyLimit
				}
			}
		}
	}

	// Initialize cluster components (if config exists)
	var clusterCfg *cluster.Config
	var clusterEngine *cluster.GossipEngine
	var clusterGitSync *cluster.GitSync
	var clusterWG *cluster.WireGuardManager
	var clusterMQ *queue.ClusterQueue
	var queueStore *queue.Store

	cfgPath := cluster.DefaultClusterConfigPath()
	if loadedCfg, err := cluster.LoadClusterConfig(cfgPath); err == nil && loadedCfg != nil {
		clusterCfg = loadedCfg
		logger.Info("cluster config loaded",
			"path", cfgPath,
			"cluster_id", clusterCfg.ClusterID,
			"node_id", clusterCfg.NodeID,
		)

		// Create gossip engine if we have a message bus
		if msgBus != nil {
			localNodeID := clusterCfg.NodeID
			if localNodeID == "" {
				localNodeID = "local"
			}
			clusterEngine = cluster.NewGossipEngine(clusterCfg, localNodeID, msgBus, logger)
		}

		// Create git sync for cluster membership registry
		gitRepoPath := filepath.Join(cfg.StateDir, "cluster")
		clusterGitSync = cluster.NewGitSync(clusterCfg, clusterCfg, gitRepoPath, logger)
		// Expose to components so the git-sync heartbeat loop actually runs
		// (NewComponents starts it). Without this assignment the heartbeat
		// loop never starts, member records go stale, GetMembers filters
		// every peer out, and the gossip transport has nobody to send to
		// (found in the totem live verification).
		if components != nil {
			components.ClusterGitSync = clusterGitSync
		}

		// Wire the git-sync membership registry as the gossip transport's
		// members provider so Publish reaches peers over TCP. Without this
		// the engine runs local-only ("no members provider") and every
		// cluster.* event never leaves the node (found in multiuser live
		// verification: USERS_SYNC never crossed nodes).
		if clusterEngine != nil && clusterGitSync != nil {
			localNodeID := clusterCfg.NodeID
			if localNodeID == "" {
				localNodeID = "local"
			}
			clusterEngine = cluster.NewGossipEngine(clusterCfg, localNodeID, msgBus, logger,
				cluster.WithMembersProvider(clusterGitSync))
		}

		// Create WireGuard manager for mesh networking (best-effort; non-fatal on macOS)
		wgConfigPath := filepath.Join(gitRepoPath, "wireguard")
		wgIface := clusterCfg.Network.Interface
		if wgIface == "" {
			wgIface = "wg0"
		}
		wgMgr, wgErr := cluster.NewWireGuardManager(wgConfigPath, wgIface)
		if wgErr != nil {
			logger.Warn("failed to create WireGuard manager, continuing without it", "error", wgErr)
		} else {
			clusterWG = wgMgr
		}

		// Create cluster-aware queue wrapping the existing queue
		if components != nil && components.Queue != nil {
			localNodeID := clusterCfg.NodeID
			if localNodeID == "" {
				localNodeID = "local"
			}
			cqConfig := queue.ClusterQueueConfig{
				// bughunt 2026-11-07 dispatcher-queue F-2: the claim timeout
				// must come from the QUEUE section (default 5 min, normalized
				// in cluster.Config.Load), NOT the gossip heartbeat interval
				// (default 30s). Worker heartbeats fire every 60s, so a 30s
				// claim deadline expired between heartbeats: every job
				// running >~30s was reclaimed mid-flight and double-dispatched.
				DefaultClaimTimeout:     clusterCfg.Queue.DefaultClaimTimeout,
				NodeReachabilityTimeout: clusterCfg.Gossip.PeerTimeout,
				FullPayloadReplication:  false,
			}
			if cqConfig.DefaultClaimTimeout <= 0 {
				cqConfig.DefaultClaimTimeout = 5 * time.Minute
			}
			if pq, ok := components.Queue.(*queue.PersistentQueue); ok {
				queueStore = pq.Store()
			}
			clusterMQ = queue.NewClusterQueue(components.Queue, queueStore, localNodeID, logger, cqConfig)
		}
	} else if err != nil {
		logger.Debug("cluster config not found, cluster features disabled", "path", cfgPath, "error", err)
	}

	// Use the WireGuard manager created above (clusterWG)
	clusterWireGuard := clusterWG

	// Register cluster RPC handlers if RPC server is available
	if rpcServer != nil && (clusterEngine != nil || clusterCfg != nil) {
		clusterHandler := rpc.NewClusterHandler(clusterEngine, clusterGitSync, clusterCfg)
		clusterHandler.SetClusterQueue(clusterMQ)
		clusterHandler.SetStore(queueStore)
		clusterHandler.RegisterClusterMethods(rpcServer)
		logger.Info("cluster RPC handlers registered")
	}

	// Wire cluster queue into components
	if clusterMQ != nil {
		if components != nil {
			components.ClusterQueue = clusterMQ
			// Move the worker pool onto the ClusterQueue so job claims
			// carry cluster claim bookkeeping (heartbeat timeout, stale
			// reclaim, gossip replication). The pool was created in
			// NewComponents against the raw PersistentQueue; the swap
			// only affects future claims (see Pool.SetQueue). No-op
			// when the pool never came up.
			if components.WorkerPool != nil {
				components.WorkerPool.SetQueue(clusterMQ)
				// Reclaim locally-tracked claims whose worker died
				// between Claim and Complete/Fail (stale-claim sweep).
				clusterMQ.StartReclaimSweeper()
				// RPC queue surface follows the same swap so
				// queue.claim/complete carry cluster semantics.
				if components.QueueHandler != nil {
					components.QueueHandler.SetQueue(clusterMQ)
				}
				logger.Info("worker pool queue swapped to ClusterQueue (cluster claim semantics active)")
			}
		}
	}

	// Wire cluster engine into components
	if clusterEngine != nil {
		if components != nil {
			components.ClusterEngine = clusterEngine
		}
	}

	// Phase 4 gossip wiring: register domain handler, wire publisher.
	// Conflict resolver arbitrates entity-level conflicts (same memory ID
	// from different peer nodes) using last-write-wins semantics.
	// Task 4.8: construct a shared Metrics struct for both engine and
	// handler so publish-side and receive-side counters land together.
	if components != nil && components.DualStore != nil && clusterEngine != nil {
		conflictResolver := cluster.NewConflictResolver(logger)
		clusterMetrics := cluster.NewMetrics()
		gossipHandler := cluster.NewGossipHandler(components.DualStore, clusterCfg.NodeID, logger, conflictResolver)
		gossipHandler.SetMetrics(clusterMetrics)
		components.GossipHandler = gossipHandler
		components.ClusterMetrics = clusterMetrics
		components.DualStore.SetGossipPublisher(clusterEngine)
		clusterEngine.SetConflictResolver(conflictResolver)
		clusterEngine.SetMetrics(clusterMetrics)
		clusterEngine.RegisterHandler(gossipHandler)
		// Register the cluster users pool (multiuser leaf 03) so inbound
		// USERS_SYNC events reach its merge path. No-op effect when
		// multi-user is disabled: OnEvent exits early on !Enabled.
		if components.UsersSync != nil {
			clusterEngine.RegisterHandler(components.UsersSync)
			logger.Info("users sync handler registered with cluster engine")
		}
		logger.Info("gossip handler registered with cluster engine")
	}

	// Wire cluster config into components
	if clusterCfg != nil {
		if components != nil {
			components.ClusterConfig = clusterCfg
		}
	}

	// Wire WireGuard sync into components
	if clusterWireGuard != nil {
		if components != nil {
			components.ClusterWireGuard = clusterWireGuard
		}
	}

	// Wire cluster resource model components (spec 2026-07-01 §3.2, Phase 6)
	if components != nil {
		if err := components.wireClusterResources(context.Background()); err != nil {
			logger.Warn("cluster resource wiring failed", "error", err)
		}
	}

	// Wire secret containment: broker + egress proxy
	// (plans/containment-and-computer-use/04-egress-proxy.md). Fails only on
	// explicit proxy bind errors; broker failures degrade to log-only.
	if components != nil {
		if err := components.wireSecretsProxy(context.Background()); err != nil {
			logger.Error("secrets egress proxy failed to start", "error", err)
		}
	}

	// Register dispatch RPC methods if the dispatch handler is wired
	if components != nil && components.DispatchHandler != nil && rpcServer != nil {
		components.DispatchHandler.RegisterDispatchMethods(rpcServer)
		logger.Info("dispatch RPC methods registered")
	}

	// Create config service for HTTP server
	configService, err := http.NewConfigService()
	if err != nil {
		logger.Warn("Failed to create config service", "error", err)
	}

	// Create daemon control for HTTP server
	daemonControl, err := NewDaemonControl()
	if err != nil {
		logger.Warn("Failed to create daemon control", "error", err)
	}

	// Create metrics store — unless NewComponents already opened it for the
	// token cache (context-reduction L02). The cache-enabled path constructs
	// the store at <data_dir>/metrics.db inside components.go and hands the
	// handle back on Components.MetricsStore; reusing it here avoids two
	// SQLite writer connections to the same file (the pre-L02 shape also
	// double-wired the coordinator via SetMetricsStore below). Cache
	// disabled => MetricsStore is nil and this open runs exactly as before.
	var metricsStore *metrics.Store
	if components != nil && components.MetricsStore != nil {
		metricsStore = components.MetricsStore
		logger.Info("Reusing metrics store opened for token cache coordinator")
	} else {
		metricsStore, err = metrics.NewStore(&metrics.StoreConfig{
			DatabasePath:  filepath.Join(cfg.StateDir, "metrics.db"),
			BatchSize:     100,
			FlushInterval: 10 * time.Second,
		})
		if err != nil {
			logger.Warn("Failed to create metrics store", "error", err)
		}
	}

	// Wire metrics store to cache coordinator. With the L02 construction-time
	// wiring the coordinator already holds this same store; the nil-safe
	// setter is kept as a no-op-in-practice belt-and-braces for any path
	// where the cache predates the store.
	if metricsStore != nil && components != nil && components.TokenCache != nil {
		components.TokenCache.SetMetricsStore(metricsStore)
	}
	if metricsStore != nil && components != nil && components.ChatHandler != nil {
		components.ChatHandler.SetMetricsStore(metricsStore)
	}
	if metricsStore != nil && components != nil && components.Dispatcher != nil {
		components.Dispatcher.SetMetricsStore(metricsStore)

		// Failure/replan outcome capture (classifier-outcome-loop leaf 03,
		// Signal B): the orchestrator's tactical/strategic layers mark the
		// dispatch rows of re-planned tasks 'failed_replan' at the Escalate
		// and quickplan-fallback sites. Both setters are nil-guarded.
		if components.Orchestrator != nil {
			if ts := components.Orchestrator.Tactical(); ts != nil {
				ts.SetMetricsStore(metricsStore)
			}
			if sp := components.Orchestrator.Strategic(); sp != nil {
				sp.SetMetricsStore(metricsStore)
			}
		}

		// Salted input hashing for dispatch_log (classifier-observability
		// S4): the daemon owns the per-install salt and injects a closure
		// over metrics.HashInput; the dispatcher stays crypto-agnostic.
		// A load failure degrades to no hasher => input_hash "" (rows keep
		// recording, just without the hash) rather than blocking startup.
		if saltID, salt, saltErr := metrics.LoadOrCreateSalt(cfg.StateDir); saltErr != nil {
			logger.Warn("failed to load classifier salt; dispatch input_hash disabled", "error", saltErr)
		} else {
			components.Dispatcher.SetInputHasher(func(message string) string {
				return metrics.HashInput(saltID, salt, message)
			})
		}
	}

	// Per-provider/per-agent token accounting (metrics.db llm_calls):
	// attach the store to every LLM chatter so each completed call
	// appends to the ledger and the model_performance rollup.
	if metricsStore != nil && components != nil && components.LLMClient != nil {
		components.LLMClient.SetUsageStore(metricsStore)
	}
	if metricsStore != nil && components != nil {
		if pm, ok := components.LLMProvider.(llm.UsageStoreAttacher); ok {
			pm.SetUsageStore(metricsStore)
		}
	}

	// Register dispatch trace handlers
	if rpcServer != nil && metricsStore != nil {
		rpc.RegisterDispatchHandlers(rpcServer, metricsStore)
		// Session-fidelity C-C3: metrics.toolset.get read surface for the
		// content-addressed tool-schema blobs stored at llm call time.
		// DEPRECATED (delta-C C-05): no client in the tree calls it — the GUI
		// reads GET /api/v1/metrics/toolsets/{hash} via WithToolSchemaProvider
		// below. Registered for compatibility only; see
		// internal/rpc/metrics_toolset.go.
		rpc.RegisterToolsetHandlers(rpcServer, metricsStore)
		// C5 dual-key resolution (02-routing/02): session.dispatch_trace
		// maps a primary session id or thread id to the owning
		// conversation. nil-safe setter: unset keeps legacy behavior.
		rpcServer.SetDispatchSessionStore(nilSafeSessionStore(components))
		// Leaf 08: count accept-stage UID rejections in metrics_live
		// (rpc.uid_rejected, tag reason). Nil-safe setter.
		rpcServer.SetMetricsStore(metricsStore)
		logger.Info("Dispatch trace RPC handlers registered")
	}

	// Wire metrics store to EmployeeManager for the six employee.* metrics
	// (spec lines 668-674). SetMetricsStore is a nil-safe setter.
	if metricsStore != nil && components != nil && components.EmployeeManager != nil {
		components.EmployeeManager.SetMetricsStore(metricsStore)
		logger.Info("EmployeeManager wired to metrics store")
	}

	// Wire metrics recorder to runtime manager for lifecycle metrics
	if metricsStore != nil && components != nil && components.ContainerManager != nil {
		components.ContainerManager.SetMetricsRecorder(&runtimeMetricsAdapter{store: metricsStore})
	}

	// Wire task collector and response analyzer to agent loop
	var taskColl *metrics.TaskCollector
	if metricsStore != nil && components != nil && components.AgentLoop != nil {
		// Share the same *sql.DB handle as the metrics store to avoid
		// SQLite locking conflicts when both Store and TaskCollector
		// write to the same metrics.db file concurrently.
		tc, err := metrics.NewTaskCollectorWithDB(metricsStore.DB(), logger.With("component", "task-collector"))
		if err != nil {
			logger.Warn("Failed to create task collector with shared DB, falling back to path-based", "error", err)
			// Fall back to opening a separate connection (less safe, but keeps the feature working).
			metricsDBPath := filepath.Join(cfg.StateDir, "metrics.db")
			tc, err = metrics.NewTaskCollector(metricsDBPath, logger.With("component", "task-collector"))
			if err != nil {
				logger.Warn("Failed to create task collector", "error", err)
			}
		}
		if tc != nil {
			taskColl = tc
			components.AgentLoop.SetTaskCollector(taskColl)
			logger.Info("Task collector wired into agent loop")
		}
		// Per-section prompt telemetry (issue #193): rides the same
		// Record(name, value, tags) sink as the metrics store.
		components.AgentLoop.SetPromptSectionRecorder(metricsStore)
		respAnalyzer := metrics.NewResponseAnalyzer()
		components.AgentLoop.SetResponseAnalyzer(respAnalyzer)
		logger.Info("Response analyzer wired into agent loop")

		// Wire retry metrics (shared between AgentLoop and Executor).
		retryMetrics := agent.NewRetryMetrics()
		components.AgentLoop.SetRetryMetrics(retryMetrics)
		logger.Info("Retry metrics wired into agent loop")
	}

	// acp-employees Phase 2: per-persona turn counter
	// (acp.persona.turns {agent, persona, outcome, source}, source =
	// chat|employee + employee_id on employee-driven turns — phase-3 D6
	// ctx stamp via agent.WithACPTurnSource). Ride the already
	// open metrics.db Store (Record(name, value, tags) — the same
	// counter shape as cache.hit/dispatch rows). Both executor homes
	// get it: the singleton loop's executor and the registry's (roster
	// loops + per-session clones share the registry instance's
	// executor, and clones inherit it via ConfigSnapshot). Typed-nil
	// guard: metricsStore == nil (store load failed) skips entirely.
	if metricsStore != nil && components != nil {
		if exec := components.AgentLoop.ACPExecutor(); exec != nil {
			exec.SetTurnMetricRecorder(metricsStore)
		}
		if exec := components.AgentRegistry.ACPExecutor(); exec != nil {
			exec.SetTurnMetricRecorder(metricsStore)
		}
	}

	// Wire agent state persister (Phase 5). When config enables persistence,
	// construct a SQLiteStatePersister sharing the metrics store's *sql.DB
	// handle to avoid SQLite file-locking conflicts. The persister creates
	// its own table (agent_states) so there is no schema collision.
	if fullCfg.Agent.StateTracking.Persist && components.AgentLoop != nil && metricsStore != nil {
		persister, perr := agent.NewSQLiteStatePersister(metricsStore.DB().DB)
		if perr != nil {
			// HI-2 matrix, #268: best-effort by design (agent-state
			// persistence rides the ALREADY-OPEN metrics.db handle, so the
			// failure mode is a schema/handle error, not a missing store)
			// — degrade, but LOUDLY: ERROR naming the table, and
			// DegradedPersistence so the status payload reports
			// "persistence":"degraded" instead of the old silent Warn.
			logger.Error("Failed to create agent state persister; booting DEGRADED with agent-state persistence disabled",
				"db", "metrics.db/agent_states",
				"error", perr,
				"hint", "fix the metrics.db handle/schema to restore agent-state persistence; disabled while degraded",
			)
			components.DegradedPersistence = true
			if components.StatusHandler != nil {
				components.StatusHandler.degradedPersistence = true
			}
		} else {
			components.AgentLoop.SetStatePersister(persister)
			logger.Info("Agent state persister wired",
				"db", "metrics.db/agent_states")
		}
	}

	// Apply the hierarchical budget only when the single global switch
	// (llm.budget.enabled) is on AND a positive total is configured; budgets
	// are opt-in, so a default install has no token budget to trip over. When
	// off, the AgentLoop keeps a nil budgetHierarchy (every reader nil-checks).
	if components.AgentLoop != nil && agentBudgetEnabled(fullCfg) {
		opts := agent.BudgetHierarchyOptions{
			ReservedRatio:     fullCfg.Agent.Budget.ReservedRatio,
			TaskWarningRatio:  fullCfg.Agent.Budget.WarningThresholds.Task,
			PhaseWarningRatio: fullCfg.Agent.Budget.WarningThresholds.Phase,
			TurnWarningRatio:  fullCfg.Agent.Budget.WarningThresholds.Turn,
			CarryoverEnabled:  fullCfg.Agent.Budget.Phases.Carryover,
			BorrowingEnabled:  fullCfg.Agent.Budget.Phases.Borrowing,
		}
		components.AgentLoop.SetBudgetConfig(fullCfg.Agent.Budget.Total, opts)
		logger.Info("Agent budget config applied",
			"total", fullCfg.Agent.Budget.Total,
			"reserved_ratio", fullCfg.Agent.Budget.ReservedRatio)
	} else if components.AgentLoop != nil {
		logger.Info("Agent budget disabled",
			"global_enabled", fullCfg.LLM.Budget.Enabled,
			"total", fullCfg.Agent.Budget.Total)
	}

	// Apply parallel tool execution config if enabled.
	if components.AgentLoop != nil && fullCfg.Agent.ParallelToolExec.Enabled {
		profiles := make(map[string]int, 4)
		for name, p := range fullCfg.Agent.ParallelToolExec.Profiles {
			profiles[name] = p.Parallelism
		}
		components.AgentLoop.SetParallelismConfig(fullCfg.Agent.ParallelToolExec.BaseParallelism, profiles)
		logger.Info("Agent parallelism config applied",
			"base_parallelism", fullCfg.Agent.ParallelToolExec.BaseParallelism,
			"profiles", len(profiles))
	}

	// Apply retry config: install override so LLMBackoffConfig() and
	// DefaultBackoffConfig() honor config.Agent.Retry.Backoff when enabled.
	// Per-operation presets (Tool, HTTPHook, Aggressive, Conservative) are
	// intentionally left untouched — only the LLM/default paths consume the
	// global override.
	if fullCfg.Agent.Retry.Enabled {
		rb := fullCfg.Agent.Retry.Backoff
		override := agent.BackoffConfig{}
		if rb.BaseDelay > 0 {
			override.BaseDelay = rb.BaseDelay
		}
		if rb.MaxDelay > 0 {
			override.MaxDelay = rb.MaxDelay
		}
		if rb.Multiplier > 0 {
			override.Multiplier = rb.Multiplier
		}
		if rb.Jitter > 0 {
			override.Jitter = rb.Jitter
		}
		if rb.Budget > 0 {
			override.MaxAttempts = rb.Budget
		} else if fullCfg.Agent.Retry.DefaultBudget > 0 {
			override.MaxAttempts = fullCfg.Agent.Retry.DefaultBudget
		}
		agent.SetDefaultBackoffOverride(override)
		logger.Info("Agent retry config applied",
			"base_delay", override.BaseDelay,
			"max_delay", override.MaxDelay,
			"multiplier", override.Multiplier,
			"jitter", override.Jitter,
			"max_attempts", override.MaxAttempts)

		// Apply per-operation backoff overrides.
		for key, poc := range fullCfg.Agent.Retry.PerOperation {
			pocOverride := agent.BackoffConfig{}
			if poc.BaseDelay > 0 {
				pocOverride.BaseDelay = poc.BaseDelay
			}
			if poc.MaxDelay > 0 {
				pocOverride.MaxDelay = poc.MaxDelay
			}
			if poc.Multiplier > 0 {
				pocOverride.Multiplier = poc.Multiplier
			}
			if poc.Jitter > 0 {
				pocOverride.Jitter = poc.Jitter
			}
			if poc.Budget > 0 {
				pocOverride.MaxAttempts = poc.Budget
			}
			agent.SetPerOperationBackoffOverride(key, pocOverride)
			logger.Info("Agent per-operation backoff applied",
				"operation", key,
				"base_delay", pocOverride.BaseDelay,
				"max_attempts", pocOverride.MaxAttempts)
		}
	}

	// Create metrics collector with getter functions for actual values
	var coll *metrics.Collector
	if metricsStore != nil && components != nil {
		coll = metrics.NewCollector(metricsStore, msgBus, &metrics.CollectorConfig{
			GetQueueDepth: func() int {
				if components.Queue == nil {
					return 0
				}
				ctx := context.Background()
				stats, err := components.Queue.Stats(ctx)
				if err != nil || stats.ByState == nil {
					return 0
				}
				return stats.ByState[queue.StatePending] + stats.ByState[queue.StateClaimed]
			},
			GetActiveAgents: func() int {
				if components.WorkerPool == nil {
					return 0
				}
				stats := components.WorkerPool.GetStats()
				return stats.BusyWorkers
			},
		})
	} else if metricsStore != nil {
		// metricsStore exists but components is nil - create collector without getters
		coll = metrics.NewCollector(metricsStore, msgBus, nil)
	}

	// Wire typed event listeners for rich metrics (token tracking, turn timing, etc.)
	if coll != nil && components != nil && components.AgentEventEmitter != nil {
		coll.RegisterEventListeners(agentEventAdapter{components.AgentEventEmitter})
		logger.Info("Metrics collector wired to agent event emitter")

		// OTLP export feed (metrics.otlp): the same events the collector
		// persists locally also feed the exporter so agent metrics leave
		// the host. Nil exporter (feature disabled, the default) is a
		// no-op — zero behavior change when off.
		coll.RegisterOTLPExporter(components.OTLPExporter, agentEventAdapter{components.AgentEventEmitter})
	}

	// --- Plan system initialization ---

	// Create plan store (SQLite-backed)
	var planStoreInst *plan.SQLiteStore
	var planStoreIF plan.PlanStore
	var planManagerInst *plan.PlanManager
	var planHandlerInst *plan.PlanHandler

	planStoreInst, err = plan.NewSQLiteStore(filepath.Join(cfg.StateDir, "plans.db"), logger)
	if err != nil {
		logger.Warn("Failed to create plan store, plan system disabled", "error", err)
	} else {
		planStoreIF = planStoreInst

		// IC2 plan join (tasks-visualization-fidelity leaf 01): wire the
		// one-batched-lookup plan lister onto task.Handler so
		// task.list_extended resolves plan_id/plan_name via goal_id without
		// the task package importing internal/plan. Uses the store directly
		// (limit 1000, unfiltered) so the lookup sees every plan row.
		if components != nil && components.TaskHandler != nil {
			components.TaskHandler.SetPlanLister(func(ctx context.Context) ([]task.PlanSummary, error) {
				plans, lerr := planStoreInst.ListPlans(ctx, "", 1000)
				if lerr != nil {
					return nil, fmt.Errorf("task.list_extended plan join: %w", lerr)
				}
				out := make([]task.PlanSummary, 0, len(plans))
				for _, p := range plans {
					if p == nil {
						continue
					}
					out = append(out, task.PlanSummary{ID: p.ID, GoalID: p.GoalID, Title: p.Title})
				}
				return out, nil
			})
		}

		// Create TaskCreator adapter wrapping task.Registry
		var taskCreator plan.TaskCreator
		if components != nil && components.TaskRegistry != nil {
			taskCreator = newTaskCreatorAdapter(components.TaskRegistry)
		}

		// Create PlanManager
		planManagerInst = plan.NewPlanManager(planStoreIF, msgBus, fullCfg.Plans, taskCreator, logger)

		// Wire PlanManager into components for RalphLoop access
		if components != nil {
			components.PlanManager = planManagerInst
		}

		// Create PlanHandler (subscribes to task events for progress tracking)
		planHandlerInst = plan.NewPlanHandler(planManagerInst, msgBus, logger)

		logger.Info("Plan system initialized",
			"mode", fullCfg.Plans.Mode,
			"task_creator_available", taskCreator != nil,
		)

		// Restore plan-task mappings for executing plans that survived restart.
		if err := planManagerInst.RestoreMappings(context.Background()); err != nil {
			logger.Warn("failed to restore plan-task mappings", "error", err)
		}

		// Recover stranded synthesis (bughunt M10) is now PERIODIC: the
		// startup-only pass here was replaced by StartSynthesisReclaimer in
		// Daemon.Run (plan-remediation C-P2, audit M-8/M-9 — mid-run
		// abandonment plus the reclaim-to-approved re-drive). Do not
		// re-add a boot-time RecoverStrandedSynthesis call; the reclaimer's
		// immediate first pass covers startup.
	}

	// Construct the skill evolver + scheduler here (NOT inside NewComponents'
	// initializeSkills): it requires the usage tracker, writer, and
	// PlanManager, which only exist after the blocks above. See
	// components_wiki.go initializeSkillEvolver for the ordering-bug history.
	if components != nil {
		components.initializeSkillEvolver(fullCfg, logger)

		// Approval actuator (leaf 03): approved evolver plans dispatch to
		// the evolver's ApplyApprovedPlan. Fires only on the plan.approved
		// event — auto_apply stays false; the human gate is untouched.
		if _, err := components.wireEvolverApprovalBridge(); err != nil {
			logger.Warn("Failed to wire evolver approval bridge", "error", err)
		}

		// n8n promotion subsystem (leaf 09): client + probe, preview
		// sweeper, drift loop, breaker-recovery auto-retry. Opt-in:
		// [n8n].enabled=false (default) constructs nothing. Same ordering
		// note as initializeSkillEvolver — the sweeper lists plans
		// through the plan managers, which exist by now.
		components.initializeN8nPromotion(fullCfg, logger)
	}

	// Register skills handlers (direct RPC closures — there is no bus path
	// for skills; the former dead bus-subscriber handler was removed).
	// AFTER initializeSkillEvolver: the skills.evolve closure captures
	// components.SkillEvolver, which exists only once the evolver is
	// constructed above (registration order bug: skills.evolve always
	// answered "skill evolver not configured"; found by the
	// continuity-regressions e2e suite, 2026-09-28).
	if rpcServer != nil && fullCfg.Skills.Enabled && components != nil && components.SkillRegistry != nil {
		rpc.RegisterSkillsHandlers(rpcServer, components.SkillRegistry, components.SkillExecutor, components.SkillUsageTracker, components.SkillWriter, components.SkillVersioner, components.SkillEvolver)
		logger.Info("Skills RPC handlers registered",
			"skill_count", components.SkillRegistry.Count(),
			"executor_available", components.SkillExecutor != nil,
			"evolver_available", components.SkillEvolver != nil,
		)
	}

	// Register plan RPC handlers (direct Go handlers override bus proxy)
	if rpcServer != nil && planManagerInst != nil {
		planRPCHandler := rpc.NewPlanHandler(planManagerInst, planStoreIF)
		// Evolver sink visibility (plan-sink leaf 01/03): evolver plans
		// live in the dedicated sink store; without this the CLI/RPC plan
		// surfaces cannot list or approve them.
		if components != nil && components.EvolverPlanManager != nil {
			planRPCHandler.SetEvolverSink(components.EvolverPlanManager, components.EvolverPlanStore)
		}
		planRPCHandler.RegisterPlanMethods(rpcServer)
		logger.Info("Plan RPC handlers registered")
	}

	// Effects RPC handlers (effects tree leaf 03): direct
	// RegisterHandler closures over the ledger — never a bus proxy.
	// When the ledger failed to open, register nothing: the CLI then
	// gets "method not found" and prints an effects-ledger-unavailable
	// hint.
	if rpcServer != nil && components != nil && components.EffectsLedger != nil {
		effectsRPCHandler := rpc.NewEffectsRPCHandler(components.EffectsLedger)
		effectsRPCHandler.RegisterEffectsMethods(rpcServer)
		logger.Info("Effects RPC handlers registered")
	}

	// Effects startup reconcile (effects tree leaf 02): re-drive effects
	// left claimed/receipted by a previous crash before any new work runs.
	// Synchronous with a 30s bound; best-effort — errors are logged inside
	// the reconciler, never fatal.
	if components != nil && components.EffectsReconciler != nil {
		rctx, rcancel := context.WithTimeout(context.Background(), effectsStartupTimeout)
		runEffectsStartupReconcile(rctx, components.EffectsReconciler, logger.With("component", "effects-reconciler"))
		rcancel()

		// Parked-turn resume hook: every resumed turn re-drives pending
		// effects (best-effort, 15s-bounded inside the agent hook).
		if components.ChatHandler != nil {
			components.ChatHandler.SetEffectsResumeHook(
				effectsResumeHook(components.EffectsReconciler, logger.With("component", "effects-reconciler")))
		}
	}

	// Create service registry with dependencies
	uploadCfg := fullCfg.Daemon.Uploads
	uploadDataDir := filepath.Join(cfg.StateDir, "uploads")
	if fullCfg.Daemon.DataDir != "" {
		uploadDataDir = filepath.Join(fullCfg.Daemon.DataDir, "uploads")
	}
	// Respect the operator's `uploads.enabled = false` toggle — when disabled,
	// leave UploadsDir empty so services.NewRegistry skips UploadService creation.
	if !uploadCfg.Enabled {
		uploadDataDir = ""
		logger.Info("Upload service disabled by config (uploads.enabled=false)")
	}
	svcRegistry, err := services.NewRegistry(services.Config{
		Bus:                 msgBus,
		AgentRegistry:       nilSafeAgentRegistry(components),
		Queue:               nilSafeQueue(components),
		MemoryManager:       nilSafeMemoryManager(components),
		TaskRegistry:        nilSafeTaskRegistry(components),
		SessionStore:        nilSafeSessionStore(components),
		WorkerPool:          nilSafeWorkerPool(components),
		SkillRegistry:       nilSafeSkillRegistry(components),
		SkillExecutor:       nilSafeSkillExecutor(components),
		TemplateRegistry:    nilSafeTemplateRegistry(components),
		SelfImprove:         nilSafeSelfImprove(components),
		TokenCache:          nilSafeTokenCache(components),
		SecurityChecker:     nilSafeSecurityChecker(components),
		Scheduler:           nilSafeScheduler(components),
		CalendarClient:      nilSafeCalendarClient(components),
		RuntimeManager:      nilSafeRuntimeManager(components),
		WorkingDir:          cfg.WorkingDir,
		DaemonController:    daemonControl,
		PidFile:             cfg.PIDFile,
		StateDir:            cfg.StateDir,
		ProjectManager:      nilSafeProjectManager(components),
		PlanManager:         planManagerInst,
		PlanStore:           planStoreIF,
		FallbackPlanManager: nilSafeEvolverPlanManager(components),
		FallbackPlanStore:   nilSafeEvolverPlanStore(components),
		ChatTimeout:         fullCfg.ChatTimeout(),
		UploadsDir:          uploadDataDir,
		UploadsMaxMB:        uploadCfg.MaxSizeMB,
		UploadsTypes:        uploadCfg.AllowedTypes,
		EmployeeManager:     nilSafeEmployeeManagerAdapter(components),
		PromptDirs:          resolvePromptDirs(components),
		SearchArchives:      fullCfg.Session.Aging.SearchArchives,
	}, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create service registry: %w", err)
	}

	// NOTE: SecurityService.SetAuditDB and its Audit query were removed as
	// dead code (deadcode wave-1): no RPC/HTTP handler ever exposed the
	// audit-log query path. The security orchestrator keeps its own DB.

	// Wire the same security orchestrator the agent-path shell tool gets
	// (components.go registerTools) into the TerminalService shell.
	// NOTE (agent-groups leaf 01 T3): the per-tool fence checker wiring
	// was REMOVED — fence enforcement moved into the central FenceStage
	// inside security.PermissionChecker.CheckPermissionForAgent. The
	// terminal RPC path runs against a session-scoped PermissionChecker
	// like the agent path, so it is fenced centrally like the agent path
	// (the former asymmetry this wiring papered over is gone).
	if svcRegistry.Terminal != nil {
		if components.SecurityOrchestrator != nil {
			svcRegistry.Terminal.SetSecurityOrchestrator(components.SecurityOrchestrator)
		}
	}

	// Wire upload store into agent loop for vision pre-flight image resolution.
	// The UploadService satisfies llm.UploadStore via its Load method.
	if svcRegistry.Upload != nil && components.AgentLoop != nil {
		components.AgentLoop.SetUploadStore(svcRegistry.Upload)
		logger.Info("Upload service wired to agent loop for vision pre-flight")
	}

	// Prompt project tier follows the daemon's active project at runtime:
	// project.set (published by the RPC handler after a project is marked
	// active) re-resolves <active project>/.meept/prompts without a restart.
	// The user/system/bundled tiers stay fixed at construction. See
	// internal/daemon/prompt_dirs.go.
	if svcRegistry.Prompt != nil {
		wireProjectPromptTier(msgBus, svcRegistry.Prompt,
			func() string { return resolveProjectPromptDir(components) },
			logger.With("component", "prompt-project-tier"))
	}

	// Eval handler: one instance whose DiskStore backs both the eval.* RPC
	// handlers (below) and the HTTP /api/v1/eval/* routes (HTTP wiring).
	// Home dir is resolved here and injected; eval never calls
	// os.Getwd/os.UserHomeDir itself.
	evalHandler := http.NewEvalHandler(evalStoreDir(evalHomeDir()), logger)

	// Leaf 15 metrics: subscribe the eval handler to the in-process metrics
	// store so daemon-only runs (not just TUI sessions) record pass^k and
	// oracle counters. Gated on [eval] enabled to keep default behavior
	// byte-identical.
	if metricsStore != nil && evalHandler != nil && fullCfg.Eval.Enabled {
		evalHandler.SetMetricsObserver(eval.NewMetricsObserver(metricsStore.Record))
		logger.Info("eval metrics observer wired")
	}

	// Register daemon and model RPC handlers (after service registry is created)
	if rpcServer != nil {
		if svcRegistry.Daemon != nil {
			daemonHandler := NewDaemonRPCHandler(svcRegistry.Daemon)
			daemonHandler.SetRuntimeService(svcRegistry.Runtime)
			daemonHandler.RegisterDaemonMethods(rpcServer)
			logger.Info("Daemon RPC handlers registered")
		}

		// Register health/shutdown lifecycle handlers
		// (loop-economics/06-doctor-lifecycle). daemon.shutdown schedules a
		// graceful stop via self-SIGTERM handled by Run(); drain_timeout_s is
		// honored through the drain-override hook set on the daemon below.
		var drainRequest atomic.Int64 // nanoseconds; 0 = use default
		RegisterHealthMethods(rpcServer, HealthRPCDeps{
			SocketPath: cfg.SocketPath,
			PIDFile:    cfg.PIDFile,
			StateDir:   cfg.StateDir,
			DBPaths:    healthDBPaths(cfg.StateDir, components),
			ConfigPath: defaultConfigFilePath(),
			StartTime:  time.Now(),
		}, func(drain time.Duration) {
			drainRequest.Store(int64(drain))
			p, err := os.FindProcess(os.Getpid())
			if err == nil {
				_ = p.Signal(syscall.SIGTERM)
			}
		})
		logger.Info("Health RPC handlers registered")
		if svcRegistry.Model != nil {
			modelHandler := NewModelRPCHandler(svcRegistry.Model)
			modelHandler.RegisterModelMethods(rpcServer)
			logger.Info("Model RPC handlers registered")
		}

		// Runtime management handlers
		if svcRegistry.Runtime != nil {
			runtimeHandler := NewRuntimeRPCHandler(svcRegistry.Runtime)
			runtimeHandler.RegisterRuntimeMethods(rpcServer)
			logger.Info("Runtime RPC handlers registered")
		}

		// Search handlers (semantic + keyword)
		if svcRegistry.Search != nil {
			registerSearchRPCHandlers(rpcServer, svcRegistry.Search)
			logger.Info("Search RPC handlers registered")
		}

		// Session aging rollover RPC (session-fidelity C-H3): nil-safe, the
		// handler reports "not configured" when the archive manager is absent.
		registerSessionRolloverRPC(rpcServer, components, logger)

		// Upload handlers (image / file uploads for multimodal chat)
		if svcRegistry.Upload != nil {
			uploadHandler := NewUploadRPCHandler(svcRegistry.Upload)
			uploadHandler.RegisterUploadMethods(rpcServer)
			logger.Info("Upload RPC handlers registered")
		}

		// Session designation RPC handlers (queries + acknowledge + reset)
		if svcRegistry.Session != nil {
			registerSessionRPCHandlers(rpcServer, svcRegistry.Session, components.ChatHandler)
			logger.Info("Session designation RPC handlers registered")
		}

		// Epistemic memory RPC handlers
		if memMgr := nilSafeMemoryManager(components); memMgr != nil && memMgr.IsInitialized() {
			// Leaf T03-L1: wire the auditlog-backed verdict auditor before
			// the RPC surface goes live, so every verdict is chain-audited
			// (durable-then-ack). Failure is non-fatal (auditing disabled).
			wireVerdictAuditor(memMgr, memMgr.DataDir(), logger)
			// Calibration logger: every promote/reject verdict appends one
			// line to <memory data dir>/claim_verdicts.jsonl (confidence-
			// calibration dataset). Nil-safe; never blocks a verdict.
			memMgr.SetCalibrationLogger(memory.NewCalibrationLogger(memMgr.DataDir(), logger))
			epistemicHandler := rpc.NewEpistemicHandler(memMgr)
			epistemicHandler.RegisterEpistemicHandlers(rpcServer)
			logger.Info("Epistemic memory RPC handlers registered")
		}

		// Memory RPC handlers (vector search + export). These override the
		// dead bus proxies for the same methods — see memory_rpc.go.
		if svcRegistry.Memory != nil {
			registerMemoryRPCHandlers(rpcServer, svcRegistry.Memory, fullCfg.MultiUser.Enabled)
			logger.Info("Memory RPC handlers registered")
		}

		// ShardManager hybrid search RPC (memory.search.hybrid). Only
		// registered when memory.vector_hybrid.enabled wired the searcher
		// in components; otherwise calls fail with "method not found"
		// rather than pretending the feature exists. The C2 scope
		// predicate + limit clamp live in the wiring (bughunt D11/C35).
		if components.VectorHybrid != nil {
			registerVectorHybridRPCHandler(rpcServer, components.VectorHybrid, fullCfg.Memory.VectorHybrid.Limit)
			logger.Info("Vector hybrid search RPC handler registered")
		}

		// Eval RPC handlers (eval.run/show/list). Direct registration on
		// the shared evalHandler's DiskStore, so CLI-over-daemon and HTTP
		// clients see the same run records.
		registerEvalRPCHandlers(rpcServer, evalHandler)
		logger.Info("Eval RPC handlers registered")

		// User instruction RPC handlers (instruction.list/add/delete/preview).
		// The CLI instructions commands (cmd/meept/instructions.go) call these
		// methods directly; previously nothing registered them and every call
		// failed with -32601 method-not-found. The handlers call the store/
		// parser/verifier directly. NOTE: the rpc.InstructionHandler's bus
		// Start() is deliberately NOT invoked — agent.InstructionHandler
		// (instruction_wiring.go, started in Components.Start) already owns
		// the instruction.* bus subscriptions, and a second subscriber would
		// double-consume bus requests.
		if components.InstructionStore != nil {
			instrRPCHandler := rpc.NewInstructionHandler(
				components.InstructionStore,
				components.InstructionParser,
				components.InstructionVerifier,
				nil, // bus not needed for direct RPC handlers
				logger.With("component", "instruction-rpc"),
			)
			instrRPCHandler.RegisterInstructionMethods(rpcServer)
			logger.Info("Instruction RPC handlers registered")
		}

		// Reasoning RPC handlers (reasoning.list_tiers/get/set, budgets,
		// model defaults, session overrides, list_agents). The HTTP routes
		// /api/v1/reasoning/* (api_handlers.go) proxy to these methods over
		// RPC, and the macOS menubar ReasoningConfigView consumes those
		// routes — previously the methods were never registered, so the
		// menubar's reasoning settings panel always failed. The handler is
		// nil-safe per method: missing backing stores degrade to errors.
		// RG-8/R2-2: SetGroupsHandler wires the GroupsHandler twin sharing
		// fullCfg + the same meept.json5 path so reasoning budget saves
		// marshal + persist under the groups handler's mu -> cfgSaveMu
		// ordering instead of an unordered saveConfigAtomic write.
		reasoningHandler = rpc.NewReasoningHandler(
			components.AgentRegistry,
			fullCfg,
			defaultConfigFilePath(),
			components.ModelsConfig,
			components.ModelsConfigPath,
		)
		reasoningHandler.SetGroupsHandler(groupsHandlerForReasoning)
		reasoningHandler.RegisterReasoningMethods(rpcServer)
		logger.Info("Reasoning RPC handlers registered")

		// Notification (DND) RPC handlers — runtime control of daemon-side
		// notification suppression.
		if components.NotificationEmitter != nil {
			notifsHandler := rpc.NewNotificationsHandler(components.NotificationEmitter)
			notifsHandler.RegisterNotificationsHandlers(rpcServer)
			logger.Info("Notifications RPC handlers registered")
		}

		// Project management handlers
		if components.ProjectManager != nil {
			projectHandler := rpc.NewProjectHandler(components.ProjectManager, nilSafeSessionStore(components))
			if components.ArtifactManager != nil {
				projectHandler.SetArtifactInvalidator(components.ArtifactManager)
			}
			projectHandler.SetMessageBus(msgBus)
			projectHandler.RegisterProjectMethods(rpcServer)
			logger.Info("Project RPC handlers registered")
		}

		// Change review handlers (changes.*): the TUI's pending-changes
		// modal and journal view call these over the socket; they share the
		// same accept path (ResolveTool.AcceptChange) and journal as the
		// HTTP /api/v1 surface (containment leaf 07).
		if components.PendingChanges != nil {
			var resolveTool *builtin.ResolveTool
			if components.ToolRegistry != nil {
				if tool := components.ToolRegistry.Get("resolve"); tool != nil {
					if rt, ok := tool.(*builtin.ResolveTool); ok {
						resolveTool = rt
					}
				}
			}
			registerChangesRPCHandlers(rpcServer, components.PendingChanges, resolveTool, components.ChangeJournal)
			logger.Info("Change review RPC handlers registered", "journal_enabled", components.ChangeJournal != nil)
		}

		// Employee (AI Employee) management handlers.
		//
		// Per spec line 529 ("Existing bot.* methods removed — hard
		// cutover"), the legacy bot.* RPC namespace is replaced by
		// agents.*. The underlying bot.Manager is still used as the
		// execution/storage layer; only the RPC surface changes.
		if components.EmployeeManager != nil {
			agentRPCHandler := employeepkg.NewRPCHandler(components.EmployeeManager)
			// Goal outcome write-back (github-intake-factory leaf 05):
			// agents.goals.assess reports through the intake WriteBack so
			// a verdict reaches the source ticket as an effects-wrapped
			// comment (healthy also adds the done label). The write-back
			// is READ THROUGH components.IntakeWriteBack at call time —
			// wireIntakePoller runs later in Components.Start, so a
			// registration-time check would capture nil forever. Goals
			// without an intake TriggerRef are skipped — the write-back
			// is keyed on intake:<repo>#<ticket> and cannot address
			// anything else. A nil write-back (intake disabled / no
			// effects ledger) degrades to row-only assessment.
			componentsRef := components
			agentRPCHandler.SetGoalOutcomeReporter(func(ctx context.Context, goal *employeepkg.Goal) error {
				wb := componentsRef.IntakeWriteBack
				if wb == nil || goal == nil || !strings.HasPrefix(goal.TriggerRef, intakepkg.TriggerRefPrefix) {
					return nil
				}
				ref := strings.TrimPrefix(goal.TriggerRef, intakepkg.TriggerRefPrefix)
				idx := strings.LastIndex(ref, "#")
				if idx <= 0 || idx == len(ref)-1 {
					return fmt.Errorf("intake writeback: malformed trigger_ref %q", goal.TriggerRef)
				}
				ticket := intakepkg.Ticket{
					ID:        ref[idx+1:],
					Repo:      ref[:idx],
					Title:     goal.Title,
					UpdatedAt: time.Now().UTC(),
				}
				_, _, err := wb.Report(ctx, ticket, intakepkg.Outcome{
					GoalID: goal.ID,
					State:  goal.Health.String(),
					Detail: goal.Title,
				})
				return err
			})
			// Session goal binding (goal-completion leaf 03 Task 3):
			// agents.goals.bind_session persists via the session store's
			// SetGoalID (C6 branch 1). session.Store satisfies the
			// employee.SessionGoalBinder seam structurally.
			if components.SessionStore != nil {
				agentRPCHandler.SetSessionGoalBinder(components.SessionStore)
				// Session employee binding (goal-completion follow-up
				// #5): agents.employees.bind_session persists via the
				// session store's SetEmployeeID; the goal-anchor
				// adapter reads the same column for per-session
				// employee attribution.
				agentRPCHandler.SetSessionEmployeeBinder(components.SessionStore)
			}
			agentHandlers := agentRPCHandler.Handlers()
			for method, handler := range agentHandlers {
				rpcServer.RegisterHandler(method, handler)
			}
			// Round driver (dsh-convergence C4c): expose the autonomous
			// continuation driver that advances a goal's round at quiescence
			// and auto-blocks at the round cap. Nil-safe: an unwired driver
			// leaves the method unregistered (clients get an unknown-method
			// RPC error), never a nil-deref.
			if driver := components.GoalRoundDriver; driver != nil {
				rpcServer.RegisterHandler("agents.goals.round.advance",
					func(ctx context.Context, raw json.RawMessage) (any, error) {
						var req struct {
							EmployeeID string `json:"employee_id"`
						}
						if len(raw) > 0 {
							if err := json.Unmarshal(raw, &req); err != nil {
								return nil, fmt.Errorf("round advance: %w", err)
							}
						}
						if req.EmployeeID == "" {
							return nil, fmt.Errorf("round advance: employee_id is required")
						}
						outcome, err := driver.OnRoundSettled(ctx, req.EmployeeID)
						if err != nil {
							return nil, err
						}
						detail := map[string]any{"outcome": string(outcome)}
						// Surface the current round state for observability.
						if goals, gerr := components.EmployeeManager.ListGoals(ctx, req.EmployeeID); gerr == nil && len(goals) > 0 {
							detail["rounds_started"] = goals[0].RoundsStarted
							detail["max_rounds"] = goals[0].RoundsCap()
							detail["goal_id"] = goals[0].ID
							detail["blocked_reason"] = goals[0].BlockedReason
						}
						return detail, nil
					})
			}
			logger.Info("employee (agents.*) RPC handlers registered",
				"methods", len(agentHandlers))
		} else {
			logger.Warn("employee manager not configured; agents.* RPC methods unavailable")
		}
	}

	// Activity + drift RPC surface (activity.* / agents.review). Wires
	// the aggregator + ring over existing component handles and registers
	// the five closures; every handle is nil-guarded (a missing store
	// degrades its method to a clean RPC error). No-op when the RPC
	// server is absent.
	wireActivityComponents(components, msgBus, rpcServer, logger)

	// intake.status RPC (issue #109 TUI/GUI parity): registers the
	// handler shipped in 9a19d0be with the daemon as its config/poller
	// snapshot source. Pure wiring of the existing nil-safe handler —
	// a daemon without [intake] answers the disabled envelope.
	registerIntakeStatusRPC(components, rpcServer, logger)

	// n8n.status / n8n.retry / n8n.retry_all / n8n.abandon / n8n.revoke
	// RPC (leaf 09): registers over the promotion component handles, all
	// nil-safe — a daemon without [n8n] answers n8n.status with the
	// not-configured envelope (intake.status posture), never "method not
	// found".
	registerN8nPromotionRPC(components, rpcServer, logger)

	// goal.graph RPC (mission-control-foundation leaf 05, contract C3
	// join): registered over the live plan/task/metrics handles + a
	// closure onto the employee goal store (rpc cannot import employee —
	// cycle rule). Nil handles degrade sections to empty, never boot.
	registerGoalGraphRPC(components, rpcServer, planStoreInst, metricsStore, logger)

	// project.missions RPC (overwatch-tab leaf 01, contract OW-C1 join):
	// the project-scoped missions index over the same goal/plan/task/
	// metrics handles goal.graph uses. registerGoalGraphRPC pattern —
	// nil-safe; unwired stores degrade sections, never boot.
	registerProjectMissionsRPC(components, rpcServer, planStoreInst, metricsStore, logger)

	// attention.list RPC (overwatch-tab leaf 02, contract OW-C2 feed):
	// the operator-question feed over the same task/plan handles plus
	// the gate park store and the live budget snapshot. Same nil-safe
	// registration pattern.
	registerAttentionRPC(components, rpcServer, planStoreInst, logger)

	// tool_calls.confirm RPC (#304 mid-turn HITL confirm): the operator
	// answer surface for parked NeedsConfirm tool calls. Arms the
	// confirm sink on the template loop + loop manager (registered
	// beside registerAttentionRPC — the daemon's RPC wiring seam) and
	// is nil-safe: no template loop degrades to no sink + no RPC, never
	// a boot failure.
	wireConfirmSink(components, rpcServer, logger)

	// goal.pause / goal.resume / goal.cancel RPC (mission-control-
	// foundation leaf 04, contract C3 control half): the fenced control
	// handlers over the employee goal store. registerIntakeStatusRPC
	// pattern — nil-safe; an unwired goal store still answers with a
	// clean "not configured" RPC error, never method-not-found.
	registerGoalControlRPC(components, rpcServer, logger)

	// goal.reopen RPC (mission-control-foundation leaf 07, contract C4
	// task half): reopen a completed task under a goal -> executing,
	// spawn one revision step carrying the reviewer reason, audited via
	// the leaf-06 task-level transition row. Same nil-safe posture.
	registerGoalReopenRPC(components, rpcServer, logger)

	// agents.roster RPC (tui-gui-consistency-fixes 01-backend/01+02):
	// register the unified agent/bot/employee roster over live daemon
	// sources. The closure-based seam keeps the domain types out of
	// internal/rpc (no import cycle); nil handles degrade to empty rows.
	registerRosterRPC(components, rpcServer, logger)

	// Kanban live wiring (plans/kanban-board 07/01-daemon-wiring): the
	// full stack — store, manager, human lane with the real C10
	// LeaseAuthority, rule bootstrap, projector over the five
	// kanban.event.*.state topics, reconciler with the real fetchers,
	// C4 RPC, tool provider, pairing — constructed ONLY when
	// [kanban].enabled (DEFAULT TRUE — opt out with false: wireKanbanServices
	// touches nothing and the boot stays byte-identical to the pre-kanban
	// shape). Registration pattern
	// mirrors the intake lane; failures degrade (Warn), never fail boot.
	kanbanSvc, kanbanWireErr := wireKanbanServices(components, planStoreIF, msgBus, logger)
	if kanbanWireErr != nil {
		logger.Warn("kanban subsystem degraded: board surfaces offline this run", "error", kanbanWireErr)
	}
	if kanbanSvc != nil {
		registerKanbanRPC(kanbanSvc, rpcServer, logger)
		registerKanbanTools(fullCfg, components.ToolRegistry, kanbanSvc, logger)
	}

	// delegate.status RPC (DSH-9d, audit item 5 operator half): a
	// read-only report of a session's/agent's delegated children over
	// the live C1 DelegateManager. Always registers (unwired registry =
	// the handler's empty-report envelope, never "method not found").
	registerDelegateStatusRPC(components, rpcServer, logger)

	// voice.local.* RPC (local-leg leaf 08): opens local voice calls,
	// ends them, and snapshots both legs' live calls. Always registers
	// (nil voice wiring / disabled local leg = the named disabled-leg
	// refusal, never "method not found").
	registerVoiceLocalRPC(components, rpcServer, logger)
	// voice.dial RPC (issue #208): the externally reachable outbound
	// phone-dial surface, wired to the SAME VoiceWiring dial seam the
	// voice_call tool uses (gate order untouched). Always registers
	// (nil voice wiring = the named disabled refusal, never "method
	// not found").
	registerVoiceDialRPC(components, rpcServer, logger)
	registerVoiceLinkRPC(components, rpcServer, logger)

	// llm.route.shadow RPC (sovereign-router-parity leaf 04, Contract C6):
	// the read-only "which model would you pick, and what would it cost"
	// preview over the live resolver. Always registers (unwired resolver =
	// the disabled envelope, never "method not found"); ResolveShadow takes
	// r.mu.RLock and writes nothing.
	registerShadowRouteRPC(components, rpcServer, logger)

	// ledger.query / ledger.state (plan 20261109-employee-ledger, leaf
	// 02-surfaces/02; bughunt D6): the handler existed in internal/rpc
	// with the surface documented and present in the generated
	// rpc-handlers.json, but RegisterLedgerMethods had ZERO production
	// callers — clients always got "method not found". Register at this
	// same site, per the wiring note in internal/rpc/ledger.go: the
	// daemon adapts components.EmployeeLedger onto the narrow
	// LedgerReader seam. Always registers (nil store = the handler's
	// ErrLedgerDisabled envelope, never "method not found").
	registerLedgerRPC(components, rpcServer, logger)

	// Create HTTP server (if enabled)
	var httpSrv *http.Server
	if fullCfg.Transport.HTTP.Enabled {
		if configService != nil && daemonControl != nil {
			httpCfg := http.DefaultServerConfig()
			// Keep the server's own loopback default when the config resolves
			// to NO address: ListenAddr() returns "" when neither `addr` nor
			// `port` is set, and assigning "" would hand net.Listen a
			// wildcard/ephemeral address — the all-interfaces exposure
			// 84ce30f9 removed (audit 2026-09-12, F13).
			httpCfg.Addr = httpListenAddrFor(fullCfg.Transport.HTTP, httpCfg.Addr)
			httpCfg.RequireAuth = fullCfg.Transport.HTTP.RequireAuth
			httpCfg.APIKeys = fullCfg.Transport.HTTP.APIKeys
			httpCfg.TLSCertFile = fullCfg.Transport.HTTP.TLSCertFile
			httpCfg.TLSKeyFile = fullCfg.Transport.HTTP.TLSKeyFile
			httpCfg.RESTEnabled = fullCfg.Transport.HTTP.REST
			httpCfg.RateLimitPerMinute = fullCfg.Transport.HTTP.RateLimitRPM
			httpCfg.RateLimitBurst = fullCfg.Transport.HTTP.RateLimitBurst
			httpCfg.TrustXForwardedFor = fullCfg.Transport.HTTP.TrustXForwardedFor
			// Shared pairing allow-request predicate for BOTH pairing surfaces:
			// the legacy /api/v1/pair/* dev-key handshake (when armed) and the
			// /api/v1/setup/pair/* device pairing routes used by multi-user
			// (AuthStore != nil) installs. Default false keeps loopback-only.
			httpCfg.AllowRemotePairing = fullCfg.Transport.HTTP.AllowRemotePairing
			httpCfg.AllowRemoteConfig = fullCfg.Transport.HTTP.AllowRemoteConfig
			if fullCfg.Transport.HTTP.AllowRemoteConfig {
				// One startup warning naming the exposure; never logs the key or config content.
				logger.Warn("remote config enabled: GET/POST /api/v1/config/main and POST /api/v1/themes accept non-loopback clients that present a valid API key; GET /api/v1/config/main returns meept.json5 verbatim, including transport.api_keys and provider credentials; set transport.http.allow_remote_config=false to restore loopback-only access",
					"path", "/api/v1/config/main, /api/v1/themes",
					"addr", httpCfg.Addr,
					"allow_remote_config", true)
			}
			// Multi-user authentication (opt-in). Prefer the shared store
			// constructed in NewComponents (single instance shared with
			// cluster user pooling); fall back to opening one here only
			// when clustering is off. Disabled => AuthStore stays nil and
			// the legacy single-key path runs exactly as before.
			if fullCfg.MultiUser.Enabled {
				if components != nil && components.AuthUsersStore != nil {
					httpCfg.AuthStore = components.AuthUsersStore
					logger.Info(fmt.Sprintf("multi-user authentication enabled (%d users)", components.AuthUsersStore.UserCount()))
				} else if components == nil || components.UsersSync == nil {
					// Clustering disabled: no components-side store exists.
					usersFile := fullCfg.MultiUser.UsersFile
					if usersFile == "" {
						homeDir2, _ := os.UserHomeDir()
						usersFile = filepath.Join(homeDir2, ".meept", "users.json5")
					}
					if usersStore, uErr := auth.NewStore(usersFile); uErr != nil {
						// Hosted-portal finding (meept issue #242): a broken
						// users store used to log-and-continue here, silently
						// degrading to legacy single-key auth. With multiuser
						// explicitly enabled, silent auth downgrade is a
						// security posture change the operator never asked
						// for — fail the daemon startup instead.
						logger.Error("multi-user store failed to load; refusing to silently downgrade auth",
							"users_file", usersFile,
							"error", uErr)
						return nil, fmt.Errorf("multiuser.enabled is set but the users store failed to load (%s): %w", usersFile, uErr)
					} else if usersStore != nil {
						httpCfg.AuthStore = usersStore
						logger.Info(fmt.Sprintf("multi-user authentication enabled (%d users)", usersStore.UserCount()))
					}
				}
			}
			// Map TLS version string to Go constant
			switch fullCfg.Transport.HTTP.TLSMinVersion {
			case "tls1.3":
				httpCfg.TLSMinVersion = tls.VersionTLS13
			default:
				httpCfg.TLSMinVersion = tls.VersionTLS12
			}
			// Build functional options based on config
			var httpOpts []http.ServerOption

			// Setup-plane audit sink (setup-onboarding C5): setup mutations
			// emit sanitized records into the ONE shared audit-chain store
			// (components.ToolGateAudit, over tool_audit_chain.db). A nil
			// store leaves the sink unwired and auditSetup is a no-op.
			if components != nil && components.ToolGateAudit != nil {
				setupAuditStore := components.ToolGateAudit
				httpOpts = append(httpOpts, http.WithSetupAudit(func(ctx context.Context, rec auditlog.Record) {
					if err := setupAuditStore.EmitContext(ctx, rec); err != nil {
						logger.Warn("setup audit: chain emit failed", "type", rec.Type, "error", err)
					}
				}))
			}

			// WebSocket support (if enabled)
			if fullCfg.Transport.HTTP.WebSocket && msgBus != nil {
				wsPath := fullCfg.Transport.HTTP.WSPath
				if wsPath == "" {
					wsPath = "/ws"
				}
				httpOpts = append(httpOpts, http.WithWebSocket(msgBus, wsPath))
				logger.Info("WebSocket endpoint enabled", "path", wsPath)
			}

			// MCP over HTTP+SSE support (if enabled)
			if fullCfg.Transport.HTTP.MCP && svcRegistry != nil {
				mcpPath := fullCfg.Transport.HTTP.MCPPath
				if mcpPath == "" {
					mcpPath = "/mcp"
				}
				httpOpts = append(httpOpts, http.WithMCP(svcRegistry, mcpPath))
				logger.Info("MCP over HTTP+SSE enabled", "path", mcpPath)
			}

			// RPC call bridge: enables /api/v1/bus/call so HTTP clients can
			// dispatch any RPC method registered on the RPC server. Also used
			// by the agents.* HTTP handlers below.
			if rpcServer != nil {
				httpOpts = append(httpOpts, http.WithRPCCall(rpcServer.CallMethod))
				logger.Info("RPC call bridge enabled", "endpoint", "/api/v1/bus/call")
			}

			// models.json5 hot reload (issue #598): config-write HTTP handlers
			// (PUT /api/v1/config/models/structured, POST /api/v1/config/models)
			// call this after a successful write so live LLM consumers pick up
			// the change without a daemon restart. Same daemon seam SIGHUP uses.
			httpOpts = append(httpOpts, http.WithModelsReload(daemon.ReloadModelsConfig))

			// Async chat submit HTTP endpoint (leaf 04): POST
			// /api/v1/chat/submit shares the SAME handler (and the same
			// turn registry) as the chat.submit RPC method, so validation
			// and ack semantics cannot drift between surfaces. *rpc.
			// SubmitHandler satisfies the seam directly via its Submit
			// method (the ack path performs no waits, so passing the
			// request context through is safe and simple).
			if chatSubmitHandler != nil {
				httpOpts = append(httpOpts, http.WithChatSubmitter(chatSubmitHandler))
				logger.Info("Chat submit HTTP endpoint enabled", "path", "/api/v1/chat/submit")
			}

			// AI Employee HTTP endpoints under /api/v1/agents/* (Phase 7).
			// Replaces the legacy /api/v1/bot/{id}/trigger endpoint (spec
			// line 506). The handler dispatches through rpcCall to the
			// agents.* RPC methods, so rpcServer must be non-nil.
			//
			// The webhook trigger route is separate: it looks the bot up
			// by the path id and calls Manager.Trigger with source
			// "webhook". It does not go through agents.trigger, which
			// must not force that source or 404 a disabled webhook row.
			if components.EmployeeManager != nil {
				httpOpts = append(httpOpts, http.WithWebhookRoute(components.EmployeeManager.RegisterWebhookRoute))
				logger.Info("webhook trigger route enabled", "path", "POST /api/v1/webhooks/{id}")
			}

			// Intake webhook source seam (HI-6, leaf 15): mounts
			// POST /api/v1/intake/events ONLY when intake.sources lists
			// kind="webhook" entries under an enabled [intake] block.
			// The bridge resolves the goal linker lazily per request —
			// this options block runs before components.Start, where
			// EmployeeManager/EffectsLedger land.
			if bridge := wireIntakeWebhookSources(components, logger); bridge != nil {
				httpOpts = append(httpOpts, http.WithIntakeWebhookRoute(bridge.RegisterRoutes))
			}
			if rpcServer != nil && components.EmployeeManager != nil {
				agentHandler := employeepkg.NewAgentAPIHandler(employeepkg.RPCCallback(rpcServer.CallMethod))
				// Same store HTTP auth already validated against. Nil when
				// multi-user is off (setter no-ops); the handler then uses a
				// context identity if one is present and never invents "user".
				agentHandler.SetAuthStore(components.AuthUsersStore)
				if store, ok := httpCfg.AuthStore.(*auth.Store); ok {
					agentHandler.SetAuthStore(store)
				}
				httpOpts = append(httpOpts, http.WithAgentHandlers(agentHandler))
				logger.Info("agent (employee) HTTP endpoints enabled", "path", "/api/v1/agents/*")
			} else if components.EmployeeManager != nil {
				logger.Warn("employee manager configured but RPC server is nil; agents.* HTTP endpoints disabled")
			}

			// Notification event system for real-time push to clients
			if components.NotificationEmitter != nil {
				httpOpts = append(httpOpts, http.WithNotification(components.NotificationEmitter))
				logger.Info("Notification endpoint enabled")
			}

			// PTY session endpoints (if PTY manager is available)
			if components.PTYManager != nil {
				// Wire the same fence checker the TerminalService exec
				// surface gets (bughunt 2026-10-15 A1 parity; security
				// audit 2026-10-20 CRIT): without it the HTTP PTY
				// endpoint spawned with NO path fence even when
				// security.fence_enabled was on, so a session-less PTY
				// could read/write outside the project root. The
				// endpoint is fail-closed in the same state as
				// terminal/exec. NOTE (agent-groups leaf 01 T3): the
				// shared per-tool fence checker wiring was REMOVED —
				// enforcement moved into the central FenceStage in
				// security.PermissionChecker; there is no shared
				// checker to hand out anymore (components.FenceChecker
				// stays nil).
				var ptyOpts []http.PTYHandlerOption
				httpOpts = append(httpOpts, http.WithPTY(http.NewPTYHandler(components.PTYManager, logger, ptyOpts...)))
				logger.Info("PTY session endpoints enabled", "path", "/api/v1/pty/*")
			}

			// Change review endpoints: pending change list/accept/reject and
			// journal list/revert (containment leaf 07). Reuses the same
			// ResolveTool accept path as the changes.* RPC handlers so HTTP
			// and TUI review surfaces behave identically.
			if components.PendingChanges != nil {
				var changesResolveTool *builtin.ResolveTool
				if components.ToolRegistry != nil {
					if tool := components.ToolRegistry.Get("resolve"); tool != nil {
						if rt, ok := tool.(*builtin.ResolveTool); ok {
							changesResolveTool = rt
						}
					}
				}
				httpOpts = append(httpOpts, http.WithChangesAPI(components.PendingChanges, changesResolveTool, components.ChangeJournal))
				logger.Info("Change review HTTP endpoints enabled", "path", "/api/v1/pending-changes, /api/v1/changes/journal")
			}

			// User instructions HTTP endpoints (/api/v1/instructions*).
			// Previously never wired — NewInstructionsHandler had zero call
			// sites, so the routes never registered. Requires the instruction
			// store/parser/verifier from wireInstructions.
			if components.InstructionStore != nil {
				httpOpts = append(httpOpts, http.WithInstructions(http.NewInstructionsHandler(
					components.InstructionStore,
					components.InstructionParser,
					components.InstructionVerifier,
					nil, // instructionRPC bridge unused by current handlers
				)))
				logger.Info("User instructions HTTP endpoints enabled", "path", "/api/v1/instructions/*")
			}

			// Eval HTTP endpoints (/api/v1/eval/runs*). Shares the same
			// evalHandler (and its DiskStore) as the eval.* RPC handlers
			// registered above.
			if evalHandler != nil {
				httpOpts = append(httpOpts, http.WithEval(evalHandler))
				logger.Info("Eval HTTP endpoints enabled", "path", "/api/v1/eval/runs*")
			}

			// Kanban browser pairing (follow-up gap: literal mux hook
			// for POST /kanban/pair/exchange). Armed ONLY when the
			// kanban subsystem's pairing store exists: disabled or
			// degraded ([kanban].enabled=false — the opt-out) leaves
			// the option unwired and the chain byte-identical. The
			// exchanger hands out board tokens in exchange for a
			// daemon-minted single-use code; loopback + rate-limit +
			// no-oracle posture mirrors the dev-key precedent (see
			// internal/comm/http/kanban_pairing.go). Typed-nil guard:
			// svc.pairing is a concrete *kanbanPairing, so the nil
			// check happens HERE, never inside the option.
			if kanbanSvc != nil && kanbanSvc.pairing != nil {
				httpOpts = append(httpOpts, http.WithKanbanPairing(kanbanSvc.pairing, logger))
			}

			// First-run pairing handshake (issue #59): when auth is
			// required but no key came from config, the effective key is
			// the per-installation dev key — a fresh GUI cannot know it.
			// Arm the loopback-only pairing service so the daemon prints a
			// one-time code a GUI can exchange for the key. Explicit
			// api_keys (or multi-user mode, or auth off) leaves pairing
			// unwired: those clients already have a distribution path.
			if httpCfg.RequireAuth && len(httpCfg.APIKeys) == 0 && httpCfg.AuthStore == nil {
				pairingSvc := http.NewPairingService(constants.DevAPIKey, logger)
				// Off-host pairing is opt-in (transport.http.allow_remote_pairing).
				// Default false keeps the loopback-only gate byte-identical.
				pairingSvc.SetAllowRemotePairing(httpCfg.AllowRemotePairing)
				// cert_sha256 comes from the same server certificate the HTTPS
				// listener serves; read it lazily so a cert generated during
				// Server.Start is picked up.
				certPath := strings.TrimSpace(httpCfg.TLSCertFile)
				if certPath == "" {
					certPath = filepath.Join(config.MeeptHome(), "tls", "cert.pem")
				}
				pairingSvc.SetCertFingerprintFn(func() string {
					fp, _, err := http.LoadCertFingerprint(certPath)
					if err != nil {
						return ""
					}
					return fp
				})
				httpOpts = append(httpOpts, http.WithPairing(pairingSvc))
				logger.Info("first-run pairing enabled",
					"path", "/api/v1/pair/*",
					"allow_remote_pairing", httpCfg.AllowRemotePairing,
					"hint", "the one-time pairing code is printed to this console")
			}
			if httpCfg.AllowRemotePairing {
				// One startup warning naming the exposure; never logs the key or the
				// pairing code. In multi-user (AuthStore != nil) installs the legacy
				// /api/v1/pair/* handshake stays unwired and the off-host pairing
				// surface is /api/v1/setup/pair/* (device keys minted in the store).
				pairPaths := "/api/v1/setup/pair/*"
				if httpCfg.RequireAuth && len(httpCfg.APIKeys) == 0 && httpCfg.AuthStore == nil {
					pairPaths = "/api/v1/pair/*, /api/v1/setup/pair/*"
				}
				logger.Warn("remote pairing enabled: pairing routes accept non-loopback clients and hand out a credential (dev key or device key) to any host that presents the one-time pairing code; set transport.http.allow_remote_pairing=false to restore loopback-only pairing",
					"path", pairPaths,
					"addr", httpCfg.Addr,
					"allow_remote_pairing", true)
			}

			var metricsService interface {
				GetLiveMetrics() (*metrics.LiveMetricsSnapshot, error)
				GetHistoricalMetrics(ctx context.Context, from, to time.Time, resolution string) ([]metrics.MetricPoint, error)
				SubscribeMetrics() (<-chan *metrics.LiveMetricsSnapshot, func())
			}
			if metricsStore != nil {
				wrapper := &metricsStoreWrapper{store: metricsStore}
				metricsService = wrapper
				// Wire the same wrapper as the live-metrics usage provider so
				// GET /api/v1/metrics/live reads model/agent usage from the
				// daemon's actual metrics store (honoring --state-dir) rather
				// than falling back to a read-only <meept home>/metrics.db
				// handle. No-op when the metrics store is disabled (nil).
				httpOpts = append(httpOpts, http.WithMetricsUsageProvider(wrapper))
				// Same store backs GET /api/v1/metrics/reviews (model-rating-
				// metrics-plan C5): the wrapper satisfies ReviewVerdictProvider
				// so verdict aggregates read the real store too.
				httpOpts = append(httpOpts, http.WithReviewVerdictProvider(wrapper))
				// Session-fidelity C-C3: tool-schema blob read surface
				// (GET /api/v1/metrics/toolsets/{hash}) reads the daemon's
				// actual store, honoring --state-dir.
				httpOpts = append(httpOpts, http.WithToolSchemaProvider(wrapper))
			}
			if ds := components.getDispatchSubmitter(); ds != nil {
				httpOpts = append(httpOpts, http.WithDispatchSubmitter(&httpDispatchSubmitter{rpc: ds}))
				logger.Info("HTTP dispatch endpoints wired to cluster submitter")
			}
			// Slack interaction callback (hitl-notifications leaf 01):
			// wired ONLY when the channel is enabled (Components carries
			// the handler otherwise nil - default-off means no route).
			if components.SlackInteractions != nil {
				httpOpts = append(httpOpts, http.WithSlackInteractions(components.SlackInteractions))
				logger.Info("slack interactions endpoint enabled", "path", "/api/v1/slack/interactions")
			}
			// Telnyx voice endpoints (voice-sidecar leaf 14): wired ONLY
			// when the voice block is enabled and its routes armed
			// (signature verifiers constructed - otherwise nil and the
			// routes never register, 404 instead of 503-fail-closed since
			// an enabled-but-unverifiable voice config fails the boot).
			if components.Voice != nil && components.Voice.Routes != nil {
				httpOpts = append(httpOpts, http.WithVoiceRoutes(components.Voice.Routes))
				if components.Voice.Messaging != nil {
					httpOpts = append(httpOpts, http.WithMessagingRoutes(components.Voice.Messaging))
				}
				logger.Info("voice routes armed",
					"webhook_path", components.Voice.Routes.WebhookPath(),
					"media_path", components.Voice.Routes.MediaPath(),
				)
			}
			httpSrv = http.NewServer(httpCfg, configService, daemonControl, metricsService, svcRegistry, logger, httpOpts...)
			// Wire firewall stats getter for HTTP endpoint
			if components.AgentLoop != nil {
				httpSrv.FirewallStatsGetter = func() map[string]any {
					return components.AgentLoop.FirewallStats()
				}
				logger.Info("Firewall stats HTTP getter registered")
			}

			// Wire agent state getter for GET /api/v1/sessions/{id}/state
			// (Phase 3 of agent state machine formalization plan). Uses the
			// ChatHandler's per-session loop lookup so the snapshot reflects
			// the loop actually servicing the conversation.
			if components.ChatHandler != nil {
				chatHandlerRef := components.ChatHandler
				httpSrv.AgentStateGetter = func(sessionID string) (agent.AgentStateSnapshot, error) {
					loop := chatHandlerRef.LookupLoop(sessionID)
					if loop == nil {
						return agent.AgentStateSnapshot{}, fmt.Errorf("no agent loop for session %q", sessionID)
					}
					return loop.GetStateSnapshot(), nil
				}
				logger.Info("Agent state HTTP getter registered", "endpoint", "/api/v1/sessions/{id}/state")
			}

			// Wire hierarchical budget status getter for GET /api/v1/sessions/{id}/budget
			// (Phase 4 of hierarchical budget management plan). Uses the ChatHandler's
			// per-session loop lookup so the budget snapshot reflects the loop actually
			// servicing the conversation.
			if components.ChatHandler != nil {
				chatHandlerRef := components.ChatHandler
				httpSrv.HierarchicalBudgetGetter = func(sessionID string) (*agent.BudgetStatus, error) {
					loop := chatHandlerRef.LookupLoop(sessionID)
					if loop == nil {
						return nil, fmt.Errorf("no agent loop for session %q", sessionID)
					}
					status := loop.GetBudgetStatus()
					if status == nil {
						return nil, fmt.Errorf("budget hierarchy not initialized for session %q", sessionID)
					}
					return status, nil
				}
				logger.Info("Hierarchical budget status HTTP getter registered", "endpoint", "/api/v1/sessions/{id}/budget")
			}

			// Wire budget stats getters for the HTTP endpoint (FIX #0031/#0035).
			// Snapshot pass-through of the authoritative Budget.GetStatus()
			// (budget-status-consistency Contract 1/3, leaf 02 — same closure
			// style as the RPC site's leaf-01 migration): the booleans ride the
			// snapshot so the HTTP status handler never recomputes them from
			// raw counters. The legacy 14-value tuple getter stays wired during
			// the transition (other consumers/tests may read it).
			if components.LLMClient != nil {
				budget := components.LLMClient.Budget()
				if budget != nil {
					httpSrv.BudgetStatusSnapshotGetter = func() llm.BudgetStatusSnapshot {
						return llm.SnapshotFromStatus(budget.GetStatus())
					}
					httpSrv.BudgetStatusGetter = func() (int, int, int, int, int, int, float64, float64, float64, float64, float64, float64, int, int) {
						bs := budget.GetStatus()
						return bs.HourlyUsed, bs.HourlyRemaining, bs.DailyUsed, bs.DailyRemaining, bs.RPMCurrent, bs.RPMLimit, bs.DailyCostUsed, bs.DailyCostLimit, bs.HourlyCostUsed, bs.HourlyCostLimit, bs.PerTaskCost, bs.PerSessionCost, bs.PerTaskBudget, bs.PerSessionBudget
					}
					// Mirror the RPC twin's TokenLimitGetter (budget-status
					// consistency leaf, BUD-1): the legacy-tuple bridge consults
					// it so a limited budget's within-budget booleans match the
					// RPC surface instead of treating the limit as disabled.
					httpSrv.TokenLimitGetter = func() (int, int) {
						bs := budget.GetStatus()
						return bs.HourlyLimit, bs.DailyLimit
					}
					logger.Info("Budget stats HTTP getters registered (snapshot + legacy)")
				}
			}

			// Wire compression stats getter for HTTP endpoint
			if components != nil && components.AgentLoop != nil {
				if components.AgentLoop.CompressionPipeline() != nil {
					httpSrv.CompressionStatsGetter = func() map[string]any {
						s := components.AgentLoop.CompressionPipeline().Stats()
						return map[string]any{
							"entry_count":             s.CCREntries,
							"total_original_tokens":   s.CCRTotalOriginalTokens,
							"total_compressed_tokens": s.CCRTotalCompressedTokens,
							"tokens_saved":            max(0, s.CCRTotalOriginalTokens-s.CCRTotalCompressedTokens),
							"total_retrievals":        s.CCRTotalRetrievals,
						}
					}
					logger.Info("Compression stats HTTP getter registered")
				}
			}

			// Task 4.8: wire cluster gossip metrics getter for HTTP endpoint.
			// Captures clusterEngine by reference so a late-constructed
			// engine (set after httpSrv) is still observed.
			if clusterEngine != nil {
				httpSrv.ClusterMetricsGetter = func() map[string]any {
					m := clusterEngine.Metrics()
					if m == nil {
						return map[string]any{}
					}
					snap := m.Snapshot()
					return map[string]any{
						"session_turns_published_total":     snap.SessionTurnsPublished,
						"memories_published_total":          snap.MemoriesPublished,
						"merge_conflicts_total":             snap.MergeConflicts,
						"events_received_total":             snap.EventsReceived,
						"events_deduped_total":              snap.EventsDeduped,
						"conflict_resolutions_local_total":  snap.ConflictResolutionsLocal,
						"conflict_resolutions_remote_total": snap.ConflictResolutionsRemote,
					}
				}
				logger.Info("Cluster metrics HTTP getter registered")
			}
			logger.Info("HTTP server created", "addr", httpCfg.Addr, "tls", "mandatory")
			logger.Info("TLS always enabled for HTTP server", "cert", httpCfg.TLSCertFile)
			if httpCfg.RequireAuth {
				// HTTPTransportConfig.APIKeys is empty in the shipped config:
				// http.NewServer then substitutes the per-installation key at
				// $MEEPT_HOME/dev_key (pkg/constants DevAPIKey). Say so instead
				// of printing "api_keys_configured=0", which reads like auth is
				// off and sends people chasing a key-mismatch bug.
				if len(httpCfg.APIKeys) > 0 {
					logger.Info("Authentication required for HTTP server",
						"api_keys_configured", len(httpCfg.APIKeys))
				} else {
					logger.Info("Authentication required for HTTP server — using the per-installation dev key",
						"key_file", config.MeeptPath("dev_key"))
				}
			} else {
				logger.Warn("Authentication disabled for HTTP server - no API key required")
			}
		}
	} else {
		// A disabled HTTP transport means there is no listener at all, so a
		// client that keeps reconnecting (the Flutter GUI's "connecting...")
		// produces ZERO per-connection log lines here — the request never
		// reaches the daemon. Name the fix explicitly instead of leaving a
		// bare "disabled" line.
		logger.Info("HTTP transport disabled — no REST/WebSocket listener; HTTP clients (Flutter GUI, MCP) cannot connect",
			"hint", "set transport.http.enabled=true in your meept.json5",
			"default_config", config.MeeptPath("meept.json5"))
	}

	// Create compression CCR store and pipeline (if compression is enabled in config)
	var (
		compPipeline *comprpkg.Pipeline
		compStore    comprpkg.CCRStore
	)
	if fullCfg.Agent.Compression.Enabled {
		ccrPath := filepath.Join(cfg.StateDir, "compression.db")
		ccrStore, err := comprpkg.NewCCRStore(comprpkg.CCRStoreConfig{
			DatabasePath: ccrPath,
			DefaultTTL:   comprpkg.Duration{Duration: fullCfg.Agent.Compression.TTL},
		})
		if err != nil {
			logger.Warn("Failed to create compression store, compression disabled at runtime", "error", err)
		} else {
			compStore = ccrStore
			logger.Info("Compression CCR store created", "path", ccrPath)

			pipelineCfg := comprpkg.PipelineConfig{
				MinTokensToCompress:  fullCfg.Agent.Compression.MinTokensToCompress,
				TTL:                  fullCfg.Agent.Compression.TTL,
				EnableCCR:            true,
				CompressUserMessages: fullCfg.Agent.Compression.CompressUserMessages,
				TargetRatio:          fullCfg.Agent.Compression.TargetRatio,
			}
			compPipeline = comprpkg.NewPipelineWithConfig(ccrStore, pipelineCfg)

			// Wire pipeline into components' AgentLoop
			if components != nil && components.AgentLoop != nil {
				components.AgentLoop.SetCompressionPipeline(compPipeline)
				logger.Info("Compression pipeline wired into agent loop")
			}
			logger.Info("Compression pipeline created",
				"strategy", fullCfg.Agent.Compression.Strategy,
				"min_tokens", fullCfg.Agent.Compression.MinTokensToCompress,
			)
		}
	}

	// Ensure at least one transport is enabled
	if rpcServer == nil && httpSrv == nil {
		logger.Error("No transports enabled. Daemon cannot accept connections.")
		return nil, fmt.Errorf("at least one transport (rpc or http) must be enabled")
	}

	d := &Daemon{
		config:              cfg,
		fullConfig:          fullCfg,
		bus:                 msgBus,
		registry:            reg,
		rpc:                 rpcServer,
		reasoningHandler:    reasoningHandler,
		httpServer:          httpSrv,
		components:          components,
		metricsStore:        metricsStore,
		metricsCollector:    coll,
		compressionStore:    compStore,
		compressionPipeline: compPipeline,
		taskCollector:       taskColl,
		planStore:           planStoreInst,
		planManager:         planManagerInst,
		planHandler:         planHandlerInst,
		logger:              logger,
		pidFile:             cfg.PIDFile,
		kanban:              kanbanSvc,
	}
	d.status.Store(models.StatusStopped)

	// Register compression tools with the MCP manager so they appear in the
	// tool registry (mcc_compress, mcc_retrieve, mcc_stats).
	if d.components != nil && d.components.MCPManager != nil {
		cfg := mcp.CompressionConfig{
			Enabled:             fullCfg.Agent.Compression.Enabled,
			MinTokensToCompress: fullCfg.Agent.Compression.MinTokensToCompress,
			TTL:                 int64(fullCfg.Agent.Compression.TTL.Seconds()),
		}
		handler := mcp.NewCompressionHandler(compPipeline, compStore, cfg)
		d.components.MCPManager.RegisterCompressionHandler(handler)
		if handler != nil {
			logger.Info("Compression tools registered with MCP manager")
		}
	}

	// Wire PlanManager into Orchestrator for plan system integration.
	// The PlanHandler subscribes to task events independently via the bus,
	// so event routing is already handled. This reference enables the
	// Orchestrator to make direct plan queries when needed.
	if components != nil && components.Orchestrator != nil && planManagerInst != nil {
		components.Orchestrator.SetPlanManager(planManagerInst)
	}

	// Wire PlanManager into the Dispatcher for the quickplan Session
	// execution context block (quickplan-mode leaf 02). Same ordering
	// constraint as the orchestrator: the dispatcher is constructed
	// before the plan system exists.
	if components != nil && components.Dispatcher != nil && planManagerInst != nil {
		components.Dispatcher.SetPlanManager(planManagerInst)
	}

	// Wire PlanManager into RalphLoop. The RalphLoop is created in
	// NewComponents before the plan system is initialized, so its
	// planManager field is nil at construction time.
	if components != nil && components.RalphLoop != nil && planManagerInst != nil {
		components.RalphLoop.SetPlanManager(planManagerInst)
	}

	// Wire orchestrator phase-transition hook. The callback logs every plan
	// phase transition and, when an AgentLoopManager with active per-session
	// loops is available, advances the budget phase on loops whose
	// currentTaskID matches the transitioning task. Best-effort: panics in
	// the callback are recovered so the orchestrator is never broken by a
	// subscriber fault.
	if components != nil && components.Orchestrator != nil {
		loopMgr := components.AgentLoopManager
		hookLogger := logger.With("component", "phase-transition-hook")
		components.Orchestrator.SetPhaseTransitionHook(func(taskID, fromPhase, toPhase string) {
			defer func() { _ = recover() }()
			hookLogger.Info("plan phase transition",
				"task_id", taskID,
				"from_phase", fromPhase,
				"to_phase", toPhase,
			)
			if loopMgr != nil {
				loops := loopMgr.LoopsForTask(taskID)
				for _, loop := range loops {
					if loop != nil {
						if err := loop.AdvanceBudgetPhase(toPhase); err != nil {
							hookLogger.Warn("failed to advance budget phase on loop",
								"task_id", taskID,
								"to_phase", toPhase,
								"error", err,
							)
						}
					}
				}
			}
		})
		logger.Info("Orchestrator phase-transition hook wired")

		// Task approval RPC (wiring-gap fix): StrategicPlanner.ApprovePlan
		// persisted pending steps and scheduled them, but was only callable
		// in-process — tasks that hit the approval gate (>= 5 planned steps)
		// were stuck in awaiting_approval forever. Expose it to CLI/TUI/HTTP.
		if rpcServer != nil {
			approvalHandler := rpc.NewTaskApprovalHandler(
				components.Orchestrator.Strategic().ApprovePlan)
			// 01-safety leaf 01 (W1/C2): task.reject must REJECT. Wire
			// StrategicPlanner.RejectPlan (StateRejected + task.rejected
			// publication) as the reject seam; previously handleReject
			// called ApproveFunc and executed the refused plan.
			approvalHandler.RejectFunc = components.Orchestrator.Strategic().RejectPlan
			approvalHandler.RegisterTaskApprovalMethods(rpcServer)
			logger.Info("Task approval RPC handlers registered")
		}

		// Wire parallel phase dispatch from config (phase-frontier-parallel
		// Contract C): plans.parallel_phases (default false = strict serial
		// phases) enables frontier-based phase starts. MUST run before the
		// orchestrator Start below so no phase event races the flag.
		components.Orchestrator.SetParallelPhases(fullCfg.Plans.ParallelPhases)
		logger.Info("Orchestrator parallel phases configured",
			"enabled", fullCfg.Plans.ParallelPhases)

		// Plan compiler pipeline (plan-compiler leaf 04): when enabled,
		// register the draft/seal RPC handlers and flip the strategic
		// planner into brainstorm-draft mode (the draft IS the interview).
		// The task.interview path stays for the legacy JSON pipeline. Must
		// run before orchestrator Start, like every other pre-Start flag.
		if fullCfg.Plans.PlanCompilerEnabled && components.Orchestrator.Strategic() != nil {
			sp := components.Orchestrator.Strategic()
			sp.SetPlanCompilerEnabled(true)
			// Tiered-iteration leaf 02: thread the critique-loop knobs.
			// SelfSealEnabled defaults false (ships dark); the round cap
			// was clamped to its default 2 at the load boundary
			// (NormalizePlansDefaults).
			sp.SetSelfSealEnabled(fullCfg.Plans.SelfSealEnabled)
			sp.SetCritiqueMaxRounds(fullCfg.Plans.ComplexMaxCritiqueRounds)
			// Fresh-context critic tree (plan-20261101-fresh-context-critic,
			// contracts C1/C2): thread the three critic flags. Default ON
			// per the 2026-11-02 operator decision, so the knobs ship in
			// disable form and the setters get the inverted value; the
			// nil-guarded setters make the wiring a no-op when the
			// strategic planner is absent. The model chatters
			// (SetCriticChatter / SetHostileCriticChatter) are wired in
			// components.go at the critic-model client construction site.
			sp.SetFreshCriticEnabled(!fullCfg.Plans.FreshCriticDisabled)
			sp.SetHostileCriticEnabled(!fullCfg.Plans.HostileCriticDisabled)
			sp.SetInterviewOptionGates(!fullCfg.Plans.InterviewOptionsDisabled)
			// C9 chatters (components.go built them at construction):
			// nil critic client = planner chatter for round 1 (C2);
			// nil hostile client = the pass is skipped (C5). Typed-nil
			// guard per the internal/daemon AGENTS.md rule: the concrete
			// *llm.Client only enters the Chatter interface behind an
			// explicit non-nil check.
			if c := components.CriticModelClient; c != nil {
				sp.SetCriticChatter(c)
			}
			if hc := components.HostileCriticModelClient; hc != nil {
				sp.SetHostileCriticChatter(hc)
			}
			treeRoot := filepath.Join(cfg.StateDir, "plan-trees")
			if fullCfg.Daemon.DataDir != "" {
				treeRoot = filepath.Join(fullCfg.Daemon.DataDir, "plan-trees")
			}
			if sealHandler, sealErr := wirePlanSealHandler(
				sp, planManagerInst, treeRoot, logger.With("component", "plan-seal"),
			); sealErr != nil {
				logger.Error("Plan compiler pipeline wiring failed", "error", sealErr)
			} else if rpcServer != nil {
				sealHandler.RegisterPlanSealMethods(rpcServer)
				logger.Info("Plan compiler pipeline enabled")
			} else {
				// Flag on but no RPC surface: the pipeline stays usable
				// in-process; handlers simply are not exposed.
				logger.Warn("Plan compiler pipeline enabled without RPC server; plan.seal/plan.draft not exposed")
			}
		} else if fullCfg.Plans.PlanCompilerEnabled {
			logger.Warn("plans.plan_compiler_enabled set but strategic planner unavailable; pipeline disabled")
		}

		// Production per-phase worktree provisioner (phase-frontier
		// follow-up): concurrently active phases get isolated `git
		// worktree` checkouts of the active project. Failures degrade to
		// no-worktree inside the orchestrator (Warn, phase continues).
		if fullCfg.Plans.ParallelPhases && components.ProjectManager != nil {
			wtRoot := filepath.Join(cfg.StateDir, "phase-worktrees")
			if fullCfg.Daemon.DataDir != "" {
				wtRoot = filepath.Join(fullCfg.Daemon.DataDir, "phase-worktrees")
			}
			pm := components.ProjectManager
			components.Orchestrator.SetPhaseWorktreeProvisioner(
				phaseWorktreeProvisioner(wtRoot, func(ctx context.Context) string {
					proj, err := pm.GetActive(ctx)
					if err != nil || proj == nil || proj.LocalPath == "" {
						return ""
					}
					return proj.LocalPath
				}, logger))
			logger.Info("Phase worktree provisioner wired",
				"root", wtRoot)
		}
	}

	if drainRequest.Load() > 0 {
		d.drainOverride.Store(drainRequest.Load())
	}

	return d, nil
}

// httpTransportAddr returns the configured HTTP transport address, or "" when
// no full config is loaded. The boot log used to print a hard-coded ":8081",
// which misreported every non-default configuration and sent operators
// chasing a port collision on an address the server never bound. Resolution
// goes through ListenAddr so the `transport.http.port` alias is honored here
// too (a config with only `port` previously logged the Addr default), and
// falls back to the server's own loopback default when the config resolves to
// none — otherwise the boot log printed an empty addr for the very config the
// server binds on 127.0.0.1:8081 (audit 2026-09-12, F13).
func httpTransportAddr(fullCfg *config.Config) string {
	if fullCfg == nil {
		return ""
	}
	return httpListenAddrFor(fullCfg.Transport.HTTP, http.DefaultServerConfig().Addr)
}

// httpListenAddrFor resolves the listener address for an HTTP transport
// config: the config's own address when it sets one, else serverDefault (the
// DefaultServerConfig loopback address).
//
// ListenAddr() deliberately returns "" for the documented "neither addr nor
// port set" case, so consumers must NOT assign that "" to a ServerConfig:
// net.Listen("tcp", "") binds EVERY interface on an ephemeral port (Go's
// empty-host resolution), which is the exposure 84ce30f9 removed when it made
// the HTTP transport loopback-only (audit 2026-09-12, F13).
func httpListenAddrFor(transport config.HTTPTransportConfig, serverDefault string) string {
	if addr := transport.ListenAddr(); addr != "" {
		return addr
	}
	return serverDefault
}

// Run starts the daemon and blocks until shutdown.
func (d *Daemon) Run(ctx context.Context) error {
	d.logger.Info("daemon: starting", "pid", os.Getpid())
	d.status.Store(models.StatusStarting)
	d.startTime = time.Now()

	// Derive the run-scoped lifecycle context. The shipped binary passes
	// context.Background() here (cmd/meept-daemon/main.go), which the signal
	// handler never cancels — it calls shutdown() directly. Background
	// goroutines started below (the stalled-executing sweep ticker) must
	// ride a context that shutdown actually cancels, or they outlive Run
	// and keep sweeping a closed plan store (bughunt L7). The deferred
	// cancel is the backstop for every return path; shutdown() cancels
	// earlier so no tick lands during the drain/stop sequence.
	d.runCtx, d.runCancel = context.WithCancel(ctx)
	defer d.runCancel()

	// Arm SIGINT/SIGTERM/SIGHUP before any listener accepts traffic.
	// HTTP /health starts later in this function, ahead of the wait
	// loop, so a client can SIGHUP as soon as /health answers. Until
	// Notify is installed, SIGHUP's default disposition is terminate:
	// the process dies and the reload never runs. e2e
	// TestBadReloadKeepsOldConfig timed out on health under CI load
	// (run 42329339354) for exactly that gap — harness.Start returns
	// on /health and HUPs before the old install site. Buffer the
	// signal; the loop below drains it, so a HUP that arrived during
	// boot reloads once the loop starts instead of killing the daemon.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigCh)

	// Validate all config sections BEFORE starting any components.
	// This fails fast on invalid configuration rather than failing silently later.
	if d.fullConfig != nil {
		if err := d.fullConfig.ValidateAll(); err != nil {
			return fmt.Errorf("invalid configuration: %w", err)
		}
	}

	// Check for existing daemon
	if err := d.checkExisting(); err != nil {
		return err
	}

	// Orphan sweep runs later, just before StartAll: it reads endpoint configs
	// off the runtime manager, which components own.

	// Write PID file
	if err := d.writePIDFile(); err != nil {
		return err
	}
	defer d.removePIDFile()

	// Classifier boot-readiness signal (boot-window misroute fix): created
	// and wired BEFORE the listeners start so a chat.submit accepted while
	// the F-D8 gate below is still waiting for classifier health parks its
	// classification call on the signal instead of dialing a runtime that
	// is still spawning (observed live 2026-10-22: heuristic_fallback
	// @0.55 routing with no user-visible degradation signal). Run() is the
	// ONLY place that wires this, and every Run() path resolves it — gate
	// passed/skipped → SignalReady, gate tripped → SignalFailed — so a
	// classification call can never wait on a signal nobody closes.
	var classifierBoot *agent.ClassifierBootReadiness
	if d.components != nil && d.components.Dispatcher != nil {
		classifierBoot = agent.NewClassifierBootReadiness()
		d.components.Dispatcher.SetClassifierBootReadiness(classifierBoot)
		// Safety net: every early-return path below (component start
		// failures, gate trip) resolves the signal as FAILED so a parked
		// classification call is released instead of waiting out its bound
		// against a dying daemon. No-op once SignalReady has fired.
		defer func() {
			if !classifierBoot.Done() {
				classifierBoot.SignalFailed()
			}
		}()
	}

	// Snapshot non-terminal task ids BEFORE any listener accepts RPC: the
	// startup stale-task sweep runs later in boot and must only ever touch
	// rows that predate this boot (a task created by the first RPC must
	// not be force-failed as previous-run debris).
	var preBootTaskIDs []string
	var preBootTaskSnapshotted bool
	if d.components != nil && d.components.TaskRegistry != nil {
		if store := d.components.TaskRegistry.Store(); store != nil {
			if ids, err := store.StaleCandidateIDs(); err != nil {
				d.logger.Error("daemon: failed to snapshot stale task candidates", "error", err)
			} else {
				preBootTaskIDs = ids
				preBootTaskSnapshotted = true
			}
		}
	}

	// Start all registry components (RPC server, etc.)
	if err := d.registry.StartAll(ctx); err != nil {
		// D5: Clean up any partially-initialized state.
		if shutdownErr := d.shutdown(); shutdownErr != nil {
			d.logger.Error("daemon: shutdown after failed component start", "error", shutdownErr)
		}
		return fmt.Errorf("failed to start components: %w", err)
	}

	// Start agent components (chat handler, status handler, etc.)
	if d.components != nil {
		if err := d.components.Start(ctx); err != nil {
			// D5: Clean up registry components on agent start failure.
			if shutdownErr := d.shutdown(); shutdownErr != nil {
				d.logger.Error("daemon: shutdown after failed agent component start", "error", shutdownErr)
			}
			return fmt.Errorf("failed to start agent components: %w", err)
		}
		// Autonomous goal round driver (dsh-convergence leaf 03 T2):
		// start AFTER Components.Start so the GoalLoops are registered
		// (the quiescence check reads them) and the scheduler runs (the
		// deferred turn rides it). Gated by [employees]
		// goal_auto_advance (default true — the leaf's zero-human-turns
		// contract); stopped in shutdown().
		d.components.StartGoalRoundDriverLoop(ctx)
		// Delegate cold-resume sweep (bughunt C13): pick up in-flight
		// delegated children persisted by a previous run. Bounded, logged,
		// best-effort — a sweep failure never fails the boot.
		d.components.StartDelegateResumeSweep(ctx)
		d.logger.Info("daemon: agent components started",
			"tools", d.components.ToolRegistry.Count(),
			"llm_configured", d.components.LLMClient != nil,
			"cluster_enabled", d.components.ClusterEngine != nil,
		)
	}

	// Start the unified HTTP/WS listener EARLY — before the orphan sweep,
	// runtime StartAll, and the F-D8 classifier boot gate (which can block
	// for minutes on slow model loads). The GUI's only transport is this
	// listener; nothing it needs at connect time (pairing, health, WS
	// upgrade, chat.submit enqueue) depends on classifier health, and a
	// submit accepted during the boot window parks on ClassifierBootReadiness
	// (wired above) until the gate resolves. Starting it late made the GUI
	// report "no daemon" for the whole runtime-health window even though the
	// RPC socket and queue were already live.
	//
	// Failure-path note: if a later boot step fails (including the F-D8
	// gate), d.shutdown() stops this server like every other listener — the
	// GUI sees a disconnect instead of never having connected.
	if d.httpServer != nil {
		go func() {
			if err := d.httpServer.Start(ctx); err != nil {
				d.logger.Error("HTTP server error", "error", err)
			}
		}()
		d.logger.Info("HTTP server starting", "addr", httpTransportAddr(d.fullConfig))
	}

	// WireGuard manager is config-only (no background goroutines);
	// configuration is applied on-demand via syncWireGuardConfig.

	// Start local LLM runtimes in the background so the daemon reaches
	// "running" status without blocking on potentially slow model loading.
	// D6: Derive a cancellable context from the parent so the goroutine
	// can be stopped on shutdown/reload instead of running indefinitely.
	if d.components != nil && d.components.ContainerManager != nil {
		// Orphan sweep: reap runtime processes a previous, hard-killed daemon
		// left behind. It must run BEFORE this boot spawns its own runtimes —
		// the leftover holds the endpoint port, and the duplicate-spawn
		// pre-check in internal/llm would otherwise refuse the spawn.
		d.StartupOrphanSweep()
		// Hybrid direct endpoints (bughunt 2026-11-30 B7): the llama-swap
		// lane registered unroutable sidecars but deferred their spawn to
		// HERE - after the sweep reaped any leftover holding the endpoint
		// port (sweep-before-spawn). StartProvider is idempotent, so a
		// later StartAll pass adopting an already-running sidecar is safe.
		ArmDirectUnroutableSpawn(d.components.ContainerManager, d.logger.With("component", "llamaswap-direct"))
		llmCtx, cancelLlm := context.WithCancel(ctx)
		go func() {
			defer cancelLlm() // Ensure cleanup on exit
			defer func() {
				if r := recover(); r != nil {
					d.logger.Error("LLM StartAll goroutine panic recovered", "recovered", r)
				}
			}()
			if err := d.components.ContainerManager.StartAll(llmCtx); err != nil {
				d.logger.Error("Failed to start LLM runtimes", "error", err)
			}
		}()

		// F-D8 classifier boot fail-fast. StartAll is async (slow model
		// loads must not delay socket readiness), but a LOCAL classifier
		// runtime that never becomes healthy is a platform failure, not a
		// degradation to tolerate: wait for the classifier chain's health
		// window here and fail the boot (non-zero exit) when it stays
		// unhealthy. The gate runs AFTER the StartAll goroutine above —
		// StartAll arms the endpoint health checkers, and a checker that was
		// never started would never report healthy. The rest of StartAll
		// continues in the background during the wait; on failure, the
		// shutdown below stops every runtime this boot spawned (StopAll)
		// before Run returns the fatal error (the same fatal-startup shape
		// as the registry.StartAll failure path above).
		if d.fullConfig != nil && d.fullConfig.Orchestrator.ClassifierBootFailFast {
			logger := d.logger.With("component", "classifier-boot-gate")
			// F-D8 selection (llama-swap tree): the SAME providers snapshot
			// components.go used to register runtimes decides which gate
			// runs. In swap mode only the synthetic 'llama-swap' checker
			// exists; the legacy gate would demand 'local-gguf' and fail
			// boot. runClassifierBootGate owns that choice; failure
			// semantics below stay unchanged.
			bootProviders, bootProvidersErr := llm.LoadProvidersConfigDefault()
			if bootProvidersErr != nil {
				logger.Debug("No providers config for classifier boot gate; cloud-only chain",
					"error", bootProvidersErr)
			}
			if err := runClassifierBootGate(
				ctx,
				d.fullConfig,
				logger,
				d.components.ModelsConfig,
				bootProviders,
				d.components.ContainerManager,
				d.fullConfig.Orchestrator.ClassifierBootFailFast,
			); err != nil {
				d.logger.Error("FATAL: classifier runtime unhealthy at startup — refusing to serve with degraded classification", "error", err)
				cancelLlm()
				if shutdownErr := d.shutdown(); shutdownErr != nil {
					d.logger.Error("daemon: shutdown after classifier health gate failure", "error", shutdownErr)
				}
				return fmt.Errorf("classifier runtime health gate failed: %w", err)
			}
		}
	}

	// Boot gate resolved (passed, skipped as cloud-only/disabled, or no
	// local runtimes at all): release any classification call parked in
	// the boot window — the classifier endpoints are now the ones the
	// gate proved healthy (or no gate applies).
	if classifierBoot != nil {
		classifierBoot.SignalReady()
		d.logger.Info("Classifier boot readiness signaled — classification calls proceed at full fidelity",
			"gate", "classifier-boot-gate")
	}

	// Kanban sidecar boot (kanban-board 04/04): supervised spawn of
	// meept-kanban, gated on [kanban].sidecar_enabled (DEFAULT TRUE —
	// set false to opt out: no-op, byte-identical pre-kanban boot).
	// Runs AFTER the orphan sweep above (a leaked
	// sidecar is reaped before we spawn) and after the RPC server started
	// in registry.StartAll (the sidecar forwards kanban.* over that unix
	// socket). Non-fatal by contract: a gateway that cannot spawn degrades
	// the board surface only, never the daemon boot.
	if err := d.StartKanbanSidecar(ctx); err != nil {
		d.logger.Warn("kanban sidecar degraded: gateway not running", "error", err)
	}

	// Kanban periodic reconcile ticker (07/01, C9): only exists when
	// [kanban].enabled AND reconcile_interval > 0 — the disabled/zero
	// default starts no goroutine (byte-identical). Rides the Run
	// context, so shutdown cancels it and RunPeriodicReconcile returns.
	d.startKanbanReconcile(ctx)

	// Metrics collector is started automatically by NewCollector

	// Spill retention sweep (plans/context-reduction/08-spill-retention.md):
	// async at startup + every 24h, so a large spill tree never delays
	// readiness. retention_days <= 0 disables the sweep inside SweepSpill
	// itself; the loop still runs (cheap no-op) so a config reload via
	// restart picks up the new value. Shutdown cancels ctx, stopping the
	// ticker goroutine.
	if d.fullConfig != nil {
		retention := d.fullConfig.Spill.RetentionDays
		go llm.SpillRetentionLoop(ctx, llm.SpillRetentionOptions{
			RetentionDays: retention,
			Logger:        d.logger,
		})
	}

	// Audit chain retention sweep (plans/20261218-review-hardening
	// leaf 05, finding H): daily Prune of the tool-gate audit chain —
	// rows older than auditlog.retention_days AND beyond auditlog.keep_last,
	// anchored with a chain_checkpoint record so VerifyChain bridges the
	// pruned tail. Same async-startup pattern as the spill sweep above;
	// retention_days <= 0 (or keep_last <= 0) disables the prune inside
	// RetentionPolicyFromDays, the loop still runs (cheap no-op). Only the
	// ONE shared chain store (bughunt D3) is swept; a degraded (nil) store
	// returns from RetentionLoop immediately. Shutdown cancels ctx.
	if d.fullConfig != nil && d.components != nil && d.components.ToolGateAudit != nil {
		go auditlog.RetentionLoop(ctx, d.components.ToolGateAudit,
			auditlog.RetentionPolicyFromDays(
				d.fullConfig.AuditLog.RetentionDays,
				d.fullConfig.AuditLog.KeepLast),
			d.logger)
	}

	// Consolidation tick (bughunt M3): start the memory manager's own periodic
	// consolidation pass. This is the ALWAYS-ON driver for episodic decay, the
	// L0 retention prune, knowledge watched-dir ingest + code index, and bridge
	// generation/verification — the scheduler-based memory_consolidate job is
	// an alternative path but nothing seeds it by default, so without this the
	// four passes never ran on a stock install. Run-scoped ctx: shutdown
	// cancels the ticker goroutine; Manager.Close's Consolidator.Stop is the
	// backstop. StartPeriodicConsolidation is internally guarded (nil
	// consolidator, unstarted manager) and its goroutine stops on ctx.Done.
	if d.components != nil && d.components.MemoryManager != nil {
		d.components.MemoryManager.StartPeriodicConsolidation(ctx)
	}

	// Start plan handler (subscribes to task events for plan progress tracking)
	if d.planHandler != nil {
		if err := d.planHandler.Start(ctx); err != nil {
			d.logger.Error("Failed to start plan handler", "error", err)
		}
	}

	// Periodic synthesis reclaimer (plan-remediation C-P2, audit M-8/M-9):
	// replaces the startup-only RecoverStrandedSynthesis call — an immediate
	// reclaim-and-re-drive pass on boot, then every default interval (5m) on
	// the Run-scoped ctx, so a plan abandoned mid-run recovers without a
	// restart and reclaim-to-approved plans get Synthesize re-invoked
	// (bounded by MaxSynthesisAttempts via Synthesize's existing park path).
	// Nil-safe: no plan manager (plan system disabled) is a no-op; the
	// goroutine exits when ctx cancels at shutdown.
	d.planManager.StartSynthesisReclaimer(ctx, 0)

	// Stalled-executing sweep (leaf 10, 20261121 interactive-usability):
	// an executing plan whose parent task is missing-or-terminal-failed
	// beyond plans.stalled_executing_sweep (default 6h; 0 disables) is
	// failed with a plan.failed publish, so a plan that stopped moving
	// never sits in executing forever. Shares the reclaimer's cadence
	// (immediate pass, then the default 5m ticker) and runs on the same
	// Run-scoped ctx. Nil-safe: no plan manager (plan system disabled) is
	// a no-op.
	if d.planManager != nil {
		sweepCtx := d.runCtx
		if sweepCtx == nil {
			sweepCtx = ctx // defensive: Run always sets runCtx first
		}
		sweepWindow := d.fullConfig.Plans.StalledExecutingSweep
		runStalledSweep := func() {
			if sweepWindow <= 0 {
				return
			}
			swept, err := d.planManager.SweepStalledExecuting(sweepCtx, sweepWindow)
			if err != nil {
				d.logger.Warn("stalled-executing sweep pass failed", "error", err)
			} else if swept > 0 {
				d.logger.Info("stalled-executing sweep failed plans",
					"swept", swept, "window", sweepWindow.String())
			}
		}
		runStalledSweep()
		go func() {
			ticker := time.NewTicker(defaultPlanSweepInterval)
			defer ticker.Stop()
			for {
				select {
				case <-sweepCtx.Done():
					return
				case <-ticker.C:
					runStalledSweep()
				}
			}
		}()
	}

	// Sync WireGuard configuration for cluster mesh (best-effort)
	if d.components != nil && d.components.ClusterWireGuard != nil && d.components.ClusterConfig != nil && d.components.ClusterGitSync != nil {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()

			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := d.syncWireGuardConfig(); err != nil {
						d.logger.Warn("WireGuard config sync failed", "error", err)
					}
				}
			}
		}()
	}

	// Recover pending follow-ups from queue persistence (02-routing/03
	// T2). Rows are re-enqueued into registered session inboxes and
	// deleted only AFTER injection; with no inbox listening (the usual
	// boot state) the rows survive and are delivered when the session's
	// queue registers (AgentRegistry.RegisterActiveQueue re-runs
	// recovery) or on the next boot.
	if d.components != nil && d.components.Queue != nil {
		if pq, ok := d.components.Queue.(*queue.PersistentQueue); ok {
			db := pq.DB()
			if db != nil {
				agent.RecoverPendingFollowUps(db, d.bus, d.logger)
			}
		}
	}

	// Reclaim crash-orphaned queue jobs BEFORE the stale-task sweep
	// (issue #309): the reset re-pends claims the crashed process left,
	// so the sweep that follows sees the job's POST-RESET state. The
	// previous order (sweep first) force-failed every orphaned task row
	// while its project_task job was still claimed; the reset then
	// re-pended that same job, the worker pool re-ran it, and the
	// completion path rewrote the honestly-failed task row to completed
	// — a boot force-fail resurrected by its own stale claim. Running
	// the reclaim first closes the window: the sweep's spare predicate
	// (projectTaskResumable) now observes the re-pended job, and a
	// force-fail that does land can never be overwritten, because the
	// stale claim that would have produced the resurrecting completion
	// was already consumed by this reset. Only claims updated strictly
	// before this process started are reset — the worker pool began
	// claiming inside Components.Start above, so this run's own claims
	// must never be swept. The owning process of any older claim is
	// provably gone (single-node startup recovery, the crash-safe
	// sibling of the cluster ReclaimIfStale path).
	if d.components != nil && d.components.Queue != nil {
		if pq, ok := d.components.Queue.(*queue.PersistentQueue); ok && pq != nil {
			// Issue #259a: the comparison is now sub-second precise
			// (parse-then-compare in the store), so cutoff is d.startTime
			// DIRECTLY. The previous -time.Second back-off existed only
			// because RFC3339 stamps truncated to whole seconds — and it
			// was exactly the bug: a job claimed in the wall-clock second
			// BEFORE boot compared equal-or-newer to the second-granularity
			// cutoff and stayed processing forever. This run's own claims
			// (written at/after d.startTime) still can never match, and
			// the internal StrandedClaims reset at :3009 passes its own
			// current-time cutoff for the same reason.
			count, err := pq.ResetStaleClaimsAtStartup(ctx, d.startTime)
			if err != nil {
				d.logger.Error("daemon: failed to reclaim crash-orphaned queue jobs", "error", err)
			} else if count > 0 {
				d.logger.Info("daemon: reclaimed crash-orphaned queue jobs from previous run", "count", count)
			}
			// Stranded-state sweeper (audit 2026-11-09 M-2/M-3, leaf
			// 01-queue/03): periodically revisits failed rows with an
			// exhausted retry budget and dead rows stranded in jobs
			// (moveToDead failure path). Runs on the daemon ctx; package
			// defaults (15m interval / 1h cutoff) apply.
			pq.Store().StartSweeper(ctx, 0, 0)
		}
	}

	// Recover stale tasks left in non-terminal states from a previous daemon run.
	// Marks them and their pending steps as failed so they don't accumulate forever.
	//
	// MUST run AFTER the claim reset above (issue #309): with the reset
	// already applied, this sweep classifies every orphaned row against
	// the job states the new boot will actually act on — a job that came
	// out of the reset pending is spare-listed by projectTaskResumable
	// (the rehydrate/requeue path owns it), and a job the reset did NOT
	// touch is honestly abandoned, so the force-fail here is final: no
	// later completion can exist for it (its claim was never reset).
	if d.components != nil && d.components.TaskRegistry != nil && preBootTaskSnapshotted {
		if store := d.components.TaskRegistry.Store(); store != nil {
			count, err := store.RecoverStaleTasksAmong(d.components.TurnJournal, d.components.Queue, preBootTaskIDs)
			if err != nil {
				d.logger.Error("daemon: failed to recover stale tasks", "error", err)
			} else if count > 0 {
				d.logger.Info("daemon: recovered stale tasks from previous run", "count", count)
			}
		}
	}

	// Turn-journal boot rehydrate (turn-journal tree leaf 03, master
	// C3/C6): runs AFTER the claim reset above so every reset job is
	// pending again -- an open journal run whose job was crash-orphaned
	// re-enqueues here through the EXISTING queue path with its ORIGINAL
	// job ID, which is what keeps the queue's CompleteAttempt /
	// CompletionIsFresh claim-token dedup authoritative for any completion
	// race (research F5 idempotency; no dedup re-implemented here). A
	// resumed turn then rides the ordinary worker path where leaf 02's
	// skip seam restores journaled step results. Best-effort per the
	// TurnParker.reArm pattern: every journal failure logs and boot
	// proceeds; rows stay on disk for the next boot. Flag off or a store
	// that failed to open skips the whole block (R7: no transport or gate
	// ordering moves -- this sits after the claim reset and before
	// status=running, exactly where the master contract pins it).
	if d.fullConfig != nil && d.fullConfig.Daemon.TurnJournalEnabled &&
		d.components != nil && d.components.TurnJournal != nil {
		resumed := d.rehydrateTurnJournal(ctx)
		if resumed > 0 {
			d.logger.Info("turn journal: resumed interrupted turn(s)", "count", resumed)
		}
	}

	// Start HTTP server for menubar app — moved earlier in Run() (right
	// after components.Start) so the GUI can connect and enqueue during the
	// runtime/classifier boot window.

	d.status.Store(models.StatusRunning)
	d.logger.Info("daemon: running",
		"socket", d.config.SocketPath,
		"pid", os.Getpid(),
	)

	// NOTE: no daemon.started bus publish here. The topic had no
	// subscribers (GUI included), so every boot logged
	// "bus: Publish with no subscribers". Re-add only together with a
	// subscriber that attaches before this point.

	// Wait for shutdown signal or SIGHUP for reload. sigCh was armed
	// at the top of Run, before the HTTP listener, so a HUP that
	// arrived during boot is already buffered here.
	for {
		select {
		case sig := <-sigCh:
			if sig == syscall.SIGHUP {
				d.logger.Info("daemon: received SIGHUP, reloading configuration")
				if err := d.reloadConfig(ctx); err != nil {
					d.logger.Error("daemon: reload failed", "error", err)
				}
				continue // Continue waiting for signals
			}
			d.logger.Info("daemon: received signal", "signal", sig)
			// Graceful shutdown
			return d.shutdown()
		case <-ctx.Done():
			d.logger.Info("daemon: context cancelled")
			// Graceful shutdown
			return d.shutdown()
		}
	}
}

// rehydrateTurnJournal is the Rehydrate call site body (turn-journal
// leaf 03, master C3): requeue every open journal run through the
// EXISTING queue path, then run the closed-run retention sweep. The
// requeue closure mirrors the chat/queue submission surface: it looks up
// the turn's ORIGINAL job by task ID (jobs keep their ID across
// requeue/claim -- that is the whole interlock), resets a crashed
// claimed/processing row to pending via the startup claim sweep, retries a
// 'failed' row to pending via the queue's own Retry transition (bughunt
// 2026-11-07 F-1: the old shape routed failed through the claim sweep,
// whose SQL cannot match a failed row -- a silent no-op that counted the
// turn resumed forever), and re-enqueues with the SAME ID so the queue's
// CompleteAttempt/CompletionIsFresh claim-token dedup stays the ONLY
// completion dedup (research F4/F5 -- nothing here re-implements it).
// A turn with no surviving queue row (compacted away) is skipped with a
// Warn: fabricating a new job ID would break the interlock.
//
// Best-effort: every failure logs and returns normally -- boot never
// fails from journal errors. The prune runs unconditionally after the
// requeue pass (an OpenRuns read failure aborts the requeue pass but
// still must not skip retention).
func (d *Daemon) rehydrateTurnJournal(ctx context.Context) (resumed int) {
	if d.components == nil || d.components.TurnJournal == nil {
		return 0
	}
	pq, ok := d.components.Queue.(*queue.PersistentQueue)
	if !ok || pq == nil {
		d.logger.Warn("turn journal: rehydrate skipped (queue is not the persistent queue)")
		return 0
	}

	requeue := func(turnID, sessionID string, payload []byte) error {
		jobs, err := pq.ListByTaskID(ctx, turnID)
		if err != nil {
			return fmt.Errorf("lookup original job: %w", err)
		}
		// Issue #257: a turn's journal run now stays open across ALL of its
		// step-job rounds (the close moved to task terminalization), so an
		// open run at boot can coexist with an already-completed FIRST job
		// while a LATER round is the crashed one. Consulting only the first
		// project_task job (the pre-#257 shape) took the terminal branch
		// below for exactly that shape, wrongly CLOSED the run and skipped
		// the resume — the same checkpoint gap this issue fixes. Pick the
		// first NON-terminal project_task job; a fully-settled task keeps
		// the first job for the retention close below.
		var job *queue.Job
		for _, j := range jobs {
			if j == nil || j.Type != queue.JobTypeProjectTask {
				continue
			}
			if job == nil {
				job = j
			}
			switch j.State {
			case queue.StatePending, queue.StateClaimed, queue.StateProcessing, queue.StateFailed:
				job = j
			default:
				continue
			}
			break
		}
		if job == nil {
			d.logger.Warn("turn journal: no queue job for open run (skipping; not fabricating a new ID)",
				"turn_id", turnID,
				"session_id", sessionID,
			)
			return nil
		}

		// A job left in failed (or claimed/processing the claim reset
		// raced past) cannot claim again until it is pending -- its row
		// already exists, so the reset back to pending IS the requeue
		// (the claim reset above already woke the wake waiters; the
		// pending case below relies on that same wake). Jobs keep their
		// ORIGINAL ID across the reset, which is the interlock.
		switch job.State {
		case queue.StatePending:
			// Already claimable: the requeue is a no-op enqueue that
			// still counts once (T1's "already-pending requeue counts
			// once and does not double-count").
			return nil
		case queue.StateClaimed, queue.StateProcessing:
			// Issue #569: the worker pool starts inside Components.Start,
			// BEFORE this recovery block, so a claim stamped at/after this
			// daemon's start time is LIVE work of THIS boot — the startup
			// claim reset re-pends pre-boot claims, and a worker can claim
			// the job before rehydrateTurnJournal reaches this closure.
			// Resetting that fresh claim would re-pend a job that is
			// executing right now: a second worker claims the same job and
			// the step runs twice concurrently (the first attempt's
			// completion is refused as a superseded claim_token, and the
			// duplicate finishes without the first attempt's tool
			// evidence — which drives the ralph replanner into a
			// re-plan storm that re-terminalizes the task and writes a
			// run_closed row per round). Only a claim stamped strictly
			// BEFORE d.startTime is stale — the same pre-boot predicate
			// ResetStaleClaimsAtStartup applies (issue #259a: parse-based
			// comparison, sub-second precise; a zero stamp is never
			// treated as stale, matching the store's fail-closed rule).
			if job.UpdatedAt.IsZero() || !job.UpdatedAt.Before(d.startTime) {
				d.logger.Info("turn journal: open run's job is claimed by this boot; leaving the live claim alone",
					"turn_id", turnID,
					"job_id", job.ID,
					"job_state", string(job.State),
				)
				return nil
			}
			// Issue #305: this reset used to be a full store sweep via
			// ResetStaleClaimsAtStartup(ctx, time.Now()). Its cutoff
			// matched EVERY claimed/processing row stamped before "now"
			// — which on a cluster-shared store includes rows claimed by
			// OTHER, LIVE nodes whose leases are still in the future
			// (e2e cluster-reclaim scenario 03: a 60s lease stolen with
			// 59s left, then run to completion by another node). The
			// "every leftover claim is pre-restart" premise only holds on
			// a single-node store at BOOT; this call runs in a RUNNING
			// daemon whose DB may be shared. The requeue this closure
			// exists for is ONE job: reset exactly that job to pending
			// through the same store surface the cluster reclaim path
			// uses (ResetToPending clears the claim columns and retires
			// the attempt's claim_token, audit H5), leaving every other
			// claim — local or remote, expired or live — to its own
			// owner (ReclaimIfStale / ReclaimRemoteStale honor
			// timeout_at; the boot sweep at :2876 owns pre-restart
			// recovery).
			if err := pq.Store().ResetToPending(ctx, job.ID); err != nil {
				return fmt.Errorf("reset job to pending: %w", err)
			}
			return nil
		case queue.StateFailed:
			// bughunt 2026-11-07 dispatcher-queue F-1: routing failed
			// through ResetStaleClaimsAtStartup was a silent no-op -- its
			// UPDATE filters state IN ('claimed','processing'), so a
			// 'failed' row matched nothing, the closure returned nil, and
			// Rehydrate counted the turn resumed on EVERY boot while the
			// job never re-ran (the claim SQL only selects 'pending').
			// Retry is the queue's own failed->pending transition (same
			// path the worker takes), preserves the original job ID, wakes
			// claim waiters, and errors when the row is not in a retryable
			// state -- which Rehydrate then Warns-and-continues instead of
			// silently counting. Jobs exhausted on retry are dead-lettered
			// (row removed); rehydrate then takes its job==nil skip branch
			// and never fabricates a replacement ID.
			if err := pq.Retry(ctx, job.ID); err != nil {
				return fmt.Errorf("retry failed job to pending: %w", err)
			}
			return nil
		default:
			// completed/dead: the queue's own state machine owns the
			// turn's completion (T3 interlock) -- nothing to resume, and
			// the run must NOT count as resumed. Returning an error here
			// routes through Rehydrate's Warn-and-continue so the row is
			// surfaced, never dropped silently.
			//
			// bughunt 2026-11-07 dispatcher-queue F-3: close the journal
			// run HERE. The queue's terminal state is the authoritative
			// close signal (research F4/D2 -- the comment's own
			// citation), but the writer never got the memo: a run whose
			// terminal close write failed, or whose job reached
			// completed/dead without OnRunClose ever firing, stayed open
			// forever. PruneClosed deletes only turns WITH a run_closed
			// row, and OpenRuns re-lists these rows on EVERY boot —
			// permanent re-walk plus an unprunable retention hole that
			// defeated the 7d F6 contract. Writing the close row now
			// moves the run into the prunable set immediately after.
			if cerr := d.components.TurnJournal.CloseRun(ctx, turnID); cerr != nil {
				d.logger.Warn("turn journal: closing terminal-state run failed (retried next boot)",
					"turn_id", turnID, "error", cerr)
			}
			d.logger.Warn("turn journal: open run's job is already terminal at the queue (closed for retention; no resume)",
				"turn_id", turnID,
				"job_id", job.ID,
				"job_state", string(job.State),
			)
			return fmt.Errorf("job %s already %s at the queue (nothing to resume)", job.ID, job.State)
		}
	}

	resumed, rerr := turnjournal.Rehydrate(ctx, d.components.TurnJournal, requeue, d.logger)
	if rerr != nil {
		d.logger.Error("daemon: turn journal rehydrate failed (open runs stay for the next boot)", "error", rerr)
		return 0
	}

	// Boot-time retention (T4): prune closed runs older than the
	// retention const. Failure logs Warn inside and boot continues.
	turnjournal.PruneClosedRuns(ctx, d.components.TurnJournal, d.logger)
	return resumed
}

// shutdownOnce ensures shutdown() is idempotent - safe to call multiple times
// or on error paths during startup when partial initialization occurred.
// NOTE: This is a per-Daemon field (d.shutdownOnce). A previous package-level
// var leaked shutdown state across Daemon instances in the same process, which
// broke test isolation and would prevent any future in-process restart.

func (d *Daemon) shutdown() error {
	// Idempotent guard: skip if already shutting down or stopped
	if !d.shutdownOnce.CompareAndSwap(false, true) {
		return nil
	}

	d.logger.Info("daemon: shutting down")
	d.status.Store(models.StatusStopping)

	// Cancel the run-scoped lifecycle context FIRST so background
	// goroutines (the stalled-executing sweep ticker) exit before their
	// plan store and bus are torn down below (bughunt L7).
	if d.runCancel != nil {
		d.runCancel()
	}

	// Stop accepting new jobs, then drain running jobs up to the drain
	// timeout (daemon.shutdown's drain_timeout_s if requested, else the
	// configured shutdown timeout).
	// loop-economics/06-doctor-lifecycle shutdown sequence:
	// stop-accepting -> drain -> close listeners/WS -> persist state -> exit 0.
	drain := time.Duration(d.drainOverride.Load())
	if drain <= 0 {
		drain = d.config.ShutdownTimeout
	}
	d.logger.Info("daemon: draining running jobs", "timeout", drain.String())
	DrainRunningJobs(context.Background(), func(ctx context.Context) (int, error) {
		if d.components != nil && d.components.Queue != nil {
			stats, err := d.components.Queue.Stats(ctx)
			if err != nil {
				return 0, err
			}
			return stats.ByState["claimed"] + stats.ByState["processing"], nil
		}
		return 0, nil
	}, drain)

	// Publish shutdown event
	msg, _ := models.NewBusMessage(models.MessageTypeEvent, "daemon", map[string]any{
		"event": "stopping",
	})
	d.bus.Publish("daemon.stopping", msg)

	// Create shutdown context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), d.config.ShutdownTimeout)
	defer cancel()

	// Stop HTTP server
	if d.httpServer != nil {
		if err := d.httpServer.Shutdown(ctx); err != nil {
			d.logger.Error("HTTP server shutdown error", "error", err)
		}
	}

	// Stop metrics collector
	if d.metricsCollector != nil {
		d.metricsCollector.Shutdown()
	}

	// LLM usage-store drain (issue #226 / bughunt B-01+B-03): recordUsageStore
	// fires the llm_calls ledger write from a fire-and-forget goroutine that
	// outlives the request context. A record still in flight when the daemon
	// stops would otherwise be dropped when metrics.db closes below. Wait up
	// to a hard 2s ceiling — enough for a healthy insert, never enough to
	// stall shutdown — BEFORE the stores stop (B-01: the block used to run
	// AFTER d.metricsStore.Close(), which made it inert — every in-flight
	// insert had already failed with "sql: database is closed"). The fan-out
	// covers the main client, the ProviderManager's chatters, AND every
	// auxiliary client (classifier, summarizer, transcript-summarizer,
	// extract, memory-model, planner, critic, hostile-critic, voice
	// supervisor chatter — B-03: each holds its own usageWG writing to the
	// SAME metrics.db). Best-effort: leftovers are logged, never fatal.
	// Nil-safe and free when nothing is in flight.
	if d.components != nil {
		d.drainLLMUsageStores()
	}

	if d.metricsStore != nil {
		d.metricsStore.Close()
	}

	// Stop plan handler and close plan store
	if d.planHandler != nil {
		d.planHandler.Stop()
	}
	if d.planStore != nil {
		if err := d.planStore.Close(); err != nil {
			d.logger.Error("Plan store close error", "error", err)
		}
	}

	// Session teardown sweep (session-affinity leaf 06): synchronous,
	// budget-bounded (TeardownTimeout * min(8, len(sessions))) release of
	// every remembered session endpoint BEFORE the runtimes stop — an
	// erase after StopAll would hit a dead llama-server. Best-effort by
	// contract: errors are logged inside the sweep, never block shutdown.
	if d.components != nil && d.components.TeardownCoordinator != nil {
		d.components.TeardownCoordinator.ShutdownSweep(ctx)
		d.logger.Info("session teardown sweep complete")
	}

	// Stop local LLM runtimes
	if d.components != nil && d.components.ContainerManager != nil {
		if err := d.components.ContainerManager.StopAll(ctx); err != nil {
			d.logger.Error("Failed to stop LLM runtimes", "error", err)
		}
	}

	// Kanban sidecar stop (kanban-board 04/04): graceful SIGTERM group to
	// the supervised meept-kanban child BEFORE the RPC socket closes below,
	// so the gateway drains while its backend is still answering. No-op
	// when the sidecar was never enabled (byte-identical shutdown).
	d.stopKanbanSidecar(ctx)

	// Kanban live-stack stop (07/01): projector unsubscribe + drain +
	// join, reconcile unbind, AFTER the sidecar is down so no gateway
	// request races the teardown, BEFORE the components' stores close.
	// No-op when the subsystem was never enabled.
	d.stopKanban()

	// Stop agent components first
	if d.components != nil {
		// Autonomous goal round driver loop joins here (before the
		// components stop tears the scheduler down under it).
		d.components.StopGoalRoundDriverLoop()
		if err := d.components.Stop(ctx); err != nil {
			d.logger.Error("daemon: agent component shutdown errors", "error", err)
		}
	}

	// Stop registry components (RPC server, etc.)
	if err := d.registry.StopAll(ctx); err != nil {
		d.logger.Error("daemon: shutdown errors", "error", err)
	}

	// Stop task collector last. Its db.Close() can block if another
	// connection to the same SQLite DB (metrics.db) is still open.
	// By this point, metricsStore is already closed and all components
	// are stopped, so the DB should be exclusively owned by the collector.
	if d.taskCollector != nil {
		d.taskCollector.Shutdown()
	}

	// Close message bus
	d.bus.Close()

	d.status.Store(models.StatusStopped)
	d.logger.Info("daemon: stopped")
	return nil
}

// drainLLMUsageStores fans the issue #226 shutdown drain out to EVERY
// LLMClient/LLMProvider-shaped component holding a usage store
// (bughunt B-03): the main chat client, the ProviderManager (which fans
// out to all of its managed chatters itself), and every auxiliary client
// built by createAuxiliaryLLMClientWithResolver — classifier,
// summarizer, transcript-summarizer, extract, memory-model, planner,
// critic, hostile-critic — plus the voice supervisor chatter client
// when one was retained (the voice wiring resolves it once at wire time
// through the same createAuxiliaryLLMClientWithResolver path; clients
// created lazily per-call resolve through the classifier chain above).
// Each waits for its own in-flight recordUsageStore goroutines under the
// SAME hard ceiling, so the whole fan-out is bounded once. All drains
// share one ctx: the first consumer to exhaust the ceiling leaves the
// least for the rest, which is the intended bounded shape (worst case is
// still one ceiling, not N). Called BEFORE metricsStore.Close() from
// shutdown (B-01 ordering): after Close, every in-flight insert would
// fail against the closed DB and the drain would be inert.
func (d *Daemon) drainLLMUsageStores() {
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer drainCancel()
	c := d.components
	drains := []llm.UsageStoreDrainer{}
	if c.LLMClient != nil {
		drains = append(drains, c.LLMClient)
	}
	if pm, ok := c.LLMProvider.(llm.UsageStoreDrainer); ok {
		drains = append(drains, pm)
	}
	for _, aux := range []*llm.Client{
		c.ClassifierClient,
		c.SummarizerClient,
		c.TranscriptSummarizerClient,
		c.ExtractClient,
		c.MemoryModelClient,
		c.PlannerModelClient,
		c.CriticModelClient,
		c.HostileCriticModelClient,
		// R2-2 (bughunt 2026-12-04 regression): the voice supervisor's
		// dedicated chatter client resolved at wire time (nil when
		// voice.supervisor_model unset/unresolved - the fallback chain
		// is already covered above).
		voiceSupervisorClient(c),
	} {
		if aux != nil {
			drains = append(drains, aux)
		}
	}
	for _, dr := range drains {
		dr.DrainUsageStores(drainCtx)
	}
}

// voiceSupervisorClient resolves the dedicated voice-supervisor chatter
// client retained on the voice wiring (R2-2, bughunt 2026-12-04). Nil
// when the voice stack is unwired or no dedicated client was resolved.
func voiceSupervisorClient(c *Components) *llm.Client {
	if c == nil || c.Voice == nil {
		return nil
	}
	return c.Voice.SupervisorClient
}

// syncWireGuardConfig generates and applies the WireGuard configuration
// for the cluster mesh based on the current member registry.
func (d *Daemon) syncWireGuardConfig() error {
	wgMgr := d.components.ClusterWireGuard
	cfg := d.components.ClusterConfig
	gitSync := d.components.ClusterGitSync

	if wgMgr == nil || cfg == nil || gitSync == nil {
		return nil
	}

	// Load WireGuard private key from keys directory
	keysDir := filepath.Join(d.config.StateDir, "cluster", "keys")
	privPath := filepath.Join(keysDir, "wg_private.key")
	privKey, err := os.ReadFile(privPath)
	if err != nil {
		return fmt.Errorf("failed to read WireGuard private key: %w", err)
	}

	// Get current members from git
	members, err := gitSync.GetMembers()
	if err != nil {
		return fmt.Errorf("failed to get cluster members: %w", err)
	}

	// Find self in members to get our ClusterIP
	var selfClusterIP string
	for _, m := range members {
		if m.NodeID == cfg.NodeID {
			selfClusterIP = m.ClusterIP
			break
		}
	}
	if selfClusterIP == "" {
		return fmt.Errorf("local node %q not found in cluster members", cfg.NodeID)
	}

	// Build WireGuard config
	wgConfig := &cluster.WireGuardConfig{
		PrivateKey:          string(privKey),
		ClusterIP:           selfClusterIP,
		ListenPort:          cfg.Network.WireGuardPort,
		DNS:                 "8.8.8.8",
		Peers:               make([]cluster.Member, 0, len(members)),
		PersistentKeepalive: "25",
	}

	// Add peers (skip self)
	for _, m := range members {
		if m.NodeID == cfg.NodeID {
			continue // Skip self
		}
		wgConfig.Peers = append(wgConfig.Peers, cluster.Member{
			NodeID:       m.NodeID,
			WireGuardPub: m.WireGuardPub,
			Endpoint:     m.Endpoint,
			ClusterIP:    m.ClusterIP,
		})
	}

	// Apply the config
	if err := wgMgr.ApplyConfig(wgConfig); err != nil {
		return fmt.Errorf("failed to apply WireGuard config: %w", err)
	}

	d.logger.Debug("WireGuard config synced", "peers", len(wgConfig.Peers))
	return nil
}

func (d *Daemon) checkExisting() error {
	data, err := os.ReadFile(d.pidFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read PID file: %w", err)
	}

	pid, err := strconv.Atoi(string(data))
	if err != nil {
		// Invalid PID file, remove it
		os.Remove(d.pidFile)
		return nil //nolint:nilerr // intentional: stale PID cleanup returns nil to allow startup
	}

	// Check if process is running
	if _, err := os.FindProcess(pid); err != nil {
		os.Remove(d.pidFile)
		return nil //nolint:nilerr // intentional: stale PID cleanup returns nil to allow startup
	}

	// Send signal 0 to check if process exists (zombie-aware, issue #267:
	// Signal(0) succeeds on this process's own unreaped zombie — e.g. a
	// daemon SIGKILLed moments ago — which would falsely block re-boot).
	if !sysutil.PIDAlive(pid) {
		os.Remove(d.pidFile)
		return nil //nolint:nilerr // stale PID cleanup returns nil to allow startup
	}

	return fmt.Errorf("daemon already running (PID %d)", pid)
}

// writePIDFile writes the daemon PID atomically: the file is written to a
// temp file in the same directory and renamed over the target. Readers
// (meept status, isDaemonRunning, doctor) therefore never observe a
// partially-written or truncated pidfile during restart.
func (d *Daemon) writePIDFile() error {
	dir := filepath.Dir(d.pidFile)
	tmp, err := os.CreateTemp(dir, ".meept.pid-*")
	if err != nil {
		return fmt.Errorf("create pidfile temp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			os.Remove(tmpName) // no-op after successful rename
		}
	}()

	if _, err := tmp.WriteString(strconv.Itoa(os.Getpid())); err != nil {
		tmp.Close()
		return fmt.Errorf("write pidfile temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync pidfile temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close pidfile temp: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("chmod pidfile temp: %w", err)
	}
	if err := os.Rename(tmpName, d.pidFile); err != nil {
		return fmt.Errorf("rename pidfile: %w", err)
	}
	tmpName = "" // renamed into place; defer must not remove it
	return nil
}

func (d *Daemon) removePIDFile() {
	os.Remove(d.pidFile)
}

// agentEventAdapter wraps an *agent.EventEmitter to satisfy the
// metrics.TypedEventEmitter interface, bridging the two packages' separate
// type definitions (both AgentEventType and AgentEvent are string-based
// mirrors defined independently to avoid import cycles).
type agentEventAdapter struct {
	inner *agent.EventEmitter
}

// convertEventData converts agent event data types to their metrics package
// mirrors so that the collector's type assertions work correctly.
func convertEventData(data agent.AgentEventData) any {
	switch d := data.(type) {
	case agent.AfterProviderResponseData:
		return metrics.AfterProviderResponseData{
			ModelID:        d.ModelID,
			StatusCode:     d.StatusCode,
			ResponseTokens: d.ResponseTokens,
			Latency:        d.Latency,
			Cached:         d.Cached,
			Error:          d.Error,
		}
	case agent.TurnEndData:
		return metrics.TurnEndData{
			TurnNumber:     d.TurnNumber,
			HadToolCalls:   d.HadToolCalls,
			ToolCallCount:  d.ToolCallCount,
			ResponseTokens: d.ResponseTokens,
			StoppedBy:      d.StoppedBy,
		}
	case agent.SessionEndData:
		return metrics.SessionEndData{
			SessionID:   d.SessionID,
			Outcome:     d.Outcome,
			Duration:    d.Duration,
			TotalTokens: d.TotalTokens,
			TotalIter:   d.TotalIter,
			Error:       d.Error,
		}
	case agent.ToolExecutionStartData:
		return metrics.ToolExecutionStartData{
			ToolCallID: d.ToolCallID,
			ToolName:   d.ToolName,
			Arguments:  d.Arguments,
		}
	case agent.ToolExecutionEndData:
		return metrics.ToolExecutionEndData{
			ToolCallID:  d.ToolCallID,
			ToolName:    d.ToolName,
			Success:     d.Success,
			Result:      d.Result,
			Error:       d.Error,
			Cached:      d.Cached,
			Duration:    d.Duration,
			Blocked:     d.Blocked,
			BlockReason: d.BlockReason,
			// Leaf 01 (llm-hop-tracing): trace/span correlation and the
			// shape-only argument fingerprints ride through the adapter so
			// daemon-side metrics consumers see the same hop identity the
			// raw-topic trace producer decodes.
			TraceID:        d.TraceID,
			SpanID:         d.SpanID,
			ArgumentsKeys:  d.ArgumentsKeys,
			ArgumentsBytes: d.ArgumentsBytes,
		}
	default:
		return data
	}
}

func (a agentEventAdapter) On(eventType metrics.AgentEventType, name string, listener func(context.Context, metrics.AgentEvent)) {
	a.inner.On(agent.AgentEventType(eventType), name, func(ctx context.Context, event agent.AgentEvent) {
		listener(ctx, metrics.AgentEvent{
			Type:           metrics.AgentEventType(event.Type),
			Timestamp:      event.Timestamp,
			AgentID:        event.AgentID,
			ConversationID: event.ConversationID,
			Iteration:      event.Iteration,
			Data:           convertEventData(event.Data),
		})
	})
}

func (a agentEventAdapter) OnAsync(eventType metrics.AgentEventType, name string, listener func(context.Context, metrics.AgentEvent)) {
	a.inner.OnAsync(agent.AgentEventType(eventType), name, func(ctx context.Context, event agent.AgentEvent) {
		listener(ctx, metrics.AgentEvent{
			Type:           metrics.AgentEventType(event.Type),
			Timestamp:      event.Timestamp,
			AgentID:        event.AgentID,
			ConversationID: event.ConversationID,
			Iteration:      event.Iteration,
			Data:           convertEventData(event.Data),
		})
	})
}

// reloadConfig reloads configuration from disk and applies changes.
// Currently supports reloading MCP server configuration.
func (d *Daemon) reloadConfig(ctx context.Context) error {
	d.logger.Info("daemon: reloading configuration")

	// Reload full configuration from disk
	newCfg, err := config.LoadDefault()
	if err != nil {
		d.logger.Warn("daemon: failed to reload config, keeping existing", "error", err)
		// Continue with MCP reload using existing config
		newCfg = d.fullConfig
	} else {
		d.fullConfig = newCfg
	}

	// HI-3 (issue #263): re-arm the tool registry's execution timeouts
	// from the freshly loaded [tools] section. Without this the boot-time
	// budget stays live after every reload and operator timeout tweaks
	// need a restart. Atomicity: the arming setters and the per-call
	// budget resolution share the registry's mutex, so a live execution
	// either sees the old or the new budget whole — see
	// armToolRegistryTimeouts.
	if d.components != nil {
		armToolRegistryTimeouts(d.components.ToolRegistry, newCfg)
	}

	// Reload MCP configuration if MCP is enabled
	if d.components != nil && d.components.MCPManager != nil && newCfg.MCP.Enabled {
		mcpCfg, err := config.LoadMCPConfig(newCfg.MCP.ConfigFile)
		if err != nil {
			d.logger.Error("daemon: failed to load MCP config during reload", "error", err)
			return err
		}

		if err := d.components.MCPManager.Reload(ctx, mcpCfg.Servers); err != nil {
			d.logger.Error("daemon: MCP reload failed", "error", err)
			return err
		}

		// Re-register MCP tools with the tool registry
		// First, unregister old MCP tools (those with "." in name indicating server.tool format)
		for _, name := range d.components.ToolRegistry.Names() {
			if strings.Contains(name, ".") {
				if err := d.components.ToolRegistry.Unregister(name); err != nil {
					d.logger.Debug("daemon: failed to unregister old MCP tool", "name", name, "error", err)
				}
			}
		}

		// Register new MCP tools
		registerMCPTools(d.components.ToolRegistry, d.components.MCPManager, newMCPSanitizer(d.components.SecurityOrchestrator), d.logger)
	}

	// models.json5 hot reload (issue #598): re-apply the effective models
	// config to every live LLM runtime consumer (resolver alias/model
	// tables, ProviderManager pool, auxiliary clients, llama-swap routing).
	// Best-effort: a failure logs and leaves the load-order reload path
	// intact (the caller's reload still publishes daemon.reloaded).
	if err := d.ReloadModelsConfig(ctx); err != nil {
		d.logger.Warn("daemon: models config reload failed; LLM consumers keep previous config", "error", err)
	}

	// llama-swap regen (C6): re-run Generate + Write from the current
	// on-disk configs. The writer's identical-bytes skip keeps an unchanged
	// config from churning llama-swap's --watch-config; changed bytes make
	// the proxy reload itself. Best-effort: failures log, never fail the
	// reload. No-op when the feature is off (ShouldUseLlamaSwap false).
	d.regenerateLlamaSwapConfig()

	// Publish reload event
	msg, _ := models.NewBusMessage(models.MessageTypeEvent, "daemon", map[string]any{
		"event": "reloaded",
	})
	d.bus.Publish("daemon.reloaded", msg)

	d.logger.Info("daemon: configuration reloaded successfully")
	return nil
}

// Status returns the current daemon status.
func (d *Daemon) Status() models.DaemonStatus {
	if v := d.status.Load(); v != nil {
		return v.(models.DaemonStatus)
	}
	return models.StatusStopped
}

// Info returns daemon information.
func (d *Daemon) Info() *models.DaemonInfo {
	return &models.DaemonInfo{
		PID:       os.Getpid(),
		Status:    d.Status(),
		StartTime: d.startTime,
		Version:   "0.2.0-go",
		Socket:    d.config.SocketPath,
	}
}

// Bus returns the message bus.
func (d *Daemon) Bus() *bus.MessageBus {
	return d.bus
}

// Registry returns the component registry.
func (d *Daemon) Registry() *registry.Registry {
	return d.registry
}

// RPC returns the RPC server.
func (d *Daemon) RPC() *rpc.Server {
	return d.rpc
}

// Components returns the agent components.
func (d *Daemon) Components() *Components {
	return d.components
}

// metricsStoreWrapper adapts *metrics.Store to implement the MetricsService interface.
type metricsStoreWrapper struct {
	store *metrics.Store
}

// metricsStoreWrapper must also satisfy the live-metrics usage provider so the
// daemon can hand the same instance to http.WithMetricsUsageProvider. Compile
// time proof: if the signature drifts, the build fails here.
var _ http.ModelAgentUsageProvider = (*metricsStoreWrapper)(nil)

// SessionCacheStats forwards the C1 per-session cache stats to the HTTP
// live-metrics cache block (context-engineering leaf 01-02).
func (w *metricsStoreWrapper) SessionCacheStats(sessionID string) (metrics.CacheStats, bool) {
	return w.store.SessionCacheStats(sessionID)
}

func (w *metricsStoreWrapper) GetLiveMetrics() (*metrics.LiveMetricsSnapshot, error) {
	return w.store.GetLiveMetrics()
}

func (w *metricsStoreWrapper) GetHistoricalMetrics(ctx context.Context, from, to time.Time, resolution string) ([]metrics.MetricPoint, error) {
	return w.store.GetHistoricalMetrics(ctx, from, to, resolution)
}

// PlanUsageRollup forwards the per-plan usage rollup (plans-projects-
// overview leaf 01) to the same store, honoring --state-dir. Proven by the
// http.ModelAgentUsageProvider compile-time assert above.
func (w *metricsStoreWrapper) PlanUsageRollup(ctx context.Context, refs []metrics.PlanRef, days int) (*metrics.UsageRollup, error) {
	return w.store.PlanUsageRollup(ctx, refs, days)
}

func (w *metricsStoreWrapper) SubscribeMetrics() (_ <-chan *metrics.LiveMetricsSnapshot, _ func()) {
	return w.store.SubscribeMetrics()
}

// ModelUsageSince reports model usage over [since, now) from the daemon's
// metrics store. Nil-guarded so the wrapper degrades to an empty result rather
// than panicking when no store is attached.
func (w *metricsStoreWrapper) ModelUsageSince(ctx context.Context, since time.Time) ([]metrics.ModelUsage, error) {
	if w == nil || w.store == nil {
		return []metrics.ModelUsage{}, nil
	}
	return w.store.ModelUsageSince(ctx, since)
}

// AgentUsageSince reports agent usage over [since, now) from the daemon's
// metrics store. Nil-guarded like ModelUsageSince.
func (w *metricsStoreWrapper) AgentUsageSince(ctx context.Context, since time.Time) ([]metrics.AgentUsage, error) {
	if w == nil || w.store == nil {
		return []metrics.AgentUsage{}, nil
	}
	return w.store.AgentUsageSince(ctx, since)
}

// QueryReviewVerdicts reports review-verdict aggregates (model-rating-metrics-
// plan C2/C5) from the daemon's metrics store, implementing
// http.ReviewVerdictProvider. Nil-guarded like the usage methods.
func (w *metricsStoreWrapper) QueryReviewVerdicts(q metrics.ReviewVerdictQuery) ([]metrics.ReviewVerdictRow, error) {
	if w == nil || w.store == nil {
		return []metrics.ReviewVerdictRow{}, nil
	}
	return w.store.QueryReviewVerdicts(q)
}

// QueryReviewVerdictBreakdown reports the per-(reviewed model, category)
// breakdown from the daemon's metrics store, implementing
// http.ReviewVerdictBreakdownProvider for the group_by=model_category mode.
// Nil-guarded like QueryReviewVerdicts.
func (w *metricsStoreWrapper) QueryReviewVerdictBreakdown(since time.Time) ([]metrics.ReviewVerdictBreakdownRow, error) {
	if w == nil || w.store == nil {
		return []metrics.ReviewVerdictBreakdownRow{}, nil
	}
	return w.store.QueryReviewVerdictBreakdown(since)
}

// QueryReviewVerdictModelAgentBreakdown reports the per-(reviewed model,
// executing agent) L6 breakdown from the daemon's metrics store,
// implementing the http endpoint's reviewVerdictModelAgentProvider seam
// for the group_by=agent mode. Nil-guarded like QueryReviewVerdicts.
func (w *metricsStoreWrapper) QueryReviewVerdictModelAgentBreakdown(since time.Time) ([]metrics.ReviewVerdictBreakdownRow, error) {
	if w == nil || w.store == nil {
		return []metrics.ReviewVerdictBreakdownRow{}, nil
	}
	return w.store.QueryReviewVerdictModelAgentBreakdown(since)
}

// metricsStoreWrapper must also satisfy the tool-schema provider so the
// daemon can hand the same instance to http.WithToolSchemaProvider
// (session-fidelity C-C3). Compile-time proof: a signature drift fails here.
var _ http.ToolSchemaProvider = (*metricsStoreWrapper)(nil)

// GetToolSchemaBlob forwards the tool-schema blob read to the daemon's
// metrics store, implementing http.ToolSchemaProvider. Nil-guarded like the
// review-verdict forwards.
func (w *metricsStoreWrapper) GetToolSchemaBlob(hash string) (*metrics.ToolSchemaBlob, error) {
	if w == nil || w.store == nil {
		return nil, nil
	}
	return w.store.GetToolSchemaBlob(hash)
}

// metricsStoreWrapper must also satisfy the review-verdict provider so the
// daemon can hand the same instance to http.WithReviewVerdictProvider.
var _ http.ReviewVerdictProvider = (*metricsStoreWrapper)(nil)

// runtimeMetricsAdapter adapts metrics.Store to implement llm.MetricsRecorder.
type runtimeMetricsAdapter struct {
	store *metrics.Store
}

func (a *runtimeMetricsAdapter) RecordRuntimeHealth(providerID string, healthy bool) {
	if a.store == nil {
		return
	}
	val := 0.0
	if healthy {
		val = 1.0
	}
	a.store.Record("runtime.healthy", val, map[string]string{
		"provider": providerID,
	})
}

func (a *runtimeMetricsAdapter) RecordRuntimeSpawn(providerID string, duration time.Duration, success bool) {
	if a.store == nil {
		return
	}
	tags := map[string]string{"provider": providerID}
	a.store.Record("runtime.spawn.duration", duration.Seconds(), tags)
	if success {
		a.store.Record("runtime.spawn.success", 1, tags)
	} else {
		a.store.Record("runtime.spawn.failure", 1, tags)
	}
}

func (a *runtimeMetricsAdapter) RecordRuntimeRestart(providerID string, attempt int, success bool) {
	if a.store == nil {
		return
	}
	tags := map[string]string{
		"provider": providerID,
	}
	a.store.Record("runtime.restart.attempts", float64(attempt), tags)
	if success {
		a.store.Record("runtime.restart.success", 1, tags)
	} else {
		a.store.Record("runtime.restart.failure", 1, tags)
	}
}

// nil-safe accessors extract fields from *Components, returning nil when
// components itself is nil.  This prevents typed-nil interface values from
// reaching service constructors (see CLAUDE.md typed-nil guard pattern).

func nilSafeAgentRegistry(c *Components) *agent.AgentRegistry {
	if c == nil {
		return nil
	}
	return c.AgentRegistry
}

func nilSafeQueue(c *Components) queue.Queue {
	if c == nil {
		return nil
	}
	return c.Queue
}

func nilSafeMemoryManager(c *Components) *memory.Manager {
	if c == nil {
		return nil
	}
	return c.MemoryManager
}

func nilSafeTaskRegistry(c *Components) *task.Registry {
	if c == nil {
		return nil
	}
	return c.TaskRegistry
}

func nilSafeSessionStore(c *Components) session.Store {
	if c == nil {
		return nil
	}
	return c.SessionStore
}

func nilSafeWorkerPool(c *Components) *worker.Pool {
	if c == nil {
		return nil
	}
	return c.WorkerPool
}

func nilSafeSkillRegistry(c *Components) *skills.Registry {
	if c == nil {
		return nil
	}
	return c.SkillRegistry
}

func nilSafeSkillExecutor(c *Components) *skills.Executor {
	if c == nil {
		return nil
	}
	return c.SkillExecutor
}

func nilSafeSelfImprove(c *Components) *selfimprove.Controller {
	if c == nil {
		return nil
	}
	return c.SelfImproveCtrl
}

func nilSafeTokenCache(c *Components) *llm.TokenCacheCoordinator {
	if c == nil {
		return nil
	}
	return c.TokenCache
}

func nilSafeSecurityChecker(c *Components) *security.PermissionChecker {
	if c == nil {
		return nil
	}
	return c.SecurityChecker
}

func nilSafeScheduler(c *Components) *scheduler.Scheduler {
	if c == nil {
		return nil
	}
	return c.Scheduler
}

func nilSafeTemplateRegistry(c *Components) *templates.Registry {
	if c == nil {
		return nil
	}
	return c.TemplateRegistry
}

func nilSafeRuntimeManager(c *Components) *llm.RuntimeManager {
	if c == nil {
		return nil
	}
	return c.ContainerManager
}

func nilSafeProjectManager(c *Components) *project.ProjectManager {
	if c == nil {
		return nil
	}
	return c.ProjectManager
}

// nilSafeEvolverPlanManager returns the evolver-DEDICATED sink PlanManager
// (or nil when unavailable) for the HTTP PlanService sink fallback (L6).
func nilSafeEvolverPlanManager(c *Components) *plan.PlanManager {
	if c == nil {
		return nil
	}
	return c.EvolverPlanManager
}

// nilSafeEvolverPlanStore returns the evolver sink plan store (or nil when
// unavailable) for the HTTP PlanService sink fallback (L6). The return type
// is the INTERFACE plan.PlanStore, not the concrete *plan.SQLiteStore: a
// nil concrete boxed into the interface field is non-nil, defeats every
// != nil guard downstream, and GET /api/v1/plans panics (F-NEW-1). The
// concrete-nil check at this wiring seam yields a TRUE interface nil
// (internal/daemon/AGENTS.md typed-nil rule).
func nilSafeEvolverPlanStore(c *Components) plan.PlanStore {
	if c == nil || c.EvolverPlanStore == nil {
		return nil
	}
	return c.EvolverPlanStore
}

func nilSafeCalendarClient(c *Components) *calendar.Client {
	if c == nil {
		return nil
	}
	return c.CalendarClient
}

// nilSafeEmployeeManagerAdapter wraps the Components.EmployeeManager in an
// employeeServiceAdapter that satisfies services.EmployeeManager. Returns nil
// when Components or EmployeeManager is nil so NewRegistry skips EmployeeService.
func nilSafeEmployeeManagerAdapter(c *Components) services.EmployeeManager {
	if c == nil || c.EmployeeManager == nil {
		return nil
	}
	return employeeServiceAdapter{m: c.EmployeeManager}
}

// taskCreatorAdapter adapts task.Registry to implement plan.TaskCreator.
// It bridges the plan system's task creation needs with the existing task
// subsystem, allowing plans to synthesize tasks during approval.
type taskCreatorAdapter struct {
	registry *task.Registry
}

// Compile-time pin (bughunt H4): the PRODUCTION adapter must satisfy the
// stalled-executing sweep's read seam. Before GetTask was added this
// assertion was impossible, and the m.taskCreator.(TaskLookup) check in
// SweepStalledExecuting silently failed for every real plan manager.
var _ plan.TaskLookup = (*taskCreatorAdapter)(nil)

// Compile-time pin (issue #272 producer wiring): the PRODUCTION adapter must
// satisfy the TaskInheritanceSetter seam so Synthesize can stamp every phase
// child task with the parent task edge the dep-cascade blocked producer
// reads (ListPendingDependents).
var _ plan.TaskInheritanceSetter = (*taskCreatorAdapter)(nil)

func newTaskCreatorAdapter(registry *task.Registry) *taskCreatorAdapter {
	return &taskCreatorAdapter{registry: registry}
}

// NewTaskCreatorAdapter exposes the real daemon task-creator adapter over a
// task registry. It exists so production-wiring pin tests can drive the
// actual *taskCreatorAdapter (never a hand-rolled double) and prove the
// TaskLookup seam is live in production.
func NewTaskCreatorAdapter(registry *task.Registry) plan.TaskCreator {
	return newTaskCreatorAdapter(registry)
}

func (a *taskCreatorAdapter) CreateTask(ctx context.Context, name, description string) (*task.Task, error) {
	return a.registry.Create(ctx, name, description)
}

// GetTask implements plan.TaskLookup (the stalled-executing sweep's read
// seam): the sweep needs to ask whether the synthesized parent task is
// missing or terminal-failed. Without this method the production adapter
// silently failed the m.taskCreator.(TaskLookup) assertion in
// plan.(*PlanManager).SweepStalledExecuting, so the "missing parent" and
// "parent failed" arms could only ever be driven by a test double that
// declared GetTask itself. Delegate straight to the registry's read API —
// the same Registry.Get used for every other task read in this package — and
// return a clear error on a nil registry (typed-nil guard: the adapter itself
// may be non-nil while its registry is absent).
func (a *taskCreatorAdapter) GetTask(ctx context.Context, taskID string) (*task.Task, error) {
	if a == nil || a.registry == nil {
		return nil, fmt.Errorf("task creator: no task registry configured for GetTask(%s): %w", taskID, task.ErrTaskNotFound)
	}
	return a.registry.Get(ctx, taskID)
}

// SetGoalID forwards the plan system's TaskGoalSetter seam onto the registry
// (goal-completion C3): synthesized tasks inherit the plan's goal.
func (a *taskCreatorAdapter) SetGoalID(ctx context.Context, taskID, goalID string) error {
	return a.registry.SetGoalID(ctx, taskID, goalID)
}

// SetInheritedFrom forwards the plan system's TaskInheritanceSetter seam onto
// the registry (issue #272 producer wiring): synthesized phase child tasks
// get the task→task dependency edge pointing at their parent task, so the
// dep-cascade blocked producer can park them when the parent fails or is
// rejected.
func (a *taskCreatorAdapter) SetInheritedFrom(ctx context.Context, childTaskID, parentTaskID string) error {
	return a.registry.SetInheritedFrom(ctx, childTaskID, parentTaskID)
}

func (a *taskCreatorAdapter) CreateTaskStep(ctx context.Context, taskID, description string, sequence int) (*task.TaskStep, error) {
	step := task.NewTaskStep(taskID, description, sequence)
	if err := a.registry.StepStore().Create(step); err != nil {
		return nil, err
	}
	return step, nil
}

func (a *taskCreatorAdapter) UpdateTaskStep(_ context.Context, step *task.TaskStep) error {
	return a.registry.StepStore().Update(step)
}

func (a *taskCreatorAdapter) LinkSession(ctx context.Context, taskID, sessionID string) error {
	return a.registry.LinkSession(ctx, taskID, sessionID)
}

func (a *taskCreatorAdapter) SetTaskJobCount(ctx context.Context, taskID string, count int) error {
	t, err := a.registry.Get(ctx, taskID)
	if err != nil || t == nil {
		return err
	}
	t.TotalJobs = count
	return a.registry.Update(ctx, t)
}

// CancelTask forwards the plan system's TaskCanceller seam onto the registry
// (leaf 06 T2, audit F8): CancelPlan's cascade reaches live parent/child
// tasks through the existing task-cancel machinery.
func (a *taskCreatorAdapter) CancelTask(ctx context.Context, taskID, reason string) error {
	return a.registry.CancelTask(ctx, taskID, reason)
}

func (a *taskCreatorAdapter) ScheduleSteps(ctx context.Context, taskID string) error {
	// Promote ready steps (root steps with no deps) to StepReady.
	if _, err := a.registry.StepStore().PromoteReadySteps(taskID); err != nil {
		return fmt.Errorf("promote ready steps: %w", err)
	}
	// Publish orchestrator.schedule so the tactical planner picks up the task.
	msg, err := models.NewBusMessage(models.MessageTypeEvent, "plan-manager", map[string]any{
		"task_id": taskID,
	})
	if err != nil {
		return fmt.Errorf("create schedule bus message: %w", err)
	}
	a.registry.PublishExternal("orchestrator.schedule", msg)
	return nil
}
