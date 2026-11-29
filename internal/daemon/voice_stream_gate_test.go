package daemon

// Phase-0 gate tests for branch 02 (LLM -> TTS sentence streaming), F6:
// the agent-loop delta sink seam (CT6), the daemon bridge's per-turn sink on
// the turn ctx (CT5), the full-reply-once transcript invariant (CT7 P4), and
// the stream_reply default-on config (CT4).
//
// TEST-ONLY. These compile-RED today on symbols landing in 02/01:
// AgentLoop.SetVoiceDeltaSink, voice.NewStreamSink / StreamSinkFrom /
// WithStreamSink, loopTurnRunner.streamReply (named in leaf 01), and
// config.VoiceConfig.StreamReply. They must go GREEN unchanged when 02/01
// lands. All assertions use FROZEN contract symbols — no impl-private
// observability methods are assumed. The fake StreamingChatter observes the
// sink the bridge attaches to the ctx that reaches the LLM call: that ctx IS
// the one loopTurnRunner wraps with voice.WithStreamSink.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/pkg/id"
)

// reasoningMarker rides the SEPARATE reasoning channel. It is model-only
// scaffolding: it must never reach the voice delta sink (assistant TEXT
// deltas only, CT6), exactly as tool-argument JSON never does.
const reasoningMarker = "INTERNAL_REASONING_MUST_NOT_BE_SPOKEN_7f3a"

// streamChatter is a fake StreamingChatter: it emits scripted assistant TEXT
// deltas and records the StreamSink found on the turn ctx that reaches its
// streaming callback (the one the daemon bridge attached).
type streamChatter struct {
	mu        sync.Mutex
	deltas    []string
	sinksSeen []*voice.StreamSink
}

func (c *streamChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	return c.response(), nil
}

func (c *streamChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *streamChatter) ChatWithDeltaCallback(ctx context.Context, _ []llm.ChatMessage, onDelta llm.DeltaCallback, _ ...llm.ChatOption) (*llm.Response, error) {
	// The ctx here is the bridge's turn ctx (voice.WithStreamSink). Capture
	// the sink so the test can assert the bridge attached one and that the
	// loop fed it the text deltas below.
	c.mu.Lock()
	c.sinksSeen = append(c.sinksSeen, voice.StreamSinkFrom(ctx))
	c.mu.Unlock()
	for _, d := range c.deltas {
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	return c.response(), nil
}

func (c *streamChatter) response() *llm.Response {
	var full strings.Builder
	c.mu.Lock()
	for _, d := range c.deltas {
		full.WriteString(d)
	}
	c.mu.Unlock()
	return &llm.Response{
		Content:      full.String(),
		Reasoning:    reasoningMarker, // separate channel, never a text delta
		FinishReason: "stop",
	}
}

func (c *streamChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "stream-stub"}
}

func (c *streamChatter) setDeltas(deltas []string) {
	c.mu.Lock()
	c.deltas = deltas
	c.mu.Unlock()
}

func (c *streamChatter) lastSink() *voice.StreamSink {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sinksSeen) == 0 {
		return nil
	}
	return c.sinksSeen[len(c.sinksSeen)-1]
}

// deltaRig builds a loopTurnRunner over a fake streaming chatter and an
// in-memory session store. No live network and no real LLM is involved — the
// harness is the same AgentLoop + fake-Chatter + Manager shape the existing
// voice reasoning/guard tests use.
type deltaRig struct {
	runner   *loopTurnRunner
	chatter  *streamChatter
	sessions *session.MemoryStore
}

func newDeltaRig(t *testing.T, deltas []string) *deltaRig {
	t.Helper()
	logger := testLogger(t)
	sessions := session.NewMemoryStore(logger)
	chatter := &streamChatter{deltas: deltas}
	template := agent.NewAgentLoop("template-voice-delta", t.TempDir(),
		agent.WithLLMChatter(chatter),
		agent.WithToolRegistry(agent.NewPlaceholderToolRegistry()))
	mgr := agent.NewManager(agent.ManagerConfig{SessionStore: sessions})
	r := &loopTurnRunner{
		mgr:         mgr,
		template:    template,
		workingDir:  t.TempDir(),
		sessions:    sessions,
		streamReply: true, // leaf 01's resolved bool on the runner; CT4 on
		logger:      logger,
	}
	return &deltaRig{runner: r, chatter: chatter, sessions: sessions}
}

func (g *deltaRig) newSession(t *testing.T) voice.SessionHandle {
	t.Helper()
	sess, err := g.sessions.Create("voice delta " + id.Generate("cc"))
	if err != nil {
		t.Fatalf("session Create: %v", err)
	}
	return voice.SessionHandle{ID: sess.ID, ConversationID: sess.ConversationID}
}

