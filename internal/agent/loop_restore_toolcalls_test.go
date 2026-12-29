package agent

// Leaf 02 (wiring-followups-final): restore-with-tool-calls.
// buildConversationRestoreFn must re-attach persisted tool calls
// (GetToolCallsForMessages joined by message_id) to assistant ChatMessages
// during restore. These tests FAIL against the pre-leaf restore fn, which
// rebuilds role+content only (RED witnessed).

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toolCallRestoreStore extends fakeRestoreStore with the narrow
// GetToolCallsForMessages capability the restore fn consults (satisfied
// structurally by session.SQLiteStore; the fake mirrors the shape).
type toolCallRestoreStore struct {
	fakeRestoreStore
	callsByID   map[int64][]session.ToolCall
	fetchErr    error
	fetchCalled int
}

func (f *toolCallRestoreStore) GetToolCallsForMessages(messageIDs []int64) (map[int64][]session.ToolCall, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetchCalled++
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}
	out := make(map[int64][]session.ToolCall, len(messageIDs))
	for _, id := range messageIDs {
		if tcs, ok := f.callsByID[id]; ok {
			out[id] = tcs
		}
	}
	return out, nil
}

// newToolCallRestoreLoop wires the loop with the richer store; the restore
// fn must only use the tool-call join when the reader carries it.
func newToolCallRestoreLoop(t *testing.T, store *toolCallRestoreStore, limit int, responses ...*llm.Response) (*AgentLoop, *captureChatter) {
	t.Helper()
	chatter := newCaptureChatter(responses...)
	loop := NewAgentLoop("test-session", "/tmp",
		WithLLMChatter(chatter),
		WithLoopLogger(slogDiscardLogger()),
		WithAgentConfig(AgentConfig{MaxIterations: 10}),
	)
	require.NotNil(t, loop)
	loop.SetSessionStore(store, config.SessionConfig{RestoreMessageLimit: limit})
	return loop, chatter
}

// TestConversationRestore_AttachesToolCalls pins T1/T2's core: a persisted
// exchange whose assistant row carries two tool calls restores BOTH on the
// assistant ChatMessage (message_id join, seq order, llm.ToolCalls shape) and
// rebuilds the matching tool-result messages beside it (B-06: the result is
// persisted on the tool-call row, so restore can replay a paired — never
// dangling — call/result set).
func TestConversationRestore_AttachesToolCalls(t *testing.T) {
	store := &toolCallRestoreStore{fakeRestoreStore: *newFakeRestoreStore(), callsByID: map[int64][]session.ToolCall{}}
	store.seed("conv-tc-restore",
		session.Message{ID: 101, SessionID: "conv-tc-restore", Role: "user", Content: "clean the tmp dir", EntryType: "message"},
		session.Message{ID: 102, SessionID: "conv-tc-restore", Role: "assistant", Content: "", EntryType: entryTypeToolIteration},
	)
	store.callsByID[102] = []session.ToolCall{
		{MessageID: 102, ToolCallID: "call-a", ToolName: "shell", Arguments: `{"command":"ls /tmp"}`, Result: "a.txt", Seq: 0},
		{MessageID: 102, ToolCallID: "call-b", ToolName: "shell", Arguments: `{"command":"rm -rf /tmp/x"}`, Result: "removed", Seq: 1},
	}

	loop, _ := newToolCallRestoreLoop(t, store, 0, &llm.Response{Content: "ok", Model: "mock"})
	require.NotNil(t, loop.conversationRestoreFn)

	msgs, err := loop.conversationRestoreFn("conv-tc-restore")
	require.NoError(t, err)
	require.Len(t, msgs, 4, "user, assistant(calls), tool, tool")
	assistant := msgs[1]
	assert.Equal(t, llm.RoleAssistant, assistant.Role)
	require.Len(t, assistant.ToolCalls, 2, "restored assistant message lost its tool calls")
	assert.Equal(t, "call-a", assistant.ToolCalls[0].ID)
	assert.Equal(t, "shell", assistant.ToolCalls[0].Function.Name)
	assert.Equal(t, `{"command":"ls /tmp"}`, assistant.ToolCalls[0].Function.Arguments)
	assert.Equal(t, "call-b", assistant.ToolCalls[1].ID)
	// Each call is immediately followed by its own tool result.
	assert.Equal(t, llm.RoleTool, msgs[2].Role)
	assert.Equal(t, "call-a", msgs[2].ToolCallID)
	assert.Equal(t, "a.txt", msgs[2].Content)
	assert.Equal(t, llm.RoleTool, msgs[3].Role)
	assert.Equal(t, "call-b", msgs[3].ToolCallID)
	assert.Equal(t, "removed", msgs[3].Content)
	assert.Equal(t, 1, store.fetchCalled, "restore must consult the tool-call join")
}

