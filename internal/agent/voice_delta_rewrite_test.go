package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// This file pins the two voice-delta regressions found at 91585cde6:
//  (A) the guard rewrite's corrected reply must reach the sink EXACTLY ONCE
//      and the machine-shaped first reply must never reach it;
//  (B) the sink is fed as ONE batch per authoritative iteration (the V1
//      final-reply boundary). First-sentence-early streaming is NOT available
//      through this seam; the pin documents that shape so it cannot silently
//      regress into leaking tool-planning chatter again.

// voiceDeltaEventChatter is a scripted chatter that records an ordered event
// log: one "call:N" at each LLM entry, a "delta:<text>" for each emitted
// delta, and a "return" when the call completes. The test's sink callback
// appends its own "sink:<text>" marker to the SAME log, so a batch-shape
// assertion can prove no sink call happened before the stream returned.
type voiceDeltaEventChatter struct {
	mu        sync.Mutex
	responses []voiceDeltaScriptedResponse
	events    *[]string
	calls     int
}

func (c *voiceDeltaEventChatter) next() *voiceDeltaScriptedResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.events != nil {
		*c.events = append(*c.events, "call:"+itoa(c.calls))
	}
	if c.calls >= len(c.responses) {
		c.calls++
		return &voiceDeltaScriptedResponse{}
	}
	r := c.responses[c.calls]
	c.calls++
	return &r
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (c *voiceDeltaEventChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	r := c.next()
	if c.events != nil {
		c.mu.Lock()
		*c.events = append(*c.events, "return")
		c.mu.Unlock()
	}
	return &llm.Response{
		Content:      strings.Join(r.deltas, ""),
		ToolCalls:    r.toolCalls,
		FinishReason: "stop",
		Usage:        llm.TokenUsage{TotalTokens: 1},
	}, nil
}

func (c *voiceDeltaEventChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *voiceDeltaEventChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	r := c.next()
	for _, d := range r.deltas {
		if c.events != nil {
			c.mu.Lock()
			*c.events = append(*c.events, "delta:"+d)
			c.mu.Unlock()
		}
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	if c.events != nil {
		c.mu.Lock()
		*c.events = append(*c.events, "return")
		c.mu.Unlock()
	}
	return &llm.Response{
		Content:      strings.Join(r.deltas, ""),
		ToolCalls:    r.toolCalls,
		FinishReason: "stop",
		Usage:        llm.TokenUsage{TotalTokens: 1},
	}, nil
}

func (c *voiceDeltaEventChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "voice-delta-events"}
}

// guardTripFirstReply is the machine-shaped first reply. It deliberately
// uses the "[unverified:" honesty label: SpokenReplyViolation catches it
// (spoken-only marker) while the shared classifyReplyGuard passes it
// byte-identically (TestSpokenGuard_LeakShapePassesSharedGuard), so the
// loop's OWN guard does not consume a chatter call before the voice adapter
// runs its bounded rewrite.
const guardTripFirstReply = "[unverified: no tools were executed this turn] I could not verify that."

