package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// taskGetConnectDaemon is the task get command's dial seam for tests (same
// pattern as sessionListConnectDaemon): tests swap it to a fake client and
// restore it on cleanup, so the RunE body executes end-to-end without a
// daemon.
var taskGetConnectDaemon = connectDaemon

func newTaskCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "task",
		Short: "Manage background tasks",
		Long: `Manage background tasks for multi-agent orchestration.

Tasks are units of work that can spawn multiple jobs. They have their own
isolated workspace, git tracking, and memvid zone.

Examples:
  meept task list                    # List all tasks
  meept task create "API refactor"   # Create a new task
  meept task get <task-id>           # Get task details
  meept task delete <task-id>        # Delete a task`,
	}

	cmd.AddCommand(newTaskListCmd())
	cmd.AddCommand(newTaskCreateCmd())
	cmd.AddCommand(newTaskGetCmd())
	cmd.AddCommand(newTaskDeleteCmd())
	cmd.AddCommand(newTaskApproveCmd())
	cmd.AddCommand(newTaskRejectCmd())
	cmd.AddCommand(newTaskLinkCmd())
	cmd.AddCommand(newTaskUnlinkCmd())

	return cmd
}

// newTaskApproveCmd resumes a task paused at the approval gate: it persists
// the pending steps and schedules them (StrategicPlanner.ApprovePlan).
func newTaskApproveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "approve <task-id>",
		Short: "approve a plan awaiting approval (persist + schedule its steps)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			if err := client.ApproveTask(taskID); err != nil {
				return fmt.Errorf("failed to approve task: %w", err)
			}

			fmt.Printf("Approved task: %s\n", taskID)
			return nil
		},
	}
}

// newTaskRejectCmd cancels a task awaiting approval.
func newTaskRejectCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "reject <task-id>",
		Short: "reject (cancel) a task awaiting approval",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			if err := client.RejectTask(taskID, reason); err != nil {
				return fmt.Errorf("failed to reject task: %w", err)
			}

			fmt.Printf("Rejected task: %s\n", taskID)
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the plan is rejected")
	return cmd
}

func newTaskListCmd() *cobra.Command {
	var state string
	var limit int

	cmd := &cobra.Command{
		Use:   cmdList,
		Short: "List tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			resp, err := client.ListTasks(state, limit)
			if err != nil {
				return fmt.Errorf("failed to list tasks: %w", err)
			}

			if len(resp.Tasks) == 0 {
				fmt.Println("No tasks found")
				return nil
			}

			// Print header
			fmt.Printf("%-40s %-15s %-10s %-10s %-20s\n", "ID", "NAME", "STATE", "PROGRESS", "UPDATED")
			fmt.Printf("%-40s %-15s %-10s %-10s %-20s\n", strings.Repeat("-", 40), strings.Repeat("-", 15), strings.Repeat("-", 10), strings.Repeat("-", 10), strings.Repeat("-", 20))

			for _, task := range resp.Tasks {
				name := task.Name
				if len(name) > 15 {
					name = name[:12] + "..."
				}

				progress := fmt.Sprintf("%.0f%%", task.Progress())
				if task.TotalJobs > 0 {
					progress = fmt.Sprintf("%d/%d", task.CompletedJobs, task.TotalJobs)
				}

				updated := task.UpdatedAt
				if len(updated) > 20 {
					updated = updated[:20]
				}

				fmt.Printf("%-40s %-15s %-10s %-10s %-20s\n", task.ID, name, task.State, progress, updated)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&state, "state", "", "Filter by state (pending, executing, completed, etc.)")
	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "Maximum number of tasks to return")

	return cmd
}

func newTaskCreateCmd() *cobra.Command {
	var description string

	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			task, err := client.CreateTask(name, description)
			if err != nil {
				return fmt.Errorf("failed to create task: %w", err)
			}

			fmt.Printf("Created task: %s\n", task.ID)
			fmt.Printf("Name: %s\n", task.Name)
			if task.Description != "" {
				fmt.Printf("Description: %s\n", task.Description)
			}
			fmt.Printf("State: %s\n", task.State)

			return nil
		},
	}

	cmd.Flags().StringVarP(&description, "description", "d", "", "Task description")

	return cmd
}

// taskEvidenceMaxValueChars bounds long strings (evidence values/subjects,
// claims, reasons) in the HUMAN render; --json always carries the full data.
const taskEvidenceMaxValueChars = 200

// taskEvidenceRow is one persisted models.Evidence row as it appears on the
// task get wire.
type taskEvidenceRow struct {
	Type      string `json:"type"`
	Subject   string `json:"subject"`
	Value     string `json:"value"`
	Timestamp string `json:"timestamp"`
	Source    string `json:"source"`
}

