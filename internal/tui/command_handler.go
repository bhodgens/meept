package tui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	tea "charm.land/bubbletea/v2"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/tui/commands"
	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
)

// CommandResult represents the result of executing a command.
type CommandResult struct {
	// Output is the text to display to the user.
	Output string
	// IsError indicates if the output is an error message.
	IsError bool
	// ClearConversation indicates the conversation should be cleared.
	ClearConversation bool
	// RetryLast indicates the last message should be retried.
	RetryLast bool
	// UndoLast indicates the last exchange should be removed.
	UndoLast bool
	// ToggleVimMode indicates vim mode should be toggled.
	ToggleVimMode bool
	// SetProjectID requests the app to switch the current session's project.
	SetProjectID string
	// RefreshProject requests the app to re-fetch project info (e.g. after rename).
	RefreshProject bool
	// NewSession requests the app to create and switch to a brand-new
	// session (parity with the GUI's /new).
	NewSession bool
	// ArmVoiceHaruPoll requests the app to arm the voice session
	// model's voice.local.events poll chain (the haru telemetry
	// wiring, plan 20261129-haru-voice-leg leaf 06 T3). Set by a
	// successful /voice start; App.Update turns it into the model's
	// StartHaruPoll command (a no-op when no session is live).
	ArmVoiceHaruPoll bool
	// OpenThemePicker requests the app to show the /theme picker modal
	// (theme-variants leaf 03, C3 bare form). Nothing is persisted or
	// applied until the user selects a variant.
	OpenThemePicker bool
	// Repaint requests the app to resend the C7 repaint trigger
	// (tui.RepaintCmd) after a successful live theme swap, so the new
	// palette renders in the same session without a restart.
	Repaint bool
	// SwitchSessionID requests the app to switch to (and reload the
	// session list for) this session id. Set by /fork so the fork becomes
	// the active session, matching the GUI (E-01).
	SwitchSessionID string
	// ToggleSteer requests the app toggle steer mode via the shared
	// toggleSteer helper (mirrors ctrl+s). Set by /steer.
	ToggleSteer bool
	// CycleVerbosity requests the app cycle verbosity 0..2 via the shared
	// cycleVerbosity helper (mirrors ctrl+v). Set by bare /verbose.
	CycleVerbosity bool
	// SetVerbosity requests the app set verbosity to an explicit level
	// (0 quiet, 1 normal, 2 verbose) via the shared setVerbosity helper.
	// Nil when unset. Set by /verbose <level>.
	SetVerbosity *int
	// ToggleTTS requests the app toggle TTS via the shared toggleTTS
	// helper (mirrors ctrl+t). Set by /tts.
	ToggleTTS bool
}

// CommandResultMsg is a bubbletea message containing a command result.
type CommandResultMsg struct {
	Result *CommandResult
}

// CommandHandler handles execution of slash commands.
type CommandHandler struct {
	rpc          *RPCClient
	getChatModel func() *models.ChatModel
	getProjectID func() string
	getSessionID func() string
	skillCommand *commands.SkillCommand
	notifier     NotificationToggler
	voice        *models.VoiceSessionModel
	theme        themeState
}

// NotificationToggler lets slash commands toggle Do-Not-Disturb mode on the
// TUI's NotificationManager without taking a direct dependency on the
// components package.
type NotificationToggler interface {
	IsDoNotDisturb() bool
	SetDoNotDisturb(bool)
}

// CommandHandlerOption configures a CommandHandler.
type CommandHandlerOption func(*CommandHandler)

// WithChatModelGetter sets the chat model getter function.
func WithChatModelGetter(fn func() *models.ChatModel) CommandHandlerOption {
	return func(h *CommandHandler) {
		h.getChatModel = fn
	}
}

// WithProjectIDGetter sets a function that returns the current project ID.
func WithProjectIDGetter(fn func() string) CommandHandlerOption {
	return func(h *CommandHandler) {
		h.getProjectID = fn
	}
}

// WithSessionIDGetter sets a function that returns the current session ID
// (used by /usage to fetch the current-session token/cost block via the
// usage.session RPC, session-fidelity C-D4).
func WithSessionIDGetter(fn func() string) CommandHandlerOption {
	return func(h *CommandHandler) {
		h.getSessionID = fn
	}
}

// WithNotificationToggler wires a DND toggle target (typically the TUI's
// NotificationManager) so the /dnd command can flip suppression at runtime.
func WithNotificationToggler(t NotificationToggler) CommandHandlerOption {
	return func(h *CommandHandler) {
		if t != nil {
			h.notifier = t
		}
	}
}

// WithSkillLister enables the /skill slash command by wiring an RPC-backed
// lister. The lister is only meaningful when an RPC client is present;
// passing a non-nil lister with no RPC has no effect.
func WithSkillLister(lister commands.SkillLister) CommandHandlerOption {
	return func(h *CommandHandler) {
		if h.rpc == nil || lister == nil {
			return
		}
		h.skillCommand = commands.NewSkillCommand(lister)
	}
}

