package models

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tui/types"
)

// MockChatRPCClient implements RPCClient for chat testing.
type MockChatRPCClient struct {
	connected    bool
	ChatResponse string
	ChatError    error
	ChatCalls    []string // Records messages sent

	// ChatWithParts tracking
	ChatWithPartsCalls     []string
	ChatWithPartsPartsList [][]llm.ContentPart
	ChatWithPartsErr       error

	// Upload tracking
	UploadCalls []string
	UploadID    string
	UploadErr   error

	// Steering/follow-up tracking
	SteerCalls     []string
	SteerError     error
	FollowUpCalls  []string
	FollowUpError  error
	QueueStatus    *types.QueueStatusResponse
	QueueStatusErr error

	// SubmitChat tracking (async-turn-migration leaf 04)
	SubmitCalls          []string
	SubmitParts          []int
	SubmitErr            error
	SubmitAccepted       bool
	SubmitNote           string
	SubmitTurnID         string
	SubmitConversationID string
	SubmitSessionID      string
	SubmitSessionIDSent  string
	SubmitPartsList      [][]llm.ContentPart

	// Message persistence tracking
	SavedMessages       map[string][]types.SessionMessage
	GetMessagesResp     *types.SessionMessagesResponse
	GetMessagesErr      error
	UpdatedDescriptions map[string]string

	// Session-naming project resolution tracking (M13)
	GeneratedProjectNames []string        // projectName per GenerateSessionDescription call
	GenerateErr           error           // injected GenerateSessionDescription failure (L16 race pins)
	SessionGetResp        json.RawMessage // session.get payload (nil = empty object)
	ProjectListResp       json.RawMessage // project.list payload (nil = empty object)
	CallErr               error           // generic Call failure injection
}

func NewMockChatRPCClient() *MockChatRPCClient {
	return &MockChatRPCClient{
		connected:           true,
		ChatResponse:        "Hello! How can I help you?",
		ChatCalls:           make([]string, 0),
		SavedMessages:       make(map[string][]types.SessionMessage),
		UpdatedDescriptions: make(map[string]string),
	}
}

func (m *MockChatRPCClient) Chat(_ context.Context, message, _ string) (string, error) {
	m.ChatCalls = append(m.ChatCalls, message)
	if m.ChatError != nil {
		return "", m.ChatError
	}
	if m.ChatResponse != "" {
		return m.ChatResponse, nil
	}
	return "Mock response to: " + message, nil
}

// ChatWithParts records the call and delegates to Chat for response logic.
func (m *MockChatRPCClient) ChatWithParts(_ context.Context, message, _ string, parts []llm.ContentPart) (string, error) {
	m.ChatWithPartsCalls = append(m.ChatWithPartsCalls, message)
	// Copy parts slice so callers can safely inspect the recorded state even
	// after the test's source slice is reused.
	partsCopy := make([]llm.ContentPart, len(parts))
	copy(partsCopy, parts)
	m.ChatWithPartsPartsList = append(m.ChatWithPartsPartsList, partsCopy)
	if m.ChatWithPartsErr != nil {
		return "", m.ChatWithPartsErr
	}
	if m.ChatResponse != "" {
		return m.ChatResponse, nil
	}
	return "Mock response to: " + message, nil
}

// UploadFile records the path and returns the configured UploadID/err.
func (m *MockChatRPCClient) UploadFile(_ context.Context, filePath string) (string, error) {
	m.UploadCalls = append(m.UploadCalls, filePath)
	if m.UploadErr != nil {
		return "", m.UploadErr
	}
	if m.UploadID != "" {
		return m.UploadID, nil
	}
	return "mock-upload-id", nil
}

func (m *MockChatRPCClient) IsConnected() bool {
	return m.connected
}

func (m *MockChatRPCClient) SaveSessionMessages(sessionID string, msgs []types.SessionMessage) error {
	m.SavedMessages[sessionID] = append(m.SavedMessages[sessionID], msgs...)
	return nil
}

func (m *MockChatRPCClient) GetSessionMessages(_ string, _, _ int) (*types.SessionMessagesResponse, error) {
	if m.GetMessagesErr != nil {
		return nil, m.GetMessagesErr
	}
	if m.GetMessagesResp != nil {
		return m.GetMessagesResp, nil
	}
	return &types.SessionMessagesResponse{Messages: nil, Total: 0}, nil
}

func (m *MockChatRPCClient) UpdateSessionDescription(sessionID, description string) error {
	m.UpdatedDescriptions[sessionID] = description
	return nil
}

func (m *MockChatRPCClient) GenerateSessionDescription(sessionID, firstMessage, projectName string) (*types.GenerateDescriptionResult, error) {
	// Record the resolved project name (M13 pin).
	m.GeneratedProjectNames = append(m.GeneratedProjectNames, projectName)
	if m.GenerateErr != nil {
		return nil, m.GenerateErr
	}
	// Simulate LLM-generated description
	desc := "mock: " + firstMessage
	if len(desc) > 30 {
		desc = desc[:30] + "..."
	}
	m.UpdatedDescriptions[sessionID] = desc
	return &types.GenerateDescriptionResult{
		SessionID:   sessionID,
		Description: desc,
		Status:      "generated",
	}, nil
}

func (m *MockChatRPCClient) Steer(message, _ string) error {
	m.SteerCalls = append(m.SteerCalls, message)
	if m.SteerError != nil {
		return m.SteerError
	}
	return nil
}

func (m *MockChatRPCClient) FollowUp(message, _ string) error {
	m.FollowUpCalls = append(m.FollowUpCalls, message)
	if m.FollowUpError != nil {
		return m.FollowUpError
	}
	return nil
}

func (m *MockChatRPCClient) GetQueueStatus(_ string) (*types.QueueStatusResponse, error) {
	if m.QueueStatusErr != nil {
		return nil, m.QueueStatusErr
	}
	return m.QueueStatus, nil
}

// SubmitChat implements the async submit path (async-turn-migration
// leaf 04). Records the call and returns the configured ack or error.
func (m *MockChatRPCClient) SubmitChat(_ context.Context, message, sessionID string, parts []llm.ContentPart) (TurnSubmitAck, error) {
	m.SubmitCalls = append(m.SubmitCalls, message)
	m.SubmitParts = append(m.SubmitParts, len(parts))
	m.SubmitSessionIDSent = sessionID
	partsCopy := make([]llm.ContentPart, len(parts))
	copy(partsCopy, parts)
	m.SubmitPartsList = append(m.SubmitPartsList, partsCopy)
	if m.SubmitErr != nil {
		return TurnSubmitAck{}, m.SubmitErr
	}
	if !m.SubmitAccepted {
		return TurnSubmitAck{Accepted: false, Note: m.SubmitNote}, nil
	}
	return TurnSubmitAck{
		TurnID:         m.SubmitTurnID,
		ConversationID: m.SubmitConversationID,
		SessionID:      m.SubmitSessionID,
		Accepted:       true,
	}, nil
}

// Call implements the RPCClient interface for generic RPC calls.
func (m *MockChatRPCClient) Call(method string, params any) (json.RawMessage, error) {
	if m.CallErr != nil {
		return nil, m.CallErr
	}
	switch method {
	case "session.thread.list":
		return json.RawMessage(`{"threads":[],"count":0}`), nil
	case "session.thread.set_active":
		return json.RawMessage(`{"success":true}`), nil
	case "session.thread.new":
		return json.RawMessage(`{"thread":{"id":"test-thread","topic_label":"test"}}`), nil
	case "session.get":
		if m.SessionGetResp != nil {
			return m.SessionGetResp, nil
		}
		return json.RawMessage(`{}`), nil
	case "project.list":
		if m.ProjectListResp != nil {
			return m.ProjectListResp, nil
		}
		return json.RawMessage(`{}`), nil
	default:
		return json.RawMessage(`{}`), nil
	}
}

