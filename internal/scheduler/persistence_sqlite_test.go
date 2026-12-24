package scheduler

// Pin tests for leaf 05-timing-storage/03 (jobs.json -> scheduler_jobs.db on
// the internal/migrate backbone, master A1 R12 / D5). Covering:
//
//   - T1: registry apply at open (user_version=1, db created, no jobs.json,
//     reopen is a no-op, down-level db fails loud with migrate.ErrDownLevel)
//   - T2: whole-unit row round trip across reopen (deep-equal incl. the
//     C-05b UpdatedAt revision), result-lane seq order + cap-256 FIFO
//     preserved through SQLite, Save full-replacement delete-missing
//   - T3: legacy jobs.json backlog seeds the db once, renames aside
//     (jobs.json.migrated-<ts>, never deleted), later opens ignore the old
//     path, malformed rows fail closed leaving the file untouched
//   - T4: Export/Import keep the StoreData interchange shape (legacy file
//     bytes import unchanged)
//   - T5: claims db co-location derived from the NEW FilePath (db path)
//   - the 05/02 discovered-issue pin: Add over an existing row wipes
//     UpdatedAt (creation-normalization kept verbatim through the port)

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/migrate"
)

// openJobsDB opens the scheduler jobs db read-write for test surgery
// (same driver/DSN shape the store uses).
func openJobsDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, jobDBFileName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open jobs db: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// jobDBRow reads the whole-unit JSON stored for one job row.
func jobDBRow(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var value string
	if err := db.QueryRow(`SELECT value FROM jobs WHERE key = ?`, id).Scan(&value); err != nil {
		t.Fatalf("read job row %s: %v", id, err)
	}
	return value
}

// normalizeJob round-trips a JobConfig through the storage codec so
// reflect.DeepEqual compares exactly what the row can carry (time values
// lose their monotonic reading through JSON; that is a codec property, not a
// store defect).
func normalizeJob(t *testing.T, job JobConfig) JobConfig {
	t.Helper()
	enc, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("normalize marshal: %v", err)
	}
	var out JobConfig
	if err := json.Unmarshal(enc, &out); err != nil {
		t.Fatalf("normalize unmarshal: %v", err)
	}
	return out
}

// ---------------------------------------------------------------------------
// T1: schema migration at open
// ---------------------------------------------------------------------------

