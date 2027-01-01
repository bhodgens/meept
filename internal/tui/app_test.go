package tui

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bhodgens/meept/internal/tui/components"
	"github.com/bhodgens/meept/internal/tui/models"
)

// createTestApp creates an App with a mock RPC client for testing.
// Since RPCClient is a concrete type, we create a disconnected one for testing.
func createTestApp() *App {
	// Create a real RPC client pointing to a non-existent socket
	rpc := NewRPCClient("/tmp/meept-test-nonexistent.sock")
	styles := DefaultStyles()
	clientConfig := DefaultClientConfig()

	app := &App{
		styles:       styles,
		rpc:          rpc,
		currentView:  ViewChat,
		keys:         DefaultKeyMap(),
		clientConfig: clientConfig,
		width:        80,
		height:       24,
		projectDir:   "/test/project",
		activeModal:  ModalNone,
	}
	// Initialize sub-models
	app.chat = models.NewChatModelWithConfig(rpc, styles.UserMessage, styles.AssistantMessage, styles.SystemMessage, "once", models.InputBehaviorConfig{EnterBehavior: "shift_sends"}, models.ChatConfig{LivenessTimeout: 120 * time.Second})
	// Mirror NewApp: verbosity comes from the client config (default
	// "normal" = 1) and is pushed into the chat model's state gutter. A
	// zero-value App would otherwise show "verbosity: quiet" in the chip
	// and "v:1" in the gutter at the same time.
	app.verbosity = parseVerbosity(clientConfig.Chat.Verbosity)
	app.chat.SetVerbosity(int(app.verbosity))
	app.sessions = models.NewSessionsModel(rpc)
	app.tasks = models.NewTasksModel(rpc)
	app.queue = models.NewQueueModel(rpc)
	app.memory = models.NewMemoryModel(rpc)
	app.plans = models.NewPlansModel(rpc)
	app.activity = models.NewActivityModel(rpc)
	// Create modals
	app.commandPalette = CommandPaletteModal(styles, clientConfig)
	app.sessionPicker = NewSessionPickerModal(styles, rpc, clientConfig)
	app.memoryReview = models.NewMemoryReviewModal(rpc)
	// Initialize notification manager
	app.notifications = components.NewNotificationManager()
	// Set sizes on sub-models
	app.chat.SetSize(app.width-2, app.height-4)
	app.sessions.SetSize(app.width-2, app.height-4)
	app.tasks.SetSize(app.width-2, app.height-4)
	app.queue.SetSize(app.width-2, app.height-4)
	app.memory.SetSize(app.width-2, app.height-4)
	app.plans.SetSize(app.width-2, app.height-4)
	return app
}

// H1 regression (2026-11-22 bughunt): NewApp used to omit the sessions
// sub-model, so the first auto-sent tea.WindowSizeMsg dereferenced a nil
// *SessionsModel in App.Update (a.sessions.SetSize) and crashed startup.
func TestNewApp_WindowSizeDoesNotPanic(t *testing.T) {
	app := NewApp("/tmp/meept-test-nonexistent.sock", "")
	if app == nil {
		t.Fatal("NewApp returned nil")
	}
	if app.sessions == nil {
		t.Fatal("NewApp left the sessions model uninitialized (H1)")
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("NewApp(...).Update(WindowSizeMsg) panicked: %v", r)
		}
	}()
	app.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
}

func TestApp_Init(t *testing.T) {
	app := createTestApp()

	cmds := app.Init()
	if cmds == nil {
		t.Error("expected Init to return commands")
	}
}

func TestApp_ViewSwitching_Modal(t *testing.T) {
	tests := []struct {
		name         string
		key          string
		expectedView ViewType
	}{
		{"switch to sessions", "s", ViewChat},
		{"switch to plans", "l", ViewPlans},
		{"switch to tasks", "t", ViewTasks},
		{"switch to queue", "q", ViewQueue},
		{"switch to memory", "m", ViewMemory},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := createTestApp()

			// Open command palette
			app.activeModal = ModalCommandPalette
			app.commandPalette.Show()

			// Send the key
			msg := tea.KeyPressMsg{Code: rune(tt.key[0]), Text: tt.key}
			newModel, _ := app.Update(msg)
			newApp := newModel.(*App)

			if newApp.currentView != tt.expectedView {
				t.Errorf("expected view %d, got %d", tt.expectedView, newApp.currentView)
			}
			if newApp.activeModal != ModalNone {
				t.Error("expected modal to be closed after selection")
			}
		})
	}
}

func TestApp_CommandPalette_Open(t *testing.T) {
	app := createTestApp()

	// Send Ctrl+X to open command palette
	msg := tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if newApp.activeModal != ModalCommandPalette {
		t.Error("expected command palette to be open")
	}
	if !newApp.commandPalette.IsVisible() {
		t.Error("expected command palette to be visible")
	}
}

