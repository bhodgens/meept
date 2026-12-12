# Bughunt 2026-12-08 — Auditor B: session-origin tree, backend half

READ-ONLY audit. Branch main @ eec3656b2. Wave window 3fb94a1b9..eec3656b2.
Scope commits fully diffed: 57cb7aaba (gate suite), 366659f7b (column/ListFiltered/backfill),
e28cdfa67 (bus+HTTP filter, create stamp), 2465e37de (creation-site stamps).
Sibling WIP (docs/generated/bus-topology.{json,md}) excluded — all manifest/schema reads
at HEAD via working tree; no uncommitted hunks reported.

## Verification runs (executed, not claimed)

- `go test -tags e2e -count=1 ./e2e/suites/session-origin/` → **ok 23.1s** (all 5 gate
  scenarios GREEN at HEAD; RED pins flipped).
- `go test -count=1 -run 'Origin|ListFiltered|ListAgents...'` over internal/session,
  internal/services, internal/comm/http → all ok.
- `go vet -tags e2e ./e2e/suites/session-origin/` → clean (suite compiles under the tag).

## Findings

### 1. MEDIUM — the GUI/TUI "agent" origin-filter mode can never return a row: OriginAgent has zero production stamp sites

`internal/session/session.go:40` defines `OriginAgent = "agent"` ("session spawned by an
agent (delegation/subagent)"), and both clients ship a server-side `agent` filter mode:
`ui/flutter_ui/lib/services/session_notifier.dart:50-52` (`case 'agent': return [mode];`)
and the TUI's `o` cycle (docs/workflows/tui.md:17: "the explicit human/voice/employee/agent
modes are server-side: the fetch sends session.list origin_any"). But a repo-wide grep finds
**no production call site ever stamps `OriginAgent`** (or `OriginDaemon`) — the only
`OriginAgent` hits outside session.go/tests are `internal/skills/lifecycle`'s unrelated
skill-origin enum. Agent delegation mints its session rows through the conversation-only
backstops — `internal/agent/handler.go:1987` `EnsureSessionRow` → `store_upsert.go:44,93`
INSERT with literal `''` origin — so agent-created rows carry `''` and surface in the
"other/legacy" bucket, never under an `agent` filter. The `agent` filter mode is dead UI:
selecting it always returns an empty list. (The `g`-key agent GROUP mode works — it groups
by the `agents` message projection, not the origin column.) Same class for `daemon`.

### 2. MEDIUM — commit-claim drift on 2465e37de's "every creation site": ForkSession mints origin='' with no inheritance, and two backstop inserts stay unstamped

2465e37de claims "SetOrigin call-sites … stamp origin at EVERY creation site." The full
INSERT census at HEAD (grep `INSERT INTO sessions`, non-test): store_sqlite.go:606 (Create,
`''`), :667 (Ensure, `''`), :719 (CreateForOwner, `req.Origin`), :2554 (**ForkSession**,
literal `''`), store_upsert.go:44 + :93 (conversation backstops, literal `''`). ForkSession
(store_sqlite.go:2554) forks a session without inheriting the source row's origin — a fork
of a `tui` session lands `''` and is user-visible in the legacy/"other" bucket, not `tui`.
The backstops and plain Create/Ensure insert `''` by design (unstamped-at-INSERT, stamped
afterwards by leaf-02/03 callers), which the docs sanction (docs/workflows/session.md:84-88:
`''` = legacy/unknown; tui.md/flutter_gui.md: the `other` bucket catches `''`), so this is
claim drift, not data loss — but the commit message's "every creation site" is false for
the fork path.

### 3. MEDIUM — manifest scenario statuses left `todo` after the gate went green (truth drift vs. tree docs)

`e2e/manifest.json` at HEAD: the `session-origin` **suite** entry is `"status":
"implemented"` and all five scenarios (`session-origin-01`..`05`) are `"status": "todo"`,
while plans/session-origin-views/master.md:181-184 records SO-01..05 green (leaves 01/02/03
COMPLETE) and the gate verifiably passes at HEAD (see verification runs). The repo's own
precedent — the context-engineering entry in the same manifest — carries an explicit note:
"Status flips to implemented when the suite goes GREEN", and its scenarios all read
`implemented`. No mechanism consumes scenario-level `status` in scripts/e2e-affected.sh
(it dispatches on suite dir existence and path_map), so this is truth drift in the
coverage inventory, not a gate bypass. Registration itself is correct: path_map keys for
`internal/session/`, `internal/rpc/`, `internal/comm/http/`, `cmd/meept/`, and
`e2e/suites/session-origin` all include `session-origin`; the suites[] entry and 5 scenario
ids exist. Not HIGH per the brief's own criterion (unregistered suite) because the suite
IS registered.

### 4. LOW — no index on sessions.origin for the ListFiltered IN predicate

`store_sqlite.go:262` adds the column (`ALTER TABLE sessions ADD COLUMN origin TEXT NOT
NULL DEFAULT ''`) with no companion `migrationCreateIndex`, while ListFiltered filters
`WHERE s.origin IN (...)` (store_sqlite.go, ListFiltered) on every filtered list call.
Sibling columns carry indexes (`idx_sessions_last_activity` :138, `idx_sessions_
conversation_id` :139). The sessions table is small relative to session_messages, so this
is a perf nit, not correctness.

### 5. LOW — backfill comment quotes the guard with a curly quote; name-pattern collisions remain possible on unstamped rows only

store_sqlite.go:426 and :431 write `UPDATE ... WHERE origin = ” guard` (U+201D) in the
comment; the actual SQL uses straight ASCII quotes (:437-443) — cosmetic only. The backfill
runs inside `migrate()` on EVERY store open (idempotent via the `origin = ''` guard; a
stamped row is never remapped — pinned by TestSQLiteStore_OriginBackfillMapping's
daemon-override reopen). Residual: an UNSTAMPED row that happens to be named `default` /
`new session` / `mcp-session` is best-effort re-bucketed on the next boot — accepted
risk per the "best-effort name-pattern backfill" design, and unreachable in practice now
that every client stamps at create.

### 6. LOW — repeated HTTP query params silently collapse to the first value

`parseSessionListQuery` (api_handlers.go:4177-4185) reads `r.URL.Query().Get("origin")` —
`?origin=a&origin=b` filters by `a` only (Get returns the first value). Both shipped
clients comma-join (`sdk_client.dart` `origin.join(',')`; CLI `--origin` → bus
`origin_any`), so no shipped caller hits this; an undocumented-in-docs edge only.
Blank-entry and all-blank handling is correct and tested
(TestSessionListOriginQueryParsing: `?origin=` → nil = ALL).

## Checks that came back clean (verified, no finding)

- **Q2 backfill/legacy-add-column invisibility:** `TEXT NOT NULL DEFAULT ''` +
  same-boot backfill; read filters treat `''` as an explicit, documented legacy bucket
  (`''` rows are RETURNED by absent-filter listings and match an `origin_any` containing
  `""` — validOrigins includes `""`), never silently invisible. `List()` ==
  `ListFiltered(nil)` identity pinned by tests on both stores.
- **Q3 projection parity:** SQLite `ListFiltered` IN-clause, MemoryStore `allow` map,
  and services `filterByOrigin` are the same predicate (map-builder/lookup read in all
  three: allow[o]=true / allow[sess.Origin]; empty/nil = ALL on every path). Viewer-scoped
  path ANDs filterByOrigin AFTER fetch and BEFORE designation/limit — same effective
  order as the unscoped path, so filtered ⊆ unfiltered holds on both. Agents projection:
  one grouped `SELECT DISTINCT` (SQLite, `ORDER BY agent_id` ASC) vs one map pass +
  `sort.Strings` (memory) — same DISTINCT non-empty set, empty slice not nil on both.
- **Q4 HTTP surface parity:** `?origin` comma-split → OriginAny → unscoped path rides
  ListFiltered directly; `origin=` empty and absent both degrade to nil = ALL; blank
  entries dropped. No omitempty-zero class hazard: `origin_any` nil vs `[]` both len-0
  = ALL on the bus path too. POST /api/v1/sessions stamps GUI, ignores client origin
  (T2 ruling, tested).
- **Q5 pins:** suite file is `//go:build e2e` inside `e2e/suites/session-origin/` —
  reachable by `make e2e-fast`/`e2e-affected` (`go test -tags e2e ./e2e/...`) and verified
  green at HEAD. SO-02's voice/employee/mcp/telegram half is honestly reported as
  unit-scope in the suite's package comment (reported, not faked) and covered by leaf-02
  unit tests (TestBindingOriginStamp etc.).
- **Q6 schema/type:** column is `TEXT NOT NULL DEFAULT ''`; no timestamp in this column
  (no IsoTime/dual-width class applies); scan side uses `sql.NullString` defensively.
- Unit suites for session/services/comm-http pass at HEAD.

## Files read

internal/session/{session.go, store.go, store_sqlite.go (migrate/backfill/ListFiltered/
SetOrigin/ForkSession/scan regions), store_upsert.go, owner_store.go},
internal/services/session_service.go, internal/comm/http/{api_handlers.go (parse/handlers),
server.go (mcpToolSessions)}, internal/daemon/{employee_chat_session.go,
voice_employee.go (adapter)}, internal/voice/binding.go, internal/agent/handler.go
(EnsureSessionRow caller), internal/mcp/server.go (toolSessions), internal/transport/
{rpc_adapter.go, http_client.go (CreateSession)}, internal/tui/rpc.go (CreateSession/
ListSessionsFiltered), cmd/meept/{chat.go, session.go}, e2e/suites/session-origin/
session_origin_test.go, e2e/manifest.json (+ pre-commit baseline via git show),
scripts/e2e-affected.sh (suite-selection region), plans/session-origin-views/{master.md,
00T-...,01-...,03-...}, docs/workflows/{session.md, tui.md, flutter_gui.md},
docs/reference/{rpc.md, http-api-complete.md}, ui/flutter_ui/lib/services/
{session_notifier.dart, sdk_client.dart}, internal/session/AGENTS.md,
internal/daemon/AGENTS.md, internal/voice/AGENTS.md (subdirectory context),
Makefile (e2e targets).

## Commits fully diffed

57cb7aaba, 366659f7b, e28cdfa67, 2465e37de (all four, every hunk).

## What was NOT read

- The GUI/Dart leaf-05 commit (f8fb1d73e) and TUI leaf-04 commit (69b6e78cb) diffs in
  full (out of scope — backend half; I read only their consumed surfaces).
- e2e/harness internals (Start/Stack/DialRPC) beyond the suite's usage.
- The other 21 window commits (voice/editguard/hosted-portal trees).
- docs/generated/bus-topology.* working-tree state (sibling WIP, excluded per brief).
- A live `git log` audit of earlier-than-window history of store_sqlite.go beyond the
  regions cited.
