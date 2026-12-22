package daemon

// Stage functions carved out of NewComponents (plan 20261220-godfiles,
// 03-components, Phase B leaf B05): the shadow/notification wiring, the
// status + memory stack, and the distributed-memory/cluster block. Each body
// is the original block verbatim -- same statements, same order, same error
// semantics -- so boot behaviour is unchanged. S09 hands no handle past the
// stage boundary; S10 reads the shared budget tracker and embedder built by
// the earlier stages; S11 keeps its inline failure path (multiuser enabled
// with a broken users store) and reports it as an error, which the caller
// returns as (nil, err) at the same boot position.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	authpkg "github.com/bhodgens/meept/internal/auth"
	bkpkg "github.com/bhodgens/meept/internal/backup"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/memory/memvid"
	memsync "github.com/bhodgens/meept/internal/memory/sync"
	"github.com/bhodgens/meept/internal/memory/vector"
	"github.com/bhodgens/meept/internal/services"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/pkg/models"
)

// stageS09ShadowNotify wires the shadow hot-swap callback (the baked model ref
// becomes the agent loop's persistent override), the desktop notification
// emitter with its rate-limit/Do-Not-Disturb config, the push service and its
// channel registry (HTTP + Slack approval), the quota notifier, the bot
// context, the proactive notification bot stack, the MCP security-alert
// channel, and the tiered progress synthesizer.
func stageS09ShadowNotify(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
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
}

// stageS10StatusMemory builds the status handler (carrying the shared budget
// tracker), the vector shard manager, the memory manager with its handler,
// fact store and epistemic/ambient/bridge/vector-hybrid wiring, the L0 gate
// and knowledge-asset passes, the HTTP + session-lifecycle hooks, the
// user-instruction subsystem with its context injector, and the memvid
// client.
func stageS10StatusMemory(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, budgetTracker *llm.Budget, embedder vector.Provider) {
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
}

// stageS11Cluster builds the distributed memory sync manager, the dual
// (local + gossip) store used for cluster-aware memory routing, and the
// cluster user pooling/users-sync. Its only error path is the hosted-portal
// finding from meept issue #242: with multiuser explicitly enabled a broken
// users store is returned to the caller, which fails component construction
// at the same boot position rather than silently downgrading auth.
func stageS11Cluster(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) error {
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
			// HI-2 matrix, #268: the dual store is best-effort by design
			// (cluster memory routing is opt-in), so this degrades rather
			// than refuses — but LOUDLY: ERROR naming the data dir, and
			// DegradedPersistence so every status surface reports
			// "persistence":"degraded" instead of the old silent Warn.
			logger.Error("Failed to create dual store; booting DEGRADED with cluster memory routing disabled",
				"gossip_data_dir", gossipDataDir,
				"node_id", nodeID,
				"error", err,
				"hint", "fix the path/permissions to restore local.db/gossip.db routing; cluster features will be limited while degraded",
			)
			c.DegradedPersistence = true
			if c.StatusHandler != nil {
				c.StatusHandler.degradedPersistence = true
			}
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
				return fmt.Errorf("multiuser.enabled is set but the users store failed to load (%s): %w", usersFile, sErr)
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
	return nil
}
