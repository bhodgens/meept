package archive_test

// G-03 semantic pins for the durable-lease forwards on ArchivedStore:
// turn/compaction leases work through the facade (the production default
// store) for hot sessions and for archive-resident ids under AutoThaw (thawed
// then leased, R3-03), and refuse archive-resident ids with
// ErrArchivedReadOnly when AutoThaw is off.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
)

func TestFacadeLeaseForwardsToHot(t *testing.T) {
	f := sfAgingNewFixture(t)
	hotID := f.seed("facade-lease-hot", false, time.Now().UTC())
	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	ctx := context.Background()
	rel, err := fs.AcquireLease(ctx, hotID, session.LeaseKindTurn, "holder-a", time.Minute)
	if err != nil {
		t.Fatalf("facade.AcquireLease(hot): %v", err)
	}
	holder, _, ok, err := fs.LeaseHeldBy(ctx, hotID, session.LeaseKindTurn)
	if err != nil || !ok || holder != "holder-a" {
		t.Fatalf("facade.LeaseHeldBy = (%q, %v, %v), want holder-a held", holder, ok, err)
	}
	if err := fs.RenewLease(ctx, hotID, session.LeaseKindTurn, "holder-a", time.Minute); err != nil {
		t.Fatalf("facade.RenewLease: %v", err)
	}
	var held *session.ErrLeaseHeld
	if _, err := fs.AcquireLease(ctx, hotID, session.LeaseKindTurn, "holder-b", time.Minute); !errors.As(err, &held) {
		t.Fatalf("second holder AcquireLease = %v, want *ErrLeaseHeld", err)
	}
	rel()
	if _, _, ok, err := fs.LeaseHeldBy(ctx, hotID, session.LeaseKindTurn); err != nil || ok {
		t.Fatalf("after release LeaseHeldBy = (held=%v, err=%v), want not held", ok, err)
	}

	crel, err := fs.AcquireCompactionLease(ctx, hotID, "holder-a", time.Minute)
	if err != nil {
		t.Fatalf("facade.AcquireCompactionLease(hot): %v", err)
	}
	crel()
}

// TestFacadeLeaseRefusesArchivedID pins the AutoThaw-off half: with auto_thaw
// disabled an archive-resident id stays refused with ErrArchivedReadOnly on
// every lease capability (no lock row for a dead snapshot).
func TestFacadeLeaseRefusesArchivedID(t *testing.T) {
	f := sfAgingNewFixture(t)
	old := time.Now().UTC().Add(-200 * sfAgingDay)
	archivedID := f.seed("facade-lease-archived", true, old, "archived content")
	if rep := f.rollAll(); !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}
	fs := sfAgingFacade(f, archive.Options{AutoThaw: false})

	ctx := context.Background()
	if _, err := fs.AcquireLease(ctx, archivedID, session.LeaseKindTurn, "holder-a", time.Minute); !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("AcquireLease(archived, auto_thaw=false) err = %v, want ErrArchivedReadOnly", err)
	}
	if _, _, _, err := fs.LeaseHeldBy(ctx, archivedID, session.LeaseKindTurn); !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("LeaseHeldBy(archived, auto_thaw=false) err = %v, want ErrArchivedReadOnly", err)
	}
	if err := fs.RenewLease(ctx, archivedID, session.LeaseKindTurn, "holder-a", time.Minute); !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("RenewLease(archived, auto_thaw=false) err = %v, want ErrArchivedReadOnly", err)
	}
	if _, err := fs.AcquireCompactionLease(ctx, archivedID, "holder-a", time.Minute); !errors.Is(err, archive.ErrArchivedReadOnly) {
		t.Errorf("AcquireCompactionLease(archived, auto_thaw=false) err = %v, want ErrArchivedReadOnly", err)
	}
}

// TestFacadeLeaseAutoThawsArchivedID pins R3-03: with auto_thaw=true (the
// default) a lease on an archive-resident id thaws the session into hot first
// and then acquires the real lease on that row, so the first turn/resume on an
// archived session is leased instead of warning and running unleased. The
// single-holder guard holds on the thawed row and the lease is visible
// through LeaseHeldBy.
func TestFacadeLeaseAutoThawsArchivedID(t *testing.T) {
	f := sfAgingNewFixture(t)
	old := time.Now().UTC().Add(-200 * sfAgingDay)
	archivedID := f.seed("facade-lease-thaw", true, old, "archived content")
	if rep := f.rollAll(); !sfAgingContains(rep.Rolled, archivedID) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, archivedID)
	}
	fs := sfAgingFacade(f, archive.Options{AutoThaw: true})
	if f.Hot.Get(archivedID) != nil {
		t.Fatalf("precondition: %s is already hot before the lease acquire", archivedID)
	}

	ctx := context.Background()
	rel, err := fs.AcquireLease(ctx, archivedID, session.LeaseKindTurn, "holder-a", time.Minute)
	if err != nil {
		t.Fatalf("AcquireLease(archived, auto_thaw=true) err = %v, want thaw + lease", err)
	}
	if f.Hot.Get(archivedID) == nil {
		t.Fatal("AcquireLease on an archived id did not thaw the session into hot")
	}
	holder, _, ok, err := fs.LeaseHeldBy(ctx, archivedID, session.LeaseKindTurn)
	if err != nil || !ok || holder != "holder-a" {
		t.Fatalf("LeaseHeldBy after auto-thaw lease = (%q, held=%v, err=%v), want holder-a held", holder, ok, err)
	}
	if err := fs.RenewLease(ctx, archivedID, session.LeaseKindTurn, "holder-a", time.Minute); err != nil {
		t.Fatalf("RenewLease after auto-thaw lease: %v", err)
	}
	var held *session.ErrLeaseHeld
	if _, err := fs.AcquireLease(ctx, archivedID, session.LeaseKindTurn, "holder-b", time.Minute); !errors.As(err, &held) {
		t.Fatalf("second holder AcquireLease = %v, want *ErrLeaseHeld", err)
	}
	rel()

	// A separately archived session takes the compaction lease through the
	// same AutoThaw path (fresh fixture: the facade locator is built at
	// construction).
	f2 := sfAgingNewFixture(t)
	archivedComp := f2.seed("facade-compaction-thaw", true, old, "compaction content")
	if rep := f2.rollAll(); !sfAgingContains(rep.Rolled, archivedComp) {
		t.Fatalf("Rollover rolled=%v, want %s", rep.Rolled, archivedComp)
	}
	fs2 := sfAgingFacade(f2, archive.Options{AutoThaw: true})
	crel, err := fs2.AcquireCompactionLease(ctx, archivedComp, "holder-a", time.Minute)
	if err != nil {
		t.Fatalf("AcquireCompactionLease(archived, auto_thaw=true) err = %v, want thaw + lease", err)
	}
	if f2.Hot.Get(archivedComp) == nil {
		t.Fatal("AcquireCompactionLease on an archived id did not thaw the session into hot")
	}
	crel()
}
