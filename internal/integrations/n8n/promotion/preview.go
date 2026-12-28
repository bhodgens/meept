package promotion

// preview.go — the C4 preview stage machine + periodic sweeper (leaf
// 06-preview; master.md C3/C4/C7 consumption). Pre-affirmation worker:
// finds pending evolver promote_workflow plans and drives each
// none -> created -> tested with surgical plan-file writes, so the human
// affirming the plan sees SDK code, assigned credentials, egress/graph
// scan findings (informational — the ENFORCING scan is 07's publish-time
// re-scan per C6/master), and the bounded dry-run trace.
//
// Design rules baked in here (each pinned by a test):
//   - Fail-open (R1): transient errors (C7 IsTransient, incl.
//     breaker_open) never write plan state and never log per plan; the
//     n8n client's breaker owns the one-line-per-episode log (C3).
//   - No double create (C4): every create path first runs a
//     SearchWorkflows name-collision check and adopts the exact-name
//     match; a prior promo-wfid makes CreateFromCode unreachable.
//   - Terminal surfacing (R2): terminal errors write promo-stage=failed
//     + promo-error + a human-readable `## Promotion failed` section;
//     failed plans are then invisible to further ticks (zero client
//     calls — verified via request counting).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/integrations/n8n"
	"github.com/bhodgens/meept/internal/plan"
)

// Evolver provenance literals mirrored from
// internal/skills/lifecycle/evolver_plan.go (origin key values) and
// contract C8 (ProposalPromote = "promote_workflow"). promotion must not
// import lifecycle (the daemon wires the two together), so the literals
// live here; a drift between them is caught by the gate round-trip test.
const (
	metaKeyOrigin     = "origin"
	metaKeyProposalID = "proposal_id"
	metaKeyAction     = "action"

	originSkillEvolver    = "skill-evolver"
	actionPromoteWorkflow = "promote_workflow"

	// candidateDivider is the evolver CreatePlan encoding of proposal
	// candidate content in the plan Summary
	// (internal/skills/lifecycle/evolver.go planDesc assembly); the
	// daemon-side PlanSource adapter (leaf 09) and DefaultPlanSource
	// recover the SDK code with it, matching lifecycle's
	// evolverPlanCandidateContent.
	candidateDivider = "Candidate content:"
)

// ---------------------------------------------------------------------------
// FROZEN seams (leaf 09 implements PlanSource against the sink store;
// *n8n.Client satisfies N8nClient as-is)
// ---------------------------------------------------------------------------

// N8nClient is the narrow C1 surface the PREVIEW sweeper drives.
// *n8n.Client satisfies this interface directly (breaker-gated, C3).
// Leaf 07's publish sweeper extends the same seam with the publish/archive
// methods in publish.go — do not rename these five signatures; they mirror
// master.md C1 verbatim.
type N8nClient interface {
	CreateFromCode(ctx context.Context, code, name, description string, skills []string) (*n8n.CreateResult, error)
	SearchWorkflows(ctx context.Context, q n8n.SearchQuery) ([]n8n.WorkflowPreview, error)
	GetWorkflowDetails(ctx context.Context, id string, detail string) (*n8n.Workflow, error)
	PreparePinData(ctx context.Context, id string) (*n8n.PinSchemas, error)
	TestWorkflow(ctx context.Context, id string, pinData map[string]json.RawMessage, timeoutS int) (*n8n.TestResult, error)
}

// PromotionPlan is one pending promote_workflow plan as the sweeper needs
// it. Leaf 09's adapter fills every field from the plan file: Candidate is
// the n8n Workflow SDK code fence recovered from the `Candidate content:`
// divider (C8), TriggerIntent is the proposal rationale (plan Summary
// before that divider) and becomes the create-time workflow description.
type PromotionPlan struct {
	Path          string // plan file path (identity for Meta/section writes)
	ProposalID    string // evolver proposal id, evo-<action>-<skill>-<seq> (C8)
	SkillName     string // target skill name (recovered from ProposalID)
	Candidate     string // n8n Workflow SDK code (CreateFromCode input)
	TriggerIntent string // human one-liner for the workflow description
}

