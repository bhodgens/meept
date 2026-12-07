package voice

// Bughunt 2026-12-04 C2/C6/C8 pins (internal/voice side).
//
// C2: Binding.RunTurn drains the turn's pending adapter-guard retraction
// edge and sends the EventClear that retires the aired prefix audio —
// exactly once, before the corrected reply streams — when SendSay is
// wired. Without a wired SendSay the drain is a documented no-op (the
// pre-C2 bytes on lanes without a frame wire).
//
// The test drives the REAL RunTurn with a stub turn runner that latches
// the edge (simulating the daemon adapter's marker consumption mid-turn)
// and a frame recorder on SendSay.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// c2TurnRunner latches the pending-clear edge exactly once per turn (the
// shape voice_employee.go's sink callback produces when the loop's marker
// arrives) and returns a canned reply.
type c2TurnRunner struct {
	mu     sync.Mutex
	runs   int
	latchN int // how many runs latch the edge (cycle)
}

func (r *c2TurnRunner) Run(ctx context.Context, _ SessionHandle, _ string) (string, error) {
	r.mu.Lock()
	run := r.runs
	r.runs++
	shouldLatch := run%2 == 0 // every other run trips the adapter guard
	r.mu.Unlock()
	if shouldLatch {
		if edge := ClearFrameFrom(ctx); edge != nil {
			edge.Latch()
		}
	}
	return "here is the corrected answer for your question.", nil
}

// c2CallStore is the CallStoreT stub.
type c2CallStore struct {
	mu         sync.Mutex
	started    map[string]bool
	transcript map[string][]TranscriptLine
}

func newC2CallStore() *c2CallStore {
	return &c2CallStore{started: make(map[string]bool), transcript: make(map[string][]TranscriptLine)}
}

func (s *c2CallStore) Start(_ context.Context, rec CallRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started[rec.CallID] = true
	return nil
}

func (s *c2CallStore) End(_ context.Context, _ string, _ string) error { return nil }

func (s *c2CallStore) AppendTranscript(_ context.Context, callID string, line TranscriptLine) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transcript[callID] = append(s.transcript[callID], line)
	return nil
}

func (s *c2CallStore) TodayTranscripts(_ context.Context, _ string) ([]CallTranscript, error) {
	return nil, nil
}

func (s *c2CallStore) SessionIDFor(_, _ string) (string, bool) {
	return "", false
}

// c2SessionStore is the SessionStore stub.
type c2SessionStore struct{}

func (s *c2SessionStore) Create(name string) (SessionHandle, error) {
	return SessionHandle{ID: "sess-" + name, ConversationID: "conv-" + name}, nil
}
func (s *c2SessionStore) List() ([]NamedSession, error)   { return nil, nil }
func (s *c2SessionStore) UpdateName(_, _ string) error    { return nil }
func (s *c2SessionStore) SetEmployeeID(_, _ string) error { return nil }
func (s *c2SessionStore) SetOrigin(_, _ string) error     { return nil }

// frameRecorder captures SendSay frames.
type frameRecorder struct {
	mu     sync.Mutex
	frames []Frame
}

func (f *frameRecorder) Send(frame Frame) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.frames = append(f.frames, frame)
	return nil
}

func (f *frameRecorder) clears() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, fr := range f.frames {
		if fr.Event == EventClear {
			n++
		}
	}
	return n
}

func (f *frameRecorder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.frames)
}

// c2Progress is the ProgressPublisher stub.
type c2Progress struct{}

func (c2Progress) PublishProgress(ProgressEvent) {}

func newC2Binding(t *testing.T, sendSay func(Frame) error, runner TurnRunner) (*Binding, *c2CallStore) {
	t.Helper()
	calls := newC2CallStore()
	b, err := NewBinding(BindingDeps{
		Calls:    calls,
		Sessions: &c2SessionStore{},
		Turns:    runner,
		Progress: c2Progress{},
		Logger:   testLogger(),
		SendSay:  sendSay,
	})
	if err != nil {
		t.Fatalf("NewBinding: %v", err)
	}
	return b, calls
}

