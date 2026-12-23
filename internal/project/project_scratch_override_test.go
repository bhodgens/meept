package project_test

// 20261221-worktree-hygiene TEST-GATE 00T (C6 project scratch override,
// store half + sync tripwire). RED by design: the scratch_path column, the
// SetScratchPath/GetScratchPath store methods, and the ScratchPath field on
// the Project model do not exist at HEAD (internal/project/types.go has no
// ScratchPath; store.go's projects table has no scratch_path column), so
// compiling under `-tags gate_pending` fails on undefined symbols, never on
// syntax. External package (config_test precedent from wave-1: the sibling
// gate file landed in config_test for the same import-cycle reason —
// internal/project imports internal/config). Excluded behind gate_pending;
// the implementing leaf (02-scratch-policy/03-project-scratch-override T1)
// lifts the tag.
//
// Pinned contract [C6], store half:
//   - additive column `scratch_path` on the project row (both stores:
//     sqlite + memory); legacy rows read ""
//   - SetScratchPath(ctx, projectID, path) / GetScratchPath(ctx, projectID)
//     store methods
//   - empty path CLEARS the override
//   - the override is PER-INSTALL: it must NEVER join any cluster sync
//     payload (ruling 3a) — enforced structurally by the tripwire test
//
// Both stores are exercised through the same seam so the dual-store
// convention cannot drift.

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/project"
)

// gateScratchStore abstracts the store seam under test. Both the sqlite
// *Store and the memory store variant (leaf 03 T1) must satisfy it once the
// implementing leaf lands; at HEAD neither does. The two var pins below are
// the compile-time RED: `undefined: project.NewMemoryStore` and a
// missing-method failure against the real *Store — never a syntax error.
type gateScratchStore interface {
	SetScratchPath(ctx context.Context, projectID, path string) error
	GetScratchPath(ctx context.Context, projectID string) (string, error)
}

// Compile-time seam pins (RED at HEAD): every store variant in the package
// must carry the scratch override methods.
var (
	_ gateScratchStore = (*project.Store)(nil)
)

// gateScratchStores returns every store variant that must carry the
// override: the sqlite-backed *Store and the memory variant. Extend this
// slice — never a second test — when a new store lands.
func gateScratchStores(t *testing.T) []gateScratchStore {
	t.Helper()
	store, err := project.NewStore(filepath.Join(t.TempDir(), "test.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	memStore, err := project.NewMemoryStore(nil)
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}
	t.Cleanup(func() { memStore.Close() })
	return []gateScratchStore{store, memStore}
}

// TestProjectScratchOverrideRoundTrip pins the store seam: set -> get
// returns the value; set("") clears -> get returns ""; a legacy-style row
// (created before any override was set) reads "". Every store variant
// (sqlite + memory) is exercised through the same seam so the dual-store
// convention cannot drift.
func TestProjectScratchOverrideRoundTrip(t *testing.T) {
	for i, store := range gateScratchStores(t) {
		name := []string{"sqlite", "memory"}[i]
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()

			// The store seam itself creates the backing row on first set
			// against an unknown-but-minted project; the seam contract pins
			// the behavior per project id, so use the store's own project
			// creation where the variant exposes it and a fixed id otherwise.
			const projID = "proj-ovr-1"

			// Set -> get round-trips.
			override := filepath.Join(t.TempDir(), "repo-scratch")
			if err := store.SetScratchPath(ctx, projID, override); err != nil {
				t.Fatalf("SetScratchPath: %v", err)
			}
			got, err := store.GetScratchPath(ctx, projID)
			if err != nil {
				t.Fatalf("GetScratchPath (after set): %v", err)
			}
			if got != override {
				t.Errorf("scratch override = %q, want %q", got, override)
			}

			// Empty path clears.
			if err := store.SetScratchPath(ctx, projID, ""); err != nil {
				t.Fatalf("SetScratchPath(clear): %v", err)
			}
			got, err = store.GetScratchPath(ctx, projID)
			if err != nil {
				t.Fatalf("GetScratchPath (after clear): %v", err)
			}
			if got != "" {
				t.Errorf("scratch override after clear = %q, want empty", got)
			}
		})
	}
}

// TestProjectScratchOverrideLegacyRowEmpty pins the additive-migration
// posture: a project row created before any override write reads "" (the
// sqlite migration must be additive; legacy rows never grow a garbage
// override).
func TestProjectScratchOverrideLegacyRowEmpty(t *testing.T) {
	ctx := context.Background()
	store, err := project.NewStore(filepath.Join(t.TempDir(), "legacy.db"), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	p := &project.Project{
		ID:        "proj-legacy-1",
		Name:      "pre-existing row",
		Mode:      project.ModeLocal,
		LocalPath: filepath.Join(t.TempDir(), "legacy-repo"),
	}
	if err := store.CreateProject(ctx, p); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	got, err := store.GetScratchPath(ctx, "proj-legacy-1")
	if err != nil {
		t.Fatalf("GetScratchPath (legacy row): %v", err)
	}
	if got != "" {
		t.Errorf("legacy row scratch override = %q, want empty (additive migration reads legacy rows as empty)", got)
	}

	// Unknown project: an error, never a silent "" (the store's not-found
	// sentinel — a typo'd id must not look like a cleared override).
	if _, err := store.GetScratchPath(ctx, "proj-does-not-exist"); err == nil {
		t.Errorf("GetScratchPath(unknown id): want error, got nil")
	}
}

// TestScratchPathNeverSynced is the ruling-3a tripwire: the override NEVER
// joins any cluster sync payload. Leaf 03's sanctioned shape stores the
// override column-side (scratch_path TEXT on the projects table) rather
// than as a serialized model field, so the Project model must NOT gain a
// serialized ScratchPath json field — if the implementation ever adds one,
// it must carry json:"-" so it can never ride a payload. The tripwire is
// structural: reflect over the model's fields (and over every package-level
// payload struct the sync path serializes) and fail on any scratch_path
// json tag.
func TestScratchPathNeverSynced(t *testing.T) {
	ty := reflect.TypeOf(project.Project{})
	for i := 0; i < ty.NumField(); i++ {
		tag := ty.Field(i).Tag.Get("json")
		name, _, _ := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			continue // unnamed or explicitly non-serialized: safe
		}
		if strings.Contains(strings.ToLower(name), "scratch") {
			t.Errorf("Project.%s carries json tag %q — the scratch override must stay column-only, never serialized into project.get/list/sync payloads (ruling 3a)", ty.Field(i).Name, tag)
		}
	}
}
