package daemon

// Conditional llama-swap endpoint registration (llama-swap-runtime tree,
// 02-daemon-integration/01-endpoint-registration.md, contracts C3/C6/C7 and
// F10). When llama_swap is enabled AND at least one provider carries a
// lifecycle block, the daemon generates the swap YAML, writes it atomically,
// and registers exactly ONE llama-swap proxy endpoint through the existing
// RuntimeManager path — supervisor, pid file, orphan sweep, duplicate-spawn
// probe, health checker and per-model loggers are all inherited unchanged.
// The per-provider lifecycle registration loop in components.go is skipped
// entirely while swap is active; with the feature off, today's path runs
// byte-identically.

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"

	"github.com/bhodgens/meept/internal/pathutil"
	"strings"
	"sync"
	"time"

	"log/slog"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

// llamaSwapProviderID is the synthetic provider ID the swap proxy endpoint is
// registered under. It is NOT a config provider: no models.json5 block may
// carry it, and the per-provider loop never runs while swap is active.
const llamaSwapProviderID = "llama-swap"

// llamaSwapLocalMergeProviderID is the synthetic provider ID a pulled-GGUF
// model is merged under once the swap endpoint exists (F10). Deliberately
// distinct from llm.LocalModelsProviderID: the swap-mode path must never
// create a config under that ID, because a config there IS the direct
// llama-server endpoint swap mode exists to avoid.
const llamaSwapLocalMergeProviderID = "llama-swap-local"

// llamaSwapSpawnTimeout bounds the proxy spawn; llama-swap itself starts in
// milliseconds, but its first /health answer waits on nothing (models load
// lazily per request), so a modest window suffices.
const llamaSwapSpawnTimeout = 120 * time.Second

// The swap proxy endpoint's health cadence (single source of truth for
// llamaSwapRuntimeConfig and the LlamaSwapMergeLocalModel config twin — the
// F-D8 swap gate's window math derives from these constants).
const (
	llamaSwapHealthInterval  = 10 * time.Second
	llamaSwapHealthThreshold = 3
)

// llamaswapRuntimeConfigSeam records the RuntimeConfig built by
// RegisterLlamaSwapEndpoint per endpoint key. The daemon is a process
// singleton, so package-level state mirrors the manager's registrations; the
// gate reads what was actually built via llamaswapRuntimeConfig (C7).
var (
	llamaswapCfgMu sync.RWMutex
	// Written by RegisterLlamaSwapEndpoint; read ONLY through
	// llamaswapRuntimeConfig, which is a test seam: no production readers.
	llamaswapCfgByKey = map[string]*llm.RuntimeConfig{}

	// bootProvidersSnapshot stashes the providers snapshot the swap-active
	// registration branch consumed (bughunt 2026-11-30 B6). The F-D8 gate
	// must classify against THIS snapshot: a fresh providers.json reload at
	// gate time (a SIGHUP / config edit during boot) could flip
	// ShouldUseLlamaSwap between registration and gate and fail the boot on
	// a mismatch. Daemon-process singleton, same as the map above; nil means
	// "no swap registration ran" and the gate falls back to its caller's
	// argument (the legacy path keeps its own load semantics).
	bootProvidersSnapshot *llm.ProvidersConfig
)

// stashBootProvidersSnapshot records the providers snapshot used at
// registration time (called only from the swap-active branch).
func stashBootProvidersSnapshot(providers *llm.ProvidersConfig) {
	llamaswapCfgMu.Lock()
	bootProvidersSnapshot = providers
	llamaswapCfgMu.Unlock()
}

// stashedBootProvidersSnapshot returns the registration-time snapshot and
// whether one exists.
func stashedBootProvidersSnapshot() (*llm.ProvidersConfig, bool) {
	llamaswapCfgMu.RLock()
	defer llamaswapCfgMu.RUnlock()
	if bootProvidersSnapshot == nil {
		return nil, false
	}
	return bootProvidersSnapshot, true
}

// clearBootProvidersSnapshotForTest drops the stashed snapshot (test seam
// for the no-swap-registration fallback pin).
func clearBootProvidersSnapshotForTest() {
	llamaswapCfgMu.Lock()
	bootProvidersSnapshot = nil
	llamaswapCfgMu.Unlock()
}

