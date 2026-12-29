// Package metrics provides metrics collection and storage for Meept.
package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"expvar"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/jmoiron/sqlx"

	_ "modernc.org/sqlite" //nolint:revive // blank import for side effects
)

const (
	// DefaultDatabasePath is the default path for the metrics database.
	DefaultDatabasePath = "~/.meept/metrics.db"

	// DefaultRetentionDays is how long to keep raw metrics data.
	DefaultRetentionDays = 30

	// ModelPerformanceRetentionDays is how long to keep hour-bucketed
	// model_performance rollup rows. Longer than DefaultRetentionDays
	// because rollups are compact (one row per model×provider×agent×hour)
	// and serve as the legacy aggregation surface; llm_calls remains
	// fully exempt (tokscale ingest, Contract D).
	ModelPerformanceRetentionDays = 90

	// DefaultBatchSize is the number of metrics to batch before writing.
	DefaultBatchSize = 100

	// DefaultFlushInterval is how often to flush batched metrics.
	DefaultFlushInterval = 10 * time.Second
)

// retentionTables is the list of audit tables subject to the 30-day time
// based purge in aggregateHourly. It is the single source of truth; the
// exported RetentionTables() accessor (review_verdicts.go) returns a copy so
// tests can assert the append-only invariant. Append-only tables (llm_calls,
// model_review_verdicts) must NEVER be added here.
var retentionTables = []string{"events", "error_records", "dispatch_log", "response_quality", "lint_runs", "test_runs"}

// metricsTimeLayout is the ONE stored timestamp layout for metrics_live and
// events (RFC3339 seconds UTC, the master GC1 event-stamp canonical form).
// Every read/compare on those columns is parse-based (SQLite julianday), so
// rows written by older space-separated writers or sub-second precision are
// still classified chronologically.
const metricsTimeLayout = time.RFC3339

// sqliteSpaceTimeLayout is the legacy SQLite DATETIME text shape
// ("2006-01-02 15:04:05") retained only as a parse fallback for pre-fix
// rows; it is never written anymore.
const sqliteSpaceTimeLayout = "2006-01-02 15:04:05"

// llmCallInsertFailures counts RecordLLMCall inserts that failed and were
// logged-and-swallowed (issue #226): the ledger write is best-effort by
// contract, so the failure never reaches the caller — but dropped rows were
// previously invisible. The counter (expvar "metrics.llm_call_insert_failures")
// makes the swallow observable; the Error log stays.
var llmCallInsertFailures = expvar.NewInt("metrics.llm_call_insert_failures")

// Store manages metrics storage.
type Store struct {
	logger        *slog.Logger
	mu            sync.RWMutex
	db            *sqlx.DB
	batchSize     int
	flushInterval time.Duration
	retentionDays int
	batch         []metricValue
	lastFlush     time.Time
	stopChan      chan struct{}
	closeOnce     sync.Once

	// notifyWG tracks in-flight notifySubscribers goroutines so Close
	// can wait for them to finish before closing the DB (S6-14).
	notifyWG sync.WaitGroup

	// loopWG tracks the flushLoop/aggregationLoop goroutines so Close
	// can join them before returning (bughunt 2026-09-05: Close's
	// closeOnce work ran concurrently with a still-live flushLoop under
	// -race stress — the loops were never joined).
	loopWG sync.WaitGroup

	// Subscriber management for real-time updates
	subMu       sync.RWMutex
	subscribers map[chan *LiveMetricsSnapshot]struct{}
}

// metricValue represents a single metric value to store.
type metricValue struct {
	name      string
	value     float64
	tags      map[string]string
	timestamp time.Time
}

// StoreConfig configures the metrics store.
type StoreConfig struct {
	DatabasePath  string
	BatchSize     int
	FlushInterval time.Duration
	RetentionDays int
}

// DefaultStoreConfig returns default store configuration.
func DefaultStoreConfig() *StoreConfig {
	return &StoreConfig{
		DatabasePath:  DefaultDatabasePath,
		BatchSize:     DefaultBatchSize,
		FlushInterval: DefaultFlushInterval,
		RetentionDays: DefaultRetentionDays,
	}
}

// NewStore creates a new metrics store.
func NewStore(cfg *StoreConfig) (*Store, error) {
	if cfg == nil {
		cfg = DefaultStoreConfig()
	}

	// Expand path
	dbPath := expandPath(cfg.DatabasePath)

	// Ensure directory exists
	dir := filepath.Dir(dbPath)
	//nolint:gosec // user config directory/file permissions
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create metrics directory: %w", err)
	}

	// Open database
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	db := sqlx.NewDb(rawDB, "sqlite")

	// Set connection pool settings
	db.SetMaxOpenConns(1) // SQLite writes must be serialized
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Hour)

	// Apply SQLite pragmas for concurrent safety. WAL mode allows readers
	// and a single writer to coexist; busy_timeout makes connection attempts
	// wait rather than failing immediately when another connection holds a
	// lock (belt-and-suspenders alongside the SetMaxOpenConns(1) above).
	if _, err := db.Exec("PRAGMA journal_mode=WAL;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to set WAL journal mode: %w", err)
	}
	if _, err := db.Exec("PRAGMA busy_timeout=5000;"); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to set busy_timeout: %w", err)
	}

	store := &Store{
		db:            db,
		batchSize:     cfg.BatchSize,
		flushInterval: cfg.FlushInterval,
		retentionDays: cfg.RetentionDays,
		batch:         make([]metricValue, 0, cfg.BatchSize),
		lastFlush:     time.Now(),
		stopChan:      make(chan struct{}),
		logger:        slog.Default().With("component", "metrics-store"),
		subscribers:   make(map[chan *LiveMetricsSnapshot]struct{}),
	}

	// Initialize database schema
	if err := store.initSchema(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}

	// Start background flush goroutine
	store.loopWG.Go(store.flushLoop)

	// Start hourly aggregation goroutine
	store.loopWG.Go(store.aggregationLoop)

	return store, nil
}

// DB returns the underlying *sqlx.DB handle. Callers that share this
// connection (e.g. TaskCollector via NewTaskCollectorWithDB) must NOT
// close it — the Store retains ownership of the connection lifecycle
// and will close it in Close().
func (s *Store) DB() *sqlx.DB { return s.db }

// RunMaintenanceSweepForTest runs one real aggregateHourly maintenance cycle
// (the hourly aggregation + the 24h metrics_live purge + the 30-day audit
// purge). Exported for the hermetic e2e tier ONLY: retention scenarios must
// exercise the production SQL, not byte-lifted copies of it (a lifted copy
// silently drifts when store.go changes — the exact failure this seam
// prevents). Production code must never call this; the goroutine in Start
// remains the only runtime entry into aggregateHourly.
func (s *Store) RunMaintenanceSweepForTest() { s.aggregateHourly() }

