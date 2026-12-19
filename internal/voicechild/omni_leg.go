package voicechild

// Hosted omni leg (plan docs/plans/20261128-voice-omni-leg, leaf 03/01;
// master contracts C-O2/C-O4/C-O6). The ONE construction-site switch:
// a keys frame carrying a non-empty omni_vendor that resolves in the
// omni adapter registry selects the hosted leg; every other keys frame
// (old daemon, unset ref, registry miss) stays on the cascade leg
// byte-identically (O1).
//
// Construction placement per the A2 ruling: internal/voicechild may NOT
// import internal/voicechild/providers (providers -> voicechild is
// one-way), so the REAL gemini/qwen adapters are mounted at process
// start by cmd/meept-voice (which imports both) via SetOmniSessionFactory
// — the same factory-injection shape as the C3 provider factories and
// the clips leaf's Resampler. The gate tests exercise this seam through
// omni.Lookup directly (their test-binary adapter registers under the
// same registry name), so no voicechild-side providers import exists.
//
// Mapping table (C-O1 semantic event -> child behavior):
//
//	EventReady                -> session usable (INFO, once per resume)
//	EventAudioChunk           -> (03/03) hosted OUTPUT lane: resampled
//	                           (C-O6 seam, by NegotiatedOutputRate())
//	                           segment streams to the .out socket with
//	                           gen-stamped played-edge bookkeeping —
//	                           mirror of the cascade say-stream worker
//	                           (pipeline.go:2177 emit / :470 phantom
//	                           guard semantics; a barge-in-aborted
//	                           segment NEVER emits played)
//	EventTurnStart            -> INFO omni turn_start seq=<n> + latency stamp (03/02 T3)
//	EventInterimTranscript    -> (03/02) partial mirror: C5 barge-in on
//	                           arrival, then the preview prompt with
//	                           `last` OMITTED — byte-identical to the
//	                           cascade partial shape. Q-V5 pins that
//	                           hosted partials (interimInputTranscription)
//	                           exist, so they mirror today's partial
//	                           policy rather than being suppressed.
//	EventTurnFinal            -> (03/02, C-O4) THE EXISTING final entry:
//	                           omniDispatchFinal calls the SAME per-final
//	                           filter chain and the SAME
//	                           accumulateFinal/mergeAndTakeFinal/
//	                           dispatchAggregated path the cascade
//	                           consumeTranscripts uses — no parallel
//	                           emitter, no second emitPrompt-lookalike
//	                           (Q-V5: hosted VAD commits one turn per
//	                           silence gap and CAN fragment a long
//	                           utterance at natural pauses, so the
//	                           child's turn_confirm aggregation applies
//	                           UNCHANGED and COMPLEMENTARILY; a hosted
//	                           final is already VAD-confirmed, so NO
//	                           extra RMS confirmation is added — the
//	                           C-O4 already-final clause). GATE
//	                           APPLICABILITY: the short-final gate
//	                           (min_turn_words + its leaf-01 improvements)
//	                           applies to hosted finals AS TODAY — it is
//	                           config-driven at this same seam and its
//	                           drop reasons (TV fragments, breath
//	                           pieces) are vendor-independent; disabling
//	                           it for hosted finals would make the
//	                           omni leg answer fragments the cascade
//	                           leg correctly drops. Legacy
//	                           turn_confirm_ms=0: per-final dispatch of
//	                           the ORIGINAL text (byte-identical to the
//	                           cascade legacy pin).
//	EventAssistantTranscript  -> (03/03, C-O3/A8) the `said` frame:
//	                           every hosted assistant segment rides the
//	                           C1 text socket as
//	                           {"event":"said","text":...,"final":true}
//	                           (the daemon's RecordSpoken/echo-roster
//	                           consumer is 04-branch work); the segment
//	                           also feeds the pipeline echo window —
//	                           hosted speech is the agent's OWN voice
//	                           exactly like a synthesized say
//	EventInterrupted          -> (03/03 T1/T2) THE interrupt lane: ONE
//	                           interrupt frame per barge-in (R5) shared
//	                           with the local RMS fallback gate — the
//	                           latch lives in omniNoteBargeIn, the
//	                           same interrupted/dropQueued state the
//	                           cascade paths use; no phantom played
//	                           for the aborted segment (gen bump)
//	EventError / EventClosed  -> WARN + cascade fallback telemetry; the
//	                           call NEVER dies from a hosted-session
//	                           failure it can survive without
//
// Mic IN path (C-O6): pumpAudioIn hands every codec-derived chunk to
// Session.SendAudio verbatim (L16@16k s16le, 640 B/20 ms). SendAudio
// runs on the pump goroutine only after the session Connect returned;
// before that the pump drains the socket without forwarding (bounded by
// the vendor dial), never blocking the daemon's writes.
//
// Locks: p.playMu guards the omni fields like every provider field; no
// I/O under the lock (mutexio) — Connect/emit happen off-lock. No
// sleeps-as-sync anywhere: teardown rides the pipeline ctx cancel.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
	"github.com/bhodgens/meept/internal/voiceframe"
)

// omniSessionFactory is the constructor-injected seam (A2): cmd/meept-voice
// mounts the real providers adapters; nil (tests, gate binary) falls back
// to omni.Lookup(vendor) over the process registry. Returns ok=false when
// the vendor has no adapter — the caller degrades to cascade with a WARN.
type omniSessionFactory func(vendor string) (omni.Adapter, bool)

// omniStreamGap bounds one hosted output segment chain: a burst gap this
// long closes the stream (the §7 model turn ended; a later burst is a
// NEW chain). Generous against inter-chunk jitter (a slow resampler hop
// must not split a turn), tight against cross-turn gaps (a segment chain
// from the NEXT model turn must not inherit this turn's played stamp).
const omniStreamGap = 500 * time.Millisecond

// omniSelected reports whether the applied keys frame selects the hosted
// leg (C-O2: non-empty omni_vendor). Guarded by playMu like the rest of
// the provider state.
func (p *pipeline) omniSelected() bool {
	p.playMu.Lock()
	defer p.playMu.Unlock()
	return p.omniVendor != ""
}

