package daemon

// Issue #308: the leaf-02 goal resolver never reached a ProviderManager
// primary chatter of the Anthropic/Codex classes — the call site
// type-asserted entry.Chatter to *llm.Client only, while createChatterFor
// constructs NewAnthropicClient/NewCodexClient for those providers. This
// pin drives the REAL wiring helper (attachChatterGoalResolver, the
// function the boot path calls for the primary slot) with fake twin
// chatters implementing the same embedded seam, mirroring the
// memory_capture_typednil_test.go convention: pin the wiring seam through
// the real function, not a hand-built struct.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// fakeTwinChatter is a minimal Chatter whose SetGoalResolver behavior
// mirrors the real goalResolverSeam: attach-only (atomic store, nil fn
// ignored), resolve "" when unset.
type fakeTwinChatter struct {
	seam atomic.Pointer[func(taskID string) string]
}

func (f *fakeTwinChatter) SetGoalResolver(fn func(taskID string) string) {
	if fn == nil {
		return
	}
	f.seam.Store(&fn)
}

func (f *fakeTwinChatter) resolveGoalID(taskID string) string {
	rp := f.seam.Load()
	if rp == nil {
		return ""
	}
	return (*rp)(taskID)
}

func (f *fakeTwinChatter) Chat(_ context.Context, _ []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	return nil, nil
}

func (f *fakeTwinChatter) ChatWithProgress(_ context.Context, _ []llm.ChatMessage, _ llm.ProgressCallback, _ ...llm.ChatOption) (*llm.Response, error) {
	return nil, nil
}

func (f *fakeTwinChatter) Config() *llm.ModelConfig { return nil }

var _ llm.GoalResolverSetter = (*fakeTwinChatter)(nil)

// goalResolverFaker builds a Components carrying the same closure shape the
// boot wiring installs (components_boot_wiring.go: task store lookup
// returning the goal id).
func goalResolverFaker() *Components {
	return &Components{
		llmGoalResolver: func(taskID string) string {
			if taskID == "task-7" {
				return "goal-42"
			}
			return ""
		},
	}
}

// TestAttachChatterGoalResolver_TwinChatters proves the resolver reaches a
// twin (non-*llm.Client) chatter through the real wiring helper used for
// the ProviderManager primary slot.
func TestAttachChatterGoalResolver_TwinChatters(t *testing.T) {
	c := goalResolverFaker()

	primary := &fakeTwinChatter{}
	c.attachChatterGoalResolver(primary)
	if got := primary.resolveGoalID("task-7"); got != "goal-42" {
		t.Fatalf("primary twin: resolveGoalID(task-7) = %q, want goal-42 (resolver never reached the twin chatter)", got)
	}

	// An unknown chatter class without the seam must be a no-op, not a
	// panic (AttachGoalResolver's capability check).
	c.attachChatterGoalResolver(&struct{ fakeTwinChatter }{})
}

// TestAttachChatterGoalResolver_NilGuards pins the attach-only nil-safety
// contract: nil components, unwired resolver, and nil chatter each leave
// everything byte-identical (no panic, no state change).
func TestAttachChatterGoalResolver_NilGuards(t *testing.T) {
	primary := &fakeTwinChatter{}

	var nilComp *Components
	nilComp.attachChatterGoalResolver(primary) // must not panic
	if got := primary.resolveGoalID("task-7"); got != "" {
		t.Fatalf("nil components: resolveGoalID = %q, want \"\"", got)
	}

	unwired := &Components{}
	unwired.attachChatterGoalResolver(primary)
	if got := primary.resolveGoalID("task-7"); got != "" {
		t.Fatalf("unwired resolver: resolveGoalID = %q, want \"\"", got)
	}

	c := goalResolverFaker()
	c.attachChatterGoalResolver(nil) // must not panic
	if c.llmGoalResolver == nil {
		t.Fatal("resolver closure must survive a nil-chatter attach")
	}
}

// TestAttachChatterGoalResolver_ProviderManagerPrimarySlot proves the
// reachability precondition end-to-end through the REAL ProviderManager
// construction path: a Codex-provider config produces a twin
// (non-*llm.Client) primary chatter, and that chatter satisfies
// GoalResolverSetter — exactly the shape the boot wiring now serves.
func TestAttachChatterGoalResolver_ProviderManagerPrimarySlot(t *testing.T) {
	pm := llm.NewProviderManager(llm.ProviderManagerConfig{
		Providers: []*llm.ModelConfig{
			{
				ProviderID: "openai-codex",
				ModelID:    "gpt-5-codex",
				BaseURL:    "http://127.0.0.1:1",
				APIKey:     "test",
			},
		},
	})
	defer pm.Stop()

	entry := pm.GetPrimaryProvider()
	if entry == nil {
		t.Fatal("no primary provider entry")
	}
	if _, isClient := entry.Chatter.(*llm.Client); isClient {
		t.Fatal("precondition: an openai-codex provider must construct a twin chatter, got *llm.Client")
	}

	c := goalResolverFaker()
	c.attachChatterGoalResolver(entry.Chatter)

	setter, ok := entry.Chatter.(llm.GoalResolverSetter)
	if !ok {
		t.Fatalf("primary chatter %T does not implement GoalResolverSetter", entry.Chatter)
	}
	_ = setter
}