// NewCommandHandler creates a new command handler with the given options.
func NewCommandHandler(rpc *RPCClient, opts ...CommandHandlerOption) *CommandHandler {
	h := &CommandHandler{
		rpc: rpc,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Execute executes a slash command and returns a bubbletea command.
func (h *CommandHandler) Execute(cmd *SlashCommand) tea.Cmd {
	return func() tea.Msg {
		result := h.executeSync(cmd)
		return CommandResultMsg{Result: result}
	}
}

// executeSync executes a command synchronously and returns the result.
func (h *CommandHandler) executeSync(cmd *SlashCommand) *CommandResult {
	if cmd == nil {
		return &CommandResult{
			Output:  "invalid command",
			IsError: true,
		}
	}

	// Check if this is the /skill command first (it uses a dedicated handler
	// with RPC-backed skill listing, separate from the other builtins).
	if cmd.Name == "skill" {
		if h.skillCommand == nil {
			return &CommandResult{
				Output:  "skill system not available (daemon not connected)",
				IsError: true,
			}
		}
		result := h.skillCommand.Execute(cmd.Args)
		return &CommandResult{
			Output:  result.Output,
			IsError: result.IsError,
		}
	}

	// Check if this is a built-in command
	if IsBuiltin(cmd.Name) {
		return h.executeBuiltin(cmd)
	}

	// Try template invocation via RPC
	if h.rpc != nil && h.rpc.IsConnected() {
		result, err := h.rpc.InvokeTemplate(cmd.Name, cmd.Args)
		if err == nil {
			return &CommandResult{Output: result}
		}
		// If the error indicates template not found, fall through to the
		// unknown command error. Log other errors but don't block the user.
		if !isTemplateNotFoundError(err) {
			return &CommandResult{
				Output:  fmt.Sprintf("template invocation failed: %v", err),
				IsError: true,
			}
		}
	}

	// Not a builtin, skill, or template
	return &CommandResult{
		Output:  fmt.Sprintf("unknown command: /%s", cmd.Name),
		IsError: true,
	}
}

// executeBuiltin executes a built-in command.
func (h *CommandHandler) executeBuiltin(cmd *SlashCommand) *CommandResult {
	switch cmd.Name {
	case "help":
		return h.executeHelp(cmd.Args)
	case "new":
		return h.executeNew()
	case "fork":
		return h.executeFork(cmd.Args)
	case "clear":
		return h.executeClear()
	case "retry":
		return h.executeRetry()
	case "undo":
		return h.executeUndo()
	case "usage":
		return h.executeUsage()
	case "stop":
		return h.executeStop()
	case "status":
		return h.executeStatus()
	case "intake":
		return h.executeIntake()
	case "theme":
		return h.executeTheme(cmd.Args)
	case "voice":
		return h.executeVoice(cmd.Args)
	case CmdTasks:
		return h.executeTasks(cmd.Args)
	case "task":
		// /task is the documented alias of /tasks (docs/reference/cli.md):
		// both list tasks. Registered in sharedclient.builtinCommands, so
		// it must be handled here or IsBuiltin gates it into the
		// "unknown command" default.
		return h.executeTasks(cmd.Args)
	case "cancel":
		return h.executeCancel(cmd.Args)
	case "amend":
		return h.executeAmend(cmd.Args)
	case "interrupt":
		return h.executeInterrupt(cmd.Args)
	case "vim":
		return h.executeVim()
	case "diff":
		return h.executeDiff()
	case "model":
		return h.executeModel(cmd.Args)
	case "compact":
		return h.executeCompact()
	case "edit":
		return h.executeEdit(cmd.Args)
	case "plan":
		return h.executePlan(cmd.Args)
	case "review":
		return h.executeReview()
	case "project":
		return h.executeProject(cmd.Args)
	case "dnd":
		return h.executeDnd(cmd.Args)
	case "remember":
		return h.executeRemember(cmd.Args)
	case "implement-improvements", "improvements":
		return h.executeImplementImprovements(cmd.Args)
	case "prompts":
		return h.executePrompts(cmd.Args)
	case "dispatch":
		return h.handleDispatchCommand(cmd.Args)
	case "debugsession":
		return h.executeDebugSession()
	case "session":
		return h.executeSession()
	case "worktree":
		return h.executeWorktree(cmd.Args)
	case "eval":
		return h.executeEval(cmd.Args)
	case "facts":
		return h.executeFacts(cmd.Args)
	case "steer":
		return h.executeSteer(cmd.Args)
	case "verbose":
		return h.executeVerbose(cmd.Args)
	case "tts":
		return h.executeTTS(cmd.Args)
	default:
		return &CommandResult{
			Output:  fmt.Sprintf("unknown command: %s", cmd.Name),
			IsError: true,
		}
	}
} // executeHelp shows help for commands.
func (h *CommandHandler) executeHelp(args []string) *CommandResult {
	if len(args) > 0 {
		// Help for specific command
		return h.helpForCommand(args[0])
	}

	// General help
	var sb strings.Builder
	sb.WriteString("available commands:\n\n")
	sb.WriteString("  /help [command]     show help for commands\n")
	sb.WriteString("  /new                create a new session (kept history)\n")
	sb.WriteString("  /fork [message-id] [name] fork the session (default: leaf; a name alone forks the leaf)\n")
	sb.WriteString("  /clear              clear the current conversation in place\n")
	sb.WriteString("  /retry              retry last response\n")
	sb.WriteString("  /undo               remove last exchange\n")
	sb.WriteString("  /usage              show daemon + session token/cost usage\n")
	sb.WriteString("  /stop               stop current session's work\n")
	sb.WriteString("  /status             show platform health status\n")
	sb.WriteString("  /vim                toggle vim-style keybindings\n")
	sb.WriteString("  /cancel <id>        cancel a task by ID\n")
	sb.WriteString("  /amend <id> <type>  submit amendment to task\n")
	sb.WriteString("  /interrupt <id>     interrupt a running task\n")
	sb.WriteString("  /tasks              list all tasks\n")
	sb.WriteString("  /diff               show git diff of changes\n")
	sb.WriteString("  /model [name]       show or switch model\n")
	sb.WriteString("  /compact            compact conversation context\n")
	sb.WriteString("  /edit <path>        open file in system editor\n")
	sb.WriteString("  /plan               enter planning mode\n")
	sb.WriteString("  /review             review current changes\n")
	sb.WriteString("  /project [subcmd]   manage projects (list, set, add, sync, status, rename)\n")
	sb.WriteString("  /skill [name|search <q>] list, show, or search skills\n")
	sb.WriteString("  /dnd [on|off]       toggle or set do-not-disturb (suppresses toasts)\n")
	sb.WriteString("  /theme [name]       pick or set the ui theme live (no restart)\n")
	sb.WriteString("  /remember <rule>    save a proposed improvement to the queue\n")
	sb.WriteString("  /implement-improvements [list|apply <id>|skip <id>]\n")
	sb.WriteString("                      review and apply or skip pending proposals\n")
	sb.WriteString("  /prompts [list|show <name>|validate]\n")
	sb.WriteString("                      browse prompt templates (planner, orchestrator, reflection)\n")
	sb.WriteString("  /dispatch <node> <agent> <task>\n")
	sb.WriteString("                      submit a task to a remote cluster node\n")
	sb.WriteString("  /dispatch status <jobID>\n")
	sb.WriteString("                      query dispatch job status\n")
	sb.WriteString("  /dispatch results <jobID>\n")
	sb.WriteString("                      fetch dispatch job results\n")
	sb.WriteString("  /voice <emp>|stop|list\n")
	sb.WriteString("                      start, stop, or list local voice sessions\n")
	sb.WriteString("  /steer [on|off]     toggle steer mode (requires an active agent)\n")
	sb.WriteString("  /verbose [level]    cycle or set verbosity (quiet|normal|verbose|0|1|2)\n")
	sb.WriteString("  /tts [on|off]       toggle text-to-speech\n")

	return &CommandResult{Output: sb.String()}
}

// helpForCommand shows help for a specific command.
func (h *CommandHandler) helpForCommand(name string) *CommandResult {
	helpTexts := map[string]string{
		"help": `usage: /help [command]

show help information. without arguments, lists all commands.
with a command name, shows detailed help for that command.`,

		"new": `usage: /new

create a brand-new session. the current session's history is kept
under its own session; you switch to an empty one. same as the
gui's /new. use /clear to wipe the current conversation in place.`,

		"fork": `usage: /fork [message-id] [name]
                /fork [name]

fork the current session into a new session and switch to the fork.
without arguments, forks at the current leaf message (the latest message
in the session). with a positive message id, forks at that message
instead. a first argument that is not a number is the new session's
name, and the fork lands at the leaf message; words after a message id
join the name.

examples:
  /fork                  fork at the leaf message
  /fork 9                fork at message 9
  /fork 9 my-fork        fork at message 9 with name "my-fork"
  /fork my-fork          fork at the leaf message with name "my-fork"`,

		"clear": `usage: /clear

clear the current conversation in place (the session and its
history remain). use /new to create a brand-new session instead.`,

		"retry": `usage: /retry

retry the last response. removes the last assistant message and
re-sends the last user message to get a new response.`,

		"undo": `usage: /undo

remove the last exchange. removes both the last user message and
the last assistant response from the conversation.`,

		"usage": `usage: /usage

show token usage and cost statistics for the current session
and overall daemon totals.`,

		"stop": `usage: /stop

stop all work for the current session. stops any active agent workers
processing tasks for this session.`,

		"status": `usage: /status

show comprehensive platform health status including:
  - Agent workers: status, model, current tool
  - Running tasks: tasks in progress
  - Memory usage: memory store statistics
  - Daemon status: uptime, tokens used, budget used`,

		"vim": `usage: /vim

toggle vim-style keybindings in the chat input. when enabled,
use vim keys for navigation (h/j/k/l) and modal editing.`,

		"theme": `usage: /theme [name]

without a name, open the theme picker listing every registry variant
with the current one highlighted. with a name, apply that variant live
in this session (no restart) and persist rendering.ui_theme to
client.json5. unknown names error listing the valid variants and leave
the config untouched.`,

		"tasks": `usage: /tasks [state]

list tasks with their current status. optionally filter by state.

examples:
  /tasks              list all tasks
  /tasks running      list only running tasks
  /tasks pending      list only pending tasks`,

		"cancel": `usage: /cancel <task-id>

cancel a task by ID. stops any in-flight work for the task.

examples:
  /cancel task-123    cancel specific task
  /cancel             list recent active tasks`,

		"amend": `usage: /amend <task-id> <type> [content]

submit an amendment to modify a task in progress.

amendment types:
  inject_context  - add context to the task
  skip_step       - skip a step (requires step_id)
  add_step        - add a new step (requires description)
  reprioritize    - reorder steps (requires step_ids)
  change_agent    - reassign step to different agent

examples:
  /amend task-123 inject_context "skip testing"
  /amend task-123 skip_step step-456
  /amend task-123 add_step "write tests"`,

		"interrupt": `usage: /interrupt <task-id> [reason]

interrupt a running task. sends an interrupt signal to the task,
causing it to gracefully stop.

examples:
  /interrupt task-123          interrupt with default reason
  /interrupt task-123 wrong direction`,

		"diff": `usage: /diff

show git diff of the current working directory. displays both staged
and unstaged changes with file-level statistics.`,

		"model": `usage: /model [name]

show the current model or switch to a different one.
without arguments, displays the active model.

examples:
  /model              show current model
  /model gpt-4        switch to gpt-4`,

		"compact": `usage: /compact

compact the conversation context. reduces token usage by summarizing
older messages while preserving recent context and key information.`,

		"edit": `usage: /edit <file-path>

open a file in the system editor (uses $EDITOR, defaults to vi).

examples:
  /edit main.go       open main.go in editor
  /edit config.yaml   open config.yaml in editor`,

		"plan": `usage: /plan [request...]

forward a planning request to the agent through chat.submit: the
dispatcher's /plan route decomposes the task into steps and presents a
plan for review instead of executing. Bare /plan forwards the plan-mode
toggle. Sub-forms act directly:
  /plan approve <task-id>   approve a task awaiting approval
  /plan reject <task-id> <reason>  reject it (never executes)
  /plan confirm <plan-id>   confirm a completed plan`,

		"review": `usage: /review

review current changes in the working directory. shows a summary of
staged and unstaged git changes with file statistics.`,

		"project": `usage: /project [subcommand]

manage registered projects.

subcommands:
  (none)              show current project info
  list                list all registered projects
  set <path|name|id>  switch to a different project
  add <path|url>      register a new project
  sync                synchronize the current project (git pull)
  status              show git status of current project
  rename <name>       rename current project directory

examples:
  /project                        show project info
  /project list                   list all projects
  /project set myapp              switch to project named "myapp"
  /project add /home/user/myapp   add local project
  /project add https://github.com/org/repo.git
  /project sync                   sync current project
  /project status                 show project git status
  /project rename new-name        rename current project directory`,

		"skill": `usage: /skill [name|search <query>]

list available skills, show details for a specific skill, or search.

without arguments, lists all installed skills.
with a name, shows details (description, requires, tags, risk level).
with "search <query>", finds skills matching the query in name or description.

examples:
  /skill                          list all skills
  /skill code-review              show details for the "code-review" skill
  /skill search code              search for skills matching "code"`,

		"remember": `usage: /remember <rule or description>

queues a proposed improvement to .meept/improvements.md for later review.
proposals are not applied immediately. use /implement-improvements or
'meept improvements list' to review and apply queued proposals.

the text you provide becomes the proposed change against CLAUDE.md.
the justification is tagged "user-invoked /remember" and the proposal
gets confidence 0.9 so it surfaces prominently in the queue.

examples:
  /remember always run gofmt before committing go code
  /remember prefer table-driven tests for new validators`,

		"implement-improvements": `usage: /implement-improvements [list|apply <id>|skip <id>]

reviews queued improvement proposals in .meept/improvements.md.

without arguments (or with "list"): lists pending proposals with ids,
types, targets, confidence, and justification.

"apply <id>" writes the proposed change to its target file and marks the
proposal applied. propose-only targets (CLAUDE.md, AGENT.md, config/prompts)
are never auto-applied; the proposed change is echoed for manual review.

"skip <id>" marks a proposal as skipped without applying it.

examples:
  /implement-improvements              list pending proposals
  /implement-improvements apply ab12cd3 apply proposal with id ab12cd3
  /implement-improvements skip ab12cd3  skip proposal with id ab12cd3`,

		"prompts": `usage: /prompts [list|show <name>|validate]

browse and inspect the markdown prompt templates used by the planner,
orchestrator, and reflection subsystems. templates are discovered from a
4-tier hierarchy: project (.meept/prompts/) > user (~/.meept/prompts/)
> system (~/.config/meept/prompts/) > bundled (config/prompts/).

subcommands:
  list              list all discoverable templates (default)
  show <name>       show the content of one template
  validate          validate all templates parse as text/template

name can be a full path (planner/interview.md) or shorthand (interview).

to edit a template, use the CLI:
  meept prompts edit <name>

examples:
  /prompts                          list all templates
  /prompts show planner/decompose   show the decompose template
  /prompts validate                 validate all templates`,

		"voice": `usage: /voice <employee> [label] | /voice stop | /voice list

start, stop, and inspect local voice sessions for this machine.
  /voice eve          start a live local call with employee eve
  /voice eve desk     start it with a session label
  /voice stop         end the live call
  /voice list         show live calls (both legs)
while a call is live the status bar shows the employee, leg, and
call id. audio uses the leaf 08 client shim (mic via ffmpeg,
speaker via oto) when a dialer is wired; without it the session
is control-only.`,

		"steer": `usage: /steer [on|off]

toggle steer mode (mirror of ctrl+s). when on, the next message is sent
as a steering message to the running agent. requires an active agent;
otherwise refuses with "steer mode requires an active agent".`,

		"verbose": `usage: /verbose [quiet|normal|verbose|0|1|2]

without an argument, cycle progress verbosity (quiet -> normal -> verbose),
persisting chat.verbosity to client.json5 (mirror of ctrl+v). with an
argument, set that level explicitly (also persisted).`,

		"tts": `usage: /tts [on|off]

toggle text-to-speech (mirror of ctrl+t). when tts is unavailable in this
session, reports "tts unavailable".`,
	}

	if text, ok := helpTexts[name]; ok {
		return &CommandResult{Output: text}
	}

	return &CommandResult{
		Output:  fmt.Sprintf("no help available for: %s", name),
		IsError: true,
	}
}

// executeNew creates a brand-new session (GUI /new parity): the app handles
// the NewSession action by creating a session via the daemon and switching to
// it. The old conversation's history stays intact under its own session.
func (h *CommandHandler) executeNew() *CommandResult {
	return &CommandResult{
		Output:     "creating new session...",
		NewSession: true,
	}
}

// executeFork forks the current session into a new session via the
// session.fork RPC. Bare /fork forks at the session's leaf message (resolved
// from a single session.get); /fork <message-id> [name] forks at that message
// with an optional session name.
func (h *CommandHandler) executeFork(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	sessionID := ""
	if h.getSessionID != nil {
		sessionID = h.getSessionID()
	}
	if sessionID == "" && h.getChatModel != nil {
		if chat := h.getChatModel(); chat != nil {
			sessionID = chat.SessionID()
		}
	}
	if sessionID == "" {
		return &CommandResult{
			Output:  "no active session",
			IsError: true,
		}
	}

	var fromMessageID int64
	var name string
	leafFork := true
	if len(args) > 0 {
		// E-02: the first argument is a message id only when it parses as
		// a positive integer; any other first word is the new session's
		// name on a leaf fork (so `/fork my-name` names a leaf fork
		// instead of failing with "invalid message id").
		if id, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			if id <= 0 {
				return &CommandResult{
					Output:  fmt.Sprintf("invalid message id: %s", args[0]),
					IsError: true,
				}
			}
			fromMessageID = id
			leafFork = false
			name = strings.Join(args[1:], " ")
		} else {
			name = strings.Join(args, " ")
		}
	}
	if leafFork {
		sess, err := h.rpc.GetSession(sessionID)
		if err != nil {
			return &CommandResult{
				Output:  fmt.Sprintf("failed to get session: %v", err),
				IsError: true,
			}
		}
		if sess == nil || sess.LeafMessageID == nil || *sess.LeafMessageID == 0 {
			return &CommandResult{
				Output:  "no messages to fork",
				IsError: true,
			}
		}
		fromMessageID = *sess.LeafMessageID
	}

	newSessionID, err := h.rpc.ForkSession(sessionID, fromMessageID, name)
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to fork session: %v", err),
			IsError: true,
		}
	}
	return &CommandResult{
		Output: fmt.Sprintf("forked session %s", newSessionID),
		// E-01: the fork becomes the active session, matching the GUI
		// (session_column.dart sets activeSessionProvider to the fork).
		SwitchSessionID: newSessionID,
	}
}

