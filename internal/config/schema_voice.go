package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
)

// STTConfig holds configuration for speech-to-text transcription.
type STTConfig struct {
	Enabled   bool            `json:"enabled"       toml:"enabled"`
	Engine    string          `json:"engine"        toml:"engine"`
	Language  string          `json:"language"      toml:"language"`
	AutoSend  bool            `json:"auto_send"     toml:"auto_send"`
	Whisper   WhisperConfig   `json:"whisper"       toml:"whisper"`
	Parakeet  ParakeetConfig  `json:"parakeet"      toml:"parakeet"`
	Native    NativeConfig    `json:"native"        toml:"native"`
	Recording RecordingConfig `json:"recording"     toml:"recording"`
}

// WhisperConfig holds whisper.cpp engine settings.
type WhisperConfig struct {
	BinPath   string `json:"bin_path"   toml:"bin_path"`
	ModelPath string `json:"model_path" toml:"model_path"`
	Threads   int    `json:"threads"    toml:"threads"`
}

// ParakeetConfig holds parakeet.cpp engine settings.
type ParakeetConfig struct {
	BinPath   string `json:"bin_path"   toml:"bin_path"`
	ModelPath string `json:"model_path" toml:"model_path"`
}

// NativeConfig holds native (OS-level) speech recognition settings.
type NativeConfig struct {
	// macOS Speech framework / Windows SAPI - no extra config needed.
}

// RecordingConfig holds audio recording settings for STT.
type RecordingConfig struct {
	RecorderBin string `json:"recorder_bin" toml:"recorder_bin"`
	SampleRate  int    `json:"sample_rate"  toml:"sample_rate"`
	Channels    int    `json:"channels"     toml:"channels"`
	Format      string `json:"format"       toml:"format"`
}

// PTYConfig holds pseudo-terminal streaming settings.
type PTYConfig struct {
	Enabled         bool   `json:"enabled"          toml:"enabled"`
	MaxSessions     int    `json:"max_sessions"     toml:"max_sessions"`
	MaxTerminalRows int    `json:"max_terminal_rows" toml:"max_terminal_rows"`
	MaxTerminalCols int    `json:"max_terminal_cols" toml:"max_terminal_cols"`
	SocketPath      string `json:"socket_path"      toml:"socket_path"`
	TLSEnabled      bool   `json:"tls_enabled"      toml:"tls_enabled"`
}

// TTSConfig holds text-to-speech settings for client-side speech synthesis.
type TTSConfig struct {
	Enabled   bool   `json:"enabled"   toml:"enabled"`
	Engine    string `json:"engine"    toml:"engine"` // "piper" | "platform"
	Voice     string `json:"voice"     toml:"voice"`  // voice identifier e.g. "danny-medium"
	VoicePath string `json:"voice_path" toml:"voice_path"`

	// Piper-specific settings
	Piper PiperTTSConfig `json:"piper"    toml:"piper"`

	// Playback settings
	Playback TTSPlaybackConfig `json:"playback" toml:"playback"`

	// Behavior settings
	Behavior TTSBehaviorConfig `json:"behavior" toml:"behavior"`
}

// VoiceRumbleRuntimeConfig is the [voice.rumble_runtime] block: frozen
// coexistence knobs for a LEGACY, operator-run vLLM Rumble server, plus the
// source of the derived default STT dial URL. The daemon NEVER spawns this
// sidecar: plan 20261118-rumble-stt-provider leaf 02 T2 is SUPERSEDED by the
// native WS adapter (plan 20261119-rumble-native-streaming) - the live
// server is FastAPI + transformers, and vLLM cannot serve the native
// streaming route for this checkpoint. The GPU memory fraction stays
// EXPLICIT (safe range 0.20-0.25) for operators who run vLLM manually
// beside qwen3-tts on one RTX 3060; vLLM's 0.92 default is unsafe there.
// The block's live consumer is BaseURL(): when the resolved STT vendor is
// "rumble" and voice.stt_base_url is empty, the daemon keys frame derives
// the dial URL from EndpointKey (internal/daemon/rumble_wiring.go).
type VoiceRumbleRuntimeConfig struct {
	GPUMemoryUtilization float64 `json:"gpu_memory_utilization" toml:"gpu_memory_utilization"`
	MaxModelLen          int     `json:"max_model_len"          toml:"max_model_len"`
	EndpointKey          string  `json:"endpoint_key"           toml:"endpoint_key"`
	HealthPath           string  `json:"health_path"            toml:"health_path"`
	AutoStopOnExit       bool    `json:"auto_stop_on_exit"      toml:"auto_stop_on_exit"`
}

// RumbleLoopbackAddr is the frozen loopback host:port of the legacy Rumble
// STT server. ONE source of truth for the default endpoint key and the
// BaseURL fallback below (the former daemon-side copy of these defaults
// was deleted as dead code when leaf 02 T2 was superseded).
//
// PORT COLLISION (issue #207): 8091 is inside the range a co-resident
// haru duplex engine could pick. The haru leg now defaults base_port to
// 8100 and remaps 8091 at pool construction, so the collision is
// resolved haru-side; this constant stays frozen because the endpoint
// key ("rumble:"+addr) is persisted identity — moving it is a config
// migration wave, not an in-place edit.
const RumbleLoopbackAddr = "127.0.0.1:8091"

// DefaultVoiceRumbleRuntimeConfig returns the frozen safe coexistence defaults
// used by the commented [voice.rumble_runtime] template block.
func DefaultVoiceRumbleRuntimeConfig() VoiceRumbleRuntimeConfig {
	return VoiceRumbleRuntimeConfig{
		GPUMemoryUtilization: RumbleGPUMemoryUtilizationDefault,
		MaxModelLen:          4096,
		EndpointKey:          "rumble:" + RumbleLoopbackAddr,
		HealthPath:           "/health",
		AutoStopOnExit:       true,
	}
}

// BaseURL returns the STT dial URL derived from this block: the address
// half of EndpointKey ("rumble:<host>:<port>") over http. A zero-value or
// malformed block falls back to the frozen loopback default, so a config
// that omits rumble_runtime entirely still derives a usable URL. This is
// the production reader of the block's endpoint identity; the daemon
// never spawns a process from it (leaf 02 T2 SUPERSEDED, see the type
// comment). An explicit voice.stt_base_url always wins over this value.
func (r VoiceRumbleRuntimeConfig) BaseURL() string {
	key := r.EndpointKey
	if key == "" {
		key = "rumble:" + RumbleLoopbackAddr
	}
	// Key shape "<runtime>:<host>:<port>": the dial address is everything
	// after the FIRST colon (an IPv6 host keeps its own colons).
	if i := strings.IndexByte(key, ':'); i >= 0 {
		addr := key[i+1:]
		if strings.Contains(addr, ":") {
			return "http://" + addr
		}
	}
	return "http://" + RumbleLoopbackAddr
}

// Rumble GPU-fraction safety bounds (the documented coexistence range in
// the VoiceRumbleRuntimeConfig comment): the sidecar shares one RTX 3060
// with qwen3-tts, so vLLM's 0.92 default is unsafe. Shared by the config
// load-boundary normalizer and the daemon spawn renderer so the clamp
// has ONE source of truth (bughunt 2026-11-19 M18/H1).
const (
	// RumbleGPUMemoryUtilizationDefault is the frozen safe fraction.
	RumbleGPUMemoryUtilizationDefault = 0.20
	// RumbleGPUMemoryUtilizationMax is the top of the safe range; values
	// above it clamp down here, never render verbatim into spawn args.
	RumbleGPUMemoryUtilizationMax = 0.25
)

// NormalizeVoiceRumbleDefaults enforces the documented GPU-fraction safe
// range on [voice.rumble_runtime] at the load boundary (bughunt M18/H1:
// a typo like 0.92 (vLLM's unsafe default) would starve qwen3-tts on the
// shared GPU when an operator reuses these knobs for a manual vLLM run).
// Clamp posture (NormalizeVoiceAcousticDefaults style): > max clamps to
// 0.25; non-positive, NaN, or Inf restores the frozen 0.20 default. A
// zero-value block (the file omits rumble_runtime entirely) keeps the
// frozen defaults untouched. Idempotent on valid values. The daemon
// never spawns from this block (leaf 02 T2 SUPERSEDED); its live reader
// is BaseURL(), which the keys-frame stt_base_url derivation consumes.
func NormalizeVoiceRumbleDefaults(r *VoiceRumbleRuntimeConfig) {
	if r == nil {
		return
	}
	if *r == (VoiceRumbleRuntimeConfig{}) {
		return // zero-value block: the frozen defaults stay frozen
	}
	gpu := r.GPUMemoryUtilization
	switch {
	case gpu <= 0 || math.IsNaN(gpu) || math.IsInf(gpu, 0):
		r.GPUMemoryUtilization = RumbleGPUMemoryUtilizationDefault
	case gpu > RumbleGPUMemoryUtilizationMax:
		r.GPUMemoryUtilization = RumbleGPUMemoryUtilizationMax
	}
}

