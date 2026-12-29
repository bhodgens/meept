package project

// Pin for delta-audit finding M-6 (2026-12-28 scope A), verified at f0ffb751a:
// the open-time git-identity backfill merged projects whose normalized git_url
// collided and DELETED the duplicate rows, repointing project_worktrees only.
// Sessions bound to the deleted project id kept a dangling project_id forever.
//
// The fix records each merge as a durable alias in projects.db and replays it
// onto the session store at boot through ProjectRefRebinder. The pins require:
// (1) the merge is recorded, (2) the replay repoints and then clears the alias,
// (3) a failed replay KEEPS the alias for retry, and (4) a store without the
// capability keeps it too (never silently dropped).

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// fakeMergeRebinder records RebindProjectRef calls and answers with a canned
// error / row count. It also satisfies SessionPathUpdater so SetSessionStore
// accepts it (the manager's field is the narrower path-updater interface).
type fakeMergeRebinder struct {
	calls    []ProjectMergeAlias
	rows     int
	failWith error
}

func (f *fakeMergeRebinder) UpdateSessionsProjectPath(_ context.Context, _, _ string) error {
	return nil
}

func (f *fakeMergeRebinder) RebindProjectRef(_ context.Context, oldProjectID, newProjectID string) (int, error) {
	f.calls = append(f.calls, ProjectMergeAlias{DupID: oldProjectID, KeeperID: newProjectID})
	if f.failWith != nil {
		return 0, f.failWith
	}
	return f.rows, nil
}

