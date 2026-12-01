// speechcpp.go — the concrete Contract CA adapter for the Haru duplex
// engine (leaf 02 T2/T3; wire truth frozen from the spike, executable
// spec: internal/voicechild/haru_fake_test.go).
//
// CA wire summary (frozen):
//   - dial ws://addr/v1/dialogue
//   - ONE flat JSON text start message {type,start,sample_rate:16000,
//     voice,language,temperature} — NEVER a nested options object (the
//     live server rejects the nested shape; spike flat-fields pin)
//   - binary L16@16k feed frames, paced by the CALLER (server accepts
//     16k natively and resamples to its 24k output side; spike OQ1)
//   - server: "started" ready reply; per feed frame a text event AHEAD
//     of its binary audio frame (3200-sample s16le@24k chunks); on the
//     polite {"type":"hang_up"} an {"type":"end","frames":N} echo
//   - ONE conversation per server instance (409 on a second dial; CH4
//     is the pool that makes that limit survivable)
package haru

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// adapterName is the registry key of the CA adapter (CH3: Name() =
// "speechcpp"; the value leaf 04's leg switch resolves through
// Lookup).
const adapterName = "speechcpp"

// init registers the speechcpp adapter at package init (the omni
// registry convention: registration is init-time only, A2 placement
// pin — doc.go). A duplicate registration anywhere on the import chain
// panics at process start, never mid-call.
func init() {
	Register(&speechcppAdapter{})
}

// startMessage is the FLAT CA start payload (spike flat-fields pin).
// Field order matters only for readability; flatness is the pin — a
// nested options object is a CA violation the server rejects, pinned
// by speechcpp_test.go (flat-start regression pin).
type startMessage struct {
	Type        string  `json:"type"`
	SampleRate  int     `json:"sample_rate"` // 16000: the CA native input rate (spike OQ1)
	Voice       string  `json:"voice,omitempty"`
	Language    string  `json:"language,omitempty"`
	Temperature float64 `json:"temperature"`
	Card        string  `json:"card,omitempty"` // compact HaruCardConfig JSON; "" = none
}

// hangupMessage is the polite CA close payload.
const hangupJSON = `{"type":"hang_up"}`

// haruDialPath is the CA dialogue route (speechcpp.go header: dial
// ws://addr/v1/dialogue). The daemon keys wire and the engine pool emit
// BARE ws://host:port range-head addresses, so the dial site appends the
// route when the URL carries no path (bughunt 2026-11-30 H3).
const haruDialPath = "/v1/dialogue"

// normalizeDialAddr appends the CA dialogue route when the dial URL has
// no path. An explicit path (an operator-configured addr) is dialed
// VERBATIM. Both ws:// and http:// schemes are handled (coder/websocket
// accepts http/https as ws/wss aliases); an unparseable addr falls back
// to plain path concatenation so the failure surfaces at the dial.
func normalizeDialAddr(addr string) string {
	u, err := url.Parse(addr)
	if err != nil || u.Path == "" {
		return strings.TrimRight(addr, "/") + haruDialPath
	}
	if u.Path != "/" {
		return addr // explicit path: keep it verbatim
	}
	u.Path = haruDialPath
	return u.String()
}

// eventBuffer is the Events() channel capacity (CH3: >=64,
// drop-oldest on overflow — a slow consumer never blocks the read
// pump; monitor-tap discipline).
const eventBuffer = 64

// speechcppAdapter is the CA adapter (CH3 Adapter). It is stateless —
// NewSession builds independent sessions (the omniAdapterFunc mount
// shape, omni_leg.go:112 precedent).
type speechcppAdapter struct{}

// Name is the registry key (CH3).
func (speechcppAdapter) Name() string { return adapterName }

// NewSession builds a Session bound to addr. The addr is the fallback
// dial target; SessionConfig.Addr (leaf 04's per-call keys value)
// overrides it when non-empty (the CH3 NewSession(addr) factory shape).
func (speechcppAdapter) NewSession(addr string) Session {
	return newSpeechcppSession(addr)
}

// newSpeechcppSession builds one unconnected CA session.
func newSpeechcppSession(addr string) *speechcppSession {
	return &speechcppSession{
		defaultAddr: addr,
		events:      make(chan Event, eventBuffer),
		pumpDone:    make(chan struct{}), // closed pre-Connect; reopened on Connect
	}
}

