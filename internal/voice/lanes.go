package voice

// Lane pools (plan 20261113-filler-clips leaf 05, root Contract C5
// FROZEN). Today every filler-class line the talk loop can speak lives in
// one of four ad-hoc shapes: voice.greeting (scalar), voice.filler
// (list), voice.silence_prompt (scalar, list-capable via
// voice.silence_prompt_lines), voice.fragment_clarify (scalar,
// list-capable via voice.fragment_clarify_lines). The farewell pool
// (voice.farewell) is new (R5). C5 makes every such line belong to
// exactly one enumerable lane set so the clip planner (leaf 02) can
// pre-render ALL of them at sidecar start: VoiceLanes resolves the
// five lanes for one employee and returns the deduplicated set;
// PickLine does the per-lane round-robin the talk loop already does
// for filler (the fillerIdx pattern, talkloop.go).
//
// Precedence ladder (per lane, C5): employee_leg row list > row scalar >
// global list > global scalar > shipped default — the row > global
// tri-state posture of ResolveAcoustics extended to list keys, where
// "set" for a list means NON-EMPTY (an empty/absent list never masks a
// lower layer; that is what keeps zero-config byte-identical: unset new
// keys leave the existing scalars binding, and the existing scalars keep
// their documented empty -> fallback chains at the talk-loop layer).
//
// Zero-config rule (internal/voice/AGENTS.md): a config with none of the
// new keys set resolves every EXISTING lane to exactly today's effective
// single-line pools (greeting = GreetingLine else Filler[0]; silence =
// the SilencePrompt scalar; fragment = the FragmentClarify scalar;
// empty scalars leave the lane empty and the talk loop keeps its legacy
// fallbacks — silence-empty -> filler round-robin, fragment-empty -> no
// clarify line). Only the new farewell lane lands on its non-empty
// shipped default.

import (
	"strings"

	"github.com/bhodgens/meept/internal/config"
)

// Lane names one filler-class pool the talk loop can speak from.
type Lane string

const (
	LaneGreeting Lane = "greeting"
	LaneFiller   Lane = "filler"
	LaneSilence  Lane = "silence"
	LaneFragment Lane = "fragment"
	LaneFarewell Lane = "farewell"
	// LaneOpening names the call-opening pool (plan
	// 20261130-voice-opening-prewarm CP2). It is deliberately NOT part
	// of laneOrder and never appears in VoiceLanes: VoiceLanes returns
	// []LaneLine, while the opening resolves to a CLASS-KEYED
	// map[string][]string (one pool per answer class plus the ""
	// fallback), so it has its own resolver below (addendum A1). The
	// constant exists so the consumer (leaf 03) can log/telemetry the
	// lane by name instead of a string literal.
	LaneOpening Lane = "opening"
)

// LaneLine is one speakable line tagged with the lane it belongs to.
// The pair (Lane, Text) is the dedup identity: a text shared across two
// lanes appears once per lane (clip keys are text-hashed, so the render
// set dedups again on its side).
type LaneLine struct {
	Lane Lane
	Text string
}

// laneOrder is the canonical emission order of VoiceLanes: greeting,
// filler, silence, fragment, farewell — the C5 key listing.
var laneOrder = []Lane{LaneGreeting, LaneFiller, LaneSilence, LaneFragment, LaneFarewell}

// resolveLanePool applies the C5 ladder to one lane: row list > row
// scalar > global list > global scalar > default. A list "counts as set"
// only when non-empty after whitespace filtering, so the shipped
// empty-list default never masks the scalar layers (back-compat rule).
func resolveLanePool(rowList []string, rowScalar string, globalList []string, globalScalar string, def []string) []string {
	if pool := cleanPool(rowList); len(pool) > 0 {
		return pool
	}
	if rowScalar != "" {
		return []string{rowScalar}
	}
	if pool := cleanPool(globalList); len(pool) > 0 {
		return pool
	}
	if globalScalar != "" {
		return []string{globalScalar}
	}
	return cleanPool(def)
}

