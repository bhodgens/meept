//go:build e2e

// G-INT gate suite (plans/20261218-review-hardening, HI-3 registry tool
// timeout; matrix rows F2). In-process against the real internal/tools
// Registry — the same ExecGate-pin style as internal/tools/registry_gate_test.go,
// relocated to the e2e tier per Dispatch Addendum A1.
//
// Consumed contract symbols (frozen names):
//
//	config.Config.Tools.DefaultTimeoutSecs   (tools.default_timeout_secs, default 120)
//	config.Config.Tools.Timeouts             (per-tool override map, keyed by tool name)
//	tools.Registry test arm SetDefaultToolTimeout(time.Duration) (the registry-level
//	  arm leaf 03 must provide for the daemon's config wiring; pinned by this gate)
//	tools.ErrToolTimeout + "TOOL_TIMEOUT" ErrCode (exist today for the per-tool
//	  TimeoutMs lane — this gate pins the REGISTRY wrapper that does not exist yet)
//
// RED: the config fields are unknown (compile). Once shipped, the wrapper
// assertions fail today because Registry.Execute has no timeout wrapper.
package harden_completion

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// timeoutGateLogger duplicates the completion-gate dev-null logger under a
// leaf-03-owned name (Addendum A1 point 4: shared helpers between
// split-landing gate files are duplicated, not hoisted — a hoisted helper
// would collide when leaf 01 lifts its token and both files build together).
type timeoutGateDevNull struct{}

func (timeoutGateDevNull) Write(p []byte) (int, error) { return len(p), nil }

func timeoutGateLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(timeoutGateDevNull{}, nil))
}

// hangingTool blocks until its ctx is cancelled, then returns the ctx error
// — the "tool ignores cooperative budget" shape HI-3's registry wrapper
// must survive. Declares TimeoutMs()=0: no self-timeout, so the wrapper
// applies.
type hangingTool struct {
	tools.ToolDefaults
	name    string
	blockOn context.Context //nolint:unused // documents intent; Execute waits on its OWN ctx
}

