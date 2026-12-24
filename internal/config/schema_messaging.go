package config

// MessagingConfig holds the Telnyx SMS messaging settings
// ([voice.messaging], contact-channels plan leaf 12 T5). Same Telnyx
// account as Call Control (one API key via the secrets Broker); the
// from number must carry a Messaging Profile (ProfileID). Enabled is
// false by default: a disabled block refuses every SMS attempt with
// ErrMessagingDisabled BEFORE any HTTP call. DLRWaitSeconds is the
// bounded wait for message.finalized before an attempt reports
// unavailable (default 30).
//
// Ops note (documented, not coded): application-to-person traffic from
// local numbers requires 10DLC brand+campaign registration (days to
// weeks); the toll-free-verified path is recommended for this use case.
type MessagingConfig struct {
	// Enabled gates the whole messaging block; false (the default)
	// refuses every attempt before any HTTP call.
	Enabled bool `json:"enabled"          toml:"enabled"`
	// FromNumber is the E.164 sender number (must be bound to the
	// Messaging Profile in the Telnyx console).
	FromNumber string `json:"from_number"      toml:"from_number"`
	// ProfileID is the Telnyx Messaging Profile id sent on every send.
	ProfileID string `json:"profile_id"       toml:"profile_id"`
	// DLRWaitSeconds bounds the wait for message.finalized; 0 inherits
	// the telnyx.DefaultDLRWaitSeconds (30) at adapter construction.
	DLRWaitSeconds int `json:"dlr_wait_seconds" toml:"dlr_wait_seconds"`
	// WebhookBaseURL is the scheme+host Telnyx webhooks are addressed
	// under (telnyx-texting plan master.md §8). Empty = no webhook_url
	// is sent on sends; the contact channel derives
	// {base}/api/v1/voice/messaging/webhook when set. Zero default.
	WebhookBaseURL string `json:"webhook_base_url" toml:"webhook_base_url"`
	// FutureSkewSeconds overrides the Telnyx webhook FUTURE-skew window
	// for the SMS/messaging webhook route ONLY (issue #159). 0 or a
	// NEGATIVE value inherits voice.future_skew_seconds (L17), which
	// itself inherits the
	// 60s package default (telnyx.DefaultSignatureFutureSkewWindow).
	// The same Ed25519 verifier serves voice and SMS paths; the knob is
	// per-path so a voice-only clock-drift workaround never silently
	// loosens the SMS replay bound (or vice versa). Future-skew
	// rejections log at WARN with the measured drift.
	FutureSkewSeconds int `json:"future_skew_seconds" toml:"future_skew_seconds"`
	// StopReply is the confirmation text sent after a STOP/START consent
	// keyword (zero default: the reply WORDING defaults live in the sms
	// pkg per the master serialization note, not in schema.go).
	StopReply string `json:"stop_reply" toml:"stop_reply"`
	// HelpReply is the reply text for HELP (zero default, same rationale
	// as StopReply).
	HelpReply string `json:"help_reply" toml:"help_reply"`
	// InboundEnabled is the D3 kill switch for the inbound SMS leg;
	// DEFAULT FALSE — the SMS leg ships opt-in and disabled daemon
	// behavior stays byte-identical. An explicit false in the doc is
	// honored (never force-defaulted true at the load boundary).
	InboundEnabled bool `json:"inbound_enabled" toml:"inbound_enabled"`
	// AllowedNumbers is the outbound SMS recipient allowlist (E.164).
	// EMPTY/NIL = refuse ALL outbound SMS (fail-closed since M14,
	// 2026-11-25, matching voice.allowed_numbers parity): list E.164
	// recipients to enable sends. A non-empty list permits ONLY exact
	// E.164 matches. The send path (telnyx.SendSMS2) refuses an
	// out-of-list or unset-list recipient before any HTTP POST with
	// ErrRecipientNotAllowed.
	AllowedNumbers []string `json:"allowed_numbers" toml:"allowed_numbers"`
	// MaxMessagesPerCall bounds how many messages ONE SendSMS2 call may
	// dispatch. Unit: MESSAGES PER SEND CALL. 0 = unlimited (backward
	// compatible). A positive value is enforced before the HTTP POST;
	// exceeding it returns ErrSendCapExceeded. Slice 1-2 of issue #165.
	MaxMessagesPerCall int `json:"max_messages_per_call" toml:"max_messages_per_call"`
	// MaxMessagesPerDay bounds how many messages the client may dispatch
	// per UTC day. Unit: MESSAGES PER UTC DAY (resets at UTC midnight).
	// 0 = unlimited (backward compatible). A positive value is enforced
	// before the HTTP POST; exceeding it returns ErrSendCapExceeded.
	// Slice 1-2 of issue #165.
	MaxMessagesPerDay int `json:"max_messages_per_day" toml:"max_messages_per_day"`
	// ConsentMaxPerDay is the day cap for the DEDICATED consent-lane
	// client (owner ruling 2a, 2026-11-27): the TCPA STOP/START/HELP
	// confirmation sender is constructed SEPARATELY from the chain-send
	// client in contact_wiring.go, so its budget never shares (nor is
	// starved by) the chain client's max_messages_per_day. The consent
	// lane skips the M14 recipient allowlist by design (arbitrary inbound
	// senders), so its day cap is its ONLY volume bound: default 20 is
	// SMALL and the wiring FAILS CLOSED — a consent client refusing at
	// its exhausted cap degrades a courtesy confirmation, never the
	// durable opt-out state (the state write does not consult the cap).
	// 0 or negative falls back to the shipped default of 20; it is never
	// unlimited.
	ConsentMaxPerDay int `json:"consent_max_per_day" toml:"consent_max_per_day"`
}

