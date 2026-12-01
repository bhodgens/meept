package voice

// bughunt 2026-11-30 H15 pin: ONE transcript writer per row per omni
// turn. A DIRECTOR turn through a REAL TalkLoop + REAL Binding (the
// shared test fixtures) writes exactly 1 user row and exactly 1
// assistant row in the call transcript, whether the reply rode
// playVerdict's inject branch or a streamed-remainder completion.
// Red-proof contract: re-adding the loop-side appendTurnRow writes
// makes the counts 2/2 and fails the pin.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// omniRowCalls is a TurnTranscriptSink + CallStoreT capture of every
// appended transcript row for one call (counting by role).
type omniRowCalls struct {
	fakeCalls
	mu   sync.Mutex
	rows []TranscriptLine
}

func (r *omniRowCalls) AppendTranscript(_ context.Context, _ string, line TranscriptLine) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, line)
	return nil
}

func (r *omniRowCalls) byRole(role string) []TranscriptLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []TranscriptLine
	for _, l := range r.rows {
		if l.Role == role {
			out = append(out, l)
		}
	}
	return out
}

// omniRowBinding wires a REAL Binding over the row-capturing store (the
// fakeSessions/fixture pair the binding tests use) and registers the
// per-call transcript sink the loop resolves. The binding's turn runner
// returns the canned reply (the LLM stand-in).
func omniRowBinding(t *testing.T, ccid string) (*Binding, *omniRowCalls) {
	t.Helper()
	calls := &omniRowCalls{}
	b, err := NewBinding(BindingDeps{
		Calls:    calls,
		Sessions: newFakeSessions(),
		Turns:    &fakeTurns{reply: "OMNI canned reply"},
		Progress: &captureProgress{},
	})
	if err != nil {
		t.Fatalf("NewBinding: %v", err)
	}
	if _, err := b.OnCallStart(context.Background(), ccid, "+1555retract0", "emp-omni", DirectionIncoming, DayBrief{}); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}
	return b, calls
}

// TestTalkLoopOmniRowsExactlyOnce pin: one DIRECTOR omni turn through a
// real loop whose Turns dep IS the binding's RunTurn (the production
// adapter shape) yields EXACTLY 1 user row + 1 assistant row.
func TestTalkLoopOmniRowsExactlyOnce(t *testing.T) {
	const ccid = "cc-omni-rows"
	b, calls := omniRowBinding(t, ccid)
	sink := &recordSink{}

	loop := NewTalkLoop(TalkDeps{
		Supervisor: &cannedSupervisor{},
		// The binding IS the turn runner in production (the wiring's
		// turnRunnerFor adapts Binding.RunTurn); the runner adapter's
		// gate await is a no-op for nil gates, so calling RunTurn
		// directly mirrors it (the same writer under test).
		Turns:      bindingTurnRunnerForTest(b, ccid),
		SessionFor: constSession(SessionHandle{ID: "s", ConversationID: "c"}),
		Send:       sink.Send,
		OnEnd:      func(ccid, reason string) {},
		Logger:     testLogger(),
		OmniLeg:    true,
	}, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterDirector, // every turn runs the loop (DIRECTOR)
	})
	cancel, done := runLoop(t, loop, ccid)
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: ccid, Event: EventPrompt, Text: "what is the status", Last: &last}
	// The turn ran (the reply injected). Wait for the run to drain.
	waitFor(t, 3*time.Second, "omni turn completed", func() bool {
		return len(calls.byRole("assistant")) >= 1
	})
	time.Sleep(100 * time.Millisecond) // let any late duplicate land

	users := calls.byRole("user")
	assistants := calls.byRole("assistant")
	if len(users) != 1 {
		t.Fatalf("user rows = %d, want exactly 1 (one writer per row per turn): %+v", len(users), users)
	}
	if len(assistants) != 1 {
		t.Fatalf("assistant rows = %d, want exactly 1: %+v", len(assistants), assistants)
	}
	if !strings.Contains(assistants[0].Text, "OMNI canned reply") {
		t.Fatalf("assistant row text = %q, want the turn reply", assistants[0].Text)
	}
	_ = b
}

// TestTalkLoopOmniStreamedRemainderRowsExactlyOnce pin: a streamed
// DIRECTOR turn (the sink on the turn ctx; the completion path feeds the
// remainder) still lands exactly 1/1 - the streamed-say path never
// writes rows and the binding's Run-turn row is the sole assistant row.
func TestTalkLoopOmniStreamedRemainderRowsExactlyOnce(t *testing.T) {
	const ccid = "cc-omni-stream-rows"
	b, calls := omniRowBinding(t, ccid)
	sink := &recordSink{}

	streamSink := NewStreamSink()
	loop := NewTalkLoop(TalkDeps{
		Supervisor: &cannedSupervisor{},
		Turns:      bindingTurnRunnerForTest(b, ccid),
		SessionFor: constSession(SessionHandle{ID: "s", ConversationID: "c"}),
		Send:       sink.Send,
		OnEnd:      func(ccid, reason string) {},
		Logger:     testLogger(),
		OmniLeg:    true,
	}, TalkLoopConfig{
		SuppressGreeting: true,
		OmniRouter:       OmniRouterDirector,
	})
	ctx, cancel := context.WithCancel(WithStreamSink(context.Background(), streamSink))
	done := make(chan struct{})
	go func() {
		_ = loop.Run(ctx, Instance{CallControlID: ccid})
		close(done)
	}()
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: ccid, Event: EventPrompt, Text: "go", Last: &last}
	waitFor(t, 3*time.Second, "streamed omni turn completed", func() bool {
		return len(calls.byRole("assistant")) >= 1
	})
	time.Sleep(100 * time.Millisecond)

	users := calls.byRole("user")
	assistants := calls.byRole("assistant")
	if len(users) != 1 {
		t.Fatalf("streamed turn user rows = %d, want exactly 1: %+v", len(users), users)
	}
	if len(assistants) != 1 {
		t.Fatalf("streamed turn assistant rows = %d, want exactly 1: %+v", len(assistants), assistants)
	}
	_ = b
}

// bindingTurnRunnerForTest adapts the binding onto voice.TurnRunner the
// way the daemon wiring's turnRunnerFor does (nil gates = immediate
// dispatch), keeping RunTurn as the row writer under test.
type testBindingRunner struct {
	b    *Binding
	ccid string
}

func bindingTurnRunnerForTest(b *Binding, ccid string) TurnRunner {
	return testBindingRunner{b: b, ccid: ccid}
}

func (r testBindingRunner) Run(ctx context.Context, _ SessionHandle, prompt string) (string, error) {
	return r.b.RunTurn(ctx, r.ccid, prompt)
}
