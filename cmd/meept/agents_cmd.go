package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/employeemd"
	"github.com/spf13/cobra"
)

// Gate type values for the --gate-type flag (set-gate, goal-create).
// Mirrors gate.GateTypeCommand / gate.GateTypeApproval; kept as literals
// because the CLI is a separate binary surface that must not drag the
// employee/gate packages in.
const (
	gateTypeCommand  = "command"
	gateTypeApproval = "approval"
)

// agentsLong is the long help for the agents command. It explains the
// employee/constitution model and links to the docs.
const agentsLong = `Manage AI employees: persistent agents bounded by a constitution.

An employee is a long-running agent with an explicit constitution that
defines its role, goals, constraints, and escalation policy. Employees
operate in one of three tiers (1=autonomous, 2=plan-signoff, 3=approval
required) and are continuously audited for constitution drift.

This command is NOT the dispatcher agent roster. Specs in config/agents/
and ~/.meept/agents/*/AGENT.md are loaded by the AgentRegistry for chat
routing. Employees live in the bot/employee sqlite store (~/.meept/bots/).

The constitution is the source of truth: every lifecycle operation
(create, update, amend, delete) validates against it. Amendments route
through the Plan signoff workflow before taking effect.

Examples:
  meept agents list                              # all employees, status, tier, drift
  meept agents show <id>                         # full definition
  meept agents create definition.json            # validates constitution
  meept agents amend <id> --field=constraints.risk_ceiling high
  meept agents goals --employee=researcher       # list goals with health
  meept agents audit <id> --since=24h            # recent audit findings
  meept agents export <id> employee.md             # share as markdown

See: docs/workflows/employees.md
`

// ---------------------------------------------------------------------------
// root: meept agents
// ---------------------------------------------------------------------------

func newAgentsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "agents",
		Short: "manage ai employees",
		Long:  agentsLong,
	}

	cmd.AddCommand(newAgentsListCmd())
	cmd.AddCommand(newAgentsShowCmd())
	cmd.AddCommand(newAgentsCreateCmd())
	cmd.AddCommand(newAgentsValidateCmd())
	cmd.AddCommand(newAgentsUpdateCmd())
	cmd.AddCommand(newAgentsDeleteCmd())
	cmd.AddCommand(newAgentsPauseCmd())
	cmd.AddCommand(newAgentsResumeCmd())
	cmd.AddCommand(newAgentsTriggerCmd())
	cmd.AddCommand(newAgentsSteerCmd())
	cmd.AddCommand(newAgentsAmendCmd())
	cmd.AddCommand(newAgentsMigrateCmd())
	cmd.AddCommand(newAgentsGoalsCmd())
	cmd.AddCommand(newAgentsGoalCmd())
	cmd.AddCommand(newAgentsGoalCreateCmd())
	cmd.AddCommand(newAgentsSetGateCmd())
	cmd.AddCommand(newAgentsAuditCmd())
	cmd.AddCommand(newAgentsChildrenCmd())
	cmd.AddCommand(newAgentsExportCmd())

	return cmd
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// rpcError extracts an "error" string from an RPC result map. Returns empty
// string if absent.
func rpcError(m map[string]any) string {
	if errMsg, ok := m["error"].(string); ok {
		return errMsg
	}
	return ""
}

// confirmDelete prompts the user to confirm a destructive action unless force
// is set. Returns true if the action should proceed.
func confirmDelete(reader *bufio.Reader, label, id string, force bool) bool {
	if force {
		return true
	}
	fmt.Printf("delete %s %s? this cannot be undone. [y/N] ", label, id)
	line, _ := reader.ReadString('\n')
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes"
}

// severityColor renders a severity string with lipgloss coloring.
// critical=red, warning=yellow, info=white, unknown=white.
func severityColor(sev string) string {
	switch strings.ToLower(sev) {
	case "critical", "high", "error":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render(sev)
	case "warning", "medium":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Render(sev)
	case "info", "low":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("7")).Render(sev)
	default:
		return sev
	}
}

// healthColor renders a health string with lipgloss coloring.
// green, yellow, red.
func healthColor(h string) string {
	switch strings.ToLower(h) {
	case "green":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Render(h)
	case "yellow":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Render(h)
	case "red":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render(h)
	default:
		return h
	}
}

// truncateID truncates long IDs for table display.
func truncateID(id string) string {
	if len(id) > 40 {
		return id[:37] + "..."
	}
	return id
}

// goalStateLabel maps the GoalState integer (as it serializes from the Goal
// struct's json:"state") onto its stable string label. Returns "" for a
// value it cannot interpret so callers can fall back.
func goalStateLabel(v any) string {
	switch n := v.(type) {
	case float64:
		return goalStateFromInt(int(n))
	case int:
		return goalStateFromInt(n)
	case string:
		switch n {
		case "active", "paused", "retired", "blocked":
			return n
		}
	}
	return ""
}

func goalStateFromInt(s int) string {
	switch s {
	case 0:
		return "active"
	case 1:
		return "paused"
	case 2:
		return "retired"
	case 3:
		return "blocked"
	default:
		return ""
	}
}

// getIntOr reads an integer field that may arrive as float64 (JSON number).
// Returns 0 when absent or not numeric.
func getIntOr(m map[string]any, key string) int {
	switch n := m[key].(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	default:
		return 0
	}
}

// stateColor renders a goal state label with state-appropriate coloring
// (blocked/red, paused/yellow, else neutral).
func stateColor(s string) string {
	switch strings.ToLower(s) {
	case "blocked":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Render(s)
	case "paused":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Render(s)
	case "retired":
		return lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(s)
	default:
		return s
	}
}

// readDefinitionFile reads a JSON5 employee definition file and unmarshals it
// into v. This supports the same JSON5 syntax (comments, trailing commas,
// unquoted keys) used everywhere else in the project. Falls back to raw JSON
// if hujson standardization fails so strict-JSON definitions still work.
func readDefinitionFile(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read definition file: %w", err)
	}
	if err := config.UnmarshalJSON5(data, v); err != nil {
		return fmt.Errorf("invalid JSON5 in definition file: %w", err)
	}
	return nil
}

