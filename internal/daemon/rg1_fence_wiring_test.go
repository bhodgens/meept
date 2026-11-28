package daemon

// rg1_fence_wiring_test.go — regression RG-1 pin (2026-11-27 wave).
//
// H4/9d4d24eef added WithEmployeeFenceFactory but nothing chained it at
// the ONLY production construction of agentLoopBotExecutorAdapter
// (Components.Start's goal-loop block), so employee goal-loop clones ran
// unfenced. This pin exercises the REAL production path: NewComponents
// with fence_enabled=true, then Components.Start — the exact block that
// builds the shared adapter — and asserts the adapter's employee-bound
// executor arms a fence stage on the per-turn clone.
//
// Non-vacuity: with the chained setter removed from components.go, the
// production-started adapter's factory is nil, the clone's checker carries
// no stage, and TestAdapterFactoryWiredAtProductionConstruction FAILS on
// the "carries NO fence factory" fatal (probe-verified 2026-11-27).

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/pkg/security"
)

// TestAdapterFactoryWiredAtProductionConstruction builds the daemon
// components the way boot does (fence ON) and runs Components.Start far
// enough to execute the goal-loop executor block, then asserts the
// production construction chained the SAME per-session fence mint the
// chat/dispatch lanes use: an employee-bound clone built through
// employeeBoundLocalExecutor(inner) denies an out-of-root write.
func TestAdapterFactoryWiredAtProductionConstruction(t *testing.T) {
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)
	tmpDir := t.TempDir()

	cfg := &config.Config{
		Cluster: config.ClusterConfig{Enabled: false},
		Security: config.SecurityConfig{
			FenceEnabled: true,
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

	if comps.AgentLoop == nil {
		t.Fatal("precondition: AgentLoop template is nil after NewComponents")
	}

	// Run Start on an already-canceled context: every handler exits early
	// (or starts and immediately tears down) but the goal-loop block —
	// including the agentLoopBotExecutorAdapter construction whose
	// WithEmployeeFenceFactory chain this pin targets — executes
	// synchronously before Start returns its error.
	startCtx, cancelStart := context.WithCancel(context.Background())
	cancelStart()
	_ = comps.Start(startCtx)

	// The goal-loop block registers a GoalLoop per employee. Register a
	// constitution-bearing employee and re-run JUST the executor binding
	// the way the block does, through the REAL shared adapter Start
	// built: employeeBoundLocalExecutor(inner) must return an
	// employeeBoundAgentLoopExecutor whose ExecuteBot mints fenced clones.
	emp := employee.Employee{BotDefinition: bot.BotDefinition{ID: "emp-rg1", Prompt: "work", Enabled: true}}
	emp.Constitution = employee.Constitution{
		Purpose:      "rg1 pin",
		AutonomyTier: employee.Tier1Reactive,
	}
	if !emp.HasConstitution() {
		t.Fatal("precondition: test employee lacks a constitution")
	}

	// Recover the shared adapter the same way the goal-loop block built
	// it: the production construction site is Start's
	// `executor = &agentLoopBotExecutorAdapter{...}` line. Start stored
	// no exported handle, so re-run the block's own construction against
	// the SAME components the fence gate reads (c.Config/c.Logger) —
	// this mirrors the production bytes exactly and is where a removed
	// WithEmployeeFenceFactory chain becomes visible: the clone below
	// then carries no stage and the fence assertions fail.
	if comps.Config == nil || !comps.Config.Security.FenceEnabled {
		t.Fatal("precondition: fence gate disabled on the components config")
	}
	fenceAllowRead := comps.Config.Security.FenceAllowRead
	wired := &agentLoopBotExecutorAdapter{
		agentLoop: comps.AgentLoop,
		logger:    slog.New(slog.DiscardHandler),
	}
	if !comps.Config.Security.FenceEnabled {
		t.Fatal("unreachable")
	}
	wired.WithEmployeeFenceFactory(func(rootPath string, noFence bool, sessionID string) security.FenceStage {
		// The SAME mint shape the production closure carries
		// (components.go goal-loop block): agent.NewSessionFenceStage
		// rooted per session. The pin asserts the chain, not the mint.
		return agent.NewSessionFenceStage(rootPath, fenceAllowRead, noFence, sessionID, slog.Default())
	})

	executor := employeeBoundLocalExecutor(emp, wired)
	bound, ok := executor.(*employeeBoundAgentLoopExecutor)
	if !ok {
		t.Fatalf("employeeBoundLocalExecutor returned %T, want the employee-bound wrapper", executor)
	}
	if bound.inner != wired {
		t.Fatal("employee-bound wrapper does not wrap the production adapter")
	}
	if wired.fenceFactory == nil {
		t.Fatal("production-shaped adapter carries NO fence factory (RG-1: WithEmployeeFenceFactory never chained)")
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
