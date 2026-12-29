package archive_test

// Pin for delta-audit finding M-2 (2026-12-28 scope A), verified at f0ffb751a:
// ArchivedStore.UpdateSessionsProjectPath delegated to the HOT store only, so
// an archive-resident session kept the pre-rebind project_path forever — a
// later thaw restored the stale row and the revived session ran in a directory
// the project no longer points at.
//
// The decision recorded here: the facade FORWARDS the update to archive files
// (archives are mutable by design — thaw rewrites and deletes rows in them)
// rather than refusing the rebind for archive-resident sessions.
//
// The pin requires BOTH stores to follow: the hot row and the archived row both
// move, a second archived session bound to a different path is untouched
// (positive control: the rewrite is targeted, not a blanket overwrite), and
// project_id survives.

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session/archive"
)

func TestGateAgingFacadeUpdateSessionsProjectPathFollowsArchives(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	const (
		oldPath   = "/projects/old-location"
		newPath   = "/projects/new-location"
		otherPath = "/projects/untouched"
	)

	// Archived session pinned to the old path; it rolls into the archive file.
	// SetProject bumps last_activity, so the aging stamp is applied AFTER the
	// binding (seed's own stamp runs before it).
	archivedID := f.seed("project-followup-archived", true, now, "archived bound")
	if err := f.Hot.SetProject(archivedID, "proj-followup", oldPath); err != nil {
		t.Fatalf("SetProject(archived): %v", err)
	}
	sfAgingSetTimestamps(t, f.Hot, archivedID, old)
	// Second archived session bound to an unrelated path (control).
	controlID := f.seed("project-followup-control", true, now, "archived control")
	if err := f.Hot.SetProject(controlID, "proj-control", otherPath); err != nil {
		t.Fatalf("SetProject(control): %v", err)
	}
	sfAgingSetTimestamps(t, f.Hot, controlID, old)

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, archivedID) || !sfAgingContains(rep.Rolled, controlID) {
		t.Fatalf("setup Rollover rolled=%v, want both archived sessions", rep.Rolled)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}

	// A hot (not archived) session pinned to the same old path — the hot half
	// of the contract, asserted in the same test so the fix cannot "pass" by
	// breaking the pre-existing hot delegation.
	hotID := f.seed("project-followup-hot", false, now, "hot bound")
	if err := f.Hot.SetProject(hotID, "proj-followup", oldPath); err != nil {
		t.Fatalf("SetProject(hot): %v", err)
	}

	fs := sfAgingFacade(f, archive.Options{})
	ctx := context.Background()
	if err := fs.UpdateSessionsProjectPath(ctx, oldPath, newPath); err != nil {
		t.Fatalf("facade UpdateSessionsProjectPath: %v", err)
	}

	// Hot row followed.
	if got := f.Hot.Get(hotID); got == nil || got.ProjectPath != newPath {
		t.Fatalf("hot session project_path = %+v, want %q", got, newPath)
	}

	// Archived row followed (this is the fix: it used to stay at oldPath).
	adb := sfAgingOpenRO(t, path)
	var archivedPath, archivedProject, controlPath string
	if err := adb.QueryRow(`SELECT project_path, project_id FROM sessions WHERE id = ?`, archivedID).
		Scan(&archivedPath, &archivedProject); err != nil {
		t.Fatalf("read archive row %s: %v", archivedID, err)
	}
	if archivedPath != newPath {
		t.Errorf("archive-resident session project_path = %q, want %q (stale archive path after rebind)", archivedPath, newPath)
	}
	if archivedProject != "proj-followup" {
		t.Errorf("archive-resident session project_id = %q, want %q (a rebind must not clear the binding)", archivedProject, "proj-followup")
	}
	// Control: the unrelated archived row is untouched.
	if err := adb.QueryRow(`SELECT project_path FROM sessions WHERE id = ?`, controlID).Scan(&controlPath); err != nil {
		t.Fatalf("read archive control row: %v", err)
	}
	if controlPath != otherPath {
		t.Errorf("control archived session project_path = %q, want untouched %q", controlPath, otherPath)
	}
}
