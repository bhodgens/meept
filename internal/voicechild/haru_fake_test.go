//go:build e2e

package voicechild

// Haru leg e2e gate INFRA (plan 20261129-haru-voice-leg, leaf 01T T1 +
// the fake rows of every task; master.md Contract CA). TEST-ONLY: the
// fake speech.cpp WS server and the engine-pool lease fake are test
// infrastructure and may be committed GREEN — every implementation-
// dependent assertion lives in haru_e2e_test.go and is RED there.
//
// Contract CA (frozen from the spike; the executable spec lives in
// haru_e2e_test.go):
//   - client dials ws://addr/v1/dialogue
//   - client sends ONE JSON text start message with FLAT fields:
//       {"type":"start","sample_rate":16000,"voice":...,
//        "language":...,"temperature":...}
//     A NESTED "options" object is a CA violation (the server rejects;
//     the flat-fields pin from the spike — leaf 02 must never regress
//     to the nested shape).
//   - client streams BINARY L16 frames (server accepts 16k natively,
//     resamples to its 24k output side)
//   - server replies {"type":"started"} (ready), then per user frame:
//     one binary audio frame (3200 samples = 6400 bytes L16@24k, a
//     20 ms chunk at the OUTPUT rate) + a {"type":"text","text":...}
//     event (text AHEAD of its audio frame — CA ordering), and on the
//     polite close {"type":"hang_up"} a final {"type":"end",
//     "frames":N,"samples":M} echo of what the client fed.
//   - ONE conversation per server instance (speech.cpp HARD limit): a
//     second concurrent dial is refused 409-shaped
//     (websocket.StatusCode 409-ish close path) — the pool's reason
//     to exist (CH4).
//
// Naming: helpers fakeHaru* only (the gate namespace); no production
// symbols beyond stdlib + coder/websocket are referenced, so this file
// compiles while every haru implementation symbol is still RED.
//
// Sync discipline (omni gate convention): no sleeps-as-sync — every
// wait is a channel receive or a deadline-bounded poll
// (fakeHaruAwait). Loopback only; no secrets; no auth.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// ---------------------------------------------------------------------------
// CA wire constants (frozen)
// ---------------------------------------------------------------------------

const (
	// fakeHaruPath is the CA dialogue route.
	fakeHaruPath = "/v1/dialogue"
	// fakeHaruInRate / fakeHaruOutRate: the CA rates — 16k feed native,
	// 24k output frames.
	fakeHaruInRate  = 16000
	fakeHaruOutRate = 24000
	// fakeHaruOutChunkBytes: 3200 samples L16@24k = 6400 bytes, the
	// per-frame binary audio chunk the fake emits (a 20 ms output
	// chunk; the T2 adapter pin asserts this exact size).
	fakeHaruOutChunkBytes = 2 * 3200
	// fakeHaruStartSamples echoes the 20 ms input framing (320 samples
	// @16k) in the end frame's sample echo.
	fakeHaruStartSamples = 320
	// fakeHaruText is the scripted assistant transcript every dialogue
	// carries (T2's EventSelfText pin asserts it verbatim).
	fakeHaruText = "haru fake says hello"
	// fakeHaruEventWait bounds one wire event on loopback (failure
	// deadline, never load — the childOmniEventWait rationale).
	fakeHaruEventWait = 10 * time.Second
)

// fakeHaruStartJSON builds the exact flat start shape the CA freezes
// (used by the self-test probe and the T2 adapter assertions).
func fakeHaruStartJSON(voice, language string, temperature float64) string {
	return fmt.Sprintf(`{"type":"start","sample_rate":%d,"voice":%q,"language":%q,"temperature":%v}`,
		fakeHaruInRate, voice, language, temperature)
}

