package config_test

// Branch 08 test gate (00T-aging-tests.md, F9e) - [session.aging] config
// defaults (contract C-H3 / master GC10).
//
// RED intent: SessionConfig.Aging does not exist yet (compile RED).

import (
	"encoding/json"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

func TestGateAgingConfigDefaults(t *testing.T) {
	cfg := config.DefaultConfig()
	aging := cfg.Session.Aging

	if aging.Enabled {
		t.Errorf("session.aging.enabled default = true, want false (opt-in)")
	}
	if aging.GraceDays != 45 {
		t.Errorf("session.aging.grace_days default = %d, want 45", aging.GraceDays)
	}
	if aging.ColdGraceDays != 365 {
		t.Errorf("session.aging.cold_grace_days default = %d, want 365", aging.ColdGraceDays)
	}
	if aging.ArchiveDir != "" {
		t.Errorf("session.aging.archive_dir default = %q, want \"\" (= <data_dir>/archive)", aging.ArchiveDir)
	}
	if aging.SearchArchives {
		t.Errorf("session.aging.search_archives default = true, want false (hot-only search)")
	}
	if !aging.AutoThaw {
		t.Errorf("session.aging.auto_thaw default = false, want true")
	}
	if aging.IntervalHours != 24 {
		t.Errorf("session.aging.interval_hours default = %d, want 24", aging.IntervalHours)
	}

	// JSON shape (section keys pinned by C-H3).
	raw, err := json.Marshal(aging)
	if err != nil {
		t.Fatalf("json.Marshal(Aging): %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("json.Unmarshal(Aging): %v", err)
	}
	want := map[string]any{
		"enabled":         false,
		"grace_days":      float64(45),
		"cold_grace_days": float64(365),
		"archive_dir":     "",
		"search_archives": false,
		"auto_thaw":       true,
		"interval_hours":  float64(24),
	}
	for key, wantVal := range want {
		got, ok := m[key]
		if !ok {
			t.Errorf("session.aging JSON missing key %q (got %v)", key, m)
			continue
		}
		if got != wantVal {
			t.Errorf("session.aging JSON %q = %#v, want %#v", key, got, wantVal)
		}
	}
}
