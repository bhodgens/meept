// internal/configui/app.go
package configui

import (
	"fmt"
	"log/slog"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Phase represents the current screen state of the config UI.
type Phase int

const (
	PhaseMenu        Phase = iota // main menu
	PhaseSection                  // editing a section's fields
	PhaseEditor                   // inline field editor
	PhaseDrilldown                // drill-down into nested struct
	PhaseConfirmSave              // save confirmation prompt
	PhaseQuitting                 // exiting
)

// MenuItem represents a selectable section in the main menu.
type MenuItem struct {
	Title       string
	Description string
	KeyPath     string
	ConfigFile  string // which config file this section writes to
}

// App is the root bubbletea model for the config editor.
type App struct {
	phase         Phase
	menuItems     []MenuItem
	allItems      []MenuItem // includes advanced
	primaryItems  []MenuItem
	showAdvanced  bool
	menuCursor    int
	section       *SectionModel
	editor        *FieldEditor
	width, height int
	styles        styles
	errMsg        string
	helpVisible   bool

	// Drilldown state: active when phase == PhaseDrilldown.
	drilldownField  *DrilldownField // the field we drilled into
	drilldownItems  []DrilldownItem
	drilldownCursor int

	// Navigation tracking for multi-level back navigation
	parentSection *SectionModel // parent section when in drilldown sub-section

	// sectionCache preserves dirty SectionModels across navigation so that
	// unsaved changes are not lost when the user moves between sections.
	// Only dirty sections are cached; saved or clean sections are not.
	sectionCache map[string]*SectionModel // keyed by SectionKey (e.g. "daemon")
}

type styles struct {
	title       lipgloss.Style
	selected    lipgloss.Style
	unselected  lipgloss.Style
	label       lipgloss.Style
	value       lipgloss.Style
	dirtyMarker lipgloss.Style
	help        lipgloss.Style
	breadcrumb  lipgloss.Style
}

func defaultStyles() styles {
	return styles{
		title:       lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7D56F4")),
		selected:    lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")),
		unselected:  lipgloss.NewStyle().Foreground(lipgloss.Color("#888888")),
		label:       lipgloss.NewStyle().Foreground(lipgloss.Color("#AAAAAA")),
		value:       lipgloss.NewStyle().Foreground(lipgloss.Color("#7D56F4")),
		dirtyMarker: lipgloss.NewStyle().Foreground(lipgloss.Color("#FF6B6B")),
		help:        lipgloss.NewStyle().Foreground(lipgloss.Color("#666666")),
		breadcrumb:  lipgloss.NewStyle().Foreground(lipgloss.Color("#555555")),
	}
}

// NewApp creates the config editor app.
func NewApp() *App {
	primary := []MenuItem{
		{Title: "daemon", Description: "socket path, PID file, log level, data dir", KeyPath: "daemon", ConfigFile: "meept.json5"},
		{Title: "transport", Description: "RPC/HTTP toggles, addresses, endpoints", KeyPath: "transport", ConfigFile: "meept.json5"},
		{Title: "llm", Description: "budget, broker, adaptive timeout, context firewall, cache", KeyPath: "llm", ConfigFile: "meept.json5"},
		{Title: "models", Description: "default model, providers, credentials, runtime", KeyPath: "models", ConfigFile: "models.json5"},
		{Title: "memory", Description: "backend, episodic/task/personality, embeddings, limits", KeyPath: "memory", ConfigFile: "meept.json5"},
		{Title: "security", Description: "sanitization, path restrictions, tirith, audit", KeyPath: "security", ConfigFile: "meept.json5"},
		{Title: "projects", Description: "worktrees, project registration (fence switch is under security, #195)", KeyPath: "projects", ConfigFile: "meept.json5"},
		{Title: "mcp servers", Description: "MCP server definitions (stdio/http)", KeyPath: "mcp_servers", ConfigFile: "mcp_servers.json5"},
		{Title: "client / tui", Description: "connection, keybindings, vim, rendering, chat", KeyPath: "client", ConfigFile: "client.json5"},
		{Title: "oauth", Description: "connected providers, tokens, status", KeyPath: "oauth", ConfigFile: "oauth"},
		{Title: "scheduler", Description: "timezone", KeyPath: "scheduler", ConfigFile: "meept.json5"},
		{Title: "stt", Description: "speech-to-text engine and recording", KeyPath: "stt", ConfigFile: "meept.json5"},
		{Title: "voice", Description: "voice sidecar, supervisor gate, telephony", KeyPath: "voice", ConfigFile: "meept.json5"},
		{Title: "reasoning", Description: "tier budget tokens for reasoning/thinking", KeyPath: "reasoning", ConfigFile: "meept.json5"},
	}

	advanced := []MenuItem{
		{Title: "multiagent", Description: "dispatcher/classifier models, memory refs", KeyPath: "multiagent", ConfigFile: "meept.json5"},
		{Title: "agent loop", Description: "progress, cache, errors, review, validation, watchdog, queues", KeyPath: "agent", ConfigFile: "meept.json5"},
		{Title: "queue", Description: "db path, max retries", KeyPath: "queue", ConfigFile: "meept.json5"},
		{Title: "workers", Description: "pool size, idle timeout, capabilities", KeyPath: "workers", ConfigFile: "meept.json5"},
		{Title: "isolation", Description: "sandbox dir, auto git init", KeyPath: "isolation", ConfigFile: "meept.json5"},
		{Title: "workspace", Description: "base dir, auto commit settings", KeyPath: "workspace", ConfigFile: "meept.json5"},
		{Title: "skills", Description: "search paths, auto reload", KeyPath: "skills", ConfigFile: "meept.json5"},
		{Title: "orchestrator", Description: "max plan steps, timeouts", KeyPath: "orchestrator", ConfigFile: "meept.json5"},
		{Title: "compaction", Description: "context compaction model, tokens, ratios", KeyPath: "compaction", ConfigFile: "meept.json5"},
		{Title: "session", Description: "persistence, branching, auto fork", KeyPath: "session", ConfigFile: "meept.json5"},
		{Title: "code intel", Description: "AST cache, LSP servers", KeyPath: "code_intel", ConfigFile: "meept.json5"},
		{Title: "telegram", Description: "bot token, allowed users", KeyPath: "telegram", ConfigFile: "meept.json5"},
		{Title: "web", Description: "host, port, secret key", KeyPath: "web", ConfigFile: "meept.json5"},
		{Title: "mcp toggle", Description: "MCP enabled, config file path", KeyPath: "mcp", ConfigFile: "meept.json5"},
		{Title: "plugins", Description: "enabled, directory", KeyPath: "plugins", ConfigFile: "meept.json5"},
		{Title: "self-improve", Description: "AI infra, sandbox, safety, detection", KeyPath: "selfimprove", ConfigFile: "meept.json5"},
		{Title: "shadow", Description: "shadowing, teacher, quality, adapters", KeyPath: "shadow", ConfigFile: "meept.json5"},
		{Title: "distributed memory", Description: "mode, sync, distillation", KeyPath: "distributed_memory", ConfigFile: "meept.json5"},
		{Title: "q agent", Description: "thresholds, notifications, analysis", KeyPath: "q_agent", ConfigFile: "meept.json5"},
		{Title: "tooling", Description: "sidecar agent config", KeyPath: "tooling", ConfigFile: "meept.json5"},
		{Title: "calendar", Description: "Google OAuth, reminders", KeyPath: "calendar", ConfigFile: "meept.json5"},
		{Title: "memvid", Description: "endpoint, data dir, timeout", KeyPath: "memvid", ConfigFile: "meept.json5"},
		{Title: "presets", Description: "temperature/preset profiles", KeyPath: "presets", ConfigFile: "presets.json5"},
		{Title: "compression", Description: "prompt compression for tool outputs and conversation", KeyPath: "agent.compression", ConfigFile: "meept.json5"},
	}

	all := append(primary, advanced...)

	return &App{
		phase:        PhaseMenu,
		primaryItems: primary,
		allItems:     all,
		menuItems:    primary,
		showAdvanced: false,
		menuCursor:   0,
		styles:       defaultStyles(),
		sectionCache: make(map[string]*SectionModel),
	}
}

func (a *App) Phase() Phase           { return a.phase }
func (a *App) Section() *SectionModel { return a.section }

func (a *App) MenuItems() []MenuItem { return a.menuItems }
func (a *App) MenuCursor() int       { return a.menuCursor }

func (a *App) ToggleAdvanced() {
	a.showAdvanced = !a.showAdvanced
	if a.showAdvanced {
		a.menuItems = a.allItems
	} else {
		a.menuItems = a.primaryItems
	}
	if a.menuCursor >= len(a.menuItems) {
		a.menuCursor = len(a.menuItems) - 1
	}
}

func (a *App) SelectSection(idx int) {
	if idx < 0 || idx >= len(a.menuItems) {
		return
	}
	item := a.menuItems[idx]

	// Stash the current section if it has unsaved changes
	a.stashCurrentSection()

	// Check cache first — restore previously dirty section
	if cached, ok := a.sectionCache[item.KeyPath]; ok {
		a.section = cached
		a.phase = PhaseSection
		return
	}

	// Build fresh from disk
	fields := BuildSectionFields(item.KeyPath)
	a.section = NewSectionModel(item.Title, item.KeyPath, item.ConfigFile, fields)
	a.phase = PhaseSection
}

func (a *App) BackToMenu() {
	// Stash the current section if it has unsaved changes
	a.stashCurrentSection()
	a.section = nil
	a.editor = nil
	a.errMsg = ""
	a.phase = PhaseMenu
}

// stashCurrentSection saves the current section into the cache if it has unsaved
// changes. Clean sections are not cached since they can be rebuilt from disk.
func (a *App) stashCurrentSection() {
	if a.section != nil && a.section.IsDirty() && !a.section.IsDrilldown() {
		a.sectionCache[a.section.SectionKey()] = a.section
	}
}

// rebuildCurrentSection rebuilds the fields for the current section from the
// live data source. This is used by sections like "oauth" where actions
// (connect/disconnect) change the underlying state and the display needs to
// reflect the new status.
func (a *App) rebuildCurrentSection() {
	if a.section == nil {
		return
	}
	keyPath := a.section.SectionKey()
	fields := BuildSectionFields(keyPath)
	a.section = NewSectionModel(
		a.section.Title(),
		a.section.SectionKey(),
		a.section.ConfigFile(),
		fields,
	)
}

// rebuildParentSection rebuilds the parent section (from drilldown context)
// so that the drilldown items reflect the latest state. This is used after
// executing an action in a drilldown sub-section where the underlying data
// has changed (e.g., disconnecting an OAuth provider).
func (a *App) rebuildParentSection() {
	if a.parentSection == nil {
		return
	}
	keyPath := a.parentSection.SectionKey()
	fields := BuildSectionFields(keyPath)
	a.parentSection = NewSectionModel(
		a.parentSection.Title(),
		a.parentSection.SectionKey(),
		a.parentSection.ConfigFile(),
		fields,
	)
}

// --- bubbletea.Model interface ---

func (a *App) Init() tea.Cmd {
	return nil
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		return a, nil
	case tea.KeyPressMsg:
		return a.handleKey(msg)
	}
	return a, nil
}