// taskEvidenceStep is one task step row on the wire (contract C-F3): evidence,
// claims, review verdict/reason/at, validation state, and the
// unreviewed/review_waived markers persisted on internal/task.TaskStep.
type taskEvidenceStep struct {
	ID              string            `json:"id"`
	TaskID          string            `json:"task_id"`
	Description     string            `json:"description"`
	State           string            `json:"state"`
	Sequence        int               `json:"sequence"`
	Result          string            `json:"result"`
	Evidence        []taskEvidenceRow `json:"evidence"`
	Claims          []string          `json:"claims"`
	Validated       bool              `json:"validated"`
	ValidationError string            `json:"validation_error"`
	ReviewVerdict   string            `json:"review_verdict"`
	ReviewReason    string            `json:"review_reason"`
	ReviewAt        string            `json:"review_at"`
	Unreviewed      bool              `json:"unreviewed"`
	ReviewWaived    bool              `json:"review_waived"`
}

// taskEvidenceTask is the task get payload the CLI renders: the bare task
// fields plus its step rows.
type taskEvidenceTask struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Description    string             `json:"description"`
	ProjectDir     string             `json:"project_dir"`
	WorkspaceDir   string             `json:"workspace_dir"`
	State          string             `json:"state"`
	GitRepo        string             `json:"git_repo"`
	MemvidZone     string             `json:"memvid_zone"`
	TotalJobs      int                `json:"total_jobs"`
	CompletedJobs  int                `json:"completed_jobs"`
	FailedJobs     int                `json:"failed_jobs"`
	LinkedSessions []string           `json:"linked_sessions"`
	CreatedAt      string             `json:"created_at"`
	UpdatedAt      string             `json:"updated_at"`
	Steps          []taskEvidenceStep `json:"steps"`
	// StepsError is task.get's explicit step-listing failure marker (G-04 /
	// R3-07) so a degraded listing is not rendered as an empty step list.
	StepsError string `json:"steps_error"`
}

func newTaskGetCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "get <task-id>",
		Short: "Get task details",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]

			client, err := taskGetConnectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			// task.get now carries the task's step rows (evidence/claims/
			// review/validation state), which the typed GetTask decode into
			// types.Task cannot represent — read the raw wire payload.
			raw, err := client.Call("task.get", map[string]string{"id": taskID})
			if err != nil {
				return fmt.Errorf("failed to get task: %w", err)
			}

			// Surface an RPC error payload ({error: "..."}) like other
			// raw-call commands do.
			var errProbe struct {
				Error string `json:"error"`
			}
			if uerr := json.Unmarshal(raw, &errProbe); uerr == nil && errProbe.Error != "" {
				return fmt.Errorf("%s", errProbe.Error)
			}

			if outputJSON {
				var pretty bytes.Buffer
				if ierr := json.Indent(&pretty, raw, "", "  "); ierr != nil {
					return fmt.Errorf("failed to format task JSON: %w", ierr)
				}
				fmt.Println(pretty.String())
				return nil
			}

			var task taskEvidenceTask
			if uerr := json.Unmarshal(raw, &task); uerr != nil {
				return fmt.Errorf("failed to parse task: %w", uerr)
			}
			// Accept a {task: {...}} envelope as well as the flat task.
			if task.ID == "" {
				var env struct {
					Task *taskEvidenceTask `json:"task"`
				}
				if uerr := json.Unmarshal(raw, &env); uerr == nil && env.Task != nil {
					task = *env.Task
				}
			}

			fmt.Printf("ID:          %s\n", task.ID)
			fmt.Printf("Name:        %s\n", task.Name)
			fmt.Printf("State:       %s\n", task.State)
			if task.Description != "" {
				fmt.Printf("Description: %s\n", task.Description)
			}
			if task.ProjectDir != "" {
				fmt.Printf("Project:     %s\n", task.ProjectDir)
			}
			if task.WorkspaceDir != "" {
				fmt.Printf("Workspace:   %s\n", task.WorkspaceDir)
			}
			if task.GitRepo != "" {
				fmt.Printf("Git:         %s\n", task.GitRepo)
			}
			if task.MemvidZone != "" {
				fmt.Printf("Memvid:      %s\n", task.MemvidZone)
			}
			fmt.Printf("Jobs:        %d/%d completed, %d failed\n", task.CompletedJobs, task.TotalJobs, task.FailedJobs)
			progress := 0.0
			if task.TotalJobs > 0 {
				progress = float64(task.CompletedJobs) / float64(task.TotalJobs) * 100
			}
			fmt.Printf("Progress:    %.0f%%\n", progress)
			if len(task.LinkedSessions) > 0 {
				fmt.Printf("Sessions:    %s\n", strings.Join(task.LinkedSessions, ", "))
			}
			fmt.Printf("Created:     %s\n", task.CreatedAt)
			fmt.Printf("Updated:     %s\n", task.UpdatedAt)

			if len(task.Steps) > 0 {
				fmt.Println("Steps:")
				for _, step := range task.Steps {
					printTaskEvidenceStep(step)
				}
			}
			if task.StepsError != "" {
				fmt.Printf("steps unavailable: %s\n", task.StepsError)
			}
			if reason := taskStrictCompletionBlockReason(task.Steps); reason != "" {
				fmt.Printf("Block reason (strict completion): %s\n", reason)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON (full, untruncated data)")

	return cmd
}

