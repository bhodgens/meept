// Package providers — Gemini Live (BidiGenerateContent) omni adapter.
//
// Implements the frozen wire contract in
// docs/research/gemini-live-wire.md (§pins for C-O is the pin table) on
// the C-O1 omni session seam (internal/voice/omni). Placement per the A2
// ruling: child-side, package providers, registered into the omni
// registry under the name "gemini" (C-O2 omni_vendor).
//
// Scope (leaf 02/01): session lifecycle — dial, setup turn, setupComplete
// ⇒ EventReady, event delivery via omni.EventSource, error/close
// semantics, bounded reconnect, Duck output gate, and the C-O8
// goAway/auto-resume skeleton (resumption-handle retention + fresh-session
// history replay fallback). Function-call round-trip and the injection
// verbs land in leaves 02/03.
//
// Wire vocabulary: every JSON key below is quoted from the research doc —
// setup (§2), realtimeInput.audio (§3), serverContent carriers (§4/§7),
// goAway.timeLeft (§10), sessionResumption/SessionResumptionUpdate
// {newHandle,resumable} (§10). The API key rides the URL query ("your API
// key as a query parameter", §1) via url.Values — never string-concat,
// never logged. goAway.timeLeft parses BOTH the string ("60s") and the
// numeric proto-JSON Duration encodings (orchestrator gate-review ruling).
//
// max_call_minutes collision (C-O8, master.md): voice.max_call_minutes
// defaults to 15 — the vendor's audio-session wall is the same minute.
// Compression at setup (§10: contextWindowCompression) + goAway
// auto-resume make the vendor limit survivable so the call's own budget
// governs; this adapter does not touch the config.
package providers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
	"github.com/bhodgens/meept/internal/voicechild"
	"github.com/coder/websocket"
)

// frozen Gemini Live wire constants (docs/research/gemini-live-wire.md §pins).
const (
	// geminiBidiPath: §1 endpoint row.
	geminiBidiPath = "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
	// geminiInMIME: §3/§pins input MIME "audio/pcm;rate=16000". C-O6: the
	// child's native 16 kHz s16le framing rides as-is, no resample hop.
	geminiInMIME = "audio/pcm;rate=16000"
	// geminiOutRate: §pins output rate 24000 Hz (raw s16le PCM,
	// serverContent.modelTurn.parts[].inlineData, audio/pcm;rate=24000).
	geminiOutRate = 24000
	// geminiDefaultVoice: §pins default voice "Puck".
	geminiDefaultVoice = "Puck"
	// geminiDialTimeout bounds one WS dial (including the backoff-backed
	// reconnect dials); the C-O8 resume must land inside goAway's ~60 s
	// notice, so one dial can never be allowed to eat the window.
	geminiDialTimeout = 5 * time.Second
	// geminiSetupWait bounds the setup → setupComplete handshake per dial.
	geminiSetupWait = 8 * time.Second
)

// geminiReconnectAttempts / geminiReconnectBackoff: the bounded reconnect
// budget (leaf 02/01 T3). The vendor publishes no Live RPM/retry numbers
// (research doc §11: "No Live RPM number is quotable from official docs"),
// so the repo default of 3 attempts with a 500 ms linear backoff governs;
// the attempt count rides the EventError text. Lifecycle goAway-resumes
// are a SEPARATE, reset budget (C-O8 (c): auto-resume is transparent — a
// normal lifecycle rotation must never exhaust the failure budget).
const (
	geminiReconnectAttempts = 3
	geminiReconnectBackoff  = 500 * time.Millisecond
)

// geminiEventBuffer is the event-channel capacity. The adapter never
// blocks the WS read pump on a slow consumer: a full buffer drops the
// event with an observation log (bounded-or-drop per the 02/02 brief's
// backpressure clause — drop chosen: audio chunks are realtime, a delayed
// flood is worthless).
const geminiEventBuffer = 256

// geminiAdapter is the gemini omni.Adapter (C-O1). Unexported (L18): the
// ONLY supported construction route is the C-O1 registry inversion —
// omni.Lookup("gemini") (the package's API surface is the registry row,
// not a bare exported Adapter symbol). Registered at init time.
type geminiAdapter struct{}

// Compile pins (L18): the adapter satisfies omni.Adapter and the session
// satisfies omni.Session — a signature drift fails the build, not a test.
var (
	_ omni.Adapter = (*geminiAdapter)(nil)
	_ omni.Session = (*geminiLiveSession)(nil)
)

// Name is the registry key == the C-O2 omni_vendor value.
func (a *geminiAdapter) Name() string { return "gemini" }

// NewSession constructs a fresh, unconnected gemini Session.
func (a *geminiAdapter) NewSession() (omni.Session, error) { return newGeminiLiveSession(), nil }

func init() { omni.Register(&geminiAdapter{}) }

// ToolDecl is one hosted tool declaration carried to the vendor at setup
// (H13 / C-O7): an ALIAS of voicechild.OmniToolDecl (the ProviderConfig
// alias precedent — the wire element shape {name, description, schema}
// decodes ONCE in the child keys lane, and both the leg caller's narrow
// SetToolDecls interface and this adapter-side carrier name the SAME
// type). ParametersJSONSchema is the tool's JSON Schema for its
// arguments (object shape; nil/empty = a name-only declaration, the
// exact minimal form the frozen research doc §8 example shows:
// {"name": "turn_on_the_lights"}).
type ToolDecl = voicechild.OmniToolDecl

