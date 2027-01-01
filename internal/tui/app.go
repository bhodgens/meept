package tui

import (
	"sync"
	"sync/atomic"

	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/sharedclient"
	"github.com/bhodgens/meept/internal/stt"
	"github.com/bhodgens/meept/internal/tts"
	"github.com/bhodgens/meept/internal/tui/components"
	"github.com/bhodgens/meept/internal/tui/modals"
	"github.com/bhodgens/meept/internal/tui/models"
	"github.com/bhodgens/meept/internal/tui/types"
	"github.com/tailscale/hujson"
)

// LayoutMode determines how the TUI arranges panels based on terminal size.
type LayoutMode int

const (
	LayoutCompact  LayoutMode = iota // < 90 cols: no rail, no column, single pane
	LayoutStandard                   // 90-119 cols: rail + 25-cell column, no panel
	LayoutWide                       // 120+ cols: rail + column + 34-cell panel
)

// ViewType represents the different views in the TUI.
type ViewType int

const (
	ViewChat ViewType = iota
	ViewTasks
	ViewQueue
	ViewMemory
	ViewPlans
	ViewSearch
	ViewAgents
	// ViewOverwatch is the seventh rail section (gui-rail-shell TUI-C2):
	// the project mission board. It sits after ViewAgents and before the
	// palette-only views, matching the GUI's shared section order.
	ViewOverwatch
	ViewActivity
	// ViewKanban is the kanban board surface (plans/kanban-board
	// 05-surfaces/03-tui-board); palette-only entry (key "b"), no number
	// tab, mirroring how ViewActivity was introduced.
	ViewKanban
)

// VerbosityLevel controls how much progress detail to show in the TUI.
type VerbosityLevel int

const (
	VerbosityQuiet   VerbosityLevel = 0
	VerbosityNormal  VerbosityLevel = 1
	VerbosityVerbose VerbosityLevel = 2
)

func (v VerbosityLevel) String() string {
	switch v {
	case VerbosityQuiet:
		return "quiet"
	case VerbosityNormal:
		return "normal"
	case VerbosityVerbose:
		return "verbose"
	default:
		return "unknown"
	}
}

func parseVerbosity(s string) VerbosityLevel {
	switch s {
	case "quiet":
		return VerbosityQuiet
	case "verbose":
		return VerbosityVerbose
	default:
		return VerbosityNormal
	}
}

// AppFocus tracks which component has focus.
type AppFocus int

const (
	FocusChat AppFocus = iota
	// FocusColumn is the session column (Tab cycle: input -> viewport ->
	// column -> panel -> input); up/down select and load sessions while it
	// holds focus.
	FocusColumn
	// FocusPanel is the right-hand context panel. The four-stop cycle lives
	// in shell_focus.go; appFocus only records which stop owns the keys
	// (input and viewport both live in FocusChat and are told apart by the
	// chat model's focus).
	FocusPanel
)

// App is the main bubbletea model for the TUI.
type App struct {
	width       int
	height      int
	columnWidth int // cached for status bar width calculation
	layoutMode  LayoutMode
	// cols is the cached shell geometry (TUI-C1) from the last
	// WindowSizeMsg: rail | column | main | panel. View(), the status zones
	// and the mouse hit-tests all read this one snapshot, so a click can
	// never land on a region the last render did not draw.
	cols        ShellColumns
	panel       PanelState
	styles      *Styles
	rpc         *RPCClient
	eventRPC    *RPCClient   // Separate connection for event polling
	eventStream *EventStream // Bus event poller owned by the app (the sidebar used to own it)
	currentView ViewType

	// Overwatch view state (TUI-C2, leaf 05-02): the last project.missions
	// fetch. Kept on the app because the board has no sub-model — it is a
	// pure render over these three fields.
	overwatchMissions []overwatchMission
	overwatchProject  string
	overwatchErr      error
	// overwatchLoading marks an outstanding project.missions fetch so the
	// view can show an in-flight marker instead of the empty state before
	// the first rows land (2026-12-25 parity review, Check 1).
	overwatchLoading bool

	// viewPersistMu serializes client-config view-persist writes. setView
	// starts one write per view switch; without serialization two
	// read-modify-write cycles interleave and a stale write can land
	// last, leaving the persisted view disagreeing with the app (bughunt
	// 2026-12-19 F1). viewPersistWant is the newest requested view and
	// viewPersistLast/ok track what was last persisted, so a writer that
	// started on an older view re-writes the newer one before returning.
	viewPersistMu   sync.Mutex
	viewPersistWant ViewType
	viewPersistLast ViewType
	viewPersistOK   bool

	// loadSessionMu serializes loadSession: App.Init and the
	// ConnectSuccessMsg handler both dispatch it, and the two cmd
	// goroutines raced sessionMgr writes (double load per startup). The
	// pre-connect dispatch is a no-op by design (returns nil; retried by
	// the post-connect dispatch), so the mutex — not a once — is the
	// right guard.
	loadSessionMu sync.Mutex

	// Sub-models for each view
	chat     *models.ChatModel
	sessions *models.SessionsModel
	tasks    *models.TasksModel
	queue    *models.QueueModel
	memory   *models.MemoryModel
	plans    *models.PlansModel
	search   *models.SearchModel
	agents   *AgentsPanel
	activity *models.ActivityModel
	kanban   *KanbanPanel

	// sessionColumn is the shell's session column (master C6): the session
	// list rendered in the column region in place of the sidebar. Built
	// lazily by columnModel() so App values outside NewApp render it too.
	sessionColumn *SessionColumnModel

	// Focus management
	appFocus AppFocus

	// Key bindings
	keys KeyMap

	// Client configuration
	clientConfig     *ClientConfig
	clientConfigPath string // resolved path to client.json5 (home or project-local)

	// Text-to-speech manager
	ttsManager *tts.Manager

	// Modal state
	activeModal         ModalType
	commandPalette      *Modal
	sessionPicker       *SessionPickerModal
	sessionRename       *SessionRenameModal
	confirmModal        *ConfirmModal
	fuzzyFinder         *FuzzyFinderModal
	branchPicker        *BranchPickerModal
	projectPicker       *ProjectPickerModal
	usersModal          *UsersModal
	memoryReview        *models.MemoryReviewModal
	memoryReviewPending int // status-bar pending-claims count (0 hides it)
	// changesAPI feeds the context panel's changes tab and the status chip
	// (leaf 05-03); the pending-changes modal it used to back is gone.
	changesAPI PendingChangeAPI
	// pendingChanges is the fetched list behind both the chip count and the
	// cards, so the two can never disagree.
	pendingChanges []PendingChange
	projectPrompt  *modals.ProjectPromptModal
	// themePicker is the /theme variant picker (leaf 03, C3).
	themePicker         *modals.ThemePickerModal
	pendingChangesCount int // status bar indicator (0 hides it)
	acpLive             int // live non-closed acp sessions; 0 hides the token
	// ACP human-permission relay (acp-human-permission-relay leaf 04,
	// Contract D): FIFO queue of pending relay requests; the modal shows
	// the head. acpPermPending mirrors the queue count for the status bar
	// while the modal overlay replaces the bar (0 hides the token).
	acpPermissionModal *ACPPermissionModal
	acpPermPending     int

	// Current session
	currentSession *types.Session

	// Project prompt state for legacy sessions
	projectPromptSessionID   string
	projectPromptDefaultPath string
	showProjectPrompt        bool

	// Current project
	currentProjectID    string
	currentProjectName  string
	currentProjectMode  string
	currentProjectDirty bool
	// projectInfoSettled flips once a project-info fetch that observed the
	// loaded session has been APPLIED to the model. The e2e driver polls
	// ProjectInfoSettled() to wait out the async session->project fetch
	// chain before a snapshot (#569: a fixed sleep raced it on CI, so the
	// status-bar project chip existed in one run and not the other).
	projectInfoSettled atomic.Bool
	// restoreSettled flips once the armed post-restore tasks fetch has run
	// its awareness sink (the interrupted-work marker is on the transcript
	// at that point). The e2e restore flow polls this instead of a fixed
	// 250ms settle; under load the fetch chain outlived the sleep and the
	// boot was quit before the marker could render (tui-flows flake).
	restoreSettled atomic.Bool
	// sessionLoadSettled flips once the startup SessionLoadedMsg has been
	// handled AND any deferred transcript rebuild it armed
	// (SessionMessagesLoadedMsg) has been applied. Golden/headless tests
	// wait on it before firing the Ctrl+X-c path: chat.Init adds the
	// welcome bubble only on an empty transcript, and a late SetSession /
	// rebuild wipes it (CI-load race on TestGoldenShell).
	sessionLoadSettled atomic.Bool
	// sessionLoadIssued latches the startup load once it produced a
	// session, so the duplicate Init + ConnectSuccessMsg dispatch cannot
	// run a second create/resume (a second SessionLoadedMsg re-binds the
	// chat and wipes a re-inited welcome bubble). Guarded by loadSessionMu.
	sessionLoadIssued    bool
	currentProjectBranch string

	// SessionManager is the shared session manager used by both TUI and meept-lite
	sessionMgr *sharedclient.SessionManager

	// Project directory
	projectDir string

	// Status message (for clipboard feedback)
	statusMessage     string
	statusMessageTime time.Time

	// createInFlight latches the session-create path (GUI parity with
	// sessions_list.dart `_creating`): while a create is outstanding,
	// further 'n' / '/new' triggers no-op with 'creating...' feedback
	// instead of firing a second CreateSession RPC. Released when the
	// SessionLoadedMsg result lands, or by a SessionSwitchMsg carrying
	// FromCreate (the create's OWN switch) — an unrelated switch during
	// an in-flight create must not release it (bughunt 2026-12-27 F-10).
	createInFlight bool

	// lastDroppedNotice is the daemon-side drop counter value at the
	// moment the last "events dropped" system notice was rendered
	// (C6, 01-safety/03). The bus.poll `dropped` figure is cumulative,
	// so comparing against it renders one notice per NEW loss episode
	// instead of one per poll.
	lastDroppedNotice int64

	// Double-press tracking for Ctrl-C (Ctrl-D opens the pending changes
	// modal instead of quitting)
	lastCtrlC      time.Time
	doublePressTTL time.Duration

	// Tab flash indicator (shows notification dot on tab)
	tabFlash     map[ViewType]bool
	tabFlashTime time.Time

	// pendingGateCards parks task.pending_approval payloads that arrived
	// while the chat transcript's session load was still in flight
	// (06-planning/01): the transcript rebuild wipes cards appended
	// early, so they re-render on the first settled pump pass. Keyed by
	// task id; event-loop-goroutine only (the pump is single-threaded).
	// Lazily built too: test constructors (createTestApp) bypass NewApp.
	pendingGateCards map[string]map[string]any

	// Slash command handling
	commandHandler    *CommandHandler
	slashAutocomplete *SlashAutocomplete

	// Feature flags
	branchesEnabled bool // from session.branches_enabled in meept.json5

	// Error state
	err error

	// Target session for startup (set via SetTargetSession before Init)
	targetSessionID string

	// Verbosity level for agent progress display
	verbosity VerbosityLevel

	// Toast notifications
	notifications *components.NotificationManager

	// Voice session (local-leg leaf 13a): shared between the status
	// bar renderer and the /voice command handler. The audio dialer
	// (leaf 08 shim) is injected by cmd/meept via SetVoiceAudioDialer.
	voice *models.VoiceSessionModel

	// Opening-lane / inbound-hold status element input (plan
	// 20261130-voice-opening-prewarm, leaf 10): read ONCE at NewApp from
	// the main config, rendered beside the live voice token. There is
	// deliberately no refresh loop and no bus subscription - a zero value
	// renders "opening: off".
	openingStatus OpeningStatusInput
}

// KeyMap defines the key bindings.
type KeyMap struct {
	Quit           key.Binding
	Enter          key.Binding
	Escape         key.Binding
	Help           key.Binding
	Command        key.Binding // Ctrl+X prefix
	ToggleTTS      key.Binding // Ctrl+T
	ToggleMarkdown key.Binding // Ctrl+M: toggle markdown rendering
}

// DefaultKeyMap returns the default key bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Quit: key.NewBinding(
			key.WithKeys("ctrl+c"),
			key.WithHelp("ctrl+c", "quit"),
		),
		Enter: key.NewBinding(
			key.WithKeys(KeyEnter),
			key.WithHelp(KeyEnter, "submit"),
		),
		Escape: key.NewBinding(
			key.WithKeys(KeyEsc),
			key.WithHelp(KeyEsc, "cancel"),
		),
		Help: key.NewBinding(
			key.WithKeys("ctrl+?"),
			key.WithHelp("ctrl+?", "help"),
		),
		Command: key.NewBinding(
			key.WithKeys("ctrl+x"),
			key.WithHelp("ctrl+x", "command mode"),
		),
		ToggleTTS: key.NewBinding(
			key.WithKeys("ctrl+t"),
			key.WithHelp("ctrl+t", "toggle TTS"),
		),
		ToggleMarkdown: key.NewBinding(
			key.WithKeys("ctrl+m"),
			key.WithHelp("ctrl+m", "toggle markdown rendering"),
		),
	}
}

// NewApp creates a new TUI application.
func NewApp(socketPath string, cwd string) *App {
	rpc := NewRPCClient(socketPath)
	// Separate RPC client for event stream polling so it doesn't block
	// on the main client's callMu while a Chat call is in-flight
	eventRPC := NewRPCClient(socketPath)

	// Load client configuration first, then run the ONE canonical theme
	// chain (master C7; leaf 06 T4): ApplyTheme repoints the palette, viz,
	// and both bridges, then DefaultStyles() below derives from the fresh
	// Color* vars. Leaf 07 (C6): the palette setter's first read warms
	// the theme registry — embedded built-ins merged with the user file
	// ~/.meept/theme.json5 — so a user-defined ui_theme validates here and
	// the /theme picker lists user variants from startup. Fail-soft: an
	// unknown/stale ui_theme logs and falls back to the house default
	// variant (DefaultUITheme, "meept") — the same fallback the GUI
	// resolves through AppPalette.forName (D-05); only if even that fails
	// does the historical built-in palette remain.
	clientConfig, clientConfigPath := LoadClientConfigPath()
	if err := ApplyTheme(clientConfig.Rendering.UITheme); err != nil {
		slog.Warn("client config: unknown ui theme, falling back to the house default",
			"theme", clientConfig.Rendering.UITheme, "fallback", DefaultUITheme, "error", err)
		if fallbackErr := ApplyTheme(DefaultUITheme); fallbackErr != nil {
			slog.Warn("client config: house default ui theme failed, using built-in defaults",
				"theme", DefaultUITheme, "error", fallbackErr)
		}
	}
	// M9: quota HH:MM timestamps render daemon-local by default (the offset
	// embedded in the wire RFC3339); "local" opts into client-local
	// rendering. Unknown values keep the daemon default (logged).
	if m := clientConfig.Rendering.TimeDisplay; m != "" && m != TimeDisplayDaemon {
		if m == TimeDisplayLocal {
			SetQuotaTimeDisplay(TimeDisplayLocal)
		} else {
			slog.Warn("client config: unknown rendering.time_display, using default",
				"value", m, "default", TimeDisplayDaemon)
		}
	}
	styles := DefaultStyles()

	// Get current working directory for display
	var projectDir string
	if cwd != "" {
		projectDir = cwd
	} else {
		var err error
		projectDir, err = os.Getwd()
		if err != nil {
			projectDir = "." // fallback to current directory
		}
	}

	// Create input behavior config from client config
	inputConfig := models.InputBehaviorConfig{
		EnterBehavior: clientConfig.Input.EnterBehavior,
		AutoExpand:    clientConfig.Input.AutoExpand,
	}

	// Load branches_enabled from main config (defaults to false)
	branchesEnabled := loadBranchesEnabled()

	// Opening-lane / inbound-hold display state (leaf 10): one read at
	// construction; a missing config renders "opening: off".
	openingStatus := loadVoiceOpeningStatus()

	app := &App{
		styles:     styles,
		rpc:        rpc,
		sessionMgr: sharedclient.NewSessionManager(rpc, clientConfig.Session.DefaultName),
		eventRPC:   eventRPC,
		// Leaf 01-tui-view-restore: open on the saved view when
		// ui.restore.tui is enabled (absent key = enabled). This changes
		// only the VIEW; SetTargetSession still wins for the session.
		currentView:     restoredStartupViewWithState(clientConfig, clientConfigPath),
		branchesEnabled: branchesEnabled,
		openingStatus:   openingStatus,
		chat: models.NewChatModelWithConfig(rpc, styles.UserMessage, styles.AssistantMessage, styles.SystemMessage, clientConfig.Keybindings.EscapeBehavior, inputConfig, models.ChatConfig{
			AutoCopyOnRelease: clientConfig.Chat.AutoCopyOnRelease,
			ScrollSpeed:       clientConfig.Chat.ScrollSpeed,
			LivenessTimeout:   time.Duration(clientConfig.Chat.LivenessTimeoutSeconds) * time.Second,
		}),
		// H1 (2026-11-22 bughunt): this field was dropped by cd3c3962 while
		// all production uses remained, so the first startup WindowSizeMsg
		// dereferenced a nil *SessionsModel. Keep it alongside the other
		// sub-model constructors.
		sessions:         models.NewSessionsModel(rpc),
		tasks:            models.NewTasksModel(rpc),
		queue:            models.NewQueueModel(rpc),
		memory:           models.NewMemoryModel(rpc),
		plans:            models.NewPlansModel(rpc),
		search:           models.NewSearchModel(rpc, slog.Default()),
		agents:           NewAgentsPanel(rpc),
		activity:         models.NewActivityModel(rpc),
		kanban:           NewKanbanPanel(rpc),
		eventStream:      NewEventStream(eventRPC, nil),
		sessionColumn:    NewSessionColumnModel(styles, clientConfig),
		keys:             DefaultKeyMap(),
		clientConfig:     clientConfig,
		clientConfigPath: clientConfigPath,
		projectDir:       projectDir,
		activeModal:      ModalNone,
		doublePressTTL:   500 * time.Millisecond,
		tabFlash:         make(map[ViewType]bool),
		pendingGateCards: make(map[string]map[string]any),
	}
	// 09-cli-affordances task 3: the plan card hint must name the real
	// plans-view key, not a hardcoded "[5]".
	app.chat.SetPlansViewKey(clientConfig.Keybindings.CommandPalette.ViewPlans)
	// Leaf 06 (C7): register as the live app so ApplyTheme/RepaintCmd can
	// read current dims for the WindowSizeMsg repaint trigger.
	registerLiveApp(app)
	// session-origin-views C4: the sessions tab's origin-filter/group
	// cycle keys are config-overridable (keybindings.sessions).
	app.sessions.SetViewKeys(clientConfig.Keybindings.Sessions.OriginFilter,
		clientConfig.Keybindings.Sessions.GroupMode)
	// session-collections C5: the sessions lane toggle key is config-overridable.
	app.sessions.SetLaneKey(clientConfig.Keybindings.Sessions.Lane)

	// Create modals
	app.commandPalette = CommandPaletteModal(styles, clientConfig)
	app.sessionPicker = NewSessionPickerModal(styles, rpc, clientConfig)
	app.sessionRename = NewSessionRenameModal(styles)
	app.fuzzyFinder = NewFuzzyFinderModal(styles, rpc)
	if branchesEnabled {
		app.branchPicker = NewBranchPickerModal(styles, rpc)
	}
	app.projectPicker = NewProjectPickerModal(styles, rpc)
	app.usersModal = NewUsersModal(styles)
	app.memoryReview = models.NewMemoryReviewModal(rpc)
	app.changesAPI = &changesRPCAPI{rpc: rpc}
	app.projectPrompt = modals.NewProjectPromptModal("", "")
	// /theme picker (leaf 03): list is re-snapshotted from the registry on
	// every Show, so a later leaf-07 user file needs no re-init here.
	app.themePicker = modals.NewThemePickerModal(registryThemeNames(), clientConfig.Rendering.UITheme)

	// Initialize slash autocomplete
	app.slashAutocomplete = NewSlashAutocomplete(styles)

	// Initialize command handler for slash commands
	handlerOpts := []CommandHandlerOption{
		WithChatModelGetter(func() *models.ChatModel {
			return app.chat
		}),
		WithProjectIDGetter(func() string {
			return app.currentProjectID
		}),
		// /usage current-session block (C-D4): the chat transcript session
		// is the session llm_calls rows carry; fall back to the active
		// session row when the chat model has none bound.
		WithSessionIDGetter(func() string {
			if sid := app.chat.SessionID(); sid != "" {
				return sid
			}
			return app.ActiveSessionID()
		}),
		// /theme state lives on the App's in-memory client config, so a
		// second /theme in one session highlights the latest pick (leaf 03).
		WithThemeState(func() string {
			return app.clientConfig.Rendering.UITheme
		}, func(name string) {
			app.clientConfig.Rendering.UITheme = name
		}),
	}
	// Wire /skill command via RPC-backed lister (nil-guard for defense in depth).
	if rpc != nil {
		handlerOpts = append(handlerOpts, WithSkillLister(rpc))
	}
	// Initialize notification manager before constructing the command handler
	// so /dnd can wire the toggler.
	app.notifications = components.NewNotificationManager()
	// Apply TUI-local DoNotDisturb from client config (independent of
	// daemon-wide DND: this only gates local toast rendering).
	if clientConfig.Notifications.DoNotDisturb {
		app.notifications.SetDoNotDisturb(true)
	}
	handlerOpts = append(handlerOpts, WithNotificationToggler(app.notifications))
	app.commandHandler = NewCommandHandler(rpc, handlerOpts...)

	// Voice session (local-leg leaf 13a): one model shared by the
	// /voice command and the status bar. The audio dialer stays nil
	// here (control-only posture) until cmd/meept injects the leaf 08
	// shim via SetVoiceAudioDialer.
	app.voice = models.NewVoiceSessionModel(rpc)
	app.commandHandler.SetVoiceSessionModel(app.voice)

	// Initialize STT (speech-to-text) from client config
	if clientConfig.STT.Enabled {
		app.chat.InitSTT(
			stt.Config{
				Engine:   clientConfig.STT.Engine,
				Language: clientConfig.STT.Language,
			},
			true,
			clientConfig.STT.AutoSend,
		)
	}

	// Initialize TTS (text-to-speech) with config merging
	// Priority: client.json5 overrides meept.json5 for Enabled/Engine/Voice
	// Playback and Behavior come from meept.json5 (or defaults)
	if clientConfig.TTS.Enabled {
		// Start with main config TTS settings as base
		mainCfg := loadMainConfigForTTS()
		ttsCfg := tts.Config{
			Engine:    clientConfig.TTS.Engine, // client.json5 overrides
			Voice:     clientConfig.TTS.Voice,  // client.json5 overrides
			VoicePath: "",
			Playback:  mainCfg.Playback, // from meept.json5
			Behavior:  mainCfg.Behavior, // from meept.json5
		}
		// Client config can override playback/behavior if specified
		if clientConfig.TTS.Playback.Volume != 0 {
			ttsCfg.Playback.Volume = clientConfig.TTS.Playback.Volume
		}
		if clientConfig.TTS.Playback.Rate != 0 {
			ttsCfg.Playback.Rate = clientConfig.TTS.Playback.Rate
		}
		if clientConfig.TTS.Behavior.InterruptOnNewMsg {
			ttsCfg.Behavior.InterruptOnNewMsg = clientConfig.TTS.Behavior.InterruptOnNewMsg
		}
		if clientConfig.TTS.Behavior.MaxQueueSize != 0 {
			ttsCfg.Behavior.MaxQueueSize = clientConfig.TTS.Behavior.MaxQueueSize
		}

		// Set default voice path
		voicePath, err := tts.DefaultVoicePath(ttsCfg.Voice)
		if err == nil {
			ttsCfg.Piper.ModelPath = voicePath
			ttsCfg.Piper.ConfigPath = voicePath + ".json"
		}

		if mgr, err := tts.NewManager(ttsCfg); err == nil {
			app.ttsManager = mgr
			app.chat.InitTTS(mgr, true)
		} else {
			fmt.Fprintf(os.Stderr, "Warning: TTS initialization failed: %v\n", err)
		}
	}

	// Initialize verbosity from client config
	app.verbosity = parseVerbosity(clientConfig.Chat.Verbosity)
	if app.chat != nil {
		app.chat.SetVerbosity(int(app.verbosity))
	}

	return app
}

