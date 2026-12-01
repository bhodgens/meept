//go:build opening_pending

package config

// Unit-test gate T2 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP2, Test Gate row F4). TESTS ONLY: leaf
// 02-config-and-lanes.md is the ONLY owner of the schema and lands these
// symbols. The build tag is lifted by that leaf; this file is never
// edited afterwards.
//
// Contract pins exercised here:
//
//	CP2  VoiceOpeningConfig{Enabled, Lines, Branches, Generate,
//	     Variants, BudgetMs, Class} + VoiceConfig.Opening, with the exact
//	     json key names.
//	CP2  VoiceInboundConfig{AnswerHoldMs, Personalized, KnownLines} +
//	     VoiceConfig.Inbound.
//	CP2  VoiceClipStoreConfig{MaxKeyed, EphemeralTTLMin} +
//	     VoiceConfig.ClipStore.
//	CP2  EmployeeLegConfig.OpeningLines ([]string) and the tri-state
//	     EmployeeLegConfig.Opening (*bool).
//	CP2  Zero value = legacy byte-identical: an absent block decodes to
//	     zero and the normalize pass mutates nothing, so the encoded
//	     VoiceConfig is unchanged.
//	CP2  Defaults materialize ONLY when Enabled: variants 3 (clamped
//	     1..5) and class "ephemeral"; budget_ms stays 0 (fire, never
//	     wait) and generate stays false.
//
// Ambiguity reported in the completion report: VoiceClipStoreConfig has
// no Enabled flag, so "defaults materialize only when enabled" has no
// carrier for it; the CP1 sentinels (0 -> 500 / 0 -> 1h) live in
// clipstore.SweepPolicy. This file therefore pins pass-through and the
// negative clamp only.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// openingGateJSON round-trips a value through JSON and returns the
// canonical key -> raw value map (the dual-tag check shape used by the
// existing voice schema tests).
func openingGateJSON(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal %T: %v", v, err)
	}
	return out
}

// openingGateHasKeys asserts each CP2 json key is present on the encoded
// value.
func openingGateHasKeys(t *testing.T, v any, keys ...string) {
	t.Helper()
	got := openingGateJSON(t, v)
	for _, k := range keys {
		if _, ok := got[k]; !ok {
			t.Errorf("%T encoded without json key %q (CP2)", v, k)
		}
	}
}