func newTestChatModel() *ChatModel {
	mock := NewMockChatRPCClient()
	userStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#F59E0B"))
	assistantStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#E5E7EB"))
	systemStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#6B7280"))
	return NewChatModelWithConfig(mock, userStyle, assistantStyle, systemStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
}

func TestChatModel_NewChatModelWithConfig(t *testing.T) {
	model := newTestChatModel()

	if model == nil {
		t.Fatal("expected non-nil chat model")
	}
	if model.conversationID == "" {
		t.Error("expected conversation ID to be generated")
	}
	if model.focused != FocusInput {
		t.Error("expected initial focus on input")
	}
	if model.selectedMsgIdx != -1 {
		t.Error("expected no message selected initially")
	}
	if model.pendingMsgIdx != -1 {
		t.Error("expected no pending message initially")
	}
	if model.sessionMessages == nil {
		t.Error("expected sessionMessages map to be initialized")
	}
	if model.history == nil {
		t.Error("expected history to be initialized")
	}
	if model.dirtyMessages == nil {
		t.Error("expected dirtyMessages map to be initialized")
	}
}

func TestChatModel_Init(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	cmd := model.Init()

	if cmd == nil {
		t.Error("expected Init to return a command")
	}

	if len(model.messages) != 1 {
		t.Errorf("expected 1 welcome message, got %d", len(model.messages))
	}
	if model.messages[0].Role != "system" {
		t.Errorf("expected system message, got %s", model.messages[0].Role)
	}
}

func TestChatModel_SetSize(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(100, 40)

	if model.width != 100 {
		t.Errorf("expected width 100, got %d", model.width)
	}
	if model.height != 40 {
		t.Errorf("expected height 40, got %d", model.height)
	}
}

func TestChatModel_SendMessage(t *testing.T) {
	mock := NewMockChatRPCClient()
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.Init()

	// Set a session so history tracking works
	session := &types.Session{ID: "sess-1", Name: "Test", ConversationID: "conv-1"}
	model.SetSession(session)

	// Type a message
	model.textarea.SetValue("Hello world")

	// Press enter to send
	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	cmd := model.Update(msg)

	// Check user message was added
	found := false
	for _, m := range model.messages {
		if m.Role == "user" && m.Content == "Hello world" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected user message to be added")
	}

	// Check pending message exists
	hasPending := false
	for _, m := range model.messages {
		if m.Role == "pending" {
			hasPending = true
			break
		}
	}
	if !hasPending {
		t.Error("expected pending message while loading")
	}

	// Check loading state
	if !model.loading {
		t.Error("expected loading state to be true")
	}

	// Check command was returned
	if cmd == nil {
		t.Error("expected command to be returned for async chat")
	}

	// Check textarea was cleared
	if model.textarea.Value() != "" {
		t.Error("expected textarea to be cleared after send")
	}

	// Check dirty messages were tracked
	if len(model.dirtyMessages["sess-1"]) != 1 {
		t.Errorf("expected 1 dirty message, got %d", len(model.dirtyMessages["sess-1"]))
	}
}

func TestChatModel_SendEmptyMessage(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	initialCount := len(model.messages)

	// Try to send empty message
	model.textarea.SetValue("")
	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	model.Update(msg)

	if len(model.messages) != initialCount {
		t.Error("expected no message to be added for empty input")
	}
}

func TestChatModel_SendWhileLoading(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.loading = true
	initialCount := len(model.messages)

	model.textarea.SetValue("test message")
	msg := tea.KeyPressMsg{Code: tea.KeyEnter}
	model.Update(msg)

	// During loading, messages are queued as follow-ups rather than blocked.
	// The UI should show a system message acknowledging the queue.
	if len(model.messages) <= initialCount {
		t.Error("expected a system message to be added while loading (follow-up queued)")
	}
}

func TestChatModel_ReceiveResponse(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.sessionID = "sess-1"
	model.loading = true
	model.pendingMsgIdx = len(model.messages)
	model.messages = append(model.messages, ChatMessage{
		Role:    "pending",
		Content: "sending...",
	})

	// Receive response
	responseMsg := ChatResponseMsg{Reply: "This is the response", Err: nil}
	model.Update(responseMsg)

	if model.loading {
		t.Error("expected loading to be false after response")
	}
	if model.pendingMsgIdx != -1 {
		t.Error("expected pending message index to be reset")
	}

	// Check assistant message was added
	found := false
	for _, m := range model.messages {
		if m.Role == "assistant" && m.Content == "This is the response" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected assistant message to be added")
	}

	// Check pending message was removed
	for _, m := range model.messages {
		if m.Role == "pending" {
			t.Error("expected pending message to be removed")
		}
	}
}

func TestChatModel_ReceiveError(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.loading = true
	model.pendingMsgIdx = len(model.messages)
	model.messages = append(model.messages, ChatMessage{
		Role:    "pending",
		Content: "sending...",
	})

	// Receive error
	responseMsg := ChatResponseMsg{Err: errors.New("connection failed")}
	model.Update(responseMsg)

	// Check error message was added (RoleError - the leaf 08 error
	// styling surface; distinct from ordinary system notices)
	found := false
	for _, m := range model.messages {
		if m.Role == RoleError && strings.Contains(m.Content, "connection failed") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected error message to be added")
	}
}

func TestChatModel_ClearChat(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.addMessage("user", "test message")
	model.addMessage("assistant", "test response")
	originalConvID := model.conversationID

	// Press Ctrl+L to clear
	msg := tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl}
	model.Update(msg)

	if len(model.messages) != 0 {
		t.Errorf("expected messages to be cleared, got %d", len(model.messages))
	}
	if model.conversationID == originalConvID {
		t.Error("expected new conversation ID after clear")
	}
}

func TestChatModel_FocusCycling(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Initial focus should be input
	if model.focused != FocusInput {
		t.Error("expected initial focus on input")
	}

	// Tab to viewport
	msg := tea.KeyPressMsg{Code: tea.KeyTab}
	model.Update(msg)
	if model.focused != FocusViewport {
		t.Error("expected focus on viewport after tab")
	}

	// Tab again should signal sidebar focus
	toSidebar := model.CycleFocus()
	if !toSidebar {
		t.Error("expected CycleFocus to return true when cycling from viewport")
	}
}

func TestChatModel_SetFocus(t *testing.T) {
	model := newTestChatModel()

	model.SetFocus(FocusViewport)
	if model.focused != FocusViewport {
		t.Error("expected focus on viewport")
	}
	if !model.viewportActive {
		t.Error("expected viewport to be active")
	}

	model.SetFocus(FocusInput)
	if model.focused != FocusInput {
		t.Error("expected focus on input")
	}
	if model.viewportActive {
		t.Error("expected viewport to be inactive")
	}
}

func TestChatModel_InputHistory_PerSession(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()

	// Set session 1
	session1 := &types.Session{ID: "sess-1", Name: "Session 1", ConversationID: "conv-1"}
	model.SetSession(session1)

	// Add to history in session 1
	model.addToHistory("first message")
	model.addToHistory("second message")

	history1 := model.history.GetEntries("sess-1")
	if len(history1) != 2 {
		t.Errorf("expected 2 history items in sess-1, got %d", len(history1))
	}

	// Switch to session 2
	session2 := &types.Session{ID: "sess-2", Name: "Session 2", ConversationID: "conv-2"}
	model.SetSession(session2)

	// Add to history in session 2
	model.addToHistory("session 2 message")

	history2 := model.history.GetEntries("sess-2")
	if len(history2) != 1 {
		t.Errorf("expected 1 history item in sess-2, got %d", len(history2))
	}

	// Verify session 1 history is preserved
	history1 = model.history.GetEntries("sess-1")
	if len(history1) != 2 {
		t.Errorf("expected session 1 history to be preserved, got %d items", len(history1))
	}

	// Navigate history in session 2
	model.navigateHistory(-1)
	if model.historyIdx != 0 {
		t.Errorf("expected historyIdx 0, got %d", model.historyIdx)
	}
	if model.textarea.Value() != "session 2 message" {
		t.Errorf("expected 'session 2 message', got '%s'", model.textarea.Value())
	}

	// Switch back to session 1 and navigate
	model.SetSession(session1)
	model.navigateHistory(-1)
	if model.textarea.Value() != "second message" {
		t.Errorf("expected 'second message', got '%s'", model.textarea.Value())
	}
}

func TestChatModel_InputHistoryDuplicates(t *testing.T) {
	model := newTestChatModel()
	model.sessionID = "sess-1"

	model.addToHistory("same message")
	model.addToHistory("same message")

	if len(model.history.GetEntries("sess-1")) != 1 {
		t.Errorf("expected 1 history item (no duplicates), got %d", len(model.history.GetEntries("sess-1")))
	}
}

func TestChatModel_InputHistoryEmpty(t *testing.T) {
	model := newTestChatModel()
	model.sessionID = "sess-1"

	model.addToHistory("")

	if len(model.history.GetEntries("sess-1")) != 0 {
		t.Error("expected empty string not to be added to history")
	}
}

func TestChatModel_MessageStates(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	msg := ChatMessage{
		Role:    "assistant",
		Content: strings.Repeat("line\n", 20),
		State:   MessageCollapsed,
	}
	model.messages = append(model.messages, msg)

	content := model.getMessageContent(model.messages[0])
	if !strings.Contains(content, "lines hidden") {
		t.Error("expected collapsed indicator in content")
	}
}

func TestChatModel_View(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()

	view := model.View()

	// Should contain the viewport and textarea areas
	if view == "" {
		t.Error("expected non-empty view")
	}

	// Should render without error
	if len(view) < 10 {
		t.Error("expected view to contain rendered content")
	}
}

