// Package employee — wiring.go provides the daemon-level wiring helpers
// that construct an employee.Manager and its dependent stores from a
// config.Config. The wiring lives in the employee package (not daemon) so
// the construction logic is testable without spinning up a full daemon.
//
// The daemon calls NewManagerFromConfig during NewComponents (mirroring the
// bot framework's wiring at internal/bot/wiring.go). The returned Manager
// is then attached to the Components struct and started/stopped alongside
// the other daemon components.
//
// See docs/superpowers/specs/2026-06-23-ai-employee-design.md §"Package
// layout" and internal/daemon/components.go (NewComponents init block).
package employee

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/bot"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
)

// WiringResult holds the constructed employee components returned by
// NewManagerFromConfig. The daemon attaches these to the Components struct
// and closes them during Stop.
type WiringResult struct {
	Manager           *Manager
	ConstitutionStore *ConstitutionStore
	GoalStore         *GoalStore
	AuditStore        *AuditStore
	EmployeesDataDir  string
	SharedDBPath      string

	// StopAnchor cancels the periodic anchor job's context (bughunt D4).
	// The anchor goroutine is started with the WIRING's ctx (usually the
	// caller's context.Background()), which no daemon shutdown path
	// cancels — stopComponents must call this so the hourly ticker exits
	// instead of reading a closed pool forever (one leaked goroutine per
	// restart). Nil when the chain store never built (no anchor job).
	// Safe to call multiple times.
	StopAnchor context.CancelFunc
}

// WiringOption configures optional behaviour on NewManagerFromConfig.
// Options are applied after the Manager is constructed but before it is
// returned, so they can wire dependencies that the base constructor does
// not accept (e.g. the migrator LLM).
type WiringOption func(*Manager)

// WithMigratorLLM injects a small-model Chatter so Migrate can propose
// richer constitutions from legacy bot prompts. Nil is ignored (the
// conservative fallback path runs). The daemon should pass the classifier
// or small-model client here when available.
func WithMigratorLLM(c llm.Chatter) WiringOption {
	return func(m *Manager) {
		if c != nil {
			m.SetMigratorLLM(c)
		}
	}
}

