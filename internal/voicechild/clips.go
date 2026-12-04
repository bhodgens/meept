package voicechild

// Filler-clip cache: child-side render + playback (plan tree
// docs/plans/20261113-filler-clips-and-context-warm, leaf phase1-clips/03).
//
// Contract (master.md C1/C2/C3, FROZEN; orchestrator adjudications A1-A5
// are binding):
//
//   - A say frame may carry clip_id (the 64-hex clipstore key for its
//     text). On a store hit the cached PCM replaces the provider call
//     ENTIRELY (zero Speak, adjudication A2) and rides the EXACT same
//     playback lane as synthesized audio — pacing, barge-in clear, and the
//     played edge are untouched because the swap happens at the reader,
//     upstream of playbackStream. On a miss (or invalid key, or an open
//     error) the frame falls through to today's live tts.Speak(text) path,
//     byte-identical. No opportunistic backfill on the fallback (decided
//     out of scope by the orchestrator review).
//   - A clip_render frame carries up to 32 {key,text} specs. Entries the
//     store already has answer clip_ready ok:true with zero synth
//     (idempotent warm); misses render in the BACKGROUND through a
//     provider built with the canonical clip sample rate (adjudication
//     A1: 16000 Hz, mono s16le — never the call's negotiated rate, so a
//     PCMU@8k call can never poison the shared store), then store.Put +
//     clip_ready ok:true; any failure answers ok:false with a WARN.
//     Renders run at bounded concurrency ONE on a call-scoped context:
//     the worker dies with pipeline teardown (end frame / EOF), never
//     after.
//   - Renders need the TTS providers, which only exist after the keys
//     frame. A clip_render that arrives earlier queues (cap 256,
//     drop-oldest with a WARN) and drains once keys land.
//   - The clip path is audio-only: the say frame's text remains the
//     transcript source (R6), and no clip frame ever carries PCM.

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// clipCanonicalRate is the STORE rate for every cached clip
// (adjudication A1): mono s16le at 16000 Hz. Render builds its
// ProviderConfig with exactly this rate; playback resamples from
// Meta.SampleRate to the call's negotiated rate.
const clipCanonicalRate = 16000

// clipRenderQueueCap bounds the pending render list before keys arrive
// (adjudication A3): the daemon shards pools at 32 clips/frame, so 256
// entries is ~8 warm-up frames deep; beyond that the OLDEST entries drop
// with a WARN (they are re-requested on the next planner pass / reload).
const clipRenderQueueCap = 256

// F10 yield settle: a clip_render re-request can land in the SAME instant a
// barge-in clear retires the live synth job. Settle briefly before deciding
// to defer, so a request that races the clear still renders this pass.
// Purely a scheduling settle (not a user knob): zero delay on the idle
// path, and p.ctx.Done() ends it early on teardown. No I/O under any lock.
const (
	clipYieldSettlePoll    = 20 * time.Millisecond
	clipYieldSettleRetries = 5
)

// clipRekickDelay bounds the busy-retire deferral (bughunt 2026-11-19
// L1): after the render worker retires because live synth is busy with
// specs still queued, a one-shot timer relaunches it this long later if
// the queue is still non-empty and the pipeline alive. Without it only
// a NEW clip_render frame relaunched the worker, so on a chatty call
// prewarm could defer for the whole call. Package var (not const) so
// tests can shrink the window; production always uses 2 s.
var clipRekickDelay = 2 * time.Second

// Resampler converts an s16le mono PCM reader from inRate to outRate. The
// implementation lives in the providers package (jargo's streaming
// resampler); voicechild cannot import providers (the factory interfaces
// make that edge a cycle), so cmd/meept-voice injects it via
// Child.SetResampler. A child without a wired resampler never plays a
// clip whose stored rate differs from the call's negotiated rate — the
// say degrades to today's live-synth path instead of emitting pitched
// audio (fail-safe, adjudication A1).
type Resampler func(src io.Reader, inRate, outRate int) (io.ReadCloser, error)

// SetResampler injects the PCM rate converter used by the clip playback
// path. Call before Run; nil keeps the fail-safe described on Resampler.
func (c *Child) SetResampler(fn Resampler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resampler = fn
}

// resamplerFor reads the injected seam under the mu regime.
func (c *Child) resamplerFor() Resampler {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.resampler
}

// resamplerForChild reads the child's injected resampler, nil-safe for
// hand-built pipelines (child == nil in some unit shapes).
func (p *pipeline) resamplerForChild() Resampler {
	if p.child == nil {
		return nil
	}
	return p.child.resamplerFor()
}

// ttsFactoryFor reads the TTS factory under the mu regime (the render
// path constructs a dedicated provider instance per batch; see
// renderProvider).
func (c *Child) ttsFactoryFor() TTSFactory {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ttsFactory
}

