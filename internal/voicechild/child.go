// Package voicechild is the child side of the voice sidecar protocol: one
// process (cmd/meept-voice) hosting N call pipelines over the shared text
// socket (C1) and per-call audio socket pairs (C2). Contract references
// (C1, C2) point at docs/plans/20261102-voice-sidecar/master.md.
//
// Each live call gets one jargo pipeline (pipeline.New + pipeline.NewWorker);
// frames are routed by call_id. Provider adapters (STT/TTS) are stubbed
// here; leaf 08 fills internal/voicechild/providers.
package voicechild

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// textWriteTimeout bounds a single text-socket write under the write
// mutex (audit fix 3): the repo invariant is "never hold a mutex across
// I/O" — the write mutex inherently serializes conn.Write (one line at a
// time is the CONTRACT: concurrent writes would interleave JSON lines),
// so the safety property comes from the deadline: a wedged daemon can
// stall one writer for at most this long, never the whole child.
const textWriteTimeout = 2 * time.Second

// ChildConfig configures a Child.
type ChildConfig struct {
	// TextSocketPath is the unix socket path of the daemon's shared text
	// socket (C1).
	TextSocketPath string
	// AudioDir is the directory holding per-call audio socket pairs
	// (<ccid>.in / <ccid>.out, C2).
	AudioDir string
	// TokenReader supplies the start token (stdin in production; any
	// reader in tests). The token is never argv, never env.
	TokenReader io.Reader
	// Logger receives structured logs; nil defaults to slog.Default().
	Logger *slog.Logger
}

// Child connects the daemon text socket and routes C1 frames to per-call
// pipelines.
type Child struct {
	cfg    ChildConfig
	logger *slog.Logger
	token  string

	// Provider factories, injected by cmd/meept-voice (leaf 08 adapters);
	// nil factories leave the leaf-07 stubs in place (tests).
	sttFactory STTFactory
	ttsFactory TTSFactory
	// vadFactory, injected by cmd/meept-voice, builds an input-side
	// speech-vs-noise analyzer (jargo Silero VAD) for the local leg. A
	// nil factory keeps the legacy RMS + STT-evidence gate; a factory
	// that errors (ONNX lib absent) degrades the same way, per call.
	vadFactory VADFactory
	// turnFactory, injected by cmd/meept-voice, builds an input-side
	// COMPLETE-THOUGHT analyzer (jargo Smart Turn) for the local leg. A
	// nil factory keeps the whisper-punctuation endpointing oracle; a
	// factory that errors (ONNX lib absent) degrades the same way, per
	// call.
	turnFactory TurnFactory
	// omniFactory, injected by cmd/meept-voice (A2 construction
	// placement), resolves the C-O2 omni_vendor value to its hosted
	// Adapter. Nil keeps the omni.Lookup registry fallback (the gate
	// test binary mounts its adapter there).
	omniFactory omniSessionFactory
	// haruSource, injected by cmd/meept-voice (leaf 04, A2): the haru
	// engine pool behind HaruEngineSource. Nil keeps the pool-less
	// attach mode (the keys frame's haru_addr dials directly — the
	// gate test binary shape). Typed-nil guarded at the setter.
	haruSource HaruEngineSource

	// mu guards conn + the provider factories ONLY (audit fix 3: the
	// pipelines map moved to pipelineMu). writeMu serializes text-socket
	// writes; conn itself is read under writeMu after Run publishes it.
	mu      sync.Mutex
	writeMu sync.Mutex // serializes writeLine's conn.Write
	conn    net.Conn   // live text socket; nil until Run dials

	// clipStore is the shared filler-clip cache (Contract C2) handed to
	// every pipeline at construction. New builds clipstore.NewStore()
	// (cheap + inert: the store creates its directory only on the first
	// successful Put — the R4 no-sidecar-no-writes gate lives in the
	// store, not here). SetClipStore swaps it (tests, custom roots).
	// mu-guarded like the factories; read per pipeline at construction.
	clipStore *clipstore.Store
	// resampler is the injected rate converter for clip playback (see
	// Resampler in clips.go); mu-guarded.
	resampler Resampler
	// prewarmKeysByID is the per-identity prewarm keys stash (bughunt
	// 2026-11-30 P2-H3): keyed by the keys line's OWN call id, which on
	// the production single-connection topology is the reserved
	// "prewarm:<employee>" id the daemon stamps on BOTH the prewarm keys
	// line and its clip_render frames (voice_prewarm.go: the render is
	// "for" exactly the identity its keys line carried). A live call's
	// keys line (a non-prewarm call id) is NEVER stashed, so a prewarm
	// render can never inherit another call's identity — the wrong-
	// identity Put is impossible by construction, not by discipline.
	// mu-guarded; absent id = no identity for that render (fail-closed).
	prewarmKeysByID map[string]*KeysFrame
	// prewarmLane is the ONE-slot token serializing prewarm render passes
	// on this connection (CP6 "one render lane per connection"; CP7 bounds
	// the number of concurrent prewarm connections daemon-side, not here).
	// Lazily created under mu so a hand-built Child works too.
	prewarmLane chan struct{}
	// prewarmFlights is the cross-pass keyed single-flight over prewarm
	// CLIP renders (bughunt 2026-12-02 CI): the one-slot lane serializes
	// prewarm PASSes, but a live call's pipeline render worker renders the
	// SAME keys concurrently (the daemon's warm call renders the greeting
	// while the next call's prewarm pass checks the store), and both
	// checked Has -> miss -> Speak before either Put. Keyed by clip key:
	// a second render for an in-flight key WAITS on the flight's done
	// channel (ctx-cancellable), then re-checks the store — a first
	// render that Put successfully answers the hit (touch + ok:true); a
	// failed/cancelled first render releases the waiter to render itself.
	// mu-guarded like every other Child map; entry removed on completion
	// so the map never leaks keys.
	prewarmFlights map[string]*prewarmFlight

	pipelineMu sync.Mutex           // guards pipelines (routing map)
	pipelines  map[string]*pipeline // keyed by call_control_id
}

