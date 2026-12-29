package session

// Branch 07 test gate (00T-lifecycle-tests.md): durable turn leases contract
// C-G2 / master GC9.
//
// RED intent: session_turn_leases, ErrLeaseHeld, (*SQLiteStore).AcquireLease,
// RenewLease and LeaseHeldBy are planned symbols that do not exist yet
// (compile RED). Assertions encode C-G2 once they land:
//   CREATE TABLE session_turn_leases (
//     session_id TEXT NOT NULL, kind TEXT NOT NULL,  -- turn|compaction
//     holder TEXT NOT NULL, acquired_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
//     PRIMARY KEY(session_id, kind));
//   AcquireLease(ctx, sessionID, kind, holder string, ttl time.Duration) (ReleaseFunc, error)
//   RenewLease(ctx, sessionID, kind, holder string, ttl time.Duration) error
//   LeaseHeldBy(ctx, sessionID, kind string) (holder string, expiresAt time.Time, ok bool, err error)
//   ErrLeaseHeld{Holder, ExpiresAt} when an unexpired lease is held.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestGateLeaseSchema pins the session_turn_leases table shape from C-G2.
func TestGateLeaseSchema(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()

	cols := sfLifeTableInfo(t, store, "session_turn_leases")
	if len(cols) == 0 {
		t.Fatalf("RED: session_turn_leases table missing (C-G2)")
	}
	for _, name := range []string{"session_id", "kind", "holder", "acquired_at", "expires_at"} {
		col, ok := cols[name]
		if !ok {
			t.Errorf("session_turn_leases missing column %q", name)
			continue
		}
		if col.notNull != 1 {
			t.Errorf("session_turn_leases.%s NOT NULL = %d, want 1", name, col.notNull)
		}
	}
	for _, tsCol := range []string{"acquired_at", "expires_at"} {
		if col, ok := cols[tsCol]; ok {
			typ := col.typ
			if typ != "INTEGER" && typ != "INT" {
				t.Errorf("session_turn_leases.%s type = %q, want INTEGER epoch seconds", tsCol, typ)
			}
		}
	}
	if col, ok := cols["session_id"]; ok && col.pk == 0 {
		t.Errorf("session_turn_leases.session_id is not part of the PRIMARY KEY")
	}
	if col, ok := cols["kind"]; ok && col.pk == 0 {
		t.Errorf("session_turn_leases.kind is not part of the PRIMARY KEY")
	}
	if col, ok := cols["holder"]; ok && col.pk != 0 {
		t.Errorf("session_turn_leases.holder unexpectedly part of the PRIMARY KEY")
	}
	pkCols := 0
	for _, col := range cols {
		if col.pk != 0 {
			pkCols++
		}
	}
	if pkCols != 2 {
		t.Errorf("session_turn_leases PRIMARY KEY columns = %d, want 2 (session_id, kind)", pkCols)
	}
}

// TestGateLeaseAcquireConflict pins fail-fast second acquisition with
// ErrLeaseHeld{holder, expiresAt}, kind independence, and LeaseHeldBy.
func TestGateLeaseAcquireConflict(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	sess := sfLifeCreateSession(t, store, "lease-conflict")

	if holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn"); err != nil {
		t.Fatalf("LeaseHeldBy (unheld): %v", err)
	} else if ok || holder != "" {
		t.Errorf("LeaseHeldBy (unheld) = (%q, ok=%v), want (\"\", false)", holder, ok)
	}

	before := time.Now()
	relFirst, err := store.AcquireLease(ctx, sess.ID, "turn", "4242:inst-a", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(first): %v", err)
	}
	defer relFirst()

	holder, expiresAt, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn")
	if err != nil {
		t.Fatalf("LeaseHeldBy (held): %v", err)
	}
	if !ok {
		t.Fatalf("LeaseHeldBy after AcquireLease: ok = false, want true")
	}
	if holder != "4242:inst-a" {
		t.Errorf("LeaseHeldBy holder = %q, want 4242:inst-a", holder)
	}
	if !expiresAt.After(before) {
		t.Errorf("LeaseHeldBy expiresAt = %v, want after %v", expiresAt, before)
	}
	if expiresAt.After(before.Add(8 * time.Second)) {
		t.Errorf("LeaseHeldBy expiresAt = %v, want within ttl window of %v", expiresAt, before)
	}

	_, err = store.AcquireLease(ctx, sess.ID, "turn", "9999:inst-b", 5*time.Second)
	if err == nil {
		t.Fatalf("second AcquireLease on held lease succeeded, want ErrLeaseHeld")
	}
	var held *ErrLeaseHeld
	if !errors.As(err, &held) {
		t.Fatalf("second AcquireLease error = %v (%T), want *ErrLeaseHeld", err, err)
	}
	if held.Holder != "4242:inst-a" {
		t.Errorf("ErrLeaseHeld.Holder = %q, want 4242:inst-a", held.Holder)
	}
	if held.ExpiresAt.IsZero() {
		t.Errorf("ErrLeaseHeld.ExpiresAt = zero, want the held lease expiry")
	}

	// A different kind on the same session is an independent lease row.
	relCompaction, err := store.AcquireLease(ctx, sess.ID, "compaction", "4242:inst-a", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(kind=compaction) while turn held: %v", err)
	}
	defer relCompaction()
	if h, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn"); err != nil || !ok || h != "4242:inst-a" {
		t.Errorf("turn lease disturbed by compaction lease: holder=%q ok=%v err=%v", h, ok, err)
	}

	relCompaction()
	relFirst()
	if holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn"); err != nil {
		t.Fatalf("LeaseHeldBy after release: %v", err)
	} else if ok {
		t.Errorf("LeaseHeldBy after release = (%q, ok=true), want not held", holder)
	}
}

