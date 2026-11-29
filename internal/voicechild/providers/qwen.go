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
	// auto-sends at response.function_call_arguments.done to complete the
	// frozen §8 round-trip (conversation.item.create + response.create).
	// The host tool lane learns of the call via the C-O1 EventToolCall.
	qwenToolAckOutput = "tool call accepted; result delivered by the host tool lane"
)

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

	done chan struct{} // closed once by Close; aborts every blocking select

	mu         sync.Mutex // guards conn + config below (fetch-only from callers)
	conn       *websocket.Conn
	ctx        context.Context    // session lifetime; never mutated after Connect
	cancel     context.CancelFunc // nil until Connect
	baseURL    string             // dialed VERBATIM (A9: never rebuilt)
	apiKey     string             // handshake header ONLY; never logged
	voiceID    string
	vadWire    any // turn_detection payload for the session.update builder
	closed     bool
	runStarted bool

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
func (s *qwenSessionImpl) Events() <-chan omni.Event {
	s.chMu.Lock()
	defer s.chMu.Unlock()
	if s.events == nil {
		s.events = make(chan omni.Event, qwenEventBuffer)
	}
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
func (s *qwenSessionImpl) closeEventStream() {
	s.chMu.Lock()
	if s.events != nil {
		close(s.events)
		s.events = make(chan omni.Event, qwenEventBuffer)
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
		s.emit(omni.Event{Kind: omni.EventToolCall, ID: callID, Name: name, Args: []byte(args)})
		// Frozen §8 round-trip, verbatim order: conversation.item.create
		// (function_call_output + call_id + output) then response.create.
		item := map[string]any{
			"type": "conversation.item.create",
			"item": map[string]any{
				"id":      qwenString(m["item_id"]),
				"type":    "function_call_output",
				"call_id": callID,
				"output":  qwenToolAckOutput,
			},
		}
		s.writeJSON(conn, item)
		s.writeJSON(conn, map[string]any{"type": "response.create"})
		s.closeEventStream() // the tool turn closed with the round-trip
	default:
		// Unknown vendor event: tolerated, never fatal (A9 type-only rule).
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
	return map[string]any{
		"type": "session.update",
		"session": map[string]any{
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
		},
	}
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
	s.wg.Wait()   // run's deferred closeEventStream closes the stream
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
