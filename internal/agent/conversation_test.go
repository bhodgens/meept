package agent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/agent/blockscore"
	"github.com/bhodgens/meept/internal/llm"
)

// assertNotPanics is a local helper (the package's testify assert is not
// imported in this file's build config; keep the pin dependency-light).
func assertNotPanics(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("unexpected panic: %v", r)
		}
	}()
	fn()
}

func TestNewConversation(t *testing.T) {
	conv := NewConversation()

	if conv == nil {
		t.Fatal("NewConversation returned nil")
	}

	if conv.Len() != 0 {
		t.Errorf("expected empty conversation, got %d messages", conv.Len())
	}

	if conv.maxMessages != DefaultMaxMessages {
		t.Errorf("expected maxMessages=%d, got %d", DefaultMaxMessages, conv.maxMessages)
	}
}

func TestConversationWithOptions(t *testing.T) {
	conv := NewConversation(
		WithMaxMessages(50),
		WithContextLimit(50000),
		WithSystemPrompt("Test system prompt"),
	)

	if conv.maxMessages != 50 {
		t.Errorf("expected maxMessages=50, got %d", conv.maxMessages)
	}

	if conv.contextLimit != 50000 {
		t.Errorf("expected contextLimit=50000, got %d", conv.contextLimit)
	}

	if conv.systemPrompt != "Test system prompt" {
		t.Errorf("expected systemPrompt='Test system prompt', got '%s'", conv.systemPrompt)
	}
}

func TestConversationAddMessage(t *testing.T) {
	conv := NewConversation()

	conv.AddMessage(llm.ChatMessage{
		Role:    llm.RoleUser,
		Content: "Hello",
	})

	if conv.Len() != 1 {
		t.Errorf("expected 1 message, got %d", conv.Len())
	}

	conv.AddUserMessage("User message")
	conv.AddAssistantMessage("Assistant message")

	if conv.Len() != 3 {
		t.Errorf("expected 3 messages, got %d", conv.Len())
	}
}

func TestConversationGetMessages(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System prompt"))

	conv.AddUserMessage("Hello")
	conv.AddAssistantMessage("Hi there")

	messages := conv.GetMessages()

	if len(messages) != 3 {
		t.Fatalf("expected 3 messages (system + 2), got %d", len(messages))
	}

	if messages[0].Role != llm.RoleSystem {
		t.Errorf("first message should be system, got %s", messages[0].Role)
	}

	if messages[0].Content != "System prompt" {
		t.Errorf("system message content mismatch")
	}

	if messages[1].Role != llm.RoleUser {
		t.Errorf("second message should be user, got %s", messages[1].Role)
	}

	if messages[2].Role != llm.RoleAssistant {
		t.Errorf("third message should be assistant, got %s", messages[2].Role)
	}
}

func TestConversationClear(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System prompt"))

	conv.AddUserMessage("Hello")
	conv.AddAssistantMessage("Hi")
	conv.Clear()

	if conv.Len() != 0 {
		t.Errorf("expected 0 messages after clear, got %d", conv.Len())
	}

	// System prompt should still be there
	messages := conv.GetMessages()
	if len(messages) != 1 {
		t.Errorf("expected 1 message (system prompt only), got %d", len(messages))
	}
}

func TestConversationTruncate(t *testing.T) {
	conv := NewConversation(WithMaxMessages(5))

	// Add 10 messages
	for range 10 {
		conv.AddUserMessage("Message")
	}

	if conv.Len() != 10 {
		t.Errorf("expected 10 messages before truncate, got %d", conv.Len())
	}

	removed := conv.Truncate()

	if removed != 5 {
		t.Errorf("expected 5 messages removed, got %d", removed)
	}

	if conv.Len() != 5 {
		t.Errorf("expected 5 messages after truncate, got %d", conv.Len())
	}
}

func TestConversationTruncateByTokens(t *testing.T) {
	conv := NewConversation()

	// Each message is roughly 100 characters = 25 tokens
	for range 10 {
		msg := "This is a test message that is approximately one hundred characters in length for token testing."
		conv.AddUserMessage(msg)
	}

	// Truncate to fit ~100 tokens (2 messages worth)
	removed := conv.TruncateByTokens(100)

	if removed == 0 {
		t.Error("expected some messages to be removed")
	}

	if conv.Len() >= 10 {
		t.Error("expected fewer messages after token truncation")
	}
}

func TestConversationClone(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System prompt"))

	conv.AddUserMessage("Hello")
	conv.AddAssistantMessage("Hi")

	clone := conv.Clone()

	// Verify clone is independent
	if clone.Len() != conv.Len() {
		t.Errorf("clone length mismatch: %d vs %d", clone.Len(), conv.Len())
	}

	// Modify original
	conv.AddUserMessage("New message")

	// Clone should be unaffected
	if clone.Len() != 2 {
		t.Errorf("clone was affected by original modification")
	}
}

func TestConversationLastMessage(t *testing.T) {
	conv := NewConversation()

	if conv.LastMessage() != nil {
		t.Error("expected nil for empty conversation")
	}

	conv.AddUserMessage("First")
	conv.AddAssistantMessage("Second")

	last := conv.LastMessage()
	if last == nil {
		t.Fatal("expected non-nil last message")
	}

	if last.Content != "Second" {
		t.Errorf("expected 'Second', got '%s'", last.Content)
	}
}

func TestConversationLastUserMessage(t *testing.T) {
	conv := NewConversation()

	if got := conv.LastUserMessage(); got != "" {
		t.Errorf("expected empty string for empty conversation, got %q", got)
	}

	conv.AddUserMessage("first question")
	conv.AddAssistantMessage("first answer")
	conv.AddUserMessage("second question")
	conv.AddAssistantMessage("second answer")

	if got := conv.LastUserMessage(); got != "second question" {
		t.Errorf("expected 'second question', got %q", got)
	}

	// Only assistant messages — should return empty.
	conv2 := NewConversation()
	conv2.AddAssistantMessage("no user here")
	if got := conv2.LastUserMessage(); got != "" {
		t.Errorf("expected empty for assistant-only, got %q", got)
	}
}

func TestConversationRemoveLast(t *testing.T) {
	conv := NewConversation()

	conv.AddUserMessage("First")
	conv.AddAssistantMessage("Second")

	removed := conv.RemoveLast()
	if removed == nil {
		t.Fatal("expected removed message")
	}

	if removed.Content != "Second" {
		t.Errorf("expected 'Second', got '%s'", removed.Content)
	}

	if conv.Len() != 1 {
		t.Errorf("expected 1 message, got %d", conv.Len())
	}
}

func TestConversationToolMessages(t *testing.T) {
	conv := NewConversation()

	toolCalls := []llm.ToolCall{
		{
			ID:   "call_123",
			Type: "function",
			Function: llm.ToolCallFunction{
				Name:      "test_tool",
				Arguments: `{"arg": "value"}`,
			},
		},
	}

	conv.AddAssistantMessageWithToolCalls("", toolCalls)
	conv.AddToolResult("call_123", `{"result": "success"}`)

	messages := conv.GetMessages()
	if len(messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(messages))
	}

	if len(messages[0].ToolCalls) != 1 {
		t.Error("expected tool calls in assistant message")
	}

	if messages[1].Role != llm.RoleTool {
		t.Errorf("expected tool role, got %s", messages[1].Role)
	}

	if messages[1].ToolCallID != "call_123" {
		t.Errorf("expected tool_call_id='call_123', got '%s'", messages[1].ToolCallID)
	}
}