// executeClear clears the current conversation in place.
func (h *CommandHandler) executeClear() *CommandResult {
	return &CommandResult{
		Output:            "conversation cleared",
		ClearConversation: true,
	}
}

// executeRetry retries the last response.
func (h *CommandHandler) executeRetry() *CommandResult {
	if h.getChatModel == nil {
		return &CommandResult{
			Output:  "retry not available",
			IsError: true,
		}
	}

	chat := h.getChatModel()
	if chat == nil {
		return &CommandResult{
			Output:  "chat model not available",
			IsError: true,
		}
	}

	if !chat.RetryLast() {
		return &CommandResult{
			Output:  "no message to retry",
			IsError: true,
		}
	}

	// Return special result that triggers re-send
	// The app will handle re-sending the message
	return &CommandResult{
		Output:    "retrying last message...",
		RetryLast: true,
	}
}

// executeUndo removes the last exchange.
func (h *CommandHandler) executeUndo() *CommandResult {
	if h.getChatModel == nil {
		return &CommandResult{
			Output:  "undo not available",
			IsError: true,
		}
	}

	chat := h.getChatModel()
	if chat == nil {
		return &CommandResult{
			Output:  "chat model not available",
			IsError: true,
		}
	}

	if !chat.UndoLast() {
		return &CommandResult{
			Output:  "no exchange to undo",
			IsError: true,
		}
	}

	return &CommandResult{
		Output:   "last exchange removed",
		UndoLast: true,
	}
}

// executeUsage shows usage statistics aggregated from session and child tasks.
func (h *CommandHandler) executeUsage() *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	// Get daemon status for overall totals
	status, err := h.rpc.Status()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to get daemon status: %v", err),
			IsError: true,
		}
	}

	var sb strings.Builder
	sb.WriteString("usage statistics:\n\n")
	sb.WriteString("daemon totals:\n")
	fmt.Fprintf(&sb, "  tokens used:     %d\n", status.TokensUsed)
	fmt.Fprintf(&sb, "  tokens remaining: %d\n", status.TokensRemaining)
	fmt.Fprintf(&sb, "  budget used:     $%.4f\n", status.BudgetUsed)
	fmt.Fprintf(&sb, "  budget remaining: $%.4f\n", status.BudgetRemaining)

	if h.getSessionID != nil {
		if sessionID := h.getSessionID(); sessionID != "" {
			sb.WriteString("\n")
			h.writeSessionUsage(&sb, sessionID)
		}
	}

	sb.WriteString("\n")

	return &CommandResult{Output: sb.String()}
}

// writeSessionUsage appends the C-D4 current-session token/cost block to sb,
// fetched over RPC usage.session. Failures degrade to a single note so /usage
// still prints the daemon totals.
func (h *CommandHandler) writeSessionUsage(sb *strings.Builder, sessionID string) {
	usage, err := h.rpc.UsageSession(sessionID)
	if err != nil {
		fmt.Fprintf(sb, "current session (%s): usage unavailable: %v\n", sessionID, err)
		return
	}
	name := sessionID
	if usage.SessionID != "" {
		name = usage.SessionID
	}
	t := usage.Totals
	fmt.Fprintf(sb, "current session (%s):\n", name)
	fmt.Fprintf(sb, "  calls:            %d\n", t.Calls)
	fmt.Fprintf(sb, "  tokens in:        %d\n", t.InputTokens)
	fmt.Fprintf(sb, "  tokens out:       %d\n", t.OutputTokens)
	fmt.Fprintf(sb, "  cached tokens:    %d\n", t.CachedTokens)
	fmt.Fprintf(sb, "  reasoning tokens: %d\n", t.ReasoningTokens)
	fmt.Fprintf(sb, "  cost:             $%.4f (estimated $%.4f, provider reported $%.4f, unpriced $%.4f)\n",
		t.CostUSD, t.Estimated, t.ProviderReported, t.Unpriced)
}

// executeStop stops all work for the current session.
func (h *CommandHandler) executeStop() *CommandResult {
	// The actual stop is handled by the app since it has session context
	// Return a signal that stop was requested
	return &CommandResult{
		Output: "stop requested - use ctrl+c to stop current work",
	}
}

// executeStatus shows comprehensive platform health status.
func (h *CommandHandler) executeStatus() *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	var sb strings.Builder

	// Get daemon status
	status, err := h.rpc.Status()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to get daemon status: %v", err),
			IsError: true,
		}
	}

	// Get agent workers
	workers, err := h.rpc.ListWorkers()
	if err != nil {
		workers = nil
	}

	// Get running tasks
	tasksResp, err := h.rpc.ListTasksExtended()
	var tasks []types.TaskExtended
	if err == nil {
		tasks = tasksResp.Tasks
	}

	// Build status output
	sb.WriteString("platform status:\n\n")

	// Daemon status
	sb.WriteString("daemon:\n")
	uptime := int(status.UptimeSeconds)
	hours := uptime / 3600
	mins := (uptime % 3600) / 60
	secs := uptime % 60
	fmt.Fprintf(&sb, "  uptime:        %dh %dm %ds\n", hours, mins, secs)
	fmt.Fprintf(&sb, "  model:         %s\n", coalesce(status.Model, status.DefaultModel, "(not set)"))
	fmt.Fprintf(&sb, "  tokens used:   %d\n", status.TokensUsed)
	fmt.Fprintf(&sb, "  budget used:   $%.4f\n", status.BudgetUsed)

	// Agent workers
	sb.WriteString("\nagent workers:\n")
	if workers == nil || len(workers.Workers) == 0 {
		sb.WriteString("  no active workers\n")
	} else {
		fmt.Fprintf(&sb, "  %d active:\n", len(workers.Workers))
		for _, w := range workers.Workers {
			id := truncate(w.ID, 8)
			tool := ""
			if w.CurrentTool != "" {
				tool = fmt.Sprintf(" [%s]", truncate(w.CurrentTool, 20))
			}
			fmt.Fprintf(&sb, "    %s: %s%s\n", id, w.State, tool)
		}
	}

	// Running tasks
	sb.WriteString("\ntasks:\n")
	runningTasks := filterRunningTasks(tasks)
	if len(runningTasks) == 0 {
		sb.WriteString("  no running tasks\n")
	} else {
		fmt.Fprintf(&sb, "  %d running:\n", len(runningTasks))
		for _, t := range runningTasks {
			name := coalesce(t.Name, truncate(t.ID, 12), "unnamed")
			progress := ""
			if t.TotalJobs > 0 {
				progress = fmt.Sprintf(" [%d/%d]", t.CompletedJobs, t.TotalJobs)
			}
			fmt.Fprintf(&sb, "    %s: %s%s\n", t.State, name, progress)
		}
	}

	return &CommandResult{Output: sb.String()}
}

