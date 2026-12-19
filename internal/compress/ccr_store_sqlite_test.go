package compress

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Test-backfill for internal/compress/ccr_store_sqlite.go (leaf 06, plan
// 20261218-review-hardening). Covers: NewCCRStore round-trip, Store
// expires_at persistence, cleanupExpired TTL sweep (deletes-only-expired),
// Retrieve unexpired-only, close+reopen persistence, and a concurrency
// smoke (run with -race). In-package so cleanupExpired and the raw db
// handle are reachable.

// newTestCCRStore opens a store on a fresh path under the test temp dir.
func newTestCCRStore(t *testing.T, name string, defaultTTL time.Duration) (*sqliteStore, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), name)
	store, err := NewCCRStore(CCRStoreConfig{
		DatabasePath: dbPath,
		DefaultTTL:   Duration{defaultTTL},
	})
	if err != nil {
		t.Fatalf("NewCCRStore(%s): %v", dbPath, err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, dbPath
}

// rawExpiresAt reads the expires_at column straight from the table,
// bypassing Retrieve's expiry filter.
func rawExpiresAt(t *testing.T, db *sql.DB, hash string) string {
	t.Helper()
	var got string
	err := db.QueryRow(`SELECT expires_at FROM ccr_entries WHERE hash = ?`, hash).Scan(&got)
	if err != nil {
		t.Fatalf("raw read of expires_at for %s: %v", hash, err)
	}
	return got
}

func TestCCRStore_RoundTrip(t *testing.T) {
	store, _ := newTestCCRStore(t, "roundtrip.db", time.Hour)
	ctx := context.Background()

	entry := CCREntry{
		OriginalContent:   "the quick brown fox payload",
		CompressedContent: "<<ccr:…>>",
		OriginalTokens:    42,
		CompressedTokens:  7,
		Strategy:          StrategyCode,
		ToolName:          "read_file",
	}
	hash, err := store.Store(ctx, entry)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}

	// Content-addressed: hash must equal ContentHash(original).
	if want := ContentHash(entry.OriginalContent); hash != want {
		t.Fatalf("Store hash = %q, want content hash %q", hash, want)
	}

	got, err := store.Retrieve(ctx, hash)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if got == nil {
		t.Fatalf("Retrieve(%s) = nil, want the stored entry", hash)
	}
	if got.OriginalContent != entry.OriginalContent {
		t.Errorf("OriginalContent round-trip = %q, want %q", got.OriginalContent, entry.OriginalContent)
	}
	if got.CompressedContent != entry.CompressedContent {
		t.Errorf("CompressedContent round-trip = %q, want %q", got.CompressedContent, entry.CompressedContent)
	}
	if got.OriginalTokens != 42 || got.CompressedTokens != 7 {
		t.Errorf("token round-trip = (%d,%d), want (42,7)", got.OriginalTokens, got.CompressedTokens)
	}
	if got.Strategy != StrategyCode {
		t.Errorf("Strategy round-trip = %q, want %q", got.Strategy, StrategyCode)
	}
	if got.ToolName != "read_file" {
		t.Errorf("ToolName round-trip = %q, want %q", got.ToolName, "read_file")
	}
	if got.ExpiresAt.Before(time.Now()) {
		t.Errorf("ExpiresAt = %v, want a future time", got.ExpiresAt)
	}

	// Retrieval count increments on a hit.
	if _, err := store.Retrieve(ctx, hash); err != nil {
		t.Fatalf("second Retrieve: %v", err)
	}
	if st := store.Stats(); st.EntryCount != 1 || st.TotalRetrievals != 2 {
		t.Errorf("Stats = (entries %d, retrievals %d), want (1, 2)", st.EntryCount, st.TotalRetrievals)
	}

	// Same content re-stored yields the same hash (content-addressed store).
	hash2, err := store.Store(ctx, entry)
	if err != nil {
		t.Fatalf("re-Store: %v", err)
	}
	if hash2 != hash {
		t.Errorf("re-Store hash = %q, want %q", hash2, hash)
	}
}