// ShouldUseLlamaSwap reports whether the daemon should run the llama-swap
// proxy instead of registering per-provider lifecycle runtimes (C3): true iff
// the llama_swap block is enabled AND at least one provider carries a
// lifecycle block. Nil-tolerant — absent config is inert-absent (false).
// cfg (the daemon config) is carried for call-site parity; enablement lives
// on models.LlamaSwap.
func ShouldUseLlamaSwap(cfg *config.Config, modelsCfg *config.ModelsConfig, providers *llm.ProvidersConfig) bool {
	if cfg == nil || modelsCfg == nil || !modelsCfg.LlamaSwap.Enabled || providers == nil {
		return false
	}
	for _, p := range providers.Providers {
		if p.Lifecycle != nil {
			return true
		}
	}
	return false
}

// llamaSwapEndpointKey is the C3 endpoint key shape:
// llama-cpp:127.0.0.1:<resolved proxy port>.
func llamaSwapEndpointKey(swap config.LlamaSwapConfig) string {
	return fmt.Sprintf("llama-cpp:127.0.0.1:%d", swap.ResolvedPort())
}

// llamaSwapSpawnCommand builds the C3 spawn argv:
// [<binary>, "--config", <config path>, "--listen", ":<port>", "--watch-config"].
// An explicit binary_path is tilde-expanded (config.ExpandMeeptPath semantics:
// "~/.meept/..." rides MEEPT_HOME, other "~" paths ride $HOME) — the
// supervisor's fork/exec does NOT run a shell, so an unexpanded tilde is a
// guaranteed spawn failure (live-boot finding, 2026-11-29). The default name
// is resolved from PATH at registration time and the resolved path is
// logged (T3). An explicit config_path gets the SAME tilde expansion at the
// same layer (bughunt 2026-11-30 B9): a literal "~/..." config_path made the
// daemon write the generated YAML into a "~/<path>" directory under CWD and
// hand the proxy the same literal.
func llamaSwapSpawnCommand(swap config.LlamaSwapConfig) []string {
	bin := pathutil.ExpandMeeptPath(swap.ResolvedBinaryPath())
	if swap.BinaryPath == "" {
		if resolved, err := exec.LookPath(bin); err == nil {
			bin = resolved
		} else {
			// Keep the bare name: the supervisor's spawn will surface the
			// lookup failure with the same name the operator configured.
			slogWarnLlamaSwapBinary(bin, err)
		}
	}
	return []string{
		bin,
		"--config", pathutil.ExpandMeeptPath(swap.ResolvedConfigPath()),
		"--listen", fmt.Sprintf(":%d", swap.ResolvedPort()),
		"--watch-config",
	}
}

// llamaSwapRuntimeConfig builds the RuntimeConfig for the swap proxy endpoint
// in the exact C3 shape: AutoStart, AutoStop, default-on supervision (nil
// Supervise pointer = supervised, like every other runtime child), pid file
// under $MEEPT_HOME/run, llama-cpp tool-constraint declaration, /health on
// the proxy port.
func llamaSwapRuntimeConfig(swap config.LlamaSwapConfig, gen *llamaswap.Generated) *llm.RuntimeConfig {
	return &llm.RuntimeConfig{
		Type:        llm.RuntimeLlamaCpp,
		EndpointKey: llamaSwapEndpointKey(swap),
		ModelPaths:  map[string]string{},
		ModelKeys:   append([]string(nil), gen.ModelIDs...),
		// The idle-unload driver's TTL (llama-swap-runtime 03-verification):
		// ResolvedGlobalTTLSeconds = 0 stays 0 = never unload.
		SwapGlobalTTL: swap.ResolvedGlobalTTLSeconds(),
		PIDFile:       filepath.Join(config.MeeptPath("run"), "llama-swap.pid"),
		AutoStart:     true,
		AutoStop:      true,
		// Supervise nil: absent means true — the proxy runs under the
		// supervisor like every runtime child (C3 "supervised").
		SpawnCommand:    llamaSwapSpawnCommand(swap),
		SpawnTimeout:    llamaSwapSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  10 * time.Second,
		HealthTimeout:   5 * time.Second,
		HealthThreshold: 3,
		// Managed llama.cpp-family runtimes auto-declare the llamacpp grammar
		// constraint mode (same rule as ValidateAndNormalize / local-models).
		ToolConstraint: llm.ToolConstraintForRuntime(llm.RuntimeLlamaCpp),
	}
}

