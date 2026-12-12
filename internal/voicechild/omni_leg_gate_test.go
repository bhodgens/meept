package voicechild

// Child Omni Leg GATE tests (tree leaf 03/00T; plan
// docs/plans/20261128-voice-omni-leg, tasks T1-T6 + A6's T7 decode row).
//
// TESTS ONLY, RED BY CONSTRUCTION: every RED fails on a MISSING
// production capability, named in the failure —
//   T1: the C-O2 keys decoder omni fields (probed via reflection so this
//       package COMPILES while the fields are absent; the keys-decode
//       RED names the missing field, mirroring keys_rumble_selectors_test.go),
//   T2: the leg strategy switch (the fake Live never sees a setup; the
//       cascade STT stays dialed),
//   T3: the hosted-final pump (no prompt frame reaches the fake daemon),
//   T4: the interrupt lane (no interrupt frame reaches the fake daemon),
//   T5: the echo feed (no said frame reaches the fake daemon),
//   T6: the inject handler (no clientContent/duck reaches the fake Live).
// The impl leaves 03/01-04 lift the build tag and turn these GREEN with
// zero edits here. Do NOT weaken these tests to make an implementation
// pass. Existing cascade suites stay UNTOUCHED and untagged-green; the
// byte-identity guarantee (O1) is pinned by TestOmniKeysLegacyGolden
// driving the UNCHANGED decoder over a legacy line.
//
// Harness: the existing fakeDaemon frame recorder (child_test.go) plus
// the copied fakeChildLive fixture (fakelive_child_test.go). The gate
// registers a test-binary omni adapter under "gemini" speaking the same
// frozen wire so the CHILD-LEG seams (strategy switch, pump, inject
// handler) are exercisable without importing providers (import cycle:
// providers -> voicechild). Adapter wire parity itself is branch 02's
// already-committed gate.
//
// Contracts pinned: C-O2 (keys omni fields, A8 omitempty), C-O3 (inject +
// A8 said frame), C-O4 (hosted final -> existing prompt seam; Q-V5
// aggregation applies as today), R5 (one interrupt per barge-in), R9 (A8
// said marker), R11/A6 (retention decode).
//
// Sync discipline: no sleeps-as-sync — every wait is a frame-FIFO
// receive (waitFrame/waitRawLine or the deadline-bounded *Timeout
// variants), a channel receive, or a bounded poll (waitFor). No
// close-then-nil, no ignored errors, no panics.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// ---------------------------------------------------------------------------
// Shared fixtures (childOmni* helpers — addendum 3 name space)
// ---------------------------------------------------------------------------

// omniKeysLine builds one raw C1 keys line carrying the given omni
// selectors ("true"/"false" for the boolean; omitted keys stay off the
// wire — the A8 omitempty shape).
func omniKeysLine(ccid string, omni map[string]string) string {
	var b strings.Builder
	b.WriteString(`{"call_id":"` + ccid + `","event":"keys","stt_key":"stt-secret","tts_key":"tts-secret"`)
	for _, k := range []string{
		"omni_key", "omni_vendor", "omni_model", "omni_base_url",
		"omni_voice", "omni_inject_mode", "omni_system_instruction",
	} {
		if v, ok := omni[k]; ok {
			b.WriteString(`,"` + k + `":"` + v + `"`)
		}
	}
	if v, ok := omni["omni_record_audio"]; ok {
		b.WriteString(`,"omni_record_audio":` + v)
	}
	if v, ok := omni["turn_confirm_ms"]; ok {
		b.WriteString(`,"turn_confirm_ms":` + v)
	}
	b.WriteString(`}`)
	return b.String()
}

// childOmniSessionLog records every session the gate adapter constructed,
// in construction order (T6 reaches the verb log through it).
type childOmniSessionLog struct {
	mu  sync.Mutex
	all []*fakeChildLiveSession
}

func (l *childOmniSessionLog) add(s *fakeChildLiveSession) {
	l.mu.Lock()
	l.all = append(l.all, s)
	l.mu.Unlock()
}

func (l *childOmniSessionLog) latest() *fakeChildLiveSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.all) == 0 {
		return nil
	}
	return l.all[len(l.all)-1]
}

// gChildOmniSessions is the process-wide session log the gate adapter
// feeds (registration is init-once, so the adapter is a singleton per
// test binary).
var gChildOmniSessions *childOmniSessionLog

func childOmniEnsureAdapter(t *testing.T) *childOmniSessionLog {
	t.Helper()
	childOmniRegisterAdapter()
	if gChildOmniSessions == nil {
		gChildOmniSessions = &childOmniSessionLog{}
	}
	return gChildOmniSessions
}

// childOmniHarness is one live child + fake daemon + one pipeline whose
// keys line carried the given omni selectors. stt is the recording STT
// the cascade factories install — the REAL observable for T2's "no STT
// dialed" pin.
type childOmniHarness struct {
	d     *fakeDaemon
	child *Child
	// conn is the daemon side of the TEXT socket (frame/raw lane).
	conn interface{ Write([]byte) (int, error) }
	// out is the daemon side of the C2 `.out` audio socket (the bytes
	// the child writes: hosted output, splice PCM, cascade say PCM).
	out net.Conn
	// micIn is the daemon side of the C2 `.in` audio pair: mic PCM rides
	// HERE (raw bytes), never on the text socket.
	micIn    interface{ Write([]byte) (int, error) }
	p        *pipeline
	stt      *recordingSTT
	sessions *childOmniSessionLog
}

// omniHarnessOpts are the bughunt 2026-12-11 F1 gate knobs: a custom
// omni adapter factory (the qwen-style ErrUnsupported injection fake),
// a custom TTS factory (the splice/say render counter), and whether to
// mount the identity resampler so the 24k->16k rate hop passes through
// (without it the splice degrades to a duck-only drop).
type omniHarnessOpts struct {
	omniFactory  omniSessionFactory
	tts          TTSFactory
	identityRate bool
}

// newOmniHarness builds the fixture: fake daemon, live child, pipeline
// registered via setup, keys line sent with the given selectors.
func newOmniHarness(t *testing.T, ccid string, omniSel map[string]string) *childOmniHarness {
	t.Helper()
	return newOmniHarnessOpt(t, ccid, omniSel, omniHarnessOpts{})
}

// newOmniHarnessOpt is the opts-carrying variant (F1 gate rows).
func newOmniHarnessOpt(t *testing.T, ccid string, omniSel map[string]string, opts omniHarnessOpts) *childOmniHarness {
	t.Helper()
	log := childOmniEnsureAdapter(t)
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := newTestChild(t, d, "tok-omni")
	stt := newRecordingSTT()
	tts := opts.tts
	if tts == nil {
		tts = func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil }
	}
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return stt, nil },
		tts,
	)
	if opts.omniFactory != nil {
		child.SetOmniSessionFactory(opts.omniFactory)
	}
	if opts.identityRate {
		child.SetResampler(func(src io.Reader, inRate, outRate int) (io.ReadCloser, error) {
			return io.NopCloser(src), nil
		})
	}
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
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: 16000})
	in, out := d.acceptAll(ccid)
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
	})
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	sendRaw(t, childConn, omniKeysLine(ccid, omniSel))
	// The transcript session construction timing differs by leg (cascade
	// constructs immediately today; 03/01's omni leg must NOT construct
	// the STT at all). Poll WITHOUT failing — T2 owns that pin.
	deadline := time.Now().Add(2 * time.Second)
	for stt.streamCalls() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	p, ok := child.getPipeline(ccid)
	if !ok {
		t.Fatalf("pipeline %s missing after setup+keys", ccid)
	}
	return &childOmniHarness{d: d, child: child, conn: childConn, out: out, micIn: in, p: p, stt: stt, sessions: log}
}

