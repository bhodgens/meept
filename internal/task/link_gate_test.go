package task

// Branch 05 test gate (00T-lineage-tests.md): legacy session_tasks link
// migration (contract C-E3, F6c).
//
// RED intent: (*Store).MigrateSessionLinks does not exist yet (leaf 03 adds
// the conversation-id -> canonical-session-id rewrite in store.go /
// migrations.go). Fails RED on compile until leaf 03 lands; the assertions
// pin rewrite, unresolved retention, dedupe, and idempotency.
//
// Gate-pinned signature (C-E3 leaves the method name open; this is the
// contract the gate fixes):
//
//	func (s *Store) MigrateSessionLinks(ctx context.Context,
//	    resolve func(legacyKey string) (canonicalSessionID string, ok bool)) (int, error)

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func sfLinkStore(t *testing.T) *Store {
	t.Helper()
	s, err := NewStore(filepath.Join(t.TempDir(), "tasks.db"), nil)
	if err != nil {
		t.Fatalf("sfLink: NewStore: %v", err)
	}
	t.Cleanup(func() {
		if cerr := s.Close(); cerr != nil {
			t.Errorf("sfLink: Close: %v", cerr)
		}
	})
	return s
}

func sfLinkSeedTask(t *testing.T, s *Store, id string) {
	t.Helper()
	now := time.Now().UTC()
	if err := s.Create(&Task{
		ID: id, Name: "task-" + id, State: StatePending, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("sfLink: create task %s: %v", id, err)
	}
}

func sfLinkHasTask(t *testing.T, tasks []*Task, id string) bool {
	t.Helper()
	for _, tk := range tasks {
		if tk != nil && tk.ID == id {
			return true
		}
	}
	return false
}

// TestGateLinkMigration pins: legacy conversation-id-keyed session_tasks rows
// rewrite to the canonical session id, unresolved rows are kept verbatim, and
// a second run is a no-op.
func TestGateLinkMigration(t *testing.T) {
	ctx := context.Background()
	s := sfLinkStore(t)

	sfLinkSeedTask(t, s, "task-a")
	sfLinkSeedTask(t, s, "task-b")
	if err := s.LinkSession("task-a", "conv-legacy-1"); err != nil {
		t.Fatalf("LinkSession(task-a): %v", err)
	}
	if err := s.LinkSession("task-b", "conv-legacy-2"); err != nil {
		t.Fatalf("LinkSession(task-b): %v", err)
	}

	resolve := func(legacy string) (string, bool) {
		switch legacy {
		case "conv-legacy-1":
			return "session-canon-1", true
		case "conv-legacy-2":
			return "session-canon-2", true
		default:
			return "", false
		}
	}

	n, err := s.MigrateSessionLinks(ctx, resolve)
	if err != nil {
		t.Fatalf("MigrateSessionLinks: %v", err)
	}
	if n < 2 {
		t.Errorf("MigrateSessionLinks migrated %d rows, want >= 2 (two legacy rows rewritten)", n)
	}

	canon, err := s.GetTasksForSession("session-canon-1")
	if err != nil {
		t.Fatalf("GetTasksForSession(session-canon-1): %v", err)
	}
	if !sfLinkHasTask(t, canon, "task-a") {
		t.Errorf("RED: task-a not reachable under canonical session-canon-1: %+v", canon)
	}
	old, err := s.GetTasksForSession("conv-legacy-1")
	if err != nil {
		t.Fatalf("GetTasksForSession(conv-legacy-1): %v", err)
	}
	if len(old) != 0 {
		t.Errorf("legacy key conv-legacy-1 still links %d tasks, want 0", len(old))
	}

	linksB, err := s.GetLinkedSessions("task-b")
	if err != nil {
		t.Fatalf("GetLinkedSessions(task-b): %v", err)
	}
	if len(linksB) != 1 || linksB[0] != "session-canon-2" {
		t.Errorf("task-b links = %v, want [session-canon-2]", linksB)
	}

	// Unresolved id is never dropped or rewritten.
	sfLinkSeedTask(t, s, "task-c")
	if err := s.LinkSession("task-c", "conv-legacy-3"); err != nil {
		t.Fatalf("LinkSession(task-c): %v", err)
	}
	linksC, err := s.GetLinkedSessions("task-c")
	if err != nil {
		t.Fatalf("GetLinkedSessions(task-c): %v", err)
	}
	if len(linksC) != 1 || linksC[0] != "conv-legacy-3" {
		t.Errorf("unresolved task-c links = %v, want [conv-legacy-3] kept as given", linksC)
	}

	// Idempotent re-run.
	n2, err := s.MigrateSessionLinks(ctx, resolve)
	if err != nil {
		t.Fatalf("MigrateSessionLinks second run: %v", err)
	}
	if n2 != 0 {
		t.Errorf("MigrateSessionLinks second run migrated %d rows, want 0 (idempotent)", n2)
	}
}

// TestGateLinkDedupe pins the duplicate case: when the canonical (session_id,
// task_id) row already exists beside the legacy conv-keyed row, migration
// merges them into ONE canonical row without violating the composite PK.
func TestGateLinkDedupe(t *testing.T) {
	ctx := context.Background()
	s := sfLinkStore(t)

	sfLinkSeedTask(t, s, "task-dup")
	if err := s.LinkSession("task-dup", "conv-dup"); err != nil {
		t.Fatalf("LinkSession(conv-dup): %v", err)
	}
	if err := s.LinkSession("task-dup", "session-dup-canon"); err != nil {
		t.Fatalf("LinkSession(session-dup-canon): %v", err)
	}

	resolve := func(legacy string) (string, bool) {
		if legacy == "conv-dup" {
			return "session-dup-canon", true
		}
		return "", false
	}
	n, err := s.MigrateSessionLinks(ctx, resolve)
	if err != nil {
		t.Fatalf("MigrateSessionLinks: %v", err)
	}
	if n < 1 {
		t.Errorf("MigrateSessionLinks migrated %d rows, want >= 1 for the duplicate pair", n)
	}

	links, err := s.GetLinkedSessions("task-dup")
	if err != nil {
		t.Fatalf("GetLinkedSessions: %v", err)
	}
	if len(links) != 1 || links[0] != "session-dup-canon" {
		t.Errorf("deduped links = %v, want exactly [session-dup-canon]", links)
	}

	// Re-run is a no-op.
	n2, err := s.MigrateSessionLinks(ctx, resolve)
	if err != nil {
		t.Fatalf("MigrateSessionLinks second run: %v", err)
	}
	if n2 != 0 {
		t.Errorf("second run migrated %d rows, want 0", n2)
	}
}
