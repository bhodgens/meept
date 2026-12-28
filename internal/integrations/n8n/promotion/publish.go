package promotion

// publish.go — the C4 publish actuator (leaf 07; master.md C4 tested->
// published, C6 enforcement scan, C7/R2 retry semantics). The single
// post-affirmation path: PublishApproved re-scans the FETCHED instance
// state, publishes the PINNED promo-versionid (never the current draft —
// the human affirmed a specific trace, R3), awaits trigger activation,
// records the C5 registry row, and stamps the promo-applied idempotency
// marker (mirrors the evolver "- applied:" line).
//
// R2 failure split AFTER approval (the core rule):
//   - TRANSIENT (C7 IsTransient: breaker_open, HTTP_429/5xx, transport):
//     stage moves to approved-unapplied (the frozen C4 post-approval
//     transient value — review fix-wave A F2), plan status stays
//     approved, and promo-error carries the transient class:
//     "publish:transient" (optionally "publish:transient:<episode-id>"
//     once the auto-retry has consumed an episode). Never failed, never
//     silently consumed — the user's reattempt decision rides out
//     through 09's retry listing. Re-drive candidates (manual
//     PublishApproved, RetryTransientApproved, RecoverApprovedPromotions)
//     accept BOTH tested and approved-unapplied: a plan parked by an
//     older build at tested+marker stays recoverable.
//   - TERMINAL (validation 4xx, review_required, policy refusal, scan
//     block, activation failed): stage=failed + promo-error=publish (the
//     plain C4-frozen value; failed already implies terminal) + a
//     `## Promotion failed` reason section + one result=err audit line.
//     Never auto-retried: a subsequent sweep performs ZERO client calls
//     for a failed plan.
//
// Transient-marker shape decision (leaf brief census check): stage_test.go
// pins the six promo-* keys only through SURVIVAL assertions
// (TestStageMetaRoundTrip checks each key "survives", never key count),
// but stage.go's header declares the six keys a FROZEN grep contract
// ("only these six 'promo-' keys may ever appear"). To honour both, no
// seventh key is introduced: transient-vs-terminal is encoded in the
// promo-error VALUE. The episode id suffix survives daemon restarts, so
// the auto-retry-once-per-breaker-episode bookkeeping is disk state, not
// memory (leaf review checklist: "retry-once bookkeeping survives restart").
//
// Audit format is string-copied from the leaf doc and modeled on
// internal/skills/lifecycle/evolver.go's ApplyApprovedPlan line
// ("applied evolver plan %s action=%s proposal=%s result=%s"):
//
//	applied n8n promotion plan <file> proposal=<id> workflow=<wfid> version=<vid> result=<ok|err>[ error=<text>]
//
// Every publish ATTEMPT that reaches the client emits exactly one audit
// line; preconditions refusals and transient outages emit none (R1
// no-log-spam; a refusal never attempted the publish).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/plan"
)

// Compile-time proof the frozen client satisfies the publish seam.
var _ PublishClient = (*n8n.Client)(nil)

// publishAffirmedStates is the status allow-set for the publish gate
// (contract ruling 2026-12-27, live n8n acceptance). The old gate
// required status == "approved" — a state production never rests in:
// ApprovePlan does NOT stop at approved. With a TaskCreator wired,
// Synthesize advances approved -> synthesizing -> executing ->
// completed within seconds of the plan.approved bus event, and the
// bridge handler reads the plan file mid-transition. Every state here
// is affirmed-or-later: the human already said yes, so the publish
// precondition must accept the whole approved family, not one
// instantaneous stop on the way through.
var publishAffirmedStates = map[string]bool{
	string(plan.StateApproved):     true,
	string(plan.StateSynthesizing): true,
	string(plan.StateExecuting):    true,
	string(plan.StateCompleted):    true,
	string(plan.StateConfirmed):    true,
}

// publishLagStates marks the event-race status: the plan.approved event
// fired (the store is approved-family) but the file re-render has not
// landed yet, so the file still says pending_approval. This is
// TRANSIENT, not a refusal: return the lag error WITHOUT marking the
// plan failed and WITHOUT consuming any episode — the periodic
// recovery sweep re-picks the plan seconds later once the file catches
// up (live finding 2026-12-27: every approval hit this race and was
// refused as "not approved").
var publishLagStates = map[string]bool{
	string(plan.StatePendingApproval): true,
}

// publishNeverAffirmedStates are terminal refusals: rejected/cancelled
// means the human said no (never publish); planning/draft means the
// plan was never approved. Failed falls into the generic terminal
// refusal below (it carries no affirmation).
var publishNeverAffirmedStates = map[string]bool{
	string(plan.StateCancelled): true,
	string(plan.StatePlanning):  true,
	string(plan.StateDraft):     true,
}

// statusLagsApprovalError is the transient status-gate error (no
// failed-marking, no episode consumed); named so callers/tests can
// match it without stringifying the message at each site.
const statusLagsApprovalErrText = "plan file status lags approval; recovery sweep re-drives"

