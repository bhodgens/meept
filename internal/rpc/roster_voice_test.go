package rpc

// roster_voice_test.go — RED gate tests for contract C1 (plan tree
// voice-agent-visibility, leaf 00T-go T1). Frozen wire keys: voice_legs
// (slice on employee rows), leg, tts_voice, haru. RosterVoiceLeg and
// RosterEntry.VoiceLegs do NOT exist yet — this file is the compile-RED
// gate that pins the shape 01-daemon must ship. Style mirrors
// roster_test.go (TestRosterEntry_JSONKeys + the M11 byte-identity pin).

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
)

// voicePtr is a tiny helper for the tri-state Haru pointer (nil = inherit).
func voicePtr(b bool) *bool { return &b }

// TestRosterEntry_VoiceKeysJSON pins leaf 00T T1: a fully-populated entry
// with two voice legs marshals the exact C1 key set — outer voice_legs,
// inner leg + tts_voice on both, haru ONLY on the leg that sets it (the
// second leg's nil Haru is wire-omitted).
func TestRosterEntry_VoiceKeysJSON(t *testing.T) {
	entry := RosterEntry{
		ID:             "companion",
		Name:           "companion",
		Type:           RosterTypeEmployee,
		Status:         "running",
		ActiveCount:    1,
		DailyCostCents: 42,
		Role:           "executor",
		Description:    "voice companion",
		Enabled:        true,
		VoiceLegs: []RosterVoiceLeg{
			{Leg: "local", TTSVoice: "vc_nicodemus", Haru: voicePtr(true)},
			{Leg: "phone", TTSVoice: "vc_secretary"},
		},
	}

	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal voice RosterEntry: %v", err)
	}

	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal voice row into key map: %v", err)
	}
	if _, present := got["voice_legs"]; !present {
		t.Fatalf("voice_legs key missing on a voice-bound row: %s", raw)
	}

	var legs []map[string]json.RawMessage
	if err := json.Unmarshal(got["voice_legs"], &legs); err != nil {
		t.Fatalf("voice_legs not an array: %v (%s)", err, got["voice_legs"])
	}
	if len(legs) != 2 {
		t.Fatalf("voice_legs length = %d, want 2 (config order preserved): %s", len(legs), got["voice_legs"])
	}
	// Order pin: the C1 rule is config order — legs[0] is the local row.
	if string(legs[0]["leg"]) != `"local"` || string(legs[1]["leg"]) != `"phone"` {
		t.Errorf("voice_legs order = %s, want [local, phone]", got["voice_legs"])
	}
	for i, want := range []struct {
		leg      string
		ttsVoice string
		hasHaru  bool
	}{
		{"local", "vc_nicodemus", true},
		{"phone", "vc_secretary", false},
	} {
		keys := make([]string, 0, len(legs[i]))
		for k := range legs[i] {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		wantKeys := []string{"leg", "tts_voice"}
		if want.hasHaru {
			wantKeys = append(wantKeys, "haru")
		}
		// DELTA 2026-12-08 (leaf 01): wantKeys must be sorted before the
		// equalStrings call — keys is sort.Strings'd above, so comparing
		// it against the unsorted [leg tts_voice haru] was unsatisfiable
		// by ANY implementation (leg 0 failed with identical key sets).
		// Intent is exact key-SET equality; sorting preserves it.
		sort.Strings(wantKeys)
		if !equalStrings(keys, wantKeys) {
			t.Errorf("leg %d keys = %v, want exactly %v (row %s)", i, keys, wantKeys, legs[i])
		}
		// DELTA 2026-12-08 (leaf 01): the old expected value was
		// `"`+want.leg+"`" — the trailing token is a backtick, so the
		// comparison demanded `"local<backtick>`, impossible for JSON
		// (always double-quoted) and contradicting the frozen daemon-side
		// wire string in internal/daemon/roster_voice_test.go:144. Fixed
		// the trailing quote; C1 key/value shape itself is unchanged.
		if string(legs[i]["leg"]) != `"`+want.leg+`"` {
			t.Errorf("leg %d leg = %s, want %q", i, legs[i]["leg"], want.leg)
		}
		if string(legs[i]["tts_voice"]) != `"`+want.ttsVoice+`"` {
			t.Errorf("leg %d tts_voice = %s, want %q", i, legs[i]["tts_voice"], want.ttsVoice)
		}
		if want.hasHaru && string(legs[i]["haru"]) != "true" {
			t.Errorf("leg %d haru = %s, want true", i, legs[i]["haru"])
		}
	}

	// Round-trip: decode must restore every field including the tri-state.
	var back RosterEntry
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal voice row round-trip: %v", err)
	}
	if len(back.VoiceLegs) != 2 {
		t.Fatalf("round-trip lost voice legs: %+v", back.VoiceLegs)
	}
	if back.VoiceLegs[0].Haru == nil || *back.VoiceLegs[0].Haru != true {
		t.Errorf("round-trip leg 0 haru = %v, want *true", back.VoiceLegs[0].Haru)
	}
	if back.VoiceLegs[1].Haru != nil {
		t.Errorf("round-trip leg 1 haru = %v, want nil (inherit)", *back.VoiceLegs[1].Haru)
	}
}