// SetVoiceAudioDialer injects the leaf 08 client audio shim dialer
// (voice.NewRawMicCapture + voice.NewSpeakerSink over the open call's
// pair sockets). cmd/meept calls this right after NewApp; without it
// /voice runs control-only (open/end/status, no audio). Must be called
// before the program runs.
func (a *App) SetVoiceAudioDialer(d models.VoiceAudioDialer) {
	if a.voice != nil {
		a.voice.SetAudioDialer(d)
	}
}

// SetTargetSession sets a session ID to load on startup. Must be called
// before Init() so that loadSession picks up the target session.
func (a *App) SetTargetSession(sessionID string) {
	if sessionID != "" {
		a.targetSessionID = sessionID
	}
}

// repaintDims returns the current window dimensions for the C7 live-swap
// repaint (tea.WindowSizeMsg resend). Before the first WindowSizeMsg the
// app falls back to the 80x24 construction default.
func (a *App) repaintDims() (int, int) {
	w, h := a.width, a.height
	if w <= 0 || h <= 0 {
		return 80, 24
	}
	return w, h
}

// ActiveModal reports the currently open modal (ModalNone when closed).
// Read accessor for status surfaces and behavioral tests.
func (a *App) ActiveModal() ModalType {
	return a.activeModal
}

// ActiveView reports the current top-level view.
// Read accessor for status surfaces and behavioral tests.
func (a *App) ActiveView() ViewType {
	return a.currentView
}

// ActiveSessionID reports the current session's ID ("" when none).
// Read accessor for status surfaces and behavioral tests.
func (a *App) ActiveSessionID() string {
	if a.currentSession == nil {
		return ""
	}
	return a.currentSession.ID
}

// ProjectInfoSettled reports whether a project-info fetch that observed
// the loaded session has been applied to the model. The e2e driver polls
// this to wait out the async session->project fetch chain before taking a
// snapshot (#569). Safe to call while the tea event loop runs: it reads
// an atomic set on the Update goroutine.
func (a *App) ProjectInfoSettled() bool {
	return a.projectInfoSettled.Load()
}

// ChatSessionID reports the session ID the chat model is bound to (the
// transcript target). Read accessor for status surfaces and behavioral
// tests; empty when no session is loaded.
func (a *App) ChatSessionID() string {
	return a.chat.SessionID()
}

// ChatTranscriptExcerpt returns the raw (unstyled) content of every
// message in the chat transcript - the deterministic text surface for
// headless assertions (View() output is styled and word-wrapped, which
// no test wants to match against).
func (a *App) ChatTranscriptExcerpt() []string {
	if a.chat == nil {
		return nil
	}
	msgs := a.chat.GetMessages()
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.Content)
	}
	return out
}

// ChatInputValue reports the current chat input buffer (read accessor
// for behavioral tests and headless e2e assertions).
func (a *App) ChatInputValue() string {
	if a.chat == nil {
		return ""
	}
	return a.chat.GetInputValue()
}

// loadMainConfigForTTS loads the main meept.json5 config and returns TTS settings.
// Used for config merging: meept.json5 provides Playback and Behavior defaults,
// while client.json5 can override Enabled, Engine, and Voice.
func loadMainConfigForTTS() tts.Config {
	// Default TTS config
	defaultCfg := tts.Config{
		Playback: tts.PlaybackConfig{
			Volume: 1.0,
			Rate:   1.0,
		},
		Behavior: tts.BehaviorConfig{
			InterruptOnNewMsg: true,
			MaxQueueSize:      5,
		},
	}

	// Try project-local first
	mainPath := ".meept/meept.json5"
	if cfg := loadMainConfigFile(mainPath); cfg != nil {
		return *cfg
	}

	// Try user home directory
	homeDir, err := os.UserHomeDir()
	if err == nil {
		homePath := filepath.Join(homeDir, ".meept", "meept.json5")
		if cfg := loadMainConfigFile(homePath); cfg != nil {
			return *cfg
		}
	}

	return defaultCfg
}

// loadMainConfigFile loads TTS config from main meept.json5 file.
func loadMainConfigFile(path string) *tts.Config {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}

	// Parse JSON5
	standardJSON, err := hujson.Standardize(data)
	if err != nil {
		return nil
	}

	// Unmarshal into main config schema to get TTS section
	var mainCfg config.Config
	if err := json.Unmarshal(standardJSON, &mainCfg); err != nil {
		return nil
	}

	// Convert main config TTS to tts.Config (type conversion)
	return &tts.Config{
		Engine: mainCfg.TTS.Engine,
		Voice:  mainCfg.TTS.Voice,
		Playback: tts.PlaybackConfig{
			Volume: mainCfg.TTS.Playback.Volume,
			Rate:   mainCfg.TTS.Playback.Rate,
		},
		Behavior: tts.BehaviorConfig{
			ReadOwnMessages:   mainCfg.TTS.Behavior.ReadOwnMessages,
			InterruptOnNewMsg: mainCfg.TTS.Behavior.InterruptOnNewMsg,
			QueueMessages:     mainCfg.TTS.Behavior.QueueMessages,
			MaxQueueSize:      mainCfg.TTS.Behavior.MaxQueueSize,
		},
	}
}

// loadBranchesEnabled loads the session.branches_enabled flag from the main config.
// Returns false if config file is missing or parse fails (branches disabled by default).
func loadBranchesEnabled() bool {
	// Try project-local first
	mainPath := ".meept/meept.json5"
	if enabled, ok := loadBranchesEnabledFromFile(mainPath); ok {
		return enabled
	}

	// Try user home directory
	homeDir, err := os.UserHomeDir()
	if err == nil {
		homePath := filepath.Join(homeDir, ".meept", "meept.json5")
		if enabled, ok := loadBranchesEnabledFromFile(homePath); ok {
			return enabled
		}
	}

	// Default: branches disabled (use session fork instead)
	return false
}

// loadBranchesEnabledFromFile reads branches_enabled from a specific config file.
func loadBranchesEnabledFromFile(path string) (bool, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}

	standardJSON, err := hujson.Standardize(data)
	if err != nil {
		return false, false
	}

	var mainCfg config.Config
	if err := json.Unmarshal(standardJSON, &mainCfg); err != nil {
		return false, false
	}

	return mainCfg.Session.BranchesEnabled, true
}

// Init initializes the application.
func (a *App) Init() tea.Cmd {
	return tea.Batch(
		a.connectDaemon,
		a.loadSession,
		a.pendingChangesTick(),
	)
}

// loadSession attempts to load or create a session using SessionManager.
// Dispatched by both App.Init and the ConnectSuccessMsg handler; the
// once-guard makes the second dispatch return the FIRST load's message
// instead of two cmd goroutines racing sessionMgr (double load per
// startup). The loaded-once message is replayed to the second caller —
// harmless: SessionLoadedMsg is idempotent (re-binds the same session).
func (a *App) loadSession() tea.Msg {
	a.loadSessionMu.Lock()
	defer a.loadSessionMu.Unlock()
	if a.sessionLoadIssued {
		return nil
	}
	msg := a.loadSessionImpl()
	if slm, ok := msg.(SessionLoadedMsg); ok && slm.Session != nil {
		a.sessionLoadIssued = true
	}
	return msg
}

func (a *App) loadSessionImpl() tea.Msg {
	// Wait for connection first - this will be called after connectDaemon
	if !a.rpc.IsConnected() {
		return nil
	}

	// If a target session was specified (e.g., --session flag), load it first.
	if a.targetSessionID != "" {
		resp, err := a.rpc.ListSessions()
		if err == nil {
			for _, sess := range resp.Sessions {
				if sess.ID == a.targetSessionID {
					a.sessionMgr.SetSession(&sess)
					a.armRestoreAwareness(&sess)
					return SessionLoadedMsg{Session: &sess, IsNew: false, AutoResume: true}
				}
			}
		}
		// Target not found — fall through to normal resume/create logic
		slog.Warn("target session not found, falling back to default", "session_id", a.targetSessionID)
	}

	// Auto-resume: try to load most recent session before using default.
	// The resumed session must LOOK resumed: an empty ID means the
	// backend answered with an empty shell (unseeded test recorder,
	// degraded daemon) - binding it would rebind every surface to ""
	// and orphan the session the caller already loaded. Fall through to
	// create/default instead.
	//
	// NO-resume rule for live transcripts: when a session is ALREADY
	// loaded and bound (chat has a session id), neither auto-resume nor
	// the create-default fallback fires again. A late duplicate load
	// re-binding every surface to another (or empty) session mid-turn
	// silently orphans live state (observed: an approval card rendered
	// into a transcript that was re-bound away milliseconds later).
	// Resume/create are STARTUP actions only: the first SessionLoadedMsg
	// wins, later dispatches are no-ops.
	if a.ChatSessionID() != "" {
		return nil
	}
	if a.clientConfig.Session.AutoResume && a.ChatSessionID() == "" {
		session, err := a.rpc.GetMostRecentSession()
		if err == nil && session != nil && session.ID != "" {
			a.sessionMgr.SetSession(session)
			a.armRestoreAwareness(session)
			return SessionLoadedMsg{Session: session, IsNew: false, AutoResume: true}
		}
	}

	// Fall back to creating a new session (same logic as SessionManager would do)
	session, err := a.rpc.CreateSession(a.clientConfig.Session.DefaultName, a.projectDir)
	if err != nil {
		return SessionLoadedMsg{Session: nil, Err: err, IsNew: false, AutoResume: true}
	}
	a.sessionMgr.SetSession(session)
	return SessionLoadedMsg{Session: session, IsNew: true, AutoResume: true}
}

// armRestoreAwareness arms the pending-turn rebuild for a RESUMED
// session (03-context/01 T4 resume contract consumed client-side;
// leaf 05-navigation/03 T1). The next tasks fetch reports this
// session's non-terminal tasks exactly once, and each one is marked
// interrupted in the chat transcript instead of vanishing silently
// (F-ORCH-7).
func (a *App) armRestoreAwareness(session *types.Session) {
	if a.tasks == nil || a.chat == nil || session == nil {
		return
	}
	a.restoreSettled.Store(false)
	a.tasks.ArmRestoreAwareness(func(awareness models.RestoreAwareness) {
		for _, t := range awareness.Tasks {
			name := t.Name
			if name == "" {
				name = t.ID
			}
			a.chat.AddSystemMessage(fmt.Sprintf(
				"[restore] interrupted work on this session: task %q (%s) was still %s when the daemon stopped; review it in the tasks view or restart it",
				name, t.ID, t.State))
		}
		a.restoreSettled.Store(true)
	})
}

// SessionLoadSettled reports whether the first SessionLoadedMsg has been
// handled. Safe to poll while the tea event loop runs: it reads an atomic
// set on the Update goroutine.
func (a *App) SessionLoadSettled() bool {
	return a.sessionLoadSettled.Load()
}

// RestoreSettled reports whether the post-restore tasks awareness sink has
// run for the loaded session (the interrupted-work marker, if any, is on
// the transcript). Safe to poll while the tea event loop runs: it reads an
// atomic set on the Update goroutine.
func (a *App) RestoreSettled() bool {
	return a.restoreSettled.Load()
}

// SessionLoadedMsg indicates a session was loaded or created.
type SessionLoadedMsg struct {
	Session *types.Session
	IsNew   bool
	Err     error
	// AutoResume marks a STARTUP load result (auto-resume /
	// create-default / target-session load from the ConnectSuccess
	// init). Resume/create are startup actions only: a stale startup
	// result landing after an explicit SessionLoadedMsg already bound a
	// different session must NOT rebind every surface mid-turn
	// (06-planning/03: the rebind orphaned the live transcript --
	// "the first SessionLoadedMsg wins", now enforced on the event
	// loop, not only inside the cmd goroutine).
	AutoResume bool
}

// connectDaemon is a command that connects to the daemon.
func (a *App) connectDaemon() tea.Msg {
	if err := a.rpc.Connect(); err != nil {
		return ConnectErrorMsg{Err: err}
	}
	// Connect the event stream RPC client on its own connection.
	// Event streaming is non-critical; if this fails we still report success
	// on the main connection but log the failure for debugging.
	if a.eventRPC != nil {
		if err := a.eventRPC.Connect(); err != nil {
			slog.Debug("event RPC connect failed (event streaming may be degraded)", "error", err)
		}
	}
	return ConnectSuccessMsg{}
}

// ConnectSuccessMsg indicates successful daemon connection.
type ConnectSuccessMsg struct{}

// ConnectErrorMsg indicates a connection error.
type ConnectErrorMsg struct {
	Err error
}

// TemplateNamesLoadedMsg carries template names fetched from the daemon for
// autocomplete integration.
type TemplateNamesLoadedMsg struct {
	Names []string
}

// fetchTemplateNames fetches available template names from the daemon and
// returns them as a TemplateNamesLoadedMsg for the autocomplete system.
func (a *App) fetchTemplateNames() tea.Msg {
	if a.rpc == nil || !a.rpc.IsConnected() {
		return TemplateNamesLoadedMsg{}
	}

	templates, err := a.rpc.ListTemplates()
	if err != nil {
		// Non-fatal: template names are optional for autocomplete
		return TemplateNamesLoadedMsg{}
	}

	names := make([]string, len(templates))
	for i, t := range templates {
		names[i] = t.Name
	}

	return TemplateNamesLoadedMsg{Names: names}
}

// fetchCurrentProject fetches the current project info from the daemon and
// updates the project indicator fields on the App. It reads from the CURRENT
// SESSION's project binding (a.currentSession.ProjectID) rather than scanning
// for the globally-active project, so switching projects in one session does
// not affect what is displayed for another (B1).
func (a *App) fetchCurrentProject() tea.Msg {
	if a.rpc == nil || !a.rpc.IsConnected() {
		return ProjectInfoUpdatedMsg{}
	}

	// Snapshot the session under loadSessionMu: a.currentSession is written
	// by App.Update on the event-loop goroutine (SessionLoadedMsg and the
	// project-bind paths), while THIS cmd runs on a tea.Batch commands
	// goroutine. Reading the pointer + its ProjectID unlocked raced the
	// write (-race, golden queue view, fix-wave 2026-10-06).
	a.loadSessionMu.Lock()
	session := a.currentSession
	a.loadSessionMu.Unlock()

	// No current session -> the project indicator is not resolvable yet;
	// the fetch re-runs after SessionLoadedMsg.
	if session == nil {
		return ProjectInfoUpdatedMsg{}
	}
	// Session loaded but unbound: the indicator is legitimately empty and
	// the fetch chain is settled.
	if session.ProjectID == "" {
		return ProjectInfoUpdatedMsg{SessionBound: true}
	}

	projectID := session.ProjectID
	p, err := a.rpc.GetProject(projectID)
	if err != nil {
		// The bound project may have been unregistered, or the daemon may
		// be momentarily unavailable. Show empty rather than crashing.
		return ProjectInfoUpdatedMsg{SessionBound: true}
	}

	dirty := false
	branch := ""
	if p.Mode == "git" {
		status, err := a.rpc.ProjectStatus(p.ID)
		if err == nil {
			dirty = status.Dirty
			branch = status.Branch
		}
	}
	return ProjectInfoUpdatedMsg{
		ProjectID:    p.ID,
		ProjectName:  p.Name,
		ProjectMode:  p.Mode,
		Dirty:        dirty,
		Branch:       branch,
		SessionBound: true,
	}
}

// ProjectInfoUpdatedMsg carries updated project info to the App model.
type ProjectInfoUpdatedMsg struct {
	ProjectID   string
	ProjectName string
	ProjectMode string
	Dirty       bool
	Branch      string
	// SessionBound is true when the fetch observed a loaded session (the
	// indicator is resolved, possibly to the empty state). False only for
	// the pre-session fetch that Init batches in parallel with loadSession.
	SessionBound bool
}

// flashTab marks view v's tab indicator as newly active.
//
// The map is lazily initialised HERE rather than assumed: NewApp allocates it,
// but an App built by struct literal — the headless harness's createTestApp,
// and any zero-value App a test constructs — leaves tabFlash nil, where a
// plain map write panics (issue #280). bubbletea's default catch-panics turned
// that into a swallowed panic, so the flash silently never appeared there
// instead of failing loudly.
func (a *App) flashTab(v ViewType) {
	if a.tabFlash == nil {
		a.tabFlash = make(map[ViewType]bool)
	}
	a.tabFlash[v] = true
	a.tabFlashTime = time.Now()
}