// PlanSource is the daemon-side plan-store seam the sweeper reads and
// writes through. FROZEN for leaf 09: implement ListPendingPromotions
// against the evolver sink store (status=pending_approval + evolver
// provenance + action=promote_workflow); the write methods SHOULD delegate
// to this package's WritePromoMeta / ReplacePlanSection (or be equivalent
// surgical, lock-honoring rewrites — never a WritePlanFromParsed re-render,
// which drops unknown `##` sections). DefaultPlanSource below is the
// directory-backed implementation used by tests and as the reference
// behavior.
type PlanSource interface {
	// ListPendingPromotions returns pending promote_workflow plans in a
	// deterministic order. Plans at terminal preview stages may be
	// included — the sweeper re-checks promo-stage and performs zero
	// client calls for them.
	ListPendingPromotions(ctx context.Context) ([]PromotionPlan, error)
	// WriteMeta stamps/overwrites Meta keys (the promo-* set) on the plan
	// file without touching any other part of the document.
	WriteMeta(ctx context.Context, path string, updates map[string]string) error
	// ReplaceSection idempotently writes `## <heading>` into the plan
	// file: one occurrence, current body.
	ReplaceSection(ctx context.Context, path, heading, body string) error
}

// DefaultPlanSource is the file-based PlanSource: it scans a plans
// directory for pending evolver promote_workflow plans and delegates the
// write methods to the surgical helpers in stage.go. Leaf 09 may wrap or
// replace ListPendingPromotions (sink-store query) while reusing the write
// half verbatim.
type DefaultPlanSource struct {
	Dir string
}

// ListPendingPromotions scans Dir for `*.md` plan files whose Meta block
// carries status=pending_approval plus evolver provenance
// (origin=skill-evolver, action=promote_workflow). Sorted by path for
// deterministic tick order.
func (ps DefaultPlanSource) ListPendingPromotions(ctx context.Context) ([]PromotionPlan, error) {
	entries, err := os.ReadDir(ps.Dir)
	if err != nil {
		return nil, fmt.Errorf("promotion plans: read dir: %w", err)
	}
	paths := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		paths = append(paths, filepath.Join(ps.Dir, e.Name()))
	}
	sort.Strings(paths)

	var out []PromotionPlan
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path) //nolint:gosec // directory-supplied plan path
		if err != nil {
			continue // vanished mid-scan; next tick re-lists
		}
		parsed, err := plan.ParsePlanContent(string(data))
		if err != nil {
			continue
		}
		if parsed.Status != string(plan.StatePendingApproval) {
			continue
		}
		if metaValue(parsed.ExtraMeta, metaKeyOrigin) != originSkillEvolver ||
			metaValue(parsed.ExtraMeta, metaKeyAction) != actionPromoteWorkflow {
			continue
		}
		proposalID := metaValue(parsed.ExtraMeta, metaKeyProposalID)
		if proposalID == "" {
			continue // malformed provenance: nothing to name the workflow by
		}
		intent, candidate := splitCandidate(parsed.Summary)
		out = append(out, PromotionPlan{
			Path:          path,
			ProposalID:    proposalID,
			SkillName:     skillNameFromProposalID(proposalID),
			Candidate:     candidate,
			TriggerIntent: intent,
		})
	}
	return out, nil
}

// WriteMeta delegates to the surgical file writer in stage.go.
func (ps DefaultPlanSource) WriteMeta(_ context.Context, path string, updates map[string]string) error {
	return WritePromoMeta(path, updates)
}

// ReplaceSection delegates to the surgical section writer in stage.go.
func (ps DefaultPlanSource) ReplaceSection(_ context.Context, path, heading, body string) error {
	return ReplacePlanSection(path, heading, body)
}

// metaValue returns the ExtraMeta value for key, "" when absent.
func metaValue(meta []plan.ParsedMetaKV, key string) string {
	for _, kv := range meta {
		if kv.Key == key {
			return kv.Value
		}
	}
	return ""
}

// splitCandidate separates the rationale (trigger intent) from the
// candidate content in a plan Summary, mirroring lifecycle's
// evolverPlanCandidateContent divider rules.
func splitCandidate(summary string) (intent, candidate string) {
	before, after, found := strings.Cut(summary, candidateDivider)
	if !found {
		return strings.TrimSpace(summary), ""
	}
	intent = strings.TrimSpace(before)
	if idx := strings.LastIndex(after, "\n## Notes"); idx >= 0 {
		after = after[:idx]
	}
	return intent, strings.TrimSpace(after)
}

