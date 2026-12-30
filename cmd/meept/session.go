package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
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
	cmd.AddCommand(newSessionLineageCmd())
	cmd.AddCommand(newSessionExportCmd())
	cmd.AddCommand(newSessionImportCmd())
	cmd.AddCommand(newSessionVerifyCmd())
	cmd.AddCommand(newSessionRolloverCmd())
	cmd.AddCommand(newSessionForkCmd())

	return cmd
}

// sessionListConnectDaemon is the session list command's dial seam for
// tests (same pattern as kanbanConnectDaemon): tests swap it to a fake
// client and restore it on cleanup, so the RunE body executes end-to-end
// without a daemon.
var sessionListConnectDaemon = connectDaemon

// sessionLineageConnectDaemon is the session lineage command's dial seam
// for tests (sessionLineageConnectDaemon pattern, same as
// sessionListConnectDaemon).
var sessionLineageConnectDaemon = connectDaemon

// sessionExportConnectDaemon is the session export command's dial seam for
// tests (same pattern as sessionLineageConnectDaemon).
var sessionExportConnectDaemon = connectDaemon

// sessionImportConnectDaemon is the session import command's dial seam for
// tests (same pattern as sessionExportConnectDaemon).
var sessionImportConnectDaemon = connectDaemon

// sessionForkConnectDaemon is the session fork command's dial seam for tests
// (same pattern as sessionListConnectDaemon).
var sessionForkConnectDaemon = connectDaemon

// newSessionForkCmd returns `meept session fork`.
func newSessionForkCmd() *cobra.Command {
	var sessionID string
	var forkName string

	cmd := &cobra.Command{
		Use:   "fork <message-id>",
		Short: "fork a session from a specific message",
		Long: `Create a new session by copying messages from root to the specified
message from the source session. The new session can then evolve
independently.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			messageID, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("invalid message id: %s", args[0])
			}
			return runSessionFork(cmd, sessionID, messageID, forkName)
		},
	}

	cmd.Flags().StringVar(&sessionID, "session", "", "Session ID (defaults to most recent)")
	cmd.Flags().StringVar(&forkName, "name", "", "Name for the forked session")

	return cmd
}

func runSessionFork(cmd *cobra.Command, sessionID string, fromMessageID int64, forkName string) error {
	client, err := sessionForkConnectDaemon()
	if err != nil {
		return fmt.Errorf("failed to connect to daemon: %w\n\nMake sure the daemon is running:\n  meept daemon start", err)
	}
	defer client.Close()

	if sessionID == "" {
		sessionID, err = resolveMostRecentSessionID(client)
		if err != nil {
			return err
		}
	}

	params := map[string]any{
		paramSessionID:    sessionID,
		"from_message_id": fromMessageID,
		paramName:         forkName,
	}

	result, err := client.Call("session.fork", params)
	if err != nil {
		return fmt.Errorf("failed to fork session: %w", err)
	}

	var forkResult struct {
		NewSessionID string `json:"new_session_id"`
		Session      struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"session"`
	}
	if err := json.Unmarshal(result, &forkResult); err != nil {
		return fmt.Errorf("failed to parse fork result: %w", err)
	}

	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "forked session from message %d\n", fromMessageID)
	fmt.Fprintf(out, "  new session id:  %s\n", forkResult.NewSessionID)
	if forkResult.Session.Name != "" {
		fmt.Fprintf(out, "  name:            %s\n", forkResult.Session.Name)
	}

	return nil
}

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

