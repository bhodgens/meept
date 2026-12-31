package daemon

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	authpkg "github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/calendar"
	"github.com/bhodgens/meept/internal/code/ast"
	"github.com/bhodgens/meept/internal/code/lsp"
	codetools "github.com/bhodgens/meept/internal/code/tools"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/debug"
	"github.com/bhodgens/meept/internal/learning"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/selfimprove"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/templates"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/bhodgens/meept/pkg/security"
)

// buildProviderConfigs converts ModelsConfig providers to LLM ModelConfig slice.
//
// Model pick per provider is DETERMINISTIC (a former range-over-map with a
// break picked a random model whenever a provider declared several): the
// provider option defaultModel wins when it names a model present in
// provider.Models; otherwise the sorted-first model id is used. Map
// iteration order is never consulted.
func buildProviderConfigs(cfg *config.ModelsConfig, logger *slog.Logger, loopbackLifecycle map[string]bool) []*llm.ModelConfig {
	if cfg == nil || len(cfg.Providers) == 0 {
		return nil
	}

	// Build a set of disabled providers
	disabled := make(map[string]bool)
	for _, p := range cfg.DisabledProviders {
		disabled[p] = true
	}

	// Sorted provider ids so priority assignment is deterministic too.
	providerIDs := make([]string, 0, len(cfg.Providers))
	for providerID := range cfg.Providers {
		providerIDs = append(providerIDs, providerID)
	}
	sort.Strings(providerIDs)

	var configs []*llm.ModelConfig
	priority := 0

	for _, providerID := range providerIDs {
		provider := cfg.Providers[providerID]
		if disabled[providerID] {
			// Debug stays: disabling a provider is an explicit operator
			// choice, not a silent drop (2026-10-23 outage review).
			logger.Debug("Skipping disabled provider", "provider", providerID)
			continue
		}

		// Skip if no API key and provider requires one (FIX #0004 - allow NoAuth providers).
		// WARN when the provider carries a Lifecycle block on a loopback
		// baseURL: that is an intended local runtime that will NEVER serve
		// failover while skipped -- a silent Debug line here is exactly how
		// the 2026-10-23 outage hid a healthy-looking local model from the
		// pool. Cloud providers without a key stay Debug (common template
		// state: the operator simply has not set that env var).
		if provider.Options.APIKey == "" && !provider.Options.NoAuth {
			if loopbackLifecycle[providerID] {
				logger.Warn("Skipping local-runtime provider without API key -- it will never serve failover; add options.noAuth:true (or apiKey)",
					"provider", providerID,
					"base_url", provider.Options.BaseURL,
					"fix", "set options.noAuth: true in models.json5",
				)
			} else {
				logger.Debug("Skipping provider without API key", "provider", providerID)
			}
			continue
		}

		if len(provider.Models) == 0 {
			continue
		}

		// Deterministic model pick (FROZEN INTERFACE): defaultModel when
		// it names an existing model, else sorted-first model id.
		modelIDs := make([]string, 0, len(provider.Models))
		for modelID := range provider.Models {
			modelIDs = append(modelIDs, modelID)
		}
		sort.Strings(modelIDs)

		pick := modelIDs[0]
		pickReason := "sorted_first"
		if provider.Options.DefaultModel != "" {
			if _, exists := provider.Models[provider.Options.DefaultModel]; exists {
				pick = provider.Options.DefaultModel
				pickReason = "default_model_option"
			} else {
				logger.Debug("Provider defaultModel not found among its models; falling back to sorted-first",
					"provider", providerID,
					"default_model", provider.Options.DefaultModel,
					"fallback", modelIDs[0],
				)
			}
		}
		model := provider.Models[pick]

		caps := make(map[string]bool)
		for _, capName := range model.Capabilities {
			caps[capName] = true
		}

		configs = append(configs, &llm.ModelConfig{
			ProviderID:           providerID,
			ProviderAPI:          provider.API,
			BaseURL:              provider.Options.BaseURL,
			ModelID:              model.Name,
			APIKey:               provider.Options.APIKey,
			CostPerMillionInput:  model.InputCost,
			CostPerMillionOutput: model.OutputCost,
			MaxTokens:            model.MaxOutput,
			Temperature:          model.Temperature,
			ContextLimit:         model.ContextLimit,
			Capabilities:         caps,
			TransientRetries:     model.TransientRetries,
		})

		logger.Debug("Added provider config",
			"provider", providerID,
			"model", pick,
			"pick_reason", pickReason,
			"priority", priority,
		)
		priority++
	}

	return configs
}

// skillUsageTrackerAdapter wraps lifecycle.UsageTrackerImpl to implement the
// agent package's local lifecycleUsageTracker interface. The adapter translates
// between agent.lifecycleOutcome (local int) and lifecycle.Outcome (lifecycle
// package's int) since they are structurally incompatible named types.
type skillUsageTrackerAdapter struct {
	tracker *lifecycle.UsageTrackerImpl
}

func (a *skillUsageTrackerAdapter) RecordInjection(skillName string) error {
	return a.tracker.RecordInjection(skillName)
}

func (a *skillUsageTrackerAdapter) RecordOutcome(skillName string, outcome agent.LifecycleOutcome, sessionID string) error {
	var lcOutcome lifecycle.Outcome
	switch outcome {
	case agent.LifecycleOutcomePositive:
		lcOutcome = lifecycle.OutcomePositive
	case agent.LifecycleOutcomeNegative:
		lcOutcome = lifecycle.OutcomeNegative
	default:
		lcOutcome = lifecycle.OutcomeNeutral
	}
	return a.tracker.RecordOutcome(skillName, lcOutcome, sessionID)
}