// speechcppSession is one live CA dialogue. CONCURRENCY CONTRACT (the
// omni Session posture): ONE driver goroutine calls
// Connect/Feed/Duck/Resume/Close sequentially; the read pump is the
// only other goroutine. Wire writes are additionally serialized by
// writeMu so a Close from teardown never interleaves a Feed. Duck is
// an atomic flag read by BOTH the feed path (zero-feed half) and the
// pump (audio-suppression half) — atomic vs concurrent Feed, spike
// OQ2.
type speechcppSession struct {
	defaultAddr string

	writeMu sync.Mutex
	conn    *websocket.Conn

	duck atomic.Bool // Duck = suppress model audio + zero-feed (both halves)

	events    chan Event
	dropCount atomic.Int64 // WARN counter for drop-oldest overflow

	hangUpOnce sync.Once // the wire hang_up fires exactly once
	closedOnce sync.Once // EventClosed emitted exactly once
	pumpDone   chan struct{}
}

// Connect dials the CA route, sends the FLAT start message, waits for
// the "started" reply, then starts the read pump (CA; CH3 Connect).
func (s *speechcppSession) Connect(ctx context.Context, cfg SessionConfig) error {
	addr := cfg.Addr
	if addr == "" {
		addr = s.defaultAddr
	}
	if addr == "" {
		return errors.New("haru: no dial address (SessionConfig.Addr and NewSession addr both empty)")
	}
	// The single dial chokepoint (CH3 route): the daemon keys wire and
	// the engine pool emit bare ws://host:port addresses, so a path-less
	// URL gains the CA dialogue route here; an addr that already carries
	// a path is dialed verbatim (bughunt 2026-11-30 H3).
	dialAddr := normalizeDialAddr(addr)
	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	c, _, err := websocket.Dial(dialCtx, dialAddr, nil) //nolint:bodyclose // coder/websocket returns the conn, not a body
	dialCancel()
	if err != nil {
		return fmt.Errorf("haru: dial %s: %w", dialAddr, err)
	}
	s.conn = c

	// The FLAT start (CA: NEVER a nested options object — the server
	// rejects the nested shape; the flat-fields pin).
	start := startMessage{
		Type:        "start",
		SampleRate:  16000, // CA native input rate; server resamples (spike OQ1)
		Voice:       cfg.VoiceRef,
		Language:    cfg.Language,
		Temperature: cfg.Temperature,
		Card:        cfg.Card,
	}
	raw, err := json.Marshal(start)
	if err != nil {
		if cerr := c.Close(websocket.StatusInternalError, "start marshal"); cerr != nil {
			slog.Debug("haru: close after start-marshal failure", "err", cerr)
		}
		return fmt.Errorf("haru: marshal start: %w", err)
	}
	if err := s.writeText(ctx, raw); err != nil {
		return fmt.Errorf("haru: send start: %w", err)
	}

	// Await the CA "started" reply before declaring the session usable.
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			return fmt.Errorf("haru: await started: %w", err)
		}
		if typ != websocket.MessageText {
			continue // pre-ready binary frames are dropped, not buffered
		}
		var m struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.Type == "started" {
			// CH3: EventReady signals the session is usable — emitted
			// the moment the CA "started" frame arrives, BEFORE the
			// read pump starts (a consumer reading Events() must see
			// Ready first; the pump's later events queue behind it).
			s.emitEvent(Event{Kind: EventReady})
			break
		}
	}

	// The read pump: the ONLY goroutine this package owns (leaf 02
	// scope note; lifecycle/spawn belongs to leaf 03).
	done := make(chan struct{})
	s.pumpDone = done
	pumpCtx, cancel := context.WithCancel(context.Background())
	go func() {
		defer close(done)
		defer cancel()
		s.pump(pumpCtx)
	}()
	return nil
}

// pump reads CA messages and maps them onto the semantic event kinds
// (A1 discipline: CA wire -> CH3 kinds, never the reverse). CA
// ordering note: a text event arrives AHEAD of its audio frame, so
// EventSelfText describes the NEXT frame's audio (frozen spike fact).
func (s *speechcppSession) pump(ctx context.Context) {
	for {
		typ, data, err := s.conn.Read(ctx)
		if err != nil {
			s.emitClosed(err) // socket/server close and error ends unify here
			return
		}
		switch typ {
		case websocket.MessageBinary:
			s.deliverBinary(data)
		case websocket.MessageText:
			var m struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch m.Type {
			case "text":
				s.emitEvent(Event{Kind: EventSelfText, Text: m.Text})
			case "end":
				// The CA end frame (the hang_up echo): terminal, clean.
				s.emitClosed(nil)
				return
			case "interrupted":
				// Reserved mapping for the server-side barge-in pattern
				// (spike OQ4 duplex listening); the CA fake does not pin it.
				s.emitEvent(Event{Kind: EventInterrupted})
			}
		}
	}
}

