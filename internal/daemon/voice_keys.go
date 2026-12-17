package daemon

// Daemon-side producer of the extended C1 keys frame (voice-tierA leaf 03;
// contracts C1/C4 in docs/plans/20261106-voice-tierA-qwen3-tts/master.md).
//
// The child has consumed keys lines since the sidecar's leaf 08, but no
// daemon code ever sent one, so real providers never constructed in
// production and every call ran on the stub STT/TTS. This file closes that
// producer half: sendKeysFrame builds the extended C1 keys line from
// VoiceConfig + broker secrets and sends it once per call, immediately
// after routeFrame registers the call's talk loop.
//
// Semantics (C4/D2):
//   - vendor/model/base_url/voice come from the top-level voice.* config
//     fields; an empty vendor falls back to the hardcoded default adapter
//     (deepgram / openai) so existing deployments keep today's behavior.
//   - stt_key resolves deepgram_api_key, tts_key resolves openai_api_key
//     via Broker.Value (in-process only; allowlisted in
//     scripts/audit-secrets-value-callers.py). A missing secret or broker
//     sends "" - the child factory then fails THAT call
//     (ErrMissingSTTKey/ErrMissingTTSKey); the child and other calls stay
//     up. qwen3 is keyless and ignores tts_key entirely.
//   - A send error is a warn log and nothing more: the call continues on
//     stub audio (degrade, never teardown; supervisor fail-open posture).
//   - Key material is never logged and never appears at info+: presence
//     booleans ride the debug line only.

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/voice"
)