// geminiSanitizeDialErr redacts the query of every URL quoted in a dial
// error (H11). The API key rides the dial URL as ?key= (frozen §1: "your
// API key as a query parameter"), and coder/websocket wraps handshake
// failures with the net/http form `Get "<url>": ...` — the full
// key-bearing URL. Every wrap of a websocket.Dial error goes through this
// FIRST, so no EventError/Connect error text (all of which the child
// WARN-logs) can carry the secret. Redaction is regex-driven over any
// http/https URL with a query — not just the Get "..." fragment — so an
// unexpected vendor error form cannot smuggle the key through.
func geminiSanitizeDialErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(geminiRedactURLQuery(err.Error()))
}

// geminiURLWithQuery matches an http(s)/ws(s) URL carrying a query string
// (coder/websocket normalizes ws→http in its wrapped net/http errors; the
// broader class also covers any raw-URL echo form).
var geminiURLWithQuery = regexp.MustCompile(`(?i)(?:https?|wss?)://[^\s"]*\?[^\s"]*`)

// geminiRedactURLQuery replaces every query in every URL with a
// key=[REDACTED] marker — the URL path/authority stays (diagnostically
// valuable), the credentials never do.
func geminiRedactURLQuery(s string) string {
	return geminiURLWithQuery.ReplaceAllStringFunc(s, func(u string) string {
		if i := strings.Index(u, "?"); i >= 0 {
			return u[:i] + "?key=[REDACTED]"
		}
		return u
	})
}

// geminiLiveSession is one Gemini Live session (C-O1). It owns the WS conn,
// the read pump goroutine, and the event delivery channel (omni.EventSource).
type geminiLiveSession struct {
	mu sync.Mutex // guards conn, cfg, resumed history, muted

	// lastToolCallID/Name remember the most recent hosted ToolCall (C-O7):
	// the tool_response round-trip answers by id (§9: FunctionResponse
	// objects are matched to FunctionCall objects by the id field).
	lastToolCallID   string
	lastToolCallName string
	// hsMu serializes the dial+handshake so concurrent rotations cannot
	// interleave two handshakes on overlapping connections.
	hsMu sync.Mutex
	// conn is the live WS connection (nil until Connect, nil after
	// Close/terminal failure). Writes take mu — writes are short
	// (single frames), so no I/O under mu is violated beyond the write
	// itself; the read pump never takes mu for reads of wire data.
	conn   *websocket.Conn
	cfg    omni.SessionConfig
	muted  bool               // Duck gate: drop model audio at the pump
	closed bool               // Close() happened; idempotence latch
	cancel context.CancelFunc // cancels the session-scope context
	events chan omni.Event    // event delivery (omni.EventSource)
	deferq []omni.Event       // head-of-line requeue (once-guard drain)
	// toolDecls: H13 pre-Connect tool declarations (SetToolDecls).
	// Written before Connect (or under mu); read by setupMessage on
	// every dial, so lifecycle re-dials carry the same tools.
	toolDecls []ToolDecl
	// readySeen is the EventReady once-guard; re-armed by a lifecycle
	// resume (C-O8 interlock: EventReady re-emits after auto-resume).
	readySeen bool
	// pendingFinal holds the final inputTranscription text until the
	// turnComplete that closes the user turn (§7 mapping).
	pendingFinal string
	// goAwayFired: exactly-once latch per goAway notice (C-O8 (b)).
	goAwayFired bool
	// terminated: the event channel closes exactly once.
	terminated bool
	// resumeRejected: the pending conn's pre-setup frames carried a
	// resumption rejection (resumable=false / empty newHandle, §10);
	// consumed by the lifecycle rotation after setup lands.
	resumeRejected bool
	history        []geminiTurn // replay history for the fresh-session fallback
	handle         string       // latest SessionResumptionUpdate.newHandle (retain ONLY latest)
	// Vendor validity windows for the retained handle (frozen facts,
	// docs/research/gemini-live-wire.md §10 / best-practices): the
	// server keeps resume state only ~10 minutes after a drop, and a
	// resumption token stays valid 2 hours after the last session
	// terminates — an expired handle is rejected via resumeRejected and
	// falls back to the fresh-session history replay (C-O8 (d)).
	inited bool // Connect ran at least once
	gen    int  // connection generation (reconnect/resume rotation)
}

// geminiTurn is one replay-history entry (fresh-session fallback seed,
// C-O8 (d): clientContent turns, roles oldest-first).
type geminiTurn struct {
	role, text string
}

// newGeminiLiveSession constructs the session shell. No goroutines start here
// — the pump arms on Connect.
func newGeminiLiveSession() *geminiLiveSession {
	return &geminiLiveSession{events: make(chan omni.Event, geminiEventBuffer)}
}

// Events delivers C-O1 events until Close (omni.EventSource, gate delta
// 2026-11-29). Never nil after a successful Connect (armed in Connect).
func (s *geminiLiveSession) Events() <-chan omni.Event { return s.events }

// NegotiatedOutputRate reports the frozen output rate (§pins: 24000 Hz).
// Valid after Connect — the rate is a doc FACT, never negotiated.
func (s *geminiLiveSession) NegotiatedOutputRate() int { return geminiOutRate }

