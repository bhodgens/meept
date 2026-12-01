//go:build opening_pending

package clipstore

// Unit-test gate T1 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP1, Test Gate rows F1/F2/F3). TESTS ONLY: the
// implementation leaf 01-clip-lifecycle.md lands the symbols. The build
// tag is lifted by that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP1  Meta.Class / Meta.Ref (additive, json omitempty) and
//	     Meta.EffectiveClass(): "" -> ClassKeyed, no key change, no
//	     migration.
//	CP1  SweepPolicy{MaxKeyed, EphemeralTTL, Protect} with the 0 ->
//	     500 keyed cap and 0 -> 1h ephemeral TTL sentinels.
//	CP1  SweepStats{Scanned, DeletedKeyed, DeletedEphemeral, Protected,
//	     Kept} and (*Store).Sweep(ctx, p).
//	CP1  ClassPersistent entries are NEVER swept; ClassKeyed is
//	     LRU-bounded (mtime is the last-used time); ClassEphemeral is
//	     TTL-bounded; Protect(text) == true is never deleted.
//	CP1  (*Store).Touch(key) refreshes the .pcm mtime with NO meta
//	     rewrite.
//	CP0  clipstore.ClipKey is FROZEN: a hardcoded hex vector for a fixed
//	     input, and class/ref are never key components (R2: a text
//	     change flips the key).
//
// Fixture shape follows store_test.go (Put + a temp dir store) and
// clipkey_contract_test.go (independent expected hex, never recomputed
// from the function under test).

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sweepGateMeta builds a Meta sidecar for one class. The Key/Bytes fields
// are stamped by Put; Text is what Protect sees.
func sweepGateMeta(text, class, ref string) Meta {
	return Meta{
		Text:       text,
		Vendor:     "qwen3",
		Model:      "qwen3-tts-flash",
		Voice:      "vivian",
		SampleRate: 16000,
		Class:      class,
		Ref:        ref,
	}
}

// sweepGatePut stores one 640-byte clip of the given class and ages its
// .pcm mtime by age (the LRU/TTL clock). Returns the clip key.
func sweepGatePut(t *testing.T, s *Store, text, class string, age time.Duration) string {
	t.Helper()
	key := ClipKey(text, "qwen3", "qwen3-tts-flash", "vivian", nil)
	pcm := bytes.Repeat([]byte{0x41}, 640)
	if err := s.Put(key, sweepGateMeta(text, class, "emp-1"), bytes.NewReader(pcm)); err != nil {
		t.Fatalf("put %s (%s): %v", text, class, err)
	}
	if age > 0 {
		ts := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(s.Dir(), key+".pcm"), ts, ts); err != nil {
			t.Fatalf("age %s: %v", key, err)
		}
	}
	return key
}

func sweepGateKeys(t *testing.T, s *Store) map[string]bool {
	t.Helper()
	keys, err := s.ListKeys()
	if err != nil {
		t.Fatalf("list keys: %v", err)
	}
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out
}

// TestMetaClassDefault pins CP1: the lifecycle class constants, the ""
// -> ClassKeyed resolution (a clip written before this tree), and the
// additive omitempty JSON shape.
func TestMetaClassDefault(t *testing.T) {
	if ClassPersistent != "persistent" || ClassKeyed != "keyed" || ClassEphemeral != "ephemeral" {
		t.Fatalf("CP1 class constants drifted: persistent=%q keyed=%q ephemeral=%q",
			ClassPersistent, ClassKeyed, ClassEphemeral)
	}

	cases := []struct {
		class string
		want  string
	}{
		{"", ClassKeyed},
		{ClassKeyed, ClassKeyed},
		{ClassPersistent, ClassPersistent},
		{ClassEphemeral, ClassEphemeral},
	}
	for _, c := range cases {
		if got := (Meta{Class: c.class}).EffectiveClass(); got != c.want {
			t.Errorf("EffectiveClass(%q) = %q, want %q (CP1: empty resolves to keyed)", c.class, got, c.want)
		}
	}

	// Additive + omitempty: an absent class/ref must not change the
	// pre-tree sidecar bytes (CP1/CP0: no migration).
	legacy, err := json.Marshal(Meta{Key: "k", Text: "t"})
	if err != nil {
		t.Fatalf("marshal legacy meta: %v", err)
	}
	for _, bad := range []string{`"class"`, `"ref"`} {
		if strings.Contains(string(legacy), bad) {
			t.Errorf("zero class/ref leaked %s into the sidecar: %s (CP1 omitempty)", bad, legacy)
		}
	}
	tagged, err := json.Marshal(Meta{Key: "k", Text: "t", Class: ClassEphemeral, Ref: "emp-1"})
	if err != nil {
		t.Fatalf("marshal classed meta: %v", err)
	}
	for _, want := range []string{`"class":"ephemeral"`, `"ref":"emp-1"`} {
		if !strings.Contains(string(tagged), want) {
			t.Errorf("classed meta missing %s: %s (CP1 json names)", want, tagged)
		}
	}
}

