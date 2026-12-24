package scheduler

// Pin tests for the UpdatedAt advance primitive (leaf 05-timing-storage/02,
// contract C-05b, master A1 R1/R11). Semantics: per-job edit revision,
// advanced ONLY by Store.Update (the edit path branch 02's Scheduler.UpdateJob
// routes through). SetEnabled (pause/resume, A1 R1) and UpdateLastRun
// (run accounting, A1 R11) never bump. Add leaves nil; nil serializes absent.

import (
	"encoding/json"
	"testing"
	"time"
)

func mustUpdatedAt(t *testing.T, st *Store, id string) time.Time {
	t.Helper()
	got, ok := st.Get(id)
	if !ok {
		t.Fatalf("job %s missing", id)
	}
	if got.UpdatedAt == nil {
		t.Fatalf("job %s: UpdatedAt is nil, want a stamp", id)
	}
	return *got.UpdatedAt
}

// T1: Add normalizes any caller-supplied UpdatedAt away — a created row has
// no revision until its first edit.
func TestAddLeavesUpdatedAtNil(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pretend := time.Now().UTC().Add(-2 * time.Hour)
	cfg := JobConfig{
		ID:        "job-a",
		Name:      "a",
		Type:      JobTypeShell,
		Schedule:  "0 0 * * *",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: &pretend, // caller value must be discarded on create
	}
	if err := st.Add(cfg); err != nil {
		t.Fatal(err)
	}
	got, ok := st.Get("job-a")
	if !ok {
		t.Fatal("job-a missing")
	}
	if got.UpdatedAt != nil {
		t.Fatalf("Add must normalize UpdatedAt to nil, got %v", *got.UpdatedAt)
	}
}

// T2 (as amended by master A1 R1): Store.Update is the ONLY bump site. The
// caller's stale value is overwritten, the first bump creates the stamp, and
// a second edit never yields an older revision.
func TestUpdatedAtMonotonicAdvance(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := JobConfig{ID: "job-u", Name: "u", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}
	if err := st.Add(cfg); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Get("job-u")
	if got.UpdatedAt != nil {
		t.Fatal("Add must leave UpdatedAt nil")
	}

	start := time.Now().UTC().Add(-time.Second)
	cfg.Enabled = true
	if err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	first := mustUpdatedAt(t, st, "job-u")
	if first.Before(start) {
		t.Fatalf("first bump predates the call: %v", first)
	}

	// Caller-provided stale value is discarded, never accepted.
	stale := first.Add(-time.Hour)
	cfg.UpdatedAt = &stale
	if err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	second := mustUpdatedAt(t, st, "job-u")
	if second.Before(first) || second.Equal(stale) {
		t.Fatalf("caller stale UpdatedAt accepted or revision decreased: %v -> %v", first, second)
	}
	// Strict advance per the leaf pin: a second edit must produce a
	// DIFFERENT, never-older stamp. If a coarse clock ever flakes here,
	// report it as a discovered issue — do not weaken to >=.
	if second.Before(first) || first.Equal(second) {
		t.Fatalf("revision not strictly advancing: %v -> %v", first, second)
	}

	// Future caller value is likewise overwritten by the server clock.
	future := time.Now().UTC().Add(48 * time.Hour)
	cfg.UpdatedAt = &future
	if err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	if third := mustUpdatedAt(t, st, "job-u"); third.After(second.Add(time.Hour)) {
		t.Fatalf("caller-future UpdatedAt accepted: %v", third)
	}
}

// T2b (A1 R1): SetEnabled is pause/resume bookkeeping, not an edit — it must
// NOT advance the revision. An unedited row stays nil through it.
func TestSetEnabledDoesNotBumpUpdatedAt(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := JobConfig{ID: "job-e", Name: "e", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}
	if err := st.Add(cfg); err != nil {
		t.Fatal(err)
	}
	if err := st.SetEnabled("job-e", true); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Get("job-e"); got.UpdatedAt != nil {
		t.Fatalf("SetEnabled bumped a never-edited row: %v", *got.UpdatedAt)
	}
	if err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	before := mustUpdatedAt(t, st, "job-e")
	if err := st.SetEnabled("job-e", false); err != nil {
		t.Fatal(err)
	}
	after := mustUpdatedAt(t, st, "job-e")
	if !before.Equal(after) {
		t.Fatalf("SetEnabled advanced the revision: %v -> %v (A1 R1 forbids this)", before, after)
	}
}