// closeClipReader closes a clip reader, logging a close error rather
// than discarding it (repo no-ignored-errors rule; the close runs off
// every lock at every call site — mutexio posture unchanged).
func closeClipReader(p *pipeline, rc io.Closer) {
	if rc == nil {
		return
	}
	if err := rc.Close(); err != nil {
		p.logger.Debug("voicechild: clip reader close failed", "call_id", p.ccid, "err", err)
	}
}

// openClip resolves a say frame's clip_id into a playback reader
// (adjudication A2). ok=false means "miss or unusable": the caller falls
// through to the live Speak path unchanged. A stored clip whose
// Meta.SampleRate differs from the call's negotiated rate is resampled
// (A1); without a wired resampler that entry is treated as a miss rather
// than played at the wrong pitch. File I/O happens with NO lock held
// (mutexio posture).
func (p *pipeline) openClip(key string) (io.ReadCloser, string, bool) {
	if p.clipStore == nil || key == "" {
		return nil, "", false
	}
	rc, meta, err := p.clipStore.Get(key)
	if err != nil {
		// store.Get already cleans corrupt pairs (Contract C2: a corrupt
		// entry is a miss that regenerates). Log at debug: the live-synth
		// fallback makes this invisible to the call.
		p.logger.Debug("voicechild: clip store miss", "call_id", p.ccid, "key", key, "err", err)
		return nil, "", false
	}
	rate := meta.SampleRate
	if rate <= 0 {
		// Meta written by an unknown producer without a rate: trust the
		// canonical contract value only when the call negotiated it, else
		// fall back to live synth.
		rate = clipCanonicalRate
	}
	if rate != p.sampleRt {
		rs := p.resamplerForChild()
		if rs == nil {
			closeClipReader(p, rc)
			p.logger.Debug("voicechild: clip rate mismatch and no resampler wired; live synth",
				"call_id", p.ccid, "key", key, "clip_rate", rate, "call_rate", p.sampleRt)
			return nil, "", false
		}
		out, rerr := rs(rc, rate, p.sampleRt)
		if rerr != nil {
			closeClipReader(p, rc)
			p.logger.Debug("voicechild: clip resample failed; live synth",
				"call_id", p.ccid, "key", key, "err", rerr)
			return nil, "", false
		}
		return out, key, true
	}
	return rc, key, true
}

// emitClipPlayed logs the cached-playback INFO line (adjudication A5):
// printed by the playback worker the moment a clip-sourced reader enters
// the pacing loop, so `grep 'say played from clip'` proves the store
// served audio for the live smoke (root Integration Test Plan step 4).
// key only — never provider material beyond the existing posture.
func (p *pipeline) emitClipPlayed(key string) {
	p.logger.Info("voicechild: say played from clip", "call_id", p.ccid, "key", key)
}

// handleClipRender routes a C1 clip_render frame to its call's pipeline,
// or — when the call id carries the reserved prewarm prefix — to the
// connection's prewarm render lane (Contract CP6), which renders into the
// clip store with NO live call pipeline. An unknown non-prewarm call is a
// debug no-op: the planner fires on setup, and a frame racing pipeline
// registration (or arriving after teardown) must never error the child
// (fail the call, not the child — here not even the call).
func (c *Child) handleClipRender(ctx context.Context, frame voiceframe.Frame) {
	if strings.HasPrefix(frame.CallID, PrewarmCallIDPrefix) {
		c.startPrewarmRender(ctx, frame)
		return
	}
	p, ok := c.getPipeline(frame.CallID)
	if !ok {
		c.logger.Debug("voicechild: clip_render for unknown call", "call_id", frame.CallID)
		return
	}
	p.enqueueClipRenders(frame.Clips)
}

// PrewarmCallIDPrefix is the reserved call-id prefix of the prewarm render
// lane (Contract CP6). The SOURCE OF TRUTH is voiceframe.PrewarmCallIDPrefix
// (shared with the daemon, stdlib-only); this alias is the bare name the
// child package uses. voicechild never imports internal/voice.
const PrewarmCallIDPrefix = voiceframe.PrewarmCallIDPrefix

// startPrewarmRender runs one prewarm render pass OFF the C1 dispatch
// loop: a render synthesises whole clips, and the shared text socket also
// carries live calls — the loop must never block on it. Passes are
// serialized by the connection's one-slot lane token (CP6: one render lane
// per connection). The pass rides ctx, the connection lifetime, so a
// teardown cancels mid-render instead of stranding a goroutine.
func (c *Child) startPrewarmRender(ctx context.Context, frame voiceframe.Frame) {
	lane := c.prewarmLaneFor()
	go func() {
		select {
		case lane <- struct{}{}:
		case <-ctx.Done():
			return // connection gone: the frame is moot
		}
		defer func() { <-lane }()
		c.prewarmRender(ctx, frame)
	}()
}

