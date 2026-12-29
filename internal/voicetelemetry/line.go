// Package voicetelemetry renders ONE voice.local.events ring row as the
// operator telemetry line: "HH:MM:SS <lowercase body>".
//
// It is the single implementation behind the two Go surfaces — the CLI feed
// (cmd/meept voiceEventRender) and the TUI status bar
// (internal/tui VoiceTelemetryLine, delta-audit D-7) — so the strings cannot
// drift between them. The Flutter GUI mirrors these strings BYTE-EXACTLY in
// ui/flutter_ui/lib/services/voice_service.dart voiceEventLine (the repo's
// TUI/GUI parity rule); change a line here and change the Dart mirror in the
// same commit.
//
// The renderer is pure: no I/O, no clock, no state. Unknown kinds render the
// raw kind so a future daemon-side kind never disappears silently.
package voicetelemetry

import (
	"strconv"
	"strings"
)

// Row mirrors the voice.local.events wire row (rpc.VoiceCallEvent shape:
// seq/kind/at/text/words/ms/reason) plus the additive speaker attribution.
// The name-only haru/omni kinds keep Text/Words/Ms empty by contract (C4).
type Row struct {
	Kind   string
	At     string
	Text   string
	Words  int
	Ms     int64
	Reason string
	// Source is the additive speaker/voice attribution (said rows: clip |
	// qwen3 | qwen3/<voice_id>). Old daemons omit it; the zero value keeps
	// the plain "said:" render.
	Source string
}

// ClockStamp extracts HH:MM:SS from an RFC3339(Nano) telemetry stamp. A
// short/unparseable stamp passes through unchanged (future-proof).
func ClockStamp(at string) string {
	if len(at) >= 19 {
		return at[11:19]
	}
	return at
}

// SaidTextOrMissing guarantees a said line always carries visible content.
// The daemon populates said.Text (internal/voice/talkloop.go), but an old
// daemon or a truncated row must never render as a bare "said" with no text.
func SaidTextOrMissing(text string) string {
	if strings.TrimSpace(text) == "" {
		return "(no text)"
	}
	return text
}

// LowerReasonOr renders a telemetry reason in the repo's lowercase UI style
// (the same rule the omni_leg_closed / haru_resume branches apply inline),
// falling back to fallback when the emitter sent no reason — an old daemon's
// row must never render an empty "( )" tail.
func LowerReasonOr(reason, fallback string) string {
	if strings.TrimSpace(reason) == "" {
		return fallback
	}
	return strings.ToLower(reason)
}

