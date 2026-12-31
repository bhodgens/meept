package tui

// theme_refresh_test.go - bughunt wave 1 (2026-12-31) theme regressions:
// E-17 (/theme picker and /theme <name> see a variant saved after startup)
// and D-05 (invalid/stale ui_theme falls back to the house meept palette,
// not the unregistered hardcoded newDefaultPalette).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/tui/themecache"
	"github.com/bhodgens/meept/theme"
)

// E-17: a user variant written to $MEEPT_HOME/theme.json5 AFTER the TUI
// already read the registry (e.g. saved from the GUI palette editor) joins
// the picker list and validates for /theme without a restart.
func TestThemeRegistryPicksUpUserVariantSavedAfterStartup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	t.Cleanup(func() { _ = ApplyTheme(DefaultUITheme) })

	before := registryThemeNames()
	const lateVariant = "late-variant"
	if containsThemeName(before, lateVariant) {
		t.Fatalf("test precondition broken: %q already present in %v", lateVariant, before)
	}

	roles := make(map[string]string, len(theme.FrozenRoles))
	for i, r := range theme.FrozenRoles {
		roles[r] = "#112233"
		_ = i
	}
	data, err := json.Marshal(map[string]map[string]string{lateVariant: roles})
	if err != nil {
		t.Fatalf("marshal user theme: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "theme.json5"), data, 0o600); err != nil {
		t.Fatalf("write theme.json5: %v", err)
	}

	after := registryThemeNames()
	if !containsThemeName(after, lateVariant) {
		t.Fatalf("registryThemeNames() = %v, missing variant saved after startup %q (E-17)", after, lateVariant)
	}
	if err := ApplyTheme(lateVariant); err != nil {
		t.Fatalf("ApplyTheme(%q) after late save = %v, want the live picker/command to accept it", lateVariant, err)
	}
}

// D-05: an unknown ui_theme in client.json5 falls back to the house
// DefaultUITheme palette (what the GUI resolves through AppPalette.forName),
// never the hardcoded historical newDefaultPalette literals that match no
// registry variant.
func TestNewAppInvalidUIThemeFallsBackToHouseDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MEEPT_HOME", filepath.Join(home, ".meept"))
	t.Chdir(home)
	if err := os.MkdirAll(filepath.Join(home, ".meept"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfg := `{"rendering": {"ui_theme": "definitely-not-a-variant"}}`
	if err := os.WriteFile(filepath.Join(home, ".meept", "client.json5"), []byte(cfg), 0o600); err != nil {
		t.Fatalf("write client.json5: %v", err)
	}
	t.Cleanup(func() { _ = ApplyTheme(DefaultUITheme) })

	// Reset to the historical default first so a pass cannot be an accident
	// of a previously applied meept palette.
	SetPaletteFallbackForTest()

	_ = NewApp(filepath.Join(home, "no.sock"), home)

	wantHex := themecache.Registry()[DefaultUITheme]["primary"]
	if wantHex == "" {
		t.Fatalf("house default %q missing from registry", DefaultUITheme)
	}
	got := Current().Primary
	if got != lipgloss.Color(wantHex) {
		t.Fatalf("stale ui_theme fallback primary = %v, want the %s house primary %s (D-05)", got, DefaultUITheme, wantHex)
	}
}

// SetPaletteFallbackForTest resets the package palette to the historical
// non-registry literal default so the D-05 fallback assertion is real.
func SetPaletteFallbackForTest() {
	paletteMu.Lock()
	currentPalette = newDefaultPalette()
	applyPalette(currentPalette)
	paletteMu.Unlock()
}