// TestGateLeaseExpiryReclaim pins atomic reclaim of an expired lease and that
// the previous holder's release closure becomes a no-op.
func TestGateLeaseExpiryReclaim(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	sess := sfLifeCreateSession(t, store, "lease-expiry")

	relOld, err := store.AcquireLease(ctx, sess.ID, "turn", "1111:inst-old", 30*time.Millisecond)
	if err != nil {
		t.Fatalf("AcquireLease(old): %v", err)
	}
	time.Sleep(150 * time.Millisecond)

	relNew, err := store.AcquireLease(ctx, sess.ID, "turn", "2222:inst-new", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(new) after expiry: %v", err)
	}
	defer relNew()

	// The stale release closure must not drop the new holder's lease.
	relOld()
	holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn")
	if err != nil {
		t.Fatalf("LeaseHeldBy after stale release: %v", err)
	}
	if !ok || holder != "2222:inst-new" {
		t.Errorf("LeaseHeldBy after stale release = (%q, ok=%v), want (2222:inst-new, true)", holder, ok)
	}

	relNew()
	if _, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn"); err != nil {
		t.Fatalf("LeaseHeldBy after new release: %v", err)
	} else if ok {
		t.Errorf("LeaseHeldBy after new release: ok = true, want false")
	}
}

// TestGateLeaseReleaseIdempotent pins that a release closure can be called
// repeatedly without error/panic and never removes another holder's lease.
func TestGateLeaseReleaseIdempotent(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	sess := sfLifeCreateSession(t, store, "lease-release-idem")

	relA, err := store.AcquireLease(ctx, sess.ID, "turn", "1111:inst-a", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(A): %v", err)
	}
	relA()
	relA() // must be a safe no-op

	if _, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn"); err != nil {
		t.Fatalf("LeaseHeldBy after double release: %v", err)
	} else if ok {
		t.Errorf("lease still held after release closure")
	}

	relB, err := store.AcquireLease(ctx, sess.ID, "turn", "2222:inst-b", 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(B): %v", err)
	}
	defer relB()
	relA() // stale closure from A must NOT release B

	holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn")
	if err != nil {
		t.Fatalf("LeaseHeldBy after stale relA: %v", err)
	}
	if !ok || holder != "2222:inst-b" {
		t.Errorf("LeaseHeldBy after stale relA = (%q, ok=%v), want (2222:inst-b, true)", holder, ok)
	}
}

// TestGateLeaseRenew pins holder-checked renewal extending expires_at and
// renew failures for a wrong holder or a released lease.
func TestGateLeaseRenew(t *testing.T) {
	store := sfLifeNewStore(t)
	defer store.Close()
	ctx := context.Background()
	sess := sfLifeCreateSession(t, store, "lease-renew")

	rel, err := store.AcquireLease(ctx, sess.ID, "turn", "5555:inst-a", 2*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease: %v", err)
	}
	_, exp1, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn")
	if err != nil || !ok {
		t.Fatalf("LeaseHeldBy after acquire: ok=%v err=%v", ok, err)
	}

	time.Sleep(25 * time.Millisecond)
	if err := store.RenewLease(ctx, sess.ID, "turn", "5555:inst-a", 30*time.Second); err != nil {
		t.Fatalf("RenewLease(holder): %v", err)
	}
	_, exp2, ok, err := store.LeaseHeldBy(ctx, sess.ID, "turn")
	if err != nil || !ok {
		t.Fatalf("LeaseHeldBy after renew: ok=%v err=%v", ok, err)
	}
	if !exp2.After(exp1) {
		t.Errorf("expires_at after RenewLease = %v, want after %v", exp2, exp1)
	}

	if err := store.RenewLease(ctx, sess.ID, "turn", "9999:wrong", 5*time.Second); err == nil {
		t.Errorf("RenewLease(wrong holder) = nil, want error")
	}
	if holder, _, ok, _ := store.LeaseHeldBy(ctx, sess.ID, "turn"); !ok || holder != "5555:inst-a" {
		t.Errorf("wrong-holder renew altered lease: holder=%q ok=%v", holder, ok)
	}

	rel()
	if err := store.RenewLease(ctx, sess.ID, "turn", "5555:inst-a", 5*time.Second); err == nil {
		t.Errorf("RenewLease after release = nil, want error")
	}
}
