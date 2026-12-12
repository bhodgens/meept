package providers

// Fake Gemini Live (BidiGenerateContent) WebSocket server fixture for the
// 02/00T gate tests (branch 02, plan docs/plans/20261128-voice-omni-leg).
//
// PARITY RULE (binding, leaf 02/00T): every JSON key literal in this file
// traces to a quoted line in docs/research/gemini-live-wire.md (the FROZEN
// wire contract). A fake/doc mismatch is fixed here or reported as a
// research-doc error — never bent around. The frozen-vocabulary validator
// below (fakeLiveSetupVocab and friends) mechanically enforces this for
// every CLIENT message the gate observes; server lines are literal strings
// quoted key-for-key from the doc.
//
// Scenarios are named tables (leaf 02/00T T1: setup_ok, audio_out_stream,
// vad_turn, interrupt_flush, tool_call, error_close; leaf 02/00T T6 adds
// goaway_resume, resume_reject) so branch 06 can reuse the tables.
//
// Naming: all helpers are fakeLive* (branch 05 shares this package later).
// No production gemini symbols are referenced here — TestFakeLiveSelf is
// runnable while the adapter is still RED.
//
// Sync discipline: no sleeps-as-sync — every wait is a channel receive or
// a select with a failure deadline.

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Frozen wire constants — values verbatim from docs/research/gemini-live-wire.md.
const (
	// §1 endpoint row: "WSS /ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	fakeLiveBidiPath = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	// §3/§Pins: input MIME "audio/pcm;rate=16000"
	fakeLiveInMIME = "audio/pcm;rate=16000"
	// §4/§Pins: output MIME "audio/pcm;rate=24000", output rate 24000 Hz
	fakeLiveOutMIME = "audio/pcm;rate=24000"
	fakeLiveOutRate = 24000
	// §Pins: omni_model "gemini-3.8-live"; setup resource name "models/gemini-3.8-live"
	fakeLiveModelID   = "gemini-3.8-live"
	fakeLiveModelName = "models/gemini-3.8-live"
	// §Pins: default voice "Puck"
	fakeLiveVoice = "Puck"
	// §10/§Pins: goAway "timeLeft" is a Duration; the docs pin ~60 s notice.
	fakeLiveGoAwayLeft = "60s"
	// §7: the scripted assistant transcript text (leaf 02/02 fixture
	// growth) — asserted verbatim by the T3 EventAssistantTranscript pin.
	fakeLiveAssistantText = "hello from the assistant"

	fakeLiveEventWait     = 5 * time.Second
	fakeLiveReconnectWait = 12 * time.Second
	// Grace for the resume-before-deadline assertion (test-scheduler slack
	// around the C-O8 "reconnect before timeLeft" clause; not a wire value).
	fakeLiveGoAwayGraceMs = 2000
)

// Scenario names (leaf 02/00T T1/T6 tables; extensible for branch 06).
const (
	fakeLiveScenarioSetupOK        = "setup_ok"
	fakeLiveScenarioAudioOut       = "audio_out_stream"
	fakeLiveScenarioVADTurn        = "vad_turn"
	fakeLiveScenarioInterruptFlush = "interrupt_flush"
	fakeLiveScenarioToolCall       = "tool_call"
	fakeLiveScenarioErrorClose     = "error_close"
	fakeLiveScenarioGoAwayResume   = "goaway_resume"
	fakeLiveScenarioResumeReject   = "resume_reject"
)

// fakeLiveScenarioNames is the full scenario table (T1 self-test asserts
// completeness/uniqueness; branch 06 extends).
var fakeLiveScenarioNames = []string{
	fakeLiveScenarioSetupOK,
	fakeLiveScenarioAudioOut,
	fakeLiveScenarioVADTurn,
	fakeLiveScenarioInterruptFlush,
	fakeLiveScenarioToolCall,
	fakeLiveScenarioErrorClose,
	fakeLiveScenarioGoAwayResume,
	fakeLiveScenarioResumeReject,
}

// ---------------------------------------------------------------------------
// Server message line builders — every key below is quoted verbatim from
// docs/research/gemini-live-wire.md. Nothing else may appear.
// ---------------------------------------------------------------------------

// §2: "setupComplete | BidiGenerateContentSetupComplete | Output only. Sent
// in response to a BidiGenerateContentSetup message".
func fakeLiveSetupCompleteLine() string { return `{"setupComplete":{}}` }

// §10: SessionResumptionUpdate fields "newHandle" / "resumable" (quoted
// field table). NOTE: the top-level envelope key spelling is the camelCase
// form of the quoted type name SessionResumptionUpdate per the doc's
// casing rule — flagged in the 00T report as derived, not literally quoted.
func fakeLiveResumptionUpdateLine(handle string, resumable bool) string {
	return fmt.Sprintf(`{"sessionResumptionUpdate":{"newHandle":%q,"resumable":%t}}`, handle, resumable)
}

// §10: "goAway | GoAway | Output only. A notice that the server will soon
// disconnect." with field "timeLeft" (Duration).
func fakeLiveGoAwayLine(timeLeft string) string {
	return fmt.Sprintf(`{"goAway":{"timeLeft":%q}}`, timeLeft)
}