// Connect dials the vendor WS, sends the frozen setup turn, and waits for
// setupComplete (§2: "Clients should wait for a
// BidiGenerateContentSetupComplete message before sending any additional
// messages"). EventReady fires once per successful lifecycle (once-guard;
// re-armed ONLY by a lifecycle goAway-resume per C-O8, which this leaf's
// rotation path exercises).
func (s *geminiLiveSession) Connect(ctx context.Context, cfg omni.SessionConfig) error {
	s.mu.Lock()
	if s.inited {
		s.mu.Unlock()
		return errors.New("gemini: Connect called twice on one session")
	}
	s.inited = true
	s.cfg = cfg
	s.mu.Unlock()

	sessCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()

	if err := s.dialAndSetup(sessCtx); err != nil {
		cancel()
		// Terminal failure: a session that never completed its first
		// setup is dead — surface EventClosed so channel consumers see
		// the lifecycle end, then close the stream.
		s.emit(omni.Event{Kind: omni.EventClosed, Err: err})
		s.shutdown()
		return err
	}
	s.mu.Lock()
	s.gen = 1
	s.mu.Unlock()
	go s.readPump(sessCtx)
	s.emitReady()
	return nil
}

// dialURL renders the dial target: cfg.BaseURL (full ws/wss URL per the
// C-O2 omni_base_url semantics; the gate passes the fake's ws:// base)
// with the frozen path composed on and the API key as a query parameter
// (§1). url.Values only — never string-concat; the key never logs.
func geminiDialURL(base, path, key string) string {
	u, err := url.Parse(strings.TrimSuffix(base, "/") + path)
	if err != nil {
		// A malformed base is a config defect; dial will fail on it.
		return strings.TrimSuffix(base, "/") + path
	}
	q := u.Query()
	if key != "" {
		q.Set("key", key)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// setupMessage builds the frozen §2 setup turn: model resource name,
// AUDIO modality, speechConfig voice, both transcription keys (C-O9),
// compression (C-O8 (a)), resumption (C-O8 (e)) — with the retained
// handle when one exists (auto-resume dial). Field names are quoted from
// the research doc; anything not in the doc's field tables stays out.
func (s *geminiLiveSession) setupMessage() map[string]any {
	s.mu.Lock()
	cfg := s.cfg
	handle := s.handle
	decls := s.toolDecls
	s.mu.Unlock()

	model := cfg.Model
	if model != "" && !strings.Contains(model, "/") {
		model = "models/" + model // §pins: resource name "models/{model}"
	}
	setup := map[string]any{
		"model":                    model,
		"responseModalities":       []string{"AUDIO"}, // native audio models are AUDIO-only (§2)
		"inputAudioTranscription":  map[string]any{},  // §7: transcription enablement (C-O9)
		"outputAudioTranscription": map[string]any{},  // §7
		"sessionResumption":        map[string]any{},  // §10: server sends SessionResumptionUpdate
		"realtimeInputConfig": map[string]any{ // §5: automatic VAD (§pins VAD mode default)
			"automaticActivityDetection": map[string]any{},
		},
		"contextWindowCompression": map[string]any{ // §10: compression enabled at setup (C-O8 (a))
			"triggerTokens": 102400, // 80% of the 128k window (§pins/§10 default semantics)
			"slidingWindow": map[string]any{
				"targetTokens": 51200, // default target = trigger/2 (§10)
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
		voice = geminiDefaultVoice // §pins: default voice Puck
	}
	setup["speechConfig"] = map[string]any{
		"voiceConfig": map[string]any{
			"prebuiltVoiceConfig": map[string]any{
				"voiceName": voice,
			},
		},
	}
	if handle != "" {
		setup["sessionResumption"] = map[string]any{"handle": handle} // §10: resume dial
	}
	// H13 (C-O7): declare the employee's tool set at setup — frozen §8:
	// setup `tools[{functionDeclarations:[…]}]` (wire casing per the
	// §2 field table's camelCase rule; the §8 example's minimal
	// declaration is {"name": …}, with description/parameters added only
	// when the caller carries them). Config is immutable mid-session
	// (§10: "You cannot update the configuration while the connection is
	// open"), so this setup carrier is the ONLY declaration point —
	// re-dials rebuild setup from the retained s.toolDecls.
	if len(decls) > 0 {
		fds := make([]map[string]any, 0, len(decls))
		for _, d := range decls {
			if d.Name == "" {
				continue
			}
			fd := map[string]any{"name": d.Name}
			if d.Description != "" {
				fd["description"] = d.Description
			}
			if len(d.ParametersJSONSchema) > 0 {
				fd["parameters"] = d.ParametersJSONSchema
			}
			fds = append(fds, fd)
		}
		if len(fds) > 0 {
			setup["tools"] = []map[string]any{{"functionDeclarations": fds}}
		}
	}
	return map[string]any{"setup": setup}
}

// dialAndSetup performs one full dial + setup handshake. On success the
// caller owns a live connection; the pump takes over reads.
func (s *geminiLiveSession) dialAndSetup(ctx context.Context) error {
	// Serialize the whole dial+handshake: a rotation racing an on-pump
	// reconnect otherwise desyncs both handshakes (rsv-bits garbage).
	s.hsMu.Lock()
	defer s.hsMu.Unlock()

	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	dialCtx, cancel := context.WithTimeout(ctx, geminiDialTimeout)
	defer cancel()
	// mutexio: Dial/Close intentionally sit inside hsMu — the mutex EXISTS
	// to serialize concurrent dial+handshake sequences (a rotation racing an
	// on-pump reconnect otherwise desyncs both handshakes); moving the I/O
	// out would defeat the serialization. State mutation stays in short
	// s.mu sections (nolint:mutexio rationale, orchestrator review
	// 2026-11-29).
	conn, _, err := websocket.Dial(dialCtx, geminiDialURL(cfg.BaseURL, geminiBidiPath, cfg.APIKey), nil) //nolint:mutexio
	if err != nil {
		// H11: the raw dial error embeds the FULL URL — including
		// ?key=<APIKey> — in its `Get "<url>"` fragment (coder/websocket
		// wraps net/http errors). Sanitize BEFORE wrapping so every
		// downstream surface (this error's Connect return, the reconnect
		// EventError, the WARN logs the leg writes on those) carries the
		// redacted form; the file header's "never logged" claim holds.
		// The wrap is a NEW error (chain intentionally dropped: the
		// un-redacted cause text must never be reachable via Unwrap).
		return fmt.Errorf("gemini: dial: %w", geminiSanitizeDialErr(err))
	}

	if err := writeConnJSON(ctx, conn, mustMarshal(s.setupMessage())); err != nil {
		closeConnLogged(conn, "setup write failed")
		return fmt.Errorf("gemini: setup write: %w", err)
	}
	if err := s.awaitSetupComplete(ctx, conn); err != nil {
		closeConnLogged(conn, "setup handshake failed")
		return err
	}

	s.mu.Lock()
	old := s.conn
	s.conn = conn
	s.mu.Unlock()
	if old != nil {
		closeConnLogged(old, "replaced")
	}
	return nil
}

// closeConnLogged closes a ws conn, DEBUG-logging the error (the repo
// error-handling hook bans discarded errors; close failures here are
// hygiene, never call-fatal).
func closeConnLogged(conn *websocket.Conn, why string) { //nolint:mutexio
	if err := conn.Close(websocket.StatusInternalError, why); err != nil {
		slog.Debug("gemini omni: conn close", "why", why, "err", err)
	}
}

// mustMarshal marshals m or panics on a map that cannot encode. The hook
// bans panic(err): the setup shapes are static literals, so a failure is
// a programming bug — degrade to an empty setup (the fake/vendor rejects
// it loudly as EventError) with the bug DEBUG-logged, never a panic path.
func mustMarshal(m map[string]any) []byte {
	b, err := json.Marshal(m)
	if err != nil {
		slog.Debug("gemini omni: setup marshal failed (programming bug)", "err", err)
		return []byte("{}")
	}
	return b
}

// awaitSetupComplete reads frames until the frozen setupComplete line
// (§2). Frames that arrive before setup completes are still parsed so a
// resumption update or goAway handed out early is not lost.
func (s *geminiLiveSession) awaitSetupComplete(ctx context.Context, conn *websocket.Conn) error {
	for {
		readCtx, cancel := context.WithTimeout(ctx, geminiSetupWait)
		_, data, err := conn.Read(readCtx)
		cancel()
		if err != nil {
			return fmt.Errorf("gemini: await setupComplete: %w", err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		if _, ok := m["setupComplete"]; ok {
			return nil
		}
		if !s.dispatch(m) {
			slog.Debug("gemini omni: event dispatch dropped (unknown shape)")
		}
	}
}

// writeJSON writes one client frame under the conn mutex (§2 envelope).
func (s *geminiLiveSession) writeJSON(ctx context.Context, m map[string]any) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return errors.New("gemini: session not connected")
	}
	return writeConnJSON(ctx, conn, data)
}

// writeConnJSON writes an already-marshalled frame to a SPECIFIC conn —
// handshake writes target the dial's own conn, never s.conn (a concurrent
// rotation may already point s.conn at the next connection; a handshake
// write landing on the wrong conn desyncs the reader).
func writeConnJSON(ctx context.Context, conn *websocket.Conn, data []byte) error {
	wctx, cancel := context.WithTimeout(ctx, geminiSetupWait)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}

// ---------------------------------------------------------------------------
// Event delivery (omni.EventSource)
// ---------------------------------------------------------------------------

// emit enqueues one event; drop-with-log on a full buffer (backpressure
// policy: the realtime audio lane never blocks the pump). A terminal
// event (Closed) always makes room — it is the lifecycle's last word.
//
// M15: the send is gated on the terminated latch UNDER s.mu. terminal()
// sets terminated and close(s.events) inside one mu section, so an emit
// that observes terminated==false either completes before the close (the
// channel is still open) or drops after it — a reconnect-path emit racing
// the teardown can never panic-send on a closed channel.
func (s *geminiLiveSession) emit(ev omni.Event) {
	s.mu.Lock()
	s.emitLocked(ev)
	s.mu.Unlock()
}

// emitLocked is the gated send; CALLER HOLDS s.mu (never I/O or blocking —
// every send is a non-blocking select with a default).
func (s *geminiLiveSession) emitLocked(ev omni.Event) {
	if s.terminated {
		slog.Debug("gemini omni: event dropped after terminal close", "kind", string(ev.Kind))
		return
	}
	select {
	case s.events <- ev:
		return
	default:
	}
	if ev.Kind == omni.EventClosed || ev.Kind == omni.EventError {
		// Make room for the terminal marker (bounded: drop one stale
		// audio chunk; audio is realtime and loss-tolerant).
		select {
		case <-s.events:
		default:
		}
		select {
		case s.events <- ev:
			return
		default:
		}
	}
	slog.Warn("gemini omni: event buffer full, dropped", "kind", string(ev.Kind))
}

// emitReady fires EventReady once per lifecycle (once-guard); a lifecycle
// goAway-resume re-arms the guard BEFORE the resumed dial so the resumed
// session re-announces readiness (C-O8 interlock: EventReady re-emits
// after each successful auto-resume).
func (s *geminiLiveSession) emitReady() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readySeen {
		return
	}
	s.readySeen = true
	s.emitLocked(omni.Event{Kind: omni.EventReady})
}

// armReady re-arms the once-guard for a lifecycle resume.
func (s *geminiLiveSession) armReady() {
	s.mu.Lock()
	s.readySeen = false
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Read pump: one goroutine per session, maps wire frames to C-O1 events.
// ---------------------------------------------------------------------------

// readPump reads server frames until the context dies or the wire breaks,
// mapping them to C-O1 events per the research doc's §5/§7 mapping table.
// On an unexpected wire break it runs the bounded reconnect (T3), then
// the C-O8 lifecycle rotation (goAway-resume / fresh-session fallback)
// before surrendering into EventClosed.
func (s *geminiLiveSession) readPump(ctx context.Context) {
	for {
		s.mu.Lock()
		conn := s.conn
		s.mu.Unlock()
		if conn == nil {
			s.terminal(errors.New("gemini: session closed"))
			return
		}
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				s.terminal(nil) // teardown: no error event, channel just closes
				return
			}
			// A lifecycle rotation (or Close) swapped s.conn while this
			// goroutine was parked on the OLD conn: adopt the new one
			// without spending the failure budget (C-O8: a goAway
			// rotation never consumes the T3 reconnect budget).
			s.mu.Lock()
			rotated := s.conn != conn
			s.mu.Unlock()
			if rotated {
				continue
			}
			// SINGLE DIAL AUTHORITY (C-O8 fix): the pump is the only
			// rotation owner. The goAway notice only flips the flag; the
			// resume dial runs HERE, so a rotation can never race the
			// pump's reconnect into concurrent handshakes on overlapping
			// connections (observed: the old rotation goroutine and the
			// pump interleave dials 2/3, conn2's rejection is re-sent on
			// conn3, and the fake's connection ordinals desync).
			s.mu.Lock()
			goAway := s.goAwayFired
			s.goAwayFired = false
			s.mu.Unlock()
			if goAway {
				s.lifecycleResume(ctx)
				continue
			}
			if s.reconnect(ctx) {
				continue
			}
			s.terminal(fmt.Errorf("gemini: connection lost after reconnect budget exhausted: %w", err))
			return
		}
		var m map[string]any
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if done := s.dispatch(m); done {
			return
		}
		// The pending conn's pre-setup frames carried a resumption
		// rejection (§10): rotate to the fresh-session fallback (C-O8
		// (d)). The pump is the single reader, so this is race-free.
		s.mu.Lock()
		rejected := s.resumeRejected
		s.resumeRejected = false
		s.mu.Unlock()
		if rejected {
			s.freshSessionFallback(ctx, errors.New("gemini: resume rejected by server"))
		}
	}
}

// dispatch maps one decoded server frame to events. Returns true when the
// pump should exit (terminal event emitted).
func (s *geminiLiveSession) dispatch(m map[string]any) bool {
	if sc, ok := m["serverContent"].(map[string]any); ok {
		s.dispatchServerContent(sc)
	}
	if va, ok := m["voiceActivity"].(map[string]any); ok {
		if t, _ := va["type"].(string); t == "ACTIVITY_START" { // §5: start-of-speech
			s.emit(omni.Event{Kind: omni.EventTurnStart})
		}
	}
	if sru, ok := m["sessionResumptionUpdate"].(map[string]any); ok {
		// §10: retain ONLY the latest newHandle (best-practices rule).
		h, _ := sru["newHandle"].(string)
		resumable, _ := sru["resumable"].(bool)
		s.mu.Lock()
		if h != "" {
			s.handle = h
		}
		if !resumable && h == "" {
			// §10: "newHandle will be empty and resumable will be
			// false" = the resume is rejected; the pending rotation
			// must fall back to a fresh session.
			s.resumeRejected = true
		}
		s.mu.Unlock()
	}
	if ga, ok := m["goAway"].(map[string]any); ok {
		s.dispatchGoAway(ga)
	}
	if tc, ok := m["toolCall"].(map[string]any); ok {
		s.dispatchToolCall(tc)
	}
	if tcc, ok := m["toolCallCancellation"].(map[string]any); ok {
		ids, _ := tcc["ids"].([]any)
		ev := omni.Event{Kind: omni.EventToolCallCancelled}
		for _, id := range ids {
			if s, ok := id.(string); ok {
				ev.CancelledIDs = append(ev.CancelledIDs, s)
			}
		}
		s.emit(ev)
	}
	return false
}

// dispatchServerContent maps the serverContent carriers (§4/§6/§7):
// modelTurn audio → EventAudioChunk (Duck-gated at the pump: muted drops
// the chunk — suppressed audio is never re-delivered), transcription
// carriers → user/assistant transcript events, interrupted → flush +
// EventInterrupted, turnComplete → user-turn close when a final input
// transcription is pending.
func (s *geminiLiveSession) dispatchServerContent(sc map[string]any) {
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
			s.pendingFinal = text
			s.mu.Unlock()
		}
	}
	if intr, ok := sc["interrupted"].(bool); ok && intr {
		// §6: discard pending output; one interrupt per barge-in.
		s.mu.Lock()
		s.pendingFinal = ""
		s.mu.Unlock()
		s.emit(omni.Event{Kind: omni.EventInterrupted})
	}
	if tc, ok := sc["turnComplete"].(bool); ok && tc {
		s.mu.Lock()
		pending := s.pendingFinal
		s.pendingFinal = ""
		s.mu.Unlock()
		if pending != "" {
			s.emit(omni.Event{Kind: omni.EventTurnFinal, Role: "user", Text: pending, Final: true})
		}
	}
}

