package providers

// Fake DashScope Qwen-Omni realtime WebSocket server fixture for the
// 05/00T gate tests (branch 05, plan docs/plans/20261128-voice-omni-leg).
//
// PARITY RULE (binding, leaf 05/00T + orchestrator addendum 4): every event
// name and JSON key literal in this file traces to a quoted line in
// docs/research/qwen-omni-realtime-wire.md (the FROZEN wire contract,
// CONTRACT_FROZEN_QWEN). A fake/doc mismatch is fixed here or reported as a
// research-doc error — never bent around. The frozen-vocabulary validator
// below (fakeDSVocab and friends) mechanically enforces this for every
// CLIENT message the gate observes; server lines are literal strings quoted
// key-for-key from the doc.
//
// Emitted SERVER event names (addendum parity list): session.created,
// session.updated, input_audio_buffer.speech_started/.speech_stopped/
// .committed, response.audio.delta (base64 PCM 24k),
// response.function_call_arguments.delta/.done,
// conversation.item.input_audio_transcription.delta/.completed,
// response.audio_transcript.delta/.done. NOTHING ELSE: go_away,
// tool_call_cancelled, and the dedicated interrupt-ack are Gemini-only
// semantics (research doc §11 mapping gaps; addendum A9) — this fake never
// emits them, and the error_close scenario degrades via an abrupt CLOSE on
// session.update (the wire `error` event is deliberately NOT scripted: the
// addendum parity list does not include it).
//
// Scenarios are named tables (leaf 05/00T T1: setup_ok, audio_out_stream,
// vad_turn, interrupt_flush, function_call, transcription, error_close) so
// branch 06 can reuse the tables for its dual-double suite. Leaf 05/03
// (orchestrator-preapproved fixture growth, 2026-11-29) adds voice_rejected:
// the ONLY scenario that scripts a server `error` event — a §9-quoted event
// (error.type/code/message/param) mapped to EventError in §11 — for the
// clone-voice loud-degrade gate; the 05/00T parity list stays untouched and
// error_close keeps its abrupt-CLOSE degradation.
//
// Naming: all helpers are fakeDS* (branch 02 shares this package under a
// different build tag). No production qwen symbols are referenced here —
// TestFakeDashScopeSelf is runnable while the adapter is still RED.
//
// Sync discipline: no sleeps-as-sync — every wait is a channel receive or a
// select with a failure deadline. -race clean by construction (all shared
// state under mutex/atomic).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Frozen wire constants — values verbatim from
// docs/research/qwen-omni-realtime-wire.md §12 (pins for C-O).
const (
	// §1/§Pins: endpoint path "…/api-ws/v1/realtime" with ?model= query
	fakeDSRealtimePath = "/api-ws/v1/realtime"
	// §Pins model row: "qwen3.8-omni-flash-realtime" (primary)
	fakeDSModelID = "qwen3.8-omni-flash-realtime"
	// §7/§Pins: ASR model "fixed to qwen3-asr-flash-realtime"
	fakeDSASRModel = "qwen3-asr-flash-realtime"
	// §Pins voice row: default voice "Tina"
	fakeDSVoice = "Tina"
	// Leaf 05/03: the scripted GOOD enrolled clone id (§10 voice-name shape
	// "qwen-omni-vc-<name>-voice-<ts>-<suffix>", the doc's own guanyu example
	// form) — the ONLY non-preset voice the voice_rejected scenario accepts, as
	// an operator-provisioned qwen-voice-enrollment enrollment would be.
	fakeDSEnrolledCloneVoice = "qwen-omni-vc-guanyu-voice-20250812105009984-838b"
	// §Pins/Q-O3: output pcm 24000 Hz default (16-bit, mono)
	fakeDSOutRate = 24000

	fakeDSEventWait     = 5 * time.Second
	fakeDSReconnectWait = 12 * time.Second
)

// Fixed deterministic ids for scripted server lines (never math/rand; the
// doc's own examples use event_/resp_/item_/call_ prefixes — kept, values
// are ours).
const (
	fakeDSEvCreated   = "event_fakeds-created"
	fakeDSEvUpdated   = "event_fakeds-updated"
	fakeDSSessID      = "sess_fakeds-1"
	fakeDSRespAudio   = "resp_fakeds-audio1"
	fakeDSItemAudio   = "item_fakeds-audio1"
	fakeDSItemUser    = "item_fakeds-user1"
	fakeDSRespTool    = "resp_fakeds-tool1"
	fakeDSItemTool    = "item_fakeds-tool1"
	fakeDSCallID      = "call_fakeds-1"
	fakeDSFuncName    = "get_current_weather"
	fakeDSFuncArgs    = `{"location": "Beijing"}`
	fakeDSFuncDeltaIn = ` {"location": "Beijing"}` // §8 delta example carries the leading space
	fakeDSUserText    = "how is the weather in Beijing"
)

// Scenario names (leaf 05/00T T1 tables; extensible for branch 06).
const (
	fakeDSScenarioSetupOK        = "setup_ok"
	fakeDSScenarioAudioOut       = "audio_out_stream"
	fakeDSScenarioVADTurn        = "vad_turn"
	fakeDSScenarioInterruptFlush = "interrupt_flush"
	fakeDSScenarioFunctionCall   = "function_call"
	fakeDSScenarioTranscription  = "transcription"
	fakeDSScenarioErrorClose     = "error_close"
	// Leaf 05/03 (preapproved fixture growth): a session.update whose
	// voice is NOT the preset is answered with the §9 vendor error event
	// (invalid-parameter class) instead of session.updated — the T2
	// loud-degrade script.
	fakeDSScenarioVoiceRejected = "voice_rejected"
)

// fakeDSScenarioNames is the full scenario table (T1 self-test asserts
// completeness/uniqueness; branch 06 extends).
var fakeDSScenarioNames = []string{
	fakeDSScenarioSetupOK,
	fakeDSScenarioAudioOut,
	fakeDSScenarioVADTurn,
	fakeDSScenarioInterruptFlush,
	fakeDSScenarioFunctionCall,
	fakeDSScenarioTranscription,
	fakeDSScenarioErrorClose,
	fakeDSScenarioVoiceRejected, // leaf 05/03 (preapproved growth)
}