func TestCCRStore_ExpiresAtPersistence(t *testing.T) {
	store, _ := newTestCCRStore(t, "expiry.db", 90*time.Second)
	ctx := context.Background()

	// Explicit ExpiresAt must land in the row verbatim (RFC3339).
	explicit := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	explicitHash, err := store.Store(ctx, CCREntry{
		OriginalContent: "explicit expiry payload",
		ExpiresAt:       explicit,
	})
	if err != nil {
		t.Fatalf("Store(explicit): %v", err)
	}
	if got := rawExpiresAt(t, store.db, explicitHash); got != explicit.Format(time.RFC3339) {
		t.Errorf("stored expires_at = %q, want %q", got, explicit.Format(time.RFC3339))
	}

	// TTL=0 must fall back to config DefaultTTL: expires_at ≈ now+90s.
	defaultHash, err := store.Store(ctx, CCREntry{OriginalContent: "default ttl payload"})
	if err != nil {
		t.Fatalf("Store(default): %v", err)
	}
	raw := rawExpiresAt(t, store.db, defaultHash)
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatalf("parse stored expires_at %q: %v", raw, err)
	}
	delta := time.Until(parsed)
	if delta < 80*time.Second || delta > 100*time.Second {
		t.Errorf("DefaultTTL expiry = %v (%q), want ~90s from now", parsed.Format(time.RFC3339), raw)
	}
}

