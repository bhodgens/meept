// Package tui — haru_status.go renders the local haru voice leg's
// telemetry kinds as operator status lines (plan
// docs/plans/20261129-haru-voice-leg, leaf 06 T1).
//
// PARITY SHAPE: the hosted omni leg has no dedicated TUI widget — its
// operator surface is the per-call telemetry-line renderer family
// (cmd/meept/voice.go voiceEventRender for the CLI feed,
// ui/flutter_ui/lib/services/voice_service.dart voiceEventLine for the
// GUI feed). This file is the haru leg's member of that family: the
// same (kind, at, text, words, ms, reason) row shape, the same
// "HH:MM:SS <lowercase body>" line shape, and the same unknown-kind
// fallback. The Dart side mirrors these strings BYTE-EXACTLY — change
// a line here and change voiceEventLine in the same commit (the repo's
// TUI/GUI parity rule; the flutter test voice_events_subscription
// haru parity pin fails on drift). The two payload kinds (haru_said,
// stt_deaf — wave2 fix W2-A-5) render the same CLI lines and carry the
// same mirror strings.
//
// KIND SOURCES: the seven name-only kinds are emitted by the voice
// CHILD process (internal/voicechild/haru_leg.go, C4 discipline —
// names only, never text/paths/card material; the loopback addr is the
// one permitted surface and it is NOT re-exposed here). The two
// payload kinds ride the same child -> daemon frame channel
// (internal/voiceframe/frame.go EventHaruSaid / EventSttDeaf):
// haru_said carries the model's SPEECH TEXT — C4 governs engine
// internals, not the model's spoken words — and stt_deaf the last
// STT open error so a deaf call is never silent. They reach the child
// log ($MEEPT_HOME/voice/child.log) unconditionally and ride C1 frames
// to the daemon's per-call voice.local.events ring (bughunt 2026-11-30
// RG2-R1). The TUI consumes the ring through the voice session model's
// poll chain (models.VoiceSessionModel.PollHaruEvents — armed on a
// successful /voice start, paced at the CLI poller's 500 ms cadence);
// App.Update's models.VoiceHaruEventMsg case commits the row and the
// status bar renders it beside the live voice token (the RED-PROOF
// pin lives in haru_status_test.go). The GUI feed renders unknown
// kinds raw as a safety net.
//
// UI RULES AND DEVIATIONS (each documented per the repo rule):
//   - lowercase: every label is lowercase (repo UI rule).
//   - bubblezone: the repo rule names bubblezone for positioning, but
//     this tree runs the bubbletea v2 stack (charm.land/bubbletea/v2)
//     without the bubblezone dependency; interactive surfaces handle
//     tea.MouseClickMsg directly (modal.go). The existing status-bar
//     tokens (voice StatusLine, quota badges, acp counter) are plain
//     rendered strings — non-clickable by established shape. The haru
//     element is a member of that family, so it is a non-clickable
//     status render. No deviation from the live surface shapes.
//   - tableutil: sizing applies to bubbles/table viewports. The haru
//     element is a line renderer, not a table — there is no viewport
//     to size. The /voice list table (models/voice.go List) predates
//     this leaf and owns its own plain-string shape.
package tui

import "strings"

// haru telemetry kinds (leaf 04, CH5 — the seven name-only kind names
// are frozen; a rename on the child side must land here and in the
// Dart mirror together). HaruKindSaid / HaruKindSttDeaf are the two
// payload kinds (wave2 fix W2-A-5) from the same child -> daemon
// frame channel (internal/voiceframe/frame.go).
const (
	HaruKindAttached         = "haru_leg_attached"
	HaruKindDuckStart        = "haru_duck_start"
	HaruKindDuckEnd          = "haru_duck_end"
	HaruKindInjectDone       = "haru_inject_done"
	HaruKindDuckCapReengaged = "haru_duck_cap_reengaged"
	HaruKindResume           = "haru_resume"
	HaruKindPoolUnavailable  = "haru_pool_unavailable"
	HaruKindSaid             = "haru_said"
	HaruKindSttDeaf          = "stt_deaf"
)

