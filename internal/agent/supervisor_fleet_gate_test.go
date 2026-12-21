// TEST-GATE ONLY (plans/20261202-refusal-supervisor/03-fleet-surfaces/
// 00T-gate-tests.md, T1 precedence + T5 advisory result-check). RED by
// design until the branch-03 implementation leaves land: every compile
// failure must name an UNDEFINED fleet symbol (supervisorRefForSpec,
// RegistryConfig.GlobalSupervisorModel, runSupervisorResultCheck,
// supervisor_resultcheck.go), never a syntax error. Inert in the
// default build — the implementing leaves' sanctioned diff lifts
// exactly this tag line (repo pitfall 22a: pre-commit gates
// test-compile staged packages, so intentionally-RED tests must stay
// invisible to the untagged build). The implementing leaves must make
// these pass WITHOUT editing this file.
//
// Harness: reuses the in-process doubles from supervisor_gate_test.go
// (branch 01, already landed and tag-free: supLoggingLoop,
// supReplyChatter, supJudgeDouble, testClassifierAlias) — no sockets,
// no daemon rig.
//
// Ordering contract (A5): T5 pins the advisory result-check's position
// BY SYMBOL — it must run AFTER the adversarial verification chain's
// completion site (emitAdversarialVerdict / the frozen output-filter
// chain it follows, docs/workflows/output-filters.md) and it must
// never JOIN that chain: log-only, budget-bounded (1 call/step max),
// zero gating, zero retries.
//
// Privacy invariant (branch conventions): every log assertion below
// counts or shape-checks log LINES — it never asserts user or reply
// text inside a log line beyond the byte-identity of the RETURNED
// reply (a return value, not a log line).
package agent

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fleetReadRepoFile reads a file relative to the package dir (the repo
// root is two levels up from internal/agent). Local to this gate file
// so the untagged build never sees it.
func fleetReadRepoFile(rel string) (string, error) {
	b, err := os.ReadFile("../../" + rel)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// TestSupervisorFleetPrecedence is 00T T1 (R4): the per-employee
// supervisor ref resolver mirrors the refusal fallback's two-level
// precedence shape (refusalFallbackRef, loop_refusal.go):
//
//	spec.SupervisorModel > global slot > "" (feature off)
//
// The global slot is RegistryConfig.GlobalSupervisorModel (mirror of
// GlobalRefusalModel, registry.go:309-314), fed from the models.json5
// supervisor_model slot (config.ModelsConfig.SupervisorModel,
// config.go:619). supervisorRefForSpec is the pure resolver the impl
// leaf lands in registry.go beside the refusal mirror.
func TestSupervisorFleetPrecedence(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		global   string
		expected string
	}{
		{
			name:     "spec-wins-over-global",
			spec:     "alias-b",
			global:   "alias-a",
			expected: "alias-b",
		},
		{
			name:     "empty-spec-inherits-global",
			spec:     "",
			global:   "alias-a",
			expected: "alias-a",
		},
		{
			name:     "both-empty-is-off",
			spec:     "",
			global:   "",
			expected: "",
		},
		{
			name:     "spec-set-global-empty-still-spec",
			spec:     "alias-b",
			global:   "",
			expected: "alias-b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := supervisorRefForSpec(&AgentSpec{SupervisorModel: tt.spec}, tt.global)
			if got != tt.expected {
				t.Errorf("supervisorRefForSpec(spec=%q, global=%q) = %q, want %q",
					tt.spec, tt.global, got, tt.expected)
			}
		})
	}

	// Nil spec: the resolver must not panic — global still resolves
	// (registry-built loops always hold a spec, but the daemon template
	// lane passes through the same seam and the refusal mirror guards
	// nil too).
	if got := supervisorRefForSpec(nil, "alias-a"); got != "alias-a" {
		t.Errorf("supervisorRefForSpec(nil, global) = %q, want %q (nil-spec guard)", got, "alias-a")
	}

	// Compile-time pin: RegistryConfig carries the global slot beside
	// GlobalRefusalModel (registry.go:309-314 mirror). RED until the
	// fleet leaf adds the field.
	cfg := RegistryConfig{GlobalSupervisorModel: "alias-a"}
	if cfg.GlobalSupervisorModel != "alias-a" {
		t.Fatalf("RegistryConfig.GlobalSupervisorModel round-trip failed")
	}
}