func (a *App) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch a.phase {
	case PhaseMenu:
		return a.handleMenuKey(msg)
	case PhaseSection:
		return a.handleSectionKey(msg)
	case PhaseEditor:
		return a.handleEditorKey(msg)
	case PhaseDrilldown:
		return a.handleDrilldownKey(msg)
	case PhaseConfirmSave:
		return a.handleConfirmKey(msg)
	}
	return a, nil
}

func (a *App) handleMenuKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		a.phase = PhaseQuitting
		return a, tea.Quit
	case "up", "k":
		if a.menuCursor > 0 {
			a.menuCursor--
		}
	case "down", "j":
		if a.menuCursor < len(a.menuItems)-1 {
			a.menuCursor++
		}
	case "enter":
		a.SelectSection(a.menuCursor)
	case "a":
		a.ToggleAdvanced()
	case "?":
		a.helpVisible = !a.helpVisible
	}
	return a, nil
}

func (a *App) handleSectionKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc":
		// If we have a parent section (came from drilldown), go back to it
		if a.parentSection != nil {
			a.section = a.parentSection
			a.parentSection = nil
			a.phase = PhaseDrilldown
			return a, nil
		}
		// Otherwise, check if we need to save before going back to menu
		if a.section != nil && a.section.IsDirty() {
			a.phase = PhaseConfirmSave
			return a, nil
		}
		a.BackToMenu()
	case "up", "k":
		if a.section != nil {
			a.section.MoveUp()
		}
	case "down", "j":
		if a.section != nil {
			a.section.MoveDown()
		}
	case "enter":
		if a.section != nil {
			f := a.section.CurrentField()
			if f == nil {
				return a, nil
			}
			// Action fields execute immediately without entering the editor.
			if af, ok := f.(*ActionField); ok {
				if err := af.Activate(); err != nil {
					a.errMsg = err.Error()
				}
				// If this is a drilldown sub-section, rebuild the parent
				// section (which contains the drilldown field with provider
				// items) and navigate back to it so the updated status is
				// visible in the drilldown list.
				if a.parentSection != nil {
					a.rebuildParentSection()
					a.section = a.parentSection
					a.parentSection = nil
					a.phase = PhaseDrilldown
					return a, nil
				}
				// Top-level section: rebuild in place.
				a.rebuildCurrentSection()
				return a, nil
			}
			if f.Type() == FieldDrilldown {
				df := f.(*DrilldownField)
				if len(df.Items) == 0 {
					return a, nil
				}
				a.drilldownField = df
				a.drilldownItems = df.Items
				a.drilldownCursor = 0
				a.phase = PhaseDrilldown
			} else {
				a.editor = NewFieldEditor(f)
				a.phase = PhaseEditor
			}
		}
	case "d":
		if a.section != nil {
			f := a.section.CurrentField()
			if f != nil {
				f.Reset()
			}
		}
	case "s":
		if a.section != nil && a.section.IsDirty() {
			a.phase = PhaseConfirmSave
			return a, nil
		}
	case "?":
		a.helpVisible = !a.helpVisible
	}
	return a, nil
}

