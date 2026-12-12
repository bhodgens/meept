//go:build e2e

// fake Live WS serving half (suite-local copy of branch 02's fixture
// shape; addendum 2: COPY allowed, DIVERGENCE not). Each accepted
// connection answers setup with setupComplete, validates nothing beyond
// decode, records every client message, and drives its scenario script.
//
// Self-parity rule (orchestrator Notes): on scenario failure the first
// suspect is the fake, so the test failures below dump the fake's tx/rx
// (t.Logf of recorded client messages + sent lines) before blaming the
// leg.

package voiceomni

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type omniLiveBehavior struct {
	// afterSetup runs once right after setupComplete is answered: the
	// proactive-script lane (a scenario that does not need client audio
	// can push its whole user turn here).
	afterSetup func(fc *omniLiveConn)
	// onAudio runs per client realtimeInput audio frame (seq 1-based).
	onAudio func(fc *omniLiveConn, seq int)
}

type omniLiveServer struct {
	t        *testing.T
	srv      *httptest.Server
	scenario string
	// vendor selects the wire framing the fake speaks. ""/gemini is the
	// frozen Gemini Live shape; "qwen" is the frozen DashScope Realtime
	// shape. Both drive the SAME C-O1 semantic scenario (dual-adapter
	// parity probes protocol agnosticism, not identical wire bytes).
	vendor string

	mu       sync.Mutex
	conns    []*omniLiveConn
	acceptCh chan struct{}

	// interruptGate, when non-nil, holds the proactive barge-in script
	// for omniLiveScenarioInterruptFu until the test has dialed the
	// call's ev lane. The clear lane is LIVE-ONLY: ClientEventServer.Emit
	// drops the event when no client is attached (client_events.go), and
	// the emit is one-shot per latch. On a fast runner the afterSetup
	// interrupt used to land before the test attached, so the clear was
	// emitted-and-discarded and the ev read timed out. Sending on this
	// channel releases the script after the ev client is attached — the
	// production ordering (the CLI dials ev_path right after open).
	interruptGate chan struct{}

	// dieGate, when non-nil, holds the die_on_audio teardown until the
	// test releases it (the same live-only discipline as interruptGate:
	// the S11 kill must not land while the setup handshake or the
	// afterSetup script is still in flight — a close racing
	// sendSetupComplete surfaces client-side as a confusing
	// MessageTooBig close-frame error instead of the terminal
	// EventClosed the scenario pins). The kill closes the conn AND the
	// listener: a wire break the fake keeps accepting on is just a T3
	// reconnect (C-O8 transparency — no EventClosed, no degrade), a
	// dial that FAILS spends the reconnect budget and surrenders.
	dieGate chan struct{}
}

type omniLiveConn struct {
	srv   *omniLiveServer
	conn  *websocket.Conn
	path  string
	index int // 1-based connection ordinal within the server

	writeMu sync.Mutex

	mu   sync.Mutex
	msgs []map[string]any // decoded client messages, in arrival order
	sent []string         // server -> client lines, in order (parity dump)

	setupCh   chan map[string]any
	audioCh   chan map[string]any
	contentCh chan map[string]any
	toolCh    chan map[string]any

	audioSeq int // reader-goroutine-only: 1-based realtimeInput audio count
}

func (c *omniLiveConn) sendLine(line string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	c.sent = append(c.sent, line)
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), omniEventWait)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, []byte(line))
}

func (c *omniLiveConn) record(m map[string]any) {
	c.mu.Lock()
	c.msgs = append(c.msgs, m)
	c.mu.Unlock()
}

func (c *omniLiveConn) push(ch chan map[string]any, m map[string]any) {
	select {
	case ch <- m:
	default: // buffer full: drop; tests await promptly (buffer 256)
	}
}

// snapshot returns (path, msgs, sent) for parity dumps.
func (c *omniLiveConn) snapshot() (string, []map[string]any, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.path, append([]map[string]any(nil), c.msgs...), append([]string(nil), c.sent...)
}

