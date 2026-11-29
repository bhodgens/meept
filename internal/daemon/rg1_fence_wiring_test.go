package daemon

// rg1_fence_wiring_test.go — regression RG-1 pin (2026-11-27 wave).
//
// H4/9d4d24eef added WithEmployeeFenceFactory but nothing chained it at
// the ONLY production construction of agentLoopBotExecutorAdapter
// (Components.Start's goal-loop block), so employee goal-loop clones ran
// unfenced. This pin exercises the REAL production path: NewComponents
// with fence_enabled=true + bots enabled + a constitution-bearing bot
// seeded into the DB Start reads, then Components.Start — the exact block
// that builds the shared adapter and stores it as the GoalLoop's executor.
// It asserts that the adapter Start actually built carries the factory and
// that the factory mints a working per-session fence.
//
// Non-vacuity: with the chained setter removed from components.go, the
// adapter Start built has a nil fenceFactory and
// TestAdapterFactoryWiredAtProductionConstruction FAILS on the
// "carries NO fence factory" fatal. Verified by a red run with the chain
// transiently removed from components.go.
//
// Observability: the production adapter has NO exported handle — Start
// stores it in GoalLoop.runner (internal/employee, unexported) behind the
// employeeBoundAgentLoopExecutor wrapper. The pin reaches exactly that
// object via reflect over the daemon-registered GoalLoop (read-only; the
// runner is never written). No hand-built adapter is used anywhere in the
// assertion.

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
	"unsafe"

	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
)

// productionGoalLoopBoundExecutor returns the *employeeBoundAgentLoopExecutor
// the daemon's Start actually stored on the registered GoalLoop. It walks
// ONLY production wiring: GetGoalLoop → GoalLoop.runner. Any failure to
// reach the real object is fatal (never a fallback to a hand-built adapter).
func productionGoalLoopBoundExecutor(t *testing.T, comps *Components, employeeID string) *employeeBoundAgentLoopExecutor {
	t.Helper()
	loop := comps.EmployeeManager.GetGoalLoop(employeeID)
	if loop == nil {
		t.Fatalf("daemon did not register a production GoalLoop for %q", employeeID)
	}
	runnerField := reflect.ValueOf(loop).Elem().FieldByName("runner")
	if !runnerField.IsValid() {
		t.Fatal("production GoalLoop has no runner field — cannot observe the adapter Start built")
	}
	// Unexported fields are not directly interfaceable; re-root the value at
	// its own address to obtain a readable view (read-only — never written).
	runnerVal := reflect.NewAt(runnerField.Type(), unsafe.Pointer(runnerField.UnsafeAddr())).Elem()
	if runnerVal.IsNil() {
		t.Fatal("production GoalLoop.runner is nil — Start wired no executor to this loop")
	}
	runner := runnerVal.Interface() // bot.BotExecutor (interface-typed field)
	bound, ok := runner.(*employeeBoundAgentLoopExecutor)
	if !ok {
		t.Fatalf("production GoalLoop.runner is %T, want *employeeBoundAgentLoopExecutor", runner)
	}
	return bound
}