func (a *App) handleEditorKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if a.editor == nil {
		a.phase = PhaseSection
		return a, nil
	}
	f := a.editor.field
	switch f.Type() {
	case FieldToggle:
		switch msg.String() {
		case " ", "enter":
			a.editor.Toggle()
			a.phase = PhaseSection
			a.editor = nil
		case "q", "esc":
			if err := a.editor.Cancel(); err != nil {
				slog.Warn("configui: editor cancel failed", "error", err)
			}
			a.phase = PhaseSection
			a.editor = nil
		}
	case FieldSelect:
		switch msg.String() {
		case "up", "k":
			a.editor.SelectUp()
		case "down", "j":
			a.editor.SelectDown()
		case "enter":
			a.editor.ConfirmSelect()
			a.phase = PhaseSection
			a.editor = nil
		case "q", "esc":
			if err := a.editor.Cancel(); err != nil {
				slog.Warn("configui: editor cancel failed", "error", err)
			}
			a.phase = PhaseSection
			a.editor = nil
		}
	case FieldMultiSelect:
		switch msg.String() {
		case "up", "k":
			a.editor.MultiSelectUp()
		case "down", "j":
			a.editor.MultiSelectDown()
		case " ":
			a.editor.ToggleMultiSelectOption(a.editor.MultiSelectCursor())
		case "enter":
			a.phase = PhaseSection
			a.editor = nil
		case "q", "esc":
			if err := a.editor.Cancel(); err != nil {
				slog.Warn("configui: editor cancel failed", "error", err)
			}
			a.phase = PhaseSection
			a.editor = nil
		}
	case FieldText, FieldMasked, FieldNumber, FieldFloat, FieldDuration:
		switch msg.String() {
		case "enter":
			if err := a.editor.ConfirmInput(); err != nil {
				slog.Warn("configui: editor confirm failed", "error", err)
			}
			a.phase = PhaseSection
			a.editor = nil
		case "esc":
			if err := a.editor.Cancel(); err != nil {
				slog.Warn("configui: editor cancel failed", "error", err)
			}
			a.phase = PhaseSection
			a.editor = nil
		default:
			// Simplistic text input: accumulate chars, backspace removes last char.
			if msg.String() == "backspace" {
				if len(a.editor.input) > 0 {
					a.editor.input = a.editor.input[:len(a.editor.input)-1]
				}
			} else if len(msg.String()) == 1 {
				a.editor.input += msg.String()
			}
		}
	}
	return a, nil
}

