package daemon

// F2 cluster pins (bughunt 2026-12-11): the hosted omni tool lane must
// route through the registry's GATED dispatch entry point
// (*tools.Registry.Execute: ValidateToolArgs + G1-G4 BeforeExecute/
// AfterExecute), NOT the raw reg.Get + tool.Execute handle calls that
// skipped the enforcement gate entirely (H8), and the per-exec 30s
// budget must derive from the CALLER's ctx so call teardown cancels an
// in-flight execution (M9).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/voice"
)

// --- fakes -----------------------------------------------------------

// pinRecordingTool records whether its Execute body ran — the red-proof
// counter for H8 (a gate block must mean the body NEVER ran; the old
// Get+Execute path would have executed it regardless of the gate).
type pinRecordingTool struct {
	tools.ToolDefaults
	name     string
	executed bool
}

func (t *pinRecordingTool) Name() string        { return t.name }
func (t *pinRecordingTool) Description() string { return "pin tool" }
func (t *pinRecordingTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object"}
}
func (t *pinRecordingTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	t.executed = true
	return map[string]any{"ok": true}, nil
}

// pinBlockingTool parks in Execute until its ctx is cancelled — the M9
// subject: the lane must hand it the CALL-derived ctx, not a detached
// context.Background().
type pinBlockingTool struct {
	tools.ToolDefaults
	name string
}

func (t *pinBlockingTool) Name() string        { return t.name }
func (t *pinBlockingTool) Description() string { return "pin blocking tool" }
func (t *pinBlockingTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object"}
}
func (t *pinBlockingTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// pinDenyGate blocks every BeforeExecute — the G1-G4 stand-in.
type pinDenyGate struct {
	deny    bool
	afterOK bool
}

func (g *pinDenyGate) BeforeExecute(ctx context.Context, tool tools.Tool, args map[string]any) error {
	if g.deny {
		return errors.New("policy: this tool is not permitted on voice calls")
	}
	return nil
}
func (g *pinDenyGate) AfterExecute(ctx context.Context, tool tools.Tool, args map[string]any, res *tools.ToolResult, err error) {
	g.afterOK = true
}

// --- H8: gated dispatch ----------------------------------------------

// TestOmniToolLane_GateBlocksToolNeverExecutes pins the H8 fix: with a
// gate armed on the registry that BLOCKS the call, the lane answers the
// {"error":...} payload shape AND the tool body never runs. The pre-fix
// code (reg.Get + tool.Execute) ignored the registry gate, so the
// executed=false assertion is the red proof.
func TestOmniToolLane_GateBlocksToolNeverExecutes(t *testing.T) {
	reg := tools.NewRegistry(slog.New(slog.NewTextHandler(devNull{}, nil)))
	tool := &pinRecordingTool{name: "dangerous_tool"}
	reg.Register(tool)
	gate := &pinDenyGate{deny: true}
	reg.SetGate(gate)

	w := &VoiceWiring{omniTools: reg}
	exec := w.omniToolExecFor(voice.Instance{EmployeeID: "emp-1", Leg: voice.LegLocal})
	if exec == nil {
		t.Fatal("nil tool lane for a wired registry")
	}

	out := exec(context.Background(), "call-1", "dangerous_tool", `{}`)

	var payload map[string]string
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("lane output is not the JSON error payload shape: %q", out)
	}
	if !strings.Contains(payload["error"], "not permitted") {
		t.Fatalf("gate reason missing from payload: %q", out)
	}
	if tool.executed {
		t.Fatal("H8 regression: tool body executed despite a gate block — the lane bypassed Registry.Execute")
	}
	if gate.afterOK {
		t.Fatal("AfterExecute fired for a blocked call — the gated entry point never audits refused executions")
	}
}

// TestOmniToolLane_GateAllowsExecutesThroughRegistry pins the positive
// shape: with the gate open the call executes once through the gated
// entry point (AfterExecute audit tier fires) and the result JSON
// reaches the tool_response payload.
func TestOmniToolLane_GateAllowsExecutesThroughRegistry(t *testing.T) {
	reg := tools.NewRegistry(slog.New(slog.NewTextHandler(devNull{}, nil)))
	tool := &pinRecordingTool{name: "safe_tool"}
	reg.Register(tool)
	gate := &pinDenyGate{deny: false}
	reg.SetGate(gate)

	w := &VoiceWiring{omniTools: reg}
	exec := w.omniToolExecFor(voice.Instance{EmployeeID: "emp-1", Leg: voice.LegLocal})
	out := exec(context.Background(), "call-1", "safe_tool", `{}`)

	if !tool.executed {
		t.Fatal("tool never executed on an open gate")
	}
	if !gate.afterOK {
		t.Fatal("AfterExecute never fired — the lane did not route through the gated entry point")
	}
	if !strings.Contains(out, `"ok"`) {
		t.Fatalf("unexpected result payload: %q", out)
	}
}

// TestOmniToolLane_UnknownToolErrors pins the not-found shape now that
// the lookup rides Registry.Execute (Go error -> {"error":...}).
func TestOmniToolLane_UnknownToolErrors(t *testing.T) {
	reg := tools.NewRegistry(slog.New(slog.NewTextHandler(devNull{}, nil)))
	w := &VoiceWiring{omniTools: reg}
	exec := w.omniToolExecFor(voice.Instance{EmployeeID: "emp-1", Leg: voice.LegLocal})
	out := exec(context.Background(), "call-1", "ghost_tool", `{}`)
	if !strings.Contains(out, "tool not found") {
		t.Fatalf("unknown tool must answer the error payload shape: %q", out)
	}
}

// --- M9: call-ctx derivation ------------------------------------------

// TestOmniToolLane_ParentCancelStopsInFlightExec pins M9: cancelling
// the CALLER's ctx mid-execution returns the lane promptly. Pre-fix the
// exec budget derived from context.Background(), so the blocking tool
// sat until the full 30s omniToolExecTimeout — this test would block
// ~30s (well past its own deadline) on the old shape.
func TestOmniToolLane_ParentCancelStopsInFlightExec(t *testing.T) {
	reg := tools.NewRegistry(slog.New(slog.NewTextHandler(devNull{}, nil)))
	reg.Register(&pinBlockingTool{name: "slow_tool"})

	w := &VoiceWiring{omniTools: reg}
	exec := w.omniToolExecFor(voice.Instance{EmployeeID: "emp-1", Leg: voice.LegLocal})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan string, 1)
	go func() {
		done <- exec(ctx, "call-1", "slow_tool", `{}`)
	}()

	// Give the goroutine a moment to enter Execute, then tear down.
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case out := <-done:
		if !strings.Contains(out, "error") {
			t.Fatalf("cancelled exec must answer the error payload, got %q", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("M9 regression: parent ctx cancel did not stop the in-flight exec — budget derives from context.Background()")
	}
}

// --- nil seam ----------------------------------------------------------

func TestOmniToolLane_NilRegistryNilLane(t *testing.T) {
	w := &VoiceWiring{}
	if w.omniToolExecFor(voice.Instance{}) != nil {
		t.Fatal("nil registry must yield a nil lane (loop keeps its echo-ack)")
	}
}

type devNull struct{}

func (devNull) Write(p []byte) (int, error) { return len(p), nil }
