package session

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// TestReasoningStrippedFromProvider pins C-C1/T2: a stored-reasoning row
// reloaded into provider-bound history never carries its reasoning. The
// store retains Message.Reasoning, but history assembly (AssembleBranch)
// maps only role/content, the resulting llm.ChatMessage has no reasoning
// field, and llm.StripThinking remains the conversation-restore choke
// point for inline thinking blocks.
func TestReasoningStrippedFromProvider(t *testing.T) {
	store, _ := testHelper(t)
	defer store.Close()

	sess, err := store.Create("strip-test")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	parentID := int64(0)
	if err := store.SaveMessages(sess.ID, []Message{
		{Role: "user", Content: "question", Timestamp: now, EntryType: "message"},
	}); err != nil {
		t.Fatalf("SaveMessages user: %v", err)
	}
	rows, err := store.GetMessages(sess.ID, 0, 100)
	if err != nil || len(rows) != 1 {
		t.Fatalf("GetMessages user: %v (len %d)", err, len(rows))
	}
	parentID = rows[0].ID
	if err := store.SaveMessages(sess.ID, []Message{
		{
			Role:      "assistant",
			Content:   "<think>inline hidden reasoning</think>Visible answer.",
			Reasoning: "stored separate-channel reasoning",
			Timestamp: now.Add(time.Second),
			ParentID:  &parentID,
			EntryType: "message",
		},
	}); err != nil {
		t.Fatalf("SaveMessages assistant: %v", err)
	}

	rows, err = store.GetMessages(sess.ID, 0, 100)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("GetMessages len = %d, want 2", len(rows))
	}
	// The store DOES retain reasoning...
	if rows[1].Reasoning != "stored separate-channel reasoning" {
		t.Fatalf("store did not retain reasoning: %q", rows[1].Reasoning)
	}

	// ...but provider-bound history assembly maps only role/content.
	history := AssembleBranchForMessages(store, rows)
	if len(history) != 2 {
		t.Fatalf("AssembleBranchForMessages len = %d, want 2", len(history))
	}
	// ...but provider-bound history assembly maps only role/content; the
	// Conversation restore choke point applies llm.StripThinking to every
	// assistant message before it reaches the provider.
	strippedHistory := make([]llm.ChatMessage, 0, len(history))
	for _, m := range history {
		if m.Role == llm.RoleAssistant {
			m.Content = llm.StripThinking(m.Content)
			if m.Content != "Visible answer." {
				t.Errorf("history content after StripThinking = %q, want %q", m.Content, "Visible answer.")
			}
			dict := m.ToOpenAIDict()
			if _, hasReasoning := dict["reasoning"]; hasReasoning {
				t.Errorf("provider wire dict carries reasoning key: %v", dict)
			}
			b, err := json.Marshal(dict)
			if err != nil {
				t.Fatalf("marshal wire dict: %v", err)
			}
			wire := string(b)
			if strings.Contains(wire, "reasoning") {
				t.Errorf("provider wire dict leaked reasoning: %s", wire)
			}
			if strings.Contains(wire, "stored separate-channel reasoning") {
				t.Errorf("provider wire dict leaked stored reasoning text: %s", wire)
			}
		}
		strippedHistory = append(strippedHistory, m)
	}

	// The provider-bound history marshals without any reasoning key or
	// stored reasoning text.
	hb, err := json.Marshal(strippedHistory)
	if err != nil {
		t.Fatalf("marshal history: %v", err)
	}
	if strings.Contains(string(hb), "reasoning") {
		t.Errorf("provider history JSON leaked reasoning: %s", hb)
	}
	if strings.Contains(string(hb), "stored separate-channel reasoning") {
		t.Errorf("provider history JSON leaked stored reasoning text: %s", hb)
	}

	// llm.StripThinking stays the choke point (unchanged).
	if got := llm.StripThinking("<think>r</think>reply"); got != "reply" {
		t.Errorf("llm.StripThinking = %q, want %q", got, "reply")
	}
}