// statusGateError classifies a non-affirmed file status for the publish
// gate: (true) = transient lag (retry later, change nothing),
// (false, reason) = terminal refusal.
func statusGateError(status string) (lag bool, reason string) {
	if publishLagStates[status] {
		return true, statusLagsApprovalErrText
	}
	if publishNeverAffirmedStates[status] {
		return false, fmt.Sprintf("plan status=%q was never affirmed (cancelled/planning/draft refuse the publish)", status)
	}
	return false, fmt.Sprintf("plan status=%q is outside the approved family {approved synthesizing executing completed confirmed} (publish requires the human affirmation)", status)
}

// PublishClient extends the frozen N8nClient seam (preview.go) with the
// one verb the publish actuator adds. *n8n.Client satisfies it directly
// (breaker-gated, C3). Do not rename: leaf 09 binds the concrete client.
type PublishClient interface {
	N8nClient
	PublishWorkflow(ctx context.Context, id, versionID string) (*n8n.PublishResult, error)
}

// promo-error value grammar for the publish stage (R2 marker).
//
//	publish                       terminal failure recorded at publish (stage=failed; C4 plain value)
//	publish:transient             tested+approved, publish failed transiently, not yet auto-retried
//	publish:transient:<episode>   auto-retry already consumed breaker episode <episode> (disk state)
const (
	promoErrorPublishTransientPrefix = PromoErrorPublish + ":transient"
	// transientSep separates the class; the episode id (everything after
	// the SECOND separator, colons allowed — RFC3339 open-at stamps) is
	// an opaque caller token from the breaker (09 supplies the
	// open-transition timestamp).
	transientSep = ":"
)

// draftMovedReason builds the F1 terminal refusal: the fetched DRAFT
// version no longer equals the pinned approved version, so the graph the
// scan sees is not the graph that would go live. Re-preview/re-approve is
// the only remedy — publishing the stale pin could ship an unaffirmed
// snapshot, skipping the pin would publish an unapproved draft.
func draftMovedReason(draftVID, pinnedVID string) string {
	return fmt.Sprintf("draft moved since approval (versionId %s != approved %s) — re-preview/re-approve required", draftVID, pinnedVID)
}

// Activation await cadence (leaf doc: 250ms polls, 10s cap). Package vars
// so tests can shorten the budget without sleeping a real 10s.
var (
	activationPollInterval = 250 * time.Millisecond
	activationPollCap      = 10 * time.Second
)

// PromoErrorTransientTag builds the transient promo-error value for an
// auto-retry episode (episode "" = plain marker for a manual-attempt
// transient). Frozen helper for leaf 09's retry listing.
func PromoErrorTransientTag(episode string) string {
	if episode == "" {
		return promoErrorPublishTransientPrefix
	}
	return promoErrorPublishTransientPrefix + transientSep + episode
}

// PromoErrorIsTransientPublish reports whether a promo-error value marks
// the R2 post-approval transient state (stage stays tested).
func PromoErrorIsTransientPublish(v string) bool {
	return v == promoErrorPublishTransientPrefix ||
		strings.HasPrefix(v, promoErrorPublishTransientPrefix+transientSep)
}

// PromoErrorTransientEpisode returns the auto-retry episode id recorded
// in a transient promo-error value, "" when plain/absent.
func PromoErrorTransientEpisode(v string) string {
	if v == promoErrorPublishTransientPrefix {
		return ""
	}
	if rest, ok := strings.CutPrefix(v, promoErrorPublishTransientPrefix+transientSep); ok {
		return rest
	}
	return ""
}

// StageOfPlan reads a plan file's C4 stage + promo-error through the same
// parser the daemon uses. FROZEN seam for leaf 09's retry/abandon listing
// (the stage helpers themselves stay unexported per leaf 06's gate).
func StageOfPlan(path string) (stage, promoError string, err error) {
	data, err := os.ReadFile(path) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return "", "", fmt.Errorf("promotion publish: read plan: %w", err)
	}
	parsed, perr := plan.ParsePlanContent(string(data))
	if perr != nil {
		return "", "", fmt.Errorf("promotion publish: parse plan: %w", perr)
	}
	return readStage(parsed.ExtraMeta), stageValue(parsed.ExtraMeta, MetaKeyPromoError), nil
}

// ---------------------------------------------------------------------------
// PublishApproved — the single post-affirmation actuator call (R3)
// ---------------------------------------------------------------------------

// PublishApproved drives one approved, traced plan to published:
// preconditions -> enforcement scan on the FETCHED workflow -> pinned
// PublishWorkflow -> activation await -> registry Upsert + Meta markers +
// audit line. Safe to call twice: a published plan (promo-applied marker)
// is a nil-error no-op emitting no audit line (R3 "one ApprovePlan call
// reaches published; second call idempotent").
//
// Errors: a refusal (precondition) or a recorded terminal failure both
// return a non-nil error for the CLI/bridge to surface; a transient
// outage returns a non-nil error too, but the plan stays tested+approved
// with the promo-error transient marker — the exact R2 reattempt state.
func PublishApproved(ctx context.Context, c PublishClient, reg *Registry, pr PlanSource, scan ScanConfig, planPath string) error {
	return publishApproved(ctx, c, reg, pr, scan, planPath, "")
}