// keysWire is the daemon-side C1 keys JSON shape. Field-for-field identical
// to the child decoder's keysWire (internal/voicechild/providers_wiring.go):
// no omitempty anywhere, because an empty cloud key is SENT as "" (the
// child factory fails the call) rather than skipped, and the gate tests pin
// tts_base_url presence even when empty.
type keysWire struct {
	CallID     string `json:"call_id"`
	Event      string `json:"event"`
	STTKey     string `json:"stt_key"`
	TTSKey     string `json:"tts_key"`
	STTVendor  string `json:"stt_vendor"`
	STTModel   string `json:"stt_model"`
	STTBaseURL string `json:"stt_base_url"`
	TTSVendor  string `json:"tts_vendor"`
	TTSModel   string `json:"tts_model"`
	TTSBaseURL string `json:"tts_base_url"`
	TTSVoice   string `json:"tts_voice"`
	// TurnConfirmMs is the voice-startguard C1 selector: config
	// voice.turn_confirm_ms (default 900) — the child aggregates
	// consecutive FINAL transcripts into ONE employee-turn prompt while
	// finals keep landing inside this window. Sent always (no omitempty,
	// the keys-wire convention); an old child ignores the extra field,
	// and an old DAEMON line (field absent child-side) leaves the child
	// on its own default. 0 = legacy per-final dispatch.
	TurnConfirmMs int `json:"turn_confirm_ms"`
	// MinTurnWords is the voice-microfrag short-final gate selector:
	// the RESOLVED per-employee voice.min_turn_words (voice-peragent
	// leaf 01: employee_leg row > global; default 0 = disabled). Sent
	// always (no omitempty, the keys-wire convention); an old child
	// ignores the extra field, and an old daemon line (field absent
	// child-side) decodes as 0 — the gate's disabled default, so
	// absent and explicit-0 are the same legacy behavior.
	MinTurnWords int `json:"min_turn_words"`
	// CallerHotMs is the caller-hot evidence-hold window (ms) for the
	// C1 barge-in-final dispatch (plan 20261128-voice-turn-streaming
	// branch 01, CT3): config voice.caller_hot_hold_ms (default 300);
	// 0/absent = gate OFF, dispatch is byte-identical to legacy. Additive
	// omitempty: an old child ignores it; an old daemon line leaves the
	// child on 0. The RESOLVED per-employee value (employee_leg row >
	// global) rides the wire, mirroring TurnConfirmMs.
	CallerHotMs int `json:"caller_hot_ms,omitempty"`
	// ---- voice-peragent leaf 01: the short-final gate improvements ----
	// All ADDITIVE optional keys (backward-compatible on the C1 wire):
	// a keys-less or old-daemon line leaves the child on the gate's
	// today-shape defaults (empty exemptions, no energy gate, no decay,
	// reply window 15). Absent-vs-explicit distinction rides pointers
	// where the defaults differ from the zero value.
	//
	// ExemptPhrases is the effective exemption set for this call
	// (resolved row > global). nil is normalized to
	// config.DefaultVoiceExemptPhrases() at the emit site, so the
	// line ALWAYS carries the effective set and the child's absent-
	// on-wire fallback (no exemptions = the legacy gate) never binds
	// behind a current daemon.
	ExemptPhrases []string `json:"exempt_phrases"`
	// EnergyGate+MinRMS: loudness-aware short-final gate (see config
	// voice.energy_gate / voice.min_rms). energy_gate rides a pointer:
	// absent = false (the plain word-count gate).
	EnergyGate *bool `json:"energy_gate,omitempty"`
	MinRMS     int   `json:"min_rms,omitempty"`
	// FragmentDecayS: consecutive-drop escalation window (0 = off).
	FragmentDecayS int `json:"fragment_decay_s,omitempty"`
	// ReplyExemptS rides a pointer because its DEFAULT is 15, not the
	// wire-zero: absent (old daemon) = the child's own 15 s default;
	// an explicit 0 disables the reply exemption.
	ReplyExemptS *int `json:"reply_exempt_s,omitempty"`
	// TTSRefHash is the filler-clip identity input (plan
	// 20261113-filler-clips leaf 02, Contract C1): hex(sha256(reference
	// audio bytes)) for a qwen3 CLONE voice, "" for a preset voice.
	// Sent always (no omitempty, the keys-wire convention); an old
	// child ignores the extra field. The qwen3 endpoint is an
	// OpenAI-compatible shim and the clone REFERENCE never rides a
	// request — this hash feeds ONLY clip-key identity, so two
	// deployments sharing model+voice name but different reference
	// audio get different clip keys. The child hex-decodes it back to
	// the bytes the daemon's planner fed clipstore.ClipKey
	// (voicechild.decodeTTSRefHash — byte agreement pinned there).
	TTSRefHash string `json:"tts_ref_hash"`
	// ---- voice TTS/STT optimization selectors (20261118, C1) ----
	// ADDITIVE + OMITEMPTY: unlike the older selectors above, zero/empty
	// MUST leave the wire byte-identical to a pre-change daemon line, so
	// these carry omitempty. An old child ignores unknown keys; a current
	// child decodes absent as the legacy zero value.
	SmartTurnMode       int      `json:"smart_turn_mode,omitempty"`
	WhisperServerAddr   string   `json:"whisper_server_addr,omitempty"`
	DeepgramEndpointMs  int      `json:"deepgram_endpoint_ms,omitempty"`
	Vocabulary          []string `json:"vocabulary,omitempty"`
	Qwen3ChunkSize      int      `json:"qwen3_chunk_size,omitempty"`
	ClipPrewarmDelayMs  int      `json:"clip_prewarm_delay_ms,omitempty"`
	ContextWarmWindowMs int      `json:"context_warm_window_ms,omitempty"`
	// ---- rumble streaming/kwargs selectors (C4, ADDITIVE + OMITEMPTY) ----
	// Absent on the wire = zero/nil = legacy. Populated from the resolved
	// VoiceConfig C6 selectors at the emit site (leaf 03); all default to
	// zero/nil so an unconfigured daemon line stays byte-identical.
	ChatTemplateLanguage string `json:"chat_template_language,omitempty"`
	ChatTemplateDigits   *bool  `json:"chat_template_digits,omitempty"`
	ChatTemplateFiller   *bool  `json:"chat_template_filler,omitempty"`
	ChatTemplateVerbatim *bool  `json:"chat_template_verbatim,omitempty"`
	STTPartialMs         *int   `json:"stt_partial_ms,omitempty"`
	// ---- voice-omni-leg C-O2 omni selectors (ADDITIVE + OMITEMPTY, A8) ----
	// All eight omni_* fields carry omitempty (A8, superseding the brief's
	// turn_confirm_ms "sent always" convention for this set): a keys line
	// for a non-omni employee must be byte-identical to a pre-change
	// daemon line, so zero values are ABSENT on the wire, never sent as
	// ""/false. An old child ignores the unknown keys; a current child
	// decodes absent as the zero value = the cascade leg (empty
	// omni_vendor ⇒ cascade per C-O2).
	//
	// OmniKey rides the SAME key-material pattern as stt_key/tts_key (A2):
	// resolved via Broker.Value (in-process only; audit-secrets-value-
	// callers allowlist), sent over the C1 unix socket, never logged —
	// omni_key_present rides the debug presence-boolean family below.
	OmniKey string `json:"omni_key,omitempty"`
	// OmniVendor is the omni adapter registry key ("gemini" | "qwen");
	// empty = cascade leg (today's behavior).
	OmniVendor string `json:"omni_vendor,omitempty"`
	// OmniModel is the hosted model id from the provider registry entry.
	OmniModel string `json:"omni_model,omitempty"`
	// OmniBaseURL is the hosted realtime endpoint (wss://...).
	OmniBaseURL string `json:"omni_base_url,omitempty"`
	// OmniVoice is the preset or clone voice id (Q-O1 gate on clone).
	OmniVoice string `json:"omni_voice,omitempty"`
	// OmniInjectMode is the C-O3 inject mode selector
	// ("paraphrase" | "verbatim"; the C-O1 wire values).
	OmniInjectMode string `json:"omni_inject_mode,omitempty"`
	// OmniSystemInstruction is the hosted session's system instruction.
	OmniSystemInstruction string `json:"omni_system_instruction,omitempty"`
	// OmniRecordAudio is the A6 retention flag (C-O10): hosted-leg
	// recording, default FALSE — posture-skipped legs emit zero.
	OmniRecordAudio bool `json:"omni_record_audio,omitempty"`
	// OmniTools is the H13 tools-declaration selector (ADDITIVE +
	// OMITEMPTY, the OmniVendor block shape): the admitted leg carries
	// the employee's constitution-filtered tool declarations as
	// [{name, description, schema}] (element tags mirror the child
	// keysWire OmniToolDecl BYTE-EXACT). Absent on a non-omni line, a
	// posture-skipped leg, or an unresolvable definition = the leg runs
	// toolless, byte-identical to the pre-H13 shape. Declaring an
	// UNFILTERED set is forbidden (SEC): resolveOmniLeg stamps this
	// ONLY through employeeVisibleTools over the omniTools registry.
	OmniTools []omniToolDeclWire `json:"omni_tools,omitempty"`
	// ---- local haru leg selectors (plan 20261129-haru-voice-leg CH2,
	// ADDITIVE + OMITEMPTY, the OmniVendor block shape above) ----
	// All six mirror the child-side keysWire haru_* tags BYTE-EXACT
	// (internal/voicechild/providers_wiring.go): a keys line without them
	// (non-admitted call / legacy daemon) decodes to zero = cascade leg,
	// and a zero-value frame marshals with NO haru_* keys at all (the
	// byte-identity pin). Populated ONLY when haruLegAdmitted admits the
	// call (voice_haru.go); resolution is child-side.
	HaruAddr string `json:"haru_addr,omitempty"` // ws://127.0.0.1:PORT ; non-empty = haru leg switch (CH4)
	// HaruVoiceRef is the clone reference wav PATH; resolves child-side.
	// PATH material: never logged (the presence-boolean debug family
	// below stays path-free; child-side redaction covers display).
	HaruVoiceRef string `json:"haru_voice_ref,omitempty"` // path; resolves child-side
	// HaruCard is the compact card JSON blob (HaruCardConfig.MarshalJSON,
	// empty values omitted). BLOB material: never logged at INFO.
	HaruCard string `json:"haru_card,omitempty"` // compact JSON blob of HaruCardConfig
	// HaruTemperature is the serve-level flag value (spike: 0.6; the
	// cold default renders silence). Absent = child default.
	HaruTemperature float64 `json:"haru_temperature,omitempty"`
	// HaruMaxDuckFrames is the ducked-frame hard cap; absent = 130 (the
	// frozen spike cap, CH1).
	HaruMaxDuckFrames int `json:"haru_max_duck_frames,omitempty"` // absent = 130 (the frozen spike cap)
	// HaruInjectMode is the inject mode selector ("speaker_mix" |
	// "user_stream"); absent = "speaker_mix" (the PROVEN default).
	HaruInjectMode string `json:"haru_inject_mode,omitempty"` // absent = "speaker_mix"
	// ---- opening prewarm selectors (plan 20261130-voice-opening-prewarm
	// CP6, ADDITIVE + OMITEMPTY) ----
	// Byte-exact mirror of the child-side KeysFrame tags
	// (internal/voicechild/keys.go). A keys line without them decodes to
	// zero (absent = the child's "keyed" class, no sweep), so an absent
	// value keeps the existing keys line byte-identical.
	ClipClass         string `json:"clip_class,omitempty"`
	ClipSweepMaxKeyed int    `json:"clip_sweep_max_keyed,omitempty"`
	ClipSweepTTLMin   int    `json:"clip_sweep_ttl_min,omitempty"`
	// OpeningArmed (issue #215, ADDITIVE + OMITEMPTY): true = the
	// call's employee runs the opening-branch lane (voice.opening
	// enabled via the same resolved gate the wiring hands the talk
	// loop, openingEnabledFor), so the child rescues the greeting's
	// echo-colliding affirmative from the echo drop. False/absent =
	// today's live-call keys line byte-identical (the absent-invariant
	// posture of the clip_*/haru_* selector families).
	OpeningArmed bool `json:"opening_armed,omitempty"`
	// ---- voice-clone-ensure leaf 02 (C3): clone-source association
	// (ADDITIVE + OMITEMPTY) ----
	// Byte-exact mirror of the child-side KeysFrame Clone* tags (house
	// mirror rule, internal/voicechild/keys.go:45): a keys line WITHOUT
	// them — preset voice, unconfigured clone, old child — decodes to
	// "" child-side, the ensure hook skips entirely, and the line is
	// byte-identical to the pre-change shape (pinned by
	// TestKeysWireEmptyByteIdentical). CloneWAV is the RESOLVED absolute
	// wav path for voice.voices[<tts_voice>] (leaf 01 C1); CloneRefText
	// is its transcript. PATH material: like HaruVoiceRef, never logged.
	CloneWAV     string `json:"clone_wav,omitempty"`
	CloneRefText string `json:"clone_ref,omitempty"`
}

