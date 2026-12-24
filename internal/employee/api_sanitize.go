// Package employee -- api_sanitize.go wires the employee HTTP API's error
// sanitizer to the shared internal/sanitize package (issue #20).
//
// These patterns used to be byte-identical copies of internal/comm/http/
// server.go's regexes, duplicated here only because internal/comm/http
// imports internal/employee when wiring the handler, so employee could not
// import comm/http back. internal/sanitize depends on nothing outside the
// standard library, so both sides import it and the copies are gone: a change
// to a pattern now applies to every HTTP surface automatically.
//
// The aliases below keep api_handlers.go's sanitizeAgentErr call sites intact;
// they are the same compiled *regexp.Regexp values as the shared package's.
package employee

import "github.com/bhodgens/meept/internal/sanitize"

var (
	// absPathReAgent matches Unix absolute paths and Windows drive-letter paths.
	absPathReAgent = sanitize.AbsPathRe
	// goImportPathReAgent matches domain/pkg import paths like
	// "github.com/bhodgens/meept/...".
	goImportPathReAgent = sanitize.GoImportPathRe
	// fileLineReAgent matches "file.go:42:" or "file.go:42:43:" prefixes.
	fileLineReAgent = sanitize.FileLineRe
)
