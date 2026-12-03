package llm

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

func newDrainTestStore(t *testing.T) *appmetrics.Store {
	t.Helper()
	s, err := appmetrics.NewStore(&appmetrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func usageRowCount(t *testing.T, s *appmetrics.Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM llm_calls`).Scan(&n); err != nil {
		t.Fatalf("count llm_calls: %v", err)
	}
	return n
}

// holdStoreWrite takes the store's single pooled connection (SQLite is
// SetMaxOpenConns(1)) so any RecordLLMCall insert deterministically blocks
// until the returned rollback func runs.
func holdStoreWrite(t *testing.T, s *appmetrics.Store) func() {
	t.Helper()
	txn, err := s.DB().Begin()
	if err != nil {
		t.Fatalf("begin write-hold txn: %v", err)
	}
	if _, err := txn.Exec(`CREATE TABLE IF NOT EXISTS drain_probe (id INTEGER)`); err != nil {
		t.Fatalf("write-hold txn probe: %v", err)
	}
	return func() { _ = txn.Rollback() }
}

// TestDrainUsageStores_LandsInFlightRow (issue #226 pin a): the drain must
// actually WAIT for an in-flight recordUsageStore goroutine and the row
// must land. Deterministic non-vacuous shape: the store's only DB
// connection is held (insert stalls), the record goroutine is spawned and
// provably blocked, THEN the drain starts — it must NOT return while the
// insert is stalled, and after the stall releases the row must exist.
//
// Red-proof: with the drain removed (or the usageWG tracking reverted to a
// plain fire-and-forget goroutine), DrainUsageStores returns instantly at
// the wait assertion below and this test fails. On the daemon Stop path
// the same shape means metrics.db closes while the goroutine is still
// mid-write: the insert fails ("sql: database is closed"), the row never
// lands, and only the swallowed-insert counter would notice.
func TestDrainUsageStores_LandsInFlightRow(t *testing.T) {
	store := newDrainTestStore(t)
	release := holdStoreWrite(t, store)

	client := NewClient(&ModelConfig{BaseURL: "http://localhost", ModelID: "m", ProviderID: "prov-drain"})
	client.SetUsageStore(store)

	// Fire the exact production path: the async ledger-write goroutine.
	client.recordUsageStore("prov-drain", "m", "coder", "sess-1",
		TokenUsage{PromptTokens: 10, CompletionTokens: 2}, false, "", 42, nil, nil)

	// Give the goroutine time to reach the (stalled) insert.
	time.Sleep(150 * time.Millisecond)

	// The drain must still be WAITING while the insert is stalled.
	drainDone := make(chan struct{})
	drainCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		client.DrainUsageStores(drainCtx)
		close(drainDone)
	}()
	select {
	case <-drainDone:
		t.Fatal("drain returned while a record was provably in flight; the WaitGroup tracking is dead")
	case <-time.After(150 * time.Millisecond):
		// good: still waiting on the stalled in-flight record
	}

	// Release the stall: the insert completes, the goroutine exits, the
	// drain observes it and returns.
	release()
	select {
	case <-drainDone:
	case <-time.After(3 * time.Second):
		t.Fatal("drain never returned after the in-flight record landed")
	}

	if got := usageRowCount(t, store); got != 1 {
		t.Fatalf("llm_calls rows after drain = %d, want 1 (in-flight record was dropped)", got)
	}
}

// TestDrainUsageStores_RespectsCeiling (issue #226 pin b): a record whose
// insert stalls FOREVER must not hang the drain — it returns at/below the
// ceiling (the 2s shutdown budget style).
func TestDrainUsageStores_RespectsCeiling(t *testing.T) {
	store := newDrainTestStore(t)
	release := holdStoreWrite(t, store)
	defer release()

	client := NewClient(&ModelConfig{BaseURL: "http://localhost", ModelID: "m", ProviderID: "prov-drain"})
	client.SetUsageStore(store)

	client.recordUsageStore("prov-drain", "m", "coder", "sess-1",
		TokenUsage{PromptTokens: 10, CompletionTokens: 2}, false, "", 42, nil, nil)
	time.Sleep(100 * time.Millisecond) // let the goroutine reach the stalled insert

	ceiling := 300 * time.Millisecond
	start := time.Now()
	drainCtx, cancel := context.WithTimeout(context.Background(), ceiling)
	client.DrainUsageStores(drainCtx)
	cancel()
	elapsed := time.Since(start)

	if elapsed < ceiling-100*time.Millisecond {
		t.Fatalf("drain returned after %v — before the ceiling %v expired; it should have been waiting on the stalled record", elapsed, ceiling)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("drain took %v; ceiling not respected (want ~%v)", elapsed, ceiling)
	}
}

// TestDrainUsageStores_NilAndEmptyAreCheap: nil receiver and a client with
// nothing in flight return immediately (no panic).
func TestDrainUsageStores_NilAndEmptyAreCheap(t *testing.T) {
	var nilClient *Client
	nilClient.DrainUsageStores(context.Background())

	client := NewClient(&ModelConfig{BaseURL: "http://localhost", ModelID: "m"})
	start := time.Now()
	client.DrainUsageStores(context.Background())
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("idle drain took %v, want ~instant", time.Since(start))
	}
}

// TestDrainUsageStores_UsageStoreDrainerInterface: the seam the daemon Stop
// path type-asserts exists and every ledger-writing client satisfies it.
func TestDrainUsageStores_UsageStoreDrainerInterface(t *testing.T) {
	var d UsageStoreDrainer
	d = NewClient(&ModelConfig{BaseURL: "http://localhost", ModelID: "m"})
	d.DrainUsageStores(context.Background())
	d = NewAnthropicClient(&ModelConfig{BaseURL: "http://localhost", ModelID: "m"})
	d.DrainUsageStores(context.Background())
	d = NewCodexClient(&ModelConfig{BaseURL: "http://localhost", ModelID: "m"})
	d.DrainUsageStores(context.Background())
}

// TestProviderManager_DrainUsageStores: the PM fan-out drains every managed
// chatter and is nil-safe / empty-safe.
func TestProviderManager_DrainUsageStores(t *testing.T) {
	var nilPM *ProviderManager
	nilPM.DrainUsageStores(context.Background()) // must not panic

	store := newDrainTestStore(t)
	pm := NewProviderManager(ProviderManagerConfig{
		Providers: []*ModelConfig{
			{BaseURL: "http://localhost", ModelID: "m1", ProviderID: "prov-drain"},
		},
	})
	pm.SetUsageStore(store)

	release := holdStoreWrite(t, store)
	pm.usageStore = store
	// Fire a record through the first managed OpenAI-compatible chatter.
	pm.mu.RLock()
	var chat Chatter
	if len(pm.providers) > 0 {
		chat = pm.providers[0].Chatter
	}
	pm.mu.RUnlock()
	c, ok := chat.(*Client)
	if !ok || c == nil {
		t.Fatalf("managed chatter is %T, want *Client", chat)
	}
	c.recordUsageStore("prov-drain", "m1", "coder", "sess-1",
		TokenUsage{PromptTokens: 1, CompletionTokens: 1}, false, "", 1, nil, nil)
	time.Sleep(100 * time.Millisecond)

	done := make(chan struct{})
	drainCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		pm.DrainUsageStores(drainCtx)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("PM drain returned while a managed chatter's record was in flight")
	case <-time.After(150 * time.Millisecond):
	}
	release()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("PM drain never returned after the record landed")
	}
	if got := usageRowCount(t, store); got != 1 {
		t.Fatalf("llm_calls rows after PM drain = %d, want 1", got)
	}
}

// silence unused-helper lint if sync drifts out of use in future edits
var _ = sync.Mutex{}
