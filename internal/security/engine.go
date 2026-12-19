package security

import (
	"context"
	"encoding/json"
	"github.com/bhodgens/meept/internal/pathutil"
	pkgsecurity "github.com/bhodgens/meept/pkg/security"
	"maps"
	"time"

	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/config"
	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite" // sqlite3 driver registration
)

// compiledPattern holds a pre-compiled regex pattern with metadata.
type compiledPattern struct {
	Pattern     *regexp.Regexp
	RiskLevel   RiskLevel
	Category    string
	Description string
	Immutable   bool
}

// Engine is the SQLite-backed security decision engine.
type Engine struct {
	mu                sync.RWMutex
	db                *sqlx.DB
	dbPath            string // expanded DB file path (WAL sidecar tightening)
	config            *config.SecurityConfig
	homeDir           string
	compiledCommands  []compiledPattern
	compiledFinancial []*regexp.Regexp
	logger            *slog.Logger
	fenceChecker      *FenceChecker

	// permissionTable is the optional declarative shell permission table
	// ([security.shell_permissions]). When set, shell_execute commands are
	// matched against it BEFORE tirith pattern scanning: deny short-circuits
	// blocked; ask routes to the existing confirmation flow; allow proceeds
	// but scanning still runs (defense-in-depth). No match -> unchanged path.
	permissionTable *PermissionTable

	// preExecCheckers maps employee/agent IDs to their PreExecChecker.
	// Guarded by mu. The checker's Check method is invoked while mu is
	// held as RLock, so implementations MUST NOT call back into Engine
	// methods that acquire mu. See PreExecChecker interface doc.
	preExecCheckers map[string]PreExecChecker

	// gateAskCapture is the leaf-02 chokepoint-2 capture sink
	// (jev-command-gate, Contract C4). Nil = capture disabled; every call
	// site nil-guards. The Ask arm happens under RLock, so the sink's
	// PermissionTableAsk MUST stay memory-only (see GateAskCapture doc).
	gateAskCapture GateAskCapture
}

// NewEngine creates a new security engine with the given database path.
func NewEngine(dbPath string, cfg *config.SecurityConfig, logger *slog.Logger) (*Engine, error) {
	if logger == nil {
		logger = slog.Default()
	}

	// Expand home directory
	if strings.HasPrefix(dbPath, "~") {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get home directory: %w", err)
		}
		dbPath = filepath.Join(homeDir, dbPath[2:])
	}

	// Ensure directory exists.
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("failed to create database directory: %w", err)
	}
	// MkdirAll applies the mode only to dirs it CREATES; repair pre-existing
	// (bughunt 2026-11-07 infra-fixes F-2 class).
	_ = os.Chmod(dir, 0o700) //nolint:errcheck // best-effort tighten

	// Pre-create/tighten the DB file before sql.Open: engine rows carry
	// permission overrides and gate decisions, so the file must never be
	// world-readable between create and first write (same contract as
	// gatecapture 39dfb0ca / orchestrator initAuditDB).
	if f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Close() //nolint:errcheck // existence+mode pin; sql.Open re-opens
	}
	_ = os.Chmod(dbPath, 0o600) //nolint:errcheck // best-effort tighten

	sqlDB, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)") // modernc _pragma form (bughunt 2026-11-07)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	// SQLite only supports one writer at a time. Constraining the pool to a
	// single connection prevents SQLITE_BUSY from concurrent writes routed
	// through different C-level sqlite3 connections in the pool.
	sqlDB.SetMaxOpenConns(1)
	db := sqlx.NewDb(sqlDB, "sqlite")

	// Get home directory for path expansion
	homeDir := ""
	if u, err := user.Current(); err == nil {
		homeDir = u.HomeDir
	}

	e := &Engine{
		db:              db,
		dbPath:          dbPath,
		config:          cfg,
		homeDir:         homeDir,
		logger:          logger,
		preExecCheckers: make(map[string]PreExecChecker),
	}

	if err := e.initialize(); err != nil {
		db.Close()
		return nil, err
	}

	return e, nil
}