// initSchema creates the database schema if it doesn't exist.
func (s *Store) initSchema() error {
	schema := `
-- Time-series metrics (1-second resolution)
CREATE TABLE IF NOT EXISTS metrics_live (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp DATETIME DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    metric_name TEXT NOT NULL,
    value REAL NOT NULL,
    tags TEXT  -- JSON for labels like agent_id, model_id
);

-- Aggregated hourly stats for historical reports
CREATE TABLE IF NOT EXISTS metrics_hourly (
    hour DATETIME NOT NULL,
    metric_name TEXT NOT NULL,
    sum_value REAL,
    avg_value REAL,
    min_value REAL,
    max_value REAL,
    count INTEGER,
    PRIMARY KEY (hour, metric_name)
);

-- Event log for discrete events
CREATE TABLE IF NOT EXISTS events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp DATETIME DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    event_type TEXT NOT NULL,
    severity TEXT,  -- info, warn, error
    message TEXT,
    context TEXT    -- JSON
);

-- Response quality metrics for LLM responses
CREATE TABLE IF NOT EXISTS response_quality (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp TEXT DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    task_id TEXT,
    agent_id TEXT,
    message_id TEXT,
    is_well_formed BOOLEAN,
    parse_errors TEXT,
    has_code_blocks BOOLEAN,
    has_explanations BOOLEAN,
    is_lazy BOOLEAN,
    lazy_reason TEXT,
    token_count INTEGER,
    code_token_pct REAL
);

-- Model performance aggregation
CREATE TABLE IF NOT EXISTS model_performance (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    model_id        TEXT NOT NULL,
    provider        TEXT NOT NULL DEFAULT '',
    agent_id        TEXT NOT NULL DEFAULT '',
    total_requests  INTEGER NOT NULL DEFAULT 0,
    total_errors    INTEGER NOT NULL DEFAULT 0,
    avg_latency_ms  REAL NOT NULL DEFAULT 0,
    avg_tokens_in   REAL NOT NULL DEFAULT 0,
    avg_tokens_out  REAL NOT NULL DEFAULT 0,
    period_start    TEXT NOT NULL,
    period_end      TEXT NOT NULL,
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(model_id, provider, agent_id, period_start)
);

-- Per-call LLM token accounting (append-only; windowed queries are SQL
-- aggregations over this table — rollup rows in model_performance lose
-- windowing). One row per completed LLM call (success or terminal failure).
CREATE TABLE IF NOT EXISTS llm_calls (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    provider        TEXT NOT NULL DEFAULT '',
    model_id        TEXT NOT NULL DEFAULT '',
    agent_id        TEXT NOT NULL DEFAULT '',
    session_id      TEXT NOT NULL DEFAULT '',
    tokens_sent     INTEGER NOT NULL DEFAULT 0,
    tokens_received INTEGER NOT NULL DEFAULT 0,
    tokens_cached   INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
    error           INTEGER NOT NULL DEFAULT 0,
    error_message   TEXT NOT NULL DEFAULT '',
    latency_ms      INTEGER NOT NULL DEFAULT 0,
    ttft_ms         INTEGER NOT NULL DEFAULT -1,
    llm_tier        TEXT NOT NULL DEFAULT '',
    llm_tier_degraded BOOLEAN NOT NULL DEFAULT 0,
    llm_tier_depth  INTEGER NOT NULL DEFAULT -1,
    duration        REAL NOT NULL DEFAULT 0,
    trace_id        TEXT NOT NULL DEFAULT '',
    span_id         TEXT NOT NULL DEFAULT '',
    cost_usd        REAL NOT NULL DEFAULT 0,
    task_id         TEXT NOT NULL DEFAULT '',
    goal_id         TEXT NOT NULL DEFAULT '',
    toolset_hash    TEXT NOT NULL DEFAULT '',
    tool_count      INTEGER NOT NULL DEFAULT 0,
    cost_status     TEXT NOT NULL DEFAULT 'unknown',
    cost_source     TEXT NOT NULL DEFAULT ''
);

-- Content-addressed tool-declaration payloads offered to the model
-- (session-fidelity C-C3). hash = sha256 hex of json.Marshal over the exact
-- []llm.ToolDefinition slice passed to llm.WithTools; INSERT OR IGNORE on
-- the primary key makes repeated sends of the same tool set one row.
CREATE TABLE IF NOT EXISTS tool_schema_blobs (
    hash       TEXT PRIMARY KEY,
    json       BLOB NOT NULL,
    tool_count INTEGER NOT NULL,
    created_at TEXT NOT NULL
);

-- Error records for retry tracking
CREATE TABLE IF NOT EXISTS error_records (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    provider       TEXT NOT NULL DEFAULT '',
    model_id       TEXT NOT NULL DEFAULT '',
    error_type     TEXT NOT NULL DEFAULT '',
    error_message  TEXT NOT NULL DEFAULT '',
    limit_type     TEXT NOT NULL DEFAULT '',
    retry_attempts INTEGER NOT NULL DEFAULT 0,
    final_outcome  TEXT NOT NULL DEFAULT ''
);

-- Linting and test metrics (for auto-lint/test reflection loop)
CREATE TABLE IF NOT EXISTS lint_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp TEXT DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    task_id TEXT,
    agent_id TEXT,
    language TEXT,
    files_checked INTEGER,
    linters_runned INTEGER,
    errors_found INTEGER,
    errors_fixed INTEGER,
    duration_ms INTEGER,
    reflection_iterations INTEGER,
    success BOOLEAN
);

CREATE TABLE IF NOT EXISTS test_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp TEXT DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    task_id TEXT,
    agent_id TEXT,
    language TEXT,
    tests_run INTEGER,
    tests_passed INTEGER,
    tests_failed INTEGER,
    tests_skipped INTEGER,
    duration_ms INTEGER,
    reflection_iterations INTEGER,
    success BOOLEAN
);

-- Dispatch routing decisions (per-request audit trail)
CREATE TABLE IF NOT EXISTS dispatch_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    session_id TEXT NOT NULL DEFAULT '',
    input_summary TEXT NOT NULL DEFAULT '',
    intent_type TEXT NOT NULL DEFAULT '',
    agent_id TEXT NOT NULL DEFAULT '',
    confidence REAL NOT NULL DEFAULT 0,
    classifier_method TEXT NOT NULL DEFAULT '',
    handler_case TEXT NOT NULL DEFAULT '',
    task_id TEXT NOT NULL DEFAULT '',
    has_parts INTEGER NOT NULL DEFAULT 0,
    error TEXT NOT NULL DEFAULT '',
    turn_id TEXT NOT NULL DEFAULT ''
);

-- Indexes for query performance
CREATE INDEX IF NOT EXISTS idx_metrics_live_ts ON metrics_live(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_metrics_live_name ON metrics_live(metric_name);
CREATE INDEX IF NOT EXISTS idx_metrics_hourly_ts ON metrics_hourly(hour DESC);
CREATE INDEX IF NOT EXISTS idx_events_ts ON events(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_events_type ON events(event_type);
CREATE INDEX IF NOT EXISTS idx_model_performance_period ON model_performance(period_start DESC);
CREATE INDEX IF NOT EXISTS idx_model_performance_model ON model_performance(model_id);
CREATE INDEX IF NOT EXISTS idx_error_records_ts ON error_records(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_error_records_model ON error_records(model_id);
CREATE INDEX IF NOT EXISTS idx_lint_runs_task ON lint_runs(task_id);
CREATE INDEX IF NOT EXISTS idx_lint_runs_ts ON lint_runs(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_test_runs_task ON test_runs(task_id);
CREATE INDEX IF NOT EXISTS idx_test_runs_ts ON test_runs(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_dispatch_log_ts ON dispatch_log(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_dispatch_log_session ON dispatch_log(session_id);
CREATE INDEX IF NOT EXISTS idx_dispatch_log_intent ON dispatch_log(intent_type);
CREATE INDEX IF NOT EXISTS idx_llm_calls_ts ON llm_calls(timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_llm_calls_provider_ts ON llm_calls(provider, timestamp DESC);
CREATE INDEX IF NOT EXISTS idx_llm_calls_agent_ts ON llm_calls(agent_id, timestamp DESC);
`

	_, err := s.db.Exec(schema)
	if err != nil {
		return err
	}

	// Central registry migrations (internal/migrate; contract in
	// docs/workflows/migrations.md). The CREATE TABLE IF NOT EXISTS script
	// above already creates the current-shape tables on fresh databases,
	// so the registry covers the historical column additions only.
	// Pre-registry databases already carry these columns (added by the old
	// tolerate-duplicate-column ALTERs) with user_version 0; the guards
	// skip the DDL and record the version. The post-ALTER indexes
	// (idx_llm_calls_session_ts, idx_dispatch_log_hash/outcome) ride in
	// the same steps as their columns, preserving the old ordering rule:
	// an index must never be created before its column exists.
	if err := storeMigrations.Apply(s.db.DB, s.logger); err != nil {
		return err
	}

	// Review verdict table (model-rating-metrics-plan C2): brand-new table,
	// so a plain idempotent CREATE TABLE IF NOT EXISTS covers both fresh and
	// existing databases — no migration-registry step needed.
	if err := initReviewVerdictSchema(s.db.DB); err != nil {
		return err
	}
	return nil
}

// columnMissingGuard returns a Guard that reports the step as needed
// ("true" = run it) exactly when table lacks column — the legacy
// tolerate-duplicate-column ALTER semantics expressed as a predicate.
func columnMissingGuard(table, column string) func(*sql.DB) (bool, error) {
	return func(db *sql.DB) (bool, error) {
		exists, err := migrate.ColumnExists(db, table, column)
		return !exists, err
	}
}

// indexMissingGuard returns a Guard that reports the step as needed when
// the named index does not exist. Post-ALTER indexes ride in their own
// guarded steps so they are (re)created on fresh databases (whose CREATE
// script does not include them) and on legacy databases alike.
func indexMissingGuard(name string) func(*sql.DB) (bool, error) {
	return func(db *sql.DB) (bool, error) {
		exists, err := migrate.IndexExists(db, name)
		return !exists, err
	}
}

