package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/employee"
)

// --- stubs (mirror the existing daemon wiring-test style) ---

// stubACPLoop records RunOnce calls (including the ctx it received, so
// D6 ctx-stamping is assertable) and returns a canned reply. It also
// records the C2 prefix armed via SetTurnSystemPrefix (latest wins,
// empty ignored — mirroring the *agent.AgentLoop seam).
type stubACPLoop struct {
	mu      sync.Mutex
	calls   []stubLoopCall
	reply   string
	err     error
	gotCtxs []context.Context
	prefix  string
}

type stubLoopCall struct {
	userMessage    string
	conversationID string
}

func (s *stubACPLoop) SetTurnSystemPrefix(prefix string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if prefix == "" {
		return
	}
	s.prefix = prefix
}

// armedPrefix returns the prefix the executor armed ("" when none).
func (s *stubACPLoop) armedPrefix() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prefix
}

func (s *stubACPLoop) RunOnce(ctx context.Context, userMessage, conversationID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, stubLoopCall{userMessage: userMessage, conversationID: conversationID})
	s.gotCtxs = append(s.gotCtxs, ctx)
	if s.err != nil {
		return "", s.err
	}
	return s.reply, nil
}

func (s *stubACPLoop) lastCall() (stubLoopCall, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return stubLoopCall{}, false
	}
	return s.calls[len(s.calls)-1], true
}

func (s *stubACPLoop) lastCtx() (context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.gotCtxs) == 0 {
		return nil, false
	}
	return s.gotCtxs[len(s.gotCtxs)-1], true
}

// stubTurnAudit records AuditFinding writes for the D6 attribution test.
type stubTurnAudit struct {
	mu       sync.Mutex
	findings []employee.AuditFinding
	err      error
}

func (s *stubTurnAudit) Create(_ context.Context, f employee.AuditFinding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	s.findings = append(s.findings, f)
	return nil
}

func (s *stubTurnAudit) only(t *testing.T) employee.AuditFinding {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.findings) != 1 {
		t.Fatalf("audit findings = %d, want 1 (%+v)", len(s.findings), s.findings)
	}
	return s.findings[0]
}

// stubSpecSource is an acpSpecSource over a plain map.
type stubSpecSource struct {
	specs map[string]*agent.AgentSpec
}

func (s stubSpecSource) GetSpec(id string) (*agent.AgentSpec, bool) {
	spec, ok := s.specs[id]
	return spec, ok
}

// recording default executor: proves the non-acp path is untouched.
type sentinelExecutor struct{ called int }

func (s *sentinelExecutor) ExecuteBot(context.Context, string, string) (string, int, error) {
	s.called++
	return "local", 7, nil
}