// writeLine writes one encoded frame line to the text socket, serialized
// across concurrent pipelines (prompt/interrupt emitters race freely).
// Audit fix 3: a DEDICATED write mutex (not the state map's lock) plus a
// write deadline. The mutex is held across conn.Write by necessity —
// serializing whole lines is the socket's contract — so the "never hold a
// mutex across I/O" invariant is honored via the bound instead:
// SetWriteDeadline caps the hold at textWriteTimeout, and the lock here
// guards nothing but writes, so a stalled write can never freeze frame
// routing or provider-factory reads.
func (c *Child) writeLine(ctx context.Context, b []byte) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("voicechild: write cancelled: %w", err)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("voicechild: text socket not connected")
	}
	if err := conn.SetWriteDeadline(time.Now().Add(textWriteTimeout)); err != nil {
		return fmt.Errorf("voicechild: set write deadline: %w", err)
	}
	if _, err := conn.Write(b); err != nil {
		return fmt.Errorf("voicechild: write text socket: %w", err)
	}
	// Clear the deadline so a later writer never inherits a stale bound.
	_ = conn.SetWriteDeadline(time.Time{})
	return nil
}

// New builds a Child. The start token is read from TokenReader (stdin in
// production) inside Run, never from argv or env.
func New(cfg ChildConfig) *Child {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Child{
		cfg:       cfg,
		logger:    cfg.Logger,
		pipelines: make(map[string]*pipeline),
		clipStore: clipstore.NewStore(),
	}
}

// SetClipStore overrides the filler-clip cache root (tests and callers
// that resolve the store dir themselves; nil disables the clip path
// entirely — every say falls through to live synth). Call before Run.
func (c *Child) SetClipStore(s *clipstore.Store) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clipStore = s
}

// clipStoreFor reads the shared store under the mu regime, for pipeline
// construction.
func (c *Child) clipStoreFor() *clipstore.Store {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.clipStore
}

// setPrewarmKeys records a decoded keys-line identity for the prewarm
// render lanes (CP6, identity-scoped per bughunt 2026-11-30 P2-H3).
// Called on every decoded keys frame. Only a PREWARM-prefixed keys line
// (the daemon's voice_prewarm.go emission, call id "prewarm:<employee>")
// enters the stash: a live call's keys line has its own call id and its
// own pipeline, and must never be visible to any render lane. Bounded by
// construction: one entry per prewarm identity; the same id overwrites
// itself (a re-pass refreshes the same employee's identity in place).
func (c *Child) setPrewarmKeys(k KeysFrame) {
	if !strings.HasPrefix(k.CallID, PrewarmCallIDPrefix) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prewarmKeysByID == nil {
		c.prewarmKeysByID = make(map[string]*KeysFrame)
	}
	kk := k
	c.prewarmKeysByID[k.CallID] = &kk
}

