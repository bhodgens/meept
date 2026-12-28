package daemon

// n8n_rpc.go — daemon-side implementation of the rpc.N8nOps seam
// (leaf 09). registerN8nPromotionRPC registers the n8n.* family exactly
// like registerIntakeStatusRPC: the handler always registers (a dark
// subsystem answers the not-configured envelope, never "method not
// found"), and the ops closure reads fresh Components fields so nothing
// is captured stale.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/rpc"
)

// n8nOps adapts Components to rpc.N8nOps. A nil/absent Components is
// legal (all-uncfgured posture).
type n8nOps struct {
	c      *Components
	logger *slog.Logger
}

func (o *n8nOps) Configured() bool {
	// F6c: the stop path keeps the handle fields non-nil (nil-ing them
	// raced with unsynchronised RPC reads), so the post-stop refusal
	// posture rides on the explicit stopped flag.
	return o.c != nil && !o.c.n8nStopped.Load() &&
		o.c.N8nClient != nil && o.c.N8nRegistry != nil && o.c.N8nPlanSource != nil
}

func (o *n8nOps) Status(ctx context.Context) (rpc.N8nStatusView, error) {
	view := rpc.N8nStatusView{Workflows: -1}
	if !o.Configured() {
		view.Note = "n8n not configured"
		return view, nil
	}
	view.Breaker = o.c.N8nClient.BreakerState()
	if view.Breaker == "closed" {
		// SearchWorkflows only when up (C3: never hammer an open
		// breaker; the gate would short-circuit anyway). A2: the
		// Limit:1 probe fetches one row purely to prove the instance
		// answers; the reported count is the wire's authoritative
		// search_workflows.count (total matches BEFORE the limit cut),
		// never len(page) — which is 1 whenever any workflow exists.
		_, total, err := o.c.N8nClient.SearchWorkflowsWithCount(ctx, n8n.SearchQuery{Limit: 1})
		if err != nil {
			view.Error = "workflow count probe failed: " + err.Error()
			view.Workflows = -1
		} else {
			view.Workflows = total
		}
	} else {
		view.Note = "breaker " + view.Breaker + ": live instance probe skipped (fail-open)"
	}
	published, drift, err := o.registryCounts()
	if err != nil {
		return view, fmt.Errorf("registry counts: %w", err)
	}
	view.Registry.Published = published
	view.Registry.Drift = drift
	return view, nil
}

// registryCounts tallies active rows by status (published + drift are the
// ListActive set; revoked/abandoned/not_found drop out of it).
func (o *n8nOps) registryCounts() (published, drift int, err error) {
	rows, err := o.c.N8nRegistry.ListActive()
	if err != nil {
		return 0, 0, err
	}
	for _, row := range rows {
		switch row.Status {
		case promotion.StatusPublished:
			published++
		case promotion.StatusDrift:
			drift++
		}
	}
	return published, drift, nil
}