// §4 wire example (thinking guide): serverContent.modelTurn.parts[].inlineData
// with mimeType "audio/pcm;rate=24000" and base64 "data".
func fakeLiveModelTurnLine(pcm []byte) string {
	b64 := base64.StdEncoding.EncodeToString(pcm)
	return fmt.Sprintf(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":%q,"data":%q}}]}}}`, fakeLiveOutMIME, b64)
}

// §5 VAD signal surface: "voiceActivity" with "type": "ACTIVITY_START".
func fakeLiveVoiceActivityLine() string {
	return `{"voiceActivity":{"type":"ACTIVITY_START"}}`
}

// §7: "interimInputTranscription | BidiGenerateContentTranscription" with
// field "text".
func fakeLiveInterimLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"interimInputTranscription":{"text":%q}}}`, text)
}

// §5 C-O1 mapping: EventTurnFinal = inputTranscription (final) with
// serverContent.turnComplete closing the USER turn (§4 wire example shows
// turnComplete riding serverContent).
func fakeLiveUserTurnFinalLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"inputTranscription":{"text":%q},"turnComplete":true}}`, text)
}

// §7/§pins pin table: assistant-side transcript carrier
// "serverContent.outputTranscription" (BidiGenerateContentTranscription,
// field "text"). The last output segment of the turn is sent before
// generationComplete/interrupted (§7); no guaranteed ordering vs modelTurn.
func fakeLiveOutputTranscriptionLine(text string) string {
	return fmt.Sprintf(`{"serverContent":{"outputTranscription":{"text":%q}}}`, text)
}

// §6: "interrupted | bool ... indicates that a client message has
// interrupted current model generation".
func fakeLiveInterruptedLine() string {
	return `{"serverContent":{"interrupted":true}}`
}

// §4: model-side turnComplete rides serverContent (§6: interrupted >
// turn_complete ordering).
func fakeLiveModelTurnCompleteLine() string {
	return `{"serverContent":{"turnComplete":true}}`
}

// §8: "toolCall | BidiGenerateContentToolCall ... functionCalls[] | FunctionCall",
// matched by "id"; name per the tools example {"name": "turn_on_the_lights"}.
// NOTE: FunctionCall.args is NOT quoted in the research doc — the fake
// deliberately omits it (parity rule) and 00T reports the gap.
func fakeLiveToolCallLine(id, name string) string {
	return fmt.Sprintf(`{"toolCall":{"functionCalls":[{"id":%q,"name":%q}]}}`, id, name)
}

// §6/§8: "toolCallCancellation" with "ids[]".
func fakeLiveToolCallCancellationLine(ids ...string) string {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = fmt.Sprintf("%q", id)
	}
	return fmt.Sprintf(`{"toolCallCancellation":{"ids":[%s]}}`, strings.Join(q, ","))
}