// startOmniLeg constructs, connects, and pumps the hosted session for
// the keys frame k (k is the applied frame — the omni selectors were
// stored by applyKeys). A nil factory or a registry miss falls back to
// omni.Lookup, mirroring the gate binary's test-adapter registration.
// Every failure mode returns an error; the CALLER (handleKeys) logs the
// WARN and falls back to the cascade leg — the call never dies here.
func (p *pipeline) startOmniLeg(k KeysFrame, factory omniSessionFactory) error {
	vendor, model, baseURL, key, voice := k.OmniVendor, k.OmniModel, k.OmniBaseURL, k.OmniKey, k.OmniVoice
	adapter := p.omniAdapterFor(vendor, factory)
	if adapter == nil {
		return fmt.Errorf("omni: no adapter registered for vendor %q", vendor)
	}
	sess, err := adapter.NewSession()
	if err != nil {
		return fmt.Errorf("omni: new session for %s: %w", vendor, err)
	}
	// H13 caller half (C-O7): declare the employee's constitution-
	// filtered tool set to the hosted session BEFORE Connect — setup is
	// the only declaration point on gemini (§10 forbids mid-session
	// config updates) and the handshake shape on qwen. Empty list = no
	// call (the leg runs toolless, byte-identical to the pre-H13
	// shape). The narrow-interface assertion is the repo idiom
	// (rumbleFlusher / EventSource): an adapter without the capability
	// (a gate-test double) WARNs and the leg continues toolless —
	// degrade, never die.
	if len(k.OmniTools) > 0 {
		// The interface names the CHILD-side element type
		// (voicechild.OmniToolDecl) — internal/voicechild cannot import
		// providers (providers -> voicechild is one-way), and the
		// adapters' providers.ToolDecl is an ALIAS of this type, so the
		// method sets match structurally (the narrow-interface idiom).
		setter, ok := sess.(interface {
			SetToolDecls([]OmniToolDecl) error
		})
		if !ok {
			p.logger.Warn("voicechild: omni session lacks SetToolDecls; leg runs toolless",
				"call_id", p.ccid, "vendor", vendor)
		} else if err := setter.SetToolDecls(append([]OmniToolDecl(nil), k.OmniTools...)); err != nil {
			p.logger.Warn("voicechild: omni SetToolDecls failed; leg runs toolless",
				"err", err, "call_id", p.ccid, "vendor", vendor)
		}
	}
	cfg := omni.SessionConfig{
		Vendor:            vendor,
		Model:             model,
		BaseURL:           baseURL,
		APIKey:            key,
		VoiceID:           voice,
		SystemInstruction: k.OmniSystemInstruction,
	}
	// voice-clone-ensure leaf 04 (C4 hosted lane): when this call carries
	// a clone association (keys frame CloneWAV, leaf 02) AND the vendor
	// adapter exposes the hosted enrollment capability (narrow-interface
	// assertion — the repo idiom, rumbleFlusher/EventSource; gemini's
	// preset adapter does NOT implement it and the leg stays
	// byte-identical), ensure the clone BEFORE Connect. The lane owns its
	// idempotency (the hosted API has no list probe per Q-O1, so the
	// hook's voiceLister is absent and the ensurer goes cache-first:
	// <MEEPT_HOME>/voice/enrolled.json — providers/qwen_omni_clone.go).
	//
	// NO double-ensure with leaf 02: the TTS-lane hook at
	// providers_wiring.go runs against the LOCAL engine adapter with
	// ttsCfg; this one runs against a SEPARATE ensurer built from the
	// omni SessionConfig with its own cache namespace — one ensure per
	// lane per call, zero cross-lane POSTs.
	//
	// Failure posture (04 checklist): EnsureHook false => WARN only (the
	// hook logged it); the configured omni voice STAYS verbatim in cfg
	// (04's posture: fallback to the configured omni_voice when present)
	// and the call never dies. On success, re-bind VoiceID to the
	// enrolled vendor id (qwen-omni-vc-...): the §10 create-then-use
	// contract is that the enrollment's output.voice is what the realtime
	// session speaks with.
	if k.CloneWAV != "" && voice != "" {
		if ce, ok := adapter.(interface {
			NewCloneEnsurer(omni.SessionConfig) VoiceEnsurer
		}); ok {
			ens := ce.NewCloneEnsurer(cfg)
			omniCfg := ProviderConfig{Vendor: vendor, Model: model, BaseURL: baseURL, Voice: voice}
			if EnsureHook(p.ctx, ens, omniCfg, k.CloneWAV, k.CloneRefText, p.logger) {
				if rb, ok := ens.(interface {
					EnrolledVoiceID(id string) (string, bool)
				}); ok {
					if enrolled, found := rb.EnrolledVoiceID(voice); found && enrolled != "" {
						cfg.VoiceID = enrolled
					}
				}
			}
		}
	}
	// Connect off-lock (mutexio): the vendor dial + setup handshake is
	// I/O. A failure here is the caller's WARN-fallback, never a dead
	// call (the brief's degrade clause).
	if err := sess.Connect(p.ctx, cfg); err != nil {
		if cerr := sess.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni session close after failed connect",
				"err", cerr, "call_id", p.ccid)
		}
		return fmt.Errorf("omni: connect %s for call %s: %w", vendor, p.ccid, err)
	}
	// L5 (bughunt 2026-12-11): a teardown racing the vendor dial would
	// publish omniSess AFTER close()'s teardown take had already run,
	// orphaning the vendor session (nothing would ever Close it). Re-check
	// the pipeline ctx under the same playMu take that publishes, so
	// publish-vs-teardown is one atomic decision: a cancelled pipeline
	// closes the fresh session and fails the start (the caller's WARN
	// fallback then degrades the already-dead call — a no-op against the
	// cancelled ctx).
	p.playMu.Lock()
	if p.ctx.Err() != nil {
		p.playMu.Unlock()
		if cerr := sess.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni session close after cancelled connect",
				"err", cerr, "call_id", p.ccid)
		}
		return fmt.Errorf("omni: pipeline closed during connect for call %s", p.ccid)
	}
	p.omniSess = sess
	p.playMu.Unlock()
	p.omniMaybeArmRecorder(k)
	p.logger.Info("voicechild: omni leg selected",
		"call_id", p.ccid, "vendor", vendor, "model", model)
	go p.omniPump(sess)
	return nil
}

// omniStart is the switch-site entry (handleKeys): resolves the child's
// injected factory and starts the hosted leg for the applied keys frame.
func (p *pipeline) omniStart(k KeysFrame) error {
	return p.startOmniLeg(k, p.child.omniFactoryFor())
}

// omniAdapterFor resolves the vendor to an Adapter: the injected factory
// first (production mount), the process registry second (the gate
// binary's test adapter registers there; production binaries have the
// adapters mounted via the factory). Returns nil when neither resolves.
func (p *pipeline) omniAdapterFor(vendor string, factory omniSessionFactory) omni.Adapter {
	if factory != nil {
		if a, ok := factory(vendor); ok {
			return a
		}
	}
	a, ok := omni.Lookup(vendor)
	if !ok {
		return nil
	}
	return a
}

// degradeToCascade is THE ONE hosted-leg -> cascade-leg degrade (bughunt
// 2026-12-11 H1, shared with the M25 mid-call death). Clearing the
// applied omni selectors under playMu is the load-bearing half: without
// it the latch keeps omniSelected() true, pipeline.go's mic pump
// `continue`s past pcmCh forever (the call is permanently deaf — no STT
// consumer), and omniHandleInject WARN-drops every director inject (the
// call is permanently mute). After the clear the cascade lanes re-open
// exactly like the normal keys path: the mic pump feeds pcmCh,
// constructProviders installs the real STT/TTS, startTranscripts dials
// the transcript session (the once-guard makes a repeat call a no-op),
// and say frames + inject-driven local TTS speak again.
//
// cause names the trigger for the operator WARN ("start failed" at keys
// time, "session closed mid-call" for M25). An already-running omni
// session is closed best-effort; the open output stream is retired
// WITHOUT a played edge (cut hosted audio never fakes an end-of-turn —
// the :470 phantom guard; the daemon's drain watch rides its fallback
// margin). Teardown-safe: a pipeline whose ctx already cancelled needs
// no re-arm (close() is draining everything).
func (p *pipeline) degradeToCascade(c *Child, cause string) error {
	p.playMu.Lock()
	vendor := p.omniVendor
	sess := p.omniSess
	p.omniVendor = ""
	p.omniInjectMode = ""
	p.omniSess = nil
	// The host-side playback mirror dies with the leg (L7 parity: the
	// turn origin is meaningless once the hosted session is gone).
	p.omniTurnStartedAt = time.Time{}
	p.playMu.Unlock()
	// Off-lock: stream retirement + vendor close (mutexio).
	p.omniCloseStream(false)
	if sess != nil {
		if cerr := sess.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni session close during cascade degrade",
				"err", cerr, "call_id", p.ccid)
		}
	}
	p.omniCloseRecorder()
	p.logger.Warn("voicechild: omni leg degraded to cascade",
		"cause", cause, "vendor", vendor, "call_id", p.ccid)
	if p.ctx.Err() != nil {
		return nil // teardown racing the degrade: no provider lane to re-arm
	}
	if err := c.constructProviders(p); err != nil {
		return err
	}
	p.startTranscripts()
	return nil
}

// omniPump consumes the session's C-O1 event channel until the pipeline
// ctx cancels (teardown) or a terminal EventClosed arrives.
// The session is closed by close() under the playMu take, never here.
// Events beyond 03/01's scope are named in the mapping table above and
// dropped with a DEBUG line — leaves 03/02 and 03/03 wire them.
//
// Dual-boot event-ring race (S6 fix): the event channel is read from a
// LATCHED reference, re-fetched ONLY when it closes, and NEVER treated as
// terminal on close alone. Gemini keeps one stable channel that closes
// only at terminal EventClosed; qwen rotates a fresh turn-scoped channel
// at EVERY turn close (EventTurnFinal/assistant/tool/interrupt) and closes
// the old one. The prior pump re-fetched src.Events() on every iteration
// and returned on !ok, so on a qwen leg it either (a) stranded the
// buffered EventTurnFinal in the just-closed channel and switched to the
// fresh one, or (b) exited the leg entirely on a routine turn rotation —
// the dual-boot parity row intermittently lost its hosted turn. Terminal
// signaling is the C-O1 EventClosed semantic event (both adapters emit
// it), never a bare channel close; honoring that here makes both channel
// lifetimes correct without touching either adapter.
func (p *pipeline) omniPump(sess omni.Session) {
	src, _ := sess.(omni.EventSource)
	if src == nil {
		// Event delivery is part of the adapter contract for this leg
		// (the committed gemini/qwen adapters both implement it); an
		// adapter without Events() cannot host a call.
		p.logger.Error("voicechild: omni adapter delivers no event channel; pump idle",
			"call_id", p.ccid)
		return
	}
	events := src.Events()
	for {
		select {
		case <-p.ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				// A closed channel is a TURN boundary on adapters with
				// turn-scoped streams (qwen), not a session end. Re-latch
				// the adapter's CURRENT channel and keep going. A truly
				// terminal adapter closes only after emitting EventClosed,
				// which the terminal case above handles. If the adapter
				// hands back the SAME closed channel, there is nothing
				// left to read — exit instead of hot-looping.
				fresh := src.Events()
				if fresh == events {
					return
				}
				events = fresh
				continue
			}
			if ev.Kind == omni.EventClosed {
				p.omniDispatch(ev)
				// M25 (bughunt 2026-12-11): a mid-call hosted death must
				// NOT end the call silently. Exactly once per call:
				// emit the additive omni_leg_closed frame so the daemon
				// learns the leg died, then degrade through the SAME
				// shared path the keys-time failure uses (clear the
				// selectors + constructProviders + startTranscripts) so
				// the call continues audibly on the cascade leg. The
				// ctx-done guard skips the normal teardown path (the
				// call is ending anyway — no frame, no re-arm).
				p.playMu.Lock()
				already := p.omniLegClosed
				alive := p.ctx.Err() == nil
				if !already {
					p.omniLegClosed = true
				}
				p.playMu.Unlock()
				if !already && alive && p.child != nil {
					if ferr := p.child.emitOmniLegClosed(p.ctx, p.ccid); ferr != nil {
						p.logger.Warn("voicechild: emit omni_leg_closed frame",
							"err", ferr, "call_id", p.ccid)
					}
					if derr := p.degradeToCascade(p.child, "session closed mid-call"); derr != nil {
						p.logger.Error("voicechild: cascade re-arm after omni leg death failed",
							"err", derr, "call_id", p.ccid)
					}
				}
				return
			}
			p.omniDispatch(ev)
		}
	}
}