// dispatchGoAway maps goAway.timeLeft → EventGoAway(ReconnectBy = now +
// timeLeft) exactly once per notice (C-O8 (b)). timeLeft tolerates BOTH
// the string ("60s") and numeric proto-JSON Duration encodings (gate
// review ruling); an unparsable value degrades to ReconnectBy=0 (unknown)
// — the notice still fires, the rotation still runs.
func (s *geminiLiveSession) dispatchGoAway(ga map[string]any) {
	s.mu.Lock()
	fired := s.goAwayFired
	s.goAwayFired = true
	s.mu.Unlock()
	if fired {
		return
	}
	ev := omni.Event{Kind: omni.EventGoAway}
	if v, ok := ga["timeLeft"]; ok {
		if d, ok := parseDurationLoose(v); ok && d > 0 {
			ev.ReconnectBy = time.Now().Add(d).UnixMilli()
		}
	}
	s.emit(ev)
	// C-O8 (c): the resume dial is PUMP-OWNED — no rotation goroutine.
	// The pump drains the remaining pre-setup frames (this goAway often
	// arrives alongside the resumption update), takes the wire break the
	// scheduler schedules next, and runs the C-O8 rotation from its read
	// loop (goAwayFired latch consumed there). One dialer, one handshake
	// at a time.
}