// ---------------------------------------------------------------------------
// Server message line builders — every key below is quoted verbatim from
// docs/research/qwen-omni-realtime-wire.md. Nothing else may appear.
// ---------------------------------------------------------------------------

// fakeDSSessionObject is the §2 [server-events] session.created example
// payload body (3.8 Beijing default: interrupt_response true, create_response
// true, prefix_padding_ms 300; voice Tina; pcm in/out; ASR model fixed).
func fakeDSSessionObject() string {
	return `"session":{"input_audio_format":"pcm","input_audio_transcription":{"model":"` +
		fakeDSASRModel + `"},"id":"` + fakeDSSessID +
		`","object":"realtime.session","modalities":["text","audio"],"turn_detection":{"type":"server_vad","silence_duration_ms":800,"interrupt_response":true,"create_response":true,"threshold":0.5,"prefix_padding_ms":300},"model":"` +
		fakeDSModelID + `","voice":"` + fakeDSVoice + `","output_audio_format":"pcm"}`
}

// §2 [server-events] session.created example (keys verbatim).
func fakeDSSessionCreatedLine() string {
	return `{"event_id":"` + fakeDSEvCreated + `","type":"session.created",` + fakeDSSessionObject() + `}`
}

// §2 [client-events] §session.update: "it returns the complete updated
// session configuration in session.updated".
func fakeDSSessionUpdatedLine() string {
	return `{"event_id":"` + fakeDSEvUpdated + `","type":"session.updated",` + fakeDSSessionObject() + `}`
}

// §4 [server-events] response.audio.delta example keys (delta = base64 PCM).
func fakeDSAudioDeltaLine(pcm []byte) string {
	b64 := base64.StdEncoding.EncodeToString(pcm)
	return fmt.Sprintf(`{"event_id":"event_fakeds-a%d","type":"response.audio.delta","response_id":"%s","item_id":"%s","output_index":0,"content_index":0,"delta":"%s"}`,
		len(pcm), fakeDSRespAudio, fakeDSItemAudio, b64)
}

// §7 [server-events] response.audio_transcript.delta / .done: "delta — The
// incremental text." / "transcript — The full transcription text."
func fakeDSAssistantDeltaLine(text string) string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-atd","type":"response.audio_transcript.delta","response_id":"%s","item_id":"%s","output_index":0,"content_index":0,"delta":"%s"}`,
		fakeDSRespAudio, fakeDSItemAudio, text)
}

func fakeDSAssistantDoneLine(text string) string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-atdone","type":"response.audio_transcript.done","response_id":"%s","item_id":"%s","output_index":0,"content_index":0,"transcript":"%s"}`,
		fakeDSRespAudio, fakeDSItemAudio, text)
}

// §5 [ws-access] VAD-mode flow: "The server sends the input_audio_buffer.
// speech_started / .speech_stopped / .committed event" — the doc quotes the
// event NAMES only (no payload fields), so the fake emits the type key alone.
func fakeDSSpeechStartedLine() string { return `{"type":"input_audio_buffer.speech_started"}` }
func fakeDSSpeechStoppedLine() string { return `{"type":"input_audio_buffer.speech_stopped"}` }
func fakeDSCommittedLine() string     { return `{"type":"input_audio_buffer.committed"}` }

// §7 [server-events] conversation.item.input_audio_transcription.delta
// example keys: item_id, content_index, text, stash, language, emotion.
func fakeDSTranscriptionDeltaLine(itemID, text, stash string) string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-asrd","type":"conversation.item.input_audio_transcription.delta","item_id":"%s","content_index":0,"text":"%s","stash":"%s","language":"en","emotion":"neutral"}`,
		itemID, text, stash)
}

// §7 [server-events] conversation.item.input_audio_transcription.completed:
// field "transcript" — "The transcribed text."
func fakeDSTranscriptionCompletedLine(itemID, transcript string) string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-asrc","type":"conversation.item.input_audio_transcription.completed","item_id":"%s","content_index":0,"transcript":"%s"}`,
		itemID, transcript)
}

// §8 [server-events] response.function_call_arguments.delta example keys
// (call_id + incremental delta string).
func fakeDSFuncDeltaLine() string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-fcd","type":"response.function_call_arguments.delta","response_id":"%s","item_id":"%s","output_index":0,"call_id":"%s","delta":%s}`,
		fakeDSRespTool, fakeDSItemTool, fakeDSCallID, strconvQuote(fakeDSFuncDeltaIn))
}

// §8 [server-events] response.function_call_arguments.done: call_id, name,
// arguments ("Use the arguments from this event — not the concatenated
// delta results — to parse and call the local function.").
func fakeDSFuncDoneLine() string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-fcdone","type":"response.function_call_arguments.done","response_id":"%s","item_id":"%s","output_index":0,"call_id":"%s","name":"%s","arguments":%s}`,
		fakeDSRespTool, fakeDSItemTool, fakeDSCallID, fakeDSFuncName, strconvQuote(fakeDSFuncArgs))
}

// fakeDSVoiceRejectedLine is the §9 [server-events] error event the
// voice_rejected scenario scripts for a session.update whose voice is not a
// voice this fake has enrolled: error.type/code/message/param are the quoted
// §9 fields ("The parameter associated with the error, such as
// `session.modalities`" — param here names the voice field), and the message
// mirrors the invalid-parameter class the doc's own §2 error example shows
// ("Invalid modalities: ['audio']. …"). NO session.updated follows: a
// rejected update must never fake ready.
func fakeDSVoiceRejectedLine(voice string) string {
	return fmt.Sprintf(`{"event_id":"event_fakeds-err","type":"error","error":{"type":"invalid_request_error","code":"invalid_parameter","message":"Invalid voice: ['%s']. The voice must be a preset voice or a qwen-omni-vc-* voice enrolled for this model (target_model mismatch or unenrolled id).","param":"session.voice"}}`, voice)
}

