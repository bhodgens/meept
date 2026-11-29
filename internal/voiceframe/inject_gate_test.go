//go:build omni_director_pending

package voiceframe

// Gate tests for the omni inject/said/tool frame kinds (plan
// 20261128-voice-omni-leg, master.md C-O3 as amended by A8; gate owner
// 04-director-lane/00T). TESTS ONLY, RED against the not-yet-implemented
// symbols: the EventInject/EventSaid/EventToolCall/EventToolResponse
// consts and the Frame.Mode/TurnSeq/Final fields. The implementation
// leaves (04/01, 04/03) lift the build tag; do NOT edit these pins to
// make an implementation pass — the implementation must match the gate.
//
// Wire contract (C-O3 + A8):
//   {"call_id":"<ccid>","event":"inject","text":"<reply>","mode":"paraphrase","turn_seq":7}
//   {"call_id":"<ccid>","event":"said","text":"<hosted segment>","final":true}
//
// Both kinds ride the SAME C1 text socket under the additive-omitempty
// convention: an old child ignores an unknown event, an old daemon drops
// an unknown event silently, and every frame WITHOUT the new fields stays
// byte-identical (no mode/turn_seq/final keys on legacy lines).

import (
	"strings"
	"testing"
)

// TestOmniInjectFrameWire pins the inject frame: the event const value,
// the additive Mode/TurnSeq fields with their omitempty keys, and the
// byte-exact encoded line (C-O3).
func TestOmniInjectFrameWire(t *testing.T) {
	if EventInject != "inject" {
		t.Fatalf("EventInject = %q, want %q", EventInject, "inject")
	}
	f := Frame{
		CallID:  "cc1",
		Event:   EventInject,
		Text:    "The report is ready.",
		Mode:    "paraphrase",
		TurnSeq: 7,
	}
	line, err := EncodeFrame(f)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	want := `{"call_id":"cc1","event":"inject","text":"The report is ready.","mode":"paraphrase","turn_seq":7}` + "\n"
	if string(line) != want {
		t.Fatalf("inject line =\n%s\nwant\n%s", string(line), want)
	}

	// Round-trip: the child side decodes the same line back.
	got, err := DecodeFrame(line)
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if got.Event != EventInject || got.Text != f.Text || got.Mode != f.Mode || got.TurnSeq != f.TurnSeq {
		t.Fatalf("round-trip = %+v, want event/text/mode/turn_seq intact", got)
	}

	// verbatim mode rides the same key; value is the C-O1 wire string.
	f.Mode = "verbatim"
	line, err = EncodeFrame(f)
	if err != nil {
		t.Fatalf("EncodeFrame verbatim: %v", err)
	}
	if !strings.Contains(string(line), `"mode":"verbatim"`) {
		t.Fatalf("verbatim inject line missing mode key: %s", string(line))
	}
}

// TestOmniSaidFrameWire pins the A8 said frame: EventSaid const, Frame.Final
// as its final flag (json final,omitempty), and the byte-exact line for both
// the final and the mid-segment (final omitted) shapes.
func TestOmniSaidFrameWire(t *testing.T) {
	if EventSaid != "said" {
		t.Fatalf("EventSaid = %q, want %q", EventSaid, "said")
	}
	f := Frame{CallID: "cc1", Event: EventSaid, Text: "hosted segment", Final: true}
	line, err := EncodeFrame(f)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	want := `{"call_id":"cc1","event":"said","text":"hosted segment","final":true}` + "\n"
	if string(line) != want {
		t.Fatalf("said line =\n%s\nwant\n%s", string(line), want)
	}
	got, err := DecodeFrame(line)
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if got.Event != EventSaid || got.Text != f.Text || !got.Final {
		t.Fatalf("round-trip = %+v, want event/text/final intact", got)
	}

	// final:false is a mid-segment update: the key must be OMITTED, not
	// emitted as false (additive omitempty convention, C-O3).
	mid := Frame{CallID: "cc1", Event: EventSaid, Text: "partial"}
	line, err = EncodeFrame(mid)
	if err != nil {
		t.Fatalf("EncodeFrame mid: %v", err)
	}
	if strings.Contains(string(line), `"final"`) {
		t.Fatalf("mid-segment said line must omit final: %s", string(line))
	}
}

// TestOmniToolFrameKinds pins the C-O7 ToolCall route frame kinds: the
// child-relayed tool_call event and the daemon's tool_response reply, both
// additive kinds on the same socket (decode tolerance: unknown events never
// error, so an old daemon drops them silently).
func TestOmniToolFrameKinds(t *testing.T) {
	if EventToolCall != "tool_call" {
		t.Fatalf("EventToolCall = %q, want %q", EventToolCall, "tool_call")
	}
	if EventToolResponse != "tool_response" {
		t.Fatalf("EventToolResponse = %q, want %q", EventToolResponse, "tool_response")
	}
	for _, ev := range []string{EventToolCall, EventToolResponse} {
		f := Frame{CallID: "cc1", Event: ev, Text: "payload"}
		line, err := EncodeFrame(f)
		if err != nil {
			t.Fatalf("EncodeFrame %s: %v", ev, err)
		}
		got, err := DecodeFrame(line)
		if err != nil {
			t.Fatalf("DecodeFrame %s: %v", ev, err)
		}
		if got.Event != ev {
			t.Fatalf("round-trip event = %q, want %q", got.Event, ev)
		}
	}
}

// TestOmniFramesAbsentOnLegacy pins the additive-omitempty posture: a
// cascade say frame's line carries NO mode/turn_seq/final keys — legacy
// wire traffic is byte-identical (C-O3 back-compat clause).
func TestOmniFramesAbsentOnLegacy(t *testing.T) {
	last := true
	f := Frame{CallID: "cc1", Event: EventSay, Text: "hello", Last: &last}
	line, err := EncodeFrame(f)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	for _, key := range []string{`"mode"`, `"turn_seq"`, `"final"`} {
		if strings.Contains(string(line), key) {
			t.Fatalf("legacy say line carries %s: %s", key, string(line))
		}
	}
}
