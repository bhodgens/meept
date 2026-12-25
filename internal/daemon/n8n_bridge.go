package daemon

// n8n_bridge.go — leaf 09's promote_workflow branch of the evolver
// approval bridge (plan 20261224-n8n-promotion). handleApprovedEvent
// dispatches here when the plan file's provenance action is
// promote_workflow (lifecycle.ProposalPromote); every other evolver
// action keeps the ApplyApprovedPlan skill path untouched.
//
// Same failure contract as the skill branch: the human signoff is already
// durable when plan.approved fires, so an actuator failure NEVER
// propagates back into the pump — it is logged and recorded on the plan
// file where the operator sees it (R2). PublishApproved emits its own
// audit line for every attempt that reaches the client.

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n/promotion"
)

// handleApprovedPromotion runs the publish stage for one approved
// promote_workflow plan.
func (c *Components) handleApprovedPromotion(planID, planPath string, logger *slog.Logger) {
	if c.N8nClient == nil || c.N8nRegistry == nil || c.N8nPlanSource == nil {
		// Subsystem dark ([n8n].enabled=false, the shipped default): the
		// decision was real, so it must not be silently consumed — the
		// plan lands failed with a user-visible reason and one Error log
		// (this event fires once per approval; no loop, no spam).
		logger.Error("evolver approval bridge: promote_workflow approved but n8n not configured; plan marked failed",
			"plan_id", planID, "plan", planPath)
		c.markPromotionUnconfigured(planPath)
		return
	}
	err := promotion.PublishApproved(c.ctx, c.N8nClient, c.N8nRegistry,
		c.N8nPlanSource, c.N8nScan, planPath)
	if err != nil {
		// PublishApproved already recorded the outcome on the plan file
		// (failed + reason section for terminal; approved-unapplied +
		// transient marker for an outage — R2/F2) and emitted the audit
		// line. The error rides here for the log only; the approval
		// stands.
		logger.Error("evolver approval bridge: n8n promotion publish failed (plan state carries the reason)",
			"plan_id", planID, "plan", planPath, "error", err)
	}
}

// markPromotionUnconfigured stamps the C4 terminal-failure markers for a
// promote plan approved while the subsystem is dark: promo-stage=failed +
// promo-error=publish + a `## Promotion failed` section naming the exact
// remedy. Surgical writers only (WritePromoMeta / ReplacePlanSection) —
// never a plan re-render.
func (c *Components) markPromotionUnconfigured(planPath string) {
	const reason = "n8n not configured ([n8n].enabled=false or base_url unset) — enable [n8n] and re-approve, or use `meept n8n abandon`"
	if err := promotion.WritePromoMeta(planPath, map[string]string{
		promotion.MetaKeyPromoStage: promotion.PromoStageFailed,
		promotion.MetaKeyPromoError: promotion.PromoErrorPublish,
	}); err != nil {
		c.Logger.Warn("evolver approval bridge: failed to stamp unconfigured promotion markers",
			"plan", planPath, "error", err)
		return
	}
	body := fmt.Sprintf("Promotion could not run: %s\n\nRecorded %s.\n",
		reason, time.Now().UTC().Format(time.RFC3339))
	if err := promotion.ReplacePlanSection(planPath, "Promotion failed", body); err != nil {
		c.Logger.Warn("evolver approval bridge: failed to write the promotion-failed section",
			"plan", planPath, "error", err)
	}
}