// RegisterLlamaSwapEndpoint registers the ONE llama-swap proxy endpoint on
// the existing RuntimeManager (C3). A disabled swap block or a nil Generated
// is a no-op registering zero runtimes (feature-off path). On success the
// endpoint is marked as the swap endpoint (C7 marker consumed by the
// local-models guard and leaf 02's status/RPC mapping) and the manager's
// in-use seed contains the generated model IDs so StartAll spawns the proxy
// even though no per-provider runtime was registered.
func RegisterLlamaSwapEndpoint(mgr *llm.RuntimeManager, swap config.LlamaSwapConfig, gen *llamaswap.Generated) error {
	if !swap.Enabled || gen == nil {
		// Feature-off / nothing generated: inert-absent, register nothing.
		return nil
	}
	if mgr == nil {
		return fmt.Errorf("llamaswap: nil runtime manager; cannot register the swap endpoint")
	}

	cfg := llamaSwapRuntimeConfig(swap, gen)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", swap.ResolvedPort())
	// Unify the pid-file path: inject the SAME literal the RuntimeConfig
	// writes the proxy pid to, so the widened orphan sweep reads the one
	// file the spawn maintains instead of composing its own copy of the
	// path (internal/llm cannot import internal/config to build it).
	llm.SetSwapOrphanSweepPIDFile(cfg.PIDFile)
	if err := mgr.RegisterConfig(llamaSwapProviderID, cfg, baseURL); err != nil {
		return fmt.Errorf("llamaswap: register swap endpoint: %w", err)
	}
	mgr.RegisterSwapEndpoint(cfg.EndpointKey)
	// Dispatch-feed name→key identity (llama-swap-runtime 03-verification):
	// the feed carries the wire model NAME; the idle driver unloads the
	// llama-swap KEY. Nil map = sorted-first-key fallback in the driver.
	mgr.SetSwapModelNames(cfg.EndpointKey, gen.ModelNames)

	// Seed the in-use set with the generated model IDs (provider/model form)
	// so Status().WouldStart and StartAll's gate see the proxy as wanted even
	// before components.go unions the broader agent/slot/alias set. A later
	// SetModelsInUse (the components wiring) overwrites this seed with the
	// full set — the swap IDs are re-added there.
	seed := make(map[string]struct{}, len(cfg.ModelKeys))
	for _, k := range cfg.ModelKeys {
		seed[llamaSwapProviderID+"/"+k] = struct{}{}
	}
	mgr.SetModelsInUse(seed)

	llamaswapCfgMu.Lock()
	llamaswapCfgByKey[cfg.EndpointKey] = cfg
	llamaswapCfgMu.Unlock()

	return nil
}

// llamaswapRuntimeConfig returns the RuntimeConfig RegisterLlamaSwapEndpoint
// built for endpointKey, or nil when no swap endpoint was registered under
// it (C7 test seam).
func llamaswapRuntimeConfig(endpointKey string) *llm.RuntimeConfig {
	llamaswapCfgMu.RLock()
	defer llamaswapCfgMu.RUnlock()
	return llamaswapCfgByKey[endpointKey]
}

// llamaSwapLocalModelKey applies the same rule as internal/llm's local-model
// key ("org/repo-file.gguf" -> "org--repo-file"): the name minus a .gguf
// suffix, "/" runs replaced with "--". Kept local to avoid widening
// internal/llm's surface; the two must stay in agreement.
func llamaSwapLocalModelKey(rec llm.ModelRecord) string {
	key := strings.TrimSuffix(rec.Name, ".gguf")
	return strings.ReplaceAll(key, "/", "--")
}