// prewarmRender is one prewarm render pass (CP6): for each {key,text}
// spec, a store hit answers clip_ready ok:true with ZERO synthesis and a
// Touch (CP1 LRU); a miss synthesises through a provider built from the
// keys-line identity at the CANONICAL clip rate, Puts the clip with
// Meta.Class = the keys-line clip_class and Meta.Ref = the call-id suffix,
// then answers ok:true. Every failure answers ok:false and never a second
// speech path: no PCM is written to any socket and nothing is registered
// in any call map. One clip_ready per key, echoing the received call id.
// After the pass, ONE Store.Sweep with the keys-line policy (CP1/CP9).
func (c *Child) prewarmRender(ctx context.Context, frame voiceframe.Frame) {
	start := time.Now()
	ref := strings.TrimPrefix(frame.CallID, PrewarmCallIDPrefix)
	// Identity scoping (bughunt 2026-11-30 P2-H3): the render resolves its
	// identity by ITS OWN call id — the exact id the daemon's prewarm pass
	// stamped on BOTH the identity keys line and this frame
	// (voice_prewarm.go prewarmSendKeys/prewarmPass). A keys line for any
	// other call (a live call's, or another employee's prewarm) can never
	// satisfy this lookup, so a clip is always rendered and Puts under the
	// identity it was requested for — never under a foreign one.
	identity, hasIdentity := c.prewarmKeysFor(frame.CallID)
	store := c.clipStoreFor()
	if !hasIdentity {
		// No identity keys line for THIS prewarm id: there is no provider
		// identity to build from. Answer ok:false per key (the daemon
		// treats the render as not-ready and never waits on it — CP6
		// degradation). Fail-closed: never fall back to another call's
		// stashed identity.
		c.logger.Warn("voicechild: prewarm render before identity keys line", "call_id", frame.CallID)
	}
	if store == nil {
		c.logger.Warn("voicechild: prewarm render without store configured", "call_id", frame.CallID)
	}

	// The render provider is built LAZILY on the first miss: a fully warm
	// pass never constructs or speaks through one (CP1 zero-synth hit).
	var tts TTSProvider
	hits, misses := 0, 0
	for _, spec := range frame.Clips {
		ok := false
		switch {
		case spec.Key == "":
			c.logger.Warn("voicechild: prewarm render entry with empty key", "call_id", frame.CallID)
		case store == nil || !hasIdentity:
			// Warned once above; every key still gets its ok:false echo.
		case store.Has(spec.Key):
			hits++
			// CP1: a hit refreshes the .pcm mtime the sweep's LRU reads.
			// Best-effort bookkeeping: a touch failure must never flip the
			// answer (the clip IS warm) nor fail the pass.
			if err := store.Touch(spec.Key); err != nil {
				c.logger.Debug("voicechild: prewarm clip touch failed", "err", err, "call_id", frame.CallID, "key", spec.Key)
			}
			ok = true
		default:
			misses++
			ok = c.renderPrewarmClipFlighted(ctx, store, identity, frame.CallID, ref, &tts, spec)
		}
		if err := c.emitClipReady(ctx, frame.CallID, spec.Key, ok); err != nil {
			c.logger.Warn("voicechild: emit clip_ready", "err", err, "call_id", frame.CallID, "key", spec.Key)
		}
	}

	c.logger.Info("voice opening render", "employee", ref, "hits", hits, "misses", misses,
		"ms", time.Since(start).Milliseconds())

	// CP1/CP6: ONE sweep per render pass, keys-line policy, Protect nil.
	// A ZERO policy value is not "off": the caller resolves it into the
	// clipstore defaults (500 keyed / 1 h ephemeral), so a default config
	// stays bounded. The interval keeps a per-dial pass from stat-ing the
	// whole store on every call.
	//
	// Bughunt 2026-11-30 P2-H1: the sweep runs on its OWN bounded ctx —
	// context.WithoutCancel drops the pass/connection cancellation (the
	// bound is clipSweepTimeout; the child process is the lifetime) — and
	// the 10-minute slot resolves only AFTER the sweep: a successful sweep
	// stamps the interval, a failed or cancelled one releases the slot so
	// the NEXT pass retries immediately instead of deferring a full
	// interval. Pins: clips_sweep_gate_test.go.
	if store == nil {
		return
	}
	finish, due := claimSweepSlot(time.Now())
	if !due {
		return
	}
	sweepCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), clipSweepTimeout)
	defer cancel()
	stats, err := store.Sweep(sweepCtx, clipstore.SweepPolicy{
		MaxKeyed:     identity.ClipSweepMaxKeyed,
		EphemeralTTL: time.Duration(identity.ClipSweepTTLMin) * time.Minute,
	})
	if err != nil {
		finish(false)
		c.logger.Warn("voicechild: clipstore sweep failed", "err", err, "call_id", frame.CallID)
		return
	}
	finish(true)
	c.logger.Info("voice clipstore sweep", "scanned", stats.Scanned,
		"keyed", stats.DeletedKeyed, "ephemeral", stats.DeletedEphemeral,
		"protected", stats.Protected)
}