// fakeLiveTone is deterministic non-zero PCM (never math/rand).
func fakeLiveTone(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

// ---------------------------------------------------------------------------
// Frozen client-message vocabulary (the parity gate of gates). Every key the
// adapter may send must appear here, quoted from the research doc; anything
// else is a fake/doc parity violation.
// ---------------------------------------------------------------------------

type fakeLiveVocab struct {
	leaf bool
	obj  map[string]fakeLiveVocab
	arr  *fakeLiveVocab
}

func fakeLiveLeafV() fakeLiveVocab { return fakeLiveVocab{leaf: true} }

func fakeLiveObjV(keys map[string]fakeLiveVocab) fakeLiveVocab { return fakeLiveVocab{obj: keys} }

func fakeLiveArrV(elem fakeLiveVocab) fakeLiveVocab { return fakeLiveVocab{arr: &elem} }

// Content parts: §2 systemInstruction "parts"; §4 inlineData{mimeType,data};
// §9 parts[].text.
var fakeLivePartVocab = fakeLiveObjV(map[string]fakeLiveVocab{
	"text": fakeLiveLeafV(),
	"inlineData": fakeLiveObjV(map[string]fakeLiveVocab{
		"mimeType": fakeLiveLeafV(),
		"data":     fakeLiveLeafV(),
	}),
})

// §2 setup field table (all quoted rows) + speechConfig voice path (§2)
// + transcription keys (§2/§7) + compression (§10) + resumption (§10).
var fakeLiveSetupVocab = fakeLiveObjV(map[string]fakeLiveVocab{
	"model":              fakeLiveLeafV(),
	"responseModalities": fakeLiveArrV(fakeLiveLeafV()),
	"generationConfig":   fakeLiveLeafV(),
	"systemInstruction": fakeLiveObjV(map[string]fakeLiveVocab{
		"parts": fakeLiveArrV(fakeLivePartVocab),
		"role":  fakeLiveLeafV(),
	}),
	"speechConfig": fakeLiveObjV(map[string]fakeLiveVocab{
		"voiceConfig": fakeLiveObjV(map[string]fakeLiveVocab{
			"prebuiltVoiceConfig": fakeLiveObjV(map[string]fakeLiveVocab{
				"voiceName": fakeLiveLeafV(),
			}),
		}),
	}),
	// §8 tools example (SDK casing quoted; wire casing per doc note).
	"tools": fakeLiveArrV(fakeLiveObjV(map[string]fakeLiveVocab{
		"functionDeclarations":  fakeLiveLeafV(),
		"function_declarations": fakeLiveLeafV(),
	})),
	"realtimeInputConfig": fakeLiveObjV(map[string]fakeLiveVocab{
		// §5 AutomaticActivityDetection table — the ACTUAL knob names.
		"automaticActivityDetection": fakeLiveObjV(map[string]fakeLiveVocab{
			"disabled":                 fakeLiveLeafV(),
			"startOfSpeechSensitivity": fakeLiveLeafV(),
			"prefixPaddingMs":          fakeLiveLeafV(),
			"endOfSpeechSensitivity":   fakeLiveLeafV(),
			"silenceDurationMs":        fakeLiveLeafV(),
		}),
		"activityHandling":                  fakeLiveLeafV(),
		"turnCoverage":                      fakeLiveLeafV(),
		"interimTranscriptTimestampEnabled": fakeLiveLeafV(),
	}),
	"sessionResumption": fakeLiveObjV(map[string]fakeLiveVocab{
		"handle": fakeLiveLeafV(),
	}),
	"contextWindowCompression": fakeLiveObjV(map[string]fakeLiveVocab{
		"triggerTokens": fakeLiveLeafV(),
		"slidingWindow": fakeLiveObjV(map[string]fakeLiveVocab{
			"targetTokens": fakeLiveLeafV(),
		}),
	}),
	"inputAudioTranscription":  fakeLiveLeafV(),
	"outputAudioTranscription": fakeLiveLeafV(),
})

// §3 realtimeInput: audio{data,mimeType}; §5 manual-VAD client signals
// activityStart/activityEnd/audioStreamEnd.
var fakeLiveRealtimeInputVocab = fakeLiveObjV(map[string]fakeLiveVocab{
	"audio": fakeLiveObjV(map[string]fakeLiveVocab{
		"data":     fakeLiveLeafV(),
		"mimeType": fakeLiveLeafV(),
	}),
	"activityStart":  fakeLiveLeafV(),
	"activityEnd":    fakeLiveLeafV(),
	"audioStreamEnd": fakeLiveLeafV(),
})

// §9 clientContent: turns[] (role, parts) + turnComplete.
var fakeLiveClientContentVocab = fakeLiveObjV(map[string]fakeLiveVocab{
	"turns": fakeLiveArrV(fakeLiveObjV(map[string]fakeLiveVocab{
		"role":  fakeLiveLeafV(),
		"parts": fakeLiveArrV(fakeLivePartVocab),
	})),
	"turnComplete": fakeLiveLeafV(),
})

// §8 toolResponse: functionResponses[] matched by "id"; shape per the
// get-started round-trip example (name, id, response).
var fakeLiveToolResponseVocab = fakeLiveObjV(map[string]fakeLiveVocab{
	"functionResponses": fakeLiveArrV(fakeLiveObjV(map[string]fakeLiveVocab{
		"id":       fakeLiveLeafV(),
		"name":     fakeLiveLeafV(),
		"response": fakeLiveLeafV(),
	})),
})

// §2: the four legal top-level client envelope keys.
var fakeLiveEnvelopeVocab = map[string]fakeLiveVocab{
	"setup":         fakeLiveSetupVocab,
	"clientContent": fakeLiveClientContentVocab,
	"realtimeInput": fakeLiveRealtimeInputVocab,
	"toolResponse":  fakeLiveToolResponseVocab,
}

// fakeLiveCheckVocab validates v against want; unknown keys are parity
// violations (leaf 02/00T self-verification checklist item 1).
func fakeLiveCheckVocab(t *testing.T, where string, v any, want fakeLiveVocab) {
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
			fakeLiveCheckVocab(t, fmt.Sprintf("%s[%d]", where, i), el, *want.arr)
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
			fakeLiveCheckVocab(t, where+"."+k, kv, sub)
		}
	}
}

// fakeLiveValidateClientMessage enforces the four-key envelope (§2: the
// client message union has EXACTLY one of setup/clientContent/realtimeInput/
// toolResponse per message) plus the frozen subtree vocabulary.
func fakeLiveValidateClientMessage(t *testing.T, where string, m map[string]any) {
	t.Helper()
	if len(m) != 1 {
		t.Errorf("%s: top-level keys %v; the frozen client envelope carries EXACTLY ONE of setup/clientContent/realtimeInput/toolResponse", where, fakeLiveKeysOf(m))
		return
	}
	for k, v := range m {
		vocab, ok := fakeLiveEnvelopeVocab[k]
		if !ok {
			t.Errorf("%s: top-level key %q is not one of the frozen four client envelope keys", where, k)
			continue
		}
		fakeLiveCheckVocab(t, where+"."+k, v, vocab)
	}
}

func fakeLiveKeysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// fakeLivePath navigates a decoded JSON map ("a.b.c"); ok=false when any
// hop is missing.
func fakeLivePath(m map[string]any, path ...string) (any, bool) {
	var cur any = m
	for _, p := range path {
		// Orchestrator fixture repair (2026-11-29): numeric hops index
		// JSON arrays (clientContent.turns[0].parts[0].text) — the old
		// map-only walk broke every path crossing an array.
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

// fakeLiveSetupHandle extracts sessionResumption.handle from a decoded setup.
func fakeLiveSetupHandle(setup map[string]any) string {
	v, ok := fakeLivePath(setup, "setup", "sessionResumption", "handle")
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

// ---------------------------------------------------------------------------
// fakeLiveConn: one accepted server-side connection.
// ---------------------------------------------------------------------------

type fakeLiveConn struct {
	srv   *fakeLiveServer
	conn  *websocket.Conn
	path  string
	query url.Values
	index int // 1-based connection ordinal within the server

	writeMu sync.Mutex
	dropped atomic.Bool

	mu   sync.Mutex
	msgs []map[string]any // decoded client messages, in arrival order
	raws []string

	setupCh    chan map[string]any
	audioCh    chan map[string]any
	contentCh  chan map[string]any
	toolRespCh chan map[string]any
	// closeCh is signalled (buffered, once) when serveConn's read loop
	// exits — i.e. the fake OBSERVED the client terminate the WS (clean
	// close frame, drop, or its own read deadline). M14 pin: a Close()
	// that never closes the socket keeps the fake parked until the 12 s
	// read timeout, so a short await deadline discriminates.
	closeCh chan struct{}

	audioSeq int // reader-goroutine-only: 1-based realtimeInput audio count
}

func (c *fakeLiveConn) sendLine(line string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), fakeLiveEventWait)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, []byte(line))
}

// signalClosed fires the fake's "client went away" latch (buffered, once).
func (c *fakeLiveConn) signalClosed() {
	select {
	case c.closeCh <- struct{}{}:
	default:
	}
}

// awaitClosed waits until the fake observed the client terminate the WS
// (close frame received, or its read loop otherwise exited) within the
// given window. M14 pin: a session Close() must actually close the socket.
func (c *fakeLiveConn) awaitClosed(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-c.closeCh:
	case <-time.After(within):
		t.Fatalf("fake live conn %d: the client never terminated the WebSocket within %s (Close() must close the socket, not just nil the field)", c.index, within)
	}
}

// drop terminates the connection abruptly (simulates the documented ~10 min
// connection termination as ABORTED).
func (c *fakeLiveConn) drop() {
	if c.dropped.Swap(true) {
		return
	}
	_ = c.conn.Close(websocket.StatusInternalError, "fake live drop")
}

func (c *fakeLiveConn) record(m map[string]any, raw string) {
	c.mu.Lock()
	c.msgs = append(c.msgs, m)
	c.raws = append(c.raws, raw)
	c.mu.Unlock()
}

func (c *fakeLiveConn) push(ch chan map[string]any, m map[string]any) {
	select {
	case ch <- m:
	default: // buffer full: drop; tests await promptly (buffer 256)
	}
}

func (c *fakeLiveConn) snapshot() (path string, query url.Values, msgs []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.path, c.query, append([]map[string]any(nil), c.msgs...)
}

// rawAt returns the n-th (0-based) recorded RAW client frame text — the
// byte-exact wire form, for frame-shape pins (M16). Fatal past the end.
func (c *fakeLiveConn) rawAt(t *testing.T, n int) string {
	t.Helper()
	deadline := time.Now().Add(fakeLiveEventWait)
	for {
		c.mu.Lock()
		got := len(c.raws)
		var raw string
		if got > n {
			raw = c.raws[n]
		}
		c.mu.Unlock()
		if got > n {
			return raw
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake live conn %d: only %d raw frames recorded, wanted frame #%d", c.index, got, n)
			return ""
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// awaitSetup/awaitAudio/awaitClientContent/awaitToolResponse block on the
// per-type notification channels (no sleeps).
func (c *fakeLiveConn) awaitSetup(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.setupCh:
		return m
	case <-time.After(fakeLiveEventWait):
		t.Fatalf("fake live conn %d: no setup message within %s", c.index, fakeLiveEventWait)
		return nil
	}
}

func (c *fakeLiveConn) awaitAudio(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.audioCh:
		return m
	case <-time.After(fakeLiveEventWait):
		t.Fatalf("fake live conn %d: no realtimeInput audio within %s", c.index, fakeLiveEventWait)
		return nil
	}
}

func (c *fakeLiveConn) awaitClientContent(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.contentCh:
		return m
	case <-time.After(fakeLiveEventWait):
		t.Fatalf("fake live conn %d: no clientContent within %s", c.index, fakeLiveEventWait)
		return nil
	}
}

func (c *fakeLiveConn) awaitToolResponse(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.toolRespCh:
		return m
	case <-time.After(fakeLiveEventWait):
		t.Fatalf("fake live conn %d: no toolResponse within %s", c.index, fakeLiveEventWait)
		return nil
	}
}

// awaitToolResponseIfAny is the NON-blocking probe: nil when no toolResponse
// was recorded (the injection-surface independence pin — InjectText must
// never route a toolResponse frame).
func (c *fakeLiveConn) awaitToolResponseIfAny() map[string]any {
	select {
	case m := <-c.toolRespCh:
		return m
	default:
		return nil
	}
}

