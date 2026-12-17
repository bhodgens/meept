package daemon

// voice_keys_clone_test.go — 00T GATE tests for F2 (master.md C3): the
// keysWire clone-source fields + the empty-fields BYTE-COMPAT pin.
//
// TESTS ONLY. RED by design: keysWire.CloneWAV / keysWire.CloneRefText
// are undefined today; leaf 02 adds them and these gates turn GREEN with
// ZERO edits here.
//
// Pinned surface (C3, verbatim):
//   CloneWAV     string `json:"clone_wav,omitempty"`
//   CloneRefText string `json:"clone_ref,omitempty"`
// House rule (voicechild/keys.go:45 comment block): the child decoder's
// mirror tags must stay BYTE-EXACT — pinned here against
// voicechild.KeysFrame. Neither side carries the fields today; leaf 02
// adds BOTH halves (daemon keysWire + child KeysFrame mirror) before
// this package can even compile past the RED.
//
// Byte-compat golden: produced against HEAD PRE-state (commit 95b1f84ad)
// by marshaling the zero-value keysWire struct BEFORE any clone fields
// existed — captured once via a throwaway generator, deleted after.
// With clone fields unset (omitempty), json.Marshal(keysWire{}) MUST
// equal these exact bytes forever: no renames, no reorderings that move
// a non-omitempty field after an omitempty one is fine, but ANY wire-key
// change fails the pin.

import (
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/voicechild"
)

// keysWireCloneGoldenHex is the hex of json.Marshal of the PRE-change
// zero-value daemon keysWire (HEAD 95b1f84ad, no clone fields). It
// decodes to exactly the mandatory keys-wire fields in declaration
// order: call_id, event, stt_key, tts_key, stt_vendor, stt_model,
// stt_base_url, tts_vendor, tts_model, tts_base_url, tts_voice,
// turn_confirm_ms, min_turn_words, exempt_phrases, tts_ref_hash.
const keysWireCloneGoldenHex = "7b2263616c6c5f6964223a22222c226576656e74223a22222c227374745f6b6579223a22222c227474735f6b6579223a22222c227374745f76656e646f72223a22222c227374745f6d6f64656c223a22222c227374745f626173655f75726c223a22222c227474735f76656e646f72223a22222c227474735f6d6f64656c223a22222c227474735f626173655f75726c223a22222c227474735f766f696365223a22222c227475726e5f636f6e6669726d5f6d73223a302c226d696e5f7475726e5f776f726473223a302c226578656d70745f70687261736573223a6e756c6c2c227474735f7265665f68617368223a22227d"

// TestKeysWireCloneFields pins the two new daemon keysWire fields:
// presence, type, EXACT json tags with omitempty (the additive/absent-
// legacy convention of the Omni*/OpeningArmed blocks — keys.go:206
// precedent), and the clone_wav/clone_ref key names on the marshaled
// bytes when set.
func TestKeysWireCloneFields(t *testing.T) {
	fWav, found := reflect.TypeOf(keysWire{}).FieldByName("CloneWAV")
	if !found {
		t.Fatal("RED (F2, leaf 02): keysWire has no CloneWAV field (undefined: CloneWAV)")
	}
	fRef, found := reflect.TypeOf(keysWire{}).FieldByName("CloneRefText")
	if !found {
		t.Fatal("RED (F2, leaf 02): keysWire has no CloneRefText field (undefined: CloneRefText)")
	}
	for _, tc := range []struct {
		label string
		f     reflect.StructField
		tag   string
	}{
		{"CloneWAV", fWav, "clone_wav,omitempty"},
		{"CloneRefText", fRef, "clone_ref,omitempty"},
	} {
		if tc.f.Type.Kind() != reflect.String {
			t.Errorf("keysWire.%s type = %s, want string", tc.label, tc.f.Type)
		}
		if got := tc.f.Tag.Get("json"); got != tc.tag {
			t.Errorf("keysWire.%s json tag = %q, want %q (C3 verbatim)", tc.label, got, tc.tag)
		}
	}

	// Mirror rule (byte-exact daemon<->child tags): the child decoder
	// struct already declares the pair; the daemon half must match.
	for _, tc := range []struct {
		daemon string
		child  string
		tag    string
	}{
		{"CloneWAV", "CloneWAV", "clone_wav,omitempty"},
		{"CloneRefText", "CloneRefText", "clone_ref,omitempty"},
	} {
		cf, ok := reflect.TypeOf(voicechild.KeysFrame{}).FieldByName(tc.child)
		if !ok {
			t.Fatalf("voicechild.KeysFrame has no %s mirror field", tc.child)
		}
		if got := cf.Tag.Get("json"); got != tc.tag {
			t.Errorf("child KeysFrame.%s json tag = %q, want %q (BYTE-EXACT mirror rule, keys.go:45)", tc.child, got, tc.tag)
		}
	}

	// Set fields => the json keys appear with the pinned names.
	kw := keysWire{CloneWAV: "/home/u/.meept/voices/caimlas.wav", CloneRefText: "The quick brown fox."}
	b, err := json.Marshal(kw)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal own bytes: %v", err)
	}
	if m["clone_wav"] != "/home/u/.meept/voices/caimlas.wav" {
		t.Errorf("wire clone_wav = %v, want the set path", m["clone_wav"])
	}
	if m["clone_ref"] != "The quick brown fox." {
		t.Errorf("wire clone_ref = %v, want the set ref_text", m["clone_ref"])
	}
}

// TestKeysWireEmptyByteIdentical is the legacy pin (F2): a keysWire
// marshaled with the clone fields UNSET must be byte-for-byte the PRE-
// change golden — an unconfigured (or preset/non-clone) call's keys line
// never grows clone_wav/clone_ref, so old children see today's bytes
// exactly. Fails if the fields lack omitempty, are renamed, or any
// non-omitempty field joins them.
func TestKeysWireEmptyByteIdentical(t *testing.T) {
	golden, err := hex.DecodeString(keysWireCloneGoldenHex)
	if err != nil {
		t.Fatalf("golden hex corrupt (test defect): %v", err)
	}
	b, err := json.Marshal(keysWire{})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != string(golden) {
		t.Errorf("zero keysWire bytes drifted from the PRE-clone HEAD golden:\n got: %s\nwant: %s", b, golden)
	}
	// Belt on the raw substring: the clone keys are ABSENT, not empty.
	for _, k := range []string{`"clone_wav"`, `"clone_ref"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("unset clone line carries %s (omitempty violated): %s", k, b)
		}
	}
	// And explicitly-empty values must ALSO omit (omitempty posture,
	// not just never-set): setting "" is indistinguishable from legacy.
	b2, err := json.Marshal(keysWire{CloneWAV: "", CloneRefText: ""})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b2) != string(golden) {
		t.Errorf("keysWire with EMPTY clone fields != golden bytes (omitempty posture broken):\n got: %s\nwant: %s", b2, golden)
	}
}