// renderPrewarmClipFlighted is the cross-pass keyed single-flight over
// renderPrewarmClip (bughunt 2026-12-02 CI: the e2e warm call's live
// render and the real call's prewarm pass overlapped on the same key —
// both checked Has -> miss -> Speak before either Put, and the same text
// was synthesized twice). Entry: claim the key's flight. A claimant that
// finds an existing flight is a WAITER: it blocks (ctx-cancellable) for
// the owner to finish, then re-checks the store — a successful owner Put
// answers the hit (CP1 touch + ok:true, zero synth); a failed/cancelled
// owner releases the waiter to render the key itself. The flight claimant
// (owner) renders and ALWAYS releases the flight on exit (defer), so a
// panic or early return can never strand later waiters on a closed-over
// channel, and the map never leaks keys.
func (c *Child) renderPrewarmClipFlighted(ctx context.Context, store *clipstore.Store, identity KeysFrame, callID, ref string, tts *TTSProvider, spec voiceframe.ClipSpec) bool {
	flight, isWaiter := c.prewarmFlightFor(spec.Key)
	if !isWaiter {
		// Owner: render, then release (close + map delete) no matter how
		// the render ends — success, failure, or cancellation.
		defer c.prewarmFlightDone(spec.Key)
		return c.renderPrewarmClip(ctx, store, identity, callID, ref, tts, spec)
	}
	// Waiter: block on the owner's completion. A ctx cancelled while
	// waiting (teardown) aborts WITHOUT rendering — the frame is moot and
	// the planner re-requests on the next pass.
	if !c.prewarmFlightWait(ctx, flight) {
		return false
	}
	// The owner finished. A store hit means the owner's Put landed: serve
	// the cache (touch + ok:true), zero synth.
	if store.Has(spec.Key) {
		if err := store.Touch(spec.Key); err != nil {
			c.logger.Debug("voicechild: prewarm clip touch failed", "err", err, "call_id", callID, "key", spec.Key)
		}
		return true
	}
	// C6 (bughunt 2026-12-04): the owner failed or was cancelled before
	// Put. Do NOT render outside the flight map — two concurrent waiters
	// released by the same failed owner would both Speak (the exact
	// double-synth shape the single-flight exists to close, reintroduced
	// on the failure path). RE-CLAIM the key's flight instead: the first
	// re-claimant becomes the retry owner (releasing the flight on every
	// exit, same discipline as above), any concurrent re-claimant becomes
	// its waiter and loops back to the store check. Unbounded in theory
	// only when every retry keeps failing with live waiters; each pass
	// is ctx-cancellable and bounded by the render timeout, and the
	// store's content-addressed Put keeps every landed outcome benign.
	// RED-PROOF (pre-fix shape restored, pin run): the pin FAILED with
	// "synthesized 3 times" (owner fail + 2 out-of-map waiter renders).
	for {
		retryFlight, retryIsWaiter := c.prewarmFlightFor(spec.Key)
		if !retryIsWaiter {
			defer c.prewarmFlightDone(spec.Key)
			return c.renderPrewarmClip(ctx, store, identity, callID, ref, tts, spec)
		}
		if !c.prewarmFlightWait(ctx, retryFlight) {
			return false
		}
		if store.Has(spec.Key) {
			if err := store.Touch(spec.Key); err != nil {
				c.logger.Debug("voicechild: prewarm clip touch failed", "err", err, "call_id", callID, "key", spec.Key)
			}
			return true
		}
		// The retry owner also failed: loop and re-claim again.
	}
}

// renderPrewarmClip synthesises and stores ONE prewarm clip. The provider
// is built on first use and cached in *tts for the rest of the pass
// (identity is immutable per pass, so one instance serves every miss).
// ok=false on any failure: no store, provider construction, Speak, Put —
// the caller answers clip_ready ok:false.
func (c *Child) renderPrewarmClip(ctx context.Context, store *clipstore.Store, identity KeysFrame, callID, ref string, tts *TTSProvider, spec voiceframe.ClipSpec) bool {
	if *tts == nil {
		built, err := c.prewarmProvider(identity)
		if err != nil {
			c.logger.Warn("voicechild: prewarm render provider failed", "err", err, "call_id", callID, "key", spec.Key)
			return false
		}
		*tts = built
	}
	reader, err := (*tts).Speak(WithTTSContext(ctx, callID), spec.Text)
	if err != nil {
		if ctx.Err() != nil {
			return false // teardown: the frame is moot, the planner re-requests
		}
		c.logger.Warn("voicechild: prewarm render speak failed", "err", err, "call_id", callID, "key", spec.Key)
		return false
	}
	if reader == nil {
		c.logger.Warn("voicechild: prewarm render speak returned nil reader", "call_id", callID, "key", spec.Key)
		return false
	}

	meta := clipstore.Meta{
		Text:       spec.Text,
		Vendor:     identity.TTSVendor,
		Model:      identity.TTSModel,
		Voice:      identity.TTSVoice,
		SampleRate: clipCanonicalRate, // A1: the store is canonical 16k, never the wire codec
		// CP6: the keys-line class ("" and any unknown value resolve to
		// keyed through CP1's EffectiveClass) and the call-id suffix (the
		// employee id) as telemetry-only ref.
		Class: clipstore.Meta{Class: identity.ClipClass}.EffectiveClass(),
		Ref:   ref,
	}
	if err := store.Put(spec.Key, meta, reader); err != nil {
		if cerr := reader.Close(); cerr != nil {
			c.logger.Debug("voicechild: prewarm clip reader close failed", "call_id", callID, "key", spec.Key, "err", cerr)
		}
		if ctx.Err() != nil {
			return false // teardown mid-write: half-rendered entry is not stored
		}
		c.logger.Warn("voicechild: prewarm clip store put failed", "err", err, "call_id", callID, "key", spec.Key)
		return false
	}
	if cerr := reader.Close(); cerr != nil {
		c.logger.Debug("voicechild: prewarm clip reader close failed", "call_id", callID, "key", spec.Key, "err", cerr)
	}
	c.logger.Info("voicechild: prewarm clip rendered", "call_id", callID, "key", spec.Key,
		"sample_rate", clipCanonicalRate)
	return true
}

