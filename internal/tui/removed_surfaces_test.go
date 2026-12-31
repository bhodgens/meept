package tui

// TUI removed surfaces gate — plans/20261231-rail-shell-theme-parity/
// 02-tui-shell/00T-tui-gate.md (T4).
//
// Pins master R6/R8: the old sidebar model, the braille viz tick message,
// the sidebar toggle binding and the retired full-screen sessions view leave
// zero references anywhere in the internal/tui package sources. The tokens
// are assembled at run time so this scanner file does not match itself.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRemovedSurfaces scans every .go source in the package directory.
func TestRemovedSurfaces(t *testing.T) {
	forbidden := []struct {
		what   string
		needle string
	}{
		{"old sidebar model", "Sidebar" + "Model"},
		{"retired full-screen sessions view", "View" + "Sessions"},
		{"braille viz tick message", "Viz" + "TickMsg"},
		{"sidebar toggle binding", "keys." + "Sidebar"},
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}

	scanned := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		scanned++
		path := entry.Name()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, f := range forbidden {
				if strings.Contains(line, f.needle) {
					t.Errorf("%s:%d still references the %s (%s); R6/R8 require zero references in internal/tui/*.go: %s",
						filepath.ToSlash(path), i+1, f.what, f.needle, strings.TrimSpace(line))
				}
			}
		}
	}
	if scanned == 0 {
		t.Fatal("no .go files scanned in internal/tui; the scanner ran in the wrong directory")
	}
}