// validateAll runs the frozen-vocabulary validator over every client message
// this connection recorded (the 00T reviewer spot-check, mechanized).
func (c *fakeLiveConn) validateAll(t *testing.T) {
	t.Helper()
	_, _, msgs := c.snapshot()
	for i, m := range msgs {
		fakeLiveValidateClientMessage(t, fmt.Sprintf("conn%d.msg%d", c.index, i), m)
	}
}

// ---------------------------------------------------------------------------
// fakeLiveServer: httptest WS endpoint speaking the frozen wire contract.
// ---------------------------------------------------------------------------

// fakeLiveBehavior is the per-connection script.
type fakeLiveBehavior struct {
	// refuseDialsAfter: dials beyond this ordinal are refused with HTTP 429
	// (RESOURCE_EXHAUSTED naming per research doc Discovered issue 7) —
	// exercises the adapter's bounded reconnect budget.
	refuseDialsAfter int
	// setupExtras runs after setupComplete is sent (per connection).
	setupExtras func(fc *fakeLiveConn, setup map[string]any)
	// onAudio runs per client realtimeInput audio frame (seq is 1-based).
	onAudio func(fc *fakeLiveConn, seq int)
}

type fakeLiveServer struct {
	t        *testing.T
	srv      *httptest.Server
	scenario string
	// refuseAfter: server-level dial budget (dials beyond it get HTTP 429),
	// seeded from the scenario's first-connection behavior.
	refuseAfter int

	mu    sync.Mutex
	conns []*fakeLiveConn
	dials int

	acceptCh chan struct{}
	dialCh   chan struct{}
}

// newFakeLive starts the fake server running the named scenario.
func newFakeLive(t *testing.T, scenario string) *fakeLiveServer {
	t.Helper()
	f := &fakeLiveServer{
		t:        t,
		scenario: scenario,
		acceptCh: make(chan struct{}, 64),
		dialCh:   make(chan struct{}, 64),
	}
	// Server-level refusal policy comes from the scenario (index 0 probe).
	f.refuseAfter = fakeLiveScenarioBehavior(scenario, 0).refuseDialsAfter
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// baseURL is the ws:// dial base (the gate composes the frozen path onto it,
// mirroring the C-O2 omni_base_url full-URL semantics).
func (f *fakeLiveServer) baseURL() string {
	return strings.Replace(f.srv.URL, "http", "ws", 1)
}

func (f *fakeLiveServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.dials++
	refuse := f.refuseAfter > 0 && f.dials > f.refuseAfter
	f.mu.Unlock()
	f.notify(f.dialCh)
	if refuse {
		http.Error(w, "429 RESOURCE_EXHAUSTED (fake live)", http.StatusTooManyRequests)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	fc := &fakeLiveConn{
		srv:        f,
		conn:       conn,
		path:       r.URL.Path,
		query:      r.URL.Query(),
		setupCh:    make(chan map[string]any, 256),
		audioCh:    make(chan map[string]any, 256),
		contentCh:  make(chan map[string]any, 256),
		toolRespCh: make(chan map[string]any, 256),
		closeCh:    make(chan struct{}, 1),
	}
	f.mu.Lock()
	f.conns = append(f.conns, fc)
	fc.index = len(f.conns)
	f.mu.Unlock()
	f.notify(f.acceptCh)
	f.serveConn(fc)
}

func (f *fakeLiveServer) notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (f *fakeLiveServer) serveConn(fc *fakeLiveConn) {
	defer func() {
		fc.signalClosed()
		_ = fc.conn.Close(websocket.StatusNormalClosure, "fake live done")
	}()
	behavior := fakeLiveScenarioBehavior(f.scenario, fc.index)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), fakeLiveReconnectWait)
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
		case fakeLiveHasKey(m, "setup"):
			fc.push(fc.setupCh, m)
			_ = fc.sendLine(fakeLiveSetupCompleteLine())
			if behavior.setupExtras != nil {
				behavior.setupExtras(fc, m)
			}
		case fakeLiveHasKey(m, "realtimeInput"):
			fc.push(fc.audioCh, m)
			fc.audioSeq++
			if behavior.onAudio != nil {
				behavior.onAudio(fc, fc.audioSeq)
			}
		case fakeLiveHasKey(m, "clientContent"):
			fc.push(fc.contentCh, m)
		case fakeLiveHasKey(m, "toolResponse"):
			fc.push(fc.toolRespCh, m)
		}
	}
}

func fakeLiveHasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

func (f *fakeLiveServer) connN() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.conns)
}

