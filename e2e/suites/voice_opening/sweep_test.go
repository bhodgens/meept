//go:build e2e && opening_pending

// T1 - F1/F2 (CP1): the clip lifecycle classes and the sweeper, over a
// SEEDED store on disk. This is the one suite file that talks to the store
// directly: eviction is a filesystem contract (which .pcm+.json pairs
// survive), and the daemon/child never expose it over a wire.
//
// Contract quantities asserted:
//   - ClassPersistent entries are NEVER deleted (R7: "persistent cache").
//   - Keyed entries are LRU-bounded by SweepPolicy.MaxKeyed (default 500).
//   - Ephemeral entries are TTL-bounded by SweepPolicy.EphemeralTTL
//     (default 1h).
//   - SweepPolicy.Protect(text) is an absolute hold: a matching entry is
//     never deleted, even when over the LRU bound or past the TTL.
//   - Meta with an EMPTY Class (written before this tree) resolves to
//     ClassKeyed, so a pre-tree store is sweeper-safe with no migration.
//   - Touch refreshes the .pcm mtime so the LRU reads a real last-used
//     time, and the refreshed entry is the one that survives the next
//     Sweep.
package voiceopening

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/voice/clipstore"
)

// seedClip writes one clip pair into the store and pins its mtime (the LRU
// clock the sweeper reads).
func seedClip(t *testing.T, store *clipstore.Store, text, class string, mtime time.Time) string {
	t.Helper()
	key := openingKey(t, text)
	pcm := []byte("0123456789abcdef")
	err := store.Put(key, clipstore.Meta{
		Key:        key,
		Text:       text,
		Vendor:     "qwen3",
		Model:      "Qwen/Qwen3-TTS-test",
		Voice:      "vivian",
		SampleRate: 24000,
		Bytes:      int64(len(pcm)),
		CreatedAt:  mtime.UTC(),
		Class:      class,
	}, strings.NewReader(string(pcm)))
	if err != nil {
		t.Fatalf("seed clip %q: %v", text, err)
	}
	if err := os.Chtimes(filepath.Join(store.Dir(), key+".pcm"), mtime, mtime); err != nil {
		t.Fatalf("pin mtime for %q: %v", text, err)
	}
	return key
}

func storeHas(t *testing.T, store *clipstore.Store, key string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(store.Dir(), key+".pcm"))
	return err == nil
}