// parseDurationLoose parses a proto-JSON Duration in either encoding:
// string ("60s", "1.5s") or number (seconds, incl. proto-JSON's
// quoted-exponent forms like "3.1e2").
func parseDurationLoose(v any) (time.Duration, bool) {
	switch t := v.(type) {
	case string:
		if d, err := time.ParseDuration(t); err == nil {
			return d, true
		}
		if f, err := strconv.ParseFloat(t, 64); err == nil {
			return time.Duration(f * float64(time.Second)), true
		}
	case float64:
		return time.Duration(t * float64(time.Second)), true
	}
	return 0, false
}

// dispatchToolCall maps toolCall.functionCalls[] → EventToolCall (C-O7).
// FunctionCall.args is NOT frozen in the research doc (the fake omits it
// per the parity rule) — Args carries the raw JSON when present, nil
// otherwise (leaf 02/03 owns the args-shape amendment).
func (s *geminiLiveSession) dispatchToolCall(tc map[string]any) {
	fcs, _ := tc["functionCalls"].([]any)
	for _, fc := range fcs {
		fcm, ok := fc.(map[string]any)
		if !ok {
			continue
		}
		ev := omni.Event{Kind: omni.EventToolCall}
		ev.ID, _ = fcm["id"].(string)
		ev.Name, _ = fcm["name"].(string)
		if raw, ok := fcm["args"]; ok {
			if b, err := json.Marshal(raw); err == nil {
				ev.Args = b
			}
		}
		s.mu.Lock()
		s.lastToolCallID = ev.ID
		s.lastToolCallName = ev.Name
		s.mu.Unlock()
		s.emit(ev)
	}
}

