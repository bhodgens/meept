//go:build gate_pending

package tui

// 20261219-theme-variants TEST-GATE T3 (leaf 00TG, matrix F9; master C7).
//
// Pins the LIVE theme swap: tui.ApplyTheme(name) re-runs the whole palette
// chain mid-session — SetPalette + viz + models/palette bridges + a.styles
// rebuild — so an already-constructed App repaints without a restart.
// Per the T3 note, at least THREE independent style surfaces (Title,
// StatusBar, PanelBorder) must change so a partial rebuild fails the gate;
// structural assertions only, no terminal emulation.
//
// RED at HEAD: ApplyTheme does not exist (compile failure). Excluded
// behind gate_pending until leaf 06 lands.

import (
	"image/color"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
)

// gateSameHex compares a resolved color against a token hex string.
func gateSameHex(t *testing.T, c color.Color, want string) bool {
	t.Helper()
	if c == nil {
		return false
	}
	r, g, b, _ := c.RGBA()
	got := gateTUIHex(r>>8, g>>8, b>>8)
	return strings.EqualFold(got, want)
}

func gateTUIHex(r, g, b uint32) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 7)
	out[0] = '#'
	for i, v := range []uint32{r, g, b} {
		out[1+i*2] = digits[(v>>4)&0xF]
		out[2+i*2] = digits[v&0xF]
	}
	return string(out)
}

// TestApplyTheme pins C7: ApplyTheme("nord") on an already-constructed app
// (built under cyberpunk) flips the palette, the legacy Color* vars, AND
// the app's cached styles — no restart involved. Unknown names abort with
// an error and leave the prior theme fully intact.
func TestApplyTheme(t *testing.T) {
	tk, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}
	nordPrimary := tk.Hex("nord", "primary")
	nordText := tk.Hex("nord", "textPrimary")
	if nordPrimary == "" || nordText == "" {
		t.Fatal("nord variant missing from tokens (leaf 01 prerequisite for turning this gate green)")
	}
	if strings.EqualFold(nordPrimary, tk.Hex("cyberpunk", "primary")) {
		t.Fatal("test precondition: nord primary must differ from cyberpunk primary to observe the swap")
	}

	// Baseline: cyberpunk, then construct the app through the existing
	// headless harness (createTestApp captures DefaultStyles() at build).
	if err := SetPalette("cyberpunk"); err != nil {
		t.Fatalf("baseline SetPalette(cyberpunk): %v", err)
	}
	t.Cleanup(func() {
		if err := SetPalette(theme.FrozenVariants[0]); err != nil {
			t.Errorf("cleanup SetPalette: %v", err)
		}
	})
	app := createTestApp()
	if !gateSameHex(t, app.styles.Title.GetForeground(), tk.Hex("cyberpunk", "primary")) {
		t.Fatalf("baseline app.styles.Title foreground is not cyberpunk primary — harness broken, swap unobservable")
	}

	if err := ApplyTheme("nord"); err != nil {
		t.Fatalf("ApplyTheme(nord): %v", err)
	}

	// 1. Package palette resolved to nord.
	if !gateSameHex(t, Current().Primary, nordPrimary) {
		t.Errorf("Current().Primary after ApplyTheme(nord) = %v, want %s", Current().Primary, nordPrimary)
	}
	// 2. Legacy Color* vars repointed (hundreds of direct references).
	if !gateSameHex(t, ColorPrimary, nordPrimary) {
		t.Errorf("ColorPrimary after ApplyTheme(nord) = %v, want %s", ColorPrimary, nordPrimary)
	}
	if !gateSameHex(t, ColorForeground, nordText) {
		t.Errorf("ColorForeground after ApplyTheme(nord) = %v, want %s", ColorForeground, nordText)
	}
	// 3. The ALREADY-CONSTRUCTED app's cached styles rebuilt — three
	//    independent surfaces so a partial rebuild fails (T3 note).
	if !gateSameHex(t, app.styles.Title.GetForeground(), nordPrimary) {
		t.Errorf("live-swap broken: app.styles.Title foreground %v, want nord primary %s (styles not rebuilt, restart still required)",
			app.styles.Title.GetForeground(), nordPrimary)
	}
	if !gateSameHex(t, app.styles.StatusBar.GetForeground(), nordText) {
		t.Errorf("live-swap broken: app.styles.StatusBar foreground %v, want nord textPrimary %s",
			app.styles.StatusBar.GetForeground(), nordText)
	}
	if !gateSameHex(t, app.styles.PanelBorder.GetBorderTopForeground(), nordPrimary) {
		t.Errorf("live-swap broken: app.styles.PanelBorder top foreground %v, want nord primary %s",
			app.styles.PanelBorder.GetBorderTopForeground(), nordPrimary)
	}

	// 4. Error path: unknown name aborts the chain, prior theme intact.
	errBad := ApplyTheme("definitely-not-a-theme")
	if errBad == nil {
		t.Fatal("ApplyTheme(definitely-not-a-theme) = nil error, want error naming valid variants")
	}
	if !gateSameHex(t, Current().Primary, nordPrimary) {
		t.Errorf("failed ApplyTheme mutated the palette: Current().Primary = %v, want nord %s intact (C7: prior theme fully intact)",
			Current().Primary, nordPrimary)
	}
	if !gateSameHex(t, app.styles.Title.GetForeground(), nordPrimary) {
		t.Errorf("failed ApplyTheme rebuilt styles anyway: Title foreground = %v, want nord %s intact",
			app.styles.Title.GetForeground(), nordPrimary)
	}
}
