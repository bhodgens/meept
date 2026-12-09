# Edit safety net (editguard)

Pre-image backups and post-edit verification for the file-mutating tools.
Package: `internal/tools/guard` (stdlib-only file I/O, no tool/config
dependencies); wiring helpers live in
`internal/tools/builtin/editguard_wiring.go`.

## What the guard does

- `Guard.Snapshot(path, pre)` writes the file's PRE-IMAGE bytes to
  `<backup-dir>/<basename>.<pathhash16>.<20-digit-unixnano>.bak`, where
  `pathhash16` is the first 16 hex chars of the SHA-256 of the FULL
  logical path (dir created 0o700, file 0o600). The prune pool is keyed
  on that full-path derivation — the 20 newest backups **per path**
  survive (not per basename, and not globally), so two same-named files
  in different directories hold DISTINCT backup sets and neither's
  snapshots evict the other's. Total pool size is bounded at 20 ×
  (distinct paths ever snapshotted). Returns the backup path. A failed
  prune is reported at WARN (with the dropped count and the path) and
  never fails the snapshot itself.
- `Guard.Verify(path, want)` re-reads the file after the write and
  SHA256-compares it against the intended bytes; on mismatch the error
  names the path plus expected/actual short hashes (prefixed
  `editguard`).
- `Guard.BackupsFor(path)` lists that path's surviving backups,
  newest first (revert surfaces are future work; no non-test consumer
  yet).
- All public methods are nil-receiver safe (no-ops), so callers can wire
  the guard without nil checks. `InitGuard(dir)` installs the process
  default; `DefaultSnapshot`/`DefaultVerify` delegate to it.

The daemon wires the store at startup:
`guard.InitGuard(filepath.Join(cfg.Daemon.DataDir, "editguard"))`
(`internal/daemon/components.go`). Backups therefore live under the
daemon data dir and survive across restarts.

## The six wired write sites

Every destructive tool write wraps the same pair:
`editGuardSnapshot` before the write, `editGuardVerify` after it
(site tag names the surface in errors and telemetry):

| # | Site | Location |
|---|---|---|
| 1 | `file_edit` direct write | `internal/tools/builtin/file_edit.go` |
| 2 | `file_edit` stale-anchor recovery write | same file |
| 3 | `file_edit` session-chain recovery write | same file |
| 4 | `file_write` overwrite path | `internal/tools/builtin/filesystem.go` (new-file and append writes take NO snapshot — there is no pre-image to lose) |
| 5 | `file_delete` | same file (snapshot only; no verify after an unlink — the backup IS the remaining copy). The pre-image read and the delete decision share ONE read: a target that vanishes or becomes unreadable before the pre-image read ABORTS the delete (error, no backup) instead of storing empty bytes |
| 6 | `resolve` AcceptChange apply | `internal/tools/builtin/resolve.go` |

## Fail-open snapshot semantics

Snapshot failure NEVER blocks the edit: `editGuardSnapshot` logs a
site-tagged WARN and returns `""`, and the tool proceeds without a
backup. The model-facing success result carries exactly one appended
`\n[editguard backup: <path>]` line when — and only when — a snapshot
was taken, so the operator (and the model) can always tell whether a
recoverable backup exists. A verify failure, by contrast, FAILS the
tool result: `Success: false` with an error naming `editguard`, the
file path, and the backup path — a self-sufficient recovery message.

`editGuardVerify` runs only inside the six wired sites above (via the
shared helper) — there is no background or post-hoc verification pass.

## Tests

Unit: `internal/tools/guard/guard_test.go` (snapshot shape/uniqueness,
verify match/mismatch/unreadable, prune-to-20-per-path,
same-basename-distinct-dirs distinctness, prune-failure WARN capture,
`BackupsFor` ordering, nil-receiver no-ops, invalid backup dir).
Integration: `internal/tools/builtin/editguard_integration_test.go`
(one test per wired site, marker-line assertions, and the
invalid-guard-dir fail-open case). Plan tree:
`plans/edit-tool-safety-net/`.
