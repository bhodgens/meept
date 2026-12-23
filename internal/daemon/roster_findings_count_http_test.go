package daemon

// roster_findings_count_http_test.go — issue #310 e2e pin (2026-12-22):
// the menubar-facing HTTP route GET
// /api/v1/agents/{id}/audit/findings-count must serve the REAL dispatch
// chain the daemon wires (internal/daemon/daemon.go:
// AgentAPIHandler(RPCCallback(rpcServer.CallMethod)) -> rpcServer ->
// registerRosterRPC's agents.findings.count) against a real sqlite audit
// store. Pinned here: the wire JSON shape {"employee_id","window","count"}
// and the 168h rosterFindingsWindow default, exactly as the RPC-side twin
// TestFindingsCountRPC_ExactWindowCount pins them below the RPC boundary.
//
// Red-proof: before the fix api_handlers.go registered no pattern for the
// longer path (Go 1.22 ServeMux patterns are exact; GET
// /api/v1/agents/{id}/audit does not match .../audit/findings-count), so
// the route 404'd — asserted by the route-registered pin in
// internal/employee/api_findings_count_route_test.go.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/rpc"
)

// TestFindingsCountHTTPEndToEnd drives the new route through the
// production wiring shape (HTTP handler -> real rpc.Server ->
// registerRosterRPC -> real audit store) and pins the exact response
// shape, the 168h default window, the since pass-through, employee
// isolation, and the invalid-since 400.
func TestFindingsCountHTTPEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c, _ := newRosterCountFixture(t, 2)

	// Seed beyond the audit List's 100-row cap: the count must be exact,
	// not capped — that is the reason the menubar must call THIS route
	// rather than agents.audit.list.
	as := c.EmployeeManager.AuditStore()
	now := time.Now().UTC()
	const inWindow = 103
	for i := 0; i < inWindow; i++ {
		if err := as.Create(ctx, employee.AuditFinding{
			EmployeeID: "emp-0", Severity: employee.SeverityInfo,
			Checkpoint: employee.CheckpointPostTurn, DetectedAt: now.Add(-time.Hour),
		}); err != nil {
			t.Fatalf("create in-window finding %d: %v", i, err)
		}
	}
	if err := as.Create(ctx, employee.AuditFinding{
		EmployeeID: "emp-0", Severity: employee.SeverityInfo,
		Checkpoint: employee.CheckpointPostTurn, DetectedAt: now.Add(-200 * time.Hour),
	}); err != nil {
		t.Fatalf("create out-of-window finding: %v", err)
	}
	if err := as.Create(ctx, employee.AuditFinding{
		EmployeeID: "emp-1", Severity: employee.SeverityInfo,
		Checkpoint: employee.CheckpointPostTurn, DetectedAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("create other-employee finding: %v", err)
	}

	// The exact wiring daemon.go performs for /api/v1/agents/*.
	srv := newRosterCountRPCServer(t, c)
	handler := employee.NewAgentAPIHandler(employee.RPCCallback(srv.CallMethod))
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	get := func(t *testing.T, path string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var m map[string]any
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
				t.Fatalf("decode response %s: %v", rec.Body.String(), err)
			}
		}
		return rec.Code, m
	}

	// Shape + 168h default window + exact (uncapped) count.
	code, m := get(t, "/api/v1/agents/emp-0/audit/findings-count")
	if code != http.StatusOK {
		t.Fatalf("default-window GET status = %d, body = %s", code, m)
	}
	for _, key := range []string{"employee_id", "window", "count"} {
		if _, ok := m[key]; !ok {
			t.Errorf("response missing key %q (wire shape {employee_id,window,count}): %v", key, m)
		}
	}
	if got, ok := m["count"].(float64); !ok || int(got) != inWindow {
		t.Errorf("count = %v, want %d (exact beyond the 100-row List cap)", m["count"], inWindow)
	}
	if got := m["window"]; got != "168h0m0s" {
		t.Errorf("window = %v, want %q (rosterFindingsWindow = 168h, wire via Duration.String())", got, "168h0m0s")
	}
	if got := m["employee_id"]; got != "emp-0" {
		t.Errorf("employee_id = %v, want emp-0", got)
	}

	// Explicit since overrides the default window (window reflects it).
	code, m = get(t, "/api/v1/agents/emp-0/audit/findings-count?since=2h")
	if code != http.StatusOK {
		t.Fatalf("since=2h GET status = %d", code)
	}
	if got, ok := m["count"].(float64); !ok || int(got) != inWindow {
		t.Errorf("since=2h count = %v, want %d", m["count"], inWindow)
	}

	// Employee isolation across the HTTP boundary.
	code, m = get(t, "/api/v1/agents/emp-1/audit/findings-count")
	if code != http.StatusOK {
		t.Fatalf("emp-1 GET status = %d", code)
	}
	if got, ok := m["count"].(float64); !ok || int(got) != 1 {
		t.Errorf("emp-1 count = %v, want 1", m["count"])
	}

	// Invalid since duration must surface as 400 (the RPC error text
	// carries "invalid", which the dispatch maps to Bad Request).
	if code, _ = get(t, "/api/v1/agents/emp-0/audit/findings-count?since=nonsense"); code != http.StatusBadRequest {
		t.Errorf("since=nonsense status = %d, want 400", code)
	}
}

// newRosterCountRPCServer mirrors the roster test's registration seam:
// registerRosterRPC on a real rpc.Server (the agents.findings.count
// handler lives there beside agents.roster).
func newRosterCountRPCServer(t *testing.T, c *Components) *rpc.Server {
	t.Helper()
	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, slog.New(slog.DiscardHandler))
	registerRosterRPC(c, srv, slog.New(slog.DiscardHandler))
	return srv
}