// LlamaSwapMergeLocalModel merges a pulled GGUF into the LIVE swap endpoint
// registration (F10): the model joins the endpoint's model list (visible via
// LlamaSwapModelIDs) and NO direct llama-server endpoint config is created —
// in particular nothing is registered under llm.LocalModelsProviderID. The
// generated YAML gains the model on the next Generate+Write cycle (boot or
// SIGHUP), which consumes the pending-records queue the local-models guard
// feeds. Idempotent per model key.
func LlamaSwapMergeLocalModel(mgr *llm.RuntimeManager, swap config.LlamaSwapConfig, rec llm.ModelRecord) error {
	if mgr == nil {
		return fmt.Errorf("llamaswap: nil runtime manager; cannot merge local model %s", rec.Name)
	}
	if !swap.Enabled {
		return fmt.Errorf("llamaswap: llama_swap is disabled; cannot merge local model %s", rec.Name)
	}
	if rec.File == "" {
		return fmt.Errorf("llamaswap: local model %s has an empty file path", rec.Name)
	}

	key := llamaSwapLocalModelKey(rec)
	endpointKey := llamaSwapEndpointKey(swap)
	if slices.Contains(mgr.LlamaSwapModelIDs(endpointKey), key) {
		return nil // already merged
	}

	port := swap.ResolvedPort()
	cfg := &llm.RuntimeConfig{
		Type:        llm.RuntimeLlamaCpp,
		EndpointKey: endpointKey,
		ModelPath:   rec.File,
		ModelPaths:  map[string]string{key: rec.File},
		ModelKeys:   []string{key},
		AutoStart:   true,
		AutoStop:    true,
		// Spawn fields are ignored on the merge path (the endpoint's first
		// registration wins) but kept consistent with the proxy's shape.
		SpawnCommand:    llamaSwapSpawnCommand(swap),
		SpawnTimeout:    llamaSwapSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  10 * time.Second,
		HealthTimeout:   5 * time.Second,
		HealthThreshold: 3,
		ToolConstraint:  llm.ToolConstraintForRuntime(llm.RuntimeLlamaCpp),
	}
	// Registered under llamaSwapLocalMergeProviderID — NEVER
	// llm.LocalModelsProviderID, whose config IS the direct llama-server
	// endpoint swap mode must not create.
	return mgr.RegisterConfig(llamaSwapLocalMergeProviderID, cfg, fmt.Sprintf("http://127.0.0.1:%d", port))
}

// llamaSwapPreloadIDs resolves the classifier-chain model IDs to preload via
// hooks.preload, resolving alias members the same way classifier_boot_gate.go's
// classifierChainRefs does: the classifier slot plus every alias member whose
// provider carries a lifecycle block on a loopback baseURL. Members are
// "provider/model" refs; the model key is the generated ID. Bare alias names
// (no "/") contribute nothing. Sorted, deduplicated.
func llamaSwapPreloadIDs(modelsCfg *config.ModelsConfig, providers *llm.ProvidersConfig) []string {
	refs := classifierChainRefs(modelsCfg, providers)
	if len(refs) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(refs))
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		i := strings.Index(ref, "/")
		if i <= 0 || i == len(ref)-1 {
			continue
		}
		provID, modelKey := ref[:i], ref[i+1:]
		p, ok := providers.Providers[provID]
		if !ok || p.Lifecycle == nil || !llm.IsLoopbackBaseURL(p.Options.BaseURL) {
			continue
		}
		if _, dup := seen[modelKey]; dup {
			continue
		}
		seen[modelKey] = struct{}{}
		out = append(out, modelKey)
	}
	sort.Strings(out)
	return out
}

// registerDirectUnroutableRuntimes keeps NON-ROUTABLE lifecycle providers
// alive under llama-swap mode: a lifecycle spawn_command without a --port
// token (python sidecars like the prompt-router) cannot be routed behind
// the proxy, but it is still a real local runtime the install relies on.
// Swap mode would otherwise register nothing for them (the generator skips
// them and the swap branch replaces the per-provider loop entirely) - an
// orphaned sidecar. This loop re-registers ONLY the unroutable providers
// through the ordinary direct path. Routable providers stay swap-managed
// and are intentionally skipped.
func registerDirectUnroutableRuntimes(c *Components, providers *llm.ProvidersConfig, logger *slog.Logger) {
	var direct []string
	for providerID, provider := range providers.Providers {
		if provider.Lifecycle == nil {
			continue
		}
		if llamaswap.Routable(provider.Lifecycle) {
			continue // swap-managed
		}
		if !llm.IsLoopbackBaseURL(provider.Options.BaseURL) {
			logger.Warn("Skipping unroutable runtime config: baseURL is not loopback",
				"provider", providerID,
				"base_url", provider.Options.BaseURL)
			continue
		}
		rtCfg, err := buildDirectRuntimeConfig(providerID, provider)
		if err != nil {
			logger.Warn("Skipping invalid unroutable runtime config (llama-swap mode)",
				"provider", providerID, "error", err)
			continue
		}
		baseURL := provider.Options.BaseURL
		logger.Info("llama-swap mode: unroutable lifecycle provider keeps a direct endpoint",
			"provider", providerID, "base_url", baseURL)
		if err := c.ContainerManager.RegisterConfig(providerID, rtCfg, baseURL); err != nil {
			logger.Error("Failed to register unroutable runtime config", "provider", providerID, "error", err)
			continue
		}
		if rtCfg.AutoStart {
			direct = append(direct, providerID)
		}
	}
	sort.Strings(direct)
	// Sweep-before-spawn (bughunt 2026-11-30 B7): the direct endpoints are
	// REGISTERED here but NOT spawned. Their spawn is deferred to
	// ArmDirectUnroutableSpawn, which daemon.Run invokes AFTER
	// StartupOrphanSweep - a leftover holding the endpoint port must be
	// reaped before the duplicate-spawn guard sees it, or the spawn is
	// refused. Registering only is safe: StartAll also spawns every
	// registered AutoStart endpoint post-sweep, and StartProvider is
	// idempotent for an already-running owned child.
	setPendingDirectRuntimes(direct)
}