// skillNameFromProposalID recovers the target skill name from
// evo-<action>-<skill...>-<seq> (inverse of lifecycle's
// evolverProposalID + sanitizeIDPart, same normalization as
// evolverSkillNameFromAction).
func skillNameFromProposalID(proposalID string) string {
	parts := strings.Split(proposalID, "-")
	if len(parts) < 4 || parts[0] != "evo" {
		return ""
	}
	return strings.Join(parts[2:len(parts)-1], "-")
}

// ---------------------------------------------------------------------------
// Sweeper
// ---------------------------------------------------------------------------

// PreviewConfig configures the sweeper loop and one pass. Zero values
// select the contract defaults (C9 preview_interval 5m; dry-run timeout
// 120s; skills=["meept-evolver"]).
type PreviewConfig struct {
	Interval     time.Duration // tick interval; 0 -> 5m (master.md Architecture)
	TestTimeoutS int           // test_workflow timeout seconds; 0 -> 120
	SkillsUsed   []string      // create_workflow_from_code skillsUsed; nil -> ["meept-evolver"]
	Scan         ScanConfig    // C6 config used ONLY to render findings (informational here; leaf 07 enforces)
	Logger       *slog.Logger  // nil -> slog.Default()
}

// PreviewSweeper drives pending promote_workflow plans from none to
// tested. Single-flight per tick (overlapping RunOnce calls return
// (0, nil) immediately) and safe for concurrent use.
type PreviewSweeper struct {
	client N8nClient
	plans  PlanSource
	cfg    previewSettings

	running atomic.Bool // single-flight guard
	started atomic.Bool // Start may be called once
	done    chan struct{}
}

type previewSettings struct {
	interval     time.Duration
	testTimeoutS int
	skillsUsed   []string
	scan         ScanConfig
	logger       *slog.Logger
}

// NewPreviewSweeper wires the sweeper. Nil client or nil PlanSource is a
// configuration error surfaced at RunOnce (never a panic), mirroring the
// package's nil-guard rules.
func NewPreviewSweeper(c N8nClient, pr PlanSource, cfg PreviewConfig) *PreviewSweeper {
	s := &PreviewSweeper{
		client: c,
		plans:  pr,
		done:   make(chan struct{}),
	}
	s.cfg.interval = cfg.Interval
	if s.cfg.interval <= 0 {
		s.cfg.interval = 5 * time.Minute // C9 preview_interval default
	}
	s.cfg.testTimeoutS = cfg.TestTimeoutS
	if s.cfg.testTimeoutS <= 0 {
		s.cfg.testTimeoutS = 120
	}
	s.cfg.skillsUsed = cfg.SkillsUsed
	if s.cfg.skillsUsed == nil {
		s.cfg.skillsUsed = []string{"meept-evolver"}
	}
	s.cfg.scan = cfg.Scan
	s.cfg.logger = cfg.Logger
	if s.cfg.logger == nil {
		s.cfg.logger = slog.Default()
	}
	return s
}

// Start launches the ticker loop on ctx: one RunOnce per tick, no overlap.
// Call-once (a second call is a no-op). The loop exits on ctx cancellation
// and closes Done.
func (s *PreviewSweeper) Start(ctx context.Context) {
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(s.cfg.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := s.RunOnce(ctx); err != nil {
					// Listing failure only (n8n outages never surface as
					// RunOnce errors — fail-open, R1). One log per tick;
					// the plan store being unreadable is not an n8n
					// episode and must stay visible.
					s.cfg.logger.Warn("n8n promotion preview sweep failed to list plans", "error", err)
				}
			}
		}
	}()
}

// Done closes when the Start loop has exited. Blocks forever if Start was
// never called; check Started() first or simply Wait().
func (s *PreviewSweeper) Done() <-chan struct{} { return s.done }

// Started reports whether Start was called.
func (s *PreviewSweeper) Started() bool { return s.started.Load() }

// Wait blocks until the loop exits; returns immediately if never started.
func (s *PreviewSweeper) Wait() {
	if s.Started() {
		<-s.done
	}
}

