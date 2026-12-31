package theme

import (
	"sort"
	"strings"
	"testing"
)

func TestParseEmbeddedTokens(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("embedded tokens.json5 failed to parse: %v", err)
	}
	for _, v := range FrozenVariants {
		for _, r := range FrozenRoles {
			hex := tokens.Hex(v, r)
			if hex == "" {
				t.Errorf("variant %q missing role %q", v, r)
			}
		}
	}
}

func TestParseRejectsBadStructure(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"missing variant", `{"cyberpunk":{"primary":"#FF6600"}}`},
		{"unknown role", func() string {
			s := `{`
			for i, v := range FrozenVariants {
				if i > 0 {
					s += `,`
				}
				s += `"` + v + `":{"primary":"#FF6600","bogus_role":"#123456"`
				for _, r := range FrozenRoles[1:] {
					s += `,"` + r + `":"#123456"`
				}
				s += `}`
			}
			return s + `}`
		}()},
		{"bad hex", func() string {
			s := `{`
			for i, v := range FrozenVariants {
				if i > 0 {
					s += `,`
				}
				s += `"` + v + `":{`
				for j, r := range FrozenRoles {
					if j > 0 {
						s += `,`
					}
					val := "#123456"
					if r == "primary" && v == "cyberpunk" {
						val = "orange"
					}
					s += `"` + r + `":"` + val + `"`
				}
				s += `}`
			}
			return s + `}`
		}()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.json)); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

// TestCyberpunkMatchesTodayGUI pins the no-visual-diff guarantee: the shared
// roles that existed in the Flutter palette keep their exact pre-theming hex.
func TestCyberpunkMatchesTodayGUI(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"background":  "#000000",
		"surface":     "#1A1A1A",
		"surfaceAlt":  "#2A2A2A",
		"border":      "#333333",
		"error":       "#FF4F7B", // redAlert, lifted 2026-12-29 from #FF3366 for 4.5:1 on surfaceAlt
		"warning":     "#FFCC00", // yellowWarning
		"info":        "#3399FF", // blueInfo
		"secondary":   "#00FFAA", // greenSuccess
		"success":     "#00FFAA",
		"textPrimary": "#E0E0E0", // veryLightGray
		"textMuted":   "#8A93A3", // TX-1/AX-3 contrast wave 2026-12-26 (adb992c89): #6B7280 raised to 5.62:1 on surface; TUI ColorMuted derives from this registry, Flutter tokens_data.dart carries the same value
	}
	for role, hex := range want {
		got := tokens.Hex("cyberpunk", role)
		if got != hex {
			t.Errorf("cyberpunk.%s = %s, want %s (GUI parity)", role, got, hex)
		}
	}
}

// TestNamesFileOrder (leaf 01, C1): Names() reads top-level variant keys in
// file order, including registry variants beyond the FrozenVariants baselines;
// Tokens.Names() is the sorted view.
func TestNamesFileOrder(t *testing.T) {
	names, err := Names(TokensJSON5)
	if err != nil {
		t.Fatalf("Names(TokensJSON5): %v", err)
	}
	// 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
	// 01-01): 11 -> 12 variants, `meept-lite` (palette B) inserted directly
	// after `meept-clean` at index 3.
	want := []string{"cyberpunk", "meept", "meept-clean", "meept-lite", "midnight", "solarized", "nord", "gruvbox",
		"dracula", "acid", "ember", "sociopath"}
	if len(names) != len(want) {
		t.Fatalf("Names() = %d entries %v, want %d", len(names), names, len(want))
	}
	for i, w := range want {
		if names[i] != w {
			t.Errorf("Names()[%d] = %q, want %q (file order)", i, names[i], w)
		}
	}
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatal(err)
	}
	sorted := tokens.Names()
	if len(sorted) != len(names) {
		t.Fatalf("Tokens.Names() = %v, want %d entries", sorted, len(names))
	}
	for i := 1; i < len(sorted); i++ {
		if sorted[i-1] > sorted[i] {
			t.Errorf("Tokens.Names() not sorted: %v", sorted)
			break
		}
	}
}

// TestParseExtraVariantsTable (leaf 01 T3): data-driven Parse accepts any
// complete extra variant and rejects malformed ones — table-driven beside
// the gate test so regressions name the exact case.
func TestParseExtraVariantsTable(t *testing.T) {
	base, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatal(err)
	}
	complete := func() map[string]string {
		roles := make(map[string]string, len(FrozenRoles))
		for _, r := range FrozenRoles {
			roles[r] = "#102030"
		}
		return roles
	}
	// render builds strict JSON: every registry variant from the embedded
	// file, plus the extra under test. Roles absent from the map are
	// OMITTED (not placeholder-filled), so the missing-role case genuinely
	// shortens the role list.
	render := func(extraName string, roles map[string]string) []byte {
		var sb strings.Builder
		sb.WriteByte('{')
		names := base.Names()
		if extraName != "" && !roleListContains(names, extraName) {
			names = append(names, extraName)
		}
		sort.Strings(names)
		for i, v := range names {
			if i > 0 {
				sb.WriteByte(',')
			}
			rs := base[v]
			if v == extraName {
				rs = roles
			}
			sb.WriteString(`"` + v + `":{`)
			first := true
			for _, r := range FrozenRoles {
				h, ok := rs[r]
				if !ok {
					continue
				}
				if !first {
					sb.WriteByte(',')
				}
				first = false
				sb.WriteString(`"` + r + `":"` + h + `"`)
			}
			for r, h := range rs {
				if roleListContains(FrozenRoles, r) {
					continue
				}
				if !first {
					sb.WriteByte(',')
				}
				first = false
				sb.WriteString(`"` + r + `":"` + h + `"`)
			}
			sb.WriteByte('}')
		}
		sb.WriteByte('}')
		return []byte(sb.String())
	}
	cases := []struct {
		name    string
		extra   string
		roles   map[string]string
		wantErr bool
	}{
		{"complete extra", "ten", complete(), false},
		{"hyphenated extra", "my-theme-2", complete(), false},
		{"digit-leading extra", "9volt", complete(), false},
		{"extra missing role", "short", func() map[string]string {
			r := complete()
			delete(r, "backgroundTint")
			return r
		}(), true},
		{"extra unknown role", "weird", func() map[string]string {
			r := complete()
			r["notARealRole"] = "#102030"
			return r
		}(), true},
		{"extra bad hex", "badhex", func() map[string]string {
			r := complete()
			r["primary"] = "rebeccapurple"
			return r
		}(), true},
		{"extra uppercase name", "NEON", complete(), true},
		{"extra underscore name", "ok_name", complete(), true},
		{"extra name too long", strings.Repeat("a", 33), complete(), true},
		{"extra name hyphen-lead", "-neon", complete(), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(render(tc.extra, tc.roles))
			if tc.wantErr && err == nil {
				t.Error("Parse accepted invalid case")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("Parse rejected valid case: %v", err)
			}
		})
	}
}

func roleListContains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