// Line turns one telemetry row into the operator line body (pure,
// unit-tested): what the CLI prints after its "[side employee] " prefix and
// what the TUI renders in its status bar. A said row is SEND time (events.go: At is when the talk loop
// handed the sentence to the child, before it played); the speaker clock
// supplies the separate PLAYED edge. Unknown kinds render the raw kind so
// a future daemon-side kind never disappears silently.
func Line(ev Row) string {
	at := ClockStamp(ev.At)
	switch ev.Kind {
	case "heard":
		return at + " heard: " + ev.Text
	case "prompt_dispatch":
		return at + " thinking (" + itoa(ev.Words) + " words): " + ev.Text
	case "turn_final":
		return at + " replied (" + itoa(ev.Words) + " words, " + itoa64(ev.Ms) + "ms)"
	case "stt_final":
		return at + " stt: " + SaidTextOrMissing(ev.Text) + " (" + itoa64(ev.Ms) + "ms)"
	case "model_final":
		return at + " model: " + SaidTextOrMissing(ev.Text) + " (" + itoa64(ev.Ms) + "ms)"
	case "voice_play":
		// Say-send edge. The real played edge is printed separately by
		// speakerClock.noteOn as "speaker on (played)"; the gap between
		// these two stamps is the user-visible say-to-speaker delay.
		return at + " voice: " + SaidTextOrMissing(ev.Text) + " (sent, " + itoa64(ev.Ms) + "ms)"
	case "said":
		// The daemon populates said.Text; never let an empty/truncated row
		// render as a bare "said" with no content (the operator regression).
		// Speaker attribution (additive): Source names the VOICE that
		// spoke — "said (clip):" for a pre-rendered-clip line,
		// "said (qwen3):" / "said (qwen3/vc_ce7d47c6):" for live synth.
		// An old daemon's row has Source "" and keeps the plain shape.
		if ev.Source != "" {
			return at + " said (" + ev.Source + "): " + SaidTextOrMissing(ev.Text)
		}
		return at + " said: " + SaidTextOrMissing(ev.Text)
	case "barge_in":
		return at + " >> barge-in"
	case "call_ended":
		return at + " call ended: " + ev.Reason
	case "silence_deferred":
		if ev.Reason == "caller" {
			return at + " silence held (caller speaking)"
		}
		return at + " silence deferred (agent audio playing, x" + ev.Reason + ")"
	case "prompt_held":
		return at + " held (peer speaking): " + ev.Text
	case "prompt_released":
		return at + " released: " + ev.Text
	case "prompt_dropped":
		return at + " dropped (" + ev.Reason + "): " + ev.Text
	case "floor_released":
		// Link turn-taking C-14: the floor moved to the peer. The reason
		// names the edge that released it — the holder's played-drain
		// ("drained") or the bounded fallback margin ("margin").
		return at + " floor released (" + LowerReasonOr(ev.Reason, "unknown") + ")"
	case "floor_watchdog":
		// The deferred-chain watchdog fired: the holder never produced
		// its next terminal edge, so the release bypassed the chain
		// guard and the busy gate. Reason is the watchdog marker itself,
		// so the line says WHY instead of repeating it.
		return at + " floor released (watchdog: holder chain hung)"
	case "floor_release_deferred":
		// HOLDER CHAINING: the release edge landed while the holder had
		// already re-dispatched its next sub-turn, so the peer's park
		// stays parked for the holder's next quiet-final release.
		return at + " floor release deferred (" + LowerReasonOr(ev.Reason, "chain") + "): holder chained"
	case "park_flush_released":
		// A park deferred by T-HR5 finally flushed on a proven edge.
		return at + " park flush released (" + LowerReasonOr(ev.Reason, "drained") + ")"
	case "park_flush_deferred":
		// Hard serialization deferred the peer's flushed prompt: the
		// release's audio truth was unproven, so the park waits.
		return at + " park flush deferred (" + LowerReasonOr(ev.Reason, "unproven audio") + "): waiting on a proven drain"
	case "margin_rearmed":
		// The fallback margin fire found the holder's tail still
		// audible and re-armed once instead of cutting it (hold stays
		// bounded at 2x margin).
		return at + " margin re-armed (tail still audible)"
	case "backchannel_softened":
		// #130/#143 soften: a SHORT parked backchannel prompt rides the
		// holder's next proven drained release instead of flushing into
		// unproven chain audio. Reason = the release that softened it.
		return at + " backchannel softened (" + LowerReasonOr(ev.Reason, "short prompt") + "): short prompt held"
	case "backchannel_dropped":
		// #129 T-HR6 guard drop: a short final arrived while the peer
		// held the floor, so it was dropped at the guard — never parked,
		// never flushed. Name what was lost.
		return at + " backchannel dropped (" + LowerReasonOr(ev.Reason, "peer holds floor") + "): short prompt"
	case "haru_leg_attached":
		return at + " haru: leg attached"
	case "haru_duck_start":
		return at + " haru: duck start (employee speaking)"
	case "haru_duck_end":
		return at + " haru: duck end"
	case "haru_inject_done":
		return at + " haru: inject done"
	case "haru_duck_cap_reengaged":
		return at + " haru: duck cap hit, haru re-engaged"
	case "haru_resume":
		if ev.Reason != "" {
			return at + " haru: resumed (" + strings.ToLower(ev.Reason) + ")"
		}
		return at + " haru: resumed"
	case "haru_pool_unavailable":
		return at + " haru: pool unavailable, call continues on cascade leg"
	case "omni_leg_closed":
		// Omni leg degrade (bughunt 2026-12-11 F5/M25): the hosted
		// session reached terminal close mid-call; the call continues on
		// the cascade fallback. Parity strings: internal/tui/omni_status.go
		// + the Dart voiceEventLine mirror. A reason the emitter supplied
		// replaces the label tail (lowercase, repo UI rule).
		if ev.Reason != "" {
			return at + " omni: leg closed (" + strings.ToLower(ev.Reason) + ")"
		}
		return at + " omni: leg closed, call continues on cascade"
	case "haru_said":
		// Haru's SELF-TEXT speech (additive attribution kind): rendered
		// with the [haru] speaker tag so the operator sees WHO spoke.
		// Empty text keeps the honest "(no text)" marker, same as said.
		return at + " [haru] said: " + SaidTextOrMissing(ev.Text)
	case "stt_deaf":
		// Permanent STT-stream failure: the call is DEAF (no heard/stt
		// lines will ever appear) — surface the reason instead of
		// silence. Lowercase the reason (repo UI rule) when it reads as
		// a plain error string.
		reason := ev.Reason
		if reason == "" {
			reason = "stt stream open permanently failed"
		}
		return at + " STT UNAVAILABLE (deaf call): " + strings.ToLower(reason)
	case "echo_dropped":
		// One STT final was dropped as a suspected agent echo (false-
		// rejection visibility): the caller SPOKE and the child's echo
		// gate swallowed it. Name what was lost so the operator knows
		// the silence is the guard, not deafness — and can rephrase.
		if ev.Text != "" {
			return at + " heard (dropped as agent-echo guard): " + ev.Text
		}
		return at + " heard (dropped as agent-echo guard)"
	default:
		return at + " " + ev.Kind
	}
}

func itoa(n int) string     { return strconv.Itoa(n) }
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }
