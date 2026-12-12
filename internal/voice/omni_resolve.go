package voice

// Omni mode resolution (plan 20261128-voice-omni-leg, C-O1/C-O2; gate
// owner 04-director-lane, T2). Mirrors the profile.go resolution chain
// (tts_voice precedent): per-turn override > employee_leg row > global
// [voice] default. The per-turn override is a NAMED parameter on
// ResolveOmniMode (the least-invasive shape the gate pins; an empty
// string means "no override this turn").

import (
	"github.com/bhodgens/meept/internal/config"
)

// C-O1 inject-mode wire strings. The values are the contract's wire
// vocabulary; the config enum validation (internal/config) accepts
// exactly these plus the empty default.
const (
	// OmniInjectParaphrase: the director reply is appended as a text
	// turn; the hosted model voices it in its own words.
	OmniInjectParaphrase = "paraphrase"
	// OmniInjectVerbatim: the reply must be spoken exactly (C-O5
	// hybrid duck + local-TTS mechanism).
	OmniInjectVerbatim = "verbatim"
)

// C-O7 router policy values (A3). Same enum posture as the inject mode.
const (
	OmniRouterNative   = "native"
	OmniRouterDirector = "director"
	OmniRouterAuto     = "auto"
)

// OmniProfile is one call's resolved omni-leg selection (the resolved
// half of C-O2's omni selectors minus the key/base-url material, which
// rides the models.json5 registry resolution in the daemon wiring).
// InjectMode carries the effective wire mode for every inject frame the
// call's loop emits.
type OmniProfile struct {
	// Provider / Model resolve through the SAME row-first chain as the
	// OmniModelRef lane (employee_leg row > global) so no reader ever
	// gets global-over-row from these fields. NOTE: they carry the
	// raw [voice] selector names as configured — the omni keys lane
	// resolves the actual models.json5 row through
	// OmniModelRef/llm.ResolveModelRef, and stamps the child's adapter
	// vendor via daemon.omniAdapterVendor (H19), NOT through these
	// fields.
	Provider   string
	Model      string
	InjectMode string
	Voice      string
	// SystemInstruction is the hosted session's system instruction
	// (row > global, the omni_voice chain; "" = the adapter default).
	SystemInstruction string
	Router            string
	// RouterTimeoutMs is the C-O7 classifier budget. Tri-state truth:
	// the load boundary (NormalizeVoiceOmniDefaults) clamps the GLOBAL
	// non-positive value to DefaultOmniRouterTimeoutMs, but a row
	// pointer is kept as-is (explicit 0/NEGATIVE clamped to 0 at load),
	// and the talk loop treats ANY <= 0 resolved budget as the 400 ms
	// omniRouterTimeoutDefault (talkloop.go:1012-1014). So a row 0 and
	// a row negative both mean "default 400" at the consumer.
	RouterTimeoutMs int
}

// omniEntry resolves the employee_leg row for employeeID (the shared
// employeeEntry helper in profile.go), or nil.
func omniEntry(cfg config.VoiceConfig, employeeID string) *config.EmployeeLegConfig {
	return employeeEntry(cfg, employeeID)
}

// omniString resolves one omni string selector: the row's non-empty
// value wins, else the global, else the supplied default.
func omniString(row, global, def string) string {
	return firstNonEmpty(row, global, def)
}

// omniInt resolves one omni int selector: a non-nil row pointer wins
// (the tri-state pickInt semantics), else the global, else the default.
// Router-timeout tri-state TRUTH (L23): for omni_router_timeout_ms a
// row 0 is NOT "budget zero" — the load boundary clamps row negatives
// to 0 (NormalizeVoiceOmniDefaults) and the consumer treats ANY <= 0
// resolved budget as the 400 ms default (talkloop.go:1012-1014), so
// row 0 and row negative both mean "default", never a zero budget.
func omniInt(row *int, global, def int) int {
	if row != nil {
		return *row
	}
	if global != 0 {
		return global
	}
	return def
}

