package daemon

// Daemon-side prewarm dispatch (plan 20261130-voice-opening-prewarm, leaf
// 07; Contract CP7, frames per CP6).
//
// One place turns "this call is about to happen" into "these opening clips
// are in the store": PrewarmAsync resolves the render set (every configured
// opening line, or a compose when none is authored), drops the store hits,
// and ships the keys line + sharded clip_render frames over the existing C1
// text socket under the reserved "prewarm:<employee>" call id.
//
// Posture:
//   - Fire-and-forget. Nothing here returns an error to a dial path; every
//     failure is a WARN and the call continues on live synth.
//   - One lane per employee, latest request wins; the lane goroutine exits
//     with its ctx.
//   - The reserved call id never enters the call registry, takes no
//     employee slot, and touches no effects or audit rows — the frames ride
//     the existing socket only.
//   - NEVER Put the store: the daemon reads Has and sends frames; the child
//     owns the render and the sweep (CP1/CP6).

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/voice"
	"github.com/bhodgens/meept/internal/voice/clipstore"
	"github.com/bhodgens/meept/internal/voice/opening"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// PrewarmRequest is one dispatch request (CP7 field set, gate-pinned).
type PrewarmRequest struct {
	EmployeeID string
	CallID     string // "" for a pre-dial request (resolved to the reserved id)
	Lines      []string
	Class      string // CP1 class for the rendered clips
	// Leg is the voice leg the render is FOR (voice.LegPhone /
	// voice.LegLocal — the same string the say-time clipIdent stamps).
	// "" resolves legacy = LegPhone (bughunt 2026-11-30 MED-1: the old
	// shape hardcoded LegPhone here, so a local-leg employee's prewarm
	// rendered under the phone profile while the call's keys line /
	// clip_id carry the LOCAL identity — the clips permanently missed).
	// Every production fire point carries the real leg; only hand-built
	// test requests omit it.
	Leg string
}

// prewarmLane is one employee's render lane. A new request replaces a
// pending requests (same-class requests merge, the queue is capped); the
// owning goroutine drains `pending` until it
// is empty and then retires the lane.
type prewarmLane struct {
	emp string
	ctx context.Context // the ctx of the request that spawned this lane

	mu sync.Mutex
	// pending is a small FIFO of requests for this employee. Same-class
	// requests MERGE (union of lines) instead of replacing each other: the
	// old latest-wins slot dropped the tier-1 persistent greeting render
	// whenever the tier-2 personalized line was queued right behind it
	// (leaf 08b review, 2026-12-01). Capped so a pathological caller cannot
	// grow it without bound.
	pending []PrewarmRequest
}

// prewarmWaiter is the bounded readiness watch for one prewarm call id: it
// fires once every key we actually shipped has been answered (ok or not).
// Only registered when voice.opening.budget_ms > 0, so a zero budget never
// waits on it.
type prewarmWaiter struct {
	mu    sync.Mutex
	want  map[string]bool
	fired bool
	done  chan struct{}
}

// PrewarmAsync dispatches one prewarm pass for req. It never blocks on the
// render: identity resolution, the store diff, the frames and the optional
// budget wait all run on the employee's lane goroutine. A request without an
// employee is refused here (CP7 gate posture: no employee -> no work).
func (w *VoiceWiring) PrewarmAsync(ctx context.Context, req PrewarmRequest) {
	if w == nil || w.TextServer == nil || req.EmployeeID == "" {
		return
	}
	// MED-3: nil rides the wiring lifetime ctx, never Background — the
	// caller that has no ctx still gets one Stop cancels.
	if ctx == nil {
		ctx = w.prewarmLifetimeCtx()
	}
	vcfg := w.currentVoiceCfg()
	// A disabled opening lane with no caller-supplied lines has nothing to
	// render. An explicit Lines set (the inbound path's resolved pool) is
	// honored regardless, so leaf 08 decides its own pool.
	if !vcfg.Opening.Enabled && len(req.Lines) == 0 {
		return
	}
	if !strings.HasPrefix(req.CallID, voice.PrewarmCallIDPrefix) {
		// CP6: the child only enters the prewarm render lane for a call id
		// carrying the reserved prefix. req.CallID is a correlation hint;
		// the wire id is always the reserved one for THIS employee.
		req.CallID = voice.PrewarmCallIDPrefix + req.EmployeeID
	}
	// Copy the caller's slice: the request is processed after this returns.
	if len(req.Lines) > 0 {
		req.Lines = append([]string(nil), req.Lines...)
	}
	lane, start := w.prewarmLaneFor(&req, ctx)
	if start {
		go w.prewarmLaneLoop(lane)
	}
}