// isMarkdownDef reports whether path denotes an EMPLOYEE.md definition.
func isMarkdownDef(path string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	return ext == "md" || ext == "markdown"
}

// readEmployeeDefinition reads a definition file into a map[string]any,
// dispatching on extension: markdown goes through employeemd.Parse, all
// other extensions (json5/json) go through readDefinitionFile.
func readEmployeeDefinition(path string) (map[string]any, error) {
	if isMarkdownDef(path) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read definition file: %w", err)
		}
		m, err := employeemd.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("invalid EMPLOYEE.md: %w", err)
		}
		return m, nil
	}
	var def map[string]any
	if err := readDefinitionFile(path, &def); err != nil {
		return nil, err
	}
	return def, nil
}

// ---------------------------------------------------------------------------
// agents list
// ---------------------------------------------------------------------------

func newAgentsListCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   cmdList,
		Short: "list all employees",
		Long: `List all registered AI employees with their ID, role, status,
tier, drift score, daily cost, and last invocation time.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.list", map[string]any{})
			if err != nil {
				return fmt.Errorf("failed to list agents: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			if outputJSON {
				output, err := json.MarshalIndent(resultMap, "", "  ")
				if err != nil {
					return fmt.Errorf("failed to marshal JSON: %w", err)
				}
				fmt.Println(string(output))
				return nil
			}

			agentsList, ok := resultMap["agents"].([]any)
			if !ok || len(agentsList) == 0 {
				fmt.Println("no agents found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tROLE\tSTATUS\tTIER\tDRIFT\tDAILY_COST\tLAST_INVOCATION")

			for _, a := range agentsList {
				agent, ok := a.(map[string]any)
				if !ok {
					continue
				}

				id := truncateID(getStringOr(agent, "id", ""))
				role := getStringOr(agent, "role", "")
				status := getStringOr(agent, "status", "")
				tier := getStringOr(agent, "tier", "")
				drift := getStringOr(agent, "drift_score", "")
				dailyCost := getStringOr(agent, "daily_cost", "")
				lastInv := getStringOr(agent, "last_invocation", "")

				if drift == "" {
					drift = getStringOr(agent, "drift", "0")
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					id, role, status, tier, drift, dailyCost, lastInv)
			}

			w.Flush()
			fmt.Printf("\ntotal: %d agents\n", len(agentsList))
			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "output as JSON")
	return cmd
}

// ---------------------------------------------------------------------------
// agents show
// ---------------------------------------------------------------------------

func newAgentsShowCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "show employee details",
		Long:  "Show full employee definition: constitution, state, goals, and recent findings.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.get", map[string]any{"id": agentID})
			if err != nil {
				return fmt.Errorf("failed to get agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			if outputJSON {
				output, err := json.MarshalIndent(resultMap, "", "  ")
				if err != nil {
					return fmt.Errorf("failed to marshal JSON: %w", err)
				}
				fmt.Println(string(output))
				return nil
			}

			// Render detail view.
			fmt.Printf("ID:          %s\n", getStringOr(resultMap, "id", ""))
			fmt.Printf("Role:        %s\n", getStringOr(resultMap, "role", ""))
			fmt.Printf("Status:      %s\n", getStringOr(resultMap, "status", ""))
			fmt.Printf("Tier:        %s\n", getStringOr(resultMap, "tier", ""))
			if drift := getStringOr(resultMap, "drift_score", ""); drift != "" {
				fmt.Printf("Drift:       %s\n", drift)
			}
			// acp executor reference (acp-employees phase 3 display
			// parity). Renders only when the employee declares one; the
			// line is fully lowercase per the repo UI convention (and
			// matching the lowercase `executor:` section that
			// renderExecutorSection prints for agent DEFINITIONS), with
			// the value column aligned to the Tier:/Drift: rows above.
			if execLine := employeeExecutorLine(resultMap); execLine != "" {
				fmt.Printf("executor:    %s\n", strings.TrimPrefix(execLine, "executor: "))
			}
			if cost := getStringOr(resultMap, "daily_cost", ""); cost != "" {
				fmt.Printf("Daily cost:  %s\n", cost)
			}
			if lastInv := getStringOr(resultMap, "last_invocation", ""); lastInv != "" {
				fmt.Printf("Last run:    %s\n", lastInv)
			}
			fmt.Printf("Created:     %s\n", getStringOr(resultMap, "created_at", ""))
			fmt.Printf("Updated:     %s\n", getStringOr(resultMap, "updated_at", ""))

			// Verification config.
			if verification, ok := resultMap["verification"].(map[string]any); ok {
				fmt.Println("\nVerification:")
				fmt.Printf("  enabled:       %v\n", verification["enabled"])
				model := getStringOr(verification, "model", "")
				if model == "" {
					model = "inherit"
				}
				fmt.Printf("  model:         %s\n", model)
				fmt.Printf("  auto_trigger:  %v\n", verification["auto_trigger"])
				fmt.Printf("  max_fix_loops: %v\n", verification["max_fix_loops"])
			}

			// Output-filter config (output-filters tree, leaf 04). The
			// section renders whenever the daemon returned the block;
			// values are lowercase per the repo UI convention.
			if outputFilters, ok := resultMap["output_filters"].(map[string]any); ok {
				fmt.Println(renderOutputFiltersSection(outputFilters))
			}

			// Executor binding (acp-employees dim 3A). Renders only when
			// the definition declares a non-empty executor; lowercase per
			// the repo UI convention.
			if section := renderExecutorSection(resultMap); section != "" {
				fmt.Println(section)
			}

			// Constitution summary.
			if constitution, ok := resultMap["constitution"].(map[string]any); ok {
				fmt.Println("\nConstitution:")
				if role := getStringOr(constitution, "role", ""); role != "" {
					fmt.Printf("  Role:          %s\n", role)
				}
				if desc := getStringOr(constitution, "description", ""); desc != "" {
					fmt.Printf("  Description:   %s\n", desc)
				}
				if constraints, ok := constitution["constraints"].([]any); ok {
					fmt.Printf("  Constraints:   %d rules\n", len(constraints))
				}
				if goals, ok := constitution["goals"].([]any); ok {
					fmt.Printf("  Goals:         %d declared\n", len(goals))
				}
				if esc := getStringOr(constitution, "escalates_to", ""); esc != "" {
					fmt.Printf("  Escalates to:  %s\n", esc)
				}
			}

			// Goals summary.
			if goals, ok := resultMap["goals"].([]any); ok && len(goals) > 0 {
				fmt.Printf("\nGoals (%d):\n", len(goals))
				for _, g := range goals {
					goal, ok := g.(map[string]any)
					if !ok {
						continue
					}
					gid := truncateID(getStringOr(goal, "id", ""))
					title := getStringOr(goal, "title", "")
					health := getStringOr(goal, "health", "")
					fmt.Printf("  %s  %s  [%s]\n", gid, title, healthColor(health))
				}
			}

			// Recent findings summary.
			if findings, ok := resultMap["findings"].([]any); ok && len(findings) > 0 {
				fmt.Printf("\nRecent findings (%d):\n", len(findings))
				for _, f := range findings {
					finding, ok := f.(map[string]any)
					if !ok {
						continue
					}
					fid := truncateID(getStringOr(finding, "id", ""))
					sev := getStringOr(finding, "severity", "")
					rule := getStringOr(finding, "rule", "")
					fmt.Printf("  %s  %s  %s\n", fid, severityColor(sev), rule)
				}
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "output as JSON")
	return cmd
}

// ---------------------------------------------------------------------------
// agents create
// ---------------------------------------------------------------------------

func newAgentsCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "create <definition.json>",
		Short: "create an employee from a definition file",
		Long: `Create a new AI employee from a definition file (.json5 or .md).