// RunOnce advances every listed pending plan by at most one C4 step:
// none -> created, or created -> tested. Returns the number of plans whose
// state changed. A single-flight pass: a concurrent call returns
// (0, nil) instead of overlapping.
//
// Error contract (R1): the returned error is non-nil ONLY when the plan
// listing itself failed. Every n8n-side outcome is absorbed here —
// transient errors leave plans untouched (next tick retries), terminal
// errors are recorded on the plan (failed + reason) — so the daemon tick
// never feeds an error-logging loop during an n8n outage.
func (s *PreviewSweeper) RunOnce(ctx context.Context) (int, error) {
	if s.client == nil || s.plans == nil {
		return 0, errors.New("promotion preview: sweeper missing client or plan source")
	}
	if !s.running.CompareAndSwap(false, true) {
		return 0, nil // a pass is already in flight (no overlap)
	}
	defer s.running.Store(false)

	plans, err := s.plans.ListPendingPromotions(ctx)
	if err != nil {
		return 0, err
	}
	advanced := 0
	for _, pp := range plans {
		if ctx.Err() != nil {
			break
		}
		changed, err := s.advancePlan(ctx, pp)
		if err != nil {
			// Local write failure (plan file unreadable/unwritable): the
			// stage did NOT move, so the next tick retries the whole step.
			// Debug level: a stuck file re-tries every tick, and per-tick
			// Warn spam is exactly what R1's episode logging forbids.
			s.cfg.logger.Debug("n8n promotion preview: plan write deferred",
				"plan", pp.Path, "proposal_id", pp.ProposalID, "error", err)
			continue
		}
		if changed {
			advanced++
		}
	}
	return advanced, nil
}

// advancePlan performs at most one C4 step for one plan and reports
// whether the plan file changed.
func (s *PreviewSweeper) advancePlan(ctx context.Context, pp PromotionPlan) (bool, error) {
	data, err := os.ReadFile(pp.Path) //nolint:gosec // PlanSource-supplied path
	if err != nil {
		return false, fmt.Errorf("read plan: %w", err)
	}
	meta := planMetaFromContent(string(data))

	// Census guard (leaf review checklist): never write to a plan that
	// does not carry promote provenance, however it reached the lister.
	if metaValue(meta, metaKeyOrigin) != originSkillEvolver ||
		metaValue(meta, metaKeyAction) != actionPromoteWorkflow {
		return false, nil
	}

	switch readStage(meta) {
	case PromoStageNone:
		return s.stepCreate(ctx, pp, meta)
	case PromoStageCreated:
		wfid := stageValue(meta, MetaKeyPromoWfID)
		if wfid == "" {
			// Crash between create returning and the Meta write landing:
			// adopt by exact name, never blind-create (C4).
			return s.stepAdopt(ctx, pp)
		}
		return s.stepTest(ctx, pp, wfid)
	default:
		// tested / approved-unapplied / published / failed: preview has
		// nothing left to do. Zero client calls (gate: approved-unapplied
		// is not failed, and failed is not retried — T4).
		return false, nil
	}
}

// stepCreate drives none -> created. The name-collision search runs
// FIRST so a duplicate create is impossible even after a crash that lost
// the promo-wfid Meta write.
func (s *PreviewSweeper) stepCreate(ctx context.Context, pp PromotionPlan, meta []plan.ParsedMetaKV) (bool, error) {
	// Defensive: a plan already carrying promo-wfid has effectively
	// created — recording another create is forbidden (C4).
	if existing := stageValue(meta, MetaKeyPromoWfID); existing != "" {
		return s.stampCreated(ctx, pp.Path, existing)
	}
	if strings.TrimSpace(pp.Candidate) == "" {
		return s.markFailed(ctx, pp, PromoErrorCreate, "plan carries no Workflow SDK candidate content (C8 divider absent); refusing to create an empty workflow")
	}

	found, err := s.searchByName(ctx, promoWorkflowName(pp.ProposalID))
	if err != nil {
		if isTransient(err) {
			return false, nil // outage: zero Meta churn, retry next tick
		}
		return s.markFailedAPI(ctx, pp, PromoErrorCreate, err)
	}
	if found != "" {
		// A previous pass created but never stamped (crash window): adopt.
		return s.stampCreated(ctx, pp.Path, found)
	}

	res, err := s.client.CreateFromCode(ctx, pp.Candidate,
		promoWorkflowName(pp.ProposalID), pp.TriggerIntent, s.cfg.skillsUsed)
	if err != nil {
		if isTransient(err) {
			return false, nil
		}
		return s.markFailedAPI(ctx, pp, PromoErrorCreate, err)
	}
	if res == nil || res.WorkflowID == "" {
		return s.markFailed(ctx, pp, PromoErrorCreate, "create returned no workflow id")
	}
	// C4: promo-wfid is recorded the MOMENT create returns (paired with
	// the stage in one atomic Meta write, so no intermediate file state
	// can lose the id). promo-versionid arrives at the tested step: the
	// frozen C1 CreateResult carries no version field — the draft version
	// id is read from get_workflow_details while producing the trace.
	return s.stampCreated(ctx, pp.Path, res.WorkflowID)
}