// Update handles messages and updates the model.
func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height

		// Calculate responsive layout based on terminal width. The
		// returned cmd MUST be delivered through the event loop, not
		// spawned, so any command it arms is owned by the program.
		layoutCmd := a.calculateLayout()

		// Calculate reserved height for chrome (header + status bar)
		chromeHeight := 1 // status bar
		headerOffset := 0
		if a.clientConfig.Rendering.ShowHeader {
			chromeHeight = 2 // header + status bar
			headerOffset = 2 // header line + newline
		}

		// Shell geometry (TUI-C1): rail | column | main | panel. One
		// snapshot drives both the sizing below and the View() composition,
		// so the drawn regions and the region widths can never disagree.
		a.cols = shellColumns(msg.Width)
		if a.cols.Panel == 0 {
			// No room: the panel column is not rendered, so it must not
			// hold focus either (it would swallow j/k from the view).
			a.panel.Focused = false
			a.panel.Scroll = 0
		}
		a.columnWidth = a.cols.Column

		// Update sub-models with remaining width. The main pane carries its
		// own two-row header block (title row + bottom rule) inside the
		// section height (C4), so every main sub-model is two rows shorter.
		mainWidth := max(msg.Width-a.cols.Rail-a.columnWidth-a.panelViewWidth(), 1)
		viewHeight := max(msg.Height-chromeHeight-mainHeaderHeight, 1)
		a.chat.SetSize(mainWidth, viewHeight)
		a.chat.SetScreenYOffset(headerOffset + mainHeaderHeight)
		a.chat.SetScreenXOffset(a.cols.Rail + a.columnWidth)
		a.sessions.SetSize(mainWidth, viewHeight)
		a.tasks.SetSize(mainWidth, viewHeight)
		a.queue.SetSize(mainWidth, viewHeight)
		a.memory.SetSize(mainWidth, viewHeight)
		a.plans.SetSize(mainWidth, viewHeight)
		if a.memoryReview != nil {
			a.memoryReview.SetSize(mainWidth, viewHeight)
		}
		if a.search != nil {
			a.search.SetSize(mainWidth, viewHeight)
		}
		if a.agents != nil {
			a.agents.SetSize(mainWidth, viewHeight)
		}
		if a.activity != nil {
			a.activity.SetSize(mainWidth, viewHeight)
		}
		if a.kanban != nil {
			a.kanban.SetSize(mainWidth, viewHeight)
		}

		if layoutCmd != nil {
			return a, layoutCmd
		}
		return a, nil

	case tea.MouseMsg:
		// Shell chrome owns the rail column and the context panel (TUI-C1):
		// a click there selects a section, a panel tab or the panel body
		// before the active view sees it. Everywhere else the message falls
		// through to the view's own mouse handling (chat selection, drag).
		if cmd, handled := a.handleShellMouse(msg); handled {
			return a, cmd
		}

	case tea.KeyPressMsg:
		// KeyPressMsg dispatch order (keep it in this order):
		//   1. ctrl+c / ctrl+d / ctrl+g           (global app commands)
		//   2. activeModal gate                    (modal owns every key)
		//   3. ctrl+\                              (panel toggle)
		//   4. ctrl+x / ctrl+t/m/s/v/p/b           (global ctrl chords)
		//   5. Esc                                 -> handleEsc (esc_context.go)
		//   6. slash autocomplete popup            (chat input only; Tab/Esc local)
		//   7. Tab / Shift+Tab                     (global 4-stop focus cycle)
		//   8. pane routers: panel, then column    (focused pane swallows
		//                                           plain keys; ctrl+/alt+ fall
		//                                           through to the view)
		//   9. view-specific app keys (overwatch r) + view delegation
		// The pane routers run AFTER the global ctrl chords so ctrl+x/ctrl+d/
		// ctrl+\/ctrl+c always work while a pane holds focus.
		a.normalizeShellFocus()

		// Handle Ctrl+C - copy selection or double-press to exit
		if msg.String() == "ctrl+c" {
			// First check: if chat viewport has active text selection, copy it
			if a.chat != nil && a.currentView == ViewChat && a.chat.HasSelection() {
				return a, a.chat.CopySelection()
			}

			now := time.Now()
			if now.Sub(a.lastCtrlC) < a.doublePressTTL {
				if a.eventStream != nil {
					a.eventStream.Stop()
				}
				// Voice session teardown (leaf 13a): a live local call ends
				// via voice.local.end before the app quits (no reaper wait).
				if a.voice != nil {
					a.voice.Teardown()
				}
				a.rpc.Close()
				if a.eventRPC != nil {
					a.eventRPC.Close()
				}
				if a.ttsManager != nil {
					a.ttsManager.Close()
				}
				return a, tea.Quit
			}
			a.lastCtrlC = now

			// If chat is loading, stop current work
			if a.chat != nil && a.chat.IsLoading() {
				cmd := a.stopCurrentWork()
				return a, cmd
			}

			// Show hint message
			a.statusMessage = "press ctrl+c again to exit"
			a.statusMessageTime = time.Now()
			return a, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
		}

		// ctrl+d opens the context panel on its changes tab (leaf 05-03).
		// The pending-changes modal is gone: the panel's change cards are
		// the one review surface, and a destructive accept costs a second
		// keystroke there (arm the option, then enter). The former
		// double-press-to-exit binding lives entirely on ctrl+c, so this
		// key is free for the review surface.
		if msg.String() == "ctrl+d" {
			return a, a.openChangesPanel()
		}

		// Handle Ctrl+G - open the project-binding prompt for the current
		// session (TUI/GUI parity with the Flutter ProjectPromptDialog).
		// The dialog also auto-opens on session switch when the session
		// carries no project context (see SessionSwitchMsg).
		if msg.String() == "ctrl+g" {
			// Already open: ignore instead of resetting selection.
			if a.activeModal == ModalProjectPrompt {
				return a, nil
			}
			if a.currentSession == nil {
				a.statusMessage = "no active session"
				a.statusMessageTime = time.Now()
				return a, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
					return StatusMessageClearMsg{}
				})
			}
			a.activeModal = ModalProjectPrompt
			a.projectPrompt.Show(a.currentSession.ID, projectPromptDefaultPath(a.currentSession))
			return a, nil
		}

		// Handle modal key input first
		if a.activeModal != ModalNone {
			return a.handleModalKey(msg)
		}

		// Shell chrome (TUI-C1): ctrl+\ toggles the context panel. The panel
		// key router itself runs after the global ctrl chords below (see the
		// dispatch-order comment at the top of this case).
		if msg.String() == "ctrl+\\" {
			return a, a.togglePanel()
		}

		// Check for Ctrl+X to open command palette
		if key.Matches(msg, a.keys.Command) {
			a.activeModal = ModalCommandPalette
			a.commandPalette.Show()
			return a, nil
		}

		// Overwatch refresh (TUI-C2): `r` re-fetches the mission board. The
		// board has no sub-model, so the key is answered here rather than
		// delegated. A focused pane owns every plain key, so skip it there.
		if a.currentView == ViewOverwatch && msg.String() == "r" && !a.shellPaneFocused() {
			return a, a.fetchOverwatchCmd()
		}

		// Check for Ctrl+T to toggle TTS
		if key.Matches(msg, a.keys.ToggleTTS) {
			return a, a.toggleTTS()
		}

		// Check for Ctrl+M to toggle markdown rendering (GUI parity:
		// rendering.markdown pref, applied live).
		if key.Matches(msg, a.keys.ToggleMarkdown) {
			a.chat.ToggleMarkdown()
			state := "off"
			if a.chat.IsMarkdownEnabled() {
				state = "on"
			}
			a.statusMessage = fmt.Sprintf("markdown: %s", state)
			a.statusMessageTime = time.Now()
			return a, nil
		}

		// Check for Ctrl+S: toggle steer mode when the agent is active.
		if msg.String() == "ctrl+s" {
			return a, a.toggleSteer()
		}

		// Check for Ctrl+V: cycle verbosity level
		if msg.String() == "ctrl+v" {
			return a, a.cycleVerbosity()
		}

		// Check for Ctrl+P to open fuzzy finder
		if msg.String() == "ctrl+p" {
			if a.fuzzyFinder == nil {
				a.statusMessage = "fuzzy finder not initialized"
				a.statusMessageTime = time.Now()
				return a, nil
			}
			a.activeModal = ModalFuzzyFinder
			a.fuzzyFinder.Show()
			return a, tea.Batch(a.fuzzyFinder.FetchSessions(), a.fuzzyFinder.FetchTasks())
		}

		// Check for Ctrl+B to show branch picker (only if branches are enabled)
		if msg.String() == "ctrl+b" {
			if !a.branchesEnabled {
				a.statusMessage = "branches disabled (use session fork instead)"
				a.statusMessageTime = time.Now()
				return a, tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
					return StatusMessageClearMsg{}
				})
			}
			if a.currentSession == nil {
				a.statusMessage = "no active session"
				a.statusMessageTime = time.Now()
				return a, tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
					return StatusMessageClearMsg{}
				})
			}
			a.activeModal = ModalBranchPicker
			a.branchPicker.Show()
			if a.currentSession.Name != "" {
				a.branchPicker.SetActiveBranchID(a.currentSession.Name)
			}
			return a, a.branchPicker.RefreshBranches(a.currentSession.ID)
		}

		// Esc obeys the context-only rule (esc_context.go): release the
		// focused pane to its parent, else run the active view's own Esc
		// cascade once; a view is only left for an explicit parent (search ->
		// chat). It never jumps back to the chat input from another section.
		if msg.String() == KeyEsc {
			return a, a.handleEsc()
		}

		// Delegate based on focus
		// Slash command autocomplete handling (checked before direct Enter
		// interception so autocomplete selection takes priority when visible)
		if a.currentView == ViewChat && a.appFocus == FocusChat && a.slashAutocomplete != nil {
			// Check if autocomplete is visible
			if a.slashAutocomplete.IsVisible() {
				result, cmd := a.slashAutocomplete.HandleKey(msg.String())
				if result == HandleKeyNavigated {
					// Navigation keys (including escape) - consume and return
					return a, cmd
				}
				if result == HandleKeyInsert && cmd != nil {
					return a, cmd
				}
				// PassThrough - continue to normal input handling
			}

			// Check for slash command trigger: "/" at start of input
			// Show popup immediately when "/" is typed on empty input
			if msg.String() == "/" {
				input := a.chat.GetInputValue()
				// Debug logging - write to file for inspection
				DebugLog(fmt.Sprintf("SLASH /: input=%q (len=%d), appFocus=%v, currentView=%v", input, len(input), a.appFocus, a.currentView))

				if input == "" || strings.HasPrefix(input, "/") {
					a.slashAutocomplete.Show("")
					DebugLog(fmt.Sprintf("SLASH Show(): visible=%v, filtered=%d commands", a.slashAutocomplete.IsVisible(), len(a.slashAutocomplete.GetFilteredCommands())))
				} else {
					DebugLog("SLASH: NOT showing popup, input condition failed")
				}
			}

			// Handle Enter for slash command execution (when autocomplete is
			// not visible or autocomplete returned PassThrough for Enter)
			if msg.String() == KeyEnter {
				input := a.chat.GetInputValue()
				if strings.HasPrefix(strings.TrimSpace(input), "/") {
					cmd := ParseSlash(input)
					if cmd != nil {
						// Record the slash command in session input history
						// so Up-arrow can recall it (B3-TUI).
						a.chat.RecordToHistory(input)
						a.chat.SetInputValue("")
						a.slashAutocomplete.Hide()
						return a, a.commandHandler.Execute(cmd)
					}
				}
			}
		} else if a.currentView == ViewChat && a.appFocus == FocusChat && msg.String() == KeyEnter {
			// Slash command detection - intercept Enter when input starts with "/"
			// (only when autocomplete is not initialized)
			input := a.chat.GetInputValue()
			if strings.HasPrefix(strings.TrimSpace(input), "/") {
				// Parse the slash command
				cmd := ParseSlash(input)
				if cmd != nil {
					// Record the slash command in session input history
					// so Up-arrow can recall it (B3-TUI).
					a.chat.RecordToHistory(input)
					// Clear the input
					a.chat.SetInputValue("")
					// Execute the command
					return a, a.commandHandler.Execute(cmd)
				}
			}
		}

		// Shell focus cycle (Tab / Shift+Tab) from ANY view. The four visible
		// stops are walked in shell_focus.go (input -> viewport -> column ->
		// panel -> input, skipping panes the shell does not render; non-chat
		// views have no input stop). A modal returned above and the slash
		// popup above consumed its own Tab, so only pane cycling reaches here.
		if msg.String() == KeyTab || msg.String() == "shift+tab" {
			return a, a.cycleShellFocus(msg.String() == "shift+tab")
		}

		// Pane routers (after every global ctrl chord and after Tab/Esc):
		// the focused pane is the one key owner. It answers what it knows and
		// swallows every plain key; ctrl+/alt+ chords fall through so the
		// global handlers above keep working. Context panel first, then the
		// session column (the panel and column never hold focus together).
		if a.panelHoldsFocus() {
			// Right-panel Left/Right = panel tab cycle (A-07). h/l alias.
			switch msg.String() {
			case KeyLeft, "h":
				a.panelTabStep(-1)
				return a, nil
			case KeyRight, "l":
				a.panelTabStep(1)
				return a, nil
			}
			if cmd, handled := a.handlePanelKey(msg.String()); handled {
				return a, cmd
			}
			if !isShellModifierChord(msg) {
				return a, nil
			}
		}
		if a.columnHoldsFocus() {
			if cmd, handled := a.handleColumnFocusKey(msg); handled {
				return a, cmd
			}
		}

		// Viewport Left/Right = section tabs (A-10). Only while the main
		// pane owns the keys: the chat composer (FocusInput) keeps the
		// caret keys, and a view with a focused sub-input keeps them too.
		if a.appFocus == FocusChat && (msg.String() == KeyLeft || msg.String() == KeyRight) {
			if a.currentView != ViewChat || (a.chat != nil && a.chat.Focused() == models.FocusViewport) {
				if a.viewportSectionNavAllowed() {
					delta := 1
					if msg.String() == KeyLeft {
						delta = -1
					}
					return a, a.cycleSection(delta)
				}
			}
		}

		// Otherwise fall through to delegate to current view

	case ConnectSuccessMsg:
		a.err = nil
		// Session column data (C6): fetch the session list on connect so the
		// column is never empty after connecting; the sessions model backs
		// the column beside every view.
		cmds := []tea.Cmd{a.initCurrentView(), a.loadSession, a.fetchTemplateNames, a.fetchCurrentProject}
		if a.eventStream != nil {
			cmds = append(cmds, a.eventStream.Start())
		}
		if a.sessions != nil {
			cmds = append(cmds, a.sessions.Init())
		}
		return a, tea.Batch(cmds...)

	case models.SessionsUpdateMsg:
		// The sessions model feeds the shell's session column, so it must
		// consume its own update whichever view is active. Hand the model's
		// rows to the column, then re-mark the current session.
		if a.sessions == nil {
			return a, nil
		}
		cmd := a.sessions.Update(msg)
		col := a.columnModel()
		col.Update(SessionListMsg{Sessions: a.sessions.Rows()})
		col.Update(a.columnCollectionsMsg())
		if a.currentSession != nil {
			col.selectByID(a.currentSession.ID)
		}
		return a, cmd

	case models.CollectionsUpdateMsg, models.CollectionCreatedMsg:
		// Collections lane (shell column, A-06): the sessions model owns the
		// collections cache; push the refreshed rows into the column.
		if a.sessions == nil {
			return a, nil
		}
		cmd := a.sessions.Update(msg)
		a.syncColumnCollections()
		return a, cmd

	case SessionColumnFetchCollectionsMsg:
		// Lazy collections fetch armed by the column entering its
		// collections lane (once per page load).
		if a.sessions == nil {
			return a, nil
		}
		return a, a.sessions.FetchCollections()

	case SessionLoadedMsg:
		// Stale startup result guard: an AutoResume-marked load that
		// lands after an explicit load already bound a DIFFERENT session
		// is dropped (see the field comment). Idempotent binds (same
		// session) still pass through.
		if msg.AutoResume && a.currentSession != nil && msg.Session != nil && msg.Session.ID != a.currentSession.ID {
			slog.Debug("dropping stale startup session load", "stale", msg.Session.ID, "bound", a.currentSession.ID)
			return a, nil
		}
		// Replayed startup load: App.Init and ConnectSuccessMsg both
		// dispatch loadSession and the once-guard hands the SECOND caller
		// the first load's message. Re-running the bind for the same
		// already-settled session is not harmless: chat.SetSession wipes
		// chat.Init's welcome bubble and the transcript rebuilds empty
		// (TestGoldenShell failed on CI: duplicate landed after Ctrl+X-c).
		if msg.AutoResume && msg.Session != nil && a.currentSession != nil &&
			msg.Session.ID == a.currentSession.ID && a.sessionLoadSettled.Load() {
			slog.Debug("dropping replayed startup session load", "session", msg.Session.ID)
			return a, nil
		}
		// Release the create-in-flight latch (a SessionLoadedMsg with
		// Session:nil is a failed create; either way this create is done).
		a.createInFlight = false
		// A new session load starts a fresh settle window; it flips true
		// once the transcript rebuild (if one is armed) has been applied.
		a.sessionLoadSettled.Store(false)
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("session error: %v", msg.Err)
			a.statusMessageTime = time.Now()
			a.sessionLoadSettled.Store(true)
		} else if msg.Session != nil {
			// Check if session lacks project binding (legacy session)
			if !msg.IsNew && msg.Session.ProjectPath == "" && msg.Session.DetectionContext == nil {
				// Show project prompt for legacy session
				cwd, _ := os.Getwd()
				a.projectPromptSessionID = msg.Session.ID
				a.projectPromptDefaultPath = cwd
				a.showProjectPrompt = true
				a.statusMessage = "Session has no project bound - press P to pick project"
				a.statusMessageTime = time.Now()
			}

			// Write a.currentSession under loadSessionMu: fetchCurrentProject
			// (a tea.Batch cmd) snapshots the pointer under the same mutex —
			// the event-loop write and the commands-goroutine read raced
			// (-race, fix-wave 2026-10-06).
			a.loadSessionMu.Lock()
			a.currentSession = msg.Session
			a.loadSessionMu.Unlock()
			// Wire up session ID for tasks FilterMine feature
			a.tasks.SetCurrentSession(msg.Session.ID)
			// Wire up session ID for plans filtering
			a.plans.SetSession(msg.Session.ID)
			sessionCmd := a.chat.SetSession(msg.Session)
			// SetSession arms the deferred session.messages.get rebuild
			// when the session has no local buffer and the RPC is
			// connected; IsSessionLoadSettled() stays false while it is in
			// flight. Only settle the startup load once the transcript
			// rebuild has been applied too, or a test's welcome bubble can
			// be wiped by the rebuild landing after it.
			if a.chat.IsSessionLoadSettled() {
				a.sessionLoadSettled.Store(true)
			}
			if msg.IsNew {
				a.statusMessage = fmt.Sprintf("created session: %s", msg.Session.Name)
			} else {
				a.statusMessage = fmt.Sprintf("resumed session: %s", msg.Session.Name)
			}
			a.statusMessageTime = time.Now()
			clearCmd := tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
			refreshCmd := a.refreshPendingChanges()
			// Restored (not freshly created) session: rebuild pending-turn
			// awareness from non-terminal task state (T1). The one-shot
			// sink wired by armRestoreAwareness marks interrupted work.
			var restoreCmd tea.Cmd
			if !msg.IsNew && a.tasks != nil {
				restoreCmd = a.tasks.RestoreFetchCmd()
			}
			var batch []tea.Cmd
			if sessionCmd != nil {
				batch = append(batch, sessionCmd)
			}
			batch = append(batch, clearCmd, refreshCmd)
			if restoreCmd != nil {
				batch = append(batch, restoreCmd)
			}
			// Re-fetch the project indicator now that the session (and its
			// project binding) is loaded. Init batches fetchCurrentProject
			// in PARALLEL with loadSession, so that first fetch can run
			// before a.currentSession is set, return an empty indicator,
			// and leave the status bar without the project chip until some
			// later event triggers a refresh (#569: the chip was present in
			// one TUI run and absent in the next).
			batch = append(batch, a.fetchCurrentProject)
			return a, tea.Batch(batch...)
		}
		a.sessionLoadSettled.Store(true)
		return a, nil

	case models.TaskChipNavMsg:
		// Task-chip navigation (05-navigation T2, W14/W19): Enter on a
		// task-bearing reply opens the task detail in the tasks view
		// with fresh steps (OpenTaskDetailByID fires ListTaskSteps).
		if a.tasks != nil {
			a.tasks.OpenTaskDetailByID(msg.TaskID)
		}
		a.setView(ViewTasks)
		return a, a.initCurrentView()

	case models.TasksUpdateMsg:
		// A post-restore awareness fetch (leaf 05-navigation/03 T1) is
		// dispatched while the chat view is up, so the tasks model must
		// consume it regardless of the active view. The awareness sink
		// is one-shot, so a tasks-view user sees the same single pass
		// via the delegation below; routing it here first is what makes
		// the marker render from any view.
		if a.tasks != nil {
			a.tasks.Update(msg)
		}
		return a, nil

	case SessionListMsg:
		// Update session picker with session list
		if msg.Err == nil {
			a.sessionPicker.SetSessions(msg.Sessions)
			// Auto-select current session
			if a.currentSession != nil {
				a.sessionPicker.SetCurrentSession(a.currentSession.ID)
			}
			// Fetch plan counts for all sessions (async)
			if len(msg.Sessions) > 0 {
				return a, a.sessionPicker.FetchPlanCounts(msg.Sessions)
			}
		}
		return a, nil

	case PlanCountsMsg:
		if msg.Counts != nil {
			a.sessionPicker.SetPlanCounts(msg.Counts)
		}
		return a, nil

	case SessionSwitchMsg:
		// Switch to selected session
		// Release the create-in-flight latch ONLY for the switch this
		// create produced (FromCreate): a successful create returns
		// SessionSwitchMsg, so the latch must not survive past it — but an
		// unrelated switch (picker, search navigation) must NOT release it,
		// or a session change during an in-flight create re-opens the
		// double-create window the latch exists to close (bughunt
		// 2026-12-27 scope F, F-10).
		if msg.FromCreate {
			a.createInFlight = false
		}
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("session switch failed: %v", msg.Err)
			a.statusMessageTime = time.Now()
			return a, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
		}
		if msg.Session != nil {
			a.loadSessionMu.Lock()
			a.currentSession = msg.Session
			a.loadSessionMu.Unlock()
			if a.sessionMgr != nil {
				a.sessionMgr.SetSession(msg.Session)
			}
			a.columnModel().selectByID(msg.Session.ID)
			// Pending changes are keyed to the session that fetched them
			// (changes.go syncPendingChangesSession): a switch that
			// bypasses SessionLoadedMsg must re-key/clear them here.
			pendingCmd := a.refreshPendingChanges()
			// Wire up session ID for tasks FilterMine feature
			a.tasks.SetCurrentSession(msg.Session.ID)
			// Wire up session ID for plans filtering
			a.plans.SetSession(msg.Session.ID)
			sessionCmd := a.chat.SetSession(msg.Session)
			a.statusMessage = fmt.Sprintf("switched to: %s", msg.Session.Name)
			a.statusMessageTime = time.Now()
			clearCmd := tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
			// Switch to chat view if requested
			if msg.SwitchToChat {
				a.setView(ViewChat)
			}
			// TUI/GUI parity: the Flutter GUI prompts for a project binding
			// when an activated session carries none
			// (SessionProjectChecker.checkAndPrompt on session activation).
			promptCmd := maybePromptProject(msg.Session)
			var cmds []tea.Cmd
			if sessionCmd != nil {
				cmds = append(cmds, sessionCmd)
			}
			if promptCmd != nil {
				cmds = append(cmds, promptCmd)
			}
			if pendingCmd != nil {
				cmds = append(cmds, pendingCmd)
			}
			cmds = append(cmds, clearCmd)
			return a, tea.Batch(cmds...)
		}
		return a, nil

	case models.SessionSwitchToChatMsg:
		// Switch to selected session AND switch view to chat
		if msg.Session != nil {
			a.loadSessionMu.Lock()
			a.currentSession = msg.Session
			a.loadSessionMu.Unlock()
			if a.sessionMgr != nil {
				a.sessionMgr.SetSession(msg.Session)
			}
			a.columnModel().selectByID(msg.Session.ID)
			// Pending changes are session-keyed: re-key/clear on this
			// switch path too (bypasses SessionLoadedMsg).
			pendingCmd := a.refreshPendingChanges()
			// Wire up session ID for tasks FilterMine feature
			a.tasks.SetCurrentSession(msg.Session.ID)
			// Wire up session ID for plans filtering
			a.plans.SetSession(msg.Session.ID)
			sessionCmd := a.chat.SetSession(msg.Session)
			a.statusMessage = fmt.Sprintf("switched to: %s", msg.Session.Name)
			a.statusMessageTime = time.Now()
			clearCmd := tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
			// Switch to chat view
			a.setView(ViewChat)
			cmds := []tea.Cmd{}
			if sessionCmd != nil {
				cmds = append(cmds, sessionCmd)
			}
			if pendingCmd != nil {
				cmds = append(cmds, pendingCmd)
			}
			cmds = append(cmds, clearCmd)
			return a, tea.Batch(cmds...)
		}
		return a, nil

	case SessionCreateMsg:
		// Create a new session
		cmd := a.createSession(msg.Name)
		return a, cmd

	case SessionDeleteMsg:
		// Delete a session (legacy non-shift path). Name is unknown here, so
		// fall back to the ID for the status message.
		cmd := a.deleteSession(msg.SessionID, msg.SessionID)
		return a, cmd

	case models.ArchiveSessionRequestedMsg:
		// Soft-archive (or unarchive) a session via the sessions.archive RPC.
		// Returns a tea.Cmd so the RPC round-trip doesn't block Update; the
		// returned SessionArchivedMsg updates the status message and triggers
		// a session-list refresh so the dimming/sort takes effect immediately.
		sessionID := msg.SessionID
		sessionName := msg.SessionName
		archived := msg.Archived
		rpc := a.rpc
		return a, func() tea.Msg {
			err := rpc.ArchiveSession(sessionID, archived)
			return SessionArchivedMsg{Err: err, Archived: archived, SessionName: sessionName}
		}

	case SessionArchivedMsg:
		verb := "archived"
		if !msg.Archived {
			verb = "unarchived"
		}
		if msg.Err != nil {
			slog.Warn("archive session failed", "error", msg.Err)
			a.statusMessage = fmt.Sprintf("archive failed: %v", msg.Err)
		} else {
			a.statusMessage = fmt.Sprintf("%s: %s", verb, msg.SessionName)
		}
		a.statusMessageTime = time.Now()
		// Trigger a status-message auto-clear.
		clearCmd := tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
		// Refresh the sessions view so the new archived state shows.
		if a.sessions != nil {
			return a, tea.Batch(clearCmd, a.sessions.Init())
		}
		return a, clearCmd

	case models.DeleteSessionRequestedMsg:
		// Permanent delete (shift+D from sessions view). Dispatches the RPC
		// via deleteSession; the returned SessionDeletedMsg updates the status
		// message (success or failure) and triggers a session-list refresh —
		// mirrors the ArchiveSessionRequestedMsg flow. Do NOT set the status
		// message here; that would mislead the user if the RPC fails.
		return a, a.deleteSession(msg.SessionID, msg.SessionName)

	case SessionDeletedMsg:
		// Result of the delete RPC. Set the status message based on Err so
		// failures are surfaced to the user (the prior implementation silently
		// swallowed errors and set the success message prematurely).
		if msg.Err != nil {
			slog.Warn("delete session failed", "error", msg.Err, "session_id", msg.SessionID)
			a.statusMessage = fmt.Sprintf("delete failed: %v", msg.Err)
		} else {
			a.statusMessage = fmt.Sprintf("deleted: %s", msg.SessionName)
		}
		a.statusMessageTime = time.Now()
		// Trigger a status-message auto-clear.
		clearCmd := tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
		// Refresh the sessions view so the deleted session disappears.
		if a.sessions != nil {
			return a, tea.Batch(clearCmd, a.sessions.Init())
		}
		return a, clearCmd

	case models.OpenCreateSessionModalMsg:
		// Open rename modal for creating a new session (uses default name).
		// While a create is in flight, the modal does not open — the latch
		// in createSession already surfaced 'creating...' feedback.
		if a.createInFlight {
			return a, nil
		}
		a.activeModal = ModalSessionRename
		a.sessionRename.Show("", a.clientConfig.Session.DefaultName)
		return a, nil

	case models.OpenSearchViewMsg:
		// Switch to the search view. An empty Scope keeps the global
		// "all" search; the sessions tree opens with Scope "sessions".
		a.setView(ViewSearch)
		if a.search != nil {
			return a, a.search.Open(msg.Scope)
		}
		return a, nil

	case models.CloseSearchViewMsg:
		// Return to the chat view
		a.setView(ViewChat)
		return a, nil

	case models.NavigateToSessionMsg:
		// Navigate from search results to a session in chat view.
		// For MVP, loading the session is sufficient; scrolling to a
		// specific message is logged for future enhancement.
		if msg.SessionID != "" {
			// Find the session by ID and load it into chat
			return a, a.switchToSessionByID(msg.SessionID, msg.MessageID)
		}
		return a, nil

	case OpenRenameModalMsg:
		// Open rename modal for a session
		a.activeModal = ModalSessionRename
		a.sessionRename.Show(msg.SessionID, msg.CurrentName)
		return a, nil

	case modals.OpenProjectPromptMsg:
		// Open the project-binding prompt (TUI/GUI parity with the
		// Flutter ProjectPromptDialog). Auto-emitted on session switch
		// when the session has no project context; also reachable via
		// ctrl+g.
		if a.projectPrompt == nil {
			return a, nil
		}
		a.activeModal = ModalProjectPrompt
		a.projectPrompt.Show(msg.SessionID, msg.DefaultPath)
		return a, nil

	case modals.ThemePickedMsg:
		// Picker Enter = the same direct-set path as "/theme <name>" (C3):
		// run it synchronously on the Update goroutine, which is where
		// ApplyTheme is allowed to mutate the palette (C7 concurrency note).
		a.activeModal = ModalNone
		if a.commandHandler != nil {
			res := a.commandHandler.executeSync(&SlashCommand{Name: "theme", Args: []string{msg.Name}})
			if res != nil {
				if res.Output != "" {
					a.chat.AddSystemMessage(res.Output)
				}
				if res.Repaint {
					return a, RepaintCmd()
				}
			}
		}
		return a, nil

	case modals.ThemePickerDismissedMsg:
		// Esc: close, config untouched (C3).
		a.activeModal = ModalNone
		return a, nil

	case modals.ProjectConfirmedMsg:
		// The modal hid itself before emitting this; mirror that on the
		// App side so the overlay closes either way.
		a.activeModal = ModalNone
		// Bind the session: accepted = use the detected CWD (path-based
		// project.set, like the GUI's accept path); declined = proceed
		// unbound (the GUI's skip path).
		if msg.Accepted {
			sessionID := msg.SessionID
			path := a.projectPrompt.SessionDefaultPath()
			// Parity guard (M1/A6-3): never send project.set with the
			// "(no project detected)" placeholder — the daemon's
			// CreateOrResolve would mkdir + git-init a directory with
			// that literal name and mark it active. The GUI's accept
			// path is guarded the same way (cwd.isNotEmpty in
			// session_project_provider.dart). The modal already blocks
			// Yes while the placeholder shows; this is the last line.
			if path == "" || path == modals.NoProjectPlaceholder {
				a.statusMessage = "no current directory to bind — pick a project or continue without"
				a.statusMessageTime = time.Now()
				return a, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
					return StatusMessageClearMsg{}
				})
			}
			return a, func() tea.Msg {
				err := a.rpc.SetProjectPath(sessionID, path)
				return SetProjectResultMsg{Err: err}
			}
		}
		a.statusMessage = "continuing without a project"
		a.statusMessageTime = time.Now()
		return a, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})

	case modals.ProjectPickRequestedMsg:
		// "Pick project..." opens the existing project picker; selecting a
		// project there binds it via the ProjectSelectMsg path above.
		a.activeModal = ModalProjectPicker
		return a, a.projectPicker.RefreshProjects()

	case modals.ProjectDismissedMsg:
		// Prompt dismissed (esc): session stays unbound, matching the
		// GUI's skip path.
		a.activeModal = ModalNone
		a.statusMessage = "continuing without a project"
		a.statusMessageTime = time.Now()
		return a, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})

	case SessionRenameMsg:
		if msg.SessionID == "" {
			// Create new session (sessionID is empty when opened from create modal)
			cmd := a.createSession(msg.NewName)
			return a, cmd
		}
		// Rename a session (update description)
		cmd := a.renameSession(msg.SessionID, msg.NewName)
		return a, cmd

	case FuzzyFinderSessionsMsg:
		if a.fuzzyFinder != nil {
			a.fuzzyFinder.SetSessions(msg.Sessions)
		}
		return a, nil

	case FuzzyFinderTasksMsg:
		if a.fuzzyFinder != nil {
			a.fuzzyFinder.SetTasks(msg.Tasks)
		}
		return a, nil

	case EventStreamTickMsg:
		// Poll the daemon bus and arm the next tick.
		if a.eventStream != nil {
			return a, a.eventStream.Update(msg)
		}
		return a, nil

	case EventStreamDataMsg:
		// Process progress events directly to update chat model
		var cmds []tea.Cmd
		for _, e := range msg.Events {
			// execution-result frames (issue #160): route bot.result /
			// employee.result into the agents panel's runs sub-view.
			// parseAgentRun validates the payload; a malformed frame is
			// dropped, never a crash in the Update path.
			if run, ok := parseAgentRun(e.Topic, e.Payload); ok && a.agents != nil {
				if cmd := a.agents.Update(executionResultMsg{Run: run}); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			switch e.Topic {
			case "agent.progress":
				// Extract progress data and update chat directly
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					progressMsg := models.ProgressUpdateMsg{}
					convID := ""
					if v, ok := payloadMap["conversation_id"].(string); ok {
						convID = v
					}
					if v, ok := payloadMap["agent_id"].(string); ok {
						progressMsg.AgentID = v
					} else if v, ok := payloadMap["conversation_id"].(string); ok {
						progressMsg.AgentID = v
					}
					stage := ""
					if v, ok := payloadMap["stage"].(string); ok {
						stage = v
						progressMsg.Stage = v
					}
					if v, ok := payloadMap["detail"].(string); ok {
						progressMsg.CurrentTool = v
						if stage == "" {
							stage = v
						}
					}
					// ACP harness attribution (internal/agent/acp_executor.go
					// publishACPUpdate keys: acp_agent + persona).
					if v, ok := payloadMap["acp_agent"].(string); ok {
						progressMsg.ACPAgent = v
					}
					if v, ok := payloadMap["persona"].(string); ok {
						progressMsg.Persona = v
					}
					if v, ok := payloadMap["percent"].(float64); ok {
						progressMsg.Percent = v
					} else if iteration, ok := payloadMap["iteration"].(float64); ok {
						progressMsg.Percent = iteration * 10.0
						if progressMsg.Percent > 100 {
							progressMsg.Percent = 100
						}
					}
					if v, ok := payloadMap["token_count"].(float64); ok {
						progressMsg.TokensUsed = int(v)
					}
					// Liveness (async-turn-migration leaf 04): every
					// progress event refreshes the pending turns' stall
					// timers so a visibly-working turn is never marked
					// stalled. Text must be lowercase per UI convention.
					if stage != "" {
						a.chat.DeliverTurnProgress(convID, strings.ToLower(stage))
					} else {
						a.chat.DeliverTurnProgress(convID, "")
					}
					// Update chat directly
					if cmd := a.chat.Update(progressMsg); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			case "llm.tokens.used":
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if totalTokens, ok := payloadMap["total_tokens"].(float64); ok {
						progressMsg := models.ProgressUpdateMsg{TokensUsed: int(totalTokens)}
						// #220: ProgressUpdateMsg handling in chat.go returns a
						// nil cmd today, but schedule the result anyway so a
						// future cmd-returning branch (e.g. a progress re-render
						// tick) cannot be silently swallowed here.
						if cmd := a.chat.Update(progressMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			case "conversation.reset":
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if resets, ok := payloadMap["resets"].(float64); ok {
						progressMsg := models.ProgressUpdateMsg{ContextResets: int(resets)}
						// #220: same as above — schedule rather than swallow.
						if cmd := a.chat.Update(progressMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			case "task.progress":
				// Extract chat_visible flag and update chat if visible
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					chatVisible := true // Default to visible for backwards compatibility
					if cv, ok := payloadMap["chat_visible"].(bool); ok {
						chatVisible = cv
					}

					// Only update chat if chat_visible is true
					if chatVisible {
						currentStep, _ := payloadMap["current_step"].(string)
						if currentStep != "" {
							progressMsg := models.ProgressUpdateMsg{
								Stage:       "task progress",
								CurrentTool: currentStep,
							}
							if completed, ok := payloadMap["completed_jobs"].(float64); ok {
								total, _ := payloadMap["total_jobs"].(float64)
								if total > 0 {
									progressMsg.Percent = (completed / total) * 100
								}
							}
							if cmd := a.chat.Update(progressMsg); cmd != nil {
								cmds = append(cmds, cmd)
							}
						}
					}
				}
			case "task.error":
				// Handle step errors - display in chat immediately
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					errMsg, _ := payloadMap["error"].(string)
					stepDesc, _ := payloadMap["step_id"].(string)
					taskID, _ := payloadMap["task_id"].(string)

					if errMsg != "" {
						// Display error in chat as a task result message
						resultMsg := models.ChatTaskResultMsg{
							State:         "failed",
							TaskID:        taskID,
							ResultSummary: fmt.Sprintf("step %s failed: %s", stepDesc, errMsg),
						}
						if cmd := a.chat.Update(resultMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			case "step.review_completed", "task.review_completed":
				// Handle review events - show rejection/revision feedback in chat
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					reviewStatus, _ := payloadMap["status"].(string)
					feedback, _ := payloadMap["feedback"].(string)
					taskID, _ := payloadMap["task_id"].(string)
					stepID, _ := payloadMap["step_id"].(string)
					revisionCount := 0
					if rc, ok := payloadMap["revision_count"].(float64); ok {
						revisionCount = int(rc)
					}

					switch reviewStatus {
					case "rejected":
						// Show rejection with feedback and revision info
						summary := fmt.Sprintf("step %s: review rejected", stepID)
						if revisionCount > 0 {
							summary = fmt.Sprintf("step %s: review rejected (revision #%d)", stepID, revisionCount)
						}
						if feedback != "" {
							summary += fmt.Sprintf(" -- %s", feedback)
						}
						resultMsg := models.ChatTaskResultMsg{
							State:         "reviewing",
							TaskID:        taskID,
							ResultSummary: summary,
						}
						if cmd := a.chat.Update(resultMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					case "needs_info":
						// Show needs-info feedback
						summary := fmt.Sprintf("step %s: review needs more info", stepID)
						if feedback != "" {
							summary += fmt.Sprintf(" -- %s", feedback)
						}
						resultMsg := models.ChatTaskResultMsg{
							State:         "reviewing",
							TaskID:        taskID,
							ResultSummary: summary,
						}
						if cmd := a.chat.Update(resultMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					case "approved":
						// Show approval (lighter touch - just a progress update)
						progressMsg := models.ProgressUpdateMsg{
							Stage:       "review approved",
							CurrentTool: fmt.Sprintf("step %s approved", stepID),
							Percent:     100,
							ChatVisible: true,
						}
						if cmd := a.chat.Update(progressMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			case "tool.execution.progress":
				// Extract tool-level streaming progress
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					progressMsg := models.ProgressUpdateMsg{}
					if v, ok := payloadMap["tool_name"].(string); ok {
						progressMsg.ToolName = v
						progressMsg.CurrentTool = v
					}
					if v, ok := payloadMap["message"].(string); ok {
						progressMsg.ToolMessage = v
						progressMsg.Stage = v
					}
					if v, ok := payloadMap["percent"].(float64); ok {
						progressMsg.ToolPercent = int(v)
						progressMsg.Percent = v
					}
					if v, ok := payloadMap["agent_id"].(string); ok {
						progressMsg.AgentID = v
					}
					if cmd := a.chat.Update(progressMsg); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			case "turn.terminal":
				// Async turn terminal surface (async-turn-migration
				// leaf 04, replacing leaf 01's minimal timeout-only
				// handler). The event is routed BY TURN ID into the chat
				// model's await goroutine, which renders the reply/error
				// bubble; untracked turn ids are ignored.
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					turnID, _ := payloadMap["turn_id"].(string)
					a.chat.DeliverTurnTerminal(turnID, payloadMap)
				}
			case "task.completed", EventTaskFailed:
				// Inject task result message into chat
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					// DOUBLE-RENDER DEDUPE (async-turn-migration leaf 04):
					// a submitted turn produces BOTH a task.completed
					// relay chat message AND a turn.terminal event. While
					// a turn is pending for this conversation, the relay
					// is suppressed — the turn.terminal path renders the
					// single result bubble. The turn.terminal carries
					// task_id (see models/chat_turn.go keep-list), so
					// the suppression rule is conversation-scoped.
					// Sidebar task handling (task LIST view) is
					// unaffected.
					if convID, _ := payloadMap["conversation_id"].(string); convID != "" && a.chat.SuppressTaskCompletedFor(convID) {
						// Toast still fires below via resultMsg fields; keep
						// the suppression silent for the transcript only.
					} else {
						resultMsg := models.ChatTaskResultMsg{
							State: "completed",
						}
						if e.Topic == EventTaskFailed {
							resultMsg.State = "failed"
						}
						if v, ok := payloadMap["task_id"].(string); ok {
							resultMsg.TaskID = v
						}
						if v, ok := payloadMap["name"].(string); ok {
							resultMsg.TaskName = v
						}
						if v, ok := payloadMap["completed_jobs"].(float64); ok {
							resultMsg.CompletedSteps = int(v)
						}
						if v, ok := payloadMap["total_jobs"].(float64); ok {
							resultMsg.TotalSteps = int(v)
						}
						if v, ok := payloadMap["result"].(string); ok {
							resultMsg.ResultSummary = v
						}
						if cmd := a.chat.Update(resultMsg); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}

					// Push toast notification (outside the dedupe guard —
					// the sidebar/toast surface is NOT suppressed).
					taskName, _ := payloadMap["name"].(string)
					if a.notifications != nil && taskName != "" {
						level := components.NotifySuccess
						title := "task completed"
						msg := taskName
						if e.Topic == EventTaskFailed {
							level = components.NotifyError
							title = "task failed"
						}
						_, expiryCmd := a.notifications.Push(level, title, msg)
						if expiryCmd != nil {
							cmds = append(cmds, expiryCmd)
						}
					}
				}
				// Flash the Tasks tab indicator if not currently viewing tasks
				if a.currentView != ViewTasks {
					a.flashTab(ViewTasks)
				}

			// Agent lifecycle events
			case bus.EventAgentStarted:
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if convID, ok := payloadMap["conversation_id"].(string); ok {
						if cmd := a.chat.Update(models.AgentLifecycleMsg{Active: true, ConversationID: convID}); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			case bus.EventAgentEnded:
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if convID, ok := payloadMap["conversation_id"].(string); ok {
						if cmd := a.chat.Update(models.AgentLifecycleMsg{Active: false, ConversationID: convID}); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}

			// Steering queue events
			case bus.EventQueueSteerInjected:
				if cmd := a.chat.Update(models.SteeringInjectedMsg{}); cmd != nil {
					cmds = append(cmds, cmd)
				}

			// Follow-up queue events
			case bus.EventQueueFollowUpInjected:
				if cmd := a.chat.Update(models.FollowUpInjectedMsg{}); cmd != nil {
					cmds = append(cmds, cmd)
				}
			case bus.EventQueueFollowUpRestored:
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if count, ok := payloadMap["count"].(float64); ok {
						if cmd := a.chat.Update(models.FollowUpRestoredMsg{Count: int(count)}); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}

			// Queue status update events
			case bus.EventQueueStatus:
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					status := &types.QueueStatusResponse{}
					if sd, ok := payloadMap["steering_depth"].(float64); ok {
						status.SteeringDepth = int(sd)
					}
					if fd, ok := payloadMap["followup_depth"].(float64); ok {
						status.FollowUpDepth = int(fd)
					}
					if ia, ok := payloadMap["is_active"].(bool); ok {
						status.IsActive = ia
					}
					if gen, ok := payloadMap["generation"].(float64); ok {
						status.Generation = uint64(gen)
					}
					a.chat.UpdateQueueStatus(status)
				}

			// Multi-client participant messages
			case "chat.message.received":
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					sourceClient, _ := payloadMap["source_client"].(string)
					content, _ := payloadMap["content"].(string)
					if sourceClient != "" && sourceClient != "tui" && content != "" && a.chat != nil {
						a.chat.AddParticipantMessage(sourceClient, content)
					}
				}

			// Strategic task-gate approval (06-planning/01, F13a):
			// the planner parks the task at the approval gate and
			// publishes task.pending_approval; render an approval card
			// in the OWNING session's transcript (handlePendingApproval
			// Event applies the same session-scoping rules as the plan
			// family above - foreign/empty explicit session ids are
			// dropped, never flooded into the active chat).
			case "task.pending_approval":
				if payloadMap, ok := e.Payload.(map[string]any); ok && a.chat != nil {
					// Session-load barrier: the chat transcript rebuilds
					// from session.messages.get as a deferred cmd, and a
					// card appended before that load lands is wiped by it
					// (the rebuild is authoritative server truth). While
					// the load is in flight the payload is parked and
					// drained by the SessionMessagesLoadedMsg handler
					// (drainParkedGateCards) once the rebuild has landed;
					// the plans-view overlay below is NOT deferred (gate
					// state lives server-side and survives any rebuild).
					if !a.chat.IsSessionLoadSettled() {
						if taskID := stringField(payloadMap, "task_id"); taskID != "" {
							if a.pendingGateCards == nil {
								a.pendingGateCards = make(map[string]map[string]any)
							}
							a.pendingGateCards[taskID] = payloadMap
						}
					} else if cmd := a.handlePendingApprovalEvent(payloadMap); cmd != nil {
						cmds = append(cmds, cmd)
					}
					// The plans view merges awaiting-approval task
					// gates; refresh its snapshot so opening [5] shows
					// the gate row immediately. Task-gate state lives
					// server-side, so the overlay survives any
					// transcript rebuild.
					if a.currentView != ViewPlans {
						a.flashTab(ViewPlans)
					}
					a.plans.SetPendingTaskGates([]models.TaskGateApprovalMsg{models.TaskGateApprovalMsg{
						TaskID:    stringField(payloadMap, "task_id"),
						SessionID: stringField(payloadMap, "session_id"),
						Total:     intField(payloadMap, "total"),
					}})
				}

			// Task-gate resolution (bughunt wave2, finding 2): the daemon
			// publishes task.approved / task.rejected (strategic.go
			// ApprovePlan/RejectPlan) when a parked gate is decided — from
			// ANY client, including the /plan approve command path and the
			// GUI. Remove the plans-view overlay row, drop any parked
			// (session-load-barrier) payloads for the task, and resolve the
			// chat approval card the way chat.go's TaskGateApprovalMsg
			// contract expects. Payloads carry task_id (+reason on reject)
			// but no session_id — the card itself is session-scoped by
			// gateTaskID stamping, so no extra scoping is needed here.
			case "task.approved", "task.rejected":
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					taskID := stringField(payloadMap, "task_id")
					if taskID == "" {
						break
					}
					delete(a.pendingGateCards, taskID)
					a.plans.RemovePendingTaskGate(taskID)
					if a.chat != nil {
						resolved := models.TaskGateResolvedMsg{
							TaskID:   taskID,
							Approved: e.Topic == "task.approved",
							Reason:   stringField(payloadMap, "reason"),
						}
						if cmd := a.chat.Update(resolved); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}

			// Synthesized progress events (filtered by verbosity)
			case "agent.progress.synthesized":
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					tier := VerbosityNormal
					if v, ok := payloadMap["tier"].(float64); ok {
						tier = VerbosityLevel(int(v))
					}
					message, _ := payloadMap["message"].(string)
					if tier <= a.verbosity && message != "" && a.chat != nil {
						a.chat.AddSystemMessage(message)
					}
				}

			// Plan lifecycle events - inline chat notifications
			case "plan.submitting", "plan.completed", "plan.confirmed", "plan.rejected", "plan.failed":
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					// Session scoping: render the notification ONLY in the
					// chat that owns the plan. An explicitly empty
					// session_id marks a machine-originated (evolver sink)
					// plan that belongs to no chat — dropping it here stops
					// the "Skill evolution" box flood inside unrelated user
					// turns (observed live 2026-10-22). A MISSING key is a
					// legacy publisher: keep rendering (best-effort). Both
					// session accessors are checked: the app's active
					// session and the chat transcript binding can differ
					// briefly during a session switch, and the plan belongs
					// to whichever one is showing the transcript.
					if sid, hasSID := payloadMap["session_id"].(string); hasSID {
						if sid == "" || (sid != a.ActiveSessionID() && sid != a.ChatSessionID()) {
							break
						}
					}
					planMsg := models.PlanNotificationMsg{
						Timestamp: e.Timestamp,
					}
					if v, ok := payloadMap["plan_id"].(string); ok {
						planMsg.PlanID = v
					}
					if v, ok := payloadMap["session_id"].(string); ok {
						planMsg.SessionID = v
					}
					if v, ok := payloadMap["title"].(string); ok {
						planMsg.Title = v
					}
					if v, ok := payloadMap["phase_count"].(float64); ok {
						planMsg.PhaseCount = int(v)
					}
					if v, ok := payloadMap["step_count"].(float64); ok {
						planMsg.StepCount = int(v)
					}
					if v, ok := payloadMap["by"].(string); ok {
						planMsg.By = v
					}
					if v, ok := payloadMap["reason"].(string); ok {
						planMsg.Reason = v
					}
					// Derive state from topic
					switch e.Topic {
					case "plan.submitting":
						planMsg.State = "submitting"
					case "plan.completed":
						planMsg.State = "completed"
					case "plan.confirmed":
						planMsg.State = "confirmed"
					case "plan.rejected":
						planMsg.State = "rejected"
					case "plan.failed":
						planMsg.State = "failed"
					}
					if cmd := a.chat.Update(planMsg); cmd != nil {
						cmds = append(cmds, cmd)
					}
					// Debounced plans refresh (leaf 08 stale-refresh fix): a
					// plan lifecycle event used to leave the plans tab stale
					// until a manual `r`; firing a fetch per event made a
					// burst of events one RPC each. The model's fetchPending
					// gate coalesces a burst into one fetch.
					if cmd := a.plans.RefreshRequested(); cmd != nil {
						cmds = append(cmds, cmd)
					}
					// Flash the Plans tab indicator if not currently viewing plans
					if a.currentView != ViewPlans {
						a.flashTab(ViewPlans)
					}
				}
			// ACP human-permission relay frames (acp-human-permission-relay
			// leaf 04, Contract D). The daemon's notifier publishes the
			// typed topics (internal/bus/acp_topics.go); the WS/bus proxy
			// delivers them into this pump as agent_progress-class events
			// with the frozen ACPPermissionEvent payload keys.
			case bus.TopicACPPermissionRequested.Name:
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if cmd := a.handleACPPermissionRequested(payloadMap); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			case bus.TopicACPPermissionResolved.Name:
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if cmd := a.handleACPPermissionResolved(payloadMap); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}

			case "agent.quota_wait":
				if a.agents == nil {
					break // panel not constructed yet; never dereference nil
				}
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					if agentID, ok := payloadMap["agent_id"].(string); ok {
						var waitUntil *time.Time
						// H10 (bughunt 2026-09-04): park events serialize the
						// retry time as "resume_at" (ParkTurnEvent.ResumeAt);
						// quota-episode events use "unblock_at"
						// (QuotaEvent.UnblockAt). Read BOTH so the agents-tab
						// wait label renders for every parked-turn class.
						rawWhen := ""
						if s, ok := payloadMap["unblock_at"].(string); ok {
							rawWhen = s
						}
						if rawWhen == "" {
							if s, ok := payloadMap["resume_at"].(string); ok {
								rawWhen = s
							}
						}
						if rawWhen != "" {
							if t, err := time.Parse(time.RFC3339, rawWhen); err == nil {
								waitUntil = &t
							}
						}
						escalation, _ := payloadMap["escalation"].(string)
						blocked := escalation == "blocked"
						modelID, _ := payloadMap["model_id"].(string)
						fallbackModel, _ := payloadMap["fallback_model"].(string)
						to, _ := payloadMap["to"].(string)
						// Parked-turn class (leaf 04: "quota"|"throttle"; ""
						// on legacy events) — selects the wait label rendered
						// by the agents-tab badge (QuotaWaitLabel).
						waitClass, _ := payloadMap["class"].(string)
						// Park lifecycle reason (I-M8: "quota_wait"|
						// "throttle_wait"|"throttle_resumed"|
						// "throttle_give_up"; "" on legacy events) — a give-up
						// renders the give-up badge instead of a wait label.
						waitReason, _ := payloadMap["reason"].(string)
						if cmd := a.agents.Update(quotaStateMsg{
							agentID:       agentID,
							to:            to,
							waitUntil:     waitUntil,
							blocked:       blocked,
							model:         modelID,
							fallbackModel: fallbackModel,
							escalation:    escalation,
							waitClass:     waitClass,
							waitReason:    waitReason,
						}); cmd != nil {
							cmds = append(cmds, cmd)
						}
					}
				}
			// Supervisor escalation element (refusal-supervisor 03/02 UI
			// parity): agent.model_escalated rides the WS agent_progress
			// lane; the element reads ONLY existing payload keys - the
			// additive supervisor_category key (C-RS5) scopes it to
			// supervisor-sourced escalations. A payload without the key
			// (plain escalation) clears the element instead of adding
			// render output, so the existing status render is untouched.
			case "agent.model_escalated":
				if a.agents == nil {
					break // panel not constructed yet; never dereference nil
				}
				if payloadMap, ok := e.Payload.(map[string]any); ok {
					agentID, _ := payloadMap["agent_id"].(string)
					category, _ := payloadMap["supervisor_category"].(string)
					reason, _ := payloadMap["reason"].(string)
					if cmd := a.agents.Update(supervisorStateMsg{
						agentID:  agentID,
						category: strings.ToLower(strings.TrimSpace(category)),
						reason:   reason,
					}); cmd != nil {
						cmds = append(cmds, cmd)
					}
				}
			}
		}
		// C6 (01-safety/03): never-silent loss + reconnect surfacing.
		// A re-subscribe after a lost subscription and any new daemon-
		// side drop episode get one system notice each in the chat
		// transcript; the drop figure is cumulative, so only an
		// increase over the last-noticed value re-notices.
		if msg.Resubscribed {
			a.chat.AddSystemMessage("event feed reconnected after daemon restart")
		}
		if msg.Dropped > a.lastDroppedNotice {
			a.chat.AddSystemMessage(fmt.Sprintf("event feed dropped %d buffered event(s) under load (daemon counter total: %d)", msg.Dropped-a.lastDroppedNotice, msg.Dropped))
			a.lastDroppedNotice = msg.Dropped
		}
		// Keep the event stream's recent-events ring current. Guarded like
		// every other forward in this pump: an App built without NewApp
		// (headless harness, struct literal) may have no stream, and a nil
		// dereference here would swallow the whole event batch behind
		// bubbletea's catch-panics.
		if a.eventStream != nil {
			a.eventStream.Update(msg)
		}
		if len(cmds) > 0 {
			return a, tea.Batch(cmds...)
		}
		return a, nil

	case models.ProgressUpdateMsg:
		// Forward progress updates to chat model
		return a, a.chat.Update(msg)

	case ConnectErrorMsg:
		a.err = msg.Err
		return a, nil

	case models.CopyToClipboardMsg:
		// Handle clipboard copy request from chat view
		return a, doCopy(msg.Text)

	case models.ChatToastMsg:
		// Handle toast notification request from chat view
		if a.notifications != nil {
			level := components.NotifyInfo
			if msg.Title == "stt error" || msg.Title == "tts error" {
				level = components.NotifyError
			}
			_, expiryCmd := a.notifications.Push(level, msg.Title, msg.Message)
			return a, expiryCmd
		}
		return a, nil

	case CopySuccessMsg:
		// Copy silently - do not display a "Copied: ..." status message.
		return a, nil

	case CopyErrorMsg:
		a.statusMessage = fmt.Sprintf("copy failed: %v", msg.Err)
		a.statusMessageTime = time.Now()

	case RenameErrorMsg:
		a.statusMessage = fmt.Sprintf("rename failed: %v", msg.Err)
		a.statusMessageTime = time.Now()

	case models.VoiceHaruEventMsg:
		// Haru leg telemetry (plan 20261129-haru-voice-leg leaf 06 T3
		// wiring half; bughunt 2026-11-30 H14c residual): a
		// voice.local.events poll returned haru-kind ring rows for the
		// live call. Commit the row onto the voice session model
		// (attach flips the StatusLine leg to "local haru") — the
		// status-bar render reads the same row through HaruEventRow +
		// HaruEventLine. RED-PROOF: removing this case leaves
		// HaruEventRow nil forever, so the "HH:MM:SS haru: ..." status
		// row never renders even though the ring carries the events.
		if a.voice != nil {
			a.voice.ApplyHaruEvent(msg)
		}
		return a, nil

	case models.VoiceHaruPollTickMsg:
		// The haru poll chain's paced re-arm: arm a 500 ms tick (the
		// CLI poller's voiceEventPollInterval cadence) that lands the
		// due marker; the due case then runs the next poll round. The
		// pacing is owned here so the model never re-polls
		// synchronously; a stopped call arms nothing and the chain
		// ends.
		if a.voice != nil && a.voice.HandleHaruPollTick() != nil {
			return a, tea.Tick(models.VoiceHaruPollInterval, func(time.Time) tea.Msg {
				return models.VoiceHaruPollDueMsg{}
			})
		}
		return a, nil

	case models.VoiceHaruPollDueMsg:
		if a.voice != nil {
			return a, a.voice.HandleHaruPollTick()
		}
		return a, nil

	case CommandResultMsg:
		// Handle slash command result
		if msg.Result != nil {
			// Arm the voice session's haru telemetry poll chain
			// (plan 20261129-haru-voice-leg leaf 06 T3 wiring; set by
			// a successful /voice start). A no-op command when no
			// session is live.
			if msg.Result.ArmVoiceHaruPoll && a.voice != nil {
				if cmd := a.voice.StartHaruPoll(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			// /theme bare form: open the picker over a fresh registry
			// snapshot with the current variant highlighted (leaf 03, C3).
			if msg.Result.OpenThemePicker && a.themePicker != nil {
				a.themePicker.Show(registryThemeNames(), a.clientConfig.Rendering.UITheme)
				a.activeModal = ModalThemePicker
			}
			// /theme live swap landed (C7): repaint via the canonical
			// RepaintCmd — no restart needed.
			if msg.Result.Repaint {
				if cmd := RepaintCmd(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			// Display the output in the chat transcript (not status bar)
			if msg.Result.Output != "" {
				a.chat.AddSystemMessage(msg.Result.Output)
			}

			// Handle special actions
			if msg.Result.ClearConversation {
				a.chat.ClearConversation()
			}

			// Input-state flags: execute through the same helpers the key
			// handlers call so /steer, /verbose and /tts cannot drift from
			// ctrl+s / ctrl+v / ctrl+t.
			if msg.Result.ToggleSteer {
				if cmd := a.toggleSteer(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			if msg.Result.CycleVerbosity {
				if cmd := a.cycleVerbosity(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}
			if msg.Result.SetVerbosity != nil {
				a.setVerbosity(VerbosityLevel(*msg.Result.SetVerbosity))
			}
			if msg.Result.ToggleTTS {
				if cmd := a.toggleTTS(); cmd != nil {
					cmds = append(cmds, cmd)
				}
			}

			// Handle retry - re-send the last message
			if msg.Result.RetryLast {
				// The chat model already has the input set to the last user message
				// from RetryLast(), so we just need to trigger send
				return a, a.chat.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}

			// Handle vim toggle - mode was already toggled by the command handler.
			// (ToggleVimMode consumed in command handler; no-op here)

			// Handle project switch
			if msg.Result.SetProjectID != "" {
				if a.currentSession != nil {
					sessionID := a.currentSession.ID
					projectID := msg.Result.SetProjectID
					// Optimistically update the local session binding so the
					// follow-up fetchCurrentProject reads the new project (B1).
					a.currentSession.ProjectID = projectID
					return a, tea.Batch(
						func() tea.Msg {
							err := a.rpc.SetProject(sessionID, projectID)
							return SetProjectResultMsg{Err: err}
						},
						tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
							return StatusMessageClearMsg{}
						}),
						a.fetchCurrentProject,
					)
				}
			}

			// Handle /new - create a brand-new session (GUI parity).
			if msg.Result.NewSession {
				return a, a.createSession(a.clientConfig.Session.DefaultName)
			}

			// /fork (E-01): make the fork the active session and refresh the
			// sessions list, the same result the GUI gets from setting
			// activeSessionProvider to the fork.
			if msg.Result.SwitchSessionID != "" {
				cmds = append(cmds, a.switchToSessionByID(msg.Result.SwitchSessionID, 0))
				if a.sessions != nil {
					cmds = append(cmds, a.sessions.Init())
				}
			}

			// Handle project refresh (e.g. after rename).
			if msg.Result.RefreshProject {
				return a, tea.Batch(
					a.fetchCurrentProject,
					tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
						return StatusMessageClearMsg{}
					}),
				)
			}

			// Clear status message after delay
			clearTick := tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
			if len(cmds) > 0 {
				return a, tea.Batch(append(cmds, clearTick)...)
			}
			return a, clearTick
		}
		return a, nil

	case StopSessionResultMsg:
		a.activeModal = ModalNone
		if msg.Error != nil {
			a.statusMessage = fmt.Sprintf("stop failed: %v", msg.Error)
		} else {
			workers := len(msg.Response.WorkersStopped)
			a.statusMessage = fmt.Sprintf("stopped %d worker(s)", workers)
			// Reset loading state in chat
			if a.chat != nil {
				a.chat.ClearLoading()
			}
		}
		a.statusMessageTime = time.Now()
		return a, tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})

	case StatusMessageClearMsg:
		if time.Since(a.statusMessageTime) >= 2*time.Second {
			a.statusMessage = ""
		}
		return a, nil

	case models.ClearStatusMessageMsg:
		// Deliberate navigation (e.g. picking a collection filter) clears a
		// stale transient status banner immediately.
		a.statusMessage = ""
		return a, nil

	case ACPPermissionResolveResultMsg:
		// Relay answer RPC outcome (acp-human-permission-relay leaf 04).
		return a, a.handleACPPermissionResolveResult(msg)

	case StopWorkChildTasksMsg:
		return a, a.handleStopWorkChildTasks(msg)

	case BranchInfoMsg:
		if a.activeModal == ModalBranchPicker && a.branchPicker != nil {
			// Populate the branch picker modal
			if msg.Err != nil {
				a.branchPicker.SetBranches(nil)
				a.statusMessage = fmt.Sprintf("branch error: %v", msg.Err)
				a.statusMessageTime = time.Now()
			} else {
				a.branchPicker.SetBranches(msg.Branches)
			}
			return a, nil
		}
		// Fallback: show branch info as status message
		switch {
		case msg.Err != nil:
			a.statusMessage = fmt.Sprintf("branch error: %v", msg.Err)
		case len(msg.Branches) == 0:
			a.statusMessage = "no branches"
		default:
			names := make([]string, len(msg.Branches))
			for i, b := range msg.Branches {
				names[i] = b.ID
			}
			a.statusMessage = fmt.Sprintf("branches: %s", strings.Join(names, ", "))
		}
		a.statusMessageTime = time.Now()
		return a, tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})

	case BranchNavigateMsg:
		a.activeModal = ModalNone
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("navigate failed: %v", msg.Err)
			a.statusMessageTime = time.Now()
			return a, tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
		}
		// Navigate to the selected branch via RPC
		if a.currentSession != nil {
			sessionID := a.currentSession.ID
			targetLeafID := msg.Branch.LeafID
			branchID := msg.Branch.ID
			return a, func() tea.Msg {
				err := a.rpc.NavigateBranch(sessionID, targetLeafID)
				if err != nil {
					return BranchNavigateMsg{Err: err}
				}
				return BranchNavigateResultMsg{BranchID: branchID}
			}
		}
		return a, nil

	case BranchNavigateResultMsg:
		if a.branchPicker != nil {
			a.branchPicker.SetActiveBranchID(msg.BranchID)
		}
		a.statusMessage = fmt.Sprintf("switched to branch: %s", msg.BranchID)
		a.statusMessageTime = time.Now()
		return a, tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})

	case PendingChangesListMsg:
		// One fetch feeds both the chip count and the panel cards, so the
		// chip can never disagree with what the changes tab shows.
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("pending changes: %v", msg.Err)
			a.statusMessageTime = time.Now()
			return a, nil
		}
		a.applyPendingChanges(msg.Changes)
		return a, nil

	case PendingChangeActionResultMsg:
		// Refresh after accept/reject: the resolved card disappears and the
		// status chip count drops with the new list.
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("%s failed: %v", msg.Action, msg.Err)
		} else {
			a.statusMessage = fmt.Sprintf("change %s", pastTenseChangeAction(msg.Action))
		}
		a.statusMessageTime = time.Now()
		clearCmd := tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
		return a, tea.Batch(a.refreshPendingChanges(), clearCmd)

	case models.ReviewVerdictMsg:
		// Surface the verdict outcome; the modal itself refreshes its table
		// via the returned command.
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("memory review: %v", msg.Err)
			a.statusMessageTime = time.Now()
			return a, tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
		}
		a.statusMessage = fmt.Sprintf("claim %s %sd", msg.ClaimID, msg.Verdict)
		a.statusMessageTime = time.Now()
		if cmd := a.memoryReview.Update(msg); cmd != nil {
			// The modal's own refresh cmd carries the updated queue; the
			// status count refreshes when that lands.
			return a, tea.Batch(cmd, tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			}))
		}
		return a, tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})

	case models.ReviewQueueMsg:
		// A review-queue fetch landed (from the modal's Show or a verdict
		// refresh): update the status-bar pending count and feed the modal
		// its items (the modal is only keyed when the overlay is active, so
		// fetch results must be delivered here).
		if a.memoryReview != nil {
			a.memoryReview.Update(msg)
		}
		if msg.Err != nil {
			a.memoryReviewPending = 0
			return a, nil
		}
		a.memoryReviewPending = msg.Total
		return a, nil

	case pendingChangesTickMsg:
		return a, tea.Batch(a.refreshPendingChanges(), a.pendingChangesTick())

	case components.NotificationExpiredMsg:
		if a.notifications != nil {
			a.notifications.Update(msg)
		}
		return a, nil

	case models.SessionDescriptionUpdatedMsg:
		// Update the app-level session name and description so tab bar and picker reflect it
		if a.currentSession != nil && msg.SessionID == a.currentSession.ID {
			if msg.Name != "" {
				a.currentSession.Name = msg.Name
			}
			a.currentSession.Description = msg.Description
		}
		// Sync SessionManager so GetSessionName reflects the new description
		if a.sessionMgr != nil {
			if a.currentSession != nil && a.currentSession.ID == msg.SessionID {
				a.sessionMgr.SetSession(a.currentSession)
			}
		}
		// Still delegate to chat model

	case SlashAutocompleteMsg:
		// Insert the selected command and execute it
		if a.currentView == ViewChat && a.appFocus == FocusChat {
			rawInput := msg.Command + " "
			a.chat.SetInputValue(rawInput)
			a.slashAutocomplete.Hide()
			// Parse and execute the command
			cmd := ParseSlash(rawInput)
			if cmd != nil {
				// Record the slash command in session input history
				// so Up-arrow can recall it (B3-TUI).
				a.chat.RecordToHistory(rawInput)
				return a, a.commandHandler.Execute(cmd)
			}
		}
		return a, nil

	case TemplateNamesLoadedMsg:
		// Merge template names into the autocomplete command list
		if a.slashAutocomplete != nil && len(msg.Names) > 0 {
			a.slashAutocomplete.MergeCommands(msg.Names)
		}
		return a, nil

	case ProjectInfoUpdatedMsg:
		a.currentProjectID = msg.ProjectID
		a.currentProjectName = msg.ProjectName
		a.currentProjectMode = msg.ProjectMode
		a.currentProjectDirty = msg.Dirty
		a.currentProjectBranch = msg.Branch
		if msg.SessionBound {
			a.projectInfoSettled.Store(true)
		}
		return a, nil

	case overwatchMissionsMsg:
		// Overwatch board fetch (TUI-C2): stash the decoded rows for the
		// pure renderer. An error replaces the board with the error pane
		// (overwatchView checks it first) so an unreachable daemon can
		// never read as "no missions". The in-flight marker is released
		// once any result (rows or error) lands.
		a.overwatchProject = msg.Project
		a.overwatchMissions = msg.Missions
		a.overwatchErr = msg.Err
		a.overwatchLoading = false
		return a, nil

	case ProjectListMsg:
		// Update project picker with project list
		if msg.Err == nil {
			a.projectPicker.SetProjects(msg.Projects)
		}
		return a, nil

	case ProjectSelectMsg:
		// Bind selected project to current session
		if a.currentSession != nil && msg.ProjectID != "" {
			sessionID := a.currentSession.ID
			projectID := msg.ProjectID
			// Optimistically update the local session binding so the
			// follow-up fetchCurrentProject reads the new project (B1).
			a.currentSession.ProjectID = projectID
			a.statusMessage = fmt.Sprintf("project set: %s", msg.ProjectID)
			a.statusMessageTime = time.Now()
			clearCmd := tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
				return StatusMessageClearMsg{}
			})
			return a, tea.Batch(
				func() tea.Msg {
					err := a.rpc.SetProject(sessionID, projectID)
					return SetProjectResultMsg{Err: err}
				},
				clearCmd,
				a.fetchCurrentProject,
			)
		}
		return a, nil

	case SetProjectResultMsg:
		if msg.Err != nil {
			a.statusMessage = fmt.Sprintf("failed to set project: %v", msg.Err)
			a.statusMessageTime = time.Now()
		}
		return a, nil

	case models.SessionMessagesLoadedMsg:
		// 06-planning/01 session-load barrier: the authoritative
		// transcript rebuild has landed (or errored), so daemon-state
		// cards parked during the load window can render safely now.
		// #197: since a41e99225 (M12 half B) ChatModel.Update returns
		// the async dispatch_trace badge-hydration cmd for this msg;
		// discarding it here meant the fetch never ran, so a restored
		// transcript rendered no mode badges (F13c regression). The
		// cmd must be scheduled, not swallowed.
		hydrateCmd := a.chat.Update(msg)
		a.drainParkedGateCards(msg.SessionID)
		if a.chat.IsSessionLoadSettled() {
			a.sessionLoadSettled.Store(true)
		}
		return a, hydrateCmd
	}

	// Handle slash autocomplete filter updates when typing
	if a.slashAutocomplete != nil && a.currentView == ViewChat && a.appFocus == FocusChat && a.slashAutocomplete.IsVisible() {
		// Check for key press or check if we just showed the popup
		currentInput := a.chat.GetInputValue()
		if after, ok := strings.CutPrefix(currentInput, "/"); ok {
			// Normal case: input has "/" prefix
			filter := after
			filter = strings.TrimSpace(filter)
			a.slashAutocomplete.SetFilter(filter)
			if len(a.slashAutocomplete.GetFilteredCommands()) == 0 {
				a.slashAutocomplete.Hide()
			}
		} else if currentInput == "" && a.slashAutocomplete.IsVisible() {
			// Special case: "/" was just typed but not yet in textarea
			// Show all commands
			a.slashAutocomplete.SetFilter("")
		}
	}

	// Delegate to current view
	var cmd tea.Cmd
	switch a.currentView {
	case ViewChat:
		cmd = a.chat.Update(msg)
	case ViewTasks:
		cmd = a.tasks.Update(msg)
	case ViewQueue:
		cmd = a.queue.Update(msg)
	case ViewMemory:
		cmd = a.memory.Update(msg)
	case ViewPlans:
		cmd = a.plans.Update(msg)
	case ViewSearch:
		if a.search != nil {
			cmd = a.search.Update(msg)
		}
	case ViewAgents:
		if a.agents != nil {
			cmd = a.agents.Update(msg)
		}
	case ViewActivity:
		if a.activity != nil {
			cmd = a.activity.Update(msg)
		}
	case ViewKanban:
		if a.kanban != nil {
			cmd = a.kanban.Update(msg)
		}
	}
	if cmd != nil {
		cmds = append(cmds, cmd)
	}

	return a, tea.Batch(cmds...)
}