func TestChatModel_ViewWithDescription(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.sessionDescription = "Test Description"

	// Verify description is stored correctly
	if model.sessionDescription != "Test Description" {
		t.Error("expected session description to be set")
	}

	// View should render without error
	view := model.View()
	if view == "" {
		t.Error("expected non-empty view")
	}
}

func TestChatModel_ExpandMessage(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.addMessage("assistant", strings.Repeat("long message\n", 20))
	model.SetFocus(FocusViewport)
	model.selectedMsgIdx = 1

	// Expand message via 'e' key in viewport
	msg := tea.KeyPressMsg{Code: 'e', Text: "e"}
	model.Update(msg)

	if model.messages[1].State != MessageExpanded {
		t.Error("expected message to be expanded")
	}
}

func TestChatModel_CopySelectedMessage(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.addMessage("user", "copy this text")
	model.SetFocus(FocusViewport)
	model.selectedMsgIdx = 1

	// Press 'c' to copy
	msg := tea.KeyPressMsg{Code: 'c', Text: "c"}
	cmd := model.Update(msg)

	if cmd == nil {
		t.Error("expected copy command to be returned")
	}
	if model.selectedMsgIdx != -1 {
		t.Error("expected message to be deselected after copy")
	}
}

func TestChatModel_MessageSelection(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.addMessage("user", "msg1")
	model.addMessage("assistant", "msg2")
	model.SetFocus(FocusViewport)

	// Select first message with down
	model.selectNextMessage()
	if model.selectedMsgIdx != 0 {
		t.Errorf("expected selectedMsgIdx 0, got %d", model.selectedMsgIdx)
	}

	// Move to next
	model.selectNextMessage()
	if model.selectedMsgIdx != 1 {
		t.Errorf("expected selectedMsgIdx 1, got %d", model.selectedMsgIdx)
	}

	// Move to next (includes the welcome message at 0, user at 1, assistant at 2)
	model.selectNextMessage()
	if model.selectedMsgIdx != 2 {
		t.Errorf("expected selectedMsgIdx 2, got %d", model.selectedMsgIdx)
	}

	// Move back up
	model.selectPreviousMessage()
	if model.selectedMsgIdx != 1 {
		t.Errorf("expected selectedMsgIdx 1, got %d", model.selectedMsgIdx)
	}
}

func TestChatModel_Reset(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.addMessage("user", "test")
	model.textarea.SetValue("unsent text")
	model.selectedMsgIdx = 1
	model.sessionDescription = "test desc"
	originalConvID := model.conversationID

	model.Reset()

	if len(model.messages) != 0 {
		t.Error("expected messages to be cleared")
	}
	if model.textarea.Value() != "" {
		t.Error("expected textarea to be cleared")
	}
	if model.selectedMsgIdx != -1 {
		t.Error("expected selection to be cleared")
	}
	if model.conversationID == originalConvID {
		t.Error("expected new conversation ID")
	}
	if model.sessionDescription != "" {
		t.Error("expected session description to be cleared")
	}
}

func TestChatModel_ViewportNavigation(_ *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.SetFocus(FocusViewport)

	// Test up/down navigation (now selects messages)
	upMsg := tea.KeyPressMsg{Code: tea.KeyUp}
	model.Update(upMsg)

	downMsg := tea.KeyPressMsg{Code: tea.KeyDown}
	model.Update(downMsg)

	// Test page up/down
	pgUpMsg := tea.KeyPressMsg{Code: tea.KeyPgUp}
	model.Update(pgUpMsg)

	pgDownMsg := tea.KeyPressMsg{Code: tea.KeyPgDown}
	model.Update(pgDownMsg)

	// No assertions needed - just checking no panics
}

func TestChatModel_HandleEscape_DeselectsMessage(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.Init()
	model.addMessage("user", "test")
	model.selectedMsgIdx = 1

	model.HandleEscape()

	if model.selectedMsgIdx != -1 {
		t.Error("expected selection to be cleared")
	}
}

func TestChatModel_HandleEscape_ResetsHistory(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.history.Add("sess-1", "old message")
	model.savedInput = "current input"
	model.historyIdx = 0
	model.textarea.SetValue("old message")

	model.HandleEscape()

	if model.historyIdx != -1 {
		t.Error("expected history index to be reset")
	}
	if model.textarea.Value() != "current input" {
		t.Error("expected textarea to restore saved input")
	}
}

func TestChatModel_HandleEscape_FocusesInput(t *testing.T) {
	model := newTestChatModel()
	model.SetFocus(FocusViewport)

	model.HandleEscape()

	if model.focused != FocusInput {
		t.Error("expected focus to return to input")
	}
}

func TestChatModel_HandleEscape_ClearsInput(t *testing.T) {
	model := newTestChatModel()
	model.SetFocus(FocusInput)
	model.textarea.SetValue("some text")

	model.HandleEscape()

	if model.textarea.Value() != "" {
		t.Error("expected input to be cleared")
	}
}

func TestChatModel_SessionPersistence(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Set session 1 and add messages
	session1 := &types.Session{ID: "sess-1", Name: "Session 1", ConversationID: "conv-1"}
	model.SetSession(session1)
	model.addMessage("user", "hello from session 1")
	model.addMessage("assistant", "reply in session 1")

	// Switch to session 2
	session2 := &types.Session{ID: "sess-2", Name: "Session 2", ConversationID: "conv-2"}
	model.SetSession(session2)

	// Session 2 should start empty
	if len(model.messages) != 0 {
		t.Errorf("expected 0 messages in new session, got %d", len(model.messages))
	}

	// Add messages to session 2
	model.addMessage("user", "hello from session 2")

	// Switch back to session 1
	model.SetSession(session1)

	// Session 1 messages should be restored
	if len(model.messages) != 2 {
		t.Errorf("expected 2 messages restored for session 1, got %d", len(model.messages))
	}
	if model.messages[0].Content != "hello from session 1" {
		t.Error("expected first message to be 'hello from session 1'")
	}

	// Switch back to session 2
	model.SetSession(session2)

	// Session 2 messages should be restored
	if len(model.messages) != 1 {
		t.Errorf("expected 1 message restored for session 2, got %d", len(model.messages))
	}
	if model.messages[0].Content != "hello from session 2" {
		t.Error("expected message to be 'hello from session 2'")
	}
}

func TestChatModel_IsInputFocused(t *testing.T) {
	model := newTestChatModel()

	model.SetFocus(FocusInput)
	if !model.IsInputFocused() {
		t.Error("expected IsInputFocused true when focused on input")
	}

	model.SetFocus(FocusViewport)
	if model.IsInputFocused() {
		t.Error("expected IsInputFocused false when focused on viewport")
	}
}

func TestChatModel_IsFocused(t *testing.T) {
	model := newTestChatModel()

	model.focused = FocusInput
	if !model.IsFocused() {
		t.Error("expected IsFocused true for FocusInput")
	}

	model.focused = FocusViewport
	if !model.IsFocused() {
		t.Error("expected IsFocused true for FocusViewport")
	}

	model.focused = FocusSidebar
	if model.IsFocused() {
		t.Error("expected IsFocused false for FocusSidebar")
	}
}

func TestChatModel_FormatMessage(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		width    int
		expected int // expected number of lines
	}{
		{"short message", "hello", 80, 1},
		{"long message", strings.Repeat("word ", 50), 40, 7}, // ~6-7 lines
		{"with newlines", "line1\nline2\nline3", 80, 3},
		{"zero width", "test", 0, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatMessage(tt.text, tt.width)
			lines := strings.Count(result, "\n") + 1
			// Allow some variance due to word wrapping
			if lines < tt.expected-1 || lines > tt.expected+1 {
				t.Errorf("expected ~%d lines, got %d", tt.expected, lines)
			}
		})
	}
}