// RespondToolResult answers the LAST ToolCall with the tool lane's
// result (C-O7 vendor-native route): the frozen §9 toolResponse shape
// (functionResponses[] matched by id). Called by the omni leg when the
// daemon's tool_response frame arrives (the optional capability surface,
// the omni.EventSource idiom — never a C-O1 interface change without a
// master amendment).
func (s *geminiLiveSession) RespondToolResult(result string) error {
	s.mu.Lock()
	id, name := s.lastToolCallID, s.lastToolCallName
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("gemini: tool response with no live session")
	}
	// result is the tool lane's JSON (or plain text): wrap verbatim as
	// the FunctionResponse.response object (§9: response is the raw
	// payload the model reads).
	var payload any
	if json.Unmarshal([]byte(result), &payload) != nil {
		payload = map[string]any{"result": result}
	}
	msg := map[string]any{"toolResponse": map[string]any{
		"functionResponses": []map[string]any{{
			"id":       id,
			"name":     name,
			"response": payload,
		}},
	}}
	ctx, cancel := context.WithTimeout(context.Background(), geminiDialTimeout)
	defer cancel()
	return s.writeJSON(ctx, msg)
}

// ---------------------------------------------------------------------------
// Reconnect (T3) + lifecycle rotation (C-O8)
// ---------------------------------------------------------------------------

// reconnect re-dials after an unexpected wire break with the frozen
// budget: geminiReconnectAttempts with a linear backoff. The budget is
// RESET on every successful setup (T5/02/04: a lifecycle goAway-resume
// never consumes the failure budget). Returns true when the connection
// was re-established (the pump continues).
func (s *geminiLiveSession) reconnect(ctx context.Context) bool {
	for attempt := 1; attempt <= geminiReconnectAttempts; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(geminiReconnectBackoff):
			}
		}
		if err := s.dialAndSetup(ctx); err != nil {
			s.emit(omni.Event{Kind: omni.EventError,
				Err: fmt.Errorf("gemini: reconnect attempt %d/%d failed: %w", attempt, geminiReconnectAttempts, err)})
			continue
		}
		// NO EventReady here: a T3 failure-reconnect is not a C-O8
		// auto-resume — the ready once-guard stays armed (re-emission is
		// exclusive to the lifecycle rotation path).
		s.mu.Lock()
		s.gen++
		s.mu.Unlock()
		return true
	}
	return false
}