// drainParkedGateCards renders any task.pending_approval payloads that
// were parked while the chat session load was in flight (06-planning/01
// session-load barrier). It UNCONDITIONALLY renders parked cards whose
// session matches - callers that invoke it after the program loop died
// (headless finish) rely on that, because the in-flight load's
// SessionMessagesLoadedMsg can never arrive to clear the marker.
// Called by the SessionMessagesLoadedMsg handler once the authoritative
// transcript rebuild has landed, so the parked cards are appended AFTER
// it and survive.
func (a *App) drainParkedGateCards(sessionID string) {
	if len(a.pendingGateCards) == 0 {
		return
	}
	keys := make([]string, 0, len(a.pendingGateCards))
	for k := range a.pendingGateCards {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parked := a.pendingGateCards[k]
		// Session scoping still applies at drain time: only cards for
		// the freshly loaded session render into its transcript.
		if sid := stringField(parked, "session_id"); sid != "" && sid != sessionID {
			continue
		}
		a.handlePendingApprovalEvent(parked)
		delete(a.pendingGateCards, k)
	}
}

// handleModalKey processes key input when a modal is active.
func (a *App) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()

	switch a.activeModal {
	case ModalCommandPalette:
		action := a.commandPalette.HandleKey(keyStr)
		if !a.commandPalette.IsVisible() {
			a.activeModal = ModalNone
		}

		// Handle command palette actions
		keys := a.clientConfig.Keybindings.CommandPalette
		// Modal.HandleKey returns "" for Esc, q and unmatched keys. A
		// configured empty palette key would otherwise match case "" here
		// and navigate on Esc (C-03).
		if action == "" {
			return a, nil
		}
		switch action {
		case keys.ViewChat:
			if keys.ViewChat != "" {
				// ctrl+x s: sessions home with the sessions lane active
				// (idempotent: restores the lane when the column was left
				// on collections — C-01).
				cmd := a.setView(ViewChat)
				if col := a.columnModel(); col.Lane() != "sessions" {
					cmd = tea.Batch(cmd, col.ShowSessions())
				}
				return a, cmd
			}
		case keys.ViewCollections:
			// ctrl+x c: open the sessions home with the left column in
			// its collections lane and hand it the keys so j/k/enter act
			// on the collection list (C-02). Below 90 cols the column is
			// not rendered: report it instead of silently flipping hidden
			// state.
			if keys.ViewCollections != "" {
				cmd := a.setView(ViewChat)
				if col := a.columnModel(); col.Lane() != "collections" {
					cmd = tea.Batch(cmd, col.ShowCollections())
				}
				if a.cols.Column > 0 {
					a.enterColumnFocus()
				} else {
					a.statusMessage = "collections lane needs 90 columns"
					a.statusMessageTime = time.Now()
					cmd = tea.Batch(cmd, tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
						return StatusMessageClearMsg{}
					}))
				}
				return a, cmd
			}
		case keys.ViewTasks:
			cmd := a.setView(ViewTasks)
			return a, cmd
		case keys.ViewQueue:
			cmd := a.setView(ViewQueue)
			return a, cmd
		case keys.ViewMemory:
			cmd := a.setView(ViewMemory)
			return a, cmd
		case keys.ViewPlans:
			cmd := a.setView(ViewPlans)
			return a, cmd
		case keys.ViewAgents:
			cmd := a.setView(ViewAgents)
			return a, cmd
		case keys.ViewOverwatch:
			if keys.ViewOverwatch != "" {
				cmd := a.setView(ViewOverwatch)
				return a, cmd
			}
		case keys.ViewSearch:
			if keys.ViewSearch != "" {
				cmd := a.setView(ViewSearch)
				return a, cmd
			}
		case keys.ViewActivity:
			if keys.ViewActivity != "" {
				cmd := a.setView(ViewActivity)
				return a, cmd
			}
		case keys.ViewKanban:
			if keys.ViewKanban != "" {
				cmd := a.setView(ViewKanban)
				return a, cmd
			}
		case keys.NewSession:
			// Create a new session directly with default name
			cmd := a.createSession(a.clientConfig.Session.DefaultName)
			return a, cmd
		case keys.RenameSession:
			// Rename current session
			if a.currentSession != nil {
				currentName := a.currentSession.Description
				if currentName == "" {
					currentName = a.currentSession.Name
				}
				a.activeModal = ModalSessionRename
				a.sessionRename.Show(a.currentSession.ID, currentName)
			}
			return a, nil
		case keys.Projects:
			a.activeModal = ModalProjectPicker
			a.projectPicker.Show()
			return a, a.projectPicker.RefreshProjects()
		case keys.MemoryReview:
			if keys.MemoryReview != "" && a.memoryReview != nil {
				a.activeModal = ModalMemoryReview
				return a, a.memoryReview.Show()
			}
			return a, nil
		case keys.ViewUsers:
			if keys.ViewUsers != "" {
				// users awareness modal (v1 read-only; actions shell out to
				// the meept users cli on the daemon host).
				a.activeModal = ModalUsers
				a.usersModal.Show()
				return a, nil
			}
		case keys.ViewIntake:
			if keys.ViewIntake != "" {
				// intake status (GUI command-palette parity, issue #109):
				// runs the same /intake slash path the chat input
				// intercepts (CommandHandler.executeIntake ->
				// intake.status RPC).
				if cmd := ParseSlash("/intake"); cmd != nil && a.commandHandler != nil {
					return a, a.commandHandler.Execute(cmd)
				}
				return a, nil
			}
		case keys.ViewFind:
			if keys.ViewFind != "" {
				// find... row (C-04): the same fuzzy finder ctrl+p opens.
				if a.fuzzyFinder == nil {
					a.statusMessage = "fuzzy finder not initialized"
					a.statusMessageTime = time.Now()
					return a, nil
				}
				a.activeModal = ModalFuzzyFinder
				a.fuzzyFinder.Show()
				return a, tea.Batch(a.fuzzyFinder.FetchSessions(), a.fuzzyFinder.FetchTasks())
			}
		}
		return a, nil

	case ModalSessionPicker:
		cmd := a.sessionPicker.HandleKey(keyStr)
		if !a.sessionPicker.IsVisible() {
			a.activeModal = ModalNone
		}
		return a, cmd

	case ModalSessionRename:
		cmd := a.sessionRename.HandleKey(keyStr)
		if !a.sessionRename.IsVisible() {
			a.activeModal = ModalNone
		}
		return a, cmd

	case ModalUsers:
		// Awareness-only modal: all rows are disabled so no row key acts;
		// navigation and esc still work through the shared handler. The
		// returned action string is intentionally unused — disabled rows
		// produce no actions and the shared handler owns visibility.
		action := a.usersModal.HandleKey(keyStr)
		if action != "" {
			return a, nil
		}
		if !a.usersModal.IsVisible() {
			a.activeModal = ModalNone
		}
		return a, nil

	case ModalMemoryReview:
		if a.memoryReview == nil {
			a.activeModal = ModalNone
			return a, nil
		}
		// Forward the original KeyMsg (the model matches on msg.String(),
		// which handles both runes and named keys like enter/esc).
		cmd := a.memoryReview.Update(msg)
		if !a.memoryReview.IsVisible() {
			a.activeModal = ModalNone
		}
		return a, cmd

	case ModalConfirm:
		if a.confirmModal != nil {
			cmd := a.confirmModal.HandleKey(keyStr)
			if !a.confirmModal.IsVisible() {
				a.activeModal = ModalNone
			}
			return a, cmd
		}

	case ModalFuzzyFinder:
		action := a.fuzzyFinder.HandleKey(keyStr)
		if !a.fuzzyFinder.Visible() {
			a.activeModal = ModalNone
		}
		// Handle selection from fuzzy finder
		if action == "select" {
			if sess := a.fuzzyFinder.GetSelectedSession(); sess != nil {
				// Switch to selected session
				a.currentSession = sess
				a.sessionMgr.SetSession(sess)
				a.tasks.SetCurrentSession(sess.ID)
				a.plans.SetSession(sess.ID)
				// Pending changes are session-keyed: re-key/clear on the
				// fuzzy-finder switch path too (bypasses SessionLoadedMsg).
				pendingCmd := a.refreshPendingChanges()
				sessionCmd := a.chat.SetSession(sess)
				a.statusMessage = fmt.Sprintf("switched to: %s", sess.Name)
				a.statusMessageTime = time.Now()
				clearCmd := tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
					return StatusMessageClearMsg{}
				})
				cmds := []tea.Cmd{}
				if sessionCmd != nil {
					cmds = append(cmds, sessionCmd)
				}
				if pendingCmd != nil {
					cmds = append(cmds, pendingCmd)
				}
				cmds = append(cmds, clearCmd)
				return a, tea.Batch(cmds...)
			}
			if task := a.fuzzyFinder.GetSelectedTask(); task != nil {
				// Switch to tasks view and select the task. The tasks model
				// keeps the view mode it was left in, so force the tasks mode:
				// otherwise this lands on the jobs table and the picked task is
				// not in the list at all.
				a.setView(ViewTasks)
				a.tasks.SetViewMode(models.ViewModeTasks)
				a.tasks.SetFilter(models.FilterAll)
				cmd := a.initCurrentView()
				return a, cmd
			}
		}
		return a, nil

	case ModalBranchPicker:
		if a.branchPicker != nil {
			cmd := a.branchPicker.HandleKey(keyStr)
			if !a.branchPicker.IsVisible() {
				a.activeModal = ModalNone
			}
			return a, cmd
		}
		a.activeModal = ModalNone // branches disabled
		return a, nil

	case ModalProjectPicker:
		cmd := a.projectPicker.HandleKey(keyStr)
		if !a.projectPicker.IsVisible() {
			a.activeModal = ModalNone
		}
		return a, cmd

	case ModalACPPermission:
		if a.acpPermissionModal == nil {
			a.activeModal = ModalNone
			return a, nil
		}
		return a, a.handleACPPermissionModalKey(keyStr)

	case ModalProjectPrompt:
		if a.projectPrompt != nil {
			// The modal matches on msg.String() (runes and named keys);
			// forward the original KeyMsg like ModalMemoryReview does.
			_, cmd := a.projectPrompt.Update(msg)
			if !a.projectPrompt.IsVisible() {
				a.activeModal = ModalNone
			}
			return a, cmd
		}
		a.activeModal = ModalNone
		return a, nil

	case ModalThemePicker:
		if a.themePicker != nil {
			_, cmd := a.themePicker.Update(msg)
			if !a.themePicker.IsVisible() {
				a.activeModal = ModalNone
			}
			return a, cmd
		}
		a.activeModal = ModalNone
		return a, nil
	}

	return a, nil
}

