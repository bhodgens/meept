package theme

// 20261219-theme-variants TEST-GATE T1 (leaf 00TG, matrix F1/F2/F3; master C1).
//
// Pins the 10-variant registry, the 19-role set incl. backgroundTint, the
// data-driven Parse rule (extra variants legal iff complete), and the WCAG
// AA contrast floors. RED at HEAD: theme.Names does not exist (compile
// failure), so the whole file is excluded behind the gate_pending build tag
// until leaf 01 lands. The contrast verdicts are COMPUTED here from the
// token data (sRGB relative luminance, stdlib only) — this file is the data
// gate, not a transcription of hardcoded pass/fail answers.

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// wantVariants is the shipped variant set after leaf 01 (master ruling (c):
// 3 existing + 3 community + 2 in-house neon + 1 light "sociopath"), plus the
// "meept" house palette added by plan 20261219-gui-rail-shell (10 total).
var wantVariants = []string{
	"cyberpunk", "meept", "midnight", "solarized",
	"nord", "gruvbox", "dracula",
	"acid", "ember", "sociopath",
}

// TestVariantSet pins F1: the embedded tokens file carries exactly the 10
// planned variants, listed by the new data-driven theme.Names API.
// cyberpunk/midnight/solarized remain the required baselines.
func TestVariantSet(t *testing.T) {
	names, err := Names(TokensJSON5)
	if err != nil {
		t.Fatalf("Names(TokensJSON5): %v", err)
	}
	if len(names) != len(wantVariants) {
		t.Errorf("variant count = %d (%s), want %d", len(names), strings.Join(names, ", "), len(wantVariants))
	}
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		seen[n] = true
	}
	for _, w := range wantVariants {
		if !seen[w] {
			t.Errorf("variant %q missing from registry (got: %s)", w, strings.Join(names, ", "))
		}
	}
	// sociopath is the light-theme entry point (master ruling (c)) and the
	// one most likely to be forgotten.
	if !seen["sociopath"] {
		t.Error("sociopath (light variant) absent from variant set")
	}
}

// TestRoleSetComplete pins F1: FrozenRoles grows to 19 with backgroundTint,
// and EVERY registry variant defines exactly that role set (no gaps, no
// extras) — the same set the Flutter mirror and both bridges are held to.
func TestRoleSetComplete(t *testing.T) {
	if len(FrozenRoles) != 19 {
		t.Errorf("len(FrozenRoles) = %d, want 19 (18 + backgroundTint)", len(FrozenRoles))
	}
	var hasTint bool
	for _, r := range FrozenRoles {
		if r == "backgroundTint" {
			hasTint = true
		}
	}
	if !hasTint {
		t.Error("FrozenRoles missing \"backgroundTint\" (GUI matte role, master outcome 2)")
	}

	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	roleSet := make(map[string]bool, len(FrozenRoles))
	for _, r := range FrozenRoles {
		roleSet[r] = true
	}
	for _, v := range wantVariants {
		roles, ok := tokens[v]
		if !ok {
			t.Errorf("variant %q absent from parsed tokens", v)
			continue
		}
		if len(roles) != len(FrozenRoles) {
			t.Errorf("variant %q defines %d roles, want %d", v, len(roles), len(FrozenRoles))
		}
		for _, r := range FrozenRoles {
			if !hexRe.MatchString(roles[r]) {
				t.Errorf("variant %q role %q = %q, want #RRGGBB", v, r, roles[r])
			}
		}
		for r := range roles {
			if !roleSet[r] {
				t.Errorf("variant %q has unknown role %q (not in FrozenRoles)", v, r)
			}
		}
	}
}

// --- WCAG relative luminance / contrast ratio (stdlib only) --------------
//
// Per the T1 spec: ratio is direction-agnostic, computed as
// (L_brighter + 0.05) / (L_darker + 0.05) with sRGB relative luminance.
// This holds for the light sociopath variant without assuming which member
// of a pair is brighter.

var gateHexTriplet = regexp.MustCompile(`^#([0-9A-Fa-f]{2})([0-9A-Fa-f]{2})([0-9A-Fa-f]{2})$`)