// connAt returns the 1-indexed accepted connection, waiting for it to exist.
func (f *fakeLiveServer) connAt(t *testing.T, i int) *fakeLiveConn {
	t.Helper()
	deadline := time.Now().Add(fakeLiveEventWait)
	for {
		f.mu.Lock()
		n := len(f.conns)
		var fc *fakeLiveConn
		if n >= i {
			fc = f.conns[i-1]
		}
		f.mu.Unlock()
		if fc != nil {
			return fc
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake live: only %d connections accepted, wanted connection #%d", n, i)
			return nil
		}
		select {
		case <-f.acceptCh:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// fakeLiveScenarioBehavior maps a scenario name + connection ordinal to its
// script (T1: the scripted scenario tables).
func fakeLiveScenarioBehavior(scenario string, index int) fakeLiveBehavior {
	switch scenario {
	case fakeLiveScenarioSetupOK:
		return fakeLiveBehavior{}

	case fakeLiveScenarioAudioOut:
		return fakeLiveBehavior{onAudio: func(fc *fakeLiveConn, seq int) {
			// Orchestrator fixture growth (2026-11-29, leaf 02/01
			// review): seq 1 keeps the full scripted turn (3 chunks +
			// turnComplete) that the T3 audio assertions pin; every
			// LATER audio frame (the duck test's unmute leg, seq 2+)
			// answers with ONE fresh chunk so "Duck(false) restores
			// audio flow" is scriptable — the old seq!=1 early-return
			// made reversibility unprovable.
			if seq == 1 {
				_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(960)))
				_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(960)))
				_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(960)))
				// Leaf 02/02 fixture growth: the assistant transcript
				// segment (§7 outputTranscription) rides the same model
				// turn so the gate can pin EventAssistantTranscript —
				// the C-O9 echo-roster surface 03/03 consumes.
				_ = fc.sendLine(fakeLiveOutputTranscriptionLine(fakeLiveAssistantText))
				_ = fc.sendLine(fakeLiveModelTurnCompleteLine())
				return
			}
			_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(960)))
		}}

	case fakeLiveScenarioVADTurn:
		return fakeLiveBehavior{onAudio: func(fc *fakeLiveConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeLiveVoiceActivityLine())
			_ = fc.sendLine(fakeLiveInterimLine("hello"))
			_ = fc.sendLine(fakeLiveUserTurnFinalLine("hello world"))
		}}

	case fakeLiveScenarioInterruptFlush:
		return fakeLiveBehavior{onAudio: func(fc *fakeLiveConn, seq int) {
			switch seq {
			case 1, 2:
				_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(480)))
			case 3:
				_ = fc.sendLine(fakeLiveInterruptedLine())
				_ = fc.sendLine(fakeLiveModelTurnCompleteLine())
			case 4:
				// The next model turn: audio must flow again post-interrupt.
				_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(480)))
			}
		}}

	case fakeLiveScenarioToolCall:
		return fakeLiveBehavior{onAudio: func(fc *fakeLiveConn, seq int) {
			switch seq {
			case 1:
				_ = fc.sendLine(fakeLiveToolCallLine("call-1", "turn_on_the_lights"))
			case 2:
				_ = fc.sendLine(fakeLiveToolCallCancellationLine("call-1"))
			}
		}}

	case fakeLiveScenarioErrorClose:
		// Accept the first connection only; drop it on the first audio frame;
		// refuse every redial — the adapter's reconnect budget must exhaust
		// into EventClosed, never loop forever.
		return fakeLiveBehavior{
			refuseDialsAfter: 1,
			onAudio: func(fc *fakeLiveConn, seq int) {
				if seq == 1 {
					fc.drop()
				}
			},
		}

	case fakeLiveScenarioGoAwayResume, fakeLiveScenarioResumeReject:
		return fakeLiveBehavior{
			setupExtras: func(fc *fakeLiveConn, setup map[string]any) {
				switch {
				case fc.index == 1:
					// Hand out a resumption handle, then announce the drop.
					_ = fc.sendLine(fakeLiveResumptionUpdateLine("fake-live-resume-h"+fmt.Sprint(fc.index), true))
					_ = fc.sendLine(fakeLiveGoAwayLine(fakeLiveGoAwayLeft))
				case fakeLiveSetupHandle(setup) != "":
					// A resumed dial: reject the resume (§10: "newHandle will
					// be empty and resumable will be false").
					_ = fc.sendLine(fakeLiveResumptionUpdateLine("", false))
				}
				// Orchestrator fixture growth (2026-11-29, fix-cycle-1
				// review): the RESUMED connection (goaway_resume conn2,
				// retained handle accepted) pushes one model chunk right
				// after setup — the subtest pins "audio continues on the
				// new connection" (C-O8: no event gap) but never sends
				// client audio to trigger it; onSetup alone made
				// chunksPostResume unsatisfiable. (resume_reject keeps its
				// audio-triggered drop below instead.)
				if fc.srv.scenario == fakeLiveScenarioGoAwayResume && fc.index >= 2 {
					_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(960)))
				}
			},
			onAudio: func(fc *fakeLiveConn, seq int) {
				// Deterministic teardown points (no sleeps): conn1 (the
				// goAway session) drops on its first audio frame; on the
				// resume_reject scenario every later connection also drops
				// on its first audio frame, forcing the fresh-session
				// fallback path.
				if seq == 1 && (fc.index == 1 || fc.srv.scenario == fakeLiveScenarioResumeReject) {
					fc.drop()
					return
				}
				// Orchestrator fixture growth (2026-11-29, fix-cycle-1
				// review): the RESUMED connection (goaway_resume conn2+)
				// answers every audio frame with one model chunk — the
				// subtest pins "audio continues on the new connection"
				// (C-O8: no event gap); without this the chunksPostResume
				// assertion was unsatisfiable.
				_ = fc.sendLine(fakeLiveModelTurnLine(fakeLiveTone(960)))
			},
		}
	}
	return fakeLiveBehavior{}
}