func (a *skillUsageTrackerAdapter) RecordLowMatchQuery(ctx context.Context, query string, bestScore float64) error {
	return a.tracker.RecordLowMatchQuery(ctx, query, bestScore)
}

// runLoRAConsolidate processes raw research captures into domain datasets
// using the LoRA learning pipeline (internal/learning). Used by the scheduled
// learning job and mirrors `meept learning consolidate`.
func runLoRAConsolidate(cfg config.LearningConfig) error {
	learningDir := cfg.DataDir
	if learningDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("lora consolidate: home dir: %w", err)
		}
		learningDir = filepath.Join(home, ".meept", "learning")
	}
	rawPath := filepath.Join(learningDir, "raw_captures.jsonl")
	datasetsDir := filepath.Join(learningDir, "datasets")
	if err := os.MkdirAll(datasetsDir, 0o755); err != nil {
		return fmt.Errorf("lora consolidate: mkdir datasets: %w", err)
	}

	minQuality := cfg.Capture.MinQualityScore
	if minQuality <= 0 {
		minQuality = 0.6
	}
	maxMB := cfg.Retention.MaxDatasetSizeMB
	if maxMB <= 0 {
		maxMB = 100
	}
	maxBytes := int64(maxMB) * 1024 * 1024

	stats, err := learning.Consolidate(rawPath, datasetsDir, minQuality, maxBytes)
	if err != nil {
		return fmt.Errorf("lora consolidate: %w", err)
	}

	versionsDir := filepath.Join(learningDir, "versions")
	keep := cfg.Retention.KeepVersions
	for _, domain := range stats.DomainsTouched {
		if _, err := learning.CreateSnapshot(domain, datasetsDir, versionsDir); err != nil {
			// Non-fatal: consolidation already succeeded.
			continue
		}
		if _, err := learning.PruneOldVersions(domain, versionsDir, keep); err != nil {
			continue
		}
	}

	meta, err := learning.LoadMetadata(learningDir)
	if err != nil {
		meta = &learning.LearningMetadata{}
	}
	meta.LastConsolidatedAt = time.Now().UTC()
	meta, err = learning.RefreshDomainStats(learningDir, meta)
	if err != nil {
		return fmt.Errorf("lora consolidate: refresh domain stats: %w", err)
	}
	// Keep RawCapturesCount in sync with the immutable log (CLI parity).
	if n, err := countJSONLLines(rawPath); err == nil {
		meta.RawCapturesCount = n
	}
	// Preserve LastAutoTrain across refresh (RefreshDomainStats keeps other fields).
	if err := learning.SaveMetadata(learningDir, meta); err != nil {
		return fmt.Errorf("lora consolidate: save metadata: %w", err)
	}

	// Auto-train: when manual_only is false, enqueue domains past threshold.
	// Training runs asynchronously so the scheduler job is not blocked for hours.
	if !cfg.Training.ManualOnly {
		threshold := cfg.Training.AutoTrainThreshold
		if threshold <= 0 {
			threshold = 500
		}
		model := cfg.Training.DefaultModel
		if model == "" {
			model = "lfm2.5-8b"
		}
		// Reload meta so LastAutoTrain is current.
		if m2, err := learning.LoadMetadata(learningDir); err == nil {
			meta = m2
		}
		for _, domain := range learning.DomainsReadyForTrain(meta, threshold) {
			count := 0
			if ds, ok := meta.DomainStats[domain]; ok {
				count = ds.ExampleCount
			}
			_ = learning.EnqueueAutoTrain(learningDir, learning.PendingAutoTrain{
				Domain:       domain,
				Model:        model,
				ExampleCount: count,
			})
		}
		// Fire-and-forget: process pending train queue in the background.
		go processPendingAutoTrains(learningDir, cfg)
	}

	return nil
}

// processPendingAutoTrains drains the pending auto-train queue by invoking
// scripts/train_lora.py (same path as `meept learning train`). Best-effort:
// failures are marked on metadata and leave the domain retryable.
func processPendingAutoTrains(learningDir string, cfg config.LearningConfig) {
	pending, err := learning.ListPendingAutoTrain(learningDir)
	if err != nil || len(pending) == 0 {
		return
	}
	adaptersDir := cfg.AdaptersDir
	if adaptersDir == "" {
		home, _ := os.UserHomeDir()
		adaptersDir = filepath.Join(home, ".meept", "adapters")
	}
	datasetsDir := filepath.Join(learningDir, "datasets")
	scriptPath := filepath.Join("scripts", "train_lora.py")
	if _, err := os.Stat(scriptPath); err != nil {
		// Try absolute path relative to executable workdir is project root.
		return
	}

	for _, p := range pending {
		_ = learning.MarkAutoTrainStarted(learningDir, p.Domain, p.Model, p.ExampleCount)
		datasetPath := filepath.Join(datasetsDir, p.Domain+".jsonl")
		if _, err := os.Stat(datasetPath); err != nil {
			_ = learning.MarkAutoTrainFailed(learningDir, p.Domain, p.Model, p.ExampleCount)
			_ = learning.ClearPendingAutoTrain(learningDir, p.Domain, p.Model)
			continue
		}
		// Versioned output dir (mirror CLI nextAdapterVersion logic).
		ver := nextAdapterVersionDir(adaptersDir, p.Domain, p.Model)
		outputDir := filepath.Join(adaptersDir, p.Domain, fmt.Sprintf("%s-v%d", p.Model, ver))
		_ = os.MkdirAll(outputDir, 0o755)

		trainArgs := []string{
			scriptPath,
			"--model", p.Model,
			"--dataset", datasetPath,
			"--output", outputDir,
		}
		configName := map[string]string{
			"lfm2.5-8b":   "lora_lfm2.5_8b.yaml",
			"lfm2.5-1.2b": "lora_lfm2.5_1.2b.yaml",
		}[p.Model]
		if configName != "" {
			cfgPath := filepath.Join("config", "training", configName)
			if _, err := os.Stat(cfgPath); err == nil {
				trainArgs = append(trainArgs, "--config", cfgPath)
			}
		}
		cmd := exec.Command("python", trainArgs...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			_ = learning.MarkAutoTrainFailed(learningDir, p.Domain, p.Model, p.ExampleCount)
			_ = learning.ClearPendingAutoTrain(learningDir, p.Domain, p.Model)
			continue
		}
		// Post-training hook for registry regeneration.
		hookPath := filepath.Join("hooks", "on_adapter_trained.sh")
		if _, err := os.Stat(hookPath); err == nil {
			hook := exec.Command("bash", hookPath, p.Domain, p.Model, outputDir, adaptersDir, datasetsDir)
			_ = hook.Run()
		}
		_ = learning.MarkAutoTrainCompleted(learningDir, p.Domain, p.Model, p.ExampleCount)
		_ = learning.ClearPendingAutoTrain(learningDir, p.Domain, p.Model)
	}
}