func (a *App) handleDrilldownKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "esc":
		// Sync the modified drilldown field back to the section's field list
		// so that IsDirty() detects changes made in the drilldown view
		if a.section != nil && a.drilldownField != nil {
			for i, f := range a.section.fields {
				if f.Type() == FieldDrilldown && f.Key() == a.drilldownField.Key() {
					a.section.fields[i] = a.drilldownField
					break
				}
			}
		}
		a.drilldownField = nil
		a.drilldownItems = nil
		a.drilldownCursor = 0
		a.parentSection = nil // Clear parent when going back from drilldown to section
		a.phase = PhaseSection
	case "up", "k":
		if a.drilldownCursor > 0 {
			a.drilldownCursor--
		}
	case "down", "j":
		if a.drilldownCursor < len(a.drilldownItems)-1 {
			a.drilldownCursor++
		}
	case "enter":
		if a.drilldownCursor >= 0 && a.drilldownCursor < len(a.drilldownItems) {
			item := a.drilldownItems[a.drilldownCursor]
			if len(item.Fields) == 0 {
				return a, nil
			}
			// Create a sub-section model for this item's fields with the
			// drilldown prefix set so saves route to the correct nested path.
			prefix := a.drilldownField.Key() + "." + item.Name
			// For single-item sub-struct drilldowns (e.g., agent.cache), field keys
			// already include the sub-struct name (e.g., "cache.enabled"), so the
			// prefix should be the section key to produce "agent.cache.enabled".
			if len(a.drilldownItems) == 1 && item.Name == a.drilldownField.Key() {
				prefix = a.section.SectionKey()
			}
			// For map[string]string drilldowns (e.g., vim.normal), the prefix
			// should be the drilldown field key itself (the map path), not
			// mapPath.mapKey, so the save handler can find and rebuild the map.
			if isMapStringStringDrilldown(a.drilldownField) {
				prefix = a.drilldownField.Key()
			}
			title := a.section.Title() + " > " + a.drilldownField.Label() + " > " + item.Name

			// Save the parent section for back navigation
			a.parentSection = a.section

			if sliceKeypath := detectStringSliceDrilldown(a.drilldownField, a.section.SectionKey()); sliceKeypath != "" {
				// String slice drilldown: pass all items and the slice keypath
				// so the save handler can reconstruct the full []string.
				a.section = NewStringSliceDrilldownSectionModel(
					title, a.section.SectionKey(), a.section.ConfigFile(),
					prefix, sliceKeypath,
					item.Fields, a.drilldownItems,
				)
			} else if isMapStringStringDrilldown(a.drilldownField) {
				// map[string]string drilldown: pass all items so the save handler
				// can rebuild the full map. Prefix is the map field path.
				a.section = NewMapStringStringDrilldownSectionModel(
					title, a.section.SectionKey(), a.section.ConfigFile(),
					prefix, prefix, item.Fields, a.drilldownItems,
				)
			} else {
				a.section = NewDrilldownSectionModel(title, a.section.SectionKey(), a.section.ConfigFile(), prefix, item.Fields)
			}
			a.phase = PhaseSection
		}
	case "n":
		a.drilldownItems = append(a.drilldownItems, DrilldownItem{
			Name:   "new item",
			Fields: []Field{},
		})
		if a.drilldownField != nil {
			a.drilldownField.Items = a.drilldownItems
		}
		a.drilldownCursor = len(a.drilldownItems) - 1
	case "d":
		if len(a.drilldownItems) == 0 {
			return a, nil
		}
		if a.drilldownCursor < 0 || a.drilldownCursor >= len(a.drilldownItems) {
			return a, nil
		}
		a.drilldownItems = append(a.drilldownItems[:a.drilldownCursor], a.drilldownItems[a.drilldownCursor+1:]...)
		if a.drilldownField != nil {
			a.drilldownField.Items = a.drilldownItems
		}
		if a.drilldownCursor >= len(a.drilldownItems) && a.drilldownCursor > 0 {
			a.drilldownCursor--
		}
	}
	return a, nil
}