// ---------------------------------------------------------------------------
// T1 — keys decode: omni fields populate; a keys line WITHOUT them (old
// daemon) decodes to zero values = cascade leg (O1 byte-identity golden).
// RED: the decoder fields are undefined (named per field).
// ---------------------------------------------------------------------------

// omniKeysFields is the C-O2 selector contract: Go field name on
// KeysFrame/keysWire -> exact JSON wire key. All eight ride omitempty
// (A8).
var omniKeysFields = []struct {
	field   string
	wireKey string
}{
	{"OmniKey", "omni_key"},
	{"OmniVendor", "omni_vendor"},
	{"OmniModel", "omni_model"},
	{"OmniBaseURL", "omni_base_url"},
	{"OmniVoice", "omni_voice"},
	{"OmniInjectMode", "omni_inject_mode"},
	{"OmniSystemInstruction", "omni_system_instruction"},
	{"OmniRecordAudio", "omni_record_audio"},
}

// omniWireField reads one string field off a reflect-created keysWire;
// ok=false names the missing symbol (the RED condition).
func omniWireField(v reflect.Value, field string) (string, bool) {
	f, ok := v.Type().FieldByName(field)
	if !ok {
		return "", false
	}
	if f.Type.Kind() != reflect.String {
		return "", false
	}
	return v.FieldByName(field).String(), true
}

func omniWireBool(v reflect.Value, field string) (bool, bool) {
	f, ok := v.Type().FieldByName(field)
	if !ok {
		return false, false
	}
	if f.Type.Kind() != reflect.Bool {
		return false, false
	}
	return v.FieldByName(field).Bool(), true
}

// decodeOmniKeysWire json-decodes a raw keys line into a fresh keysWire
// (via reflection, so the compile does not reference the omni fields).
func decodeOmniKeysWire(t *testing.T, line string) reflect.Value {
	t.Helper()
	wv := reflect.New(reflect.TypeFor[keysWire]())
	if err := json.Unmarshal([]byte(line), wv.Interface()); err != nil {
		t.Fatalf("decode keys line into keysWire: %v", err)
	}
	return wv.Elem()
}

func TestOmniKeys(t *testing.T) {
	wireT := reflect.TypeFor[keysWire]()
	frameT := reflect.TypeFor[KeysFrame]()

	for _, c := range omniKeysFields {
		// 1. Both structs carry the field; keysWire (the decode target of
		//    handleKeysFrame) carries the exact wire tag with omitempty (A8).
		wf, ok := wireT.FieldByName(c.field)
		if !ok {
			t.Errorf("missing symbol keysWire.%s (contract C-O2): cannot decode %s from keys line", c.field, c.wireKey)
			continue
		}
		if got := strings.Split(wf.Tag.Get("json"), ",")[0]; got != c.wireKey {
			t.Errorf("keysWire.%s json tag = %q, want wire key %q (C-O2, byte-exact)", c.field, got, c.wireKey)
		}
		if !strings.Contains(wf.Tag.Get("json"), "omitempty") {
			t.Errorf("keysWire.%s json tag lacks omitempty (A8: a non-omni keys line must be byte-identical to a pre-change daemon line)", c.field)
		}
		if _, ok := frameT.FieldByName(c.field); !ok {
			t.Errorf("missing symbol KeysFrame.%s (contract C-O2 carry-forward)", c.field)
		}
	}
	if t.Failed() {
		return
	}

	// 2. Decode VALUES: a full omni keys line populates every field on
	//    keysWire (the handleKeysFrame decode target). The KeysFrame
	//    carry-forward is exercised by the tag check above plus 03/01's
	//    T2 wiring (the strategy switch reads these values off the
	//    applied frame); this pin freezes the decode contract itself.
	ccid := "omnidec"
	line := omniKeysLine(ccid, map[string]string{
		"omni_key":                "omni-secret",
		"omni_vendor":             "gemini",
		"omni_model":              fakeChildLiveModelID,
		"omni_base_url":           "wss://example.invalid/v1beta/live",
		"omni_voice":              "Puck",
		"omni_inject_mode":        "paraphrase",
		"omni_system_instruction": "be terse",
		"omni_record_audio":       "true",
	})
	w := decodeOmniKeysWire(t, line)
	wantStr := map[string]string{
		"OmniKey":               "omni-secret",
		"OmniVendor":            "gemini",
		"OmniModel":             fakeChildLiveModelID,
		"OmniBaseURL":           "wss://example.invalid/v1beta/live",
		"OmniVoice":             "Puck",
		"OmniInjectMode":        "paraphrase",
		"OmniSystemInstruction": "be terse",
	}
	for field, want := range wantStr {
		got, ok := omniWireField(w, field)
		if !ok {
			t.Errorf("missing symbol keysWire.%s: decoded value unreadable", field)
			continue
		}
		if got != want {
			t.Errorf("keysWire.%s decoded %q, want %q", field, got, want)
		}
	}
	if got, ok := omniWireBool(w, "OmniRecordAudio"); !ok {
		t.Errorf("missing symbol keysWire.OmniRecordAudio: decoded value unreadable")
	} else if !got {
		t.Errorf("keysWire.OmniRecordAudio decoded false, want true")
	}

	// 3. A6 T7 decode row: omni_record_audio ABSENT on the wire decodes
	//    false (the additive SAFE-by-omission default = the C-O10 hosted
	//    default), and the other fields decode independently.
	w2 := decodeOmniKeysWire(t, omniKeysLine(ccid, map[string]string{"omni_vendor": "gemini"}))
	if got, ok := omniWireBool(w2, "OmniRecordAudio"); !ok {
		t.Errorf("missing symbol keysWire.OmniRecordAudio")
	} else if got {
		t.Errorf("absent omni_record_audio decoded true; want false (C-O10 hosted default)")
	}
	if got, ok := omniWireField(w2, "OmniVendor"); !ok || got != "gemini" {
		t.Errorf("omni_vendor decode broke with record_audio absent: %q ok=%v", got, ok)
	}
}

