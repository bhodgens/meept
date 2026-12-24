//go:build !windows

// Issue #264 pin: the sqlite-vec cgo dependency chain
// (github.com/asg017/sqlite-vec-go-bindings/cgo) must never reach
// ./internal/rpc's import graph on non-darwin cross-builds. That package is
// cgo-only (every file is `import "C"`), so under CGO_ENABLED=0 cross-builds
// its Go files are all excluded and `go build ./internal/rpc` fails with
// "build constraints exclude all Go files". The registration path lives in
// internal/memory/vector behind //go:build cgo; if a future change re-adds an
// unguarded import, the go-list subtest below fails, and even if `go list` is
// unavailable the textual sweep fails on any cgo-bindings import in a file
// without a cgo build constraint.
//
// Skipped under -short (the go-list subtest spawns toolchain commands).
package rpc

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const vecCGOPkg = "github.com/asg017/sqlite-vec-go-bindings/cgo"

// repoRoot walks up from the test's working directory to the go.mod directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod found above the test working directory")
		}
		dir = parent
	}
}

// TestPin_SQLiteVecCGOExcludedFromCrossBuilds is the regression pin for the
// issue #264 fix: cross-build dependency lists of ./internal/rpc must not
// contain the cgo-only sqlite-vec bindings package.
func TestPin_SQLiteVecCGOExcludedFromCrossBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("issue #264 pin spawns go list; skipped under -short")
	}
	root := repoRoot(t)
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-e", "-deps", "./internal/rpc/")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
			out, err := cmd.Output()
			if err != nil {
				// -e tolerates the known non-vec cross blockers (tree-sitter,
				// internal/llm unix-only syscalls); a hard list failure here
				// means the environment cannot answer, not that the pin is
				// violated.
				t.Skipf("go list failed: %v", err)
			}
			for _, line := range strings.Split(string(out), "\n") {
				if strings.TrimSpace(line) == vecCGOPkg {
					t.Errorf("issue #264 regression: %s reaches ./internal/rpc deps under GOOS=%s CGO_ENABLED=0; the sqlite-vec registration path must stay behind //go:build cgo", vecCGOPkg, goos)
				}
			}
		})
	}
}

// TestPin_VecCGOImportsCarryCGOConstraint is the toolchain-free belt: every
// non-test Go file importing the cgo sqlite-vec bindings must sit behind a
// `cgo` build constraint. A bare unguarded import breaks all cross-builds.
func TestPin_VecCGOImportsCarryCGOConstraint(t *testing.T) {
	root := repoRoot(t)
	constraintRe := regexp.MustCompile(`(?m)^//go:build.*\bcgo\b`)
	// An import LINE (plain, aliased, or blank) of the cgo bindings
	// package — not a bare substring, so prose comments naming the path
	// neither trip the pin nor hide a real import (#264 review).
	importLineRe := regexp.MustCompile(`(?m)^\s*(?:[A-Za-z_.][\w.]*\s+)?"github\.com/asg017/sqlite-vec-go-bindings/cgo"$`)
	var violations []string
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// Match the IMPORT line, not a substring of the whole file:
		// a comment naming the full package path must not trip the
		// pin, and an aliased/blank import still must (#264 review).
		if !importLineRe.Match(b) {
			return nil
		}
		if !constraintRe.Match(b) {
			rel, _ := filepath.Rel(root, path)
			violations = append(violations, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) > 0 {
		t.Errorf("issue #264 regression: files importing %s without a cgo build constraint (breaks GOOS=windows/linux cross-builds): %s",
			vecCGOPkg, strings.Join(violations, ", "))
	}
}
