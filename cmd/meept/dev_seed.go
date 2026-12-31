package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/agents"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/config"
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

// dev_seed.md: `meept dev seed` loads the GUI QA mock dataset
// (ui/flutter_ui/tool/mock_daemon/mock_dataset.json) into the real meept
// SQLite stores of the home selected by MEEPT_HOME. Every write goes through
// the store APIs, so each table is created by the store's own migrate() and
// matches the current schema DDL. Seeding is idempotent: dataset rows carry
// stable ids, a second run reports every row as already present.
//
// Sections seeded (store-backed): projects, employees (bots + constitutions
// + goals), tasks (+ task_steps), plans, queue_jobs, scheduler_jobs, memory,
// agents (AGENT.md files), skills (SKILL.md files), sessions (through the
// meept-session-v1 import path with binding validation), and setup (a minimal
// applied setup.json5 state so a seeded QA home does not first-run into the
// setup screen).
//
// Sections with no local store are reported as skipped with the reason; the
// dataset key list is part of the output so nothing is silently dropped.

const seedDefaultDatasetRel = "ui/flutter_ui/tool/mock_daemon/mock_dataset.json"

// seedImportDocVersion / seedImportDocFormat mirror the meept-session-v1
// document contract (internal/session/store_export.go).
const (
	seedImportDocVersion = session.ExportSchemaVersion
	seedImportDocFormat  = session.ExportFormat
)

// seedDataset is the subset of mock_dataset.json the seed command reads. The
// remaining top-level keys are captured as raw JSON so the report can name
// them as skipped instead of dropping them silently.
type seedDataset struct {
	Meta             json.RawMessage           `json:"meta"`
	Config           json.RawMessage           `json:"config"`
	Sessions         []seedSession             `json:"sessions"`
	MessageTemplates []seedMessageTemplate     `json:"message_templates"`
	Projects         []seedProject             `json:"projects"`
	ProjectStatus    json.RawMessage           `json:"project_status"`
	Tasks            []seedTask                `json:"tasks"`
	TaskSteps        map[string][]seedTaskStep `json:"task_steps"`
	Plans            []seedPlan                `json:"plans"`
	Agents           []seedAgent               `json:"agents"`
	AgentsRoster     json.RawMessage           `json:"agents_roster"`
	Employees        []seedEmployee            `json:"employees"`
	EmployeeGoals    map[string][]seedGoal     `json:"employee_goals"`
	Skills           []seedSkill               `json:"skills"`
	Templates        json.RawMessage           `json:"templates"`
	Attention        json.RawMessage           `json:"attention"`
	Missions         json.RawMessage           `json:"missions"`
	PendingChanges   json.RawMessage           `json:"pending_changes"`
	Threads          json.RawMessage           `json:"threads"`
	MetricsLive      json.RawMessage           `json:"metrics_live"`
	QueueJobs        []seedQueueJob            `json:"queue_jobs"`
	QueueStats       json.RawMessage           `json:"queue_stats"`
	SchedulerJobs    []seedSchedulerJob        `json:"scheduler_jobs"`
	Memory           []seedMemoryFact          `json:"memory"`
	Proposals        json.RawMessage           `json:"proposals"`
	ChangesJournal   json.RawMessage           `json:"changes_journal"`
	CalendarEvents   json.RawMessage           `json:"calendar_events"`
	Activity         json.RawMessage           `json:"activity"`
	Prompts          json.RawMessage           `json:"prompts"`
	ModelDefault     json.RawMessage           `json:"model_default"`
	IntakeStatus     json.RawMessage           `json:"intake_status"`
	DND              json.RawMessage           `json:"dnd"`
}

type seedProject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Mode      string `json:"mode"`
	Branch    string `json:"branch"`
	LocalPath string `json:"local_path"`
	Status    string `json:"status"`
}

type seedTask struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	State          string   `json:"state"`
	AgentID        string   `json:"agent_id"`
	SessionID      string   `json:"session_id"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
	GoalID         string   `json:"goal_id"`
	PlanID         string   `json:"plan_id"`
	PlanName       string   `json:"plan_name"`
	ProjectDir     string   `json:"project_dir"`
	TokenUsage     int      `json:"token_usage"`
	LinkedSessions []string `json:"linked_sessions"`
	TotalJobs      int      `json:"total_jobs"`
	CompletedJobs  int      `json:"completed_jobs"`
	FailedJobs     int      `json:"failed_jobs"`
}

type seedTaskStep struct {
	ID             string `json:"id"`
	TaskID         string `json:"task_id"`
	Name           string `json:"name"`
	Sequence       int    `json:"sequence"`
	State          string `json:"state"`
	AgentID        string `json:"agent_id"`
	Phase          string `json:"phase"`
	ConversationID string `json:"conversation_id"`
	CreatedAt      string `json:"created_at"`
	StartedAt      string `json:"started_at"`
	CompletedAt    string `json:"completed_at"`
	Output         string `json:"output"`
	TokenUsage     int    `json:"token_usage"`
}

type seedPlan struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	TaskID    string `json:"task_id"`
	GoalID    string `json:"goal_id"`
	SessionID string `json:"session_id"`
	ProjectID string `json:"project_id"`
	State     string `json:"state"`
	Phase     string `json:"phase"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type seedAgent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Role        string `json:"role"`
}

type seedEmployee struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Role        string `json:"role"`
}

