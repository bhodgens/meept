package modals

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