func TestChatModel_ExtractDescription(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello how are you doing today", "Hello how are you doing today"},
		{"This is a very long sentence with many words that should be truncated", "This is a very long sentence with..."},
		{"Short", "Short"},
		{"One two three", "One two three"},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := extractDescription(tt.input)
			if result != tt.expected {
				t.Errorf("extractDescription(%q) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestChatModel_AutoDescription(t *testing.T) {
	mock := NewMockChatRPCClient()
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"

	// Add first user message
	model.addMessage("user", "What is the weather like today")
	model.loading = true
	model.pendingMsgIdx = len(model.messages)
	model.messages = append(model.messages, ChatMessage{Role: "pending", Content: "sending..."})

	// Receive first response - should trigger auto-description
	responseMsg := ChatResponseMsg{Reply: "The weather is sunny!", Err: nil}
	cmd := model.Update(responseMsg)

	// Description starts as "summarizing..." while async call is in progress
	if model.sessionDescription != "summarizing..." {
		t.Errorf("expected 'summarizing...' during async generation, got %q", model.sessionDescription)
	}
	if cmd == nil {
		t.Error("expected command batch (flush + description)")
	}

	// Simulate the async command completing and returning the description message
	// In a real scenario, tea would execute the command and deliver the message
	updateMsg := SessionDescriptionUpdatedMsg{SessionID: "sess-1", Description: "mock: What is the weather like..."}
	model.Update(updateMsg)

	if !strings.Contains(model.sessionDescription, "What is the weather") {
		t.Errorf("expected description from first message after update, got %q", model.sessionDescription)
	}
}

func TestChatModel_NoAutoDescriptionOnSecondExchange(t *testing.T) {
	mock := NewMockChatRPCClient()
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.sessionDescription = "Already set"

	// Add two exchanges
	model.addMessage("user", "First message")
	model.addMessage("assistant", "First response")
	model.addMessage("user", "Second message")
	model.loading = true
	model.pendingMsgIdx = len(model.messages)
	model.messages = append(model.messages, ChatMessage{Role: "pending", Content: "sending..."})

	responseMsg := ChatResponseMsg{Reply: "Second response", Err: nil}
	model.Update(responseMsg)

	// Description should remain unchanged
	if model.sessionDescription != "Already set" {
		t.Error("expected description not to change on subsequent exchanges")
	}
}

func TestChatModel_FlushMessages(t *testing.T) {
	mock := NewMockChatRPCClient()
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"

	// Track some dirty messages
	model.trackDirtyMessage("user", "hello")
	model.trackDirtyMessage("assistant", "hi there")

	if len(model.dirtyMessages["sess-1"]) != 2 {
		t.Errorf("expected 2 dirty messages, got %d", len(model.dirtyMessages["sess-1"]))
	}

	// Flush
	cmd := model.flushMessages()
	if cmd == nil {
		t.Error("expected flush command")
	}

	// After calling flushMessages, dirty buffer should be cleared
	if len(model.dirtyMessages["sess-1"]) != 0 {
		t.Errorf("expected dirty messages to be cleared, got %d", len(model.dirtyMessages["sess-1"]))
	}

	// Execute the command
	msg := cmd()
	result, ok := msg.(FlushResultMsg)
	if !ok {
		t.Fatalf("expected FlushResultMsg, got %T", msg)
	}
	if result.Err != nil {
		t.Errorf("expected no error, got %v", result.Err)
	}

	// Check mock received the messages
	if len(mock.SavedMessages["sess-1"]) != 2 {
		t.Errorf("expected 2 saved messages, got %d", len(mock.SavedMessages["sess-1"]))
	}
}

func TestChatModel_SessionLoadFromServer(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Populate server response in mock
	mock := model.rpc.(*MockChatRPCClient)
	mock.GetMessagesResp = &types.SessionMessagesResponse{
		Messages: []types.SessionMessage{
			{ID: 1, SessionID: "sess-1", Role: "user", Content: "saved user msg", Timestamp: "2026-01-01T00:00:00Z"},
			{ID: 2, SessionID: "sess-1", Role: "assistant", Content: "saved assistant msg", Timestamp: "2026-01-01T00:01:00Z"},
		},
		Total: 2,
	}

	// Switch to session - should trigger server load
	session := &types.Session{ID: "sess-1", Name: "Test", ConversationID: "conv-1"}
	cmd := model.SetSession(session)

	if cmd == nil {
		t.Fatal("expected command to load messages from server")
	}

	// Execute the command
	msg := cmd()
	loadedMsg, ok := msg.(SessionMessagesLoadedMsg)
	if !ok {
		t.Fatalf("expected SessionMessagesLoadedMsg, got %T", msg)
	}

	if loadedMsg.Err != nil {
		t.Fatalf("expected no error, got %v", loadedMsg.Err)
	}
	if len(loadedMsg.Messages) != 2 {
		t.Errorf("expected 2 messages, got %d", len(loadedMsg.Messages))
	}

	// Feed the loaded message back to the model
	model.Update(loadedMsg)

	// Check messages were loaded
	if len(model.messages) != 2 {
		t.Errorf("expected 2 messages after load, got %d", len(model.messages))
	}
	if model.messages[0].Content != "saved user msg" {
		t.Error("expected first message to be 'saved user msg'")
	}

	// Check history was populated
	if len(model.history.GetEntries("sess-1")) != 1 {
		t.Errorf("expected 1 history entry from loaded user message, got %d", len(model.history.GetEntries("sess-1")))
	}
}

func TestChatModel_SessionDescription(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Default: no description
	if model.sessionDescription != "" {
		t.Error("expected empty description initially")
	}

	// With description
	model.sessionDescription = "My Chat Topic"
	if model.sessionDescription != "My Chat Topic" {
		t.Error("expected description to be set")
	}

	// View should still render
	view := model.View()
	if view == "" {
		t.Error("expected non-empty view")
	}
}

// Note: teatest integration tests for sub-models are skipped because they don't
// implement the full tea.Model interface (missing quit command handling).
// The App-level teatest tests provide full integration testing.
// Sub-models are thoroughly tested via unit tests above.

func TestProgressUpdateMsg_ChatVisible(t *testing.T) {
	msg := ProgressUpdateMsg{
		ChatVisible: true,
		Stage:       "test progress",
	}

	if !msg.IsChatVisible() {
		t.Error("expected ChatVisible to be true")
	}

	msg.ChatVisible = false
	if msg.IsChatVisible() {
		t.Error("expected ChatVisible to be false")
	}
}

// --- Steering / Follow-Up Queue tests ---

func TestChatModel_AgentLifecycle_StartSetsActive(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	msg := AgentLifecycleMsg{Active: true, ConversationID: model.conversationID}
	model.Update(msg)

	if !model.agentActive {
		t.Error("expected agentActive to be true after AgentLifecycleMsg{Active: true}")
	}
}

// H8 (bughunt 2026-10-05): a background agent in session A must NOT arm
// session B's chat model. The lifecycle payload carries the loop's
// THREAD-SCOPED conversation id ("<session conv>-thread-<topic>-<n>"); the
// stable key is the session-conversation PREFIX, so the thread-scoped form of
// THIS session matches (the ctrl+s-steer fix) while another session's id is
// rejected (the steer-bleed fix).
func TestChatModel_AgentLifecycle_ThreadScopedOwnSessionStartsActive(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	threadScoped := model.conversationID + "-thread-code-1"
	msg := AgentLifecycleMsg{Active: true, ConversationID: threadScoped}
	model.Update(msg)

	if !model.agentActive {
		t.Error("expected agentActive=true for a thread-scoped id of THIS session (ctrl+s steering must stay reachable)")
	}
}

func TestChatModel_AgentLifecycle_ForeignSessionDoesNotStartActive(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	msg := AgentLifecycleMsg{Active: true, ConversationID: "conv-other-session-thread-code-1"}
	model.Update(msg)

	if model.agentActive {
		t.Error("expected agentActive=false for ANOTHER session's loop (steer-bleed must stay blocked)")
	}
}

func TestChatModel_AgentLifecycle_ForeignSessionEndDoesNotClearOwnActive(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	own := AgentLifecycleMsg{Active: true, ConversationID: model.conversationID}
	model.Update(own)
	if !model.agentActive {
		t.Fatal("setup: own-session start did not arm agentActive")
	}

	foreignEnd := AgentLifecycleMsg{Active: false, ConversationID: "conv-other-session"}
	model.Update(foreignEnd)
	if !model.agentActive {
		t.Error("another session's loop END must not clear THIS session's agentActive")
	}
}

func TestChatModel_AgentLifecycle_EndClearsState(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Start agent
	model.Update(AgentLifecycleMsg{Active: true, ConversationID: model.conversationID})
	if !model.agentActive {
		t.Fatal("expected agentActive to be true after start")
	}

	// Set queue status
	model.queueStatus = &types.QueueStatusResponse{
		SteeringDepth: 2,
		FollowUpDepth: 3,
	}

	// End agent
	model.Update(AgentLifecycleMsg{Active: false, ConversationID: model.conversationID})

	if model.agentActive {
		t.Error("expected agentActive to be false after AgentLifecycleMsg{Active: false}")
	}
	if model.steerMode {
		t.Error("expected steerMode to be false after agent end")
	}
	if model.queueStatus != nil {
		t.Error("expected queueStatus to be nil after agent end")
	}
}

func TestChatModel_AgentLifecycle_EndClearsSteerMode(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Start agent and enable steer mode
	model.Update(AgentLifecycleMsg{Active: true, ConversationID: model.conversationID})
	model.steerMode = true

	if !model.steerMode {
		t.Fatal("expected steerMode to be true before agent end")
	}

	// End agent should clear steer mode
	model.Update(AgentLifecycleMsg{Active: false, ConversationID: model.conversationID})

	if model.steerMode {
		t.Error("expected steerMode to be false after agent end")
	}
}

func TestChatModel_ToggleSteerMode(t *testing.T) {
	model := newTestChatModel()

	if model.steerMode {
		t.Error("expected steerMode to be false initially")
	}

	// Toggle on
	result := model.ToggleSteerMode()
	if !result {
		t.Error("expected ToggleSteerMode to return true")
	}
	if !model.steerMode {
		t.Error("expected steerMode to be true after toggle")
	}

	// Toggle off
	result = model.ToggleSteerMode()
	if result {
		t.Error("expected ToggleSteerMode to return false")
	}
	if model.steerMode {
		t.Error("expected steerMode to be false after second toggle")
	}
}

func TestChatModel_SetSteerMode(t *testing.T) {
	model := newTestChatModel()

	model.SetSteerMode(true)
	if !model.steerMode {
		t.Error("expected steerMode to be true after SetSteerMode(true)")
	}

	model.SetSteerMode(false)
	if model.steerMode {
		t.Error("expected steerMode to be false after SetSteerMode(false)")
	}
}

func TestChatModel_SendMessage_AgentActive_FollowUp(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Simulate agent active
	model.agentActive = true
	model.steerMode = false

	model.textarea.SetValue("follow-up question")
	cmd := model.doSendMessage()
	if cmd == nil {
		t.Fatal("expected command to be returned for follow-up")
	}

	// Execute the command to trigger the RPC call
	msg := cmd()
	result, ok := msg.(FollowUpResultMsg)
	if !ok {
		t.Fatalf("expected FollowUpResultMsg, got %T", msg)
	}
	if result.Err != nil {
		t.Fatalf("expected no error, got %v", result.Err)
	}

	// Check system message about follow-up queuing
	found := false
	for _, m := range model.messages {
		if m.Role == "system" && strings.Contains(m.Content, "follow-up") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected system message about follow-up queuing")
	}
}

func TestChatModel_SendMessage_AgentActive_SteerMode(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Simulate agent active with steer mode
	model.agentActive = true
	model.steerMode = true

	model.textarea.SetValue("steer direction")
	cmd := model.doSendMessage()
	if cmd == nil {
		t.Fatal("expected command to be returned for steer")
	}

	// steerMode should be reset after sending
	if model.steerMode {
		t.Error("expected steerMode to be reset to false after sending steer")
	}

	// Execute the command
	msg := cmd()
	result, ok := msg.(SteeringResultMsg)
	if !ok {
		t.Fatalf("expected SteeringResultMsg, got %T", msg)
	}
	if result.Err != nil {
		t.Fatalf("expected no error, got %v", result.Err)
	}

	// Check user message includes steering prefix
	found := false
	for _, m := range model.messages {
		if m.Role == "user" && strings.Contains(m.Content, "[steering]") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected user message with [steering] prefix")
	}
}

func TestChatModel_SendMessage_AgentInactive_Normal(t *testing.T) {
	mock := NewMockChatRPCClient()
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)

	// Agent is idle
	model.agentActive = false

	model.textarea.SetValue("normal message")
	cmd := model.doSendMessage()
	if cmd == nil {
		t.Fatal("expected command to be returned for normal send")
	}

	// Check user message was added (no steering prefix)
	found := false
	for _, m := range model.messages {
		if m.Role == "user" && m.Content == "normal message" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected user message without steering prefix")
	}

	// Should be in loading state
	if !model.loading {
		t.Error("expected loading to be true for normal send")
	}
}

func TestChatModel_RenderQueueIndicator_AgentActive(t *testing.T) {
	model := newTestChatModel()
	model.agentActive = true

	indicator := model.renderQueueIndicator()
	if indicator == "" {
		t.Error("expected non-empty indicator when agent is active")
	}
	if !strings.Contains(indicator, "agent active") {
		t.Error("expected indicator to contain 'agent active'")
	}
}

func TestChatModel_RenderQueueIndicator_SteerMode(t *testing.T) {
	model := newTestChatModel()
	model.steerMode = true

	indicator := model.renderQueueIndicator()
	if indicator == "" {
		t.Error("expected non-empty indicator when steer mode is on")
	}
	if !strings.Contains(indicator, "steer mode") {
		t.Error("expected indicator to contain 'steer mode'")
	}
}

func TestChatModel_RenderQueueIndicator_QueueDepth(t *testing.T) {
	model := newTestChatModel()
	model.queueStatus = &types.QueueStatusResponse{
		SteeringDepth: 2,
		FollowUpDepth: 5,
	}

	indicator := model.renderQueueIndicator()
	if indicator == "" {
		t.Error("expected non-empty indicator when queue has items")
	}
	if !strings.Contains(indicator, "steer: 2") {
		t.Error("expected indicator to contain 'steer: 2'")
	}
	if !strings.Contains(indicator, "follow-up: 5") {
		t.Error("expected indicator to contain 'follow-up: 5'")
	}
}

func TestChatModel_RenderQueueIndicator_Empty(t *testing.T) {
	model := newTestChatModel()

	indicator := model.renderQueueIndicator()
	if indicator != "" {
		t.Errorf("expected empty indicator when nothing to show, got %q", indicator)
	}
}

func TestChatModel_SteeringInjectedMsg(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	model.Update(SteeringInjectedMsg{})

	found := false
	for _, m := range model.messages {
		if m.Role == "system" && strings.Contains(m.Content, "steering message injected") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected system message about steering injection")
	}
}

func TestChatModel_FollowUpInjectedMsg(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	model.Update(FollowUpInjectedMsg{})

	found := false
	for _, m := range model.messages {
		if m.Role == "system" && strings.Contains(m.Content, "follow-up message injected") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected system message about follow-up injection")
	}
}

func TestChatModel_FollowUpRestoredMsg(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	model.Update(FollowUpRestoredMsg{Count: 3})

	found := false
	for _, m := range model.messages {
		if m.Role == "system" && strings.Contains(m.Content, "restored 3 pending follow-up") {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected system message about restored follow-ups")
	}
}

func TestChatModel_HasQueueItems(t *testing.T) {
	model := newTestChatModel()

	// nil queue status
	if model.hasQueueItems() {
		t.Error("expected hasQueueItems to be false when queueStatus is nil")
	}

	// Empty queue
	model.queueStatus = &types.QueueStatusResponse{}
	if model.hasQueueItems() {
		t.Error("expected hasQueueItems to be false when queue depths are zero")
	}

	// Only steering items
	model.queueStatus = &types.QueueStatusResponse{SteeringDepth: 1}
	if !model.hasQueueItems() {
		t.Error("expected hasQueueItems to be true when steering depth > 0")
	}

	// Only follow-up items
	model.queueStatus = &types.QueueStatusResponse{FollowUpDepth: 1}
	if !model.hasQueueItems() {
		t.Error("expected hasQueueItems to be true when follow-up depth > 0")
	}

	// Both
	model.queueStatus = &types.QueueStatusResponse{SteeringDepth: 2, FollowUpDepth: 3}
	if !model.hasQueueItems() {
		t.Error("expected hasQueueItems to be true when both depths > 0")
	}
}

func TestChatModel_IsAgentActive(t *testing.T) {
	model := newTestChatModel()

	if model.IsAgentActive() {
		t.Error("expected IsAgentActive to be false initially")
	}

	model.agentActive = true
	if !model.IsAgentActive() {
		t.Error("expected IsAgentActive to be true after setting agentActive")
	}
}

func TestChatModel_SetAgentActive(t *testing.T) {
	model := newTestChatModel()
	model.SetSize(80, 24)

	// Set active for matching conversation ID
	model.SetAgentActive(true, model.conversationID)
	if !model.agentActive {
		t.Error("expected agentActive to be true after SetAgentActive(true, ...)")
	}

	// Set inactive
	model.SetAgentActive(false, model.conversationID)
	if model.agentActive {
		t.Error("expected agentActive to be false after SetAgentActive(false, ...)")
	}
	if model.steerMode {
		t.Error("expected steerMode to be cleared on agent end")
	}
	if model.queueStatus != nil {
		t.Error("expected queueStatus to be cleared on agent end")
	}

	// Set active with empty conversation ID (should apply to current)
	model.SetAgentActive(true, "")
	if !model.agentActive {
		t.Error("expected agentActive to be true with empty conversation ID")
	}

	// Set active with non-matching conversation ID (should be ignored)
	model.agentActive = false
	model.SetAgentActive(true, "other-conv-id")
	if model.agentActive {
		t.Error("expected agentActive to remain false for non-matching conversation ID")
	}
}

func TestChatModel_UpdateQueueStatus(t *testing.T) {
	model := newTestChatModel()

	status := &types.QueueStatusResponse{
		SteeringDepth: 1,
		FollowUpDepth: 2,
		IsActive:      true,
		Generation:    42,
	}
	model.UpdateQueueStatus(status)

	if model.queueStatus == nil {
		t.Fatal("expected queueStatus to be set")
	}
	if model.queueStatus.SteeringDepth != 1 {
		t.Errorf("expected SteeringDepth 1, got %d", model.queueStatus.SteeringDepth)
	}
	if model.queueStatus.FollowUpDepth != 2 {
		t.Errorf("expected FollowUpDepth 2, got %d", model.queueStatus.FollowUpDepth)
	}
	if model.queueStatus.Generation != 42 {
		t.Errorf("expected Generation 42, got %d", model.queueStatus.Generation)
	}

	// Can update to nil
	model.UpdateQueueStatus(nil)
	if model.queueStatus != nil {
		t.Error("expected queueStatus to be nil after clearing")
	}
}

// TestChatModel_SendMessage_WithImageAttachment verifies that when the chat
// model carries an image attachment (with UploadID populated), doSendMessage:
//
//   - calls SubmitChat (not the deprecated blocking Chat/ChatWithParts)
//   - passes exactly one image_url ContentPart referencing the upload
//   - leaves the user message body intact (no "[Attached file: ...]" prefix)
func TestChatModel_SendMessage_WithImageAttachment(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.UploadID = "sha256deadbeef"
	mock.SubmitAccepted = true
	mock.SubmitTurnID = "turn-1"
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.agentActive = false
	model.sessionID = "sess-1"

	model.attachments = []attachmentEntry{
		{
			Path:     "/tmp/cat.png",
			UploadID: "sha256deadbeef",
			IsImage:  true,
			Filename: "cat.png",
		},
	}
	model.textarea.SetValue("describe this")
	cmd := model.doSendMessage()
	if cmd == nil {
		t.Fatal("expected command returned for image send")
	}
	// Execute the returned command so the RPC call is actually made.
	// doSendMessage returns a tea.BatchMsg ([submit, progressTick]); find
	// the submitTurnResultMsg within the batch and drain it.
	drainSubmitMsg(t, cmd, mock)

	if len(mock.SubmitCalls) != 1 {
		t.Fatalf("expected 1 SubmitChat call, got %d (Chat calls=%d, ChatWithParts calls=%d)",
			len(mock.SubmitCalls), len(mock.ChatCalls), len(mock.ChatWithPartsCalls))
	}
	if len(mock.ChatCalls) != 0 || len(mock.ChatWithPartsCalls) != 0 {
		t.Errorf("expected no blocking chat calls, got Chat=%d ChatWithParts=%d",
			len(mock.ChatCalls), len(mock.ChatWithPartsCalls))
	}
	if mock.SubmitSessionIDSent != "sess-1" {
		t.Errorf("expected session_id sess-1, got %q", mock.SubmitSessionIDSent)
	}
	if len(mock.SubmitPartsList) != 1 {
		t.Fatalf("expected 1 parts slice recorded, got %d", len(mock.SubmitPartsList))
	}
	parts := mock.SubmitPartsList[0]
	if len(parts) != 2 {
		t.Fatalf("expected 2 parts (image + text), got %d", len(parts))
	}
	if parts[0].Type != "image_url" || parts[0].ImageURL == nil {
		t.Errorf("expected first part image_url, got %+v", parts[0])
	} else if parts[0].ImageURL.URL != "file://sha256deadbeef" {
		t.Errorf("expected file://sha256deadbeef, got %q", parts[0].ImageURL.URL)
	}
	if parts[1].Type != "text" || parts[1].Text != "describe this" {
		t.Errorf("expected second part text 'describe this', got %+v", parts[1])
	}

	// Attachments must be cleared after send.
	if len(model.attachments) != 0 {
		t.Errorf("expected attachments cleared, got %d", len(model.attachments))
	}
}

// drainSubmitMsg executes a doSendMessage command and drains the
// submitTurnResultMsg (and any turnSubmittedMsg) from the returned batch.
func drainSubmitMsg(t *testing.T, cmd tea.Cmd, mock *MockChatRPCClient) {
	t.Helper()
	drain := func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case submitTurnResultMsg:
			model := newTestChatModel()
			model.turns = newTurnRouter(nil)
			model.handleSubmitTurnResult(msg)
		case turnSubmittedMsg:
			// drained
		}
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			drain(c)
		}
	} else if msg != nil {
		drain(func() tea.Msg { return msg })
	}
}

