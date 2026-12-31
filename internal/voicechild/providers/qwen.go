// DashScope Qwen-Omni realtime adapter (plan tree
// docs/plans/20261128-voice-omni-leg, branch 05 leaf 01): a C-O1
// omni.Session implementation over the FROZEN wire contract
// docs/research/qwen-omni-realtime-wire.md (CONTRACT_FROZEN_QWEN). Every
// wire literal here traces to that doc's §12 pin table — nothing is
// invented.
//
// PLACEMENT (amendment A2 + root ruling recorded in master tracking):
// adapter implementations live CHILD-SIDE in internal/voicechild/
// providers — the SAME package shape as the gemini adapter (branch 02).
// Import-cycle check: providers → internal/voice/omni is ONE-WAY (omni is
// stdlib-only, pinned by its own imports gate test), and providers →
// voicechild is one-way; omni never imports providers, so no cycle exists.
//
// SESSION LIFECYCLE (§2/§12 Session flow pin): dial → session.created →
// session.update (modalities/voice/turn_detection/ASR model from
// SessionConfig) → session.updated ⇒ EventReady. Connect returns after a
// successful DIAL (not after ready): the vendor handshake completes
// asynchronously on the read pump, so a session the server drops
// mid-handshake still constructs (the drop surfaces as EventError).
//
// LIFECYCLE MAPPING (C-O8 / Q-O5, binding): qwen has NO go-away warning,
// resumption token, or resume mechanism (wire doc §9 — verified absence).
// EventGoAway therefore NEVER fires on this adapter (the gate fails if it
// does). Reconnect is reconnect-BY-REBUILD: on a dropped connection the
// adapter redials into a FRESH session (new session.created/update/
// updated), bounded by qwenReconnectBudget attempts with exponential
// backoff. The adapter's OWN budget warning surfaces as EventError with
// the attempt count in the text; budget exhaustion emits EventClosed.
//
// EVENT DELIVERY (omni.EventSource, orchestrator gate-review delta
// 2026-11-29): one WS read-pump goroutine feeds a buffered event channel.
// The channel is non-nil from construction (never nil after Connect).
// Turn-scoped stream close: the gate's qwenCollectEvents discipline treats
// "channel closed" as the proof that a turn produced no further events
// (A9 ruling: "turn-close proof is event-absence"; response.audio.done is
// NOT waited on — it is not in the frozen parity list). The adapter
// therefore closes the CURRENT event stream at each C-O1 turn close
// (user turn final, assistant transcript done, barge-in interrupt, tool
// round-trip, terminal closed, session Close); the next turn's first event
// re-opens a fresh stream, and Events() always returns the live one.
//
// LATE-LATCH RETENTION (#569): a turn stream that retires before any
// consumer latched it is NOT lost — it is queued and Events() returns it
// first (oldest-first), so a consumer that calls Events() only after a fast
// turn already closed (Connect returns on DIAL; the handshake plus a
// server-proactive turn can complete before the consumer's first latch)
// still receives Ready/TurnStart/TurnFinal in order, and then re-latches
// the live stream after the retired one drains and closes.
//
// DEGRADATIONS (A9, binding): AppendTurn/InjectText(paraphrase) return
// (a wrap of) omni.ErrUnsupported — conversation.item.create has NO
// text-message form (Q-O2 NO), and the ErrUnsupported path is LOCAL-ONLY:
// no conversation.item.create/response.create frame may leak onto the
// wire. Duck is the adapter-local output gate (mute suppresses
// EventAudioChunk delivery; unmute resumes) — qwen has no vendor mute
// (wire doc §11 Duck row), so the gate is delivery-side, never a wire
// frame.
//
// KEY SAFETY: the DashScope key rides ONLY the handshake
// Authorization header via the http.Header API (§1) — never the dial URL
// (SessionConfig.BaseURL is dialed VERBATIM, never rebuilt or normalized;
// a workspace-domain mismatch with a 3.8 model surfaces the vendor's
// handshake failure as EventError — no auto-rewrite) — and is never
// logged.
package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// Frozen wire values — verbatim from docs/research/qwen-omni-realtime-wire.md
// §12 (pins for C-O). Never change without re-freezing the doc.
const (
	// qwenVendorName is the registry key == the C-O2 omni_vendor value.
	qwenVendorName = "qwen"
	// Q-O3: output PCM is 24000 Hz, 16-bit, mono (NOT assumed from Gemini).
	qwenOutputRate = 24000
	// §7: the ASR model is FIXED; set it to enable transcription.
	qwenASRModel = "qwen3-asr-flash-realtime"
	// §Pins: default voice for 3.8/3.5 ("Tina"); SessionConfig.VoiceID
	// (an enrolled qwen-omni-vc-* clone per Q-O1) overrides it.
	qwenDefaultVoice = "Tina"

	// qwenEventBuffer sizes the event channel; the pump never blocks the
	// WS read on a slow consumer within this budget.
	qwenEventBuffer = 256

	// Reconnect budget (Q-O5 reconnect-by-rebuild): bounded attempts with
	// exponential backoff. The count rides every EventError text.
	qwenReconnectBudget = 4
	qwenReconnectBase   = 200 * time.Millisecond
	qwenReconnectCap    = 2 * time.Second
	qwenDialTimeout     = 10 * time.Second
	qwenWriteTimeout    = 5 * time.Second

	// qwenToolAckOutput is the non-empty function_call_output the adapter
	// writes ONLY as the bounded-timeout fallback (H12) when the daemon's
	// tool_response never arrives: the frozen §8 round-trip REQUIRES the
	// pair (conversation.item.create + response.create) to close the
	// vendor's response slot — silence wedges the session's turn loop.
	// The PRIMARY path is RespondToolResult with the REAL tool result;
	// this fabricated ack is the loud-ish last resort that keeps the call
	// alive (the hosted model hears "delivered by the host tool lane"
	// instead of the data — a degraded answer beats a dead session).
	qwenToolAckOutput = "tool call accepted; result delivered by the host tool lane"

	// qwenToolResultTimeout bounds how long the adapter waits for the
	// daemon's tool_response (the leg relays it to RespondToolResult)
	// before falling back to the fabricated ack above. Sized above the
	// daemon's own tool-lane bound (internal/daemon/
	// voice_omni_wiring.go omniToolExecTimeout = 30 s, plus RPC hop
	// slack): the fallback only fires when the result can never arrive,
	// never while the tool lane is still legitimately executing.
	qwenToolResultTimeout = 45 * time.Second
)