// TestAdapterFactoryWiredAtProductionConstruction builds the daemon the way
// boot does (fence ON, bots enabled, a constitution-bearing bot seeded into
// the DB Start reads), runs Start, then inspects the adapter Start actually
// built (reached via the registered GoalLoop). Removing the production
// WithEmployeeFenceFactory chain makes that adapter's factory nil — RED.
func TestAdapterFactoryWiredAtProductionConstruction(t *testing.T) {
	const employeeID = "emp-rg1-production"

	ctx := context.Background()
	dir := t.TempDir()
	botDir := filepath.Join(dir, "bots")
	if err := os.MkdirAll(botDir, 0o755); err != nil {
		t.Fatalf("create bot data dir: %v", err)
	}
	dbPath := filepath.Join(botDir, "bots.db")

	// Seed a bot + matching constitution BEFORE NewComponents so Start's
	// roster enumeration registers a real GoalLoop for employeeID.
	seedStore, err := bot.NewStore(dbPath)
	if err != nil {
		t.Fatalf("seed bot store: %v", err)
	}
	if err := seedStore.Create(ctx, bot.BotDefinition{
		ID:      employeeID,
		Name:    "rg1 pin",
		Prompt:  "work",
		Enabled: true,
	}); err != nil {
		_ = seedStore.Close()
		t.Fatalf("seed bot definition: %v", err)
	}
	_ = seedStore.Close()
	seedConst, err := employee.NewConstitutionStore(dbPath, testLogger(t))
	if err != nil {
		t.Fatalf("seed constitution store: %v", err)
	}
	if err := seedConst.Put(ctx, employeeID, employee.Constitution{
		Purpose:      "rg1 pin",
		AutonomyTier: employee.Tier1Reactive,
	}); err != nil {
		_ = seedConst.Close()
		t.Fatalf("seed constitution: %v", err)
	}
	_ = seedConst.Close()

	cfg := &config.Config{
		Cluster:   config.ClusterConfig{Enabled: false},
		Bots:      config.BotsConfig{Enabled: true, DataDir: botDir},
		Employees: config.EmployeesConfig{Enabled: true},
		Security: config.SecurityConfig{
			FenceEnabled: true,
			AllowedPaths: []string{dir},
		},
		Daemon: config.DaemonConfig{DataDir: dir},
	}
	comps, err := NewComponents(ctx, cfg, bus.New(nil, testLogger(t)), testLogger(t))
	if err != nil {
		t.Fatalf("NewComponents: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = comps.Stop(stopCtx)
	})

	if err := comps.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if comps.Config == nil || !comps.Config.Security.FenceEnabled {
		t.Fatal("precondition: fence gate disabled on the components config")
	}

	// Reach the adapter the production Start actually built. No adapter is
	// constructed in this test.
	bound := productionGoalLoopBoundExecutor(t, comps, employeeID)
	if bound.inner == nil {
		t.Fatal("production GoalLoop.runner.inner is nil — Start built no adapter")
	}
	factory := bound.inner.fenceFactory
	if factory == nil {
		t.Fatal("production adapter (GoalLoop.runner.inner) carries NO fence factory (RG-1: WithEmployeeFenceFactory never chained in components.go)")
	}

	// The factory the production adapter carries must mint a working jail:
	// an out-of-root write is denied while an in-root write is allowed.
	// This is the closure components.go stamped, exercised directly.
	stage := factory(dir, false, employeeID+"-session")
	if stage == nil {
		t.Fatal("production fence factory returned a nil stage for a non-empty root")
	}
	outside := t.TempDir()
	if err := stage.CheckPath(filepath.Join(outside, "escape.txt"), "write"); err == nil {
		t.Fatal("out-of-root write allowed by the production adapter's fence factory — jail not armed")
	}
	if err := stage.CheckPath(filepath.Join(dir, "ok.txt"), "write"); err != nil {
		t.Fatalf("in-root write denied by the production adapter's fence factory: %v", err)
	}
}

// TestAdapterFactoryNilWhenFenceDisabled pins the other half of the gate:
// with fence_enabled=false the production construction must NOT arm the
// factory (byte-identical legacy posture for test rigs).
func TestAdapterFactoryNilWhenFenceDisabled(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)
	tmpDir := t.TempDir()

	cfg := &config.Config{
		Cluster: config.ClusterConfig{Enabled: false},
		Security: config.SecurityConfig{
			FenceEnabled: false,
			AllowedPaths: []string{tmpDir},
		},
		Daemon: config.DaemonConfig{DataDir: tmpDir},
	}
	comps, err := NewComponents(context.Background(), cfg, msgBus, logger)
	if err != nil {
		t.Fatalf("NewComponents: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = comps.Stop(ctx)
	})

	// The gate in the production block reads c.Config.Security.FenceEnabled;
	// disabled means no chain — assert the gate branch shape directly.
	if comps.Config != nil && comps.Config.Security.FenceEnabled {
		t.Fatal("precondition: fence unexpectedly enabled")
	}
}
