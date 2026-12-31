package tui

// voice_stop_chip_test.go - bughunt wave 1 (2026-12-31) status-bar pins:
// E-11 (the call_ended line renders after /voice stop instead of being
// swallowed with the call) and E-18 (a truncated events envelope renders a
// short gap token in the chip zone).

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/tui/models"
)

// voiceStopChipRPC serves open/end/events for the stop-chip pins: the events
// answer holds the tail row the daemon appends during teardown (call_ended).
type voiceStopChipRPC struct {
	eventsRaw json.RawMessage
}

func (f *voiceStopChipRPC) IsConnected() bool { return true }

func (f *voiceStopChipRPC) Call(method string, params any) (json.RawMessage, error) {
	switch method {
	case "voice.local.open":
		return json.RawMessage(`{"call_id":"call-1","in_path":"","out_path":""}`), nil
	case "voice.local.end":
		return json.RawMessage(`{"ok":true}`), nil
	case "voice.local.events":
		return f.eventsRaw, nil
	}
	return json.RawMessage(`{}`), nil
}

// E-11: after Stop the call state is gone (StatusLine empty) but the
// telemetry chip still renders the call_ended row the tail drain committed.
func TestStatusBarRendersCallEndedAfterVoiceStop(t *testing.T) {
	rpc := &voiceStopChipRPC{eventsRaw: json.RawMessage(`{
		"call_id": "call-1",
		"found": true,
		"cursor": 6,
		"events": [
			{"seq": 6, "kind": "call_ended", "at": "2026-12-30T10:00:05Z", "reason": "user"}
		]
	}`)}
	app := createTestApp()
	app.width = 200
	app.voice = models.NewVoiceSessionModel(rpc)
	if err := app.voice.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	if err := app.voice.Stop(); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if line := app.voice.StatusLine(); line != "" {
		t.Fatalf("StatusLine after stop = %q, want empty", line)
	}
	bar := stripANSIForInventory(app.renderStatusBar())
	if !strings.Contains(bar, "10:00:05 call ended: user") {
		t.Fatalf("status bar missing the call-ended line after /voice stop: %q", bar)
	}
}

// E-18: a truncated events envelope surfaces a short gap token in the chip
// zone (the CLI prints a longer note for the same condition).
func TestStatusBarRendersVoiceGapChipOnTruncated(t *testing.T) {
	rpc := &voiceStopChipRPC{eventsRaw: json.RawMessage(`{
		"call_id": "call-1",
		"found": true,
		"cursor": 9,
		"truncated": true,
		"events": [
			{"seq": 9, "kind": "heard", "at": "2026-12-30T10:00:09Z", "text": "after the gap"}
		]
	}`)}
	app := createTestApp()
	app.width = 200
	app.voice = models.NewVoiceSessionModel(rpc)
	if err := app.voice.Start("eve", ""); err != nil {
		t.Fatalf("Start(eve) = %v", err)
	}
	msgs := harvestVoiceMsgs(t, app.voice.PollHaruEvents())
	for _, m := range msgs {
		app.Update(m)
	}
	bar := stripANSIForInventory(app.renderStatusBar())
	if !strings.Contains(bar, voiceTelemetryGapChip) {
		t.Fatalf("status bar missing the voice gap token %q after a truncated envelope: %q", voiceTelemetryGapChip, bar)
	}
}