// TestVoiceOpeningDefaults pins F4/CP2 for the voice.opening block.
func TestVoiceOpeningDefaults(t *testing.T) {
	// 1. Zero value decodes from an empty object and stays zero.
	var zero VoiceOpeningConfig
	if err := json.Unmarshal([]byte(`{}`), &zero); err != nil {
		t.Fatalf("decode empty opening block: %v", err)
	}
	if zero.Enabled || zero.Generate || zero.Variants != 0 || zero.BudgetMs != 0 ||
		zero.Class != "" || len(zero.Lines) != 0 || len(zero.Branches) != 0 {
		t.Errorf("absent block decoded non-zero: %+v (CP2: zero value = legacy)", zero)
	}

	// 2. CP2 json key names.
	full := VoiceOpeningConfig{
		Enabled:  true,
		Lines:    []string{"Thanks for calling."},
		Branches: map[string][]string{"yes": {"Speaking."}},
		Generate: true,
		Variants: 2,
		BudgetMs: 250,
		Class:    "keyed",
	}
	openingGateHasKeys(t, full, "enabled", "lines", "branches", "generate", "variants", "budget_ms", "class")

	// 3. The block is reachable from VoiceConfig as .Opening.
	vc := openingGateJSON(t, VoiceConfig{})
	if _, ok := vc["opening"]; !ok {
		t.Error("VoiceConfig has no json \"opening\" key (CP2: VoiceConfig.Opening VoiceOpeningConfig)")
	}
	if _, ok := vc["inbound"]; !ok {
		t.Error("VoiceConfig has no json \"inbound\" key (CP2: VoiceConfig.Inbound VoiceInboundConfig)")
	}
	if _, ok := vc["clip_store"]; !ok {
		t.Error("VoiceConfig has no json \"clip_store\" key (CP2: VoiceConfig.ClipStore VoiceClipStoreConfig)")
	}

	// 4. Defaults materialize ONLY when enabled.
	disabled := VoiceConfig{}
	NormalizeVoiceAcousticDefaults(&disabled)
	if disabled.Opening.Variants != 0 || disabled.Opening.Class != "" {
		t.Errorf("disabled opening block materialized defaults: %+v (CP2: enabled gates the defaults)",
			disabled.Opening)
	}

	enabled := VoiceConfig{}
	enabled.Opening.Enabled = true
	NormalizeVoiceAcousticDefaults(&enabled)
	if enabled.Opening.Variants != 3 {
		t.Errorf("enabled variants default = %d, want 3 (CP2)", enabled.Opening.Variants)
	}
	if enabled.Opening.Class != "ephemeral" {
		t.Errorf("enabled class default = %q, want \"ephemeral\" (CP2)", enabled.Opening.Class)
	}
	if enabled.Opening.BudgetMs != 0 {
		t.Errorf("budget_ms default = %d, want 0 = fire, never wait (CP2)", enabled.Opening.BudgetMs)
	}
	if enabled.Opening.Generate {
		t.Error("generate default must stay false; compose runs only when Lines and Branches are empty (CP2)")
	}

	// 5. Variants clamp 1..5 (0 -> default 3).
	clamps := []struct {
		in   int
		want int
	}{{0, 3}, {-2, 1}, {1, 1}, {5, 5}, {9, 5}}
	for _, c := range clamps {
		v := VoiceConfig{}
		v.Opening.Enabled = true
		v.Opening.Variants = c.in
		NormalizeVoiceAcousticDefaults(&v)
		if v.Opening.Variants != c.want {
			t.Errorf("variants %d normalized to %d, want %d (CP2 clamp 1..5, 0 -> default 3)",
				c.in, v.Opening.Variants, c.want)
		}
	}

	// 6. The normalize pass is idempotent on the enabled shape.
	again := enabled
	NormalizeVoiceAcousticDefaults(&again)
	if !reflect.DeepEqual(again.Opening, enabled.Opening) {
		t.Errorf("normalize is not idempotent: %+v -> %+v", enabled.Opening, again.Opening)
	}
}

// TestVoiceOpeningAbsentBlockByteIdentical pins F4/CP2's zero-value rule:
// a config carrying none of the new keys encodes identically before and
// after the normalize pass (the flag-off golden test's unit half).
func TestVoiceOpeningAbsentBlockByteIdentical(t *testing.T) {
	var v VoiceConfig
	if err := json.Unmarshal([]byte(`{"tts_voice":"vivian","greeting":"Hello."}`), &v); err != nil {
		t.Fatalf("decode legacy voice config: %v", err)
	}
	before := openingGateJSON(t, v)
	NormalizeVoiceAcousticDefaults(&v)
	after := openingGateJSON(t, v)

	if !reflect.DeepEqual(before, after) {
		t.Fatalf("normalize changed a config with no opening/inbound/clip_store keys (CP2 zero-value rule)")
	}
	for _, k := range []string{"lines", "branches", "answer_hold_ms", "max_keyed"} {
		if raw, ok := after[k]; ok {
			t.Errorf("nested key %q leaked to the VoiceConfig root: %s", k, raw)
		}
	}
	// The new top-level blocks stay zero-valued.
	if v.Opening.Enabled || v.Opening.Variants != 0 || v.Inbound.AnswerHoldMs != 0 {
		t.Errorf("legacy config gained opening/inbound state: %+v / %+v", v.Opening, v.Inbound)
	}
}