func TestSchedulerJobsDBSchemaMigration(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if filepath.Base(st.FilePath()) != jobDBFileName {
		t.Fatalf("FilePath = %s, want %s", st.FilePath(), jobDBFileName)
	}
	if _, err := os.Stat(filepath.Join(dir, jobDBFileName)); err != nil {
		t.Fatalf("db not created on first open: %v", err)
	}
	// The legacy jobs.json must NOT be (re)created by the sqlite store.
	if _, err := os.Stat(filepath.Join(dir, defaultFileName)); !os.IsNotExist(err) {
		t.Fatalf("live jobs.json still written at %s", filepath.Join(dir, defaultFileName))
	}

	db := openJobsDB(t, dir)
	var uv int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&uv); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if uv != 1 {
		t.Fatalf("PRAGMA user_version = %d, want 1 (registry applied migration 1)", uv)
	}
	// meta.version is the StoreData INTERCHANGE version, not the schema
	// version — and it must be 1 with exactly one meta row.
	var metaCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM meta`).Scan(&metaCount); err != nil {
		t.Fatalf("count meta rows: %v", err)
	}
	if metaCount != 0 && metaCount != 1 {
		t.Fatalf("meta row count = %d, want exactly one row (or none before first write)", metaCount)
	}
	if err := st.Add(JobConfig{ID: "meta-seed", Name: "meta", Type: JobTypeShell, Schedule: "@yearly", ShellConfig: &ShellJobConfig{Command: "true"}}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	var mversion int
	if err := db.QueryRow(`SELECT version FROM meta`).Scan(&mversion); err != nil {
		t.Fatalf("read meta.version: %v", err)
	}
	if mversion != currentStoreVersion {
		t.Fatalf("meta.version = %d, want %d", mversion, currentStoreVersion)
	}

	// Reopen: Apply is a no-op (migrations.md "No-op when current"), rows
	// survive.
	if _, err := NewStore(dir); err != nil {
		t.Fatalf("reopen NewStore: %v", err)
	}
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&uv); err != nil || uv != 1 {
		t.Fatalf("user_version after reopen = %d (err %v), want 1 unchanged", uv, err)
	}

	// Down-level guard: a db stamped above this binary's knowledge must make
	// NewStore fail wrapping migrate.ErrDownLevel, never silently proceed.
	downDir := t.TempDir()
	st2, err := NewStore(downDir)
	if err != nil {
		t.Fatalf("NewStore(down dir): %v", err)
	}
	db2 := openJobsDB(t, downDir)
	if _, err := db2.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatalf("bump user_version: %v", err)
	}
	_ = st2
	downSt, downErr := NewStore(downDir)
	if downErr == nil {
		_ = downSt
		t.Fatal("NewStore on a user_version=99 db succeeded, want ErrDownLevel failure")
	}
	if !errors.Is(downErr, migrate.ErrDownLevel) {
		t.Fatalf("NewStore down-level error = %v, want it to wrap migrate.ErrDownLevel", downErr)
	}
}

// ---------------------------------------------------------------------------
// T2: row persistence round trip
// ---------------------------------------------------------------------------

func TestStoreSqliteRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Millisecond) // RFC3339Nano round trip drops the monotonic reading; wall clock to ms is exactly representable
	j1 := JobConfig{ID: "rt-1", Name: "One", Type: JobTypeShell, Schedule: "@hourly", Enabled: true, CreatedAt: base,
		ShellConfig: &ShellJobConfig{Command: "echo", Args: []string{"one"}}}
	j2 := JobConfig{ID: "rt-2", Name: "Two", Type: JobTypeReminder, Schedule: "@daily", Enabled: true, CreatedAt: base,
		ReminderConfig: &ReminderJobConfig{Message: "two"}}
	j3 := JobConfig{ID: "rt-3", Name: "Three", Type: JobTypeShell, Schedule: "@weekly", Enabled: false, CreatedAt: base,
		ShellConfig: &ShellJobConfig{Command: "true"}}
	for _, j := range []JobConfig{j1, j2, j3} {
		if err := st.Add(j); err != nil {
			t.Fatalf("Add %s: %v", j.ID, err)
		}
	}
	// Update bumps the edit revision (C-05b): the stamped row must survive
	// the reopen deep-equal, UpdatedAt included.
	j2.Name = "Two edited"
	if err := st.Update(j2); err != nil {
		t.Fatalf("Update: %v", err)
	}
	edited, _ := st.Get("rt-2")
	if edited.UpdatedAt == nil {
		t.Fatal("Update did not stamp UpdatedAt before persisting")
	}
	if err := st.Remove("rt-3"); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// Result lane rows ride the same persist path (PutResult -> persistUnlocked).
	st.PutResult(JobExecutionResult{JobID: "rt-1", ExitCode: 0, Status: JobStatusSucceeded,
		StartedAt: base, FinishedAt: base.Add(time.Second)})
	st.PutResult(JobExecutionResult{JobID: "rt-2", ExitCode: 1, Status: JobStatusFailed,
		StartedAt: base, FinishedAt: base.Add(2 * time.Second), Error: "boom"})

	// Fresh store over the same dir: rows are the truth, not the cache.
	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reopen NewStore: %v", err)
	}
	if _, err := reopened.Load(); err != nil {
		t.Fatalf("Load after reopen: %v", err)
	}
	want := map[string]JobConfig{"rt-1": normalizeJob(t, j1), "rt-2": normalizeJob(t, edited)}
	if len(reopened.jobs) != 2 {
		t.Fatalf("job count after reopen = %d, want 2 (rt-3 must be deleted-missing)", len(reopened.jobs))
	}
	for id, w := range want {
		got, ok := reopened.Get(id)
		if !ok {
			t.Fatalf("job %s missing after reopen", id)
		}
		if !reflect.DeepEqual(got, w) {
			t.Fatalf("job %s drifted across reopen:\n got %+v\nwant %+v", id, got, w)
		}
	}

	// Lane order + contents preserved through seq.
	lane := reopened.results
	if len(lane) != 2 || lane[0].JobID != "rt-1" || lane[1].JobID != "rt-2" {
		t.Fatalf("result lane after reopen = %+v, want rt-1 then rt-2 in insertion order", lane)
	}
	if !reflect.DeepEqual(lane[1], JobExecutionResult{JobID: "rt-2", ExitCode: 1, Status: JobStatusFailed,
		StartedAt: base, FinishedAt: base.Add(2 * time.Second), Error: "boom"}) {
		t.Fatalf("lane row 2 drifted: %+v", lane[1])
	}

	// Save's full-replacement contract: a subset save deletes missing rows.
	if err := reopened.Save([]JobConfig{j1}); err != nil {
		t.Fatalf("Save subset: %v", err)
	}
	again, err := NewStore(dir)
	if err != nil {
		t.Fatalf("third NewStore: %v", err)
	}
	if again.Count() != 1 {
		t.Fatalf("count after full-replacement Save = %d, want 1", again.Count())
	}
	if _, ok := again.Get("rt-2"); ok {
		t.Fatal("Save([rt-1]) left rt-2 persisted — delete-missing broken")
	}
}

// TestResultLaneOrderThroughSqlite pins A1 R12: upsert replace-in-place
// preserves lane order across a reopen (the seq column's whole purpose).
func TestResultLaneOrderThroughSqlite(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	for _, id := range []string{"lane-a", "lane-b", "lane-c"} {
		st.PutResult(JobExecutionResult{JobID: id, Status: JobStatusSucceeded})
	}
	// Replace lane-a in place: it must stay FIRST after reload, and the key
	// must not duplicate.
	st.PutResult(JobExecutionResult{JobID: "lane-a", Status: JobStatusFailed, Error: "again"})

	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	var order []string
	for _, r := range reopened.results {
		order = append(order, r.JobID)
	}
	if strings.Join(order, ",") != "lane-a,lane-b,lane-c" {
		t.Fatalf("lane order after reopen = %v, want lane-a,lane-b,lane-c", order)
	}
	if reopened.results[0].Status != JobStatusFailed || reopened.results[0].Error != "again" {
		t.Fatalf("replaced lane row not latest-wins: %+v", reopened.results[0])
	}

	// Cap-256 FIFO eviction survives the port: fill to cap+5 and reload.
	for i := 5; i < resultLaneCap+5; i++ {
		st.PutResult(JobExecutionResult{JobID: fmt.Sprintf("lane-%03d", i), Status: JobStatusSucceeded})
	}
	reopened2, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reopen after cap: %v", err)
	}
	if len(reopened2.results) != resultLaneCap {
		t.Fatalf("lane length after reopen = %d, want cap %d", len(reopened2.results), resultLaneCap)
	}
	if reopened2.results[0].JobID != "lane-005" {
		t.Fatalf("FIFO eviction drifted: first lane row = %s, want lane-005 (lane-a..lane-004 evicted)", reopened2.results[0].JobID)
	}
}

// TestAddOverExistingWipesUpdatedAt pins the 05/02-discovered behavior
// through the sqlite port: Add normalizes UpdatedAt to nil even when the row
// already carries a revision (creation semantics, kept verbatim).
func TestAddOverExistingWipesUpdatedAt(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cfg := JobConfig{ID: "wipe-me", Name: "orig", Type: JobTypeShell, Schedule: "@yearly", ShellConfig: &ShellJobConfig{Command: "true"}}
	if err := st.Add(cfg); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := st.Update(cfg); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if mustUpdatedAt(t, st, "wipe-me").IsZero() {
		t.Fatal("precondition: row has no revision after Update")
	}
	if err := st.Add(JobConfig{ID: "wipe-me", Name: "re-add", Type: JobTypeShell, Schedule: "@yearly", ShellConfig: &ShellJobConfig{Command: "true"}}); err != nil {
		t.Fatalf("re-Add: %v", err)
	}
	reopened, err := NewStore(filepath.Dir(st.FilePath()))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok := reopened.Get("wipe-me")
	if !ok {
		t.Fatal("row lost across reopen")
	}
	if got.UpdatedAt != nil {
		t.Fatalf("Add over an existing row must normalize UpdatedAt to nil (05/02 posture), got %v", *got.UpdatedAt)
	}
	if got.Name != "re-add" {
		t.Fatalf("row not replaced: %+v", got)
	}
}

// ---------------------------------------------------------------------------
// T3: legacy backlog migration
// ---------------------------------------------------------------------------

func TestLegacyJobsFileBackfillAndRename(t *testing.T) {
	dir := t.TempDir()
	legacy := StoreData{
		Version:   currentStoreVersion,
		UpdatedAt: time.Now().UTC().Add(-2 * time.Hour),
		Jobs: []JobConfig{
			{ID: "bk-1", Name: "Backlog 1", Type: JobTypeShell, Schedule: "@hourly", Enabled: true,
				CreatedAt:   time.Now().UTC().Add(-3 * time.Hour),
				ShellConfig: &ShellJobConfig{Command: "echo", Args: []string{"bk"}}},
			{ID: "bk-2", Name: "Backlog 2", Type: JobTypeReminder, Schedule: "@daily",
				ReminderConfig: &ReminderJobConfig{Message: "bk2"}},
		},
		Results: []JobExecutionResult{
			{JobID: "bk-1", Status: JobStatusSucceeded, ExitCode: 0},
		},
	}
	encoded, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	legacyPath := filepath.Join(dir, defaultFileName)
	if err := os.WriteFile(legacyPath, encoded, 0o600); err != nil {
		t.Fatalf("write legacy jobs.json: %v", err)
	}

	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore with backlog: %v", err)
	}
	if st.Count() != 2 {
		t.Fatalf("seeded count = %d, want 2 jobs from the backlog", st.Count())
	}

	// The live path must be gone, exactly one renamed copy exists, nothing
	// deleted: quarantine discipline.
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatal("legacy jobs.json still live after a successful migration")
	}
	migrated, err := filepath.Glob(legacyPath + ".migrated-*")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(migrated) != 1 {
		t.Fatalf("jobs.json.migrated-* copies = %d, want exactly 1", len(migrated))
	}
	kept, err := os.ReadFile(migrated[0])
	if err != nil || string(kept) != string(encoded) {
		t.Fatalf("renamed backlog bytes drifted (err %v)", err)
	}

	// Rows queryable via a FRESH reopen (db truth, not the seed cache).
	reopened, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got1, ok := reopened.Get("bk-1")
	if !ok || !reflect.DeepEqual(got1, normalizeJob(t, legacy.Jobs[0])) {
		t.Fatalf("backlog job bk-1 after reopen = %+v (ok %v), want the seeded row", got1, ok)
	}
	if len(reopened.results) != 1 || reopened.results[0].JobID != "bk-1" {
		t.Fatalf("backlog result lane = %+v, want one bk-1 row", reopened.results)
	}

	// The migrated_at marker is set and second opens do not re-migrate:
	// drop a NEW jobs.json at the legacy path (a stale-filesystem scenario)
	// and confirm it is IGNORED — no second .migrated-* file, no re-insert.
	if err := os.WriteFile(legacyPath, encoded, 0o600); err != nil {
		t.Fatalf("replant legacy: %v", err)
	}
	if _, err := NewStore(dir); err != nil {
		t.Fatalf("third NewStore: %v", err)
	}
	migrated2, err := filepath.Glob(legacyPath + ".migrated-*")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(migrated2) != 1 {
		t.Fatalf("re-migrated on second open: %d migrated files, want the single original", len(migrated2))
	}
	if _, err := os.Stat(legacyPath); err != nil {
		t.Fatalf("post-migration opens must ignore, not touch, the legacy path: %v", err)
	}
	db := openJobsDB(t, dir)
	if jobDBRow(t, db, "bk-1") == "" {
		t.Fatal("bk-1 row vanished")
	}
}

func TestLegacyJobsFileMalformedRowFailClosed(t *testing.T) {
	dir := t.TempDir()
	// Valid StoreData envelope, one good job, one row whose type field is
	// the wrong JSON shape (fails JobConfig decode, not the envelope decode).
	good := JobConfig{ID: "fine", Name: "fine", Type: JobTypeShell, Schedule: "@yearly", ShellConfig: &ShellJobConfig{Command: "true"}}
	goodEnc, err := json.Marshal(good)
	if err != nil {
		t.Fatal(err)
	}
	bad := `{"id":"bad-row","name":"bad","type":{"not":"a string"}}`
	raw := `{"version":1,"updated_at":"2026-01-01T00:00:00Z","jobs":[` + string(goodEnc) + `,` + bad + `]}`
	legacyPath := filepath.Join(dir, defaultFileName)
	if err := os.WriteFile(legacyPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err = NewStore(dir)
	if err == nil {
		t.Fatal("NewStore succeeded on a malformed backlog row, want fail-closed")
	}
	if !strings.Contains(err.Error(), "bad-row") {
		t.Fatalf("fail-closed error %q must name the malformed job id", err)
	}
	// Legacy file untouched (not renamed, not quarantined), db left at
	// schema-only — a repair can be retried on the next open.
	data, readErr := os.ReadFile(legacyPath)
	if readErr != nil || string(data) != raw {
		t.Fatalf("malformed backlog file was modified: read err %v", readErr)
	}
	moved, _ := filepath.Glob(legacyPath + ".*")
	if len(moved) != 0 {
		t.Fatalf("fail-closed must leave the legacy file alone, found %v", moved)
	}
	db := openJobsDB(t, dir)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM jobs`).Scan(&n); err != nil {
		t.Fatalf("count jobs: %v", err)
	}
	if n != 0 {
		t.Fatalf("failed migration left %d job rows, want 0 (store unchanged)", n)
	}
}