// createSession creates a new session via SessionManager. Guarded by the
// createInFlight latch: while a create is outstanding, a second trigger
// (double keypress, palette re-fire) returns nil instead of firing a second
// CreateSession RPC — the TUI-side analog of the GUI's sessions_list.dart
// `_creating` latch.
func (a *App) createSession(name string) tea.Cmd {
	if a.createInFlight {
		a.statusMessage = "creating..."
		a.statusMessageTime = time.Now()
		return nil
	}
	a.createInFlight = true
	// C-G1 session_new rotation: remember the session being rotated away so
	// the new-session create records end_reason=session_new on it.
	var previousSessionID string
	if cur := a.sessionMgr.GetCurrentSession(); cur != nil {
		previousSessionID = cur.ID
	}
	rpc := a.rpc
	return func() tea.Msg {
		err := a.sessionMgr.CreateSession(context.TODO(), name, a.projectDir)
		if err != nil {
			return SessionLoadedMsg{Session: nil, Err: err}
		}
		updatedSession := a.sessionMgr.GetCurrentSession()
		if previousSessionID != "" && (updatedSession == nil || updatedSession.ID != previousSessionID) {
			if err := rpc.SetEndReason(previousSessionID, "session_new"); err != nil {
				slog.Debug("failed to set end_reason on rotated session",
					"session_id", previousSessionID, "error", err)
			}
		}
		// FromCreate marks this switch as the create's own result so
		// App.Update releases the latch for it (and only for it).
		return SessionSwitchMsg{Session: updatedSession, FromCreate: true}
	}
}

