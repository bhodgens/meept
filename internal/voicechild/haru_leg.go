package voicechild

// Local haru leg (plan docs/plans/20261129-haru-voice-leg, leaf 04;
// master contracts CH3/CH4/CH5). The SECOND construction-site switch
// (the omni O1 mirror): a keys frame carrying a non-empty haru_addr
// attaches a Haru duplex session ON TOP of the EXISTING cascade
// pipeline. The cascade stays authoritative — STT dispatch, say
// synthesis, the played edge, and the barge-in latch are all untouched;
// Haru adds the duck/inject choreography and the resume.
//
// Attach modes (CH4/CH5): when the child carries a mounted engine
// source (cmd/meept-voice's pool, A2 construction placement), the
// source Acquires the concrete instance address. Without a mount (the
// gate test binary, single-instance deployments) the keys frame's
// haru_addr dials directly — CH5's switch wording: non-empty haru_addr
// AND a resolvable engine adapter select the leg. Every failure mode
// (refused codec, Acquire failure, registry miss, Connect failure)
// degrades to the cascade for THAT call with a WARN — a haru-configured
// employee never loses voice.
//
// CH5 semantics (spike-frozen, scripts/haru_spike/02-answers.md):
//   - mic fan-out: every codec-derived chunk rides an ASYNC handoff to
//     the leg's paced feed queue; the STT path is byte-identical (the
//     pump goroutine never blocks on the session).
//   - duck = mute model audio + ZERO-feed (spike OQ2: stopping the
//     feed alone does not silence Haru, so the paced feed loop keeps
//     emitting frames while ducked — the session's own Feed zeros the
//     payloads, and the pacer parks real chunks until resume).
//   - duck-cap policy: a ducked window is counted in 20 ms frames; at
//     HaruMaxDuckFrames (default 130, the frozen spike cap — >=130-
//     frame ducks cause repetition loops) the leg re-engages phatically
//     (Resume; delivery continues unmuted; telemetry
//     haru_duck_cap_reengaged, exactly once per capped window).
//   - say/inject: the EXISTING cascade say-stream worker remains the
//     only .out writer for content; the leg ducks at inject start and
//     resumes after the natural drain (the played edge already rode the
//     bridge — C1: exactly ONE played after the FINAL byte of a
//     last:true stream, NEVER for an aborted stream).
//   - barge-in clear: the pipeline gen bump retires the inject; the leg
//     resumes IMMEDIATELY (idle-edge release posture).
//   - lifecycle: session Close + pool lease release exactly once on
//     every teardown path (call end, session error, child exit) — no
//     lease leak.
//
// The Haru self-text stream is OBSERVED (telemetry only, logged at
// DEBUG as a byte count, never dispatched) — brain content comes from
// STT finals via the existing path. EventModelAudio/EventInterrupted
// are observed-not-acted in this leaf (the inject bridge owns the
// output lane; no gate pins a Haru-audio playback path).
//
// Telemetry kinds (C4 — names only, never text/paths/card material;
// the loopback addr is the one CH2-permitted surface):
//   haru_leg_attached, haru_duck_start, haru_duck_end, haru_inject_done,
//   haru_duck_cap_reengaged, haru_resume, haru_pool_unavailable (WARN).
//
// Locks: leg state lives under haruLeg.legMu, taken ALONE (never nested
// with playMu or any other lock). Every use site snapshots the leg
// pointer under playMu (the omni field posture) and releases before any
// I/O — no I/O under any mutex (mutexio).

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/voice/haru"
)

// haruAdapterName is the registry key of the CA adapter (CH3: the
// speechcpp adapter registers itself at package init).
const haruAdapterName = "speechcpp"

// haruDefaultMaxDuckFrames is the frozen spike cap (CH1
// DefaultHaruMaxDuckFrames): a keys frame without the selector lands
// here. Mirrored locally — voicechild does not import internal/config.
const haruDefaultMaxDuckFrames = 130

// haruDefaultCardLanguage: speech.cpp cards REQUIRE a language (CH1);
// the card blob carries it, "en" otherwise.
const haruDefaultCardLanguage = "en"

// haruFrameInterval is the feed pacing tick (C2: one 20 ms frame per
// tick — the spike bridge's cadence; the duck-cap counter counts these
// frames).
const haruFrameInterval = 20 * time.Millisecond

