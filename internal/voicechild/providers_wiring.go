package voicechild

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ProviderConfig selects and shapes a vendor adapter for one call (C2).
// It is carried to the factories on the C1 keys frame: one keys line
// fully determines which adapters construct and where they point.
//
// This struct is canonical in voicechild (the factories live here and
// providers imports voicechild for the interfaces - an import in the
// other direction would cycle); internal/voicechild/providers re-exports
// it as a type alias, so the C2 shape is identical on both sides.
type ProviderConfig struct {
	Vendor     string // "deepgram" (STT) | "openai" | "qwen3" (TTS)
	Model      string // empty = vendor default
	BaseURL    string // empty = vendor default (openai: api.openai.com; qwen3: required)
	Voice      string // TTS voice name; empty = vendor default
	SampleRate int    // negotiated rate (s16le mono PCM)
	Language   string // BCP-47 tag; empty = vendor default
	// DeepgramEndpointMs > 0 enables the authoritative speech_final /
	// UtteranceEnd fast-dispatch path (contract C1, feature F4). 0 keeps
	// the legacy fixed-timer endpointing byte-identical.
	DeepgramEndpointMs int
	// WhisperServerAddr, when non-empty, selects the persistent whisper.cpp
	// server transport (no per-utterance subprocess). Empty = the legacy
	// byte-identical exec path. Additive/opt-in (contract C1, feature F2).
	WhisperServerAddr string
	// Qwen3ChunkSize overrides the qwen3 pcm-stream chunk_size; 0 => the
	// default qwen3PCMChunkSize (4, byte-identical legacy). Positive wins.
	Qwen3ChunkSize int
	// Vocabulary primes critical entities on the STT request (contract C1,
	// feature F5). nil/empty keeps both wire requests BYTE-IDENTICAL to
	// legacy (R4); non-empty adds Deepgram keyterm params and a Whisper
	// --prompt initial prompt. Additive/opt-in.
	Vocabulary []string
	// ---- rumble streaming/kwargs (plan 20261119, contract C2) ----
	// All ADDITIVE/OPTIONAL: empty/nil = byte-identical legacy behavior.
	// ChatTemplateLanguage is a language NAME ("English"), not a BCP-47
	// code, and is passed verbatim to chat_template_kwargs.language.
	ChatTemplateLanguage string
	// The three bools are pointers so nil means "omit this key" (the
	// server default then applies): digits defaults true, filler false,
	// verbatim true on the Rumble model card.
	ChatTemplateDigits   *bool
	ChatTemplateFiller   *bool
	ChatTemplateVerbatim *bool
	// PartialIntervalMs > 0 wraps the base STT provider in the
	// pseudo-stream decorator (leaf 02); 0 = legacy (no decorator).
	PartialIntervalMs int
}

// STTFactory builds the STT adapter for one call from the call's provider
// config (C1 keys frame; C3 signature) and its key. cmd/meept-voice
// injects the real adapter constructors (dispatching on cfg.Vendor, so
// this package stays free of the providers import - providers imports
// voicechild for the interfaces); tests inject fakes. A non-nil error
// fails the call with a named error; the child and other calls stay up.
type STTFactory func(cfg ProviderConfig, key string) (STTProvider, error)

// TTSFactory mirrors STTFactory for the TTS side.
type TTSFactory func(cfg ProviderConfig, key string) (TTSProvider, error)