// Compile pins (L18): the qwen session satisfies omni.Session — a
// signature drift fails the build, not a test.
var _ omni.Session = (*qwenSessionImpl)(nil)

// qwenPendingToolCall is one hosted tool call whose REAL result is still
// owed to the vendor (H12): {call_id, item_id} retained from
// response.function_call_arguments.done until RespondToolResult answers
// it or the bounded fallback timer fires.
type qwenPendingToolCall struct {
	callID string
	itemID string
	timer  *time.Timer
}

// qwenResponseCancel is the §6/§12 response.cancel client event, quoted by
// NAME only in the frozen contract — no payload fields exist for it.
var qwenResponseCancel = []byte(`{"type":"response.cancel"}`)

func init() { omni.Register(qwenAdapter{}) }

// qwenAdapter registers the DashScope qwen session under the frozen
// C-O2 omni_vendor value "qwen" (init-time registration, R1).
type qwenAdapter struct{}

func (qwenAdapter) Name() string { return qwenVendorName }

func (qwenAdapter) NewSession() (omni.Session, error) { return newQwenSession(), nil }

// qwenSessionImpl is one DashScope realtime WebSocket session (C-O1).
// Named qwenSessionImpl because the gate's qwenSession helper (test-only,
// same package) owns the name qwenSession.
type qwenSessionImpl struct {
	// chMu guards events (the swappable per-turn stream). Only the run
	// goroutine sends on / closes it, so close-while-sending races are
	// impossible by construction.
	chMu   sync.Mutex
	events chan omni.Event
	// undelivered holds retired (closed) turn streams that were retired
	// BEFORE any consumer ever latched them via Events(). The turn-scoped
	// stream rotates at every turn close, so a consumer that latches after
	// a fast turn already completed (Connect returns on DIAL; the handshake
	// and a proactive server turn can complete before the consumer's first
	// Events() call) would otherwise be handed the fresh EMPTY channel and
	// silently lose every event emitted on the retired one (voice-omni
	// #569: the hosted turn's EventTurnFinal vanished). Events() hands
	// these back oldest-first so a late latch drains them before the live
	// stream. chMu-guarded; run goroutine appends, consumer pops.
	undelivered []chan omni.Event
	// eventsLatched records whether the CURRENT events channel has been
	// handed out by Events(): a channel already handed to a reader is NOT
	// retained at close (the reader holds the reference and observes the
	// close itself, then re-latches). chMu-guarded.
	eventsLatched bool

	done chan struct{} // closed once by Close; aborts every blocking select

	mu      sync.Mutex // guards conn + config below (fetch-only from callers)
	conn    *websocket.Conn
	ctx     context.Context    // session lifetime; never mutated after Connect
	cancel  context.CancelFunc // nil until Connect
	baseURL string             // dialed VERBATIM (A9: never rebuilt)
	apiKey  string             // handshake header ONLY; never logged
	voiceID string
	vadWire any // turn_detection payload for the session.update builder
	// toolDecls: H13 pre-Connect tool declarations (SetToolDecls),
	// emitted in every session.update's `tools` array (frozen §8 shape).
	toolDecls []ToolDecl
	// pendingTools: H12 retained {call_id, item_id} of hosted tool calls
	// whose REAL result is still owed to the vendor, oldest first. Each
	// entry arms its own bounded fallback timer; RespondToolResult pops
	// the head, the fallback writes the fabricated ack. mu-guarded.
	pendingTools []*qwenPendingToolCall
	// toolTimeoutOverride lets a test shrink the fallback window (0 = the
	// production qwenToolResultTimeout). mu-guarded, read-only in
	// retainToolCall.
	toolTimeoutOverride time.Duration
	closed              bool
	runStarted          bool

	wg         sync.WaitGroup // the single run goroutine
	readyOnce  sync.Once      // EventReady exactly once per session lifetime
	ready      atomic.Bool    // session.updated seen — gates input (§2)
	responding atomic.Bool    // a response is streaming audio (§6 recipe latch)
	ducked     atomic.Bool    // output gate: suppress EventAudioChunk delivery
}

