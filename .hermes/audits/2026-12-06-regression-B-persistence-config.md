# Regression review — subsystem B: persistence/timestamps + config/crypto
Date: 2026-12-06 · Branch: main @ 3fb94a1b9 · READ-ONLY audit (fixes nothing)

Scope: full diffs of 33ffba465, 5473d06c3, 2e9f3b9c6, 789e9ab0b, 87727dbcb,
c466cff99, e8f9c7453 (#224 store conversions), 059f49dd6 (#225), 6c06bf022 +
ae14450cf (#228/#218 knob deletions), 4975cb34a (#230). All findings
re-verified at HEAD.

---

## Findings

### B1 — LOW · queue-backend park rows keep two timestamp widths, but no lexical comparison mixes them
Evidence: internal/agent/park_backend_queue.go:222 writes the park payload's
ResumeAt via `formatParkTime` (now `migrate.IsoTime`, 30-char) while :243–244
writes the jobs row's `next_retry_at`/`created_at`/`updated_at` in the legacy
whole-second shape (`b.now().UTC().Format(time.RFC3339)`, queue/store.go:653
style). Consumers of `next_retry_at` are all `<= ?`-style claims
(internal/queue/store.go:682,697,2439; store_cluster_claim.go:47,62) against a
same-shaped `time.RFC3339` `now` parameter — never an ORDER BY across columns,
and never a comparison against the 30-char payload value (which lives only in
JSON, decoded by parseParkTime, tolerant of both widths).
Verdict: no order inversion. Cited because a future writer ordering jobs rows
lexically on `created_at` (queue/store.go:689 does `ORDER BY ... created_at ASC,
id ASC` for same-shape rows) must not start comparing them against the
IsoTime payload. No action.

### B2 — LOW · decision_log .mmm shape is correctly single-writer (question (a): no width-mixing found)
The .mmm (3-digit) canonical shape is confined to decision_log. The ONLY
writers of that column are the DDL DEFAULT (engine.go:547–560,
`strftime('%Y-%m-%dT%H:%M:%fZ','now')`) reached from LogDecision
(audit.go:59) and the engine's own insert (engine.go:832) — both omit the
timestamp column. No other table's writer emits .mmm; the other six #224
stores write 30-char IsoTime into DIFFERENT tables/columns, and no query
joins or compares across tables. All four decision_log comparators now render
the same .mmm shape (QueryHistory cutoff audit.go:101–107 with ms truncation;
PurgeOldEntries audit.go:265–270; ORDER BY timestamp DESC audit.go:120).
Backfill pads to exactly the live-writer shape (engine.go:181–216, incl. the
D-05 offset-row UTC rewrite) and never re-matches padded rows (length != 24
guard). No regression.

### B3 — LOW · #225 session_threads: parser handles all three historical widths; single writer path (question (b))
Writers to session_threads.created_at/last_activity are exactly
thread_store.go:71–72 (CreateThread) and :116 (UpdateThread), both now
recencyTime (30-char). The other two UPDATEs (thread_store.go:199,205) touch
only is_active — no timestamp writes outside recencyTime. The parser
parseRecencyTime (recency.go:47–54) tries RFC3339Nano first, which accepts
every historical shape: 30-char padded, 20-char whole-second, and
RFC3339Nano-trimmed ("...:53.5Z") rows written between the (never-shipped)
Nano era and the migration; the RFC3339 retry covers the 20-char rows.
Rows written pre-migration are padded at next open by BackfillFixedWidthTimestamps
(thread_migration.go:31–44). No gap found.

### B4 — LOW · knob deletions (#228/#218): zero remaining readers; stale-key tolerance holds for both TOML and JSON5 (question (c))
Repo-wide grep at HEAD: `flush_delay_ms`/`FlushDelayMs` and
`allow_read_system_paths`/`AllowReadSystemPaths` survive only as tombstone
comments (config/meept.json5:505,874; schema.go:910–912,3185–3188), the pin
test (config_test.go:526–592), an archived plan doc, and a stale worktree
copy under .hermes/worktrees (not on the main tree). Generated docs were
regenerated in-commit (ae14450cf touches docs/reference/generated/agent.md +
config.md) — no stale doc reference remains. Loaders:
LoadJSON5Bytes (json5_loader.go:563) has no DisallowUnknownFields, and the
TOML fallback (config.go:59 `toml.Unmarshal`) likewise ignores unknown keys,
so stale installed-config keys load cleanly on both paths — the pin test
exercises the JSON5 path only, but the TOML path uses the same tolerant
decode. No regression.

### B5 — LOW · #230 cache migration: hash-mismatch fixture is dropped silently, not migrated; lossless claim holds for well-formed fixtures (question (d))
MigrateLegacyCacheEntries (deterministic_cache.go:153–202) trusts the JSON
`url` field: a fixture whose url was edited post-capture copies the file to
the sha256 stem of the EDITED url. That does NOT create a correctness hole —
LookupCacheEntry (:107–126) verifies `entry.URL != url → treat as miss` — but
the migration is not byte-faithful for corrupted fixtures: the v1 copy is
retained (old binaries keep the old behavior), and the new v2 copy is
unreachable through Lookup (url-field mismatch = miss). A fixture whose url
is empty is skipped (:184). Net effect: silent fixture loss (the capture
never serves again from the v2 path) with no WARN. Rate LOW: the url field
is daemon-authored at capture time; post-capture hand-edits are out-of-model.
Lossless claim: TRUE for well-formed v1 fixtures (digest is a pure function
of url; v1 retained; skip-if-v2-exists makes it idempotent — pins in
cached_fetch_tool_test.go).
Dataverse dual-key: DatasetVersion.UnmarshalJSON (dataverse.go:34–50) maps
legacy "md5" → MD5Legacy (json:"-"), never re-emitted; Checksum (sha256) is
the only field on write. Repo-wide grep finds NO consumer comparing stored
checksums across formats — no verification consumer of either field exists
outside cmd/meept/learning.go:405–410's display fallback
(`sha256` or `md5(legacy)` label). No false-mismatch path exists today;
PruneOldVersions keys on version numbers, not checksums. No regression.

### B6 — MED · TLS 1.3 floor: secondary TLS server paths (internal/security/tls.go) were NOT floored — divergence, not a handshake break (question (e))
The floored path: internal/comm/http BuildTLSConfig (security.go:91–93)
raises any MinVersion < 1.3, and pins MaxVersion=1.3; daemon.go:1756–1758
maps config "tls1.3"→13, default→12, which the floor then raises — behavior
is 1.3 regardless of config, by design.
Client side: internal/transport/http_client.go:57 DefaultTLSMinVersion =
VersionTLS12, and WithTLSMinVersion has NO production caller (only the
definition at :70); so the repo's own HTTP client negotiates up to the
server's 1.3 (TLS version negotiation is client-offer/server-select; a
MinVersion=1.2 CLIENT can still handshake with a 1.3-floored server). No
internal caller sets MaxVersion below 1.3 (grep of tls.Config constructions:
transport/http_client.go:146, security/tls.go:41,95, comm/http/security.go:94
— all default MaxVersion 1.3 or unset). e2e harness clients set only
InsecureSkipVerify (e2e/harness/clients.go:61,219; daemon.go:896,1167) —
no floor conflict.
Finding: internal/security/tls.go ServerTLSConfig (:44–51) and
ClientTLSConfig (:97–104) still default MinVersion to VersionTLS12 and take
a caller-supplied cfg.MinVersion WITHOUT the floor. Neither has any
production caller today (grep: only tests), so this is dead-but-parallel
infrastructure that will silently ship a TLS-1.2-allowed server config the
first time something wires it — the exact partial-coverage-across-parallel-
implementations class. Also transport.DefaultTLSMinVersion (:57) stays 1.2
for clients, which is fine for negotiation but inconsistent with the #230
posture. Suggested fix shape (not applied, read-only): apply the same floor
inside security/tls.go's two constructors, or delete them if truly unreferenced.

### B7 — LOW · backfill concurrency: idempotent under concurrent opens; one uncontended-loss note (question (f))
Per store, the #198 recipe's "idempotent, best-effort" answer is mirrored in
all seven conversions, verified at HEAD:
- 6 stores via migrate.BackfillFixedWidthTimestamps (park_store_sqlite.go:317,
  callstore.go:164, enforcement.go:1974, messaging.go:112,
  thread_migration.go:34, change_journal.go:150): the shape predicate
  (timepad.go:47–54) matches only rows with length < 30, so a re-run after
  another opener already padded matches zero rows — idempotent by
  construction. Non-transactional per-row UPDATEs under two concurrent
  openers: each row is rewritten AT MOST once to a canonical value (any
  interleaving converges to the same bytes; RowsAffected counts may
  double-count but only feed a log line). busy_timeout(5000) is set on
  park (:296), voice (:134), builtin journal (:102), security (:101),
  gatecapture (:131), session (:110); enforcement.go:1940 and
  messaging.go:278 open WITHOUT busy_timeout/WAL pragmas — a concurrent
  CLI+daemon open of the employee db can return SQLITE_BUSY on the pad and
  degrade to the Warn-and-continue path (best-effort by design; fresh
  writes are canonical; rows pad on a later open). No corruption, no brick.
- gatecapture (store_sqlite.go:86–97): the only registry-based variant —
  the v2 padding UPDATE + user_version bump run inside ONE transaction
  (migrate.applyStep, migrate.go:201–220). Under two concurrent openers the
  loser's BEGIN blocks on the winner's write lock (or errors busy) and the
  user_version re-check skips the step — the strongest of the seven.
- decision_log (engine.go:181–216): single UPDATE with the length!=24 +
  shape WHERE, idempotent; engine opens carry busy_timeout(5000).
No regression found; the enforcement/messaging pragma gap is pre-existing
infrastructure posture, not introduced by the wave.

---

## Verification-of-fix-intent spot checks
- All seven #224 writers + cutoffs render the same fixed-width shape their
  column's backfill targets (checked per commit; the one deliberate
  exception, decision_log .mmm, keeps writer=cutoff=backfill shape).
