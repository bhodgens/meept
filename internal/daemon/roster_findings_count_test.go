package daemon

// roster_findings_count_test.go — issue #243 pins (2026-12-22): the
// agents.roster snapshot performs NO per-employee audit COUNT, and the
// lazy agents.findings.count RPC returns the exact detail-window count.
//
// The roster store traffic is counted at the SQL DRIVER level (same
// pattern as internal/agent/planner_interview_scangate_test.go): the
// employee Manager holds a concrete *employee.AuditStore (a struct double
// cannot intercept), so the pins register a wrapping driver whose
// connections forward to the production sqlite driver and count every
// employee_audit_findings query the real store issues. Production seams
// untouched; every counted query lands on production storage.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/rpc"
	"modernc.org/sqlite"
)

// rosterAuditCountDriver wraps the production sqlite driver, counting
// every query against the employee_audit_findings table (the per-employee
// COUNT lane issue #243 removed from the roster snapshot).
type rosterAuditCountDriver struct {
	count *atomic.Int64
}

func (d *rosterAuditCountDriver) Open(name string) (driver.Conn, error) {
	inner, err := new(sqlite.Driver).Open(name)
	if err != nil {
		return nil, err
	}
	return &rosterAuditCountConn{inner: inner, count: d.count}, nil
}

// rosterAuditCountConn forwards to the real sqlite conn and counts queries
// via the legacy driver.Queryer seam modernc implements (Query carries the
// SQL text inline, so no Prepare interception is needed).
type rosterAuditCountConn struct {
	inner driver.Conn
	count *atomic.Int64
}

func (c *rosterAuditCountConn) Prepare(q string) (driver.Stmt, error) {
	return c.inner.Prepare(q)
}

func (c *rosterAuditCountConn) Close() error { return c.inner.Close() }

// Begin satisfies the legacy driver.Conn interface; database/sql routes
// through it only for transactions (the audit store never opens one).
func (c *rosterAuditCountConn) Begin() (driver.Tx, error) {
	//lint:ignore SA1019 legacy Conn seam is required to implement driver.Conn for the counting driver
	return c.inner.Begin()
}

func (c *rosterAuditCountConn) Query(q string, args []driver.Value) (driver.Rows, error) {
	c.countQuery(q)
	//lint:ignore SA1019 modernc's conn implements only the legacy Queryer seam; SQL text is needed to count audit SELECTs
	qr, ok := c.inner.(driver.Queryer)
	if !ok {
		return nil, fmt.Errorf("roster findings count: sqlite conn is not a Queryer")
	}
	return qr.Query(q, args)
}

func (c *rosterAuditCountConn) Exec(cmd string, args []driver.Value) (driver.Result, error) {
	//lint:ignore SA1019 modernc's conn implements only the legacy Execer seam; forward writes to production storage
	er, ok := c.inner.(driver.Execer)
	if !ok {
		return nil, fmt.Errorf("roster findings count: sqlite conn is not an Execer")
	}
	return er.Exec(cmd, args)
}

// countQuery counts employee_audit_findings reads (the migrate DDL and
// writes pass through uncounted; the pin is about the per-poll COUNT).
func (c *rosterAuditCountConn) countQuery(q string) {
	if c.count != nil && strings.Contains(strings.ToUpper(q), "EMPLOYEE_AUDIT_FINDINGS") &&
		strings.Contains(strings.ToUpper(q), "SELECT") {
		c.count.Add(1)
	}
}

