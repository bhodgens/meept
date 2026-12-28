package voice

// Operator-telemetry sink wiring pin (bughunt 2026-12-27 scope F, F-2).
//
// LinkTurnCoordinator.SetEventSink is the ONLY writer of the coordinator's
// ring hook, and before this fix it had no production caller: every
// emitLocked no-opped in the real binary, so the #129 kinds the window
// added (backchannel_dropped, park_flush_deferred) and the floor kinds
// reached the log only while link.go / internal/voice/AGENTS.md advertised
// "ring + log". The pin below drives the PRODUCTION construction path
// (LinkManager.Open over a fake leg, the coordinator resolved back out of
// the shared registry by its production target) and requires a real
// emission to land in the sink. It fails on any hand-built struct.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestLinkOpenWiresCoordinatorEventSink: deps.EventSink must reach the
// coordinator Open registers, and a real lifecycle emission
// (T-HR6 backchannel_dropped, the #129 kind that previously only logged)
// must arrive keyed by the link id while the sides are unbound.
func TestLinkOpenWiresCoordinatorEventSink(t *testing.T) {
	leg := newLinkFakeLeg(t)
	turns := NewLinkTurnRegistry(linkDiscard())

	type sinkEvent struct{ ccid, kind, reason string }
	var mu sync.Mutex
	var got []sinkEvent

	m, err := NewLinkManager(LinkDeps{
		Leg:           leg,
		Store:         &linkFakeStore{calls: map[string][]TranscriptLine{}},
		Turns:         turns,
		HardSerialize: true,
		EventSink: func(ccid, kind, reason string) {
			mu.Lock()
			got = append(got, sinkEvent{ccid: ccid, kind: kind, reason: reason})
			mu.Unlock()
		},
		DialTimeout: 3 * time.Second,
		RetainEnded: time.Hour,
		Logger:      linkDiscard(),
	})
	if err != nil {
		t.Fatalf("NewLinkManager: %v", err)
	}
	link, err := m.Open(context.Background(), "companion", "secretary")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = m.Close(link.ID, "test teardown") })

	// Resolve the coordinator the way the frame router does: by the
	// production registry target derived from the link id.
	suffix := strings.TrimPrefix(link.ID, "link-")
	coord, side := turns.Lookup("local:link-a-" + suffix)
	if coord == nil {
		t.Fatal("Open registered no coordinator under local:link-a-<suffix>")
	}
	if side != LinkSideA {
		t.Fatalf("registered side = %q, want %q", side, LinkSideA)
	}

	// B claims the floor; A's fresh short final then hits the T-HR6
	// guard, which emits backchannel_dropped. Both edges are the real
	// production seams a bound loop drives.
	coord.TurnStateFor(LinkSideB)("cc-b-sink", 1, TurnKindStart)
	drop := coord.BackchannelGuardFor(LinkSideA)(Instance{CallControlID: "cc-a-sink"}, "okay")
	if !drop {
		t.Fatal("hard-serialize guard did not drop A's 1-word final while B holds the floor")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Fatal("coordinator emission never reached deps.EventSink: Open did not install the sink (the ring stays empty in production)")
	}
	ev := got[0]
	// Loops are unbound here, so the ring key falls back to the link id
	// (the documented early/late-edge rule) - the exact ccid the operator
	// feed resolves.
	if ev.ccid != link.ID {
		t.Errorf("sink ccid = %q, want the link id %q (unbound-side fallback)", ev.ccid, link.ID)
	}
	if ev.kind != "backchannel_dropped" {
		t.Errorf("sink kind = %q, want backchannel_dropped", ev.kind)
	}
	if ev.reason != "peer_holds_floor" {
		t.Errorf("sink reason = %q, want peer_holds_floor", ev.reason)
	}
}
