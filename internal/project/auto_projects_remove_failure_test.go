package project

// Pins L-4: a sweep that unregisters a project but fails to remove its
// directory must NOT report the id as removed. The caller is told only about
// trees that are actually gone.

import (
	"context"
	"os"
	"testing"
)

func TestSweepAutoProjectsRemoveFailureNotReportedRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove a child of a read-only directory; permission-based failure unavailable")
	}
	pm, root := newAutoProjectTestManager(t)
	p := registerAutoProject(t, pm, root, "stuck-ab12cd34")

	// Make the auto root itself read-only so RemoveAll(<root>/<slug>) fails
	// with a permission error while git probes inside the tree still work.
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatalf("chmod auto root: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

	ref := func(string) bool { return false }
	removed, err := pm.SweepAutoProjects(context.Background(), ref)
	if err != nil {
		t.Fatalf("SweepAutoProjects: %v", err)
	}
	if len(removed) != 0 {
		t.Fatalf("removed = %v, want none: the directory could not be removed, so reporting the id tells callers the tree is gone (L-4)", removed)
	}
	// The row is still unregistered (the sweep's register-then-remove order),
	// but the orphan directory must be visible, never silently reported gone.
	if _, gerr := pm.Get(context.Background(), p.ID); gerr == nil {
		t.Error("project row still registered after sweep")
	}
	if _, serr := os.Stat(p.LocalPath); serr != nil {
		t.Fatalf("project directory vanished despite a failed RemoveAll: %v", serr)
	}
}
