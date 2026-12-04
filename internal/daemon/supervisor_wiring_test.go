// supervisor_wiring_test.go — gh #231 wiring pins (branch 05, the
// production-wiring leaf of the refusal-supervisor tree).
//
// Pins (non-vacuous, red-proofed):
//
//	(a) TestSupervisorWiringArmedOnTemplate  — a NewComponents boot with
//	    refusal_supervisor.enabled=true arms the daemon template loop's
//	    supervisor slot with the LOADED config block (RED when the
//	    SetRefusalSupervisorConfig wiring call is removed — proven in the
//	    commit report's red-run note).
//	(a-flag-off) TestSupervisorWiringDisabledShape — flag-off must never
//	    arm an ENABLED lane (byte-identical inertness contract).
//	(b) TestSupervisorWiringPublisherClosure — the refusalEventPublisher
//	    seam is wired to the daemon bus on every boot and the closure
//	    actually publishes agent.model_escalated (RED before the
//	    WithResolver bus closure landed: the seam existed only in tests).
//	(b-nil) TestSupervisorWiringNilBusSafe — an AgentLoop constructed
//	    WITHOUT a bus leaves the publisher seam unwired and the no-op
//	    invocation returns false cleanly, never a nil deref (the loop
//	    wiring's bus-nil contract; NewComponents itself requires a live
//	    bus — it subscribes during boot — so the loop-level shape is the
//	    assertable nil-bus surface).
package daemon

import (
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/pkg/models"
)

// supervisorWiringBootCfg builds the boot shape for the supervisor wiring
// pins: the same minimal config the other NewComponents boot pins use
// (DataDir under t.TempDir so sqlite paths never litter the package dir),
// with the refusal_supervisor block set to the caller's value.
func supervisorWiringBootCfg(t *testing.T, rs config.RefusalSupervisorConfig) *config.Config {
	t.Helper()
	tmp := t.TempDir()
	return &config.Config{
		Daemon: config.DaemonConfig{DataDir: tmp},
		Security: config.SecurityConfig{
			AllowedPaths: []string{tmp},
		},
		RefusalSupervisor: rs,
	}
}

// TestSupervisorWiringArmedOnTemplate (gh #231 pin a, flag-on shape): a
// NewComponents boot with refusal_supervisor.enabled=true must arm the
// template loop's supervisor slot with the LOADED config block — model,
// timeout, retry budget, actions and sanitize fields ride through
// verbatim. Without the daemon wiring the slot stayed nil (feature OFF)
// in every live daemon regardless of the flag (the gap this pin closes).
func TestSupervisorWiringArmedOnTemplate(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)

	loaded := config.RefusalSupervisorConfig{
		Enabled:        true,
		Model:          "local/sup-judge",
		TimeoutMs:      1234,
		RetryBudget:    2,
		Actions:        []string{"disclose", "one_hop"},
		SanitizeModel:  "local/sani",
		SanitizeTarget: "same",
	}

	comps, err := NewComponents(t.Context(), supervisorWiringBootCfg(t, loaded), msgBus, logger)
	if err != nil {
		t.Fatalf("NewComponents: %v", err)
	}
	t.Cleanup(func() { _ = comps.stopComponents(t.Context()) })

	if comps.AgentLoop == nil {
		t.Fatal("expected the daemon template loop on a supervisor-wiring boot")
	}

	cfg, armed := comps.AgentLoop.SupervisorArmedConfig()
	if !armed {
		t.Fatal("gh #231: the daemon template supervisor slot must be ARMED after wiring " +
			"(nil slot = the pre-#231 inert feature, exactly the regression this closes)")
	}
	if !cfg.Enabled {
		t.Fatal("the armed config must carry enabled=true (the loaded block, not a zero)")
	}
	if cfg.Model != loaded.Model || cfg.TimeoutMs != loaded.TimeoutMs ||
		cfg.RetryBudget != loaded.RetryBudget || cfg.SanitizeModel != loaded.SanitizeModel ||
		cfg.SanitizeTarget != loaded.SanitizeTarget {
		t.Fatalf("the armed config must be the LOADED block verbatim; got %+v want %+v", cfg, loaded)
	}
	if got := joinSupActions(cfg.ResolvedActions()); got != "disclose,one_hop" {
		t.Fatalf("ResolvedActions through the wiring = %q, want disclose,one_hop", got)
	}
}

