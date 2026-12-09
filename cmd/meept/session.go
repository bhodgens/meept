package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/session"
)

func newSessionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "session",
		Short:   "Manage chat sessions",
		Long:    "Manage chat sessions including creation, listing, attachment, and deletion.",
		Aliases: []string{"sessions"},
	}

	cmd.AddCommand(newSessionListCmd())
	cmd.AddCommand(newSessionCreateCmd())
	cmd.AddCommand(newSessionGetCmd())
	cmd.AddCommand(newSessionDeleteCmd())
	cmd.AddCommand(newSessionAttachCmd())
	cmd.AddCommand(newSessionDetachCmd())
	cmd.AddCommand(newSessionMessagesCmd())
	cmd.AddCommand(newSessionTraceCmd())
	cmd.AddCommand(newSessionNeedsAttentionCmd())

	return cmd
}

// sessionListConnectDaemon is the session list command's dial seam for
// tests (same pattern as kanbanConnectDaemon): tests swap it to a fake
// client and restore it on cleanup, so the RunE body executes end-to-end
// without a daemon.
var sessionListConnectDaemon = connectDaemon

func newSessionListCmd() *cobra.Command {
	var limit int
	var outputJSON bool
	var origins []string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List sessions",
		Long:  "List all chat sessions. --origin filters by creation origin (tui, cli, gui, voice, employee, agent, mcp, telegram, daemon).",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Unknown origin values are rejected at the surface with the
			// valid set named (bughunt 2026-12-08 D F1). Absent --origin
			// stays "no filter" (lists everything); the empty string is
			// the legacy bucket and remains legal.
			if err := session.ValidateOrigins(origins); err != nil {
				return fmt.Errorf("--origin: %w", err)
			}
			client, err := sessionListConnectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]any{"limit": limit}
			if len(origins) > 0 {
				// session-origin-views C2: absent origin_any lists everything
				params["origin_any"] = origins
			}
			rawResult, err := client.Call("session.list", params)
			if err != nil {
				return fmt.Errorf("failed to list sessions: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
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

			sessionsList, ok := resultMap["sessions"].([]any)
			if !ok || len(sessionsList) == 0 {
				fmt.Println("No sessions found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tNAME\tDESCRIPTION\tCREATED\tTASKS")

			for _, s := range sessionsList {
				session, ok := s.(map[string]any)
				if !ok {
					continue
				}

				id := getStringOr(session, "id", "")
				name := getStringOr(session, "name", "")
				desc := getStringOr(session, "description", "")
				created := getStringOr(session, "created_at", "")

				// Count linked tasks
				tasksCount := 0
				if tasks, ok := session["tasks"].([]any); ok {
					tasksCount = len(tasks)
				}

				// Truncate description (rune-aware)
				if len([]rune(desc)) > 40 {
					desc = string([]rune(desc)[:37]) + "..."
				}

				// Truncate created date
				if len(created) > 10 {
					created = created[:10]
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", id, name, desc, created, tasksCount)
			}

			if err := w.Flush(); err != nil {
				return err
			}
			fmt.Printf("\nTotal: %d sessions\n", len(sessionsList))
			return nil
		},
	}

	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "Maximum number of sessions to return")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")
	cmd.Flags().StringSliceVar(&origins, "origin", nil, "filter by creation origin (repeatable or comma list); absent = all")

	return cmd
}

func newSessionCreateCmd() *cobra.Command {
	var description string

	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new chat session",
		Long:  "Create a new chat session with the given name.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			// The session's detection-context CWD is the client-side directory
			// used by the working-directory precedence (worktree > project >
			// detection CWD) and it is what makes a project-less session able
			// to run filesystem tools at all. Default to the shell's CWD, since
			// this command runs in the user's shell (AGENTS.md allows os.Getwd
			// for clients, never for the daemon).
			// --cwd is the root command's persistent flag (rootCwd), the same
			// one `meept chat` honors; do not redeclare it locally or it
			// shadows the root's.
			sessionCWD := rootCwd
			if sessionCWD == "" {
				if wd, wdErr := os.Getwd(); wdErr == nil {
					sessionCWD = wd
				}
			}
			params := map[string]any{
				"name":        name,
				"description": description,
				// Creation stamp (session-origin-views leaf 02):
				// `meept session create` declares C1 origin "cli";
				// leaf 03's handleCreate consumes it.
				"origin": "cli",
			}
			if sessionCWD != "" {
				params["detection_context"] = map[string]any{"cwd": sessionCWD}
			}

			rawResult, err := client.Call("session.create", params)
			if err != nil {
				return fmt.Errorf("failed to create session: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			id := getStringOr(resultMap, "id", "")
			fmt.Printf("Created session: %s\n", id)
			if name := getStringOr(resultMap, "name", ""); name != "" {
				fmt.Printf("Name: %s\n", name)
			}
			if description := getStringOr(resultMap, "description", ""); description != "" {
				fmt.Printf("Description: %s\n", description)
			}

			return nil
		},
	}

	// No `-d` shorthand: the root command already binds `-d` to --state-dir,
	// and cobra panics when a local shorthand collides with an inherited one
	// ("unable to redefine 'd' shorthand in \"create\" flagset"), which made
	// every invocation of this command fail before it ran.
	cmd.Flags().StringVar(&description, "description", "", "Session description")

	return cmd
}

func newSessionGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <session-id>",
		Short: "Get session details",
		Long:  "Get detailed information about a specific session.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]string{"id": sessionID}
			rawResult, err := client.Call("session.get", params)
			if err != nil {
				return fmt.Errorf("failed to get session: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			session := resultMap

			fmt.Printf("ID:          %s\n", getStringOr(session, "id", ""))
			fmt.Printf("Name:        %s\n", getStringOr(session, "name", ""))
			if desc := getStringOr(session, "description", ""); desc != "" {
				fmt.Printf("Description: %s\n", desc)
			}
			fmt.Printf("Created:     %s\n", getStringOr(session, "created_at", ""))
			fmt.Printf("Updated:     %s\n", getStringOr(session, "updated_at", ""))

			if tasks, ok := session["tasks"].([]any); ok && len(tasks) > 0 {
				taskIDs := make([]string, 0, len(tasks))
				for _, t := range tasks {
					if tmap, ok := t.(map[string]any); ok {
						if id := getStringOr(tmap, "id", ""); id != "" {
							taskIDs = append(taskIDs, id)
						}
					}
				}
				fmt.Printf("Tasks:       %s\n", strings.Join(taskIDs, ", "))
			}

			return nil
		},
	}
}

func newSessionDeleteCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "delete <session-id>",
		Short: "Delete a session",
		Long:  "Delete a chat session and all associated messages.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			if !force {
				fmt.Printf("This will delete session '%s' and all associated messages. Are you sure? [y/N] ", sessionID)
				var confirm string
				// EOF (piped empty stdin) means no confirmation was given;
				// confirm stays empty and the branch below cancels.
				if _, scanErr := fmt.Scanln(&confirm); scanErr != nil && !errors.Is(scanErr, io.EOF) {
					return fmt.Errorf("read confirmation: %w", scanErr)
				}
				if strings.ToLower(confirm) != "y" {
					fmt.Println("Cancelled.")
					return nil
				}
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]string{"id": sessionID}
			rawResult, err := client.Call("session.delete", params)
			if err != nil {
				return fmt.Errorf("failed to delete session: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("Deleted session: %s\n", sessionID)
			return nil
		},
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip confirmation prompt")

	return cmd
}

func newSessionAttachCmd() *cobra.Command {
	var clientID string

	cmd := &cobra.Command{
		Use:   "attach <session-id>",
		Short: "Attach to a session",
		Long:  "Attach the current client to a session.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			if clientID == "" {
				clientID = "cli"
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]string{
				"session_id": sessionID,
				"client_id":  clientID,
			}

			rawResult, err := client.Call("session.attach", params)
			if err != nil {
				return fmt.Errorf("failed to attach session: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("Attached to session: %s\n", sessionID)
			return nil
		},
	}

	cmd.Flags().StringVarP(&clientID, "client-id", "c", "", "Client identifier")

	return cmd
}

func newSessionDetachCmd() *cobra.Command {
	var clientID string

	cmd := &cobra.Command{
		Use:   "detach <session-id>",
		Short: "Detach from a session",
		Long:  "Detach the current client from a session.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			if clientID == "" {
				clientID = "cli"
			}

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]string{
				"session_id": sessionID,
				"client_id":  clientID,
			}

			rawResult, err := client.Call("session.detach", params)
			if err != nil {
				return fmt.Errorf("failed to detach session: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			fmt.Printf("Detached from session: %s\n", sessionID)
			return nil
		},
	}

	cmd.Flags().StringVarP(&clientID, "client-id", "c", "", "Client identifier")

	return cmd
}

func newSessionMessagesCmd() *cobra.Command {
	var limit int
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "messages <session-id>",
		Short: "Get session messages",
		Long:  "Retrieve messages from a session.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]any{
				"session_id": sessionID,
				"offset":     0,
				"limit":      limit,
			}

			rawResult, err := client.Call("session.messages.get", params)
			if err != nil {
				return fmt.Errorf("failed to get session messages: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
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

			messages, ok := resultMap["messages"].([]any)
			if !ok || len(messages) == 0 {
				fmt.Println("No messages found.")
				return nil
			}

			for _, m := range messages {
				msg, ok := m.(map[string]any)
				if !ok {
					continue
				}

				role := getStringOr(msg, "role", "")
				content := getStringOr(msg, "content", "")
				timestamp := getStringOr(msg, "timestamp", "")

				roleBadge := "[user]"
				if role == "assistant" {
					roleBadge = "[assistant]"
				}

				fmt.Printf("\n%s %s\n", roleBadge, timestamp)
				fmt.Printf("%s\n", content)
			}

			fmt.Printf("\n%d messages\n", len(messages))
			return nil
		},
	}

	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "Maximum number of messages to return")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