// prewarmKeysFor reads the stored identity for callID under the mu regime.
// ok=false means no keys line has arrived for THIS prewarm id (a live
// call's keys line never satisfies it — the lookup is exact-id, not
// last-writer-wins): a prewarm render cannot build a provider, so it
// answers ok:false and skips (fail-closed, never a stale fallback).
func (c *Child) prewarmKeysFor(callID string) (KeysFrame, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, ok := c.prewarmKeysByID[callID]
	if !ok || k == nil {
		return KeysFrame{}, false
	}
	return *k, true
}

// prewarmLaneFor returns this connection's render-lane token, creating it
// on first use (a hand-built Child never ran New). Pure scheduling under
// the mu regime: no I/O.
func (c *Child) prewarmLaneFor() chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prewarmLane == nil {
		c.prewarmLane = make(chan struct{}, 1)
	}
	return c.prewarmLane
}

// prewarmFlight is one in-flight prewarm clip render, shared by every
// concurrent render of the SAME key. done is closed exactly once by the
// owning render on completion; waiters select on it (or their own ctx).
// waiters counts joiners (under c.mu) — pins observe it to prove a
// waiter joined BEFORE the owner's result lands (no sleep sequencing).
type prewarmFlight struct {
	done    chan struct{}
	waiters int
}

// prewarmFlightFor returns the in-flight render for key, creating and
// registering one when absent. ok=true means a flight EXISTS (the caller
// is a waiter and must not render yet); ok=false means the caller created
// the flight and OWNS the render. Pure map bookkeeping under mu (no I/O).
func (c *Child) prewarmFlightFor(key string) (*prewarmFlight, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.prewarmFlights == nil {
		c.prewarmFlights = make(map[string]*prewarmFlight)
	}
	if fl, ok := c.prewarmFlights[key]; ok && fl != nil {
		fl.waiters++
		return fl, true
	}
	fl := &prewarmFlight{done: make(chan struct{})}
	c.prewarmFlights[key] = fl
	return fl, false
}

// prewarmFlightDone releases the flight for key: close the done channel
// (waking every waiter) and delete the map entry, so a LATER render
// neither waits forever on a finished flight nor leaks the key. Idempotent
// per flight (only the owner calls it); entry absent = already released.
func (c *Child) prewarmFlightDone(key string) {
	c.mu.Lock()
	fl, ok := c.prewarmFlights[key]
	if ok && fl != nil {
		delete(c.prewarmFlights, key)
	}
	c.mu.Unlock()
	if ok && fl != nil {
		close(fl.done)
	}
}

// prewarmFlightWait blocks until the flight completes or ctx is done.
// ok=true: the flight COMPLETED (owner finished; re-check the store).
// ok=false: ctx cancelled while waiting (teardown raced the render —
// the frame is moot; the caller must NOT consume the flight further and
// must not render).
func (c *Child) prewarmFlightWait(ctx context.Context, fl *prewarmFlight) bool {
	select {
	case <-fl.done:
		c.mu.Lock()
		fl.waiters--
		c.mu.Unlock()
		return true
	case <-ctx.Done():
		c.mu.Lock()
		fl.waiters--
		c.mu.Unlock()
		return false
	}
}

// readToken reads the start token from the configured reader. The token is
// whitespace-trimmed; a missing or empty token is an error (the daemon will
// never answer with provider keys without it).
func readToken(r io.Reader) (string, error) {
	if r == nil {
		return "", errors.New("voicechild: nil token reader")
	}
	br := bufio.NewReader(io.LimitReader(r, 4096))
	line, err := br.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("voicechild: read start token: %w", err)
	}
	token := trimSpace(line)
	if token == "" {
		return "", errors.New("voicechild: empty start token")
	}
	return token, nil
}

func trimSpace(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\r' || s[end-1] == '\n') {
		end--
	}
	return s[start:end]
}

// getPipeline returns the live pipeline for ccid.
func (c *Child) getPipeline(ccid string) (*pipeline, bool) {
	c.pipelineMu.Lock()
	defer c.pipelineMu.Unlock()
	p, ok := c.pipelines[ccid]
	return p, ok
}

// registerPipeline stores a pipeline for ccid.
func (c *Child) registerPipeline(p *pipeline) {
	c.pipelineMu.Lock()
	defer c.pipelineMu.Unlock()
	c.pipelines[p.ccid] = p
}

