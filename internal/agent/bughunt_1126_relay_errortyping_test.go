package agent

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/pkg/models"
)

// Bughunt 2026-11-24 M8 (issue #185): the task-relay boundary funneled a
// STRING through UserFacingError — handleTaskCompleted did
// UserFacingError(errors.New(relayError)) on text taken off JSON — so every
// typed classifier lane (llm.IsContextTooSmall / llm.IsTierFloorError use
// errors.As; quota and empty use errors.Is) saw a bare errorString and
// died. The user saw the sanitized machine text instead of the actionable
// sentence. RelayError+relayCause restore the typed cause from the
// machine-sentinel prefix so the classifiers fire across the string hop.

func TestRelayErrorRestoresTypedCauseForClassifiers(t *testing.T) {
	// A real verdict rendered exactly as llm.ContextTooSmallError renders it.
	verdict := (&llm.ContextTooSmallError{
		ProviderID:   "openai",
		ModelID:      "gpt-x",
		EstInput:     90000,
		Reserve:      4096,
		ContextLimit: 8192,
	}).Error()

	// RED at HEAD: errors.New(verdict) is a bare errorString, so
	// IsContextTooSmall is false and UserFacingError returns the raw
	// machine text, not ErrSentenceContextTooSmall.
	if llm.IsContextTooSmall(errors.New(verdict)) {
		t.Fatal("premise broken: a bare errorString classifies as context-too-small")
	}

	// GREEN: the relay wrapper restores the type.
	re := &RelayError{Text: verdict, Cause: relayCause(verdict)}
	if !llm.IsContextTooSmall(re) {
		t.Fatalf("IsContextTooSmall = false for relayed verdict %q — M8 typing still lost", verdict)
	}
	var te *llm.ContextTooSmallError
	if !errors.As(re, &te) {
		t.Fatal("errors.As could not recover the typed verdict through RelayError")
	}
	if got, _ := llm.AsContextTooSmall(re); got == nil {
		t.Fatal("llm.AsContextTooSmall returned nil through RelayError")
	}

	// User copy is the actionable sentence, never the machine internals.
	sentence := UserFacingError(re)
	if sentence != ErrSentenceContextTooSmall {
		t.Errorf("UserFacingError = %q, want the context-too-small sentence", sentence)
	}
	if !strings.Contains(sentence, "session") {
		t.Errorf("sentence %q does not read as actionable copy", sentence)
	}
}

// TestRelayCauseRestoresWrappedProductionShape pins the fixwave 2026-11-27
// M6 fix (bughunt A-4): every production producer of a failed task's relayed
// result WRAPS the verdict before it reaches this seam, so relayCause must
// restore the typed cause from the wrapped shape, not only from the bare
// sentinel prefix. Each producer prefix is the real fmt.Errorf wrap text:
// daemon/components.go "agent execution failed: %w",
// tactical.go "step X has validation error:" / "reviewer error: ",
// planner "planning failed: ".
func TestRelayCauseRestoresWrappedProductionShape(t *testing.T) {
	verdict := (&llm.ContextTooSmallError{
		ProviderID:   "openai",
		ModelID:      "gpt-x",
		EstInput:     90000,
		Reserve:      4096,
		ContextLimit: 8192,
	}).Error()
	for _, producer := range []string{
		"agent execution failed: ",
		"step stp-1 has validation error: ",
		"reviewer error: ",
		"planning failed: ",
	} {
		text := producer + verdict
		cause := relayCause(text)
		if !llm.IsContextTooSmall(cause) {
			t.Errorf("relayCause(%q) lost the context-too-small typing", text)
			continue
		}
		var te *llm.ContextTooSmallError
		if !errors.As(cause, &te) {
			t.Errorf("relayCause(%q) did not recover the typed verdict", text)
			continue
		}
		// Numeric fields parse from the wrapped tail, not fabricated.
		if te.EstInput != 90000 || te.ContextLimit != 8192 || te.ProviderID != "openai" || te.ModelID != "gpt-x" {
			t.Errorf("relayCause(%q) fields = %+v, want parsed provider/model/est_input/context_limit", text, te)
		}
		// And through the full relay wrapper the user still gets the
		// actionable sentence.
		if s := UserFacingError(&RelayError{Text: text, Cause: cause}); s != ErrSentenceContextTooSmall {
			t.Errorf("UserFacingError(%q) = %q, want the context-too-small sentence", text, s)
		}
	}
}

