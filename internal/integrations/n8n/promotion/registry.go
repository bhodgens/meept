package promotion

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects
)

// Registry implements contract C5: the SQLite record of every published
// promotion — the kill-switch list (ListActive feeds revoke-all in leaf 09),
// the drift detector's input, and the audit ledger.
//
// Promoted workflows live in promoted_workflows exactly as C5 freezes the
// schema. A companion table drift_seen records the last live version value
// per proposal for which a drift warning was emitted; it exists so the
// "warn once per distinct live version" rule (C5 / leaf 05) survives daemon
// restarts without adding columns to the frozen C5 table.

// Registry record statuses (C5, verbatim enum).
const (
	StatusPublished = "published"
	StatusDrift     = "drift"
	StatusRevoked   = "revoked"
	StatusAbandoned = "abandoned"
	StatusNotFound  = "not_found"
)

// ErrWorkflowNotFound is the sentinel a DriftClient implementation must
// return (wrapped so errors.Is finds it) when the n8n workflow id no longer
// resolves — 404/unknown-workflow. CheckDrift maps it to status not_found.
// Leaf 09's adapter translates the concrete n8n client's APIError{Code:
// "HTTP_404"} into this sentinel; any other error is treated as transport /
// unknown and skipped without marking (transient errors carry an
// IsTransient() bool method and are skipped too).
var ErrWorkflowNotFound = errors.New("n8n promotion: workflow not found")

// WorkflowView is the minimal drift-relevant projection of an n8n workflow
// returned by a DriftClient. Leaf 09 adapts the concrete *n8n.Workflow (C1)
// onto this type so registry logic stays independent of the client package.
type WorkflowView struct {
	// ActiveVersionID is the currently published version id ("" / null when
	// nothing is live — e.g. after unpublish). Wire field activeVersionId,
	// docs/plans/n8n-spec-refs/mcp-tools-reference.md §get_workflow_details.
	ActiveVersionID string
	// IsArchived mirrors workflow.isArchived; an archived workflow counts as
	// drifted (C5: live mismatch "or workflow missing/archived").
	IsArchived bool
}

// DriftClient is the single-method seam CheckDrift needs. The real n8n
// client is bound by the orchestrator at leaf 09; tests use an in-memory
// stub, so registry.go itself imports no client types (the scanner file
// does, per the C6 ruling 2026-12-25).
type DriftClient interface {
	GetWorkflowDetails(ctx context.Context, id, detail string) (*WorkflowView, error)
}

// Promotion is one promoted_workflows row: a published n8n workflow bound to
// an evolver proposal (leaf 09's revoke-all and the bridge consume this).
type Promotion struct {
	ProposalID        string // evolver proposal id (evo-<action>-<skill>-<seq>), primary key
	PlanPath          string // path of the promotion plan file (nullable -> "")
	WorkflowID        string // n8n workflow id
	ApprovedVersionID string // n8n version id the human affirmed
	Status            string // one of Status* above
	DriftAt           string // RFC3339 when drift was first marked, "" if never
	LastChecked       string // RFC3339 of the last successful drift check, "" if never
	CreatedAt         string // RFC3339 when the row was created
}

// Registry is the promoted-workflow SQLite store (C5).
type Registry struct {
	db     *sql.DB
	clock  func() time.Time
	logger *slog.Logger
}

const registrySchema = `
CREATE TABLE IF NOT EXISTS promoted_workflows (
    proposal_id         TEXT PRIMARY KEY,
    plan_path           TEXT,
    workflow_id         TEXT NOT NULL,
    approved_version_id TEXT NOT NULL,
    status              TEXT NOT NULL,
    drift_at            TEXT,
    last_checked        TEXT,
    created_at          TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS drift_seen (
    proposal_id     TEXT PRIMARY KEY,
    live_version_id TEXT NOT NULL,
    detail          TEXT,
    notified_at     TEXT NOT NULL
);
`

