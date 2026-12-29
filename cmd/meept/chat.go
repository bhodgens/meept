package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/transport"
	"github.com/bhodgens/meept/internal/tui"
	"github.com/bhodgens/meept/pkg/id"
)

var (
	// chat command flags
	chatProject   string
	chatNoFence   bool
	chatSessionID string // target specific session by ID
	chatCwd       string // working directory for session
	chatAwait     string // "wait" (default) to await turn.terminal, "off" to fire-and-forget
	// chatSessionCreate (09-cli-affordances task 4): create the named
	// --session target when it does not exist. Flag-gated so a typo'd
	// session id fails loudly instead of silently minting a session.
	chatSessionCreate bool
)

func newChatCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chat [message]",
		Short: "Chat with Meept",
		Long: `Start a chat session with Meept.

Without arguments, launches the interactive TUI.
With a message argument, sends a single message and prints the response.

Examples:
  meept chat                           # Interactive TUI
  meept chat "What time is it?"        # Single message (uses oneshot_responses)
  meept chat --session session-abc "msg"  # Send to specific session
  meept chat --session session-abc     # Open TUI to specific session
  meept chat --session new-name --session-create "msg"  # Create the session if missing
  echo "Hello" | meept chat -          # Read from stdin
  meept chat --project myapp           # Bind session to project
  meept chat --nofence                 # Disable path fencing`,
		Args: cobra.MaximumNArgs(1),
		RunE: runChat,
	}

	cmd.Flags().StringVar(&chatProject, "project", "", "bind session to named project")
	cmd.Flags().BoolVar(&chatNoFence, "nofence", false, "disable path fencing for this session")
	cmd.Flags().StringVar(&chatSessionID, "session", "", "target specific session by ID")
	cmd.Flags().BoolVar(&chatSessionCreate, "session-create", false, "create the --session target when it does not exist")
	cmd.Flags().StringVar(&chatCwd, "cwd", "", "set working directory for session")
	// --await controls the oneshot/session (non-TUI) wait behavior:
	//   "wait" (default): submit via chat.submit and await the real
	//     turn.terminal result — long tasks print their genuine reply.
	//   "off": print the ack line and exit 0 without waiting.
	cmd.Flags().StringVar(&chatAwait, "await", "wait", `wait for the turn result: "wait" (default) or "off" (fire-and-forget)`)

	return cmd
}