// strconvQuote is a tiny json-string escaper for builders (deterministic
// inputs only).
func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// fakeDSTone is deterministic non-zero PCM (never math/rand).
func fakeDSTone(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 253)
	}
	return b
}

// ---------------------------------------------------------------------------
// Frozen client-message vocabulary (the parity gate of gates). Every key the
// adapter may send must appear here, quoted from the research doc; anything
// else is a fake/doc parity violation. Client event list per doc §9: the
// [client-events] full list is session.update, response.create,
// response.cancel, input_audio_buffer.append/.commit/.clear,
// input_image_buffer.append, conversation.item.create.
// ---------------------------------------------------------------------------

type fakeDSVocab struct {
	leaf bool
	obj  map[string]fakeDSVocab
	arr  *fakeDSVocab
}

func fakeDSLeafV() fakeDSVocab { return fakeDSVocab{leaf: true} }

func fakeDSObjV(keys map[string]fakeDSVocab) fakeDSVocab { return fakeDSVocab{obj: keys} }

func fakeDSArrV(elem fakeDSVocab) fakeDSVocab { return fakeDSVocab{arr: &elem} }

// §3 quoted input format fields (audio.input.format) — pcm/16000/s16le/
// channels/packing/channel_layout all quoted field rows.
var fakeDSFormatVocab = fakeDSObjV(map[string]fakeDSVocab{
	"type":           fakeDSLeafV(),
	"sample_rate":    fakeDSLeafV(),
	"sample_format":  fakeDSLeafV(),
	"channels":       fakeDSLeafV(),
	"packing":        fakeDSLeafV(),
	"channel_layout": fakeDSLeafV(),
})

// §4 quickstart output config: "output": {"voice":…, "format": {"type":
// "pcm", "sample_rate": 24000}}.
var fakeDSAudioVocab = fakeDSObjV(map[string]fakeDSVocab{
	"input": fakeDSObjV(map[string]fakeDSVocab{
		"format": fakeDSFormatVocab,
	}),
	"output": fakeDSObjV(map[string]fakeDSVocab{
		"voice":  fakeDSLeafV(),
		"format": fakeDSFormatVocab,
	}),
})

// §2/§5/§7/§8 quoted session.update.session field rows: modalities, voice,
// turn_detection (+ quoted tunables), audio, input_audio_transcription
// {model}, legacy input_audio_format, tools (§8: type/function{name,
// description,parameters}).
var fakeDSSessionUpdateVocab = fakeDSObjV(map[string]fakeDSVocab{
	"session": fakeDSObjV(map[string]fakeDSVocab{
		"modalities": fakeDSArrV(fakeDSLeafV()),
		"voice":      fakeDSLeafV(),
		"turn_detection": fakeDSObjV(map[string]fakeDSVocab{
			"type":                fakeDSLeafV(),
			"threshold":           fakeDSLeafV(),
			"silence_duration_ms": fakeDSLeafV(),
			"idle_timeout_ms":     fakeDSLeafV(),
		}),
		"audio": fakeDSAudioVocab,
		"input_audio_transcription": fakeDSObjV(map[string]fakeDSVocab{
			"model": fakeDSLeafV(),
		}),
		"input_audio_format": fakeDSLeafV(),
		"tools": fakeDSArrV(fakeDSObjV(map[string]fakeDSVocab{
			"type": fakeDSLeafV(),
			"function": fakeDSObjV(map[string]fakeDSVocab{
				"name":        fakeDSLeafV(),
				"description": fakeDSLeafV(),
				"parameters":  fakeDSLeafV(),
			}),
		})),
	}),
})

// §3 input_audio_buffer.append: field "audio" (base64).
var fakeDSAppendVocab = fakeDSObjV(map[string]fakeDSVocab{
	"audio": fakeDSLeafV(),
})

// §8 conversation.item.create example: item{id, type, call_id, output}.
var fakeDSItemCreateVocab = fakeDSObjV(map[string]fakeDSVocab{
	"item": fakeDSObjV(map[string]fakeDSVocab{
		"id":      fakeDSLeafV(),
		"type":    fakeDSLeafV(),
		"call_id": fakeDSLeafV(),
		"output":  fakeDSLeafV(),
	}),
})

// fakeDSEnvelopeVocab: the quoted client event names → their frozen shape.
// response.create/response.cancel/input_audio_buffer.commit/.clear are
// quoted by NAME only (no payload fields quoted) — enforced as envelope keys
// with leaf payloads.
var fakeDSEnvelopeVocab = map[string]fakeDSVocab{
	"session.update":            fakeDSSessionUpdateVocab,
	"input_audio_buffer.append": fakeDSAppendVocab,
	"conversation.item.create":  fakeDSItemCreateVocab,
	"response.create":           fakeDSLeafV(),
	"response.cancel":           fakeDSLeafV(),
	"input_audio_buffer.commit": fakeDSLeafV(),
	"input_audio_buffer.clear":  fakeDSLeafV(),
	"input_image_buffer.append": fakeDSLeafV(),
}

// fakeDSCheckVocab validates v against want; unknown keys are parity
// violations (leaf 05/00T self-verification checklist item 1).
func fakeDSCheckVocab(t *testing.T, where string, v any, want fakeDSVocab) {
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
			fakeDSCheckVocab(t, fmt.Sprintf("%s[%d]", where, i), el, *want.arr)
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
				t.Errorf("%s: key %q is NOT in the frozen qwen-omni-realtime vocabulary (parity rule violation)", where, k)
				continue
			}
			fakeDSCheckVocab(t, where+"."+k, kv, sub)
		}
	}
}

// fakeDSValidateClientMessage enforces the single-key envelope (the client
// message union is one event per message — every quoted example carries
// exactly "type" plus that event's payload) plus the frozen subtree
// vocabulary for the events whose fields the doc quotes.
func fakeDSValidateClientMessage(t *testing.T, where string, m map[string]any) {
	t.Helper()
	typ, _ := m["type"].(string)
	if typ == "" {
		t.Errorf("%s: client message missing \"type\" (every quoted client event carries type): keys %v", where, fakeDSKeysOf(m))
		return
	}
	if len(m) > 2 { // "type" + at most the event payload key
		t.Errorf("%s: top-level keys %v; quoted client events carry type + one payload key", where, fakeDSKeysOf(m))
		return
	}
	vocab, ok := fakeDSEnvelopeVocab[typ]
	if !ok {
		t.Errorf("%s: client event type %q is not in the frozen qwen client-event list (parity rule violation)", where, typ)
		return
	}
	for k, v := range m {
		if k == "type" {
			continue
		}
		if vocab.leaf {
			// Events quoted by NAME only (response.create/response.cancel/
			// commit/clear/image append) carry no quoted payload fields —
			// any extra key would be an invented shape.
			t.Errorf("%s: event %q carries payload key %q but the research doc quotes NO payload fields for it", where, typ, k)
			continue
		}
		sub, known := vocab.obj[k]
		if !known {
			t.Errorf("%s: payload key %q is NOT quoted for event %q in the frozen vocabulary (parity rule violation)", where, k, typ)
			continue
		}
		fakeDSCheckVocab(t, where+"."+k, v, sub)
	}
}

func fakeDSKeysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// fakeDSPath navigates a decoded JSON map ("a.b.c"); ok=false when any hop
// is missing.
func fakeDSPath(m map[string]any, path ...string) (any, bool) {
	var cur any = m
	for _, p := range path {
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
// fakeDSConn: one accepted server-side connection.
// ---------------------------------------------------------------------------

type fakeDSConn struct {
	srv   *fakeDSServer
	conn  *websocket.Conn
	path  string
	query url.Values
	auth  string // Authorization request header (handshake assert, §1)
	index int    // 1-based connection ordinal within the server

	writeMu sync.Mutex
	dropped atomic.Bool

	mu   sync.Mutex
	msgs []map[string]any // decoded client messages, in arrival order

	updateCh   chan map[string]any
	appendCh   chan map[string]any
	itemCh     chan map[string]any
	respCreate chan map[string]any
	cancelCh   chan map[string]any
	commitCh   chan map[string]any
	audioSeq   int // reader-goroutine-only: 1-based append count
}

func (c *fakeDSConn) sendLine(line string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), fakeDSEventWait)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, []byte(line))
}

// drop terminates the connection abruptly (error_close degradation: no
// vendor go_away/resumption exists on qwen — §9 — so failure is a bare drop).
func (c *fakeDSConn) drop() {
	if c.dropped.Swap(true) {
		return
	}
	_ = c.conn.Close(websocket.StatusInternalError, "fake dashscope drop")
}

func (c *fakeDSConn) record(m map[string]any) {
	c.mu.Lock()
	c.msgs = append(c.msgs, m)
	c.mu.Unlock()
}

func (c *fakeDSConn) push(ch chan map[string]any, m map[string]any) {
	select {
	case ch <- m:
	default: // buffer full: drop; tests await promptly (buffer 256)
	}
}

func (c *fakeDSConn) snapshot() (path string, query url.Values, auth string, msgs []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.path, c.query, c.auth, append([]map[string]any(nil), c.msgs...)
}

// await* block on the per-type notification channels (no sleeps).
func (c *fakeDSConn) awaitUpdate(t *testing.T) map[string]any {
	t.Helper()
	return fakeDSAwait(t, c.updateCh, fmt.Sprintf("fake dashscope conn %d: no session.update within", c.index))
}

func (c *fakeDSConn) awaitAppend(t *testing.T) map[string]any {
	t.Helper()
	return fakeDSAwait(t, c.appendCh, fmt.Sprintf("fake dashscope conn %d: no input_audio_buffer.append within", c.index))
}

func (c *fakeDSConn) awaitItemCreate(t *testing.T) map[string]any {
	t.Helper()
	return fakeDSAwait(t, c.itemCh, fmt.Sprintf("fake dashscope conn %d: no conversation.item.create within", c.index))
}

func (c *fakeDSConn) awaitResponseCreate(t *testing.T) map[string]any {
	t.Helper()
	return fakeDSAwait(t, c.respCreate, fmt.Sprintf("fake dashscope conn %d: no response.create within", c.index))
}

func (c *fakeDSConn) awaitCancel(t *testing.T) map[string]any {
	t.Helper()
	return fakeDSAwait(t, c.cancelCh, fmt.Sprintf("fake dashscope conn %d: no response.cancel within", c.index))
}

func fakeDSAwait(t *testing.T, ch chan map[string]any, what string) map[string]any {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(fakeDSEventWait):
		t.Fatalf("%s %s", what, fakeDSEventWait)
		return nil
	}
}

// cancelCount reports how many response.cancel events this connection saw
// (barge-in sends EXACTLY one, §6 adapter recipe).
func (c *fakeDSConn) cancelCount() int {
	n := 0
	_, _, _, msgs := c.snapshot()
	for _, m := range msgs {
		if v, _ := m["type"].(string); v == "response.cancel" {
			n++
		}
	}
	return n
}

// validateAll runs the frozen-vocabulary validator over every client message
// this connection recorded (the 00T reviewer spot-check, mechanized).
func (c *fakeDSConn) validateAll(t *testing.T) {
	t.Helper()
	_, _, _, msgs := c.snapshot()
	for i, m := range msgs {
		fakeDSValidateClientMessage(t, fmt.Sprintf("conn%d.msg%d", c.index, i), m)
	}
}

// ---------------------------------------------------------------------------
// fakeDSServer: httptest WS endpoint speaking the frozen wire contract.
// ---------------------------------------------------------------------------

// fakeDSBehavior is the per-connection script.
type fakeDSBehavior struct {
	// refuseDialsAfter: dials beyond this ordinal are refused with HTTP 401
	// (handshake failure surface, §9: "When a handshake fails, verify the
	// domain name, region, workspace, API Key…") — exercises the adapter's
	// bounded reconnect budget.
	refuseDialsAfter int
	// onAppend runs per client input_audio_buffer.append (seq is 1-based).
	onAppend func(fc *fakeDSConn, seq int)
	// onUpdate runs per client session.update AFTER the scenario's default
	// handling has run (leaf 05/03 fixture growth; the fakeDSBehavior
	// growth is orchestrator-preapproved). The default handling pushed the
	// update onto updateCh and answered it with session.updated; onUpdate
	// may send ADDITIONAL server lines (the voice_rejected scenario uses
	// it to script the §9 vendor error event instead of a default
	// session.updated — see its case comment).
	onUpdate func(fc *fakeDSConn, m map[string]any)
}

type fakeDSServer struct {
	t        *testing.T
	srv      *httptest.Server
	scenario string
	// refuseAfter: server-level dial budget (dials beyond it get a handshake
	// failure), seeded from the scenario's first-connection behavior.
	refuseAfter int

	mu    sync.Mutex
	conns []*fakeDSConn
	dials int

	acceptCh chan struct{}
	dialCh   chan struct{}
}

