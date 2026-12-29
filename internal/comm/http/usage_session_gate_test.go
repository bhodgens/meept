package http

// 04-cost-usage TEST-GATE T5 (master GC6; branch contract C-D4; plan leaf
// 00T-cost-usage-tests.md, leaf 04 T1).
//
// C-D4 HTTP contract:
//
//	GET /api/v1/usage/session/{id}?days=N ->
//	{
//	  session_id,
//	  totals: {calls,input_tokens,output_tokens,cached_tokens,reasoning_tokens,
//	           cost_usd,estimated,provider_reported,unpriced},
//	  by_model: [{model_id,provider,calls,input_tokens,output_tokens,
//	              cached_tokens,reasoning_tokens,cost_usd,cost_status}]
//	}
//
// estimated / provider_reported / unpriced are the float64 cost_usd buckets
// split by llm_calls.cost_status (they sum to cost_usd). Unknown session =>
// HTTP 200 with zero totals and an empty (non-null) by_model array; invalid
// days param => HTTP 400.
//
// RED reason: the route/handler do not exist (metrics store also lacks the
// cost_status column the query needs).
// GREEN path: route registered; session usage query + handler follow C-D4.

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/metrics"
)

// sfCostUsageTotals mirrors the C-D4 totals block.
type sfCostUsageTotals struct {
	Calls            int64   `json:"calls"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	ReasoningTokens  int64   `json:"reasoning_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	Estimated        float64 `json:"estimated"`
	ProviderReported float64 `json:"provider_reported"`
	Unpriced         float64 `json:"unpriced"`
}