// filterRunningTasks returns tasks that are in a running state.
func filterRunningTasks(tasks []types.TaskExtended) []types.TaskExtended {
	var running []types.TaskExtended
	for _, t := range tasks {
		switch t.State {
		case StatePlanning, StateExecuting, StateProcessing, "pending":
			running = append(running, t)
		}
	}
	return running
}

// truncate truncates a string to maxLen, adding ... if truncated.
func truncate(str string, maxLen int) string {
	if len(str) <= maxLen {
		return str
	}
	if maxLen <= 3 {
		return str[:maxLen]
	}
	return str[:maxLen-3] + "..."
}

// coalesce returns the first non-empty string from the given list.
func coalesce(strs ...string) string {
	for _, s := range strs {
		if s != "" {
			return s
		}
	}
	if len(strs) > 0 {
		return strs[len(strs)-1]
	}
	return ""
}

// executeVim toggles vim mode in the chat input.
func (h *CommandHandler) executeVim() *CommandResult {
	if h.getChatModel == nil {
		return &CommandResult{
			Output:  "vim toggle not available",
			IsError: true,
		}
	}

	chat := h.getChatModel()
	if chat == nil {
		return &CommandResult{
			Output:  "chat model not available",
			IsError: true,
		}
	}

	// Toggle vim mode
	chat.ToggleVim()

	// Check current vim state for feedback message
	vimState := chat.VimState()
	var mode string
	if vimState != nil && vimState.Enabled {
		mode = "enabled"
	} else {
		mode = "disabled"
	}

	return &CommandResult{
		Output:        fmt.Sprintf("vim mode %s", mode),
		ToggleVimMode: true,
	}
}

// executeSteer implements /steer [on|off]. Bare form toggles; the explicit
// form sets. Requires an active agent (same guard as ctrl+s). The App
// performs the toggle through its shared toggleSteer helper so the key and
// the command cannot drift.
func (h *CommandHandler) executeSteer(args []string) *CommandResult {
	var chat *models.ChatModel
	if h.getChatModel != nil {
		chat = h.getChatModel()
	}
	if chat == nil || !chat.IsAgentActive() {
		return &CommandResult{
			Output:  "steer mode requires an active agent",
			IsError: true,
		}
	}
	want := !chat.IsSteerMode()
	if len(args) > 0 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "on", "true", "1", "yes":
			want = true
		case "off", "false", "0", "no":
			want = false
		default:
			return &CommandResult{
				Output:  fmt.Sprintf("invalid argument: %s (expected on|off)", args[0]),
				IsError: true,
			}
		}
	}
	if want == chat.IsSteerMode() {
		state := "off"
		if want {
			state = "on"
		}
		return &CommandResult{Output: fmt.Sprintf("steer mode: %s", state)}
	}
	return &CommandResult{ToggleSteer: true}
}

// executeVerbose implements /verbose [quiet|normal|verbose|0|1|2]. Bare form
// cycles 0..2 (the App's shared cycleVerbosity persists like ctrl+v); the
// explicit form sets the level via the App's shared setVerbosity.
func (h *CommandHandler) executeVerbose(args []string) *CommandResult {
	if len(args) == 0 {
		return &CommandResult{CycleVerbosity: true}
	}
	var level int
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "quiet", "0":
		level = 0
	case "normal", "1":
		level = 1
	case "verbose", "2":
		level = 2
	default:
		return &CommandResult{
			Output:  fmt.Sprintf("invalid verbosity: %s (expected quiet|normal|verbose|0|1|2)", args[0]),
			IsError: true,
		}
	}
	lv := level
	return &CommandResult{
		SetVerbosity: &lv,
		Output:       fmt.Sprintf("verbosity: %s", VerbosityLevel(level).String()),
	}
}

// executeTTS implements /tts [on|off]. Reports "tts unavailable" when no TTS
// manager is attached (mirrors ctrl+t's guard). The App performs the toggle
// through its shared toggleTTS helper.
func (h *CommandHandler) executeTTS(args []string) *CommandResult {
	var chat *models.ChatModel
	if h.getChatModel != nil {
		chat = h.getChatModel()
	}
	if chat == nil || !chat.IsTTSAvailable() {
		return &CommandResult{
			Output:  "tts unavailable",
			IsError: true,
		}
	}
	want := !chat.IsTTSEnabled()
	if len(args) > 0 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "on", "true", "1", "yes":
			want = true
		case "off", "false", "0", "no":
			want = false
		default:
			return &CommandResult{
				Output:  fmt.Sprintf("invalid argument: %s (expected on|off)", args[0]),
				IsError: true,
			}
		}
	}
	if want == chat.IsTTSEnabled() {
		state := "off"
		if want {
			state = "on"
		}
		return &CommandResult{Output: fmt.Sprintf("tts: %s", state)}
	}
	return &CommandResult{ToggleTTS: true}
}

// executeDnd toggles or sets do-not-disturb mode for TUI notifications.
// With no args it toggles; with "on"/"off" it sets the state explicitly.
func (h *CommandHandler) executeDnd(args []string) *CommandResult {
	if h.notifier == nil {
		return &CommandResult{
			Output:  "notification toggle unavailable",
			IsError: true,
		}
	}
	next := !h.notifier.IsDoNotDisturb()
	if len(args) > 0 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "on", "true", "1", "yes":
			next = true
		case "off", "false", "0", "no":
			next = false
		default:
			return &CommandResult{
				Output:  fmt.Sprintf("invalid argument: %s (expected on|off)", args[0]),
				IsError: true,
			}
		}
	}
	h.notifier.SetDoNotDisturb(next)
	state := "off"
	if next {
		state = "on"
	}
	// Also flip the daemon-side suppression so notifications are dropped at
	// the emitter, not just locally in this TUI session. Best-effort: if no
	// daemon connection exists, only local suppression applies.
	if h.rpc != nil && h.rpc.IsConnected() {
		raw, err := h.rpc.Call("notifications.set_dnd", map[string]bool{"enabled": next})
		if err != nil || raw == nil {
			return &CommandResult{
				Output:  fmt.Sprintf("do not disturb: %s (local only; daemon sync failed)", state),
				IsError: false,
			}
		}
	}
	return &CommandResult{
		Output: fmt.Sprintf("do not disturb: %s", state),
	}
}

// defaultRememberQueuePath is the MVP fallback path for /remember proposals
// when no reflection collector config is available on the TUI side. It matches
// the conventional .meept/ layout used elsewhere in the project.
const defaultRememberQueuePath = ".meept/improvements.md"

// executeRemember queues a user-typed improvement proposal. MVP: the proposal
// always targets CLAUDE.md with type project_instruction, since the user is
// supplying free-form rule text rather than a structured skill or prompt blob.
// The proposal is appended to the queue file at defaultRememberQueuePath.
// Review/application happens via /implement-improvements or
// `meept improvements list`.
func (h *CommandHandler) executeRemember(args []string) *CommandResult {
	input := strings.TrimSpace(strings.Join(args, " "))
	if input == "" {
		return &CommandResult{
			Output:  "usage: /remember <rule or description>",
			IsError: true,
		}
	}

	proposal := agent.ReflectionProposal{
		ID:            agent.GenerateProposalID(),
		Type:          "project_instruction",
		Target:        "CLAUDE.md",
		Change:        input,
		Justification: "user-invoked /remember",
		Confidence:    0.9,
		Source:        "manual:/remember",
	}

	queue := agent.NewExternalProposalQueue(defaultRememberQueuePath)
	if err := queue.Append(proposal); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to queue improvement: %v", err),
			IsError: true,
		}
	}

	return &CommandResult{
		Output: fmt.Sprintf(
			"saved to %s (id: %s). use /implement-improvements or 'meept improvements list' to review.",
			defaultRememberQueuePath, proposal.ID,
		),
	}
}

// executeImplementImprovements reviews pending improvement proposals from
// .meept/improvements.md. Subcommands: list (default), apply <id>, skip <id>.
// Mirrors the `meept improvements` CLI subcommands so the TUI is self-contained
// for proposal review without shelling out.
func (h *CommandHandler) executeImplementImprovements(args []string) *CommandResult {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	queue := agent.NewExternalProposalQueue(defaultRememberQueuePath)

	switch sub {
	case "list", "":
		return h.improvementsList(queue)
	case "apply":
		if len(args) < 2 {
			return &CommandResult{Output: "usage: /implement-improvements apply <id>", IsError: true}
		}
		return h.improvementsApply(queue, strings.TrimSpace(args[1]))
	case "skip":
		if len(args) < 2 {
			return &CommandResult{Output: "usage: /implement-improvements skip <id>", IsError: true}
		}
		return h.improvementsSkip(queue, strings.TrimSpace(args[1]))
	default:
		return &CommandResult{
			Output:  fmt.Sprintf("unknown subcommand: %s (expected list|apply <id>|skip <id>)", sub),
			IsError: true,
		}
	}
}

func (h *CommandHandler) improvementsList(queue *agent.ProposalQueueExternal) *CommandResult {
	pending, err := queue.ListPending()
	if err != nil {
		return &CommandResult{Output: fmt.Sprintf("failed to list proposals: %v", err), IsError: true}
	}
	if len(pending) == 0 {
		return &CommandResult{Output: "no pending proposals"}
	}
	var sb strings.Builder
	for _, p := range pending {
		fmt.Fprintf(&sb, "[%s] %s -> %s\n", p.ID, p.Type, p.Target)
		fmt.Fprintf(&sb, "  confidence: %.2f  source: %s\n", p.Confidence, p.Source)
		fmt.Fprintf(&sb, "  %s\n\n", p.Justification)
	}
	return &CommandResult{Output: strings.TrimRight(sb.String(), "\n")}
}