// Default vendor adapters when the config fields are empty (C4: preserves
// today's intent - the adapters the child fell back to before per-call
// vendors existed).
const (
	defaultSTTVendor = "deepgram"
	defaultTTSVendor = "openai"
)

// Text-socket keys event value (C1). The keys event is deliberately NOT in
// voiceframe.Frame: the frame codec carries no key material, and the keys
// line is decoded raw child-side (exactly as before this leaf).
const keysEvent = "keys"

// omniToolsResolveBudget bounds the H13 employee-definition lookup on
// the keys emit path (the 2 s budget the loopTurnRunner's definition
// resolution uses): the send is on the setup path and must not hang
// the call on a wedged store. Expiry = toolless leg (fail-soft).
const omniToolsResolveBudget = 2 * time.Second

// omniToolDeclWire is ONE element of the omni_tools keys selector (H13
// producer half): the daemon-side wire shape of the employee's
// constitution-filtered tool declarations. Tags mirror the child
// voicechild.OmniToolDecl BYTE-EXACT (name/description/schema).
type omniToolDeclWire struct {
	Name                 string         `json:"name"`
	Description          string         `json:"description,omitempty"`
	ParametersJSONSchema map[string]any `json:"schema,omitempty"`
}

// omniToolDeclsWire maps the constitution-filtered registry definitions
// onto the wire elements. The tool's parameters schema renders through
// the SAME JSON tags the text lane's OpenAI-compatible wire uses
// (FunctionParameters {type, properties, required} — the object shape
// both vendors' frozen §8 quote). A schema that fails the map round-
// trip still declares name+description (the frozen §8 name-only
// minimal form); an empty-name definition is skipped.
func omniToolDeclsWire(defs []llm.ToolDefinition) []omniToolDeclWire {
	var decls []omniToolDeclWire
	for _, def := range defs {
		if def.Function.Name == "" {
			continue
		}
		decl := omniToolDeclWire{
			Name:        def.Function.Name,
			Description: def.Function.Description,
		}
		if b, err := json.Marshal(def.Function.Parameters); err == nil {
			var schema map[string]any
			if json.Unmarshal(b, &schema) == nil && len(schema) > 0 {
				decl.ParametersJSONSchema = schema
			}
		}
		decls = append(decls, decl)
	}
	return decls
}

