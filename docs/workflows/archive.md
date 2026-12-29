# Session Archive

## Overview

Monthly time-series aging of `sessions.db` (`internal/session/archive/`,
session-fidelity C-H1 / master GC10). Hot `sessions.db` keeps recent
sessions; older whole-session aggregates move into monthly archive files
`sessions-YYYYMM.db` under the archive directory (default
`<data_dir>/archive`, overridable later by `session.aging.archive_dir`).

The bucket is the UTC month of the session's `last_activity`. Archive files
are immutable except during rollover copy, thaw move-back, and crash
recovery; readers open them read-only.

## Archive format

- Created by `session.MigrateDB(db, embeddingDim)` so the schema is identical
  to the hot store (`internal/session/store_sqlite.go` migrate DDL), including
  FTS5 (`session_messages_fts`, `session_messages_fts_trigram`), vec0
  (`session_message_vectors`), threads, designation history, projection
  cache, message edges, child descriptors, and turn leases.
- `archive_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)` carries
  `embedding_dim`, `format_version`, `created_at`, and `source`. Opening an
  existing archive asserts `embedding_dim` equals the hot store's dimension
  and `format_version` is supported; schema parity with hot is checked and an
  older archive is brought forward with the additive migrate DDL first.
- `internal/session/archive/archive_file.go` owns archive open/create,
  metadata stamping/validation, and the schema parity guard.

## Ledger and crash safety

The hot store carries `session_rollover_ledger`:

```sql
CREATE TABLE session_rollover_ledger (
  session_id TEXT PRIMARY KEY,
  archive_file TEXT NOT NULL,
  state TEXT NOT NULL,               -- committing | done | thawing
  message_id_map_json TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
```

States: `committing` (archive copy committed, hot rows pending delete),
`done` (hot deleted; session archive-resident), `thawing` (hot copy
committed, archive rows pending delete; the ledger row is deleted when the
thaw completes). Timestamps use the fixed-width `migrate.IsoTime` vocabulary.
A ledger row exists only for archive-resident sessions except during an
in-flight transition.

## Eligibility

`Manager.Eligible(ctx, RolloverOptions{SessionIDs})` selects:

```
(archived = 1 AND last_activity < now - grace_days)   -- default 45 days
OR (last_activity < now - cold_grace_days)           -- default 365 days
```

Excluded: sessions whose `last_activity` falls in the current UTC month
bucket, sessions with attached clients (`attached_clients != '[]'`), the
foreground session, sessions with a live turn/compaction lease
(`session_turn_leases`, or the `Options.LeaseActive` callback), sessions with
a parked turn (the `Options.ParkedTurns` callback over parks.db), and
sessions referenced by `child_descriptors` rows (parent or session id).
Non-empty `SessionIDs` narrows the scan to the named candidates while still
applying every rule.

### Collection members (`never_archive_hot`, `keep_hot_days`)

A session that belongs to any collection (`session_collection_members`) is a
retention promise:

- `never_archive_hot` (default true; `Options.NeverArchiveHot`) makes every
  collection member ineligible with reason `never archive hot sessions`. It
  also blocks the prune path, so a member is never archived or deleted while
  the toggle is on.
- With `never_archive_hot` off, `keep_hot_days` (default 90;
  `Options.KeepHotDays`) is an override deadline for members: a member is
  eligible once `last_activity < now - keep_hot_days`. The archived grace and
  cold grace windows do NOT apply to members.
- All existing exclusions still block members: current UTC month bucket,
  attached clients, foreground, live lease, parked turns, child descriptors.
  Non-members keep the default archived-grace / cold-grace rules unchanged.

## Rollover

`RolloverOptions{DryRun, SessionIDs}`; empty `SessionIDs` scans all eligible
sessions. `RolloverReport{Rolled, Skipped, Archives, Bytes, Pruned}` (JSON keys
`rolled`, `skipped`, `archives`, `bytes_archived`, `pruned`).

### Roll together (`roll_together`)

With `roll_together` on (default; `Options.RollTogether`), collection members
roll as a unit: collections sharing a session are unioned into one roll unit
(the union of their collections), and the unit rolls only when EVERY member
of the unit is eligible this run — otherwise the whole unit is skipped (all
unit member ids land in `Skipped` and stay hot). A rolling unit moves all its
members into ONE archive file bucketed by the UTC month of the most recently
active member's `last_activity`. Sessions in no collection keep their own
`last_activity` bucket. With `roll_together` off, each member rolls by its
own `last_activity` month. Archive rollover KEEPS `session_collection_members`
rows — a collection stays intact across the archive boundary.

### Prune instead of archive (`prune_instead_of_archive`)