type VoiceConfig struct {
	// TurnTimeoutSeconds (json turn_timeout_seconds) is the opt-in hard
	// cap on one voice turn (final prompt dispatched -> turn-final say
	// flushed). The silence timer is suspended while a turn is in flight
	// (a slow cloud LLM must not be reaped mid-generation), so this cap
	// is the only bound on a hung employee LLM. Default 0 = disabled
	// (opt-in defaults rule, docs/agents/opt-in-defaults.md). Declared
	// here in lieu of an in-field comment, which would split the field
	// block's gofmt alignment group.
	Enabled         bool   `json:"enabled"                toml:"enabled"`
	IdleStopSeconds int    `json:"idle_stop_seconds"      toml:"idle_stop_seconds"`
	OnnxRuntimeLib  string `json:"onnx_runtime_lib"       toml:"onnx_runtime_lib"`
	STTProvider     string `json:"stt_provider"           toml:"stt_provider"`
	TTSProvider     string `json:"tts_provider"           toml:"tts_provider"`

	// ---- rumble streaming/kwargs selectors (plan 20261119, C6) ----
	// All ADDITIVE/OPTIONAL: a zero value (empty string / nil / 0) is
	// byte-identical to legacy. These cross the daemon->child C1 keys
	// line (internal/daemon/voice_keys.go) and configure the Rumble chat
	// template plus the pseudo-stream partial decorator child-side.
	// Absent on an old daemon line they decode as zero/nil.
	// ChatTemplateLanguage is a language NAME ("English"), not a BCP-47
	// code; it is sent verbatim as chat_template_kwargs.language.
	ChatTemplateLanguage string `json:"chat_template_language"`
	// The three bools are pointers so nil means "omit this key" and the
	// server default applies (digits true, filler false, verbatim true).
	ChatTemplateDigits   *bool `json:"chat_template_digits,omitempty"`
	ChatTemplateFiller   *bool `json:"chat_template_filler,omitempty"`
	ChatTemplateVerbatim *bool `json:"chat_template_verbatim,omitempty"`
	// STTPartialMs is the client-side pseudo-stream proxy interval in ms.
	// 0 (default) returns the base provider unwrapped: native partial
	// vendors (rumble, deepgram) stream on their own, and batch vendors
	// stay byte-identical. A positive value wraps a BATCH vendor (e.g.
	// whisper) in PseudoStreamSTT, which snapshots a growing PCM buffer
	// into successive full utterances and emits Final:false partials plus
	// one Final:true. FUTURE-USE KNOB: those partials are client-side
	// snapshots, not server incremental input; the proxy re-recognizes a
	// growing buffer (O(n^2)) and does not reduce time-to-first-word.
	// It is ignored for native partial vendors. The default config
	// template leaves it commented out with this rationale.
	STTPartialMs int `json:"stt_partial_ms"`

	// GreetingLine is the fact-free line spoken once on call connect.
	// Empty falls back to Filler[0] (the greeting is filler-class; an
	// empty filler list plus empty greeting disables the greeting).
	// The shipped default (DefaultVoiceGreeting) deliberately contains
	// NO yes/no/identity vocabulary: the child's echo window records
	// every say frame's text, so a greeting phrased like "I'm here"
	// makes the guard drop the caller's "Yeah, I'm here." affirmative
	// (issue #215).
	GreetingLine string   `json:"greeting"               toml:"greeting"`
	Filler       []string `json:"filler"                 toml:"filler"`
	// FillerGraceMs is how long a dispatched turn may run before the
	// talk loop speaks a filler line (dead-air defect 2026-11-10:
	// filler fired immediately on EVERY prompt, so "give me a second"
	// preceded fast answers). 0 = speak immediately (legacy).
	FillerGraceMs int `json:"filler_grace_ms" toml:"filler_grace_ms"`
	// TurnConfirmMs is the child-side turn-aggregation confirm window
	// (startguard C1, live call local-496a3fd0d2ab3fc6): consecutive
	// FINAL transcripts arriving within this window of each other are
	// aggregated into ONE employee-turn prompt instead of dispatching
	// a turn per breath-pause fragment (the provider flushes segments
	// at 500 ms wall-idle; a normal mid-sentence breath is 300-600 ms,
	// so per-final dispatch answered fragments of one sentence).
	// Default 900; 0 = legacy per-final dispatch.
	TurnConfirmMs int `json:"turn_confirm_ms" toml:"turn_confirm_ms"`
	// CallerHotHoldMs is the caller-hot evidence-hold window (ms) for the
	// child's C1 barge-in-final dispatch (plan 20261128-voice-turn-streaming
	// branch 01, CT4): before dispatching a FINAL that landed while the
	// answer was live, the child checks whether above-floor mic energy was
	// seen within this window BEFORE the final. Hot (mid-utterance breath):
	// the fragment merges into the pending buffer and rides the confirm
	// timer; cold (true turn end): dispatch is immediate, byte-identical
	// to today. Default 300; 0 = gate OFF (full legacy behavior). Carried
	// to the child as the additive keys selector `caller_hot_ms`.
	CallerHotHoldMs int `json:"caller_hot_hold_ms" toml:"caller_hot_hold_ms"`
	// StreamReply gates LLM->TTS sentence streaming (plan
	// 20261128-voice-turn-streaming branch 02, CT4): a POINTER so nil/absent
	// resolves to streaming ON (the new default); an explicit false restores
	// the legacy post-completion path byte-identically. Global-only.
	StreamReply *bool `json:"stream_reply" toml:"stream_reply"`
	// ContextWarm (phase2-context-warm C6, opt-in, default FALSE): route
	// live-call STT PARTIALS (last:false) into llm.Client.Warm on a
	// debounced timer so the provider-side prompt cache already holds the
	// imminent turn's prefix when the final turn dispatches. Disabled is
	// byte-identical (docs/agents/opt-in-defaults.md); global-only (no
	// employee_leg override this wave).
	ContextWarm bool `json:"context_warm" toml:"context_warm"`
	// ContextWarmMinTokens is the token floor under which a partial is
	// never worth warming (rough 3-chars/token estimate over the rendered
	// prefix). Default 60; <=0 falls back to the default at the warmer.
	ContextWarmMinTokens int `json:"context_warm_min_tokens" toml:"context_warm_min_tokens"`
	// FragmentConfirmMs is the extra confirm budget for a FINAL that
	// looks like an unfinished thought (whisper leaves no terminal
	// punctuation / a trailing ellipsis on a mid-word cutoff): the
	// dispatch waits this long for the caller to resume so a thinking
	// pause is never answered mid-sentence (default 3000; 0 = no
	// fragment extension — the turn_confirm_ms window applies to all
	// finals). Restored 2026-11-12 (a sibling commit had dropped the
	// field while the wiring still referenced it).
	FragmentConfirmMs int `json:"fragment_confirm_ms" toml:"fragment_confirm_ms"`
	// FragmentClarify is the line spoken when a dispatched prompt still
	// ends in a trailing ellipsis after the fragment budget (the caller
	// genuinely trailed off): the talk loop speaks it and skips the LLM
	// turn. Empty (default) = legacy behavior. Restored 2026-11-12
	// alongside FragmentConfirmMs.
	FragmentClarify string `json:"fragment_clarify" toml:"fragment_clarify"`
	// MinTurnWords is the child-side short-final gate (voice-microfrag,
	// live call local-0627960006a7f3d9): in a loud room, background-TV
	// fragments ("The other", "This is...") finalize seconds apart —
	// too far for the aggregation window to merge, and a fixed word
	// filter is wrong by default because an operator command like
	// "Stop." is one word. So the threshold is operator-tunable: the
	// child drops a FINAL whose non-speech-stripped text has fewer
	// than N whitespace-separated words (dropped finals dispatch
	// nothing and never stamp barge-in speech evidence). Default 0 =
	// disabled (opt-in defaults rule, docs/agents/opt-in-defaults.md);
	// set 2 to tune out short background fragments; 1-word voice
	// commands still pass at N=1. A negative value clamps to 0.
	// Per-employee override: voice.employee_leg[].min_turn_words.
	MinTurnWords int `json:"min_turn_words" toml:"min_turn_words"`
	// ExemptPhrases is the short-final gate's exemption set (voice-peragent
	// leaf 01): a stripped final whose whole residue matches one entry
	// (case-insensitive, outer punctuation trimmed) is NEVER dropped by
	// the min_turn_words gate — one-word commands ("stop", "thanks")
	// survive at any N. Default: DefaultVoiceExemptPhrases(); an
	// explicit empty list disables exemptions. Inert while
	// min_turn_words is 0. Per-employee override replaces the set.
	ExemptPhrases []string `json:"exempt_phrases" toml:"exempt_phrases"`
	// EnergyGate turns the short-final gate into a loudness-aware gate
	// (voice-peragent leaf 01): with it ON, a short final drops ONLY when
	// the utterance window's average mic RMS is BELOW MinRMS — far-field
	// TV fragments are quiet, a near-field "Thank you." you actually
	// said is loud and passes. Default false = plain word-count gate
	// (opt-in rule). Inert while min_turn_words is 0. Per-employee
	// override: employee_leg[].energy_gate.
	EnergyGate bool `json:"energy_gate" toml:"energy_gate"`
	// MinRMS is the EnergyGate's loudness floor, in s16 RMS units on the
	// utterance-window average mic energy (same scale as
	// voice.local.barge_in_rms: 3000 ≈ conversational). 0 = unused when
	// the gate is off; with the gate ON and MinRMS 0 every short final
	// reads "loud" (the gate never drops — exemptions-only posture).
	// Per-employee override: employee_leg[].min_rms.
	MinRMS int `json:"min_rms" toml:"min_rms"`
	// FragmentDecayS escalates the short-final gate after consecutive
	// drops (voice-peragent leaf 01): while a drop happened within this
	// many seconds ago, the effective threshold is N + min(consecutive
	// drops, 3); any final that passes the gate resets the counter.
	// Detected chatter => stricter for a moment. 0 = off (the default).
	// Per-employee override: employee_leg[].fragment_decay_s.
	FragmentDecayS int `json:"fragment_decay_s" toml:"fragment_decay_s"`
	// ReplyExemptS is the short-final gate's reply window (voice-peragent
	// leaf 01): a short final arriving within this many seconds of the
	// child's OWN last spoken-audio activity is a reply to the agent,
	// not background — the gate skips it. Default 15. 0 disables the
	// exemption. Per-employee override: employee_leg[].reply_exempt_s.
	ReplyExemptS int `json:"reply_exempt_s" toml:"reply_exempt_s"`
	// BackchannelSoften is the #130 backchannel-soften toggle (default
	// FALSE = today's coordinator behavior, byte-identical): when true
	// the voice link softens the flush timing of short backchannel
	// replies ("mm-hm" reactions) against the peer's audio tail. The
	// link coordinator consumes the per-call resolved value.
	// Per-employee override: employee_leg[].backchannel_soften.
	BackchannelSoften *bool `json:"backchannel_soften" toml:"backchannel_soften"`
	// HardSerialize is the #129 hard turn-serialization toggle (default
	// FALSE = today's coordinator, byte-identical): when true the voice
	// link (a) DROPS backchannel-class final prompts (<= 2 real words)
	// at the child guard while the PEER holds the floor — the reacting
	// model never hears them — and (b) flushes a parked peer prompt ONLY
	// on a played-drain release of an idle holder with a fully drained
	// audio tail (margin/watchdog releases keep the park). Deterministic
	// on the overlap metric; costs conversational naturalism (interjections
	// lost, inter-turn gaps) — decision owner: operator ear-check.
	// Per-employee override: employee_leg[].hard_serialize.
	HardSerialize       *bool  `json:"hard_serialize" toml:"hard_serialize"`
	SupervisorEmployee  string `json:"supervisor_employee"    toml:"supervisor_employee"`
	SupervisorEnabled   bool   `json:"supervisor_enabled"     toml:"supervisor_enabled"`
	SupervisorModel     string `json:"supervisor_model"       toml:"supervisor_model"`
	SupervisorTimeoutMs int    `json:"supervisor_timeout_ms"  toml:"supervisor_timeout_ms"`
	// SupervisorThreshold is the decide-path allow bar (jev-voice-
	// supervisor C4, leaf 04): when voice.supervisor_model resolves to a
	// decision-shaped model (decision_type "systemone"), the gate allows
	// a sentence at P(speak) >= threshold instead of parsing ALLOW/DENY
	// text. Zero (the default) = UNSET: the daemon wiring applies a 0.5
	// pre-calibration default when the decide path is active (a raw zero
	// would deny everything at p >= 0); leaf 07 ships the calibrated
	// number. Inert for a text-shaped supervisor model.
	SupervisorThreshold float64 `json:"supervisor_threshold,omitempty" toml:"supervisor_threshold,omitempty"`
	// SupervisorFailOpen is the decide-error posture (C4): false (the
	// default = today's pinned fail-closed behavior) denies a sentence
	// when the decision call errors; true allows it (the call keeps
	// talking rather than dropping every sentence on a decider outage).
	// Inert for a text-shaped supervisor model and for the never-pattern
	// pre-check (which never calls the model).
	SupervisorFailOpen bool     `json:"supervisor_fail_open,omitempty" toml:"supervisor_fail_open,omitempty"`
	VoiceModel         string   `json:"voice_model"            toml:"voice_model"`
	PublicStreamURL    string   `json:"public_stream_url"      toml:"public_stream_url"`
	ConnectionID       string   `json:"connection_id"          toml:"connection_id"`
	FromNumber         string   `json:"from_number"           toml:"from_number"`
	AllowedNumbers     []string `json:"allowed_numbers"       toml:"allowed_numbers"`
	// UnapprovedCallerAllowedTools is the step-1c action gate for
	// inbound callers NOT voice-approved in contacts.db (plan
	// 20261110-caller-authz, decision O3): the only tools an unapproved
	// caller's turn may execute are the message-leaving lane plus the
	// ledger. Default ["ledger_append", "send_agent_message"] (the REAL
	// builtin message tool, internal/tools/builtin/agent_message.go);
	// an explicitly empty list normalizes back to the default at the
	// load boundary — unknown callers must never ship with zero message
	// rights. Explicit non-empty lists pass through in user order, no
	// reordering, no default injection.
	UnapprovedCallerAllowedTools []string `json:"unapproved_caller_allowed_tools" toml:"unapproved_caller_allowed_tools"`
	TimeoutSecs                  int      `json:"timeout_secs"           toml:"timeout_secs"`
	MaxCallMinutes               int      `json:"max_call_minutes"       toml:"max_call_minutes"`
	SilencePromptSeconds         int      `json:"silence_prompt_seconds" toml:"silence_prompt_seconds"`
	// SilencePrompt is the dedicated dead-air nudge line spoken on the
	// FIRST silence fire (replaces the legacy filler round-robin on the
	// silence path - an answer-pending promise like "give me a second on
	// that" is wrong semantics when nothing is pending). Empty falls back
	// to the filler list for byte-compat with callers that never set it.
	SilencePrompt string `json:"silence_prompt" toml:"silence_prompt"`
	// SilencePromptLines is the C5 list shape for the dead-air nudge
	// lane (plan 20261113-filler-clips leaf 05, contract C5 FROZEN): a
	// non-empty list takes precedence over the SilencePrompt scalar
	// (ladder: row list > row scalar > global list > global scalar >
	// default). Empty/nil (the shipped default) keeps the scalar binding,
	// so zero-config behavior is byte-identical to pre-leaf. Round-robin
	// over the pool rides voice.PickLine (talk-loop wiring is leaf 04).
	SilencePromptLines []string `json:"silence_prompt_lines" toml:"silence_prompt_lines"`
	// FragmentClarifyLines is the C5 list shape for the fragment-clarify
	// lane: a non-empty list takes precedence over the FragmentClarify
	// scalar (same ladder; the employee_leg row never carried a
	// fragment-clarify scalar). Empty/nil default keeps the scalar
	// binding (byte-identical).
	FragmentClarifyLines []string `json:"fragment_clarify_lines" toml:"fragment_clarify_lines"`
	// Farewell is the C5 farewell pool (R5): the lines the talk loop may
	// speak on call teardown / detected caller bye (leaf 04 wires the
	// speech; this leaf owns only the pool). Ships a non-empty default
	// (DefaultVoiceFarewellLines, the frozen C5 list); an empty list
	// inherits the default. Per-employee override: employee_leg[].farewell
	// (row list > global list > default).
	Farewell []string `json:"farewell" toml:"farewell"`
	// SilenceHangupAfterSeconds is the hangup window H after the nudge:
	// dead air => nudge at silence_prompt_seconds (S), hangup at S+H.
	// Default 45 with S default 45 => nudge@45, hangup@90, exactly the
	// legacy double-window endpoints. 0/negative reuses S (legacy shape).
	SilenceHangupAfterSeconds int `json:"silence_hangup_after_seconds" toml:"silence_hangup_after_seconds"`
	TurnTimeoutSeconds        int `json:"turn_timeout_seconds"   toml:"turn_timeout_seconds"`
	MaxConcurrentCalls        int `json:"max_concurrent_calls"   toml:"max_concurrent_calls"`
	// DailyDialCap bounds OUTBOUND DIALS PER LOCAL CALENDAR DAY (the
	// operator's local day, like the dial counter's day key). Unit: DIALS
	// PER LOCAL DAY — NOT per hour, NOT per employee. 0 = unlimited
	// (backward compatible, the default). A positive value is enforced
	// BEFORE the Telnyx POST, the audit row and the effect reservation;
	// the counter is durable across a daemon restart. Issue #165 follow-up.
	DailyDialCap        int    `json:"daily_dial_cap"          toml:"daily_dial_cap"`
	ReorderWindowFrames int    `json:"reorder_window_frames"  toml:"reorder_window_frames"`
	ReorderGapMs        int    `json:"reorder_gap_ms"         toml:"reorder_gap_ms"`
	TelnyxPublicKey     string `json:"telnyx_public_key"      toml:"telnyx_public_key"`
	// FutureSkewSeconds (json future_skew_seconds) overrides the Telnyx
	// webhook FUTURE-skew window for the voice call-control and
	// media-socket verify paths (issue #159). The shipped default is 60s
	// (telnyx.DefaultSignatureFutureSkewWindow); 0/negative inherits it.
	// A daemon whose clock runs >window ahead of Telnyx's otherwise
	// hard-401s every voice webhook (calls connect, state events stop
	// silently). Raise it ONLY to cover measured NTP drift; the window
	// bounds replay-harvesting, so the past window stays pinned at 300s.
	// Future-skew rejections log at WARN with the measured drift.
	// Per-path override for the SMS webhook: voice.messaging.
	// future_skew_seconds (row wins for the messaging route only).
	FutureSkewSeconds int    `json:"future_skew_seconds" toml:"future_skew_seconds"`
	ChildBinaryPath   string `json:"child_binary_path"      toml:"child_binary_path"`
	LoopbackPlainAddr string `json:"loopback_plain_addr"    toml:"loopback_plain_addr"`
	DefaultEmployee   string `json:"default_employee"       toml:"default_employee"`
	DefaultLeg        string `json:"default_leg"            toml:"default_leg"`
	TTSModel          string `json:"tts_model"             toml:"tts_model"`
	TTSVoice          string `json:"tts_voice"             toml:"tts_voice"`
	// TTSRefAudio (json tts_ref_audio) is the path to the CLONE
	// REFERENCE WAV the qwen3 custom voice is keyed on (plan
	// 20261113-filler-clips leaf 02). The OpenAI-compatible shim never
	// receives the reference in a request, so this knob feeds ONLY the
	// clip-key identity: the daemon hashes the file's content (sha256)
	// into the keys line's tts_ref_hash and into every Contract C1 clip
	// key — two deployments sharing model+voice name but different
	// reference audio get different clip keys. Empty (default) = a
	// preset/non-clone voice: the hash-of-zero-bytes inner case. A
	// missing/unreadable file degrades to the same posture with a
	// one-shot WARN, never a failed call.
	TTSRefAudio string `json:"tts_ref_audio" toml:"tts_ref_audio"`
	// Voices (json voices) is the CLONE-SOURCE registry added by plan
	// 20261215-voice-clone-ensure (C1): a map from a clone voice id (the
	// exact string an employee_leg's tts_voice resolves to) to the wav +
	// transcript the voice sidecar ENSURES the clone from at agent
	// launch. An id absent from this map is a preset/already-registered
	// voice and the ensure hook skips it entirely (byte-identical
	// legacy). WAV entries may be absolute, ~-prefixed, or relative —
	// relative paths resolve under <MEEPT_HOME>/voices/, so the shipped
	// convention is voice.voices["caimlas"].wav = "caimlas.wav" with the
	// audio living at ~/.meept/voices/caimlas.wav. Resolution and the
	// exists-check happen at CALL time via CloneSource (never at config
	// load — a missing file degrades to not-a-clone at launch, per C1's
	// best-effort failure posture). nil/absent = no clone voices
	// configured; zero behavior change.
	Voices     map[string]VoiceCloneSource `json:"voices" toml:"voices"`
	STTModel   string                      `json:"stt_model"             toml:"stt_model"`
	TTSBaseURL string                      `json:"tts_base_url"          toml:"tts_base_url"`
	STTBaseURL string                      `json:"stt_base_url"          toml:"stt_base_url"`

	// RumbleRuntime carries the legacy Rumble server's coexistence knobs
	// and the source of the derived default stt_base_url (vendor "rumble"
	// only). The daemon never spawns from this block; an explicit
	// stt_base_url always wins. Zero values keep the frozen defaults.
	RumbleRuntime VoiceRumbleRuntimeConfig `json:"rumble_runtime" toml:"rumble_runtime"`

	// ReaperIntervalS (leaf 02, C3): the dead-air reaper's sweep cadence.
	// 0 => default 30s (frozen from the uptractor source); NEGATIVE
	// disables the reaper entirely (opt-out without removing the key).
	ReaperIntervalS int `json:"reaper_interval_s"      toml:"reaper_interval_s"`
	// ReaperDeadAirS: release a call only after this much caller silence.
	// 0 => default 60s; never reaped on age alone (owner-ratified
	// DEAD-AIR semantics, master C3).
	ReaperDeadAirS int `json:"reaper_dead_air_s"      toml:"reaper_dead_air_s"`
	// ReaperMaxCallMinutes: the absolute cap from call start. 0 => default
	// 30m (the talk-loop's max_call_minutes is a separate, older knob);
	// negative values disable the reaper (same posture as interval).
	ReaperMaxCallMinutes int `json:"reaper_max_call_minutes" toml:"reaper_max_call_minutes"`
	// FreshSessionPerCall (opt-in, default false): each voice call opens a
	// brand-new session instead of reusing the (employee, target) shared
	// conversation, so turn history never snowballs across calls. The day
	// brief stays the only cross-call context channel. Per-employee
	// override: employee_leg rows carry fresh_session (tri-state).
	FreshSessionPerCall bool `json:"fresh_session_per_call" toml:"fresh_session_per_call"`
	// RecordCalls (leaf 06, opt-in, default false): start a dual-channel
	// mp3 recording at call.answered. HARD-GATED by RecordConsentPin:
	// enabling without a non-empty pin is a startup REFUSAL (Error log,
	// recording forced off — fail-closed in the daemon wiring), never a
	// silent record-without-consent (all-party-consent states).
	RecordCalls bool `json:"record_calls" toml:"record_calls"`
	// RecordConsentPin is REQUIRED non-empty when RecordCalls is true:
	// the call must announce that it is being recorded (and driven by AI)
	// before any record_start. Empty + RecordCalls=true => recording
	// disabled with an Error log at wiring time.
	RecordConsentPin string              `json:"record_consent_pin" toml:"record_consent_pin"`
	Local            LocalConfig         `json:"local"                  toml:"local"`
	EmployeeLeg      []EmployeeLegConfig `json:"employee_leg"   toml:"employee_leg"`
	Messaging        MessagingConfig     `json:"messaging"              toml:"messaging"`
	// ---- voice TTS/STT optimization knobs (20261118, contract C2) ----
	// All seven are ADDITIVE and OPT-IN: zero/empty (their DefaultConfig
	// values) reproduces the pre-change wire and behavior byte-identically.
	// They are carried over the C1 keys line as omitempty selectors so every
	// later branch consumes one seam.
	SmartTurnMode int `json:"smart_turn_mode" toml:"smart_turn_mode"` // 0 = current behavior; 1 = kill switch; 2 = consume end-of-turn verdict
	// WhisperServerAddr, when non-empty, selects a persistent whisper.cpp
	// server instead of the per-utterance exec path. Empty = legacy exec.
	WhisperServerAddr string `json:"whisper_server_addr" toml:"whisper_server_addr"`
	// DeepgramEndpointMs > 0 enables the authoritative speech_final
	// endpoint fast path; 0 keeps the legacy fixed-timer endpointing.
	DeepgramEndpointMs int `json:"deepgram_endpoint_ms" toml:"deepgram_endpoint_ms"`
	// RecognitionVocabulary primes critical entities on the STT request
	// (Deepgram keyterm params / Whisper -p prompt). Empty = byte-identical.
	RecognitionVocabulary []string `json:"recognition_vocabulary" toml:"recognition_vocabulary"`
	// Qwen3ChunkSize overrides the qwen3 pcm-stream chunk_size; 0 => 4.
	Qwen3ChunkSize int `json:"qwen3_chunk_size" toml:"qwen3_chunk_size"`
	// ClipPrewarmDelayMs defers a queued clip render by this many ms
	// after the played edge; 0 = render immediately (legacy).
	ClipPrewarmDelayMs int `json:"clip_prewarm_delay_ms" toml:"clip_prewarm_delay_ms"`
	// ContextWarmWindowMs overrides the partial-context-warm debounce
	// window; 0 = resolve from turn_confirm_ms (legacy).
	ContextWarmWindowMs int `json:"context_warm_window_ms" toml:"context_warm_window_ms"`

	// ---- omni director lane (plan 20261128-voice-omni-leg, C-O2 + A2 +
	// A3 + A6; all ADDITIVE: empty/zero = cascade = today's behavior
	// byte-identically, the additive-knob convention) ----
	// OmniProvider is the hosted realtime vendor for omni-leg calls
	// ("" = cascade; "gemini" | "qwen"). Resolution mirrors the
	// tts_voice chain (employee_leg row > global; voice.ResolveOmni).
	OmniProvider string `json:"omni_provider" toml:"omni_provider"`
	// OmniModel is the hosted model id the omni session dials (vendor
	// ids are FROZEN-BY-RESEARCH per vendor; the config carries it
	// verbatim).
	OmniModel string `json:"omni_model" toml:"omni_model"`
	// OmniInjectMode is the default C-O1 inject mode for DIRECTOR
	// replies ("paraphrase" | "verbatim"; default paraphrase when
	// omni_provider is set). Per-employee override:
	// employee_leg[].omni_inject_mode; per-turn override: the loop's
	// named-parameter seam (voice.ResolveOmniMode).
	OmniInjectMode string `json:"omni_inject_mode" toml:"omni_inject_mode"`
	// OmniVoice is the preset or clone voice id for the hosted session
	// (clone per the Q-O1 gate).
	OmniVoice string `json:"omni_voice" toml:"omni_voice"`
	// OmniSystemInstruction is the hosted session's system instruction
	// (C-O2 wire field omni_system_instruction; "" = the adapter's
	// vendor default). Resolution mirrors the omni_voice chain
	// (employee_leg row > global; voice.ResolveOmni). Free-form text —
	// config material, never secret material; it rides the C1 keys
	// line ONLY on admitted legs, like the rest of the omni selectors.
	OmniSystemInstruction string `json:"omni_system_instruction" toml:"omni_system_instruction"`
	// OmniRouter is the C-O7 router policy (A3): "native" (hosted model
	// keeps the floor; no loop run) | "director" (every turn runs the
	// employee loop — pre-amendment behavior) | "auto" (classifier
	// first, fail-open to native). Default "auto".
	OmniRouter string `json:"omni_router" toml:"omni_router"`
	// OmniRouterTimeoutMs is the C-O7 classifier budget in ms (default
	// 400; non-positive clamps to the default at the load boundary).
	OmniRouterTimeoutMs int `json:"omni_router_timeout_ms" toml:"omni_router_timeout_ms"`

	// ---- C-O10 audio retention (plan 20261128-voice-omni-leg A6) ----
	// Hosted holds the hosted-leg raw-audio retention switch
	// (voice.hosted.record_audio, DEFAULT false): phone/signal/omni
	// media audio retention, the inverse posture of the local CLI
	// recording below. One-field sub-block today; additive growth
	// (inspection retention, format knobs) lands here.
	Hosted VoiceHostedConfig `json:"hosted" toml:"hosted"`
	// Haru is the local speech.cpp leg block (plan 20261129-haru-voice-leg
	// CH1; additive, zero-value = leg absent). Defaults apply ONLY when
	// Haru.Enabled at the load boundary (NormalizeVoiceAcousticDefaults);
	// a disabled/absent block stays zero-value so old configs are
	// byte-identical. Per-employee opt-out/in: employee_leg rows carry
	// haru (tri-state).
	Haru VoiceHaruConfig `json:"haru" toml:"haru"`
	// Opening is the call-opening prewarm block (plan
	// 20261130-voice-opening-prewarm CP2; ADDITIVE, zero-value = no
	// opening lane at all, so the talk loop keeps its legacy path
	// byte-identically). The frozen defaults (variants 3, class
	// "ephemeral") materialize ONLY when Opening.Enabled at the load
	// boundary (NormalizeVoiceAcousticDefaults, the haru pattern); an
	// absent/disabled block stays zero-value. Per-employee overrides:
	// employee_leg[].opening_lines (list) and .opening (tri-state).
	Opening VoiceOpeningConfig `json:"opening" toml:"opening"`
	// Inbound is the inbound-call answer choreography block (CP2;
	// ADDITIVE, zero-value = answer immediately, no personalized
	// greeting — today's behavior byte-identically). No defaults are
	// materialized: every field is a real opt-in value where 0/false is
	// the documented default.
	Inbound VoiceInboundConfig `json:"inbound" toml:"inbound"`
	// ClipStore bounds the rendered-clip store (CP2; ADDITIVE,
	// zero-value = caller resolves clipstore.SweepPolicy defaults).
	// NO enabled flag by design (addendum A2): zero passes through and
	// negatives clamp to 0 here; the 500 / 60-minute sentinels belong
	// to CP1's SweepPolicy at the call site.
	ClipStore VoiceClipStoreConfig `json:"clip_store" toml:"clip_store"`
}