// stepAdopt handles stage=created without a recorded wfid: search the
// deterministic name, adopt the match, otherwise create (the only legal
// second create, guarded by that collision check).
func (s *PreviewSweeper) stepAdopt(ctx context.Context, pp PromotionPlan) (bool, error) {
	found, err := s.searchByName(ctx, promoWorkflowName(pp.ProposalID))
	if err != nil {
		if isTransient(err) {
			return false, nil
		}
		return s.markFailedAPI(ctx, pp, PromoErrorCreate, err)
	}
	if found != "" {
		return s.stampCreated(ctx, pp.Path, found) // stage stays created; next tick tests
	}
	if strings.TrimSpace(pp.Candidate) == "" {
		return s.markFailed(ctx, pp, PromoErrorCreate, "plan carries no Workflow SDK candidate content (C8 divider absent); refusing to create an empty workflow")
	}
	res, err := s.client.CreateFromCode(ctx, pp.Candidate,
		promoWorkflowName(pp.ProposalID), pp.TriggerIntent, s.cfg.skillsUsed)
	if err != nil {
		if isTransient(err) {
			return false, nil
		}
		return s.markFailedAPI(ctx, pp, PromoErrorCreate, err)
	}
	if res == nil || res.WorkflowID == "" {
		return s.markFailed(ctx, pp, PromoErrorCreate, "create returned no workflow id")
	}
	return s.stampCreated(ctx, pp.Path, res.WorkflowID)
}

// stampCreated writes promo-stage=created + promo-wfid in one surgical
// Meta update.
func (s *PreviewSweeper) stampCreated(ctx context.Context, path, wfid string) (bool, error) {
	if err := s.plans.WriteMeta(ctx, path, map[string]string{
		MetaKeyPromoStage: PromoStageCreated,
		MetaKeyPromoWfID:  wfid,
	}); err != nil {
		return false, err
	}
	s.cfg.logger.Info("n8n promotion preview: workflow created",
		"plan", path, "workflow_id", wfid)
	return true, nil
}

// stepTest drives created -> tested: pin schemas -> deterministic pin
// data -> full details (scan render + draft version pin) -> dry-run test
// -> disclosure section -> stage Meta. The section is written BEFORE the
// stage marker so a crash between the two re-runs this step on the next
// tick and lands the same (idempotent replace) section.
func (s *PreviewSweeper) stepTest(ctx context.Context, pp PromotionPlan, wfid string) (bool, error) {
	schemas, err := s.client.PreparePinData(ctx, wfid)
	if err != nil {
		if isTransient(err) {
			return false, nil
		}
		return s.markFailedAPI(ctx, pp, PromoErrorTest, err)
	}
	pinData := buildPinData(schemas)

	wf, err := s.client.GetWorkflowDetails(ctx, wfid, "full")
	if err != nil {
		if isTransient(err) {
			return false, nil
		}
		return s.markFailedAPI(ctx, pp, PromoErrorTest, err)
	}
	// A3: a trace is only approvable if it is PINNED. Advancing created ->
	// tested without the draft version id lands a plan that every publish
	// path refuses ("promo-versionid absent (nothing pinned to publish)")
	// with no failure marker, no self-healing (preview/recovery/auto-retry
	// all skip a tested plan without a transient marker), and an approval
	// the human can never apply. Fail loudly instead — before running a
	// dry-run whose id could never be published.
	if wf.VersionID == "" {
		return s.markFailed(ctx, pp, PromoErrorTest,
			"the instance returned no draft versionId for the created workflow (nothing to pin the tested trace to); refusing to advance created -> tested: check the n8n version, then re-preview")
	}

	res, err := s.client.TestWorkflow(ctx, wfid, pinData, s.cfg.testTimeoutS)
	if err != nil {
		if isTransient(err) {
			return false, nil
		}
		return s.markFailedAPI(ctx, pp, PromoErrorTest, err)
	}
	// A dry-run that RAN but reported per-node errors still advances to
	// tested: the trace is exactly what the approver must see, and the
	// n8n call itself succeeded (status/error rendering lives in the
	// section, not in the stage machine).

	body := s.renderPreview(pp, wf, res)
	if err := s.plans.ReplaceSection(ctx, pp.Path, previewHeading, body); err != nil {
		return false, err
	}
	updates := map[string]string{MetaKeyPromoStage: PromoStageTested}
	if res.ExecutionID != "" {
		updates[MetaKeyPromoExecID] = res.ExecutionID
	}
	if wf.VersionID != "" {
		// C4: the draft version id the trace was produced from — the
		// publish step pins exactly this version.
		updates[MetaKeyPromoVersionID] = wf.VersionID
	}
	if err := s.plans.WriteMeta(ctx, pp.Path, updates); err != nil {
		return false, err
	}
	s.cfg.logger.Info("n8n promotion preview: dry-run traced",
		"plan", pp.Path, "workflow_id", wfid, "execution_id", res.ExecutionID)
	return true, nil
}

