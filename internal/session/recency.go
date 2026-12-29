package session

import (
	"time"

	"github.com/bhodgens/meept/internal/migrate"
)

// recencyTime formats t as the fixed-width, lexically-sortable UTC
// timestamp for the sessions/session_threads recency columns (and every
// other canonical fixed-width session column: created_at, last_activity,
// last_user_message_at, designation_*). The single layout source of truth
// is migrate.IsoTimeLayout (issue #173; GC1/C-A1) — this wrapper exists
// only so existing internal/session call sites keep their short name.
//
// Why fixed width: every ordering query against these columns is a lexical
// string comparison. time.RFC3339 truncates to whole seconds (ties inside
// one wall second sort by fetch order); time.RFC3339Nano trims trailing
// fraction zeros ("...1833Z" sorts ABOVE "...183388Z" because 'Z' > any
// digit). The fixed-width shape keeps lexical ordering and exact equality
// sound. Readers use time.Parse(time.RFC3339Nano, ...): that layout accepts
// both the padded shape and legacy second-precision / trimmed shapes.
func recencyTime(t time.Time) string {
	return migrate.IsoTime(t)
}

// nowRecency is the write helper for the last_activity bump sites.
func nowRecency() string {
	return migrate.IsoTimeNow()
}

// parseRecencyTime parses a recency-column value tolerant of both widths:
// the fixed-width padded shape writers emit AND legacy second-precision /
// trimmed rows predating the padding backfill. migrate.ParseIsoTime accepts
// all three generations (IsoTimeLayout, RFC3339, RFC3339Nano). Lenient by
// design (returns the zero time on malformed input): thread rows keep the
// pre-existing read posture where parse failures degrade to zero.
func parseRecencyTime(s string) time.Time {
	t, _ := migrate.ParseIsoTime(s) //nolint:errcheck // lenient legacy fallback; zero time is the documented degradation
	return t
}

// messageTimestamp formats t as the canonical session_messages.timestamp
// value: RFC3339 seconds, UTC-normalized (GC1/C-A1). Every message write
// path must route through this helper — a local-offset timestamp must never
// land in the column.
func messageTimestamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// normalizeMessageTimestamp rewrites an existing/legacy message timestamp
// string to the canonical UTC RFC3339 seconds form. Values that do not parse
// as RFC3339 (with or without fractional seconds) are returned unchanged so
// a malformed legacy row can never break a fork or migration.
func normalizeMessageTimestamp(s string) string {
	t, err := migrate.ParseIsoTime(s)
	if err != nil {
		return s
	}
	return messageTimestamp(t)
}