func newQwenSession() *qwenSessionImpl {
	return &qwenSessionImpl{
		events:  make(chan omni.Event, qwenEventBuffer),
		done:    make(chan struct{}),
		vadWire: map[string]any{"type": "server_vad"}, // §Pins: server_vad default
	}
}

// Events implements omni.EventSource: the live event stream, re-opening a
// fresh channel when the previous turn's stream has closed (see the
// turn-scoped close note in the package doc above).
//
// A retired turn stream that was NEVER handed out is returned first
// (oldest-first, from undelivered) so a consumer that latches late still
// drains every event the adapter already emitted — the turn-scoped close
// must never cost a consumer events it had not yet had the chance to read
// (#569). Once those are drained, the live stream is returned and marked
// latched: its later close is observed by the holder itself (closeEventStream
// does not retain a latched channel).
func (s *qwenSessionImpl) Events() <-chan omni.Event {
	s.chMu.Lock()
	defer s.chMu.Unlock()
	if len(s.undelivered) > 0 {
		ch := s.undelivered[0]
		s.undelivered = s.undelivered[1:]
		return ch
	}
	if s.events == nil {
		s.events = make(chan omni.Event, qwenEventBuffer)
	}
	s.eventsLatched = true
	return s.events
}

// emit delivers one event on the current stream. RUN GOROUTINE ONLY (plus
// the never-started-pump safety in Events) — this is what makes closing the
// channel while sending race-free. A full buffer plus a concurrent Close
// unblocks via done, never panics.
func (s *qwenSessionImpl) emit(ev omni.Event) {
	s.chMu.Lock()
	ch := s.events
	if ch == nil {
		ch = make(chan omni.Event, qwenEventBuffer)
		s.events = ch
	}
	s.chMu.Unlock()
	select {
	case ch <- ev:
	case <-s.done:
	}
}

// closeEventStream closes the current per-turn stream. RUN GOROUTINE ONLY.
// The stream is REPLACED (fresh buffered channel), never nil'd: Events()
// and emit() can then run without a nil check, and the banned
// close-then-nil pattern (a late reader on a nil channel blocks forever)
// never exists — late readers hold the old channel reference, drain its
// remaining buffered events, and see its close (orchestrator delta,
// leaf 05/01 review: close-then-nil hook).
//
// A stream no consumer ever latched is queued in undelivered (see
// Events()) before the fresh one replaces it, so rotating on a turn close
// can never drop events a consumer has not yet read (#569).
func (s *qwenSessionImpl) closeEventStream() {
	s.chMu.Lock()
	if s.events != nil {
		close(s.events)
		if !s.eventsLatched {
			s.undelivered = append(s.undelivered, s.events)
		}
		s.events = make(chan omni.Event, qwenEventBuffer)
		s.eventsLatched = false
	}
	s.chMu.Unlock()
}

// Connect dials cfg.BaseURL VERBATIM with the frozen Bearer handshake
// header (§1) and starts the read pump. It returns after a successful
// DIAL; the session.created → session.update → session.updated handshake
// completes on the pump (§2), so a mid-handshake drop still constructs and
// surfaces as EventError.
func (s *qwenSessionImpl) Connect(ctx context.Context, cfg omni.SessionConfig) error {
	s.mu.Lock()
	if s.runStarted {
		s.mu.Unlock()
		return errors.New("qwen: session already connected")
	}
	s.baseURL = cfg.BaseURL
	s.apiKey = cfg.APIKey
	s.voiceID = cfg.VoiceID
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.runStarted = true
	s.mu.Unlock()

	conn, err := s.dial()
	if err != nil {
		s.cancel() // release the derived ctx; the session stays unusable
		return fmt.Errorf("qwen: dial %s (model %s): %w", cfg.BaseURL, cfg.Model, err)
	}
	s.setConn(conn)
	s.wg.Add(1)
	go s.run(conn)
	return nil
}

// dial opens one WebSocket to s.baseURL AS-IS (A9: the workspace/region
// domain and ?model= ride inside the configured URL; the adapter never
// rebuilds or normalizes it). The key goes into the Authorization header
// via the http.Header API — never string-concatenated into the URL.
func (s *qwenSessionImpl) dial() (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(s.ctx, qwenDialTimeout)
	defer cancel()
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+s.apiKey) // §1 frozen handshake form
	hdr.Set("User-Agent", "meept-voicechild")    // §1: optional client identifier
	conn, _, err := websocket.Dial(ctx, s.baseURL, &websocket.DialOptions{HTTPHeader: hdr})
	return conn, err
}

