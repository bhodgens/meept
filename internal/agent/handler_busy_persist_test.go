package agent

// B-10 pin: a turn refused because another holder owns the session lease must
// still persist the user's message (and the refusal) so a later restore of the
// session does not drop a message the client already shows.

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/pkg/models"
)

func TestHandleRequest_SessionBusyPersistsUserMessage(t *testing.T) {
	store, err := session.NewSQLiteStore(filepath.Join(t.TempDir(), "sessions.db"), testLogger())
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sess, err := store.Create("busy-persist")
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// Another holder owns the turn lease, so this request is refused.
	rel, err := store.AcquireLease(context.Background(), sess.ID, session.LeaseKindTurn, "1111:other-inst", time.Minute)
	if err != nil {
		t.Fatalf("acquire lease: %v", err)
	}
	t.Cleanup(rel)

	msgBus := bus.New(nil, slogDiscardLogger())
	h := NewChatHandler(NewAgentLoop("test-session", "/tmp"), nil, msgBus, slogDiscardLogger())
	h.SetSessionStore(store)
	h.SetMessageSaver(store)

	payload, err := json.Marshal(ChatRequest{
		Message:        "are you still there?",
		ConversationID: sess.ConversationID,
		SessionID:      sess.ID,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	h.handleRequest(context.Background(), &models.BusMessage{
		ID:        "req-busy",
		Type:      models.MessageTypeRequest,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})

	msgs, err := store.GetMessages(sess.ID, 0, 20)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	var userMsg, refusal string
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Content, "are you still there?") {
			userMsg = m.Content
		}
		if m.Role == "assistant" && strings.Contains(m.Content, "session busy") {
			refusal = m.Content
		}
	}
	if userMsg == "" {
		t.Fatalf("refused turn lost the user message; persisted roles=%v (B-10)", msgRoles(msgs))
	}
	if refusal == "" {
		t.Fatalf("refused turn did not persist the refusal reply; persisted roles=%v", msgRoles(msgs))
	}
}

func msgRoles(msgs []session.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.Role+":"+m.Content)
	}
	return out
}