// TestVoiceInboundDefaults pins F4/CP2 for voice.inbound.
func TestVoiceInboundDefaults(t *testing.T) {
	var zero VoiceInboundConfig
	if err := json.Unmarshal([]byte(`{}`), &zero); err != nil {
		t.Fatalf("decode empty inbound block: %v", err)
	}
	if zero.AnswerHoldMs != 0 || zero.Personalized || len(zero.KnownLines) != 0 {
		t.Errorf("absent inbound block decoded non-zero: %+v (CP2/Q1: hold 0 = answer immediately)", zero)
	}
	openingGateHasKeys(t, VoiceInboundConfig{}, "answer_hold_ms", "personalized_greeting", "known_caller_lines")

	v := VoiceConfig{}
	v.Inbound.AnswerHoldMs = 1500
	v.Inbound.Personalized = true
	v.Inbound.KnownLines = []string{"Hey {name}, thanks for calling."}
	NormalizeVoiceAcousticDefaults(&v)
	if v.Inbound.AnswerHoldMs != 1500 || !v.Inbound.Personalized || len(v.Inbound.KnownLines) != 1 {
		t.Errorf("normalize rewrote explicit inbound values: %+v (CP2: Q1 says opt-in per deployment)", v.Inbound)
	}
}

// TestVoiceClipStoreDefaults pins F4/CP2 for voice.clip_store.
func TestVoiceClipStoreDefaults(t *testing.T) {
	var zero VoiceClipStoreConfig
	if err := json.Unmarshal([]byte(`{}`), &zero); err != nil {
		t.Fatalf("decode empty clip_store block: %v", err)
	}
	if zero.MaxKeyed != 0 || zero.EphemeralTTLMin != 0 {
		t.Errorf("absent clip_store block decoded non-zero: %+v (CP2)", zero)
	}
	openingGateHasKeys(t, VoiceClipStoreConfig{}, "max_keyed", "ephemeral_ttl_min")

	v := VoiceConfig{}
	v.ClipStore.MaxKeyed = 120
	v.ClipStore.EphemeralTTLMin = 15
	NormalizeVoiceAcousticDefaults(&v)
	if v.ClipStore.MaxKeyed != 120 || v.ClipStore.EphemeralTTLMin != 15 {
		t.Errorf("normalize rewrote explicit clip_store values: %+v (CP2)", v.ClipStore)
	}

	// Negative values clamp to the 0 sentinel (CP1 owns the 0 -> 500 /
	// 0 -> 1h resolution); a negative cap is never a legal policy.
	neg := VoiceConfig{}
	neg.ClipStore.MaxKeyed = -5
	neg.ClipStore.EphemeralTTLMin = -30
	NormalizeVoiceAcousticDefaults(&neg)
	if neg.ClipStore.MaxKeyed < 0 || neg.ClipStore.EphemeralTTLMin < 0 {
		t.Errorf("negative clip_store values survived normalize: %+v", neg.ClipStore)
	}
}

// TestVoiceOpeningEmployeeLegFields pins CP2's per-employee ladder inputs:
// opening_lines (list) and the tri-state opening (*bool).
func TestVoiceOpeningEmployeeLegFields(t *testing.T) {
	row := EmployeeLegConfig{Employee: "emp-1", Leg: "phone"}
	if row.Opening != nil {
		t.Error("EmployeeLegConfig.Opening must default nil (tri-state: nil = inherit)")
	}
	openingGateHasKeys(t, row, "opening_lines", "opening")

	off := false
	row.OpeningLines = []string{"Ava here."}
	row.Opening = &off
	got := openingGateJSON(t, row)
	if !strings.Contains(string(got["opening"]), "false") {
		t.Errorf("explicit false lost its tri-state shape: %s (CP2)", got["opening"])
	}
	if !strings.Contains(string(got["opening_lines"]), "Ava here.") {
		t.Errorf("opening_lines did not encode: %s", got["opening_lines"])
	}

	ft := reflect.TypeOf(EmployeeLegConfig{})
	f, ok := ft.FieldByName("OpeningLines")
	if !ok {
		t.Fatal("missing symbol EmployeeLegConfig.OpeningLines (CP2)")
	}
	if f.Type.Kind() != reflect.Slice || f.Type.Elem().Kind() != reflect.String {
		t.Errorf("OpeningLines type = %s, want []string (CP2)", f.Type)
	}
}
