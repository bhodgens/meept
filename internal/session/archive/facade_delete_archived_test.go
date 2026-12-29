package archive_test

// Pins L-5: hard delete must work on archived and un-archived sessions alike
// (docs/workflows/session.md "Archive"). The facade used to return a bare
// false for archive-resident ids, so the HTTP/RPC delete surface answered
// "not found" for a session the client can still see.

import (
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session/archive"
)

func TestGateAgingFacadeDeletesArchivedSession(t *testing.T) {
	f := sfAgingNewFixture(t)
	now := time.Now().UTC()
	old := now.Add(-200 * sfAgingDay)

	archivedID := f.seed("facade-delete-old", true, old, "delete me")
	hotID := f.seed("facade-delete-hot", false, now, "hot delete")

	rep := f.rollAll()
	if !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("setup Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}
	var path string
	for key := range rep.Archives {
		path = f.archiveFile(key)
	}
	if led := sfAgingLedger(t, f.Hot.DB(), archivedID); !led.Found || led.State != "done" {
		t.Fatalf("setup ledger for %s = %+v, want state done", archivedID, led)
	}

	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	if !fs.Delete(archivedID) {
		t.Fatalf("facade.Delete(archived %s) = false, want true: hard delete must work on archived sessions (L-5)", archivedID)
	}
	if got := fs.Get(archivedID); got != nil {
		t.Errorf("facade.Get(%s) after delete = %+v, want nil", archivedID, got)
	}
	if got := f.Hot.Get(archivedID); got != nil {
		t.Errorf("hot store still holds %s after delete", archivedID)
	}
	adb := sfAgingOpenRO(t, path)
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM sessions WHERE id = ?", archivedID); n != 0 {
		t.Errorf("archive session row survived delete: %d", n)
	}
	if n := sfAgingCount(t, adb, "SELECT COUNT(*) FROM session_messages WHERE session_id = ?", archivedID); n != 0 {
		t.Errorf("archive message rows survived delete: %d", n)
	}
	if led := sfAgingLedger(t, f.Hot.DB(), archivedID); led.Found {
		t.Errorf("archive ledger row survived delete: %+v", led)
	}

	// The hot path is unchanged: a hot session still deletes through the
	// facade, and an unknown id still reports false.
	if !fs.Delete(hotID) {
		t.Errorf("facade.Delete(hot %s) = false, want true", hotID)
	}
	if fs.Delete("sess-does-not-exist") {
		t.Error("facade.Delete(unknown) = true, want false")
	}
}