// sendKeysFrame builds and sends the extended C1 keys frame for ccid.
// Called once per call from routeFrame's EventSetup branch AFTER the talk
// loop registers; the loop-level idempotency guard (F-6) already returned
// on duplicate setups before reaching us, so duplicates never re-send.
//
// Local-leg leaf 04 (CL4): the selector fields come from ResolveProfile
// for THIS call's employee + leg (voice.employee_leg row > per-leg config
// > provider default), not from the global [voice] block directly. The
// registry row is the authority for employee and leg (acquire pinned
// them); a ccid missing from the registry resolves with an empty
// employeeID, which lands on the same global values as before - the
// phone-leg default config reproduces byte-identically. Base URLs stay
// global: per the frozen tree split they are config, not per-agent
// routing, and Profile carries none by design.
func (w *VoiceWiring) sendKeysFrame(ccid, turnText string) {
	employeeID, leg := "", voice.LegPhone
	for _, inst := range w.Registry.Live() {
		if inst.CallControlID == ccid {
			employeeID = inst.EmployeeID
			if inst.Leg != "" {
				leg = inst.Leg
			}
			break
		}
	}
	// VoiceConfig snapshot: the LIVE one once a daemon.reloaded
	// republished it (leaf 02), the construction value otherwise. Same
	// profile/acoustics resolution as before — only the source moves.
	vcfg := w.currentVoiceCfg()
	p := voice.ResolveProfile(vcfg, employeeID, "", leg)
	// Acoustic controls (voice-peragent leaf 01): resolve the whole
	// per-employee set ONCE per call (employee_leg row > global,
	// voice.ResolveAcoustics) and let every gate selector read it. The
	// exemption list always lands on an effective set at the emit site
	// (a hand-built config with nil ExemptPhrases sends the shipped
	// default set; a loaded config carries DefaultConfig's or the
	// user's list), so the child never has to guess between "absent"
	// and "empty = no exemptions".
	ac := voice.ResolveAcoustics(vcfg, employeeID)
	if ac.ExemptPhrases == nil {
		ac.ExemptPhrases = config.DefaultVoiceExemptPhrases()
	}
	energyGate := ac.EnergyGate
	replyExemptS := ac.ReplyExemptS
	// Rumble partial streaming: a positive STTPartialMs is sent as a
	// pointer (nonzero on the wire); 0 stays nil/absent = legacy batch.
	sttPartialMs := vcfg.STTPartialMs
	var sttPartialMsPtr *int
	if sttPartialMs > 0 {
		sttPartialMsPtr = &sttPartialMs
	}
	kw := keysWire{
		CallID:     ccid,
		Event:      keysEvent,
		STTVendor:  p.SttVendor,
		STTModel:   p.SttModel,
		TTSVendor:  p.TtsVendor,
		TTSModel:   p.TtsModel,
		TTSBaseURL: vcfg.TTSBaseURL,
		TTSVoice:   p.TtsVoice,
		// Turn-aggregation window (voice-startguard C1) — per-agent
		// since voice-peragent leaf 01 (employee_leg.turn_confirm_ms
		// row override, nil inherits global). A loaded config carries
		// voice.turn_confirm_ms (DefaultConfig: 900; explicit 0 =
		// legacy per-final dispatch). A hand-built VoiceConfig that
		// never set the field sends 0: the legacy shape, which is the
		// exact pre-C1 behavior old call sites had.
		TurnConfirmMs: ac.TurnConfirmMs,
		// Short-final gate (voice-microfrag; row-overridable since
		// leaf 01): the resolved min_turn_words. Default 0 = disabled.
		MinTurnWords: ac.MinTurnWords,
		// Caller-hot evidence hold (branch 01): the RESOLVED per-agent
		// window (employee_leg.caller_hot_hold_ms row > global
		// voice.caller_hot_hold_ms, voice.ResolveAcoustics). A loaded
		// config carries 300 (DefaultConfig); explicit 0 = gate off.
		// A hand-built VoiceConfig that never set the field sends 0 and
		// omits the key — the byte-identical legacy line.
		CallerHotMs: ac.CallerHotMs,
		// Gate improvements (voice-peragent leaf 01) — all inert while
		// MinTurnWords is 0, so zero-config lines stay byte-compatible
		// with the plain word-count gate even when the keys ride.
		ExemptPhrases:  ac.ExemptPhrases,
		EnergyGate:     &energyGate,
		MinRMS:         ac.MinRMS,
		FragmentDecayS: ac.FragmentDecayS,
		ReplyExemptS:   &replyExemptS,
		// Clip identity (leaf 02): the SAME ref-hash bytes the planner
		// fed ClipKey for this call ("" = preset/non-clone). The hash
		// is content-addressed, never the file path or its bytes.
		TTSRefHash: refHashHex(w.ttsRefHash(vcfg)),
		// TTS/STT optimization selectors (C1): from the live VoiceConfig
		// snapshot; all zero/empty by default so the wire stays byte-
		// identical to a pre-change daemon line (omitempty on each).
		SmartTurnMode:       vcfg.SmartTurnMode,
		WhisperServerAddr:   vcfg.WhisperServerAddr,
		DeepgramEndpointMs:  vcfg.DeepgramEndpointMs,
		Vocabulary:          vcfg.RecognitionVocabulary,
		Qwen3ChunkSize:      vcfg.Qwen3ChunkSize,
		ClipPrewarmDelayMs:  vcfg.ClipPrewarmDelayMs,
		ContextWarmWindowMs: vcfg.ContextWarmWindowMs,
		// Rumble streaming/kwargs selectors (C6): from the live
		// VoiceConfig snapshot; all zero/nil by default so the wire
		// stays byte-identical (omitempty on each C4 field).
		ChatTemplateLanguage: vcfg.ChatTemplateLanguage,
		ChatTemplateDigits:   vcfg.ChatTemplateDigits,
		ChatTemplateFiller:   vcfg.ChatTemplateFiller,
		ChatTemplateVerbatim: vcfg.ChatTemplateVerbatim,
		STTPartialMs:         sttPartialMsPtr,
		// Issue #215: the opening-lane flag for the child's greeting
		// echo rescue — the EXACT gate the talk loop applies
		// (branch fires iff enabled AND pools non-empty, wiring
		// leaf 08: openingLanesForCall + classifyAnswerForCall).
		// Off (the default everywhere) = false = omitempty = the
		// live-call keys line stays byte-identical to the pre-change
		// shape.
		OpeningArmed: openingLanesForCall(&config.Config{Voice: vcfg}, employeeID) != nil,
	}
	// Clone-source association (voice-clone-ensure leaf 02, C3): when the
	// RESOLVED tts_voice has a voice.voices entry whose wav exists
	// (leaf 01 C1 CloneSource — stat at call time, no load-time I/O),
	// fill both keysWire fields with the resolved values; the child's
	// ensure hook then probe-then-registers at open before the first
	// synth. Preset/unconfigured/deleted-wav voices leave both empty =>
	// omitempty => the keys line stays byte-identical to today's shape.
	// The missing-file degradation (C1: "WARN at launch, skip hook")
	// logs path + id only, never wav bytes. A nil/absent voices map (the
	// common preset case) never reaches the WARN: no entry, no log.
	if _, mapped := vcfg.Voices[kw.TTSVoice]; mapped && kw.TTSVoice != "" {
		if src, ok := vcfg.CloneSource(kw.TTSVoice, config.MeeptHome()); ok {
			kw.CloneWAV = src.WAV
			kw.CloneRefText = src.RefText
		} else {
			w.logger.Warn("voice wiring: configured clone voice has no readable wav; treating as a plain voice",
				"voice", kw.TTSVoice, "employee", employeeID)
		}
	}
	if kw.STTVendor == "" {
		kw.STTVendor = defaultSTTVendor
	}
	if kw.TTSVendor == "" {
		kw.TTSVendor = defaultTTSVendor
	}
	// Per-call timing overrides (`meept voice local --turn-confirm-ms/
	// --smart-turn-mode/--deepgram-endpoint-ms`) are applied AFTER all
	// config/employee resolution: a non-nil pointer replaces that wire
	// selector for this call only, an absent pointer leaves the resolved
	// value byte-identical. Keyed by employeeID (registry-enforced one
	// live call per employee). No I/O under the store mutex.
	if ov := w.callTimingOverride(employeeID); ov != nil {
		if ov.TurnConfirmMs != nil {
			kw.TurnConfirmMs = *ov.TurnConfirmMs
		}
		if ov.SmartTurnMode != nil {
			kw.SmartTurnMode = *ov.SmartTurnMode
		}
		if ov.DeepgramEndpointMs != nil {
			kw.DeepgramEndpointMs = *ov.DeepgramEndpointMs
		}
	}
	// STT base URL: when set, the child dials Deepgram (or any
	// wire-compatible STT) at this endpoint instead of the cloud default
	// - the same contract TTS honors for tts_base_url. An explicit
	// operator URL always wins; a rumble vendor with NO URL derives the
	// legacy loopback default from [voice.rumble_runtime] (bughunt H1:
	// without it every rumble call failed provider construction). No
	// other vendor's line changes (resolveSTTBaseURL, rumble_wiring.go).
	kw.STTBaseURL = resolveSTTBaseURL(kw.STTVendor, vcfg.STTBaseURL, vcfg.RumbleRuntime)
	if w.broker == nil {
		// Loud WARN in the ResolveVoiceSecrets style: a broker-less
		// install must still run, but every cloud-provider call would
		// fail child-side provider construction without its keys.
		w.logger.Warn("voice wiring: no secrets broker configured; " +
			"cloud STT/TTS keys sent empty (declare deepgram_api_key and " +
			"openai_api_key under [secrets.sources]); calls on keyed " +
			"vendors fail their provider construction child-side")
	} else {
		kw.STTKey = w.voiceSecret("deepgram_api_key")
		kw.TTSKey = w.voiceSecret("openai_api_key")
	}
	// Omni leg (voice-omni-leg C-O2, R4): resolve + posture-admit the
	// hosted omni selectors AFTER the cascade keys above (a posture
	// skip must never touch them). An unselected leg leaves all eight
	// omni_* fields zero, which omitempty drops from the wire entirely
	// (A8 byte-identity). Empty config = no omni model = cascade.
	w.resolveOmniLeg(ccid, employeeID, leg, turnText, &kw)
	// Haru leg (plan 20261129-haru-voice-leg CH2/CH5, leaf 05): the local
	// speech.cpp duplex engine as the omni-precedence ALTERNATIVE. The
	// omni decision above is the tiebreak input: omni-admitted calls
	// NEVER also carry the haru selectors (haruLegAdmitted refuses). All
	// six haru_* fields carry omitempty (the OmniVendor block shape): a
	// non-admitted call's keys line is byte-identical to the pre-haru
	// shape (the TestVoiceKeysHaruAbsent pin), and an old child ignores
	// the unknown keys. Resolution is row-precedence (employee_leg row >
	// global voice.haru) inside the predicate; the emitted VALUES come
	// from the resolved config — the RANGE-HEAD loopback addr (the child's
	// pool picks the concrete instance), the clone ref PATH, the compact
	// card BLOB, and the spike-frozen session knobs. BLOB/PATH material
	// rides the keys line ONLY: never logged at INFO here (the debug
	// presence family at the send site stays path/card-free, and the
	// child-side KeysFrame redaction covers display).
	if w.haruLegAdmitted(vcfg, employeeID, leg, kw.OmniVendor != "") {
		kw.HaruAddr = haruAddr(vcfg)
		kw.HaruVoiceRef = vcfg.Haru.VoiceRef
		kw.HaruCard = w.haruCardBlob(vcfg, employeeID)
		kw.HaruTemperature = vcfg.Haru.Temperature
		kw.HaruMaxDuckFrames = vcfg.Haru.MaxDuckFrames
		kw.HaruInjectMode = vcfg.Haru.InjectMode
	}
	line, err := json.Marshal(kw)
	if err != nil {
		w.logger.Warn("voice wiring: keys frame encode failed; call continues without provider keys",
			"ccid", ccid, "err", err)
		return
	}
	// Send failure degrades: warn and continue on stub audio, never
	// tear the call down.
	if err := w.TextServer.SendRaw(append(line, '\n')); err != nil {
		w.logger.Warn("voice wiring: keys frame send failed; call continues on stub audio (degrade, not teardown)",
			"ccid", ccid, "err", err)
		return
	}
	// Presence booleans only - never the values, never their lengths.
	// omni_key_present rides the same family (A2: omni_key is key
	// material exactly like stt_key/tts_key).
	w.logger.Debug("voice wiring: keys frame sent",
		"ccid", ccid,
		"stt_key_present", kw.STTKey != "",
		"tts_key_present", kw.TTSKey != "",
		"omni_key_present", kw.OmniKey != "")
}