// run owns the connection lifecycle: pump → bounded reconnect-by-rebuild →
// EventClosed on exhaustion. ALL event emissions and the final stream close
// happen on this goroutine.
func (s *qwenSessionImpl) run(initial *websocket.Conn) {
	defer s.wg.Done()
	defer s.closeEventStream()
	conn := initial
	attempts := 0
	for {
		pumpErr := s.pump(conn)
		// Conn hygiene: the read error is already reported; the close
		// error is deliberately not branchable here (the pump loop's only
		// exit is teardown/redial) — conn.Close under the repo convention
		// uses Debug logging, not an ignored-error discard.
		if cerr := conn.Close(websocket.StatusInternalError, "qwen session ended"); cerr != nil {
			slog.Debug("qwen omni: conn close during pump exit", "err", cerr)
		}
		s.setConn(nil)
		// H12 teardown hygiene: retained tool calls belonged to the DEAD
		// conn — a fallback ack fired later onto a rebuilt/fresh session
		// would answer a call the new session never made. Drop them (and
		// stop their timers) before any reconnect or exit path.
		s.cancelPendingTools()
		if s.isDone() {
			return // Close-initiated teardown: errors never surface (never fail the call)
		}
		// Bounded reconnect-by-rebuild (Q-O5): fresh session per redial,
		// no vendor resume exists. Never EventGoAway (A9: qwen has no
		// go-away semantics — Gemini-only).
		var redialErr error = pumpErr
		for redialErr != nil {
			attempts++
			s.emit(omni.Event{Kind: omni.EventError, Err: fmt.Errorf(
				"qwen: reconnect attempt %d/%d failed: %w", attempts, qwenReconnectBudget, redialErr)})
			if attempts >= qwenReconnectBudget {
				s.emit(omni.Event{Kind: omni.EventClosed, Err: fmt.Errorf(
					"qwen: reconnect budget exhausted after %d attempts", qwenReconnectBudget)})
				return
			}
			if !s.backoff(attempts) {
				return
			}
			var c *websocket.Conn
			c, redialErr = s.dial()
			if redialErr == nil {
				conn = c
				s.setConn(c)
				attempts = 0 // budget is per-connection-episode
			}
		}
	}
}

// backoff sleeps the exponential delay; false = Close won.
func (s *qwenSessionImpl) backoff(attempt int) bool {
	d := qwenReconnectBase << (attempt - 1)
	if d > qwenReconnectCap || d <= 0 {
		d = qwenReconnectCap
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-s.done:
		return false
	}
}

// pump reads the WS until error/cancel, dispatching each frozen event.
func (s *qwenSessionImpl) pump(conn *websocket.Conn) error {
	for {
		_, data, err := conn.Read(s.ctx)
		if err != nil {
			return err
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue // non-JSON frames are skipped, not fatal
		}
		s.dispatch(conn, m)
	}
}

// dispatch maps one vendor event onto the C-O1 semantic kinds (wire doc
// §11 mapping). A9 parsing discipline: parse the event TYPE only — VAD/
// commit events may carry payloads the doc never quoted, so no unquoted
// field is ever required (no event_id requirement); session.updated is
// parsed tolerantly (type presence, not field-for-field identity).
func (s *qwenSessionImpl) dispatch(conn *websocket.Conn, m map[string]any) {
	typ, _ := m["type"].(string)
	switch typ {
	case "session.created": // §2: send session.update only after created
		s.writeJSON(conn, s.sessionUpdatePayload())
	case "session.updated": // §2: ready (tolerant parse: type presence only)
		s.ready.Store(true)
		s.readyOnce.Do(func() { s.emit(omni.Event{Kind: omni.EventReady}) })
	case "error": // §9: error.type/code/message/param
		s.emit(omni.Event{Kind: omni.EventError, Err: fmt.Errorf(
			"qwen: vendor error event: %s", qwenErrorMessage(m))})
	case "input_audio_buffer.speech_started":
		s.emit(omni.Event{Kind: omni.EventTurnStart})
		if s.responding.CompareAndSwap(true, false) {
			// §6 frozen recipe order: send response.cancel, THEN emit
			// interrupted (the event proves the wire cancel already went out).
			// Exactly once per barge-in; turn-close proof is event-absence: the
			// stream closes here (A9). NO settle sleep: the wire write is
			// synchronous — the GATE awaits the frame via awaitCancel
			// (orchestrator delta 2026-11-29, leaf 05/01 review; a
			// production sleep for test visibility is banned).
			s.writeJSON(conn, map[string]any{"type": "response.cancel"})
			s.emit(omni.Event{Kind: omni.EventInterrupted})
			s.closeEventStream()
		}
	case "input_audio_buffer.speech_stopped", "input_audio_buffer.committed",
		"input_audio_buffer.cleared":
		// Type-only parse (A9): the doc quotes the names without payload
		// fields; committed/close have no dedicated C-O1 kind — the user
		// turn closes via transcription.completed below (§11).
	case "response.audio.delta": // Q-O3: Base64 PCM @24000 Hz
		s.responding.Store(true)
		if s.ducked.Load() {
			return // Duck output gate: suppress delivery, session stays live
		}
		if b, ok := qwenDecodeB64(m, "delta"); ok && len(b) > 0 {
			s.emit(omni.Event{Kind: omni.EventAudioChunk, Audio: b})
		}
	case "conversation.item.input_audio_transcription.delta": // Q-O4: text+stash preview
		text, _ := m["text"].(string)
		stash, _ := m["stash"].(string)
		s.emit(omni.Event{Kind: omni.EventInterimTranscript, Role: "user", Text: text + stash, Final: false})
	case "conversation.item.input_audio_transcription.completed":
		text, _ := m["transcript"].(string)
		s.emit(omni.Event{Kind: omni.EventTurnFinal, Role: "user", Text: text, Final: true})
		s.closeEventStream() // user turn closed
	case "conversation.item.input_audio_transcription.failed": // §7: error.{code,message,param}
		s.emit(omni.Event{Kind: omni.EventError, Err: fmt.Errorf(
			"qwen: input transcription failed: %s", qwenErrorMessage(m))})
	case "response.audio_transcript.delta": // Q-O4 output side
		text, _ := m["delta"].(string)
		s.emit(omni.Event{Kind: omni.EventAssistantTranscript, Role: "assistant", Text: text, Final: false})
	case "response.audio_transcript.done":
		text, _ := m["transcript"].(string)
		s.emit(omni.Event{Kind: omni.EventAssistantTranscript, Role: "assistant", Text: text, Final: true})
		s.closeEventStream() // assistant turn closed (audio.done is NOT awaited — not in the parity list)
	case "response.function_call_arguments.delta":
		// §8: deltas stream incrementally; the .done arguments are the
		// authoritative complete string ("Use the arguments from this
		// event — not the concatenated delta results") — nothing to
		// accumulate for the C-O1 event.
	case "response.function_call_arguments.done": // §8/C-O7 vendor-native route
		callID, _ := m["call_id"].(string)
		name, _ := m["name"].(string)
		args, _ := m["arguments"].(string)
		itemID := qwenString(m["item_id"])
		// H12: the round-trip is DEFERRED, not auto-acked. The fabricated
		// placeholder the old code wrote here made the hosted model speak
		// as if the tool had succeeded with no data, and the leg's real
		// tool_response frame (narrow-interface probe, omni_leg.go) had no
		// RespondToolResult to land on — the whole vendor-native tool route
		// was broken. Now: RETAIN {call_id, item_id} BEFORE announcing the
		// call (a consumer that answers immediately can never race the
		// retention — the gemini adapter keeps the same order), and arm the
		// bounded fallback; the daemon's tool_response arrives via
		// RespondToolResult(result) and writes the REAL §8 pair
		// (conversation.item.create(function_call_output) + response.create,
		// verbatim order). The frozen ack fires ONLY when no daemon answer
		// ever arrives — the round-trip pair must still close, or the
		// vendor's response slot wedges the session.
		s.retainToolCall(callID, itemID)
		s.emit(omni.Event{Kind: omni.EventToolCall, ID: callID, Name: name, Args: []byte(args)})
		s.closeEventStream() // the tool turn closed with the round-trip
	default:
		// Unknown vendor event: tolerated, never fatal (A9 type-only rule).
	}
}

