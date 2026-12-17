package voicechild

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/voiceframe"
)

// KeysFrame carries provider keys AND vendor/model/base_url/voice
// selectors for one call, daemon->child (C1 keys shape):
//
//	{"call_id":"<ccid>","event":"keys","stt_key":"...","tts_key":"...",
//	 "stt_vendor":"...","stt_model":"...","stt_base_url":"...",
//	 "tts_vendor":"...","tts_model":"...","tts_base_url":"...","tts_voice":"..."}
//
// Key material lives ONLY in memory: never logged (String redacts), never
// written to disk, never passed through argv/env.
//
// Redaction scope note: the vendor/model/voice fields are NOT redacted in
// String/LogValue because none of them can carry a secret - vendor is an
// adapter name, model a public model id, voice a voice name. The
// base_url fields ARE scrubbed (audit fix 7): an OpenAI-compatible base
// URL is user-supplied config and its userinfo component (the authority
// between "://" and the first "/") can embed credential material; the
// credential half must never reach a log
// line. The stored ProviderConfig.BaseURL keeps the FULL URL — the
// adapter needs it to dial — only the display path scrubs.
type KeysFrame struct {
	CallID     string
	STTKey     string
	TTSKey     string
	STTVendor  string
	STTModel   string
	STTBaseURL string
	TTSVendor  string
	TTSModel   string
	TTSBaseURL string
	TTSVoice   string
	// ---- hosted omni leg selectors (voice-omni-leg C-O2, ADDITIVE +
	// OMITEMPTY) ----
	// All eight mirror internal/daemon/voice_keys.go keysWire Omni* tags
	// BYTE-EXACT (A8): a keys line without them (old daemon) decodes to
	// zero values = the cascade leg, byte-identical legacy (O1). OmniKey
	// rides the SAME key-material pattern as stt_key/tts_key (A2): it is
	// secret material — String/LogValue redact, never logged. OmniVendor
	// is the omni adapter registry key ("gemini" | "qwen"); the child's
	// leg-strategy switch (omni_leg.go) selects the hosted session from
	// it at the keys frame.
	OmniKey               string `json:"omni_key,omitempty"`
	OmniVendor            string `json:"omni_vendor,omitempty"`
	OmniModel             string `json:"omni_model,omitempty"`
	OmniBaseURL           string `json:"omni_base_url,omitempty"`
	OmniVoice             string `json:"omni_voice,omitempty"`
	OmniInjectMode        string `json:"omni_inject_mode,omitempty"`
	OmniSystemInstruction string `json:"omni_system_instruction,omitempty"`
	OmniRecordAudio       bool   `json:"omni_record_audio,omitempty"`
	// TurnConfirmMs is the voice-startguard C1 aggregation window in
	// milliseconds (see pipeline.turnConfirm): the daemon sends config
	// voice.turn_confirm_ms; an ABSENT selector on an old daemon's line
	// decodes as defaultTurnConfirmMs (900) at handleKeysFrame, and an
	// explicit 0 selects legacy per-final dispatch.
	TurnConfirmMs int
	// CallerHotMs is the caller-hot evidence-hold window (ms) for the
	// C1 barge-in-final dispatch (branch 01 CT3): the daemon sends config
	// voice.caller_hot_hold_ms resolved row > global. An ABSENT selector
	// on an old daemon's line decodes as 0 = gate OFF = today's bytes;
	// an explicit 0 is the same. A positive value is inert until leaf 01
	// binds it. A negative value clamps to 0 at decode.
	CallerHotMs int
	// MinTurnWords is the voice-microfrag short-final gate (see
	// pipeline.minTurnWords): the daemon sends config
	// voice.min_turn_words; an ABSENT selector on an old daemon's line
	// decodes as 0 (gate disabled, legacy behavior) and an explicit 0
	// is the same. Positive N drops FINALs whose stripped text has
	// fewer than N words. A negative value clamps to 0 at decode.
	MinTurnWords int
	// ---- voice-peragent leaf 01: the short-final gate improvements ----
	// (pipeline.shortGate; ALL inert while MinTurnWords is 0, so an
	// old-daemon/keys-less line reproduces the plain word-count gate
	// exactly.)
	//
	// ExemptPhrases: a stripped final whose whole residue matches one
	// entry (case-insensitive, outer punctuation trimmed) is never
	// dropped. Absent/nil or [] on the wire = NO exemptions (the
	// pre-leaf gate shape, byte-identical); the daemon always sends
	// the effective resolved set (DefaultConfig's shipped phrases or
	// the row's), so a real deployment's gate exempts the one-word
	// command set.
	ExemptPhrases []string
	// EnergyGate + MinRMS: with the gate on, a short final drops ONLY
	// when the utterance window's average mic RMS is below MinRMS.
	// Absent = false/0 = plain word-count gate.
	EnergyGate bool
	MinRMS     int
	// FragmentDecayS: after K consecutive drops, raise the effective N
	// by min(K, 3) while a drop happened within this many seconds.
	// Absent/0 = off.
	FragmentDecayS int
	// ReplyExemptS: a short final within this many seconds of the
	// child's own last spoken-audio activity is exempt (a reply, not
	// background). Absent on an old daemon line decodes to the child
	// default (15 s, defaultReplyExemptS); an explicit 0 disables.
	ReplyExemptS int
	// TTSRefHash is the leaf-03 (filler-clips) clip-identity input:
	// hex(sha256(clone reference audio bytes)), or "" for a preset
	// (non-clone) voice — the per-employee clone reference never crosses
	// C2 (the keys lane is its only wire, same posture as the raw keys),
	// so the hash rides instead. Absent on an old daemon's line = "" =
	// the non-clone empty-bytes case of Contract C1. It is NOT secret
	// material (a hash of public-ish audio); it still never logs (the
	// redaction posture covers the whole frame).
	TTSRefHash string
	// ---- voice TTS/STT optimization selectors (20261118, contract C1) ----
	// All seven are ADDITIVE and OPTIONAL on the wire (omitempty): zero/
	// empty = legacy byte-identical behavior. Each later branch consumes
	// one of these as its single seam.
	SmartTurnMode int `json:"smart_turn_mode,omitempty"` // 0 = current behavior; 1 = kill switch; 2 = consume verdict
	// WhisperServerAddr, when non-empty, selects a persistent whisper.cpp
	// server instead of the per-utterance exec path. Empty = legacy exec.
	WhisperServerAddr string `json:"whisper_server_addr,omitempty"`
	// DeepgramEndpointMs > 0 enables the authoritative speech_final
	// endpoint fast path; 0 keeps the legacy fixed-timer endpointing.
	DeepgramEndpointMs int `json:"deepgram_endpoint_ms,omitempty"`
	// Vocabulary primes critical entities on the STT request. Empty =
	// byte-identical legacy wire.
	Vocabulary []string `json:"vocabulary,omitempty"`
	// Qwen3ChunkSize overrides the qwen3 pcm-stream chunk_size; 0 => 4.
	Qwen3ChunkSize int `json:"qwen3_chunk_size,omitempty"`
	// ClipPrewarmDelayMs defers a queued clip render by this many ms after
	// the played edge; 0 = render immediately (legacy). DAEMON-OWNED: the
	// clip planner (internal/daemon/voice_clip_planner.go) enforces the
	// deferral; the child decodes this field for wire parity only and has
	// no consumer - do not double-apply the delay child-side.
	ClipPrewarmDelayMs int `json:"clip_prewarm_delay_ms,omitempty"`
	// ContextWarmWindowMs overrides the partial-warm debounce window; 0 =
	// resolve from turn_confirm_ms (legacy). DAEMON-OWNED: the context
	// warmer (internal/daemon/voice_wiring_contextwarm.go) enforces the
	// window; the child decodes this field for wire parity only and has
	// no consumer.
	ContextWarmWindowMs int `json:"context_warm_window_ms,omitempty"`
	// ---- rumble streaming/kwargs selectors (C4, ADDITIVE) ----
	// Absent on an old daemon line = zero/nil = legacy.
	ChatTemplateLanguage string `json:"chat_template_language,omitempty"`
	ChatTemplateDigits   *bool  `json:"chat_template_digits,omitempty"`
	ChatTemplateFiller   *bool  `json:"chat_template_filler,omitempty"`
	ChatTemplateVerbatim *bool  `json:"chat_template_verbatim,omitempty"`
	STTPartialMs         *int   `json:"stt_partial_ms,omitempty"`
	// ---- local haru leg selectors (plan 20261129-haru-voice-leg CH2,
	// ADDITIVE + OMITEMPTY, the OmniVendor block shape above) ----
	// All six mirror the daemon keysWire haru_* tags BYTE-EXACT: a keys
	// line without them (old daemon / cascade leg) decodes to zero
	// values = legacy, and a zero-value frame marshals with NO haru_*
	// keys at all (the T5 absent-selector invariant — the keys line
	// stays byte-identical to the pre-haru shape). Resolution is
	// child-side (leaf 04): HaruAddr is a loopback ws:// URL and the
	// leg switch (haru_leg.go) selects the session from it; the card
	// blob is compact HaruCardConfig JSON built daemon-side (CH1).
	HaruAddr string `json:"haru_addr,omitempty"` // ws://127.0.0.1:PORT ; non-empty = haru leg switch (CH4)
	// HaruVoiceRef is the clone reference wav PATH; resolves child-side.
	// PATH material: never renders in String/LogValue (the base_url/
	// path display posture — only the loopback addr may surface).
	HaruVoiceRef string `json:"haru_voice_ref,omitempty"` // path; resolves child-side
	// HaruCard is the compact card JSON blob. BLOB material: never
	// renders in String/LogValue — the LogValue line carries a presence
	// marker ("haru_card:<n-chars>") only, mirroring omniKeyPresence.
	HaruCard string `json:"haru_card,omitempty"` // compact JSON blob of HaruCardConfig
	// HaruTemperature is the serve-level flag value (spike: 0.6; the
	// cold default renders silence). Absent = daemon default.
	HaruTemperature float64 `json:"haru_temperature,omitempty"`
	// HaruMaxDuckFrames is the ducked-frame hard cap; ABSENT on an old
	// daemon's line = 130 (the frozen spike cap, 01-config-schema CH1).
	HaruMaxDuckFrames int `json:"haru_max_duck_frames,omitempty"` // absent = 130 (the frozen spike cap)
	// HaruInjectMode is the C-O3-style inject mode ("speaker_mix" |
	// "user_stream"); ABSENT = "speaker_mix" (the PROVEN default).
	HaruInjectMode string `json:"haru_inject_mode,omitempty"` // absent = "speaker_mix"
	// ---- opening prewarm selectors (plan 20261130-voice-opening-prewarm,
	// Contract CP6, ADDITIVE + OMITEMPTY) ----
	// These ride the keys line of a PREWARM pass (call id
	// "prewarm:<employee>", no live call pipeline; the child stashes it
	// per prewarm id for that id's render lane — identity-scoped per
	// bughunt 2026-11-30 P2-H3) and steer the child prewarm render lane.
	// A keys line without them (every live-call line, every old daemon)
	// decodes to zero values = no sweep and the "keyed" class default,
	// byte-identical to the pre-tree shape.
	// ClipClass is the CP1 lifecycle class stamped on every clip this
	// connection renders ("persistent" | "keyed" | "ephemeral"); ""
	// resolves to ClassKeyed. Class is metadata only — never a ClipKey
	// component (CP0).
	ClipClass string `json:"clip_class,omitempty"`
	// ClipSweepMaxKeyed / ClipSweepTTLMin are the CP1 SweepPolicy the
	// child applies ONCE after a prewarm render pass (Protect nil).
	// ABSENT (both zero) = no sweep at all; a negative wire value
	// clamps to 0 (the store's own zero-value defaults then apply).
	ClipSweepMaxKeyed int `json:"clip_sweep_max_keyed,omitempty"`
	ClipSweepTTLMin   int `json:"clip_sweep_ttl_min,omitempty"`
	// OmniTools is the decoded omni_tools selector: the hosted session's
	// tool declarations (H13). ADDITIVE + OMITEMPTY mirroring the
	// OmniVendor block: absent on an old daemon's line (or a
	// posture-skipped leg) = nil = the leg runs toolless, byte-identical
	// to the pre-H13 shape. Consumed by startOmniLeg BEFORE Connect.
	OmniTools []OmniToolDecl `json:"omni_tools,omitempty"`
	// OpeningArmed (issue #215, ADDITIVE + OMITEMPTY, mirrors keysWire
	// BYTE-EXACT): true = the call runs the opening-branch lane, so the
	// pipeline exempts the greeting (first scripted say) from the echo
	// window. Absent on a live line = false = today's bytes exactly.
	OpeningArmed bool `json:"opening_armed,omitempty"`
	// ---- voice-clone-ensure leaf 02 (C3): clone-source association
	// (ADDITIVE + OMITEMPTY) ----
	// Mirror the daemon keysWire Clone* tags BYTE-EXACT (the house
	// mirror rule above): absent on an old daemon's line (or a
	// preset/non-clone voice) = "" = the ensure hook (clone.go) skips
	// entirely and the call stays byte-identical to legacy. CloneWAV is
	// a resolved wav PATH — like HaruVoiceRef it never renders in
	// String/LogValue.
	CloneWAV     string `json:"clone_wav,omitempty"`
	CloneRefText string `json:"clone_ref,omitempty"`
}

