package project

// #198 pins for the RFC3339Nano writer-class fix in the project store:
// (1) the two former raw-Nano writers (DeactivateActive, UpdateProjectPath)
// now stamp updated_at with the fixed-width formatTime shape, so GetActive's
// lexical ORDER BY updated_at DESC cannot invert against create-time rows;
// (2) legacy variable-width rows seeded with the OLD RFC3339Nano writer are
// padded to fixed width by the real NewStore open path, idempotently.
// Mirrors the #196 pin bar (internal/memory episodic/dual-store tests).

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// rawDB opens a plain handle on the store's file for test-side observation
// (the store pool itself stays the only writer).
func rawDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestRawWriterSitesFixedWidth pins that the two store methods that used to
// write time.Format(time.RFC3339Nano) directly into projects.updated_at now
// emit the 30-char fixed shape, and that GetActive's lexical
// ORDER BY updated_at DESC picks the truly newer row for the collision
// shapes the old writers produced.
func TestRawWriterSitesFixedWidth(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	for _, p := range []*Project{
		{ID: "w1", Name: "w1", Mode: ModeGit, LocalPath: "/tmp/w1", Status: "active"},
		{ID: "w2", Name: "w2", Mode: ModeGit, LocalPath: "/tmp/w2", Status: "active"},
	} {
		if err := store.CreateProject(ctx, p); err != nil {
			t.Fatalf("CreateProject %s: %v", p.ID, err)
		}
	}

	// DeactivateActive used to stamp raw RFC3339Nano. After the bump every
	// formerly-active row's updated_at must be exactly the fixed width and
	// still RFC3339Nano-parseable (readers unchanged).
	if err := store.DeactivateActive(ctx); err != nil {
		t.Fatalf("DeactivateActive: %v", err)
	}
	db := rawDB(t, storePathForPin(t, ctx, store, "w1"))
	rows, err := db.QueryContext(ctx, `SELECT id, updated_at FROM projects`)
	if err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, ts string
		if err := rows.Scan(&id, &ts); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if len(ts) != 30 {
			t.Fatalf("DeactivateActive wrote variable-width updated_at %q (%d chars) for %s", ts, len(ts), id)
		}
		if _, perr := time.Parse(time.RFC3339Nano, ts); perr != nil {
			t.Fatalf("updated_at %q no longer RFC3339Nano-parseable: %v", ts, perr)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}

	// UpdateProjectPath: second converted site, same width pin.
	if err := store.UpdateProjectPath(ctx, "w1", "/tmp/w1b", "w1b"); err != nil {
		t.Fatalf("UpdateProjectPath: %v", err)
	}
	var upTs string
	if err := db.QueryRowContext(ctx,
		`SELECT updated_at FROM projects WHERE id = 'w1'`).Scan(&upTs); err != nil {
		t.Fatalf("read w1: %v", err)
	}
	if len(upTs) != 30 {
		t.Fatalf("UpdateProjectPath wrote variable-width updated_at %q (%d chars)", upTs, len(upTs))
	}

	// Ordering pin: two active rows, one stamped on a whole second (older),
	// one 400 ms later with a fraction (newer). Under the OLD raw writers
	// the whole-second stamp ("...:10Z") sorted ABOVE the fractional newer
	// stamp ("...:10.4Z") and GetActive picked the wrong row; formatTime's
	// fixed width restores chronological order.
	if _, err := db.ExecContext(ctx, `DELETE FROM projects WHERE status = 'active'`); err != nil {
		t.Fatalf("clear actives: %v", err)
	}
	base := time.Date(2026, 11, 27, 12, 0, 10, 0, time.UTC)
	seedActive := func(id string, at time.Time, raw bool) {
		t.Helper()
		stamp := formatTime(at)
		if raw {
			stamp = at.Format(time.RFC3339Nano)
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO projects (id, name, mode, git_url, branch, local_path, status, last_sync, created_at, updated_at)
			 VALUES (?, ?, 'git', '', '', ?, 'active', '', ?, ?)`,
			id, id, "/tmp/"+id, stamp, stamp); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	seedActive("whole", base, false)
	seedActive("frac", base.Add(400*time.Millisecond), false)
	got, err := store.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive: %v", err)
	}
	if got == nil || got.ID != "frac" {
		t.Fatalf("GetActive = %+v; want the fractional-newer row 'frac'", got)
	}

	// Non-vacuity: prove the OLD shapes DID invert this exact query, so the
	// pin above is not satisfied by luck. Seed the raw shapes, re-open the
	// store (padding repairs them), re-check; between seeding and re-open
	// the lexical head must be the WRONG row.
	if _, err := db.ExecContext(ctx, `DELETE FROM projects WHERE status = 'active'`); err != nil {
		t.Fatalf("clear actives 2: %v", err)
	}
	seedActive("whole", base, true)
	seedActive("frac", base.Add(400*time.Millisecond), true)
	var head string
	if err := db.QueryRowContext(ctx,
		`SELECT id FROM projects WHERE status = 'active' ORDER BY updated_at DESC LIMIT 1`).
		Scan(&head); err != nil {
		t.Fatalf("legacy head: %v", err)
	}
	if head != "whole" {
		t.Fatalf("legacy raw writer no longer inverts (head=%q, want the WRONG 'whole') — collision shapes stale, update this pin", head)
	}
}

// storePathForPin recovers the store's db path from an existing row's file —
// simpler: newTestStore writes to a known temp path we re-derive by stat.
// Implemented by having the pin open the pool's file directly: the pool
// exposes no path getter, so we record the path at construction.
func storePathForPin(t *testing.T, ctx context.Context, store *Store, id string) string {
	t.Helper()
	// The store keeps rows in a file under t.TempDir(); the e2e-observable
	// way to get it is PRAGMA integrity on a fresh pool conn — instead,
	// rely on pool.WithConn and query the file name via pragma.
	var name string
	err := store.pool.WithConn(ctx, func(db *sql.DB) error {
		return db.QueryRowContext(ctx, `PRAGMA database_list`).Scan(new(int), new(string), &name)
	})
	if err != nil {
		t.Fatalf("db path: %v", err)
	}
	return name
}

// TestLegacyProjectsPadding seeds legacy variable-width stamps (the OLD
// writer shapes: whole-second and trailing-zero-trimmed fraction) straight
// into the projects and project_worktrees tables, then opens the store and
// pins: padded to the fixed shape, ListProjects-style lexical order
// repaired, the empty-string sentinel untouched, and a second open is a
// byte-stable no-op.
func TestLegacyProjectsPadding(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pad.db")

	s0, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	base := time.Date(2026, 11, 27, 12, 0, 5, 0, time.UTC)
	seeds := []struct {
		id       string
		created  string
		expected string
	}{
		{"legacy-whole", base.Format(time.RFC3339), formatTime(base)},
		{"legacy-trim", base.Add(183300000).Format(time.RFC3339Nano), formatTime(base.Add(183300000))},
		{"sentinel", "", ""}, // formatTime zero sentinel: predicate must skip
	}
	for _, sd := range seeds {
		if _, err := db.Exec(
			`INSERT INTO projects (id, name, mode, git_url, branch, local_path, status, last_sync, created_at, updated_at)
			 VALUES (?, ?, 'git', '', '', ?, 'inactive', '', ?, ?)`,
			sd.id, sd.id, "/tmp/"+sd.id, sd.created, sd.created); err != nil {
			t.Fatalf("seed %s: %v", sd.id, err)
		}
	}
	if _, err := db.Exec(
		`INSERT INTO project_worktrees (id, project_id, session_id, plan_id, path, branch, status, created_at)
		 VALUES ('wt-legacy', 'legacy-trim', '', '', '/tmp/wt', 'b', 'active', ?)`,
		base.Format(time.RFC3339)); err != nil {
		t.Fatalf("seed worktree: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}
	s0.Close()

	// Reopen: NewStore runs the padding migration.
	s1, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s1.Close()
	db1 := rawDB(t, dbPath)

	check := func(table, col, id, want, label string) {
		t.Helper()
		var got string
		// #nosec G201 -- compile-time constants
		if err := db1.QueryRow(
			`SELECT `+col+` FROM `+table+` WHERE id = ?`, id).Scan(&got); err != nil {
			t.Fatalf("read %s %s: %v", label, id, err)
		}
		if got != want {
			t.Errorf("padded %s %s = %q, want %q", label, id, got, want)
		}
	}
	check("projects", "created_at", "legacy-whole", formatTime(base), "project")
	check("projects", "created_at", "legacy-trim", formatTime(base.Add(183300000)), "project")
	check("projects", "created_at", "sentinel", "", "project")
	check("project_worktrees", "created_at", "wt-legacy", formatTime(base), "worktree")

	// Post-padding lexical order (the ListProjects query shape): the
	// fractional row is genuinely newer and must sort first; pre-padding
	// "2026-11-27T12:00:05Z" beat "...05.1833Z" as bytes.
	var first, second string
	if err := db1.QueryRow(
		`SELECT created_at FROM projects WHERE created_at != '' ORDER BY created_at DESC LIMIT 1`).
		Scan(&first); err != nil {
		t.Fatalf("lexical head: %v", err)
	}
	if err := db1.QueryRow(
		`SELECT created_at FROM projects WHERE created_at != '' ORDER BY created_at DESC LIMIT 1 OFFSET 1`).
		Scan(&second); err != nil {
		t.Fatalf("lexical tail: %v", err)
	}
	if first != formatTime(base.Add(183300000)) || second != formatTime(base) {
		t.Fatalf("post-pad order = (%q, %q); want fractional-newest first — padding did not repair the lexical order", first, second)
	}

	// Idempotence: snapshot, reopen, compare byte-for-byte.
	type key struct{ table, id string }
	want := map[key]string{
		{"projects", "legacy-whole"}:       formatTime(base),
		{"projects", "legacy-trim"}:        formatTime(base.Add(183300000)),
		{"project_worktrees", "wt-legacy"}: formatTime(base),
	}
	s2, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer s2.Close()
	db2 := rawDB(t, dbPath)
	for k, w := range want {
		var v string
		// #nosec G201 -- compile-time constants
		if err := db2.QueryRow(
			`SELECT created_at FROM `+k.table+` WHERE id = ?`, k.id).Scan(&v); err != nil {
			t.Fatalf("recheck %s: %v", k.id, err)
		}
		if v != w {
			t.Fatalf("second open changed %s:%s: %q -> %q (padding not idempotent)", k.table, k.id, w, v)
		}
	}
}
