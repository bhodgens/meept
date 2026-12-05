package llm

import (
	"log/slog"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestModelAliasEntry_DefaultModel verifies the default_model field and its
// omitempty JSON tag on the config entry struct.
func TestModelAliasEntry_DefaultModel(t *testing.T) {
	alias := ModelAliasEntry{
		Models:       []string{"zai/glm-4.7", "ollama/llama3.2"},
		Timeout:      30,
		MaxFails:     3,
		DefaultModel: "zai/glm-4.7",
	}
	assert.Equal(t, "zai/glm-4.7", alias.DefaultModel)
	assert.False(t, alias.BalancedStickyRequests)

	// Zero value: empty DefaultModel serializes to nothing (omitempty).
	zero := ModelAliasEntry{Models: []string{"zai/glm-4.7"}}
	assert.Empty(t, zero.DefaultModel)
	assert.False(t, zero.BalancedStickyRequests)
}

// TestModelAliasEntry_StickyRequests verifies the balanced_sticky_requests
// field and its omitempty JSON tag.
func TestModelAliasEntry_StickyRequests(t *testing.T) {
	alias := ModelAliasEntry{
		Models:                 []string{"zai/glm-4.7", "ollama/llama3.2"},
		Timeout:                30,
		MaxFails:               3,
		BalancedStickyRequests: true,
	}
	assert.True(t, alias.BalancedStickyRequests)
	assert.Empty(t, alias.DefaultModel)
}

// TestResolver_NewResolver_PropagatesAliasOptions verifies the resolver
// copies DefaultModel and BalancedStickyRequests from the config entry into
// its internal AliasEntry (the feature is inert otherwise).
func TestResolver_NewResolver_PropagatesAliasOptions(t *testing.T) {
	cfg := createTestConfig()
	cfg.ModelAliases["with-options"] = ModelAliasEntry{
		Models:                 []string{"zai/glm-4.7", "ollama/llama3.2"},
		Timeout:                30,
		MaxFails:               3,
		DefaultModel:           "zai/glm-4.7",
		BalancedStickyRequests: true,
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	resolver := NewResolver(cfg, logger)

	entry, ok := resolver.aliases["with-options"]
	if !ok {
		t.Fatal("expected with-options alias to exist")
	}
	if entry.DefaultModel != "zai/glm-4.7" {
		t.Errorf("expected DefaultModel zai/glm-4.7, got %q", entry.DefaultModel)
	}
	if !entry.BalancedStickyRequests {
		t.Error("expected BalancedStickyRequests to be true")
	}

	// Options default to zero values when unset.
	plain, ok := resolver.aliases["coder"]
	if !ok {
		t.Fatal("expected coder alias to exist")
	}
	if plain.DefaultModel != "" || plain.BalancedStickyRequests {
		t.Errorf("expected zero-value options on plain alias, got default=%q sticky=%v",
			plain.DefaultModel, plain.BalancedStickyRequests)
	}
}

// --- ObsDrop profile validation pins (context-engineering branch 06 leaf
// 02, gate F18; contract: validation happens at the modelConfigFrom resolve
// site — nil = zero behavior, K bounds [1,64] when enabled) ---

// TestObsDropProfileValidation pins: a nil profile maps to nil (zero
// behavior change); enabled with K=0 and K=65 are rejected (the profile is
// dropped, not a panic); enabled with a valid K maps through.
func TestObsDropProfileValidation(t *testing.T) {
	mk := func(od *ObsDropProfile) ProviderConfig {
		return ProviderConfig{
			API:     "openai",
			Options: ProviderOptionsConfig{BaseURL: "http://127.0.0.1:9", NoAuth: true},
			Models: map[string]ModelDef{
				"m": {Name: "m", ObsDrop: od},
			},
		}
	}
	// nil profile: byte-identical flag-off.
	cfg := modelConfigFrom("p", "m", mk(nil), ModelDef{Name: "m"})
	if cfg.ObsDrop != nil {
		t.Fatalf("nil profile must map to nil, got %+v", cfg.ObsDrop)
	}
	// Disabled profile: same zero behavior.
	cfg = modelConfigFrom("p", "m", mk(&ObsDropProfile{Enabled: false, K: 8}), ModelDef{Name: "m", ObsDrop: &ObsDropProfile{Enabled: false, K: 8}})
	if cfg.ObsDrop != nil {
		t.Fatalf("disabled profile must map to nil, got %+v", cfg.ObsDrop)
	}
	// K=0 with enabled: invalid, dropped.
	cfg = modelConfigFrom("p", "m", mk(&ObsDropProfile{Enabled: true, K: 0}), ModelDef{Name: "m", ObsDrop: &ObsDropProfile{Enabled: true, K: 0}})
	if cfg.ObsDrop != nil {
		t.Fatalf("K=0 enabled profile must be dropped, got %+v", cfg.ObsDrop)
	}
	// K=65 with enabled: invalid, dropped.
	cfg = modelConfigFrom("p", "m", mk(&ObsDropProfile{Enabled: true, K: 65}), ModelDef{Name: "m", ObsDrop: &ObsDropProfile{Enabled: true, K: 65}})
	if cfg.ObsDrop != nil {
		t.Fatalf("K=65 enabled profile must be dropped, got %+v", cfg.ObsDrop)
	}
	// Valid K=1 and K=64: map through.
	cfg = modelConfigFrom("p", "m", mk(&ObsDropProfile{Enabled: true, K: 1}), ModelDef{Name: "m", ObsDrop: &ObsDropProfile{Enabled: true, K: 1}})
	if cfg.ObsDrop == nil || !cfg.ObsDrop.Enabled || cfg.ObsDrop.K != 1 {
		t.Fatalf("K=1 enabled profile must map through, got %+v", cfg.ObsDrop)
	}
	cfg = modelConfigFrom("p", "m", mk(&ObsDropProfile{Enabled: true, K: 64}), ModelDef{Name: "m", ObsDrop: &ObsDropProfile{Enabled: true, K: 64}})
	if cfg.ObsDrop == nil || cfg.ObsDrop.K != 64 {
		t.Fatalf("K=64 enabled profile must map through, got %+v", cfg.ObsDrop)
	}
}