// omniDispatch maps one semantic event per the header table. 03/03 scope:
// the remaining lanes are wired — hosted output (splice-capable segment
// streams), the interrupt lane, the said echo feed, and the C-O5 hybrid
// verbatim splice.
func (p *pipeline) omniDispatch(ev omni.Event) {
	switch ev.Kind {
	case omni.EventReady:
		p.logger.Info("voicechild: omni session ready", "call_id", p.ccid)
	case omni.EventAudioChunk:
		p.omniAudioChunk(ev.Audio)
	case omni.EventTurnStart:
		p.omniTurnStart()
	case omni.EventInterimTranscript:
		p.omniPartial(ev.Text)
	case omni.EventTurnFinal:
		p.omniFinal(ev.Text)
	case omni.EventAssistantTranscript:
		p.omniSaid(ev.Text, ev.Final)
	case omni.EventToolCall:
		// C-O7 vendor-native route (leaf 06/02 e2e finding): the hosted
		// model requested a tool — relay to the daemon (the tool lane
		// executes; the result rides tool_response back). The frame's
		// Text carries "<name> <argsJSON>" per the 04/03 convention.
		if err := p.child.emitToolCall(p.ctx, p.ccid, ev.ID, ev.Name, ev.Args); err != nil {
			p.logger.Error("voicechild: emit tool_call frame", "err", err, "call_id", p.ccid)
		}
	case omni.EventInterrupted:
		p.omniInterrupted()
	case omni.EventError:
		p.logger.Warn("voicechild: omni session error", "err", ev.Err, "call_id", p.ccid)
	case omni.EventClosed:
		p.logger.Warn("voicechild: omni session closed", "err", ev.Err, "call_id", p.ccid)
	default:
		p.logger.Debug("voicechild: omni event (not yet routed)",
			"kind", ev.Kind, "call_id", p.ccid)
	}
}

// omniTurnStart stamps the user-turn start edge (03/02 T3 telemetry).
// The seq + latency lines carry call_id for correlation with the
// daemon's event ring (O2 heard/dispatch/final telemetry rides the
// prompt frame itself, so it needs nothing extra here).
func (p *pipeline) omniTurnStart() {
	p.playMu.Lock()
	p.omniTurnSeq++
	seq := p.omniTurnSeq
	p.omniTurnStartedAt = time.Now()
	p.playMu.Unlock()
	p.logger.Info("voicechild: omni turn_start", "seq", seq, "call_id", p.ccid)
}

// omniPartial mirrors the cascade partial policy (C-O4/Q-V5: hosted
// partials exist — interimInputTranscription): C5 barge-in interrupt
// fires on ARRIVAL exactly as consumeTranscripts does for a partial,
// then the preview prompt emits with `last` OMITTED. An empty-text
// partial emits nothing (the C5 silence rule). Partial frames never
// stamp evidence, never seed aggregation.
func (p *pipeline) omniPartial(text string) {
	if text == "" {
		return
	}
	// The user speaking into a hosted turn is the SAME barge-in signal
	// the cascade partial path carries (C5): route through the shared
	// omni latch so a hosted interrupt and this lane cannot double-fire.
	// F1/M4: speaking is now written from the stream install/close sites
	// on other goroutines, so the read rides a playMu snapshot.
	p.playMu.Lock()
	speaking := p.speaking
	p.playMu.Unlock()
	if speaking {
		p.omniNoteBargeIn("partial")
	}
	if err := p.child.emitPrompt(p.ctx, p.ccid, text, false, ""); err != nil {
		p.logger.Error("voicechild: emit omni partial", "err", err, "call_id", p.ccid)
	}
}

// omniFinal routes ONE hosted user final into THE EXISTING final
// handler — the same entry consumeTranscripts uses, byte-for-byte the
// same filter chain and aggregation (C-O4, Q-V5: hosted finals feed the
// SAME path; aggregation applies as today; each hosted final is already
// VAD-confirmed so NO extra RMS confirmation is layered on). A
// turn_final with no text (hosted turn_end, no transcript) is ignored
// with a WARN (never dispatches).
func (p *pipeline) omniFinal(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		p.logger.Warn("voicechild: omni turn_end without transcript; ignored",
			"call_id", p.ccid)
		return
	}
	// Turn-latency telemetry (03/02 T3): hosted-turn duration from the
	// last turn_start edge, off-lock. L7 (bughunt 2026-12-11): the turn
	// CLOSES here, so the same take clears the origin stamp — a stale
	// turn_start must never widen a later S4 interrupt-latency measure.
	p.playMu.Lock()
	startedAt := p.omniTurnStartedAt
	seq := p.omniTurnSeq
	p.omniTurnStartedAt = time.Time{}
	p.playMu.Unlock()
	if !startedAt.IsZero() {
		p.logger.Info("voicechild: omni turn_end",
			"seq", seq, "latency_ms", time.Since(startedAt).Milliseconds(),
			"call_id", p.ccid)
	}
	// Per-final filters, EXACTLY as consumeTranscripts runs them
	// (non-speech, echo provenance, short-final gate + improvements,
	// exact-duplicate dedupe, evidence stamp). A dropped final never
	// enters the pending buffer.
	if !p.omniRealSpeechGate(trimmed) {
		return
	}
	p.playMu.Lock()
	if trimmed == p.lastFinalText && !p.lastFinalAt.IsZero() &&
		time.Since(p.lastFinalAt) <= rmsSttEvidenceWindow {
		p.playMu.Unlock()
		return
	}
	p.lastFinalAt = time.Now()
	p.lastFinalText = trimmed
	speaking := p.speaking
	interruptedLatched := p.interrupted
	p.playMu.Unlock()
	// C5 speaking-final interrupt on ARRIVAL (only the turn DISPATCH
	// waits for the confirm window) — same shape as the cascade path.
	// Routed through the shared omni latch (T2: one interrupt per
	// barge-in across every source). F1/M4: read the SNAPSHOT the
	// locked take above captured (the bare p.speaking read outside the
	// lock raced the new stream-goroutine writes).
	if speaking {
		p.omniNoteBargeIn("final")
	}
	// The dispatched turn's hosted answer owes ONE end-of-turn played
	// edge (C1 played semantics on the hosted leg): arm it for the next
	// output stream that opens. A barge-in before that audio clears the
	// arm (no phantom played for an answer that never played).
	p.playMu.Lock()
	p.omniPlayedArmed = true
	p.playMu.Unlock()
	// Turn aggregation (voice-startguard C1), the SAME branch shape as
	// consumeTranscripts: window on -> accumulate/merge (one last:true
	// frame per window via dispatchAggregated); window 0 (legacy) ->
	// per-final dispatch of the ORIGINAL text via the existing emitter
	// (emitPrompt, tr.Text untrimmed — cascade legacy parity).
	if p.confirmWindow() > 0 {
		if speaking || interruptedLatched {
			agg, parts := p.mergeAndTakeFinal(trimmed)
			p.dispatchAggregated(p.ctx, agg, parts, "barge-in-final")
		} else if agg, parts, flushed := p.accumulateFinal(trimmed); flushed {
			p.dispatchAggregated(p.ctx, agg, parts, "aggregation-cap")
		}
		return
	}
	if err := p.child.emitPrompt(p.ctx, p.ccid, trimmed, true, trimmed); err != nil {
		p.logger.Error("voicechild: emit prompt", "err", err, "call_id", p.ccid)
	}
}

