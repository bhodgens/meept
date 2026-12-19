//go:build e2e

// TestSeedSendConfirmation is the G-SEC F5 pin (finding E, leaf 07): the
// seeded send_message tool rule must require user confirmation, and the
// Engine decision for a send_message action must surface that through the
// confirmation gate. Behavior-assertion RED today: seed_rules.go seeds
// send_message with RequiresConfirmation:false and the Engine happily
// returns Allowed=true.
package harden_security

import (
	"database/sql"
	"log/slog"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/security"
	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

func TestSeedSendConfirmation(t *testing.T) {
	// (a) The seed table itself: leaf 07 flips this row to true (plus the
	// existing-seed migration update). Pin the row through the exported
	// SeedRules surface so the gate reads the shipped seed, not a copy.
	var found *security.SeedToolRule
	seed := security.SeedRules()
	for i := range seed.ToolRules {
		if seed.ToolRules[i].ToolName == "send_message" {
			found = &seed.ToolRules[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("seed table has no send_message tool rule (seed shape changed?)")
	}
	if !found.RequiresConfirmation {
		t.Errorf("seed send_message RequiresConfirmation = false, want true (finding E / leaf 07)")
	}

	// (b) The engine decision over a freshly-seeded DB: with the row
	// flagged, CheckForAgent stage 5 (baseConfirm) must gate the action
	// instead of permitting it.
	secCfg := &config.SecurityConfig{
		RequireConfirmationHigh:     true,
		RequireConfirmationCritical: true,
		BlockFinancial:              true,
	}
	eng, err := security.NewEngine(t.TempDir()+"/security.db", secCfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("security.NewEngine: %v", err)
	}
	defer eng.Close()

	dec := eng.Check("send_message", "send_message",
		map[string]string{"message": "gate probe"}, "conv-gate-sec")
	if !dec.RequiresConfirmation || dec.Allowed {
		t.Errorf("engine Check(send_message): Allowed=%v RequiresConfirmation=%v; want Allowed=false RequiresConfirmation=true (seeded confirmation flag must drive the gate)",
			dec.Allowed, dec.RequiresConfirmation)
	}

	// (c) Existing-database upgrade: seedDefaults is INSERT OR IGNORE, so
	// a pre-leaf row (confirm=0, seed shape) must be bumped by the
	// targeted UPDATE in Engine.initialize — not just fresh installs.
	// Simulate a legacy DB: open the engine once, stamp the row back to
	// the old seed shape over a raw connection, close, reopen, and the
	// engine must gate again.
	dbPath := t.TempDir() + "/legacy-security.db"
	legacy, err := security.NewEngine(dbPath, secCfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("security.NewEngine(legacy): %v", err)
	}
	if err := stampLegacySeedRow(t, dbPath); err != nil {
		t.Fatalf("simulate legacy row: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("close legacy engine: %v", err)
	}
	upgraded, err := security.NewEngine(dbPath, secCfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("security.NewEngine(reopen): %v", err)
	}
	defer upgraded.Close()
	dec = upgraded.Check("send_message", "send_message",
		map[string]string{"message": "legacy probe"}, "conv-gate-sec-legacy")
	if !dec.RequiresConfirmation || dec.Allowed {
		t.Errorf("engine Check(send_message) after existing-db reopen: Allowed=%v RequiresConfirmation=%v; want the initialize-time seed bump to upgrade legacy rows too",
			dec.Allowed, dec.RequiresConfirmation)
	}

	// (d) Operator override preservation: a row the operator moved off
	// the old seed shape (here: risk lowered, confirm still 0, new
	// description) must NOT be silently rewritten by the bump.
	opDB := t.TempDir() + "/operator-security.db"
	eng2, err := security.NewEngine(opDB, secCfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("security.NewEngine(operator): %v", err)
	}
	if err := stampOperatorRow(t, opDB); err != nil {
		t.Fatalf("simulate operator row: %v", err)
	}
	if err := eng2.Close(); err != nil {
		t.Fatalf("close operator engine: %v", err)
	}
	eng3, err := security.NewEngine(opDB, secCfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("security.NewEngine(operator reopen): %v", err)
	}
	defer eng3.Close()
	var confirm int
	if err := readSendConfirm(t, opDB, &confirm); err != nil {
		t.Fatalf("read operator row after reopen: %v", err)
	}
	if confirm != 0 {
		t.Errorf("operator-customised send_message row was rewritten by the seed bump (requires_confirmation=%v, want the override preserved at 0)", confirm)
	}
}

// openRaw opens a raw connection to an engine SQLite file (the harness's
// way to reach rows the Engine API deliberately does not export).
func openRaw(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	db.SetMaxOpenConns(1)
	return db
}

// stampLegacySeedRow rewinds the send_message row to the pre-leaf-07
// seed shape (confirm=0, seed risk/description intact).
func stampLegacySeedRow(t *testing.T, dbPath string) error {
	t.Helper()
	db := openRaw(t, dbPath)
	defer db.Close()
	res, err := db.Exec(`UPDATE tool_rules SET requires_confirmation = 0
		WHERE tool_name = 'send_message' AND action = 'send_message'`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("legacy stamp affected %d rows, want 1", n)
	}
	return nil
}

// stampOperatorRow rewinds confirm=0 but moves the row OFF the seed
// shape (risk + description changed), simulating an operator override
// that the bump must preserve.
func stampOperatorRow(t *testing.T, dbPath string) error {
	t.Helper()
	db := openRaw(t, dbPath)
	defer db.Close()
	res, err := db.Exec(`UPDATE tool_rules SET requires_confirmation = 0,
		risk_level = 0, description = 'operator trimmed send_message'
		WHERE tool_name = 'send_message' AND action = 'send_message'`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("operator stamp affected %d rows, want 1", n)
	}
	return nil
}

func readSendConfirm(t *testing.T, dbPath string, out *int) error {
	t.Helper()
	db := openRaw(t, dbPath)
	defer db.Close()
	return db.QueryRow(`SELECT requires_confirmation FROM tool_rules
		WHERE tool_name = 'send_message' AND action = 'send_message'`).Scan(out)
}