func TestConversationInjectContext(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("Main system prompt"))

	conv.AddUserMessage("User message")

	conv.InjectContext("Memory context 1")

	messages := conv.GetMessages()
	// Should have: system prompt + context + user message
	if len(messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(messages))
	}

	// Context should be at position 1 (after system prompt, before user)
	if messages[1].Role != llm.RoleSystem {
		t.Errorf("context should be system role, got %s", messages[1].Role)
	}

	// Inject new context - should replace old one
	conv.InjectContext("Memory context 2")

	messages = conv.GetMessages()
	if len(messages) != 3 {
		t.Errorf("expected 3 messages after re-inject, got %d", len(messages))
	}
}

func TestConversationStore(t *testing.T) {
	store := NewConversationStore(3)

	// Get creates new conversation
	conv1 := store.Get("conv1")
	if conv1 == nil {
		t.Fatal("expected new conversation")
	}

	conv1.AddUserMessage("Hello 1")

	// Get existing conversation
	conv1Again := store.Get("conv1")
	if conv1Again.Len() != 1 {
		t.Error("expected to get same conversation")
	}

	// Add more conversations
	store.Get("conv2")
	store.Get("conv3")

	if store.Size() != 3 {
		t.Errorf("expected 3 conversations, got %d", store.Size())
	}

	// Add one more - should evict oldest (conv1)
	store.Get("conv4")

	if store.Size() != 3 {
		t.Errorf("expected 3 conversations after eviction, got %d", store.Size())
	}

	// conv1 should be evicted
	if store.GetIfExists("conv1") != nil {
		t.Error("conv1 should have been evicted")
	}
}

func TestConversationStoreDelete(t *testing.T) {
	store := NewConversationStore(10)

	store.Get("conv1")
	store.Get("conv2")

	store.Delete("conv1")

	if store.Size() != 1 {
		t.Errorf("expected 1 conversation, got %d", store.Size())
	}

	if store.GetIfExists("conv1") != nil {
		t.Error("conv1 should be deleted")
	}
}

func TestConversationStoreLRU(t *testing.T) {
	store := NewConversationStore(3)

	store.Get("conv1")
	store.Get("conv2")
	store.Get("conv3")

	// Access conv1 to make it most recent
	store.Get("conv1")

	// Add conv4 - should evict conv2 (oldest after LRU update)
	store.Get("conv4")

	if store.GetIfExists("conv2") != nil {
		t.Error("conv2 should have been evicted (LRU)")
	}

	// conv1, conv3, conv4 should still exist
	if store.GetIfExists("conv1") == nil {
		t.Error("conv1 should still exist")
	}
	if store.GetIfExists("conv3") == nil {
		t.Error("conv3 should still exist")
	}
	if store.GetIfExists("conv4") == nil {
		t.Error("conv4 should still exist")
	}
}

func TestGetWindowedMessages(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System prompt"))

	// Add multiple messages
	conv.AddUserMessage("Original user message")
	conv.AddAssistantMessage("First response")
	conv.AddUserMessage("Follow up")
	conv.AddAssistantMessage("Second response")
	conv.AddUserMessage("Another question")
	conv.AddAssistantMessage("Third response")

	// Test with large budget - should get all messages
	messages := conv.GetWindowedMessages(100000)
	if len(messages) != 7 { // system + 6 messages
		t.Errorf("expected 7 messages with large budget, got %d", len(messages))
	}

	// Test with small budget - should keep system prompt, original user, and recent
	// Using a budget that allows ~100 chars per message
	messages = conv.GetWindowedMessages(200) // Very small budget
	if len(messages) < 2 {
		t.Errorf("expected at least 2 messages with small budget, got %d", len(messages))
	}

	// First message should always be system prompt
	if messages[0].Role != llm.RoleSystem {
		t.Errorf("first message should be system prompt, got %s", messages[0].Role)
	}
}

func TestGetWindowedMessagesPreservesOriginalUser(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("Sys"))

	// Add original user message with identifiable content
	conv.AddUserMessage("ORIGINAL_USER_MESSAGE")
	conv.AddAssistantMessage("Response 1")
	conv.AddUserMessage("Follow up")
	conv.AddAssistantMessage("Response 2")
	conv.AddUserMessage("Another follow up")
	conv.AddAssistantMessage("Response 3")

	// Use medium budget that forces truncation but should preserve original
	messages := conv.GetWindowedMessages(500)

	// Check if original user message is preserved
	hasOriginalUser := false
	for _, msg := range messages {
		if msg.Content == "ORIGINAL_USER_MESSAGE" {
			hasOriginalUser = true
			break
		}
	}

	if !hasOriginalUser {
		t.Error("original user message should be preserved in windowed messages")
	}
}

func TestGetWindowedMessagesZeroBudget(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System"))
	conv.AddUserMessage("User message")
	conv.AddAssistantMessage("Response")

	// Zero budget should return all messages
	messages := conv.GetWindowedMessages(0)
	if len(messages) != 3 {
		t.Errorf("expected 3 messages with zero budget, got %d", len(messages))
	}
}

func TestRestoreFromMessages_Empty(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System prompt"))
	conv.AddUserMessage("Should be replaced")
	conv.RestoreFromMessages(nil)

	if conv.Len() != 0 {
		t.Errorf("expected 0 messages after restore with nil, got %d", conv.Len())
	}

	// System prompt should be preserved
	messages := conv.GetMessages()
	if len(messages) != 1 || messages[0].Role != llm.RoleSystem {
		t.Error("system prompt should be preserved after restore")
	}
}

func TestRestoreFromMessages_Basic(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("System prompt"))

	restoreMsgs := []llm.ChatMessage{
		{Role: llm.RoleUser, Content: "Restored user message"},
		{Role: llm.RoleAssistant, Content: "Restored assistant message"},
		{Role: llm.RoleUser, Content: "Another question"},
	}
	conv.RestoreFromMessages(restoreMsgs)

	if conv.Len() != 3 {
		t.Fatalf("expected 3 messages, got %d", conv.Len())
	}

	// Verify messages are as expected (not the original)
	messages := conv.GetMessages()
	// messages[0] is system prompt, messages[1..3] are restored
	if messages[1].Content != "Restored user message" {
		t.Errorf("expected restored user message at index 1, got '%s'", messages[1].Content)
	}
}