// publishApproved is the shared core. episode is the auto-retry episode
// token ("" = manual/CLI call): a transient failure re-tags promo-error
// with it so RetryTransientApproved never double-auto-retries the same
// breaker episode across daemon restarts.
func publishApproved(ctx context.Context, c PublishClient, reg *Registry, pr PlanSource, scan ScanConfig, planPath, episode string) error {
	if c == nil || reg == nil || pr == nil {
		return fmt.Errorf("promotion publish: missing client, registry, or plan source")
	}
	data, err := os.ReadFile(planPath) //nolint:gosec // caller-supplied plan path
	if err != nil {
		return fmt.Errorf("promotion publish: read plan: %w", err)
	}
	parsed, err := plan.ParsePlanContent(string(data))
	if err != nil {
		return fmt.Errorf("promotion publish: parse plan: %w", err)
	}
	meta := parsed.ExtraMeta
	proposalID := metaValue(meta, metaKeyProposalID)
	wfid := stageValue(meta, MetaKeyPromoWfID)
	versionID := stageValue(meta, MetaKeyPromoVersionID)

	// Census guard (same discipline as the preview sweeper): refuse to
	// write promo state onto a plan that does not carry promote provenance.
	if metaValue(meta, metaKeyOrigin) != originSkillEvolver ||
		metaValue(meta, metaKeyAction) != actionPromoteWorkflow {
		return fmt.Errorf("promotion publish: %s: not an evolver promote_workflow plan (origin/action Meta keys absent)", filepath.Base(planPath))
	}

	// Idempotency gate BEFORE any client traffic (T6): a published plan is
	// a no-op. Checked before the "not tested" refusal so the second call
	// on a succeeded plan never reads as an error.
	if readStage(meta) == PromoStagePublished {
		return nil
	}

	// Preconditions (hard, R3): the human affirmed a SPECIFIC trace.
	// Never publish a draft nobody saw: the plan must carry an
	// affirmed-family status (the live-acceptance fix: production
	// races past "approved" into synthesizing/executing/completed, so
	// the gate accepts the whole approved family and refuses only
	// never-affirmed terminal states; pending_approval is the file-lag
	// race, a transient no-mark error), and the pinned version id must
	// exist. Refusals emit zero client calls and no audit line.
	// Stage: tested is the normal post-preview state; approved-unapplied
	// re-drives too (F2 — the transient parking stage), and
	// tested+marker plans parked by pre-F2 builds remain re-drivable.
	if st := readStage(meta); st != PromoStageTested && st != PromoStageApprovedUnapplied {
		return fmt.Errorf("promotion publish: refusing %s: promo-stage=%q, want %q or %q (the dry-run trace is missing or already terminal)",
			filepath.Base(planPath), st, PromoStageTested, PromoStageApprovedUnapplied)
	}
	if !publishAffirmedStates[parsed.Status] {
		lag, reason := statusGateError(parsed.Status)
		if lag {
			// Event race (live finding 2026-12-27): the approval fired
			// but the file re-render has not landed. Transient by
			// design: NO failed-marking, NO episode consumed — the
			// recovery sweep re-drives seconds later.
			return fmt.Errorf("promotion publish: %s: %s (status=%q)",
				filepath.Base(planPath), statusLagsApprovalErrText, parsed.Status)
		}
		return fmt.Errorf("promotion publish: refusing %s: %s", filepath.Base(planPath), reason)
	}
	if wfid == "" {
		return fmt.Errorf("promotion publish: refusing %s: promo-wfid absent (no workflow to publish)", filepath.Base(planPath))
	}
	if versionID == "" {
		return fmt.Errorf("promotion publish: refusing %s: promo-versionid absent (nothing pinned to publish)", filepath.Base(planPath))
	}

	audit := func(result, errText string) {
		msg := fmt.Sprintf("applied n8n promotion plan %s proposal=%s workflow=%s version=%s result=%s",
			filepath.Base(planPath), proposalID, wfid, versionID, result)
		if errText != "" {
			msg += " error=" + errText
		}
		slog.Info(msg)
	}

	// --- Enforcement scan on the INSTANCE state (C6), not the proposal's
	// remembered code: a stale-code publish must be impossible. This is
	// the enforcing gate; the preview rendered the same rules as info.
	wf, err := c.GetWorkflowDetails(ctx, wfid, "full")
	if err != nil {
		if isTransient(err) {
			return markPublishTransient(ctx, pr, planPath, episode, err)
		}
		reason := describeAPIError(err)
		if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
			return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
		}
		audit("err", reason)
		return fmt.Errorf("promotion publish: %s", reason)
	}
	// F1 (BLOCKER): the scan below runs on the CURRENT DRAFT the fetch
	// returned, but the publish ships the PINNED promo-versionid. If the
	// draft moved between approval and publish, the scanned graph is not
	// the graph the human affirmed — scanning the draft while publishing
	// the pin is the exact mismatch this guard kills. Terminal: neither
	// the stale pin (unaffirmed snapshot risk) nor the new draft
	// (unapproved) may go live; the remedy is re-preview + re-approve.
	// Zero publish calls, one result=err audit line.
	if wf.VersionID != versionID {
		reason := draftMovedReason(wf.VersionID, versionID)
		if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
			return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
		}
		audit("err", reason)
		return fmt.Errorf("promotion publish: %s", reason)
	}
	if findings := Findings(Scan(wf, scan)); findings.Blocks() {
		reason := renderBlockReason(findings)
		// The human's retry re-scans too (config may change) — but THIS
		// attempt never reaches the publish call: zero publish requests,
		// proven by the T3 fake recorder.
		if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
			return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
		}
		audit("err", reason)
		return fmt.Errorf("promotion publish: policy scan refused: %s", reason)
	}

	// --- A4: a re-drive must never re-publish what is already published or
	// still activating. The fetch above is the instance state the
	// enforcement scan and the F1 pin guard already ran on; a previous
	// attempt may have landed the activation after this plan was parked
	// transient (in_progress at the poll cap), or failed only at the
	// registry/Meta write. Re-issuing publish_workflow on every recovery
	// tick would be both a fresh publish request per tick for a pending
	// activation and an unbounded retry of a 429/5xx, contradicting the
	// once-per-episode re-drive contract.
	state := classifyPublishState(wf, versionID)
	var (
		res *n8n.PublishResult
		ps  *n8n.PublicationStatus
	)
	if state == publishStateNeedsPublish {
		// --- Pinned publish: versionID comes from the plan Meta (the
		// trace the human saw), never the current draft head.
		res, err = c.PublishWorkflow(ctx, wfid, versionID)
		if err != nil {
			if isTransient(err) {
				return markPublishTransient(ctx, pr, planPath, episode, err)
			}
			reason := describeAPIError(err)
			if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
				return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
			}
			audit("err", reason)
			return fmt.Errorf("promotion publish: %s", reason)
		}
		if res == nil {
			reason := "publish_workflow returned no result"
			if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
				return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
			}
			audit("err", reason)
			return fmt.Errorf("promotion publish: %s", reason)
		}

		// --- Enterprise review gate (mcp-tools-reference.md §publish_workflow
		// notes, >=2.50): success=false + reason=review_pending |
		// changes_requested | review_required. TERMINAL per C7 — the fix is an
		// editor action (submit the version for review), not a retry.
		if res.Reason != "" {
			reason := fmt.Sprintf("publish blocked by n8n review policy (reason=%s): %s — open the workflow in the n8n editor, submit version %s for review, and re-run the promotion after a reviewer approves it; retrying without approval cannot succeed",
				res.Reason, orDefault(res.Error, "the version has no approved review"), versionID)
			if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
				return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
			}
			audit("err", reason)
			return fmt.Errorf("promotion publish: %s", reason)
		}
		ps = res.PublicationStatus
	} else {
		// Already live for the pin, or its activation is underway: no
		// publish call. The live case needs no await either; the activating
		// case awaits the publication already in flight.
		slog.Info(fmt.Sprintf("n8n promotion publish: skipping publish_workflow for %s (instance state=%s)",
			filepath.Base(planPath), state))
		if state == publishStateActivating {
			ps = wf.PublicationStatus
		}
	}

	// --- Await activation (C1: publicationStatus present >= 2.50 with the
	// publication service; absent -> pre-2.50 fallback via activeVersionId).
	if state == publishStateLive {
		// Nothing to await: the pinned version already is the live one.
	} else if ps != nil {
		if err := awaitActivation(ctx, c, wfid, versionID, ps); err != nil {
			if isActivationPending(err) {
				// in_progress at the 10s cap: state unknown-but-not-live.
				// Tested + transient marker so a re-drive can finish the
				// activation without re-publishing guesswork.
				return markPublishTransient(ctx, pr, planPath, episode, err)
			}
			reason := err.Error()
			if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
				return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
			}
			audit("err", reason)
			return fmt.Errorf("promotion publish: %s", reason)
		}
	} else {
		// Pre-2.50 / publication service off: re-read, activeVersionId
		// must equal the pinned version (master C1 verbatim).
		after, err := c.GetWorkflowDetails(ctx, wfid, "full")
		if err != nil {
			if isTransient(err) {
				return markPublishTransient(ctx, pr, planPath, episode, err)
			}
			reason := describeAPIError(err)
			if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
				return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
			}
			audit("err", reason)
			return fmt.Errorf("promotion publish: %s", reason)
		}
		if after.ActiveVersionID != versionID {
			reason := fmt.Sprintf("publish did not make the pinned version live: activeVersionId=%q want %q",
				after.ActiveVersionID, versionID)
			if mErr := markPublishFailed(ctx, pr, planPath, reason); mErr != nil {
				return fmt.Errorf("%s (and recording it failed: %v)", reason, mErr)
			}
			audit("err", reason)
			return fmt.Errorf("promotion publish: %s", reason)
		}
	}

	// --- Success. Registry FIRST (a live workflow without a kill-switch
	// row is the worse crash window: Meta first could strand an active
	// workflow off the revoke list), then the stage markers, then audit.
	if err := reg.Upsert(Promotion{
		ProposalID:        proposalID,
		PlanPath:          planPath,
		WorkflowID:        wfid,
		ApprovedVersionID: versionID,
		Status:            StatusPublished,
	}); err != nil {
		// The publish itself landed; failing the ledger must not claim a
		// terminal promotion failure (R2). Tested+transient keeps the
		// plan user-retryable — the re-drive re-publishes the same pinned
		// version idempotently and retries the ledger write.
		return markPublishTransient(ctx, pr, planPath, episode, err)
	}
	applied := time.Now().UTC().Format(time.RFC3339)
	// NOTE (leaf 09 consumers): a plan that recovered via auto-retry
	// keeps its stale promo-error transient value — the frozen
	// WritePromoMeta cannot delete lines, only overwrite. promo-stage
	// (+promo-applied) is the authority; never key a retry listing on
	// promo-error without checking stage in {tested, approved-unapplied}
	// first (exactly what publishTransientCandidate does).
	if err := pr.WriteMeta(ctx, planPath, map[string]string{
		MetaKeyPromoStage:   PromoStagePublished,
		MetaKeyPromoApplied: applied,
	}); err != nil {
		return fmt.Errorf("promotion publish: workflow live but stage Meta write failed: %w", err)
	}
	audit("ok", "")
	return nil
}

