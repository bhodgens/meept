package rpc

// n8n.go exposes the n8n promotion operator surface (plan
// 20261224-n8n-promotion leaf 09, requirement R2 reattempt controls):
// n8n.status / n8n.retry / n8n.retry_all / n8n.abandon / n8n.revoke.
//
// Handler pattern: intake_status.go — the rpc package owns the wire
// shapes and dispatch; ALL subsystem behavior rides the N8nOps seam,
// implemented daemon-side (internal/daemon/n8n_rpc.go) over the
// Components handles, so rpc imports neither internal/integrations nor
// the daemon (cycle rule, goal.graph precedent). A nil/unconfigured ops
// answers n8n.status with the not-configured envelope, never "method not
// found" (intake.status posture).

import (
	"context"
	"encoding/json"
	"fmt"
)

// N8nOps is the daemon-side seam the n8n.* handlers dispatch through.
// Every method is expected to be nil-safe at the implementation level
// (disabled subsystem -> Configured false, other verbs refuse with a
// reason). Implementations must never log or return secret material.
type N8nOps interface {
	// Configured reports whether the promotion subsystem is wired
	// ([n8n].enabled + resolvable token).
	Configured() bool
	// Status reports breaker state, live workflow count (only probed
	// when the breaker is closed), and registry row counts.
	Status(ctx context.Context) (N8nStatusView, error)
	// RetryPlan re-drives one promote plan (C4 stage-dependent:
	// none/created -> preview sweep, tested/approved-unapplied ->
	// publish re-drive, failed-terminal -> refused with the reason).
	RetryPlan(ctx context.Context, planID string) (N8nPlanResult, error)
	// RetryAll runs one preview sweep pass plus the transient-approved
	// re-drive under a fresh manual episode id.
	RetryAll(ctx context.Context) (N8nRetryAllView, error)
	// AbandonPlan tears one promotion down: unpublish-if-published +
	// archive + registry MarkStatus(abandoned) + plan cancel with
	// reason. Per-step errors are collected, never fatal mid-sequence.
	AbandonPlan(ctx context.Context, planID string) (N8nAbandonView, error)
	// RevokeAll unpublishes every active registry row (published|drift)
	// and marks it revoked; per-item results, never abort.
	RevokeAll(ctx context.Context) (N8nRevokeAllView, error)
}

// N8nStatusView is the n8n.status response.
type N8nStatusView struct {
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
	// Breaker is "closed" | "open" | "halfOpen" (C3), "" when not wired.
	Breaker string `json:"breaker,omitempty"`
	// Workflows is the instance workflow count from search_workflows;
	// -1 when not probed (unconfigured, breaker not closed, or probe
	// error — the Error field then names why).
	Workflows int               `json:"workflows"`
	Registry  N8nRegistryCounts `json:"registry"`
	Error     string            `json:"error,omitempty"`
}

// N8nRegistryCounts is the promoted-workflows ledger summary.
type N8nRegistryCounts struct {
	Published int `json:"published"`
	Drift     int `json:"drift"`
}

// N8nPlanResult names the plan and its resulting C4 stage + human reason
// (the R2 reattempt UX: every verb answers with id + stage + reason).
type N8nPlanResult struct {
	PlanID  string `json:"plan_id"`
	Stage   string `json:"stage"`
	Reason  string `json:"reason,omitempty"`
	Success bool   `json:"success"`
}

// N8nRetryAllView is the n8n.retry_all response.
type N8nRetryAllView struct {
	PreviewAdvanced int    `json:"preview_advanced"`
	AutoRetries     int    `json:"auto_retries"`
	EpisodeID       string `json:"episode_id"`
	Error           string `json:"error,omitempty"`
}

// N8nAbandonView is the n8n.abandon response with per-step visibility.
type N8nAbandonView struct {
	PlanID        string   `json:"plan_id"`
	ProposalID    string   `json:"proposal_id,omitempty"`
	WorkflowID    string   `json:"workflow_id,omitempty"`
	Unpublished   bool     `json:"unpublished"`
	Archived      bool     `json:"archived"`
	RegistrySaved bool     `json:"registry_saved"`
	PlanCancelled bool     `json:"plan_cancelled"`
	Errors        []string `json:"errors,omitempty"`
}

// N8nRevokeItem is one revoke-all row result.
type N8nRevokeItem struct {
	ProposalID string `json:"proposal_id"`
	WorkflowID string `json:"workflow_id"`
	Revoked    bool   `json:"revoked"`
	Error      string `json:"error,omitempty"`
}

// N8nRevokeAllView is the n8n.revoke response.
type N8nRevokeAllView struct {
	Items []N8nRevokeItem `json:"items"`
	Error string          `json:"error,omitempty"`
}