// storeMigrations is the declared schema history for the metrics database.
// Validated once at package init; Apply is called from initSchema().
var storeMigrations = func() *migrate.Registry {
	r, err := migrate.NewRegistry("metrics", []migrate.Migration{
		{
			// agent_id + its UNIQUE-constraint change; existing rows get
			// DEFAULT '' (unknown agent). SQLite cannot ADD a column into
			// a UNIQUE constraint, so this step REBUILDS the table in its
			// current shape (the pre-registry ALTER-only code left legacy
			// databases on the old 3-column UNIQUE forever): create the
			// new table, copy rows, drop, rename, recreate the indexes.
			Version: 1,
			Name:    "model_performance.agent_id (table rebuild)",
			SQL: `CREATE TABLE model_performance_new (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    model_id        TEXT NOT NULL,
    provider        TEXT NOT NULL DEFAULT '',
    agent_id        TEXT NOT NULL DEFAULT '',
    total_requests  INTEGER NOT NULL DEFAULT 0,
    total_errors    INTEGER NOT NULL DEFAULT 0,
    avg_latency_ms  REAL NOT NULL DEFAULT 0,
    avg_tokens_in   REAL NOT NULL DEFAULT 0,
    avg_tokens_out  REAL NOT NULL DEFAULT 0,
    period_start    TEXT NOT NULL,
    period_end      TEXT NOT NULL,
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(model_id, provider, agent_id, period_start)
);
INSERT INTO model_performance_new
    (id, model_id, provider, agent_id, total_requests, total_errors,
     avg_latency_ms, avg_tokens_in, avg_tokens_out, period_start,
     period_end, updated_at)
SELECT id, model_id, provider, '', total_requests, total_errors,
       avg_latency_ms, avg_tokens_in, avg_tokens_out, period_start,
       period_end, updated_at
FROM model_performance;
DROP TABLE model_performance;
ALTER TABLE model_performance_new RENAME TO model_performance;
CREATE INDEX IF NOT EXISTS idx_model_performance_period ON model_performance(period_start DESC);
CREATE INDEX IF NOT EXISTS idx_model_performance_model ON model_performance(model_id);`,
			Guard: func(db *sql.DB) (bool, error) {
				needed, err := migrate.ColumnExists(db, "model_performance", "agent_id")
				return !needed, err
			},
		},
		{
			// llm_calls session column (tokscale ingest). Fresh
			// databases get it inline in the CREATE script; pre-registry
			// databases got it from the old tolerate-duplicate-column
			// ALTER. Existing rows get NOT NULL DEFAULT '' (unknown
			// session).
			Version: 2,
			Name:    "llm_calls.session_id",
			SQL:     "ALTER TABLE llm_calls ADD COLUMN session_id TEXT NOT NULL DEFAULT ''",
			Guard:   columnMissingGuard("llm_calls", "session_id"),
		},
		{
			// Provider reasoning/cache-creation token counts. Existing
			// rows get the NOT NULL DEFAULTs (tokens not reported).
			Version: 3,
			Name:    "llm_calls reasoning/cache token columns",
			SQL: `ALTER TABLE llm_calls ADD COLUMN reasoning_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE llm_calls ADD COLUMN cache_creation_tokens INTEGER NOT NULL DEFAULT 0;`,
			Guard: migrate.ColumnsMissingGuard("llm_calls", "reasoning_tokens", "cache_creation_tokens"),
		},
		{
			// The session index must be created AFTER session_id exists:
			// on a pre-migration database an index on session_id inside
			// the CREATE script would fail the entire store open before
			// the ALTER added the column. Guarded on the index itself so
			// it is (re)created whenever missing, on fresh and legacy
			// databases alike.
			Version: 4,
			Name:    "idx_llm_calls_session_ts session index",
			SQL:     "CREATE INDEX IF NOT EXISTS idx_llm_calls_session_ts ON llm_calls(session_id, timestamp DESC)",
			Guard:   indexMissingGuard("idx_llm_calls_session_ts"),
		},
		{
			// dispatch_log outcome-loop columns (classifier-observability
			// S1): salted input hash replaces raw input_summary, plus
			// classifier model provenance, Door-1 kNN margin, per-session
			// turn number, and outcome capture.
			Version: 5,
			Name:    "dispatch_log outcome-loop columns",
			SQL: `ALTER TABLE dispatch_log ADD COLUMN input_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_log ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE dispatch_log ADD COLUMN margin REAL;
ALTER TABLE dispatch_log ADD COLUMN turn_no INTEGER NOT NULL DEFAULT 0;
ALTER TABLE dispatch_log ADD COLUMN outcome TEXT NOT NULL DEFAULT 'pending';
ALTER TABLE dispatch_log ADD COLUMN corrected_agent TEXT NOT NULL DEFAULT '';`,
			Guard: migrate.ColumnsMissingGuard("dispatch_log",
				"input_hash", "model", "margin", "turn_no", "outcome", "corrected_agent"),
		},
		{
			// The dispatch_log hash/outcome indexes must be created AFTER
			// the columns exist (same ordering rule as
			// idx_llm_calls_session_ts above). Guarded on the index
			// itself; see step 4.
			Version: 6,
			Name:    "dispatch_log hash/outcome indexes",
			SQL: `CREATE INDEX IF NOT EXISTS idx_dispatch_log_hash ON dispatch_log(input_hash);
CREATE INDEX IF NOT EXISTS idx_dispatch_log_outcome ON dispatch_log(outcome);`,
			Guard: func(db *sql.DB) (bool, error) {
				hasHash, err := indexMissingGuard("idx_dispatch_log_hash")(db)
				if err != nil || !hasHash {
					return hasHash, err
				}
				return indexMissingGuard("idx_dispatch_log_outcome")(db)
			},
		},
		{
			// llm-hop-tracing leaf 02: trace correlation columns.
			// TEXT lowercase hex (NOT BINARY(16)) so every consumer is
			// either a human pasting the ID into a tracing UI or Go code
			// comparing strings. Existing rows get DEFAULT '' = "no
			// trace" (legacy rows).
			Version: 7,
			Name:    "llm_calls.trace_id/span_id",
			SQL: `ALTER TABLE llm_calls ADD COLUMN trace_id TEXT NOT NULL DEFAULT '';
ALTER TABLE llm_calls ADD COLUMN span_id TEXT NOT NULL DEFAULT '';`,
			Guard: migrate.ColumnsMissingGuard("llm_calls", "trace_id", "span_id"),
		},
		{
			// The trace index must be created AFTER trace_id exists
			// (same ordering rule as idx_llm_calls_session_ts, version
			// 4). Guarded on the index itself so it is (re)created on
			// fresh and legacy databases alike.
			Version: 8,
			Name:    "idx_llm_calls_trace index",
			SQL:     "CREATE INDEX IF NOT EXISTS idx_llm_calls_trace ON llm_calls(trace_id)",
			Guard:   indexMissingGuard("idx_llm_calls_trace"),
		},
		{
			// TTFT instrumentation leaf (llm-serving-tiers 04): the
			// time-to-first-token column. INTEGER milliseconds from request
			// dispatch to the first content delta; -1 = not measured
			// (non-streaming calls, cache hits, errors). Existing rows get
			// DEFAULT -1 (never measured). Fresh databases get the column
			// inline in the CREATE script, making the guard a no-op there.
			Version: 9,
			Name:    "llm_calls.ttft_ms",
			SQL:     "ALTER TABLE llm_calls ADD COLUMN ttft_ms INTEGER NOT NULL DEFAULT -1",
			Guard:   columnMissingGuard("llm_calls", "ttft_ms"),
		},
		{
			// Serving-tier attribution (llm-serving-tiers TIER-1): the
			// per-call tier columns mirroring the metrics_live llm_tier*
			// tags. llm_tier is the canonical "provider/model-id" that
			// served ('' = tier feature off / disabled path),
			// llm_tier_degraded is depth > 0, llm_tier_depth is the
			// degradations from the primary with -1 = "no tier signal on
			// this call" (the disabled-path sentinel; a tier-enabled
			// primary call writes 0). Existing rows get the disabled-path
			// defaults. Fresh databases get the columns inline in the
			// CREATE script, making the guard a no-op there.
			Version: 10,
			Name:    "llm_calls tier columns",
			SQL: `ALTER TABLE llm_calls ADD COLUMN llm_tier TEXT NOT NULL DEFAULT '';
ALTER TABLE llm_calls ADD COLUMN llm_tier_degraded BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE llm_calls ADD COLUMN llm_tier_depth INTEGER NOT NULL DEFAULT -1;`,
			Guard: migrate.ColumnsMissingGuard("llm_calls", "llm_tier", "llm_tier_degraded", "llm_tier_depth"),
		},
		{
			// Dispatch-evidence surface (02-routing/02, C5): turn_id is
			// the join key to the terminal turn journal. Existing rows
			// get DEFAULT '' (legacy: no turn id; readers COALESCE).
			// Fresh databases get the column inline in the CREATE
			// script, making the guard a no-op there.
			Version: 11,
			Name:    "dispatch_log.turn_id",
			SQL:     "ALTER TABLE dispatch_log ADD COLUMN turn_id TEXT NOT NULL DEFAULT ''",
			Guard:   columnMissingGuard("dispatch_log", "turn_id"),
		},
		{
			// Mission-control-foundation leaf 01 (C1): per-call cost and
			// task/goal attribution columns on llm_calls. llm_calls is a
			// plain table (no UNIQUE constraint involved), so SQLite
			// ALTER TABLE ADD COLUMN works without a rebuild. Existing
			// rows get the NOT NULL DEFAULTs (0 / '' = uncosted,
			// unattributed). Fresh databases get the columns inline in
			// the CREATE script, making the guard a no-op there.
			Version: 12,
			Name:    "llm_calls cost_usd/task_id/goal_id",
			SQL: `ALTER TABLE llm_calls ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0;
ALTER TABLE llm_calls ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE llm_calls ADD COLUMN goal_id TEXT NOT NULL DEFAULT '';`,
			Guard: migrate.ColumnsMissingGuard("llm_calls", "cost_usd", "task_id", "goal_id"),
		},
		{
			// The goal/task rollup indexes must be created AFTER the
			// columns exist (same ordering rule as
			// idx_llm_calls_session_ts, version 4). Guarded on the
			// indexes themselves so they are (re)created on fresh and
			// legacy databases alike.
			Version: 13,
			Name:    "idx_llm_calls_goal/task indexes",
			SQL: `CREATE INDEX IF NOT EXISTS idx_llm_calls_goal ON llm_calls(goal_id, timestamp);
CREATE INDEX IF NOT EXISTS idx_llm_calls_task ON llm_calls(task_id, timestamp);`,
			Guard: func(db *sql.DB) (bool, error) {
				hasGoal, err := indexMissingGuard("idx_llm_calls_goal")(db)
				if err != nil || !hasGoal {
					return hasGoal, err
				}
				return indexMissingGuard("idx_llm_calls_task")(db)
			},
		},
		{
			// Session-fidelity C-C3: llm_calls tool provenance columns.
			// Existing rows get the NOT NULL DEFAULTs ('' = pre-feature /
			// no toolset recorded, 0 = no tools offered), matching the
			// warning-zone / no-tool call shape. Fresh databases get the
			// columns inline in the CREATE script, making the guard a
			// no-op there.
			Version: 14,
			Name:    "llm_calls toolset_hash/tool_count",
			SQL: `ALTER TABLE llm_calls ADD COLUMN toolset_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE llm_calls ADD COLUMN tool_count INTEGER NOT NULL DEFAULT 0;`,
			Guard: migrate.ColumnsMissingGuard("llm_calls", "toolset_hash", "tool_count"),
		},
		{
			// Session-fidelity C-C3: content-addressed tool schema blobs.
			// Brand-new table; an idempotent CREATE TABLE IF NOT EXISTS
			// covers fresh and legacy databases alike. Guarded on table
			// existence so fresh databases (whose CREATE script already
			// created it) just record the version.
			Version: 15,
			Name:    "tool_schema_blobs table",
			SQL: `CREATE TABLE IF NOT EXISTS tool_schema_blobs (
    hash       TEXT PRIMARY KEY,
    json       BLOB NOT NULL,
    tool_count INTEGER NOT NULL,
    created_at TEXT NOT NULL
);`,
			Guard: func(db *sql.DB) (bool, error) {
				exists, err := migrate.TableExists(db, "tool_schema_blobs")
				return !exists, err
			},
		},
		{
			// Session-fidelity C-D3: per-call cost provenance columns on
			// llm_calls. Existing rows get the NOT NULL DEFAULTs
			// ('unknown' / '' = provenance unknown, matching the schema
			// default contract); fresh databases get the columns inline
			// in the CREATE script, making the guard a no-op there.
			Version: 16,
			Name:    "llm_calls cost_status/cost_source",
			SQL: `ALTER TABLE llm_calls ADD COLUMN cost_status TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE llm_calls ADD COLUMN cost_source TEXT NOT NULL DEFAULT '';`,
			Guard: migrate.ColumnsMissingGuard("llm_calls", "cost_status", "cost_source"),
		},
	})
	if err != nil {
		panic(fmt.Sprintf("metrics store migration registry invalid: %v", err))
	}
	return r
}()

// flushLoop periodically flushes batched metrics.
func (s *Store) flushLoop() {
	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.flush()
		case <-s.stopChan:
			s.flush() // Final flush
			return
		}
	}
}

// aggregationLoop runs hourly aggregations.
func (s *Store) aggregationLoop() {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.aggregateHourly()
		case <-s.stopChan:
			return
		}
	}
}

// flush writes batched metrics to the database.
//
// The lock is held only long enough to snapshot (swap out) the current batch.
// DB I/O runs without the lock so concurrent Record() callers are not blocked
// on disk/network latency (CLAUDE.md "Mutex scope" rule). On successful
// commit the lock is reacquired briefly to update lastFlush; the batch was
// already swapped out, so appending during the DB write does not lose data.
func (s *Store) flush() {
	s.mu.Lock()
	if len(s.batch) == 0 {
		s.mu.Unlock()
		return
	}
	// Swap the batch out so concurrent Record() callers append to a fresh
	// slice and don't race with our iteration.
	batch := s.batch
	s.batch = nil
	s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		s.logger.Warn("Failed to begin transaction for metrics flush", "error", err)
		// Re-merge the batch under lock so we don't lose the metrics.
		s.mu.Lock()
		s.batch = append(batch, s.batch...)
		s.mu.Unlock()
		return
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.Prepare("INSERT INTO metrics_live (timestamp, metric_name, value, tags) VALUES (?, ?, ?, ?)")
	if err != nil {
		s.logger.Warn("Failed to prepare insert statement for metrics flush", "error", err)
		_ = tx.Rollback()
		s.mu.Lock()
		s.batch = append(batch, s.batch...)
		s.mu.Unlock()
		return
	}
	defer stmt.Close()

	for _, m := range batch {
		var tagsJSON string
		if len(m.tags) > 0 {
			data, _ := json.Marshal(m.tags)
			tagsJSON = string(data)
		}
		// One UTC layout for metrics_live/events: RFC3339 seconds UTC
		// (metricsTimeLayout). Readers compare parse-based (julianday), so
		// this stays comparable with legacy space-separated rows.
		ts := m.timestamp.UTC().Format(metricsTimeLayout)
		if _, err := stmt.Exec(ts, m.name, m.value, tagsJSON); err != nil {
			s.logger.Warn("Failed to insert metric row", "error", err)
		}
	}

	if err := tx.Commit(); err != nil {
		s.logger.Warn("Failed to commit metrics flush", "error", err)
		// Don't merge back: a partial commit may have written some rows.
		// Re-merging would risk duplicate inserts on the next flush; treat
		// the loss as preferable to duplicates.
		return
	}

	s.mu.Lock()
	s.lastFlush = time.Now()
	s.mu.Unlock()

	// Notify subscribers after successful flush. Tracked via the
	// notifyWG WaitGroup so Close can wait for these goroutines to
	// finish before closing the DB (S6-14).
	s.notifyWG.Go(s.notifySubscribers)
}

