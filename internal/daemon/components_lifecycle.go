package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/toolprov"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/pkg/security"
)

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
	// The ONE exception is the root [tools] timeout knobs (issue #263):
	// the registry's Set/SetDefaultToolTimeout setters are safe to call
	// live, so a changed main config re-arms the HI-3 budget in place —
	// no restart — while every other section still needs the restart.
	syncer.RegisterReloadHook("meept.json5", func(commitHash string) error {
		logger.Info("config sync: meept.json5 changed on disk; daemon restart required for full effect",
			"commit", commitHash)
		if c.ToolRegistry == nil {
			logger.Debug("config sync: meept.json5 changed but ToolRegistry is nil; skipping timeout re-arm")
			return nil
		}
		cfg, err := config.LoadDefault()
		if err != nil {
			return fmt.Errorf("reload meept.json5 [tools] timeouts: %w", err)
		}
		armToolRegistryTimeouts(c.ToolRegistry, cfg)
		logger.Info("config sync: re-armed tool registry timeouts from meept.json5 [tools]",
			"commit", commitHash,
			"default_timeout_secs", cfg.Tools.DefaultTimeoutSecs,
			"timeouts", len(cfg.Tools.Timeouts))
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

	// Start sessions.db aging maintenance (session-fidelity C-H3): boot
	// Recover always; when session.aging.enabled, a periodic ticker runs
	// Recover + Rollover + VacuumHot every interval_hours. Same lifecycle
	// contract as the spill sweep; stopped before SessionStore.Close().
	c.startSessionAging()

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
					executorScratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(c.Config), c.ProjectManager)
					executor.(*agentLoopBotExecutorAdapter).WithEmployeeFenceFactory(
						func(rootPath string, noFence bool, sessionID string) security.FenceStage {
							// 20261221-worktree-hygiene T3: full [C2] root
							// chain (same rationale as the ChatHandler
							// S21 site).
							return agent.NewSessionFenceExtraStage(rootPath, executorFenceAllowRead, noFence, sessionID, executorScratchResolver.ExtraRoots(sessionID, rootPath), c.Logger)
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
		if store, ok := c.SessionStore.(sessionGetter); ok {
			c.Dispatcher.SetGoalAnchor(newGoalAnchorAdapter(
				store,
				c.EmployeeGoalStore,
				managerEmployeeSource{m: c.EmployeeManager},
				c.Logger.With("component", "goal-anchor"),
			))
			c.Logger.Info("chat-path goal anchor wired to dispatcher")
		} else {
			c.Logger.Warn("goal anchor unavailable: session store lacks session lookup capability")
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

	// Close the tool idempotency store AFTER the agent loop/executor have
	// stopped (mirrors the effects-ledger ordering). Flag-off never
	// opened it. Rows stay on disk: completed outcomes keep replaying
	// across restarts -- keep, never drop.
	if c.ToolIdempotency != nil {
		if err := c.ToolIdempotency.CloseStore(); err != nil {
			c.Logger.Error("Failed to close tool idempotency store", "error", err)
		} else {
			c.Logger.Info("Tool idempotency store closed")
		}
		c.ToolIdempotency = nil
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

	// Stop the session aging maintenance ticker BEFORE SessionStore.Close:
	// a tick that fires into a closed store would error, and stop waits for
	// the goroutine to exit (lifecycle ctx cancellation above unblocked it).
	c.stopSessionAging()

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

	// Close discovered-model metadata store (issue #599).
	if c.ModelMetadataStore != nil {
		if err := c.ModelMetadataStore.Close(); err != nil {
			c.Logger.Error("Failed to close model metadata store", "error", err)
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

	// Release the n8n promotion handles (leaf 09): join the sweeper loop,
	// close the registry SQLite handle, drop the client's idle pool.
	// Nil-safe on every [n8n]-disabled boot (all fields nil).
	c.stopN8nPromotion()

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