// ---------------------------------------------------------------------------
// H12: deferred tool round-trip (the C-O7 vendor-native route's qwen half)
// ---------------------------------------------------------------------------

// retainToolCall stores one hosted tool call's {call_id, item_id} (from
// response.function_call_arguments.done) and arms the bounded fallback
// timer (qwenToolResultTimeout). If the daemon's tool_response never
// reaches RespondToolResult, the timer writes the frozen §8 pair with the
// fabricated ack so the vendor's response slot still closes — a degraded
// answer beats a wedged session. STOPPED on RespondToolResult, Close, and
// connection rebuild (the old conn is dead; a late frame there is worse
// than silence the fresh session's turn flow replaces).
func (s *qwenSessionImpl) retainToolCall(callID, itemID string) {
	p := &qwenPendingToolCall{callID: callID, itemID: itemID}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	// time.AfterFunc idiom (repo: voicechild clips.go/pipeline.go timer
	// fields): created UNDER mu so a racing RespondToolResult can never
	// observe a half-written p.timer; the callback itself re-takes mu and
	// re-checks membership, so a concurrent answer/Close wins cleanly.
	timeout := s.toolTimeoutOverride
	if timeout <= 0 {
		timeout = qwenToolResultTimeout // production default (documented const)
	}
	p.timer = time.AfterFunc(timeout, func() { s.toolFallback(p) })
	s.pendingTools = append(s.pendingTools, p)
	s.mu.Unlock()
}

// toolFallback answers ONE retained call with the fabricated ack after the
// bounded timeout — only if it is still pending (RespondToolResult/Close
// never raced ahead).
func (s *qwenSessionImpl) toolFallback(p *qwenPendingToolCall) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	idx := -1
	for i, pend := range s.pendingTools {
		if pend == p {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock() // answered by RespondToolResult first: nothing owed
		return
	}
	s.pendingTools = append(s.pendingTools[:idx], s.pendingTools[idx+1:]...)
	conn := s.conn
	s.mu.Unlock()
	slog.Warn("qwen omni: tool result timeout, sending fabricated ack",
		"call_id", p.callID, "timeout", qwenToolResultTimeout.String())
	// The pair rides the conn captured under mu; conn nil (reconnect in
	// flight) drops the ack — the rebuild path never replays a dead
	// session's tool turn.
	s.writeToolOutput(conn, p, qwenToolAckOutput)
}

