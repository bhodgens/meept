package guard

// Prune-failure visibility pin (bughunt 2026-12-08 Finding 5): a prune
// that fails must surface at WARN (not Debug) carrying the dropped count
// and the path, because a lapsed prune leaves the backup pool growing
// unbounded with no operator-visible signal. Snapshot itself still
// succeeds (R4: prune is best-effort).

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// logCapture is a mutex-guarded slog Handler. The handler's methods run
// on whatever goroutine logs; every read of records takes mu, so tests
// are -race clean (a bare bytes.Buffer read from the logging goroutine
// would not be).
type logCapture struct {
	mu      sync.Mutex
	records []slog.Record
}

func (c *logCapture) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (c *logCapture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, r.Clone())
	return nil
}

func (c *logCapture) WithAttrs([]slog.Attr) slog.Handler { return c }

func (c *logCapture) WithGroup(string) slog.Handler { return c }

// warnLines returns every captured WARN record rendered as message +
// attrs, in capture order. Takes the mutex: the handler may be invoked
// concurrently.
func (c *logCapture) warnLines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, r := range c.records {
		if r.Level != slog.LevelWarn {
			continue
		}
		var b strings.Builder
		b.WriteString(r.Message)
		r.Attrs(func(a slog.Attr) bool {
			b.WriteString(" " + a.Key + "=" + a.Value.String())
			return true
		})
		out = append(out, b.String())
	}
	return out
}

// warnCaptureMu guards lastCapture, the test-scoped pointer to the
// currently installed capture, for -race safety under parallel tests.
var (
	warnCaptureMu sync.Mutex
	lastCapture   *logCapture
)

// swapWarnCapture installs a fresh logCapture as slog's default handler
// for the duration of the test. The restore MUST be deferred so
// package-level logger state never leaks between tests.
func swapWarnCapture(t *testing.T) (*logCapture, func()) {
	t.Helper()
	cap := &logCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(cap))
	warnCaptureMu.Lock()
	lastCapture = cap
	warnCaptureMu.Unlock()
	t.Cleanup(func() { slog.SetDefault(prev) })
	return cap, func() { slog.SetDefault(prev) }
}

// currentWarnLines returns the installed capture's warn lines.
func currentWarnLines() []string {
	warnCaptureMu.Lock()
	cap := lastCapture
	warnCaptureMu.Unlock()
	if cap == nil {
		return nil
	}
	return cap.warnLines()
}

// swapPruneRemove arms a failing removal seam for the duration of the
// test: the first failAfter removals succeed, every removal after that
// returns the injected error.
func swapPruneRemove(err error, failAfter int) func() {
	prev := pruneRemove
	calls := 0
	pruneRemove = func(string) error {
		calls++
		if calls > failAfter {
			return err
		}
		return nil
	}
	return func() { pruneRemove = prev }
}

// TestPruneFailureWarnsWithDroppedCountAndPath pins the Warn-level prune
// failure report (R4 best-effort preserved): with the pool already over
// the cap, a failing prune must (a) not fail the snapshot, (b) emit a
// WARN naming the path, the surplus it would have dropped, and the
// error — and (c) the warn is a Warn-level record, not Debug.
func TestPruneFailureWarnsWithDroppedCountAndPath(t *testing.T) {
	g := initTempGuard(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "growing.txt")

	// Pool stays within the cap during the fill (23 snapshots: 3 prunes,
	// all succeed).
	for i := 0; i < 23; i++ {
		mustSnapshot(t, g, target, []byte{byte('a' + i)})
	}

	_, restoreLogFn := swapWarnCapture(t)
	defer restoreLogFn()
	// Phase 1 — grow the pool 3 past the cap with a fully FAILING
	// removal seam: each snapshot attempts a 1-deep prune that fails
	// (dropped=0). Every one must still emit the WARN.
	failing := swapPruneRemove(errors.New("injected remove failure"), 0)
	for i := 0; i < 3; i++ {
		if _, err := g.Snapshot(target, []byte("stall")); err != nil {
			t.Fatalf("Snapshot with failing prune: unexpected error: %v", err)
		}
	}
	failing()
	if warns := currentWarnLines(); len(warns) < 3 {
		t.Fatalf("failing prunes produced %d WARN records, want >= 3: %v", len(warns), warns)
	}

	// Phase 2 — re-arm the seam to pass 3 removals through and fail the
	// 4th: the next snapshot prunes 4 backups (23+1−20), 3 succeed, the
	// 4th fails → the final warn carries dropped=3.
	restorePrune := swapPruneRemove(errors.New("injected remove failure"), 3)
	defer restorePrune()

	// Snapshot itself must succeed despite the failed prune (R4).
	bak, err := g.Snapshot(target, []byte("overflow"))
	if err != nil {
		t.Fatalf("Snapshot with failing prune: unexpected error: %v", err)
	}
	if bak == "" {
		t.Fatal("Snapshot with failing prune returned empty backup path")
	}

	warns := currentWarnLines()
	if len(warns) == 0 {
		t.Fatal("failed prune produced no WARN record")
	}
	w := warns[len(warns)-1]
	if !strings.Contains(w, "backup prune failed") {
		t.Errorf("warn record %q does not name the prune failure", w)
	}
	if !strings.Contains(w, "path="+target) {
		t.Errorf("warn record %q does not carry the path family", w)
	}
	if !strings.Contains(w, "dropped=3") {
		t.Errorf("warn record %q does not carry the dropped count", w)
	}
	if !strings.Contains(w, "error=injected remove failure") {
		t.Errorf("warn record %q does not carry the error", w)
	}
}