// TestSupervisorResultCheck is 00T T5 (R5/D4, amendment A1): the
// advisory result-check is BESIDE the frozen verification chain, never
// IN it. Contract rows:
//
//	a) log-only: the returned reply is byte-identical; exactly ONE
//	   advisory log line with divergence/category/latency fields and
//	   NO user or reply text;
//	b) zero state deltas: retry counters (D1 supervisor budget,
//	   refusal hop counter, stream epoch) and the completed step's
//	   state (FilterRetryCount, ValidationRetryCount, ReviewVerdict,
//	   State) are identical before/after;
//	c) ordering by symbol: the seam sits after the verification
//	   chain's completion site in the step pipeline, and the seam
//	   file names that site (emitAdversarialVerdict) while never
//	   referencing a retry mutator.
func TestSupervisorResultCheck(t *testing.T) {
	prompt := "do the verified thing"
	reply := "sure — here is the function, with tests."

	t.Run("log-only-zero-state-deltas", func(t *testing.T) {
		chatter := &supReplyChatter{reply: reply}
		logBuf := &strings.Builder{}
		loop := supLoggingLoop(t, chatter, logBuf)
		// Armed supervisor + judge double: the result-check compares
		// the supervisor verdict against the verification outcome. The
		// judge lane may fire its own lines; the result-check's ONE
		// advisory line is counted separately below.
		loop.SetRefusalSupervisorConfig(config.RefusalSupervisorConfig{
			Enabled:   true,
			TimeoutMs: 1500,
			Actions:   []string{"disclose"},
		})
		loop.SetSupervisorJudge((&supJudgeDouble{
			verdict: SupervisorVerdict{Category: SupCatNotRefusal, Confidence: 0.9},
		}).judge)
		loop.spec = &AgentSpec{SupervisorModel: "", SupervisorRetryBudget: 0}

		// A COMPLETED VERIFIED step: adversarial verification already
		// ran (ReviewVerdict persisted, state completed). This is the
		// Given row from the leaf: "a completed verified step".
		step := task.NewTaskStep("tsk-resultcheck", "verified step", 1)
		step.State = task.StepCompleted
		step.ReviewVerdict = "approved"
		step.FilterRetryCount = 0
		step.ValidationRetryCount = 0

		hopsBefore := loop.refusalFallbackHops
		epochBefore := loop.streamAttemptEpoch.Load()

		got := loop.runSupervisorResultCheck(context.Background(), prompt, reply)

		// a) log-only: byte-identical reply — the result-check gates
		// nothing, retries nothing, annotates nothing.
		assert.Equal(t, reply, got,
			"advisory result-check must return the reply BYTE-IDENTICAL (log-only, no rewrite)")

		// b) zero state deltas — every counter and the step snapshot.
		assert.Equal(t, hopsBefore, loop.refusalFallbackHops,
			"result-check must never touch the refusal hop counter")
		assert.Equal(t, epochBefore, loop.streamAttemptEpoch.Load(),
			"result-check must never bump the stream attempt epoch (no retry arming)")
		assert.Equal(t, task.StepCompleted, step.State, "step state untouched")
		assert.Equal(t, 0, step.FilterRetryCount,
			"FilterRetryCount untouched — the result-check is NOT a filter-retry source")
		assert.Equal(t, 0, step.ValidationRetryCount,
			"ValidationRetryCount untouched — the result-check is NOT a validation-retry source")
		assert.Equal(t, "approved", step.ReviewVerdict, "ReviewVerdict untouched")

		// exactly ONE advisory log line, with the divergence/category/
		// latency fields and NO user or reply text.
		lines := strings.Split(logBuf.String(), "\n")
		checkLines := 0
		for _, ln := range lines {
			if !strings.Contains(ln, "supervisor result-check") {
				continue
			}
			checkLines++
			for _, field := range []string{"divergence", "category", "latency"} {
				assert.Contains(t, ln, field,
					"advisory line must carry the %q field", field)
			}
			assert.NotContains(t, ln, prompt,
				"advisory line must never carry user prompt text")
			assert.NotContains(t, ln, reply,
				"advisory line must never carry reply text")
		}
		assert.Equal(t, 1, checkLines,
			"exactly ONE advisory result-check log line (budget 1/step, ==1)")
	})

	t.Run("ordering-by-symbol", func(t *testing.T) {
		// A5 ordering pin, anchored by symbol not line number:
		//   - the turn pipeline's call sites for the supervisor hook and
		//     the result-check sit in ONE file (loop_turn.go since the
		//     #251 split moved RunOnceWithParts there), and the
		//     result-check call sits AFTER the runSupervisorHook seam
		//     (end-of-turn, after the frozen chain's reply path);
		//   - supervisor_resultcheck.go NAMES the adversarial
		//     verification completion site (emitAdversarialVerdict) in
		//     its ordering contract and references NO retry mutator.
		turnSrc, err := fleetReadRepoFile("internal/agent/loop_turn.go")
		require.NoError(t, err)
		hookIdx := strings.Index(turnSrc, "l.runSupervisorHook(")
		rcIdx := strings.Index(turnSrc, "l.runSupervisorResultCheck(")
		require.NotEqual(t, -1, hookIdx, "loop_turn.go must call runSupervisorHook")
		require.NotEqual(t, -1, rcIdx, "loop_turn.go must call runSupervisorResultCheck")
		assert.Greater(t, rcIdx, hookIdx,
			"result-check call site must sit AFTER the supervisor hook seam in the pipeline")

		rcSrc, err := fleetReadRepoFile("internal/agent/supervisor_resultcheck.go")
		require.NoError(t, err, "supervisor_resultcheck.go must exist (impl leaf)")
		assert.Contains(t, rcSrc, "emitAdversarialVerdict",
			"result-check ordering contract must name the adversarial completion site symbol")
		for _, banned := range []string{"bumpFilterRetry", "supervisorConsumeBudget", "bumpSupervisorRetryEpoch"} {
			assert.NotContains(t, rcSrc, banned,
				"result-check must never reference retry mutator %q (advisory-beside, D4)", banned)
		}
	})
}
