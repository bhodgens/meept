package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// IsoTimeLayout is the fixed-width RFC3339 UTC layout shared by every store
// that orders/filters timestamp TEXT columns lexically: always 9 fraction
// digits, always the 'Z' suffix. Issue #196 established the shape in
// internal/memory (memory.IsoTime); #198 promoted the layout + writer here,
// next to FixedWidthTimeLen, because the legacy-shape predicates below assume
// exactly this wall-clock layout (positions 11/20). One source of truth keeps
// writer and padding migration from drifting apart (the drift guard #196
// pinned as TestIsoTimeWidthMatchesMigrate is now structural: same package).
const IsoTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// IsoTime formats t as the fixed-width, lexically-sortable UTC RFC3339
// timestamp (30 chars, always 9 fraction digits). time.RFC3339Nano must not
// be used for compared TEXT columns: it TRIMS trailing fraction zeros, so
// ".1833Z" (24 chars) sorts ABOVE ".183388Z" at the first differing
// character ('Z' 0x5A > any digit) — the older row reads as newer. Readers
// keep time.Parse(time.RFC3339Nano, ...): that layout accepts both the
// padded and the legacy trimmed shapes.
func IsoTime(t time.Time) string {
	return t.UTC().Format(IsoTimeLayout)
}

// IsoTimeNow formats the current instant with IsoTime (fixed-width UTC).
func IsoTimeNow() string {
	return IsoTime(time.Now())
}

// ParseIsoTime parses a timestamp written by any generation of the stores:
// the fixed-width IsoTimeLayout shape, RFC3339, or RFC3339Nano (Go trims
// trailing fraction zeros in the latter two, so legacy rows vary in width).
// Legacy rows may also carry a numeric offset instead of 'Z'; the returned
// time is always UTC-normalized so cross-store chronological comparisons are
// parse-based and vocabulary-independent. Bad input returns an error.
func ParseIsoTime(s string) (time.Time, error) {
	var lastErr error
	for _, layout := range []string{IsoTimeLayout, time.RFC3339, time.RFC3339Nano} {
		t, err := time.Parse(layout, s)
		if err == nil {
			return t.UTC(), nil
		}
		lastErr = err
	}
	return time.Time{}, fmt.Errorf("migrate: parse iso timestamp %q: %w", s, lastErr)
}

// FixedWidthTimeLen is the character width of the fixed-width RFC3339 UTC
// timestamp format that the IsoTime writer above emits (layout
// IsoTimeLayout, always 9 fraction digits, 'Z' suffix): 30. Kept in this
// package because the legacy-shape predicates below assume exactly this
// wall-clock layout (positions 11/20). TestIsoTimeMatchesPadPredicate pins
// IsoTime output to this width and proves a fresh IsoTime value never
// matches LegacyTimestampWhere (so padding can never rewrite it).
const FixedWidthTimeLen = 30

// LegacyTimestampWhere returns the shape predicate selecting only legacy,
// variable-width RFC3339Nano timestamp values (trailing fraction zeros
// trimmed at write time, e.g. ".1833Z" for .183300000). Deliberately
// narrow: NULLs, empty strings (nullable columns keep their sentinel
// untouched), full-width rows, and anything not shaped
// 'YYYY-MM-DDTHH:MM:SS(.frac)?Z' are left alone, so padding is idempotent
// and never rewrites an already-correct value.
func LegacyTimestampWhere(col string) string {
	return fmt.Sprintf(
		`%[1]s IS NOT NULL AND %[1]s != '' AND length(%[1]s) < %[2]d`+
			` AND substr(%[1]s, 11, 1) = 'T'`+
			` AND substr(%[1]s, length(%[1]s), 1) = 'Z'`+
			` AND (substr(%[1]s, 20, 1) = '.' OR substr(%[1]s, 20, 1) = 'Z')`,
		col, FixedWidthTimeLen)
}