// prewarmProvider builds the render provider from the keys-line identity
// at the CANONICAL clip rate (adjudication A1) — never a negotiated wire
// codec rate, so an 8 kHz call can never poison the shared store. It is
// the prewarm twin of pipeline.renderProvider: same identity fields, no
// pipeline.
func (c *Child) prewarmProvider(k KeysFrame) (TTSProvider, error) {
	factory := c.ttsFactoryFor()
	if factory == nil {
		return nil, errNoTTSProvider
	}
	cfg := ProviderConfig{
		Vendor:         k.TTSVendor,
		Model:          k.TTSModel,
		BaseURL:        k.TTSBaseURL,
		Voice:          k.TTSVoice,
		SampleRate:     clipCanonicalRate,
		Qwen3ChunkSize: k.Qwen3ChunkSize,
	}
	tts, err := factory(cfg, k.TTSKey)
	if err != nil {
		return nil, fmt.Errorf("voicechild: construct prewarm render provider: %w", err)
	}
	return tts, nil
}

// enqueueClipRenders appends the frame's specs to the pipeline's render
// queue and lazily starts the single-per-pipeline render worker. The
// queue cap drops the OLDEST entries with a WARN (they ride the next
// planner pass); the worker serializes everything, so render concurrency
// is bounded at ONE for the whole call by construction.
func (p *pipeline) enqueueClipRenders(specs []voiceframe.ClipSpec) {
	if len(specs) == 0 {
		return
	}
	p.clipMu.Lock()
	p.clipQueue = append(p.clipQueue, specs...)
	if overflow := len(p.clipQueue) - clipRenderQueueCap; overflow > 0 {
		// Drop the OLDEST entries (bounded, drop-oldest with a WARN —
		// adjudication A3): the daemon planner re-requests every miss on
		// the next call setup / config-reload pass, so a dropped entry
		// costs a later render, never a permanent hole.
		p.clipQueue = append(p.clipQueue[:0:0], p.clipQueue[overflow:]...)
		p.logger.Warn("voicechild: clip render queue full; dropped oldest",
			"call_id", p.ccid, "cap", clipRenderQueueCap, "dropped", overflow)
	}
	workerUp := p.clipWorkerUp
	if !workerUp {
		p.clipWorkerUp = true
		p.stopClipRekickLocked()
	}
	p.clipMu.Unlock()

	if !workerUp {
		go p.clipRenderWorker()
	}
}

// stopClipRekickLocked disarms the busy-retire re-kick timer. Caller
// holds clipMu; Timer.Stop is pure scheduling, no I/O (mutexio-safe).
func (p *pipeline) stopClipRekickLocked() {
	if p.clipRekickTimer != nil {
		p.clipRekickTimer.Stop()
		p.clipRekickTimer = nil
	}
}

// armClipRekick schedules the one-shot busy-retire relaunch (bughunt
// 2026-11-19 L1). Called OFF every lock after the worker retired on a
// busy lane with specs still queued. The fire re-checks under clipMu:
// empty queue, an already-running worker, or a dead pipeline all cancel
// the relaunch — the timer never renders, never nests locks, and dies
// with teardown (close() stops it; the ctx check is the backstop for a
// fire racing the cancel).
func (p *pipeline) armClipRekick() {
	p.clipMu.Lock()
	defer p.clipMu.Unlock()
	if p.clipWorkerUp || len(p.clipQueue) == 0 {
		return
	}
	if p.ctx != nil && p.ctx.Err() != nil {
		return // teardown: never arm into a dead pipeline
	}
	p.stopClipRekickLocked()
	p.clipRekickTimer = time.AfterFunc(clipRekickDelay, func() {
		p.clipMu.Lock()
		p.clipRekickTimer = nil
		if p.clipWorkerUp || len(p.clipQueue) == 0 || p.ctx.Err() != nil {
			p.clipMu.Unlock()
			return
		}
		p.clipWorkerUp = true
		p.clipMu.Unlock()
		go p.clipRenderWorker()
	})
}

