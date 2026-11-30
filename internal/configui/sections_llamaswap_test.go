// sections_llamaswap_test.go — verification-branch gate (T4,
// plans/llama-swap-runtime/03-verification/00T-tests.md): configui field
// round-trip tests for the llama_swap block (F14) plus the C8 docs
// presence check.
//
// RED state (two missing-implementation reasons, both owned by
// 02-docs-configui.md):
//
//  1. The models configui section does not surface the llama_swap fields
//     yet — buildModelsFields has no drilldown entry with keys
//     llamaswap.enabled / llamaswap.port / llamaswap.global_ttl_seconds.
//     The underlying schema (config.LlamaSwapConfig in internal/config)
//     exists and is frozen; only the UI section is missing.
//  2. docs/workflows/llama-swap.md does not exist — the docs leaf has not
//     run. The doc-presence test greps for the C8 section headings.
//
// Pattern source: internal/configui/sections_models_test.go (SpawnCommand
// Set/Get round-trip via buildProviderItems + NewDrilldownSectionModel +
// saveModelsConfig) and sections_shadow.go field helpers.
package configui

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// llamaSwapSectionFields locates the llama-swap drilldown field group on
// the models section. The leaf implementation (02-docs-configui) adds a
// DrilldownField whose children carry the llamaswap.* keys; this helper
// digs it out of whatever group buildModelsFields surfaces.
func llamaSwapSectionFields(t *testing.T) []Field {
	t.Helper()
	fields := buildModelsFields()
	var group []Field
	var visit func(fs []Field)
	visit = func(fs []Field) {
		for _, f := range fs {
			if d, ok := f.(*DrilldownField); ok {
				for _, item := range d.Items {
					for _, sub := range item.Fields {
						if strings.HasPrefix(sub.Key(), "llamaswap.") {
							if group == nil {
								group = item.Fields
							}
							return
						}
					}
					visit(item.Fields)
				}
			}
		}
	}
	visit(fields)
	if group == nil {
		t.Fatalf("models configui section surfaces no llamaswap.* fields; top-level keys: %v", fieldKeys(fields))
	}
	return group
}

// TestBuildModelsFields_LlamaSwapFieldsPresent pins F14 surface: the models
// section exposes exactly the three operator-facing llama_swap fields with
// the frozen keys and lowercase labels. RED: the fields are not in the
// section yet.
func TestBuildModelsFields_LlamaSwapFieldsPresent(t *testing.T) {
	fields := llamaSwapSectionFields(t)

	want := map[string]bool{
		"llamaswap.enabled":            false,
		"llamaswap.port":               false,
		"llamaswap.global_ttl_seconds": false,
	}
	for _, f := range fields {
		if _, ok := want[f.Key()]; ok {
			want[f.Key()] = true
			if strings.ToUpper(f.Label()) != f.Label() && strings.ContainsAny(f.Label(), "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
				// repo rule: all UI text is lowercase; a capital in the
				// label is a review failure, not a RED reason.
				t.Errorf("field %q label %q is not lowercase", f.Key(), f.Label())
			}
		}
	}
	for key, found := range want {
		if !found {
			t.Errorf("models configui section missing field %q; group keys: %v", key, fieldKeys(fields))
		}
	}
}

// TestLlamaSwapFieldsRenderExistingConfig pins the render half of the
// round-trip: field values reflect the loaded llama_swap block (explicit
// port and ttl win; absent block renders the inert defaults — disabled,
// port 8090, ttl 600 per ResolvedGlobalTTLSeconds).
//
// MEEPT_HOME is isolated to a temp dir (leaf 06/01 follow-up fix): the
// render path loads the LIVE user config through LoadModelsConfigDefault,
// so without isolation the test reads the operator's real
// ~/.meept/models.json5 and fails wherever that file has llama_swap
// enabled — an environment-dependent false failure, never the inert-absent
// world this test pins.
func TestLlamaSwapFieldsRenderExistingConfig(t *testing.T) {
	t.Setenv("MEEPT_HOME", t.TempDir())
	enabled := llamaSwapSectionFields(t)

	toggle, ok := findField(enabled, "llamaswap.enabled").(*ToggleField)
	if !ok {
		t.Fatalf("llamaswap.enabled is not a ToggleField; group keys: %v", fieldKeys(enabled))
	}
	// Absent block = feature disabled (inert-absent invariant): the
	// rendered toggle must be off, never on.
	if got := toggle.Get(); got != "false" {
		t.Errorf("llamaswap.enabled rendered %q for an absent llama_swap block, want \"false\" (inert-absent)", got)
	}

	port, ok := findField(enabled, "llamaswap.port").(Field)
	if !ok {
		t.Fatalf("llamaswap.port missing; group keys: %v", fieldKeys(enabled))
	}
	var resolved config.LlamaSwapConfig
	if got := port.Get(); got != "" {
		// An empty render is acceptable for an absent omitempty field; a
		// non-empty render must equal the resolved default.
		resolved = config.LlamaSwapConfig{}
		if got != itoa10(resolved.ResolvedPort()) {
			t.Errorf("llamaswap.port rendered %q, want the resolved default %d", got, resolved.ResolvedPort())
		}
	}

	ttl, ok := findField(enabled, "llamaswap.global_ttl_seconds").(Field)
	if !ok {
		t.Fatalf("llamaswap.global_ttl_seconds missing; group keys: %v", fieldKeys(enabled))
	}
	if got := ttl.Get(); got != "" && got != itoa10(resolved.ResolvedGlobalTTLSeconds()) {
		t.Errorf("llamaswap.global_ttl_seconds rendered %q, want the resolved default %d (or empty for absent)",
			got, resolved.ResolvedGlobalTTLSeconds())
	}
}

