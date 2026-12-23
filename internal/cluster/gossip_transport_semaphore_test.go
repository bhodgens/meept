package cluster

// L7 of the 2026-10-05 bughunt: internal/cluster's peer-send semaphore was
// never written. `sem := make(chan struct{}, 32)` was created per SendEvent
// and only ever READ (`defer func() { <-sem }()` in sendToPeer), so every
// peer-send goroutine blocked FOREVER on the deferred receive — one
// permanently parked goroutine per peer per event, and a semaphore that
// bounded nothing while its comment claimed the opposite.
//
// These pins assert the real contract rather than the shape of the fix:
//   - in-flight peer sends never exceed maxConcurrentPeerSends, even when the
//     fan-out targets more peers than there are slots;
//   - no send is stranded by a leaked slot, across events either.
//
// Address shape: every peer dials the SAME gossip address
// (WireGuardPort+1 on the member's ClusterIP), so one loopback listener
// receives N distinct connections and can observe the real concurrency.

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/pkg/models"
)

// peerSendListener counts concurrent connections and holds them without
// answering, so every send stays in flight for the measurement window.
type peerSendListener struct {
	ln       net.Listener
	port     int
	inFlight atomic.Int32
	peak     atomic.Int32
	accepted atomic.Int32
	acked    atomic.Int32

	mu    sync.Mutex
	conns []net.Conn
}

// newPeerSendListener starts a loopback listener that ACCEPTS but never ACKs,
// keeping each send in flight until the connection is torn down.
func newPeerSendListener(t *testing.T) *peerSendListener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	l := &peerSendListener{ln: ln, port: ln.Addr().(*net.TCPAddr).Port}
	t.Cleanup(func() {
		_ = ln.Close()
		// Snapshot under the lock, close OUTSIDE it (mutexio: no I/O under a
		// mutex — net.Conn.Close is I/O).
		l.mu.Lock()
		held := append([]net.Conn(nil), l.conns...)
		l.mu.Unlock()
		for _, c := range held {
			_ = c.Close()
		}
	})
	go l.acceptLoop()
	return l
}

func (l *peerSendListener) acceptLoop() {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			return
		}
		cur := l.inFlight.Add(1)
		l.accepted.Add(1)
		for {
			peak := l.peak.Load()
			if cur <= peak || l.peak.CompareAndSwap(peak, cur) {
				break
			}
		}
		l.mu.Lock()
		l.conns = append(l.conns, conn)
		l.mu.Unlock()
		// Drain the request line so the transport's Write completes, but never
		// ACK: the connection stays open, keeping the send in flight.
		go func(c net.Conn) {
			defer func() {
				l.inFlight.Add(-1)
				_ = c.Close()
			}()
			r := bufio.NewReader(c)
			for {
				// Long read deadline (#311): the connection must stay open until
				// the SENDER closes it, so inFlight tracks live send goroutines
				// (the test's round-drain signal). The sender's own ACK read
				// deadline (5s) always closes the connection first on a held
				// send; a 2s deadline here would drop it early and desync the
				// drain signal.
				_ = c.SetReadDeadline(time.Now().Add(60 * time.Second))
				line, rerr := r.ReadString('\n')
				if rerr != nil {
					return
				}
				if line != "" {
					l.acked.Add(1)
				}
			}
		}(conn)
	}
}

// peerSendMembers builds n active members that all resolve to l's gossip port
// (ClusterIP + WireGuardPort+1), which is the only address shape the
// transport's peerGossipAddr can dial.
func peerSendMembers(n int, l *peerSendListener) map[string]*Member {
	members := make(map[string]*Member, n)
	for i := range n {
		nodeID := fmt.Sprintf("peer-%03d", i)
		members[nodeID] = &Member{
			NodeID:    nodeID,
			ClusterIP: "127.0.0.1",
			Status:    "active",
			Endpoint:  fmt.Sprintf("127.0.0.1:%d", l.port),
		}
	}
	return members
}

func peerSendConfig(port int) *Config {
	return &Config{
		// The transport dials WireGuardPort+1, so back the config off by one.
		Network: NetworkConfig{WireGuardPort: port - 1},
		Gossip:  GossipConfig{EventRetention: time.Hour},
	}
}

