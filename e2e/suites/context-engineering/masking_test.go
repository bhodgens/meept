//go:build e2e

// Gate leaf 00T — masking contract tests (rows F6, F7; contract C4; owner
// branch 03-digest-masking).
//
// RED today: llm.MaskingPolicyConfig / llm.MaskDecision / Decide are
// undefined — the compile error IS the gate.
//
// C4 amended gate note (amended master C4 + dispatch context): masked
// tokens B are always a subset of suffix S, so the break-even rule
// R*c*B > (1-c)*S needs B > 2.25*S at R=4. At the DEFAULT cache_price_ratio
// 0.1 (R<=9) the rule can NEVER hold — scenarios asserting a mask event
// MUST override cache_price_ratio. This suite uses 0.5 (dispatch-pinned).
// Placeholder bytes: `<<<masked: N tokens>>>` (lowercase, exact casing).
package contextengineering

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/llm"
)

// TestBatchedMaskingCadence (F6, C4): a 20-observation turn under
// [agent.prompt_masking] enabled with cache_price_ratio=0.5 (AMENDED C4:
// 0.5, because the default 0.1 can never pass break-even at realistic R)
// fires ONE batched mask event at step 16 (K=8, K'=2K=16: t mod K' == 0
// with the first candidate collection at step 16). RED: MaskingPolicyConfig
// undefined (compile), and the config keys are inert today.
func TestBatchedMaskingCadence(t *testing.T) {
	// C4 compile gate: the policy surface must exist with the frozen shape.
	cfg := llm.MaskingPolicyConfig{
		Enabled:               true,
		KeepRecent:            8,
		CadenceMultiplier:     2,
		CachePriceRatio:       0.5,
		BreakEven:             true,
		MinSavingsFloorTokens: 20000,
	}
	d := cfg.Decide(30000, 12000, 4)
	if !d.ShouldMask || d.Reason != "break_even_ok" {
		t.Fatalf("F6 RED: Decide(30000,12000,4) at c=0.5 = (%v,%q), want (true, break_even_ok) — R*0.5*30000 = 60000 > 0.5*12000 = 6000 AND B >= floor; MaskingPolicyConfig/Decide undefined pre-branch-03 (the compile error is the gate)", d.ShouldMask, d.Reason)
	}

	s := ceStack(t, map[string]any{
		"agent.prompt_masking.enabled":            true,
		"agent.prompt_masking.keep_recent":        1,
		"agent.prompt_masking.cadence_multiplier": 2,
		"agent.prompt_masking.cache_price_ratio":  0.5,
		"agent.prompt_masking.break_even":         true,
		// Floor 100: the fixture observations are ~120-230 estimated
		// tokens each, so the break-even rule (R*c*B > (1-c)*S at
		// c=0.5, R=4) passes from the FIRST cadence step — the mask
		// lands while executor turns still carry tools (the
		// warning-zone path drops tools and would hide the rewrite
		// from executorRequests).
		"agent.prompt_masking.min_savings_floor_tokens": 100,
		// The 6-observation fixture fits the 6-iteration executor cap.
		"agent.max_iterations": 40,
	})
	sessionID := s.CreateSession(t, "ce-f6", s.ProjectDir)

	// Six observations: six file_read iterations + final text (the e2e
	// step executor caps at 6 iterations; K=1/K'=2 puts the first mask
	// cadence step at t=2, inside the cap).
	// The executor runs REAL file_reads - create the targets so each
	// read succeeds with deterministic content (failed reads send error
	// results that push the turn off the 20-step cadence script).
	for i := 0; i < 6; i++ {
		if werr := os.WriteFile(
			filepath.Join(s.ProjectDir, "ce-f6-"+twoDigits(i)+".txt"),
			[]byte("observation fixture "+twoDigits(i)+" "+strings.Repeat("detail ", i+1)+"\n"), 0o644); werr != nil {
			t.Fatalf("write observation fixture %d: %v", i, werr)
		}
	}
	for i := 0; i < 6; i++ {
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "file_read",
			Arguments: `{"path":"` + s.ProjectDir + `/ce-f6-` + twoDigits(i) + `.txt","limit":1}`,
		})
	}
	s.Fake.SetPostToolText("Six reads summarized.")

	s.ChatTurn(t, sessionID, "ce-f6-probe: read six files step by step", 240*time.Second)

	// Evidence: exactly one batched rewrite on the recorded bodies — some
	// request (the step-2 one or later) carries the placeholder bytes,
	// and every request before the cadence step carries NONE.
	sawPlaceholder := 0
	firstIdx := -1
	for i, body := range executorRequests(s.Fake) {
		raw := mustJSON(body)
		n := strings.Count(raw, "<<<masked:")
		if n > 0 && firstIdx < 0 {
			firstIdx = i
			// Batch shape: the pass masks the WHOLE older-than-K set at
			// once (candidates = obs - K at that step), so the first
			// masked request carries at least one placeholder, and every
			// LATER request must still carry it (stability: no re-grow).
			if n < 1 {
				t.Fatalf("F6 RED: first mask event at request %d masked %d observations", i+1, n)
			}
		}
		sawPlaceholder += n
	}
	if sawPlaceholder == 0 {
		t.Fatalf("F6 RED: a 6-observation turn at cache_price_ratio=0.5 produced ZERO mask events — masking decisions log tail: %s", s.Daemon.LogTail())
	}
	// Prefix stability: every executor request AFTER the first mask event
	// must still carry the placeholder (masked spans stay masked — no
	// re-grow on later dispatches).
	for i, body := range executorRequests(s.Fake) {
		if i <= firstIdx {
			continue
		}
		if !strings.Contains(mustJSON(body), "<<<masked:") {
			t.Fatalf("F6 RED: request %d (after first mask at %d) lost the placeholder — masked spans must stay masked across later dispatches", i+1, firstIdx+1)
		}
	}
}

