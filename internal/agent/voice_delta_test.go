package agent

import (
	"context"
	"strings"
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