// TestSupervisorWiringDisabledShape (gh #231 pin a, flag-off shape): with
// the flag OFF the template loop's supervisor slot must be in an exact
// flag-off shape — either never armed (nil slot, the historical OFF
// posture) or armed with a config whose Enabled is false and carrying no
// judge model. Both are behaviorally byte-identical (the lane's
// !cfg.Enabled guard fires first); this pin locks the contract so a
// wiring change that ACCIDENTALLY enables the lane fails here.
func TestSupervisorWiringDisabledShape(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)

	comps, err := NewComponents(t.Context(),
		supervisorWiringBootCfg(t, config.RefusalSupervisorConfig{}), msgBus, logger)
	if err != nil {
		t.Fatalf("NewComponents: %v", err)
	}
	t.Cleanup(func() { _ = comps.stopComponents(t.Context()) })

	cfg, armed := comps.AgentLoop.SupervisorArmedConfig()
	if armed && cfg.Enabled {
		t.Fatal("gh #231 flag-off violation: the supervisor lane must never be ENABLED " +
			"when refusal_supervisor.enabled is false (byte-identical inertness)")
	}
	if armed && cfg.Model != "" {
		t.Fatalf("a disabled armed slot must carry no judge model (got %q)", cfg.Model)
	}
}

// TestSupervisorWiringPublisherClosure (gh #231 pin b, wired half): the
// template loop's refusalEventPublisher seam must be wired to the daemon
// bus on every boot (previously ONLY tests set it — live daemons shipped
// zero escalation events), and the closure must actually publish
// agent.model_escalated onto the bus when invoked.
func TestSupervisorWiringPublisherClosure(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)

	comps, err := NewComponents(t.Context(),
		supervisorWiringBootCfg(t, config.RefusalSupervisorConfig{Enabled: true}), msgBus, logger)
	if err != nil {
		t.Fatalf("NewComponents: %v", err)
	}
	t.Cleanup(func() { _ = comps.stopComponents(t.Context()) })

	// Subscribe BEFORE publishing so the event is observed, not dropped.
	sub := msgBus.Subscribe("sup-wiring-pin", "agent.model_escalated")

	if !comps.AgentLoop.PublishRefusalEvent("agent.model_escalated", map[string]any{
		"agent_id":   "default",
		"from_model": "local/primary",
		"to_model":   "local/fallback",
		"reason":     "refusal_fallback",
		"fix_loops":  0,
	}) {
		t.Fatal("gh #231: the refusalEventPublisher seam is UNWIRED on a live boot " +
			"(exactly the production-inert gap; no escalation event can ever ship)")
	}

	got, ok := <-sub.Channel
	if !ok || got == nil {
		t.Fatal("the wired publisher closure did NOT publish onto the daemon bus " +
			"(the seam exists but is a no-op — still the #231 inert shape)")
	}
	if got.Topic != "agent.model_escalated" {
		t.Fatalf("topic = %q, want agent.model_escalated", got.Topic)
	}
	if got.Type != models.MessageTypeEvent {
		t.Fatalf("message type = %q, want event", got.Type)
	}
	var payload map[string]any
	if err := json.Unmarshal(got.Payload, &payload); err != nil {
		t.Fatalf("payload unmarshal: %v", err)
	}
	if payload["reason"] != "refusal_fallback" || payload["to_model"] != "local/fallback" {
		t.Fatalf("payload keys lost in transit: %+v", payload)
	}
}

// TestSupervisorWiringNilBusSafe (gh #231 pin b, nil-bus half): a loop
// constructed WITHOUT a message bus must carry no publisher and the
// no-op invocation must return false cleanly — never a nil deref on the
// first refusal. This is the hazard class the daemon AGENTS.md typed-nil
// rule names. (NewComponents itself requires a live bus — it subscribes
// to boot topics unconditionally — so the loop-level construction is the
// assertable nil-bus surface; the daemon boot path guards nil upstream.)
func TestSupervisorWiringNilBusSafe(t *testing.T) {
	loop := agent.NewAgentLoop("sup-nil-bus-pin", t.TempDir())
	if loop == nil {
		t.Fatal("loop construction failed")
	}
	if loop.PublishRefusalEvent("agent.model_escalated", map[string]any{"agent_id": "x"}) {
		t.Fatal("a bus-less loop must NOT report a wired publisher seam " +
			"(a non-nil seam over a nil bus is exactly the typed-nil panic class)")
	}
}

// joinSupActions joins a resolved action list (test-local helper so the
// pin does not reach for fmt/strings shapes elsewhere in the package).
func joinSupActions(actions []string) string {
	out := ""
	for i, a := range actions {
		if i > 0 {
			out += ","
		}
		out += a
	}
	return out
}
