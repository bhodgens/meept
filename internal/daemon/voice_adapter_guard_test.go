package daemon

// Bughunt 2026-12-04 C2 pins: when the spoken guard trips at the ADAPTER
// (the loop's retraction marker consumed by voice_employee.go's sink
// callback without any talk-loop wasGuarded handoff), the retraction must
// become a REAL control edge — the turn context carries a pending-clear
// edge that a wired completion path drains into an EventClear — not a log
// line. And the corrected (rewritten) reply must be DELIVERED, never
// dropped: the stale aired prefix must never stand as the answer.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/voice"
)

// streamingReplyChatter serves scripted replies DELTA-FEED (the
// ChatWithDeltaCallback lane chatWithFailoverRaw takes when streaming is
// supported): the first sentence of the reply reaches the loop's forwarder
// mid-generation and early-flushes through the voice sink — the aired
// prefix the C2 retraction must name.
type streamingReplyChatter struct {
	mu      sync.Mutex
	replies []string
	calls   int
}

func (c *streamingReplyChatter) nextReply() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.calls
	if i >= len(c.replies) {
		i = len(c.replies) - 1
	}
	c.calls++
	return c.replies[i]
}

func (c *streamingReplyChatter) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *streamingReplyChatter) Chat(ctx context.Context, msgs []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.ChatWithDeltaCallback(ctx, msgs, nil, opts...)
}

func (c *streamingReplyChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, p llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.ChatWithDeltaCallback(ctx, msgs, nil, opts...)
}

func (c *streamingReplyChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	reply := c.nextReply()
	if onDelta != nil {
		// Split at the first sentence terminator so the first sentence
		// rides its own delta (the early-flush trigger) and the remainder
		// a second one — the real streaming shape.
		for i := 0; i < len(reply); i++ {
			if reply[i] == '.' || reply[i] == '!' || reply[i] == '?' {
				if err := onDelta(reply[:i+1]); err != nil {
					return nil, err
				}
				if rest := reply[i+1:]; rest != "" {
					if err := onDelta(rest); err != nil {
						return nil, err
					}
				}
				return &llm.Response{Content: reply, Usage: llm.TokenUsage{TotalTokens: 1}}, nil
			}
		}
		if err := onDelta(reply); err != nil {
			return nil, err
		}
	}
	return &llm.Response{Content: reply, Usage: llm.TokenUsage{TotalTokens: 1}}, nil
}

func (c *streamingReplyChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "adapter-guard-streaming"}
}

// TestAdapterGuardTripLatchesPendingClear drives the REAL adapter shape
// through loopTurnRunner.Run with stream-reply armed: the loop streams a
// clean first sentence (the aired prefix), the runner returns a
// machine-shaped reply (leakShapedReply — the talk loop's per-sentence
// scan would have missed it; the trip happens at the ADAPTER), and the
// adapter's bounded rewrite returns a corrected reply. The pins:
//  1. the rewrite is DELIVERED (never dropped — a stale prefix must never
//     stand as the answer);
//  2. the turn context's pending-clear edge was LATCHED by the retraction
//     marker the loop emitted for the aired prefix — proving the trip is
//     carried to the wire boundary as a control edge (a wired
//     Binding.RunTurn with SendSay turns this exact edge into exactly one
//     EventClear; the voice package's own pin covers the drain);
//  3. exactly 2 LLM calls (turn + one bounded rewrite).
//
// adapterGuardReply's first sentence is CLEAN speakable prose (it
// early-flushes through the sink and "airs"), while the FULL reply trips
// the spoken guard on the tool_call_id marker deeper in the text — the
// adapter-level trip shape whose prefix the marker retraction must name.
const adapterGuardReply = "Here is what I found for you right away. " +
	"Verified evidence from an earlier real tool execution: tool_call_id call_ad75ede0b24b4933aa30100b returned success=true."

func TestAdapterGuardTripLatchesPendingClear(t *testing.T) {
	const corrected = "I checked the schedule for you and the slot is open."
	// streamingChatter feeds the reply as deltas so the loop's forwarder
	// EARLY-FLUSHES the first sentence (the aired prefix) mid-generation —
	// the real streaming-lane shape whose prefix the guard trip must
	// retract through the marker.
	chatter := &streamingReplyChatter{replies: []string{adapterGuardReply, corrected}}
	logger := testLogger(t)
	sessions := session.NewMemoryStore(logger)
	template := agent.NewAgentLoop("template-adapter-guard", t.TempDir(),
		agent.WithLLMChatter(chatter))
	mgr := agent.NewManager(agent.ManagerConfig{SessionStore: sessions})
	r := &loopTurnRunner{
		mgr:        mgr,
		template:   template,
		workingDir: t.TempDir(),
		sessions:   sessions,
		// streamReply ON: the streaming block arms so the loop's
		// forwarder early-flushes the first sentence and the guard trip
		// carries the retraction marker through the adapter's sink
		// callback (the C2 shape).
		streamReply: true,
		logger:      logger,
	}

	sink := voice.NewStreamSink()
	pending := voice.NewPendingClearFrame()
	ctx := voice.WithStreamSink(voice.WithPendingClearFrame(context.Background(), pending), sink)

	sess, err := sessions.Create("adapter guard call")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	reply, err := r.Run(ctx, voice.SessionHandle{
		ID: sess.ID, ConversationID: sess.ConversationID,
	}, "did you check the schedule?")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Pin 1: the corrected rewrite is DELIVERED — the stale machine-shaped
	// prefix never stands as the answer.
	if !strings.Contains(reply, "slot is open") {
		t.Fatalf("reply = %q, want the corrected rewrite DELIVERED (C2: never drop the corrected reply)", reply)
	}
	if strings.Contains(reply, "[unverified:") || strings.Contains(reply, "tool_call_id") {
		t.Fatalf("machine-shaped text shipped: %q", reply)
	}

	// Pin 2: the retraction edge reached the wire boundary — latched.
	if !pending.TestAndClear() {
		t.Fatalf("the adapter consumed the loop's retraction marker but the pending-clear edge was never latched (C2: the marker is a control edge, not a log line)")
	}
	if pending.TestAndClear() {
		t.Fatalf("the pending-clear edge drained twice (exactly-once violated)")
	}

	// Pin 3: the bounded-retry posture holds (turn + one rewrite).
	if got := chatter.callCount(); got != 2 {
		t.Fatalf("LLM calls = %d, want exactly 2 (original + one bounded rewrite)", got)
	}
}

// TestAdapterGuardCleanReplyDoesNotLatch pins the off-row: a clean reply
// with a live pending-clear slot never latches the edge (no spurious clear
// on a call where the guard never tripped).
func TestAdapterGuardCleanReplyDoesNotLatch(t *testing.T) {
	chatter := &scriptedChatter{replies: []string{cleanSpokenReply}}
	r, sessions := spokenGuardRunner(t, chatter, nil)

	pending := voice.NewPendingClearFrame()
	ctx := voice.WithPendingClearFrame(context.Background(), pending)
	sess, err := sessions.Create("adapter clean call")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := r.Run(ctx, voice.SessionHandle{
		ID: sess.ID, ConversationID: sess.ConversationID,
	}, "hello, I'm calling about the invoice"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if pending.TestAndClear() {
		t.Fatalf("a clean reply latched the pending-clear edge — the guard must only latch on a real trip")
	}
}

// compile-time reference keepers (the rig's unused-import guards).
var (
	_ = agent.VoiceSpokenFallbackLine
	_ = llm.TokenUsage{}
	_ = session.NewMemoryStore
	_ = sync.Mutex{}
)