// printTaskEvidenceStep renders one step's evidence summary, claims,
// verdict/reason, validation state, and unreviewed/waived markers.
func printTaskEvidenceStep(step taskEvidenceStep) {
	header := fmt.Sprintf("  [%d] %s", step.Sequence, step.ID)
	if step.State != "" {
		header += "  state=" + step.State
	}
	if step.Unreviewed {
		header += "  unreviewed"
	}
	if step.ReviewWaived {
		header += "  waived"
	}
	fmt.Println(header)
	if d := strings.TrimSpace(step.Description); d != "" {
		fmt.Printf("    description: %s\n", taskEvidenceTruncate(d))
	}
	if step.ReviewVerdict != "" {
		fmt.Printf("    review verdict: %s\n", step.ReviewVerdict)
	}
	if step.ReviewReason != "" {
		fmt.Printf("    review reason: %s\n", taskEvidenceTruncate(step.ReviewReason))
	}
	if step.ReviewAt != "" {
		fmt.Printf("    reviewed at: %s\n", step.ReviewAt)
	}
	if step.Validated {
		fmt.Println("    validated: yes")
	} else if step.ValidationError != "" {
		fmt.Println("    validated: no")
	}
	if step.ValidationError != "" {
		fmt.Printf("    validation error: %s\n", taskEvidenceTruncate(step.ValidationError))
	}
	if len(step.Claims) > 0 {
		fmt.Println("    claims:")
		for _, claim := range step.Claims {
			fmt.Printf("      - %s\n", taskEvidenceTruncate(claim))
		}
	}
	if len(step.Evidence) > 0 {
		fmt.Println("    evidence:")
		for _, ev := range step.Evidence {
			fmt.Printf("      - type=%s subject=%s value=%s source=%s at=%s\n",
				taskEvidenceTruncate(ev.Type),
				taskEvidenceTruncate(ev.Subject),
				taskEvidenceTruncate(ev.Value),
				taskEvidenceTruncate(ev.Source),
				ev.Timestamp)
		}
	} else {
		fmt.Println("    evidence: none")
	}
}

// taskEvidenceTruncate bounds long strings for the human render (--json keeps
// the full data).
func taskEvidenceTruncate(s string) string {
	flat := strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	r := []rune(flat)
	if len(r) <= taskEvidenceMaxValueChars {
		return flat
	}
	return string(r[:taskEvidenceMaxValueChars]) + "..."
}

// taskStrictCompletionBlockReason mirrors TacticalScheduler.strictCompletionBlock
// (HI-1 D1/D2) for DISPLAY ONLY — it never gates anything. D1: a
// successfully-terminal step stamped Unreviewed with zero meaningful evidence
// rows (a waived, evidence-less step still blocks — ReviewWaived is an audit
// stamp only). D2: a step terminalized as needs_info.
func taskStrictCompletionBlockReason(steps []taskEvidenceStep) string {
	for _, s := range steps {
		if s.State == "needs_info" {
			return fmt.Sprintf("step %s awaits human input (needs_info)", s.ID)
		}
		if s.Unreviewed && (s.State == "completed" || s.State == "approved") && !taskStepEvidencePresent(s.Evidence) {
			return fmt.Sprintf("step %s terminalized without review and carries no evidence rows", s.ID)
		}
	}
	return ""
}

// taskStepEvidencePresent mirrors the structural zero-value rule
// (hasMeaningfulEvidence): a row with empty type, subject AND value is not
// evidence.
func taskStepEvidencePresent(rows []taskEvidenceRow) bool {
	for _, e := range rows {
		if e.Type != "" || e.Subject != "" || e.Value != "" {
			return true
		}
	}
	return false
}

func newTaskDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <task-id>",
		Short: "Delete a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			if err := client.DeleteTask(taskID); err != nil {
				return fmt.Errorf("failed to delete task: %w", err)
			}

			fmt.Printf("Deleted task: %s\n", taskID)
			return nil
		},
	}
}

func newTaskLinkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "link <task-id> <session-id>",
		Short: "Link a session to a task",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]
			sessionID := args[1]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			if err := client.LinkTaskSession(taskID, sessionID); err != nil {
				return fmt.Errorf("failed to link session: %w", err)
			}

			fmt.Printf("Linked session %s to task %s\n", sessionID, taskID)
			return nil
		},
	}
}

func newTaskUnlinkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unlink <task-id> <session-id>",
		Short: "Remove a session link from a task",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			taskID := args[0]
			sessionID := args[1]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			if err := client.UnlinkTaskSession(taskID, sessionID); err != nil {
				return fmt.Errorf("failed to unlink session: %w", err)
			}

			fmt.Printf("Unlinked session %s from task %s\n", sessionID, taskID)
			return nil
		},
	}
}
