package agent

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// voiceDeltaChatter is a minimal StreamingChatter: it emits scripted assistant
// TEXT deltas through the callback and returns their concatenation as content.
type voiceDeltaChatter struct {
	deltas []string
}

func (c *voiceDeltaChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.response(), nil
}

func (c *voiceDeltaChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *voiceDeltaChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	for _, d := range c.deltas {
		if err := onDelta(d); err != nil {
			return nil, err
		}
	}
	return c.response(), nil
}

func (c *voiceDeltaChatter) response() *llm.Response {
	return &llm.Response{Content: strings.Join(c.deltas, ""), FinishReason: "stop"}
}

func (c *voiceDeltaChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "voice-delta-stub"}
}

// voiceDeltaScriptedChatter emits one scripted response per LLM call, with
// per-response assistant TEXT deltas. It drives a multi-iteration turn
// through the REAL reasoningCycle (RunOnce): iteration 1 carries tool calls
// plus tool-planning chatter, a later iteration carries the authoritative
// final text. Both delta streams go through the same delta callback, so the
// sink pin proves the final-reply gate really separates them.
type voiceDeltaScriptedChatter struct {
	mu        sync.Mutex
	responses []voiceDeltaScriptedResponse
	calls     int
}

type voiceDeltaScriptedResponse struct {
	deltas    []string
	toolCalls []llm.ToolCall
}

func (c *voiceDeltaScriptedChatter) next() *voiceDeltaScriptedResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls >= len(c.responses) {
		return &voiceDeltaScriptedResponse{}
	}
	r := c.responses[c.calls]
	c.calls++
	return &r
}

func (c *voiceDeltaScriptedChatter) Chat(ctx context.Context, messages []llm.ChatMessage, opts ...llm.ChatOption) (*llm.Response, error) {
	r := c.next()
	return &llm.Response{
		Content:      strings.Join(r.deltas, ""),
		ToolCalls:    r.toolCalls,
		FinishReason: "stop",
		Usage:        llm.TokenUsage{TotalTokens: 1},
	}, nil
}

func (c *voiceDeltaScriptedChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *voiceDeltaScriptedChatter) ChatWithDeltaCallback(ctx context.Context, msgs []llm.ChatMessage, onDelta llm.DeltaCallback, opts ...llm.ChatOption) (*llm.Response, error) {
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

func (c *voiceDeltaScriptedChatter) Config() *llm.ModelConfig {
	return &llm.ModelConfig{ModelID: "voice-delta-scripted"}
}

// TestVoiceDeltaSinkOnlyFinalReplyIteration is the V1 pin. A real RunOnce
// drives two reasoning iterations: iteration 1 emits tool-planning chatter
// AND a tool call (executed against a real tool registry), iteration 2 emits
// the authoritative final answer. The voice delta sink must contain ONLY the
// final answer — no tool-planning text, no tool chatter. With the old code
// (every iteration forwarded its deltas) the sink carried both, the talk
// loop's streamRemainder saw a divergence, and the caller heard the planning
// text while the real answer was suppressed. Uses the real loop APIs only.
func TestVoiceDeltaSinkOnlyFinalReplyIteration(t *testing.T) {
	toolChatter := "Let me look that up for you. "
	finalChatter := "The answer is forty-two."
	chatter := &voiceDeltaScriptedChatter{responses: []voiceDeltaScriptedResponse{
		{
			deltas: []string{toolChatter},
			toolCalls: []llm.ToolCall{{
				ID:   "tc-vd-1",
				Type: "function",
				Function: llm.ToolCallFunction{
					Name:      "voice_delta_probe",
					Arguments: `{}`,
				},
			}},
		},
		{deltas: []string{finalChatter}},
	}}
	registry := NewPlaceholderToolRegistry()
	registry.Register(NewMockTool("voice_delta_probe", "test probe", func(_ context.Context, _ map[string]any) (any, error) {
		return map[string]any{"ok": true}, nil
	}))
	loop := NewAgentLoop("voice-delta-multi", t.TempDir(),
		WithLLMChatter(chatter),
		WithToolRegistry(registry),
		WithAgentConfig(AgentConfig{MaxIterations: 5}),
	)
	loop.executor = NewExecutor(registry, nil)

	var got strings.Builder
	loop.SetVoiceDeltaSink(func(delta string) { got.WriteString(delta) })
	defer loop.SetVoiceDeltaSink(nil)

	reply, err := loop.RunOnce(context.Background(), "what is the answer?", "conv-voice-delta-multi")
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if reply != finalChatter {
		t.Errorf("reply = %q, want %q", reply, finalChatter)
	}
	if fed := got.String(); fed != finalChatter {
		t.Errorf("voice delta sink = %q, want ONLY the final reply %q (no tool-planning text)", fed, finalChatter)
	}
	if chatter.calls != 2 {
		t.Errorf("LLM calls = %d, want 2 (tool iteration + final)", chatter.calls)
	}
}

// TestVoiceDeltaSinkForwardsTextDeltas pins CT6 at the agent seam: a sink
// installed by SetVoiceDeltaSink receives the raw assistant TEXT deltas from
// the streaming callback, and clearing it (nil) stops forwarding — cached
// clones never leak a sink across turns. Reasoning/tool args never enter the
// delta callback, so they cannot reach this seam.
func TestVoiceDeltaSinkForwardsTextDeltas(t *testing.T) {
	chatter := &voiceDeltaChatter{deltas: []string{"The quick ", "brown fox."}}
	loop := NewAgentLoop("voice-delta-test", t.TempDir(), WithLLMChatter(chatter))

	var got strings.Builder
	loop.SetVoiceDeltaSink(func(delta string) { got.WriteString(delta) })
	defer loop.SetVoiceDeltaSink(nil)

	_, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta")
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if want := "The quick brown fox."; got.String() != want {
		t.Errorf("voice delta sink got %q, want %q", got.String(), want)
	}

	// After clearing, a second turn must not feed the old sink.
	loop.SetVoiceDeltaSink(nil)
	got.Reset()
	if _, err := loop.RunOnce(context.Background(), "go", "conv-voice-delta"); err != nil {
		t.Fatalf("RunOnce (cleared): %v", err)
	}
	if got.Len() != 0 {
		t.Errorf("cleared sink still received deltas: %q", got.String())
	}
}
