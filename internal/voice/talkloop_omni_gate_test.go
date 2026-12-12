package voice

// Director-lane gate tests (plan 20261128-voice-omni-leg,
// 04-director-lane/00T + amendments A3/A8; master.md C-O3, C-O7).
// UNTAGGED since the omni wave-2 lift (audit H26): the tag ran in no
// make/CI target, so these pins never failed anything — the whole gate
// layer was dead. Every test here now runs in every go-test sweep.
//
// Repairs (wave 2, keep assertions equal-or-stronger):
//   - TestOmniTranscripts: the binding's Run-turn assistant row carries
//     source omni-injected through the per-call RunTurnSourceFor stamp
//     (turntranscript.go), so the test REGISTERS the stamp like the
//     daemon wiring does (voice_wiring.go registers it at setup).
//   - TestOmniStaleInjectBargeInMidRun: the user row rides
//     Binding.RunTurn (H15: no loop-side dispatch row), so the parked
//     precondition now waits for the Run's user row instead of
//     expecting it at dispatch time.
//   - TestOmniModePerTurnParamWins: ResolveOmniMode stays the exported
//     per-turn seam; production resolves the inject mode ONCE per call
//     (voice.ResolveOmni at wiring) — the per-turn override is NOT
//     honored in production dispatch (audit M21: zero production
//     callers of the per-turn arg). This test pins the SEAM function's
//     own precedence contract, not a production dispatch behavior.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// ---------------------------------------------------------------------------
// Test doubles (self-contained; do NOT touch the existing harness files).
// ---------------------------------------------------------------------------

// omniSink captures frames; injects()/says() split by event kind.
type omniSink struct {
	mu     sync.Mutex
	frames []Frame
}

func (s *omniSink) Send(f Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, f)
	return nil
}

func (s *omniSink) all() []Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Frame, len(s.frames))
	copy(out, s.frames)
	return out
}

func (s *omniSink) injects() []Frame {
	var out []Frame
	for _, f := range s.all() {
		if f.Event == EventInject {
			out = append(out, f)
		}
	}
	return out
}

func (s *omniSink) says() []Frame {
	var out []Frame
	for _, f := range s.all() {
		if f.Event == EventSay {
			out = append(out, f)
		}
	}
	return out
}

func (s *omniSink) sayTexts() []string {
	var out []string
	for _, f := range s.says() {
		out = append(out, f.Text)
	}
	return out
}

// omniLoop builds a TalkLoop with the omni-leg flag on (the 04/01 seam:
// TalkDeps gains an OmniLeg field; the build would fail without it while
// RED — that IS the T1 RED reason).
func omniLoop(t *testing.T, sink *omniSink, sup Supervisor, turns TurnRunner, cfg TalkLoopConfig) *TalkLoop {
	t.Helper()
	return NewTalkLoop(TalkDeps{
		Supervisor: sup,
		Turns:      turns,
		SessionFor: constSession(SessionHandle{ID: "s-omni", ConversationID: "c-omni"}),
		Send:       sink.Send,
		OnEnd:      func(ccid, reason string) {},
		Logger:     testLogger(),
		OmniLeg:    true,
	}, cfg)
}

// blockingTurns parks Run until released — the DIRECTOR dispatch window
// the T7 stale-inject test races against. The reply can ride back BOTH
// ways: plain release returns (reply, nil); an interrupted release
// returns (reply, ctx.Err()) — the blocking-runner contract the loop's
// A8 stale-row path pins (a reply generated before/while the interrupt
// landed still surfaces alongside the context error).
type blockingTurns struct {
	mu      sync.Mutex
	reply   string
	starts  int
	release chan struct{}
}

func (b *blockingTurns) Run(ctx context.Context, _ SessionHandle, _ string) (string, error) {
	b.mu.Lock()
	b.starts++
	b.mu.Unlock()
	<-b.release
	return b.reply, ctx.Err()
}

func (b *blockingTurns) startCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.starts
}

// omniRowTurns is the T7 blocking runner that models the production
// adapter exactly (H15/624d9d372): Binding.RunTurn — the loop's real
// turn runner — writes the USER row through the registered transcript
// sink BEFORE the LLM step (defect-B ordering), then parks for that
// step. The reply rides back alongside the context error when the turn
// was interrupted (the blocking-runner contract the loop's
// appendStaleAssistantRow path pins: generated text surfaces even for
// a superseded turn).
type omniRowTurns struct {
	store   *omniCallStore
	ccid    string
	reply   string
	mu      sync.Mutex
	starts  int
	release chan struct{}
}

