package project

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// newMkdirTestManager builds a ProjectManager rooted at base with no
// store/recents: ResolveUnderBaseDir and MkdirUnderBaseDir touch neither.
func newMkdirTestManager(base string) *ProjectManager {
	return NewProjectManager(nil, nil, config.ProjectsConfig{BaseDir: base},
		slog.New(slog.DiscardHandler))
}

// TestResolveUnderBaseDirContainment pins the lexical containment guard the
// project.mkdir lane relies on (bughunt 2026-12-27 A8 had no pin at all):
// relative names resolve under base_dir, absolute paths inside the root are
// accepted as-is, and every escape shape — `..` components, an absolute path
// outside the root, an empty path — is refused before any mkdir happens.
func TestResolveUnderBaseDirContainment(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	pm := newMkdirTestManager(base)

	accept := []struct {
		name string
		in   string
		want string
	}{
		{"relative name", "newdir", filepath.Join(base, "newdir")},
		{"nested relative", "a/b/c", filepath.Join(base, "a", "b", "c")},
		{"absolute inside", filepath.Join(base, "x", "y"), filepath.Join(base, "x", "y")},
		{"base dir itself", base, base},
	}
	for _, tc := range accept {
		got, err := pm.ResolveUnderBaseDir(tc.in)
		if err != nil {
			t.Errorf("%s: ResolveUnderBaseDir(%q) error = %v, want %q", tc.name, tc.in, err, tc.want)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: ResolveUnderBaseDir(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}

	refuse := []struct {
		name string
		in   string
	}{
		{"dot-dot climb", "../escape"},
		{"nested dot-dot", "a/../../escape"},
		{"dot-dot with backslash", `a\..\..\escape`},
		{"absolute outside", outside},
		{"absolute sibling prefix", base + "-sibling"},
		{"empty", "   "},
	}
	for _, tc := range refuse {
		got, err := pm.ResolveUnderBaseDir(tc.in)
		if err == nil {
			t.Errorf("%s: ResolveUnderBaseDir(%q) = %q, want error", tc.name, tc.in, got)
		}
	}
}

// TestResolveUnderBaseDirSymlinkEscapeIsLexical pins the CURRENT bar of the
// project.mkdir containment guard (bughunt 2026-12-27 A8, owner decision
// pending). The guard is lexical: it cleans the client path and checks the
// base_dir prefix, but it does not EvalSymlinks, so a symlink that already
// exists INSIDE base_dir and points outside it turns "link/child" into a
// directory created outside the root.
//
// This test asserts the escape happens so the behavior is documented and
// visible in CI rather than silent. It is a KNOWN GAP, not an endorsement:
// if the guard is upgraded to resolve symlinks (EvalSymlinks / openat), this
// pin must be inverted — that change is the point of the owner decision.
func TestResolveUnderBaseDirSymlinkEscapeIsLexical(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "base")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatalf("mkdir base: %v", err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable on this platform/filesystem: %v", err)
	}
	pm := newMkdirTestManager(base)

	target, err := pm.ResolveUnderBaseDir("link/child")
	if err != nil {
		t.Fatalf("ResolveUnderBaseDir(link/child) = %v; lexical guard acceptance changed — invert this pin if the guard now resolves symlinks", err)
	}
	want := filepath.Join(base, "link", "child")
	if target != want {
		t.Fatalf("ResolveUnderBaseDir(link/child) = %q, want the lexical %q", target, want)
	}
	if err := pm.MkdirUnderBaseDir(context.Background(), target); err != nil {
		t.Fatalf("MkdirUnderBaseDir(%q): %v", target, err)
	}
	info, err := os.Stat(filepath.Join(outside, "child"))
	if err != nil || !info.IsDir() {
		t.Fatalf("expected the symlink to carry the mkdir OUTSIDE base_dir (lexical guard); outside/child stat err = %v", err)
	}
	// The string-level guard is what it claims: the path it returned is
	// under base_dir. The gap is that the filesystem is not.
	if !strings.HasPrefix(target, base+string(filepath.Separator)) {
		t.Fatalf("returned path %q is not lexically under %q", target, base)
	}
}