// EmployeeLegConfig is one per-agent voice routing default (voice tree
// CL4, OQ4 shape): employee_leg entries in the [voice] block pin an
// employee's default leg and TTS voice/model. Routing config lives here,
// NOT in the employee constitution (constitution is goal-scope,
// user-authored text; routing changes must not require re-registration).
// Empty Leg/TTSVoice/TTSModel fall through to per-leg config.
type EmployeeLegConfig struct {
	Employee string `json:"employee"   toml:"employee"`
	Leg      string `json:"leg"        toml:"leg"`
	TTSVoice string `json:"tts_voice"  toml:"tts_voice"`
	TTSModel string `json:"tts_model"  toml:"tts_model"`
	// FreshSession is tri-state: nil = inherit voice.fresh_session_per_call;
	// true/false = this employee's override. Pointer because JSON5 cannot
	// distinguish "absent" from false on a plain bool.
	FreshSession *bool `json:"fresh_session" toml:"fresh_session"`
	// GuidedIntake (leaf 05 uptractor-ports, opt-in per employee row,
	// default false): run this employee's calls as guided intake —
	// identify the caller, collect missing fields ONE question at a
	// time, read the record back verbatim, and save only after the
	// caller confirms (intake_save; confirm-flag gated at the tool
	// layer). Scoped per employee_leg row deliberately: guided intake is
	// the SECRETARY employee's call behavior (owner decision
	// 2026-11-11), not a generic employee knob — an employee opts in by
	// its own row, and the prompt extension + intake_save grant follow
	// that row only. Pointer (tri-state like FreshSession).
	GuidedIntake *bool `json:"guided_intake" toml:"guided_intake"`
	// ---- Per-employee acoustic controls (voice-peragent leaf 01) ----
	// Every pointer below is tri-state: nil = inherit the global
	// voice.* value; a set value (including an explicit 0/""/false)
	// overrides it for THIS employee's calls. Resolution rides
	// voice.ResolveProfile / the *_For helpers (row > global), the
	// FreshSession pattern extended to the acoustic knobs.
	//
	// TurnConfirmMs: child-side turn-aggregation confirm window (ms).
	// Explicit 0 = legacy per-final dispatch for this employee.
	TurnConfirmMs *int `json:"turn_confirm_ms" toml:"turn_confirm_ms"`
	// CallerHotHoldMs: caller-hot evidence-hold window (ms) for this
	// employee (see voice.caller_hot_hold_ms). Explicit 0 = gate off
	// for this employee even when the global gate is on; nil inherits.
	CallerHotHoldMs *int `json:"caller_hot_hold_ms" toml:"caller_hot_hold_ms"`
	// MinTurnWords: short-final gate threshold for this employee
	// (see voice.min_turn_words). Explicit 0 = gate off even if the
	// global gate is on — the per-row escape hatch from chatter tuning.
	MinTurnWords *int `json:"min_turn_words" toml:"min_turn_words"`
	// ExemptPhrases: replaces the global exemption SET for this
	// employee when non-nil (an explicit empty list = no exemptions);
	// nil inherits voice.exempt_phrases.
	ExemptPhrases []string `json:"exempt_phrases" toml:"exempt_phrases"`
	// EnergyGate / MinRMS / FragmentDecayS / ReplyExemptS: per-row
	// overrides of the matching voice.* gate improvements
	// (docs/workflows/voicechild.md gate section).
	EnergyGate     *bool `json:"energy_gate" toml:"energy_gate"`
	MinRMS         *int  `json:"min_rms" toml:"min_rms"`
	FragmentDecayS *int  `json:"fragment_decay_s" toml:"fragment_decay_s"`
	ReplyExemptS   *int  `json:"reply_exempt_s" toml:"reply_exempt_s"`
	// FillerGraceMs: how long a dispatched turn may run before the
	// talk loop speaks filler for THIS employee (ms; 0 = immediate).
	FillerGraceMs *int `json:"filler_grace_ms" toml:"filler_grace_ms"`
	// SilencePrompt: this employee's dedicated dead-air nudge line
	// (row non-empty wins; empty string = inherit the global line).
	SilencePrompt string `json:"silence_prompt" toml:"silence_prompt"`
	// SilencePromptLines / FragmentClarifyLines / Farewell: per-row lane
	// pools (C5, plan 20261113-filler-clips leaf 05). A non-empty row
	// list wins over the row scalar, the global list, and the global
	// scalar (ladder: row list > row scalar > global list > global
	// scalar > default); nil/empty inherits — the non-empty-takes-
	// precedence posture C5 freezes, resolved in voice.VoiceLanes.
	SilencePromptLines   []string `json:"silence_prompt_lines" toml:"silence_prompt_lines"`
	FragmentClarifyLines []string `json:"fragment_clarify_lines" toml:"fragment_clarify_lines"`
	Farewell             []string `json:"farewell" toml:"farewell"`
	// SilencePromptSeconds / SilenceHangupAfterSeconds: the nudge (S)
	// and post-nudge hangup (H) windows for this employee.
	SilencePromptSeconds      *int `json:"silence_prompt_seconds" toml:"silence_prompt_seconds"`
	SilenceHangupAfterSeconds *int `json:"silence_hangup_after_seconds" toml:"silence_hangup_after_seconds"`
	// BargeInRms: the local-leg open-frame RMS threshold for this
	// employee's calls (row override of voice.local.barge_in_rms).
	BargeInRms *int `json:"barge_in_rms" toml:"barge_in_rms"`
	// BackchannelSoften: per-row override of voice.backchannel_soften
	// (#130 leaf 02 consumes the resolved value via voice.BackchannelSoftenFor).
	BackchannelSoften *bool `json:"backchannel_soften" toml:"backchannel_soften"`
	// HardSerialize: per-row override of voice.hard_serialize (#129: the
	// voice link hard-serializes turn-taking for this side — backchannel-
	// class finals drop at the guard while the peer holds the floor, and a
	// parked prompt flushes only on the holder's drained release).
	HardSerialize *bool `json:"hard_serialize" toml:"hard_serialize"`
	// ---- Per-employee omni controls (plan 20261128-voice-omni-leg,
	// C-O2/A3; tri-state pointers, the TurnConfirmMs *int precedent) ----
	// OmniInjectMode: this employee's C-O1 inject mode (row non-empty
	// wins over the global voice.omni_inject_mode; resolved by
	// voice.ResolveOmni / voice.ResolveOmniMode).
	OmniInjectMode string `json:"omni_inject_mode" toml:"omni_inject_mode"`
	// OmniProvider / OmniModel / OmniVoice: per-row hosted-leg selectors
	// (row > global, the tts_voice chain).
	OmniProvider string `json:"omni_provider" toml:"omni_provider"`
	OmniModel    string `json:"omni_model"    toml:"omni_model"`
	OmniVoice    string `json:"omni_voice"    toml:"omni_voice"`
	// OmniSystemInstruction: per-row hosted system-instruction override
	// (row non-empty > global voice.omni_system_instruction; the
	// omni_voice chain, resolved by voice.ResolveOmni).
	OmniSystemInstruction string `json:"omni_system_instruction" toml:"omni_system_instruction"`
	// OmniRouter: per-row C-O7 router policy ("" inherits the global;
	// a set value must be one of native|director|auto — validated at
	// the load boundary).
	OmniRouter string `json:"omni_router" toml:"omni_router"`
	// OmniRouterTimeoutMs: per-row classifier budget (tri-state: nil
	// inherits the global; an explicit 0 is a real value).
	OmniRouterTimeoutMs *int `json:"omni_router_timeout_ms" toml:"omni_router_timeout_ms"`
	// VoiceAudioRetention: this employee's C-O10 retention override —
	// the REAL per-employee override lane (the planned AGENT.md
	// frontmatter lane was never implemented: the agent frontmatter
	// parser has no voice_audio_retention key, filed-deferred): ""
	// (inherit voice.hosted.record_audio) | "on"
	// (retain this employee's hosted audio) | "off" (suppress it).
	// Non-empty values must be on|off — validated at the load boundary
	// (ValidateVoiceOmni); resolved by voice.ResolveAudioRetention
	// (the ResolveProfile row-precedence shape).
	VoiceAudioRetention string `json:"voice_audio_retention" toml:"voice_audio_retention"`
	// Haru is this employee's haru-leg tri-state override (plan
	// 20261129-haru-voice-leg CH1): nil = inherit voice.haru.enabled;
	// true/false = this employee's override. Pointer because JSON5
	// cannot distinguish "absent" from false on a plain bool
	// (FreshSession precedent, schema.go EmployeeLegConfig).
	Haru *bool `json:"haru" toml:"haru"`
	// OpeningLines is this employee's opening-lane pool (plan
	// 20261130-voice-opening-prewarm CP2): a non-empty row list wins
	// over voice.opening.lines for the "" fallback key (C5 ladder rule:
	// a list counts as set only when non-empty, so an empty/absent row
	// never masks the global pool). Class pools still come from
	// voice.opening.branches — CP2 has no per-row branches key.
	OpeningLines []string `json:"opening_lines" toml:"opening_lines"`
	// Opening is the tri-state opening-lane switch (CP2): nil = inherit
	// voice.opening.enabled; true/false = this employee's override.
	// Pointer because JSON5 cannot distinguish "absent" from false on a
	// plain bool (the FreshSession/Haru precedent). No default is ever
	// materialized on nil.
	Opening *bool `json:"opening" toml:"opening"`
}

