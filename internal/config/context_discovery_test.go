package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultConfig_ContextDiscovery verifies the defaults for the
// [llm.context_discovery] section (llm-resilience-forest tree 05 leaf 01;
// flipped default-on by issue #604, 2027-01-01): discovery ships enabled
// with allow_context_override true so detected metadata works out of the
// box (beating bundled/built-in defaults while explicit models.json5
// values always win), and the interval default is populated.
func TestDefaultConfig_ContextDiscovery(t *testing.T) {
	c := DefaultConfig()
	if !c.LLM.ContextDiscovery.Enabled {
		t.Fatal("context_discovery default must be enabled since issue #604 (detected metadata works out of the box)")
	}
	if c.LLM.ContextDiscovery.Interval != DefaultContextDiscoveryInterval {
		t.Fatalf("interval default: got %v, want %v", c.LLM.ContextDiscovery.Interval, DefaultContextDiscoveryInterval)
	}
	if !c.LLM.ContextDiscovery.AllowContextOverride {
		t.Fatal("allow_context_override default must be true since issue #604 (discovered beats built-in defaults; explicit always wins)")
	}
}

// TestLoadJSON5Config_ContextDiscoveryDefaults pins the default-resolution
// path for issue #604: a missing context_discovery key resolves to
// enabled=true + allow_context_override=true via DefaultConfig() (user
// config unmarshals ONTO the defaults), while an explicit false survives
// the load as the opt-out.
func TestLoadJSON5Config_ContextDiscoveryDefaults(t *testing.T) {
	writeCfg := func(t *testing.T, body string) *Config {
		t.Helper()
		path := filepath.Join(t.TempDir(), "meept.json5")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		cfg, err := LoadJSON5Config(path)
		if err != nil {
			t.Fatalf("LoadJSON5Config: %v", err)
		}
		return cfg
	}

	t.Run("missing key resolves true", func(t *testing.T) {
		cfg := writeCfg(t, `{ "llm": { "broker": { "fallback_enabled": true } } }`)
		if !cfg.LLM.ContextDiscovery.Enabled {
			t.Fatal("missing enabled key must resolve true via DefaultConfig")
		}
		if !cfg.LLM.ContextDiscovery.AllowContextOverride {
			t.Fatal("missing allow_context_override key must resolve true via DefaultConfig")
		}
		if cfg.LLM.ContextDiscovery.Interval != DefaultContextDiscoveryInterval {
			t.Fatalf("interval default: got %v, want %v", cfg.LLM.ContextDiscovery.Interval, DefaultContextDiscoveryInterval)
		}
	})

	t.Run("explicit opt-out survives", func(t *testing.T) {
		cfg := writeCfg(t, `{
			"llm": {
				"context_discovery": {
					"enabled": false,
					"allow_context_override": false
				}
			}
		}`)
		if cfg.LLM.ContextDiscovery.Enabled {
			t.Fatal("explicit enabled=false must survive the load")
		}
		if cfg.LLM.ContextDiscovery.AllowContextOverride {
			t.Fatal("explicit allow_context_override=false must survive the load")
		}
		if cfg.LLM.ContextDiscovery.Interval != DefaultContextDiscoveryInterval {
			t.Fatalf("interval default: got %v, want %v", cfg.LLM.ContextDiscovery.Interval, DefaultContextDiscoveryInterval)
		}
	})
}

// TestNormalizeContextDiscoveryDefaults checks the load-boundary clamps:
// zero and negative intervals take the default; valid values pass through
// (idempotent). Enabled/AllowContextOverride are left as-is by the
// normalizer (DefaultConfig owns their default-true values).
func TestNormalizeContextDiscoveryDefaults(t *testing.T) {
	t.Run("zero takes default", func(t *testing.T) {
		var c ContextDiscoveryConfig
		NormalizeContextDiscoveryDefaults(&c)
		if c.Interval != DefaultContextDiscoveryInterval {
			t.Fatalf("zero interval: got %v, want %v", c.Interval, DefaultContextDiscoveryInterval)
		}
		if c.Enabled || c.AllowContextOverride {
			t.Fatalf("zero-value booleans must stay false: %+v", c)
		}
	})
	t.Run("negative takes default", func(t *testing.T) {
		c := ContextDiscoveryConfig{Interval: -1}
		NormalizeContextDiscoveryDefaults(&c)
		if c.Interval != DefaultContextDiscoveryInterval {
			t.Fatalf("negative interval: got %v, want %v", c.Interval, DefaultContextDiscoveryInterval)
		}
	})
	t.Run("valid value preserved", func(t *testing.T) {
		c := ContextDiscoveryConfig{Interval: 123 * 1e9} // 123s as time.Duration
		NormalizeContextDiscoveryDefaults(&c)
		if c.Interval != 123*1e9 {
			t.Fatalf("valid interval clobbered: %v", c.Interval)
		}
	})
}