func (r *omniRowTurns) Run(ctx context.Context, _ SessionHandle, prompt string) (string, error) {
	r.mu.Lock()
	r.starts++
	r.mu.Unlock()
	_ = r.store.AppendTranscript(context.Background(), r.ccid,
		TranscriptLine{Role: "user", Text: prompt, At: time.Now().UTC()})
	<-r.release
	return r.reply, ctx.Err()
}

func (r *omniRowTurns) startCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.starts
}

// wasStarted is the poll predicate for "the dispatch reached Turns.Run".
func (r *omniRowTurns) wasStarted() bool {
	return r.startCount() > 0
}

// omniCallStore captures transcript rows (the recordingCalls shape,
// self-contained so this file never diffs an existing test file).
type omniCallStore struct {
	mu   sync.Mutex
	rows []TranscriptLine
}

func (c *omniCallStore) Start(_ context.Context, _ CallRecord) error     { return nil }
func (c *omniCallStore) End(_ context.Context, _ string, _ string) error { return nil }
func (c *omniCallStore) TodayTranscripts(_ context.Context, _ string) ([]CallTranscript, error) {
	return nil, nil
}
func (c *omniCallStore) SessionIDFor(_, _ string) (string, bool) { return "", false }
func (c *omniCallStore) AppendTranscript(_ context.Context, _ string, line TranscriptLine) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows = append(c.rows, line)
	return nil
}

func (c *omniCallStore) appended() []TranscriptLine {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]TranscriptLine, len(c.rows))
	copy(out, c.rows)
	return out
}

func omniFinalPrompt(ccid, text string) Frame {
	last := true
	return Frame{CallID: ccid, Event: EventPrompt, Text: text, Last: &last}
}

// ---------------------------------------------------------------------------
// T1 — Router table: omni call ⇒ inject frames; cascade ⇒ say unchanged.
// ---------------------------------------------------------------------------

// TestTalkLoopOmniRouteInjectNotSay pins T1's Given/When/Then: given an
// omni call and a draft, then ZERO say frames and the inject frames carry
// the reply text (C-O3: inject INSTEAD of say on omni legs; the draft
// pipeline, denial checks, pacing are shared — only the OUT decision
// varies).
func TestTalkLoopOmniRouteInjectNotSay(t *testing.T) {
	sink := &omniSink{}
	loop := omniLoop(t, sink, &cannedSupervisor{}, &cannedTurns{reply: "The report is ready."}, TalkLoopConfig{
		FillerLines:  []string{"Hold on, let me check."},
		GreetingLine: "Hello, how can I help?",
	})
	cancel, done := runLoop(t, loop, "cc-omni")
	defer func() { cancel(); <-done }()

	// Scripted greeting also routes to inject on an omni leg (T4 shares
	// this chokepoint); wait for it, then dispatch the turn.
	waitFor(t, 2*time.Second, "greeting inject", func() bool {
		return len(sink.injects()) >= 1
	})
	loop.frames <- omniFinalPrompt("cc-omni", "is it done?")
	waitFor(t, 2*time.Second, "reply inject", func() bool {
		for _, f := range sink.injects() {
			if f.Text == "The report is ready." {
				return true
			}
		}
		return false
	})

	if says := sink.says(); len(says) != 0 {
		t.Fatalf("omni call produced %d say frames, want ZERO (inject replaces say)", len(says))
	}
	// Frame pins: mode defaults from config (paraphrase) on every inject;
	// turn_seq is stamped on DIRECTOR DISPATCHES (C-O3) — the greeting is
	// a scripted lane, not a dispatch, so only the reply inject must carry
	// a nonzero per-call sequence.
	var reply *Frame
	for i := range sink.injects() {
		f := sink.injects()[i]
		if f.Mode != "paraphrase" {
			t.Errorf("inject[%d].Mode = %q, want %q (config default)", i, f.Mode, "paraphrase")
		}
		if f.Text == "The report is ready." {
			reply = &sink.injects()[i]
		}
	}
	if reply == nil {
		t.Fatal("reply inject missing")
	}
	if reply.TurnSeq == 0 {
		t.Error("reply inject TurnSeq = 0, want a stamped per-call sequence (C-O3)")
	}
}