The definition must include a constitution block. The daemon validates
the constitution before creating the employee; creation is refused if
the constitution is missing or invalid. Run 'meept agents validate' on
the file first for offline pre-flight checks (no daemon needed).

Example definition:
  {
    "id": "ci-monitor",
    "name": "CI Monitor",
    "prompt": "You are the CI reliability engineer...",
    "triggers": [{"type": "cron", "value": "*/15 * * * *", "enabled": true}],
    "tools": ["web_fetch"],
    "constitution": {
      "purpose": "Keep CI green for main branch",
      "role": "CI Reliability Engineer",
      "autonomy_tier": "tier_2_propose",
      "escalates_to": ["user"],
      "constraints": {
        "risk_ceiling": "medium",
        "assessment_interval": "15m"
      }
    }
  }

Note: autonomy_tier is the string form ("tier_2_propose"), never numeric.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defPath := args[0]

			def, err := readEmployeeDefinition(defPath)
			if err != nil {
				return err
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.create", def)
			if err != nil {
				return fmt.Errorf("failed to create agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			agentID := getStringOr(resultMap, "id", "unknown")
			role := getStringOr(resultMap, "role", "")
			fmt.Printf("created agent: %s (%s)\n", role, agentID)
			return nil
		},
	}
}

// ---------------------------------------------------------------------------
// agents update
// ---------------------------------------------------------------------------

func newAgentsUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "update <id> <definition.json>",
		Short: "update non-constitution employee fields",
		Long: `Update an existing AI employee's NON-CONSTITUTION fields from a JSON
definition file.

The update command modifies fields like triggers, model, prompt, tools,
and enabled status. Constitution changes (purpose, charter, constraints,
frozen fields, escalates_to, etc.) are REJECTED here — use
` + "`meept agents amend`" + ` to propose constitution amendments through
the plan signoff workflow.

The definition replaces the employee's non-constitution configuration.
If the definition includes a constitution block, the update fails with a
message directing you to the amend command.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]
			defPath := args[1]

			def, err := readEmployeeDefinition(defPath)
			if err != nil {
				return err
			}

			def["id"] = agentID

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.update", def)
			if err != nil {
				return fmt.Errorf("failed to update agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("updated agent: %s\n", agentID)
			return nil
		},
	}
}

// ---------------------------------------------------------------------------
// agents delete
// ---------------------------------------------------------------------------

func newAgentsDeleteCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "delete an employee",
		Long:  "Permanently delete an AI employee. stops the employee and removes its definition.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]

			reader := bufio.NewReader(os.Stdin)
			if !confirmDelete(reader, "agent", agentID, force) {
				fmt.Println("cancelled.")
				return nil
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.delete", map[string]any{"id": agentID})
			if err != nil {
				return fmt.Errorf("failed to delete agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("deleted agent: %s\n", agentID)
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "skip confirmation")
	return cmd
}

// ---------------------------------------------------------------------------
// agents pause
// ---------------------------------------------------------------------------

func newAgentsPauseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pause <id>",
		Short: "pause an employee",
		Long:  "Pause an AI employee. the employee stops executing until resumed.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.pause", map[string]any{"id": agentID})
			if err != nil {
				return fmt.Errorf("failed to pause agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("paused agent: %s\n", agentID)
			return nil
		},
	}
}

// ---------------------------------------------------------------------------
// agents resume
// ---------------------------------------------------------------------------

func newAgentsResumeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resume <id>",
		Short: "resume a paused employee",
		Long:  "Resume a paused AI employee. this is the only un-pause path.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.resume", map[string]any{"id": agentID})
			if err != nil {
				return fmt.Errorf("failed to resume agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("resumed agent: %s\n", agentID)
			return nil
		},
	}
}

// ---------------------------------------------------------------------------
// agents steer
// ---------------------------------------------------------------------------

// newAgentsSteerCmd builds `meept agents steer <id> <content...>` (leaf 04,
// contract C5): deliver user steering to the employee's running goal-loop
// episode. Steering a quiet employee is a no-op, not an error.
func newAgentsSteerCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "steer <id> <content...>",
		Short: "steer a running employee episode",
		Long: `Deliver steering to an AI employee's running goal-loop episode.

The steering text re-enters the employee's episode (assess) as a
source=steer trigger, so a running or parked episode re-routes around the
user's direction. steering a quiet employee is a no-op, not an error.

Examples:
  meept agents steer researcher "focus on the flaky auth tests first"
  meept agents steer ci-monitor "skip the deploy checks tonight"`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]
			content := strings.Join(args[1:], " ")

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.steer", map[string]any{
				"employee_id": agentID,
				"content":     content,
			})
			if err != nil {
				return fmt.Errorf("failed to steer agent: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			queued, _ := resultMap["steer_queued"].(bool)
			if queued {
				fmt.Printf("steer queued\n")
			} else {
				fmt.Printf("employee idle (no-op)\n")
			}
			return nil
		},
	}
}

// ---------------------------------------------------------------------------
// agents amend
// ---------------------------------------------------------------------------

func newAgentsAmendCmd() *cobra.Command {
	var field string
	var reason string

	cmd := &cobra.Command{
		Use:   "amend <id> --field=<key> <value>",
		Short: "propose a constitution amendment",
		Long: `Propose an amendment to an employee's CONSTITUTION.

The amendment is routed through the Plan signoff workflow. The field
path supports dotted notation for nested keys (e.g.
--field=constraints.risk_ceiling high). This is the ONLY way to modify
constitution fields (purpose, charter, constraints, frozen fields, etc.).

Values that parse as JSON are sent decoded (arrays, objects, numbers,
bools); otherwise the raw string is sent. An optional --reason is
attached to the amendment request.

For non-constitution changes (triggers, model, prompt, tools), use
` + "`meept agents update`" + ` instead.