func TestRestoreFromMessages_WithToolCalls(t *testing.T) {
	conv := NewConversation()

	toolCalls := []llm.ToolCall{
		{ID: "call_1", Type: "function", Function: llm.ToolCallFunction{Name: "search", Arguments: `{"q":"test"}`}},
	}
	restoreMsgs := []llm.ChatMessage{
		{Role: llm.RoleUser, Content: "Search for test"},
		{Role: llm.RoleAssistant, Content: "", ToolCalls: toolCalls},
		{Role: llm.RoleTool, Content: "search results", ToolCallID: "call_1"},
	}
	conv.RestoreFromMessages(restoreMsgs)

	if conv.Len() != 3 {
		t.Fatalf("expected 3 messages, got %d", conv.Len())
	}

	messages := conv.GetMessages()
	if len(messages[1].ToolCalls) != 1 {
		t.Errorf("expected 1 tool call on assistant message, got %d", len(messages[1].ToolCalls))
	}
	if messages[2].ToolCallID != "call_1" {
		t.Errorf("expected tool_call_id 'call_1', got '%s'", messages[2].ToolCallID)
	}
}

func TestRestoreFromMessages_Classification(t *testing.T) {
	conv := NewConversation()

	restoreMsgs := []llm.ChatMessage{
		{Role: llm.RoleUser, Content: "Hello"},
		{Role: llm.RoleAssistant, Content: "In summary, this is a conclusion"},
	}
	conv.RestoreFromMessages(restoreMsgs)

	if len(conv.messageTypes) != 2 {
		t.Fatalf("expected 2 message types, got %d", len(conv.messageTypes))
	}
	if conv.messageTypes[0] != MessageUserInput {
		t.Errorf("expected first message classified as UserInput, got %d", conv.messageTypes[0])
	}
	if conv.messageTypes[1] != MessageAssistantConclusion {
		t.Errorf("expected second message classified as Conclusion, got %d", conv.messageTypes[1])
	}
}

func TestConversationStoreGetOrRestore_CacheHit(t *testing.T) {
	store := NewConversationStore(10)

	// Pre-populate
	conv := store.Get("conv-1")
	conv.AddUserMessage("Hello")

	// GetOrRestore should return the cached conversation
	restored, err := store.GetOrRestore("conv-1", func() ([]llm.ChatMessage, error) {
		t.Error("restore function should not be called on cache hit")
		return nil, nil
	})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if restored.Len() != 1 {
		t.Errorf("expected 1 message, got %d", restored.Len())
	}
}

func TestConversationStoreGetOrRestore_RestoreSuccess(t *testing.T) {
	store := NewConversationStore(10)

	restoreMsgs := []llm.ChatMessage{
		{Role: llm.RoleUser, Content: "Restored message"},
		{Role: llm.RoleAssistant, Content: "Restored response"},
	}

	conv, err := store.GetOrRestore("conv-1", func() ([]llm.ChatMessage, error) {
		return restoreMsgs, nil
	})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if conv.Len() != 2 {
		t.Errorf("expected 2 restored messages, got %d", conv.Len())
	}

	// Subsequent Get should return the same cached conversation
	conv2 := store.Get("conv-1")
	if conv2.Len() != 2 {
		t.Errorf("expected 2 messages from cache, got %d", conv2.Len())
	}
}

func TestConversationStoreGetOrRestore_RestoreFailure(t *testing.T) {
	store := NewConversationStore(10)

	conv, err := store.GetOrRestore("conv-1", func() ([]llm.ChatMessage, error) {
		return nil, fmt.Errorf("store unavailable")
	})
	if err == nil {
		t.Error("expected error from restore failure")
	}
	// Should still return an empty conversation
	if conv == nil {
		t.Fatal("expected non-nil conversation even on restore failure")
	}
	if conv.Len() != 0 {
		t.Errorf("expected empty conversation on restore failure, got %d messages", conv.Len())
	}
}

func TestConversationStoreWithPersistence(t *testing.T) {
	var persistedID string

	store := NewConversationStore(10, WithPersistence(func(conversationID string, messages []llm.ChatMessage) error {
		persistedID = conversationID
		return nil
	}))

	if store.persistFn == nil {
		t.Error("expected persistFn to be set")
	}

	// Verify the function works
	err := store.persistFn("test-conv", []llm.ChatMessage{{Role: llm.RoleUser, Content: "test"}})
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if persistedID != "test-conv" {
		t.Errorf("expected persistedID 'test-conv', got '%s'", persistedID)
	}
}

func TestConversationStoreSetPersistence(t *testing.T) {
	store := NewConversationStore(10)

	if store.persistFn != nil {
		t.Error("expected nil persistFn initially")
	}

	called := false
	store.SetPersistence(func(conversationID string, messages []llm.ChatMessage) error {
		called = true
		return nil
	})

	if store.persistFn == nil {
		t.Error("expected persistFn to be set after SetPersistence")
	}

	_ = store.persistFn("test", nil)
	if !called {
		t.Error("expected persistFn to be called")
	}
}

func TestConversationStoreGetOrRestore_Eviction(t *testing.T) {
	store := NewConversationStore(2)

	// Fill up store
	_, _ = store.GetOrRestore("conv-1", func() ([]llm.ChatMessage, error) {
		return []llm.ChatMessage{{Role: llm.RoleUser, Content: "msg1"}}, nil
	})
	_, _ = store.GetOrRestore("conv-2", func() ([]llm.ChatMessage, error) {
		return []llm.ChatMessage{{Role: llm.RoleUser, Content: "msg2"}}, nil
	})

	if store.Size() != 2 {
		t.Fatalf("expected 2 conversations, got %d", store.Size())
	}

	// Add one more - should evict oldest
	_, _ = store.GetOrRestore("conv-3", func() ([]llm.ChatMessage, error) {
		return []llm.ChatMessage{{Role: llm.RoleUser, Content: "msg3"}}, nil
	})

	if store.Size() != 2 {
		t.Errorf("expected 2 conversations after eviction, got %d", store.Size())
	}
	if store.GetIfExists("conv-1") != nil {
		t.Error("conv-1 should have been evicted")
	}
}

