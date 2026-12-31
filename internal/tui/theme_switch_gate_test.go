package tui

// 20261219-theme-variants TEST-GATE T4 (leaf 00TG, matrix F5; master C3).
//
// Pins the /theme command: "/theme <name>" validates against the registry,
// persists rendering.ui_theme into client.json5 (persistVerbosity idiom,
// internal/tui/config.go:390), applies LIVE via ApplyTheme (C7), and the
// status text must NOT hint at a restart. Bad names error naming valid
// variants and leave the config untouched.
//
// Driven through the existing in-package handler style
// (command_handler_plan_test.go: NewCommandHandler + executeSync).
// RED at HEAD: "theme" is not in sharedclient.builtinCommands, so
// executeSync falls into the "unknown command: /theme" default and nothing
// is persisted — asserted below as the CURRENT failing behavior (this test
// compiles at HEAD; it fails on behavior, not symbols). Persistence uses a
// temp HOME + temp cwd, NEVER the real ~/.meept. Excluded behind
// gate_pending until leaf 03 lands.

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
	"github.com/tailscale/hujson"
)

// gateThemeSameHex compares a resolved color against a token hex string.
// Self-contained (the live_swap gate file may be excluded independently).
func gateThemeSameHex(t *testing.T, c color.Color, want string) bool {
	t.Helper()
	if c == nil {
		return false
	}
	r, g, b, _ := c.RGBA()
	const digits = "0123456789ABCDEF"
	got := []byte{'#',
		digits[(r>>4)&0xF], digits[r&0xF],
		digits[(g>>4)&0xF], digits[g&0xF],
		digits[(b>>4)&0xF], digits[b&0xF]}
	return strings.EqualFold(string(got), want)
}

// gateIsolateHome points HOME (and cwd, for the project-local
// .meept/client.json5 probe) at a temp dir so persists land there, never in
// the real ~/.meept. Returns the resolved user-global client.json5 path.
func gateIsolateHome(t *testing.T) (home, clientPath string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MEEPT_HOME", "") // config.MeeptHome prefers $MEEPT_HOME; clear it so HOME is the only source
	cwd := t.TempDir()
	t.Chdir(cwd)
	// os.UserHomeDir on darwin honors $HOME.
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Fatalf("home isolation failed: UserHomeDir=%q err=%v want %q", got, err, home)
	}
	return home, filepath.Join(home, ".meept", "client.json5")
}

// gateReadUITheme extracts rendering.ui_theme from an on-disk client.json5
// ("" when the file or key is absent).
func gateReadUITheme(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read %s: %v", path, err)
	}
	std, err := hujson.Standardize(raw)
	if err != nil {
		t.Fatalf("standardize %s: %v", path, err)
	}
	var root map[string]any
	if err := json.Unmarshal(std, &root); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	rendering, _ := root["rendering"].(map[string]any)
	v, _ := rendering["ui_theme"].(string)
	return v
}

// TestThemeCommand pins C3 end-to-end through the handler.
func TestThemeCommand(t *testing.T) {
	_, clientPath := gateIsolateHome(t)
	t.Cleanup(func() {
		if err := SetPalette("cyberpunk"); err != nil {
			t.Errorf("cleanup SetPalette: %v", err)
		}
	})

	h := NewCommandHandler(nil)

	// --- "/theme nord" ----------------------------------------------------
	// PASS state (leaf 03): no error; client.json5 rendering.ui_theme ==
	// "nord"; Current() resolves nord IN THIS SESSION (live, no restart);
	// status text names no restart.
	//
	// RED at HEAD: "theme" is unregistered in sharedclient.builtinCommands,
	// so this hits the unknown-command default (asserted first as the
	// current failing behavior).
	res := h.executeSync(&SlashCommand{Name: "theme", Args: []string{"nord"}})
	if res == nil {
		t.Fatal("executeSync(/theme nord) returned nil")
	}
	if strings.HasPrefix(res.Output, "unknown command") {
		t.Errorf("RED: /theme is unhandled — %q (leaf 03 must add case \"theme\" + builtin registration)", res.Output)
	}
	if res.IsError {
		t.Errorf("/theme nord returned an error result: %q", res.Output)
	}

	if got := gateReadUITheme(t, clientPath); got != "nord" {
		t.Errorf("persisted rendering.ui_theme = %q, want %q (client.json5 must be written via the persistVerbosity pattern)",
			got, "nord")
	}
	if strings.Contains(strings.ToLower(res.Output), "restart") {
		t.Errorf("status output %q mentions a restart — the swap is LIVE now (master ruling (a)), no restart hint allowed", res.Output)
	}
	// Live-apply observable: the in-process palette resolved nord.
	tk, err := theme.Parse(theme.TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}
	if want := tk.Hex("nord", "primary"); want != "" && !gateThemeSameHex(t, Current().Primary, want) {
		t.Errorf("Current().Primary after /theme nord = %v, want nord %s in the SAME session (live apply, C7)", Current().Primary, want)
	}

	// --- "/theme <bad>" ---------------------------------------------------
	// Error naming valid variants; config untouched.
	// RED at HEAD: also the unknown-command default.
	bad := h.executeSync(&SlashCommand{Name: "theme", Args: []string{"definitely-not-a-theme"}})
	if bad == nil {
		t.Fatal("executeSync(/theme bad) returned nil")
	}
	if !bad.IsError {
		t.Errorf("/theme definitely-not-a-theme = IsError:false, want an error result (output %q)", bad.Output)
	}
	if strings.EqualFold(bad.Output, "nord") || !strings.Contains(bad.Output, "cyberpunk") {
		t.Errorf("bad-name error %q does not name valid variants (C3: error naming valid variants)", bad.Output)
	}
	if got := gateReadUITheme(t, clientPath); got != "nord" {
		t.Errorf("bad /theme mutated config: rendering.ui_theme = %q, want prior %q untouched", got, "nord")
	}
}

// TestThemeCommandBare pins the bare "/theme" arm: picker modal (list from
// theme.Registry()/PaletteNames with the current variant highlighted).
// Minimal non-modal observable at gate level: bare /theme must not error
// and must not silently change ui_theme.
//
// RED at HEAD: unknown-command default.
func TestThemeCommandBare(t *testing.T) {
	_, clientPath := gateIsolateHome(t)

	h := NewCommandHandler(nil)
	res := h.executeSync(&SlashCommand{Name: "theme"})
	if res == nil {
		t.Fatal("executeSync(/theme) returned nil")
	}
	if strings.HasPrefix(res.Output, "unknown command") {
		t.Errorf("RED: bare /theme is unhandled — %q", res.Output)
	}
	if res.IsError {
		t.Errorf("bare /theme returned an error result: %q", res.Output)
	}
	if got := gateReadUITheme(t, clientPath); got != "" {
		t.Errorf("bare /theme wrote ui_theme=%q; opening the picker must not persist anything", got)
	}
}
