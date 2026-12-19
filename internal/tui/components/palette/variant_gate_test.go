//go:build gate_pending

package palette

// 20261219-theme-variants TEST-GATE T2b (leaf 00TG, matrix F4; master C2).
//
// Pins that the components/palette bridge honors the selected variant
// instead of pinning theme.FrozenVariants[0]. Mirrors
// internal/tui/models/palette_variant_gate_test.go against this package's
// Current(role) surface. RED at HEAD: SetVariant does not exist (compile
// failure); excluded behind gate_pending until leaf 02 lands.
//
// Sync.Once constraint (per 00TG T2 note): SetVariant must re-resolve the
// cached role map after the once-guard fired; the switch assertion runs
// before any other lookup in this test, and the default variant is restored
// in cleanup so sibling package tests keep their pins.

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
)

// gatePaletteHexOf renders a color.Color back to #RRGGBB.
func gatePaletteHexOf(t *testing.T, c color.Color) string {
	t.Helper()
	if c == nil {
		t.Fatal("nil color in components/palette gate test")
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
}

// gatePaletteTokens loads the embedded tokens for expected-value lookups
// (data-driven: dracula ships in leaf 01, no hardcoded hexes here).
func gatePaletteTokens(t *testing.T) theme.Tokens {
	t.Helper()
	tk, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("palette gate: parse embedded tokens: %v", err)
	}
	return tk
}

// TestSetVariantSwitchesPalette pins C2: after SetVariant("dracula"),
// Current(role) resolves to dracula's colors, not cyberpunk's.
func TestSetVariantSwitchesPalette(t *testing.T) {
	tk := gatePaletteTokens(t)

	if err := SetVariant("dracula"); err != nil {
		t.Fatalf("SetVariant(dracula): %v", err)
	}
	t.Cleanup(func() {
		if err := SetVariant(theme.FrozenVariants[0]); err != nil {
			t.Errorf("cleanup SetVariant(%s): %v", theme.FrozenVariants[0], err)
		}
	})

	if got := gatePaletteHexOf(t, Current("primary")); !strings.EqualFold(got, tk.Hex("dracula", "primary")) {
		t.Errorf("Current(primary) after SetVariant(dracula) = %s, want %s",
			got, strings.ToUpper(tk.Hex("dracula", "primary")))
	}
	// Every frozen role with a differing hex must follow the variant.
	for _, role := range theme.FrozenRoles {
		cp, dr := tk.Hex("cyberpunk", role), tk.Hex("dracula", role)
		if strings.EqualFold(cp, dr) {
			continue // indistinguishable on shared hexes
		}
		if got := gatePaletteHexOf(t, Current(role)); !strings.EqualFold(got, dr) {
			t.Errorf("Current(%q) = %s, want dracula %s (bridge still variant-blind?)",
				role, got, strings.ToUpper(dr))
		}
	}
}

// TestSetVariantUnknownName pins C2's error path: unknown names return an
// error naming the valid variants and leave the active resolution untouched.
func TestSetVariantUnknownName(t *testing.T) {
	if err := SetVariant("cyberpunk"); err != nil {
		t.Fatalf("baseline SetVariant(cyberpunk): %v", err)
	}
	t.Cleanup(func() {
		if err := SetVariant(theme.FrozenVariants[0]); err != nil {
			t.Errorf("cleanup SetVariant: %v", err)
		}
	})
	before := gatePaletteHexOf(t, Current("primary"))

	err := SetVariant("definitely-not-a-theme")
	if err == nil {
		t.Fatal("SetVariant(definitely-not-a-theme) = nil error, want error naming valid variants")
	}
	msg := err.Error()
	for _, v := range theme.FrozenVariants {
		if !strings.Contains(msg, v) {
			t.Errorf("SetVariant error %q does not name valid variant %q", msg, v)
		}
	}
	if got := gatePaletteHexOf(t, Current("primary")); got != before {
		t.Errorf("unknown-name error mutated palette state: primary went %s -> %s (prior state must stay intact)", before, got)
	}
}