// aggregateHourly computes hourly aggregations from raw metrics.
func (s *Store) aggregateHourly() {
	query := `
	INSERT OR REPLACE INTO metrics_hourly (hour, metric_name, sum_value, avg_value, min_value, max_value, count)
	SELECT
		strftime('%Y-%m-%d %H:00:00', timestamp) as hour,
		metric_name,
		SUM(value),
		AVG(value),
		MIN(value),
		MAX(value),
		COUNT(*)
	FROM metrics_live
	WHERE julianday(timestamp) < julianday('now', '-1 hour')
		-- strftime returns NULL for malformed timestamps (e.g., Go's
		-- default time.Time format with timezone/monotonic suffix).
		-- Exclude them so the NOT NULL constraint on metrics_hourly.hour
		-- is never violated. This is purely defensive; well-formed rows
		-- (space DATETIME or RFC3339 UTC) always produce a non-NULL hour.
		AND strftime('%Y-%m-%d %H:00:00', timestamp) IS NOT NULL
	GROUP BY hour, metric_name
	`

	_, err := s.db.Exec(query)
	if err != nil {
		s.logger.Error("failed to aggregate hourly metrics", "error", err)
		return
	}

	// Clean up old raw data (keep last 24 hours of time-series). Parse-based
	// compare: metrics_live rows may be RFC3339 UTC (current writer) or the
	// legacy space DATETIME shape; lexical ordering across the two is wrong.
	if _, err := s.db.Exec("DELETE FROM metrics_live WHERE julianday(timestamp) < julianday('now', '-24 hours')"); err != nil {
		s.logger.Error("failed to prune old metrics_live rows", "error", err)
	}

	// Purge malformed timestamps that strftime() cannot parse. These come
	// from legacy inserts that stored Go's default time.Time.String() output
	// (with timezone and monotonic suffix); they aggregate to NULL hour,
	// are unqueryable by time range, and serve no reporting purpose.
	if _, err := s.db.Exec("DELETE FROM metrics_live WHERE strftime('%Y-%m-%d %H:00:00', timestamp) IS NULL"); err != nil {
		s.logger.Warn("failed to purge malformed metrics_live timestamps", "error", err)
	}

	// Apply retention policy to audit tables (default 30 days)
	if s.retentionDays > 0 {
		cutoff := fmt.Sprintf("-%d days", s.retentionDays)
		// llm_calls is exempt from time-based retention: it is tokscale's
		// ingest source (docs/plans/20260906-tokscale-ingest/master.md,
		// Contract D) and must persist year-scale history for aggregation.
		// model_review_verdicts is likewise append-only with indefinite
		// retention (model-rating-metrics-plan C2) and must NEVER be added
		// here.
		for _, table := range RetentionTables() {
			// Parse-based compare: retention tables mix RFC3339 UTC
			// timestamps (strftime T/Z defaults) with legacy space
			// DATETIME rows; textual comparison against the space-form
			// datetime('now') cutoff misorders same-day rows.
			// #nosec G201 -- table name from the compile-time retentionTables list
			query := fmt.Sprintf("DELETE FROM %s WHERE julianday(timestamp) < julianday('now', ?)", table)
			if _, err := s.db.Exec(query, cutoff); err != nil {
				s.logger.Warn("failed to prune retention table", "table", table, "error", err)
			}
		}

		// model_performance is an hour-bucketed rollup (one row per
		// model×provider×agent×hour) that would otherwise grow forever.
		// It gets its own, longer window than the raw audit tables.
		// Parse-based compare so RFC3339 and legacy shapes both order.
		rollupCutoff := fmt.Sprintf("-%d days", ModelPerformanceRetentionDays)
		if _, err := s.db.Exec(
			"DELETE FROM model_performance WHERE julianday(period_start) < julianday('now', ?)",
			rollupCutoff); err != nil {
			s.logger.Warn("failed to prune model_performance rollup", "error", err)
		}
	}
}

// Record records a metric value.
// Note: The shouldFlush check happens while holding the lock to ensure atomicity.
// The flush call releases the lock internally via flush() -> s.mu.Lock().
func (s *Store) Record(name string, value float64, tags map[string]string) {
	s.mu.Lock()

	s.batch = append(s.batch, metricValue{
		name:      name,
		value:     value,
		tags:      tags,
		timestamp: time.Now(),
	})

	// Check if batch is full while holding lock for atomic read
	shouldFlush := len(s.batch) >= s.batchSize
	s.mu.Unlock()

	// Flush outside of lock to allow other Record calls to proceed.
	// flush() will acquire the lock, and concurrent Record calls will
	// append to batch and potentially trigger additional flushes.
	if shouldFlush {
		s.flush()
	}
}

// RecordEvent records a discrete event.
func (s *Store) RecordEvent(eventType, severity, message string, context map[string]any) {
	ctxJSON := ""
	if len(context) > 0 {
		data, _ := json.Marshal(context)
		ctxJSON = string(data)
	}

	// Format explicitly in the one metrics UTC layout (RFC3339 seconds UTC):
	// binding time.Time directly makes modernc.org/sqlite write Go's String()
	// format ("2006-01-02 12:34:56.789 +0000 UTC m=+…"), which strftime() and
	// datetime() comparisons cannot parse — the same malformed-timestamp
	// class the metrics_live purge in aggregateHourly cleans up.
	_, err := s.db.Exec(
		"INSERT INTO events (timestamp, event_type, severity, message, context) VALUES (?, ?, ?, ?, ?)",
		time.Now().UTC().Format(metricsTimeLayout), eventType, severity, message, ctxJSON,
	)
	if err != nil {
		s.logger.Error("failed to record event", "error", err, "event_type", eventType)
		return
	}
}

// RecordModelPerformance upserts a model performance record.
// Uses INSERT OR REPLACE against the UNIQUE(model_id, provider, agent_id,
// period_start) constraint (pre-migration databases carry the older
// 3-column constraint and keep their coarser rollup granularity; the
// per-agent detail lives in llm_calls regardless).
func (s *Store) RecordModelPerformance(_ context.Context, record ModelPerformanceRecord) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO model_performance
			(model_id, provider, agent_id, total_requests, total_errors, avg_latency_ms,
			 avg_tokens_in, avg_tokens_out, period_start, period_end, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ModelID, record.Provider, record.AgentID, record.TotalRequests, record.TotalErrors,
		record.AvgLatencyMs, record.AvgTokensIn, record.AvgTokensOut,
		record.PeriodStart, record.PeriodEnd, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		s.logger.Error("failed to record model performance", "error", err,
			"model_id", record.ModelID, "provider", record.Provider)
	}
	return err
}

// LLMCallRecord captures one completed LLM call for token accounting.
// All fields are required except ErrorMessage (empty on success) and
// LatencyMs/DurationMs (0 when unknown). AgentID may be empty when the
// caller has no agent identity. SessionID is the raw chat/session id,
// "" when unknown. ReasoningTokens/CacheCreationTokens are 0 when the
// provider did not report them (NOT "zero occurred").
//
// TraceID/SpanID (llm-hop-tracing leaf 01): lowercase-hex correlation IDs --
// TraceID is the turn's 32-char trace ("" when the caller passed no
// WithTraceID scope), SpanID is this call's 16-char span (minted fresh per
// call, so retried/failover calls under one trace each get their own span).
// TEXT hex by contract; persisted to the llm_calls trace_id/span_id columns
// (leaf 02 migrations).
type LLMCallRecord struct {
	Timestamp           time.Time
	Provider            string
	ModelID             string
	AgentID             string
	SessionID           string // "" when unknown
	TokensSent          int    // prompt tokens
	TokensRecv          int    // completion tokens
	TokensCached        int    // prompt cache reads (0 when provider doesn't report)
	ReasoningTokens     int    // reasoning/thinking output tokens (0 = not reported)
	CacheCreationTokens int    // prompt cache writes (0 = not reported)
	IsError             bool
	ErrorMessage        string
	LatencyMs           int64
	// TTFTMS is the time-to-first-token: milliseconds from request
	// dispatch to the first streamed content delta (llm-serving-tiers
	// leaf 04). -1 = not measured (non-streaming calls, cache hits,
	// errors); the schema default keeps legacy/unmeasured rows at -1 so
	// aggregates can exclude them explicitly.
	TTFTMS int64
	// LLMTier carries the serving-tier attribution (llm-serving-tiers
	// TIER-1): the canonical "provider/model-id" that served the call,
	// mirroring the metrics_live llm_tier tag. "" = the tier feature
	// was off for this call (the disabled path) — legacy rows and
	// metadata-less responses read "".
	LLMTier string
	// LLMTierDegraded is true when the serving member was NOT the
	// primary (depth > 0). Always false on disabled-path rows.
	LLMTierDegraded bool
	// LLMTierDepth is the number of degradations from the primary;
	// -1 = no tier signal on this call (disabled path / metadata-less
	// response), so a tier-enabled primary call writes 0, never -1.
	LLMTierDepth int
	DurationMs   float64 // wall-clock duration (duplicate of LatencyMs kept for schema parity)
	TraceID      string  // 32-char lowercase hex; "" when no WithTraceID scope
	SpanID       string  // 16-char lowercase hex; fresh per call
	// CostUSD is the per-call cost in USD (mission-control-foundation
	// C1). 0 = not costed (legacy rows / providers without pricing);
	// writers populate it in leaf 02.
	CostUSD float64 `json:"cost_usd"`
	// TaskID attributes the call to a mission-control task; "" = no
	// task attribution (legacy rows / unattributed calls).
	TaskID string `json:"task_id"`
	// GoalID attributes the call to a mission-control goal; "" = no
	// goal attribution. A goal-only row (GoalID set, TaskID empty) is
	// valid and rolls up separately from its goal's task rows.
	GoalID string `json:"goal_id"`
	// ToolsetHash is the sha256 hex of the exact tool-declaration slice
	// offered to the model for this call (session-fidelity C-C3);
	// "" = no tools offered (e.g. warning-zone turns) or pre-feature row.
	ToolsetHash string
	// ToolCount is the number of tool declarations offered; 0 = none.
	ToolCount int
	// CostStatus labels how CostUSD was produced (session-fidelity C-D3):
	// estimated | provider_reported | unpriced | unknown. Empty is
	// normalized to unknown on write.
	CostStatus string `json:"cost_status"`
	// CostSource names the price source: models_json5 | provider | none.
	// Empty is normalized to none on write.
	CostSource string `json:"cost_source"`
}