// TestConversationRestore_DropsOrphanToolCalls pins B-06's repair: a restored
// assistant row whose tool calls carry NO persisted result cannot be replayed
// (there is no tool message to pair with it), so the orphan calls are dropped
// and the dependency-free iteration row is dropped with them.
// Revert probe: re-attaching every call regardless of result fails the
// "no dangling tool_call" assertion.
func TestConversationRestore_DropsOrphanToolCalls(t *testing.T) {
	store := &toolCallRestoreStore{fakeRestoreStore: *newFakeRestoreStore(), callsByID: map[int64][]session.ToolCall{}}
	store.seed("conv-tc-orphan",
		session.Message{ID: 401, SessionID: "conv-tc-orphan", Role: "user", Content: "go", EntryType: "message"},
		session.Message{ID: 402, SessionID: "conv-tc-orphan", Role: "assistant", Content: "", EntryType: entryTypeToolIteration},
		session.Message{ID: 403, SessionID: "conv-tc-orphan", Role: "assistant", Content: "all done", EntryType: "message"},
	)
	store.callsByID[402] = []session.ToolCall{
		{MessageID: 402, ToolCallID: "call-orphan", ToolName: "shell", Arguments: `{"command":"ls"}`, Seq: 0},
	}

	loop, _ := newToolCallRestoreLoop(t, store, 0, &llm.Response{Content: "ok", Model: "mock"})
	require.NotNil(t, loop.conversationRestoreFn)

	msgs, err := loop.conversationRestoreFn("conv-tc-orphan")
	require.NoError(t, err)
	require.Len(t, msgs, 2, "orphan-only iteration row must be dropped: user + final assistant")
	assert.Equal(t, llm.RoleUser, msgs[0].Role)
	assert.Equal(t, llm.RoleAssistant, msgs[1].Role)
	assert.Equal(t, "all done", msgs[1].Content)

	// No dangling tool_call: every assistant tool_call has a following tool
	// message carrying the same id.
	answered := map[string]bool{}
	for _, m := range msgs {
		if m.Role == llm.RoleTool {
			answered[m.ToolCallID] = true
		}
	}
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			assert.True(t, answered[tc.ID], "restored tool_call %q has no matching tool result (orphan)", tc.ID)
		}
	}
}

// TestConversationRestore_ToolCallsModelVisible pins the end-to-end half of
// T2: after restore, the fake-LLM request's rebuilt context carries the
// assistant tool-call record (the model sees what it once called).
func TestConversationRestore_ToolCallsModelVisible(t *testing.T) {
	store := &toolCallRestoreStore{fakeRestoreStore: *newFakeRestoreStore(), callsByID: map[int64][]session.ToolCall{}}
	store.seed("conv-tc-e2e",
		session.Message{ID: 201, SessionID: "conv-tc-e2e", Role: "user", Content: "run the deploy", EntryType: "message"},
		session.Message{ID: 202, SessionID: "conv-tc-e2e", Role: "assistant", Content: "", EntryType: entryTypeToolIteration},
	)
	store.callsByID[202] = []session.ToolCall{
		{MessageID: 202, ToolCallID: "call-e2e", ToolName: "deploy", Arguments: `{"target":"staging"}`, Result: "deployed to staging", Seq: 0},
	}

	loop, chatter := newToolCallRestoreLoop(t, store, 0, &llm.Response{Content: "done", Model: "mock"})
	_, err := loop.RunOnce(context.Background(), "did it finish?", "conv-tc-e2e")
	require.NoError(t, err)

	calls := chatter.allCalls()
	require.Len(t, calls, 1)
	var found bool
	for _, m := range calls[0] {
		if m.Role == llm.RoleAssistant {
			for _, tc := range m.ToolCalls {
				if tc.ID == "call-e2e" && tc.Function.Name == "deploy" {
					found = true
				}
			}
		}
	}
	assert.True(t, found, "model-visible context lost the restored tool-call record")
}