// dropPipeline removes and returns the pipeline for ccid, if live.
func (c *Child) dropPipeline(ccid string) (*pipeline, bool) {
	c.pipelineMu.Lock()
	defer c.pipelineMu.Unlock()
	p, ok := c.pipelines[ccid]
	if ok {
		delete(c.pipelines, ccid)
	}
	return p, ok
}

// pipelineCount reports how many live pipelines exist (test seam).
func (c *Child) pipelineCount() int {
	c.pipelineMu.Lock()
	defer c.pipelineMu.Unlock()
	return len(c.pipelines)
}

// SetProviderFactories injects the leaf-08 provider constructors. Nil
// arguments keep the stubs (tests); call before Run in production - the
// lock here makes a test-time swap race-free against a running child.
func (c *Child) SetProviderFactories(stt STTFactory, tts TTSFactory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if stt != nil {
		c.sttFactory = stt
	}
	if tts != nil {
		c.ttsFactory = tts
	}
}

// SetVADFactory injects the input-side speech analyzer constructor (jargo
// Silero VAD, wired by cmd/meept-voice). A nil argument keeps the legacy
// RMS + STT-evidence gate; a factory that errors at construct time
// (ONNX runtime lib absent) degrades to the same gate per call.
func (c *Child) SetVADFactory(f VADFactory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vadFactory = f
}

// SetTurnFactory injects the input-side complete-thought analyzer
// constructor (jargo Smart Turn, wired by cmd/meept-voice). A nil argument
// keeps the whisper-punctuation endpointing oracle; a factory that errors
// at construct time (ONNX runtime lib absent) degrades the same way.
func (c *Child) SetTurnFactory(f TurnFactory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turnFactory = f
}

// SetOmniSessionFactory injects the hosted omni leg's adapter mount (A2
// construction placement: cmd/meept-voice, which imports both
// voicechild and providers). The factory resolves an omni_vendor value
// to its Adapter; ok=false degrades the call to the cascade leg with a
// WARN — never a dead call. Nil keeps the omni.Lookup registry fallback
// (the gate test binary mounts its adapter there).
func (c *Child) SetOmniSessionFactory(f omniSessionFactory) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.omniFactory = f
}

// omniFactoryFor returns the child's omni adapter factory under the mu
// regime (nil default).
func (c *Child) omniFactoryFor() omniSessionFactory {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.omniFactory
}

// SetHaruEngineSource injects the haru leg's engine pool mount (CH4,
// A2 construction placement: cmd/meept-voice, which imports both
// voicechild and providers). Typed-nil guarded (the repo rule): a nil
// interface (including a nil *HaruEnginePool boxed in one) keeps the
// pool-less attach mode, never a panic.
func (c *Child) SetHaruEngineSource(src HaruEngineSource) {
	if src == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.haruSource = src
}

// haruSourceFor returns the mounted engine source under the mu regime
// (nil default = pool-less attach).
func (c *Child) haruSourceFor() HaruEngineSource {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.haruSource
}

// vadFactoryFor returns the child's VAD factory under the mu regime (nil
// default).
func (c *Child) vadFactoryFor() VADFactory {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vadFactory
}

// turnFactoryFor returns the child's turn-analyzer factory under the mu
// regime (nil default).
func (c *Child) turnFactoryFor() TurnFactory {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turnFactory
}