// haruMicQueueDepth bounds the async fan-out queue (64 chunks = 1.28 s
// at 20 ms — the pcmCh bound posture). Overflow drops the OLDEST chunk:
// audio latency beats completeness for the phatic feed (the STT lane
// keeps its own full copy).
const haruMicQueueDepth = 64

// haruChunkBytes is the L16@16k 20 ms feed frame (voiceframe
// ChunkBytes("L16", 16000)); the leg only ever attaches to an
// L16@16k call (haruAttach refuses the rest), so the codec-derived
// value is a frozen constant here.
const haruChunkBytes = 640

// HaruEngineSource is the cmd-mounted engine pool seam (CH4, A2
// construction placement — voicechild cannot import providers, so the
// pool mounts behind this interface; *providers.HaruEnginePool
// satisfies it). Nil (tests, gate binary) keeps the pool-less attach
// mode: the keys frame's haru_addr dials directly.
type HaruEngineSource interface {
	Acquire(ctx context.Context) (addr string, release func(), err error)
}

// haruCardLanguage extracts the card blob's language (the CA start's
// flat language field). The blob is persona MATERIAL: only the language
// value is read, nothing is logged (C4).
func haruCardLanguage(card string) string {
	if card == "" {
		return haruDefaultCardLanguage
	}
	var c struct {
		Language string `json:"language"`
	}
	if json.Unmarshal([]byte(card), &c) != nil || c.Language == "" {
		return haruDefaultCardLanguage
	}
	return c.Language
}

// haruLeg is one attached call's duplex session driver. Constructed by
// haruAttach, owned by the pipeline (playMu-guarded pointer), torn down
// exactly once by haruTeardown or the session's own EventClosed.
type haruLeg struct {
	p      *pipeline
	sess   haru.Session
	events <-chan haru.Event

	ctx    context.Context
	cancel context.CancelFunc

	micQ  chan []byte // async fan-out queue (drop-oldest)
	chunk int         // feed chunk bytes (L16@16k = 640)

	releaseOnce sync.Once
	release     func() // the pool lease (or a no-op in pool-less mode)

	cap int // duck-window frame cap (selector or the frozen default)

	// legMu guards the duck-window state ALONE (never held across
	// session I/O — mutexio).
	legMu      sync.Mutex
	ducked     bool
	duckFrames int  // 20 ms frames elapsed in the open window
	reengaged  bool // the cap policy fired for the open window
}

// haruDefaultTemperature is the frozen CH1 session temperature default
// (config.DefaultHaruTemperature): a keys frame without the selector
// lands here (H6) - the wire field is omitempty, so absent decodes 0
// and 0 reaching the session is the #204 silence class.
const haruDefaultTemperature = 0.6

// haruSpeakFloor is the frozen temperature speak floor: a session
// temperature at or below this renders silence (spike 20261128, the
// issue #204 class), so a final value this low is floored to the
// default with a WARN (the pool construction-warn semantics, mirrored
// child-side - H6).
const haruSpeakFloor = 0.15

// haruTemperatureSource is the OPTIONAL capability the engine pool
// carries (bughunt 2026-11-30 H6): its NORMALIZED serve-level
// temperature (the frozen config default applied at construction) is
// the leg's fallback when the keys frame omits haru_temperature -
// one number, one source. *providers.HaruEnginePool implements it
// (Temperature()); a source without the capability falls back to the
// frozen default constant.
type haruTemperatureSource interface {
	Temperature() float64
}

// haruSessionTemperature resolves the session temperature for a keys
// frame (bughunt 2026-11-30 H6): <= 0 (absent/garbage selector) falls
// back to the mounted engine's normalized default, then the frozen
// config default; a positive value below the speak floor is floored to
// the default with the WARN (the caller gets a speaking engine, never a
// mute one); a healthy value rides verbatim.
func (p *pipeline) haruSessionTemperature(k KeysFrame) float64 {
	t := k.HaruTemperature
	if t <= 0 {
		t = 0
		if src := p.child.haruSourceFor(); src != nil {
			if ts, ok := src.(haruTemperatureSource); ok {
				t = ts.Temperature()
			}
		}
		if t <= 0 {
			t = haruDefaultTemperature
		}
	}
	if t > 0 && t <= haruSpeakFloor {
		p.logger.Warn("voicechild: haru session temperature below the speak floor renders silence (issue #204); flooring to the default",
			"temperature", t, "speak_floor", haruSpeakFloor, "frozen_default", haruDefaultTemperature,
			"call_id", p.ccid)
		return haruDefaultTemperature
	}
	return t
}