// TestConversationRestore_ToolCallFetchFailureBestEffort pins the
// best-effort rule: a join fetch error NEVER fails restore - messages come
// back without tool calls and the turn proceeds.
func TestConversationRestore_ToolCallFetchFailureBestEffort(t *testing.T) {
	store := &toolCallRestoreStore{
		fakeRestoreStore: *newFakeRestoreStore(),
		fetchErr:         errPersistInjected,
	}
	store.seed("conv-tc-err",
		session.Message{ID: 301, SessionID: "conv-tc-err", Role: "user", Content: "q", EntryType: "message"},
		session.Message{ID: 302, SessionID: "conv-tc-err", Role: "assistant", Content: "a", EntryType: "message"},
	)

	loop, chatter := newToolCallRestoreLoop(t, store, 0, &llm.Response{Content: "fine", Model: "mock"})
	resp, err := loop.RunOnce(context.Background(), "still there?", "conv-tc-err")
	require.NoError(t, err, "tool-call fetch failure must not break the turn")
	assert.Equal(t, "fine", resp)

	calls := chatter.allCalls()
	require.Len(t, calls, 1)
	var contents []string
	for _, m := range calls[0] {
		contents = append(contents, m.Content)
	}
	assert.Contains(t, contents, "q", "restored history survives the join failure")
	assert.Contains(t, contents, "still there?")
}

// TestConversationRestore_NoToolCallCapabilitySkips pins the narrow-reader
// shape: a reader WITHOUT GetToolCallsForMessages restores exactly as
// before (no panic, no calls, no tool calls).
func TestConversationRestore_NoToolCallCapabilitySkips(t *testing.T) {
	store := newFakeRestoreStore()
	store.seed("conv-no-cap",
		session.Message{ID: 401, SessionID: "conv-no-cap", Role: "user", Content: "q1", EntryType: "message"},
		session.Message{ID: 402, SessionID: "conv-no-cap", Role: "assistant", Content: "a1", EntryType: "message"},
	)

	loop := NewAgentLoop("test-session", "/tmp")
	loop.SetSessionStore(store, config.SessionConfig{RestoreMessageLimit: 0})
	require.NotNil(t, loop.conversationRestoreFn)

	msgs, err := loop.conversationRestoreFn("conv-no-cap")
	require.NoError(t, err)
	require.Len(t, msgs, 2)
	assert.Empty(t, msgs[1].ToolCalls)
}

// TestConversationRestore_TailCapDropsLeadingOrphanResult pins the reverse
// B-06 direction: the restore tail cap can cut a rebuilt (assistant call,
// tool result) pair in half, leaving a tool-role message with no call before
// it. The retained window must never start on a dangling tool result.
// Revert probe: removing the leading-result trim starts the history with the
// tool message and fails the assertion.
func TestConversationRestore_TailCapDropsLeadingOrphanResult(t *testing.T) {
	store := &toolCallRestoreStore{fakeRestoreStore: *newFakeRestoreStore(), callsByID: map[int64][]session.ToolCall{}}
	store.seed("conv-tc-cap",
		session.Message{ID: 601, SessionID: "conv-tc-cap", Role: "user", Content: "go", EntryType: "message"},
		session.Message{ID: 602, SessionID: "conv-tc-cap", Role: "assistant", Content: "", EntryType: entryTypeToolIteration},
		session.Message{ID: 603, SessionID: "conv-tc-cap", Role: "assistant", Content: "done", EntryType: "message"},
	)
	store.callsByID[602] = []session.ToolCall{
		{MessageID: 602, ToolCallID: "call-cap", ToolName: "shell", Arguments: `{"command":"ls"}`, Result: "out", Seq: 0},
	}

	// Full shape is user, assistant(call), tool, assistant = 4 messages. A
	// limit of 2 retains only (tool, assistant) — the call is cut off.
	loop, _ := newToolCallRestoreLoop(t, store, 2, &llm.Response{Content: "ok", Model: "mock"})
	msgs, err := loop.conversationRestoreFn("conv-tc-cap")
	require.NoError(t, err)
	require.NotEmpty(t, msgs)
	if msgs[0].Role == llm.RoleTool {
		t.Fatalf("restored history starts with a dangling tool result (B-06 reverse): %+v", msgs)
	}
	for _, m := range msgs {
		if m.Role == llm.RoleTool {
			t.Fatalf("tool result survived without its originating assistant call: %+v", msgs)
		}
	}
}
