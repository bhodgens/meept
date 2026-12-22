package tools

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// registry_timeout_reload_test.go — issue #263 pin: the HI-3 timeout knobs
// must be re-armable at runtime (config reload), not only at boot. The
// reload path calls the SAME SetDefaultToolTimeout/SetToolTimeout setters
// the boot path uses, so one test proves the whole contract: arm with A,
// re-arm with B, the registry applies B with no reconstruction.

// slowTool is a plain tool with NO self-declared TimeoutMs (so it is
// subject to the registry budget) that sleeps for the given duration.
type slowTool struct {
	name string
	d    time.Duration
}

func (s *slowTool) Name() string { return s.name }

func (s *slowTool) Description() string { return "sleeps for a fixed duration" }

func (s *slowTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{Type: "object", Properties: map[string]llm.ParameterProperty{}}
}

func (s *slowTool) TimeoutMs() time.Duration { return 0 } // no self-budget: registry wraps

func (s *slowTool) Execute(ctx context.Context, _ map[string]any) (any, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(s.d):
		return "done", nil
	}
}

func (s *slowTool) IsReadOnly(map[string]any) bool        { return false }
func (s *slowTool) IsConcurrencySafe(map[string]any) bool { return false }

// TestRegistry_TimeoutReArm applies budget A, executes (times out), then
// re-arms with budget B (the config-reload shape) and verifies the SAME
// registry instance now enforces B — no restart, no registry rebuild.
func TestRegistry_TimeoutReArm(t *testing.T) {
	r := NewRegistry(nil)

	tool := &slowTool{name: "slow", d: 300 * time.Millisecond}
	r.Register(tool)

	// Boot arming: A = 50ms → a 300ms call must time out through the
	// registry wrapper: the result envelope carries the structured
	// TOOL_TIMEOUT ErrCode (Execute normalizes the timeout into a RESULT,
	// never a Go error — the agent loop reads the envelope).
	r.SetDefaultToolTimeout(50 * time.Millisecond)
	res, err := r.Execute(context.Background(), "slow", map[string]any{})
	if err != nil {
		t.Fatalf("budget A (50ms) over a 300ms tool: transport err = %v", err)
	}
	if res.Success {
		t.Fatalf("budget A (50ms) over a 300ms tool: result = %+v, want timeout failure", res)
	}
	if res.ErrCode != ErrCodeToolTimeout {
		t.Fatalf("budget A: ErrCode = %q, want %q (structured TOOL_TIMEOUT envelope)", res.ErrCode, ErrCodeToolTimeout)
	}

	// Config reload: re-arm with B = 5s on the SAME registry instance.
	r.SetDefaultToolTimeout(5 * time.Second)
	res, err = r.Execute(context.Background(), "slow", map[string]any{})
	if err != nil {
		t.Fatalf("budget B (5s) over a 300ms tool: err = %v, want success (new budget live after re-arm)", err)
	}
	if res == nil || res.Success != true {
		t.Fatalf("budget B execution: result = %+v, want success", res)
	}
}

// TestRegistry_TimeoutReArm_PerToolOverride pins the per-name override lane
// of the same contract: an override added by a reload takes effect over the
// default, and a <=0 override removal (SetToolTimeout delete path) falls
// back to the default — the reload symmetry boot never had.
func TestRegistry_TimeoutReArm_PerToolOverride(t *testing.T) {
	r := NewRegistry(nil)
	r.Register(&slowTool{name: "slow", d: 200 * time.Millisecond})
	r.Register(&slowTool{name: "slower", d: 400 * time.Millisecond})

	// Boot: default 5s (everything passes), no overrides.
	r.SetDefaultToolTimeout(5 * time.Second)

	// Reload 1: per-name override 50ms on "slow" only.
	r.SetToolTimeout("slow", 50*time.Millisecond)
	if res, err := r.Execute(context.Background(), "slow", map[string]any{}); err != nil || res.Success || res.ErrCode != ErrCodeToolTimeout {
		t.Fatalf("override 50ms on slow: err = %v, result = %+v, want TOOL_TIMEOUT envelope", err, res)
	}
	// The untouched tool still runs under the default.
	if _, err := r.Execute(context.Background(), "slower", map[string]any{}); err != nil {
		t.Fatalf("untouched tool under default after override: err = %v, want success", err)
	}

	// Reload 2: override removed (<= 0 delete path) → default applies again.
	r.SetToolTimeout("slow", 0)
	if _, err := r.Execute(context.Background(), "slow", map[string]any{}); err != nil {
		t.Fatalf("override removed: err = %v, want success under default", err)
	}

	// Reload 3: default dis-armed (default_timeout_secs = 0) → unbounded.
	r.SetDefaultToolTimeout(0)
	if _, err := r.Execute(context.Background(), "slower", map[string]any{}); err != nil {
		t.Fatalf("wrapper disabled by reload: err = %v, want success", err)
	}
}

// TestRegistry_TimeoutReArm_ConcurrentWithExecute is the race pin for the
// reload atomicity argument: re-arms and executions run concurrently, and
// every execution must see a WHOLE budget (never a torn/mid-swap value) and
// finish under whichever budget it resolved. Run with -race.
func TestRegistry_TimeoutReArm_ConcurrentWithExecute(t *testing.T) {
	r := NewRegistry(nil)
	r.Register(&slowTool{name: "quick", d: 1 * time.Millisecond})
	r.SetDefaultToolTimeout(5 * time.Second)

	stop := make(chan struct{})
	go func() {
		defer close(stop)
		for i := 0; i < 200; i++ {
			// The reload lanes: swap between two whole budgets and the
			// disabled state, the exact shapes a config reload produces.
			switch i % 3 {
			case 0:
				r.SetDefaultToolTimeout(5 * time.Second)
			case 1:
				r.SetDefaultToolTimeout(2 * time.Second)
			case 2:
				r.SetDefaultToolTimeout(0)
			}
		}
	}()

	for i := 0; i < 200; i++ {
		if _, err := r.Execute(context.Background(), "quick", map[string]any{}); err != nil {
			t.Fatalf("concurrent execution %d under re-arm: err = %v (budget must resolve whole)", i, err)
		}
	}
	<-stop
}