func (c *omniLiveConn) awaitSetup(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.setupCh:
		return m
	case <-time.After(omniEventWait):
		t.Fatalf("fake Live conn %d: no setup message within %s", c.index, omniEventWait)
		return nil
	}
}

// awaitAudio waits for the next model audio chunk (06/01 S4 barge-in
// driver consumes it; unused until that leaf fills the scenario body).
//
//lint:ignore U1000 consumed by 06/01 S4 barge-in driver
func (c *omniLiveConn) awaitAudio(
	t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.audioCh:
		return m
	case <-time.After(omniEventWait):
		t.Fatalf("fake Live conn %d: no realtimeInput audio within %s", c.index, omniEventWait)
		return nil
	}
}

// awaitClientContent awaits the inject-shaped clientContent append the
// child sends for a paraphrase director reply (S2/S3 fake-side receipt).
func (c *omniLiveConn) awaitClientContent(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.contentCh:
		return m
	case <-time.After(omniEventWait):
		_, msgs, sent := c.snapshot()
		t.Fatalf("fake Live conn %d: no clientContent within %s (parity dump msgs=%v sent=%v)",
			c.index, omniEventWait, msgs, sent)
		return nil
	}
}

// awaitToolResponse awaits the tool_response the daemon feeds back after
// executing a hosted ToolCall (S7 vendor round-trip).
func (c *omniLiveConn) awaitToolResponse(t *testing.T) map[string]any {
	t.Helper()
	select {
	case m := <-c.toolCh:
		return m
	case <-time.After(omniEventWait):
		_, msgs, sent := c.snapshot()
		t.Fatalf("fake Live conn %d: no toolResponse within %s (parity dump msgs=%v sent=%v)",
			c.index, omniEventWait, msgs, sent)
		return nil
	}
}

// awaitAudioSeq waits until the connection has received at least n
// realtimeInput audio frames (mic flow liveness, bounded).
//
//lint:ignore U1000 consumed by 06/01 S4 barge-in driver
func (c *omniLiveConn) awaitAudioSeq(
	t *testing.T, n int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		got := c.audioSeq
		c.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fake Live conn %d: only %d/%d audio frames within %s", c.index, c.audioSeq, n, within)
}

// jsonUnmarshalMap decodes one fake-client message into a map (the
// fakelive suite copy of the read loop's decode step).
func jsonUnmarshalMap(data []byte, m *map[string]any) error {
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*m = v
	return nil
}

func omniLiveHasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

// newOmniLiveServer starts the fake Gemini Live double on an ephemeral
// loopback port running the named scenario (frozen scenario names +
// tables copied from branch 02; addendum 2).
func newOmniLiveServer(t *testing.T, scenario string) *omniLiveServer {
	return newOmniLiveServerVendor(t, scenario, "gemini")
}

// newOmniLiveServerVendor is the protocol-parity double: the same named
// scenario driven through the named vendor's frozen wire framing. "qwen"
// speaks DashScope Realtime frames (session.created/session.updated,
// input_audio_buffer.*, conversation.item.input_audio_transcription.*)
// so the child's qwen adapter reaches the SAME C-O1 semantic sequence the
// gemini adapter sees. This is the fixture half of the S6 dual-boot fix:
// the parity row must exercise BOTH adapters, not run Gemini framing at
// a qwen adapter that only recognizes `type`-tagged DashScope events.
func newOmniLiveServerVendor(t *testing.T, scenario, vendor string) *omniLiveServer {
	t.Helper()
	f := &omniLiveServer{
		t:        t,
		scenario: scenario,
		vendor:   vendor,
		acceptCh: make(chan struct{}, 64),
	}
	// Arm the barge-in gate BEFORE the listener starts: the scenario's
	// afterSetup script reads it from the serve goroutine. Allocating it
	// here (rather than after construction) keeps that read race-free.
	if scenario == omniLiveScenarioInterruptFu {
		f.interruptGate = make(chan struct{})
	}
	// dieGate, when non-nil, arms the die_on_audio scenario (mirrors the
	// interruptGate pre-listener arming: the afterSetup script reads it
	// from the serve goroutine, so allocating here keeps that read
	// race-free).
	if scenario == omniLiveScenarioDieOnAudio {
		f.dieGate = make(chan struct{})
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// baseURL is the ws:// dial base (the C-O2 omni_base_url overlay
// carries it; the real adapter composes the frozen Bidi path on).
func (f *omniLiveServer) baseURL() string {
	return strings.Replace(f.srv.URL, "http", "ws", 1)
}

// connCount snapshots the accepted-connection count.
func (f *omniLiveServer) connCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.conns)
}

