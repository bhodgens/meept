package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/agent/turnjournal"
	"github.com/bhodgens/meept/internal/config"
)

// tjCaptureHandler implements slog.Handler, recording "LEVEL message"
// lines for assertions. Named to avoid the existing captureHandler.
type tjCaptureHandler struct {
	lines []string
}

func (h *tjCaptureHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *tjCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	h.lines = append(h.lines, r.Level.String()+" "+r.Message)
	return nil
}
func (h *tjCaptureHandler) WithAttrs(attrs []slog.Attr) slog.Handler { return h }
func (h *tjCaptureHandler) WithGroup(name string) slog.Handler       { return h }
func (h *tjCaptureHandler) count(substr string) int {
	n := 0
	for _, line := range h.lines {
		if strings.Contains(line, substr) {
			n++
		}
	}
	return n
}
func (h *tjCaptureHandler) countLevel(level slog.Level) int {
	n := 0
	for _, line := range h.lines {
		if strings.HasPrefix(line, level.String()+" ") {
			n++
		}
	}
	return n
}

// constructTurnJournal mirrors the stageS13ParksJournal construction block
// (components_boot_session.go) so the tests exercise the same decision tree
// as production. #268: a failed open with daemon.allow_in_memory=false (the
// shipped default) now REFUSES (non-nil error); the opt-in keeps the
// best-effort disable but LOUD (ERROR + DegradedPersistence).
func constructTurnJournal(c *Components, cfg *config.Config, logger *slog.Logger) error {
	if cfg.Daemon.TurnJournalEnabled {
		turnJournalDB := filepath.Join(cfg.Daemon.DataDir, "turnjournal.db")
		turnJournal, tjErr := turnjournal.NewSQLiteJournal(turnJournalDB, logger)
		if tjErr != nil {
			if !cfg.Daemon.AllowInMemory {
				logger.Error("Failed to create turn journal; refusing to boot on a silent journal disable", "error", tjErr)
				return fmt.Errorf("turn journal (SQLite) at %s failed to open: %w — refusing to boot; fix the path or set daemon.allow_in_memory=true", turnJournalDB, tjErr)
			}
			logger.Error("Failed to create turn journal; booting DEGRADED with journaling disabled", "error", tjErr)
			c.DegradedPersistence = true
			if c.StatusHandler != nil {
				c.StatusHandler.degradedPersistence = true
			}
		} else {
			c.TurnJournal = turnJournal
		}
	} else {
		logger.Info("turn journal disabled (daemon.turn_journal_enabled=false)")
	}
	return nil
}

// T5: flag off -> no store, no db file, one Info log.
func TestTurnJournalWiringFlagOff(t *testing.T) {
	dir := t.TempDir()
	h := &tjCaptureHandler{}
	logger := slog.New(h)
	cfg := &config.Config{Daemon: config.DaemonConfig{DataDir: dir, TurnJournalEnabled: false}}

	c := &Components{}
	constructTurnJournal(c, cfg, logger)

	if c.TurnJournal != nil {
		t.Fatal("flag off: TurnJournal = non-nil, want nil")
	}
	if _, err := os.Stat(filepath.Join(dir, "turnjournal.db")); !os.IsNotExist(err) {
		t.Errorf("flag off: turnjournal.db exists (stat err %v), want no file", err)
	}
	if n := h.count("turn journal disabled"); n != 1 {
		t.Errorf("Info lines = %d, want exactly one 'turn journal disabled' (lines: %v)", n, h.lines)
	}
	if n := h.countLevel(slog.LevelWarn); n != 0 {
		t.Errorf("flag off: %d Warn lines, want 0", n)
	}
}