// nextAdapterVersionDir returns the next free -vN under adaptersDir/domain for model.
func nextAdapterVersionDir(adaptersDir, domain, model string) int {
	domainDir := filepath.Join(adaptersDir, domain)
	entries, err := os.ReadDir(domainDir)
	if err != nil {
		return 1
	}
	prefix := model + "-v"
	maxVer := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		numStr := strings.TrimPrefix(name, prefix)
		n := 0
		valid := true
		for _, c := range numStr {
			if c < '0' || c > '9' {
				valid = false
				break
			}
			n = n*10 + int(c-'0')
		}
		if valid && n > maxVer {
			maxVer = n
		}
	}
	return maxVer + 1
}

// countJSONLLines counts non-empty lines in a JSONL file. Missing file → 0.
func countJSONLLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	defer f.Close()
	count := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			count++
		}
	}
	return count, sc.Err()
}

// learningPipelineAdapter wraps selfimprove.LearningPipeline to implement agent.LearningPipeline.
type learningPipelineAdapter struct {
	pipeline *selfimprove.LearningPipeline
}

func (a *learningPipelineAdapter) Judge(ctx context.Context, trajectory agent.Trajectory) (*agent.JudgmentResult, error) {
	// Convert agent.Trajectory to selfimprove.Trajectory
	steps := make([]selfimprove.TrajectoryStep, len(trajectory.Steps))
	for i, s := range trajectory.Steps {
		steps[i] = selfimprove.TrajectoryStep{
			Action:  s.Action,
			Input:   s.Input,
			Output:  s.Output,
			Success: s.Success,
		}
	}

	siTrajectory := selfimprove.Trajectory{
		ID:        trajectory.ID,
		SessionID: trajectory.SessionID,
		Domain:    trajectory.Domain,
		Steps:     steps,
		Outcome: selfimprove.TrajectoryOutcome{
			Success:       trajectory.Outcome.Success,
			Quality:       trajectory.Outcome.Quality,
			Feedback:      trajectory.Outcome.Feedback,
			TaskCompleted: trajectory.Outcome.TaskCompleted,
		},
	}

	result, err := a.pipeline.Judge(ctx, siTrajectory)
	if err != nil {
		return nil, err
	}

	return &agent.JudgmentResult{
		Quality:     result.Quality,
		ShouldLearn: result.ShouldStore,
		Reason:      result.Reason,
	}, nil
}

func (a *learningPipelineAdapter) Distill(ctx context.Context, trajectory agent.Trajectory, judgment *agent.JudgmentResult) ([]*agent.LearnedPattern, error) {
	// Convert agent.Trajectory to selfimprove.Trajectory
	steps := make([]selfimprove.TrajectoryStep, len(trajectory.Steps))
	for i, s := range trajectory.Steps {
		steps[i] = selfimprove.TrajectoryStep{
			Action:  s.Action,
			Input:   s.Input,
			Output:  s.Output,
			Success: s.Success,
		}
	}

	siTrajectory := selfimprove.Trajectory{
		ID:        trajectory.ID,
		SessionID: trajectory.SessionID,
		Domain:    trajectory.Domain,
		Steps:     steps,
		Outcome: selfimprove.TrajectoryOutcome{
			Success:       trajectory.Outcome.Success,
			Quality:       trajectory.Outcome.Quality,
			Feedback:      trajectory.Outcome.Feedback,
			TaskCompleted: trajectory.Outcome.TaskCompleted,
		},
	}

	siJudgment := &selfimprove.JudgmentResult{
		Quality:          judgment.Quality,
		Correctness:      judgment.Quality, // Approximate from Quality
		Efficiency:       judgment.Quality, // Approximate from Quality
		Generalizability: 0.7,              // Default: assume moderate generalizability
		ShouldStore:      judgment.ShouldLearn,
		Reason:           judgment.Reason,
	}

	patterns, err := a.pipeline.Distill(ctx, siTrajectory, siJudgment)
	if err != nil {
		return nil, err
	}

	result := make([]*agent.LearnedPattern, len(patterns))
	for i, p := range patterns {
		result[i] = &agent.LearnedPattern{
			ID:          p.ID,
			Type:        string(p.Type),
			Domain:      p.Domain,
			Description: p.Description,
			Pattern:     p.Pattern,
			Confidence:  p.Confidence,
		}
	}

	return result, nil
}

func (a *learningPipelineAdapter) StorePattern(ctx context.Context, pattern *agent.LearnedPattern) error {
	siPattern := &selfimprove.LearnedPattern{
		ID:          pattern.ID,
		Type:        selfimprove.PatternType(pattern.Type),
		Domain:      pattern.Domain,
		Description: pattern.Description,
		Pattern:     pattern.Pattern,
		Confidence:  pattern.Confidence,
	}
	return a.pipeline.StorePattern(ctx, siPattern)
}