func (h *CommandHandler) improvementsApply(queue *agent.ProposalQueueExternal, id string) *CommandResult {
	pending, err := queue.ListPending()
	if err != nil {
		return &CommandResult{Output: fmt.Sprintf("list: %v", err), IsError: true}
	}
	var target *agent.ReflectionProposal
	for i := range pending {
		if pending[i].ID == id {
			target = &pending[i]
			break
		}
	}
	if target == nil {
		return &CommandResult{Output: fmt.Sprintf("proposal %s not found", id), IsError: true}
	}
	if agent.IsAlwaysProposeOnly(target.Target) {
		// Mirror CLI: propose-only targets reviewed manually; just echo the change.
		var sb strings.Builder
		fmt.Fprintf(&sb, "warning: %s is always propose-only; apply manually.\n", target.Target)
		fmt.Fprintf(&sb, "proposed change:\n%s\n", target.Change)
		return &CommandResult{Output: sb.String()}
	}
	if !agent.IsSafeTargetPath(target.Target) {
		return &CommandResult{
			Output:  fmt.Sprintf("refusing to apply: target path %q is unsafe (absolute or traverses above working directory)", target.Target),
			IsError: true,
		}
	}
	if err := os.WriteFile(target.Target, []byte(target.Change), 0o644); err != nil {
		return &CommandResult{Output: fmt.Sprintf("apply: %v", err), IsError: true}
	}
	if err := queue.MarkApplied(target.ID); err != nil {
		return &CommandResult{Output: fmt.Sprintf("mark applied: %v", err), IsError: true}
	}
	return &CommandResult{Output: fmt.Sprintf("applied: %s", target.Target)}
}

func (h *CommandHandler) improvementsSkip(queue *agent.ProposalQueueExternal, id string) *CommandResult {
	if err := queue.MarkSkipped(id); err != nil {
		return &CommandResult{Output: fmt.Sprintf("skip: %v", err), IsError: true}
	}
	return &CommandResult{Output: fmt.Sprintf("skipped: %s", id)}
}

// executePrompts provides a read-only browser for the 4-tier prompt template
// hierarchy. Subcommands: list (default), show <name>, validate.
// Edit is done via the CLI (`meept prompts edit <name>`).
func (h *CommandHandler) executePrompts(args []string) *CommandResult {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	switch sub {
	case "list", "":
		return h.promptsList()
	case "show":
		if len(args) < 2 {
			return &CommandResult{Output: "usage: /prompts show <name>", IsError: true}
		}
		return h.promptsShow(strings.TrimSpace(args[1]))
	case "validate":
		return h.promptsValidate()
	default:
		return &CommandResult{
			Output:  fmt.Sprintf("unknown subcommand: %s (expected list|show <name>|validate)", sub),
			IsError: true,
		}
	}
}

// promptsList lists all discoverable prompt templates using the local 4-tier
// hierarchy (no daemon connection required — templates are files on disk).
func (h *CommandHandler) promptsList() *CommandResult {
	entries := discoverPromptTemplates()
	if len(entries) == 0 {
		return &CommandResult{Output: "no prompt templates found"}
	}
	var sb strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&sb, "  %-40s  [%s]  %s\n", e.name, e.tier, e.source)
	}
	fmt.Fprintf(&sb, "\ntotal: %d templates\n", len(entries))
	fmt.Fprintf(&sb, "(use /prompts show <name> to inspect; meept prompts edit <name> to edit)\n")
	return &CommandResult{Output: strings.TrimRight(sb.String(), "\n")}
}

// promptsShow shows the content of one template.
func (h *CommandHandler) promptsShow(name string) *CommandResult {
	tier, full, content, ok := findPromptTemplate(name)
	if !ok {
		return &CommandResult{Output: fmt.Sprintf("template %q not found", name), IsError: true}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# source: %s (tier: %s)\n", full, tier)
	sb.Write(content)
	return &CommandResult{Output: strings.TrimRight(sb.String(), "\n")}
}

// promptsValidate validates all templates parse as text/template.
func (h *CommandHandler) promptsValidate() *CommandResult {
	entries := discoverPromptTemplates()
	if len(entries) == 0 {
		return &CommandResult{Output: "no prompt templates found"}
	}
	var sb strings.Builder
	failures := 0
	for _, e := range entries {
		if err := validatePromptFile(e.source); err != nil {
			fmt.Fprintf(&sb, "FAIL  %s  %v\n", e.name, err)
			failures++
			continue
		}
		fmt.Fprintf(&sb, "ok    %s\n", e.name)
	}
	if failures > 0 {
		fmt.Fprintf(&sb, "\n%d/%d templates failed validation\n", failures, len(entries))
		return &CommandResult{Output: strings.TrimRight(sb.String(), "\n"), IsError: true}
	}
	fmt.Fprintf(&sb, "\nall %d templates valid\n", len(entries))
	return &CommandResult{Output: strings.TrimRight(sb.String(), "\n")}
}

// promptEntry is a local discovery result for the TUI prompt browser.
type promptEntry struct {
	name   string
	tier   string
	source string
}

// discoverPromptTemplates walks the 4-tier hierarchy and returns
// de-duplicated entries (highest-priority tier wins). No daemon connection
// required.
func discoverPromptTemplates() []promptEntry {
	home, _ := os.UserHomeDir()
	tiers := []struct {
		label string
		dir   string
	}{
		{"project", ".meept/prompts"},
		{"user", filepath.Join(home, ".meept", "prompts")},
		{"system", filepath.Join(home, ".config", "meept", "prompts")},
		{"bundled", "config/prompts"},
	}
	seen := make(map[string]promptEntry)
	for _, tier := range tiers {
		var files []string
		// Best-effort walk: unreadable tier directories are simply absent
		// from the browser listing (tiers are optional by design).
		_ = filepath.Walk(tier.dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil //nolint:nilerr // listing a prompt tier is best-effort: an unreadable tier is skipped, not fatal
			}
			if !strings.HasSuffix(strings.ToLower(path), ".md") {
				return nil
			}
			rel, _ := filepath.Rel(tier.dir, path)
			rel = filepath.ToSlash(rel)
			files = append(files, rel)
			return nil
		})
		for _, rel := range files {
			if _, ok := seen[rel]; ok {
				continue
			}
			full := filepath.Join(tier.dir, rel)
			seen[rel] = promptEntry{name: rel, tier: tier.label, source: full}
		}
	}
	result := make([]promptEntry, 0, len(seen))
	for _, v := range seen {
		result = append(result, v)
	}
	for i := 1; i < len(result); i++ {
		for j := i; j > 0 && result[j-1].name > result[j].name; j-- {
			result[j], result[j-1] = result[j-1], result[j]
		}
	}
	return result
}

// findPromptTemplate walks tiers and returns the first match for name.
func findPromptTemplate(name string) (tier, fullPath string, content []byte, ok bool) {
	name = normalizePromptNameTUI(name)
	home, _ := os.UserHomeDir()
	tiers := []struct {
		label string
		dir   string
	}{
		{"project", ".meept/prompts"},
		{"user", filepath.Join(home, ".meept", "prompts")},
		{"system", filepath.Join(home, ".config", "meept", "prompts")},
		{"bundled", "config/prompts"},
	}
	for _, t := range tiers {
		full := filepath.Join(t.dir, name)
		body, err := os.ReadFile(full)
		if err == nil {
			return t.label, full, body, true
		}
	}
	return "", "", nil, false
}

// validatePromptFile reads and validates a template file.
func validatePromptFile(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	body := strings.TrimSpace(string(content))
	if body == "" {
		return fmt.Errorf("template is empty")
	}
	stripped := stripFrontmatterTUI(body)
	if _, err := template.New("validate").Parse(stripped); err != nil {
		return fmt.Errorf("parse error: %w", err)
	}
	return nil
}

// normalizePromptNameTUI converts shorthand to full relative path.
func normalizePromptNameTUI(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimPrefix(name, "/")
	if !strings.Contains(name, "/") {
		base := strings.TrimSuffix(name, ".md")
		return "planner/" + base + ".md"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		name += ".md"
	}
	return name
}

// stripFrontmatterTUI removes YAML frontmatter from body.
func stripFrontmatterTUI(body string) string {
	const marker = "---"
	if !strings.HasPrefix(body, marker+"\n") && !strings.HasPrefix(body, marker+"\r\n") {
		return body
	}
	rest := body[len(marker):]
	if strings.HasPrefix(rest, "\r\n") {
		rest = rest[2:]
	} else {
		rest = rest[1:]
	}
	searches := []string{
		"\n" + marker + "\n",
		"\r\n" + marker + "\r\n",
		"\n" + marker + "\r\n",
		"\r\n" + marker + "\n",
	}
	for _, s := range searches {
		if idx := strings.Index(rest, s); idx >= 0 {
			return rest[idx+len(s):]
		}
	}
	if strings.HasSuffix(rest, "\n"+marker) {
		return ""
	}
	if strings.HasSuffix(rest, "\r\n"+marker) {
		return ""
	}
	return body
}

// executeTasks lists tasks with their status.
func (h *CommandHandler) executeTasks(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	// Get all tasks
	tasksResp, err := h.rpc.ListTasksExtended()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to list tasks: %v", err),
			IsError: true,
		}
	}
	tasks := tasksResp.Tasks

	if len(tasks) == 0 {
		return &CommandResult{Output: "no tasks"}
	}

	var sb strings.Builder
	sb.WriteString("tasks:\n\n")

	// Filter by state if provided
	stateFilter := ""
	if len(args) > 0 {
		stateFilter = args[0]
	}

	count := 0
	for _, t := range tasks {
		// Apply state filter if specified
		if stateFilter != "" && !strings.EqualFold(t.State, stateFilter) {
			continue
		}

		name := coalesce(t.Name, truncate(t.ID, 12), "unnamed")
		progress := ""
		if t.TotalJobs > 0 {
			progress = fmt.Sprintf(" [%d/%d]", t.CompletedJobs, t.TotalJobs)
		}
		fmt.Fprintf(&sb, "  %s: %s%s\n", t.State, name, progress)
		count++
	}

	if count == 0 && stateFilter != "" {
		return &CommandResult{Output: fmt.Sprintf("no tasks in state: %s", stateFilter)}
	}

	return &CommandResult{Output: sb.String()}
}