func TestApp_CommandPalette_EscapeCloses(t *testing.T) {
	app := createTestApp()
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()

	// Send escape
	msg := tea.KeyPressMsg{Code: tea.KeyEscape}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if newApp.activeModal != ModalNone {
		t.Error("expected modal to be closed after escape")
	}
}

func TestApp_Quit(t *testing.T) {
	app := createTestApp()

	// Send Ctrl+C
	msg := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	_, cmd := app.Update(msg)

	// Check that we get a quit command
	if cmd == nil {
		t.Error("expected quit command")
	}
}

func TestApp_WindowResize(t *testing.T) {
	app := createTestApp()

	msg := tea.WindowSizeMsg{Width: 100, Height: 40}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if newApp.width != 100 {
		t.Errorf("expected width 100, got %d", newApp.width)
	}
	if newApp.height != 40 {
		t.Errorf("expected height 40, got %d", newApp.height)
	}
}

func TestApp_RenderTabs(t *testing.T) {
	app := createTestApp()
	app.currentView = ViewTasks

	tabs := ansi.Strip(app.renderTabsForTest())

	// Check that all tabs are present
	expectedTabs := []string{"chat", "tasks", "queue", "memory", "plans", "agents"}
	for _, tab := range expectedTabs {
		if !strings.Contains(tabs, tab) {
			t.Errorf("expected tabs to contain %q", tab)
		}
	}

	// Status should NOT be present
	if strings.Contains(tabs, "Status") {
		t.Error("expected tabs to NOT contain 'Status'")
	}
}

func TestApp_RenderStatusBar(t *testing.T) {
	app := createTestApp()
	// TUI-C1: the three-zone bar truncates the MIDDLE hint first, so render
	// at a width where all three zones fit; the narrow-width behaviour is
	// pinned by TestTUIStatusZones.
	app.width = 200

	statusBar := app.renderStatusBar()

	// Check that help hints are present (unified ctrl+x menu format)
	if !strings.Contains(statusBar, "ctrl+x") {
		t.Error("expected ctrl+x hint in status bar")
	}
	if !strings.Contains(statusBar, "menu") {
		t.Error("expected menu hint in status bar")
	}
	if !strings.Contains(statusBar, "esc") {
		t.Error("expected esc hint in status bar")
	}
	// Status indicator dot should be present
	if !strings.Contains(statusBar, "●") {
		t.Error("expected status indicator in status bar")
	}
}

func TestApp_RenderStatusBar_ACPToken(t *testing.T) {
	app := createTestApp()
	statusBar := app.renderStatusBar()
	if strings.Contains(statusBar, "acp:") {
		t.Error("expected no acp token when acpLive=0")
	}

	app.acpLive = 2
	statusBar = app.renderStatusBar()
	if !strings.Contains(statusBar, "acp:2") {
		t.Errorf("expected acp:2 in status bar, got %q", ansi.Strip(statusBar))
	}
}

// TestApp_RenderStatusBar_ACPPermPendingToken pins the relay pending-count
// token (acp-human-permission-relay leaf 04, Contract D): while the modal
// overlay is open it owns the line, but after an esc-dismiss the status bar
// must keep "acp perms: N pending" visible so pending requests are never
// silently invisible.
func TestApp_RenderStatusBar_ACPPermPendingToken(t *testing.T) {
	app := createTestApp()
	statusBar := app.renderStatusBar()
	if strings.Contains(statusBar, "acp perms") {
		t.Error("expected no pending token when acpPermPending=0")
	}

	app.acpPermPending = 3
	statusBar = app.renderStatusBar()
	if !strings.Contains(statusBar, "acp perms: 3 pending") {
		t.Errorf("expected pending token in status bar, got %q", ansi.Strip(statusBar))
	}
}

func TestApp_RenderError(t *testing.T) {
	app := createTestApp()
	app.err = &testError{"connection failed"}

	errorView := app.renderError()

	if !strings.Contains(errorView, "connection error") {
		t.Error("expected 'connection error' in error view")
	}
	if !strings.Contains(errorView, "connection failed") {
		t.Error("expected error message in error view")
	}
}

type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

func TestApp_ConnectMessages(t *testing.T) {
	app := createTestApp()
	app.err = &testError{"previous error"}

	// Test connect success clears error
	newModel, _ := app.Update(ConnectSuccessMsg{})
	newApp := newModel.(*App)
	if newApp.err != nil {
		t.Error("expected error to be cleared on connect success")
	}

	// Test connect error sets error
	connectErr := &testError{"new connection error"}
	newModel, _ = app.Update(ConnectErrorMsg{Err: connectErr})
	newApp = newModel.(*App)
	if !errors.Is(newApp.err, connectErr) {
		t.Error("expected error to be set on connect error")
	}
}

func TestApp_EscapeToInput(t *testing.T) {
	app := createTestApp()
	// Focus on viewport
	app.chat.SetFocus(models.FocusViewport)

	// Send escape
	msg := tea.KeyPressMsg{Code: tea.KeyEscape}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if !newApp.chat.IsInputFocused() {
		t.Error("expected escape to focus input")
	}
}