func (a *learningPipelineAdapter) Retrieve(ctx context.Context, query, domain string, k int) ([]*agent.LearnedPattern, error) {
	patterns, err := a.pipeline.Retrieve(ctx, query, domain, k)
	if err != nil {
		return nil, err
	}

	result := make([]*agent.LearnedPattern, len(patterns))
	for i, p := range patterns {
		result[i] = &agent.LearnedPattern{
			ID:          p.ID,
			Type:        string(p.Type),
			Domain:      p.Domain,
			Description: p.Description,
			Pattern:     p.Pattern,
			Confidence:  p.Confidence,
		}
	}

	return result, nil
}

// initializeCodeIntel sets up code intelligence (AST and LSP).
func (c *Components) initializeCodeIntel(cfg *config.Config, pendingChangesRegistry *builtin.PendingChangesRegistry, logger *slog.Logger) {
	logger.Info("Initializing code intelligence")

	// Initialize AST parser manager
	astConfig := ast.ParserConfig{
		CacheEnabled: cfg.CodeIntel.AST.CacheEnabled,
		CacheMaxSize: cfg.CodeIntel.AST.CacheMaxSize,
		CacheTTL:     time.Duration(cfg.CodeIntel.AST.CacheTTLMinutes) * time.Minute,
	}

	c.ASTParser = ast.NewParserManager(astConfig)
	logger.Info("AST parser manager initialized",
		"cache_enabled", astConfig.CacheEnabled,
		"cache_max_size", astConfig.CacheMaxSize,
	)

	// Register AST tools
	if tool, err := codetools.NewASTParseTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST parse tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewASTSymbolsTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST symbols tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewASTQueryTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST query tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewASTEditTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize AST edit tool", "error", err)
	} else {
		if pendingChangesRegistry != nil {
			tool.SetPendingChangesRegistry(pendingChangesRegistry)
		}
		c.ToolRegistry.Register(tool)
	}
	if tool, err := codetools.NewResolveASTEditTool(c.ASTParser); err != nil {
		logger.Error("Failed to initialize resolve AST edit tool", "error", err)
	} else {
		c.ToolRegistry.Register(tool)
	}
	logger.Debug("Registered AST tools")

	// Initialize LSP manager if servers are configured.
	// rootURI is empty at init; set per-session when a project is bound.
	// The daemon's own CWD is never the user's workspace.
	if len(cfg.CodeIntel.LSP.Servers) > 0 {
		rootURI := ""

		lspOpts := []lsp.ManagerOption{
			lsp.WithManagerLogger(logger.With("component", "lsp")),
			lsp.WithRootURI(rootURI),
		}

		c.LSPManager = lsp.NewManager(cfg.CodeIntel.LSP, lspOpts...)
		logger.Info("LSP manager initialized",
			"configured_servers", len(cfg.CodeIntel.LSP.Servers),
			"auto_start", cfg.CodeIntel.LSP.AutoStartServers,
		)

		// Register LSP tools
		if tool, err := codetools.NewLSPDefinitionTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP definition tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPReferencesTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP references tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPHoverTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP hover tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPSymbolsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP symbols tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPDiagnosticsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP diagnostics tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPRenameTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP rename tool", "error", err)
		} else {
			if pendingChangesRegistry != nil {
				tool.SetPendingChangesRegistry(pendingChangesRegistry)
			}
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPRenameFilesTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP rename files tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPCodeActionsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP code actions tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPTypeDefinitionTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP type definition tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPImplementationTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP implementation tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPDocumentSymbolsTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP document symbols tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := codetools.NewLSPFormatTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP format tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		if tool, err := builtin.NewLSPNavigateTool(c.LSPManager); err != nil {
			logger.Error("Failed to initialize LSP navigate tool", "error", err)
		} else {
			c.ToolRegistry.Register(tool)
		}
		logger.Debug("Registered LSP tools")

		// Wire LSP writethrough notifier into file tools
		lspNotifier := builtin.NewLSPWriteNotifier(c.LSPManager, cfg.CodeIntel.LSP, logger.With("component", "lsp-writethrough"))
		if lspNotifier != nil {
			if tool := c.ToolRegistry.Get("file_write"); tool != nil {
				if wt, ok := tool.(interface {
					SetLSPNotifier(builtin.LSPWriteNotifier)
				}); ok {
					wt.SetLSPNotifier(lspNotifier)
					logger.Debug("Wired LSP writethrough into file_write tool")
				}
			}
			if tool := c.ToolRegistry.Get("file_edit"); tool != nil {
				if wt, ok := tool.(interface {
					SetLSPNotifier(builtin.LSPWriteNotifier)
				}); ok {
					wt.SetLSPNotifier(lspNotifier)
					logger.Debug("Wired LSP writethrough into file_edit tool")
				}
			}
		}

		// Wire AST block resolver into file_edit tool
		if tool := c.ToolRegistry.Get("file_edit"); tool != nil {
			if et, ok := tool.(interface {
				SetBlockResolver(builtin.BlockResolver)
			}); ok {
				blockResolver := builtin.NewASTBlockResolver(c.ASTParser, context.Background())
				et.SetBlockResolver(blockResolver)
				logger.Debug("Wired AST block resolver into file_edit tool")
			}
		}
	} else {
		logger.Info("LSP tools not registered (no servers configured)")
	}

	logger.Info("Code intelligence initialized")
}