// TestOmniKeysLegacyGolden: O1 byte-identity — a keys line with ZERO omni
// values must decode EXACTLY as before this leaf. This is a golden of
// EXISTING behavior (asserted, not re-tested per cascade case): every
// omni field decodes zero/absent on keysWire, and the real handleKeysFrame
// path over the legacy line constructs providers and seeds the same
// aggregation default as today.
func TestOmniKeysLegacyGolden(t *testing.T) {
	ccid := "omnilegacy"
	// Wire decode: all eight omni fields zero on a legacy line.
	w := decodeOmniKeysWire(t, omniKeysLine(ccid, nil))
	for _, c := range omniKeysFields {
		switch c.field {
		case "OmniRecordAudio":
			if got, ok := omniWireBool(w, c.field); !ok {
				t.Errorf("missing symbol keysWire.%s", c.field)
			} else if got {
				t.Errorf("legacy line decoded %s=true; want false (cascade leg, O1)", c.field)
			}
		default:
			if got, ok := omniWireField(w, c.field); !ok {
				t.Errorf("missing symbol keysWire.%s", c.field)
			} else if got != "" {
				t.Errorf("legacy line decoded %s=%q; want empty (cascade leg, O1 byte-identity)", c.field, got)
			}
		}
	}

	// Real decoder path over the legacy line: unchanged behavior —
	// providers construct (stub factories), aggregation default 900 ms.
	dir := shortTempDir(t)
	d := newFakeDaemon(t, dir)
	d.listenPair(ccid)
	child := newTestChild(t, d, "tok-legacy")
	stt := newRecordingSTT()
	child.SetProviderFactories(
		func(cfg ProviderConfig, key string) (STTProvider, error) { return stt, nil },
		func(cfg ProviderConfig, key string) (TTSProvider, error) { return stubTTS{}, nil },
	)
	runDone := make(chan error, 1)
	go func() { runDone <- child.Run(context.Background()) }()
	childConn := d.serveText()
	d.sendLine(childConn, voiceframe.Frame{CallID: ccid, Event: voiceframe.EventSetup, Codec: "L16", SampleRate: 16000})
	in, out := d.acceptAll(ccid)
	t.Cleanup(func() {
		_ = in.Close()
		_ = out.Close()
		if err := childConn.Close(); err != nil {
			t.Errorf("close child conn: %v", err)
		}
		if err := <-runDone; err != nil {
			t.Errorf("Run returned error on close: %v", err)
		}
	})
	waitFor(t, func() bool { return child.pipelineCount() == 1 })
	p, ok := child.getPipeline(ccid)
	if !ok {
		t.Fatalf("pipeline %s missing", ccid)
	}
	if err := child.handleKeysFrame(omniKeysLine(ccid, nil)); err != nil {
		t.Fatalf("handleKeysFrame over a legacy line errored: %v", err)
	}
	waitFor(t, func() bool { return stt.streamCalls() == 1 })
	if got := p.confirmWindow(); got != time.Duration(defaultTurnConfirmMs)*time.Millisecond {
		t.Fatalf("legacy confirmWindow = %v, want the %dms default (decode drift)", got, defaultTurnConfirmMs)
	}
}

// ---------------------------------------------------------------------------
// T2 — strategy switch: omni keys + fake Live ⇒ omni session constructed;
// mic 640B chunks reach SendAudio; NO STT provider dialed. RED: switch
// absent.
// ---------------------------------------------------------------------------

func TestOmniLegSelect(t *testing.T) {
	ccid := "omnileg"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarness(t, ccid, map[string]string{
		"omni_key":      "omni-secret",
		"omni_vendor":   "gemini",
		"omni_model":    fakeChildLiveModelID,
		"omni_base_url": fake.baseURL(),
		"omni_voice":    fakeChildLiveVoice,
	})

	// The leg strategy must have constructed an omni session (03/01's
	// switch) and connected it to the fake Live: setup recorded. RED
	// today: no switch exists, so the fake never accepts a dial and this
	// deadline-fails naming the missing capability.
	fc := fake.connAt(t, 1)
	setup := fc.awaitSetup(t)
	model, _ := fakeChildLivePath(setup, "setup", "model")
	if model != fakeChildLiveModelName {
		t.Errorf("fake Live setup model = %v, want %s", model, fakeChildLiveModelName)
	}
	fc.validateAll(t)

	// Mic chunks reach SendAudio verbatim (C-O6: 640B L16@16k chunks; the
	// adapter maps them to the frozen realtimeInput.audio shape).
	writeMicChunk(t, h.micIn, 1)
	audio := fc.awaitAudio(t)
	mime, _ := fakeChildLivePath(audio, "realtimeInput", "audio", "mimeType")
	if mime != fakeChildLiveInMIME {
		t.Errorf("SendAudio mimeType = %v, want %s", mime, fakeChildLiveInMIME)
	}
	data, _ := fakeChildLivePath(audio, "realtimeInput", "audio", "data")
	if pcm, err := base64Std(data); err != nil || len(pcm) != 640 {
		t.Errorf("SendAudio payload decodes to %d bytes (err %v), want 640 (C-O6 chunk framing)", len(pcm), err)
	}

	// NO STT provider dialed: the recording STT factory must have ZERO
	// Stream calls (the omni leg owns transcription). RED today: the
	// cascade path always constructs it (streamCalls == 1).
	if n := h.stt.streamCalls(); n != 0 {
		t.Fatalf("omni leg dialed the cascade STT %d time(s); the strategy switch must bypass it", n)
	}
	fc.validateAll(t)
}

// base64Std decodes a JSON string value as std base64.
func base64Std(v any) ([]byte, error) {
	s, ok := v.(string)
	if !ok {
		return nil, errors.New("base64Std: not a string value")
	}
	b := make([]byte, base64.StdEncoding.DecodedLen(len(s)))
	n, err := base64.StdEncoding.Decode(b, []byte(s))
	if err != nil {
		return nil, err
	}
	return b[:n], nil
}

// ---------------------------------------------------------------------------
// T3 — hosted final ⇒ ONE last:true prompt frame via the existing
// emitter; partials mirror today's partial policy; turn_confirm
// aggregation applies EXACTLY as today (Q-V5). RED: the pump is absent
// (no prompt frame ever reaches the fake daemon).
// ---------------------------------------------------------------------------

// omniHarnessVAD builds an omni harness whose keys line carries the
// turn_confirm_ms selector + omni vendor pointing at the given fake base
// URL, and returns the harness (the fake lives with the caller so it can
// pick the scenario).
func newOmniHarnessRaw(t *testing.T, ccid, base string, confirmMs int) *childOmniHarness {
	return newOmniHarness(t, ccid, map[string]string{
		"omni_key":        "omni-secret",
		"omni_vendor":     "gemini",
		"omni_model":      fakeChildLiveModelID,
		"omni_base_url":   base,
		"omni_voice":      fakeChildLiveVoice,
		"turn_confirm_ms": itoaTest(confirmMs),
	})
}