- Every converted column's reader tolerates both widths (parseParkTime,
  parseCallTime, RFC3339Nano-first readers in audit.go:150,
  messaging scanMessage, change_journal List, thread_store parseRecencyTime).
- Pin tests exist per store with reopen-based idempotence + legacy-seed
  proofs (park 3, voice 3, audit 3, message 3, gatecapture 2, journal 3,
  decision_log 3, session threads 3 tests).
- Red-proof claims in commit messages were not independently re-executed
  (see disclosure).

## Disclosure ledger (NOT done)
- Gates not re-run in this session (shared tree, read-only posture): the
  per-package suites the commits cite (internal/agent, internal/voice,
  internal/employee, internal/gatecapture, internal/tools/builtin,
  internal/security, internal/session, internal/config, internal/learning,
  internal/comm/http) were trusted from commit messages, not re-executed.
- Red-proof runs (revert-writer → pin fails) not re-executed.
- No live SQLite concurrency repro of two simultaneous store opens (analysis
  is from code + driver DSN/txlock semantics).
- e8f9c7453's follow-on D-05 offset-row rewrite (engine.go:163–216) is
  HEAD state, not the commit's diff; reviewed at HEAD as required.

## Files read (source, at HEAD)
internal/migrate/timepad.go (full), internal/migrate/migrate.go (Apply/
applyStep/recordVersion), internal/security/audit.go, engine.go (pad + DDL),
internal/agent/park_store_sqlite.go, park_backend_queue.go (Save path),
internal/voice/callstore.go, internal/employee/enforcement.go (AuditStore),
messaging.go (MessageStore + CHECK rebuild), internal/gatecapture/
store_sqlite.go, internal/tools/builtin/change_journal.go,
internal/session/recency.go, thread_migration.go, thread_store.go,
internal/config/config.go (Load), json5_loader.go (signature), schema.go
(deleted-field regions), internal/comm/http/security.go, server.go (config),
internal/transport/http_client.go, client.go, internal/security/tls.go,
internal/queue/store.go (claim queries), internal/learning/dataverse.go,
cmd/meept/learning.go (snapshotLine), internal/daemon/components.go
(cache-migration wiring), daemon.go:1735–1775.

## Commits diffed IN FULL
33ffba465, 5473d06c3, 2e9f3b9c6, 789e9ab0b, 87727dbcb, c466cff99,
e8f9c7453, 059f49dd6, 6c06bf022, ae14450cf, 4975cb34a.

## Not read
Test files beyond the pin greps listed above; meept-bench (out of repo);
the .hermes/worktrees stale copies; docs/reference/generated (confirmed
regenerated via commit diff only); internal/comm/http/tls_floor_pin_test.go
and dataverse_sha256_pin_test.go bodies (commit diff only).