func runChat(cmd *cobra.Command, args []string) error {
	// Extract message from args (may be empty for TUI launch)
	var message string
	if len(args) > 0 {
		message = args[0]
	}

	// Handle stdin input
	if message == "-" {
		var sb strings.Builder
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			if sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("failed to read stdin: %w", err)
		}
		message = sb.String()
	}

	// Connect to daemon
	client, err := connectDaemon()
	if err != nil {
		return fmt.Errorf("failed to connect to daemon: %w\n\nMake sure the daemon is running:\n  meept daemon start", err)
	}
	defer client.Close()

	// F-04 FIX: Resolve --project to project ID and path before dispatching.
	var projectID, projectPath string
	if chatProject != "" {
		pid, ppath, perr := resolveProjectByName(client, chatProject)
		if perr != nil {
			return fmt.Errorf("--project: %w", perr)
		}
		projectID = pid
		projectPath = ppath
		// Use project path as cwd if not explicitly set.
		if chatCwd == "" {
			chatCwd = ppath
		}
	}

	// CASE 1: --session with message - append to session, print response, exit
	if chatSessionID != "" && message != "" {
		if strings.TrimSpace(message) == "" {
			return fmt.Errorf("empty message")
		}
		// F-04 FIX: Apply --project and --nofence to the existing session.
		// 09-cli-affordances: skipped under --session-create — the
		// session may not exist yet and the create path binds project
		// and fence at creation time.
		if !chatSessionCreate {
			if projectID != "" {
				if err := applyProjectToSession(client, chatSessionID, projectID, projectPath); err != nil {
					return err
				}
			}
			if chatNoFence {
				if err := applyNoFenceToSession(client, chatSessionID); err != nil {
					return err
				}
			}
		}
		return chatWithSessionWithProject(client, chatSessionID, message, projectID, projectPath)
	}

	// CASE 2: --session without message - open TUI to that session
	if chatSessionID != "" && message == "" {
		// F-04 FIX: Apply --project and --nofence to the existing session.
		// --session-create does not apply here: the TUI-open path has no
		// create seam, and creating a session just to open a terminal is
		// not a flagged affordance.
		if !chatSessionCreate {
			if projectID != "" {
				if err := applyProjectToSession(client, chatSessionID, projectID, projectPath); err != nil {
					return err
				}
			}
			if chatNoFence {
				if err := applyNoFenceToSession(client, chatSessionID); err != nil {
					return err
				}
			}
		}
		return openTUIToSession(chatSessionID)
	}

	// CASE 3: No --session with message - use oneshot_responses
	if chatSessionID == "" && message != "" {
		if strings.TrimSpace(message) == "" {
			return fmt.Errorf("empty message")
		}
		// F-04 FIX: When --project or --nofence is set, create a fresh session
		// with those flags rather than reusing the shared oneshot_responses session.
		var sessionID string
		if chatProject != "" || chatNoFence {
			sid, serr := createFlaggedSession(client, "oneshot_responses", projectID, projectPath, chatNoFence)
			if serr != nil {
				// Fallback to ephemeral session
				sessionID = id.Generate("cli-")
			} else {
				sessionID = sid
			}
		} else {
			sid, serr := getOrCreateOneshotSession(client)
			if serr != nil {
				// Fallback to ephemeral session
				sessionID = id.Generate("cli-")
			} else {
				sessionID = sid
			}
		}
		reply, err := runChatTurn(client, message, sessionID)
		if err != nil {
			return err
		}
		fmt.Println(reply)
		// C-G1 cli_close writer: the CLI oneshot session's turn finished.
		if err := markSessionEndReason(client, sessionID, session.EndReasonCLIClose); err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to record session end_reason: %v\n", err)
		}
		return nil
	}

	// CASE 4: No args, no --session - open TUI
	// F-04 FIX: When --project or --nofence is set, create a session with those
	// flags first, then open the TUI to it.
	if chatProject != "" || chatNoFence {
		sessionID, serr := createFlaggedSession(client, "cli-chat", projectID, projectPath, chatNoFence)
		if serr != nil {
			return fmt.Errorf("failed to create session: %w", serr)
		}
		return openTUIToSession(sessionID)
	}
	return runTUI(chatCwd)
}

// getOrCreateOneshotSession finds the oneshot_responses session or creates it.
func getOrCreateOneshotSession(client transport.Client) (string, error) {
	// Try to find existing oneshot_responses session
	rawResult, err := client.Call("session.list", map[string]int{"limit": 100})
	if err != nil {
		return "", fmt.Errorf("failed to list sessions: %w", err)
	}

	var resultMap map[string]any
	if err := json.Unmarshal(rawResult, &resultMap); err != nil {
		return "", fmt.Errorf("failed to parse sessions: %w", err)
	}

	sessions, ok := resultMap["sessions"].([]any)
	if ok {
		for _, s := range sessions {
			if sess, ok := s.(map[string]any); ok {
				if name, ok := sess["name"].(string); ok && name == "oneshot_responses" {
					if sessID, ok := sess["id"].(string); ok {
						return sessID, nil
					}
				}
			}
		}
	}

	// Create oneshot_responses session if not found. Send the client's CWD as
	// detection_context.cwd: without it the session has no project and no
	// directory, so every filesystem tool fails with tools.ErrNoWorkingDir
	// ("no working directory for this session"). The CLI runs in the user's
	// shell, so os.Getwd() is correct here (AGENTS.md: only the daemon must
	// never use its own CWD).
	oneshotParams := map[string]any{
		"name": "oneshot_responses",
		// Creation stamp (session-origin-views leaf 02): the CLI chat
		// surface declares C1 origin "cli"; leaf 03 consumes it.
		"origin": "cli",
	}
	oneshotCWD := chatCwd
	if oneshotCWD == "" {
		if wd, wdErr := os.Getwd(); wdErr == nil {
			oneshotCWD = wd
		}
	}
	if oneshotCWD != "" {
		oneshotParams["detection_context"] = map[string]any{"cwd": oneshotCWD}
	}
	createResult, err := client.Call("session.create", oneshotParams)
	if err != nil {
		return "", fmt.Errorf("failed to create oneshot session: %w", err)
	}

	var createMap map[string]any
	if err := json.Unmarshal(createResult, &createMap); err != nil {
		return "", fmt.Errorf("failed to parse create response: %w", err)
	}

	if sessID, ok := createMap["id"].(string); ok && sessID != "" {
		return sessID, nil
	}

	return "", fmt.Errorf("failed to get session ID from create response")
}