// deliverBinary maps one CA binary frame onto EventModelAudio (Duck
// half (a) lives here: model audio is suppressed while ducked — the
// audio-suppression half of the atomic duck flag).
func (s *speechcppSession) deliverBinary(data []byte) {
	if s.duck.Load() {
		return // Duck half (a): model audio suppressed while ducked
	}
	s.emitEvent(Event{Kind: EventModelAudio, Audio: append([]byte(nil), data...)})
}

// Feed writes one L16@16k chunk. While ducked the payload is replaced
// with same-length zero bytes: the feed loop keeps pacing (spike OQ2 —
// stopping the feed alone does not silence Haru) but feeds silence
// (the duck pin reads all-zero payloads at the server). Paced by the
// CALLER (CH3).
func (s *speechcppSession) Feed(ctx context.Context, userPCM []byte) error {
	if s.conn == nil {
		return errors.New("haru: Feed before Connect")
	}
	payload := userPCM
	if s.duck.Load() {
		payload = make([]byte, len(userPCM)) // Duck half (b): zero-feed, pacing preserved
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.Write(ctx, websocket.MessageBinary, payload)
}

// Duck atomically engages both halves: model audio suppression (pump)
// and zero-feed switching (Feed). Atomic vs concurrent Feed via the
// atomic.Bool (spike OQ2).
func (s *speechcppSession) Duck(_ context.Context) error {
	s.duck.Store(true)
	return nil
}

// Resume restores both Duck halves (real feed + model audio delivery).
func (s *speechcppSession) Resume(_ context.Context) error {
	s.duck.Store(false)
	return nil
}

// Events returns the buffered semantic event channel (CH3: >=64,
// drop-oldest with a WARN counter — emitEvent enforces it).
func (s *speechcppSession) Events() <-chan Event {
	return s.events
}

// Close performs the polite CA hang_up then the socket close. The
// read pump observes the close, emits EventClosed exactly once, and
// Close joins it (bounded wait — a wedged socket must not hang
// teardown; the child-side 2 s write-deadline posture).
func (s *speechcppSession) Close() error {
	var closeErr error
	s.hangUpOnce.Do(func() {
		if s.conn == nil {
			return
		}
		wctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.writeText(wctx, []byte(hangupJSON)); err != nil {
			closeErr = fmt.Errorf("haru: hang_up: %w", err)
		}
		if cerr := s.conn.Close(websocket.StatusNormalClosure, "hang_up"); cerr != nil {
			slog.Debug("haru: socket close after hang_up", "err", cerr)
		}
	})
	// Join the pump (EventClosed is emitted by the pump's read-error
	// path or the CA end frame — exactly once either way).
	if s.pumpDone != nil {
		select {
		case <-s.pumpDone:
		case <-time.After(2 * time.Second):
			slog.Warn("haru: read pump did not join within 2s", "addr", s.defaultAddr)
		}
	}
	return closeErr
}

// writeText sends one JSON text message under the write lock (Feed and
// the hang_up share the conn; coder/websocket allows one concurrent
// writer).
func (s *speechcppSession) writeText(ctx context.Context, raw []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.conn.Write(ctx, websocket.MessageText, raw)
}

// emitEvent delivers with drop-oldest on overflow (CH3): the OLDEST
// event is sacrificed so the newest survives, the drop is COUNTED, and
// a WARN is logged — a slow consumer never blocks the pump.
func (s *speechcppSession) emitEvent(ev Event) {
	select {
	case s.events <- ev:
	default:
		select {
		case <-s.events: // drop oldest
		default:
		}
		select {
		case s.events <- ev:
		default:
		}
		n := s.dropCount.Add(1)
		slog.Warn("haru: session event dropped (slow consumer)", "kind", string(ev.Kind), "dropped_total", n)
	}
}

// emitClosed emits EventClosed exactly once per session (CH3 Close
// pin; the omni terminal-event discipline).
func (s *speechcppSession) emitClosed(err error) {
	s.closedOnce.Do(func() {
		s.emitEvent(Event{Kind: EventClosed, Err: err})
	})
}
