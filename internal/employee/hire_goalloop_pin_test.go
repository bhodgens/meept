package employee

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/bot"
)

// Issue #182 pins: Hire fires the daemon-injected GoalLoopRegistrar seam
// on the hire-commit point, so a runtime-created employee's Trigger no
// longer fails closed with "no goal loop registered". Unwired seam =
// byte-identical pre-fix behavior (the e2e harness and unit tests run
// unwired).

// newHireSeamManager builds a shared-DB Manager (bot+constitution+goal
// stores in one SQLite file, mirroring the daemon's shared-DB mode) so
// Hire commits fully.
func hireSeamManager(t *testing.T) *Manager {
	t.Helper()
	dir := t.TempDir()
	dbPath := dir + "/shared.db"

	botStore, err := bot.NewStore(dbPath)
	if err != nil {
		t.Fatalf("bot store: %v", err)
	}
	t.Cleanup(func() { botStore.Close() })
	constStore, err := NewConstitutionStore(dbPath, nil)
	if err != nil {
		t.Fatalf("constitution store: %v", err)
	}
	t.Cleanup(func() { constStore.Close() })
	goalStore, err := NewGoalStore(dbPath, nil)
	if err != nil {
		t.Fatalf("goal store: %v", err)
	}
	t.Cleanup(func() { goalStore.Close() })

	return NewManagerWithStores(bot.NewManager(botStore, nil), botStore, constStore, goalStore, nil, nil)
}

func TestHire_RegistersGoalLoopViaSeam(t *testing.T) {
	t.Parallel()

	m := hireSeamManager(t)
	ctx := context.Background()

	var gotID string
	var gotEmp *Employee
	m.SetGoalLoopRegistrar(func(_ context.Context, employeeID string) error {
		gotID = employeeID
		// Same shape the daemon's seam uses: look the employee up
		// (it exists in the store at this point) and register a
		// loop built from its constitution.
		emp, err := m.GetEmployee(ctx, employeeID)
		if err != nil {
			return err
		}
		c := emp.Constitution
		m.RegisterGoalLoop(employeeID, NewGoalLoop(employeeID, &c, nil, nil))
		gotEmp = emp
		return nil
	})

	c := validConstitution()
	c.EscalatesTo = []string{"user"}
	const empID = "emp-seam-hire"
	emp, err := m.Hire(ctx, HireRequest{
		ID:           empID,
		Name:         "seam hire",
		Prompt:       "test prompt",
		Enabled:      true,
		Triggers:     []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		Constitution: constitutionToMap(t, c),
	})
	if err != nil {
		t.Fatalf("Hire: %v", err)
	}
	if emp == nil {
		t.Fatal("Hire returned nil employee")
	}
	if gotID != empID {
		t.Fatalf("registrar employee_id = %q, want %q", gotID, empID)
	}
	if gotEmp == nil || !gotEmp.HasConstitution() {
		t.Fatal("registrar saw no committed constitution-backed employee")
	}
	if loop := m.GetGoalLoop(empID); loop == nil {
		t.Fatal("GoalLoop not registered after Hire with wired seam")
	}

	// Trigger must NOT fail closed on "no goal loop registered". The
	// loop here has no reflector wired, so Decide fails downstream —
	// what matters is that the round reached the loop.
	_, err = m.Trigger(ctx, empID, map[string]any{"source": "manual"})
	if err != nil && strings.Contains(err.Error(), "no goal loop registered") {
		t.Fatalf("Trigger still fails closed despite wired seam: %v", err)
	}
}

func TestHire_SeamFailureDoesNotFailHire(t *testing.T) {
	t.Parallel()

	m := hireSeamManager(t)
	ctx := context.Background()

	boom := errors.New("registrar exploded")
	m.SetGoalLoopRegistrar(func(_ context.Context, _ string) error {
		return boom
	})

	c := validConstitution()
	c.EscalatesTo = []string{"user"}
	emp, err := m.Hire(ctx, HireRequest{
		ID:           "emp-seam-fail",
		Name:         "seam fail",
		Prompt:       "test prompt",
		Enabled:      true,
		Triggers:     []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		Constitution: constitutionToMap(t, c),
	})
	if err != nil {
		t.Fatalf("Hire must not fail on a registration error, got: %v", err)
	}
	if emp == nil {
		t.Fatal("Hire returned nil employee")
	}
	if loop := m.GetGoalLoop("emp-seam-fail"); loop != nil {
		t.Fatal("no loop should be registered when the seam failed")
	}
}

func TestHire_UnwiredSeamKeepsFailClosedBehavior(t *testing.T) {
	t.Parallel()

	m := hireSeamManager(t)
	ctx := context.Background()

	c := validConstitution()
	c.EscalatesTo = []string{"user"}
	const empID = "emp-seam-nil"
	if _, err := m.Hire(ctx, HireRequest{
		ID:           empID,
		Name:         "seam nil",
		Prompt:       "test prompt",
		Enabled:      true,
		Triggers:     []bot.BotTrigger{{Type: bot.TriggerTypeWebhook, Enabled: true}},
		Constitution: constitutionToMap(t, c),
	}); err != nil {
		t.Fatalf("Hire: %v", err)
	}
	if loop := m.GetGoalLoop(empID); loop != nil {
		t.Fatal("unwired seam must not register a loop (today's behavior)")
	}
	_, err := m.Trigger(ctx, empID, map[string]any{"source": "manual"})
	if err == nil || !strings.Contains(err.Error(), "no goal loop registered") {
		t.Fatalf("unwired seam Trigger = %v, want fail-closed 'no goal loop registered'", err)
	}
}

func TestSetGoalLoopRegistrar_NilGuard(t *testing.T) {
	t.Parallel()
	m := NewManager(nil)
	// Nil-safe: wiring nil keeps (or clears to) today's behavior and
	// must never panic, per the Set* house rule.
	m.SetGoalLoopRegistrar(nil)
	m.SetGoalLoopRegistrar(func(context.Context, string) error { return nil })
}
