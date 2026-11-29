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
	"encoding/json"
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

	mu       sync.Mutex
	conns    []*omniLiveConn
	acceptCh chan struct{}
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
	t.Helper()
	f := &omniLiveServer{
		t:        t,
		scenario: scenario,
		acceptCh: make(chan struct{}, 64),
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
			_ = fc.sendLine(omniLiveSetupCompleteLine()) //nolint:errcheck // scripted sink
			if behavior.afterSetup != nil {
				behavior.afterSetup(fc)
			}
		case omniLiveHasKey(m, "realtimeInput"):
			fc.push(fc.audioCh, m)
			fc.mu.Lock()
			fc.audioSeq++
			seq := fc.audioSeq
			fc.mu.Unlock()
			if behavior.onAudio != nil {
				behavior.onAudio(fc, seq)
			}
		case omniLiveHasKey(m, "clientContent"):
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
			_ = fc.sendLine(omniLiveVoiceActivityLine())                                //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveInterimLine("hello"))                               //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveUserTurnFinalLine("hello"))                         //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(960)))                   //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveModelTurnLine(omniLiveTone(960)))                   //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveOutputTranscriptionLine(omniFakeLiveAssistantText)) //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveModelTurnCompleteLine())                            //nolint:errcheck // scripted sink
		}}

	case omniLiveScenarioVADTurn:
		return omniLiveBehavior{afterSetup: func(fc *omniLiveConn) {
			_ = fc.sendLine(omniLiveVoiceActivityLine())        //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveInterimLine("hello"))       //nolint:errcheck // scripted sink
			_ = fc.sendLine(omniLiveUserTurnFinalLine("hello")) //nolint:errcheck // scripted sink
		}}

	case omniLiveScenarioInterruptFu:
		return omniLiveBehavior{afterSetup: func(fc *omniLiveConn) {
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
	}
	return omniLiveBehavior{}
}