func TestSetBranchPoint(t *testing.T) {
	t.Run("basic truncation", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("first")
		conv.AddAssistantMessage("second")
		conv.AddUserMessage("third")
		conv.AddAssistantMessage("fourth")

		// Branch at index 1 (keeps "first" and "second")
		conv.SetBranchPoint(1)

		if conv.Len() != 2 {
			t.Fatalf("expected 2 messages after branch, got %d", conv.Len())
		}
		msgs := conv.GetMessages()
		if msgs[0].Content != "first" {
			t.Errorf("expected first message 'first', got %q", msgs[0].Content)
		}
		if msgs[1].Content != "second" {
			t.Errorf("expected second message 'second', got %q", msgs[1].Content)
		}
	})

	t.Run("preserves messageTypes sync", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("a")
		conv.AddAssistantMessage("b")
		conv.AddUserMessage("c")
		conv.AddAssistantMessage("d")
		conv.AddUserMessage("e")

		conv.SetBranchPoint(2)

		if conv.Len() != 3 {
			t.Fatalf("expected 3 messages, got %d", conv.Len())
		}
		// Verify messageTypes slice is same length as messages
		conv.mu.RLock()
		msgCount := len(conv.messages)
		typeCount := len(conv.messageTypes)
		conv.mu.RUnlock()
		if msgCount != typeCount {
			t.Errorf("messageTypes (%d) out of sync with messages (%d)", typeCount, msgCount)
		}
	})

	t.Run("negative index", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("a")
		conv.AddAssistantMessage("b")

		conv.SetBranchPoint(-1)

		if conv.Len() != 2 {
			t.Errorf("negative index should be no-op, expected 2 messages, got %d", conv.Len())
		}
	})

	t.Run("index beyond length", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("a")
		conv.AddAssistantMessage("b")

		conv.SetBranchPoint(10)

		if conv.Len() != 2 {
			t.Errorf("index >= len should be no-op, expected 2 messages, got %d", conv.Len())
		}
	})

	t.Run("branch at last message", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("a")
		conv.AddAssistantMessage("b")

		conv.SetBranchPoint(1)

		if conv.Len() != 2 {
			t.Errorf("branching at last message should be no-op, expected 2, got %d", conv.Len())
		}
	})

	t.Run("branch at first message", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("a")
		conv.AddAssistantMessage("b")
		conv.AddUserMessage("c")

		conv.SetBranchPoint(0)

		if conv.Len() != 1 {
			t.Fatalf("expected 1 message after branch at 0, got %d", conv.Len())
		}
		msgs := conv.GetMessages()
		if msgs[0].Content != "a" {
			t.Errorf("expected message 'a', got %q", msgs[0].Content)
		}
	})

	t.Run("empty conversation", func(t *testing.T) {
		conv := NewConversation()

		conv.SetBranchPoint(0)

		if conv.Len() != 0 {
			t.Errorf("branch on empty conversation should be no-op, got %d", conv.Len())
		}
	})
}

func TestFindMessageByContent(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("hello world")
		conv.AddAssistantMessage("hi there")
		conv.AddUserMessage("what is 2+2?")

		idx := conv.FindMessageByContent("hello")
		if idx != 0 {
			t.Errorf("expected index 0, got %d", idx)
		}

		idx = conv.FindMessageByContent("hi there")
		if idx != 1 {
			t.Errorf("expected index 1, got %d", idx)
		}

		idx = conv.FindMessageByContent("what is")
		if idx != 2 {
			t.Errorf("expected index 2, got %d", idx)
		}
	})

	t.Run("not found", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("hello")

		idx := conv.FindMessageByContent("goodbye")
		if idx != -1 {
			t.Errorf("expected -1 for not found, got %d", idx)
		}
	})

	t.Run("empty conversation", func(t *testing.T) {
		conv := NewConversation()

		idx := conv.FindMessageByContent("anything")
		if idx != -1 {
			t.Errorf("expected -1 for empty conversation, got %d", idx)
		}
	})

	t.Run("exact prefix match required", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("hello world")

		// Partial non-prefix should not match
		idx := conv.FindMessageByContent("world")
		if idx != -1 {
			t.Errorf("non-prefix should not match, got index %d", idx)
		}

		// Exact full content should match
		idx = conv.FindMessageByContent("hello world")
		if idx != 0 {
			t.Errorf("exact content should match at 0, got %d", idx)
		}
	})
}

func TestGetCompactionCandidates(t *testing.T) {
	t.Run("empty conversation", func(t *testing.T) {
		conv := NewConversation()
		candidates, report := conv.GetCompactionCandidates(0.6)
		if len(candidates) != 0 {
			t.Errorf("expected no candidates for empty conversation, got %d", len(candidates))
		}
		if report.MessagesBefore != 0 {
			t.Errorf("expected 0 messages before, got %d", report.MessagesBefore)
		}
	})

	t.Run("below threshold - no compression needed", func(t *testing.T) {
		conv := NewConversation()
		// Use a 1.0 target ratio so nothing needs to be compressed
		conv.AddUserMessage("hello")
		conv.AddAssistantMessage("hi there")

		candidates, report := conv.GetCompactionCandidates(1.0)
		if len(candidates) != 0 {
			t.Errorf("expected no candidates at 1.0 ratio, got %d", len(candidates))
		}
		if report.TokensRemoved != 0 {
			t.Errorf("expected 0 tokens removed, got %d", report.TokensRemoved)
		}
	})

	t.Run("returns low-importance candidates", func(t *testing.T) {
		conv := NewConversation()

		// Add a user message (ImportanceCritical - should never be removed)
		conv.AddUserMessage("important user query")

		// Add several assistant messages with reasoning content (low importance)
		for i := range 10 {
			conv.AddAssistantMessage(fmt.Sprintf("let me think about step %d, considering various options and analyzing the data", i))
		}

		// Add a high-importance conclusion
		conv.AddAssistantMessage("in conclusion, the final answer is 42. summary: done.")

		candidates, report := conv.GetCompactionCandidates(0.5)
		if len(candidates) == 0 {
			t.Fatal("expected some candidates for large conversation")
		}
		if report.MessagesBefore != 12 {
			t.Errorf("expected 12 messages before, got %d", report.MessagesBefore)
		}
		if report.TokensBefore <= report.TokensAfter {
			t.Errorf("expected tokens before (%d) > tokens after (%d)", report.TokensBefore, report.TokensAfter)
		}
		if report.TokensRemoved <= 0 {
			t.Errorf("expected positive tokens removed, got %d", report.TokensRemoved)
		}

		// Verify the user message (index 0) is not among candidates
		for _, idx := range candidates {
			if idx == 0 {
				t.Error("user message (index 0) should not be a compaction candidate")
			}
		}
	})

	t.Run("preserves anchor messages", func(t *testing.T) {
		conv := NewConversation()

		conv.AddUserMessage("query")

		// Add anchor message
		conv.AddAnchorMessage(llm.RoleSystem, "critical validation instruction")

		// Add lots of reasoning content
		for i := range 10 {
			conv.AddAssistantMessage(fmt.Sprintf("reasoning step %d with lots of content that makes it low importance due to patterns like let me think", i))
		}

		conv.AddAssistantMessage("final conclusion summary done")

		candidates, _ := conv.GetCompactionCandidates(0.5)

		// Index 1 is the anchor message, it should never be a candidate
		for _, idx := range candidates {
			if idx == 1 {
				t.Error("anchor message (index 1) should not be a compaction candidate")
			}
		}
	})

	t.Run("does not modify conversation state", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("query")
		for i := range 10 {
			conv.AddAssistantMessage(fmt.Sprintf("reasoning step %d let me think about this carefully", i))
		}
		conv.AddAssistantMessage("in conclusion, done. summary:")

		originalLen := conv.Len()
		originalMsgs := conv.GetMessages()

		conv.GetCompactionCandidates(0.5)

		if conv.Len() != originalLen {
			t.Errorf("GetCompactionCandidates modified conversation length: was %d, now %d", originalLen, conv.Len())
		}

		afterMsgs := conv.GetMessages()
		if len(afterMsgs) != len(originalMsgs) {
			t.Errorf("GetCompactionCandidates changed message count: was %d, now %d", len(originalMsgs), len(afterMsgs))
		}
	})
}