// omniRealSpeechGate runs the per-final drop filters shared with the
// cascade path: non-speech markers, echo provenance (the hosted mic
// hears the speaker too), and the short-final gate with its leaf-01
// improvements (min_turn_words + exempt phrases + reply window +
// energy + fragment decay — config-driven at this seam, applicable to
// hosted finals AS TODAY per the header table). Logs carry the same
// lines the cascade path emits so operator tuning telemetry is
// vendor-independent.
func (p *pipeline) omniRealSpeechGate(trimmed string) bool {
	if !isRealSpeech(trimmed) {
		p.logger.Info("voicechild: non-speech final dropped",
			"call_id", p.ccid, "text", transcriptPreview(trimmed))
		return false
	}
	p.playMu.Lock()
	// Timing evidence gate (same contract as the cascade path's
	// echoDropLocked): a fuzzy match is provenance only; the drop needs
	// the agent's own audio live at or within the tail before now.
	echoDrop := p.echoTimingEvidenceLocked(p.echoClock()) && p.echoWin.matches(trimmed)
	p.playMu.Unlock()
	if echoDrop {
		p.logger.Info("voicechild: echo final dropped",
			"call_id", p.ccid, "text", transcriptPreview(trimmed))
		// False-rejection visibility (same frame as the cascade path):
		// best-effort, never affects the call.
		if derr := p.child.emitEchoDropped(p.ctx, p.ccid, transcriptPreview(trimmed)); derr != nil {
			p.logger.Debug("voicechild: echo_dropped frame send failed",
				"err", derr, "call_id", p.ccid)
		}
		return false
	}
	if verdict, words, reason := p.evaluateShortFinal(trimmed); verdict != gatePass {
		if verdict == gateDrop {
			p.logger.Info("voicechild: short final dropped",
				"call_id", p.ccid, "words", words,
				"reason", reason,
				"preview", transcriptPreview(trimmed))
			return false
		}
		p.logger.Info("voicechild: short final exempted",
			"call_id", p.ccid, "words", words,
			"reason", reason,
			"preview", transcriptPreview(trimmed))
	}
	return true
}

// sendOmniAudio feeds one mic chunk to the hosted session (C-O6). Called
// from pumpAudioIn on the pump goroutine once the session is connected;
// a SendAudio error is a WARN (a transient vendor drop must not kill the
// socket drain — the session's own reconnect lane owns recovery).
func (p *pipeline) sendOmniAudio(chunk []byte) {
	p.playMu.Lock()
	sess := p.omniSess
	p.playMu.Unlock()
	if sess == nil {
		return
	}
	p.omniTeeMic(chunk)
	if err := sess.SendAudio(chunk); err != nil {
		p.logger.Warn("voicechild: omni SendAudio failed", "err", err, "call_id", p.ccid)
	}
}

// ---------------------------------------------------------------------------
// 03/04 T2 — hosted raw-audio retention tee (C-O10/A6). The keys frame's
// omni_record_audio (resolved daemon-side by voice.ResolveAudioRetention;
// hosted default false) gates the ONLY file writes on this leg:
//
//	false (default) -> ZERO files, ONE INFO line per call;
//	true            -> <audioDir>/<ccid>.raw (hosted output, the bytes
//	                   handed to the .out socket) + <ccid>-mic.raw (the
//	                   bytes handed to SendAudio), the SAME s16le mono
//	                   16 kHz raw shape as the local CLI recorder, so
//	                   scripts/voice-omni-analyze.py compatibility holds
//	                   when retention is ON (no new sink invented —
//	                   C-O6). A file error degrades that tee off with a
//	                   WARN (observability, never a call failure); the
//	                   transcript rows stay unconditional (C-O9 — this
//	                   gate NEVER touches a transcript row).
//
// Locks: the FILE handles live outside playMu — armed once at leg start
// (before the pump goroutine exists, happens-before every tap), closed
// at teardown after the ctx cancelled, and the taps run on their owning
// lane's goroutine (omniAudioChunk on the pump goroutine, sendOmniAudio
// on the mic pump goroutine), so no lock is held across I/O (mutexio).
// ---------------------------------------------------------------------------

// omniMaybeArmRecorder opens the retention files when the keys frame's
// omni_record_audio is true. The flag is read from the APPLIED frame
// (stored fields are not needed: the arm happens exactly once at leg
// start, before the pump launches). Runs on the caller's goroutine
// (handleKeys); the pump has not started, so no tap can race the open.
func (p *pipeline) omniMaybeArmRecorder(k KeysFrame) {
	if !k.OmniRecordAudio {
		// Hosted default OFF (C-O10): ZERO files, one INFO line.
		p.logger.Info("hosted audio retention off (voice.hosted.record_audio=false)",
			"call_id", p.ccid)
		return
	}
	p.playMu.Lock()
	dir := p.audioDir
	p.playMu.Unlock()
	if dir == "" {
		p.logger.Warn("voicechild: omni retention on but no audio dir; tee off",
			"call_id", p.ccid)
		return
	}
	if merr := os.MkdirAll(dir, 0o755); merr != nil {
		p.logger.Warn("voicechild: omni retention dir", "err", merr, "call_id", p.ccid)
		return
	}
	playPath := filepath.Join(dir, p.ccid+".raw")
	pf, perr := os.OpenFile(playPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if perr != nil {
		p.logger.Warn("voicechild: omni retention playback tee off", "err", perr, "path", playPath, "call_id", p.ccid)
	}
	micPath := filepath.Join(dir, p.ccid+"-mic.raw")
	mf, merr := os.OpenFile(micPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if merr != nil {
		p.logger.Warn("voicechild: omni retention mic tee off", "err", merr, "path", micPath, "call_id", p.ccid)
	}
	if pf == nil && mf == nil {
		return // both tees degraded off; the call continues
	}
	p.playMu.Lock()
	p.omniRecPlay = pf
	p.omniRecMic = mf
	p.playMu.Unlock()
	p.logger.Info("voicechild: hosted audio retention on",
		"playback", playPath, "mic", micPath, "call_id", p.ccid)
}

// omniTeePlay appends one hosted-output chunk to the playback tee. The
// handles are read under playMu and written OFF it; a write error
// permanently disables this tee (a full disk must not re-WARN per
// chunk, mirroring micTee's swallow posture).
func (p *pipeline) omniTeePlay(pcm []byte) {
	p.playMu.Lock()
	f := p.omniRecPlay
	p.playMu.Unlock()
	if f == nil {
		return
	}
	if _, err := f.Write(pcm); err != nil {
		p.logger.Warn("voicechild: omni retention playback tee disabled", "err", err, "call_id", p.ccid)
		p.playMu.Lock()
		p.omniRecPlay = nil
		p.playMu.Unlock()
		// Tee teardown: the write error above is the loud signal; a close
		// error here carries no recoverable state — DEBUG log, not discard.
		if cerr := f.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni retention tee close", "err", cerr, "call_id", p.ccid)
		}
	}
}

// omniTeeMic appends one mic chunk to the mic tee (same degrade posture).
func (p *pipeline) omniTeeMic(pcm []byte) {
	p.playMu.Lock()
	f := p.omniRecMic
	p.playMu.Unlock()
	if f == nil {
		return
	}
	if _, err := f.Write(pcm); err != nil {
		p.logger.Warn("voicechild: omni retention mic tee disabled", "err", err, "call_id", p.ccid)
		p.playMu.Lock()
		p.omniRecMic = nil
		p.playMu.Unlock()
		// Tee teardown: DEBUG log rather than a discarded error (the hook
		// bans `_ =`; see the playback tee twin above).
		if cerr := f.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni retention tee close", "err", cerr, "call_id", p.ccid)
		}
	}
}

// omniCloseRecorder closes any open retention files at leg teardown.
// Called from omniTeardown AFTER the ctx cancelled (the pump and mic
// pump goroutines have drained or are draining), so no tap can race
// the close.
func (p *pipeline) omniCloseRecorder() {
	p.playMu.Lock()
	play, mic := p.omniRecPlay, p.omniRecMic
	p.omniRecPlay, p.omniRecMic = nil, nil
	p.playMu.Unlock()
	if play != nil {
		if cerr := play.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni retention playback close", "err", cerr, "call_id", p.ccid)
		}
	}
	if mic != nil {
		if cerr := mic.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni retention mic close", "err", cerr, "call_id", p.ccid)
		}
	}
}

// omniTeardown closes the hosted session at pipeline teardown (close()
// calls it after cancel). Idempotent via the nil-take under playMu.
func (p *pipeline) omniTeardown() {
	p.playMu.Lock()
	sess := p.omniSess
	p.omniSess = nil
	p.playMu.Unlock()
	// The output stream's reader dies with its pipe close and the ctx
	// cancel (omniOutReader's select); no splice ctx is tracked — the
	// splice runs on the dispatch goroutine against p.ctx and exits on
	// teardown through its own drop gates.
	p.omniCloseStream(false)
	p.omniCloseRecorder()
	if sess == nil {
		return
	}
	if err := sess.Close(); err != nil {
		p.logger.Debug("voicechild: omni session close", "err", err, "call_id", p.ccid)
	}
}

