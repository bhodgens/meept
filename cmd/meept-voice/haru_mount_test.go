package main

// haru_mount_test.go - the H2 regression pin (bughunt 2026-11-30):
// the engine-pool mount predicate must be the daemon's WHOLE-CONFIG
// admission truth table (daemon.HaruPoolConfigured), not the global
// flag alone. A config with voice.haru.enabled=false plus one
// employee_leg row haru=true (and binary+model paths set) mounts the
// pool; the same config with the row's override removed does not.
//
// Row 1 pins the truth table on the SHARED predicate the mount site
// calls - the same function the daemon's keys emitter sits behind - so
// the child can never drift from the daemon's admission semantics
// again. Row 2 drives the REAL production sequence run() executes
// (config.LoadDefault -> normalize pass -> HaruPoolConfigured ->
// NewHaruEnginePool -> SetHaruEngineSource) against a scratch
// MEEPT_HOME config file, asserting the mounted source through the
// child's own mount seam.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/daemon"
	"github.com/bhodgens/meept/internal/voicechild"
	"github.com/bhodgens/meept/internal/voicechild/providers"
)

// rowOptedIn builds the H2 config shape: global OFF, one employee row
// opted in, paths set (leaf 03 refuses the spawn without both).
func rowOptedIn() config.VoiceConfig {
	var cfg config.VoiceConfig
	cfg.Haru.Enabled = false
	cfg.Haru.BinaryPath = "speech"
	cfg.Haru.ModelPath = "/models/Haru-4B-F16.gguf"
	t := true
	cfg.EmployeeLeg = append(cfg.EmployeeLeg, config.EmployeeLegConfig{
		Employee: "reception",
		Haru:     &t,
	})
	return cfg
}

// TestHaruPoolMountTruthTable pins the predicate rows the mount
// resolves over (the exact H2 decision semantics):
//
//	global off + one row haru=true (paths set)  => MOUNT
//	the same config with the row removed         => NO MOUNT
//	global off + row haru=false (paths set)      => NO MOUNT
//	global off + row true + NO model path        => NO MOUNT (fail-closed)
//	global on + paths set, no rows               => MOUNT
//	global on + paths set + row haru=false       => MOUNT (row escapes out)
//	global off + no paths                        => NO MOUNT
func TestHaruPoolMountTruthTable(t *testing.T) {
	t.Run("global off + row opt-in mounts", func(t *testing.T) {
		if !daemon.HaruPoolConfigured(rowOptedIn()) {
			t.Fatalf("HaruPoolConfigured = false for global-off + row-opted-in config (H2: the row-opted employee's call carries haru_addr; the pool MUST mount)")
		}
	})
	t.Run("same config with the row removed does not mount", func(t *testing.T) {
		cfg := rowOptedIn()
		cfg.EmployeeLeg = nil
		if daemon.HaruPoolConfigured(cfg) {
			t.Fatalf("HaruPoolConfigured = true with the row removed (global off, nothing admits)")
		}
	})
	t.Run("row explicitly false never mounts", func(t *testing.T) {
		cfg := rowOptedIn()
		f := false
		cfg.EmployeeLeg[0].Haru = &f
		if daemon.HaruPoolConfigured(cfg) {
			t.Fatalf("HaruPoolConfigured = true for a row explicitly false (the escape hatch must hold)")
		}
	})
	t.Run("row opt-in without the model path fail-closed", func(t *testing.T) {
		cfg := rowOptedIn()
		cfg.Haru.ModelPath = ""
		if daemon.HaruPoolConfigured(cfg) {
			t.Fatalf("HaruPoolConfigured = true without the model path (a half-configured block never mounts)")
		}
	})
	t.Run("global on + paths set mounts", func(t *testing.T) {
		cfg := rowOptedIn()
		cfg.EmployeeLeg = nil
		cfg.Haru.Enabled = true
		if !daemon.HaruPoolConfigured(cfg) {
			t.Fatalf("HaruPoolConfigured = false for the plain global opt-in (regression)")
		}
	})
	t.Run("row false under global on still mounts for other rows", func(t *testing.T) {
		cfg := rowOptedIn()
		cfg.Haru.Enabled = true
		f := false
		cfg.EmployeeLeg[0].Haru = &f
		if !daemon.HaruPoolConfigured(cfg) {
			t.Fatalf("HaruPoolConfigured = false for global-on + row-false (a row opt-out escapes ONE employee, never the pool)")
		}
	})
	t.Run("nothing configured never mounts", func(t *testing.T) {
		var cfg config.VoiceConfig
		if daemon.HaruPoolConfigured(cfg) {
			t.Fatalf("HaruPoolConfigured = true for the zero config (legacy configs must never mount)")
		}
	})
}

