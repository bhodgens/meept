package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/strictjson"
)

// EpistemicHandler provides native RPC methods for epistemic memory management.
// It calls Manager directly so that CLI, TUI, and HTTP clients can store and
// manage claims, decisions, predictions, and their lifecycle.
type EpistemicHandler struct {
	manager *memory.Manager
}

// NewEpistemicHandler creates a new handler. If manager is nil the registered
// methods return "memory not initialized" errors.
func NewEpistemicHandler(manager *memory.Manager) *EpistemicHandler {
	return &EpistemicHandler{manager: manager}
}

// managerOrErr returns the manager or an error if it is nil.
func (h *EpistemicHandler) managerOrErr() (*memory.Manager, error) {
	if h.manager == nil || !h.manager.IsInitialized() {
		return nil, fmt.Errorf("memory not initialized")
	}
	return h.manager, nil
}

// RegisterEpistemicHandlers registers epistemic memory RPC methods on the server.
func (h *EpistemicHandler) RegisterEpistemicHandlers(server *Server) {
	server.RegisterHandler("memory.retainClaim", h.handleRetainClaim)
	server.RegisterHandler("memory.retainDecision", h.handleRetainDecision)
	server.RegisterHandler("memory.retainPrediction", h.handleRetainPrediction)
	server.RegisterHandler("memory.markSuperseded", h.handleMarkSuperseded)
	server.RegisterHandler("memory.markResolved", h.handleMarkResolved)
	server.RegisterHandler("memory.recordReview", h.handleRecordReview)
	server.RegisterHandler("memory.promoteClaim", h.handlePromoteClaim)
	server.RegisterHandler("memory.rejectClaim", h.handleRejectClaim)
	server.RegisterHandler("memory.listAutoClaims", h.handleListAutoClaims)
	server.RegisterHandler("memory.listExpired", h.handleListExpiredClaims)
	server.RegisterHandler("memory.purgeAutoClaims", h.handlePurgeAutoClaims)
	server.RegisterHandler("memory.listPendingReviews", h.handleListPendingReviews)
	server.RegisterHandler("memory.findCanonical", h.handleFindCanonical)
	server.RegisterHandler("memory.reviewQueue", h.handleReviewQueue)
	server.RegisterHandler("memory.listConflicts", h.handleListConflicts)
}

// rpcIDResult is the shared {"id": ...} response for the RPCs that store or
// resolve a memory item.
type rpcIDResult struct {
	ID string `json:"id"`
}

// markSupersededResult is the memory.markSuperseded response payload.
type markSupersededResult struct {
	RedirectedEdges int    `json:"redirected_edges"`
	AuditID         string `json:"audit_id"`
}

// recordReviewResult is the memory.recordReview response payload.
type recordReviewResult struct {
	OverlapScore float64 `json:"overlap_score"`
	AuditID      string  `json:"audit_id"`
}

// claimVerdictResult is the memory.promoteClaim / memory.rejectClaim response.
type claimVerdictResult struct {
	Status string `json:"status"`
}

// listAutoClaimsResult is the memory.listAutoClaims response payload.
type listAutoClaimsResult struct {
	Claims []memory.MemoryResult `json:"claims"`
}

// listMemoriesResult is the memory.listExpired / memory.listConflicts response.
type listMemoriesResult struct {
	Memories []memory.MemoryResult `json:"memories"`
}

// listPendingReviewsResult is the memory.listPendingReviews response payload.
type listPendingReviewsResult struct {
	Decisions   []memory.MemoryResult `json:"decisions"`
	Predictions []memory.MemoryResult `json:"predictions"`
}

// findCanonicalResult is the memory.findCanonical response payload. Memory is
// emitted only when a canonical claim was found.
type findCanonicalResult struct {
	Found  bool           `json:"found"`
	Memory *memory.Memory `json:"memory,omitempty"`
}

// reviewQueueResult is the memory.reviewQueue response payload.
type reviewQueueResult struct {
	AutoClaims         []memory.MemoryResult `json:"auto_claims"`
	Total              int                   `json:"total"`
	PendingDecisions   []memory.MemoryResult `json:"pending_decisions"`
	PendingPredictions []memory.MemoryResult `json:"pending_predictions"`
}

