package builtin

import (
	"crypto/sha1" // #230 legacy: only used by MigrateLegacyCacheEntries to read v1 addresses
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrCacheMiss is the sentinel returned when deterministic (cached-fetch)
// mode is enabled and the requested URL has no captured fixture. The
// wrapping tool converts it to an error message of the form
// "cache-miss: <url> not captured" and never touches the network.
// It is deliberately a plain error: errcls.IsRetryable must classify it
// as non-retryable so the agent's backoff does not spin on a missing
// fixture.
var ErrCacheMiss = errors.New("cache-miss")

// cacheAddrVersion is the address-format version: v2 = sha256(url), the
// format written since the #230 hash upgrade. v1 fixtures were
// sha1(url)-stemmed files written by this package and meept-bench <= the
// #230 bench release; they carry a JSON "url" field, so one regeneration
// pass converts a v1 directory losslessly. No opaque address prefix is
// used: the hex digest length self-identifies the format (40 = sha1 v1,
// 64 = sha256 v2), keeping the on-disk name identical to meept-bench's
// capture format.
const cacheAddrVersion = 2

// CacheAddrVersion reports the address format this build writes. Exposed
// so callers (and tests) can pin the generation without a magic number.
func CacheAddrVersion() int { return cacheAddrVersion }

// CacheEntry is the on-disk fixture format shared with meept-bench's
// `capture` subcommand: <cache-dir>/<sha256(url)>.json containing
// {"url","fetched_at","body"}. The URL field is verified on lookup so a
// hash collision (or a hand-edited file) cannot serve the wrong page.
type CacheEntry struct {
	URL       string    `json:"url"`
	FetchedAt time.Time `json:"fetched_at"`
	Body      string    `json:"body"`
}

// DeterministicCacheDir returns the directory cached fetch fixtures are
// served from: $MEEPT_TOOL_CACHE_DIR when set, else ~/.meept/tool-cache.
// The directory is not created here; Lookup simply reports a miss for a
// missing directory.
func DeterministicCacheDir() string {
	if dir := os.Getenv("MEEPT_TOOL_CACHE_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "meept", "tool-cache")
	}
	return filepath.Join(home, ".meept", "tool-cache")
}

// DeterministicToolsEnvEnabled reports whether the process-level override
// MEEPT_DETERMINISTIC_TOOLS is truthy. It ORs with the config gate so a
// benchmark run can flip the mode via the daemon environment without a
// config-file edit.
func DeterministicToolsEnvEnabled() bool {
	switch os.Getenv("MEEPT_DETERMINISTIC_TOOLS") {
	case "1", "true", "TRUE", "True", "yes", "on":
		return true
	default:
		return false
	}
}

// CacheHashURL returns the hex sha256 of url — the v2 fixture file stem
// shared by this package's Lookup and meept-bench's capture/fixtures
// tooling (bench must run a >= #230 release to write the same stems).
func CacheHashURL(url string) string {
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:])
}

// LegacyCacheHashURL returns the hex sha1 of url — the retired v1 stem.
// It exists solely for MigrateLegacyCacheEntries; do not use it for new
// addresses.
func LegacyCacheHashURL(url string) string {
	sum := sha1.Sum([]byte(url))
	return hex.EncodeToString(sum[:])
}

// CacheEntryPath returns the fixture path for url under dir.
func CacheEntryPath(dir, url string) string {
	return filepath.Join(dir, CacheHashURL(url)+".json")
}

// LookupCacheEntry reads the fixture for url from dir. found is false
// when no fixture exists (the caller must fail with ErrCacheMiss, without
// any network access). A present-but-unreadable or corrupt fixture is an
// error, also surfaced without network. The stored URL is verified so a
// hash collision or mis-placed file cannot serve a different page.
func LookupCacheEntry(dir, url string) (CacheEntry, bool, error) {
	data, err := os.ReadFile(CacheEntryPath(dir, url))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return CacheEntry{}, false, nil
		}
		return CacheEntry{}, false, fmt.Errorf("cache-read: %w", err)
	}
	var entry CacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return CacheEntry{}, false, fmt.Errorf("cache-corrupt %s: %w", dir, err)
	}
	if entry.URL != url {
		return CacheEntry{}, false, nil
	}
	return entry, true, nil
}

// SaveCacheEntry writes a fixture for url under dir, creating dir as
// needed. Used by tests and available to capture-style tooling; the
// canonical capture implementation lives in meept-bench.
func SaveCacheEntry(dir, url, body string, fetchedAt time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(CacheEntry{URL: url, FetchedAt: fetchedAt.UTC(), Body: body}, "", "  ")
	if err != nil {
		return "", err
	}
	path := CacheEntryPath(dir, url)
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// MigrateLegacyCacheEntries converts a v1 (sha1-stemmed) fixture directory
// to the v2 (sha256-stemmed) format in one pass: every *.json entry whose
// stem is a 40-hex sha1 digest is copied to its 64-hex sha256 path. The
// JSON "url" field is the source of truth, so the migration is lossless —
// the digest is a pure function of the URL. The v1 file is left in place
// (older meept binaries that share the directory keep working); the copy
// is skipped when the v2 path already exists. Returns the number of
// entries migrated.
//
// This is the migration for the #230 hash change: addresses are filenames,
// not persisted keys, so nothing needs clearing or rewriting in a store —
// regeneration by copy is the smallest correct step. Call it once at
// daemon startup (components.go wires the deterministic cache) or on
// demand; it is idempotent.
func MigrateLegacyCacheEntries(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("cache-migrate: read %s: %w", dir, err)
	}
	migrated := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		rest, ok := strings.CutSuffix(name, ".json")
		if !ok || len(rest) != 40 {
			continue // not a v1 sha1 stem
		}
		if !isHex40(rest) {
			continue
		}
		v1Path := filepath.Join(dir, name)
		data, err := os.ReadFile(v1Path)
		if err != nil {
			return migrated, fmt.Errorf("cache-migrate: read %s: %w", v1Path, err)
		}
		var entry CacheEntry
		if err := json.Unmarshal(data, &entry); err != nil {
			// Not a fixture file (or corrupt): leave it alone rather
			// than aborting the whole migration.
			continue
		}
		if entry.URL == "" {
			continue
		}
		v2Path := CacheEntryPath(dir, entry.URL)
		if _, err := os.Stat(v2Path); err == nil {
			continue // already migrated
		}
		if err := os.WriteFile(v2Path, data, 0o644); err != nil {
			return migrated, fmt.Errorf("cache-migrate: write %s: %w", v2Path, err)
		}
		migrated++
	}
	return migrated, nil
}

func isHex40(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