// searchByName returns the id of the workflow whose name EXACTLY equals
// name (search is substring-based; the exact match is the C4 idempotency
// key). "" = no match. Multiple exact matches (operator duplicated the
// name manually) resolve deterministically to the lowest id.
func (s *PreviewSweeper) searchByName(ctx context.Context, name string) (string, error) {
	previews, err := s.client.SearchWorkflows(ctx, n8n.SearchQuery{Query: name})
	if err != nil {
		return "", err
	}
	best := ""
	for _, pv := range previews {
		if pv.Name != name {
			continue
		}
		if best == "" || pv.ID < best {
			best = pv.ID
		}
	}
	return best, nil
}

// markFailed records the terminal failure on the plan: C4 stage write +
// the human-readable `## Promotion failed` section (R2 — a promotion
// failure must never be silently consumed).
func (s *PreviewSweeper) markFailed(ctx context.Context, pp PromotionPlan, errStage, reason string) (bool, error) {
	if err := s.plans.WriteMeta(ctx, pp.Path, map[string]string{
		MetaKeyPromoStage: PromoStageFailed,
		MetaKeyPromoError: errStage,
	}); err != nil {
		return false, err
	}
	if err := s.plans.ReplaceSection(ctx, pp.Path, failedHeading, renderFailure(errStage, reason)); err != nil {
		return false, err
	}
	s.cfg.logger.Warn("n8n promotion preview: terminal failure recorded on plan",
		"plan", pp.Path, "proposal_id", pp.ProposalID, "error_stage", errStage, "reason", reason)
	return true, nil
}

// markFailedAPI is markFailed with C7 error rendering.
func (s *PreviewSweeper) markFailedAPI(ctx context.Context, pp PromotionPlan, errStage string, err error) (bool, error) {
	return s.markFailed(ctx, pp, errStage, describeAPIError(err))
}