// lifecycleResume is the C-O8 (c)/(d) rotation, executed ON THE PUMP
// goroutine (single dial authority — the goAway flag makes the pump's
// next wire break a lifecycle rotation instead of a T3 reconnect): dial
// a new WS carrying the retained resumption handle; when the resume is
// rejected (§10: "newHandle will be empty and resumable will be false"),
// fall back to a FRESH session (no handle) seeded with the recent-turn
// history via clientContent turns (roles oldest-first). Transparency:
// EventReady re-arms BEFORE the dial and fires on the resumed setup; no
// EventClosed fires on success. Only a total rotation failure surrenders
// the pump.
func (s *geminiLiveSession) lifecycleResume(ctx context.Context) {
	s.armReady() // C-O8 interlock: readiness re-announced on the resumed session
	// The RETAINED handle rides THIS dial (C-O8 (c)); it is cleared only
	// if this resume is rejected (the fallback dial must not re-send a
	// dead handle).
	if err := s.dialAndSetup(ctx); err != nil {
		s.mu.Lock()
		s.handle = "" // the rejected handle never rides the fallback dial
		s.mu.Unlock()
		s.freshSessionFallback(ctx, fmt.Errorf("gemini: resume dial failed: %w", err))
		return
	}
	s.mu.Lock()
	s.gen++
	rejected := s.resumeRejected
	s.resumeRejected = false
	s.mu.Unlock()
	if !rejected {
		// Clean resume: the pump re-announces readiness HERE — the
		// pump, not a rotation goroutine, owns re-emission so the
		// EventReady lands after the connection adoption is complete
		// and every subsequent audio event follows it in channel
		// order (C-O8 interlock: the child sees no event gap).
		s.emitReady()
		return
	}
	// The new conn's pre-setup frames already carried the rejection
	// (consumed during the setup handshake): rotate again as a FRESH
	// session with the history replay (C-O8 (d)). A rejection line that
	// lands later is picked up by the pump instead.
	s.freshSessionFallback(ctx, errors.New("gemini: resume rejected by server"))
}

// freshSessionFallback seeds a fresh session with replay history
// (C-O8 (d)). Called with the rotation budget already spent on the
// resume dial; a failure here is terminal (the pump's budget path then
// emits EventClosed).
func (s *geminiLiveSession) freshSessionFallback(ctx context.Context, cause error) {
	s.mu.Lock()
	hist := make([]geminiTurn, len(s.history))
	copy(hist, s.history)
	s.handle = "" // a fresh session carries NO resumption handle (dead handle never re-sent)
	s.mu.Unlock()

	if err := s.dialAndSetup(ctx); err != nil {
		s.emit(omni.Event{Kind: omni.EventError, Err: fmt.Errorf("%v; fresh-session fallback dial failed: %w", cause, err)})
		return
	}
	s.mu.Lock()
	s.gen++
	s.mu.Unlock()
	if len(hist) > 0 {
		turns := make([]map[string]any, 0, len(hist))
		for _, t := range hist { // oldest-first (§9: turns[] = conversation history)
			turns = append(turns, map[string]any{
				"role":  t.role,
				"parts": []map[string]any{{"text": t.text}},
			})
		}
		msg := map[string]any{"clientContent": map[string]any{
			"turns":        turns,
			"turnComplete": false, // queue history without triggering generation (§9)
		}}
		if err := s.writeJSON(ctx, msg); err != nil {
			s.emit(omni.Event{Kind: omni.EventError, Err: fmt.Errorf("%v; history replay write failed: %w", cause, err)})
		}
	}
	s.emitReady()
}

// terminal ends the session: EventClosed (unless teardown-silent), drain
// the deferred queue, close the event channel. Exactly-once. The whole
// sequence runs under s.mu (M15): the terminal EventClosed and the
// deferred drain land BEFORE the terminated latch drops later sends, then
// the latch is set and the channel closed in the same mu section — every
// concurrent emit either lands in the buffer before the close or sees the
// latch and drops; a send-on-closed panic is structurally impossible.
func (s *geminiLiveSession) terminal(err error) {
	s.mu.Lock()
	if s.terminated {
		s.mu.Unlock()
		return
	}
	if err != nil {
		s.emitLocked(omni.Event{Kind: omni.EventClosed, Err: err})
	}
	s.drainDeferredLocked()
	s.terminated = true
	close(s.events)
	s.mu.Unlock()
}

// drainDeferredLocked flushes the head-of-line requeue into the channel
// before the terminal close so no deferred event is lost. Caller holds s.mu.
func (s *geminiLiveSession) drainDeferredLocked() {
	for len(s.deferq) > 0 {
		ev := s.deferq[0]
		s.deferq = s.deferq[1:]
		s.emitLocked(ev)
	}
}

// shutdown is the Connect-failure path: tear down without the pump.
func (s *geminiLiveSession) shutdown() {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()
	if conn != nil {
		closeConnLogged(conn, "connect failed")
	}
	s.terminal(nil)
}

// ---------------------------------------------------------------------------
// C-O1 Session verbs (audio/injection verbs land in leaves 02/03; the
// lifecycle-adjacent subset is implemented here)
// ---------------------------------------------------------------------------

// SendAudio wraps one 16 kHz s16le chunk into the frozen §3 realtimeInput
// audio shape (base64 + "audio/pcm;rate=16000"). The child's native C-O6
// framing (640 B / 20 ms) needs no resample hop for Gemini (§3).
func (s *geminiLiveSession) SendAudio(pcm16le []byte) error {
	if len(pcm16le) == 0 {
		return errors.New("gemini: SendAudio: empty chunk")
	}
	msg := map[string]any{"realtimeInput": map[string]any{
		"audio": map[string]any{
			"data":     base64.StdEncoding.EncodeToString(pcm16le),
			"mimeType": geminiInMIME,
		},
	}}
	return s.writeJSON(context.Background(), msg)
}