// OmniToolDecl is one hosted tool declaration riding omni_tools (H13
// caller half): the daemon producer resolves the EMPLOYEE's
// constitution-filtered tool set and declares it to the vendor at
// session setup (gemini functionDeclarations / qwen session.update
// tools). Element shape {name, description, schema} — schema is the
// tool's JSON Schema object (nil/empty = a name-only declaration, the
// frozen research §8 minimal form). The adapter-side providers.ToolDecl
// is an ALIAS of this type (the ProviderConfig alias precedent), so the
// leg caller's narrow interface assertion and the adapter's setter
// parameter are the SAME type.
type OmniToolDecl struct {
	Name                 string         `json:"name"`
	Description          string         `json:"description,omitempty"`
	ParametersJSONSchema map[string]any `json:"schema,omitempty"`
}

// Redacted is what String prints instead of key material.
const Redacted = "[REDACTED]"

// String implements fmt.Stringer, REDACTING key material so the struct is
// safe to pass to any logger. The vendor/model/voice selectors print in
// the clear; base URLs print with userinfo scrubbed (see scrubURL). The
// haru selectors (CH2): only the loopback addr prints — the voice-ref
// PATH and the card BLOB never render (the card surfaces as a
// length-only presence marker; the path as nothing at all).
func (k KeysFrame) String() string {
	return fmt.Sprintf("keys(call_id: %s, stt_key: %s, tts_key: %s, stt_vendor: %s, stt_model: %s, stt_base_url: %s, tts_vendor: %s, tts_model: %s, tts_base_url: %s, tts_voice: %s, omni_key: %s, omni_vendor: %s, omni_base_url: %s, haru_addr: %s)",
		k.CallID, redact(k.STTKey), redact(k.TTSKey),
		k.STTVendor, k.STTModel, scrubURL(k.STTBaseURL),
		k.TTSVendor, k.TTSModel, scrubURL(k.TTSBaseURL), k.TTSVoice,
		omniKeyPresence(k.OmniKey), k.OmniVendor, scrubURL(k.OmniBaseURL),
		k.HaruAddr)
}

