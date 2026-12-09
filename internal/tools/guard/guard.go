// Package guard implements the edit-safety net: pre-image backups of
// files before an edit tool touches them, plus post-edit verify.
//
// Pure file I/O — no tool, config, or logging dependencies. Errors are
// returned to callers; callers log. All public methods are nil-receiver
// safe so callers can wire the guard without nil checks (C1/R6).
package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// maxBackups is the per-path retention cap (R3): the 20 newest backups
// for a given logical file path survive; older ones are pruned. The
// bound is PER PATH (full logical path, not basename — see backupKey),
// so total pool size is bounded at 20 × (number of distinct paths ever
// snapshotted).
const maxBackups = 20

// maxBaseLen caps the basename component of a backup key so the derived
// file name always fits a 255-byte name field even for long basenames
// (64 + 1 + 64 + 1 + 20 + 4 = 154 bytes). Uniqueness is carried by the
// hash suffix, not the basename.
const maxBaseLen = 64

// Guard stores pre-image backups under a single state dir. Create one
// with InitGuard (which installs it as Default) or by hand in tests.
type Guard struct {
	dir string
}

// Default is the process-wide guard, nil until InitGuard runs. All
// Default* wrappers are no-ops while it is nil (R6: CLI-only surfaces).
var Default *Guard

// InitGuard sets Default to a Guard rooted at dir. An invalid or empty
// dir is accepted here; Snapshot reports the failure at call time (R4)
// so construction never blocks tool wiring.
func InitGuard(dir string) {
	Default = &Guard{dir: dir}
}

// Snapshot writes the pre-image bytes to
// <dir>/<basename>.<sha256(full-path)>.<20-digit-unixnano>.bak, creating
// dir if needed, and prunes to the 20 newest backups for that same full
// path (per-path bound; see backupKey). It returns the backup path. A
// nil receiver is a no-op returning ("", nil). On error it returns
// ("", err); the backup is not created.
func (g *Guard) Snapshot(path string, pre []byte) (string, error) {
	if g == nil {
		return "", nil
	}
	key := backupKey(path)
	name := fmt.Sprintf("%s.%020d.bak", key, time.Now().UnixNano()) //nolint:predictableids // genuine filename timestamp, not an identifier; uniqueness asserted by gate tests

	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return "", fmt.Errorf("editguard: create backup dir %s: %w", g.dir, err)
	}
	bakPath := filepath.Join(g.dir, name)
	if err := os.WriteFile(bakPath, pre, 0o600); err != nil {
		return "", fmt.Errorf("editguard: write backup %s: %w", bakPath, err)
	}
	// Prune is best-effort: a failed prune must not fail the snapshot
	// itself (the safety copy is already on disk). A lapsed prune leaves
	// the pool growing unbounded, so the failure is operator-visible
	// (Warn, not Debug) and carries the dropped count and the path family.
	if dropped, err := g.pruneLocked(key); err != nil {
		slog.Warn("editguard: backup prune failed", "path", path, "dropped", dropped, "error", err)
	}
	return bakPath, nil
}

// Verify reads path and SHA256-compares it against want. A nil receiver
// skips verification (returns nil). On mismatch or read failure the
// error names the path and, on mismatch, the expected/actual short
// hashes, prefixed with "editguard".
func (g *Guard) Verify(path string, want []byte) error {
	if g == nil {
		return nil
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("editguard: verify read %s: %w", path, err)
	}
	wantSum := sha256.Sum256(want)
	gotSum := sha256.Sum256(got)
	if wantSum != gotSum {
		return fmt.Errorf("editguard: post-edit verify failed for %s: expected sha256:%s, actual sha256:%s",
			path, shortHash(wantSum), shortHash(gotSum))
	}
	return nil
}

// BackupsFor lists backup paths for path's full logical path, newest
// first. A nil receiver returns (nil, nil). A path that was never
// snapshotted returns an empty slice. Same-named files in different
// directories hold DISTINCT backup sets.
func (g *Guard) BackupsFor(path string) ([]string, error) {
	if g == nil {
		return nil, nil
	}
	key := backupKey(path)
	entries, err := os.ReadDir(g.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("editguard: list backups in %s: %w", g.dir, err)
	}
	var out []string
	prefix := key + "."
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".bak") {
			continue
		}
		out = append(out, filepath.Join(g.dir, name))
	}
	// Fixed-width zero-padded timestamps: lexical descending == numeric
	// descending == newest first.
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

// DefaultSnapshot snapshots via Default; no-op ("", nil) when Default
// is nil (R6).
func DefaultSnapshot(path string, pre []byte) (string, error) {
	return Default.Snapshot(path, pre)
}

// DefaultVerify verifies via Default; no-op nil when Default is nil (R6).
func DefaultVerify(path string, want []byte) error {
	return Default.Verify(path, want)
}

// BackupsForKey is BackupsFor for an already-derived backup key (no
// re-hashing). Used by pruneLocked.
func (g *Guard) BackupsForKey(key string) ([]string, error) {
	if g == nil {
		return nil, nil
	}
	entries, err := os.ReadDir(g.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("editguard: list backups in %s: %w", g.dir, err)
	}
	var out []string
	prefix := key + "."
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".bak") {
			continue
		}
		out = append(out, filepath.Join(g.dir, name))
	}
	// Fixed-width zero-padded timestamps: lexical descending == numeric
	// descending == newest first.
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

// pruneRemove is the removal seam used by pruneLocked; a variable so
// tests can inject removal failures deterministically.
var pruneRemove = os.Remove

// pruneLocked keeps only the maxBackups newest backups for key. It
// returns how many backups were dropped (0 when the pool is within the
// cap) alongside the error, so a failed prune can still report the
// surplus it would have removed.
func (g *Guard) pruneLocked(key string) (int, error) {
	backups, err := g.BackupsForKey(key)
	if err != nil {
		return 0, err
	}
	if len(backups) <= maxBackups {
		return 0, nil
	}
	dropped := 0
	for _, old := range backups[maxBackups:] {
		if err := pruneRemove(old); err != nil && !os.IsNotExist(err) {
			return dropped, err
		}
		dropped++
	}
	return dropped, nil
}

// backupKey derives the deterministic, collision-free backup-pool key
// from a logical path: the file's basename (truncated to maxBaseLen,
// kept for human readability) plus "." plus the first 16 hex chars of
// the SHA-256 of the FULL path. Two same-named files in different
// directories hash to different keys; every directory component of the
// path is encoded through the hash, so no path traversal or filesystem
// metacharacter can reach the state dir.
func backupKey(path string) string {
	base := filepath.Base(path)
	if len(base) > maxBaseLen {
		base = base[:maxBaseLen]
	}
	full := sha256.Sum256([]byte(path))
	return base + "." + hex.EncodeToString(full[:])[:16]
}

// shortHash renders a SHA256 sum as its first 12 hex chars.
func shortHash(sum [sha256.Size]byte) string {
	return hex.EncodeToString(sum[:])[:12]
}