// ContactConfig configures the employee contact chain ([contact],
// contact-channels plan leaf 01 T5). DefaultChannels is the employee
// default fallback chain applied when a contact record has no policy;
// HopDelayMS paces the wait before each fallback channel attempt.
//
//gendoc:section contact
//gendoc:desc Employee contact chain: default channel fallback order and the per-hop delay.
//gendoc:example [contact] default_channels = ["telnyx_voice", "signal_voice", "signal_msg", "telnyx_sms"], hop_delay_ms = 5000
type ContactConfig struct {
	// DefaultChannels is the ordered employee default chain (record
	// policy empty = this list at chain time).
	DefaultChannels []string `json:"default_channels" toml:"default_channels"`
	// HopDelayMS is the wait before each fallback channel attempt
	// (the chain's pacing; 0 means no inter-channel delay).
	HopDelayMS int `json:"hop_delay_ms" toml:"hop_delay_ms"`
}

// LedgerConfig configures the employee ledger ops subsystem ([ledger],
// plan 20261109-employee-ledger leaf 04-ops/01). It gates the scheduled
// integrity pass over the ledger store (internal/daemon/ledger_integrity.go):
// the job runs ledger.VerifyState on IntervalHours and, only when
// AutoRepair is true, follows a divergent report with RepairState.
//
//gendoc:section ledger
//gendoc:desc Employee ledger integrity job: auto_repair opt-in and the verify interval in hours.
//gendoc:example [ledger] auto_repair = true, interval_hours = 24
type LedgerConfig struct {
	// AutoRepair opts in to automatic RepairState when the integrity
	// pass finds divergence. Default FALSE (opt-in per
	// docs/agents/opt-in-defaults.md): a divergent report logs ERROR
	// and leaves the store untouched unless this is explicitly true.
	AutoRepair bool `json:"auto_repair" toml:"auto_repair"`
	// IntervalHours is how often the ledger-integrity scheduler job
	// fires. Default 168 (weekly) — set in DefaultConfig and clamped
	// at the load boundary by NormalizeLedgerDefaults. A non-positive
	// value falls back to the default.
	IntervalHours int `json:"interval_hours" toml:"interval_hours"`
}

