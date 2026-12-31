// Package models provides the view models for the TUI.
package models

import (
	"image/color"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/themecache"
	"github.com/bhodgens/meept/theme"
)

// The models sub-package cannot import the parent tui package (tui imports
// models), so it resolves theme roles directly from the embedded tokens via
// this bridge. Token PARSING stays once-guarded (cheap, immutable cache);
// the active-variant selection is a mutex-guarded variable so SetVariant can
// re-point lookups at startup (and per live swap, leaf 06) without racing the
// program goroutine.
var (
	roleOnce     sync.Once
	roleMap      map[string]string
	errRoleParse error

	rolesMu sync.RWMutex
	// activeRoles is the role→hex map for the currently selected variant;
	// nil until the first successful load/select, after which lookups fall
	// back to the built-in cyberpunk literals only when a role is missing.
	activeRoles map[string]string
)

// loadRoles parses the embedded theme tokens exactly once, caching both the
// result and any parse error, and seeds the active variant with the fallback
// (cyberpunk, FrozenVariants[0]) on first call. On parse failure activeRoles
// stays nil and every lookup falls back to the built-in cyberpunk literals —
// never a panic at init or render time.
func loadRoles() (map[string]string, error) {
	roleOnce.Do(func() {
		// Leaf 07 (C6): source is the merged registry (built-ins +
		// ~/.meept/theme.json5), so user variants join SetVariant. E-17:
		// themecache re-reads the user file, so variants saved after
		// startup join without a restart.
		tokens := themecache.Registry()
		roles, ok := tokens[theme.FrozenVariants[0]]
		if !ok {
			errRoleParse = errThemeVariant(theme.FrozenVariants[0])
			return
		}
		roleMap = roles
		rolesMu.Lock()
		activeRoles = roles
		rolesMu.Unlock()
	})
	return roleMap, errRoleParse
}

type themeError struct{ variant string }

func errThemeVariant(variant string) error { return &themeError{variant: variant} }

func (e *themeError) Error() string {
	return "models: default theme variant " + e.variant + " missing from tokens"
}

// unknownVariantError is returned by SetVariant for names absent from the
// theme registry; it lists every valid variant so callers can surface the
// choice (master C2).
type unknownVariantError struct {
	name    string
	valid   []string
	loadErr error
}

func (e *unknownVariantError) Error() string {
	msg := "models: unknown theme variant " + e.name + "; valid variants: " + strings.Join(e.valid, ", ")
	if e.loadErr != nil {
		msg += " (token load failed: " + e.loadErr.Error() + ", keeping cyberpunk fallback)"
	}
	return msg
}

// SetVariant re-points every role lookup (paletteColor/paletteHex/roleHex) to
// the named theme variant read from the embedded tokens — post leaf 07, from
// theme.Registry(). Unknown names return an error listing the valid variants
// and leave prior state untouched; a token parse failure never panics and
// keeps the cyberpunk fallback. Safe to call concurrently with renders.
func SetVariant(name string) error {
	// Seed the once-guarded parse cache first so registry names and role
	// maps come from the same parsed snapshot.
	if _, err := loadRoles(); err != nil {
		// Tokens unusable: prior (nil/fallback) state stays intact; report
		// with the valid names we know of so the caller can still inform.
		return &unknownVariantError{name: name, valid: theme.FrozenVariants, loadErr: err}
	}
	// E-17: re-read the registry per call so a user variant saved after
	// startup validates live.
	tokens := themecache.Registry()
	roles, ok := tokens[name]
	if !ok {
		return &unknownVariantError{name: name, valid: tokens.Names()}
	}
	rolesMu.Lock()
	activeRoles = roles
	rolesMu.Unlock()
	return nil
}

// roleHex returns the hex value for a theme role in the active variant, or
// fallback (a historical literal) when the tokens are unavailable.
func roleHex(role, fallback string) string {
	rolesMu.RLock()
	roles := activeRoles
	rolesMu.RUnlock()
	if hex, ok := roles[role]; ok && hex != "" {
		return hex
	}
	return fallback
}

// paletteColor resolves a named role to a lipgloss color using the shared
// theme tokens, with hardcoded cyberpunk fallbacks so rendering never fails
// even if token parsing is broken. Valid roles are those in
// theme.FrozenRoles (primary, success, warning, error, info, textMuted,
// border, textPrimary, surfaceAlt, ...).
func paletteColor(role string) color.Color {
	return lipgloss.Color(roleHex(role, fallbackRoles[role]))
}

// paletteHex resolves a named role to its hex string, with the same
// cyberpunk fallback as paletteColor. For dynamic producers that return
// role strings consumed by lipgloss.Color(string) call sites.
func paletteHex(role string) string {
	return roleHex(role, fallbackRoles[role])
}

// fallbackRoles mirrors the historical literals that preceded the unified
// theming work; used only when the embedded tokens cannot be parsed.
var fallbackRoles = map[string]string{
	"primary":       "#F97316",
	"primaryBright": "#FB923C",
	"primaryDark":   "#C2410C",
	"primaryGlow":   "#FDBA74",
	"accent":        "#F59E0B",
	"secondary":     "#10B981",
	"success":       "#10B981",
	"warning":       "#F59E0B",
	"error":         "#EF4444",
	"info":          "#3B82F6",
	"background":    "#000000",
	"surface":       "#111827",
	"surfaceAlt":    "#1F2937",
	"border":        "#374151",
	"textPrimary":   "#E5E7EB",
	"textMuted":     "#6B7280",
	"terminalGreen": "#10B981",
	"terminalAmber": "#F59E0B",
}
