package archive_test

// Behaviour of the capabilities forwarded on ArchivedStore (C-01 / C-02):
// the caller-id-preserving create and the hot-only project-ref clear. The
// class-level pin lives in capability_pin_test.go; these are the semantic
// guarantees the forwards make on top of it.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

// TestFacadeCreateSessionKeepsCallerID is the C-02 regression: the employee
// chat seam hands session.CreateSession a caller-chosen id. With the facade in
// place that id must survive the create, exactly as it does on the hot store.
func TestFacadeCreateSessionKeepsCallerID(t *testing.T) {
	f := sfAgingNewFixture(t)
	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	const wantID = "employee-chat-2026"
	sess, err := session.CreateSession(context.Background(), fs, session.CreateParams{
		ID:                   wantID,
		Name:                 "employee demo",
		Origin:               session.OriginEmployee,
		CreateConversationID: false,
	})
	if err != nil {
		t.Fatalf("session.CreateSession through facade: %v", err)
	}
	if sess == nil || sess.ID != wantID {
		t.Fatalf("created session id = %v, want %q (the fallback Create(name) mints a random id)", sess, wantID)
	}
	if sess.Origin != session.OriginEmployee {
		t.Errorf("origin = %q, want %q", sess.Origin, session.OriginEmployee)
	}
	if got := fs.Get(wantID); got == nil {
		t.Fatalf("facade.Get(%q) = nil after create: the row did not land in the hot store", wantID)
	}
	// A second create on the same id must fail (PK) rather than silently
	// replacing the row - the hot store's own contract.
	if _, err := session.CreateSession(context.Background(), fs, session.CreateParams{ID: wantID}); err == nil {
		t.Error("second CreateSession with the same id returned nil error, want a primary-key failure")
	}
}

// TestFacadeCreateSessionRefusesArchivedID pins the archive guard: a create
// naming an archive-resident session must be refused, never turned into a
// second hot row that would shadow the archived copy on every read.
func TestFacadeCreateSessionRefusesArchivedID(t *testing.T) {
	f := sfAgingNewFixture(t)
	old := time.Now().UTC().Add(-200 * sfAgingDay)
	archivedID := f.seed("facade-create-archived", true, old, "archived content")
	if rep := f.rollAll(); !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: true})

	_, err := session.CreateSession(context.Background(), fs, session.CreateParams{ID: archivedID, Name: "shadow"})
	if err == nil {
		t.Fatal("CreateSession with an archive-resident id succeeded, want ErrArchivedReadOnly")
	}
	if !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("CreateSession error = %v, want ErrArchivedReadOnly", err)
	}
	if f.Hot.Get(archivedID) != nil {
		t.Error("CreateSession minted a hot row with the archived session id: the archive copy is now shadowed")
	}
	// The archived metadata must still resolve through the facade.
	if got := fs.Get(archivedID); got == nil || got.Name != "facade-create-archived" {
		t.Errorf("facade.Get(%s) = %+v, want the archived session", archivedID, got)
	}
}

// TestFacadeClearProjectRefClearsHotRefs is the C-01 regression: project
// unregister must clear the dangling refs on every session the daemon can
// still write to. Archive files are immutable snapshots and keep theirs.
func TestFacadeClearProjectRefClearsHotRefs(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	archivedID := f.seed("facade-clear-archived", true, old, "archived content")
	hotID := f.seed("facade-clear-hot", false, now, "hot content")
	for _, id := range []string{archivedID, hotID} {
		if err := f.Hot.SetProject(id, "proj-dead", "/tmp/dead"); err != nil {
			t.Fatalf("SetProject(%s): %v", id, err)
		}
	}
	// SetProject bumps last_activity; re-stamp so the old session is still
	// rollover-eligible and the new one is not.
	sfAgingSetTimestamps(t, f.Hot, archivedID, old)
	sfAgingSetTimestamps(t, f.Hot, hotID, now)
	if rep := f.rollAll(); !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	n, err := fs.ClearProjectRef(context.Background(), "proj-dead")
	if err != nil {
		t.Fatalf("facade.ClearProjectRef: %v", err)
	}
	if n != 1 {
		t.Errorf("ClearProjectRef cleared %d rows, want 1 (the hot session)", n)
	}
	if got := fs.Get(hotID); got == nil || got.ProjectID != "" || got.ProjectPath != "" {
		t.Errorf("hot session after ClearProjectRef = %+v, want empty project ref", got)
	}
	// Zero matching rows is (0, nil), never an error.
	if n, err := fs.ClearProjectRef(context.Background(), "proj-dead"); err != nil || n != 0 {
		t.Errorf("second ClearProjectRef = (%d, %v), want (0, nil)", n, err)
	}
}

// TestFacadeUpdateSessionGitContextRefusesArchived pins that the git-context
// backfill forward keeps the facade's write guard: an archived session is
// never rewritten in place.
func TestFacadeUpdateSessionGitContextRefusesArchived(t *testing.T) {
	f := sfAgingNewFixture(t)
	old := time.Now().UTC().Add(-200 * sfAgingDay)
	archivedID := f.seed("facade-gitctx-archived", true, old, "archived content")
	if rep := f.rollAll(); !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: true})

	dc := &session.DetectionContext{CWD: "/repo", GitRepoRoot: "/repo", GitBranch: "main"}
	if err := fs.UpdateSessionGitContext(context.Background(), archivedID, dc); err == nil {
		t.Fatal("UpdateSessionGitContext on an archived session succeeded, want ErrArchivedReadOnly")
	} else if !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("UpdateSessionGitContext error = %v, want ErrArchivedReadOnly", err)
	}

	// A hot session is rewritten without bumping last_activity.
	hotID := f.seed("facade-gitctx-hot", false, time.Now().UTC())
	before := f.Hot.Get(hotID)
	if err := fs.UpdateSessionGitContext(context.Background(), hotID, dc); err != nil {
		t.Fatalf("UpdateSessionGitContext(hot): %v", err)
	}
	after := f.Hot.Get(hotID)
	if after == nil || after.DetectionContext == nil || after.DetectionContext.GitBranch != "main" {
		t.Fatalf("hot detection context = %+v, want GitBranch main", after)
	}
	if before != nil && !after.LastActivity.Equal(before.LastActivity) {
		t.Errorf("last_activity moved %v -> %v: a backfill is not activity", before.LastActivity, after.LastActivity)
	}
}