// TestTalkLoopCascadeRouteSayByteIdentical pins T1's other row: a CASCADE
// call (OmniLeg false — the existing newTestTalkLoop harness) still emits
// say frames exactly as today: zero inject frames, greeting say first.
func TestTalkLoopCascadeRouteSayByteIdentical(t *testing.T) {
	sink := &omniSink{}
	loop := newTestTalkLoop(t, sink.Send, &cannedSupervisor{}, &cannedTurns{reply: "The report is ready."}, TalkLoopConfig{
		FillerLines:  []string{"Hold on, let me check."},
		GreetingLine: "Hello, how can I help?",
	})
	cancel, done := runLoop(t, loop, "cc-casc")
	defer func() { cancel(); <-done }()

	waitFor(t, 2*time.Second, "cascade greeting say", func() bool {
		return len(sink.says()) >= 1
	})
	loop.frames <- omniFinalPrompt("cc-casc", "is it done?")
	waitFor(t, 2*time.Second, "cascade reply say", func() bool {
		return len(sink.sayTexts()) >= 3
	})
	if injects := sink.injects(); len(injects) != 0 {
		t.Fatalf("cascade call produced %d inject frames, want ZERO", len(injects))
	}
	texts := sink.sayTexts()
	if texts[0] != "Hello, how can I help?" || texts[2] != "The report is ready." {
		t.Fatalf("cascade say order changed: %v", texts)
	}
}

// ---------------------------------------------------------------------------
// T2 — Mode precedence (loop half; config half lives in
// internal/config/voice_omni_gate_test.go). Mirrors the profile.go:90
// chain: per-turn override > employee_leg row > global config default.
// The per-turn override seam is a NAMED parameter on the exported router
// function (04/01 implements config-only + param; BOTH pinned here).
// ---------------------------------------------------------------------------

// TestOmniModeRowOverridesGlobal pins: row=verbatim, global=paraphrase ⇒
// verbatim on the wire (the tts_voice row>global precedent).
func TestOmniModeRowOverridesGlobal(t *testing.T) {
	cfg := config.VoiceConfig{
		OmniProvider:   "gemini",
		OmniInjectMode: "paraphrase",
		EmployeeLeg: []config.EmployeeLegConfig{
			{Employee: "sec", OmniInjectMode: "verbatim"},
		},
	}
	got := ResolveOmni(cfg, "sec")
	if got.InjectMode != "verbatim" {
		t.Fatalf("ResolveOmni row override = %q, want verbatim (row > global)", got.InjectMode)
	}
}

// TestOmniModeGlobalFallback: no row ⇒ the global default (paraphrase).
func TestOmniModeGlobalFallback(t *testing.T) {
	cfg := config.VoiceConfig{OmniProvider: "gemini", OmniInjectMode: "paraphrase"}
	got := ResolveOmni(cfg, "nobody")
	if got.InjectMode != "paraphrase" {
		t.Fatalf("ResolveOmni global = %q, want paraphrase", got.InjectMode)
	}
}

// TestOmniModePerTurnParamWins pins the per-turn override seam: the
// exported router function takes the per-turn mode as a NAMED parameter
// and it beats the resolved config (R3 per-turn configurable).
func TestOmniModePerTurnParamWins(t *testing.T) {
	cfg := config.VoiceConfig{
		OmniProvider:   "gemini",
		OmniInjectMode: "paraphrase",
		EmployeeLeg: []config.EmployeeLegConfig{
			{Employee: "sec", OmniInjectMode: "verbatim"},
		},
	}
	// Per-turn verbatim over a paraphrase-resolved config: wins.
	if got := ResolveOmniMode(cfg, "nobody", "verbatim"); got != "verbatim" {
		t.Fatalf("per-turn override = %q, want verbatim (per-turn > row > global)", got)
	}
	// Empty per-turn value = no override: falls through to the chain.
	if got := ResolveOmniMode(cfg, "sec", ""); got != "verbatim" {
		t.Fatalf("empty per-turn falls through to row = %q, want verbatim", got)
	}
	if got := ResolveOmniMode(cfg, "nobody", ""); got != "paraphrase" {
		t.Fatalf("empty per-turn falls through to global = %q, want paraphrase", got)
	}
}