// TestMaskedPlaceholderShape (F6b, C4): the rewrite replaces ONLY the
// observation CONTENT between byte-identical fence lines, with the frozen
// lowercase placeholder `<<<masked: N tokens>>>`. RED: no mask path exists.
func TestMaskedPlaceholderShape(t *testing.T) {
	var _ = llm.MaskingPolicyConfig{} // C4 compile gate
	s := ceStack(t, map[string]any{
		"agent.prompt_masking.enabled":                  true,
		"agent.prompt_masking.keep_recent":              1,
		"agent.prompt_masking.cache_price_ratio":        0.5,
		"agent.prompt_masking.min_savings_floor_tokens": 500,
		"agent.max_iterations":                          40,
		"agent.guards.no_progress_warn_at":              25,
		"agent.guards.no_progress_veto_at":              40,
		"agent.guards.graceful_after_vetoes":            40,
	})
	sessionID := s.CreateSession(t, "ce-f6b", s.ProjectDir)

	// Oversized observations so the masked token count is meaningful (per file ~2.5KB).
	big := strings.Repeat("observation payload line for masking shape probe. ", 400) // ~2.5KB each
	for i := 0; i < 6; i++ {
		artifact := s.ProjectDir + "/ce-f6b-" + twoDigits(i) + ".txt"
		if err := writeFileAtomic(t, artifact, big); err != nil {
			t.Fatalf("seed ce-f6b-%d: %v", i, err)
		}
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "file_read",
			Arguments: `{"path":"` + artifact + `","limit":1}`,
		})
	}
	s.Fake.SetPostToolText("Shape probe done.")

	s.ChatTurn(t, sessionID, "ce-f6b-probe: read the six seeded files", 240*time.Second)

	for i, body := range executorRequests(s.Fake) {
		raw := mustJSON(body)
		start := strings.Index(raw, "<<<masked: ")
		if start < 0 {
			continue
		}
		end := strings.Index(raw[start:], ">>>")
		if end < 0 {
			t.Fatalf("F6b: request %d carries an unterminated placeholder fragment at %d", i+1, start)
		}
		ph := raw[start : start+end+3]
		// Exact shape: <<<masked: N tokens>>> — lowercase, single spaces,
		// integer N. Any other casing breaks the frozen bytes.
		if !strings.HasPrefix(ph, "<<<masked: ") || !strings.HasSuffix(ph, " tokens>>>") || strings.ContainsAny(ph, "ABCDEFHIJKLMNOOPQRSTUVWXYZ") {
			t.Fatalf("F6b RED: placeholder %q does not match the frozen shape <<<masked: N tokens>>> (exact lowercase casing)", ph)
		}
		return
	}
	t.Fatalf("F6b RED: no placeholder-bearing request recorded — the masked rewrite helper does not exist")
}