// DefaultLedgerIntervalHours is the [ledger] verify interval default
// (168h = weekly; plan 20261109-employee-ledger leaf 04-ops/01).
const DefaultLedgerIntervalHours = 168

// NormalizeLedgerDefaults clamps invalid [ledger] values to defaults at
// the load boundary so every consumer sees final values: a non-positive
// interval_hours falls back to DefaultLedgerIntervalHours. AutoRepair's
// zero value (false) is the shipped default — no clamping.
func NormalizeLedgerDefaults(c *LedgerConfig) {
	if c.IntervalHours <= 0 {
		c.IntervalHours = DefaultLedgerIntervalHours
	}
}

// AwarenessConfig is the [awareness] table (plan 20261110-situational D1):
// the employee situational-awareness feed (moment block: local time,
// weather risk alerts, day-state + tone). Enabled defaults FALSE — opt-in
// per docs/agents/opt-in-defaults.md, so a daemon that never opts in
// renders byte-identical prompts. RefreshMinutes is the scheduler cadence
// for the weather-refresh/daystate-warm jobs.
//
//gendoc:section awareness
//gendoc:desc Employee situational-awareness feed (moment block): opt-in enable flag and scheduler refresh cadence in minutes.
//gendoc:example [awareness] enabled = true, refresh_minutes = 30
type AwarenessConfig struct {
	Enabled        bool `json:"enabled"         toml:"enabled"`
	RefreshMinutes int  `json:"refresh_minutes" toml:"refresh_minutes"`
}

// DefaultAwarenessRefreshMinutes is the [awareness] refresh cadence
// default (30 minutes; matches the weather cache TTL so a refresh never
// outlives its cached Outlook — plan 20261110-situational leaf 01/01).
const DefaultAwarenessRefreshMinutes = 30

// NormalizeAwarenessDefaults clamps invalid [awareness] values at the load
// boundary so every consumer sees final values: a non-positive
// refresh_minutes (0 means unset; negative is invalid) falls back to
// DefaultAwarenessRefreshMinutes. Enabled is NEVER forced — explicit
// true/false and the omitted-key default (false) are both honored
// (mirrors the LedgerConfig AutoRepair posture).
func NormalizeAwarenessDefaults(c *AwarenessConfig) {
	if c.RefreshMinutes <= 0 {
		c.RefreshMinutes = DefaultAwarenessRefreshMinutes
	}
}