// pendingDirectRuntimes carries the direct (unroutable) provider IDs the
// hybrid lane registered for deferred spawn, plus the manager to spawn them
// on. Daemon-process singleton, guarded like llamaswapCfgByKey.
var (
	pendingDirectMu  sync.Mutex
	pendingDirectIDs []string
)

// setPendingDirectRuntimes records the direct provider IDs awaiting their
// post-sweep spawn.
func setPendingDirectRuntimes(providerIDs []string) {
	pendingDirectMu.Lock()
	defer pendingDirectMu.Unlock()
	pendingDirectIDs = append([]string(nil), providerIDs...)
}

// ArmDirectUnroutableSpawn spawns the hybrid direct endpoints registered by
// registerDirectUnroutableRuntimes. daemon.Run calls this AFTER
// StartupOrphanSweep (the sweep-before-spawn invariant, bughunt 2026-11-30
// B7): the orphan sweep must get its chance to reap a leftover holding the
// endpoint port before the spawn's duplicate-guard runs. The spawn keeps its
// own lane (the comment on startDirectUnroutableRuntimes explains why), and
// StartProvider is idempotent, so a later StartAll pass adopts rather than
// double-spawns. No pending endpoints => no-op. Returns the armed count
// (0 = nothing was pending).
func ArmDirectUnroutableSpawn(mgr *llm.RuntimeManager, logger *slog.Logger) int {
	if mgr == nil {
		return 0
	}
	pendingDirectMu.Lock()
	ids := pendingDirectIDs
	pendingDirectIDs = nil
	pendingDirectMu.Unlock()
	if len(ids) == 0 {
		logger.Debug("hybrid direct spawn: nothing pending (no unroutable providers)")
		return 0
	}
	logger.Info("Spawning hybrid direct endpoints after the orphan sweep",
		"providers", ids)
	startDirectUnroutableRuntimes(mgr, ids, logger)
	return len(ids)
}

// pendingDirectCountForTest reports the pending direct endpoint count (test
// seam for the sweep-before-spawn ordering pin).
func pendingDirectCountForTest() int {
	pendingDirectMu.Lock()
	defer pendingDirectMu.Unlock()
	return len(pendingDirectIDs)
}

// buildDirectRuntimeConfig builds the spawnable RuntimeConfig for an
// unroutable (direct) lifecycle provider. It applies the three invariants
// that make a hybrid sidecar actually serve /health:
//   - a real PID file (an omitted `pid_file` normalizes to "." and makes
//     the atomic PID write rename onto an existing directory entry);
//   - the /health endpoint default when `health_check.endpoint` is absent;
//   - the provider's real model IDs as ModelKeys so StartAll's in-use gate
//     recognizes the endpoint.
func buildDirectRuntimeConfig(providerID string, provider llm.ProviderConfig) (*llm.RuntimeConfig, error) {
	rtCfg, err := llm.ValidateAndNormalize(*provider.Lifecycle)
	if err != nil {
		return nil, err
	}
	baseURL := provider.Options.BaseURL
	rtCfg.EndpointKey = llm.ComputeEndpointKey(string(rtCfg.Type), baseURL)
	if !filepath.IsAbs(rtCfg.PIDFile) || rtCfg.PIDFile == "." {
		rtCfg.PIDFile = filepath.Join(config.MeeptPath("run"), providerID+".pid")
	}
	if rtCfg.HealthEndpoint == "" || rtCfg.HealthEndpoint == "." {
		rtCfg.HealthEndpoint = "/health"
	}
	if len(provider.Models) > 0 {
		rtCfg.ModelKeys = make([]string, 0, len(provider.Models))
		for modelID := range provider.Models {
			rtCfg.ModelKeys = append(rtCfg.ModelKeys, modelID)
		}
		sort.Strings(rtCfg.ModelKeys)
	}
	return rtCfg, nil
}

