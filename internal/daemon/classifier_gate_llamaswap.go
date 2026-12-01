package daemon

// F-D8 classifier boot gate over the llama-swap endpoint (llama-swap-runtime
// tree, 02-daemon-integration/03-fd8-preload.md, contract C5).
//
// While llama-swap is active (leaf 01 registered the ONE swap proxy endpoint
// under llamaSwapProviderID and skipped per-provider lifecycle
// registration), the classifier chain's local members are served BY THE SWAP
// ENDPOINT, not by their own lifecycle runtimes. The F-D8 invariant keeps
// holding unchanged: this file resolves the chain's runtime meta to the swap
// endpoint (host 127.0.0.1, port from the models config llama_swap block)
// and waits on the SAME health-checker StartAll armed, within the swap
// endpoint's configured window (spawn timeout + threshold x interval). The
// classifier model ships in hooks.preload (leaf 01's registration feeds the
// generator), so llama-swap loads it at startup and /health goes green fast.
//
// ctx-size check: under swap the spawned argv is the GENERATED llama-swap cmd
// (llamaswap.Generate leaves every token verbatim except the --port/--host
// transform), so the check reads the generated YAML's cmd lines — the
// shipped `--ctx-size 32768` passes, an over-limit fixture refuses boot —
// instead of the provider lifecycle spawn_command, which swap mode never
// spawns. The non-swap path (classifier_boot_gate.go) is untouched.
//
// Failure semantics are byte-identical to the legacy gate: ERROR log + clean
// shutdown + non-zero exit happen in daemon.go's caller; this file only
// returns the fatal error.
//
// Cloud-only chains (no lifecycle member in the classifier chain) skip the
// gate entirely: no wait, no error — even under a swap-enabled config.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/llm/llamaswap"
)

// classifierRefSwapServed reports whether a "provider/model" chain ref is
// served by the swap endpoint: its provider carries a lifecycle block on a
// loopback baseURL AND the lifecycle spawn_command is routable — declares a
// --port token (llamaswap.Routable) — which is exactly the membership rule
// the swap generator applied (bughunt 2026-11-30 H11: a lifecycle provider
// whose spawn_command declares no --port, the hybrid mode's unroutable
// sidecar per 9d37f68fc, never became a swap models: entry, so treating it
// as swap-served demanded a swap endpoint that does not exist and the gate
// died on the registration gap). An unroutable lifecycle member therefore
// classifies DIRECT-served and is health-waited on its own endpoint by the
// H12 lane below.
func classifierRefSwapServed(providers *llm.ProvidersConfig, ref string) (providerID, modelKey string, ok bool) {
	i := strings.Index(ref, "/")
	if i <= 0 || i == len(ref)-1 || providers == nil {
		return "", "", false
	}
	provID, key := ref[:i], ref[i+1:]
	p, exists := providers.Providers[provID]
	if !exists || p.Lifecycle == nil || !llamaswap.Routable(p.Lifecycle) || !llm.IsLoopbackBaseURL(p.Options.BaseURL) {
		return "", "", false
	}
	return provID, key, true
}

// classifierRefDirectServed reports whether a "provider/model" chain ref is a
// LOCAL runtime served on its OWN endpoint rather than by the swap proxy
// (bughunt 2026-11-30 H12): a lifecycle block on a loopback baseURL whose
// spawn_command is unroutable (no --port token — the hybrid mode keeps such
// sidecars registered directly by registerDirectUnroutableRuntimes). These
// members must be health-waited like any plain local runtime: the invariant
// "every local classifier chain member is healthy before serving" holds in
// hybrid mode too.
func classifierRefDirectServed(providers *llm.ProvidersConfig, ref string) (providerID, modelKey string, ok bool) {
	i := strings.Index(ref, "/")
	if i <= 0 || i == len(ref)-1 || providers == nil {
		return "", "", false
	}
	provID, key := ref[:i], ref[i+1:]
	p, exists := providers.Providers[provID]
	if !exists || p.Lifecycle == nil || llamaswap.Routable(p.Lifecycle) || !llm.IsLoopbackBaseURL(p.Options.BaseURL) {
		return "", "", false
	}
	return provID, key, true
}