// F-04 FIX: resolveProjectByName looks up a project by name via the project.list RPC.
// Returns the project ID and local_path. Returns an error if the project is not found.
func resolveProjectByName(client transport.Client, name string) (projectID, projectPath string, err error) {
	rawResult, err := client.Call("project.list", map[string]any{})
	if err != nil {
		return "", "", fmt.Errorf("failed to list projects: %w", err)
	}

	var resultMap map[string]any
	if err := json.Unmarshal(rawResult, &resultMap); err != nil {
		return "", "", fmt.Errorf("failed to parse project list: %w", err)
	}

	projects, ok := resultMap["projects"].([]any)
	if !ok {
		return "", "", fmt.Errorf("project %q not found", name)
	}

	for _, p := range projects {
		proj, ok := p.(map[string]any)
		if !ok {
			continue
		}
		if pname, ok := proj["name"].(string); ok && pname == name {
			id, _ := proj["id"].(string)
			path, _ := proj["local_path"].(string)
			if id != "" {
				return id, path, nil
			}
		}
	}
	return "", "", fmt.Errorf("project %q not found", name)
}

// F-04 FIX: createFlaggedSession creates a new session with project and/or fence
// overrides applied at creation time.
func createFlaggedSession(client transport.Client, name, projectID, projectPath string, noFence bool) (string, error) {
	createParams := map[string]any{
		"name": name,
		// Creation stamp (session-origin-views leaf 02): the CLI chat
		// surface declares C1 origin "cli"; leaf 03 consumes it.
		"origin": "cli",
	}
	// The client's CWD becomes the session's detection-context directory, the
	// last session-bound source in the working-directory precedence
	// (worktree > project > detection CWD). Without it a session with no
	// project runs pathless and every filesystem tool fails.
	sessionCWD := chatCwd
	if sessionCWD == "" {
		if wd, wdErr := os.Getwd(); wdErr == nil {
			sessionCWD = wd
		}
	}
	if sessionCWD != "" {
		createParams["detection_context"] = map[string]any{"cwd": sessionCWD}
	}
	if projectID != "" {
		createParams["project_id"] = projectID
	}
	if projectPath != "" {
		createParams["project_path"] = projectPath
	}
	if noFence {
		createParams["no_fence"] = true
	}

	createResult, err := client.Call("session.create", createParams)
	if err != nil {
		return "", fmt.Errorf("failed to create session: %w", err)
	}

	var createMap map[string]any
	if err := json.Unmarshal(createResult, &createMap); err != nil {
		return "", fmt.Errorf("failed to parse create response: %w", err)
	}

	if sessID, ok := createMap["id"].(string); ok && sessID != "" {
		return sessID, nil
	}
	return "", fmt.Errorf("failed to get session ID from create response")
}

// markSessionEndReason records a C-G1 close-path end_reason on a session via
// the session.set_end_reason RPC (best-effort CLI surfacing).
func markSessionEndReason(client transport.Client, sessionID, reason string) error {
	params := map[string]string{
		"session_id": sessionID,
		"end_reason": reason,
	}
	_, err := client.Call("session.set_end_reason", params)
	return err
}

// F-04 FIX: applyProjectToSession binds a project to an existing session via RPC.
func applyProjectToSession(client transport.Client, sessionID, projectID, projectPath string) error {
	params := map[string]string{
		"session_id": sessionID,
		"project_id": projectID,
	}
	_, err := client.Call("project.set", params)
	if err != nil {
		return fmt.Errorf("failed to set project on session: %w", err)
	}
	return nil
}

// F-04 FIX: applyNoFenceToSession disables fencing on an existing session
// via the session.set_nofence RPC.
func applyNoFenceToSession(client transport.Client, sessionID string) error {
	params := map[string]any{
		"session_id": sessionID,
		"no_fence":   true,
	}
	_, err := client.Call("session.set_nofence", params)
	if err != nil {
		return fmt.Errorf("failed to set no_fence on session: %w", err)
	}
	return nil
}

