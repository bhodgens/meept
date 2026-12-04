package agent

// refusal_publisher_arming_test.go — bughunt B-02 pin (fix4, loop
// clone/publisher seam): the refusal escalation event publisher
// (refusalEventPublisher) must end up ARMED on every loop-construction
// path that wires a bus, regardless of option order. The historical
// defect: arming lived inside the WithResolver option body and required
// l.bus != nil AT OPTION-APPLY TIME, but ConfigSnapshot (and registry
// createLoop) order WithResolver BEFORE WithMessageBus — so clones and
// registry specialists applied the arm guard while the bus was still nil
// and shipped no agent.model_escalated event on any refusal escalation
// (the gh #231 shape reintroduced). The fix moved arming to
// NewAgentLoop's post-option phase (armRefusalEventPublisher); these
// pins hold the seam shut.
//
// Red-proof: reverting the arming move (restoring the WithResolver-body
// arm + deleting the post-option call) makes BOTH B-02 pins fail — the
// clone pin reproduces the production option order (Resolver before
// Bus) verbatim, and the registry pin rides the real createLoop order.

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// publishCountingBus is a real bus with a counting subscriber installed
// on the EXACT refusal-escalation topic (not the agent.* wildcard — the
// registry construction path legitimately publishes other agent.* events,
// e.g. agent.queue.persisted, which would pollute the count), so the
// armed closure's Publish lands somewhere observable.
type publishCountingBus struct {
	*bus.MessageBus
	mu    sync.Mutex
	count int
}

func newPublishCountingBus(t *testing.T) *publishCountingBus {
	t.Helper()
	b := &publishCountingBus{MessageBus: bus.New(nil, slogDiscardLogger())}
	sub := b.Subscribe("refusal-arm-pin", "agent.model_escalated")
	go func() {
		for range sub.Channel {
			b.mu.Lock()
			b.count++
			b.mu.Unlock()
		}
	}()
	t.Cleanup(func() { b.Unsubscribe(sub) })
	return b
}

func (b *publishCountingBus) total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.count
}

// awaitTotal waits (bounded) for the drain goroutine to observe n
// messages — Publish is a non-blocking channel send, so the count lags
// the publish by a scheduler tick.
func (b *publishCountingBus) awaitTotal(t *testing.T, n int) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for b.total() < n && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	return b.total()
}

// TestRefusalEventPublisherArmedOnClone (B-02 pin, clone half): a
// ConfigSnapshot clone constructed with a bus — in the SNAPSHOT'S OWN
// ORDER (WithResolver before WithMessageBus, the production shape from
// loop.go) — must end with the publisher armed: PublishRefusalEvent
// reports wired and the closure actually publishes through the bus.
func TestRefusalEventPublisherArmedOnClone(t *testing.T) {
	busRef := newPublishCountingBus(t)

	template := NewAgentLoop("refpub-template", t.TempDir(),
		WithLoopLogger(slogDiscardLogger()),
		WithAgentID("default"),
		// A non-nil resolver so the snapshot's WithResolver option is
		// identifiable in the probe loop below (a nil resolver would
		// leave probe.resolver nil on apply and the order assertion
		// could not find it).
		WithResolver(llm.NewResolver(&llm.ProvidersConfig{}, nil)),
		WithMessageBus(busRef.MessageBus),
	)
	require.NotNil(t, template)
	require.True(t, template.PublishRefusalEvent("agent.model_escalated", map[string]any{"probe": 1}),
		"the template itself must arm the publisher when a bus exists")
	require.Equal(t, 1, busRef.awaitTotal(t, 1), "the template's publish must reach the bus")

	// The production clone shape: ConfigSnapshot applies WithResolver
	// (near the top of the slice) BEFORE WithMessageBus (the Tools +
	// security block) — assert that order explicitly so the pin cannot
	// rot into a bus-first shape that never reproduced the defect.
	snapshot := template.ConfigSnapshot()
	resolverIdx, busIdx := -1, -1
	for i, opt := range snapshot {
		probe := &AgentLoop{}
		opt(probe)
		if probe.resolver != nil && resolverIdx == -1 {
			resolverIdx = i
		}
		if probe.bus != nil && busIdx == -1 {
			busIdx = i
		}
	}
	require.NotEqual(t, -1, resolverIdx, "snapshot must carry the resolver option")
	require.NotEqual(t, -1, busIdx, "snapshot must carry the bus option")
	require.Less(t, resolverIdx, busIdx,
		"pin validity: ConfigSnapshot must order WithResolver BEFORE WithMessageBus "+
			"(the exact order that deaded the WithResolver-body arming; if this "+
			"reorders bus-first, rewrite this pin against the new order)")

	clone := NewAgentLoop("refpub-clone", t.TempDir(), snapshot...)
	require.NotNil(t, clone)
	require.True(t, clone.PublishRefusalEvent("agent.model_escalated", map[string]any{"clone": 2}),
		"BUGHUNT B-02: a ConfigSnapshot clone with a bus must end with the "+
			"refusal event publisher ARMED — pre-fix, WithResolver ran while "+
			"the bus was still nil and the arm guard never fired, so every "+
			"chat/voice/dispatch clone shipped no escalation event")
	assert.Equal(t, 2, busRef.awaitTotal(t, 2), "the clone's publish must reach the same bus")
}