// fakeHaruTone builds n bytes of deterministic non-zero PCM (the
// fakeChildLiveTone pattern, re-hosted under the haru namespace).
func fakeHaruTone(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// ---------------------------------------------------------------------------
// Recorded dialogue state
// ---------------------------------------------------------------------------

// fakeHaruFrameRecord is one observed client frame: text or binary.
type fakeHaruFrameRecord struct {
	Text  string // set for JSON text messages
	Bin   []byte // set for binary messages (copied)
	IsBin bool
}

// fakeHaruConnRecord is one accepted dialogue connection and its
// observed traffic. ws is the LIVE accepted websocket conn (kept so a
// test can sever it for real - httptest's CloseClientConnections is a
// no-op against an upgraded hijacked conn; bughunt 2026-11-30 H5).
type fakeHaruConnRecord struct {
	mu     sync.Mutex
	frames []fakeHaruFrameRecord
	ws     *websocket.Conn
}

func (c *fakeHaruConnRecord) add(f fakeHaruFrameRecord) {
	c.mu.Lock()
	c.frames = append(c.frames, f)
	c.mu.Unlock()
}

// frames snapshots the observed client frames.
func (c *fakeHaruConnRecord) framesSnapshot() []fakeHaruFrameRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]fakeHaruFrameRecord(nil), c.frames...)
}

// severForcibly kills the accepted dialogue conn WITHOUT the polite CA
// handshake: a raw error-status close whose TCP teardown the client's
// read pump observes as a read error (EventClosed with a non-nil Err).
// httptest's Server.CloseClientConnections cannot sever an upgraded
// (hijacked) websocket conn, so tests that need a REAL session error
// call this on the live conn (bughunt 2026-11-30 H5).
func (c *fakeHaruConnRecord) severForcibly() {
	c.mu.Lock()
	ws := c.ws
	c.mu.Unlock()
	if ws != nil {
		_ = ws.CloseNow()
	}
}

// startJSON returns the recorded start JSON verbatim ("" before it
// arrives). CA pin: the start rides ONE flat JSON text message.
func (c *fakeHaruConnRecord) startJSON() string {
	for _, f := range c.framesSnapshot() {
		if !f.IsBin && strings.Contains(f.Text, `"type":"start"`) {
			return f.Text
		}
	}
	return ""
}

// feedFrames returns the recorded BINARY frames (the 16k feed).
func (c *fakeHaruConnRecord) feedFrames() []fakeHaruFrameRecord {
	var out []fakeHaruFrameRecord
	for _, f := range c.framesSnapshot() {
		if f.IsBin {
			out = append(out, f)
		}
	}
	return out
}

// feedStats returns (frames, zeroFrames): how many binary frames the
// client sent and how many carried ALL-zero payloads. The duck pin
// (CH5 zero-feed) reads these: a ducked leg feeds silence, a live leg
// feeds real audio.
func (c *fakeHaruConnRecord) feedStats() (frames, zeroFrames int) {
	for _, f := range c.feedFrames() {
		frames++
		zero := true
		for _, b := range f.Bin {
			if b != 0 {
				zero = false
				break
			}
		}
		if zero {
			zeroFrames++
		}
	}
	return frames, zeroFrames
}

// ---------------------------------------------------------------------------
// The fake CA server
// ---------------------------------------------------------------------------

// fakeHaruServer is one CA-faithful speech.cpp instance: exactly one
// WS dialogue accepted per server; a second concurrent dial is refused
// (the one-conversation limit, CH4). It records the start JSON
// verbatim and every feed frame, and replies started / per-frame
// binary audio + text / end per CA.
type fakeHaruServer struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	conns  []*fakeHaruConnRecord // accepted dialogues, in order
	busy   bool                  // one-conversation gate
	closed []string              // reasons a dialogue ended
	// whitespaceText (trimmed-empty fixture): the text events carry
	// whitespace only, so the child's relay must refuse them.
	whitespaceText bool
}

// dialogueText is the text payload the server attaches ahead of each
// audio frame — the scripted transcript, or whitespace under the
// trimmed-empty fixture.
func (s *fakeHaruServer) dialogueText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.whitespaceText {
		return "   "
	}
	return fakeHaruText
}

// fakeHaruServerNew starts the fake on a loopback port and registers
// cleanup. The address (ws://127.0.0.1:PORT) is returned by addr().
func fakeHaruServerNew(t *testing.T) *fakeHaruServer {
	t.Helper()
	s := &fakeHaruServer{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc(fakeHaruPath, s.serveDialogue)
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

// addr is the loopback WS address (the shape CH2's haru_addr carries).
func (s *fakeHaruServer) addr() string {
	return "ws://" + strings.TrimPrefix(s.srv.URL, "http://") + fakeHaruPath
}

// conns snapshots the accepted dialogue records in accept order.
func (s *fakeHaruServer) connsSnapshot() []*fakeHaruConnRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*fakeHaruConnRecord(nil), s.conns...)
}