Examples:
  meept agents amend researcher --field=constraints.risk_ceiling high
  meept agents amend coder --field=escalates_to user
  meept agents amend coder --field=max_active_plans 42 --reason "workload"`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			agentID := args[0]
			value := args[1]

			if field == "" {
				return fmt.Errorf("--field is required")
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			payload, err := buildAmendPayload(agentID, field, value, reason)
			if err != nil {
				return err
			}
			rawResult, err := client.Call("agents.amend", payload)
			if err != nil {
				return fmt.Errorf("failed to propose amendment: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			planID := getStringOr(resultMap, "plan_id", "")
			fmt.Printf("amendment proposed for %s: %s = %s\n", agentID, field, value)
			if reason != "" {
				fmt.Printf("reason: %s\n", reason)
			}
			if planID != "" {
				fmt.Printf("plan id: %s (awaiting signoff)\n", planID)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&field, "field", "", "constitution field path (dotted, e.g. constraints.risk_ceiling)")
	cmd.Flags().StringVar(&reason, "reason", "", "why the amendment is being proposed (optional)")
	_ = cmd.MarkFlagRequired("field")
	return cmd
}

// buildAmendPayload constructs the agents.amend RPC payload (Contract C4):
// {"id": agentID, "fields": {field: value}} plus "reason" only when reason
// is non-empty — the shape internal/employee/handler.go amendRequest
// requires. Values that parse as JSON are sent decoded (arrays as []any,
// numbers as float64, objects as map[string]any, bools as bool); anything
// else is sent as the raw string.
func buildAmendPayload(agentID, field, value, reason string) (map[string]any, error) {
	if agentID == "" {
		return nil, fmt.Errorf("agent id is required")
	}
	if field == "" {
		return nil, fmt.Errorf("--field is required")
	}

	var parsed any = value
	if err := json.Unmarshal([]byte(value), &parsed); err != nil {
		// not JSON — send the raw string (Unmarshal may have written a
		// partial value on the error path; restore the literal).
		parsed = value
	}

	payload := map[string]any{
		"id":     agentID,
		"fields": map[string]any{field: parsed},
	}
	if reason != "" {
		payload["reason"] = reason
	}
	return payload, nil
}

// ---------------------------------------------------------------------------
// agents migrate
// ---------------------------------------------------------------------------

func newAgentsMigrateCmd() *cobra.Command {
	var applyID string
	var showID string
	var listOnly bool

	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "scan legacy bot definitions and propose constitutions",
		Long: `Scan ~/.meept/bots/*.json for legacy bot definitions and propose
AI employee constitutions for each.

Without flags, prints a table of all proposed constitutions.
  --list             Show all proposals (same as no flags, explicit).
  --show <bot-id>    Show a single proposal in detail (full constitution).
  --apply <bot-id>   Write the proposed constitution for the given bot ID.
  --apply (no arg)   Apply all proposals. Use --apply=* to apply all.

Examples:
  meept agents migrate                       # list all proposals
  meept agents migrate --list                 # same as above (explicit)
  meept agents migrate --show researcher      # view single proposal detail
  meept agents migrate --apply researcher     # apply one
  meept agents migrate --apply="*"            # apply all`,
		Args: cobra.MaximumNArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			// --show <id>: fetch all proposals, find the one, print in detail.
			if showID != "" {
				rawResult, err := client.Call("agents.migrate", map[string]any{})
				if err != nil {
					return fmt.Errorf("failed to run migration: %w", err)
				}
				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}
				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}
				proposals, ok := resultMap["proposals"].([]any)
				if !ok {
					return fmt.Errorf("no proposals returned")
				}
				for _, p := range proposals {
					prop, ok := p.(map[string]any)
					if !ok {
						continue
					}
					if getStringOr(prop, "bot_id", "") != showID {
						continue
					}
					// Print full detail.
					fmt.Printf("bot id:         %s\n", getStringOr(prop, "bot_id", ""))
					fmt.Printf("role:           %s\n", getStringOr(prop, "role", ""))
					fmt.Printf("proposed tier:  %s\n", getStringOr(prop, "proposed_tier", ""))
					fmt.Printf("source:         %s\n", getStringOr(prop, "source", ""))
					if goals, ok := prop["goals"].([]any); ok {
						fmt.Printf("goals (%d):\n", len(goals))
						for _, g := range goals {
							fmt.Printf("  - %v\n", g)
						}
					}
					if constraints, ok := prop["constraints"].([]any); ok {
						fmt.Printf("constraints (%d):\n", len(constraints))
						for _, c := range constraints {
							fmt.Printf("  - %v\n", c)
						}
					}
					if warnings, ok := prop["warnings"].([]any); ok && len(warnings) > 0 {
						fmt.Printf("warnings (%d):\n", len(warnings))
						for _, w := range warnings {
							fmt.Printf("  - %v\n", w)
						}
					}
					if constJSON, err := json.MarshalIndent(prop["constitution"], "", "  "); err == nil && len(constJSON) > 2 {
						fmt.Printf("\nproposed constitution:\n%s\n", constJSON)
					}
					fmt.Println("\nto apply: meept agents migrate --apply " + showID)
					return nil
				}
				return fmt.Errorf("no proposal found for bot id %q", showID)
			}

			// --apply <id>: apply for specific bot.
			if applyID != "" && applyID != "*" {
				rawResult, err := client.Call("agents.migrate", map[string]any{"apply": applyID})
				if err != nil {
					return fmt.Errorf("failed to run migration: %w", err)
				}
				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}
				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}
				path := getStringOr(resultMap, "path", "")
				fmt.Printf("constitution written for %s\n", applyID)
				if path != "" {
					fmt.Printf("file: %s\n", path)
				}
				return nil
			}

			// --apply=*: apply ALL proposals.
			if applyID == "*" {
				// First fetch all proposals (dry-run).
				rawResult, err := client.Call("agents.migrate", map[string]any{})
				if err != nil {
					return fmt.Errorf("failed to fetch proposals: %w", err)
				}
				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}
				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}
				proposals, ok := resultMap["proposals"].([]any)
				if !ok || len(proposals) == 0 {
					fmt.Println("no legacy bot definitions found to migrate.")
					return nil
				}
				applied := 0
				for _, p := range proposals {
					prop, ok := p.(map[string]any)
					if !ok {
						continue
					}
					botID := getStringOr(prop, "bot_id", "")
					if botID == "" {
						continue
					}
					applyRaw, err := client.Call("agents.migrate", map[string]any{"apply": botID})
					if err != nil {
						fmt.Fprintf(os.Stderr, "warning: failed to apply %s: %v\n", botID, err)
						continue
					}
					var applyResult map[string]any
					if err := json.Unmarshal(applyRaw, &applyResult); err != nil {
						fmt.Fprintf(os.Stderr, "warning: failed to parse result for %s: %v\n", botID, err)
						continue
					}
					if errMsg := rpcError(applyResult); errMsg != "" {
						fmt.Fprintf(os.Stderr, "warning: failed to apply %s: %s\n", botID, errMsg)
						continue
					}
					path := getStringOr(applyResult, "path", "")
					fmt.Printf("constitution written for %s\n", botID)
					if path != "" {
						fmt.Printf("  file: %s\n", path)
					}
					applied++
				}
				fmt.Printf("\napplied: %d of %d proposals\n", applied, len(proposals))
				return nil
			}

			// No flags or --list: dry-run scan for all.
			// --list is explicitly acknowledged; same code path as no-flags.
			_ = listOnly
			params := map[string]any{}
			rawResult, err := client.Call("agents.migrate", params)
			if err != nil {
				return fmt.Errorf("failed to run migration: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			proposals, ok := resultMap["proposals"].([]any)
			if !ok || len(proposals) == 0 {
				fmt.Println("no legacy bot definitions found to migrate.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "BOT_ID\tROLE\tPROPOSED_TIER\tGOALS\tCONSTRAINTS\tSOURCE")

			for _, p := range proposals {
				prop, ok := p.(map[string]any)
				if !ok {
					continue
				}

				botID := truncateID(getStringOr(prop, "bot_id", ""))
				role := getStringOr(prop, "role", "")
				tier := getStringOr(prop, "proposed_tier", "")
				source := getStringOr(prop, "source", "")

				goalsCount := 0
				if goals, ok := prop["goals"].([]any); ok {
					goalsCount = len(goals)
				}
				constraintsCount := 0
				if constraints, ok := prop["constraints"].([]any); ok {
					constraintsCount = len(constraints)
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%s\n",
					botID, role, tier, goalsCount, constraintsCount, source)
			}

			w.Flush()
			fmt.Printf("\ntotal: %d proposals\n", len(proposals))
			fmt.Println("\nto apply: meept agents migrate --apply <bot-id>")
			fmt.Println("to view:  meept agents migrate --show <bot-id>")
			return nil
		},
	}

	cmd.Flags().StringVar(&applyID, "apply", "", "write proposed constitution for the given bot ID (use * for all)")
	cmd.Flags().StringVar(&showID, "show", "", "show a single proposal in detail")
	cmd.Flags().BoolVar(&listOnly, "list", false, "list all proposals (explicit form of no-flags)")
	return cmd
}

// ---------------------------------------------------------------------------
// agents goals
// ---------------------------------------------------------------------------

func newAgentsGoalsCmd() *cobra.Command {
	var employeeID string
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "goals",
		Short: "list goals with health status",
		Long:  "List AI employee goals with health (green/yellow/red), active plan, and last assessment.",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]any{}
			if employeeID != "" {
				params["employee"] = employeeID
			}

			rawResult, err := client.Call("agents.goals.list", params)
			if err != nil {
				return fmt.Errorf("failed to list goals: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			if outputJSON {
				output, err := json.MarshalIndent(resultMap, "", "  ")
				if err != nil {
					return fmt.Errorf("failed to marshal JSON: %w", err)
				}
				fmt.Println(string(output))
				return nil
			}

			goalsList, ok := resultMap["goals"].([]any)
			if !ok || len(goalsList) == 0 {
				fmt.Println("no goals found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID	EMPLOYEE	TITLE	STATE	ROUNDS/MAX	GATE	HEALTH	ACTIVE_PLAN")

			for _, g := range goalsList {
				goal, ok := g.(map[string]any)
				if !ok {
					continue
				}

				gid := truncateID(getStringOr(goal, "id", ""))
				emp := getStringOr(goal, "employee_id", "")
				if emp == "" {
					emp = getStringOr(goal, "employee", "")
				}
				title := getStringOr(goal, "title", "")
				health := getStringOr(goal, "health", "")
				activePlan := getStringOr(goal, "active_plan_id", "")
				if activePlan == "" {
					activePlan = getStringOr(goal, "active_plan", "")
				}
				// State/rounds come from the raw Goal JSON: state is the
				// GoalState int (0=active,1=paused,2=retired,3=blocked);
				// rounds_started / max_rounds are the autonomy fields.
				stateLabel := goalStateLabel(goal["state"])
				if stateLabel == "" {
					// Fall back: a durable blocked_reason implies blocked.
					if _, has := goal["blocked_reason"]; has && goal["blocked_reason"] != nil {
						stateLabel = "blocked"
					} else {
						stateLabel = "active"
					}
				}
				rounds := getIntOr(goal, "rounds_started")
				maxRounds := getIntOr(goal, "max_rounds")
				gateLabel := "-"
				if gm, ok := goal["gate"].(map[string]any); ok {
					if cmd := getStringOr(gm, "command", ""); cmd != "" {
						gateLabel = cmd
						if len(gateLabel) > 28 {
							gateLabel = gateLabel[:25] + "..."
						}
					}
				}

				if len(title) > 40 {
					title = title[:37] + "..."
				}

				fmt.Fprintf(w, "%s	%s	%s	%s	%d/%d	%s	%s	%s\n",
					gid, emp, title, stateColor(stateLabel), rounds, maxRounds, gateLabel, healthColor(health), activePlan)
			}

			w.Flush()
			fmt.Printf("\ntotal: %d goals\n", len(goalsList))
			return nil
		},
	}

	cmd.Flags().StringVar(&employeeID, "employee", "", "filter by employee ID")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "output as JSON")
	// `agents goals advance <employee-id>` drives the round driver one step.
	cmd.AddCommand(newAgentsGoalsAdvanceCmd())
	return cmd
}

// ---------------------------------------------------------------------------
// agents goals advance
// ---------------------------------------------------------------------------

// newAgentsGoalsAdvanceCmd drives the dsh round driver one settlement step
// for an employee: reserve the next autonomous goal round (advancing
// RoundsStarted) or auto-block the goal at its round cap. It is the operator
// surface for the C4c continuation driver.
func newAgentsGoalsAdvanceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "advance <employee-id>",
		Short: "advance a goal's autonomous round or auto-block at its cap",
		Long: `Drive the goal round driver for an employee (agents.goals.round.advance).

Each call is one settlement: if the employee's active goal is under its round
cap (--max-rounds), it reserves round N+1 and advances rounds_started; once
the cap is reached it auto-blocks the goal with code "round-limit". With no
active/armed goal it reports idle.

Examples:
  meept agents goals advance emp_abc
  meept agents goals --employee=emp_abc    # after advancing, show rounds/max`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.goals.round.advance", map[string]any{
				"employee_id": args[0],
			})
			if err != nil {
				return fmt.Errorf("failed to advance goal round: %w", err)
			}
			var res map[string]any
			if err := json.Unmarshal(rawResult, &res); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}
			if errMsg := rpcError(res); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}
			outcome := getStringOr(res, "outcome", "")
			goalID := getStringOr(res, "goal_id", "")
			rounds := getIntOr(res, "rounds_started")
			maxRounds := getIntOr(res, "max_rounds")
			switch outcome {
			case "advanced":
				fmt.Printf("advanced: goal %s reached round %d/%d\n", goalID, rounds, maxRounds)
			case "blocked":
				fmt.Printf("blocked: goal %s auto-blocked at its round cap (round-limit)\n", goalID)
				if br, ok := res["blocked_reason"].(map[string]any); ok {
					fmt.Printf("  reason: %s\n", getStringOr(br, "message", ""))
				}
			default:
				fmt.Printf("idle: no active/armed goal for employee %s\n", args[0])
			}
			return nil
		},
	}
	return cmd
}

func newAgentsSetGateCmd() *cobra.Command {
	var command string
	var gateType string
	var timeout int
	var skipUnchanged bool
	var clear bool
	cmd := &cobra.Command{
		Use:   "set-gate <goal-id>",
		Short: "set or clear a goal quality gate",
		Long: `Set the completion gate for a goal. A command gate's command must
exit 0 before the goal may be marked complete. An approval gate pauses
the goal pending human signoff instead of running a command. Clear with
--clear.

The global switch employees.defaults.gate.enabled in meept.json5 must
be true or no gate runs.

Examples:
  meept agents set-gate goal_abc --command="go test ./..."
  meept agents set-gate goal_abc --gate-type=approval
  meept agents set-gate goal_abc --clear`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]any{"id": args[0]}
			if clear {
				params["gate"] = nil
			} else {
				if gateType != gateTypeCommand && gateType != gateTypeApproval {
					return fmt.Errorf("--gate-type must be \"command\" or \"approval\"")
				}
				if command == "" && gateType != "approval" {
					return fmt.Errorf("command is required (or pass --clear)")
				}
				if command != "" && gateType == "approval" {
					return fmt.Errorf("--command conflicts with --gate-type=approval (approval gates never run a command)")
				}
				params["gate"] = map[string]any{
					"type":                gateType,
					"command":             command,
					"timeout_seconds":     timeout,
					"skip_when_unchanged": skipUnchanged,
				}
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("agents.goals.set_gate", params)
			if err != nil {
				return fmt.Errorf("failed to set gate: %w", err)
			}
			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}
			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}
			if clear {
				fmt.Println("gate cleared")
				return nil
			}
			if gateType == "approval" {
				fmt.Println("gate set: approval (human signoff)")
				return nil
			}
			fmt.Printf("gate set: %s\n", command)
			return nil
		},
	}
	cmd.Flags().StringVar(&command, "command", "", "shell command that must exit 0")
	cmd.Flags().StringVar(&gateType, "gate-type", "command", "gate type: \"command\" (default) or \"approval\" (human signoff, no command)")
	cmd.Flags().IntVar(&timeout, "timeout", 300, "timeout seconds")
	cmd.Flags().BoolVar(&skipUnchanged, "skip-when-unchanged", true, "skip re-run if workspace unchanged after a failure")
	cmd.Flags().BoolVar(&clear, "clear", false, "remove the per-goal gate")
	return cmd
}

// ---------------------------------------------------------------------------
// agents goal
// ---------------------------------------------------------------------------

func newAgentsGoalCmd() *cobra.Command {
	var approvePlanID string
	var rejectPlanID string
	var reason string

	cmd := &cobra.Command{
		Use:   "goal <goal-id>",
		Short: "show goal detail or approve/reject a plan",
		Long: `Show goal detail with active plan and history, or approve/reject
a plan associated with the goal.

Examples:
  meept agents goal daily-brief              # show goal detail
  meept agents goal daily-brief --approve plan-123
  meept agents goal daily-brief --reject plan-123 --reason="needs revision"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			goalID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			// Approve a plan.
			if approvePlanID != "" {
				rawResult, err := client.Call("agents.goals.approve", map[string]any{
					"goal_id": goalID,
					"plan_id": approvePlanID,
					"by":      "cli",
				})
				if err != nil {
					return fmt.Errorf("failed to approve plan: %w", err)
				}

				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}

				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}

				fmt.Printf("approved plan %s for goal %s\n", approvePlanID, goalID)
				return nil
			}

			// Reject a plan.
			if rejectPlanID != "" {
				params := map[string]any{
					"goal_id": goalID,
					"plan_id": rejectPlanID,
					"by":      "cli",
				}
				if reason != "" {
					params["reason"] = reason
				}

				rawResult, err := client.Call("agents.goals.reject", params)
				if err != nil {
					return fmt.Errorf("failed to reject plan: %w", err)
				}

				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}

				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}

				fmt.Printf("rejected plan %s for goal %s\n", rejectPlanID, goalID)
				return nil
			}

			// Show goal detail.
			rawResult, err := client.Call("agents.goals.get", map[string]any{"id": goalID})
			if err != nil {
				return fmt.Errorf("failed to get goal: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("ID:            %s\n", getStringOr(resultMap, "id", ""))
			fmt.Printf("Title:         %s\n", getStringOr(resultMap, "title", ""))
			fmt.Printf("Employee:      %s\n", getStringOr(resultMap, "employee", ""))
			fmt.Printf("Health:        %s\n", healthColor(getStringOr(resultMap, "health", "")))
			if desc := getStringOr(resultMap, "description", ""); desc != "" {
				fmt.Printf("Description:   %s\n", desc)
			}
			if activePlan := getStringOr(resultMap, "active_plan", ""); activePlan != "" {
				fmt.Printf("Active plan:   %s\n", activePlan)
			}
			fmt.Printf("Last assessed: %s\n", getStringOr(resultMap, "last_assessed", ""))
			fmt.Printf("Created:       %s\n", getStringOr(resultMap, "created_at", ""))

			// History.
			if history, ok := resultMap["history"].([]any); ok && len(history) > 0 {
				fmt.Printf("\nHistory (%d):\n", len(history))
				for _, h := range history {
					entry, ok := h.(map[string]any)
					if !ok {
						continue
					}
					timestamp := getStringOr(entry, "at", "")
					event := getStringOr(entry, "event", "")
					detail := getStringOr(entry, "detail", "")
					fmt.Printf("  %s  %s  %s\n", timestamp, event, detail)
				}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&approvePlanID, "approve", "", "approve a plan for this goal")
	cmd.Flags().StringVar(&rejectPlanID, "reject", "", "reject a plan for this goal")
	cmd.Flags().StringVar(&reason, "reason", "", "rejection reason (use with --reject)")
	return cmd
}

// ---------------------------------------------------------------------------
// agents goal-create
// ---------------------------------------------------------------------------

func newAgentsGoalCreateCmd() *cobra.Command {
	var (
		title       string
		mandate     string
		gateCommand string
		gateType    string
		source      string
		maxRounds   int
	)

	cmd := &cobra.Command{
		Use:   "goal-create <employee-id>",
		Short: "create a goal for an employee",
		Long: `Create a goal for an AI employee via agents.goals.create.

Examples:
  meept agents goal-create emp_abc --title "keep main shippable" --mandate "every commit on main passes CI"
  meept agents goal-create emp_abc --title "nightly report" --mandate "..." --source trigger
  meept agents goal-create emp_abc --title "t" --mandate "m" --gate-command "go test ./..."
  meept agents goal-create emp_abc --title "t" --mandate "m" --gate-type=approval
  meept agents goal-create emp_abc --title "t" --mandate "m" --max-rounds 5`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if title == "" {
				return fmt.Errorf("title is required (--title)")
			}
			if mandate == "" {
				return fmt.Errorf("mandate is required (--mandate)")
			}
			if source != "" && source != "user" && source != "trigger" {
				return fmt.Errorf("source must be \"user\" or \"trigger\"")
			}
			if maxRounds < 0 {
				return fmt.Errorf("--max-rounds must not be negative")
			}
			if gateType != gateTypeCommand && gateType != gateTypeApproval {
				return fmt.Errorf("--gate-type must be \"command\" or \"approval\"")
			}
			if gateCommand != "" && gateType == gateTypeApproval {
				return fmt.Errorf("--gate-command conflicts with --gate-type=approval (approval gates never run a command)")
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]any{
				"employee_id": args[0],
				"title":       title,
				"mandate":     mandate,
			}
			if source != "" {
				params["source"] = source
			}
			if gateCommand != "" || gateType == gateTypeApproval {
				params["gate"] = map[string]any{"type": gateType, "command": gateCommand}
			}
			if maxRounds > 0 {
				params["max_rounds"] = maxRounds
			}

			rawResult, err := client.Call("agents.goals.create", params)
			if err != nil {
				return fmt.Errorf("failed to create goal: %w", err)
			}
			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}
			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}
			goal, _ := resultMap["goal"].(map[string]any)
			if goal == nil {
				return fmt.Errorf("unexpected response: missing goal")
			}
			fmt.Printf("goal created: %s (health: %s)\n",
				getStringOr(goal, "id", ""),
				getStringOr(goal, "health", "unknown"))
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "short goal title")
	cmd.Flags().StringVar(&mandate, "mandate", "", "durable objective in plain prose")
	cmd.Flags().StringVar(&gateCommand, "gate-command", "", "optional completion gate command (must exit 0)")
	cmd.Flags().StringVar(&gateType, "gate-type", "command", "gate type: \"command\" (default) or \"approval\" (human signoff, no command)")
	cmd.Flags().StringVar(&source, "source", "", "goal source: \"user\" (default) or \"trigger\"")
	cmd.Flags().IntVar(&maxRounds, "max-rounds", 0, "optional cap on autonomous rounds (positive integer; 0 = the employee default)")
	if err := cmd.MarkFlagRequired("title"); err != nil {
		// The flag was just added above, so this cannot fail.
		log.Printf("agents: warning: MarkFlagRequired(title) failed: %v", err)
	}
	if err := cmd.MarkFlagRequired("mandate"); err != nil {
		log.Printf("agents: warning: MarkFlagRequired(mandate) failed: %v", err)
	}
	return cmd
}

// ---------------------------------------------------------------------------
// agents audit
// ---------------------------------------------------------------------------

func newAgentsAuditCmd() *cobra.Command {
	var since string
	var resolveID string
	var resolveAs string
	var verify bool

	cmd := &cobra.Command{
		Use:   "audit <id>",
		Short: "list audit findings or resolve one",
		Long: `List recent audit findings for an employee, or resolve a specific
finding.

Severity is color-coded: red=critical, yellow=warning, white=info.

Examples:
  meept agents audit --verify                       # verify hash chain
  meept agents audit researcher                     # recent findings
  meept agents audit researcher --since=24h         # last 24 hours
  meept agents audit researcher --resolve f-123 --as=false_positive`,
		Args: func(cmd *cobra.Command, args []string) error {
			// --verify needs no employee id; zero positional args allowed.
			if verify {
				if len(args) > 1 {
					return fmt.Errorf("accepts at most 1 arg when --verify is set, received %d", len(args))
				}
				return nil
			}
			if len(args) != 1 {
				return fmt.Errorf("accepts 1 arg (employee id), received %d (or use --verify)", len(args))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			// Verify the full audit hash chain (tamper-evident audit log
			// leaf 03). Broken chain → non-zero exit (RunE error).
			if verify {
				rawResult, err := client.Call("agents.audit.verify", map[string]any{})
				if err != nil {
					return fmt.Errorf("failed to verify audit chain: %w", err)
				}
				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}
				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}
				okv, _ := resultMap["ok"].(bool) // two-value assertion (AGENTS.md)
				records, _ := resultMap["records"].(float64)
				head, _ := resultMap["head"].(string)
				brokenAt, _ := resultMap["broken_at"].(float64)
				reason, _ := resultMap["reason"].(string)
				if !okv {
					return fmt.Errorf("audit chain BROKEN at seq %d: %s",
						int64(brokenAt), reason)
				}
				headPrefix := head
				if len(headPrefix) > 12 {
					headPrefix = headPrefix[:12]
				}
				fmt.Printf("audit chain ok: %d records, head %s\n",
					int64(records), headPrefix)
				return nil
			}

			agentID := args[0]

			// Resolve a finding.
			if resolveID != "" {
				if resolveAs == "" {
					return fmt.Errorf("--as is required with --resolve")
				}

				rawResult, err := client.Call("agents.audit.resolve", map[string]any{
					"agent_id":   agentID,
					"finding_id": resolveID,
					"resolution": resolveAs,
				})
				if err != nil {
					return fmt.Errorf("failed to resolve finding: %w", err)
				}

				var resultMap map[string]any
				if err := json.Unmarshal(rawResult, &resultMap); err != nil {
					return fmt.Errorf("failed to parse response: %w", err)
				}

				if errMsg := rpcError(resultMap); errMsg != "" {
					return fmt.Errorf("%s", errMsg)
				}

				fmt.Printf("resolved finding %s as: %s\n", resolveID, resolveAs)
				return nil
			}

			// List findings.
			params := map[string]any{"id": agentID}
			if since != "" {
				// Validate duration format.
				if _, err := time.ParseDuration(since); err != nil {
					return fmt.Errorf("invalid --since duration %q: %w (e.g. '24h', '7d')", since, err)
				}
				params["since"] = since
			}

			rawResult, err := client.Call("agents.audit.list", params)
			if err != nil {
				return fmt.Errorf("failed to list audit findings: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg := rpcError(resultMap); errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			findings, ok := resultMap["findings"].([]any)
			if !ok || len(findings) == 0 {
				fmt.Println("no audit findings found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tSEVERITY\tCHECKPOINT\tRULE\tDETECTED_AT\tRESOLUTION")

			for _, f := range findings {
				finding, ok := f.(map[string]any)
				if !ok {
					continue
				}

				fid := truncateID(getStringOr(finding, "id", ""))
				sev := getStringOr(finding, "severity", "")
				checkpoint := getStringOr(finding, "checkpoint", "")
				rule := getStringOr(finding, "rule", "")
				detected := getStringOr(finding, "detected_at", "")
				resolution := getStringOr(finding, "resolution", "")

				if len(rule) > 40 {
					rule = rule[:37] + "..."
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
					fid, severityColor(sev), checkpoint, rule, detected, resolution)
			}

			w.Flush()
			fmt.Printf("\ntotal: %d findings\n", len(findings))
			return nil
		},
	}

	cmd.Flags().StringVar(&since, "since", "", "only show findings newer than this duration (e.g. '24h', '7d')")
	cmd.Flags().StringVar(&resolveID, "resolve", "", "resolve a finding by ID")
	cmd.Flags().StringVar(&resolveAs, "as", "", "resolution type (e.g. 'false_positive', 'acknowledged', 'fixed')")
	cmd.Flags().BoolVar(&verify, "verify", false,
		"verify the full audit hash chain and exit")
	return cmd
}
