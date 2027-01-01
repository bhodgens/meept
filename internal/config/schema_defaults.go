package config

import "time"

// DefaultConfig returns a configuration with sane defaults.
func DefaultConfig() *Config {
	// streamReplyDefault is the shipped ON default for voice.stream_reply
	// (branch 02 CT4). A pointer field so an explicit false in JSON5 is
	// distinguishable from absent; DefaultConfig materializes the ON value.
	streamReplyDefault := true
	return &Config{
		Daemon: DaemonConfig{
			SocketPath: "~/.meept/meept.sock",
			PIDFile:    "~/.meept/meept.pid",
			LogLevel:   "INFO",
			DataDir:    "~/.meept",
			// TurnJournalEnabled ships ON since 2026-12-21 (owner
			// ruling, issue #259 seed 3b; the checkpoint spike verdict
			// ADOPT-EXISTING rejected the flag-off posture). Explicit
			// false in user config still disables it.
			TurnJournalEnabled: true,
			Uploads: UploadsConfig{
				Enabled:         true,
				MaxSizeMB:       20,
				AllowedTypes:    []string{"image/png", "image/jpeg", "image/gif", "image/webp"},
				GCRetentionDays: 7,
				GCIntervalHours: 24,
			},
			Verification: VerificationDefaults{
				Enabled:              true,
				MaxFixLoops:          3,
				AutoTriggerThreshold: 3,
			},
			OutputFilters: OutputFiltersConfig{
				// Enabled defaults to TRUE (2026-09-22 decision): the
				// filter stage is part of the shipped validation pipeline.
				// The chain is host-adaptive - an empty filters list
				// resolves to the always-safe content filters plus every
				// script linter whose toolchain exists on this host, so a
				// fresh install without node/python never sees linter
				// rejections caused by a missing binary.
				Enabled:          true,
				MaxPasses:        2,
				MaxFilterRetries: 2,
			},
		},
		Transport: TransportConfig{
			RPC: RPCTransportConfig{
				Enabled:     true,
				SocketPath:  "~/.meept/meept.sock",
				PeerCredLog: true,
				// Leaf 08: a non-empty allowed_uids list means intent,
				// so enforcement ships default-on. Empty list (the
				// default) is unaffected either way.
				EnforceAllowedUIDs: true,
			},
			HTTP: HTTPTransportConfig{
				Enabled: false,
				// Addr intentionally left empty: the empty value is what lets
				// `transport.http.port` take effect through ListenAddr(), and
				// the HTTP server supplies the identical loopback default
				// (127.0.0.1:8081) when both are unset. Seeding it here would
				// silently shadow `port` on every config that omits `addr` —
				// exactly the incident the port alias exists to prevent.
				// Shipped configs (config/meept.json5, gui-connect-setup) set
				// `addr` explicitly.
				RequireAuth: true,
				TLSCertFile: "~/.meept/certs/tls.crt",
				TLSKeyFile:  "~/.meept/certs/tls.key",
			},
		},
		MultiUser: MultiUserConfig{
			Enabled:   false,
			UsersFile: "~/.meept/users.json5",
		},
		Hermes: HermesConfig{
			Enabled:        false,
			BaseURL:        "http://127.0.0.1:8642",
			APIKeyEnv:      "HERMES_API_SERVER_KEY",
			TimeoutSeconds: 300,
			AutoApprove:    false,
		},
		LLM: LLMConfig{
			ModelsDir: "~/.meept/models",
			// Budget: NO budget. Enabled=false and every limit 0 means
			// "unlimited" everywhere - a zero limit is unlimited, never a
			// default cap. Budget VALUES live only in meept.json5 (the SSOT);
			// Go never invents one.
			Budget: BudgetConfig{
				Enabled:              false,
				HourlyTokenLimit:     0,
				DailyTokenLimit:      0,
				DailyCostLimit:       0.0,
				HourlyCostLimit:      0.0,
				RateLimitRPM:         0, // 0 = unlimited
				Aggressiveness:       0.5,
				PerTaskTokenLimit:    0,
				PerSessionTokenLimit: 0,
				PerTaskCostLimit:     0.0,
				PerSessionCostLimit:  0.0,
			},
			Broker: LLMBrokerConfig{
				MaxErrorRate:    0.10,
				MaxP95LatencyMS: 30000,
				FallbackEnabled: true,
			},
			AdaptiveTimeout: LLMAdaptiveTimeoutConfig{
				Enabled:                true,
				StddevMultiplier:       3.0,
				StddevTokenRateTimeout: true,
				MinTimeoutSeconds:      10,
				MaxTimeoutSeconds:      300,
				WarmupRequests:         20,
				WindowHours:            24,
			},
			ContextFirewall: LLMContextFirewallConfig{
				Enabled:                    true,
				SummarizeHistory:           true,
				SmallModelContextThreshold: 32768,
				IterationBudgetRatio:       0.30,
				ConversationBudgetRatio:    0.50,
				ChunkLargeInputs:           true,
				ChunkThresholdRatio:        0.25,
				WrapUpThreshold:            0.50,
				HardLimit:                  0.80,
				DropContextOnHardLimit:     true,
				ProactiveCompression:       true,
				MaxSummaryLevel:            3,
				SummaryLevelThreshold:      500,
				OverflowStrategy:           "restart",
			},
			QuotaRetry: QuotaRetryConfig{
				Enabled:            true,
				MaxWait:            DefaultQuotaRetryMaxWait,
				DefaultEstimate:    DefaultQuotaRetryDefaultEstimate,
				DeferCheckInterval: DefaultQuotaRetryDeferCheckInterval,
			},
			FailurePolicy: FailurePolicyConfig{
				Horizon:           DefaultFailurePolicyHorizon,
				BaseThrottle:      DefaultFailurePolicyBaseThrottle,
				BaseQuota402Extra: DefaultFailurePolicyBaseQuota402Extra,
				PollFloor:         DefaultFailurePolicyPollFloor,
				ShortRetries:      DefaultFailurePolicyShortRetries,
				Pacing: PacingConfig{
					Enabled:          DefaultPacingEnabled,
					Target429PerHour: DefaultPacingTarget429Hour,
					MinInterval:      DefaultPacingMinInterval,
					MaxInterval:      DefaultPacingMaxInterval,
				},
			},
			ContextDiscovery: ContextDiscoveryConfig{
				// Default ON since issue #604 (2027-01-01): detected
				// metadata works out of the box. Load unmarshals user
				// config onto DefaultConfig, so an absent key resolves
				// true and an explicit enabled=false still wins
				// (opt-out; no syncer, no network traffic). Network
				// failures stay tolerated/logged per the Sync contract.
				Enabled: true,
				// Default ON since issue #604 (2027-01-01): discovered
				// values beat bundled/built-in (non-explicit) defaults
				// without requiring a flag. Explicit models.json5 values
				// always win regardless.
				AllowContextOverride: true,
				Interval:             DefaultContextDiscoveryInterval,
			},
			SessionAffinity: SessionAffinityConfig{
				// Default ON (session-affinity tree): unknown headers
				// are ignored by gateways that do not support them.
				// An empty header name after override disables the
				// corresponding client's affinity header.
				Enabled:         true,
				Header:          "session_id",
				AnthropicHeader: "session_id",
				IdleRelease:     DefaultSessionAffinityIdleRelease,
				TeardownTimeout: DefaultSessionAffinityTeardownTimeout,
			},
			KVRewind: LLMKVRewindConfig{
				// Default OFF (context-engineering branch 06, C9):
				// opt-in per docs/agents/opt-in-defaults.md; the
				// disabled path makes ZERO HTTP calls.
				Enabled:   false,
				VerifyVia: "ttft",
			},
			AKV: LLMAKVConfig{
				// Default OFF (context-engineering branch 06, C10):
				// drop_message/reposition are never constructed; when
				// enabled the capability probe gates the fields per
				// (host, session). K/reposition defaults are the AKV
				// README canonical values.
				Enabled:         false,
				K:               12,
				RepositionStart: 4,
				RepositionEvery: 2,
			},
			Tiers: TierPolicyConfig{
				// Default OFF (llm-serving-tiers leaf 01, Contract C1):
				// opt-in per docs/agents/opt-in-defaults.md; zero
				// behavior change and no metadata keys when off.
				// SignalDegraded defaults true but is only consulted
				// once Enabled flips on; MaxDepth stays 0 here (inactive
				// while disabled) and normalizes to
				// DefaultTierPolicyMaxDepth at the load boundary when
				// an override enables the policy without a depth.
				Enabled:        false,
				MaxDepth:       0,
				SignalDegraded: true,
			},
			Metrics: LLMMetricsConfig{
				Enabled:             true,
				DBPath:              "~/.meept/metrics.db",
				RetentionDays:       7,
				StatsRefreshMinutes: 5,
			},
			Cache: LLMSimpleFeatureConfig{
				Semantic: SemanticCacheConfig{
					// Default ON since the audit-P4 owner ruling
					// (2026-11-27): an absent key means true because
					// Load unmarshals onto DefaultConfig; an
					// explicit enabled=false still wins (opt-out
					// per docs/agents/opt-in-defaults.md). Safe
					// by construction: with no embedder resolving
					// the tier degrades to exact-only (structurally
					// dead cache, never an error), and exact-key
					// serving is itself gated on
					// llm.cache.enabled. Threshold 0.95 per the R0
					// research addendum (supersedes C4's 0.92),
					// consulted only while Enabled.
					Enabled:    true,
					Threshold:  DefaultSemanticCacheThreshold,
					MaxEntries: DefaultSemanticCacheMaxEntries,
					TTLMin:     0, // mirrors llm.cache.default_ttl_min at wiring
				},
			},
		},
		Memory: MemoryConfig{
			Backend:                    MemoryBackendLocal, // built-in local store; memvid service via [memvid] enabled = true
			DataDir:                    "~/.meept/memory",
			ConsolidationIntervalHours: 6,
			Episodic: EpisodicConfig{
				Enabled:         true,
				MaxContextItems: 20,
			},
			Distill: MemoryDistillConfig{
				Enabled:             false,
				SimilarityThreshold: 0.85,
				MinRelevance:        0.6,
			},
			// Bridges: DEFAULT-ON per D1 (plan
			// docs/plans/20261030-memory-second-brain: "Q1 a" - enable by
			// default now; the substitution-experiment leaf (07) may flip it
			// back if it loses the eval). Explicit false still wins.
			Bridges: MemoryBridgesConfig{
				Enabled:     true,
				KB:          2,
				BridgeDFMax: 10,
				Verify:      true,
			},
			// Knowledge store: DEFAULT-ON per D1-D3 (plan
			// docs/plans/20261030-memory-second-brain, decision D3 "full
			// default-on"; SHARED-CONVENTIONS §2.5 product decision authorized
			// there). An explicit memory.knowledge.enabled = false still wins:
			// user text unmarshal-overwrites the DefaultConfig baseline.
			Knowledge: KnowledgeConfig{
				Enabled:   true,
				IngestDir: "",
				MaxPages:  0,
				CodeDirs:  nil,
			},
			// Conflict detection: opt-in, disabled by default
			// (SHARED-CONVENTIONS §2.3 — when off the L1 handler stores
			// candidates directly with no recall and no extra LLM call).
			Conflict: ConflictConfig{
				Enabled:  false,
				TopK:     5,
				MaxBatch: 20,
			},
			// ShardManager hybrid search: opt-in, default false (plan
			// docs/plans/2026-06-07-sharded-vector-memory.md "Wire
			// ShardManager for hybrid search" — flipping a default is a
			// product decision per docs/agents/opt-in-defaults.md).
			VectorHybrid: VectorHybridConfig{
				Enabled: false,
				Alpha:   0.5,
				Limit:   10,
			},
			// L0 raw-conversation tier: DEFAULT-ON per D3 (plan
			// docs/plans/20261030-memory-second-brain: full default-on, L0
			// capture + L1 extraction + L2 scenes on every daemon; cost is
			// local compute). Explicit memory.l0_enabled = false still wins
			// (opt-out preserved); retention default 30 days.
			L0Enabled:       true,
			L0RetentionDays: 30,
			Task: TaskMemoryConfig{
				Enabled: true,
				Domains: []string{"general", "code", "commands"},
			},
			Personality: PersonalityConfig{
				Enabled:                     true,
				UpdateIntervalConversations: 10,
			},
			Security: MemorySecurityConfig{
				Enabled:    true,
				FailClosed: true,
				LogBlocked: true,
			},
			Caching: MemoryCachingConfig{
				Enabled:             true,
				RefreshOnSessionEnd: true,
			},
			Limits: MemoryLimitsConfig{
				Episodic: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 2200,
				},
				TaskCode: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 3000,
				},
				TaskGeneral: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 2200,
				},
				TaskCommands: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 1500,
				},
				Personality: MemoryCategoryLimit{
					Enabled:        true,
					CharacterLimit: 1375,
				},
			},
			Expiration: MemoryExpirationConfig{
				Enabled:               true,
				AccessExpirationDays:  90,
				SummarizeBeforeDelete: true,
				SummaryCategory:       "archived",
			},
			Versioning: MemoryVersioningConfig{
				Enabled:     true,
				MaxVersions: 10,
			},
			ProjectOverrides: make(map[string]MemoryLimitsConfig),
			Embeddings: EmbeddingConfig{
				Provider:  "ollama",
				BaseURL:   "http://localhost:11434",
				Model:     "nomic-embed-text",
				Dimension: 768,
			},
			// Usefulness voting: DEFAULT-ON per D3 (plan
			// docs/plans/20261030-memory-second-brain: the consolidation
			// eviction ordering is part of the "enable it all" decision).
			// Numeric sub-knobs stay 0 here: memory.ResolveUsefulEviction
			// substitutes the package defaults for zero values (floor 0.05,
			// base 0.5, the documented weights). Explicit
			// memory.usefulness.enabled = false still wins.
			Usefulness: MemoryUsefulnessConfig{
				Enabled:  true,
				FloorPct: 0,
				Base:     0,
				Wv:       0,
				Wa:       0,
				Ws:       0,
			},
			// Epistemic ambient extraction: DEFAULT-ON per D3 (plan
			// docs/plans/20261030-memory-second-brain). Confidence/max
			// sub-knobs stay 0: the extractor + hook substitute the spec
			// defaults (threshold 0.7, max_per_turn 3). Explicit
			// memory.epistemic.ambient_extraction.enabled = false wins.
			Epistemic: EpistemicConfig{
				AmbientExtraction: AmbientExtractionConfig{
					Enabled:             true,
					ConfidenceThreshold: 0,
					RejectBelow:         0,
					MaxPerTurn:          0,
				},
			},
		},
		Memvid: MemvidConfig{
			Enabled:  false,
			Endpoint: "http://localhost:8765",
			DataDir:  "~/.meept/memvid",
			Timeout:  30,
		},
		MultiAgent: MultiAgentConfig{
			Enabled:            true,
			DispatcherModel:    "", // Use default
			DefaultModel:       "",
			ClassifierModel:    "", // Empty = use small_model
			MaxMemoryRefs:      20,
			ContextSearchLimit: 10,
		},
		Agents: AgentsConfig{
			Enabled:      false,
			ConfigDirs:   []string{"~/.meept/agents", "config/agents"},
			PromptsDir:   "config/prompts",
			DefaultModel: "", // Empty = use llm.default_model
			DispatcherID: "dispatcher",
		},
		Agent: AgentConfig{
			ProgressEnabled:         true, // Enabled by default for TUI progress bars
			ProgressIntervalSeconds: 30,
			// HI-1 strict completion ships ON (owner ruling 2026-12-18;
			// plans/20261218-review-hardening Open Question 2). Rollback:
			// agent.completion_strict = false restores pre-HI-1 behavior.
			CompletionStrict: true,
			Cache: CacheConfig{
				Enabled:            false, // Disabled by default
				MaxEntries:         1000,
				DefaultTTLSeconds:  300, // 5 minutes
				CleanupFreqSeconds: 60,  // 1 minute
				EnabledTools: []string{
					"file_read",
					"list_directory",
					"memory_search",
					"memory_get_context",
					"platform_status",
					"platform_agents",
					"platform_tools",
				},
			},
			Errors: ErrorsConfig{
				DetailedErrors:      true,
				IncludeExamples:     true,
				MaxSuggestionLength: 500,
			},
			Review: ReviewConfig{
				Enabled:             true,
				RequireReview:       []string{"code", "refactor", "debug", "git"},
				SkipReview:          []string{"chat", "report", "recall", "search"},
				MaxRevisionCycles:   3,
				AutoApprovePatterns: []string{"*.md", "LICENSE"},
			},
			Validation: ValidationConfig{
				Enabled:              true,
				RequireValidation:    []string{"code", "refactor", "debug", "git", "fix", "commit"},
				SkipValidation:       []string{"chat", "report", "recall", "search", "analyze", "platform"},
				SkipValidationAgents: []string{"chat", "analyst"},
				MaxValidationLoops:   3,
			},
			Watchdog: WatchdogConfig{
				Enabled:              true,
				TimeoutMinutes:       10,
				HeartbeatIntervalSec: 30,
				MaxIterations:        50,
				StuckIterationCount:  5,
				LLMStallSeconds:      1800,
			},
			Queues: AgentQueuesConfig{
				Enabled:         true,
				SteeringDrain:   "one",
				FollowUpDrain:   "one",
				MaxSteering:     1,
				MaxFollowUp:     20,
				PersistFollowUp: true,
			},
			Compression: AgentCompressionConfig{
				Enabled:              false, // Disabled by default until feature is stabilized
				MinTokensToCompress:  500,
				Strategy:             "auto",
				TTL:                  time.Hour,
				LogCompression:       true,
				CodeCompression:      true,
				SearchCompression:    true,
				JSONCompression:      true,
				CompressUserMessages: false,
				TargetRatio:          0.0, // Use compressor defaults
			},
			Retry: AgentRetryConfig{
				Enabled:       true,
				DefaultBudget: 5, // Max retries per operation chain
				Backoff: AgentBackoffConfig{
					BaseDelay:  time.Second,
					MaxDelay:   30 * time.Second,
					Multiplier: 2.0,
					Jitter:     0.3, // 30% jitter
				},
				// PerOperation is nil/empty — consumer code applies per-operation defaults.
			},
			StateTracking: AgentStateTrackingConfig{
				Enabled:    true,
				MaxHistory: 100,
				Persist:    false, // SQLite persistence deferred (Phase 5)
				EmitEvents: true,
			},
			Budget: AgentBudgetConfig{
				// NO budget by default: Total 0 means the hierarchy is never
				// wired. The single global switch is llm.budget.enabled - set
				// it true AND give a positive total to turn the hierarchical
				// task/phase/turn budget on.
				Total:         0,
				ReservedRatio: 0.1, // 10% emergency reserve
				Phases: AgentBudgetPhasesConfig{
					Enabled:      false,
					AutoAllocate: true,
					Carryover:    true,
					Borrowing:    true,
				},
				WarningThresholds: AgentBudgetThresholds{
					Task:  0.7, // Warn at 70% of task budget
					Phase: 0.8, // Warn at 80% of phase budget
					Turn:  0.9, // Warn at 90% of turn budget
				},
			},
			ParallelToolExec: AgentParallelToolConfig{
				Enabled:         true,
				BaseParallelism: 4,
				Adaptive:        true,
				Profiles: map[string]AgentToolProfileConfig{
					"io_bound":  {Parallelism: 10},
					"cpu_bound": {Parallelism: 2},
					"stateful":  {Parallelism: 1},
					"exclusive": {Parallelism: 1},
				},
			},
			AtomicCompaction: AtomicCompactionConfig{
				// HALO Phase 6 atomic tool-turn compaction (plan
				// docs/plans/2026-07-17-halo-implementation-status.md
				// priority #1): opt-in, default false
				// (docs/agents/opt-in-defaults.md).
				Enabled:               false,
				MaxTurnsBeforeCompact: 50,
				MaxToolCallsPerTurn:   10,
				KeepLastNTurns:        10,
			},
			AppendOnlyPrompt: AppendOnlyPromptConfig{
				// Append-only turn prompt (20261202-context-engineering
				// C3): opt-in, default false
				// (docs/agents/opt-in-defaults.md); fallback rerender is
				// the documented default.
				Enabled:          false,
				OverflowFallback: "rerender",
			},
			Selection: SelectionConfig{
				// Scored membership selection (20261202-context-
				// engineering C8, leaves 05-01+05-02): opt-in, default
				// false (docs/agents/opt-in-defaults.md); flag-off keeps
				// GetWindowedMessages byte-identical. Numeric defaults
				// are the C8 contract values.
				Enabled:             false,
				BudgetTokens:        24000,
				IdentifierMinLen:    4,
				JaccardStale:        0.5,
				DependencyExpansion: 0.1,
				Lambda:              0.5,
				StalePenalty:        2.0,
			},
			ToolDigest: ToolDigestConfig{
				// Digest-at-entry + spill recall (20261202-context-
				// engineering leaf 03-03): opt-in, default false
				// (docs/agents/opt-in-defaults.md); flag-off keeps the
				// legacy ToolResultMaxTokens truncation byte-identical.
				// Threshold 3000 tokens == the loop ceiling; verbatim 300
				// chars is the paper rule.
				Enabled:          false,
				ThresholdTokens:  3000,
				VerbatimMaxChars: 300,
			},
			PromptMasking: PromptMaskingConfig{
				// Break-even observation masking (20261202-context-
				// engineering leaf 03-02): opt-in, default false
				// (docs/agents/opt-in-defaults.md); flag-off never calls
				// Decide. Numeric defaults mirror the C4 policy
				// (Normalized applies them at the loop).
				Enabled:               false,
				KeepRecent:            8,
				CadenceMultiplier:     2,
				CachePriceRatio:       0.1,
				BreakEven:             true,
				MinSavingsFloorTokens: 20000,
				StaticRemainingCalls:  4,
			},
		},
		Security: SecurityConfig{
			SanitizeInputs:              true,
			SanitizeStrictness:          "standard",
			LLMFilterExternal:           false,
			RequireConfirmationHigh:     true,
			RequireConfirmationCritical: true,
			// #304: the base-rule confirmation gate ships ON — the
			// mid-turn HITL confirm sink (tool_calls.confirm) is always
			// wired by the daemon, so a NeedsConfirm verdict parks as an
			// operator-resolvable pending call (attention feed), and
			// the auto-pass set keeps the tell-the-user surface flowing.
			RequireConfirmSendActions: true,
			BlockFinancial:            true,
			AllowedPaths:              []string{"~/*"},
			BlockedPaths:              []string{"~/.ssh/*", "~/.gnupg/*", "~/.meept/meept.toml"},
			// Issue #137: the #138 per-session path jail (re-homed in
			// 9f17e855/#157) armed only when this switch is on, and it was
			// off everywhere — DefaultConfig, the shipped config, the bench
			// rig, and the live daemon config — so the jail stayed dead in
			// production and a hallucinated absolute write (e.g. into the
			// rig clone dir) still succeeded through the wide
			// allowed_paths glob. The jail only NARROWS (in-session-root
			// allowed, outside refused; --nofence and unbound sessions
			// exempt), so it is the documented default posture:
			// "Restrict tools to project worktree path". Set
			// security.fence_enabled=false to opt out daemon-wide.
			FenceEnabled:      true,
			MonitorOutput:     true,
			RedactOutput:      true,
			ScanShellCommands: true,
			TirithBinary:      "tirith",
			// Audit capture default-ON (user decision 2026-11-06, closing
			// bughunt 2026-11-06 security F-2).
			EnableAuditLog: true,
			AuditDBPath:    "~/.meept/audit.db",
			SSRF: SSRFConfig{
				Enabled:      true,
				MaxRedirects: 5,
			},
			ShellPermissions: ShellPermissionsConfig{
				Preset: "workspace",
			},
			Groups: SecurityGroupsConfig{
				DecisionLogLevel: "deny-warn",
				AdminAgents:      []string{"agent-update"},
			},
			JevCommandGate: JevGateConfig{
				ScoreThreshold:      0.90,
				ConfidenceThreshold: 0.10,
			},
			Egress: EgressConfig{
				ScrubNoProxy: true,
			},
		},
		Scheduler: SchedulerConfig{
			Enabled: true,

			Timezone: "UTC",
		},
		Queue: QueueConfig{
			// DBPath empty by default: components.go resolves the fallback
			// <daemon.data_dir>/queue.db, which is ~/.meept/queue.db on
			// every stock install (daemon.data_dir defaults to ~/.meept).
			// An explicit queue.db_path still wins (relocated installs);
			// config/meept.json5 ships the explicit value.
			DBPath:            "",
			MaxRetries:        3,
			InteractiveWindow: "5m", // Q1: default interactivity window (D11)
		},
		Workers: WorkersConfig{
			PoolSize:           4,
			IdleTimeoutSeconds: 300,
			DefaultCaps:        []string{"code", "reasoning"},
		},
		Isolation: IsolationConfig{
			BaseDir:     "~/.meept/sandboxes",
			AutoGitInit: true,
			AutoTest:    true,
		},
		Telegram: TelegramConfig{
			Enabled:     false,
			Token:       "",
			CreatorID:   0,
			PollTimeout: 30,
		},
		Web: WebConfig{
			Enabled:   false,
			Host:      "127.0.0.1",
			Port:      8420,
			SecretKey: "",
		},
		MCP: MCPConfig{
			Enabled:                  false,
			ConfigFile:               "~/.meept/mcp_servers.json5",
			CheckUpdates:             true,  // issue #167: default-on version check, notification only
			UpdateCheckIntervalHours: 24,    // issue #167: once at boot, then every 24h
			checkUpdatesSet:          false, // absent key -> default-on; explicit false honored by UnmarshalJSON
		},
		ACP: ACPConfig{
			Enabled:                 false,
			AgentsFile:              "~/.meept/acp_agents.json5",
			DialTimeout:             60,
			CallTimeout:             600,
			MaxAgents:               3,
			PermissionMode:          "permissive",
			DecisionThreshold:       0.5,
			RelayTimeout:            120,
			DecisionEscalateToHuman: false,
		},
		Plugins: PluginsConfig{
			Enabled:   true,
			Directory: "~/.meept/plugins",
		},
		Workspace: WorkspaceConfig{
			Enabled:          true,
			BaseDir:          "~/.meept/workspaces",
			AutoCommit:       true,
			CommitOnPlan:     true,
			CommitOnStep:     true,
			CleanupCompleted: false,
		},
		Skills: SkillsConfig{
			Enabled:               true,
			SearchPaths:           []string{},
			AutoReload:            false,
			CacheSize:             50,
			AutoDiscoverHermes:    true,
			HermesSkillsDir:       "~/.hermes/skills",
			ValidatePrerequisites: true,
			Evolver: SkillsEvolverConfig{
				Enabled:                    false,
				Interval:                   6 * time.Hour,
				MinInjections:              5,
				MinEffectiveness:           0.2,
				PatternPromotionConfidence: 0.7,
				PatternPromotionUseCount:   5,
				MinProposalConfidence:      0.7,
				AutoApply:                  false,
				RunOnStart:                 false,
				PlanRetentionDays:          14,
			},
			Wiki: SkillsWikiConfig{
				Enabled: true,
				Dir:     "~/.meept/wiki",
			},
			State: SkillsStateConfig{
				Enabled:       false,
				MaxStateChars: 2000,
			},
		},
		Parking: ParkingConfig{
			// Queue-backed parks are opt-in (tree 20261110-parked-turns-
			// as-jobs): false keeps the sqlite parks.db path
			// byte-identical.
			QueueBackend: false,
		},
		SelfImprove: SelfImproveConfig{
			Enabled:               false,
			DataDir:               "~/.meept/selfimprove",
			MaxIterationsPerCycle: 5,
			MaxFixesPerCycle:      10,
			AutoRunIntervalHours:  0,
			AIInfra: AIInfraConfig{ //nolint:gosec // G101: APIKeyEnv holds an env var NAME, not a credential
				Enabled:         false,
				BaseURL:         "http://localhost:8100",
				APIKeyEnv:       "MEEPT_AI_INFRA_KEY",
				AnalysisModel:   "claude-opus-4-5-20251101",
				GenerationModel: "claude-sonnet-4-5-20241022",
				ReviewModel:     "claude-opus-4-5-20251101",
				TimeoutSeconds:  120.0,
				MaxRetries:      3,
			},
			Sandbox: SandboxConfig{
				WorktreeDir:        "~/.meept/selfimprove/worktrees",
				CleanupOnSuccess:   true,
				CleanupOnFailure:   false,
				MaxWorktrees:       5,
				TestTimeoutSeconds: 300.0,
			},
			Safety: SafetyConfig{
				RequireHumanApproval:   true,
				MaxFilesPerFix:         10,
				MaxLinesChangedPerFix:  500,
				BlockedPaths:           []string{},
				AllowedRiskLevels:      []string{"low", "medium", "high"},
				BlockCriticalRisk:      true,
				RequireTestsPass:       true,
				MinConfidenceThreshold: 0.7,
			},
			Detection: DetectionConfig{
				ScanPytest:       true,
				ScanRuntimeLogs:  true,
				ScanTypeCheck:    true,
				ScanLint:         true,
				LogFile:          "~/.meept/meept.log",
				LogLookbackHours: 24,
				PytestArgs:       []string{"-v", "--tb=short"},
				MypyArgs:         []string{"--ignore-missing-imports"},
				RuffArgs:         []string{},
			},
		},
		Eval: EvalConfig{
			Enabled:   false,
			Gates:     true,
			StatusBar: true,
			Isolation: true,
		},
		// Hygiene (plan 20261221-worktree-hygiene, contract C1): seeded
		// through DefaultHygieneConfig so the block's defaults have a
		// single home; an older installed home without the block loads
		// identical values (empty roots, "warn" gate, 14-day scratch).
		Hygiene: DefaultHygieneConfig(),
		Orchestrator: OrchestratorConfig{
			MaxPlanSteps: 10,
			// TaskApprovalStepThreshold (06-planning/03, master Q1):
			// the historical approval-gate default lives HERE (never in
			// a planner clamp): 5 steps gate, 0 disables.
			MaxResearchSteps:            3,
			PlannerTimeout:              120,
			TokenBudgetAlert:            5000,
			AmbiguityThreshold:          0.6,
			InterviewAmbiguityThreshold: 0.6,
			MaxStepsPerPhase:            8,
			MaxPhases:                   12,
			TaskApprovalStepThreshold:   5,     // default gate at 5 steps; 0 (operator override) disables
			MaxReplanExtensions:         2,     // F-NEW-10: hard ceiling on Ralph progress extensions per task
			StepRetryInterval:           15,    // W12: bounded retry sweep for semaphore-blocked steps (0 disables)
			ClassifierFailFast:          false, // production keeps rotation; fail-fast is a testing mode
			// ClassifierBootFailFast (F-D8): a local classifier runtime that
			// never becomes healthy at boot is fatal by default; opt out
			// with orchestrator.classifier_boot_fail_fast = false.
			ClassifierBootFailFast: true,
			// TrivialFastLane (04-clutter/02): trivial questions answer
			// inline, no task machinery. Default-on per Q2; set
			// orchestrator.trivial_fast_lane = false for legacy routing.
			TrivialFastLane: true,
			Prefilter: ClassifierPrefilterConfig{
				Enabled:   false,
				BaseURL:   "",
				Model:     "",
				Dimension: 0,
				Threshold: 0.70,
				// Stage-0 head (issue #34): "knn" = the shipped
				// k=5 unanimity gate, byte-identical legacy
				// behavior. "centroid" opts into the campaign
				// iter-16 champion gate below.
				Head: "knn",
				// Champion centroid gate (iter16_cascade3.py:115):
				// floor 0.60 + margin >= 0.030. Only consulted
				// when head == "centroid".
				CentroidFloor:  0.60,
				CentroidMargin: 0.030,
				AssertOnly:     false,
				// CentroidsPath empty → ~/.meept/classifier_prefilter_centroids.json
				TimeoutSeconds: 2,
				// Embed-pipeline health gate (issue #42): default on —
				// pure Go, deterministic, no network dependency, and
				// inert (never blocks routing) when the reference file
				// is absent. Empty ReferencePath →
				// ~/.meept/embed_health_reference.json.
				EmbedHealthCheck: EmbedHealthCheckConfig{
					Enabled:       true,
					ReferencePath: "",
				},
			},
			// Session drift (issue #41): default off, log-only.
			// One-way session-evidence upgrade to quickplan: default off
			// (docs/plans/quickplan-session-upgrade/).
			Classifier: ClassifierConfig{
				SessionStateUpgrade: false,
			},
			SessionDrift: SessionDriftConfig{
				Enabled:    false,
				WindowSize: 0,
				Threshold:  0,
				LogOnly:    true,
			},
			// Tool-failure burst detection (issue #43): default off,
			// log-only.
			BurstDetection: BurstDetectionConfig{
				Enabled:    false,
				WindowSize: 0,
				Threshold:  0,
				LogOnly:    true,
			},
			// Sync chat is legacy (async-turn-migration leaf 07): the default is
			// async-everywhere — chat.submit acks and turn.terminal delivers.
			SyncChatEnabled: false,
			// Stall-based sync-wait ceiling: sync_wait_stall 0 means stall
			// detection is ENABLED (return the degraded reply after the
			// configured inactivity window) with a 30m hard cap; a negative
			// value restores the legacy fixed 110s elapsed ceiling.
			SyncWaitStall: 0,
			SyncWaitMax:   30 * time.Minute,
			// Async-turn liveness reaper (async-turn-migration leaf 06):
			// enabled by default — a vanished submitted turn must reach a
			// terminal state instead of leaving the client waiting forever.
			TurnWatchdog: TurnWatchdogConfig{
				Enabled:           true,
				IntervalSeconds:   30,
				StaleAfterSeconds: 600,
			},
		},
		Learning: LearningConfig{
			Enabled:     true,
			DataDir:     "~/.meept/learning",
			AdaptersDir: "~/.meept/adapters",
			Capture: LearningCaptureConfig{
				Enabled:         true,
				IncludeTools:    []string{"memory_search", "file_read", "grep", "web_search"},
				MinQualityScore: 0.6,
			},
			Training: LearningTrainingConfig{
				DefaultModel:       "lfm2.5-8b",
				AutoTrainThreshold: 500,
				ManualOnly:         true,
			},
			Retention: LearningRetentionConfig{
				MaxDatasetSizeMB: 100,
				KeepVersions:     3,
			},
		},
		Media: DefaultMediaConfig(),
		Transcript: TranscriptConfig{
			// Frozen section defaults; the enabled gate stays false
			// (external dependency, opt-in like [browser]).
			Enabled:           DefaultTranscriptConfig().Enabled,
			PythonPath:        DefaultTranscriptConfig().PythonPath,
			ModuleName:        DefaultTranscriptConfig().ModuleName,
			TimeoutSeconds:    DefaultTranscriptConfig().TimeoutSeconds,
			FallbackOutputDir: DefaultTranscriptConfig().FallbackOutputDir,
			SummarizeEnabled:  DefaultTranscriptConfig().SummarizeEnabled,
			SummarizeModel:    DefaultTranscriptConfig().SummarizeModel,
		},
		Secrets: SecretsConfig{
			// Empty non-nil map: no secrets declared by default. Real values
			// are loaded into the broker at startup; children only ever see
			// MEEPT_SECRET:<name> placeholders.
			Sources: SecretSources{},
			Proxy: SecretsProxyConfig{
				// Disabled by default; leaf 04 (egress proxy) fills behavior.
				Enabled: false,
				Listen:  "",
			},
		},
		Shadow: ShadowConfig{
			Enabled: false,
			DataDir: "~/.meept/shadow",
			Shadowing: ShadowShadowingConfig{
				Mode:          "async",
				MinComplexity: "moderate",
				Domains:       []string{},
				TaskTypes:     []string{},
				SampleRate:    0.5,
				QueueSize:     1000,
				WorkerCount:   2,
			},
			Teacher: ShadowTeacherConfig{
				Model:             "",
				FallbackModel:     "",
				Temperature:       0.0,
				MaxTokens:         4096,
				TimeoutSeconds:    120,
				MaxDailyQueries:   500,
				MaxDailyCost:      10.0,
				RequestsPerMinute: 30,
			},
			Quality: ShadowQualityConfig{
				Method:               "hybrid",
				HighQualityThreshold: 0.85,
				TrainableThreshold:   0.6,
				PreferenceMargin:     0.1,
				HeuristicWeights: ShadowHeuristicWeightsConfig{
					Relevance:    0.30,
					Completeness: 0.25,
					Correctness:  0.35,
					Style:        0.10,
				},
				EvalPromptTemplate: "",
			},
			Examples: ShadowExamplesConfig{
				Enabled:          true,
				MaxPerCategory:   100,
				MinQuality:       0.8,
				DefaultCount:     3,
				MaxCount:         5,
				SimilarityWeight: 0.7,
				RecencyWeight:    0.2,
				QualityWeight:    0.1,
				MaxContextTokens: 2000,
			},
			Export: ShadowExportConfig{
				OutputDir:                "~/.meept/shadow/exports",
				Formats:                  []string{"jsonl", "dpo"},
				MinRecords:               100,
				IncludeLowQuality:        false,
				Deduplicate:              true,
				DedupSimilarityThreshold: 0.95,
			},
			Adapters: ShadowAdaptersConfig{
				Enabled:        false,
				OllamaEndpoint: "http://localhost:11434",
				AutoTrain:      false,
				TrainThreshold: 500,
				TrainSchedule:  "",
				AdapterDir:     "~/.meept/shadow/adapters",
				HotSwapEnabled: true,
				EvalThreshold:  0.7,
				LoRA: ShadowLoRAConfig{
					Rank:                 16,
					Alpha:                32,
					Dropout:              0.05,
					TargetModules:        []string{"q_proj", "v_proj", "k_proj", "o_proj"},
					LearningRate:         2e-4,
					Epochs:               3,
					BatchSize:            4,
					GradientAccumulation: 4,
					WarmupRatio:          0.03,
					MaxGradNorm:          1.0,
				},
				DPO: ShadowDPOConfig{
					Beta:     0.1,
					LossType: "sigmoid",
				},
			},
		},
		DistributedMemory: DistributedMemoryConfig{
			Enabled: false,
			Mode:    "local",
			Sync: SyncConfig{
				HydrateOnClaim:                 true,
				HydrationLimit:                 20,
				DistillOnComplete:              true,
				PeriodicDistillIntervalMinutes: 30,
				RetryOnFailure:                 true,
				MaxRetries:                     3,
			},
			Distillation: DistillationConfig{
				PageRankThreshold:        0.3,
				HubConnectivityThreshold: 5,
				PromoteTaskCompletions:   true,
				CrossAgentReferencesMin:  2,
				MinMemoryAgeMinutes:      5,
			},
		},
		QAgent: QAgentConfig{
			Enabled:                    true,
			SessionIdleTriggerHours:    12,
			AnalysisTimeoutMinutes:     30,
			MinSessionsForPattern:      5,
			MinConfidenceScore:         0.7,
			HighErrorRateThreshold:     0.2,
			HighRejectionRateThreshold: 0.3,
			DurationVarianceThreshold:  3.0,
			NotifyChat:                 true,
			NotifyCLI:                  true,
			NotifyMenuBar:              false,
			AnalysisDir:                "~/.meept/q_analysis",
			OutcomesLog:                "~/.meept/q_outcomes.jsonl",
		},
		CodeIntel: CodeIntelConfig{
			Enabled: true,
			AST: ASTConfig{
				CacheEnabled:    true,
				CacheMaxSize:    100,
				CacheTTLMinutes: 5,
			},
			LSP: LSPConfig{
				Enabled:                  false,
				Servers:                  make(map[string]LSPServerConfig),
				AutoStartServers:         true,
				ConnectionTimeoutSeconds: 10,
			},
		},
		Tooling: ToolingConfig{
			Enabled:             false,
			Mode:                "service",
			AgentID:             "tooling",
			Model:               "",
			CacheEnabled:        true,
			CacheMaxSize:        500,
			CacheTTLMinutes:     60,
			IncludeSchema:       true,
			ValidateOnSerialize: false,
			LogUnknownTools:     true,
		},
		Calendar: CalendarConfig{
			Enabled:                false,
			CalendarID:             "primary",
			ReminderEnabled:        false,
			ReminderCheckInterval:  5 * time.Minute,
			ReminderAdvanceMinutes: 10,
		},
		Compaction: CompactionConfig{
			Enabled:           false,
			ReserveTokens:     16384,
			KeepRecentTokens:  20000,
			MaxResponseTokens: 13107,
			SummaryFormat:     "structured",
			TriggerRatio:      0.60,
			IterativeUpdates:  true,
			TrackFileOps:      true,
			TimeoutSeconds:    30,
			SpillEnabled:      false,
			DecisionEnabled:   false, // decision-model compaction lane: opt-in (decision-model leaf 01)
			DecisionKeepBar:   2,
			Progressive: ProgressiveConfig{
				// Background progressive summarizer (C6): opt-in,
				// defaults = APEC best config (mirrors
				// llm.DefaultProgressiveConfig).
				Enabled:             false,
				TauSoft:             0.5,
				TauHard:             0.9,
				SummaryCapTokens:    40000,
				TailBudgetTokens:    20000,
				PrefixSoftCapTokens: 136000,
				MaxInflight:         1,
			},
		},
		Spill: SpillConfig{
			RetentionDays: 30,
		},
		AuditLog: AuditLogConfig{
			// Leaf 05 (finding H): bounded audit chain growth. Defaults
			// per plans/20261218-review-hardening/05-audit-retention.md.
			RetentionDays: 90,
			KeepLast:      10000,
		},
		Tools: ToolsConfig{
			// HI-3 (plans/20261218-review-hardening/03-registry-timeout.md):
			// registry-applied default tool-execution timeout, seconds.
			DefaultTimeoutSecs: 120,
		},
		Session: SessionConfig{
			Persistence:                  false,
			Branching:                    false,
			BranchSummaryThreshold:       3,
			RestoreMessageLimit:          0,
			BranchesEnabled:              false, // Deprecated: use threads instead
			SQLiteBusyTimeoutMs:          5000,
			SummaryPromptTruncationLimit: 8000,
			// Auto-project minting is OPT-IN until proven (project-model
			// proposal §2): off keeps the legacy UNBOUND session posture.
			AutoProject: "off",
			// AutoProjectRoot intentionally empty: empty means "the
			// daemon-home auto-projects default", resolved at boot wiring
			// so a MEEPT_HOME redirect applies at runtime, not at
			// DefaultConfig time.
			AutoProjectRoot: "",
			// sessions.db time-series aging (session-fidelity C-H3 / GC10):
			// OPT-IN (enabled=false) with the documented defaults.
			Aging: AgingConfig{
				Enabled:        false,
				GraceDays:      45,
				ColdGraceDays:  365,
				ArchiveDir:     "",
				SearchArchives: false,
				AutoThaw:       true,
				IntervalHours:  24,
				// Collections aging policy (plans/20261228-collections
				// C2): nil *bool pointers mean true (never_archive_hot,
				// roll_together); keep_hot_days default 90.
				KeepHotDays:           90,
				PruneInsteadOfArchive: false,
			},
		},
		Cluster: DefaultClusterConfig(),
		Bots: BotsConfig{
			Enabled:                     false,
			DataDir:                     "~/.meept/bots",
			MaxConcurrentBots:           10,
			DefaultDailyBudgetCents:     500, // $5.00
			AutoPauseOnConsecutiveFails: 5,
			WebhookEnabled:              false,
		},
		Employees: EmployeesConfig{
			Enabled: true,
			Audit: EmployeesAuditConfig{
				Model:                 "",
				PeriodicInterval:      6 * time.Hour,
				DriftPauseThreshold:   0.3,
				FindingsRetentionDays: 90,
			},
			AutoPause: EmployeesAutoPauseConfig{
				OnCriticalFinding:     true,
				OnDrift:               true,
				OnNeverViolation:      true,
				RequireOperatorResume: true,
			},
		},
		STT: STTConfig{
			Enabled:   false,
			Engine:    "whisper",
			Language:  "en",
			AutoSend:  false,
			Whisper:   WhisperConfig{BinPath: "whisper-cli", ModelPath: "", Threads: 4},
			Parakeet:  ParakeetConfig{BinPath: "parakeet-transcribe", ModelPath: ""},
			Recording: RecordingConfig{RecorderBin: "ffmpeg", SampleRate: 16000, Channels: 1, Format: "wav"},
		},
		TTS: TTSConfig{
			Enabled:   false,
			Engine:    "piper",
			Voice:     "danny-medium",
			VoicePath: "",
			Piper:     PiperTTSConfig{BinPath: "piper", ModelPath: "", ConfigPath: "", Speaker: ""},
			Playback:  TTSPlaybackConfig{Volume: 1.0, Rate: 1.0, AudioDevice: ""},
			Behavior:  TTSBehaviorConfig{ReadOwnMessages: false, InterruptOnNewMsg: true, QueueMessages: false, MaxQueueSize: 5},
		},
		Voice: VoiceConfig{
			Enabled: false,
			// Issue #215: the shipped greeting deliberately contains NO
			// yes/no/identity vocabulary — "I'm here" as the greeting
			// made the child's echo guard drop the caller's "Yeah, I'm
			// here." affirmative (the opening branch's most common
			// input). Keep DefaultVoiceGreeting collision-free if
			// reworded.
			GreetingLine: DefaultVoiceGreeting,
			// Rumble legacy-server defaults: GPU coexistence knobs for an
			// OPERATOR-run vLLM server (never daemon-spawned) plus the
			// derived default STT dial URL when stt_provider = "rumble"
			// and stt_base_url is empty. Boot is byte-identical for every
			// other STT provider.
			RumbleRuntime:       DefaultVoiceRumbleRuntimeConfig(),
			IdleStopSeconds:     30,
			Filler:              []string{"Hold on, let me check."},
			SupervisorEnabled:   true,
			SupervisorTimeoutMs: 400,
			TimeoutSecs:         30,
			MaxConcurrentCalls:  2,
			// DailyDialCap 0 = unlimited outbound dials (backward
			// compatible; issue #165 follow-up). Explicit here so an
			// operator reading the defaults sees the unit/convention.
			DailyDialCap:         0,
			MaxCallMinutes:       15,
			SilencePromptSeconds: 45,
			// Dedicated dead-air nudge + the hangup window after it.
			// H default 45 == S default 45 => nudge@45, hangup@90:
			// byte-identical endpoints to the legacy double-window
			// (docs/agents/opt-in-defaults.md: the template reproduces
			// today's behavior; the operator sets S=10 for the live ask).
			SilencePrompt: "Are you still there?",
			// C5 (plan 20261113-filler-clips leaf 05): the farewell pool
			// ships non-empty (frozen list); the two lane-list overrides
			// stay empty so the existing scalars keep binding —
			// zero-config behavior is byte-identical to pre-leaf.
			Farewell:                  DefaultVoiceFarewellLines(),
			SilenceHangupAfterSeconds: 45,
			FillerGraceMs:             2500,
			TurnConfirmMs:             900,
			// Caller-hot evidence hold (branch 01): 300 ms out of the
			// box; 0 turns the gate off (legacy immediate dispatch).
			// Per-employee override: employee_leg[].caller_hot_hold_ms.
			CallerHotHoldMs: 300,
			// Branch 02: sentence streaming is ON out of the box.
			StreamReply: &streamReplyDefault,
			// C6 (phase2-context-warm leaf 02): partial context warm
			// is opt-in (default false = byte-identical); the floor
			// ships at its frozen default so a flag flip alone works.
			ContextWarm:          false,
			ContextWarmMinTokens: 60,
			FragmentConfirmMs:    3000,
			// min_turn_words is opt-in: default 0 = short-final gate
			// disabled (docs/agents/opt-in-defaults.md). Loud-room
			// operators set N>=2 to drop background-fragment finals.
			MinTurnWords: 0,
			// The gate's exemption set ships populated (defaults only
			// bind when the gate is on — inert at MinTurnWords 0).
			ExemptPhrases: DefaultVoiceExemptPhrases(),
			// energy_gate opt-in false; min_rms 0 = unused while off.
			EnergyGate:     false,
			MinRMS:         0,
			FragmentDecayS: 0,
			ReplyExemptS:   15,
			// turn_timeout_seconds is opt-in: default 0 = disabled
			// (docs/agents/opt-in-defaults.md). The silence timer is
			// suspended while a voice turn is in flight, so an operator
			// who wants a hard bound on a hung employee LLM sets this.
			TurnTimeoutSeconds:  0,
			ReorderWindowFrames: 10,
			ReorderGapMs:        60,
			DefaultLeg:          "phone",
			// O3 (plan 20261110-caller-authz): unapproved callers keep the
			// message lane + ledger. Fresh slice per call via the helper so
			// consumers may mutate without aliasing the default.
			UnapprovedCallerAllowedTools: DefaultUnapprovedCallerAllowedTools(),
			Local: LocalConfig{
				Enabled: false, BargeInRms: 3000,
				// C-O10/A6: the shipped default-on LOCAL CLI recording
				// (commit 85bf112bb) is PRESERVED — true is the config
				// default, never a behavior flip.
				RecordAudio: true,
			},
			// Omni director lane defaults (plan 20261128-voice-omni-leg,
			// C-O2/A3): provider ships EMPTY so the zero-config daemon
			// stays cascade (byte-identical legacy); inject mode
			// paraphrase + router auto + 400 ms budget are the C-O1/C-O7
			// contract defaults, inert while no omni leg exists.
			OmniInjectMode:      "paraphrase",
			OmniRouter:          "auto",
			OmniRouterTimeoutMs: DefaultOmniRouterTimeoutMs,
			// C-O10/A6: hosted raw-audio retention ships OFF (opt-in);
			// the zero value already encodes false — this explicit row
			// documents the inverse posture against the local default
			// above.
			Hosted: VoiceHostedConfig{RecordAudio: false},
			Messaging: MessagingConfig{
				Enabled: false, FromNumber: "", ProfileID: "", DLRWaitSeconds: 30,
				AllowedNumbers: nil, // empty = all recipients (backward compatible)
				// MaxMessagesPerCall / MaxMessagesPerDay are both 0 = unlimited
				// (backward compatible; issue #165 slices 1-2).
				MaxMessagesPerCall: 0,
				MaxMessagesPerDay:  0,
				// ConsentMaxPerDay 0 = wiring default 20 (small, fail-closed;
				// owner ruling 2a — dedicated consent-lane client cap, never
				// unlimited).
				ConsentMaxPerDay: 0,
			},
		},
		Contact: ContactConfig{
			DefaultChannels: []string{"telnyx_voice", "signal_voice", "signal_msg", "telnyx_sms"},
			HopDelayMS:      5000,
		},
		Ledger: LedgerConfig{
			AutoRepair:    false,
			IntervalHours: DefaultLedgerIntervalHours,
		},
		// Plans: leaf 10 (20261121 interactive-usability, master C-6,
		// ratified) flips approval.require_approval to default TRUE — a
		// fresh install gets the human gate; an explicit false in the
		// user's config still wins (NormalizePlansDefaults + the loader
		// sentinel). stalled_executing_sweep defaults 6h; an explicit 0
		// disables the sweep.
		Plans: PlansConfig{
			Approval: PlansApprovalConfig{
				RequireApproval: true,
				MaxRevisions:    3,
			},
			StalledExecutingSweep: 6 * time.Hour,
		},
		Awareness: AwarenessConfig{
			Enabled:        false, // D1 opt-in (plan 20261110-situational)
			RefreshMinutes: DefaultAwarenessRefreshMinutes,
		},
		ReflectionCollector: ReflectionCollectorConfig{
			Enabled:              true,
			AutoQueue:            true,
			AutoSkillUnder:       ".meept/skills/auto/",
			SkillProposalsOnly:   true,
			AutoApplyAll:         false,
			InactivityMinutes:    15,
			TimerIntervalMinutes: 30,
			TurnConfidenceMin:    0.6,
			SessionConfidenceMin: 0.7,
			MaxSessionProposals:  3,
		},
		// GitHub PR/CI tool set (opt-in, disabled by default).
		GitHub: GitHubConfig{
			Enabled:      false,
			TokenSecret:  "",
			DefaultOwner: "",
			DefaultRepo:  "",
			BaseURL:      "",
		},
		// GitHub ticket intake poller (opt-in, disabled by default).
		Intake: IntakeConfig{
			Enabled:         false,
			DefaultEmployee: "",
			PollInterval:    "5m",
			WatchRepo:       "",
			RequiredLabels:  []string{"factory"},
			DoneLabel:       "factory:done",
			GateCommand:     "",
			ProjectNumber:   0,
		},
		// Kanban board projection (default-on; plan tree
		// tui-gui-consistency-fixes 04-config-docs/01 flips the C9 opt-in).
		// wip_mode/reconcile_interval are the enforced defaults of C10/C9;
		// the GitHubSync knob exists for issue #133 only — no code reads it.
		Kanban: KanbanConfig{
			Enabled:           true,
			SidecarEnabled:    true,
			SidecarBind:       "127.0.0.1:8790",
			WIPMode:           "warn",
			ReconcileInterval: "0s",
		},
		// HITL Slack approval channel (opt-in, disabled by default; T4).
		// APIBaseURL mirrors slack.DefaultAPIBaseURL (internal/comm/slack).
		Slack: SlackConfig{
			Enabled:        false,
			BotToken:       "",
			SigningSecret:  "",
			ChannelID:      "",
			AllowedUserIDs: nil,
			APIBaseURL:     "https://slack.com/api",
		},
		// signal-cli sidecar (opt-in, disabled by default; contact
		// channels C3). SocketPath stays empty: it resolves to
		// $MEEPT_HOME/signal/signal.sock at wiring time so MEEPT_HOME
		// set AFTER DefaultConfig() still wins.
		Signal: SignalConfig{
			Enabled:             false,
			Binary:              "signal-cli",
			Account:             "",
			SocketPath:          "",
			IdleStopSeconds:     0,
			RestartBackoffMs:    0,
			RestartMaxBackoffMs: 0,
			MsgPerMinute:        3,
			AllowedUUIDs:        nil,
		},
	}
}
