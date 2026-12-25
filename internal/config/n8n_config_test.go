package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestN8nDefaults pins the C9 shipped defaults: enabled=false (opt-in
// doctrine — the subsystem ships dark) and the sweep intervals.
func TestN8nDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.N8n.Enabled {
		t.Error("[n8n].enabled must default false (opt-in, docs/agents/opt-in-defaults.md)")
	}
	if cfg.N8n.BaseURL != "" || cfg.N8n.PromoterToken != "" {
		t.Errorf("n8n must ship without instance coordinates: %+v", cfg.N8n)
	}
	if cfg.N8n.PreviewInterval != 0 || cfg.N8n.DriftInterval != 0 {
		t.Errorf("DefaultConfig must not pre-seed intervals (Normalize resolves them): %+v", cfg.N8n)
	}
}

// TestNormalizeN8nDefaults clamps non-positive intervals to C9 defaults;
// explicit positive values are honored.
func TestNormalizeN8nDefaults(t *testing.T) {
	var zero N8nConfig
	NormalizeN8nDefaults(&zero)
	if zero.PreviewInterval != DefaultN8nPreviewInterval {
		t.Errorf("preview_interval default = %v, want 5m", zero.PreviewInterval)
	}
	if zero.DriftInterval != DefaultN8nDriftInterval {
		t.Errorf("drift_interval default = %v, want 24h", zero.DriftInterval)
	}
	negative := N8nConfig{PreviewInterval: -time.Second, DriftInterval: -time.Hour}
	NormalizeN8nDefaults(&negative)
	if negative.PreviewInterval != 5*time.Minute || negative.DriftInterval != 24*time.Hour {
		t.Errorf("negative intervals must clamp to defaults, got %+v", negative)
	}
	explicit := N8nConfig{PreviewInterval: time.Minute, DriftInterval: time.Hour}
	NormalizeN8nDefaults(&explicit)
	if explicit.PreviewInterval != time.Minute || explicit.DriftInterval != time.Hour {
		t.Errorf("explicit values must survive normalization, got %+v", explicit)
	}
}

// TestN8nJSON5DurationRoundTrip is the config-json5-duration-landmine
// guard: [n8n] holds time.Duration FIELDS (not strings), so the loader's
// duration pass must convert "5m"/"24h" tokens to the right nanoseconds
// and NormalizeN8nDefaults must never overwrite an explicit value.
func TestN8nJSON5DurationRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvMeeptHome, home)
	content := `{
  n8n: {
    enabled: true,
    base_url: "http://10.9.8.47:5678",
    promoter_token: "n8n-promoter-pat",
    preview_interval: "90s",
    drift_interval: "2h",
    promotion: {
      allowed_hosts: ["example.com", "meept-daemon"],
      min_interval: "600s",
      max_nodes: 12,
    },
  },
}`
	path := filepath.Join(home, "meept.json5")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.N8n.Enabled || cfg.N8n.BaseURL != "http://10.9.8.47:5678" {
		t.Fatalf("block not loaded: %+v", cfg.N8n)
	}
	if cfg.N8n.PreviewInterval != 90*time.Second {
		t.Errorf("preview_interval = %v, want 90s (json5 duration pass)", cfg.N8n.PreviewInterval)
	}
	if cfg.N8n.DriftInterval != 2*time.Hour {
		t.Errorf("drift_interval = %v, want 2h", cfg.N8n.DriftInterval)
	}
	if cfg.N8n.Promotion.MinInterval != 600*time.Second || cfg.N8n.Promotion.MaxNodes != 12 {
		t.Errorf("promotion subkeys = %+v, want min_interval 600s max_nodes 12", cfg.N8n.Promotion)
	}
	if len(cfg.N8n.Promotion.AllowedHosts) != 2 || cfg.N8n.Promotion.AllowedHosts[1] != "meept-daemon" {
		t.Errorf("allowed_hosts = %v", cfg.N8n.Promotion.AllowedHosts)
	}
}

// TestN8nAbsentBlockLoadsDefaults: a config without the block loads
// byte-identically to the disabled default (opt-in inertness).
func TestN8nAbsentBlockLoadsDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv(EnvMeeptHome, home)
	path := filepath.Join(home, "meept.json5")
	if err := os.WriteFile(path, []byte(`{ daemon: { log_level: "info" } }`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := LoadJSON5Config(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.N8n.Enabled {
		t.Error("absent block must load enabled=false")
	}
	if cfg.N8n.PreviewInterval != 5*time.Minute || cfg.N8n.DriftInterval != 24*time.Hour {
		t.Errorf("absent block intervals = %v/%v, want 5m/24h", cfg.N8n.PreviewInterval, cfg.N8n.DriftInterval)
	}
}
