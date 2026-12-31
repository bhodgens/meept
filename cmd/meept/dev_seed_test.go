package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/agents"
	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/internal/queue"
	"github.com/bhodgens/meept/internal/scheduler"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/task"
)

// seedTestDataset is a small ASCII fixture shaped like mock_dataset.json.
const seedTestDataset = `{
  "meta": {"name": "seed test", "version": 1},
  "config": {},
  "message_templates": [
    {"role": "user", "content": "hello fixture"},
    {"role": "assistant", "content": "fixture reply"}
  ],
  "projects": [
    {"id": "proj-1", "name": "proj one", "mode": "git", "branch": "main", "local_path": "/tmp/seed-proj-1", "status": "active"},
    {"id": "proj-2", "name": "proj two", "mode": "local", "branch": "", "local_path": "/tmp/seed-proj-2", "status": "archived"}
  ],
  "tasks": [
    {"id": "task-1", "name": "fixture task", "description": "desc", "state": "in_progress", "agent_id": "ag-1", "session_id": "sess-explicit", "created_at": "2026-12-01T09:00:00Z", "updated_at": "2026-12-02T09:00:00Z", "goal_id": "goal-1", "plan_id": "plan-1", "project_dir": "/tmp/seed-proj-1", "token_usage": 100, "linked_sessions": ["sess-explicit"], "total_jobs": 2, "completed_jobs": 1, "failed_jobs": 0}
  ],
  "task_steps": {
    "task-1": [
      {"id": "step-1-1", "task_id": "task-1", "name": "do the step", "sequence": 0, "state": "completed", "agent_id": "ag-1", "output": "step output", "token_usage": 50}
    ]
  },
  "plans": [
    {"id": "plan-1", "title": "fixture plan", "task_id": "task-1", "goal_id": "goal-1", "session_id": "sess-explicit", "project_id": "proj-1", "state": "in_progress", "phase": "verify", "created_at": "2026-12-01T09:00:00Z", "updated_at": "2026-12-02T09:00:00Z"}
  ],
  "agents": [
    {"id": "ag-1", "name": "agent one", "description": "fixture agent", "enabled": true, "type": "registry", "status": "idle", "role": "router"}
  ],
  "employees": [
    {"id": "emp-1", "name": "emp one", "description": "fixture employee", "enabled": true, "type": "employee", "status": "idle", "role": "companion"}
  ],
  "employee_goals": {
    "emp-1": [
      {"id": "goal-1", "employee_id": "emp-1", "title": "keep the desk tidy", "state": "active", "gate_command": "", "timeout_seconds": 300}
    ]
  },
  "skills": [
    {"slug": "skill-one", "name": "skill one", "description": "fixture skill", "category": "qa", "enabled": true}
  ],
  "queue_jobs": [
    {"id": "job-1", "type": "qa_batch", "state": "running", "agent_id": "ag-1", "created_at": "2026-12-01T09:00:00Z", "payload": {"note": "fixture"}}
  ],
  "scheduler_jobs": [
    {"id": "sched-1", "name": "nightly fixture", "schedule": "0 3 * * *", "enabled": true, "paused": false, "next_run": "2026-12-02T03:00:00Z"}
  ],
  "memory": [
    {"id": "mem-1", "content": "fixture memory entry", "kind": "fact", "created_at": "2026-12-01T09:00:00Z", "score": 0.9}
  ],
  "sessions": [
    {"id": "sess-explicit", "name": "explicit", "description": "explicit fixture", "conversation_id": "conv-explicit", "created_at": "2026-12-01T09:00:00Z", "last_activity": "2026-12-02T09:00:00Z", "archived": false, "project_id": "proj-1", "project_path": "/tmp/seed-proj-1", "origin": "gui", "employee_id": "", "message_count": 2, "leaf_message_id": 2,
      "messages": [
        {"id": 1, "role": "user", "content": "first question", "timestamp": "2026-12-01T09:00:10Z"},
        {"id": 2, "role": "assistant", "content": "first answer", "timestamp": "2026-12-01T09:00:20Z", "tool_calls": [{"id": "call-1", "name": "run_check", "args_summary": "{}", "result_summary": "ok", "at": "2026-12-01T09:00:15Z"}]}
      ]},
    {"id": "sess-generated", "name": "generated", "description": "generated fixture", "conversation_id": "conv-generated", "created_at": "2026-12-03T09:00:00Z", "last_activity": "2026-12-04T09:00:00Z", "archived": true, "project_id": "proj-2", "project_path": "/tmp/seed-proj-2", "origin": "voice", "employee_id": "emp-1", "message_count": 4, "generate_messages": 4, "leaf_message_id": 4}
  ],
  "threads": {"sess-explicit": []},
  "dnd": {"enabled": false}
}`

func writeSeedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dataset.json")
	if err := os.WriteFile(path, []byte(seedTestDataset), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

func runSeedCmd(t *testing.T, args ...string) seedReport {
	t.Helper()
	cmd := newDevSeedCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"--json"}, args...))
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dev seed failed: %v\noutput:\n%s", err, out.String())
	}
	var rep seedReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("parse report: %v\noutput:\n%s", err, out.String())
	}
	return rep
}

