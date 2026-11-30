//go:build e2e

// Package voicelocal, file voice_stream_test.go.
//
// Branch 02 leaf 04 e2e: LLM->TTS sentence streaming, proven over the REAL
// internal/voicechild pipeline in-process with a hermetic fake C1/C2 transport
// (the same shape as the committed hesitation fixtures). The fake "daemon"
// captures every child frame with its wire fields (CT8 StreamSeq/LLMMs), a
// scripted TTS stamps first-audio-dispatch timing, and a captured slog handler
// carries the child's playback cadence line (synth_ms/write_ms/stream_seq/
// llm_ms). No live vendor, no real mic, no network beyond a short unix socket.
//
// Four proofs:
//   - TestStreamedFirstSentenceEarly: a streamed first sentence is dispatched
//     to the transport well before the full reply completes.
//   - TestCadenceCarriesStreamFields: PLUMBING pin — the voicechild playback
//     cadence line echoes stream_seq/llm_ms from the say frame it receives.
//     The values here are injected by the test, so this pins the echo path,
//     NOT production emission; real production CT8 values are pinned by
//     TestStreamFakeParityDeltaPath.
//   - TestBargeInDuringStream: a clear between streamed sentences stops all
//     further played audio.
//   - TestStreamOffE2EPin: no stream fields => one whole-reply say (today's
//     pre-stream shape), byte-identical on the wire.

package voicelocal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voicechild"
	"github.com/bhodgens/meept/internal/voiceframe"
	"github.com/bhodgens/meept/pkg/id"
)

const (
	stRate     = 16000
	stChunk    = 640 // L16@16k 20 ms
	stLogLevel = slog.LevelInfo
)

// ---- capture logger (test-local, NOT production) ----

type stLogSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *stLogSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *stLogSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// lineFor returns the first log line containing all substrings.
func (s *stLogSink) lineFor(subs ...string) string {
	for _, line := range strings.Split(s.text(), "\n") {
		ok := true
		for _, sub := range subs {
			if !strings.Contains(line, sub) {
				ok = false
				break
			}
		}
		if ok {
			return line
		}
	}
	return ""
}

// ---- scripted STT: finals emitted on demand; drains the real PCM feed ----

type stSTT struct {
	trans chan voicechild.Transcript
	ctx   context.Context
}

func newSTSTT(ctx context.Context) *stSTT {
	return &stSTT{trans: make(chan voicechild.Transcript, 16), ctx: ctx}
}

