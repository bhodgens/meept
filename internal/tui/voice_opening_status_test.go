package tui

// voice_opening_status_test.go - leaf 10 tests for the opening-lane /
// inbound-hold status element: the enabled and disabled shapes, hold 0
// and hold positive, every clip class value (persistent, keyed,
// ephemeral, empty), the lowercase rule, and the TUI/Dart string
// parity contract.

import (
	"strings"
	"testing"
)

// TestVoiceOpeningStatusView is the table the Dart test mirrors: every
// row's want string appears verbatim in
// ui/flutter_ui/test/services/voice_opening_status_test.dart, so the
// two surfaces cannot drift silently.
func TestVoiceOpeningStatusView(t *testing.T) {
	tests := []struct {
		name string
		in   OpeningStatusInput
		want string
	}{
		{
			name: "disabled renders off",
			in:   OpeningStatusInput{Enabled: false, Cached: 3, Total: 3, HoldMs: 350, Class: "ephemeral"},
			want: "opening: off",
		},
		{
			name: "zero input renders off",
			in:   OpeningStatusInput{},
			want: "opening: off",
		},
		{
			name: "enabled hold zero persistent",
			in:   OpeningStatusInput{Enabled: true, Cached: 1, Total: 1, HoldMs: 0, Class: "persistent"},
			want: "opening: cached 1/1 · hold 0ms · class persistent",
		},
		{
			name: "enabled hold positive keyed",
			in:   OpeningStatusInput{Enabled: true, Cached: 2, Total: 3, HoldMs: 350, Class: "keyed"},
			want: "opening: cached 2/3 · hold 350ms · class keyed",
		},
		{
			name: "enabled hold positive ephemeral",
			in:   OpeningStatusInput{Enabled: true, Cached: 3, Total: 3, HoldMs: 1200, Class: "ephemeral"},
			want: "opening: cached 3/3 · hold 1200ms · class ephemeral",
		},
		{
			name: "empty class resolves to keyed",
			in:   OpeningStatusInput{Enabled: true, Cached: 0, Total: 0, HoldMs: 500, Class: ""},
			want: "opening: cached 0/0 · hold 500ms · class keyed",
		},
		{
			name: "uppercase class is lowercased",
			in:   OpeningStatusInput{Enabled: true, Cached: 1, Total: 2, HoldMs: 40, Class: "Ephemeral"},
			want: "opening: cached 1/2 · hold 40ms · class ephemeral",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := VoiceOpeningStatusView(tt.in); got != tt.want {
				t.Fatalf("VoiceOpeningStatusView(%+v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestVoiceOpeningStatusViewLowercase pins the repo UI rule: displayed
// text is lowercase, and the separator is a middle dot, not an em-dash.
func TestVoiceOpeningStatusViewLowercase(t *testing.T) {
	for _, class := range []string{"persistent", "keyed", "ephemeral", ""} {
		line := VoiceOpeningStatusView(OpeningStatusInput{
			Enabled: true, Cached: 1, Total: 1, HoldMs: 120, Class: class,
		})
		if line != strings.ToLower(line) {
			t.Errorf("class %q line is not lowercase (UI rule): %q", class, line)
		}
		if strings.Contains(line, "—") || strings.Contains(line, "\u2014") {
			t.Errorf("class %q line contains an em-dash: %q", class, line)
		}
	}
	if off := VoiceOpeningStatusView(OpeningStatusInput{}); off != "opening: off" {
		t.Fatalf("zero input = %q, want %q", off, "opening: off")
	}
}

// TestVoiceOpeningStatusFieldOrder pins the contract's field order and
// labels: cached <n>/<m> first, then hold <ms>ms, then class <class>.
func TestVoiceOpeningStatusFieldOrder(t *testing.T) {
	line := VoiceOpeningStatusView(OpeningStatusInput{
		Enabled: true, Cached: 2, Total: 3, HoldMs: 350, Class: "keyed",
	})
	idx := func(s string) int { return strings.Index(line, s) }
	cached, hold, class := idx("cached 2/3"), idx("hold 350ms"), idx("class keyed")
	if cached < 0 || hold < 0 || class < 0 {
		t.Fatalf("line missing a labeled segment: %q", line)
	}
	if !(cached < hold && hold < class) {
		t.Fatalf("field order drifted (cached=%d hold=%d class=%d): %q", cached, hold, class, line)
	}
}

// TestVoiceOpeningStatusDartParitySource is the TUI/GUI parity pin.
//
// Go cannot invoke the Dart runtime from a unit test, so parity is
// asserted by source:
//   - go -> dart: the Dart mirror's format template must carry the same
//     labels, order, and separator, and the Dart test must assert the
//     exact literal lines this package renders (the shared table above).
//   - dart -> go: those same literals are the Dart test's expectations,
//     so a change to either side's wording fails one of the two suites.
//
// A missing Dart mirror skips (the same posture as the haru parity
// test): the Go element is still covered by the table above.
func TestVoiceOpeningStatusDartParitySource(t *testing.T) {
	src, err := readRepoFile("ui/flutter_ui/lib/services/voice_service.dart")
	if err != nil {
		t.Skipf("dart mirror not present in this tree: %v", err)
	}
	// The Dart function name and its exact template (field order,
	// labels, separator) must match this file's renderer.
	for _, needle := range []string{
		"String voiceOpeningStatusLine(",
		"'opening: cached $cached/$total · hold ${holdMs}ms · class $resolved'",
		"'opening: off'",
	} {
		if !strings.Contains(src, needle) {
			t.Errorf("dart mirror missing %q (TUI/GUI parity)", needle)
		}
	}

	dartTest, err := readRepoFile("ui/flutter_ui/test/services/voice_opening_status_test.dart")
	if err != nil {
		t.Skipf("dart parity test not present in this tree: %v", err)
	}
	// dart -> go: every literal this package renders for the shared
	// inputs is pinned as an expectation on the Dart side.
	for _, want := range []string{
		"opening: off",
		"opening: cached 1/1 · hold 0ms · class persistent",
		"opening: cached 2/3 · hold 350ms · class keyed",
		"opening: cached 3/3 · hold 1200ms · class ephemeral",
		"opening: cached 0/0 · hold 500ms · class keyed",
	} {
		if !strings.Contains(dartTest, want) {
			t.Errorf("dart parity test missing expectation %q (TUI/GUI parity)", want)
		}
	}
}