// TestLlamaSwapFieldsSetGetRoundTrip pins the Set/Get round-trip shape the
// existing lifecycle fields follow (sections_models_test.go
// TestBuildProviderItems_LifecycleAbsentCanSave): a user fills the three
// llama_swap fields in the config UI and saveModelsConfig round-trips them
// into the written models.json5 llama_swap block.
func TestLlamaSwapFieldsSetGetRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/models.json5"

	origLoader := loadProvidersConfig
	origPath := ConfigFilePath
	t.Cleanup(func() {
		loadProvidersConfig = origLoader
		ConfigFilePath = origPath
	})
	loadProvidersConfig = func() (*llm.ProvidersConfig, error) {
		return &llm.ProvidersConfig{Providers: map[string]llm.ProviderConfig{}}, nil
	}
	ConfigFilePath = func(name string) string { return path }

	fields := llamaSwapSectionFields(t)

	toggle, ok := findField(fields, "llamaswap.enabled").(*ToggleField)
	if !ok {
		t.Fatalf("llamaswap.enabled is not a ToggleField; group keys: %v", fieldKeys(fields))
	}
	port := findField(fields, "llamaswap.port")
	ttl := findField(fields, "llamaswap.global_ttl_seconds")

	// Simulate the operator: enable the proxy, pin port + a short ttl.
	if err := toggle.Set("true"); err != nil {
		t.Fatalf("set llamaswap.enabled: %v", err)
	}
	if err := port.Set("8090"); err != nil {
		t.Fatalf("set llamaswap.port: %v", err)
	}
	if err := ttl.Set("600"); err != nil {
		t.Fatalf("set llamaswap.global_ttl_seconds: %v", err)
	}

	// Set/Get round-trip on the fields themselves.
	if got := toggle.Get(); got != "true" {
		t.Errorf("llamaswap.enabled Get after Set = %q, want \"true\"", got)
	}
	if got := port.Get(); got != "8090" {
		t.Errorf("llamaswap.port Get after Set = %q, want \"8090\"", got)
	}
	if got := ttl.Get(); got != "600" {
		t.Errorf("llamaswap.global_ttl_seconds Get after Set = %q, want \"600\"", got)
	}

	sm := NewDrilldownSectionModel(
		"models > llama swap", "models", "models.json5",
		"llamaswap",
		fields,
	)
	if err := saveModelsConfig(sm); err != nil {
		t.Fatalf("saveModelsConfig: %v", err)
	}

	// Reload the written file and verify the llama_swap block round-tripped.
	// llm.LoadProvidersConfig decodes models.json5 into a ProvidersConfig —
	// the llama_swap block lives on config.ModelsConfig, so parse through
	// the config loader the daemon uses.
	cfg, err := config.LoadModelsConfig(path)
	if err != nil {
		t.Fatalf("reload written models.json5: %v", err)
	}
	ls := cfg.LlamaSwap
	if !ls.Enabled {
		t.Errorf("llama_swap.enabled = false after save; want true (Set/Get round-trip)")
	}
	if ls.Port != 8090 {
		t.Errorf("llama_swap.port = %d after save; want 8090", ls.Port)
	}
	if ls.GlobalTTLSeconds != 600 {
		t.Errorf("llama_swap.global_ttl_seconds = %d after save; want 600", ls.GlobalTTLSeconds)
	}
}

// itoa10 formats n in base 10 (tiny local helper to keep the test's
// import set unchanged if field helpers move).
func itoa10(n int) string {
	return strconv.Itoa(n)
}

// --- C8 docs presence (grep-based; RED because the docs leaf has not run) ---

// llamaSwapDocRequiredSections lists the section headings C8 requires on
// docs/workflows/llama-swap.md (orchestrator.md Contract C8).
var llamaSwapDocRequiredSections = []string{
	"what llama-swap does",
	"when it activates",
	"config keys",
	"generated yaml ownership",
	"ttl semantics",
	"operator commands",
	"failure modes",
	"sweep widening",
}

// TestLlamaSwapWorkflowDocPresent greps docs/workflows/llama-swap.md for
// the C8 section content. Repo rule: a feature needs a docs/workflows page;
// the doc-presence check pins it from the test gate so the docs leaf
// cannot silently skip sections. RED: the file does not exist yet.
func TestLlamaSwapWorkflowDocPresent(t *testing.T) {
	const docRel = "../../docs/workflows/llama-swap.md"
	data, err := os.ReadFile(docRel)
	if err != nil {
		t.Fatalf("docs/workflows/llama-swap.md missing (RED until 02-docs-configui lands): %v", err)
	}
	text := strings.ToLower(string(data))
	for _, section := range llamaSwapDocRequiredSections {
		if !strings.Contains(text, section) {
			t.Errorf("docs/workflows/llama-swap.md missing required C8 section %q", section)
		}
	}
	// Generated-YAML ownership banner: the doc must tell the operator that
	// hand edits are overwritten (C8).
	if !strings.Contains(text, "overwrit") {
		t.Errorf("docs/workflows/llama-swap.md does not state that generated YAML hand edits are overwritten (C8)")
	}
}