// startDirectUnroutableRuntimes spawns hybrid direct endpoints on their OWN
// lane. RuntimeManager.StartAll spawns endpoints one at a time and blocks on
// WaitForHealthy for each before moving to the next; the llama-swap proxy's
// 120s spawn window would otherwise starve an independent sidecar whose own
// port is ready in milliseconds. A direct endpoint is independent of the
// proxy by definition — its spawn must not be gated by the proxy's health.
// StartProvider is idempotent for an already-running owned child, so the
// later StartAll pass adopts the same process instead of double-spawning.
func startDirectUnroutableRuntimes(mgr *llm.RuntimeManager, providerIDs []string, logger *slog.Logger) {
	if mgr == nil || len(providerIDs) == 0 {
		return
	}
	go func() {
		for _, providerID := range providerIDs {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			if err := mgr.StartProvider(ctx, providerID); err != nil {
				logger.Warn("hybrid direct endpoint did not start", "provider", providerID, "error", err)
			}
			cancel()
		}
	}()
}

// registerLlamaSwapRuntime is the components.go swap-active branch (C3):
// Generate (with classifier-chain preloads) -> WriteLlamaSwapConfig ->
// RegisterLlamaSwapEndpoint, then the in-use set gains the generated model
// IDs so StartAll spawns the ONE proxy endpoint. No per-provider lifecycle
// registration happens on this path.
func registerLlamaSwapRuntime(c *Components, cfg *config.Config, providers *llm.ProvidersConfig, logger *slog.Logger) {
	swap := c.ModelsConfig.LlamaSwap
	preload := llamaSwapPreloadIDs(c.ModelsConfig, providers)
	gen, err := llamaswap.Generate(providers, c.ModelsConfig, swap, preload)
	if err != nil {
		logger.Error("llama-swap config generation failed; no swap endpoint registered", "error", err)
		return
	}
	if gen == nil {
		logger.Warn("llama_swap enabled but no lifecycle provider produced a swap model; no swap endpoint registered")
		return
	}
	// Only preload IDs that actually landed in the generated YAML.
	filtered := make([]string, 0, len(preload))
	for _, id := range preload {
		if slices.Contains(gen.ModelIDs, id) {
			filtered = append(filtered, id)
		}
	}
	if len(filtered) != len(preload) {
		if gen, err = llamaswap.Generate(providers, c.ModelsConfig, swap, filtered); err != nil {
			logger.Error("llama-swap config generation failed; no swap endpoint registered", "error", err)
			return
		}
	}
	if err := WriteLlamaSwapConfig(swap, gen); err != nil {
		logger.Error("llama-swap config write failed; no swap endpoint registered", "error", err)
		return
	}
	if err := RegisterLlamaSwapEndpoint(c.ContainerManager, swap, gen); err != nil {
		logger.Error("llama-swap endpoint registration failed", "error", err)
		return
	}
	// Snapshot handoff (bughunt 2026-11-30 B6): the F-D8 gate consumes THIS
	// providers snapshot - the one registration classified with - instead of
	// reloading providers.json at gate time. A SIGHUP/config edit during the
	// boot window must not flip ShouldUseLlamaSwap between the two.
	stashBootProvidersSnapshot(providers)
	// Registration-time baseURL rewrite (bughunt 2026-11-30 H13): in swap
	// mode the proxy spawns every routable model and serves it on ITS port;
	// a provider's configured baseURL port has no listener. Rewriting the
	// REGISTERED baseURL to the proxy base is what makes the client pool,
	// the dispatch registry, the idle driver and the dispatch teardown all
	// resolve (endpointByBaseURL keys on the baseURL the clients dial).
	rewriteBaseURLsForSwap(c.LLMResolver, c.ModelsConfig, providers, swap, logger)
	// In-use set (T6): the ordinary agent/slot/alias set UNION the generated
	// model IDs, so the gate contains every swap model and StartAll spawns
	// the proxy even though individual providers were not registered.
	inUse := llm.BuildModelsInUse(loadAgentModelRefs(cfg, logger), llm.ModelSlots{
		Model:           c.ModelsConfig.Model,
		SmallModel:      c.ModelsConfig.SmallModel,
		ClassifierModel: c.ModelsConfig.ClassifierModel,
		SummarizerModel: c.ModelsConfig.SummarizerModel,
		ExtractModel:    c.ModelsConfig.ExtractModel,
		RefusalModel:    c.ModelsConfig.RefusalModel,
		SupervisorModel: c.ModelsConfig.SupervisorModel,
		DecisionModel:   c.ModelsConfig.DecisionModel,
	}, providers.ModelAliases, providers.DisabledProviders)
	if inUse == nil {
		inUse = make(map[string]struct{}, len(gen.ModelIDs))
	}
	for _, id := range gen.ModelIDs {
		inUse[llamaSwapProviderID+"/"+id] = struct{}{}
	}
	c.ContainerManager.SetModelsInUse(inUse)
}