// ---------------------------------------------------------------------------
// T1: TestFakeLiveSelf — the fake against a raw WS client. Uses NO production
// gemini symbols, so it is GREEN today and stays GREEN through the impl
// leaves; -race clean.
// ---------------------------------------------------------------------------

// fakeLiveSelfDial dials the fake with a raw websocket client (no adapter).
func fakeLiveSelfDial(t *testing.T, f *fakeLiveServer) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fakeLiveEventWait)
	defer cancel()
	c, _, err := websocket.Dial(ctx, f.baseURL()+fakeLiveBidiPath+"?key=self-test", nil)
	if err != nil {
		t.Fatalf("dial fake live: %v", err)
	}
	t.Cleanup(func() { _ = c.Close(websocket.StatusNormalClosure, "") })
	return c
}

// fakeLiveSelfSend writes one client line and validates it against the
// frozen vocabulary server-side recording.
func fakeLiveSelfSend(t *testing.T, c *websocket.Conn, line string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fakeLiveEventWait)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(line)); err != nil {
		t.Fatalf("write %s: %v", line, err)
	}
}

// fakeLiveSelfRead reads the next server text line (failure deadline, no sleep).
func fakeLiveSelfRead(t *testing.T, c *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fakeLiveEventWait)
	defer cancel()
	mt, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read fake live: %v", err)
	}
	if mt != websocket.MessageText {
		t.Fatalf("read fake live: got non-text frame type %d", mt)
	}
	return string(data)
}

// fakeLiveSelfSetup performs the documented setup handshake.
func fakeLiveSelfSetup(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	setup := `{"setup":{"model":"models/gemini-3.8-live","responseModalities":["AUDIO"],"inputAudioTranscription":{},"outputAudioTranscription":{}}}`
	fakeLiveSelfSend(t, c, setup)
	var m map[string]any
	if err := json.Unmarshal([]byte(setup), &m); err != nil {
		t.Fatalf("decode own setup: %v", err)
	}
	fakeLiveValidateClientMessage(t, "self.setup", m)
	got := fakeLiveSelfRead(t, c)
	if got != `{"setupComplete":{}}` {
		t.Fatalf("first server line = %s, want the frozen setupComplete shape", got)
	}
	return m
}

func TestFakeLiveSelf(t *testing.T) {
	t.Run("scenario_table_complete", func(t *testing.T) {
		seen := map[string]bool{}
		for _, name := range fakeLiveScenarioNames {
			if name == "" || seen[name] {
				t.Fatalf("scenario table has an empty/duplicate name: %q", name)
			}
			seen[name] = true
		}
		for _, want := range []string{
			fakeLiveScenarioSetupOK, fakeLiveScenarioAudioOut, fakeLiveScenarioVADTurn,
			fakeLiveScenarioInterruptFlush, fakeLiveScenarioToolCall, fakeLiveScenarioErrorClose,
			fakeLiveScenarioGoAwayResume, fakeLiveScenarioResumeReject,
		} {
			if !seen[want] {
				t.Errorf("scenario %q missing from the table (00T T1/T6)", want)
			}
		}
	})

	t.Run("setup_ok", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioSetupOK)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("vad_turn_exact_lines", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioVADTurn)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		// Independent inline literals (NOT the builders) so a builder typo
		// cannot self-confirm. Field names quoted from the research doc.
		fakeLiveSelfSend(t, c, `{"realtimeInput":{"audio":{"data":"AAAAAAAAAAAAAA==","mimeType":"audio/pcm;rate=16000"}}}`)
		want := []string{
			`{"voiceActivity":{"type":"ACTIVITY_START"}}`,
			`{"serverContent":{"interimInputTranscription":{"text":"hello"}}}`,
			`{"serverContent":{"inputTranscription":{"text":"hello world"},"turnComplete":true}}`,
		}
		for i, line := range want {
			if got := fakeLiveSelfRead(t, c); got != line {
				t.Errorf("vad_turn line %d = %s, want %s", i, got, line)
			}
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("audio_out_stream", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioAudioOut)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		fakeLiveSelfSend(t, c, `{"realtimeInput":{"audio":{"data":"AAAAAAAAAAAAAA==","mimeType":"audio/pcm;rate=16000"}}}`)
		for i := 0; i < 3; i++ {
			var m map[string]any
			if err := json.Unmarshal([]byte(fakeLiveSelfRead(t, c)), &m); err != nil {
				t.Fatalf("decode modelTurn %d: %v", i, err)
			}
			mt, ok := fakeLivePath(m, "serverContent", "modelTurn", "parts")
			if !ok {
				t.Fatalf("modelTurn %d missing serverContent.modelTurn.parts: %v", i, m)
			}
			parts := mt.([]any)
			if len(parts) != 1 {
				t.Fatalf("modelTurn %d parts = %d, want 1", i, len(parts))
			}
			mime, _ := fakeLivePath(parts[0].(map[string]any), "inlineData", "mimeType")
			if mime != fakeLiveOutMIME {
				t.Errorf("modelTurn %d mimeType = %v, want %s", i, mime, fakeLiveOutMIME)
			}
			data, _ := fakeLivePath(parts[0].(map[string]any), "inlineData", "data")
			b64, err := base64.StdEncoding.DecodeString(data.(string))
			if err != nil || len(b64) != 960 {
				t.Errorf("modelTurn %d inlineData.data decodes to %d bytes (err %v), want 960", i, len(b64), err)
			}
		}
		last := fakeLiveSelfRead(t, c)
		// Leaf 02/02 fixture growth: the scripted model turn now carries
		// the assistant transcript segment before the turn close (§7).
		if last != fakeLiveOutputTranscriptionLine(fakeLiveAssistantText) {
			t.Errorf("pre-close line = %s, want the scripted outputTranscription shape", last)
		}
		if last = fakeLiveSelfRead(t, c); last != `{"serverContent":{"turnComplete":true}}` {
			t.Errorf("closing line = %s, want the model-side turnComplete shape", last)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("interrupt_flush", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioInterruptFlush)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		audio := `{"realtimeInput":{"audio":{"data":"AAAAAAAAAAAAAA==","mimeType":"audio/pcm;rate=16000"}}}`
		fakeLiveSelfSend(t, c, audio)
		_ = fakeLiveSelfRead(t, c) // chunk 1
		fakeLiveSelfSend(t, c, audio)
		_ = fakeLiveSelfRead(t, c) // chunk 2
		fakeLiveSelfSend(t, c, audio)
		if got := fakeLiveSelfRead(t, c); got != `{"serverContent":{"interrupted":true}}` {
			t.Errorf("interrupt line = %s, want the frozen interrupted shape", got)
		}
		if got := fakeLiveSelfRead(t, c); got != `{"serverContent":{"turnComplete":true}}` {
			t.Errorf("post-interrupt close = %s, want interrupted > turn_complete ordering (§6)", got)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("tool_call", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioToolCall)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		audio := `{"realtimeInput":{"audio":{"data":"AAAAAAAAAAAAAA==","mimeType":"audio/pcm;rate=16000"}}}`
		fakeLiveSelfSend(t, c, audio)
		if got := fakeLiveSelfRead(t, c); got != `{"toolCall":{"functionCalls":[{"id":"call-1","name":"turn_on_the_lights"}]}}` {
			t.Errorf("toolCall line = %s, want the frozen toolCall shape", got)
		}
		// §8: the client answers toolResponse.functionResponses[] matched by id.
		resp := `{"toolResponse":{"functionResponses":[{"id":"call-1","name":"turn_on_the_lights","response":{"ok":true}}]}}`
		var m map[string]any
		if err := json.Unmarshal([]byte(resp), &m); err != nil {
			t.Fatalf("decode toolResponse: %v", err)
		}
		fakeLiveValidateClientMessage(t, "self.toolResponse", m)
		fakeLiveSelfSend(t, c, resp)
		fakeLiveSelfSend(t, c, audio)
		if got := fakeLiveSelfRead(t, c); got != `{"toolCallCancellation":{"ids":["call-1"]}}` {
			t.Errorf("cancellation line = %s, want the frozen toolCallCancellation shape", got)
		}
		if _, ok := fakeLivePath(f.connAt(t, 1).awaitToolResponse(t), "toolResponse", "functionResponses"); !ok {
			t.Errorf("fake did not record the toolResponse envelope")
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("error_close_and_refusal", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioErrorClose)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		fakeLiveSelfSend(t, c, `{"realtimeInput":{"audio":{"data":"AAAAAAAAAAAAAA==","mimeType":"audio/pcm;rate=16000"}}}`)
		// Abrupt drop: the next read must fail (connection terminated ABORTED).
		ctx, cancel := context.WithTimeout(context.Background(), fakeLiveEventWait)
		defer cancel()
		if _, _, err := c.Read(ctx); err == nil {
			t.Fatal("error_close scenario did not drop the connection")
		}
		// Redials beyond the scenario's budget are refused with 429.
		if _, _, err := func() (*websocket.Conn, *http.Response, error) {
			dctx, dcancel := context.WithTimeout(context.Background(), fakeLiveEventWait)
			defer dcancel()
			return websocket.Dial(dctx, f.baseURL()+fakeLiveBidiPath+"?key=self-test", nil)
		}(); err == nil {
			t.Fatal("redial past refuseDialsAfter was accepted, want HTTP 429 refusal")
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("goaway_resume_lines", func(t *testing.T) {
		f := newFakeLive(t, fakeLiveScenarioGoAwayResume)
		c := fakeLiveSelfDial(t, f)
		fakeLiveSelfSetup(t, c)
		want := []string{
			`{"sessionResumptionUpdate":{"newHandle":"fake-live-resume-h1","resumable":true}}`,
			`{"goAway":{"timeLeft":"60s"}}`,
		}
		for i, line := range want {
			if got := fakeLiveSelfRead(t, c); got != line {
				t.Errorf("goaway_resume line %d = %s, want %s", i, got, line)
			}
		}
		f.connAt(t, 1).validateAll(t)
	})
}
