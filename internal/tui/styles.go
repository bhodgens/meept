package tui

import (
	"charm.land/lipgloss/v2"
)

// Legacy color vars, repointed to the active palette by SetPalette at
// startup (see palette.go). Before SetPalette they hold the built-in
// defaults below — the same literals this package has always shipped — so
// imports and tests that never call SetPalette observe unchanged colors.
var (
	ColorPrimary    = Current().Primary     // orange
	ColorSecondary  = Current().Secondary   // green
	ColorAccent     = Current().Accent      // amber
	ColorError      = Current().ErrorC      // red
	ColorWarning    = Current().Warning     // amber
	ColorSuccess    = Current().Success     // green
	ColorMuted      = Current().TextMuted   // gray
	ColorForeground = Current().TextPrimary // light gray
	ColorBackground = Current().Background  // dark gray
	ColorSurface    = Current().Surface     // rail/panel fill
	ColorSurfaceAlt = Current().SurfaceAlt  // nested surface/modal body fill
	ColorBorder     = Current().Border      // medium gray
	ColorInfo       = Current().Info        // informational accents (blue family)
)

// Styles provides a collection of reusable lipgloss styles.
type Styles struct {
	// Base styles
	App       lipgloss.Style
	Title     lipgloss.Style
	Subtitle  lipgloss.Style
	Paragraph lipgloss.Style
	Muted     lipgloss.Style
	Error     lipgloss.Style
	Success   lipgloss.Style
	Warning   lipgloss.Style

	// Chat styles
	UserMessage      lipgloss.Style
	AssistantMessage lipgloss.Style
	SystemMessage    lipgloss.Style
	InputField       lipgloss.Style

	// Panel styles
	Panel       lipgloss.Style
	PanelTitle  lipgloss.Style
	PanelBorder lipgloss.Style

	// Status styles
	StatusBar     lipgloss.Style
	StatusRunning lipgloss.Style
	StatusStopped lipgloss.Style

	// Shell chrome styles (TUI-C1): the section rail, the context panel and
	// the status zones. Rail and panel colours come from palette roles only
	// — no literal hex, and no `info` role.
	RailActive     lipgloss.Style
	RailInactive   lipgloss.Style
	RailRule       lipgloss.Style
	PanelHeader    lipgloss.Style
	PanelRule      lipgloss.Style
	PanelTab       lipgloss.Style
	PanelTabActive lipgloss.Style
	PanelEmpty     lipgloss.Style
	// PanelBody is the panel's body text style (D-08): textPrimary on the
	// panel surface fill.
	PanelBody lipgloss.Style

	// Shell header chrome (leaf 05, C4): the surface-coloured header line,
	// its bottom rule, and the session column header.
	HeaderLine   lipgloss.Style
	ColumnHeader lipgloss.Style

	// Table styles
	TableHeader   lipgloss.Style
	TableRow      lipgloss.Style
	TableSelected lipgloss.Style

	// Tab styles
	Tab                  lipgloss.Style
	ActiveTab            lipgloss.Style
	CommandModeTab       lipgloss.Style
	CommandModeIndicator lipgloss.Style

	// Help
	HelpKey   lipgloss.Style
	HelpValue lipgloss.Style

	// Progress bar
	ProgressBar  lipgloss.Style
	ProgressFull lipgloss.Style

	// Modal styles. Every modal shares these roles: the box sits on the
	// surfaceAlt fill inside a theme-border frame, the title is primary,
	// rows are textPrimary, and the selected row label, key and
	// description all paint the SAME surfaceAlt background (C-06/C-07).
	ModalOverlay lipgloss.Style
	ModalBox     lipgloss.Style
	ModalTitle   lipgloss.Style
	ModalRule    lipgloss.Style
	// ModalItem/ModalItemSelected keep the 2-cell row padding the shared
	// list renderers (slash autocomplete, pickers) rely on.
	ModalItem         lipgloss.Style
	ModalItemSelected lipgloss.Style
	ModalItemDisabled lipgloss.Style
	// ModalRow* are the padded-free row segment styles the modal row
	// renderer composes by hand (indent + badge + label + desc + fill),
	// so a row paints one continuous surfaceAlt fill (C-07).
	ModalRow          lipgloss.Style
	ModalRowSelected  lipgloss.Style
	ModalRowDisabled  lipgloss.Style
	ModalKey          lipgloss.Style
	ModalKeySelected  lipgloss.Style
	ModalKeyDisabled  lipgloss.Style
	ModalDesc         lipgloss.Style
	ModalDescSelected lipgloss.Style
	ModalDescDisabled lipgloss.Style
	ModalEmpty        lipgloss.Style
	ModalScroll       lipgloss.Style

	// Text selection
	TextSelection lipgloss.Style

	// Queue indicators
	SteerBadge       lipgloss.Style
	FollowUpBadge    lipgloss.Style
	QueueIndicator   lipgloss.Style
	AgentActiveBadge lipgloss.Style

	// Plan state styles
	PlanStatePlanning  lipgloss.Style
	PlanStateDraft     lipgloss.Style
	PlanStatePending   lipgloss.Style
	PlanStateApproved  lipgloss.Style
	PlanStateExecuting lipgloss.Style
	PlanStateCompleted lipgloss.Style
	PlanStateConfirmed lipgloss.Style
	PlanStateFailed    lipgloss.Style
	PlanStateCancelled lipgloss.Style
}