func TestRemoveCompactedMessages(t *testing.T) {
	t.Run("empty indices", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("hello")
		conv.AddAssistantMessage("hi")

		saved := conv.RemoveCompactedMessages(nil)
		if saved != 0 {
			t.Errorf("expected 0 tokens saved for empty indices, got %d", saved)
		}
		if conv.Len() != 2 {
			t.Errorf("expected 2 messages, got %d", conv.Len())
		}
	})

	t.Run("removes specified indices", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("user query")           // index 0
		conv.AddAssistantMessage("reasoning step")  // index 1 (to remove)
		conv.AddAssistantMessage("another thought") // index 2 (to remove)
		conv.AddAssistantMessage("final answer")    // index 3

		saved := conv.RemoveCompactedMessages([]int{1, 2})
		if saved <= 0 {
			t.Errorf("expected positive tokens saved, got %d", saved)
		}
		if conv.Len() != 2 {
			t.Fatalf("expected 2 messages after removal, got %d", conv.Len())
		}

		msgs := conv.GetMessages()
		// First non-system message should be user query
		if msgs[0].Role != llm.RoleUser || msgs[0].Content != "user query" {
			t.Errorf("expected first message to be 'user query', got %s: %s", msgs[0].Role, msgs[0].Content)
		}
		// Second should be final answer
		if msgs[1].Role != llm.RoleAssistant || msgs[1].Content != "final answer" {
			t.Errorf("expected second message to be 'final answer', got %s: %s", msgs[1].Role, msgs[1].Content)
		}
	})

	t.Run("syncs messageTypes slice", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("query")                              // MessageUserInput
		conv.AddAssistantMessage("let me think")                  // MessageReasoningStep (to remove)
		conv.AddAssistantMessage("in conclusion, done. summary:") // MessageAssistantConclusion

		conv.RemoveCompactedMessages([]int{1})

		if conv.Len() != 2 {
			t.Fatalf("expected 2 messages, got %d", conv.Len())
		}

		// Verify messageTypes is still aligned by running GetCompactionCandidates
		// which reads messageTypes -- if misaligned it would panic
		candidates, _ := conv.GetCompactionCandidates(0.5)
		_ = candidates
	})

	t.Run("out of range indices are ignored", func(t *testing.T) {
		conv := NewConversation()
		conv.AddUserMessage("hello")
		conv.AddAssistantMessage("world")

		saved := conv.RemoveCompactedMessages([]int{-1, 100, 500})
		if saved != 0 {
			t.Errorf("expected 0 tokens saved for out-of-range indices, got %d", saved)
		}
		if conv.Len() != 2 {
			t.Errorf("expected 2 messages unchanged, got %d", conv.Len())
		}
	})

	t.Run("empty conversation", func(t *testing.T) {
		conv := NewConversation()
		saved := conv.RemoveCompactedMessages([]int{0, 1})
		if saved != 0 {
			t.Errorf("expected 0 for empty conversation, got %d", saved)
		}
	})

	t.Run("full compaction flow: candidates then remove", func(t *testing.T) {
		conv := NewConversation()

		// Build a conversation with 50+ messages
		conv.AddUserMessage("important user query")
		for i := range 50 {
			conv.AddAssistantMessage(fmt.Sprintf("let me think about reasoning step %d considering various options and analyzing the data thoroughly", i))
		}
		conv.AddAssistantMessage("in conclusion, the final answer is 42. summary: done.")

		originalLen := conv.Len()

		// Get candidates
		candidates, report := conv.GetCompactionCandidates(0.6)
		if len(candidates) == 0 {
			t.Fatal("expected candidates for 52-message conversation")
		}
		if report.MessagesBefore != originalLen {
			t.Errorf("expected %d messages before, got %d", originalLen, report.MessagesBefore)
		}

		// Remove them
		saved := conv.RemoveCompactedMessages(candidates)
		if saved <= 0 {
			t.Error("expected positive tokens saved")
		}

		remaining := conv.Len()
		if remaining >= originalLen {
			t.Errorf("expected fewer messages after removal: was %d, now %d", originalLen, remaining)
		}
		if remaining != report.MessagesAfter {
			t.Errorf("expected %d messages after (from report), got %d", report.MessagesAfter, remaining)
		}
	})
}

// TestAddAnchorMessage_KeepsMessageTypesAligned is a regression test for a
// bug where AddAnchorMessage appended to c.messages but not c.messageTypes,
// causing length divergence. Downstream compaction/importance code iterates
// the two slices in parallel and silently mistreats anchored messages when
// they are unaligned.
func TestAddAnchorMessage_KeepsMessageTypesAligned(t *testing.T) {
	conv := NewConversation()

	conv.AddAnchorMessage(llm.RoleSystem, "validation: do not skip tests")
	conv.AddUserMessage("hello")

	conv.mu.RLock()
	msgLen := len(conv.messages)
	typeLen := len(conv.messageTypes)
	firstType := conv.messageTypes[0]
	conv.mu.RUnlock()

	if msgLen != typeLen {
		t.Fatalf("messages/types length diverged: messages=%d types=%d", msgLen, typeLen)
	}
	if firstType != MessageAnchor {
		t.Errorf("expected first classification to be MessageAnchor, got %v", firstType)
	}
	if got := getMessageImportance(firstType); got != ImportanceCritical {
		t.Errorf("expected anchored message to have ImportanceCritical, got %v", got)
	}
}

// TestAddAnchorMessage_DoesNotClaimFirstUserMessage verifies that adding an
// anchor before the first user message does not cause the first user message
// to be misclassified (the previous bug set len(messages) > 1 so the
// isFirstUserMsg check in AddMessage was always false after an anchor).
func TestAddAnchorMessage_DoesNotClaimFirstUserMessage(t *testing.T) {
	conv := NewConversation()
	conv.AddAnchorMessage(llm.RoleSystem, "anchor")
	conv.AddUserMessage("first real user message")

	conv.mu.RLock()
	userType := conv.messageTypes[1]
	conv.mu.RUnlock()

	if userType != MessageUserInput {
		t.Errorf("expected first user message after anchor to be MessageUserInput, got %v", userType)
	}
}

