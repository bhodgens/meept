package agent

// Bughunt 2026-12-04 C1 red-proof pins: the labelled-guard kill paths in
// reasoningCycle (budget-exhausted unbacked-claims, no-budget annotation,
// announced-action annotation) bypass voiceDeltaCommit, so a generation
// whose H14c early flush already aired its first sentence through the
// sink must be RETRACTED on the kill path itself — the control-edge
// retraction carrying the exact streamed prefix — not silently dropped by
// voiceDeltaRearm's ledger clear ("the commit's retraction" that never
// ran).
//
// Red proof: before the fix, driving the REAL RunOnce path with a
// sink-fed first sentence + a labelled-guard kill return left the sink
// with the aired prefix and NO retraction frame; the follow-up
// RunVoiceSpokenRewriteRetry's rearm cleared the ledger without emitting
// anything. These pins drive the real path and assert the retract
// frame's byte payload (VoiceDeltaRetractMarker + prefix + NUL).

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// guardKillChatter scripts a tools-less persona whose reply both claims a
// completed file side-effect (unbackedSideEffectClaims trips) and streams
// its first sentence into the sink mid-generation. The second scripted
// reply serves the rewrite retry path and must stay CLEAN so only the
// labelled return exercises the kill path.
type guardKillChatter struct {
	mu        sync.Mutex
	responses []voiceDeltaScriptedResponse
	calls     int
}

func (c *guardKillChatter) next() *voiceDeltaScriptedResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls >= len(c.responses) {
		c.calls++
		return &voiceDeltaScriptedResponse{}
	}
	r := c.responses[c.calls]
	c.calls++
	return &r
}

func (c *guardKillChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	r := c.next()
	return &llm.Response{
		Content:      strings.Join(r.deltas, ""),
		ToolCalls:    r.toolCalls,
		FinishReason: "stop",
		Usage:        llm.TokenUsage{TotalTokens: 1},
	}, nil
}

func (c *guardKillChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, p llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *guardKillChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	r := c.next()
	for _, d := range r.deltas {
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	return &llm.Response{
		Content:      strings.Join(r.deltas, ""),
		ToolCalls:    r.toolCalls,
		FinishReason: "stop",
		Usage:        llm.TokenUsage{TotalTokens: 1},
	}, nil
}

func (c *guardKillChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "guard-kill-events"}
}

// The pins below burn the nudge budget with real iterations (each burned
// reply's first sentence is clean prose that survives the forwarder's
// guard-suppression check and EARLY FLUSHES through the sink, while the
// full reply claims a completed file effect with zero tool executions —
// the kill happens at the labelled RETURN, not at the early flush).

func newGuardKillLoop(t *testing.T, responses []voiceDeltaScriptedResponse) (*AgentLoop, *[]string) {
	t.Helper()
	chatter := &guardKillChatter{responses: responses}
	loop := NewAgentLoop("guard-kill-"+itoa(len(responses)), t.TempDir(),
		WithLLMChatter(chatter),
		WithAgentConfig(AgentConfig{MaxIterations: 2}),
	)
	var fed []string
	loop.SetVoiceDeltaSink(func(delta string) { fed = append(fed, delta) })
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() {
			loop.SetVoiceDeltaSink(nil)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			// The loop mutex is wedged (a turn goroutine holds it):
			// fail the test rather than hang the suite.
			t.Errorf("SetVoiceDeltaSink(nil) cleanup timed out — loop mutex held by a live turn goroutine")
		}
	})
	return loop, &fed
}

// sinkCalls returns a copy of the sink's delta log.
func sinkCalls(fed *[]string) []string {
	out := make([]string, len(*fed))
	copy(out, *fed)
	return out
}

// retractFor returns the retraction frame in calls whose payload is
// exactly the streamed prefix (byte-exact: marker + prefix + NUL), or "".
func retractFor(calls []string, prefix string) string {
	want := voiceDeltaRetractPrefix(prefix)
	for _, d := range calls {
		if d == want {
			return d
		}
	}
	return ""
}