type seedGoal struct {
	ID             string `json:"id"`
	EmployeeID     string `json:"employee_id"`
	Title          string `json:"title"`
	State          string `json:"state"`
	GateCommand    string `json:"gate_command"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type seedSkill struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Enabled     bool   `json:"enabled"`
}

type seedQueueJob struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	State     string          `json:"state"`
	AgentID   string          `json:"agent_id"`
	CreatedAt string          `json:"created_at"`
	Payload   json.RawMessage `json:"payload"`
}

type seedSchedulerJob struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Schedule string `json:"schedule"`
	Enabled  bool   `json:"enabled"`
	Paused   bool   `json:"paused"`
	NextRun  string `json:"next_run"`
}

type seedMemoryFact struct {
	ID        string  `json:"id"`
	Content   string  `json:"content"`
	Kind      string  `json:"kind"`
	CreatedAt string  `json:"created_at"`
	Score     float64 `json:"score"`
}

type seedMessageTemplate struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type seedSession struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Description      string        `json:"description"`
	ConversationID   string        `json:"conversation_id"`
	CreatedAt        string        `json:"created_at"`
	LastActivity     string        `json:"last_activity"`
	Archived         bool          `json:"archived"`
	ProjectID        string        `json:"project_id"`
	ProjectPath      string        `json:"project_path"`
	Origin           string        `json:"origin"`
	EmployeeID       string        `json:"employee_id"`
	Agents           []string      `json:"agents"`
	LeafMessageID    *int64        `json:"leaf_message_id"`
	MessageCount     int           `json:"message_count"`
	GenerateMessages int           `json:"generate_messages"`
	Messages         []seedMessage `json:"messages"`
}

type seedMessage struct {
	ID        int64          `json:"id"`
	SessionID string         `json:"session_id"`
	Role      string         `json:"role"`
	Content   string         `json:"content"`
	Timestamp string         `json:"timestamp"`
	ToolCalls []seedToolCall `json:"tool_calls"`
}

type seedToolCall struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ArgsSummary   string `json:"args_summary"`
	ResultSummary string `json:"result_summary"`
	At            string `json:"at"`
}

// seedSectionReport is the per-section outcome the command prints (and the
// --json surface returns).
type seedSectionReport struct {
	Section  string `json:"section"`
	Status   string `json:"status"` // seeded | already-present | skipped | error
	Created  int    `json:"created"`
	Existing int    `json:"existing"`
	Detail   string `json:"detail,omitempty"`
}

// seedReport is the whole run outcome.
type seedReport struct {
	Home     string              `json:"home"`
	Dataset  string              `json:"dataset"`
	Sections []seedSectionReport `json:"sections"`
	Forced   bool                `json:"forced,omitempty"`
	DryNote  string              `json:"note,omitempty"`
}

// seedCounts is what each section seed function returns.
type seedCounts struct {
	created  int
	existing int
}

// seedSectionDef binds a section name to its seed function.
type seedSectionDef struct {
	name string
	run  func(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error)
}

// seedSectionOrder is the fixed execution order. sessions run LAST: the
// meept-session-v1 import validates project/employee/goal bindings, so
// projects and employees must already exist.
var seedSectionOrder = []seedSectionDef{
	{"projects", seedProjects},
	{"employees", seedEmployees},
	{"tasks", seedTasks},
	{"plans", seedPlans},
	{"queue_jobs", seedQueueJobs},
	{"scheduler_jobs", seedSchedulerJobs},
	{"memory", seedMemory},
	{"agents", seedAgents},
	{"skills", seedSkills},
	{"sessions", seedSessions},
	{"setup", seedSetup},
}

// seedSkippedReasons documents every dataset section with no local store.
// The report prints one line per key so the dataset mapping is complete.
var seedSkippedReasons = map[string]string{
	"meta":              "dataset metadata; not data",
	"config":            "config file templates (client/models/menubar/main/ui_state/orchestrator); not a store",
	"project_status":    "git status is derived by the daemon; not a store",
	"message_templates": "input for session seeding (used by the sessions section); not a store",
	"agents_roster":     "derived roster view; the agents section writes the AGENT.md definitions it reads",
	"templates":         "prompt templates; no local store found",
	"attention":         "attention items; no seedable store",
	"missions":          "missions; no seedable store",
	"pending_changes":   "pending changes; no seedable store",
	"threads":           "threads were removed from meept; not seedable",
	"metrics_live":      "live metrics snapshot; not a store",
	"queue_stats":       "derived from queue_jobs; not a store",
	"proposals":         "memory proposals; no seedable store",
	"changes_journal":   "change journal; not seedable here",
	"calendar_events":   "calendar events live in the Google Calendar client; no local store",
	"activity":          "derived activity feed; not a store",
	"prompts":           "prompt files under <home>/prompts; not seeded by this command",
	"model_default":     "model selection config; not a store",
	"intake_status":     "intake config; not a store",
	"dnd":               "do-not-disturb flag; config-driven; not a store",
}

func newDevSeedCmd() *cobra.Command {
	var (
		datasetPath string
		only        []string
		force       bool
		jsonOut     bool
	)

	cmd := &cobra.Command{
		Use:   "seed",
		Short: "Seed the meept databases from the GUI QA mock dataset",
		Long: `Seed the real meept SQLite stores from the GUI QA mock dataset.

The command writes the dataset rows through the real store APIs (task, plan,
project, queue, scheduler, memory, employee, session, agents) into the home
selected by MEEPT_HOME. It refuses to touch the default ~/.meept home unless
--force is passed. Seeding is idempotent: dataset rows keep their stable ids
and a second run reports every row as already present.

Sections: projects, employees, tasks, plans, queue_jobs, scheduler_jobs,
memory, agents, skills, sessions, setup. Dataset sections with no local store
are reported as skipped with the reason.

Examples:
  MEEPT_HOME=~/.meept-mock meept dev seed
  meept dev seed --only projects,tasks --dataset ./mock_dataset.json
  MEEPT_HOME=~/.meept-mock meept dev seed --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))

			path, err := resolveSeedDatasetPath(datasetPath)
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("read dataset: %w", err)
			}
			var ds seedDataset
			if err := json.Unmarshal(raw, &ds); err != nil {
				return fmt.Errorf("parse dataset %s: %w", path, err)
			}
			var topKeys map[string]json.RawMessage
			if err := json.Unmarshal(raw, &topKeys); err != nil {
				return fmt.Errorf("parse dataset keys %s: %w", path, err)
			}

			home := config.MeeptHome()
			if err := guardSeedTargetHome(home, force); err != nil {
				return err
			}
			if err := os.MkdirAll(home, 0o700); err != nil {
				return fmt.Errorf("create home %s: %w", home, err)
			}

			selected, err := selectSeedSections(only)
			if err != nil {
				return err
			}

			report := seedReport{Home: home, Dataset: path, Forced: force}
			failed := false
			for _, def := range seedSectionOrder {
				if !selected[def.name] {
					report.Sections = append(report.Sections, seedSectionReport{
						Section: def.name, Status: "not-selected",
					})
					continue
				}
				counts, serr := def.run(ctx, &ds, home, logger)
				if serr != nil {
					failed = true
					report.Sections = append(report.Sections, seedSectionReport{
						Section: def.name, Status: "error", Detail: serr.Error(),
					})
					if !jsonOut {
						fmt.Fprintf(cmd.OutOrStdout(), "error %s: %v\n", def.name, serr)
					}
					continue
				}
				status := "already-present"
				if counts.created > 0 {
					status = "seeded"
				}
				if counts.created == 0 && counts.existing == 0 {
					status = "skipped"
				}
				report.Sections = append(report.Sections, seedSectionReport{
					Section: def.name, Status: status, Created: counts.created, Existing: counts.existing,
				})
			}

			// Skipped dataset keys: everything present in the file that is
			// not a seeded section, with the documented reason.
			seededKeys := map[string]bool{
				"projects": true, "employees": true, "employee_goals": true, "tasks": true,
				"task_steps": true, "plans": true, "queue_jobs": true, "scheduler_jobs": true,
				"memory": true, "agents": true, "skills": true, "sessions": true,
			}
			for key := range topKeys {
				if seededKeys[key] {
					continue
				}
				reason, ok := seedSkippedReasons[key]
				if !ok {
					reason = "no mapping; not seedable"
				}
				report.Sections = append(report.Sections, seedSectionReport{
					Section: key, Status: "skipped", Detail: reason,
				})
			}

			if jsonOut {
				out, merr := json.MarshalIndent(report, "", "  ")
				if merr != nil {
					return fmt.Errorf("encode report: %w", merr)
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(out))
			} else {
				printSeedReport(cmd.OutOrStdout(), report)
			}
			if failed {
				return errors.New("one or more sections failed; see the report above")
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&datasetPath, "dataset", "", "path to mock_dataset.json (default: the in-repo ui/flutter_ui/tool/mock_daemon/mock_dataset.json)")
	cmd.Flags().StringSliceVar(&only, "only", nil, "comma-separated section names to seed (default: all)")
	cmd.Flags().BoolVar(&force, "force", false, "allow seeding the default ~/.meept home")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the report as JSON")

	return cmd
}