// mergeAliasFixture builds a LEGACY projects.db with two rows whose git URLs
// normalize to the same identity (raw inserts: the normalized unique index does
// not exist yet, which is exactly the pre-backfill state), then reopens it
// through NewStore so the boot git-identity backfill runs and merges the newer
// row into the older one.
func mergeAliasFixture(t *testing.T) *Store {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "projects.db")

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := raw.Exec(`
		CREATE TABLE projects (
			id         TEXT PRIMARY KEY,
			name       TEXT NOT NULL,
			mode       TEXT NOT NULL,
			git_url    TEXT DEFAULT '',
			branch     TEXT DEFAULT '',
			local_path TEXT NOT NULL,
			status     TEXT NOT NULL DEFAULT 'active',
			last_sync  TEXT DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE project_worktrees (
			id         TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			session_id TEXT DEFAULT '',
			plan_id    TEXT DEFAULT '',
			path       TEXT NOT NULL,
			branch     TEXT NOT NULL,
			status     TEXT NOT NULL DEFAULT 'active',
			created_at TEXT NOT NULL
		);`); err != nil {
		raw.Close()
		t.Fatalf("create legacy schema: %v", err)
	}
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	insert := func(id, url, localPath string, created time.Time) {
		t.Helper()
		ts := formatTime(created)
		if _, err := raw.Exec(
			`INSERT INTO projects (id, name, mode, git_url, branch, local_path, status, last_sync, created_at, updated_at)
			 VALUES (?, ?, 'git', ?, 'main', ?, 'active', '', ?, ?)`,
			id, id, url, localPath, ts, ts); err != nil {
			raw.Close()
			t.Fatalf("insert %s: %v", id, err)
		}
	}
	insert("merge-keeper", "https://GitHub.com/Org/Repo.git", "/tmp/merge-keeper", base)
	insert("merge-dup", "https://github.com/Org/Repo", "/tmp/merge-dup", base.Add(time.Hour))
	raw.Close()

	reopened, err := NewStore(dbPath, nil)
	if err != nil {
		t.Fatalf("NewStore (legacy): %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	return reopened
}

func TestGitIdentityMergeRecordsAlias(t *testing.T) {
	ctx := context.Background()
	store := mergeAliasFixture(t)

	aliases, err := store.ListProjectMergeAliases(ctx)
	if err != nil {
		t.Fatalf("ListProjectMergeAliases: %v", err)
	}
	if len(aliases) != 1 {
		t.Fatalf("merged aliases = %+v, want exactly one merge (dup -> keeper)", aliases)
	}
	if aliases[0].DupID != "merge-dup" || aliases[0].KeeperID != "merge-keeper" {
		t.Errorf("alias = %+v, want {DupID: merge-dup, KeeperID: merge-keeper}", aliases[0])
	}
}

func TestRepointMergedProjectSessionsReplaysAndClears(t *testing.T) {
	ctx := context.Background()
	store := mergeAliasFixture(t)

	rebinder := &fakeMergeRebinder{rows: 2}
	pm := NewProjectManager(store, nil, config.ProjectsConfig{}, nil)
	pm.SetSessionStore(rebinder)

	n, err := pm.RepointMergedProjectSessions(ctx)
	if err != nil {
		t.Fatalf("RepointMergedProjectSessions: %v", err)
	}
	if n != 2 {
		t.Errorf("repointed rows = %d, want 2", n)
	}
	if len(rebinder.calls) != 1 || rebinder.calls[0].DupID != "merge-dup" || rebinder.calls[0].KeeperID != "merge-keeper" {
		t.Errorf("repoint calls = %+v, want one {merge-dup -> merge-keeper}", rebinder.calls)
	}
	aliases, err := store.ListProjectMergeAliases(ctx)
	if err != nil {
		t.Fatalf("ListProjectMergeAliases: %v", err)
	}
	if len(aliases) != 0 {
		t.Errorf("aliases after a successful replay = %+v, want none (alias must be cleared)", aliases)
	}

	// Idempotent: nothing left to replay.
	if n, err = pm.RepointMergedProjectSessions(ctx); err != nil || n != 0 {
		t.Errorf("second RepointMergedProjectSessions = (%d, %v), want (0, nil)", n, err)
	}
	if len(rebinder.calls) != 1 {
		t.Errorf("second pass made %d extra repoint calls, want 0", len(rebinder.calls)-1)
	}
}

func TestRepointMergedProjectSessionsKeepsAliasOnFailure(t *testing.T) {
	ctx := context.Background()
	store := mergeAliasFixture(t)

	rebinder := &fakeMergeRebinder{failWith: errors.New("session db locked")}
	pm := NewProjectManager(store, nil, config.ProjectsConfig{}, nil)
	pm.SetSessionStore(rebinder)

	if _, err := pm.RepointMergedProjectSessions(ctx); err != nil {
		t.Fatalf("RepointMergedProjectSessions: %v", err)
	}
	aliases, err := store.ListProjectMergeAliases(ctx)
	if err != nil {
		t.Fatalf("ListProjectMergeAliases: %v", err)
	}
	if len(aliases) != 1 {
		t.Errorf("aliases after a FAILED replay = %+v, want the alias kept for the next boot", aliases)
	}

	// A store without the capability must keep the alias too, never drop it.
	pm2 := NewProjectManager(store, nil, config.ProjectsConfig{}, nil)
	pm2.SetSessionStore(pathOnlyUpdater{})
	if _, err := pm2.RepointMergedProjectSessions(ctx); err != nil {
		t.Fatalf("RepointMergedProjectSessions (no capability): %v", err)
	}
	if aliases, err = store.ListProjectMergeAliases(ctx); err != nil {
		t.Fatalf("ListProjectMergeAliases: %v", err)
	}
	if len(aliases) != 1 {
		t.Errorf("aliases after a no-capability replay = %+v, want the alias kept", aliases)
	}
}

// pathOnlyUpdater satisfies SessionPathUpdater but NOT ProjectRefRebinder — the
// shape of a store that can follow path updates but cannot repoint project ids.
type pathOnlyUpdater struct{}

func (pathOnlyUpdater) UpdateSessionsProjectPath(_ context.Context, _, _ string) error { return nil }