// voiceSecret resolves one cloud provider secret in-process via
// Broker.Value (allowlisted in scripts/audit-secrets-value-callers.py).
// The value moves from broker memory into the outgoing C1 keys line ONLY -
// never a log line, env entry, command argument, or bus payload. A lookup
// error sends "" (child factory fails that call) with a debug log naming
// the secret, not the value.
func (w *VoiceWiring) voiceSecret(name string) string {
	val, err := w.broker.Value(name)
	if err != nil {
		w.logger.Debug("voice wiring: cloud key unresolvable; sending empty", "secret", name, "err", err)
		return ""
	}
	return val
}

// omniAdapterVendor maps a models.json5 provider row id to the child's
// omni adapter registry key (H19, bughunt 2026-12-11). The bundled
// registry rows are named google (Gemini Live) and dashscope (Qwen
// realtime), while the child's adapter registry (internal/voicechild/
// providers) registers its adapters under "gemini" and "qwen" —
// stamping ProviderID straight onto the keys line selected a vendor no
// adapter registers, and the leg WARN-fell-back to cascade. A row id
// already equal to an adapter key (an operator overlay row named
// gemini/qwen, the e2e overlay's shape) passes through unchanged; an
// unknown row id passes through too — the registry is child-side, the
// daemon cannot know its full key set, and the child's own
// no-adapter-for-vendor WARN-fallback covers the desync (F1+F5).
func omniAdapterVendor(providerID string) string {
	switch providerID {
	case "google":
		return "gemini"
	case "dashscope":
		return "qwen"
	default:
		return providerID
	}
}