// ---------------------------------------------------------------------------
// 03/03 — hosted output lane, interrupt lane, said echo feed, RMS fallback
// demotion, C-O5 hybrid verbatim splice.
//
// Played-edge contract (the :2177/:470 cascade semantics, mirrored): a
// hosted turn's audio is ONE logical stream delivered as per-segment
// EventAudioChunk bursts (§7 outputTranscription segments — C-O9). The
// stream's played edge stamps on the FIRST byte after a hosted user turn
// dispatched (omniFinal, `last:true` semantics: the turn's answer is
// complete) and lands with the FIRST byte of the NEXT segment chain that
// opens WITHOUT a pending turn (the turn actually finished speaking). A
// barge-in (EventInterrupted) ends the logical stream WITHOUT a played
// edge — the phantom guard: cut audio never fakes an end-of-turn, the
// daemon's drain watch rides the 12 s fallback margin instead (late,
// never early — the same posture the cascade's aborted-stream path takes).
// audioOut.Write happens-before the emitted frame on this goroutine, so
// the daemon can never see played before the PCM it stamps was handed off.
// ---------------------------------------------------------------------------

// omniOutStream is one hosted output segment chain: every
// EventAudioChunk burst for one model turn is appended to the active
// stream's pipe; a burst-gap timeout closes it. Constructed and closed
// on the omniPump goroutine only (omniAudioChunk / omniInterrupted /
// the gap watcher's single fire all coordinate through p.playMu-protected
// pipeline fields); the played-edge emit rides the same goroutine as the
// audioOut.Write it stamps (happens-before, no fence needed).
type omniOutStream struct {
	pw        *io.PipeWriter
	startedAt time.Time // when this output chain opened (interrupt-latency fallback origin)
	gen       uint64    // playGen snapshot at open; the watcher's OWNERSHIP token
	// Gap-watch reset handshake (bughunt 2026-11-30 H16): reset is the
	// latest touch stamp the watcher checks against its expired timer
	// (touch vs fire race); wake is the buffered per-stream re-arm
	// channel the watcher selects on (cap 1, never blocks the pump).
	// fires counts deadline EXPIRIES that reached the close decision
	// for THIS stream (0 during a flowing burst - the no-busy-loop pin).
	reset time.Time
	wake  chan struct{}
	fires int
}

// omniAudioChunk is the hosted OUTPUT lane (C-O6): one resampled burst
// appended to the active segment stream on the .out socket. The adapter's
// NegotiatedOutputRate() is the FACT the resampler runs by (never an
// assumption); the injected Resampler seam (clips.go:84, cmd/meept-voice
// mount) does the conversion — a missing seam or a failed conversion
// drops the burst with a WARN and keeps the call (degrade, never die).
func (p *pipeline) omniAudioChunk(pcm []byte) {
	if len(pcm) == 0 {
		return
	}
	// The vendor-rate -> call-rate hop runs in omniOutReader (the
	// stream's C-O6 seam, decided at open); this lane carries raw
	// adapter bursts into the segment pipe. The retention tee moved
	// beside the socket write so it keeps recording the EXACT bytes
	// handed to .out (post-resample), not the vendor stream.
	if _, err := p.omniActivePipe().Write(pcm); err != nil {
		// The read side died: pipeline teardown, or the writer side
		// errored and closed its end. The stream is over either way.
		p.omniCloseStream(false)
		return
	}
	// Gap-watcher reset (bughunt 2026-11-30 H16): every chunk arrival
	// re-arms omniStreamGap for the stream it belongs to, so a burst
	// cadence slower than the old fixed one-shot deadline keeps its
	// stream open; only TRUE silence closes it.
	p.omniTouch()
}

// omniActivePipe returns the open output stream's writer, opening a
// fresh one (with its gap timer) when none is live. Opening CONSUMES a
// played edge armed by omniFinal (a dispatched hosted turn expects its
// end-of-turn marker with the next audio that actually plays).
func (p *pipeline) omniActivePipe() *io.PipeWriter {
	p.playMu.Lock()
	if p.omniStream != nil {
		pw := p.omniStream.pw
		p.playMu.Unlock()
		return pw
	}
	if p.omniPlayedArmed {
		p.omniPlayedArmed = false
		p.omniPlayedStamp = true // the edge lands with THIS stream's drain
	}
	// L7 (bughunt 2026-12-11): an output chain opening means the user
	// turn that started it is OVER — clear the stale turn-origin stamp
	// so S4 interrupt latency never measures from an old ACTIVITY_START
	// edge (the chain's own open time becomes the honest origin).
	p.omniTurnStartedAt = time.Time{}
	gen := p.playGen
	p.playMu.Unlock()
	pr, pw := io.Pipe()
	p.playMu.Lock()
	// A barge-in (playGen bump) can race the pipe construction above:
	// install the stream only if the generation is still current, so a
	// gen the reader would immediately reject never opens a stream (or
	// a watcher).
	if p.playGen != gen {
		p.playMu.Unlock()
		if cerr := pw.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni stream writer close", "err", cerr, "call_id", p.ccid)
		}
		if cerr := pr.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni stream reader close", "err", cerr, "call_id", p.ccid)
		}
		return pw
	}
	// N1 (bughunt 2026-12-19): a vendor EventInterrupted latches
	// `interrupted` and retires the open stream, but the daemon's `clear`
	// frame (the authority that the turn is cancelled) has not landed
	// yet. In that window the vendor may still flush the INTERRUPTED
	// turn's tail; playing it is the ghost-tail bug. Hold (drop) it:
	// close the pipe and return the closed writer, so omniAudioChunk's
	// write errors and the chunk is discarded without opening a stream.
	// The daemon sends EventClear on every interrupt (talkloop.go
	// handleInterrupt), so this hold is bounded by the IPC latency. Once
	// the clear lands (`dropQueued`), the normal install below re-arms
	// the latch exactly like the cascade's gen-retired stream.
	if p.interrupted && !p.dropQueued {
		p.playMu.Unlock()
		if cerr := pw.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni held writer close", "err", cerr, "call_id", p.ccid)
		}
		if cerr := pr.Close(); cerr != nil {
			p.logger.Debug("voicechild: omni held reader close", "err", cerr, "call_id", p.ccid)
		}
		return pw
	}
	// M4 (bughunt 2026-12-11): hosted audio is now PLAYING — mirror the
	// cascade playbackStream's state at INSTALL time (never on the
	// rejected race path above, where no reader will ever run):
	// speaking=true + a fresh lastSelfAudioAt + the omniPlaying OWNER
	// token (the stream itself). This makes rmsBargeInCheck's omni
	// fallback branch and echoTimingEvidenceLocked (the echo drop / C5
	// gates) actually see the hosted leg's own playback. The pointer
	// claim scopes the clear sites: omniCloseStream and the reader's
	// natural drain touch speaking ONLY while this exact stream is the
	// owner, so a superseded stream can never mute a newer one.
	s := &omniOutStream{pw: pw, startedAt: time.Now(), gen: gen, wake: make(chan struct{}, 1)}
	// Barge-in wedge 2026-12-14 (call-out local-4454c41be57f4925): a
	// clear() sets dropQueued=true + interrupted=true, and on a CASCADE
	// call the next playbackStream run re-arms both (:2738). On a
	// hosted-omni NATIVE call no cascade stream ever runs — without this
	// reset the latch stays latched until call end and omniOutReader's
	// dropped check exits at its first read: every hosted audio burst
	// after the FIRST barge-in is dropped child-side even when the
	// vendor answers. Fresh hosted playback restarts the barge-in VAD
	// latch exactly like playbackStream (one interrupt per barge-in, T5
	// — the mirror image: this is the omni lane's copy of that re-arm),
	// and the RMS accumulators reset with it so a partial window from
	// the retired utterance never feeds the next one's compare.
	p.dropQueued = false
	p.interrupted = false
	p.rmsRun = 0
	p.rmsEnergyRun = 0
	p.omniStream = s
	p.omniPlaying = s
	p.speaking = true
	p.lastSelfAudioAt = time.Now()
	p.playMu.Unlock()
	go p.omniOutReader(pr, gen)
	go p.omniStreamGapWatch(gen)
	return pw
}

// omniTouch re-arms the active segment stream's gap deadline on EVERY
// chunk arrival (bughunt 2026-11-30 H16): the watcher fires only after
// omniStreamGap of TRUE silence, never on the fixed offset from open.
// Called on the omniPump goroutine from omniAudioChunk AFTER the burst
// was appended; a stream that was replaced or closed between the write
// and this check simply has nothing to re-arm. Reset via timer Reset
// under playMu (never a per-chunk channel spawn): at most one expiry
// pending per stream, no busy-loop.
func (p *pipeline) omniTouch() {
	p.playMu.Lock()
	s := p.omniStream
	if s != nil {
		s.reset = time.Now()
	}
	p.playMu.Unlock()
	if s != nil && s.wake != nil {
		s.wake <- struct{}{}
	}
}