// executeCancel cancels a task by ID.
func (h *CommandHandler) executeCancel(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) == 0 {
		return &CommandResult{
			Output:  "usage: /cancel <task-id> [reason]",
			IsError: true,
		}
	}

	taskID := args[0]

	// If no task ID provided, show recent active tasks
	if taskID == "" {
		return h.executeTasks([]string{StateExecuting, StatePlanning})
	}

	reason := ""
	if len(args) > 1 {
		reason = strings.Join(args[1:], " ")
	}

	if err := h.rpc.CancelTask(taskID); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to cancel task: %v", err),
			IsError: true,
		}
	}

	msg := fmt.Sprintf("task %s cancelled", taskID)
	if reason != "" {
		msg += ": " + reason
	}

	return &CommandResult{Output: msg}
}

// executeAmend submits an amendment to a task.
// usage: /amend <task-id> <type> [content]
// types: inject_context, skip_step, add_step, reprioritize, change_agent
func (h *CommandHandler) executeAmend(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) < 2 {
		return &CommandResult{
			Output:  "usage: /amend <task-id> <type> [content]\n\nsubmit an amendment to modify a task.\n\namendment types:\n  inject_context  - add context to the task\n  skip_step       - skip a step (requires step_id in content)\n  add_step        - add a new step (requires description in content)\n  reprioritize    - reorder steps (requires step_ids in content)\n  change_agent    - reassign step to different agent\n\nexamples:\n  /amend task-123 inject_context \"skip testing, go straight to deployment\"\n  /amend task-123 skip_step step-456\n  /amend task-123 add_step \"write unit tests\"",
			IsError: true,
		}
	}

	taskID := args[0]
	amendmentType := args[1]
	content := ""
	if len(args) > 2 {
		content = strings.Join(args[2:], " ")
	}

	// Validate amendment type
	validTypes := map[string]bool{
		"inject_context": true,
		"skip_step":      true,
		"add_step":       true,
		"reprioritize":   true,
		"change_agent":   true,
	}
	if !validTypes[amendmentType] {
		return &CommandResult{
			Output:  fmt.Sprintf("invalid amendment type: %s\n\nvalid types: inject_context, skip_step, add_step, reprioritize, change_agent", amendmentType),
			IsError: true,
		}
	}

	// Build amendment request and send via RPC bus publish
	amendmentReq := map[string]any{
		ParamTaskID: taskID,
		"type":      amendmentType,
		"content":   content,
	}

	result, err := h.rpc.Call("task.amend.submit", amendmentReq)
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to submit amendment: %v", err),
			IsError: true,
		}
	}

	// Parse the response for confirmation
	var resp struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to parse amendment response: %v", err),
			IsError: true,
		}
	}

	msg := fmt.Sprintf("amendment submitted:\n  id: %s\n  task: %s\n  type: %s", resp.ID, taskID, amendmentType)
	if resp.Message != "" {
		msg += "\n  " + resp.Message
	}
	if content != "" {
		msg += fmt.Sprintf("\n  content: %s", content)
	}

	return &CommandResult{Output: msg}
}

// executeInterrupt triggers an interrupt token for a task.
// usage: /interrupt <task-id> [reason]
func (h *CommandHandler) executeInterrupt(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) == 0 {
		return &CommandResult{
			Output:  "usage: /interrupt <task-id> [reason]",
			IsError: true,
		}
	}

	taskID := args[0]
	reason := "user_requested"
	if len(args) > 1 {
		reason = strings.Join(args[1:], " ")
	}

	// Interrupt is handled via task cancellation for now
	if err := h.rpc.CancelTask(taskID); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to interrupt task: %v", err),
			IsError: true,
		}
	}

	return &CommandResult{
		Output: fmt.Sprintf("task %s interrupted (reason: %s)", taskID, reason),
	}
}

// executeDiff shows a git diff of the current working directory.
func (h *CommandHandler) executeDiff() *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	result, err := h.rpc.Call("shell.execute", map[string]any{
		"command": "git diff --stat && git diff",
	})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to get diff: %v", err),
			IsError: true,
		}
	}

	var resp struct {
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to parse diff response: %v", err),
			IsError: true,
		}
	}

	if resp.Error != "" {
		return &CommandResult{
			Output:  fmt.Sprintf("diff error: %s", resp.Error),
			IsError: true,
		}
	}

	if resp.Output == "" {
		return &CommandResult{Output: "no changes detected"}
	}

	return &CommandResult{Output: resp.Output}
}

// executeModel shows or switches the current model.
func (h *CommandHandler) executeModel(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) == 0 {
		// Show current model
		status, err := h.rpc.Status()
		if err != nil {
			return &CommandResult{
				Output:  fmt.Sprintf("failed to get status: %v", err),
				IsError: true,
			}
		}
		model := coalesce(status.Model, status.DefaultModel, "(not set)")
		return &CommandResult{Output: fmt.Sprintf("current model: %s", model)}
	}

	// Switch model
	modelName := strings.Join(args, " ")
	result, err := h.rpc.Call("config.set", map[string]any{
		"key":   "llm.model",
		"value": modelName,
	})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to switch model: %v", err),
			IsError: true,
		}
	}

	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return &CommandResult{
			Output: fmt.Sprintf("model switched to: %s", modelName),
		}
	}

	if resp.Message != "" {
		return &CommandResult{Output: resp.Message}
	}
	return &CommandResult{Output: fmt.Sprintf("model switched to: %s", modelName)}
}

// executeCompact triggers context compaction for the current session.
func (h *CommandHandler) executeCompact() *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	result, err := h.rpc.Call("session.compact", map[string]any{})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to compact context: %v", err),
			IsError: true,
		}
	}

	var resp struct {
		MessagesBefore int    `json:"messages_before"`
		MessagesAfter  int    `json:"messages_after"`
		TokensSaved    int    `json:"tokens_saved"`
		Message        string `json:"message"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return &CommandResult{Output: "context compacted"}
	}

	if resp.Message != "" {
		return &CommandResult{Output: resp.Message}
	}

	return &CommandResult{
		Output: fmt.Sprintf("context compacted: %d -> %d messages (%d tokens saved)",
			resp.MessagesBefore, resp.MessagesAfter, resp.TokensSaved),
	}
}

// executeEdit opens a file in the system editor.
func (h *CommandHandler) executeEdit(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) == 0 {
		return &CommandResult{
			Output:  "usage: /edit <file-path>",
			IsError: true,
		}
	}

	filePath := args[0]
	// Shell-quote filePath to prevent injection via user-supplied argument.
	// We use single quotes and escape any embedded single quotes.
	quoted := "'" + strings.ReplaceAll(filePath, "'", "'\"'\"'") + "'"
	result, err := h.rpc.Call("shell.execute", map[string]any{
		"command": fmt.Sprintf("${EDITOR:-vi} %s", quoted),
	})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to open editor: %v", err),
			IsError: true,
		}
	}

	var resp struct {
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return &CommandResult{Output: fmt.Sprintf("editing: %s", filePath)}
	}

	if resp.Error != "" {
		return &CommandResult{
			Output:  fmt.Sprintf("editor error: %s", resp.Error),
			IsError: true,
		}
	}

	return &CommandResult{Output: fmt.Sprintf("opened %s in editor", filePath)}
}

// executePlan enters planning mode for the current task.
//
// ROUTING DECISION (05-navigation T4, W20/N5): "session.set_mode" is NOT
// a registered daemon RPC, so the old local toggle always died with
// method-not-found. The dispatcher's /plan route is the working path
// (internal/agent/dispatcher.go), keyed on the message prefix, so the
// command forwards its text through chat.submit and lets the daemon own
// the semantics.
//
// Sub-argument exception (06-planning C2): "/plan approve <id>" and
// "/plan reject <id> <reason>" are gated-task actions, not planning
// requests; they resolve to task.approve / task.reject directly so the
// approval card's hint works. Any other argument rides the forward.
func (h *CommandHandler) executePlan(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) > 0 {
		switch args[0] {
		case "approve":
			return h.executePlanApproval(args, "task.approve")
		case "reject":
			return h.executePlanApproval(args, "task.reject")
		case "confirm":
			// 09-cli-affordances task 2: /plan confirm <plan-id>
			// drives plan.confirm (the plans.db lifecycle action) —
			// NOT the gated-task task.approve pair and NOT the
			// planning forward, which silently swallowed "confirm"
			// as planning prose.
			return h.executePlanConfirm(args)
		}
	}

	// Forward the full command text to chat.submit: bare "/plan" or
	// "/plan <request...>". Reuse the chat view's session binding when
	// available; an empty session id lets the daemon resolve/create one.
	sessionID := ""
	if h.getChatModel != nil {
		if chat := h.getChatModel(); chat != nil {
			sessionID = chat.SessionID()
		}
	}
	text := "/plan"
	if len(args) > 0 {
		text = "/plan " + strings.Join(args, " ")
	}
	result, err := h.rpc.Call("chat.submit", map[string]any{
		"message":    text,
		"session_id": sessionID,
	})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to forward /plan to chat.submit: %v", err),
			IsError: true,
		}
	}

	var ack struct {
		TurnID       string `json:"turn_id"`
		Accepted     bool   `json:"accepted"`
		Note         string `json:"note"`
		Conversation string `json:"conversation_id"`
	}
	if err := json.Unmarshal(result, &ack); err != nil {
		return &CommandResult{Output: "planning request forwarded"}
	}
	if !ack.Accepted {
		note := ack.Note
		if note == "" {
			note = "submission rejected"
		}
		return &CommandResult{Output: note, IsError: true}
	}
	if ack.TurnID != "" {
		return &CommandResult{Output: fmt.Sprintf("planning request forwarded (turn %s); the result arrives in chat", ack.TurnID)}
	}
	return &CommandResult{Output: "planning request forwarded; the result arrives in chat"}
}

// executePlanApproval resolves the gated-task forms of /plan:
// approve -> task.approve{task_id}; reject -> task.reject{task_id,
// reason} (reason forwarded verbatim, joined from the remaining args).
func (h *CommandHandler) executePlanApproval(args []string, method string) *CommandResult {
	verb := args[0]
	if len(args) < 2 {
		hint := fmt.Sprintf("usage: /plan %s <task-id>", verb)
		if method == "task.reject" {
			hint += " <reason>"
		}
		return &CommandResult{Output: hint, IsError: true}
	}
	params := map[string]any{"task_id": args[1]}
	if method == "task.reject" && len(args) > 2 {
		params["reason"] = strings.Join(args[2:], " ")
	}
	result, err := h.rpc.Call(method, params)
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to %s task %s: %v", verb, args[1], err),
			IsError: true,
		}
	}
	var resp struct {
		Status  string `json:"status"`
		TaskID  string `json:"task_id"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(result, &resp); err != nil || (resp.Status == "" && resp.Message == "") {
		return &CommandResult{Output: fmt.Sprintf("%sed task %s", args[0], args[1])}
	}
	if resp.Message != "" {
		return &CommandResult{Output: resp.Message}
	}
	return &CommandResult{Output: fmt.Sprintf("task %s: %s", resp.TaskID, resp.Status)}
}

