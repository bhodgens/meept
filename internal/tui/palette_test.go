package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
)

// hexOf renders a color.Color back to its #RRGGBB form so tests can compare
// palette values against token literals.
func hexOf(t *testing.T, c interface{ RGBA() (r, g, b, a uint32) }) string {
	t.Helper()
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", r>>8&0xff, g>>8&0xff, b>>8&0xff)
}

// TestPaletteNamesListsFrozenVariants pins the FROZEN BASELINE helper, not
// the surface picker list: PaletteNames() intentionally stays at the three
// required variants, while /theme and the picker use registryThemeNames()
// (theme.Registry(): all 10 built-ins plus user variants). The full-registry
// surface is pinned by TestRegistryNamesCoversAllBuiltins and the picker /
// command tests.
func TestPaletteNamesListsFrozenVariants(t *testing.T) {
	names := PaletteNames()
	want := []string{"cyberpunk", "midnight", "solarized"}
	if len(names) != len(want) {
		t.Fatalf("PaletteNames() = %v, want %v", names, want)
	}
	for i, n := range want {
		if names[i] != n {
			t.Errorf("PaletteNames()[%d] = %q, want %q", i, names[i], n)
		}
	}
}

func TestSetPaletteValidVariants(t *testing.T) {
	// Restore the built-in default so this test does not leak a theme into
	// other tests in the package.
	defer func() {
		if err := SetPalette("cyberpunk"); err != nil {
			t.Errorf("restore cyberpunk: %v", err)
		}
	}()

	for _, name := range PaletteNames() {
		before := Current()
		if err := SetPalette(name); err != nil {
			t.Fatalf("SetPalette(%q): %v", name, err)
		}
		if Current() == before && name != "cyberpunk" {
			// cyberpunk may legitimately equal the previous state; every
			// other switch must produce a distinct palette pointer.
			t.Errorf("SetPalette(%q) did not change the active palette", name)
		}
		if got := Current(); got == nil {
			t.Fatalf("Current() is nil after SetPalette(%q)", name)
		}
	}
}

func TestSetPaletteUnknownReturnsErrorListingNames(t *testing.T) {
	err := SetPalette("no-such-theme")
	if err == nil {
		t.Fatal("expected error for unknown theme name")
	}
	for _, valid := range PaletteNames() {
		if !strings.Contains(err.Error(), valid) {
			t.Errorf("error %q does not mention valid name %q", err.Error(), valid)
		}
	}
}

func TestSetPaletteMidnightChangesPrimaryAndVars(t *testing.T) {
	// Restore so later tests see the built-in default.
	defer func() {
		if err := SetPalette("cyberpunk"); err != nil {
			t.Errorf("restore cyberpunk: %v", err)
		}
	}()

	if err := SetPalette("midnight"); err != nil {
		t.Fatalf("SetPalette(midnight): %v", err)
	}

	pal := Current()
	if pal == nil {
		t.Fatal("Current() is nil after SetPalette(midnight)")
	}
	const wantPrimary = "#7DC4FF"
	if got := hexOf(t, pal.Primary); got != wantPrimary {
		t.Errorf("midnight Primary = %q, want %q", got, wantPrimary)
	}

	// The exported legacy vars must follow the active palette.
	if got := hexOf(t, ColorPrimary); got != wantPrimary {
		t.Errorf("ColorPrimary = %q, want %q", got, wantPrimary)
	}

	// DefaultStyles must pick up the new palette through the repointed var.
	title := DefaultStyles().Title.Render("probe")
	// #7DC4FF = r 125, g 196, b 255. Matched without the leading "\x1b["
	// because lipgloss merges bold+foreground into a single SGR sequence
	// ("\x1b[1;38;2;...m").
	const wantANSI = "38;2;125;196;255m"
	if !strings.Contains(title, wantANSI) {
		t.Errorf("Title render missing midnight primary sequence %q; got %q",
			wantANSI, title)
	}
}

// shippedThemeVariantNames is the 10-variant built-in registry set. Guards
// here name the full set explicitly so a regression back to "only 3
// variants" (FrozenVariants) is caught at the palette surface.
func shippedThemeVariantNames() []string {
	return []string{
		"cyberpunk", "meept", "midnight", "solarized", "nord",
		"gruvbox", "dracula", "acid", "ember", "sociopath",
	}
}

// TestRegistryNamesCoversAllBuiltins pins that validation/error text uses
// the full registry (10 built-ins incl. meept and sociopath), not the frozen
// three.
func TestRegistryNamesCoversAllBuiltins(t *testing.T) {
	tokens, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}
	names := registryNames(tokens)
	if len(names) <= len(theme.FrozenVariants) {
		t.Fatalf("registryNames() = %v, still only the %d frozen baselines", names, len(theme.FrozenVariants))
	}
	for _, want := range shippedThemeVariantNames() {
		found := false
		for _, got := range names {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("registryNames() missing built-in variant %q: %v", want, names)
		}
	}
}

// TestSetPaletteUnknownErrorListsAllBuiltins pins that a bad /theme name
// reports every registry variant (all 10 built-ins), so the error surface
// does not hide seven of them behind the frozen-three list.
func TestSetPaletteUnknownErrorListsAllBuiltins(t *testing.T) {
	err := SetPalette("no-such-theme")
	if err == nil {
		t.Fatal("expected error for unknown theme name")
	}
	for _, want := range shippedThemeVariantNames() {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("unknown-theme error %q does not list built-in variant %q", err.Error(), want)
		}
	}
}
