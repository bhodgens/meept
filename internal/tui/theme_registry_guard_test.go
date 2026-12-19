package tui

// Guard test (plan 20261219-theme-variants leaf 05, master R4/R5):
// TestNoHardcodedVariantLists fails if any UI consumer re-introduces a
// hard-coded enumeration of theme variant NAMES. The registry
// (theme.Registry() on the Go side, paletteVariantNames + the tokens mirror
// on the Flutter side) is the single source of truth: adding a variant to
// theme/tokens.json5 (or a user file) must never require editing a list of
// names in a consumer.
//
// Detection rule: a NON-exempt source file that contains quoted literals of
// TWO OR MORE distinct variant names is treated as a hard-coded enumeration.
// A single mention (e.g. naming the "cyberpunk" fallback default) is allowed
// — it is a default value, not a list. Variant names come from the embedded
// tokens.json5 at test time, so the scan tracks registry growth.
//
// Exemptions (minimal, each named with its reason below):
//   - theme/tokens.json5 itself, theme/tokens.go (FrozenVariants baseline),
//     and ui/flutter_ui/lib/theme/tokens_data.dart: the source of truth, its
//     pinned baseline, and its guarded mirror — key names ARE the data.
//   - test files (_test.go): fixtures pin the built-in names on purpose.
//   - testdata/: golden files.

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
)

// guardExemptPaths lists repo-relative paths exempt from the enumeration
// scan, with reasons:
//
//	theme/tokens.json5                          - source of truth (keys are the list)
//	ui/flutter_ui/lib/theme/tokens_data.dart    - const mirror (parity-tested vs tokens.json5)
//	theme/ *_test.go                            - fixture/registry tests pin names
var guardExemptPaths = map[string]string{
	"theme/tokens.json5":                       "source of truth",
	"theme/tokens.go":                          "defines FrozenVariants/FrozenRoles — the source-side baseline the guard itself pins against, not a consumer",
	"ui/flutter_ui/lib/theme/tokens_data.dart": "guarded const mirror of the source of truth",
}

func repoRootForGuard(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate this test file")
	}
	// this file: <root>/internal/tui/theme_registry_guard_test.go
	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "theme", "tokens.json5")); err != nil {
		t.Fatalf("repo root resolution failed at %s: %v", root, err)
	}
	return root
}

// quotedLiteralMatches finds quoted string literals ('...' or "...") in s.
// Crude but sufficient: variant names are short lowercase ascii, so a
// quoted run that equals a variant name is a name literal regardless of
// surrounding code structure.
var quotedLit = regexp.MustCompile(`'([a-z0-9-]{2,32})'|"([a-z0-9-]{2,32})"`)

func quotedNamesIn(s string) map[string]bool {
	out := map[string]bool{}
	for _, m := range quotedLit.FindAllStringSubmatch(s, -1) {
		name := m[1]
		if name == "" {
			name = m[2]
		}
		out[name] = true
	}
	return out
}

func TestNoHardcodedVariantLists(t *testing.T) {
	root := repoRootForGuard(t)

	variants := map[string]bool{}
	for _, name := range theme.Registry().Names() {
		if name == "cyberpunk" {
			continue // single-mention default is allowed; see rule above
		}
		variants[name] = true
	}
	// The known built-in set must be non-trivial or the test vacuously
	// passes; pin that the registry grew past the original three.
	if len(variants)+1 < 9 {
		t.Fatalf("expected >= 9 registry variants (8 non-default), got %d — registry broken?", len(variants)+1)
	}

	type violation struct {
		path     string
		names    []string
		hasCyber bool
	}
	var found []violation

	scan := func(rel string) {
		if reason, exempt := guardExemptPaths[rel]; exempt {
			_ = reason
			return
		}
		if strings.HasSuffix(rel, "_test.go") || strings.Contains(rel, "testdata/") {
			return
		}
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		hits := quotedNamesIn(string(data))
		var named []string
		for v := range hits {
			if variants[v] {
				named = append(named, v)
			}
		}
		if len(named) >= 2 { // two+ distinct variant names = hard-coded enumeration
			found = append(found, violation{path: rel, names: named,
				hasCyber: hits["cyberpunk"]})
		}
	}

	// Go consumers: everything under internal/ and cmd/ that touches themes.
	for _, dir := range []string{"internal", "cmd", "theme"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasSuffix(p, ".go") {
				rel, rerr := filepath.Rel(root, p)
				if rerr != nil {
					return rerr
				}
				scan(filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	// Flutter consumers: everything under ui/flutter_ui/lib except the
	// exempt mirror.
	libDir := filepath.Join(root, "ui", "flutter_ui", "lib")
	if _, err := os.Stat(libDir); err == nil {
		err := filepath.WalkDir(libDir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasSuffix(p, ".dart") {
				rel, rerr := filepath.Rel(root, p)
				if rerr != nil {
					return rerr
				}
				scan(filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk flutter lib: %v", err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat flutter lib: %v", err)
	}

	for _, v := range found {
		t.Errorf("%s hard-codes theme variant names %v — drive the list from theme.Registry() (Go) or paletteVariantNames (Flutter) instead. See docs/configuration/theming.md 'Adding a built-in variant'.",
			v.path, strings.Join(v.names, ", "))
	}
}