// ResolveOmni resolves one call's omni-leg profile per the documented
// precedence chain: employee_leg row > global [voice] > contract
// default (paraphrase mode, auto router, 400 ms router budget). An
// empty Provider means the call is cascade — consumers must treat a
// resolved-but-providerless profile as legacy (zero values ⇒ today's
// behavior). Pure config read (ResolveProfile shape): the daemon
// resolves it once per call at the wiring sites.
func ResolveOmni(cfg config.VoiceConfig, employeeID string) OmniProfile {
	entry := omniEntry(cfg, employeeID)
	var rowInject, rowRouter, rowVoice, rowSysInstr, rowProvider, rowModel string
	var rowTimeout *int
	if entry != nil {
		rowInject = entry.OmniInjectMode
		rowRouter = entry.OmniRouter
		rowVoice = entry.OmniVoice
		rowSysInstr = entry.OmniSystemInstruction
		rowProvider = entry.OmniProvider
		rowModel = entry.OmniModel
		rowTimeout = entry.OmniRouterTimeoutMs
	}
	p := OmniProfile{
		// Row > global for the provider/model selectors too (L23): the
		// SAME chain OmniModelRef runs — reading cfg.OmniProvider/
		// OmniModel only let a future reader resolve global-over-row.
		// These fields carry the configured selector names; the keys
		// lane resolves the registry row through OmniModelRef.
		Provider:   omniString(rowProvider, cfg.OmniProvider, ""),
		Model:      omniString(rowModel, cfg.OmniModel, ""),
		InjectMode: omniString(rowInject, cfg.OmniInjectMode, OmniInjectParaphrase),
		// Row > global per schema.go (the tts_voice chain); reading
		// cfg.OmniVoice only (the pre-fix shape) silently dropped the
		// per-employee clone id and every row-configured leg spoke the
		// adapter's vendor default (bughunt 2026-12-11, call-out).
		Voice:             omniString(rowVoice, cfg.OmniVoice, ""),
		SystemInstruction: omniString(rowSysInstr, cfg.OmniSystemInstruction, ""),
		Router:            omniString(rowRouter, cfg.OmniRouter, OmniRouterAuto),
		RouterTimeoutMs:   omniInt(rowTimeout, cfg.OmniRouterTimeoutMs, config.DefaultOmniRouterTimeoutMs),
	}
	return p
}

// ResolveOmniMode resolves the inject mode for ONE director dispatch:
// the per-turn override (a named parameter — the loop's reply-scoped
// mode; empty = no override) beats the employee_leg row, which beats
// the global default, which is paraphrase (C-O1). The exported seam the
// per-turn configuration (R3) rides.
func ResolveOmniMode(cfg config.VoiceConfig, employeeID, perTurn string) string {
	if perTurn != "" {
		return perTurn
	}
	return ResolveOmni(cfg, employeeID).InjectMode
}

// OmniModelRef builds the models.json5 model ref the daemon's omni keys
// resolution consults (the REAL config source behind the wiring's
// injectable omniModelRef seam — voice-omni-leg leaf 04/02): the
// employee_leg row's provider/model (row override first, the ResolveOmni
// chain shape), else the global [voice] omni_provider/omni_model.
// Returns "" when unset (the seam's no-ref = cascade contract, byte-
// identical legacy). The REF format is "provider/model" — exactly what
// llm.ResolveModelRef parses — so a global omni_provider without an
// omni_model resolves only when the provider row names the model
// itself; otherwise "" (cascade, fail-soft).
func OmniModelRef(cfg config.VoiceConfig, employeeID string) string {
	provider, model := cfg.OmniProvider, cfg.OmniModel
	if entry := employeeEntry(cfg, employeeID); entry != nil {
		provider = firstNonEmpty(entry.OmniProvider, provider)
		model = firstNonEmpty(entry.OmniModel, model)
	}
	if provider == "" {
		return ""
	}
	if model == "" {
		return ""
	}
	return provider + "/" + model
}

// ResolveAudioRetention resolves ONE call's C-O10 raw-audio retention
// (plan 20261128-voice-omni-leg A6) in the ResolveProfile
// row-precedence shape (profile.go:90): the employee_leg row
// (voice_audio_retention, "" = inherit) > the leg's global block. The
// AGENT.md frontmatter lane was NEVER IMPLEMENTED (the agent frontmatter
// parser has no voice_audio_retention key — filed-deferred
// 2026-12-11): the agentFrontmatter parameter is the reserved hook for
// it and every production caller passes ""; the employee_leg row is the
// REAL per-employee override. Leg
// selection: leg == LegLocal reads voice.local.record_audio (DEFAULT
// TRUE, preserving commit 85bf112bb); every hosted leg (phone/signal/
// omni/link) reads voice.hosted.record_audio (DEFAULT FALSE). The
// resolved boolean gates AUDIO FILES ONLY — text transcripts (C-O9)
// stay unconditional. "on"/"off" overrides win at the row layer; an
// unknown row value is a load-time validation error
// (config.ValidateVoiceOmni), so here it inherits (fail-soft to the
// block default, never a panic on a hand-built config). Pure config
// read: the daemon resolves once per call at the keys/recorder sites.
func ResolveAudioRetention(cfg config.VoiceConfig, employeeID, leg, agentFrontmatter string) bool {
	global := cfg.Hosted.RecordAudio
	if leg == LegLocal {
		global = cfg.Local.RecordAudio
	}
	override := func(s string) (bool, bool) {
		switch s {
		case config.VoiceRetentionOn:
			return true, true
		case config.VoiceRetentionOff:
			return false, true
		}
		return false, false
	}
	if v, ok := override(agentFrontmatter); ok {
		return v
	}
	if entry := employeeEntry(cfg, employeeID); entry != nil {
		if v, ok := override(entry.VoiceAudioRetention); ok {
			return v
		}
	}
	return global
}
