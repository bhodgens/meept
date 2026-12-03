//go:build supervisor_pending

// TEST-GATE ONLY (plans/20261202-refusal-supervisor/01-supervisor-core/
// 00T-gate-tests.md, T2). RED by design until 01-config-schema.md lands:
// every compile failure must name an UNDEFINED supervisor config symbol,
// never a syntax error. Inert in the default build — the implementation
// wave's sanctioned diff lifts exactly this tag line (repo pitfall 22a:
// pre-commit gates test-compile staged packages, so intentionally-RED
// tests must stay invisible to the untagged build). The implementing
// leaf must make these pass WITHOUT editing this file.
//
// Pins contract C-RS1 (amendment A1, owner rulings D1-D4 2026-12-02):
//   - the `refusal_supervisor` config block: six fields, zero value =
//     inert (flag-off), defaults 1500 / 1 / ["disclose"] / "fallback";
//   - load-boundary validation: unknown action, sanitize_retry without
//     sanitize_model, and unknown sanitize_target are LOAD ERRORS that
//     name the offending field;
//   - the models.json5 `supervisor_model` slot beside `refusal_model`
//     (A1/D2: empty = the classifier_model alias lane).
package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// supConfigFixture writes a meept.json5 with the given body and returns
// its path (llamaSwapFixture precedent, llamaswap_schema_test.go).
func supConfigFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "meept.json5")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func TestSupervisorConfig(t *testing.T) {
	t.Run("zero_value_resolves_c_rs1_defaults", func(t *testing.T) {
		// C-RS1 zero-value inertness: the zero struct IS the disabled
		// posture, and the defaults resolve through the Resolved* methods
		// (LlamaSwapConfig precedent in the same models.json5 tree).
		var rs RefusalSupervisorConfig
		if rs.Enabled {
			t.Error("zero-value Enabled = true; the feature must default OFF")
		}
		if rs.Model != "" {
			t.Errorf("zero-value Model = %q, want empty (classifier lane)", rs.Model)
		}
		if rs.SanitizeModel != "" {
			t.Errorf("zero-value SanitizeModel = %q, want empty", rs.SanitizeModel)
		}
		if got := rs.ResolvedTimeoutMs(); got != 1500 {
			t.Errorf("ResolvedTimeoutMs() = %d, want default 1500", got)
		}
		if got := rs.ResolvedRetryBudget(); got != 1 {
			t.Errorf("ResolvedRetryBudget() = %d, want default 1", got)
		}
		if got := rs.ResolvedActions(); !reflect.DeepEqual(got, []string{"disclose"}) {
			t.Errorf("ResolvedActions() = %v, want [\"disclose\"]", got)
		}
		if got := rs.ResolvedSanitizeTarget(); got != "fallback" {
			t.Errorf("ResolvedSanitizeTarget() = %q, want default \"fallback\"", got)
		}
	})

	t.Run("block_parses_snake_case_keys", func(t *testing.T) {
		path := supConfigFixture(t, `{
  "refusal_supervisor": {
    "enabled": true,
    "model": "local/judge",
    "timeout_ms": 2500,
    "retry_budget": 2,
    "actions": ["disclose", "sanitize_retry"],
    "sanitize_model": "local/sanitizer",
    "sanitize_target": "same"
  }
}`)
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		rs := cfg.RefusalSupervisor
		if !rs.Enabled {
			t.Error("refusal_supervisor.enabled=true decoded as Enabled=false")
		}
		if rs.Model != "local/judge" {
			t.Errorf("Model = %q, want local/judge", rs.Model)
		}
		if rs.TimeoutMs != 2500 {
			t.Errorf("TimeoutMs = %d, want 2500 (explicit wins over default)", rs.TimeoutMs)
		}
		if rs.RetryBudget != 2 {
			t.Errorf("RetryBudget = %d, want 2 (explicit wins over default)", rs.RetryBudget)
		}
		if !reflect.DeepEqual(rs.Actions, []string{"disclose", "sanitize_retry"}) {
			t.Errorf("Actions = %v, want [disclose sanitize_retry]", rs.Actions)
		}
		if rs.SanitizeModel != "local/sanitizer" {
			t.Errorf("SanitizeModel = %q, want local/sanitizer", rs.SanitizeModel)
		}
		if rs.SanitizeTarget != "same" {
			t.Errorf("SanitizeTarget = %q, want same", rs.SanitizeTarget)
		}
	})

	t.Run("unknown_action_load_error_names_field", func(t *testing.T) {
		// 00T T2: Given actions ["banana"]; Then load errors naming the
		// field refusal_supervisor.actions.
		path := supConfigFixture(t, `{"refusal_supervisor": {"enabled": true, "actions": ["banana"]}}`)
		_, err := Load(path)
		if err == nil {
			t.Fatal("Load = nil error, want a config error for the unknown action")
		}
		if !strings.Contains(err.Error(), "refusal_supervisor.actions") {
			t.Fatalf("error %q must name refusal_supervisor.actions", err)
		}
	})

	t.Run("sanitize_retry_requires_sanitize_model", func(t *testing.T) {
		// A1/D3: the dedicated SanitizeModel is REQUIRED the moment
		// sanitize_retry is configured — never a silent default.
		path := supConfigFixture(t, `{"refusal_supervisor": {"enabled": true, "actions": ["sanitize_retry"]}}`)
		_, err := Load(path)
		if err == nil {
			t.Fatal("Load = nil error, want a config error for the missing sanitize_model")
		}
		if !strings.Contains(err.Error(), "sanitize_model") {
			t.Fatalf("error %q must name sanitize_model", err)
		}
	})

	t.Run("sanitize_target_enum_valid_values_load", func(t *testing.T) {
		path := supConfigFixture(t, `{"refusal_supervisor": {"enabled": true, "sanitize_model": "local/sanitizer", "sanitize_target": "same"}}`)
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load with sanitize_target \"same\": %v", err)
		}
		if got := cfg.RefusalSupervisor.ResolvedSanitizeTarget(); got != "same" {
			t.Errorf("ResolvedSanitizeTarget() = %q, want explicit \"same\"", got)
		}
	})

	t.Run("sanitize_target_unknown_value_load_error", func(t *testing.T) {
		path := supConfigFixture(t, `{"refusal_supervisor": {"enabled": true, "sanitize_target": "banana"}}`)
		_, err := Load(path)
		if err == nil {
			t.Fatal("Load = nil error, want a config error for the unknown sanitize_target")
		}
		if !strings.Contains(err.Error(), "sanitize_target") {
			t.Fatalf("error %q must name sanitize_target", err)
		}
	})

	t.Run("nonpositive_timeout_and_budget_normalize_to_defaults", func(t *testing.T) {
		// 01-config-schema Notes: TimeoutMs <=0 and RetryBudget <=0 with
		// Enabled=true normalize at load to 1500 / 1 — a knob typo is a
		// default, never a config error and never a zero budget.
		path := supConfigFixture(t, `{"refusal_supervisor": {"enabled": true, "timeout_ms": -5, "retry_budget": 0}}`)
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if got := cfg.RefusalSupervisor.ResolvedTimeoutMs(); got != 1500 {
			t.Errorf("ResolvedTimeoutMs() = %d, want normalized default 1500", got)
		}
		if got := cfg.RefusalSupervisor.ResolvedRetryBudget(); got != 1 {
			t.Errorf("ResolvedRetryBudget() = %d, want normalized default 1", got)
		}
	})

	t.Run("models_json5_supervisor_model_slot", func(t *testing.T) {
		// A1/D2: the dedicated models.json5 slot lands BESIDE
		// refusal_model (config.go refusal_model slot precedent); empty =
		// the classifier_model alias lane.
		dir := t.TempDir()
		path := filepath.Join(dir, "models.json5")
		content := `{
  "model": "main/primary",
  "supervisor_model": "mlx-local/judge-8b"
}`
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write models.json5: %v", err)
		}
		cfg, err := LoadModelsConfig(path)
		if err != nil {
			t.Fatalf("LoadModelsConfig: %v", err)
		}
		if cfg.SupervisorModel != "mlx-local/judge-8b" {
			t.Fatalf("SupervisorModel = %q, want mlx-local/judge-8b", cfg.SupervisorModel)
		}

		// Absent slot stays empty (inert-absent invariant).
		emptyPath := filepath.Join(dir, "models-empty.json5")
		if err := os.WriteFile(emptyPath, []byte(`{"model": "main/primary"}`), 0o600); err != nil {
			t.Fatalf("write empty models.json5: %v", err)
		}
		empty, err := LoadModelsConfig(emptyPath)
		if err != nil {
			t.Fatalf("LoadModelsConfig empty: %v", err)
		}
		if empty.SupervisorModel != "" {
			t.Fatalf("absent supervisor_model slot decoded %q, want empty", empty.SupervisorModel)
		}
	})
}
