package tui

// Full-shell golden gate — plans/20261231-rail-shell-theme-parity/
// 02-tui-shell/00T-tui-gate.md (T5).
//
// Pins the full TUI shell render at the three breakpoints (132x43, 96x30,
// 80x24) through the headless harness and the existing assertGolden fixture
// comparison. The fixtures are created by leaf 05 with -update-golden.

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestGoldenShell(t *testing.T) {
	cases := []struct {
		name string
		w, h int
	}{
		{"shell_132x43", 132, 43},
		{"shell_96x30", 96, 30},
		{"shell_80x24", 80, 24},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := retryWithFreshApp(t, "welcome to meept", func(t *testing.T) *App {
				hp := newHeadlessApp(t, tc.w, tc.h)
				// Wait out the startup session load BEFORE the chat-init
				// path: a late SetSession wipes chat.Init's welcome bubble
				// (CI-slow flake; the fixed retry loop could not outrun it).
				waitForSessionLoad(t, hp)
				// Drive the real chat-init path (ctrl+x, c) so the welcome
				// bubble is deterministic at every breakpoint, matching the
				// chat_empty golden script.
				hp.send(keyPress('x', tea.ModCtrl))
				hp.send(keyPress('c', 0))
				settleAsync()
				return hp.finish(tc.w, tc.h)
			})
			assertGolden(t, tc.name, captureView(t, app))
		})
	}
}