func bufLogger(t *testing.T, buf *bytes.Buffer) *slog.Logger {
	t.Helper()
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func acpSpec(mode string) *agent.AgentSpec {
	return &agent.AgentSpec{
		ID:       "bob",
		Executor: "acp",
		ACP:      &agent.ACPSpec{Agent: "hermes", Persona: "borg", PermissionMode: mode},
	}
}

func acpEmployee(tier employee.AutonomyTier) employee.Employee {
	emp := employee.Employee{
		ID:            "alice",
		Prompt:        "work",
		Enabled:       true,
		ExecutorAgent: "bob",
	}
	emp.Constitution = employee.Constitution{
		Purpose:      "test",
		Role:         "tester",
		Charter:      "test things",
		AutonomyTier: tier,
		EscalatesTo:  []string{"role:user"},
		Version:      1,
	}
	return emp
}

// --- adapter routing tests ---

func TestACPEmployeeExecutorAdapter_RoutesToReferencedLoop(t *testing.T) {
	t.Parallel()
	loop := &stubACPLoop{reply: "harness says done"}
	resolve := func(agentID string) (acpTurnRunner, error) {
		if agentID != "bob" {
			return nil, fmt.Errorf("unexpected agent %q", agentID)
		}
		return loop, nil
	}
	a := &acpEmployeeExecutorAdapter{
		employeeID:  "alice",
		agentID:     "bob",
		resolveLoop: resolve,
		logger:      slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}

	// systemPrompt must be ignored (D2: unused-by-design); the userMessage
	// rides RunOnce. A non-empty systemPrompt that leaks would show up in
	// no recorded field, so assert the call carries exactly the userMessage.
	out, tokens, err := a.ExecuteBot(context.Background(), "IGNORED SYSTEM PROMPT", "do the thing")
	if err != nil {
		t.Fatalf("ExecuteBot: %v", err)
	}
	if out != "harness says done" {
		t.Errorf("output = %q, want harness reply", out)
	}
	if tokens != 0 {
		t.Errorf("tokens = %d, want 0 (no cost signal on the acp wire, D4-A)", tokens)
	}
	call, ok := loop.lastCall()
	if !ok {
		t.Fatal("referenced loop was never called")
	}
	if call.userMessage != "do the thing" {
		t.Errorf("userMessage = %q, want %q", call.userMessage, "do the thing")
	}
	if call.conversationID != employee.EmployeeChatSessionID("alice") {
		t.Errorf("conversation id %q, want standing session %q", call.conversationID, employee.EmployeeChatSessionID("alice"))
	}
}

// TestACPEmployeeExecutorAdapter_ArmsConstitutionPrefix pins the C2
// contract: ExecuteBot arms the systemPrompt as the loop's one-shot turn
// prefix (SetTurnSystemPrefix) on the loop that runs the turn. RED before
// the fix: the adapter dropped the param. Mirrors the local-lane posture
// in employee_service_adapter.go:395 (empty prompt ignored, latest wins).
func TestACPEmployeeExecutorAdapter_ArmsConstitutionPrefix(t *testing.T) {
	t.Parallel()
	loop := &stubACPLoop{reply: "done"}
	a := &acpEmployeeExecutorAdapter{
		employeeID:  "alice",
		agentID:     "bob",
		resolveLoop: func(string) (acpTurnRunner, error) { return loop, nil },
		logger:      slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
	if _, _, err := a.ExecuteBot(context.Background(), "constitution: test safely", "work"); err != nil {
		t.Fatalf("ExecuteBot: %v", err)
	}
	if got := loop.armedPrefix(); got != "constitution: test safely" {
		t.Errorf("armed prefix = %q, want the constitution prompt", got)
	}
}

// TestACPEmployeeExecutorAdapter_EmptyPrefixIgnored: an empty systemPrompt
// must not arm anything (SetTurnSystemPrefix ignores empty, one-shot seam).
func TestACPEmployeeExecutorAdapter_EmptyPrefixIgnored(t *testing.T) {
	t.Parallel()
	loop := &stubACPLoop{reply: "ok"}
	a := &acpEmployeeExecutorAdapter{
		employeeID:  "alice",
		agentID:     "bob",
		resolveLoop: func(string) (acpTurnRunner, error) { return loop, nil },
		logger:      slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
	if _, _, err := a.ExecuteBot(context.Background(), "", "x"); err != nil {
		t.Fatalf("ExecuteBot: %v", err)
	}
	if got := loop.armedPrefix(); got != "" {
		t.Errorf("armed prefix = %q, want empty (nothing armed)", got)
	}
}

func TestACPEmployeeExecutorAdapter_ResolverErrors(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))

	t.Run("nil resolver", func(t *testing.T) {
		a := &acpEmployeeExecutorAdapter{employeeID: "alice", agentID: "bob", logger: logger}
		_, tokens, err := a.ExecuteBot(context.Background(), "", "x")
		if err == nil || tokens != 0 {
			t.Fatalf("expected error with 0 tokens, got (%v, %d)", err, tokens)
		}
	})

	t.Run("resolve failure passes through", func(t *testing.T) {
		want := errors.New("agent spec not found: bob")
		a := &acpEmployeeExecutorAdapter{
			employeeID: "alice", agentID: "bob", logger: logger,
			resolveLoop: func(string) (acpTurnRunner, error) { return nil, want },
		}
		_, _, err := a.ExecuteBot(context.Background(), "", "x")
		if !errors.Is(err, want) {
			t.Fatalf("err = %v, want wrapped %v", err, want)
		}
	})

	t.Run("loop error returns (0, err) and logs", func(t *testing.T) {
		loop := &stubACPLoop{err: errors.New("harness blew up")}
		a := &acpEmployeeExecutorAdapter{
			employeeID: "alice", agentID: "bob", logger: logger,
			resolveLoop: func(string) (acpTurnRunner, error) { return loop, nil },
		}
		out, tokens, err := a.ExecuteBot(context.Background(), "", "x")
		if err == nil || out != "" || tokens != 0 {
			t.Fatalf("got (%q, %d, %v), want (\"\", 0, err)", out, tokens, err)
		}
	})
}

func TestACPEmployeeLoopResolver_NilRegistry(t *testing.T) {
	t.Parallel()
	resolve := acpEmployeeLoopResolver(nil)
	loop, err := resolve("bob")
	if err == nil || loop != nil {
		t.Fatalf("nil registry must fail loudly, got (loop=%v, err=%v)", loop, err)
	}
}

// --- wiring-helper guard tests (D1/D3/D4 + byte-identical path) ---

func TestEmployeeBotExecutor_NonACPEmployeeUntouched(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := bufLogger(t, &buf)
	sentinel := &sentinelExecutor{}
	resolveCalled := false
	resolve := func(string) (acpTurnRunner, error) { resolveCalled = true; return nil, nil } //nolint:nilnil // test stub: never invoked on the non-acp path being pinned

	emp := employee.Employee{ID: "plain", Prompt: "p"}
	emp.Constitution = employee.Constitution{Purpose: "x", AutonomyTier: employee.Tier1Reactive}

	// A BROKEN registry would be irrelevant: the empty-ExecutorAgent path
	// must not read it at all (byte-identical path for non-acp employees).
	src := stubSpecSource{specs: map[string]*agent.AgentSpec{}}
	got, refuse := employeeBotExecutor(emp, sentinel, src, "permissive", resolve, nil, logger)
	if refuse {
		t.Fatal("non-acp employee must never be refused")
	}
	if got == nil || got != sentinel {
		t.Error("non-acp employee must receive the default executor unchanged")
	}
	if resolveCalled {
		t.Error("resolver must not be consulted for a non-acp employee")
	}
	if buf.Len() != 0 {
		t.Errorf("non-acp path must log nothing, got: %s", buf.String())
	}
}

func TestEmployeeBotExecutor_D1Validation(t *testing.T) {
	t.Parallel()

	t.Run("unknown target refused with error", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		src := stubSpecSource{specs: map[string]*agent.AgentSpec{}}
		got, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, src, "decision", dummyResolver(), nil, logger)
		if !refuse || got != nil {
			t.Fatalf("unknown agent must refuse: got=%v refuse=%v", got, refuse)
		}
		if !strings.Contains(buf.String(), "level=ERROR") || !strings.Contains(buf.String(), "unknown agent") {
			t.Errorf("expected ERROR naming unknown agent, got: %s", buf.String())
		}
	})

	t.Run("non-acp target refused", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		src := stubSpecSource{specs: map[string]*agent.AgentSpec{
			"bob": {ID: "bob", Executor: "local"},
		}}
		_, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, src, "decision", dummyResolver(), nil, logger)
		if !refuse {
			t.Fatal("non-acp target must refuse")
		}
		msg := buf.String()
		if !strings.Contains(msg, "level=ERROR") || !strings.Contains(msg, "not acp-backed") {
			t.Errorf("expected 'not acp-backed' ERROR, got: %s", msg)
		}
	})

	t.Run("acp executor without acp block refused", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		src := stubSpecSource{specs: map[string]*agent.AgentSpec{
			"bob": {ID: "bob", Executor: "acp"},
		}}
		_, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, src, "decision", dummyResolver(), nil, logger)
		if !refuse {
			t.Fatal("executor: acp with nil acp block must refuse")
		}
	})

	t.Run("nil registry refused", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		_, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, nil, "decision", dummyResolver(), nil, logger)
		if !refuse {
			t.Fatal("executor_agent with no registry must refuse (cannot validate)")
		}
	})
}

