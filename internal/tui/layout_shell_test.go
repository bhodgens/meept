//go:build tui_shell_pending

package tui

// TUI shell gate — plans/20261219-gui-rail-shell/05-tui/00T-tui-gate.md.
//
// Pins TUI-C1 (shell geometry in cells) and the TUI-C1 status rule ("status:
// 1 line, 3 zones"; the middle hint truncates first, the chips never do).
//
// RED state today: leaf 05-01 has not landed, so `shellColumns`/`ShellColumns`
// and `statusLine` do not exist and this file fails at COMPILE. Leaf 05-01
// (tui shell layout) implements them and lifts the build tag.
//
// The `tui_shell_pending` tag on line 1 is deliberate (gate deviation
// recorded by the branch orchestrator): the symbols these tests name do not
// exist yet, so without the tag the package's test build — and therefore
// every pre-commit gate that compiles it — would be RED for unrelated work.
// Tagged files drop out of the default build; deleting exactly that tag line
// is the sanctioned lift when the implementation lands.

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestTUILayoutColumns pins the four shell widths from TUI-C1:
//
//	rail     4 cells, hidden under 90 cols
//	column   25 standard / min(30%, 35) floor 25 wide, hidden under 90
//	panel    34 cells, hidden under 120
//	main     the remainder, never below 40 cells
//
// The expected values are literals from the contract (132*30/100 = 39, capped
// at 35), not recomputations of the code under test.
func TestTUILayoutColumns(t *testing.T) {
	tests := []struct {
		name       string
		width      int
		wantRail   int
		wantColumn int
		wantPanel  int
	}{
		{"132x43 wide", 132, 4, 35, 34},  // wide: panel visible, column at the 35 cap
		{"96x30 standard", 96, 4, 25, 0}, // standard: panel hidden, rail + column visible
		{"80x24 compact", 80, 0, 0, 0},   // compact: rail and column hidden too
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cols := shellColumns(tt.width)

			if cols.Rail != tt.wantRail {
				t.Errorf("rail = %d, want %d (TUI-C1: 4 cells, 0 under 90 cols)", cols.Rail, tt.wantRail)
			}
			if cols.Column != tt.wantColumn {
				t.Errorf("column = %d, want %d (TUI-C1: 25 standard, min(30%%,35) floor 25 wide, 0 under 90)", cols.Column, tt.wantColumn)
			}
			if cols.Panel != tt.wantPanel {
				t.Errorf("panel = %d, want %d (TUI-C1: 34 cells, 0 under 120)", cols.Panel, tt.wantPanel)
			}

			main := tt.width - cols.Rail - cols.Column - cols.Panel
			if main < 40 {
				t.Errorf("main = %d at width %d, want >= 40 (leaf 05-01 rule: main never narrower than 40 cells)", main, tt.width)
			}
			if sum := cols.Rail + cols.Column + cols.Panel + main; sum != tt.width {
				t.Errorf("rail+column+panel+main = %d, want %d (the four regions tile the width exactly)", sum, tt.width)
			}
		})
	}
}

// TestTUIStatusZones pins the three-zone status line (TUI-C1): left = state,
// middle = contextual key hint, right = chips. At 80 columns the hint is the
// zone that gives way — the chips survive intact.
func TestTUIStatusZones(t *testing.T) {
	const (
		left  = "● idle · turn 0"
		hint  = "^X menu  ^S sessions  ^D changes  ^Q queue"
		chips = "verbosity: normal │ acp:0 │ 2 changes"
	)

	// 80 columns: left (15) + hint (44) + chips (37) cannot all fit.
	narrow := statusLine(80, left, hint, chips)

	if !strings.Contains(narrow, left) {
		t.Errorf("status at 80 cols dropped the left state zone %q: %q", left, narrow)
	}
	if !strings.Contains(narrow, chips) {
		t.Errorf("status at 80 cols truncated the right chip zone; chips must never truncate (TUI-C1): %q", narrow)
	}
	if strings.Contains(narrow, hint) {
		t.Errorf("status at 80 cols kept the whole middle hint; the hint is the zone that truncates first: %q", narrow)
	}
	if !strings.Contains(narrow, "^X menu") {
		t.Errorf("status at 80 cols dropped the middle hint zone entirely: %q", narrow)
	}
	if w := ansi.StringWidth(narrow); w > 80 {
		t.Errorf("status width = %d, want <= 80", w)
	}

	// Zone order: state, then hint, then chips.
	li := strings.Index(narrow, left)
	hi := strings.Index(narrow, "^X menu")
	ci := strings.Index(narrow, chips)
	if li < 0 || hi < 0 || ci < 0 || !(li < hi && hi < ci) {
		t.Errorf("zone order = left:%d hint:%d chips:%d, want left < hint < chips", li, hi, ci)
	}

	// 132 columns: the same line fits, so nothing truncates.
	wide := statusLine(132, left, hint, chips)
	if !strings.Contains(wide, hint) {
		t.Errorf("status at 132 cols truncated the hint even though it fits: %q", wide)
	}
	if !strings.Contains(wide, chips) {
		t.Errorf("status at 132 cols dropped the chip zone: %q", wide)
	}
	if w := ansi.StringWidth(wide); w > 132 {
		t.Errorf("status width = %d, want <= 132", w)
	}
}
