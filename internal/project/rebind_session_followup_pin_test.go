package project

// Pin for delta-audit finding M-1 (2026-12-28 scope A), verified at f0ffb751a:
// project rebind (and directory rename) treated the session-path follow-up as
// best-effort — a failed UpdateSessionsProjectPath was only logged while the
// caller still saw a successful rebind, leaving the project row at the new
// path and its idle sessions at the old one (the half-bound state).
//
// The pins require: (1) the failure is RETURNED, (2) the project row is rolled
// back so no half-bound state survives, and (3) a healthy updater still wins
// (positive control — the assertion pair cannot pass on a rebind that always
// fails).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// recordingPathUpdater is the SessionPathUpdater double: it records calls and
// answers with its configured error.
type recordingPathUpdater struct {
	calls    int
	lastOld  string
	lastNew  string
	failWith error
}

func (u *recordingPathUpdater) UpdateSessionsProjectPath(_ context.Context, oldPath, newPath string) error {
	u.calls++
	u.lastOld = oldPath
	u.lastNew = newPath
	return u.failWith
}

func TestRebindSessionFollowUpFailurePropagates(t *testing.T) {
	pm, store := newTestManager(t)
	ctx := context.Background()

	dirA := filepath.Join(t.TempDir(), "rebind-dir-a")
	dirB := filepath.Join(t.TempDir(), "rebind-dir-b")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	p, err := pm.RegisterLocal(ctx, "rebind-followup", "rebind-followup", dirA)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}

	upd := &recordingPathUpdater{failWith: errors.New("sessions db is locked")}
	pm.SetSessionStore(upd)

	if _, err := pm.Rebind(ctx, p.ID, dirB); err == nil {
		t.Fatalf("Rebind with a failing session updater = nil error, want the failure propagated (RPC would answer 'rebound' over half-bound sessions)")
	}
	if upd.calls != 1 {
		t.Fatalf("session updater calls = %d, want 1", upd.calls)
	}
	if upd.lastOld != dirA || upd.lastNew != dirB {
		t.Errorf("updater saw (%q -> %q), want (%q -> %q)", upd.lastOld, upd.lastNew, dirA, dirB)
	}
	stored, err := store.GetProject(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if stored.LocalPath != dirA {
		t.Errorf("project row after failed rebind = %q, want the rolled-back %q (half-bound state!)", stored.LocalPath, dirA)
	}

	// Positive control: a healthy updater still rebinds and moves the row.
	upd.failWith = nil
	got, err := pm.Rebind(ctx, p.ID, dirB)
	if err != nil {
		t.Fatalf("Rebind with healthy updater: %v", err)
	}
	if got.LocalPath != dirB {
		t.Errorf("successful rebind LocalPath = %q, want %q", got.LocalPath, dirB)
	}
	if stored, err = store.GetProject(ctx, p.ID); err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if stored.LocalPath != dirB {
		t.Errorf("project row after successful rebind = %q, want %q", stored.LocalPath, dirB)
	}
}

func TestRenameSessionFollowUpFailureRollsBack(t *testing.T) {
	pm, store := newTestManager(t)
	ctx := context.Background()

	oldPath := filepath.Join(pm.cfg.BaseDir, "rename-orig")
	if err := os.MkdirAll(oldPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	p, err := pm.RegisterLocal(ctx, "rename-orig", "rename-orig", oldPath)
	if err != nil {
		t.Fatalf("RegisterLocal: %v", err)
	}

	upd := &recordingPathUpdater{failWith: errors.New("sessions db is locked")}
	pm.SetSessionStore(upd)

	if _, err := pm.Rename(ctx, p.ID, "rename-new"); err == nil {
		t.Fatalf("Rename with a failing session updater = nil error, want the failure propagated")
	}
	if upd.calls != 1 {
		t.Fatalf("session updater calls = %d, want 1", upd.calls)
	}
	if _, statErr := os.Stat(oldPath); statErr != nil {
		t.Errorf("original directory missing after rolled-back rename: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(pm.cfg.BaseDir, "rename-new")); !os.IsNotExist(statErr) {
		t.Errorf("renamed directory still present after rollback (stat err = %v)", statErr)
	}
	stored, err := store.GetProject(ctx, p.ID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if stored.LocalPath != oldPath || stored.Name != p.Name {
		t.Errorf("project row after failed rename = (%q, %q), want (%q, %q)", stored.LocalPath, stored.Name, oldPath, p.Name)
	}

	// Positive control: a healthy updater still renames.
	upd.failWith = nil
	got, err := pm.Rename(ctx, p.ID, "rename-new")
	if err != nil {
		t.Fatalf("Rename with healthy updater: %v", err)
	}
	if got.LocalPath != filepath.Join(pm.cfg.BaseDir, "rename-new") {
		t.Errorf("successful rename LocalPath = %q, want the new path", got.LocalPath)
	}
	if _, statErr := os.Stat(filepath.Join(pm.cfg.BaseDir, "rename-new")); statErr != nil {
		t.Errorf("renamed directory missing after successful rename: %v", statErr)
	}
}