// haruAttach is the switch-site entry (handleKeys): attaches the leg
// when the applied keys frame carries a non-empty haru_addr. Absent
// selectors, a hand-built pipeline without a child, a non-L16@16k
// negotiation, or a nil session everywhere along the way leave the call
// byte-identical cascade (O1).
//
// ASYNC (bughunt 2026-11-30 H4): the attach runs on its own goroutine
// with a bounded ctx - a cold F16 engine load can take up to
// max_seconds=600, and running Acquire/Connect inline on the shared
// text-socket reader froze every call's say/clear/end behind one
// attach. haruAttach only VALIDATES + SPAWNS; every entry point
// (duck/inject/resume/mic fan-out/teardown) already reads the
// playMu-guarded leg pointer and no-ops while it is nil (the
// state-arrives-late class), and the completion wires the leg so later
// injects work. A failure logs the existing WARN; the call stays
// cascade. The attach/teardown race is anchored by haruAttachPending +
// haruAttachFailed under playMu: teardown (or the session's own
// EventClosed) drains a pending attach through its ctx cancel, and a
// post-teardown attach releases the lease exactly once (H5/H4).
func (p *pipeline) haruAttach(k KeysFrame) {
	if k.HaruAddr == "" || p.child == nil {
		return
	}
	if p.codec != "L16" || p.sampleRt != 16000 {
		// The CA feed is L16@16k (CH3): a call negotiated any other
		// way would feed mis-framed audio. Refuse the leg, keep the
		// call (named WARN, no selector material).
		p.logger.Warn("voicechild: haru leg refused; negotiated codec is not L16@16k",
			"codec", p.codec, "sample_rate", p.sampleRt, "call_id", p.ccid)
		return
	}
	p.playMu.Lock()
	already := p.haru != nil || p.haruAttachPending
	if already {
		p.playMu.Unlock()
		return // keys re-send: attach is idempotent, first wins
	}
	// Mark the attach pending BEFORE spawning so a re-sent keys frame
	// and a racing teardown both see it; haruTeardown drains it.
	p.haruAttachPending = true
	p.playMu.Unlock()

	// The attach ctx: derived from the PIPELINE ctx (never
	// context.Background()) with a timeout sized to the pool's spawn
	// budget - a cold F16 load can take minutes (haruReadyMaxWait 10m
	// inside the pool; the leg cap is the same budget).
	go p.haruAttachRun(k)
}