// LogValue routes the frame through a redaction-safe representation, so
// structured logging never captures key material either.
func (k KeysFrame) LogValue() fmt.Stringer { return redactedKeys{k} }

type redactedKeys struct{ k KeysFrame }

func (r redactedKeys) String() string {
	return fmt.Sprintf("call_id=%s stt_key=%s tts_key=%s stt_vendor=%s stt_model=%s stt_base_url=%s tts_vendor=%s tts_model=%s tts_base_url=%s tts_voice=%s omni_key=%s omni_vendor=%s omni_base_url=%s haru_addr=%s haru_card=%s",
		r.k.CallID, redact(r.k.STTKey), redact(r.k.TTSKey),
		r.k.STTVendor, r.k.STTModel, scrubURL(r.k.STTBaseURL),
		r.k.TTSVendor, r.k.TTSModel, scrubURL(r.k.TTSBaseURL), r.k.TTSVoice,
		omniKeyPresence(r.k.OmniKey), r.k.OmniVendor, scrubURL(r.k.OmniBaseURL),
		r.k.HaruAddr, haruCardPresence(r.k.HaruCard))
}

// omniKeyPresence is the omni_key redaction display (C-O2, mirroring the
// daemon-side omni_key_present debug boolean, voice_keys.go): an unset
// omni key prints "" (not material); a SET one prints the presence
// marker only — the raw key never reaches any log line.
func omniKeyPresence(key string) string {
	return redact(key)
}