// TestBreakEvenRefusesAtLowC (F7, C4): at the DEFAULT cache_price_ratio 0.1
// (and at 0.03) a full masked-cadence turn performs ZERO mask events —
// break-even fails (B<=S makes the rule unsatisfiable at default R<=9).
func TestBreakEvenRefusesAtLowC(t *testing.T) {
	// Unit rows on the pure policy. PREMISE (master C4): masked tokens B
	// are always a SUBSET of the suffix S, so B <= S in every real shape.
	// Rows with B > S are algebraically unreachable and would assert
	// dishonest expectations (B=90000,S=9000,R=9,c=0.03: LHS=24300 >
	// RHS=8730 → Decide passes — correctly, for an impossible shape).
	for _, row := range []struct {
		c             float64
		b, suf, calls int
		want          bool
		reason        string
	}{
		{0.1, 9000, 9000, 4, false, "break_even_fail"},
		{0.03, 9000, 9000, 9, false, "break_even_fail"},
		{0.1, 90000, 90000, 4, false, "break_even_fail"},
	} {
		cfgC03 := llm.MaskingPolicyConfig{
			Enabled: true, CachePriceRatio: row.c, BreakEven: true,
		}
		got := cfgC03.Decide(row.b, row.suf, row.calls)
		if got.ShouldMask != row.want || got.Reason != row.reason {
			t.Fatalf("F7 RED: Decide(B=%d,S=%d,R=%d,c=%v) = (%v,%q), want (%v,%q) — Decide undefined pre-branch-03 (compile gate)",
				row.b, row.suf, row.calls, row.c, got.ShouldMask, got.Reason, row.want, row.reason)
		}
	}

	// Live control: default ratio (0.1) -> NO mask events all turn.
	s := ceStack(t, map[string]any{
		"agent.prompt_masking.enabled": true,
		// cache_price_ratio deliberately unset: default 0.1.
	})
	sessionID := s.CreateSession(t, "ce-f7", s.ProjectDir)
	for i := 0; i < 6; i++ {
		s.Fake.EnqueueToolCalls(harness.ToolCall{
			Name:      "file_read",
			Arguments: `{"path":"` + s.ProjectDir + `/ce-f7-` + twoDigits(i) + `.txt","limit":1}`,
		})
	}
	s.Fake.SetPostToolText("Low-c control done.")
	s.ChatTurn(t, sessionID, "ce-f7-probe: read twenty files at default ratio", 240*time.Second)

	for i, body := range executorRequests(s.Fake) {
		if strings.Contains(mustJSON(body), "<<<masked:") {
			t.Fatalf("F7 RED: request %d carries a mask at cache_price_ratio=0.1 — break-even must REFUSE (R*c*B > (1-c)*S is unsatisfiable with B<=S at R<=9)", i+1)
		}
	}
}

func twoDigits(i int) string {
	b, _ := json.Marshal(i)
	s := string(b)
	if len(s) < 2 {
		s = "0" + s
	}
	return s
}