// T5: flag on + store ok -> non-nil SQLite store; hooks build over it
// and the processor accepts them.
func TestTurnJournalWiringFlagOn(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{Daemon: config.DaemonConfig{DataDir: dir, TurnJournalEnabled: true}}

	c := &Components{}
	constructTurnJournal(c, cfg, slog.New(slog.DiscardHandler))

	if c.TurnJournal == nil {
		t.Fatal("flag on: TurnJournal = nil, want the SQLite store")
	}
	if _, ok := c.TurnJournal.(*turnjournal.SQLiteJournal); !ok {
		t.Fatalf("store type = %T, want *turnjournal.SQLiteJournal", c.TurnJournal)
	}
	// The db file was created (schema migrated).
	if _, err := os.Stat(filepath.Join(dir, "turnjournal.db")); err != nil {
		t.Errorf("flag on: turnjournal.db not created: %v", err)
	}
	// The hooks build over the store and the processor accepts them.
	hooks := agent.NewTurnJournalHooks(c.TurnJournal, discardLogger())
	if hooks == nil {
		t.Fatal("hooks = nil over a live store")
	}
	p, _, _ := newTestAgentJobProcessor(t)
	p.WithTurnJournal(hooks)

	if err := c.TurnJournal.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}

// T5 + #268: a failed open (data dir is a FILE) with the shipped default
// (daemon.allow_in_memory=false) REFUSES: nil store, ERROR log, non-nil
// error naming the path and the escape hatch.
func TestTurnJournalWiringStoreFails(t *testing.T) {
	// A path under a FILE cannot host a database.
	fileBlocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(fileBlocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &tjCaptureHandler{}
	cfg := &config.Config{Daemon: config.DaemonConfig{DataDir: fileBlocker, TurnJournalEnabled: true}}

	c := &Components{}
	err := constructTurnJournal(c, cfg, slog.New(h))
	if err == nil {
		t.Fatal("failed open with allow_in_memory=false: err = nil, want boot refusal (HI-2 matrix, #268)")
	}
	if !strings.Contains(err.Error(), "turnjournal.db") || !strings.Contains(err.Error(), "allow_in_memory") {
		t.Errorf("refusal error must name the failed path and the escape hatch, got: %v", err)
	}
	if c.TurnJournal != nil {
		t.Fatal("failed open: TurnJournal = non-nil, want nil")
	}
	if c.DegradedPersistence {
		t.Error("refusal path must NOT set DegradedPersistence (boot is refused, not degraded)")
	}
	if n := h.countLevel(slog.LevelError); n == 0 {
		t.Errorf("no ERROR line on failed open (lines: %v)", h.lines)
	}
}

// #268 HI-2 matrix: with daemon.allow_in_memory=true the same failed open
// degrades instead of refusing -- nil store, ERROR (never Warn), and
// DegradedPersistence set so every status surface reports "degraded".
func TestTurnJournalWiringStoreFailsDegradedLoud(t *testing.T) {
	fileBlocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(fileBlocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := &tjCaptureHandler{}
	cfg := &config.Config{Daemon: config.DaemonConfig{
		DataDir:            fileBlocker,
		TurnJournalEnabled: true,
		AllowInMemory:      true,
	}}

	c := &Components{}
	if err := constructTurnJournal(c, cfg, slog.New(h)); err != nil {
		t.Fatalf("allow_in_memory=true: err = %v, want degraded boot continuation", err)
	}
	if c.TurnJournal != nil {
		t.Fatal("degraded path: TurnJournal = non-nil, want nil (journal disabled)")
	}
	if !c.DegradedPersistence {
		t.Fatal("degraded path must set DegradedPersistence (#268: loud, never silent)")
	}
	if c.StatusHandler != nil && !c.StatusHandler.degradedPersistence {
		t.Error("StatusHandler.degradedPersistence must mirror Components.DegradedPersistence")
	}
	if n := h.countLevel(slog.LevelError); n == 0 {
		t.Errorf("degraded path must log ERROR (never a silent Warn), lines: %v", h.lines)
	}
	if n := h.countLevel(slog.LevelWarn); n != 0 {
		t.Errorf("degraded path must not use Warn for the fallback, lines: %v", h.lines)
	}
}
