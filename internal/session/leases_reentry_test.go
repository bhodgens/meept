package session

// B-05 pin: the turn lease must not turn a same-process second turn into a
// hard failure. Every in-process turn source (chat, scheduler, voice,
// employee, MCP) shares ProcessLeaseHolder, so a scheduler/voice/employee/MCP
// turn that lands while a chat turn is running was refused with "session
// busy" and failed. The same holder re-entering now succeeds (it already owns
// the lease) and the shared row is ref-counted so neither turn can drop it out
// from under the other; a DIFFERENT holder is still refused.

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLeaseSQLiteSameHolderReentryAndRefCount(t *testing.T) {
	ctx := context.Background()
	store, _ := testHelper(t)
	defer store.Close()
	sess, err := store.Create("lease-reentry")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	const self = "5000:inst-same"
	const other = "6000:inst-other"

	relFirst, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, self, 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(first): %v", err)
	}

	// Same holder re-entry SUCCEEDS (the B-05 fix).
	relSecond, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, self, 5*time.Second)
	if err != nil {
		t.Fatalf("same-holder re-entry refused: %v (B-05: a scheduler/voice/employee/MCP turn in this process fails hard)", err)
	}

	// A DIFFERENT holder is still refused.
	if _, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, other, 5*time.Second); err == nil {
		t.Fatal("different-holder acquisition succeeded while the same-holder lease was live")
	} else {
		var held *ErrLeaseHeld
		if !errors.As(err, &held) || held.Holder != self {
			t.Fatalf("different-holder error = %v, want *ErrLeaseHeld{Holder:%q}", err, self)
		}
	}

	// One release must NOT drop the row while the sibling turn still runs.
	relFirst()
	if holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); err != nil {
		t.Fatalf("LeaseHeldBy after first release: %v", err)
	} else if !ok || holder != self {
		t.Fatalf("lease dropped while a same-holder turn was still live: holder=%q ok=%v (the sibling's heartbeat would abort)", holder, ok)
	}

	// The LAST same-holder release drops it.
	relSecond()
	if holder, _, ok, err := store.LeaseHeldBy(ctx, sess.ID, LeaseKindTurn); err != nil {
		t.Fatalf("LeaseHeldBy after last release: %v", err)
	} else if ok {
		t.Fatalf("lease still held (%q) after the last same-holder release", holder)
	}

	// A different holder can now acquire freely.
	relOther, err := store.AcquireLease(ctx, sess.ID, LeaseKindTurn, other, 5*time.Second)
	if err != nil {
		t.Fatalf("AcquireLease(other) after full release: %v", err)
	}
	relOther()
}
