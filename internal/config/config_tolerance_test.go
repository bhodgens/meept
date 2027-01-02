package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigTolerance_StrictNeverRejects pins that the config.load seam is
// tolerant under every MEEPT_STRICT_DECODE value (leaf 01/07 T3, issue #195):
// a config carrying the removed projects.fence_enabled knob plus a top-level
// unknown bogus_knob must load without error even when the env asks for strict
// decoding globally. Strict is never enabled for config.load — it is clamped to
// Warn so operators keep working configs across upgrades.
func TestConfigTolerance_StrictNeverRejects(t *testing.T) {
	const body = `{ "projects": { "fence_enabled": true }, "bogus_knob": 1 }`

	for _, env := range []string{"", "warn", "strict", "off"} {
		name := env
		if name == "" {
			name = "unset"
		}
		t.Run(name, func(t *testing.T) {
			if env == "" {
				t.Setenv("MEEPT_STRICT_DECODE", "")
			} else {
				t.Setenv("MEEPT_STRICT_DECODE", env)
			}

			path := filepath.Join(t.TempDir(), "meept.json5")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}

			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })

			cfg := DefaultConfig()
			if err := LoadJSON5(path, cfg); err != nil {
				t.Fatalf("LoadJSON5(MEEPT_STRICT_DECODE=%q) must never reject unknown keys, got %v", env, err)
			}

			// Same tolerance on the JSON5-bytes decode path.
			cfg2 := DefaultConfig()
			if err := LoadJSON5Bytes([]byte(body), cfg2); err != nil {
				t.Fatalf("LoadJSON5Bytes(MEEPT_STRICT_DECODE=%q) must never reject unknown keys, got %v", env, err)
			}

			got := buf.String()
			if env == "off" {
				if strings.Contains(got, "bogus_knob") {
					t.Errorf("MEEPT_STRICT_DECODE=off must not warn, got %q", got)
				}
				return
			}
			if !strings.Contains(got, "bogus_knob") {
				t.Errorf("MEEPT_STRICT_DECODE=%q should warn naming bogus_knob, got %q", env, got)
			}
			// Nested keys are not reported (C1 Warn reports top-level keys only):
			// projects.fence_enabled stays silent.
			if strings.Contains(got, "fence_enabled") {
				t.Errorf("nested projects.fence_enabled must stay silent, got %q", got)
			}
		})
	}
}