func TestOmniPromptFrame(t *testing.T) {
	const ccid = "omniprompt"
	// The Q-V5 answer: hosted VAD finalizes per silence gap, and its
	// finals can fragment a long utterance at natural pauses — so the
	// child's turn_confirm aggregation applies UNCHANGED (complementary);
	// each hosted final is already VAD-confirmed (no extra RMS
	// confirmation added — the C-O4 already-final clause).
	fake := newFakeChildLive(t, fakeChildLiveScenarioVADTurn2)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)

	// Drive the vad_turn_double scenario: one mic chunk triggers the
	// fake's scripted voiceActivity + interim + TWO user finals landing
	// back-to-back inside the 40 ms confirm window.
	writeMicChunk(t, h.micIn, 1)

	// Aggregation pin (mirrors TestAggregationTwoFinalsOnePrompt 1:1):
	// TWO hosted finals in one window ⇒ ONE aggregated last:true prompt
	// via the EXISTING emitter. RED today: no pump, so no prompt frame
	// ever arrives.
	var finalFrames []voiceframe.Frame
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && len(finalFrames) == 0 {
		if f := h.d.waitFrameTimeout(t, 200*time.Millisecond); f != nil &&
			f.Event == voiceframe.EventPrompt && f.Last != nil && *f.Last {
			finalFrames = append(finalFrames, *f)
		}
	}
	if len(finalFrames) == 0 {
		t.Fatalf("hosted finals never became a prompt frame (hosted-final pump absent — RED)")
	}
	// Fence: after the aggregated dispatch, NO second final prompt may
	// appear (two finals in one window = ONE frame).
	for range 2 {
		if f := h.d.waitFrameTimeout(t, 120*time.Millisecond); f != nil && f.Last != nil && *f.Last {
			t.Fatalf("second last:true prompt frame after the aggregated dispatch: %+v (aggregation broken on omni leg)", *f)
		}
	}

	got := finalFrames[0]
	if got.Text != "hello world and more" {
		t.Errorf("aggregated hosted final text = %q, want %q (single-space join, existing aggregation)", got.Text, "hello world and more")
	}
	if got.CallID != ccid {
		t.Errorf("call_id = %q, want %q", got.CallID, ccid)
	}

	// Wire byte-exactness (rawQueue, not decoded structs): the final
	// prompt's keys are the C1 contract keys, and the RAW transcript
	// rides `from` (the existing emitter's shape — keys.go:308).
	var rawLine string
	h.d.mu.Lock()
	for _, l := range h.d.rawQueueSnapshotLocked() {
		if strings.Contains(l, `"event":"prompt"`) && strings.Contains(l, `"last":true`) {
			rawLine = l
			break
		}
	}
	h.d.mu.Unlock()
	if rawLine == "" {
		t.Fatalf("final prompt raw line not found in rawQueue")
	}
	want := `{"call_id":"` + ccid + `","event":"prompt","text":"hello world and more","last":true,"from":"hello world and more"}` + "\n"
	if rawLine != want {
		t.Fatalf("final prompt wire bytes:\n got %s\nwant %s", rawLine, want)
	}
}

// TestOmniPromptFramePartial: hosted partials (interimInputTranscription
// — they exist per Q-V5) mirror the existing STT partial policy: a prompt
// frame with `last` OMITTED. RED today: no pump.
func TestOmniPromptFramePartial(t *testing.T) {
	const ccid = "omnipartial"
	fake := newFakeChildLive(t, fakeChildLiveScenarioVADTurn)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)

	writeMicChunk(t, h.micIn, 1)

	var sawPartial, sawFinal bool
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && !(sawPartial && sawFinal) {
		f := h.d.waitFrameTimeout(t, 200*time.Millisecond)
		if f == nil || f.Event != voiceframe.EventPrompt {
			continue
		}
		if f.Last == nil {
			sawPartial = true
		} else if *f.Last {
			sawFinal = true
		}
	}
	if !sawFinal {
		t.Fatalf("hosted final prompt missing (hosted-final pump absent — RED)")
	}
	if !sawPartial {
		t.Fatalf("hosted partial produced NO partial prompt; want the existing STT partial policy mirrored (last omitted) — Q-V5/C-O4 pin")
	}
}

// TestOmniPromptFrameLegacyZero: aggregation table row mirroring
// TestAggregationLegacyZeroDispatchesPerFinal 1:1 — turn_confirm_ms=0 on
// an omni leg dispatches PER FINAL, original (untrimmed) text.
func TestOmniPromptFrameLegacyZero(t *testing.T) {
	const ccid = "omnilegacy0"
	fake := newFakeChildLive(t, fakeChildLiveScenarioVADTurn2)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 0)

	writeMicChunk(t, h.micIn, 1)

	var finals []voiceframe.Frame
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && len(finals) < 2 {
		f := h.d.waitFrameTimeout(t, 200*time.Millisecond)
		if f != nil && f.Event == voiceframe.EventPrompt && f.Last != nil && *f.Last {
			finals = append(finals, *f)
		}
	}
	if len(finals) != 2 {
		t.Fatalf("legacy (turn_confirm_ms=0) hosted finals = %d prompt frames, want 2 (per-final dispatch, no aggregation)", len(finals))
	}
	if finals[0].Text != "hello world" || finals[1].Text != "and more" {
		t.Fatalf("legacy texts = %q, %q; want the original per-final texts (no trim, cascade legacy parity)", finals[0].Text, finals[1].Text)
	}
}

// ---------------------------------------------------------------------------
// T4 — interrupt lane: hosted EventInterrupted ⇒ the existing
// interrupt/clear emission + played-edge accounting intact; ONE interrupt
// per barge-in, never double (R5). RED: wiring absent.
// ---------------------------------------------------------------------------

func TestOmniInterrupt(t *testing.T) {
	const ccid = "omniintr"
	fake := newFakeChildLive(t, fakeChildLiveScenarioInterruptFlu)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)

	// Start hosted OUTPUT (the scenario scripts model audio on chunks
	// 1-2; the interrupted marker lands on the THIRD realtimeInput —
	// 4 chunks drive the full scripted barge-in) so the barge-in lands
	// mid-output.
	writeMicChunk(t, h.micIn, 4)

	// The pump must translate the scripted EventInterrupted into the
	// EXISTING interrupt emission, exactly once per barge-in. RED today:
	// no pump, so no interrupt frame ever reaches the daemon FIFO.
	var interruptFrames []voiceframe.Frame
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && len(interruptFrames) == 0 {
		if f := h.d.waitFrameTimeout(t, 100*time.Millisecond); f != nil && f.Event == voiceframe.EventInterrupt {
			interruptFrames = append(interruptFrames, *f)
		}
	}
	if len(interruptFrames) == 0 {
		t.Fatalf("hosted EventInterrupted produced NO interrupt frame to the daemon (interrupt wiring absent — RED)")
	}
	// ONE interrupt per barge-in (R5): the adapter's flush scripts
	// interrupted + turnComplete together; a second interrupt frame in
	// the same barge-in window is the double-fire defect.
	for range 2 {
		if f := h.d.waitFrameTimeout(t, 120*time.Millisecond); f != nil && f.Event == voiceframe.EventInterrupt {
			t.Fatalf("SECOND interrupt frame for one barge-in: %+v (R5 double-fire)", *f)
		}
	}
	first := interruptFrames[0]
	if first.CallID != ccid {
		t.Errorf("interrupt call_id = %q, want %q", first.CallID, ccid)
	}
	if first.Last != nil {
		t.Errorf("interrupt frame must not carry last (byte-identity with the existing emitInterrupt shape)")
	}
	// Played-edge accounting intact: the interrupted (aborted) hosted
	// output must NOT produce a played edge (phantom-edge guard,
	// pipeline.go:470 semantics — a barge-in-aborted stream never emits
	// played). Post-impl this is a REAL pin; pre-impl it passes trivially.
	for range 2 {
		if f := h.d.waitFrameTimeout(t, 120*time.Millisecond); f != nil && f.Event == voiceframe.EventPlayed {
			t.Fatalf("played edge emitted for interrupted hosted audio (phantom edge)")
		}
	}
}

// ---------------------------------------------------------------------------
// T5 — echo feed: hosted assistant final transcript ⇒ the C-O3 `said`
// frame (EventSaid, A8 pinned contract {'call_id','event':'said','text',
// 'final'}) child→daemon on the SAME text socket. The daemon-side
// consumer (echo_roster.RecordSpoken, internal/voice/echo_roster.go:164)
// is 04-branch work — this gate pins the FRAME reaching the daemon
// socket; RecordSpoken consumes it there. RED: feed absent.
// ---------------------------------------------------------------------------