// RespondToolResult answers the OLDEST retained tool call with the tool
// lane's REAL result (§8: conversation.item.create with
// function_call_output + the retained call_id + output, then
// response.create, verbatim order). The optional adapter-local capability
// the child leg probes (omni_leg.go omniHandleToolResponse's narrow
// interface) — the gemini adapter carries the same verb, same contract.
// No retained call (or a torn-down session) is an error, never a silent
// no-op: the leg WARN-logs the drop posture.
func (s *qwenSessionImpl) RespondToolResult(result string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("qwen: tool response with no live session")
	}
	if len(s.pendingTools) == 0 {
		s.mu.Unlock()
		return errors.New("qwen: RespondToolResult with no retained tool call")
	}
	p := s.pendingTools[0]
	s.pendingTools = s.pendingTools[1:]
	conn := s.conn
	s.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop() // the fabricated-ack fallback never fires for this call
	}
	if conn == nil {
		return errors.New("qwen: tool response with no live connection")
	}
	// §8: output is a string ("The tool function execution result").
	// Pass the tool lane's payload verbatim; empty degrades to a
	// non-empty marker so the vendor never receives a blank output.
	out := result
	if out == "" {
		out = qwenToolAckOutput
	}
	s.writeToolOutput(conn, p, out)
	return nil
}

// writeToolOutput writes the frozen §8 round-trip pair for one retained
// call: conversation.item.create(function_call_output + call_id + item_id
// + output) then response.create. conn may be nil (dropped, debug-logged).
func (s *qwenSessionImpl) writeToolOutput(conn *websocket.Conn, p *qwenPendingToolCall, output string) {
	if conn == nil {
		slog.Debug("qwen omni: tool output write skipped (no live conn)", "call_id", p.callID)
		return
	}
	item := map[string]any{
		"type": "conversation.item.create",
		"item": map[string]any{
			"id":      p.itemID,
			"type":    "function_call_output",
			"call_id": p.callID,
			"output":  output,
		},
	}
	s.writeJSON(conn, item)
	s.writeJSON(conn, map[string]any{"type": "response.create"})
}

// cancelPendingTools stops every armed fallback timer and drops the
// retained calls (Close + every connection rebuild: a late fabricated ack
// on a dead/fresh conn is worse than no ack — the fresh session's turn
// flow takes over).
func (s *qwenSessionImpl) cancelPendingTools() {
	s.mu.Lock()
	pend := s.pendingTools
	s.pendingTools = nil
	s.mu.Unlock()
	for _, p := range pend {
		if p.timer != nil {
			p.timer.Stop()
		}
	}
}

// sessionUpdatePayload builds the §2 session.update from SessionConfig:
// modalities text+audio, voice (SessionConfig.VoiceID — an enrolled clone
// per Q-O1 — else the frozen default), server VAD (the adapter's current
// vadWire), the frozen 16k/s16le/mono input format (C-O6: the child's
// native framing passes WITHOUT resampling), 24k PCM output, and the fixed
// ASR model that enables transcription (§7). Key/baseURL NEVER appear.
//
// CLONE VOICE (leaf 05/03, Q-O1 verdict YES / master amendment A9): an
// enrolled clone id rides this field VERBATIM as the session.update voice —
// the §10 create-then-use evidence ("Call the Omni API (realtime or
// non-realtime) and pass in the voice obtained in the previous step") passes
// the enrollment's output.voice straight into the realtime session's voice
// with no reference audio on the wire, the same never-send-reference posture
// as the local qwen3-TTS lane (internal/voice/AGENTS.md). The id MUST come
// from a qwen-voice-enrollment enrollment whose target_model equals the
// realtime model (voice-name shape "qwen-omni-vc-<name>-voice-…"); the
// repo's qwen3-TTS clone id vc_ce7d47c6 does NOT transfer (§10 critical
// caveat) and the adapter never rewrites or validates the value — a wrong
// or unenrolled id is the VENDOR's rejection: the §9 error event surfaces
// as EventError with the vendor code/message (loud degrade, never a silent
// fallback to the preset — the employee asked for a clone), and the session
// never emits EventReady off a rejected update (no session.updated arrives).
func (s *qwenSessionImpl) sessionUpdatePayload() map[string]any {
	voice := s.voiceID
	if voice == "" {
		voice = qwenDefaultVoice
	}
	sess := map[string]any{
		"modalities":     []string{"text", "audio"},
		"turn_detection": s.vadWire,
		"audio": map[string]any{
			"input": map[string]any{
				"format": map[string]any{
					"type":           "pcm",
					"sample_rate":    16000,
					"sample_format":  "s16le",
					"channels":       1,
					"packing":        "interleaved",
					"channel_layout": "mono",
				},
			},
			"output": map[string]any{
				"voice":  voice,
				"format": map[string]any{"type": "pcm", "sample_rate": 24000},
			},
		},
		"input_audio_transcription": map[string]any{"model": qwenASRModel},
	}
	// H13 (C-O7): declare the tool set on session.update — frozen §8
	// ([client-events] §session.update → `tools`): array elements with
	// `type` "Must be `function`", `function.name`, `function.description`,
	// `function.parameters` (object with properties, required). Set only
	// when the caller used SetToolDecls (unset = byte-identical to the
	// pre-H13 update; the §8 caveat "tools and enable_search are
	// incompatible" never applies here — enable_search is never sent).
	if tools := qwenToolsWire(s.snapshotToolDecls()); len(tools) > 0 {
		sess["tools"] = tools
	}
	return map[string]any{
		"type":    "session.update",
		"session": sess,
	}
}

