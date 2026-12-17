package config

// voices_clone_test.go — 00T GATE tests for F1 (master.md C1, plan
// docs/plans/20261215-voice-clone-ensure): the voice.voices clone-source
// map on VoiceConfig + the CloneSource resolver helper.
//
// TESTS ONLY. RED by design: VoiceConfig.Voices, VoiceCloneSource and
// VoiceConfig.CloneSource are undefined today; leaf 01 implements them
// and these gates turn GREEN with ZERO edits here. Do NOT soften a gate
// to let an implementation pass — the gate is the contract.
//
// Pinned surface (00T "What This Leaf Exposes"):
//   - VoiceConfig gains: Voices map[string]VoiceCloneSource
//     `json:"voices" toml:"voices"`
//   - VoiceCloneSource{WAV string `json:"wav" toml:"wav"`;
//     RefText string `json:"ref_text" toml:"ref_text"`}
//   - func (v VoiceConfig) CloneSource(voiceID, home string) (VoiceCloneSource, bool)
//     — ok ONLY when voiceID has an entry AND the resolved wav exists on
//     disk (stat at call time; config load NEVER stats — C1).
//     WAV resolution: absolute stays absolute; "~/" expands under the
//     user home; relative joins <home>/voices/ (C1).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestVoicesSchema pins the json5 parse of the voice.voices map, the
// exact field/type (C1), and the dual json+toml tags on both the map
// field and the VoiceCloneSource struct.
func TestVoicesSchema(t *testing.T) {
	src := `
{
  voice: {
    enabled: true,
    voices: {
      "caimlas": { wav: "caimlas.wav", ref_text: "The quick brown fox." },
      "vc_nicodemus": { wav: "~/nicodemus.wav", ref_text: "Ref two." },
    },
  },
}
`
	var cfg Config
	if err := LoadJSON5Bytes([]byte(src), &cfg); err != nil {
		t.Fatalf("LoadJSON5Bytes voice.voices: %v", err)
	}
	if len(cfg.Voice.Voices) != 2 {
		t.Fatalf("VoiceConfig.Voices len = %d, want 2 (voice.voices map must parse into the config)", len(cfg.Voice.Voices))
	}
	got, ok := cfg.Voice.Voices["caimlas"]
	if !ok {
		t.Fatal(`Voices["caimlas"] missing — key must be the voice id verbatim`)
	}
	if got.WAV != "caimlas.wav" {
		t.Errorf("Voices[caimlas].WAV = %q, want %q", got.WAV, "caimlas.wav")
	}
	if got.RefText != "The quick brown fox." {
		t.Errorf("Voices[caimlas].RefText = %q, want %q", got.RefText, "The quick brown fox.")
	}

	// No voices key: nil map, zero behavior change (C1 additive rule).
	var plain Config
	if err := LoadJSON5Bytes([]byte(`{ voice: { enabled: true } }`), &plain); err != nil {
		t.Fatalf("LoadJSON5Bytes (no voices): %v", err)
	}
	if plain.Voice.Voices != nil {
		t.Errorf("Voices on a voice block WITHOUT the key = %#v, want nil (no load-time side effects)", plain.Voice.Voices)
	}

	// Tag pins (voice_fields_test.go reflection idiom): json+toml pair,
	// exact wire names from C1.
	vf, found := reflect.TypeOf(VoiceConfig{}).FieldByName("Voices")
	if !found {
		t.Fatal("VoiceConfig has no Voices field")
	}
	if vf.Type != reflect.TypeOf(map[string]VoiceCloneSource(nil)) {
		t.Errorf("VoiceConfig.Voices type = %s, want map[string]VoiceCloneSource", vf.Type)
	}
	assertDualTag(t, "VoiceConfig.Voices", vf, "voices")
	for name, want := range map[string][2]string{
		"WAV":     {"wav", "wav"},
		"RefText": {"ref_text", "ref_text"},
	} {
		f, found := reflect.TypeOf(VoiceCloneSource{}).FieldByName(name)
		if !found {
			t.Fatalf("VoiceCloneSource has no %s field", name)
		}
		assertDualTag(t, "VoiceCloneSource."+name, f, want[0], want[1])
	}

	// JSON round-trip shape of the source struct.
	b, err := json.Marshal(VoiceCloneSource{WAV: "a.wav", RefText: "r"})
	if err != nil {
		t.Fatalf("marshal VoiceCloneSource: %v", err)
	}
	if string(b) != `{"wav":"a.wav","ref_text":"r"}` {
		t.Errorf("VoiceCloneSource JSON = %s, want {\"wav\":\"a.wav\",\"ref_text\":\"r\"}", b)
	}
}