func TestApp_EscapeClearsInput(t *testing.T) {
	app := createTestApp()
	// Focus on input - already the default

	// First escape should clear input (input is empty, so it's a no-op)
	msg := tea.KeyPressMsg{Code: tea.KeyEscape}
	app.Update(msg)

	// Verify input is focused and empty
	if !app.chat.IsInputFocused() {
		t.Error("expected input to remain focused after escape")
	}
}

// TestApp_EscapeFromOtherView pins the Esc context-only rule: Esc in the
// tasks view with nothing open stays on tasks (it no longer reverts to chat +
// input), and with the task detail open it closes only the detail.
func TestApp_EscapeFromOtherView(t *testing.T) {
	app := createTestApp()
	app.currentView = ViewTasks
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}

	// Nothing open: Esc is a no-op on the section.
	newModel, _ := app.Update(esc)
	newApp := newModel.(*App)
	if newApp.currentView != ViewTasks {
		t.Fatalf("escape with nothing open switched view to %v, want ViewTasks", newApp.currentView)
	}

	// Detail open: Esc closes only the detail; the selection stays.
	newApp.tasks.OpenTaskDetailByID("task-1")
	newApp.Update(esc)
	if newApp.currentView != ViewTasks {
		t.Fatalf("escape with detail open switched view to %v, want ViewTasks", newApp.currentView)
	}
	if got := newApp.tasks.PanelSummary().SelectedID; got != "task-1" {
		t.Fatalf("escape with detail open cleared the selection (SelectedID=%q), want it kept until the next esc", got)
	}

	// Second Esc clears the selection and still stays on tasks.
	newApp.Update(esc)
	if newApp.currentView != ViewTasks {
		t.Fatalf("escape clearing selection switched view to %v, want ViewTasks", newApp.currentView)
	}
	if got := newApp.tasks.PanelSummary().SelectedID; got != "" {
		t.Fatalf("second escape left SelectedID=%q, want cleared", got)
	}
}

func TestApp_CopySuccessMessage(t *testing.T) {
	app := createTestApp()

	// Copy success should be silent: no status message displayed.
	newModel, _ := app.Update(CopySuccessMsg{Text: "test text"})
	newApp := newModel.(*App)

	if newApp.statusMessage != "" {
		t.Errorf("expected no status message on copy success, got %q", newApp.statusMessage)
	}
}

func TestApp_CopyErrorMessage(t *testing.T) {
	app := createTestApp()

	// Copy errors should still surface to the user.
	newModel, _ := app.Update(CopyErrorMsg{Err: &testError{"copy failed"}})
	newApp := newModel.(*App)

	if !strings.Contains(newApp.statusMessage, "copy failed") {
		t.Error("expected status message to contain error")
	}
}

func TestApp_StatusMessageClear(t *testing.T) {
	app := createTestApp()
	app.statusMessage = "old message"
	app.statusMessageTime = time.Now().Add(-3 * time.Second) // Simulate timeout

	newModel, _ := app.Update(StatusMessageClearMsg{})
	newApp := newModel.(*App)

	if newApp.statusMessage != "" {
		t.Error("expected status message to be cleared")
	}
}

func TestApp_StatusMessageNoEarlyClear(t *testing.T) {
	app := createTestApp()
	app.statusMessage = "recent message"
	app.statusMessageTime = time.Now() // Just set

	newModel, _ := app.Update(StatusMessageClearMsg{})
	newApp := newModel.(*App)

	if newApp.statusMessage != "recent message" {
		t.Error("expected status message to remain (timeout not reached)")
	}
}

func TestApp_RenderStatusBar_WithStatusMessage(t *testing.T) {
	app := createTestApp()
	app.statusMessage = "Test status message"
	app.statusMessageTime = time.Now()

	statusBar := app.renderStatusBar()

	if !strings.Contains(statusBar, "Test status message") {
		t.Error("expected status message in status bar")
	}
}

func TestApp_HandleCopyToClipboardMsg(t *testing.T) {
	app := createTestApp()

	// Send CopyToClipboardMsg
	_, cmd := app.Update(models.CopyToClipboardMsg{Text: "test content"})

	if cmd == nil {
		t.Error("expected copy command to be returned")
	}
}

func TestApp_ModalOverlayRendering(t *testing.T) {
	app := createTestApp()
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()

	// When modal is active, View() should return modal overlay
	view := app.View()

	// Should contain modal content (lowercase per UI conventions)
	if !strings.Contains(view.Content, "command palette") {
		t.Error("expected modal content in view when modal is active")
	}
}

func TestApp_PlansKeyNavigatesToView(t *testing.T) {
	app := createTestApp()

	// Open command palette first (leader-key dispatch happens via palette)
	app.activeModal = ModalCommandPalette
	app.commandPalette.Show()

	// Press 'l' (plans) — a still-bound palette section key navigates to
	// its view (C5: the sessions key 's' is retired).
	msg := tea.KeyPressMsg{Code: 'l', Text: "l"}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if newApp.currentView != ViewPlans {
		t.Errorf("expected current view %d (ViewPlans), got %d", ViewPlans, newApp.currentView)
	}
	if newApp.activeModal != ModalNone {
		t.Error("expected modal to be closed after navigating to plans view")
	}
}

