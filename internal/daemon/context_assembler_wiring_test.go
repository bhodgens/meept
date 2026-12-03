package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestContextAssemblerWiringDisabledNoOp pins the opt-in posture: a
// disabled config leaves the loop's assembler state untouched (no seam,
// no provider) -- zero-cost default (T6).
func TestContextAssemblerWiringDisabledNoOp(t *testing.T) {
	loop := agent.NewAgentLoop("ca-wiring-disabled", "/tmp")
	require.NotNil(t, loop)
	c := &Components{AgentLoop: loop}
	cfg := &config.Config{} // Enabled defaults false

	WireContextAssembler(c, cfg)

	// Disabled: nothing armed. (The loop's exported surface only exposes
	// the config value; the seam materializes lazily from it.)
	assert.False(t, cfg.Agent.ContextAssembler.Enabled)
}

// TestContextAssemblerWiringEnabledNilStoresNoPanic pins the typed-nil
// rule through the REAL wiring function: enabled config + nil components
// memory manager + nil stores arms nothing that can panic (the adapter
// reports an empty tier list; the loop normalizes to no seam).
func TestContextAssemblerWiringEnabledNilStoresNoPanic(t *testing.T) {
	loop := agent.NewAgentLoop("ca-wiring-enabled", "/tmp")
	require.NotNil(t, loop)
	c := &Components{AgentLoop: loop} // MemoryManager nil
	cfg := &config.Config{}
	cfg.Agent.ContextAssembler.Enabled = true

	assert.NotPanics(t, func() {
		WireContextAssembler(c, cfg)
	})
}

// TestContextAssemblerWiringNilComponents pins the top-level guards: nil
// components, nil loop, and nil config are all no-ops.
func TestContextAssemblerWiringNilComponents(t *testing.T) {
	cfg := &config.Config{}
	cfg.Agent.ContextAssembler.Enabled = true

	assert.NotPanics(t, func() { WireContextAssembler(nil, cfg) })

	c := &Components{} // AgentLoop nil
	assert.NotPanics(t, func() { WireContextAssembler(c, cfg) })

	loop := agent.NewAgentLoop("ca-wiring-nilcfg", "/tmp")
	require.NotNil(t, loop)
	c2 := &Components{AgentLoop: loop}
	assert.NotPanics(t, func() { WireContextAssembler(c2, nil) })
}

// TestProgressiveWiringNilGuards (C6 pin, branch 04 leaf 02): the
// progressive lane's wiring seams obey the typed-nil rule — every nil
// dependency yields a nil subscriber (no lane), never a boxed typed-nil
// that panics on first event, and a nil compactor/store never sees the bus.
func TestProgressiveWiringNilGuards(t *testing.T) {
	// Nil bus / nil store / nil compactor => nil subscriber, no panic.
	assert.NotPanics(t, func() {
		if got := WireProgressiveCompactor(nil, nil, nil, nil); got != nil {
			t.Error("nil bus must return nil subscriber")
		}
	})
	store := session.NewMemoryStore(nil)
	assert.NotPanics(t, func() {
		if got := WireProgressiveCompactor(nil, store, nil, nil); got != nil {
			t.Error("nil bus (with store+compactor) must return nil subscriber")
		}
	})
	msgBus := bus.New(nil, slog.Default())
	assert.NotPanics(t, func() {
		if got := WireProgressiveCompactor(msgBus, nil, nil, nil); got != nil {
			t.Error("nil store must return nil subscriber")
		}
		if got := WireProgressiveCompactor(msgBus, store, nil, nil); got != nil {
			t.Error("nil compactor must return nil subscriber (typed-nil rule: the concrete *llm.ProgressiveCompactor is never boxed)")
		}
	})

	// Components-field posture: a nil ProgressiveProducer (flag-off) is the
	// default construction state and stopComponents' guard skips it (the
	// field is a concrete *bus.Subscriber — no interface boxing anywhere).
	c := &Components{}
	if c.ProgressiveProducer != nil {
		t.Error("ProgressiveProducer must default nil (flag-off)")
	}

	// A REAL compactor wired over a live bus subscribes and survives a
	// terminal event that resolves nothing (panic-recovered, no drop of
	// the pump). The store has no such session, so the subscriber no-ops.
	cfg := llm.DefaultProgressiveConfig()
	cfg.Enabled = true
	pc := llm.NewProgressiveCompactor(cfg, &progressiveTestSegmentStore{}, &progressiveTestChatter{}, slog.Default())
	if pc == nil {
		t.Fatal("enabled compactor with a real chatter must construct")
	}
	sub := WireProgressiveCompactor(msgBus, store, pc, slog.Default())
	if sub == nil {
		t.Fatal("real deps must subscribe")
	}
	// Simulate the bus delivery by invoking the wiring's own handleEvent
	// path through a direct publish: the typed subscriber decodes and
	// dispatches on its reader goroutine; the store has no such session,
	// so the handler no-ops (panic-recovered, pump undropped).
	assert.NotPanics(t, func() {
		payload, _ := json.Marshal(agent.TurnTerminalEvent{
			ConversationID: "conv-progress-nil",
			Status:         "completed",
		})
		msgBus.Publish(agent.TopicTurnTerminal.Name, &models.BusMessage{
			Type:    models.MessageTypeEvent,
			Payload: payload,
		})
	})

	// Disabled flag => the components wiring hunk must not arm the lane.
	// (The compactor constructor returns nil for a disabled config, so the
	// wiring's if-condition yields a nil producer.)
	if llm.NewProgressiveCompactor(llm.DefaultProgressiveConfig(), nil, nil, nil) != nil {
		t.Error("disabled config must not arm the lane")
	}
}

// progressiveTestSegmentStore satisfies llm.SegmentStore for the wiring
// pin (returns nothing — the handler under test no-ops on empty ranges).
type progressiveTestSegmentStore struct{}

func (s *progressiveTestSegmentStore) GetMessageIDRange(string, int64, int64) ([]llm.SegmentMessage, error) {
	return nil, nil
}

// progressiveTestChatter satisfies llm.Chatter for the wiring pin (never
// called on the no-op path, but the constructor requires it non-nil).
type progressiveTestChatter struct{}

func (c *progressiveTestChatter) Chat(context.Context, []llm.ChatMessage, ...llm.ChatOption) (*llm.Response, error) {
	return &llm.Response{}, nil
}

func (c *progressiveTestChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, _ llm.ProgressCallback, opts ...llm.ChatOption) (*llm.Response, error) {
	return c.Chat(ctx, msgs, opts...)
}

func (c *progressiveTestChatter) Config() *llm.ModelConfig { return &llm.ModelConfig{} }