// llamaswapGeneratedCmds regenerates the swap YAML (preload-free — the
// preload list never alters cmd lines) and returns model ID -> generated cmd
// argv, read from the generator's Cmds map (llamaswap.Generated) — the SAME
// strings the emitted `cmd:` lines carry, with no YAML re-parse. A nil map
// means "no generated data" (generation refused or produced nothing): the
// ctx-size check then has nothing to compare, and the swap-endpoint
// registration-gap fatal below covers the boot refusal.
func llamaswapGeneratedCmds(
	providers *llm.ProvidersConfig,
	modelsCfg *config.ModelsConfig,
	swap config.LlamaSwapConfig,
) map[string][]string {
	if providers == nil {
		return nil
	}
	gen, err := llamaswap.Generate(providers, modelsCfg, swap, nil)
	if err != nil || gen == nil {
		return nil
	}
	out := make(map[string][]string, len(gen.Cmds))
	for id, cmd := range gen.Cmds {
		out[id] = strings.Fields(cmd)
	}
	return out
}

// checkLlamaCtxSizeLimitGenerated is the swap-mode ctx-size check (T2): the
// spawned argv under llama-swap is the GENERATED cmd, so --ctx-size is read
// from the generated YAML's cmd lines, per lifecycle provider model, against
// every declared context_limit. Error wording mirrors checkLlamaCtxSizeLimit's;
// the value is never clamped and never ignored. Runs over ALL lifecycle
// providers, not only chain members: swap mode never spawns any of them
// directly, so the same refusal must cover each.
func checkLlamaCtxSizeLimitGenerated(
	providers *llm.ProvidersConfig,
	modelsCfg *config.ModelsConfig,
	swap config.LlamaSwapConfig,
) error {
	cmds := llamaswapGeneratedCmds(providers, modelsCfg, swap)
	if len(cmds) == 0 {
		return nil
	}
	ids := make([]string, 0, len(providers.Providers))
	for id := range providers.Providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var errs []error
	for _, id := range ids {
		provider := providers.Providers[id]
		if provider.Lifecycle == nil {
			continue
		}
		modelKeys := make([]string, 0, len(provider.Models))
		for key := range provider.Models {
			modelKeys = append(modelKeys, key)
		}
		sort.Strings(modelKeys)
		for _, key := range modelKeys {
			cmd, ok := cmds[llamaswap.ModelIDFor(provider.Options.DefaultModel, id, key)]
			if !ok {
				continue
			}
			ctxSize, has, perr := parseSpawnCtxSize(cmd)
			if perr != nil {
				errs = append(errs, fmt.Errorf("provider %q generated swap cmd: %w", id, perr))
				continue
			}
			if !has {
				continue
			}
			limit := provider.Models[key].ContextLimit
			if limit <= 0 || ctxSize <= limit {
				continue
			}
			errs = append(errs, fmt.Errorf(
				"%w: provider %q model %q --ctx-size %d exceeds context_limit %d (endpoint %s, generated swap cmd %q)",
				errLlamaCtxSizeExceedsLimit, id, key, ctxSize, limit,
				provider.Options.BaseURL, strings.Join(cmd, " ")))
		}
	}
	return errors.Join(errs...)
}

// swapGateHealthInterval/Timeout are the standalone gate checker's cadence:
// short enough that a preloaded (warm) /health passes promptly inside the
// unchanged gate window, while a loading proxy still gets the full window.
// These are gate-only polling knobs — the gate's failure window itself is
// swapGateWindow() below and is unchanged.
const (
	llamaSwapGateHealthInterval = 500 * time.Millisecond
	llamaSwapGateHealthTimeout  = 5 * time.Second
)

