package clipstore

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Sweep defaults for a zero/negative policy value (Contract CP1). They
// live here, unexported: the caller (leaf 02 config -> leaf 07 dispatch)
// resolves real values and passes them as plain arguments, so this
// package never imports config for policy.
const (
	sweepDefaultMaxKeyed     = 500
	sweepDefaultEphemeralTTL = time.Hour
)

// SweepPolicy is the bounded-size policy for one Sweep pass. Zero values
// take the CP1 defaults; negative values clamp to the same defaults.
type SweepPolicy struct {
	// MaxKeyed caps ClassKeyed entries kept, newest first (LRU by .pcm
	// mtime). 0 -> 500.
	MaxKeyed int
	// EphemeralTTL is the maximum age of a ClassEphemeral entry. 0 -> 1h.
	EphemeralTTL time.Duration
	// Protect reports "never delete this text" (lane pools, pickup
	// lines). nil = no text-level protection. This is the exception
	// path; the real guarantee is ClassPersistent.
	Protect func(text string) bool
}

// SweepStats is one pass's accounting. Every scanned entry lands in
// exactly one of DeletedKeyed, DeletedEphemeral, Protected, or Kept.
type SweepStats struct {
	Scanned          int
	DeletedKeyed     int
	DeletedEphemeral int
	Protected        int
	Kept             int
}

// sweepEntry is one scanned clip: the key, its last-used stamp (.pcm
// mtime) and the class the sweeper acts on.
type sweepEntry struct {
	key   string
	mtime time.Time
}

// Sweep bounds the store's size (Contract CP1). It deletes ONLY
// ClassKeyed entries beyond MaxKeyed (oldest .pcm mtime first) and
// ClassEphemeral entries older than EphemeralTTL. ClassPersistent is
// NEVER deleted under any policy, and a clip whose meta Text satisfies
// Protect is never deleted either. Class/Ref are metadata only: no key
// is ever recomputed here.
//
// Corrupt or unreadable meta, and a pcm that cannot be stat'ed, count as
// Kept — the sweeper never deletes what it cannot classify. A lone .pcm
// with no sidecar is not returned by ListKeys and is therefore untouched
// (v1: removal of half-written files is a separate decision).
//
// PLAYBACK vs SWEEP (bughunt 2026-11-30 P1-3): Sweep may unlink a .pcm
// while a say is mid-playback. That is safe by POSIX unlink-while-open
// semantics and the pipeline RELIES on it: Store.Get returns an open
// *os.File, so the playing fd keeps the inode alive and the in-flight
// playback drains to its last byte; only the directory name goes. A NEW
// open of the same key after the sweep (repeat line, second call sharing
// the clip) misses the store and falls through to live re-synthesis —
// correct, never a failed call. No fd registry or open-count gate is
// needed: a hit Touches the .pcm mtime, so a recently played clip is the
// LAST LRU candidate, and the bounded classes (500 keyed / 1h ephemeral)
// keep the mid-playback window narrow. Nothing here coordinates with the
// player, and nothing may: the store is stateless over the filesystem.
//
// Sweep holds no lock and starts no goroutine: the store is stateless
// over the filesystem. ctx is checked between entries, so a cancelled
// pass returns the stats accumulated so far plus ctx.Err().
func (s *Store) Sweep(ctx context.Context, p SweepPolicy) (SweepStats, error) {
	var stats SweepStats
	if ctx == nil {
		ctx = context.Background()
	}
	maxKeyed := p.MaxKeyed
	if maxKeyed <= 0 {
		maxKeyed = sweepDefaultMaxKeyed
	}
	ttl := p.EphemeralTTL
	if ttl <= 0 {
		ttl = sweepDefaultEphemeralTTL
	}

	keys, err := s.ListKeys()
	if err != nil {
		return stats, err
	}

	var keyed, ephemeral []sweepEntry
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		stats.Scanned++
		pcmPath := filepath.Join(s.dir, key+pcmExt)
		st, err := os.Stat(pcmPath)
		if err != nil {
			stats.Kept++
			continue
		}
		meta, status := s.loadMeta(key)
		if status != metaOK {
			// Unclassifiable (corrupt/unreadable sidecar): keep it. A
			// later Get/Put already owns the corrupt-entry cleanup.
			stats.Kept++
			continue
		}
		if p.Protect != nil && p.Protect(meta.Text) {
			stats.Protected++
			stats.Kept++
			continue
		}
		switch meta.EffectiveClass() {
		case ClassPersistent:
			stats.Kept++
		case ClassEphemeral:
			ephemeral = append(ephemeral, sweepEntry{key: key, mtime: st.ModTime()})
		default: // ClassKeyed (and every unknown class, per EffectiveClass)
			keyed = append(keyed, sweepEntry{key: key, mtime: st.ModTime()})
		}
	}

	now := time.Now()
	for _, e := range ephemeral {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if now.Sub(e.mtime) <= ttl {
			stats.Kept++
			continue
		}
		if s.removeSweptPair(e.key) {
			stats.DeletedEphemeral++
		} else {
			stats.Kept++
		}
	}

	// LRU: the .pcm mtime is the last-used clock (Touch moves it on a
	// cache HIT), oldest first, so the first len(keyed)-MaxKeyed go.
	sort.Slice(keyed, func(i, j int) bool { return keyed[i].mtime.Before(keyed[j].mtime) })
	over := len(keyed) - maxKeyed
	for i, e := range keyed {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		if i < over {
			if s.removeSweptPair(e.key) {
				stats.DeletedKeyed++
				continue
			}
		}
		stats.Kept++
	}
	return stats, nil
}

// removeSweptPair deletes one clip pair and reports whether the pcm is
// gone. The pcm goes first (it is what ListKeys/Has key off), so a failed
// delete never leaves a sidecar advertising a clip that no longer exists.
// Unlinking while a reader holds the pcm open is safe and RELIED upon
// (bughunt 2026-11-30 P1-3, see Sweep): the open fd keeps the inode, the
// in-flight playback completes, and a fresh open of the path misses and
// re-renders. The meta delete is best-effort: an orphaned .json is a
// miss, and the next Put overwrites it.
func (s *Store) removeSweptPair(key string) bool {
	pcmPath := filepath.Join(s.dir, key+pcmExt)
	if err := os.Remove(pcmPath); err != nil && !os.IsNotExist(err) {
		return false
	}
	// The meta delete is best-effort: an orphaned .json reads as a miss
	// and the next Put overwrites it.
	removeIgnoring(filepath.Join(s.dir, key+metaExt))
	return true
}