// TestOpeningSweep pins F1 + F2 over a real on-disk store.
func TestOpeningSweep(t *testing.T) {
	// F1 step 1: the class vocabulary and the pre-tree default. A Meta
	// written before this tree has no class; it MUST resolve to keyed so
	// an upgrade sweeps it under the LRU bound instead of leaking forever.
	t.Run("effective_class_defaults", func(t *testing.T) {
		if got := (clipstore.Meta{}).EffectiveClass(); got != clipstore.ClassKeyed {
			t.Errorf("Meta{}.EffectiveClass() = %q, want %q (empty class = written before this tree)",
				got, clipstore.ClassKeyed)
		}
		if got := (clipstore.Meta{Class: clipstore.ClassPersistent}).EffectiveClass(); got != clipstore.ClassPersistent {
			t.Errorf("persistent EffectiveClass() = %q, want %q", got, clipstore.ClassPersistent)
		}
		if got := (clipstore.Meta{Class: clipstore.ClassEphemeral}).EffectiveClass(); got != clipstore.ClassEphemeral {
			t.Errorf("ephemeral EffectiveClass() = %q, want %q", got, clipstore.ClassEphemeral)
		}
		// The class names are the on-disk JSON values; CP1 fixes them.
		for name, want := range map[string]string{
			clipstore.ClassPersistent: "persistent",
			clipstore.ClassKeyed:      "keyed",
			clipstore.ClassEphemeral:  "ephemeral",
		} {
			if name != want {
				t.Errorf("class constant = %q, want the CP1 wire value %q", name, want)
			}
		}
	})

	// F1/F2: one seeded store carrying all three classes plus a protected
	// keyed entry, swept with a 2-entry keyed bound and a 1h ephemeral TTL.
	t.Run("sweep_survival_and_deletion_sets", func(t *testing.T) {
		store := clipstore.NewStoreAt(t.TempDir())
		now := time.Now()

		const pickup = "Pickup line, this is the assistant."
		const protected = "Still there?"
		persistentKey := seedClip(t, store, pickup, clipstore.ClassPersistent, now.Add(-12*time.Hour))
		protectedKey := seedClip(t, store, protected, clipstore.ClassKeyed, now.Add(-10*time.Hour))
		// Four ordinary keyed clips, oldest first: the bound is 2, so the
		// two OLDEST must go.
		kOld1 := seedClip(t, store, "keyed line one.", clipstore.ClassKeyed, now.Add(-4*time.Hour))
		kOld2 := seedClip(t, store, "keyed line two.", clipstore.ClassKeyed, now.Add(-3*time.Hour))
		kNew1 := seedClip(t, store, "keyed line three.", clipstore.ClassKeyed, now.Add(-2*time.Hour))
		kNew2 := seedClip(t, store, "keyed line four.", clipstore.ClassKeyed, now.Add(-1*time.Hour))
		// Ephemeral: one past the TTL, one inside it.
		eOld := seedClip(t, store, "campaign line, stale.", clipstore.ClassEphemeral, now.Add(-2*time.Hour))
		eFresh := seedClip(t, store, "campaign line, fresh.", clipstore.ClassEphemeral, now.Add(-5*time.Minute))

		stats, err := store.Sweep(context.Background(), clipstore.SweepPolicy{
			MaxKeyed:     2,
			EphemeralTTL: time.Hour,
			Protect: func(text string) bool {
				return text == protected
			},
		})
		if err != nil {
			t.Fatalf("Sweep: %v", err)
		}

		// Survival set (the contract, asserted on the filesystem).
		for _, keep := range []struct{ key, why string }{
			{persistentKey, "persistent (R7: never swept)"},
			{kNew1, "keyed, inside the LRU bound"},
			{kNew2, "keyed, newest"},
			{eFresh, "ephemeral, inside the TTL"},
			{protectedKey, "Protect(text) returned true"},
		} {
			if !storeHas(t, store, keep.key) {
				t.Errorf("clip %s was deleted, want kept: %s", keep.key[:12], keep.why)
			}
		}
		// Deletion set.
		for _, gone := range []struct{ key, why string }{
			{kOld1, "keyed, oldest beyond MaxKeyed=2"},
			{kOld2, "keyed, second oldest beyond MaxKeyed=2"},
			{eOld, "ephemeral, older than the 1h TTL"},
		} {
			if storeHas(t, store, gone.key) {
				t.Errorf("clip %s survived, want deleted: %s", gone.key[:12], gone.why)
			}
			if _, err := os.Stat(filepath.Join(store.Dir(), gone.key+".json")); err == nil {
				t.Errorf("clip %s meta sidecar survived the sweep (C2: pairs are removed together)", gone.key[:12])
			}
		}
		// The stats must agree with the filesystem, not just look plausible:
		// a sweeper that reports deletions it did not make (or misses ones
		// it did) is the failure mode this pins.
		if want, got := 2, stats.DeletedKeyed; got != want {
			t.Errorf("SweepStats.DeletedKeyed = %d, want %d (two oldest keyed entries)", got, want)
		}
		if want, got := 1, stats.DeletedEphemeral; got != want {
			t.Errorf("SweepStats.DeletedEphemeral = %d, want %d (one clip past the TTL)", got, want)
		}
		if stats.Protected < 1 {
			t.Errorf("SweepStats.Protected = %d, want >= 1 (the Protect(text) entry was seen)", stats.Protected)
		}
		if stats.Scanned < 8 {
			t.Errorf("SweepStats.Scanned = %d, want >= 8 (every seeded entry)", stats.Scanned)
		}
	})

	// F2/Touch: a cache HIT refreshes the LRU clock, so the touched entry is
	// the one the next sweep keeps.
	t.Run("touch_drives_lru", func(t *testing.T) {
		store := clipstore.NewStoreAt(t.TempDir())
		now := time.Now()
		keyA := seedClip(t, store, "alpha line.", clipstore.ClassKeyed, now.Add(-3*time.Hour))
		keyB := seedClip(t, store, "beta line.", clipstore.ClassKeyed, now.Add(-2*time.Hour))

		before, err := os.Stat(filepath.Join(store.Dir(), keyA+".pcm"))
		if err != nil {
			t.Fatalf("stat alpha: %v", err)
		}
		if err := store.Touch(keyA); err != nil {
			t.Fatalf("Touch(alpha): %v", err)
		}
		after, err := os.Stat(filepath.Join(store.Dir(), keyA+".pcm"))
		if err != nil {
			t.Fatalf("stat alpha after Touch: %v", err)
		}
		if !after.ModTime().After(before.ModTime()) {
			t.Fatalf("Touch did not refresh the .pcm mtime (%v -> %v); the LRU reads mtime, so a hit would still look cold",
				before.ModTime(), after.ModTime())
		}

		if _, err := store.Sweep(context.Background(), clipstore.SweepPolicy{MaxKeyed: 1}); err != nil {
			t.Fatalf("Sweep after Touch: %v", err)
		}
		if !storeHas(t, store, keyA) {
			t.Errorf("touched clip %s was evicted; Touch must make it the most-recently-used entry", keyA[:12])
		}
		if storeHas(t, store, keyB) {
			t.Errorf("clip %s survived; the untouched, older entry is the LRU victim", keyB[:12])
		}
	})

	// F1 default bound: a zero policy means 500 keyed / 1h ephemeral, and a
	// zero policy must never touch a persistent or protected entry.
	t.Run("zero_policy_defaults", func(t *testing.T) {
		store := clipstore.NewStoreAt(t.TempDir())
		now := time.Now()
		persistentKey := seedClip(t, store, "zero policy pickup.", clipstore.ClassPersistent, now.Add(-48*time.Hour))
		oldEphemeral := seedClip(t, store, "zero policy stale campaign.", clipstore.ClassEphemeral, now.Add(-3*time.Hour))
		stats, err := store.Sweep(context.Background(), clipstore.SweepPolicy{})
		if err != nil {
			t.Fatalf("Sweep(zero policy): %v", err)
		}
		if !storeHas(t, store, persistentKey) {
			t.Errorf("persistent clip deleted under the default policy")
		}
		if storeHas(t, store, oldEphemeral) {
			t.Errorf("ephemeral clip 3h old survived the default 1h TTL")
		}
		if stats.DeletedEphemeral != 1 {
			t.Errorf("SweepStats.DeletedEphemeral = %d, want 1 under the default TTL", stats.DeletedEphemeral)
		}
	})
}