// TestDeltaSinkReceivesTextOnly pins CT6: the voice delta sink fed by the
// loop receives ASSISTANT TEXT deltas only — not separate-channel reasoning
// (nor, by the same seam, tool-call arguments). The fake chatter emits clean
// text deltas and carries a distinctive marker on the reasoning channel; the
// sink must contain the text and never the marker.
func TestDeltaSinkReceivesTextOnly(t *testing.T) {
	g := newDeltaRig(t, []string{"The quick ", "brown fox jumps."})
	handle := g.newSession(t)

	if _, err := g.runner.Run(context.Background(), handle, "what happened?"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sink := g.chatter.lastSink()
	if sink == nil {
		t.Fatal("no StreamSink on the turn ctx reaching the LLM call (bridge did not attach one with streamReply on)")
	}
	fed := normalizeDeltaText(sink.Remainder())
	if strings.Contains(fed, reasoningMarker) {
		t.Errorf("voice delta sink received separate-channel reasoning: %q", fed)
	}
	if got, want := fed, "The quick brown fox jumps."; got != want {
		t.Errorf("voice delta sink content = %q, want text deltas only %q", got, want)
	}
}

// TestSinkIsPerTurnFresh pins CT5's per-turn sink lifecycle: two sequential
// Runs on the same cached loop clone attach DIFFERENT sinks, and turn 2's
// sink never carries turn 1's text (no cross-turn leak).
func TestSinkIsPerTurnFresh(t *testing.T) {
	g := newDeltaRig(t, []string{"First turn text."})
	handle := g.newSession(t)

	if _, err := g.runner.Run(context.Background(), handle, "turn one"); err != nil {
		t.Fatalf("Run turn 1: %v", err)
	}
	first := g.chatter.lastSink()
	if first == nil {
		t.Fatal("turn 1 turn ctx has no StreamSink with streamReply on")
	}
	firstText := normalizeDeltaText(first.Remainder())

	g.chatter.setDeltas([]string{"Second turn text."})
	if _, err := g.runner.Run(context.Background(), handle, "turn two"); err != nil {
		t.Fatalf("Run turn 2: %v", err)
	}
	second := g.chatter.lastSink()
	if second == nil {
		t.Fatal("turn 2 turn ctx has no StreamSink with streamReply on")
	}
	if first == second {
		t.Error("turn 2 reused turn 1's StreamSink; each turn must attach a FRESH sink")
	}
	if got := normalizeDeltaText(second.Remainder()); strings.Contains(got, "First turn") {
		t.Errorf("turn 2 sink carries turn 1 text: %q", got)
	}
	if got, want := firstText, "First turn text."; got != want {
		t.Errorf("turn 1 sink content = %q, want %q", got, want)
	}
}

// TestTranscriptFullReplyOnce pins CT7 P4: a streamed turn persists the FULL
// authoritative reply exactly once in session history (one assistant row),
// never one row per streamed sentence.
func TestTranscriptFullReplyOnce(t *testing.T) {
	reply := "First sentence. Second sentence. Third sentence."
	g := newDeltaRig(t, []string{"First sentence. ", "Second sentence. ", "Third sentence."})
	handle := g.newSession(t)

	got, err := g.runner.Run(context.Background(), handle, "tell me the report")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got != reply {
		t.Errorf("Run reply = %q, want full reply %q", got, reply)
	}
	msgs, err := g.sessions.GetMessages(handle.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	var assistant int
	for _, m := range msgs {
		if strings.EqualFold(m.Role, "assistant") {
			assistant++
			if normalizeDeltaText(m.Content) != normalizeDeltaText(reply) {
				t.Errorf("stored assistant row = %q, want full reply %q", m.Content, reply)
			}
		}
	}
	if assistant != 1 {
		t.Errorf("stored assistant rows = %d, want exactly 1 (full reply, not fragments)", assistant)
	}
}

// TestStreamReplyDefault pins CT4: voice.stream_reply is default ON (nil
// resolves true); an explicit false is preserved for the legacy off row.
func TestStreamReplyDefault(t *testing.T) {
	cfg := config.DefaultConfig()
	if cfg.Voice.StreamReply == nil || !*cfg.Voice.StreamReply {
		t.Errorf("voice.stream_reply default = %v, want non-nil true (streaming ON out of the box)", cfg.Voice.StreamReply)
	}

	off := config.DefaultConfig()
	no := false
	off.Voice.StreamReply = &no
	if off.Voice.StreamReply == nil || *off.Voice.StreamReply {
		t.Error("explicit stream_reply=false was not preserved")
	}
}

func normalizeDeltaText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
