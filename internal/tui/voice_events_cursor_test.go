package tui

// voice_events_cursor_test.go - TUI/GUI parity pin for the
// voice.local.events REQUEST shape (bughunt finding D-2: the Flutter
// telemetry poll advanced a cursor it never transmitted, so every poll
// re-read the whole ring while the TUI sent it).
//
// The wire contract lives in internal/rpc/voice_local.go handleEvents
// (`Cursor uint64 `json:"cursor"``, zero value = "from the beginning",
// result cursor seeded from the request so a poll with nothing new
// echoes it). This file's PollHaruEvents sends `"cursor": cursor`; the
// pins below hold the Dart client to the same key and the same
// no-cursor-at-zero rule, and hold the Dart suite to actually asserting
// both.

import (
	"strings"
	"testing"
)

// TestVoiceEventsCursorRequestShape pins the TUI's own request shape
// against the daemon handler's argument struct, so a rename on either Go
// side fails here rather than on the wire.
func TestVoiceEventsCursorRequestShape(t *testing.T) {
	tuiSrc, err := readRepoFile("internal/tui/models/voice.go")
	if err != nil {
		t.Fatalf("read tui voice model: %v", err)
	}
	for _, needle := range []string{
		`rpc.Call("voice.local.events", map[string]any{`,
		`"call_id": callID,`,
		`"cursor":  cursor,`,
	} {
		if !strings.Contains(tuiSrc, needle) {
			t.Errorf("TUI events poll missing %q", needle)
		}
	}

	rpcSrc, err := readRepoFile("internal/rpc/voice_local.go")
	if err != nil {
		t.Fatalf("read rpc voice_local: %v", err)
	}
	for _, needle := range []string{
		`Cursor uint64 ` + "`json:\"cursor\"`",
		`res := VoiceLocalEventsResult{CallID: req.CallID, Events: []VoiceCallEvent{}, Cursor: req.Cursor}`,
	} {
		if !strings.Contains(rpcSrc, needle) {
			t.Errorf("daemon voice.local.events handler missing %q", needle)
		}
	}
}

// TestVoiceEventsCursorDartParitySource is the TUI/GUI parity pin for
// finding D-2 over source (Go cannot run the Dart client in a unit
// test, the same posture as the opening-status and haru parity pins).
// A missing Dart mirror skips.
func TestVoiceEventsCursorDartParitySource(t *testing.T) {
	src, err := readRepoFile("ui/flutter_ui/lib/services/voice_service.dart")
	if err != nil {
		t.Skipf("dart mirror not present in this tree: %v", err)
	}
	// go -> dart: the client sends the same key, only when non-zero (a
	// first poll stays byte-identical), and the poller threads the
	// cursor it advanced.
	for _, needle := range []string{
		`if (cursor != null && cursor > 0) 'cursor': cursor,`,
		`.events(callId, cursor: _cursor == 0 ? null : _cursor, limit: limit)`,
		`if (result.cursor > _cursor) _cursor = result.cursor;`,
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("dart mirror missing %q (TUI/GUI parity, finding D-2)", needle)
		}
	}

	dartTest, err := readRepoFile("ui/flutter_ui/test/services/voice_service_test.dart")
	if err != nil {
		t.Skipf("dart service test not present in this tree: %v", err)
	}
	for _, want := range []string{
		`containsKey('cursor'), isFalse`,
		`{'call_id': 'c1', 'cursor': 7}`,
	} {
		if !strings.Contains(dartTest, want) {
			t.Errorf("dart service test missing expectation %q (finding D-2)", want)
		}
	}

	dartSubTest, err := readRepoFile("ui/flutter_ui/test/services/voice_events_subscription_test.dart")
	if err != nil {
		t.Skipf("dart subscription test not present in this tree: %v", err)
	}
	for _, want := range []string{
		"pin 1: the first poll sends NO cursor",
		"pin 2: the next poll carries the cursor the response carried",
		"pin 3: switching the call id starts from NO cursor",
		"pin 4: a response WITHOUT a cursor never rewinds the poller",
	} {
		if !strings.Contains(dartSubTest, want) {
			t.Errorf("dart subscription test missing pin %q (finding D-2)", want)
		}
	}
}