// swapGateWindow is the llama-swap endpoint's health window, derived from
// leaf 01's registration constants (llamaSwapRuntimeConfig builds the swap
// endpoint's RuntimeConfig from exactly these values: spawn timeout +
// threshold x interval) — the C5 "window unchanged" shape, computed without
// reaching into the manager's unexported config store.
func swapGateWindow() time.Duration {
	return llamaSwapSpawnTimeout +
		time.Duration(llamaSwapHealthThreshold)*llamaSwapHealthInterval
}

// swapGateMeta builds the classifier runtime meta for one swap-served chain
// member, resolved to the SWAP endpoint: host 127.0.0.1, the resolved proxy
// port from the models config, health window = the swap endpoint's own
// (spawn timeout + threshold x interval, leaf 01's registration constants),
// spawn command = the registered swap proxy argv, model path = the provider
// lifecycle's declared path (the generated YAML embeds the same path).
// CtxSize comes from the GENERATED cmd when the flag is present.
func swapGateMeta(
	providers *llm.ProvidersConfig,
	swap config.LlamaSwapConfig,
	cmds map[string][]string,
	providerID, modelKey string,
) classifierRuntimeMeta {
	provider := providers.Providers[providerID]

	meta := classifierRuntimeMeta{
		ProviderID:   providerID,
		Endpoint:     fmt.Sprintf("http://127.0.0.1:%d", swap.ResolvedPort()),
		HealthWindow: swapGateWindow(),
		SpawnCommand: llamaSwapSpawnCommand(swap),
	}
	if cmd, ok := cmds[llamaswap.ModelIDFor(provider.Options.DefaultModel, providerID, modelKey)]; ok {
		if n, has, perr := parseSpawnCtxSize(cmd); perr == nil && has {
			meta.CtxSize = n
			meta.HasCtxSize = true
		}
	}
	if p := strings.TrimSpace(provider.Lifecycle.ModelPath); p != "" {
		meta.ModelPath = p
	} else if p := strings.TrimSpace(provider.Lifecycle.ModelPaths[modelKey]); p != "" {
		meta.ModelPath = p
	}
	return meta
}

// classifierBootGateFn is the F-D8 gate signature shared by the legacy and
// llama-swap implementations. The providers config is an explicit argument:
// the caller passes the providers snapshot it holds, and in swap mode
// runClassifierBootGate substitutes the REGISTRATION-time snapshot
// (stashBootProvidersSnapshot, bughunt 2026-11-30 B6) so the selector's
// decision and the gate's classification are the same loaded snapshot -
// components.go loads it once per boot and the gate never re-reads
// providers.json.
type classifierBootGateFn func(
	ctx context.Context,
	logger *slog.Logger,
	modelsCfg *config.ModelsConfig,
	providers *llm.ProvidersConfig,
	mgr *llm.RuntimeManager,
	failFast bool,
) error

// legacyClassifierBootGateFn adapts the pre-swap gate to the shared shape.
// It ignores the preloaded providers argument and keeps its own load, so the
// legacy path stays byte-identical to its original call site.
func legacyClassifierBootGateFn(
	ctx context.Context,
	logger *slog.Logger,
	modelsCfg *config.ModelsConfig,
	_ *llm.ProvidersConfig,
	mgr *llm.RuntimeManager,
	failFast bool,
) error {
	return gateClassifierRuntimeHealth(ctx, logger, modelsCfg, failFast, mgr)
}

// selectClassifierBootGate is the SINGLE F-D8 selection point used by the
// production boot path. The swap gate is chosen iff ShouldUseLlamaSwap holds
// for the SAME config/providers snapshot that registration used; otherwise
// the legacy gate is returned. Keeping the decision in one function lets the
// selection pin prove a swap boot cannot fall back to the legacy gate (which
// would demand a per-provider health checker that swap mode never registers).
func selectClassifierBootGate(
	daemonCfg *config.Config,
	modelsCfg *config.ModelsConfig,
	providers *llm.ProvidersConfig,
) classifierBootGateFn {
	if ShouldUseLlamaSwap(daemonCfg, modelsCfg, providers) {
		return gateClassifierRuntimeHealthLlamaSwap
	}
	return legacyClassifierBootGateFn
}

