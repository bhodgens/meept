package daemon

// Phase B stage extractions, leaf B10: stage S23 (web server construction with
// its fail-closed bearer-key path, Telegram bot wiring, bot persistence) and
// stage S24 (employee framework, inter-agent messaging fallback, situational
// awareness, dsh-convergence provider wiring, employee ledger).
//
// REGISTRATION / WIRING ORDER IS A CONTRACT in this file. S23 runs after the
// job-processor stage (S22) so c.Scheduler exists for the web jobs lister, and
// after the multi-agent stage (S19) so c.AgentRegistry and c.ContainerManager
// are live for the agent / runtime listers. S24 must stay AFTER S23: the
// employee layer reuses c.BotManager/c.BotStore built by S23's bot-persistence
// block, and the awareness block reads c.EmployeeManager before the ledger
// block. Every block in S24 sits between the bot stage and the voice sidecar
// stage in the constructor, and the voice sidecar consumes c.momentRendererFor,
// c.EmployeeManager and c.EmployeeLedger -- do not reorder across it.
//
// S23 is the one boot stage in this campaign that CAN FAIL: the web-server
// block carries an inline error path (a crypto/rand failure must not produce an
// empty bearer secret), so the stage returns error and the caller converts it
// to (nil, err) at the original boot position, unwrapped.
//
// The dsh-convergence provider wiring (goal / delegate / plan-mode) sits
// between the awareness block and the ledger block in the original body; it
// stays inside S24 so the cut is contiguous and its position is unchanged.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/comm/telegram"
	"github.com/bhodgens/meept/internal/comm/web"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/weather"
)

// stageS23WebTelegramBots constructs the web server (when [web].enabled), the
// Telegram bot (when [telegram].enabled) and the bot persistence layer (when
// bots OR employees are enabled -- the employee layer reuses bot.Manager /
// bot.Store for execution and storage).
//
// Failure policy: unchanged from the inline original -- the ONLY error that
// escapes is the web-server random-secret-key generation failure, which must
// abort startup rather than run the API behind an empty bearer key. A failed
// Telegram bot construction and a failed bot store / database open are logged
// and leave the corresponding component nil; they never fail boot.
func stageS23WebTelegramBots(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) error {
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
				return fmt.Errorf("web: generate random secret key: %w", err)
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
	return nil
}

// stageS24EmployeeFramework initializes the employee layer on top of the bot
// framework: the manager with its constitution / goal / audit stores, the
// inter-agent message store (in-gate wiring over the shared DB or the employees
// dir) plus the daemon-data-dir fallback that keeps send_agent_message / inbox
// registered for plain agent sessions, the employee bus publisher and the
// critical-finding subscriber, situational awareness (moment provider, shared
// lat/lon weather cache, daystate feeds, template-loop renderer), the
// dsh-convergence provider wiring that needs the employee manager live, and the
// employee ledger with its tool surface and integrity job.
//
// Every failure inside is non-fatal by construction (logged WARN / ERROR, the
// affected component stays nil and everything downstream no-ops off absence),
// so the stage returns nothing.
//
// ctx is the constructor's boot context, passed through to
// employee.NewManagerFromConfig; the critical-finding subscriber rides c.ctx,
// the lifecycle context the daemon cancels on Stop.
func stageS24EmployeeFramework(ctx context.Context, c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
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
}