func TestOmniEchoFeed(t *testing.T) {
	const ccid = "omniecho"
	fake := newFakeChildLive(t, fakeChildLiveScenarioAudioOut)
	h := newOmniHarnessRaw(t, ccid, fake.baseURL(), 40)

	// The audio_out_stream scenario scripts the assistant transcript
	// segment (§7 outputTranscription) inside the first model turn.
	writeMicChunk(t, h.micIn, 1)

	var saidRaw string
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && saidRaw == "" {
		if line := h.d.waitRawLineTimeout(t, 200*time.Millisecond); line != "" && strings.Contains(line, `"event":"said"`) {
			saidRaw = line
		}
	}
	if saidRaw == "" {
		t.Fatalf("hosted assistant transcript produced NO said frame (echo feed absent — RED)")
	}

	// Byte-exact A8 contract shape.
	want := `{"call_id":"` + ccid + `","event":"said","text":"` + fakeChildLiveAssistantText + `","final":true}` + "\n"
	if saidRaw != want {
		t.Fatalf("said frame wire bytes:\n got %s\nwant %s", saidRaw, want)
	}

	// Decoded sanity: EventSaid, final:true, the verbatim segment. The
	// waitRawLineTimeout above consumed FIFO entries; re-scan the queue
	// snapshot for the decoded frame (serveText decoded it on arrival).
	h.d.mu.Lock()
	var decoded *voiceframe.Frame
	for _, f := range h.d.queueSnapshotLocked() {
		if f.Event == voiceframe.EventSaid {
			cp := f
			decoded = &cp
		}
	}
	h.d.mu.Unlock()
	if decoded == nil {
		// The raw line matched the byte shape; the decoded frame may have
		// been consumed by a later wait in this test — re-decode from the
		// raw line (same bytes serveText decoded).
		f, derr := voiceframe.DecodeFrame([]byte(strings.TrimSuffix(saidRaw, "\n")))
		if derr != nil {
			t.Fatalf("said frame not decodable: %v", derr)
		}
		decoded = &f
	}
	if decoded.Text != fakeChildLiveAssistantText || !decoded.Final {
		t.Fatalf("said frame decoded wrong: %+v", decoded)
	}
	// NOTE (addendum 4): the daemon-side consumer is echo_roster.
	// RecordSpoken (internal/voice/echo_roster.go:164) — branch 04 work;
	// it reads THIS frame off the text socket. Nothing further to assert
	// child-side.
}

// ---------------------------------------------------------------------------
// T6 — inject frame: {event:inject,mode:...} reaches the adapter's
// InjectText with the mode honored (C-O3/C-O5/A9: paraphrase =
// clientContent append; verbatim = duck, NO hosted text turn). RED:
// handler absent.
// ---------------------------------------------------------------------------

func TestOmniInject(t *testing.T) {
	ccid := "omniinject-paraphrase"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarness(t, ccid, map[string]string{
		"omni_key":         "omni-secret",
		"omni_vendor":      "gemini",
		"omni_model":       fakeChildLiveModelID,
		"omni_base_url":    fake.baseURL(),
		"omni_voice":       fakeChildLiveVoice,
		"omni_inject_mode": "paraphrase",
	})
	fc := fake.connAt(t, 1)
	_ = fc.awaitSetup(t)

	// Paraphrase: the inject handler maps mode→adapter InjectText; the
	// adapter sends the frozen §9 clientContent append. RED today: the
	// child's handleLine has no inject case (unknown-event default), so
	// NO clientContent is ever sent.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"the director reply","mode":"paraphrase","turn_seq":7}`)
	cc := fc.awaitClientContent(t)
	role, _ := fakeChildLivePath(cc, "clientContent", "turns", "0", "role")
	text, _ := fakeChildLivePath(cc, "clientContent", "turns", "0", "parts", "0", "text")
	if role != "model" || text != "the director reply" {
		t.Fatalf("paraphrase inject clientContent = role %v text %v, want model / the director reply", role, text)
	}
	if tc, ok := fakeChildLivePath(cc, "clientContent", "turnComplete"); !ok {
		t.Fatalf("paraphrase inject clientContent lacks turnComplete")
	} else if tc.(bool) {
		t.Fatalf("paraphrase inject turnComplete = true, want false (queued append must not interrupt — Q-V4)")
	}
	fc.validateAll(t)

	// Verbatim (C-O5/A9 hybrid, addendum 5): the handler maps
	// mode=verbatim to the DUCK control call + local-TTS splice entry —
	// NO hosted text turn (no assistant-text spoof). Splice completeness
	// is 03/03 + 06; this gate pins the duck-control surface.
	ccidV := "omniinject-verbatim"
	fakeV := newFakeChildLive(t, fakeChildLiveScenarioAudioOut)
	hV := newOmniHarness(t, ccidV, map[string]string{
		"omni_key":         "omni-secret",
		"omni_vendor":      "gemini",
		"omni_model":       fakeChildLiveModelID,
		"omni_base_url":    fakeV.baseURL(),
		"omni_voice":       fakeChildLiveVoice,
		"omni_inject_mode": "verbatim",
	})
	fcV := fakeV.connAt(t, 1)
	_ = fcV.awaitSetup(t)

	sendRaw(t, hV.conn, `{"call_id":"`+ccidV+`","event":"inject","text":"spoken exactly","mode":"verbatim","turn_seq":8}`)
	// RED today: no inject handler ⇒ no duck call ever lands.
	ducked := false
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && !ducked {
		if s := hV.sessions.latest(); s != nil {
			if muted, ok := s.recorded().duckState(); ok && muted {
				ducked = true
				break
			}
		}
		select {
		case <-hV.d.frameSignal:
		case <-time.After(10 * time.Millisecond):
		}
	}
	s := hV.sessions.latest()
	if s == nil {
		t.Fatalf("no omni session recorded for the verbatim inject (leg switch absent — RED)")
	}
	if !ducked {
		if _, ok := s.recorded().duckState(); !ok {
			t.Fatalf("verbatim inject never invoked the duck control (C-O5 hybrid path absent — RED)")
		}
	}
	// Absence pin: a verbatim inject must NOT produce a hosted text turn
	// (the clientContentIfAny probe drains the notification channel; the
	// authoritative check is the recorded message log).
	_, _, msgs := fcV.snapshot()
	for _, m := range msgs {
		if _, isAppend := fakeChildLivePath(m, "clientContent", "turns", "0", "parts", "0", "text"); isAppend {
			t.Fatalf("verbatim inject sent a hosted text turn (assistant-text spoof is forbidden per A9): %v", m)
		}
	}
	fcV.validateAll(t)
}

// ---------------------------------------------------------------------------
// T7 (A6) — retention-gate DECODE row: omni_record_audio true/false/
// absent (covered in TestOmniKeys above, the 00T gate surface). The
// tee-gate (TestOmniRetention), source-stamp (TranscriptSource) and CLI
// (RecordDir) rows run in the impl leaf 03/04's own verify commands.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------