// newFakeDashScope starts the fake server running the named scenario.
func newFakeDashScope(t *testing.T, scenario string) *fakeDSServer {
	t.Helper()
	f := &fakeDSServer{
		t:        t,
		scenario: scenario,
		acceptCh: make(chan struct{}, 64),
		dialCh:   make(chan struct{}, 64),
	}
	// Server-level refusal policy comes from the scenario (index 0 probe).
	f.refuseAfter = fakeDSScenarioBehavior(scenario).refuseDialsAfter
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

// baseURL is the ws:// dial URL composed onto the frozen realtime path +
// model query (the C-O2 omni_base_url semantics: "the full workspace WSS URL
// including ?model=<model>").
func (f *fakeDSServer) baseURL() string {
	return strings.Replace(f.srv.URL, "http", "ws", 1) + fakeDSRealtimePath + "?model=" + fakeDSModelID
}

func (f *fakeDSServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.dials++
	refuse := f.refuseAfter > 0 && f.dials > f.refuseAfter
	f.mu.Unlock()
	f.notify(f.dialCh)
	if refuse {
		http.Error(w, "401 fake dashscope handshake failure", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	fc := &fakeDSConn{
		srv:        f,
		conn:       conn,
		path:       r.URL.Path,
		query:      r.URL.Query(),
		auth:       r.Header.Get("Authorization"),
		updateCh:   make(chan map[string]any, 256),
		appendCh:   make(chan map[string]any, 256),
		itemCh:     make(chan map[string]any, 256),
		respCreate: make(chan map[string]any, 256),
		cancelCh:   make(chan map[string]any, 256),
		commitCh:   make(chan map[string]any, 256),
	}
	f.mu.Lock()
	f.conns = append(f.conns, fc)
	fc.index = len(f.conns)
	f.mu.Unlock()
	f.notify(f.acceptCh)
	f.serveConn(fc)
}

func (f *fakeDSServer) notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (f *fakeDSServer) serveConn(fc *fakeDSConn) {
	defer func() {
		_ = fc.conn.Close(websocket.StatusNormalClosure, "fake dashscope done")
	}()
	behavior := fakeDSScenarioBehavior(f.scenario)
	// §2 session flow: the server opens with session.created; the client
	// sends session.update and waits for session.updated before input.
	_ = fc.sendLine(fakeDSSessionCreatedLine())
	for {
		ctx, cancel := context.WithTimeout(context.Background(), fakeDSReconnectWait)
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
		fc.record(m)
		switch typ, _ := m["type"].(string); typ {
		case "session.update":
			fc.push(fc.updateCh, m)
			if f.scenario == fakeDSScenarioErrorClose {
				// Brief T2: "Given fake closes on session.update" — the
				// degradation path is an abrupt close, never a scripted
				// error event (addendum parity list).
				fc.drop()
				return
			}
			rejected := f.scenario == fakeDSScenarioVoiceRejected
			if !rejected {
				_ = fc.sendLine(fakeDSSessionUpdatedLine())
			}
			// Leaf 05/03 voice_rejected (preapproved fixture growth): the
			// onUpdate hook scripts the §9 error event INSTEAD of the
			// default session.updated (it re-sends session.updated itself
			// when the update's voice is acceptable).
			if behavior.onUpdate != nil {
				behavior.onUpdate(fc, m)
			}
		case "input_audio_buffer.append":
			fc.push(fc.appendCh, m)
			fc.audioSeq++
			if behavior.onAppend != nil {
				behavior.onAppend(fc, fc.audioSeq)
			}
		case "conversation.item.create":
			fc.push(fc.itemCh, m)
		case "response.create":
			fc.push(fc.respCreate, m)
		case "response.cancel":
			fc.push(fc.cancelCh, m)
		case "input_audio_buffer.commit", "input_audio_buffer.clear":
			fc.push(fc.commitCh, m)
		}
	}
}

// connAt returns the 1-indexed accepted connection, waiting for it to exist.
// (leaf 04 fixture clamp: i <= 0 addresses the FIRST connection — the
// qwen_omni_clone_test.go legacy pin calls connAt(t, 0); without this the
// helper indexes conns[-1] and panics the whole package binary.)
func (f *fakeDSServer) connAt(t *testing.T, i int) *fakeDSConn {
	t.Helper()
	if i < 1 {
		i = 1
	}
	deadline := time.Now().Add(fakeDSEventWait)
	for {
		f.mu.Lock()
		n := len(f.conns)
		var fc *fakeDSConn
		if n >= i {
			fc = f.conns[i-1]
		}
		f.mu.Unlock()
		if fc != nil {
			return fc
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake dashscope: only %d connections accepted, wanted connection #%d", n, i)
			return nil
		}
		select {
		case <-f.acceptCh:
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// validateHandshake asserts the §1 transport facts: Authorization Bearer
// header, the frozen realtime path, and the model query parameter.
func (f *fakeDSServer) validateHandshake(t *testing.T, fc *fakeDSConn) {
	t.Helper()
	path, query, auth, _ := fc.snapshot()
	if !strings.HasPrefix(auth, "Bearer ") {
		t.Errorf("handshake Authorization = %q, want the frozen Bearer form (§1: \"Authorization: Bearer …\")", auth)
	}
	if path != fakeDSRealtimePath {
		t.Errorf("handshake path = %q, want the frozen %q (§1)", path, fakeDSRealtimePath)
	}
	if got := query.Get("model"); got != fakeDSModelID {
		t.Errorf("handshake ?model= = %q, want the frozen %q (§1)", got, fakeDSModelID)
	}
}

// fakeDSScenarioBehavior maps a scenario name to its script (T1: the
// scripted scenario tables).
func fakeDSScenarioBehavior(scenario string) fakeDSBehavior {
	switch scenario {
	case fakeDSScenarioSetupOK:
		return fakeDSBehavior{}

	case fakeDSScenarioAudioOut:
		// Q-O3: base64 PCM via response.audio.delta; three chunks then the
		// scripted stream simply ends (no response.audio.done: not in the
		// addendum parity list).
		return fakeDSBehavior{onAppend: func(fc *fakeDSConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeDSAudioDeltaLine(fakeDSTone(960)))
			_ = fc.sendLine(fakeDSAssistantDeltaLine("The"))
			_ = fc.sendLine(fakeDSAudioDeltaLine(fakeDSTone(960)))
			_ = fc.sendLine(fakeDSAudioDeltaLine(fakeDSTone(960)))
			_ = fc.sendLine(fakeDSAssistantDoneLine("The weather in Beijing is 4 degrees."))
		}}

	case fakeDSScenarioVADTurn:
		// §5 VAD-mode order: speech_started → (transcription delta while
		// speaking) → speech_stopped → committed → transcription completed.
		return fakeDSBehavior{onAppend: func(fc *fakeDSConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeDSSpeechStartedLine())
			_ = fc.sendLine(fakeDSTranscriptionDeltaLine(fakeDSItemUser, "how is the", " weather in Beijing"))
			_ = fc.sendLine(fakeDSSpeechStoppedLine())
			_ = fc.sendLine(fakeDSCommittedLine())
			_ = fc.sendLine(fakeDSTranscriptionCompletedLine(fakeDSItemUser, fakeDSUserText))
		}}

	case fakeDSScenarioInterruptFlush:
		// §6: a response is ACTIVE (audio deltas delivered), then the user
		// barges in (speech_started). The adapter's frozen recipe: flush
		// playback, send response.cancel, emit interrupted. The fake sends
		// NO further audio — pending output must stay stopped.
		return fakeDSBehavior{onAppend: func(fc *fakeDSConn, seq int) {
			switch seq {
			case 1:
				_ = fc.sendLine(fakeDSAudioDeltaLine(fakeDSTone(480)))
				_ = fc.sendLine(fakeDSAudioDeltaLine(fakeDSTone(480)))
			case 2:
				_ = fc.sendLine(fakeDSSpeechStartedLine())
			}
		}}

	case fakeDSScenarioFunctionCall:
		// §8: arguments stream as delta, complete in done.
		return fakeDSBehavior{onAppend: func(fc *fakeDSConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeDSFuncDeltaLine())
			_ = fc.sendLine(fakeDSFuncDoneLine())
		}}

	case fakeDSScenarioTranscription:
		// Q-O4: delta previews (text confirmed + stash draft) then the
		// completed final transcript.
		return fakeDSBehavior{onAppend: func(fc *fakeDSConn, seq int) {
			if seq != 1 {
				return
			}
			_ = fc.sendLine(fakeDSTranscriptionDeltaLine(fakeDSItemUser, "", "How is the weather today?"))
			_ = fc.sendLine(fakeDSTranscriptionDeltaLine(fakeDSItemUser, "How is the weather", " today?"))
			_ = fc.sendLine(fakeDSTranscriptionCompletedLine(fakeDSItemUser, "How is the weather today?"))
		}}

	case fakeDSScenarioErrorClose:
		// Accept the first connection only; drop it on session.update;
		// refuse every redial — the adapter's reconnect budget must exhaust
		// into EventClosed, never loop forever.
		return fakeDSBehavior{refuseDialsAfter: 1}

	case fakeDSScenarioVoiceRejected:
		// Leaf 05/03 T2 (preapproved growth): any session.update whose
		// voice is NOT the preset "Tina" (i.e. an enrolled clone id that
		// this fake treats as unenrolled unless it is the scripted good
		// clone) is answered with the §9 vendor `error` event — the
		// invalid-parameter class the doc's own §2 example shows for an
		// invalid session field ("Invalid modalities: …") — with
		// error.param pointing at the voice field. session.updated is
		// deliberately NOT sent: a rejected update must never fake ready.
		return fakeDSBehavior{onUpdate: func(fc *fakeDSConn, m map[string]any) {
			// The frozen §2/§4 output config nests the voice at
			// session.audio.output.voice (the adapter's builder and the
			// fakeDSAudioVocab subtree agree).
			v, vok := fakeDSPath(m, "session", "audio", "output", "voice")
			if !vok {
				v = ""
			}
			vs, _ := v.(string)
			if vs == "" || vs == fakeDSVoice || vs == fakeDSEnrolledCloneVoice {
				_ = fc.sendLine(fakeDSSessionUpdatedLine())
				return
			}
			_ = fc.sendLine(fakeDSVoiceRejectedLine(vs))
		}}
	}
	return fakeDSBehavior{}
}

// ---------------------------------------------------------------------------
// T1: TestFakeDashScopeSelf — the fake against a raw WS client. Uses NO
// production qwen symbols, so it is GREEN today and stays GREEN through the
// impl leaves; -race clean.
// ---------------------------------------------------------------------------

// fakeDSSelfDial dials the fake with a raw websocket client (no adapter).
func fakeDSSelfDial(t *testing.T, f *fakeDSServer) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fakeDSEventWait)
	defer cancel()
	c, _, err := websocket.Dial(ctx, f.baseURL(), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer fake-dashscope-self-test-key"}},
	})
	if err != nil {
		t.Fatalf("dial fake dashscope: %v", err)
	}
	t.Cleanup(func() { _ = c.Close(websocket.StatusNormalClosure, "") })
	return c
}