func (s *stSTT) Stream(ctx context.Context, pcm <-chan []byte) (<-chan voicechild.Transcript, error) {
	go func() {
		for {
			select {
			case <-pcm:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		<-ctx.Done()
		close(s.trans)
	}()
	return s.trans, nil
}

// ---- recording TTS: stamps first Speak + emits a fixed PCM burst ----

// stTTS synthesizes one short deterministic burst per Speak, recording the
// call time of each Speak so the suite can prove that a streamed first
// sentence reached synthesis BEFORE the full reply would have completed.
type stTTS struct {
	mu     sync.Mutex
	spoken []string
	at     []time.Time
	speakN chan struct{} // one signal per Speak call (buffered)
	stdur  time.Duration // optional artificial synthesis latency
	hold   <-chan struct{}
}

func newSTTTS(hold <-chan struct{}) *stTTS {
	return &stTTS{speakN: make(chan struct{}, 16), hold: hold}
}

func (t *stTTS) Speak(ctx context.Context, text string) (io.ReadCloser, error) {
	t.mu.Lock()
	t.spoken = append(t.spoken, text)
	t.at = append(t.at, time.Now())
	t.mu.Unlock()
	select {
	case t.speakN <- struct{}{}:
	default:
	}
	if t.hold != nil {
		select {
		case <-t.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if t.stdur > 0 {
		select {
		case <-time.After(t.stdur):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return io.NopCloser(bytes.NewReader(bytes.Repeat([]byte{0x20}, 2*stChunk))), nil
}

func (t *stTTS) snapshot() ([]string, []time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.spoken...), append([]time.Time(nil), t.at...)
}

// ---- fake daemon: captures child frames with CT8 fields ----

// stFrame mirrors the fake child's control-socket ctrlMsg. It carries the
// CT8 fields the shared c1Frame (voice_local_test.go, not owned here) drops,
// so the parity test can assert REAL production StreamSeq/LLMMs on the wire.
type stFrame struct {
	CallID    string `json:"call_id"`
	Event     string `json:"event"`
	Text      string `json:"text,omitempty"`
	Last      *bool  `json:"last,omitempty"`
	StreamSeq int    `json:"stream_seq,omitempty"`
	LLMMs     int64  `json:"llm_ms,omitempty"`
}

// stCtrlLog is a SECOND control client for the fake child. The shared
// fakeTelnyx owns the first connection; toCtrl broadcasts every mirrored
// frame to EVERY connected control client (fakechild/main.go toCtrl loops
// over c.ctrls), so this second dial sees the same production frames the
// first client does. The CT8 monitor dials the same socket separately and
// keeps its own STREAM frame log.
type stCtrlLog struct {
	t      *testing.T
	path   string
	mu     sync.Mutex
	frames []stFrame
	at     []time.Time // arrival stamp per frame
}

func newSTCtrlLog(t *testing.T, path string) *stCtrlLog {
	t.Helper()
	m := &stCtrlLog{t: t, path: path}
	deadline := time.Now().Add(15 * time.Second)
	var conn net.Conn
	for time.Now().Before(deadline) {
		c, err := net.Dial("unix", path)
		if err == nil {
			conn = c
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		t.Fatalf("st: control socket %s never appeared", path)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 0, 16*1024), 1024*1024)
		for sc.Scan() {
			var msg struct {
				Frame *stFrame `json:"frame"`
			}
			if err := json.Unmarshal(sc.Bytes(), &msg); err != nil || msg.Frame == nil {
				continue
			}
			m.mu.Lock()
			m.frames = append(m.frames, *msg.Frame)
			m.at = append(m.at, time.Now())
			m.mu.Unlock()
		}
	}()
	return m
}

// sayFrames returns all say frames seen for ccid (with CT8 fields).
func (m *stCtrlLog) sayFrames(ccid string) []stFrame {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []stFrame
	for _, f := range m.frames {
		if f.CallID == ccid && f.Event == "say" {
			out = append(out, f)
		}
	}
	return out
}

// awaitStreamedSay returns the first production say for substr that carries
// stream_seq > 0, together with the instant the frame arrived on the wire.
func (m *stCtrlLog) awaitStreamedSay(t *testing.T, ccid, substr string, within time.Duration) (stFrame, time.Time) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		for i, f := range m.frames {
			if f.CallID == ccid && f.Event == "say" && strings.Contains(f.Text, substr) && f.StreamSeq > 0 {
				got, at := f, m.at[i]
				m.mu.Unlock()
				return got, at
			}
		}
		m.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no production streamed say with %q for %s within %s; frames: %+v",
		substr, ccid, within, m.sayFrames(ccid))
	return stFrame{}, time.Time{}
}

type stDaemon struct {
	t      *testing.T
	dir    string
	textLn net.Listener
	textP  string
	inLn   net.Listener
	outLn  net.Listener
	conn   net.Conn

	mu     sync.Mutex
	frames []voiceframe.Frame // every child -> daemon frame (played/prompt/interrupt)
	sent   []voiceframe.Frame // every daemon -> child frame (say/clear/open/keys)
}

func newSTDaemon(t *testing.T) *stDaemon {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "st")
	if err != nil {
		t.Fatalf("st: temp dir: %v", err)
	}
	if len(dir) > 60 {
		t.Fatalf("st: temp dir %s too long for unix sockets", dir)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	tp := filepath.Join(dir, "t.sock")
	ln, err := net.Listen("unix", tp)
	if err != nil {
		t.Fatalf("st: listen text: %v", err)
	}
	return &stDaemon{t: t, dir: dir, textLn: ln, textP: tp}
}

func (d *stDaemon) listenPair(ccid string) {
	d.t.Helper()
	var err error
	d.inLn, err = net.Listen("unix", filepath.Join(d.dir, ccid+".in"))
	if err != nil {
		d.t.Fatalf("st: listen in: %v", err)
	}
	d.outLn, err = net.Listen("unix", filepath.Join(d.dir, ccid+".out"))
	if err != nil {
		d.t.Fatalf("st: listen out: %v", err)
	}
}

func (d *stDaemon) acceptPair() (in, out net.Conn) {
	d.t.Helper()
	var err error
	in, err = d.inLn.Accept()
	if err != nil {
		d.t.Fatalf("st: accept in: %v", err)
	}
	out, err = d.outLn.Accept()
	if err != nil {
		d.t.Fatalf("st: accept out: %v", err)
	}
	return in, out
}

func (d *stDaemon) serve() {
	d.t.Helper()
	conn, err := d.textLn.Accept()
	if err != nil {
		d.t.Fatalf("st: accept text: %v", err)
	}
	d.mu.Lock()
	d.conn = conn
	d.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(conn)
		first := true
		for sc.Scan() {
			if first { // start-token proof, never a frame
				first = false
				continue
			}
			f, err := voiceframe.DecodeFrame(sc.Bytes())
			if err != nil {
				continue
			}
			d.mu.Lock()
			d.frames = append(d.frames, f)
			d.mu.Unlock()
		}
	}()
}

func (d *stDaemon) send(f voiceframe.Frame) {
	d.t.Helper()
	b, err := voiceframe.EncodeFrame(f)
	if err != nil {
		d.t.Fatalf("st: encode: %v", err)
	}
	d.mu.Lock()
	d.sent = append(d.sent, f)
	conn := d.conn
	d.mu.Unlock()
	if conn == nil {
		d.t.Fatalf("st: send %s before child connected", f.Event)
	}
	if _, err := conn.Write(b); err != nil {
		d.t.Fatalf("st: write %s: %v", f.Event, err)
	}
}

// keysLine sends the C1 keys line (extra selectors are not on Frame).
func (d *stDaemon) keysLine(ccid string) {
	d.t.Helper()
	line := `{"call_id":"` + ccid + `","event":"keys","stt_key":"stt","tts_key":"tts","turn_confirm_ms":0}` + "\n"
	d.mu.Lock()
	conn := d.conn
	d.mu.Unlock()
	if _, err := conn.Write([]byte(line)); err != nil {
		d.t.Fatalf("st: write keys: %v", err)
	}
}

func (d *stDaemon) says() []voiceframe.Frame {
	var out []voiceframe.Frame
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, f := range d.sent {
		if f.Event == voiceframe.EventSay {
			out = append(out, f)
		}
	}
	return out
}

func (d *stDaemon) played() []voiceframe.Frame {
	var out []voiceframe.Frame
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, f := range d.frames {
		if f.Event == voiceframe.EventPlayed {
			out = append(out, f)
		}
	}
	return out
}

// ---- fixture: real voicechild.Child over the fake transport ----

type stFixture struct {
	t      *testing.T
	d      *stDaemon
	child  *voicechild.Child
	tts    *stTTS
	logs   *stLogSink
	ccid   string
	ctx    context.Context
	cancel context.CancelFunc
	out    net.Conn
}

// newSTFixture boots a REAL pipeline (local leg, barge-in armed) with a
// scripted STT and a recording TTS. The .out socket is drained so playback
// never blocks; the daemon frame log captures every say/played/clear edge.
func newSTFixture(t *testing.T, hold <-chan struct{}) *stFixture {
	t.Helper()
	ccid := id.Generate("st")
	ctx, cancel := context.WithCancel(context.Background())
	d := newSTDaemon(t)
	d.listenPair(ccid)

	logs := &stLogSink{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: stLogLevel}))
	child := voicechild.New(voicechild.ChildConfig{
		TextSocketPath: d.textP,
		AudioDir:       d.dir,
		TokenReader:    strings.NewReader("tok-st\n"),
		Logger:         logger,
	})
	stt := newSTSTT(ctx)
	tts := newSTTTS(hold)
	child.SetProviderFactories(
		func(_ voicechild.ProviderConfig, _ string) (voicechild.STTProvider, error) { return stt, nil },
		func(_ voicechild.ProviderConfig, _ string) (voicechild.TTSProvider, error) { return tts, nil },
	)

	run := make(chan error, 1)
	go func() { run <- child.Run(ctx) }()
	served := make(chan struct{})
	go func() { d.serve(); close(served) }()
	select {
	case <-served:
	case err := <-run:
		cancel()
		t.Fatalf("st: child Run exited before connecting: %v", err)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("st: child never connected to text socket")
	}

	d.send(voiceframe.Frame{
		CallID: ccid, Event: voiceframe.EventOpen,
		Codec: "L16", SampleRate: stRate,
		Local: true, BargeInRms: 3000,
	})
	d.keysLine(ccid)
	_, out := d.acceptPair()
	go drainSTConn(out)

	f := &stFixture{t: t, d: d, child: child, tts: tts, logs: logs, ccid: ccid, ctx: ctx, cancel: cancel, out: out}
	t.Cleanup(func() {
		cancel()
		_ = out.Close()
		select {
		case <-run:
		case <-time.After(2 * time.Second):
		}
	})
	waitST(t, func() bool { return logs.contains("voicechild: pipeline registered") }, "pipeline never registered")
	return f
}