// resolveOmniLeg resolves the hosted omni leg for THIS call and, when
// admitted, populates kw's C-O2 omni_* fields (voice-omni-leg leaf
// 01/02, T2; owner of the R4 posture admission on the keys emit path).
//
// The omni model is a routable models.json5 entry: it resolves through
// the SAME provider-registry lookup the text lane uses
// (llm.ResolveModelRef over the daemon's providers config — leaf 04/02
// later supplies the per-employee config source that names the ref;
// until then an empty ref = no omni leg = cascade, the byte-identity
// golden default). Posture admission REUSES the C1 chain's predicate —
// llm.Posture.AllowsSensitive (posture.go:66) — with the posture.go:47
// fail-open default (unannotated ⇒ PosturePrivate ⇒ admitted); a
// non-sensitive turn admits every posture (postureFilter :114). A5/R10:
// this emit IS the leg-selection gate point — posture is evaluated once
// per call here, never per spoken turn.
//
// A posture skip zeroes ALL eight fields (the caller's kw starts zero,
// so a skip simply writes nothing) and logs exactly one INFO
// 'omni_leg_skipped_posture' (telemetry O2). Key material is never
// logged: omni_key_presence rides the stt/tts presence-boolean debug
// family (voice_keys.go:302 pattern).
//
// Resolution is fail-soft end to end: no registry config, a nil
// resolver, or an unresolvable ref all leave the cascade leg untouched
// — an unselected omni leg must never break the call.
func (w *VoiceWiring) resolveOmniLeg(ccid, employeeID, leg, turnText string, kw *keysWire) {
	// The per-employee omni MODEL config source (leaf 04/02): the
	// injectable omniModelRef seam, whose REAL default resolves
	// voice.OmniModelRef over the LIVE [voice] snapshot (employee_leg
	// row > global omni_provider/omni_model; "" = no omni leg =
	// cascade, byte-identical legacy). The seam stays injectable so
	// the committed posture gate arms its fixture registry without a
	// config file (orchestrator delta 2026-11-29).
	omniRef := ""
	if w.omniModelRef != nil {
		omniRef = w.omniModelRef(ccid, employeeID)
	} else {
		omniRef = voice.OmniModelRef(w.currentVoiceCfg(), employeeID)
	}
	if omniRef == "" {
		return
	}
	providers := w.providersConfig()
	if providers == nil {
		return
	}
	mc := llm.ResolveModelRef(omniRef, providers)
	if mc == nil {
		// H19b (bughunt 2026-12-11): an unresolvable ref was a SILENT
		// no-arm — an operator whose omni_provider named a row that
		// does not exist got cascade with zero diagnostics. One INFO
		// naming the ref (config material, never secret material).
		w.logger.Info("omni_leg_unresolved_model_ref",
			"ccid", ccid, "employee", employeeID, "omni_model_ref", omniRef)
		return
	}
	if !w.omniLegAdmitted(mc, turnText) {
		// One INFO per skipped leg (telemetry O2): rule NAMES only,
		// never matched text, and never key material (C4/T9 log
		// discipline). The cascade selectors above stay intact.
		w.logger.Info("omni_leg_skipped_posture",
			"ccid", ccid, "employee", employeeID,
			"omni_model", mc.ModelID, "posture", string(mc.DataPosture))
		return
	}
	// H19: the child's adapter registry keys are "gemini"/"qwen" —
	// the bundled rows are named "google"/"dashscope". Map the row id
	// to the adapter key when stamping (identity for rows already
	// named gemini/qwen). The broker secret stays <rowid>_api_key —
	// it names the registry row, NOT the mapped adapter (below).
	kw.OmniVendor = omniAdapterVendor(mc.ProviderID)
	kw.OmniModel = mc.ModelID
	kw.OmniBaseURL = mc.BaseURL
	// The per-call omni PROFILE (leaf 03/03 e2e finding): inject_mode /
	// voice / system_instruction ride the admitted leg through the SAME
	// ResolveOmni chain the talk loop's router knobs use — without them
	// the child's inject handler defaults an empty mode to paraphrase,
	// so a verbatim-configured call leaked append-turns into the hosted
	// session (S3 e2e evidence 2026-11-29).
	prof := voice.ResolveOmni(w.currentVoiceCfg(), employeeID)
	kw.OmniInjectMode = prof.InjectMode
	kw.OmniVoice = prof.Voice
	// M20 (bughunt 2026-12-11): the omni_system_instruction wire field
	// finally has a producer — row > global via ResolveOmni, stamped
	// ONLY on the admitted leg (the posture-skipped line stays
	// all-zero, the gate's assertOmniFieldsZero pin).
	kw.OmniSystemInstruction = prof.SystemInstruction
	// C-O10 (A6/A8): the resolved hosted raw-audio retention rides the
	// ADMITTED leg only (the posture-skipped line stays all-zero —
	// the gate pins omni_record_audio absent on a skipped leg). The
	// real call leg from the registry row selects the retention block
	// (M22: LegPhone hardcoded every call onto voice.hosted — a local
	// leg's omni-adjacent retention read the wrong global block); the
	// AGENT.md frontmatter lane does not exist (filed-deferred — the
	// parser never grew a voice_audio_retention key), so the
	// employee_leg row and the leg's global block are the whole chain.
	kw.OmniRecordAudio = voice.ResolveAudioRetention(
		w.currentVoiceCfg(), employeeID, leg, "")
	// H13 producer half (C-O7): stamp the employee's constitution-
	// filtered tool declarations onto the ADMITTED leg. The filter is
	// the SAME allowlist the text lane enforces (employeeVisibleTools
	// over the omniTools registry — the template loop's set the
	// per-session clones draw from); a forbidden tool can never be
	// declared vendor-side (SEC). Resolution is fail-soft: a nil seam
	// (hand-built test wirings), an unresolvable definition, or an
	// empty visible set all leave omni_tools ABSENT (the leg runs
	// toolless, byte-identical to the pre-H13 shape) — never a
	// broader-than-constitution declaration. Deterministic wire order:
	// sorted by name (the client.go tools wire-order precedent).
	if w.omniTools != nil && w.omniEmployeeDef != nil {
		// stopCtx is nil on hand-built wirings armed before Start (the
		// loopContext posture): fall to Background — the lookup budget
		// below still bounds the wait.
		parent := w.loopContext(ccid)
		defCtx, defCancel := context.WithTimeout(parent, omniToolsResolveBudget)
		def, defErr := w.omniEmployeeDef.GetEmployee(defCtx, employeeID)
		defCancel()
		if defErr != nil || def == nil {
			w.logger.Info("omni_leg_tools_unresolved_definition",
				"ccid", ccid, "employee", employeeID)
		} else if visible := employeeVisibleTools(w.omniTools, &def.Constitution); visible != nil {
			defs := visible.GetDefinitions()
			sort.Slice(defs, func(i, j int) bool {
				return defs[i].Function.Name < defs[j].Function.Name
			})
			kw.OmniTools = omniToolDeclsWire(defs)
		}
	}
	// The key rides ONLY the admitted leg — never the skipped one
	// (R4: a posture-skipped omni leg must emit NO key material).
	if w.broker != nil {
		kw.OmniKey = w.voiceSecret(mc.ProviderID + "_api_key")
	}
}