// VoiceHostedConfig holds the hosted voice leg sub-block
// (voice.hosted, plan 20261128-voice-omni-leg C-O10/A6). All defaults
// preserve today's behavior: hosted raw-audio retention is OFF.
type VoiceHostedConfig struct {
	// RecordAudio retains the hosted leg's raw call audio as .raw
	// files (the omni-leg recorder tee child-side). Default FALSE
	// (opt-in retention): text transcripts (C-O9) stay unconditional
	// (opt-in retention): text transcripts (C-O9) stay unconditional
	// and are the retention story by default; this gates AUDIO FILES
	// ONLY, never transcript rows. The resolved per-employee value
	// rides the keys line as omni_record_audio.
	RecordAudio bool `json:"record_audio" toml:"record_audio"`
}

// VoiceHaruConfig is the [voice] haru block (plan 20261129-haru-voice-leg,
// master.md CH1): the local speech.cpp Haru leg's spawn + session knobs.
// ADDITIVE, zero-value = leg absent (old configs byte-identical): the
// defaults below materialize ONLY when Enabled, at the load boundary
// (NormalizeVoiceAcousticDefaults, the schema.go:6462 normalize-pass
// pattern). Owner: 01-config-schema.md; consumers: 04-child-leg.md,
// 05-daemon-wiring.md, 06-tui-docs.md.
type VoiceHaruConfig struct {
	// Enabled switches the haru leg on. Default FALSE (opt-in, the
	// additive-knob convention); the frozen defaults (base_port 8100,
	// max_instances 1, temperature 0.6, max_seconds 600,
	// max_duck_frames 130, inject_mode "speaker_mix", card.language
	// "en") apply ONLY in the normalization pass when this flag is
	// true — a disabled or absent block stays zero-value so the daemon
	// wiring never sees a phantom port.
	Enabled bool `json:"enabled"       toml:"enabled"`
	// BinaryPath is the speech.cpp binary; default "speech" (resolved
	// on PATH at spawn; leaf 03 owns the spawn path).
	BinaryPath string `json:"binary_path"   toml:"binary_path"` // speech.cpp binary; default "speech"
	// ModelPath is the GGUF model path; REQUIRED when Enabled (leaf 03
	// refuses the spawn without it).
	ModelPath string `json:"model_path"    toml:"model_path"` // GGUF path; REQUIRED when Enabled
	// VoiceRef is the clone reference wav (24k mono s16) the speech.cpp
	// session dials with (--add-voice me=<wav>; CH3 SessionConfig).
	VoiceRef string `json:"voice_ref"     toml:"voice_ref"` // clone reference wav (24k mono s16)
	// BasePort is the first instance port; default 8100 — chosen to
	// AVOID 8091 (RumbleLoopbackAddr), the legacy Rumble loopback the
	// daemon may already hold.
	BasePort int `json:"base_port"     toml:"base_port"` // first instance port; default 8100 (AVOIDS 8091 = RumbleLoopbackAddr)
	// MaxInstances caps the engine pool; default 1. RAM math (spike 00):
	// ~10.2 GB RSS EACH — raising this is a host-capacity decision.
	MaxInstances int `json:"max_instances" toml:"max_instances"` // default 1; RAM math: ~10.2 GB RSS each (spike 00)
	// Temperature is the serve-level flag; spike value 0.6 (the cold
	// default renders 100% silence — never leave it unset at spawn).
	Temperature float64 `json:"temperature"   toml:"temperature"` // serve-level flag; spike: 0.6 (cold default = 100% silence)
	// MaxSeconds is the per-instance session cap; default 600 (KV cache
	// growth on long calls; leaf 03 recycles the instance at the cap).
	MaxSeconds int `json:"max_seconds"   toml:"max_seconds"` // per-instance session cap; default 600 (KV growth)
	// MaxDuckFrames is the hard cap on consecutive ducked (zero-fed)
	// frames; default 130 (spike: >=130 causes repetition loops — the
	// cap is a correctness bound, not a tuning knob).
	MaxDuckFrames int `json:"max_duck_frames" toml:"max_duck_frames"` // default 130 (spike: >=130 causes repetition loops)
	// InjectMode selects how say-audio enters the output lane:
	// "speaker_mix" (default, PROVEN in spike 00) | "user_stream"
	// (react-not-relay; kept for research, NOT the shipped posture).
	InjectMode string `json:"inject_mode"   toml:"inject_mode"` // "speaker_mix" (default, PROVEN) | "user_stream" (react-not-relay, kept for research)
	// Card is the persona card the session starts with (CH3
	// SessionConfig.Card compact JSON).
	Card HaruCardConfig `json:"card"          toml:"card"`
}

