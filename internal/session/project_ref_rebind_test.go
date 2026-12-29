package session

// Pin for the session-store half of delta-audit finding M-6 (2026-12-28 scope
// A), verified at f0ffb751a: the project store's boot git-identity merge
// deletes duplicate project rows, and sessions bound to a deleted id kept a
// dangling project_id. ProjectRefRebinder is the repair seam the boot replay
// (ProjectManager.RepointMergedProjectSessions) drives; this pin requires both
// stores to move EXACTLY the bound sessions onto the surviving id while
// preserving their project_path (the session's own working directory is not
// implied to move with the project id) and leaving other sessions alone.

import (
	"context"
	"testing"
)

func TestRebindProjectRefBothStores(t *testing.T) {
	ctx := context.Background()
	sqliteStore := newTestStore(t)
	defer sqliteStore.Close()
	memStore := NewMemoryStore(dupParityLogger())

	stores := map[string]Store{
		"sqlite": sqliteStore,
		"memory": memStore,
	}

	const (
		dupID    = "proj-merged-away"
		keeperID = "proj-survivor"
		otherID  = "proj-other"
	)
	for name, st := range stores {
		bound, err := CreateSession(ctx, st, CreateParams{
			ID:          "session-bound-" + name,
			Name:        "bound",
			ProjectID:   dupID,
			ProjectPath: "/work/tree-a",
		})
		if err != nil {
			t.Fatalf("%s: CreateSession(bound): %v", name, err)
		}
		other, err := CreateSession(ctx, st, CreateParams{
			ID:          "session-other-" + name,
			Name:        "other",
			ProjectID:   otherID,
			ProjectPath: "/work/tree-b",
		})
		if err != nil {
			t.Fatalf("%s: CreateSession(other): %v", name, err)
		}

		rebinder, ok := st.(ProjectRefRebinder)
		if !ok {
			t.Fatalf("%s: store does not implement ProjectRefRebinder", name)
		}
		n, err := rebinder.RebindProjectRef(ctx, dupID, keeperID)
		if err != nil {
			t.Fatalf("%s: RebindProjectRef: %v", name, err)
		}
		if n != 1 {
			t.Errorf("%s: RebindProjectRef rows = %d, want 1", name, n)
		}

		got := st.Get(bound.ID)
		if got == nil {
			t.Fatalf("%s: Get(%s) = nil after rebind", name, bound.ID)
		}
		if got.ProjectID != keeperID {
			t.Errorf("%s: session project_id = %q, want %q (dangling merged id)", name, got.ProjectID, keeperID)
		}
		if got.ProjectPath != "/work/tree-a" {
			t.Errorf("%s: session project_path = %q, want preserved %q", name, got.ProjectPath, "/work/tree-a")
		}
		if otherRow := st.Get(other.ID); otherRow == nil || otherRow.ProjectID != otherID {
			t.Errorf("%s: unrelated session project_id = %+v, want %q untouched", name, otherRow, otherID)
		}

		// Idempotent: nothing left bound to the merged id.
		if n, err := rebinder.RebindProjectRef(ctx, dupID, keeperID); err != nil || n != 0 {
			t.Errorf("%s: second RebindProjectRef = (%d, %v), want (0, nil)", name, n, err)
		}
		// A no-op self-rebind / empty ids never touch rows.
		if n, err := rebinder.RebindProjectRef(ctx, "", keeperID); err != nil || n != 0 {
			t.Errorf("%s: RebindProjectRef(empty) = (%d, %v), want (0, nil)", name, n, err)
		}
	}
}