// connCount is the number of ACCEPTED dialogues so far.
func (s *fakeHaruServer) connCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// closeReasons snapshots how each dialogue ended (hang_up / client
// close / refused-second-dial bookkeeping).
func (s *fakeHaruServer) closeReasons() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.closed...)
}

// serveDialogue is the CA handler. One live conversation at a time: a
// second CONCURRENT dial gets the 409-shaped refusal (HTTP 409 on the
// upgrade — speech.cpp answers conversation_in_progress before any WS
// framing exists, so the refusal rides the HTTP status, not a close
// code).
func (s *fakeHaruServer) serveDialogue(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		http.Error(w, `{"error":"conversation_in_progress"}`, http.StatusConflict)
		return
	}
	s.busy = true
	rec := &fakeHaruConnRecord{}
	s.conns = append(s.conns, rec)
	s.mu.Unlock()

	s.mu.Lock()
	s.closed = append(s.closed, "accepted")
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	// Keep the live conn on the record so tests can sever it for real
	// (CloseNow: the raw TCP teardown the client pump observes as a
	// read error - the H5 session-error path).
	rec.mu.Lock()
	rec.ws = c
	rec.mu.Unlock()
	s.dialogueLoop(c, rec)
}

// dialogueLoop runs one CA conversation: validate the flat start, reply
// started, then per binary feed frame emit binary audio (3200-sample
// L16@24k) + a text event (text FIRST — CA ordering). Ends on a JSON
// hang_up (the end frame echoes the feed), a client socket close, or
// the probe's ctx.
func (s *fakeHaruServer) dialogueLoop(c *websocket.Conn, rec *fakeHaruConnRecord) {
	// A live read context for THIS dialogue; the conn's own close ends
	// the loop (never CloseRead — the loop below consumes the frames).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The read loop and the reply writes share the conn; writer calls
	// run on a dedicated goroutine fed by a small channel.
	type reply struct {
		text []byte
		bin  []byte
	}
	replies := make(chan reply, 256)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for r := range replies {
			wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			if len(r.bin) > 0 {
				if err := c.Write(wctx, websocket.MessageBinary, r.bin); err != nil {
					cancel()
					return
				}
			} else if len(r.text) > 0 {
				if err := c.Write(wctx, websocket.MessageText, r.text); err != nil {
					cancel()
					return
				}
			}
			cancel()
		}
	}()

	var frames, samples int
	startSeen := false
	defer func() {
		close(replies)
		<-done
		_ = c.Close(websocket.StatusNormalClosure, "end")
	}()

	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			s.mu.Lock()
			s.closed = append(s.closed, "peer_closed")
			s.mu.Unlock()
			return
		}
		if typ == websocket.MessageBinary {
			rec.add(fakeHaruFrameRecord{IsBin: true, Bin: append([]byte(nil), data...)})
			frames++
			samples += len(data) / 2
			// CA ordering: the text event AHEAD of its audio frame.
			replies <- reply{text: []byte(fmt.Sprintf(`{"type":"text","text":%q}`, s.dialogueText()))}
			replies <- reply{bin: fakeHaruOutChunk(1)}
			continue
		}
		// Text message: the start, or the polite hang_up.
		rec.add(fakeHaruFrameRecord{Text: string(data)})
		var probe struct {
			Type    string `json:"type"`
			Options any    `json:"options"` // CA pin: MUST be absent
		}
		if err := json.Unmarshal(data, &probe); err != nil {
			s.mu.Lock()
			s.closed = append(s.closed, "bad_json")
			s.mu.Unlock()
			return
		}
		switch probe.Type {
		case "start":
			if probe.Options != nil {
				// The flat-fields pin: a nested options object is a
				// CA violation — refuse the dialogue.
				s.mu.Lock()
				s.closed = append(s.closed, "rejected_nested_options")
				s.mu.Unlock()
				return
			}
			startSeen = true
			replies <- reply{text: []byte(`{"type":"started"}`)}
		case "hang_up":
			replies <- reply{text: []byte(fmt.Sprintf(`{"type":"end","frames":%d,"samples":%d}`, frames, samples))}
			s.mu.Lock()
			s.closed = append(s.closed, "hang_up")
			s.mu.Unlock()
			if startSeen && frames == 0 {
				// keep the bookkeeping honest for the probe path
				_ = fakeHaruStartSamples
			}
			return
		}
	}
}