// sfCostUsageModel mirrors one C-D4 by_model entry.
type sfCostUsageModel struct {
	ModelID         string  `json:"model_id"`
	Provider        string  `json:"provider"`
	Calls           int64   `json:"calls"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	CachedTokens    int64   `json:"cached_tokens"`
	ReasoningTokens int64   `json:"reasoning_tokens"`
	CostUSD         float64 `json:"cost_usd"`
	CostStatus      string  `json:"cost_status"`
}

// sfCostUsageSessionResponse mirrors the C-D4 response body.
type sfCostUsageSessionResponse struct {
	SessionID string             `json:"session_id"`
	Totals    sfCostUsageTotals  `json:"totals"`
	ByModel   []sfCostUsageModel `json:"by_model"`
}

// sfCostSessionUsageServer seeds a metrics store with two session rows (one
// estimated, one provider_reported) plus an unrelated session row, and wires
// the REST mux.
func sfCostSessionUsageServer(t *testing.T) (*http.ServeMux, *metrics.Store) {
	t.Helper()
	store, err := metrics.NewStore(&metrics.StoreConfig{
		DatabasePath:  filepath.Join(t.TempDir(), "metrics.db"),
		BatchSize:     1,
		FlushInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("metrics store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now()
	for _, rec := range []metrics.LLMCallRecord{
		{
			Timestamp: now, Provider: "prov-a", ModelID: "model-a",
			SessionID: "session-abc", TokensSent: 100, TokensRecv: 20,
			TokensCached: 10, ReasoningTokens: 5, CostUSD: 0.5,
			CostStatus: "estimated", CostSource: "models_json5",
		},
		{
			Timestamp: now, Provider: "prov-b", ModelID: "model-b",
			SessionID: "session-abc", TokensSent: 40, TokensRecv: 10,
			CostUSD:    0.25,
			CostStatus: "provider_reported", CostSource: "provider",
		},
		{
			Timestamp: now, Provider: "prov-a", ModelID: "model-a",
			SessionID: "session-other", TokensSent: 999, TokensRecv: 999,
			CostUSD:    9.99,
			CostStatus: "estimated", CostSource: "models_json5",
		},
	} {
		store.RecordLLMCall(rec)
	}

	s := NewServer(ServerConfig{}, nil, nil, store, nil, nil)
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)
	return mux, store
}

// TestGateUsageSession_ShapeAndTotals: fixture rows are aggregated per
// session into the exact C-D4 shape.
func TestGateUsageSession_ShapeAndTotals(t *testing.T) {
	mux, _ := sfCostSessionUsageServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/session/session-abc?days=30", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}

	var body sfCostUsageSessionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v (body: %s)", err, w.Body.String())
	}
	if body.SessionID != "session-abc" {
		t.Errorf("session_id = %q, want session-abc", body.SessionID)
	}
	tot := body.Totals
	if tot.Calls != 2 || tot.InputTokens != 140 || tot.OutputTokens != 30 ||
		tot.CachedTokens != 10 || tot.ReasoningTokens != 5 {
		t.Errorf("totals counters = %+v, want calls=2 input=140 output=30 cached=10 reasoning=5", tot)
	}
	if math.Abs(tot.CostUSD-0.75) > 1e-9 {
		t.Errorf("totals cost_usd = %v, want 0.75", tot.CostUSD)
	}
	if math.Abs(tot.Estimated-0.5) > 1e-9 {
		t.Errorf("totals estimated = %v, want 0.5", tot.Estimated)
	}
	if math.Abs(tot.ProviderReported-0.25) > 1e-9 {
		t.Errorf("totals provider_reported = %v, want 0.25", tot.ProviderReported)
	}
	if math.Abs(tot.Unpriced) > 1e-9 {
		t.Errorf("totals unpriced = %v, want 0", tot.Unpriced)
	}

	if len(body.ByModel) != 2 {
		t.Fatalf("by_model len = %d, want 2 (%+v)", len(body.ByModel), body.ByModel)
	}
	byModel := map[string]sfCostUsageModel{}
	for _, m := range body.ByModel {
		byModel[m.ModelID] = m
	}
	ma, ok := byModel["model-a"]
	if !ok {
		t.Fatalf("by_model missing model-a: %+v", body.ByModel)
	}
	if ma.Provider != "prov-a" || ma.Calls != 1 || ma.InputTokens != 100 || ma.OutputTokens != 20 ||
		ma.CachedTokens != 10 || ma.ReasoningTokens != 5 ||
		math.Abs(ma.CostUSD-0.5) > 1e-9 || ma.CostStatus != "estimated" {
		t.Errorf("by_model[model-a] = %+v, want provider=prov-a calls=1 in=100 out=20 cached=10 reasoning=5 cost=0.5 status=estimated", ma)
	}
	mb, ok := byModel["model-b"]
	if !ok {
		t.Fatalf("by_model missing model-b: %+v", body.ByModel)
	}
	if mb.Provider != "prov-b" || mb.Calls != 1 || mb.InputTokens != 40 || mb.OutputTokens != 10 ||
		math.Abs(mb.CostUSD-0.25) > 1e-9 || mb.CostStatus != "provider_reported" {
		t.Errorf("by_model[model-b] = %+v, want provider=prov-b calls=1 in=40 out=10 cost=0.25 status=provider_reported", mb)
	}
}

// TestGateUsageSession_UnknownSession: an unknown session id answers 200 with
// zero totals and a non-null empty by_model array.
func TestGateUsageSession_UnknownSession(t *testing.T) {
	mux, _ := sfCostSessionUsageServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/session/session-missing?days=30", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}

	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	bm, ok := raw["by_model"].([]any)
	if !ok {
		t.Fatalf("by_model = %#v, want non-null array", raw["by_model"])
	}
	if len(bm) != 0 {
		t.Errorf("by_model len = %d, want 0 for unknown session", len(bm))
	}

	var body sfCostUsageSessionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode typed response: %v", err)
	}
	if body.Totals.Calls != 0 || body.Totals.CostUSD != 0 ||
		body.Totals.InputTokens != 0 || body.Totals.OutputTokens != 0 {
		t.Errorf("unknown-session totals = %+v, want all zero", body.Totals)
	}
}

// TestGateUsageSession_BadDaysParam: a non-numeric days param is a 400.
func TestGateUsageSession_BadDaysParam(t *testing.T) {
	mux, _ := sfCostSessionUsageServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/session/session-abc?days=abc", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(strings.ToLower(w.Body.String()), "days") {
		t.Errorf("400 body %q should name the invalid days parameter", w.Body.String())
	}
}
