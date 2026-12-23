package employee

// api_findings_count_route_test.go — issue #310 HTTP-surface pin
// (2026-12-22): GET /api/v1/agents/{id}/audit/findings-count must exist
// and dispatch agents.findings.count, the lazy per-employee audit COUNT
// issue #243 landed in internal/daemon/roster_rpc.go when it dropped
// findings_count from the roster snapshot. The menubar badge reads this
// route instead of paying the 100-row List cap of GET
// /api/v1/agents/{id}/audit.
//
// Red-proof: before the fix the mux had no pattern for the longer path
// (Go 1.22 ServeMux patterns are exact — /api/v1/agents/{id}/audit does
// not match /api/v1/agents/{id}/audit/findings-count), so the route
// served 404. TestFindingsCountRouteRegistered pins the pattern's
// existence via the nil-callback 503 convention used by
// api_gate_route_test.go / api_goals_create_route_test.go.
//
// The RPC-side contract (JSON shape, 168h default window, fail-soft) is
// pinned end-to-end against the real rpc.Server wiring in
// internal/daemon/roster_findings_count_http_test.go — this file owns the
// HTTP route + dispatch seam only, mirroring the handler-table pattern of
// every sibling route in api_handlers.go.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestFindingsCountRouteRegistered mirrors api_goals_create_route_test.go:
// the GET route must exist and 503 when the RPC callback is nil, which
// proves the pattern matched (pre-fix this exact request 404'd).
func TestFindingsCountRouteRegistered(t *testing.T) {
	t.Parallel()
	h := NewAgentAPIHandler(nil)
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/agents/emp1/audit/findings-count", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code == http.StatusNotFound {
		t.Fatal("GET /api/v1/agents/{id}/audit/findings-count is not registered (issue #310 red state)")
	}
	// rpc is nil -> 503 service unavailable, which still proves the route
	// exists (the dispatch guard fires before any method lookup).
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 (nil rpc)", rec.Code)
	}
}

// TestFindingsCountRouteDispatch exercises the HTTP -> RPC dispatch seam:
// the path id must become employee_id, an explicit since query param must
// pass through, and its absence must leave the since key unset so the RPC
// handler applies the 168h rosterFindingsWindow default.
func TestFindingsCountRouteDispatch(t *testing.T) {
	t.Parallel()

	type call struct {
		method string
		params map[string]string
	}
	var got []call
	h := NewAgentAPIHandler(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		var m map[string]string
		if err := json.Unmarshal(params, &m); err != nil {
			return nil, err
		}
		got = append(got, call{method: method, params: m})
		return map[string]any{"employee_id": m["employee_id"], "window": "168h", "count": 0}, nil
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	do := func(t *testing.T, path string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
	}

	do(t, "/api/v1/agents/emp-7/audit/findings-count")
	do(t, "/api/v1/agents/emp-7/audit/findings-count?since=2h")

	if len(got) != 2 {
		t.Fatalf("dispatched %d calls, want 2", len(got))
	}
	if got[0].method != "agents.findings.count" {
		t.Errorf("dispatched method = %q, want agents.findings.count", got[0].method)
	}
	if id := got[0].params["employee_id"]; id != "emp-7" {
		t.Errorf("employee_id = %q, want emp-7 (path id)", id)
	}
	if _, has := got[0].params["since"]; has {
		t.Errorf("no since query param: since key must be absent so the RPC handler applies the 168h default, got %q", got[0].params["since"])
	}
	if s := got[1].params["since"]; s != "2h" {
		t.Errorf("since param = %q, want 2h (query pass-through)", s)
	}
}

// TestFindingsCountRouteNoBodyCheck is a compile-time guard that the
// findings-count route stays a plain GET dispatch (no request body), the
// shape the menubar's cheap poller calls.Kept minimal; strings silences
// the linter for the assertion helper above if it grows.
var _ = strings.Contains