// prewarmLifetimeCtx returns the ctx inbound prewarm lanes bind when a
// caller hands PrewarmAsync none (bughunt 2026-11-30 MED-3): the wiring's
// stopCtx (canceled by Stop via stopCancel) so a daemon teardown cancels
// in-flight renders between frames. Falls back to Background only for
// hand-built wirings that never ran Start — their TextServer lifetime is
// the caller's own problem, unchanged from the pre-fix posture.
func (w *VoiceWiring) prewarmLifetimeCtx() context.Context {
	if w != nil && w.stopCtx != nil {
		return w.stopCtx
	}
	return context.Background()
}

// prewarmLaneFor queues req on the employee's lane, creating (and reporting
// that it must be started) when no live lane exists. A lane whose ctx has
// ended is replaced: its goroutine is retiring with a dead ctx and would
// drop the request.
func (w *VoiceWiring) prewarmLaneFor(req *PrewarmRequest, ctx context.Context) (*prewarmLane, bool) {
	w.prewarmMu.Lock()
	defer w.prewarmMu.Unlock()
	if w.prewarmLanes == nil {
		w.prewarmLanes = make(map[string]*prewarmLane)
	}
	lane := w.prewarmLanes[req.EmployeeID]
	if lane != nil {
		lane.mu.Lock()
		dead := lane.ctx == nil || lane.ctx.Err() != nil
		lane.mu.Unlock()
		if dead {
			delete(w.prewarmLanes, req.EmployeeID)
			lane = nil
		}
	}
	start := false
	if lane == nil {
		lane = &prewarmLane{emp: req.EmployeeID, ctx: ctx}
		w.prewarmLanes[req.EmployeeID] = lane
		start = true
	}
	queued := *req
	lane.mu.Lock()
	lane.pending = mergePrewarmRequest(lane.pending, queued)
	lane.mu.Unlock()
	return lane, start
}

// prewarmLaneLoop drains one lane until it is idle or its ctx ends.
func (w *VoiceWiring) prewarmLaneLoop(lane *prewarmLane) {
	ctx := lane.ctx
	for {
		if ctx.Err() != nil {
			w.prewarmRetire(lane)
			return
		}
		lane.mu.Lock()
		var req *PrewarmRequest
		if len(lane.pending) > 0 {
			next := lane.pending[0]
			req = &next
			lane.pending = lane.pending[1:]
		}
		lane.mu.Unlock()
		if req == nil {
			if w.prewarmRetire(lane) {
				return
			}
			continue // a request landed between the read and the retire
		}
		w.prewarmPass(ctx, *req)
	}
}

// prewarmRetire drops the lane from the map when nothing is pending. It
// reports true when the goroutine may exit; false means a request arrived
// and the loop must keep draining.
func (w *VoiceWiring) prewarmRetire(lane *prewarmLane) bool {
	w.prewarmMu.Lock()
	defer w.prewarmMu.Unlock()
	lane.mu.Lock()
	defer lane.mu.Unlock()
	if len(lane.pending) > 0 {
		return false
	}
	if w.prewarmLanes[lane.emp] == lane {
		delete(w.prewarmLanes, lane.emp)
	}
	return true
}

