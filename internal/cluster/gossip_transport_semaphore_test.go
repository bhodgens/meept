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

// peerSendHold is how long each accepted connection is held before the
// LISTENER closes it. It must be comfortably below the sender's 5s ACK read
// deadline so the listener, not the sender's timeout, always ends the
// connection (see holdConn for why that ordering is what makes the
// measurement exact).
const peerSendHold = 250 * time.Millisecond

// peerSendListener counts concurrent connections and holds each one open for
// peerSendHold without answering, so every send stays in flight for the
// measurement window.
//
// Measurement ordering contract (why peak IS the semaphore's in-flight
// count): holdConn decrements inFlight BEFORE closing the connection, and
// the sender cannot reuse that semaphore slot until its ACK read observes
// the close (sendToPeer closes the conn, then its deferred `<-sem` runs). A
// connection from a reused slot is therefore accepted (and incremented)
// strictly after the previous connection was decremented, so inFlight never
// over-reports the sender's live slot count.
//
// The previous shape instead held connections until the sender's own 5s ACK
// timeout closed them. Then the sender's close -> slot release -> next dial
// raced ahead of the listener goroutine noticing EOF and decrementing: on a
// fast idle runner (a lone package at the tail of a CI shard) the 8 surplus
// peers were accepted before the 32 retiring connections were decremented,
// so the observed peak exceeded the real bound (peak=35 with 32 slots).
type peerSendListener struct {
	ln       net.Listener
	port     int
	inFlight atomic.Int32
	peak     atomic.Int32
	accepted atomic.Int32

	mu    sync.Mutex
	conns []net.Conn
}

// newPeerSendListener starts a loopback listener that ACCEPTS but never ACKs,
// keeping each send in flight for peerSendHold before the listener closes it.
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
			p := l.peak.Load()
			if cur <= p || l.peak.CompareAndSwap(p, cur) {
				break
			}
		}
		l.mu.Lock()
		l.conns = append(l.conns, conn)
		l.mu.Unlock()
		go l.holdConn(conn)
	}
}

// holdConn drains the request line (so the transport's Write completes), holds
// the connection for peerSendHold, then decrements inFlight BEFORE closing.
// Never ACKs: the sender stays blocked in its ACK read until this close lands.
//
// The decrement-before-close order is the happens-before that keeps the
// measurement exact: sender observes close -> sendToPeer returns (conn.Close,
// then `<-sem`) -> slot reused -> next peer dials -> accept increments. Every
// increment is therefore ordered after some earlier decrement.
func (l *peerSendListener) holdConn(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
		// Only sleep on a read connection; if the sender already closed (e.g.
		// a stall that outlived the 5s ACK deadline), don't hold the count.
		time.Sleep(peerSendHold)
	}
	l.inFlight.Add(-1)
	_ = c.Close()
}

// resetPeak clears the observed peak so each SendEvent round's bound is
// measured on its own instead of accumulating across recovery rounds.
func (l *peerSendListener) resetPeak() {
	l.peak.Store(0)
}

// waitQuiescent waits until no send is in flight AND the accepted count has
// been stable for a quiet window longer than any loopback dial needs to
// arrive, so the next recovery round can never overlap this one. Returns
// false on timeout.
func (l *peerSendListener) waitQuiescent(timeout time.Duration) bool {
	const quiet = 4 * peerSendHold
	deadline := time.Now().Add(timeout)
	last := l.accepted.Load()
	stableSince := time.Now()
	for time.Now().Before(deadline) {
		acc := l.accepted.Load()
		if l.inFlight.Load() == 0 && acc == last {
			if time.Since(stableSince) >= quiet {
				return true
			}
		} else {
			last = acc
			stableSince = time.Now()
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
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
// has slots), the listener holds every connection open for peerSendHold
// (never ACKing), and the observed peak of simultaneously in-flight sends
// must never exceed the bound.
//
// Each round is drained to quiescence (inFlight == 0 AND the accepted count
// stable for a quiet window) before the next one fires, and the peak is reset
// per round: SendEvent builds a FRESH semaphore per call, so overlapping
// fan-outs could legitimately hold 64 sends and fake a bound violation. The
// drain is deterministic because the listener closes the connections itself
// and decrements before closing (see peerSendListener/holdConn), rather than
// racing the sender's 5s ACK-timeout close against a listener EOF read.
func TestGossipTransport_SendSemaphoreBoundsConcurrentPeerSends(t *testing.T) {
	const extraPeers = 8
	totalPeers := maxConcurrentPeerSends + extraPeers

	l := newPeerSendListener(t)
	members := peerSendMembers(totalPeers, l)
	transport := NewGossipTransport(peerSendConfig(l.port), "self", nil,
		&mockMembersProvider{members: members}, slog.Default())

	// SendEvent must RETURN promptly even though the fan-out exceeds the
	// semaphore's capacity: the surplus sends wait for a slot, and slots free
	// as peers complete. A blocking acquire with no release would deadlock
	// this call instead of bounding it. (With the listener holding each
	// connection for peerSendHold, the surplus peers get slots after about
	// one hold window.)
	sent := make(chan struct{})
	go func() {
		transport.SendEvent(&models.ClusterEvent{
			EventID:   models.GenerateEventID(),
			NodeID:    "self",
			EventType: models.EventNodeHeartbeat,
		})
		close(sent)
	}()
	select {
	case <-sent:
	case <-time.After(30 * time.Second):
		t.Fatal("SendEvent blocked: the semaphore is acquired but never released")
	}

	// Recovery rounds: a send stranded by load (failed dial under backlog) is
	// never recorded as sent, so a later round re-dials it. The bound is
	// checked on EVERY round's peak, so a retry can never hide a semaphore
	// leak.
	deadline := time.Now().Add(60 * time.Second)
	rounds := 1
	peak := 0
	checkRound := func() bool {
		if !l.waitQuiescent(30 * time.Second) {
			t.Fatalf("round %d sends never drained (inFlight=%d, accepted=%d)",
				rounds, l.inFlight.Load(), l.accepted.Load())
		}
		p := int(l.peak.Load())
		if p > peak {
			peak = p
		}
		if p > maxConcurrentPeerSends {
			t.Errorf("round %d: peak concurrent peer sends = %d, want <= %d (semaphore must bound the fan-out)",
				rounds, p, maxConcurrentPeerSends)
		}
		return int(l.accepted.Load()) >= totalPeers
	}
	for done := checkRound(); !done && rounds < 5 && time.Now().Before(deadline); done = checkRound() {
		rounds++
		l.resetPeak()
		// None of the held sends was ACKed, so no peer is marked sent:
		// re-sending re-dials the full fan-out.
		transport.SendEvent(&models.ClusterEvent{
			EventID:   models.GenerateEventID(),
			NodeID:    "self",
			EventType: models.EventNodeHeartbeat,
		})
	}

	if peak == 0 {
		t.Fatalf("no peer sends observed (accepted=%d) — the pin must exercise the send path",
			l.accepted.Load())
	}
	got := int(l.accepted.Load())
	if rounds > 1 {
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