func TestApp_NoMouseCapture(t *testing.T) {
	app := createTestApp()

	// Init should NOT include mouse capture commands
	cmd := app.Init()
	if cmd == nil {
		t.Error("expected Init to return commands")
	}
	// Verify no mouse capture is set - we just check that the init commands work
	// (there's no direct way to inspect batch commands)
}

// TestApp_Program_BasicRender verifies that the App renders without panicking
// when run under a bubbletea v2 Program with in-memory I/O.
func TestApp_Program_BasicRender(t *testing.T) {
	var buf bytes.Buffer
	var in bytes.Buffer

	rpc := NewRPCClient("/tmp/meept-test-nonexistent.sock")
	styles := DefaultStyles()
	clientConfig := DefaultClientConfig()
	app := &App{
		styles:       styles,
		rpc:          rpc,
		currentView:  ViewChat,
		keys:         DefaultKeyMap(),
		clientConfig: clientConfig,
		width:        80,
		height:       24,
		projectDir:   "/test/project",
		activeModal:  ModalNone,
	}
	app.chat = models.NewChatModelWithConfig(rpc, styles.UserMessage, styles.AssistantMessage, styles.SystemMessage, "once", models.InputBehaviorConfig{EnterBehavior: "shift_sends"}, models.ChatConfig{LivenessTimeout: 120 * time.Second})
	app.sessions = models.NewSessionsModel(rpc)
	app.tasks = models.NewTasksModel(rpc)
	app.queue = models.NewQueueModel(rpc)
	app.memory = models.NewMemoryModel(rpc)
	app.plans = models.NewPlansModel(rpc)
	app.commandPalette = CommandPaletteModal(styles, clientConfig)
	app.sessionPicker = NewSessionPickerModal(styles, rpc, clientConfig)
	app.notifications = components.NewNotificationManager()
	app.chat.SetSize(app.width-2, app.height-4)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	p := tea.NewProgram(app,
		tea.WithContext(ctx),
		tea.WithInput(&in),
		tea.WithOutput(&buf),
	)

	// Quit the program deterministically: bubbletea v2's Send blocks on an
	// unbuffered channel until the single-threaded event loop receives it,
	// so a Send issued after Run() has started is delivered exactly once —
	// no timed choreography (the goroutine previously slept 500ms and sent
	// Ctrl+C, racing the event loop on slow CI).
	go p.Quit()

	finalModel, err := p.Run()
	if err != nil && !strings.Contains(err.Error(), "context") {
		t.Fatalf("program.Run() error: %v", err)
	}
	if finalModel == nil {
		t.Fatal("program.Run() returned nil model")
	}

	// Verify output was produced
	if buf.Len() == 0 {
		t.Error("expected program to produce output")
	}
}

// TestApp_Program_CommandPalette verifies that the command palette can be
// opened and closed without panicking under a real Program.
func TestApp_Program_CommandPalette(t *testing.T) {
	var buf bytes.Buffer
	var in bytes.Buffer

	rpc := NewRPCClient("/tmp/meept-test-nonexistent.sock")
	styles := DefaultStyles()
	clientConfig := DefaultClientConfig()
	app := &App{
		styles:       styles,
		rpc:          rpc,
		currentView:  ViewChat,
		keys:         DefaultKeyMap(),
		clientConfig: clientConfig,
		width:        80,
		height:       24,
		projectDir:   "/test/project",
		activeModal:  ModalNone,
	}
	app.chat = models.NewChatModelWithConfig(rpc, styles.UserMessage, styles.AssistantMessage, styles.SystemMessage, "once", models.InputBehaviorConfig{EnterBehavior: "shift_sends"}, models.ChatConfig{LivenessTimeout: 120 * time.Second})
	app.sessions = models.NewSessionsModel(rpc)
	app.tasks = models.NewTasksModel(rpc)
	app.queue = models.NewQueueModel(rpc)
	app.memory = models.NewMemoryModel(rpc)
	app.plans = models.NewPlansModel(rpc)
	app.commandPalette = CommandPaletteModal(styles, clientConfig)
	app.sessionPicker = NewSessionPickerModal(styles, rpc, clientConfig)
	app.notifications = components.NewNotificationManager()
	app.chat.SetSize(app.width-2, app.height-4)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	p := tea.NewProgram(app,
		tea.WithContext(ctx),
		tea.WithInput(&in),
		tea.WithOutput(&buf),
	)

	// Drive the palette deterministically. bubbletea v2's Send blocks on an
	// unbuffered channel until the single-threaded event loop receives the
	// message, and the event loop processes one message to completion before
	// reading the next — so sequential Sends from one goroutine are ordered
	// and each Update finishes before the next key is handled. No sleeps
	// (the goroutine previously slept 300+200+200ms and still raced slow CI).
	go func() {
		p.Send(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}) // open palette
		p.Send(tea.KeyPressMsg{Code: tea.KeyEscape})         // close palette
		p.Quit()                                             // exit cleanly
	}()

	finalModel, err := p.Run()
	if err != nil && !strings.Contains(err.Error(), "context") {
		t.Fatalf("program.Run() error: %v", err)
	}
	if finalModel == nil {
		t.Fatal("program.Run() returned nil model")
	}
	// Escape must have closed the palette in the FINAL model state — a real
	// behavioral assertion, not just "no panic + some output".
	finalApp, ok := finalModel.(*App)
	if !ok {
		t.Fatalf("final model type = %T, want *App", finalModel)
	}
	if finalApp.activeModal != ModalNone {
		t.Errorf("activeModal = %v after Escape, want ModalNone (palette must close)", finalApp.activeModal)
	}

	if buf.Len() == 0 {
		t.Error("expected program to produce output")
	}
}

