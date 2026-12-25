package rpc

// n8n_test.go — unit tests for the n8n.* handler dispatch (rpc-package
// pattern: stub the ops seam; behavior tests of the daemon-side ops live
// with the wiring / e2e tier).

import (
	"context"
	"encoding/json"
	"testing"
)

type stubN8nOps struct {
	configured  bool
	statusView  N8nStatusView
	statusErr   error
	retryRes    N8nPlanResult
	retryErr    error
	retryAllRes N8nRetryAllView
	abandonRes  N8nAbandonView
	revokeRes   N8nRevokeAllView
	lastRetryID string
}

func (s *stubN8nOps) Configured() bool { return s.configured }

func (s *stubN8nOps) Status(context.Context) (N8nStatusView, error) {
	return s.statusView, s.statusErr
}

func (s *stubN8nOps) RetryPlan(_ context.Context, planID string) (N8nPlanResult, error) {
	s.lastRetryID = planID
	return s.retryRes, s.retryErr
}

func (s *stubN8nOps) RetryAll(context.Context) (N8nRetryAllView, error) {
	return s.retryAllRes, nil
}

func (s *stubN8nOps) AbandonPlan(_ context.Context, planID string) (N8nAbandonView, error) {
	s.lastRetryID = planID
	return s.abandonRes, nil
}

func (s *stubN8nOps) RevokeAll(context.Context) (N8nRevokeAllView, error) {
	return s.revokeRes, nil
}

func TestN8nStatusHandler_NotConfiguredEnvelope(t *testing.T) {
	h := NewN8nPromotionHandler(nil)
	res, err := h.handleStatus(context.Background(), nil)
	if err != nil {
		t.Fatalf("status must never error on a dark subsystem: %v", err)
	}
	v := res.(N8nStatusView)
	if v.Configured || v.Note == "" || v.Workflows != -1 {
		t.Errorf("disabled default must be configured=false note set workflows=-1, got %+v", v)
	}
}

func TestN8nStatusHandler_ConfiguredEchoesOps(t *testing.T) {
	ops := &stubN8nOps{
		configured: true,
		statusView: N8nStatusView{Breaker: "closed", Workflows: 7,
			Registry: N8nRegistryCounts{Published: 3, Drift: 1}},
	}
	h := NewN8nPromotionHandler(ops)
	res, err := h.handleStatus(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	v := res.(N8nStatusView)
	if !v.Configured || v.Breaker != "closed" || v.Workflows != 7 ||
		v.Registry.Published != 3 || v.Registry.Drift != 1 {
		t.Errorf("ops status not echoed: %+v", v)
	}
}

func TestN8nWriteVerbs_RefuseWhenNotConfigured(t *testing.T) {
	h := NewN8nPromotionHandler(&stubN8nOps{configured: false})
	params := json.RawMessage(`{"plan_id":"plan-x"}`)
	for name, fn := range map[string]func(context.Context, json.RawMessage) (any, error){
		"n8n.retry":   h.handleRetry,
		"n8n.abandon": h.handleAbandon,
		"n8n.revoke":  h.handleRevoke,
	} {
		if _, err := fn(context.Background(), params); err == nil {
			t.Errorf("%s must refuse on a dark subsystem", name)
		}
	}
	if _, err := h.handleRetryAll(context.Background(), nil); err == nil {
		t.Error("n8n.retry_all must refuse on a dark subsystem")
	}
}

func TestN8nRetryRequiresPlanID(t *testing.T) {
	ops := &stubN8nOps{configured: true}
	h := NewN8nPromotionHandler(ops)
	if _, err := h.handleRetry(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing plan_id must error")
	}
	if _, err := h.handleRetry(context.Background(), json.RawMessage(`{"plan_id":"plan-9"}`)); err != nil {
		t.Fatalf("valid params must dispatch: %v", err)
	}
	if ops.lastRetryID != "plan-9" {
		t.Errorf("plan_id not forwarded: %q", ops.lastRetryID)
	}
}

func TestN8nRetryRendersStageAndReason(t *testing.T) {
	ops := &stubN8nOps{
		configured: true,
		retryRes: N8nPlanResult{PlanID: "plan-9", Stage: "failed", Success: false,
			Reason: "promotion failed terminally (promo-error=publish)"},
	}
	h := NewN8nPromotionHandler(ops)
	res, err := h.handleRetry(context.Background(), json.RawMessage(`{"plan_id":"plan-9"}`))
	if err != nil {
		t.Fatalf("terminal refusal rides as a result, not an error: %v", err)
	}
	v := res.(N8nPlanResult)
	if v.Stage != "failed" || v.Success || v.Reason == "" {
		t.Errorf("R2 triple (id+stage+reason) must ride the payload: %+v", v)
	}
}

func TestN8nRegistration(t *testing.T) {
	srv := New(&Config{SocketPath: ""}, nil, nil)
	NewN8nPromotionHandler(nil).RegisterN8nMethods(srv)
	for _, m := range []string{"n8n.status", "n8n.retry", "n8n.retry_all", "n8n.abandon", "n8n.revoke"} {
		if !srv.HasMethod(m) {
			t.Errorf("method %s not registered", m)
		}
	}
}
