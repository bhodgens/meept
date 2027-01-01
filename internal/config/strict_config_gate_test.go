package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnknownKeysWarn pins the C1/C2 contract for the config.load seam:
// loading a config containing a stale projects.fence_enabled (issue #195)
// and a top-level unknown bogus_knob must still succeed (tolerant load) AND
// emit a slog warning naming the unknown key.
//
// This test compiles at HEAD and is RED on behavior: LoadJSON5 emits no
// warning for unknown keys today. It passes once 01/07 logs unknown keys in
// Warn mode via strictjson.Policy("config.load").
func TestUnknownKeysWarn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meept.json5")
	body := `{ "projects": { "fence_enabled": true }, "bogus_knob": 1 }`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	cfg := DefaultConfig()
	if err := LoadJSON5(path, cfg); err != nil {
		t.Fatalf("LoadJSON5 must tolerate unknown keys (issue #195), got %v", err)
	}
	if !strings.Contains(buf.String(), "bogus_knob") {
		t.Fatalf("expected slog warning naming bogus_knob, got %q", buf.String())
	}
}
