package tui

import (
	"errors"
	"fmt"
	"image/color"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/components/palette"
	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/viz"
	"github.com/bhodgens/meept/theme"
)

// Palette is the resolved role set for one theme variant. Every field is a
// finished color ready to hand to lipgloss styles. Roles mirror the frozen
// role list in theme.FrozenRoles; see theme/tokens.json5 for the values.
type Palette struct {
	Primary       color.Color // brand orange (titles, highlights, focus)
	PrimaryBright color.Color // hover/bright variant of primary
	PrimaryDark   color.Color // pressed/dark variant of primary
	PrimaryGlow   color.Color // glow/halo around primary elements
	Accent        color.Color // secondary highlight (amber family)
	Secondary     color.Color // supporting green
	Success       color.Color // success states
	Warning       color.Color // warning states
	ErrorC        color.Color // error states (Styles.Error takes the short name)
	Info          color.Color // informational accents (blue family)
	Background    color.Color // app background
	Surface       color.Color // panel/card surface
	SurfaceAlt    color.Color // alternate surface (nested panels, rows)
	Border        color.Color // borders and dividers
	TextPrimary   color.Color // primary text
	TextMuted     color.Color // muted text
	TerminalGreen color.Color // terminal-style green output
	TerminalAmber color.Color // terminal-style amber output
}

// The palette state is written by SetPalette at startup (NewApp) and by
// ApplyTheme at runtime (live swap, leaf 06). The vars below are guarded by
// paletteMu so a runtime swap on the program goroutine never tears against a
// concurrent read; reads take the RLock via Current()/PaletteNames.
var (
	paletteOnce     sync.Once
	paletteTokens   theme.Tokens
	errPaletteParse error

	paletteMu sync.RWMutex

	// Initialized as a var initializer (not in init()): styles.go's Color*
	// vars call Current(), and Go initializes same-package vars in
	// dependency order, guaranteeing currentPalette exists first. An init()
	// function would run after all var initializers and nil-panic.
	currentPalette = newDefaultPalette()
)

// newDefaultPalette returns the built-in fallback palette: the historical
// styles.go literals for the ten legacy roles, plus conservative companions
// for the eight roles the legacy block never had.
func newDefaultPalette() *Palette {
	return &Palette{
		Primary:       lipgloss.Color("#F97316"), // orange
		PrimaryBright: lipgloss.Color("#FB923C"), // orange-400
		PrimaryDark:   lipgloss.Color("#C2410C"), // orange-700
		PrimaryGlow:   lipgloss.Color("#FDBA74"), // orange-300
		Accent:        lipgloss.Color("#F59E0B"), // amber
		Secondary:     lipgloss.Color("#10B981"), // green
		Success:       lipgloss.Color("#10B981"), // green
		Warning:       lipgloss.Color("#F59E0B"), // amber
		ErrorC:        lipgloss.Color("#EF4444"), // red
		Info:          lipgloss.Color("#3B82F6"), // blue
		Background:    lipgloss.Color("#1F2937"), // dark gray
		Surface:       lipgloss.Color("#111827"), // gray-900
		SurfaceAlt:    lipgloss.Color("#1F2937"), // gray-800
		Border:        lipgloss.Color("#374151"), // medium gray
		TextPrimary:   lipgloss.Color("#E5E7EB"), // light gray
		TextMuted:     lipgloss.Color("#6B7280"), // gray
		TerminalGreen: lipgloss.Color("#10B981"), // green
		TerminalAmber: lipgloss.Color("#F59E0B"), // amber
	}
}

// loadTokens resolves the theme tokens exactly once. Leaf 07 (C6): the
// source is theme.Registry() — built-ins merged with the user file
// ~/.meept/theme.json5 — not the raw embed, so user variants join palette
// validation for free. Registry() itself is once-cached and never fails;
// errPaletteParse stays only for the empty-registry guard (embedded tokens
// unusable). SetPalette surfaces it.
func loadTokens() (theme.Tokens, error) {
	paletteOnce.Do(func() {
		tokens := theme.Registry()
		if len(tokens) == 0 {
			errPaletteParse = errors.New("theme: registry empty (embedded tokens unusable)")
		}
		paletteTokens = tokens
	})
	return paletteTokens, errPaletteParse
}

// PaletteNames lists the selectable theme variants. (Kept as the frozen
// baseline set: existing pins expect exactly the required variants; the
// full registry drives validation in SetPalette/buildPalette and the
// bridges' SetVariant.)
func PaletteNames() []string {
	names := make([]string, len(theme.FrozenVariants))
	copy(names, theme.FrozenVariants)
	return names
}

// registryNames returns every selectable variant: the parsed embedded
// registry (built-ins plus any complete extra variants, theme-variants
// C1). Falls back to the frozen baseline list when tokens are unusable so
// error messages still name something.
func registryNames(tokens theme.Tokens) []string {
	if names := tokens.Names(); len(names) > 0 {
		return names
	}
	return PaletteNames()
}