// fakeDSSelfSend writes one client line and validates it against the frozen
// vocabulary before sending.
func fakeDSSelfSend(t *testing.T, c *websocket.Conn, line string) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("decode own message %s: %v", line, err)
	}
	fakeDSValidateClientMessage(t, "self", m)
	ctx, cancel := context.WithTimeout(context.Background(), fakeDSEventWait)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(line)); err != nil {
		t.Fatalf("write %s: %v", line, err)
	}
}

// fakeDSSelfRead reads the next server text line (failure deadline, no
// sleep).
func fakeDSSelfRead(t *testing.T, c *websocket.Conn) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), fakeDSEventWait)
	defer cancel()
	mt, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read fake dashscope: %v", err)
	}
	if mt != websocket.MessageText {
		t.Fatalf("read fake dashscope: got non-text frame type %d", mt)
	}
	return string(data)
}

// fakeDSSelfUpdate is the §2 verbatim session.update example (3.8).
const fakeDSSelfUpdate = `{"type":"session.update","session":{"modalities":["text","audio"],"voice":"Tina","turn_detection":{"type":"server_vad"}}}`

// fakeDSSelfAppend is the §3 verbatim input_audio_buffer.append shape.
const fakeDSSelfAppend = `{"type":"input_audio_buffer.append","audio":"UklGRg=="}`

