package tui

// haru_status_test.go - leaf 06 T1 tests: the haru status element
// renders all seven telemetry kinds at omni/CLI-line parity, keeps the
// lowercase UI rule, and pins the TUI/Dart string parity contract.

import (
	"os"
	"strings"
	"testing"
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
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("dart mirror missing haru line %q (TUI/GUI parity)", needle)
		}
	}
}