// haruCardPresence is the haru_card redaction display (CH2, the
// omniKeyPresence posture extended to blob material): an unset card
// prints "" (not material); a SET one prints a LENGTH-only presence
// marker — the persona/backchannel JSON never reaches any log line
// (TestKeysHaruRedaction pins it; the path discipline covers
// HaruVoiceRef the same way, which renders as nothing at all).
func haruCardPresence(card string) string {
	if card == "" {
		return ""
	}
	return fmt.Sprintf("haru_card:<%d-chars>", len(card))
}

// redact reports the placeholder for non-empty secrets and "" untouched
// (an unset key is not material).
func redact(s string) string {
	if s == "" {
		return ""
	}
	return Redacted
}

// scrubURL removes userinfo credential material from a URL for display
// (audit fix 7): OpenAI-compatible base URLs are free-form config and a
// scheme://user:secret@host form embeds a secret in the endpoint
// string. Everything between "://" and the '@' that ends the authority is
// replaced with the redaction marker; the host/path stay in the clear
// (misconfiguration must stay debuggable). A URL with no '@' before the
// path is returned unchanged.
func scrubURL(u string) string {
	i := strings.Index(u, "://")
	if i < 0 {
		return u
	}
	authority := u[i+3:]
	// The authority ends at the first '/', '?' or '#'.
	end := len(authority)
	for j, r := range authority {
		if r == '/' || r == '?' || r == '#' {
			end = j
			break
		}
	}
	at := strings.LastIndex(authority[:end], "@")
	if at < 0 {
		return u
	}
	// Keep everything from '@' on (host:port/path): only the userinfo
	// half before the last '@' is credential material.
	return u[:i+3] + Redacted + authority[at:]
}