// runClassifierBootGate is the production seam daemon.Run calls after
// StartAll: it selects and executes the F-D8 gate. It preserves the call
// site's nil-fullConfig guard/fail-fast semantics: a nil daemon config means
// no boot gate runs (handled by the caller), so selection here is only made
// with a non-nil config.
//
// Snapshot handoff (bughunt 2026-11-30 B6): when swap registration stashed
// its providers snapshot, THAT snapshot - not the caller's fresh load - is
// what selects and classifies. A providers.json edit between registration
// (components.go) and the gate (daemon.Run) therefore cannot flip
// ShouldUseLlamaSwap mid-boot. No swap registration ran => the caller's
// argument is used unchanged (the legacy path).
func runClassifierBootGate(
	ctx context.Context,
	daemonCfg *config.Config,
	logger *slog.Logger,
	modelsCfg *config.ModelsConfig,
	providers *llm.ProvidersConfig,
	mgr *llm.RuntimeManager,
	failFast bool,
) error {
	if stashed, ok := stashedBootProvidersSnapshot(); ok {
		providers = stashed
	}
	return selectClassifierBootGate(daemonCfg, modelsCfg, providers)(
		ctx, logger, modelsCfg, providers, mgr, failFast,
	)
}

// classifierDirectProberFor resolves a direct-served chain member's health
// prober through the runtime manager (the same GetHealthChecker shape the
// legacy gate uses). The checker's own wait honors the process-alive probe,
// so a dead sidecar child cannot read healthy through a foreign listener.
func classifierDirectProberFor(mgr *llm.RuntimeManager, providerID string) (classifierRuntimeProber, bool) {
	if mgr == nil {
		return nil, false
	}
	hc, ok := mgr.GetHealthChecker(providerID)
	if !ok || hc == nil {
		return nil, false
	}
	return classifierRuntimeProberFunc(hc.WaitForHealthy), true
}

