// Package tui — omni_status.go renders the hosted omni voice leg's
// degrade telemetry kinds as operator status lines (bughunt
// 2026-12-11 omni-leg audit F5/M25). It is the omni member of the
// same renderer family as haru_status.go: the same (kind, at, reason)
// row shape, the same "HH:MM:SS <lowercase body>" line shape, and the
// same unknown-kind fallback.
//
// PARITY SHAPE: the strings here are mirrored BYTE-EXACTLY by the CLI
// renderer (voiceEventRender, cmd/meept/voice.go) and the GUI renderer
// (voiceEventLine, ui/flutter_ui/lib/services/voice_service.dart).
// Change a line here and change both mirrors in the same commit; the
// parity pins live in omni_status_test.go (Go side greps the Dart
// file, the haru_status_test.go 148-169 pattern) and in
// voice_events_subscription_test.dart (Dart side asserts the exact
// rendered line). RED-PROOF: removing the Dart string fails the Go
// parity test; removing the Go string fails the Dart test.
//
// KIND SOURCES: omni_leg_closed is the additive child -> daemon frame
// (F1 emits it when the hosted session reaches terminal EventClosed
// mid-call; the call continues on the cascade fallback — the operator
// must SEE the degrade instead of reading child.log). The daemon
// classifies it onto the per-call voice.local.events ring
// (internal/daemon/voice_wiring.go routeFrame). C4 discipline: names
// only, never text/paths/card material; a reason the emitter supplies
// rides the Reason field lowercased.
package tui

import "strings"

// OmniKindLegClosed is the frozen wire kind name for the hosted omni
// leg's terminal close (M25). A rename must land here, in the daemon
// routeFrame case, in cmd/meept/voice.go, and in the Dart mirror
// together.
const OmniKindLegClosed = "omni_leg_closed"

// omniKindLabels is the lowercase label per omni telemetry kind.
// Like the haru family, labels describe what the operator needs to
// know (leg state), not the engine internals.
var omniKindLabels = map[string]string{
	OmniKindLegClosed: "omni: leg closed, call continues on cascade",
}

// OmniEventRow mirrors the voice.local.events wire row (same shape as
// HaruEventRow). At, Kind and Reason are read: omni kinds keep Text
// empty on the ring (C4 name-only discipline).
type OmniEventRow struct {
	Kind   string
	At     string
	Reason string
}

// OmniEventLine renders one omni telemetry event as the operator status
// line: "HH:MM:SS omni: <lowercase label>". A kind carrying an emitter
// reason (none shipped today; forward-compatible like haru_resume)
// renders it as a lowercase suffix instead of the default label tail.
// Unknown kinds fall back to the raw kind — a future child-side kind
// never disappears silently (the same posture as HaruEventLine).
func OmniEventLine(ev OmniEventRow) string {
	at := haruClockStamp(ev.At)
	label, ok := omniKindLabels[ev.Kind]
	if !ok {
		return at + " " + ev.Kind
	}
	if ev.Reason != "" {
		// Replace the ", call continues..." tail with the concrete
		// reason when the emitter supplied one: the operator learns WHY
		// the hosted leg died, not just that it did.
		base := label
		if i := strings.Index(base, ","); i > 0 {
			base = base[:i]
		}
		return at + " " + base + " (" + strings.ToLower(ev.Reason) + ")"
	}
	return at + " " + label
}

// IsOmniStatusKind reports whether a ring kind belongs to the omni
// status family (rendered through OmniEventLine rather than
// HaruEventLine).
func IsOmniStatusKind(kind string) bool {
	_, ok := omniKindLabels[kind]
	return ok
}
