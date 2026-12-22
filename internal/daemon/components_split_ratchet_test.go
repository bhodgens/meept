package daemon

// Ratchet for the components.go split (plan 20261220-godfiles, 03-components,
// issue #251). Phase A landed every top-level declaration outside
// NewComponents into components_*.go; components.go keeps the spine plus the
// 5,485-line NewComponents function, which Phase B carves into stageNN
// functions. Phase B carved every stage out, so the floor is the spine plus
// the shell; the limit is pinned there and only ever goes DOWN.

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// pkgDir resolves this package's source directory. The daemon TestMain
// changes the working directory, so relative paths are not safe here.
func pkgDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(file)
}

const (
	componentsGoLineLimit = 1325 // measured Phase B floor (spine + the NewComponents shell)
	componentsShardLimit  = 2600
)

func TestComponentsSplitRatchet(t *testing.T) {
	t.Run("components.go under line budget", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join(pkgDir(t), "components.go"))
		if err != nil {
			t.Fatalf("read components.go: %v", err)
		}
		lines := bytes.Count(data, []byte("\n"))
		if lines > componentsGoLineLimit {
			t.Errorf("internal/daemon/components.go has %d lines, limit %d (issue #251, plan 20261220-godfiles): "+
				"extract into components_*.go shards instead of raising the limit", lines, componentsGoLineLimit)
		}
	})

	t.Run("components shards under line budget", func(t *testing.T) {
		shards, err := filepath.Glob(filepath.Join(pkgDir(t), "components_*.go"))
		if err != nil {
			t.Fatalf("glob components_*.go: %v", err)
		}
		for _, name := range shards {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			lines := bytes.Count(data, []byte("\n"))
			if lines > componentsShardLimit {
				t.Errorf("internal/daemon/%s has %d lines, limit %d (issue #251): split the shard further",
					name, lines, componentsShardLimit)
			}
		}
	})

	t.Run("package still declares Components and NewComponents", func(t *testing.T) {
		files, err := filepath.Glob(filepath.Join(pkgDir(t), "*.go"))
		if err != nil {
			t.Fatalf("glob *.go: %v", err)
		}
		var hasType, hasCtor bool
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch d := n.(type) {
				case *ast.TypeSpec:
					if d.Name != nil && d.Name.Name == "Components" {
						hasType = true
					}
				case *ast.FuncDecl:
					if d.Name != nil && d.Name.Name == "NewComponents" {
						hasCtor = true
					}
				}
				return true
			})
		}
		if !hasType {
			t.Errorf("the daemon package no longer declares type Components (issue #251)")
		}
		if !hasCtor {
			t.Errorf("the daemon package no longer declares NewComponents (issue #251)")
		}
	})
}