// TestRelayErrorTierFloorQuotaEmpty: the other three sentinel shapes
// restore typing and their user sentences.
func TestRelayErrorTierFloorQuotaEmpty(t *testing.T) {
	tier := (&llm.TierFloorError{ProviderID: "p", ModelID: "m", Depth: 3, Limit: 2}).Error()
	re := &RelayError{Text: tier, Cause: relayCause(tier)}
	if !llm.IsTierFloorError(re) {
		t.Errorf("IsTierFloorError = false for relayed tier-floor text %q", tier)
	}
	if got := UserFacingError(re); got != ErrSentenceTierFloor {
		t.Errorf("UserFacingError(tier) = %q, want the tier-floor sentence", got)
	}

	quota := llm.ErrAllModelsQuotaBlocked.Error()
	reQ := &RelayError{Text: quota, Cause: relayCause(quota)}
	if !errors.Is(reQ, llm.ErrAllModelsQuotaBlocked) {
		t.Errorf("errors.Is(ErrAllModelsQuotaBlocked) = false for relayed text %q", quota)
	}

	empty := llm.ErrEmptyResponse.Error()
	reE := &RelayError{Text: empty, Cause: relayCause(empty)}
	if !errors.Is(reE, llm.ErrEmptyResponse) {
		t.Errorf("errors.Is(ErrEmptyResponse) = false for relayed text %q", empty)
	}
}

// TestRelayCauseRestoresWrappedSiblingSentinels: regression RG-4
// (2026-11-27). M6 converted ONLY ErrContextTooSmall to strings.Contains;
// the TierFloor / QuotaBlocked / EmptyResponse cases kept HasPrefix and died
// on the same wrapped production shapes ("agent execution failed: %w" from
// components.go, "step X has validation error:" / "reviewer error:" from
// tactical.go, "planning failed:" from the planner). Every sentinel must
// restore its typed cause through the REAL wrapped prefix, and UserFacing
// must surface the actionable sentence — the wire text itself is unchanged.
func TestRelayCauseRestoresWrappedSiblingSentinels(t *testing.T) {
	tier := (&llm.TierFloorError{ProviderID: "openai", ModelID: "gpt-x", Depth: 3, Limit: 2}).Error()
	quota := llm.ErrAllModelsQuotaBlocked.Error()
	empty := llm.ErrEmptyResponse.Error()

	for _, tc := range []struct {
		text     string
		tiered   bool
		quotaErr error
		emptyErr error
		sentence string
	}{
		{text: "agent execution failed: " + tier, tiered: true, sentence: ErrSentenceTierFloor},
		{text: "step stp-1 has validation error: " + tier, tiered: true, sentence: ErrSentenceTierFloor},
		{text: "reviewer error: " + tier, tiered: true, sentence: ErrSentenceTierFloor},
		{text: "planning failed: " + tier, tiered: true, sentence: ErrSentenceTierFloor},
		{text: "agent execution failed: " + quota, quotaErr: llm.ErrAllModelsQuotaBlocked, sentence: llm.ErrAllModelsQuotaBlocked.Error()},
		{text: "agent execution failed: " + empty, emptyErr: llm.ErrEmptyResponse, sentence: ErrSentenceEmptyResponse},
	} {
		cause := relayCause(tc.text)
		if tc.tiered {
			if !llm.IsTierFloorError(cause) {
				t.Errorf("relayCause(%q) lost the tier-floor typing", tc.text)
				continue
			}
			var te *llm.TierFloorError
			if !errors.As(cause, &te) {
				t.Errorf("relayCause(%q) did not recover the typed tier verdict", tc.text)
				continue
			}
			if te.ProviderID != "openai" || te.ModelID != "gpt-x" {
				t.Errorf("relayCause(%q) fields = %+v, want parsed provider/model from the wrapped tail", tc.text, te)
			}
		}
		if tc.quotaErr != nil && !errors.Is(cause, tc.quotaErr) {
			t.Errorf("relayCause(%q) = %v, want ErrAllModelsQuotaBlocked", tc.text, cause)
		}
		if tc.emptyErr != nil && !errors.Is(cause, tc.emptyErr) {
			t.Errorf("relayCause(%q) = %v, want ErrEmptyResponse", tc.text, cause)
		}
		// The user sentence rides the relay wrapper; the wrapped raw text
		// must not leak into the reply.
		if s := UserFacingError(&RelayError{Text: tc.text, Cause: cause}); s != tc.sentence {
			t.Errorf("UserFacingError(%q) = %q, want %q", tc.text, s, tc.sentence)
		}
	}
}

