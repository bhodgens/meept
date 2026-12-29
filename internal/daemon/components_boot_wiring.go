package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B07): the persistent job queue with its L0 /
// tier-policy / turn-terminal-capture wiring (S15), the task registry with the
// MCP manager (S16), and the pending-changes registry plus the sandbox runtime
// wiring and the PTY manager (S17). Each body is the original block verbatim --
// same statements, same order -- so boot behaviour is unchanged.
//
// ORDERING IS LOAD-BEARING IN THIS FILE, in two places:
//
//   - S15 sits AFTER the persistent queue exists. The L0 distill wiring, the
//     tier-policy engine and the turn-terminal capture path all enqueue
//     through c.Queue; wiring any of them before queue construction silently
//     ran with a nil enqueuer (L0 lines recorded, zero distill jobs ever
//     enqueued -- observed live 2026-10-13).
//   - S17 WRITES the package-global runtimeWireSandboxLater as part of the
//     runtime-manager construction, and registerBuiltinTools (much later in
//     the boot) READS it. The write stays inside the stage, at its original
//     position relative to the pending-changes registry, the EditGuard, the
//     change journal and the PTY manager: hoisting it into NewComponents or
//     reordering it would silently un-wire the sandbox.
//
// Every function here is called by NewComponents in stage order; the stage
// entry points take explicit dependencies and return only what the caller
// still needs.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/pty"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/runtime"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/tools/guard"
	"github.com/bhodgens/meept/internal/tools/mcp"
)

// stageS15JobQueue builds the persistent job queue (hard-claim partition armed
// before any worker polls, queue handler) and then the memory tiers that
// enqueue through it: the L0 raw-conversation distill wiring, the memory-tier
// policy engine (or the standalone working-tier flush when tiers are off), the
// turn-terminal capture subscriber with the recall-outcome drain seam, the
// working-tier ring producer, and the progressive summarizer / KV-rewind lane.
//
// Failure policy: queue creation failure is a WARN (boot continues without a
// queue); the tier-policy engine failure is a WARN too. Nothing here fails
// boot.
func stageS15JobQueue(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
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
}

// stageS16TaskRegistryMCP builds the task registry (task/step stores, handler,
// amendment manager, completion-strict mirror, the llm_calls GoalID resolver
// attached to every client built so far, and interrupt-aware queue claiming)
// and then, when [mcp] is enabled, the MCP manager: server start with the
// issue #166 version-pin refusal routed through c.SecurityNotify, the #167
// update checker, builtin-tool registration through the sanitizer, the health
// monitor, and the startup summary.
//
// Failure policy: a task-registry failure is a WARN; MCP failures are logged
// per server and never fail boot.
func stageS16TaskRegistryMCP(c *Components, ctx context.Context, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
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

		// Session-fidelity C-D1: the llm_calls canonical-session resolver.
		// A conv-* accounting id resolves through the session store to its
		// session-* row; unresolvable conv-* ids record empty (never a
		// conversation id). internal/llm never imports internal/session.
		if c.SessionStore != nil {
			c.llmSessionResolver = func(conversationID string) string {
				if conversationID == "" {
					return ""
				}
				sess := c.SessionStore.GetByConversationID(conversationID)
				if sess == nil || sess.ID == "" {
					return ""
				}
				return sess.ID
			}
			// Session-fidelity C-E3 (leaf 05/03): rewrite legacy
			// conversation-id-keyed session_tasks rows to canonical
			// session ids at boot (idempotent, dedupe-safe).
			migrateTaskSessionLinks(ctx, c.TaskStore, c.SessionStore, logger)
			// Session-fidelity C-E2 (leaf 05/02): task.list include_lineage
			// ancestor walk wired to the session store.
			if c.TaskHandler != nil {
				sessStore := c.SessionStore
				c.TaskHandler.SetLineageResolver(func(ctx context.Context, sessionID string) ([]string, error) {
					return session.LineageSessionIDs(ctx, sessStore, sessionID)
				})
			}
		}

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
					c.attachChatterGoalResolver(entry.Chatter)
				}
			}
		}

		// Session-fidelity C-D1: attach the canonical-session resolver to
		// every client built so far and every ProviderManager chatter
		// (independent of the task-store block above).
		if c.llmSessionResolver != nil {
			c.attachLLMGoalResolver(c.LLMClient,
				c.ClassifierClient, c.SummarizerClient, c.TranscriptSummarizerClient,
				c.ExtractClient, c.MemoryModelClient, c.PlannerModelClient,
				c.CriticModelClient, c.HostileCriticModelClient)
			if pm, ok := c.LLMProvider.(*llm.ProviderManager); ok {
				pm.SetSessionResolver(c.llmSessionResolver)
				if entry := pm.GetPrimaryProvider(); entry != nil {
					llm.AttachSessionResolver(entry.Chatter, c.llmSessionResolver)
				}
			} else if c.LLMProvider != nil {
				llm.AttachSessionResolver(c.LLMProvider, c.llmSessionResolver)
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
}

// stageS17ChangesRuntimeResult hands back the three handles S17 builds that
// later boot code still needs: the pending-changes registry (reused by
// initializeCodeIntel and registerBuiltinTools), the change journal and the
// runtime container manager (both threaded into registerBuiltinTools).
type stageS17ChangesRuntimeResult struct {
	pendingChanges *builtin.PendingChangesRegistry
	changeJournal  *builtin.Journal
	containerMgr   *runtime.ContainerManager
}

// stageS17ChangesRuntime builds the preview/accept workflow registry, arms the
// process-wide EditGuard next to it, opens the change journal, resolves the
// execution backend through buildRuntimeConfig, and creates the PTY manager.
//
// The runtime-manager block WRITES the package-global runtimeWireSandboxLater
// (read later by registerBuiltinTools). That write, and its position relative
// to the other statements in this function, is load-bearing: a
// require_sandbox refusal must reach the shell tool, not degrade to direct
// exec, and the write must happen before registerBuiltinTools runs.
//
// Failure policy: a journal open failure is logged and disables journaling
// only; manager/resolve failures are logged and recorded in the sandbox
// wiring global (fail-closed when the error is ErrSandboxRequired).
func stageS17ChangesRuntime(c *Components, cfg *config.Config, logger *slog.Logger) stageS17ChangesRuntimeResult {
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
	return stageS17ChangesRuntimeResult{
		pendingChanges: pendingChangesRegistry,
		changeJournal:  changeJournal,
		containerMgr:   containerMgr,
	}
}