// initialize creates the schema and seeds default rules.
func (e *Engine) initialize() error {
	if err := e.createSchema(); err != nil {
		return fmt.Errorf("failed to create schema: %w", err)
	}

	if err := e.seedDefaults(); err != nil {
		return fmt.Errorf("failed to seed defaults: %w", err)
	}

	// Leaf 07 (20261218-review-hardening, finding E): the seeded
	// send_message rule now carries requires_confirmation=1 (Medium +
	// confirm, matching the file_delete shape). seedDefaults above is
	// INSERT OR IGNORE, so an existing database keeps its pre-leaf row
	// untouched — fresh installs alone would get the flag. This targeted
	// UPDATE closes that gap, following the precedent of the #224
	// decision_log timestamp backfill below (an open-time, idempotent,
	// best-effort data fix in initialize()).
	//
	// Scope guard: the WHERE claims ONLY rows still shaped exactly like
	// the old seed (medium risk, confirm=0, immutable=0, the seed
	// description verbatim). An operator who edited the row — raised or
	// lowered risk, changed the text, or (via an older binary) left the
	// flag set — does not match and keeps their override; the row stays
	// mutable (immutable=0) so operators can still turn confirmation back
	// off. Idempotent: once bumped, requires_confirmation=1 never matches
	// again.
	const sendConfirmSeedBump = `UPDATE tool_rules
		SET requires_confirmation = 1,
		    updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		WHERE tool_name = 'send_message'
		  AND action = 'send_message'
		  AND risk_level = ?
		  AND requires_confirmation = 0
		  AND immutable = 0
		  AND description = 'Send a message to a user or external service'`
	if res, err := e.db.DB.ExecContext(context.Background(), sendConfirmSeedBump, int(RiskMedium)); err != nil {
		e.logger.Warn("security engine: send_message seed confirmation bump failed", "error", err)
	} else if n, err := res.RowsAffected(); err == nil && n > 0 {
		e.logger.Info("security engine: send_message seed rule upgraded to requires_confirmation", "rows", n)
	}

	// #224 (the #198 follow-up, DDL-side variant): the decision_log
	// timestamp DDL DEFAULT emits strftime %f (always 3 fraction
	// digits) while legacy Go writers/cutoffs rendered whole-second
	// time.RFC3339 ("...:05Z") or variable-width RFC3339Nano — mixed
	// widths inside one lexically-compared column (ORDER BY timestamp
	// DESC, WHERE timestamp >= / <). The canonical shape here is the
	// DDL's own all-3-digit .mmm form; pad the legacy whole-second and
	// Nano rows to it once.
	//
	// WHY NOT migrate.BackfillFixedWidthTimestamps: that helper pads to
	// the 9-fraction-digit IsoTime shape, which would RE-MIX widths
	// against the DDL DEFAULT's 3-digit rows (.183100000Z lexically
	// sorts below the earlier-instant .183Z — the same defect class).
	// The padding must land on EXACTLY the shape the live writer
	// (the DDL DEFAULT) emits, so the UPDATE below rewrites every
	// non-.mmm timestamp to its ms-floor .mmm rendering. Idempotent:
	// the WHERE keeps only shapes whose 20th char is not '.' (no
	// fraction) or whose fraction is not exactly 3 digits; .mmm rows
	// (including the fresh DDL writes) never match. D-05 (bughunt
	// 2026-12-04): the WHERE additionally claims OFFSET-BEARING legacy
	// rows ('...-07:00' / '+05:30' suffixes — e.g. the pre-e8f9c7453
	// PurgeOldEntries writer which formatted time.Now() without .UTC()).
	// Those rows are NOT padded in place: their local-time digits would
	// mis-window against every Z-shaped cutoff by the full offset (a
	// 17:00Z instant stored as 10:00:00-07:00 sorts below a 17:00:00.000Z
	// cutoff and drops out of QueryHistory Since windows). Instead they
	// are REWRITTEN to UTC first (SQLite's strftime 'utc' modifier is a
	// true instant conversion, verified for negative and half-hour
	// offsets), then carried through the same .mmm pad the Z rows take,
	// so the whole table lands on the single UTC .mmm vocabulary the
	// writer (DDL DEFAULT) and cutoffs render.
	//
	// Idempotency unchanged: a UTC-converted row is Z-suffixed .mmm, which
	// never matches any WHERE branch again; offset rows not shaped
	// '...TSS(.frac)?±HH:MM' (malformed) stay untouched. Best-effort: a
	// failed pad must not brick the engine open (fresh writes are
	// canonical through the DDL default).
	pad := `UPDATE decision_log SET timestamp = CASE
		WHEN substr(timestamp, length(timestamp), 1) IN ('Z', 'z') THEN
			CASE
				WHEN substr(timestamp, 20, 1) = 'Z' THEN
					substr(timestamp, 1, 19) || '.000Z'
				ELSE
					substr(timestamp, 1, 20)
						|| substr(substr(timestamp, 21, length(timestamp) - 21) || '000', 1, 3)
						|| 'Z'
			END
		WHEN timestamp GLOB '*[+-][0-9][0-9]:[0-9][0-9]'
			AND substr(timestamp, 11, 1) = 'T' THEN
			CASE
				WHEN substr(timestamp, 20, 1) = '.' THEN
					substr(strftime('%Y-%m-%dT%H:%M:%S', timestamp, 'utc'), 1, 19)
						|| '.'
						|| substr(substr(timestamp, 21, length(timestamp) - 26) || '000', 1, 3)
						|| 'Z'
				ELSE
					strftime('%Y-%m-%dT%H:%M:%S', timestamp, 'utc') || '.000Z'
			END
		ELSE timestamp
	END
	WHERE timestamp IS NOT NULL AND timestamp != '' AND length(timestamp) != 24
		AND substr(timestamp, 11, 1) = 'T'
		AND (
			substr(timestamp, length(timestamp), 1) = 'Z'
			OR timestamp GLOB '*[+-][0-9][0-9]:[0-9][0-9]'
		)
		AND (substr(timestamp, 20, 1) = '.' OR substr(timestamp, 20, 1) = 'Z'
			OR timestamp GLOB '*[+-][0-9][0-9]:[0-9][0-9]')`
	if res, err := e.db.DB.ExecContext(context.Background(), pad); err != nil {
		e.logger.Warn("security engine: decision_log timestamp padding failed", "error", err)
	} else if n, err := res.RowsAffected(); err == nil && n > 0 {
		e.logger.Info("security engine: decision_log timestamps padded", "rows", n)
	}

	// WAL sidecars (-wal/-shm) only exist once the first write activates
	// WAL, and SQLite creates them 0644. Tighten after schema+seed, not
	// before sql.Open (bughunt 2026-11-07 infra-fixes F-1 class).
	if dbPath := e.dbPath; dbPath != "" {
		for _, suffix := range []string{"-wal", "-shm"} {
			p := dbPath + suffix
			if _, statErr := os.Stat(p); statErr == nil {
				_ = os.Chmod(p, 0o600) //nolint:errcheck // best-effort tighten
			}
		}
	}

	if err := e.compilePatterns(); err != nil {
		return fmt.Errorf("failed to compile patterns: %w", err)
	}

	e.logger.Info("SecurityEngine initialized", "db", e.db)
	return nil
}

// SetPermissionTable installs the declarative shell permission table.
// Pass nil to disable. The typed-nil guard prevents accidental
// interface-nil assignment (table is a pointer type).
func (e *Engine) SetPermissionTable(pt *PermissionTable) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.permissionTable = pt
}

// SetGateAskCapture attaches the leaf-02 chokepoint-2 capture sink
// (satisfied by *gatecapture.Store). Nil clears - capture is strictly
// opt-in and its absence never changes engine behavior.
func (e *Engine) SetGateAskCapture(c GateAskCapture) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.gateAskCapture = c
}

// checkShellPermissionTable evaluates the declarative permission table for a
// shell command. Returns nil when the table is unset or no prefix matched —
// in that case the existing evaluation path proceeds unchanged.
func (e *Engine) checkShellPermissionTable(command string) *Decision {
	if e.permissionTable == nil || command == "" {
		return nil
	}
	decision, prefix, ok := e.permissionTable.Evaluate(command)
	if !ok {
		return nil
	}
	switch decision {
	case ShellActionDeny:
		return &Decision{
			Allowed:    false,
			Reason:     "command denied by shell permission table rule: " + prefix,
			RiskLevel:  RiskCritical,
			RuleSource: "shell_permission_table",
		}
	case ShellActionAsk:
		// CHOKEPOINT 2 ARM (jev-command-gate leaf 02, Contract C4): the
		// permission-table ask routed to the confirmation flow. Arming is
		// MEMORY-ONLY (this runs under mu RLock - mutexio); the record
		// lands at the ask RESOLUTION via the wiring layer calling
		// Store.PermissionTableResolved when the confirmation flow answers
		// (outside any engine lock).
		if e.gateAskCapture != nil {
			e.gateAskCapture.PermissionTableAsk(command)
		}
		return &Decision{
			Allowed:              false,
			Reason:               "command requires confirmation by shell permission table rule: " + prefix,
			RiskLevel:            RiskHigh,
			RuleSource:           "shell_permission_table",
			RequiresConfirmation: true,
		}
	default: // ShellActionAllow — proceed, tirith still runs (defense-in-depth)
		return nil
	}
}