// initializeDebugTools sets up DAP debugging support.
func (c *Components) initializeDebugTools(registry *tools.Registry, checker *security.PermissionChecker, logger *slog.Logger) {
	c.DebugManager = debug.NewManager()
	debugTool := builtin.NewDebugTool(c.DebugManager, checker)
	registry.Register(debugTool)
	logger.Info("Debug tools registered")
}

// initializeOAuth creates the shared encrypted token store and refresh manager.
// The refresh manager is NOT started here; it is started in Components.Start(ctx).
func (c *Components) initializeOAuth(cfg *config.Config, logger *slog.Logger) {
	if !cfg.OAuth.Enabled {
		logger.Debug("OAuth token management disabled")
		return
	}

	oauthLogger := logger.With("component", "oauth")

	// Resolve encryption key: user-provided (config or env) or machine-derived.
	userKey := cfg.OAuth.EncryptionKey
	if userKey == "" {
		userKey = os.Getenv("MEEPT_OAUTH_ENCRYPTION_KEY")
	}
	enc, err := authpkg.NewEncryptionKey(userKey)
	if err != nil {
		oauthLogger.Warn("failed to create encryption key; OAuth tokens will not be available", "error", err)
		return
	}

	// Create the token store.
	tokenDir := cfg.OAuth.TokenDir
	if tokenDir == "" {
		tokenDir = filepath.Join(os.Getenv("HOME"), ".meept", "oauth")
	} else {
		tokenDir = os.ExpandEnv(tokenDir)
	}
	tokenStore := authpkg.NewTokenStoreDir(tokenDir, enc)
	if err := tokenStore.Init(); err != nil {
		oauthLogger.Warn("failed to init token store directory", "path", tokenDir, "error", err)
		return
	}

	// Apply per-provider config overrides from the OAuth config section.
	if len(cfg.OAuth.Providers) > 0 {
		for providerID, entry := range cfg.OAuth.Providers {
			if entry.ClientID != "" || entry.ClientSecret != "" {
				oauthLogger.Debug("provider config override applied",
					"provider", providerID,
					"has_client_id", entry.ClientID != "",
					"has_client_secret", entry.ClientSecret != "",
				)
			}
		}
	}

	// Create the refresh manager (started in Components.Start).
	marginStr := cfg.OAuth.RefreshMargin
	if marginStr == "" {
		marginStr = "10m"
	}
	margin, err := time.ParseDuration(marginStr)
	if err != nil {
		oauthLogger.Warn("invalid refresh_margin, using default 10m", "value", marginStr, "error", err)
		margin = 10 * time.Minute
	}

	c.TokenStore = tokenStore
	c.RefreshManager = authpkg.NewRefreshManager(tokenStore, authpkg.WithRefreshMargin(margin))
	oauthLogger.Info("OAuth token management initialized",
		"token_dir", tokenDir,
		"refresh_margin", margin,
	)
}

// registerOAuthProviders checks the token store for OAuth providers that have
// stored tokens and are configured as LLM endpoints. For each such provider, a
// ModelConfig is created and added to the provider manager dynamically.
func (c *Components) registerOAuthProviders(pm *llm.ProviderManager, logger *slog.Logger) {
	if c.TokenStore == nil {
		return
	}

	// List stored tokens to discover which OAuth providers are authenticated.
	stored, err := c.TokenStore.List()
	if err != nil {
		logger.Warn("failed to list OAuth tokens; skipping dynamic provider registration", "error", err)
		return
	}

	// Build a set of provider IDs already present in the static models config
	// to avoid duplicates.
	existingProviders := make(map[string]bool)
	if c.ModelsConfig != nil {
		for providerID := range c.ModelsConfig.Providers {
			existingProviders[providerID] = true
		}
	}

	priority := 100 // Dynamic providers get lower priority than static ones.
	for _, info := range stored {
		// Only register providers that have LLM endpoint configuration
		// (i.e., they appear in the OAuthProviders registry with a BaseURL).
		providerCfg, err := authpkg.ResolveProviderConfig(info.Provider)
		if err != nil {
			continue
		}
		if providerCfg.BaseURL == "" {
			// Not an LLM provider (e.g. google-calendar is calendar-only).
			continue
		}
		if existingProviders[info.Provider] {
			continue
		}

		providerAPI := string(providerCfg.Transport)
		if providerCfg.Transport == llm.TransportOpenAIChat {
			providerAPI = "openai"
		}
		modelCfg := &llm.ModelConfig{
			ProviderID:    info.Provider,
			ProviderAPI:   providerAPI,
			BaseURL:       providerCfg.BaseURL,
			ModelID:       info.Provider, // Use provider ID as model ID placeholder
			OAuthProvider: info.Provider,
			ExtraHeaders:  providerCfg.ExtraHeaders,
		}

		pm.AddProvider(modelCfg, priority)
		priority++
		logger.Info("registered OAuth-backed LLM provider",
			"provider", info.Provider,
			"base_url", providerCfg.BaseURL,
		)
	}
}

