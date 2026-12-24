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

import "regexp"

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
// MaxMessageLen.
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
		msg = msg[:MaxMessageLen] + "...(truncated)"
	}
	return msg
}