// chatWithSession sends a message to an existing session after validating it
// exists. It is the thin no-project wrapper used by callers that have no
// resolved project binding; the --session-create + --project path goes through
// chatWithSessionWithProject so the resolved project reaches session.create.
func chatWithSession(client transport.Client, sessionID, message string) error {
	return chatWithSessionWithProject(client, sessionID, message, "", "")
}

// chatWithSessionWithProject is chatWithSession with the project binding
// resolved by runChat. projectID/projectPath must be the RESOLVED values from
// resolveProjectByName (not the raw --project flag name); the daemon looks up
// project_id by ID at session.create, so passing the name silently drops the
// binding and leaves the session bound to the CWD.
//
// 09-cli-affordances task 4: a missing session is a hard error whose text
// suggests --session-create (typo safety — never auto-create). With the
// flag set, the named session is created via session.create before send,
// carrying both resolved project fields.
func chatWithSessionWithProject(client transport.Client, sessionID, message, projectID, projectPath string) error {
	// Verify session exists
	getParams := map[string]string{"id": sessionID}
	rawResult, err := client.Call("session.get", getParams)
	if err != nil {
		// A transport-level failure may mean the daemon has no
		// session.get responder for unknown ids; fall through to the
		// same create-or-error decision below.
		rawResult = nil
	}

	sessionExists := false
	if rawResult != nil {
		var resultMap map[string]any
		if json.Unmarshal(rawResult, &resultMap) == nil {
			if errMsg, ok := resultMap["error"].(string); !ok || errMsg == "" {
				sessionExists = true
			}
		}
	}

	if !sessionExists {
		if !chatSessionCreate {
			return fmt.Errorf("session %q not found; pass --session-create to create it on first use", sessionID)
		}
		sid, cerr := createFlaggedSession(client, sessionID, projectID, projectPath, chatNoFence)
		if cerr != nil {
			return fmt.Errorf("failed to create session %q (--session-create): %w", sessionID, cerr)
		}
		if sid != "" && sid != sessionID {
			// The daemon minted its own id; the named session was
			// not created under the requested id. Surface the real
			// id so the user can target it.
			sessionID = sid
			fmt.Printf("created session %s\n", sid)
		}
	}

	// Session exists - send the async turn (chat.submit + await turn.terminal).
	opts, err := chatOptsFromFlags()
	if err != nil {
		return err
	}
	return submitChatTurn(client, message, sessionID, opts)
}

// runChatTurn executes one async chat turn and returns the reply text for
// the caller to print. It is the oneshot path's entry into submitAndAwait
// (the session path goes through chatWithSession → submitChatTurn directly).
func runChatTurn(client transport.Client, message, sessionID string) (string, error) {
	opts, err := chatOptsFromFlags()
	if err != nil {
		return "", err
	}
	res, err := submitAndAwait(context.Background(), client, message, sessionID, opts)
	if err != nil {
		return "", err
	}
	if res.Error != "" {
		return "", fmt.Errorf("%s", res.Error)
	}
	return res.Reply, nil
}

// chatOptsFromFlags builds chatOpts from the parsed CLI flags. It validates
// --await so a typo fails loudly instead of silently falling back to "wait".
func chatOptsFromFlags() (chatOpts, error) {
	switch chatAwait {
	case "", "wait", "off":
		return chatOpts{Await: chatAwait}, nil
	default:
		return chatOpts{}, fmt.Errorf("--await must be \"wait\" or \"off\", got %q", chatAwait)
	}
}

// openTUIToSession opens the TUI targeted to a specific session.
func openTUIToSession(sessionID string) error {
	return runTUIWithSession(chatCwd, sessionID)
}

func runTUI(cwd string) error {
	return runTUIWithSession(cwd, "")
}

func runTUIWithSession(cwd, sessionID string) error {
	// The TUI requires RPC for event streaming and real-time updates.
	// HTTP transport is not yet supported by the TUI.
	if transportFlag == "http" {
		return fmt.Errorf("TUI does not yet support --transport=http; use the default RPC transport or the Flutter web UI")
	}
	app := tui.NewApp(getSocketPath(), cwd)
	// Wire the leaf 08 client audio shim into /voice (leaf 13a); the
	// TUI itself stays voice-package-free (import cycle).
	wireTUIVoiceDialer(app)
	if sessionID != "" {
		app.SetTargetSession(sessionID)
	}
	p := tea.NewProgram(app)
	_, err := p.Run()
	return err
}
