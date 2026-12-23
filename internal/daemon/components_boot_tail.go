package daemon

// Phase B stage extraction, leaf B11: stage S25 -- the final block of the
// constructor. It carries the voice sidecar ([voice] block, voice-sidecar leaf
// 14: call manager, registry, dialer, talk loops, supervisor, child proc, text
// server, employee binding, the two Telnyx HTTP routes and the SMS store), the
// weather refresh job, the backup scheduler, the config syncer and the peer
// sync puller.
//
// ORDERING IS A CONTRACT. The voice block is ordered AFTER the loop manager
// (loopTurnRunner clones loops per session), the session store, the employee
// framework (goal holds) and the effects ledger (dial reservation); every field
// captured by WireVoice is assigned before this call (pointer-capture order
// rule). The weather job is ordered after the voice block so c.Voice (and the
// day-state source's lazy call-count dep) is final. Nothing here may move above
// the stages that build the handles it reads.
//
// FAILURE POLICY. This tail joins S23 as a failing boot stage: an ENABLED boot
// with a broken voice config is a FATAL wiring error (answering phones
// half-wired strands live callers), so the stage performs its inline teardown
// and returns the error, and the caller converts it to (nil, err) at the
// original boot position, unwrapped. That inline cleanup is load-bearing and is
// preserved verbatim: on a WireVoice error AND on a degraded (nil) wiring, the
// stage closes the contact-display store it opened and closes c.SMSStore,
// clearing the field, so stopComponents never double-closes and a degraded
// stack owns nothing. Disabled boots (default) skip the whole block entirely --
// zero goroutines, zero sockets. The trailing blocks are non-fatal: a failed
// scheduler/syncer/puller construction is logged and leaves the component nil.

import (
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/auditlog"
	bkpkg "github.com/bhodgens/meept/internal/backup"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/sms"
	"github.com/bhodgens/meept/internal/voice"
	voicetelnyx "github.com/bhodgens/meept/internal/voice/telnyx"
	"github.com/bhodgens/meept/pkg/security"
)

// stageS25VoiceAndSync runs the constructor's final block: the voice sidecar
// wiring, the weather refresh job, the backup scheduler, the config syncer and
// the peer sync puller.
//
// Returns an error only for the fatal voice-wiring failure (see the file
// header); the caller returns (nil, err) at the original boot position. Every
// other construction here is best-effort and leaves its component nil.
func stageS25VoiceAndSync(c *Components, cfg *config.Config, msgBus *bus.MessageBus, logger *slog.Logger, budgetTracker *llm.Budget) error {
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
				voiceScratchResolver := agent.NewScratchRootResolver(hygieneCfgForFence(cfg), c.ProjectManager)
				return func(rootPath string, noFence bool, sessionID string) security.FenceStage {
					// 20261221-worktree-hygiene T3: full [C2] root chain
					// (same rationale as the ChatHandler S21 site).
					return agent.NewSessionFenceExtraStage(rootPath, voiceAllowRead, noFence, sessionID, voiceScratchResolver.ExtraRoots(sessionID, rootPath), logger)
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
			return err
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

	return nil
}