// ---------------------------------------------------------------------------
// Activation await
// ---------------------------------------------------------------------------

// errActivationPending marks the bounded-poll give-up: NOT a failure, a
// "state not yet known" handoff back to the retry path (R2 reattempt).
type errActivationPendingT struct{ err error }

func (e *errActivationPendingT) Error() string { return e.err.Error() }
func (e *errActivationPendingT) Unwrap() error { return e.err }

// isActivationPending reports the pending sentinel. The sentinel wraps a
// *n8n.APIError{Code:"activation_pending"} so re-drives and any consumer
// that re-checks agree it is a "not yet known" handoff, never terminal.
func isActivationPending(err error) bool {
	var p *errActivationPendingT
	return errors.As(err, &p)
}

// awaitActivation watches the publication through to a terminal status.
// publicationStatus.status: published -> ok; partial | failed -> terminal
// (spec: success requires status published); in_progress -> poll
// get_workflow_details every activationPollInterval up to
// activationPollCap, then the pending sentinel. Bounded by construction
// (leaf self-check: no infinite poll) and by ctx.
func awaitActivation(ctx context.Context, c PublishClient, wfid, versionID string, start *n8n.PublicationStatus) error {
	if err := judgePublication(start, versionID); err != nil {
		if !isActivationPending(err) {
			return err
		}
	} else {
		return nil
	}
	deadline := time.Now().Add(activationPollCap)
	for {
		if ctx.Err() != nil {
			return fmt.Errorf("promotion publish: activation await interrupted: %w", ctx.Err())
		}
		if !time.Now().Before(deadline) {
			return &errActivationPendingT{&n8n.APIError{
				Tool:    "publish_workflow",
				Code:    "activation_pending",
				Message: fmt.Sprintf("trigger activation still in_progress for version %s after %s; the publication may still land — retry the publish to re-check", versionID, activationPollCap),
			}}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("promotion publish: activation await interrupted: %w", ctx.Err())
		case <-time.After(activationPollInterval):
		}
		wf, err := c.GetWorkflowDetails(ctx, wfid, "full")
		if err != nil {
			if isTransient(err) {
				return &errActivationPendingT{err}
			}
			return fmt.Errorf("activation poll: %s", describeAPIError(err))
		}
		if wf.PublicationStatus == nil {
			// Publication service vanished mid-flight (config flip): the
			// pre-2.50 rule applies — activeVersionId is the truth.
			if wf.ActiveVersionID == versionID {
				return nil
			}
			continue
		}
		if err := judgePublication(wf.PublicationStatus, versionID); err != nil {
			if !isActivationPending(err) {
				return err
			}
			continue // still in_progress — keep polling inside the cap
		}
		return nil
	}
}