func sectionReport(rep seedReport, name string) seedSectionReport {
	for _, s := range rep.Sections {
		if s.Section == name {
			return s
		}
	}
	return seedSectionReport{}
}

func TestDevSeed_SeedsEverySectionAndIsIdempotent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	dsPath := writeSeedFixture(t)
	ctx := context.Background()

	rep := runSeedCmd(t, "--dataset", dsPath)
	if filepath.Clean(rep.Home) != filepath.Clean(home) {
		t.Errorf("report home = %q, want %q", rep.Home, home)
	}

	wantCreated := map[string]int{
		"projects": 2, "employees": 3, "tasks": 1, "plans": 1, "queue_jobs": 1,
		"scheduler_jobs": 1, "memory": 1, "agents": 1, "skills": 1, "sessions": 2,
	}
	for name, want := range wantCreated {
		got := sectionReport(rep, name)
		if got.Created != want {
			t.Errorf("section %s created = %d, want %d (status %s, detail %s)", name, got.Created, want, got.Status, got.Detail)
		}
		if got.Status != "seeded" {
			t.Errorf("section %s status = %q, want seeded", name, got.Status)
		}
	}
	// Dataset keys with no store must be reported, not dropped.
	if got := sectionReport(rep, "threads"); got.Status != "skipped" {
		t.Errorf("threads section = %+v, want skipped", got)
	}

	// Seeding writes a minimal applied setup.json5 state so the injected GUI QA
	// home does not first-run into the setup screen.
	if got := sectionReport(rep, "setup"); got.Created != 1 || got.Status != "seeded" {
		t.Errorf("setup section = %+v, want seeded with created=1", got)
	}
	st, err := setup.LoadState(&setup.RealEnv{})
	if err != nil {
		t.Fatalf("load setup state: %v", err)
	}
	if st.UpdatedAt.IsZero() {
		t.Error("setup.json5 updated_at is zero after dev seed; GUI would first-run into setup")
	}
	if st.Role != setup.RoleLocal || st.Exposure != setup.ExposureLoopback {
		t.Errorf("setup state role/exposure = %q/%q, want local/loopback", st.Role, st.Exposure)
	}

	// Readback every seeded store.
	projects, err := project.NewStore(filepath.Join(home, "projects.db"), nil)
	if err != nil {
		t.Fatalf("open projects: %v", err)
	}
	defer closeSeedStore(projects, nil)
	if p, perr := projects.GetProject(ctx, "proj-1"); perr != nil || p == nil || p.Name != "proj one" {
		t.Errorf("project readback = %+v, err %v", p, perr)
	}

	tasks, err := task.NewStore(filepath.Join(home, "tasks.db"), nil)
	if err != nil {
		t.Fatalf("open tasks: %v", err)
	}
	defer closeSeedStore(tasks, nil)
	if tk, terr := tasks.GetByID("task-1"); terr != nil || tk == nil {
		t.Fatalf("task readback: %v", terr)
	} else if tk.State != task.StateExecuting {
		t.Errorf("task state = %q, want executing (from dataset in_progress)", tk.State)
	}
	if steps, serr := tasks.StepStore().ListByTaskID("task-1"); serr != nil || len(steps) != 1 {
		t.Errorf("task steps = %d, err %v, want 1", len(steps), serr)
	}

	plans, err := plan.NewSQLiteStore(filepath.Join(home, "plans.db"), nil)
	if err != nil {
		t.Fatalf("open plans: %v", err)
	}
	defer closeSeedStore(plans, nil)
	if pl, perr := plans.GetPlan(ctx, "plan-1"); perr != nil || pl == nil || pl.State != plan.StateExecuting {
		t.Errorf("plan readback = %+v, err %v", pl, perr)
	}

	queueStore, err := queue.NewStore(filepath.Join(home, "queue.db"), nil)
	if err != nil {
		t.Fatalf("open queue: %v", err)
	}
	defer closeSeedStore(queueStore, nil)
	if j, jerr := queueStore.GetByID("job-1"); jerr != nil || j == nil || j.State != queue.StateProcessing {
		t.Errorf("queue job readback = %+v, err %v", j, jerr)
	}

	sched, err := scheduler.NewStore(home)
	if err != nil {
		t.Fatalf("open scheduler: %v", err)
	}
	if _, ok := sched.Get("sched-1"); !ok {
		t.Error("scheduler job sched-1 not found after seed")
	}

	facts, err := memory.NewFactStore(filepath.Join(home, "memory_facts.db"))
	if err != nil {
		t.Fatalf("open facts: %v", err)
	}
	defer closeSeedStore(facts, nil)
	active, err := facts.GetActive(ctx, "", time.Now().UTC().AddDate(1, 0, 0))
	if err != nil || len(active) != 1 || active[0].Value != "fixture memory entry" {
		t.Errorf("memory facts = %+v, err %v, want 1 fixture entry", active, err)
	}

	goals, err := employee.NewGoalStore(filepath.Join(home, "employees", "goals.db"), nil)
	if err != nil {
		t.Fatalf("open goals: %v", err)
	}
	defer closeSeedStore(goals, nil)
	if g, gerr := goals.Get(ctx, "goal-1"); gerr != nil || g == nil || g.Title != "keep the desk tidy" {
		t.Errorf("goal readback = %+v, err %v", g, gerr)
	}

	agentDef, err := agents.ParseAgentFile(filepath.Join(home, "agents", "ag-1", "AGENT.md"))
	if err != nil || agentDef.ID != "ag-1" {
		t.Errorf("agent AGENT.md readback = %+v, err %v", agentDef, err)
	}

	skillDef, err := skills.ParseSkillFile(filepath.Join(home, "skills", "skill-one", "SKILL.md"))
	if err != nil || skillDef.Name != "skill one" {
		t.Errorf("skill SKILL.md readback = %+v, err %v", skillDef, err)
	}

	sessions, err := session.NewSQLiteStore(filepath.Join(home, "sessions.db"), nil)
	if err != nil {
		t.Fatalf("open sessions: %v", err)
	}
	defer closeSeedStore(sessions, nil)
	list, lerr := sessions.List()
	if lerr != nil || len(list) != 2 {
		t.Fatalf("sessions list = %d, err %v, want 2", len(list), lerr)
	}
	counts := map[string]int{}
	for _, s := range list {
		n, cerr := sessions.GetMessageCount(s.ID)
		if cerr != nil {
			t.Fatalf("message count %s: %v", s.ID, cerr)
		}
		counts[s.Name] = n
	}
	if counts["explicit"] != 2 {
		t.Errorf("explicit session message count = %d, want 2", counts["explicit"])
	}
	if counts["generated"] != 4 {
		t.Errorf("generated session message count = %d, want 4", counts["generated"])
	}

	// Second run: every selected section reports the rows as existing and
	// writes nothing new.
	rep2 := runSeedCmd(t, "--dataset", dsPath)
	for name := range wantCreated {
		got := sectionReport(rep2, name)
		if got.Created != 0 {
			t.Errorf("second run section %s created = %d, want 0", name, got.Created)
		}
		if got.Existing != wantCreated[name] {
			t.Errorf("second run section %s existing = %d, want %d", name, got.Existing, wantCreated[name])
		}
		if got.Status != "already-present" {
			t.Errorf("second run section %s status = %q, want already-present", name, got.Status)
		}
	}
	secondSetup := sectionReport(rep2, "setup")
	if secondSetup.Created != 0 || secondSetup.Existing != 1 || secondSetup.Status != "already-present" {
		t.Errorf("second run setup section = %+v, want already-present existing=1", secondSetup)
	}
	list2, lerr := sessions.List()
	if lerr != nil || len(list2) != 2 {
		t.Errorf("sessions list after second run = %d, err %v, want 2", len(list2), lerr)
	}
}