// isTransient classifies per master.md C7: only *n8n.APIError carries a
// class (incl. breaker_open and transport), and context expiry during a
// call is transient (the shutdown path aborts the sweep anyway).
// Everything else is TERMINAL per C7 ("unknown" ends the user's retry
// queue, not the daemon's).
func isTransient(err error) bool {
	if err == nil {
		return false
	}
	var api *n8n.APIError
	if errors.As(err, &api) {
		return api.IsTransient()
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// describeAPIError renders a human-readable failure line for the plan
// body (never the bearer token — C1 guarantees the Message is clean).
func describeAPIError(err error) string {
	var api *n8n.APIError
	if errors.As(err, &api) {
		msg := strings.TrimSpace(api.Message)
		if msg == "" {
			msg = "(no message)"
		}
		return fmt.Sprintf("tool %s failed with code %s: %s", api.Tool, api.Code, msg)
	}
	return "unexpected error: " + err.Error()
}

// ---------------------------------------------------------------------------
// Pin-data fixtures (deterministic; no time, no rand — plan diffs across
// ticks must be stable, leaf Notes)
// ---------------------------------------------------------------------------

// pinItem is the n8n pin-data item envelope: each pinned node gets a
// one-item array [{"json": <fixture>}]. prepare_workflow_pin_data returns
// JSON Schemas describing each node's expected OUTPUT shape
// (docs/plans/n8n-spec-refs/mcp-tools-reference.md §prepare_workflow_pin_data),
// and nodesWithoutSchema gets the spec-mandated default [{"json": {}}].
func buildPinData(schemas *n8n.PinSchemas) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if schemas == nil {
		return out
	}
	for name, schema := range schemas.NodeSchemasToGenerate {
		out[name] = pinEntry(schema)
	}
	for _, name := range schemas.NodesWithoutSchema {
		if _, has := out[name]; has {
			continue
		}
		out[name] = json.RawMessage(`[{"json":{}}]`)
	}
	return out
}

func pinEntry(schema json.RawMessage) json.RawMessage {
	fixture := fixtureFromSchema(schema, 0)
	wrapped := []any{map[string]any{"json": fixture}}
	b, err := json.Marshal(wrapped)
	if err != nil {
		// fixtureFromSchema builds only marshal-safe values; this is a
		// belt path back to the spec default, never a data-loss case.
		return json.RawMessage(`[{"json":{}}]`)
	}
	return b
}

// maxPinSchemaDepth bounds recursion on self/mutually-referential schemas.
const maxPinSchemaDepth = 4

// fixtureFromSchema maps a JSON Schema fragment to a deterministic
// zero-value fixture. Mapping (frozen here; revisit realism at live
// acceptance per branch Q2):
//
//	string          -> "sample"
//	number/integer  -> 1
//	boolean         -> false
//	null            -> null
//	array           -> [fixture(items)] (items absent -> [])
//	object          -> {prop: fixture(propSchema)} over sorted properties ({} when no properties)
//	absent/unknown  -> {} (matches the spec's nodesWithoutSchema default)
func fixtureFromSchema(raw json.RawMessage, depth int) any {
	if depth >= maxPinSchemaDepth || len(raw) == 0 {
		return map[string]any{}
	}
	var sch struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Items      json.RawMessage            `json:"items"`
	}
	if err := json.Unmarshal(raw, &sch); err != nil {
		return map[string]any{}
	}
	switch sch.Type {
	case "string":
		return "sample"
	case "number", "integer":
		return 1
	case "boolean":
		return false
	case "null":
		return nil
	case "array":
		if len(sch.Items) == 0 {
			return []any{}
		}
		return []any{fixtureFromSchema(sch.Items, depth+1)}
	case "object":
		out := make(map[string]any, len(sch.Properties))
		keys := make([]string, 0, len(sch.Properties))
		for k := range sch.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out[k] = fixtureFromSchema(sch.Properties[k], depth+1)
		}
		return out
	default:
		// No type / unknown type: the documented default pin shape.
		return map[string]any{}
	}
}

// ---------------------------------------------------------------------------
// Plan-file disclosure rendering
// ---------------------------------------------------------------------------

const (
	// previewHeading is the single `## Preview` section the sweeper
	// writes at the tested step (idempotent replace, one occurrence).
	previewHeading = "Preview"
	// failedHeading carries the terminal-failure surfacing (R2).
	failedHeading = "Promotion failed"
	// maxTraceLines bounds the rendered dry-run trace (leaf doc).
	maxTraceLines = 20
)