// clipRenderWorker drains the render queue serially (concurrency ONE) on
// the pipeline ctx: a call teardown (end frame / EOF -> p.close cancels
// p.ctx) kills an in-flight render AND strands nothing — the daemon
// planner re-requests on the next call or config reload. The first item
// waits for the keys frame (providers do not exist before it).
func (p *pipeline) clipRenderWorker() {
	// Wait once for keys (the render provider needs the per-call TTS
	// identity from the keys frame). p.ctx bounds the wait: a call that
	// dies before keys simply never renders. A nil keysReady (a
	// hand-built pipeline that skipped newPipeline) waits on p.ctx only.
	if p.keysReady != nil {
		select {
		case <-p.keysReady:
		case <-p.ctx.Done():
			p.clipMu.Lock()
			p.clipWorkerUp = false
			p.clipQueue = nil
			p.stopClipRekickLocked()
			p.clipMu.Unlock()
			return
		}
	} else if p.ctx != nil && p.ctx.Err() != nil {
		p.clipMu.Lock()
		p.clipWorkerUp = false
		p.clipQueue = nil
		p.stopClipRekickLocked()
		p.clipMu.Unlock()
		return
	}
	for {
		p.clipMu.Lock()
		if len(p.clipQueue) == 0 {
			p.clipWorkerUp = false
			p.stopClipRekickLocked()
			p.clipMu.Unlock()
			return
		}
		p.clipMu.Unlock()

		// F10: never start a background render Speak while the turn lane
		// is busy — a live synth job is outstanding (head-of-burst Speak or
		// a prefetch) OR audio is actively speaking. Two concurrent Speaks
		// on the same provider starve each other (and the shared qwen3
		// server), and a caller interruption must never queue behind filler.
		// CHECK BEFORE POPPING: on a busy lane the spec stays at the queue
		// head and the worker retires, so the daemon's next clip_render pass
		// re-requests it (renders are idempotent, so deferral loses nothing).
		// A barge-in clear cancels live synths via playGen but never touches
		// clipQueue, so a deferred spec is never lost by an interrupt.
		// liveSynthBusy may settle-sleep under playMu only — never clipMu.
		// Bughunt L1: the retire also arms a bounded one-shot re-kick, so a
		// chatty call with no new clip_render frames still renders the
		// queued specs once the lane frees (arm runs OFF every lock).
		if p.liveSynthBusy() {
			p.clipMu.Lock()
			p.clipWorkerUp = false
			p.clipMu.Unlock()
			p.armClipRekick()
			return
		}

		p.clipMu.Lock()
		// Only this worker pops, so the queue is still non-empty here; the
		// re-check keeps the empty-queue exit correct if state ever changes.
		if len(p.clipQueue) == 0 {
			p.clipWorkerUp = false
			p.stopClipRekickLocked()
			p.clipMu.Unlock()
			return
		}
		spec := p.clipQueue[0]
		p.clipQueue = p.clipQueue[1:]
		p.clipMu.Unlock()

		if p.ctx.Err() != nil {
			// Teardown mid-queue: retire the worker without rendering.
			// The clear-on-exit is not needed — the ctx is dead and the
			// pipeline map entry is already gone.
			p.clipMu.Lock()
			p.clipWorkerUp = false
			p.stopClipRekickLocked()
			p.clipMu.Unlock()
			return
		}
		p.renderClip(spec)
	}
}

// liveSynthBusy reports whether the turn lane has live synthesis work: an
// outstanding Speak (head-of-burst or a bounded prefetch in synthJobs) or
// audio actively playing (speaking). Both flags are read under the SINGLE
// playMu regime — no new lock, and no I/O under the lock (C3 lock rule).
// A nil ctx (hand-built pipeline) skips the settle: no live turn can be in
// flight there, so the idle check below is decisive.
func (p *pipeline) liveSynthBusy() bool {
	busy := func() bool {
		p.playMu.Lock()
		active := len(p.synthJobs) > 0 || p.speaking
		p.playMu.Unlock()
		return active
	}()
	if !busy || p.ctx == nil {
		return busy
	}
	// Settle only on the overlap path: a re-request racing a barge-in clear
	// sees the retired job drain from synthJobs within a frame or two and
	// renders this pass instead of waiting for a whole extra planner pass.
	// Teardown ends the settle early; nothing is held across the sleeps.
	for i := 0; i < clipYieldSettleRetries && busy; i++ {
		timer := time.NewTimer(clipYieldSettlePoll)
		select {
		case <-p.ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return true // teardown: caller never renders
		case <-timer.C:
		}
		busy = func() bool {
			p.playMu.Lock()
			active := len(p.synthJobs) > 0 || p.speaking
			p.playMu.Unlock()
			return active
		}()
	}
	return busy
}