func TestFakeDashScopeSelf(t *testing.T) {
	t.Run("scenario_table_complete", func(t *testing.T) {
		seen := map[string]bool{}
		for _, name := range fakeDSScenarioNames {
			if name == "" || seen[name] {
				t.Fatalf("scenario table has an empty/duplicate name: %q", name)
			}
			seen[name] = true
		}
		for _, want := range []string{
			fakeDSScenarioSetupOK, fakeDSScenarioAudioOut, fakeDSScenarioVADTurn,
			fakeDSScenarioInterruptFlush, fakeDSScenarioFunctionCall,
			fakeDSScenarioTranscription, fakeDSScenarioErrorClose,
		} {
			if !seen[want] {
				t.Errorf("scenario %q missing from the table (00T T1)", want)
			}
		}
	})

	t.Run("handshake_and_session_flow", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioSetupOK)
		c := fakeDSSelfDial(t, f)
		// First server line MUST be session.created (§2 flow: send
		// session.update only after receiving session.created).
		first := fakeDSSelfRead(t, c)
		var created map[string]any
		if err := json.Unmarshal([]byte(first), &created); err != nil {
			t.Fatalf("decode session.created: %v", err)
		}
		if typ, _ := created["type"].(string); typ != "session.created" {
			t.Errorf("first server line type = %q, want \"session.created\"", typ)
		}
		if _, ok := fakeDSPath(created, "session", "turn_detection", "interrupt_response"); !ok {
			t.Errorf("session.created missing session.turn_detection.interrupt_response (§2 default example)")
		}
		// Client: session.update → session.updated.
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		if got := fakeDSSelfRead(t, c); got != fakeDSSessionUpdatedLine() {
			t.Errorf("session.updated line = %s, want the frozen shape", got)
		}
		fc := f.connAt(t, 1)
		f.validateHandshake(t, fc)
		fc.awaitUpdate(t)
		fc.validateAll(t)
	})

	t.Run("vad_turn_exact_lines", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioVADTurn)
		c := fakeDSSelfDial(t, f)
		_ = fakeDSSelfRead(t, c) // session.created
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		_ = fakeDSSelfRead(t, c) // session.updated
		// Independent inline literals (NOT the builders) so a builder typo
		// cannot self-confirm. Event names per the §5 VAD flow.
		fakeDSSelfSend(t, c, fakeDSSelfAppend)
		want := []string{
			`{"type":"input_audio_buffer.speech_started"}`,
			`{"event_id":"event_fakeds-asrd","type":"conversation.item.input_audio_transcription.delta","item_id":"item_fakeds-user1","content_index":0,"text":"how is the","stash":" weather in Beijing","language":"en","emotion":"neutral"}`,
			`{"type":"input_audio_buffer.speech_stopped"}`,
			`{"type":"input_audio_buffer.committed"}`,
			`{"event_id":"event_fakeds-asrc","type":"conversation.item.input_audio_transcription.completed","item_id":"item_fakeds-user1","content_index":0,"transcript":"how is the weather in Beijing"}`,
		}
		for i, line := range want {
			if got := fakeDSSelfRead(t, c); got != line {
				t.Errorf("vad_turn line %d = %s, want %s", i, got, line)
			}
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("audio_out_stream", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioAudioOut)
		c := fakeDSSelfDial(t, f)
		_ = fakeDSSelfRead(t, c) // session.created
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		_ = fakeDSSelfRead(t, c) // session.updated
		fakeDSSelfSend(t, c, fakeDSSelfAppend)
		for i := 0; i < 5; i++ {
			var m map[string]any
			if err := json.Unmarshal([]byte(fakeDSSelfRead(t, c)), &m); err != nil {
				t.Fatalf("decode server line %d: %v", i, err)
			}
			typ, _ := m["type"].(string)
			switch typ {
			case "response.audio.delta":
				delta, ok := fakeDSPath(m, "delta")
				if !ok || delta == "" {
					t.Fatalf("audio line %d missing delta (§4: \"delta — Incremental audio data, Base64-encoded\")", i)
				}
				b64, err := base64.StdEncoding.DecodeString(delta.(string))
				if err != nil || len(b64) != 960 {
					t.Errorf("audio delta %d decodes to %d bytes (err %v), want 960", i, len(b64), err)
				}
			case "response.audio_transcript.delta":
				if d, _ := fakeDSPath(m, "delta"); d != "The" {
					t.Errorf("assistant delta %d = %v, want \"The\" (§7: \"delta — The incremental text.\")", i, d)
				}
			case "response.audio_transcript.done":
				if tr, _ := fakeDSPath(m, "transcript"); tr != "The weather in Beijing is 4 degrees." {
					t.Errorf("assistant transcript %d = %v, want the full text (§7: \"transcript — The full transcription text.\")", i, tr)
				}
			default:
				t.Errorf("audio_out line %d type = %q, want response.audio.delta/.audio_transcript.delta/.audio_transcript.done", i, typ)
			}
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("interrupt_script", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioInterruptFlush)
		c := fakeDSSelfDial(t, f)
		_ = fakeDSSelfRead(t, c) // session.created
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		_ = fakeDSSelfRead(t, c) // session.updated
		// seq 1: the response activates with two audio deltas.
		fakeDSSelfSend(t, c, fakeDSSelfAppend)
		for i := 0; i < 2; i++ {
			if got := fakeDSSelfRead(t, c); !strings.Contains(got, `"response.audio.delta"`) {
				t.Errorf("pre-interrupt line %d = %s, want a response.audio.delta", i, got)
			}
		}
		// seq 2: barge-in — the speech_started line, and the fake sends
		// NOTHING else (pending output stays stopped).
		fakeDSSelfSend(t, c, fakeDSSelfAppend)
		if got := fakeDSSelfRead(t, c); got != `{"type":"input_audio_buffer.speech_started"}` {
			t.Errorf("barge-in line = %s, want the frozen speech_started shape", got)
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("function_call_lines", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioFunctionCall)
		c := fakeDSSelfDial(t, f)
		_ = fakeDSSelfRead(t, c) // session.created
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		_ = fakeDSSelfRead(t, c) // session.updated
		fakeDSSelfSend(t, c, fakeDSSelfAppend)
		want := []string{
			`{"event_id":"event_fakeds-fcd","type":"response.function_call_arguments.delta","response_id":"resp_fakeds-tool1","item_id":"item_fakeds-tool1","output_index":0,"call_id":"call_fakeds-1","delta":" {\"location\": \"Beijing\"}"}`,
			`{"event_id":"event_fakeds-fcdone","type":"response.function_call_arguments.done","response_id":"resp_fakeds-tool1","item_id":"item_fakeds-tool1","output_index":0,"call_id":"call_fakeds-1","name":"get_current_weather","arguments":"{\"location\": \"Beijing\"}"}`,
		}
		for i, line := range want {
			if got := fakeDSSelfRead(t, c); got != line {
				t.Errorf("function_call line %d = %s, want %s", i, got, line)
			}
		}
		// The frozen result round-trip: conversation.item.create
		// (function_call_output) then response.create (§8 flow).
		result := `{"type":"conversation.item.create","item":{"id":"item_fakeds-out1","type":"function_call_output","call_id":"call_fakeds-1","output":"4/-4C haze to clear"}}`
		fakeDSSelfSend(t, c, result)
		fakeDSSelfSend(t, c, `{"type":"response.create"}`)
		fc := f.connAt(t, 1)
		if _, ok := fakeDSPath(fc.awaitItemCreate(t), "item", "call_id"); !ok {
			t.Errorf("fake did not record the function_call_output item")
		}
		fc.awaitResponseCreate(t)
		fc.validateAll(t)
	})

	t.Run("transcription_lines", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioTranscription)
		c := fakeDSSelfDial(t, f)
		_ = fakeDSSelfRead(t, c) // session.created
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		_ = fakeDSSelfRead(t, c) // session.updated
		fakeDSSelfSend(t, c, fakeDSSelfAppend)
		want := []string{
			`{"event_id":"event_fakeds-asrd","type":"conversation.item.input_audio_transcription.delta","item_id":"item_fakeds-user1","content_index":0,"text":"","stash":"How is the weather today?","language":"en","emotion":"neutral"}`,
			`{"event_id":"event_fakeds-asrd","type":"conversation.item.input_audio_transcription.delta","item_id":"item_fakeds-user1","content_index":0,"text":"How is the weather","stash":" today?","language":"en","emotion":"neutral"}`,
			`{"event_id":"event_fakeds-asrc","type":"conversation.item.input_audio_transcription.completed","item_id":"item_fakeds-user1","content_index":0,"transcript":"How is the weather today?"}`,
		}
		for i, line := range want {
			if got := fakeDSSelfRead(t, c); got != line {
				t.Errorf("transcription line %d = %s, want %s", i, got, line)
			}
		}
		f.connAt(t, 1).validateAll(t)
	})

	t.Run("error_close_and_refusal", func(t *testing.T) {
		f := newFakeDashScope(t, fakeDSScenarioErrorClose)
		c := fakeDSSelfDial(t, f)
		_ = fakeDSSelfRead(t, c) // session.created
		// The drop lands ON session.update (brief T2).
		fakeDSSelfSend(t, c, fakeDSSelfUpdate)
		ctx, cancel := context.WithTimeout(context.Background(), fakeDSEventWait)
		defer cancel()
		if _, _, err := c.Read(ctx); err == nil {
			t.Fatal("error_close scenario did not drop the connection on session.update")
		}
		// Redials beyond the scenario's budget fail the handshake (§9).
		if _, _, err := func() (*websocket.Conn, *http.Response, error) {
			dctx, dcancel := context.WithTimeout(context.Background(), fakeDSEventWait)
			defer dcancel()
			return websocket.Dial(dctx, f.baseURL(), &websocket.DialOptions{
				HTTPHeader: http.Header{"Authorization": []string{"Bearer fake-dashscope-self-test-key"}},
			})
		}(); err == nil {
			t.Fatal("redial past refuseDialsAfter was accepted, want a handshake failure")
		}
		f.connAt(t, 1).validateAll(t)
	})
}