// TestSweepPersistentSurvives pins F1/CP1: ClassPersistent is never
// swept, however old and however tight the keyed cap.
func TestSweepPersistentSurvives(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	persistent := []string{
		sweepGatePut(t, s, "Pickup line one.", ClassPersistent, 48*time.Hour),
		sweepGatePut(t, s, "Pickup line two.", ClassPersistent, 24*time.Hour),
	}
	for i := 0; i < 3; i++ {
		sweepGatePut(t, s, "keyed repeat "+string(rune('a'+i)), ClassKeyed, time.Duration(4-i)*time.Hour)
	}

	stats, err := s.Sweep(context.Background(), SweepPolicy{MaxKeyed: 1})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if stats.Scanned < 5 {
		t.Errorf("Scanned = %d, want >= 5 (every pcm entry counted)", stats.Scanned)
	}
	if stats.Kept < len(persistent) {
		t.Errorf("Kept = %d, want >= %d persistent survivors", stats.Kept, len(persistent))
	}
	keys := sweepGateKeys(t, s)
	for _, k := range persistent {
		if !keys[k] {
			t.Errorf("persistent clip %s was swept (CP1: persistent is NEVER swept)", k)
		}
	}
}

// TestSweepKeyedLRU pins F2/CP1: keyed entries are LRU-bounded to
// MaxKeyed, with the .pcm mtime as the last-used clock.
func TestSweepKeyedLRU(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	oldest := sweepGatePut(t, s, "keyed oldest", ClassKeyed, 4*time.Hour)
	older := sweepGatePut(t, s, "keyed older", ClassKeyed, 3*time.Hour)
	newer := sweepGatePut(t, s, "keyed newer", ClassKeyed, 2*time.Hour)
	newest := sweepGatePut(t, s, "keyed newest", ClassKeyed, time.Hour)

	stats, err := s.Sweep(context.Background(), SweepPolicy{MaxKeyed: 2})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if stats.DeletedKeyed != 2 {
		t.Errorf("DeletedKeyed = %d, want 2 (CP1: keyed LRU keeps the newest MaxKeyed)", stats.DeletedKeyed)
	}
	keys := sweepGateKeys(t, s)
	for _, k := range []string{newest, newer} {
		if !keys[k] {
			t.Errorf("recent keyed clip %s was swept; the newest MaxKeyed must survive", k)
		}
	}
	for _, k := range []string{oldest, older} {
		if keys[k] {
			t.Errorf("stale keyed clip %s survived MaxKeyed=2", k)
		}
	}
}

// TestSweepEphemeralTTL pins F2/CP1: ephemeral entries past the TTL are
// deleted, fresh ones are kept, and the 0 sentinel means the 1h default.
func TestSweepEphemeralTTL(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	stale := sweepGatePut(t, s, "campaign opening", ClassEphemeral, 2*time.Hour)
	fresh := sweepGatePut(t, s, "one-call opening", ClassEphemeral, time.Minute)

	stats, err := s.Sweep(context.Background(), SweepPolicy{EphemeralTTL: time.Hour})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if stats.DeletedEphemeral != 1 {
		t.Errorf("DeletedEphemeral = %d, want 1", stats.DeletedEphemeral)
	}
	keys := sweepGateKeys(t, s)
	if keys[stale] {
		t.Errorf("ephemeral clip older than the TTL survived: %s", stale)
	}
	if !keys[fresh] {
		t.Errorf("fresh ephemeral clip was swept: %s", fresh)
	}

	// CP1 sentinel: EphemeralTTL 0 resolves to 1h.
	s2 := NewStoreAt(t.TempDir())
	stale2 := sweepGatePut(t, s2, "campaign opening two", ClassEphemeral, 2*time.Hour)
	if _, err := s2.Sweep(context.Background(), SweepPolicy{}); err != nil {
		t.Fatalf("sweep with zero policy: %v", err)
	}
	if sweepGateKeys(t, s2)[stale2] {
		t.Error("EphemeralTTL 0 must mean the 1h default (CP1), so a 2h-old ephemeral clip is gone")
	}
}