// prewarmPass performs ONE render pass for req: resolve the render set,
// drop store hits, ship the keys line + sharded clip_render frames, and
// (only with a positive budget) wait for the answers. ctx bounds the pass
// between frames; every failure degrades to a WARN.
func (w *VoiceWiring) prewarmPass(ctx context.Context, req PrewarmRequest) {
	started := time.Now()
	vcfg := w.currentVoiceCfg()
	// The ONE identity resolver (never re-derived): the same helper the
	// planner and the keys emit site use, so these ClipKeys match a say's
	// clip_id byte-for-byte. The leg comes from the REQUEST (MED-1), not a
	// hardcoded constant: ResolveProfile is leg-keyed, so a local-leg
	// employee's prewarm must resolve the LOCAL per-leg profile or every
	// clip keyed here misses the call's clip_id forever.
	id := ResolveTTSIdentity(vcfg, req.EmployeeID, req.Leg, w.ttsRefHash(vcfg))
	if !id.Complete() {
		w.prewarmLog().Warn("voice opening render skipped: incomplete TTS identity",
			"employee", req.EmployeeID)
		return
	}
	lines := w.prewarmRenderLines(ctx, vcfg, req)
	if len(lines) == 0 {
		return
	}
	class := req.Class
	if class == "" {
		class = vcfg.Opening.Class
	}

	hits := 0
	specs := make([]voiceframe.ClipSpec, 0, len(lines))
	want := make(map[string]bool, len(lines))
	for _, text := range lines {
		key := clipstore.ClipKey(text, id.Vendor, id.Model, id.Voice, id.RefHash)
		if want[key] {
			continue // two texts normalize to one clip: ship it once
		}
		want[key] = true
		if w.prewarmHas(key) {
			hits++
			continue
		}
		specs = append(specs, voiceframe.ClipSpec{Key: key, Text: text})
	}
	misses := len(specs)
	// P1-2 status producer: this pass's cache reality feeds the
	// voice.local.status counts (see prewarmNoteCounts).
	prewarmNoteCounts(hits, misses)

	// The identity keys line FIRST: the child builds its render provider
	// from it, so a clip_render that beats the keys line renders nothing
	// (CP6 degradation).
	if err := w.prewarmSendKeys(req.CallID, id, vcfg, class); err != nil {
		w.prewarmLog().Warn("voice opening render: keys line send failed",
			"employee", req.EmployeeID, "err", err)
		return
	}

	// Register the readiness watch BEFORE the frames so a fast clip_ready
	// cannot be missed. Only a positive budget ever waits on it.
	var waiter *prewarmWaiter
	if vcfg.Opening.BudgetMs > 0 && misses > 0 {
		waiter = w.prewarmWatch(req.CallID, want, specs)
		defer w.prewarmUnwatch(req.CallID)
	}

	send := textFrameSender{srv: w.TextServer}.Send
	for start := 0; start < len(specs); start += clipRenderFrameCap {
		if err := ctx.Err(); err != nil {
			return
		}
		end := min(start+clipRenderFrameCap, len(specs))
		if err := send(voiceframe.Frame{
			CallID: req.CallID,
			Event:  voiceframe.EventClipRender,
			Clips:  specs[start:end],
		}); err != nil {
			w.prewarmLog().Warn("voice opening render: clip_render send failed",
				"employee", req.EmployeeID, "err", err)
			return
		}
	}

	// Counts only - never clip text (CP9).
	w.prewarmLog().Info("voice opening render",
		"employee", req.EmployeeID, "hits", hits, "misses", misses,
		"ms", time.Since(started).Milliseconds())

	if waiter == nil {
		return // budget 0: fire and forget, never wait (CP7)
	}
	budget := time.Duration(vcfg.Opening.BudgetMs) * time.Millisecond
	select {
	case <-waiter.done:
	case <-time.After(budget):
		w.prewarmLog().Warn("voice opening render: budget expired before every clip was ready",
			"employee", req.EmployeeID, "misses", misses)
	case <-ctx.Done():
	}
}

// prewarmRenderLines resolves the render set: every line in every configured
// pool (branches values plus voice.opening.lines) and any caller-supplied
// lines, deduplicated because any class may match. When that set is empty
// and generation is on, it composes instead. EVERY line — hand-authored or
// composed — is normalized exactly once, right here, so the bytes ClipKey
// hashes and the bytes the frame carries are the same.
func (w *VoiceWiring) prewarmRenderLines(ctx context.Context, vcfg config.VoiceConfig, req PrewarmRequest) []string {
	raw := make([]string, 0, len(req.Lines)+len(vcfg.Opening.Lines))
	raw = append(raw, req.Lines...)
	raw = append(raw, vcfg.Opening.Lines...)
	if len(vcfg.Opening.Branches) > 0 {
		classes := make([]string, 0, len(vcfg.Opening.Branches))
		for class := range vcfg.Opening.Branches {
			classes = append(classes, class)
		}
		sort.Strings(classes) // deterministic render order across reloads
		for _, class := range classes {
			raw = append(raw, vcfg.Opening.Branches[class]...)
		}
	}
	if len(raw) == 0 && vcfg.Opening.Generate {
		raw = w.prewarmCompose(ctx, vcfg, req)
	}
	return prewarmNormalizeDedup(raw)
}

