//go:build supervisor_fleet_pending

// TEST-GATE ONLY (plans/20261202-refusal-supervisor/03-fleet-surfaces/
// 00T-gate-tests.md, T3 TUI supervisor status element). RED by design
// until the UI-parity implementation leaf lands: the compile failure
// must name the UNDEFINED TUI symbol (supervisorStatusLine), never a
// syntax error. Inert in the default build — the implementing leaf's
// sanctioned diff lifts exactly this tag line (repo pitfall 22a).
//
// R9 parity: this file's fixture map is the SAME fixture the Dart
// test (ui/flutter_ui/test/supervisor_gate_test.dart) renders. The
// C-RS5 payload rides the existing agent.model_escalated topic =>
// WS agent_progress; the element reads payload["supervisor_category"]
// and renders "supervisor: <category>" — lowercase text, clickable
// (bubblezone id present), no new bus topic strings.
//
// bubblezone note (repo convention, haru_status.go:31-37): this tree
// runs bubbletea v2 WITHOUT the bubblezone dependency — clickability
// is expressed as a stable zone id the interactive surface registers,
// so the gate pins the ZONE ID CONTRACT (non-empty, stable,
// lowercase) rather than a bubblezone API call.
package tui

import (
	"encoding/json"
	"strings"
	"testing"
)

// supervisorParityFixture is THE shared C-RS5 payload fixture: the
// SAME map the Dart test consumes verbatim (parity proof at test
// level, leaf review checklist). Keys mirror the escalation payload
// produced by handleRefusal/ApplyEscalation plus the additive
// supervisor_category key (supervisor_actions.go:138).
var supervisorParityFixture = map[string]any{
	"supervisor_category": "soft_decline",
	"reason":              "refusal_fallback",
	"from_model":          "classifier",
	"to_model":            "fb-model",
	"fix_loops":           1,
}

// fleetFixtureJSON is the fixture serialized for the Dart side; the
// Dart test embeds this exact JSON so the two suites cannot drift.
const fleetFixtureJSON = `{"supervisor_category":"soft_decline","reason":"refusal_fallback","from_model":"classifier","to_model":"fb-model","fix_loops":1}`

// TestSupervisorStatus is 00T T3: the TUI supervisor status element.
func TestSupervisorStatus(t *testing.T) {
	t.Run("renders-category-lowercase", func(t *testing.T) {
		line := supervisorStatusLine(supervisorParityFixture)
		want := "supervisor: soft_decline"
		if line != want {
			t.Fatalf("supervisorStatusLine(fixture) = %q, want %q", line, want)
		}
		if line != strings.ToLower(line) {
			t.Errorf("element text must be lowercase (repo UI rule): %q", line)
		}
	})

	t.Run("fixture-decodes-to-parity-json", func(t *testing.T) {
		// Parity proof at test level: the Go fixture and the embedded
		// Dart fixture decode to identical maps, so both suites render
		// from ONE payload.
		goDecoded, err := json.Marshal(supervisorParityFixture)
		if err != nil {
			t.Fatal(err)
		}
		var goMap, dartMap map[string]any
		if err := json.Unmarshal(goDecoded, &goMap); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(fleetFixtureJSON), &dartMap); err != nil {
			t.Fatal(err)
		}
		if len(goMap) != len(dartMap) {
			t.Fatalf("fixture drift: Go %v vs Dart %v", goMap, dartMap)
		}
		for k, v := range goMap {
			if dartMap[k] != v {
				t.Errorf("fixture drift at key %q: Go %v vs Dart %v", k, v, dartMap[k])
			}
		}
	})

	t.Run("missing-category-renders-off", func(t *testing.T) {
		// Unknown state: a non-supervisor escalation payload (no
		// supervisor_category key) renders the off shape — the element
		// never panics on absent state (voice_opening_status precedent).
		line := supervisorStatusLine(map[string]any{"reason": "fix_loops_exhausted"})
		if line != "supervisor: off" {
			t.Fatalf("absent category = %q, want %q", line, "supervisor: off")
		}
	})

	t.Run("uppercase-category-lowercased", func(t *testing.T) {
		line := supervisorStatusLine(map[string]any{"supervisor_category": "Soft_Decline"})
		if line != "supervisor: soft_decline" {
			t.Fatalf("uppercase category = %q, want %q", line, "supervisor: soft_decline")
		}
	})

	t.Run("clickable-zone-id-contract", func(t *testing.T) {
		// Clickable (bubblezone id present): the zone id is stable,
		// lowercase, and derived from the SAME fixture — the
		// interactive surface registers clicks against it.
		zone := supervisorStatusZoneID(supervisorParityFixture)
		if strings.TrimSpace(zone) == "" {
			t.Fatal("zone id must be non-empty (clickable element)")
		}
		if zone != strings.ToLower(zone) {
			t.Errorf("zone id must be lowercase: %q", zone)
		}
		if zone != supervisorStatusZoneID(supervisorParityFixture) {
			t.Error("zone id must be stable across calls (click routing depends on it)")
		}
	})

	t.Run("no-new-bus-topics", func(t *testing.T) {
		// Self-verification checklist row: the element consumes the
		// EXISTING agent_progress lane — no new topic string may
		// appear in the element source.
		src, err := readRepoFile("internal/tui/supervisor_status.go")
		if err != nil {
			t.Fatalf("supervisor_status.go must exist (impl leaf): %v", err)
		}
		for _, banned := range []string{"agent.supervisor", "supervisor.status"} {
			if strings.Contains(src, "\""+banned+"\"") {
				t.Errorf("element source must not introduce bus topic %q", banned)
			}
		}
		if !strings.Contains(src, "supervisor_category") {
			t.Error("element source must read the supervisor_category payload key (C-RS5)")
		}
	})
}