// ToolSchemaBlob is one content-addressed tool-declaration payload stored
// in tool_schema_blobs (session-fidelity C-C3). Hash is the sha256 hex of
// JSON (the exact json.Marshal of the []llm.ToolDefinition slice passed to
// llm.WithTools); ToolCount is the number of tool definitions in JSON.
type ToolSchemaBlob struct {
	Hash      string          `json:"hash"`
	JSON      json.RawMessage `json:"json"`
	ToolCount int             `json:"tool_count"`
	CreatedAt string          `json:"created_at"`
}

func getToolSchemaBlobFrom(db *sqlx.DB, hash string) (*ToolSchemaBlob, error) {
	if hash == "" {
		return nil, nil
	}
	var (
		blob ToolSchemaBlob
		raw  []byte
	)
	err := db.QueryRow(
		`SELECT hash, json, tool_count, created_at FROM tool_schema_blobs WHERE hash = ?`,
		hash,
	).Scan(&blob.Hash, &raw, &blob.ToolCount, &blob.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get tool schema blob %s: %w", hash, err)
	}
	blob.JSON = json.RawMessage(raw)
	return &blob, nil
}

// UpsertToolSchemaBlob stores raw tool-declaration JSON under hash.
// Repeat writes for the same hash are ignored (INSERT OR IGNORE): the first
// stored payload wins, so a blob is written once per distinct hash.
func (s *Store) UpsertToolSchemaBlob(hash string, raw []byte, count int) error {
	if s == nil || s.db == nil {
		return errors.New("metrics store is nil")
	}
	if hash == "" {
		return errors.New("tool schema blob hash is empty")
	}
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO tool_schema_blobs (hash, json, tool_count, created_at)
		 VALUES (?, ?, ?, ?)`,
		hash, raw, count, migrate.IsoTime(time.Now()),
	)
	if err != nil {
		return fmt.Errorf("upsert tool schema blob %s: %w", hash, err)
	}
	return nil
}

// GetToolSchemaBlob returns the blob stored under hash, or (nil, nil) when
// the hash is unknown (the read API maps that to 404). The JSON field is
// returned verbatim.
func (s *Store) GetToolSchemaBlob(hash string) (*ToolSchemaBlob, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("metrics store is nil")
	}
	return getToolSchemaBlobFrom(s.db, hash)
}

// GetToolSchemaBlob serves the same read contract as Store.GetToolSchemaBlob
// on the read-only metrics.db fallback handle (HTTP endpoint without a wired
// provider). Unknown hashes and an unopened handle return (nil, nil).
func (r *ReadOnlyStore) GetToolSchemaBlob(hash string) (*ToolSchemaBlob, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	return getToolSchemaBlobFrom(r.db, hash)
}

// RecordLLMCall appends one LLM call to llm_calls and updates the
// model_performance rollup (per model+provider+agent within the call's
// hour bucket) so both the append-only log and the legacy rollup stay
// current. Storage failures are logged, never fatal to the caller.
func (s *Store) RecordLLMCall(record LLMCallRecord) {
	ts := record.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	isErr := 0
	if record.IsError {
		isErr = 1
	}
	if record.DurationMs == 0 {
		record.DurationMs = float64(record.LatencyMs)
	}
	// Serving-tier invariant (llm-serving-tiers TIER-1): an empty llm_tier
	// IS the disabled path, so depth/degraded must carry the disabled
	// sentinels (-1 / false), never Go's zero values — depth 0 is reserved
	// for a tier-ENABLED primary call and a 0 on a ''-tier row would be
	// indistinguishable from one. Normalizing here keeps every writer
	// (clients pass the metadata-less -1 explicitly; hand-built records
	// need not remember) consistent with the schema defaults legacy rows
	// are backfilled with.
	if record.LLMTier == "" {
		record.LLMTierDepth = -1
		record.LLMTierDegraded = false
	}
	// Cost provenance normalization (C-D3): the columns are NOT NULL with
	// the contract defaults, so zero-valued callers (hand-built records,
	// legacy writers) persist unknown/none instead of empty strings.
	if record.CostStatus == "" {
		record.CostStatus = CostStatusUnknown
	}
	if record.CostSource == "" {
		record.CostSource = CostSourceNone
	}
	_, err := s.db.Exec(
		`INSERT INTO llm_calls
			(timestamp, provider, model_id, agent_id, session_id, tokens_sent,
			 tokens_received, tokens_cached, reasoning_tokens, cache_creation_tokens,
			 error, error_message, latency_ms, ttft_ms,
			 llm_tier, llm_tier_degraded, llm_tier_depth,
			 duration, trace_id, span_id,
			 cost_usd, task_id, goal_id, toolset_hash, tool_count,
			 cost_status, cost_source)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ts.UTC().Format(time.RFC3339), record.Provider, record.ModelID, record.AgentID,
		record.SessionID, record.TokensSent, record.TokensRecv, record.TokensCached,
		record.ReasoningTokens, record.CacheCreationTokens, isErr,
		record.ErrorMessage, record.LatencyMs, record.TTFTMS,
		record.LLMTier, record.LLMTierDegraded, record.LLMTierDepth,
		record.DurationMs,
		record.TraceID, record.SpanID,
		record.CostUSD, record.TaskID, record.GoalID,
		record.ToolsetHash, record.ToolCount,
		record.CostStatus, record.CostSource,
	)
	if err != nil {
		llmCallInsertFailures.Add(1)
		s.logger.Error("failed to record llm call", "error", err,
			"provider", record.Provider, "model_id", record.ModelID)
		return
	}

	// Rollup into model_performance (hour-bucketed, per model+provider+agent)
	// via incremental UPSERT so the legacy aggregation stays usable.
	periodStart := ts.UTC().Truncate(time.Hour).Format(time.RFC3339)
	upsert := `INSERT INTO model_performance
			(model_id, provider, agent_id, total_requests, total_errors, avg_latency_ms,
			 avg_tokens_in, avg_tokens_out, period_start, period_end, updated_at)
		 VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?, strftime('%Y-%m-%dT%H:%M:%SZ','now'))
		 ON CONFLICT(model_id, provider, agent_id, period_start) DO UPDATE SET
			total_requests = total_requests + 1,
			total_errors   = total_errors + excluded.total_errors,
			avg_latency_ms = (model_performance.avg_latency_ms * model_performance.total_requests + excluded.avg_latency_ms) / (model_performance.total_requests + 1),
			avg_tokens_in  = (model_performance.avg_tokens_in  * model_performance.total_requests + excluded.avg_tokens_in)  / (model_performance.total_requests + 1),
			avg_tokens_out = (model_performance.avg_tokens_out * model_performance.total_requests + excluded.avg_tokens_out) / (model_performance.total_requests + 1),
			period_end     = excluded.period_end,
			updated_at     = strftime('%Y-%m-%dT%H:%M:%SZ','now')`
	_, err = s.db.Exec(upsert,
		record.ModelID, record.Provider, record.AgentID, isErr,
		float64(record.LatencyMs), float64(record.TokensSent), float64(record.TokensRecv),
		periodStart, ts.UTC().Format(time.RFC3339),
	)
	if err != nil {
		// Old databases keep the pre-migration UNIQUE(model_id, provider,
		// period_start) index; retry with INSERT OR REPLACE so the rollup
		// still works there (it overwrites the coarse row — acceptable on
		// legacy schemas, since llm_calls carries the full detail).
		coarse := `INSERT OR REPLACE INTO model_performance
			(model_id, provider, agent_id, total_requests, total_errors, avg_latency_ms,
			 avg_tokens_in, avg_tokens_out, period_start, period_end, updated_at)
		 VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?, strftime('%Y-%m-%dT%H:%M:%SZ','now'))`
		if _, err2 := s.db.Exec(coarse,
			record.ModelID, record.Provider, record.AgentID, isErr,
			float64(record.LatencyMs), float64(record.TokensSent), float64(record.TokensRecv),
			periodStart, ts.UTC().Format(time.RFC3339),
		); err2 != nil {
			s.logger.Error("failed to upsert model performance rollup", "error", err,
				"fallback_error", err2, "model_id", record.ModelID)
		}
	}
}

// LLMUsageRow is one aggregated window row: token sums per provider (and,
// when groupByAgent is true, per agent).
type LLMUsageRow struct {
	Provider     string  `db:"provider" json:"provider"`
	AgentID      string  `db:"agent_id" json:"agent_id"`
	Calls        int64   `db:"calls" json:"calls"`
	Errors       int64   `db:"errors" json:"errors"`
	TokensSent   int64   `db:"tokens_sent" json:"tokens_sent"`
	TokensRecv   int64   `db:"tokens_received" json:"tokens_received"`
	TokensCached int64   `db:"tokens_cached" json:"tokens_cached"`
	AvgLatencyMs float64 `db:"avg_latency_ms" json:"avg_latency_ms"`
	// AvgTTFTMs averages ONLY measured calls (ttft_ms >= 0); the -1
	// "not measured" sentinel rows never drag the average down. -1 when
	// no measured call exists in the window.
	AvgTTFTMs float64 `db:"avg_ttft_ms" json:"avg_ttft_ms"`
	// TierCalls counts only tier-attributed calls (llm_tier != '');
	// disabled-path and legacy rows (llm_tier = '') stay excluded so the
	// count means "calls the serving-tier layer attributed".
	TierCalls int64 `db:"tier_calls" json:"tier_calls"`
	// TierDegradedCalls counts tier-attributed calls where the serving
	// member was NOT the primary (llm_tier_degraded = 1).
	TierDegradedCalls int64 `db:"tier_degraded_calls" json:"tier_degraded_calls"`
}

