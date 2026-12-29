package daemon

// Phase B stage extractions, leaf B08: the tool-registration stage (S18) and
// the whole `if cfg.MultiAgent.Enabled` block (S19, absorbing the planned S20).
//
// PLAN AMENDMENT (owner brief 2026-12-21): the plan split S19 (multi-agent
// scaffolding) from S20 (the 2-tab orchestrator/team/ralph/validator wiring),
// but S20's banners live INSIDE the if-body S19 opens, and an if-body cannot
// be half-extracted. This file therefore carries S19+S20 as one stage,
// stageS19MultiAgent; leaf B09 consequently no longer carves S20.
//
// REGISTRATION ORDER IS A CONTRACT in this file. S18 drives
// registerBuiltinTools and every registration that follows it (GitHub,
// json_extract, deterministic web wrappers, codemode, ACP, Hermes, /remember,
// reply_to_user, code-intel, DAP, calendar) in exactly the source order that
// shipped before the carve: the model sees tools in that order, later
// registrations overwrite earlier ones of the same name, and the ACP gate
// resolver arms only after RegisterACPTools. Do not sort, group or hoist.
//
// Every function here is called by NewComponents in stage order; the stage
// entry points take explicit dependencies and return only what the caller
// still needs.

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/acp"
	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/groups"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/runtime"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/internal/validator"
	"github.com/bhodgens/meept/pkg/models"
)

// stageS18ToolRegistrationResult carries the handles that registerBuiltinTools
// fills through pointers -- the declarative shell permission table and the
// registered shell tool, both consumed by the scheduler block later in boot --
// plus the task store that the step-job pipeline reads after this stage.
type stageS18ToolRegistrationResult struct {
	jobGuardPermTable *intsecurity.PermissionTable
	jobGuardShellTool *builtin.ShellExecuteTool
	taskStore         *task.Store
}

// stageS18ToolRegistration registers every builtin tool and the tool-shaped
// side channels: the lazy knowledge/task-store/gate-capture opens behind
// registerBuiltinTools, the GitHub PR/CI tools, json_extract, the
// deterministic (cached-fetch) web wrappers plus the legacy fixture migration,
// the codemode sandbox tool, the ACP manager with its permission-relay /
// decision-lane seams and tools, the ACP executor on the singleton loop, the
// Hermes gateway tool, /remember, reply_to_user, and the code-intel, DAP and
// calendar initializers, ending with the agent-loop wiring for memvid, the
// task store, the capability index, the skill loader and MCP awareness.
//
// It returns the two scheduler-facing handles that registerBuiltinTools fills
// through pointers (the declarative shell permission table and the registered
// shell tool) because the scheduler block much later in boot reuses the SAME
// table and risk classifier as agent-dispatched shell calls.
//
// gateCap is taken by value on purpose: the store is written through
// registerBuiltinTools' out-param and read twice inside this stage (the
// adopt-onto-Components step and the ACP gate resolver), and nothing after
// this stage reads the earlier handle -- so the parameter copy carries the
// identical value to every read, exactly as the local did.
//
// Failure policy: an ACP construction error returns to the caller here, at its
// original position (everything before it already exists); every other failure
// inside this stage is a WARN or a no-op, as it always was.
func stageS18ToolRegistration(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, securityEngine *intsecurity.Engine, pendingChangesRegistry *builtin.PendingChangesRegistry, changeJournal *builtin.Journal, containerMgr *runtime.ContainerManager, decisionClient acp.Decisioner, spillSvc *llm.SpillService, gateCap *gateCaptureStore) (stageS18ToolRegistrationResult, error) {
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
		// Carve note: the pre-carve block returned (nil, acpErr) straight out
		// of NewComponents; the stage returns the zero result in the same
		// position, so the caller fails boot exactly where it used to.
		return stageS18ToolRegistrationResult{}, acpErr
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
	return stageS18ToolRegistrationResult{
		jobGuardPermTable: jobGuardPermTable,
		jobGuardShellTool: jobGuardShellTool,
		taskStore:         taskStore,
	}, nil
}

// stageS19MultiAgent is the WHOLE `if cfg.MultiAgent.Enabled` block: the
// agent registry (with prompt masking, tool digest + spill, task store, late
// discovery, shared chatter, model binding), the wired-spec helpers, the
// steering-queue late attach, the tool-schema mode mirror, the decision-log
// level, the ACP executor, the legacy agents.json5 notice, skill discovery,
// the learning/evolution + wiki-skill wiring, the capability map and matcher,
// the dispatcher with its trivial fast lane, session-drift and tool-failure
// burst detectors, the thread router, the session store and working-dir
// seams, the registries' template/platform tool registration, the ChatHandler
// with the whole quota/budget/throttle parking stack, the dispatcher.stats
// bus subscription, and the 2-tab orchestrator/team/ralph/validator wiring.
//
// The guard stays INSIDE the stage so the body is byte-identical to the
// pre-carve block (2-tab indentation preserved); it evaluates at the same
// point in boot, on the same cfg value, as the inline `if` did. Nothing here
// returns an error: every `return` in the body belongs to a closure, and the
// block has no failure cleanup of its own.
//
// ORDERING NOTES that survive the carve: the registry is constructed before
// the late SetAgentRegistry attach (which mints the template's steering
// queue), the tool-schema mode push must run after registry construction, and
// the parker Start calls stay after their wiring (a nil resume callback makes
// Start a silent no-op).
func stageS19MultiAgent(c *Components, cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus, budgetTracker *llm.Budget, quotaTracker *agent.QuotaEpisodeTracker, hookRegistry *agent.HookRegistry, groupsResolver *groups.Resolver, spillSvc *llm.SpillService) {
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
			// Tool-call idempotency (issue #298 first slice): task-scoped
			// loops (GetForTask/createLoop) must carry the layer — the
			// template-loop-only wiring would leave every dispatched step
			// turn un-deduped. Nil when the flag is off (legacy path).
			ToolIdempotency: c.ToolIdempotency,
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
			// Canonical session_tasks links (session-fidelity leaf 05/03,
			// C-E3): resolve conversation ids to session ids before linking.
			c.Dispatcher.SetConversationResolver(conversationSessionResolver{store: c.SessionStore})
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

			// Issue #257: the turn journal's run closes at TASK
			// terminalization, not per step-job round. The closer is the
			// same journal store the step pipeline journals through
			// (stageS13ParksJournal opens it before this stage); nil when
			// the flag is off or the store failed to open, leaving the
			// scheduler byte-identical to the pre-#257 shape.
			tacticalScheduler.SetTurnRunCloser(c.TurnJournal)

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

			// Dependency-cascade reject seam (issue #272): arm the strategic
			// planner with the tactical scheduler's blockPendingDependents so
			// RejectPlan parks a rejected blocker's still-PENDING dependent
			// tasks at StateBlocked. Late-armed (the planner is constructed
			// before the scheduler) via the setter seam.
			strategicPlanner.SetDepCascadeFunc(tacticalScheduler.BlockPendingDependentsFunc())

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
}