// openVocabularyPreserve is the pipeline's default C6 preserve hook (leaf
// 03): the child side has no employee-context catalog, so every token is
// presumed meaningful EXCEPT the known STT filler set — normalization
// collapses duplicates and filler runs and drops only bare fillers.
// Callers with a real catalog install a narrower hook via
// SetNormalizePreserve.
func openVocabularyPreserve(token string) bool {
	return !fillerTokens[token]
}

// SetNormalizePreserve installs the C6 preserve hook on one call's
// pipeline (leaf 03): tokens for which the hook returns true survive
// NormalizeUtterance's noise-token drop. Set-once semantics: the hook is
// config-shaped (employee context names), so later calls overwrite; the
// hook is read by the transcript consumer, which starts after setup.
func (p *pipeline) SetNormalizePreserve(preserve func(token string) bool) {
	p.normalizePreserve = preserve
}

// applyKeys stores provider key material and the vendor/model/base_url/
// voice selectors for the call in memory only (playMu-guarded, like the
// keys themselves). The setup frame's negotiated sample rate is stamped
// onto the stored configs by constructProviders, not here (a keys frame
// may legitimately arrive after setup).
// sttPartialMs converts the optional wire selector to the ProviderConfig
// value: nil/absent = 0 (no pseudo-stream decorator), negative clamps to 0.
func sttPartialMs(v *int) int {
	if v == nil {
		return 0
	}
	return max(*v, 0)
}

