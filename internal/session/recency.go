package session

import "time"

// sessionRecencyLayout is the fixed-width RFC3339 layout used for the
// sessions table's created_at/last_activity columns: always 9 fraction
// digits, always UTC 'Z', always exactly 30 characters (issue #173).
//
// Why not time.RFC3339: it truncates to whole seconds, so two activity
// events in one wall-clock second write IDENTICAL strings. The sessions
// picker sorts those strings (and SQLite ORDER BYs them); ties then fall
// back to fetch order, not activity order — row 0 stops being the
// newest-activity session the Enter-switch contract promises.
//
// Why not time.RFC3339Nano: it TRIMS trailing fraction zeros, so
// ".183300" serializes as ".1833Z" (24 chars) while ".183388" stays
// ".183388Z". Every ordering query against these columns is a lexical
// string comparison, and at the first differing character 'Z' (0x5A)
// sorts ABOVE any digit — the older trimmed row reads as newer (exactly
// the inversion internal/memory documented for issue #196). Fixed-width
// text keeps both lexical ordering and exact equality sound.
//
// Padded legacy rows sort BEFORE same-second fractional rows by the
// prefix rule: "...SS.000000000Z" is a strict prefix of "...SS.123Z..."
// — TestSQLiteStore_RecencyCrossFormatOrdering pins it.
const sessionRecencyLayout = "2006-01-02T15:04:05.000000000Z07:00"

// recencyTime formats t as the fixed-width, lexically-sortable UTC
// timestamp for the sessions table's recency columns. Readers use
// time.Parse(time.RFC3339Nano, ...): that layout accepts both the padded
// shape and the legacy second-precision / trimmed shapes.
func recencyTime(t time.Time) string {
	return t.UTC().Format(sessionRecencyLayout)
}

// nowRecency is the write helper for the last_activity bump sites.
func nowRecency() string {
	return recencyTime(time.Now())
}

// parseRecencyTime parses a recency-column value tolerant of both widths:
// the fixed-width padded shape writers emit AND legacy second-precision /
// trimmed rows predating the padding backfill. time.RFC3339Nano accepts
// both shapes; the RFC3339 retry is a belt-and-braces fallback. Lenient
// by design (returns the zero time on malformed input): thread rows keep
// the pre-existing read posture where parse failures degrade to zero.
func parseRecencyTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, s) //nolint:errcheck // lenient legacy fallback; zero time is the documented degradation
	return t
}