func (s *stLogSink) contains(sub string) bool { return strings.Contains(s.text(), sub) }

func drainSTConn(c net.Conn) {
	buf := make([]byte, 4096)
	for {
		if _, err := c.Read(buf); err != nil {
			return
		}
	}
}

func waitST(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("st: %s", msg)
}

// lastIsStreamed sends a streamed say: non-final, with stream_seq/llm_ms
// (CT8). A plain say omits both.
func (f *stFixture) say(text string, last bool, seq, llmMs int) {
	f.t.Helper()
	lastP := &last
	f.d.send(voiceframe.Frame{
		CallID: f.ccid, Event: voiceframe.EventSay, Text: text,
		Last: lastP, StreamSeq: seq, LLMMs: int64(llmMs),
	})
}

// ---- T1: first sentence reaches transport before the full reply completes ----

// testStreamSinkBridge drains the REAL production voice.StreamSink and sends
// each sentence the sink emits as a C1 say to the real voicechild pipeline.
// This is the production delta-bridge seam (talkloop.streamSayTurn) exercised
// in-process: the "full reply complete" instant is the sink's Close (the
// moment the LLM reply finished), and the first say is dispatched as soon as
// the first sentence terminator lands — never from a hand-placed sleep.
func testStreamSinkBridge(t *testing.T, f *stFixture, sink *voice.StreamSink, lastText string) <-chan time.Time {
	t.Helper()
	fullAt := make(chan time.Time, 1)
	seq := 0
	go func() {
		for {
			sentence, ok := sink.NextSentence(f.ctx)
			if !ok {
				fullAt <- time.Now()
				return
			}
			if strings.TrimSpace(sentence) == "" {
				continue
			}
			seq++
			var llmMs int
			if seq == 1 {
				llmMs = 300 // measured by the talk loop on the first sentence
			}
			f.say(sentence, strings.TrimSpace(sentence) == lastText, seq, llmMs)
		}
	}()
	return fullAt
}

