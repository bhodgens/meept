package theme

// plans/20261231-rail-shell-theme-parity leaf 00T (T1, master C1).
//
// Pins palette C as the `meept` house variant and its byte-identical twin
// `meept-clean` (R1). RED at HEAD: meept.surface is #1A1A1A, not #0E0E10.
// Leaf 01-01 edits theme/tokens.json5 to the C ladder.

import "testing"

// meeptPaletteC is the frozen C1 table (19 roles).
var meeptPaletteC = map[string]string{
	"primary":        "#FF6600",
	"primaryBright":  "#FF8800",
	"primaryDark":    "#CC5500",
	"primaryGlow":    "#FFAA33",
	"accent":         "#FF9933",
	"secondary":      "#00FFAA",
	"success":        "#00FFAA",
	"warning":        "#FFCC00",
	"error":          "#FF3366",
	"info":           "#FFAA33",
	"background":     "#000000",
	"surface":        "#0E0E10",
	"surfaceAlt":     "#16161A",
	"border":         "#2C2C31",
	"textPrimary":    "#E0E0E0",
	"textMuted":      "#8A8F98",
	"terminalGreen":  "#33FF33",
	"terminalAmber":  "#FFB000",
	"backgroundTint": "#33200A",
}

// TestMeeptIsPaletteC pins master C1: `meept` (and its byte-identical twin
// `meept-clean`) carry exactly the palette C table for all 19 roles.
func TestMeeptIsPaletteC(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	if len(meeptPaletteC) != len(FrozenRoles) {
		t.Fatalf("meeptPaletteC has %d roles, want %d (FrozenRoles)", len(meeptPaletteC), len(FrozenRoles))
	}
	for _, variant := range []string{"meept", "meept-clean"} {
		roles, ok := tokens[variant]
		if !ok {
			t.Fatalf("variant %q missing from tokens.json5", variant)
		}
		if len(roles) != len(FrozenRoles) {
			t.Errorf("%s has %d roles, want %d", variant, len(roles), len(FrozenRoles))
		}
		for role, want := range meeptPaletteC {
			if got := roles[role]; got != want {
				t.Errorf("%s.%s = %q, want %q (palette C, master C1)", variant, role, got, want)
			}
		}
	}
}