// haruAttachRun is the async attach body (H4): the synchronous
// Acquire + Connect + leg wiring, on the attach goroutine.
func (p *pipeline) haruAttachRun(k KeysFrame) {
	if k.HaruInjectMode == "user_stream" {
		// react-not-relay finding (spike 02-answers.md): kept for
		// research, never the shipped posture - the inject path stays
		// speaker_mix regardless; the WARN records the selector.
		p.logger.Warn("voicechild: haru_inject_mode user_stream selected; inject remains speaker_mix (react-not-relay, kept for research)",
			"call_id", p.ccid)
	}

	// Spawn budget: a cold engine load must not wedge the attach
	// goroutine forever; the pool's own readiness cap (10 min) is the
	// budget (the frozen max_seconds default's magnitude). The WithTimeout
	// child of p.ctx carries both the teardown cancellation and the budget.
	ctx, cancel := context.WithTimeout(p.ctx, 10*time.Minute)

	// Teardown-vs-attach race: if the call already ended (or the leg
	// tore down while we were spawning), drain NOW - the lease (if
	// acquired below) is released on the same exit path, exactly once.
	p.playMu.Lock()
	if !p.haruAttachPending {
		// teardown already consumed the pending attach.
		p.playMu.Unlock()
		cancel()
		return
	}
	p.playMu.Unlock()

	addr := k.HaruAddr
	release := func() {} // pool-less mode: nothing to return
	attachFailed := true // the deferred drain runs unless the leg took ownership
	defer func() {
		// Attach failed / raced teardown: clear the pending marker,
		// cancel the attach ctx, and release exactly once (a successful
		// attach hands `release` to the leg's teardown chain instead
		// and clears the flag - the drain is fully disarmed then).
		if !attachFailed {
			return
		}
		cancel()
		p.playMu.Lock()
		p.haruAttachPending = false
		p.playMu.Unlock()
		release()
	}()
	if src := p.child.haruSourceFor(); src != nil {
		acquired, rel, err := src.Acquire(ctx)
		if err != nil {
			// Cascade fallback for this call (CH5): a haru-configured
			// employee must not lose voice because the pool is
			// exhausted or stopped.
			p.logger.Warn("voicechild: haru_pool_unavailable; call continues on the cascade leg",
				"call_id", p.ccid)
			// RG2-R1: the kind rides the C1 ring additively; a send
			// failure degrades observability, never the call.
			if err := p.child.emitHaruKind(ctx, p.ccid, haruKindPoolUnavailable, ""); err != nil {
				p.logger.Debug("voicechild: haru_pool_unavailable frame send failed",
					"err", err, "call_id", p.ccid)
			}
			return
		}
		addr, release = acquired, rel
	}
	adapter, ok := haru.Lookup(haruAdapterName)
	if !ok {
		p.logger.Warn("voicechild: haru leg unavailable; no engine adapter registered; call continues on the cascade leg",
			"call_id", p.ccid)
		return
	}
	sess := adapter.NewSession(addr)
	cfg := haru.SessionConfig{
		Addr:     addr,
		VoiceRef: k.HaruVoiceRef,
		Card:     k.HaruCard,
		// H6: never let the wire's zero reach the session (the #204
		// silence class) - absent selectors fall back to the engine
		// default, sub-floor values are floored with the WARN.
		Temperature: p.haruSessionTemperature(k),
		Language:    haruCardLanguage(k.HaruCard),
	}
	if err := sess.Connect(ctx, cfg); err != nil {
		p.logger.Warn("voicechild: haru session connect failed; call continues on the cascade leg",
			"err", err, "call_id", p.ccid)
		return
	}
	capFrames := k.HaruMaxDuckFrames
	if capFrames <= 0 {
		capFrames = haruDefaultMaxDuckFrames
	}
	leg := &haruLeg{
		p:       p,
		sess:    sess,
		events:  sess.Events(),
		ctx:     ctx,
		cancel:  cancel,
		micQ:    make(chan []byte, haruMicQueueDepth),
		chunk:   haruChunkBytes,
		release: release,
		cap:     capFrames,
	}
	p.playMu.Lock()
	// Post-attach race: the call tore down (or the session died)
	// between Connect and this install - drain the fresh leg exactly
	// once instead of installing it into a dead pipeline.
	if !p.haruAttachPending {
		p.playMu.Unlock()
		leg.teardown()
		return
	}
	if p.haru != nil {
		// Double-attach (a keys re-send racing): first wins; drain the
		// newcomer.
		p.playMu.Unlock()
		leg.teardown()
		return
	}
	p.haru = leg
	p.haruAttachPending = false
	p.playMu.Unlock()
	// Telemetry (C4): call_id + loopback addr + the knob VALUE only -
	// never the voice-ref path or the card blob.
	p.logger.Info("voicechild: haru_leg_attached",
		"call_id", p.ccid, "addr", addr, "duck_frames_cap", capFrames)
	// RG2-R1: the kind itself rides the C1 ring (name-only — the addr
	// stays a log field, never a frame field).
	if err := p.child.emitHaruKind(ctx, p.ccid, haruKindLegAttached, ""); err != nil {
		p.logger.Debug("voicechild: haru_leg_attached frame send failed",
			"err", err, "call_id", p.ccid)
	}
	// Attach-time duck window (gate-pinned CH5 shape): the leg starts
	// ducked so Haru's phatic audio cannot collide with the call's
	// opening; the cap policy releases it when no inject claims the
	// window within cap frames.
	leg.openDuck()
	go leg.pacer()
	go leg.consumeEvents()
	// The deferred drain is disarmed: the leg's teardown chain
	// (teardown -> releaseOnce) now owns session Close + lease release
	// exactly once.
	attachFailed = false
}

