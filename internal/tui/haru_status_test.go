package tui

// haru_status_test.go - leaf 06 T1 tests: the haru status element
// renders the seven telemetry kinds plus the two payload kinds
// (haru_said, stt_deaf — wave2 fix W2-A-5) at omni/CLI-line parity,
// keeps the lowercase UI rule, and pins the TUI/Dart string parity
// contract.

import (
	"os"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tui/models"
)

// readRepoFile reads a file relative to the package dir (the repo
// root is two levels up from internal/tui).
func readRepoFile(rel string) (string, error) {
	b, err := os.ReadFile("../../" + rel)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// T1: every CH5 telemetry kind renders a status line (no kind falls
// through to the raw-kind fallback).
func TestHaruEventLineCoversAllKinds(t *testing.T) {
	kinds := []string{
		HaruKindAttached,
		HaruKindDuckStart,
		HaruKindDuckEnd,
		HaruKindInjectDone,
		HaruKindDuckCapReengaged,
		HaruKindResume,
		HaruKindPoolUnavailable,
	}
	for _, kind := range kinds {
		line := HaruEventLine(HaruEventRow{Kind: kind, At: "2026-11-29T10:00:00Z"})
		if strings.Contains(line, kind) {
			t.Errorf("kind %q rendered as the raw fallback (no label registered): %q", kind, line)
		}
		if !strings.HasPrefix(line, "10:00:00 ") {
			t.Errorf("kind %q line missing HH:MM:SS stamp: %q", kind, line)
		}
	}
}

// T1: the line shape matches the CLI/omni renderer family —
// "HH:MM:SS <lowercase body>".
func TestHaruEventLineShapeParity(t *testing.T) {
	line := HaruEventLine(HaruEventRow{Kind: HaruKindAttached, At: "2026-11-29T10:01:02Z"})
	want := "10:01:02 haru: leg attached"
	if line != want {
		t.Fatalf("attached line = %q, want %q", line, want)
	}
}

// T1: repo UI rule — every label is lowercase.
func TestHaruEventLineLowercase(t *testing.T) {
	kinds := []string{
		HaruKindAttached, HaruKindDuckStart, HaruKindDuckEnd,
		HaruKindInjectDone, HaruKindDuckCapReengaged, HaruKindResume,
		HaruKindPoolUnavailable,
	}
	for _, kind := range kinds {
		line := HaruEventLine(HaruEventRow{Kind: kind, At: "2026-11-29T10:00:00Z"})
		if line != strings.ToLower(line) {
			t.Errorf("kind %q line is not lowercase (UI rule): %q", kind, line)
		}
	}
}

// T1: haru_resume renders its close reason as a lowercase suffix (the
// child logs reason= names; the display never hides which lane ended
// the window).
func TestHaruEventLineResumeReason(t *testing.T) {
	line := HaruEventLine(HaruEventRow{
		Kind: HaruKindResume, At: "2026-11-29T10:02:03Z", Reason: "barge-in clear",
	})
	want := "10:02:03 haru: resumed (barge-in clear)"
	if line != want {
		t.Fatalf("resume line = %q, want %q", line, want)
	}
	// No reason: bare label.
	bare := HaruEventLine(HaruEventRow{Kind: HaruKindResume, At: "2026-11-29T10:02:03Z"})
	if strings.Contains(bare, "()") {
		t.Fatalf("bare resume line carries empty parens: %q", bare)
	}
}

// T1: an unknown future kind renders the raw kind (never disappears
// silently — voiceEventRender default-branch parity).
func TestHaruEventLineUnknownKind(t *testing.T) {
	line := HaruEventLine(HaruEventRow{Kind: "haru_future_kind", At: "2026-11-29T10:00:00Z"})
	if !strings.Contains(line, "haru_future_kind") {
		t.Fatalf("unknown kind line lost the raw kind: %q", line)
	}
}

// T1: a short/unparseable stamp passes through (clockStamp parity).
func TestHaruEventLineShortStamp(t *testing.T) {
	line := HaruEventLine(HaruEventRow{Kind: HaruKindDuckStart, At: "t0"})
	if !strings.HasPrefix(line, "t0 ") {
		t.Fatalf("short stamp not passed through: %q", line)
	}
}

// T1: the status-bar token shape pins the eventual wire row render.
func TestHaruStatusTokenShape(t *testing.T) {
	tok := HaruStatusToken("eve", "call-9")
	if tok != "voice: eve (local haru, call call-9)" {
		t.Fatalf("token = %q", tok)
	}
	if HaruStatusToken("", "call-9") != "" || HaruStatusToken("eve", "") != "" {
		t.Fatal("empty employee or call id must render the empty token")
	}
}

// T1: the two payload kinds (haru_said, stt_deaf — wave2 fix W2-A-5)
// render the CLI's exact lines. stt_deaf is THE operator surface for a
// deaf call: without the TUI whitelist extension the status path never
// arms and this line never renders (the models-side red-proof pin).
func TestHaruEventLinePayloadKinds(t *testing.T) {
	said := HaruEventLine(HaruEventRow{Kind: HaruKindSaid, At: "2026-11-29T10:03:04Z", Text: "hey! hi!"})
	if want := "10:03:04 [haru] said: hey! hi!"; said != want {
		t.Fatalf("haru_said line = %q, want %q (CLI parity)", said, want)
	}
	// Empty text keeps the honest "(no text)" marker (saidTextOrMissing
	// parity with the CLI renderer).
	empty := HaruEventLine(HaruEventRow{Kind: HaruKindSaid, At: "2026-11-29T10:03:04Z"})
	if want := "10:03:04 [haru] said: (no text)"; empty != want {
		t.Fatalf("empty-text haru_said line = %q, want %q", empty, want)
	}
	deaf := HaruEventLine(HaruEventRow{Kind: HaruKindSttDeaf, At: "2026-11-29T10:04:05Z", Reason: "Dial TCP: Connect Refused"})
	if want := "10:04:05 STT UNAVAILABLE (deaf call): dial tcp: connect refused"; deaf != want {
		t.Fatalf("stt_deaf line = %q, want %q (CLI parity, lowercased reason)", deaf, want)
	}
	// A reason-less stt_deaf row renders the CLI's default reason —
	// never a bare label with no why.
	bare := HaruEventLine(HaruEventRow{Kind: HaruKindSttDeaf, At: "2026-11-29T10:04:05Z"})
	if want := "10:04:05 STT UNAVAILABLE (deaf call): stt stream open permanently failed"; bare != want {
		t.Fatalf("bare stt_deaf line = %q, want %q (default reason)", bare, want)
	}
}

// T1: the Dart mirror parity contract — the strings this file renders
// must appear verbatim in the GUI's voiceEventLine haru cases. This
// pin fails on drift so the surfaces cannot silently diverge.
func TestHaruLineDartParitySource(t *testing.T) {
	src, err := readRepoFile("ui/flutter_ui/lib/services/voice_service.dart")
	if err != nil {
		t.Skipf("dart mirror not present in this tree: %v", err)
	}
	for _, needle := range []string{
		"haru: leg attached",
		"haru: duck start (employee speaking)",
		"haru: duck end",
		"haru: inject done",
		"haru: duck cap hit, haru re-engaged",
		"haru: resumed",
		"haru: pool unavailable, call continues on cascade leg",
		// The two payload kinds ride the same mirror (wave2 W2-A-5).
		"[haru] said: ",
		"STT UNAVAILABLE (deaf call): ",
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("dart mirror missing haru line %q (TUI/GUI parity)", needle)
		}
	}
}

