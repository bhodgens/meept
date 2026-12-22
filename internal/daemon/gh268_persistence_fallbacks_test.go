package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
)

// Regression tests for issue #268: the four remaining silent in-memory
// fallbacks (HI-2 finding-B class) must refuse boot or degrade LOUDLY.
//
// The full-boot tests drive NewComponents with a DataDir that is a regular
// FILE so every SQLite open under it fails (the same blocker trick as
// effects_ledger_wiring_test.go, which already opts into
// daemon.allow_in_memory for the session-store refusal).
//
// NOTE (parallel leaves): dual-store failure needs cluster.enabled=true with
// a poisoned gossip dir and is exercised by the unit-level grep proof + the
// code path sharing the identical degraded flag pattern; the boot tests here
// cover the two durable-REQUIRED stores.

// gh268BootCfg returns a default config whose DataDir contains a DIRECTORY
// named parks.db, so the parks.db open fails (SQLite cannot create a file
// where a directory stands) while every OTHER store under DataDir (sessions.db,
// turnjournal.db, effects.db, ...) opens fine. This isolates site 2's
// decision branch: with allowInMemory=false boot must refuse specifically at
// the park store, with allowInMemory=true it must continue degraded.
func gh268ParksBlockedCfg(t *testing.T, allowInMemory bool) *config.Config {
	t.Helper()
	tmp := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmp, "parks.db"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Daemon.DataDir = tmp
	cfg.Daemon.AllowInMemory = allowInMemory
	return cfg
}

// TestRefuseBootParksStore pins #268 site 2: with the shipped defaults, a
// parks.db open failure REFUSES boot (NewComponents errors, naming the path
// and the daemon.allow_in_memory escape hatch) instead of silently running
// memory-only parkers.
func TestRefuseBootParksStore(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)

	_, err := NewComponents(context.Background(), gh268ParksBlockedCfg(t, false), msgBus, logger)
	if err == nil {
		t.Fatal("parks.db open failed but NewComponents succeeded — silent memory-only parkers are exactly the #268 finding")
	}
	if !strings.Contains(err.Error(), "parks.db") || !strings.Contains(err.Error(), "allow_in_memory") {
		t.Errorf("refusal must name the failed path and the escape hatch, got: %v", err)
	}
}

// TestAllowInMemoryParksStoreDegradedLoud pins #268 site 2's opt-in path:
// with daemon.allow_in_memory=true the boot continues but DEGRADED — the
// park store stays nil and DegradedPersistence is set so every status
// surface reports "persistence":"degraded".
func TestAllowInMemoryParksStoreDegradedLoud(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)

	comps, err := NewComponents(context.Background(), gh268ParksBlockedCfg(t, true), msgBus, logger)
	if err != nil {
		t.Fatalf("allow_in_memory=true must boot degraded, got refusal: %v", err)
	}
	if comps.ParkStore != nil {
		t.Error("degraded boot: ParkStore must stay nil (memory-only parkers)")
	}
	if !comps.DegradedPersistence {
		t.Error("degraded boot must set Components.DegradedPersistence (#268: loud, never silent)")
	}
	if comps.StatusHandler == nil || !comps.StatusHandler.degradedPersistence {
		t.Error("StatusHandler.degradedPersistence must mirror the flag so the status payload reports degraded")
	}
}

// TestRefuseBootTurnJournal pins #268 site 3 (the issue's most severe):
// daemon.turn_journal_enabled ships ON, so a failed turnjournal.db open must
// REFUSE boot by default rather than silently disable journaling (finding-L
// experience: opt-in flag ON but storage dead). Isolated with the same
// directory-blocker trick, this time over turnjournal.db.
func TestRefuseBootTurnJournal(t *testing.T) {
	tmp := t.TempDir()
	if err := os.Mkdir(filepath.Join(tmp, "turnjournal.db"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.Daemon.DataDir = tmp

	logger := testLogger(t)
	msgBus := bus.New(nil, logger)

	_, err := NewComponents(context.Background(), cfg, msgBus, logger)
	if err == nil {
		t.Fatal("turnjournal.db open failed with shipped defaults but NewComponents succeeded — daemon.turn_journal_enabled silently ineffective is exactly the #268 finding")
	}
	if !strings.Contains(err.Error(), "turnjournal.db") || !strings.Contains(err.Error(), "allow_in_memory") {
		t.Errorf("refusal must name the failed path and the escape hatch, got: %v", err)
	}
}