// haruEnqueueMic is the fan-out handoff (pumpAudioIn, T2): one chunk
// onto the leg's paced queue. NEVER blocks — the STT path's latency is
// unchanged (drop-oldest on overflow; the STT lane keeps its own copy).
func (p *pipeline) haruEnqueueMic(chunk []byte) {
	p.playMu.Lock()
	leg := p.haru
	p.playMu.Unlock()
	if leg == nil {
		return
	}
	select {
	case leg.micQ <- chunk:
		return
	default:
	}
	select {
	case <-leg.micQ: // drop the oldest
	default:
	}
	select {
	case leg.micQ <- chunk:
	default:
	}
}

// haruInjectStart ducks the window for a say entering playback (T3).
// An open window (the attach-time duck) absorbs it — one window at a
// time, the cap policy governs.
//
// STALE GUARD (bughunt 2026-11-30 A9): a clear landing between the
// worker's dequeue-time generation check and this call retires the
// stream (playbackStream's own gen gate is about to return false).
// Ducking a dead generation orphans the window — no inject-end will
// ever close it, so Haru stays muted until the cap policy fires, up to
// 2.6 s AFTER the barge-in resume. dropQueued is set by clear()
// together with the playGen bump and reset only by a FRESH say's
// enqueue (enqueueSay) or the gen-matching branch of playbackStream,
// so dropQueued=true at this exact point is a complete detector of the
// retired-at-entry state: a stale inject must be a no-op.
func (p *pipeline) haruInjectStart() {
	p.playMu.Lock()
	leg := p.haru
	stale := p.dropQueued
	p.playMu.Unlock()
	if leg != nil && !stale {
		leg.openDuck()
	}
}

// haruInjectEnd closes the inject (T3/T5): haru_inject_done rides ONLY
// a natural drain (the C1 played-edge posture — an aborted stream is
// not a completed inject); the resume follows the final byte. An
// aborted stream's resume belongs to the barge-in lane (clear).
func (p *pipeline) haruInjectEnd(drained bool) {
	p.playMu.Lock()
	leg := p.haru
	p.playMu.Unlock()
	if leg == nil || !drained {
		return
	}
	leg.p.logger.Info("voicechild: haru_inject_done", "call_id", leg.p.ccid)
	// RG2-R1: the kind rides the C1 ring additively.
	if err := leg.p.child.emitHaruKind(leg.ctx, leg.p.ccid, haruKindInjectDone, ""); err != nil {
		leg.p.logger.Debug("voicechild: haru_inject_done frame send failed",
			"err", err, "call_id", leg.p.ccid)
	}
	leg.closeDuck("inject complete")
}

// haruTeardown releases the leg at pipeline teardown (close(), T7):
// session Close + lease release exactly once - no lease leak on any
// teardown path (call end, frame failure, child exit sweep). A PENDING
// async attach (bughunt 2026-11-30 H4) is consumed here: clearing the
// marker makes the attach goroutine drain itself on its next
// pending-marker check (the ctx cancel below unblocks a wedged
// Acquire/Connect immediately); a post-teardown attach that already
// holds a lease releases it exactly once on the same exit path.
func (p *pipeline) haruTeardown() {
	p.playMu.Lock()
	leg := p.haru
	// Clear the pending marker: the async attach goroutine drains
	// itself on its next pending-marker check (its ctx cancel below
	// unblocks a wedged Acquire/Connect immediately); a post-teardown
	// attach that already holds a lease releases it exactly once on
	// the same exit path.
	p.haruAttachPending = false
	p.playMu.Unlock()
	if leg != nil {
		leg.teardown()
	}
	p.cancel()
}