// HaruCardConfig is the voice.haru.card block (CH1): the persona card
// fields compacted into the session start JSON. Language is REQUIRED by
// speech.cpp cards (default "en" at normalization when Enabled).
type HaruCardConfig struct {
	Name        string `json:"name"          toml:"name"`
	Persona     string `json:"persona"       toml:"persona"`
	Language    string `json:"language"      toml:"language"`    // REQUIRED by speech.cpp cards; default "en"
	Backchannel string `json:"backchannel"   toml:"backchannel"` // low|mid|high
	// EopBias is the end-of-pass bias; spike OQ3: +0.5 best.
	EopBias float64 `json:"eop_bias"      toml:"eop_bias"` // spike OQ3: +0.5 best
}

// VoiceOpeningConfig is the voice.opening block (plan
// 20261130-voice-opening-prewarm CP2): the call-opening prewarm surface —
// the pool the opening lane speaks from, the optional LLM compose knobs,
// and the store class its rendered clips land on. Owner: 02-config-and-lanes.md;
// consumers: 03 (opening pool), 05 (compose), 06 (render lane), 07
// (dispatch), 08 (answer hold). ADDITIVE: a zero block resolves to no
// pools (voice.VoiceOpeningLanes), so a config without this block is
// byte-identical to pre-tree.
type VoiceOpeningConfig struct {
	// Enabled switches the opening lane on. Default FALSE (opt-in, the
	// additive-knob convention); the frozen defaults below (variants 3,
	// class "ephemeral") materialize ONLY in the normalization pass
	// when this flag is true — a disabled or absent block stays
	// zero-value.
	Enabled bool `json:"enabled" toml:"enabled"`
	// Lines is the hand-authored, class-agnostic opening pool (CP2/R3):
	// it fills the "" fallback key, so a row's opening_lines (leaf
	// ladder rung 1) and a class branch both win over it. Empty
	// (default) = no global fallback pool.
	Lines []string `json:"lines" toml:"lines"`
	// Branches keys a pool per answer class (yes|no|who_is_this|
	// voicemail in the shipped classifier vocabulary; any other key is
	// simply never selected). A missing class resolves no pool and the
	// consumer falls back to the "" pool. Empty (default) = no class
	// pools.
	Branches map[string][]string `json:"branches" toml:"branches"`
	// Generate turns on LLM compose when Lines and Branches are BOTH
	// empty (R3: most openings are generated in practice). Default
	// FALSE: hand-authored lines never trigger a compose.
	Generate bool `json:"generate" toml:"generate"`
	// Variants is how many compose variants to keep per class. Default
	// 3, clamped 1..5 at the load boundary (a negative value clamps to
	// 1, 0 takes the default).
	Variants int `json:"variants" toml:"variants"`
	// BudgetMs is the compose+render budget for the opening lane. 0
	// (default) = fire the work and never make the caller wait for it
	// — the answer hold is governed by voice.inbound.answer_hold_ms.
	BudgetMs int `json:"budget_ms" toml:"budget_ms"`
	// Class is the clip-store lifecycle class for rendered opening
	// clips: "ephemeral" (default — one-call openings, TTL-bounded) |
	// "keyed" (personalized repeats, LRU-bounded) | "persistent" (never
	// swept). Any other value falls back to "ephemeral" with one WARN
	// at the load boundary (CP2 + addendum ruling).
	Class string `json:"class" toml:"class"`
	// Persona is the optional compose persona override (addendum A8);
	// "" (default) = none, the compose prompt keeps its own persona.
	Persona string `json:"persona" toml:"persona"`
	// Goal is the optional compose call objective (addendum A8); ""
	// (default) = none, the compose prompt keeps its own objective.
	Goal string `json:"goal" toml:"goal"`
}