func (a *App) handleConfirmKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "y":
		if a.section != nil {
			if err := SaveSection(a.section); err != nil {
				a.errMsg = err.Error()
				return a, nil
			}
			// Remove from cache after successful save (section is now clean)
			delete(a.sectionCache, a.section.SectionKey())
		}
		a.errMsg = ""
		a.BackToMenu()
	case "n":
		if a.section != nil {
			// Reset all fields
			for _, f := range a.section.Fields() {
				f.Reset()
			}
			// Remove from cache after discard (section is now clean)
			delete(a.sectionCache, a.section.SectionKey())
		}
		a.errMsg = ""
		a.BackToMenu()
	case "esc":
		a.phase = PhaseSection
	}
	return a, nil
}

func (a *App) View() tea.View {
	switch a.phase {
	case PhaseMenu:
		return tea.NewView(a.viewMenu())
	case PhaseSection:
		return tea.NewView(a.viewSection())
	case PhaseEditor:
		return tea.NewView(a.viewEditor())
	case PhaseConfirmSave:
		return tea.NewView(a.viewConfirm())
	case PhaseDrilldown:
		return tea.NewView(a.viewDrilldown())
	case PhaseQuitting:
		return tea.NewView("saving...")
	}
	return tea.NewView("")
}

func (a *App) viewMenu() string {
	var b strings.Builder
	b.WriteString(a.styles.title.Render("meept config") + "\n\n")
	for i, item := range a.menuItems {
		cursor := "  "
		style := a.styles.unselected
		if i == a.menuCursor {
			cursor = "> "
			style = a.styles.selected
		}
		fmt.Fprintf(&b, "%s%s  %s\n", cursor, style.Render(item.Title), a.styles.label.Render(item.Description))
	}
	b.WriteString("\n" + a.styles.help.Render("up/down navigate  enter select  a toggle advanced  ? help  q quit"))
	if a.helpVisible {
		b.WriteString("\n\n" + a.styles.title.Render("key bindings") + "\n")
		b.WriteString("  up/down, j/k   navigate menu\n")
		b.WriteString("  enter           select section\n")
		b.WriteString("  a               toggle advanced sections\n")
		b.WriteString("  q               quit\n")
		b.WriteString("  ?               toggle this help\n")
	}
	return b.String()
}

