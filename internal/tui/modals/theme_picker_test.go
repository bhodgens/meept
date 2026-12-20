package modals

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/theme"
)

// TestThemePickerList pins T2: every registry Names() entry is listed and
// the current ui_theme row is highlighted (cursor pre-armed on it).
func TestThemePickerList(t *testing.T) {
	names := []string{"acid", "cyberpunk", "dracula", "gruvbox", "midnight", "nord", "sociopath"}
	m := NewThemePickerModal(names, "nord")
	view := m.View().Content
	for _, n := range names {
		if !strings.Contains(view, n) {
			t.Errorf("picker view missing variant %q:\n%s", n, view)
		}
	}
	// Cursor '>' sits on the current variant row.
	var cursorRow string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, ">") {
			cursorRow = line
		}
	}
	if !strings.Contains(cursorRow, "nord") {
		t.Errorf("cursor row = %q, want it on the current variant nord", cursorRow)
	}
	if !strings.Contains(view, "current: nord") {
		t.Errorf("view missing current line:\n%s", view)
	}
	// All UI text lowercase (repo rule) — check the row labels.
	for _, line := range strings.Split(view, "\n") {
		if strings.ContainsRune(line, 'A') && !strings.Contains(line, "╭") {
			t.Errorf("uppercase text in picker view: %q", line)
		}
	}
}

// TestThemePickerEnterSelect pins Enter -> ThemePickedMsg with the selected
// registry name (the App routes that through the direct-set path).
func TestThemePickerEnterSelect(t *testing.T) {
	names := []string{"acid", "cyberpunk", "nord"}
	m := NewThemePickerModal(names, "acid")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter produced no command")
	}
	msg := cmd()
	picked, ok := msg.(ThemePickedMsg)
	if !ok {
		t.Fatalf("enter msg = %T, want ThemePickedMsg", msg)
	}
	if picked.Name != "cyberpunk" {
		t.Errorf("picked %q, want cyberpunk (one down from acid)", picked.Name)
	}
	if m.IsVisible() {
		t.Error("picker still visible after enter")
	}
}

// TestThemePickerEscNoChange pins esc closes the picker without selecting:
// no ThemePickedMsg side effect and the modal reports dismissed.
func TestThemePickerEscNoChange(t *testing.T) {
	m := NewThemePickerModal([]string{"cyberpunk", "nord"}, "cyberpunk")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("esc produced no command")
	}
	if _, ok := cmd().(ThemePickedMsg); ok {
		t.Fatal("esc must not emit ThemePickedMsg (would persist/apply a theme)")
	}
	if m.IsVisible() {
		t.Error("picker still visible after esc")
	}
}

// TestThemePickerScroll pins the cursor window with a registry larger than
// the visible slice (9 rows): down past the window keeps the cursor visible.
func TestThemePickerScroll(t *testing.T) {
	names := make([]string, 12)
	for i := range names {
		names[i] = "variant" + string(rune('a'+i))
	}
	m := NewThemePickerModal(names, "")
	for i := 0; i < 11; i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if m.selected != 11 {
		t.Fatalf("selected = %d, want 11", m.selected)
	}
	if m.offset+m.maxVisible <= 11 {
		t.Errorf("cursor row 11 outside window offset=%d max=%d", m.offset, m.maxVisible)
	}
	view := m.View().Content
	if !strings.Contains(view, names[11]) {
		t.Errorf("last variant not rendered after scroll:\n%s", view)
	}
}

// TestThemePickerReachesEveryRegistryVariant is the issue #279 acceptance:
// the picker body is a fixed-height window, so the test walks the REAL
// registry (never a fixed slice) one row at a time and asserts every variant
// both renders while the cursor is on it and is enter-selectable. Before the
// scroll fix a 10-variant registry hid the last name in a 9-row body.
func TestThemePickerReachesEveryRegistryVariant(t *testing.T) {
	names := theme.Registry().Names()
	if len(names) == 0 {
		t.Fatal("theme registry returned no variants")
	}
	if len(names) <= themePickerRows {
		t.Fatalf("registry has %d variants, not more than the %d-row body — this test only proves scrolling when the registry outgrows the window (grow tokens.json5 or lower themePickerRows?)", len(names), themePickerRows)
	}
	for i, want := range names {
		m := NewThemePickerModal(names, names[0])
		for step := 0; step < i; step++ {
			m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		view := m.View().Content
		if !strings.Contains(view, want) {
			t.Fatalf("variant %q (registry row %d) is not rendered after %d rows of scrolling:\n%s", want, i, i, view)
		}
		cursorRow := ""
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, ">") {
				cursorRow = line
			}
		}
		if !strings.Contains(cursorRow, want) {
			t.Fatalf("cursor row = %q, want it on registry row %d (%q)", cursorRow, i, want)
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatalf("enter on registry row %d (%q) produced no command", i, want)
		}
		picked, ok := cmd().(ThemePickedMsg)
		if !ok {
			t.Fatalf("enter on %q emitted %T, want ThemePickedMsg", want, cmd())
		}
		if picked.Name != want {
			t.Fatalf("selected %q at registry row %d, want %q", picked.Name, i, want)
		}
	}
}

// TestThemePickerAnnouncesHiddenVariants pins the marker contract: a body
// window smaller than the registry says how many rows sit on each side
// instead of hiding them silently, and the box height never changes with the
// scroll offset (golden-stable).
func TestThemePickerAnnouncesHiddenVariants(t *testing.T) {
	names := make([]string, themePickerRows+3)
	for i := range names {
		names[i] = "variant" + string(rune('a'+i))
	}
	m := NewThemePickerModal(names, names[0])
	top := m.View().Content
	if !strings.Contains(top, "more below") {
		t.Errorf("first page missing the below marker:\n%s", top)
	}
	if strings.Contains(top, names[len(names)-1]) {
		t.Errorf("first page already shows the last variant — nothing was hidden:\n%s", top)
	}
	if strings.Contains(top, "more above") {
		t.Errorf("first page claims rows above the window:\n%s", top)
	}
	// Walk to the last row: the marker flips sides and the height is stable.
	for i := 1; i < len(names); i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	bottom := m.View().Content
	if !strings.Contains(bottom, "more above") {
		t.Errorf("last page missing the above marker:\n%s", bottom)
	}
	if !strings.Contains(bottom, names[len(names)-1]) {
		t.Errorf("last page does not show the last variant:\n%s", bottom)
	}
	if strings.Contains(bottom, "more below") {
		t.Errorf("last page claims rows below the window:\n%s", bottom)
	}
	if got, want := len(strings.Split(bottom, "\n")), len(strings.Split(top, "\n")); got != want {
		t.Errorf("picker body height changed while scrolling: %d lines at the bottom, %d at the top", got, want)
	}
}