// baseStyles is the most recent Styles built by DefaultStyles. applyPalette
// re-derives it IN PLACE on every palette switch (under paletteMu), so
// components that captured the pointer at construction — App.styles, the
// sidebar, the long-lived modals — see live-swapped colors without a
// restart (leaf 06 / master C7). nil until the first DefaultStyles call.
var baseStyles *Styles

// DefaultStyles returns the active style set, derived from the current
// palette, and registers it as the live-swap rebuild target.
func DefaultStyles() *Styles {
	paletteMu.Lock()
	defer paletteMu.Unlock()
	s := deriveStyles()
	baseStyles = s
	return s
}

// refreshBaseStyles re-derives the cached Styles singleton in place after a
// palette repoint. Called by applyPalette while paletteMu is already held —
// the Color* vars it reads were repointed moments earlier under the same
// lock, so the rebuild is internally consistent.
func refreshBaseStyles() {
	if baseStyles == nil {
		return
	}
	*baseStyles = *deriveStyles()
}

// deriveStyles builds the full style set from the package-level Color*
// vars. All reads happen inside this function, so a rebuild after
// applyPalette picks up the new palette everywhere.
func deriveStyles() *Styles {
	s := &Styles{}

	// Base styles
	s.App = lipgloss.NewStyle()

	s.Title = lipgloss.NewStyle().
		Bold(true).
		Foreground(ColorPrimary).
		MarginBottom(1)

	s.Subtitle = lipgloss.NewStyle().
		Bold(true).
		Foreground(ColorForeground)

	s.Paragraph = lipgloss.NewStyle().
		Foreground(ColorForeground)

	s.Muted = lipgloss.NewStyle().
		Foreground(ColorMuted)

	s.Error = lipgloss.NewStyle().
		Foreground(ColorError)

	s.Success = lipgloss.NewStyle().
		Foreground(ColorSuccess)

	s.Warning = lipgloss.NewStyle().
		Foreground(ColorWarning)

	// Chat styles
	s.UserMessage = lipgloss.NewStyle().
		Foreground(ColorAccent).
		PaddingLeft(2)

	s.AssistantMessage = lipgloss.NewStyle().
		Foreground(ColorForeground).
		PaddingLeft(2)

	s.SystemMessage = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Italic(true).
		PaddingLeft(2)

	s.InputField = lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(ColorBorder).
		Padding(0, 1)

	// Panel styles
	s.Panel = lipgloss.NewStyle().
		Background(ColorSurface).
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(ColorBorder).
		Padding(1, 2)

	s.PanelTitle = lipgloss.NewStyle().
		Bold(true).
		Foreground(ColorPrimary).
		MarginBottom(1)

	s.PanelBorder = lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(ColorPrimary)

	// Status styles - no background to avoid grey bar overflow
	s.StatusBar = lipgloss.NewStyle().
		Foreground(ColorForeground).
		Padding(0, 1)

	s.StatusRunning = lipgloss.NewStyle().
		Foreground(ColorSuccess).
		Bold(true)

	s.StatusStopped = lipgloss.NewStyle().
		Foreground(ColorError).
		Bold(true)

	// Shell chrome (TUI-C1). Active rail row: primary, bold. Inactive and
	// disabled rows: muted. The panel header uses the same hierarchy so the
	// two chrome columns read as one shell.
	s.RailActive = lipgloss.NewStyle().
		Foreground(ColorPrimary).
		Background(ColorSurface).
		Bold(true)

	s.RailInactive = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurface)

	s.RailRule = lipgloss.NewStyle().
		Foreground(ColorBorder).
		Background(ColorSurface)

	s.PanelHeader = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurface)

	s.PanelRule = lipgloss.NewStyle().
		Foreground(ColorBorder).
		Background(ColorSurface)

	s.PanelTab = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurface)

	s.PanelTabActive = lipgloss.NewStyle().
		Foreground(ColorPrimary).
		Background(ColorSurface).
		Bold(true)

	s.PanelEmpty = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurface).
		Italic(true)

	// Panel body text (D-08): the panel's body lines paint textPrimary on
	// the surface fill so the column reads as one surface instead of
	// terminal-default cells between the styled rules and padding.
	s.PanelBody = lipgloss.NewStyle().
		Foreground(ColorForeground).
		Background(ColorSurface)

	// Shell header chrome (leaf 05): the header line and main header sit on
	// the surface fill with primary-coloured brand segments; the column
	// header sits on surface too, with its bottom rule in border colour.
	s.HeaderLine = lipgloss.NewStyle().
		Foreground(ColorForeground).
		Background(ColorSurface)

	s.ColumnHeader = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurface)

	// Table styles
	s.TableHeader = lipgloss.NewStyle().
		Bold(true).
		Foreground(ColorPrimary).
		BorderStyle(lipgloss.NormalBorder()).
		BorderBottom(true).
		BorderForeground(ColorBorder)

	s.TableRow = lipgloss.NewStyle().
		Foreground(ColorForeground)

	s.TableSelected = lipgloss.NewStyle().
		Background(ColorPrimary).
		Foreground(ColorForeground).
		Bold(true)

	// Tab styles
	s.Tab = lipgloss.NewStyle().
		Padding(0, 2).
		Foreground(ColorMuted)

	s.ActiveTab = lipgloss.NewStyle().
		Padding(0, 2).
		Foreground(ColorPrimary).
		Bold(true).
		Underline(true)

	s.CommandModeTab = lipgloss.NewStyle().
		Padding(0, 2).
		Foreground(ColorAccent).
		Bold(true).
		Background(ColorSurfaceAlt)

	s.CommandModeIndicator = lipgloss.NewStyle().
		Foreground(ColorForeground).
		Background(ColorAccent).
		Bold(true).
		Padding(0, 1)

	// Help styles - orange for keys and special characters
	s.HelpKey = lipgloss.NewStyle().
		Foreground(ColorPrimary).
		Bold(true)

	s.HelpValue = lipgloss.NewStyle().
		Foreground(ColorForeground)

	// Progress bar
	s.ProgressBar = lipgloss.NewStyle().
		Background(ColorBorder)

	s.ProgressFull = lipgloss.NewStyle().
		Background(ColorPrimary)

	// Modal styles. Repointed off the old literal hexes onto theme roles
	// (C-06/C-07/C-08/C-11): the box body is the surfaceAlt fill inside the
	// border role, the title is primary (PanelTitle's role), and the
	// selected row's label + key + description all share the surfaceAlt
	// background so one row never paints two fills.
	s.ModalOverlay = lipgloss.NewStyle().
		Background(ColorBackground)

	s.ModalBox = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ColorBorder).
		Padding(1, 2).
		Background(ColorSurfaceAlt)

	s.ModalTitle = lipgloss.NewStyle().
		Bold(true).
		Foreground(ColorPrimary).
		Background(ColorSurfaceAlt).
		MarginBottom(1)

	s.ModalRule = lipgloss.NewStyle().
		Foreground(ColorBorder).
		Background(ColorSurfaceAlt)

	s.ModalItem = lipgloss.NewStyle().
		PaddingLeft(2).
		Foreground(ColorForeground).
		Background(ColorSurfaceAlt)

	s.ModalItemSelected = lipgloss.NewStyle().
		PaddingLeft(2).
		Background(ColorSurfaceAlt).
		Foreground(ColorPrimary).
		Bold(true)

	s.ModalItemDisabled = lipgloss.NewStyle().
		PaddingLeft(2).
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt)

	s.ModalRow = lipgloss.NewStyle().
		Background(ColorSurfaceAlt)

	s.ModalRowSelected = lipgloss.NewStyle().
		Background(ColorSurfaceAlt).
		Foreground(ColorPrimary).
		Bold(true)

	s.ModalRowDisabled = lipgloss.NewStyle().
		Background(ColorSurfaceAlt).
		Foreground(ColorMuted)

	s.ModalKey = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt)

	s.ModalKeySelected = lipgloss.NewStyle().
		Foreground(ColorPrimary).
		Background(ColorSurfaceAlt).
		Bold(true)

	s.ModalKeyDisabled = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt)

	s.ModalDesc = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt)

	s.ModalDescSelected = lipgloss.NewStyle().
		Foreground(ColorForeground).
		Background(ColorSurfaceAlt)

	s.ModalDescDisabled = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt)

	s.ModalEmpty = lipgloss.NewStyle().
		PaddingLeft(2).
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt).
		Italic(true)

	s.ModalScroll = lipgloss.NewStyle().
		PaddingLeft(2).
		Foreground(ColorMuted).
		Background(ColorSurfaceAlt)

	// Text selection - reverse colors for visibility
	s.TextSelection = lipgloss.NewStyle().
		Foreground(ColorBackground).
		Background(ColorPrimary)

	// Queue indicators
	s.SteerBadge = lipgloss.NewStyle().
		Background(ColorError).
		Foreground(ColorForeground).
		Padding(0, 1).
		Bold(true)

	s.FollowUpBadge = lipgloss.NewStyle().
		Background(ColorSuccess).
		Foreground(ColorForeground).
		Padding(0, 1)

	s.QueueIndicator = lipgloss.NewStyle().
		Foreground(ColorMuted).
		Italic(true)

	s.AgentActiveBadge = lipgloss.NewStyle().
		Background(ColorMuted).
		Foreground(ColorForeground).
		Padding(0, 1).
		Bold(true)

	// Plan state styles
	s.PlanStatePlanning = lipgloss.NewStyle().
		Foreground(ColorInfo) // Blue

	s.PlanStateDraft = lipgloss.NewStyle().
		Foreground(ColorMuted) // Gray

	s.PlanStatePending = lipgloss.NewStyle().
		Foreground(ColorInfo) // Blue

	s.PlanStateApproved = lipgloss.NewStyle().
		Foreground(ColorSuccess) // Green

	s.PlanStateExecuting = lipgloss.NewStyle().
		Foreground(ColorAccent) // Amber/Yellow

	s.PlanStateCompleted = lipgloss.NewStyle().
		Foreground(ColorSuccess) // Green

	s.PlanStateConfirmed = lipgloss.NewStyle().
		Foreground(ColorSuccess). // Green
		Bold(true)

	s.PlanStateFailed = lipgloss.NewStyle().
		Foreground(ColorError) // Red

	s.PlanStateCancelled = lipgloss.NewStyle().
		Foreground(ColorMuted) // Gray

	return s
}

// RenderProgressBar renders a progress bar with the given width and percentage.
func RenderProgressBar(width int, percent float64, styles *Styles) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 1 {
		percent = 1
	}

	filled := int(float64(width) * percent)
	empty := width - filled

	bar := ""
	if filled > 0 {
		bar += styles.ProgressFull.Render(repeatChar('=', filled))
	}
	if empty > 0 {
		bar += styles.ProgressBar.Render(repeatChar('-', empty))
	}

	return "[" + bar + "]"
}

func repeatChar(c rune, n int) string {
	if n <= 0 {
		return ""
	}
	result := make([]rune, n)
	for i := range result {
		result[i] = c
	}
	return string(result)
}