// judgePublication maps a publicationStatus to ok / pending / terminal.
// F5: a "published" verdict alone is not enough — the publication must
// name the PINNED version as live (mirror of the pre-2.50 fallback's
// ActiveVersionID == versionID rule). An instance reporting published for
// some other live version is treated as activation-pending (re-drivable,
// never terminal), exactly like the in_progress handoff.
func judgePublication(ps *n8n.PublicationStatus, versionID string) error {
	switch ps.Status {
	case "published":
		if ps.LiveVersionID != versionID {
			return &errActivationPendingT{&n8n.APIError{
				Tool:    "publish_workflow",
				Code:    "activation_pending",
				Message: fmt.Sprintf("publication reports status published but liveVersionId=%q != pinned version %q; the pinned version is not the live one — re-check before treating the promotion as landed", ps.LiveVersionID, versionID),
			}}
		}
		return nil
	case "in_progress":
		return &errActivationPendingT{&n8n.APIError{
			Tool:    "publish_workflow",
			Code:    "activation_pending",
			Message: fmt.Sprintf("activation in_progress for version %s", versionID),
		}}
	default: // partial, failed, not_published, unknown
		detail := strings.TrimSpace(ps.ErrorMessage)
		if detail == "" {
			var trig []string
			for _, t := range ps.Triggers {
				if t.Status == "failed" && strings.TrimSpace(t.ErrorMessage) != "" {
					trig = append(trig, t.NodeID+": "+t.ErrorMessage)
				}
			}
			detail = strings.Join(trig, "; ")
		}
		return fmt.Errorf("activation ended with status %q for version %s: %s",
			ps.Status, versionID, orDefault(detail, "no error detail from n8n"))
	}
}

