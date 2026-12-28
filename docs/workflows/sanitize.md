# sanitize -- shared error-message sanitizer

Package: `internal/sanitize`. Extracted under issue #20 from
`internal/comm/http/server.go` and `internal/employee/api_sanitize.go`.

## Problem

`internal/employee` cannot import `internal/comm/http` (http imports employee
when wiring handlers), so employee carried byte-identical copies of the http
sanitizer's regexes to scrub error messages before they reach HTTP clients.
Duplicated patterns risk drift: a fix applied to one copy silently misses the
other.

## Behavior

`sanitize.ErrMessage(msg)` is the single source of truth:

1. `AbsPathRe` replaces Unix absolute paths and Windows drive-letter paths
   with `<path>`.
2. `GoImportPathRe` replaces domain-style Go import paths with `<pkg>`.
3. `FileLineRe` collapses `file.go:NN:` / `file.go:NN:NN:` debug prefixes.
4. Messages longer than `MaxMessageLen` (1024) are truncated with the
   `...(truncated)` marker.

Sanitization is conservative: sentinel messages (e.g. "job not found: foo")
pass through unchanged, and it is idempotent.

Consumers: `internal/comm/http` (its `sanitizeErrMessage` now delegates to
`sanitize.ErrMessage`), `internal/employee` (`api_sanitize.go` aliases the
shared compiled regexes; `sanitizeAgentErr` keeps its 1024-byte cap
byte-for-byte), and `internal/comm/web` (its `writeError` passes the message
through `sanitize.ErrMessage`). The web server was the third byte-identical
copy (`webAbsPathRe` and friends); it was migrated onto this package by
`refactor(comm,web): dedupe sanitizer onto internal/sanitize (#321)` (commit
`1fbd2dee8`, 2026-12-23), so no consumer holds a local copy today.

The regression pin `TestConsumersUseSharedPackage` covers all three consumers
(`internal/comm/http/server.go`, `internal/comm/web/server.go`,
`internal/employee/api_sanitize.go`): it fails if any of them re-inlines one of
the three pattern literals or drops the import, so the duplication cannot
silently come back.

## Edge Cases

- The package depends on nothing outside the standard library, which is what
  breaks the http <-> employee import cycle.
- Truncation is byte-based, matching the pre-#20 behavior exactly.