func (p *pipeline) applyKeys(k KeysFrame) {
	p.playMu.Lock()
	p.sttKey = k.STTKey
	p.ttsKey = k.TTSKey
	// Clip-identity input (leaf 03, adjudication A4): the hex(sha256) of
	// the clone reference audio from the keys frame, decoded for the
	// Contract C1 ClipKey path. "" (old daemon) = non-clone = nil.
	p.ttsRefHash = decodeTTSRefHash(k.TTSRefHash)
	// Turn-aggregation window (C1): the keys frame carries the daemon's
	// resolved voice.turn_confirm_ms; absent-on-wire already decoded to
	// defaultTurnConfirmMs at handleKeysFrame. Applied before the
	// transcript session can produce any final (constructProviders +
	// startTranscripts run after applyKeys in handleKeys), and the
	// pipeline constructor seeds the same default so a keys-less call
	// still aggregates.
	p.turnConfirm = time.Duration(k.TurnConfirmMs) * time.Millisecond
	// Caller-hot evidence hold (branch 01 CT3): absent-on-wire decoded
	// to 0 (= gate OFF, today's bytes) at handleKeysFrame. Same playMu
	// guard as turnConfirm; applied before any transcript can arrive.
	// Leaf 01 reads this field on the barge-in-final dispatch path.
	p.callerHotMs = k.CallerHotMs
	// Opening-branch greeting rescue (issue #215): absent-on-wire =
	// false = the pre-change window byte-identically.
	p.openingArmed = k.OpeningArmed
	// Deepgram authoritative endpoint (F4): the opt-in knob that enables
	// fast-dispatch of the accumulated finals when Endpoint arrives. 0
	// (absent on an old daemon's wire) keeps the fixed-timer path.
	p.deepgramEndpointMs = k.DeepgramEndpointMs
	// Smart Turn mode (F1, 02-smart-turn.md): consumed by the async turn
	// factory gate and by finalConfirmFired. Stored under playMu; the
	// turn factory goroutine reads it only AFTER keysReady closes (which
	// happens after this assignment), so it always sees the real mode.
	p.smartTurnMode = k.SmartTurnMode
	p.smartTurnDeferred = false
	// Short-final gate (voice-microfrag): absent-on-wire already decoded
	// to 0 (disabled) at handleKeysFrame. Same playMu guard as
	// turnConfirm; applied before any transcript can arrive.
	p.minTurnWords = k.MinTurnWords
	// Gate improvements (voice-peragent leaf 01): stored as one
	// struct so the gate reads a consistent snapshot under playMu.
	// Absent-on-wire decoded to the today-shape defaults at
	// handleKeysFrame (nil exemptions -> the shipped default set at
	// the gate, energy off, decay off, reply window 15); every
	// improvement stays inert while minTurnWords is 0.
	p.exemptPhrases = k.ExemptPhrases
	p.energyGate = k.EnergyGate
	p.minRMS = k.MinRMS
	p.fragmentDecayS = k.FragmentDecayS
	p.replyExemptS = k.ReplyExemptS
	p.sttCfg = ProviderConfig{
		Vendor:             k.STTVendor,
		Model:              k.STTModel,
		BaseURL:            k.STTBaseURL,
		WhisperServerAddr:  k.WhisperServerAddr,
		DeepgramEndpointMs: k.DeepgramEndpointMs,
		Vocabulary:         k.Vocabulary,
		// Rumble streaming/kwargs selectors (C2/C4): carry the explicit
		// chat_template_kwargs fields and the pseudo-stream interval.
		ChatTemplateLanguage: k.ChatTemplateLanguage,
		ChatTemplateDigits:   k.ChatTemplateDigits,
		ChatTemplateFiller:   k.ChatTemplateFiller,
		ChatTemplateVerbatim: k.ChatTemplateVerbatim,
		PartialIntervalMs:    sttPartialMs(k.STTPartialMs),
	}
	p.ttsCfg = ProviderConfig{
		Vendor:         k.TTSVendor,
		Model:          k.TTSModel,
		BaseURL:        k.TTSBaseURL,
		Voice:          k.TTSVoice,
		Qwen3ChunkSize: k.Qwen3ChunkSize,
	}
	// Clone-source association (voice-clone-ensure leaf 02, C3): stored
	// under the same playMu regime as the configs; consumed by the
	// ensure hook inside constructProviders AFTER the TTS adapter
	// constructs and BEFORE p.tts is installed (no real synth can run
	// before the hook has returned). Absent on the wire = "" = the hook
	// skips entirely (byte-identical legacy).
	p.cloneWAV = k.CloneWAV
	p.cloneRefText = k.CloneRefText
	// Omni leg selectors (C-O2): stored under the same playMu regime;
	// OmniVendor != "" arms the strategy switch in handleKeys. The key
	// material rides the KeysFrame value (redacted on any log path) —
	// only the vendor name is kept on the pipeline; the session config
	// is built from the applied frame in omniStart. The inject mode
	// rides too (03/03 T6: the director lane's C-O3 mode, empty =
	// paraphrase default).
	p.omniVendor = k.OmniVendor
	p.omniInjectMode = k.OmniInjectMode
	p.playMu.Unlock()
	// Clip renders gate on provider identity, which only exists once the
	// keys frame has landed (A3): release any queued render worker exactly
	// once (a re-sent keys frame is idempotent through the Once). Guarded
	// for nil: hand-built unit-test pipelines may skip newPipeline. Moved
	// OUT of the playMu section: mutexio forbids Do-under-lock (the closure
	// must be allowed to grow I/O later without re-tripping the analyzer).
	if p.keysReady != nil {
		p.keysReadyOnce.Do(func() { close(p.keysReady) })
	}
}