// LegacyTimestampPadExpr rewrites a legacy-shape timestamp to fixed width
// purely in SQL: fraction digits (position 21..before the final 'Z') get
// zero-padded to 9; a second-precision timestamp ('...SSZ', no fraction)
// gets '.000000000' inserted. Padding a decimal fraction with trailing
// zeros preserves the exact instant — the migration rewrites
// representation, never value.
func LegacyTimestampPadExpr(col string) string {
	return fmt.Sprintf(
		`CASE WHEN substr(%[1]s, 20, 1) = '.' THEN`+
			` substr(%[1]s, 1, 20)`+
			` || substr(substr(%[1]s, 21, length(%[1]s) - 21) || '000000000', 1, 9) || 'Z'`+
			` ELSE substr(%[1]s, 1, 19) || '.000000000Z' END`,
		col)
}

// PadLegacyTimestampSQL builds the idempotent padding UPDATE for one
// timestamp column of one table. Table/column names must be store
// constants, never user input (#nosec G201/G202).
func PadLegacyTimestampSQL(table, col string) string {
	// #nosec G201 -- table/col are compile-time store constants, not user input
	//nolint:gosec // identifier interpolation from store config
	return fmt.Sprintf("UPDATE %s SET %s = %s WHERE %s",
		table, col, LegacyTimestampPadExpr(col), LegacyTimestampWhere(col))
}

// PadLegacyTimestampsSQL joins the padding UPDATEs for every timestamp
// column of a table into one multi-statement migration SQL (modernc.org
// /sqlite's Exec runs all statements, and Apply wraps them with the
// user_version bump in a single transaction).
func PadLegacyTimestampsSQL(table string, cols ...string) string {
	sql := ""
	for _, col := range cols {
		sql += PadLegacyTimestampSQL(table, col) + ";"
	}
	return sql
}

// LegacyPaddingPending returns a Guard predicate for a padding migration
// step: does any row still carry a variable-width legacy timestamp in one
// of the columns? Databases that never had legacy rows (fresh create) or
// were already padded record the version without re-running the DML.
func LegacyPaddingPending(table string, cols ...string) func(*sql.DB) (bool, error) {
	return func(db *sql.DB) (bool, error) {
		exists, err := TableExists(db, table)
		if err != nil {
			return false, err
		}
		if !exists {
			return false, nil
		}
		for _, col := range cols {
			// #nosec G201 -- table/col are compile-time store constants
			//nolint:gosec // identifier interpolation from store config
			q := fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %s WHERE %s)", table, LegacyTimestampWhere(col))
			var pending int
			if err := db.QueryRow(q).Scan(&pending); err != nil {
				// Column absent (a pre-column legacy db): nothing pending
				// for it — the column-adding steps run before this one.
				continue
			}
			if pending == 1 {
				return true, nil
			}
		}
		return false, nil
	}
}

// BackfillFixedWidthTimestamps pads legacy variable-width timestamps in
// place and reports how many column values were rewritten. It is
// idempotent by construction: the WHERE clause only matches short legacy
// shapes, so re-running affects zero rows. Missing columns are skipped
// (the caller's schema may predate them); other failures surface.
func BackfillFixedWidthTimestamps(ctx context.Context, db *sql.DB, table string, cols ...string) (int, error) {
	changed := 0
	for _, col := range cols {
		exists, err := TableExists(db, table)
		if err != nil {
			return changed, err
		}
		if !exists {
			return changed, nil
		}
		has, cerr := ColumnExists(db, table, col)
		if cerr != nil {
			return changed, fmt.Errorf("migrate: column probe %s.%s: %w", table, col, cerr)
		}
		if !has {
			continue
		}
		res, err := db.ExecContext(ctx, PadLegacyTimestampSQL(table, col))
		if err != nil {
			return changed, fmt.Errorf("migrate: pad legacy timestamps %s.%s: %w", table, col, err)
		}
		if n, err := res.RowsAffected(); err == nil {
			changed += int(n)
		}
	}
	return changed, nil
}