With `prune_instead_of_archive` on, eligible sessions are deleted from hot
instead of archived: one hot transaction deletes the aggregate and the
session's `session_collection_members` rows (no archive file, no ledger row),
and the id is appended to `RolloverReport.Pruned` (JSON `pruned`, not
`Rolled`). `DryRun` reports the planned `Pruned` ids without writing. The
collection itself survives; only the pruned session's membership rows are
removed. `never_archive_hot` members are ineligible, so they are never
pruned.

Per session, in order:

1. Insert the ledger row with state `committing` (claim; an existing row
   claims the session and skips the duplicate).
2. One archive transaction copies the aggregate with explicit,
   schema-intersected column lists (`PRAGMA table_info` intersection, never
   `SELECT *`): `sessions`, `session_messages`, `session_tool_calls`,
   `session_messages_fts`, `session_messages_fts_trigram` (rowid preserved),
   `session_message_vectors`, `session_threads`, `designation_history`,
   `session_projection_cache`, `session_message_edges`. The message INSERT
   triggers are dropped inside the transaction and recreated before commit so
   the explicit FTS copy is the single source of rows.
3. Verify per-table hot/archive row counts and `PRAGMA integrity_check`
   before committing the archive transaction.
4. One hot transaction deletes the aggregate (explicit FTS, vector, tool
   call, edge, projection, designation-history, lease deletes plus
   `session_messages`/`threads`/`sessions`) and flips the ledger row to
   `done`.

`DryRun` computes the plan (including planned archive counts) without writing
ledger rows, archive files, or hot rows. `Manager.VacuumHot(ctx)` runs
`VACUUM` followed by `PRAGMA wal_checkpoint(TRUNCATE)` on hot.

## Recovery

`Manager.Recover(ctx)` returns `RecoverReport{CompletedRollovers,
CompletedThaws, OrphanArchiveSessions}` and is idempotent:

- `committing` with the archive session present: delete the hot aggregate and
  mark the ledger `done`. With no archive session (crash before the copy
  committed): release the ledger claim, leaving hot intact.
- `thawing` with the hot session present: delete the archive aggregate and
  remove the ledger row. With no hot copy: restore the ledger to `done`
  (archive remains authoritative).
- `done`: no work.
- Archive-resident sessions with no ledger row are reported as orphans and
  left untouched (never auto-deleted).

## Configuration and surfaces

Daemon config (`[session.aging]`: `enabled=false`, `grace_days=45`,
`cold_grace_days=365`, `archive_dir=""` = `<data_dir>/archive`,
`search_archives=false`, `auto_thaw=true`, `interval_hours=24`,
`keep_hot_days=90`, `never_archive_hot=true`, `roll_together=true`,
`prune_instead_of_archive=false`) is wired at
daemon boot (`internal/daemon/components_boot_session.go`): `archive.Options`
takes `KeepHotDays`, `EffectiveNeverArchiveHot()`, `EffectiveRollTogether()`,
and `PruneInsteadOfArchive` from `cfg.Session.Aging` (nil `*bool` pointers mean
true; `keep_hot_days` 0 normalizes to 90 and negatives fail validation).

- The boot stage builds `archive.Manager` + `archive.ArchivedStore` over the
  hot SQLite store and installs the facade as `Components.SessionStore`.
  Projection-cache and goal-anchor consumers use capability interfaces
  (`DB()`, session lookup) rather than concrete `*session.SQLiteStore`
  assertions; the attention `changes` source falls back to the hot store for
  its `ListProjectScopes` capability.
- Boot always runs `Manager.Recover`. When `session.aging.enabled` is true the
  maintenance ticker (`internal/daemon/session_aging_wiring.go`) runs
  Recover -> Rollover(eligible) -> VacuumHot every `interval_hours` and stops
  before `SessionStore.Close()`.
- CLI: `meept session rollover [--dry-run] [--all] [--json] [session-id...]`.
- RPC: `session.rollover` params `{dry_run?, all?, session_ids?}` returns the
  `RolloverReport` shape `{rolled, skipped, archives, bytes_archived}`.
- Search (`POST /api/v1/search`, `search.keyword`, `search.semantic`) accepts
  `include_archives` (nil uses the config `search_archives` default, false =
  hot-only); session listing accepts `include_archives` to include
  archive-resident metadata through `ListWithArchives`. Message reads
  auto-thaw per `auto_thaw` (or return `ErrArchivedReadOnly`).
- The embedding worker stays hot-only: the facade delegates
  `UnembeddedMessages`/`StoreEmbedding` to the hot store and the worker
  additionally skips any store-reported archived session id.
- Backup (`internal/backup/db_paths.go`) includes
  `<data_dir>/archive/sessions-*.db` alongside `local.db`/`sessions.db` and
  `memory.db`; non-archive files in the archive directory are excluded.

## Package registration

`internal/session/archive/` is registered in the root `AGENTS.md` package
table, mapped in `e2e/manifest.json` `path_map` to `session-storage` and
`session-teardown`, and covered by the existing `session` feature-docs
allowlist entry (the raw top-level package is `session`).