func (a *App) viewSection() string {
	if a.section == nil {
		return ""
	}
	// Add unsaved indicator to breadcrumb
	unsavedMarker := ""
	if a.section.IsDirty() {
		unsavedMarker = " " + a.styles.dirtyMarker.Render("(unsaved)")
	}
	var b2 strings.Builder
	b2.WriteString(a.styles.breadcrumb.Render("meept config > ") + a.styles.title.Render(a.section.Title()) + unsavedMarker + "\n\n")
	if a.errMsg != "" {
		b2.WriteString(a.styles.dirtyMarker.Render("error: "+a.errMsg) + "\n\n")
	}
	for i, f := range a.section.Fields() {
		cursor := "  "
		style := a.styles.unselected
		if i == a.section.Cursor() {
			cursor = "> "
			style = a.styles.selected
		}
		dirty := ""
		if f.IsDirty() {
			dirty = a.styles.dirtyMarker.Render(" *")
		}
		fmt.Fprintf(&b2, "%s%s  %s%s\n", cursor, style.Render(f.Label()), a.styles.value.Render(f.Display()), dirty)
	}
	// Context-aware help text for drilldown sub-sections vs top-level sections
	if a.section.IsDrilldown() {
		b2.WriteString("\n" + a.styles.help.Render("up/down navigate  enter edit  s save  d reset  esc to drilldown list  ? help"))
	} else {
		b2.WriteString("\n" + a.styles.help.Render("up/down navigate  enter edit  s save  d reset  ? help  esc back  q back"))
	}
	if a.helpVisible {
		b2.WriteString("\n\n" + a.styles.title.Render("key bindings") + "\n")
		b2.WriteString("  up/down, j/k   navigate fields\n")
		b2.WriteString("  enter           edit field / drill into sub-section\n")
		b2.WriteString("  s               save changes\n")
		b2.WriteString("  d               reset field to original value\n")
		b2.WriteString("  esc/q           back to parent menu (prompts to save if dirty)\n")
		b2.WriteString("  ?               toggle this help\n")
	}
	return b2.String()
}