// findPromotionPlan resolves a plan id to its promote plan file through
// the same manager precedence as the approval bridge (sink first).
func (o *n8nOps) findPromotionPlan(ctx context.Context, planID string) (*plan.Plan, error) {
	if o.c == nil {
		return nil, errors.New("n8n: components not wired")
	}
	var lastErr error
	for _, mgr := range []*plan.PlanManager{o.c.EvolverPlanManager, o.c.PlanManager} {
		if mgr == nil {
			continue
		}
		p, err := mgr.GetPlan(ctx, planID)
		if err == nil && p != nil && p.FilePath != "" {
			return p, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("plan not found")
	}
	return nil, lastErr
}

// RetryPlan re-drives one plan by its C4 stage (R2). Stage + promo-error
// come from promotion.StageOfPlan — the leaf-07 stale-marker rule: key on
// STAGE first, promo-error only as the transient-class discriminator.
func (o *n8nOps) RetryPlan(ctx context.Context, planID string) (rpc.N8nPlanResult, error) {
	res := rpc.N8nPlanResult{PlanID: planID}
	p, err := o.findPromotionPlan(ctx, planID)
	if err != nil {
		res.Reason = "plan not found: " + err.Error()
		return res, errors.New(res.Reason)
	}
	stage, promoErr, err := promotion.StageOfPlan(p.FilePath)
	if err != nil {
		res.Reason = "plan unreadable: " + err.Error()
		return res, errors.New(res.Reason)
	}
	res.Stage = stage

	switch stage {
	case promotion.PromoStageNone, promotion.PromoStageCreated:
		// Preview stage not finished: run one sweep pass NOW (the
		// sweeper's tick does the same on its interval). RunOnce is
		// single-flight and census-safe: untouched plans no-op.
		if o.c.N8nPromotionSweeper == nil {
			res.Reason = "preview sweeper not running"
			return res, errors.New(res.Reason)
		}
		advanced, sweepErr := o.c.N8nPromotionSweeper.RunOnce(ctx)
		if sweepErr != nil {
			res.Reason = "preview sweep failed to list plans: " + sweepErr.Error()
			return res, errors.New(res.Reason)
		}
		afterStage, _, stageErr := promotion.StageOfPlan(p.FilePath)
		if stageErr != nil {
			res.Reason = stageErr.Error()
			return res, stageErr
		}
		res.Stage = afterStage
		res.Success = afterStage != stage
		res.Reason = fmt.Sprintf("preview sweep ran, %d plan(s) advanced; this plan is now %s", advanced, afterStage)
		return res, nil

	case promotion.PromoStageTested, promotion.PromoStageApprovedUnapplied:
		// Post-affirmation re-drive of the pinned publish. Transient
		// failures re-tag and stay retryable; terminal failures are
		// recorded failed by PublishApproved itself. Either way the
		// reason text rides back as a success=false result so the CLI
		// shows the R2 triple (PublishApproved also stamped the plan).
		if err := promotion.PublishApproved(ctx, o.c.N8nClient, o.c.N8nRegistry,
			o.c.N8nPlanSource, o.c.N8nScan, p.FilePath); err != nil {
			res.Reason = err.Error()
			if after, _, serr := promotion.StageOfPlan(p.FilePath); serr == nil {
				res.Stage = after
			}
			return res, nil
		}
		res.Success = true
		res.Stage = promotion.PromoStagePublished
		res.Reason = "published (pinned version live, registry recorded)"
		return res, nil

	case promotion.PromoStagePublished:
		res.Success = true
		res.Reason = "already published (promo-applied marker; nothing to re-drive)"
		return res, nil

	case promotion.PromoStageFailed:
		// C7/R2: a terminal failure is refused with the reason visible —
		// the operator either abandons or fixes the config and revises
		// the plan (the stage machine owns re-entry). Returned as a
		// success=false result (not a handler error) so the CLI always
		// renders the id + stage + reason triple.
		// Transient-class values on stage=failed are stale markers from
		// pre-approval preview failures; those are re-drivable through
		// the same publish refusal semantics.
		res.Reason = fmt.Sprintf("promotion failed terminally (promo-error=%s); see the plan's 'Promotion failed' section; use `meept n8n abandon %s` to retire it", promoErr, planID)
		return res, nil

	default:
		res.Reason = "unknown promo-stage " + stage
		return res, nil
	}
}

// RetryAll: one preview sweep pass + the transient-approved re-drive
// under a manual episode id ('manual-'+RFC3339) that can never collide
// with a breaker outage episode (outage ids are raw RFC3339 stamps).
func (o *n8nOps) RetryAll(ctx context.Context) (rpc.N8nRetryAllView, error) {
	var view rpc.N8nRetryAllView
	view.EpisodeID = "manual-" + time.Now().UTC().Format(time.RFC3339)
	if o.c.N8nPromotionSweeper != nil {
		advanced, err := o.c.N8nPromotionSweeper.RunOnce(ctx)
		if err != nil {
			view.Error = "preview sweep: " + err.Error()
		}
		view.PreviewAdvanced = advanced
	}
	attempts, err := promotion.RetryTransientApproved(ctx, o.c.N8nClient, o.c.N8nRegistry,
		o.c.N8nPlanSource, o.c.N8nScan, view.EpisodeID)
	if err != nil {
		if view.Error != "" {
			view.Error += "; "
		}
		view.Error += "auto-retry pass: " + err.Error()
		return view, err
	}
	view.AutoRetries = attempts
	return view, nil
}

// AbandonPlan: per-step teardown, errors collected not fatal (leaf doc).
func (o *n8nOps) AbandonPlan(ctx context.Context, planID string) (rpc.N8nAbandonView, error) {
	view := rpc.N8nAbandonView{PlanID: planID}
	p, err := o.findPromotionPlan(ctx, planID)
	if err != nil {
		view.Errors = append(view.Errors, "plan not found: "+err.Error())
		return view, fmt.Errorf("abandon: %w", err)
	}
	var proposalID, wfid string
	if pid, wf, merr := planMetaSnapshot(p.FilePath); merr == nil {
		proposalID = pid
		wfid = wf
	} else {
		view.Errors = append(view.Errors, "plan meta read: "+merr.Error())
	}
	view.ProposalID = proposalID
	view.WorkflowID = wfid

	// Teardown order: unpublish (kill the live triggers) -> archive ->
	// registry -> plan. A failure at any step records the error and the
	// sequence continues best-effort — the operator sees exactly which
	// half-happened.
	if wfid != "" {
		if err := o.c.N8nClient.UnpublishWorkflow(ctx, wfid); err != nil {
			view.Errors = append(view.Errors, "unpublish: "+err.Error())
		} else {
			view.Unpublished = true
		}
		if err := o.c.N8nClient.ArchiveWorkflow(ctx, wfid); err != nil {
			view.Errors = append(view.Errors, "archive: "+err.Error())
		} else {
			view.Archived = true
		}
	}
	if proposalID != "" {
		if err := o.c.N8nRegistry.MarkStatus(proposalID, promotion.StatusAbandoned, "abandoned via n8n.abandon"); err != nil {
			view.Errors = append(view.Errors, "registry: "+err.Error())
		} else {
			view.RegistrySaved = true
		}
	}
	// Plan teardown: pending plans reject (signoff + reason visible);
	// plans already past approval (approved/failed — the common abandon
	// case after a terminal publish failure) cancel with reason.
	mgr := o.managerFor(p)
	if p != nil {
		switch p.State {
		case plan.StatePendingApproval:
			if err := mgr.RejectPlan(ctx, planID, "", "n8n-operator", "promotion abandoned by operator"); err != nil {
				view.Errors = append(view.Errors, "plan reject: "+err.Error())
			} else {
				view.PlanCancelled = true
			}
		default:
			if err := mgr.CancelPlan(ctx, planID, "promotion abandoned by operator"); err != nil {
				view.Errors = append(view.Errors, "plan cancel: "+err.Error())
			} else {
				view.PlanCancelled = true
			}
		}
	}
	if len(view.Errors) > 0 {
		// Per-step errors ride in the payload (never lost by the RPC
		// error path) — the operator sees exactly which half happened.
		o.logger.Warn("n8n abandon completed with step errors",
			"plan_id", planID, "errors", len(view.Errors))
		return view, nil
	}
	return view, nil
}

// RevokeAll: ListActive -> Unpublish each -> MarkStatus(revoked).
// Per-item results, never abort (kill-switch UX must complete).
func (o *n8nOps) RevokeAll(ctx context.Context) (rpc.N8nRevokeAllView, error) {
	var view rpc.N8nRevokeAllView
	rows, err := o.c.N8nRegistry.ListActive()
	if err != nil {
		view.Error = err.Error()
		return view, err
	}
	for _, row := range rows {
		item := rpc.N8nRevokeItem{ProposalID: row.ProposalID, WorkflowID: row.WorkflowID}
		if err := o.c.N8nClient.UnpublishWorkflow(ctx, row.WorkflowID); err != nil {
			item.Error = "unpublish: " + err.Error()
			view.Items = append(view.Items, item)
			continue
		}
		if err := o.c.N8nRegistry.MarkStatus(row.ProposalID, promotion.StatusRevoked, "revoked via n8n.revoke"); err != nil {
			item.Error = "registry: " + err.Error()
			view.Items = append(view.Items, item)
			continue
		}
		item.Revoked = true
		o.logger.Info("n8n promotion revoked", "proposal_id", row.ProposalID, "workflow_id", row.WorkflowID)
		view.Items = append(view.Items, item)
	}
	return view, nil
}

// managerFor returns the PlanManager that owns a resolved plan (the same
// precedence order findPromotionPlan walked).
func (o *n8nOps) managerFor(p *plan.Plan) *plan.PlanManager {
	for _, mgr := range []*plan.PlanManager{o.c.EvolverPlanManager, o.c.PlanManager} {
		if mgr == nil {
			continue
		}
		if got, err := mgr.GetPlan(context.Background(), p.ID); err == nil && got != nil {
			return mgr
		}
	}
	if o.c.EvolverPlanManager != nil {
		return o.c.EvolverPlanManager
	}
	return o.c.PlanManager
}

// planMetaSnapshot reads the proposal id + promo-wfid out of a plan file
// through the same parser the plan store uses (ExtraMeta survives the
// round trip — C4). Errors surface for the caller's per-step log.
func planMetaSnapshot(path string) (proposalID, wfid string, err error) {
	parsed, err := plan.ParsePlan(path)
	if err != nil {
		return "", "", err
	}
	for _, kv := range parsed.ExtraMeta {
		switch kv.Key {
		case "proposal_id":
			proposalID = kv.Value
		case promotion.MetaKeyPromoWfID:
			wfid = kv.Value
		}
	}
	return proposalID, wfid, nil
}

// registerN8nPromotionRPC registers the n8n.* RPC family. Nil-safe: no
// server -> no-op; a dark subsystem still answers n8n.status with the
// not-configured envelope.
func registerN8nPromotionRPC(c *Components, server *rpc.Server, logger *slog.Logger) {
	if server == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	ops := &n8nOps{c: c, logger: logger.With("component", "n8n-rpc")}
	rpc.NewN8nPromotionHandler(ops).RegisterN8nMethods(server)
	logger.Info("n8n promotion RPC handlers registered", "configured", ops.Configured())
}

var _ rpc.N8nOps = (*n8nOps)(nil)