// renderPreview builds the `## Preview` body: SDK code, assigned
// credentials, scan findings (informational render of the post-create
// graph — the enforcing scan is leaf 07's publish-time re-scan), and the
// bounded dry-run trace.
func (s *PreviewSweeper) renderPreview(pp PromotionPlan, wf *n8n.Workflow, res *n8n.TestResult) string {
	var b strings.Builder
	b.WriteString("Generated by the preview sweeper (read-only dry run against the inactive draft; the workflow was never published).\n")
	b.WriteString("Publish re-runs the policy scan and is the enforcing gate — findings below are informational.\n")

	// 1. SDK code.
	fence := "```"
	if strings.Contains(pp.Candidate, "```") {
		fence = "~~~~" // the candidate embeds a triple-backtick fence
	}
	b.WriteString("\n### SDK code\n\n")
	b.WriteString(fence + "ts\n")
	b.WriteString(strings.TrimRight(pp.Candidate, "\n"))
	b.WriteString("\n" + fence + "\n")

	// 2. Assigned credentials. Derived from the created graph rather
	// than the create response: the two ticks cannot hold the response,
	// and get_workflow_details surfaces the same auto-assigned refs
	// (sanitized to id+name, mcp-tools-reference.md §get_workflow_details).
	b.WriteString("\n### Assigned credentials\n\n")
	credLines := renderCredentials(wf)
	if len(credLines) == 0 {
		b.WriteString("- none assigned\n")
	} else {
		for _, ln := range credLines {
			b.WriteString(ln + "\n")
		}
	}

	// 3. Egress + graph scan findings (informational render).
	b.WriteString("\n### Egress + graph scan findings\n\n")
	findings := Findings(Scan(wf, s.cfg.scan))
	if len(findings) == 0 {
		b.WriteString("- no findings\n")
	} else {
		if findings.Blocks() {
			b.WriteString("- WARNING: blocking findings present — publish will REFUSE this promotion until the scanner config or the workflow changes.\n")
		}
		for _, f := range findings {
			node := f.NodeName
			if node == "" {
				node = "workflow"
			}
			b.WriteString(fmt.Sprintf("- [%s] %s (%s): %s\n", f.Severity, f.Rule, node, f.Detail))
		}
	}

	// 4. Dry-run trace, bounded to the last maxTraceLines node lines.
	b.WriteString("\n### Dry-run trace\n\n")
	status := res.Status
	if status == "" {
		status = "unknown"
	}
	b.WriteString(fmt.Sprintf("Execution `%s` — status: %s\n", res.ExecutionID, status))
	if res.Error != "" {
		b.WriteString("- execution error: " + res.Error + "\n")
	}
	nodes := res.NodeResults
	if len(nodes) > maxTraceLines {
		fmt.Fprintf(&b, "- (+%d earlier nodes omitted)\n", len(nodes)-maxTraceLines)
		nodes = nodes[len(nodes)-maxTraceLines:]
	}
	for _, nr := range nodes {
		line := "- " + nr.NodeName + ": " + nr.Status
		if len(nr.ItemCounts) > 0 {
			counts := make([]string, 0, len(nr.ItemCounts))
			for _, c := range nr.ItemCounts {
				counts = append(counts, fmt.Sprint(c))
			}
			line += " [" + strings.Join(counts, "+") + " items]"
		}
		if nr.Error != "" {
			line += " — " + nr.Error
		}
		b.WriteString(line + "\n")
	}
	if res.Truncated {
		b.WriteString("(n8n reported nodeResults truncated to its last 50 nodes)\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// renderCredentials lists node credential bindings from the created
// graph as "- `node`: name (type)" lines, sorted by node name for a
// stable diff.
func renderCredentials(wf *n8n.Workflow) []string {
	if wf == nil {
		return nil
	}
	type binding struct{ node, name, typ string }
	var bound []binding
	for _, n := range wf.Nodes {
		if len(n.Credentials) == 0 {
			continue
		}
		var refs map[string]struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(n.Credentials, &refs); err != nil {
			continue
		}
		types := make([]string, 0, len(refs))
		for typ := range refs {
			types = append(types, typ)
		}
		sort.Strings(types)
		for _, typ := range types {
			name := refs[typ].Name
			if name == "" {
				name = refs[typ].ID
			}
			if name == "" {
				name = "(unnamed)"
			}
			bound = append(bound, binding{node: n.Name, name: name, typ: typ})
		}
	}
	sort.Slice(bound, func(i, j int) bool {
		if bound[i].node != bound[j].node {
			return bound[i].node < bound[j].node
		}
		return bound[i].typ < bound[j].typ
	})
	out := make([]string, 0, len(bound))
	for _, bd := range bound {
		out = append(out, fmt.Sprintf("- `%s`: %s (%s)", bd.node, bd.name, bd.typ))
	}
	return out
}

// renderFailure builds the `## Promotion failed` body.
func renderFailure(errStage, reason string) string {
	return strings.Join([]string{
		"The promotion actuator hit a terminal n8n error and stopped — it never auto-retries a terminal failure (R2).",
		"",
		"- failed stage: " + errStage,
		"- reason: " + reason,
		"",
		"Re-attempt or abandon this promotion from the operator surface (leaf 09 CLI) once the underlying issue is fixed.",
	}, "\n")
}