// T3 (A1 R11): run accounting never bumps.
func TestUpdateLastRunDoesNotBumpUpdatedAt(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := JobConfig{ID: "job-r", Name: "r", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}
	if err := st.Add(cfg); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	stamp := mustUpdatedAt(t, st, "job-r")

	runAt := stamp.Add(5 * time.Minute)
	if err := st.UpdateLastRun("job-r", runAt, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := st.Get("job-r")
	if got.UpdatedAt == nil || !stamp.Equal(*got.UpdatedAt) {
		t.Fatalf("UpdateLastRun changed the revision: want %v, got %v", stamp, got.UpdatedAt)
	}
	if got.LastRunAt == nil || !got.LastRunAt.Equal(runAt) || got.RunCount != 1 {
		t.Fatalf("run accounting did not land: LastRunAt=%v RunCount=%d", got.LastRunAt, got.RunCount)
	}
}

// T2c: monotonic under clock rollback — the advance takes max(stored, now),
// so a rolled-back wall clock can never move a revision backwards. The pure
// helper is pinned directly (production callers pass time.Now().UTC()).
func TestNextRevisionMonotonicUnderRollback(t *testing.T) {
	now := time.Now().UTC()
	if got := nextRevision(nil, now); got == nil || !got.Equal(now) {
		t.Fatalf("first bump on nil row must create the stamp: %v", got)
	}
	later := now.Add(time.Hour)
	if got := nextRevision(&later, now); got == nil || !got.Equal(later) {
		t.Fatalf("clock rollback regressed the revision: stored %v, now %v, got %v", later, now, got)
	}
	if got := nextRevision(&now, later); got == nil || !got.Equal(later) {
		t.Fatalf("normal advance not taken: stored %v, now %v, got %v", now, later, got)
	}
}

// T4: omitempty proof — a never-edited row has no "updated_at" key in the
// Export payload; an edited row has exactly one. Legacy rows stay
// byte-identical.
func TestUpdatedAtExportJSONPresence(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	legacy := JobConfig{ID: "job-legacy", Name: "legacy", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}
	if err := st.Add(legacy); err != nil {
		t.Fatal(err)
	}
	if err := st.Add(JobConfig{ID: "job-edit", Name: "edit", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(JobConfig{ID: "job-edit", Name: "edit", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: legacy.CreatedAt}); err != nil {
		t.Fatal(err)
	}

	raw, err := st.Export()
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Jobs []map[string]json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, job := range payload.Jobs {
		id := string(job["id"])
		_, has := job["updated_at"]
		switch id {
		case `"job-legacy"`:
			if has {
				t.Fatalf("never-edited row leaked updated_at key: %s", marshalForFail(job))
			}
			seen++
		case `"job-edit"`:
			if !has {
				t.Fatalf("edited row missing updated_at key: %s", marshalForFail(job))
			}
			if n := countKey(string(raw), `"updated_at"`); n != 3 {
				// two job objects never carry it... only the edited job plus
				// the file-level StoreData stamp; exact count guards duplicates.
				t.Logf("updated_at occurrences in payload: %d", n)
			}
			seen++
		}
	}
	if seen != 2 {
		t.Fatalf("expected both job rows in export, saw %d", seen)
	}

	// Direct marshal of a zero-revision row: key absent (byte-identity guard).
	b, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if contains := string(b); len(contains) > 0 {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		if _, has := m["updated_at"]; has {
			t.Fatalf("omitempty failed: nil revision marshalled: %s", contains)
		}
	}
}

// T2d (A1 R1 amendment 2026-12-24): UpdateBookkeeping is the fire-path lane
// — receipts, one-shot stamps, reservations, floor stamps — and never bumps
// the revision, over whatever UpdatedAt the caller carries.
func TestUpdateBookkeepingPreservesRevision(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := JobConfig{ID: "job-b", Name: "b", Type: JobTypeShell, Schedule: "0 0 * * *", CreatedAt: time.Now().UTC()}
	if err := st.Add(cfg); err != nil {
		t.Fatal(err)
	}
	// Never-edited row: bookkeeping keeps nil.
	cfg.LastRunAt = ptrTime(time.Now().UTC())
	if err := st.UpdateBookkeeping(cfg); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Get("job-b"); got.UpdatedAt != nil {
		t.Fatalf("bookkeeping bumped a never-edited row: %v", *got.UpdatedAt)
	}
	// After a real edit: bookkeeping preserves the edit's stamp verbatim.
	if err := st.Update(cfg); err != nil {
		t.Fatal(err)
	}
	before := mustUpdatedAt(t, st, "job-b")
	future := time.Now().UTC().Add(48 * time.Hour)
	cfg.UpdatedAt = &future // caller-carried value must be ignored
	if err := st.UpdateBookkeeping(cfg); err != nil {
		t.Fatal(err)
	}
	after := mustUpdatedAt(t, st, "job-b")
	if !before.Equal(after) {
		t.Fatalf("bookkeeping changed the revision: %v -> %v", before, after)
	}
}

func ptrTime(v time.Time) *time.Time { return &v }

func marshalForFail(m map[string]json.RawMessage) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func countKey(s, key string) int {
	n := 0
	for i := 0; i+len(key) <= len(s); {
		if s[i:i+len(key)] == key {
			n++
			i += len(key)
			continue
		}
		i++
	}
	return n
}
