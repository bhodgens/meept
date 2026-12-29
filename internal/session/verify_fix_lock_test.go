package session

// Pins L-3: the C-F2 repair engine writes sessions.db through the store
// handle, so it must take the store's write mutex like every other store
// write. The test holds the write lock and asserts a repair run cannot
// complete while it is held (i.e. the repair pass really acquires it).

import (
	"context"
	"testing"
	"time"
)

func TestVerifyAndFixTakesStoreWriteLock(t *testing.T) {
	store := newVerifyFixTestStore(t)
	sessID, _ := verifyFixCleanSession(t, store, "verify-lock")
	// A real finding so the repair pass has rows to rewrite.
	verifyFixSeedNoFK(t, store, sessID, int64(987654321), "broken parent")

	store.mu.Lock()
	done := make(chan error, 1)
	go func() {
		_, _, err := VerifyAndFix(context.Background(), store, VerifyOptions{IncludeWarnings: true})
		done <- err
	}()

	select {
	case err := <-done:
		store.mu.Unlock()
		t.Fatalf("VerifyAndFix completed while the store write mutex was held (err=%v); the repair pass writes sessions.db without the store mutex (L-3)", err)
	case <-time.After(300 * time.Millisecond):
	}

	// The repair run is parked on the write lock; releasing it must let the
	// run finish (proves the block was the mutex, not a deadlock elsewhere).
	store.mu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("VerifyAndFix after unlock: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("VerifyAndFix never completed after the write lock was released")
	}
}