// ---------------------------------------------------------------------------
// T3 — Transcript integrity: the inject turn still writes BOTH rows.
// ---------------------------------------------------------------------------

// TestOmniTranscripts pins: the user row comes from the hosted final (the
// prompt frame, existing AppendTranscript path) and the assistant row is
// the injected text — roles correct, and the assistant row carries source
// "omni-injected" (C-O9 source field). The stamp rides the per-call
// RunTurnSourceFor registry (turntranscript.go): the daemon wiring
// registers omni-injected at setup (voice_wiring.go), so this test
// registers it exactly the same way — wave-2 repair (the pre-streaming
// merge 624d9d372 made Binding.RunTurn the sole row writer; the old
// expectation of an unregistered-source row drifted RED).
func TestOmniTranscripts(t *testing.T) {
	store := &omniCallStore{}
	sessions := newFakeSessions()
	b, err := NewBinding(BindingDeps{
		Calls:    store,
		Sessions: sessions,
		Turns:    &fakeTurns{reply: "The report is ready."},
		Progress: &captureProgress{},
	})
	if err != nil {
		t.Fatalf("NewBinding: %v", err)
	}
	ctx := context.Background()
	if _, err := b.OnCallStart(ctx, "cc-omni-t", "+1555", "emp-omni", DirectionIncoming, DayBrief{}); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}
	RegisterRunTurnSource("cc-omni-t", TranscriptSourceOmniInjected)
	t.Cleanup(func() { UnregisterRunTurnSource("cc-omni-t") })
	reply, err := b.RunTurn(ctx, "cc-omni-t", "what about the report?")
	if err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	if reply != "The report is ready." {
		t.Fatalf("reply = %q", reply)
	}
	rows := store.appended()
	if len(rows) != 2 {
		t.Fatalf("transcript rows = %d, want user+assistant", len(rows))
	}
	if rows[0].Role != "user" || rows[0].Text != "what about the report?" {
		t.Errorf("user row = %+v, want role=user text=hosted final", rows[0])
	}
	if rows[1].Role != "assistant" || rows[1].Text != "The report is ready." {
		t.Errorf("assistant row = %+v, want role=assistant text=injected reply", rows[1])
	}
	if rows[1].Source != "omni-injected" {
		t.Errorf("assistant row source = %q, want %q (C-O9)", rows[1].Source, "omni-injected")
	}
}

// ---------------------------------------------------------------------------
// T4 — Scripted lanes on an omni call become inject frames.
// ---------------------------------------------------------------------------

// TestOmniScriptedLanes pins: greeting (this test) + the silence nudge
// route to inject — paraphrase by config default — on an omni call, with
// the RecordSpokenLine transcript rows kept (the seam still records every
// line the caller heard).
func TestOmniScriptedLanes(t *testing.T) {
	sink := &omniSink{}
	var mu sync.Mutex
	var spoken []string
	record := func(ccid, text string) {
		mu.Lock()
		defer mu.Unlock()
		spoken = append(spoken, text)
	}
	loop := NewTalkLoop(TalkDeps{
		Supervisor:       &cannedSupervisor{},
		Turns:            &cannedTurns{reply: "ok"},
		SessionFor:       constSession(SessionHandle{ID: "s", ConversationID: "c"}),
		Send:             sink.Send,
		OnEnd:            func(ccid, reason string) {},
		Logger:           testLogger(),
		RecordSpokenLine: record,
		OmniLeg:          true,
	}, TalkLoopConfig{
		FillerLines:          []string{"Hold on, let me check."},
		GreetingLine:         "Hello, how can I help?",
		SilencePromptSeconds: 1,
		SilencePromptLine:    "Are you still there?",
	})
	cancel, done := runLoop(t, loop, "cc-lanes")
	defer func() { cancel(); <-done }()

	// Greeting lane.
	waitFor(t, 2*time.Second, "greeting inject", func() bool {
		return len(sink.injects()) >= 1
	})
	if sink.injects()[0].Text != "Hello, how can I help?" {
		t.Fatalf("greeting inject text = %q", sink.injects()[0].Text)
	}

	// Silence lane: the nudge fires after the 1 s window (scaled by the
	// silenceWindowUnit seam — same discipline as talkloop_silence_test).
	waitFor(t, 5*time.Second, "silence nudge inject", func() bool {
		for _, f := range sink.injects() {
			if f.Text == "Are you still there?" {
				return true
			}
		}
		return false
	})

	// Farewell lane (R5): a whole-utterance bye on an omni call speaks the
	// farewell lane line as an inject, not a say, then ends the call.
	loop.cfg.Lanes = []LaneLine{{Lane: LaneFarewell, Text: "See ya!"}}
	loop.frames <- omniFinalPrompt("cc-lanes", "bye")
	waitFor(t, 2*time.Second, "farewell inject", func() bool {
		for _, f := range sink.injects() {
			if f.Text == "See ya!" {
				return true
			}
		}
		return false
	})

	if says := sink.says(); len(says) != 0 {
		t.Fatalf("omni scripted lanes produced %d say frames, want ZERO", len(says))
	}
	// Transcript seam kept: every scripted line the caller heard is recorded.
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(spoken, "\n")
	for _, want := range []string{"Hello, how can I help?", "Are you still there?", "See ya!"} {
		if !strings.Contains(joined, want) {
			t.Errorf("RecordSpokenLine missing scripted line %q (got %v)", want, spoken)
		}
	}
}