// TestChatModel_SendMessage_WithNonImageAttachment verifies that non-image
// attachments fall back to the legacy "[Attached file: <path>]" text prefix
// and invoke the async SubmitChat path (no blocking chat call).
func TestChatModel_SendMessage_WithNonImageAttachment(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.SubmitAccepted = true
	mock.SubmitTurnID = "turn-1"
	userStyle := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, userStyle, userStyle, userStyle, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.agentActive = false
	model.sessionID = "sess-1"

	model.attachments = []attachmentEntry{
		{
			Path:     "/tmp/notes.txt",
			IsImage:  false,
			Filename: "notes.txt",
		},
	}
	model.textarea.SetValue("summary please")
	cmd := model.doSendMessage()
	if cmd == nil {
		t.Fatal("expected command returned for non-image send")
	}
	// Execute the returned command so the RPC call is actually made.
	// doSendMessage returns a tea.BatchMsg ([submit, progressTick]); drain
	// the submit messages within it, ignoring tick/other messages.
	drainSubmitMsg(t, cmd, mock)

	if len(mock.SubmitCalls) != 1 {
		t.Fatalf("expected 1 SubmitChat call, got %d (Chat calls=%d)",
			len(mock.SubmitCalls), len(mock.ChatCalls))
	}
	if len(mock.ChatCalls) != 0 || len(mock.ChatWithPartsCalls) != 0 {
		t.Errorf("expected no blocking chat calls, got Chat=%d ChatWithParts=%d",
			len(mock.ChatCalls), len(mock.ChatWithPartsCalls))
	}
	if len(mock.SubmitPartsList) != 1 || len(mock.SubmitPartsList[0]) != 0 {
		t.Errorf("expected 0 content parts for non-image attachment, got %+v",
			mock.SubmitPartsList)
	}
	// The message body must carry the "[Attached file: ...]" prefix and the
	// user text (the parts slice is empty — the text travels as `message`).
	if !strings.HasPrefix(mock.SubmitCalls[0], "[Attached file: /tmp/notes.txt]") {
		t.Errorf("expected [Attached file: ...] prefix, got %q", mock.SubmitCalls[0])
	}
	if !strings.Contains(mock.SubmitCalls[0], "summary please") {
		t.Errorf("expected user text preserved, got %q", mock.SubmitCalls[0])
	}
}