func TestCCRStore_CleanupDeletesOnlyExpired(t *testing.T) {
	store, _ := newTestCCRStore(t, "cleanup.db", time.Hour)
	ctx := context.Background()

	expiredHash, err := store.Store(ctx, CCREntry{
		OriginalContent: "already expired",
		ExpiresAt:       time.Now().Add(-1 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Store(expired): %v", err)
	}
	aliveHash, err := store.Store(ctx, CCREntry{
		OriginalContent: "still alive",
		ExpiresAt:       time.Now().Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Store(alive): %v", err)
	}
	boundaryHash, err := store.Store(ctx, CCREntry{
		OriginalContent: "barely alive",
		ExpiresAt:       time.Now().Add(1 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Store(boundary): %v", err)
	}

	// ExpiredCount is reported before the sweep.
	if st := store.Stats(); st.ExpiredCount != 1 {
		t.Fatalf("Stats.ExpiredCount = %d before cleanup, want 1", st.ExpiredCount)
	}

	store.cleanupExpired()

	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM ccr_entries`).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 2 {
		t.Errorf("rows after cleanupExpired = %d, want 2 (only the expired row removed)", count)
	}
	var remaining int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM ccr_entries WHERE hash = ?`, expiredHash).Scan(&remaining); err != nil {
		t.Fatalf("count expired row: %v", err)
	}
	if remaining != 0 {
		t.Errorf("expired hash %s still in table after cleanup", expiredHash)
	}
	for _, h := range []string{aliveHash, boundaryHash} {
		var kept int
		if err := store.db.QueryRow(`SELECT COUNT(*) FROM ccr_entries WHERE hash = ?`, h).Scan(&kept); err != nil {
			t.Fatalf("count kept row: %v", err)
		}
		if kept != 1 {
			t.Errorf("unexpired hash %s deleted by cleanup (sweep deletes too much)", h)
		}
	}
}

func TestCCRStore_RetrieveUnexpiredOnly(t *testing.T) {
	store, _ := newTestCCRStore(t, "unexpired.db", time.Hour)
	ctx := context.Background()

	expiredHash, err := store.Store(ctx, CCREntry{
		OriginalContent: "expired but present",
		ExpiresAt:       time.Now().Add(-1 * time.Minute),
	})
	if err != nil {
		t.Fatalf("Store(expired): %v", err)
	}
	// Row exists physically; Retrieve must still miss it.
	var raw int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM ccr_entries WHERE hash = ?`, expiredHash).Scan(&raw); err != nil {
		t.Fatalf("raw count: %v", err)
	}
	if raw != 1 {
		t.Fatalf("expired row missing from table, test setup broken")
	}

	got, err := store.Retrieve(ctx, expiredHash)
	if err != nil {
		t.Fatalf("Retrieve(expired): %v", err)
	}
	if got != nil {
		t.Errorf("Retrieve(expired %s) = %+v, want nil (expired entries must not surface)", expiredHash, got)
	}
	if store.Exists(ctx, expiredHash) {
		t.Errorf("Exists(expired %s) = true, want false", expiredHash)
	}

	aliveHash, err := store.Store(ctx, CCREntry{
		OriginalContent: "fresh entry",
		ExpiresAt:       time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("Store(alive): %v", err)
	}
	got, err = store.Retrieve(ctx, aliveHash)
	if err != nil {
		t.Fatalf("Retrieve(alive): %v", err)
	}
	if got == nil {
		t.Errorf("Retrieve(alive %s) = nil, want the unexpired entry", aliveHash)
	}

	// Unknown hash is a clean miss, not an error.
	miss, err := store.Retrieve(ctx, "0000000000000000000000ff")
	if err != nil || miss != nil {
		t.Errorf("Retrieve(unknown) = (%v, %v), want (nil, nil)", miss, err)
	}
}

func TestCCRStore_ReopenPersistence(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "reopen.db")
	ctx := context.Background()

	store, err := NewCCRStore(CCRStoreConfig{DatabasePath: dbPath, DefaultTTL: Duration{48 * time.Hour}})
	if err != nil {
		t.Fatalf("first NewCCRStore: %v", err)
	}
	hash, err := store.Store(ctx, CCREntry{
		OriginalContent:   "survives reopen",
		CompressedContent: "<<ccr>>survives reopen",
		Strategy:          StrategyLog,
		ExpiresAt:         time.Now().Add(48 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := NewCCRStore(CCRStoreConfig{DatabasePath: dbPath, DefaultTTL: Duration{48 * time.Hour}})
	if err != nil {
		t.Fatalf("reopen NewCCRStore: %v", err)
	}
	defer reopened.Close()

	got, err := reopened.Retrieve(ctx, hash)
	if err != nil {
		t.Fatalf("Retrieve after reopen: %v", err)
	}
	if got == nil {
		t.Fatalf("Retrieve(%s) after reopen = nil, want the row written before Close", hash)
	}
	if got.OriginalContent != "survives reopen" {
		t.Errorf("OriginalContent after reopen = %q, want %q", got.OriginalContent, "survives reopen")
	}
	if !reopened.Exists(ctx, hash) {
		t.Errorf("Exists after reopen = false, want true")
	}
}

func TestCCRStore_ConcurrentStoreRetrieve(t *testing.T) {
	store, _ := newTestCCRStore(t, "concurrent.db", time.Hour)
	ctx := context.Background()

	const goroutines = 8
	const distinct = 4

	var wg sync.WaitGroup
	errCh := make(chan error, goroutines)
	for i := range goroutines {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Each payload is stored by two goroutines (i and i+distinct),
			// forcing concurrent same-hash upserts through ON CONFLICT.
			content := fmt.Sprintf("concurrent payload %d", i%distinct)
			h, err := store.Store(ctx, CCREntry{OriginalContent: content})
			if err != nil {
				errCh <- fmt.Errorf("goroutine %d Store: %w", i, err)
				return
			}
			got, err := store.Retrieve(ctx, h)
			if err != nil {
				errCh <- fmt.Errorf("goroutine %d Retrieve: %w", i, err)
				return
			}
			if got == nil || got.OriginalContent != content {
				errCh <- fmt.Errorf("goroutine %d Retrieve(%s) = %v, want content %q", i, h, got, content)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent op: %v", err)
	}

	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM ccr_entries`).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != distinct {
		t.Errorf("rows after concurrent stores = %d, want %d (content-addressed upsert must collapse duplicates)", count, distinct)
	}
}