func (a *App) viewEditor() string {
	if a.editor == nil || a.editor.field == nil {
		return ""
	}
	f := a.editor.field
	var b strings.Builder
	b.WriteString(a.styles.breadcrumb.Render("meept config > "+a.section.Title()+" > ") + a.styles.title.Render(f.Label()) + "\n\n")

	switch f.Type() {
	case FieldToggle:
		cur := "[ ] disabled"
		if f.Get() == "true" {
			cur = "[*] enabled"
		}
		b.WriteString(cur + "\n\n")
		b.WriteString(a.styles.help.Render("space/enter toggle  esc cancel"))
	case FieldSelect:
		sf := f.(*SelectField)
		for i, opt := range sf.Options {
			cursor := "  "
			if i == a.editor.SelectCursor() {
				cursor = "> "
			}
			prefix := "[ ] "
			if opt == f.Get() {
				prefix = "[*] "
			}
			fmt.Fprintf(&b, "%s%s%s\n", cursor, prefix, opt)
		}
		b.WriteString("\n" + a.styles.help.Render("up/down navigate  enter confirm  esc cancel"))
	case FieldText, FieldMasked, FieldNumber, FieldFloat, FieldDuration:
		display := a.editor.InputValue()
		if f.Type() == FieldMasked && display != "" {
			display = "......"
		}
		b.WriteString("> " + display + "\n\n")
		b.WriteString(a.styles.help.Render("type value  enter confirm  esc cancel"))
	}

	return b.String()
}

func (a *App) viewConfirm() string {
	s := a.styles.title.Render("save changes?") + "\n\n"
	if a.errMsg != "" {
		s += a.styles.dirtyMarker.Render("error: "+a.errMsg) + "\n\n"
	}
	s += "  y - save\n"
	s += "  n - discard\n"
	s += "  esc - cancel\n"
	return s
}

func (a *App) viewDrilldown() string {
	if a.section == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(a.styles.breadcrumb.Render("meept config > "+a.section.Title()+" > ") + a.styles.title.Render(a.drilldownField.Label()) + "\n\n")

	if len(a.drilldownItems) == 0 {
		b.WriteString("  (no items)\n\n")
	} else {
		for i, item := range a.drilldownItems {
			cursor := "  "
			style := a.styles.unselected
			if i == a.drilldownCursor {
				cursor = "> "
				style = a.styles.selected
			}
			fmt.Fprintf(&b, "%s%s  %s\n", cursor, style.Render(item.Name), a.styles.value.Render(fmt.Sprintf("[%d fields]", len(item.Fields))))
		}
	}

	b.WriteString("\n" + a.styles.help.Render("up/down navigate  enter view details  n new  d delete  esc back"))
	return b.String()
}

// sectionAliases maps shorthand names to the menu item Title they should match.
var sectionAliases = map[string]string{
	"mcp":       "mcp servers",
	"tui":       "client / tui",
	"client":    "client / tui",
	"agent":     "agent loop",
	"self":      "self-improve",
	"selfimp":   "self-improve",
	"q":         "q agent",
	"distmem":   "distributed memory",
	"mcpserver": "mcp servers",
	"menubar":   "client / tui",
	"oauth":     "oauth",
	"stt":       "stt",
	"speech":    "stt",
}