// omniStreamGapWatch owns ONE segment stream by identity (the playGen
// snapshot taken at open - bughunt 2026-11-30 H16). It closes that
// stream only after omniStreamGap with NO chunk arrival: every
// omniTouch (one per EventAudioChunk on the pump goroutine) re-arms
// the deadline. When the deadline DOES expire, the watcher checks that
// p.omniStream is still THE stream it opened (same generation) before
// closing; a replaced stream (barge-in close + new open, or teardown)
// means this watcher is stale and it exits without touching the new
// one. A later burst after the close opens a NEW stream with its OWN
// watcher - the burst-gap-ends-the-chain contract is unchanged.
// No sleeps-as-sync: one timer, Reset-armed per chunk, single fire.
func (p *pipeline) omniStreamGapWatch(gen uint64) {
	t := time.NewTimer(omniStreamGap)
	defer t.Stop()
	for {
		p.playMu.Lock()
		var wake chan struct{}
		if p.omniStream != nil && p.omniStream.gen == gen {
			wake = p.omniStream.wake
		}
		p.playMu.Unlock()
		if wake == nil {
			return // replaced or closed: NOT our stream - never touch the new one
		}
		select {
		case <-p.ctx.Done():
			return
		case <-t.C:
			// Deadline expired. It counts only if no chunk re-armed it
			// since the last Reset (the wake channel serializes touch
			// vs fire under playMu below).
			p.playMu.Lock()
			if p.omniStream == nil || p.omniStream.gen != gen {
				p.playMu.Unlock()
				return // stale watcher: exit, never close a newer stream
			}
			// A touch may have raced the fire: if a reset landed after
			// our last Reset, re-arm instead of closing.
			if reset := p.omniStream.reset; !reset.IsZero() && reset.After(time.Now().Add(-omniStreamGap)) {
				p.omniStream.reset = time.Time{}
				p.playMu.Unlock()
				t.Reset(omniStreamGap)
				continue
			}
			p.omniStream.fires++
			p.playMu.Unlock()
			p.omniCloseStream(true)
			return
		case <-wake:
			// A chunk arrived: re-arm the deadline for the SAME stream.
			p.playMu.Lock()
			if p.omniStream == nil || p.omniStream.gen != gen {
				p.playMu.Unlock()
				return // ownership lost while waiting
			}
			p.playMu.Unlock()
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			t.Reset(omniStreamGap)
		}
	}
}

// omniOutReader drains one resampled stream to the .out socket with
// gen-stamped played-edge bookkeeping — the byte-level mirror of
// playbackStream (pipeline.go:2384): every drop gate is re-checked per
// chunk, a barge-in abort (gen moved) closes the stream with played
// SUPPRESSED (the :470 phantom guard), and a natural drain emits the
// armed end-of-turn edge strictly after the final byte's Write on this
// same goroutine. The M4 playback mirror releases in omniCloseStream —
// the ONLY site that ever closes the pipe writer, so the reader's EOF
// always trails that release.
func (p *pipeline) omniOutReader(pr *io.PipeReader, gen uint64) {
	defer pr.Close()         //nolint:errcheck // read-side close is fire-and-forget
	buf := make([]byte, 960) // 30 ms at 16k s16le — > any single resampler hop
	eof := false
	// C-O6 hosted-lane hop (bughunt 2026-12-11, call-out): the adapter
	// emits at NegotiatedOutputRate() (24 kHz for qwen + gemini), the
	// .out socket is negotiated at p.sampleRt (16 kHz). Writing raw
	// vendor bytes made every hosted answer play 1.5x slow and low —
	// the splice path already resampled (:1083); this lane missed it.
	// ONE converter for the stream's life: sub-sample carry is
	// preserved across bursts, and a stream torn down mid-segment loses
	// only the truncated residue (the reader discards it at EOF).
	var src io.Reader = pr
	p.playMu.Lock()
	sess := p.omniSess
	dstRate := p.sampleRt
	p.playMu.Unlock()
	if sess != nil {
		if outRate := sess.NegotiatedOutputRate(); outRate > 0 && outRate != dstRate {
			rs := p.resamplerForChild()
			if rs == nil {
				// No seam: degrade to passthrough (pitch-shifted audio
				// beats silence — same posture as a failed conversion).
				// Loud once per stream, never per chunk.
				p.logger.Warn("voicechild: omni hosted lane rate mismatch and no resampler wired; passthrough",
					"vendor_rate", outRate, "call_rate", dstRate, "call_id", p.ccid)
			} else if rc, rerr := rs(pr, outRate, dstRate); rerr != nil {
				p.logger.Warn("voicechild: omni hosted lane resample failed; passthrough",
					"err", rerr, "call_id", p.ccid)
			} else {
				defer rc.Close() //nolint:errcheck // wraps pr; both close paths idempotent
				src = rc
			}
		}
	}
	for !eof {
		p.playMu.Lock()
		dropped := p.dropQueued || p.playGen != gen
		p.playMu.Unlock()
		if dropped {
			return // barge-in: played SUPPRESSED (phantom guard)
		}
		n, err := src.Read(buf)
		if n > 0 {
			p.playMu.Lock()
			dropped = p.dropQueued || p.playGen != gen
			p.playMu.Unlock()
			if dropped {
				return // clear landed mid-chunk: drop, no played
			}
			// Retention tee (03/04 T2, C-O10): the EXACT bytes this
			// reader hands to the .out socket — post-hop since the
			// bughunt 2026-12-11 fix (the tee doc names 16 kHz raw).
			p.omniTeePlay(buf[:n])
			if _, werr := p.audioOut.Write(buf[:n]); werr != nil {
				p.logger.Warn("voicechild: omni audio out write", "err", werr, "call_id", p.ccid)
				return
			}
			// M4 (bughunt 2026-12-11): the reply-window exemption's
			// spoken-audio activity stamp — hosted output IS the
			// agent's own voice, so the short-final gate's reply window
			// must see it (markSayActivity is the cascade playbackStream
			// stamp, inert unless the gate is armed). The lastSelfAudioAt
			// refresh keeps echoTimingEvidenceLocked's tail covering a
			// long hosted answer (the same freshness the splice loop
			// keeps), and noteOutgoingChunk feeds the echo-reference
			// energy the RMS fallback branch compares against.
			p.playMu.Lock()
			p.lastSelfAudioAt = time.Now()
			p.playMu.Unlock()
			p.markSayActivity()
			p.noteOutgoingChunk(buf[:n])
		}
		if err != nil {
			eof = true // io.EOF (natural drain) or writer side closed
		}
		select {
		case <-p.ctx.Done():
			return
		default:
		}
	}
	// Natural drain: every byte of the segment chain is on the socket.
	// The edge only lands when this chain was the tail of a DISPATCHED
	// turn (the stamp omniActivePipe consumed) — burst-gap segments
	// without a dispatched turn emit nothing, exactly like the cascade's
	// non-final streams. A barge-in already cleared the stamp (:470).
	p.playMu.Lock()
	stamp := p.omniPlayedStamp && p.playGen == gen && !p.dropQueued
	p.omniPlayedStamp = false
	p.playMu.Unlock()
	if stamp && p.child != nil {
		if perr := p.child.emitPlayed(p.ctx, p.ccid); perr != nil {
			p.logger.Warn("voicechild: omni emit played frame", "err", perr, "call_id", p.ccid)
		}
	}
}

// omniCloseStream closes the open output stream (idempotent). natural
// =false is the barge-in path: the armed played stamp dies with the
// stream so cut audio never fakes an end-of-turn (the :470 guard). It
// returns the closed stream's origin time (zero when no stream was open)
// so the barge-in flush point can measure interrupt latency even when the
// vendor did not emit a preceding ACTIVITY_START/EventTurnStart (S4:
// mid-output interrupts arrive with no user-turn start edge).
func (p *pipeline) omniCloseStream(natural bool) time.Time {
	p.playMu.Lock()
	s := p.omniStream
	p.omniStream = nil
	if !natural {
		p.omniPlayedStamp = false
		p.omniPlayedArmed = false
	}
	// M4 (bughunt 2026-12-11): the stream that owned the hosted playback
	// mirror is done — release the claim, drop `speaking`, and land the
	// stop stamp (echoTimingEvidenceLocked's tail then measures from the
	// real end of hosted audio, mirroring playbackStream's deferred
	// reset). The pointer check means a close of a SUPERSEDED stream (a
	// newer chain already owns the mirror, or nothing does) never mutes
	// the newer claim. omniNoteBargeIn's own stop stamp + speaking=false
	// make this idempotent on the barge-in path (the same shape as
	// stampSelfAudioStopLocked's three stop sites). writingNow guards the
	// overlap case: a CASCADE playback stream running concurrently owns
	// the speaking truth while it writes (playbackStream's deferred
	// reset clears it by gen); muting from the hosted close would strand
	// a live say's barge-in gating off.
	if s != nil && p.omniPlaying == s {
		p.omniPlaying = nil
		if !p.writingNow {
			p.speaking = false
		}
		p.stampSelfAudioStopLocked()
	}
	p.playMu.Unlock()
	if s == nil {
		return time.Time{}
	}
	// Writer close: the reader sees EOF either way; the error carries
	// no recoverable state, so log it DEBUG rather than discard it.
	if cerr := s.pw.Close(); cerr != nil {
		p.logger.Debug("voicechild: omni stream writer close", "err", cerr, "call_id", p.ccid)
	}
	return s.startedAt
}