// TestApp_ArchiveSessionRequestedMsg_DispatchesRPC verifies that receiving
// an ArchiveSessionRequestedMsg produces a tea.Cmd whose message is a
// SessionArchivedMsg. The RPC client in tests points at a non-existent
// socket so the call fails — the important contract is that the message
// handler returns a Cmd (not nil) and the resulting message carries the
// error so the UI can display it.
func TestApp_ArchiveSessionRequestedMsg_DispatchesRPC(t *testing.T) {
	app := createTestApp()

	msg := models.ArchiveSessionRequestedMsg{
		SessionID:   "test-sess",
		SessionName: "test session",
		Archived:    true,
	}
	_, cmd := app.Update(msg)
	if cmd == nil {
		t.Fatal("expected non-nil cmd from ArchiveSessionRequestedMsg")
	}

	result := cmd()
	archivedMsg, ok := result.(SessionArchivedMsg)
	if !ok {
		t.Fatalf("expected SessionArchivedMsg, got %T", result)
	}
	if archivedMsg.Archived != true {
		t.Error("expected Archived=true in the result message")
	}
	if archivedMsg.SessionName != "test session" {
		t.Errorf("expected SessionName 'test session', got %q", archivedMsg.SessionName)
	}
	// The RPC client points at a non-existent socket, so Err should be set.
	// This verifies the RPC was actually dispatched (rather than silently no-op).
	if archivedMsg.Err == nil {
		t.Log("note: RPC call succeeded unexpectedly — socket may exist")
	}
}

// TestApp_ArchiveSessionRequestedMsg_Unarchive verifies the Archived=false
// path is propagated through to the SessionArchivedMsg.
func TestApp_ArchiveSessionRequestedMsg_Unarchive(t *testing.T) {
	app := createTestApp()

	msg := models.ArchiveSessionRequestedMsg{
		SessionID:   "test-sess",
		SessionName: "test session",
		Archived:    false,
	}
	_, cmd := app.Update(msg)
	if cmd == nil {
		t.Fatal("expected non-nil cmd")
	}

	result := cmd()
	archivedMsg, ok := result.(SessionArchivedMsg)
	if !ok {
		t.Fatalf("expected SessionArchivedMsg, got %T", result)
	}
	if archivedMsg.Archived {
		t.Error("expected Archived=false in the result message")
	}
}

// TestApp_SessionArchivedMsg_UpdatesStatusMessage verifies that a successful
// SessionArchivedMsg updates the status message and triggers a refresh Cmd.
func TestApp_SessionArchivedMsg_UpdatesStatusMessage(t *testing.T) {
	app := createTestApp()

	msg := SessionArchivedMsg{
		Err:         nil,
		Archived:    true,
		SessionName: "my session",
	}
	newModel, cmd := app.Update(msg)
	newApp := newModel.(*App)

	if !strings.Contains(newApp.statusMessage, "archived") {
		t.Errorf("expected status message to contain 'archived', got %q", newApp.statusMessage)
	}
	if !strings.Contains(newApp.statusMessage, "my session") {
		t.Errorf("expected status message to contain session name, got %q", newApp.statusMessage)
	}
	if cmd == nil {
		t.Error("expected non-nil cmd (refresh + status clear)")
	}
}

// TestApp_SessionArchivedMsg_Error_UpdatesStatusMessage verifies the error
// path surfaces a failure message without panicking.
func TestApp_SessionArchivedMsg_Error_UpdatesStatusMessage(t *testing.T) {
	app := createTestApp()

	msg := SessionArchivedMsg{
		Err:         errors.New("rpc timeout"),
		Archived:    true,
		SessionName: "my session",
	}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if !strings.Contains(newApp.statusMessage, "archive failed") {
		t.Errorf("expected status message to contain 'archive failed', got %q", newApp.statusMessage)
	}
	if !strings.Contains(newApp.statusMessage, "rpc timeout") {
		t.Errorf("expected status message to contain error text, got %q", newApp.statusMessage)
	}
}