// constructProviders builds the pipeline's provider pair from the stored
// keys and config using the child's factories. Missing key material
// surfaces as the factory's named error (providers.ErrMissingSTTKey et al
// wrapped); nothing here logs key content. The negotiated sample rate
// rides the config (C3): the setup frame's rate is applied here, after
// applyKeys stored the wire fields.
func (c *Child) constructProviders(p *pipeline) error {
	c.mu.Lock()
	sttFactory, ttsFactory := c.sttFactory, c.ttsFactory
	c.mu.Unlock()

	p.playMu.Lock()
	sttKey, ttsKey := p.sttKey, p.ttsKey
	sttCfg, ttsCfg := p.sttCfg, p.ttsCfg
	// Clone association (voice-clone-ensure leaf 02): snapshotted under
	// the same playMu read as the configs.
	cloneWAV, cloneRef := p.cloneWAV, p.cloneRefText
	p.playMu.Unlock()
	sttCfg.SampleRate = p.sampleRt
	ttsCfg.SampleRate = p.sampleRt

	if sttFactory != nil {
		stt, err := sttFactory(sttCfg, sttKey)
		if err != nil {
			return fmt.Errorf("voicechild: stt provider for call %s: %w", p.ccid, err)
		}
		p.playMu.Lock()
		p.stt = stt
		p.playMu.Unlock()
	}
	if ttsFactory != nil {
		tts, err := ttsFactory(ttsCfg, ttsKey)
		if err != nil {
			return fmt.Errorf("voicechild: tts provider for call %s: %w", p.ccid, err)
		}
		// voice-clone-ensure hook (leaf 02, C3): runs on the freshly
		// constructed adapter BEFORE p.tts is installed. Every synth
		// path reads p.tts (ttsProvider under playMu — a nil/blank
		// install means NO real Speak can start), and the STT transcript
		// lane (startTranscripts) runs only after constructProviders
		// returns in handleKeys, so the hook strictly precedes the
		// first synthesis ("at agent launch", R2).
		//
		// Failure posture: false => blank the voice on both the stored
		// and the factory config (engine server default) and rebuild the
		// adapter — the concrete adapters snapshot Voice at construction
		// (tts_openai.go:211), so blanking alone would not bind. The
		// call NEVER fails here (master, frozen).
		if !EnsureHook(p.ctx, tts, ttsCfg, cloneWAV, cloneRef, c.logger) && ttsCfg.Voice != "" {
			ttsCfg.Voice = ""
			p.playMu.Lock()
			p.ttsCfg.Voice = ""
			p.playMu.Unlock()
			tts, err = ttsFactory(ttsCfg, ttsKey)
			if err != nil {
				return fmt.Errorf("voicechild: tts provider rebuild for call %s: %w", p.ccid, err)
			}
		}
		p.playMu.Lock()
		p.tts = tts
		p.playMu.Unlock()
	}
	return nil
}