// prewarmNormalizeDedup is the single normalize step for the render set.
func prewarmNormalizeDedup(raw []string) []string {
	lines := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, s := range raw {
		line := opening.NormalizeLine(s)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		lines = append(lines, line)
	}
	return lines
}

// prewarmCompose invokes the CP5 composer with the configured persona/goal.
// It returns the RAW composed lines; the caller's normalize step is the one
// NormalizeLine pass. No composer wired = compose is off (DEBUG, never a
// failure of the dial).
func (w *VoiceWiring) prewarmCompose(ctx context.Context, vcfg config.VoiceConfig, req PrewarmRequest) []string {
	w.prewarmMu.Lock()
	composer := w.openingComposer
	w.prewarmMu.Unlock()
	if composer == nil {
		w.prewarmLog().Debug("voice opening compose skipped: no composer wired",
			"employee", req.EmployeeID)
		return nil
	}
	started := time.Now()
	out, err := composer.Compose(ctx, opening.Input{
		EmployeeID: req.EmployeeID,
		Persona:    vcfg.Opening.Persona, // NEVER logged
		Goal:       vcfg.Opening.Goal,
		Variants:   vcfg.Opening.Variants,
	})
	if err != nil {
		if ctx.Err() == nil {
			w.prewarmLog().Warn("voice opening compose failed",
				"employee", req.EmployeeID, "err", err)
		}
		return nil
	}
	// Counts only - never the composed text (CP9).
	w.prewarmLog().Info("voice opening compose",
		"employee", req.EmployeeID, "variants", len(out),
		"ms", time.Since(started).Milliseconds())
	return out
}

// SetOpeningComposer injects the CP5 composer behind voice.opening.generate.
// Nil disables compose (an empty render set then renders nothing).
func (w *VoiceWiring) SetOpeningComposer(c opening.Composer) {
	if w == nil {
		return
	}
	w.prewarmMu.Lock()
	w.openingComposer = c
	w.prewarmMu.Unlock()
}

// prewarmSendKeys emits the identity keys line for the prewarm call id: the
// resolved TTS identity plus the CP6 selectors. Stored hits are skipped
// daemon-side, but the child still builds its provider from this line, so
// it ships on every pass (its own idempotency handles re-requested keys).
func (w *VoiceWiring) prewarmSendKeys(callID string, id TTSIdentity, vcfg config.VoiceConfig, class string) error {
	kw := keysWire{
		CallID:     callID,
		Event:      keysEvent, // decoded raw child-side, never a voiceframe.Frame
		TTSVendor:  id.Vendor,
		TTSModel:   id.Model,
		TTSBaseURL: vcfg.TTSBaseURL,
		TTSVoice:   id.Voice,
		// Content-addressed reference hash, "" for a preset voice: the same
		// bytes the ClipKeys above were computed with.
		TTSRefHash: refHashHex(id.RefHash),
		// Provider shape knobs the render factory reads.
		Qwen3ChunkSize: vcfg.Qwen3ChunkSize,
		// CP6 selectors (omitempty: zero = the child's keyed/no-sweep default).
		ClipClass:         class,
		ClipSweepMaxKeyed: vcfg.ClipStore.MaxKeyed,
		ClipSweepTTLMin:   vcfg.ClipStore.EphemeralTTLMin,
	}
	if w.broker != nil {
		kw.TTSKey = w.voiceSecret("openai_api_key")
	}
	line, err := json.Marshal(kw)
	if err != nil {
		return err
	}
	return w.TextServer.SendRaw(append(line, '\n'))
}

// prewarmHas reports whether the store already holds key. The daemon never
// Puts; Has is its only read path. A hand-built wiring without a planner has
// no store and skips nothing.
func (w *VoiceWiring) prewarmHas(key string) bool {
	if w.clipPlanner == nil || w.clipPlanner.store == nil || key == "" {
		return false
	}
	return w.clipPlanner.store.Has(key)
}

