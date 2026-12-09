package session

import (
	"strings"
	"testing"
)

// Pins for the shared origin validation helper (bughunt 2026-12-08 D, F1):
// unknown origin values are REJECTED at every accepting surface (CLI
// --origin, HTTP ?origin=, RPC session.list origin_any), while the empty
// string stays valid — it is the documented legacy/unstamped bucket (C1).

func TestValidOrigin(t *testing.T) {
	if !ValidOrigin("") {
		t.Error("empty string must be valid: it is the legacy bucket")
	}
	for _, o := range []string{"tui", "cli", "gui", "voice", "employee", "agent", "mcp", "telegram", "daemon"} {
		if !ValidOrigin(o) {
			t.Errorf("ValidOrigin(%q) = false, want true (enum member)", o)
		}
	}
	for _, o := range []string{"TUI", "web", "browser", " cli", "tui ", "unknown"} {
		if ValidOrigin(o) {
			t.Errorf("ValidOrigin(%q) = true, want false (not in enum)", o)
		}
	}
}

func TestValidateOrigins(t *testing.T) {
	if err := ValidateOrigins(nil); err != nil {
		t.Errorf("nil list = no filter, must be valid: %v", err)
	}
	if err := ValidateOrigins([]string{}); err != nil {
		t.Errorf("empty list = no filter, must be valid: %v", err)
	}
	if err := ValidateOrigins([]string{"tui", "cli"}); err != nil {
		t.Errorf("valid members rejected: %v", err)
	}
	if err := ValidateOrigins([]string{""}); err != nil {
		t.Errorf("legacy empty bucket must remain a legal allow-list entry: %v", err)
	}
	err := ValidateOrigins([]string{"tui", "nonsense"})
	if err == nil {
		t.Fatal("unknown origin must ERROR, not pass silently")
	}
	if !strings.Contains(err.Error(), "nonsense") || !strings.Contains(err.Error(), "valid origins") {
		t.Errorf("error must name the bad value and the valid set, got: %v", err)
	}
}

func TestSplitOriginQuery(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{"tui,cli", []string{"tui", "cli"}},
		{" voice ", []string{"voice"}},
		{"tui,,cli", []string{"tui", "cli"}},
		{"", nil},
		{",,", nil},
	}
	for _, tc := range cases {
		got := SplitOriginQuery(tc.raw)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("SplitOriginQuery(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
