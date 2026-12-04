package agent

// R1-1 regression pin (bughunt 2026-12-04 wave): the global retry_budget
// tier must read the ARMED supervisor config, not the package-level zero
// (supervisorCfgDefault). Revert the armed-config read in
// supervisorRetryBudgetLimit and this pin fails: a configured global
// budget of 5 resolves to the hardcoded default 1.

import (
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/security"
	"log/slog"
)

func supBudgetLoop(t *testing.T) *AgentLoop {
	t.Helper()
	secChecker := security.NewPermissionChecker(security.Config{})
	return NewAgentLoop("sess-sup-budget-"+t.Name(), t.TempDir(),
		WithLLMChatter(&llm.Client{}),
		WithToolRegistry(NewPlaceholderToolRegistry()),
		WithSecurityChecker(secChecker),
		WithMessageBus(bus.New(nil, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)))),
		WithLoopLogger(slog.New(slog.NewTextHandler(&strings.Builder{}, nil))),
	)
}

func TestSupervisorGlobalRetryBudgetReadsArmedConfig(t *testing.T) {
	l := supBudgetLoop(t)

	cfg := config.RefusalSupervisorConfig{Enabled: true}
	cfg.RetryBudget = 5
	l.SetRefusalSupervisorConfig(cfg)

	if got := l.supervisorRetryBudgetLimit(); got != 5 {
		t.Fatalf("global retry_budget: want 5 (armed config), got %d - the global tier is reading the zero value again (R1-1)", got)
	}

	// Per-agent override still wins.
	l.mu.Lock()
	l.spec = &AgentSpec{SupervisorRetryBudget: 2}
	l.mu.Unlock()
	if got := l.supervisorRetryBudgetLimit(); got != 2 {
		t.Fatalf("per-agent override: want 2, got %d", got)
	}

	// Zero spec budget falls back to the armed global (5), not 1.
	l.mu.Lock()
	l.spec = &AgentSpec{}
	l.mu.Unlock()
	if got := l.supervisorRetryBudgetLimit(); got != 5 {
		t.Fatalf("inherit-global tier: want 5 (armed config), got %d (R1-1)", got)
	}
}