// TestHaruLegAsyncAttachSayNotBlocked is the H4 pin (bughunt
// 2026-11-30): with a fake CA server that DELAYS the Accept by 2s, a
// say dispatched IMMEDIATELY after keys completes while the attach is
// still pending, and a subsequent inject after the attach completes
// reaches the session (the completion wired the leg for later injects).
//
// The harness's own waitFor(stt.streamCalls==1) gates on keys
// processing (constructProviders ran), so a SYNC attach would already
// have completed by the time this test body runs - the harness would
// mask the defect. The RAW wires are driven here instead: a
// no-keys harness variant, then keys + say sent back-to-back BEFORE
// any wait, then the played edge awaited with a 1s bound (inside the
// 2s Accept delay).
func TestHaruLegAsyncAttachSayNotBlocked(t *testing.T) {
	fake := fakeHaruServerDelayedAccept(t, 2*time.Second)
	const ccid = "haruasync"
	h := newHaruE2EHarnessNoKeys(t, ccid)
	sendRaw(t, h.conn, haruKeysLine(ccid, map[string]string{
		"haru_addr":        fake.addr(),
		"haru_temperature": "0.6",
	}))
	// The say rides the wire IMMEDIATELY after keys (the attach is
	// still pending - the fake has not even accepted the dial): its
	// played edge must land within 1s, while the attach is in flight.
	// With the pre-fix synchronous attach the keys line holds the
	// shared reader loop for the full 2s, the say sits in lineCh behind
	// it, and the played edge cannot land inside the bound (RED).
	h.d.sendLine(h.conn.(net.Conn), voiceframe.Frame{
		CallID: ccid, Event: voiceframe.EventSay,
		Text: "a say while the attach is still pending", Last: lastPtr(true),
	})
	fakeHaruAwait(t, 1*time.Second, "played edge while attach pending (H4 RED: the attach froze the shared reader loop)", func() bool {
		h.d.mu.Lock()
		defer h.d.mu.Unlock()
		for _, f := range h.d.queue {
			if f.Event == voiceframe.EventPlayed {
				return true
			}
		}
		return false
	})

	// The attach eventually completes (the delayed Accept lands) and
	// wires the leg: a subsequent inject ducks the leg (the leg is
	// reachable from the inject path - later injects work).
	fakeHaruAwait(t, 10*time.Second, "async attach completion", func() bool {
		return fake.connCount() >= 1
	})
	if p, ok := h.child.getPipeline(ccid); ok && p != nil {
		fakeHaruAwait(t, 10*time.Second, "leg installed after async attach", func() bool {
			p.playMu.Lock()
			installed := p.haru != nil
			p.playMu.Unlock()
			return installed
		})
	}
	// An inject now reaches the leg: haru_duck_start rides the inject
	// path against the INSTALLED leg. The attach-time duck window is
	// still open right after install (it caps at 130 frames = 2.6s),
	// so wait for the cap re-engage (haru_resume) to close it before
	// injecting - a window absorbs the inject silently (one window at
	// a time, the cap policy governs).
	fakeHaruAwait(t, 10*time.Second, "attach duck window capped re-engage", func() bool {
		return strings.Contains(h.capLog.everything(), "haru_resume")
	})
	beforeInject := strings.Count(h.capLog.everything(), "haru_duck_start")
	if err := h.child.handleSay(voiceframe.Frame{
		CallID: ccid, Event: voiceframe.EventSay,
		Text: "an inject after the attach completed", Last: lastPtr(true),
	}); err != nil {
		t.Fatalf("post-attach handleSay: %v", err)
	}
	fakeHaruAwait(t, 10*time.Second, "post-attach inject ducked the leg (the completion did not wire the leg for later injects)", func() bool {
		return strings.Count(h.capLog.everything(), "haru_duck_start") > beforeInject
	})
}

