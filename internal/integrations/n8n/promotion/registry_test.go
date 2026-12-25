package promotion

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects (driver for the raw-handle concurrency test)
)

// ---------- helpers ----------

func openTestRegistry(t *testing.T) *Registry {
	t.Helper()
	path := filepath.Join(t.TempDir(), "n8n-registry.db")
	r, err := OpenRegistry(path)
	if err != nil {
		t.Fatalf("OpenRegistry: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// countingHandler counts slog records per level (and warns naming a given
// workflow id) so drift-warning behavior is asserted, not eyeballed.
type countingHandler struct {
	mu       sync.Mutex
	warns    int
	errs     int
	warnText []string
}

func (h *countingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *countingHandler) Handle(_ context.Context, rec slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case rec.Level >= slog.LevelError:
		h.errs++
	case rec.Level >= slog.LevelWarn:
		h.warns++
		h.warnText = append(h.warnText, rec.Message)
	}
	return nil
}
func (h *countingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *countingHandler) WithGroup(string) slog.Handler      { return h }

func (h *countingHandler) snapshot() (warns int, texts []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.warns, append([]string(nil), h.warnText...)
}

// stubClient is the DriftClient test double: per-workflow live state +
// per-call error injection, with a call counter.
type stubClient struct {
	mu    sync.Mutex
	views map[string]*WorkflowView // nil value => ErrWorkflowNotFound
	errs  map[string]error         // injected non-notfound errors win
	calls map[string]int
}

func newStubClient() *stubClient {
	return &stubClient{views: map[string]*WorkflowView{}, errs: map[string]error{}, calls: map[string]int{}}
}

func (s *stubClient) GetWorkflowDetails(_ context.Context, id, detail string) (*WorkflowView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if detail != "execution" {
		return nil, fmt.Errorf("stub: unexpected detail level %q", detail)
	}
	s.calls[id]++
	if err, ok := s.errs[id]; ok {
		return nil, err
	}
	v, ok := s.views[id]
	if !ok || v == nil {
		return nil, fmt.Errorf("n8n api: workflow %s: %w", id, ErrWorkflowNotFound)
	}
	copied := *v
	return &copied, nil
}

func (s *stubClient) setLive(id, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[id] = &WorkflowView{ActiveVersionID: version}
}

func (s *stubClient) setArchived(id, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.views[id] = &WorkflowView{ActiveVersionID: version, IsArchived: true}
}

func (s *stubClient) failWith(id string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.errs[id] = err
}

func (s *stubClient) callCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[id]
}

func seed(t *testing.T, r *Registry, proposalID, wfid, version string) {
	t.Helper()
	err := r.Upsert(Promotion{
		ProposalID:        proposalID,
		PlanPath:          "/plans/" + proposalID + ".md",
		WorkflowID:        wfid,
		ApprovedVersionID: version,
		Status:            StatusPublished,
	})
	if err != nil {
		t.Fatalf("Upsert %s: %v", proposalID, err)
	}
}

// ---------- T1: store ----------

// TestRegistryWALDSN proves the modernc pragma-query DSN form actually took
// effect: journal_mode must read back as "wal" on a fresh connection to the
// same file (per-connection pragma rides the DSN, not a one-off Exec).
func TestRegistryWALDSN(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal-check.db")
	r, err := OpenRegistry(path)
	if err != nil {
		t.Fatalf("OpenRegistry: %v", err)
	}
	defer r.Close()

	var mode string
	if err := r.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, want wal (DSN pragma form not applied?)", mode)
	}
	// A second independent handle on the same file sees WAL too.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer raw.Close()
	if err := raw.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("PRAGMA on second handle: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("second handle journal_mode = %q, want wal", mode)
	}
}