// initializeCalendar sets up Google Calendar integration including OAuth token management,
// calendar tools, and optional reminder watcher.
func (c *Components) initializeCalendar(cfg *config.Config, msgBus *bus.MessageBus, logger *slog.Logger) {
	calLogger := logger.With("component", "calendar")

	// Use the shared OAuth token store created by initializeOAuth.
	if c.TokenStore == nil {
		calLogger.Warn("oauth token store not available; skipping calendar initialization")
		return
	}

	// Resolve a valid access token via the shared token store.
	accessToken, err := calendar.GetAccessToken(context.Background(), c.TokenStore)
	if err != nil {
		calLogger.Warn("no valid calendar token found; run 'meept config oauth connect google-calendar' to authenticate", "error", err)
		return
	}

	calendarID := cfg.Calendar.CalendarID
	if calendarID == "" {
		calendarID = "primary"
	}

	calClient, err := calendar.NewClient(calendar.ClientConfig{
		AccessToken: accessToken,
		CalendarID:  calendarID,
	}, calLogger)
	if err != nil {
		calLogger.Error("failed to create calendar client", "error", err)
		return
	}
	c.CalendarClient = calClient

	// Register calendar tools
	c.ToolRegistry.Register(builtin.NewCalendarListTool(calClient))
	c.ToolRegistry.Register(builtin.NewCalendarCreateTool(calClient))
	c.ToolRegistry.Register(builtin.NewCalendarQuickAddTool(calClient))
	c.ToolRegistry.Register(builtin.NewCalendarTodayTool(calClient))
	calLogger.Info("calendar tools registered", "calendar_id", calendarID)

	// Start reminder watcher if enabled
	if cfg.Calendar.ReminderEnabled {
		checkInterval := cfg.Calendar.ReminderCheckInterval
		if checkInterval <= 0 {
			checkInterval = 5 * time.Minute
		}
		advanceMinutes := cfg.Calendar.ReminderAdvanceMinutes
		if advanceMinutes <= 0 {
			advanceMinutes = 10
		}

		var publish func(string, map[string]any)
		if msgBus != nil {
			publish = func(topic string, data map[string]any) {
				msg, _ := models.NewBusMessage(models.MessageTypeEvent, "calendar", data)
				msgBus.Publish(topic, msg)
			}
		}

		watcher := calendar.NewReminderWatcher(calClient, publish, calendar.ReminderWatcherConfig{
			Interval:       checkInterval,
			AdvanceMinutes: advanceMinutes,
		}, calLogger)

		c.CalendarReminder = watcher
		// Note: CalendarReminder.Start() is called in Components.Start(ctx) with proper context
		calLogger.Info("calendar reminder watcher configured",
			"check_interval", checkInterval,
			"advance_minutes", advanceMinutes,
		)
	}
}

