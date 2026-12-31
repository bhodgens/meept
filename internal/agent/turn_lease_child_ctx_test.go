package agent

import (
	"context"
	"testing"
	"time"
)

// G-03 follow-up (bughunt 2026-12-31 push gate): delegate children detach
// from the parent turn with context.WithoutCancel (values kept) and inherit
// the parent's turn-lease renewer; once leases are armed on the production
// archive facade, the parent turn's release made every child loop abort
// with "turn lease lost" (delegate-seam T8). withoutTurnLeaseRenewer strips
// the renewer so children keep the legacy lease-less posture.
func TestWithoutTurnLeaseRenewerClearsParentLease(t *testing.T) {
	parent := withTurnLeaseRenewer(context.Background(), &turnLeaseRenewer{
		sessionID: "session-x",
		holder:    "holder-x",
		ttl:       time.Minute,
	})
	if got, _ := parent.Value(turnLeaseCtxKey{}).(*turnLeaseRenewer); got == nil {
		t.Fatal("parent ctx must carry the renewer before the strip")
	}

	child := withoutTurnLeaseRenewer(context.WithoutCancel(parent))
	if got, ok := child.Value(turnLeaseCtxKey{}).(*turnLeaseRenewer); ok && got != nil {
		t.Fatalf("child ctx still carries a live renewer: %+v", got)
	}
	if err := renewTurnLeaseFromContext(child); err != nil {
		t.Fatalf("child renew must be a no-op after the strip, got %v", err)
	}
	if withoutTurnLeaseRenewer(nil) != nil {
		t.Fatal("nil ctx must stay nil")
	}
}
