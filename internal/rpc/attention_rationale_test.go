package rpc

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/bhodgens/meept/internal/task"
)

// testLogger discards (the rpc package's tests have no shared helper).
func testLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// Issue #288 pins (owner ask 2026-12-19): the OW-C2 attention item's
// options carry an ADDITIVE per-option `rationale` key — the mockup's
// one-line pro/con text — rendered by the GUI as a muted second line.
//
// Contract posture: additive omitempty only. The frozen OW-C2 key set
// (id/kind/.../options[] {key,label}) is unchanged; options with nothing
// to weigh emit no rationale key at all, so consumers that pin the
// legacy option shape keep parsing byte-identically.
//
// RED-proof note: before the AttentionOption.Rationale field landed, this
// file failed to COMPILE (unknown field 'Rationale' in struct literal) —
// the gate cannot silently pass against a pre-change tree.

// rationaleBudgetItem drives the budget source against a seeded sqlite
// task store (the handler hard-requires a task store; an empty-schema db
// answers zero durable items so ONLY the budget item emits) and returns
// the emitted item's options JSON.
func rationaleBudgetItem(t *testing.T) []map[string]any {
	t.Helper()
	tasks, err := task.NewStore(filepath.Join(t.TempDir(), "tasks.db"), testLogger())
	if err != nil {
		t.Fatalf("task store: %v", err)
	}
	t.Cleanup(func() { _ = tasks.Close() })
	// Seed one goal-attributed task: the budget source iterates the
	// task-store goal set and emits an item per snapshot task over cap.
	now := "2026-12-18T00:00:00Z"
	if _, err := tasks.DB().Exec(
		`INSERT INTO tasks (id, name, state, created_at, updated_at, goal_id) VALUES ('t-288', 'seed', 'executing', ?, ?, 'g-288')`,
		now, now,
	); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	h := NewAttentionHandler(AttentionDeps{
		TasksDB: func() *sql.DB { return tasks.DB() },
		TaskCosts: func(_ context.Context) (map[string]float64, float64) {
			return map[string]float64{"t-288": 12.5}, 10.0
		},
	})
	raw, err := json.Marshal(map[string]any{})
	if err != nil {
		t.Fatalf("marshal empty params: %v", err)
	}
	res, err := h.handleAttentionList(context.Background(), raw)
	if err != nil {
		t.Fatalf("attention.list: %v", err)
	}
	obj, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("attention.list result shape = %T, want map", res)
	}
	items, ok := obj["items"].([]AttentionItem)
	if !ok {
		t.Fatalf("result.items shape = %T, want []AttentionItem", obj["items"])
	}
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1 budget item", len(items))
	}
	out := make([]map[string]any, 0, len(items[0].Options))
	for _, opt := range items[0].Options {
		enc, err := json.Marshal(opt)
		if err != nil {
			t.Fatalf("marshal option: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(enc, &m); err != nil {
			t.Fatalf("unmarshal option: %v", err)
		}
		out = append(out, m)
	}
	return out
}

// TestAttentionOptions_CarryRationale pins the #288 additive emission: a
// budget ask's options carry non-empty rationale strings (the pro/con
// lines the GUI renders), each option still carrying the frozen
// key/label pair.
func TestAttentionOptions_CarryRationale(t *testing.T) {
	opts := rationaleBudgetItem(t)
	if len(opts) != 2 {
		t.Fatalf("budget options len = %d, want 2", len(opts))
	}
	for _, m := range opts {
		key, _ := m["key"].(string)
		label, _ := m["label"].(string)
		if key == "" || label == "" {
			t.Errorf("option %v lost its frozen key/label pair: %v", m, m)
		}
		r, _ := m["rationale"].(string)
		if r == "" {
			t.Errorf("option %q emitted an empty rationale — the pro/con line must name the trade-off", key)
		}
	}
}

// TestAttentionOptions_RationaleOmitEmpty pins the backward-shape rule:
// an option with no rationale emits NO rationale key at all (omitempty),
// so consumers pinning the legacy option shape stay byte-compatible.
func TestAttentionOptions_RationaleOmitEmpty(t *testing.T) {
	enc, err := json.Marshal(AttentionOption{Key: "B", Label: "stop task"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(enc, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, present := m["rationale"]; present {
		t.Errorf("rationale-less option emitted the key: %s (want omitempty absence)", enc)
	}
	want := `{"key":"B","label":"stop task"}`
	if string(enc) != want {
		t.Errorf("legacy option JSON = %s, want %s (byte-compat posture)", enc, want)
	}
}