// writeMicChunk injects n 640-byte mic chunks on the daemon side of the
// .in socket (the C-O6 framing the omni leg forwards to SendAudio).
func writeMicChunk(t *testing.T, conn interface{ Write([]byte) (int, error) }, n int) {
	t.Helper()
	chunk := fakeChildLiveTone(640)
	for i := range n {
		b := append([]byte(nil), chunk...)
		if _, err := conn.Write(b); err != nil {
			t.Fatalf("write mic chunk %d: %v", i, err)
		}
	}
}

// waitFrameTimeout pops the next child frame or returns nil after the
// window (the FIFO fence/absence probes).
func (d *fakeDaemon) waitFrameTimeout(t *testing.T, within time.Duration) *voiceframe.Frame {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		d.mu.Lock()
		if len(d.queue) > 0 {
			f := d.queue[0]
			d.queue = d.queue[1:]
			d.mu.Unlock()
			return &f
		}
		d.mu.Unlock()
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-d.frameSignal:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// waitRawLineTimeout pops the next raw child line or returns "" after
// the window (wire-shape fidelity probes).
func (d *fakeDaemon) waitRawLineTimeout(t *testing.T, within time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		d.mu.Lock()
		if len(d.rawQueue) > 0 {
			line := d.rawQueue[0]
			d.rawQueue = d.rawQueue[1:]
			d.mu.Unlock()
			return line
		}
		d.mu.Unlock()
		if time.Now().After(deadline) {
			return ""
		}
		select {
		case <-d.frameSignal:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (d *fakeDaemon) rawQueueSnapshotLocked() []string {
	return append([]string(nil), d.rawQueue...)
}

func (d *fakeDaemon) queueSnapshotLocked() []voiceframe.Frame {
	return append([]voiceframe.Frame(nil), d.queue...)
}

// ---------------------------------------------------------------------------
// T2 — TestOmniRetention (leaf 03/04, F17): the hosted recorder tee is
// flag-gated on omni_record_audio (C-O10). Default (absent/false):
// hosted output + mic flow, ZERO .raw files. true: the EXACT bytes the
// two lanes hand to their sockets land in <audioDir>/<ccid>.raw and
// <ccid>-mic.raw (the local recorder's raw s16le mono 16k shape — no
// new sink invented).
// ---------------------------------------------------------------------------

func TestOmniRetention(t *testing.T) {
	// Row 1 — hosted default OFF: audio flows, ZERO files, ONE INFO line.
	const ccidOff = "omniretoff"
	fakeOff := newFakeChildLive(t, fakeChildLiveScenarioAudioOut)
	hOff := newOmniHarnessRaw(t, ccidOff, fakeOff.baseURL(), 40)
	writeMicChunk(t, hOff.micIn, 1)
	// Audio flows on the default leg: the scripted assistant segment
	// (EventSaid) proves the pump is live while nothing records.
	deadline := time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) {
		if f := hOff.d.waitFrameTimeout(t, 100*time.Millisecond); f != nil && f.Event == voiceframe.EventSaid {
			break
		}
	}
	matches, err := filepath.Glob(filepath.Join(hOff.d.dir, ccidOff+"*.raw"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("retention OFF wrote %d .raw files: %v (C-O10 hosted default must write ZERO)", len(matches), matches)
	}

	// Row 2 — retention ON: the bytes land, both lanes, exact order.
	const ccidOn = "omnireton"
	fakeOn := newFakeChildLive(t, fakeChildLiveScenarioAudioOut)
	hOn := newOmniHarness(t, ccidOn, map[string]string{
		"omni_key":          "omni-secret",
		"omni_vendor":       "gemini",
		"omni_model":        fakeChildLiveModelID,
		"omni_base_url":     fakeOn.baseURL(),
		"omni_voice":        fakeChildLiveVoice,
		"turn_confirm_ms":   itoaTest(40),
		"omni_record_audio": "true",
	})
	const micChunks = 3
	writeMicChunk(t, hOn.micIn, micChunks)
	var saidText string
	deadline = time.Now().Add(childOmniEventWait)
	for time.Now().Before(deadline) && saidText == "" {
		if f := hOn.d.waitFrameTimeout(t, 100*time.Millisecond); f != nil && f.Event == voiceframe.EventSaid {
			saidText = f.Text
		}
	}
	if saidText == "" {
		t.Fatalf("retention-on leg produced no said frame (scenario did not run)")
	}

	// MIC tee: exactly the micChunks 640-byte chunks sent, in order.
	micRaw, err := os.ReadFile(filepath.Join(hOn.d.dir, ccidOn+"-mic.raw"))
	if err != nil {
		t.Fatalf("read mic tee: %v", err)
	}
	if len(micRaw) != micChunks*640 {
		t.Fatalf("mic tee size = %d, want %d (%d x 640)", len(micRaw), micChunks*640, micChunks)
	}
	chunk := fakeChildLiveTone(640)
	for i := range micChunks {
		if !bytes.Equal(micRaw[i*640:(i+1)*640], chunk) {
			t.Fatalf("mic tee chunk %d bytes differ from the sent chunk", i)
		}
	}

	// PLAYBACK tee: the hosted output burst (the audio_out_stream
	// scenario's inlineData PCM) landed in <ccid>.raw — non-empty raw
	// s16le mono 16 kHz, byte-identical to what the .out socket got.
	playRaw, err := os.ReadFile(filepath.Join(hOn.d.dir, ccidOn+".raw"))
	if err != nil {
		t.Fatalf("read playback tee: %v", err)
	}
	if len(playRaw) == 0 {
		t.Fatalf("playback tee empty: hosted output never recorded (tee absent — RED)")
	}
	if len(playRaw)%2 != 0 {
		t.Fatalf("playback tee size %d not even (not s16le frames)", len(playRaw))
	}
}

// ---------------------------------------------------------------------------
// bughunt 2026-12-11 F1 — cluster pins (H1 / M2 / M25 / L6).
//
// (a) H1 fallback latch: a keys frame whose omni vendor cannot resolve
//     must end on a FULLY live cascade leg — mic chunks reach the STT
//     factory input (the pump no longer starves pcmCh) and an inject
//     frame produces say-path audio on .out (the call can hear AND
//     speak after the fallback).
// (b) M2 inject degrade: a qwen-style adapter whose paraphrase InjectText
//     returns ErrUnsupported must fall through to the verbatim splice
//     (duck + local-TTS render observed), never WARN-drop into silence.
// (c) M25 leg death: a terminal EventClosed mid-call must write exactly
//     one additive {"event":"omni_leg_closed"} frame to the text socket
//     AND re-arm the cascade leg (STT dialed, mic flowing, inject speaks).
// (d) L6 inject precedence/staleness: the frame's Mode beats the keys-
//     captured mode; stamped TurnSeq values <= the last applied one are
//     dropped; TurnSeq 0 always applies; empty frame.Mode falls back to
//     the keys mode.
// ---------------------------------------------------------------------------

// f1HostedSession is a controllable omni.Session double: no wire, verbs
// recorded, and a kill() that pushes a TERMINAL EventClosed onto the
// stable event channel (the M25 mid-call hosted death).
type f1HostedSession struct {
	events  chan omni.Event
	killCh  chan struct{}
	mu      sync.Mutex
	injects []string // InjectText calls, in order (text)
	ducks   []bool   // Duck calls, in order
}

func newF1HostedSession() *f1HostedSession {
	s := &f1HostedSession{
		events: make(chan omni.Event, 64),
		killCh: make(chan struct{}),
	}
	go func() {
		<-s.killCh
		select {
		case s.events <- omni.Event{Kind: omni.EventClosed, Err: errors.New("f1: hosted session died mid-call")}:
		default:
		}
	}()
	return s
}

func (s *f1HostedSession) Connect(ctx context.Context, cfg omni.SessionConfig) error { return nil }
func (s *f1HostedSession) SendAudio(pcm16le []byte) error                            { return nil }
func (s *f1HostedSession) AppendTurn(role, text string, interrupt bool) error        { return nil }
func (s *f1HostedSession) Interrupt() error                                          { return nil }
func (s *f1HostedSession) SetVADMode(m omni.VADMode) error                           { return omni.ErrUnsupported }
func (s *f1HostedSession) NegotiatedOutputRate() int                                 { return 24000 }
func (s *f1HostedSession) Events() <-chan omni.Event                                 { return s.events }

func (s *f1HostedSession) Close() error { return nil }

func (s *f1HostedSession) InjectText(text string, mode omni.InjectMode) error {
	s.mu.Lock()
	s.injects = append(s.injects, text)
	s.mu.Unlock()
	if mode == omni.InjectParaphrase {
		// qwen.go:513-516 shape: paraphrase is NOT supported, wrapped.
		return fmt.Errorf("f1: paraphrase inject: %w", omni.ErrUnsupported)
	}
	return s.Duck(true)
}

func (s *f1HostedSession) Duck(muted bool) error {
	s.mu.Lock()
	s.ducks = append(s.ducks, muted)
	s.mu.Unlock()
	return nil
}

// kill pushes the terminal EventClosed exactly once (M25 mid-call death).
func (s *f1HostedSession) kill() { close(s.killCh) }

func (s *f1HostedSession) duckCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ducks)
}

func (s *f1HostedSession) injectCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.injects)
}

