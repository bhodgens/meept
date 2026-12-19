package theme

// Leaf 07 T2 (20261219-theme-variants): startup-path zero-diff pins for the
// merged registry. user_gate_test.go's TestUserTheme is the sole Registry()
// (sync.Once) caller in this package by design — these tests exercise the
// un-cached mergeRegistry core so they cannot disturb that once-state, and
// additionally pin MEEPT_HOME resolution parity with leaf 08's Dart
// defaultUserThemeDir ($MEEPT_HOME else $HOME/.meept).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestRegistryZeroDiffWithoutUserFile: no theme.json5 anywhere -> the merged
// registry is byte-identical to the built-in Parse of the embed (C6/T2).
func TestRegistryZeroDiffWithoutUserFile(t *testing.T) {
	home := t.TempDir() // empty: no .meept/theme.json5

	builtins, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}

	reg := mergeRegistry(filepath.Join(home, ".meept"))
	if len(reg) != len(builtins) {
		t.Errorf("mergeRegistry(absent file): %d variants, want %d (zero-diff, C6)", len(reg), len(builtins))
	}
	for v, roles := range builtins {
		got, ok := reg[v]
		if !ok {
			t.Errorf("mergeRegistry lost built-in variant %q", v)
			continue
		}
		for r, hex := range roles {
			if got[r] != hex {
				t.Errorf("mergeRegistry: %s.%s = %q, want built-in %q unchanged", v, r, got[r], hex)
			}
		}
	}

	// Malformed file: same zero-diff (warn + built-ins only, never fatal).
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "theme.json5"), []byte("{oops"), 0o600); err != nil {
		t.Fatalf("write malformed: %v", err)
	}
	reg2 := mergeRegistry(dir2)
	if len(reg2) != len(builtins) {
		t.Errorf("mergeRegistry(malformed file): %d variants, want %d built-ins", len(reg2), len(builtins))
	}
}

// TestMergeRegistryCollisionAndIncomplete pins the merge-level C6 rules
// through the same helper Registry() caches: user hex wins a built-in name
// collision, incomplete variants drop, required baselines can be shadowed
// but never removed.
func TestMergeRegistryCollisionAndIncomplete(t *testing.T) {
	dir := t.TempDir()
	full := func() map[string]string {
		m := make(map[string]string, len(FrozenRoles))
		d := "0123456789ABCDEF"
		for i, r := range FrozenRoles {
			v := byte(0x10 + i*8)
			m[r] = "#" + string([]byte{d[(v>>4)&0xF], d[v&0xF], d[(v>>4)&0xF], d[v&0xF], d[v&0xF], d[(v>>4)&0xF]})
		}
		return m
	}
	midnight := full()
	midnight["primary"] = "#ABCDEF"
	custom := full()
	broken := full()
	delete(broken, FrozenRoles[3])

	data, err := json.Marshal(map[string]map[string]string{
		"midnight":   midnight,
		"my-variant": custom,
		"half":       broken,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "theme.json5"), data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	builtins, err := Parse(TokensJSON5)
	if err != nil {
		t.Fatalf("parse embedded tokens: %v", err)
	}
	reg := mergeRegistry(dir)

	if reg.Hex("midnight", "primary") != "#ABCDEF" {
		t.Errorf("collision: midnight.primary = %q, want user override #ABCDEF (user wins, C6)", reg.Hex("midnight", "primary"))
	}
	if len(reg["midnight"]) != len(FrozenRoles) {
		t.Errorf("collision merge changed midnight role-set size: %d", len(reg["midnight"]))
	}
	if _, ok := reg["my-variant"]; !ok {
		t.Error("user variant my-variant did not join the registry")
	}
	if _, ok := reg["half"]; ok {
		t.Error("incomplete variant half survived the merge (C6: skip with warn)")
	}
	// Built-ins the user file does not shadow stay unchanged (incl. the
	// required baselines cyberpunk/solarized — shadowable, never removable).
	for _, v := range FrozenVariants {
		if v == "midnight" {
			continue
		}
		for _, r := range FrozenRoles {
			if reg.Hex(v, r) != builtins.Hex(v, r) {
				t.Errorf("unshadowed built-in %s.%s changed: %q != %q", v, r, reg.Hex(v, r), builtins.Hex(v, r))
			}
		}
	}
}

// TestUserThemeDirResolution pins MEEPT_HOME else $HOME/.meept (the exact
// resolution leaf 08's Dart defaultUserThemeDir mirrors; parity guard for
// the one file both sides read).
func TestUserThemeDirResolution(t *testing.T) {
	home := t.TempDir()
	meept := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MEEPT_HOME", meept)
	if got := userThemeDir(); got != meept {
		t.Errorf("userThemeDir with MEEPT_HOME set = %q, want %q", got, meept)
	}
	t.Setenv("MEEPT_HOME", "")
	if got, want := userThemeDir(), filepath.Join(home, ".meept"); got != want {
		t.Errorf("userThemeDir fallback = %q, want %q", got, want)
	}
}