// newSessionTraceCmd returns a command that shows the dispatch routing history
// for a session, calling session.dispatch_trace over RPC.
func newSessionTraceCmd() *cobra.Command {
	var limit int
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "trace <session-id>",
		Short: "show dispatch routing history for a session",
		Long:  "show the full agent routing (dispatch) history for a session.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			params := map[string]any{
				"session_id": sessionID,
				"limit":      limit,
			}

			rawResult, err := client.Call("session.dispatch_trace", params)
			if err != nil {
				return fmt.Errorf("failed to get dispatch trace: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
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

			entries, ok := resultMap["entries"].([]any)
			if !ok || len(entries) == 0 {
				fmt.Println("no dispatch entries found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "TIMESTAMP\tAGENT\tINTENT\tCONFIDENCE\tTASK\tCASE")

			for _, e := range entries {
				entry, ok := e.(map[string]any)
				if !ok {
					continue
				}

				agentID := getStringOr(entry, "agent_id", "-")
				intent := getStringOr(entry, "intent_type", "-")
				handlerCase := getStringOr(entry, "handler_case", "-")
				taskID := getStringOr(entry, "task_id", "")
				if taskID == "" {
					taskID = "-"
				}

				// timestamp is not stored per-entry in DispatchEntry; use
				// input_summary as context if available.
				timestamp := getStringOr(entry, "input_summary", "")
				if len(timestamp) > 20 {
					timestamp = string([]rune(timestamp)[:17]) + "..."
				}
				if timestamp == "" {
					timestamp = "-"
				}

				confidence := "-"
				if c, ok := entry["confidence"].(float64); ok {
					confidence = fmt.Sprintf("%.2f", c)
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", timestamp, agentID, intent, confidence, taskID, handlerCase)
			}

			if err := w.Flush(); err != nil {
				return err
			}

			count := 0
			if c, ok := resultMap["count"].(float64); ok {
				count = int(c)
			}
			fmt.Printf("\n%d entries\n", count)
			return nil
		},
	}

	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "maximum number of entries to return")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "output as JSON")

	return cmd
}

// newSessionNeedsAttentionCmd returns a command that lists designated sessions
// requiring attention from the operator.  It calls sessions.designated over RPC
// and pretty-prints a table or JSON output.
func newSessionNeedsAttentionCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "needs-attention",
		Short: "List sessions requiring attention",
		Long:  "List sessions whose designation is non-trivial (e.g. waiting_human, requires_approval).",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := connectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("sessions.designated", nil)
			if err != nil {
				return fmt.Errorf("failed to query designated sessions: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			if outputJSON {
				output, err := json.MarshalIndent(resultMap, "", "  ")
				if err != nil {
					return fmt.Errorf("failed to marshal JSON: %w", err)
				}
				_ = output
				fmt.Println(string(output))
				return nil
			}

			sessionsList, ok := resultMap["sessions"].([]any)
			if !ok || len(sessionsList) == 0 {
				fmt.Println("No sessions need attention.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tNAME\tSTATUS\tREASON\tPRIORITY\tUPDATED")

			for _, s := range sessionsList {
				designated, ok := s.(map[string]any)
				if !ok {
					continue
				}

				id := getStringOr(designated, "id", "")
				name := getStringOr(designated, "name", "")
				lastActivity := getStringOr(designated, "last_activity", "")
				designation := designated["designation"]

				status := ""
				reason := ""
				priority := ""

				if dig, ok := designation.(map[string]any); ok {
					status = getStringOr(dig, "status", "")
					reason = getStringOr(dig, "reason", "")
					priority = getStringOr(dig, "priority", "")
				}

				// Truncate reason
				if len([]rune(reason)) > 50 {
					reason = string([]rune(reason)[:47]) + "..."
				}
				// Truncate last_activity (issue #173: stamps are
				// fixed-width sub-second; the table column shows the
				// date-time to the second, so drop the fraction).
				if len(lastActivity) > 20 {
					lastActivity = strings.TrimSuffix(lastActivity[:20], ".")
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
					id, name, status, reason, priority, lastActivity)
			}

			if err := w.Flush(); err != nil {
				return err
			}
			fmt.Printf("\n%d session(s) need attention\n\n", len(sessionsList))

			// Show acknowledgment hint
			fmt.Printf("To acknowledge a session, call:\n")
			fmt.Printf("  PUT /api/v1/sessions/designated/<session-id>\n")

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", true, "Output as JSON")

	return cmd
}