func (h *hangingTool) Name() string        { return h.name }
func (h *hangingTool) Description() string { return "gate fixture that never returns on its own" }
func (h *hangingTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object"}
}
func (h *hangingTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// fastTool returns immediately with a sentinel payload; used for the
// declare-and-respect no-behavior-change pins and the MCP-exempt shape.
type fastTool struct {
	tools.ToolDefaults
	name string
	hold time.Duration
}

func (f *fastTool) Name() string        { return f.name }
func (f *fastTool) Description() string { return "gate fixture returning after hold" }
func (f *fastTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object"}
}
func (f *fastTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	if f.hold > 0 {
		select {
		case <-time.After(f.hold):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return map[string]any{"ok": true}, nil
}

// registryTimeoutArm is the frozen test seam leaf 03 must add so the
// wrapper budget is settable without booting a daemon (the daemon wires it
// from tools.default_timeout_secs at construction). Assertion-based, not a
// compile reference, so this file's RED stays on the pinned config symbols
// and the wrapper behavior, not on invented setter signatures beyond
// HI-3's surface.
type registryTimeoutArm interface {
	SetDefaultToolTimeout(d time.Duration)
}

func armedRegistry(t *testing.T, budget time.Duration) (*tools.Registry, bool) {
	t.Helper()
	reg := tools.NewRegistry(timeoutGateLogger())
	t.Cleanup(func() { /* Registry has no Close; GC is fine */ })
	arm, ok := any(reg).(registryTimeoutArm)
	if !ok {
		return reg, false
	}
	arm.SetDefaultToolTimeout(budget)
	return reg, true
}

// TestRegistryTimeout_ConfigContract pins HI-3's config surface:
// tools.default_timeout_secs exists with default 120, and the per-tool
// override map exists. RED: unknown fields (compile).
func TestRegistryTimeout_ConfigContract(t *testing.T) {
	def := config.DefaultConfig()
	if def.Tools.DefaultTimeoutSecs != 120 {
		t.Fatalf("tools.default_timeout_secs default = %d, want 120 (HI-3)", def.Tools.DefaultTimeoutSecs)
	}
	// Per-tool override map keyed by tool name (leaf 03). len() works for
	// any map value type so the gate pins presence, not the unit.
	if len(def.Tools.Timeouts) != 0 {
		t.Fatalf("tools.timeouts must ship empty by default, got %d entries", len(def.Tools.Timeouts))
	}
}

// TestRegistryTimeout_Fires: a tool with no self-timeout that blocks past
// the registry budget must come back as the normalized timeout error —
// errors.Is(tools.ErrToolTimeout) through the ToolResult envelope and/or
// ErrCode "TOOL_TIMEOUT" — within budget + slack, NOT via the caller's
// ctx. RED today: no wrapper exists, so Execute returns the raw
// context.DeadlineExceeded from the test ctx with no TOOL_TIMEOUT class.
func TestRegistryTimeout_Fires(t *testing.T) {
	const budget = 50 * time.Millisecond
	reg, armed := armedRegistry(t, budget)
	if !armed {
		t.Fatalf("HI-3: tools.Registry has no timeout arm — the registry-level wrapper around tool.Execute (context.WithTimeout per HI-3, tools.default_timeout_secs) is unshipped")
	}
	reg.Register(&hangingTool{name: "gate_hang"})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	res, err := reg.Execute(ctx, "gate_hang", nil)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("harden-completion: Execute returned Go error %v (HI-3 normalizes through the tool error envelope, not a raw error)", err)
	}
	if res == nil {
		t.Fatalf("harden-completion: Execute returned nil result")
	}
	if elapsed > budget+2*time.Second {
		t.Fatalf("HI-3: registry timeout fired after %v, want ~%v (wrapper must bound the call at budget + slack, well before the caller watchdog)", elapsed, budget)
	}
	if !errors.Is(res.Err, tools.ErrToolTimeout) && res.ErrCode != "TOOL_TIMEOUT" {
		t.Fatalf("HI-3: hanging tool returned Success=%v Err=%v ErrCode=%q — expected the typed ErrToolTimeout / TOOL_TIMEOUT class from the registry wrapper; today Registry.Execute has none, so the call only unblocks via the caller ctx",
			res.Success, res.Err, res.ErrCode)
	}
}

// TestRegistryTimeout_PerToolOverride pins that a per-tool budget from
// tools.timeouts is honored over the default: the override tool (100ms
// budget, blocks) times out while the default (2s) would still be waiting.
// RED: unknown config field (compile) + unshipped wrapper (assertion).
func TestRegistryTimeout_PerToolOverride(t *testing.T) {
	def := config.DefaultConfig()
	_ = def.Tools.Timeouts // compile pin: per-tool override map exists

	const (
		defaultBudget = 2 * time.Second
		override      = 100 * time.Millisecond
		toolName      = "gate_hang_override"
	)
	reg, armed := armedRegistry(t, defaultBudget)
	if !armed {
		t.Fatalf("HI-3: tools.Registry has no timeout arm — registry wrapper unshipped (see TestRegistryTimeout_Fires)")
	}
	// The override resolution seam: leaf 03 exposes tools.timeouts through
	// the registry so per-tool budgets apply without daemon boot. Pin the
	// resolution outcome through behavior: registering the override must be
	// observable via SetToolTimeout, the per-name twin of the default arm.
	perTool, ok := any(reg).(interface {
		SetToolTimeout(name string, d time.Duration)
	})
	if !ok {
		t.Fatalf("HI-3: no per-tool timeout resolution seam on tools.Registry — tools.timeouts overrides (HI-3 per-tool override) are unshipped")
	}
	perTool.SetToolTimeout(toolName, override)

	reg.Register(&hangingTool{name: toolName})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	res, err := reg.Execute(ctx, toolName, nil)
	elapsed := time.Since(start)
	if err != nil || res == nil {
		t.Fatalf("harden-completion: Execute(err=%v, res=%v)", err, res)
	}
	if elapsed > override+2*time.Second {
		t.Fatalf("HI-3: per-tool override not honored: %v elapsed > default %v territory", elapsed, defaultBudget)
	}
	if !errors.Is(res.Err, tools.ErrToolTimeout) && res.ErrCode != "TOOL_TIMEOUT" {
		t.Fatalf("HI-3: override-budgeted hanging tool returned Err=%v ErrCode=%q, want the typed TOOL_TIMEOUT class", res.Err, res.ErrCode)
	}
}

// TestRegistryTimeout_MCPExempt pins the HI-3 exemption: MCP-proxied tools
// (server.tool dotted names) carry their own stdio read ctx (mcp/client.go)
// and must NOT be wrapped again by the registry default. A short-holding
// MCP-shaped tool under a tiny default budget must return its own success
// result untouched — if the wrapper wrongly arms MCP tools, the 300ms
// holder dies as TOOL_TIMEOUT.
// RED: unshipped wrapper (assertion today on the arm fatalf path).
func TestRegistryTimeout_MCPExempt(t *testing.T) {
	reg, armed := armedRegistry(t, 50*time.Millisecond)
	if !armed {
		t.Fatalf("HI-3: tools.Registry has no timeout arm — registry wrapper unshipped (see TestRegistryTimeout_Fires)")
	}
	// MCP-shaped tool: dotted server.tool name, no self-timeout declared.
	reg.Register(&fastTool{name: "gate_mcp.echo", hold: 300 * time.Millisecond})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := reg.Execute(ctx, "gate_mcp.echo", nil)
	if err != nil || res == nil {
		t.Fatalf("harden-completion: Execute(err=%v, res=%v)", err, res)
	}
	if errors.Is(res.Err, tools.ErrToolTimeout) || res.ErrCode == "TOOL_TIMEOUT" {
		t.Fatalf("HI-3: MCP-shaped tool was registry-timeout-wrapped — CallTool's own stdio read ctx is the exemption basis; the wrapper must skip dotted MCP names")
	}
	if !res.Success {
		t.Fatalf("HI-3: exempt MCP-shaped tool must return its own result untouched, got Error=%q", res.Error)
	}
}