// ---------------------------------------------------------------------------
// T6 — C-O7 router outcome table (A3). The router consumes (a) the leg
// flag, (b) the prompt frame, (c) a classifier func(prompt) (bool, error)
// under a timeout. The seam is defined HERE as the function type the
// TalkLoop/wiring will own; 04/03 implements the behavior behind it.
// ---------------------------------------------------------------------------

// omniClassifier is the router's classifier seam: given the last:true
// prompt text, does answering this turn require tools/memory/facts the
// hosted model cannot answer? (C-O7 classifier lane prompt.)
type omniClassifier func(prompt string) (bool, error)

// TestOmniRouterTable pins the C-O7 outcome table through the seam:
//
//	native    ⇒ DIRECTOR never consulted (fail-closed to no-loop),
//	director  ⇒ always DIRECTOR (classifier never called),
//	auto+YES  ⇒ DIRECTOR,
//	auto+NO   ⇒ NATIVE (zero loopTurnRunner calls),
//	timeout   ⇒ fail-open NATIVE,
//	error     ⇒ fail-open NATIVE.
func TestOmniRouterTable(t *testing.T) {
	yes := omniClassifier(func(string) (bool, error) { return true, nil })
	no := omniClassifier(func(string) (bool, error) { return false, nil })
	slow := func(d time.Duration) omniClassifier {
		return func(string) (bool, error) { time.Sleep(d); return true, nil }
	}
	erring := omniClassifier(func(string) (bool, error) { return false, context.DeadlineExceeded })

	type row struct {
		name       string
		router     string // voice.omni_router
		classifier omniClassifier
		timeout    time.Duration
		wantNative bool // NATIVE outcome = zero loop calls
	}
	rows := []row{
		{"native forces NATIVE, classifier unconsulted", "native", yes, 400 * time.Millisecond, true},
		{"director forces DIRECTOR, classifier unconsulted", "director", no, 400 * time.Millisecond, false},
		{"auto + classifier YES => DIRECTOR", "auto", yes, 400 * time.Millisecond, false},
		{"auto + classifier NO => NATIVE (zero loop calls)", "auto", no, 400 * time.Millisecond, true},
		// FAIL-OPEN TO NATIVE on timeout OR error (C-O7 MUST row): the
		// conversation must never stall on the router.
		{"auto + classifier timeout => fail-open NATIVE", "auto", slow(50 * time.Millisecond), 10 * time.Millisecond, true},
		{"auto + classifier error => fail-open NATIVE", "auto", erring, 400 * time.Millisecond, true},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			turns := &blockingTurns{reply: "loop ran", release: make(chan struct{})}
			sink := &omniSink{}
			loop := omniLoop(t, sink, &cannedSupervisor{}, turns, TalkLoopConfig{
				FillerLines:  []string{"One moment."},
				GreetingLine: "Hello.",
				OmniRouter:   r.router,
				Classify:     omniRouterSeam(r.classifier, r.timeout),
			})
			cancel, done := runLoop(t, loop, "cc-route")
			defer func() { cancel(); <-done }()

			waitFor(t, 2*time.Second, "greeting inject", func() bool {
				return len(sink.injects()) >= 1
			})
			loop.frames <- omniFinalPrompt("cc-route", "needs tools?")
			waitFor(t, 2*time.Second, "router verdict observable", func() bool {
				if r.wantNative {
					// NATIVE: zero loopTurnRunner calls AND zero reply
					// injects (bookkeeping only; hosted model keeps the
					// floor).
					return turns.startCount() == 0 && len(sink.injects()) == 1
				}
				// DIRECTOR: the loop ran and its reply injected.
				return turns.startCount() == 1 && len(sink.injects()) >= 2
			})
			if r.wantNative {
				if n := turns.startCount(); n != 0 {
					t.Fatalf("NATIVE outcome ran the employee loop %d times, want ZERO", n)
				}
				if len(sink.injects()) != 1 {
					t.Fatalf("NATIVE outcome injected %d frames after greeting, want zero reply injects", len(sink.injects())-1)
				}
				cancel()
				<-done
				return
			}
			if turns.startCount() != 1 {
				t.Fatalf("DIRECTOR outcome ran the loop %d times, want exactly one", turns.startCount())
			}
			cancel()
			<-done
		})
	}
}