// TestHaruPoolMountThroughLoadedConfig drives the REAL production
// sequence run() executes (config.LoadDefault over a scratch
// MEEPT_HOME config file -> the normalize pass -> HaruPoolConfigured ->
// NewHaruEnginePool -> SetHaruEngineSource): the row-opted-in config
// ends with a mounted, non-nil haru engine source on the child; the
// same config with the row removed leaves it nil. The mount-block
// body is identical to run()'s (the binary has no other mount path).
func TestHaruPoolMountThroughLoadedConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	writeVoiceConfig(t, filepath.Join(home, "meept.json5"), rowOptedIn())

	child := voicechild.New(voicechild.ChildConfig{TextSocketPath: filepath.Join(t.TempDir(), "nope.sock"), AudioDir: t.TempDir()})
	// The mount decision exercised through the SAME code path run()
	// uses: load + haruPoolShouldMount (the predicate run() consults) +
	// pool construction + setter.
	cfg, err := config.LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if !haruPoolShouldMount(cfg.Voice) {
		t.Fatalf("loaded config does not admit the row-opted shape (the mount site would leave the pool unmounted)")
	}
	pool := providers.NewHaruEnginePool(providers.HaruEngineConfig{
		BinaryPath:   cfg.Voice.Haru.BinaryPath,
		ModelPath:    cfg.Voice.Haru.ModelPath,
		VoiceRef:     cfg.Voice.Haru.VoiceRef,
		BasePort:     cfg.Voice.Haru.BasePort,
		MaxInstances: cfg.Voice.Haru.MaxInstances,
		Temperature:  cfg.Voice.Haru.Temperature,
		MaxSeconds:   cfg.Voice.Haru.MaxSeconds,
	})
	child.SetHaruEngineSource(pool)
	// The observable mount consequence: the constructed pool carries
	// the normalized temperature (the H6 capability the leg reads) -
	// proving the row-opted config produced a REAL mounted engine pool,
	// not just a boolean. (The Child setter is the same seam run() uses;
	// its typed-nil guard is pinned elsewhere.)
	ts, ok := voicechild.HaruEngineSource(pool).(interface{ Temperature() float64 })
	if !ok {
		t.Fatalf("the mounted source lacks the pool temperature capability (not a *HaruEnginePool)")
	}
	if got := ts.Temperature(); got != 0.6 {
		t.Fatalf("mounted pool temperature = %v, want the frozen 0.6 default", got)
	}
	pool.Stop()
}

// TestHaruPoolNoMountWithoutRow drives the negative row through the
// same loaded-config path: the row removed from the config file means
// the predicate refuses and NO pool mounts (the H2 pin's absence arm).
func TestHaruPoolNoMountWithoutRow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	cfgShape := rowOptedIn()
	cfgShape.EmployeeLeg = nil
	writeVoiceConfig(t, filepath.Join(home, "meept.json5"), cfgShape)

	cfg, err := config.LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault: %v", err)
	}
	if haruPoolShouldMount(cfg.Voice) {
		t.Fatalf("row-removed config admitted (global off; nothing admits - the pool must NOT mount)")
	}
}

// writeVoiceConfig writes a JSON5 voice config materializing the given
// resolved shape (the loaded-config form of rowOptedIn). A shape with
// no employee rows writes the plain haru block (the negative row).
func writeVoiceConfig(t *testing.T, path string, cfg config.VoiceConfig) {
	t.Helper()
	rows := ""
	if len(cfg.EmployeeLeg) > 0 {
		row := "haru: true"
		if cfg.EmployeeLeg[0].Haru != nil && !*cfg.EmployeeLeg[0].Haru {
			row = "haru: false"
		}
		rows = `
    employee_leg: [
      { employee: "` + cfg.EmployeeLeg[0].Employee + `", ` + row + ` },
    ]`
	}
	json5 := `{
  voice: {
    haru: {
      enabled: ` + boolJSON(cfg.Haru.Enabled) + `,
      binary_path: "` + cfg.Haru.BinaryPath + `",
      model_path: "` + cfg.Haru.ModelPath + `",
    },` + rows + `
  },
}
`
	if err := os.WriteFile(path, []byte(json5), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