// TestVoiceDeltaGuardRewriteFeedsCorrectedReplyOnce drives the REAL voice
// seam: RunOnce produces a machine-shaped reply (its deltas must NOT reach
// the sink), then RunVoiceSpokenRewriteRetry re-enters the producer with the
// rewrite nudge and produces a clean reply. The sink must receive exactly
// that corrected reply, exactly once. At 91585cde6 this failed twice over:
// the latch was already consumed by the first reply AND that first reply's
// bad deltas were already sitting in the sink.
func TestVoiceDeltaGuardRewriteFeedsCorrectedReplyOnce(t *testing.T) {
	const corrected = "the caller reached voicemail and i passed the message along."
	chatter := &voiceDeltaEventChatter{responses: []voiceDeltaScriptedResponse{
		{deltas: []string{guardTripFirstReply}},
		{deltas: []string{"the caller reached ", "voicemail and i passed ", "the message along."}},
	}}
	loop := NewAgentLoop("voice-delta-rewrite", t.TempDir(),
		WithLLMChatter(chatter),
		WithAgentConfig(AgentConfig{MaxIterations: 3}),
	)
	const convID = "conv-voice-delta-rewrite"

	var fed []string
	loop.SetVoiceDeltaSink(func(delta string) { fed = append(fed, delta) })
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := loop.RunOnce(context.Background(), "did you send it?", convID)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if reply != guardTripFirstReply {
		t.Fatalf("RunOnce reply = %q, want the machine-shaped first reply %q", reply, guardTripFirstReply)
	}
	if _, trips := SpokenReplyViolation(reply); !trips {
		t.Fatal("test setup: first reply must trip the spoken guard")
	}
	if got := strings.Join(fed, ""); strings.Contains(got, "[unverified:") {
		t.Fatalf("machine-shaped first reply reached the sink: %q", got)
	}

	// The voice adapter's bounded rewrite: re-enter the producer on the same
	// conversation through the real agent API.
	rewritten, err := loop.RunVoiceSpokenRewriteRetry(context.Background(), convID)
	if err != nil {
		t.Fatalf("RunVoiceSpokenRewriteRetry: %v", err)
	}
	if rewritten != corrected {
		t.Fatalf("rewritten reply = %q, want %q", rewritten, corrected)
	}
	if len(fed) != 1 {
		t.Fatalf("sink calls = %d (%q), want exactly ONE for the corrected reply", len(fed), fed)
	}
	if fed[0] != corrected {
		t.Fatalf("sink got %q, want ONLY the corrected reply %q", fed[0], corrected)
	}
	if chatter.calls != 2 {
		t.Fatalf("LLM calls = %d, want 2 (first reply + rewrite)", chatter.calls)
	}
}

// TestVoiceDeltaSinkBatchesFinalIteration pins the V1 final-reply boundary
// at the PRODUCTION bridge (SetVoiceDeltaSink -> RunOnce), in its H14c
// shape: the FIRST COMPLETE SENTENCE reaches the sink mid-stream as its own
// call, and the entire remainder arrives as ONE batched call after the LLM
// stream returns — exactly two calls for a three-sentence reply, and no
// sink call between the first sentence and the stream's return (mid-sentence
// text can never leak while the tool-call decision is still open). If
// anyone restores per-token forwarding the call count jumps past two and
// this pin fails.
func TestVoiceDeltaSinkBatchesFinalIteration(t *testing.T) {
	deltas := []string{"First sentence. ", "Second sentence. ", "Third sentence."}
	events := make([]string, 0, 16)
	chatter := &voiceDeltaEventChatter{
		responses: []voiceDeltaScriptedResponse{{deltas: deltas}},
		events:    &events,
	}
	loop := NewAgentLoop("voice-delta-batch", t.TempDir(), WithLLMChatter(chatter))

	var fed []string
	loop.SetVoiceDeltaSink(func(delta string) {
		events = append(events, "sink:"+delta)
		fed = append(fed, delta)
	})
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta-batch")
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if want := strings.Join(deltas, ""); reply != want {
		t.Fatalf("reply = %q, want %q", reply, want)
	}
	if len(fed) != 2 {
		t.Fatalf("sink calls = %d (%q), want TWO (streamed first sentence + remainder batch, H14c)", len(fed), fed)
	}
	if fed[0] != "First sentence." {
		t.Fatalf("first sink call = %q, want the complete first sentence", fed[0])
	}
	if fed[1] != " Second sentence. Third sentence." {
		t.Fatalf("remainder sink call = %q, want the full post-boundary remainder in ONE batch", fed[1])
	}
	if strings.Join(fed, "") != reply {
		t.Fatalf("sink calls concatenated = %q, want the full final reply %q", strings.Join(fed, ""), reply)
	}
	// All deltas and the stream's return must precede the REMAINDER call:
	// only the first sentence flushes early; everything after the first
	// terminator stays buffered until the stream completes.
	sinkIdx := []int{}
	for i, e := range events {
		if strings.HasPrefix(e, "sink:") {
			sinkIdx = append(sinkIdx, i)
		}
	}
	if len(sinkIdx) != 2 {
		t.Fatalf("sink events = %d in %q, want 2", len(sinkIdx), events)
	}
	lastDelta, lastReturn := -1, -1
	for i, e := range events[:sinkIdx[1]] {
		if strings.HasPrefix(e, "delta:") {
			lastDelta = i
		}
		if e == "return" {
			lastReturn = i
		}
	}
	if lastDelta < 0 || lastReturn < lastDelta {
		t.Fatalf("remainder fired before the delta stream completed: %q", events)
	}
}
