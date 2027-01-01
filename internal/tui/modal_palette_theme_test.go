package tui

// modal_palette_theme_test.go — style-level pin for the command palette /
// shared Modal theming (C-06..C-11): the box body is the surfaceAlt fill, the
// title is a theme role, the selected row label and description paint the
// same background, and the row colours follow a theme switch. Idiom borrowed
// from shell_paint_test.go.

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestModalPaletteTheme(t *testing.T) {
	t.Cleanup(func() { _ = SetPalette("meept") })
	if err := SetPalette("meept"); err != nil {
		t.Fatalf("SetPalette(meept): %v", err)
	}
	styles := DefaultStyles()
	pal := Current()

	// C-06: the modal body fill is the theme surfaceAlt role, not a literal.
	shellPaintWantSurface(t, "ModalBox", styles.ModalBox.GetBackground(), pal.SurfaceAlt)

	// C-07: the selected row's label and description share one background.
	shellPaintWantSurface(t, "ModalRowSelected", styles.ModalRowSelected.GetBackground(), pal.SurfaceAlt)
	shellPaintWantSurface(t, "ModalDescSelected", styles.ModalDescSelected.GetBackground(), pal.SurfaceAlt)
	labelBg := shellPaintHex(styles.ModalRowSelected.GetBackground())
	descBg := shellPaintHex(styles.ModalDescSelected.GetBackground())
	if !strings.EqualFold(labelBg, descBg) {
		t.Errorf("selected label background %s != selected description background %s — one row paints two fills (C-07)", labelBg, descBg)
	}

	// ModalTitle foreground is a theme role (primary, the same role
	// PanelTitle uses), not a literal.
	titleFg := styles.ModalTitle.GetForeground()
	if titleFg == nil {
		t.Errorf("ModalTitle foreground is unset, want Current().Primary %s", shellPaintHex(pal.Primary))
	} else if !strings.EqualFold(shellPaintHex(titleFg), shellPaintHex(pal.Primary)) {
		t.Errorf("ModalTitle foreground = %s, want Current().Primary %s", shellPaintHex(titleFg), shellPaintHex(pal.Primary))
	}

	// C-11: the [key] badge has its own role styles (muted / primary when
	// selected), all on the modal fill.
	shellPaintWantSurface(t, "ModalKey", styles.ModalKey.GetBackground(), pal.SurfaceAlt)
	shellPaintWantSurface(t, "ModalKeySelected", styles.ModalKeySelected.GetBackground(), pal.SurfaceAlt)
	shellPaintWantSurface(t, "ModalDesc", styles.ModalDesc.GetBackground(), pal.SurfaceAlt)

	// C-05: the users / intake / find rows used to be hardcoded literals
	// ("u"/"i"/"f") and could not be remapped; they are config fields now.
	// ModalRule is the shared modal separator role (border on surfaceAlt)
	// that the command palette and every picker/confirm/find modal draw with.
	shellPaintWantSurface(t, "ModalRule", styles.ModalRule.GetBackground(), pal.SurfaceAlt)
	if fg := styles.ModalRule.GetForeground(); fg == nil {
		t.Errorf("ModalRule foreground is unset, want Current().Border %s", shellPaintHex(pal.Border))
	} else if !strings.EqualFold(shellPaintHex(fg), shellPaintHex(pal.Border)) {
		t.Errorf("ModalRule foreground = %s, want Current().Border %s", shellPaintHex(fg), shellPaintHex(pal.Border))
	}

	// Disabled rows keep the row fill + indent role (C-10).
	shellPaintWantSurface(t, "ModalRowDisabled", styles.ModalRowDisabled.GetBackground(), pal.SurfaceAlt)

	// The theme switch re-derives the styles: the selected row's colours
	// (and the box fill) change with the palette.
	themeBeforeSelectedFg := shellPaintHex(styles.ModalRowSelected.GetForeground())
	themeBeforeBoxBg := shellPaintHex(styles.ModalBox.GetBackground())

	// A theme switch re-derives the styles: the selected row's colours
	// (and the box fill) change with the palette.
	if err := SetPalette("nord"); err != nil {
		t.Fatalf("SetPalette(nord): %v", err)
	}
	styles = DefaultStyles()
	pal = Current()
	shellPaintWantSurface(t, "ModalBox(after theme)", styles.ModalBox.GetBackground(), pal.SurfaceAlt)
	themeAfterSelectedFg := shellPaintHex(styles.ModalRowSelected.GetForeground())
	themeAfterBoxBg := shellPaintHex(styles.ModalBox.GetBackground())
	if strings.EqualFold(themeBeforeSelectedFg, themeAfterSelectedFg) {
		t.Errorf("selected row foreground %s unchanged after a theme switch — modal styles are not palette-derived (C-07)", themeAfterSelectedFg)
	}
	if strings.EqualFold(themeBeforeBoxBg, themeAfterBoxBg) {
		t.Errorf("ModalBox background %s unchanged after a theme switch — modal box fill is a literal (C-06)", themeAfterBoxBg)
	}
}

