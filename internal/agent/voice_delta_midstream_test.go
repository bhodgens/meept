package agent

// H14c pins (open item 2, fixwave 2026-12-02): the agent bridge streams the
// FIRST COMPLETE SENTENCE of the authoritative reply generation into the
// voice delta sink MID-GENERATION (per-token deltas, not after the stream
// completes), so the daemon talk loop's streamSayTurn registers the
// first-sentence boundary while the model is still producing the reply and
// the token-level retraction (EventRetract) becomes genuinely
// mid-generation-capable.
//
// Shape: the streamed prefix is bounded at the FIRST sentence terminator
// (the same terminator set voice.StreamSink's drain uses: '.', '!', '?',
// '\n'). Every sink delta set therefore carries (streamed prefix, then the
// post-boundary remainder as ONE final batch) and
// strings.Join(all deltas, "") == the authoritative reply exactly (no
// dropped or duplicated text). Everything AFTER the first terminator stays
// buffered until the stream completes: the tool-call decision is only
// knowable after the full response, so mid-sentence text can still never
// leak into the sink.
//
// Off-rows stay byte-identical: a tool-call iteration discards its buffer
// before its first terminator can ever flush, a chat lane (no sink)
// triggers no forwarder and no guard, and a machine-shaped reply whose
// first sentence ALREADY streamed retracts it through the
// SpokenReplyViolation branch (the adapter's clear/gen machinery retires
// the aired prefix audio before the corrected reply).

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// voiceDeltaStreamChatter emits assistant text deltas one rune (chunk) at a
// time through the real streaming callback, with an optional pause between
// two chunks so the test can observe the sink receiving the first sentence
// WHILE the stream is still open (the mid-generation proof).
type voiceDeltaStreamChatter struct {
	chunks     []string
	between    time.Duration // pause inserted after chunk index pauseAfter
	pauseAfter int
}

func (c *voiceDeltaStreamChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.response(), nil
}

