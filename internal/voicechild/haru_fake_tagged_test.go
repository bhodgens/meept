//go:build e2e

package voicechild

// Haru leg INFRA whose only consumers are the e2e-TAGGED gate files
// (haru_e2e_test.go, haru_leg_lifecycle_test.go): the probe client,
// the engine-pool lease fake, the gated long-TTS provider, the
// sever-the-conn fixture, and the CA-tone generator. It STAYS behind
// the dead `//go:build e2e` tag deliberately (bughunt 2026-11-30
// RG3-H2): the untagged helpers file (haru_fake_test.go) must compile
// without pulling in coder/websocket, and the u1000 gate refuses
// tag-consumer-only symbols in an untagged file.
//
// Contract CA (frozen from the spike; the executable spec lives in
// haru_e2e_test.go). Loopback only; no secrets; no auth.

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeHaruEventWait bounds one wire event on loopback (failure
// deadline, never load — the childOmniEventWait rationale).
const fakeHaruEventWait = 10 * time.Second

// fakeHaruStartJSON builds the exact flat start shape the CA freezes
// (used by the self-test probe and the T2 adapter assertions).
func fakeHaruStartJSON(voice, language string, temperature float64) string {
	return fmt.Sprintf(`{"type":"start","sample_rate":%d,"voice":%q,"language":%q,"temperature":%v}`,
		fakeHaruInRate, voice, language, temperature)
}

// fakeHaruSampleLE is a tiny s16le helper for feed builders.
func fakeHaruSampleLE(v int16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, uint16(v)) //nolint:gosec // G115: s16le encode is the codec contract
	return b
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

// fakeHaruTone builds n bytes of deterministic non-zero PCM (the
// fakeChildLiveTone pattern, re-hosted under the haru namespace).
func fakeHaruTone(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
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

// ---------------------------------------------------------------------------
// Probe client (T1 self-test; T2/T3 use the REAL adapter instead)
// ---------------------------------------------------------------------------

// fakeHaruProbeClient is a minimal CA client used ONLY by the T1
// self-test to prove the fake is faithful. The implementation tests
// never use it — they drive the real haru.Session.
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

// ---------------------------------------------------------------------------
// Engine-pool lease fake (T5's behavioral spec rows + the T1 self-test
// for it; the REAL pool — providers.NewHaruEnginePool — is asserted
// separately in haru_e2e_test.go)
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
	p.t.Cleanup(func() {
		p.mu.Lock()
		closeErr := ln.Close()
		p.mu.Unlock()
		if closeErr != nil {
			p.t.Logf("lease listener close: %v", closeErr)
		}
	})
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
// Long gated TTS (T4/T7 fixtures): a provider whose stream carries
// totalFrames 640-byte chunks and blocks per chunk until the test
// releases it.
// ---------------------------------------------------------------------------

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
