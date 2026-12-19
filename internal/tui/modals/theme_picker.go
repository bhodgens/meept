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

// NewThemePickerModal creates the picker. names comes from the theme
// registry (theme Registry Names); current is the active variant name
// (rendering.ui_theme) and seeds the cursor so Enter without arrowing is a
// no-op selection of what is already applied.
func NewThemePickerModal(names []string, current string) *ThemePickerModal {
	m := &ThemePickerModal{
		names:      names,
		current:    current,
		maxVisible: 9,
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

// clampScroll keeps the cursor inside the visible window.
func (m *ThemePickerModal) clampScroll() {
	if m.selected < m.offset {
		m.offset = m.selected
	}
	if m.selected >= m.offset+m.maxVisible && m.maxVisible < len(m.names) {
		m.offset = m.selected - m.maxVisible + 1
	}
	if m.offset < 0 {
		m.offset = 0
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

// View renders the picker. All UI text is lowercase (repo rule).
func (m *ThemePickerModal) View() tea.View {
	var b strings.Builder
	b.WriteString("\n╭─────────────────────────────────────────╮\n")
	// Box interior is exactly 41 columns between the │ borders.
	b.WriteString(fmt.Sprintf("│  %-39s│\n", "theme picker"))
	if m.current != "" {
		b.WriteString(fmt.Sprintf("│  %-39s│\n", "current: "+m.current))
	} else {
		b.WriteString("│                                         │\n")
	}
	b.WriteString("│                                         │\n")
	end := m.offset + m.maxVisible
	if end > len(m.names) {
		end = len(m.names)
	}
	for i := m.offset; i < end; i++ {
		mark := " "
		if i == m.selected {
			mark = ">"
		}
		cur := " "
		if m.names[i] == m.current {
			cur = "*"
		}
		label := fmt.Sprintf("%s %s %s", mark, cur, m.names[i])
		b.WriteString(fmt.Sprintf("│  %-39s│\n", label))
	}
	// Fill short lists so the box stays a constant shape (golden-stable).
	for i := end - m.offset; i < m.maxVisible && i < 9; i++ {
		b.WriteString("│                                         │\n")
	}
	b.WriteString("│                                         │\n")
	b.WriteString(fmt.Sprintf("│  %-39s│\n", "[enter select | esc cancel]"))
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