// TestRelayCauseIgnoresGarbage: prose that merely contains the word "model"
// must NOT be mistyped — the classifier must stay false.
func TestRelayCauseIgnoresGarbage(t *testing.T) {
	for _, text := range []string{
		"the task failed: network unreachable while calling model",
		"model= is not a real sentinel",
		"",
		"permission denied: /etc/shadow",
	} {
		if cause := relayCause(text); cause != nil {
			t.Errorf("relayCause(%q) = %v, want nil (no false typing on prose)", text, cause)
		}
	}
}

// TestRelayErrorWireShapeUnchanged: Error() returns the text verbatim, so
// any consumer that only reads strings sees the same bytes as pre-fix.
func TestRelayErrorWireShapeUnchanged(t *testing.T) {
	re := &RelayError{Text: "hello", Cause: errBoomSentinel}
	if re.Error() != "hello" {
		t.Errorf("Error() = %q, want verbatim text", re.Error())
	}
	if !errors.Is(re, errBoomSentinel) {
		t.Error("Unwrap chain lost the cause")
	}
	var nilRe *RelayError
	if nilRe.Error() != "" {
		t.Error("nil RelayError must render empty, not panic")
	}
}

var errBoomSentinel = errors.New("boom")

// TestRelayQuotaResetAndRefusalShapesRestoreTyped (issue #185 completion):
// the quota/refusal lanes named in the issue. QuotaResetError and
// RefusalError carry no sentinel constant — their Error() renders hard-
// coded machine shapes (llm/errors_quota.go, llm/errors_refusal.go) — so
// relayCause restores them from those shapes and the recovery is asserted
// with the exact classifiers the live lanes use: llm.IsQuotaResetError /
// llm.AsQuotaResetError (errors.As-based) and errors.As[*llm.RefusalError]
// (delegate classifyStopReason's refusal lane). Wrapped production prefixes
// must work too (M6 posture).
func TestRelayQuotaResetAndRefusalShapesRestoreTyped(t *testing.T) {
	quota := (&llm.QuotaResetError{
		ProviderID: "openai",
		ModelID:    "gpt-x",
		Code:       "usage_limit_reached",
		ResetAt:    time.Date(2026, 11, 24, 18, 30, 0, 0, time.UTC),
	}).Error()
	for _, text := range []string{quota, "agent execution failed: " + quota} {
		cause := relayCause(text)
		if !llm.IsQuotaResetError(cause) {
			t.Errorf("relayCause(%q): IsQuotaResetError = false", text)
			continue
		}
		qe, ok := llm.AsQuotaResetError(cause)
		if !ok {
			t.Errorf("relayCause(%q): AsQuotaResetError not ok", text)
			continue
		}
		if qe.ProviderID != "openai" || qe.ModelID != "gpt-x" || qe.Code != "usage_limit_reached" {
			t.Errorf("relayCause(%q) fields = %+v, want parsed provider/model/code", text, qe)
		}
		if !qe.ResetAt.Equal(time.Date(2026, 11, 24, 18, 30, 0, 0, time.UTC)) {
			t.Errorf("relayCause(%q) ResetAt = %v, want the parsed resets_at stamp", text, qe.ResetAt)
		}
		// Through the full relay wrapper the wire text stays verbatim.
		re := &RelayError{Text: text, Cause: cause}
		if re.Error() != text {
			t.Errorf("RelayError.Error() = %q, want verbatim text", re.Error())
		}
	}

	refusal := (&llm.RefusalError{
		ProviderID:   "openai",
		ModelID:      "gpt-x",
		Source:       "finish_reason",
		FinishReason: "content_filter",
	}).Error()
	for _, text := range []string{refusal, "agent execution failed: " + refusal} {
		cause := relayCause(text)
		var re *llm.RefusalError
		if !errors.As(cause, &re) {
			t.Errorf("relayCause(%q): errors.As[*RefusalError] = false", text)
			continue
		}
		if re.ProviderID != "openai" || re.ModelID != "gpt-x" {
			t.Errorf("relayCause(%q) fields = %+v, want parsed provider/model", text, re)
		}
		if re.Source != "finish_reason" || re.FinishReason != "content_filter" {
			t.Errorf("relayCause(%q) source/reason = %q/%q, want finish_reason/content_filter", text, re.Source, re.FinishReason)
		}
	}

	// Prose that merely mentions the words must NOT be mistyped (garbage
	// posture extended to the two new shapes).
	for _, text := range []string{
		"the quota limit exceeded your plan says so",
		"model refusal is not a real verdict here",
	} {
		if cause := relayCause(text); cause != nil {
			t.Errorf("relayCause(%q) = %v, want nil (no false typing on prose)", text, cause)
		}
	}
}

