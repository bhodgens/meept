// Package archive implements monthly archive files for the session store
// (session-fidelity C-H1 / master GC10).
//
// A Manager moves whole session aggregates from the hot sessions.db into
// monthly files <archive_dir>/sessions-YYYYMM.db (bucket = UTC month of the
// session's last_activity). Archive files carry the same schema as the hot
// store (created by session.MigrateDB) plus an archive_meta table. Rollover
// is crash-safe through the hot session_rollover_ledger table with states
// committing -> done (rollover) and thawing -> removed (thaw), and Recover
// completes interrupted transitions idempotently.
package archive

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/session"
)

const (
	defaultGraceDays     = 45
	defaultColdGraceDays = 365
	defaultKeepHotDays   = 90

	archiveFormatVersion = "1"
	archiveSource        = "meept-session-rollover"
)

// Options configures the archive Manager and the ArchivedStore facade.
//
// Manager consumes Now, EmbeddingDim, GraceDays, ColdGraceDays, LeaseActive
// and ParkedTurns. The facade (leaf 02) consumes AutoThaw and SearchArchives.
// One Options type is shared by the package to avoid a duplicate declaration.
type Options struct {
	// Now supplies the clock (defaults to time.Now). Used for eligibility
	// thresholds and ledger timestamps.
	Now func() time.Time
	// EmbeddingDim, when positive, must equal the hot store's embedding
	// dimension; zero defaults to the hot store's dimension.
	EmbeddingDim int
	// GraceDays is the archived-session grace window (default 45 days).
	GraceDays int
	// ColdGraceDays is the non-archived cold ceiling (default 365 days).
	ColdGraceDays int
	// LeaseActive reports whether a live turn/compaction lease exists for
	// the session. Nil uses the hot store's session_turn_leases table.
	LeaseActive func(ctx context.Context, sessionID string) (bool, error)
	// ParkedTurns reports whether a parked turn references the session
	// (parks.db lives outside the session store; nil means none).
	ParkedTurns func(ctx context.Context, sessionID string) (bool, error)

	// KeepHotDays is the collection-member hot-retention override in days
	// after last activity (0 -> 90 default). Applies only when
	// NeverArchiveHot is false.
	KeepHotDays int
	// NeverArchiveHot marks collection members ineligible (never archived
	// or pruned). Effective value (zero value false).
	NeverArchiveHot bool
	// RollTogether rolls a whole collection into one archive file bucketed
	// by the newest member's UTC month when every member is eligible.
	// Effective value (zero value false).
	RollTogether bool
	// PruneInsteadOfArchive deletes eligible sessions from hot storage
	// instead of writing archive files.
	PruneInsteadOfArchive bool

	// AutoThaw is the facade's auto-thaw toggle (leaf 02).
	AutoThaw bool
	// SearchArchives is the facade's archive search fan-out toggle (leaf 02).
	SearchArchives bool
}

// RolloverOptions selects sessions for an eligibility scan or rollover run.
type RolloverOptions struct {
	DryRun     bool
	SessionIDs []string // empty means scan all eligible sessions
}

// RolloverReport is the outcome of a Rollover call.
type RolloverReport struct {
	Rolled   []string       `json:"rolled"`         // session ids moved (or would move on DryRun)
	Skipped  []string       `json:"skipped"`        // requested ids that were not eligible/claimed
	Archives map[string]int `json:"archives"`       // archive file base name -> sessions in it after run
	Bytes    int64          `json:"bytes_archived"` // bytes written to archive files
	Pruned   []string       `json:"pruned"`         // session ids deleted by the prune path
}

// RecoverReport is the outcome of a Recover call.
type RecoverReport struct {
	CompletedRollovers    []string `json:"completed_rollovers,omitempty"`
	CompletedThaws        []string `json:"completed_thaws,omitempty"`
	OrphanArchiveSessions []string `json:"orphan_archive_sessions,omitempty"`
}

// Manager owns archive rollover, recovery, and vacuum over one hot store and
// one archive directory. Callers should serialize mutating operations.
type Manager struct {
	hot          *session.SQLiteStore
	hotDB        *sql.DB
	archiveDir   string
	opts         Options
	embeddingDim int
	now          func() time.Time
}

// NewManager constructs a Manager with default options.
func NewManager(hot *session.SQLiteStore, archiveDir string) (*Manager, error) {
	return NewManagerWithOptions(hot, archiveDir, Options{})
}

// NewManagerWithOptions constructs a Manager with explicit options.
func NewManagerWithOptions(hot *session.SQLiteStore, archiveDir string, opts Options) (*Manager, error) {
	if hot == nil {
		return nil, fmt.Errorf("archive: nil hot store")
	}
	hdb := hot.DB()
	if hdb == nil {
		return nil, fmt.Errorf("archive: hot store has nil db handle")
	}
	if strings.TrimSpace(archiveDir) == "" {
		return nil, fmt.Errorf("archive: empty archive dir")
	}
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return nil, fmt.Errorf("archive: create archive dir %q: %w", archiveDir, err)
	}

	hotDim := hot.EmbeddingDim()
	if hotDim <= 0 {
		hotDim = 768
	}
	dim := opts.EmbeddingDim
	if dim <= 0 {
		dim = hotDim
	}
	if dim != hotDim {
		return nil, fmt.Errorf("archive: embedding dim %d does not match hot store dim %d", dim, hotDim)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.GraceDays <= 0 {
		opts.GraceDays = defaultGraceDays
	}
	if opts.ColdGraceDays <= 0 {
		opts.ColdGraceDays = defaultColdGraceDays
	}
	if opts.KeepHotDays <= 0 {
		opts.KeepHotDays = defaultKeepHotDays
	}

	m := &Manager{
		hot:          hot,
		hotDB:        hdb,
		archiveDir:   archiveDir,
		opts:         opts,
		embeddingDim: hotDim,
		now:          opts.Now,
	}
	if err := ensureLedgerSchema(context.Background(), hdb); err != nil {
		return nil, err
	}
	// The edge table is lazy on the hot store; create it at Manager
	// construction so hot and archive schemas have identical table/column
	// sets before the first rollover parity check.
	if err := session.EnsureMessageEdgesTable(hdb); err != nil {
		return nil, fmt.Errorf("archive: ensure hot edges table: %w", err)
	}
	return m, nil
}

func (m *Manager) nowUTC() time.Time {
	return m.now().UTC()
}

// VacuumHot runs VACUUM followed by a TRUNCATE WAL checkpoint on the hot
// sessions.db to reclaim space after rollover deletions.
func (m *Manager) VacuumHot(ctx context.Context) error {
	if m == nil || m.hotDB == nil {
		return fmt.Errorf("archive: nil manager")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := m.hotDB.ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("archive: vacuum hot: %w", err)
	}
	var busy, logFrames, checkpointed int
	if err := m.hotDB.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("archive: wal_checkpoint(TRUNCATE): %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("archive: wal_checkpoint(TRUNCATE) busy=%d", busy)
	}
	return nil
}