// T3 wiring pin (bughunt 2026-11-30 H14c residual): a
// models.VoiceHaruEventMsg delivered to the REAL App.Update path arms
// the voice model's haru row, and a live session's renderStatusBar
// then renders the HaruEventLine for it. RED-PROOF: removing the
// models.VoiceHaruEventMsg case from app.go leaves HaruEventRow nil
// forever, so no haru row renders even though the ring carries the
// events — this test fails.
func TestAppHaruEventRowRendersThroughUpdatePath(t *testing.T) {
	app := createTestApp()
	app.voice = models.NewVoiceSessionModel(nil)

	// Before any event: no haru element in the status bar.
	before := app.renderStatusBar()
	if strings.Contains(before, "haru: leg attached") {
		t.Fatalf("status bar renders a haru row before any event: %q", before)
	}

	// A haru_leg_attached ring row arrives through the real Update
	// path (the exact route the poll chain delivers it by).
	app.Update(models.VoiceHaruEventMsg{Kind: "haru_leg_attached", At: "2026-11-29T10:01:02Z"})

	row := app.voice.HaruEventRow()
	if row == nil || row.Kind != "haru_leg_attached" {
		t.Fatalf("Update(VoiceHaruEventMsg) did not commit the haru row (case removed?): %+v", row)
	}

	// With the session state armed (the model is idle here, so the
	// status bar itself stays quiet — the row only renders beside a
	// live voice token), assert the render through the same helper the
	// status bar calls. The StatusLine-gated render shape is pinned by
	// the models-side attach test (TestVoiceModelApplyHaruAttach...).
	if got := HaruEventLine(HaruEventRow{Kind: row.Kind, At: row.At}); got != "10:01:02 haru: leg attached" {
		t.Fatalf("haru row render = %q, want the parity-pinned attach line", got)
	}
}
