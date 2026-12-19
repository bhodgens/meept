//go:build gate_pending

package models

// 20261219-theme-variants TEST-GATE T2a (leaf 00TG, matrix F4; master C2).
//
// Pins that the models palette bridge honors the selected variant instead
// of pinning theme.FrozenVariants[0] (the live defect: ui_theme=midnight
// renders chat/kanban panels in cyberpunk colors). RED at HEAD: SetVariant
// does not exist (compile failure); excluded behind gate_pending until
// leaf 02 lands.
//
// Sync.Once constraint (per 00TG T2 note): the once-guard only covers the
// initial load; SetVariant must re-resolve the role map afterwards, so
// in-process switching IS testable — the FIRST assertion here is the switch
// itself, executed before any other role lookup this test performs. The
// test restores the default variant so sibling tests in this package keep
// their cyberpunk pins.

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
)

// gateModelsHexOf renders a color.Color back to #RRGGBB for comparison
// against token hexes (the parent tui package's hexOf helper is test-only
// there and not visible from this package).
func gateModelsHexOf(t *testing.T, c color.Color) string {
	t.Helper()
	if c == nil {
		t.Fatal("nil color in models gate test")
	}
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
}

// gateTokens loads the embedded tokens for expected-value lookups (data-driven,
// no hardcoded hexes — dracula ships in leaf 01).
func gateModelsTokens(t *testing.T) theme.Tokens {
	t.Helper()
	tk, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("models gate: parse embedded tokens: %v", err)
	}
	return tk
}

// TestSetVariantSwitchesPalette pins C2: after SetVariant("dracula"),
// paletteColor/paletteHex resolve to dracula's hexes, not cyberpunk's.
func TestSetVariantSwitchesPalette(t *testing.T) {
	tk := gateModelsTokens(t)

	// First role lookup in this test happens AFTER SetVariant, satisfying
	// the "SetVariant before first lookup" ordering requirement.
	if err := SetVariant("dracula"); err != nil {
		t.Fatalf("SetVariant(dracula): %v", err)
	}
	t.Cleanup(func() {
		if err := SetVariant(theme.FrozenVariants[0]); err != nil {
			t.Errorf("cleanup SetVariant(%s): %v", theme.FrozenVariants[0], err)
		}
	})

	wantPrimary := strings.ToUpper(tk.Hex("dracula", "primary"))
	if got := strings.ToUpper(paletteHex("primary")); got != wantPrimary {
		t.Errorf("paletteHex(primary) after SetVariant(dracula) = %q, want %q", got, wantPrimary)
	}
	if got := strings.ToUpper(gateModelsHexOf(t, paletteColor("background"))); got != strings.ToUpper(tk.Hex("dracula", "background")) {
		t.Errorf("paletteColor(background) after SetVariant(dracula) = %q, want %q",
			got, strings.ToUpper(tk.Hex("dracula", "background")))
	}
	// The variant-blindness regression: every frozen role must now resolve
	// to the dracula row, not the cyberpunk row (when their hexes differ).
	for _, role := range theme.FrozenRoles {
		cp, dr := tk.Hex("cyberpunk", role), tk.Hex("dracula", role)
		if cp == dr {
			continue // indistinguishable on shared hexes
		}
		if got := strings.ToUpper(paletteHex(role)); got != strings.ToUpper(dr) {
			t.Errorf("paletteHex(%q) = %q, want dracula %q (bridge still variant-blind?)", role, got, strings.ToUpper(dr))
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
	before := paletteHex("primary")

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
	if got := paletteHex("primary"); got != before {
		t.Errorf("unknown-name error mutated palette state: primary went %q -> %q (prior state must stay intact)", before, got)
	}
}