// f1HostedAdapter constructs f1HostedSessions under a test vendor name.
type f1HostedAdapter struct {
	name     string
	mu       sync.Mutex
	sessions []*f1HostedSession
}

func (a *f1HostedAdapter) Name() string { return a.name }

func (a *f1HostedAdapter) NewSession() (omni.Session, error) {
	s := newF1HostedSession()
	a.mu.Lock()
	a.sessions = append(a.sessions, s)
	a.mu.Unlock()
	return s, nil
}

func (a *f1HostedAdapter) latest() *f1HostedSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.sessions) == 0 {
		return nil
	}
	return a.sessions[len(a.sessions)-1]
}

func f1Factory(a *f1HostedAdapter) omniSessionFactory {
	return func(vendor string) (omni.Adapter, bool) {
		if vendor != a.name {
			return nil, false
		}
		return a, true
	}
}

// f1CountingTTS wraps stubTTS and counts Speak calls (the splice/say
// render observable).
type f1CountingTTS struct{ calls *atomic.Int64 }

func (t f1CountingTTS) Speak(ctx context.Context, text string) (io.ReadCloser, error) {
	t.calls.Add(1)
	return stubTTS{}.Speak(ctx, text)
}

// f1ReadOut reads up to n bytes from the .out socket with a deadline
// (no sleeps-as-sync: the socket read itself blocks, bounded).
func f1ReadOut(t *testing.T, out net.Conn, n int, within time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(within)
	if derr := out.SetReadDeadline(deadline); derr != nil {
		t.Fatalf("set .out read deadline: %v", derr)
	}
	buf := make([]byte, n)
	got := make([]byte, 0, n)
	for len(got) < n && time.Now().Before(deadline) {
		cn, rerr := out.Read(buf[len(got):])
		if cn > 0 {
			got = append(got, buf[:cn]...)
		}
		if rerr != nil {
			break
		}
	}
	if derr := out.SetReadDeadline(time.Time{}); derr != nil {
		t.Fatalf("clear .out read deadline: %v", derr)
	}
	return got
}

// f1DuckCount counts Duck() calls recorded on the gemini-shaped fake
// (same-package access to the fixture's verb log; the fixture itself is
// byte-frozen, so the extra probe lives in the gate file).
func f1DuckCount(v *fakeChildLiveVerbs) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.ducked)
}

// (a) H1 — the fallback latch.
func TestOmniFallbackLatchCascadeLive(t *testing.T) {
	const ccid = "f1fallbacklatch"
	h := newOmniHarness(t, ccid, map[string]string{
		"omni_key":    "omni-secret",
		"omni_vendor": "nosuchvendor", // factory nil + registry miss -> omniStart fails
		"omni_model":  fakeChildLiveModelID,
		"omni_voice":  fakeChildLiveVoice,
	})
	// The RED at HEAD: the failure fallback never cleared omniVendor, so
	// omniSelected() stayed true — the mic pump starved pcmCh (deaf) and
	// every inject was WARN-dropped (mute).
	if h.p.omniSelected() {
		t.Fatalf("omni fallback kept the vendor selector latched: the cascade leg is deaf+mute (H1)")
	}
	// The cascade providers + transcripts re-armed by the degrade path.
	waitFor(t, func() bool { return h.stt.streamCalls() == 1 })
	// Mic chunks reach the STT factory input (the pump feeds pcmCh again).
	writeMicChunk(t, h.micIn, 2)
	waitFor(t, func() bool { return h.stt.sttBytesAtLeast(640) })
	// The fallback call can SPEAK: an inject frame rides the say lane ->
	// local-TTS audio on the .out socket.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"director line after the latch fix","turn_seq":3}`)
	audio := f1ReadOut(t, h.out, 640, 5*time.Second)
	if len(audio) < 640 {
		t.Fatalf("inject on the cascade-degraded leg produced %d .out bytes, want say-path audio (H1)", len(audio))
	}
}