// executePlanConfirm resolves the /plan confirm <plan-id> subcommand
// (09-cli-affordances task 2): the plans.db lifecycle confirm over the
// plan.confirm RPC (same seam the plans tab's confirmPlan action and the
// CLI `meept plans confirm` use). The RPC result is the plan row; report
// the plan title and resulting state.
func (h *CommandHandler) executePlanConfirm(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}
	if len(args) < 2 {
		return &CommandResult{
			Output:  "usage: /plan confirm <plan-id>",
			IsError: true,
		}
	}
	planID := args[1]
	result, err := h.rpc.Call("plan.confirm", map[string]any{"plan_id": planID})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to confirm plan %s: %v", planID, err),
			IsError: true,
		}
	}
	var resp struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		State string `json:"state"`
	}
	title, state := planID, "confirmed"
	if err := json.Unmarshal(result, &resp); err == nil {
		if resp.Title != "" {
			title = resp.Title
		}
		if resp.State != "" {
			state = resp.State
		}
	}
	return &CommandResult{Output: fmt.Sprintf("plan confirmed: %s (state: %s)", title, state)}
}

// executeReview reviews current changes in the working directory.
func (h *CommandHandler) executeReview() *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	result, err := h.rpc.Call("shell.execute", map[string]any{
		"command": "git diff --stat && git diff --cached --stat",
	})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to review changes: %v", err),
			IsError: true,
		}
	}

	var resp struct {
		Output string `json:"output"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(result, &resp); err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to parse review response: %v", err),
			IsError: true,
		}
	}

	if resp.Error != "" {
		return &CommandResult{
			Output:  fmt.Sprintf("review error: %s", resp.Error),
			IsError: true,
		}
	}

	if resp.Output == "" {
		return &CommandResult{Output: "no changes to review"}
	}

	return &CommandResult{Output: fmt.Sprintf("current changes:\n\n%s", resp.Output)}
}

// isTemplateNotFoundError checks whether an RPC error indicates that the
// template was not found (as opposed to a network or execution error).
func isTemplateNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "template not found") ||
		strings.Contains(msg, "template substitution failed")
}

// executeProject handles /project slash commands.
// Subcommands:
//
//	/project             - show current project info
//	/project list        - list all registered projects
//	/project set <path|name|id> - switch to a different project
//	/project add <path>  - register a new project
//	/project sync        - sync current project
//	/project status      - show current project status
//	/project rename <name> - rename current project directory
func (h *CommandHandler) executeProject(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	subcmd := ""
	if len(args) > 0 {
		subcmd = args[0]
	}

	switch subcmd {
	case "", "info":
		return h.executeProjectInfo()
	case "list", "ls":
		return h.executeProjectList()
	case "add", "register":
		return h.executeProjectAdd(args[1:])
	case "set":
		return h.executeProjectSet(args[1:])
	case "sync":
		return h.executeProjectSync()
	case "status":
		return h.executeProjectStatus()
	case "rename":
		return h.executeProjectRename(args[1:])
	default:
		return &CommandResult{
			Output:  fmt.Sprintf("unknown project subcommand: %s\nuse: /project [list|set|add|sync|status|rename]", subcmd),
			IsError: true,
		}
	}
}

// executeProjectInfo shows the current project info and available project paths.
func (h *CommandHandler) executeProjectInfo() *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	var sb strings.Builder

	// Fetch recents + filesystem matches via project.readdir.
	recents, matches, readdirErr := h.rpc.ReadDirProjects("")

	// List registered projects and show summary alongside recents/filesystem paths.
	projects, err := h.rpc.ListProjects()
	if err == nil && len(projects.Projects) > 0 {
		sb.WriteString("registered projects:\n\n")
		for _, p := range projects.Projects {
			dirty := ""
			if p.Mode == "git" {
				// Try to get status for git projects
				status, err := h.rpc.ProjectStatus(p.ID)
				if err == nil && status.Dirty {
					dirty = " (dirty)"
				}
			}
			branch := ""
			if p.Branch != "" {
				branch = fmt.Sprintf(" branch:%s", p.Branch)
			}
			fmt.Fprintf(&sb, "  %s  [%s]%s%s\n", p.Name, p.Mode, branch, dirty)
			if p.LocalPath != "" {
				fmt.Fprintf(&sb, "    path: %s\n", p.LocalPath)
			}
			if p.GitURL != "" {
				fmt.Fprintf(&sb, "    url:  %s\n", p.GitURL)
			}
		}

		sb.WriteString("\nuse /project set <path|name> to switch the current session's project\n")
		fmt.Fprintf(&sb, "registered %d project(s). base_dir: ~/.meept/projects\n\n", len(projects.Projects))
	} else if len(recents) > 0 || len(matches) > 0 {
		// No registered projects but recents or filesystem matches available.
		sb.WriteString("recent project paths:\n\n")
		for _, r := range recents {
			fmt.Fprintf(&sb, "  ~ %s\n", r)
		}
		if len(matches) > 0 {
			sb.WriteString("\nmatching directories:\n\n")
			for _, m := range matches {
				fmt.Fprintf(&sb, "  %s\n", m)
			}
		}
		sb.WriteString("\nuse /project set <path> to switch the current session's project\n")
	} else {
		sb.WriteString("no projects registered and no recent project paths found\n")
		sb.WriteString("use /project add <path|url> to add one, or /project set <path> to bind by path\n")
		sb.WriteString("hint: projects are git repositories — the daemon looks for .git directories\n")
	}

	if readdirErr != nil {
		fmt.Fprintf(&sb, "\n(note: could not fetch recent paths: %v)\n", readdirErr)
	}

	return &CommandResult{Output: sb.String()}
}

// executeProjectList lists all registered projects.
func (h *CommandHandler) executeProjectList() *CommandResult {
	projects, err := h.rpc.ListProjects()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to list projects: %v", err),
			IsError: true,
		}
	}

	if len(projects.Projects) == 0 {
		return &CommandResult{Output: "no projects registered"}
	}

	var sb strings.Builder
	sb.WriteString("projects:\n\n")
	fmt.Fprintf(&sb, "  %-20s %-8s %-16s %-10s %s\n", "NAME", "MODE", "BRANCH", "STATUS", "PATH")
	for _, p := range projects.Projects {
		path := p.LocalPath
		if len(path) > 40 {
			path = "..." + path[len(path)-37:]
		}
		branch := p.Branch
		if branch == "" {
			branch = "-"
		}
		fmt.Fprintf(&sb, "  %-20s %-8s %-16s %-10s %s\n", p.Name, p.Mode, branch, p.Status, path)
	}
	fmt.Fprintf(&sb, "\n  total: %d projects", projects.Count)
	return &CommandResult{Output: sb.String()}
}

// executeProjectSet switches the current session to a different project.
// Accepts a project path, name, or ID. Path is tried first via DetectProject
// RPC, falling back to name/ID matching against known projects.
func (h *CommandHandler) executeProjectSet(args []string) *CommandResult {
	if h.rpc == nil || !h.rpc.IsConnected() {
		return &CommandResult{
			Output:  ErrNotConnected,
			IsError: true,
		}
	}

	if len(args) == 0 || args[0] == "" {
		return &CommandResult{
			Output:  "usage: /project set <path|name|id>",
			IsError: true,
		}
	}

	query := args[0]
	// Expand a leading ~ in the query so paths like ~/code/foo resolve
	// correctly through DetectProject (B4).
	if strings.HasPrefix(query, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			query = strings.Replace(query, "~", home, 1)
		}
	}

	// Try path-based detection first.
	if detected, err := h.rpc.DetectProject(query); err == nil && detected != nil && detected.ID != "" {
		if detected.Name == "" {
			detected.Name = query
		}
		return &CommandResult{
			Output:       fmt.Sprintf("switching to project '%s'...", detected.Name),
			SetProjectID: detected.ID,
		}
	}

	// Fall back to name/ID matching.
	projects, err := h.rpc.ListProjects()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to list projects: %v", err),
			IsError: true,
		}
	}

	// Search for matching project by name (case-insensitive) or ID (exact)
	for _, p := range projects.Projects {
		if strings.EqualFold(p.Name, query) || p.ID == query {
			return &CommandResult{
				Output:       fmt.Sprintf("switching to project '%s'...", p.Name),
				SetProjectID: p.ID,
			}
		}
	}

	// Build a helpful error message explaining why both attempts failed.
	var msg strings.Builder
	fmt.Fprintf(&msg, "project '%s' not found\n", query)

	// Explain DetectProject result if it failed.
	if detected, detectErr := h.rpc.DetectProject(query); detectErr != nil {
		detectMsg := strings.ToLower(detectErr.Error())
		if strings.Contains(detectMsg, "no git repository") || strings.Contains(detectMsg, "not a git") {
			msg.WriteString("  - path does not appear to be inside a git repository")
		} else if strings.Contains(detectMsg, "resolve path") {
			fmt.Fprintf(&msg, "  - could not resolve path '%s'", query)
		} else if strings.Contains(detectMsg, "auto-register") {
			fmt.Fprintf(&msg, "  - encountered an error while auto-registering: %v", detectErr)
		} else {
			fmt.Fprintf(&msg, "  - path detection failed: %v", detectErr)
		}
	} else if detected != nil && detected.ID != "" {
		// Detection succeeded and found a project, but somehow the name/ID fallback didn't
		// pick it up — shouldn't normally happen, but if the detected project name doesn't
		// match the query verbatim, explain that.
		fmt.Fprintf(&msg, "  - detected project '%s' (ID: %s), but query '%s' did not match by name or ID", detected.Name, detected.ID, query)
	} else {
		msg.WriteString("  - path detection did not return a valid project")
	}

	msg.WriteString("\n  - no registered project matched by name or ID")
	msg.WriteString("\n\nhint: use /project list to see registered projects, or ensure the path is inside a git repository")

	return &CommandResult{
		Output:  msg.String(),
		IsError: true,
	}
}

// executeProjectAdd registers a new project.
func (h *CommandHandler) executeProjectAdd(args []string) *CommandResult {
	if len(args) == 0 {
		return &CommandResult{
			Output:  "usage: /project add <path|url>",
			IsError: true,
		}
	}

	source := args[0]
	name := ""
	if len(args) > 1 {
		name = args[1]
	}

	// Derive name from source if not provided
	if name == "" {
		parts := strings.Split(strings.TrimRight(source, "/"), "/")
		name = parts[len(parts)-1]
		name = strings.TrimSuffix(name, ".git")
	}

	// Determine if source is a git URL or local path
	var gitURL, localPath string
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "git@") || strings.HasPrefix(source, "ssh://") {
		gitURL = source
	} else {
		localPath = source
	}

	project, err := h.rpc.RegisterProject(name, gitURL, localPath)
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to register project: %v", err),
			IsError: true,
		}
	}

	return &CommandResult{Output: fmt.Sprintf("registered project: %s (id: %s, mode: %s)", project.Name, project.ID, project.Mode)}
}

// executeProjectSync syncs the current project.
func (h *CommandHandler) executeProjectSync() *CommandResult {
	// Get projects list to find the current one
	projects, err := h.rpc.ListProjects()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to get projects: %v", err),
			IsError: true,
		}
	}

	if len(projects.Projects) == 0 {
		return &CommandResult{Output: "no projects registered"}
	}

	// Sync the first active project (or all if multiple)
	var synced []string
	for _, p := range projects.Projects {
		if p.Mode == "git" && p.Status == "active" {
			if err := h.rpc.SyncProject(p.ID); err != nil {
				return &CommandResult{
					Output:  fmt.Sprintf("failed to sync project %s: %v", p.Name, err),
					IsError: true,
				}
			}
			synced = append(synced, p.Name)
		}
	}

	if len(synced) == 0 {
		return &CommandResult{Output: "no git projects to sync"}
	}

	return &CommandResult{Output: fmt.Sprintf("synced: %s", strings.Join(synced, ", "))}
}

// executeProjectStatus shows status of the current project.
func (h *CommandHandler) executeProjectStatus() *CommandResult {
	projects, err := h.rpc.ListProjects()
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to get projects: %v", err),
			IsError: true,
		}
	}

	if len(projects.Projects) == 0 {
		return &CommandResult{Output: "no projects registered"}
	}

	var sb strings.Builder
	for _, p := range projects.Projects {
		if p.Status != "active" {
			continue
		}
		fmt.Fprintf(&sb, "project: %s (%s)\n", p.Name, p.Mode)
		fmt.Fprintf(&sb, "  id:     %s\n", p.ID)
		if p.LocalPath != "" {
			fmt.Fprintf(&sb, "  path:   %s\n", p.LocalPath)
		}
		if p.GitURL != "" {
			fmt.Fprintf(&sb, "  url:    %s\n", p.GitURL)
		}

		if p.Mode == "git" {
			status, err := h.rpc.ProjectStatus(p.ID)
			if err != nil {
				fmt.Fprintf(&sb, "  status: error: %v\n", err)
				continue
			}
			fmt.Fprintf(&sb, "  branch: %s\n", status.Branch)
			fmt.Fprintf(&sb, "  dirty:  %v\n", status.Dirty)
			if status.Ahead > 0 {
				fmt.Fprintf(&sb, "  ahead:  %d commits\n", status.Ahead)
			}
			if status.Behind > 0 {
				fmt.Fprintf(&sb, "  behind: %d commits\n", status.Behind)
			}
			if status.ModifiedFiles > 0 {
				fmt.Fprintf(&sb, "  modified files: %d\n", status.ModifiedFiles)
			}
		}
		sb.WriteString("\n")
	}

	if sb.Len() == 0 {
		return &CommandResult{Output: "no active projects"}
	}

	return &CommandResult{Output: strings.TrimSpace(sb.String())}
}

// executeProjectRename renames the current project's directory.
func (h *CommandHandler) executeProjectRename(args []string) *CommandResult {
	if len(args) == 0 || args[0] == "" {
		return &CommandResult{
			Output:  "usage: /project rename <new-name>",
			IsError: true,
		}
	}

	newName := args[0]

	if h.getProjectID == nil {
		return &CommandResult{
			Output:  "project ID accessor not available",
			IsError: true,
		}
	}
	projectID := h.getProjectID()
	if projectID == "" {
		return &CommandResult{
			Output:  "no active project to rename",
			IsError: true,
		}
	}

	// Call project.rename RPC.
	_, err := h.rpc.Call("project.rename", map[string]string{
		"id":       projectID,
		"new_name": newName,
	})
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("rename failed: %v", err),
			IsError: true,
		}
	}

	return &CommandResult{
		Output:         fmt.Sprintf("renamed project to '%s'", newName),
		RefreshProject: true,
	}
}

// executeSession shows the current session's id, title, and working directory
// from the client's already-loaded chat state. No RPC unless the local session
// state is empty and the client is connected.
func (h *CommandHandler) executeSession() *CommandResult {
	var sb strings.Builder
	sessionID := ""

	if h.getChatModel != nil {
		if chat := h.getChatModel(); chat != nil {
			sessionID = chat.SessionID()
		}
	}

	if sessionID == "" {
		return &CommandResult{Output: "no active session"}
	}

	fmt.Fprintf(&sb, "session id: %s\n", sessionID)

	// Fall back to a single session.get RPC only if the daemon is reachable;
	// everything else is local state. The RPC supplies the title/workdir that
	// the TUI does not cache itself.
	if h.rpc != nil && h.rpc.IsConnected() {
		if session, err := h.rpc.GetSession(sessionID); err == nil && session != nil {
			title := session.Name
			if title == "" {
				title = session.Description
			}
			if title != "" {
				fmt.Fprintf(&sb, "title:      %s\n", title)
			}
			if session.ProjectPath != "" {
				fmt.Fprintf(&sb, "workdir:    %s\n", session.ProjectPath)
			} else if session.WorktreePath != "" {
				fmt.Fprintf(&sb, "workdir:    %s\n", session.WorktreePath)
			}
		}
	}

	return &CommandResult{Output: strings.TrimRight(sb.String(), "\n")}
}

// executeDebugSession displays detailed information about the current session.
func (h *CommandHandler) executeDebugSession() *CommandResult {
	chat := h.getChatModel()
	if chat == nil {
		return &CommandResult{
			Output:  "no active chat session",
			IsError: true,
		}
	}

	sessionID := chat.SessionID()
	if sessionID == "" {
		return &CommandResult{
			Output:  "no session ID available",
			IsError: true,
		}
	}

	session, err := h.rpc.GetSession(sessionID)
	if err != nil {
		return &CommandResult{
			Output:  fmt.Sprintf("failed to get session: %v", err),
			IsError: true,
		}
	}

	var sb strings.Builder
	sb.WriteString("=== Session Debug Info ===\n\n")
	fmt.Fprintf(&sb, "ID:              %s\n", session.ID)
	fmt.Fprintf(&sb, "Name:            %s\n", session.Name)
	fmt.Fprintf(&sb, "Conversation ID: %s\n", session.ConversationID)
	fmt.Fprintf(&sb, "Created:         %s\n", session.CreatedAt)
	fmt.Fprintf(&sb, "Last Activity:   %s\n", session.LastActivity)

	if session.ProjectID != "" {
		fmt.Fprintf(&sb, "Project ID:      %s\n", session.ProjectID)
	}
	if session.ProjectPath != "" {
		fmt.Fprintf(&sb, "Project Path:    %s\n", session.ProjectPath)
	}
	if session.WorktreePath != "" {
		fmt.Fprintf(&sb, "Worktree Path:   %s\n", session.WorktreePath)
		fmt.Fprintf(&sb, "Effective Dir:   %s\n", session.WorktreePath)
	} else if session.ProjectPath != "" {
		fmt.Fprintf(&sb, "Effective Dir:   %s\n", session.ProjectPath)
	}
	if session.DetectionContext != nil {
		fmt.Fprintf(&sb, "CWD:             %s\n", session.DetectionContext.CWD)
		if session.DetectionContext.DetectedProjectID != "" {
			fmt.Fprintf(&sb, "Detected Project: %s\n", session.DetectionContext.DetectedProjectID)
		}
	}

	fmt.Fprintf(&sb, "Archived:        %v\n", session.Archived)
	fmt.Fprintf(&sb, "Attached Clients: %d\n", len(session.AttachedClients))
	fmt.Fprintf(&sb, "Worker IDs:      %d\n", len(session.WorkerIDs))

	if session.Designation != nil {
		fmt.Fprintf(&sb, "Designation:     %s\n", session.Designation.Status)
	}

	return &CommandResult{
		Output: sb.String(),
	}
}
