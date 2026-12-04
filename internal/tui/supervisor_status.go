// Package tui — supervisor_status.go renders the supervisor escalation
// status element in the agents surfaces (refusal-supervisor plan,
// 03-fleet-surfaces leaf 02 UI parity).
//
// Wire: bus topic "agent.model_escalated" (internal/agent/
// verification_escalation.go TopicAgentModelEscalated) → WS type
// "agent_progress" → EventStreamDataMsg (app.go) → the existing
// agent_progress consumer path. The element reads ONLY existing
// payload keys — the additive "supervisor_category" key (C-RS5,
// source-keyed in internal/agent/supervisor_actions.go handleRefusal)
// plus "agent_id" for zone routing. NO new WS fields, NO new bus
// topic strings.
//
// Parity: SupervisorStatusLine here is byte-matched to
// supervisorStatusLine in
// ui/flutter_ui/lib/features/agents/supervisor_status.dart — the SAME
// C-RS5 payload fixture renders the SAME text on both surfaces (the
// gate fixture fleetFixtureJSON / supervisorParityFixtureJson pins
// this at test level). Do not change the strings without updating the
// GUI side.
//
// UI RULES AND DEVIATIONS (each documented per the repo rule):
//   - lowercase: the element text is always lowercase (repo UI rule);
//     a server-supplied category is lowercased defensively at render,
//     semantics stay server-owned (no client-side remapping).
//   - bubblezone: the repo rule names bubblezone for positioning, but
//     this tree runs the bubbletea v2 stack (charm.land/bubbletea/v2)
//     without the bubblezone dependency; clickability is expressed as
//     a stable zone id the interactive surface registers — the same
//     convention haru_status.go documents. The zone id is derived
//     deterministically from the payload (agent_id + category), never
//     from wall-clock or randomness, so click routing is stable.
//   - tableutil: sizing applies to bubbles/table viewports. The
//     supervisor element is a line/status token, not a table — there
//     is no viewport to size (voice_opening_status /
//     haru_status.go precedent).
package tui

import (
	"strings"
)

// SupervisorStatusOff is the element text rendered when a payload
// carries NO supervisor_category key: a plain (non-supervisor)
// escalation renders exactly as today — the element shows the off
// shape and adds no new output for those events.
const SupervisorStatusOff = "supervisor: off"

// supervisorStatusLine renders the supervisor status element text from
// a C-RS5 escalation payload map: "supervisor: <category>" ONLY when
// the payload carries the additive supervisor_category key; the off
// shape otherwise. The category is lowercased defensively — the text
// is always lowercase (repo UI rule) while the server owns semantics
// (no remapping, no client-side category tables).
//
// Byte-match contract: this is the exact string the Dart mirror
// (ui/flutter_ui/lib/features/agents/supervisor_status.dart
// supervisorStatusLine) renders for the same payload.
func supervisorStatusLine(payload map[string]any) string {
	cat, _ := payload["supervisor_category"].(string)
	if strings.TrimSpace(cat) == "" {
		return SupervisorStatusOff
	}
	return "supervisor: " + strings.ToLower(cat)
}

// supervisorStatusZoneID derives the stable clickable zone id for the
// supervisor element from the SAME payload: lowercase, non-empty,
// deterministic (pure function of the payload — click routing depends
// on stability). The agent_id scopes the zone to the affected agent's
// row; a payload without agent_id still yields a valid zone id so the
// element never loses clickability on partial payloads.
//
// bubbletea v2 has NO bubblezone dependency (documented convention,
// haru_status.go); this id is the clickability contract the
// interactive surface registers against.
func supervisorStatusZoneID(payload map[string]any) string {
	agentID, _ := payload["agent_id"].(string)
	cat, _ := payload["supervisor_category"].(string)
	zone := "supervisor-" + strings.ToLower(strings.TrimSpace(agentID)) + "-" + strings.ToLower(strings.TrimSpace(cat))
	return zone
}

// supervisorStatusPresent reports whether the element should render at
// all: ONLY when the payload carries a supervisor_category key. This
// is the T1 gate — non-supervisor escalations keep the existing
// render path byte-identical (T2 regression row).
func supervisorStatusPresent(payload map[string]any) bool {
	cat, _ := payload["supervisor_category"].(string)
	return strings.TrimSpace(cat) != ""
}