// gateLuminance returns the WCAG 2.x sRGB relative luminance of #RRGGBB.
func gateLuminance(t *testing.T, hex string) float64 {
	t.Helper()
	m := gateHexTriplet.FindStringSubmatch(hex)
	if m == nil {
		t.Fatalf("not a #RRGGBB hex: %q", hex)
	}
	chans := []float64{
		gateChannel(m[1]), gateChannel(m[2]), gateChannel(m[3]),
	}
	lin := make([]float64, 3)
	for i, c := range chans {
		if c <= 0.04045 {
			lin[i] = c / 12.92
		} else {
			lin[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*lin[0] + 0.7152*lin[1] + 0.0722*lin[2]
}

// gateChannel parses one 2-digit hex component into a 0..1 float.
func gateChannel(pair string) float64 {
	var v int
	for _, ch := range pair {
		switch {
		case ch >= '0' && ch <= '9':
			v = v*16 + int(ch-'0')
		case ch >= 'a' && ch <= 'f':
			v = v*16 + int(ch-'a') + 10
		case ch >= 'A' && ch <= 'F':
			v = v*16 + int(ch-'A') + 10
		}
	}
	return float64(v) / 255.0
}

// gateContrast returns the symmetric WCAG contrast ratio of two hex colors.
func gateContrast(t *testing.T, a, b string) float64 {
	t.Helper()
	la, lb := gateLuminance(t, a), gateLuminance(t, b)
	hi, lo := la, lb
	if lb > la {
		hi, lo = lb, la
	}
	return (hi + 0.05) / (lo + 0.05)
}

// TestContrastWCAG pins F2: every registry variant must clear the AA
// floors against its own background:
//   - textPrimary vs background  >= 4.5:1
//   - textMuted   vs background  >= 3.0:1
//   - primary     vs background  >= 3.0:1
//
// The ratios are computed from the token data, not asserted as constants:
// a hex edit that drops a variant below AA fails here. (Master ruling (d):
// midnight textMuted #565F89 measured 2.76:1 and is nudged to #767FA8 by
// leaf 01; sociopath is light, so the same formula must hold without any
// brighter/darker assumption.)
func TestContrastWCAG(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	floors := []struct {
		fg    string
		min   float64
		label string
	}{
		{"textPrimary", 4.5, "AA normal text"},
		{"textMuted", 3.0, "AA large/UI text"},
		{"primary", 3.0, "UI component contrast"},
	}
	for _, v := range wantVariants {
		roles, ok := tokens[v]
		if !ok {
			t.Errorf("contrast: variant %q absent from tokens", v)
			continue
		}
		bg := roles["background"]
		for _, f := range floors {
			fg := roles[f.fg]
			if fg == "" || bg == "" {
				t.Errorf("contrast: variant %q role %q/background empty", v, f.fg)
				continue
			}
			ratio := gateContrast(t, fg, bg)
			if ratio < f.min {
				t.Errorf("contrast: variant %s %s(%s) vs background(%s) = %.2f:1, want >= %.1f:1 (%s)",
					v, f.fg, fg, bg, ratio, f.min, f.label)
			}
		}
	}
}

// mutedSurfaceKnownFail enumerates — variant by variant, with the measured
// ratio — the textMuted colours that are BELOW the 4.5:1 AA floor against
// their OWN surface. Muted text renders on cards/panels (surface), not on
// the page background, so the surface ratio is the honest AA question; the
// background-only 3.0 floor above cannot see these.
//
// Shape chosen for the gate (bughunt 2026-12-27 scope F, F-3): a
// table-driven known-fail list with both directions pinned — a listed
// variant that now CLEARS 4.5 fails (the list must be shrunk), a listed
// variant whose measured ratio drifts past 0.01 fails (the recorded
// evidence must stay true), and any UNLISTED variant below 4.5 fails the
// strict branch. The palette itself is frozen (owner decision), so the
// list is what keeps the tree green while making the gap visible.
//
// OWNER-DECISION (open): raise textMuted to 4.5:1 on surface for the three
// variants below, or accept 3.0 as the UI-text floor for muted. Measured
// 2026-12-27 at HEAD (WCAG sRGB):
//
//	midnight   #767FA8 on #24283B = 3.73:1   (background #1A1B26 = 4.37:1)
//	nord       #94A4B8 on #3B4252 = 3.96:1   (background #2E3440 = 4.91:1)
//	solarized  #657B83 on #073642 = 2.92:1   (background #002B36 = 3.37:1)
var mutedSurfaceKnownFail = map[string]float64{
	"midnight":  3.73,
	"nord":      3.96,
	"solarized": 2.92,
}

// TestContrastMutedOnSurface pins textMuted against the surface it actually
// renders on (see mutedSurfaceKnownFail for the known-fail shape and the
// open owner decision). surfaceAlt is measured and logged for the decision
// but not asserted: it is the raised-tile role, not the muted-text bed.
func TestContrastMutedOnSurface(t *testing.T) {
	const floor = 4.5
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	seen := make(map[string]bool, len(mutedSurfaceKnownFail))
	for _, v := range wantVariants {
		roles, ok := tokens[v]
		if !ok {
			t.Errorf("contrast: variant %q absent from tokens", v)
			continue
		}
		fg, surface, alt := roles["textMuted"], roles["surface"], roles["surfaceAlt"]
		if fg == "" || surface == "" {
			t.Errorf("contrast: variant %q role textMuted/surface empty", v)
			continue
		}
		ratio := gateContrast(t, fg, surface)
		want, listed := mutedSurfaceKnownFail[v]
		if listed {
			seen[v] = true
		}
		switch {
		case listed && ratio >= floor:
			t.Errorf("contrast: variant %s textMuted(%s) vs surface(%s) = %.2f:1 now clears %.1f:1 — remove it from mutedSurfaceKnownFail", v, fg, surface, ratio, floor)
		case listed && math.Abs(ratio-want) > 0.01:
			t.Errorf("contrast: variant %s textMuted(%s) vs surface(%s) = %.2f:1, recorded known-fail ratio %.2f — re-measure and update the OWNER-DECISION list", v, fg, surface, ratio, want)
		case !listed && ratio < floor:
			t.Errorf("contrast: variant %s textMuted(%s) vs surface(%s) = %.2f:1, want >= %.1f:1 (AA normal text on the muted-text bed)", v, fg, surface, ratio, floor)
		}
		if alt != "" {
			t.Logf("muted-on-surface: %-10s %s on surface %s = %.2f:1 (known-fail=%v); on surfaceAlt %s = %.2f:1; on background %s = %.2f:1",
				v, fg, surface, ratio, listed, alt, gateContrast(t, fg, alt), roles["background"], gateContrast(t, fg, roles["background"]))
		}
	}
	for v := range mutedSurfaceKnownFail {
		if !seen[v] {
			t.Errorf("mutedSurfaceKnownFail entry %q is not a wantVariants member — the OWNER-DECISION list rotted", v)
		}
	}
}

// TestParseExtraVariant pins F3: Parse becomes data-driven. A variant that
// is NOT in FrozenVariants but matches ^[a-z0-9][a-z0-9-]{0,31}$ and
// defines exactly FrozenRoles is legal; an extra variant that is malformed
// (bad name, missing role, extra role, bad hex) makes Parse fail — today
// unknown-extra variants sail through unvalidated entirely.
func TestParseExtraVariant(t *testing.T) {
	tokens, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("Parse(TokensJSON5): %v", err)
	}
	// complete builds a full role map from the REAL FrozenRoles list, so the
	// test couples to role-count growth (19 after backgroundTint) for free.
	complete := func() map[string]string {
		roles := make(map[string]string, len(FrozenRoles))
		for _, r := range FrozenRoles {
			roles[r] = "#102030"
		}
		return roles
	}
	clone := func(src Tokens) Tokens {
		out := make(Tokens, len(src))
		for v, roles := range src {
			cp := make(map[string]string, len(roles))
			for r, h := range roles {
				cp[r] = h
			}
			out[v] = cp
		}
		return out
	}
	// serialize renders Tokens back to strict-JSON bytes (hujson
	// Standardize accepts JSON). Keys sorted for determinism.
	serialize := func(tk Tokens) []byte {
		vars := make([]string, 0, len(tk))
		for v := range tk {
			vars = append(vars, v)
		}
		sort.Strings(vars)
		var sb strings.Builder
		sb.WriteByte('{')
		for i, v := range vars {
			if i > 0 {
				sb.WriteByte(',')
			}
			roles := tk[v]
			rnames := make([]string, 0, len(roles))
			for r := range roles {
				rnames = append(rnames, r)
			}
			sort.Strings(rnames)
			sb.WriteString(`"` + v + `":{`)
			for j, r := range rnames {
				if j > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(`"` + r + `":"` + roles[r] + `"`)
			}
			sb.WriteByte('}')
		}
		sb.WriteByte('}')
		return []byte(sb.String())
	}

	// Legal extra: name pattern ok, role set complete.
	good := clone(tokens)
	good["my-valid-theme"] = complete()
	if _, err := Parse(serialize(good)); err != nil {
		t.Errorf("Parse rejected a complete extra variant: %v", err)
	}
	names, err := Names(serialize(good))
	if err != nil {
		t.Fatalf("Names on extended data: %v", err)
	}
	var found bool
	for _, n := range names {
		if n == "my-valid-theme" {
			found = true
		}
	}
	if !found {
		t.Errorf("Names() = %v, want to include the extra variant", names)
	}

	// Illegal extras: each must make Parse fail.
	badCases := []struct {
		name string
		mut  func(Tokens)
	}{
		{"incomplete roles", func(tk Tokens) {
			roles := complete()
			delete(roles, FrozenRoles[0])
			tk["bad-incomplete"] = roles
		}},
		{"unknown role", func(tk Tokens) {
			roles := complete()
			roles["notARealRole"] = "#102030"
			tk["bad-role"] = roles
		}},
		{"bad hex", func(tk Tokens) {
			roles := complete()
			roles["primary"] = "red"
			tk["bad-hex"] = roles
		}},
		{"bad name", func(tk Tokens) {
			tk["Bad Name!"] = complete()
		}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			tk := clone(tokens)
			tc.mut(tk)
			if _, err := Parse(serialize(tk)); err == nil {
				t.Errorf("Parse accepted a malformed extra variant (%s); data-driven Parse must reject it", tc.name)
			}
		})
	}
}
