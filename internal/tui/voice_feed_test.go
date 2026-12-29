// voice_feed_test.go — the delta-audit D-7 pins: every voice.local.events
// ring kind reaches the TUI status bar, and the TUI's non-family lines are
// the CLI feed's own strings (one renderer, no drift).
package tui

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/voicetelemetry"
)

// voiceFeedFakeRPC serves one open + one events round-trip: the exact
// surface the TUI's poll chain calls.
type voiceFeedFakeRPC struct {
	eventsRaw json.RawMessage
}

func (f *voiceFeedFakeRPC) IsConnected() bool { return true }

func (f *voiceFeedFakeRPC) Call(method string, params any) (json.RawMessage, error) {
	switch method {
	case "voice.local.open":
		return json.RawMessage(`{"call_id":"call-1","in_path":"","out_path":""}`), nil
	case "voice.local.events":
		return f.eventsRaw, nil
	}
	return json.RawMessage(`{}`), nil
}

// harvestVoiceMsgs flattens the tea.BatchMsg/tea.Cmd tree the poll returns
// into the messages Update would receive.
func harvestVoiceMsgs(t *testing.T, msg tea.Msg) []models.VoiceHaruEventMsg {
	t.Helper()
	var out []models.VoiceHaruEventMsg
	var walk func(tea.Msg)
	walk = func(m tea.Msg) {
		switch v := m.(type) {
		case tea.BatchMsg:
			for _, cmd := range v {
				walk(cmd())
			}
		case tea.Cmd:
			walk(v())
		case models.VoiceHaruEventMsg:
			out = append(out, v)
		}
	}
	walk(msg)
	return out
}

// The D-7 pin, end to end: a ring carrying "heard" + "turn_final" (neither
// of them a haru/omni kind) rides the poll chain into the real App.Update
// and renders in the status bar, exactly as the GUI's feed shows it.
//
// RED-PROOF: restoring the `if !isHaruVoiceEventKind(ev.Kind) { continue }`
// filter in models.PollHaruEvents delivers zero rows here and the bar never
// prints the turn line.
func TestAppRendersNonHaruTelemetryKinds(t *testing.T) {
	rpc := &voiceFeedFakeRPC{eventsRaw: json.RawMessage(`{
		"call_id": "call-1",
		"found": true,
		"cursor": 2,
		"events": [
			{"seq": 1, "kind": "heard", "at": "2026-12-28T10:00:00Z", "text": "book me a table"},
			{"seq": 2, "kind": "turn_final", "at": "2026-12-28T10:00:01Z", "words": 7, "ms": 812}
		]
	}`)}

	app := createTestApp()
	// A wide bar so the status zones do not clip the chip (TUI-C1: the
	// middle hint zone truncates first at narrow widths).
	app.width = 200
	app.voice = models.NewVoiceSessionModel(rpc)
	if err := app.voice.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}

	before := app.renderStatusBar()
	if strings.Contains(before, "replied (") {
		t.Fatalf("status bar renders a turn line before any event: %q", before)
	}

	msgs := harvestVoiceMsgs(t, app.voice.PollHaruEvents())
	if len(msgs) != 2 {
		t.Fatalf("poll delivered %d ring rows, want 2 (non-haru kinds dropped?)", len(msgs))
	}
	for _, m := range msgs {
		app.Update(m)
	}

	row := app.voice.HaruEventRow()
	if row == nil || row.Kind != "turn_final" {
		t.Fatalf("the last ring row never reached the model: %+v", row)
	}

	bar := stripANSIForInventory(app.renderStatusBar())
	if !strings.Contains(bar, "10:00:01 replied (7 words, 812ms)") {
		t.Fatalf("status bar missing the turn_final line (kind filter or render dispatch back?): %q", bar)
	}

	// A subsequent long row is clipped to the chip budget but keeps the
	// parity prefix (chips are never truncated downstream, so the budget
	// lives in voiceTelemetryChip).
	long := models.VoiceHaruEventMsg{
		Kind: "heard",
		At:   "2026-12-28T10:00:02Z",
		Text: strings.Repeat("very long caller sentence ", 8),
	}
	app.Update(long)
	bar = stripANSIForInventory(app.renderStatusBar())
	if !strings.Contains(bar, "heard: very long caller sentence") {
		t.Fatalf("status bar missing the heard line: %q", bar)
	}
	chip := voiceTelemetryChip(long)
	if ansi.StringWidth(chip) > voiceTelemetryChipCells {
		t.Fatalf("telemetry chip width = %d cells, want <= %d", ansi.StringWidth(chip), voiceTelemetryChipCells)
	}
	if ansi.StringWidth(chip) >= ansi.StringWidth(VoiceTelemetryLine(long)) {
		t.Fatalf("a long row must be clipped, chip %q vs line %q", chip, VoiceTelemetryLine(long))
	}
}

