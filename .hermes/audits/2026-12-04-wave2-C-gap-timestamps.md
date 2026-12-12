# Wave 2 audit C — mid-wave gap (fb83d990b..0f56fbaa1) + timestamp/persistence residuals

Date: 2026-12-04 · Tree: /Users/caimlas/git/meept, branch main · READ-ONLY audit
HEAD at audit: `0f56fbaa1` (wave-2 anchor). Range: `fb83d990b` (wave-1 AUDIT HEAD) → `0f56fbaa1`.
Prior audits re-verified: `.hermes/audits/2026-12-04-regression-R3-pins-hygiene.md` (R3),
`.hermes/audits/2026-12-04-bughunt-D-timestamps-persistence.md` (D-04/D-05), `.hermes/audits/2026-12-04-fixwave.md`.

---

## Task 1 — Mid-wave gap: unreviewed commits fb83d990b..0f56fbaa1

`git log --oneline --no-merges fb83d990b..0f56fbaa1` = 28 commits; the `-- internal/`
filtered set is 21 (all `fix(...)`/`test(gates)`/`test(llm)` commits — the fix commits
themselves, R1–R3 reviewed, skipped per scope). Commits in the range NOT named by any
R1–R3 scope, read in full:

| Commit | Kind | Verdict |
|---|---|---|
| `b67ab87eb` | docs(generated): bus-topology.json/.md + agent.md refresh | CLEAN — pure line-number shifts; diffed hunk-by-hunk against the wave's loop.go/components.go insertions (e.g. agent.action 10891→10968, iteration.completed 11128→11205; both resolve to the live `Publish` sites at HEAD: loop.go:11056 and loop.go:11292 `bus.Publish(bus.EventAgentIteration)` with `EventAgentIteration = "agent.iteration.completed"`, bus.go:27). No new/removed event rows — no wire-consumer risk. The +27 agent.md lines document two genuinely NEW exported symbols (`PublishRefusalEvent`, `SupervisorArmedConfig`) and the `RegistryConfig.RefusalSupervisor` field — see Finding 1 (dead-seam class, resolved: both have live consumers/pins). |
| `14f755160` | docs(plans): refusal-supervisor master.md status flips | CLEAN — table-status rows + branch-05 section only. Referenced commits `51f9d9e7c` and `28d2edfe8` exist with matching subjects ("fix(#231): wire the refusal-supervisor lane onto live daemons…", "…carry the armed refusal-supervisor block through ConfigSnapshot…"). No vacuous claims re-checkable beyond that (plan-doc bookkeeping). |
| `a5ecc8380` | docs(truth): workflows/index.md row + config/models.json5 `supervisor_model` slot | CLEAN — models.json5 slot parses (pinned by `internal/config/supervisor_gate_test.go:173` `models_json5_supervisor_model_slot`, decode + absent-decode both asserted); matches `internal/config/config.go:613-619` (SupervisorModel field, empty = classifier alias lane); comment the slot itself carries matches the field's own semantics. The commit body HONESTLY lists its deferrals (G-2, F-1, G-6) — see Findings 3/4. |
| `eadee33ef` | docs(workflows): refusal-supervisor.md one_hop paragraph | CLEAN — doc text matches the landed served-retry semantics in supervisor_actions.go:260/269 (`"supervisor one_hop: fallback retry served"` log line exists at HEAD); the escalation-post-serve / hop-spends-on-served / retract-first claims match the R3-reviewed cf5d4de97 shape. |
| `f255e59c0` | test(e2e): refusal-supervisor S1/S3 rewrite (test-only, outside internal/) | CLEAN, NON-VACUOUS — the old arm-only asserts (`reply == corpusSD1`, `"refusal fallback hop armed"`) were REWRITTEN, not kept: S03 now `TestS03OneHopServesRetry`, asserts the served shape through `newWireServerEnqueue` (fallback dialed — `cap.dialedModels()` contains fb-model, served text ships, declined text `NotContains`, disclosure line, served-retry log line). A vacuous-pin check: the new asserts FAIL on the pre-cf5d4de97 shape (the old shape shipped corpusSD1 unchanged — `NotContains(t, reply, corpusSD1)` would fail). R3 read only the S1/S3 hunks; the helpers_test.go hunk (8 lines, thin `newWireServerEnqueue` wrapper over the existing `newWireServer` + `cap.enqueue`) read here. Suite NOT executed (e2e manifest tier — consistent with R3's own scope note). |

**Task 1 verdict: all clean.** No new events, no dead seams, no format-shape violations, no
vacuous pins found among the five commits no auditor had read deeply.

## Findings (numbered)

1. **INFO (dead-seam class, resolved clean) — the two exported symbols surfaced by
   b67ab87eb's agent.md refresh are NOT dead.** `AgentLoop.PublishRefusalEvent`
   (supervisor_judge.go:160) is consumed by the production wiring pins
   (`internal/daemon/supervisor_wiring_test.go:146/:189`,
   `internal/agent/refusal_publisher_arming_test.go:97/:126/:152/:194/:213`);
   `AgentLoop.SupervisorArmedConfig` (supervisor_judge.go:148) by
   `internal/agent/supervisor_wiring_clone_test.go:38-81` +
   `supervisor_wiring_test.go:81/:117`. Both are pin/assertion surfaces by documented
   intent (the symbols' own doc comments say so); production logic reads the unexported
   fields directly. Evidence quoted: supervisor_judge.go:152-160 "PublishRefusalEvent
   invokes the loop's refusal event publisher seam … It is the external assertion surface
   for the gh #231 bus-closure pin". Not a defect; recorded because the dead-seam
   regression class demands the consumer check for every new exported symbol.

2. **R3-4 re-verified (MED, environment — unchanged since R3) — the sibling WIP is
   SELF-INCONSISTENT for `compaction.enabled`.** `git diff HEAD -- config/meept.json5
   internal/config/schema.go` (read only; nothing edited):
   - `proactive_compression` false→true: WIP flips the template value AND
     `DefaultConfig()` (`ProactiveCompression: true`) AND the schema.go comment
     ("// default true"). Self-consistent with the schema/default pair, and the WIP's
     own meept.json5 comment line ("// Enable multi-stage ContextCompressor") stays
     accurate.
   - `compaction.enabled` true→false: the WIP writes template
     `"enabled": false // Master switch (default false; opt-in)`, but `DefaultConfig()`
     at schema.go:5371 STILL carries `Enabled: false` — it was ALREADY false before the
     WIP (verified: `git show HEAD:internal/config/schema.go` line 5371 `Enabled:
     false`). So the WIP only fixes the TEMPLATE (which contradicted the code default:
     template said true "enabled by default", code said false) — but its new comment
     "default false; opt-in" is now CORRECT against the code. However the flip makes the
     shipped TEMPLATE disagree with nothing — the pre-WIP template was the lie. Verdict:
     the WIP as a whole is self-consistent (schema field exists; both final states match
     `DefaultConfig()`); what it is NOT is complete — see finding 3.

3. **F-1 confirmed at HEAD (MED if the WIP lands unregenerated) — stale generated
   default.** `docs/reference/generated/config.md:3652` still reads
   `ProactiveCompression bool … // default false`. If the sibling WIP
   (`DefaultConfig()` → true) lands without regenerating, the generated reference
   states the opposite of the shipped default — the exact F-1 class
   (`make docs-check` would fail; verified the target exists, Makefile:1165).
   Secondary stale surfaces vs the same WIP: `docs/workflows/context-firewall.md:68`
   (`enabled: true, // Master switch (enabled by default)` — would be wrong after the
   template flip) and `docs/concepts/context-management.md:164` (same string).
   Neither the workflow docs nor `docs/agents/opt-in-defaults.md` lists either knob
   today, so the opt-in-defaults doc needs no flip — but context-firewall.md does.

4. **G-6 confirmed at HEAD (LOW) — stale haru-ring comment.**
   `ui/flutter_ui/lib/services/voice_service.dart:618-620`:
   `// these ride the child process log today (C4 …) and the daemon's ring / does not
   append them yet.` — FALSE at HEAD: `internal/daemon/voice_wiring.go:1375-1390`
   appends all seven haru kinds (`haru_leg_attached` … `haru_pool_unavailable`) to the
   ring via `w.callEvents.Append`. The deferred .dart-comment fix from a5ecc8380's
   parent is still owed.

5. **INFO — `PublishRefusalEvent`'s daemon wiring test at :189 asserts the INVERSE
   (returns false on an unwired loop)** — this is the intended nil-safety pin, not a
   bug; noted so the next auditor does not misread it as a contradiction.

## Task 3 — D-04 timestamp residual: backfill call-site census at HEAD

`grep BackfillFixedWidthTimestamps` (non-test) = **17 call sites / 15 files**. All go
through the shared idempotent predicate (`migrate.LegacyTimestampWhere`,
timepad.go — shape-narrowed; re-runs touch zero rows). Classification by GATE
(migration/version-gated via `LegacyPaddingPending` or a schema-version ladder) vs
UNCONDITIONAL (runs on every store open):

**Gated (2):**
- `internal/memory/timeformat.go:60` — `Guard: migrate.LegacyPaddingPending(...)` (the guarded ladder).
- `internal/employee/goal.go:862-863` — D-03's new backfill, `if pending, err :=
  migrate.LegacyPaddingPending("employee_goals", "created_at")(s.db); err == nil && pending {`.
  Both D-wave NEW backfills gated, matching the fixwave note ("new backfills this wave are gated").

**Custom pad, not the helper (1):**
- `internal/security/engine.go:170-220` — decision_log `.mmm` pad (deliberate
  `BackfillFixedWidthTimestamps` refusal, documented at :153-158; runs every open,
  unconditional — same D-04 cost class as the 7 originals).

**Unconditional (14 sites / 12 files)** — the pre-existing D-04 population, unchanged:
`internal/tools/builtin/change_journal.go:147` (change_journal.applied_at);
`internal/memory/dual_store.go:217,222` (local memories.created_at/updated_at,
sessions.created_at/last_activity); `internal/memory/dual_store.go:250,255` (gossipDB
same pairs); `internal/memory/knowledge/store.go:161` (knowledge_pages.ingested_at);
`internal/sms/store.go:167,173` (sms_events_raw.provider_ts/received_at,
sms_message_state.updated_at); `internal/agent/park_store_sqlite.go:317`
(parked_turns.resume_at/created_at); `internal/project/store.go:121,127`
(projects.created_at/updated_at, project_worktrees analog at :127);
`internal/voice/callstore.go:168` (voice_calls.started_at/ended_at);
`internal/employee/enforcement.go:1981` (employee_audit_findings.detected_at/resolved_at);
`internal/employee/messaging.go:114` (agent_messages.created_at/delivered_at);
`internal/effects/ledger_sqlite.go:116` (effects_ledger.claimed_at/executed_at/completed_at — D-01's, but modeled on the unconditional originals);
`internal/session/thread_migration.go:38` (session_threads.created_at/last_activity);
`internal/session/store_sqlite.go:279` (sessions.created_at/last_activity).

Count reconciliation vs the D-04 original claim of "7 pre-existing backfills
unconditional": the original counted per-store at the then-HEAD; by the current HEAD
the unconditional family is 14 call sites (dual_store and project were two-line pairs
already; sms carried two sites; effects was added in-wave but copied the unconditional
shape). D-04's substance is CONFIRMED UNCHANGED at HEAD: only goal.go (new) and
timeformat.go are gated; everything else still runs a full-table-scan UPDATE on every
open. No correctness regression (predicate idempotency pinned, migrate_test.go:346-404).

## Task 4 — D-05 follow-up: double-pad safety + +00:00 form

Predicate read at HEAD (engine.go:170-220) + two empirical probes:

1. **Double-pad safety (rows already padded once by the OLD predicate):** the OLD
   predicate (315bbb201~1) rewrote a whole-second Z row (`…:05Z`) to
   `…:05.000Z` (24 chars). The HEAD WHERE requires `length(timestamp) != 24` — an
   old-predicate-padded row is 24 chars and can never match again. Verified two ways:
   (a) seeded `2026-12-01T17:00:00.000Z` (the old predicate's exact output shape) +
   ran the HEAD predicate verbatim in a scratch sqlite: **0 rows touched, value
   unchanged**; second run: 0 rows touched (full idempotency, all 9 probe rows stable).
   (b) the in-package pin `TestDecisionLogOffsetRowsPaddedAndWindowed`
   (decision_log_offset_pad_pin_test.go:35) reopens through the REAL `NewEngine` twice
   and asserts nothing changes — passes at HEAD (`go test -run 'OffsetPad|DecisionLog'
   -count=1`: 5/5 PASS, 0.457s).

2. **+00:00 offset form:** the WHERE's `GLOB '*[+-][0-9][0-9]:[0-9][0-9]'` arm matches
   `+00:00`; the CASE rewrites via `strftime(..., 'utc')`. Empirical probe through the
   PRODUCTION driver (`modernc.org/sqlite`, blank-imported in engine.go:24 — the same
   driver the engine opens with): `2026-12-01T17:00:00+00:00` → `2026-12-01T17:00:00.000Z`
   (correct instant, no shift); `-07:00` → true UTC conversion; `+05:30` → correct
   half-hour conversion; all TZ-independent (probed TZ=UTC / America/Denver /
   Asia/Kolkata, identical output; mattn/go-sqlite3 twin probe identical). Fraction
   offsets pad to 3 digits correctly (`.5-07:00` → `.500Z`).

   **Audit note (honesty record):** during this task an initial probe through the
   macOS system `sqlite3` CLI 3.51.0 showed offset-suffix strings being converted as if
   LOCAL (`-07:00` and `+00:00` both shifted by the host offset) — that would have made
   the D-05 rewrite wrong on the host's bundled sqlite. That behavior is confined to
   the system CLI binary's build; both drivers meept actually links
   (modernc.org/sqlite v1.50.1, mattn/go-sqlite3 v1.14.45 — go.mod:36/:61) convert
   correctly, and the in-package pin passes through the real engine on this tree. The
   CLI anomaly is recorded here so a future auditor who reproduces via the `sqlite3`
   CLI is not misled; it is NOT a meept defect.

   **Verdict: D-05 residual CLEAN.** Double-pad safe by the length≠24 guard;
   +00:00 correct through the production driver; malformed shapes still skipped
   (pinned by `TestDecisionLogPadLeavesMalformed`, which passed).

## Task 5 — Wave-1 untracked test files: tracking + hang check at HEAD

- `git ls-files`:
  - `internal/agent/voice_delta_killpath_test.go` — **TRACKED** (landed in a56fb19c0).
  - `voice_adapter_guard_test.go` — **TRACKED** at `internal/daemon/voice_adapter_guard_test.go`
    (landed in a56fb19c0 in internal/daemon/, NOT internal/agent/ — the wave-1 note's
    path was wrong; the file exists and is tracked). `git status --porcelain
    internal/agent/ internal/daemon/`: no untracked .go files remain.
- Spot-runs (`-count=1 -timeout 60s`), on the shared tree (sibling WIP in
  config/schema.go present, per the R3 caveat):
  - `go test -run 'TestVoiceDeltaKillPath' ./internal/agent/` → **4/4 PASS in 0.99s**
    (RetractsStreamedPrefix 0.08s, NoBudget 0.06s, AnnouncedAction 0.06s,
    RearmAfterKillPathEmitsNoSecondRetract — all four run, none skipped: no
    `t.Skip`/`testing.Short` in the file).
  - `go test -run 'TestAdapterGuard' ./internal/daemon/` → **2/2 PASS in 1.05s**
    (TripLatchesPendingClear 0.11s, CleanReplyDoesNotLatch 0.08s).
- **No hang at HEAD. The reported load-hang does not reproduce in the -run spot-run
  lane; no HIGH filed.** Caveat honestly recorded: this is a spot-run of the named
  tests only, serial, not the full-package-under-load sweep — the original hang report
  was "under load", which a serial -run cannot fully rule out (repeat flake watch
  belongs to the regular suite).

## Files read

- `.hermes/audits/2026-12-04-regression-R3-pins-hygiene.md` (full)
- `.hermes/audits/2026-12-04-bughunt-D-timestamps-persistence.md` (D-04/D-05/D-06 sections)
- `.hermes/audits/2026-12-04-fixwave.md` (D-04 disposition line, via grep)
- Full diffs: b67ab87eb, 14f755160, a5ecc8380, eadee33ef, f255e59c0; the uncommitted
  WIP diff (config/meept.json5 + internal/config/schema.go)
- internal/security/engine.go:130-235 (pad predicate + comments),
  decision_log_offset_pad_pin_test.go (full),
  internal/migrate/timepad.go (grep-level: LegacyPaddingPending/BackfillFixedWidthTimestamps signatures)
- internal/agent/supervisor_judge.go:143-165 (both exported symbols),
  supervisor_actions.go:255-270 (served-retry log lines)
- internal/agent/voice_delta_killpath_test.go (test inventory + no-skip check),
  internal/daemon/voice_adapter_guard_test.go (inventory)
- config/models.json5 supervisor_model hunk; docs/workflows/refusal-supervisor.md one_hop hunk;
  docs/plans/20261202-refusal-supervisor/master.md hunk; docs/workflows/index.md hunk
- docs/reference/generated/config.md:3645-3660; docs/workflows/context-firewall.md:60-100;
  docs/concepts/context-management.md:164; docs/features.md (grep)
- ui/flutter_ui/lib/services/voice_service.dart:615-622; internal/daemon/voice_wiring.go:1365-1395
- census greps: all 17 BackfillFixedWidthTimestamps call sites (±15 lines context each)
- probes: scripts/gen-connectivity-graph.py --check (rc=0); sqlite offset probes in
  /tmp/sqliteoff (scratch only; repo untouched)

## What was NOT read

- The 21 internal/ fix/test commits' full diffs (R1-R3-reviewed; skipped per scope —
  only their existence and subjects verified).
- e2e refusal-supervisor S2/S4–S8 bodies; the suite was NOT executed (manifest tier).
- flutter_gui / other Dart surfaces; the G-2 refusal_supervisor template block question
  beyond confirming absence from config/meept.json5 (grep rc=0 → no match... the block
  is NOT present in the committed template — G-2 deferral still owed by its owner).
- `make docs-check` end-to-end (needs mage + gomarkdoc; only the Makefile target
  verified to exist). The `--check` form of gen-connectivity-graph WAS run (rc=0).
- Full internal/llm AGENTS.md / internal/voice AGENTS.md bodies (subdirectory context
  surfaced them; only sections relevant to tasks 2-5 read).
- Whether a schema-version ladder is feasible for the 14 unconditional backfills
  (D-04's fix design — out of scope: read-only audit, D-04 explicitly left as-is).