// publishState is the pre-publish read of the instance: what the fetched
// draft says about the pinned version's publication (A4).
type publishState int

const (
	// publishStateNeedsPublish: the pin is neither live nor activating —
	// issue publish_workflow.
	publishStateNeedsPublish publishState = iota
	// publishStateLive: the pinned version already IS the live one (a
	// previous attempt landed, or only the bookkeeping write failed).
	publishStateLive
	// publishStateActivating: an activation for the pin is in progress
	// (typically the previous attempt gave up at the poll cap).
	publishStateActivating
)

func (s publishState) String() string {
	switch s {
	case publishStateLive:
		return "live"
	case publishStateActivating:
		return "activating"
	default:
		return "needs-publish"
	}
}

// classifyPublishState maps the workflow fetched before publishing to the
// publish decision. PublicationStatus (>= 2.50) is authoritative when
// present — activeVersionId is already set early by instances with the
// publication service, so it must NOT be read as "live" there. On a
// pre-2.50 instance (no publicationStatus) activeVersionId is the truth,
// exactly like awaitActivation's fallback.
func classifyPublishState(wf *n8n.Workflow, versionID string) publishState {
	if wf == nil {
		return publishStateNeedsPublish
	}
	if ps := wf.PublicationStatus; ps != nil {
		switch ps.Status {
		case "published":
			if ps.LiveVersionID == versionID {
				return publishStateLive
			}
			// Published for some OTHER version: the pin is not live, so
			// publishing it is the correct move (judgePublication would
			// treat the mismatch as pending, never terminal).
			return publishStateNeedsPublish
		case "in_progress":
			// Activation underway. Bound the short-circuit to the pin
			// itself: an in_progress for a DIFFERENT version must not
			// suppress the publish that asks for the pin.
			if ps.PendingVersionID == "" || ps.PendingVersionID == versionID {
				return publishStateActivating
			}
			return publishStateNeedsPublish
		}
		return publishStateNeedsPublish
	}
	if wf.ActiveVersionID == versionID {
		return publishStateLive
	}
	return publishStateNeedsPublish
}

// ---------------------------------------------------------------------------
// Auto-retry-once after breaker recovery (R1 + R2 boundary)
// ---------------------------------------------------------------------------

// RetryTransientApproved re-drives every listed plan sitting in the
// post-approval publish-transient state (stage tested or
// approved-unapplied, status in the approved family, F2 candidate
// set), EXACTLY ONCE
// per breaker episode. episodeID is the caller's opaque episode token
// (09 passes the
// breaker open-at timestamp); the token is persisted in the plan's
// promo-error value BEFORE the re-drive call, so a daemon restart cannot
// auto-retry the same episode twice (leaf review checklist). After the
// episode is consumed only the manual user path (PublishApproved) remains
// — R2's reattempt decision stays with the human. Terminal (failed)
// plans are never listed as candidates and receive zero client calls.
//
// Returns the number of plans re-driven this call (attempts, not
// successes — a further transient keeps the marker with the episode tag).
// The error is non-nil only when the plan listing itself failed.
//
// PLAN-SOURCE CONTRACT (leaf 09): the listing MUST include approved plans
// parked in the publish-transient state, not just pending_approval ones
// — an approved plan is exactly what R2 says stays user- and episode-
// retryable. DefaultPlanSource (preview-era, status=pending_approval
// filter) is intentionally NOT extended here (file ownership); 09's
// sink-store adapter covers approved + promote provenance, and
// publishTransientCandidate below re-verifies every precondition from
// disk regardless of what the lister returns, so an over-inclusive list
// is safe.
func RetryTransientApproved(ctx context.Context, c PublishClient, reg *Registry, pr PlanSource, scan ScanConfig, episodeID string) (int, error) {
	if c == nil || reg == nil || pr == nil {
		return 0, fmt.Errorf("promotion publish: auto-retry missing client, registry, or plan source")
	}
	if episodeID == "" {
		return 0, fmt.Errorf("promotion publish: auto-retry requires a non-empty breaker episode id")
	}
	plans, err := pr.ListPendingPromotions(ctx)
	if err != nil {
		return 0, err
	}
	attempts := 0
	for _, pp := range plans {
		if ctx.Err() != nil {
			break
		}
		if !publishTransientCandidate(pp.Path, episodeID) {
			continue
		}
		// Pre-tag the episode (disk first, call second): a crash during
		// the re-drive still counts as the one auto-attempt for this
		// episode; a second sweep of the SAME episode then sees
		// recorded==episode and skips (zero calls).
		if err := pr.WriteMeta(ctx, pp.Path, map[string]string{
			MetaKeyPromoError: PromoErrorTransientTag(episodeID),
		}); err != nil {
			continue // unwritable plan: next tick/episode tries again
		}
		attempts++
		// Per-plan outcomes are absorbed exactly like the manual path:
		// a further transient keeps the marker re-tagged with this
		// episode (no double-retry next sweep), a terminal failure was
		// already recorded on the plan by publishApproved (failed +
		// section + one audit line). Only listing integrity owns the
		// return value (R1: the sweeper never feeds an error loop); the
		// residual error is Debug-visible, never Warn-spammy.
		if pErr := publishApproved(ctx, c, reg, pr, scan, pp.Path, episodeID); pErr != nil {
			slog.Debug("n8n promotion auto-retry attempt resolved on the plan file",
				"plan", pp.Path, "episode", episodeID, "error", pErr)
		}
	}
	return attempts, nil
}