// qwenToolsWire maps []ToolDecl onto the frozen §8 wire array:
// [{type:"function", function:{name, description, parameters}}]. Empty
// name = skipped; empty description/parameters = omitted (the doc quotes
// all three fields; name-only is the minimal legal declaration).
func qwenToolsWire(decls []ToolDecl) []map[string]any {
	var tools []map[string]any
	for _, d := range decls {
		if d.Name == "" {
			continue
		}
		fn := map[string]any{"name": d.Name}
		if d.Description != "" {
			fn["description"] = d.Description
		}
		if len(d.ParametersJSONSchema) > 0 {
			fn["parameters"] = d.ParametersJSONSchema
		}
		tools = append(tools, map[string]any{"type": "function", "function": fn})
	}
	return tools
}

// SetToolDecls is the H13 pre-Connect tools-declaration carrier. Store
// BEFORE Connect (the session.update handshake picks them up on the pump);
// on a LIVE ready session the declaration rides a fresh session.update —
// legal on this vendor (unlike Gemini, DashScope documents repeated
// session.update; the VAD-mode switch already uses the same frozen
// builder mid-session). An empty list is a clean no-op returning nil.
func (s *qwenSessionImpl) SetToolDecls(decls []ToolDecl) error {
	s.mu.Lock()
	s.toolDecls = append([]ToolDecl(nil), decls...)
	conn := s.conn
	s.mu.Unlock()
	if conn == nil || !s.ready.Load() {
		return nil // pre-Connect: applied at the handshake; mid-dial: same
	}
	s.writeJSON(conn, s.sessionUpdatePayload())
	return nil
}

// snapshotToolDecls copies the stored declarations under mu.
func (s *qwenSessionImpl) snapshotToolDecls() []ToolDecl {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ToolDecl(nil), s.toolDecls...)
}

// SendAudio forwards one 16k s16le mono chunk as the frozen §3
// input_audio_buffer.append (Base64 "audio" field; the child's 640-byte
// batching is a client-side choice — no vendor reframing, C-O6). Per §2,
// input is gated on session.updated: pre-ready chunks are dropped silently
// (session degradation is reported via EventError, never by failing the
// caller's chunk).
func (s *qwenSessionImpl) SendAudio(pcm16le []byte) error {
	if len(pcm16le) == 0 || !s.ready.Load() {
		return nil
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"type":  "input_audio_buffer.append",
		"audio": base64.StdEncoding.EncodeToString(pcm16le),
	})
	if err != nil {
		return nil
	}
	s.writeBytes(conn, payload) // write errors surface via the pump's EventError
	return nil
}

// AppendTurn is the Q-O2 degradation (A9 clause iv): conversation.item.create
// is documented ONLY for function_call_output/mcp_approval_response — there
// is NO text-message form, so mid-session text-turn append is
// omni.ErrUnsupported and NOTHING goes on the wire (the degradation is
// local-only; the session stays healthy).
func (s *qwenSessionImpl) AppendTurn(role, text string, interrupt bool) error {
	return fmt.Errorf("qwen: AppendTurn(role %q, %d chars) unsupported: conversation.item.create has no text-message form (Q-O2 NO): %w",
		role, len(text), omni.ErrUnsupported)
}

// InjectText: paraphrase hits the same Q-O2 gap as AppendTurn;
// verbatim has no hosted mechanism either (C-O5 hybrid = caller-side duck +
// local qwen3-TTS splice — the caller drives Duck itself). Both return
// omni.ErrUnsupported with no wire frame.
func (s *qwenSessionImpl) InjectText(text string, mode omni.InjectMode) error {
	return fmt.Errorf("qwen: InjectText(mode %s, %d chars) unsupported: no hosted text-turn mechanism (Q-O2 NO; C-O5 hybrid is caller-side): %w",
		mode, len(text), omni.ErrUnsupported)
}

// Interrupt maps C-O1 Interrupt → client response.cancel (§6/§12 pin).
func (s *qwenSessionImpl) Interrupt() error {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil || !s.ready.Load() {
		return nil
	}
	s.responding.Store(false)
	s.writeBytes(conn, qwenResponseCancel)
	return nil
}

// SetVADMode maps the C-O1 modes onto the §Pins turn_detection values:
// server → server_vad, semantic → semantic_vad (3.8 tier), manual →
// turn_detection:null (push-to-talk). On a LIVE session the change rides a
// fresh session.update (the same frozen builder as the handshake); before
// Connect it is stored for the handshake instead. An unsupported mode
// returns ErrUnsupported and leaves the prior mode untouched (brief T5
// graceful-degradation clause).
func (s *qwenSessionImpl) SetVADMode(m omni.VADMode) error {
	var wire any
	switch m {
	case omni.VADServer:
		wire = map[string]any{"type": "server_vad"}
	case omni.VADSemantic:
		wire = map[string]any{"type": "semantic_vad"}
	case omni.VADManual:
		wire = nil // §Pins: manual = turn_detection null (JSON null on the wire)
	default:
		return fmt.Errorf("qwen: VAD mode %q: %w", m, omni.ErrUnsupported)
	}
	s.mu.Lock()
	s.vadWire = wire
	conn := s.conn
	s.mu.Unlock()
	slog.Info(fmt.Sprintf("qwen omni mode=%s", m)) // brief T5 observation line (no payload)
	if conn == nil || !s.ready.Load() {
		return nil // applied at the next (re)connect handshake
	}
	// Best-effort on a live session: a rejected update surfaces as a
	// vendor error event via the pump, never by failing the caller.
	s.writeJSON(conn, s.sessionUpdatePayload())
	return nil
}

