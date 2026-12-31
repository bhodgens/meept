//go:build tui_gate_pending

package tui

// TUI session column gate — plans/20261231-rail-shell-theme-parity/
// 02-tui-shell/00T-tui-gate.md (T2).
//
// Pins master C6: the session column renders a header row ("sessions" plus
// the right-aligned count), grouped rows (lowercase project-name group
// label), and per session a status dot, the session name (ellipsis-clipped)
// and the age (42m, 1h, 1d). The selected row carries the surfaceAlt
// background; a click selects the row under the cursor.
//
// Parked behind tui_gate_pending until leaf 02-session-column lands the
// SessionColumnModel symbol; the constructor feeds rows via the existing
// SessionListMsg.

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/types"
)

func sessionColumnSGR(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("48;2;%d;%d;%d", (r>>8)&0xff, (g>>8)&0xff, (b>>8)&0xff)
}

func sessionColumnFixture() []types.Session {
	now := time.Now().UTC()
	return []types.Session{
		{
			ID:           "sess-alpha",
			Name:         "alpha",
			Description:  "alpha session",
			ProjectID:    "meept",
			ProjectPath:  "/work/meept",
			CreatedAt:    now.Add(-(42*time.Minute + 20*time.Second)).Format(time.RFC3339),
			LastActivity: now.Add(-(42*time.Minute + 20*time.Second)).Format(time.RFC3339),
		},
		{
			ID:           "sess-beta",
			Name:         "beta",
			Description:  "beta session",
			ProjectID:    "gpu-jobd",
			ProjectPath:  "/work/gpu-jobd",
			CreatedAt:    now.Add(-(65*time.Minute + 20*time.Second)).Format(time.RFC3339),
			LastActivity: now.Add(-(65*time.Minute + 20*time.Second)).Format(time.RFC3339),
		},
	}
}

// TestSessionColumn pins the C6 column contents at 24x20.
func TestSessionColumn(t *testing.T) {
	col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
	_ = col.Update(SessionListMsg{Sessions: sessionColumnFixture()})

	out := col.View(24, 20)
	lines := strings.Split(out, "\n")
	if len(lines) != 20 {
		t.Fatalf("View(24, 20) returned %d lines, want 20 (column fills its region height)", len(lines))
	}
	if len(lines) > 0 {
		if w := ansi.StringWidth(ansi.Strip(lines[0])); w != 24 {
			t.Errorf("header width = %d, want 24 (View must fill its width)", w)
		}
	}
	for i, line := range lines {
		if w := ansi.StringWidth(ansi.Strip(line)); w > 24 {
			t.Errorf("line %d width = %d, exceeds 24: %q", i, w, ansi.Strip(line))
		}
	}

	header := ansi.Strip(lines[0])
	if !strings.Contains(header, "sessions") {
		t.Errorf("header row = %q, want it to contain sessions (C6)", header)
	}
	if !strings.Contains(strings.TrimSpace(header), "2") {
		t.Errorf("header row = %q, want the right-aligned session count 2 (C6)", header)
	}

	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = ansi.Strip(line)
	}

	groupMeept, groupGPU := false, false
	for _, line := range plain {
		switch strings.TrimSpace(line) {
		case "meept":
			groupMeept = true
		case "gpu-jobd":
			groupGPU = true
		}
	}
	if !groupMeept {
		t.Errorf("column has no lowercase group label meept; lines: %q", plain)
	}
	if !groupGPU {
		t.Errorf("column has no lowercase group label gpu-jobd; lines: %q", plain)
	}

	alphaIdx, betaIdx := -1, -1
	for i, line := range plain {
		if strings.Contains(line, "alpha") {
			alphaIdx = i
		}
		if strings.Contains(line, "beta") {
			betaIdx = i
		}
	}
	if alphaIdx < 0 {
		t.Fatalf("column has no row for session alpha; lines: %q", plain)
	}
	if betaIdx < 0 {
		t.Fatalf("column has no row for session beta; lines: %q", plain)
	}

	dots := "●◐✕○"
	for _, idx := range []int{alphaIdx, betaIdx} {
		if !strings.ContainsAny(plain[idx], dots) {
			t.Errorf("session row %q has no status dot (C6: status dot)", plain[idx])
		}
	}
	if !strings.Contains(plain[alphaIdx], "42m") {
		t.Errorf("alpha row = %q, want age 42m (C6)", plain[alphaIdx])
	}
	if !strings.Contains(plain[betaIdx], "1h") {
		t.Errorf("beta row = %q, want age 1h (C6)", plain[betaIdx])
	}

	// Selected row: surfaceAlt background; the unselected row must not have it.
	altSGR := sessionColumnSGR(Current().SurfaceAlt)
	selected := 0
	for rowIdx, raw := range lines {
		if !strings.Contains(raw, altSGR) {
			continue
		}
		selected++
		if rowIdx != alphaIdx && rowIdx != betaIdx {
			t.Errorf("row %d carries the surfaceAlt selection background but is not a session row: %q", rowIdx, plain[rowIdx])
		}
	}
	if selected != 1 {
		t.Errorf("rows with surfaceAlt selection background = %d, want 1 (C6: selected row has surfaceAlt bg)", selected)
	}
}

// TestSessionColumn_HandleClick pins C6 "Click selects": a click on the row
// under the cursor moves the surfaceAlt selection to that row.
func TestSessionColumn_HandleClick(t *testing.T) {
	col := NewSessionColumnModel(DefaultStyles(), DefaultClientConfig())
	_ = col.Update(SessionListMsg{Sessions: sessionColumnFixture()})

	before := strings.Split(col.View(24, 20), "\n")
	betaIdx := -1
	for i, line := range before {
		if strings.Contains(ansi.Strip(line), "beta") {
			betaIdx = i
			break
		}
	}
	if betaIdx < 0 {
		t.Fatalf("column has no row for session beta; lines: %q", before)
	}

	altSGR := sessionColumnSGR(Current().SurfaceAlt)
	if strings.Contains(before[betaIdx], altSGR) {
		t.Fatalf("precondition: beta row already selected before click")
	}

	_ = col.HandleClick(1, betaIdx)

	after := strings.Split(col.View(24, 20), "\n")
	if betaIdx >= len(after) || !strings.Contains(after[betaIdx], altSGR) {
		t.Errorf("click on row %d did not select beta (C6: click selects); row = %q", betaIdx, after[betaIdx])
	}
	for i, line := range after {
		if i == betaIdx {
			continue
		}
		if strings.Contains(line, altSGR) {
			t.Errorf("row %d still carries the surfaceAlt selection background after click: %q", i, ansi.Strip(line))
		}
	}
}