// printSeedReport renders the human-readable section table.
func printSeedReport(w io.Writer, report seedReport) {
	fmt.Fprintf(w, "home: %s\n", report.Home)
	fmt.Fprintf(w, "dataset: %s\n", report.Dataset)
	for _, s := range report.Sections {
		switch s.Status {
		case "seeded", "already-present":
			fmt.Fprintf(w, "  %-16s %-15s created=%d existing=%d\n", s.Section, s.Status, s.Created, s.Existing)
		case "skipped":
			fmt.Fprintf(w, "  %-16s skipped         %s\n", s.Section, s.Detail)
		case "not-selected":
			fmt.Fprintf(w, "  %-16s not-selected\n", s.Section)
		case "error":
			fmt.Fprintf(w, "  %-16s ERROR           %s\n", s.Section, s.Detail)
		default:
			fmt.Fprintf(w, "  %-16s %s\n", s.Section, s.Status)
		}
	}
}

// selectSeedSections builds the selected-set from --only. An empty list
// selects every section. Unknown names are an error that lists the valid set.
func selectSeedSections(only []string) (map[string]bool, error) {
	valid := make(map[string]bool, len(seedSectionOrder))
	for _, def := range seedSectionOrder {
		valid[def.name] = true
	}
	selected := make(map[string]bool, len(seedSectionOrder))
	if len(only) == 0 {
		for name := range valid {
			selected[name] = true
		}
		return selected, nil
	}
	for _, raw := range only {
		for _, name := range strings.Split(raw, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if !valid[name] {
				names := make([]string, 0, len(seedSectionOrder))
				for _, def := range seedSectionOrder {
					names = append(names, def.name)
				}
				return nil, fmt.Errorf("--only: unknown section %q (valid: %s)", name, strings.Join(names, ", "))
			}
			selected[name] = true
		}
	}
	return selected, nil
}

