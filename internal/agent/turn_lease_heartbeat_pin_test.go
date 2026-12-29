package agent

// B-01 red-proof pins (fix/delta-dlease).
//
// A turn lease must not expire mid-turn: the timer heartbeat renews the lease
// at least twice inside a turn that outlives the TTL, and a renewal failure
// cancels the turn deterministically. Each pin FAILS if its fix is reverted
// (non-vacuity verified by disabling the change and pasting RED output).

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/session"
)

// leaseLaneFake is a thread-safe sessionLeaseStore + SessionStoreReader for the
// heartbeat pins. It counts renewals and can fail them. The resume-lane pin
// (turn_lease_resume_pin_test.go) embeds it and overrides AcquireLease to record
// acquisitions.
type leaseLaneFake struct {
	mu       sync.Mutex
	renews   int
	renewErr error
}

func (f *leaseLaneFake) Get(string) *session.Session                  { return nil }
func (f *leaseLaneFake) GetByConversationID(string) *session.Session { return nil }

func (f *leaseLaneFake) AcquireLease(context.Context, string, string, string, time.Duration) (session.ReleaseFunc, error) {
	return func() {}, nil
}

func (f *leaseLaneFake) LeaseHeldBy(context.Context, string, string) (string, time.Time, bool, error) {
	return "", time.Time{}, false, nil
}

func (f *leaseLaneFake) RenewLease(_ context.Context, _, _, _ string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renews++
	return f.renewErr
}

func (f *leaseLaneFake) renewCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.renews
}

// TestTurnLeaseHeartbeatRenewsMidTurn (B-01 pin 1): a turn that outlives the
// lease TTL must be renewed at least twice by the timer heartbeat, not only by
// the per-iteration renewal. Revert the heartbeat and this stalls at 0.
func TestTurnLeaseHeartbeatRenewsMidTurn(t *testing.T) {
	fake := &leaseLaneFake{}
	ttl := 90 * time.Millisecond // heartbeat interval = TTL/3 = 30ms
	r := &turnLeaseRenewer{store: fake, sessionID: "session-hb", holder: "pid:inst", ttl: ttl}

	ctx, stop := startTurnLeaseHeartbeat(context.Background(), r)
	defer stop()

	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) && fake.renewCount() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := fake.renewCount(); got < 2 {
		t.Fatalf("heartbeat renewals inside a turn outliving the TTL = %d, want >= 2", got)
	}
	select {
	case <-ctx.Done():
		t.Fatal("heartbeat cancelled a healthy turn")
	default:
	}
}

// TestTurnLeaseHeartbeatCancelsTurnOnRenewFailure (B-01 pin 2): a renewal
// failure (lease expired and reclaimed) must cancel the turn context so the
// loop aborts deterministically. Revert the cancel-on-failure and ctx.Done
// never fires.
func TestTurnLeaseHeartbeatCancelsTurnOnRenewFailure(t *testing.T) {
	fake := &leaseLaneFake{renewErr: session.ErrLeaseNotHeld}
	r := &turnLeaseRenewer{store: fake, sessionID: "session-hb2", holder: "pid:inst", ttl: 30 * time.Millisecond}

	ctx, stop := startTurnLeaseHeartbeat(context.Background(), r)
	defer stop()

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatalf("renewal failure did not cancel the turn context (renewals=%d)", fake.renewCount())
	}
	if fake.renewCount() < 1 {
		t.Fatalf("heartbeat never renewed (renewals=0); renewal-failure path unexercised")
	}
}
