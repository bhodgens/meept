package theme

// plans/20261231-rail-shell-theme-parity leaf 00T (T2, master C2).
//
// Pins the new `meept-lite` variant as palette B (R2): 19 roles, inserted in
// file order directly after `meept-clean` (12 variants total). RED at HEAD:
// no meept-lite variant exists yet.

import "testing"

// meeptLitePaletteB is the frozen C2 table (19 roles).
var meeptLitePaletteB = map[string]string{
	"primary":        "#FF6600",
	"primaryBright":  "#FF8800",
	"primaryDark":    "#CC5500",
	"primaryGlow":    "#FFAA33",
	"accent":         "#FF9933",
	"secondary":      "#00D9A0",
	"success":        "#00D9A0",
	"warning":        "#FFC44D",
	"error":          "#FF4D72",
	"info":           "#59A6FF",
	"background":     "#0B0B0C",
	"surface":        "#141519",
	"surfaceAlt":     "#1D1F25",
	"border":         "#2F333D",
	"textPrimary":    "#E8E9EC",
	"textMuted":      "#9AA1AE",
	"terminalGreen":  "#00D9A0",
	"terminalAmber":  "#FFC44D",
	"backgroundTint": "#101113",
}

// TestMeeptLiteIsPaletteB pins master C2: the registry carries a 12th variant
// `meept-lite` with exactly the palette B table and positioned directly after
// `meept-clean` in file order.
func TestMeeptLiteIsPaletteB(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	if len(meeptLitePaletteB) != len(FrozenRoles) {
		t.Fatalf("meeptLitePaletteB has %d roles, want %d (FrozenRoles)", len(meeptLitePaletteB), len(FrozenRoles))
	}
	roles, ok := tokens["meept-lite"]
	if !ok {
		t.Fatal("meept-lite variant missing from tokens.json5")
	}
	if len(roles) != len(FrozenRoles) {
		t.Errorf("meept-lite has %d roles, want %d", len(roles), len(FrozenRoles))
	}
	for role, want := range meeptLitePaletteB {
		if got := roles[role]; got != want {
			t.Errorf("meept-lite.%s = %q, want %q (palette B, master C2)", role, got, want)
		}
	}

	names, err := Names(TokensJSON5)
	if err != nil {
		t.Fatalf("Names(TokensJSON5): %v", err)
	}
	if len(names) != 12 {
		t.Errorf("variant count = %d (%v), want 12", len(names), names)
	}
	idx := -1
	for i, n := range names {
		if n == "meept-lite" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatalf("meept-lite absent from Names() file order: %v", names)
	}
	if idx == 0 || names[idx-1] != "meept-clean" {
		t.Errorf("meept-lite file position = %d, want directly after meept-clean (got names: %v)", idx, names)
	}
}