// openDuck engages the window (mute + zero-feed) if not already open.
// State under legMu; the session I/O runs outside it.
func (l *haruLeg) openDuck() {
	l.legMu.Lock()
	if l.ducked {
		l.legMu.Unlock()
		return
	}
	l.ducked = true
	l.duckFrames = 0
	l.reengaged = false
	l.legMu.Unlock()
	if err := l.sess.Duck(l.ctx); err != nil {
		l.p.logger.Warn("voicechild: haru duck failed", "err", err, "call_id", l.p.ccid)
	}
	l.p.logger.Info("voicechild: haru_duck_start", "call_id", l.p.ccid)
	// RG2-R1: the kind rides the C1 ring additively.
	if err := l.p.child.emitHaruKind(l.ctx, l.p.ccid, haruKindDuckStart, ""); err != nil {
		l.p.logger.Debug("voicechild: haru_duck_start frame send failed",
			"err", err, "call_id", l.p.ccid)
	}
}

// closeDuck releases the window: Resume (un-mute + real feed) +
// haru_resume + haru_duck_end. The chunks PARKED while ducked are
// DROPPED, not replayed (bughunt 2026-11-30 H20): Haru reacts to LIVE
// audio; stale caller audio captured during the duck window must never
// reach the session after resume. reason is telemetry-shape only
// (name-only discipline; never selector material).
func (l *haruLeg) closeDuck(reason string) {
	l.legMu.Lock()
	if !l.ducked {
		l.legMu.Unlock()
		return
	}
	l.ducked = false
	l.legMu.Unlock()
	l.drainMicQueue()
	if err := l.sess.Resume(l.ctx); err != nil {
		l.p.logger.Warn("voicechild: haru resume failed", "err", err, "call_id", l.p.ccid)
	}
	l.p.logger.Info("voicechild: haru_resume", "call_id", l.p.ccid, "reason", reason)
	// RG2-R1: the kind rides the C1 ring; haru_resume is the one kind
	// whose Reason carries payload (the lane that ended the window).
	if err := l.p.child.emitHaruKind(l.ctx, l.p.ccid, haruKindResume, reason); err != nil {
		l.p.logger.Debug("voicechild: haru_resume frame send failed",
			"err", err, "call_id", l.p.ccid)
	}
	l.p.logger.Info("voicechild: haru_duck_end", "call_id", l.p.ccid)
	// RG2-R1: the kind rides the C1 ring additively.
	if err := l.p.child.emitHaruKind(l.ctx, l.p.ccid, haruKindDuckEnd, ""); err != nil {
		l.p.logger.Debug("voicechild: haru_duck_end frame send failed",
			"err", err, "call_id", l.p.ccid)
	}
}

// drainMicQueue discards every parked chunk in the async fan-out queue
// (the closeDuck drop-don't-replay half; non-blocking, off legMu).
func (l *haruLeg) drainMicQueue() {
	for {
		select {
		case <-l.micQ:
			continue
		default:
		}
		return
	}
}

// capReengage is the duck-cap policy (T4, CH5): the window outlived the
// frozen cap, so Haru re-engages phatically and delivery continues
// unmuted. Fires exactly once per window (reengaged flag).
func (l *haruLeg) capReengage() {
	l.p.logger.Info("voicechild: haru_duck_cap_reengaged",
		"call_id", l.p.ccid, "duck_frames", l.cap)
	// RG2-R1: the kind rides the C1 ring additively (the duck-frame
	// count stays a log field, never a frame field).
	if err := l.p.child.emitHaruKind(l.ctx, l.p.ccid, haruKindDuckCapReengaged, ""); err != nil {
		l.p.logger.Debug("voicechild: haru_duck_cap_reengaged frame send failed",
			"err", err, "call_id", l.p.ccid)
	}
	l.closeDuck("duck cap re-engage")
}

