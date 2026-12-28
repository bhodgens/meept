package project

// bughunt0927 B-L4 pin (LOW, owner-decided by audit): SetScratchPath is an
// UPSERT, so a set against an unknown project id mints a minimal backing row
// (a "phantom project"). The audit left create-or-fail as a product call;
// this file pins TODAY'S behavior and records why it was not changed.
//
// Reachability audit (why the audit's owner question is answered "not
// reachable" for now):
//
//	cmd/meept/projects.go  (CLI "projects scratch")
//	  -> RPC project.scratch.set
//	  -> internal/rpc/project_scratch.go handleScratchSet
//	       pm.Get(ctx, project_id)  <-- unknown id errors HERE
//	       pm.SetScratchPath(...)   <-- never reached for an unknown id
//
// The RPC surface's unknown-id rejection is already pinned in
// internal/rpc/project_scratch_rpc_test.go ("unknown project_id errors").
// Only a direct store/seam caller can mint a row, and the store seam contract
// requires that first-set-against-a-minted-project succeeds.

import (
	"context"
	"path/filepath"
	"testing"
)

// TestScratchPathUnknownIDMintsBackingRow pins the upsert: setting an
// override for an id with no project row succeeds, stores the override, and
// leaves behind a minimal local/active row whose name is the id itself and
// whose local_path is empty. Both store variants share the same code path;
// exercise each so a variant-specific rewrite cannot silently change the
// minting shape.
func TestScratchPathUnknownIDMintsBackingRow(t *testing.T) {
	ctx := context.Background()

	dir := t.TempDir()
	sqlStore, err := NewStore(filepath.Join(dir, "phantom.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { sqlStore.Close() })
	memStore, err := NewMemoryStore(nil)
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}
	t.Cleanup(func() { memStore.Close() })

	for name, store := range map[string]*Store{"sqlite": sqlStore, "memory": memStore} {
		t.Run(name, func(t *testing.T) {
			const phantomID = "proj-phantom-b-l4"
			override := filepath.Join(dir, "phantom-scratch")

			// Precondition: nothing exists under this id yet.
			if _, err := store.GetProject(ctx, phantomID); err == nil {
				t.Fatalf("GetProject(%q) found a row before any set", phantomID)
			}

			// Today's contract: the set succeeds and mints a row.
			if err := store.SetScratchPath(ctx, phantomID, override); err != nil {
				t.Fatalf("SetScratchPath(unknown id) = %v; the upsert contract mints a backing row (B-L4 pin — if this now fails, create-or-fail was adopted deliberately)", err)
			}

			got, err := store.GetScratchPath(ctx, phantomID)
			if err != nil {
				t.Fatalf("GetScratchPath after minting set: %v", err)
			}
			if got != override {
				t.Errorf("scratch override = %q, want %q", got, override)
			}

			p, err := store.GetProject(ctx, phantomID)
			if err != nil {
				t.Fatalf("GetProject after minting set: %v", err)
			}
			if p.ID != phantomID {
				t.Errorf("minted row id = %q, want %q", p.ID, phantomID)
			}
			if p.Name != phantomID {
				t.Errorf("minted row name = %q, want the id %q", p.Name, phantomID)
			}
			if p.Mode != ModeLocal {
				t.Errorf("minted row mode = %q, want %q", p.Mode, ModeLocal)
			}
			if p.LocalPath != "" {
				t.Errorf("minted row local_path = %q, want empty (minimal backing row)", p.LocalPath)
			}

			// Clearing through the same upsert keeps the row, drops the value.
			if err := store.SetScratchPath(ctx, phantomID, ""); err != nil {
				t.Fatalf("SetScratchPath(clear on minted row): %v", err)
			}
			if got, _ := store.GetScratchPath(ctx, phantomID); got != "" {
				t.Errorf("scratch override after clear = %q, want empty", got)
			}
		})
	}
}