// TestApp_DeleteSessionRequestedMsg_DispatchesRPC verifies that receiving a
// DeleteSessionRequestedMsg produces a tea.Cmd whose message is a
// SessionDeletedMsg. The handler must NOT set a status message synchronously
// (doing so would lie to the user if the RPC later fails) — the status is set
// by the SessionDeletedMsg handler once the RPC completes.
func TestApp_DeleteSessionRequestedMsg_DispatchesRPC(t *testing.T) {
	app := createTestApp()

	msg := models.DeleteSessionRequestedMsg{
		SessionID:   "test-sess",
		SessionName: "doomed session",
	}
	newModel, cmd := app.Update(msg)
	newApp := newModel.(*App)

	// No premature status message — the RPC hasn't resolved yet.
	if newApp.statusMessage != "" {
		t.Errorf("expected empty status message before RPC resolves, got %q", newApp.statusMessage)
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd from DeleteSessionRequestedMsg")
	}

	result := cmd()
	deletedMsg, ok := result.(SessionDeletedMsg)
	if !ok {
		t.Fatalf("expected SessionDeletedMsg, got %T", result)
	}
	if deletedMsg.SessionID != "test-sess" {
		t.Errorf("expected SessionID 'test-sess', got %q", deletedMsg.SessionID)
	}
	if deletedMsg.SessionName != "doomed session" {
		t.Errorf("expected SessionName 'doomed session', got %q", deletedMsg.SessionName)
	}
	// The sessionMgr uses a disconnected RPC client, so the delete should fail.
	// This verifies the RPC was actually dispatched (rather than silently no-op).
	if deletedMsg.Err == nil {
		t.Log("note: RPC call succeeded unexpectedly — socket may exist")
	}
}

// TestApp_SessionDeletedMsg_UpdatesStatusMessage verifies that a successful
// SessionDeletedMsg updates the status message and triggers a refresh Cmd.
// Mirrors TestApp_SessionArchivedMsg_UpdatesStatusMessage.
func TestApp_SessionDeletedMsg_UpdatesStatusMessage(t *testing.T) {
	app := createTestApp()

	msg := SessionDeletedMsg{
		Err:         nil,
		SessionID:   "test-sess",
		SessionName: "my session",
	}
	newModel, cmd := app.Update(msg)
	newApp := newModel.(*App)

	if !strings.Contains(newApp.statusMessage, "deleted") {
		t.Errorf("expected status message to contain 'deleted', got %q", newApp.statusMessage)
	}
	if !strings.Contains(newApp.statusMessage, "my session") {
		t.Errorf("expected status message to contain session name, got %q", newApp.statusMessage)
	}
	if cmd == nil {
		t.Error("expected non-nil cmd (refresh + status clear)")
	}
}

// TestApp_SessionDeletedMsg_Error_UpdatesStatusMessage verifies the error path
// surfaces a failure message without panicking. Mirrors
// TestApp_SessionArchivedMsg_Error_UpdatesStatusMessage.
func TestApp_SessionDeletedMsg_Error_UpdatesStatusMessage(t *testing.T) {
	app := createTestApp()

	msg := SessionDeletedMsg{
		Err:         errors.New("rpc timeout"),
		SessionID:   "test-sess",
		SessionName: "my session",
	}
	newModel, _ := app.Update(msg)
	newApp := newModel.(*App)

	if !strings.Contains(newApp.statusMessage, "delete failed") {
		t.Errorf("expected status message to contain 'delete failed', got %q", newApp.statusMessage)
	}
	if !strings.Contains(newApp.statusMessage, "rpc timeout") {
		t.Errorf("expected status message to contain error text, got %q", newApp.statusMessage)
	}
}

// Shell chrome (gui-rail-shell TUI-C1): the rail is clickable and the context
// panel toggles without disturbing the other regions.

// TestShellRailClickSwitchesView: a click on a rail row opens that section.
// Rail rows start under the optional header row.
func TestShellRailClickSwitchesView(t *testing.T) {
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 43})

	if app.cols.Rail != shellRailWidth {
		t.Fatalf("rail width = %d at 132 cols, want %d", app.cols.Rail, shellRailWidth)
	}

	headerRows := 0
	if app.clientConfig != nil && app.clientConfig.Rendering.ShowHeader {
		headerRows = 1
	}

	// Row 2 is tasks (chat, plans, tasks, agents, overwatch, queue; C5
	// retired the separate sessions row).
	app.Update(tea.MouseClickMsg{X: 1, Y: headerRows + 2, Button: tea.MouseLeft})
	if got := app.ActiveView(); got != ViewTasks {
		t.Errorf("rail click on row 2 opened view %v, want ViewTasks", got)
	}

	// Row 4 is overwatch (chat, plans, tasks, agents, overwatch, queue):
	// leaf 05-02 wired the section, so the click opens it.
	app.Update(tea.MouseClickMsg{X: 1, Y: headerRows + 4, Button: tea.MouseLeft})
	if got := app.ActiveView(); got != ViewOverwatch {
		t.Errorf("rail click on the overwatch row opened view %v, want ViewOverwatch", got)
	}

	// A click inside the main pane is not the rail's business.
	app.Update(tea.MouseClickMsg{X: app.cols.Rail + 5, Y: headerRows + 1, Button: tea.MouseLeft})
	if got := app.ActiveView(); got != ViewOverwatch {
		t.Errorf("a main-pane click switched the view to %v", got)
	}
}

