//go:build e2e

// Package mission_wiring holds the T-G4 gate pins for mission-control-
// foundation contract C5 "wiring semantics" (plans/20261218-mission-
// control-foundation/master.md C5; leaf doc gate-wiring.md):
//
//	TestMCPHealthRespawns           — leaf 09: Manager gains a bounded
//	                                  respawn (max 3 restarts/server/hour,
//	                                  then give-up + warn).
//	TestCompressSavedPublished      — leaf 11: agent loop publishes bus
//	                                  topic "compress.saved" payload
//	                                  {"tokens_saved":N,"session_id":S} and
//	                                  the metrics collector consumes it.
//	TestRecordError_Wired           — leaf 10: llm retry/failover paths call
//	                                  metrics.Store.RecordError so
//	                                  error_records rows appear on retries.
//	TestExecuteWithRetry_HasProductionCaller — leaf 08: Registry.
//	                                  ExecuteWithRetry gains >=1 production
//	                                  (non-test) caller under internal/.
//
// Seam choices (lightest seam that fails ONLY on missing C5 behavior —
// no scratch daemon boots; everything in-process, total runtime well under
// the 90s hermetic fast tier):
//
//   - MCP respawn: the health monitor's ticker is hardcoded at 60s
//     (internal/tools/mcp/manager.go StartHealthMonitor), so driving the
//     real monitor tick 4x inside a fast tier is impossible. Instead the
//     test reflection-probes for the exported restart knob C5 names
//     ("Manager ... calls RestartServer after StateError"; leaf 09 may name
//     it differently, so the probe also accepts any exported
//     *Restart*(ctx, name string) -> error method), then drives it against
//     a real Manager with a crashing stdio fake whose spawn count is
//     auditable on disk. Today: no such method exists -> RED.
//     DOCUMENTED ASSUMPTION: the 3/hour cap must be enforced inside the
//     restart entry point itself (the monitor's only restart path); a cap
//     that lives solely in the monitor loop and is bypassable by direct
//     knob calls will still fail this gate and should be reported to the
//     orchestrator as a gate mismatch rather than weakening the test.
//   - compress.saved: a static publisher scan (the pitfall-49 finding is
//     literally "topic no one publishes") PLUS an in-process round-trip
//     through the REAL metrics.Collector with the C5-pinned payload — this
//     also pins the two extra dead legs the audit found: the collector has
//     NO bus subscription routing to the "compress.saved" case today, and
//     recordCompression parses {"event":{"tokens_before","tokens_after"}},
//     not the frozen {"tokens_saved","session_id"} keys.
//   - RecordError: exported-llm-client white-box — real Client against a
//     scripted httptest 429 server with a temp-dir metrics.Store injected
//     (the same seams internal/llm tests use), asserting error_records rows.
//   - ExecuteWithRetry: static caller scan from the repo root (located via
//     runtime.Caller like e2e/harness does; MEEPT_ROOT env overrides).
//
// RED is deliberate on all four today: the C5 wiring does not exist yet
// (pitfall-49: code exists, nothing calls it). Impl leaves 08-11 turn
// these green; they must NOT edit this suite.
package mission_wiring

import (
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/metrics"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects (house style: e2e/suites/audit-chain)
)

// TestMain silences slog default output suite-wide so subprocess/llm
// retries don't flood the gate report.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// quietLogger returns a discard logger for exported constructors.
func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// repoRoot locates the meept repo root: MEEPT_ROOT env first (explicit
// override), then the runtime.Caller file path when absolute (the
// e2e/harness/daemon.go:554 precedent — from
// e2e/suites/mission-wiring, root is 2 levels up), then a cwd walk upward
// looking for go.mod. Hard-fails if none resolves — no silent skip: a gate
// that skips proves nothing.
func repoRoot(t *testing.T) string {
	t.Helper()
	candidates := []string{}
	if r := os.Getenv("MEEPT_ROOT"); r != "" {
		candidates = append(candidates, r)
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok && filepath.IsAbs(thisFile) {
		// e2e/suites/mission-wiring is 3 levels below the repo root.
		candidates = append(candidates, filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "..")))
	}
	if cwd, err := os.Getwd(); err == nil {
		for dir := cwd; ; {
			candidates = append(candidates, dir)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	for _, c := range candidates {
		if fi, err := os.Stat(filepath.Join(c, "go.mod")); err == nil && !fi.IsDir() {
			return c
		}
	}
	t.Fatalf("repo root probe failed (tried MEEPT_ROOT, runtime.Caller, cwd walk) — "+
		"set MEEPT_ROOT to the meept repo root; candidates: %s", strings.Join(candidates[:min(len(candidates), 4)], ", "))
	return ""
}

// newMetricsStore builds a temp-dir metrics.Store (BatchSize 1 -> every
// Record flushes immediately; background flush parked) exactly like the
// sibling mission-cost gate helper.
func newMetricsStore(t *testing.T) (*metrics.Store, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "metrics.db")
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  dbPath,
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, dbPath
}

// openMetricsDB opens the store's sqlite file for verification queries.
func openMetricsDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open metrics.db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// scanInternalGoFiles walks <root>/internal for non-test .go files and
// returns "path:line" hits of lines matching matchFn(path, line). skipDirs
// are root-relative prefixes to ignore (e.g. "metrics" for publisher scans,
// since internal/metrics holds the dead listener).
func scanInternalGoFiles(t *testing.T, root string, skipFiles []string, matchFn func(rel string, line string) bool) []string {
	t.Helper()
	internalDir := filepath.Join(root, "internal")
	var hits []string
	err := filepath.WalkDir(internalDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(internalDir, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		for _, skip := range skipFiles {
			if rel == skip {
				return nil
			}
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for i, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue // never pin comments
			}
			if matchFn(rel, line) {
				hits = append(hits, filepath.Join("internal", rel)+":"+itoa(i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan internal/: %v", err)
	}
	return hits
}

// itoa avoids pulling strconv into every file for one call.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
