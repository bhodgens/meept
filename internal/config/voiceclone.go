package config

// voiceclone.go — voice.voices clone-source registry + resolver (plan
// docs/plans/20261215-voice-clone-ensure, contract C1, leaf 01).
//
// Pure config layer: associates an agent's resolved tts_voice id with
// the reference wav + transcript the voice sidecar ensures the clone
// from at agent launch (leaves 02+ carry the resolved values over the
// keys frame). No behavior lives here beyond path resolution and the
// exists-check at call time.

import (
	"os"
	"path/filepath"
)

// VoiceCloneSource is one voice.voices entry: the reference audio and
// its transcript used to (re)create a cloned voice on the upstream TTS
// engine (plan 20261215-voice-clone-ensure C1).
//
// WAV (json wav) is the clone reference wav path. It accepts the three
// C1 forms: an absolute path stays verbatim; a "~"-prefixed path
// expands against the user home; anything else is RELATIVE and
// resolves under <home>/voices/, so "caimlas.wav" with home
// ~/.meept points at ~/.meept/voices/caimlas.wav (the shipped
// convention). Resolution happens in VoiceConfig.CloneSource, never at
// config load.
//
// RefText (json ref_text) is the transcript spoken in the reference
// wav. The qwen3 clone lane conditions the voice on wav+text; it
// rides the keys frame verbatim (C3's clone_ref). Empty is legal only
// where the engine accepts transcript-less clones.
type VoiceCloneSource struct {
	WAV     string `json:"wav" toml:"wav"`
	RefText string `json:"ref_text" toml:"ref_text"`
}

// CloneSource resolves voiceID against the voice.voices map to a
// usable clone source, reporting ok ONLY when the id has an entry AND
// its wav exists on disk after resolution (C1). The stat is at call
// time by design: config load performs NO filesystem I/O, so a deleted
// or never-copied wav degrades to "not a configured clone" at launch —
// the daemon caller WARNs and skips the ensure hook instead of failing
// the call (frozen best-effort failure posture).
//
// home is the caller-supplied MEEPT_HOME root (the daemon passes
// config.MeeptHome()); relative wavs join under <home>/voices/. The
// helper never reads environment variables itself.
//
// ok=false (zero VoiceCloneSource) for: a nil/absent map (preset
// voices, zero behavior change), an entry with an empty wav, or a
// resolved path that does not stat.
func (v VoiceConfig) CloneSource(voiceID, home string) (VoiceCloneSource, bool) {
	entry, ok := v.Voices[voiceID]
	if !ok || entry.WAV == "" {
		return VoiceCloneSource{}, false
	}
	resolved := resolveCloneWAV(entry.WAV, home)
	if _, err := os.Stat(resolved); err != nil {
		return VoiceCloneSource{}, false
	}
	entry.WAV = resolved
	return entry, true
}

// resolveCloneWAV applies the C1 path forms: absolute stays absolute,
// "~/..." expands via the package tilde helper (user home), and a
// relative path joins under <home>/voices/.
func resolveCloneWAV(wav, home string) string {
	if filepath.IsAbs(wav) {
		return wav
	}
	if wav == "~" || hasTildePrefix(wav) {
		return expandTilde(wav)
	}
	return filepath.Join(home, "voices", wav)
}