// TestVoiceDeltaKillPathRetractsStreamedPrefix drives the REAL labelled
// return (nudge budget exhausted -> labelled unverified delivery) through
// RunOnce and asserts the kill path emitted the control-edge retraction
// naming the exact aired prefix. RED before C1: the return bypassed
// voiceDeltaCommit, the ledger held the prefix, and NO retraction frame
// ever reached the sink.
func TestVoiceDeltaKillPathRetractsStreamedPrefix(t *testing.T) {
	// Budget-burn choreography: MaxIterations=2 + the F-A3 per-turn cap
	// (maxNudgesPerClassPerTurn=2) make iteration 1 consume the nudge and
	// iteration 2 hit the exhausted-budget labelled return — the C1 kill
	// path — with the ledger holding iteration 2's aired prefix.
	const prefix1 = "First pass claim. "
	const prefix2 = "Second pass claim. "
	loop, fed := newGuardKillLoop(t, []voiceDeltaScriptedResponse{
		{deltas: []string{prefix1, "I created the report file as asked."}},
		{deltas: []string{prefix2, "I created the report file as asked."}},
	})
	const convID = "conv-guard-kill-exhausted"

	reply, err := loop.RunOnce(context.Background(), "write the report", convID)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if !strings.HasPrefix(reply, "[unverified: no tools were executed this turn] ") {
		t.Fatalf("reply = %q, want the labelled unverified delivery (kill path not exercised)", reply)
	}
	if !strings.Contains(reply, "I created the report file as asked.") {
		t.Fatalf("reply = %q, want the labelled reply to carry the final burned generation's text", reply)
	}

	calls := sinkCalls(fed)
	// Strip the trailing space from the flush comparison: the sentence
	// terminator splits at the '.', so the flushed prefix is
	// "Second pass claim." (trailing space rides the next delta).
	if len(calls) == 0 || calls[0] != strings.TrimRight(prefix1, " ") {
		t.Fatalf("early flush missing/misordered: %q, want first call = the aired prefix %q", calls, strings.TrimRight(prefix1, " "))
	}
	if got := retractFor(calls, strings.TrimRight(prefix2, " ")); got == "" {
		t.Fatalf("no retraction frame with payload %q reached the sink; sink calls = %q (C1: the kill path must retract the aired prefix)",
			voiceDeltaRetractPrefix(strings.TrimRight(prefix2, " ")), calls)
	}
}

// TestVoiceDeltaKillPathNoBudgetRetractsStreamedPrefix pins the SECOND
// labelled return (nudge budget spent, iterations exhausted on a
// non-deliverable prompt -> annotated delivery): same retraction contract.
// The prompt is analysis-shaped (deliverableClaimsFileEffect false) so the
// budget-exhausted branch takes the labelled return rather than the
// honest-failure one.
func TestVoiceDeltaKillPathNoBudgetRetractsStreamedPrefix(t *testing.T) {
	const prefix1 = "First pass claim. "
	const prefix2 = "Third pass claim. "
	loop, fed := newGuardKillLoop(t, []voiceDeltaScriptedResponse{
		{deltas: []string{prefix1, "I created the report file as asked."}},
		{deltas: []string{prefix2, "I created the report file as asked."}},
	})
	const convID = "conv-guard-kill-nobudget"
	// Analysis-shaped prompt: "what does the report say" is a question, so
	// deliverableFileEffectRe (^-anchored imperative) never matches.
	prompt := "what does the report say about the outage"

	// MaxIterations=2: iterations 1 and 2 both consume the unbacked-claims
	// nudge (2 = cap), then the loop EXITS on iteration budget — the
	// "no iteration budget to nudge, annotating response" labelled return
	// fires with the ledger still holding prefix2.
	reply, err := loop.RunOnce(context.Background(), prompt, convID)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if !strings.HasPrefix(reply, "[unverified: no tools were executed this turn] ") {
		t.Fatalf("reply = %q, want the no-budget labelled delivery (kill path not exercised)", reply)
	}
	calls := sinkCalls(fed)
	if got := retractFor(calls, strings.TrimRight(prefix2, " ")); got == "" {
		t.Fatalf("no retraction frame with payload %q reached the sink; sink calls = %q (C1: the no-budget kill path must retract the aired prefix)",
			voiceDeltaRetractPrefix(strings.TrimRight(prefix2, " ")), calls)
	}
}