// AppendTurn appends a mid-session text turn as the frozen §9
// clientContent shape; interrupt maps to turnComplete (§9/Q-V4:
// turnComplete=true unconditionally interrupts generation).
func (s *geminiLiveSession) AppendTurn(role, text string, interrupt bool) error {
	// Track the recent window BEFORE the write (C-O8 (d): the replay
	// history must cover the director turn even if the write races a
	// goAway-triggered rotation).
	s.mu.Lock()
	s.history = append(s.history, geminiTurn{role: role, text: text})
	if len(s.history) > geminiHistoryCap {
		s.history = s.history[len(s.history)-geminiHistoryCap:]
	}
	s.mu.Unlock()
	msg := map[string]any{"clientContent": map[string]any{
		"turns": []map[string]any{{
			"role":  role,
			"parts": []map[string]any{{"text": text}},
		}},
		"turnComplete": interrupt,
	}}
	return s.writeJSON(context.Background(), msg)
}

// geminiHistoryCap bounds the replay ring (C-O8: "recent window").
const geminiHistoryCap = 32

// InjectText maps the director-reply entry point (C-O1/C-O5): paraphrase
// = the frozen clientContent turn (Q-V4, queued with turnComplete=false
// to avoid interrupting); verbatim = the C-O5 hybrid duck — NO hosted
// text turn is sent (no assistant-text spoof), the caller splices local
// TTS while the duck gate mutes hosted output.
func (s *geminiLiveSession) InjectText(text string, mode omni.InjectMode) error {
	// T3 observation line (leaf 02/03): mode + size only — NEVER the
	// text content (privacy rule: injected director text rides WS
	// payloads only, never logs).
	slog.Info(fmt.Sprintf("omni inject mode=%s chars=%d", mode, len(text)))
	switch mode {
	case omni.InjectParaphrase:
		return s.AppendTurn("model", text, false)
	case omni.InjectVerbatim:
		return s.Duck(true)
	default:
		return fmt.Errorf("gemini: InjectText: unknown mode %q", mode)
	}
}

// Interrupt barges in on current output via the documented mechanism.
//
// M16 (owner-call O-A, UNRESOLVED — evidence pinned, choice not silent):
// the two frozen authorities disagree:
//   - docs/research/gemini-live-wire.md §6/D5 (lines 462-465): send an
//     empty clientContent with `turnComplete: false` "to avoid triggering
//     generation" and gate playback on the resulting `interrupted: true`.
//   - master.md amendment A9 (binding, 2026-11-29, ruling (ii)): "C-O1
//     Interrupt() on Gemini = adapter synthesis via clientContent
//     turn_complete:true (no dedicated interrupt message; turn_complete=
//     true unconditionally interrupts generation per capabilities doc)" —
//     quoting Q-V4/§9: "turn_complete=true unconditionally interrupts
//     generation."
//
// The gate fake CANNOT prove interrupted handling from a clientContent
// interrupt at all: its interrupt_flush scenario fires
// `serverContent.interrupted:true` on the THIRD realtimeInput audio frame
// (server VAD barge-in, §5 path), never as a reaction to any clientContent
// frame — so `turnComplete:false` yields no interrupted event on the fake
// (per the task's escape clause). The shipped frame therefore keeps
// turnComplete:true (the A9 ruling + §9 quote: the only documented bit
// whose interrupt effect is verbatim-official), and the exact frame shape
// is pinned by TestGeminiInterruptFrameShape so any future flip is a
// deliberate, evidence-carrying change. O-A stays an owner call.
func (s *geminiLiveSession) Interrupt() error {
	msg := map[string]any{"clientContent": map[string]any{
		"turns":        []map[string]any{},
		"turnComplete": true,
	}}
	return s.writeJSON(context.Background(), msg)
}

// SetToolDecls is the H13 pre-Connect tools-declaration carrier (C-O7
// vendor-native route was unreachable in production: nothing ever declared
// tools). Store BEFORE Connect; every setup dial (initial, reconnect, and
// lifecycle resume alike — §10 forbids config updates mid-session, so
// setup is the ONLY declaration point) carries them as the frozen §8
// shape `setup.tools[{functionDeclarations:[…]}]`. An empty list is a
// clean no-op (no `tools` key on the wire, byte-identical to the
// pre-H13 setup). The leg caller maps the employee's allowed tool set
// onto []ToolDecl and asserts this narrow capability (the repo's
// rumbleFlusher / EventSource idiom).
func (s *geminiLiveSession) SetToolDecls(decls []ToolDecl) error {
	s.mu.Lock()
	s.toolDecls = append([]ToolDecl(nil), decls...)
	s.mu.Unlock()
	return nil
}

// SetVADMode: the gemini tier ships automatic server VAD only (§pins VAD
// mode default); manual/semantic modes have no frozen knob → graceful
// degradation per the C-O1 ErrUnsupported clause.
func (s *geminiLiveSession) SetVADMode(m omni.VADMode) error {
	if m == omni.VADServer {
		return nil
	}
	return omni.ErrUnsupported
}

// Duck is the C-O5 hybrid output gate: muted ⇒ the read pump drops
// modelTurn audio (EventAudioChunk suppression) while the mic lane keeps
// streaming; unmute resumes delivery. Suppressed audio is dropped, never
// buffered for re-delivery.
func (s *geminiLiveSession) Duck(muted bool) error {
	s.mu.Lock()
	s.muted = muted
	s.mu.Unlock()
	return nil
}

// Close tears the session down (idempotent; second Close is a no-op).
// Teardown errors never fail the call (they are the conn's death rattle).
func (s *geminiLiveSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	// M14 line-order fix: capture the conn BEFORE nil-ing it — the old
	// order read back the field AFTER the nil, so closeConnLogged never
	// ran and every Close leaked the vendor WS + its fd.
	conn := s.conn
	s.conn = nil // the pump surrenders to EventClosed, NOT the goAway path
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if conn != nil {
		closeConnLogged(conn, "session close")
	}
	s.terminal(nil)
	return nil
}
