//go:build !gate_pending

package theme

// 20261219-theme-variants TEST-GATE T5 (leaf 00TG, matrix F10; master C6).
//
// Pins the user theme file merge semantics for ~/.meept/theme.json5:
//   - a custom variant in the user file joins the registry
//   - a name collision with a built-in (cyberpunk): USER FILE WINS
//   - an incomplete variant is skipped with a warn, load does NOT abort
//   - absent/empty/malformed file = built-ins only, never fatal
//   - LoadUser takes an injected dir (tests use t.TempDir(), NEVER ~/.meept)
//
// RED at HEAD: LoadUser and Registry do not exist (compile failure).
// Excluded behind gate_pending until leaf 07 lands.
//
// Registry() sync.Once note: the contract caches the merged registry on
// first call, so ONLY TestUserTheme asserts Registry() — it is the first
// Registry caller in this package at HEAD, and it isolates HOME so the
// once-load reads the temp dir, not the developer's real ~/.meept. The
// other tests exercise LoadUser directly (no once-state).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateFullRoles builds a complete role map from the live FrozenRoles list so
// the fixtures track role-set growth (19 after backgroundTint) for free.
// Control-agent fix 2026-12-19 (master delta (f)): the original expression
// emitted 5-hex-digit values ("#1X2Y0"), violating the #RRGGBB rule this
// same gate enforces in Parse — no honest implementation could pass. Now
// emits valid 6-digit hexes; all assertions below are unchanged.
func gateFullRoles(base byte) map[string]string {
	const digits = "0123456789ABCDEF"
	roles := make(map[string]string, len(FrozenRoles))
	for i, r := range FrozenRoles {
		v := (base + byte(i*7)) & 0xFF
		roles[r] = "#" + string([]byte{
			digits[(v>>4)&0xF], digits[v&0xF],
			digits[(v>>4)&0xF], digits[v&0xF],
			digits[v&0xF], digits[(v>>4)&0xF],
		})
	}
	return roles
}

// gateWriteUserTheme writes a theme.json5 into dir with the given variants.
// JSON5 accepts plain JSON (comments legal, unneeded here).
func gateWriteUserTheme(t *testing.T, dir string, variants map[string]map[string]string) {
	t.Helper()
	data, err := json.Marshal(variants)
	if err != nil {
		t.Fatalf("marshal user theme: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	path := filepath.Join(dir, "theme.json5")
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestUserTheme pins the C6 merge rules: LoadUser(injected dir) and the
// once-cached Registry() (HOME-isolated to the same temp dir).
func TestUserTheme(t *testing.T) {
	builtins, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}

	home := t.TempDir() // isolated HOME — the real ~/.meept is never read or written
	userDir := filepath.Join(home, ".meept")
	t.Setenv("HOME", home)     // os.UserHomeDir honors $HOME; Registry() resolves ~/.meept through it
	t.Setenv("MEEPT_HOME", "") // config.MeeptHome prefers $MEEPT_HOME; clear it so HOME is the only source

	// Fixture: one custom variant, one cyberpunk override (collision ->
	// user wins), one incomplete variant (skip, no abort).
	// Control-agent fix 2026-12-19 (delta (f) cont.): pin the primary of the
	// custom fixture explicitly — the generator's own first role value never
	// equalled customPrimary, so the assertion contradicted its fixture.
	const userPrimary = "#12AB34"
	const customPrimary = "#0F0F0F"
	incomplete := gateFullRoles(0x20)
	delete(incomplete, FrozenRoles[0]) // missing one role -> invalid

	custom := gateFullRoles(0x0F)
	custom["primary"] = customPrimary

	cyberpunkOverride := gateFullRoles(0x30)
	cyberpunkOverride["primary"] = userPrimary

	gateWriteUserTheme(t, userDir, map[string]map[string]string{
		"my-custom":   custom,
		"cyberpunk":   cyberpunkOverride,
		"broken-half": incomplete,
	})

	// --- LoadUser(injected dir) ------------------------------------------
	user, err := LoadUser(userDir)
	if err != nil {
		t.Fatalf("LoadUser(%s): %v — an incomplete variant must be SKIPPED with a warn, never abort the load (C6)", userDir, err)
	}
	// 1. Custom variant present and complete.
	if got := user.Hex("my-custom", "primary"); !strings.EqualFold(got, customPrimary) {
		t.Errorf("LoadUser: my-custom.primary = %q, want %q", got, customPrimary)
	}
	for _, r := range FrozenRoles {
		if user.Hex("my-custom", r) == "" {
			t.Errorf("LoadUser: my-custom missing role %q after merge", r)
		}
	}
	// 2. Collision: user hexes WIN over built-ins.
	if got := user.Hex("cyberpunk", "primary"); !strings.EqualFold(got, userPrimary) {
		t.Errorf("LoadUser: cyberpunk.primary = %q, want user override %q (user file wins, C6)", got, userPrimary)
	}
	// 3. Incomplete variant: skipped; the other two surviving proves the
	// load did not abort.
	if _, ok := user["broken-half"]; ok {
		t.Error("LoadUser kept the incomplete variant broken-half; C6 says skip with warn")
	}

	// --- Registry() = built-ins merged with user --------------------------
	// First Registry() caller in this package (see file header).
	reg := Registry()
	if got := reg.Hex("my-custom", "primary"); !strings.EqualFold(got, customPrimary) {
		t.Errorf("Registry: my-custom.primary = %q, want %q (user variant joined the registry)", got, customPrimary)
	}
	if got := reg.Hex("cyberpunk", "primary"); !strings.EqualFold(got, userPrimary) {
		t.Errorf("Registry: cyberpunk.primary = %q, want user override %q", got, userPrimary)
	}
	if _, ok := reg["broken-half"]; ok {
		t.Error("Registry contains skipped incomplete variant broken-half")
	}
	// Built-ins the user file does not shadow must survive unchanged.
	for _, v := range FrozenVariants {
		if v == "cyberpunk" {
			continue // deliberately shadowed by the fixture
		}
		for _, r := range FrozenRoles {
			if reg.Hex(v, r) != builtins.Hex(v, r) {
				t.Errorf("Registry: variant %s role %s = %q, want built-in %q unchanged", v, r, reg.Hex(v, r), builtins.Hex(v, r))
			}
		}
	}
}

// TestUserThemeAbsent pins C6's silent no-op: an empty dir -> no error, no
// variants (built-in zero-diff is covered by Registry in TestUserTheme's
// once-state; Leaf 07's T2 pins its own startup-path variant).
func TestUserThemeAbsent(t *testing.T) {
	dir := t.TempDir() // empty — no theme.json5
	user, err := LoadUser(dir)
	if err != nil {
		t.Errorf("LoadUser(absent file): %v, want silent no-op (nil error)", err)
	}
	if len(user) != 0 {
		t.Errorf("LoadUser(absent file) returned %d variants, want none", len(user))
	}
}

// TestUserThemeMalformedFile pins C6's resilience: a garbage theme.json5
// must degrade to warn + no user variants, never an error path that breaks
// startup.
func TestUserThemeMalformedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "theme.json5")
	if err := os.WriteFile(path, []byte("{this is not json5 at all"), 0o600); err != nil {
		t.Fatalf("seed malformed file: %v", err)
	}
	user, err := LoadUser(dir)
	if err != nil {
		t.Errorf("LoadUser(malformed file): %v — C6: malformed user file -> warn + built-ins only, never fatal", err)
	}
	if len(user) != 0 {
		t.Errorf("LoadUser(malformed) returned %d variants, want zero usable", len(user))
	}
}