// pacer is the feed loop (spike cadence): one 20 ms tick = one frame.
// Real queued chunks feed when the window is open; a ducked window
// DISCARDS one queued chunk per tick and pads zero-payload frames so
// the stream keeps pacing (spike OQ2). The ducked consume is the
// bounded-loss fix (bughunt 2026-11-30 C1-C9): the queue is 64 frames
// (1.28 s) with drop-oldest and the duck cap is 130 frames (2.6 s), so
// a pacer that stopped pulling while ducked let every inject longer
// than 1.28 s silently evict the OLDEST caller chunks — Haru never saw
// the first ~1.3 s of caller speech after resume. Consuming at pacer
// rate keeps the queue at depth ~1 (mic arrives at the same 20 ms
// cadence), drop-oldest never fires mid-duck, and the audible loss is
// exactly the duck window — stale chunks are DISCARDED here, never
// replayed (the H20 ruling stands: Haru reacts to LIVE audio). An
// empty queue pads zeros — the daemon's mic lane is a continuous 20 ms
// stream in production, so padding mirrors the real input shape. The
// duck-cap counter counts these same frames.
func (l *haruLeg) pacer() {
	ticker := time.NewTicker(haruFrameInterval)
	defer ticker.Stop()
	zeros := make([]byte, l.chunk)
	var feedWarnOnce sync.Once
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-ticker.C:
		}
		l.legMu.Lock()
		fire := false
		if l.ducked {
			l.duckFrames++
			if !l.reengaged && l.duckFrames >= l.cap {
				l.reengaged = true
				fire = true
			}
		}
		ducked := l.ducked
		var payload []byte
		select {
		case ch := <-l.micQ:
			if !ducked {
				payload = ch // live window: the chunk feeds real audio
			}
			// Ducked: discard (drain-and-discard at pacer rate; the
			// zero pad below feeds instead).
		default:
		}
		l.legMu.Unlock()
		if fire {
			l.capReengage()
		}
		if payload == nil {
			payload = zeros
		}
		if err := l.sess.Feed(l.ctx, payload); err != nil {
			// A transient wire hiccup must not kill the leg (the
			// session's EventClosed owns the terminal path). Warn once.
			feedWarnOnce.Do(func() {
				l.p.logger.Warn("voicechild: haru feed failed; leg continues degraded",
					"err", err, "call_id", l.p.ccid)
			})
		}
	}
}

// consumeEvents observes the session's semantic channel (CH3). The
// self-text stream is TELEMETRY ONLY (byte count at DEBUG — never
// dispatched, never logged as content, C4); EventClosed tears the leg
// down (lease released, the cascade call continues).
func (l *haruLeg) consumeEvents() {
	for {
		select {
		case <-l.ctx.Done():
			return
		case ev := <-l.events:
			switch ev.Kind {
			case haru.EventClosed:
				if ev.Err != nil {
					l.p.logger.Warn("voicechild: haru session ended; releasing the engine lease",
						"err", ev.Err, "call_id", l.p.ccid)
				} else {
					l.p.logger.Info("voicechild: haru session ended; releasing the engine lease",
						"call_id", l.p.ccid)
				}
				l.teardown()
				return
			case haru.EventSelfText:
				// Haru's SELF-TEXT is the duplex model's own speech —
				// relayed (trimmed, non-empty) as an ADDITIVE C1
				// haru_said frame so the daemon ring renders
				// "[haru] said:" and the operator SEES Haru talking.
				// The DEBUG byte-count telemetry stays. Haru's text
				// events describe the NEXT frame's audio (frozen spike
				// fact): this is attribution, not a dispatch lane — the
				// frame is never acted on beyond the ring append, and a
				// send failure (no conn, wedged write) is DEBUG-only.
				if trimmed := strings.TrimSpace(ev.Text); trimmed != "" {
					if err := l.p.child.emitHaruSaid(l.ctx, l.p.ccid, trimmed); err != nil {
						l.p.logger.Debug("voicechild: haru_said frame send failed",
							"err", err, "call_id", l.p.ccid)
					}
				}
				l.p.logger.Debug("voicechild: haru self-text observed (telemetry only; never dispatched)",
					"bytes", len(ev.Text), "call_id", l.p.ccid)
			default:
				// EventModelAudio / EventInterrupted: observed, not
				// acted on in this leaf (the inject bridge owns the
				// output lane).
				l.p.logger.Debug("voicechild: haru event observed",
					"kind", string(ev.Kind), "call_id", l.p.ccid)
			}
		}
	}
}

// teardown releases the session and the lease EXACTLY once (T7), off
// every lock. Safe to call from both the pipeline close path and the
// session's own EventClosed.
func (l *haruLeg) teardown() {
	l.cancel()
	l.releaseOnce.Do(func() {
		if err := l.sess.Close(); err != nil {
			l.p.logger.Debug("voicechild: haru session close", "err", err, "call_id", l.p.ccid)
		}
		l.release()
	})
	l.p.playMu.Lock()
	if l.p.haru == l {
		l.p.haru = nil
	}
	l.p.playMu.Unlock()
}
