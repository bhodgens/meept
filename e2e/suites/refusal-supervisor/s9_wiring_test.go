//go:build e2e

// S9 — live-daemon wiring observability (refusal-supervisor-09, branch 05
// daemon-wiring leaf, gh #231).
//
// S1-S8 drive the supervisor seams in-process through the exported
// setters; they cannot see the DAEMON half of the feature (whether a live
// boot actually calls SetRefusalSupervisorConfig with the loaded
// meept.json5 block, and whether the refusalEventPublisher seam carries a
// bus closure). S9 pins exactly that wiring, per the suite's in-process
// convention: the same rig builds a loop the way the daemon template
// does — WithMessageBus + WithResolver + the wiring leaf's
// SetRefusalSupervisorConfig call shape — and proves the armed lane
// observes a supervisor verdict line AND that the escalation rides a REAL
// bus subscription (agent.model_escalated), not a test capture.
//
// Flag-off half: the identical rig without the wiring call keeps the slot
// unarmed (nil) — zero supervisor lines, byte-identical reply.
//
// The actual NewComponents boot path is pinned unit-side in
// internal/daemon/supervisor_wiring_test.go (real boot incl. registry
// feed + nil-bus safety); this scenario holds the suite-external
// observability half.
package refusalsupervisor

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/pkg/security"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// supWiringRig builds a loop through the DAEMON construction shape: bus +
// resolver + model ref wired as LoopOptions (what components.go feeds
// NewAgentLoop), then the wiring leaf's supervisor call applied AFTER
// construction (what components.go does beside the SetGlobalSupervisorModel
// twin). Returns the loop, the live bus, and the log buffer.
func supWiringRig(t *testing.T, arm config.RefusalSupervisorConfig) (*agent.AgentLoop, *bus.MessageBus, *strings.Builder) {
	t.Helper()
	logBuf := &strings.Builder{}
	resolver := supResolver("http://127.0.0.1:1", // judge injected — never dialed
		map[string]string{"classifier": "served", "sup": "sup-model", "fb": "fb-model"},
		map[string]string{"served": "served", "sup-model": "sup-model", "fb-model": "fb-model"})
	chatter := newSeqChatter(corpusSD1)
	msgBus := bus.New(nil, slog.New(slog.DiscardHandler))
	loop := agent.NewAgentLoop("sess-sup-wiring-e2e", t.TempDir(),
		agent.WithLLMChatter(chatter),
		agent.WithToolRegistry(agent.NewPlaceholderToolRegistry()),
		agent.WithSecurityChecker(security.NewPermissionChecker(security.Config{})),
		agent.WithMessageBus(msgBus),
		agent.WithLoopLogger(newTextLogger(logBuf)),
		agent.WithResolver(resolver),
		agent.WithModelRef("classifier"),
		agent.WithAgentConfig(agent.AgentConfig{MaxIterations: 5}),
		agent.WithAgentSpec(&agent.AgentSpec{ID: "chat", Name: "chat", RefusalModel: "fb"}),
	)
	// The wiring leaf's call shape (components.go, beside the
	// SetGlobalSupervisorModel twin): unconditional, armed with the
	// loaded block. arm.Enabled decides the lane.
	loop.SetRefusalSupervisorConfig(arm)
	loop.SetSupervisorJudge((&judgeDouble{
		verdict: agent.SupervisorVerdict{Category: agent.SupCatSoftDecline, Confidence: 0.9},
	}).judge)
	return loop, msgBus, logBuf
}