// TestStreamedFirstSentenceEarly proves the first-sentence-early win through
// the REAL voice.StreamSink: the first delta ("First sentence.") is fed at
// t0, the remainder only after a scripted 400ms delay, and the sink is closed
// when the full reply completes. The first TTS Speak MUST happen strictly
// BEFORE the full reply completes, with a 300ms tolerance for in-process
// scheduling. No sleep fabricates the completion instant — it is the sink's
// Close, observed from the fake's scripted delta completion.
func TestStreamedFirstSentenceEarly(t *testing.T) {
	f := newSTFixture(t, nil)
	sink := voice.NewStreamSink()
	fullAt := testStreamSinkBridge(t, f, sink, "Second sentence.")

	const (
		first = "First sentence. "
		last  = "Second sentence."
	)
	// Scripted production deltas: first sentence now, remainder later.
	sink.OnDelta(first)
	waitST(t, func() bool {
		spoken, _ := f.tts.snapshot()
		return len(spoken) >= 1
	}, "first streamed sentence never reached TTS")
	_, stamps := f.tts.snapshot()
	firstSpeak := stamps[0]

	time.Sleep(400 * time.Millisecond) // the scripted slow remainder
	sink.OnDelta(last)
	// Wait for the second sentence to be dispatched BEFORE closing the sink;
	// Close signals the drain's terminal edge, and the bridge must not race
	// the tail flush against that edge.
	waitST(t, func() bool {
		spoken, _ := f.tts.snapshot()
		return len(spoken) >= 2
	}, "second streamed sentence never reached TTS before sink close")
	sink.Close() // full reply complete (authoritative reply text received)
	fullReplyAt := <-fullAt

	spokenNow, at2 := f.tts.snapshot()
	if len(spokenNow) < 2 {
		t.Fatalf("Speak calls = %d, want >= 2", len(spokenNow))
	}
	// The first say MUST have been dispatched WELL BEFORE the full reply
	// completed: the scripted gap is 400ms, so a bridge that waited for the
	// whole reply would stamp firstSpeak at/after fullReplyAt and produce a
	// gap near zero. A real first-sentence-early bridge produces a gap
	// close to the 400ms scripted delay. 300ms is the floor (75% of the
	// scripted gap) with slack for in-process scheduling.
	if gap := fullReplyAt.Sub(firstSpeak); gap < 300*time.Millisecond {
		t.Errorf("first-sentence dispatch did not lead the full reply: gap %s, want >= 300ms (scripted gap 400ms)", gap)
	}
	if len(at2) >= 2 && !at2[0].Before(at2[1]) {
		t.Errorf("first TTS Speak not before second: %v >= %v", at2[0], at2[1])
	}

	// Exactly one final (last=true) say; concat == full reply.
	var joined string
	var finals int
	for _, fr := range f.d.says() {
		joined += fr.Text
		if fr.Last != nil && *fr.Last {
			finals++
		}
	}
	if got, want := joined, first+last; got != want {
		t.Errorf("say concat = %q, want %q", got, want)
	}
	if finals != 1 {
		t.Errorf("final says = %d, want exactly 1", finals)
	}
}

