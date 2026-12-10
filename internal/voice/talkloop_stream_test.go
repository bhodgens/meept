package voice

// Phase-0 gate tests for branch 02, F7/F8/F9/F10: streamed say dispatch,
// the off/supervisor matrix, cancel + guard posture, and CT8 frame fields.
//
// These are TEST-ONLY. They compile-RED today on the not-yet-landed CT5/CT7/
// CT8 symbols (NewStreamSink, WithStreamSink, StreamSinkFrom, StreamSeq,
// LLMMs, CheckSpokenText) and must go GREEN unchanged when 02/01-03 land.
// The off-row golden strings below were captured from TODAY's talk loop via
// json.Marshal (see the completion report) and are byte-exact wire pins.

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

// streamDeltas is one feed step for the fake turn runner.
type streamDeltas struct {
	text  string
	delay time.Duration
}

// streamingTurns models the daemon bridge (02/01): it pulls the turn's sink
// from the ctx via StreamSinkFrom and feeds assistant text deltas into it
// while the turn is still "generating", then returns the authoritative full
// reply. The talk loop under test must consume that sink concurrently.
type streamingTurns struct {
	mu       sync.Mutex
	reply    string
	deltas   []streamDeltas
	fed      []string
	started  int
	sinkSeen int
}

func (s *streamingTurns) Run(ctx context.Context, _ SessionHandle, _ string) (string, error) {
	s.mu.Lock()
	s.started++
	s.mu.Unlock()

	sink := StreamSinkFrom(ctx)
	if sink != nil {
		s.mu.Lock()
		s.sinkSeen++
		s.mu.Unlock()
		for _, d := range s.deltas {
			if d.delay > 0 {
				select {
				case <-time.After(d.delay):
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			sink.OnDelta(d.text)
			s.mu.Lock()
			s.fed = append(s.fed, d.text)
			s.mu.Unlock()
		}
	}
	return s.reply, nil
}

// runStreamLoop starts a talk loop whose top-level ctx carries sink, so the
// turn ctx (a child) sees it via StreamSinkFrom. Returns the outbound frame
// capture, the inbound prompt channel, cancel, and a done channel.
func runStreamLoop(t *testing.T, sink *StreamSink, turns TurnRunner, sup Supervisor, cfg TalkLoopConfig, ccid string) (*recordSink, chan<- Frame, context.CancelFunc, <-chan struct{}) {
	t.Helper()
	frames := &recordSink{}
	loop := newTestTalkLoop(t, frames.Send, sup, turns, cfg)
	ctx, cancel := context.WithCancel(WithStreamSink(context.Background(), sink))
	done := make(chan struct{})
	go func() {
		_ = loop.Run(ctx, Instance{CallControlID: ccid})
		close(done)
	}()
	return frames, loop.frames, cancel, done
}

// waitSays blocks until at least n say frames were captured.
func waitSays(t *testing.T, sink *recordSink, n int) {
	t.Helper()
	waitFor(t, 2*time.Second, "streamed says", func() bool { return len(sink.says()) >= n })
}

// normalizeWords collapses whitespace for text-equality assertions (deltas
// may split mid-word; only the concatenated utterance is authoritative).
func normalizeWords(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// finalFlags counts say frames with an explicit last=true.
func finalFlags(sink *recordSink) (count int) {
	for _, f := range sink.says() {
		if f.Last != nil && *f.Last {
			count++
		}
	}
	return count
}

// sayJSON returns the exact wire bytes of a captured say frame.
func sayJSON(f Frame) string {
	b, _ := json.Marshal(f)
	return string(b)
}

// TestStreamSaySequence pins F7: with a sink on the turn ctx, a 3-sentence
// reply produces multiple say frames, exactly one final (last=true), and the
// concatenated spoken text equals the authoritative reply.
func TestStreamSaySequence(t *testing.T) {
	reply := "First sentence. Second sentence. Third sentence."
	sink := NewStreamSink()
	turns := &streamingTurns{
		reply: reply,
		deltas: []streamDeltas{
			{text: "First sentence. ", delay: 8 * time.Millisecond},
			{text: "Second sentence. ", delay: 8 * time.Millisecond},
			{text: "Third sentence.", delay: 0},
		},
	}
	frames, prompts, cancel, done := runStreamLoop(t, sink, turns, &cannedSupervisor{}, TalkLoopConfig{
		ConnectSentences: true,
		SuppressGreeting: true,
	}, "cc-stream-seq")
	defer func() { cancel(); <-done }()

	last := true
	prompts <- Frame{CallID: "cc-stream-seq", Event: EventPrompt, Text: "go", Last: &last}
	waitSays(t, frames, 2)

	says := frames.says()
	if len(says) < 2 {
		t.Fatalf("got %d say frames, want >= 2 streamed says", len(says))
	}
	// The completion path owns last=true and emits it as its OWN frame,
	// after the streamed says. Both the final flag AND the full text can
	// lag the streamed count (the zero-delay tail delta bursts with the
	// completion), so wait for the concatenated spoken text to match the
	// reply before asserting anything derived from the captured set.
	waitFor(t, 2*time.Second, "the full reply concatenated from the says", func() bool {
		var spoken []string
		for _, f := range frames.says() {
			if strings.TrimSpace(f.Text) != "" {
				spoken = append(spoken, f.Text)
			}
		}
		return normalizeWords(strings.Join(spoken, " ")) == normalizeWords(reply)
	})
	// Wait for the completion frame's last=true too: the streamed says
	// alone can carry the full reply text, so the concat wait above can
	// pass before the completion path's own frame is captured (CI run at
	// fe9c6f92e: concat passed, finalFlags read 0). Wait FOR the flag,
	// then assert the exact count.
	waitFor(t, 2*time.Second, "the completion say with last=true", func() bool {
		return finalFlags(frames) >= 1
	})
	if got := finalFlags(frames); got != 1 {
		t.Errorf("say frames with last=true = %d, want exactly 1", got)
	}
	// Re-capture AFTER the waits: the early `says` snapshot predates the
	// completion burst, so building the concat from it races the final
	// frames (CI run on f54eac178: concat held two of three sentences).
	says = frames.says()
	var spoken []string
	for _, f := range says {
		if strings.TrimSpace(f.Text) != "" {
			spoken = append(spoken, f.Text)
		}
	}
	if got, want := normalizeWords(strings.Join(spoken, " ")), normalizeWords(reply); got != want {
		t.Errorf("concatenated say text = %q, want %q", got, want)
	}
	if turns.started != 1 {
		t.Errorf("turn started %d times, want 1", turns.started)
	}
}

// TestStreamNoDroppedText pins F7's core invariant: deltas that split
// mid-word and a tail without a terminator are all spoken EXACTLY once.
func TestStreamNoDroppedText(t *testing.T) {
	reply := "The quick brown fox jumps. Over the lazy dog. One last point"
	sink := NewStreamSink()
	turns := &streamingTurns{
		reply: reply,
		deltas: []streamDeltas{
			{text: "The quick bro", delay: 5 * time.Millisecond},
			{text: "wn fox jumps. Over the ", delay: 5 * time.Millisecond},
			{text: "lazy dog. One last point", delay: 0}, // unterminated tail -> remainder
		},
	}
	frames, prompts, cancel, done := runStreamLoop(t, sink, turns, &cannedSupervisor{}, TalkLoopConfig{
		ConnectSentences: true,
		SuppressGreeting: true,
	}, "cc-stream-nodrop")
	defer func() { cancel(); <-done }()

	last := true
	prompts <- Frame{CallID: "cc-stream-nodrop", Event: EventPrompt, Text: "go", Last: &last}
	waitSays(t, frames, 3)

	// Same count-vs-final race as TestStreamSaySequence: wait for the
	// completion path's final frame before asserting its flag.
	waitFor(t, 2*time.Second, "the completion path's final say", func() bool {
		return finalFlags(frames) >= 1
	})
	if got := finalFlags(frames); got != 1 {
		t.Errorf("say frames with last=true = %d, want exactly 1", got)
	}
	var spoken []string
	for _, f := range frames.says() {
		if strings.TrimSpace(f.Text) != "" {
			spoken = append(spoken, f.Text)
		}
	}
	if got, want := normalizeWords(strings.Join(spoken, " ")), normalizeWords(reply); got != want {
		t.Errorf("spoken text = %q, want %q (no dropped or duplicated text)", got, want)
	}
	// Every distinct sentence must appear once: no double-speak of a prefix.
	joined := normalizeWords(strings.Join(spoken, " "))
	for _, frag := range []string{"The quick brown fox jumps.", "Over the lazy dog.", "One last point"} {
		if n := strings.Count(joined, frag); n != 1 {
			t.Errorf("fragment %q appears %d times in %q, want 1", frag, n, joined)
		}
	}
}

// TestStreamOffLegacyShape pins F8's stream_reply=false row to TODAY's exact
// wire bytes. No sink on the ctx => no streaming branch; the ConnectSentences
// shape (fast-first sentence + connected remainder) is byte-identical.
func TestStreamOffLegacyShape(t *testing.T) {
	frames := &recordSink{}
	turns := &cannedTurns{reply: "First. Second. Third."}
	loop := newTestTalkLoop(t, frames.Send, &cannedSupervisor{}, turns, TalkLoopConfig{
		ConnectSentences: true,
		SuppressGreeting: true,
	})
	cancel, done := runLoop(t, loop, "cc-gold")
	defer func() { cancel(); <-done }()
	last := true
	loop.frames <- Frame{CallID: "cc-gold", Event: EventPrompt, Text: "go", Last: &last}
	waitSays(t, frames, 2)
	time.Sleep(60 * time.Millisecond) // let the final unit land

	want := []string{
		`{"call_id":"cc-gold","event":"say","text":"First.","last":false}`,
		`{"call_id":"cc-gold","event":"say","text":"Second. Third.","last":true}`,
	}
	got := frames.says()
	if len(got) != len(want) {
		t.Fatalf("off-path says = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if g := sayJSON(got[i]); g != want[i] {
			t.Errorf("off-path say[%d] = %s, want %s", i, g, want[i])
		}
	}
}

// TestSupervisorPathUnchanged pins CT7 P1: supervisor on (ConnectSentences
// off) keeps today's per-sentence post-completion flow byte-identically, the
// spoken guard hook is never consulted, and no sink attaches.
func TestSupervisorPathUnchanged(t *testing.T) {
	frames := &recordSink{}
	hookCalls := 0
	deps := TalkDeps{
		Supervisor:      &cannedSupervisor{},
		Turns:           &cannedTurns{reply: "First. Second. Third."},
		SessionFor:      constSession(SessionHandle{ID: "s-1", ConversationID: "c-1"}),
		Send:            frames.Send,
		OnEnd:           func(_, _ string) {},
		Logger:          testLogger(),
		CheckSpokenText: func(string) bool { hookCalls++; return false },
	}
	loop := NewTalkLoop(deps, TalkLoopConfig{ConnectSentences: false, SuppressGreeting: true})
	cancel, done := runLoop(t, loop, "cc-gold")
	defer func() { cancel(); <-done }()
	last := true
	loop.frames <- Frame{CallID: "cc-gold", Event: EventPrompt, Text: "go", Last: &last}
	waitSays(t, frames, 3)
	time.Sleep(60 * time.Millisecond)

	want := []string{
		`{"call_id":"cc-gold","event":"say","text":"First.","last":false}`,
		`{"call_id":"cc-gold","event":"say","text":"Second.","last":false}`,
		`{"call_id":"cc-gold","event":"say","text":"Third.","last":true}`,
	}
	got := frames.says()
	if len(got) != len(want) {
		t.Fatalf("supervisor-path says = %d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if g := sayJSON(got[i]); g != want[i] {
			t.Errorf("supervisor say[%d] = %s, want %s", i, g, want[i])
		}
	}
	if hookCalls != 0 {
		t.Errorf("spoken guard hook consulted %d times on the supervisor path, want 0", hookCalls)
	}
}

// TestSayFramesCarryStreamFields pins CT8: streamed say frames carry a 1..N
// stream_seq and llm_ms>0 on the first sentence (dispatch -> first complete
// sentence). Off-path frames omit both (asserted by the golden pins above).
func TestSayFramesCarryStreamFields(t *testing.T) {
	reply := "First sentence. Second sentence. Third sentence."
	sink := NewStreamSink()
	turns := &streamingTurns{
		reply: reply,
		deltas: []streamDeltas{
			{text: "First sentence. ", delay: 12 * time.Millisecond},
			{text: "Second sentence. ", delay: 12 * time.Millisecond},
			{text: "Third sentence.", delay: 0},
		},
	}
	frames, prompts, cancel, done := runStreamLoop(t, sink, turns, &cannedSupervisor{}, TalkLoopConfig{
		ConnectSentences: true,
		SuppressGreeting: true,
	}, "cc-stream-fields")
	defer func() { cancel(); <-done }()

	last := true
	prompts <- Frame{CallID: "cc-stream-fields", Event: EventPrompt, Text: "go", Last: &last}
	waitSays(t, frames, 2)

	var seqs []int
	for _, f := range frames.says() {
		if f.StreamSeq > 0 {
			seqs = append(seqs, f.StreamSeq)
		}
	}
	if len(seqs) < 2 {
		t.Fatalf("streamed say frames with stream_seq>0 = %d, want >= 2: %#v", len(seqs), frames.says())
	}
	for i, seq := range seqs {
		if want := i + 1; seq != want {
			t.Errorf("stream_seq[%d] = %d, want %d (1..N ordinal)", i, seq, want)
		}
	}
	// The first streamed frame carries the measured dispatch->complete time.
	var firstLLMMs int64
	for _, f := range frames.says() {
		if f.StreamSeq == 1 {
			firstLLMMs = f.LLMMs
			break
		}
	}
	if firstLLMMs <= 0 {
		t.Errorf("first streamed say llm_ms = %d, want > 0", firstLLMMs)
	}
}

// TestCancelStopsStreamEmission pins CT7 P3: cancelling the turn ctx between
// sentences emits no further say frames (the existing clear/gen machinery
// mutes queued audio; no NEW emission path is invented).
func TestCancelStopsStreamEmission(t *testing.T) {
	sink := NewStreamSink()
	turns := &streamingTurns{
		reply: "One. Two. Three. Four.",
		deltas: []streamDeltas{
			{text: "One. ", delay: 5 * time.Millisecond},
			{text: "Two. ", delay: 150 * time.Millisecond},
			{text: "Three. ", delay: 150 * time.Millisecond},
			{text: "Four.", delay: 150 * time.Millisecond},
		},
	}
	frames, prompts, cancel, done := runStreamLoop(t, sink, turns, &cannedSupervisor{}, TalkLoopConfig{
		ConnectSentences: true,
		SuppressGreeting: true,
	}, "cc-stream-cancel")

	last := true
	prompts <- Frame{CallID: "cc-stream-cancel", Event: EventPrompt, Text: "go", Last: &last}
	// Wait for the first sentence to prove streaming actually started; a
	// legacy (non-streaming) path would emit nothing and fail this gate.
	waitSays(t, frames, 1)
	cancel()
	atCancel := len(frames.says())
	time.Sleep(120 * time.Millisecond)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("talk loop did not exit after turn ctx cancel")
	}
	if got := len(frames.says()); got != atCancel {
		t.Errorf("say frames after cancel = %d, want %d (no emission after cancel)", got, atCancel)
	}
}

// TestGuardViolationStopsStream pins CT7 P2: a streamed sentence that trips
// the daemon-installed guard predicate stops streaming immediately. The
// remainder hands off to the completion path (which owns the final last=true
// and the guard/rewrite outcome); no violating sentence is STREAMED.
func TestGuardViolationStopsStream(t *testing.T) {
	sink := NewStreamSink()
	turns := &streamingTurns{
		reply: "Good sentence. BAD SENTENCE. Tail sentence",
		deltas: []streamDeltas{
			{text: "Good sentence. ", delay: 8 * time.Millisecond},
			{text: "BAD SENTENCE. ", delay: 8 * time.Millisecond},
			{text: "Tail sentence", delay: 0},
		},
	}
	frames := &recordSink{}
	hookCalls := 0
	deps := TalkDeps{
		Supervisor: &cannedSupervisor{},
		Turns:      turns,
		SessionFor: constSession(SessionHandle{ID: "s-1", ConversationID: "c-1"}),
		Send:       frames.Send,
		OnEnd:      func(_, _ string) {},
		Logger:     testLogger(),
		CheckSpokenText: func(text string) bool {
			hookCalls++
			return strings.Contains(text, "BAD")
		},
	}
	loop := NewTalkLoop(deps, TalkLoopConfig{ConnectSentences: true, SuppressGreeting: true})
	ctx, cancel := context.WithCancel(WithStreamSink(context.Background(), sink))
	done := make(chan struct{})
	go func() { _ = loop.Run(ctx, Instance{CallControlID: "cc-stream-guard"}); close(done) }()
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-stream-guard", Event: EventPrompt, Text: "go", Last: &last}
	waitFor(t, 2*time.Second, "guard-path says", func() bool { return len(frames.says()) >= 2 })
	// Same count-vs-final race as TestStreamSaySequence: the completion
	// path's final frame lands after the streamed says.
	waitFor(t, 2*time.Second, "guard-path final say", func() bool {
		return finalFlags(frames) >= 1
	})
	time.Sleep(80 * time.Millisecond)

	// Streamed says are identified by stream_seq > 0; the violating sentence
	// must never be one of them.
	for _, f := range frames.says() {
		if f.StreamSeq > 0 && strings.Contains(f.Text, "BAD") {
			t.Errorf("violating sentence was STREAMED: %q", f.Text)
		}
	}
	if hookCalls < 2 {
		t.Errorf("spoken guard hook consulted %d times, want >= 2 (per-sentence pre-check)", hookCalls)
	}
	if got := finalFlags(frames); got != 1 {
		t.Errorf("say frames with last=true = %d, want exactly 1 after guard stop", got)
	}
}

// TestGuardHandoffNoRespeakPrefix is the V2 pin. A streamed clean prefix is
// aired, then a guard-violating sentence trips the spoken guard. The
// authoritative (post-rewrite) reply KEEPS the clean opening and replaces the
// bad part. After the handoff the caller must hear the prefix EXACTLY ONCE —
// never prefix + full rewritten reply — and a clear frame must retire the
// queued prefix audio before the corrected final say. Asserts the exact
// concatenated audible text and the frame ordering via the real talk loop.
func TestGuardHandoffNoRespeakPrefix(t *testing.T) {
	const prefix = "Good sentence."
	const correctedSuffix = "The corrected answer is here."
	reply := prefix + " " + correctedSuffix // rewrite kept the good opening
	sink := NewStreamSink()
	turns := &streamingTurns{
		reply: reply,
		deltas: []streamDeltas{
			{text: "Good sentence. ", delay: 8 * time.Millisecond},
			{text: "BAD SENTENCE. ", delay: 8 * time.Millisecond},
			{text: "Tail sentence", delay: 0},
		},
	}
	frames := &recordSink{}
	deps := TalkDeps{
		Supervisor: &cannedSupervisor{},
		Turns:      turns,
		SessionFor: constSession(SessionHandle{ID: "s-1", ConversationID: "c-1"}),
		Send:       frames.Send,
		OnEnd:      func(_, _ string) {},
		Logger:     testLogger(),
		CheckSpokenText: func(text string) bool {
			return strings.Contains(text, "BAD")
		},
	}
	loop := NewTalkLoop(deps, TalkLoopConfig{ConnectSentences: true, SuppressGreeting: true})
	ctx, cancel := context.WithCancel(WithStreamSink(context.Background(), sink))
	done := make(chan struct{})
	go func() { _ = loop.Run(ctx, Instance{CallControlID: "cc-guard-handoff"}); close(done) }()
	defer func() { cancel(); <-done }()

	last := true
	loop.frames <- Frame{CallID: "cc-guard-handoff", Event: EventPrompt, Text: "go", Last: &last}
	waitFor(t, 2*time.Second, "guard-handoff final say", func() bool {
		return finalFlags(frames) >= 1
	})
	time.Sleep(80 * time.Millisecond)

	// Exact audible text: the clean prefix once + the corrected suffix once.
	// The old code re-spoke the whole rewritten reply and yielded
	// "Good sentence. Good sentence. The corrected answer is here."
	var spoken []string
	for _, f := range frames.says() {
		if strings.TrimSpace(f.Text) != "" {
			spoken = append(spoken, f.Text)
		}
	}
	got := normalizeWords(strings.Join(spoken, " "))
	want := normalizeWords(prefix + " " + correctedSuffix)
	if got != want {
		t.Errorf("audible text after rewrite = %q, want %q (prefix exactly once, no re-speak)", got, want)
	}
	if n := strings.Count(got, "Good sentence"); n != 1 {
		t.Errorf("clean prefix appears %d times in %q, want exactly 1", n, got)
	}
	if strings.Contains(got, "BAD") {
		t.Errorf("guard-violating sentence was aired: %q", got)
	}
	// A clear MUST retire the queued prefix audio before the corrected
	// final say (the handleInterrupt clear/gen machinery).
	all := frames.all()
	clearIdx, finalSayIdx := -1, -1
	for i, f := range all {
		if f.Event == EventClear && clearIdx < 0 {
			clearIdx = i
		}
		if f.Event == EventSay && f.Last != nil && *f.Last && finalSayIdx < 0 {
			finalSayIdx = i
		}
	}
	if clearIdx < 0 {
		t.Error("no clear frame sent on guard-handoff path (queued prefix audio not retired)")
	}
	if finalSayIdx < 0 {
		t.Fatal("no final (last:true) say after guard handoff")
	}
	if clearIdx >= 0 && clearIdx > finalSayIdx {
		t.Errorf("clear frame (idx %d) came AFTER the final say (idx %d); must retire prefix first", clearIdx, finalSayIdx)
	}
}
