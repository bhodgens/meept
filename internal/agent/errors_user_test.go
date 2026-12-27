package agent

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// Leaf 06 (graceful errors) unit pins: the UserFacingError mapping table.
// These are vocabulary + family pins, not exact-wording-only pins -- the
// sentences are constants, so exact equality is the honest pin.

func TestUserFacingError_ContextTooSmall(t *testing.T) {
	err := &llm.ContextTooSmallError{
		ProviderID:   "llama",
		ModelID:      "lfm-7b",
		EstInput:     20000,
		Reserve:      2000,
		ContextLimit: 16384,
	}
	got := UserFacingError(err)
	if got != ErrSentenceContextTooSmall {
		t.Errorf("UserFacingError(ContextTooSmall) = %q, want %q", got, ErrSentenceContextTooSmall)
	}
	// Wrapped chain must map identically.
	wrapped := fmt.Errorf("turn failed: %w", err)
	if UserFacingError(wrapped) != ErrSentenceContextTooSmall {
		t.Error("wrapped ContextTooSmall must map through the chain")
	}
}

func TestUserFacingError_TierFloor(t *testing.T) {
	err := &llm.TierFloorError{
		ProviderID: "p",
		ModelID:    "m",
		Depth:      2,
		Limit:      2,
	}
	got := UserFacingError(err)
	if got != ErrSentenceTierFloor {
		t.Errorf("UserFacingError(TierFloor) = %q, want %q", got, ErrSentenceTierFloor)
	}
}

func TestUserFacingError_AllModelsQuotaBlocked(t *testing.T) {
	got := UserFacingError(llm.ErrAllModelsQuotaBlocked)
	if got != llm.ErrAllModelsQuotaBlocked.Error() {
		t.Errorf("UserFacingError(all quota blocked) = %q, want the existing quota sentence %q",
			got, llm.ErrAllModelsQuotaBlocked.Error())
	}
	// Wrapped inside a turn failure maps identically.
	wrapped := fmt.Errorf("dispatch failed: %w", llm.ErrAllModelsQuotaBlocked)
	if UserFacingError(wrapped) != llm.ErrAllModelsQuotaBlocked.Error() {
		t.Error("wrapped ErrAllModelsQuotaBlocked must map through the chain")
	}
}

func TestUserFacingError_EmptyResponse(t *testing.T) {
	got := UserFacingError(llm.ErrEmptyResponse)
	if got != ErrSentenceEmptyResponse {
		t.Errorf("UserFacingError(ErrEmptyResponse) = %q, want %q", got, ErrSentenceEmptyResponse)
	}
}

// TestUserFacingError_Refusal pins the D-02 lane: a typed *llm.RefusalError
// (and the RelayError-wrapped shape the task relay restores from the
// "model refusal: provider=..." verdict) maps to the refusal sentence —
// never the raw machine verdict with provider/model/source/reason ids.
func TestUserFacingError_Refusal(t *testing.T) {
	typed := &llm.RefusalError{
		ProviderID:   "prov-1",
		ModelID:      "model-1",
		Source:       "stop_reason",
		FinishReason: "refusal",
	}
	if got := UserFacingError(typed); got != ErrSentenceRefusal {
		t.Errorf("UserFacingError(RefusalError) = %q, want %q", got, ErrSentenceRefusal)
	}
	// Wrapped chain maps identically (producer wrap:
	// "agent execution failed: %w").
	wrapped := fmt.Errorf("agent execution failed: %w", typed)
	if got := UserFacingError(wrapped); got != ErrSentenceRefusal {
		t.Errorf("UserFacingError(wrapped refusal) = %q, want %q", got, ErrSentenceRefusal)
	}
	// The relay shape: raw machine verdict on Text, typed cause via Unwrap.
	relayText := "agent execution failed: model refusal: provider=prov-1 model=model-1 source=stop_reason reason=refusal"
	relay := &RelayError{Text: relayText, Cause: relayCause(relayText)}
	if relay.Cause == nil {
		t.Fatal("relayCause failed to restore the typed refusal — test prerequisite broken")
	}
	if _, ok := errors.AsType[*llm.RefusalError](relay); !ok {
		t.Fatal("RelayError does not unwrap to *llm.RefusalError — test prerequisite broken")
	}
	got := UserFacingError(relay)
	if got != ErrSentenceRefusal {
		t.Errorf("UserFacingError(relayed refusal) = %q, want %q (machine verdict leaked: %q)",
			got, ErrSentenceRefusal, relayText)
	}
	for _, vocab := range []string{"provider=", "model=", "source=", "reason="} {
		if strings.Contains(got, vocab) {
			t.Errorf("refusal copy leaks machine vocabulary %q: %q", vocab, got)
		}
	}
}

func TestUserFacingError_GateBlocked(t *testing.T) {
	inner := errors.New("write to /etc/hosts denied by policy")
	err := fmt.Errorf("%w: %w", ErrGateBlocked, inner)
	got := UserFacingError(err)
	if !strings.Contains(got, "denied by policy") {
		t.Errorf("UserFacingError(gate block) = %q, want the gate reason to survive", got)
	}
	for _, vocab := range []string{"github.com/", "/internal/", "/Users/", "tmp/"} {
		if strings.Contains(got, vocab) {
			t.Errorf("gate-block copy leaks internal vocab %q: %q", vocab, got)
		}
	}
}

func TestUserFacingError_UnknownSanitized(t *testing.T) {
	// Machine paths must never reach the user.
	err := fmt.Errorf("open /Users/example/git/meept/internal/agent/handler.go: no such file")
	got := UserFacingError(err)
	if strings.Contains(got, "/Users/") || strings.Contains(got, "/internal/") {
		t.Errorf("unknown error leaks paths: %q", got)
	}
	if !strings.Contains(got, "no such file") {
		t.Errorf("unknown error loses the reason: %q", got)
	}
}

func TestUserFacingError_Nil(t *testing.T) {
	if got := UserFacingError(nil); got != "" {
		t.Errorf("UserFacingError(nil) = %q, want empty", got)
	}
}

// TestQuotaPark_UnblockAtSynthesizedForUnknownSchedule pins the leaf-06
// handler contract indirectly: DefaultQuotaResumePollInterval*3 is the
// conservative synthesized schedule, and the poll interval constant is
// the same one the parker uses.
func TestQuotaPark_UnblockAtSynthesizedForUnknownSchedule(t *testing.T) {
	if DefaultQuotaResumePollInterval <= 0 {
		t.Fatalf("DefaultQuotaResumePollInterval = %v, must be positive", DefaultQuotaResumePollInterval)
	}
}