// QueryLLMCallUsage aggregates llm_calls over a window. When groupByAgent
// is false rows are per provider (agent_id = ”); when true rows are per
// provider+agent pair. from/to bound the window (both required).
func (s *Store) QueryLLMCallUsage(from, to time.Time, groupByAgent bool) ([]LLMUsageRow, error) {
	groupExpr := "provider"
	agentExpr := "agent_id"
	if !groupByAgent {
		// Under GROUP BY provider a bare agent_id would return an
		// arbitrary group member's value; the contract for per-provider
		// mode is agent_id = "".
		agentExpr = "'' AS agent_id"
	} else {
		groupExpr = "provider, agent_id"
	}
	// groupExpr/agentExpr are built from fixed constants above, never user input.
	// avg_ttft_ms averages only MEASURED calls (ttft_ms >= 0): the -1
	// sentinel means "not measured" (non-streaming, cache hit, error),
	// not "instant", so unmeasured rows must never drag the average
	// toward 0. COALESCE keeps the -1 no-measurements contract.
	// tier_calls / tier_degraded_calls count only tier-attributed rows
	// (llm_tier != ''); the '' default = disabled path / legacy row.
	query := fmt.Sprintf(`SELECT provider, %s, COUNT(*) AS calls,
			SUM(error) AS errors,
			SUM(tokens_sent) AS tokens_sent,
			SUM(tokens_received) AS tokens_received,
			SUM(tokens_cached) AS tokens_cached,
			AVG(latency_ms) AS avg_latency_ms,
			COALESCE(AVG(CASE WHEN ttft_ms >= 0 THEN ttft_ms END), -1) AS avg_ttft_ms,
			SUM(CASE WHEN llm_tier != '' THEN 1 ELSE 0 END) AS tier_calls,
			SUM(CASE WHEN llm_tier != '' AND llm_tier_degraded THEN 1 ELSE 0 END) AS tier_degraded_calls
		FROM llm_calls
		WHERE timestamp >= ? AND timestamp <= ?
		GROUP BY %s
		ORDER BY tokens_sent DESC`, agentExpr, groupExpr) //nolint:gosec // constant expression
	var rows []LLMUsageRow
	err := s.db.Select(&rows, query,
		from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, fmt.Errorf("failed to query llm call usage: %w", err)
	}
	return rows, nil
}

// CacheStats aggregates one session's cached/uncached/output token
// accounting over its recorded llm_calls rows (contract C1).
type CacheStats struct {
	// CachedTokens is SUM(tokens_cached) across the session's calls.
	CachedTokens int64 `db:"cached_tokens"`
	// UncachedTokens is SUM(tokens_sent) - SUM(tokens_cached), floored
	// at 0 (a provider may report cached > sent on odd rows).
	UncachedTokens int64 `db:"uncached_tokens"`
	// OutputTokens is SUM(tokens_received).
	OutputTokens int64 `db:"output_tokens"`
	// Calls is the row count.
	Calls int64 `db:"calls"`
	// HitRatio is CachedTokens / (CachedTokens + UncachedTokens);
	// 0 when the denominator is 0 (no NaN).
	HitRatio float64 `db:"hit_ratio"`
}

// SessionCacheStats returns cached/uncached/output token sums and the
// hit ratio for one session over its recorded llm_calls rows.
// No rows -> zero-value CacheStats, ok=false.
func (s *Store) SessionCacheStats(sessionID string) (CacheStats, bool) {
	if sessionID == "" {
		return CacheStats{}, false
	}
	var stats CacheStats
	err := s.db.Get(&stats, `SELECT
			COALESCE(SUM(tokens_cached), 0) AS cached_tokens,
			COALESCE(SUM(tokens_sent), 0) - COALESCE(SUM(tokens_cached), 0) AS uncached_tokens,
			COALESCE(SUM(tokens_received), 0) AS output_tokens,
			COUNT(*) AS calls
		FROM llm_calls
		WHERE session_id = ?`, sessionID)
	if err != nil {
		s.logger.Error("failed to query session cache stats", "error", err,
			"session_id", sessionID)
		return CacheStats{}, false
	}
	if stats.Calls == 0 {
		return CacheStats{}, false
	}
	if stats.UncachedTokens < 0 {
		stats.UncachedTokens = 0
	}
	denom := stats.CachedTokens + stats.UncachedTokens
	if denom > 0 {
		stats.HitRatio = float64(stats.CachedTokens) / float64(denom)
	}
	return stats, true
}

// DetectCacheBreak reports whether the session's latest non-error call
// cached fewer than half the tokens of the previous call's prompt (the
// Context-Has-a-Price break detector). Fewer than two non-error rows
// yields (false, nil).
func (s *Store) DetectCacheBreak(sessionID string) (bool, error) {
	if sessionID == "" {
		return false, nil
	}
	type cacheBreakRow struct {
		TokensSent   int64 `db:"tokens_sent"`
		TokensCached int64 `db:"tokens_cached"`
	}
	var rows []cacheBreakRow
	err := s.db.Select(&rows, `SELECT tokens_sent, tokens_cached
		FROM llm_calls
		WHERE session_id = ? AND error = 0
		ORDER BY timestamp DESC, id DESC
		LIMIT 2`, sessionID)
	if err != nil {
		return false, fmt.Errorf("failed to query llm calls for cache break detection: %w", err)
	}
	if len(rows) < 2 {
		return false, nil
	}
	return rows[0].TokensCached < rows[1].TokensSent/2, nil
}

// RecordError inserts an error record for retry tracking. ctx is honored:
// a cancelled context fails the INSERT (production callers fire from the
// llm retry-scheduling path, which carries the turn ctx).
func (s *Store) RecordError(ctx context.Context, record ErrorRecord) error {
	ts := record.Timestamp
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO error_records
			(timestamp, provider, model_id, error_type, error_message,
			 limit_type, retry_attempts, final_outcome)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		ts, record.Provider, record.ModelID, record.ErrorType,
		record.ErrorMessage, record.LimitType, record.RetryAttempts,
		record.FinalOutcome,
	)
	if err != nil {
		s.logger.Error("failed to record error", "error", err,
			"provider", record.Provider, "model_id", record.ModelID)
	}
	return err
}

