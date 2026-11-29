package daemon

// F-D8 production-arming pin: the daemon's boot gate selection is driven by
// the REAL selector used at the daemon.go call site. A test that called
// gateClassifierRuntimeHealthLlamaSwap directly would be vacuous -- the bug
// was that production never selected it. Here the selector's output is
// compared by pointer to both gates and exercised through a manager that
// carries ONLY the synthetic 'llama-swap' checker (the registration shape in
// components.go). Under swap config, selecting the legacy gate yields the
// fatal "not registered" verdict; selecting the swap gate passes. With the
// feature off, the legacy gate is selected verbatim.

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// TestSelectClassifierBootGateSwapModeUsesSwapGate pins the positive half:
// enabled llama_swap + a lifecycle provider selects the swap gate, and the
// selected function passes against a manager with no legacy checker at all.
func TestSelectClassifierBootGateSwapModeUsesSwapGate(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)
	mgr := llm.NewRuntimeManager(nil)
	registerGateSwapEndpoint(t, mgr, "llama-cpp:127.0.0.1:"+itoa(f.swapPort), f.stubURL, f.swapCfg)

	selected := selectClassifierBootGate(&config.Config{}, f.models, f.providers)
	if selected == nil {
		t.Fatal("selectClassifierBootGate returned nil under swap config")
	}
	if want := reflect.ValueOf(gateClassifierRuntimeHealthLlamaSwap).Pointer(); reflect.ValueOf(selected).Pointer() != want {
		t.Fatalf("selected gate is not gateClassifierRuntimeHealthLlamaSwap; a swap boot would fall back to the legacy gate and fail with 'local-gguf not registered'")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := selected(ctx, gateLog(), f.models, f.providers, mgr, true); err != nil {
		t.Fatalf("selected swap gate failed against a warm swap endpoint: %v", err)
	}

	// The legacy gate over the same world fails: swap mode registers no
	// per-provider checker, which is the original fresh-install boot failure.
	legacyErr := legacyClassifierBootGateFn(ctx, gateLog(), f.models, f.providers, mgr, true)
	if legacyErr == nil || !strings.Contains(legacyErr.Error(), "not registered") {
		t.Fatalf("legacy gate over a swap-only manager = %v, want a 'not registered' fatal (the bug this selector prevents)", legacyErr)
	}
}

// TestSelectClassifierBootGateLegacyModeUsesLegacyGate pins the negative half:
// with llama_swap disabled the selector returns the legacy gate (byte-identical
// behavior), regardless of lifecycle providers in the config.
func TestSelectClassifierBootGateLegacyModeUsesLegacyGate(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)
	models := *f.models
	models.LlamaSwap = config.LlamaSwapConfig{} // feature off

	selected := selectClassifierBootGate(&config.Config{}, &models, f.providers)
	if selected == nil {
		t.Fatal("selectClassifierBootGate returned nil with llama_swap disabled")
	}
	if want := reflect.ValueOf(legacyClassifierBootGateFn).Pointer(); reflect.ValueOf(selected).Pointer() != want {
		t.Fatalf("selected gate is not the legacy gate with llama_swap disabled; the non-swap boot path must stay byte-identical")
	}
}

// TestRunClassifierBootGateUsesSelectedGate drives the FULL production seam
// (not just the selector): a swap-config boot with a warm swap endpoint and
// no local checker must pass through runClassifierBootGate. Reverting the
// selector to legacy makes this fail with 'not registered'.
func TestRunClassifierBootGateUsesSelectedGate(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)
	mgr := llm.NewRuntimeManager(nil)
	registerGateSwapEndpoint(t, mgr, "llama-cpp:127.0.0.1:"+itoa(f.swapPort), f.stubURL, f.swapCfg)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := runClassifierBootGate(ctx, &config.Config{}, gateLog(), f.models, f.providers, mgr, true); err != nil {
		t.Fatalf("production boot gate seam failed under swap config: %v", err)
	}
}