const selectCols = `proposal_id, COALESCE(plan_path, ''), workflow_id,
	approved_version_id, status, COALESCE(drift_at, ''),
	COALESCE(last_checked, ''), created_at`

// OpenRegistry opens (creating if needed) the SQLite registry at path and
// installs the C5 schema. Default DB path is ~/.meept/n8n-registry.db per C5.
//
// DSN discipline (repo trap, mirrors internal/plan/store_sqlite.go):
// modernc.org/sqlite honors `_pragma=...` query params ONLY — the
// mattn-style `_journal_mode`/`_busy_timeout` keys are silently ignored.
// WAL + busy_timeout(5000) come from C5 verbatim.
func OpenRegistry(path string) (*Registry, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("registry: create dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("registry: open sqlite: %w", err)
	}
	if _, err := db.Exec(registrySchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("registry: create schema: %w", err)
	}
	return &Registry{db: db, clock: time.Now, logger: slog.Default()}, nil
}

// SetClock injects a time source for RFC3339 stamps (tests). Call before any
// concurrent use.
func (r *Registry) SetClock(clock func() time.Time) {
	if clock != nil {
		r.clock = clock
	}
}

// SetLogger overrides the slog logger used for drift warnings (tests).
func (r *Registry) SetLogger(l *slog.Logger) {
	if l != nil {
		r.logger = l
	}
}

// Close releases the SQLite handle.
func (r *Registry) Close() error {
	return r.db.Close()
}

func (r *Registry) now() string {
	return r.clock().UTC().Format(time.RFC3339)
}

// validateStatus enforces the C5 enum on every write path. An empty status
// on Upsert defaults to StatusPublished (the row is written at publish time).
func validateStatus(s string) error {
	switch s {
	case StatusPublished, StatusDrift, StatusRevoked, StatusAbandoned, StatusNotFound:
		return nil
	}
	return fmt.Errorf("registry: invalid status %q (want published|drift|revoked|abandoned|not_found)", s)
}

// Upsert inserts or updates the row for rec.ProposalID. A second Upsert for
// an existing proposal_id UPDATEs all columns (created_at is preserved on
// the row — an empty rec.CreatedAt keeps the stored value) and resets the
// drift-notification baseline, so a re-publish against a new approved
// version can warn again on its own merits.
func (r *Registry) Upsert(rec Promotion) error {
	if rec.ProposalID == "" {
		return errors.New("registry: upsert requires proposal_id")
	}
	if rec.WorkflowID == "" {
		return errors.New("registry: upsert requires workflow_id")
	}
	if rec.ApprovedVersionID == "" {
		return errors.New("registry: upsert requires approved_version_id")
	}
	if rec.Status == "" {
		rec.Status = StatusPublished
	}
	if err := validateStatus(rec.Status); err != nil {
		return err
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = r.now()
	}
	_, err := r.db.Exec(`
		INSERT INTO promoted_workflows
			(proposal_id, plan_path, workflow_id, approved_version_id,
			 status, drift_at, last_checked, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(proposal_id) DO UPDATE SET
			plan_path           = excluded.plan_path,
			workflow_id         = excluded.workflow_id,
			approved_version_id = excluded.approved_version_id,
			status              = excluded.status,
			drift_at            = excluded.drift_at,
			last_checked        = excluded.last_checked,
			created_at          = COALESCE(NULLIF(promoted_workflows.created_at, ''),
			                               excluded.created_at)`,
		rec.ProposalID, rec.PlanPath, rec.WorkflowID, rec.ApprovedVersionID,
		rec.Status, nilIfEmpty(rec.DriftAt), nilIfEmpty(rec.LastChecked), rec.CreatedAt)
	if err != nil {
		return fmt.Errorf("registry: upsert %s: %w", rec.ProposalID, err)
	}
	// Fresh baseline: a (re-)publish re-arms the once-per-value drift warning.
	if _, err := r.db.Exec(`DELETE FROM drift_seen WHERE proposal_id = ?`, rec.ProposalID); err != nil {
		return fmt.Errorf("registry: reset drift_seen: %w", err)
	}
	return nil
}