// assertDualTag checks a struct field carries the exact json (and toml)
// tags. wantToml defaults to wantJSON when omitted.
func assertDualTag(t *testing.T, label string, f reflect.StructField, wantJSON string, wantToml ...string) {
	t.Helper()
	tomlWant := wantJSON
	if len(wantToml) > 0 {
		tomlWant = wantToml[0]
	}
	if got := f.Tag.Get("json"); got != wantJSON {
		t.Errorf("%s json tag = %q, want %q", label, got, wantJSON)
	}
	if got := f.Tag.Get("toml"); got != tomlWant {
		t.Errorf("%s toml tag = %q, want %q", label, got, tomlWant)
	}
}

// TestWAVRelativeResolve pins CloneSource's resolution + stat contract
// (C1): relative => <home>/voices/<wav>, absolute unchanged, "~/..."
// expanded against the user home, missing file => ok=false (the voice is
// NOT a configured clone; the caller WARNs and skips the hook), unknown
// id => ok=false, nil map => ok=false. The home argument comes from the
// CALLER (daemon passes config.MeeptHome()) — never os.Getenv inside.
func TestWAVRelativeResolve(t *testing.T) {
	root := t.TempDir()
	voices := filepath.Join(root, "voices")
	if err := os.MkdirAll(voices, 0o755); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join(voices, "caimlas.wav")
	if err := os.WriteFile(rel, []byte("RIFFfake"), 0o644); err != nil {
		t.Fatal(err)
	}
	// "~/clone.wav" target: redirect the user home for this test only.
	home := t.TempDir()
	t.Setenv("HOME", home)
	tildeTarget := filepath.Join(home, "clone.wav")
	if err := os.WriteFile(tildeTarget, []byte("RIFFfake"), 0o644); err != nil {
		t.Fatal(err)
	}

	v := VoiceConfig{Voices: map[string]VoiceCloneSource{
		"caimlas":      {WAV: "caimlas.wav", RefText: "ref-a"},
		"absolute":     {WAV: rel, RefText: "ref-b"},
		"tilde":        {WAV: "~/clone.wav", RefText: "ref-c"},
		"missing":      {WAV: "ghost.wav", RefText: "ref-d"},
		"empty-wav":    {WAV: "", RefText: "ref-e"},
		"tilde-absent": {WAV: "~/ghost.wav", RefText: "ref-f"},
	}}

	t.Run("relative resolves under home/voices and stats ok", func(t *testing.T) {
		src, ok := v.CloneSource("caimlas", root)
		if !ok {
			t.Fatal("CloneSource(caimlas) ok=false — present entry + existing relative wav must resolve to a configured clone")
		}
		if want := filepath.Join(root, "voices", "caimlas.wav"); src.WAV != want {
			t.Errorf("resolved WAV = %q, want %q", src.WAV, want)
		}
		if src.RefText != "ref-a" {
			t.Errorf("RefText = %q, want %q (resolution must pass ref_text through)", src.RefText, "ref-a")
		}
	})

	t.Run("absolute path stays unchanged", func(t *testing.T) {
		src, ok := v.CloneSource("absolute", root)
		if !ok || src.WAV != rel {
			t.Fatalf("CloneSource(absolute) = (%q,%v), want (%q,true)", src.WAV, ok, rel)
		}
	})

	t.Run("tilde expands against the user home", func(t *testing.T) {
		src, ok := v.CloneSource("tilde", root)
		if !ok || src.WAV != tildeTarget {
			t.Fatalf("CloneSource(tilde) = (%q,%v), want (%q,true)", src.WAV, ok, tildeTarget)
		}
	})

	t.Run("missing file degrades to not-a-clone", func(t *testing.T) {
		if _, ok := v.CloneSource("missing", root); ok {
			t.Fatal("CloneSource(missing) ok=true — the file does not exist; C1 pins stat-at-call-time so a missing wav is NOT a configured clone (WARN + skip hook)")
		}
	})

	t.Run("tilde target absent is not-a-clone", func(t *testing.T) {
		if _, ok := v.CloneSource("tilde-absent", root); ok {
			t.Fatal("CloneSource(tilde-absent) ok=true — the ~/ path must be expanded THEN stat'd")
		}
	})

	t.Run("empty wav is not-a-clone", func(t *testing.T) {
		if _, ok := v.CloneSource("empty-wav", root); ok {
			t.Fatal("CloneSource(empty-wav) ok=true — an entry with no wav cannot seed an ensure")
		}
	})

	t.Run("unknown id is not-a-clone", func(t *testing.T) {
		if _, ok := v.CloneSource("serena", root); ok {
			t.Fatal("CloneSource(serena) ok=true — preset voices have no voices entry and must skip the hook (byte-identical legacy)")
		}
	})

	t.Run("zero VoiceConfig never panics", func(t *testing.T) {
		var zero VoiceConfig
		if _, ok := zero.CloneSource("caimlas", root); ok {
			t.Fatal("CloneSource on a zero VoiceConfig ok=true — nil map must read as not-a-clone")
		}
	})
}