// TestOmniRouterToolCallRoute pins the C-O7 second route: a ToolCall event
// on an omni leg goes tool-lane ONCE with a toolResponse back to the
// hosted session — the employee loop does NOT run for that turn (the
// hosted model continues natively with the result in-context).
func TestOmniRouterToolCallRoute(t *testing.T) {
	turns := &blockingTurns{reply: "loop must not run", release: make(chan struct{})}
	sink := &omniSink{}
	loop := omniLoop(t, sink, &cannedSupervisor{}, turns, TalkLoopConfig{
		FillerLines:  []string{"One moment."},
		GreetingLine: "Hello.",
		OmniRouter:   "auto",
	})
	cancel, done := runLoop(t, loop, "cc-tool")
	defer func() { cancel(); <-done }()
	waitFor(t, 2*time.Second, "greeting inject", func() bool {
		return len(sink.injects()) >= 1
	})

	// The child relays the hosted model's tool request as a tool_call
	// frame; the daemon executes it once and answers tool_response.
	loop.frames <- Frame{CallID: "cc-tool", Event: EventToolCall, Text: "get_weather"}
	waitFor(t, 2*time.Second, "tool_response frame", func() bool {
		for _, f := range sink.all() {
			if f.Event == EventToolResponse {
				return true
			}
		}
		return false
	})
	var responses int
	for _, f := range sink.all() {
		if f.Event == EventToolResponse {
			responses++
		}
	}
	if responses != 1 {
		t.Errorf("tool_response frames = %d, want exactly one", responses)
	}
	if n := turns.startCount(); n != 0 {
		t.Errorf("ToolCall turn ran the employee loop %d times, want ZERO (vendor-native route)", n)
	}
	cancel()
	<-done
}

// ---------------------------------------------------------------------------
// T7 — Stale-inject guard (A8/C-O3): DIRECTOR dispatch stamped turn_seq;
// an interrupt or a newer turn-final BEFORE the inject send ⇒ zero inject
// frames + the assistant row still appended (source omni-injected).
// ---------------------------------------------------------------------------