// switchToSessionByID loads a session by ID into the chat view. Used by the
// global search view to navigate to a message result. For MVP, scrolling to
// a specific message ID is logged for future enhancement.
func (a *App) switchToSessionByID(sessionID string, messageID int64) tea.Cmd {
	return func() tea.Msg {
		if !a.rpc.IsConnected() {
			return SessionSwitchMsg{Err: fmt.Errorf("not connected")}
		}
		// Fetch the session by scanning the session list. The RPC layer
		// does not have a GetSessionByID method, so we use ListSessions
		// and find by ID. This is acceptable for MVP since search
		// navigation is user-initiated and infrequent.
		resp, err := a.rpc.ListSessions()
		if err != nil {
			return SessionSwitchMsg{Err: err}
		}
		for _, sess := range resp.Sessions {
			if sess.ID == sessionID {
				return SessionSwitchMsg{Session: &sess, SwitchToChat: true}
			}
		}
		return SessionSwitchMsg{Err: fmt.Errorf("session not found: %s", sessionID)}
	}
}

// deleteSession deletes a session via the RPC client.
// The returned tea.Cmd emits a SessionDeletedMsg carrying any RPC error so the
// caller (DeleteSessionRequestedMsg handler) can surface success/failure to the
// user — mirroring the archive flow. The session-list refresh is dispatched by
// the SessionDeletedMsg handler once the RPC completes.
func (a *App) deleteSession(sessionID, sessionName string) tea.Cmd {
	rpc := a.rpc
	return func() tea.Msg {
		err := rpc.DeleteSession(sessionID)
		return SessionDeletedMsg{Err: err, SessionID: sessionID, SessionName: sessionName}
	}
}

