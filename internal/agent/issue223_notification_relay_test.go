package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

// Issue #223: the notification surface interpolated the RAW payload
// Result/Error into notification cards while the chat reply path had
// already been routed through the relayUserFacingIfTyped seam (issue
// #185). A machine verdict (context-too-small, quota resets_at) reached
// the notification card as sanitized machine text instead of the
// actionable user sentence. These pins hold the notification sites to
// the same contract as the reply path.

// notificationCapture is a NotificationPublisher double that records
// every PublishSessionNotification call so tests can assert the card
// text the ChatHandler published.
type notificationCapture struct {
	messages []string
}

func (c *notificationCapture) PublishTaskNotification(taskID, agentID, notifType, title, message string) {
}

func (c *notificationCapture) PublishSessionNotification(sessionID, agentID, notifType, title, message string) {
	c.messages = append(c.messages, message)
}

func contextTooSmallVerdict() string {
	return (&llm.ContextTooSmallError{
		ProviderID:   "openai",
		ModelID:      "gpt-x",
		EstInput:     90000,
		Reserve:      4096,
		ContextLimit: 8192,
	}).Error()
}

func quotaResetVerdict() string {
	return (&llm.QuotaResetError{
		ProviderID: "openai",
		ModelID:    "gpt-x",
		Code:       "usage_limit_reached",
		ResetAt:    time.Date(2026, 12, 3, 18, 30, 0, 0, time.UTC),
	}).Error()
}

// taskCompletedFailedPayload builds the task.completed wire payload the
// producer publishes for a failed task, with the given failure text as
// "result".
func taskCompletedFailedPayload(t *testing.T, taskID, result string) *models.BusMessage {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"task_id":         taskID,
		"name":            "long conversation task",
		"completed_jobs":  0,
		"total_jobs":      1,
		"linked_sessions": []string{},
		"status":          "failed",
		"result":          result,
	})
	if err != nil {
		t.Fatalf("marshal task.completed payload: %v", err)
	}
	return &models.BusMessage{
		ID:        "tc-" + taskID,
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
}

// taskFailedPayload builds the task.failed wire payload with the given
// error text.
func taskFailedPayload(t *testing.T, taskID, errorText string) *models.BusMessage {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"task_id":         taskID,
		"name":            "long conversation task",
		"failed_jobs":     1,
		"completed_jobs":  0,
		"total_jobs":      2,
		"linked_sessions": []string{},
		"error":           errorText,
	})
	if err != nil {
		t.Fatalf("marshal task.failed payload: %v", err)
	}
	return &models.BusMessage{
		ID:        "tf-" + taskID,
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
}

// TestIssue223_TaskCompletedNotificationMapsMachineVerdict (pin a): a
// task-completed event whose payload Result is a machine verdict
// (sanitized context-too-small shape) produces a notification carrying
// the mapped actionable user sentence, not the raw machine text.
//
// RED-PROOF: reverting the seam call (publishing payload.Result raw)
// makes the card carry the "llm: request does not fit ... est_input=90000
// context_limit=8192" verdict verbatim, and this assertion fails.
func TestIssue223_TaskCompletedNotificationMapsMachineVerdict(t *testing.T) {
	h := newTestChatHandlerWithBus(t)
	capture := &notificationCapture{}
	h.SetNotificationPublisher(capture)

	// The producer's real chain: runStepJob wraps the verdict with
	// "agent execution failed: %w", tactical.go truncates it into the
	// task.completed payload "result".
	relayText := truncateString(firstLine("agent execution failed: "+contextTooSmallVerdict()), 400)

	h.handleTaskCompleted(taskCompletedFailedPayload(t, "task-223-a", relayText))

	if len(capture.messages) == 0 {
		t.Fatal("no notification published for the failed task.completed event")
	}
	for _, msg := range capture.messages {
		if !strings.Contains(msg, ErrSentenceContextTooSmall) {
			t.Errorf("notification card = %q, want it to carry the actionable context-too-small sentence", msg)
		}
		if strings.Contains(msg, "est_input=90000") || strings.Contains(msg, "llm: request does not fit") {
			t.Errorf("notification card = %q, machine verdict leaked raw into the card", msg)
		}
	}
}