// TestRefusalEventPublisherArmedOnRegistryLoop (B-02 pin, registry
// half): a registry-built loop (real createLoop path) with a bus wired
// must end with the publisher armed. Pre-fix, createLoop appended
// WithResolver before WithMessageBus and NO arming site existed outside
// WithResolver, so specialists were silent.
func TestRefusalEventPublisherArmedOnRegistryLoop(t *testing.T) {
	busRef := newPublishCountingBus(t)

	r := NewAgentRegistry(RegistryConfig{
		Resolver:   llm.NewResolver(&llm.ProvidersConfig{}, nil),
		MessageBus: busRef.MessageBus,
	})
	require.NotNil(t, r)
	spec := &AgentSpec{ID: "refpub-specialist", Name: "refpub", Role: RoleExecutor, Enabled: true}
	r.RegisterSpec(spec)

	loop := r.createLoop(spec)
	require.NotNil(t, loop, "registry must build the loop")
	require.True(t, loop.PublishRefusalEvent("agent.model_escalated", map[string]any{"specialist": 3}),
		"BUGHUNT B-02: a registry-built loop with a bus must end with the "+
			"refusal event publisher ARMED — pre-fix the registry never armed "+
			"the seam at all (WithResolver-first order deaded the guard)")
	assert.Equal(t, 1, busRef.awaitTotal(t, 1), "the specialist's publish must reach the bus")
}

// TestRefusalEventPublisherExplicitSetterWins (precedence pin): an
// explicit test/daemon setter (the only pre-#231 arming shape) must
// OUTRANK the post-option auto-arm — only-arm-when-nil keeps the
// setter's closure authoritative.
func TestRefusalEventPublisherExplicitSetterWins(t *testing.T) {
	busRef := newPublishCountingBus(t)

	explicit := func(topic string, payload map[string]any) {}
	loop := NewAgentLoop("refpub-explicit", t.TempDir(),
		WithLoopLogger(slogDiscardLogger()),
		WithMessageBus(busRef.MessageBus),
	)
	require.NotNil(t, loop)
	loop.mu.Lock()
	loop.refusalEventPublisher = explicit
	loop.mu.Unlock()

	loop.armRefusalEventPublisher() // idempotent re-arm attempt

	loop.mu.RLock()
	got := loop.refusalEventPublisher
	loop.mu.RUnlock()
	require.NotNil(t, got)
	assert.Equal(t, reflect.ValueOf(explicit).Pointer(), reflect.ValueOf(got).Pointer(),
		"the explicit setter's closure must survive — auto-arm is only-when-nil")
}

// TestRefusalEventPublisherNilBusStaysNil (nil-safety pin): no bus =
// nil publisher = PublishRefusalEvent false, no panic (handleRefusal
// skips; the historical bus-less boot shape stays byte-identical).
func TestRefusalEventPublisherNilBusStaysNil(t *testing.T) {
	loop := NewAgentLoop("refpub-nobus", t.TempDir(),
		WithLoopLogger(slogDiscardLogger()),
	)
	require.NotNil(t, loop)
	assert.False(t, loop.PublishRefusalEvent("agent.model_escalated", map[string]any{}),
		"a bus-less loop keeps the publisher nil (no publish, no panic)")
}

// TestRefusalEventPublisherClosurePublishesBusMessage (closure shape
// pin, mirrors the daemon wiring pin): the armed closure builds a real
// bus event message carrying the loop's agentID as source and delivers
// it to the published topic.
func TestRefusalEventPublisherClosurePublishesBusMessage(t *testing.T) {
	b := bus.New(nil, slogDiscardLogger())
	sub := b.Subscribe("refpub-shape", "agent.model_escalated")
	defer b.Unsubscribe(sub)

	template := NewAgentLoop("refpub-shape-template", t.TempDir(),
		WithLoopLogger(slogDiscardLogger()),
		WithAgentID("shape-agent"),
		WithMessageBus(b),
	)
	require.NotNil(t, template)
	require.True(t, template.PublishRefusalEvent("agent.model_escalated",
		map[string]any{"reason": "shape-probe"}))

	select {
	case msg := <-sub.Channel:
		require.NotNil(t, msg, "the armed closure must publish a BusMessage")
		assert.Equal(t, models.MessageTypeEvent, msg.Type)
		assert.Equal(t, "shape-agent", msg.Source, "the closure stamps the loop's agentID as source")
		require.NotNil(t, msg.Payload, "the payload map must ride the message")
		assert.Contains(t, string(msg.Payload), "shape-probe")
	case <-time.After(5 * time.Second):
		t.Fatal("the armed closure's publish never reached the subscriber")
	}
}