// TestSweepProtected pins F1/CP1: Protect(text) == true is never deleted
// and is counted as Protected.
func TestSweepProtected(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	protected := sweepGatePut(t, s, "lane pool line", ClassKeyed, 10*time.Hour)
	sweepGatePut(t, s, "fresh keyed", ClassKeyed, time.Minute)

	stats, err := s.Sweep(context.Background(), SweepPolicy{
		MaxKeyed: 1,
		Protect:  func(text string) bool { return text == "lane pool line" },
	})
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if stats.Protected != 1 {
		t.Errorf("Protected = %d, want 1 (CP1: a protected text is never deleted)", stats.Protected)
	}
	if stats.DeletedKeyed != 0 {
		t.Errorf("DeletedKeyed = %d, want 0 (the only over-cap candidate was protected)", stats.DeletedKeyed)
	}
	if !sweepGateKeys(t, s)[protected] {
		t.Error("protected clip was deleted")
	}
}

// TestStoreTouch pins F3/CP1: Touch refreshes the .pcm mtime (the LRU
// clock a cache HIT feeds) with no meta rewrite.
func TestStoreTouch(t *testing.T) {
	s := NewStoreAt(t.TempDir())
	key := sweepGatePut(t, s, "Just a sec.", ClassKeyed, 2*time.Hour)
	path := filepath.Join(s.Dir(), key+".pcm")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat before touch: %v", err)
	}
	_, metaBefore, err := s.Get(key)
	if err != nil {
		t.Fatalf("get before touch: %v", err)
	}

	if err := s.Touch(key); err != nil {
		t.Fatalf("Touch(%s): %v", key, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after touch: %v", err)
	}
	if !after.ModTime().After(before.ModTime()) {
		t.Errorf("Touch did not advance the .pcm mtime: before %s after %s (CP1: LRU needs a real last-used time)",
			before.ModTime(), after.ModTime())
	}
	if age := time.Since(after.ModTime()); age > time.Minute {
		t.Errorf("Touch left the mtime %s old; want a fresh stamp", age)
	}

	_, metaAfter, err := s.Get(key)
	if err != nil {
		t.Fatalf("get after touch: %v", err)
	}
	if metaAfter.Text != metaBefore.Text || metaAfter.Class != metaBefore.Class ||
		!metaAfter.CreatedAt.Equal(metaBefore.CreatedAt) {
		t.Errorf("Touch rewrote meta (CP1: no meta rewrite): before %+v after %+v", metaBefore, metaAfter)
	}
	if err := s.Touch(ClipKey("never stored", "v", "m", "v", nil)); err == nil {
		t.Error("Touch on a missing key must return an error, got nil")
	}
}

// TestClipKeyFrozen pins CP0: the C1 formula is untouched by this tree.
// The expected hex is hardcoded (independently computed), and the
// assertions prove class/ref are NOT key components while the text is
// (R2: a different text is a different clip key).
func TestClipKeyFrozen(t *testing.T) {
	const (
		text  = "Hey, this is Ava."
		vend  = "qwen3"
		model = "qwen3-tts-flash"
		voice = "vivian"
		// hex(sha256("v1" \x1f text \x1f vendor \x1f model \x1f voice
		//      \x1f hex(sha256(""))))
		want = "512744732e495729c98b0d0c8c187d37403a8c6d4a95f6982b1e916b9aec029c"
	)
	if got := ClipKey(text, vend, model, voice, nil); got != want {
		t.Fatalf("ClipKey frozen vector:\n got %s\nwant %s (CP0: ClipKey is FROZEN)", got, want)
	}
	if got := ClipKey(text, vend, model, voice, []byte{}); got != want {
		t.Errorf("nil vs empty refHash flipped the key: %s", got)
	}

	// Text is a key component; class and ref are not (they are not even
	// parameters of the frozen signature).
	if got := ClipKey("Hey, this is Ava!", vend, model, voice, nil); got == want {
		t.Error("a text change must flip the clip key (R2)")
	}
	frozen := Meta{Text: text, Class: ClassPersistent, Ref: "call-xyz"}
	if frozen.EffectiveClass() != ClassPersistent {
		t.Error("class must stay metadata-only (CP0: class is never a key component)")
	}
	if got := ClipKey(frozen.Text, vend, model, voice, nil); got != want {
		t.Errorf("metadata class/ref changed the key: %s", got)
	}
}
