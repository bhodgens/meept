//go:build omni_gate_pending

package omni

// Gate test T2 (leaf 01/00T; master.md R1 registry inversion): the omni
// package's PRODUCTION .go files import only stdlib — never
// coder/websocket, google (any vendor SDK), internal/llm,
// internal/config, or any non-stdlib path. The scan uses go/parser over
// the package directory (NOT grep, NOT build-tag hacks): it runs against
// whatever .go sources exist here, so it stays meaningful as leaves
// 01/01+ land files.
//
// RED state today: the production package omni does not exist yet, so
// this package cannot build at all until leaf 01/01 lands it (the file
// fails to build until the package exists).

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoVendorImports (T2): every production .go file in this package
// imports stdlib only, under the documented whitelist rules.
func TestNoVendorImports(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}

	fset := token.NewFileSet()
	foundAny := false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue // production sources only: _test.go may import testing-only helpers freely
		}
		foundAny = true
		path := filepath.Join(dir, name)
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if violation := importViolation(p); violation != "" {
				t.Errorf("%s imports %q: %s (omni core is stdlib-only, master.md R1 registry inversion)", name, p, violation)
			}
		}
	}
	if !foundAny {
		t.Fatal("no production .go files found in package omni — leaf 01/01 has not landed the package yet (RED for missing implementation)")
	}
}

// importViolation returns a human-readable rule name for a forbidden
// import path, "" for allowed (stdlib).
func importViolation(path string) string {
	if path == "coder/websocket" || strings.HasPrefix(path, "coder/websocket/") ||
		strings.HasPrefix(path, "github.com/coder/websocket") {
		return "rule R1: no coder/websocket (transport belongs to the adapters, child-side)"
	}
	if path == "google" || strings.HasPrefix(path, "google/") ||
		strings.Contains(path, "google.golang.org") || strings.Contains(path, "cloud.google.com") ||
		strings.Contains(path, "github.com/google/") {
		return "rule R1: no google vendor SDK"
	}
	if strings.HasPrefix(path, "github.com/bhodgens/meept/internal/llm") {
		return "rule R1: no internal/llm import (posture stays daemon-side)"
	}
	if strings.HasPrefix(path, "github.com/bhodgens/meept/internal/config") {
		return "rule R1: no internal/config import"
	}
	if !isStdlibLike(path) {
		return "rule R1: no non-stdlib import"
	}
	return ""
}

// isStdlibLike reports whether the import path is stdlib: no dot in the
// first path element (domain-style module paths and internal/... both
// carry one; encoding/json, go/parser, context do not).
func isStdlibLike(path string) bool {
	if strings.HasPrefix(path, "github.com/bhodgens/meept/") {
		return false // any repo-internal import beyond this package's own is out of contract
	}
	first := path
	if i := strings.IndexByte(path, '/'); i >= 0 {
		first = path[:i]
	}
	return !strings.Contains(first, ".")
}

// The rule set is self-checking: stdlib paths must pass, forbidden shapes
// must trip — so the scanner above can never silently rot into a no-op.
func TestImportViolationRules(t *testing.T) {
	allowed := []string{"context", "encoding/json", "errors", "fmt", "go/parser", "sync", "time"}
	for _, p := range allowed {
		if v := importViolation(p); v != "" {
			t.Errorf("stdlib import %q flagged: %s", p, v)
		}
	}
	forbidden := map[string]string{
		"coder/websocket":                          "coder",
		"github.com/coder/websocket":               "coder",
		"cloud.google.com/go/speech/apiv2":         "google",
		"github.com/google/generative-ai-go":       "google",
		"github.com/bhodgens/meept/internal/llm":    "llm",
		"github.com/bhodgens/meept/internal/config": "config",
		"github.com/some/vendor/sdk":               "non-stdlib",
		"github.com/bhodgens/meept/internal/voice":  "non-stdlib",
	}
	for p, want := range forbidden {
		v := importViolation(p)
		if v == "" {
			t.Errorf("forbidden import %q NOT flagged (scanner no-op)", p)
			continue
		}
		if !strings.Contains(v, want) {
			t.Errorf("import %q flagged as %q, want a rule naming %q", p, v, want)
		}
	}
}