// omniInterrupted is the hosted interrupt lane (T1/T2): the adapter
// already flushed its pending output (C-O1), so this side (a) retires
// the open output stream with played SUPPRESSED, (b) latches ONE
// interrupt per barge-in shared with the RMS fallback gate, and (c)
// emits the existing interrupt frame exactly once. The O2 latency line
// rides the flush point.
//
// Latency origin (S4 fix): the primary origin is the last ACTIVITY_START
// (omniTurnStartedAt). A mid-OUTPUT barge-in, however, can arrive with
// NO preceding user-turn start edge — the vendor cancels its own ongoing
// generation (§6 `interrupted`) because it detected the caller speaking,
// without first emitting voiceActivity.ACTIVITY_START. In that case the
// flushed output chain's open time (its first modelTurn byte) is the
// honest origin of the generation being interrupted. Without this
// fallback the interrupt frame still fired (the ev clear lane landed)
// but the O2 telemetry line never appeared — the S4 RED.
func (p *pipeline) omniInterrupted() {
	streamOrigin := p.omniCloseStream(false)
	p.omniNoteBargeIn("hosted")
	// O2 interrupt-latency telemetry at the flush point (03/03 Notes),
	// from the most recent meaningful origin: the user-turn start edge
	// when present, else the interrupted output chain's open time.
	p.playMu.Lock()
	startedAt := p.omniTurnStartedAt
	p.playMu.Unlock()
	if startedAt.IsZero() {
		startedAt = streamOrigin
	}
	if !startedAt.IsZero() {
		p.logger.Info("voicechild: omni interrupt latency_ms=",
			"latency_ms", time.Since(startedAt).Milliseconds(), "call_id", p.ccid)
	}
}

// omniNoteBargeIn is the ONE latch for both interrupt sources (T2's
// demotion rule, R5): hosted EventInterrupted and the local RMS trip
// both land here; the first source in a barge-in window takes the frame,
// every later source observes the latch and emits nothing. Doc basis:
// addendum 4 (RMS is fallback/latency-guard on the omni leg) + the
// cascade noteBargeIn semantics (one interrupt per barge-in until the
// next playback restarts). speaking=false mirrors noteBargeIn: the
// barge-in stops playout, so the pipeline must not present as speaking.
func (p *pipeline) omniNoteBargeIn(source string) {
	p.playMu.Lock()
	if p.interrupted || p.dropQueued {
		p.logger.Debug("voicechild: omni barge-in already latched; second source suppressed",
			"source", source, "call_id", p.ccid)
		p.playMu.Unlock()
		return
	}
	p.interrupted = true
	// MED-1: mirror noteBargeIn — the trip stops the agent's own audio,
	// so the echo tail after this barge-in must carry a fresh stop stamp
	// (see stampSelfAudioStopLocked; the deferred playbackStream reset
	// skips itself on the gen mismatch clear() will bump).
	p.stampSelfAudioStopLocked()
	p.speaking = false
	p.playMu.Unlock()
	if err := p.child.emitInterrupt(p.ctx, p.ccid); err != nil {
		p.logger.Error("voicechild: emit interrupt", "err", err, "call_id", p.ccid)
	}
}

// omniSaid is the echo feed (T3, C-O3/A8): every hosted assistant
// transcript segment rides the C1 text socket as a `said` frame (the
// daemon's RecordSpoken consumer is 04-branch work; an old daemon drops
// the unknown event silently). final:true marks the finished segment;
// the omitempty codec emits no `final` key on a mid-segment update. The
// segment ALSO feeds the echo window: hosted speech is the agent's own
// voice exactly like a synthesized say (enqueueSay's bookkeeping
// precedent), so a later hosted-final echo mirror drops correctly.
func (p *pipeline) omniSaid(text string, final bool) {
	if text == "" {
		return
	}
	if err := p.child.emitSaid(p.ctx, p.ccid, text, final); err != nil {
		p.logger.Error("voicechild: emit said frame", "err", err, "call_id", p.ccid)
	}
	p.playMu.Lock()
	p.echoWin.add(text)
	p.playMu.Unlock()
}

// omniHandleInject is the C-O3 director-reply entry (T6): mode=paraphrase
// rides the adapter's InjectText (frozen §9 clientContent append);
// mode=verbatim is the C-O5 hybrid — Duck(true) at the adapter (NO
// hosted text turn is ever sent: no assistant-text spoof per A9) plus
// the local-TTS splice through this file's output lane. A nil session
// on a STILL-SELECTED leg is a WARN drop (the frame may race the leg
// start), never an error. bughunt 2026-12-11 additions: the frame's own
// Mode beats the keys-captured mode when non-empty and the A8 stale-
// inject TurnSeq guard applies per pipeline (L6); a paraphrase-capable
// vendor whose InjectText reports ErrUnsupported (qwen) DEGRADES to the
// supported verbatim splice instead of silently dropping the director
// reply (M2); on a degraded cascade leg (selectors cleared by
// degradeToCascade) the inject rides the local-TTS say lane so the
// call keeps speaking after a hosted death (H1/M25).
func (p *pipeline) omniHandleInject(frame voiceframe.Frame) {
	p.playMu.Lock()
	sess := p.omniSess
	vendor := p.omniVendor
	keysMode := p.omniInjectMode
	// L6 (A8 stale-inject guard): stamped injects apply in increasing
	// order only; an unstamped (TurnSeq 0) inject always applies and
	// never advances the watermark (scripted lanes omit the seq).
	stale := false
	if frame.TurnSeq > 0 {
		if frame.TurnSeq <= p.omniLastInjectSeq {
			stale = true
		} else {
			p.omniLastInjectSeq = frame.TurnSeq
		}
	}
	p.playMu.Unlock()
	if stale {
		p.logger.Debug("voicechild: stale omni inject dropped",
			"turn_seq", frame.TurnSeq, "call_id", p.ccid)
		return
	}
	// L6: frame.Mode (the daemon's per-reply choice) wins over the
	// keys-captured mode; empty on both = the paraphrase default.
	mode := frame.Mode
	if mode == "" {
		mode = keysMode
	}
	if mode == "" {
		mode = string(omni.InjectParaphrase)
	}
	if sess == nil {
		if vendor != "" {
			// Hosted leg still selected, session not live (the start
			// is in flight or a teardown race): today's WARN drop.
			p.logger.Warn("voicechild: inject for call without a live omni session",
				"call_id", frame.CallID)
			return
		}
		// H1/M25: the leg degraded to cascade — the director reply
		// still owes the caller audio. Ride the existing say lane
		// (local TTS, last:true so the played edge lands exactly like
		// a synthesized reply); the daemon keeps directing with inject
		// frames until its leg_closed consumer (daemon half of M25)
		// or the call ends.
		if frame.Text == "" {
			return
		}
		p.logger.Info("voicechild: inject on the degraded cascade leg; routed to local TTS say",
			"call_id", p.ccid)
		last := true
		if err := p.enqueueSay(voiceframe.Frame{
			CallID: frame.CallID,
			Event:  voiceframe.EventSay,
			Text:   frame.Text,
			Last:   &last,
		}); err != nil {
			p.logger.Error("voicechild: cascade inject say enqueue", "err", err, "call_id", p.ccid)
		}
		return
	}
	switch omni.InjectMode(mode) {
	case omni.InjectParaphrase:
		if err := sess.InjectText(frame.Text, omni.InjectParaphrase); err != nil {
			if errors.Is(err, omni.ErrUnsupported) {
				// M2 (qwen silent-call trap): the vendor cannot voice
				// a paraphrase turn — degrade to the SUPPORTED
				// verbatim splice (duck + local TTS) instead of
				// WARN-dropping the director reply into silence.
				p.logger.Info("voicechild: omni paraphrase inject unsupported; degraded to verbatim splice",
					"err", err, "call_id", p.ccid)
				p.omniVerbatimSplice(sess, frame.Text)
				return
			}
			p.logger.Warn("voicechild: omni paraphrase inject failed", "err", err, "call_id", p.ccid)
		}
	case omni.InjectVerbatim:
		p.omniVerbatimSplice(sess, frame.Text)
	default:
		// M2 (unknown mode): splice the text verbatim — a director
		// reply must never be silently dropped.
		p.logger.Warn("voicechild: omni inject unknown mode; degraded to verbatim splice",
			"mode", mode, "call_id", p.ccid)
		p.omniVerbatimSplice(sess, frame.Text)
	}
}

