package daemon

// Daemon-side haru-leg wiring (plan 20261129-haru-voice-leg, master.md CH5
// answer to CH2; leaf 05-daemon-wiring.md). Owns:
//
//   - haruLegAdmitted: the ONE admission predicate for the local haru
//     (speech.cpp duplex) leg, consulted ONLY by the keys builder
//     (voice_keys.go sendKeysFrame -> the emission block after
//     resolveOmniLeg). Admission is independent of the omni posture chain
//     EXCEPT for the omni-precedence tiebreak: omni wins ties, haru is the
//     local-duplex ALTERNATIVE, not a stacking.
//   - haruCardBlob: the compact HaruCardConfig JSON the keys line carries
//     as haru_card (HaruCardConfig.MarshalJSON renders with empty values
//     omitted — the zero-value card blob is "{}" and the whole selector
//     goes omitempty-absent on the wire).
//
// Truth table (CH5; the gate pins it exactly):
//
//	voice.haru.enabled                              required (else never)
//	employee_leg[employee].haru == nil              -> inherit global enabled
//	employee_leg[employee].haru == true             -> admit even when global off
//	employee_leg[employee].haru == false            -> refuse even when global on
//	BinaryPath AND ModelPath non-empty              required (leaf 03 refuses
//	                                                  the spawn without them)
//	omni admitted for the same call                 -> haru NEVER (precedence)
//
// Log discipline (CH2/T9): the predicate resolves PATH material
// (binary/model/voice-ref) and the CARD BLOB — none of it is ever logged.
// Telemetry names only; the keys line's own redaction (child-side
// KeysFrame String/LogValue) covers display. The daemon additionally never
// logs the card blob at INFO (self-verification checklist).

import (
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/internal/config"
)

// haruLegAdmitted reports whether THIS call (employee + leg) admits to the
// local haru leg. omniAdmitted is the caller's already-resolved omni
// decision (resolveOmniLeg's outcome): omni precedence wins ties — an
// omni-admitted call never also carries the haru selectors (the local
// duplex leg is the alternative, not a stacking).
//
// The predicate is pure config resolution in the ResolveProfile
// row-precedence style (profile.go:90): the employee_leg row's tri-state
// Haru pointer beats the global voice.haru.enabled; nil inherits. A
// hand-built config that never set the haru block lands on Enabled=false —
// the leg-absent default, so legacy configs never admit (the R5
// byte-identity posture holds end to end).
func (w *VoiceWiring) haruLegAdmitted(cfg config.VoiceConfig, employeeID, leg string, omniAdmitted bool) bool {
	// Omni precedence (CH5): omni wins ties; a hosted-admitted call never
	// fans out to the local duplex engine too.
	if omniAdmitted {
		return false
	}
	// Per-employee tri-state (CH1, FreshSession pointer pattern): an
	// explicit true/false is this employee's override in BOTH directions —
	// an explicit true admits even when the global block is off (the
	// per-employee opt-in), an explicit false is the escape hatch from a
	// global opt-in. Nil row (or no row at all) falls through to the
	// global gate.
	for i := range cfg.EmployeeLeg {
		if cfg.EmployeeLeg[i].Employee == employeeID && cfg.EmployeeLeg[i].Haru != nil {
			if !*cfg.EmployeeLeg[i].Haru {
				return false
			}
			// Pool configured (CH5): leaf 03's spawn path requires BOTH
			// paths; a half-configured block never admits (fail-closed),
			// even on an explicit row opt-in.
			if cfg.Haru.BinaryPath == "" || cfg.Haru.ModelPath == "" {
				return false
			}
			return true
		}
	}
	// Global gate: the block must be switched on. A disabled/absent block
	// stays zero-value (CH1) — no phantom admission for old configs.
	if !cfg.Haru.Enabled {
		return false
	}
	// Pool configured (CH5): leaf 03's spawn path requires BOTH paths;
	// a half-configured block never admits (fail-closed).
	if cfg.Haru.BinaryPath == "" || cfg.Haru.ModelPath == "" {
		return false
	}
	return true
}

// HaruPoolConfigured reports whether the config admits ANY haru call
// shape - the same truth table as haruLegAdmitted, evaluated over the
// WHOLE config instead of one employee (bughunt 2026-11-30 H2): the
// global gate (enabled + both paths) OR any employee_leg row explicitly
// opted in (true) with both paths. This is the CHILD-side engine-pool
// mount predicate: a row-opted employee's call carries haru_addr on the
// keys wire even when the global flag is off, so a child that mounts
// the pool only on the global flag serves that call a dead dial and a
// silent cascade. Exported so cmd/meept-voice mounts off the SAME
// function - one truth table, one definition.
func HaruPoolConfigured(cfg config.VoiceConfig) bool {
	// Pool configured (CH5): the spawn path requires BOTH paths; a
	// half-configured block never mounts (fail-closed), even on an
	// explicit row opt-in.
	if cfg.Haru.BinaryPath == "" || cfg.Haru.ModelPath == "" {
		return false
	}
	if cfg.Haru.Enabled {
		return true
	}
	// The per-employee opt-in: any row explicitly true admits (the
	// same tri-state haruLegAdmitted resolves per call).
	for i := range cfg.EmployeeLeg {
		if cfg.EmployeeLeg[i].Haru != nil && *cfg.EmployeeLeg[i].Haru {
			return true
		}
	}
	return false
}

// haruCardBlob renders the RESOLVED HaruCardConfig as the compact JSON the
// keys line carries as haru_card. Resolution applies the same frozen
// defaults the load-boundary normalization pass applies (schema.go
// NormalizeVoiceAcousticDefaults) so a hand-built config that skipped the
// normalize pass still emits a speech.cpp-valid card: language defaults to
// "en" (REQUIRED by speech.cpp cards), inject-mode-level defaults are NOT
// forced here (temperature/duck/inject ride their own selectors and the
// child/leaf-04 defaults cover absent). EopBias stays 0.0 unless config
// set it — the spike's +0.5 is a RECOMMENDED tuning value (06 docs), never
// a code default (leaf T4 note).
//
// Compact: HaruCardConfig.MarshalJSON (leaf 01) omits empty values, so a
// fully-empty card marshals as "{}". The blob is BLOB material: it moves
// into the outgoing keys line ONLY — never a log line at INFO (the debug
// presence family covers observability), never a bus payload.
func (w *VoiceWiring) haruCardBlob(cfg config.VoiceConfig, employeeID string) string {
	card := cfg.Haru.Card
	if card.Language == "" {
		card.Language = config.DefaultHaruCardLanguage
	}
	b, err := json.Marshal(card)
	if err != nil {
		// MarshalJSON is total over the struct (map of scalars) — this is
		// unreachable in practice; fail-soft to an empty object so a
		// marshaling surprise never breaks the keys emission.
		w.logger.Debug("voice wiring: haru card marshal failed; sending empty card",
			"err", err)
		return "{}"
	}
	return string(b)
}

// haruAddr renders the RANGE-HEAD loopback ws:// URL for the haru engine
// pool (CH5 note): ws://127.0.0.1:<BasePort>. The daemon names the range
// head only — the child's pool Acquire picks the concrete instance at
// attach time — which keeps the daemon instance-agnostic and the keys
// line stable. A non-positive BasePort (hand-built config that skipped the
// normalize pass) falls back to DefaultHaruBasePort, the same frozen
// number the load boundary would have applied.
func haruAddr(cfg config.VoiceConfig) string {
	port := cfg.Haru.BasePort
	if port <= 0 {
		port = config.DefaultHaruBasePort
	}
	return fmt.Sprintf("ws://127.0.0.1:%d", port)
}
