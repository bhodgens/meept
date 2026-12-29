package tui

// omni_status_test.go — F5/M25 pins (bughunt 2026-12-11 omni-leg
// audit): the omni degrade kind renders the parity-pinned status line,
// keeps the lowercase UI rule, falls back raw for unknown kinds, and
// the TUI/Dart string-parity contract holds (the haru_status_test.go
// 148-169 pattern: this test greps the Dart mirror file — removing the
// Dart string makes it FAIL, the red-proof).

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tui/models"
)

// The omni_leg_closed line renders the exact CLI/TUI parity string.
func TestOmniEventLineLegClosed(t *testing.T) {
	line := OmniEventLine(OmniEventRow{Kind: OmniKindLegClosed, At: "2026-12-11T10:01:02Z"})
	want := "10:01:02 omni: leg closed, call continues on cascade"
	if line != want {
		t.Fatalf("leg-closed line = %q, want %q", line, want)
	}
	if line != strings.ToLower(line) {
		t.Fatalf("omni line not lowercase (UI rule): %q", line)
	}
}

// A supplied reason replaces the label tail, lowercased.
func TestOmniEventLineLegClosedReason(t *testing.T) {
	line := OmniEventLine(OmniEventRow{
		Kind: OmniKindLegClosed, At: "2026-12-11T10:02:03Z", Reason: "Session Closed by Vendor",
	})
	want := "10:02:03 omni: leg closed (session closed by vendor)"
	if line != want {
		t.Fatalf("reason line = %q, want %q", line, want)
	}
	if strings.Contains(line, "(),") {
		t.Fatalf("reason line keeps the orphaned label tail: %q", line)
	}
}

// An unknown future kind renders the raw kind (never disappears
// silently — the HaruEventLine posture).
func TestOmniEventLineUnknownKind(t *testing.T) {
	line := OmniEventLine(OmniEventRow{Kind: "omni_future_kind", At: "2026-12-11T10:00:00Z"})
	if !strings.Contains(line, "omni_future_kind") {
		t.Fatalf("unknown kind line lost the raw kind: %q", line)
	}
}

// IsOmniStatusKind classifies exactly the omni family.
func TestIsOmniStatusKind(t *testing.T) {
	if !IsOmniStatusKind(OmniKindLegClosed) {
		t.Fatal("omni_leg_closed not an omni status kind")
	}
	if IsOmniStatusKind(HaruKindAttached) || IsOmniStatusKind("heard") {
		t.Fatal("haru/loop kinds misclassified as omni")
	}
}

// The models-side status path arms for the omni kind (same gate the
// haru kinds ride: ApplyHaruEvent commits the row so renderStatusBar
// draws it through the app.go dispatch). RED-PROOF: reverting the
// tuiOmniKindLegClosed whitelist entry (models/voice.go) drops the row
// at ApplyHaruEvent's early return, so HaruEventRow stays nil and this
// fails; the models-side poll-gate pin lives in
// internal/tui/models/voice_test.go (TestVoiceModelPollDeliversOmniLegClosed).
func TestVoiceModelStatusPathArmsOmniLegClosed(t *testing.T) {
	m := models.NewVoiceSessionModel(nil)
	m.ApplyHaruEvent(models.VoiceHaruEventMsg{
		Kind: "omni_leg_closed", At: "2026-12-11T10:00:01Z", Reason: "session closed by vendor",
	})
	row := m.HaruEventRow()
	if row == nil || row.Kind != "omni_leg_closed" {
		t.Fatalf("omni_leg_closed never armed the status row (whitelist reverted?): %+v", row)
	}
	// The app render dispatch picks the omni family for this kind.
	if !IsOmniStatusKind(row.Kind) {
		t.Fatal("app.go dispatch would render the omni row through the haru family")
	}
	if got := OmniEventLine(OmniEventRow{Kind: row.Kind, At: row.At, Reason: row.Reason}); got !=
		"10:00:01 omni: leg closed (session closed by vendor)" {
		t.Fatalf("status row render = %q", got)
	}
	// A non-omni kind never claims the omni family.
	if IsOmniStatusKind("haru_leg_attached") {
		t.Fatal("haru kind misrouted to the omni renderer")
	}
}

// Update-path pin (the haru_status_test.go T3 pattern): a
// models.VoiceHaruEventMsg for the omni kind delivered to the REAL
// App.Update path commits the row, and the render dispatch produces the
// omni parity line. RED-PROOF: removing the App.Update case leaves
// HaruEventRow nil forever, so the degrade never surfaces in the TUI.
func TestAppOmniLegClosedRendersThroughUpdatePath(t *testing.T) {
	app := createTestApp()
	app.voice = models.NewVoiceSessionModel(nil)

	app.Update(models.VoiceHaruEventMsg{Kind: "omni_leg_closed", At: "2026-12-11T10:01:02Z"})

	row := app.voice.HaruEventRow()
	if row == nil || row.Kind != "omni_leg_closed" {
		t.Fatalf("Update(VoiceHaruEventMsg) did not commit the omni row (case removed?): %+v", row)
	}
	if got := OmniEventLine(OmniEventRow{Kind: row.Kind, At: row.At, Reason: row.Reason}); got !=
		"10:01:02 omni: leg closed, call continues on cascade" {
		t.Fatalf("omni row render = %q, want the parity-pinned degrade line", got)
	}
}

// The parity contract: the strings OmniEventLine renders must appear
// VERBATIM in the Dart voiceEventLine mirror. RED-PROOF: deleting the
// 'omni: leg closed' string from voice_service.dart fails this test —
// the TUI/GUI surfaces cannot silently diverge (the
// TestHaruLineDartParitySource pattern).
func TestOmniLineDartParitySource(t *testing.T) {
	src, err := readRepoFile("ui/flutter_ui/lib/services/voice_service.dart")
	if err != nil {
		t.Skipf("dart mirror not present in this tree: %v", err)
	}
	for _, needle := range []string{
		"omni: leg closed, call continues on cascade",
		"omni: leg closed (",
		"'omni_leg_closed'",
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("dart mirror missing omni line %q (TUI/GUI parity)", needle)
		}
	}
	// And the shared renderer the CLI feed delegates to carries the same
	// strings (tri-surface parity). delta-audit D-7 moved the CLI's
	// renderer into internal/voicetelemetry so the TUI and the CLI cannot
	// drift; the CLI's voiceEventRender is now a one-line delegate.
	cli, err := readRepoFile("internal/voicetelemetry/line.go")
	if err != nil {
		t.Skipf("cli renderer not present: %v", err)
	}
	for _, needle := range []string{
		`omni: leg closed, call continues on cascade`,
		` omni: leg closed (`,
	} {
		if !strings.Contains(cli, needle) {
			t.Errorf("CLI renderer missing omni line %q (tri-surface parity)", needle)
		}
	}
}