// Run connects the text socket, reads the start token from TokenReader
// (stdin in production), and serves frames until ctx is cancelled or the
// daemon closes the connection. Each setup frame registers a pipeline for
// its call_control_id; each end frame tears it down.
func (c *Child) Run(ctx context.Context) error {
	if c.cfg.TextSocketPath == "" {
		return errors.New("voicechild: text socket path is empty")
	}
	token, err := readToken(c.cfg.TokenReader)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", c.cfg.TextSocketPath)
	if err != nil {
		return fmt.Errorf("voicechild: dial text socket %s: %w", c.cfg.TextSocketPath, err)
	}
	defer func() { _ = conn.Close() }() //nolint:mutexio // deferred close, no lock held

	// Start-token proof (bughunt 2026-11-07 voice): the one-time token read
	// from STDIN is the child's credential for the text socket. The daemon
	// reads the FIRST line before claiming the connection, so the token
	// goes out here — after dialing, BEFORE any C1 frame. A token-less
	// daemon (no expected token armed: unit fixtures, hand-built dialers)
	// treats the line as an undecodable frame and drops it with a warning;
	// the seam is harmless in that direction.
	if _, err := conn.Write([]byte(token + "\n")); err != nil {
		return fmt.Errorf("voicechild: send start token: %w", err)
	}

	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
	c.logger.Info("voicechild: connected to daemon text socket", "path", c.cfg.TextSocketPath)

	readErr := c.serve(ctx, conn)
	c.mu.Lock()
	c.conn = nil
	c.mu.Unlock()
	// Tear down every live pipeline with the connection gone. A4-1
	// (bughunt 2026-11-25): close() waits on the transcript-consumer
	// exit (5 s bound) and the analyzer-init barrier — it must never
	// block the thing that still needs to move. At THIS site serve() has
	// ended, so nothing else is being dispatched; the closes fan out
	// concurrently and the process exit waits them with one bounded
	// grace (a hung ONNX factory delays the exit by the bound, never
	// forever — the child is a daemon-managed process, exit is terminal).
	c.pipelineMu.Lock()
	live := make([]*pipeline, 0, len(c.pipelines))
	for _, p := range c.pipelines {
		live = append(live, p)
	}
	c.pipelines = make(map[string]*pipeline)
	c.pipelineMu.Unlock()
	var wg sync.WaitGroup
	for _, p := range live {
		wg.Add(1)
		go func(p *pipeline) {
			defer wg.Done()
			p.close(context.Background())
		}(p)
	}
	doneAll := make(chan struct{})
	go func() { wg.Wait(); close(doneAll) }()
	select {
	case <-doneAll:
	case <-time.After(pipelineCloseGrace):
		c.logger.Warn("voicechild: pipeline teardown grace exceeded at exit",
			"pipelines", len(live), "grace", pipelineCloseGrace.String())
	}
	return readErr
}

// pipelineCloseGrace bounds how long the child waits for its teardown
// goroutines when the text socket dies (A4-1). Per-pipeline close()
// already carries its own 5 s transcript-consumer bound; this caps the
// AGGREGATE exit wait so a hung analyzer factory cannot strand process
// teardown.
const pipelineCloseGrace = 6 * time.Second

// closePipelineAsync tears one pipeline down OFF the C1 dispatch loop
// (bughunt 2026-11-25 A4-1). pipeline.close waits on the async ONNX
// analyzer-init barrier and up to 5 s on the transcript consumer; run
// synchronously from handleLine (the old shape) it froze the single
// dispatch goroutine, so every OTHER live call's say/clear/end frames
// sat in lineCh for the duration — a barge-in clear delayed by seconds
// defeats the 375 ms recall contract, the exact class the analyzer INIT
// was moved off the loop for (82400e5b). The pipeline is already dropped
// from the routing map by the caller (dropPipeline is the once-guard:
// the map delete under pipelineMu makes each close dispatch exactly
// once per ccid across handleEnd/failCall and the socket-exit sweep), so
// the only ordering left to keep is per-pipeline — none: close cancels
// the pipeline ctx first, and late frames for a dropped ccid never
// reach it. Teardown failures only ever log (close's posture), so the
// goroutine cannot strand an error the caller needed.
func (c *Child) closePipelineAsync(p *pipeline, reason string) {
	go func() {
		p.close(context.Background())
		c.logger.Debug("voicechild: async pipeline teardown complete",
			"call_id", p.ccid, "reason", reason)
	}()
}

// serve reads newline-delimited frames until ctx is cancelled or the text
// socket errors/EOFs. A per-frame handler failure NEVER ends the loop
// (audit fix 4): handleLine logs, tears down only the implicated call,
// and returns nil — "fail the call, not the child", the pattern handleKeys
// already implements. Run exits on text-socket read failures only, so one
// malformed line or one failed audio dial cannot kill every live call.
func (c *Child) serve(ctx context.Context, conn net.Conn) error {
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	lineCh := make(chan string, 16)
	errCh := make(chan error, 1)
	go func() {
		br := bufio.NewScanner(conn)
		br.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for br.Scan() {
			// Audit fix 6: a bare send here could block forever once the
			// dispatcher exits with readCtx cancelled (the reader keeps
			// scanning until conn.Close lands): select on the done
			// channel so teardown never hangs the reader goroutine.
			select {
			case lineCh <- br.Text():
			case <-readCtx.Done():
				return
			}
		}
		if err := br.Err(); err != nil {
			// Linux reports a peer that closes with unread data as
			// ECONNRESET where macOS reports a clean EOF. Both mean the
			// daemon closed the text socket; normal teardown must not
			// surface it as a child error.
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) {
				select {
				case errCh <- nil:
				case <-readCtx.Done():
				}
				return
			}
			select {
			case errCh <- fmt.Errorf("voicechild: read text socket: %w", err):
			case <-readCtx.Done():
			}
			return
		}
		select {
		case errCh <- nil: // clean EOF: daemon closed the connection
		case <-readCtx.Done():
		}
	}()

	for {
		select {
		case <-readCtx.Done():
			return nil
		case err := <-errCh:
			if err != nil {
				return err
			}
			return nil // EOF: not a child error
		case line := <-lineCh:
			c.handleLine(readCtx, line)
		}
	}
}