// gateClassifierRuntimeHealthLlamaSwap is the F-D8 gate entry point used
// while llama-swap is ACTIVE. daemon.Run reaches it through
// runClassifierBootGate -> selectClassifierBootGate below: the selector uses
// the SAME ShouldUseLlamaSwap predicate that armed registration in
// components.go, so a swap boot cannot fall through to the legacy gate (which
// demands a per-provider checker swap mode never registers). The selection is
// pinned by classifier_gate_llamaswap_selection_test.go; the gate's health
// behavior is pinned by classifier_gate_llamaswap_test.go. Contract C5:
//
//   - the classifier chain resolves through classifierChainRefs unchanged;
//   - every chain member that is a local spawned runtime (lifecycle block on
//     a loopback baseURL) is served by the swap endpoint, so ONE health wait
//     on the swap proxy's checker covers the whole chain;
//   - the window is the swap endpoint's own (spawn timeout +
//     threshold x interval) — the same shape as the per-provider window;
//   - a cloud-only chain (no lifecycle member) skips the gate entirely: no
//     wait, no error, even under a swap-enabled config;
//   - a chain-swap-served boot with NO registered swap runtime (mgr nil, or
//     the endpoint/config missing) is a fatal registration gap, mirroring
//     the legacy gate's "not registered" refusal;
//   - the ctx-size check reads the GENERATED swap cmd, not the unspawned
//     lifecycle spawn_command;
//   - failure semantics are unchanged: return the fatal error and let the
//     caller log ERROR, shut down cleanly, and exit non-zero.
func gateClassifierRuntimeHealthLlamaSwap(
	ctx context.Context,
	logger *slog.Logger,
	modelsCfg *config.ModelsConfig,
	providers *llm.ProvidersConfig,
	mgr *llm.RuntimeManager,
	failFast bool,
) error {
	swap := modelsCfg.LlamaSwap
	if err := checkLlamaCtxSizeLimitGenerated(providers, modelsCfg, swap); err != nil {
		return err
	}
	if !failFast {
		logger.Debug("Classifier boot fail-fast disabled; skipping runtime health gate (llama-swap mode)")
		return nil
	}
	refs := classifierChainRefs(modelsCfg, providers)
	if len(refs) == 0 {
		logger.Debug("No classifier model configured; skipping classifier runtime health gate (llama-swap mode)")
		return nil
	}

	// Swap-served and direct-served members of the chain. Cloud-only members
	// (and bare alias names that resolve to nothing local) contribute
	// nothing. The two lanes are disjoint: a chain member served by the swap
	// proxy (routable lifecycle) goes to the swap wait, a member the hybrid
	// mode kept on its own endpoint (unroutable lifecycle, bughunt
	// 2026-11-30 H12) goes to the per-provider direct wait — the same
	// /health wait the legacy gate applies.
	type swapMember struct{ providerID, modelKey string }
	var members []swapMember
	var directRefs []string
	for _, ref := range refs {
		if provID, key, ok := classifierRefSwapServed(providers, ref); ok {
			members = append(members, swapMember{provID, key})
			continue
		}
		if _, _, ok := classifierRefDirectServed(providers, ref); ok {
			directRefs = append(directRefs, ref)
		}
	}
	// DIRECT-served members are health-waited FIRST, through the registered
	// runtime manager exactly like the legacy gate (the hybrid registration
	// in registerDirectUnroutableRuntimes put their checkers there). A dead
	// sidecar endpoint fails the gate closed, naming the dead endpoint; the
	// swap lane below only runs once every direct member proved healthy.
	for _, ref := range directRefs {
		provID, key, _ := strings.Cut(ref, "/")
		dmeta, dok := classifierRuntimeMetaFor(providers, provID, key)
		if !dok {
			continue
		}
		dprober, pok := classifierDirectProberFor(mgr, provID)
		if !pok {
			return fmt.Errorf(
				"classifier runtime for provider %q (endpoint %s, ctx_size %s) is not registered; "+
					"model_path %q, spawn_command %q — fix the lifecycle block in models.json5 "+
					"or set orchestrator.classifier_boot_fail_fast=false to skip this gate",
				dmeta.ProviderID, dmeta.Endpoint, formatCtxSize(dmeta), dmeta.ModelPath,
				strings.Join(dmeta.SpawnCommand, " "))
		}
		logger.Info("Waiting for direct classifier runtime health (llama-swap hybrid mode)",
			"provider", dmeta.ProviderID,
			"endpoint", dmeta.Endpoint,
			"ctx_size", formatCtxSize(dmeta),
			"health_window", dmeta.HealthWindow)
		if err := dprober.WaitForHealthy(ctx, dmeta.HealthWindow); err != nil {
			return fmt.Errorf(
				"classifier runtime on %s not healthy after %s (provider %q, model_path %q, "+
					"ctx_size %s, spawn_command %q): %w — an unhealthy local classifier at boot is a "+
					"platform failure; check the model path, ctx-size, and port, then restart, or set "+
					"orchestrator.classifier_boot_fail_fast=false to tolerate degraded classification",
				dmeta.Endpoint, dmeta.HealthWindow, dmeta.ProviderID, dmeta.ModelPath,
				formatCtxSize(dmeta), strings.Join(dmeta.SpawnCommand, " "), err)
		}
		logger.Info("Direct classifier runtime healthy (llama-swap hybrid mode)",
			"provider", dmeta.ProviderID, "endpoint", dmeta.Endpoint)
	}
	if len(members) == 0 {
		if len(directRefs) > 0 {
			// Hybrid chain with only direct members: every direct lane
			// above already waited and passed; nothing swap-served remains.
			return nil
		}
		logger.Info("Classifier chain is cloud-only; no local runtime health gate applies (llama-swap mode)",
			"chain_refs", refs)
		return nil
	}

	if mgr == nil {
		return fmt.Errorf(
			"classifier chain members %v are llama-swap served but no runtime manager exists; "+
				"the swap endpoint must be registered before the classifier gate runs", refs)
	}
	endpointKey := llamaSwapEndpointKey(swap)
	hc, hcOK := mgr.GetHealthChecker(llamaSwapProviderID)
	if !hcOK || hc == nil {
		return fmt.Errorf(
			"classifier runtime for the llama-swap endpoint %s (endpoint_key %s) has no health checker; "+
				"the proxy must be registered before the classifier gate runs",
			fmt.Sprintf("http://127.0.0.1:%d", swap.ResolvedPort()), endpointKey)
	}

	// The swap proxy's REGISTERED checker is bound (by RegisterConfig) to the
	// proxy's RuntimeProcess, and StartAll runs CONCURRENTLY with this gate —
	// the proxy's pid may not exist yet (pid 0 -> probe false), and a
	// probe-pinned unhealthy verdict would outlive a warm /health forever.
	// llama-swap is infrastructure, not the served runtime: its /health
	// verdict IS the gate's fact (a dead proxy stops answering /health, so
	// the endpoint-only mode still fails the gate on a crashed proxy).
	//
	// Do NOT clear the registered checker's probe to get endpoint-only
	// semantics: SetProcessAliveProbe(nil) is PERMANENT (health_checker.go
	// stores the fn), leaving a dead swap proxy with a foreign listener on
	// its port reading healthy for the daemon's lifetime — against the
	// internal/daemon/AGENTS.md invariant "Health requires a live process".
	// Wait on a STANDALONE checker instead (the documented nil-probe
	// contract: only the endpoint is consulted), which leaves the registered
	// checker's probe untouched. The lookup above stays as the registration
	// gap fatal, and the failure shape below is unchanged.
	gateCheckCfg := &llm.RuntimeConfig{
		HealthEndpoint:  "/health",
		HealthInterval:  llamaSwapGateHealthInterval,
		HealthTimeout:   llamaSwapGateHealthTimeout,
		HealthThreshold: llamaSwapHealthThreshold,
	}
	gateCheck := llm.NewHealthChecker(gateCheckCfg, fmt.Sprintf("http://127.0.0.1:%d", swap.ResolvedPort()))
	gateCheck.Start(ctx)
	defer gateCheck.Stop()

	cmds := llamaswapGeneratedCmds(providers, modelsCfg, swap)
	meta := swapGateMeta(providers, swap, cmds, members[0].providerID, members[0].modelKey)
	logger.Info("Waiting for llama-swap classifier runtime health",
		"provider", members[0].providerID,
		"endpoint", meta.Endpoint,
		"endpoint_key", endpointKey,
		"chain_refs", refs,
		"ctx_size", formatCtxSize(meta),
		"health_window", meta.HealthWindow)
	if err := gateCheck.WaitForHealthy(ctx, meta.HealthWindow); err != nil {
		return fmt.Errorf(
			"classifier runtime on %s (llama-swap endpoint %s) not healthy after %s (provider %q, model_path %q, "+
				"ctx_size %s, spawn_command %q): %w — an unhealthy local classifier at boot is a "+
				"platform failure; check the model path, ctx-size, and port, then restart, or set "+
				"orchestrator.classifier_boot_fail_fast=false to tolerate degraded classification",
			meta.Endpoint, endpointKey, meta.HealthWindow, meta.ProviderID, meta.ModelPath,
			formatCtxSize(meta), strings.Join(meta.SpawnCommand, " "), err)
	}
	logger.Info("llama-swap classifier runtime healthy",
		"provider", members[0].providerID, "endpoint", meta.Endpoint)
	return nil
}
