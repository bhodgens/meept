package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bhodgens/meept/internal/tui/themecache"
	"github.com/bhodgens/meept/theme"
)

// themeState is the handler's view of the active ui theme: a getter/setter
// pair over the App's in-memory client config so a second /theme in one
// session highlights the latest pick (leaf 03 status note). When the
// handler is built without an App (tests, bare CLI), state is read lazily
// from the resolved client.json5 and cached locally.
type themeState struct {
	get    func() string
	set    func(string)
	cached string
}

func (ts *themeState) current() string {
	if ts != nil && ts.get != nil {
		return ts.get()
	}
	if ts != nil && ts.cached != "" {
		return ts.cached
	}
	cfg, _ := LoadClientConfigPath() // second value is a path string, not an error
	if cfg == nil {
		// LoadClientConfigPath already warn-logs the reason (missing or
		// unparsable file, or no home dir); the SHARED default variant
		// stands — never a literal of its own, or the picker highlights a
		// theme the config would not have chosen (issue #278).
		return DefaultUITheme
	}
	return cfg.Rendering.UITheme
}

func (ts *themeState) apply(name string) {
	if ts != nil && ts.set != nil {
		ts.set(name)
		return
	}
	if ts != nil {
		ts.cached = name
	}
}

// WithThemeState wires the /theme current-value getter/setter to the App's
// in-memory client config (leaf 03): the picker highlights what the config
// carries and a successful /theme updates it, so a second /theme in one
// session shows the latest pick.
func WithThemeState(get func() string, set func(string)) CommandHandlerOption {
	return func(h *CommandHandler) {
		h.theme = themeState{get: get, set: set}
	}
}

// registryThemeNames returns every selectable variant from the theme
// registry (master C1 + leaf 07 C6: adding a tokens.json5 variant or a
// ~/.meept/theme.json5 user variant needs zero code here — this is NOT
// PaletteNames(), which stays pinned to the three frozen baselines by
// palette_test.go).
func registryThemeNames() []string {
	// E-17: read through themecache, which re-reads ~/.meept/theme.json5 on
	// every call, so a user variant saved after the TUI started joins the
	// picker list without a restart.
	tokens := themecache.Refresh()
	if len(tokens) == 0 {
		// Unusable registry: name the frozen baselines so error text and the
		// picker still show something (mirrors the bridges' never-panic rule).
		return append([]string(nil), theme.FrozenVariants...)
	}
	return tokens.Names()
}

// executeTheme implements the /theme command (master C3):
//
//	/theme          -> open the picker modal (no persist, no apply)
//	/theme <name>   -> ApplyTheme (C7 live swap) then persist
//	                   rendering.ui_theme; status names no restart
//	/theme <bad>    -> error naming the valid variants; config untouched
//
// Order matters: ApplyTheme validates against the same registry the picker
// lists and aborts untouched on unknown names, so a bad name never reaches
// the persist step — that is the "config untouched" guarantee, and the
// error text (from buildPalette) already lists the valid variants.
func (h *CommandHandler) executeTheme(args []string) *CommandResult {
	if len(args) == 0 {
		// Bare form: the App shows the picker modal on this flag (T2).
		// Nothing is written or applied until the user picks.
		return &CommandResult{
			OpenThemePicker: true,
		}
	}
	name := strings.ToLower(strings.TrimSpace(args[0]))
	if name == "" {
		return &CommandResult{
			OpenThemePicker: true,
		}
	}

	// Live apply first (C7). Unknown names error here with the valid
	// variant list and leave every palette/bridge/style singleton intact.
	if err := ApplyTheme(name); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("%v", err),
			IsError: true,
		}
	}

	// Persist (pattern: persistVerbosity, internal/tui/config.go). On a
	// write failure the live swap already happened, so report the error
	// honestly without claiming the choice survived restart.
	_, path := LoadClientConfigPath()
	if path != "" {
		if err := persistUITheme(path, name); err != nil {
			return &CommandResult{
				Output:  fmt.Sprintf("theme %s applied for this session but saving client.json5 failed: %v", name, err),
				IsError: true,
			}
		}
	} else if home, herr := os.UserHomeDir(); herr == nil {
		fallback := filepath.Join(home, ".meept", "client.json5")
		if err := persistUITheme(fallback, name); err != nil {
			return &CommandResult{
				Output:  fmt.Sprintf("theme %s applied for this session but saving client.json5 failed: %v", name, err),
				IsError: true,
			}
		}
	}

	// In-memory config follows so the next bare /theme highlights this pick.
	h.theme.apply(name)

	return &CommandResult{
		// C3: no restart hint — the swap is live (ApplyTheme + RepaintCmd).
		Output:  fmt.Sprintf("theme set to %s", name),
		Repaint: true,
	}
}