// renameSession renames a session via RPC (updates description).
// We call RPC directly because SessionManager.UpdateSessionDescription
// always operates on the current session, but the rename modal can target
// any session from the picker.
func (a *App) renameSession(sessionID, newName string) tea.Cmd {
	return func() tea.Msg {
		err := a.rpc.UpdateSessionDescription(sessionID, newName)
		if err != nil {
			return RenameErrorMsg{Err: err}
		}
		// Refresh session list so names stay in sync
		if _, err := a.sessionMgr.ListSessions(context.TODO()); err != nil {
			slog.Debug("failed to refresh session list", "error", err)
		}
		return models.SessionDescriptionUpdatedMsg{
			SessionID:   sessionID,
			Description: newName,
		}
	}
}

// initCurrentView returns a command to initialize the current view.
func (a *App) initCurrentView() tea.Cmd {
	// Live-tail teardown (activity-views leaf 03): the activity model owns
	// the tail poller, so switching away from the activity view must stop it
	// or it keeps polling the daemon while hidden. Every palette/tab view
	// switch routes through here, so this is the single choke point.
	if a.activity != nil && a.currentView != ViewActivity && a.activity.TailOn() {
		a.activity.Update(models.HideActivityView())
	}

	switch a.currentView {
	case ViewChat:
		return a.chat.Init()
	case ViewTasks:
		return a.tasks.Init()
	case ViewQueue:
		return a.queue.Init()
	case ViewMemory:
		return a.memory.Init()
	case ViewPlans:
		return a.plans.Init()
	case ViewSearch:
		if a.search != nil {
			return a.search.Init()
		}
	case ViewAgents:
		if a.agents != nil {
			return a.agents.Init()
		}
	case ViewActivity:
		if a.activity != nil {
			return a.activity.Init()
		}
	case ViewKanban:
		if a.kanban != nil {
			return a.kanban.Init()
		}
	case ViewOverwatch:
		// The board is a pure render over the last fetch; every entry to
		// the section re-fetches so a switch never shows a stale count.
		return a.fetchOverwatchCmd()
	}
	return nil
}

// columnModel returns the shell's session column, building it on first use so
// App values created outside NewApp (createTestApp, struct-literal Apps)
// render the same column as production.
func (a *App) columnModel() *SessionColumnModel {
	if a.sessionColumn == nil {
		a.sessionColumn = NewSessionColumnModel(a.styles, a.clientConfig)
	}
	return a.sessionColumn
}

// columnCollectionsMsg assembles the column's collections-lane state from the
// sessions model's cached collections (member split + derived hot/aging
// state). No RPC: render-time reads only cached state.
func (a *App) columnCollectionsMsg() SessionColumnCollectionsMsg {
	if a.sessions == nil {
		return SessionColumnCollectionsMsg{}
	}
	cols := a.sessions.Collections()
	rows := make([]SessionColumnCollection, 0, len(cols))
	for _, c := range cols {
		rows = append(rows, SessionColumnCollection{
			ID:        c.ID,
			Name:      c.Name,
			Members:   models.CollectionMemberLabel(c),
			State:     a.sessions.CollectionState(c),
			MemberIDs: append([]string(nil), c.MemberIDs...),
		})
	}
	return SessionColumnCollectionsMsg{
		Collections: rows,
		ActiveID:    a.sessions.ActiveCollectionID(),
		Loading:     a.sessions.CollectionsLoading(),
		Loaded:      a.sessions.CollectionsLoaded(),
		Err:         a.sessions.CollectionsErr(),
	}
}

// syncColumnCollections pushes the sessions model's collections state into
// the shell column's collections lane.
func (a *App) syncColumnCollections() {
	a.columnModel().Update(a.columnCollectionsMsg())
}

// viewportSectionNavAllowed reports whether the viewport Left/Right section
// cycle may take the keys: a view with a focused sub-input/text field or an
// open detail/help overlay keeps them for its own navigation (A-01).
func (a *App) viewportSectionNavAllowed() bool {
	switch a.currentView {
	case ViewChat:
		return a.chat == nil || !a.chat.FindBarVisible()
	case ViewSearch:
		return false
	case ViewMemory:
		return a.memory == nil || !a.memory.InputFocused()
	case ViewPlans:
		return a.plans == nil || (!a.plans.InputFocused() && !a.plans.OverlayActive())
	case ViewTasks:
		return a.tasks == nil || !a.tasks.OverlayActive()
	case ViewQueue:
		return a.queue == nil || !a.queue.OverlayActive()
	case ViewAgents:
		return a.agents == nil || !a.agents.OverlayActive()
	case ViewKanban:
		return a.kanban == nil || (!a.kanban.InputFocused() && !a.kanban.OverlayActive())
	}
	return true
}

// cycleSection switches to the previous/next rail section in
// railSections(a.clientConfig) order with wrap (sessions -> plans -> tasks ->
// agents -> overwatch -> queue -> sessions), through setView so every
// view-switch side effect runs. A view that is not a rail section enters at
// the first (delta > 0) or last (delta < 0) rail row.
func (a *App) cycleSection(delta int) tea.Cmd {
	sections := railSections(a.clientConfig)
	wired := make([]ViewType, 0, len(sections))
	for _, s := range sections {
		if s.Key != "" && s.View != viewNone {
			wired = append(wired, s.View)
		}
	}
	if len(wired) == 0 {
		return nil
	}
	idx := -1
	for i, v := range wired {
		if v == a.currentView {
			idx = i
			break
		}
	}
	var next int
	if idx < 0 {
		if delta > 0 {
			next = 0
		} else {
			next = len(wired) - 1
		}
	} else {
		n := len(wired)
		next = ((idx+delta)%n + n) % n
	}
	return a.setView(wired[next])
}

// toggleSteer flips steer mode when an agent is active, otherwise it
// surfaces the active-agent hint. Shared by ctrl+s and /steer so the key and
// the command cannot drift.
func (a *App) toggleSteer() tea.Cmd {
	if a.chat != nil && a.chat.IsAgentActive() {
		newState := a.chat.ToggleSteerMode()
		status := "off"
		if newState {
			status = "on"
		}
		a.chat.AddSystemMessage(fmt.Sprintf("steer mode: %s", status))
		return nil
	}
	a.statusMessage = "steer mode requires an active agent"
	a.statusMessageTime = time.Now()
	return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
		return StatusMessageClearMsg{}
	})
}

// cycleVerbosity advances verbosity 0 -> 1 -> 2 -> 0. Shared by ctrl+v and
// bare /verbose.
func (a *App) cycleVerbosity() tea.Cmd {
	a.setVerbosity((a.verbosity + 1) % 3)
	return nil
}

// setVerbosity applies a verbosity level: updates in-memory state, the chat
// model's state gutter, the status message, and persists chat.verbosity to
// client.json5 (best-effort, non-blocking). Shared by ctrl+v, bare
// /verbose, and /verbose <level>.
func (a *App) setVerbosity(level VerbosityLevel) {
	if level < VerbosityQuiet || level > VerbosityVerbose {
		level = VerbosityNormal
	}
	a.verbosity = level
	a.statusMessage = fmt.Sprintf("verbosity: %s", level)
	a.statusMessageTime = time.Now()
	if a.chat != nil {
		a.chat.SetVerbosity(int(level))
	}
	// Update in-memory config so subsequent saves are consistent (the
	// goroutine below reads from disk, not from a.clientConfig, so this
	// synchronous update is race-safe).
	if a.clientConfig != nil {
		a.clientConfig.Chat.Verbosity = level.String()
	}
	// Persist the new verbosity to client.json5 (best-effort, non-blocking).
	// UI state is already updated; if persistence fails we log but don't revert.
	levelName := level.String()
	path := a.clientConfigPath
	if path != "" {
		go func(level, path string) {
			if err := persistVerbosity(path, level); err != nil {
				slog.Warn("verbosity persist: write failed", "err", err, "path", path)
			}
		}(levelName, path)
	}
}

// toggleTTS flips TTS on/off when a TTS manager is attached, otherwise it
// surfaces "tts unavailable". Shared by ctrl+t and /tts.
func (a *App) toggleTTS() tea.Cmd {
	if a.ttsManager == nil || a.chat == nil {
		a.statusMessage = "tts unavailable"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}
	enabled := a.chat.ToggleTTS()
	status := "off"
	if enabled {
		status = "on"
	}
	a.statusMessage = fmt.Sprintf("tts: %s", status)
	a.statusMessageTime = time.Now()
	return nil
}

// View renders the entire application.
func (a *App) View() tea.View {
	if a.width == 0 || a.height == 0 {
		return tea.NewView("loading...")
	}

	// Render modal overlay if active
	if a.activeModal != ModalNone {
		v := tea.NewView(a.renderModalOverlay())
		v.AltScreen = true
		v.WindowTitle = a.getWindowTitle()
		v.MouseMode = tea.MouseModeAllMotion
		return v
	}

	var b strings.Builder

	// Render header bar (orange with session info) if enabled
	if a.clientConfig.Rendering.ShowHeader {
		b.WriteString(a.renderHeader())
		b.WriteString("\n")
	}

	// Render main content area (view + optional sidebar)
	var mainView string
	if a.err != nil {
		mainView = a.renderError()
	} else {
		switch a.currentView {
		case ViewChat:
			mainView = a.chat.View()
		case ViewTasks:
			mainView = a.tasks.View()
		case ViewQueue:
			mainView = a.queue.View()
		case ViewMemory:
			mainView = a.memory.View()
		case ViewPlans:
			mainView = a.plans.View()
		case ViewSearch:
			if a.search != nil {
				mainView = a.search.View()
			} else {
				mainView = "search unavailable"
			}
		case ViewAgents:
			if a.agents != nil {
				mainView = a.agents.View()
			} else {
				mainView = "agents unavailable"
			}
		case ViewActivity:
			if a.activity != nil {
				mainView = a.activity.View()
			} else {
				mainView = "activity unavailable"
			}
		case ViewKanban:
			if a.kanban != nil {
				mainView = a.kanban.View()
			} else {
				mainView = "kanban unavailable"
			}
		case ViewOverwatch:
			mainView = a.overwatchView(a.mainWidth(), max(a.sectionHeight()-mainHeaderHeight, 0))
		}
	}

	// Compose the shell (TUI-C1): rail | session column | main | panel. The
	// session column sits LEFT of the main pane and the context panel on the
	// right, matching the GUI's arrangement (the column used to be joined on
	// the right edge).
	sectionH := a.sectionHeight()
	mainH := max(sectionH-mainHeaderHeight, 0)
	mainHeader := a.renderMainHeader(a.mainWidth())
	rail, column, panel := "", "", ""
	if a.cols.Rail > 0 {
		rail = a.railView(a.cols.Rail, sectionH)
	}
	if a.columnWidth > 0 {
		column = fitRegion(a.columnModel().View(a.columnWidth, sectionH), a.columnWidth, sectionH)
	}
	if w := a.panelViewWidth(); w > 0 {
		panel = a.panelView(w, sectionH)
	}

	if rail == "" && column == "" && panel == "" {
		// Compact: the main pane IS the screen. Nothing sits beside it, so a
		// view that lays out wider than the terminal keeps its own layout
		// (unchanged from before the shell) rather than being cut here.
		b.WriteString(mainHeader)
		b.WriteString("\n")
		b.WriteString(mainView)
	} else {
		// Multi-region: every pane is clipped to its cells, because
		// JoinHorizontal places blocks side by side and does NOT clip — one
		// over-wide view would push the panel off the line.
		mainPane := mainHeader + "\n" + fitRegion(mainView, a.mainWidth(), mainH)
		parts := make([]string, 0, 4)
		for _, part := range []string{rail, column, mainPane, panel} {
			if part != "" {
				parts = append(parts, part)
			}
		}
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, parts...))
	}

	// Render status bar
	b.WriteString("\n")
	b.WriteString(a.renderStatusBar())

	// Render toast notifications overlay (positioned above status bar)
	if a.notifications != nil && a.notifications.HasActive() {
		notifView := a.notifications.View(a.width - a.cols.Rail - a.columnWidth - a.panelViewWidth())
		if notifView != "" {
			b.WriteString("\n")
			b.WriteString(notifView)
		}
	}

	v := tea.NewView(b.String())
	v.AltScreen = true
	v.WindowTitle = a.getWindowTitle()
	v.MouseMode = tea.MouseModeAllMotion
	return v
}

// renderModalOverlay renders the active modal centered on a dimmed background.
func (a *App) renderModalOverlay() string {
	switch a.activeModal {
	case ModalCommandPalette:
		return a.commandPalette.View(a.width, a.height)
	case ModalSessionPicker:
		return a.sessionPicker.View(a.width, a.height)
	case ModalSessionRename:
		return a.sessionRename.View(a.width, a.height)
	case ModalConfirm:
		if a.confirmModal != nil {
			return a.confirmModal.View(a.width, a.height)
		}
	case ModalFuzzyFinder:
		return a.fuzzyFinder.View(a.width, a.height)
	case ModalBranchPicker:
		if a.branchPicker == nil {
			return "" // branches disabled
		}
		return a.branchPicker.View(a.width, a.height)
	case ModalProjectPicker:
		return a.projectPicker.View(a.width, a.height)
	case ModalUsers:
		if a.usersModal == nil {
			return ""
		}
		return a.usersModal.View(a.width, a.height)
	case ModalMemoryReview:
		if a.memoryReview == nil {
			return ""
		}
		return a.memoryReview.View()
	case ModalACPPermission:
		if a.acpPermissionModal == nil {
			return ""
		}
		return a.acpPermissionModal.View(a.width, a.height)

	case ModalProjectPrompt:
		if a.projectPrompt == nil {
			return ""
		}
		return a.projectPrompt.View().Content

	case ModalThemePicker:
		if a.themePicker == nil {
			return ""
		}
		return a.themePicker.View().Content
	}
	return ""
}

// mainHeaderHeight is the height of the main pane's header block: one title
// row on the surface fill plus its full-width bottom rule (C4).
const mainHeaderHeight = 2

// sectionLabelForView returns the lowercase shell label for a view, matching
// the rail row label where the rail has one.
func sectionLabelForView(v ViewType) string {
	switch v {
	case ViewChat:
		return "sessions"
	case ViewPlans:
		return "plans"
	case ViewTasks:
		return "tasks"
	case ViewAgents:
		return "agents"
	case ViewOverwatch:
		return "overwatch"
	case ViewQueue:
		return "queue"
	case ViewMemory:
		return "memory"
	case ViewSearch:
		return "search"
	case ViewActivity:
		return "activity"
	case ViewKanban:
		return "kanban"
	default:
		return "chat"
	}
}

// headerSessionText returns the session name and description the header
// line carries (both fields, keeping the old bar's content). The literal
// "default" name is hidden, exactly as before.
func (a *App) headerSessionText() (name, desc string) {
	if a.currentSession != nil && a.currentSession.Name != "" && a.currentSession.Name != "default" && !looksLikeUUID(a.currentSession.Name) {
		name = a.currentSession.Name
	}
	if a.currentSession != nil && a.currentSession.Description != "" && !looksLikeUUID(a.currentSession.Description) {
		desc = a.currentSession.Description
	}
	return name, desc
}

// renderHeader draws the top header line on the surface fill (C4/R7): the
// brand in primary, the section crumb and session name, and the right-hand
// chips (connection green, changes warn, acp amber). It never paints the
// primary background banner the old HeaderBar did.
func (a *App) renderHeader() string {
	if !a.clientConfig.Rendering.ShowHeader {
		return ""
	}

	width := a.width
	if width < 20 {
		width = 80 // fallback
	}

	base := a.styles.HeaderLine
	sep := base.Foreground(ColorMuted).Render(" / ")
	brand := base.Bold(true).Foreground(ColorPrimary).Render("meept")
	section := base.Bold(true).Render(sectionLabelForView(a.currentView))

	name, desc := a.headerSessionText()
	if a.currentView != ViewChat {
		// D-12: session identity belongs to the sessions/chat section only;
		// never paint the session crumb into other sections' chrome.
		name, desc = "", ""
	}
	session := name
	if desc != "" {
		if session != "" {
			session += " │ " + desc
		} else {
			session = desc
		}
	}

	// Right-side chips: connection, pending changes, live acp sessions.
	connLabel, connColor := "○ offline", ColorError
	if a.rpc != nil && a.rpc.IsConnected() {
		connLabel, connColor = "● connected", ColorSuccess
	}
	conn := base.Foreground(connColor).Render(connLabel)
	changes := base.Foreground(ColorMuted).Render(fmt.Sprintf("%d changes", a.pendingChangesCount))
	if a.pendingChangesCount > 0 {
		changes = base.Foreground(ColorWarning).Render(fmt.Sprintf("%d changes", a.pendingChangesCount))
	}
	acp := base.Foreground(ColorAccent).Render(fmt.Sprintf("acp %d", a.acpLive))
	gap := base.Render("  ")
	right := conn + gap + changes + gap + acp + base.Render(" ")

	// Left side: brand / section [/ session]. The session crumb takes the
	// remaining width and clips with an ellipsis when it cannot fit.
	left := base.Render(" ") + brand + sep + section
	sessionBudget := width - ansi.StringWidth(left) - ansi.StringWidth(right) - ansi.StringWidth(" / ")
	if session != "" && sessionBudget >= 3 {
		left += sep + base.Foreground(ColorMuted).Render(truncateCells(session, sessionBudget))
	}

	pad := max(width-ansi.StringWidth(left)-ansi.StringWidth(right), 0)
	line := left + base.Render(strings.Repeat(" ", pad)) + right
	if ansi.StringWidth(line) > width {
		line = ansi.Truncate(line, width, "")
	} else if w := ansi.StringWidth(line); w < width {
		line += base.Render(strings.Repeat(" ", width-w))
	}
	return line
}