func TestDevSeed_OnlySelectsSections(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	dsPath := writeSeedFixture(t)

	rep := runSeedCmd(t, "--dataset", dsPath, "--only", "projects")
	if got := sectionReport(rep, "projects"); got.Created != 2 {
		t.Errorf("projects created = %d, want 2", got.Created)
	}
	if got := sectionReport(rep, "sessions"); got.Status != "not-selected" {
		t.Errorf("sessions status = %q, want not-selected", got.Status)
	}
	if _, err := os.Stat(filepath.Join(home, "sessions.db")); !os.IsNotExist(err) {
		t.Errorf("sessions.db exists after --only projects (stat err %v)", err)
	}
	if _, err := os.Stat(filepath.Join(home, "tasks.db")); !os.IsNotExist(err) {
		t.Errorf("tasks.db exists after --only projects (stat err %v)", err)
	}

	cmd := newDevSeedCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--dataset", dsPath, "--only", "nonsense"})
	if err := cmd.Execute(); err == nil {
		t.Error("--only nonsense succeeded; want an error listing valid sections")
	}
}

func TestGuardSeedTargetHome(t *testing.T) {
	realHome := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(filepath.Join(realHome, ".meept"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Setenv("HOME", realHome)

	if err := guardSeedTargetHome(filepath.Join(realHome, ".meept"), false); err == nil {
		t.Error("default ~/.meept was allowed without --force")
	}
	if err := guardSeedTargetHome(filepath.Join(realHome, ".meept"), true); err != nil {
		t.Errorf("default home refused even with --force: %v", err)
	}
	if err := guardSeedTargetHome(filepath.Join(realHome, ".meept-mock"), false); err != nil {
		t.Errorf("scratch home refused: %v", err)
	}
}

func TestResolveSeedDatasetPathWalksUp(t *testing.T) {
	root := t.TempDir()
	dsDir := filepath.Join(root, "ui", "flutter_ui", "tool", "mock_daemon")
	if err := os.MkdirAll(dsDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dsFile := filepath.Join(dsDir, "mock_dataset.json")
	if err := os.WriteFile(dsFile, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	nested := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	t.Chdir(nested)

	got, err := resolveSeedDatasetPath("")
	if err != nil {
		t.Fatalf("resolve default: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(dsFile) {
		t.Errorf("resolved %q, want %q", got, dsFile)
	}
}