// RecordResponseQuality inserts a response quality analysis result.
func (s *Store) RecordResponseQuality(_ context.Context, quality ResponseQuality, taskID, agentID, messageID string) error {
	var parseErrors string
	if len(quality.ParseErrors) > 0 {
		parseErrors = strings.Join(quality.ParseErrors, "; ")
	}

	_, err := s.db.Exec(
		`INSERT INTO response_quality
			(task_id, agent_id, message_id, is_well_formed, parse_errors,
			 has_code_blocks, has_explanations, is_lazy, lazy_reason,
			 token_count, code_token_pct)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, agentID, messageID, quality.WellFormed, parseErrors,
		quality.HasCodeBlocks, quality.HasExplanations, quality.IsLazy,
		quality.LazyReason, quality.TokenCount, quality.CodeTokenPct,
	)
	if err != nil {
		s.logger.Error("failed to record response quality", "error", err,
			"task_id", taskID, "agent_id", agentID)
	}
	return err
}

// DispatchEntry captures a single dispatch routing decision for the audit log.
type DispatchEntry struct {
	SessionID        string  `json:"session_id" db:"session_id"`
	InputSummary     string  `json:"input_summary" db:"input_summary"`
	IntentType       string  `json:"intent_type" db:"intent_type"`
	AgentID          string  `json:"agent_id" db:"agent_id"`
	Confidence       float64 `json:"confidence" db:"confidence"`
	ClassifierMethod string  `json:"classifier_method" db:"classifier_method"`
	HandlerCase      string  `json:"handler_case" db:"handler_case"`
	TaskID           string  `json:"task_id" db:"task_id"`
	HasParts         bool    `json:"has_parts" db:"-"`
	HasPartsInt      int     `json:"-" db:"has_parts"`
	Error            string  `json:"error" db:"error"`

	// Outcome-loop columns (classifier-observability S1). InputHash is the
	// salted digest join/dedup key; InputSummary is the bounded (200 chars),
	// sanitized input text persisted for the dispatch-evidence surface
	// (C5, 02-routing/02). Model is the classifier LLM provenance ("" for
	// deterministic doors). Margin is the Door-1 kNN margin; NULL when the
	// dispatch did not come from Door 1. Outcome/corrected_agent are
	// written by the capture layer; rows start 'pending'.
	InputHash      string   `json:"input_hash" db:"input_hash"`
	Model          string   `json:"model" db:"model"`
	Margin         *float64 `json:"margin,omitempty" db:"margin"`
	TurnNo         int      `json:"turn_no" db:"turn_no"`
	Outcome        string   `json:"outcome" db:"outcome"`
	CorrectedAgent string   `json:"corrected_agent,omitempty" db:"corrected_agent"`

	// TurnID is the terminal-turn join key (C5, 02-routing/02). Legacy
	// rows carry '' and readers COALESCE; query surfaces may synthesize
	// a deterministic fallback key (task_id / session+turn_no) for rows
	// recorded before the column existed.
	TurnID string `json:"turn_id" db:"turn_id"`
}

// RecordDispatch inserts a dispatch routing decision into the audit log.
// InputSummary is persisted bounded (200 runes) for the dispatch-evidence
// surface (C5); callers sanitize secret-shaped text before recording.
func (s *Store) RecordDispatch(entry DispatchEntry) {
	hasParts := 0
	if entry.HasParts {
		hasParts = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO dispatch_log
			(session_id, input_summary, intent_type, agent_id, confidence,
			 classifier_method, handler_case, task_id, has_parts, error,
			 input_hash, model, margin, turn_no, outcome, corrected_agent, turn_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.SessionID, truncateRunes(entry.InputSummary, dispatchInputSummaryLimit),
		entry.IntentType, entry.AgentID,
		entry.Confidence, entry.ClassifierMethod, entry.HandlerCase,
		entry.TaskID, hasParts, entry.Error,
		entry.InputHash, entry.Model, entry.Margin, entry.TurnNo,
		entry.Outcome, entry.CorrectedAgent, entry.TurnID,
	)
	if err != nil {
		s.logger.Error("failed to record dispatch", "error", err, "session", entry.SessionID)
	}
}

// dispatchInputSummaryLimit bounds the persisted input summary (C5: the
// evidence surface shows what was routed, never an unbounded prompt dump).
const dispatchInputSummaryLimit = 200

// truncateRunes caps s at n runes, preserving UTF-8 boundaries.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// CountDispatchRows returns the number of dispatch_log rows recorded for a
// session. Used by the dispatcher to assign per-session turn numbers
// (turn_no = count + 1); the count is index-backed (idx_dispatch_log_session)
// and session rows are bounded by the 30-day retention purge.
func (s *Store) CountDispatchRows(sessionID string) int {
	var count int
	if err := s.db.Get(&count, `SELECT COUNT(*) FROM dispatch_log WHERE session_id = ?`, sessionID); err != nil {
		s.logger.Error("failed to count dispatch rows", "error", err, "session", sessionID)
		return 0
	}
	return count
}

// ResolvePendingOutcome implements the re-route detector (classifier-outcome-loop
// leaf 03, Signal A). It resolves the most recent pending dispatch_log row for
// the session that came from a real classifier (classifier_method != ” and
// turn_no < turnNo):
//
//   - agentID != row.agent_id AND (turnNo - row.turn_no) <= window
//     -> outcome='corrected', corrected_agent=agentID (user likely re-asked;
//     the agent switch within the window is the proxy signal)
//   - otherwise -> outcome='ok'
//
// Exactly one prior row is resolved per dispatch -- the latest one. Older
// pending rows remain pending by design; the nightly harvest treats stale
// pending as excluded-from-denominator. An empty agentID (non-classified
// current dispatch: agent comparison is meaningless) can resolve the prior row
// to 'ok' only -- it never marks 'corrected'. No prior row is a no-op.
//
// Returns the resolved outcome ("ok", "corrected", or "" when no row was
// resolved) so callers can feed the resolved value into temporal
// consumers such as the burst detector (issue #43) without re-reading
// the row.
func (s *Store) ResolvePendingOutcome(sessionID string, turnNo int, agentID string, window int) (string, error) {
	var row struct {
		ID      int    `db:"id"`
		AgentID string `db:"agent_id"`
		TurnNo  int    `db:"turn_no"`
	}
	err := s.db.Get(&row,
		`SELECT id, agent_id, turn_no FROM dispatch_log
		 WHERE session_id = ? AND outcome = 'pending'
		   AND classifier_method != '' AND turn_no < ?
		 ORDER BY id DESC LIMIT 1`,
		sessionID, turnNo,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil // no prior pending classified row: no-op
		}
		return "", fmt.Errorf("failed to find pending dispatch outcome for session %s: %w", sessionID, err)
	}

	if agentID != "" && row.AgentID != agentID && (turnNo-row.TurnNo) <= window {
		if _, err := s.db.Exec(
			`UPDATE dispatch_log SET outcome = 'corrected', corrected_agent = ? WHERE id = ?`,
			agentID, row.ID,
		); err != nil {
			return "", fmt.Errorf("failed to mark corrected dispatch outcome (session %s): %w", sessionID, err)
		}
		return "corrected", nil
	}

	if _, err := s.db.Exec(
		`UPDATE dispatch_log SET outcome = 'ok' WHERE id = ?`,
		row.ID,
	); err != nil {
		return "", fmt.Errorf("failed to mark ok dispatch outcome (session %s): %w", sessionID, err)
	}
	return "ok", nil
}

// MarkTaskFailedReplan flips the pending dispatch_log rows for a task to
// 'failed_replan' (classifier-outcome-loop leaf 03, Signal B). Called from the
// two failure/replan sites: tactical step-failure escalation and the strategic
// planner's fallback-steps degradation. Only pending rows are affected; rows
// already resolved by Signal A stay as-is.
func (s *Store) MarkTaskFailedReplan(taskID string) error {
	if _, err := s.db.Exec(
		`UPDATE dispatch_log SET outcome = 'failed_replan' WHERE task_id = ? AND outcome = 'pending'`,
		taskID,
	); err != nil {
		return fmt.Errorf("failed to mark failed_replan for task %s: %w", taskID, err)
	}
	return nil
}

// QueryDispatchLog returns recent dispatch entries, most recent first.
// If limit <= 0, defaults to 100.
func (s *Store) QueryDispatchLog(limit int) ([]DispatchEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	var entries []DispatchEntry
	err := s.db.Select(&entries,
		`SELECT session_id, input_summary, intent_type, agent_id, confidence,
		        classifier_method, handler_case, task_id, has_parts, error,
		        input_hash, model, margin, turn_no, outcome, corrected_agent
		 FROM dispatch_log ORDER BY id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query dispatch log: %w", err)
	}
	for i := range entries {
		entries[i].HasParts = entries[i].HasPartsInt != 0
	}
	return entries, nil
}

// QueryDispatchLogBySession returns dispatch entries for a specific session,
// most recent first. limit caps the result count (default 100 if non-positive).
func (s *Store) QueryDispatchLogBySession(sessionID string, limit int) ([]DispatchEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	var entries []DispatchEntry
	err := s.db.Select(&entries,
		`SELECT session_id, input_summary, intent_type, agent_id, confidence,
		        classifier_method, handler_case, task_id, has_parts, error,
		        input_hash, model, margin, turn_no, outcome, corrected_agent,
		        COALESCE(turn_id, '') AS turn_id
		 FROM dispatch_log
		 WHERE session_id = ?
		 ORDER BY id DESC
		 LIMIT ?`,
		sessionID, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to query dispatch log by session: %w", err)
	}
	for i := range entries {
		entries[i].HasParts = entries[i].HasPartsInt != 0
	}
	return entries, nil
}

// GetLiveMetrics returns current live metrics snapshot.
func (s *Store) GetLiveMetrics() (*LiveMetricsSnapshot, error) {
	metrics := &LiveMetricsSnapshot{
		Timestamp: time.Now(),
		Metadata:  make(map[string]any),
	}

	// Get active agents (count distinct agent_id tags in last minute)
	query := `
	SELECT COUNT(DISTINCT json_extract(tags, '$.agent_id'))
	FROM metrics_live
	WHERE metric_name = 'agent.active'
	AND julianday(timestamp) > julianday('now', '-1 minute')
	`
	err := s.db.QueryRow(query).Scan(&metrics.ActiveAgents)
	if err != nil {
		metrics.ActiveAgents = 0
	}

	// Get requests per second (count requests in last second)
	query = `
	SELECT COUNT(*) FROM metrics_live
	WHERE metric_name = 'request.count'
	AND julianday(timestamp) > julianday('now', '-1 second')
	`
	var reqCount int
	err = s.db.QueryRow(query).Scan(&reqCount)
	if err == nil {
		metrics.RequestsPerSec = float64(reqCount)
	}

	// Get token usage rate (sum tokens in last minute / 60)
	query = `
	SELECT COALESCE(SUM(value), 0) FROM metrics_live
	WHERE metric_name IN ('tokens.input', 'tokens.output')
	AND julianday(timestamp) > julianday('now', '-1 minute')
	`
	var tokenSum float64
	err = s.db.QueryRow(query).Scan(&tokenSum)
	if err == nil {
		metrics.TokenUsageRate = tokenSum / 60.0
	}

	// Get queue depth (last value)
	query = `
	SELECT value FROM metrics_live
	WHERE metric_name = 'queue.depth'
	ORDER BY julianday(timestamp) DESC LIMIT 1
	`
	err = s.db.QueryRow(query).Scan(&metrics.QueueDepth)
	if err != nil {
		metrics.QueueDepth = 0
	}

	// Get model failover events (count in last hour)
	query = `
	SELECT COUNT(*) FROM events
	WHERE event_type = 'model.failover'
	AND julianday(timestamp) > julianday('now', '-1 hour')
	`
	err = s.db.QueryRow(query).Scan(&metrics.ModelFailovers)
	if err != nil {
		metrics.ModelFailovers = 0
	}

	// llm_call insert failures (issue #226 / bughunt B-08): the expvar
	// "metrics.llm_call_insert_failures" is registered but never served
	// (no /debug/vars endpoint exists in this daemon), so the counter was
	// reachable only in-process. Expose it on the live-metrics surface —
	// the snapshot GetLiveMetrics serves and SubscribeMetrics relays — so
	// a swallowed insert is operator-visible. Read AFTER Close too: the
	// expvar outlives the DB handle.
	metrics.LLMCallInsertFailures = int(llmCallInsertFailures.Value())

	return metrics, nil
}

// LiveMetricsSnapshot represents a point-in-time metrics snapshot.
type LiveMetricsSnapshot struct {
	Timestamp      time.Time `json:"timestamp"`
	ActiveAgents   int       `json:"active_agents"`
	RequestsPerSec float64   `json:"requests_per_sec"`
	TokenUsageRate float64   `json:"token_usage_rate"`
	QueueDepth     int       `json:"queue_depth"`
	ModelFailovers int       `json:"model_failovers"`
	// LLMCallInsertFailures mirrors the expvar
	// "metrics.llm_call_insert_failures" (RecordLLMCall inserts that
	// failed and were swallowed — bughunt B-08). Cumulative since process
	// start; exposed here because no expvar HTTP handler is mounted.
	LLMCallInsertFailures int            `json:"llm_call_insert_failures"`
	Metadata              map[string]any `json:"metadata,omitempty"`
}