// TestChatModel_GetAttachments_ReturnsPaths confirms the public API still
// returns plain path strings even though the internal storage is structured.
func TestChatModel_GetAttachments_ReturnsPaths(t *testing.T) {
	model := newTestChatModel()
	model.attachments = []attachmentEntry{
		{Path: "/tmp/a.png", IsImage: true, Filename: "a.png", UploadID: "id-a"},
		{Path: "/tmp/b.txt", IsImage: false, Filename: "b.txt"},
	}
	paths := model.GetAttachments()
	if len(paths) != 2 || paths[0] != "/tmp/a.png" || paths[1] != "/tmp/b.txt" {
		t.Errorf("unexpected paths: %v", paths)
	}
	model.ClearAttachments()
	if len(model.GetAttachments()) != 0 {
		t.Error("expected attachments cleared")
	}
}

// TestMimeTypeForExt sanity-checks the MIME mapping used by the TUI upload path.
// The mimeTypeForExt helper lives in package tui (rpc.go); this test is
// intentionally placed there. We only exercise the models-side helper here.

// TestIsImageFile verifies image-extension detection for the attachment flow.
func TestIsImageFile(t *testing.T) {
	cases := map[string]bool{
		"/tmp/photo.png": true,
		"/tmp/photo.JPG": true,
		"/tmp/p.jpeg":    true,
		"/tmp/a.gif":     true,
		"/tmp/a.webp":    true,
		"/tmp/notes.txt": false,
		"/tmp/noext":     false,
		"/tmp/README.md": false,
	}
	for path, want := range cases {
		if got := isImageFile(path); got != want {
			t.Errorf("isImageFile(%q) = %v; want %v", path, got, want)
		}
	}
}

// --- ACP harness progress attribution (stage=acp frames) ---

