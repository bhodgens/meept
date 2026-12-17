package voicechild

import (
	"context"
	"log/slog"
)

// clone.go — voice-clone-ensure leaf 02 (master.md C2/C3): the optional
// VoiceEnsurer capability and the ensureCloneVoice hook invoked at child
// open, after the TTS adapter is constructed and BEFORE the pipeline can
// synthesize (providers_wiring.go constructProviders installs p.tts only
// once this hook has run — the first Speak cannot precede it).
//
// Failure posture (FROZEN, master Architecture): ensure is BEST-EFFORT.
// Any failure logs a loud WARN and the caller blanks the config's Voice so
// the engine falls back to its server default; a call NEVER fails because
// a clone could not be made. Non-clone voices (empty wav) and lanes whose
// adapter does not implement VoiceEnsurer skip entirely — byte-identical
// legacy. This file contains NO lane logic: no HTTP, no vendor imports.
// The per-lane ensure clients arrive in leaves 03 (qwen3 local) and 04
// (omni hosted).
//
// Logging hygiene (TestNoKeyLogs family): never log wav CONTENT. Path,
// voice id, and vendor are fine.

// VoiceEnsurer is the OPTIONAL adapter capability for clone-capable TTS
// engines (C2). Adapters opt in by implementing it; the hook type-asserts.
// It is deliberately NOT part of TTSProvider — zero changes to STT and
// non-clone TTS adapters (R4: providers that can't have clones are
// untouched).
type VoiceEnsurer interface {
	// EnsureVoice registers id from wavPath/refText on this engine.
	// Returns ensured=true when the voice exists after the call
	// (created now or already present), false+err otherwise.
	EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error)
}

// voiceLister is the gate-pinned optional probe capability (C4 rule
// "probe MUST precede register"): adapters that can cheaply list the
// engine's known voice ids expose it, and the hook skips the registration
// call when the id is already listed. A lane without the lister (hosted
// omni: "the repo cannot cheaply probe") gets EnsureVoice called directly
// — the lane owns its own idempotency (leaf 04).
type voiceLister interface {
	ListVoices(ctx context.Context) ([]string, error)
}

// ensureCloneVoice runs the probe-then-register ensure for one call's
// clone association (C3). ens is the constructed TTS adapter (asserted,
// never required, to be a VoiceEnsurer); cfg is the call's TTS provider
// config — cfg.Voice is the clone id to ensure; wav/ref are the resolved
// voice.voices[C1] entries from the keys frame (""/"" for preset or
// unconfigured voices).
//
// Returns whether the Voice should STAY set in the provider config:
// true = ensured (or skipped — legacy path), false = ensure failed, the
// caller blanks cfg.Voice so the engine speaks with its server default.
func ensureCloneVoice(ctx context.Context, ens any, cfg ProviderConfig, wav, ref string, log *slog.Logger) bool {
	// Voice-not-configured fast path: no clone association => zero
	// adapter traffic, total silence, byte-identical legacy call.
	if wav == "" || cfg.Voice == "" {
		return true
	}
	e, ok := ens.(VoiceEnsurer)
	if !ok {
		// Non-clone lane (deepgram/openai/piper/rumble stubs): the
		// adapter cannot register voices at all — skip, voice kept.
		return true
	}
	// Probe first when the lane exposes the lister: an already-registered
	// id must NOT re-register (zero-POST posture). A probe ERROR is not
	// terminal: fall through and let EnsureVoice decide (best-effort).
	if l, ok := ens.(voiceLister); ok {
		voices, err := l.ListVoices(ctx)
		if err != nil {
			log.Warn("voicechild: clone voice probe failed; attempting ensure anyway",
				"voice", cfg.Voice, "vendor", cfg.Vendor, "err", err)
		} else {
			for _, v := range voices {
				if v == cfg.Voice {
					return true // engine already lists the id: no-op
				}
			}
		}
	}
	ensured, err := e.EnsureVoice(ctx, cfg.Voice, wav, ref)
	if err != nil || !ensured {
		// Loud WARN, never fatal (failure posture FROZEN). The WARN
		// names the clone voice id + vendor + wav PATH (never bytes).
		log.Warn("voicechild: clone voice ensure failed; falling back to engine default voice",
			"voice", cfg.Voice, "vendor", cfg.Vendor, "wav", wav, "err", err)
		return false
	}
	return true
}

// EnsureHook is the exported-for-test seam of the ensure call (pinned by
// the 00T gate, TestEnsureBeforeFirstSynth): the child boot path invokes
// THIS value, so boot-order suites can observe/assert the hook firing
// before the first synthesis.
var EnsureHook = ensureCloneVoice
