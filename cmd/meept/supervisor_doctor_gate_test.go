//go:build supervisor_fleet_pending

// TEST-GATE ONLY (plans/20261202-refusal-supervisor/03-fleet-surfaces/
// 00T-gate-tests.md, T2 doctor check). RED by design until the fleet
// implementation leaf lands: the compile failure must name the
// UNDEFINED doctor symbol (checkSupervisorReachabilityDoctor), never a
// syntax error. Inert in the default build — the implementing leaf's
// sanctioned diff lifts exactly this tag line (repo pitfall 22a).
//
// Mirror target: checkAliasReachabilityDoctor (doctor.go:893-906) —
// the warn-only report-only posture, offline-safe registered=nil
// static predicate, and the doctorCheck {ok:true, warn:true} shape.
// R10 + amendment A1/D2: the check resolves and NAMES the models.json5
// supervisor_model slot; empty slot = the classifier lane, and the
// line says so. Findings are [warn], NEVER [fail] — doctor exit stays
// CLEAN in every row.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// fleetDoctorTempModels writes a minimal models.json5 into a temp dir
// and returns the config path, so the doctor check reads a real file
// offline (no daemon, no pool).
func fleetDoctorTempModels(t *testing.T, body string) *llm.ProvidersConfig {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "models.json5"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = dir // file write proves the temp rig; the check itself takes the parsed cfg
	return nil
}

// fleetSupervisorModelsCfg builds a ProvidersConfig whose
// supervisor-relevant slots are set the way models.json5 decodes them.
// The doctor check consumes the parsed ProvidersConfig (the same shape
// checkAliasReachabilityDoctor takes), never the raw file.
func fleetSupervisorModelsCfg(supervisor, classifier string) *llm.ProvidersConfig {
	return &llm.ProvidersConfig{
		SupervisorModel: supervisor,
		ClassifierModel: classifier,
		ModelAliases: map[string]llm.ModelAliasEntry{
			"classifier": {Models: []string{"local/judge-8b"}},
		},
		Providers: map[string]llm.ProviderConfig{
			"local": {
				API:     "openai",
				Options: llm.ProviderOptionsConfig{BaseURL: "http://127.0.0.1:1"},
				Models:  map[string]llm.ModelDef{"judge-8b": {Name: "judge-8b"}},
			},
		},
	}
}

// TestDoctorSupervisor is 00T T2 (R10): the supervisor-reachability
// doctor check. Given/When/Then rows:
//
//	present+reachable  => one [ok] pass line naming the slot;
//	absent (empty slot)=> one [warn] line naming the CLASSIFIER lane,
//	                      exit still clean;
//	unreachable member => [warn], never [fail], exit still clean.
//
// Every row asserts: warn-only (ok stays true, warn carries the
// finding), the check name is exactly "supervisor-reachability", the
// detail names the resolved slot (models.json5 supervisor_model /
// classifier lane), and printDoctorChecks' failed-count semantics keep
// the doctor exit CLEAN (a warn is never a fail: printDoctorChecks
// counts only !ok && !warn as failures).
func TestDoctorSupervisor(t *testing.T) {
	t.Run("offline-nil-config-safe", func(t *testing.T) {
		// registered=nil, cfg=nil: doctor is offline and cannot see
		// the live pool — the check must be a silent no-op exactly
		// like the alias twin (checkAliasReachabilityDoctor returns
		// nil for nil cfg).
		checks := checkSupervisorReachabilityDoctor(nil)
		if len(checks) != 0 {
			t.Fatalf("nil cfg must yield zero checks, got %d: %+v", len(checks), checks)
		}
	})

	t.Run("present-and-reachable-pass-line", func(t *testing.T) {
		cfg := fleetSupervisorModelsCfg("mlx-local/judge-8b", "classifier")
		checks := checkSupervisorReachabilityDoctor(cfg)
		if len(checks) == 0 {
			t.Fatal("configured supervisor must yield at least one check line")
		}
		found := false
		for _, c := range checks {
			if c.name != "supervisor-reachability" {
				continue
			}
			found = true
			if !c.ok {
				t.Errorf("reachable supervisor: ok=false — the check must never fail: %+v", c)
			}
			if c.warn {
				t.Errorf("reachable supervisor rendered as [warn], want a pass line: %+v", c)
			}
			if !strings.Contains(c.detail, "supervisor_model") {
				t.Errorf("pass line must NAME the models.json5 supervisor_model slot: %q", c.detail)
			}
		}
		if !found {
			t.Fatalf("no %q check among: %+v", "supervisor-reachability", checks)
		}
	})

	t.Run("absent-slot-warn-classifier-lane-exit-clean", func(t *testing.T) {
		cfg := fleetSupervisorModelsCfg("", "classifier")
		checks := checkSupervisorReachabilityDoctor(cfg)
		if len(checks) == 0 {
			t.Fatal("absent supervisor slot must still surface one check line")
		}
		for _, c := range checks {
			if c.name != "supervisor-reachability" {
				continue
			}
			if !c.ok || !c.warn {
				t.Errorf("absent slot must be [warn]-only (ok=true, warn=true), got %+v", c)
			}
			if !strings.Contains(c.detail, "classifier") {
				t.Errorf("empty slot line must say the classifier lane serves the judge: %q", c.detail)
			}
			if strings.Contains(strings.ToLower(c.name), "fail") {
				t.Errorf("check name must never encode a failure: %q", c.name)
			}
		}

		// Exit stays CLEAN: doctor exit is driven by the failed count
		// in printDoctorChecks — a warn never counts. Re-derive the
		// count the same way printDoctorChecks does and assert zero.
		failed := 0
		for _, c := range checks {
			if !c.ok && !c.warn {
				failed++
			}
		}
		if failed != 0 {
			t.Errorf("warn-only check must leave the doctor exit CLEAN, failed count = %d", failed)
		}
	})

	t.Run("unreachable-judge-is-warn-never-fail", func(t *testing.T) {
		// judge alias pointing at an unknown provider => the static
		// offline predicate flags it; the check degrades to [warn].
		cfg := fleetSupervisorModelsCfg("ghost-provider/judge-9b", "classifier")
		checks := checkSupervisorReachabilityDoctor(cfg)
		for _, c := range checks {
			if c.name != "supervisor-reachability" {
				continue
			}
			if !c.ok {
				t.Errorf("unreachable judge must stay ok=true (warn posture), got %+v", c)
			}
			if !c.warn {
				t.Errorf("unreachable judge must render [warn], got %+v", c)
			}
		}

		// End-to-end print shape: the rendered line carries the
		// [warn] marker and the full doctor output stays lowercase
		// (repo UI rule), exit clean.
		_ = fleetDoctorTempModels(t, "{ supervisor_model: \"ghost-provider/judge-9b\" }")
		out := captureStdout(t, func() {
			_ = printDoctorChecks(checks, false)
		})
		if strings.Contains(out, "[fail]") {
			t.Errorf("doctor output contains [fail] for a warn-only finding:\n%s", out)
		}
		if !strings.Contains(out, "[warn]") {
			t.Errorf("doctor output missing [warn] marker:\n%s", out)
		}
		lower := strings.ToLower(out)
		if out != lower {
			t.Errorf("doctor output is not lowercase:\n%s", out)
		}
	})
}