// rewriteBaseURLsForSwap points every RESOLVER model of a routable lifecycle
// provider at the swap proxy base (bughunt 2026-11-30 H13). Without it the
// registered client configs keep dialing the provider's own loopback port,
// where nothing listens in swap mode: the proxy owns that port. Unroutable
// sidecar providers keep their direct baseURL (the hybrid contract,
// 9d37f68fc) - the proxy never serves them. resolver nil (degraded boot) or
// llama_swap disabled = zero rewrites.
//
// The rewrite is IDEMPOTENT (RG1-H1): the resolver remembers each model
// config's ORIGINAL dial target at first rewrite, and an entry already
// carrying the proxy base is re-resolved from that ORIGINAL - the same
// routine runs at boot and at every reload without a double-proxy hop. The
// paired restore lives in restoreBaseURLsFromSwap.
func rewriteBaseURLsForSwap(
	resolver *llm.Resolver,
	modelsCfg *config.ModelsConfig,
	providers *llm.ProvidersConfig,
	swap config.LlamaSwapConfig,
	logger *slog.Logger,
) {
	if resolver == nil || modelsCfg == nil || !swap.Enabled || providers == nil {
		return
	}
	proxyBase := fmt.Sprintf("http://127.0.0.1:%d/v1", swap.ResolvedPort())
	for providerID, provider := range providers.Providers {
		if provider.Lifecycle == nil || !llamaswap.Routable(provider.Lifecycle) {
			continue
		}
		rewritten := resolver.RewriteProviderBaseURLForSwap(providerID, proxyBase)
		if rewritten == 0 {
			logger.Debug("llama-swap baseURL rewrite: no resolver models for provider",
				"provider", providerID)
			continue
		}
		logger.Info("llama-swap mode: provider baseURL rewritten to the swap proxy",
			"provider", providerID,
			"models_rewritten", rewritten,
			"proxy_base_url", proxyBase)
	}
}

// restoreBaseURLsFromSwap is the reload-twin of rewriteBaseURLsForSwap
// (bughunt 2026-11-30 RG1-H1): with swap leaving active mode, every rewritten
// resolver model config of a routable provider reverts to its ORIGINAL dial
// target. The original survives per-model on the resolver (recorded at first
// rewrite), so restore works after ANY number of enable/disable cycles.
// Unroutable providers were never rewritten and carry nothing to restore.
func restoreBaseURLsFromSwap(resolver *llm.Resolver, providers *llm.ProvidersConfig, logger *slog.Logger) {
	if resolver == nil || providers == nil {
		return
	}
	for providerID, provider := range providers.Providers {
		if provider.Lifecycle == nil || !llamaswap.Routable(provider.Lifecycle) {
			continue
		}
		restored := resolver.RestoreProviderBaseURLs(providerID)
		if restored == 0 {
			continue
		}
		logger.Info("llama-swap disabled: provider baseURLs restored to their originals",
			"provider", providerID,
			"models_restored", restored)
	}
}

// applySwapURLTransition reconciles the resolver's dial targets with the
// CURRENT llama_swap enablement (RG1-H1). It is the reload-safe form of the
// boot rewrite: enabled -> rewrite all routable entries to the proxy
// (idempotent, re-resolved from the ORIGINALs); disabled -> restore every
// entry's ORIGINAL dial target. Both directions survive any number of
// enable/disable cycles. modelsCfg may be nil (treated as disabled).
func applySwapURLTransition(resolver *llm.Resolver, modelsCfg *config.ModelsConfig, providers *llm.ProvidersConfig, logger *slog.Logger) {
	if resolver == nil || providers == nil {
		return
	}
	enabled := modelsCfg != nil && modelsCfg.LlamaSwap.Enabled
	if enabled {
		rewriteBaseURLsForSwap(resolver, modelsCfg, providers, modelsCfg.LlamaSwap, logger)
		return
	}
	restoreBaseURLsFromSwap(resolver, providers, logger)
}