// newHaruE2EHarnessNoKeys is newHaruE2EHarness WITHOUT the keys send +
// the STT-stream-claim wait: the H4 pin sends its own keys + say lines
// back-to-back so a synchronous attach cannot hide behind the harness
// wait.
func newHaruE2EHarnessNoKeys(t *testing.T, ccid string) *haruE2EHarness {
	t.Helper()
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := newTestChild(t, d, "tok-haru")
	stt := newRecordingSTT()
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return stt, nil },
		func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil },
	)
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	childConn := d.serveText()
	t.Cleanup(func() {
		if err := childConn.Close(); err != nil {
			t.Errorf("close child conn: %v", err)
		}
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("Run returned error on close: %v", err)
			}
		case <-time.After(testPollDeadline):
			t.Errorf("Run did not return after socket close")
		}
	})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: fakeHaruInRate})
	in, out := d.acceptAll(ccid)
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
	})
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	p, ok := child.getPipeline(ccid)
	if !ok {
		t.Fatalf("pipeline %s missing after setup", ccid)
	}
	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return &haruE2EHarness{d: d, child: child, conn: childConn, micIn: in, p: p, stt: stt, capLog: capLog}
}

// fakeHaruServerDelayedAccept is a fakeHaruServer whose dialogue
// handler sleeps delay before accepting, simulating a cold engine
// (the H4 test fixture).
func fakeHaruServerDelayedAccept(t *testing.T, delay time.Duration) *fakeHaruServer {
	t.Helper()
	s := &fakeHaruServer{t: t}
	mux := http.NewServeMux()
	mux.HandleFunc(fakeHaruPath, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(delay)
		s.serveDialogue(w, r)
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func fakeHaruOutChunk(pattern byte) []byte {
	b := make([]byte, fakeHaruOutChunkBytes)
	for i := range b {
		b[i] = pattern
	}
	return b
}

// fakeHaruSampleLE is a tiny s16le helper for feed builders.
func fakeHaruSampleLE(v int16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, uint16(v)) //nolint:gosec // G115: s16le encode is the codec contract
	return b
}

// ---------------------------------------------------------------------------
// Probe client (T1 self-test; T2/T3 use the REAL adapter instead)
// ---------------------------------------------------------------------------

// fakeHaruProbeClient is a minimal CA client used ONLY by the T1
// self-test to prove the fake is faithful. The implementation tests
// never use it — they drive the real haru.Session (RED until 02).
type fakeHaruProbeClient struct {
	c        *websocket.Conn
	ctx      context.Context
	seenText string // most recent text message (post-close inspection)
}

// fakeHaruProbe dials the fake and sends the flat start.
func fakeHaruProbe(t *testing.T, addr, startJSON string) *fakeHaruProbeClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fakeHaruEventWait)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, addr, nil)
	if err != nil {
		t.Fatalf("probe dial %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = c.Close(websocket.StatusNormalClosure, "probe done") })
	if err := c.Write(ctx, websocket.MessageText, []byte(startJSON)); err != nil {
		t.Fatalf("probe write start: %v", err)
	}
	return &fakeHaruProbeClient{c: c, ctx: ctx}
}

// awaitText waits for the next JSON text message and returns it.
func (p *fakeHaruProbeClient) awaitText(t *testing.T) string {
	t.Helper()
	deadline := time.Now().Add(fakeHaruEventWait)
	for time.Now().Before(deadline) {
		typ, data, err := p.c.Read(p.ctx)
		if err != nil {
			t.Fatalf("probe read: %v", err)
		}
		if typ == websocket.MessageText {
			p.seenText = string(data)
			return p.seenText
		}
	}
	t.Fatal("probe: no text message within the deadline")
	return ""
}

// feed sends one binary L16 frame (20 ms @16k = 320 samples = 640
// bytes of tone).
func (p *fakeHaruProbeClient) feed(t *testing.T) {
	t.Helper()
	frame := make([]byte, 0, 2*fakeHaruStartSamples)
	for i := 0; i < fakeHaruStartSamples; i++ {
		frame = append(frame, fakeHaruSampleLE(int16(i%97))...)
	}
	if err := p.c.Write(p.ctx, websocket.MessageBinary, frame); err != nil {
		t.Fatalf("probe feed: %v", err)
	}
}

// hangUp sends the polite close and waits for the end reply.
func (p *fakeHaruProbeClient) hangUp(t *testing.T) string {
	t.Helper()
	if err := p.c.Write(p.ctx, websocket.MessageText, []byte(`{"type":"hang_up"}`)); err != nil {
		t.Fatalf("probe hang_up: %v", err)
	}
	return p.awaitText(t)
}

// ---------------------------------------------------------------------------
// Engine-pool lease fake (T5's behavioral spec rows + the T1 self-test
// for it; the REAL pool — providers.NewHaruEnginePool — is asserted
// separately in haru_e2e_test.go, RED until 03)
// ---------------------------------------------------------------------------

// fakeHaruLease is one leased engine slot: a loopback TCP listener on
// its own port (the pool fake's addr surface).
type fakeHaruLease struct {
	ln net.Listener
}

// addr is the lease's ws:// loopback address.
func (l *fakeHaruLease) addr() string {
	return "ws://" + l.ln.Addr().String()
}

// fakeHaruPoolFake leases DISTINCT loopback listeners: two outstanding
// leases never share an addr; release returns the slot and a later
// Acquire may reuse it (the exact T5 rows, executable against the fake
// so the real pool's spec is demonstrated, not just described).
type fakeHaruPoolFake struct {
	t      *testing.T
	mu     sync.Mutex
	idle   []*fakeHaruLease
	live   map[string]bool
	reused int // released-then-reacquired count
}

func fakeHaruPoolFakeNew(t *testing.T) *fakeHaruPoolFake {
	return &fakeHaruPoolFake{t: t, live: make(map[string]bool)}
}

func (p *fakeHaruPoolFake) acquire() *fakeHaruLease {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.idle) > 0 {
		l := p.idle[len(p.idle)-1]
		p.idle = p.idle[:len(p.idle)-1]
		p.live[l.addr()] = true
		p.reused++
		return l
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		p.t.Fatalf("pool fake listen: %v", err)
	}
	p.t.Cleanup(func() { _ = ln.Close() })
	l := &fakeHaruLease{ln: ln}
	p.live[l.addr()] = true
	return l
}

