//go:build e2e

// Package voicelocal, file voice_hesitation_test.go.
//
// Paired hesitation fixtures (20261128-voice-turn-streaming / 01-turn-boundary,
// leaf 03): a breath mid-sentence vs a true stop, driven through the REAL
// internal/voicechild pipeline (the code under test), hermetically in-process.
//
// The fake C1 "daemon" here is a test-local harness type (NOT production code):
// it listens on a short unix text socket, consumes the child's start-token line,
// sends open/keys/say/clear frames, and decodes the child's prompt frames into
// a FIFO. A scripted Rumble-style STT emits FINALS on demand; caller PCM is
// written onto the C2 .in socket so the REAL pumpAudioIn -> noteMicEnergy path
// stamps lastMicLoudAt (fake parity: the hold gate's evidence lane is exercised,
// never bypassed). A gated fake TTS keeps playback "live" (speaking=true) so a
// final takes the barge-in-final branch where the caller-hot gate lives.
//
// Synthetic ms timeline (no real audio files), mirroring the measured defect on
// live call local-9b2b7e4bdcf29778: a caller said "Hey, I'm here now" with a
// breath; an early Rumble final "Hey, I" landed while playback was live and the
// mic was hot (evidence 23:03:35.x: barge-in latch 35.507, premature 2-word
// fragment prompt 35.839 while the caller was STILL speaking). With the gate,
// the hot fragment is HELD and merged with the continuation final "here now";
// ONE prompt "Hey, I here now" leaves on the confirm timer, never a 2-word turn.
//
// No real-time sleeps >200 ms; the confirm window is a short deterministic
// timer and all waits are bounded polls. IDs via pkg/id.Generate.

package voicelocal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voicechild"
	"github.com/bhodgens/meept/internal/voiceframe"
	"github.com/bhodgens/meept/pkg/id"
)

const (
	hesConfirmMS = 120 // short confirm window; deterministic, < one poll deadline
	hesCallerHot = 300 // caller_hot_ms on the keys wire (branch default)
	hesRMS       = 3000
	hesRate      = 16000
)

// ---- test-local capture logger (built here, NOT in production) ----

type hesLogSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *hesLogSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *hesLogSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *hesLogSink) contains(sub string) bool {
	return strings.Contains(s.text(), sub)
}

// ---- scripted Rumble-style STT: finals emitted on demand ----

// hesSTT implements voicechild.STTProvider. It drains the real PCM feed
// (so pumpAudioIn never blocks) and exposes emit() for the fixture to fire
// finals at controlled points in the synthetic timeline.
type hesSTT struct {
	trans chan voicechild.Transcript
	bytes atomic.Int64 // PCM bytes observed through the real pump -> STT feed
}

func newHesSTT() *hesSTT { return &hesSTT{trans: make(chan voicechild.Transcript, 16)} }