// llamaSwapLocalProvider synthesizes a lifecycle provider for one pulled-GGUF
// record so Generate emits it like any other model (F10). The spawn command
// carries the structural --port token the generator requires; llama-swap
// substitutes ${PORT} at swap time, so the literal is never dialed.
func llamaSwapLocalProvider(rec llm.ModelRecord) llm.ProviderConfig {
	key := llamaSwapLocalModelKey(rec)
	return llm.ProviderConfig{
		API: "openai",
		Lifecycle: &llm.RuntimeLifecycleConfig{
			Runtime:      "llama-cpp",
			ModelPath:    rec.File,
			SpawnCommand: []string{"llama-server", "--model", "${MODEL_PATH}", "--port", "0"},
			SpawnTimeout: int(llamaSwapSpawnTimeout / time.Second),
		},
		Models: map[string]llm.ModelDef{
			key: {Name: rec.Name},
		},
	}
}

// regenerateLlamaSwapConfig re-runs Generate + WriteLlamaSwapConfig from the
// current on-disk configs (C6 reload seam). Hooked into the SIGHUP reload
// path; best-effort — every failure logs and never fails the reload.
// Pulled-GGUF records queued while swap was active are folded into the
// regeneration and merged into the live endpoint registration.
func (d *Daemon) regenerateLlamaSwapConfig() {
	if d.components == nil || d.components.ContainerManager == nil {
		return
	}
	modelsCfg := d.components.ModelsConfig
	if fresh, err := config.LoadModelsConfigDefault(); err == nil && fresh != nil {
		modelsCfg = fresh
	} else if err != nil {
		d.logger.Debug("llama-swap regen: models config reload failed; using boot-time copy", "error", err)
	}
	providers, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		d.logger.Debug("llama-swap regen: providers config unavailable", "error", err)
		return
	}
	if !ShouldUseLlamaSwap(d.fullConfig, modelsCfg, providers) {
		// RG1-H1 (bughunt 2026-11-30): swap leaving active mode via reload
		// must REVERT the resolver's dial targets to their originals - the
		// boot-time rewrite (H13) otherwise leaves every model dialing the
		// now-unspawned proxy port until restart. No-op when nothing was
		// ever rewritten.
		restoreBaseURLsFromSwap(d.components.LLMResolver, providers, d.logger)
		return
	}

	// Swap active after the reload (RG1-H1): reconcile the resolver's dial
	// targets with CURRENT enablement. Idempotent (originals remembered at
	// first rewrite), so this both rewrites after a swap-enable reload and
	// keeps an already-active swap's targets correct.
	applySwapURLTransition(d.components.LLMResolver, modelsCfg, providers, d.logger)

	// Pending pulled GGUFs ride the regeneration: synthesize one lifecycle
	// provider per queued record over a COPY of the providers config.
	pending := d.components.ContainerManager.PendingSwapLocalModels()
	eff := *providers
	eff.Providers = make(map[string]llm.ProviderConfig, len(providers.Providers)+len(pending))
	maps.Copy(eff.Providers, providers.Providers)
	for _, rec := range pending {
		id := "llamaswap-local-" + llamaSwapLocalModelKey(rec)
		if _, dup := eff.Providers[id]; !dup {
			eff.Providers[id] = llamaSwapLocalProvider(rec)
		}
	}

	preload := llamaSwapPreloadIDs(modelsCfg, &eff)
	gen, err := llamaswap.Generate(&eff, modelsCfg, modelsCfg.LlamaSwap, preload)
	if err != nil {
		d.logger.Error("llama-swap regen: config generation failed; keeping the previous YAML", "error", err)
		return
	}
	if gen == nil {
		d.logger.Warn("llama-swap regen: no lifecycle provider produced a swap model; keeping the previous YAML")
		return
	}
	if err := WriteLlamaSwapConfig(modelsCfg.LlamaSwap, gen); err != nil {
		d.logger.Error("llama-swap regen: config write failed", "error", err)
		return
	}
	// Fold queued records into the LIVE registration so LlamaSwapModelIDs
	// (teardown/status mapping) sees them without a daemon restart.
	for _, rec := range pending {
		if err := LlamaSwapMergeLocalModel(d.components.ContainerManager, modelsCfg.LlamaSwap, rec); err != nil {
			d.logger.Warn("llama-swap regen: local model merge failed", "model", rec.Name, "error", err)
		}
	}
	d.logger.Info("llama-swap configuration regenerated",
		"models", len(gen.ModelIDs),
		"path", modelsCfg.LlamaSwap.ResolvedConfigPath())
}