// publishTransientCandidate re-reads the plan file from disk (the lister's
// snapshot may predate the approval write) and reports whether it sits in
// the auto-retryable state: promote provenance, stage tested, status
// approved, version pinned, promo-error transient for a DIFFERENT
// episode than the one being re-driven.
func publishTransientCandidate(path, episodeID string) bool {
	data, err := os.ReadFile(path) //nolint:gosec // PlanSource-supplied path
	if err != nil {
		return false
	}
	parsed, err := plan.ParsePlanContent(string(data))
	if err != nil {
		return false
	}
	meta := parsed.ExtraMeta
	if metaValue(meta, metaKeyOrigin) != originSkillEvolver ||
		metaValue(meta, metaKeyAction) != actionPromoteWorkflow {
		return false
	}
	// F2 candidate set: approved-unapplied is the reattempt parking
	// stage; tested+transient-marker is the pre-F2 shape (older builds),
	// kept re-drivable for upgrade grace. published/failed/created/none
	// are never auto-retried here.
	if st := readStage(meta); st != PromoStageTested && st != PromoStageApprovedUnapplied {
		return false
	}
	// Approved-family status (live finding 2026-12-27): production
	// races past "approved" into synthesizing/executing/completed, so
	// an approved-only filter would never match a real stranded plan.
	if !publishAffirmedStates[parsed.Status] {
		return false
	}
	if stageValue(meta, MetaKeyPromoVersionID) == "" {
		return false
	}
	pe := stageValue(meta, MetaKeyPromoError)
	if !PromoErrorIsTransientPublish(pe) {
		return false
	}
	return PromoErrorTransientEpisode(pe) != episodeID
}

// ---------------------------------------------------------------------------
// Crash-recovery sweep (master C3 ruling fix-wave A / R2 gap, F3 + F4)
// ---------------------------------------------------------------------------

// RecoverApprovedPromotions re-drives every listed promote plan whose
// human approval is durable but whose publish never completed — the
// crash-between-approve-and-publish window (daemon died mid-approve) and
// the F4 ledger-write window (publish landed, registry Upsert failed ->
// approved-unapplied + plain transient marker). The returned count is
// re-drive ATTEMPTS, not guaranteed successes: per-plan outcomes are
// recorded on the plan file exactly like the manual path, and the error
// is non-nil only when the LISTING failed (R1 sweeper rule).
// Candidates (re-verified
// FROM DISK, so an over-inclusive lister is safe):
//   - promote provenance, status in the approved family {approved
//     synthesizing executing completed confirmed} (live finding
//     2026-12-27: a real approved plan rests at completed, never at
//     approved)
//   - stage tested or approved-unapplied
//   - promo-wfid + promo-versionid pinned
//   - promo-error has NOT consumed a retry episode: a plain transient
//     marker or none at all re-drives; "publish:transient:<episode>" is
//     the one-shot-already-fired state whose next reattempt belongs to
//     the human (R2) or the breaker episode hook.
//
// Idempotency is inherited from publishApproved: a published plan is a
// nil-error no-op with zero client traffic; re-publishing the same
// pinned version id is harmless (the human affirmed that exact trace).
// Unlike RetryTransientApproved there is NO episode pre-tag — a transient
// failure during recovery re-writes the plain (episode-free) marker so
// the next tick or the episode hook still owns the retry bookkeeping.
func RecoverApprovedPromotions(ctx context.Context, c PublishClient, reg *Registry, pr PlanSource, scan ScanConfig) (int, error) {
	if c == nil || reg == nil || pr == nil {
		return 0, fmt.Errorf("promotion recover: missing client, registry, or plan source")
	}
	plans, err := pr.ListPendingPromotions(ctx)
	if err != nil {
		return 0, err
	}
	reDriven := 0
	for _, pp := range plans {
		if ctx.Err() != nil {
			break
		}
		if !recoverApprovedCandidate(pp.Path) {
			continue
		}
		// Episode token "" = recovery re-drive, not an auto-retry
		// episode: it must not consume anyone's one-shot.
		if pErr := publishApproved(ctx, c, reg, pr, scan, pp.Path, ""); pErr != nil {
			slog.Debug("n8n promotion recovery attempt resolved on the plan file",
				"plan", pp.Path, "error", pErr)
		}
		reDriven++
	}
	return reDriven, nil
}