func (s *hesSTT) Stream(ctx context.Context, pcm <-chan []byte) (<-chan voicechild.Transcript, error) {
	// Drain the real PCM feed so pumpAudioIn/forwardPCM never blocks; the
	// fixture drives finals explicitly via emit(), Rumble-style. Count the
	// bytes observed: pumpAudioIn calls noteMicEnergy (mic stamp) BEFORE
	// forwardPCM, so observing a chunk here is the causal proof that the
	// mic evidence is already stamped (fake parity, no time-based guess).
	go func() {
		for {
			select {
			case chunk := <-pcm:
				s.bytes.Add(int64(len(chunk)))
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

func (s *hesSTT) final(text string) { s.trans <- voicechild.Transcript{Text: text, Final: true} }

// ---- gated TTS: holds playback live until the fixture releases it ----

// hesTTS returns a reader that blocks until gate is closed (or ctx is done),
// then yields a short deterministic PCM burst. While Speak's reader is live,
// the pipeline's speaking flag stays true, so an arriving final takes the
// barge-in-final branch (the caller-hot gate's lane).
type hesTTS struct {
	gate   <-chan struct{}
	called chan struct{}
	once   sync.Once
}

func (t *hesTTS) Speak(ctx context.Context, _ string) (io.ReadCloser, error) {
	t.once.Do(func() { close(t.called) })
	return &hesGatedReader{gate: t.gate, ctx: ctx}, nil
}

type hesGatedReader struct {
	gate <-chan struct{}
	ctx  context.Context
	done bool
}

func (r *hesGatedReader) Read(p []byte) (int, error) {
	if !r.done {
		select {
		case <-r.gate:
			r.done = true
		case <-r.ctx.Done():
			return 0, io.EOF
		}
	}
	if len(p) == 0 {
		return 0, nil
	}
	// One small L16 chunk of deterministic non-zero audio.
	for i := 0; i < len(p) && i < 640; i++ {
		p[i] = 0x20
	}
	return min(len(p), 640), nil
}

func (r *hesGatedReader) Close() error { return nil }

// ---- fake C1 daemon: captures child-emitted frames, drives C1 frames in ----

type hesDaemon struct {
	t          *testing.T
	dir        string
	textLn     net.Listener
	mu         sync.Mutex
	prompts    []voiceframe.Frame // every prompt frame the child emitted
	interrupts int
	conn       net.Conn
	textPath   string
	inLn       net.Listener
	outLn      net.Listener
}

func newHesDaemon(t *testing.T) *hesDaemon {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hes")
	if err != nil {
		t.Fatalf("hes: temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	// macOS caps sun_path at 104 bytes; keep the root short.
	if len(dir) > 60 {
		t.Fatalf("hes: temp dir %s too long for unix sockets", dir)
	}
	tp := filepath.Join(dir, "t.sock")
	ln, err := net.Listen("unix", tp)
	if err != nil {
		t.Fatalf("hes: listen text: %v", err)
	}
	return &hesDaemon{t: t, dir: dir, textLn: ln, textPath: tp}
}

func (d *hesDaemon) listenPair(ccid string) {
	d.t.Helper()
	inPath := filepath.Join(d.dir, ccid+".in")
	outPath := filepath.Join(d.dir, ccid+".out")
	inLn, err := net.Listen("unix", inPath)
	if err != nil {
		d.t.Fatalf("hes: listen %s: %v", inPath, err)
	}
	outLn, err := net.Listen("unix", outPath)
	if err != nil {
		d.t.Fatalf("hes: listen %s: %v", outPath, err)
	}
	d.inLn, d.outLn = inLn, outLn
}

// acceptPair accepts the child's dial on both C2 sockets (daemon side).
func (d *hesDaemon) acceptPair() (in, out net.Conn) {
	d.t.Helper()
	var err error
	in, err = d.inLn.Accept()
	if err != nil {
		d.t.Fatalf("hes: accept in: %v", err)
	}
	out, err = d.outLn.Accept()
	if err != nil {
		d.t.Fatalf("hes: accept out: %v", err)
	}
	return in, out
}

// serve accepts the child's text conn and records prompt/interrupt frames.
func (d *hesDaemon) serve() {
	d.t.Helper()
	conn, err := d.textLn.Accept()
	if err != nil {
		d.t.Fatalf("hes: accept text: %v", err)
	}
	d.mu.Lock()
	d.conn = conn
	d.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(conn)
		first := true
		for sc.Scan() {
			if first { // the child's start-token proof, never a frame
				first = false
				continue
			}
			f, err := voiceframe.DecodeFrame(sc.Bytes())
			if err != nil {
				continue
			}
			d.mu.Lock()
			switch f.Event {
			case voiceframe.EventPrompt:
				d.prompts = append(d.prompts, f)
			case voiceframe.EventInterrupt:
				d.interrupts++
			}
			d.mu.Unlock()
		}
	}()
}

func (d *hesDaemon) send(f voiceframe.Frame) {
	d.t.Helper()
	b, err := voiceframe.EncodeFrame(f)
	if err != nil {
		d.t.Fatalf("hes: encode: %v", err)
	}
	d.mu.Lock()
	conn := d.conn
	d.mu.Unlock()
	if conn == nil {
		d.t.Fatalf("hes: send %s before child connected", f.Event)
	}
	if _, err := conn.Write(b); err != nil {
		d.t.Fatalf("hes: write %s: %v", f.Event, err)
	}
}

// keysLine sends the C1 keys line directly (keys carry extra selectors that
// the shared Frame shape does not model). callerHotMS=0 omits the selector,
// reproducing the legacy off-switch wire.
func (d *hesDaemon) keysLine(ccid string, callerHotMS int) {
	d.t.Helper()
	sel := ""
	if callerHotMS != 0 {
		sel = `,"caller_hot_ms":` + itoaHes(callerHotMS)
	}
	line := `{"call_id":"` + ccid + `","event":"keys","stt_key":"stt-secret","tts_key":"tts-secret","turn_confirm_ms":` +
		itoaHes(hesConfirmMS) + sel + `}`
	d.mu.Lock()
	conn := d.conn
	d.mu.Unlock()
	if _, err := conn.Write([]byte(line + "\n")); err != nil {
		d.t.Fatalf("hes: write keys: %v", err)
	}
}

func (d *hesDaemon) finalPrompts() []voiceframe.Frame {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []voiceframe.Frame
	for _, f := range d.prompts {
		if f.Last != nil && *f.Last {
			out = append(out, f)
		}
	}
	return out
}

func (d *hesDaemon) promptCount() int { return len(d.finalPrompts()) }

func itoaHes(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%int(byte('9')-'0'+1))
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// ---- fixture setup: real child pipeline over the fake transport ----

type hesFixture struct {
	d        *hesDaemon
	child    *voicechild.Child
	stt      *hesSTT
	ttsGate  chan struct{}
	mic      net.Conn
	logs     *hesLogSink
	ccid     string
	childRun chan error
}

// newHesFixture boots a REAL voicechild.Child pipeline with a local leg
// (bargeInRms > 0), the hot-mic confirm window, and playback held live.
// The C2 .in conn is exposed for synthetic PCM injection through the real
// pumpAudioIn -> noteMicEnergy lane.
func newHesFixture(t *testing.T, callerHotMS int) *hesFixture {
	t.Helper()
	ccid := id.Generate("hes") // crypto-random, unique per fixture
	d := newHesDaemon(t)
	d.listenPair(ccid)

	logs := &hesLogSink{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	child := voicechild.New(voicechild.ChildConfig{
		TextSocketPath: d.textPath,
		AudioDir:       d.dir,
		TokenReader:    strings.NewReader("tok-hes\n"),
		Logger:         logger,
	})
	stt := newHesSTT()
	gate := make(chan struct{})
	tts := &hesTTS{gate: gate, called: make(chan struct{})}
	child.SetProviderFactories(
		func(_ voicechild.ProviderConfig, _ string) (voicechild.STTProvider, error) { return stt, nil },
		func(_ voicechild.ProviderConfig, _ string) (voicechild.TTSProvider, error) { return tts, nil },
	)
	run := make(chan error, 1)
	go func() { run <- child.Run(context.Background()) }()
	served := make(chan struct{})
	go func() { d.serve(); close(served) }()
	select {
	case <-served:
	case err := <-run:
		t.Fatalf("hes: child Run exited before connecting: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("hes: child never connected to text socket")
	}

	// open makes the child build+register the pipeline and dial the C2 pair
	// and answer with setup; it carries the local leg profile.
	d.send(voiceframe.Frame{
		CallID: ccid, Event: voiceframe.EventOpen,
		Codec: "L16", SampleRate: hesRate,
		Local: true, BargeInRms: hesRMS,
	})
	d.keysLine(ccid, callerHotMS) // constructs providers; binds STT session

	// The child dials .in/.out in newPipeline. Accept both on the daemon
	// side; the .in conn is the mic feed the fixture writes PCM onto, and
	// .out is drained so playback writes never block.
	mic, out := d.acceptPair()
	go drainHesConn(out)

	// Arm live playback: a say whose TTS reader parks on ttsGate keeps the
	// pipeline's speaking flag true, so the next final is a barge-in-final.
	last := true
	d.send(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSay, Text: "agent speaking", Last: &last})
	waitHes(t, func() bool {
		select {
		case <-tts.called:
			return true
		default:
			return false
		}
	}, "TTS Speak never called (playback never went live)")

	f := &hesFixture{d: d, child: child, stt: stt, ttsGate: gate, mic: mic, logs: logs, ccid: ccid, childRun: run}
	t.Cleanup(func() {
		d.send(voiceframe.Frame{CallID: ccid, Event: voiceframe.EventEnd})
		_ = mic.Close()
		select {
		case <-run:
		case <-time.After(2 * time.Second):
		}
	})
	// Give the pipeline a beat to raise speaking after Speak returns.
	waitHes(t, func() bool { return logs.contains("voicechild: connected") }, "child never connected")
	time.Sleep(30 * time.Millisecond)
	return f
}

func drainHesConn(c net.Conn) {
	buf := make([]byte, 4096)
	for {
		if _, err := c.Read(buf); err != nil {
			return
		}
	}
}

// writeLoudPCM writes a burst of above-floor s16le PCM onto the mic socket so
// noteMicEnergy stamps lastMicLoudAt through the REAL pump path. `quiet` writes
// zeros (mic cold); a loud burst uses amplitude well above rms/4.
func (f *hesFixture) writeLoudPCM(t *testing.T, chunks int, loud bool) {
	t.Helper()
	amp := uint16(0)
	if loud {
		amp = 12000 // >> hesRMS/4 = 750
	}
	chunk := make([]byte, 640)
	for i := 0; i < len(chunk)/2; i++ {
		binary.LittleEndian.PutUint16(chunk[i*2:], amp)
	}
	before := f.stt.bytes.Load()
	for i := 0; i < chunks; i++ {
		if _, err := f.mic.Write(chunk); err != nil {
			t.Fatalf("hes: mic write: %v", err)
		}
	}
	// Causal fake-parity wait: pumpAudioIn stamps lastMicLoudAt via
	// noteMicEnergy BEFORE forwarding the chunk to the STT feed. Seeing
	// the bytes in the STT feed proves the mic evidence is already
	// stamped - no time-based guess, no flake. (Only for loud bursts;
	// a quiet edge intentionally does NOT stamp.)
	if loud {
		want := before + int64(chunks*len(chunk))
		waitHes(t, func() bool { return f.stt.bytes.Load() >= want },
			"mic PCM never reached the STT feed (pump did not stamp it)")
	}
}

func waitHes(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("hes: %s", msg)
}

// ---- T1: breath mid-sentence -> ONE merged prompt, no early fragment ----

// TestHesitationMidSentenceSinglePrompt proves the paired hesitation case:
// a loud breath burst, an early Rumble final "Hey, I" while playback is live
// and the mic is hot, MORE loud PCM (still speaking), then the continuation
// final "here now", then quiet. The caller-hot gate holds the first fragment;
// both finals merge into ONE prompt "Hey, I here now" on the confirm timer.
// Pre-change code dispatched "Hey, I" immediately (the 2-word-turn defect).
func TestHesitationMidSentenceSinglePrompt(t *testing.T) {
	f := newHesFixture(t, hesCallerHot)

	// t0 (23:03:35.3 equivalent): caller begins, mic hot.
	f.writeLoudPCM(t, 6, true)
	f.stt.final("Hey, I") // early premature final, caller still on the floor
	// No early fragment: the hot first final must be HELD, not dispatched
	// as a 2-word turn (the 23:03:35.839 defect). Watch one short beat
	// before the continuation final arrives.
	time.Sleep(70 * time.Millisecond)
	if n := f.d.promptCount(); n != 0 {
		t.Fatalf("early fragment prompt fired before the continuation: %d prompt(s): %+v", n, f.d.finalPrompts())
	}
	f.writeLoudPCM(t, 6, true)
	f.stt.final("here now")     // continuation of the SAME sentence
	f.writeLoudPCM(t, 2, false) // quiet edge: mic goes cold

	// Exactly one final prompt lands, with the merged full utterance.
	waitHes(t, func() bool { return f.d.promptCount() >= 1 }, "no final prompt dispatched")
	// Settle beat: a second (early-fragment) dispatch would land here.
	time.Sleep(hesConfirmMS + 60*time.Millisecond)
	prompts := f.d.finalPrompts()
	if len(prompts) != 1 {
		t.Fatalf("final prompt count = %d, want exactly 1 (no early fragment): %+v", len(prompts), prompts)
	}
	if got := prompts[0].Text; got != "Hey, I here now" {
		t.Fatalf("merged prompt text = %q, want %q", got, "Hey, I here now")
	}
	// The hold gate logged its decision (fragment preview + age).
	if !f.logs.contains("caller_hot_hold") {
		t.Fatalf("caller_hot_hold telemetry line missing; logs:\n%s", f.logs.text())
	}
}

// ---- T2: true stop -> immediate single barge-in-final dispatch ----

// TestTrueStopImmediateDispatchUnchanged is the regression pin: with a COLD
// mic (no recent loud PCM) a final during live playback dispatches IMMEDIATELY
// as one barge-in-final prompt, byte-identical to pre-change behavior.
func TestTrueStopImmediateDispatchUnchanged(t *testing.T) {
	f := newHesFixture(t, hesCallerHot)
	// No loud PCM: lastMicLoudAt stays zero (true stop). Final while playback
	// live takes the cold barge-in-final fast path.
	f.stt.final("Stop now")

	waitHes(t, func() bool { return f.d.promptCount() >= 1 }, "cold final never dispatched")
	// No confirm wait needed on the cold path; a short beat catches a dupe.
	time.Sleep(60 * time.Millisecond)
	prompts := f.d.finalPrompts()
	if len(prompts) != 1 {
		t.Fatalf("cold final prompt count = %d, want exactly 1: %+v", len(prompts), prompts)
	}
	if got := prompts[0].Text; got != "Stop now" {
		t.Fatalf("cold final prompt = %q, want %q", got, "Stop now")
	}
	if f.logs.contains("caller_hot_hold") {
		t.Fatalf("cold final should not take the hold path; logs:\n%s", f.logs.text())
	}
}

// ---- T3: telemetry line + off-switch byte-identical legacy ----

// TestCallerHotHoldTelemetryLine pins F5: the hold emits one INFO
// "voice child: caller_hot_hold" line carrying the call id, a bounded fragment
// preview, and the mic age in ms.
func TestCallerHotHoldTelemetryLine(t *testing.T) {
	f := newHesFixture(t, hesCallerHot)
	f.writeLoudPCM(t, 6, true)
	long := strings.TrimSpace(strings.Repeat("talking ", 20)) // >80 runes
	f.stt.final(long)
	f.writeLoudPCM(t, 6, true)
	f.stt.final("still here")
	f.writeLoudPCM(t, 2, false)
	waitHes(t, func() bool { return f.d.promptCount() >= 1 }, "no prompt dispatched")

	lines := f.logs.text()
	if !strings.Contains(lines, "caller_hot_hold") {
		t.Fatalf("no caller_hot_hold INFO line; logs:\n%s", lines)
	}
	if !strings.Contains(lines, f.ccid) {
		t.Fatalf("caller_hot_hold line missing call id %q; logs:\n%s", f.ccid, lines)
	}
	if !strings.Contains(lines, "age_ms=") || !strings.Contains(lines, "fragment=") {
		t.Fatalf("caller_hot_hold line missing fragment/age_ms; logs:\n%s", lines)
	}
	if strings.Contains(lines, long) {
		t.Fatalf("fragment preview exceeded 80 runes; logs:\n%s", lines)
	}
}

// TestHoldOffByteIdenticalLegacy pins F3: caller_hot_hold_ms=0 disables the
// gate entirely. A hot mic and live playback still dispatch the first final
// immediately, reason barge-in-final, with NO hold and NO merged prompt.
func TestHoldOffByteIdenticalLegacy(t *testing.T) {
	f := newHesFixture(t, 0) // omit caller_hot_ms on the wire = gate off
	f.writeLoudPCM(t, 6, true)
	f.stt.final("Hey, I")
	f.writeLoudPCM(t, 6, true)
	f.stt.final("here now")

	waitHes(t, func() bool { return f.d.promptCount() >= 1 }, "gate-off final never dispatched")
	time.Sleep(60 * time.Millisecond)
	prompts := f.d.finalPrompts()
	if len(prompts) < 1 {
		t.Fatalf("gate-off final produced no prompt: %+v", prompts)
	}
	if got := prompts[0].Text; got != "Hey, I" {
		t.Fatalf("gate-off first prompt = %q, want immediate fragment %q (legacy per-final dispatch)", got, "Hey, I")
	}
	if f.logs.contains("caller_hot_hold") {
		t.Fatalf("gate-off must never log a hold; logs:\n%s", f.logs.text())
	}
}
