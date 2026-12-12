package config

// voice_omni_pin_test.go — bughunt 2026-12-11 cluster F4 (M20): the
// omni_system_instruction field is a REAL config selector on both
// [voice] and voice.employee_leg rows (row > global, the omni_voice
// chain — resolution pinned in internal/voice/omni_resolve_sysinstr_pin_test.go).
// This file pins the schema half: exact dual json+toml tags on both
// structs, and that a JSON5 config body carrying the key loads into the
// fields (the loader keys on tags, so a tag typo silently drops the
// operator's value). Untagged (ordinary test) per the wave-1 rule: the
// full gate-tagged suite repair is wave 2.

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOmniSystemInstructionFieldTagsPin(t *testing.T) {
	for _, tc := range []struct {
		kind  reflect.Type
		field string
	}{
		{reflect.TypeFor[VoiceConfig](), "OmniSystemInstruction"},
		{reflect.TypeFor[EmployeeLegConfig](), "OmniSystemInstruction"},
	} {
		f, ok := tc.kind.FieldByName(tc.field)
		if !ok {
			t.Fatalf("missing symbol %s.%s (F4 M20)", tc.kind.Name(), tc.field)
		}
		if got := f.Tag.Get("json"); got != "omni_system_instruction" {
			t.Errorf("%s.%s json tag = %q, want omni_system_instruction", tc.kind.Name(), tc.field, got)
		}
		if got := f.Tag.Get("toml"); got != "omni_system_instruction" {
			t.Errorf("%s.%s toml tag = %q, want omni_system_instruction", tc.kind.Name(), tc.field, got)
		}
		if f.Type.Kind() != reflect.String {
			t.Errorf("%s.%s kind = %v, want string", tc.kind.Name(), tc.field, f.Type.Kind())
		}
	}
}

func TestOmniSystemInstructionJSON5LoadPin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.json5")
	body := `{
  voice: {
    omni_system_instruction: "global instruction",
    employee_leg: [
      {
        employee: "row-emp",
        omni_system_instruction: "row instruction",
      },
      {
        employee: "bare-emp",
      },
    ],
  },
}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := LoadJSON5(path, &cfg); err != nil {
		t.Fatalf("LoadJSON5: %v", err)
	}
	if got := cfg.Voice.OmniSystemInstruction; got != "global instruction" {
		t.Fatalf("voice.omni_system_instruction = %q, want the global value", got)
	}
	if len(cfg.Voice.EmployeeLeg) != 2 {
		t.Fatalf("employee_leg rows = %d, want 2", len(cfg.Voice.EmployeeLeg))
	}
	if got := cfg.Voice.EmployeeLeg[0].OmniSystemInstruction; got != "row instruction" {
		t.Fatalf("employee_leg[0].omni_system_instruction = %q, want the row value", got)
	}
	if got := cfg.Voice.EmployeeLeg[1].OmniSystemInstruction; got != "" {
		t.Fatalf("employee_leg[1].omni_system_instruction = %q, want \"\" (absent = inherit)", got)
	}
}
