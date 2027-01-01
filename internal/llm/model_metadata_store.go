package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite" // sqlite driver registration

	"github.com/bhodgens/meept/internal/pathutil"
)

// ModelMetadata is one provider/model row of discovered (or externally
// supplied) model metadata persisted in model_metadata.db (issue #599).
// It is the "discovered" tier of the effective-model precedence:
//
//  1. explicit models.json5 per-model values ALWAYS win
//  2. discovered metadata fills blank/absent config values
//  3. static built-in catalog defaults are the last resort
//
// The store is additive: an upsert only overwrites fields a later fetch
// actually supplied (zero value = "not reported by this fetch").
type ModelMetadata struct {
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	ContextLimit int       `json:"context_limit"`
	MaxOutput    int       `json:"max_output"`
	Capabilities []string  `json:"capabilities,omitempty"`
	InputCost    float64   `json:"input_cost,omitempty"`
	OutputCost   float64   `json:"output_cost,omitempty"`
	Source       string    `json:"source,omitempty"`
	FetchedAt    time.Time `json:"fetched_at,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitempty"`
}

// Key returns the registry key form "provider/model".
func (m ModelMetadata) Key() string { return m.Provider + "/" + m.Model }

// ModelMetadataStore is the persistence seam ContextDiscovery writes through.
// Both methods are nil-safe on the concrete store so a nil store degrades to
// "memory only" without panics.
type ModelMetadataStore interface {
	// LoadAll returns every persisted row keyed by "provider/model".
	LoadAll() (map[string]ModelMetadata, error)
	// Upsert adds or additively updates one provider/model row.
	Upsert(meta ModelMetadata) error
}

// SQLiteModelMetadataStore persists ModelMetadata rows in a SQLite database
// (default $MEEPT_HOME/model_metadata.db). Survives restarts; the daemon
// loads it read-only at boot so blank config values are backfilled before
// the first discovery sync (even when network discovery is disabled).
type SQLiteModelMetadataStore struct {
	db     *sqlx.DB
	logger *slog.Logger
}

// MeepHomeDir resolves the meept home directory the same way the config
// package does: MEEPT_HOME when set (leading "~/" expanded), else ~/.meept.
// Mirrors config.MeeptHome locally because internal/llm cannot import
// internal/config (import cycle).
func meepHomeDir() string {
	home := strings.TrimSpace(os.Getenv("MEEPT_HOME"))
	if strings.HasPrefix(home, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, home[2:])
		}
	}
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".meept")
		} else {
			home = ".meept"
		}
	}
	return home
}

// ModelMetadataDBPath returns the default store path:
// $MEEPT_HOME/model_metadata.db (honoring MEEPT_HOME and ~ expansion).
func ModelMetadataDBPath() string {
	return filepath.Join(meepHomeDir(), "model_metadata.db")
}

// OpenModelMetadataStore opens (creating if needed) the metadata store at
// path. The parent directory is created (0700). Mirrors RoutingLogger's
// SQLite conventions: WAL journal, busy timeout, MaxOpenConns(1).
func OpenModelMetadataStore(path string, logger *slog.Logger) (*SQLiteModelMetadataStore, error) {
	if logger == nil {
		logger = slog.Default()
	}
	path = pathutil.ExpandPath(path)
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("model metadata store: create dir: %w", err)
		}
	}
	db, err := sqlx.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("model metadata store: open: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &SQLiteModelMetadataStore{db: db, logger: logger.With("component", "model-metadata-store")}
	if err := s.initSchema(); err != nil {
		if cerr := db.Close(); cerr != nil {
			logger.Warn("model metadata store: close after schema failure", "error", cerr)
		}
		return nil, fmt.Errorf("model metadata store: schema: %w", err)
	}
	return s, nil
}

