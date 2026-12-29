package daemon

import (
	"context"
	"fmt"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/pkg/models"
)

// goalLoopWiring bundles the daemon-level singletons shared by every
// employee GoalLoop (issue #182). Constructed once in Components.Start;
// the boot registration pass and the runtime hire-time registrar seam
// BOTH build loops through registerGoalLoopFor, so a freshly-hired
// employee's loop is identical to a boot-registered one — same executor
// chain, planner/reflector, gates, parkers, bus wiring.
type goalLoopWiring struct {
	executor      bot.BotExecutor
	goalStore     *employee.GoalStore
	planner       employee.PlanCreator
	reflector     employee.Reflector
	speakRouter   *agent.SpeakRouter
	postTurn      *employee.PostTurnAuditor
	episodeParker *employee.EpisodeParker
	turnParker    *agent.TurnParker
}

// registerGoalLoopFor builds and registers the GoalLoop for one employee
// from the shared wiring. This is the per-employee construction the boot
// pass used inline before issue #182, extracted verbatim (shared locals
// rewritten to w.*), so the hire path registers exactly the loop a
// restart would have built. Returns true when a loop was registered;
// false when the employee has no constitution or the ACP executor
// validation refused it (the refusal is logged inside
// employeeBotExecutor, matching the boot pass's silent-skip posture).
func (c *Components) registerGoalLoopFor(w *goalLoopWiring, ctx context.Context, emp employee.Employee) bool {
	if !emp.HasConstitution() {
		return false
	}
	// Never stomp a live boot-registered loop: re-registration would
	// swap the struct under an in-flight round (park state, consecutive-
	// failure counters live on the loop). The atomicity of the skip is
	// owned by the REGISTER tail below (L5, bughunt 2026-12-04): the
	// pre-check here is an advisory fast-path only — the check-then-
	// register pair was TOCTOU racy (a hire seam racing the boot pass
	// for the same id double-built and RegisterGoalLoop overwrote the
	// live struct). The loop is built unconditionally and installed via
	// RegisterGoalLoopIfAbsent; a losing racer discards its loop.
	if c.EmployeeManager.GetGoalLoop(emp.ID) != nil {
		return false
	}
	// acp-employees phase 3 (D1-D4): an employee with
	// executor_agent routes its EXECUTE turns through the
	// referenced acp-backed agent's loop; the helper also
	// enforces the tier-3×permissive guard and the cost
	// warnings. Empty executor_agent keeps today's executor
	// byte-identical. refuse=true disables this employee's
	// loop (logged ERROR inside); the daemon keeps booting,
	// matching the HasConstitution skip above. Typed-nil
	// guard: a nil *AgentRegistry must not be boxed into the
	// acpSpecSource interface (daemon AGENTS.md rule).
	var specSrc acpSpecSource
	if c.AgentRegistry != nil {
		specSrc = c.AgentRegistry
	}
	globalMode := ""
	if c.Config != nil {
		globalMode = c.Config.ACP.PermissionMode
	}
	// D6: employee-audit store for turn attribution
	// findings. Typed-nil guard: a nil
	// *employee.AuditStore must not be boxed into the
	// acpTurnAuditRecorder interface (daemon AGENTS.md
	// rule); nil = attribution dark.
	var turnAudit acpTurnAuditRecorder
	if c.EmployeeAuditStore != nil {
		turnAudit = c.EmployeeAuditStore
	}
	var modeResolver permissionModeResolver
	if c.ACPManager != nil {
		modeResolver = c.ACPManager.EffectivePermissionMode
	}
	empExecutor, refuse := employeeBotExecutor(emp, w.executor, specSrc, globalMode, acpEmployeeLoopResolver(c.AgentRegistry), turnAudit, c.Logger, modeResolver)
	// C-D3: acp-backed executors write provider_reported llm_calls rows
	// from metrics.db; wire the daemon store onto the adapter (no-op for
	// the local lane, nil-safe).
	empExecutor = wireACPEmployeeMetricsStore(empExecutor, c.MetricsStore)
	if refuse {
		// employeeBotExecutor already logged the refusal at
		// ERROR; the employee keeps the pre-fix posture (no
		// loop until a restart resolves the executor spec).
		return false
	}
	loop := employee.NewGoalLoop(
		emp.ID, &emp.Constitution, w.goalStore,
		c.Logger.With("component", "goal-loop", "employee_id", emp.ID),
	)
	if c.msgBus != nil {
		loop.SetBus(c.msgBus)
	}
	// Resume paths pass PlanRef{ID} with an empty Prompt. Fill the
	// execution user message from the stored plan's title and
	// description so the employee is not blind. Nil plan manager
	// leaves the lookup unset (generic mandate, byte-identical).
	// Concrete *plan.PlanManager — the != nil check is the typed-nil
	// guard; do not box a nil manager into the lookup func.
	if briefLookup := planBriefLookup(c.PlanManager); briefLookup != nil {
		loop.SetPlanBriefLookup(briefLookup)
	}
	if c.Config != nil {
		loop.SetGateEnabled(c.Config.Employees.Defaults.Gate.Enabled)
		if c.Config.Employees.Defaults.Gate.Command != "" {
			loop.SetDefaultGate(&employee.GateConfig{
				Command:           c.Config.Employees.Defaults.Gate.Command,
				TimeoutSeconds:    c.Config.Employees.Defaults.Gate.TimeoutSeconds,
				SkipWhenUnchanged: c.Config.Employees.Defaults.Gate.SkipWhenUnchanged,
			})
		}
		workdir := c.Config.Daemon.DataDir
		if c.ProjectManager != nil {
			if proj, err := c.ProjectManager.GetActive(ctx); err == nil && proj != nil && proj.LocalPath != "" {
				workdir = proj.LocalPath
			}
		}
		if workdir != "" {
			loop = loop.WithGateWorkdir(workdir)
		}
	}
	if empExecutor != nil {
		loop = loop.WithExecutor(empExecutor)
	}
	// Leaf 02 (tier-3 plan): tier-3 autonomous employees get the
	// ShouldEscalate gate so constitution-matching candidates are
	// routed to plan signoff instead of immediate execution.
	// Tier-1/2 loops ignore the gate (decideTier1/2 never call it).
	if gate := escalationGateForTier(&emp.Constitution, emp.ID, c.Logger); gate != nil {
		loop = loop.WithEscalationGate(gate)
	}
	// Leaf 03 (tier-3 plan): tier-3 loops write escalation audit
	// findings so `meept agents audit` surfaces them. Nil-safe:
	// WithAuditStore ignores nil.
	if c.EmployeeAuditStore != nil {
		loop = loop.WithAuditStore(c.EmployeeAuditStore)
	}
	if w.planner != nil {
		loop = loop.WithPlanner(w.planner)
	}
	if w.reflector != nil {
		loop = loop.WithReflector(w.reflector)
	}
	// Harness-eval leaf 11: goal rounds are session-
	// detached, so their final text delivers as a
	// SpeakNotify on employee.notify (never a chat
	// bubble). One shared router; nil-safe when no bus.
	if w.speakRouter != nil {
		loop = loop.WithSpeakRouter(w.speakRouter)
	}
	if w.postTurn != nil {
		loop = loop.WithAuditor(w.postTurn)
	}
	// C20 (bughunt): thread the shared PII mask lane over
	// the reflector-bound Assess/Reflect sends — they
	// carry the constitution + raw execution results to
	// the model. Nil hook (feature off) is a no-op
	// (setter nil-guard).
	if c.PiiRestoreHook != nil {
		loop.SetPiiPromptMaskHook(c.PiiRestoreHook)
	}
	if w.goalStore != nil {
		loop = loop.WithGoalLookup(&storeBackedGoalLookup{store: w.goalStore})
	}
	loop = loop.WithMaxConsecutiveFailures(employee.DefaultMaxConsecutiveFailures)
	// PauseFunc delegates to EmployeeManager.PauseWithReason
	// so auto-pause also publishes the employee.paused bus
	// event (spec line 383).
	loop = loop.WithPauseFunc(func(employeeID, reason string) error {
		return c.EmployeeManager.PauseWithReason(
			context.Background(), employeeID, reason, "auto_pause")
	})
	// StatusFunc backed by botManager.GetBotStatus so
	// Reflect can detect mid-flight operator pauses
	// (spec line 615).
	if c.BotManager != nil {
		bm := c.BotManager
		loop.SetStatusFunc(func() string {
			st, err := bm.GetBotStatus(context.Background(), emp.ID)
			if err != nil || st == nil {
				return ""
			}
			return string(st.Status)
		})
	}
	// Wire EmitMetricFunc to publish metrics via the message
	// bus (spec line 675: employee.goal.health gauge). The
	// bus reference is extracted from the empBusPub adapter.
	if pub, ok := c.empBusPub.(employeeBusPublisher); ok && pub.bus != nil {
		mb := pub.bus
		loop.SetEmitMetricFunc(func(name string, value float64, tags map[string]string) {
			payload := map[string]any{
				"name": name, "value": value, "tags": tags,
			}
			msg, err := models.NewBusMessage(
				models.MessageType("employee.metric"),
				"employee-goal-loop",
				payload,
			)
			if err != nil {
				c.Logger.Warn("employee.metric bus event: marshal failed",
					"name", name, "error", err)
				return
			}
			msg.Topic = "employee.metric"
			mb.Publish("employee.metric", msg)
		})
	}
	// Tree 03 leaf 03 (D9): provider-wait parking for
	// goal episodes. Every loop shares the ONE parker
	// constructed at boot (no second TurnParker).
	loop = loop.WithEpisodeParker(w.episodeParker)

	// L5 (bughunt 2026-12-04): install via the register-if-absent
	// primitive — the decision is atomic under goalLoopsMu, so a boot
	// pass racing the hire seam can never swap a live loop struct.
	registered := c.EmployeeManager.RegisterGoalLoopIfAbsent(emp.ID, loop)
	if registered {
		// Arm the shared episode parker for a loop registered AFTER boot
		// (TurnParker.Start is idempotent, so the boot pass's Start call
		// makes this a no-op when registration already happened).
		if w.turnParker != nil {
			w.turnParker.Start(context.Background())
		}
	}
	// A losing racer (false) discards its freshly built loop — the boot
	// pass's loop stays live and untouched under the in-flight round.
	return registered
}