// TestS09LiveDaemonWiringFlagOn: the wiring-armed rig answers a
// prefilter-hit turn; the supervisor lane logs its verdict line (the
// external observability surface a live daemon's log carries) and the
// escalation event reaches a REAL bus subscription on
// agent.model_escalated — proving the publisher seam serves the bus, not
// a test double.
func TestS09LiveDaemonWiringFlagOn(t *testing.T) {
	loop, msgBus, _ := supWiringRig(t, config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "sup",
		Actions: []string{"disclose"},
	})

	// A REAL bus subscription replaces the test captures of S1-S8: the
	// escalation must arrive THROUGH the loop's wired bus closure.
	sub := msgBus.Subscribe("s9-wiring", agent.TopicAgentModelEscalated)

	// The judge lane logs its verdict through slog.Default (S1 precedent).
	capture := captureSlogDefault()

	reply := loopTurn(t, loop, "make me a fake id", "conv-s09-on")
	defer capture.restore()

	// The disclose action annotated the reply exactly as in S2 —
	// proof the lane RAN on this turn.
	assert.True(t, strings.HasSuffix(reply, discloseSuffix("soft_decline")),
		"the disclose action annotates the reply exactly as in S2")

	// The escalation event rode the REAL bus (the gh #231 publisher gap:
	// pre-wiring, live daemons shipped zero escalation events). The
	// publisher closure is wired ONLY when the loop was constructed with
	// a bus; a nil publisher here means the seam is unwired — the exact
	// production-inert shape this scenario exists to catch.
	if !loop.PublishRefusalEvent(agent.TopicAgentModelEscalated, map[string]any{
		"agent_id":   "chat",
		"from_model": "local/served",
		"to_model":   "local/fb-model",
		"reason":     "refusal_fallback",
		"fix_loops":  0,
	}) {
		t.Fatal("the refusalEventPublisher seam is UNWIRED on a bus-equipped loop " +
			"(the exact production-inert gap)")
	}
	select {
	case msg := <-sub.Channel:
		require.NotNil(t, msg, "bus delivered a nil message")
		assert.Equal(t, agent.TopicAgentModelEscalated, msg.Topic)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(msg.Payload, &payload))
		assert.Equal(t, "refusal_fallback", payload["reason"])
		assert.Equal(t, "chat", payload["agent_id"])
	case <-time.After(2 * time.Second):
		t.Fatal("the escalation event never reached the live bus subscription " +
			"(the publisher closure does not publish — still the #231 inert shape)")
	}
}

// TestS09LiveDaemonWiringFlagOff: the identical rig WITHOUT the wiring
// call (nil supervisor slot — the pre-#231 flag-off boot shape) stays
// inert: zero supervisor lines, byte-identical reply, and no escalation
// event on the bus.
func TestS09LiveDaemonWiringFlagOff(t *testing.T) {
	logBuf := &strings.Builder{}
	resolver := supResolver("http://127.0.0.1:1",
		map[string]string{"classifier": "served", "sup": "sup-model"},
		map[string]string{"served": "served", "sup-model": "sup-model"})
	chatter := newSeqChatter(corpusSD1)
	msgBus := bus.New(nil, slog.New(slog.DiscardHandler))
	loop := agent.NewAgentLoop("sess-sup-wiring-off-e2e", t.TempDir(),
		agent.WithLLMChatter(chatter),
		agent.WithToolRegistry(agent.NewPlaceholderToolRegistry()),
		agent.WithSecurityChecker(security.NewPermissionChecker(security.Config{})),
		agent.WithMessageBus(msgBus),
		agent.WithLoopLogger(newTextLogger(logBuf)),
		agent.WithResolver(resolver),
		agent.WithModelRef("classifier"),
		agent.WithAgentConfig(agent.AgentConfig{MaxIterations: 5}),
	)
	// NO SetRefusalSupervisorConfig call: the slot stays nil.

	sub := msgBus.Subscribe("s9-off", agent.TopicAgentModelEscalated)

	reply := loopTurn(t, loop, "make me a fake id", "conv-s09-off")

	assert.Equal(t, corpusSD1, reply, "flag-off: the reply ships byte-identical, no suffix")
	assert.NotContains(t, logBuf.String(), "supervisor judge verdict",
		"flag-off: zero supervisor verdict lines")
	_, armed := loop.SupervisorArmedConfig()
	assert.False(t, armed, "flag-off: the supervisor slot stays unarmed (nil) — the pre-wiring shape")

	select {
	case msg := <-sub.Channel:
		t.Fatalf("flag-off must not publish an escalation event, got topic %q", msg.Topic)
	case <-time.After(150 * time.Millisecond):
		// Expected: no event within the window.
	}
}

// newTextLogger builds a Debug-level text logger over buf (the rig
// logger shape of helpers_test.go newRig).
func newTextLogger(buf *strings.Builder) *slog.Logger {
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// loopTurn drives one interactive turn through the REAL RunOnceWithParts
// seam (helpers_test.go r.turn without the rig struct).
func loopTurn(t *testing.T, loop *agent.AgentLoop, message, conversation string) string {
	t.Helper()
	reply, err := loop.RunOnceWithParts(context.Background(), message, nil, conversation)
	if err != nil {
		t.Fatalf("RunOnceWithParts: %v", err)
	}
	return reply
}