// TestPrefixBlockShapeImmutable (C5 pin, branch 04 leaf 01): the block
// surface shape and defensive-copy semantics. Block content uses the
// CANONICAL constants (llm.ContextSummaryStart / llm.ContextSummaryEnd —
// the PLAIN variant per amended master C5; literals are never re-typed),
// and stored blocks are immutable: mutating the caller's message after
// AppendPrefixBlock, or mutating the PrefixBlocks() return, cannot change
// stored state.
func TestPrefixBlockShapeImmutable(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("sys"))

	// Empty/zero blocks are logged and ignored, never a panic (nil-guard
	// rule). A zero-value ChatMessage carries no content.
	assertNotPanics(t, func() { conv.AppendPrefixBlock(llm.ChatMessage{}) })
	assertNotPanics(t, func() { conv.AppendPrefixBlock(llm.ChatMessage{Content: ""}) })
	if got := conv.PrefixBlocks(); len(got) != 0 {
		t.Fatalf("empty blocks must be ignored, got %d stored", len(got))
	}

	summary := "goal: ship the thing\nkey facts: 1+1=2"
	block := llm.ChatMessage{Role: llm.RoleSystem, Content: PrefixBlockContent(summary)}
	conv.AppendPrefixBlock(block)

	got := conv.PrefixBlocks()
	if len(got) != 1 {
		t.Fatalf("expected 1 stored block, got %d", len(got))
	}
	want := llm.ContextSummaryStart + "\n" + summary + "\n" + llm.ContextSummaryEnd
	if got[0].Content != want {
		t.Fatalf("block content shape drifted:\n got %q\nwant %q", got[0].Content, want)
	}
	if got[0].Role != llm.RoleSystem {
		t.Fatalf("prefix blocks are RoleSystem, got %q", got[0].Role)
	}

	// Immutability, direction 1: mutating the CALLER's message after append
	// must not change stored state.
	block.Content = "mutated-after-append"
	if conv.PrefixBlocks()[0].Content == "mutated-after-append" {
		t.Fatal("stored block aliased the caller's message: AppendPrefixBlock must append a copy")
	}

	// Immutability, direction 2: mutating the PrefixBlocks() return must
	// not change stored state.
	got = conv.PrefixBlocks()
	got[0].Content = "mutated-outside"
	if conv.PrefixBlocks()[0].Content == "mutated-outside" {
		t.Fatal("PrefixBlocks returned aliased storage: must copy out")
	}

	// Later blocks APPEND after earlier ones (position-stable ordering).
	conv.AppendPrefixBlock(llm.ChatMessage{Role: llm.RoleSystem, Content: PrefixBlockContent("second")})
	got = conv.PrefixBlocks()
	if len(got) != 2 || got[1].Content != PrefixBlockContent("second") {
		t.Fatalf("append order broken: %d blocks, blocks[1]=%q", len(got), got[1].Content)
	}
}

// TestPrefixBlocksSurviveBudget (C5 pin, branch 04 leaf 01): under budget
// pressure in GetWindowedMessages the prefix blocks are RESERVED (the tail
// shrinks) and NEVER dropped, even when blocks alone exceed the budget.
func TestPrefixBlocksSurviveBudget(t *testing.T) {
	conv := NewConversation(WithSystemPrompt("sys"))

	// One big block (~4000 tokens by the chars/3 estimate) against a tiny
	// 100-token budget: the block must still render.
	big := strings.Repeat("x", 12000)
	conv.AppendPrefixBlock(llm.ChatMessage{Role: llm.RoleSystem, Content: PrefixBlockContent(big)})
	conv.AddUserMessage("hello")
	conv.AddAssistantMessage("tail reply")

	msgs := conv.GetWindowedMessages(100)
	if len(msgs) == 0 {
		t.Fatal("GetWindowedMessages returned no messages")
	}
	if msgs[0].Role != llm.RoleSystem || msgs[0].Content != "sys" {
		t.Fatalf("render must start with the system prompt, got %q", msgs[0].Role)
	}
	found := false
	for _, m := range msgs {
		if m.Content == PrefixBlockContent(big) {
			found = true
		}
	}
	if !found {
		t.Fatal("budget pressure dropped the prefix block: blocks are reserved, never dropped")
	}

	// Zero blocks: rendering must be byte-identical to the pre-feature
	// shape (flag-off posture) — [system, messages...] with no extra
	// messages injected.
	plain := NewConversation(WithSystemPrompt("sys"))
	plain.AddUserMessage("hello")
	plain.AddAssistantMessage("tail reply")
	ref := plain.GetWindowedMessages(10000)
	got := conv.GetWindowedMessages(10000)
	if len(got) != len(ref)+1 { // +1 for the single block
		t.Fatalf("flag-off shape drifted: %d messages vs reference %d (+1 block)", len(got), len(ref))
	}
}

// ---- Branch 05 selection pins (plan 20261202-context-engineering, C8,
// leaves 05-01 + 05-02). Appended to this existing file per the leaf
// contract: NO new test files. ----

// selPinMessages builds a fixed history for the pins: system, user, 8
// tool results, latest user query (position-stable indices).
func selPinMessages() []llm.ChatMessage {
	msgs := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: "system prompt"},
		{Role: llm.RoleUser, Content: "first user message about alpha-module"},
	}
	for i := 0; i < 8; i++ {
		msgs = append(msgs, llm.ChatMessage{
			Role:    llm.RoleTool,
			Content: "tool output block " + fmt.Sprintf("%02d", i) + " referencing alpha-module helpers",
		})
	}
	msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: "latest question about alpha-module"})
	return msgs
}

// selPinConfig builds the C8 SelectionConfig with contract defaults.
func selPinConfig() SelectionConfig {
	return SelectionConfig{
		Enabled:             true,
		BudgetTokens:        24000,
		IdentifierMinLen:    4,
		JaccardStale:        0.5,
		DependencyExpansion: 0.1,
		Lambda:              0.5,
	}
}

// TestSelectionDeterminism (leaf 01 T4a): identical history + query +
// marks always produce identical indices. Run with -count=10.
func TestSelectionDeterminism(t *testing.T) {
	msgs := selPinMessages()
	cfg := selPinConfig()
	first := SelectBlocks(msgs, cfg, "alpha-module", nil)
	if len(first) == 0 {
		t.Fatal("SelectBlocks returned zero indices")
	}
	for run := 0; run < 10; run++ {
		got := SelectBlocks(msgs, cfg, "alpha-module", nil)
		if len(got) != len(first) {
			t.Fatalf("run %d: index count drifted: %d vs %d", run, len(got), len(first))
		}
		for i := range got {
			if got[i] != first[i] {
				t.Fatalf("run %d: index %d drifted: %d vs %d (determinism violated)", run, i, got[i], first[i])
			}
		}
	}
}

// TestSelectionTieBreak (leaf 01 T4b): equal-score candidates break to
// the EARLIER index. Proven via the importance channel zero-value path
// (lexical-only) with symmetric content: identical tool blocks (the
// superset case would order by query overlap; here every candidate ties
// so chronological order wins).
func TestSelectionTieBreak(t *testing.T) {
	msgs := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: "system prompt"},
		{Role: llm.RoleUser, Content: "explore the widget-framework"},
	}
	// Five IDENTICAL tool blocks: equal tokens, equal IDF overlap, equal
	// importance (absent) — pure tie. A tiny budget forces drops and the
	// survivor set must be the EARLIEST indices.
	for i := 0; i < 5; i++ {
		msgs = append(msgs, llm.ChatMessage{
			Role:    llm.RoleTool,
			Content: "tool dump widget-framework internals",
		})
	}
	msgs = append(msgs, llm.ChatMessage{Role: llm.RoleUser, Content: "now summarize widget-framework"})
	cfg := selPinConfig()
	// Protected set spends ~23 tokens (system 4 + two users); a budget
	// sized to admit EXACTLY ONE 12-token tool block forces one drop
	// among five tied candidates — the survivor must be the EARLIEST.
	cfg.BudgetTokens = 35
	got := SelectBlocks(msgs, cfg, "widget-framework", nil)
	picked := map[int]bool{}
	for _, i := range got {
		picked[i] = true
	}
	if !picked[2] {
		t.Fatalf("tie-break: expected the EARLIEST tied candidate (index 2) to win the one-slot budget, got %v", got)
	}
	for i := 3; i <= 6; i++ {
		if picked[i] {
			t.Fatalf("tie-break violated: tied candidate %d picked alongside the earlier index 2 (earlier must win under budget): %v", i, got)
		}
	}
}

