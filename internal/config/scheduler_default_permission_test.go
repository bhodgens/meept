package config

// C6 default_permission knob pins (leaf 03-unattended-perms/01): plain
// string enum with zero-value = no-knob resolution (master A1 R13 — the
// knob never retro-applies; it only reads out at delivery time).

import "testing"

func TestSchedulerDefaultPermission(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"full", "full"},
		{"workspace-write", "workspace-write"},
		{"read-only", "read-only"},
		// Anything outside the enum is ignored — a typo in the config
		// must not smuggle an unknown posture to the handler.
		{"sudo-mode", ""},
		{"Read-Only", ""},
		{" read-only", ""},
	}
	for _, tc := range cases {
		c := SchedulerConfig{DefaultPermission: tc.in}
		if got := c.EffectiveDefaultPermission(); got != tc.want {
			t.Errorf("EffectiveDefaultPermission(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Zero-value config (never set) resolves to no-knob: today's behavior.
	if got := (SchedulerConfig{}).EffectiveDefaultPermission(); got != "" {
		t.Errorf("zero-value knob = %q, want \"\"", got)
	}
}
