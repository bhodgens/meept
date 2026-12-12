package voicechild

// Child-side fake Gemini Live (BidiGenerateContent) WS fixture for the
// 03/00T gate tests (branch 03, plan docs/plans/20261128-voice-omni-leg).
//
// PROVENANCE + PARITY RULE (orchestrator addendum 2026-11-29, binding):
// COPIED from internal/voicechild/providers/fakelive_test.go (branch 02's
// fixture). The providers fixture is a _test.go file in a package
// voicechild cannot import (providers -> voicechild cycle), so the gate
// re-hosts the scenario tables here. Copying is allowed; DIVERGENCE IS
// NOT: the scenario names, the server line builders, and the frozen
// client-message vocabulary below are byte-identical to branch 02's
// (TestOmniFakeLiveParity re-pins the copied builders against the same
// inline literals branch 02's TestFakeLiveSelf used). One gate-added
// scenario composition (vad_turn_double) reuses ONLY the frozen builders
// — no new wire shapes.
//
// This file also hosts fakeChildLiveAdapter/fakeChildLiveSession: a
// minimal omni.Adapter speaking the SAME frozen wire (setup /
// realtimeInput / clientContent, mapping copied from the committed
// gemini adapter's dispatch), registered into the omni registry under
// "gemini" FOR THIS TEST BINARY ONLY (providers is not linked here, so
// the name is free; Register's duplicate panic cannot fire). It records
// the C-O1 verbs (InjectText/Duck/Interrupt) so the gate can observe the
// inject handler's mode mapping (T6) without a seam into production
// code. Wire-level adapter parity itself is branch 02's gate
// (gemini_gate_test.go); this copy exists so the CHILD-LEG gate can run
// while the real adapter stays in its own package.
//
// Naming: helpers fakeChildLive* / childOmni* only (addendum 3). No
// production symbols beyond omni + voiceframe are referenced, so this
// file compiles while every branch-03 production symbol is still RED.
//
// Sync discipline: no sleeps-as-sync — waits are channel receives or
// deadline-bounded polls (childOmniWaitEvent).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// Frozen wire constants — values verbatim from docs/research/gemini-live-wire.md
// (copied from providers/fakelive_test.go).
const (
	// §1 endpoint row: "WSS /ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	fakeChildLiveBidiPath = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	// §3/§Pins: input MIME "audio/pcm;rate=16000"
	fakeChildLiveInMIME = "audio/pcm;rate=16000"
	// §4/§Pins: output MIME "audio/pcm;rate=24000"
	fakeChildLiveOutMIME = "audio/pcm;rate=24000"
	// §Pins: omni_model "gemini-3.8-live"; setup resource name "models/gemini-3.8-live"
	fakeChildLiveModelID   = "gemini-3.8-live"
	fakeChildLiveModelName = "models/gemini-3.8-live"
	// §Pins: default voice "Puck"
	fakeChildLiveVoice = "Puck"
	// §7: the scripted assistant transcript text — asserted verbatim by
	// the T5 said-frame pin (identical to branch 02's fixture constant).
	fakeChildLiveAssistantText = "hello from the assistant"

	// childOmniEventWait is the gate's failure deadline for one wire or
	// frame event. Loopback unix socket + 127.0.0.1 WS: events arrive in
	// microseconds when the wiring exists, so this bounds FAILURE, never
	// load (the 30 s testPollDeadline rationale covers the paced-audio
	// paths, which these tests do not race).
	childOmniEventWait = 10 * time.Second
)

// Scenario names (copied verbatim from branch 02's table; vad_turn_double
// is a gate-added composition of the SAME frozen builders so T3 can pin
// two hosted finals inside one confirm window — "fake vad_turn 2 finals
// in window" per the 00T T3 row).
const (
	fakeChildLiveScenarioSetupOK      = "setup_ok"
	fakeChildLiveScenarioAudioOut     = "audio_out_stream"
	fakeChildLiveScenarioVADTurn      = "vad_turn"
	fakeChildLiveScenarioVADTurn2     = "vad_turn_double"
	fakeChildLiveScenarioInterruptFlu = "interrupt_flush"
)

// ---------------------------------------------------------------------------
// Server message line builders — every key copied verbatim from
// providers/fakelive_test.go (frozen research-doc quotes). Nothing else
// may appear.
// ---------------------------------------------------------------------------

// §2: "setupComplete | BidiGenerateContentSetupComplete".
func fakeChildLiveSetupCompleteLine() string { return `{"setupComplete":{}}` }