// TestGossipTransport_SendSemaphoreBoundsConcurrentPeerSends is the L7 pin.
// The fan-out targets maxConcurrentPeerSends+8 peers (more than the semaphore
// has slots), the listener holds every connection open, and the observed peak
// of simultaneously in-flight sends must never exceed the bound.
//
// Under -p 2 full-sweep load one of the 40 sends can lose its dial or ACK to
// backlog (#311) even though the semaphore works, so the event is re-sent in
// RECOVERY rounds. Rounds must not overlap: SendEvent builds a FRESH
// semaphore per call, so two overlapping fan-outs could legitimately hold
// 64 concurrent sends and fake a bound violation. A round is therefore
// drained — waited until every send goroutine has completed — plus a skew
// grace before the next one fires. The drain signal is the listener's
// in-flight connection count, which tracks sends only because the held
// connections stay open until the SENDER closes them (drain read deadline
// far beyond the send's 5s ACK wall).
func TestGossipTransport_SendSemaphoreBoundsConcurrentPeerSends(t *testing.T) {
	const extraPeers = 8
	totalPeers := maxConcurrentPeerSends + extraPeers

	l := newPeerSendListener(t)
	members := peerSendMembers(totalPeers, l)
	transport := NewGossipTransport(peerSendConfig(l.port), "self", nil,
		&mockMembersProvider{members: members}, slog.Default())

	event := &models.ClusterEvent{
		EventID:   models.GenerateEventID(),
		NodeID:    "self",
		EventType: models.EventNodeHeartbeat,
	}

	// SendEvent must RETURN promptly even though the fan-out exceeds the
	// semaphore's capacity: the surplus sends wait for a slot, and slots free
	// as peers complete. A blocking acquire with no release would deadlock
	// this call instead of bounding it.
	done := make(chan struct{})
	go func() {
		transport.SendEvent(event)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("SendEvent blocked: the semaphore is acquired but never released")
	}

	// Wait until every round-1 send goroutine has completed (in-flight
	// connections back to zero, bounded), then a grace for goroutine-exit
	// scheduling skew, so a recovery round's fan-out can never overlap the
	// previous round's in-flight sends.
	drainSends := func() {
		deadline := time.Now().Add(30 * time.Second)
		for l.inFlight.Load() > 0 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(500 * time.Millisecond)
	}
	drainSends()

	// Recovery rounds: a send stranded by load (failed dial or ACK under
	// backlog) is never recorded as sent, so a later round re-dials it. The
	// bound is checked on EVERY round's peak, so a retry can never hide a
	// semaphore leak.
	deadline := time.Now().Add(60 * time.Second)
	retried := false
	for int(l.accepted.Load()) < totalPeers && time.Now().Before(deadline) {
		retried = true
		transport.SendEvent(event)
		drainSends()
	}

	peak := int(l.peak.Load())
	if peak == 0 {
		t.Fatalf("no peer sends observed (accepted=%d) — the pin must exercise the send path",
			l.accepted.Load())
	}
	if peak > maxConcurrentPeerSends {
		t.Errorf("peak concurrent peer sends = %d, want <= %d (semaphore must bound the fan-out)",
			peak, maxConcurrentPeerSends)
	}
	if got := int(l.accepted.Load()); retried {
		// Across recovery rounds the listener's accepted count ACCUMULATES
		// (every round re-dials all unrecorded peers and the listener cannot
		// attribute a connection to a peer), so exact equality is unobservable
		// once a retry fired. The no-stranding contract still binds: at least
		// totalPeers connections must have been accepted, i.e. every peer's
		// send eventually connected.
		if got < totalPeers {
			t.Errorf("peers reached = %d, want >= %d even after recovery rounds (sends stranded by the semaphore)",
				got, totalPeers)
		}
	} else if got != totalPeers {
		t.Errorf("peers reached = %d, want %d (no send may be stranded by the semaphore)",
			got, totalPeers)
	}
}

// TestGossipTransport_SendSemaphoreReleasesAfterCompletion pins the other half:
// the slot is released when a send finishes, so a LATER SendEvent is not
// starved by slots leaked by earlier ones. A leaked-slot shape blocks here.
func TestGossipTransport_SendSemaphoreReleasesAfterCompletion(t *testing.T) {
	// One gossip listener that ACKs immediately, so every send completes and
	// releases its slot.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	served := make(chan struct{}, 16)
	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				if _, rerr := r.ReadString('\n'); rerr != nil {
					return
				}
				_, _ = c.Write([]byte("ACK\n"))
				served <- struct{}{}
			}(conn)
		}
	}()

	members := peerSendMembers(1, &peerSendListener{port: port})
	transport := NewGossipTransport(peerSendConfig(port), "self", nil,
		&mockMembersProvider{members: members}, slog.Default())

	for i := range 4 {
		event := &models.ClusterEvent{
			EventID:   models.GenerateEventID(),
			NodeID:    "self",
			EventType: models.EventNodeHeartbeat,
		}
		transport.SendEvent(event)
		select {
		case <-served:
		case <-time.After(15 * time.Second):
			t.Fatalf("send %d never reached the peer (semaphore slot leaked across events)", i)
		}
	}
}