// Get fetches one record by proposal id. The bool is false (nil error) when
// no row exists.
func (r *Registry) Get(proposalID string) (Promotion, bool, error) {
	var p Promotion
	row := r.db.QueryRow(`SELECT `+selectCols+` FROM promoted_workflows WHERE proposal_id = ?`, proposalID)
	err := row.Scan(&p.ProposalID, &p.PlanPath, &p.WorkflowID, &p.ApprovedVersionID,
		&p.Status, &p.DriftAt, &p.LastChecked, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Promotion{}, false, nil
	}
	if err != nil {
		return Promotion{}, false, fmt.Errorf("registry: get %s: %w", proposalID, err)
	}
	return p, true, nil
}

// ListActive returns every row with status published or drift — the set the
// drift loop polls and revoke-all acts on. revoked/abandoned/not_found are
// excluded (C5 / leaf 09 note).
func (r *Registry) ListActive() ([]Promotion, error) {
	rows, err := r.db.Query(`SELECT `+selectCols+`
		FROM promoted_workflows
		WHERE status IN (?, ?)
		ORDER BY created_at, proposal_id`, StatusPublished, StatusDrift)
	if err != nil {
		return nil, fmt.Errorf("registry: list active: %w", err)
	}
	defer rows.Close()
	var out []Promotion
	for rows.Next() {
		var p Promotion
		if err := rows.Scan(&p.ProposalID, &p.PlanPath, &p.WorkflowID, &p.ApprovedVersionID,
			&p.Status, &p.DriftAt, &p.LastChecked, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("registry: scan: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: list active iterate: %w", err)
	}
	return out, nil
}

// MarkStatus moves a record to a new status, validating the C5 enum. Marking
// drift stamps drift_at (first time only). detail is logged, not stored
// here — the drift path stores it via MarkDrift's drift_seen row.
func (r *Registry) MarkStatus(proposalID, status, detail string) error {
	if err := validateStatus(status); err != nil {
		return err
	}
	res, err := r.db.Exec(`
		UPDATE promoted_workflows
		SET status = ?,
		    drift_at = CASE WHEN ? = 'drift'
		                    THEN COALESCE(drift_at, ?)
		                    ELSE drift_at END
		WHERE proposal_id = ?`,
		status, status, r.now(), proposalID)
	if err != nil {
		return fmt.Errorf("registry: mark status %s: %w", proposalID, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("registry: mark status: no row for proposal %s", proposalID)
	}
	if detail != "" {
		r.logger.Info("n8n promotion status change",
			"proposal_id", proposalID, "status", status, "detail", detail)
	}
	return nil
}

// MarkDrift sets status=drift, stamps drift_at, records liveVersionID in
// drift_seen as the last-notified value, and emits the one slog.Warn naming
// the workflow id (C5). CheckDrift calls this only for a live version value
// it has not warned about yet, so repeated checks of the same drifted state
// are silent.
func (r *Registry) MarkDrift(proposalID, liveVersionID, detail string) error {
	var workflowID string
	err := r.db.QueryRow(`SELECT workflow_id FROM promoted_workflows WHERE proposal_id = ?`,
		proposalID).Scan(&workflowID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("registry: mark drift: no row for proposal %s", proposalID)
	}
	if err != nil {
		return fmt.Errorf("registry: mark drift lookup: %w", err)
	}
	now := r.now()
	if _, err := r.db.Exec(`
		UPDATE promoted_workflows
		SET status = 'drift', drift_at = COALESCE(drift_at, ?)
		WHERE proposal_id = ?`, now, proposalID); err != nil {
		return fmt.Errorf("registry: mark drift status: %w", err)
	}
	if _, err := r.db.Exec(`
		INSERT INTO drift_seen (proposal_id, live_version_id, detail, notified_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(proposal_id) DO UPDATE SET
			live_version_id = excluded.live_version_id,
			detail          = excluded.detail,
			notified_at     = excluded.notified_at`,
		proposalID, liveVersionID, detail, now); err != nil {
		return fmt.Errorf("registry: mark drift seen: %w", err)
	}
	// The single warn per newly-drifted workflow, naming the workflow id (C5).
	r.logger.Warn("n8n promoted workflow drifted: "+workflowID,
		"workflow_id", workflowID,
		"proposal_id", proposalID,
		"approved_version_id", mustGetVersion(r, proposalID),
		"live_version_id", liveVersionID,
		"detail", detail)
	return nil
}

// CheckDrift runs one drift-check cycle over ListActive (the loop itself is
// scheduled in leaf 09; drift_interval default 24h per C9). Rules (C5 +
// leaf 05 §Context):
//
//   - live activeVersionId == approved_version_id -> no status change
//   - different (or archived) -> MarkDrift + one slog.Warn, but only ONCE
//     per distinct live version value: re-checking while the live version is
//     unchanged neither re-marks nor re-warns; a NEW drifted value re-fires
//   - ErrWorkflowNotFound from the client -> status not_found
//   - transport / unrecognized error -> skip the row without marking
//     (fail-open, R1; the breaker-open case arrives here as transient too)
//
// It never auto-remediates (owner rule). Returns the number of records
// newly marked drifted this cycle.
func (r *Registry) CheckDrift(ctx context.Context, c DriftClient) (int, error) {
	if c == nil {
		return 0, errors.New("registry: CheckDrift requires a client")
	}
	active, err := r.ListActive()
	if err != nil {
		return 0, err
	}
	newlyDrifted := 0
	for _, rec := range active {
		if err := ctx.Err(); err != nil {
			return newlyDrifted, err
		}
		view, err := c.GetWorkflowDetails(ctx, rec.WorkflowID, "execution")
		if err != nil {
			if errors.Is(err, ErrWorkflowNotFound) {
				if mErr := r.MarkStatus(rec.ProposalID, StatusNotFound, err.Error()); mErr != nil {
					return newlyDrifted, mErr
				}
				continue
			}
			// Transient (breaker open, transport, 429/5xx) or unknown: skip
			// without marking. Fail-open: a down n8n never rewrites history.
			continue
		}
		if err := r.touchLastChecked(rec.ProposalID); err != nil {
			return newlyDrifted, err
		}
		live := view.ActiveVersionID
		if !view.IsArchived && live == rec.ApprovedVersionID {
			continue // match -> no change
		}
		seen, ok, err := r.driftSeenVersion(rec.ProposalID)
		if err != nil {
			return newlyDrifted, err
		}
		if ok && seen == live {
			continue // already notified for this exact live version value
		}
		detail := "approved_version_id=" + rec.ApprovedVersionID
		if view.IsArchived {
			detail += " archived=true"
		}
		if err := r.MarkDrift(rec.ProposalID, live, detail); err != nil {
			return newlyDrifted, err
		}
		newlyDrifted++
	}
	return newlyDrifted, nil
}

func (r *Registry) touchLastChecked(proposalID string) error {
	_, err := r.db.Exec(`UPDATE promoted_workflows SET last_checked = ? WHERE proposal_id = ?`,
		r.now(), proposalID)
	if err != nil {
		return fmt.Errorf("registry: touch last_checked %s: %w", proposalID, err)
	}
	return nil
}

func (r *Registry) driftSeenVersion(proposalID string) (string, bool, error) {
	var v string
	err := r.db.QueryRow(`SELECT live_version_id FROM drift_seen WHERE proposal_id = ?`,
		proposalID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("registry: drift_seen lookup: %w", err)
	}
	return v, true, nil
}

// mustGetVersion reads the approved_version_id for the drift warn log line;
// an unreadable row simply yields "" — logging must never fail the mark.
func mustGetVersion(r *Registry, proposalID string) string {
	var v string
	if err := r.db.QueryRow(`SELECT approved_version_id FROM promoted_workflows WHERE proposal_id = ?`,
		proposalID).Scan(&v); err != nil {
		return ""
	}
	return v
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