// NewManagerFromConfig constructs the full employee stack from the daemon
// config: ConstitutionStore, GoalStore, AuditStore, and the Manager that
// wires them together. It reuses the existing bot.Manager + bot.Store as
// the persistence/execution layer (the employee package wraps, not
// replaces, the bot framework).
//
// The resulting stores open three SQLite tables. When shareBotDB is true
// and botStore is non-nil, the constitution/goal/audit stores attach to
// the bot store's existing *sql.DB connection so the whole employee stack
// lives in one .db file (recommended: simplifies backup and FK cascades).
// When shareBotDB is false (or botStore is nil), the stores open a
// separate "employees.db" in the employees data dir.
//
// Returns (zero WiringResult, nil) when the employee layer is disabled
// (cfg.Employees.Enabled == false) and bots are also disabled — the daemon
// is then responsible for falling back to the legacy bot path.
func NewManagerFromConfig(
	ctx context.Context,
	cfg *config.Config,
	botMgr *bot.Manager,
	botStore *bot.Store,
	logger *slog.Logger,
	opts ...WiringOption,
) (WiringResult, error) {
	result := WiringResult{}

	if cfg == nil {
		return result, errors.New("employee wiring: nil config")
	}
	if logger == nil {
		logger = slog.Default()
	}
	empLog := logger.With("component", "employee-wiring")

	// Determine the employees data dir. Default: <daemon_data_dir>/employees.
	employeesDir := filepath.Join(cfg.Daemon.DataDir, "employees")
	if err := os.MkdirAll(employeesDir, 0o755); err != nil {
		return result, fmt.Errorf("employee wiring: create data dir: %w", err)
	}
	result.EmployeesDataDir = employeesDir

	// Decide whether to share the bot store's DB. We share when the bot
	// store exists and the data dirs match (a strong signal that the
	// operator intends a single SQLite file for both subsystems). We
	// also share when the employees config explicitly opts in via
	// cfg.Employees.Enabled && cfg.Bots.Enabled.
	shareDB := shouldShareDB(cfg, botStore)

	var sharedDB *sql.DB
	if shareDB && botStore != nil {
		// botStore doesn't expose its *sql.DB directly; we open the
		// connection by path. The path is derived from the bot data
		// dir configured by the daemon (mirror the pattern at
		// components.go:1937: filepath.Join(botDataDir, "bots.db")).
		botDBPath := filepath.Join(cfg.Bots.DataDir, "bots.db")
		if cfg.Bots.DataDir == "" {
			botDBPath = filepath.Join(cfg.Daemon.DataDir, "bots", "bots.db")
		}
		db, err := sql.Open("sqlite", botDBPath)
		if err != nil {
			empLog.Warn("employee wiring: open shared db failed; falling back to separate db",
				"path", botDBPath, "error", err)
		} else {
			sharedDB = db
			result.SharedDBPath = botDBPath
		}
	}

	// Construct ConstitutionStore.
	var (
		cs  *ConstitutionStore
		err error
	)
	if sharedDB != nil {
		cs, err = NewConstitutionStoreFromDB(sharedDB, empLog)
	} else {
		csPath := filepath.Join(employeesDir, "constitutions.db")
		cs, err = NewConstitutionStore(csPath, empLog)
	}
	if err != nil {
		return result, fmt.Errorf("employee wiring: constitution store: %w", err)
	}
	result.ConstitutionStore = cs

	// Construct GoalStore. The goal store uses the schema constant from
	// goal.go; when sharing, we reuse the same *sql.DB.
	var gs *GoalStore
	if sharedDB != nil {
		gs, err = newGoalStoreFromDB(sharedDB, empLog)
	} else {
		gsPath := filepath.Join(employeesDir, "goals.db")
		gs, err = NewGoalStore(gsPath, empLog)
	}
	if err != nil {
		// Non-fatal: goals degrade gracefully (Manager methods return
		// ErrNotImplemented). Log and continue.
		empLog.Warn("employee wiring: goal store init failed; goals unavailable",
			"error", err)
	} else {
		result.GoalStore = gs
	}

	// Standalone mode: the goal DB's bot_definitions table is the
	// schema-only stub created by migrate(). The employee FK must still
	// resolve for the CURRENT roster, so mirror every existing bot
	// definition into the stub (INSERT OR IGNORE — idempotent across
	// restarts). Bot removal does not remove the mirror row: goals
	// outlive their employee's definition, matching the shared-DB contract
	// where the row is the FK anchor. Best-effort: a roster read failure
	// skips mirroring (wiring must not fail because the roster is
	// momentarily unreadable).
	if sharedDB == nil && botStore != nil && gs != nil {
		mirrorRosterIntoStandalone(ctx, botStore, gs.db, empLog)
	}

	// Construct AuditStore. Same sharing pattern.
	var as *AuditStore
	if sharedDB != nil {
		as, err = NewAuditStoreFromDB(sharedDB)
	} else {
		asPath := filepath.Join(employeesDir, "audit.db")
		as, err = NewAuditStore(asPath)
	}
	if err != nil {
		empLog.Warn("employee wiring: audit store init failed; audit unavailable",
			"error", err)
	} else {
		result.AuditStore = as
	}

	// Mirror the roster into the audit DB's stub too (same FK shape).
	if sharedDB == nil && botStore != nil && as != nil {
		mirrorRosterIntoStandalone(ctx, botStore, as.db, empLog)
	}

	// Construct the audit chain store (tamper-evident-audit-log leaf 02)
	// mirroring the shared/standalone duality of the findings store above.
	//
	// Ownership: on the shared-DB path the chain store wraps the SAME
	// *sql.DB pool as the other employee stores and is never closed
	// independently (closing is owned by whoever closes the shared handle,
	// e.g. the daemon's AuditStore.Close). On the standalone path the
	// chain store opens audit_chain.db next to audit.db and owns that
	// handle; its lifetime matches the daemon process, the same convention
	// as the other stores wired here (wiring does not manage teardown).
	//
	// Construction is non-fatal: a chain failure leaves the findings store
	// fully functional with chaining disabled (master.md C5 — findings
	// remain the primary record; nil emitter = chaining disabled).
	var chainStore *auditlog.Store
	if sharedDB != nil {
		// OpenStoreFromDB migrates and pins the shared pool to one
		// connection, which serializes chain appends at the SQLite level.
		chainStore, err = auditlog.OpenStoreFromDB(sharedDB, logger)
	} else {
		chainStore, err = auditlog.OpenStore(
			filepath.Join(employeesDir, "audit_chain.db"), logger)
	}
	if err != nil {
		empLog.Warn("employee wiring: audit chain store init failed; chaining disabled",
			"error", err)
		chainStore = nil
	}
	if as != nil && chainStore != nil {
		as.SetChainEmitter(chainStore)
	}

	// Construct the Manager with all stores wired. Pass the undecorated
	// logger: NewManagerWithStores applies its own "employee-manager"
	// component attribute. Passing empLog here would stack
	// "component=employee-wiring component=employee-manager ..." into a
	// single record with duplicated/competing keys.
	mgr := NewManagerWithStores(botMgr, botStore, cs, gs, as, logger)
	// Production cron scheduler install. NewManager (test/gate path) does
	// this itself; the wiring path goes through NewManagerWithStores,
	// which never saw the scheduler. Without this m.Cron stays nil and
	// every enabled cron trigger is dead in production.
	mgr.installCronScheduler(botMgr)
	// Standalone mode: register the goal/audit DB handles so Hire mirrors
	// new employees into their bot_definitions stubs (the wiring-time
	// mirrorRosterIntoStandalone pass only covers the pre-existing roster).
	if sharedDB == nil {
		var standaloneDBs []*sql.DB
		if gs != nil {
			standaloneDBs = append(standaloneDBs, gs.db)
		}
		if as != nil {
			standaloneDBs = append(standaloneDBs, as.db)
		}
		mgr.SetStandaloneEmployeeDBs(standaloneDBs)
	}
	result.Manager = mgr

	// Hand the chain handle to the RPC layer (agents.audit.verify). The
	// daemon constructs the employee RPCHandler with the Manager alone,
	// so the handle threads through the Manager rather than a direct
	// RPCHandler field poke.
	if chainStore != nil {
		mgr.SetAuditChain(chainStore.ChainDB())

		// Periodic off-host anchoring (master.md C6). Hourly by default.
		// bughunt D4: the job used to run on the raw wiring ctx (the
		// daemon passes context.Background() into NewManagerFromConfig),
		// which no shutdown path cancels — the hourly ticker kept reading
		// the store's pool after every stop (one leaked goroutine per
		// restart). Derive a child ctx, run the job on it, and hand the
		// cancel back as StopAnchor so stopComponents can end it.
		anchorCtx, anchorCancel := context.WithCancel(ctx)
		anchorJob := auditlog.NewAnchorJob(chainStore,
			employeesDir, auditlog.DefaultAnchorInterval, logger)
		go anchorJob.Run(anchorCtx)
		result.StopAnchor = anchorCancel
	}

	// Apply optional wiring (e.g. migrator LLM injection). Each option is
	// nil-guarded internally.
	for _, opt := range opts {
		if opt != nil {
			opt(mgr)
		}
	}

	empLog.Info("employee stack wired",
		"shared_db", sharedDB != nil,
		"constitution_store", cs != nil,
		"goal_store", gs != nil,
		"audit_store", as != nil,
		"employees_dir", employeesDir,
		"migrator_llm", mgr.migratorLLM != nil,
	)
	return result, nil
}