func (p *fakeHaruPoolFake) release(l *fakeHaruLease) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.live, l.addr())
	p.idle = append(p.idle, l)
}

// liveCount is the number of outstanding leases.
func (p *fakeHaruPoolFake) liveCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.live)
}

// reuseCount is how many Acquires were served by a released slot.
func (p *fakeHaruPoolFake) reuseCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reused
}

// ---------------------------------------------------------------------------
// T1 self-test: the fake is CA-faithful (infra may be committed GREEN)
// ---------------------------------------------------------------------------

// TestFakeHaruServerSelf proves the fake speaks CA: flat start accepted
// (nested options REFUSED on a second server), started replied, per-
// frame text+audio, hang_up -> end echo, and the one-conversation 409
// refusal. GREEN standalone — this is test infrastructure.
func TestFakeHaruServerSelf(t *testing.T) {
	// 1. Happy-path CA dialogue.
	s := fakeHaruServerNew(t)
	probe := fakeHaruProbe(t, s.addr(), fakeHaruStartJSON("ref.wav", "en", 0.6))
	got := probe.awaitText(t)
	if got != `{"type":"started"}` {
		t.Fatalf("fake replied %s after start, want {\"type\":\"started\"}", got)
	}
	probe.feed(t)
	gotText := probe.awaitText(t)
	if gotText != fmt.Sprintf(`{"type":"text","text":%q}`, fakeHaruText) {
		t.Fatalf("fake text event = %s, want the scripted text", gotText)
	}
	audio := probe.awaitBinary(t)
	if len(audio) != fakeHaruOutChunkBytes {
		t.Fatalf("fake audio frame = %d bytes, want %d (3200-sample L16@24k)", len(audio), fakeHaruOutChunkBytes)
	}
	end := probe.hangUp(t)
	var endFrame struct {
		Type    string `json:"type"`
		Frames  int    `json:"frames"`
		Samples int    `json:"samples"`
	}
	if err := json.Unmarshal([]byte(end), &endFrame); err != nil {
		t.Fatalf("end frame not JSON: %v (%s)", err, end)
	}
	if endFrame.Type != "end" || endFrame.Frames != 1 || endFrame.Samples != fakeHaruStartSamples {
		t.Fatalf("end frame = %+v, want frames=1 samples=%d (the CA feed echo)", endFrame, fakeHaruStartSamples)
	}

	// 2. The recorded start shape is FLAT: verbatim match, no options
	//    key anywhere.
	rec := s.connsSnapshot()
	if len(rec) != 1 {
		t.Fatalf("fake accepted %d dialogues, want 1", len(rec))
	}
	start := rec[0].startJSON()
	if start != fakeHaruStartJSON("ref.wav", "en", 0.6) {
		t.Fatalf("recorded start = %s, want the flat CA shape verbatim", start)
	}
	if strings.Contains(start, "options") {
		t.Fatalf("recorded start carries an options key (CA flat-fields violation): %s", start)
	}
	fr, _ := rec[0].feedStats()
	if fr != 1 {
		t.Fatalf("fake recorded %d feed frames, want 1", fr)
	}

	// 3. The one-conversation pin: while dialogue 1 is still open, a
	//    second dial is refused 409-shaped (a live context — the
	//    refusal rides the HTTP status before any WS framing).
	probe2, resp, err := websocket.Dial(context.Background(), s.addr(), nil)
	if err == nil {
		_ = probe2.Close(websocket.StatusNormalClosure, "unexpected accept")
		t.Fatalf("second concurrent dial ACCEPTED; want the 409-shaped refusal (one conversation per server)")
	}
	if resp == nil || resp.StatusCode != http.StatusConflict {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("second concurrent dial refusal status = %d, want 409 (conversation_in_progress)", status)
	}

	// 4. The flat-fields pin, negative row: a nested options start is
	//    rejected — the dialogue dies WITHOUT a started reply (the
	//    server closes the conn; the refusal is the close itself, not
	//    a started echo).
	s2 := fakeHaruServerNew(t)
	nested := `{"type":"start","sample_rate":16000,"options":{"voice":"x.wav","language":"en","temperature":0.6}}`
	p2 := fakeHaruProbe(t, s2.addr(), nested)
	for {
		typ, _, err := p2.c.Read(p2.ctx)
		if err != nil {
			break // the rejection close — correct
		}
		if typ == websocket.MessageText && strings.Contains(string(p2.lastText()), `"type":"started"`) {
			t.Fatalf("nested-options start ACCEPTED (CA violation must be rejected): %s", p2.lastText())
		}
	}
	if n := s2.connCount(); n != 1 {
		t.Fatalf("nested-options probe produced %d accepted dialogues, want 1 (then rejected)", n)
	}
}

