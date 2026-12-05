package providers

// Child-side Rumble STT adapter. Native streaming: one WebSocket per call to
// the keyless /v1/audio/transcriptions/stream endpoint. Raw s16le mono 16 kHz
// PCM is forwarded as binary frames (unchanged), a flush is one empty binary
// frame, and the server's partial/final/end JSON text events are mapped to
// voicechild.Transcript values. No Authorization header, no base64, no WAV,
// no client-side pseudo-streaming.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bhodgens/meept/internal/voicechild"
	"github.com/gojargo/jargo/service/wsutil"
)

const (
	// rumbleNativeStreamPath is the native streaming route appended to
	// cfg.BaseURL. Distinct name from the gate test file's rumbleStreamPath
	// const to avoid a package-level redeclaration collision.
	rumbleNativeStreamPath = "/v1/audio/transcriptions/stream"
	// rumbleDefaultModel is kept for config compatibility; it is not sent
	// on the wire by the native streaming endpoint.
	rumbleDefaultModel = "Reson8/Rumble-2-Flash"
)

// rumbleDialAttempts caps the in-run dial retry chain. It mirrors the
// pipeline's open-retry posture (sttOpenAttempts) because a Stream
// error return is invisible here: the retry must happen where the
// dial happens.
const rumbleDialAttempts = 3

var (
	// rumbleDialRetryDelay is the capped backoff between dial attempts.
	// It honours ctx cancellation via a select, never a bare sleep. Var
	// (not const) so the hang pin can shrink it; production never writes.
	rumbleDialRetryDelay = 500 * time.Millisecond
	// rumbleDialTimeout bounds ONE dial attempt (issue #212). websocket.Dial
	// honors only the caller's ctx, and the transcript session's ctx is the
	// pipeline ctx (no deadline mid-call), so a hung handshake — TCP
	// connected, upgrade response never arrives — used to wedge run()
	// inside the dial FOREVER with zero diagnostics: no retry, no permanent
	// failure, out never closed, and the operator saw no established WS on
	// the server (the in-call 2026-12-02 00:19/00:20 evidence: "armed" +
	// mic flowing + zero STT activity). Bounding the attempt routes a hang
	// through the SAME bounded retry chain a refused dial takes; the
	// permanent failure then closes out and the pipeline's deaf-call
	// visibility (ERROR + stt_deaf) fires instead of silence. Var (not
	// const) so the hang pin can shrink it; production never writes.
	rumbleDialTimeout = 10 * time.Second
	// rumbleDialWindowMaxBytes bounds the dial-window backlog (issue
	// #212): while the dial/retry chain is in flight, run() stashes the
	// arriving mic chunks so a FINITE file-mode feed is not evicted by
	// forwardPCM's drop-oldest bound before the WS ever exists. 96 KB =
	// 150 twenty-millisecond 640-byte frames = 3 s of audio — a sentence
	// wav fits whole; a live call during a long outage drops its OLDEST
	// chunks past the budget (bounded memory, the transcript just misses
	// the oldest speech instead of the entire utterance).
	rumbleDialWindowMaxBytes = 640 * 150
)

// dialBounded is rumbleDialer wrapped with the per-attempt timeout: the
// attempt gets its OWN bounded ctx (a child of the caller's), so a hung
// handshake surfaces as an error after rumbleDialTimeout instead of
// wedging the transcript lane until the pipeline ctx cancels. The test
// seam stays rumbleDialer (pins swap the dialer itself); this wrapper is
// what run() calls.
func dialBounded(ctx context.Context, base, path string, header wsHeader) (wsSession, error) {
	dctx, cancel := context.WithTimeout(ctx, rumbleDialTimeout)
	defer cancel()
	return rumbleDialer(dctx, base, path, header)
}

// ErrMissingRumbleBaseURL is a constructor error: a BaseURL is required
// because Rumble STT talks to a locally-hosted server (no cloud default).
var ErrMissingRumbleBaseURL = errors.New("voicechild/providers: missing Rumble base URL for call")

// ErrRumbleDial wraps the last dial error in the permanent-failure log
// emitted by run(). The dial itself never returns an error to the Stream
// caller (Stream returns before any dial); the sentinel exists so the
// permanent-failure record is greppable and errors.Is-checkable in logs.
var ErrRumbleDial = errors.New("voicechild/providers: rumble stt dial failed")