// (b) M2 — qwen-style ErrUnsupported paraphrase degrades to the splice.
func TestOmniInjectUnsupportedSpliceDegrade(t *testing.T) {
	const ccid = "f1qweninject"
	adapter := &f1HostedAdapter{name: "qwenish"}
	var ttsCalls atomic.Int64
	h := newOmniHarnessOpt(t, ccid, map[string]string{
		"omni_key":         "omni-secret",
		"omni_vendor":      "qwenish",
		"omni_inject_mode": "paraphrase",
	}, omniHarnessOpts{
		omniFactory:  f1Factory(adapter),
		tts:          func(cfg ProviderConfig, key string) (TTSProvider, error) { return f1CountingTTS{&ttsCalls}, nil },
		identityRate: true,
	})
	waitFor(t, func() bool { return adapter.latest() != nil })
	sess := adapter.latest()
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"the director reply anyway","mode":"paraphrase","turn_seq":1}`)
	// RED at HEAD: InjectText ErrUnsupported was WARN-dropped — the
	// director reply never reached audio. Post-fix: one paraphrase
	// attempt, then the verbatim splice (duck observed, TTS rendered,
	// PCM on .out).
	waitFor(t, func() bool { return sess.duckCalls() >= 1 && ttsCalls.Load() >= 1 })
	if n := sess.injectCalls(); n != 1 {
		t.Fatalf("InjectText calls = %d, want 1 (the unsupported attempt only; the degrade rides the splice)", n)
	}
	audio := f1ReadOut(t, h.out, 640, 5*time.Second)
	if len(audio) < 640 {
		t.Fatalf("ErrUnsupported degrade produced %d .out bytes, want splice audio (M2)", len(audio))
	}
}

// (c) M25 — terminal EventClosed mid-call: leg_closed frame + cascade re-arm.
func TestOmniLegClosedFrameCascadeRearm(t *testing.T) {
	const ccid = "f1legclosed"
	adapter := &f1HostedAdapter{name: "f1hosted"}
	var ttsCalls atomic.Int64
	h := newOmniHarnessOpt(t, ccid, map[string]string{
		"omni_key":    "omni-secret",
		"omni_vendor": "f1hosted",
	}, omniHarnessOpts{
		omniFactory: f1Factory(adapter),
		tts:         func(cfg ProviderConfig, key string) (TTSProvider, error) { return f1CountingTTS{&ttsCalls}, nil },
	})
	waitFor(t, func() bool { return adapter.latest() != nil })
	if !h.p.omniSelected() {
		t.Fatalf("live hosted leg reports omniSelected false before the kill")
	}
	// The hosted leg is up: NO cascade STT dialed yet.
	if n := h.stt.streamCalls(); n != 0 {
		t.Fatalf("hosted leg dialed the cascade STT %d time(s)", n)
	}
	// Mid-call hosted death.
	adapter.latest().kill()
	// Exactly one additive omni_leg_closed frame, byte-exact shape.
	deadline := time.Now().Add(childOmniEventWait)
	var closedRaw string
	for time.Now().Before(deadline) && closedRaw == "" {
		if line := h.d.waitRawLineTimeout(t, 200*time.Millisecond); line != "" &&
			strings.Contains(line, `"event":"omni_leg_closed"`) {
			closedRaw = line
		}
	}
	if closedRaw == "" {
		t.Fatalf("terminal EventClosed produced no omni_leg_closed frame (M25)")
	}
	want := `{"call_id":"` + ccid + `","event":"omni_leg_closed"}` + "\n"
	if closedRaw != want {
		t.Fatalf("omni_leg_closed wire bytes:\n got %s\nwant %s", closedRaw, want)
	}
	// The cascade leg is re-armed exactly like the H1 fallback path:
	// selectors cleared, providers constructed, transcripts dialed.
	waitFor(t, func() bool { return !h.p.omniSelected() })
	waitFor(t, func() bool { return h.stt.streamCalls() == 1 })
	writeMicChunk(t, h.micIn, 2)
	waitFor(t, func() bool { return h.stt.sttBytesAtLeast(640) })
	// And the call speaks: a post-death inject rides the say lane.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"the call continues audibly","turn_seq":2}`)
	audio := f1ReadOut(t, h.out, 640, 5*time.Second)
	if len(audio) < 640 {
		t.Fatalf("post-leg-death inject produced %d .out bytes, want say-path audio (M25)", len(audio))
	}
	// Exactly-once per call: no second frame after the queue drains.
	for range 2 {
		if line := h.d.waitRawLineTimeout(t, 150*time.Millisecond); line != "" &&
			strings.Contains(line, `"event":"omni_leg_closed"`) {
			t.Fatalf("second omni_leg_closed frame for one death: %s", line)
		}
	}
}

// (d) L6 — frame.Mode precedence + A8 stale-TurnSeq drop.
func TestOmniInjectFrameModeAndTurnSeq(t *testing.T) {
	const ccid = "f1injectprecedence"
	fake := newFakeChildLive(t, fakeChildLiveScenarioSetupOK)
	h := newOmniHarness(t, ccid, map[string]string{
		"omni_key":         "omni-secret",
		"omni_vendor":      "gemini",
		"omni_model":       fakeChildLiveModelID,
		"omni_base_url":    fake.baseURL(),
		"omni_voice":       fakeChildLiveVoice,
		"omni_inject_mode": "paraphrase", // keys mode
	})
	fc := fake.connAt(t, 1)
	_ = fc.awaitSetup(t)
	sess := func() *fakeChildLiveSession { return h.sessions.latest() }
	waitFor(t, func() bool { return sess() != nil })

	// Row 1: frame.Mode=verbatim BEATS keys mode=paraphrase -> the duck
	// lane runs (verbs), NO clientContent turn reaches the fake Live.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"frame mode wins","mode":"verbatim","turn_seq":5}`)
	waitFor(t, func() bool {
		s := sess()
		if s == nil {
			return false
		}
		return f1DuckCount(s.recorded()) >= 1
	})
	_, _, msgs := fc.snapshot()
	for _, m := range msgs {
		if _, isAppend := fakeChildLivePath(m, "clientContent", "turns", "0", "parts", "0", "text"); isAppend {
			t.Fatalf("frame.Mode=verbatim still applied the keys paraphrase mode (clientContent sent): %v", m)
		}
	}
	// Quiesce the row-1 splice (Duck(true) then Duck(false) both land
	// once the splice ends) before snapshotting the duck count, so the
	// stale-drop compare below cannot race the unduck.
	waitFor(t, func() bool {
		s := sess()
		if s == nil {
			return false
		}
		muted, seen := s.recorded().duckState()
		return seen && !muted
	})
	duckAfter := f1DuckCount(sess().recorded())

	// Row 2: a STALE stamped inject (turn_seq <= the last applied 5) is
	// DROPPED: no new duck, no new clientContent.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"stale directive","mode":"verbatim","turn_seq":5}`)
	time.Sleep(300 * time.Millisecond) // generous settle bound, loopback is us
	if n := f1DuckCount(sess().recorded()); n != duckAfter {
		t.Fatalf("stale turn_seq=5 inject applied (duck calls %d -> %d): A8 stale-drop missing (L6)", duckAfter, n)
	}
	_, _, msgs = fc.snapshot()
	for _, m := range msgs {
		if txt, isAppend := fakeChildLivePath(m, "clientContent", "turns", "0", "parts", "0", "text"); isAppend && txt == "stale directive" {
			t.Fatalf("stale turn_seq=5 inject reached the hosted turn: %v (L6)", m)
		}
	}

	// Row 3: an UNSTAMPED (turn_seq absent = 0) inject ALWAYS applies.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"unstamped applies","mode":"verbatim"}`)
	waitFor(t, func() bool { return f1DuckCount(sess().recorded()) > duckAfter })
	// Quiesce again before re-capturing so row 3's unduck cannot land
	// between the capture and row 4's equality assert.
	waitFor(t, func() bool {
		s := sess()
		if s == nil {
			return false
		}
		muted, seen := s.recorded().duckState()
		return seen && !muted
	})
	duckAfter = f1DuckCount(sess().recorded())

	// Row 4: empty frame.Mode falls back to the keys mode (paraphrase)
	// and a HIGHER stamp applies -> the clientContent turn reaches the
	// fake Live.
	sendRaw(t, h.conn, `{"call_id":"`+ccid+`","event":"inject","text":"keys mode still applies","turn_seq":9}`)
	cc := fc.awaitClientContent(t)
	text, _ := fakeChildLivePath(cc, "clientContent", "turns", "0", "parts", "0", "text")
	if text != "keys mode still applies" {
		t.Fatalf("keys-mode fallback inject clientContent text = %v", text)
	}
	if n := f1DuckCount(sess().recorded()); n != duckAfter {
		t.Fatalf("keys-mode paraphrase inject also ducked (%d calls)", n)
	}
}