// VoiceInboundConfig is the voice.inbound block (CP2): how an INBOUND
// call is answered before the first turn — the ring-to-pickup hold and
// the personalized known-caller greeting. ADDITIVE and opt-in: every
// zero value is a documented default (answer immediately, no
// personalization), so an absent block is today's behavior
// byte-identically and the normalization pass never injects a value.
type VoiceInboundConfig struct {
	// AnswerHoldMs bounds how long the answer may be held while the
	// opening clip becomes ready (R5: use the ring time). Default 0 =
	// answer immediately (legacy). The hold is bounded and fail-open —
	// leaf 08 owns the timing.
	AnswerHoldMs int `json:"answer_hold_ms" toml:"answer_hold_ms"`
	// Personalized enables the tier-2 "hey {name}" greeting for KNOWN
	// callers (R6). Default FALSE (opt-in per deployment, Q1).
	Personalized bool `json:"personalized_greeting" toml:"personalized_greeting"`
	// KnownLines is the template pool the personalized greeting picks
	// from; "{name}" is the caller-name slot. Empty (default) = no
	// personalized lines, the generic opening applies.
	KnownLines []string `json:"known_caller_lines" toml:"known_caller_lines"`
}

// VoiceClipStoreConfig is the voice.clip_store block (CP2): bounds on
// the rendered-clip store. NO enabled flag by design (addendum A2) —
// the zero value is meaningful and resolved by the CALLER into
// clipstore.SweepPolicy (CP1 sentinels 0 -> 500 / 0 -> 1h), so this
// block never materializes defaults; negatives clamp to the 0 sentinel
// at the load boundary.
type VoiceClipStoreConfig struct {
	// MaxKeyed caps how many "keyed" clips the LRU keeps. 0 (default)
	// = clipstore.SweepPolicy's 500. Negative clamps to 0.
	MaxKeyed int `json:"max_keyed" toml:"max_keyed"`
	// EphemeralTTLMin is the "ephemeral" class TTL in minutes. 0
	// (default) = clipstore.SweepPolicy's 1h (60 min). Negative clamps
	// to 0.
	EphemeralTTLMin int `json:"ephemeral_ttl_min" toml:"ephemeral_ttl_min"`
}