// handleLine decodes one C1 frame and routes it by event. Per-frame
// failures are isolated (audit fix 4): a decode error, a setup/open dial
// failure, or any handler error logs and tears down ONLY the implicated
// call's pipeline; the child and all other calls keep serving. handleLine
// never returns an error to the reader loop — serve() owns process
// termination, and it ends only on a text-socket read failure.
func (c *Child) handleLine(ctx context.Context, line string) {
	frame, err := voiceframe.DecodeFrame([]byte(line))
	if err != nil {
		c.logger.Error("voicechild: malformed frame dropped", "err", err)
		return // a bad line kills the line, not the child
	}
	switch frame.Event {
	case voiceframe.EventOpen:
		c.failCall(frame.CallID, c.handleOpen(ctx, frame), "open")
	case voiceframe.EventSetup:
		c.failCall(frame.CallID, c.handleSetup(ctx, frame), "setup")
	case voiceframe.EventSay:
		c.failCall(frame.CallID, c.handleSay(frame), "say")
	case voiceframe.EventClear:
		c.handleClear(frame)
	case voiceframe.EventEnd:
		// Hangup flush: the pipeline's close() drains the transcript
		// lane (pump EOF -> consumer EOF flush); nothing to emit here.
		c.handleEnd(frame)
	case voiceframe.EventClipRender:
		// Clip warming (Contract C3): never an error path — a render
		// failure answers clip_ready ok:false, and an unknown call drops
		// the frame (the planner re-requests per call). failCall is
		// deliberately NOT used: the clip path must never tear down a
		// live call.
		c.handleClipRender(ctx, frame)
	case voiceframe.EventInject:
		// Director reply (C-O3, 03/03 T6): routed to the call's omni
		// lane — mode paraphrase rides the adapter's InjectText, mode
		// verbatim is the C-O5 hybrid duck+splice. Never an error path:
		// a nil session (leg fallback race, cascade leg) is a WARN drop.
		if p, ok := c.getPipeline(frame.CallID); ok {
			p.omniHandleInject(frame)
		} else {
			c.logger.Warn("voicechild: inject for unknown call", "call_id", frame.CallID)
		}
	case voiceframe.EventToolResponse:
		// C-O7 vendor-native tool route (03/03 + 04/03 handoff iv): the
		// daemon's tool lane executed the hosted ToolCall and the result
		// rides back here; the omni lane feeds the adapter's frozen
		// functionResponse round-trip. Nil session = WARN drop (the
		// inject/leg-fallback race posture).
		if p, ok := c.getPipeline(frame.CallID); ok {
			p.omniHandleToolResponse(frame)
		} else {
			c.logger.Warn("voicechild: tool_response for unknown call", "call_id", frame.CallID)
		}
	case voiceframe.EventRetract:
		// Token-level retraction (bughunt 2026-11-30 H14a): the daemon's
		// talk loop dropped a draft whose first sentence already went
		// out; the child drops that range from its speech plan. Never an
		// error path: an unknown/absent payload or an unknown call is a
		// DEBUG drop (the barge-in clear the cancel path also sends
		// already stops the audio - the retract only shrinks the echo
		// window / queued text).
		c.handleRetract(frame)
	case "keys": // voiceframe keys event (leaf-07 C1 shape; constant lives here: the shared codec carries no key fields)
		c.failCall(frame.CallID, c.handleKeysFrame(line), "keys")
	default:
		// Unknown events (dtmf and friends) decode fine per C1; log and
		// continue so a voicemail-tree "press 1" never errors the call.
		c.logger.Debug("voicechild: unhandled frame event", "event", frame.Event, "call_id", frame.CallID)
	}
}