// renderClip renders one {key,text} spec into the store. Every failure
// mode (no store, provider construction, Speak, Put) answers
// clip_ready ok:false and NEVER touches the turn lane — a broken clip
// path must never fail a call (branch orchestrator rule).
func (p *pipeline) renderClip(spec voiceframe.ClipSpec) {
	sendOK := func(ok bool) {
		if p.child == nil {
			return
		}
		if err := p.child.emitClipReady(p.ctx, p.ccid, spec.Key, ok); err != nil {
			p.logger.Warn("voicechild: emit clip_ready", "err", err, "call_id", p.ccid, "key", spec.Key)
		}
	}

	if spec.Key == "" {
		p.logger.Warn("voicechild: clip_render entry with empty key")
		sendOK(false)
		return
	}
	store := p.clipStore
	if store == nil {
		p.logger.Warn("voicechild: clip render without store configured")
		sendOK(false)
		return
	}
	// Already warm: idempotent ack, zero synth work.
	if store.Has(spec.Key) {
		p.logger.Debug("voicechild: clip already warm", "call_id", p.ccid, "key", spec.Key)
		sendOK(true)
		return
	}

	// Cross-render single-flight (bughunt 2026-12-02 CI): a prewarm render
	// pass on the shared connection may be rendering this exact key RIGHT
	// NOW (the daemon prewarms the next caller's line while this call's
	// planner still renders it) — both checked Has -> miss -> Speak before
	// either Put, and the same text was synthesized twice. Join the key's
	// flight when one exists: wait (ctx-cancellable) for the owner, then
	// re-check the store — a landed Put answers the hit (zero synth); a
	// failed owner releases this render to proceed. As the FIRST claimant
	// this render OWNS the flight and releases it on every exit path, so
	// later waiters can never strand and the flight map never leaks keys.
	if p.child != nil {
		flight, isWaiter := p.child.prewarmFlightFor(spec.Key)
		if isWaiter {
			for {
				if !p.child.prewarmFlightWait(p.ctx, flight) {
					return // cancelled while waiting: teardown, the frame is moot
				}
				if store.Has(spec.Key) {
					// The owner's Put landed: serve the cache exactly
					// like the fast path above (CP1 touch + ok:true,
					// zero synth).
					if terr := store.Touch(spec.Key); terr != nil {
						p.logger.Debug("voicechild: prewarm clip touch failed", "err", terr, "call_id", p.ccid, "key", spec.Key)
					}
					sendOK(true)
					return
				}
				// C6 (bughunt 2026-12-04): the owner failed or was
				// cancelled before Put. Do NOT render outside the
				// flight map — concurrent waiters of the same failed
				// key would both Speak (the double-synth shape on the
				// failure path). RE-CLAIM the flight: the first
				// re-claimant owns the retry render (with the same
				// defer-done release discipline), the rest loop back
				// through the wait + store check.
				retryFlight, retryIsWaiter := p.child.prewarmFlightFor(spec.Key)
				if !retryIsWaiter {
					defer p.child.prewarmFlightDone(spec.Key)
					flight = nil // owned the retry: fall through to render
					break
				}
				flight = retryFlight
			}
		} else {
			defer p.child.prewarmFlightDone(spec.Key)
		}
	}

	tts, err := p.renderProvider()
	if err != nil {
		p.logger.Warn("voicechild: clip render provider failed", "err", err, "call_id", p.ccid, "key", spec.Key)
		sendOK(false)
		return
	}

	// The render Speak runs on a child ctx of p.ctx: pipeline teardown
	// cancels it mid-generation (the providers all honor ctx at the
	// transport), so a pending render can never outlive the call.
	ctx, cancel := context.WithCancel(p.ctx)
	defer cancel()
	start := time.Now()
	reader, err := tts.Speak(WithTTSContext(ctx, p.ccid), spec.Text)
	if err != nil {
		if p.ctx.Err() != nil {
			return // teardown: the frame is moot, the planner re-requests
		}
		p.logger.Warn("voicechild: clip render speak failed", "err", err, "call_id", p.ccid, "key", spec.Key)
		sendOK(false)
		return
	}
	if reader == nil {
		p.logger.Warn("voicechild: clip render speak returned nil reader", "call_id", p.ccid, "key", spec.Key)
		sendOK(false)
		return
	}

	cfg := p.ttsConfigSnapshot()
	meta := clipstore.Meta{
		Text:       spec.Text,
		Vendor:     cfg.Vendor,
		Model:      cfg.Model,
		Voice:      cfg.Voice,
		SampleRate: clipCanonicalRate, // A1: the store is canonical 16k
		// Bytes: Put stamps the actual byte count (a truncated stream is
		// discarded as an error, never a corrupt entry — leaf 01 store).
	}
	if err := store.Put(spec.Key, meta, reader); err != nil {
		closeClipReader(p, reader)
		if p.ctx.Err() != nil {
			return // teardown mid-write: half-rendered entry is not stored
		}
		p.logger.Warn("voicechild: clip store put failed", "err", err, "call_id", p.ccid, "key", spec.Key)
		sendOK(false)
		return
	}
	closeClipReader(p, reader)
	p.logger.Info("voicechild: clip rendered", "call_id", p.ccid, "key", spec.Key,
		"render_ms", time.Since(start).Milliseconds(), "sample_rate", clipCanonicalRate)
	sendOK(true)
}