func TestEmployeeBotExecutor_D3TierPermissionGuard(t *testing.T) {
	t.Parallel()
	src := stubSpecSource{specs: map[string]*agent.AgentSpec{"bob": acpSpec("")}}

	t.Run("tier3 + agent override permissive refused", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		s := stubSpecSource{specs: map[string]*agent.AgentSpec{"bob": acpSpec("permissive")}}
		got, refuse := employeeBotExecutor(acpEmployee(employee.Tier3Autonomous), nil, s, "human", dummyResolver(), nil, logger)
		if !refuse || got != nil {
			t.Fatalf("tier-3 permissive must refuse: got=%v refuse=%v", got, refuse)
		}
		msg := buf.String()
		for _, want := range []string{"level=ERROR", "alice", "bob", "tier_3_autonomous", "permissive"} {
			if !strings.Contains(msg, want) {
				t.Errorf("error log missing %q, got: %s", want, msg)
			}
		}
	})

	t.Run("tier3 + global permissive (agent empty) refused", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		_, refuse := employeeBotExecutor(acpEmployee(employee.Tier3Autonomous), nil, src, "permissive", dummyResolver(), nil, logger)
		if !refuse {
			t.Fatal("effective mode falls back to global permissive — must refuse")
		}
	})

	t.Run("tier3 + human mode passes", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		got, refuse := employeeBotExecutor(acpEmployee(employee.Tier3Autonomous), nil, src, "human", dummyResolver(), nil, logger)
		if refuse || got == nil {
			t.Fatalf("tier-3 human must wire: got=%v refuse=%v", got, refuse)
		}
	})

	t.Run("tier2 + permissive warns and wires", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		got, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, src, "permissive", dummyResolver(), nil, logger)
		if refuse || got == nil {
			t.Fatalf("tier-2 permissive must warn-and-wire: got=%v refuse=%v", got, refuse)
		}
		msg := buf.String()
		if !strings.Contains(msg, "level=WARN") || !strings.Contains(msg, "permissive") {
			t.Errorf("expected WARN naming permissive, got: %s", msg)
		}
	})

	t.Run("tier1 + permissive warns and wires", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		got, refuse := employeeBotExecutor(acpEmployee(employee.Tier1Reactive), nil, src, "permissive", dummyResolver(), nil, logger)
		if refuse || got == nil {
			t.Fatalf("tier-1 permissive must warn-and-wire: got=%v refuse=%v", got, refuse)
		}
		if !strings.Contains(buf.String(), "level=WARN") {
			t.Errorf("expected WARN, got: %s", buf.String())
		}
	})
}