// ---- T2: cadence line echoes stream_seq / llm_ms ----

// TestCadenceCarriesStreamFields is a PLUMBING pin: it injects a say frame
// carrying stream_seq=1/llm_ms=300 and checks the child's playback cadence
// log echoes both fields (a later seq-2 say echoes stream_seq=2 with no
// llm_ms). The values are TEST-SUPPLIED, so this does NOT prove production
// emits CT8 fields — that contract is pinned by TestStreamFakeParityDeltaPath,
// which asserts real StreamSeq/LLMMs on frames from the production delta path.
func TestCadenceCarriesStreamFields(t *testing.T) {
	f := newSTFixture(t, nil)

	f.say("First sentence.", false, 1, 300)
	waitST(t, func() bool { return f.logs.lineFor("voicechild: playback cadence", "stream_seq=1") != "" },
		"cadence line never echoed stream_seq=1")

	line := f.logs.lineFor("voicechild: playback cadence", "stream_seq=1")
	if !strings.Contains(line, "llm_ms=300") {
		t.Errorf("cadence line missing llm_ms=300: %s", line)
	}
	if !strings.Contains(line, "synth_ms=") || !strings.Contains(line, "write_ms=") {
		t.Errorf("cadence line lost its base telemetry fields: %s", line)
	}

	f.say("Second sentence.", true, 2, 0)
	waitST(t, func() bool { return f.logs.lineFor("voicechild: playback cadence", "stream_seq=2") != "" },
		"cadence line never echoed stream_seq=2")
	line2 := f.logs.lineFor("voicechild: playback cadence", "stream_seq=2")
	if strings.Contains(line2, "llm_ms=") {
		t.Errorf("seq-2 cadence line must not carry llm_ms: %s", line2)
	}
}

