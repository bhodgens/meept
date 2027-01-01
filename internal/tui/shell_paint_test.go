package tui

// TUI shell paint gate — plans/20261231-rail-shell-theme-parity/
// 02-tui-shell/00T-tui-gate.md (T3).
//
// Pins master C4/C7: the rail is filled with Current().Surface, the panel
// fill is Current().Surface, the HeaderLine style sits on Surface with
// TextPrimary foreground, and renderHeader no longer paints the primary
// (orange) background banner.

import (
	"fmt"
	"image/color"
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func shellPaintHex(c color.Color) string {
	if c == nil {
		return ""
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", (r>>8)&0xff, (g>>8)&0xff, (b>>8)&0xff)
}

func shellPaintBgSGR(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("48;2;%d;%d;%d", (r>>8)&0xff, (g>>8)&0xff, (b>>8)&0xff)
}

func shellPaintWantSurface(t *testing.T, what string, got color.Color, want color.Color) {
	t.Helper()
	if got == nil {
		t.Errorf("%s background is unset, want Current().Surface %s (C4/C7)", what, shellPaintHex(want))
		return
	}
	if !strings.EqualFold(shellPaintHex(got), shellPaintHex(want)) {
		t.Errorf("%s background = %s, want Current().Surface %s (C4/C7)", what, shellPaintHex(got), shellPaintHex(want))
	}
}

// TestShellPaint inspects DefaultStyles and the header render.
func TestShellPaint(t *testing.T) {
	styles := DefaultStyles()
	pal := Current()

	// Rail fill: both rail styles carry the surface background.
	shellPaintWantSurface(t, "RailInactive", styles.RailInactive.GetBackground(), pal.Surface)
	shellPaintWantSurface(t, "RailActive", styles.RailActive.GetBackground(), pal.Surface)

	// Panel fill: the styles panelView actually paints with (D-10) — the
	// rule, header/header padding, tab labels and body text.
	shellPaintWantSurface(t, "PanelRule", styles.PanelRule.GetBackground(), pal.Surface)
	shellPaintWantSurface(t, "PanelHeader", styles.PanelHeader.GetBackground(), pal.Surface)
	shellPaintWantSurface(t, "PanelTab", styles.PanelTab.GetBackground(), pal.Surface)
	shellPaintWantSurface(t, "PanelTabActive", styles.PanelTabActive.GetBackground(), pal.Surface)
	shellPaintWantSurface(t, "PanelBody", styles.PanelBody.GetBackground(), pal.Surface)
	if fg := styles.PanelBody.GetForeground(); fg == nil {
		t.Errorf("PanelBody foreground is unset, want Current().TextPrimary %s", shellPaintHex(pal.TextPrimary))
	} else if !strings.EqualFold(shellPaintHex(fg), shellPaintHex(pal.TextPrimary)) {
		t.Errorf("PanelBody foreground = %s, want Current().TextPrimary %s (D-08)", shellPaintHex(fg), shellPaintHex(pal.TextPrimary))
	}

	// HeaderLine style field (new in leaf 05): background Surface,
	// foreground TextPrimary.
	field := reflect.ValueOf(*styles).FieldByName("HeaderLine")
	if !field.IsValid() {
		t.Errorf("Styles has no HeaderLine field (R7: surface-coloured header line style)")
	} else if hl, ok := field.Interface().(lipgloss.Style); !ok {
		t.Errorf("Styles.HeaderLine is %T, want lipgloss.Style", field.Interface())
	} else {
		shellPaintWantSurface(t, "HeaderLine", hl.GetBackground(), pal.Surface)
		if fg := hl.GetForeground(); fg == nil {
			t.Errorf("HeaderLine foreground is unset, want Current().TextPrimary %s", shellPaintHex(pal.TextPrimary))
		} else if !strings.EqualFold(shellPaintHex(fg), shellPaintHex(pal.TextPrimary)) {
			t.Errorf("HeaderLine foreground = %s, want Current().TextPrimary %s (C7)", shellPaintHex(fg), shellPaintHex(pal.TextPrimary))
		}
	}

	// renderHeader must not paint the primary background banner.
	app := createTestApp()
	app.width = 132
	out := app.renderHeader()
	if out == "" {
		t.Fatal("renderHeader returned empty output with ShowHeader enabled")
	}
	primaryBg := shellPaintBgSGR(pal.Primary)
	if strings.Contains(out, primaryBg) {
		t.Errorf("renderHeader output contains the primary background SGR %s (R7: no orange banner): %q", primaryBg, out)
	}
	surfaceBg := shellPaintBgSGR(pal.Surface)
	if !strings.Contains(out, surfaceBg) {
		t.Errorf("renderHeader output has no surface background SGR %s (R7: surface-coloured header line): %q", surfaceBg, out)
	}
}