// initializeSkills sets up the skills system with lazy loading. The
// hot-reload watcher publishes skills/change onto the bus stored at
// construction time (c.msgBus may be nil until Start-time wiring; a nil bus
// means watch+reload without the TUI/GUI refresh event). The bus-aware
// initializeSkillsWithBus below is the single entry point (line 1743).
//
// initializeSkillsWithBus is initializeSkills with an explicit bus handle
// for the skill hot-reload watcher (04-tool-surface leaf 03).
func (c *Components) initializeSkillsWithBus(cfg *config.Config, logger *slog.Logger, msgBus *bus.MessageBus) {
	// Build discovery options
	discoveryOpts := []skills.DiscoveryOption{
		skills.WithDiscoveryLogger(logger.With("component", "skills-discovery")),
	}
	// Build base tiers (DefaultTiers may include Hermes auto-discovery)
	baseTiers := skills.DefaultTiers()

	// Override Hermes tier based on config
	if !cfg.Skills.AutoDiscoverHermes {
		// Remove any auto-discovered Hermes tier
		filtered := make([]skills.DiscoveryTier, 0, len(baseTiers))
		for _, t := range baseTiers {
			if t.Priority == skills.PriorityHermes {
				continue
			}
			filtered = append(filtered, t)
		}
		baseTiers = filtered
	} else if cfg.Skills.HermesSkillsDir != "" && cfg.Skills.HermesSkillsDir != "~/.hermes/skills" {
		// Replace auto-discovered Hermes tier with configured path
		for i := range baseTiers {
			if baseTiers[i].Priority == skills.PriorityHermes {
				baseTiers[i].Path = cfg.Skills.HermesSkillsDir
				break
			}
		}
		// If no Hermes tier was auto-discovered but config specifies a dir, add it
		found := false
		for _, t := range baseTiers {
			if t.Priority == skills.PriorityHermes {
				found = true
				break
			}
		}
		if !found {
			if info, err := os.Stat(cfg.Skills.HermesSkillsDir); err == nil && info.IsDir() {
				baseTiers = append(baseTiers, skills.DiscoveryTier{
					Path:     cfg.Skills.HermesSkillsDir,
					Priority: skills.PriorityHermes,
				})
			}
		}
	}

	// Always pass tiers (with Hermes config overrides) to discovery
	if len(cfg.Skills.SearchPaths) > 0 {
		customTiers := make([]skills.DiscoveryTier, len(cfg.Skills.SearchPaths))
		for i, path := range cfg.Skills.SearchPaths {
			customTiers[i] = skills.DiscoveryTier{
				Path:     path,
				Priority: skills.PriorityUser, // Same priority as user-global
			}
		}
		discoveryOpts = append(discoveryOpts, skills.WithTiers(
			append(baseTiers, customTiers...),
		))
	} else {
		discoveryOpts = append(discoveryOpts, skills.WithTiers(baseTiers))
	}

	hermesTierCount := 0
	for _, t := range baseTiers {
		if t.Priority == skills.PriorityHermes {
			hermesTierCount++
		}
	}

	// Add ClaudeSource to discover skills from ~/.claude/skills/, but ONLY when
	// explicitly enabled (skills.claude_skills_enabled, default false).
	// Claude uses a different skill format, so it is wired separately from the
	// file tiers rather than as a tier. Leaving it on by default injected
	// unrelated Claude skills into agent turns on a name-only match.
	if cfg.Skills.ClaudeSkillsEnabled {
		discoveryOpts = append(discoveryOpts, skills.WithSources(skills.NewClaudeSource(logger)))
		logger.Info("Claude skill discovery enabled", "path", "~/.claude/skills")
	} else {
		logger.Debug("Claude skill discovery disabled", "config_key", "skills.claude_skills_enabled")
	}
	logger.Info("Skills discovery tiers configured",
		"total_tiers", len(baseTiers),
		"hermes_enabled", hermesTierCount > 0,
		"auto_discover_hermes", cfg.Skills.AutoDiscoverHermes,
	)

	// Create discovery
	discovery := skills.NewDiscovery(discoveryOpts...)

	// Discover metadata only (lightweight index, no bodies)
	indexEntries, err := discovery.DiscoverMetadataOnly()
	if err != nil {
		logger.Warn("Skill metadata discovery failed", "error", err)
	} else {
		// Create skill index from metadata
		c.SkillIndex = skills.NewSkillIndex()
		c.SkillIndex.IndexAll(indexEntries)
		logger.Info("Skill index built",
			"count", c.SkillIndex.Count(),
			"tags", len(c.SkillIndex.AllTags()),
			"capabilities", len(c.SkillIndex.AllCapabilities()),
		)

		// Branch 01 #103 / C1: install the rescan source so a turn-boundary
		// SkillIndex.Refresh() (settled by CapabilitiesBuilder.refreshIfNeeded)
		// re-reads the on-disk skill tiers. Without this the bare index holds no
		// discovery source and Refresh would only clear the dirty flag, leaving
		// mid-session skill writes invisible until a restart. Discovery is
		// lightweight (metadata-only, no bodies) and runs off the index mutex.
		c.SkillIndex.SetRescanSource(discovery.DiscoverMetadataOnly)

		// Embedding-rank ordering of the model-facing skill listing
		// (token-efficiency branch 04 leaf 02; Q4 user ruling: always
		// rank, never hide/cap). Opt-in: [skills.ranking].enabled false
		// (the default) wires NOTHING — the listing stays alphabetical,
		// byte-identical to leaf 01. Enabled without a base_url degrades
		// to alphabetical with a warning; ranking itself is order-only
		// and any embedding failure never fails an episode.
		if cfg.Skills.Ranking.Enabled {
			if strings.TrimSpace(cfg.Skills.Ranking.BaseURL) == "" {
				logger.Warn("skills.ranking enabled but base_url empty; skill listing stays alphabetical")
			} else {
				timeout := 2 * time.Second
				if cfg.Skills.Ranking.TimeoutSeconds > 0 {
					timeout = time.Duration(cfg.Skills.Ranking.TimeoutSeconds) * time.Second
				}
				c.SkillIndex.SetEmbedder(agent.NewSkillRankingEmbedder(
					cfg.Skills.Ranking.BaseURL, cfg.Skills.Ranking.Model, timeout,
				))
				logger.Info("Skill ranking embedder wired",
					"base_url", cfg.Skills.Ranking.BaseURL,
					"model", cfg.Skills.Ranking.Model,
					"timeout", timeout.String(),
				)
			}
		}

		// Build capability index for metadata-driven skill matching
		c.CapabilityIndex = skills.BuildCapabilityIndex(
			c.SkillIndex,
			skills.WithCapabilityLogger(logger.With("component", "capability-index")),
		)
		logger.Info("Capability index built",
			"skills", c.CapabilityIndex.SkillCount(),
			"keywords", c.CapabilityIndex.KeywordCount(),
		)

		// Create lazy loader with LRU cache
		cacheSize := 50 // Default cache size
		if cfg.Skills.CacheSize > 0 {
			cacheSize = cfg.Skills.CacheSize
		}
		c.SkillLoader = skills.NewLazySkillLoader(
			c.SkillIndex,
			skills.WithLoaderLogger(logger.With("component", "skills-loader")),
			skills.WithCacheSize(cacheSize),
		)
		logger.Debug("Skills lazy loader initialized", "cache_size", cacheSize)
	}

	// Create registry (for backwards compatibility)
	// Register skills from metadata (bodies will be loaded on-demand)
	c.SkillRegistry = skills.NewRegistry(
		skills.WithRegistryLogger(logger.With("component", "skills-registry")),
	)

	// Load full skills for registry (for backwards compatibility with existing
	// code that walks the registry eagerly at startup). A fully lazy registry
	// would require reworking every RegisterAll consumer -- the SkillIndex
	// above is already metadata-only, and SkillLoader already provides
	// on-demand loading for new consumers, which covers the common hot path.
	// Full lazy conversion of the registry is tracked as a separate concern
	// in docs/bugs-and-gaps.md (issue #33, scope-deferred).
	discovered, err := discovery.Discover()
	if err != nil {
		logger.Warn("Skill discovery failed", "error", err)
	} else {
		c.SkillRegistry.RegisterAll(discovered)
		logger.Info("Skills loaded into registry", "count", len(discovered))
	}

	// Wire registry into skill writer so archive/restore keeps registry in sync.
	if c.SkillWriter != nil {
		c.SkillWriter.SetRegistry(c.SkillRegistry)
	}

	// Hot-reload watcher (04-tool-surface leaf 03, contract B3): watch the
	// two canonical discovery roots (project .meept/skills + user
	// ~/.meept/skills); on a change under <root>/<skill>/SKILL.md or
	// <root>/<skill>.md invalidate the loader cache, re-discover metadata,
	// rebuild the index, and publish skills/change AFTER the commit. The
	// bus publish reuses the watcher's typed TopicSkillChange topic (TUI/GUI
	// refresh is fire-and-forget). The watcher follows the components ctx so
	// daemon shutdown also stops it. Best-effort: a watcher construction
	// failure logs and continues (skills still work; they just need a
	// restart to pick up changes).
	if c.SkillLoader != nil && c.SkillIndex != nil {
		var watchedRoots []string
		for _, t := range baseTiers {
			if t.Priority == skills.PriorityProject || t.Priority == skills.PriorityUser {
				watchedRoots = append(watchedRoots, t.Path)
			}
		}
		if len(watchedRoots) > 0 {
			watcher, err := skills.NewSkillWatcher(skills.SkillWatcherConfig{
				Roots:  watchedRoots,
				Loader: c.SkillLoader,
				Discover: func(ctx context.Context) ([]*skills.SkillIndexEntry, error) {
					entries, err := discovery.DiscoverMetadataOnly()
					if err != nil {
						return entries, err
					}
					// Hot-reload surfaces the same durable catalog through the
					// existing skills.list RPC (registry.List), which otherwise
					// stays frozen at the boot population: the watcher's metadata
					// rescan updates the index (loader/context) but never the
					// backwards-compat registry, so a skill written to a discovery
					// root is invisible to skills.list until a restart. Re-run the
					// body-bearing discovery and swap the registry to the fresh
					// set — the same population the boot path performs (leaf 03
					// hot-reload contract: visible WITHOUT a restart). Best-effort:
					// a registry re-discover failure logs and leaves the previous
					// registry in place (the index still hot-reloads).
					if c.SkillRegistry != nil {
						if full, ferr := discovery.Discover(); ferr == nil {
							c.SkillRegistry.Clear()
							c.SkillRegistry.RegisterAll(full)
						} else {
							logger.Warn("skill watcher: registry re-discover failed", "error", ferr)
						}
					}
					return entries, nil
				},
				Index:  c.SkillIndex,
				Bus:    msgBus,
				Logger: logger.With("component", "skills-watcher"),
			})
			if err != nil {
				logger.Warn("skill hot-reload watcher not armed", "error", err)
			} else {
				c.SkillWatcher = watcher
				logger.Info("skill hot-reload watcher armed", "roots", len(watchedRoots))
			}
		}
	}

	// Wire the skill writer's post-write change notifier into the branch-1
	// index dirty flag (C1): every skill write marks the index dirty so the
	// next-turn refresh re-reads the on-disk tiers. SkillIndex is nil when
	// discovery failed above, in which case the writer simply stays un-wired
	// (writes still land on disk; the index was never populated anyway).
	if c.SkillWriter != nil && c.SkillIndex != nil {
		idx := c.SkillIndex
		c.SkillWriter.SetChangeNotifier(func(skillName string) {
			idx.MarkDirty()
		})
	}

	// Construct skill evolver + scheduler (closed-loop skill evolution).
	// Requires: usage tracker, writer, registry, capability index, verifier,
	// learning pipeline -- all constructed above. Gated on cfg.Skills.Evolver.Enabled.
	// NOTE: extracted to initializeSkillEvolver and invoked AFTER NewComponents'
	// tracker/writer/PlanManager construction (see daemon.go) -- when this block
	// lived inline it executed BEFORE c.SkillUsageTracker/c.SkillWriter were
	// assigned, so the nil-gate was always false and the evolver never
	// constructed (found by the wiki smoke test, 2026-08-29).
	if c.SkillUsageTracker != nil && c.SkillWriter != nil {
		c.initializeSkillEvolver(cfg, logger)
	}

	// Create executor if we have a resolver
	if c.LLMResolver != nil {
		executorOpts := []skills.ExecutorOption{
			skills.WithExecutorLogger(logger.With("component", "skills-executor")),
		}
		if c.LLMClient != nil {
			executorOpts = append(executorOpts, skills.WithClient(c.LLMClient))
		}

		// Add lazy loader to executor
		if c.SkillLoader != nil {
			executorOpts = append(executorOpts, skills.WithLazyLoader(c.SkillLoader))
		}

		// Wire Hermes compatibility options
		if cfg.Skills.ValidatePrerequisites {
			executorOpts = append(executorOpts,
				skills.WithValidatePrerequisites(true),
				skills.WithPrerequisiteChecker(skills.NewDefaultPrerequisiteChecker(logger.With("component", "skills-prereqs"))),
			)
		}
		// requires-tools gating (skills-discovery-02): consult the LIVE tool
		// registry at execution time, not a snapshot -- builtin tools
		// register after initializeSkills and MCP tools come and go with
		// their servers. A skill listing unavailable tools fails before any
		// LLM call (checkRequiredTools runs pre-flight in the executor).
		if c.ToolRegistry != nil {
			executorOpts = append(executorOpts,
				skills.WithToolAvailability(func(toolName string) bool {
					return c.ToolRegistry.Get(toolName) != nil
				}),
			)
		}
		executorOpts = append(executorOpts,
			skills.WithToolMapper(skills.NewHermesToolMapper(logger.With("component", "skills-toolmapper"))),
		)

		c.SkillExecutor = skills.NewExecutor(c.LLMResolver, executorOpts...)
		logger.Info("Skills executor initialized with Hermes compatibility",
			"validate_prerequisites", cfg.Skills.ValidatePrerequisites,
		)
	} else {
		logger.Warn("Skills executor not created - no LLM resolver available")
	}

}

// initializeTemplates sets up the templates system with discovery and registry.
func (c *Components) initializeTemplates(_ *config.Config, logger *slog.Logger) {
	// Templates share the skills enabled flag since they use the same
	// discovery mechanism. Templates can still be useful even without skills.
	discoveryOpts := []templates.DiscoveryOption{
		templates.WithDiscoveryLogger(logger.With("component", "templates-discovery")),
	}

	// Create discovery
	c.TemplateDiscovery = templates.NewDiscovery(discoveryOpts...)

	// Create registry
	c.TemplateRegistry = templates.NewRegistry(
		templates.WithRegistryLogger(logger.With("component", "templates-registry")),
	)

	// Discover and load templates
	if err := c.TemplateRegistry.LoadFromDiscovery(c.TemplateDiscovery); err != nil {
		logger.Warn("Template discovery failed", "error", err)
	} else {
		logger.Info("Templates loaded into registry",
			"count", c.TemplateRegistry.Count(),
		)
	}
}