// prewarmWatch registers the readiness watch for callID over the keys that
// were actually shipped (specs), not the ones skipped as store hits.
func (w *VoiceWiring) prewarmWatch(callID string, want map[string]bool, specs []voiceframe.ClipSpec) *prewarmWaiter {
	pending := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if want[spec.Key] {
			pending[spec.Key] = true
		}
	}
	if len(pending) == 0 {
		return nil
	}
	wt := &prewarmWaiter{want: pending, done: make(chan struct{})}
	w.prewarmMu.Lock()
	if w.prewarmWaits == nil {
		w.prewarmWaits = make(map[string]*prewarmWaiter)
	}
	w.prewarmWaits[callID] = wt
	w.prewarmMu.Unlock()
	return wt
}

// prewarmUnwatch drops the readiness watch for callID.
func (w *VoiceWiring) prewarmUnwatch(callID string) {
	w.prewarmMu.Lock()
	delete(w.prewarmWaits, callID)
	w.prewarmMu.Unlock()
}

// prewarmNoteReady feeds one child clip_ready answer into the matching watch
// (routeFrame's clip_ready branch calls this). Nil-safe and drop-only: an
// unknown call id or key is ignored, never queued.
func (w *VoiceWiring) prewarmNoteReady(callID, key string) {
	if w == nil || key == "" {
		return
	}
	w.prewarmMu.Lock()
	wt := w.prewarmWaits[callID]
	w.prewarmMu.Unlock()
	if wt == nil {
		return
	}
	wt.arrive(key)
}

// arrive records one answered key; ok:false still counts as answered (the
// render will not get warmer, waiting longer cannot help).
func (wt *prewarmWaiter) arrive(key string) {
	wt.mu.Lock()
	defer wt.mu.Unlock()
	if wt.fired || !wt.want[key] {
		return
	}
	delete(wt.want, key)
	if len(wt.want) == 0 {
		wt.fired = true
		close(wt.done)
	}
}

// prewarmLog returns the wiring logger (never nil).
func (w *VoiceWiring) prewarmLog() *slog.Logger {
	if w != nil && w.logger != nil {
		return w.logger
	}
	return slog.Default()
}

// prewarmPendingCap bounds one employee's queued request FIFO. Two tiers per
// call plus a dial burst fit comfortably; anything beyond this is a caller
// bug, and dropping the NEWEST keeps the older (usually tier-1) render alive.
const prewarmPendingCap = 8

// prewarm status counters (bughunt 2026-11-30 P1-2): the TUI/flutter opening
// status element rendered "cached 0/0" forever because Cached/Total had no
// producer. These atomics ARE the producer — the daemon-side prewarm pass
// bumps them and the voice.local.status seam reads them, so the surface
// reports cached N/total N after real dispatches. Total counts every clip a
// pass decided to need (hits + misses, after dedup); Cached counts the ones
// already in the store at pass time (hits).
var (
	prewarmStatusCached atomic.Int64
	prewarmStatusTotal  atomic.Int64
)

// prewarmNoteCounts feeds the status counters for one pass.
func prewarmNoteCounts(hits, misses int) {
	prewarmStatusCached.Add(int64(hits))
	prewarmStatusTotal.Add(int64(hits + misses))
}

// mergePrewarmRequest appends req to the lane's FIFO, merging it into an
// existing entry when that entry targets the same call id and class: the
// render set is a union of lines with duplicates removed. Merging (rather
// than replacing) is what keeps the tier-1 persistent greeting render alive
// when the tier-2 personalized line is queued immediately behind it.
func mergePrewarmRequest(pending []PrewarmRequest, req PrewarmRequest) []PrewarmRequest {
	for i := range pending {
		if pending[i].CallID != req.CallID || pending[i].Class != req.Class {
			continue
		}
		seen := make(map[string]struct{}, len(pending[i].Lines)+len(req.Lines))
		merged := make([]string, 0, len(pending[i].Lines)+len(req.Lines))
		for _, line := range append(append([]string(nil), pending[i].Lines...), req.Lines...) {
			if _, dup := seen[line]; dup {
				continue
			}
			seen[line] = struct{}{}
			merged = append(merged, line)
		}
		pending[i].Lines = merged
		return pending
	}
	if len(pending) >= prewarmPendingCap {
		return pending
	}
	return append(pending, req)
}
