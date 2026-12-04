package daemon

import (
	"context"
	"encoding/json"
	"expvar"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

// drainPinChatServer is a minimal OpenAI-compatible server so the pins
// exercise the REAL production record path (Chat → recordUsageStore →
// RecordLLMCall), not a synthetic goroutine.
func drainPinChatServer() *httptest.Server {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		resp := map[string]any{
			"object": "chat.completion",
			"Model":  "test-model",
			"Choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": "ok",
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	return httptest.NewServer(handler)
}

// drainPinStore builds a store whose single pooled connection can be held
// so a RecordLLMCall insert deterministically blocks until released.
func drainPinStore(t *testing.T) *appmetrics.Store {
	t.Helper()
	s, err := appmetrics.NewStore(&appmetrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return s
}

// holdStoreInsert takes the store's only DB connection so any
// RecordLLMCall insert stalls until the returned rollback runs.
func holdStoreInsert(t *testing.T, s *appmetrics.Store) func() {
	t.Helper()
	txn, err := s.DB().Begin()
	if err != nil {
		t.Fatalf("begin write-hold txn: %v", err)
	}
	if _, err := txn.Exec(`CREATE TABLE IF NOT EXISTS drain_order_probe (id INTEGER)`); err != nil {
		t.Fatalf("write-hold txn probe: %v", err)
	}
	return func() { _ = txn.Rollback() }
}

func drainPinClient(t *testing.T, serverURL string, store *appmetrics.Store) *llm.Client {
	t.Helper()
	client := llm.NewClient(&llm.ModelConfig{
		BaseURL: serverURL + "/v1",
		ModelID: "test-model",
	})
	client.SetUsageStore(store)
	return client
}

func drainPinChat(t *testing.T, client *llm.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := client.Chat(ctx, []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}}); err != nil {
		t.Fatalf("Chat failed: %v", err)
	}
}

func drainPinRowCount(t *testing.T, s *appmetrics.Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM llm_calls`).Scan(&n); err != nil {
		if strings.Contains(err.Error(), "database is closed") {
			return -1
		}
		t.Fatalf("count llm_calls: %v", err)
	}
	return n
}

// TestShutdown_DrainRunsBeforeMetricsStoreClose (bughunt B-01 pin, issue
// #226): the usage-store drain must run BEFORE d.metricsStore.Close(), so
// an llm_calls record in flight when shutdown begins actually lands
// instead of failing against the closed DB.
//
// Shape (non-vacuous, full production path): a REAL Chat against a local
// httptest server completes while the store's only DB connection is held,
// so the llm_calls insert is provably still pending when the drain runs.
// The drain must wait; after release the row must land; only then may the
// store close — the exact order shutdown() must keep.
//
// Red-proof: the twin test below proves the pre-fix shape (Close before
// drain) loses the row, so this pin asserts a real distinction — reorder
// the shutdown block and the production sequence becomes the twin's
// sequence, whose failure mode is demonstrated live.
func TestShutdown_DrainRunsBeforeMetricsStoreClose(t *testing.T) {
	server := drainPinChatServer()
	defer server.Close()
	store := drainPinStore(t)

	client := drainPinClient(t, server.URL, store)
	drainPinChat(t, client) // completes; its record insert is stalled below

	release := holdStoreInsert(t, store)

	// Wait until the record goroutine is provably mid-insert.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client.UsageRecordsInFlightForTest() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Shutdown's FIRST step: the drain. Must wait while the insert is
	// stalled, and the row must land while the store is still OPEN.
	drainDone := make(chan struct{})
	drainCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() {
		client.DrainUsageStores(drainCtx)
		close(drainDone)
	}()
	select {
	case <-drainDone:
		t.Fatal("drain returned while a record was provably in flight")
	case <-time.After(150 * time.Millisecond):
	}
	release()
	select {
	case <-drainDone:
	case <-time.After(3 * time.Second):
		t.Fatal("drain never returned after the in-flight record landed")
	}

	if got := drainPinRowCount(t, store); got != 1 {
		t.Fatalf("llm_calls rows after drain-before-Close = %d, want 1", got)
	}

	// Shutdown's SECOND step: close. Only after the row landed.
	_ = store.Close()
}

// TestShutdown_ClosingWithInFlightRecordLosesRow is the B-01 red-proof
// twin: it demonstrates the pre-fix failure mode deterministically. With
// the drain AFTER Close (the pre-fix order), any record whose
// fire-and-forget goroutine reaches its insert after metricsStore.Close()
// fails with "sql: database is closed": the row is lost and the swallowed
// insert counter increments — nothing the subsequent drain waits for can
// recover it. This is the exact state every in-flight record was in when
// shutdown() closed the store before draining.
func TestShutdown_ClosingWithInFlightRecordLosesRow(t *testing.T) {
	server := drainPinChatServer()
	defer server.Close()
	store := drainPinStore(t)

	client := drainPinClient(t, server.URL, store)

	before := swallowedInsertFailures(t)

	// Pre-fix shape: Close FIRST, then let the record fire, then "drain".
	_ = store.Close()
	drainPinChat(t, client) // completes; its record goroutine hits the closed DB
	client.DrainUsageStores(context.Background())

	after := swallowedInsertFailures(t)
	if after != before+1 {
		t.Fatalf("swallowed llm_call insert failures = %d, want %d+1 (a post-close record must be provably LOST and counted)", after, before)
	}
}

// swallowedInsertFailures reads the metrics.llm_call_insert_failures
// expvar (B-08: exposed on LiveMetricsSnapshot; the expvar itself is the
// process-global source).
func swallowedInsertFailures(t *testing.T) int64 {
	t.Helper()
	v := expvar.Get("metrics.llm_call_insert_failures")
	if v == nil {
		t.Fatal("expvar metrics.llm_call_insert_failures not registered")
	}
	iv, ok := v.(*expvar.Int)
	if !ok {
		t.Fatalf("expvar metrics.llm_call_insert_failures is %T, want *expvar.Int", v)
	}
	return iv.Value()
}

// TestDrainLLMUsageStores_CoversAuxiliaryClients (bughunt B-03 pin):
// drainLLMUsageStores must fan out to auxiliary clients, not just the
// main client and the ProviderManager. An in-flight record on an
// AUXILIARY client must block the fan-out until it lands.
func TestDrainLLMUsageStores_CoversAuxiliaryClients(t *testing.T) {
	server := drainPinChatServer()
	defer server.Close()
	store := drainPinStore(t)
	defer func() { _ = store.Close() }()

	d := &Daemon{components: &Components{}}
	d.components.MetricsStore = store

	aux := drainPinClient(t, server.URL, store)
	d.components.ClassifierClient = aux // auxiliary slot under test

	main := drainPinClient(t, server.URL, store)
	d.components.LLMClient = main

	drainPinChat(t, aux)
	release := holdStoreInsert(t, store)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if aux.UsageRecordsInFlightForTest() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	drainDone := make(chan struct{})
	go func() {
		d.drainLLMUsageStores()
		close(drainDone)
	}()
	select {
	case <-drainDone:
		t.Fatal("drainLLMUsageStores returned while an AUXILIARY client record was provably in flight — auxiliary clients are excluded from the fan-out (B-03)")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case <-drainDone:
	case <-time.After(4 * time.Second):
		t.Fatal("drain never returned after the auxiliary record landed")
	}

	if got := drainPinRowCount(t, store); got != 1 {
		t.Fatalf("llm_calls rows after auxiliary drain = %d, want 1", got)
	}
}

// TestDrainUsageRecords_NoLateAddOrphan (bughunt B-06 pin): a record
// created DURING a drain must be captured by that drain — never orphaned
// past the Wait. A drain that is running while a second Chat completes
// must not return until BOTH rows landed.
func TestDrainUsageRecords_NoLateAddOrphan(t *testing.T) {
	server := drainPinChatServer()
	defer server.Close()
	store := drainPinStore(t)
	defer func() { _ = store.Close() }()

	client := drainPinClient(t, server.URL, store)

	// Record 1: in flight, stalled.
	drainPinChat(t, client)
	release1 := holdStoreInsert(t, store)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client.UsageRecordsInFlightForTest() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	drainDone := make(chan struct{})
	go func() {
		client.DrainUsageStores(context.Background())
		close(drainDone)
	}()
	time.Sleep(100 * time.Millisecond) // the drain is now waiting on record 1

	// Late record 2, created WHILE the drain is running (queues behind
	// record 1's stall on the single pooled connection).
	drainPinChat(t, client)

	time.Sleep(100 * time.Millisecond)
	select {
	case <-drainDone:
		t.Fatal("drain returned while the late-created record was still tracked (B-06 orphan shape)")
	default:
	}
	release1()
	select {
	case <-drainDone:
	case <-time.After(4 * time.Second):
		t.Fatal("drain never returned after both records landed")
	}

	if got := drainPinRowCount(t, store); got != 2 {
		t.Fatalf("llm_calls rows = %d, want 2 (late-created record was orphaned)", got)
	}
}

// TestDrainConcurrentAddsNeverPanic hammers the Add-vs-Wait boundary:
// with the pre-fix shape (raw Add on the request goroutine vs Wait on
// the drain goroutine) this window can panic with "sync: negative
// WaitGroup counter" / misuse; with the usageWaitMu gate it cannot. Run
// under -race in CI.
func TestDrainConcurrentAddsNeverPanic(t *testing.T) {
	server := drainPinChatServer()
	defer server.Close()
	store := drainPinStore(t)
	defer func() { _ = store.Close() }()

	client := drainPinClient(t, server.URL, store)

	var stop atomic.Bool
	worker := func() {
		for !stop.Load() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = client.Chat(ctx, []llm.ChatMessage{{Role: llm.RoleUser, Content: "hi"}})
			cancel()
		}
	}
	for i := 0; i < 3; i++ {
		go worker()
	}
	deadline := time.Now().Add(1200 * time.Millisecond)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		client.DrainUsageStores(ctx)
		cancel()
	}
	stop.Store(true)
	client.DrainUsageStores(context.Background())
}

// TestDrainLLMUsageStores_CoversVoiceSupervisorClient (R2-2 pin, bughunt
// 2026-12-04 regression review): the DEDICATED voice-supervisor chatter
// client (resolved at wire time when voice.supervisor_model is set) must
// be part of the shutdown fan-out. Drop the voiceSupervisorClient entry
// from drainLLMUsageStores and this pin fails: an in-flight
// supervisor-verdict llm_calls row on that client would be dropped.
func TestDrainLLMUsageStores_CoversVoiceSupervisorClient(t *testing.T) {
	server := drainPinChatServer()
	defer server.Close()
	store := drainPinStore(t)
	defer func() { _ = store.Close() }()

	sup := drainPinClient(t, server.URL, store)

	w := &VoiceWiring{SupervisorClient: sup}
	d := &Daemon{components: &Components{Voice: w}}
	d.components.MetricsStore = store

	drainPinChat(t, sup)
	release := holdStoreInsert(t, store)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sup.UsageRecordsInFlightForTest() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	drainDone := make(chan struct{})
	go func() {
		d.drainLLMUsageStores()
		close(drainDone)
	}()
	select {
	case <-drainDone:
		t.Fatal("drainLLMUsageStores returned while the voice-supervisor client record was in flight - the dedicated client is excluded from the fan-out (R2-2)")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case <-drainDone:
	case <-time.After(4 * time.Second):
		t.Fatal("drain never returned after the voice-supervisor record landed")
	}

	if got := drainPinRowCount(t, store); got != 1 {
		t.Fatalf("want exactly 1 llm_calls row after the drain, got %d", got)
	}
}