// TestEditWriteToolList (leaf 01 T4c): pins the enumerated edit/write
// tool list from internal/tools/builtin. A registry-side rename or
// addition must update EditWriteToolNames in the same commit.
func TestEditWriteToolList(t *testing.T) {
	want := []string{"file_edit", "file_write"}
	if len(EditWriteToolNames) != len(want) {
		t.Fatalf("edit/write tool list drifted: %v (want %v)", EditWriteToolNames, want)
	}
	for i, n := range want {
		if EditWriteToolNames[i] != n {
			t.Fatalf("edit/write tool list drifted at %d: %q (want %q)", i, EditWriteToolNames[i], n)
		}
	}
	if !IsEditWriteTool("file_write") || !IsEditWriteTool("file_edit") {
		t.Fatal("IsEditWriteTool misses a pinned name")
	}
	if IsEditWriteTool("file_read") || IsEditWriteTool("spreadsheet_write") {
		t.Fatal("IsEditWriteTool claims a non-edit/write tool")
	}
}

// TestSuperseded (leaf 02 T1, appended here — no new test files): the
// blockscore.Superseded table pin. Run with -count=10.
func TestSuperseded(t *testing.T) {
	mk := func(content string, raw int, class string, files ...string) blockscore.IdentifierInfo {
		info := blockscore.ExtractIdentifiers(content, 4)
		info.RawTokens = raw
		info.ToolClass = class
		for _, f := range files {
			info.Files[f] = struct{}{}
		}
		return info
	}
	cases := []struct {
		name    string
		earlier blockscore.IdentifierInfo
		later   blockscore.IdentifierInfo
		want    bool
	}{
		{
			// Exactly-half boundary: later shares ALL of its two
			// identifiers with the earlier four-token set -> inter 2,
			// union 4, Jaccard exactly 0.5 — inclusive boundary counts.
			name:    "boundary-exactly-half-counts",
			earlier: mk("alpha beta gamma delta", 10, ""),
			later:   mk("alpha beta", 30, ""), // volume dominance
			want:    true,
		},
		{
			name:    "below-threshold-no-dominance",
			earlier: mk("alpha beta gamma delta", 10, ""),
			later:   mk("alpha epsilon zeta eta", 12, ""), // Jaccard 0.2, no dominance
			want:    false,
		},
		{
			// File-rewrite case: same file re-edited, overlap high,
			// edit/write class dominance arm fires even at equal volume.
			name:    "file-rewrite-editwrite-class",
			earlier: mk("handler.go parse handler logic", 10, ""),
			later:   mk("handler.go parse handler logic rewritten", 11, "edit_write", "handler.go"),
			want:    true,
		},
		{
			// Identical blocks: Jaccard 1.0 but dominance FAILS (equal
			// volume, no class/file arm) -> NOT superseded.
			name:    "identical-blocks-not-superseded",
			earlier: mk("alpha beta gamma delta", 10, ""),
			later:   mk("alpha beta gamma delta", 10, ""),
			want:    false,
		},
		{
			// Overlap without dominance: same tokens, later SHORTER.
			name:    "overlap-no-volume-dominance",
			earlier: mk("alpha beta gamma delta", 20, ""),
			later:   mk("alpha beta gamma delta", 20, ""),
			want:    false,
		},
	}
	for run := 0; run < 10; run++ {
		for _, tc := range cases {
			if got := blockscore.Superseded(tc.earlier, tc.later); got != tc.want {
				t.Fatalf("run %d case %s: Superseded = %v, want %v", run, tc.name, got, tc.want)
			}
		}
	}
}

// TestStaleRevivalClears (leaf 02 T3): a query naming a stale block's
// identifiers (overlap >= 0.5 with the QUERY) clears the mark before
// scoring; marks never delete text.
func TestStaleRevivalClears(t *testing.T) {
	conv := NewConversation()
	conv.AddUserMessage("first user message about alpha-module")
	conv.AddToolResult("call-1", "tool output block 00 referencing alpha-module helpers")
	conv.AddToolResult("call-2", "tool output block 00 referencing alpha-module helpers with more verbose duplicate content appended")
	conv.AddUserMessage("latest question about alpha-module")

	conv.ComputeSupersessionMarks(4, 0.5)
	if len(conv.StaleSet()) == 0 {
		t.Fatal("mark pass found no stale block; supersession detection is inert")
	}
	for idx := range conv.StaleSet() {
		if idx < 0 || idx >= conv.Len() {
			t.Fatalf("stale index %d out of range", idx)
		}
	}
	// Marks never delete text (tool results are stored fenced — compare
	// against the CURRENT stored bytes, before vs after).
	msgs := conv.messageSliceUnsafe()
	beforeStale := msgs[1].Content
	if beforeStale == "" {
		t.Fatal("expected fenced tool result content")
	}

	// Revival: query naming the stale block's identifiers.
	qt := blockscore.TokenizerLowerWords("tool output block alpha-module helpers")
	cleared := conv.ReviveStaleByQuery(qt, 0.5, 4)
	if len(cleared) == 0 {
		t.Fatal("revival cleared nothing; revival-beats-staleness missing")
	}
	if len(conv.StaleSet()) != 0 {
		t.Fatalf("stale set not fully cleared: %v", conv.StaleSet())
	}
	// Text still intact after revival.
	msgs = conv.messageSliceUnsafe()
	if msgs[1].Content != beforeStale {
		t.Fatal("revival altered stored text")
	}

	// Unrelated query revives nothing.
	conv.ComputeSupersessionMarks(4, 0.5)
	if len(conv.StaleSet()) == 0 {
		t.Fatal("second mark pass found nothing")
	}
	if got := conv.ReviveStaleByQuery(blockscore.TokenizerLowerWords("completely unrelated procurement latency"), 0.5, 4); got != nil {
		t.Fatalf("unrelated query revived stale blocks: %v", got)
	}
}