// awaitConns waits until at least n connections were accepted.
func (f *omniLiveServer) awaitConns(t *testing.T, n int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if f.connCount() >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fake Live: only %d/%d connections accepted within %s (scenario %s)", f.connCount(), n, within, f.scenario)
}

func (f *omniLiveServer) serve(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	// H13 raised the setup message's ceiling: the client's setup carries
	// the employee's FULL filtered tool-declaration set (real JSON
	// Schemas, tools_allowed "*" in the harness employee), which blows
	// past coder/websocket's 32768-byte default read limit. Without this
	// the fake answers every dial with a 1009 close frame and the child
	// leg falls back to cascade ("read limited at 32769 bytes") — the
	// whole suite cascade-falls. 16 MB mirrors jargo wsutil's
	// DefaultReadLimit (the production dial posture for the OTHER vendor
	// lanes); a test double must never be the size bottleneck.
	conn.SetReadLimit(16 << 20)
	f.mu.Lock()
	fc := &omniLiveConn{
		srv:       f,
		conn:      conn,
		path:      r.URL.Path,
		index:     len(f.conns) + 1,
		setupCh:   make(chan map[string]any, 256),
		audioCh:   make(chan map[string]any, 256),
		contentCh: make(chan map[string]any, 256),
		toolCh:    make(chan map[string]any, 256),
	}
	f.conns = append(f.conns, fc)
	f.mu.Unlock()
	f.notify(f.acceptCh)
	f.serveConn(fc)
}