// omniHandleToolResponse is the C-O7 vendor-native round-trip's child
// half (03/03 + 04/03 handoff iv): the daemon's tool_response frame
// carries the tool lane's result; the adapter's RespondToolResult
// capability (the narrow-interface idiom) answers the hosted ToolCall
// by id (§9). No capability or nil session = WARN drop (the inject/
// leg-fallback race posture) — never a call failure.
func (p *pipeline) omniHandleToolResponse(frame voiceframe.Frame) {
	p.playMu.Lock()
	sess := p.omniSess
	vendor := p.omniVendor
	p.playMu.Unlock()
	if sess == nil {
		p.logger.Warn("voicechild: tool_response for call without a live omni session",
			"call_id", frame.CallID)
		return
	}
	responder, ok := sess.(interface {
		RespondToolResult(result string) error
	})
	if !ok {
		p.logger.Warn("voicechild: omni adapter does not expose the tool-response capability",
			"call_id", frame.CallID, "vendor", vendor)
		return
	}
	if err := responder.RespondToolResult(frame.Text); err != nil {
		p.logger.Warn("voicechild: omni tool response send failed", "err", err, "call_id", p.ccid)
	} else {
		p.logger.Info("voicechild: omni tool response sent", "call_id", p.ccid)
	}
}

// omniVerbatimSplice is the C-O5 hybrid verbatim path (A9): duck the
// hosted output, render the text through the injected local-TTS factory,
// resample by the adapter's FACT rate to the socket, and write the
// splice — then unduck AFTER the final byte is on the socket (one voice
// at a time: no double-voice) and consume the played edge honestly (the
// splice IS the turn's speech; a barge-in mid-splice emits none).
// Degradations: no TTS factory or a render failure -> duck-only WARN
// (A9's duck-is-the-mechanism floor) + best-effort unduck.
func (p *pipeline) omniVerbatimSplice(sess omni.Session, text string) {
	if err := sess.Duck(true); err != nil {
		// ErrUnsupported (vendor without a duck): degrade to
		// Interrupt()+splice per the C-O5 contract line — the hosted
		// audio is cut instead of muted.
		if !errors.Is(err, omni.ErrUnsupported) {
			p.logger.Warn("voicechild: omni duck failed", "err", err, "call_id", p.ccid)
		}
		if ierr := sess.Interrupt(); ierr != nil {
			p.logger.Warn("voicechild: omni interrupt fallback after duck failure",
				"err", ierr, "call_id", p.ccid)
		}
	}
	unduck := func() {
		if uerr := sess.Duck(false); uerr != nil && !errors.Is(uerr, omni.ErrUnsupported) {
			p.logger.Warn("voicechild: omni unduck", "err", uerr, "call_id", p.ccid)
		}
	}
	pcm, ok := p.omniRenderVerbatim(text)
	if !ok {
		unduck()
		return
	}
	defer pcm.Close() //nolint:errcheck // splice teardown; the read path owns errors
	// M3 (bughunt 2026-12-11): the splice IS the agent's own voice —
	// mirror enqueueSay's echo bookkeeping so the mic re-hearing it is
	// provenance-classified as echo instead of dispatching as a caller
	// turn (the self-answer loop). The text goes into the echo window at
	// splice START (the words are committed the moment the audio enters
	// the pipeline), speaking=true + a fresh lastSelfAudioAt make
	// echoTimingEvidenceLocked's tail + rmsBargeInCheck's omni branch
	// cover the splice exactly like a cascade playback, and per-chunk
	// marks keep the stamps fresh while the splice writes.
	p.playMu.Lock()
	p.echoWin.add(text)
	p.speaking = true
	p.lastSelfAudioAt = time.Now()
	gen := p.playGen
	dstRate := p.sampleRt
	p.playMu.Unlock()
	// M3 (bughunt 2026-12-11): the splice's own audio has stopped by the
	// time this returns (natural EOF, a barge-in break, a write failure,
	// a resample degrade, or teardown) — land the stop stamp + drop the
	// speaking mirror exactly like playbackStream's deferred reset, so
	// the echo tail after the splice carries fresh playback-timing
	// evidence (stampSelfAudioStopLocked's contract). Registered BEFORE
	// the resample early-returns so no path that raised the mirror can
	// strand it; idempotent against omniNoteBargeIn's own stop stamp.
	defer func() {
		p.playMu.Lock()
		p.stampSelfAudioStopLocked()
		p.speaking = false
		p.playMu.Unlock()
	}()
	reader := io.Reader(pcm)
	if outRate := sess.NegotiatedOutputRate(); outRate > 0 && outRate != dstRate {
		rs := p.resamplerForChild()
		if rs == nil {
			p.logger.Warn("voicechild: omni splice rate mismatch and no resampler wired; splice dropped",
				"vendor_rate", outRate, "call_rate", dstRate, "call_id", p.ccid)
			unduck()
			return
		}
		rc, rerr := rs(pcm, outRate, dstRate)
		if rerr != nil {
			p.logger.Warn("voicechild: omni splice resample failed", "err", rerr, "call_id", p.ccid)
			unduck()
			return
		}
		defer rc.Close() //nolint:errcheck // resampled reader wraps pcm; both close
		reader = rc
	}
	// The splice writes the plain .out socket directly: NOT the
	// omniAudioChunk pipe (that would append hosted bursts into the same
	// logical stream and double-arm the played stamp). A concurrent
	// hosted reader may exist on the SAME socket — acceptable: Duck(true)
	// stopped new hosted audio upstream, so in practice only the splice
	// writes while it runs.
	wrote := false
	buf := make([]byte, 960)
	for {
		p.playMu.Lock()
		dropped := p.dropQueued || p.playGen != gen
		p.playMu.Unlock()
		if dropped {
			break // barge-in mid-splice: stop; the interrupt lane owns the floor
		}
		n, err := reader.Read(buf)
		if n > 0 {
			if _, werr := p.audioOut.Write(buf[:n]); werr != nil {
				p.logger.Warn("voicechild: omni splice write", "err", werr, "call_id", p.ccid)
				break
			}
			// M3 (bughunt 2026-12-11): per-chunk playback mirrors — the
			// hosted splice's bytes ARE the agent's own audio, so refresh
			// the self-audio activity stamp and the reply-window stamp the
			// same way playbackStream does for cascade says.
			p.playMu.Lock()
			p.lastSelfAudioAt = time.Now()
			p.playMu.Unlock()
			p.markSayActivity()
			p.noteOutgoingChunk(buf[:n])
			wrote = true
		}
		if err != nil {
			break // EOF or source error: the splice is done either way
		}
		select {
		case <-p.ctx.Done():
			return // call teardown: no unduck on a dead session, no played
		default:
		}
	}
	// Unduck AFTER the final byte is on the socket (happens-before on
	// this goroutine): the hosted model's next audio cannot overlap the
	// splice's tail.
	unduck()
	// Played edge, honest (T4 PASS state): the splice IS the turn's
	// speech, so a completed (not barged-out) splice emits exactly one
	// played frame; a barge-in mid-splice emits none.
	if wrote && p.child != nil {
		if perr := p.child.emitPlayed(p.ctx, p.ccid); perr != nil {
			p.logger.Warn("voicechild: omni splice emit played", "err", perr, "call_id", p.ccid)
		}
	}
}

// omniRenderVerbatim renders the director text through the injected TTS
// factory at the qwen3 pcm-stream provider (A9's chosen mechanism). The
// factory seam exists only in production binaries (cmd/meept-voice);
// children without one (gate binary, unit shapes) degrade to duck-only.
func (p *pipeline) omniRenderVerbatim(text string) (io.ReadCloser, bool) {
	if p.child == nil {
		return nil, false
	}
	factory := p.child.ttsFactoryFor()
	if factory == nil {
		p.logger.Warn("voicechild: omni verbatim splice unavailable; no tts factory wired (duck-only)",
			"call_id", p.ccid)
		return nil, false
	}
	p.playMu.Lock()
	cfg := p.ttsCfg
	key := p.ttsKey
	p.playMu.Unlock()
	if cfg.Vendor == "" {
		cfg.Vendor = "qwen3" // A9: the hybrid splice's vendor pin
	}
	tts, err := factory(cfg, key)
	if err != nil {
		p.logger.Warn("voicechild: omni splice tts construct failed", "err", err, "call_id", p.ccid)
		return nil, false
	}
	pcm, err := tts.Speak(p.ctx, text)
	if err != nil {
		p.logger.Warn("voicechild: omni splice tts speak failed", "err", err, "call_id", p.ccid)
		return nil, false
	}
	return pcm, true
}
