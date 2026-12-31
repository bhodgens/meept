package theme

// plans/20261231-rail-shell-theme-parity leaf 00T (T3, master C3).
//
// Pins the derived neutral tier helper:
//   dim        = mix(textMuted, surface, 0.55)
//   ruleStrong = mix(border, surfaceAlt, 0.50)
// with mix(a,b,t) per channel round(a*t + b*(1-t)) clamped 0..255, upper-case
// #RRGGBB. No new role: DeriveTier returns false for any other role or a
// palette missing the source roles.
//
// RED at HEAD: theme.DeriveTier is undefined (compile failure), landing with
// leaf 01-02.

import "testing"

func TestDeriveTier(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	meept, ok := tokens["meept"]
	if !ok {
		t.Fatal("meept variant missing from tokens.json5")
	}

	// Palette C pinned derivations (master C3).
	if got, ok := DeriveTier("dim", meept); !ok || got != "#52555B" {
		t.Errorf("DeriveTier(\"dim\", meept) = (%q, %v), want (\"#52555B\", true)", got, ok)
	}
	if got, ok := DeriveTier("ruleStrong", meept); !ok || got != "#212126" {
		t.Errorf("DeriveTier(\"ruleStrong\", meept) = (%q, %v), want (\"#212126\", true)", got, ok)
	}

	// Non-derived roles and unknown roles return false.
	for _, role := range []string{"panel", "raised", "rule", "nope", "", "Dim"} {
		got, ok := DeriveTier(role, meept)
		if ok || got != "" {
			t.Errorf("DeriveTier(%q, meept) = (%q, %v), want (\"\", false)", role, got, ok)
		}
	}

	// Missing source roles return false for each derived tier.
	t.Run("missing roles", func(t *testing.T) {
		cases := []struct {
			name string
			drop string
		}{
			{"dim without textMuted", "textMuted"},
			{"dim without surface", "surface"},
			{"ruleStrong without border", "border"},
			{"ruleStrong without surfaceAlt", "surfaceAlt"},
		}
		roles := []string{"dim", "dim", "ruleStrong", "ruleStrong"}
		for i, tc := range cases {
			m := make(map[string]string, len(meept))
			for k, v := range meept {
				m[k] = v
			}
			delete(m, tc.drop)
			got, ok := DeriveTier(roles[i], m)
			if ok || got != "" {
				t.Errorf("%s: DeriveTier(%q) = (%q, %v), want (\"\", false)", tc.name, roles[i], got, ok)
			}
		}
		if got, ok := DeriveTier("dim", nil); ok || got != "" {
			t.Errorf("DeriveTier(\"dim\", nil) = (%q, %v), want (\"\", false)", got, ok)
		}
	})

	// Mix formula sanity on dim: #FFFFFF over #000000 at t=0.55 = 140.25 -> 140.
	t.Run("mix formula", func(t *testing.T) {
		m := map[string]string{"textMuted": "#FFFFFF", "surface": "#000000"}
		got, ok := DeriveTier("dim", m)
		if !ok || got != "#8C8C8C" {
			t.Errorf("DeriveTier(\"dim\", {FFFFFF,000000}) = (%q, %v), want (\"#8C8C8C\", true)", got, ok)
		}
	})
}