// resolveSeedDatasetPath returns the dataset path: the explicit flag value,
// else the in-repo default found by walking up from the working directory.
func resolveSeedDatasetPath(flagPath string) (string, error) {
	if flagPath != "" {
		if _, err := os.Stat(flagPath); err != nil {
			return "", fmt.Errorf("dataset %s: %w", flagPath, err)
		}
		return flagPath, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	for range 8 {
		candidate := filepath.Join(dir, seedDefaultDatasetRel)
		if _, statErr := os.Stat(candidate); statErr == nil {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("dataset: %s not found from the working directory; pass --dataset", seedDefaultDatasetRel)
}

// guardSeedTargetHome refuses the real default home unless --force is set.
func guardSeedTargetHome(home string, force bool) error {
	if force {
		return nil
	}
	realHome, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	realDefault := filepath.Clean(filepath.Join(realHome, ".meept"))
	if filepath.Clean(home) == realDefault {
		return fmt.Errorf("refusing to seed the default home %s without --force: set MEEPT_HOME to a scratch home (e.g. MEEPT_HOME=~/.meept-mock) or pass --force", home)
	}
	return nil
}

// --- setup state ------------------------------------------------------------

// seedSetup writes a minimal applied setup.json5 state so a QA home seeded for
// the GUI does not first-run into the setup screen (the GUI routes there when
// setup/status reports complete=false). Existing applied state is preserved.
func seedSetup(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	if err := ctx.Err(); err != nil {
		return counts, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return counts, fmt.Errorf("create home %s: %w", home, err)
	}
	env := &setup.RealEnv{}
	st, err := setup.LoadState(env)
	if err != nil {
		return counts, fmt.Errorf("load setup state: %w", err)
	}
	if !st.UpdatedAt.IsZero() {
		counts.existing = 1
		return counts, nil
	}
	if st.Role == "" {
		st.Role = setup.RoleLocal
	}
	if st.Exposure == "" {
		st.Exposure = setup.ExposureLoopback
	}
	st.UpdatedAt = time.Now().UTC()
	if err := setup.SaveState(env, st); err != nil {
		return counts, fmt.Errorf("save setup state: %w", err)
	}
	counts.created = 1
	if logger != nil {
		logger.Info("seed: wrote applied setup state", "home", home)
	}
	return counts, nil
}

// closeSeedStore logs a close error without failing the seed run.
func closeSeedStore(c io.Closer, logger *slog.Logger) {
	if c == nil {
		return
	}
	if err := c.Close(); err != nil && logger != nil {
		logger.Warn("seed: close store", "error", err)
	}
}

// parseSeedTime parses an RFC3339 timestamp; zero/invalid input yields the
// fallback so one bad fixture never fails the whole seed.
func parseSeedTime(raw string, fallback time.Time) time.Time {
	if raw == "" {
		return fallback
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return fallback
	}
	return t.UTC()
}

// --- projects ---------------------------------------------------------------

func seedProjects(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	st, err := project.NewStore(filepath.Join(home, "projects.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open projects store: %w", err)
	}
	defer closeSeedStore(st, logger)

	now := time.Now().UTC()
	for i := range ds.Projects {
		p := ds.Projects[i]
		if _, gerr := st.GetProject(ctx, p.ID); gerr == nil {
			counts.existing++
			continue
		}
		mode := project.ModeLocal
		if p.Mode == string(project.ModeGit) {
			mode = project.ModeGit
		}
		proj := &project.Project{
			ID:        p.ID,
			Name:      p.Name,
			Mode:      mode,
			Branch:    p.Branch,
			LocalPath: p.LocalPath,
			Status:    p.Status,
			CreatedAt: now,
			UpdatedAt: now,
		}
		if cerr := st.CreateProject(ctx, proj); cerr != nil {
			return counts, fmt.Errorf("seed project %s: %w", p.ID, cerr)
		}
		counts.created++
	}
	return counts, nil
}

// --- employees (bots + constitutions + goals) --------------------------------

func seedEmployees(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	employeesDir := filepath.Join(home, "employees")
	if err := os.MkdirAll(employeesDir, 0o700); err != nil {
		return counts, fmt.Errorf("create employees dir: %w", err)
	}

	botStore, err := bot.NewStore(filepath.Join(home, "bots.db"))
	if err != nil {
		return counts, fmt.Errorf("open bot store: %w", err)
	}
	defer closeSeedStore(botStore, logger)

	constStore, err := employee.NewConstitutionStore(filepath.Join(employeesDir, "constitutions.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open constitution store: %w", err)
	}
	defer closeSeedStore(constStore, logger)

	goalStore, err := employee.NewGoalStore(filepath.Join(employeesDir, "goals.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open goal store: %w", err)
	}
	defer closeSeedStore(goalStore, logger)

	now := time.Now().UTC()
	for i := range ds.Employees {
		e := ds.Employees[i]

		// Employee row = bot definition + constitution.
		if _, gerr := botStore.Get(ctx, e.ID); gerr == nil {
			counts.existing++
			if merr := mirrorSeedBotIntoGoalStore(ctx, goalStore, e.ID, now); merr != nil {
				return counts, merr
			}
		} else {
			def := bot.BotDefinition{
				ID:          e.ID,
				Name:        e.Name,
				Description: e.Description,
				Prompt:      "You are the QA fixture employee " + e.Name + " seeded by meept dev seed.",
				Triggers: []bot.BotTrigger{{
					Type:     bot.TriggerTypeCron,
					Schedule: "0 3 * * *",
					Enabled:  true,
				}},
				Constraints: bot.BotConstraints{
					MaxIterations: 5,
					Timeout:       5 * time.Minute,
				},
				Enabled:   e.Enabled,
				CreatedAt: now,
				UpdatedAt: now,
			}
			if cerr := botStore.Create(ctx, def); cerr != nil {
				return counts, fmt.Errorf("seed employee bot %s: %w", e.ID, cerr)
			}
			if merr := mirrorSeedBotIntoGoalStore(ctx, goalStore, e.ID, now); merr != nil {
				return counts, merr
			}
			counts.created++
		}

		if _, gerr := constStore.Get(ctx, e.ID); gerr == nil {
			counts.existing++
		} else {
			c := employee.Constitution{
				Purpose:         e.Description,
				Role:            e.Role,
				Charter:         "QA fixture constitution seeded by meept dev seed.",
				AutonomyTier:    employee.Tier1Reactive,
				AmendmentPolicy: employee.AmendmentPolicy{},
				Version:         1,
			}
			if perr := constStore.Put(ctx, e.ID, c); perr != nil {
				return counts, fmt.Errorf("seed constitution %s: %w", e.ID, perr)
			}
			counts.created++
		}

		for j := range ds.EmployeeGoals[e.ID] {
			g := ds.EmployeeGoals[e.ID][j]
			if _, gerr := goalStore.Get(ctx, g.ID); gerr == nil {
				counts.existing++
				continue
			}
			goal := &employee.Goal{
				ID:         g.ID,
				EmployeeID: e.ID,
				Title:      g.Title,
				Mandate:    g.Title,
				State:      employee.GoalActive,
				Source:     employee.SourceUser,
				CreatedAt:  now,
			}
			if cerr := goalStore.Create(ctx, goal); cerr != nil {
				return counts, fmt.Errorf("seed goal %s: %w", g.ID, cerr)
			}
			counts.created++
		}
	}
	return counts, nil
}

// mirrorSeedBotIntoGoalStore mirrors a seeded bot row into the goal store's
// schema-only bot_definitions stub so the employee_goals.employee_id FOREIGN
// KEY resolves. The daemon does the same thing in standalone mode
// (internal/employee/wiring.go mirrorRosterIntoStandalone): the stub table is
// created by GoalStore.migrate() and holds only the FK anchor row.
func mirrorSeedBotIntoGoalStore(ctx context.Context, goalStore *employee.GoalStore, botID string, now time.Time) error {
	db := goalStore.DB()
	if db == nil {
		return errors.New("goal store has no database handle")
	}
	ts := now.UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(ctx,
		`INSERT OR IGNORE INTO bot_definitions (id, data, created_at, updated_at) VALUES (?, '{}', ?, ?)`,
		botID, ts, ts); err != nil {
		return fmt.Errorf("mirror bot %s into goal store: %w", botID, err)
	}
	return nil
}

// --- tasks (+ steps) ---------------------------------------------------------

func seedTasks(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	st, err := task.NewStore(filepath.Join(home, "tasks.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open tasks store: %w", err)
	}
	defer closeSeedStore(st, logger)

	now := time.Now().UTC()
	for i := range ds.Tasks {
		t := ds.Tasks[i]
		if _, gerr := st.GetByID(t.ID); gerr == nil {
			counts.existing++
			continue
		}
		tk := &task.Task{
			ID:            t.ID,
			Name:          t.Name,
			Description:   t.Description,
			ProjectDir:    t.ProjectDir,
			State:         seedTaskState(t.State),
			CreatedAt:     parseSeedTime(t.CreatedAt, now),
			UpdatedAt:     parseSeedTime(t.UpdatedAt, now),
			TotalJobs:     t.TotalJobs,
			CompletedJobs: t.CompletedJobs,
			FailedJobs:    t.FailedJobs,
			GoalID:        t.GoalID,
			AssignedAgent: t.AgentID,
			TokenUsage:    t.TokenUsage,
		}
		if cerr := st.Create(tk); cerr != nil {
			return counts, fmt.Errorf("seed task %s: %w", t.ID, cerr)
		}
		for _, sid := range t.LinkedSessions {
			if lerr := st.LinkSession(t.ID, sid); lerr != nil {
				return counts, fmt.Errorf("link task %s session %s: %w", t.ID, sid, lerr)
			}
		}
		for _, s := range ds.TaskSteps[t.ID] {
			step := &task.TaskStep{
				ID:          s.ID,
				TaskID:      t.ID,
				Description: s.Name,
				Sequence:    s.Sequence,
				State:       seedStepState(s.State),
				AgentID:     s.AgentID,
				Result:      s.Output,
				TokenUsage:  s.TokenUsage,
			}
			if cerr := st.StepStore().Create(step); cerr != nil {
				return counts, fmt.Errorf("seed step %s: %w", s.ID, cerr)
			}
		}
		counts.created++
	}
	return counts, nil
}

// seedTaskState maps the dataset's task state vocabulary onto the store's
// TaskState enum. in_progress is the dataset's running state; the store calls
// it executing.
func seedTaskState(raw string) task.TaskState {
	switch raw {
	case "in_progress", "executing":
		return task.StateExecuting
	case "completed":
		return task.StateCompleted
	case "failed":
		return task.StateFailed
	case "pending":
		return task.StatePending
	case "planning":
		return task.StatePlanning
	case "awaiting_approval":
		return task.StateAwaitingApproval
	case "blocked":
		return task.StateBlocked
	case "testing":
		return task.StateTesting
	case "rejected":
		return task.StateRejected
	case "cancelled":
		return task.StateCancelled
	default:
		return task.StatePending
	}
}

// seedStepState maps the dataset step states onto the store's StepState enum.
func seedStepState(raw string) task.StepState {
	switch raw {
	case "completed":
		return task.StepCompleted
	case "running":
		return task.StepRunning
	case "pending":
		return task.StepPending
	case "ready":
		return task.StepReady
	case "scheduled":
		return task.StepScheduled
	case "reviewing":
		return task.StepReviewing
	case "approved":
		return task.StepApproved
	case "rejected":
		return task.StepRejected
	case "failed":
		return task.StepFailed
	case "skipped":
		return task.StepSkipped
	default:
		return task.StepPending
	}
}

// --- plans -------------------------------------------------------------------

func seedPlans(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	st, err := plan.NewSQLiteStore(filepath.Join(home, "plans.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open plans store: %w", err)
	}
	defer closeSeedStore(st, logger)

	now := time.Now().UTC()
	for i := range ds.Plans {
		p := ds.Plans[i]
		if _, gerr := st.GetPlan(ctx, p.ID); gerr == nil {
			counts.existing++
			continue
		}
		pl := &plan.Plan{
			ID:            p.ID,
			Title:         p.Title,
			FilePath:      filepath.Join("plans", p.ID+".md"),
			ProjectID:     p.ProjectID,
			State:         seedPlanState(p.State),
			CreatedAt:     parseSeedTime(p.CreatedAt, now),
			UpdatedAt:     parseSeedTime(p.UpdatedAt, now),
			TaskID:        p.TaskID,
			GoalID:        p.GoalID,
			SourceSession: p.SessionID,
		}
		if cerr := st.CreatePlan(ctx, pl); cerr != nil {
			return counts, fmt.Errorf("seed plan %s: %w", p.ID, cerr)
		}
		counts.created++
	}
	return counts, nil
}

// seedPlanState maps the dataset plan states onto the store's PlanState enum.
// in_progress is the dataset's running state; the store calls it executing.
func seedPlanState(raw string) plan.PlanState {
	switch raw {
	case "in_progress", "executing":
		return plan.StateExecuting
	case "planning":
		return plan.StatePlanning
	case "draft":
		return plan.StateDraft
	case "pending_approval":
		return plan.StatePendingApproval
	case "approved":
		return plan.StateApproved
	case "synthesizing":
		return plan.StateSynthesizing
	case "completed":
		return plan.StateCompleted
	case "confirmed":
		return plan.StateConfirmed
	case "cancelled":
		return plan.StateCancelled
	case "failed":
		return plan.StateFailed
	default:
		return plan.StateDraft
	}
}

// --- queue jobs --------------------------------------------------------------

func seedQueueJobs(_ context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	st, err := queue.NewStore(filepath.Join(home, "queue.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open queue store: %w", err)
	}
	defer closeSeedStore(st, logger)

	now := time.Now().UTC()
	for i := range ds.QueueJobs {
		j := ds.QueueJobs[i]
		if _, gerr := st.GetByID(j.ID); gerr == nil {
			counts.existing++
			continue
		}
		payload := j.Payload
		if len(payload) == 0 || !json.Valid(payload) {
			payload = json.RawMessage(`{}`)
		}
		created := parseSeedTime(j.CreatedAt, now)
		job := &queue.Job{
			ID:         j.ID,
			AgentID:    j.AgentID,
			Type:       queue.JobType(j.Type),
			Priority:   queue.PriorityNormal,
			State:      seedJobState(j.State),
			Payload:    payload,
			MaxRetries: 3,
			CreatedAt:  created,
			UpdatedAt:  created,
		}
		if ierr := st.Insert(job); ierr != nil {
			return counts, fmt.Errorf("seed queue job %s: %w", j.ID, ierr)
		}
		counts.created++
	}
	return counts, nil
}

// seedJobState maps the dataset job states onto the store's JobState enum.
func seedJobState(raw string) queue.JobState {
	switch raw {
	case "running", "processing":
		return queue.StateProcessing
	case "claimed":
		return queue.StateClaimed
	case "completed":
		return queue.StateCompleted
	case "failed":
		return queue.StateFailed
	case "dead":
		return queue.StateDead
	default:
		return queue.StatePending
	}
}

// --- scheduler jobs ----------------------------------------------------------

func seedSchedulerJobs(_ context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	st, err := scheduler.NewStore(home)
	if err != nil {
		return counts, fmt.Errorf("open scheduler store: %w", err)
	}
	now := time.Now().UTC()
	for i := range ds.SchedulerJobs {
		s := ds.SchedulerJobs[i]
		if _, ok := st.Get(s.ID); ok {
			counts.existing++
			continue
		}
		cfg := scheduler.JobConfig{
			ID:        s.ID,
			Name:      s.Name,
			Type:      scheduler.JobTypeReminder,
			Schedule:  s.Schedule,
			Enabled:   s.Enabled,
			CreatedAt: now,
			ReminderConfig: &scheduler.ReminderJobConfig{
				Message: "QA fixture reminder: " + s.Name,
			},
		}
		if verr := scheduler.ValidateJobConfig(cfg); verr != nil {
			return counts, fmt.Errorf("seed scheduler job %s: %w", s.ID, verr)
		}
		if aerr := st.Add(cfg); aerr != nil {
			return counts, fmt.Errorf("seed scheduler job %s: %w", s.ID, aerr)
		}
		counts.created++
	}
	return counts, nil
}

// --- memory facts ------------------------------------------------------------

func seedMemory(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	st, err := memory.NewFactStore(filepath.Join(home, "memory_facts.db"))
	if err != nil {
		return counts, fmt.Errorf("open memory fact store: %w", err)
	}
	defer closeSeedStore(st, logger)

	now := time.Now().UTC()
	// Far-future read shows every open fact so an existing seed row is
	// detected (the store has no Get-by-id).
	farFuture := now.AddDate(1000, 0, 0)
	active, aerr := st.GetActive(ctx, "", farFuture)
	if aerr != nil {
		return counts, fmt.Errorf("read active facts: %w", aerr)
	}
	present := make(map[string]bool, len(active))
	for i := range active {
		present[active[i].Key] = true
	}
	for i := range ds.Memory {
		m := ds.Memory[i]
		if present[m.ID] {
			counts.existing++
			continue
		}
		created := parseSeedTime(m.CreatedAt, now)
		fact := memory.MemoryFact{
			ID:        m.ID,
			Kind:      memory.FactPreference,
			Key:       m.ID,
			Value:     m.Content,
			ValidFrom: &created,
			UpdatedAt: created,
			Origin:    "user",
		}
		if uerr := st.Upsert(ctx, fact); uerr != nil {
			return counts, fmt.Errorf("seed memory fact %s: %w", m.ID, uerr)
		}
		counts.created++
	}
	return counts, nil
}

// --- agents (file-based AGENT.md definitions) --------------------------------

func seedAgents(_ context.Context, ds *seedDataset, home string, _ *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	for i := range ds.Agents {
		a := ds.Agents[i]
		dir := filepath.Join(home, "agents", a.ID)
		path := filepath.Join(dir, "AGENT.md")
		if _, err := os.Stat(path); err == nil {
			counts.existing++
			continue
		}
		content := fmt.Sprintf(
			"---\nid: %s\nname: %s\nrole: %s\ndescription: %s\nenabled: %t\n---\n\n%s\n",
			a.ID, a.Name, a.Role, a.Description, a.Enabled,
			"QA fixture agent definition seeded from mock_dataset.json.",
		)
		if _, perr := agents.ParseAgentText(content); perr != nil {
			return counts, fmt.Errorf("seed agent %s: generated AGENT.md does not parse: %w", a.ID, perr)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return counts, fmt.Errorf("seed agent %s: mkdir: %w", a.ID, err)
		}
		if werr := os.WriteFile(path, []byte(content), 0o644); werr != nil {
			return counts, fmt.Errorf("seed agent %s: write: %w", a.ID, werr)
		}
		counts.created++
	}
	return counts, nil
}

// --- skills (file-based SKILL.md definitions) --------------------------------

func seedSkills(_ context.Context, ds *seedDataset, home string, _ *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	for i := range ds.Skills {
		sk := ds.Skills[i]
		dir := filepath.Join(home, "skills", sk.Slug)
		path := filepath.Join(dir, "SKILL.md")
		if _, err := os.Stat(path); err == nil {
			counts.existing++
			continue
		}
		content := fmt.Sprintf(
			"---\nname: %s\ndescription: %s\n---\n\nQA fixture skill seeded from mock_dataset.json (%s).\n",
			sk.Name, sk.Description, sk.Category,
		)
		if _, perr := skills.ParseSkillText(content); perr != nil {
			return counts, fmt.Errorf("seed skill %s: generated SKILL.md does not parse: %w", sk.Slug, perr)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return counts, fmt.Errorf("seed skill %s: mkdir: %w", sk.Slug, err)
		}
		if werr := os.WriteFile(path, []byte(content), 0o644); werr != nil {
			return counts, fmt.Errorf("seed skill %s: write: %w", sk.Slug, werr)
		}
		counts.created++
	}
	return counts, nil
}

// --- sessions (meept-session-v1 import with binding validation) --------------

// seedImportBindings adapts the home's project/bot/goal stores onto the
// session import validation seam (session.ImportBindings). It mirrors the
// daemon's wiring (internal/daemon/components_surfaces.go).
type seedImportBindings struct {
	projects *project.Store
	bots     *bot.Store
	goals    *employee.GoalStore
}

func (b *seedImportBindings) ProjectExists(ctx context.Context, id string) (bool, error) {
	if b == nil || b.projects == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	if _, err := b.projects.GetProject(ctx, id); err != nil {
		return false, nil
	}
	return true, nil
}

func (b *seedImportBindings) BindRoots(ctx context.Context, projectID string) ([]string, error) {
	if b == nil || b.projects == nil {
		return nil, session.ErrImportBindingsUnavailable
	}
	if projectID != "" {
		p, err := b.projects.GetProject(ctx, projectID)
		if err != nil || p == nil {
			return nil, nil
		}
		return seedProjectRoots(p), nil
	}
	list, err := b.projects.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	roots := make([]string, 0, len(list)*2)
	for _, p := range list {
		roots = append(roots, seedProjectRoots(p)...)
	}
	return roots, nil
}

func (b *seedImportBindings) WorktreeExists(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}

func (b *seedImportBindings) OwnerExists(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (b *seedImportBindings) EmployeeExists(ctx context.Context, id string) (bool, error) {
	if b == nil || b.bots == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	if _, err := b.bots.Get(ctx, id); err != nil {
		return false, nil
	}
	return true, nil
}

func (b *seedImportBindings) GoalExists(ctx context.Context, id string) (bool, error) {
	if b == nil || b.goals == nil {
		return false, session.ErrImportBindingsUnavailable
	}
	if _, err := b.goals.Get(ctx, id); err != nil {
		return false, nil
	}
	return true, nil
}

// seedProjectRoots returns the absolute directories an imported session bound
// to p may point inside.
func seedProjectRoots(p *project.Project) []string {
	if p == nil {
		return nil
	}
	roots := make([]string, 0, 2)
	if p.LocalPath != "" {
		roots = append(roots, p.LocalPath)
	}
	if p.GitRoot != "" && p.GitRoot != p.LocalPath {
		roots = append(roots, p.GitRoot)
	}
	return roots
}

func seedSessions(ctx context.Context, ds *seedDataset, home string, logger *slog.Logger) (seedCounts, error) {
	var counts seedCounts
	store, err := session.NewSQLiteStore(filepath.Join(home, "sessions.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open sessions store: %w", err)
	}
	defer closeSeedStore(store, logger)

	projStore, err := project.NewStore(filepath.Join(home, "projects.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open projects store: %w", err)
	}
	defer closeSeedStore(projStore, logger)

	botStore, err := bot.NewStore(filepath.Join(home, "bots.db"))
	if err != nil {
		return counts, fmt.Errorf("open bot store: %w", err)
	}
	defer closeSeedStore(botStore, logger)

	goalStore, err := employee.NewGoalStore(filepath.Join(home, "employees", "goals.db"), logger)
	if err != nil {
		return counts, fmt.Errorf("open goal store: %w", err)
	}
	defer closeSeedStore(goalStore, logger)

	store.SetImportBindings(&seedImportBindings{projects: projStore, bots: botStore, goals: goalStore})

	now := time.Now().UTC()
	for i := range ds.Sessions {
		s := ds.Sessions[i]
		data, berr := buildSeedSessionDocument(s, ds.MessageTemplates, now)
		if berr != nil {
			return counts, fmt.Errorf("build session %s: %w", s.ID, berr)
		}
		res, ierr := store.ImportSession(ctx, data, session.ImportPolicyNew)
		if ierr != nil {
			return counts, fmt.Errorf("import session %s: %w", s.ID, ierr)
		}
		if res.Skipped {
			counts.existing++
			continue
		}
		counts.created++
	}
	return counts, nil
}

// buildSeedSessionDocument converts one dataset session into a
// meept-session-v1 JSON document (the store_export.go shape).
func buildSeedSessionDocument(s seedSession, templates []seedMessageTemplate, now time.Time) ([]byte, error) {
	messages := buildSeedMessages(s, templates, now)
	leaf := s.LeafMessageID
	if leaf != nil {
		found := false
		for i := range messages {
			if messages[i].ID == *leaf {
				found = true
				break
			}
		}
		if !found {
			leaf = nil
		}
	}
	sess := &session.Session{
		ID:             s.ID,
		Name:           s.Name,
		Description:    s.Description,
		ConversationID: s.ConversationID,
		CreatedAt:      parseSeedTime(s.CreatedAt, now),
		LastActivity:   parseSeedTime(s.LastActivity, now),
		Archived:       s.Archived,
		ProjectID:      s.ProjectID,
		ProjectPath:    s.ProjectPath,
		EmployeeID:     s.EmployeeID,
		Origin:         s.Origin,
		LeafMessageID:  leaf,
	}
	doc := session.ExportDocument{
		SchemaVersion: seedImportDocVersion,
		Format:        seedImportDocFormat,
		ExportedAt:    now.Format(time.RFC3339),
		Session:       sess,
		Messages:      messages,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode document: %w", err)
	}
	return b, nil
}

// buildSeedMessages materializes the session message list: explicit
// dataset messages when present, else message_count/generate_messages rows
// generated by cycling message_templates (the mock daemon's own rule).
func buildSeedMessages(s seedSession, templates []seedMessageTemplate, now time.Time) []session.ExportMessage {
	out := make([]session.ExportMessage, 0, len(s.Messages))
	var prev *int64

	if len(s.Messages) > 0 {
		for i := range s.Messages {
			m := s.Messages[i]
			id := m.ID
			if id == 0 {
				id = int64(i + 1)
			}
			em := session.ExportMessage{
				ID:        id,
				SessionID: s.ID,
				ParentID:  prev,
				Role:      m.Role,
				Content:   m.Content,
				Timestamp: parseSeedTime(m.Timestamp, now),
				EntryType: session.KeyMessage,
				BranchID:  "main",
			}
			for j, tc := range m.ToolCalls {
				em.ToolCalls = append(em.ToolCalls, session.ExportToolCall{
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Arguments:  tc.ArgsSummary,
					Result:     tc.ResultSummary,
					Seq:        j,
				})
			}
			out = append(out, em)
			pid := id
			prev = &pid
		}
		return out
	}

	count := s.GenerateMessages
	if count == 0 {
		count = s.MessageCount
	}
	if count <= 0 || len(templates) == 0 {
		return out
	}
	base := parseSeedTime(s.CreatedAt, now)
	agentID := ""
	if len(s.Agents) > 0 {
		agentID = s.Agents[0]
	}
	for i := 1; i <= count; i++ {
		tpl := templates[(i-1)%len(templates)]
		em := session.ExportMessage{
			ID:        int64(i),
			SessionID: s.ID,
			ParentID:  prev,
			Role:      tpl.Role,
			Content:   tpl.Content,
			Timestamp: base.Add(time.Duration(i) * 30 * time.Second),
			EntryType: session.KeyMessage,
			BranchID:  "main",
			AgentID:   agentID,
		}
		out = append(out, em)
		pid := int64(i)
		prev = &pid
	}
	return out
}
