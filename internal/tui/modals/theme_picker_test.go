package modals

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

// TestThemePickerReachesMergedRegistryWithUserVariant pins the full-registry
// contract at the picker surface: rows come from the merged registry (all
// built-ins plus a valid user variant read by theme.LoadUser from
// theme.json5), never FrozenVariants/PaletteNames (3). Every row — including
// the last user variant past the fixed 9-row body — must render, hold the
// cursor, and be enter-selectable.
func TestThemePickerReachesMergedRegistryWithUserVariant(t *testing.T) {
	builtins, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}
	if len(builtins) <= themePickerRows {
		t.Fatalf("built-in registry has %d variants, want more than the %d-row picker body", len(builtins), themePickerRows)
	}

	roles := make(map[string]string, len(theme.FrozenRoles))
	for i, r := range theme.FrozenRoles {
		roles[r] = fmt.Sprintf("#%02X%02X%02X", (0x10+i*7)&0xFF, (0x20+i*5)&0xFF, (0x30+i*3)&0xFF)
	}
	const userVariant = "my-user-theme"
	data, err := json.Marshal(map[string]map[string]string{userVariant: roles})
	if err != nil {
		t.Fatalf("marshal user theme: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "theme.json5"), data, 0o600); err != nil {
		t.Fatalf("write user theme.json5: %v", err)
	}
	user, err := theme.LoadUser(dir)
	if err != nil {
		t.Fatalf("theme.LoadUser: %v", err)
	}
	if _, ok := user[userVariant]; !ok {
		t.Fatalf("LoadUser dropped valid user variant %q: %v", userVariant, user)
	}

	merged := make(theme.Tokens, len(builtins)+len(user))
	for name, r := range builtins {
		merged[name] = r
	}
	for name, r := range user {
		merged[name] = r
	}
	names := merged.Names()
	if got, want := len(names), len(builtins)+1; got != want {
		t.Fatalf("merged registry has %d names, want %d (built-ins + user): %v", got, want, names)
	}
	for _, builtin := range builtins.Names() {
		found := false
		for _, n := range names {
			if n == builtin {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("merged registry lost built-in variant %q: %v", builtin, names)
		}
	}

	for i, want := range names {
		m := NewThemePickerModal(names, names[0])
		for step := 0; step < i; step++ {
			m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		view := m.View().Content
		if !strings.Contains(view, want) {
			t.Fatalf("merged registry row %d (%q) is not rendered after scrolling:\n%s", i, want, view)
		}
		cursorRow := ""
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, ">") {
				cursorRow = line
			}
		}
		if !strings.Contains(cursorRow, want) {
			t.Fatalf("cursor row = %q, want it on merged row %d (%q)", cursorRow, i, want)
		}
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatalf("enter on merged row %d (%q) produced no command", i, want)
		}
		picked, ok := cmd().(ThemePickedMsg)
		if !ok || picked.Name != want {
			t.Fatalf("enter on merged row %d selected %#v, want %q", i, cmd(), want)
		}
	}
}

// D-16: the picker's `current: <name>` row stays inside the fixed 39-column
// text budget even for the longest legal user variant name (32 chars), so
// the right border never shifts out.
func TestThemePickerCurrentRowFitsBox(t *testing.T) {
	longest := strings.Repeat("a", 32) // variantNameRe max length
	m := NewThemePickerModal([]string{"meept", longest}, longest)
	view := m.View().Content
	lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
	const boxWidth = 43 // │ + 41 interior columns + │
	for i, line := range lines {
		if !strings.HasPrefix(line, "│") && !strings.HasPrefix(line, "╭") && !strings.HasPrefix(line, "╰") {
			continue
		}
		if got := len([]rune(line)); got != boxWidth {
			t.Errorf("picker line %d width = %d runes, want %d (right border misaligned): %q", i, got, boxWidth, line)
		}
	}
	found := false
	for _, line := range lines {
		if strings.HasPrefix(line, "│  current: ") {
			found = true
			if !strings.Contains(line, "...") {
				t.Errorf("current row = %q, want the long name ellipsized", line)
			}
		}
	}
	if !found {
		t.Fatalf("picker view has no current row:\n%s", view)
	}
}