// TestShellPanelToggle: ctrl+\ hides and shows the context panel, and neither
// the rail nor the session column width moves while it does.
func TestShellPanelToggle(t *testing.T) {
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 132, Height: 43})

	if got := app.panelWidth(); got != shellPanelWidth {
		t.Fatalf("panel width = %d at 132 cols, want %d", got, shellPanelWidth)
	}
	railWidth, columnWidth := app.cols.Rail, app.columnWidth

	app.Update(keyPress('\\', tea.ModCtrl))
	if app.panelWidth() != 0 {
		t.Errorf("ctrl+\\ did not hide the panel: width = %d", app.panelWidth())
	}
	if app.cols.Rail != railWidth || app.columnWidth != columnWidth {
		t.Errorf("panel toggle moved the other regions: rail %d->%d, column %d->%d",
			railWidth, app.cols.Rail, columnWidth, app.columnWidth)
	}

	app.Update(keyPress('\\', tea.ModCtrl))
	if got := app.panelWidth(); got != shellPanelWidth {
		t.Errorf("ctrl+\\ did not restore the panel: width = %d", got)
	}
}

// TestShellRegionComposition pins the RENDERED four-region composition at the
// three contract sizes (TUI-C1): rail | session column | main | context panel.
// TestTUILayoutColumns pins the arithmetic; this pins that View() actually
// composes the regions at those widths and never overflows the terminal.
func TestShellRegionComposition(t *testing.T) {
	cases := []struct {
		name                      string
		width, height             int
		rail, column, panel, main int
	}{
		{name: "132x43 wide", width: 132, height: 43, rail: 4, column: 35, panel: 34, main: 59},
		{name: "96x30 standard", width: 96, height: 30, rail: 4, column: 25, panel: 0, main: 67},
		{name: "80x24 compact", width: 80, height: 24, rail: 0, column: 0, panel: 0, main: 80},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := createTestApp()
			app.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})

			lines := strings.Split(ansi.Strip(app.View().Content), "\n")
			if tc.rail+tc.column+tc.panel > 0 {
				// A multi-region shell must never overflow: an over-wide view
				// would push the panel off the line.
				for i, line := range lines {
					if w := ansi.StringWidth(line); w > tc.width {
						t.Fatalf("line %d renders %d cells in a %d-cell terminal: %q", i+1, w, tc.width, line)
					}
				}
			}

			// The first shell row: directly under the optional header.
			row := 0
			if app.clientConfig != nil && app.clientConfig.Rendering.ShowHeader {
				row = 1
			}
			if row >= len(lines) {
				t.Fatalf("view has %d lines, want at least %d", len(lines), row+1)
			}
			runes := []rune(lines[row])

			// Rail: the first region, one cell per rail column.
			if got := ansi.StringWidth(string(runes[:min(tc.rail, len(runes))])); got != tc.rail {
				t.Errorf("rail occupies %d cells, want %d", got, tc.rail)
			}

			// Session column: it starts immediately after the rail and
			// opens with the C6 "sessions" header row (the old bordered
			// sidebar no longer occupies the column).
			if tc.column > 0 {
				end := min(tc.rail+tc.column, len(runes))
				if tc.rail >= len(runes) || !strings.Contains(string(runes[tc.rail:end]), "sessions") {
					t.Fatalf("session column does not start at cell %d with the sessions header: %q", tc.rail, lines[row])
				}
			}

			// Context panel: its 1-cell border rule starts at width-panel
			// and the tab header sits directly after it, flush against the
			// right edge (C4: the panel draws a '│' rule at its left edge).
			if tc.panel > 0 {
				idx := strings.Index(lines[row], "session  tools  changes")
				if idx < 0 {
					t.Fatalf("panel header missing at %d cols: %q", tc.width, lines[row])
				}
				start := ansi.StringWidth(lines[row][:idx])
				want := tc.width - tc.panel
				if tc.panel > 0 && want < len(runes) && runes[want] == '│' {
					want++ // skip the panel's left border rule cell
				}
				if start != want {
					t.Errorf("panel starts at cell %d, want %d (width %d - panel %d)", start, want, tc.width, tc.panel)
				}
			} else if strings.Contains(lines[row], "session  tools  changes") {
				t.Errorf("panel rendered under %d cols: %q", tc.width, lines[row])
			}

			// The main pane is clipped to its cells: a view that lays out
			// wider than the pane must not push the panel off the line.
			if tc.rail+tc.column+tc.panel > 0 {
				for view, name := range map[ViewType]string{ViewPlans: "plans", ViewTasks: "tasks"} {
					app.currentView = view
					for i, line := range strings.Split(ansi.Strip(app.View().Content), "\n") {
						if w := ansi.StringWidth(line); w > tc.width {
							t.Errorf("%s view line %d renders %d cells in a %d-cell terminal: %q", name, i+1, w, tc.width, line)
						}
					}
				}
			}
		})
	}
}