// Opening-lane frozen defaults and clamp bounds (CP2; applied at the load
// boundary ONLY when voice.opening.enabled). Exported so later leaves
// (compose, render lane) can fall back to the same numbers for
// hand-built configs.
const (
	// DefaultVoiceOpeningVariants is the compose-variant count.
	DefaultVoiceOpeningVariants = 3
	// MinVoiceOpeningVariants clamps a negative variants value.
	MinVoiceOpeningVariants = 1
	// MaxVoiceOpeningVariants bounds the compose fan-out.
	MaxVoiceOpeningVariants = 5
	// VoiceOpeningClassEphemeral is the default store class for
	// rendered openings: one-call clips, TTL-bounded (mirrors CP1's
	// clipstore.ClassEphemeral; config cannot import clipstore).
	VoiceOpeningClassEphemeral = "ephemeral"
	// VoiceOpeningClassKeyed is the personalized-repeat class
	// (LRU-bounded; mirrors clipstore.ClassKeyed).
	VoiceOpeningClassKeyed = "keyed"
	// VoiceOpeningClassPersistent is the never-swept class (agent
	// identity / pickup lines; mirrors clipstore.ClassPersistent).
	VoiceOpeningClassPersistent = "persistent"
)

// warnVoiceOpeningClassOnce reports an unknown voice.opening.class exactly
// once per process: normalization runs on every Load, and repeating the
// same WARN per load would drown the log.
var warnVoiceOpeningClassOnce sync.Once