// rumbleDialer opens the keyless native-streaming WebSocket. A package var so
// a test can swap it; production uses wsutil.Dial over the shared wsSession
// seam (http->ws / ws passthrough via dialURL).
var rumbleDialer = dialRumble

func dialRumble(ctx context.Context, base, path string, header wsHeader) (wsSession, error) {
	conn, err := wsutil.Dial(ctx, dialURL(base, path), header.http(), wsutil.DefaultReadLimit)
	if err != nil {
		return nil, err
	}
	return &wsutilSession{Conn: conn}, nil
}

// RumbleSTT implements voicechild.STTProvider via a native streaming WS and
// additionally exposes FlushNow() (the barge-in seam).
type RumbleSTT struct {
	cfg  ProviderConfig
	dial func(context.Context, string, string, wsHeader) (wsSession, error)

	// mu guards flushes only. FlushNow performs non-blocking sends under
	// it; no network I/O ever happens under this mutex.
	mu      sync.Mutex
	flushes map[chan struct{}]struct{}
}

var _ voicechild.STTProvider = (*RumbleSTT)(nil)
var _ interface{ FlushNow() } = (*RumbleSTT)(nil)

// newRumbleSTT builds the native streaming adapter. Empty BaseURL fails with
// ErrMissingRumbleBaseURL; SampleRate defaults to 16 kHz; empty Model falls
// back to rumbleDefaultModel (config compatibility, unused on the wire).
func newRumbleSTT(cfg ProviderConfig) (voicechild.STTProvider, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, fmt.Errorf("%w: stt_base_url", ErrMissingRumbleBaseURL)
	}
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = 16000
	}
	if cfg.Model == "" {
		cfg.Model = rumbleDefaultModel
	}
	return &RumbleSTT{cfg: cfg, dial: rumbleDialer}, nil
}