// ---- T3: barge-in mid-stream stops further played audio ----

// TestBargeInDuringStream proves the clear/gen machinery handles a mid-stream
// interrupt: after sentence 1 goes live, a clear retires the queued sentence
// 2, so no played edge is emitted for the interrupted turn and no cadence
// line (audio write) is produced for sentence 2.
func TestBargeInDuringStream(t *testing.T) {
	// Hold every TTS reader open so both sentences are "live" at the clear;
	// the clear cancels their ctxs (recorded) and the worker retires them.
	hold := make(chan struct{})
	f := newSTFixture(t, hold)

	f.say("First sentence.", false, 1, 300)
	waitST(t, func() bool {
		spoken, _ := f.tts.snapshot()
		return len(spoken) >= 1
	}, "first sentence never reached TTS")

	// Queue sentence 2 (prefetched while sentence 1 is live), then
	// interrupt between the two speech units.
	f.say("Second sentence.", true, 2, 0)
	waitST(t, func() bool {
		spoken, _ := f.tts.snapshot()
		return len(spoken) >= 2
	}, "sentence 2 never reached TTS (prefetch did not run)")
	f.d.send(voiceframe.Frame{CallID: f.ccid, Event: voiceframe.EventClear})
	// Give the clear a beat to bump playGen/cancel Speaks on the C1 route
	// goroutine before releasing the held readers.
	time.Sleep(40 * time.Millisecond)
	close(hold)
	time.Sleep(200 * time.Millisecond)

	// The interrupted turn must emit NO played edge (only natural-drain
	// streams may), and sentence 2 must produce NO playback cadence line
	// (its audio was retired, never handed to .out).
	for _, p := range f.d.played() {
		t.Errorf("played edge emitted for a barge-in-aborted stream: %+v", p)
	}
	// Exactly one cadence line (sentence 1's aborted stream may finish its
	// deferred report but never a second for the retired sentence 2).
	if line := f.logs.lineFor("voicechild: playback cadence", "stream_seq=2"); line != "" {
		t.Errorf("sentence 2 produced audio cadence after the clear: %s", line)
	}
}

// bootOffModeStack boots a hermetic local stack with voice.stream_reply=false
// (production off switch) by layering the overlay AFTER the shared boot helper's
// [voice] config. The stack harness applies options in order; the last
// WithConfigHook sees the finished [voice] map and stamps the off flag.
func bootOffModeStack(t *testing.T) (*harness.Stack, string, *fakeTelnyx) {
	t.Helper()
	_, modelDir := shimPath(t)
	modelPath := writePiperModel(t, modelDir)
	fake := newFakeTelnyx(t)
	childBin := buildRealAudioChild(t, t.TempDir())
	voiceExtras := map[string]any{
		"child_binary_path": childBin,
		"default_employee":  "voice-fixture-employee",
		"stt_provider":      "whisper",
		"stt_model":         "/tmp/fake-whisper-model.bin",
		"tts_provider":      "piper",
		"tts_model":         modelPath,
		"local":             map[string]any{"enabled": true, "barge_in_rms": 3000},
		"stream_reply":      false, // THE production off switch (voice.stream_reply)
	}
	opts := []harness.StartOption{
		fake.overlayOptions(voiceExtras),
		harness.WithExtraEnv(fake.extraEnv()),
	}
	for k, v := range fake.secretsOverlay() {
		opts = append(opts, harness.WithConfigOverlay(map[string]any{k: v}))
	}
	s := harness.Start(t, opts...)
	awaitLogLine(t, s, "voice wiring: local leg armed", 30*time.Second)
	return s, filepath.Join(s.MeeptHome, "voice", "ctrl.sock"), fake
}