// TestDeriveEdges (leaf 03 T1): the dependency-edge derivation pin.
// First-appearance rule: an identifier contributes the edge (first-block,
// this-block) ONLY when it was FIRST seen in that earlier block; degree
// cap 8; output sorted by (FromIdx, ToIdx); deterministic across runs.
// Run with -count=10.
func TestDeriveEdges(t *testing.T) {
	mk := func(content string) blockscore.IdentifierInfo {
		return blockscore.ExtractIdentifiers(content, 4)
	}
	// Block 0 introduces alpha-module; block 1 cites it; block 2
	// introduces nothing new (alpha-module first seen in 0 -> 0->2);
	// block 3 introduces zeta-package only.
	blocks := []blockscore.IdentifierInfo{
		mk("alpha-module helpers"),
		mk("alpha-module verification"),
		mk("alpha-module helpers"),
		mk("zeta-package internals"),
	}
	edges := blockscore.DeriveEdges(blocks, 8)
	want := []blockscore.Edge{{FromIdx: 0, ToIdx: 1}, {FromIdx: 0, ToIdx: 2}}
	if len(edges) != len(want) {
		t.Fatalf("DeriveEdges = %v, want %v", edges, want)
	}
	for i, e := range edges {
		if e != want[i] {
			t.Fatalf("DeriveEdges[%d] = %v, want %v", i, e, want[i])
		}
	}
	for run := 0; run < 10; run++ {
		got := blockscore.DeriveEdges(blocks, 8)
		if len(got) != len(want) {
			t.Fatalf("run %d: edge count drifted", run)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("run %d: edge %d drifted: %v vs %v", run, i, got[i], want[i])
			}
		}
	}

	// First-appearance discipline: identifier in blocks 0 AND 1; block 2
	// cites it — the edge must name block 0 (the FIRST appearance), never
	// block 1.
	dup := []blockscore.IdentifierInfo{
		mk("shared-identifier-analysis"),
		mk("shared-identifier-analysis"),
		mk("shared-identifier-analysis"),
	}
	got := blockscore.DeriveEdges(dup, 8)
	for _, e := range got {
		if e.ToIdx == 2 && e.FromIdx != 0 {
			t.Fatalf("first-appearance violated: edge %v cites block 2 to block %d, want 0", e, e.FromIdx)
		}
	}

	// Degree cap: 10 distinct earlier blocks, one hub citing them all.
	hub := []blockscore.IdentifierInfo{mk("hub-one"), mk("hub-two"), mk("hub-three"),
		mk("hub-four"), mk("hub-five"), mk("hub-six"), mk("hub-seven"),
		mk("hub-eight"), mk("hub-nine"), mk("hub-ten"),
		mk("hub-one hub-two hub-three hub-four hub-five hub-six hub-seven hub-eight hub-nine hub-ten")}
	capped := blockscore.DeriveEdges(hub, 8)
	perSource := map[int]int{}
	for _, e := range capped {
		perSource[e.FromIdx]++
	}
	for src, deg := range perSource {
		if deg > 8 {
			t.Fatalf("degree cap violated: block %d has %d outgoing edges", src, deg)
		}
	}

	// Empty input, no edges.
	if got := blockscore.DeriveEdges(nil, 8); got != nil {
		t.Fatalf("DeriveEdges(nil) = %v, want nil", got)
	}
	if got := blockscore.DeriveEdges([]blockscore.IdentifierInfo{mk("solo-identifier")}, 8); got != nil {
		t.Fatalf("DeriveEdges(single block) = %v, want nil", got)
	}
}

// TestSelectionDependencyExpansion (leaf 03 T3 behaviors, no new test
// files): one-hop-only expansion under the (1+delta) budget with stale
// exclusion — driven through SelectBlocks + WithSelectionEdges.
func TestSelectionDependencyExpansion(t *testing.T) {
	// History: 0 system, 1 user, 2 tool (dep-alpha source), 3 tool
	// (unrelated fill), 4 tool (cites dep-alpha), 5 user query.
	msgs := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: "system prompt"},
		{Role: llm.RoleUser, Content: "explore dep-alpha"},
		{Role: llm.RoleTool, Content: "tool output dep-alpha helpers"},
		{Role: llm.RoleTool, Content: "tool output unrelated filler content"},
		{Role: llm.RoleTool, Content: "tool output dep-alpha follow-up verification"},
		{Role: llm.RoleUser, Content: "latest question about dep-alpha"},
	}
	// Tiny budget: only the newest tool block (4) packs; block 2 (the
	// dependency source) stays out until the edge pulls it.
	cfg := SelectionConfig{
		Enabled:             true,
		BudgetTokens:        60, // protected ~30 + one tool block ~12
		IdentifierMinLen:    4,
		JaccardStale:        0.5,
		DependencyExpansion: 0.1,
		Lambda:              0.5,
	}
	edges := []blockscore.Edge{{FromIdx: 2, ToIdx: 4}}
	got := SelectBlocks(msgs, WithSelectionEdges(cfg, edges), "dep-alpha", nil)
	picked := map[int]bool{}
	for _, i := range got {
		picked[i] = true
	}
	if !picked[2] {
		t.Fatalf("dependency revival: predecessor 2 not pulled by the seed edge (2->4), got %v", got)
	}

	// One hop only: a chain 2->4->? must not pull block 2 when the seed
	// is 4's successor... expressed here as: an edge whose FromIdx is a
	// newly-added block does not fire a second round. Chain edges
	// (0-based: 3 tool cites 2's identifiers; 4 cites 3's).
	chainMsgs := []llm.ChatMessage{
		{Role: llm.RoleSystem, Content: "system prompt"},
		{Role: llm.RoleUser, Content: "explore chain-alpha"},
		{Role: llm.RoleTool, Content: "tool output chain-alpha source"},
		{Role: llm.RoleTool, Content: "tool output chain-alpha source mid"},
		{Role: llm.RoleTool, Content: "tool output chain-alpha source mid tail"},
		{Role: llm.RoleUser, Content: "latest question about chain-alpha"},
	}
	chainEdges := []blockscore.Edge{{FromIdx: 2, ToIdx: 3}, {FromIdx: 3, ToIdx: 4}}
	cfg.BudgetTokens = 60
	got = SelectBlocks(chainMsgs, WithSelectionEdges(cfg, chainEdges), "chain-alpha", nil)
	picked = map[int]bool{}
	for _, i := range got {
		picked[i] = true
	}
	// Seed 4 pulls one hop to 3. Block 2 is reachable only through 3 —
	// the one-hop rule means 3 is NOT a seed, so 2 must stay out unless
	// the budget itself packed it (it cannot at 60 tokens under the same
	// ranking as above).
	if picked[2] {
		t.Fatalf("one-hop violated: block 2 pulled transitively via block 3 (newly added are not seeds), got %v", got)
	}

	// Budget enforced cumulatively: delta 0 means the expansion may not
	// exceed BudgetTokens at all.
	cfg.BudgetTokens = 45
	cfg.DependencyExpansion = 0
	got = SelectBlocks(msgs, WithSelectionEdges(cfg, edges), "dep-alpha", nil)
	total := 0
	for _, i := range got {
		total += len(msgs[i].Content) / 3
	}
	limit := int(float64(cfg.BudgetTokens) * 1.0)
	if total > limit {
		t.Fatalf("delta budget violated: selected %d tokens > (1+0)*%d for %v", total, cfg.BudgetTokens, got)
	}

	// Stale predecessors excluded: mark 2 stale via the private carrier
	// field (same-package test); the edge must not pull it.
	cfg.BudgetTokens = 60
	cfg.DependencyExpansion = 0.1
	cfg.staleMarks = map[int]struct{}{2: {}}
	got = SelectBlocks(msgs, WithSelectionEdges(cfg, edges), "dep-alpha", nil)
	for _, i := range got {
		if i == 2 {
			t.Fatalf("stale exclusion violated: stale predecessor 2 pulled by expansion, got %v", got)
		}
	}
}
