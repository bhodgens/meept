// Package tui — voice_feed.go renders ANY local-voice telemetry ring kind
// for the status bar (delta-audit D-7).
//
// The gap this closes: the GUI renders every voice.local.events kind
// (ui/flutter_ui/lib/services/voice_service.dart voiceEventLine builds one
// row per event and the voice page lists them), the CLI feed renders every
// kind (cmd/meept voiceEventRender), but the TUI poll dropped every
// non-haru kind — so a TUI operator on a live call saw no "heard",
// "said", "replied", barge-in, floor/park or degrade line at all.
//
// ONE IMPLEMENTATION: the non-family kinds render through
// internal/voicetelemetry.Line, the SAME function the CLI feed calls, so
// the two Go surfaces cannot drift. The haru and omni families keep their
// dedicated renderers (haru_status.go / omni_status.go) because the Dart
// mirror and the Go<->Dart parity pins are byte-for-byte tied to those
// strings; TestVoiceTelemetryLineMatchesFamilyRenderers pins the family
// renderers to the shared one so the three cannot disagree either.
//
// The status bar has one telemetry slot, not a scrolling feed: it shows the
// LAST ring row. Long rows (a "heard: <sentence>") are clipped to
// voiceTelemetryChipCells so the never-truncated chip zone stays usable;
// the clip is a display budget, the line itself is the parity string.
package tui

import (
	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/voicetelemetry"
)

// voiceTelemetryChipCells is the status bar's budget for the telemetry
// chip. Chips are never truncated (statusChips), so the cap lives here —
// every other chip is a short token.
const voiceTelemetryChipCells = 72

// IsHaruStatusKind reports whether a ring kind belongs to the haru status
// family (rendered through HaruEventLine rather than the shared renderer):
// the seven name-only engine kinds plus the two payload kinds.
func IsHaruStatusKind(kind string) bool {
	if _, ok := haruKindLabels[kind]; ok {
		return true
	}
	return kind == HaruKindSaid || kind == HaruKindSttDeaf
}

// VoiceTelemetryLine renders one ring row as its operator line, dispatching
// by family: omni -> OmniEventLine, haru -> HaruEventLine, everything else
// -> voicetelemetry.Line (the CLI feed's own renderer). Unknown kinds render
// the raw kind, the future-proof posture all three renderers share.
func VoiceTelemetryLine(m models.VoiceHaruEventMsg) string {
	if IsOmniStatusKind(m.Kind) {
		return OmniEventLine(OmniEventRow{Kind: m.Kind, At: m.At, Reason: m.Reason})
	}
	if IsHaruStatusKind(m.Kind) {
		return HaruEventLine(HaruEventRow{
			Kind:   m.Kind,
			At:     m.At,
			Text:   m.Text,
			Reason: m.Reason,
		})
	}
	return voicetelemetry.Line(voicetelemetry.Row{
		Kind:   m.Kind,
		At:     m.At,
		Text:   m.Text,
		Words:  m.Words,
		Ms:     m.Ms,
		Reason: m.Reason,
		Source: m.Source,
	})
}

// voiceTelemetryChip is the status-bar form of [VoiceTelemetryLine]: the
// same line, clipped to the chip budget (see voiceTelemetryChipCells).
func voiceTelemetryChip(m models.VoiceHaruEventMsg) string {
	return truncateCells(VoiceTelemetryLine(m), voiceTelemetryChipCells)
}

// voiceTelemetryGapChip is the short gap token appended to the status chips
// when a poll envelope reported truncated=true (E-18): the daemon evicted
// ring rows before the poller read them. The CLI prints the longer
// "telemetry backlog truncated (poller fell behind; rows were lost)" note
// for the same condition; this is its chip-sized form.
const voiceTelemetryGapChip = "voice: gap (rows lost)"
