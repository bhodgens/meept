//go:build e2e

// Shared helpers for the goal-cost-rollup integration suite: sandbox DB
// seeding (copied in the shape of e2e/suites/mission-goals/helpers_test.go,
// the suite whose gate fixtures the impl leaves made GREEN), and the
// stop/re-boot primitive from e2e/suites/state-restart/helpers_test.go
// (the harness has no exported Restart API, so the suite spawns the built
// daemon binary itself against the SAME sandbox home).
package goal_cost_rollup

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"

	_ "modernc.org/sqlite" // pure-Go sqlite driver (module dep of the daemon)
)

// ---------------------------------------------------------------------------
// Seeding (same idioms as mission-goals, which pass against the live daemon)
// ---------------------------------------------------------------------------

// rpcCreateEmployee registers a fixture employee through agents.create so
// the goal store's employee_id FK resolves to a real bot_definitions row.
func rpcCreateEmployee(t *testing.T, s *harness.Stack, employee string) {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.create", map[string]any{
		"id":      employee,
		"name":    employee,
		"prompt":  "You are " + employee + ", an e2e mission-control rollup probe.",
		"enabled": true,
		"triggers": []map[string]any{
			{"type": "cron", "schedule": "0 4 * * *", "enabled": false},
		},
		"constitution": map[string]any{
			"purpose":       employee,
			"role":          employee,
			"charter":       "Answer calls briefly.",
			"autonomy_tier": "tier_1_reactive",
			"escalates_to":  []string{"user"},
			"constraints": map[string]any{
				"tools_allowed": []string{},
				"risk_ceiling":  "medium",
			},
			"amendment_policy": map[string]any{
				"self_propose_allowed": false,
				"requires_approval":    true,
				"frozen_fields":        []string{},
			},
			"version":     1,
			"authored_by": "user",
		},
	})
	if got, _ := created["id"].(string); got != employee {
		t.Fatalf("agents.create id = %v, want %s", created["id"], employee)
	}
}

// createGoal seeds one active goal via agents.goals.create and returns its id.
func createGoal(t *testing.T, s *harness.Stack, employeeID, title, mandate string, maxRounds int) string {
	t.Helper()
	client := harness.DialRPC(t, s.SocketPath)
	created := client.CallResult("agents.goals.create", map[string]any{
		"employee_id": employeeID,
		"title":       title,
		"mandate":     mandate,
		"source":      "user",
		"max_rounds":  maxRounds,
	})
	goal, _ := created["goal"].(map[string]any)
	if goal == nil {
		t.Fatalf("agents.goals.create returned no goal object: %v", created)
	}
	id, _ := goal["id"].(string)
	if id == "" {
		t.Fatalf("agents.goals.create goal has no id: %v", created)
	}
	return id
}

// openSandboxDB opens one of the scratch daemon's SQLite files read-write
// with a busy timeout, so inserts serialize against the daemon's WAL writers.
func openSandboxDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("goal-cost-rollup: open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Ping(); err != nil {
		t.Fatalf("goal-cost-rollup: ping %s: %v", path, err)
	}
	return db
}

// metricsDBPath is the sandbox daemon's metrics.db. The daemon opens it at
// filepath.Join(DataDir, "metrics.db") (internal/daemon/components.go:1420)
// and the harness passes StateDir as -d, so the file lives directly under
// StateDir — the same location the mission-goals gate seeds reach.
func metricsDBPath(s *harness.Stack) string { return filepath.Join(s.StateDir, "metrics.db") }

