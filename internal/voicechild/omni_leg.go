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
//	EventAudioChunk           -> (03/03 splice; DROPPED here, rate handoff documented)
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
//	EventAssistantTranscript  -> (03/03 C-O3 said frame)
//	EventInterrupted          -> (03/03 interrupt lane; adapter flushed)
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
	"fmt"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/voice/omni"
)

// omniSessionFactory is the constructor-injected seam (A2): cmd/meept-voice
// mounts the real providers adapters; nil (tests, gate binary) falls back
// to omni.Lookup(vendor) over the process registry. Returns ok=false when
// the vendor has no adapter — the caller degrades to cascade with a WARN.
type omniSessionFactory func(vendor string) (omni.Adapter, bool)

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
	cfg := omni.SessionConfig{
		Vendor:            vendor,
		Model:             model,
		BaseURL:           baseURL,
		APIKey:            key,
		VoiceID:           voice,
		SystemInstruction: k.OmniSystemInstruction,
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
	p.playMu.Lock()
	p.omniSess = sess
	p.playMu.Unlock()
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

// omniPump consumes the session's C-O1 event channel until the pipeline
// ctx cancels (teardown) or the channel closes (terminal session end).
// The session is closed by close() under the playMu take, never here.
// Events beyond 03/01's scope are named in the mapping table above and
// dropped with a DEBUG line — leaves 03/02 and 03/03 wire them.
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
	for {
		select {
		case <-p.ctx.Done():
			return
		case ev, ok := <-src.Events():
			if !ok {
				p.logger.Warn("voicechild: omni session event channel closed",
					"call_id", p.ccid)
				return
			}
			p.omniDispatch(ev)
		}
	}
}

// omniDispatch maps one semantic event per the header table. 03/02
// scope: the user-turn lanes (turn_start telemetry, partial mirror,
// final -> the EXISTING aggregation path); the interrupt/said/splice
// lanes remain 03/03.
func (p *pipeline) omniDispatch(ev omni.Event) {
	switch ev.Kind {
	case omni.EventReady:
		p.logger.Info("voicechild: omni session ready", "call_id", p.ccid)
	case omni.EventTurnStart:
		p.omniTurnStart()
	case omni.EventInterimTranscript:
		p.omniPartial(ev.Text)
	case omni.EventTurnFinal:
		p.omniFinal(ev.Text)
	case omni.EventError:
		p.logger.Warn("voicechild: omni session error", "err", ev.Err, "call_id", p.ccid)
	case omni.EventClosed:
		p.logger.Warn("voicechild: omni session closed", "err", ev.Err, "call_id", p.ccid)
	default:
		// 03/03 (interrupt/said/audio splice) consumes the remaining
		// kinds; the pump stays alive either way.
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
	if p.noteBargeIn() {
		if err := p.child.emitInterrupt(p.ctx, p.ccid); err != nil {
			p.logger.Error("voicechild: emit interrupt", "err", err, "call_id", p.ccid)
		}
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
	// last turn_start edge, off-lock.
	p.playMu.Lock()
	startedAt := p.omniTurnStartedAt
	seq := p.omniTurnSeq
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
	// On a pure hosted call the child never drives playback (03/03's
	// splice owns it later), so this is dormant today; it exists so the
	// aggregation entry stays literally the cascade one.
	if speaking && p.noteBargeIn() {
		if err := p.child.emitInterrupt(p.ctx, p.ccid); err != nil {
			p.logger.Error("voicechild: emit interrupt", "err", err, "call_id", p.ccid)
		}
	}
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
	echoDrop := p.echoWin.matches(trimmed)
	p.playMu.Unlock()
	if echoDrop {
		p.logger.Info("voicechild: echo final dropped",
			"call_id", p.ccid, "text", transcriptPreview(trimmed))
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
	if err := sess.SendAudio(chunk); err != nil {
		p.logger.Warn("voicechild: omni SendAudio failed", "err", err, "call_id", p.ccid)
	}
}

// omniTeardown closes the hosted session at pipeline teardown (close()
// calls it after cancel). Idempotent via the nil-take under playMu.
func (p *pipeline) omniTeardown() {
	p.playMu.Lock()
	sess := p.omniSess
	p.omniSess = nil
	p.playMu.Unlock()
	if sess == nil {
		return
	}
	if err := sess.Close(); err != nil {
		p.logger.Debug("voicechild: omni session close", "err", err, "call_id", p.ccid)
	}
}
