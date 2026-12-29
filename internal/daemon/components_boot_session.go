package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B06): the SQLite session store with its
// persistence policy and session-affinity teardown wiring, the parked-turn /
// turn-journal / effects-ledger stores plus the centralized execution gate,
// and the session handler / embedding worker / project manager block. Each
// body is the original block verbatim -- same statements, same order, same
// error semantics -- so boot behaviour is unchanged. The S12 stage keeps its
// inline refusal path (HI-2 finding B): a failed SQLite store open returns an
// error from the stage instead of downgrading to an in-memory store, and the
// caller returns (nil, err) at the same boot position.

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/auditlog"
	bkpkg "github.com/bhodgens/meept/internal/backup"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory/vector"
	"github.com/bhodgens/meept/internal/project"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
	"github.com/bhodgens/meept/internal/storage"
	"github.com/bhodgens/meept/internal/toolprov"
)

// sessionDBProvider is the DB-handle capability the projection cache needs
// from the selected session store. Both *session.SQLiteStore and the
// archive.ArchivedStore facade satisfy it (the facade exposes the hot handle).
type sessionDBProvider interface {
	DB() *sql.DB
}

// stageS12SessionStore opens the SQLite session store with the embedder's
// dimension (the vec0 schema must match the live embedding size) and the
// configured busy timeout, wires the gossip publisher, the projection registry
// + session projection + storage-record-change publisher, and installs the
// session-affinity teardown chain (primary->conversation identity resolver,
// shared activity tracker, idle reaper, provider-manager activity feed) off the
// store's lifecycle hook.
//
// Failure policy: if the SQLite store cannot be built and persistence was
// requested, this stage RETURNS AN ERROR instead of falling back in memory.
func stageS12SessionStore(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, embedder vector.Provider) error {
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
			return fmt.Errorf("session store (SQLite) at %s failed to open: %w — refusing to boot with a non-durable in-memory session store; fix the path or set daemon.allow_in_memory=true", sessionsDB, err)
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
		c.SessionHotStore = sessionStore

		// [session.aging] boot wiring (session-fidelity C-H3 / master GC10):
		// construct the archive Manager + ArchivedStore facade over the hot
		// SQLite store. archive_dir defaults to <data_dir>/archive. A failure
		// here never breaks boot: the daemon keeps serving the hot store and
		// logs the reason.
		agingCfg := cfg.Session.Aging
		archiveDir := agingCfg.ResolveArchiveDir(cfg.Daemon.DataDir)
		archiveOpts := archive.Options{
			GraceDays:             agingCfg.GraceDays,
			ColdGraceDays:         agingCfg.ColdGraceDays,
			KeepHotDays:           agingCfg.KeepHotDays,
			NeverArchiveHot:       agingCfg.EffectiveNeverArchiveHot(),
			RollTogether:          agingCfg.EffectiveRollTogether(),
			PruneInsteadOfArchive: agingCfg.PruneInsteadOfArchive,
			AutoThaw:              agingCfg.AutoThaw,
			SearchArchives:        agingCfg.SearchArchives,
		}
		var selectedStore session.Store = sessionStore
		c.SessionAgingConfig = agingCfg
		if mgr, mgrErr := archive.NewManagerWithOptions(sessionStore, archiveDir, archiveOpts); mgrErr != nil {
			logger.Warn("session aging archive manager unavailable; serving hot session store only",
				"archive_dir", archiveDir, "error", mgrErr)
		} else if facade, facadeErr := archive.NewArchivedStore(sessionStore, mgr, archiveOpts); facadeErr != nil {
			logger.Warn("session aging archived-store facade unavailable; serving hot session store only",
				"archive_dir", archiveDir, "error", facadeErr)
		} else {
			c.SessionArchive = mgr
			c.SessionArchiveDir = archiveDir
			selectedStore = facade
			logger.Info("session aging archive store wired",
				"archive_dir", archiveDir,
				"enabled", agingCfg.Enabled,
				"grace_days", agingCfg.GraceDays,
				"cold_grace_days", agingCfg.ColdGraceDays,
				"keep_hot_days", archiveOpts.KeepHotDays,
				"never_archive_hot", archiveOpts.NeverArchiveHot,
				"roll_together", archiveOpts.RollTogether,
				"prune_instead_of_archive", archiveOpts.PruneInsteadOfArchive,
				"auto_thaw", agingCfg.AutoThaw,
				"search_archives", agingCfg.SearchArchives,
				"interval_hours", agingCfg.IntervalHours)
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
		//
		// The projection cache consumes the store's DB() capability
		// (ArchivedStore exposes the hot handle) instead of a concrete
		// *SQLiteStore assertion.
		if msgBus != nil {
			if dbProvider, ok := selectedStore.(sessionDBProvider); ok {
				if cache, cacheErr := session.NewSessionProjectionCache(dbProvider.DB()); cacheErr == nil {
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
			} else {
				logger.Warn("session store lacks DB() capability; projections unwired", "store", fmt.Sprintf("%T", selectedStore))
			}
			sessionStore.SetStorageEventEmitter(storage.NewChangeEmitter(msgBus))
		} else {
			logger.Warn("no message bus; session projections + storage events unwired")
		}
		c.SessionStore = selectedStore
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
		storeHook := teardownStoreHook{
			coordinator: coordinator,
			tracker:     activityTracker,
			// Coalescing slot for the async auto-project sweep: at most one
			// sweep in flight, so a burst of archive/delete events cannot
			// pile up git-shelling goroutines.
			sweepSlots: make(chan struct{}, 1),
		}
		// AUTO-PROJECT cleanup tie-in (project-model proposal §2.4):
		// archive/delete events sweep orphaned auto-minted projects.
		// Wired only when the auto root is armed (opt-in feature).
		if c.ProjectManager != nil && c.ProjectManager.AutoProjectRootWired() {
			storeHook.autoProjectSweeper = c.ProjectManager
			storeHook.autoProjectReferencer = c.autoProjectReferencer
		}
		c.SessionStore.SetLifecycleHook(storeHook)
		// The tracker is SHARED with the LLM call path: the
		// ProviderManager feed (SetSessionActivityCallback below) records
		// every successful scoped LLM call here, and the reaper reads the
		// same data. A tracker fed by nothing would make idle reaping
		// dormant (leaf 05 wiring note).
		idleReaper := session.NewIdleReaper(activityTracker, storeHook, logger.With("component", "idle-reaper"))
		idleReaper.SetIdleRelease(cfg.LLM.SessionAffinity.IdleRelease)
		// C-G1 end_reason writer: idle_reap recorded on sessions newly idle.
		idleReaper.SetEndReasonStore(c.SessionStore)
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
	return nil
}

// stageS13ParksJournal opens the durable side-channel stores that keep parked
// chat turns, journaled steps, and claimed external effects across restarts
// (parks.db, turnjournal.db, effects.db). Posture per store (HI-2 matrix,
// issue #268): parks.db and turnjournal.db are durable-REQUIRED -- a silent
// in-memory fallback there breaks the checkpoint story (#257-259) and the
// rehydrate pipeline under a flag that ships ON by default -- so a failed
// open REFUSES boot naming the path and the daemon.allow_in_memory escape
// hatch (same contract as the session-store stage). With the opt-in set,
// boot continues degraded: ERROR log + DegradedPersistence surfaced on every
// status payload. effects.db stays best-effort (nil ledger keeps the legacy
// unclaimed path; not in scope for #268) -- the stage then wires the effects
// ledger into push + backup-push idempotency and arms the centralized
// execution gate (G1 security scan, G2 audit chain, G3 effects reservation,
// G4 fail-closed) on the tool registry. It returns the rule-engine handle
// (nil when the engine failed to build, the legacy ungated posture) because
// registerBuiltinTools consumes it many stages later.
func stageS13ParksJournal(c *Components, cfg *config.Config, logger *slog.Logger) (*intsecurity.Engine, error) {
	// Parked-turn persistence (durability for D9 universal parking):
	// quota/throttle-parked chat turns and goal-loop episodes survive
	// daemon restarts via a dedicated parks.db. Deliberately NOT the
	// session store's handle: the parker writes from resume goroutines,
	// and a separate WAL database keeps lock contention off the chat
	// hot path. Durable-REQUIRED (HI-2 matrix, #268): a memory-only
	// parker silently drops every parked turn and gate checkpoint at
	// shutdown, so a failed open refuses boot by default;
	// daemon.allow_in_memory=true is the explicit degraded opt-in.
	parksDB := filepath.Join(cfg.Daemon.DataDir, "parks.db")
	parkStore, parkStoreErr := agent.NewSQLiteParkStore(parksDB, logger.With("component", "park-store"))
	if parkStoreErr != nil {
		if !cfg.Daemon.AllowInMemory {
			logger.Error("Failed to create park store; refusing to boot on a silent memory-only fallback",
				"parks_db", parksDB,
				"error", parkStoreErr,
				"hint", "fix the store path/permissions, or set daemon.allow_in_memory=true to boot degraded with memory-only parkers (parked turns and gate checkpoints will NOT survive restart)",
			)
			return nil, fmt.Errorf("park store (SQLite) at %s failed to open: %w — refusing to boot with parked turns memory-only; fix the path or set daemon.allow_in_memory=true", parksDB, parkStoreErr)
		}
		logger.Error("Failed to create park store; booting DEGRADED memory-only (daemon.allow_in_memory=true; parked turns and gate checkpoints will NOT survive restarts)",
			"parks_db", parksDB, "error", parkStoreErr)
		c.DegradedPersistence = true
		if c.StatusHandler != nil {
			c.StatusHandler.degradedPersistence = true
		}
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
	// beside parks.db. Durable-REQUIRED (HI-2 matrix, #268): the flag
	// ships ON by default (ruling #259 seed 3b), so a silent disable
	// turns an explicit durability promise into finding-L-class silent
	// data loss. Flag OFF never opens the file and logs exactly one
	// Info line; a failed open refuses boot by default, with
	// daemon.allow_memory=true (shared escape hatch) keeping the old
	// best-effort disable but LOUD: ERROR log + DegradedPersistence.
	if cfg.Daemon.TurnJournalEnabled {
		turnJournalDB := filepath.Join(cfg.Daemon.DataDir, "turnjournal.db")
		turnJournal, tjErr := turnjournal.NewSQLiteJournal(turnJournalDB, logger.With("component", "turn-journal"))
		if tjErr != nil {
			if !cfg.Daemon.AllowInMemory {
				logger.Error("Failed to create turn journal; refusing to boot on a silent journal disable",
					"turnjournal_db", turnJournalDB,
					"error", tjErr,
					"hint", "fix the store path/permissions, set daemon.turn_journal_enabled=false to opt out deliberately, or set daemon.allow_in_memory=true to boot degraded with the journal disabled (turns will NOT be journaled and resume falls back to full-step re-runs)",
				)
				return nil, fmt.Errorf("turn journal (SQLite) at %s failed to open: %w — refusing to boot with daemon.turn_journal_enabled silently ineffective; fix the path, opt out via daemon.turn_journal_enabled=false, or set daemon.allow_in_memory=true", turnJournalDB, tjErr)
			}
			logger.Error("Failed to create turn journal; booting DEGRADED with journaling disabled (daemon.allow_in_memory=true; turns will NOT be journaled)",
				"turnjournal_db", turnJournalDB, "error", tjErr)
			c.DegradedPersistence = true
			if c.StatusHandler != nil {
				c.StatusHandler.degradedPersistence = true
			}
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

	// Tool-call idempotency store (issue #298 first slice, #298 slice 1):
	// durable dedupe of side-effecting tool calls over a dedicated
	// tool_idempotency.db. Flag OFF (the default,
	// docs/agents/opt-in-defaults.md) never opens the file and logs
	// exactly one Info line; a failed open logs Warn and disables (the
	// executor's nil layer keeps legacy behavior). The handle rides the
	// components so stageS07AgentLoop wires it onto the loop's executor
	// and stopComponents closes it after the pipeline stops.
	if cfg.Tools.Idempotency.Enabled {
		idemDB := filepath.Join(cfg.Daemon.DataDir, "tool_idempotency.db")
		idemStore, idemErr := agent.NewSQLiteIdempotencyStore(idemDB, logger.With("component", "tool-idempotency"))
		if idemErr != nil {
			logger.Warn("Failed to create tool idempotency store -- retried tool calls will NOT be deduped",
				"error", idemErr)
		} else {
			c.ToolIdempotency = agent.NewToolIdempotency(idemStore, agent.ToolIdempotencyConfig{
				LeaseSeconds: cfg.Tools.Idempotency.LeaseSeconds,
			}, logger.With("component", "tool-idempotency"))
		}
	} else {
		logger.Info("tool idempotency disabled (tools.idempotency.enabled=false)")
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
	return securityEngine, nil
}

// stageS14SessionHandler builds the session handler (summarizer, branch
// manager, refresher), mirrors the session store / refresher / branch manager
// onto the agent loop, starts the session embedding worker, and constructs the
// project manager with its session-create project resolver.
func stageS14SessionHandler(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, embedder vector.Provider) {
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
		var recents *project.RecentsStore
		degraded := false
		if projErr != nil {
			logger.Warn("Failed to create project store", "error", projErr)
			// Degraded persistence (mirrors the session-store posture
			// above): boot on the in-memory project store rather than
			// dropping the project binding + scratch-override lanes
			// entirely. Projects and their scratch overrides do NOT
			// survive the restart (per-install state, ruling 3a — a
			// restart re-reads the same local DB once it is healthy).
			// The manager is still constructed and wired below so the
			// project.* RPC handlers register and scratch overrides work
			// for this boot.
			memStore, memErr := project.NewMemoryStore(logger)
			if memErr != nil {
				logger.Error("In-memory project store fallback failed; project binding + scratch overrides disabled this boot", "error", memErr)
				projStore = nil
			} else {
				projStore = memStore
				degraded = true
				logger.Warn("project store degraded: in-memory; projects + scratch overrides will NOT survive restart")
			}
		} else {
			// Create a direct connection for recents queries
			{
				recentsDB, rerr := sql.Open("sqlite", projDBPath+"?cache=shared&_pragma=foreign_keys(1)") // modernc _pragma form (bughunt 2026-11-07)
				if rerr == nil {
					recentsDB.SetMaxOpenConns(1)
					recents = project.NewRecentsStore(recentsDB)
				}
			}
		}

		if projStore != nil {
			pm := project.NewProjectManager(projStore, recents, cfg.Projects, logger.With("component", "project-manager"))
			// Issue #318: thread hygiene.worktree_root through the
			// ProjectsConfig carrier so CreateWorktree resolves its
			// worktrees dir from config when set (the knob's only reader).
			if cfg.Hygiene.WorktreeRoot != "" {
				pm.SetWorktreeRoot(cfg.Hygiene.WorktreeRoot)
			}
			c.ProjectManager = pm
			// Wire the RPC session handler to the project manager so
			// session.create binds like the services path: explicit
			// project_id, else the client's detection-context CWD resolved
			// into a project, else UNBOUND. Projects are scoped per session --
			// the handler never consults the global active project.
			if c.SessionHandler != nil {
				c.SessionHandler.SetProjectResolver(sessionProjectResolver{pm: pm})
			}
			// Finding A-1: session.import resolves an untrusted document's
			// binding fields against the daemon's stores instead of
			// persisting them verbatim. The wiring is armed at the END of
			// NewComponents (every store it consults — projects, users,
			// employees, goals — must exist first); an unwired store refuses
			// every non-empty binding field, so that arming is what makes a
			// legitimate import possible.
			// Wire session store into project manager for bulk path updates on rename.
			if c.SessionStore != nil {
				pm.SetSessionStore(c.SessionStore)
				// Finding M-6: the store's boot git-identity backfill merges
				// duplicate projects and records each merge as a durable alias
				// (sessions live in another database, so the merge cannot
				// repoint them). Replay the aliases now that the session store
				// is wired, so no session keeps a dangling project_id.
				if n, merr := pm.RepointMergedProjectSessions(context.Background()); merr != nil {
					logger.Warn("project-merge session repoint failed", "error", merr)
				} else if n > 0 {
					logger.Info("sessions repointed off merged projects", "sessions", n)
				}
				// Boot backfill (C-B2): copy project GitRoot/Branch into
				// legacy bound sessions whose detection_context lacks the
				// git fields. Idempotent (second boot is a 0-row no-op);
				// best-effort so a failure never blocks boot.
				backfillSvc := services.NewSessionService(c.SessionStore)
				backfillSvc.SetProjectManager(pm)
				if n, berr := backfillSvc.BackfillSessionGitContext(context.Background()); berr != nil {
					logger.Warn("session git context backfill failed", "error", berr)
				} else if n > 0 {
					logger.Info("session git context backfilled", "updated", n)
				}
			}
			// AUTO-PROJECT MINT (project-model proposal §2): opt-in
			// auto-binding of UNBOUND sessions. Root default is the
			// DAEMON-HOME auto-projects dir (cfg.Daemon.DataDir — the
			// ~/.meept/MEEPT_HOME-rooted data dir), never repo-relative:
			// an UNBOUND session has no repo context by definition
			// (proposal §2.1). sessions.auto_project_root overrides.
			if cfg.Session.AutoProject == "on" {
				autoRoot := cfg.Session.AutoProjectRoot
				if autoRoot == "" {
					autoRoot = filepath.Join(cfg.Daemon.DataDir, "auto-projects")
				}
				resolver := sessionProjectResolver{pm: pm}
				c.SessionHandler.SetAutoProject(cfg.Session.AutoProject, autoRoot, resolver.listAutoProjectCandidates)
				pm.SetAutoProjectRoot(autoRoot)
				// Post-sweep cleanup (C-B2): when SweepAutoProjects
				// deletes an auto-minted project, clear dangling
				// session project references so no session keeps
				// pointing at a dead project id. Best-effort hook:
				// package project cannot import package session.
				if c.SessionStore != nil {
					if clearer, ok := c.SessionStore.(session.ProjectRefClearer); ok && clearer != nil {
						pm.SetAutoProjectRemovedHook(func(hctx context.Context, projectID string) error {
							_, cerr := clearer.ClearProjectRef(hctx, projectID)
							return cerr
						})
					}
				}
				logger.Info("Auto-project minting enabled for unbound sessions",
					"root", autoRoot,
				)
			}
			logger.Info("Project manager initialized",
				"base_dir", cfg.Projects.BaseDir,
				"auto_detect", cfg.Projects.AutoDetect,
			)

			// Clean up orphaned worktrees from previous runs. Only on the
			// healthy path: the in-memory store has no disk DB to reconcile.
			if !degraded && cfg.Projects.CleanupOrphanedWorktrees {
				if cleaned, cleanErr := projStore.CleanupOrphanedWorktrees(context.Background()); cleanErr != nil {
					logger.Warn("Failed to cleanup orphaned worktrees", "error", cleanErr)
				} else if cleaned > 0 {
					logger.Info("Cleaned up orphaned worktrees", "count", cleaned)
				}
			}
		}
	}
}
