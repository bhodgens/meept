package daemon

// Phase B stage extractions, leaf B09: stage S21 (reflection engine, RepoMap
// generator, per-session AgentLoop manager + its worker pool, ChatHandler /
// Dispatcher session wiring, turn-start working-directory binding and the
// per-session fence factories) and stage S22 (agent job processor with its
// With* chain, the APPEND-ONLY distill registration, the worker pool, the
// scheduler with its job dependencies, instruction-scheduler wiring, HALO
// trace analysis, and the deferred scheduler tool registration).
//
// REGISTRATION / WIRING ORDER IS A CONTRACT in this file. S21 runs after the
// multi-agent stage (S19) so c.Orchestrator, c.Dispatcher and c.ChatHandler
// already exist, and its per-session loop-manager wiring must stay AFTER every
// c.AgentLoop.Set* call and AFTER SessionStore + ProjectManager construction.
// S22 must stay AFTER S21 (the job processor wraps c.AgentLoop, which S21 has
// finished configuring) and BEFORE the web-server / Telegram stages, because
// instruction scheduling, trace-analysis registration and the scheduler tool
// provider all require c.Scheduler to exist first and to be registered before
// Scheduler.Start. The tree-01-L3 distill registration block inside S22 is
// APPEND-ONLY: it sits immediately after the With* chain and immediately
// before c.JobProcessor is handed to the worker pool; do not move it relative
// to either, and add siblings as separate blocks.
//
// Both stages are guard-carrying: every stage body keeps its own `if` guards
// exactly as they evaluated inline in NewComponents, on the same cfg/c values.

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/lint"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/repomap"
	"github.com/bhodgens/meept/internal/scheduler"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/toolprov"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/worker"
	"github.com/bhodgens/meept/pkg/security"
)

// stageS21ReflectionFences initializes the reflection engine (auto-lint/test
// fixing), the RepoMap context-enrichment generator, the per-session
// AgentLoop manager and its backing worker pool, and then wires the resulting
// session-scoped loop resolution onto every lane that creates a loop: the
// single-agent ChatHandler, the Dispatcher dispatch path, and the manager
// itself (which the voice and employee clone lanes use). It finishes by
// binding the turn-start working directory and installing the per-session
// fence factories on all three sites.
//
// budgetTracker is taken because the single-agent ChatHandler construction
// site inside this stage passes it to SetBudget for the async dispatch
// pre-check (issues 0022/0039). Every other dependency is read from c, which
// at this point in boot already carries the S19 wiring.
//
// Failure policy: unchanged from the inline original -- a failed RepoMap
// generator construction is a WARN and leaves c.RepoMapGen nil; nothing here
// returns an error to the caller.
func stageS21ReflectionFences(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, budgetTracker *llm.Budget) {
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
		// C6 (leaf 03/01): [scheduler] default_permission rides the handler
		// (delivery-time resolution only — never retro-applied to stored
		// rows, master A1 R13).
		c.ChatHandler.SetSchedulerDefaultPermission(cfg.Scheduler.EffectiveDefaultPermission())
	}
	// Wire the per-session fence factory onto the ChatHandler so each
	// session-scoped loop gets its OWN fence instance rooted at the
	// session's working directory and honors the per-session --nofence
	// override (agent-groups leaf 01: replaces the retired shared-
	// checker SetFenceController wiring, whose per-session RootPath
	// mutation raced concurrent sessions).
	if c.ChatHandler != nil && cfg.Security.FenceEnabled {
		fenceAllowRead := cfg.Security.FenceAllowRead
		scratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(cfg), c.ProjectManager)
		c.ChatHandler.SetSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			// Issue #157: mint through agent.NewSessionFenceStage so the
			// per-session FenceStage carries the #138 jail narrowing
			// (in-jail short-circuits the allowlist; out-of-jail is
			// refused even if AllowRead admits it). This replaces the
			// retired per-tool fenceChecker wiring that left the jail
			// dead in production.
			//
			// 20261221-worktree-hygiene T3: the mint resolves the FULL
			// [C2] extra-root chain — hygiene scratch roots, the big
			// scratch root, and the repo scratch (override when the
			// project store knows one, else <rootPath>/.scratch) — on top
			// of the session scratch dir, so the jail admits the whole
			// ruled root set.
			return agent.NewSessionFenceExtraStage(rootPath, fenceAllowRead, noFence, sessionID, scratchResolver.ExtraRoots(sessionID, rootPath), logger)
		})
		// [C3] unbound writes-only jail (20261221-worktree-hygiene ruling
		// 4): a chat turn resolving NO working directory gets its writes
		// jailed against the scratch roots (session scratch + hygiene
		// roots; no repo scratch — there is no project path). The
		// underlying checker is minted at the MeeptHome scratch DATA root
		// (<home>/scratch — always resolvable: MeeptHome is $MEEPT_HOME,
		// else $HOME/.meept, else CWD-relative .meept), NOT at
		// cfg.Daemon.DefaultWorkingDir: that field is empty by default,
		// NewFenceChecker with an empty root sets valid=false, and every
		// check then returned "fence: misconfigured" — the unbound jail
		// refused EVERYTHING, including sanctioned scratch writes (review
		// deleg_dab1e423 task-2 finding 1). <home>/scratch is the tree the
		// jail admits, so the ordinary read surface anchors there too; the
		// unbound stage narrows only the write surface. A misconfigured
		// mint (unresolvable home) = nil = legacy unfenced posture.
		// Nothing to jail against (no roots armed) = nil likewise.
		c.ChatHandler.SetUnboundFenceArm(func(sessionID string) *security.PermissionChecker {
			extraRoots := scratchResolver.ExtraRoots(sessionID, "")
			if len(extraRoots) == 0 {
				return nil
			}
			base := unboundFenceBaseChecker(filepath.Join(config.MeeptHome(), "scratch"), fenceAllowRead, logger)
			if base == nil {
				return nil
			}
			return agent.ComposeUnboundFence(c.AgentLoop.Security(), func() intsecurity.JailedFenceChecker { return base }, sessionID, extraRoots)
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
		dispatchScratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(cfg), c.ProjectManager)
		c.Dispatcher.SetSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			// Issue #157: same re-homed mint as the ChatHandler site —
			// the session FenceStage carries the #138 jail narrowing.
			// 20261221-worktree-hygiene T3: full [C2] root chain (see the
			// ChatHandler site for the rationale).
			return agent.NewSessionFenceExtraStage(rootPath, fenceAllowRead, noFence, sessionID, dispatchScratchResolver.ExtraRoots(sessionID, rootPath), logger)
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
		mgrScratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(cfg), c.ProjectManager)
		c.AgentLoopManager.SetSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			// 20261221-worktree-hygiene T3: full [C2] root chain.
			return agent.NewSessionFenceExtraStage(rootPath, fenceAllowRead, noFence, sessionID, mgrScratchResolver.ExtraRoots(sessionID, rootPath), logger)
		})
	}
}