// FlushNow sends one coalesced kick to every live stream's pump. Each kick
// makes the pump emit exactly one empty binary flush frame. Non-blocking:
// a second kick while one is pending is dropped.
func (s *RumbleSTT) FlushNow() {
	s.mu.Lock()
	for ch := range s.flushes {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *RumbleSTT) registerFlush(ch chan struct{}) {
	s.mu.Lock()
	if s.flushes == nil {
		s.flushes = make(map[chan struct{}]struct{})
	}
	s.flushes[ch] = struct{}{}
	s.mu.Unlock()
}

func (s *RumbleSTT) unregisterFlush(ch chan struct{}) {
	s.mu.Lock()
	delete(s.flushes, ch)
	s.mu.Unlock()
}

// Stream arms one native streaming WebSocket session and returns a buffered
// channel carrying partial/final transcripts until the server's end event, a
// read error, or context cancellation. The WS dial is LAZY: nothing connects
// until the first PCM chunk arrives (or pcm closes, or ctx is cancelled).
// Dial failures are never returned to the caller — run() retries up to
// rumbleDialAttempts times with capped ctx-honoring backoff and, on permanent
// failure, logs an error and closes the channel (fail-soft: mid-stream
// failures behave the same way). Residual: the server's 15 s silence window
// runs from the first forwarded chunk, so leading silence in the source
// counts against it.
func (s *RumbleSTT) Stream(ctx context.Context, pcm <-chan []byte) (<-chan voicechild.Transcript, error) {
	slog.Info("rumble stt stream armed", "base_url", s.cfg.BaseURL, "model", s.cfg.Model, "sample_rate", s.cfg.SampleRate)
	out := make(chan voicechild.Transcript, 16)
	go s.run(ctx, pcm, out)
	return out, nil
}

// run owns the stream lifetime. The reader loop (this goroutine) is the sole
// owner of out's close; the pump goroutine is the sole WS writer.
func (s *RumbleSTT) run(ctx context.Context, pcm <-chan []byte, out chan<- voicechild.Transcript) {
	// Lazy dial: wait for the first forwarded signal BEFORE the first
	// s.dial. The server closes the WS after its 15 s silence window, and
	// a file-mode call starts with the greeting + nudges playing for tens
	// of seconds before any mic audio — an eager dial would be dead
	// before the user speaks. pcm closing with zero chunks also triggers
	// the dial: the pump then sends the flush frame that yields the
	// server's end event.
	var firstChunk []byte
	select {
	case chunk, ok := <-pcm:
		if ok {
			firstChunk = chunk
		}
	case <-ctx.Done():
		// Teardown before any audio: out MUST still close — the pipeline's
		// consumeTranscripts ranges over it and trStart (the teardown gate)
		// only closes after that range exits. A bare return here would hang
		// teardown on a channel no one will ever close.
		close(out)
		return
	}

	// Bounded dial retry chain, local to run(): Stream never returns a
	// dial error, so the pipeline's open-retry path cannot see one. The
	// posture mirrors the pipeline (capped attempts, ctx-honoring
	// backoff) without importing pipeline internals.
	//
	// Dial-window intake (issue #212): while the chain is in flight
	// NOTHING used to consume the pipeline's pcmCh — forwardPCM's
	// drop-oldest bound (8 chunks) evicted a finite file-mode feed
	// wholesale, and by the time the session existed the pump saw an
	// already-closed pcm: the server got (at most) a mid-file slice plus
	// the immediate flush and never produced a final ("rumble stt stream
	// armed" + mic flowing + ZERO STT activity, the in-call 00:19/00:20
	// child.log shape — whenever the dial outlived the file, even a dial
	// that eventually SUCCEEDED delivered nothing). The chain therefore
	// runs on its own goroutine and run() drains pcm INTO A BOUNDED
	// BACKLOG for the whole window, forwarding it (oldest first, the
	// same stream order) through the pump once the session is up.
	// Drop-oldest whole chunks past rumbleDialWindowMaxBytes keeps a
	// live call's memory flat during a long outage while a sentence wav
	// (far under the budget) survives whole.
	type dialOutcome struct {
		sess wsSession
		err  error
	}
	dialCh := make(chan dialOutcome, 1)
	go func() {
		var (
			sess    wsSession
			lastErr error
		)
		for attempt := 1; attempt <= rumbleDialAttempts; attempt++ {
			if ctx.Err() != nil {
				break
			}
			sess, lastErr = dialBounded(ctx, s.cfg.BaseURL, rumbleNativeStreamPath, wsHeader{})
			if lastErr == nil {
				break
			}
			if attempt == rumbleDialAttempts {
				break
			}
			slog.Warn("rumble stt dial failed; retrying",
				"error", lastErr, "attempt", attempt, "max_attempts", rumbleDialAttempts)
			timer := time.NewTimer(rumbleDialRetryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
		dialCh <- dialOutcome{sess: sess, err: lastErr}
	}()

	var (
		backlog   [][]byte
		backlogSz int
		pcmClosed bool
		sess      wsSession
		lastErr   error
	)
	stash := func(chunk []byte) {
		if len(chunk) == 0 {
			return
		}
		for backlogSz+len(chunk) > rumbleDialWindowMaxBytes && len(backlog) > 0 {
			backlogSz -= len(backlog[0])
			backlog = backlog[1:]
		}
		if backlogSz+len(chunk) > rumbleDialWindowMaxBytes {
			return // one chunk over the budget: drop it, never block
		}
		backlog = append(backlog, chunk)
		backlogSz += len(chunk)
	}
	dialSettled := false
	for !dialSettled {
		if pcmClosed {
			// Feed done: park on the dial result and ctx alone (a
			// closed channel would spin the select below).
			select {
			case res := <-dialCh:
				sess, lastErr, dialSettled = res.sess, res.err, true
			case <-ctx.Done():
				close(out)
				return
			}
			continue
		}
		select {
		case res := <-dialCh:
			sess, lastErr, dialSettled = res.sess, res.err, true
		case chunk, ok := <-pcm:
			if !ok {
				pcmClosed = true
				continue
			}
			stash(chunk)
		case <-ctx.Done():
			close(out)
			return
		}
	}
	if sess == nil {
		if ctx.Err() != nil {
			// Cancelled mid-retry-chain: not a deaf call, just teardown.
			close(out)
			return
		}
		err := fmt.Errorf("%w: %v (attempts=%d)", ErrRumbleDial, lastErr, rumbleDialAttempts)
		slog.Error("rumble stt dial failed permanently; call is deaf", "error", err)
		close(out) // fail-soft: out closing is the only failure signal
		return
	}
	defer close(out) // single owner

	readCtx, cancelRead := context.WithCancel(ctx)
	defer closeQuiet(sess) // release the WS on every exit path
	defer cancelRead()

	flushCh := make(chan struct{}, 1)
	s.registerFlush(flushCh)
	defer s.unregisterFlush(flushCh)

	// Forward the chunk that triggered the dial (the pump never saw it),
	// then the dial-window backlog in stream order. The pump starts only
	// after these writes, so the server hears the utterance in order.
	if len(firstChunk) > 0 {
		if werr := sess.Write(readCtx, 2, firstChunk); werr != nil {
			return // fail-soft: no final, out closes via defer
		}
	}
	for _, chunk := range backlog {
		if werr := sess.Write(readCtx, 2, chunk); werr != nil {
			return // fail-soft: no final, out closes via defer
		}
	}
	// Final non-blocking drain: chunks that landed between dial
	// settlement and the backlog write ride ahead of the pump too.
drainNow:
	for {
		select {
		case chunk, ok := <-pcm:
			if !ok {
				pcmClosed = true
				break drainNow // closed channel is always ready: never spin
			}
			if len(chunk) > 0 {
				if werr := sess.Write(readCtx, 2, chunk); werr != nil {
					return
				}
			}
			continue
		default:
			break drainNow
		}
	}

	// Sole writer. Forwards PCM chunks unchanged as binary frames and emits
	// one empty binary flush frame on pcm close or a FlushNow kick.
	go func() {
		for {
			select {
			case chunk, ok := <-pcm:
				if !ok {
					if werr := sess.Write(readCtx, 2, nil); werr != nil {
						slog.Warn("rumble flush write failed", "error", werr)
					}
					pcm = nil // disable this case; wait for end/cancel
					continue
				}
				if len(chunk) > 0 {
					if werr := sess.Write(readCtx, 2, chunk); werr != nil {
						return
					}
				}
			case <-flushCh:
				if werr := sess.Write(readCtx, 2, nil); werr != nil {
					slog.Warn("rumble kick flush write failed", "error", werr)
				} // one coalesced flush frame
			case <-readCtx.Done():
				return
			}
		}
	}()

	// Reader. Maps text events to transcripts; `end` is terminal.
	var finals []string
	for {
		mt, data, err := sess.Read(readCtx)
		if err != nil {
			// Fail-soft, but VISIBLE: the reader's death is the only
			// deafness signal the transcript channel can carry, and the
			// Nov 30 - Dec 2 silent-dead-stream run (zero finals for a
			// day of calls, cause traced to the server's decode storm)
			// was undiagnosable because this path logged nothing. A
			// ctx-cancel teardown stays quiet; everything else WARNs.
			if readCtx.Err() == nil {
				slog.Warn("rumble stt stream read failed; call is deaf from here",
					"error", err, "base_url", s.cfg.BaseURL)
			}
			return // fail-soft: no final, out closes via defer
		}
		if mt != 1 { // only text frames carry events
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(data, &ev) != nil {
			continue
		}
		text := strings.TrimSpace(ev.Text)
		switch ev.Type {
		case "partial":
			if text == "" {
				continue
			}
			select {
			case out <- voicechild.Transcript{Text: text, Final: false}:
			case <-ctx.Done():
				return
			}
		case "final":
			if text == "" {
				continue
			}
			slog.Info("rumble stt final received", "len", len(text))
			finals = append(finals, text)
			select {
			case out <- voicechild.Transcript{Text: text, Final: true}:
			case <-ctx.Done():
				return
			}
		case "end":
			if rem := rumbleUncoveredRemainder(text, finals); rem != "" {
				select {
				case out <- voicechild.Transcript{Text: rem, Final: true}:
				case <-ctx.Done():
					cancelRead()
					return
				}
			}
			cancelRead() // stop the pump
			return       // terminal: out closes via defer
		}
	}
}

// rumbleUncoveredRemainder returns the part of the server's full `end`
// transcript not already covered by previously emitted finals. Matching
// ignores whitespace so "Yesterday it was"+"30 degrees" covers
// "Yesterday it was 30 degrees" and does not emit a duplicate final.
func rumbleUncoveredRemainder(full string, finals []string) string {
	if len(finals) == 0 {
		return full
	}
	covered := []rune(stripRumbleWS(strings.Join(finals, "")))
	ci := 0
	for i, r := range full {
		if unicode.IsSpace(r) {
			continue
		}
		if ci < len(covered) && r == covered[ci] {
			ci++
			continue
		}
		return strings.TrimSpace(full[i:])
	}
	return "" // full text consumed by the covered prefix
}

func stripRumbleWS(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