// TestRegistrySchema pins the C5 table shape: exact column names and order.
func TestRegistrySchema(t *testing.T) {
	r := openTestRegistry(t)
	rows, err := r.db.Query(`PRAGMA table_info(promoted_workflows)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var (
			cid     int
			name    string
			ctype   string
			notnull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		cols = append(cols, name)
	}
	want := []string{"proposal_id", "plan_path", "workflow_id", "approved_version_id",
		"status", "drift_at", "last_checked", "created_at"}
	if strings.Join(cols, ",") != strings.Join(want, ",") {
		t.Fatalf("schema columns = %v, want %v", cols, want)
	}
}

func TestRegistryCRUDRoundTrip(t *testing.T) {
	r := openTestRegistry(t)

	rec := Promotion{
		ProposalID:        "evo-promote-deploy-1",
		PlanPath:          "~/.meept/plans/evo-promote-deploy-1.md",
		WorkflowID:        "wf-123",
		ApprovedVersionID: "ver-a",
		Status:            StatusPublished,
	}
	if err := r.Upsert(rec); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	got, ok, err := r.Get(rec.ProposalID)
	if err != nil || !ok {
		t.Fatalf("Get = ok:%v err:%v", ok, err)
	}
	if got.WorkflowID != "wf-123" || got.ApprovedVersionID != "ver-a" ||
		got.Status != StatusPublished || got.PlanPath != rec.PlanPath {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	for _, f := range []struct{ name, val string }{
		{"created_at", got.CreatedAt},
	} {
		if _, perr := time.Parse(time.RFC3339, f.val); perr != nil {
			t.Errorf("%s %q not RFC3339: %v", f.name, f.val, perr)
		}
	}
	if got.DriftAt != "" || got.LastChecked != "" {
		t.Errorf("fresh row should have empty drift_at/last_checked, got %+v", got)
	}

	// Get on a missing id: not found, no error.
	if _, ok, err := r.Get("nope"); err != nil || ok {
		t.Errorf("Get missing = ok:%v err:%v, want false,nil", ok, err)
	}

	// Second Upsert on the same proposal_id UPDATEs (C5/leaf T1 gate).
	rec.WorkflowID = "wf-999"
	rec.ApprovedVersionID = "ver-b"
	rec.CreatedAt = ""
	if err := r.Upsert(rec); err != nil {
		t.Fatalf("Upsert(update): %v", err)
	}
	got, _, err = r.Get(rec.ProposalID)
	if err != nil {
		t.Fatalf("Get after update: %v", err)
	}
	if got.WorkflowID != "wf-999" || got.ApprovedVersionID != "ver-b" {
		t.Fatalf("upsert did not update: %+v", got)
	}
	if got.CreatedAt == "" {
		t.Fatal("upsert wiped created_at")
	}
}

func TestRegistryStatusValidation(t *testing.T) {
	r := openTestRegistry(t)

	bad := Promotion{ProposalID: "p1", WorkflowID: "w1", ApprovedVersionID: "v1", Status: "applied"}
	if err := r.Upsert(bad); err == nil || !strings.Contains(err.Error(), "invalid status") {
		t.Errorf("Upsert bad status err = %v, want invalid-status error", err)
	}
	seed(t, r, "p1", "w1", "v1")
	for _, s := range []string{"published", "drift", "revoked", "abandoned", "not_found"} {
		if err := r.MarkStatus("p1", s, ""); err != nil {
			t.Errorf("MarkStatus(%s): %v", s, err)
		}
	}
	if err := r.MarkStatus("p1", "garbage", ""); err == nil {
		t.Error("MarkStatus accepted garbage status")
	}
	if err := r.MarkStatus("ghost", "revoked", ""); err == nil {
		t.Error("MarkStatus on missing row returned nil")
	}
	// MarkStatus(drift) stamps drift_at once.
	seed(t, r, "p2", "w2", "v2")
	if err := r.MarkStatus("p2", StatusDrift, ""); err != nil {
		t.Fatalf("MarkStatus drift: %v", err)
	}
	got, _, _ := r.Get("p2")
	if got.Status != StatusDrift {
		t.Errorf("status = %q", got.Status)
	}
	if _, perr := time.Parse(time.RFC3339, got.DriftAt); perr != nil {
		t.Errorf("drift_at %q not RFC3339: %v", got.DriftAt, perr)
	}
}

func TestRegistryListActive(t *testing.T) {
	r := openTestRegistry(t)
	frozen := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	r.SetClock(func() time.Time { return frozen })
	seed(t, r, "pub", "w1", "v1")
	seed(t, r, "drf", "w2", "v2")
	if err := r.MarkStatus("drf", StatusDrift, ""); err != nil {
		t.Fatalf("MarkStatus: %v", err)
	}
	seed(t, r, "rev", "w3", "v3")
	seed(t, r, "abd", "w4", "v4")
	seed(t, r, "nf", "w5", "v5")
	for id, s := range map[string]string{"rev": StatusRevoked, "abd": StatusAbandoned, "nf": StatusNotFound} {
		if err := r.MarkStatus(id, s, ""); err != nil {
			t.Fatalf("MarkStatus %s: %v", id, s)
		}
	}

	active, err := r.ListActive()
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	var ids []string
	for _, p := range active {
		ids = append(ids, p.ProposalID)
	}
	if strings.Join(ids, ",") != "drf,pub" { // created_at tie -> proposal_id order; both share one clock tick
		t.Fatalf("ListActive = %v, want exactly [drf pub] (revoked/abandoned/not_found excluded)", ids)
	}
}

// ---------- T2: drift check ----------

func TestDriftTable(t *testing.T) {
	ctx := context.Background()

	t.Run("match is a no-op", func(t *testing.T) {
		r := openTestRegistry(t)
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		c.setLive("w1", "v1")

		n, err := r.CheckDrift(ctx, c)
		if err != nil || n != 0 {
			t.Fatalf("CheckDrift = (%d, %v), want (0, nil)", n, err)
		}
		got, _, _ := r.Get("p1")
		if got.Status != StatusPublished {
			t.Fatalf("status = %q, want published", got.Status)
		}
		if _, perr := time.Parse(time.RFC3339, got.LastChecked); perr != nil {
			t.Errorf("last_checked %q not RFC3339 after successful check", got.LastChecked)
		}
		if c.callCount("w1") != 1 {
			t.Errorf("client calls = %d, want 1", c.callCount("w1"))
		}
	})

	t.Run("mismatch drifts once per distinct version", func(t *testing.T) {
		r := openTestRegistry(t)
		h := &countingHandler{}
		r.SetLogger(slog.New(h))
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		c.setLive("w1", "v2")

		n, err := r.CheckDrift(ctx, c)
		if err != nil || n != 1 {
			t.Fatalf("first CheckDrift = (%d, %v), want (1, nil)", n, err)
		}
		got, _, _ := r.Get("p1")
		if got.Status != StatusDrift {
			t.Fatalf("status = %q, want drift", got.Status)
		}
		warns, texts := h.snapshot()
		if warns != 1 {
			t.Fatalf("warns = %d, want exactly 1", warns)
		}
		if !strings.Contains(strings.Join(texts, "|"), "w1") {
			t.Fatalf("warn must name the workflow id, got %v", texts)
		}

		// Re-check with the SAME live version: no re-mark, no second warn.
		n, err = r.CheckDrift(ctx, c)
		if err != nil || n != 0 {
			t.Fatalf("re-check same value = (%d, %v), want (0, nil)", n, err)
		}
		if w, _ := h.snapshot(); w != 1 {
			t.Fatalf("warns = %d after re-check, want still 1 (no repeat notification)", w)
		}

		// A NEW live version value: drift notification fires again once.
		c.setLive("w1", "v3")
		n, err = r.CheckDrift(ctx, c)
		if err != nil || n != 1 {
			t.Fatalf("re-check new value = (%d, %v), want (1, nil)", n, err)
		}
		if w, _ := h.snapshot(); w != 2 {
			t.Fatalf("warns = %d after distinct drift value, want 2", w)
		}
	})

	t.Run("archived counts as drift", func(t *testing.T) {
		r := openTestRegistry(t)
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		c.setArchived("w1", "v1") // same version, archived -> drifted per C5

		n, err := r.CheckDrift(ctx, c)
		if err != nil || n != 1 {
			t.Fatalf("CheckDrift archived = (%d, %v), want (1, nil)", n, err)
		}
		if got, _, _ := r.Get("p1"); got.Status != StatusDrift {
			t.Fatalf("status = %q, want drift", got.Status)
		}
	})

	t.Run("unpublished workflow (null active version) drifts", func(t *testing.T) {
		r := openTestRegistry(t)
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		c.setLive("w1", "") // activeVersionId null after unpublish

		n, err := r.CheckDrift(ctx, c)
		if err != nil || n != 1 {
			t.Fatalf("CheckDrift null-live = (%d, %v), want (1, nil)", n, err)
		}
	})

	t.Run("unknown workflow becomes not_found", func(t *testing.T) {
		r := openTestRegistry(t)
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		// stub has no view for w1 -> wrapped ErrWorkflowNotFound

		n, err := r.CheckDrift(ctx, c)
		if err != nil || n != 0 {
			t.Fatalf("CheckDrift missing = (%d, %v), want (0, nil)", n, err)
		}
		got, _, _ := r.Get("p1")
		if got.Status != StatusNotFound {
			t.Fatalf("status = %q, want not_found", got.Status)
		}
		// not_found drops out of the active set (revoke-all/drift loop skip it)
		if active, _ := r.ListActive(); len(active) != 0 {
			t.Fatalf("ListActive = %v, want empty after not_found", active)
		}
	})

	t.Run("transport error skips without marking", func(t *testing.T) {
		r := openTestRegistry(t)
		h := &countingHandler{}
		r.SetLogger(slog.New(h))
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		c.failWith("w1", errors.New("dial tcp 10.9.8.47:5678: connect: connection refused"))

		n, err := r.CheckDrift(ctx, c)
		if err != nil || n != 0 {
			t.Fatalf("CheckDrift transport err = (%d, %v), want (0, nil) fail-open", n, err)
		}
		got, _, _ := r.Get("p1")
		if got.Status != StatusPublished {
			t.Fatalf("status = %q after transport error, want published untouched", got.Status)
		}
		if w, _ := h.snapshot(); w != 0 {
			t.Fatalf("warns = %d, want 0 (transport errors are silent skips)", w)
		}
	})

	t.Run("revoked rows are never re-checked", func(t *testing.T) {
		r := openTestRegistry(t)
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		if err := r.MarkStatus("p1", StatusRevoked, "operator revoke"); err != nil {
			t.Fatalf("MarkStatus: %v", err)
		}
		if n, err := r.CheckDrift(ctx, c); err != nil || n != 0 {
			t.Fatalf("CheckDrift = (%d, %v), want (0, nil)", n, err)
		}
		if c.callCount("w1") != 0 {
			t.Fatalf("client called for revoked row (%d times)", c.callCount("w1"))
		}
	})

	t.Run("republish re-arms drift notification", func(t *testing.T) {
		r := openTestRegistry(t)
		h := &countingHandler{}
		r.SetLogger(slog.New(h))
		c := newStubClient()
		seed(t, r, "p1", "w1", "v1")
		c.setLive("w1", "v2")
		if n, err := r.CheckDrift(ctx, c); err != nil || n != 1 {
			t.Fatalf("first drift = (%d, %v), want (1, nil)", n, err)
		}
		// Human re-affirms a new version and re-publishes: Upsert with v2
		// approved. Now live==approved -> no drift; then live moves to v3 ->
		// must warn again (baseline reset by Upsert).
		if err := r.Upsert(Promotion{ProposalID: "p1", WorkflowID: "w1", ApprovedVersionID: "v2", Status: StatusPublished}); err != nil {
			t.Fatalf("republish Upsert: %v", err)
		}
		if n, err := r.CheckDrift(ctx, c); err != nil || n != 0 {
			t.Fatalf("post-republish = (%d, %v), want (0, nil)", n, err)
		}
		c.setLive("w1", "v3")
		if n, err := r.CheckDrift(ctx, c); err != nil || n != 1 {
			t.Fatalf("second distinct drift = (%d, %v), want (1, nil)", n, err)
		}
		if w, _ := h.snapshot(); w != 2 {
			t.Fatalf("warns = %d, want 2 total", w)
		}
	})
}

// ---------- T3: close/lock hygiene ----------

// TestRegistryConcurrentTwoHandles opens the same DB file from two Registry
// handles and hammers upserts + a drift check concurrently. With the DSN's
// busy_timeout(5000) active (and WAL), no operation may surface
// SQLITE_BUSY/database is locked.
func TestRegistryConcurrentTwoHandles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	r1, err := OpenRegistry(path)
	if err != nil {
		t.Fatalf("OpenRegistry r1: %v", err)
	}
	defer r1.Close()
	r2, err := OpenRegistry(path)
	if err != nil {
		t.Fatalf("OpenRegistry r2 (busy_timeout proof): %v", err)
	}
	defer r2.Close()

	seed(t, r1, "p-drift", "w-drift", "v1")
	c := newStubClient()
	c.setLive("w-drift", "v2")

	const workers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int, r *Registry) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				id := fmt.Sprintf("conc-%d-%d", i, j)
				if err := r.Upsert(Promotion{
					ProposalID:        id,
					WorkflowID:        "w-" + id,
					ApprovedVersionID: "v-" + id,
					Status:            StatusPublished,
				}); err != nil {
					if isBusy(err) {
						errCh <- fmt.Errorf("worker %d upsert: %w", i, err)
						return
					}
					errCh <- err
					return
				}
			}
		}(i, []*Registry{r1, r2}[i%2])
	}
	// Concurrent drift check on the other handle while upserts run.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 20; j++ {
			if _, err := r2.CheckDrift(context.Background(), c); err != nil && !errors.Is(err, context.Canceled) {
				if isBusy(err) {
					errCh <- fmt.Errorf("drift loop: %w", err)
					return
				}
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent access failed: %v", err)
	}
	// All rows landed.
	n := 0
	for i := 0; i < workers; i++ {
		for j := 0; j < 25; j++ {
			if _, ok, err := r1.Get(fmt.Sprintf("conc-%d-%d", i, j)); err != nil || !ok {
				t.Fatalf("missing row conc-%d-%d (ok:%v err:%v)", i, j, ok, err)
			}
			n++
		}
	}
	if n != workers*25 {
		t.Fatalf("stored %d rows, want %d", n, workers*25)
	}
}

// isBusy catches modernc's textual SQLITE_BUSY/database-locked errors so the
// test fails loudly if busy_timeout were NOT applied (the mattn-DSN trap).
func isBusy(err error) bool {
	s := err.Error()
	return strings.Contains(s, "database is locked") || strings.Contains(s, "SQLITE_BUSY")
}

func TestRegistryCloseHygiene(t *testing.T) {
	path := filepath.Join(t.TempDir(), "close.db")
	r, err := OpenRegistry(path)
	if err != nil {
		t.Fatalf("OpenRegistry: %v", err)
	}
	seed(t, r, "p1", "w1", "v1")
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Use after Close must error, not panic.
	if _, _, err := r.Get("p1"); err == nil {
		t.Fatal("Get after Close returned nil error")
	}
	// Reopen keeps the data.
	r2, err := OpenRegistry(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer r2.Close()
	if got, ok, err := r2.Get("p1"); err != nil || !ok || got.WorkflowID != "w1" {
		t.Fatalf("reopened Get = %+v ok:%v err:%v", got, ok, err)
	}
}
