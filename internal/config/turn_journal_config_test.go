package config

import (
	"testing"
)

// T5 (turn-journal leaf 01), amended 2026-12-21 (owner ruling, issue
// #259 seed 3b): daemon.turn_journal_enabled ships default TRUE. The
// explicit-true and explicit-false parse cases are unchanged; only the
// seeded default flipped (load-completes-over-defaults precedent).
func TestTurnJournalFlag(t *testing.T) {
	// A fresh default config has the flag TRUE (owner ruling 2026-12-21,
	// issue #259 seed 3b: checkpoint spike ADOPT-EXISTING rejected the
	// flag-off posture - legacy full-rerun boots).
	cfg := DefaultConfig()
	if !cfg.Daemon.TurnJournalEnabled {
		t.Fatal("TurnJournalEnabled default = false, want true (shipped ON since 2026-12-21)")
	}

	// A JSON5 config carrying turn_journal_enabled: true parses true
	// (snake_case key under the daemon block, template spelling).
	if err := UnmarshalJSON5([]byte(`{"daemon": {"turn_journal_enabled": true}}`), cfg); err != nil {
		t.Fatalf("unmarshal true case: %v", err)
	}
	if !cfg.Daemon.TurnJournalEnabled {
		t.Fatal("turn_journal_enabled: true did not parse to true")
	}

	// And false parses back to false.
	if err := UnmarshalJSON5([]byte(`{"daemon": {"turn_journal_enabled": false}}`), cfg); err != nil {
		t.Fatalf("unmarshal false case: %v", err)
	}
	if cfg.Daemon.TurnJournalEnabled {
		t.Fatal("turn_journal_enabled: false parsed to true")
	}
}
