package agent

// supervisor_wiring_clone_test.go — gh #231 pin (a) supplement, clone
// seam: the armed refusal_supervisor config must propagate through
// ConfigSnapshot to per-session clones (mirrors the bughunt F5 clone pin
// TestAgentLoop_GlobalRefusalModelSurvivesClone), and the registry feed
// must stamp the block onto registry-built loops (the GlobalSupervisorModel
// mirror site). Both halves went RED before the daemon wiring landed: the
// clone closure and RegistryConfig.RefusalSupervisor did not exist.

import (
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSupervisorConfigSurvivesClone (gh #231 pin a, clone half): a
// template with the supervisor lane armed (real wiring shape — armed via
// the exported setter, exactly what components.go calls) produces clones
// that inherit the SAME enabled config. A template that was never armed
// produces clones whose slot stays unarmed (nil) — the flag-off clone
// shape.
func TestSupervisorConfigSurvivesClone(t *testing.T) {
	loaded := config.RefusalSupervisorConfig{
		Enabled:   true,
		Model:     "local/sup-judge",
		TimeoutMs: 900,
		Actions:   []string{"disclose", "one_hop"},
	}

	template := NewAgentLoop("sup231-template", t.TempDir())
	template.SetRefusalSupervisorConfig(loaded)

	clone := NewAgentLoop("sup231-clone", t.TempDir(), template.ConfigSnapshot()...)
	cfg, armed := clone.SupervisorArmedConfig()
	require.True(t, armed, "gh #231: a clone of an armed template must inherit the supervisor slot "+
		"(nil slot = the clone silently ran the feature OFF — the wiring gap)")
	assert.Equal(t, loaded, cfg, "the clone inherits the LOADED config block verbatim")

	// Unarmed template: the clone slot stays unarmed (historical OFF shape).
	bare := NewAgentLoop("sup231-bare-template", t.TempDir())
	bareClone := NewAgentLoop("sup231-bare-clone", t.TempDir(), bare.ConfigSnapshot()...)
	_, armed = bareClone.SupervisorArmedConfig()
	assert.False(t, armed, "a clone of a never-armed template stays feature-off (nil slot)")
}

// TestRegistryFeedsSupervisorConfig (gh #231 pin a, registry half): a
// registry constructed with RegistryConfig.RefusalSupervisor set stamps
// the block onto loops it builds; a zero-value registry stamps the
// disabled zero (flag-off byte-identical posture). The loop-level
// assertion rides the real createLoop path via GetOrCreate (no daemon).
func TestRegistryFeedsSupervisorConfig(t *testing.T) {
	loaded := config.RefusalSupervisorConfig{
		Enabled: true,
		Model:   "local/sup-judge",
		Actions: []string{"disclose"},
	}

	// A minimal spec the registry can build a loop from.
	r := NewAgentRegistry(RegistryConfig{
		LLMClient:         nil, // chatter-free: the loop is built, never dialed
		RefusalSupervisor: loaded,
	})
	r.RegisterSpec(&AgentSpec{ID: "sup231-agent", Name: "sup231", Role: RoleExecutor, Enabled: true})

	loop := r.createLoop(&AgentSpec{ID: "sup231-agent", Name: "sup231", Role: RoleExecutor, Enabled: true})
	require.NotNil(t, loop, "registry must build the loop")

	cfg, armed := loop.SupervisorArmedConfig()
	require.True(t, armed, "gh #231: registry-built loops must inherit the armed supervisor block "+
		"(pre-wiring, specialists silently ran the feature OFF while the template had it armed)")
	assert.Equal(t, loaded, cfg, "the registry feeds the LOADED config block verbatim")

	// Zero-value registry: armed slot with the disabled zero (never Enabled).
	rOff := NewAgentRegistry(RegistryConfig{Resolver: testOffResolver(t)})
	loopOff := rOff.createLoop(&AgentSpec{ID: "sup231-agent", Name: "sup231", Role: RoleExecutor, Enabled: true})
	require.NotNil(t, loopOff)
	cfgOff, armedOff := loopOff.SupervisorArmedConfig()
	if armedOff && cfgOff.Enabled {
		t.Fatal("a zero-value registry must never arm an ENABLED supervisor lane (flag-off inertness)")
	}
}

// testOffResolver builds a resolver for the flag-off registry (loop
// construction requires a non-nil resolver for spec-model resolution on
// this path).
func testOffResolver(t *testing.T) *llm.Resolver {
	t.Helper()
	return llm.NewResolver(&llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{
			"local": {API: "openai", Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"}, Models: map[string]llm.ModelDef{
				"m": {Name: "m"},
			}},
		},
	}, nil)
}