// TestBindingRunTurnDrainsPendingClearAsEventClear is the C2 wire pin: a
// turn whose adapter consumed the loop's retraction marker (edge latched)
// ends with EXACTLY ONE EventClear on the wire, ahead of the corrected
// reply's say frames. The talk loop's wasGuarded handoff never fired (the
// trip was at the adapter), so this drain is the only clear source.
func TestBindingRunTurnDrainsPendingClearAsEventClear(t *testing.T) {
	rec := &frameRecorder{}
	runner := &c2TurnRunner{latchN: 1}
	b, calls := newC2Binding(t, rec.Send, runner)

	const ccid = "cc-c2-clear"
	ctx := context.Background()
	if err := calls.Start(ctx, CallRecord{CallID: ccid}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// Pre-register the call so RunTurn resolves its state.
	b.mu.Lock()
	b.calls[ccid] = &callState{callID: ccid, session: SessionHandle{ID: "s1", ConversationID: "c1"}}
	b.mu.Unlock()

	pending := NewPendingClearFrame()
	turnCtx := WithPendingClearFrame(ctx, pending)
	if _, err := b.RunTurn(turnCtx, ccid, "did you check it?"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if got := rec.clears(); got != 1 {
		t.Fatalf("EventClear frames = %d, want EXACTLY 1 after an adapter guard trip (C2)", got)
	}
	if rec.count() != 1 {
		t.Fatalf("total frames = %d, want exactly the single clear (the corrected reply's say is the talk loop's job, not RunTurn's)", rec.count())
	}
}

// TestBindingRunTurnCleanTurnSendsNoClear pins the off-row: a turn whose
// adapter never latched the edge produces ZERO clear frames — the drain
// must not fire spuriously on clean turns.
func TestBindingRunTurnCleanTurnSendsNoClear(t *testing.T) {
	rec := &frameRecorder{}
	runner := &c2TurnRunner{} // run 0 latches; use runs to make run 1 clean
	b, calls := newC2Binding(t, rec.Send, runner)

	const ccid = "cc-c2-clean"
	ctx := context.Background()
	if err := calls.Start(ctx, CallRecord{CallID: ccid}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	b.mu.Lock()
	b.calls[ccid] = &callState{callID: ccid, session: SessionHandle{ID: "s1", ConversationID: "c1"}}
	b.mu.Unlock()

	// First turn latches (runner cycles), second is clean.
	if _, err := b.RunTurn(WithPendingClearFrame(ctx, NewPendingClearFrame()), ccid, "q1"); err != nil {
		t.Fatalf("RunTurn 1: %v", err)
	}
	before := rec.clears()
	if before != 1 {
		t.Fatalf("turn 1 clears = %d, want 1", before)
	}
	if _, err := b.RunTurn(WithPendingClearFrame(ctx, NewPendingClearFrame()), ccid, "q2"); err != nil {
		t.Fatalf("RunTurn 2: %v", err)
	}
	if got := rec.clears(); got != before {
		t.Fatalf("clean turn emitted %d additional clear frame(s); want 0 (no spurious clear)", got-before)
	}
}

// TestPendingClearFrameExactlyOnce pins the edge primitive itself: latch +
// double drain = true then false; unlatched drain = false; nil-safe.
func TestPendingClearFrameExactlyOnce(t *testing.T) {
	var nilEdge *PendingClearFrame
	if nilEdge.TestAndClear() {
		t.Fatal("nil edge must drain false")
	}
	nilEdge.Latch() // no panic

	edge := NewPendingClearFrame()
	if edge.TestAndClear() {
		t.Fatal("unlatched edge must drain false")
	}
	edge.Latch()
	edge.Latch() // idempotent: the same single guard trip
	if !edge.TestAndClear() {
		t.Fatal("first drain after latch must be true")
	}
	if edge.TestAndClear() {
		t.Fatal("second drain must be false (exactly-once)")
	}
}

// compile keepers.
var (
	_ = errors.New
	_ = time.Now
)
