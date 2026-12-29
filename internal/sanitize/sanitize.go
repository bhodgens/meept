// Package sanitize provides the shared error-message sanitization used by
// HTTP surfaces before messages reach clients.
//
// Issue #20: internal/comm/http/server.go and internal/employee/api_sanitize.go
// previously carried byte-identical copies of these regexes because
// internal/comm/http imports internal/employee when wiring handlers, so
// employee could not import comm/http back. This leaf package depends on
// nothing outside the standard library, so both sides import it and the
// duplication is gone.
package sanitize

import (
	"regexp"
	"unicode/utf8"
)

// MaxMessageLen is the longest sanitized message that is passed through
// untruncated.
const MaxMessageLen = 1024

var (
	// AbsPathRe matches Unix absolute paths and Windows drive-letter paths.
	AbsPathRe = regexp.MustCompile(`(?:/[A-Za-z0-9._-]+)+(?:\.[A-Za-z0-9]+)?|[A-Za-z]:\\[A-Za-z0-9._\\-]+`)
	// GoImportPathRe matches domain/pkg import paths like
	// "github.com/bhodgens/meept/...".
	GoImportPathRe = regexp.MustCompile(`[a-z0-9.-]+\.[a-z]{2,}/[A-Za-z0-9._/-]+`)
	// FileLineRe matches "file.go:42:" or "file.go:42:43:" prefixes.
	FileLineRe = regexp.MustCompile(`[A-Za-z0-9_-]+\.go:\d+(?::\d+)?:\s*`)
)

// ErrMessage strips filesystem paths and Go package/import paths from error
// messages before sending them to HTTP clients, then truncates to
// MaxMessageLen bytes on a RUNE boundary (A9, bughunt 2026-12-27: a plain
// byte slice split a multi-byte rune and made the JSON encoder emit U+FFFD).
// The repo's other bound helpers (boundToolCallString,
// truncateStepToolCallArgs) are rune-safe; this matches them.
//
// Sanitization is conservative: only paths and Go package paths are stripped.
// Sentinel error messages (e.g. "job not found: foo") pass through unchanged
// because they typically contain operator-controlled IDs.
func ErrMessage(msg string) string {
	// Strip absolute paths: /Users/x, /home/x, /tmp/x, C:\Users\x, etc.
	msg = AbsPathRe.ReplaceAllString(msg, "<path>")
	// Strip Go package paths: github.com/x/y/z, example.com/pkg/sub
	msg = GoImportPathRe.ReplaceAllString(msg, "<pkg>")
	// Collapse "file.go:NN:" debug prefixes that survive the above.
	msg = FileLineRe.ReplaceAllString(msg, "")
	if len(msg) > MaxMessageLen {
		msg = truncateRunes(msg, MaxMessageLen) + "...(truncated)"
	}
	return msg
}

// truncateRunes returns the longest prefix of s that ends on a UTF-8 rune
// boundary at or before maxBytes bytes. A trailing partial rune is dropped
// rather than split, so the result is always valid UTF-8.
func truncateRunes(s string, maxBytes int) string {
	cut := maxBytes
	// A UTF-8 rune is at most 4 bytes, so this walks back at most 3 steps.
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