// TestVoiceDeltaKillPathAnnouncedActionRetractsStreamedPrefix pins the
// THIRD labelled return (announced-action annotation). The burned
// iterations end on a promise ("Let me examine...") with zero tool
// executions; the final iteration's clean first sentence early-flushes, so
// the kill path owes the retraction of that prefix.
func TestVoiceDeltaKillPathAnnouncedActionRetractsStreamedPrefix(t *testing.T) {
	const prefix1 = "Sure thing. "
	const prefix2 = "Let me examine the project structure for you."
	loop, fed := newGuardKillLoop(t, []voiceDeltaScriptedResponse{
		{deltas: []string{prefix1, "Let me check the repo structure first."}},
		{deltas: []string{prefix2}},
	})
	const prefix = "Sure thing."
	const convID = "conv-guard-kill-announced"

	got, err := loop.RunOnce(context.Background(), "look at the repo", convID)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if !strings.HasPrefix(got, "[incomplete: the turn ended on planned-but-unexecuted work] ") {
		t.Fatalf("reply = %q, want the announced-action labelled delivery (kill path not exercised)", got)
	}
	calls := sinkCalls(fed)
	if got := retractFor(calls, strings.TrimRight(prefix, " ")); got == "" {
		t.Fatalf("no retraction frame with payload %q reached the sink; sink calls = %q (C1: the announced-action kill path must retract the aired prefix)",
			voiceDeltaRetractPrefix(strings.TrimRight(prefix, " ")), calls)
	}
}

// TestVoiceDeltaRearmAfterKillPathEmitsNoSecondRetract pins the rearm
// discipline: after a kill path already retracted the prefix (the ledger
// cleared), the rewrite's voiceDeltaRearm must NOT emit a second
// retraction (exactly-once: one retraction per aired prefix), and the
// corrected reply's own deltas flow normally after it.
func TestVoiceDeltaRearmAfterKillPathEmitsNoSecondRetract(t *testing.T) {
	const prefix1 = "First pass claim. "
	const prefix2 = "Second pass claim. "
	const corrected = "the report is done and where it lives."
	loop, fed := newGuardKillLoop(t, []voiceDeltaScriptedResponse{
		{deltas: []string{prefix1, "I created the report file as asked."}},
		{deltas: []string{prefix2, "I created the report file as asked."}},
		{deltas: []string{corrected}},
	})
	const convID = "conv-guard-kill-rearm"

	if _, err := loop.RunOnce(context.Background(), "write the report", convID); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	before := len(sinkCalls(fed))
	if before == 0 {
		t.Fatal("no sink calls from the killed generation (test setup broken)")
	}

	// The adapter's bounded rewrite: rearm must find an EMPTY ledger (the
	// kill path retracted + cleared) and emit nothing, and the corrected
	// reply's own text must still flow to the sink exactly once.
	if _, err := loop.RunVoiceSpokenRewriteRetry(context.Background(), convID); err != nil {
		t.Fatalf("RunVoiceSpokenRewriteRetry: %v", err)
	}
	after := sinkCalls(fed)
	retractsAfter := 0
	for _, d := range after[before:] {
		if strings.HasPrefix(d, VoiceDeltaRetractMarker) {
			retractsAfter++
			t.Logf("post-kill sink call carried a retraction: %q", d)
		}
	}
	if retractsAfter > 0 {
		t.Fatalf("rearm/rewrite emitted %d retraction(s) after the kill path already retracted: %q (exactly-once violated: the corrected reply's text must never ride a retraction frame)", retractsAfter, after[before:])
	}
	if !strings.Contains(strings.Join(after[before:], ""), corrected) {
		t.Fatalf("rewrite's corrected reply did not reach the sink: before=%d after=%q", before, after)
	}
}
