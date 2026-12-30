package session

// Test gate 03-threads-backend-removal/00T (C6: thread subsystem removal).
//
// RED intent: the session handler still dispatches the five
// session.thread.* RPC topics and answers them with a normal result
// envelope (or, for malformed requests, a domain error). After removal the
// topics must fall through to the handler's unknown-topic error.
//
// Compile-safe both before and after removal: the test only drives the
// handler over the bus and never references Thread types or thread store
// methods.

import (
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/pkg/models"
)

func TestThreadRPCTopicsAbsent(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	store := NewMemoryStore(logger)
	msgBus := bus.New(nil, logger)
	defer msgBus.Close()

	sess, err := store.Create("thread-rpc-gate")
	if err != nil {
		t.Fatalf("create seed session: %v", err)
	}

	h := NewHandler(store, msgBus, logger)
	sub := msgBus.Subscribe("thread-rpc-gate-sub", "session.result")
	defer msgBus.Unsubscribe(sub)

	callTopic := func(t *testing.T, topic string, payload map[string]any) (map[string]any, error) {
		t.Helper()
		body, mErr := json.Marshal(payload)
		if mErr != nil {
			t.Fatalf("marshal payload for %s: %v", topic, mErr)
		}
		msg := &models.BusMessage{
			ID:      "gate-req-" + topic,
			Topic:   topic,
			Payload: body,
		}
		h.handleMessage(topic, msg)
		select {
		case rep := <-sub.Channel:
			var resp map[string]any
			if uErr := json.Unmarshal(rep.Payload, &resp); uErr != nil {
				t.Fatalf("%s: decode reply %q: %v", topic, string(rep.Payload), uErr)
			}
			return resp, nil
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: no session.result reply on the bus", topic)
			return nil, nil
		}
	}

	// Seed one thread through the (to-be-removed) topic so follow-up topics
	// carry valid ids and succeed on the pre-removal tree.
	resp, err := callTopic(t, "session.thread.new", map[string]any{
		"session_id":   sess.ID,
		"topic_label":  "gate",
		"conversation": sess.ConversationID,
	})
	threadID, _ := resp["id"].(string)
	if threadID == "" {
		threadID = "thread-gate-missing"
	}
	if err != nil {
		t.Fatalf("session.thread.new: %v", err)
	}

	cases := []struct {
		topic   string
		payload map[string]any
	}{
		{"session.thread.new", map[string]any{"session_id": sess.ID, "topic_label": "gate2"}},
		{"session.thread.list", map[string]any{"session_id": sess.ID}},
		{"session.thread.switch", map[string]any{"session_id": sess.ID, "thread_id": threadID}},
		{"session.thread.current", map[string]any{"session_id": sess.ID}},
		{"session.thread.delete", map[string]any{"session_id": sess.ID, "thread_id": threadID}},
	}

	for _, tc := range cases {
		reply, callErr := callTopic(t, tc.topic, tc.payload)
		if callErr != nil {
			t.Fatalf("%s: %v", tc.topic, callErr)
		}
		if _, hasError := reply["error"]; !hasError {
			t.Errorf("topic %q is still handled by the session RPC handler (reply %v); it must be an unknown topic", tc.topic, reply)
		}
	}
}