// failCall applies the "fail the call, not the child" posture to one
// handler result: on error, log and tear down exactly that call's
// pipeline (mirroring handleKeys' construction-failure path). An error
// with an empty call_id has no pipeline to drop — log and move on.
func (c *Child) failCall(ccid string, err error, op string) {
	if err == nil {
		return
	}
	c.logger.Error("voicechild: frame handler failed; tearing down the call only",
		"err", err, "call_id", ccid, "event", op)
	if ccid == "" {
		return
	}
	if p, ok := c.dropPipeline(ccid); ok {
		c.closePipelineAsync(p, "frame-failure")
	}
}

// handleSetup registers a pipeline for the frame's call_control_id. A setup
// for an already-live ccid is idempotent (existing pipeline kept).
func (c *Child) handleSetup(ctx context.Context, frame voiceframe.Frame) error {
	if frame.CallID == "" {
		return errors.New("voicechild: setup frame with empty call_id")
	}
	if _, ok := c.getPipeline(frame.CallID); ok {
		c.logger.Debug("voicechild: setup for live call ignored", "call_id", frame.CallID)
		return nil
	}
	p, err := c.newPipeline(frame)
	if err != nil {
		return err
	}
	c.registerPipeline(p)
	c.logger.Info("voicechild: pipeline registered",
		"call_id", frame.CallID, "codec", frame.Codec, "sample_rate", frame.SampleRate)
	return p.start(ctx)
}

// handleSay routes speech text to the call's pipeline TTS stage.
func (c *Child) handleSay(frame voiceframe.Frame) error {
	p, ok := c.getPipeline(frame.CallID)
	if !ok {
		c.logger.Warn("voicechild: say for unknown call", "call_id", frame.CallID)
		return nil
	}
	return p.enqueueSay(frame)
}

// handleRetract applies one token-level retraction to the call's pipeline
// (bughunt 2026-11-30 H14a). The payload is frame.Text JSON
// {"boundary":<int>,"nsent":<int>}; the child drops the [boundary-nsent,
// boundary) rune range from its speech plan (the delivered say text) and
// re-renders from the remaining boundary. Never an error path: a missing
// or unparsable payload and an unknown call id are DEBUG drops - the
// barge-in clear the daemon sends on the same cancel path already stops
// the audio, so the retract is a speech-plan correction, not a control
// dependency. An old daemon never sends the event (no retract handler
// needed before H14), so this branch is inert for every pre-H14 pair.
func (c *Child) handleRetract(frame voiceframe.Frame) {
	p, ok := c.getPipeline(frame.CallID)
	if !ok {
		c.logger.Debug("voicechild: retract for unknown call", "call_id", frame.CallID)
		return
	}
	payload, err := decodeRetractPayload(frame.Text)
	if err != nil {
		// Unknown/absent payload: DEBUG + ignore (the decided posture -
		// the clear already stopped the audio; a malformed retract must
		// never tear the call down).
		c.logger.Debug("voicechild: retract payload ignored",
			"call_id", frame.CallID, "err", err)
		return
	}
	p.retractFirstSentence(payload)
}

// handleClear drops queued TTS audio for the call and stops pending writes
// to the call's .out socket (C2: clear stops playback for THAT call only).
func (c *Child) handleClear(frame voiceframe.Frame) {
	p, ok := c.getPipeline(frame.CallID)
	if !ok {
		c.logger.Debug("voicechild: clear for unknown call", "call_id", frame.CallID)
		return
	}
	p.clear()
}

// handleEnd tears down the call's pipeline.
func (c *Child) handleEnd(frame voiceframe.Frame) {
	p, ok := c.dropPipeline(frame.CallID)
	if !ok {
		c.logger.Debug("voicechild: end for unknown call", "call_id", frame.CallID)
		return
	}
	c.logger.Info("voicechild: pipeline torn down", "call_id", frame.CallID, "reason", frame.Reason)
	// A4-1 (bughunt 2026-11-25): the teardown waits (analyzer-init
	// barrier, the 5 s transcript-consumer bound) run OFF the single C1
	// dispatch loop — a synchronous close here stalled every OTHER live
	// call's say/clear/end frames behind it. dropPipeline above is the
	// once-guard: the routing-map delete makes double-close across
	// handleEnd / failCall / the socket-exit sweep impossible.
	c.closePipelineAsync(p, "end-frame")
}