// emitPrompt sends a C1 prompt frame to the daemon: final transcripts
// (last:true) start an employee turn; partials update the preview only.
// raw (leaf 03 T3): for finals, the RAW (un-normalized) transcript rides
// the From field — the daemon's binding persists the caller's actual
// words via AppendTranscript while the LLM turn runs on Text (already
// normalized by the caller). Empty raw (partials, or a normalize pass)
// omits the wire field (omitempty) so partial frames stay byte-identical.
func (c *Child) emitPrompt(ctx context.Context, ccid, text string, final bool, raw string) error {
	f := voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventPrompt,
		Text:   text,
		From:   raw,
	}
	if final {
		last := true
		f.Last = &last
	}
	return c.sendFrame(ctx, f)
}

// emitInterrupt sends the barge-in interrupt frame for ccid.
func (c *Child) emitInterrupt(ctx context.Context, ccid string) error {
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventInterrupt,
	})
}

// emitPlayed sends the end-of-turn audio marker (C1 played edge): the
// pipeline just wrote the FINAL chunk of a last:true say frame's stream
// to the .out socket, so no more PCM can arrive for this turn. The
// daemon arms the splice's drain watch from this edge (exact wire shape
// {"call_id":"...","event":"played","last":true}).
func (c *Child) emitPlayed(ctx context.Context, ccid string) error {
	last := true
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventPlayed,
		Last:   &last,
	})
}

// emitSaid sends the child -> daemon spoken-text marker (C-O3/A8): one
// hosted assistant transcript segment for the daemon's RecordSpoken /
// echo-roster bookkeeping. final marks the finished segment — the
// omitempty codec omits the key on a mid-segment update (final:false),
// exactly the additive convention the inject frame established. The
// byte-exact final shape is
// {"call_id":"<ccid>","event":"said","text":"<segment>","final":true}.
func (c *Child) emitSaid(ctx context.Context, ccid, text string, final bool) error {
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventSaid,
		Text:   text,
		Final:  final,
	})
}

// emitHaruSaid relays one segment of Haru's SELF-TEXT stream to the
// daemon (voice speaker-attribution improvement): the duplex model's own
// speech, which the daemon appends to the operator ring as a haru_said
// row (rendered "[haru] said:"). ADDITIVE kind: an old daemon decodes
// the unknown event and drops it silently (unknown-event tolerance), so
// an old-daemon/new-child pairing stays byte-safe. Text carries the
// caller-TRIMMED segment (the emitter refuses empty after trim).
func (c *Child) emitHaruSaid(ctx context.Context, ccid, text string) error {
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventHaruSaid,
		Text:   text,
	})
}

// emitSttDeaf reports the PERMANENT STT-stream failure to the daemon
// (voice speaker-attribution improvement): the bounded retry chain
// exhausted, so the call is deaf — no transcript will ever ride this
// call, and the operator feed must say why instead of staying silent.
// ADDITIVE kind: an old daemon drops the unknown event. Reason carries
// the last open error's text (best-effort operator context; the C4
// discipline forbids paths/keys — a dial address substring is not key
// material and matches what the child already logs at ERROR).
func (c *Child) emitSttDeaf(ctx context.Context, ccid, reason string) error {
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventSttDeaf,
		Reason: reason,
	})
}

// emitEchoDropped reports one STT final dropped as a suspected agent
// echo (echo-window false-rejection visibility). Text carries the
// dropped final's preview. ADDITIVE kind (EventEchoDropped): an old
// daemon drops the unknown event silently; a send failure is logged at
// DEBUG by sendFrame's caller discipline and never affects the call.
func (c *Child) emitEchoDropped(ctx context.Context, ccid, text string) error {
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventEchoDropped,
		Text:   text,
	})
}

// emitOmniLegClosed reports the M25 mid-call hosted-leg death to the
// daemon: the omni session hit its terminal EventClosed and the child
// has re-armed the cascade leg, so the call continues audibly. Wire
// shape is exactly {"call_id":...,"event":"omni_leg_closed"} —
// call_id + event only, never text/reason (the vendor error text stays
// in the child's WARN line; the frame must never carry it, same C4
// name-only posture as the haru telemetry kinds). ADDITIVE kind
// (EventOmniLegClosed): an old daemon DEBUG-drops the unknown event
// silently.
func (c *Child) emitOmniLegClosed(ctx context.Context, ccid string) error {
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventOmniLegClosed,
	})
}