func TestACPAttribution_FormatsAndFallbacks(t *testing.T) {
	cases := []struct {
		name     string
		agent    string
		acpAgent string
		persona  string
		want     string
		wantOK   bool
	}{
		{
			name:  "agent + harness + persona",
			agent: "bob", acpAgent: "hermes", persona: "worker",
			want: "bob/worker (acp: hermes)", wantOK: true,
		},
		{
			name:  "persona empty -> agent name only",
			agent: "bob", acpAgent: "hermes", persona: "",
			want: "bob (acp: hermes)", wantOK: true,
		},
		{
			name:  "lowercase per ui rule",
			agent: "Bob", acpAgent: "Hermes", persona: "Worker",
			want: "bob/worker (acp: hermes)", wantOK: true,
		},
		{
			name:  "no harness id -> not an acp frame",
			agent: "bob", acpAgent: "", persona: "worker",
			want: "", wantOK: false,
		},
		{
			name:  "no agent id -> no label",
			agent: "", acpAgent: "hermes", persona: "",
			want: "", wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := acpAttribution(tc.agent, tc.acpAgent, tc.persona)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v; want %v", ok, tc.wantOK)
			}
			if got != tc.want {
				t.Errorf("acpAttribution(%q,%q,%q) = %q; want %q", tc.agent, tc.acpAgent, tc.persona, got, tc.want)
			}
		})
	}
}

func TestProgressState_Render_ACPFrame(t *testing.T) {
	p := &ProgressState{
		AgentID:     "bob",
		Stage:       "acp",
		ACPAgent:    "hermes",
		Persona:     "worker",
		CurrentTool: "reading the issue",
	}
	got := p.Render()
	want := "🤖 bob/worker (acp: hermes) │ acp │ → reading the issue"
	if got != want {
		t.Errorf("Render() = %q; want %q", got, want)
	}
}

func TestProgressState_Render_PersonaEmptyFallsBackToToday(t *testing.T) {
	// acp frame whose persona is empty still attributes the harness, but a
	// NON-acp frame (no acp_agent) keeps today's plain shape.
	p := &ProgressState{AgentID: "bob", Stage: "thinking..."}
	got := p.Render()
	want := "🤖 bob │ thinking..."
	if got != want {
		t.Errorf("non-acp Render() = %q; want %q", got, want)
	}
}

func TestChatModel_ProgressUpdateMsg_CarriesACPSession(t *testing.T) {
	model := newTestChatModel()
	model.progressState = &ProgressState{Stage: "thinking..."}
	_ = model.Update(ProgressUpdateMsg{
		AgentID:  "bob",
		Stage:    "acp",
		ACPAgent: "hermes",
		Persona:  "worker",
	})
	if model.progressState.ACPAgent != "hermes" || model.progressState.Persona != "worker" {
		t.Fatalf("acp attribution not carried: %+v", model.progressState)
	}
	// A later plain frame leaves the attribution in place (carried),
	// while an acp frame without a harness id drops it.
	_ = model.Update(ProgressUpdateMsg{Stage: "acp"})
	if model.progressState.ACPAgent != "" || model.progressState.Persona != "" {
		t.Errorf("bindingless acp frame should clear stale attribution, got %+v", model.progressState)
	}
}

// M13 pin (GUI parity, project_provider.dart resolveSessionProject):
// session naming resolves the session's OWN bound project —
// project_id exact match first, then project_path vs local_path with one
// trailing separator stripped. Unbound/unresolvable = "" — never the
// globally active project.
func TestResolveSessionProjectName(t *testing.T) {
	projects := json.RawMessage(`{"projects":[
		{"id":"p-other","name":"other-project","local_path":"/work/other"},
		{"id":"p-bound","name":"bound-project","local_path":"/work/bound/"},
		{"id":"p-path","name":"path-project","local_path":"/work/pathproj"},
		{"id":"p-unnamed","name":"","local_path":"/work/unnamed"}
	],"count":4}`)

	tests := []struct {
		name    string
		session string
		want    string
	}{
		{"id match wins over path", `{"id":"s1","project_id":"p-bound","project_path":"/work/pathproj"}`, "bound-project"},
		{"path fallback with trailing slash on session", `{"id":"s1","project_path":"/work/pathproj/"}`, "path-project"},
		{"path fallback with trailing slash on project", `{"id":"s1","project_path":"/work/bound"}`, "bound-project"},
		{"unknown id and unknown path", `{"id":"s1","project_id":"p-gone","project_path":"/work/gone"}`, ""},
		{"unbound session", `{"id":"s1"}`, ""},
		{"unnamed project falls back to id", `{"id":"s1","project_id":"p-unnamed"}`, "p-unnamed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := NewMockChatRPCClient()
			mock.SessionGetResp = json.RawMessage(tc.session)
			mock.ProjectListResp = projects
			if got := resolveSessionProjectName(mock, "s1"); got != tc.want {
				t.Errorf("resolveSessionProjectName = %q, want %q", got, tc.want)
			}
		})
	}
}

// M13 pin: RPC failures degrade to "" (naming still runs without project
// context) instead of failing the description flow.
func TestResolveSessionProjectName_RPCFailureDegrades(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.CallErr = errors.New("daemon unreachable")
	if got := resolveSessionProjectName(mock, "s1"); got != "" {
		t.Errorf("resolveSessionProjectName on RPC failure = %q, want empty", got)
	}
}

// M13 pin: the first-exchange naming flow passes the resolved project
// name through to GenerateSessionDescription (was hardcoded "").
func TestChatModel_DescriptionUsesSessionBoundProject(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.SessionGetResp = json.RawMessage(`{"id":"sess-1","project_id":"p-bound"}`)
	mock.ProjectListResp = json.RawMessage(`{"projects":[{"id":"p-bound","name":"bound-project","local_path":"/work/bound"}],"count":1}`)

	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.addMessage(RoleUser, "fix the build pipeline")
	model.addMessage(RoleAssistant, "on it")

	cmd := model.maybeGenerateDescription()
	if cmd == nil {
		t.Fatal("first exchange produced no description command")
	}
	cmd()
	if len(mock.GeneratedProjectNames) != 1 {
		t.Fatalf("GenerateSessionDescription calls = %d, want 1", len(mock.GeneratedProjectNames))
	}
	if got := mock.GeneratedProjectNames[0]; got != "bound-project" {
		t.Errorf("projectName passed = %q, want the session's bound project %q", got, "bound-project")
	}
}

// M13 pin: an unbound session passes "" — never a globally active project.
func TestChatModel_DescriptionUnboundSessionPassesEmpty(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.SessionGetResp = json.RawMessage(`{"id":"sess-1"}`)
	mock.ProjectListResp = json.RawMessage(`{"projects":[{"id":"p-active","name":"active-project","local_path":"/work/active","status":"active"}],"count":1}`)

	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.addMessage(RoleUser, "hello there")
	model.addMessage(RoleAssistant, "hi")

	cmd := model.maybeGenerateDescription()
	if cmd == nil {
		t.Fatal("first exchange produced no description command")
	}
	cmd()
	if len(mock.GeneratedProjectNames) != 1 || mock.GeneratedProjectNames[0] != "" {
		t.Errorf("projectName passed = %v, want [\"\"] for an unbound session", mock.GeneratedProjectNames)
	}
}

// TestChatModel_AutoDescriptionRenameRace pins L16 (bughunt 2026-11-19
// wave 2): a user rename landing while first-exchange auto-naming is in
// flight must survive the async result. The rename replaces the
// "summarizing..." placeholder, so the stale generated description is
// dropped instead of painted over the user's text.
func TestChatModel_AutoDescriptionRenameRace(t *testing.T) {
	mock := NewMockChatRPCClient()
	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"

	model.addMessage(RoleUser, "What is the weather like today")
	model.addMessage(RoleAssistant, "The weather is sunny!")
	cmd := model.maybeGenerateDescription()
	if cmd == nil {
		t.Fatal("first exchange produced no description command")
	}
	if model.sessionDescription != "summarizing..." {
		t.Fatalf("placeholder not armed: %q", model.sessionDescription)
	}
	gen := model.descriptionGen
	if gen == 0 {
		t.Fatal("generation counter not bumped")
	}

	// User renames while generation is in flight (the app-level rename
	// delivers a generation-0 SessionDescriptionUpdatedMsg).
	model.Update(SessionDescriptionUpdatedMsg{SessionID: "sess-1", Description: "my renamed session"})
	if model.sessionDescription != "my renamed session" {
		t.Fatalf("rename did not land: %q", model.sessionDescription)
	}

	// The async auto result lands afterwards: it must NOT overwrite.
	model.Update(SessionDescriptionUpdatedMsg{
		SessionID:   "sess-1",
		Name:        "weather",
		Description: "mock: What is the weather like...",
		Generation:  gen,
	})
	if model.sessionDescription != "my renamed session" {
		t.Fatalf("stale auto result overwrote the rename: %q", model.sessionDescription)
	}
}

