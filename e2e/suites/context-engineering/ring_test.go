//go:build e2e

// Gate leaf 00T — working ring capacity test (row F16; contract C7; owner
// leaf 05-04 ring-capacity).
//
// RED today: config.ContextAssemblerConfig has NO WorkingMaxTokens field —
// the compile error on the reference below IS the gate. The live-daemon
// scenario requires the CONFIG OVERRIDE agent.context_assembler.enabled=true
// IN-SCENARIO (it defaults FALSE — context_assembler_wiring.go:73
// early-returns; the seam this gate exercises never runs without it).
package contextengineering

import (
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/memory/working"
)

// ringCapacityForTest mirrors the leaf's derivation contract (0 = derived
// 0.20 * window; explicit value wins; no window -> DefaultMaxTokens).
// Compile-RED today only via the WorkingMaxTokens field reference; once the
// field lands this stays the algebra check.
func ringCapacityForTest(cfg config.ContextAssemblerConfig, windowTokens int) int {
	if cfg.WorkingMaxTokens > 0 {
		return cfg.WorkingMaxTokens
	}
	if windowTokens > 0 {
		return int(0.20 * float64(windowTokens))
	}
	return working.DefaultMaxTokens
}

// TestWorkingRingCapacityConfig (F16, C7): the [agent.context_assembler]
// block gains WorkingMaxTokens — an explicit value (1000) is HONORED, and
// 0 (unset) derives the ring share (0.20 * window per the allocator Memory
// fraction) which must exceed the flat 8192 default on a 128k window.
func TestWorkingRingCapacityConfig(t *testing.T) {
	// C7 compile gate: the field must exist with the documented meaning
	// (0 = derived share, else explicit token capacity).
	cfg := config.ContextAssemblerConfig{
		Enabled:          true,
		WorkingMaxTokens: 1000,
	}
	if cfg.WorkingMaxTokens != 1000 {
		t.Fatalf("F16: WorkingMaxTokens = %d, want 1000", cfg.WorkingMaxTokens)
	}

	// Derived share on a 128k window: 0.20 * 131072 = 26214 > flat 8192.
	const window128k = 128 * 1024
	derived := ringCapacityForTest(config.ContextAssemblerConfig{Enabled: true}, window128k)
	if derived <= working.DefaultMaxTokens {
		t.Fatalf("F16 RED: derived ring capacity on a %d-token window = %d, want > %d (the 0.20 Memory-share derivation does not exist; WorkingMaxTokens field is undefined — the compile error is the gate)",
			window128k, derived, working.DefaultMaxTokens)
	}

	// Live-daemon scenario: enabled=true IN-SCENARIO (default false never
	// arms the seam — context_assembler_wiring.go early-return), knob at
	// 1000. The config surface must ACCEPT the key (config get resolves it).
	s := ceStack(t, map[string]any{
		"agent.context_assembler.enabled":            true,
		"agent.context_assembler.working_max_tokens": 1000,
	})
	stdout, stderr := s.RunCLI(t, 30*time.Second, true, "config", "get", "agent.context_assembler.working_max_tokens")
	if !strings.Contains(stdout+stderr, "1000") {
		t.Fatalf("F16 RED: config get agent.context_assembler.working_max_tokens did not report 1000 (output %q) — the C7 config field does not exist", stdout+stderr)
	}
}