// Haru defaults (CH1, frozen by spike 00): applied at the load boundary
// ONLY when voice.haru.enabled is true (NormalizeVoiceAcousticDefaults).
// Exported so leaf 03's engine pool and leaf 05's wiring can fall back to
// the same frozen numbers for hand-built configs.
const (
	// DefaultHaruBasePort avoids 8091 = RumbleLoopbackAddr.
	DefaultHaruBasePort = 8100
	// DefaultHaruMaxInstances: ~10.2 GB RSS each (spike 00).
	DefaultHaruMaxInstances = 1
	// DefaultHaruTemperature: the cold default = 100% silence (spike).
	DefaultHaruTemperature = 0.6
	// DefaultHaruMaxSeconds: per-instance KV-growth cap.
	DefaultHaruMaxSeconds = 600
	// DefaultHaruMaxDuckFrames: >=130 causes repetition loops (spike).
	DefaultHaruMaxDuckFrames = 130
	// HaruInjectModeSpeakerMix is the PROVEN inject mode (spike 00).
	HaruInjectModeSpeakerMix = "speaker_mix"
	// DefaultHaruCardLanguage: REQUIRED by speech.cpp cards.
	DefaultHaruCardLanguage = "en"
)

// MarshalJSON renders the card with EMPTY values OMITTED so a zero-value
// haru block marshals with NO card content (zero-value = leg absent, CH1):
// the defaults write-out never materializes "persona"/"backchannel"/
// "eop_bias" keys for a non-user (the TestVoiceHaruZeroValueJSONShape
// shape guard). A partially set card emits only its set fields — 0 is the
// neutral EopBias and "" the neutral string, so nothing real is lost.
func (c HaruCardConfig) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, 5)
	if c.Name != "" {
		m["name"] = c.Name
	}
	if c.Persona != "" {
		m["persona"] = c.Persona
	}
	if c.Language != "" {
		m["language"] = c.Language
	}
	if c.Backchannel != "" {
		m["backchannel"] = c.Backchannel
	}
	if c.EopBias != 0 {
		m["eop_bias"] = c.EopBias
	}
	return json.Marshal(m)
}

// DefaultUnapprovedCallerAllowedTools is the [voice]
// unapproved_caller_allowed_tools default (plan 20261110-caller-authz,
// decision O3): the message-leaving lane plus the ledger append — the
// only actions an unapproved inbound caller may take. The tool names are
// the REAL builtin registry names (internal/tools/builtin/agent_message.go
// Name() == "send_agent_message", the daemon's message-taking lane wired
// via builtin.NewSendAgentMessageTool; internal/tools/builtin/ledger.go
// Name() == "ledger_append"). Returns a fresh slice on every call so
// consumers may mutate the loaded config freely (DefaultAlwaysFullTools
// precedent).
func DefaultUnapprovedCallerAllowedTools() []string {
	return []string{"ledger_append", "send_agent_message"}
}

// NormalizeUnapprovedCallerAllowedTools restores the default list when the
// loaded [voice] block carries an EMPTY unapproved_caller_allowed_tools
// (master: "normalize at load (empty -> default)"). A nil or explicit
// `[]` must NOT ship zero message rights to unknown callers. Non-empty
// user lists pass through untouched, in user order — no reordering, no
// default injection (review checklist). Idempotent on valid values.
func NormalizeUnapprovedCallerAllowedTools(v *VoiceConfig) {
	if len(v.UnapprovedCallerAllowedTools) == 0 {
		v.UnapprovedCallerAllowedTools = DefaultUnapprovedCallerAllowedTools()
	}
}

// DefaultVoiceGreeting is the [voice] greeting default (issue #215).
// It is deliberately free of yes/no/identity vocabulary: the child's
// echo window records every say frame's text, so an affirmative-shaped
// greeting ("Hello, I'm here. What can I do for you?") made the guard
// fuzzy-match and drop the caller's "Yeah, I'm here." — the exact input
// the opening branch (plan 20261130-voice-opening-prewarm) waits for.
// Pinned by TestDefaultVoiceGreetingCollisionFree; keep the reword rule
// if this line ever changes.
const DefaultVoiceGreeting = "Hello, this line is live. How can I help?"

// DefaultVoiceExemptPhrases is the [voice] exempt_phrases default set
// (voice-peragent leaf 01): the short-final gate never drops a stripped
// final whose whole residue matches one of these — the one-word/two-word
// voice commands and acknowledgements an operator actually says
// ("Stop." must survive an N=3 gate). Returns a fresh slice on every
// call so consumers may mutate the loaded config freely
// (DefaultUnapprovedCallerAllowedTools precedent).
func DefaultVoiceExemptPhrases() []string {
	return []string{"stop", "cancel", "yes", "no", "thanks", "thank you",
		"okay", "ok", "mm-hm", "mmhm", "uh-huh", "go ahead"}
}

// DefaultVoiceFarewellLines is the [voice] farewell pool default (C5,
// plan 20261113-filler-clips leaf 05, FROZEN): ["Goodbye!","Bye!","Talk
// soon."]. Returns a fresh slice per call so consumers may mutate the
// loaded config freely (DefaultVoiceExemptPhrases precedent).
func DefaultVoiceFarewellLines() []string {
	return []string{"Goodbye!", "Bye!", "Talk soon."}
}

// NormalizeVoiceAcousticDefaults clamps invalid [voice] acoustic-gate
// values at the load boundary so every consumer sees final values
// (voice-peragent leaf 01): negative min_turn_words / min_rms /
// fragment_decay_s / reply_exempt_s clamp to 0 (their disabled values),
// globally and on every employee_leg row pointer. Zero values are
// legitimate defaults — nothing here INJECTS defaults (opt-in rule).
// exempt_phrases keeps its DefaultConfig value when the file omits the
// key (load starts from DefaultConfig); an explicitly null list lands
// nil and the daemon-side resolution falls back to
// DefaultVoiceExemptPhrases(). Idempotent on valid values.
func NormalizeVoiceAcousticDefaults(v *VoiceConfig) {
	if v.MinTurnWords < 0 {
		v.MinTurnWords = 0
	}
	if v.CallerHotHoldMs < 0 {
		v.CallerHotHoldMs = 0
	}
	if v.MinRMS < 0 {
		v.MinRMS = 0
	}
	if v.FragmentDecayS < 0 {
		v.FragmentDecayS = 0
	}
	if v.ReplyExemptS < 0 {
		v.ReplyExemptS = 0
	}
	for i := range v.EmployeeLeg {
		e := &v.EmployeeLeg[i]
		if e.TurnConfirmMs != nil && *e.TurnConfirmMs < 0 {
			zero := 0
			e.TurnConfirmMs = &zero
		}
		if e.CallerHotHoldMs != nil && *e.CallerHotHoldMs < 0 {
			zero := 0
			e.CallerHotHoldMs = &zero
		}
		if e.MinTurnWords != nil && *e.MinTurnWords < 0 {
			zero := 0
			e.MinTurnWords = &zero
		}
		if e.FillerGraceMs != nil && *e.FillerGraceMs < 0 {
			zero := 0
			e.FillerGraceMs = &zero
		}
		if e.BargeInRms != nil && *e.BargeInRms < 0 {
			zero := 0
			e.BargeInRms = &zero
		}
		if e.MinRMS != nil && *e.MinRMS < 0 {
			zero := 0
			e.MinRMS = &zero
		}
		if e.FragmentDecayS != nil && *e.FragmentDecayS < 0 {
			zero := 0
			e.FragmentDecayS = &zero
		}
		if e.ReplyExemptS != nil && *e.ReplyExemptS < 0 {
			zero := 0
			e.ReplyExemptS = &zero
		}
		if e.SilencePromptSeconds != nil && *e.SilencePromptSeconds < 0 {
			zero := 0
			e.SilencePromptSeconds = &zero
		}
		if e.SilenceHangupAfterSeconds != nil && *e.SilenceHangupAfterSeconds < 0 {
			zero := 0
			e.SilenceHangupAfterSeconds = &zero
		}
	}
	// Haru frozen defaults (plan 20261129-haru-voice-leg CH1): applied
	// ONLY when voice.haru.enabled is true — a disabled or absent block
	// stays zero-value (the leg is absent; old configs byte-identical,
	// no phantom port for the daemon wiring). This pass is the plan's
	// cited schema.go:6462 normalize pattern: it rides the existing
	// load-boundary sweep on every Load path.
	if v.Haru.Enabled {
		if v.Haru.BasePort <= 0 {
			v.Haru.BasePort = DefaultHaruBasePort
		}
		if v.Haru.MaxInstances <= 0 {
			v.Haru.MaxInstances = DefaultHaruMaxInstances
		}
		if v.Haru.Temperature <= 0 {
			v.Haru.Temperature = DefaultHaruTemperature
		}
		if v.Haru.MaxSeconds <= 0 {
			v.Haru.MaxSeconds = DefaultHaruMaxSeconds
		}
		if v.Haru.MaxDuckFrames <= 0 {
			v.Haru.MaxDuckFrames = DefaultHaruMaxDuckFrames
		}
		if v.Haru.InjectMode == "" {
			v.Haru.InjectMode = HaruInjectModeSpeakerMix
		}
		if v.Haru.Card.Language == "" {
			v.Haru.Card.Language = DefaultHaruCardLanguage
		}
	}
	// Opening-lane defaults (plan 20261130-voice-opening-prewarm CP2,
	// addendum ruling): applied ONLY when voice.opening.enabled is true
	// — a disabled or absent block stays zero-value so old configs are
	// byte-identical and no phantom pool reaches the lanes resolver.
	// variants 0 -> 3, negative -> 1, above 5 -> 5; class "" ->
	// "ephemeral", an unrecognised value -> "ephemeral" with one WARN;
	// budget_ms and generate are real opt-in values (0/false default)
	// and are never injected.
	if v.Opening.Enabled {
		if v.Opening.Variants == 0 {
			v.Opening.Variants = DefaultVoiceOpeningVariants
		}
		if v.Opening.Variants < MinVoiceOpeningVariants {
			v.Opening.Variants = MinVoiceOpeningVariants
		}
		if v.Opening.Variants > MaxVoiceOpeningVariants {
			v.Opening.Variants = MaxVoiceOpeningVariants
		}
		switch v.Opening.Class {
		case "":
			v.Opening.Class = VoiceOpeningClassEphemeral
		case VoiceOpeningClassEphemeral, VoiceOpeningClassKeyed, VoiceOpeningClassPersistent:
		default:
			warnVoiceOpeningClassOnce.Do(func() {
				slog.Warn("voice.opening.class: unknown value; falling back to ephemeral",
					"class", v.Opening.Class, "effective", VoiceOpeningClassEphemeral)
			})
			v.Opening.Class = VoiceOpeningClassEphemeral
		}
	}
	// Clip-store bounds (CP2 + addendum A2): NO enabled flag, so nothing
	// here materializes a default — zero passes through and the caller
	// resolves clipstore.SweepPolicy's sentinels (0 -> 500 / 0 -> 1h).
	// A negative bound is never a legal policy; it clamps to the 0
	// sentinel so an explicit -1 cannot mean "unbounded" by accident.
	if v.ClipStore.MaxKeyed < 0 {
		v.ClipStore.MaxKeyed = 0
	}
	if v.ClipStore.EphemeralTTLMin < 0 {
		v.ClipStore.EphemeralTTLMin = 0
	}
}