func TestEmployeeBotExecutor_D4CostWarnings(t *testing.T) {
	t.Parallel()
	src := stubSpecSource{specs: map[string]*agent.AgentSpec{"bob": acpSpec("decision")}}

	t.Run("bot constraints daily budget warns", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		emp := acpEmployee(employee.Tier2Propose)
		emp.Constraints.DailyBudgetCents = 50
		got, refuse := employeeBotExecutor(emp, nil, src, "", dummyResolver(), nil, logger)
		if refuse || got == nil {
			t.Fatalf("budget warning must not refuse: got=%v refuse=%v", got, refuse)
		}
		msg := buf.String()
		if !strings.Contains(msg, "level=WARN") || !strings.Contains(msg, "daily_budget_cents") {
			t.Errorf("expected daily_budget_cents WARN, got: %s", msg)
		}
	})

	t.Run("constitution daily budget warns", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		emp := acpEmployee(employee.Tier2Propose)
		emp.Constitution.Constraints.DailyBudgetCents = 25
		if _, refuse := employeeBotExecutor(emp, nil, src, "", dummyResolver(), nil, logger); refuse {
			t.Fatal("must not refuse")
		} else if !strings.Contains(buf.String(), "daily_budget_cents") {
			t.Errorf("expected constitution budget WARN, got: %s", buf.String())
		}
	})

	t.Run("cost escalation trigger warns", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		emp := acpEmployee(employee.Tier2Propose)
		emp.Constitution.Constraints.EscalationTriggers = []employee.EscalationTrigger{
			{On: employee.EscalateOnCost, Match: "50", Reason: "budget"},
			{On: employee.EscalateOnTool, Match: "shell_execute", Reason: "signoff"},
		}
		if _, refuse := employeeBotExecutor(emp, nil, src, "", dummyResolver(), nil, logger); refuse {
			t.Fatal("must not refuse")
		}
		msg := buf.String()
		if !strings.Contains(msg, "cost escalation trigger") || !strings.Contains(msg, "level=WARN") {
			t.Errorf("expected cost-trigger WARN, got: %s", msg)
		}
	})

	t.Run("healthy acp employee logs nothing", func(t *testing.T) {
		var buf bytes.Buffer
		logger := bufLogger(t, &buf)
		got, refuse := employeeBotExecutor(acpEmployee(employee.Tier3Autonomous), nil, src, "decision", dummyResolver(), nil, logger)
		if refuse || got == nil {
			t.Fatalf("tier-3 decision acp employee must wire: got=%v refuse=%v", got, refuse)
		}
		if buf.Len() != 0 {
			t.Errorf("clean acp wiring should log nothing, got: %s", buf.String())
		}
	})
}