// hygieneCfgForFence snapshots the [hygiene] config block for the fence
// factories (20261221-worktree-hygiene T3). A nil Config or a zero block
// yields nil — sessionExtraRoots then returns the session scratch plus the
// derived repo scratch only, the pre-T3 posture.
func hygieneCfgForFence(cfg *config.Config) *config.HygieneConfig {
	if cfg == nil {
		return nil
	}
	h := cfg.Hygiene
	return &h
}

// unboundFenceBaseChecker mints the [C3] unbound jail's underlying fence
// checker at the given root (production: the MeeptHome scratch data root,
// <home>/scratch — always resolvable, see the SetUnboundFenceArm comment).
// Returns nil when the mint is MISCONFIGURED (root does not validate —
// NewFenceChecker sets valid=false and every check would return
// "fence: misconfigured", refusing even sanctioned scratch writes), so the
// caller falls back to the legacy unfenced posture. NewFenceChecker never
// returns a nil checker, so the old `if base == nil` guard was dead code
// (review deleg_dab1e423 task-2 finding 1) — Valid() is the real predicate.
func unboundFenceBaseChecker(root string, allowRead []string, logger *slog.Logger) *intsecurity.FenceChecker {
	base := intsecurity.NewFenceChecker(intsecurity.FenceConfig{
		Enabled:   true,
		RootPath:  root,
		AllowRead: allowRead,
	}, logger)
	if !base.Valid() {
		if logger != nil {
			logger.Warn("unbound fence base checker misconfigured; falling back to the unfenced posture",
				"root", root)
		}
		return nil
	}
	return base
}