// GetHistoricalMetrics returns historical metrics for a time range.
// The ctx allows cancellation of long-running historical queries.
func (s *Store) GetHistoricalMetrics(ctx context.Context, from, to time.Time, resolution string) ([]MetricPoint, error) {
	var query string

	switch resolution {
	case "minute":
		query = `
		SELECT timestamp AS timestamp, metric_name AS name, value, tags
		FROM metrics_live
		WHERE julianday(timestamp) BETWEEN julianday(?) AND julianday(?)
		ORDER BY julianday(timestamp) ASC
		`
	case "hour":
		query = `
		SELECT hour AS timestamp, metric_name AS name, avg_value AS value, '' AS tags
		FROM metrics_hourly
		WHERE julianday(hour) BETWEEN julianday(?) AND julianday(?)
		ORDER BY julianday(hour) ASC
		`
	case "day", "week":
		query = `
		SELECT date(hour) AS timestamp, metric_name AS name, avg_value AS value, '' AS tags
		FROM metrics_hourly
		WHERE julianday(hour) BETWEEN julianday(?) AND julianday(?)
		ORDER BY julianday(hour) ASC
		`
	default:
		query = `
		SELECT hour AS timestamp, metric_name AS name, avg_value AS value, '' AS tags
		FROM metrics_hourly
		WHERE julianday(hour) BETWEEN julianday(?) AND julianday(?)
		ORDER BY julianday(hour) ASC
		`
	}

	// Parse-based BETWEEN on both sides: metrics_live.timestamp is RFC3339
	// UTC (metricsTimeLayout) while legacy rows/metrics_hourly.hour use the
	// space DATETIME shape; textual BETWEEN across the two drops same-day
	// rows (' ' < 'T'). Binding the canonical layout and letting julianday
	// parse the stored column keeps the window precision-independent.
	rows, err := s.db.QueryxContext(ctx, query,
		from.UTC().Format(metricsTimeLayout), to.UTC().Format(metricsTimeLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []MetricPoint
	for rows.Next() {
		// metricRow is a scan-only struct matching the aliased SQL columns.
		type metricRow struct {
			Timestamp time.Time `db:"timestamp"`
			Name      string    `db:"name"`
			Value     float64   `db:"value"`
			Tags      string    `db:"tags"`
		}
		var r metricRow
		if err := rows.StructScan(&r); err != nil {
			continue
		}

		point := MetricPoint{
			Timestamp: r.Timestamp,
			Name:      r.Name,
			Value:     r.Value,
		}
		if r.Tags != "" {
			_ = json.Unmarshal([]byte(r.Tags), &point.Tags)
		}

		points = append(points, point)
	}

	return points, rows.Err()
}

// MetricPoint represents a single metric data point.
type MetricPoint struct {
	Timestamp time.Time         `json:"timestamp" db:"timestamp"`
	Name      string            `json:"name" db:"metric_name"`
	Value     float64           `json:"value" db:"value"`
	Tags      map[string]string `json:"tags,omitempty" db:"-"`
}

// PromptSectionCompositionRow is one per-section prompt-composition
// aggregate (issue #193 measurement step): per section name over a query
// window, the number of recorded assemblies, and the avg/max byte size of
// the section body. EstTokens applies the chars/4 token-estimate margin
// (same len/4 shape as the loop's inline estimates) so the aggregate reads
// directly as an approximate token count.
type PromptSectionCompositionRow struct {
	Section   string  `json:"section"`
	Count     int     `json:"count"`
	AvgBytes  float64 `json:"avg_bytes"`
	MaxBytes  float64 `json:"max_bytes"`
	EstTokens float64 `json:"est_tokens"` // AvgBytes / 4
}

// QueryPromptSectionComposition aggregates the per-section prompt
// telemetry (metric agent.prompt_section.bytes, emitted by
// AgentLoop.recordPromptSections into metrics_live) over the [from, to]
// window: one row per section with count / avg / max bytes plus the
// chars/4 token estimate. This is the read surface for the issue #193
// ambient-context rewiring baseline — the daemon RPC server is the natural
// wiring seam (same posture as RegisterDispatchHandlers), left unwired
// here on purpose; nothing needs it until the rewiring decision lands.
// Window bounds are parse-based (julianday on both sides) over the canonical
// metricsTimeLayout (RFC3339 UTC), so legacy space-DATETIME rows classify
// identically.
func (s *Store) QueryPromptSectionComposition(from, to time.Time) ([]PromptSectionCompositionRow, error) {
	rows, err := s.db.Queryx(`
		SELECT json_extract(tags, '$.section') AS section,
		       COUNT(*)     AS count,
		       AVG(value)   AS avg_bytes,
		       MAX(value)   AS max_bytes
		FROM metrics_live
		WHERE metric_name = 'agent.prompt_section.bytes'
		  AND julianday(timestamp) BETWEEN julianday(?) AND julianday(?)
		  AND json_extract(tags, '$.section') IS NOT NULL
		GROUP BY json_extract(tags, '$.section')
		ORDER BY max_bytes DESC`,
		from.UTC().Format(metricsTimeLayout), to.UTC().Format(metricsTimeLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PromptSectionCompositionRow
	for rows.Next() {
		var r PromptSectionCompositionRow
		if err := rows.Scan(&r.Section, &r.Count, &r.AvgBytes, &r.MaxBytes); err != nil {
			continue
		}
		r.EstTokens = r.AvgBytes / 4 // chars/4 margin
		out = append(out, r)
	}
	return out, rows.Err()
}

// Close closes the metrics store. Safe to call multiple times.
func (s *Store) Close() error {
	var dbErr error
	s.closeOnce.Do(func() {
		close(s.stopChan)
		// Join the background loops BEFORE the final flush so Close's
		// own work can never run concurrently with a live flushLoop /
		// aggregationLoop (bughunt 2026-09-05: unjoined loops raced the
		// deferred closeOnce path under -race stress). After stopChan
		// closes both loops do at most one final flush and exit.
		s.loopWG.Wait()
		// Final flush
		s.flush()
		// Wait for any in-flight notifySubscribers goroutines spawned
		// by flush() to finish before closing the DB to prevent reads
		// against a closed handle (S6-14).
		s.notifyWG.Wait()
		// Checkpoint the WAL before closing so that any data still in
		// the write-ahead log is flushed to the main DB file. Ignore
		// errors — if the checkpoint fails, closing the connection will
		// still trigger SQLite's automatic checkpoint. This is belt-and-
		// suspenders and mainly matters when other connections share the
		// same DB file (e.g. TaskCollector).
		_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE);")
		dbErr = s.db.Close()
	})
	return dbErr
}

// expandPath expands ~ to the home directory.
// Compile-time assertion that Store implements io.Closer.
var _ io.Closer = (*Store)(nil)

func expandPath(path string) string {
	if path == "" || path[0] != '~' {
		return path
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		if u, err := user.Current(); err == nil {
			homeDir = u.HomeDir
		} else {
			return path
		}
	}

	if path == "~" {
		return homeDir
	}
	return filepath.Join(homeDir, path[2:])
}

// GetEvents returns recent events.
func (s *Store) GetEvents(limit int, severity string) ([]Event, error) {
	query := `
	SELECT timestamp, event_type, severity, message, context
	FROM events
	`

	args := []any{}
	if severity != "" {
		query += " WHERE severity = ?"
		args = append(args, severity)
	}

	query += " ORDER BY timestamp DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Queryx(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []Event
	for rows.Next() {
		// eventRow is a scan-only struct matching the raw SQL columns.
		type eventRow struct {
			Timestamp time.Time `db:"timestamp"`
			EventType string    `db:"event_type"`
			Severity  string    `db:"severity"`
			Message   string    `db:"message"`
			Context   string    `db:"context"`
		}
		var r eventRow
		if err := rows.StructScan(&r); err != nil {
			continue
		}

		event := Event{
			Timestamp: r.Timestamp,
			EventType: r.EventType,
			Severity:  r.Severity,
			Message:   r.Message,
		}
		if r.Context != "" {
			_ = json.Unmarshal([]byte(r.Context), &event.Context)
		}

		events = append(events, event)
	}

	return events, rows.Err()
}

// Event represents a logged event.
type Event struct {
	Timestamp time.Time      `json:"timestamp" db:"timestamp"`
	EventType string         `json:"event_type" db:"event_type"`
	Severity  string         `json:"severity" db:"severity"`
	Message   string         `json:"message" db:"message"`
	Context   map[string]any `json:"context,omitempty" db:"-"`
}

// ModelPerformanceRecord represents aggregated model performance metrics.
type ModelPerformanceRecord struct {
	ID            int64   `db:"id" json:"id"`
	ModelID       string  `db:"model_id" json:"model_id"`
	Provider      string  `db:"provider" json:"provider"`
	AgentID       string  `db:"agent_id" json:"agent_id"`
	TotalRequests int     `db:"total_requests" json:"total_requests"`
	TotalErrors   int     `db:"total_errors" json:"total_errors"`
	AvgLatencyMs  float64 `db:"avg_latency_ms" json:"avg_latency_ms"`
	AvgTokensIn   float64 `db:"avg_tokens_in" json:"avg_tokens_in"`
	AvgTokensOut  float64 `db:"avg_tokens_out" json:"avg_tokens_out"`
	PeriodStart   string  `db:"period_start" json:"period_start"`
	PeriodEnd     string  `db:"period_end" json:"period_end"`
	UpdatedAt     string  `db:"updated_at" json:"updated_at"`
}

// ErrorRecord represents an error record for retry tracking.
type ErrorRecord struct {
	ID            int64  `db:"id" json:"id"`
	Timestamp     string `db:"timestamp" json:"timestamp"`
	Provider      string `db:"provider" json:"provider"`
	ModelID       string `db:"model_id" json:"model_id"`
	ErrorType     string `db:"error_type" json:"error_type"`
	ErrorMessage  string `db:"error_message" json:"error_message"`
	LimitType     string `db:"limit_type" json:"limit_type,omitempty"`
	RetryAttempts int    `db:"retry_attempts" json:"retry_attempts"`
	FinalOutcome  string `db:"final_outcome" json:"final_outcome"`
}

// SubscribeMetrics returns a channel for receiving metric updates.
// The returned stop function must be called to unsubscribe and close the channel.
func (s *Store) SubscribeMetrics() (ch <-chan *LiveMetricsSnapshot, stop func()) {
	rawCh := make(chan *LiveMetricsSnapshot, 10)
	ch = rawCh

	s.subMu.Lock()
	s.subscribers[rawCh] = struct{}{}
	s.subMu.Unlock()

	var stopOnce sync.Once
	stop = func() {
		s.subMu.Lock()
		delete(s.subscribers, rawCh)
		s.subMu.Unlock()
		stopOnce.Do(func() { close(rawCh) })
	}

	return ch, stop
}

// GetAverageStepDuration returns the average duration per step for similar tasks.
// Returns 0 if no historical data is available.
func (s *Store) GetAverageStepDuration(agentType string) time.Duration {
	query := `
	SELECT AVG(value) FROM metrics_live
	WHERE metric_name = 'step.duration'
	AND json_extract(tags, '$.agent_type') = ?
	AND julianday(timestamp) > julianday('now', '-24 hours')
	`
	var avgSecs float64
	err := s.db.QueryRow(query, agentType).Scan(&avgSecs)
	if err != nil || avgSecs <= 0 {
		return 0
	}
	return time.Duration(avgSecs * float64(time.Second))
}

// notifySubscribers sends a snapshot to all subscribers.
func (s *Store) notifySubscribers() {
	s.subMu.RLock()
	if len(s.subscribers) == 0 {
		s.subMu.RUnlock()
		return
	}
	subs := make([]chan *LiveMetricsSnapshot, 0, len(s.subscribers))
	for ch := range s.subscribers {
		subs = append(subs, ch)
	}
	s.subMu.RUnlock()

	snapshot, err := s.GetLiveMetrics()
	if err != nil {
		return
	}

	for _, ch := range subs {
		select {
		case ch <- snapshot:
		default:
			// Skip if channel buffer is full
		}
	}
}
