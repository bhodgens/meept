package llm

// 04-cost-usage TEST-GATE T4 (cost provenance population, master GC6;
// branch contract C-D3; plan leaf 00T-cost-usage-tests.md, leaf 03 T1).
//
// C-D3 population rules at record time:
//   - priced model (list-price estimate)  => cost_status "estimated",
//     cost_source "models_json5"
//   - provider-reported cost (ACP)        => "provider_reported" / "provider"
//     (covered on the persistence side in internal/metrics/cost_gate_test.go)
//   - model present but no price entry    => "unpriced" / "none"
//   - unknown model / error               => "unknown" / "none"
//
// RED reason: LLMCallRecord has no CostStatus/CostSource fields and
// recordUsageStore never computes provenance.
// GREEN path: fields exist; recordUsageStore stamps the enum/source pair from
// the effective config's pricing on success and unknown/none on the error row.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
)

// sfCostProvRow is the provenance projection of one llm_calls row.
type sfCostProvRow struct {
	CostStatus string `db:"cost_status"`
	CostSource string `db:"cost_source"`
}

// sfCostWaitProvRow polls the sidecar until exactly one llm_calls row lands
// and returns its provenance.
func sfCostWaitProvRow(t *testing.T, db *sqlx.DB) sfCostProvRow {
	t.Helper()
	var row sfCostProvRow
	pollUntil(t, func() bool {
		row = sfCostProvRow{}
		var rows []sfCostProvRow
		if err := db.Select(&rows, `SELECT cost_status, cost_source FROM llm_calls`); err != nil || len(rows) != 1 {
			return false
		}
		row = rows[0]
		return true
	})
	if row.CostStatus == "" && row.CostSource == "" {
		var n int
		if err := db.Get(&n, `SELECT COUNT(*) FROM llm_calls`); err != nil || n != 1 {
			t.Fatalf("expected 1 llm_calls row, got count=%d err=%v", n, err)
		}
	}
	return row
}

// sfCostJSONProvider returns a mock provider answering success with usage.
func sfCostJSONProvider(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"id": "chatcmpl-gate-cost", "object": "chat.completion", "model": "priced-model",
			"choices": []map[string]any{
				{
					"index":         0,
					"message":       map[string]any{"role": "assistant", "content": "hi"},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens": 100, "completion_tokens": 50, "total_tokens": 150,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestGateCost_PricedModelIsEstimated: a call served by a model with
// configured per-million prices lands as estimated/models_json5.
func TestGateCost_PricedModelIsEstimated(t *testing.T) {
	srv := sfCostJSONProvider(t)
	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	client := NewClient(&ModelConfig{
		BaseURL:              srv.URL,
		ModelID:              "priced-model",
		ProviderID:           "prov-priced",
		CostPerMillionInput:  3.0,
		CostPerMillionOutput: 15.0,
	})
	client.SetUsageStore(store)

	if _, err := client.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hello"}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	row := sfCostWaitProvRow(t, db)
	if row.CostStatus != "estimated" || row.CostSource != "models_json5" {
		t.Errorf("priced call provenance = (%q, %q), want (estimated, models_json5)",
			row.CostStatus, row.CostSource)
	}
}

// TestGateCost_NoPriceIsUnpriced: a successful call on a model with no price
// entry lands as unpriced/none.
func TestGateCost_NoPriceIsUnpriced(t *testing.T) {
	srv := sfCostJSONProvider(t)
	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	client := NewClient(&ModelConfig{
		BaseURL:    srv.URL,
		ModelID:    "local-unpriced-model",
		ProviderID: "prov-local",
	})
	client.SetUsageStore(store)

	if _, err := client.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hello"}}); err != nil {
		t.Fatalf("Chat: %v", err)
	}
	row := sfCostWaitProvRow(t, db)
	if row.CostStatus != "unpriced" || row.CostSource != "none" {
		t.Errorf("unpriced call provenance = (%q, %q), want (unpriced, none)",
			row.CostStatus, row.CostSource)
	}
}

// TestGateCost_ErrorIsUnknown: a failed call (no cost produced) lands as
// unknown/none.
func TestGateCost_ErrorIsUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request"}}`))
	}))
	t.Cleanup(srv.Close)

	store, dbPath := newUsageTestStoreAtPath(t, filepath.Join(t.TempDir(), "metrics.db"))
	db := openLLMCallsSidecar(t, dbPath)
	client := NewClient(&ModelConfig{
		BaseURL:              srv.URL,
		ModelID:              "priced-model",
		ProviderID:           "prov-priced",
		CostPerMillionInput:  1.0,
		CostPerMillionOutput: 1.0,
	})
	client.SetUsageStore(store)

	if _, err := client.Chat(context.Background(), []ChatMessage{{Role: RoleUser, Content: "hello"}}); err == nil {
		t.Fatal("Chat succeeded against a 400 provider; expected an error")
	}
	row := sfCostWaitProvRow(t, db)
	if row.CostStatus != "unknown" || row.CostSource != "none" {
		t.Errorf("error call provenance = (%q, %q), want (unknown, none)",
			row.CostStatus, row.CostSource)
	}
}