// haruKindResume is the one kind whose Reason field carries payload
// (the lane that ended the duck window); every other haru telemetry
// kind rides name-only.
const haruKindResume = "haru_resume"

// haruKindLegAttached / haruKindDuckStart / haruKindDuckEnd /
// haruKindInjectDone / haruKindDuckCapReengaged /
// haruKindPoolUnavailable are the remaining six C1 telemetry kind
// strings (the event value IS the kind; the daemon's routeFrame
// classification case reads them verbatim).
const (
	haruKindLegAttached      = "haru_leg_attached"
	haruKindDuckStart        = "haru_duck_start"
	haruKindDuckEnd          = "haru_duck_end"
	haruKindInjectDone       = "haru_inject_done"
	haruKindDuckCapReengaged = "haru_duck_cap_reengaged"
	haruKindPoolUnavailable  = "haru_pool_unavailable"
)

// emitHaruKind emits one haru leg telemetry kind as an ADDITIVE C1
// frame (bughunt 2026-11-30 RG2-R1): the seven kinds were LOG-ONLY in
// the child, so the daemon's routeFrame haru case and the TUI/GUI
// renderers were unreachable from the real binary. The wire shape is
// exactly what that case reads: CallID = the ccid, Event = the kind
// string itself, Reason = the close reason on haru_resume ONLY.
// CH5/C4 discipline: call_id + event + optional reason — never text,
// paths, or card material. Send failures are the CALLER's concern (the
// telemetry ring is additive: a dropped frame degrades observability,
// never the call).
func (c *Child) emitHaruKind(ctx context.Context, ccid, kind, reason string) error {
	f := voiceframe.Frame{
		CallID: ccid,
		Event:  kind,
	}
	if kind == haruKindResume {
		f.Reason = reason
	}
	return c.sendFrame(ctx, f)
}

// emitToolCall relays one hosted ToolCall to the daemon (C-O7 vendor-
// native route, leaf 06/02 e2e finding): the adapter's EventToolCall
// (ID+Name+Args) maps onto the C1 tool_call frame whose Text carries
// "<name> <argsJSON>" — the 04/03 loop-side name/args split convention
// (lossy for embedded spaces in args JSON; the proper carrier is the
// recorded follow-up). The daemon's tool lane executes and the result
// rides tool_response back.
func (c *Child) emitToolCall(ctx context.Context, ccid, id, name string, args []byte) error {
	text := name
	if len(args) > 0 {
		text = name + " " + string(args)
	}
	return c.sendFrame(ctx, voiceframe.Frame{
		CallID: ccid,
		Event:  voiceframe.EventToolCall,
		Text:   text,
	})
}

// sendFrame writes one frame line to the text socket.
func (c *Child) sendFrame(ctx context.Context, f voiceframe.Frame) error {
	b, err := voiceframe.EncodeFrame(f)
	if err != nil {
		return fmt.Errorf("voicechild: encode %s frame: %w", f.Event, err)
	}
	return c.writeLine(ctx, b)
}

// retractPayload is the EventRetract control body the daemon's talk loop
// rides in the frame Text: the boundary the child re-renders from and the
// rune count to drop from the already-delivered first sentence
// (bughunt 2026-11-30 H14a). Decode-only shape - the wire stays the C1
// Frame; nothing here is ever logged.
type retractPayload struct {
	Boundary int `json:"boundary"`
	Nsent    int `json:"nsent"`
}

// decodeRetractPayload parses the retract frame's Text. An empty Text or
// a body that fails to parse, carries negative fields, or names a range
// that cannot exist (nsent <= 0) is an error: the caller DEBUG-drops it
// and keeps playing (a malformed retract must never error the call).
func decodeRetractPayload(text string) (retractPayload, error) {
	var p retractPayload
	if strings.TrimSpace(text) == "" {
		return p, fmt.Errorf("voicechild: retract frame without a payload")
	}
	if err := json.Unmarshal([]byte(text), &p); err != nil {
		return p, fmt.Errorf("voicechild: retract payload: %w", err)
	}
	if p.Nsent <= 0 {
		return p, fmt.Errorf("voicechild: retract payload nsent=%d", p.Nsent)
	}
	if p.Boundary < 0 {
		return p, fmt.Errorf("voicechild: retract payload boundary=%d", p.Boundary)
	}
	return p, nil
}