type retainClaimParams struct {
	Text       string   `json:"text"`
	Premises   []string `json:"premises,omitempty"`
	Source     string   `json:"source,omitempty"`
	Confidence float64  `json:"confidence,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

func (h *EpistemicHandler) handleRetainClaim(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p retainClaimParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	id, err := mgr.StoreClaim(ctx, memory.Claim{
		Text:       p.Text,
		Premises:   p.Premises,
		Source:     p.Source,
		Confidence: p.Confidence,
		Tags:       p.Tags,
		Status:     memory.ClaimStatusConfirmed,
	})
	if err != nil {
		return nil, err
	}
	return rpcIDResult{ID: id}, nil
}

type retainDecisionParams struct {
	Call            string     `json:"call"`
	Alternatives    []string   `json:"alternatives,omitempty"`
	ExpectedOutcome string     `json:"expected_outcome,omitempty"`
	ReviewAt        *time.Time `json:"review_at,omitempty"`
	Premises        []string   `json:"premises,omitempty"`
}

func (h *EpistemicHandler) handleRetainDecision(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p retainDecisionParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	id, err := mgr.StoreDecision(ctx, memory.Decision{
		Call:            p.Call,
		Alternatives:    p.Alternatives,
		ExpectedOutcome: p.ExpectedOutcome,
		ReviewAt:        p.ReviewAt,
		Premises:        p.Premises,
	})
	if err != nil {
		return nil, err
	}
	return rpcIDResult{ID: id}, nil
}

type retainPredictionParams struct {
	Forecast        string    `json:"forecast"`
	Horizon         time.Time `json:"horizon"`
	RelatedDecision string    `json:"related_decision,omitempty"`
}

func (h *EpistemicHandler) handleRetainPrediction(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p retainPredictionParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	id, err := mgr.StorePrediction(ctx, memory.Prediction{
		Forecast:        p.Forecast,
		Horizon:         p.Horizon,
		RelatedDecision: p.RelatedDecision,
	})
	if err != nil {
		return nil, err
	}
	return rpcIDResult{ID: id}, nil
}

type markSupersededParams struct {
	OldID string `json:"old_id"`
	NewID string `json:"new_id"`
}

func (h *EpistemicHandler) handleMarkSuperseded(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p markSupersededParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	redirected, auditID, err := mgr.MarkSuperseded(ctx, p.OldID, p.NewID)
	if err != nil {
		return nil, err
	}
	return markSupersededResult{
		RedirectedEdges: redirected,
		AuditID:         auditID,
	}, nil
}

type markResolvedParams struct {
	PredictionID string `json:"prediction_id"`
	Outcome      string `json:"outcome"`
}

func (h *EpistemicHandler) handleMarkResolved(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p markResolvedParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	id, err := mgr.MarkResolved(ctx, p.PredictionID, p.Outcome)
	if err != nil {
		return nil, err
	}
	return rpcIDResult{ID: id}, nil
}

type recordReviewParams struct {
	DecisionID    string `json:"decision_id"`
	ActualOutcome string `json:"actual_outcome"`
}

func (h *EpistemicHandler) handleRecordReview(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p recordReviewParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	score, auditID, err := mgr.RecordReview(ctx, p.DecisionID, p.ActualOutcome)
	if err != nil {
		return nil, err
	}
	return recordReviewResult{
		OverlapScore: score,
		AuditID:      auditID,
	}, nil
}

// verdictParams extends the claim-id envelope with the optional human
// verdict reason (leaf T03-L1, ≤512B — enforced by the Manager).
type verdictParams struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

func (h *EpistemicHandler) handlePromoteClaim(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p verdictParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if err := mgr.PromoteClaimWithReason(ctx, p.ID, p.Reason); err != nil {
		return nil, err
	}
	return claimVerdictResult{Status: "promoted"}, nil
}

func (h *EpistemicHandler) handleRejectClaim(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p verdictParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if err := mgr.RejectClaimWithReason(ctx, p.ID, p.Reason); err != nil {
		return nil, err
	}
	return claimVerdictResult{Status: "rejected"}, nil
}

type listAutoClaimsParams struct {
	SinceHours int `json:"since_hours,omitempty"`
	Limit      int `json:"limit,omitempty"`
}

func (h *EpistemicHandler) handleListAutoClaims(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p listAutoClaimsParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	since := time.Now().Add(-time.Duration(p.SinceHours) * time.Hour)
	if p.SinceHours <= 0 {
		since = time.Time{}
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 50
	}
	claims, err := mgr.ListAutoClaims(ctx, since, limit)
	if err != nil {
		return nil, err
	}
	return listAutoClaimsResult{Claims: claims}, nil
}

type listExpiredClaimsParams struct {
	Limit int `json:"limit,omitempty"`
}

// handleListExpiredClaims returns non-rejected claims whose valid_to is in
// the past (memory.Manager.ListExpiredClaims). Backs `meept memory expired`
// and the list_expired_claims agent tool's RPC transport.
func (h *EpistemicHandler) handleListExpiredClaims(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p listExpiredClaimsParams
	if len(params) > 0 {
		if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
			return nil, fmt.Errorf("invalid params: %w", err)
		}
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 20
	}
	claims, err := mgr.ListExpiredClaims(ctx, limit)
	if err != nil {
		return nil, err
	}
	return listMemoriesResult{Memories: claims}, nil
}

type purgeAutoClaimsParams struct {
	OlderThanDays int  `json:"older_than_days"`
	Limit         int  `json:"limit"`
	Confirmed     bool `json:"confirmed"`
}

func (h *EpistemicHandler) handlePurgeAutoClaims(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p purgeAutoClaimsParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	if p.OlderThanDays <= 0 {
		p.OlderThanDays = 30
	}
	if p.Limit <= 0 {
		p.Limit = 100
	}
	cutoff := time.Now().AddDate(0, 0, -p.OlderThanDays)

	// Preview phase: count without deleting.
	if !p.Confirmed {
		autoClaims, err := mgr.ListAutoClaims(ctx, cutoff, p.Limit)
		if err != nil {
			autoClaims = nil
		}
		// The preview and the execute response below keep a dynamic map
		// payload because the committed epistemic_purge_test.go type-asserts
		// the raw handler result to a plain JSON object map (CallMethod does
		// not JSON round-trip). Documented residual sites for the branch-02
		// mapany baseline.
		return map[string]any{
			"requires_confirmation": true,
			"action":                "purge_auto_claims",
			"claim_count":           len(autoClaims),
			"older_than_days":       p.OlderThanDays,
		}, nil
	}

	// Execute phase: list then delete each.
	autoClaims, err := mgr.ListAutoClaims(ctx, cutoff, p.Limit)
	if err != nil {
		return nil, fmt.Errorf("list auto claims for purge: %w", err)
	}
	var deleted int
	var firstErr error
	for _, r := range autoClaims {
		if err := mgr.Delete(ctx, r.Memory.ID); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		deleted++
	}
	resp := map[string]any{
		"success":   deleted > 0 || firstErr == nil,
		"deleted":   deleted,
		"attempted": len(autoClaims),
	}
	if firstErr != nil {
		resp["first_error"] = firstErr.Error()
	}
	return resp, nil
}

func (h *EpistemicHandler) handleListPendingReviews(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	before := time.Now()
	decisions, predictions, err := mgr.ListPendingReviews(ctx, before)
	if err != nil {
		return nil, err
	}
	return listPendingReviewsResult{
		Decisions:   decisions,
		Predictions: predictions,
	}, nil
}

type findCanonicalParams struct {
	Topic string `json:"topic"`
}

func (h *EpistemicHandler) handleFindCanonical(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p findCanonicalParams
	if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}
	mem, err := mgr.FindCanonicalFor(ctx, p.Topic)
	if err != nil {
		return nil, err
	}
	if mem == nil {
		return findCanonicalResult{Found: false}, nil
	}
	return findCanonicalResult{Found: true, Memory: mem}, nil
}

func (h *EpistemicHandler) handleReviewQueue(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	// Filter/pagination params (leaf T03-L1): min_confidence/max_confidence
	// are floats, older_than is a Go duration string ("72h"), limit defaults
	// to 50 and caps at 200, offset paginates. The legacy since_hours key
	// still works as an alias for older_than.
	var p struct {
		SinceHours    int      `json:"since_hours,omitempty"`
		MinConfidence *float64 `json:"min_confidence,omitempty"`
		MaxConfidence *float64 `json:"max_confidence,omitempty"`
		OlderThan     string   `json:"older_than,omitempty"`
		Limit         int      `json:"limit,omitempty"`
		Offset        int      `json:"offset,omitempty"`
	}
	if len(params) > 0 {
		if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
			return nil, fmt.Errorf("invalid params: %w", err)
		}
	}
	opts := memory.ListAutoClaimsOptions{
		MinConfidence: p.MinConfidence,
		MaxConfidence: p.MaxConfidence,
		Limit:         p.Limit,
		Offset:        p.Offset,
	}
	switch {
	case p.OlderThan != "":
		d, err := time.ParseDuration(p.OlderThan)
		if err != nil {
			return nil, fmt.Errorf("invalid older_than: %w", err)
		}
		opts.OlderThan = &d
	case p.SinceHours > 0:
		d := time.Duration(p.SinceHours) * time.Hour
		opts.OlderThan = &d
	}
	if opts.Limit <= 0 {
		opts.Limit = 50
	}
	if opts.Limit > 200 {
		opts.Limit = 200
	}
	autoClaims, total, err := mgr.ListAutoClaimsFiltered(ctx, opts)
	if err != nil {
		return nil, err
	}
	decisions, predictions, err := mgr.ListPendingReviews(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	return reviewQueueResult{
		AutoClaims:         autoClaims,
		Total:              total,
		PendingDecisions:   decisions,
		PendingPredictions: predictions,
	}, nil
}

type listConflictsParams struct {
	SinceHours int `json:"since_hours,omitempty"`
	Limit      int `json:"limit,omitempty"`
}

// handleListConflicts returns claims created by conflict merge decisions
// (metadata conflict_action=merge), optionally filtered by age. Backs
// `meept memory conflicts --since=48h` for post-hoc audit of what the
// conflict detector merged (tree 02 leaf L2).
func (h *EpistemicHandler) handleListConflicts(ctx context.Context, params json.RawMessage) (any, error) {
	mgr, err := h.managerOrErr()
	if err != nil {
		return nil, err
	}
	var p listConflictsParams
	if len(params) > 0 {
		if _, err := strictjson.Decode(params, &p, strictjson.Policy("rpc.epistemic")); err != nil {
			return nil, fmt.Errorf("invalid params: %w", err)
		}
	}
	since := time.Now().Add(-time.Duration(p.SinceHours) * time.Hour)
	if p.SinceHours <= 0 {
		since = time.Time{}
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 50
	}
	claims, err := mgr.ListMergeClaims(ctx, since, limit)
	if err != nil {
		return nil, err
	}
	return listMemoriesResult{Memories: claims}, nil
}
