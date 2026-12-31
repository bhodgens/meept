package modals

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ThemePickerModal lists every registry theme variant with the currently
// active one highlighted (plan 20261219-theme-variants leaf 03, master C3).
// Enter selects a variant; esc dismisses without touching anything. The
// list is supplied by the caller from the theme registry, so adding a
// variant to tokens.json5 needs zero code here.
type ThemePickerModal struct {
	names      []string
	current    string
	selected   int
	visible    bool
	maxVisible int
	offset     int // scroll offset into names
}

// themePickerRows is the fixed number of body rows the picker renders at every
// registry size: the box stays one constant shape (golden-stable), and a
// registry larger than the window SCROLLS with an explicit "more" marker
// instead of silently dropping the variants past the window (issue #279:
// with 10 variants the 9-row body hid the last one).
const themePickerRows = 9

// NewThemePickerModal creates the picker. names comes from the theme
// registry (theme Registry Names); current is the active variant name
// (rendering.ui_theme) and seeds the cursor so Enter without arrowing is a
// no-op selection of what is already applied.
func NewThemePickerModal(names []string, current string) *ThemePickerModal {
	m := &ThemePickerModal{
		names:      names,
		current:    current,
		maxVisible: themePickerRows,
	}
	m.armSelection()
	return m
}

// armSelection puts the cursor on the current variant when present, else 0.
func (m *ThemePickerModal) armSelection() {
	m.selected = 0
	m.offset = 0
	for i, n := range m.names {
		if n == m.current {
			m.selected = i
			m.clampScroll()
			return
		}
	}
}

// window returns the [start,end) variant rows rendered for the current
// scroll offset. One body row is reserved for each "more" marker that
// applies (above when scrolled, below when variants remain), so the body
// stays exactly maxVisible rows tall at every registry size.
func (m *ThemePickerModal) window() (start, end int) {
	total := len(m.names)
	start = m.offset
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	rows := m.maxVisible
	if start > 0 {
		rows-- // "more above" marker
	}
	if total-start > rows {
		rows-- // "more below" marker
	}
	if rows < 1 {
		rows = 1
	}
	end = start + rows
	if end > total {
		end = total
	}
	return start, end
}

// clampScroll keeps the selected row inside the rendered window. It walks
// the window forward until the selection is visible and then back to the
// smallest offset that still shows it, so the cursor sits at the window edge
// rather than the window drifting away from it.
func (m *ThemePickerModal) clampScroll() {
	total := len(m.names)
	if total == 0 || m.maxVisible <= 0 {
		m.offset = 0
		return
	}
	m.selected = max(min(m.selected, total-1), 0)
	m.offset = max(min(m.offset, total-1), 0)
	// Forward: bounded by the registry size, so a degenerate one-row window
	// can never spin here.
	for i := 0; i < total; i++ {
		if _, end := m.window(); m.selected < end {
			break
		}
		m.offset++
	}
	// Selection above the window: pull the window up to it.
	for m.offset > m.selected {
		m.offset--
	}
	// Selection visible: pull the window back down to the smallest offset
	// that still shows it (undo the step that hides it).
	for m.offset > 0 {
		m.offset--
		if _, end := m.window(); m.selected >= end {
			m.offset++
			break
		}
	}
}

// Init initializes the modal (tea.Model; the picker needs no startup command).
func (m *ThemePickerModal) Init() tea.Cmd {
	return nil
}

// Show arms the picker with a fresh registry snapshot and makes it visible.
func (m *ThemePickerModal) Show(names []string, current string) {
	m.names = names
	m.current = current
	m.visible = true
	m.armSelection()
}

// Hide hides the modal.
func (m *ThemePickerModal) Hide() {
	m.visible = false
}

// IsVisible reports whether the modal is showing.
func (m *ThemePickerModal) IsVisible() bool {
	return m.visible
}

// Update handles key events: up/down (j/k) move, enter selects, esc dismiss.
func (m *ThemePickerModal) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "up", "k":
			if m.selected > 0 {
				m.selected--
				m.clampScroll()
			}
		case "down", "j":
			if m.selected < len(m.names)-1 {
				m.selected++
				m.clampScroll()
			}
		case "enter":
			if m.selected >= 0 && m.selected < len(m.names) {
				name := m.names[m.selected]
				m.visible = false
				return m, func() tea.Msg {
					return ThemePickedMsg{Name: name}
				}
			}
		case "esc":
			// Dismiss, never quit: esc closes the dialog with the config
			// untouched (C3), it must not tear down the program.
			m.visible = false
			return m, func() tea.Msg {
				return ThemePickerDismissedMsg{}
			}
		}
	}
	return m, nil
}

// pickerRow renders one body row: the 2-column inset, the row text, and the
// right border. %-39s pads by BYTES, so row text stays ascii — the border is
// drawn by hand and a multi-byte rune would shift it.
func pickerRow(text string) string {
	return fmt.Sprintf("│  %-39s│\n", text)
}

// pickerCurrentRow renders the "current: <name>" row inside the box's
// 39-column text budget. D-16: variant names are validated up to 32 chars,
// so "current: " (9) + a 31-32-char user variant overflowed the fixed box
// and pushed the right border out. Longer names are ellipsized (ASCII "..."
// keeps byte-width == display-width, which %-39s needs).
func pickerCurrentRow(current string) string {
	const prefix = "current: "
	const textCols = 39
	text := prefix + current
	if len(text) > textCols {
		keep := textCols - len(prefix) - 3
		if keep < 1 {
			keep = 1
		}
		text = prefix + current[:keep] + "..."
	}
	return pickerRow(text)
}

// View renders the picker. All UI text is lowercase (repo rule).
func (m *ThemePickerModal) View() tea.View {
	var b strings.Builder
	b.WriteString("\n╭─────────────────────────────────────────╮\n")
	// Box interior is exactly 41 columns between the │ borders.
	b.WriteString(pickerRow("theme picker"))
	if m.current != "" {
		b.WriteString(pickerCurrentRow(m.current))
	} else {
		b.WriteString("│                                         │\n")
	}
	b.WriteString("│                                         │\n")
	start, end := m.window()
	rows := 0
	// Scroll markers: the body is a fixed-height window over the registry, so
	// variants outside it are announced instead of silently disappearing
	// (issue #279 — with 10 variants the 9-row body hid the last one).
	if start > 0 {
		b.WriteString(pickerRow(fmt.Sprintf("(%d more above)", start)))
		rows++
	}
	for i := start; i < end; i++ {
		mark := " "
		if i == m.selected {
			mark = ">"
		}
		cur := " "
		if m.names[i] == m.current {
			cur = "*"
		}
		b.WriteString(pickerRow(fmt.Sprintf("%s %s %s", mark, cur, m.names[i])))
		rows++
	}
	if end < len(m.names) {
		b.WriteString(pickerRow(fmt.Sprintf("(%d more below)", len(m.names)-end)))
		rows++
	}
	// Fill short lists so the box stays a constant shape (golden-stable).
	for ; rows < m.maxVisible; rows++ {
		b.WriteString("│                                         │\n")
	}
	b.WriteString("│                                         │\n")
	b.WriteString(pickerRow("[enter select | esc cancel]"))
	b.WriteString("╰─────────────────────────────────────────╯\n")
	return tea.NewView(b.String())
}

// ThemePickedMsg signals the user selected a variant in the picker.
// The App routes it through the same validate/persist/apply path as
// "/theme <name>" (T1 parity — Enter selects = direct-set).
type ThemePickedMsg struct {
	Name string
}

// ThemePickerDismissedMsg signals the picker was closed without a choice.
type ThemePickerDismissedMsg struct{}