// omniLegAdmitted is the R4 predicate: the hosted leg may be dialed for
// a SENSITIVE turn only when the resolved model's posture is cleared
// (llm.PosturePrivate). turnText is the setup frame's prompt text — the
// SAME signal the text lane's postureFilter consults (scanner rule names
// over the turn text; never a hand-set boolean). An empty/unscannable
// turn is NOT sensitive (fail-open, posture.go:115): the posture.go:47
// no-annotation default (all-Private) is inherited via ParsePosture
// inside ResolveModelRef — never a second default invented here.
func (w *VoiceWiring) omniLegAdmitted(mc *llm.ModelConfig, turnText string) bool {
	if mc == nil {
		return false
	}
	if mc.DataPosture.AllowsSensitive() {
		return true // cleared: admitted for every turn
	}
	// Non-cleared posture: admit ONLY a non-sensitive turn (postureFilter
	// :114 semantics — public_only must not swallow ordinary turns). The
	// scanner is the SAME detector the text lane consults
	// (*security.SecretScanner — components.go:1794 arms the identical
	// instance onto the resolver; the concrete type satisfies the
	// internal/llm.SecretScanner seam structurally).
	rules := w.omniScanner().Scan(turnText)
	return len(rules) == 0
}

// omniScanner returns the injected R4 turn-text detector or the same
// fresh-detector default the production path used before the seam existed
// (nil seam = production-identical behavior).
func (w *VoiceWiring) omniScanner() interface {
	Scan(text string) []string
} {
	if w.omniSensitiveScanner != nil {
		return w.omniSensitiveScanner
	}
	return security.NewSecretScanner()
}

// providersConfig loads the daemon's provider registry the same way the
// text lane resolves model refs (llm.LoadProvidersConfigDefault: bundled
// config/models.json5 + the MEEPT_HOME user overlay). nil/error = no
// registry = no omni leg (cascade). Per-call I/O is acceptable here: the
// keys line is emitted once per call, off the audio path.
func (w *VoiceWiring) providersConfig() *llm.ProvidersConfig {
	if w.omniProvidersConfig != nil {
		return w.omniProvidersConfig()
	}
	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		w.logger.Debug("voice wiring: providers registry unavailable; omni leg unresolved",
			"err", err)
		return nil
	}
	return cfg
}

// omniDebugPresence REMOVED (orchestrator review, U1000): the debug
// presence line at sendKeysFrame already inlines omni_key_present in the
// same redaction posture — a second helper was an unwired duplicate.