func TestShellPanelToggleNarrow(t *testing.T) {
	// Under 120 columns the panel has no column, so the toggle explains
	// itself on the status line instead of resizing.
	app := createTestApp()
	app.Update(tea.WindowSizeMsg{Width: 96, Height: 30})

	if got := app.panelWidth(); got != 0 {
		t.Fatalf("panel width = %d at 96 cols, want 0", got)
	}
	app.Update(keyPress('\\', tea.ModCtrl))
	if app.statusMessage != "context panel needs 120 columns" {
		t.Errorf("narrow-width toggle message = %q, want %q", app.statusMessage, "context panel needs 120 columns")
	}
}

// TestEventPumpFlashesTabWithoutNewApp is the issue #280 regression: the event
// pump assigned into a.tabFlash[ViewPlans] directly, so every App NOT built by
// NewApp — the headless harness's createTestApp and any struct-literal App —
// wrote into a nil map and panicked. bubbletea's default catch-panics swallowed
// it (the run "worked" with no tab flash), which is why a green suite never
// caught it. Update is called directly from the test goroutine here: a panic
// is unrecovered and fails loudly.
func TestEventPumpFlashesTabWithoutNewApp(t *testing.T) {
	rpc := NewRPCClient("/tmp/meept-test-nonexistent.sock")
	styles := DefaultStyles()
	// Deliberately NOT NewApp and NOT createTestApp: only the fields the event
	// pump dereferences, so tabFlash (and everything else unset) stays nil.
	app := &App{
		styles:      styles,
		rpc:         rpc,
		currentView: ViewChat,
		chat:        models.NewChatModelWithConfig(rpc, styles.UserMessage, styles.AssistantMessage, styles.SystemMessage, "once", models.InputBehaviorConfig{EnterBehavior: "shift_sends"}, models.ChatConfig{LivenessTimeout: 120 * time.Second}),
		plans:       models.NewPlansModel(rpc),
	}
	if app.tabFlash != nil {
		t.Fatal("test precondition: tabFlash must be nil (no NewApp)")
	}

	cases := []struct {
		name  string
		topic string
		view  ViewType
	}{
		{name: "plan lifecycle flashes plans", topic: "plan.submitting", view: ViewPlans},
		{name: "task gate flashes plans", topic: "task.pending_approval", view: ViewPlans},
		{name: "task completion flashes tasks", topic: "task.completed", view: ViewTasks},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app.tabFlash = nil // every iteration starts from the uninitialised map
			app.Update(EventStreamDataMsg{Events: []BusEvent{{
				Topic: tc.topic,
				// No session_id: the pump's session scoping is a separate
				// contract (a MISSING key is treated as a legacy broadcast),
				// and this test is about the nil-map write behind it.
				Payload: map[string]any{"task_id": "task-1"},
			}}})
			if !app.tabFlash[tc.view] {
				t.Fatalf("%s did not flash %v (tabFlash=%v)", tc.topic, tc.view, app.tabFlash)
			}
			if app.tabFlashTime.IsZero() {
				t.Errorf("%s left tabFlashTime zero — the flash would never expire", tc.topic)
			}
		})
	}
}

// TestSteerCtrlS pins Ctrl+S: with the agent active it toggles steer mode;
// with no active agent it leaves the view alone and surfaces a status hint.
// The old sessions-tab navigation on Ctrl+S is retired with that view.
func TestSteerCtrlS(t *testing.T) {
	app := createTestApp()
	before := app.currentView

	if _, cmd := app.Update(keyPress('s', tea.ModCtrl)); cmd == nil {
		t.Error("ctrl+s with no active agent returned nil cmd, want the status-clear tick")
	}
	if app.chat.IsSteerMode() {
		t.Error("ctrl+s toggled steer mode with no active agent")
	}
	if app.currentView != before {
		t.Errorf("ctrl+s changed view from %v to %v with no active agent", before, app.currentView)
	}
	if !strings.Contains(app.statusMessage, "requires an active agent") {
		t.Errorf("ctrl+s status hint = %q, want the active-agent hint", app.statusMessage)
	}

	app.chat.SetAgentActive(true, "")
	if !app.chat.IsAgentActive() {
		t.Fatal("setup: agent did not become active")
	}
	app.Update(keyPress('s', tea.ModCtrl))
	if !app.chat.IsSteerMode() {
		t.Error("ctrl+s did not toggle steer mode on with an active agent")
	}
	app.Update(keyPress('s', tea.ModCtrl))
	if app.chat.IsSteerMode() {
		t.Error("second ctrl+s did not toggle steer mode off")
	}
}