// TestIssue223_TaskFailedNotificationRestoresQuotaResetAt (pin b): a
// task.failed event whose payload Error is a quota resets_at verdict
// produces a notification with the quota-reset user sentence, and the
// typed cause (ResetAt) restores through relayCause — exactly the
// classifier the consumer lanes use.
//
// RED-PROOF: reverting the seam call makes the card carry the raw
// "quota limit exceeded: provider=... resets_at=..." verdict, and the
// relayCause-derived ResetAt below is only recoverable because the same
// seam the reply path uses fired on the notification text.
func TestIssue223_TaskFailedNotificationRestoresQuotaResetAt(t *testing.T) {
	h := newTestChatHandlerWithBus(t)
	capture := &notificationCapture{}
	h.SetNotificationPublisher(capture)

	quotaVerdict := quotaResetVerdict()
	h.handleTaskFailed(taskFailedPayload(t, "task-223-b", "agent execution failed: "+quotaVerdict))

	if len(capture.messages) == 0 {
		t.Fatal("no notification published for the task.failed event")
	}
	// The card carries the actionable quota sentence (UserMessage copy),
	// never the raw machine shape.
	want := "quota limit reached"
	for _, msg := range capture.messages {
		if !strings.Contains(msg, want) {
			t.Errorf("notification card = %q, want it to carry the quota-reset user sentence (%q)", msg, want)
		}
		if strings.Contains(msg, "resets_at=") {
			t.Errorf("notification card = %q, raw resets_at machine field leaked into the card", msg)
		}
	}

	// ResetAt restores through relayCause — the same typed restore the
	// notification seam uses; the consumer park lane classifies with it.
	cause := relayCause(quotaVerdict)
	qe, ok := llm.AsQuotaResetError(cause)
	if !ok {
		t.Fatalf("relayCause(quota verdict) did not restore the typed QuotaResetError")
	}
	wantReset := time.Date(2026, 12, 3, 18, 30, 0, 0, time.UTC)
	if !qe.ResetAt.Equal(wantReset) {
		t.Errorf("ResetAt = %v, want %v — resets_at must restore through relayCause", qe.ResetAt, wantReset)
	}
}

// TestIssue223_SentinelVerdictSurvivesTruncation (pin c): a
// sentinel-prefixed machine verdict longer than 400 chars survives the
// publish path INTACT — the 400-char/first-line cut must not bite
// verdict-bearing text, or the resets_at tail (and every structured
// field) is lost downstream.
func TestIssue223_SentinelVerdictSurvivesTruncation(t *testing.T) {
	long := quotaResetVerdict() + strings.Repeat(" detail filler.", 40)
	if len(long) <= 400 {
		t.Fatalf("test premise: verdict text %d chars must exceed 400", len(long))
	}
	// Wrap it the way a producer does (producer prefix carries the
	// sentinel INSIDE, so containment — not a prefix — is what matters).
	wrapped := "agent execution failed: " + long

	got := relayFailureTextForPublish(wrapped)
	if got != wrapped {
		t.Errorf("sentinel verdict lost bytes through the publish path: got %d chars, want the full %d-char wrapped verdict intact", len(got), len(wrapped))
	}
	if !strings.Contains(got, "resets_at=") {
		t.Errorf("resets_at tail lost through the publish path — quota restore would degrade")
	}
	// And the typed cause still restores from the published text.
	if !llm.IsQuotaResetError(relayCause(got)) {
		t.Error("published text lost the typed quota classification")
	}
}

// TestIssue223_OrdinaryTextStillTruncates (pin d): ordinary (non-sentinel)
// 1000-char text still truncates to 400 through the same publish path —
// the sentinel exemption does not widen the display cap for prose.
func TestIssue223_OrdinaryTextStillTruncates(t *testing.T) {
	long := strings.Repeat("x", 1000)
	got := relayFailureTextForPublish(long)
	if got != truncateString(long, 400) {
		t.Errorf("ordinary 1000-char text = %d chars, want the 400-char display truncation", len(got))
	}
	// First-line cut still applies to multi-line prose.
	multi := "first line\n" + strings.Repeat("y", 1000)
	if got := relayFailureTextForPublish(multi); got != truncateString("first line", 400) {
		t.Errorf("multi-line prose = %q, want the 400-char first-line cut", got)
	}
}
