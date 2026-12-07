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

// maxBackups is the per-basename retention cap (R3): the 20 newest
// backups survive; older ones are pruned.
const maxBackups = 20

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
// <dir>/<basename>.<20-digit-unixnano>.bak, creating dir if needed, and
// prunes to the 20 newest backups for that basename. It returns the
// backup path. A nil receiver is a no-op returning ("", nil). On error
// it returns ("", err); the backup is not created.
func (g *Guard) Snapshot(path string, pre []byte) (string, error) {
	if g == nil {
		return "", nil
	}
	base := sanitizeBase(path)
	name := fmt.Sprintf("%s.%020d.bak", base, time.Now().UnixNano()) //nolint:predictableids // genuine filename timestamp, not an identifier; uniqueness asserted by gate tests

	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return "", fmt.Errorf("editguard: create backup dir %s: %w", g.dir, err)
	}
	bakPath := filepath.Join(g.dir, name)
	if err := os.WriteFile(bakPath, pre, 0o600); err != nil {
		return "", fmt.Errorf("editguard: write backup %s: %w", bakPath, err)
	}
	// Prune is best-effort: a failed prune must not fail the snapshot
	// itself (the safety copy is already on disk).
	if err := g.pruneLocked(base); err != nil {
		slog.Debug("editguard: backup prune failed", "basename", base, "error", err)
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

// BackupsFor lists backup paths for path's basename, newest first. A
// nil receiver returns (nil, nil). An unknown basename returns an
// empty slice.
func (g *Guard) BackupsFor(path string) ([]string, error) {
	if g == nil {
		return nil, nil
	}
	base := sanitizeBase(path)
	entries, err := os.ReadDir(g.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("editguard: list backups in %s: %w", g.dir, err)
	}
	var out []string
	prefix := base + "."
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

// pruneLocked keeps only the maxBackups newest backups for base.
func (g *Guard) pruneLocked(base string) error {
	backups, err := g.BackupsFor(base)
	if err != nil {
		return err
	}
	if len(backups) <= maxBackups {
		return nil
	}
	for _, old := range backups[maxBackups:] {
		if err := os.Remove(old); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// sanitizeBase reduces a logical path to its bare filename so backup
// names never carry directory components (no path traversal into the
// state dir).
func sanitizeBase(path string) string {
	return filepath.Base(path)
}

// shortHash renders a SHA256 sum as its first 12 hex chars.
func shortHash(sum [sha256.Size]byte) string {
	return hex.EncodeToString(sum[:])[:12]
}