// TestPaletteModalFitsShortTerminal pins C-04: on a 24-row terminal the
// palette box never exceeds the screen height, keeps its title and bottom
// border, and announces the rows hidden by the scroll window.
func TestPaletteModalFitsShortTerminal(t *testing.T) {
	m := CommandPaletteModal(DefaultStyles(), DefaultClientConfig())
	m.Show()
	out := ansi.Strip(m.View(80, 24))
	lines := strings.Split(out, "\n")
	if len(lines) != 24 {
		t.Fatalf("palette view lines = %d, want 24 (the placed screen)", len(lines))
	}
	if !strings.Contains(out, "command palette") {
		t.Error("palette title clipped on a 24-row terminal (C-04)")
	}
	if !strings.Contains(lines[len(lines)-1], "╰") {
		t.Errorf("palette bottom border clipped on a 24-row terminal (C-04): last line %q", lines[len(lines)-1])
	}
	if !strings.Contains(out, "more below)") {
		t.Error("palette does not announce rows past the scroll window with a '(N more below)' marker (C-04)")
	}
	// Every rendered box line must be the same width (the box keeps its
	// shape on every row, rows included).
	firstWidth := ansi.StringWidth(lines[0])
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != firstWidth {
			t.Errorf("palette line %d width = %d, want %d — row overflow/wrap (C-04)", i+1, w, firstWidth)
		}
	}
}

// TestPaletteModalEmptyState pins the explicit empty state (C-05): with no
// rows the modal says so instead of rendering an empty box.
func TestPaletteModalEmptyState(t *testing.T) {
	m := NewModal("command palette", DefaultStyles())
	m.Show()
	out := ansi.Strip(m.View(80, 24))
	if !strings.Contains(out, "no matching commands") {
		t.Errorf("empty palette does not render the 'no matching commands' state (C-05):\n%s", out)
	}
}

// TestPaletteModalDisabledRowIndent pins C-10: a disabled row keeps the same
// left padding as an enabled row (no 2-cell indent jump).
func TestPaletteModalDisabledRowIndent(t *testing.T) {
	styles := DefaultStyles()
	m := NewModal("test", styles)
	m.SetItems([]ModalItem{
		{Key: "a", Label: "enabled", Description: "row"},
		{Key: "b", Label: "disabled", Description: "row", Disabled: true},
	})
	m.Show()
	out := ansi.Strip(m.View(80, 24))
	var enabledLine, disabledLine string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "[a]") {
			enabledLine = l
		}
		if strings.Contains(l, "[b]") {
			disabledLine = l
		}
	}
	if enabledLine == "" || disabledLine == "" {
		t.Fatalf("rows not rendered:\nenabled=%q\ndisabled=%q\n%s", enabledLine, disabledLine, out)
	}
	if ei, di := strings.Index(enabledLine, "[a]"), strings.Index(disabledLine, "[b]"); ei != di {
		t.Errorf("disabled row indent = %d, enabled row indent = %d — disabled rows must keep the same left padding (C-10)", di, ei)
	}
}