// cleanPool drops empty/whitespace-only entries, preserving order.
// A speakable-line enumeration must not carry blank lines.
func cleanPool(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// VoiceLanes resolves the five filler-class lane pools for one employee
// (employeeID "" = the global config only, the employeeEntry convention)
// and returns the deduplicated set of every line any of those lanes can
// speak this session, in canonical lane order with each lane's pool order
// intact. Pure config read (ResolveProfile shape): no talk-loop state,
// safe to call at planner/reload time.
//
// Greeting special case (today's rule preserved, talkloop.go
// greetingLine): voice.greeting empty rules to the FIRST resolved filler
// line; an empty filler pool plus empty greeting leaves the lane empty
// (the greeting is filler-class, never hardcoded).
func VoiceLanes(cfg *config.Config, employeeID string) []LaneLine {
	if cfg == nil {
		return nil
	}
	v := cfg.Voice
	entry := employeeEntry(v, employeeID)

	filler := cleanPool(v.Filler)
	var greetingPool []string
	if strings.TrimSpace(v.GreetingLine) != "" {
		greetingPool = []string{v.GreetingLine}
	} else if len(filler) > 0 {
		greetingPool = []string{filler[0]}
	}

	var rowSilenceLines, rowFragmentLines, rowFarewell []string
	var rowSilenceScalar string
	if entry != nil {
		rowSilenceLines = entry.SilencePromptLines
		rowSilenceScalar = entry.SilencePrompt
		rowFragmentLines = entry.FragmentClarifyLines
		rowFarewell = entry.Farewell
	}
	silence := resolveLanePool(rowSilenceLines, rowSilenceScalar, v.SilencePromptLines, v.SilencePrompt, nil)
	// The fragment lane has no row scalar today (fragment_clarify never
	// carried a per-employee override), so the ladder skips that rung.
	fragment := resolveLanePool(rowFragmentLines, "", v.FragmentClarifyLines, v.FragmentClarify, nil)
	farewell := resolveLanePool(rowFarewell, "", v.Farewell, "", config.DefaultVoiceFarewellLines())

	pools := map[Lane][]string{
		LaneGreeting: greetingPool,
		LaneFiller:   filler,
		LaneSilence:  silence,
		LaneFragment: fragment,
		LaneFarewell: farewell,
	}
	var out []LaneLine
	for _, lane := range laneOrder {
		seen := map[string]bool{}
		for _, text := range pools[lane] {
			if seen[text] {
				continue
			}
			seen[text] = true
			out = append(out, LaneLine{Lane: lane, Text: text})
		}
	}
	return out
}

// VoiceOpeningLanes resolves the call-opening lane for one employee
// (plan 20261130-voice-opening-prewarm CP2, gate-pinned in addendum A1)
// as a CLASS-KEYED pool map: one pool per answer class named by
// voice.opening.branches, plus the "" key holding the class-agnostic
// fallback. A classifier answer of "" means "no class" and is handled by
// the consumer (leaf 03), never by this resolver; an unknown class is
// simply absent from the map so the consumer falls back to "".
//
// Ladder (C5 shape, the row > global posture): the "" pool is
//
//	row opening_lines (non-empty) > voice.opening.lines (non-empty)
//	> absent,
//
// and a class pool is voice.opening.branches[class] (non-empty) with NO
// per-row rung — CP2 has no per-row branches key. Every pool goes
// through cleanPool, so blank lines are never speakable.
//
// Enablement is NOT decided here: this is a pure resolution over the
// loaded config (ResolveProfile shape), and the caller (leaf 03/07)
// combines it with the resolved voice.opening.enabled / row tri-state.
// A zero config resolves to nil, which is what keeps an absent block's
// talk loop byte-identical to pre-tree. A row's tri-state opening=false
// is the one switch honored here — it is a per-employee hard off, so
// resolving pools for it would only invite a leak.
//
// The carrier is the whole *config.Config, matching VoiceLanes: the
// committed gate (internal/config/voice_opening_gate_test.go's sibling
// lanes_opening_gate_test.go) builds its fixture as &config.Config{} and
// the employee ladder needs the employee_leg rows under Voice anyway.
func VoiceOpeningLanes(cfg *config.Config, employeeID string) map[string][]string {
	if cfg == nil {
		return nil
	}
	v := cfg.Voice
	entry := employeeEntry(v, employeeID)
	var rowLines []string
	if entry != nil {
		if entry.Opening != nil && !*entry.Opening {
			return nil
		}
		rowLines = entry.OpeningLines
	}

	fallback := resolveLanePool(rowLines, "", v.Opening.Lines, "", nil)

	pools := make(map[string][]string, len(v.Opening.Branches)+1)
	for class, lines := range v.Opening.Branches {
		// "" is reserved for the class-agnostic fallback resolved
		// above; a branch literally keyed "" would shadow the ladder,
		// so it is skipped rather than merged.
		if class == "" {
			continue
		}
		if pool := cleanPool(lines); len(pool) > 0 {
			pools[class] = pool
		}
	}
	if len(fallback) > 0 {
		pools[""] = fallback
	}
	if len(pools) == 0 {
		return nil
	}
	return pools
}

// PickLine round-robins within one lane, the exact cursor semantics of
// today's fillerIdx (talkloop.go fillerLine): the cursor advances one
// per pick; a nil cursor takes the first line (one-shot consumers); an
// unknown/empty lane returns "" (the caller keeps its own fallback
// chain). The cursor domain is per-lane: callers keep one *int per lane
// (C5: "Pool selection = round-robin per lane with its own cursor").
func PickLine(lanes []LaneLine, lane Lane, cursor *int) string {
	var pool []string
	for _, ll := range lanes {
		if ll.Lane == lane {
			pool = append(pool, ll.Text)
		}
	}
	if len(pool) == 0 {
		return ""
	}
	if cursor == nil {
		return pool[0]
	}
	idx := *cursor % len(pool)
	if idx < 0 {
		idx += len(pool)
	}
	*cursor = idx + 1
	return pool[idx]
}
