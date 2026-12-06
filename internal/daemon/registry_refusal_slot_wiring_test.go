package daemon

import (
	"testing"
)

// registry_refusal_slot_wiring_test.go — the #229 close follow-up pins for
// the NewAgentRegistry GlobalRefusalModel feed (internal/daemon/
// components.go).
//
// Pins (non-vacuous):
//
//	(a) TestRegistryRefusalSlotFedOnBoot — a NewComponents boot with
//	    multiagent.enabled=true and models.json5 refusal_model set must
//	    stamp the configured slot onto the registry so registry-built
//	    specialist loops inherit it (RED before the
//	    RegistryConfig.GlobalRefusalModel literal: the registry held ""
//	    forever, only the daemon template's SetGlobalRefusalModel mirror
//	    carried the slot — the same silent split bughunt F5 closed for the
//	    template, mirrored here for specialists).
//	(b) TestRegistryRefusalSlotEmptyWhenFlagOff — an empty refusal_model
//	    slot feeds "" (fallback off); the loop-side precedence pin lives in
//	    internal/agent (TestLoopRefusalFallbackRef_GlobalSlotPrecedence).
func TestRegistryRefusalSlotFedOnBoot(t *testing.T) {
	cfg, _ := skillToolsTestConfig(t)
	cfg.MultiAgent.Enabled = true

	models := transcriptWiringModelsConfig()
	models.RefusalModel = "testprov/refusal-fallback"

	comps := newMemoryModelWiringComponents(t, cfg, models)
	if comps.AgentRegistry == nil {
		t.Fatal("AgentRegistry nil; multiagent wiring did not run")
	}
	if got := comps.AgentRegistry.GlobalRefusalModelSlot(); got != "testprov/refusal-fallback" {
		t.Fatalf("registry GlobalRefusalModel slot = %q, want %q "+
			"(RED before the RegistryConfig.GlobalRefusalModel feed: the registry "+
			"held an empty slot and every specialist's one-hop refusal fallback "+
			"stayed inert even with models.json5 refusal_model configured)",
			got, "testprov/refusal-fallback")
	}
}

func TestRegistryRefusalSlotEmptyWhenFlagOff(t *testing.T) {
	cfg, _ := skillToolsTestConfig(t)
	cfg.MultiAgent.Enabled = true

	// Empty refusal_model slot: the feed must be "" — fallback off. The
	// loop-side flag-off shape (empty refusalFallbackRef, no synthesized
	// ref, fallback-sorted-id behavior unchanged) is pinned in
	// TestLoopRefusalFallbackRef_GlobalSlotPrecedence/both_empty_feature_off.
	comps := newMemoryModelWiringComponents(t, cfg, transcriptWiringModelsConfig())
	if comps.AgentRegistry == nil {
		t.Fatal("AgentRegistry nil; multiagent wiring did not run")
	}
	if got := comps.AgentRegistry.GlobalRefusalModelSlot(); got != "" {
		t.Fatalf("registry GlobalRefusalModel slot = %q with an empty "+
			"refusal_model slot, want \"\" (flag-off must feed an empty slot; "+
			"the fallback feature stays off)", got)
	}
}