// newRosterCountFixture builds a Components over a REAL bot store +
// employee manager whose audit store runs on the counting driver, and
// hires nHired employees. Returns the components and the audit-query
// counter. Counted queries land on production storage (real sqlite db).
func newRosterCountFixture(t *testing.T, nHired int) (*Components, *atomic.Int64) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	logger := slog.New(slog.DiscardHandler)

	botStore, err := bot.NewStore(filepath.Join(dir, "bots.db"))
	if err != nil {
		t.Fatalf("bot store: %v", err)
	}
	t.Cleanup(func() { _ = botStore.Close() })
	botMgr := bot.NewManager(botStore, nil)

	cs, err := employee.NewConstitutionStore(filepath.Join(dir, "constitutions.db"), logger)
	if err != nil {
		t.Fatalf("constitution store: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	var count atomic.Int64
	drvName := "roster-findings-count-" + t.Name()
	sql.Register(drvName, &rosterAuditCountDriver{count: &count})
	dbPath := filepath.Join(dir, "audit.db")
	db, err := sql.Open(drvName, dbPath)
	if err != nil {
		t.Fatalf("open counted audit db: %v", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		t.Fatalf("ping counted audit db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	as, err := employee.NewAuditStoreFromDB(db)
	if err != nil {
		t.Fatalf("audit store from counted db: %v", err)
	}

	empMgr := employee.NewManagerWithStores(botMgr, botStore, cs, nil, as, logger)
	for i := 0; i < nHired; i++ {
		id := fmt.Sprintf("emp-%d", i)
		if err := botMgr.CreateBot(ctx, bot.BotDefinition{
			ID: id, Name: id, Prompt: "p", Enabled: true,
			Triggers: []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		}); err != nil {
			t.Fatalf("create employee bot row %q: %v", id, err)
		}
		if err := cs.Put(ctx, id, employee.Constitution{Purpose: "issue 243 probe"}); err != nil {
			t.Fatalf("put constitution %q: %v", id, err)
		}
	}
	// Re-prime the manager's constitution cache so ListEmployees sees the
	// hires (the store was written after construction).
	empMgr.SetConstitutionStore(cs)

	return &Components{BotManager: botMgr, EmployeeManager: empMgr}, &count
}

// TestRosterRPCSnapshot_NoPerEmployeeAuditCount pins the issue #243 fix:
// ONE roster snapshot (the work takeRosterEmployeeSnapshot does per
// agents.roster call, polled every 5s by the macOS menubar) issues ZERO
// queries against the audit store, no matter how many employees are
// hired. Red-proof: restoring the per-employee CountAuditFindings loop
// makes this counter tick nHired times and the pin fails.
func TestRosterRPCSnapshot_NoPerEmployeeAuditCount(t *testing.T) {
	ctx := context.Background()
	const nHired = 3
	c, count := newRosterCountFixture(t, nHired)

	if got := count.Load(); got != 0 {
		t.Fatalf("fixture itself ran %d audit queries before the snapshot; the pin needs a clean counter", got)
	}

	snap := takeRosterEmployeeSnapshot(c, ctx, slog.New(slog.DiscardHandler))
	if len(snap.employees) != nHired {
		t.Fatalf("snapshot employees = %d, want %d", len(snap.employees), nHired)
	}
	if got := count.Load(); got != 0 {
		t.Fatalf("roster snapshot issued %d audit-store queries, want 0 (issue #243: no per-employee COUNT per poll)", got)
	}

	// The full wired roster call must stay clean too (the snapshot is the
	// only part with audit access, but pin the production seam, not just
	// the helper).
	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, slog.New(slog.DiscardHandler))
	registerRosterRPC(c, srv, slog.New(slog.DiscardHandler))
	if _, err := srv.CallMethod(ctx, "agents.roster", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("agents.roster: %v", err)
	}
	if got := count.Load(); got != 0 {
		t.Fatalf("full agents.roster call issued %d audit-store queries, want 0", got)
	}
}

// TestRosterRPCRows_FindingsCountZeroOmitted pins the wire half: with
// findings seeded for an employee, the roster row still carries NO
// findings_count key (zero-omitted), so the menubar/TUI list payload does
// not silently advertise a stale always-zero column.
func TestRosterRPCRows_FindingsCountZeroOmitted(t *testing.T) {
	ctx := context.Background()
	c, _ := newRosterCountFixture(t, 2)

	// Seed a finding so the "absent because empty" excuse is off the table.
	mgr := c.EmployeeManager
	if err := mgr.AuditStore().Create(ctx, employee.AuditFinding{
		EmployeeID: "emp-0", Severity: employee.SeverityWarning,
		Checkpoint: employee.CheckpointPostTurn,
	}); err != nil {
		t.Fatalf("seed finding: %v", err)
	}

	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, slog.New(slog.DiscardHandler))
	registerRosterRPC(c, srv, slog.New(slog.DiscardHandler))
	res, err := srv.CallMethod(ctx, "agents.roster", json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("agents.roster: %v", err)
	}
	env, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("roster envelope type %T", res)
	}
	rows, ok := env["agents"].([]rpc.RosterEntry)
	if !ok {
		t.Fatalf("agents rows type %T", env["agents"])
	}
	for _, row := range rows {
		raw, err := json.Marshal(row)
		if err != nil {
			t.Fatalf("marshal row %q: %v", row.ID, err)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil {
			t.Fatalf("unmarshal row %q: %v", row.ID, err)
		}
		if row.Type != rpc.RosterTypeEmployee {
			continue
		}
		if v, present := keys["findings_count"]; present {
			t.Errorf("employee row %q carries findings_count %s on the wire (issue #243: roster no longer populates it)", row.ID, v)
		}
	}
}

// TestFindingsCountRPC_ExactWindowCount pins the lazy fetch: the
// agents.findings.count RPC returns the exact count in the detail view's
// 168h window (default and explicit since), beyond the audit store's
// 100-row List cap, and errors without employee_id.
func TestFindingsCountRPC_ExactWindowCount(t *testing.T) {
	ctx := context.Background()
	c, _ := newRosterCountFixture(t, 2)

	// Give emp-0 another audit-store surface via the manager's own store.
	as := c.EmployeeManager.AuditStore()
	now := time.Now().UTC()
	const inWindow = 104 // beyond the 100-row List cap (wave-4 exactness)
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

	srv := rpc.New(&rpc.Config{SocketPath: ""}, nil, slog.New(slog.DiscardHandler))
	registerRosterRPC(c, srv, slog.New(slog.DiscardHandler))

	call := func(t *testing.T, params string) map[string]any {
		t.Helper()
		res, err := srv.CallMethod(ctx, "agents.findings.count", json.RawMessage(params))
		if err != nil {
			t.Fatalf("agents.findings.count(%s): %v", params, err)
		}
		m, ok := res.(map[string]any)
		if !ok {
			t.Fatalf("result type %T", res)
		}
		return m
	}

	// Default window = the detail view's 168h; exact beyond the List cap.
	m := call(t, `{"employee_id":"emp-0"}`)
	if got := m["count"].(int); got != inWindow {
		t.Errorf("default-window count = %d, want %d (exact beyond the 100-row List cap)", got, inWindow)
	}
	if w := m["window"].(string); w != rosterFindingsWindow.String() {
		t.Errorf("default window = %q, want %q", w, rosterFindingsWindow.String())
	}

	// Explicit since overrides the default window. Boundary note: the
	// store's window is (now - since, now], so findings stamped exactly
	// at the -1h boundary fall outside a since=1h window — assert the
	// -3h old batch instead.
	m = call(t, `{"employee_id":"emp-0","since":"2h"}`)
	if got := m["count"].(int); got != inWindow {
		t.Errorf("2h-window count = %d, want %d", got, inWindow)
	}

	// Employee isolation.
	m = call(t, `{"employee_id":"emp-1"}`)
	if got := m["count"].(int); got != 1 {
		t.Errorf("emp-1 count = %d, want 1", got)
	}

	// employee_id is required.
	if _, err := srv.CallMethod(ctx, "agents.findings.count", json.RawMessage(`{}`)); err == nil {
		t.Error("agents.findings.count without employee_id must error")
	}

	// Unwired audit store degrades to count 0 (fail-soft posture), not an error.
	nilAudit := &Components{}
	srv2 := rpc.New(&rpc.Config{SocketPath: ""}, nil, slog.New(slog.DiscardHandler))
	registerRosterRPC(nilAudit, srv2, slog.New(slog.DiscardHandler))
	res, err := srv2.CallMethod(ctx, "agents.findings.count", json.RawMessage(`{"employee_id":"emp-0"}`))
	if err != nil {
		t.Fatalf("unwired audit count must be fail-soft, got error: %v", err)
	}
	if m := res.(map[string]any); m["count"].(int) != 0 {
		t.Errorf("unwired audit count = %v, want 0", m["count"])
	}
}