// keysWire is the daemon->child keys frame exactly as the C1 contract
// specifies it: the two key fields plus the OPTIONAL vendor/model/
// base_url/voice selectors (absent = ""; old daemons that send only the
// keys keep working - C1/D4 compatibility). The shared voiceframe.Frame
// deliberately carries no key fields (the daemon side never handles key
// material), so the child decodes the raw line here; KeysFrame's
// String/LogValue redaction governs everything this value touches
// afterwards.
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
	// TurnConfirmMs is a pointer so the child can tell an ABSENT
	// selector (old daemon line -> the aggregation default,
	// defaultTurnConfirmMs) from an explicit 0 (operator chose legacy
	// per-final dispatch). A negative value clamps to 0 at decode.
	TurnConfirmMs *int `json:"turn_confirm_ms"`
	// MinTurnWords is the voice-microfrag short-final gate selector.
	// Unlike turn_confirm_ms its ABSENT state is the DISABLED default
	// (0), the same as an explicit 0 — the gate only does something at
	// N >= 1, so absent/explicit-0 collapse to legacy behavior and a
	// pointer is the honest wire shape for "default = zero value". A
	// negative value clamps to 0.
	MinTurnWords *int `json:"min_turn_words"`
	// CallerHotMs is the ADDITIVE optional caller-hot evidence-hold
	// selector (branch 01 CT3). Absent on an old daemon line = 0 = gate
	// OFF (today's bytes); negative clamps to 0 at decode.
	CallerHotMs int `json:"caller_hot_ms"`
	// ---- voice-peragent leaf 01: short-final gate improvements ----
	// All ADDITIVE optional keys: an old daemon line omits them and
	// the gate stays exactly its pre-leaf shape (no exemptions; energy
	// off; decay off; reply window = defaultReplyExemptS). The current
	// daemon always sends the effective resolved exemption set.
	ExemptPhrases  []string `json:"exempt_phrases"`
	EnergyGate     *bool    `json:"energy_gate,omitempty"`
	MinRMS         *int     `json:"min_rms,omitempty"`
	FragmentDecayS *int     `json:"fragment_decay_s,omitempty"`
	ReplyExemptS   *int     `json:"reply_exempt_s,omitempty"`
	// TTSRefHash (leaf 03, filler clips, ADDITIVE optional): the
	// hex(sha256) of the clone reference audio for the configured TTS
	// voice ("" = non-clone / old daemon). Together with the vendor/
	// model/voice selectors it is the Contract C1 identity input the
	// daemon planner hashed the clip keys with; the child stores it
	// decoded on the pipeline (p.ttsRefHash) for the byte-equality
	// contract test between the two key computations.
	TTSRefHash string `json:"tts_ref_hash"`
	// ---- voice TTS/STT optimization selectors (20261118, contract C1) ----
	// All ADDITIVE/OPTIONAL: absent on an old daemon line decodes as the
	// zero value (= legacy behavior). The daemon sends them omitempty,
	// so a zero-value frame never carries these keys on the wire.
	SmartTurnMode       int      `json:"smart_turn_mode"`
	WhisperServerAddr   string   `json:"whisper_server_addr"`
	DeepgramEndpointMs  int      `json:"deepgram_endpoint_ms"`
	Vocabulary          []string `json:"vocabulary"`
	Qwen3ChunkSize      int      `json:"qwen3_chunk_size"`
	ClipPrewarmDelayMs  int      `json:"clip_prewarm_delay_ms"`
	ContextWarmWindowMs int      `json:"context_warm_window_ms"`
	// ---- rumble streaming/kwargs selectors (C4, ADDITIVE + OMITEMPTY) ----
	// Absent on an old daemon line decodes as zero/nil = legacy.
	ChatTemplateLanguage string `json:"chat_template_language,omitempty"`
	ChatTemplateDigits   *bool  `json:"chat_template_digits,omitempty"`
	ChatTemplateFiller   *bool  `json:"chat_template_filler,omitempty"`
	ChatTemplateVerbatim *bool  `json:"chat_template_verbatim,omitempty"`
	STTPartialMs         *int   `json:"stt_partial_ms,omitempty"`
	// ---- hosted omni leg selectors (voice-omni-leg C-O2, ADDITIVE +
	// OMITEMPTY, A8) ----
	// All eight mirror internal/daemon/voice_keys.go keysWire Omni* tags
	// BYTE-EXACT; absent on an old daemon line decodes zero = the cascade
	// leg (O1 byte-identity). OmniKey rides the SAME key-material pattern
	// as stt_key/tts_key (A2); KeysFrame String/LogValue redact it.
	OmniKey               string `json:"omni_key,omitempty"`
	OmniVendor            string `json:"omni_vendor,omitempty"`
	OmniModel             string `json:"omni_model,omitempty"`
	OmniBaseURL           string `json:"omni_base_url,omitempty"`
	OmniVoice             string `json:"omni_voice,omitempty"`
	OmniInjectMode        string `json:"omni_inject_mode,omitempty"`
	OmniSystemInstruction string `json:"omni_system_instruction,omitempty"`
	OmniRecordAudio       bool   `json:"omni_record_audio,omitempty"`
	// ---- local haru leg selectors (plan 20261129-haru-voice-leg CH2,
	// ADDITIVE + OMITEMPTY) ----
	// All six mirror the daemon keysWire haru_* tags BYTE-EXACT; absent
	// on an old daemon line decodes zero = the cascade leg (the O1
	// byte-identity posture, the omni block above). Mirrored on
	// KeysFrame with the same tags (keys.go, landed by leaf 01); the
	// carry-forward rides the handleKeysFrame decode seam.
	HaruAddr     string `json:"haru_addr,omitempty"`
	HaruVoiceRef string `json:"haru_voice_ref,omitempty"`
	HaruCard     string `json:"haru_card,omitempty"`
	// HaruTemperature/HaruMaxDuckFrames need a FLEX decode: the wire
	// carries them as NUMBERS (the CH2 contract, the daemon emitter,
	// and the leaf-01 round-trip pin) while the e2e gate fixture
	// (haruKeysLine) quotes them as STRINGS. encoding/json rejects
	// either cross-shape for a fixed-type field, so the decode rides a
	// custom UnmarshalJSON on keysWire's haru block instead of a
	// pointer field. The KeysFrame contract fields stay float64/int.
	HaruTemperature   float64 `json:"haru_temperature,omitempty"`
	HaruMaxDuckFrames int     `json:"haru_max_duck_frames,omitempty"`
	HaruInjectMode    string  `json:"haru_inject_mode,omitempty"`
	// ---- opening prewarm selectors (plan 20261130-voice-opening-prewarm,
	// Contract CP6, ADDITIVE + OMITEMPTY) ----
	// Mirror the KeysFrame tags BYTE-EXACT; absent on a live-call line or
	// an old daemon's line = zero = no sweep, "" class = ClassKeyed.
	ClipClass         string `json:"clip_class,omitempty"`
	ClipSweepMaxKeyed int    `json:"clip_sweep_max_keyed,omitempty"`
	ClipSweepTTLMin   int    `json:"clip_sweep_ttl_min,omitempty"`
	// OpeningArmed (issue #215, ADDITIVE + OMITEMPTY): true = this
	// call's talk loop runs the opening-branch lane (voice.opening
	// enabled for the employee), so the child exempts the greeting —
	// the FIRST scripted say of the call — from the echo window: the
	// affirmative the branch waits for ("Yeah, I'm here.") must survive
	// the echo guard even when the greeting echoes it. Absent on an old
	// daemon line or a lane-off call = false = today's bytes exactly.
	OpeningArmed bool `json:"opening_armed,omitempty"`
	// ---- voice-clone-ensure leaf 02 (C3): clone-source association
	// (ADDITIVE + OMITEMPTY) ----
	// Mirror the daemon keysWire Clone* tags BYTE-EXACT; absent on an
	// old daemon's line or a preset/non-clone voice = "" = the ensure
	// hook (clone.go) skips and the call is byte-identical to legacy.
	CloneWAV     string `json:"clone_wav,omitempty"`
	CloneRefText string `json:"clone_ref,omitempty"`
	// OmniTools is the H13 tools-declaration selector (ADDITIVE +
	// OMITEMPTY, the OmniVendor block shape): the daemon's decoded
	// per-employee tool declarations ride as [{name, description,
	// schema}]. Absent on an old daemon's line (or a posture-skipped
	// leg) = nil = the leg runs toolless — byte-identical to the
	// pre-H13 shape. Mirrors the child KeysFrame OmniTools tag
	// BYTE-EXACT (keys.go); consumed by startOmniLeg BEFORE Connect.
	OmniTools []OmniToolDecl `json:"omni_tools,omitempty"`
}