// §4 wire example: serverContent.modelTurn.parts[].inlineData.
func fakeChildLiveModelTurnLine(pcm []byte) string {
	b64 := base64.StdEncoding.EncodeToString(pcm)
	return fmt.Sprintf(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":%q,"data":%q}}]}}}`, fakeChildLiveOutMIME, b64)
}

// §5 VAD signal surface: "voiceActivity" with "type": "ACTIVITY_START".
func fakeChildLiveVoiceActivityLine() string {
	return `{"voiceActivity":{"type":"ACTIVITY_START"}}`
}

// §7: "interimInputTranscription | BidiGenerateContentTranscription".
func fakeChildLiveInterimLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"interimInputTranscription":{"text":%q}}}`, text)
}

// §5 C-O1 mapping: EventTurnFinal = inputTranscription (final) with
// serverContent.turnComplete closing the USER turn.
func fakeChildLiveUserTurnFinalLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"inputTranscription":{"text":%q},"turnComplete":true}}`, text)
}

// §7/§pins: assistant-side transcript carrier "serverContent.outputTranscription".
func fakeChildLiveOutputTranscriptionLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"outputTranscription":{"text":%q}}}`, text)
}

// §6: "interrupted | bool ... indicates that a client message has
// interrupted current model generation".
func fakeChildLiveInterruptedLine() string {
	return `{"serverContent":{"interrupted":true}}`
}

// §4: model-side turnComplete rides serverContent.
func fakeChildLiveModelTurnCompleteLine() string {
	return `{"serverContent":{"turnComplete":true}}`
}

// fakeChildLiveTone is deterministic non-zero PCM (never math/rand) —
// identical byte pattern to branch 02's fakeLiveTone.
func fakeChildLiveTone(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// ---------------------------------------------------------------------------
// Frozen client-message vocabulary (copied verbatim from branch 02's
// parity gate). Every key the child leg's session may send must appear
// here; anything else is a parity violation.
// ---------------------------------------------------------------------------

type fakeChildLiveVocab struct {
	leaf bool
	obj  map[string]fakeChildLiveVocab
	arr  *fakeChildLiveVocab
}

func fakeChildLiveLeafV() fakeChildLiveVocab { return fakeChildLiveVocab{leaf: true} }

func fakeChildLiveObjV(keys map[string]fakeChildLiveVocab) fakeChildLiveVocab {
	return fakeChildLiveVocab{obj: keys}
}

func fakeChildLiveArrV(elem fakeChildLiveVocab) fakeChildLiveVocab {
	return fakeChildLiveVocab{arr: &elem}
}

var fakeChildLivePartVocab = fakeChildLiveObjV(map[string]fakeChildLiveVocab{
	"text": fakeChildLiveLeafV(),
	"inlineData": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"mimeType": fakeChildLiveLeafV(),
		"data":     fakeChildLiveLeafV(),
	}),
})

var fakeChildLiveSetupVocab = fakeChildLiveObjV(map[string]fakeChildLiveVocab{
	"model":              fakeChildLiveLeafV(),
	"responseModalities": fakeChildLiveArrV(fakeChildLiveLeafV()),
	"generationConfig":   fakeChildLiveLeafV(),
	"systemInstruction": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"parts": fakeChildLiveArrV(fakeChildLivePartVocab),
		"role":  fakeChildLiveLeafV(),
	}),
	"speechConfig": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"voiceConfig": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
			"prebuiltVoiceConfig": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
				"voiceName": fakeChildLiveLeafV(),
			}),
		}),
	}),
	"tools": fakeChildLiveArrV(fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"functionDeclarations":  fakeChildLiveLeafV(),
		"function_declarations": fakeChildLiveLeafV(),
	})),
	"realtimeInputConfig": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"automaticActivityDetection": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
			"disabled":                 fakeChildLiveLeafV(),
			"startOfSpeechSensitivity": fakeChildLiveLeafV(),
			"prefixPaddingMs":          fakeChildLiveLeafV(),
			"endOfSpeechSensitivity":   fakeChildLiveLeafV(),
			"silenceDurationMs":        fakeChildLiveLeafV(),
		}),
		"activityHandling":                  fakeChildLiveLeafV(),
		"turnCoverage":                      fakeChildLiveLeafV(),
		"interimTranscriptTimestampEnabled": fakeChildLiveLeafV(),
	}),
	"sessionResumption": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"handle": fakeChildLiveLeafV(),
	}),
	"contextWindowCompression": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"triggerTokens": fakeChildLiveLeafV(),
		"slidingWindow": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
			"targetTokens": fakeChildLiveLeafV(),
		}),
	}),
	"inputAudioTranscription":  fakeChildLiveLeafV(),
	"outputAudioTranscription": fakeChildLiveLeafV(),
})

var fakeChildLiveRealtimeInputVocab = fakeChildLiveObjV(map[string]fakeChildLiveVocab{
	"audio": fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"data":     fakeChildLiveLeafV(),
		"mimeType": fakeChildLiveLeafV(),
	}),
	"activityStart":  fakeChildLiveLeafV(),
	"activityEnd":    fakeChildLiveLeafV(),
	"audioStreamEnd": fakeChildLiveLeafV(),
})

var fakeChildLiveClientContentVocab = fakeChildLiveObjV(map[string]fakeChildLiveVocab{
	"turns": fakeChildLiveArrV(fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"role":  fakeChildLiveLeafV(),
		"parts": fakeChildLiveArrV(fakeChildLivePartVocab),
	})),
	"turnComplete": fakeChildLiveLeafV(),
})

var fakeChildLiveToolResponseVocab = fakeChildLiveObjV(map[string]fakeChildLiveVocab{
	"functionResponses": fakeChildLiveArrV(fakeChildLiveObjV(map[string]fakeChildLiveVocab{
		"id":       fakeChildLiveLeafV(),
		"name":     fakeChildLiveLeafV(),
		"response": fakeChildLiveLeafV(),
	})),
})

// §2: the four legal top-level client envelope keys.
var fakeChildLiveEnvelopeVocab = map[string]fakeChildLiveVocab{
	"setup":         fakeChildLiveSetupVocab,
	"clientContent": fakeChildLiveClientContentVocab,
	"realtimeInput": fakeChildLiveRealtimeInputVocab,
	"toolResponse":  fakeChildLiveToolResponseVocab,
}

func fakeChildLiveCheckVocab(t *testing.T, where string, v any, want fakeChildLiveVocab) {
	t.Helper()
	switch {
	case want.leaf:
		return
	case want.arr != nil:
		arr, ok := v.([]any)
		if !ok {
			t.Errorf("%s: want a JSON array, got %T", where, v)
			return
		}
		for i, el := range arr {
			fakeChildLiveCheckVocab(t, fmt.Sprintf("%s[%d]", where, i), el, *want.arr)
		}
	case want.obj != nil:
		m, ok := v.(map[string]any)
		if !ok {
			t.Errorf("%s: want a JSON object, got %T", where, v)
			return
		}
		for k, kv := range m {
			sub, known := want.obj[k]
			if !known {
				t.Errorf("%s: key %q is NOT in the frozen gemini-live-wire vocabulary (parity rule violation)", where, k)
				continue
			}
			fakeChildLiveCheckVocab(t, where+"."+k, kv, sub)
		}
	}
}

// fakeChildLiveValidateClientMessage enforces the four-key envelope plus
// the frozen subtree vocabulary (copied from branch 02).
func fakeChildLiveValidateClientMessage(t *testing.T, where string, m map[string]any) {
	t.Helper()
	if len(m) != 1 {
		t.Errorf("%s: top-level keys %v; the frozen client envelope carries EXACTLY ONE of setup/clientContent/realtimeInput/toolResponse", where, fakeChildLiveKeysOf(m))
		return
	}
	for k, v := range m {
		vocab, ok := fakeChildLiveEnvelopeVocab[k]
		if !ok {
			t.Errorf("%s: top-level key %q is not one of the frozen four client envelope keys", where, k)
			continue
		}
		fakeChildLiveCheckVocab(t, where+"."+k, v, vocab)
	}
}

func fakeChildLiveKeysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// fakeChildLivePath navigates a decoded JSON map ("a.b.c", numeric hops
// index arrays) — copied including branch 02's array-hop repair.
func fakeChildLivePath(m map[string]any, path ...string) (any, bool) {
	var cur any = m
	for _, p := range path {
		if idx, err := strconv.Atoi(p); err == nil {
			arr, ok := cur.([]any)
			if !ok || idx < 0 || idx >= len(arr) {
				return nil, false
			}
			cur = arr[idx]
			continue
		}
		cm, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = cm[p]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// ---------------------------------------------------------------------------
// fakeChildLiveConn: one accepted server-side connection.
// ---------------------------------------------------------------------------

type fakeChildLiveConn struct {
	srv   *fakeChildLiveServer
	conn  *websocket.Conn
	path  string
	query url.Values
	index int // 1-based connection ordinal within the server

	writeMu sync.Mutex

	mu   sync.Mutex
	msgs []map[string]any // decoded client messages, in arrival order
	raws []string

	setupCh   chan map[string]any
	audioCh   chan map[string]any
	contentCh chan map[string]any

	audioSeq int // reader-goroutine-only: 1-based realtimeInput audio count
}

func (c *fakeChildLiveConn) sendLine(line string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), childOmniEventWait)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, []byte(line))
}

func (c *fakeChildLiveConn) record(m map[string]any, raw string) {
	c.mu.Lock()
	c.msgs = append(c.msgs, m)
	c.raws = append(c.raws, raw)
	c.mu.Unlock()
}

func (c *fakeChildLiveConn) push(ch chan map[string]any, m map[string]any) {
	select {
	case ch <- m:
	default: // buffer full: drop; tests await promptly (buffer 256)
	}
}

func (c *fakeChildLiveConn) snapshot() (path string, query url.Values, msgs []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.path, c.query, append([]map[string]any(nil), c.msgs...)
}

// awaitSetup/awaitAudio/awaitClientContent block on the per-type
// notification channels (no sleeps).
func (c *fakeChildLiveConn) awaitSetup(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.setupCh:
		return m
	case <-time.After(childOmniEventWait):
		t.Fatalf("fake child-live conn %d: no setup message within %s", c.index, childOmniEventWait)
		return nil
	}
}

func (c *fakeChildLiveConn) awaitAudio(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.audioCh:
		return m
	case <-time.After(childOmniEventWait):
		t.Fatalf("fake child-live conn %d: no realtimeInput audio within %s", c.index, childOmniEventWait)
		return nil
	}
}

func (c *fakeChildLiveConn) awaitClientContent(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.contentCh:
		return m
	case <-time.After(childOmniEventWait):
		t.Fatalf("fake child-live conn %d: no clientContent within %s", c.index, childOmniEventWait)
		return nil
	}
}

// validateAll runs the frozen-vocabulary validator over every client
// message this connection recorded.
func (c *fakeChildLiveConn) validateAll(t *testing.T) {
	t.Helper()
	_, _, msgs := c.snapshot()
	for i, m := range msgs {
		fakeChildLiveValidateClientMessage(t, fmt.Sprintf("conn%d.msg%d", c.index, i), m)
	}
}

// ---------------------------------------------------------------------------
// fakeChildLiveServer: httptest WS endpoint speaking the frozen wire
// contract with branch 02's scenario tables (copied verbatim).
// ---------------------------------------------------------------------------

type fakeChildLiveBehavior struct {
	// onAudio runs per client realtimeInput audio frame (seq is 1-based).
	onAudio func(fc *fakeChildLiveConn, seq int)
}

type fakeChildLiveServer struct {
	t        *testing.T
	srv      *httptest.Server
	scenario string

	mu    sync.Mutex
	conns []*fakeChildLiveConn

	acceptCh chan struct{}
}

// newFakeChildLive starts the fake server running the named scenario.
func newFakeChildLive(t *testing.T, scenario string) *fakeChildLiveServer {
	t.Helper()
	f := &fakeChildLiveServer{
		t:        t,
		scenario: scenario,
		acceptCh: make(chan struct{}, 64),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// baseURL is the ws:// dial base (the gate composes the frozen path onto
// it, mirroring the C-O2 omni_base_url full-URL semantics).
func (f *fakeChildLiveServer) baseURL() string {
	return strings.Replace(f.srv.URL, "http", "ws", 1)
}

func (f *fakeChildLiveServer) handle(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	fc := &fakeChildLiveConn{
		srv:       f,
		conn:      conn,
		path:      r.URL.Path,
		query:     r.URL.Query(),
		setupCh:   make(chan map[string]any, 256),
		audioCh:   make(chan map[string]any, 256),
		contentCh: make(chan map[string]any, 256),
	}
	f.mu.Lock()
	f.conns = append(f.conns, fc)
	fc.index = len(f.conns)
	f.mu.Unlock()
	f.notify(f.acceptCh)
	f.serveConn(fc)
}

func (f *fakeChildLiveServer) notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (f *fakeChildLiveServer) serveConn(fc *fakeChildLiveConn) {
	defer func() {
		_ = fc.conn.Close(websocket.StatusNormalClosure, "fake child-live done")
	}()
	behavior := fakeChildLiveScenarioBehavior(f.scenario)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), childOmniEventWait*2)
		mt, data, err := fc.conn.Read(ctx)
		cancel()
		if err != nil {
			return
		}
		if mt != websocket.MessageText {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			continue // non-JSON frames are skipped, not fatal
		}
		fc.record(m, string(data))
		switch {
		case fakeChildLiveHasKey(m, "setup"):
			fc.push(fc.setupCh, m)
			_ = fc.sendLine(fakeChildLiveSetupCompleteLine())
		case fakeChildLiveHasKey(m, "realtimeInput"):
			fc.push(fc.audioCh, m)
			fc.audioSeq++
			if behavior.onAudio != nil {
				behavior.onAudio(fc, fc.audioSeq)
			}
		case fakeChildLiveHasKey(m, "clientContent"):
			fc.push(fc.contentCh, m)
		}
	}
}

func fakeChildLiveHasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

// connAt returns the 1-indexed accepted connection, waiting for it to
// exist (deadline-bounded poll, no blind sleep loop).
func (f *fakeChildLiveServer) connAt(t *testing.T, i int) *fakeChildLiveConn {
	t.Helper()
	deadline := time.Now().Add(childOmniEventWait)
	for {
		f.mu.Lock()
		n := len(f.conns)
		var fc *fakeChildLiveConn
		if n >= i {
			fc = f.conns[i-1]
		}
		f.mu.Unlock()
		if fc != nil {
			return fc
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake child-live: only %d connections accepted, wanted connection #%d", n, i)
			return nil
		}
		select {
		case <-f.acceptCh:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// fakeChildLiveScenarioBehavior maps a scenario name to its script —
// copied line-for-line from branch 02's fakeLiveScenarioBehavior for the
// scenarios the child-leg gate drives (vad_turn_double is a gate-added
// composition reusing ONLY the frozen builders).
func fakeChildLiveScenarioBehavior(scenario string) fakeChildLiveBehavior {
	switch scenario {
	case fakeChildLiveScenarioSetupOK:
		return fakeChildLiveBehavior{}

	case fakeChildLiveScenarioAudioOut:
		return fakeChildLiveBehavior{onAudio: func(fc *fakeChildLiveConn, seq int) {
			// Copied from branch 02 (audio_out_stream): seq 1 keeps the
			// full scripted turn (3 chunks + outputTranscription +
			// turnComplete); every LATER audio frame answers with ONE
			// fresh chunk (the T6 duck test's post-inject leg).
			if seq == 1 {
				_ = fc.sendLine(fakeChildLiveModelTurnLine(fakeChildLiveTone(960)))
				_ = fc.sendLine(fakeChildLiveModelTurnLine(fakeChildLiveTone(960)))
				_ = fc.sendLine(fakeChildLiveModelTurnLine(fakeChildLiveTone(960)))
				_ = fc.sendLine(fakeChildLiveOutputTranscriptionLine(fakeChildLiveAssistantText))
				_ = fc.sendLine(fakeChildLiveModelTurnCompleteLine())
				return
			}
			_ = fc.sendLine(fakeChildLiveModelTurnLine(fakeChildLiveTone(960)))
		}}

	case fakeChildLiveScenarioVADTurn:
		return fakeChildLiveBehavior{onAudio: func(fc *fakeChildLiveConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeChildLiveVoiceActivityLine())
			_ = fc.sendLine(fakeChildLiveInterimLine("hello"))
			_ = fc.sendLine(fakeChildLiveUserTurnFinalLine("hello world"))
		}}

	// Gate-added composition (00T T3: "fake vad_turn 2 finals in
	// window"): TWO hosted finals back-to-back — the Q-V5 fragmentation
	// case the child's turn_confirm aggregation must coalesce. Lines are
	// the frozen builders, unmodified.
	case fakeChildLiveScenarioVADTurn2:
		return fakeChildLiveBehavior{onAudio: func(fc *fakeChildLiveConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeChildLiveVoiceActivityLine())
			_ = fc.sendLine(fakeChildLiveInterimLine("hello"))
			_ = fc.sendLine(fakeChildLiveUserTurnFinalLine("hello world"))
			_ = fc.sendLine(fakeChildLiveUserTurnFinalLine("and more"))
		}}

	case fakeChildLiveScenarioInterruptFlu:
		return fakeChildLiveBehavior{onAudio: func(fc *fakeChildLiveConn, seq int) {
			// Copied from branch 02 (interrupt_flush): audio chunks, then
			// interrupted > turnComplete ordering (§6), then a fresh chunk.
			switch seq {
			case 1, 2:
				_ = fc.sendLine(fakeChildLiveModelTurnLine(fakeChildLiveTone(480)))
			case 3:
				_ = fc.sendLine(fakeChildLiveInterruptedLine())
				_ = fc.sendLine(fakeChildLiveModelTurnCompleteLine())
			case 4:
				_ = fc.sendLine(fakeChildLiveModelTurnLine(fakeChildLiveTone(480)))
			}
		}}
	}
	return fakeChildLiveBehavior{}
}

// ---------------------------------------------------------------------------
// fakeChildLiveAdapter / fakeChildLiveSession: the test-binary omni
// adapter under registry name "gemini". Speaks the frozen wire (setup /
// realtimeInput / clientContent shapes copied from the committed gemini
// adapter) and records the C-O1 verbs the inject gate (T6) observes.
// ---------------------------------------------------------------------------

// childOmniRegisterAdapter registers the gate's adapter under "gemini"
// exactly once per test binary (Register panics on duplicates).
var childOmniAdapterOnce sync.Once

func childOmniRegisterAdapter() {
	childOmniAdapterOnce.Do(func() {
		omni.Register(&fakeChildLiveAdapter{})
	})
}

type fakeChildLiveAdapter struct{}

func (a *fakeChildLiveAdapter) Name() string { return "gemini" }

func (a *fakeChildLiveAdapter) NewSession() (omni.Session, error) {
	s := newFakeChildLiveSession()
	// Orchestrator fixture repair (2026-11-29, leaf 03/03 review): the
	// session log the verbatim inject arm reads via latest() was never
	// fed — the original gate draft's log.add call was lost when the
	// U1000 hook removed the then-unused add method at the 03/00T commit.
	// Register + append here so construction order is observable.
	if gChildOmniSessions != nil {
		gChildOmniSessions.add(s)
	}
	return s, nil
}

// fakeChildLiveVerbs records the C-O1 verbs the child leg invoked, so the
// gate asserts the inject handler's mode mapping (T6) and the interrupt
// lane (T4) at the seam WITHOUT reaching into production code.
type fakeChildLiveVerbs struct {
	mu     sync.Mutex
	ducked []bool // Duck() calls in order
}

func (v *fakeChildLiveVerbs) addDuck(muted bool) {
	v.mu.Lock()
	v.ducked = append(v.ducked, muted)
	v.mu.Unlock()
}

// duckState reports the latest duck value (false when never called).
func (v *fakeChildLiveVerbs) duckState() (bool, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.ducked) == 0 {
		return false, false
	}
	return v.ducked[len(v.ducked)-1], true
}

// everMuted reports whether ANY recorded duck call muted the hosted
// output (wave 2, audit L28: the verbatim-inject gate must require the
// OBSERVED mute value, not duck-log presence — a point sample of the
// latest value can read the post-splice unduck and miss the mute that
// DID happen).
func (v *fakeChildLiveVerbs) everMuted() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, m := range v.ducked {
		if m {
			return true
		}
	}
	return false
}

type fakeChildLiveSession struct {
	verbs fakeChildLiveVerbs

	mu      sync.Mutex
	cfg     omni.SessionConfig
	conn    *websocket.Conn
	muted   bool // Duck gate: drop model audio at the pump while muted
	pending string

	events chan omni.Event
}

func newFakeChildLiveSession() *fakeChildLiveSession {
	return &fakeChildLiveSession{events: make(chan omni.Event, 256)}
}

// recorded exposes the verb log for gate assertions.
func (s *fakeChildLiveSession) recorded() *fakeChildLiveVerbs { return &s.verbs }

func (s *fakeChildLiveSession) Events() <-chan omni.Event { return s.events }

func (s *fakeChildLiveSession) NegotiatedOutputRate() int { return 24000 }

// childOmniDialURL renders the dial target: full ws/wss cfg.BaseURL per
// C-O2, frozen path composed on, API key as a query parameter (§1;
// url.Values only — the key never string-concats into a log line).
func childOmniDialURL(base, path, key string) string {
	u, err := url.Parse(strings.TrimSuffix(base, "/") + path)
	if err != nil {
		return strings.TrimSuffix(base, "/") + path
	}
	q := u.Query()
	if key != "" {
		q.Set("key", key)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// setupMessage builds the frozen §2 setup turn (shapes copied from the
// committed gemini adapter; validated against the frozen vocabulary).
func (s *fakeChildLiveSession) setupMessage() map[string]any {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	model := cfg.Model
	if model != "" && !strings.Contains(model, "/") {
		model = "models/" + model
	}
	setup := map[string]any{
		"model":                    model,
		"responseModalities":       []string{"AUDIO"},
		"inputAudioTranscription":  map[string]any{},
		"outputAudioTranscription": map[string]any{},
		"sessionResumption":        map[string]any{},
		"realtimeInputConfig": map[string]any{
			"automaticActivityDetection": map[string]any{},
		},
		"contextWindowCompression": map[string]any{
			"triggerTokens": 102400,
			"slidingWindow": map[string]any{
				"targetTokens": 51200,
			},
		},
	}
	if cfg.SystemInstruction != "" {
		setup["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": cfg.SystemInstruction}},
		}
	}
	voice := cfg.VoiceID
	if voice == "" {
		voice = fakeChildLiveVoice
	}
	setup["speechConfig"] = map[string]any{
		"voiceConfig": map[string]any{
			"prebuiltVoiceConfig": map[string]any{
				"voiceName": voice,
			},
		},
	}
	return map[string]any{"setup": setup}
}

func (s *fakeChildLiveSession) Connect(ctx context.Context, cfg omni.SessionConfig) error {
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
	dialCtx, cancel := context.WithTimeout(ctx, childOmniEventWait)
	defer cancel()
	conn, _, err := websocket.Dial(dialCtx, childOmniDialURL(cfg.BaseURL, fakeChildLiveBidiPath, cfg.APIKey), nil)
	if err != nil {
		return fmt.Errorf("fakeChildLive: dial %s: %w", cfg.BaseURL, err)
	}
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	if err := s.writeJSON(ctx, s.setupMessage()); err != nil {
		_ = conn.Close(websocket.StatusInternalError, "setup write failed")
		return err
	}
	rctx, rcancel := context.WithTimeout(ctx, childOmniEventWait)
	_, data, rerr := conn.Read(rctx)
	rcancel()
	if rerr != nil {
		return fmt.Errorf("fakeChildLive: await setupComplete: %w", rerr)
	}
	if string(data) != fakeChildLiveSetupCompleteLine() {
		return fmt.Errorf("fakeChildLive: first server line %s, want frozen setupComplete", data)
	}
	go s.readPump(ctx)
	return nil
}

func (s *fakeChildLiveSession) writeJSON(ctx context.Context, m map[string]any) error {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("fakeChildLive: not connected")
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, childOmniEventWait)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}

func (s *fakeChildLiveSession) emit(ev omni.Event) {
	select {
	case s.events <- ev:
	default: // bounded-or-drop (branch 02's backpressure clause)
	}
}

// readPump maps the scripted server lines onto C-O1 events — the SAME
// mapping the committed gemini adapter uses (copied dispatch table).
func (s *fakeChildLiveSession) readPump(ctx context.Context) {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return
	}
	for {
		rctx, cancel := context.WithTimeout(ctx, childOmniEventWait*6)
		mt, data, err := conn.Read(rctx)
		cancel()
		if err != nil {
			s.emit(omni.Event{Kind: omni.EventClosed, Err: err})
			return
		}
		if mt != websocket.MessageText {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		if sc, ok := m["serverContent"].(map[string]any); ok {
			s.dispatchServerContent(sc)
		}
		if va, ok := m["voiceActivity"].(map[string]any); ok {
			if t, _ := va["type"].(string); t == "ACTIVITY_START" {
				s.emit(omni.Event{Kind: omni.EventTurnStart})
			}
		}
	}
}

// dispatchServerContent: modelTurn audio -> EventAudioChunk (Duck-gated),
// transcription carriers -> transcript events, interrupted -> flush +
// EventInterrupted, turnComplete -> user-turn close on a pending final.
func (s *fakeChildLiveSession) dispatchServerContent(sc map[string]any) {
	if it, ok := sc["modelTurn"].(map[string]any); ok {
		if parts, ok := it["parts"].([]any); ok {
			for _, p := range parts {
				pm, ok := p.(map[string]any)
				if !ok {
					continue
				}
				inl, ok := pm["inlineData"].(map[string]any)
				if !ok {
					continue
				}
				data, _ := inl["data"].(string)
				pcm, err := base64.StdEncoding.DecodeString(data)
				if err != nil || len(pcm) == 0 {
					continue
				}
				s.mu.Lock()
				muted := s.muted
				s.mu.Unlock()
				if muted {
					continue // Duck gate: hosted output muted; drop at the pump
				}
				s.emit(omni.Event{Kind: omni.EventAudioChunk, Audio: pcm})
			}
		}
	}
	if t, ok := sc["interimInputTranscription"].(map[string]any); ok {
		if text, _ := t["text"].(string); text != "" {
			s.emit(omni.Event{Kind: omni.EventInterimTranscript, Role: "user", Text: text, Final: false})
		}
	}
	if ot, ok := sc["outputTranscription"].(map[string]any); ok {
		if text, _ := ot["text"].(string); text != "" {
			s.emit(omni.Event{Kind: omni.EventAssistantTranscript, Role: "assistant", Text: text, Final: true})
		}
	}
	if it, ok := sc["inputTranscription"].(map[string]any); ok {
		if text, _ := it["text"].(string); text != "" {
			s.mu.Lock()
			s.pending = text
			s.mu.Unlock()
		}
	}
	if intr, ok := sc["interrupted"].(bool); ok && intr {
		s.mu.Lock()
		s.pending = ""
		s.mu.Unlock()
		s.emit(omni.Event{Kind: omni.EventInterrupted})
	}
	if tc, ok := sc["turnComplete"].(bool); ok && tc {
		s.mu.Lock()
		pending := s.pending
		s.pending = ""
		s.mu.Unlock()
		if pending != "" {
			s.emit(omni.Event{Kind: omni.EventTurnFinal, Role: "user", Text: pending, Final: true})
		}
	}
}

// SendAudio wraps one 16 kHz s16le chunk into the frozen §3 realtimeInput
// audio shape (base64 + "audio/pcm;rate=16000") — copied from the
// committed gemini adapter (C-O6: the child's 640 B chunks need no
// resample hop for Gemini).
func (s *fakeChildLiveSession) SendAudio(pcm16le []byte) error {
	if len(pcm16le) == 0 {
		return fmt.Errorf("fakeChildLive: SendAudio: empty chunk")
	}
	msg := map[string]any{"realtimeInput": map[string]any{
		"audio": map[string]any{
			"data":     base64.StdEncoding.EncodeToString(pcm16le),
			"mimeType": fakeChildLiveInMIME,
		},
	}}
	return s.writeJSON(context.Background(), msg)
}

// AppendTurn appends a mid-session text turn as the frozen §9
// clientContent shape (paraphrase carrier).
func (s *fakeChildLiveSession) AppendTurn(role, text string, interrupt bool) error {
	msg := map[string]any{"clientContent": map[string]any{
		"turns": []map[string]any{{
			"role":  role,
			"parts": []map[string]any{{"text": text}},
		}},
		"turnComplete": interrupt,
	}}
	return s.writeJSON(context.Background(), msg)
}

// InjectText maps the director-reply entry point exactly as the committed
// gemini adapter (C-O3/C-O5/A9): paraphrase = clientContent append;
// verbatim = the hybrid duck (NO hosted text turn is sent — no
// assistant-text spoof); the caller splices local TTS.
func (s *fakeChildLiveSession) InjectText(text string, mode omni.InjectMode) error {
	switch mode {
	case omni.InjectParaphrase:
		return s.AppendTurn("model", text, false)
	case omni.InjectVerbatim:
		return s.Duck(true)
	default:
		return fmt.Errorf("fakeChildLive: InjectText: unknown mode %q", mode)
	}
}

// Interrupt barges in via the documented mechanism (§6/A9: clientContent
// with empty turns[] + turnComplete:true).
func (s *fakeChildLiveSession) Interrupt() error {
	msg := map[string]any{"clientContent": map[string]any{
		"turns":        []map[string]any{},
		"turnComplete": true,
	}}
	return s.writeJSON(context.Background(), msg)
}

// Duck is the output-duck control: while muted the pump drops
// EventAudioChunk at delivery (copied gemini semantics; nothing goes on
// the wire for the mute itself).
func (s *fakeChildLiveSession) Duck(muted bool) error {
	s.verbs.addDuck(muted)
	s.mu.Lock()
	s.muted = muted
	s.mu.Unlock()
	return nil
}

func (s *fakeChildLiveSession) SetVADMode(m omni.VADMode) error {
	return omni.ErrUnsupported
}

func (s *fakeChildLiveSession) Close() error {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close(websocket.StatusNormalClosure, "fake child-live session close")
}

// ---------------------------------------------------------------------------
// TestOmniFakeLiveParity: the copied builders against branch 02's own
// inline literals (independent of the builders, so a copy typo cannot
// self-confirm). GREEN today — it pins the FIXTURE, not production.
// ---------------------------------------------------------------------------

func TestOmniFakeLiveParity(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"setup_complete", fakeChildLiveSetupCompleteLine(), `{"setupComplete":{}}`},
		{"voice_activity", fakeChildLiveVoiceActivityLine(), `{"voiceActivity":{"type":"ACTIVITY_START"}}`},
		{"interim", fakeChildLiveInterimLine("hello"), `{"serverContent":{"interimInputTranscription":{"text":"hello"}}}`},
		{"user_turn_final", fakeChildLiveUserTurnFinalLine("hello world"), `{"serverContent":{"inputTranscription":{"text":"hello world"},"turnComplete":true}}`},
		{"assistant_transcript", fakeChildLiveOutputTranscriptionLine(fakeChildLiveAssistantText), `{"serverContent":{"outputTranscription":{"text":"hello from the assistant"}}}`},
		{"interrupted", fakeChildLiveInterruptedLine(), `{"serverContent":{"interrupted":true}}`},
		{"model_turn_complete", fakeChildLiveModelTurnCompleteLine(), `{"serverContent":{"turnComplete":true}}`},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s: copied builder drifted from branch 02's frozen line:\n got %s\nwant %s", tc.name, tc.got, tc.want)
		}
	}
	// The copied assistant text constant must match branch 02's fixture
	// value (T5 asserts it verbatim end-to-end).
	if fakeChildLiveAssistantText != "hello from the assistant" {
		t.Errorf("assistant text constant drifted: %q", fakeChildLiveAssistantText)
	}
}
