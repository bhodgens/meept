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
// Mapping table (C-O1 semantic event -> child behavior; leaf 03/02
// consumes the transcript rows for the C-O4 prompt seam — this leaf
// lands the pump skeleton and the mic IN path only):
//
//	EventReady                -> session usable (INFO, once per resume)
//	EventAudioChunk           -> (03/03 splice; DROPPED here, rate handoff documented)
//	EventTurnStart            -> INFO omni turn_start
//	EventInterimTranscript    -> (03/02 partial policy)
//	EventTurnFinal            -> (03/02 aggregation -> emitPrompt last:true)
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

// omniDispatch maps one semantic event per the header table. Scoped to
// 03/01: telemetry + skeleton; transcript routing (C-O4) is 03/02, the
// interrupt/said/splice lanes are 03/03.
func (p *pipeline) omniDispatch(ev omni.Event) {
	switch ev.Kind {
	case omni.EventReady:
		p.logger.Info("voicechild: omni session ready", "call_id", p.ccid)
	case omni.EventTurnStart:
		p.logger.Info("voicechild: omni turn_start", "call_id", p.ccid)
	case omni.EventError:
		p.logger.Warn("voicechild: omni session error", "err", ev.Err, "call_id", p.ccid)
	case omni.EventClosed:
		p.logger.Warn("voicechild: omni session closed", "err", ev.Err, "call_id", p.ccid)
	default:
		// 03/02 (transcript rows) and 03/03 (interrupt/said/audio splice)
		// consume the remaining kinds; the pump stays alive either way.
		p.logger.Debug("voicechild: omni event (not yet routed)",
			"kind", ev.Kind, "call_id", p.ccid)
	}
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