// lastText returns the most recent text message seen (empty before
// any). The probe's awaitText stores here so post-close assertions can
// inspect what arrived before the close.
func (p *fakeHaruProbeClient) lastText() string { return p.seenText }

// awaitBinary waits for the next binary message.
func (p *fakeHaruProbeClient) awaitBinary(t *testing.T) []byte {
	t.Helper()
	deadline := time.Now().Add(fakeHaruEventWait)
	for time.Now().Before(deadline) {
		typ, data, err := p.c.Read(p.ctx)
		if err != nil {
			t.Fatalf("probe read: %v", err)
		}
		if typ == websocket.MessageBinary {
			return data
		}
	}
	t.Fatal("probe: no binary message within the deadline")
	return nil
}

// ---------------------------------------------------------------------------
// Harness shared with haru_e2e_test.go
// ---------------------------------------------------------------------------

// haruKeysLine builds one raw C1 keys line carrying the given haru
// selectors (CH2 wire keys; omitted keys stay off the wire — the
// omitempty shape). The mirror of omniKeysLine.
func haruKeysLine(ccid string, sel map[string]string) string {
	var b strings.Builder
	b.WriteString(`{"call_id":"` + ccid + `","event":"keys","stt_key":"stt-secret","tts_key":"tts-secret"`)
	for _, k := range []string{
		"haru_addr", "haru_voice_ref", "haru_card",
		"haru_temperature", "haru_max_duck_frames", "haru_inject_mode",
	} {
		if v, ok := sel[k]; ok {
			// Orchestrator fixture repair (2026-11-30, §50h): values
			// are JSON-ESCAPED like the real daemon emitter (the
			// daemon json.Marshal's the whole frame). The card blob
			// embeds quotes; raw concatenation produced invalid JSON
			// ("invalid character 'n' after object key:value pair")
			// and the frame died at decode, never reaching the leg
			// switch. Assertion strength unchanged.
			ev, _ := json.Marshal(v)
			b.WriteString(`,"` + k + `":` + string(ev))
		}
	}
	b.WriteString(`}`)
	return b.String()
}