func dummyResolver() func(string) (acpTurnRunner, error) {
	return func(string) (acpTurnRunner, error) { return &stubACPLoop{reply: "ok"}, nil }
}

// TestEmployeeBotExecutor_ACPEmployeeGetsAdapter checks the swap itself:
// a healthy reference produces the acp adapter (not the default executor),
// and the adapter routes turns to the resolver's loop.
func TestEmployeeBotExecutor_ACPEmployeeGetsAdapter(t *testing.T) {
	t.Parallel()
	src := stubSpecSource{specs: map[string]*agent.AgentSpec{"bob": acpSpec("human")}}
	loop := &stubACPLoop{reply: "routed"}
	resolve := func(agentID string) (acpTurnRunner, error) {
		if agentID != "bob" {
			return nil, fmt.Errorf("resolver got %q, want bob", agentID)
		}
		return loop, nil
	}
	defaultEx := &sentinelExecutor{}
	got, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), defaultEx, src, "", resolve,
		nil, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if refuse {
		t.Fatal("healthy reference must not refuse")
	}
	if _, ok := got.(*acpEmployeeExecutorAdapter); !ok {
		t.Fatalf("executor = %T, want *acpEmployeeExecutorAdapter", got)
	}
	out, tokens, err := got.ExecuteBot(context.Background(), "sys", "turn")
	if err != nil || out != "routed" || tokens != 0 {
		t.Fatalf("ExecuteBot = (%q, %d, %v)", out, tokens, err)
	}
	if defaultEx.called != 0 {
		t.Error("default executor must not be invoked for an acp employee")
	}
}

// --- D6: observability attribution (ctx source stamp + audit finding) ---

// TestACPEmployeeExecutorAdapter_StampsTurnSourceCtx proves the adapter
// side of design (b): ExecuteBot stamps the caller ctx with
// source=employee + employee_id before RunOnce, so the executor's single
// acp.persona.turns emission site can tag the datapoint. The stub loop
// reads the stamp back through the agent-package helper (same ctx
// round-trip the real loop performs down to ACPExecutor.Run).
func TestACPEmployeeExecutorAdapter_StampsTurnSourceCtx(t *testing.T) {
	t.Parallel()
	loop := &stubACPLoop{reply: "done"}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	a := &acpEmployeeExecutorAdapter{
		employeeID: "alice", agentID: "bob", logger: logger,
		resolveLoop: func(string) (acpTurnRunner, error) { return loop, nil },
	}
	if _, _, err := a.ExecuteBot(context.Background(), "", "x"); err != nil {
		t.Fatalf("ExecuteBot: %v", err)
	}
	ctx, ok := loop.lastCtx()
	if !ok {
		t.Fatal("loop never called")
	}
	kind, empID, stamped := agent.ACPTurnSourceFromContext(ctx)
	if !stamped || kind != agent.ACPTurnSourceEmployee || empID != "alice" {
		t.Errorf("ctx source = (%q, %q, %v), want (employee, alice, true)", kind, empID, stamped)
	}
}