// DefaultOmniRouterTimeoutMs is the C-O7 classifier budget default
// (plan 20261128-voice-omni-leg A3: 400 ms; non-positive values clamp
// to it at the load boundary).
const DefaultOmniRouterTimeoutMs = 400

// C-O10 audio-retention override vocabulary (plan
// 20261128-voice-omni-leg A6): the AGENT.md frontmatter
// voice_audio_retention / employee_leg row values. "" = inherit the
// voice.hosted.record_audio default.
const (
	// VoiceRetentionOn retains this employee's hosted call audio.
	VoiceRetentionOn = "on"
	// VoiceRetentionOff suppresses it (the row escape hatch from a
	// global opt-in).
	VoiceRetentionOff = "off"
)

// NormalizeVoiceOmniDefaults clamps invalid [voice] omni values at the
// load boundary (plan 20261128-voice-omni-leg, C-O2/A3 posture — the
// NormalizeVoiceAcousticDefaults clamp style): a non-positive
// omni_router_timeout_ms falls back to DefaultOmniRouterTimeoutMs
// (zero/absent = default, the additive-knob convention), globally and
// on every employee_leg row pointer. Enum validation (unknown
// omni_router / omni_inject_mode) is a load ERROR, not a clamp — see
// ValidateVoiceOmni.
func NormalizeVoiceOmniDefaults(v *VoiceConfig) {
	if v.OmniRouterTimeoutMs <= 0 {
		v.OmniRouterTimeoutMs = DefaultOmniRouterTimeoutMs
	}
	for i := range v.EmployeeLeg {
		e := &v.EmployeeLeg[i]
		if e.OmniRouterTimeoutMs != nil && *e.OmniRouterTimeoutMs < 0 {
			zero := 0
			e.OmniRouterTimeoutMs = &zero
		}
	}
}

// ValidateVoiceOmni rejects unknown omni enum values at the load
// boundary (C-O1 inject mode + C-O7 router enum posture — an unknown
// value errors the load rather than silently mis-routing a live call).
// Empty values are legal at every level ("" = inherit/default/cascade).
// The C-O10 retention override rides the same enum posture
// (voice_audio_retention ""|on|off).
func ValidateVoiceOmni(v *VoiceConfig) error {
	validMode := func(s string) bool {
		return s == "" || s == "paraphrase" || s == "verbatim"
	}
	validRouter := func(s string) bool {
		return s == "" || s == "native" || s == "director" || s == "auto"
	}
	validRetention := func(s string) bool {
		return s == "" || s == VoiceRetentionOn || s == VoiceRetentionOff
	}
	if !validRouter(v.OmniRouter) {
		return fmt.Errorf("voice config: omni_router %q is invalid (want native|director|auto)", v.OmniRouter)
	}
	if !validMode(v.OmniInjectMode) {
		return fmt.Errorf("voice config: omni_inject_mode %q is invalid (want paraphrase|verbatim)", v.OmniInjectMode)
	}
	for i := range v.EmployeeLeg {
		e := &v.EmployeeLeg[i]
		if !validRouter(e.OmniRouter) {
			return fmt.Errorf("voice config: employee_leg[%d] omni_router %q is invalid (want native|director|auto)", i, e.OmniRouter)
		}
		if !validMode(e.OmniInjectMode) {
			return fmt.Errorf("voice config: employee_leg[%d] omni_inject_mode %q is invalid (want paraphrase|verbatim)", i, e.OmniInjectMode)
		}
		if !validRetention(e.VoiceAudioRetention) {
			return fmt.Errorf("voice config: employee_leg[%d] voice_audio_retention %q is invalid (want on|off)", i, e.VoiceAudioRetention)
		}
	}
	return nil
}

// supervisor action vocabulary (C-RS1/A1/D3): each action is
// individually opt-in; sanitize_retry is partial_boundary-only (C-RS3)
// and carries its own model requirement below.
var validSupervisorActions = map[string]bool{
	"disclose":       true,
	"one_hop":        true,
	"surface":        true,
	"sanitize_retry": true,
}

// NormalizeRefusalSupervisorDefaults clamps non-positive supervisor
// knobs at the load boundary (refusal-supervisor leaf 01/01 Notes: a
// knob typo is a default, never a config error — the
// NormalizeVoiceOmniDefaults clamp posture). Only meaningful when
// Enabled; the zero-value block stays untouched (flag-off inertness).
// Enum validation is a load ERROR — see ValidateRefusalSupervisor.
func NormalizeRefusalSupervisorDefaults(r *RefusalSupervisorConfig) {
	if !r.Enabled {
		return
	}
	if r.TimeoutMs <= 0 {
		r.TimeoutMs = DefaultSupervisorTimeoutMs
	}
	if r.RetryBudget <= 0 {
		r.RetryBudget = DefaultSupervisorRetryBudget
	}
}

// ValidateRefusalSupervisor rejects invalid refusal_supervisor values
// at the load boundary (C-RS1/A1: an unknown value errors the load
// rather than silently mis-routing a live judge call — the
// ValidateVoiceOmni enum posture). Every error names the offending
// field so the operator can fix the exact key.
func ValidateRefusalSupervisor(r *RefusalSupervisorConfig) error {
	if !r.Enabled {
		// Flag-off inertness: nothing to validate (and nothing to
		// normalize) — the zero-value block must load byte-identically.
		return nil
	}
	for _, a := range r.Actions {
		if !validSupervisorActions[a] {
			return fmt.Errorf("refusal_supervisor.actions: unknown action %q (want disclose|one_hop|surface|sanitize_retry)", a)
		}
	}
	// An enabled block with an empty Actions list is legal: it resolves
	// to the ["disclose"] default through ResolvedActions (the committed
	// gate's sanitize_target / knob-normalization rows load exactly that
	// shape). Only an explicitly UNKNOWN value errors.
	hasSanitize := false
	for _, a := range r.Actions {
		if a == "sanitize_retry" {
			hasSanitize = true
			break
		}
	}
	if hasSanitize && r.SanitizeModel == "" {
		return fmt.Errorf("refusal_supervisor.sanitize_model: required when actions includes sanitize_retry (A1/D3: the sanitize model is its own definition — set it explicitly)")
	}
	if r.SanitizeTarget != "" && r.SanitizeTarget != "fallback" && r.SanitizeTarget != "same" {
		return fmt.Errorf("refusal_supervisor.sanitize_target %q is invalid (want fallback|same)", r.SanitizeTarget)
	}
	return nil
}