// Duck is the adapter-local output gate (orchestrator addendum 2026-11-29):
// mute suppresses EventAudioChunk DELIVERY while the session keeps
// streaming; unmute resumes. qwen has no vendor mute (wire doc §11 Duck
// row) — this gate is delivery-side, never a wire frame.
func (s *qwenSessionImpl) Duck(muted bool) error {
	s.ducked.Store(muted)
	return nil
}

// qwenCloneCapability is the adapter-LOCAL optional capability (leaf 05/03,
// type-assert pattern like omni.EventSource — the repo's rumbleFlusher
// idiom; the core gains nothing without a master amendment, same rule as
// 02/03). Branch 04's leg selection asserts it at USE SITES via the narrow
// interface
//
//	var cap interface{ SupportsClonedVoice() bool }
//	if c, ok := sess.(qwenCloneCapability); ok && c.SupportsClonedVoice() { … }
//
// to prefer qwen when an employee's profile requests a clone voice.
//
// Owner decision A1 (Q-O1, docs/research/qwen-omni-realtime-wire.md §10/§11):
// VERDICT YES — a DashScope-enrolled clone voice IS a legal realtime voice
// value, BUT only via qwen-voice-enrollment with target_model equal to the
// realtime model id; the repo's qwen3-TTS clone vc_ce7d47c6 does NOT carry
// over. The capability is therefore a MARKER of protocol capability, not a
// promise that any given VoiceID is enrolled: SupportsClonedVoice()==true
// means "this adapter forwards SessionConfig.VoiceID as the realtime voice
// and surfaces the vendor's rejection of an unenrolled/mismatched id as
// EventError (loud degrade)" — provisioning the enrolled qwen-omni-vc-* id
// is an operator/config action (the C-O2 omni_voice keys value), never code
// in this package.
type qwenCloneCapability interface{ SupportsClonedVoice() bool }

// SupportsClonedVoice reports that the qwen omni realtime session accepts an
// enrolled clone voice via SessionConfig.VoiceID (Q-O1 YES, A9). Asserted
// through qwenCloneCapability; never a compile dependency.
func (s *qwenSessionImpl) SupportsClonedVoice() bool { return true }

// Close tears the session down: cancel the pump, wait for the run
// goroutine (whose deferred close drains/closes the event stream), never
// fail the call. Idempotent.
func (s *qwenSessionImpl) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	close(s.done) // unblocks any emit/backoff BEFORE wg.Wait (no deadlock)
	// H12: drop retained tool calls + stop their fallback timers — a timer
	// firing after teardown must never write onto a dead conn.
	s.cancelPendingTools()
	s.wg.Wait() // run's deferred closeEventStream closes the stream
	return nil
}

// NegotiatedOutputRate reports the Q-O3 frozen output rate: 24000 Hz
// (16-bit mono PCM) — a per-vendor FACT, never a shared Gemini constant.
func (s *qwenSessionImpl) NegotiatedOutputRate() int { return qwenOutputRate }

// setConn swaps the live connection (run goroutine only).
func (s *qwenSessionImpl) setConn(conn *websocket.Conn) {
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
}

// isDone reports Close/ctx cancellation (non-blocking).
func (s *qwenSessionImpl) isDone() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// writeJSON marshals and writes one text frame (fire-and-forget: a write
// failure is DEBUG-logged; the read pump surfaces the dead conn as
// EventError, so callers never branch on the result — the error-handling
// hook bans `_ =` on the old signatures).
func (s *qwenSessionImpl) writeJSON(conn *websocket.Conn, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		slog.Debug("qwen omni: frame marshal failed", "err", err)
		return
	}
	s.writeBytes(conn, b)
}

// writeBytes writes one text frame; the session ctx bounds the write so a
// wedged socket degrades to an error, never a stuck pump. Fire-and-forget:
// failures DEBUG-log (never values) and the pump reports the dead conn.
func (s *qwenSessionImpl) writeBytes(conn *websocket.Conn, b []byte) {
	ctx, cancel := context.WithTimeout(s.ctx, qwenWriteTimeout)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		slog.Debug("qwen omni: frame write failed", "bytes", len(b), "err", err)
	}
}

// qwenDecodeB64 decodes the named Base64 field (Q-O3 audio deltas).
func qwenDecodeB64(m map[string]any, field string) ([]byte, bool) {
	v, ok := m[field].(string)
	if !ok || v == "" {
		return nil, false
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, false
	}
	return b, true
}

// qwenString extracts a string field tolerantly (missing = "").
func qwenString(v any) string {
	s, _ := v.(string)
	return s
}

// qwenErrorMessage renders the §9 vendor error payload tolerantly —
// error.type/code/message/param are quoted fields but never required.
func qwenErrorMessage(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	if e == nil {
		return "unspecified vendor error"
	}
	msg := qwenString(e["message"])
	if msg == "" {
		msg = qwenString(e["code"])
	}
	if msg == "" {
		msg = "unspecified vendor error"
	}
	if code := qwenString(e["code"]); code != "" && code != msg {
		return code + ": " + msg
	}
	return msg
}