func (f *omniLiveServer) notify(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (f *omniLiveServer) serveConn(fc *omniLiveConn) {
	defer func() {
		_ = fc.conn.Close(websocket.StatusNormalClosure, "fake omni-live done") //nolint:errcheck // teardown
	}()
	behavior := omniLiveScenarioBehavior(f.scenario)
	// qwen opens with a server-first session.created (§2); there is NO
	// client "setup" frame on the DashScope wire, so the scenario's
	// afterSetup script must hang off the session.updated handshake
	// instead. Gemini keeps its byte-identical setup→setupComplete path.
	if f.vendor == "qwen" {
		if err := fc.sendLine(omniDSSessionCreatedLine()); err != nil {
			return
		}
	}
	for {
		ctx, cancel := context.WithTimeout(context.Background(), omniEventWait*2)
		mt, data, err := fc.conn.Read(ctx)
		cancel()
		if err != nil {
			return
		}
		if mt != websocket.MessageText {
			continue
		}
		var m map[string]any
		if err := jsonUnmarshalMap(data, &m); err != nil {
			continue // non-JSON frames are skipped, not fatal
		}
		fc.record(m)
		switch {
		case omniLiveHasKey(m, "setup"):
			fc.push(fc.setupCh, m)
			_ = fc.sendSetupComplete() //nolint:errcheck // scripted sink
			if behavior.afterSetup != nil {
				behavior.afterSetup(fc)
			}
		case f.vendor == "qwen" && omniLiveHasKey(m, "type") && m["type"] == "session.update":
			// §2 flow: session.updated follows the client's session.update,
			// which is the qwen adapter's ready edge — drive the same
			// proactive user-turn script Gemini fires on setupComplete.
			_ = fc.sendLine(omniDSSessionUpdatedLine()) //nolint:errcheck // scripted sink
			if behavior.afterSetup != nil {
				behavior.afterSetup(fc)
			}
		case omniLiveHasKey(m, "realtimeInput"), f.vendor == "qwen" && omniLiveHasKey(m, "type") && m["type"] == "input_audio_buffer.append":
			fc.push(fc.audioCh, m)
			fc.mu.Lock()
			fc.audioSeq++
			seq := fc.audioSeq
			fc.mu.Unlock()
			if behavior.onAudio != nil {
				behavior.onAudio(fc, seq)
			}
		case omniLiveHasKey(m, "clientContent"), omniLiveHasKey(m, "conversation.item.create"):
			fc.push(fc.contentCh, m)
		case omniLiveHasKey(m, "toolResponse"):
			fc.push(fc.toolCh, m)
		}
	}
}

// connAt returns the 1-indexed accepted connection, waiting for it.
func (f *omniLiveServer) connAt(t *testing.T, i int) *omniLiveConn {
	t.Helper()
	deadline := time.Now().Add(omniEventWait)
	for {
		f.mu.Lock()
		var fc *omniLiveConn
		if len(f.conns) >= i {
			fc = f.conns[i-1]
		}
		f.mu.Unlock()
		if fc != nil {
			return fc
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake Live: only %d connections accepted, wanted connection #%d", len(f.conns), i)
			return nil
		}
		select {
		case <-f.acceptCh:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// ---- frozen DashScope Realtime line builders (qwen parity double) ----
// Every wire literal below is copied verbatim from the branch-05 frozen
// fake (internal/voicechild/providers/fakedashscope_test.go), itself
// pinned to docs/research/qwen-omni-realtime-wire.md. Nothing invented.
// These map the SAME C-O1 semantic events as the Gemini builders above.

const dsSessID = "sess-e2e-omni"

func omniDSSessionObject() string {
	return `"session":{"input_audio_format":"pcm","input_audio_transcription":{"model":"qwen3-asr-flash-realtime"},"id":"` + dsSessID +
		`","object":"realtime.session","modalities":["text","audio"],"turn_detection":{"type":"server_vad","silence_duration_ms":800,"interrupt_response":true,"create_response":true,"threshold":0.5,"prefix_padding_ms":300},"model":"qwen3.8-omni-flash-realtime","voice":"Tina","output_audio_format":"pcm"}`
}

func omniDSSessionCreatedLine() string {
	return `{"event_id":"event-e2e-created","type":"session.created",` + omniDSSessionObject() + `}`
}
func omniDSSessionUpdatedLine() string {
	return `{"event_id":"event-e2e-updated","type":"session.updated",` + omniDSSessionObject() + `}`
}
func omniDSSpeechStartedLine() string { return `{"type":"input_audio_buffer.speech_started"}` }
func omniDSSpeechStoppedLine() string { return `{"type":"input_audio_buffer.speech_stopped"}` }
func omniDSCommittedLine() string     { return `{"type":"input_audio_buffer.committed"}` }
func omniDSInterimLine(text string) string {
	return fmt.Sprintf(`{"type":"conversation.item.input_audio_transcription.delta","item_id":"item-e2e-user","content_index":0,"text":%q,"stash":"","language":"en","emotion":"neutral"}`, text)
}
func omniDSUserTurnFinalLine(text string) string {
	return fmt.Sprintf(`{"type":"conversation.item.input_audio_transcription.completed","item_id":"item-e2e-user","content_index":0,"transcript":%q}`, text)
}
func omniDSAudioDeltaLine(pcm []byte) string {
	return fmt.Sprintf(`{"type":"response.audio.delta","response_id":"resp-e2e","item_id":"item-e2e-audio","output_index":0,"content_index":0,"delta":%q}`, base64.StdEncoding.EncodeToString(pcm))
}
func omniDSAssistantTranscriptLine(text string) string {
	return fmt.Sprintf(`{"type":"response.audio_transcript.done","response_id":"resp-e2e","item_id":"item-e2e-audio","output_index":0,"content_index":0,"transcript":%q}`, text)
}
func omniDSResponseDoneLine() string { return `{"type":"response.done"}` }

// sendScenarioLine sends one semantic scenario line in the conn's vendor
// framing. Gemini lines pass through byte-identically; qwen lines are
// translated to the frozen DashScope shape carrying the SAME C-O1 event
// (turn_start / interim / turn_final / audio / assistant transcript /
// interrupted / turn_complete), so the parity diff measures adapter
// protocol-agnosticism rather than two identical vendor byte streams.
func (c *omniLiveConn) sendScenarioLine(kind string, arg ...any) error {
	if c.srv.vendor != "qwen" {
		switch kind {
		case "voiceActivity":
			return c.sendLine(omniLiveVoiceActivityLine())
		case "interim":
			return c.sendLine(omniLiveInterimLine(arg[0].(string)))
		case "userTurnFinal":
			return c.sendLine(omniLiveUserTurnFinalLine(arg[0].(string)))
		case "modelTurn":
			return c.sendLine(omniLiveModelTurnLine(arg[0].([]byte)))
		case "outputTranscription":
			return c.sendLine(omniLiveOutputTranscriptionLine(arg[0].(string)))
		case "interrupted":
			return c.sendLine(omniLiveInterruptedLine())
		case "modelTurnComplete":
			return c.sendLine(omniLiveModelTurnCompleteLine())
		case "goAway":
			return c.sendLine(omniLiveGoAwayLine(arg[0].(string)))
		case "resumptionUpdate":
			return c.sendLine(omniLiveResumptionUpdateLine(arg[0].(string), arg[1].(bool)))
		case "toolCall":
			return c.sendLine(omniLiveToolCallLine(arg[0].(string), arg[1].(string)))
		}
	}
	switch kind {
	case "voiceActivity":
		return c.sendLine(omniDSSpeechStartedLine())
	case "interim":
		return c.sendLine(omniDSInterimLine(arg[0].(string)))
	case "userTurnFinal":
		// qwen closes the user turn with speech_stopped + committed
		// (which the adapter maps to type-only no-ops) and the
		// transcription.completed (EventTurnFinal) that actually
		// dispatches. Order frozen by the §5 VAD flow.
		_ = c.sendLine(omniDSSpeechStoppedLine()) //nolint:errcheck // scripted sink
		_ = c.sendLine(omniDSCommittedLine())     //nolint:errcheck // scripted sink
		return c.sendLine(omniDSUserTurnFinalLine(arg[0].(string)))
	case "modelTurn":
		return c.sendLine(omniDSAudioDeltaLine(arg[0].([]byte)))
	case "outputTranscription":
		return c.sendLine(omniDSAssistantTranscriptLine(arg[0].(string)))
	case "interrupted":
		// qwen's barge-in is speech_started during an active response
		// (§6 recipe): the adapter emits EventInterrupted exactly once
		// when responding=true. No separate "interrupted" wire event.
		return c.sendLine(omniDSSpeechStartedLine())
	case "modelTurnComplete":
		return c.sendLine(omniDSResponseDoneLine())
	case "goAway":
		// qwen has no goAway (Q-O5); the parity suite's goAway
		// scenario is Gemini-only (S8), so this is unreachable.
		return nil
	case "resumptionUpdate":
		return nil // qwen has no resumption token (Q-O5)
	case "toolCall":
		// qwen's tool-call wire shape is a function_call item; the
		// parity suite's tool_call scenario is Gemini-only (S7).
		return nil
	}
	return nil
}

// sendSetupComplete answers a client setup with the vendor's ready
// handshake. qwen opens with session.created, then session.updated AFTER
// it receives session.update from the client (the §2 flow); the read loop
// below handles the latter. Gemini stays byte-identical.
func (c *omniLiveConn) sendSetupComplete() error {
	if c.srv.vendor == "qwen" {
		return c.sendLine(omniDSSessionCreatedLine())
	}
	return c.sendLine(omniLiveSetupCompleteLine())
}

// omniLiveScenarioBehavior maps a scenario name to its script - the
// copied branch-02 tables for the shared compositions, plus the
// gate-added proactive-turn lane (afterSetup) the full-call scenarios
// need: a hosted user turn must be scriptable WITHOUT client audio
// flowing (S1 drives the turn before the client writes PCM; the
// composition reuses ONLY the frozen builders - no new wire shapes).
func omniLiveScenarioBehavior(scenario string) omniLiveBehavior {
	switch scenario {
	case omniLiveScenarioSetupOK:
		return omniLiveBehavior{}

	case omniLiveScenarioAudioOut:
		return omniLiveBehavior{afterSetup: func(fc *omniLiveConn) {
			// Full-call script: one hosted user turn (vad builders)
			// then the model reply (audio_out builders).
			_ = fc.sendScenarioLine("voiceActivity")                                  //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("interim", "hello")                               //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("userTurnFinal", "hello")                         //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("modelTurn", omniLiveTone(960))                   //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("modelTurn", omniLiveTone(960))                   //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("outputTranscription", omniFakeLiveAssistantText) //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("modelTurnComplete")                              //nolint:errcheck // scripted sink
		}}

	case omniLiveScenarioVADTurn:
		return omniLiveBehavior{afterSetup: func(fc *omniLiveConn) {
			_ = fc.sendScenarioLine("voiceActivity")          //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("interim", "hello")       //nolint:errcheck // scripted sink
			_ = fc.sendScenarioLine("userTurnFinal", "hello") //nolint:errcheck // scripted sink
		}}

	case omniLiveScenarioInterruptFu:
		return omniLiveBehavior{afterSetup: func(fc *omniLiveConn) {
			// Gated barge-in script (S4): wait until the test has dialed
			// the ev lane before emitting the wire interrupt. The clear
			// event is one-shot and drops with no attached client, so an
			// ungated script loses the clear on a fast runner. A nil gate
			// keeps every other caller of this scenario byte-identical.
			if fc.srv.interruptGate != nil {
				<-fc.srv.interruptGate
			}
			// Mid-output barge-in script (S4): the hosted reply starts,
			// then interrupted > turnComplete (§6 order), then a fresh
			// chunk post-interrupt.
			_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(960))) //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(960))) //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveInterruptedLine())                //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveModelTurnCompleteLine())          //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(480))) //nolint:errcheck // scripted sink
		}}

	case omniLiveScenarioGoAway:
		// C-O8 (S8), PORTED from providers/fakelive_test.go's
		// goaway_resume lane (orchestrator addendum: copy, don't
		// diverge). The reference fake scripts the drop + the resume
		// through the AUDIO hooks, not setup alone:
		//   - setup hands conn1 the resumption handle + goAway notice;
		//   - conn1 DROPS on its first audio frame (the deterministic
		//     teardown point — the scripted drop is the fake clock);
		//   - the RESUMED connection (index >= 2) is accepted, and its
		//     audio frames are answered with model chunks (audio
		//     continues, no event gap).
		// The skeleton's afterSetup-only shape left conn1 connected
		// forever: the adapter never observes the wire break its
		// goAwayFired latch waits for, so the C-O8 resume dial never
		// ran and conn1's sent log stayed empty (S8 RED evidence).
		return omniLiveBehavior{
			afterSetup: func(fc *omniLiveConn) {
				if fc.index == 1 {
					// Hand out a resumption handle, then announce
					// the drop (frozen builders).
					_ = fc.sendLine(omniLiveResumptionUpdateLine("fake-live-resume-h"+string(rune('0'+fc.index)), true)) //nolint:errcheck // scripted sink
					_ = fc.sendLine(omniLiveGoAwayLine(omniFakeLiveGoAwayLeft))                                          //nolint:errcheck // scripted sink
					return
				}
				// RESUMED connection: a fresh hosted user turn (the
				// C-O8 no-event-gap proof the transcript assertion
				// pins) then one model chunk — audio continues on
				// the new connection (ported from the reference
				// fake's conn2 model-chunk-after-setup lane).
				_ = fc.sendLine(omniLiveVoiceActivityLine())              //nolint:errcheck // scripted sink
				_ = fc.sendLine(omniLiveInterimLine("hello"))             //nolint:errcheck // scripted sink
				_ = fc.sendLine(omniLiveUserTurnFinalLine("hello"))       //nolint:errcheck // scripted sink
				_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(960))) //nolint:errcheck // scripted sink
			},
			onAudio: func(fc *omniLiveConn, seq int) {
				if seq == 1 && fc.index == 1 {
					// Deterministic teardown point (no sleeps): the
					// goAway session drops on its first audio frame.
					_ = fc.conn.Close(websocket.StatusNormalClosure, "fake omni-live goAway drop") //nolint:errcheck // scripted teardown
					return
				}
				// The RESUMED connection answers every audio frame
				// with one model chunk (no event gap, C-O8).
				_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(960))) //nolint:errcheck // scripted sink
			},
		}

	case omniLiveScenarioToolCall:
		return omniLiveBehavior{afterSetup: func(fc *omniLiveConn) {
			// S7 ToolCall lane: the hosted model requests a tool
			// (frozen §8 shape) and the daemon must answer through the
			// vendor round-trip WITHOUT running the employee loop.
			_ = fc.sendLine(omniLiveToolCallLine("call-e2e-1", "get_weather")) //nolint:errcheck // scripted sink
		}}

	case omniLiveScenarioDieOnAudio:
		// S11 leg-death lane (wave 2, M27/M25): the fake scripts ONE
		// hosted turn (vad builders, the afterSetup lane), then on the
		// FIRST client audio frame hard-drops the connection AND shuts
		// the listener down — the deterministic teardown point (the S8
		// fake-clock pattern; the client joins through runOmniScenario
		// and seeds one mic byte, so the frame is guaranteed). Closing
		// the listener too is load-bearing: a wire break the fake keeps
		// accepting on is just a T3 reconnect (the C-O8 transparency
		// lane — no EventClosed, no degrade); a dial that FAILS spends
		// the reconnect budget and surrenders into the terminal
		// EventClosed the M25 frame rides. The child must emit the
		// additive omni_leg_closed frame and degrade to the cascade
		// leg; this scenario pins the DAEMON-side visibility half (the
		// ring row) plus cascade re-arm end to end.
		return omniLiveBehavior{
			afterSetup: func(fc *omniLiveConn) {
				_ = fc.sendScenarioLine("voiceActivity")          //nolint:errcheck // scripted sink
				_ = fc.sendScenarioLine("interim", "hello")       //nolint:errcheck // scripted sink
				_ = fc.sendScenarioLine("userTurnFinal", "hello") //nolint:errcheck // scripted sink
				// Gated teardown (the S4 interruptGate discipline): hold
				// until the test releases the kill. The conn close races
				// NOTHING here — the vad script is fully flushed.
				if fc.srv.dieGate != nil {
					<-fc.srv.dieGate
				}
				_ = fc.conn.Close(websocket.StatusInternalError, "fake omni-live mid-call death") //nolint:errcheck // scripted teardown
				fc.srv.srv.Close()                                                                //nolint:errcheck // the listener dies with the session: reconnects must fail
			},
		}
	}
	return omniLiveBehavior{}
}