// seedPlan inserts one plan row linked to the goal plus its phases.
func seedPlan(t *testing.T, s *harness.Stack, planID, goalID, title, state string, phases [][2]string) {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "plans.db"))
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(
		`INSERT INTO plans (id, title, description, file_path, state, goal_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		planID, title, "goal-cost-rollup fixture", "/tmp/"+planID+".md", state, goalID, now, now,
	); err != nil {
		t.Fatalf("goal-cost-rollup: seed plan %s: %v", planID, err)
	}
	for i, ph := range phases {
		phID := fmt.Sprintf("%s-phase-%d", planID, i)
		if _, err := db.Exec(
			`INSERT INTO plan_phases (id, plan_id, name, sequence, total_steps, completed_steps, failed_steps, state)
			 VALUES (?, ?, ?, ?, 0, 0, 0, ?)`,
			phID, planID, ph[0], i, ph[1],
		); err != nil {
			t.Fatalf("goal-cost-rollup: seed phase %s: %v", phID, err)
		}
	}
}

// seedTask inserts one task row linked to the goal, plus steps.
func seedTask(t *testing.T, s *harness.Stack, taskID, goalID, assignedAgent, state string, steps [][2]string) {
	t.Helper()
	db := openSandboxDB(t, s.TasksDBPath())
	now := time.Now().UTC().Format(time.RFC3339)
	completed := 0
	for _, st := range steps {
		if st[1] == "completed" || st[1] == "approved" {
			completed++
		}
	}
	if _, err := db.Exec(
		`INSERT INTO tasks (id, name, description, state, assigned_agent, goal_id, total_jobs, completed_jobs, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, taskID, "goal-cost-rollup fixture", state, assignedAgent, goalID, len(steps), completed, now, now,
	); err != nil {
		t.Fatalf("goal-cost-rollup: seed task %s: %v", taskID, err)
	}
	for i := range steps {
		if _, err := db.Exec(
			`INSERT INTO task_steps (id, task_id, description, depends_on, state, sequence, revision_count, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			steps[i][0], taskID, "step "+steps[i][0], nil, steps[i][1], i, now, now,
		); err != nil {
			t.Fatalf("goal-cost-rollup: seed step %s: %v", steps[i][0], err)
		}
	}
}

// callRow is one seeded llm_calls fixture row.
type callRow struct {
	TokensSent int64
	TokensRecv int64
	Error      int
	CostUSD    float64
}

// seedLLMCalls inserts llm_calls rows attributed to the goal/task pair with
// deterministic cost/token/error counts (C1 columns), the ground truth for
// the goal.graph rollup after the restart.
func seedLLMCalls(t *testing.T, s *harness.Stack, goalID, taskID string, rows []callRow) {
	t.Helper()
	db := openSandboxDB(t, metricsDBPath(s))
	for i, r := range rows {
		span := fmt.Sprintf("gcr-span-%s-%d", taskID, i)
		if _, err := db.Exec(
			`INSERT INTO llm_calls (provider, model_id, tokens_sent, tokens_received, error, span_id, cost_usd, task_id, goal_id)
			 VALUES ('rollup', 'gcr-model', ?, ?, ?, ?, ?, ?, ?)`,
			r.TokensSent, r.TokensRecv, r.Error, span, r.CostUSD, taskID, goalID,
		); err != nil {
			t.Fatalf("goal-cost-rollup: seed llm_call %s: %v", span, err)
		}
	}
}

// seedVerdict inserts one model_review_verdicts row graded on a step.
func seedVerdict(t *testing.T, s *harness.Stack, stepID, judgeModel, category string) {
	t.Helper()
	db := openSandboxDB(t, metricsDBPath(s))
	if _, err := db.Exec(
		`INSERT INTO model_review_verdicts (step_id, category, judge_model_id, scope)
		 VALUES (?, ?, ?, 'rollup')`,
		stepID, category, judgeModel,
	); err != nil {
		t.Fatalf("goal-cost-rollup: seed verdict for step %s: %v", stepID, err)
	}
}

// goalStateRaw reads a goal's persisted state string directly from the
// sandbox goal store (independent ground truth for the pause pin).
func goalStateRaw(t *testing.T, s *harness.Stack, goalID string) string {
	t.Helper()
	db := openSandboxDB(t, filepath.Join(s.StateDir, "employees", "goals.db"))
	var state string
	err := db.QueryRow(`SELECT state FROM employee_goals WHERE id = ?`, goalID).Scan(&state)
	if err != nil {
		t.Fatalf("goal-cost-rollup: read goal %s state from goals.db: %v", goalID, err)
	}
	return state
}

// ---------------------------------------------------------------------------
// Restart primitive (state-restart suite idiom: SIGTERM the harness daemon,
// re-boot a fresh process against the SAME sandbox home)
// ---------------------------------------------------------------------------

// stopDaemon sends SIGTERM and waits for exit (SIGKILL after 10s). Safe on
// an already-exited process.
func stopDaemon(t *testing.T, pid int) {
	t.Helper()
	if pid <= 0 {
		return
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return
	}
	_ = proc.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _, _ = proc.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = proc.Kill()
		<-done
	}
}

// bootDaemon spawns a fresh scratch daemon against the stack's sandbox and
// waits for /health. Same flags and env as harness.Daemon.boot.
func bootDaemon(t *testing.T, s *harness.Stack) {
	t.Helper()

	bin := harness.DaemonPath(t)
	logPath := filepath.Join(s.Work, "daemon.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open daemon log: %v", err)
	}
	defer logFile.Close()

	cmd := exec.Command(bin,
		"-c", filepath.Join(s.MeeptHome, "meept.json5"),
		"-d", s.StateDir,
		"-s", s.SocketPath,
	)
	cmd.Dir = s.Work
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = s.Env()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start daemon: %v", err)
	}

	client := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
			ForceAttemptHTTP2: false,
		},
	}
	healthURL := s.HTTPBaseURL() + "/health"
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := client.Get(healthURL) //nolint:noctx // bounded poll in test harness
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("re-booted daemon not healthy within 60s; log tail:\n%s", s.Daemon.LogTail())
		}
		if !harness.ProcessAlive(cmd.Process) { // zombie-aware (#267)
			t.Fatalf("re-booted daemon died during boot; log tail:\n%s", s.Daemon.LogTail())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// restartDaemon stops the harness-booted daemon and re-boots a fresh daemon
// process against the SAME sandbox home. The returned func stops the
// re-booted daemon (via the pidfile the daemon writes at boot); the harness
// cleanup remains a safe no-op afterwards.
func restartDaemon(t *testing.T, s *harness.Stack) func() {
	t.Helper()

	oldPID := s.Daemon.Pid()
	if oldPID == 0 {
		t.Fatal("harness daemon pid not recorded; nothing to restart")
	}
	stopDaemon(t, oldPID)

	// Wait for the old process to be fully reaped before re-binding the
	// socket path.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(s.SocketPath); os.IsNotExist(err) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	bootDaemon(t, s)

	return func() {
		data, err := os.ReadFile(filepath.Join(s.StateDir, "meept.pid"))
		if err == nil {
			var pid int
			if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err == nil {
				stopDaemon(t, pid)
			}
		}
	}
}

// jsonCompact renders v compactly for substring assertions / failure logs.
func jsonCompact(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}