// recoverApprovedCandidate reads the plan file from disk and reports the
// F3 stranded-approval state (see RecoverApprovedPromotions for the
// rules). Every precondition is disk truth, never the lister's snapshot.
func recoverApprovedCandidate(path string) bool {
	data, err := os.ReadFile(path) //nolint:gosec // PlanSource-supplied path
	if err != nil {
		return false
	}
	parsed, err := plan.ParsePlanContent(string(data))
	if err != nil {
		return false
	}
	meta := parsed.ExtraMeta
	if metaValue(meta, metaKeyOrigin) != originSkillEvolver ||
		metaValue(meta, metaKeyAction) != actionPromoteWorkflow {
		return false
	}
	if st := readStage(meta); st != PromoStageTested && st != PromoStageApprovedUnapplied {
		return false // published/failed/created/none: nothing to recover here
	}
	// Approved-family status (live finding 2026-12-27): an approved
	// plan rests at synthesizing/executing/completed, never at
	// approved, so an approved-only filter found zero real candidates
	// and the F3 stranded-approval sweep was a no-op in production.
	if !publishAffirmedStates[parsed.Status] {
		return false
	}
	if stageValue(meta, MetaKeyPromoWfID) == "" || stageValue(meta, MetaKeyPromoVersionID) == "" {
		return false
	}
	pe := stageValue(meta, MetaKeyPromoError)
	if PromoErrorIsTransientPublish(pe) && PromoErrorTransientEpisode(pe) != "" {
		return false // episode one-shot already fired: R2 handoff to the user
	}
	return true
}

// ScanOrphanLivePromotions is the F4 detection-only boot pass: a live
// (active) workflow named "meept-promotion/<proposal-id>" with NO
// registry row means the crash window between publish success and
// Upsert left a kill-switch-invisible promotion. Per the owner rule the
// subsystem never auto-remediates an orphan: exactly one Warn naming the
// workflow id, telling the operator to revoke manually or re-run the
// plan (a re-run re-Upserts and re-joins the ledger). Returns the number
// of orphans detected. The listing rides SearchWorkflows on the promo
// name prefix (substring search); rows are matched by name.
func ScanOrphanLivePromotions(ctx context.Context, c PublishClient, reg *Registry) (int, error) {
	if c == nil || reg == nil {
		return 0, fmt.Errorf("promotion recover: orphan scan missing client or registry")
	}
	previews, err := c.SearchWorkflows(ctx, n8n.SearchQuery{Query: promoNamePrefix, Limit: 200})
	if err != nil {
		return 0, err
	}
	orphans := 0
	for _, pv := range previews {
		if ctx.Err() != nil {
			break
		}
		if !pv.Active || !strings.HasPrefix(pv.Name, promoNamePrefix) {
			continue
		}
		proposalID := strings.TrimPrefix(pv.Name, promoNamePrefix)
		if proposalID == "" {
			continue
		}
		_, found, err := reg.Get(proposalID)
		if err != nil {
			return orphans, fmt.Errorf("promotion recover: orphan scan registry lookup: %w", err)
		}
		if found {
			continue
		}
		orphans++
		slog.Warn("orphan live promotion workflow "+pv.ID+" not in registry — revoke manually or re-run plan",
			"workflow_id", pv.ID, "proposal_id", proposalID)
	}
	return orphans, nil
}

// ---------------------------------------------------------------------------
// State writers
// ---------------------------------------------------------------------------

// markPublishTransient records the R2 reattempt state (F2): stage moves
// to the frozen C4 post-approval transient value approved-unapplied +
// promo-error transient class with the episode tag, in ONE atomic
// surgical Meta write. The plan stays approved and user-retryable; no
// audit line (transient outages must not spam the log per R1 — the
// breaker owns episode logging).
func markPublishTransient(ctx context.Context, pr PlanSource, path, episode string, cause error) error {
	if err := pr.WriteMeta(ctx, path, map[string]string{
		MetaKeyPromoStage: PromoStageApprovedUnapplied,
		MetaKeyPromoError: PromoErrorTransientTag(episode),
	}); err != nil {
		return fmt.Errorf("promotion publish: transient outage (%v) and the marker write failed: %w", cause, err)
	}
	return fmt.Errorf("promotion publish: transient outage, plan stays approved+approved-unapplied for reattempt: %w", cause)
}

// markPublishFailed records the terminal failure: C4 failed + plain
// publish promo-error value + the human-readable `## Promotion failed`
// section (same renderer as the preview stage machine, R2 surfacing).
func markPublishFailed(ctx context.Context, pr PlanSource, path, reason string) error {
	if err := pr.WriteMeta(ctx, path, map[string]string{
		MetaKeyPromoStage: PromoStageFailed,
		MetaKeyPromoError: PromoErrorPublish,
	}); err != nil {
		return err
	}
	return pr.ReplaceSection(ctx, path, failedHeading, renderFailure(PromoErrorPublish, reason))
}

// renderBlockReason turns blocking findings into one plan-visible line.
func renderBlockReason(findings Findings) string {
	var parts []string
	for _, f := range findings {
		if f.Severity != SeverityBlock {
			continue
		}
		node := f.NodeName
		if node == "" {
			node = "workflow"
		}
		parts = append(parts, fmt.Sprintf("%s (%s): %s", f.Rule, node, f.Detail))
	}
	return "policy scan blocked publish — " + strings.Join(parts, "; ")
}

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