func (s *SQLiteModelMetadataStore) initSchema() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("model metadata store: nil store")
	}
	_, err := s.db.ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS model_metadata (
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			context_limit INTEGER NOT NULL DEFAULT 0,
			max_output INTEGER NOT NULL DEFAULT 0,
			capabilities TEXT NOT NULL DEFAULT '[]',
			input_cost REAL NOT NULL DEFAULT 0,
			output_cost REAL NOT NULL DEFAULT 0,
			source TEXT NOT NULL DEFAULT '',
			fetched_at TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (provider, model)
		);
	`)
	return err
}

// Close closes the underlying database handle. Nil-safe.
func (s *SQLiteModelMetadataStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// LoadAll returns every persisted row keyed by "provider/model".
// Nil-safe: a nil store returns an empty map.
func (s *SQLiteModelMetadataStore) LoadAll() (map[string]ModelMetadata, error) {
	out := make(map[string]ModelMetadata)
	if s == nil || s.db == nil {
		return out, nil
	}
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT provider, model, context_limit, max_output, capabilities,
		       input_cost, output_cost, source, fetched_at, updated_at
		FROM model_metadata ORDER BY provider, model`)
	if err != nil {
		return nil, fmt.Errorf("model metadata store: load: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			meta                          ModelMetadata
			capsRaw, fetchedAt, updatedAt string
		)
		if err := rows.Scan(&meta.Provider, &meta.Model, &meta.ContextLimit, &meta.MaxOutput,
			&capsRaw, &meta.InputCost, &meta.OutputCost, &meta.Source, &fetchedAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("model metadata store: scan: %w", err)
		}
		if capsRaw != "" && capsRaw != "[]" {
			var caps []string
			if err := json.Unmarshal([]byte(capsRaw), &caps); err != nil {
				return nil, fmt.Errorf("model metadata store: decode capabilities for %s/%s: %w", meta.Provider, meta.Model, err)
			}
			meta.Capabilities = caps
		}
		if fetchedAt != "" {
			if t, err := time.Parse(time.RFC3339Nano, fetchedAt); err == nil {
				meta.FetchedAt = t
			}
		}
		if updatedAt != "" {
			if t, err := time.Parse(time.RFC3339Nano, updatedAt); err == nil {
				meta.UpdatedAt = t
			}
		}
		out[meta.Key()] = meta
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("model metadata store: rows: %w", err)
	}
	return out, nil
}

// Upsert adds or ADDITIVELY updates one provider/model row: a field the new
// record leaves at its zero value keeps the previously stored value (a
// context-only discovery sync never erases max_output/pricing/capabilities
// from another source). Nil-safe.
func (s *SQLiteModelMetadataStore) Upsert(meta ModelMetadata) error {
	if s == nil || s.db == nil {
		return nil
	}
	if meta.Provider == "" || meta.Model == "" {
		return fmt.Errorf("model metadata store: provider and model are required")
	}
	now := time.Now().UTC()
	if meta.UpdatedAt.IsZero() {
		meta.UpdatedAt = now
	}
	caps := "[]"
	if len(meta.Capabilities) > 0 {
		b, err := json.Marshal(meta.Capabilities)
		if err != nil {
			return fmt.Errorf("model metadata store: encode capabilities: %w", err)
		}
		caps = string(b)
	}
	fetched := ""
	if !meta.FetchedAt.IsZero() {
		fetched = meta.FetchedAt.UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO model_metadata
			(provider, model, context_limit, max_output, capabilities,
			 input_cost, output_cost, source, fetched_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, model) DO UPDATE SET
			context_limit = CASE WHEN excluded.context_limit > 0 THEN excluded.context_limit ELSE model_metadata.context_limit END,
			max_output    = CASE WHEN excluded.max_output    > 0 THEN excluded.max_output    ELSE model_metadata.max_output    END,
			capabilities  = CASE WHEN excluded.capabilities != '[]' THEN excluded.capabilities ELSE model_metadata.capabilities END,
			input_cost    = CASE WHEN excluded.input_cost   > 0 THEN excluded.input_cost   ELSE model_metadata.input_cost   END,
			output_cost   = CASE WHEN excluded.output_cost  > 0 THEN excluded.output_cost  ELSE model_metadata.output_cost  END,
			source        = CASE WHEN excluded.source      != '' THEN excluded.source      ELSE model_metadata.source      END,
			fetched_at    = CASE WHEN excluded.fetched_at  != '' THEN excluded.fetched_at  ELSE model_metadata.fetched_at  END,
			updated_at    = excluded.updated_at`,
		meta.Provider, meta.Model, meta.ContextLimit, meta.MaxOutput, caps,
		meta.InputCost, meta.OutputCost, meta.Source, fetched, meta.UpdatedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("model metadata store: upsert: %w", err)
	}
	return nil
}

// LoadStoredModelMetadata opens path read-only-ish (opening an absent store
// would create it, so an absent file yields an empty map without creating
// anything) and returns all rows keyed by "provider/model". Best-effort:
// any failure logs and returns an empty map — callers treat persistence as
// an enhancement, never a boot-fail.
func LoadStoredModelMetadata(path string, logger *slog.Logger) map[string]ModelMetadata {
	expanded := pathutil.ExpandPath(path)
	if _, err := os.Stat(expanded); err != nil {
		return map[string]ModelMetadata{}
	}
	store, err := OpenModelMetadataStore(expanded, logger)
	if err != nil {
		if logger != nil {
			logger.Warn("model metadata store unavailable; using defaults", "path", expanded, "error", err)
		}
		return map[string]ModelMetadata{}
	}
	defer func() {
		if cerr := store.Close(); cerr != nil && logger != nil {
			logger.Warn("model metadata store close failed", "error", cerr)
		}
	}()
	all, err := store.LoadAll()
	if err != nil {
		if logger != nil {
			logger.Warn("model metadata store load failed; using defaults", "error", err)
		}
		return map[string]ModelMetadata{}
	}
	return all
}