// TestACPEmployeeExecutorAdapter_AuditAttribution proves the D6 audit
// finding: one row per employee-driven acp turn (success AND failure
// outcomes), naming the serving registry agent, harness, and persona via
// the AuditFinding precedent fields.
func TestACPEmployeeExecutorAdapter_AuditAttribution(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	audit := &stubTurnAudit{}
	a := &acpEmployeeExecutorAdapter{
		employeeID: "alice", agentID: "bob",
		harnessAgent: "hermes", persona: "borg",
		audit: audit, logger: logger,
		resolveLoop: func(string) (acpTurnRunner, error) { return &stubACPLoop{reply: "ok"}, nil },
	}
	if _, _, err := a.ExecuteBot(context.Background(), "", "work"); err != nil {
		t.Fatalf("ExecuteBot: %v", err)
	}
	f := audit.only(t)
	if f.EmployeeID != "alice" {
		t.Errorf("EmployeeID = %q, want alice", f.EmployeeID)
	}
	if f.ViolatedRule != "acp_turn_attribution" {
		t.Errorf("ViolatedRule = %q, want acp_turn_attribution", f.ViolatedRule)
	}
	if f.Severity != employee.SeverityInfo || f.Checkpoint != employee.CheckpointPostTurn {
		t.Errorf("Severity/Checkpoint = %v/%v, want info/post_turn", f.Severity, f.Checkpoint)
	}
	if f.TurnID != employee.EmployeeChatSessionID("alice") {
		t.Errorf("TurnID = %q, want standing session %q", f.TurnID, employee.EmployeeChatSessionID("alice"))
	}
	for _, want := range []string{"bob", "hermes", "borg", "outcome=success"} {
		if !strings.Contains(f.Evidence, want) {
			t.Errorf("Evidence %q missing %q", f.Evidence, want)
		}
	}

	// failure path: a failed turn still gets exactly one attribution row
	// naming the outcome, and the error still propagates.
	audit2 := &stubTurnAudit{}
	a2 := &acpEmployeeExecutorAdapter{
		employeeID: "alice", agentID: "bob", harnessAgent: "hermes", persona: "borg",
		audit: audit2, logger: logger,
		resolveLoop: func(string) (acpTurnRunner, error) {
			return &stubACPLoop{err: errors.New("harness down")}, nil
		},
	}
	if _, _, err := a2.ExecuteBot(context.Background(), "", "work"); err == nil {
		t.Fatal("turn error must propagate")
	}
	ff := audit2.only(t)
	if !strings.Contains(ff.Evidence, "outcome=error") {
		t.Errorf("failed-turn Evidence %q missing outcome=error", ff.Evidence)
	}
}

// TestACPEmployeeExecutorAdapter_AuditWriteFailureNonFatal pins the
// posture: an audit write error NEVER fails a completed turn (the
// escalation-audit precedent in goal_loop.go).
func TestACPEmployeeExecutorAdapter_AuditWriteFailureNonFatal(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := bufLogger(t, &buf)
	a := &acpEmployeeExecutorAdapter{
		employeeID: "alice", agentID: "bob", harnessAgent: "hermes", persona: "borg",
		audit:  &stubTurnAudit{err: errors.New("db locked")},
		logger: logger,
		resolveLoop: func(string) (acpTurnRunner, error) {
			return &stubACPLoop{reply: "fine"}, nil
		},
	}
	out, tokens, err := a.ExecuteBot(context.Background(), "", "work")
	if err != nil || out != "fine" || tokens != 0 {
		t.Fatalf("audit write failure must not fail the turn: got (%q, %d, %v)", out, tokens, err)
	}
	if !strings.Contains(buf.String(), "audit attribution write failed") {
		t.Errorf("expected WARN for the swallowed audit write, got: %s", buf.String())
	}
}

// TestEmployeeBotExecutor_WiresAuditRecorder proves the wiring seam: the
// audit recorder passed to employeeBotExecutor lands on the adapter and
// fires per turn; nil keeps attribution dark without touching routing.
func TestEmployeeBotExecutor_WiresAuditRecorder(t *testing.T) {
	t.Parallel()
	src := stubSpecSource{specs: map[string]*agent.AgentSpec{"bob": acpSpec("human")}}
	audit := &stubTurnAudit{}
	defaultLogger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	got, refuse := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, src, "",
		dummyResolver(), audit, defaultLogger)
	if refuse || got == nil {
		t.Fatalf("healthy wiring: got=%v refuse=%v", got, refuse)
	}
	if _, _, err := got.ExecuteBot(context.Background(), "sys", "turn"); err != nil {
		t.Fatalf("ExecuteBot: %v", err)
	}
	f := audit.only(t)
	// harness/persona come from the referenced spec's acp block.
	if !strings.Contains(f.Evidence, `executor_agent "bob"`) ||
		!strings.Contains(f.Evidence, `harness "hermes"`) ||
		!strings.Contains(f.Evidence, `persona "borg"`) {
		t.Errorf("finding evidence %q must name agent + harness + persona", f.Evidence)
	}

	// nil audit recorder: attribution dark, turn path byte-identical.
	got2, refuse2 := employeeBotExecutor(acpEmployee(employee.Tier2Propose), nil, src, "",
		dummyResolver(), nil, defaultLogger)
	if refuse2 || got2 == nil {
		t.Fatalf("nil audit must still wire: refuse=%v", refuse2)
	}
	if out, _, err := got2.ExecuteBot(context.Background(), "sys", "turn"); err != nil || out != "ok" {
		t.Fatalf("ExecuteBot with dark attribution = (%q, %v), want (ok, nil)", out, err)
	}
}