// N8nPromotionHandler serves the n8n.* method family.
type N8nPromotionHandler struct {
	ops N8nOps
}

// NewN8nPromotionHandler builds the handler. A nil ops is allowed: every
// verb then answers the not-configured posture.
func NewN8nPromotionHandler(ops N8nOps) *N8nPromotionHandler {
	return &N8nPromotionHandler{ops: ops}
}

// RegisterN8nMethods registers the five n8n.* verbs on server. This is
// the operator reattempt surface, never the agent tool surface: the
// authoring verbs it re-drives are reachable ONLY through the promotion
// actuator's separate connection, because the agent-facing MCP entry
// (config/mcp_servers.json5, "n8n") hard-denies them via its
// denied_tools list — the workflow writers
// (create_workflow_from_code, update_workflow, publish_workflow,
// unpublish_workflow, archive_workflow, restore_workflow_version,
// prepare_workflow_pin_data, test_workflow) and the agent mutators
// (create_agent, mutate_agent, publish_agent, unpublish_agent,
// revert_agent, update_agent_integration, delete_agent). Deny-list
// matching is exact-name, so that list is the enforced contract and this
// comment only describes it; it is what keeps a prompt-injected turn
// from creating and publishing durable automation with no affirmation
// gate.
//
// CLI mapping (cmd/meept/n8n.go): `meept n8n status` -> n8n.status,
// `retry <plan-id>` -> n8n.retry, `retry-all` -> n8n.retry_all,
// `abandon <plan-id>` -> n8n.abandon, `revoke-all` -> n8n.revoke. The
// "all" forms take no argument; retry/abandon require a plan id.
func (h *N8nPromotionHandler) RegisterN8nMethods(server *Server) {
	server.RegisterHandler("n8n.status", h.handleStatus)
	server.RegisterHandler("n8n.retry", h.handleRetry)
	server.RegisterHandler("n8n.retry_all", h.handleRetryAll)
	server.RegisterHandler("n8n.abandon", h.handleAbandon)
	server.RegisterHandler("n8n.revoke", h.handleRevoke)
}

// notConfigured is the shared refusal for every verb on a dark subsystem.
func (h *N8nPromotionHandler) configured() bool {
	return h != nil && h.ops != nil && h.ops.Configured()
}

func (h *N8nPromotionHandler) handleStatus(ctx context.Context, _ json.RawMessage) (any, error) {
	if !h.configured() {
		return N8nStatusView{
			Configured: false,
			Note:       "n8n not configured ([n8n].enabled=false or base_url/token unset); no sweeper, registry, or breaker is running",
			Workflows:  -1,
		}, nil
	}
	view, err := h.ops.Status(ctx)
	if err != nil {
		view.Error = err.Error()
	}
	view.Configured = true
	return view, nil
}

type n8nPlanParams struct {
	PlanID string `json:"plan_id"`
}

func decodePlanID(params json.RawMessage) (string, error) {
	var p n8nPlanParams
	if err := json.Unmarshal(params, &p); err != nil {
		return "", fmt.Errorf("n8n: params must be {\"plan_id\": ...}: %w", err)
	}
	if p.PlanID == "" {
		return "", fmt.Errorf("n8n: plan_id is required")
	}
	return p.PlanID, nil
}

func (h *N8nPromotionHandler) refuseNotConfigured() error {
	return fmt.Errorf("n8n promotion is not configured ([n8n].enabled=false, or base_url/promoter_token missing)")
}

func (h *N8nPromotionHandler) handleRetry(ctx context.Context, params json.RawMessage) (any, error) {
	if !h.configured() {
		return nil, h.refuseNotConfigured()
	}
	planID, err := decodePlanID(params)
	if err != nil {
		return nil, err
	}
	return h.ops.RetryPlan(ctx, planID)
}

func (h *N8nPromotionHandler) handleRetryAll(ctx context.Context, _ json.RawMessage) (any, error) {
	if !h.configured() {
		return nil, h.refuseNotConfigured()
	}
	return h.ops.RetryAll(ctx)
}

func (h *N8nPromotionHandler) handleAbandon(ctx context.Context, params json.RawMessage) (any, error) {
	if !h.configured() {
		return nil, h.refuseNotConfigured()
	}
	planID, err := decodePlanID(params)
	if err != nil {
		return nil, err
	}
	return h.ops.AbandonPlan(ctx, planID)
}

func (h *N8nPromotionHandler) handleRevoke(ctx context.Context, _ json.RawMessage) (any, error) {
	if !h.configured() {
		return nil, h.refuseNotConfigured()
	}
	return h.ops.RevokeAll(ctx)
}