// handleKeysFrame decodes one raw keys line into the redacting KeysFrame
// and applies it.
func (c *Child) handleKeysFrame(line string) error {
	var w keysWire
	if err := json.Unmarshal([]byte(line), &w); err != nil {
		return fmt.Errorf("voicechild: decode keys frame: %w", err)
	}
	k := keysFrameFromWire(w)
	// Prewarm identity (CP6, identity-scoped per bughunt 2026-11-30
	// P2-H3): only a PREWARM-prefixed keys line is stashed, keyed by its
	// OWN call id — the daemon stamps the SAME "prewarm:<employee>" id on
	// the keys line and on its clip_render frames, so each render resolves
	// exactly the identity it was requested for. A live call's keys line
	// is never stashed (setPrewarmKeys refuses non-prewarm ids), so no
	// render can ever inherit a foreign identity from the shared
	// connection.
	c.setPrewarmKeys(k)
	return c.handleKeys(k)
}

// keysFrameFromWire maps the decoded wire shape onto the redacting
// KeysFrame, applying the absent-value defaults/clamps each selector's
// contract pins.
func keysFrameFromWire(w keysWire) KeysFrame {
	// Absent turn_confirm_ms (old daemon line) = the aggregation
	// default; explicit 0 = legacy per-final dispatch; negative clamps
	// to legacy (the config load boundary clamps too — belt and braces
	// on a wire value).
	turnConfirmMs := defaultTurnConfirmMs
	if w.TurnConfirmMs != nil {
		turnConfirmMs = max(*w.TurnConfirmMs, 0)
	}
	// Absent min_turn_words (old daemon line) = 0 = gate disabled
	// (legacy behavior); explicit 0 the same; negative clamps to 0 —
	// the config load boundary clamps too (belt and braces on a wire
	// value).
	minTurnWords := 0
	if w.MinTurnWords != nil {
		minTurnWords = max(*w.MinTurnWords, 0)
	}
	// Gate improvements (voice-peragent leaf 01). Absent-on-wire
	// (old daemon) lands on the gate's today-shape defaults: nil
	// exemptions (the gate then falls back to the shipped default
	// set), energy off, decay off, reply window = defaultReplyExemptS.
	// Negatives clamp to the disabled value on every numeric field.
	exemptPhrases := w.ExemptPhrases
	energyGate := false
	if w.EnergyGate != nil {
		energyGate = *w.EnergyGate
	}
	minRMS := 0
	if w.MinRMS != nil && *w.MinRMS > 0 {
		minRMS = *w.MinRMS
	}
	fragmentDecayS := 0
	if w.FragmentDecayS != nil && *w.FragmentDecayS > 0 {
		fragmentDecayS = *w.FragmentDecayS
	}
	replyExemptS := defaultReplyExemptS
	if w.ReplyExemptS != nil {
		replyExemptS = max(*w.ReplyExemptS, 0)
	}
	return KeysFrame{
		CallID:        w.CallID,
		STTKey:        w.STTKey,
		TTSKey:        w.TTSKey,
		STTVendor:     w.STTVendor,
		STTModel:      w.STTModel,
		STTBaseURL:    w.STTBaseURL,
		TTSVendor:     w.TTSVendor,
		TTSModel:      w.TTSModel,
		TTSBaseURL:    w.TTSBaseURL,
		TTSVoice:      w.TTSVoice,
		TurnConfirmMs: turnConfirmMs,
		// Caller-hot evidence hold: absent-on-wire = 0 = gate OFF
		// (today's bytes); clamp a negative wire value to 0 (belt and
		// braces, the config boundary clamps too).
		CallerHotMs:    max(w.CallerHotMs, 0),
		MinTurnWords:   minTurnWords,
		ExemptPhrases:  exemptPhrases,
		EnergyGate:     energyGate,
		MinRMS:         minRMS,
		FragmentDecayS: fragmentDecayS,
		ReplyExemptS:   replyExemptS,
		TTSRefHash:     w.TTSRefHash,
		// TTS/STT optimization selectors: absent-on-wire decodes as the
		// zero value, which is every knob's legacy behavior.
		SmartTurnMode:       w.SmartTurnMode,
		WhisperServerAddr:   w.WhisperServerAddr,
		DeepgramEndpointMs:  w.DeepgramEndpointMs,
		Vocabulary:          w.Vocabulary,
		Qwen3ChunkSize:      w.Qwen3ChunkSize,
		ClipPrewarmDelayMs:  w.ClipPrewarmDelayMs,
		ContextWarmWindowMs: w.ContextWarmWindowMs,
		// Rumble streaming/kwargs selectors: absent-on-wire = zero/nil.
		ChatTemplateLanguage: w.ChatTemplateLanguage,
		ChatTemplateDigits:   w.ChatTemplateDigits,
		ChatTemplateFiller:   w.ChatTemplateFiller,
		ChatTemplateVerbatim: w.ChatTemplateVerbatim,
		STTPartialMs:         w.STTPartialMs,
		// Omni leg selectors (C-O2): absent-on-wire = zero = cascade leg
		// (O1). The leg-strategy switch (omni_leg.go) consumes these off
		// the applied frame at the keys hook.
		OmniKey:               w.OmniKey,
		OmniVendor:            w.OmniVendor,
		OmniModel:             w.OmniModel,
		OmniBaseURL:           w.OmniBaseURL,
		OmniVoice:             w.OmniVoice,
		OmniInjectMode:        w.OmniInjectMode,
		OmniSystemInstruction: w.OmniSystemInstruction,
		OmniRecordAudio:       w.OmniRecordAudio,
		// Haru leg selectors (CH2): absent-on-wire = zero = cascade leg.
		// The leg switch (haru_leg.go, leaf 04) consumes HaruAddr off
		// the applied frame at the keys hook; resolution is child-side.
		HaruAddr:          w.HaruAddr,
		HaruVoiceRef:      w.HaruVoiceRef,
		HaruCard:          w.HaruCard,
		HaruTemperature:   w.HaruTemperature,
		HaruMaxDuckFrames: w.HaruMaxDuckFrames,
		HaruInjectMode:    w.HaruInjectMode,
		// Opening prewarm selectors (CP6): absent-on-wire = zero = no
		// sweep, and the "" class resolves to ClassKeyed at render time.
		// Clamp a negative wire value to 0 (belt and braces, the store's
		// zero-value defaults then apply).
		//
		// SENTINEL NOTE (bughunt 2026-11-30 P2-M2): 0 here is the
		// "absent/unconfigured" sentinel, NOT "keep zero keyed clips" —
		// the sweeper resolves 0 to its 500 default, so an operator's
		// max_keyed: 0 currently cannot express "never keep keyed
		// clips". That resolution lives in clipstore.Sweep (W1's seam),
		// not here; if 0-as-off is ever wired, this decode stays
		// pass-through and only the sweeper's sentinel changes.
		ClipClass:         w.ClipClass,
		ClipSweepMaxKeyed: max(w.ClipSweepMaxKeyed, 0),
		ClipSweepTTLMin:   max(w.ClipSweepTTLMin, 0),
		// OpeningArmed (issue #215): plain bool, absent-on-wire = false
		// = today's window exactly.
		OpeningArmed: w.OpeningArmed,
		// Clone-source association (voice-clone-ensure leaf 02, C3):
		// absent-on-wire (old daemon / preset voice) = "" = the hook
		// skips and the call is byte-identical to legacy.
		CloneWAV:     w.CloneWAV,
		CloneRefText: w.CloneRefText,
		// H13 tools declarations: absent-on-wire = nil = the leg runs
		// toolless (the pre-H13 shape). The element shape decodes
		// verbatim; the leg caller asserts the SetToolDecls capability
		// off the applied frame BEFORE Connect.
		OmniTools: w.OmniTools,
	}
}