// SetFenceChecker sets the fence checker for path boundary enforcement.
// Pass nil to disable fencing for this session. The typed-nil guard
// prevents accidental interface-nil assignment.
func (e *Engine) SetFenceChecker(fc *FenceChecker) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if fc != nil {
		e.fenceChecker = fc
	} else {
		e.fenceChecker = nil
	}
}

// createSchema creates the database tables.
func (e *Engine) createSchema() error {
	_, err := e.db.Exec(schemaSQL)
	return err
}

// seedDefaults inserts default rules if not already present.
func (e *Engine) seedDefaults() error {
	rules := SeedRules()

	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Seed tool rules
	for _, r := range rules.ToolRules {
		_, err := tx.Exec(`
			INSERT OR IGNORE INTO tool_rules
			(tool_name, action, risk_level, description, requires_confirmation, immutable)
			VALUES (?, ?, ?, ?, ?, ?)`,
			r.ToolName, r.Action, r.RiskLevel, r.Description,
			boolToInt(r.RequiresConfirmation), boolToInt(r.Immutable))
		if err != nil {
			return err
		}
	}

	// Seed command patterns
	for _, p := range rules.CommandPatterns {
		_, err := tx.Exec(`
			INSERT OR IGNORE INTO command_patterns
			(pattern, pattern_type, risk_level, category, description, immutable)
			VALUES (?, ?, ?, ?, ?, ?)`,
			p.Pattern, p.PatternType, p.RiskLevel, p.Category,
			p.Description, boolToInt(p.Immutable))
		if err != nil {
			return err
		}
	}

	// Seed path rules
	for _, r := range rules.PathRules {
		_, err := tx.Exec(`
			INSERT OR IGNORE INTO path_rules
			(pattern, rule_type, risk_level, description, immutable)
			VALUES (?, ?, ?, ?, ?)`,
			r.Pattern, r.RuleType, r.RiskLevel, r.Description,
			boolToInt(r.Immutable))
		if err != nil {
			return err
		}
	}

	// Seed financial patterns
	for _, p := range rules.FinancialPatterns {
		_, err := tx.Exec(`
			INSERT OR IGNORE INTO financial_patterns
			(pattern, pattern_type, description)
			VALUES (?, ?, ?)`,
			p.Pattern, p.PatternType, p.Description)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

// commandPatternRow maps DB rows to compiledPattern fields.
type commandPatternRow struct {
	Pattern     string `db:"pattern"`
	RiskLevel   int    `db:"risk_level"`
	Category    string `db:"category"`
	Description string `db:"description"`
	Immutable   int    `db:"immutable"`
}

// compilePatterns pre-compiles regex patterns for performance.
func (e *Engine) compilePatterns() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Compile command patterns
	e.compiledCommands = nil
	var patterns []commandPatternRow
	err := e.db.Select(&patterns, `
		SELECT pattern, risk_level, category, description, immutable
		FROM command_patterns
		WHERE enabled = 1
		ORDER BY risk_level DESC`)
	if err != nil {
		return err
	}

	for _, p := range patterns {
		compiled, err := regexp.Compile("(?i)" + p.Pattern)
		if err != nil {
			e.logger.Warn("Invalid command pattern regex", "pattern", p.Pattern, "error", err)
			continue
		}

		e.compiledCommands = append(e.compiledCommands, compiledPattern{
			Pattern:     compiled,
			RiskLevel:   RiskLevel(p.RiskLevel),
			Category:    p.Category,
			Description: p.Description,
			Immutable:   p.Immutable == 1,
		})
	}

	// Compile financial patterns
	var financialPatterns []struct {
		Pattern string `db:"pattern"`
	}
	err = e.db.Select(&financialPatterns, `SELECT pattern FROM financial_patterns WHERE enabled = 1`)
	if err != nil {
		return err
	}

	e.compiledFinancial = nil
	for _, fp := range financialPatterns {
		compiled, err := regexp.Compile("(?i)" + fp.Pattern)
		if err != nil {
			e.logger.Warn("Invalid financial pattern regex", "pattern", fp.Pattern, "error", err)
			continue
		}
		e.compiledFinancial = append(e.compiledFinancial, compiled)
	}

	return nil
}

// toolRuleRow maps DB rows for tool_rule lookups.
type toolRuleRow struct {
	RiskLevel            int `db:"risk_level"`
	RequiresConfirmation int `db:"requires_confirmation"`
}

// normalizePathForComparison ensures a directory path ends with a path separator
// to prevent prefix matching attacks (e.g., /tmp_backup matching /tmp).
// SEC-4 FIX: Proper directory boundary comparison.
func normalizePathForComparison(p string) string {
	if p == "" {
		return p
	}
	if !strings.HasSuffix(p, string(filepath.Separator)) {
		return p + string(filepath.Separator)
	}
	return p
}

// isPathUnderDir checks if path is under or equal to dir using proper boundary checks.
// SEC-4 FIX: Prevents /tmp_backup/secret from matching /tmp.
func isPathUnderDir(path, dir string) bool {
	// Exact match
	if path == dir {
		return true
	}
	// Check if path is under dir (with proper directory boundary)
	normalizedDir := normalizePathForComparison(dir)
	return strings.HasPrefix(path, normalizedDir)
}

// permissionOverrideRow maps DB rows for permission_overrides.
type permissionOverrideRow struct {
	ID         int64          `db:"id"`
	Pattern    string         `db:"pattern"`
	Decision   string         `db:"decision"`
	Reason     string         `db:"reason"`
	UsageCount int            `db:"usage_count"`
	MaxUses    int            `db:"max_uses"`
	ExpiresAt  sql.NullString `db:"expires_at"`
}

// Close closes the database connection.
func (e *Engine) Close() error {
	return e.db.Close()
}

// boolToInt converts a boolean to an integer (0 or 1).
// Compile-time assertion that Engine implements io.Closer.
var _ io.Closer = (*Engine)(nil)

// Schema SQL for the security database.
const schemaSQL = `
CREATE TABLE IF NOT EXISTS tool_rules (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    tool_name   TEXT NOT NULL,
    action      TEXT NOT NULL,
    risk_level  INTEGER NOT NULL DEFAULT 2,
    description TEXT NOT NULL DEFAULT '',
    requires_confirmation INTEGER NOT NULL DEFAULT 0,
    immutable   INTEGER NOT NULL DEFAULT 0,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(tool_name, action)
);

CREATE TABLE IF NOT EXISTS command_patterns (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    pattern      TEXT NOT NULL,
    pattern_type TEXT NOT NULL DEFAULT 'regex',
    risk_level   INTEGER NOT NULL,
    category     TEXT NOT NULL DEFAULT 'general',
    description  TEXT NOT NULL DEFAULT '',
    immutable    INTEGER NOT NULL DEFAULT 0,
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(pattern, pattern_type)
);

CREATE TABLE IF NOT EXISTS path_rules (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    pattern     TEXT NOT NULL,
    rule_type   TEXT NOT NULL,
    risk_level  INTEGER NOT NULL DEFAULT 2,
    description TEXT NOT NULL DEFAULT '',
    immutable   INTEGER NOT NULL DEFAULT 0,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(pattern, rule_type)
);

CREATE TABLE IF NOT EXISTS permission_overrides (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    action          TEXT NOT NULL,
    pattern         TEXT NOT NULL DEFAULT '*',
    decision        TEXT NOT NULL,
    reason          TEXT NOT NULL DEFAULT '',
    usage_count     INTEGER NOT NULL DEFAULT 0,
    max_uses        INTEGER NOT NULL DEFAULT 50,
    expires_at      TEXT,
    conversation_id TEXT,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE IF NOT EXISTS decision_log (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    -- #224/#198: fixed-width wall-clock default — strftime %f always
    -- emits 3 fraction digits, and the Go cutoffs in QueryHistory/
    -- PurgeOldEntries render the same .mmm shape (decisionLogCutoff),
    -- so the lexical ORDER BY timestamp DESC and the >= / < cutoffs
    -- are exact. Legacy rows are padded to the same width by the
    -- open-time backfill in initialize().
    timestamp       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    action          TEXT NOT NULL,
    tool_name       TEXT NOT NULL DEFAULT '',
    details_json    TEXT NOT NULL DEFAULT '{}',
    risk_level      INTEGER NOT NULL,
    decision        TEXT NOT NULL,
    reason          TEXT NOT NULL DEFAULT '',
    rule_source     TEXT NOT NULL DEFAULT '',
    override_id     INTEGER,
    conversation_id TEXT
);


CREATE TABLE IF NOT EXISTS financial_patterns (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    pattern      TEXT NOT NULL,
    pattern_type TEXT NOT NULL DEFAULT 'regex',
    description  TEXT NOT NULL DEFAULT '',
    immutable    INTEGER NOT NULL DEFAULT 1,
    enabled      INTEGER NOT NULL DEFAULT 1,
    UNIQUE(pattern, pattern_type)
);

CREATE INDEX IF NOT EXISTS idx_decision_log_action ON decision_log(action);
CREATE INDEX IF NOT EXISTS idx_decision_log_timestamp ON decision_log(timestamp);
CREATE INDEX IF NOT EXISTS idx_overrides_action ON permission_overrides(action);
`

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Check performs a full permission check pipeline. It is equivalent to
// CheckForAgent with an empty agentID (non-employee path; skips the
// employee pre-exec stage).
func (e *Engine) Check(action, toolName string, details map[string]string, conversationID string) Decision {
	return e.CheckForAgent(action, toolName, details, conversationID, "")
}

// CheckForAgent performs a full permission check pipeline with an optional
// agent/employee ID. When agentID is non-empty and a PreExecChecker is
// registered for that ID, the checker runs as an additional stage between
// Stage 3 (context analysis) and Stage 4 (override check). This is the
// employee enforcement gate (spec lines 443-448).
//
// The PreExecChecker.Check call happens while Engine.mu is held as RLock.
// Implementations must not call back into Engine methods that acquire mu.
func (e *Engine) CheckForAgent(action, toolName string, details map[string]string, conversationID, agentID string) Decision {
	e.mu.RLock()
	defer e.mu.RUnlock()

	// Stage 1: Immutable financial check
	if decision := e.checkFinancial(details); decision != nil {
		e.logDecision(*decision, action, toolName, details, conversationID)
		return *decision
	}

	// Stage 1.5: Declarative shell permission table. Deny short-circuits
	// blocked; ask routes to the existing confirmation flow; allow falls
	// through (tirith scanning still runs downstream as defense-in-depth).
	if action == ActionShellExecute {
		if decision := e.checkShellPermissionTable(details["command"]); decision != nil {
			e.logDecision(*decision, action, toolName, details, conversationID)
			return *decision
		}
	}

	// Stage 2: Base rule lookup
	baseRisk, baseConfirm := e.lookupBaseRule(action, toolName)

	// Stage 3: Context analysis
	effectiveRisk := baseRisk
	ruleSource := "base_rule"

	if action == ActionShellExecute {
		cmd := details["command"]
		cmdRisk, cmdSource, cmdImmutable := e.evaluateCommand(cmd)
		if cmdSource != ActionShellExecute {
			// A specific command pattern matched; use its risk level
			// (may raise or lower the base rule risk)
			effectiveRisk = cmdRisk
			ruleSource = "command_pattern:" + cmdSource
		}
		if cmdImmutable {
			decision := Decision{
				Allowed:    false,
				Reason:     "Command matches immutable rule: " + cmdSource,
				RiskLevel:  cmdRisk,
				RuleSource: RuleSourceImmutable,
			}
			e.logDecision(decision, action, toolName, details, conversationID)
			return decision
		}
	}

	// Path-based checks
	if action == ActionFileRead || action == ActionFileWrite || action == ActionFileDelete {
		if path := details["path"]; path != "" {
			if decision := e.checkPath(path, action); decision != nil {
				e.logDecision(*decision, action, toolName, details, conversationID)
				return *decision
			}
		}
	}

	// Fence check: enforce project worktree boundary
	if e.fenceChecker != nil {
		fc := e.fenceChecker
		var fenceErr error

		switch action {
		case ActionFileRead, ActionFileWrite, ActionFileDelete:
			if path := details["path"]; path != "" {
				fenceOp := "read"
				switch action {
				case ActionFileWrite:
					fenceOp = "write"
				case ActionFileDelete:
					fenceOp = "delete"
				}
				fenceErr = fc.CheckPath(path, fenceOp)
			}
		case ActionShellExecute:
			workDir := details["workdir"]
			if workDir == "" {
				workDir = "."
			}
			fenceErr = fc.CheckCommand(details["command"], workDir)
		}

		if fenceErr != nil {
			decision := Decision{
				Allowed:    false,
				Reason:     fenceErr.Error(),
				RiskLevel:  RiskHigh,
				RuleSource: "fence",
			}
			e.logDecision(decision, action, toolName, details, conversationID)
			return decision
		}
	}

	// Stage 3.5: Employee pre-exec check (Checkpoint 1). Only runs when
	// agentID is non-empty and a PreExecChecker is registered for that ID.
	// Non-employee agents (empty agentID or no registered checker) skip
	// this stage entirely — no behavior change for existing agents.
	if agentID != "" && len(e.preExecCheckers) > 0 {
		if checker, ok := e.preExecCheckers[agentID]; ok {
			// C-08 FIX: Create a copy of the details map to avoid mutating
			// the caller's map while holding only RLock. This prevents data
			// races when multiple goroutines call CheckForAgent concurrently
			// with the same details map.
			checkDetails := make(map[string]string, len(details)+2)
			maps.Copy(checkDetails, details)
			if _, hasRL := checkDetails["risk_level"]; !hasRL {
				checkDetails["risk_level"] = effectiveRisk.String()
			}
			// E3: Wire conversationID into details so the employee PreExecChecker
			// can access it for MaxConversationTokens enforcement.
			if conversationID != "" {
				if _, hasCID := checkDetails["conversation_id"]; !hasCID {
					checkDetails["conversation_id"] = conversationID
				}
			}
			preDecision := checker.Check(action, toolName, checkDetails)
			if !preDecision.Allowed {
				reason := preDecision.Reason
				riskLvl := preDecision.RiskLevel
				if riskLvl == 0 {
					riskLvl = effectiveRisk
				}
				requiresConfirm := false
				if preDecision.RequiresPlan {
					requiresConfirm = true
					reason = "action requires plan signoff per employee constitution: " + reason
				}
				decision := Decision{
					Allowed:              false,
					Reason:               reason,
					RiskLevel:            riskLvl,
					RuleSource:           "employee_pre_exec",
					RequiresConfirmation: requiresConfirm,
				}
				e.logDecision(decision, action, toolName, details, conversationID)
				return decision
			}
		}
	}

	// Stage 4: Override check
	if decision := e.checkOverrides(action, details); decision != nil {
		e.logDecision(*decision, action, toolName, details, conversationID)
		return *decision
	}

	// Stage 5: Confirmation gate
	if e.needsConfirmation(effectiveRisk) || baseConfirm {
		decision := Decision{
			Allowed:              false,
			Reason:               fmt.Sprintf("Action '%s' has risk level %s and requires user confirmation", action, effectiveRisk.String()),
			RiskLevel:            effectiveRisk,
			RuleSource:           "confirmation_gate",
			RequiresConfirmation: true,
		}
		e.logDecision(decision, action, toolName, details, conversationID)
		return decision
	}

	// Permitted
	decision := Decision{
		Allowed:    true,
		Reason:     "Permitted",
		RiskLevel:  effectiveRisk,
		RuleSource: ruleSource,
	}
	e.logDecision(decision, action, toolName, details, conversationID)
	return decision
}

// checkFinancial returns a deny decision if details contain financial operations.
// SEC-1 FIX: Respects BlockFinancial config field - if nil or false, returns nil early.
func (e *Engine) checkFinancial(details map[string]string) *Decision {
	// Honor the BlockFinancial config flag
	if e.config == nil || !e.config.BlockFinancial {
		return nil
	}

	for _, value := range details {
		for _, pattern := range e.compiledFinancial {
			if pattern.MatchString(value) {
				return &Decision{
					Allowed:    false,
					Reason:     "Financial operations are blocked by policy",
					RiskLevel:  RiskCritical,
					RuleSource: RuleSourceImmutable,
				}
			}
		}
	}
	return nil
}

// logDecision writes a permission decision to the audit log.
func (e *Engine) logDecision(decision Decision, action, toolName string, details map[string]string, conversationID string) {
	decisionStr := "allow"
	if !decision.Allowed {
		if decision.RequiresConfirmation {
			decisionStr = "escalate"
		} else {
			decisionStr = "deny"
		}
	}

	detailsJSON, err := json.Marshal(details)
	if err != nil {
		detailsJSON = []byte("{}")
	}

	var overrideID sql.NullInt64
	if decision.OverrideID != nil {
		overrideID.Int64 = *decision.OverrideID
		overrideID.Valid = true
	}

	var convID sql.NullString
	if conversationID != "" {
		convID.String = conversationID
		convID.Valid = true
	}

	_, err = e.db.Exec(`
		INSERT INTO decision_log
		(action, tool_name, details_json, risk_level, decision, reason,
		 rule_source, override_id, conversation_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		action, toolName, string(detailsJSON), int(decision.RiskLevel),
		decisionStr, decision.Reason, decision.RuleSource,
		overrideID, convID)

	if err != nil {
		e.logger.Error("Failed to log decision", "error", err)
	}

	if !decision.Allowed {
		e.logger.Info("Permission decision",
			"decision", decisionStr,
			"action", action,
			"tool", toolName,
			"reason", decision.Reason,
			"source", decision.RuleSource)
	} else {
		e.logger.Debug("Permission allow",
			"action", action,
			"tool", toolName,
			"source", decision.RuleSource)
	}
}

// lookupBaseRule looks up the base risk level for an action.
func (e *Engine) lookupBaseRule(action, toolName string) (RiskLevel, bool) {
	var row toolRuleRow

	// Try exact action match first
	err := e.db.Get(&row, `
		SELECT risk_level, requires_confirmation
		FROM tool_rules
		WHERE action = ? AND enabled = 1
		LIMIT 1`, action)

	if err == nil {
		return RiskLevel(row.RiskLevel), row.RequiresConfirmation == 1
	}

	// Try tool_name match
	if toolName != "" {
		err = e.db.Get(&row, `
			SELECT risk_level, requires_confirmation
			FROM tool_rules
			WHERE tool_name = ? AND enabled = 1
			LIMIT 1`, toolName)

		if err == nil {
			return RiskLevel(row.RiskLevel), row.RequiresConfirmation == 1
		}
	}

	// Computer-use (cua-driver MCP server) tools: prefix-matched on the
	// registered tool name ("cua-driver.<action>"). Observation actions are
	// LOW; input injection and any unrecognized cua-driver action classify
	// HIGH (fail-closed) instead of falling through to the MEDIUM default.
	// The rule-level confirm flag stays false: Stage 5 escalates HIGH-risk
	// results via needsConfirmation under require_confirmation_high.
	// Checked after the DB so operator overrides in tool_rules keep
	// precedence.
	cuName := toolName
	if cuName == "" {
		cuName = action
	}
	if cuRisk, ok := pkgsecurity.ComputerUseRule(cuName); ok {
		return RiskLevel(cuRisk), false
	}
	if acpRisk, ok := pkgsecurity.ACPAgentRule(cuName, nil); ok {
		return RiskLevel(acpRisk), false
	}

	// Built-in browser automation tools (browser_navigate, browser_click,
	// ...): observation actions LOW, input injection (navigate/click/type)
	// and unknown names HIGH (fail-closed). Checked after the DB so
	// operator overrides keep precedence.
	if brRisk, ok := pkgsecurity.BrowserToolRule(cuName); ok {
		return RiskLevel(brRisk), false
	}

	// Bughunt A3-8 fix: unknown action fails CLOSED. The sibling engine in
	// pkg/security/permissions.go denies unknown actions outright
	// ("Unknown action: ...", RuleSource "unknown_action"); this SQLite
	// engine used to default them to MEDIUM/Permitted, so the two engines
	// disagreed on the repo's fail-closed rule and any live wiring of this
	// engine would inherit the fail-open. CRITICAL plus the Stage-5
	// confirmation gate is the documented most-restrictive fallback the
	// engine's own contract offers (the seed's system_modify rule is the
	// CRITICAL+confirm exemplar): with the default config
	// (require_confirmation_critical=true) the check yields
	// Allowed=false; needsConfirmation only relaxes it when the operator
	// has explicitly disabled confirmation for CRITICAL risk, where the
	// choice is deliberate. RuleSource is set at the caller's base_rule
	// site; the deny reason is explicit below.
	e.logger.Warn("No rule found for action; failing closed to CRITICAL", "action", action, "tool", toolName)
	return RiskCritical, true
}

// evaluateCommand evaluates a shell command against compiled patterns.
func (e *Engine) evaluateCommand(command string) (RiskLevel, string, bool) {
	if command == "" {
		return RiskMedium, ActionShellExecute, false
	}

	for _, cp := range e.compiledCommands {
		if cp.Pattern.MatchString(command) {
			return cp.RiskLevel, cp.Description, cp.Immutable
		}
	}

	return RiskMedium, ActionShellExecute, false
}

// matchEnginePathPattern is the engine's path-pattern matcher for DB path
// rules and SecurityConfig.BlockedPaths/AllowedPaths entries. It layers
// recursive '**'-suffix support onto filepath.Match: pkg/security's
// permission matcher (permissions.go:314, the pre-gate live path) treats a
// trailing '**' as a recursive directory prefix, but filepath.Match does
// not ('*' never crosses '/'), so '<work>/**' failed to match
// '<work>/sub/file' once the execution gate started running engine checks
// on the live tool path (dispatcher-05 e2e failure, 2026-11-01). Rules:
// exact match, filepath.Match, '**'-suffix prefix containment (boundary
// checked via isPathUnderDir on the trimmed prefix), plain directory
// containment.
func matchEnginePathPattern(pattern, resolved string) bool {
	expanded := pathutil.ExpandPath(pattern)
	if expanded == resolved {
		return true
	}
	if matched, _ := filepath.Match(expanded, resolved); matched {
		return true
	}
	if dirPrefix, ok := strings.CutSuffix(expanded, "**"); ok {
		dirPrefix = strings.TrimSuffix(dirPrefix, "*")
		if dirPrefix != "" && isPathUnderDir(resolved, dirPrefix) {
			return true
		}
	}
	return isPathUnderDir(resolved, expanded)
}

// configAllowedPaths returns SecurityConfig.AllowedPaths, or nil when the
// engine was built without a config. Entries are raw (possibly "~"-prefixed);
// matchEnginePathPattern expands each one during comparison, which is the same
// contract the DB allow-rule loop uses.
func (e *Engine) configAllowedPaths() []string {
	if e.config == nil {
		return nil
	}
	return e.config.AllowedPaths
}

// checkBlockedPaths consults SecurityConfig.BlockedPaths (the live config
// seed, schema.go) against an already-expanded absolute path. Matching
// mirrors the DB block-rule logic: filepath.Match glob, exact match, and
// directory containment (isPathUnderDir). The Reason names the matching
// entry so the user sees which rule fired; RiskLevel is high (denies are
// already terminal). Nil means no config entry matched - the existing
// DB-rule pipeline proceeds unchanged.
func (e *Engine) checkBlockedPaths(resolved string) *Decision {
	if e.config == nil || len(e.config.BlockedPaths) == 0 {
		return nil
	}
	for _, raw := range e.config.BlockedPaths {
		if raw == "" {
			continue
		}
		if matchEnginePathPattern(raw, resolved) {
			return e.blockedPathsDecision(raw)
		}
	}
	return nil
}

// blockedPathsDecision builds the deny Decision for a matched
// SecurityConfig.BlockedPaths entry.
func (e *Engine) blockedPathsDecision(pattern string) *Decision {
	return &Decision{
		Allowed:    false,
		Reason:     fmt.Sprintf("Path matches blocked_paths entry: %s", pattern),
		RiskLevel:  RiskHigh,
		RuleSource: "blocked_path",
	}
}

// checkPath checks a filesystem path against path rules.
func (e *Engine) checkPath(pathStr, _ string) *Decision {
	resolved := pathutil.ExpandPath(pathStr)
	if absPath, err := filepath.Abs(resolved); err == nil {
		resolved = absPath
	}

	// SecurityConfig.BlockedPaths stage (01-blocked-paths): deny entries
	// from the live config, mirroring the DB block rules below. Deny wins
	// over allow: this runs BEFORE any allow-path consultation.
	if decision := e.checkBlockedPaths(resolved); decision != nil {
		return decision
	}

	type pathRuleBlock struct {
		Pattern     string `db:"pattern"`
		Description string `db:"description"`
		Immutable   int    `db:"immutable"`
		RiskLevel   int    `db:"risk_level"`
	}

	// Check block rules first (precedence)
	// SEC-5 FIX: Use separate variable for block rows
	var blockRules []pathRuleBlock
	err := e.db.Select(&blockRules, `
		SELECT pattern, description, immutable, risk_level
		FROM path_rules
		WHERE rule_type = 'block' AND enabled = 1`)
	if err != nil {
		e.logger.Error("Failed to query path rules", "error", err)
		return &Decision{
			Allowed:    false,
			Reason:     ReasonPathRuleQueryFailed,
			RiskLevel:  RiskHigh,
			RuleSource: RuleSourceFailClosed,
		}
	}

	var blocked *Decision
	for _, pr := range blockRules {
		expandedPattern := pathutil.ExpandPath(pr.Pattern)
		if matchEnginePathPattern(pr.Pattern, resolved) {
			ruleSource := "path_rule"
			if pr.Immutable == 1 {
				ruleSource = "immutable"
			}
			blocked = &Decision{
				Allowed:    false,
				Reason:     fmt.Sprintf("Path blocked: %s (pattern: %s)", pr.Description, pr.Pattern),
				RiskLevel:  RiskLevel(pr.RiskLevel),
				RuleSource: ruleSource,
			}
			break
		}

		// SEC-4 FIX: Use proper directory boundary comparison
		if isPathUnderDir(resolved, expandedPattern) {
			ruleSource := "path_rule"
			if pr.Immutable == 1 {
				ruleSource = "immutable"
			}
			blocked = &Decision{
				Allowed:    false,
				Reason:     fmt.Sprintf("Path blocked: %s (pattern: %s)", pr.Description, pr.Pattern),
				RiskLevel:  RiskLevel(pr.RiskLevel),
				RuleSource: ruleSource,
			}
			break
		}
	}
	if blocked != nil {
		return blocked
	}

	// Check allow rules
	// SEC-5 FIX: Use separate variable for allow rows
	var allowPatterns []struct {
		Pattern string `db:"pattern"`
	}
	err = e.db.Select(&allowPatterns, `
		SELECT pattern
		FROM path_rules
		WHERE rule_type = 'allow' AND enabled = 1`)
	if err != nil {
		e.logger.Error("Failed to query allow path rules", "error", err)
		return &Decision{
			Allowed:    false,
			Reason:     ReasonPathRuleQueryFailed,
			RiskLevel:  RiskHigh,
			RuleSource: RuleSourceFailClosed,
		}
	}
	for _, ap := range allowPatterns {
		expandedPattern := pathutil.ExpandPath(ap.Pattern)
		if matchEnginePathPattern(ap.Pattern, resolved) {
			return nil // Allowed
		}
		// SEC-4 FIX: Use proper directory boundary comparison
		if isPathUnderDir(resolved, expandedPattern) {
			return nil // Allowed
		}
	}

	// Config allow entries (security.allowed_paths) are part of the same allow
	// set as the DB rows. BlockedPaths got this treatment in 2331d457; the
	// allow half was never wired, so the field was validated, expanded, and
	// surfaced in the config UI while granting nothing. That made the e2e
	// harness's allowed_paths: ["<work>/**"] inert: the seeded DB allow rules
	// are only ~/* and /tmp/*, so a scratch daemon's project dir fell outside
	// every allow rule and file_write was denied (dispatcher-05).
	// Precedence is unchanged: checkBlockedPaths and the DB block rules above
	// already ran, so a config allow can never override a block.
	for _, raw := range e.configAllowedPaths() {
		if matchEnginePathPattern(raw, resolved) {
			return nil // Allowed
		}
	}

	if len(allowPatterns) > 0 || len(e.configAllowedPaths()) > 0 {
		return &Decision{
			Allowed:    false,
			Reason:     "Path does not match any allowed pattern",
			RiskLevel:  RiskMedium,
			RuleSource: "path_rule",
		}
	}

	return nil
}

// checkOverrides checks for creator permission overrides.
// SEC-6 FIX: Uses atomic UPDATE...WHERE to prevent TOCTOU race on usage_count.
// SQLITE-FIX: Two-phase approach — drain the read cursor into memory first, close it,
// then perform writes. Prevents SQLITE_BUSY from open cursor blocking writes.
func (e *Engine) checkOverrides(action string, details map[string]string) *Decision {
	// Phase 1: Collect matching overrides into memory.
	var overrides []permissionOverrideRow
	err := e.db.Select(&overrides, `
		SELECT id, pattern, decision, reason, usage_count, max_uses, expires_at
		FROM permission_overrides
		WHERE action = ? AND (expires_at IS NULL OR datetime(expires_at) > datetime('now'))
		ORDER BY created_at DESC`, action)
	if err != nil {
		// Bughunt A3-9 fix: a query error used to return nil, which the
		// Stage-4 caller reads as "no override applies" and proceeds to
		// the confirmation gate / permitted — silently skipping a stored
		// DENY override. Fail conservative instead: report a deny (not an
		// allow — an allow would be worse) so the action is blocked while
		// the override state is unknowable, and surface the DB error.
		e.logger.Warn("permission override query failed; failing closed (deny)",
			"action", action, "error", err)
		return &Decision{
			Allowed:    false,
			Reason:     "Permission override state unavailable (query error) — denied fail-closed",
			RiskLevel:  RiskHigh,
			RuleSource: "override_query_error",
		}
	}

	type overrideCandidate struct {
		id          int64
		decisionStr string
		reason      string
	}
	var candidates []overrideCandidate

	for _, o := range overrides {
		// NOTE: Do NOT check usage_count >= max_uses here — that would be a
		// TOCTOU race. The atomic UPDATE in Phase 2 is the single source of
		// truth for exhaustion. Pre-filtering here only skips the pattern
		// match, not the authoritative check.
		if o.Pattern != "*" {
			detailsJSON, _ := json.Marshal(details)
			detailStr := string(detailsJSON)

			matched := false

			// Strict mode: use only glob/exact matching (opt-in via config)
			if e.config != nil && e.config.StrictOverrideMatching {
				// Try exact match first
				if detailStr == o.Pattern {
					matched = true
				} else {
					// Try glob matching against the full JSON details
					if m, _ := filepath.Match(o.Pattern, detailStr); m {
						matched = true
					}
				}

				// If no match on full JSON, try matching against individual detail values
				if !matched {
					for _, v := range details {
						if m, _ := filepath.Match(o.Pattern, v); m {
							matched = true
							break
						}
						// Also try exact match on individual values
						if v == o.Pattern {
							matched = true
							break
						}
					}
				}
			} else {
				// Legacy lenient mode: three-strategy cascade
				// SEC-3 FIX: Use exact match or glob match instead of contains()
				// to prevent substring bypass attacks
				if detailStr == o.Pattern {
					matched = true
				} else if m, _ := filepath.Match(o.Pattern, detailStr); m {
					matched = true
				} else {
					// Try matching against individual detail values
					for _, v := range details {
						if v == o.Pattern {
							matched = true
							break
						}
						if m, _ := filepath.Match(o.Pattern, v); m {
							matched = true
							break
						}
					}
				}
			}

			if !matched {
				continue
			}
		}

		candidates = append(candidates, overrideCandidate{
			id:          o.ID,
			decisionStr: o.Decision,
			reason:      o.Reason,
		})
	}

	// Phase 2: Cursor is now closed. Attempt atomic usage count increment
	// for each candidate. The UPDATE is safe because no read cursor is open.
	for _, c := range candidates {
		// SEC-6 FIX: Atomic usage count increment with max_uses check.
		// Only increment if usage_count < max_uses (or max_uses is 0/unlimited).
		// If no rows affected, the override was already exhausted by another concurrent request.
		result, uerr := e.db.Exec(`
			UPDATE permission_overrides
			SET usage_count = usage_count + 1,
			    updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
			WHERE id = ? AND (max_uses = 0 OR usage_count < max_uses)`, c.id)
		if uerr != nil {
			e.logger.Warn("failed to update permission_overrides usage_count",
				"override_id", c.id, "error", uerr)
			continue
		}

		rowsAffected, _ := result.RowsAffected()
		if rowsAffected == 0 {
			// Override was already exhausted (max_uses reached) - skip to next
			continue
		}

		if c.decisionStr == DecisionAllow {
			reasonStr := "Creator pre-approved"
			if c.reason != "" {
				reasonStr = "Creator override: " + c.reason
			}
			return &Decision{
				Allowed:         true,
				Reason:          reasonStr,
				RiskLevel:       RiskMedium,
				RuleSource:      "override",
				OverrideApplied: true,
				OverrideID:      &c.id,
			}
		}
		reasonStr := "Creator denied"
		if c.reason != "" {
			reasonStr = "Creator override (deny): " + c.reason
		}
		return &Decision{
			Allowed:         false,
			Reason:          reasonStr,
			RiskLevel:       RiskHigh,
			RuleSource:      "override",
			OverrideApplied: true,
			OverrideID:      &c.id,
		}
	}

	return nil
}

// needsConfirmation determines if the risk level triggers the confirmation gate.
func (e *Engine) needsConfirmation(riskLevel RiskLevel) bool {
	if e.config == nil {
		return riskLevel >= RiskHigh
	}

	if riskLevel >= RiskCritical && e.config.RequireConfirmationCritical {
		return true
	}
	if riskLevel >= RiskHigh && e.config.RequireConfirmationHigh {
		return true
	}
	return false
}

// AllowOnce records a temporary allow override for an action.
func (e *Engine) AllowOnce(action, pattern, reason string, maxUses, expiresDays int) (int64, error) {
	return e.RecordOverride(action, pattern, "allow", reason, "", maxUses, expiresDays)
}

// BlockAction records a permanent block for an action.
func (e *Engine) BlockAction(action, pattern, reason string) (int64, error) {
	return e.RecordOverride(action, pattern, "deny", reason, "", 0, 0)
}

// GetContextForLLM generates a minimal context string for the LLM.
func (e *Engine) GetContextForLLM(decision Decision, action string, details map[string]string) string {
	var lines []string
	lines = append(lines, "# Security Context (current action)", fmt.Sprintf("- Action: %s", action))

	switch action {
	case ActionShellExecute:
		if cmd := details["command"]; cmd != "" {
			if len(cmd) > 100 {
				cmd = cmd[:100] + "..."
			}
			lines = append(lines, fmt.Sprintf("- Command: %s", cmd))
		}
	case "file_read", "file_write", "file_delete":
		if path := details["path"]; path != "" {
			lines = append(lines, fmt.Sprintf("- Path: %s", path))
		}
	}

	lines = append(lines, fmt.Sprintf("- Risk: %s", decision.RiskLevel.String()))

	if decision.Allowed {
		lines = append(lines, "- Status: Permitted")
	} else {
		lines = append(lines, fmt.Sprintf("- Status: Denied - %s", decision.Reason))
	}

	if decision.OverrideApplied {
		lines = append(lines, "- Note: Creator override is active for this action")
	}

	if !decision.Allowed {
		lines = append(lines, "- Do not attempt to work around this restriction.")
	}

	return strings.Join(lines, "\n")
}

// GetDecision retrieves a cached decision lookup (for action-only checks).
func (e *Engine) GetDecision(action string) Decision {
	return e.Check(action, "", nil, "")
}

// RecordOverride records a creator permission override.
func (e *Engine) RecordOverride(action, pattern, decision, reason, conversationID string, maxUses, expiresDays int) (int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	var expiresAt sql.NullString
	if expiresDays > 0 {
		expiresAt.String = time.Now().UTC().Add(time.Duration(expiresDays) * 24 * time.Hour).Format(time.RFC3339)
		expiresAt.Valid = true
	}

	var convID sql.NullString
	if conversationID != "" {
		convID.String = conversationID
		convID.Valid = true
	}

	result, err := e.db.Exec(`
		INSERT INTO permission_overrides
		(action, pattern, decision, reason, max_uses, expires_at, conversation_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		action, pattern, decision, reason, maxUses, expiresAt, convID) //nolint:mutexio // mutex serializes sqlite connection access

	if err != nil {
		return 0, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}

	e.logger.Info("Override recorded",
		"decision", decision,
		"action", action,
		"pattern", pattern,
		"reason", reason,
		"id", id)

	return id, nil
}

// RemovePreExecChecker unregisters the PreExecChecker for the given agent
// ID. An empty agentID is a no-op. Safe to call when no checker is
// registered (idempotent).
func (e *Engine) RemovePreExecChecker(agentID string) {
	if agentID == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.preExecCheckers != nil {
		delete(e.preExecCheckers, agentID)
	}
}

// SetPreExecChecker registers a PreExecChecker for the given agent/employee
// ID. The checker is called between Stage 3 (context analysis) and Stage 4
// (override check) during CheckForAgent. An empty agentID is a no-op.
//
// IMPORTANT: The checker's Check method is invoked while Engine.mu is held
// as an RLock. Implementations MUST NOT call any Engine methods that acquire
// mu (Check, RecordOverride, etc.) — see PreExecChecker interface doc.
func (e *Engine) SetPreExecChecker(agentID string, checker PreExecChecker) {
	if agentID == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.preExecCheckers == nil {
		e.preExecCheckers = make(map[string]PreExecChecker)
	}
	if checker != nil {
		e.preExecCheckers[agentID] = checker
	}
}
