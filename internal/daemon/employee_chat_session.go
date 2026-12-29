package daemon

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/employee"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
)

// withVoiceCallScope stamps the voice turn context with the bound session's
// canonical id and employee agent id (session-fidelity C-D1). A canonical
// session id already on ctx wins over conversationID; other scope fields
// (task/goal) are preserved.
func withVoiceCallScope(ctx context.Context, sessionID, conversationID, employeeID string) context.Context {
	scope := llm.CallScopeFromContext(ctx)
	if scope.SessionID == "" || strings.HasPrefix(scope.SessionID, "conv-") {
		switch {
		case sessionID != "" && !strings.HasPrefix(sessionID, "conv-"):
			scope.SessionID = sessionID
		case conversationID != "":
			scope.SessionID = conversationID
		}
	}
	if scope.AgentID == "" {
		scope.AgentID = employeeID
	}
	return llm.WithCallScope(ctx, scope)
}

// withEmployeeCallScope stamps an employee turn context with the standing
// employee session id and employee agent id (session-fidelity C-D1),
// preserving any task/goal scope already present.
func withEmployeeCallScope(ctx context.Context, sessionID, employeeID string) context.Context {
	scope := llm.CallScopeFromContext(ctx)
	if scope.SessionID == "" || strings.HasPrefix(scope.SessionID, "conv-") {
		scope.SessionID = sessionID
	}
	if scope.AgentID == "" {
		scope.AgentID = employeeID
	}
	return llm.WithCallScope(ctx, scope)
}

// ensureEmployeeChatSession makes sure the existing session store has a row
// for the standing employee chat session before Execute. A nil store is a
// no-op: the routing-funnel gate constructs an executor with no store and
// only checks the id passed to RunOnce. A store error is returned to the
// caller, which logs it and still runs the turn — a missing row must not
// panic and must not fail the turn.
func ensureEmployeeChatSession(store session.Store, employeeID string) error {
	if store == nil || employeeID == "" {
		return nil
	}
	sessionID := employee.EmployeeChatSessionID(employeeID)
	existing := store.Get(sessionID)
	if existing == nil {
		// Atomic C-A2 mint (2026-12-28): the standing row's name label and
		// employee origin land in ONE INSERT (no Ensure + SetOrigin second
		// write). conversation_id reuses the employee-scoped session id.
		created, err := session.CreateSession(context.Background(), store, session.CreateParams{
			ID:                   sessionID,
			Name:                 "employee " + employeeID,
			Origin:               session.OriginEmployee,
			CreateConversationID: false,
		})
		if err != nil {
			// A concurrent ensure may have won the insert; re-read before
			// failing (existing-row tolerance preserved).
			if raced := store.Get(sessionID); raced != nil {
				existing = raced
			} else {
				return err
			}
		} else {
			existing = created
		}
	}
	if existing != nil && existing.EmployeeID != employeeID {
		return store.SetEmployeeID(sessionID, employeeID)
	}
	return nil
}

// persistEmployeeExchange writes the user turn and assistant reply through
// the same session.Store.SaveMessages writer the chat handler uses
// (ChatHandler.persistExchange → messageSaver.SaveMessages, and the daemon
// wires that saver to the session store). RunOnce only updates the
// in-memory conversation on a throwaway clone, so this is the durable
// write. A nil store or a write error is logged and never fails the turn.
func persistEmployeeExchange(store session.Store, sessionID, employeeID, userMsg, reply string, logger *slog.Logger) {
	if store == nil || sessionID == "" {
		return
	}
	if userMsg == "" && reply == "" {
		return
	}

	now := time.Now().UTC()
	msgs := make([]session.Message, 0, 2)
	if userMsg != "" {
		msgs = append(msgs, session.Message{
			SessionID: sessionID,
			Role:      "user",
			Content:   userMsg,
			Timestamp: now,
			EntryType: "message",
			BranchID:  "main",
		})
	}
	if reply != "" {
		msgs = append(msgs, session.Message{
			SessionID: sessionID,
			Role:      "assistant",
			Content:   reply,
			Timestamp: now,
			EntryType: "message",
			BranchID:  "main",
			AgentID:   employeeID,
		})
	}
	if err := store.SaveMessages(sessionID, msgs); err != nil && logger != nil {
		logger.Warn("failed to persist employee chat exchange",
			"session_id", sessionID,
			"employee_id", employeeID,
			"error", err)
	}
}

func warnEmployeeSession(logger *slog.Logger, msg string, args ...any) {
	if logger == nil {
		return
	}
	logger.Warn(msg, args...)
}