// wireGoalLoopHireRegistration installs the hire-time GoalLoop
// registration seam (issue #182). Manager.Hire fires it on the
// hire-commit point so agents.create employees run real driver rounds
// without the daemon-restart dance every goals e2e suite needed before
// this fix. The seam never fails a hire: registration errors surface as
// WARNs inside the Manager (degrade to the restart-needed posture).
//
// Idempotent posture: nil EmployeeManager or nil wiring is a no-op —
// the setter itself is nil-safe and Hire without a registrar behaves
// exactly as before the fix.
func (c *Components) wireGoalLoopHireRegistration(w *goalLoopWiring) {
	if c == nil || c.EmployeeManager == nil || w == nil {
		if c != nil && c.Logger != nil {
			c.Logger.Debug("goal loop hire seam not wired: manager or loop wiring absent")
		}
		return
	}
	c.EmployeeManager.SetGoalLoopRegistrar(func(ctx context.Context, employeeID string) error {
		if ctx == nil {
			ctx = context.Background()
		}
		emp, err := c.EmployeeManager.GetEmployee(ctx, employeeID)
		if err != nil {
			return fmt.Errorf("hire registration: get employee: %w", err)
		}
		if !emp.HasConstitution() {
			// Plain bot — boot skips these rows too; Trigger's
			// no-constitution error is the correct outcome.
			return nil
		}
		if !c.registerGoalLoopFor(w, ctx, *emp) {
			// Already registered (boot pass raced) or refused
			// (logged inside employeeBotExecutor). Not an error
			// for the hire.
			return nil
		}
		return nil
	})
	c.Logger.Info("goal loop hire-time registration seam wired",
		"executor", w.executor != nil,
		"planner", w.planner != nil,
		"reflector", w.reflector != nil,
	)
}
