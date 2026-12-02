package daemon

// RG1-H1 pins (bughunt 2026-11-30): the H13 swap-proxy baseURL rewrite must
// survive config reload in BOTH directions.
//
// Red under the pre-fix code:
//   (a) boot-enable + reload-disable kept the proxy URLs on every resolver
//       model (dead dials until restart);
//   (b) boot-disable + reload-enable never rewrote at all;
//   (c) repeated enable cycles would double-proxy (RewriteProviderBaseURL
//       overwrote in place with no original memory);
//   (d) an unrelated reload is byte-identical (the shared invariant every
//       direction above depends on).
//
// Each pin builds its own llm.Resolver, and the ORIGINAL-baseURL memory is
// per-resolver state, so pins are isolated by construction.

import (
	"io"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

func rg1h1Logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// rg1h1Reload drives the reload seam the way reloadConfig does: a fresh
// models config read + the regenerateLlamaSwapConfig enablement branch. The
// Generate/Write tail needs a live daemon; the resolver transition is what
// these pins assert, so they call the transition + restore seam directly
// with the same arguments reloadConfig's call would carry.
func rg1h1Reload(resolver *llm.Resolver, modelsCfg *config.ModelsConfig, providers *llm.ProvidersConfig) {
	applySwapURLTransition(resolver, modelsCfg, providers, rg1h1Logger())
}

func rg1h1DialTargets(t *testing.T, resolver *llm.Resolver, providerID string) map[string]int {
	t.Helper()
	baseURLs, err := providerBaseURLsInResolver(resolver, providerID)
	if err != nil {
		t.Fatalf("provider %s: %v", providerID, err)
	}
	return baseURLs
}

// TestRG1H1_BootEnableThenReloadDisableRestoresOriginals pins (a): after a
// boot-enable, a reload with swap disabled must return every routable
// provider's resolver dial targets to their ORIGINAL baseURLs. Red before
// the fix: the proxy URLs persisted.
func TestRG1H1_BootEnableThenReloadDisableRestoresOriginals(t *testing.T) {
	providers := h13Providers(t)
	resolver := llm.NewResolver(providers, rg1h1Logger())
	models := h13ModelsCfg(true)
	c := &Components{
		ModelsConfig:     models,
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}
	registerLlamaSwapRuntime(c, &config.Config{}, providers, rg1h1Logger())

	// Reload with llama_swap disabled (the operator's config flip).
	rg1h1Reload(resolver, h13ModelsCfg(false), providers)

	want := map[string]string{
		"local-mlx": "http://127.0.0.1:8143/v1",
		"local":     "http://127.0.0.1:8080/v1",
	}
	for providerID, wantURL := range want {
		got := rg1h1DialTargets(t, resolver, providerID)
		if len(got) != 1 {
			t.Fatalf("provider %s: %d distinct dial targets after reload-disable, want exactly the original", providerID, len(got))
		}
		for url := range got {
			if url != wantURL {
				t.Fatalf("provider %s dial target = %q after reload-disable, want the ORIGINAL %q (the dead proxy port persisted)", providerID, url, wantURL)
			}
		}
	}
	// The unroutable sidecar was never rewritten and stays direct.
	for url := range rg1h1DialTargets(t, resolver, "router-sidecar") {
		if url != "http://127.0.0.1:8082/v1" {
			t.Fatalf("router-sidecar dial target = %q, want direct (hybrid contract)", url)
		}
	}
}

// TestRG1H1_BootDisableThenReloadEnableRewrites pins (b): a daemon booted
// with swap off must rewrite its resolver dial targets to the proxy when a
// reload turns swap on. Red before the fix: no rewrite ever ran on reload.
func TestRG1H1_BootDisableThenReloadEnableRewrites(t *testing.T) {
	providers := h13Providers(t)
	resolver := llm.NewResolver(providers, rg1h1Logger())
	c := &Components{
		ModelsConfig:     h13ModelsCfg(false),
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}
	// Boot feature-off: the legacy direct registration loop.
	registerDirectEndpointsForProviders(c, providers, rg1h1Logger())

	// Reload with llama_swap enabled.
	rg1h1Reload(resolver, h13ModelsCfg(true), providers)

	for _, providerID := range []string{"local-mlx", "local"} {
		for url := range rg1h1DialTargets(t, resolver, providerID) {
			if url != "http://127.0.0.1:8090/v1" {
				t.Fatalf("provider %s dial target = %q after reload-enable, want the proxy base (reload-enable never rewrote before the fix)", providerID, url)
			}
		}
	}
}

// TestRG1H1_EnableDisableCyclesAreIdempotent pins (c): enable ->
// disable -> enable x3 must leave the resolver exactly in the boot-enable
// state - no double-proxy hop, no drift. Red before the fix: the second
// enable against the in-place-overwritten resolver had no original to
// re-resolve from.
func TestRG1H1_EnableDisableCyclesAreIdempotent(t *testing.T) {
	providers := h13Providers(t)
	models := h13ModelsCfg(true)
	resolver := llm.NewResolver(providers, rg1h1Logger())
	c := &Components{
		ModelsConfig:     models,
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}
	registerLlamaSwapRuntime(c, &config.Config{}, providers, rg1h1Logger())

	bootState := map[string]map[string]int{}
	for _, providerID := range []string{"local-mlx", "local"} {
		bootState[providerID] = rg1h1DialTargets(t, resolver, providerID)
	}

	for i := 0; i < 3; i++ {
		rg1h1Reload(resolver, h13ModelsCfg(false), providers)
		rg1h1Reload(resolver, h13ModelsCfg(true), providers)
	}

	for _, providerID := range []string{"local-mlx", "local"} {
		got := rg1h1DialTargets(t, resolver, providerID)
		want := bootState[providerID]
		if len(got) != len(want) {
			t.Fatalf("provider %s: %d distinct dial targets after 3 cycles, want %d (boot-enable state)", providerID, len(got), len(want))
		}
		for url, n := range got {
			if url != "http://127.0.0.1:8090/v1" || n != want[url] {
				t.Fatalf("provider %s dial target %q x%d after 3 cycles, want the boot-enable state (double-proxy hop)", providerID, url, n)
			}
		}
	}
}

// TestRG1H1_RestoreAfterCyclesMatchesDirectBoot pins the complementary half
// of (c): after cycles, a final reload-disable must restore the exact
// original URLs the resolver carried before ANY rewrite.
func TestRG1H1_RestoreAfterCyclesMatchesDirectBoot(t *testing.T) {
	providers := h13Providers(t)
	resolver := llm.NewResolver(providers, rg1h1Logger())
	c := &Components{
		ModelsConfig:     h13ModelsCfg(true),
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}
	registerLlamaSwapRuntime(c, &config.Config{}, providers, rg1h1Logger())

	for i := 0; i < 3; i++ {
		rg1h1Reload(resolver, h13ModelsCfg(false), providers)
		rg1h1Reload(resolver, h13ModelsCfg(true), providers)
	}
	rg1h1Reload(resolver, h13ModelsCfg(false), providers)

	want := map[string]string{
		"local-mlx": "http://127.0.0.1:8143/v1",
		"local":     "http://127.0.0.1:8080/v1",
	}
	for providerID, wantURL := range want {
		for url := range rg1h1DialTargets(t, resolver, providerID) {
			if url != wantURL {
				t.Fatalf("provider %s dial target = %q after cycles+disable, want the original %q", providerID, url, wantURL)
			}
		}
	}
}

// TestRG1H1_NonSwapReloadLeavesTargetsByteIdentical pins (d): a reload that
// does not touch llama_swap enablement must leave every dial target
// byte-identical in both the enabled and the disabled steady state.
func TestRG1H1_NonSwapReloadLeavesTargetsByteIdentical(t *testing.T) {
	providers := h13Providers(t)

	// Enabled steady state: boot-enable, then a no-op reload (same config).
	resolver := llm.NewResolver(providers, rg1h1Logger())
	c := &Components{
		ModelsConfig:     h13ModelsCfg(true),
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}
	registerLlamaSwapRuntime(c, &config.Config{}, providers, rg1h1Logger())
	beforeEnabled := map[string]map[string]int{
		"local-mlx":      rg1h1DialTargets(t, resolver, "local-mlx"),
		"local":          rg1h1DialTargets(t, resolver, "local"),
		"router-sidecar": rg1h1DialTargets(t, resolver, "router-sidecar"),
	}
	rg1h1Reload(resolver, h13ModelsCfg(true), providers)
	for providerID, want := range beforeEnabled {
		got := rg1h1DialTargets(t, resolver, providerID)
		if len(got) != len(want) {
			t.Fatalf("enabled steady state, provider %s: %d distinct targets after no-op reload, want %d", providerID, len(got), len(want))
		}
		for url, n := range got {
			if want[url] != n {
				t.Fatalf("enabled steady state, provider %s: dial target %q x%d after no-op reload, want x%d", providerID, url, n, want[url])
			}
		}
	}

	// Disabled steady state: fresh resolver, direct boot, then a no-op
	// reload.
	resolver2 := llm.NewResolver(providers, rg1h1Logger())
	c2 := &Components{
		ModelsConfig:     h13ModelsCfg(false),
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver2,
	}
	registerDirectEndpointsForProviders(c2, providers, rg1h1Logger())
	beforeDisabled := map[string]map[string]int{
		"local-mlx":      rg1h1DialTargets(t, resolver2, "local-mlx"),
		"local":          rg1h1DialTargets(t, resolver2, "local"),
		"router-sidecar": rg1h1DialTargets(t, resolver2, "router-sidecar"),
	}
	rg1h1Reload(resolver2, h13ModelsCfg(false), providers)
	for providerID, want := range beforeDisabled {
		got := rg1h1DialTargets(t, resolver2, providerID)
		if len(got) != len(want) {
			t.Fatalf("disabled steady state, provider %s: %d distinct targets after no-op reload, want %d", providerID, len(got), len(want))
		}
		for url, n := range got {
			if want[url] != n {
				t.Fatalf("disabled steady state, provider %s: dial target %q x%d after no-op reload, want x%d", providerID, url, n, want[url])
			}
		}
	}
}

// TestRG1H1_DisabledReloadOnNeverRewrittenResolverIsNoOp pins the restore's
// inert-absent contract: a reload-disable on a resolver that was NEVER
// rewritten must not mutate anything (nothing recorded = nothing restored).
func TestRG1H1_DisabledReloadOnNeverRewrittenResolverIsNoOp(t *testing.T) {
	providers := h13Providers(t)
	resolver := llm.NewResolver(providers, rg1h1Logger())
	c := &Components{
		ModelsConfig:     h13ModelsCfg(false),
		ContainerManager: llm.NewRuntimeManager(nil),
		LLMResolver:      resolver,
	}
	registerDirectEndpointsForProviders(c, providers, rg1h1Logger())

	want := map[string]string{
		"local-mlx": "http://127.0.0.1:8143/v1",
		"local":     "http://127.0.0.1:8080/v1",
	}
	for providerID, wantURL := range want {
		if n := resolver.RestoreProviderBaseURLs(providerID); n != 0 {
			t.Fatalf("provider %s: restore touched %d models on a never-rewritten resolver", providerID, n)
		}
		for url := range rg1h1DialTargets(t, resolver, providerID) {
			if url != wantURL {
				t.Fatalf("provider %s dial target = %q, restore mutated a never-rewritten resolver", providerID, url)
			}
		}
	}
}