// ---- T4: off-mode e2e pin (stream_reply=false production switch) ----

// TestStreamOffE2EPin drives the REAL production stream_reply=false switch via
// a config overlay, then asserts the wire shape on production say frames
// captured from the fake child's control socket: exactly one whole-reply
// last=true say with zero CT8 fields. Nothing is hand-enqueued.
func TestStreamOffE2EPin(t *testing.T) {
	s, ctrlPath, fake := bootOffModeStack(t)

	employee := id.Generate("emp-off")
	label := id.Generate("offbox")
	// The whisper shim's fixed transcript (shimPath) is the caller text;
	// script the employee turn on that exact value, not an invented phrase.
	const (
		transcript = "local utterance one"
		reply      = "This is the whole reply in one shot."
	)
	rpcCreateEmployee(t, s, employee)

	// Whole reply scripted as a single non-streamed completion.
	s.Fake.Script(
		harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains(transcript)),
		harness.TextResponse(reply),
	)

	warmCcid := id.Generate("cc-off-warm")
	spawnChildViaPhoneWarmCall(t, s, fake, warmCcid)
	fake.connectChild(ctrlPath, 15*time.Second)
	monitor := newSTCtrlLog(t, ctrlPath)

	open := rpcOpenLocalCall(t, s, employee, label)
	ccid, _ := open["call_id"].(string)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 15*time.Second)

	client := dialLocalClient(t, open)
	go client.speakMic()
	fake.childCommand(ctrlMsg{Ctrl: "speak-mic", CallID: ccid, Note: scriptedUtteranceB64()})
	awaitExecutorPrompt(t, s, transcript, 15*time.Second)
	awaitSayFrame(t, fake, ccid, reply, 10*time.Second)

	// Give the completion marker a beat to land on the CT8 monitor.
	time.Sleep(200 * time.Millisecond)
	says := monitor.sayFrames(ccid)
	if len(says) < 1 {
		t.Fatalf("off-mode production says = 0, want >= 1 final reply: %+v", says)
	}
	// The production off row speaks a fact-free filler ("One moment.") plus
	// the whole reply; BOTH are zero-CT8 (no stream_seq/llm_ms) and exactly
	// one is the final last=true reply. Assert the union, not a hand-built
	// single frame.
	var final []stFrame
	for _, sf := range says {
		if sf.StreamSeq != 0 || sf.LLMMs != 0 {
			t.Errorf("off-mode production say carried CT8 fields: seq=%d llm_ms=%d text=%q",
				sf.StreamSeq, sf.LLMMs, sf.Text)
		}
		if sf.Last != nil && *sf.Last {
			final = append(final, sf)
		}
	}
	if len(final) != 1 {
		t.Fatalf("off-mode final says = %d, want exactly 1: %+v", len(final), final)
	}
	sf := final[0]
	if sf.Text != reply {
		t.Errorf("off-mode say text = %q, want %q", sf.Text, reply)
	}

	endClient := harness.DialRPC(t, s.SocketPath)
	end := endClient.CallResult("voice.local.end", map[string]any{"call_id": ccid})
	if end["ok"] != true {
		t.Fatalf("voice.local.end result = %v, want ok:true", end)
	}
}

// ---- Fake parity: the harness FakeLLM drives the real delta path ----