// shouldShareDB decides whether the employee stores should share the bot
// store's SQLite database. We share when both bots and employees are
// enabled (the spec's "employees layer over bots" pattern) and the bot
// store exists.
func shouldShareDB(cfg *config.Config, botStore *bot.Store) bool {
	if botStore == nil || cfg == nil {
		return false
	}
	return cfg.Employees.Enabled && cfg.Bots.Enabled
}

// mirrorRosterIntoStandalone copies every bot definition ID from the bot
// store into a standalone employee DB's bot_definitions stub so the
// employee_id FK keeps resolving for the current roster. INSERT OR IGNORE
// keeps it idempotent across restarts. Best-effort: errors are logged and
// swallowed — a roster read or mirror failure degrades to "new goals for
// that employee fail FK validation" instead of failing daemon startup.
func mirrorRosterIntoStandalone(ctx context.Context, botStore *bot.Store, db *sql.DB, log *slog.Logger) {
	defs, err := botStore.List(ctx)
	if err != nil {
		log.Warn("employee wiring: mirror roster into standalone db failed (list)",
			"error", err)
		return
	}
	for _, def := range defs {
		if def.ID == "" {
			continue
		}
		if _, err := db.ExecContext(ctx,
			`INSERT OR IGNORE INTO bot_definitions (id, data, created_at, updated_at) VALUES (?, '{}', ?, ?)`,
			def.ID,
			def.CreatedAt.UTC().Format(time.RFC3339),
			def.UpdatedAt.UTC().Format(time.RFC3339),
		); err != nil {
			log.Warn("employee wiring: mirror roster into standalone db failed (insert)",
				"employee_id", def.ID, "error", err)
		}
	}
}

// botDefinitionsStubSQL creates an empty, schema-only bot_definitions
// table matching internal/bot/store.go's definition. Employee tables
// (employee_goals, employee_audit_findings) declare FOREIGN KEY
// (employee_id) REFERENCES bot_definitions(id); when the wiring routes a
// store onto a standalone database (bots disabled → no real bot store in
// that file), the referenced table would not exist and every insert would
// fail with "no such table: main.bot_definitions". Applying this stub in
// each store's migrate() keeps the FK enforced — it stays a no-op on the
// shared bots.db, where the real bot_definitions already exists.
const botDefinitionsStubSQL = `CREATE TABLE IF NOT EXISTS bot_definitions (
    id          TEXT PRIMARY KEY,
    data        TEXT NOT NULL,
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);`

// newGoalStoreFromDB wraps an existing *sql.DB connection for the goal
// store. This mirrors NewGoalStore but skips the open step. Defined here
// (not goal.go) so the goal package doesn't need to know about the wiring.
func newGoalStoreFromDB(db *sql.DB, log *slog.Logger) (*GoalStore, error) {
	if log == nil {
		log = slog.Default()
	}
	s := &GoalStore{db: db, log: log}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("migrate goal db: %w", err)
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return s, nil
}