// newSessionLineageCmd returns a command that shows a session's lineage
// (ancestors + children) via the session.lineage RPC (session-fidelity C-E4).
func newSessionLineageCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "lineage <session-id>",
		Short: "Show session lineage (ancestors and children)",
		Long:  "Show the session's lineage: its ancestor chain (nearest parent first) and its children.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			client, err := sessionLineageConnectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("session.lineage", map[string]any{
				"session_id": sessionID,
			})
			if err != nil {
				return fmt.Errorf("failed to get session lineage: %w", err)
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

			ancestors, ok := resultMap["ancestors"].([]any)
			if !ok || len(ancestors) == 0 {
				fmt.Println("ancestors: none")
			} else {
				fmt.Println("ancestors:")
				for _, a := range ancestors {
					ref, ok := a.(map[string]any)
					if !ok {
						continue
					}
					fmt.Printf("  %s\t%s\t%s\n",
						getStringOr(ref, "id", ""),
						getStringOr(ref, "name", ""),
						getStringOr(ref, "parent_kind", ""))
				}
			}

			children, ok := resultMap["children"].([]any)
			if !ok || len(children) == 0 {
				fmt.Println("children: none")
			} else {
				fmt.Println("children:")
				for _, c := range children {
					ref, ok := c.(map[string]any)
					if !ok {
						continue
					}
					fmt.Printf("  %s\t%s\t%s\n",
						getStringOr(ref, "id", ""),
						getStringOr(ref, "name", ""),
						getStringOr(ref, "parent_kind", ""))
				}
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

// newSessionExportCmd returns a command that exports one session as a
// meept-session-v1 JSON document (session-fidelity C-G5). The document goes
// to stdout by default; --out FILE writes atomically (temp file + rename).
func newSessionExportCmd() *cobra.Command {
	var outPath string

	cmd := &cobra.Command{
		Use:   "export <session-id>",
		Short: "Export a session as meept-session-v1 JSON",
		Long: "Export one session as a portable meept-session-v1 JSON document " +
			"(session row, all messages incl. reasoning/tool_iteration rows, tool calls, lineage). " +
			"Writes to stdout by default; --out FILE writes atomically via temp file + rename; --out - means stdout.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sessionID := args[0]

			client, err := sessionExportConnectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("session.export", map[string]any{
				"session_id": sessionID,
			})
			if err != nil {
				return fmt.Errorf("failed to export session: %w", err)
			}

			var resultMap map[string]any
			if err := json.Unmarshal(rawResult, &resultMap); err != nil {
				return fmt.Errorf("failed to parse response: %w", err)
			}

			if errMsg, ok := resultMap["error"].(string); ok && errMsg != "" {
				return fmt.Errorf("%s", errMsg)
			}

			doc, ok := resultMap["json"].(string)
			if !ok || doc == "" {
				return fmt.Errorf("export response missing json document")
			}
			if !json.Valid([]byte(doc)) {
				return fmt.Errorf("export document is not valid JSON")
			}

			if outPath == "" || outPath == "-" {
				if _, err := io.WriteString(cmd.OutOrStdout(), doc); err != nil {
					return fmt.Errorf("failed to write export: %w", err)
				}
				return nil
			}
			if err := writeExportFileAtomic(outPath, []byte(doc)); err != nil {
				return err
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&outPath, "out", "-", "output file ('-' writes to stdout)")

	return cmd
}

// newSessionImportCmd returns a command that imports a meept-session-v1
// JSON document into the store (session-fidelity C-G6). FILE is the path
// to the document ('-' reads stdin). --id-policy selects new (mint a fresh
// session id, idempotent by source session id) or preserve (keep the
// source session id when free, error when taken).
func newSessionImportCmd() *cobra.Command {
	var idPolicy string
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Import a session from meept-session-v1 JSON",
		Long: "Import a portable meept-session-v1 JSON document. Validates the " +
			"document (format/schema version, roles, entry types, message tree, tool calls) " +
			"and writes the session atomically. --id-policy new mints a fresh session id and " +
			"records the source session id (re-import of the same source is a reported skip); " +
			"--id-policy preserve keeps the source session id when free and errors when taken.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if idPolicy != session.ImportPolicyNew && idPolicy != session.ImportPolicyPreserve {
				return fmt.Errorf("--id-policy: invalid value %q (want %q or %q)", idPolicy, session.ImportPolicyNew, session.ImportPolicyPreserve)
			}

			var data []byte
			var err error
			if args[0] == "-" {
				data, err = io.ReadAll(cmd.InOrStdin())
			} else {
				data, err = os.ReadFile(args[0])
			}
			if err != nil {
				return fmt.Errorf("failed to read import file: %w", err)
			}

			client, err := sessionImportConnectDaemon()
			if err != nil {
				return fmt.Errorf("failed to connect to daemon: %w", err)
			}
			defer client.Close()

			rawResult, err := client.Call("session.import", map[string]any{
				"json":      string(data),
				"id_policy": idPolicy,
			})
			if err != nil {
				return fmt.Errorf("failed to import session: %w", err)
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
				fmt.Fprintln(cmd.OutOrStdout(), string(output))
				return nil
			}

			sessionID := getStringOr(resultMap, "session_id", "")
			if skipped, _ := resultMap["skipped"].(bool); skipped {
				reason := getStringOr(resultMap, "reason", "already imported")
				fmt.Fprintf(cmd.OutOrStdout(), "Skipped import: %s\nSession: %s\n", reason, sessionID)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Imported session: %s\n", sessionID)
			return nil
		},
	}

	cmd.Flags().StringVar(&idPolicy, "id-policy", session.ImportPolicyNew, "session id policy: new|preserve")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output result as JSON")

	return cmd
}

// writeExportFileAtomic writes data to path via a temp file in the same
// directory followed by rename, so a crash mid-write never leaves a torn
// export file at the destination.
func writeExportFileAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".session-export-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if committed {
			return
		}
		if rmErr := os.Remove(tmpPath); rmErr != nil && !os.IsNotExist(rmErr) && err == nil {
			err = fmt.Errorf("remove temp file %s: %w", tmpPath, rmErr)
		}
	}()

	if _, werr := tmp.Write(data); werr != nil {
		if cerr := tmp.Close(); cerr != nil {
			return fmt.Errorf("write export: %w (close: %v)", werr, cerr)
		}
		return fmt.Errorf("write export: %w", werr)
	}
	if serr := tmp.Sync(); serr != nil {
		if cerr := tmp.Close(); cerr != nil {
			return fmt.Errorf("sync export: %w (close: %v)", serr, cerr)
		}
		return fmt.Errorf("sync export: %w", serr)
	}
	if cerr := tmp.Close(); cerr != nil {
		return fmt.Errorf("close temp file: %w", cerr)
	}
	if cerr := os.Chmod(tmpPath, 0o644); cerr != nil {
		return fmt.Errorf("chmod temp file: %w", cerr)
	}
	if rerr := os.Rename(tmpPath, path); rerr != nil {
		return fmt.Errorf("rename temp file: %w", rerr)
	}
	committed = true
	return nil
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