// JumpToSection searches allItems for a matching section and selects it.
// It tries matching in order: exact Title, alias map, exact KeyPath,
// case-insensitive prefix match on Title, case-insensitive prefix match on KeyPath.
// If the matched item is an advanced section, advanced mode is enabled first.
// Returns true if a section was found and selected.
func (a *App) JumpToSection(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))

	// 1. Exact Title match across all items.
	for i, item := range a.allItems {
		if strings.EqualFold(item.Title, lower) {
			a.ensureVisible(i)
			a.SelectSection(a.indexInMenu(item))
			return true
		}
	}

	// 2. Alias match (checked before KeyPath so e.g. "mcp" resolves to
	//    "mcp servers" instead of the "mcp toggle" advanced item).
	if resolved, ok := sectionAliases[lower]; ok {
		for i, item := range a.allItems {
			if strings.EqualFold(item.Title, resolved) {
				a.ensureVisible(i)
				a.SelectSection(a.indexInMenu(item))
				return true
			}
		}
	}

	// 3. Exact KeyPath match.
	for i, item := range a.allItems {
		if strings.EqualFold(item.KeyPath, lower) {
			a.ensureVisible(i)
			a.SelectSection(a.indexInMenu(item))
			return true
		}
	}

	// 4. Case-insensitive prefix match on Title.
	for i, item := range a.allItems {
		if strings.HasPrefix(strings.ToLower(item.Title), lower) {
			a.ensureVisible(i)
			a.SelectSection(a.indexInMenu(item))
			return true
		}
	}

	// 5. Case-insensitive prefix match on KeyPath.
	for i, item := range a.allItems {
		if strings.HasPrefix(strings.ToLower(item.KeyPath), lower) {
			a.ensureVisible(i)
			a.SelectSection(a.indexInMenu(item))
			return true
		}
	}

	return false
}

// ensureVisible makes sure the item at allItems index i is visible in menuItems
// by enabling advanced mode if the item is not in primaryItems.
func (a *App) ensureVisible(allIdx int) {
	item := a.allItems[allIdx]
	for _, p := range a.primaryItems {
		if p.Title == item.Title {
			// Item is in primary; ensure advanced is off.
			if a.showAdvanced {
				a.showAdvanced = false
				a.menuItems = a.primaryItems
			}
			return
		}
	}
	// Item is advanced-only; enable advanced mode.
	if !a.showAdvanced {
		a.showAdvanced = true
		a.menuItems = a.allItems
	}
}

// indexInMenu returns the index of item within the current menuItems slice.
func (a *App) indexInMenu(item MenuItem) int {
	for i, mi := range a.menuItems {
		if mi.Title == item.Title && mi.KeyPath == item.KeyPath {
			return i
		}
	}
	return 0
}

// detectStringSliceDrilldown checks whether a DrilldownField represents a
// []string slice by inspecting its items: all items must have exactly one
// text field, and all must share the same field key. If so, it returns the
// config keypath (sectionKey + "." + field.Key()) where the []string should
// be persisted. Returns "" if the field is not a string-slice drilldown.
func detectStringSliceDrilldown(df *DrilldownField, sectionKey string) string {
	if len(df.Items) == 0 {
		return ""
	}
	var fieldKey string
	for _, item := range df.Items {
		if len(item.Fields) != 1 {
			return ""
		}
		f := item.Fields[0]
		if f.Type() != FieldText {
			return ""
		}
		if fieldKey == "" {
			fieldKey = f.Key()
		} else if f.Key() != fieldKey {
			return ""
		}
	}
	return sectionKey + "." + df.Key()
}

// isMapStringStringDrilldown returns true if the DrilldownField represents a
// map[string]string (indicated by MapStringStringKey being set).
func isMapStringStringDrilldown(df *DrilldownField) bool {
	return df.MapStringStringKey != ""
}

// RunApp launches the config editor TUI.
func RunApp() error {
	app := NewApp()
	p := tea.NewProgram(app)
	_, err := p.Run()
	return err
}

// RunWithSection creates the config editor TUI and jumps directly to the
// named section. If the section name is unknown, it prints an error and
// falls back to the main menu.
func RunWithSection(section string) error {
	app := NewApp()
	if section != "" {
		if !app.JumpToSection(section) {
			slog.Warn("unknown config section; opening main menu", "section", section)
		}
	}
	p := tea.NewProgram(app)
	_, err := p.Run()
	return err
}
