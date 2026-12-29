package archive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/migrate"
	"github.com/bhodgens/meept/internal/session"
)

const archiveMetaSchema = `
CREATE TABLE IF NOT EXISTS archive_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`

// archiveMetaKeys are the metadata keys stamped at archive creation (GC10).
var archiveMetaKeys = []string{"embedding_dim", "format_version", "created_at", "source"}

// archiveFileName returns the monthly archive base name for a last_activity
// instant: bucket = UTC month (sessions-YYYYMM.db).
func archiveFileName(lastActivity time.Time) string {
	return "sessions-" + lastActivity.UTC().Format("200601") + ".db"
}

// archivePath resolves a ledger archive_file value (base name or path) under
// the manager's archive directory.
func (m *Manager) archivePath(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(m.archiveDir, name)
}

// closeArchive closes an archive handle, logging (never discarding) any
// close error.
func closeArchive(db *sql.DB) {
	if db == nil {
		return
	}
	if err := db.Close(); err != nil {
		slog.Debug("archive: close handle", "error", err)
	}
}

// openArchiveWrite opens (or creates) an archive file read-write. Archives
// use rollback-journal mode so a later read-only open (?mode=ro) needs no
// WAL sidecar; foreign keys enforce aggregate consistency during copy/delete.
func openArchiveWrite(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(DELETE)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("archive: open %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// openArchiveReadOnly opens an existing archive read-only, matching the
// posture readers use (?mode=ro + busy timeout).
func openArchiveReadOnly(path string) (*sql.DB, error) {
	dsn := "file:" + path + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("archive: open readonly %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// archiveFileExists reports whether path exists as a non-empty regular file.
// A zero-byte file is treated as absent (fresh archive).
func archiveFileExists(path string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !st.IsDir() && st.Size() > 0
}

// fileSize returns the size of path, or 0 when it does not exist / cannot be
// stat'ed (used only for the byte-delta report field).
func fileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}

// ensureArchive opens path for writing and guarantees it is a valid archive:
// fresh files are migrated with the same DDL as hot plus archive_meta;
// existing files must carry matching embedding_dim/format_version metadata
// and (after additive migration when needed) identical schema to hot.
func (m *Manager) ensureArchive(ctx context.Context, path string) (*sql.DB, error) {
	fresh := !archiveFileExists(path)
	adb, err := openArchiveWrite(path)
	if err != nil {
		return nil, err
	}
	if fresh {
		if err := session.MigrateDB(adb, m.embeddingDim); err != nil {
			closeArchive(adb)
			return nil, fmt.Errorf("archive: migrate new archive %s: %w", filepath.Base(path), err)
		}
		if err := initArchiveMeta(ctx, adb, m.embeddingDim, m.nowUTC()); err != nil {
			closeArchive(adb)
			return nil, err
		}
		return adb, nil
	}
	if err := validateArchiveMeta(ctx, adb, m.embeddingDim); err != nil {
		closeArchive(adb)
		return nil, fmt.Errorf("archive: %s: %w", filepath.Base(path), err)
	}
	parity, err := m.schemaMatches(ctx, adb)
	if err != nil {
		closeArchive(adb)
		return nil, err
	}
	if !parity {
		// Additive schema evolution: bring the archive up to current DDL,
		// then require exact parity again.
		if err := session.MigrateDB(adb, m.embeddingDim); err != nil {
			closeArchive(adb)
			return nil, fmt.Errorf("archive: migrate existing archive %s: %w", filepath.Base(path), err)
		}
		parity, err = m.schemaMatches(ctx, adb)
		if err != nil {
			closeArchive(adb)
			return nil, err
		}
		if !parity {
			closeArchive(adb)
			return nil, fmt.Errorf("archive: %s schema does not match hot store after migration", filepath.Base(path))
		}
	}
	return adb, nil
}

// initArchiveMeta creates archive_meta and stamps the four metadata keys.
func initArchiveMeta(ctx context.Context, db *sql.DB, dim int, now time.Time) error {
	if _, err := db.ExecContext(ctx, archiveMetaSchema); err != nil {
		return fmt.Errorf("archive: create archive_meta: %w", err)
	}
	values := map[string]string{
		"embedding_dim":  strconv.Itoa(dim),
		"format_version": archiveFormatVersion,
		"created_at":     migrate.IsoTime(now),
		"source":         archiveSource,
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("archive: begin archive_meta tx: %w", err)
	}
	defer func() {
		if rErr := tx.Rollback(); rErr != nil && !errors.Is(rErr, sql.ErrTxDone) {
			slog.Debug("archive: rollback archive_meta", "error", rErr)
		}
	}()
	for _, key := range archiveMetaKeys {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO archive_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			key, values[key]); err != nil {
			return fmt.Errorf("archive: write meta %s: %w", key, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("archive: commit archive_meta: %w", err)
	}
	return nil
}

func readArchiveMeta(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM archive_meta`)
	if err != nil {
		return nil, fmt.Errorf("archive: read archive_meta: %w", err)
	}
	defer rows.Close()
	meta := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("archive: scan archive_meta: %w", err)
		}
		meta[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate archive_meta: %w", err)
	}
	if len(meta) == 0 {
		return nil, fmt.Errorf("archive_meta is empty or missing")
	}
	return meta, nil
}

// validateArchiveMeta asserts the archive's embedding_dim equals the hot
// store's dimension and its format_version is supported.
func validateArchiveMeta(ctx context.Context, db *sql.DB, wantDim int) error {
	meta, err := readArchiveMeta(ctx, db)
	if err != nil {
		return err
	}
	dimStr := strings.TrimSpace(meta["embedding_dim"])
	if dimStr == "" {
		return fmt.Errorf("archive_meta missing embedding_dim")
	}
	dim, err := strconv.Atoi(dimStr)
	if err != nil {
		return fmt.Errorf("archive_meta embedding_dim %q is not an integer", dimStr)
	}
	if dim != wantDim {
		return fmt.Errorf("embedding_dim mismatch: archive=%d hot=%d", dim, wantDim)
	}
	ver := strings.TrimSpace(meta["format_version"])
	if ver == "" {
		return fmt.Errorf("archive_meta missing format_version")
	}
	if ver != archiveFormatVersion {
		return fmt.Errorf("unsupported archive format_version %q (want %s)", ver, archiveFormatVersion)
	}
	return nil
}

// schemaMatches compares the hot store's user tables (minus archive-only /
// hot-only bookkeeping tables) against the archive's tables and column sets.
func (m *Manager) schemaMatches(ctx context.Context, adb *sql.DB) (bool, error) {
	hotTables, err := listUserTables(ctx, m.hotDB)
	if err != nil {
		return false, err
	}
	archTables, err := listUserTables(ctx, adb)
	if err != nil {
		return false, err
	}
	skip := map[string]bool{
		"archive_meta":            true,
		"session_rollover_ledger": true,
	}
	for _, name := range hotTables {
		if skip[name] {
			continue
		}
		if !containsString(archTables, name) {
			return false, nil
		}
		hcols, err := tableColumns(ctx, m.hotDB, name)
		if err != nil {
			return false, err
		}
		acols, err := tableColumns(ctx, adb, name)
		if err != nil {
			return false, err
		}
		if !sameStringSet(hcols, acols) {
			return false, nil
		}
	}
	return true, nil
}

func listUserTables(ctx context.Context, q sqlRunner) ([]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("archive: list tables: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("archive: scan table name: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("archive: iterate table names: %w", err)
	}
	return out, nil
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := make(map[string]bool, len(a))
	for _, s := range a {
		as[s] = true
	}
	for _, s := range b {
		if !as[s] {
			return false
		}
	}
	return true
}

func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