// stageS22JobProcessor builds the job processor that drives the agent loop for
// queued step jobs, conditionally arming the per-session fence factory, the
// bus (quota surfacing and tool-evidence envelopes), the orchestrator (per
// phase worktree consumption), the agent registry, the session store, the task
// store and the turn-journal hooks. It then hands the processor to the worker
// pool, constructs the scheduler with its job dependencies (shell guard,
// per-job session fence, memory optimizer, learning consolidation),
// wires the instruction scheduler, registers the HALO trace-analysis job and
// finally registers the deferred scheduler tools through the tool-provider
// seam.
//
// The block marked BEGIN/END tree-01-L3 distill worker registration is
// APPEND-ONLY: the registration site is contended, so siblings are added as
// separate blocks next to it, never merged into it, and it must stay between
// the With* chain and the worker-pool construction so the pool sees the
// router when L0 is enabled.
//
// jobGuardPermTable and jobGuardShellTool come from the tool-registration
// stage (S18): the scheduler's execution-time shell guard reuses the SAME
// declarative permission table and monthly risk classifier as
// agent-dispatched shell calls. All three trailing params are nil-safe.
//
// Failure policy: unchanged from the inline original -- a worker-pool or
// scheduler construction failure is a WARN and leaves the corresponding
// component nil; nothing here returns an error to the caller.
func stageS22JobProcessor(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, taskStore *task.Store, jobGuardPermTable *intsecurity.PermissionTable, jobGuardShellTool *builtin.ShellExecuteTool) {
	// Create job processor that uses the agent loop (with optional multi-agent registry)
	jobProc := NewAgentJobProcessor(c.AgentLoop, logger)
	// Issue #137: the step-job lane arms the same #138 session jail as the
	// chat/dispatch lanes (three-site rule → four: the step loops are what
	// the bench regression tasks run on). Same mint, same gate.
	if cfg.Security.FenceEnabled {
		jobFenceAllowRead := cfg.Security.FenceAllowRead
		jobScratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(cfg), c.ProjectManager)
		jobProc.WithSessionFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
			// 20261221-worktree-hygiene T3: full [C2] root chain (same
			// rationale as the ChatHandler S21 site).
			return agent.NewSessionFenceExtraStage(rootPath, jobFenceAllowRead, noFence, sessionID, jobScratchResolver.ExtraRoots(sessionID, rootPath), logger)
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
			schedScratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(cfg), c.ProjectManager)
			jobDeps.FenceFactory = func(sessionRoot string) scheduler.JobFence {
				if strings.TrimSpace(sessionRoot) == "" {
					return nil // unresolvable root → legacy posture (the seam also refuses empty)
				}
				// 20261221-worktree-hygiene T3: full [C2] root chain. The
				// scheduler lane passes an empty session id (no session
				// scratch root), so the chain here is the config roots
				// plus the derived repo scratch.
				return agent.NewSessionFenceExtraStage(sessionRoot, fenceAllowRead, false, "", schedScratchResolver.ExtraRoots("", sessionRoot), logger)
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

	// C2 SessionMinter wiring (leaf 01-delivery-targets/02): agent jobs with
	// delivery targets (session/new_once/new) mint their backing conversation
	// through this seam. Built locally over Components.SessionStore (the
	// services registry in Run is not reachable from here); origin stamping
	// and DetectionContext persistence ride SessionService. The session is
	// left UNBOUND (no SetProjectManager) — dsh parity mints are unbound too.
	// Typed-nil guard: only call SetSessionMinter with a non-nil adapter, and
	// only when the store exists (repo typed-nil rule, AGENTS.md).
	if c.Scheduler != nil && c.SessionStore != nil {
		if minter := newSchedulerSessionMinter(c.SessionStore); minter != nil {
			c.Scheduler.SetSessionMinter(minter)
			logger.Debug("scheduler: C2 session minter wired")
		}
	}
}

// schedulerSessionMinter adapts scheduler.SessionMinter (C2) onto
// services.SessionService.CreateSession. Minted sessions always stamp
// Origin "daemon"; Title -> session Name; WorkspaceCwd -> DetectionContext
// (persisted by the service). MintOptions.Preset has no SessionService
// surface today — store-and-pass per master A1 R16, no session-schema change.
type schedulerSessionMinter struct {
	svc   *services.SessionService
	store session.Store
}

func newSchedulerSessionMinter(store session.Store) *schedulerSessionMinter {
	if store == nil {
		return nil
	}
	return &schedulerSessionMinter{svc: services.NewSessionService(store), store: store}
}

// CompleteSession implements scheduler.SessionCompleter (C-G1): a per-run
// scheduled session is closed with end_reason=cron_complete after delivery.
func (m *schedulerSessionMinter) CompleteSession(ctx context.Context, sessionID string) error {
	if m == nil || m.store == nil || sessionID == "" {
		return nil
	}
	return m.store.SetEndReason(ctx, sessionID, session.EndReasonCronComplete)
}

func (m *schedulerSessionMinter) MintSession(ctx context.Context, opts scheduler.MintOptions) (string, error) {
	req := services.CreateSessionRequest{
		Name:   opts.Title,
		Origin: session.OriginDaemon,
	}
	if opts.Cwd != "" {
		req.DetectionContext = &session.DetectionContext{CWD: opts.Cwd}
	}
	sess, err := m.svc.CreateSession(ctx, req)
	if err != nil {
		return "", err
	}
	if sess == nil {
		return "", fmt.Errorf("session minter: CreateSession returned a nil session")
	}
	return sess.ID, nil
}