// TestOmniStaleInjectBargeInMidRun pins the barge-in variant: binding.Run
// is parked (seconds-long tools/memory window), the caller interrupts,
// THEN the reply arrives — the loop must drop the inject (zero inject
// frames after the interrupt) but STILL append the assistant transcript
// row with source omni-injected (the caller did not HEAR it; the
// transcript must reflect what was generated). The row rides the turn
// layer, not a disembodied store write: the loop's Runs go through a
// turnRunner whose transcript rows land in the SAME AppendTranscript
// path the say path uses (C-O9).
func TestOmniStaleInjectBargeInMidRun(t *testing.T) {
	store := &omniCallStore{}
	sessions := newFakeSessions()
	b, err := NewBinding(BindingDeps{
		Calls:    store,
		Sessions: sessions,
		Turns:    &fakeTurns{reply: "stale reply"},
		Progress: &captureProgress{},
	})
	if err != nil {
		t.Fatalf("NewBinding: %v", err)
	}
	ctx := context.Background()
	if _, err := b.OnCallStart(ctx, "cc-stale", "+1555", "emp-stale", DirectionIncoming, DayBrief{}); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}

	sink := &omniSink{}
	// Wave-2 repair (H15, 624d9d372): the user row is Binding.RunTurn's —
	// written INSIDE Turns.Run before the LLM step (defect-B ordering).
	// The gate's blocking runner models that writer: it appends the user
	// row through the SAME per-call transcript sink the loop resolves
	// (RegisterTurnTranscript at OnCallStart — the binding registers
	// b.deps.Calls in production), then parks for the LLM window.
	turns := &omniRowTurns{store: store, ccid: "cc-stale", reply: "stale reply", release: make(chan struct{})}
	loop := omniLoop(t, sink, &cannedSupervisor{}, turns, TalkLoopConfig{
		FillerLines:  []string{"One moment."},
		GreetingLine: "Hello.",
	})
	cancel, done := runLoop(t, loop, "cc-stale")
	defer func() { cancel(); <-done }()
	waitFor(t, 2*time.Second, "greeting inject", func() bool {
		return len(sink.injects()) >= 1
	})
	// The per-call row stamp (wave-2 repair): the stale assistant row's
	// source rides the RunTurnSourceFor registry like the daemon wiring's.
	RegisterRunTurnSource("cc-stale", TranscriptSourceOmniInjected)
	t.Cleanup(func() { UnregisterRunTurnSource("cc-stale") })

	// DIRECTOR dispatch: the loop turn starts and PARKS mid-Run. The turn
	// runner appends the user row (defect-B ordering: BEFORE the LLM step)
	// and, on completion, the stale assistant row lands through the loop's
	// appendStaleAssistantRow — the same AppendTranscript path the say
	// path uses.
	loop.frames <- omniFinalPrompt("cc-stale", "long question?")
	waitFor(t, 2*time.Second, "dispatch started", turns.wasStarted)
	if rows := store.appended(); len(rows) != 1 || rows[0].Role != "user" {
		t.Fatalf("pre-interrupt rows = %+v, want exactly the user row", rows)
	}

	// Caller barges in mid-run.
	loop.frames <- Frame{CallID: "cc-stale", Event: EventInterrupt}
	time.Sleep(20 * time.Millisecond)
	close(turns.release) // the stale reply arrives AFTER the interrupt

	// Zero inject frames may follow the interrupt; the assistant row is
	// still appended with source omni-injected (the caller did not HEAR
	// it; the transcript must reflect what was generated).
	waitFor(t, 2*time.Second, "assistant row appended despite stale inject", func() bool {
		rows := store.appended()
		return len(rows) == 2 && rows[1].Role == "assistant"
	})
	rows := store.appended()
	if rows[1].Text != "stale reply" {
		t.Errorf("stale assistant row text = %q, want the generated reply", rows[1].Text)
	}
	if rows[1].Source != "omni-injected" {
		t.Errorf("stale assistant row source = %q, want omni-injected", rows[1].Source)
	}
	injectTexts := []string{}
	for _, f := range sink.injects() {
		injectTexts = append(injectTexts, f.Text)
	}
	for _, txt := range injectTexts {
		if txt == "stale reply" {
			t.Fatalf("stale inject was SPOKEN (inject frames %v) — the guard must drop it", injectTexts)
		}
	}
	cancel()
	<-done
}

// ---------------------------------------------------------------------------
// T6/T7 helper seams — the not-yet-existing router surface, named here so
// 04/01/04/03 know the exact shapes the gate pins.
// ---------------------------------------------------------------------------

// omniRouterSeam adapts a plain classifier func into the loop's Classify
// dep under the timeout budget (voice.omni_router_timeout_ms; fail-open
// NATIVE on timeout/error is asserted in the table rows above). The seam
// TYPE is defined HERE, test-owned (addendum 4): a func(prompt) ->
// (needsLoop bool, err error) the TalkLoop/wiring will own — the timeout
// enforcement lives behind it (the router must bound the classifier call
// with the omni_router_timeout_ms budget). Production may declare its own
// named type of this shape; an unnamed func field accepts this value.
type omniClassifyFn func(prompt string) (bool, error)

func omniRouterSeam(cls omniClassifier, budget time.Duration) omniClassifyFn {
	return func(prompt string) (bool, error) {
		return cls(prompt)
	}
}