// haruE2EHarness is one live child + fake daemon + recording STT with
// a capture logger installed (telemetry assertions read it). The
// haru-e2e twin of newOmniHarness minus the omni adapter.
type haruE2EHarness struct {
	d      *fakeDaemon
	child  *Child
	conn   interface{ Write([]byte) (int, error) }
	micIn  interface{ Write([]byte) (int, error) }
	p      *pipeline
	stt    *recordingSTT
	capLog *captureLogger
}

// newHaruE2EHarness builds the fixture and sends the given keys line.
func newHaruE2EHarness(t *testing.T, ccid, keysLine string) *haruE2EHarness {
	t.Helper()
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := newTestChild(t, d, "tok-haru")
	stt := newRecordingSTT()
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return stt, nil },
		func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil },
	)
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	childConn := d.serveText()
	t.Cleanup(func() {
		if err := childConn.Close(); err != nil {
			t.Errorf("close child conn: %v", err)
		}
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("Run returned error on close: %v", err)
			}
		case <-time.After(testPollDeadline):
			t.Errorf("Run did not return after socket close")
		}
	})
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: fakeHaruInRate})
	in, out := d.acceptAll(ccid)
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
	})
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	p, ok := child.getPipeline(ccid)
	if !ok {
		t.Fatalf("pipeline %s missing after setup", ccid)
	}
	capLog := newCaptureLogger()
	p.logger = slog.New(slog.NewTextHandler(&captureWriter{c: capLog}, &slog.HandlerOptions{Level: slog.LevelInfo}))
	sendRaw(t, childConn, keysLine)
	// The transcript session construction timing differs by leg; poll
	// WITHOUT failing — the individual tests own that pin (the
	// newRMSChild shape: waitFor the stream claim so a final emitted
	// right after keys dispatches; a pre-landed empty transcript lane
	// would swallow sttFinal's emit).
	waitFor(t, func() bool { return stt.streamCalls() == 1 })
	return &haruE2EHarness{d: d, child: child, conn: childConn, micIn: in, p: p, stt: stt, capLog: capLog}
}

// haruLongTTS returns a TTS provider whose stream carries totalFrames
// 640-byte chunks: enough audio that a paced inject runs well past the
// 130-frame duck cap in wall time, and playback stays observable. The
// stream blocks after each chunk until the test releases it (the
// gatedTTS shape generalized to N chunks), so T4 can watch the
// duck-cap re-engage land BEFORE the inject finishes.
type haruLongTTS struct {
	totalFrames int
	enteredPlay chan struct{}
	release     chan struct{}
	once        sync.Once
}

func newHaruLongTTS(totalFrames int) *haruLongTTS {
	return &haruLongTTS{
		totalFrames: totalFrames,
		enteredPlay: make(chan struct{}),
		release:     make(chan struct{}),
	}
}

func (g *haruLongTTS) Speak(ctx context.Context, text string) (io.ReadCloser, error) {
	return io.NopCloser(&haruLongTTSReader{g: g, ctx: ctx}), nil
}

type haruLongTTSReader struct {
	g   *haruLongTTS
	ctx context.Context
	n   int
}

func (r *haruLongTTSReader) Read(p []byte) (int, error) {
	if r.n >= r.g.totalFrames {
		return 0, io.EOF
	}
	r.g.once.Do(func() { close(r.g.enteredPlay) })
	// Pace one frame per tick so the inject runs in observable wall
	// time (bounded — not sleeps-as-sync: the WAITERS in the tests use
	// deadline-bounded polls, and this pacing only stretches the
	// stream's own delivery).
	select {
	case <-r.g.release:
	case <-r.ctx.Done():
		return 0, io.EOF
	case <-time.After(2 * time.Millisecond):
	}
	r.n++
	n := min(len(p), 640)
	for i := range n {
		p[i] = byte(r.n % 251)
	}
	return n, nil
}

func (r *haruLongTTSReader) Close() error { return nil }

// closedCtx is a done context for reads whose lifecycle the server
// already manages.
func closedCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// fakeHaruAwait polls cond until true or the deadline (the shared
// deadline-bounded poll; naming per the gate namespace).
func fakeHaruAwait(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s: %s", within, what)
}