// UnmarshalJSON decodes the keys line with a FLEX shape for the two
// numeric haru selectors: the CH2 contract and the daemon emitter send
// NUMBERS, while the committed e2e gate fixture (haruKeysLine) quotes
// them as STRINGS. encoding/json rejects either cross-shape on a
// fixed-type field, so the raw line is normalized first: the two
// quoted values are unquoted in place, then the plain decode runs.
// Absent selectors stay zero (their defaults apply at the attach site).
func (w *keysWire) UnmarshalJSON(data []byte) error {
	type alias keysWire
	flexed := normalizeHaruFlexSelectors(data)
	return json.Unmarshal(flexed, (*alias)(w))
}

// normalizeHaruFlexSelectors rewrites `"haru_temperature":"0.6"` and
// `"haru_max_duck_frames":"130"` (quoted) to their bare-number shapes.
// A garbage value decodes as its zero (the default) rather than failing
// the whole frame — the attach site's defaults cover it. Only the two
// flex keys are touched; the rest of the line is byte-identical.
func normalizeHaruFlexSelectors(data []byte) []byte {
	s := string(data)
	for _, key := range []string{"haru_temperature", "haru_max_duck_frames"} {
		quoted := `"` + key + `":"`
		idx := strings.Index(s, quoted)
		if idx < 0 {
			continue // number form (or absent): untouched
		}
		start := idx + len(quoted)
		end := strings.Index(s[start:], `"`)
		if end < 0 {
			continue // malformed: leave it, the decode errors with its own message
		}
		raw := s[start : start+end]
		var replacement string
		if key == "haru_temperature" {
			if f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
				replacement = strconv.FormatFloat(f, 'g', -1, 64)
			}
		} else if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
			replacement = strconv.Itoa(n)
		}
		if replacement != "" {
			s = s[:idx] + `"` + key + `":` + replacement + s[start+end+1:]
		}
	}
	return []byte(s)
}