// TestRosterEntry_VoiceOmittedWhenEmpty pins R5 (the voice analogue of the
// M11 TestRosterEntry_AdditiveKeysOmittedWhenZero): a row with VoiceLegs
// nil AND a row with VoiceLegs []RosterVoiceLeg{} must both marshal
// BYTE-IDENTICAL to the same row with the field unset — compared as full
// row JSON, not key presence.
func TestRosterEntry_VoiceOmittedWhenEmpty(t *testing.T) {
	baseline := RosterEntry{
		ID: "bot-1", Name: "bot", Type: "bot", Status: "stopped", Enabled: true,
	}
	baseRaw, err := json.Marshal(baseline)
	if err != nil {
		t.Fatalf("marshal baseline RosterEntry: %v", err)
	}

	nilLegs := baseline
	nilLegs.VoiceLegs = nil
	nilRaw, err := json.Marshal(nilLegs)
	if err != nil {
		t.Fatalf("marshal nil-VoiceLegs row: %v", err)
	}
	if string(nilRaw) != string(baseRaw) {
		t.Errorf("nil VoiceLegs row not byte-identical to baseline:\n got %s\nwant %s", nilRaw, baseRaw)
	}

	emptyLegs := baseline
	emptyLegs.VoiceLegs = []RosterVoiceLeg{}
	emptyRaw, err := json.Marshal(emptyLegs)
	if err != nil {
		t.Fatalf("marshal empty-VoiceLegs row: %v", err)
	}
	if string(emptyRaw) != string(baseRaw) {
		t.Errorf("empty (non-nil) VoiceLegs row not byte-identical to baseline:\n got %s\nwant %s", emptyRaw, baseRaw)
	}

	// And the key must be absent, not merely empty, on the wire.
	var got map[string]json.RawMessage
	if err := json.Unmarshal(emptyRaw, &got); err != nil {
		t.Fatalf("unmarshal empty-VoiceLegs row: %v", err)
	}
	if _, present := got["voice_legs"]; present {
		t.Errorf("voice_legs key leaked on a voice-less row: %s", emptyRaw)
	}
}

// TestRosterHandler_StampsVoiceThroughMerge pins leaf 00T T3: handleRoster
// only stamps Type — an employee source row carrying VoiceLegs keeps the
// legs through the merge, and agent/bot source rows keep the key ABSENT on
// the wire (they never carry voice data per C1).
func TestRosterHandler_StampsVoiceThroughMerge(t *testing.T) {
	h := NewRosterHandler(RosterDeps{
		ListAgents: func() []RosterEntry {
			return []RosterEntry{{ID: "coder", Name: "coder", Status: "running", Enabled: true}}
		},
		ListBots: func() []RosterEntry {
			return []RosterEntry{{ID: "bot-nightly", Name: "nightly", Status: "paused", Enabled: true}}
		},
		ListEmployees: func() []RosterEntry {
			return []RosterEntry{{
				ID: "companion", Name: "companion", Status: "running", Enabled: true,
				VoiceLegs: []RosterVoiceLeg{{Leg: "local", TTSVoice: "vc_nicodemus", Haru: voicePtr(true)}},
			}}
		},
	})

	res, err := h.handleRoster(context.Background(), nil)
	if err != nil {
		t.Fatalf("handleRoster: %v", err)
	}
	body, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("response type = %T, want map[string]any", res)
	}
	rows, ok := body["agents"].([]RosterEntry)
	if !ok {
		t.Fatalf("agents type = %T, want []RosterEntry", body["agents"])
	}
	byID := make(map[string]RosterEntry, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}

	emp, ok := byID["companion"]
	if !ok {
		t.Fatalf("employee row missing from merged roster: %+v", rows)
	}
	if emp.Type != RosterTypeEmployee {
		t.Errorf("employee row Type = %q, want %q (merge stamp)", emp.Type, RosterTypeEmployee)
	}
	if len(emp.VoiceLegs) != 1 || emp.VoiceLegs[0].Leg != "local" ||
		emp.VoiceLegs[0].TTSVoice != "vc_nicodemus" ||
		emp.VoiceLegs[0].Haru == nil || *emp.VoiceLegs[0].Haru != true {
		t.Errorf("employee VoiceLegs lost/mangled through merge: %+v", emp.VoiceLegs)
	}

	wire, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal roster: %v", err)
	}
	var top struct {
		Agents []map[string]json.RawMessage `json:"agents"`
	}
	if err := json.Unmarshal(wire, &top); err != nil {
		t.Fatalf("unmarshal roster wire: %v", err)
	}
	if len(top.Agents) != 3 {
		t.Fatalf("wire row count = %d, want 3: %s", len(top.Agents), wire)
	}
	for _, row := range top.Agents {
		id := string(row["id"])
		_, hasVoice := row["voice_legs"]
		switch id {
		case `"companion"`:
			if !hasVoice {
				t.Errorf("employee row lost voice_legs on the wire: %v", row)
			}
		case `"coder"`, `"bot-nightly"`:
			if hasVoice {
				t.Errorf("non-employee row %s carries voice_legs (C1: employee rows only): %v", id, row)
			}
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