// renderProvider returns the TTS provider the render path speaks through,
// built with the CANONICAL clip rate (adjudication A1) — never the call's
// negotiated rate, so a PCMU@8k call cannot poison the shared store.
// When no real factory is wired (unit-test children) the pipeline's
// installed provider stands in: the fake records Speak calls exactly like
// the turn lane, and its byte output is rate-agnostic by test contract.
func (p *pipeline) renderProvider() (TTSProvider, error) {
	if p.child == nil {
		return nil, errNoTTSProvider
	}
	factory := p.child.ttsFactoryFor()
	if factory == nil {
		p.playMu.Lock()
		tts := p.tts
		p.playMu.Unlock()
		if tts == nil {
			return nil, errNoTTSProvider
		}
		return tts, nil
	}
	cfg := p.ttsConfigSnapshot()
	cfg.SampleRate = clipCanonicalRate
	p.playMu.Lock()
	ttsKey := p.ttsKey
	p.playMu.Unlock()
	tts, err := factory(cfg, ttsKey)
	if err != nil {
		return nil, fmt.Errorf("voicechild: construct clip render provider: %w", err)
	}
	return tts, nil
}

// ttsConfigSnapshot reads the call's stored TTS provider config under the
// playMu regime (the same lock constructProviders uses for the provider
// fields — audit fix 2 single-regime rule). No I/O under the lock.
func (p *pipeline) ttsConfigSnapshot() ProviderConfig {
	p.playMu.Lock()
	defer p.playMu.Unlock()
	return p.ttsCfg
}

// emitClipReady sends one clip_ready result frame (C3):
// {"call_id":"<ccid>","event":"clip_ready","key":"<64 hex>","ok":true|false}.
func (c *Child) emitClipReady(ctx context.Context, ccid, key string, ok bool) error {
	okv := ok
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventClipReady,
		Key:    key,
		OK:     &okv,
	})
}

// decodeTTSRefHash turns the keys frame's tts_ref_hash wire field into
// the refHash bytes Contract C1 feeds ClipKey. The daemon sends
// hex(sha256(reference-audio-bytes)) — or "" for a preset (non-clone)
// voice, which per the leaf-01 convention is the empty-bytes case: ""
// decodes to nil, and ClipKey(nil) == ClipKey([]byte{}) is pinned in
// clipstore/key_test.go. Malformed hex degrades to nil (the non-clone
// identity) rather than failing the call — the worst outcome is a clip
// key that never hits, which falls through to live synth.
func decodeTTSRefHash(s string) []byte {
	if s == "" {
		return nil
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return b
}

// clipSweepInterval bounds how often a render pass may sweep the store. A
// prewarm pass runs on every dial; the ceiling/ttl are coarse, so ten
// minutes is plenty to keep the store bounded without stat-ing the whole
// directory per call.
const clipSweepInterval = 10 * time.Minute

// clipSweepTimeout bounds ONE sweep pass (bughunt 2026-11-30 P2-H1): the
// sweep no longer rides the render-pass/connection ctx (a teardown there
// used to cancel the sweep mid-scan), so this self-owned timeout is the
// only runtime bound. It covers the store stat pass several times over;
// a stuck filesystem sweep is abandoned and retried by the next pass.
const clipSweepTimeout = 30 * time.Second

// clipSweepLast is the unix-nanos stamp of the last SUCCESSFUL sweep (0 =
// never). See claimSweepSlot for the claim/release discipline.
var clipSweepLast atomic.Int64

// claimSweepSlot resolves the 10-minute sweep throttle (bughunt
// 2026-11-30 P2-H1). The old shape claimed the slot BEFORE sweeping
// (sweepDue CAS'ed the stamp up front), so a cancelled or failed sweep
// burned the whole interval; now the slot is claimed tentatively and
// stamped ONLY by finish(true):
//
//	finish(true)  — the sweep completed: arm the 10-minute throttle.
//	finish(false) — the sweep failed or its ctx expired: RELEASE the slot
//	                (stamp back to 0), so the next render pass retries
//	                immediately instead of deferring a full interval.
//
// Racing passes lose the compare-and-swap and skip: one sweep per interval
// is the whole contract. The returned finish is idempotent (a forgotten
// call degrades to "slot released", the retriable posture).
func claimSweepSlot(now time.Time) (finish func(success bool), due bool) {
	last := clipSweepLast.Load()
	if last != 0 && now.Sub(time.Unix(0, last)) < clipSweepInterval {
		return func(bool) {}, false
	}
	if !clipSweepLast.CompareAndSwap(last, now.UnixNano()) {
		// A racing pass claimed the slot first: skip this one.
		return func(bool) {}, false
	}
	var once sync.Once
	return func(success bool) {
		once.Do(func() {
			if !success {
				clipSweepLast.Store(0) // release: the next pass retries now
			}
			// success: keep the stamp — the throttle is armed.
		})
	}, true
}