// handleKeys routes a C1 keys frame: keys are stored on the pipeline
// (memory only, redaction intact per leaf 07) and the providers are
// constructed from them. An unknown call is logged and dropped, not an
// error; a construction failure (missing key) fails the call by tearing
// down only that pipeline.
func (c *Child) handleKeys(k KeysFrame) error {
	p, ok := c.getPipeline(k.CallID)
	if !ok {
		// A prewarm connection's keys line carries the reserved
		// prewarm call id (CP6) and by design has NO pipeline: the
		// identity was already stashed by handleKeysFrame for the
		// render lane. Warn only for a genuinely unknown call
		// (issue #210: one spurious WARN per prewarm-fired call).
		if !strings.HasPrefix(k.CallID, PrewarmCallIDPrefix) {
			c.logger.Warn("voicechild: keys for unknown call", "call_id", k.CallID)
		}
		return nil
	}
	p.applyKeys(k)
	if p.omniSelected() {
		// Hosted omni leg (C-O2): the strategy switch owns construction —
		// the cascade providers and the STT transcript session are NEVER
		// dialed (the hosted session owns transcription).
		if err := p.omniStart(k); err != nil {
			c.logger.Warn("voicechild: omni leg unavailable; falling back to cascade",
				"err", err, "call_id", k.CallID)
			// H1 (bughunt 2026-12-11): the fallback must CLEAR the
			// applied omni selectors, not just construct the cascade
			// providers — otherwise omniSelected() stays true, the mic
			// pump's pcmCh `continue` starves the STT lane (deaf), and
			// omniHandleInject WARN-drops every director reply (mute).
			// degradeToCascade is the ONE shared path (the M25 mid-call
			// death uses it too): selectors cleared, open stream retired
			// without a phantom played edge, providers constructed,
			// transcripts started. A construction failure keeps the
			// today's call-fail shape (tear down only this pipeline).
			if derr := p.degradeToCascade(c, "start failed"); derr != nil {
				c.logger.Error("voicechild: provider construction failed", "err", derr, "call_id", k.CallID)
				// Fail the call, not the child: tear down only this pipeline.
				c.dropPipeline(k.CallID)
				p.close(context.Background())
				return nil
			}
			c.logger.Info("voicechild: providers constructed", "call_id", k.CallID)
		}
		return nil
	}
	// Haru leg switch (CH5, leaf 04 T1): a keys frame with a non-empty
	// haru_addr attaches the duplex leg ON TOP of the cascade (the
	// cascade stays authoritative). haruAttach degrades to cascade with
	// a WARN on every failure mode; no-haru frames are byte-identical
	// (O1). The call precedes constructProviders/startTranscripts below,
	// but the attach itself is ASYNC (bughunt 2026-11-30 H4): it only
	// validates + spawns a goroutine and returns immediately, so the
	// providers and the STT transcript lane below come up while the
	// engine loads, and the cascade owns content dispatch until the leg
	// is installed (every entry point no-ops on a nil leg pointer).
	if k.HaruAddr != "" {
		p.haruAttach(k)
	}
	if err := c.constructProviders(p); err != nil {
		c.logger.Error("voicechild: provider construction failed", "err", err, "call_id", k.CallID)
		// Fail the call, not the child: tear down only this pipeline.
		c.dropPipeline(k.CallID)
		p.close(context.Background())
		return nil
	}
	c.logger.Info("voicechild: providers constructed", "call_id", k.CallID)
	// Leaf 05 hook: if setup/start ran before keys (the normal daemon
	// order), the transcript session was still unbound - start it now that
	// the real provider exists. The once-guard makes this a no-op when
	// keys arrived first (start already bound it).
	p.startTranscripts()
	return nil
}
