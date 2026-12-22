package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// tool_timeout_reload_test.go — issue #263 pin: the [tools] timeout knobs
// must re-arm on config reload, not only at boot. Pins the SHARED arming
// seam (armToolRegistryTimeouts) that both reload paths (SIGHUP
// reloadConfig and the config-sync meept.json5 hook) call, verifying the
// live budget through the registry's TimeoutBudgetFor reader — the exact
// lane Execute resolves every call through (minus the clock). The timed
// end-to-end behavior (A times out, B succeeds) is pinned in-package at
// internal/tools/registry_timeout_reload_test.go.

// bootRegistryWithTools boots REAL components (real NewComponents wiring)
// under a [tools] block, returning the boot-armed registry.
func bootRegistryWithTools(t *testing.T, toolsCfg config.ToolsConfig) *tools.Registry {
	t.Helper()
	cfg, _ := skillToolsTestConfig(t)
	cfg.Tools = toolsCfg
	comps := newSkillToolsTestComponents(t, cfg)
	if comps.ToolRegistry == nil {
		t.Fatal("boot left ToolRegistry nil")
	}
	return comps.ToolRegistry
}

// reloadProbe satisfies tools.Tool: ToolDefaults supplies the defaults
// (never actually executed here — only its TimeoutMs shape feeds
// TimeoutBudgetFor).
type reloadProbe struct {
	tools.ToolDefaults
}

func (reloadProbe) Name() string        { return "reload_probe" }
func (reloadProbe) Description() string { return "timeoutFor probe" }
func (reloadProbe) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object", Properties: map[string]llm.ParameterProperty{}}
}
func (reloadProbe) Execute(_ context.Context, _ map[string]any) (any, error) {
	return "done", nil
}

// TestTimeoutReArmBootAReloadBThroughRealRegistry: boot with config A
// (default 30s, override on "tool_a" only), then reload with config B
// (default 90s, override moved to "tool_b") and assert the SAME registry
// instance reports B — arm A → reload B → registry reports B, no
// restart, no rebuild.
func TestTimeoutReArmBootAReloadBThroughRealRegistry(t *testing.T) {
	reg := bootRegistryWithTools(t, config.ToolsConfig{
		DefaultTimeoutSecs: 30,
		Timeouts:           map[string]int{"tool_a": 5},
	})

	// Boot A is live.
	if got := reg.TimeoutBudgetFor("plain", reloadProbe{}); got != 30*time.Second {
		t.Fatalf("boot A default = %v, want 30s", got)
	}
	if got := reg.TimeoutBudgetFor("tool_a", reloadProbe{}); got != 5*time.Second {
		t.Fatalf("boot A override tool_a = %v, want 5s", got)
	}

	// Reload with B: default 90s, override moved to tool_b.
	armToolRegistryTimeouts(reg, &config.Config{Tools: config.ToolsConfig{
		DefaultTimeoutSecs: 90,
		Timeouts:           map[string]int{"tool_b": 45},
	}})

	if got := reg.TimeoutBudgetFor("plain", reloadProbe{}); got != 90*time.Second {
		t.Fatalf("after reload, default = %v, want 90s (config B live, no restart)", got)
	}
	if got := reg.TimeoutBudgetFor("tool_b", reloadProbe{}); got != 45*time.Second {
		t.Fatalf("after reload, tool_b override = %v, want 45s", got)
	}
	if got := reg.TimeoutBudgetFor("tool_a", reloadProbe{}); got != 90*time.Second {
		t.Fatalf("after reload, removed tool_a override resolved %v, want the new 90s default", got)
	}
}

// TestTimeoutReArmDisarmLane pins the reload DIS-arm lane: boot armed at
// 120s, reload sets default_timeout_secs = 0 → the wrapper is off (0 =
// do-not-wrap), symmetric with the boot path's skip-arming shape.
func TestTimeoutReArmDisarmLane(t *testing.T) {
	reg := bootRegistryWithTools(t, config.ToolsConfig{DefaultTimeoutSecs: 120})
	if got := reg.TimeoutBudgetFor("plain", reloadProbe{}); got != 120*time.Second {
		t.Fatalf("boot = %v, want 120s", got)
	}

	armToolRegistryTimeouts(reg, &config.Config{Tools: config.ToolsConfig{DefaultTimeoutSecs: 0}})
	if got := reg.TimeoutBudgetFor("plain", reloadProbe{}); got != 0 {
		t.Fatalf("after disarm reload, budget = %v, want 0 (wrapper disabled)", got)
	}
}

// TestTimeoutReArmNilSafe: nil registry / nil config must not panic (the
// reload runs against a Components whose ToolRegistry may be nil when the
// registry stage was skipped).
func TestTimeoutReArmNilSafe(t *testing.T) {
	armToolRegistryTimeouts(nil, &config.Config{})
	armToolRegistryTimeouts(tools.NewRegistry(nil), nil)
}

// TestTimeoutReArmUnsetBlockDisarms pins the unset-block case: an unset
// [tools] resolves DefaultTimeoutSecs = 0 (DefaultConfig applies its own
// defaults at load time), so a reload of such a config must disarm, not
// leave a stale budget live.
func TestTimeoutReArmUnsetBlockDisarms(t *testing.T) {
	reg := bootRegistryWithTools(t, config.ToolsConfig{DefaultTimeoutSecs: 60})
	armToolRegistryTimeouts(reg, &config.Config{}) // no [tools] section
	if got := reg.TimeoutBudgetFor("plain", reloadProbe{}); got != 0 {
		t.Fatalf("reload of an unset [tools] block left budget %v, want 0 (disarmed)", got)
	}
}