func (c *voiceDeltaStreamChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *voiceDeltaStreamChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	for i, d := range c.chunks {
		if c.between > 0 && i == c.pauseAfter {
			select {
			case <-time.After(c.between):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	return c.response(), nil
}

func (c *voiceDeltaStreamChatter) response() *llm.Response {
	return &llm.Response{Content: strings.Join(c.chunks, ""), FinishReason: "stop"}
}

func (c *voiceDeltaStreamChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "voice-delta-stream"}
}

// TestVoiceDeltaFirstSentenceStreamsMidGeneration is the H14c pin: the sink
// receives the first complete sentence of the final-reply iteration BEFORE
// the LLM stream returns, and the rest of the reply arrives only after the
// stream completed. Red-proves the fix: with the mid-stream flush reverted
// (batch-only commit), both sink deltas land after "return" and this pin
// fails.
func TestVoiceDeltaFirstSentenceStreamsMidGeneration(t *testing.T) {
	const first = "First sentence. "
	const rest = "Second sentence. Third sentence."
	chatter := &voiceDeltaStreamChatter{
		chunks:     []string{"First sen", "tence. ", "Second ", "sentence.", " Third sentence."},
		between:    120 * time.Millisecond,
		pauseAfter: 1, // pause after the first sentence is complete
	}

	var (
		mu       sync.Mutex
		fed      []string
		fedAt    []time.Time
		returnAt time.Time
	)
	// Wrap the chatter to stamp the stream-return instant.
	chatter2 := &stampReturnChatter{inner: chatter, onReturn: func() {
		mu.Lock()
		returnAt = time.Now()
		mu.Unlock()
	}}
	loop := NewAgentLoop("voice-delta-midgen", t.TempDir(), WithLLMChatter(chatter2))

	loop.SetVoiceDeltaSink(func(delta string) {
		mu.Lock()
		fed = append(fed, delta)
		fedAt = append(fedAt, time.Now())
		mu.Unlock()
	})
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta-midgen")
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if want := first + rest; reply != want {
		t.Fatalf("reply = %q, want %q", reply, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(fed) < 2 {
		t.Fatalf("sink calls = %d (%q), want >= 2 (streamed prefix + remainder)", len(fed), fed)
	}
	if fed[0] != strings.TrimSpace(first) {
		t.Fatalf("first sink delta = %q, want the complete first sentence %q", fed[0], first)
	}
	if strings.Join(fed, "") != reply {
		t.Fatalf("sink deltas %q concatenated != reply %q (text lost or duplicated)", fed, reply)
	}
	// The first sentence delta must arrive BEFORE the stream returned
	// (mid-generation), and the remainder delta strictly after it.
	if returnAt.IsZero() {
		t.Fatal("stream-return instant never stamped")
	}
	if !fedAt[0].Before(returnAt) {
		t.Fatalf("first sentence reached the sink AT/AFTER the stream returned (batch-only flush); fedAt=%v returnAt=%v", fedAt[0], returnAt)
	}
	if fedAt[len(fedAt)-1].Before(fedAt[0]) {
		t.Fatalf("remainder delta arrived before the prefix: %v vs %v", fedAt, fedAt[0])
	}
}

// stampReturnChatter wraps a StreamingChatter and stamps the instant the
// delta stream returned.
type stampReturnChatter struct {
	inner    llm.Chatter
	onReturn func()
}

func (c *stampReturnChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	r, err := c.inner.Chat(ctx, messages, opts...)
	c.onReturn()
	return r, err
}

func (c *stampReturnChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, cb llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.inner.ChatWithProgress(ctx, msgs, cb, opts...)
}

func (c *stampReturnChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	type deltaChatter interface {
		ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error)
	}
	dc, ok := c.inner.(deltaChatter)
	if !ok {
		return c.inner.Chat(ctx, msgs, opts...)
	}
	r, err := dc.ChatWithDeltaCallback(ctx, msgs, onDelta, opts...)
	c.onReturn()
	return r, err
}

func (c *stampReturnChatter) Config() *llm.ModelConfig {
	return c.inner.Config()
}

// TestVoiceDeltaExactlyOnceAcrossStreamAndBatch is the exactly-once pin:
// no matter how the sentence terminators split the delta stream, the sink
// receives the reply text EXACTLY once (concatenation == reply).
func TestVoiceDeltaExactlyOnceAcrossStreamAndBatch(t *testing.T) {
	cases := [][]string{
		{"One. ", "Two. ", "Three."},
		{"On", "e. Tw", "o. Three", "."},
		{"First! ", "Second? Third."},
		{"Multi\nline reply.\nTail"},
		{"Unterminated tail only, no terminator"},
	}
	for i, chunks := range cases {
		chatter := &voiceDeltaStreamChatter{chunks: chunks}
		loop := NewAgentLoop(fmt.Sprintf("voice-delta-exactly-once-%d", i), t.TempDir(), WithLLMChatter(chatter))
		var fed []string
		loop.SetVoiceDeltaSink(func(delta string) { fed = append(fed, delta) })
		reply, err := loop.RunOnce(context.Background(), "go", fmt.Sprintf("conv-voice-delta-exactly-once-%d", i))
		if err != nil {
			t.Fatalf("case %d RunOnce: %v", i, err)
		}
		if want := strings.Join(chunks, ""); reply != want {
			t.Errorf("case %d reply = %q, want %q", i, reply, want)
		}
		if got := strings.Join(fed, ""); got != strings.Join(chunks, "") {
			t.Errorf("case %d sink concat = %q, want %q (exactly-once violated)", i, got, strings.Join(chunks, ""))
		}
	}
}

// TestVoiceDeltaToolIterationNeverStreamsPrefix pins the V1 gate against the
// new early flush: a TOOL-CALL iteration that streams a full first sentence
// plus chatter must NEVER reach the sink — the early flush must be armed by
// the final-reply posture, not by any iteration's text. The tool iteration
// even completes a sentence, which with a mis-armed early flush would
// stream into the sink before the authoritative iteration runs.
func TestVoiceDeltaToolIterationNeverStreamsPrefix(t *testing.T) {
	chatter := &voiceDeltaScriptedChatter{responses: []voiceDeltaScriptedResponse{
		{
			deltas: []string{"Let me look that up for you. ", "Checking the records..."},
			toolCalls: []llm.ToolCall{{
				ID:   "tc-vd-stream-1",
				Type: "function",
				Function: llm.ToolCallFunction{
					Name:      "voice_delta_probe",
					Arguments: `{}`,
				},
			}},
		},
		{deltas: []string{"The records say forty-two."}},
	}}
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("voice_delta_probe", "test probe", func(_ context.Context, _ map[string]any) (any, error) {
		return map[string]any{"ok": true}, nil
	}))
	loop := NewAgentLoop("voice-delta-tool-prefix", t.TempDir(),
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithAgentConfig(AgentConfig{MaxIterations: 5}),
	)
	loop.executor = NewExecutor(registry, nil)

	var fed []string
	loop.SetVoiceDeltaSink(func(delta string) { fed = append(fed, delta) })
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := loop.RunOnce(context.Background(), "what do the records say?", "conv-voice-delta-tool-prefix")
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if reply != "The records say forty-two." {
		t.Fatalf("reply = %q, want %q", reply, "The records say forty-two.")
	}
	// H14c retractable-flush ledger: the tool-planning iteration's first
	// sentence is clean prose, so it CAN early-flush before the tool-call
	// decision is known — but the discard at the tool-call branch
	// immediately retracts it through the marker control-edge delta. The
	// audible ledger must therefore read: tool prefix, retraction of the
	// tool prefix, authoritative reply. Nothing else (no planning
	// mid-sentence text, no duplicate, no orphaned prefix).
	want := []string{
		"Let me look that up for you.",
		"\x00voice-retract:Let me look that up for you.\x00",
		"The records say forty-two.",
	}
	if len(fed) != len(want) {
		t.Fatalf("sink calls = %d (%q), want exactly %+v", len(fed), fed, want)
	}
	for i := range want {
		if fed[i] != want[i] {
			t.Fatalf("sink call[%d] = %q, want %q (tool-iteration chatter leaked or unretracted)", i, fed[i], want[i])
		}
	}
}

// TestVoiceDeltaGuardTripRetractsStreamedPrefix pins the guard posture with
// the early flush armed: a machine-shaped reply whose FIRST SENTENCE already
// streamed into the sink must retract exactly that prefix through the
// guard branch, and the corrected reply's text must arrive as the next
// generation's flush (the adapter retires the aired prefix audio with its
// clear/gen machinery before speaking the correction — no re-speak).
func TestVoiceDeltaGuardTripRetractsStreamedPrefix(t *testing.T) {
	const corrected = "the caller reached voicemail and i passed the message along."
	chatter := &voiceDeltaEventChatter{responses: []voiceDeltaScriptedResponse{
		// The machine-shaped reply carries its leak AFTER the first
		// terminator, so the first sentence streams clean and the
		// guard trip happens at commit.
		{deltas: []string{"Working on it. [unverified: no tools were executed this turn] detail"}},
		{deltas: []string{"the caller reached ", "voicemail and i passed ", "the message along."}},
	}}
	loop := NewAgentLoop("voice-delta-guard-prefix", t.TempDir(),
		WithLLMChatter(chatter),
		WithAgentConfig(AgentConfig{MaxIterations: 3}),
	)
	const convID = "conv-voice-delta-guard-prefix"

	var (
		mu    sync.Mutex
		fed   []string
	)
	loop.SetVoiceDeltaSink(func(delta string) {
		mu.Lock()
		fed = append(fed, delta)
		mu.Unlock()
	})
	defer loop.SetVoiceDeltaSink(nil)

	workingReply := "Working on it. [unverified: no tools were executed this turn] detail"

	reply, err := loop.RunOnce(context.Background(), "did you send it?", convID)
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if reply != workingReply {
		t.Fatalf("RunOnce reply = %q, want the machine-shaped first reply %q", reply, workingReply)
	}

	// The first sentence of the bad reply DID stream (mid-generation; the
	// guard only knows the full shape after the stream completes). The
	// guard branch has ALREADY retracted it (the \x00voice-retract: marker
	// delta the daemon adapter consumes as a control edge), so the sink
	// ledger reads: streamed prefix, then the retraction naming it.
	mu.Lock()
	if len(fed) != 2 || fed[0] != "Working on it." || !strings.HasPrefix(fed[1], "\x00voice-retract:Working on it.") {
		mu.Unlock()
		t.Fatalf("bad reply's sink ledger = %q, want [streamed prefix, retraction-of-prefix]", fed)
	}
	mu.Unlock()

	// The adapter's bounded rewrite: the retraction (the adapter's
	// clear/gen retire of the aired prefix) plus the corrected reply's
	// flush.
	rewritten, err := loop.RunVoiceSpokenRewriteRetry(context.Background(), convID)
	if err != nil {
		t.Fatalf("RunVoiceSpokenRewriteRetry: %v", err)
	}
	if rewritten != corrected {
		t.Fatalf("rewritten reply = %q, want %q", rewritten, corrected)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(fed, ""); strings.Contains(got, "[unverified:") {
		t.Fatalf("machine-shaped text reached the sink: %q", got)
	}
	if len(fed) != 3 || fed[2] != corrected {
		t.Fatalf("post-rewrite sink ledger = %q, want [prefix, retraction, %s] (prefix retired exactly once, correction exactly once)", fed, corrected)
	}
}

// TestVoiceDeltaStreamOffChatLaneInert pins the chat-lane off row: with no
// sink installed (chat posture), a clean streaming turn produces no voice
// delta activity at all — no forwarder, no guard scan, no latent state.
func TestVoiceDeltaStreamOffChatLaneInert(t *testing.T) {
	chatter := &voiceDeltaStreamChatter{chunks: []string{"First sentence. ", "Second sentence."}}
	loop := NewAgentLoop("voice-delta-chat-inert", t.TempDir(), WithLLMChatter(chatter))

	reply, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta-chat-inert")
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if reply != "First sentence. Second sentence." {
		t.Fatalf("reply = %q, want %q", reply, "First sentence. Second sentence.")
	}
	loop.mu.RLock()
	flushed := loop.voiceDeltaFlushed
	bufLen := loop.voiceDeltaBuf.Len()
	loop.mu.RUnlock()
	if flushed {
		t.Fatal("chat lane (no sink) consumed the one-flush latch; the guard scan must stay off")
	}
	if bufLen != 0 {
		t.Fatalf("chat lane left %d buffered bytes; the off row must stay byte-identical (no capture)", bufLen)
	}
}