// The three renderers cannot disagree: every haru/omni family kind renders
// the SAME string through the family renderer the status bar dispatches to
// and through the shared CLI renderer (delta-audit D-7 moved the CLI's
// implementation into internal/voicetelemetry).
func TestVoiceTelemetryLineMatchesFamilyRenderers(t *testing.T) {
	at := "2026-12-28T10:00:00Z"
	for _, kind := range []string{
		HaruKindAttached, HaruKindDuckStart, HaruKindDuckEnd, HaruKindInjectDone,
		HaruKindDuckCapReengaged, HaruKindPoolUnavailable,
		OmniKindLegClosed,
	} {
		msg := models.VoiceHaruEventMsg{Kind: kind, At: at}
		shared := voicetelemetry.Line(voicetelemetry.Row{Kind: kind, At: at})
		dispatched := VoiceTelemetryLine(msg)
		if dispatched != shared {
			t.Errorf("%s: dispatched %q, shared renderer %q (family renderer drifted)", kind, dispatched, shared)
		}
	}
	// The payload kinds carry Text/Reason through both paths.
	for _, tc := range []models.VoiceHaruEventMsg{
		{Kind: HaruKindSaid, At: at, Text: "hey! hi!"},
		{Kind: HaruKindSttDeaf, At: at, Reason: "Dial TCP: Refused"},
		{Kind: HaruKindResume, At: at, Reason: "Barge-In Clear"},
		{Kind: OmniKindLegClosed, At: at, Reason: "Session Closed"},
	} {
		shared := voicetelemetry.Line(voicetelemetry.Row{
			Kind: tc.Kind, At: tc.At, Text: tc.Text, Reason: tc.Reason,
		})
		if got := VoiceTelemetryLine(tc); got != shared {
			t.Errorf("%s: dispatched %q, shared renderer %q", tc.Kind, got, shared)
		}
	}
}

// An unknown (future) ring kind still renders its raw name in the status
// bar — the future-proof posture the CLI feed and the GUI mirror share.
func TestVoiceTelemetryLineUnknownKindRendersRaw(t *testing.T) {
	if got := VoiceTelemetryLine(models.VoiceHaruEventMsg{
		Kind: "voice_future_kind", At: "2026-12-28T10:00:00Z",
	}); got != "10:00:00 voice_future_kind" {
		t.Fatalf("unknown kind render = %q, want the raw-kind fallback", got)
	}
}

// The parity manifest documents this surface (delta-audit D-7: the GUI's
// per-call telemetry feed had no inventory row at all). RED-PROOF: deleting
// the deviations entry leaves $0 here and the audit trail goes dark.
func TestParityVoiceTelemetryDocumented(t *testing.T) {
	inv := loadGUIInventory(t)
	just, ok := inv.Deviations["status:voice telemetry"]
	if !ok {
		t.Fatalf("gui_inventory.json has no \"status:voice telemetry\" deviations entry — " +
			"document the feed's shape on both surfaces")
	}
	if strings.TrimSpace(just) == "" {
		t.Fatal("\"status:voice telemetry\" deviation is empty — the justification is the point")
	}
	for _, needle := range []string{"heard", "turn_final", "status bar"} {
		if !strings.Contains(just, needle) {
			t.Errorf("deviation entry does not mention %q; it must name the kinds and the TUI shape", needle)
		}
	}
	// And the GUI page the manifest describes still exists.
	if _, err := readRepoFile("ui/flutter_ui/lib/features/voice/voice_page.dart"); err != nil {
		t.Errorf("GUI voice page missing: %v", err)
	}
}