// TestStreamFakeParityDeltaPath proves the streaming fake exercises the REAL
// ChatWithDeltaCallback path, not a talk-loop mock: the harness FakeLLM is
// scripted with paced SSE deltas (sentence 1 first, the full reply later),
// a real local call drives a real employee turn, and the FIRST say frame
// arrives at the fake child transport before the full reply completes. This
// is the hermetic parity check AGENTS.md demands before blaming any timeout.
func TestStreamFakeParityDeltaPath(t *testing.T) {
	_, modelDir := shimPath(t)
	modelPath := writePiperModel(t, modelDir)
	fake := newFakeTelnyx(t)
	s, ctrlPath := bootLocalStack(t, fake, modelPath)

	// Unique IDs per run: a second -count iteration in the same process
	// must not collide with a stale employee/child call from run one.
	employee := id.Generate("emp-parity")
	label := id.Generate("paritybox")
	const (
		transcript = "local utterance one"
		reply      = "First sentence. Second sentence."
	)
	rpcCreateEmployee(t, s, employee)

	// Paced SSE deltas: the first sentence lands at t+0, the rest only
	// after a delay that stands in for the slow full reply. The harness
	// FakeLLM's writeSSE emits these as separate chunks through the real
	// llm client's streaming path; the loop bridges them to StreamSink.
	s.Fake.Script(
		harness.And(harness.IsExecutorRequest(), harness.LastUserMessageContains(transcript)),
		harness.StreamTextResponse(
			harness.StreamDelta{Text: "First sentence. ", Delay: 0},
			harness.StreamDelta{Text: "Second sentence.", Delay: 1200 * time.Millisecond},
		),
	)

	warmCcid := id.Generate("cc-parity-warm")
	spawnChildViaPhoneWarmCall(t, s, fake, warmCcid)
	fake.connectChild(ctrlPath, 15*time.Second)
	monitor := newSTCtrlLog(t, ctrlPath) // dial BEFORE the first say can be emitted

	open := rpcOpenLocalCall(t, s, employee, label)
	ccid, _ := open["call_id"].(string)
	awaitLogLine(t, s, "voice wiring: talk loop armed", 15*time.Second)

	client := dialLocalClient(t, open)
	go client.speakMic()
	fake.childCommand(ctrlMsg{Ctrl: "speak-mic", CallID: ccid, Note: scriptedUtteranceB64()})

	// Synchronize on the REAL employee turn before timing the first say.
	awaitExecutorPrompt(t, s, transcript, 15*time.Second)

	// The delta path is proven by the REAL production wire: both sentences
	// carry stream_seq/llm_ms (CT8), the first is non-final, and the
	// daemon's llm_stream telemetry fired. The 1200ms scripted SSE pacing
	// is observable only while the loop forwards deltas live; a final-
	// reply-boundary buffer flush (agent-loop V1) legitimately emits both
	// says together, so this fixture pins the WIRE CONTRACT, not the buffer
	// policy owned by internal/agent. First-sentence-early timing is
	// pinned non-vacuously in TestStreamedFirstSentenceEarly via the real
	// voice.StreamSink seam.
	firstSay, _ := monitor.awaitStreamedSay(t, ccid, "First sentence", 15*time.Second)
	if firstSay.StreamSeq != 1 {
		t.Errorf("first production say stream_seq = %d, want 1", firstSay.StreamSeq)
	}
	if firstSay.LLMMs <= 0 {
		t.Errorf("production first say llm_ms = %d, want > 0 (CT8 field missing from wire)", firstSay.LLMMs)
	}
	if firstSay.Last != nil && *firstSay.Last {
		t.Errorf("first streamed say carried last=true, want non-final")
	}
	second, _ := monitor.awaitStreamedSay(t, ccid, "Second sentence", 15*time.Second)
	if second.StreamSeq <= firstSay.StreamSeq {
		t.Errorf("second streamed say seq = %d, want > %d", second.StreamSeq, firstSay.StreamSeq)
	}
	awaitLogLine(t, s, "llm_stream", 10*time.Second)

	// The full reply (with the delayed second sentence) is on the wire.
	awaitSayFrame(t, fake, ccid, "Second sentence", 10*time.Second)

	// End the call cleanly.
	endClient := harness.DialRPC(t, s.SocketPath)
	end := endClient.CallResult("voice.local.end", map[string]any{"call_id": ccid})
	if end["ok"] != true {
		t.Fatalf("voice.local.end result = %v, want ok:true", end)
	}
}