// renderMainHeader renders the main pane's two-row header block: the title
// row (session title + right key hint) on the surface fill, then a
// full-width '─' rule in the border colour (C4).
func (a *App) renderMainHeader(width int) string {
	if width <= 0 {
		return ""
	}
	base := a.styles.HeaderLine
	hint := "thread: main"
	if a.currentView != ViewChat {
		hint = "keys: j k ⏎"
	}

	// The main-pane title is the chat session ONLY on the chat section (D-07):
	// every other section titles its own main pane so chat session identity is
	// never rendered on the wrong section.
	title := sectionLabelForView(a.currentView)
	if a.currentView == ViewChat {
		name, desc := a.headerSessionText()
		title = name
		if title == "" {
			title = desc
		}
		if title == "" {
			title = sectionLabelForView(a.currentView)
		}
	}

	hintText := base.Foreground(ColorMuted).Render(hint)
	titleBudget := max(width-ansi.StringWidth(hintText)-2, 1)
	titleText := base.Bold(true).Render(truncateCells(title, titleBudget))

	pad := max(width-ansi.StringWidth(base.Render(" "))-ansi.StringWidth(titleText)-ansi.StringWidth(hintText)-ansi.StringWidth(base.Render(" ")), 0)
	row := base.Render(" ") + titleText + base.Render(strings.Repeat(" ", pad)) + hintText + base.Render(" ")
	if ansi.StringWidth(row) > width {
		row = ansi.Truncate(row, width, "")
	} else if w := ansi.StringWidth(row); w < width {
		row += base.Render(strings.Repeat(" ", width-w))
	}
	rule := a.styles.PanelRule.Render(strings.Repeat("─", width))
	return row + "\n" + rule
}

// mainWidth is the width of the main pane: everything the rail, the session
// column and the context panel do not take.
func (a *App) mainWidth() int {
	return max(a.width-a.cols.Rail-a.columnWidth-a.panelViewWidth(), 1)
}

// fitRegion clips one shell region to its exact cells so a view that renders
// wider or taller than the pane assigned to it can never push the next region
// off the line (JoinHorizontal places blocks side by side and does NOT clip).
//
// Truncation is done line by line and then padded back to the full width:
// lipgloss's Width() WRAPS an over-long line instead of cutting it, which
// would split a table border across two rows.
func fitRegion(view string, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := strings.Split(view, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = fitCells(ansi.Truncate(line, width, ""), width)
	}
	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", width))
	}
	return strings.Join(lines, "\n")
}

// sectionHeight is the body height shared by the rail, the session column,
// the main pane and the context panel: the terminal height minus the optional
// header and the status line.
func (a *App) sectionHeight() int {
	h := a.height - 1 // status line
	if a.clientConfig != nil && a.clientConfig.Rendering.ShowHeader {
		h-- // header line
	}
	return max(h, 0)
}

// calculateLayout determines the layout mode from the terminal width. These
// thresholds are the shell's (TUI-C1): the rail and session column appear at
// 90 columns, the context panel at 120. Compact: < 90 (rail and column
// hidden); Standard: 90-119 (panel hidden); Wide: 120+ (all four regions).
//
// Degenerate zero-size resizes are ignored: bubbletea v2 always delivers an
// initial WindowSizeMsg{0,0} (output without a TTY reports no size at all)
// before the real terminal dimensions arrive.
func (a *App) calculateLayout() tea.Cmd {
	if a.width <= 0 {
		return nil
	}

	switch {
	case a.width < shellRailMinWidth:
		a.layoutMode = LayoutCompact
	case a.width < shellPanelMinWidth:
		a.layoutMode = LayoutStandard
	default:
		a.layoutMode = LayoutWide
	}
	return nil
}

// getWindowTitle returns the terminal title string for the tea.View WindowTitle field.
func (a *App) getWindowTitle() string {
	title := "meept"
	if a.currentSession != nil {
		title = "meept - " + a.currentSession.DisplayTitle()
	}
	return title
}

// renderStatusBar draws the one-line, three-zone status bar (TUI-C1):
// state on the left, the contextual key hint in the middle, chips on the
// right. The middle zone truncates first, so the chips never lose a cell.
//
// Every field the old flat bar carried is still here: connection state, the
// transient status message, branch, pending changes, pending claims, acp
// sessions, the acp permission relay, the voice status/opening/haru rows, the
// project indicator, the project directory and verbosity.
func (a *App) renderStatusBar() string {
	// styles.StatusBar pads one cell on each side and its Width counts that
	// padding, so the composed line is sized to width-2 and the style is
	// given the full width: the padding fills the difference instead of the
	// line wrapping onto a second row.
	const statusBarPadding = 2
	inner := max(a.width-statusBarPadding, 1)
	line := statusLine(inner, a.statusStateZone(), strings.Join(a.getQuickActions(), "  "), strings.Join(a.statusChips(), statusZoneSep))
	return a.styles.StatusBar.
		Width(a.width).
		MaxWidth(a.width).
		Render(line)
}

// statusStateZone is the left zone: connection dot plus idle|working and the
// turn counter, or the transient status message while one is up.
func (a *App) statusStateZone() string {
	if a.statusMessage != "" {
		return a.styles.StatusRunning.Render(a.statusMessage)
	}
	dot := "●"
	style := a.styles.StatusStopped
	if a.rpc != nil && a.rpc.IsConnected() {
		style = a.styles.StatusRunning
	}
	state := "idle"
	if a.chat != nil && (a.chat.IsLoading() || a.chat.IsAgentActive()) {
		state = "working"
	}
	return style.Render(dot) + " " + a.styles.Muted.Render(fmt.Sprintf("%s · turn %d", state, a.turnCount()))
}

// turnCount is the number of user turns in the loaded transcript — the same
// count the chat pane labels its own turn headers with.
func (a *App) turnCount() int {
	if a.chat == nil {
		return 0
	}
	turns := 0
	for _, m := range a.chat.GetMessages() {
		if m.Role == RoleUser {
			turns++
		}
	}
	return turns
}

// statusChips is the right zone, in priority order. Chips are never
// truncated, so the list is ordered by what must survive: branch and review
// counts first, then the tool plane, then project identity and verbosity.
func (a *App) statusChips() []string {
	var chips []string

	// Branch indicator: shown when the session carries a leaf message and
	// branches are enabled. D-12: session identity stays out of the global
	// chrome on non-chat sections.
	if a.currentView == ViewChat && a.branchesEnabled && a.currentSession != nil && a.currentSession.LeafMessageID != nil {
		chips = append(chips, a.styles.Muted.Render("branch: "+a.currentSession.Name))
	}

	// Pending changes indicator: only while changes await review.
	if a.pendingChangesCount > 0 {
		chips = append(chips, a.styles.Warning.Render(fmt.Sprintf("%d pending changes (ctrl+d)", a.pendingChangesCount)))
	}

	// Pending auto-claims (leaf T03-L2): refreshed by the review modal's
	// queue fetches — no extra per-turn RPC.
	if a.memoryReviewPending > 0 {
		chips = append(chips, a.styles.Warning.Render(fmt.Sprintf("%d claims to review (v)", a.memoryReviewPending)))
	}

	if a.acpLive > 0 {
		chips = append(chips, a.styles.Muted.Render(fmt.Sprintf("acp:%d", a.acpLive)))
	}

	// ACP human-permission relay pending count (leaf 04, Contract D): the
	// modal footer owns the line while the modal is open (a modal overlay
	// replaces the status bar entirely); this token surfaces the queue after
	// esc-dismiss so pending requests are never silently invisible.
	if a.acpPermPending > 0 {
		chips = append(chips, a.styles.Warning.Render(a.acpPermPendingLine()))
	}

	// Live local voice session (leaf 13a): employee + leg + call id while a
	// /voice call is up, plus the opening-lane element (leaf 10) and the
	// last telemetry ring row (any kind, delta-audit D-7).
	//
	// E-11: the telemetry chip is rendered independently of StatusLine().
	// After /voice stop the call state is cleared but the last ring row
	// (the call_ended line the shared renderer formats) stays committed
	// until the next call starts, so it is not swallowed with the call.
	if a.voice != nil {
		if line := a.voice.StatusLine(); line != "" {
			chips = append(chips, a.styles.StatusRunning.Render(line))
			chips = append(chips, a.styles.Muted.Render(VoiceOpeningStatusView(a.openingStatus)))
		}
		if m := a.voice.HaruEventRow(); m != nil {
			// ONE chip for the last ring row of ANY kind (delta-audit
			// D-7): the dispatcher renders the haru/omni families through
			// their dedicated renderers and everything else through the
			// CLI feed's own renderer, so the TUI shows the same events
			// the GUI's feed lists.
			chips = append(chips, a.styles.Muted.Render(voiceTelemetryChip(*m)))
		}
		// E-18: the poll envelope's truncated flag means the daemon evicted
		// ring rows the poller never saw (the CLI prints a gap note for
		// the same condition). Surface a short gap token in the chip zone.
		if a.voice.HaruEventsTruncated() {
			chips = append(chips, a.styles.Warning.Render(voiceTelemetryGapChip))
		}
	}

	// Project indicator and directory.
	if a.currentProjectName != "" {
		chips = append(chips, a.renderProjectIndicator())
	}
	chips = append(chips, a.styles.Muted.Render(shortProjectDir(a.projectDir)))

	// Verbosity indicator.
	chips = append(chips, a.styles.Muted.Render(fmt.Sprintf("verbosity: %s", a.verbosity)))

	return chips
}

// shortProjectDir clips the project directory to its last 25 cells so a deep
// worktree path cannot crowd the chips out.
func shortProjectDir(dir string) string {
	const maxProjectLen = 25
	if len(dir) > maxProjectLen {
		return "..." + dir[len(dir)-maxProjectLen+3:]
	}
	return dir
}

// getQuickActions returns context-sensitive keybinding hints based on current view and mode.
func (a *App) getQuickActions() []string {
	var actions []string

	// Always show menu, steer, find, and quit. One spelling for the
	// command-palette binding everywhere (ctrl+x, C-12); the old "^S
	// sessions" hint was stale (ctrl+s is steer mode).
	actions = append(actions,
		a.styles.HelpKey.Render("ctrl+x")+" "+a.styles.HelpValue.Render("menu"),
		a.styles.HelpKey.Render("ctrl+s")+" "+a.styles.HelpValue.Render("steer"),
		a.styles.HelpKey.Render("^P")+" "+a.styles.HelpValue.Render("find"),
	)

	// Show branches command only if enabled in config
	if a.branchesEnabled {
		actions = append(actions,
			a.styles.HelpKey.Render("^B")+" "+a.styles.HelpValue.Render("branches"),
		)
	}

	actions = append(actions,
		a.styles.HelpKey.Render("^C")+" "+a.styles.HelpValue.Render("quit"),
	)

	// Pane-tab navigation hints (Left/Right): the pane owning the keys says
	// what the keys do — section tabs on the viewport, panel tabs on the
	// context panel, lane tabs on the session column.
	switch {
	case a.panelHoldsFocus():
		actions = append(actions, a.styles.HelpKey.Render("←/→")+" "+a.styles.HelpValue.Render("tab"))
	case a.columnHoldsFocus():
		actions = append(actions, a.styles.HelpKey.Render("←/→")+" "+a.styles.HelpValue.Render("tab"))
	default:
		if a.appFocus == FocusChat && a.viewportSectionNavAllowed() &&
			(a.currentView != ViewChat || (a.chat != nil && a.chat.Focused() == models.FocusViewport)) {
			actions = append(actions, a.styles.HelpKey.Render("←/→")+" "+a.styles.HelpValue.Render("section"))
		}
	}

	switch a.currentView {
	case ViewChat:
		// Chat view actions depend on chat mode
		if a.chat != nil {
			// Show copy hint when there's an active text selection
			if a.chat.HasSelection() {
				actions = append(actions,
					a.styles.HelpKey.Render("c")+" "+a.styles.HelpValue.Render("copy selection"),
					a.styles.HelpKey.Render("q")+" "+a.styles.HelpValue.Render("quote message"),
				)
			}

			chatMode := a.chat.GetMode()
			switch chatMode {
			case "insert":
				actions = append(actions,
					a.styles.HelpKey.Render(KeyEsc)+" "+a.styles.HelpValue.Render("normal"),
					a.styles.HelpKey.Render(KeyEnter)+" "+a.styles.HelpValue.Render("send"),
				)
			case "visual":
				actions = append(actions,
					a.styles.HelpKey.Render(KeyEsc)+" "+a.styles.HelpValue.Render("normal"),
					a.styles.HelpKey.Render("y")+" "+a.styles.HelpValue.Render("copy"),
				)
			default: // normal mode
				actions = append(actions,
					a.styles.HelpKey.Render("i")+" "+a.styles.HelpValue.Render("insert"),
					a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("scroll"),
					a.styles.HelpKey.Render("/")+" "+a.styles.HelpValue.Render("search"),
					a.styles.HelpKey.Render("^V")+" "+a.styles.HelpValue.Render("verbosity"),
				)
			}
		} else {
			actions = append(actions, a.styles.HelpKey.Render(KeyEsc)+" "+a.styles.HelpValue.Render("input"))
		}

	case ViewTasks:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render(KeyEnter)+" "+a.styles.HelpValue.Render("details"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
			a.styles.HelpKey.Render("[/]")+" "+a.styles.HelpValue.Render("cycle view"),
		)

	case ViewQueue:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
		)

	case ViewMemory:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render("/")+" "+a.styles.HelpValue.Render("search"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
		)

	case ViewPlans:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render(KeyEnter)+" "+a.styles.HelpValue.Render("details"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
			a.styles.HelpKey.Render("/")+" "+a.styles.HelpValue.Render("filter"),
		)

	case ViewAgents:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render(KeyEnter)+" "+a.styles.HelpValue.Render("details"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
			a.styles.HelpKey.Render("1/2/3")+" "+a.styles.HelpValue.Render("list/approvals/audit"),
		)

	case ViewOverwatch:
		actions = append(actions,
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh board"),
		)

	case ViewActivity:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
			a.styles.HelpKey.Render("[/]")+" "+a.styles.HelpValue.Render("sort mode"),
			a.styles.HelpKey.Render("t")+" "+a.styles.HelpValue.Render("live tail"),
			a.styles.HelpKey.Render("p")+" "+a.styles.HelpValue.Render("findings + drift"),
		)

	case ViewKanban:
		actions = append(actions,
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("select card"),
			a.styles.HelpKey.Render(KeyEnter)+" "+a.styles.HelpValue.Render("details + timeline"),
			a.styles.HelpKey.Render("h/l")+" "+a.styles.HelpValue.Render("move card"),
			a.styles.HelpKey.Render("t")+" "+a.styles.HelpValue.Render("takeover (lease bypass)"),
			a.styles.HelpKey.Render("a/c")+" "+a.styles.HelpValue.Render("assign / comment"),
			a.styles.HelpKey.Render("r")+" "+a.styles.HelpValue.Render("refresh"),
			a.styles.HelpKey.Render("R")+" "+a.styles.HelpValue.Render("reconcile now"),
			a.styles.HelpKey.Render("[/]")+" "+a.styles.HelpValue.Render("cycle board"),
		)

	case ViewSearch:
		actions = append(actions,
			a.styles.HelpKey.Render(KeyEnter)+" "+a.styles.HelpValue.Render("open"),
			a.styles.HelpKey.Render(KeyEsc)+" "+a.styles.HelpValue.Render("back"),
			a.styles.HelpKey.Render("j/k")+" "+a.styles.HelpValue.Render("navigate"),
			a.styles.HelpKey.Render("[/]")+" "+a.styles.HelpValue.Render("scope"),
		)
	}

	return actions
}

// renderProjectIndicator returns a styled string showing the current project.
// For git projects: [name branch*] where * means dirty
// For local: [local:path]
func (a *App) renderProjectIndicator() string {
	if a.currentProjectName == "" {
		return ""
	}

	name := a.currentProjectName
	maxNameLen := 16
	if len(name) > maxNameLen {
		name = name[:maxNameLen-3] + "..."
	}

	switch a.currentProjectMode {
	case "git":
		// Branch and dirty state are cached from fetchCurrentProject()
		// background updates — never perform RPC in the render path.
		branch := ""
		if a.currentProjectBranch != "" {
			branch = " " + a.currentProjectBranch
		}
		dirty := ""
		if a.currentProjectDirty {
			dirty = "*"
		}
		return a.styles.HelpKey.Render(fmt.Sprintf("[%s%s%s]", name, branch, dirty))
	default:
		return a.styles.Muted.Render(fmt.Sprintf("[local:%s]", name))
	}
}

func (a *App) renderError() string {
	errMsg := fmt.Sprintf("error: %v", a.err)
	return a.styles.Panel.
		Width(a.width - 4).
		Render(
			a.styles.Error.Render("connection error") + "\n\n" +
				a.styles.Paragraph.Render(errMsg) + "\n\n" +
				a.styles.Muted.Render("Make sure the meept daemon is running:\n  meept daemon start"),
		)
}

// CopySuccessMsg indicates clipboard copy succeeded.
type CopySuccessMsg struct {
	Text string
}

// CopyErrorMsg indicates clipboard copy failed.
type CopyErrorMsg struct {
	Err error
}

// RenameErrorMsg indicates a session rename operation failed.
type RenameErrorMsg struct {
	Err error
}

// doCopy is a command that copies text to clipboard using bubbletea's built-in clipboard support.
func doCopy(text string) tea.Cmd {
	return tea.Batch(
		tea.SetClipboard(text),
		func() tea.Msg {
			return CopySuccessMsg{Text: text}
		},
	)
}

// StatusMessageClearMsg clears the status message.
type StatusMessageClearMsg struct{}

// BranchInfoMsg carries branch information fetched for the current session.
type BranchInfoMsg struct {
	Branches []BranchInfo
	Err      error
}

// BranchNavigateResultMsg carries the result of a successful branch navigation.
type BranchNavigateResultMsg struct {
	BranchID string
}

// stopCurrentWork stops the current session's work and prompts for child tasks.
func (a *App) stopCurrentWork() tea.Cmd {
	if a.currentSession == nil {
		a.statusMessage = "no active session"
		a.statusMessageTime = time.Now()
		return tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
			return StatusMessageClearMsg{}
		})
	}

	sessionID := a.currentSession.ID

	// Check if there are child tasks (async to avoid blocking Update)
	return func() tea.Msg {
		tasks, _ := a.rpc.GetSessionChildTasks(sessionID)
		return StopWorkChildTasksMsg{SessionID: sessionID, ChildTaskCount: len(tasks)}
	}
}

// handleStopWorkChildTasks processes the result of the async child task count
// fetch and shows the confirm modal or stops immediately.
func (a *App) handleStopWorkChildTasks(msg StopWorkChildTasksMsg) tea.Cmd {
	if msg.ChildTaskCount > 0 {
		// Show confirm modal to ask about child tasks
		if a.confirmModal == nil {
			a.confirmModal = NewConfirmModal(a.styles)
		}
		a.activeModal = ModalConfirm
		sessionID := msg.SessionID
		a.confirmModal.Show(
			"stop work",
			fmt.Sprintf("stop current work? there are %d active tasks.", msg.ChildTaskCount),
			func() tea.Cmd {
				return a.doStopSession(sessionID)
			},
			func() tea.Cmd {
				a.activeModal = ModalNone
				return nil
			},
		)
		return nil
	}

	// No child tasks, stop immediately
	return a.doStopSession(msg.SessionID)
}

// doStopSession performs the actual session stop RPC call.
func (a *App) doStopSession(sessionID string) tea.Cmd {
	return func() tea.Msg {
		resp, err := a.rpc.StopSession(sessionID)
		if err != nil {
			return StopSessionResultMsg{Error: err}
		}
		return StopSessionResultMsg{Response: resp}
	}
}

// StopSessionResultMsg carries the result of stopping a session.
type StopSessionResultMsg struct {
	Response *types.StopSessionResponse
	Error    error
}

// SetProjectResultMsg carries the result of an async SetProject RPC call.
type SetProjectResultMsg struct {
	Err error
}

// StopWorkChildTasksMsg carries the child task count for async stop-work flow.
type StopWorkChildTasksMsg struct {
	SessionID      string
	ChildTaskCount int
}