// TestHandleTaskCompleted_RelayedContextTooSmallEndToEnd is the issue-#185
// acceptance pin at the handler boundary: a real *llm.ContextTooSmallError
// rendered to text, carried across the JSON bus payload (the exact wire
// shape tactical.go publishes for a failed task), consumed by
// handleTaskCompleted — and the emitted turn.terminal error is the
// ACTIONABLE sentence, not the sanitized machine text. This proves the
// classifier fired on the handler output, end to end through the relay.
func TestHandleTaskCompleted_RelayedContextTooSmallEndToEnd(t *testing.T) {
	h := newTestChatHandlerWithBus(t)
	h.registerWorker(&Worker{
		ID:             "w-cts",
		ConversationID: "conv-cts",
		SessionID:      "sess-cts",
	})
	sub := h.bus.Subscribe("test-relay-typed", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	// The producer's real chain: runStepJob wraps with "agent execution
	// failed: %w", the step Result is that text, tactical.go truncates it
	// into the task.completed payload.
	verdict := (&llm.ContextTooSmallError{
		ProviderID:   "openai",
		ModelID:      "gpt-x",
		EstInput:     90000,
		Reserve:      4096,
		ContextLimit: 8192,
	}).Error()
	relayText := truncateString(firstLine("agent execution failed: "+verdict), 400)

	payload, err := json.Marshal(map[string]any{
		"task_id":         "task-cts-1",
		"name":            "long conversation task",
		"completed_jobs":  0,
		"total_jobs":      1,
		"linked_sessions": []string{"sess-cts"},
		"status":          "failed",
		"result":          relayText,
	})
	if err != nil {
		t.Fatalf("marshal task.completed payload: %v", err)
	}
	h.handleTaskCompleted(&models.BusMessage{
		ID:        "tc-cts-1",
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})

	ev := waitTurnTerminal(t, sub)
	if ev.Status != "failed" {
		t.Errorf("status = %q, want failed", ev.Status)
	}
	if ev.Error != ErrSentenceContextTooSmall {
		t.Errorf("turn.terminal error = %q, want the actionable context-too-small sentence (typed lane died at the relay: M8 regression)", ev.Error)
	}
	// And the same seam, proven with errors.As exactly as the issue's
	// acceptance asks: the wrapper the handler builds classifies.
	cause := relayCause(relayText)
	if !llm.IsContextTooSmall(&RelayError{Text: relayText, Cause: cause}) {
		t.Error("errors.As classification false for the relayed handler text")
	}
	assertNoSecondTurnTerminal(t, sub)
}

// TestHandleTaskFailed_RelayedContextTooSmallEndToEnd pins the sibling
// relay (task.failed -> handleTaskFailed): before this change the failure
// handler shipped payload.Error raw — the actionable-sentence restore must
// fire on this boundary too, on both the ChatResponse and the terminal.
func TestHandleTaskFailed_RelayedContextTooSmallEndToEnd(t *testing.T) {
	h := newTestChatHandlerWithBus(t)
	h.registerWorker(&Worker{
		ID:             "w-tf",
		ConversationID: "conv-tf",
		SessionID:      "sess-tf",
	})
	sub := h.bus.Subscribe("test-failed-relay-typed", "turn.terminal")
	defer h.bus.Unsubscribe(sub)

	verdict := (&llm.ContextTooSmallError{
		ProviderID:   "openai",
		ModelID:      "gpt-x",
		EstInput:     90000,
		Reserve:      4096,
		ContextLimit: 8192,
	}).Error()
	errorText := "agent execution failed: " + verdict

	payload, err := json.Marshal(map[string]any{
		"task_id":         "task-tf-1",
		"name":            "long conversation task",
		"failed_jobs":     1,
		"completed_jobs":  0,
		"total_jobs":      2,
		"linked_sessions": []string{"sess-tf"},
		"error":           errorText,
	})
	if err != nil {
		t.Fatalf("marshal task.failed payload: %v", err)
	}
	h.handleTaskFailed(&models.BusMessage{
		ID:        "tf-1",
		Type:      models.MessageTypeEvent,
		Source:    "test",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})

	ev := waitTurnTerminal(t, sub)
	if ev.Status != "failed" {
		t.Errorf("status = %q, want failed", ev.Status)
	}
	if ev.Error != ErrSentenceContextTooSmall {
		t.Errorf("turn.terminal error = %q, want the actionable context-too-small sentence", ev.Error)
	}
	if !contains(ev.Reply, ErrSentenceContextTooSmall) {
		t.Errorf("failure card reply = %q, want it to carry the actionable sentence", ev.Reply)
	}
	assertNoSecondTurnTerminal(t, sub)
}

// TestRelayUserFacingIfTypedProseUnchanged: the relay seam never rewrites
// plain-language failures — user-visible copy for unknown errors is
// byte-identical (the formatTaskFailedMessage card and every ChatResponse
// consumer rely on this).
func TestRelayUserFacingIfTypedProseUnchanged(t *testing.T) {
	for _, text := range []string{
		"the build exploded",
		"pair session exhausted after 4 rounds without reviewer approval; revise the request or split it into smaller steps and resubmit",
		"",
	} {
		if got := relayUserFacingIfTyped(text); got != text {
			t.Errorf("relayUserFacingIfTyped(%q) = %q, want verbatim", text, got)
		}
	}
	// A recognized machine shape DOES map to its sentence.
	quota := llm.ErrAllModelsQuotaBlocked.Error()
	if got := relayUserFacingIfTyped(quota); got != quota {
		// The quota-blocked sentence is the sentinel text itself by
		// design (errors_user.go) — still exact.
		t.Errorf("relayUserFacingIfTyped(quota-blocked) = %q, want %q", got, quota)
	}
	empty := llm.ErrEmptyResponse.Error()
	if got := relayUserFacingIfTyped("agent execution failed: " + empty); got != ErrSentenceEmptyResponse {
		t.Errorf("relayUserFacingIfTyped(empty) = %q, want the empty-response sentence", got)
	}
}