// TestChatModel_AutoDescriptionSkipMsg pins the explicit Skip lane: the
// fallback writer detected a user-set description server-side and told the
// model to keep its current text.
func TestChatModel_AutoDescriptionSkipMsg(t *testing.T) {
	mock := NewMockChatRPCClient()
	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.sessionDescription = "my renamed session"
	model.descriptionGen = 3

	model.Update(SessionDescriptionUpdatedMsg{SessionID: "sess-1", Description: "fallback text", Generation: 3, Skip: true})
	if model.sessionDescription != "my renamed session" {
		t.Fatalf("Skip message overwrote the rename: %q", model.sessionDescription)
	}
}

// TestChatModel_AutoDescriptionStaleGeneration pins the generation guard:
// a result from a superseded attempt (session reset/switch re-armed the
// counter) never lands even if the placeholder happens to be armed again.
func TestChatModel_AutoDescriptionStaleGeneration(t *testing.T) {
	mock := NewMockChatRPCClient()
	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.sessionDescription = "summarizing..."
	model.descriptionGen = 5

	model.Update(SessionDescriptionUpdatedMsg{SessionID: "sess-1", Description: "old attempt", Generation: 4})
	if model.sessionDescription != "summarizing..." {
		t.Fatalf("stale generation landed: %q", model.sessionDescription)
	}
	model.Update(SessionDescriptionUpdatedMsg{SessionID: "sess-1", Description: "current attempt", Generation: 5})
	if model.sessionDescription != "current attempt" {
		t.Fatalf("current generation dropped: %q", model.sessionDescription)
	}
}

// TestChatModel_AutoDescriptionFallbackSkipsUserSet pins the fallback
// writer's server-side re-check: when GenerateSessionDescription fails and
// the stored description is already user-set, the fallback must NOT write
// through session.update_description (the USER lane would stamp the stale
// text as a rename).
func TestChatModel_AutoDescriptionFallbackSkipsUserSet(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.GenerateErr = errors.New("summarizer down")
	mock.SessionGetResp = json.RawMessage(`{"id":"sess-1","description":"my renamed session","description_user_set":true}`)
	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.addMessage(RoleUser, "hello there")
	model.addMessage(RoleAssistant, "hi")

	cmd := model.maybeGenerateDescription()
	if cmd == nil {
		t.Fatal("no description command")
	}
	raw := cmd()
	msg, ok := raw.(SessionDescriptionUpdatedMsg)
	if !ok {
		t.Fatalf("unexpected msg type %T", raw)
	}
	if !msg.Skip {
		t.Fatal("fallback must skip when the stored description is user-set")
	}
	if _, wrote := mock.UpdatedDescriptions["sess-1"]; wrote {
		t.Fatal("fallback wrote through the user lane despite a user-set description")
	}
	model.Update(msg)
	if model.sessionDescription == "hello there" {
		t.Fatal("skip message painted fallback text")
	}
}

// TestChatModel_AutoDescriptionFallbackStillWorks pins the legacy fallback:
// generation failure on an UN-renamed session still extracts and writes a
// description (marker false server-side).
func TestChatModel_AutoDescriptionFallbackStillWorks(t *testing.T) {
	mock := NewMockChatRPCClient()
	mock.GenerateErr = errors.New("summarizer down")
	mock.SessionGetResp = json.RawMessage(`{"id":"sess-1"}`)
	style := lipgloss.NewStyle()
	model := NewChatModelWithConfig(mock, style, style, style, "once", InputBehaviorConfig{EnterBehavior: "shift_sends"}, ChatConfig{LivenessTimeout: 120 * time.Second})
	model.SetSize(80, 24)
	model.sessionID = "sess-1"
	model.addMessage(RoleUser, "hello there friend")
	model.addMessage(RoleAssistant, "hi")

	cmd := model.maybeGenerateDescription()
	if cmd == nil {
		t.Fatal("no description command")
	}
	raw := cmd()
	msg, ok := raw.(SessionDescriptionUpdatedMsg)
	if !ok {
		t.Fatalf("unexpected msg type %T", raw)
	}
	if msg.Skip {
		t.Fatal("fallback must still run on an un-renamed session")
	}
	if got := mock.UpdatedDescriptions["sess-1"]; got != "hello there friend" {
		t.Fatalf("fallback description = %q, want the extracted text", got)
	}
	model.Update(msg)
	if model.sessionDescription != "hello there friend" {
		t.Fatalf("fallback result dropped: %q", model.sessionDescription)
	}
}

// TestChatModel_TaskGateResolvedRemovesCard pins the bughunt-wave2
// finding-2 chat half: a task.approved/task.rejected resolution must
// REMOVE the pending approval card from the transcript (it used to
// persist until restart) and record the outcome as a system line.
func TestChatModel_TaskGateResolvedRemovesCard(t *testing.T) {
	for _, tc := range []struct {
		name       string
		approved   bool
		reason     string
		wantMarker string
	}{
		{"approved", true, "", "[task] gate approved: task-9"},
		{"rejected with reason", false, "too risky", "[task] gate rejected: task-9 -- too risky"},
		{"rejected bare", false, "", "[task] gate rejected: task-9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestChatModel()
			m.Update(TaskGateApprovalMsg{TaskID: "task-9", SessionID: "sess-1", Total: 2})

			// Precondition: the card rendered.
			found := false
			for _, cm := range m.messages {
				if strings.Contains(cm.Content, "task awaiting approval") && cm.gateTaskID == "task-9" {
					found = true
				}
			}
			if !found {
				t.Fatal("precondition: gate card not rendered")
			}

			m.Update(TaskGateResolvedMsg{TaskID: "task-9", Approved: tc.approved, Reason: tc.reason})

			for _, cm := range m.messages {
				if cm.gateTaskID == "task-9" {
					t.Fatal("gate card survived TaskGateResolvedMsg")
				}
			}
			marker := false
			for _, cm := range m.messages {
				if cm.Content == tc.wantMarker && cm.localOnly {
					marker = true
				}
			}
			if !marker {
				contents := make([]string, 0, len(m.messages))
				for _, cm := range m.messages {
					contents = append(contents, cm.Content)
				}
				t.Fatalf("outcome line %q not found in transcript: %v", tc.wantMarker, contents)
			}
		})
	}
}

// TestChatModel_SessionLoadFiltersToolIterations pins the C-C2 display
// rule on the TUI chat surface: tool_iteration rows (and non-message rows /
// non-bubble roles) loaded from session.messages.get never become bubbles,
// while user and final assistant "message" rows render in order. Trace/tasks
// read the full row set from the server, not through this loader.
func TestChatModel_SessionLoadFiltersToolIterations(t *testing.T) {
	m := newTestChatModel()
	m.sessionID = "sess-1"
	m.sessionMessages["sess-1"] = []ChatMessage{}

	m.Update(SessionMessagesLoadedMsg{
		SessionID: "sess-1",
		Messages: []types.SessionMessage{
			{ID: 1, Role: RoleUser, Content: "clean the tmp dir", EntryType: "message"},
			{ID: 2, Role: RoleAssistant, Content: "first check", EntryType: "tool_iteration"},
			{ID: 3, Role: RoleAssistant, Content: "second check", EntryType: "tool_iteration"},
			{ID: 4, Role: RoleAssistant, Content: "done, cleaned /tmp/x", EntryType: "message"},
			{ID: 5, Role: RoleSystem, Content: "system notice", EntryType: "message"},
			{ID: 6, Role: RoleAssistant, Content: `{"summary":"s"}`, EntryType: "compaction"},
		},
	})

	msgs := m.sessionMessages["sess-1"]
	if len(msgs) != 2 {
		t.Fatalf("chat surface loaded %d bubbles, want 2 (user + final assistant); got %+v", len(msgs), msgs)
	}
	if msgs[0].Role != RoleUser || msgs[0].Content != "clean the tmp dir" {
		t.Errorf("bubble[0] = %+v, want user question", msgs[0])
	}
	if msgs[1].Role != RoleAssistant || msgs[1].Content != "done, cleaned /tmp/x" {
		t.Errorf("bubble[1] = %+v, want final assistant reply", msgs[1])
	}
}

// TestChatModel_TaskGateResolvedForeignCardUntouched: a resolution for a
// different task must leave this card pending.
func TestChatModel_TaskGateResolvedForeignCardUntouched(t *testing.T) {
	m := newTestChatModel()
	m.Update(TaskGateApprovalMsg{TaskID: "task-9", SessionID: "sess-1", Total: 2})
	m.Update(TaskGateResolvedMsg{TaskID: "other-task", Approved: true})

	found := false
	for _, cm := range m.messages {
		if cm.gateTaskID == "task-9" {
			found = true
		}
	}
	if !found {
		t.Fatal("a foreign task resolution removed this task's pending gate card")
	}
}