// ---------------------------------------------------------------------------
// T4: Export/Import interchange shape
// ---------------------------------------------------------------------------

func TestExportImportLegacyInterchange(t *testing.T) {
	dir := t.TempDir()
	// Pre-migration install bytes (the legacy file format IS the Export
	// format): import must accept them verbatim into a brand-new store.
	legacy := StoreData{
		Version:   currentStoreVersion,
		UpdatedAt: time.Now().UTC(),
		Jobs: []JobConfig{
			{ID: "ix-1", Name: "Interchange", Type: JobTypeShell, Schedule: "@yearly", ShellConfig: &ShellJobConfig{Command: "true"}},
		},
		Results: []JobExecutionResult{{JobID: "ix-1", Status: JobStatusSucceeded}},
	}
	payload, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	st, err := NewStore(filepath.Join(dir, "import-target"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := st.Import(payload, true); err != nil {
		t.Fatalf("Import legacy bytes: %v", err)
	}
	if st.Count() != 1 {
		t.Fatalf("count after import = %d, want 1", st.Count())
	}
	if len(st.results) != 1 || st.results[0].JobID != "ix-1" {
		t.Fatalf("lane after import = %+v, want ix-1", st.results)
	}

	// Export -> Import(replace) -> Export byte-stable modulo the file-level
	// updated_at stamp.
	first, err := st.Export()
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := st.Import(first, true); err != nil {
		t.Fatalf("re-Import: %v", err)
	}
	second, err := st.Export()
	if err != nil {
		t.Fatalf("Export 2: %v", err)
	}
	strip := func(b []byte) string {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Fatalf("decode export: %v", err)
		}
		delete(doc, "updated_at")
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if strip(first) != strip(second) {
		t.Fatalf("Export->Import->Export not byte-stable modulo updated_at:\n%s\n---\n%s", first, second)
	}
	// The export must still carry the StoreData contract keys.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(second, &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "updated_at", "jobs", "results"} {
		if _, ok := doc[k]; !ok {
			t.Fatalf("export payload missing %q key", k)
		}
	}
}

// ---------------------------------------------------------------------------
// T5: consumers of FilePath
// ---------------------------------------------------------------------------

// TestClaimsDBColocatedWithJobsDB pins the scheduler.go derivation
// (filepath.Dir(store.FilePath())) still lands scheduler_claims.db in the
// SAME directory now that FilePath returns the jobs .db path.
func TestClaimsDBColocatedWithJobsDB(t *testing.T) {
	dir := t.TempDir()
	s, err := NewScheduler(config.SchedulerConfig{Timezone: "UTC"}, nil, WithDataDir(dir))
	if err != nil {
		t.Fatalf("NewScheduler: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop(context.Background()) })

	if filepath.Base(s.Store().FilePath()) != jobDBFileName {
		t.Fatalf("store FilePath = %s, want %s", s.Store().FilePath(), jobDBFileName)
	}
	claimsPath := filepath.Join(filepath.Dir(s.Store().FilePath()), claimDBFileName)
	if _, err := os.Stat(claimsPath); err != nil {
		t.Fatalf("claims db not co-located at %s: %v", claimsPath, err)
	}
	if _, err := os.Stat(filepath.Join(dir, claimDBFileName)); err != nil {
		t.Fatalf("claims db missing from the data dir: %v", err)
	}
}