// haruKindLabels is the lowercase label per kind. Labels describe what
// the operator needs to know (leg state), not the engine internals.
// The two payload kinds render the CLI's exact lines (see HaruEventLine)
// rather than table labels.
var haruKindLabels = map[string]string{
	HaruKindAttached:         "haru: leg attached",
	HaruKindDuckStart:        "haru: duck start (employee speaking)",
	HaruKindDuckEnd:          "haru: duck end",
	HaruKindInjectDone:       "haru: inject done",
	HaruKindDuckCapReengaged: "haru: duck cap hit, haru re-engaged",
	HaruKindResume:           "haru: resumed",
	HaruKindPoolUnavailable:  "haru: pool unavailable, call continues on cascade leg",
}

// HaruEventRow mirrors the voice.local.events wire row (rpc.VoiceCallEvent
// shape: seq/kind/at/text/words/ms/reason) so the haru renderer consumes
// the SAME row type every other voice kind renders from. At, Kind,
// Reason and (for haru_said) Text are read: the seven name-only haru
// kinds keep Text/Words/Ms empty on the wire (C4), while haru_said
// carries the model's spoken words and stt_deaf its close reason.
type HaruEventRow struct {
	Kind   string
	At     string
	Text   string
	Reason string
}

// haruClockStamp extracts HH:MM:SS from an RFC3339(Nano) stamp — the
// same convention as the CLI's clockStamp. A short/unparseable stamp
// passes through unchanged (future-proof).
func haruClockStamp(at string) string {
	if len(at) >= 19 {
		return at[11:19]
	}
	return at
}

// haruSaidTextOrMissing guarantees a said line always carries visible
// content — the same honest "(no text)" marker the CLI's
// saidTextOrMissing keeps for an old daemon or a truncated row.
func haruSaidTextOrMissing(text string) string {
	if strings.TrimSpace(text) == "" {
		return "(no text)"
	}
	return text
}

// HaruEventLine renders one haru telemetry event as the operator
// status line: "HH:MM:SS haru: <lowercase label>". haru_resume carries
// its close reason as a lowercase suffix when the emitter supplied one
// (the child logs reason= names: "inject done", "barge-in clear",
// "duck cap re-engage", "attach window expired"). The two payload
// kinds render the CLI's exact lines (voiceEventRender, cmd/meept/
// voice.go): haru_said "[haru] said: <text>" with the honest "(no
// text)" marker, and stt_deaf "STT UNAVAILABLE (deaf call): <reason>"
// with the CLI's default reason when the row omits one. Unknown kinds
// fall back to the raw kind — a future child-side kind never
// disappears silently (the same posture as voiceEventRender's default
// branch).
func HaruEventLine(ev HaruEventRow) string {
	at := haruClockStamp(ev.At)
	switch ev.Kind {
	case HaruKindSaid:
		// Haru's SELF-TEXT speech (additive attribution kind): rendered
		// with the [haru] speaker tag so the operator sees WHO spoke.
		return at + " [haru] said: " + haruSaidTextOrMissing(ev.Text)
	case HaruKindSttDeaf:
		// Permanent STT-stream failure: the call is DEAF (no heard/stt
		// lines will ever appear) — surface the reason instead of
		// silence. Lowercase the reason (repo UI rule) when it reads as
		// a plain error string.
		reason := ev.Reason
		if reason == "" {
			reason = "stt stream open permanently failed"
		}
		return at + " STT UNAVAILABLE (deaf call): " + strings.ToLower(reason)
	}
	label, ok := haruKindLabels[ev.Kind]
	if !ok {
		return at + " " + ev.Kind
	}
	if ev.Kind == HaruKindResume && ev.Reason != "" {
		return at + " " + label + " (" + strings.ToLower(ev.Reason) + ")"
	}
	return at + " " + label
}

// HaruStatusToken renders the status-bar token for a live call that
// rides the haru leg: the same "voice: <employee> (<leg>, call <id>)"
// shape the local session token uses, with the leg column naming the
// haru leg. The TUI consumes it from the /voice status snapshot once a
// wire row distinguishes haru calls; today it pins the exact token
// shape for that row (and is exercised by the tests).
func HaruStatusToken(employee, callID string) string {
	if employee == "" || callID == "" {
		return ""
	}
	return "voice: " + employee + " (local haru, call " + callID + ")"
}