// buildPalette resolves one registry variant into a Palette. Validation is
// data-driven (20261219-theme-variants C1): theme.Parse accepts any variant
// whose name matches the C1 pattern and defines exactly the frozen roles,
// so membership in the parsed registry — not the frozen baseline list —
// makes a variant selectable.
func buildPalette(tokens theme.Tokens, name string) (*Palette, error) {
	roles, ok := tokens[name]
	if !ok {
		return nil, fmt.Errorf("tui: unknown ui theme %q (valid: %s)",
			name, strings.Join(registryNames(tokens), ", "))
	}
	get := func(role string) color.Color {
		// Presence is guaranteed by theme.Parse validation.
		return lipgloss.Color(roles[role])
	}
	return &Palette{
		Primary:       get("primary"),
		PrimaryBright: get("primaryBright"),
		PrimaryDark:   get("primaryDark"),
		PrimaryGlow:   get("primaryGlow"),
		Accent:        get("accent"),
		Secondary:     get("secondary"),
		Success:       get("success"),
		Warning:       get("warning"),
		ErrorC:        get("error"),
		Info:          get("info"),
		Background:    get("background"),
		Surface:       get("surface"),
		SurfaceAlt:    get("surfaceAlt"),
		Border:        get("border"),
		TextPrimary:   get("textPrimary"),
		TextMuted:     get("textMuted"),
		TerminalGreen: get("terminalGreen"),
		TerminalAmber: get("terminalAmber"),
	}, nil
}

// SetPalette switches the active theme variant by name and repoints the
// package-level Color* style vars to match. Call it once at startup (see
// NewApp) before building styles; unknown names return an error listing the
// valid ones and leave the current palette untouched. Runtime swaps go
// through ApplyTheme, which layers the full live chain on top of this.
func SetPalette(name string) error {
	tokens, err := loadTokens()
	if err != nil {
		return fmt.Errorf("tui: load theme tokens: %w", err)
	}
	pal, err := buildPalette(tokens, name)
	if err != nil {
		return err
	}
	paletteMu.Lock()
	currentPalette = pal
	applyPalette(pal)
	paletteMu.Unlock()
	return nil
}

// Current returns the active palette. Without a prior SetPalette call this
// is the built-in default palette.
func Current() *Palette {
	paletteMu.RLock()
	defer paletteMu.RUnlock()
	if currentPalette == nil {
		// Defensive: only reachable if initialization order ever changes.
		currentPalette = newDefaultPalette()
	}
	return currentPalette
}

// ApplyTheme is the ONE canonical live theme-swap entrypoint (master C7,
// leaf 06). Startup (NewApp) and the runtime /theme command (leaf 03) both
// call it, so there is exactly one chain to keep correct:
//
//	SetPalette -> viz.SetPalette -> models.SetVariant -> palette.SetVariant
//	-> re-derive the cached *Styles in place -> repaint.
//
// Unknown names abort at the first setter, leaving the prior theme fully
// intact (every setter validates the same parsed registry first). Callable
// before any App exists — the styles rebuild and repaint are no-ops until an
// app registers, so the package-level palette state is always swapped.
//
// Concurrency: the swap mutates package vars read by the renderer, so
// production callers must invoke it from the bubbletea Update goroutine
// (the /theme handler does). The palette vars are RWMutex-guarded so
// concurrent readers never tear; the Styles re-derivation and the
// WindowSizeMsg resend happen under that guard's snapshot.
func ApplyTheme(name string) error {
	// Setter 1 (SetPalette) validates the parsed registry first and aborts
	// the chain untouched on unknown names; its applyPalette step
	// re-derives the cached *Styles singleton in place (styles.go), which
	// live-heals every component holding the same pointer — sidebar,
	// modals, autocomplete — without a restart or per-component re-seed.
	// viz and the two bridges validate identically against the same
	// tokens, so a mid-chain error is effectively unreachable; if it ever
	// fires, the earlier repoints are semantically complete (all consumers
	// resolve the same variant).
	if err := SetPalette(name); err != nil {
		return err
	}
	if err := viz.SetPalette(name); err != nil {
		return err
	}
	if err := models.SetVariant(name); err != nil {
		return err
	}
	if err := palette.SetVariant(name); err != nil {
		return err
	}

	// The repaint trigger (C7: resend WindowSizeMsg with current dims) is
	// delivered through the bubbletea Update loop — runtime callers chain
	// RepaintCmd() as the tea.Cmd returned from Update, since bubbletea v2
	// gives models no program handle to Send on directly. Palette and
	// styles state above is already swapped when this returns, so the next
	// render reflects the new theme.
	return nil
}

// RepaintCmd returns a bubbletea command resending a WindowSizeMsg with the
// live app's current dimensions — the C7 repaint trigger for callers inside
// the Update loop (leaf 03's /theme handler: `return a, tui.RepaintCmd()`).
// Returns nil before any App exists, keeping ApplyTheme callable pre-app.
func RepaintCmd() tea.Cmd {
	app := liveApp()
	if app == nil {
		return nil
	}
	w, h := app.repaintDims()
	return func() tea.Msg { return tea.WindowSizeMsg{Width: w, Height: h} }
}

// liveAppMu guards the app registration used for repaint dims. NewApp sets
// it; the program runs one app per process, so a plain pointer suffices.
var (
	liveAppMu sync.Mutex
	appRef    *App
)

func registerLiveApp(a *App) {
	liveAppMu.Lock()
	appRef = a
	liveAppMu.Unlock()
}

func liveApp() *App {
	liveAppMu.Lock()
	defer liveAppMu.Unlock()
	return appRef
}

// applyPalette repoints the exported legacy Color* vars so the hundreds of
// existing references across the TUI and cmd packages pick up the active
// palette without any call-site changes.
func applyPalette(p *Palette) {
	ColorPrimary = p.Primary
	ColorSecondary = p.Secondary
	ColorAccent = p.Accent
	ColorError = p.ErrorC
	ColorWarning = p.Warning
	ColorSuccess = p.Success
	ColorMuted = p.TextMuted
	ColorForeground = p.TextPrimary
	ColorBackground = p.Background
	ColorBorder = p.Border
	// Rebuild the cached Styles singleton in place (palette.go chain).
	// Callers hold paletteMu; components sharing the pointer heal live.
	refreshBaseStyles()
}
