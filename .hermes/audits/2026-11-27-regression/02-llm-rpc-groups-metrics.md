# Regression review — llm/rpc/groups/metrics/memory fix commits, wave 70c79cff..37e50f597

Read-only review. No repo state was modified. All findings grep-verified at HEAD (1280f385f).

## Findings

### R2-1 — M8: "last-mutation-wins" file-write ordering is not actually guaranteed
- **Severity:** MEDIUM
- **Introducing commit:** 727abb6c7 (content is the M7/M8 groups fix, mislabeled message)
- **Location:** `internal/rpc/groups.go:801-810` (applyPolicyBinding persist tail), `internal/rpc/groups.go:834-838` (persistConfigAtomic)
- **Evidence:** The fix splits mutate+marshal (under `h.mu`) from the file write (under `h.cfgSaveMu`), and the new comment claims: *"cfgSaveMu serializes config FILE WRITES across concurrent mutations (M8): … so two interleaved mutations can never land their writes out of order (the last writer under mu also writes last to the file)."* That claim is false. The gap between `h.mu.Unlock()` and `h.cfgSaveMu.Lock()` is unsynchronized:

  ```
  h.mu.Unlock()                      // writer A, bytesA marshalled
  ...scheduler pauses A...
  h.mu.Lock(); mutate B; marshal bytesB; h.mu.Unlock()   // writer B
  h.cfgSaveMu.Lock(); write bytesB; h.cfgSaveMu.Unlock() // B lands first
  h.cfgSaveMu.Lock(); write bytesA; h.cfgSaveMu.Unlock() // A (OLDER marshal) lands LAST
  ```

  The on-disk config then persistently lacks mutation B until the next save (the in-memory table is correct, but a daemon restart loses B — bindings/policy edits silently revert). The old shape (`saveConfigAtomic` fully under `h.mu`) had write order == mutation order; the new shape can invert it. The new pin (`groups_persist_lock_test.go` leg 2) cannot catch this: 8 identical writers converge on the same final set, so any landing order satisfies it.
- **Fix shape:** acquire `h.cfgSaveMu` *while still holding* `h.mu` (before releasing it), then write and release both. Lock order is uniformly `mu → cfgSaveMu` and `persistConfigAtomic` never takes `mu`, so no inversion is possible; readers still never block on disk I/O because `h.mu` is released before the write begins. Alternative: a monotonically increasing save sequence stamped at marshal time, last-seq writer wins.

### R2-2 — M8: the other `saveConfigAtomic` caller was not migrated; cross-handler write race remains
- **Severity:** LOW
- **Introducing commit:** 727abb6c7 (the M8 contract was scoped to GroupsHandler only)
- **Location:** `internal/rpc/reasoning.go:310` (`handleSetBudgets` → `saveConfigAtomic(h.cfgPath, h.cfg)`), `internal/rpc/reasoning.go:562-571`
- **Evidence:** `handleSetBudgets` still marshals the SAME live `*config.Config` and writes the same `meept.json5` — with no `h.mu` (ReasoningHandler has no mutex) and no `h.cfgSaveMu`. Two consequences: (a) its marshal can run concurrently with a groups mutation that updates `g.Policies[i]` IN PLACE (`groups.go:707-713`) — the "concurrent mutation tears the slice mid-marshal" defect class M8 cites is still reachable from this path; (b) its write is unordered against groups writers, so a reasoning budget save marshalled before a groups mutation can land after it (same stale-file shape as R2-1, across handlers).
- **Fix shape:** route reasoning's persist through the same marshal-under-lock/serialized-write discipline (share a package-level config-save mutex, or give ReasoningHandler the cfgSaveMu seam), or migrate it to `marshalConfigJSON` + a shared `persistConfigAtomic` on a common holder.

### R2-3 — mutexio sink table registers only fixtures; the production sinks it was built to catch are absent
- **Severity:** LOW (tooling / regression-prevention hole)
- **Introducing commit:** 62c4e648d
- **Location:** `tools/analyzers/mutexio/mutexio/analyzer.go` (`var sinkFuncs`, ~line 158)
- **Evidence:** The table contains only test-fixture FQNs:

  ```go
  var sinkFuncs = map[string]bool{
      "bad.saveConfigAtomic":            true,
      "sinkprobe/pkg.SaveConfigAtomic":  true,
      "sinkprobe/pkg.AtomicWrite":       true,
      "sinkprobe2/pkg.SaveConfigAtomic": true,
      "sinkprobe2/pkg.AtomicWrite":      true,
  }
  ```

  The commit message claims "Live-catch evidence: … the analyzer immediately flagged persistConfigAtomic's atomicWrite under cfgSaveMu — … suppressed with the documented trailing //nolint:mutexio" — and that `//nolint:mutexio` **is** present at `internal/rpc/groups.go:837`, but with the production FQNs (`github.com/bhodgens/meept/internal/rpc.saveConfigAtomic` / `.atomicWrite`) missing from the table, the flag can no longer fire: the nolint is dead suppression and the exact saveConfigAtomic-under-mu class this analyzer change exists to detect remains invisible. The doc comment even instructs "When a new project-local I/O wrapper appears, add its fully-qualified name here" — the two existing production wrappers were never added.
- **Fix shape:** add `github.com/bhodgens/meept/internal/rpc.saveConfigAtomic` and `github.com/bhodgens/meept/internal/rpc.atomicWrite` to `sinkFuncs` (keeping the nolint + rationale on `persistConfigAtomic`), and add a production-package probe pin so the live-catch claim stays true.

### R2-4 — SwapStore: fwd-mirror prune is still unconditional; same-value re-Put in the window loses the forward index
- **Severity:** LOW (incomplete fix, not a regression — old code had the same hole)
- **Introducing commit:** 27841208d (fix claims coverage it does not deliver)
- **Location:** `internal/security/pii/store.go:229-241` (`sweepDeleteAndPrune`)
- **Evidence:** The mem-mirror prune re-checks the captured expiry (`row.Expiry != sweepExpiryOf(expDisk, k)`), but the fwd prune is blind: `for _, k := range expFwd { delete(st.fwd, k) }`. A re-Put of the same `(session, token)` with the SAME value and class (the documented "idempotent update" shape) derives the identical `forwardKey`, so the refreshed row's `st.fwd[fkey]` — collected into `expFwd` because the row was expired at collect time — is deleted while `st.mem` keeps it. `Resolve` still works (backward map), but `TokenFor` (forward map, `store.go:368-373`) loses the mapping until restart. The pin (`TestSwapStore_RePutDuringSweepSurvives_S7`) re-Puts with a *different* value, producing a *different* fkey, so it structurally cannot catch this. The commit message's "the mirror prune re-checks each key under the lock so a refreshed row's mapping survives" is only true for `st.mem`.
- **Fix shape:** re-check under the prune lock the same way `expMem` does: only delete `st.fwd[k]` if the corresponding mem row is still expired-or-missing (`st.mem[storeKey(sid,tok)]` absent or `expiredLocked`).

### R2-5 — Commit-graph hygiene in the wave (no code impact, recorded for traceability)
- **Severity:** INFO
- **Evidence:** The task's "live commit carrying L10" question resolves as follows: f4f236cb2 (L10 implementation) is **not an ancestor of HEAD** — the reflog shows it was committed, then undone by `reset: moving to HEAD~1`, and its content re-landed byte-identical inside **26c3f4853** (the SMS/TCPA commit, whose stat includes `internal/llm/client.go | 32 ++`). Likewise 727abb6c7 carries the M7/M8 groups change under an L17/L18 message (disclosed in ac3888802's message). Anyone auditing L10 or M7/M8 by commit message will land on the wrong diffs.

## Clean commits (verified, with evidence)

- **7d045e724 (M2+L9)** — Clean. (1) Ordering at HEAD intact: refusal → quota → overflow → empty → classify, all before the transient lane (`client.go:3141-3326`); the lane funds only the no-status transport class and the L3 NonRetryable guard sits at `client.go:265`. (2) Dropped bare-`"EOF"` marker regresses no real transport shape: producers enumerated — `client.go:2403` `"failed to read response"`, `client.go:3734` `"stream read failed"`, `client.go` dial wrapper `"request failed: Post"` (substring of the ClientError wrap; raw `*url.Error` unwraps to typed `io.EOF`/`*net.OpError` caught by the `errors.Is` block at `client.go:272-277`), anthropic/codex twins keep their wrapper prefixes; the live pre-response-death pin log confirms re-dial still fires (`Post "...": EOF` → "re-dialing same provider"). (3) `savePartialState` on the onDelta exit cannot leak or double-write: it runs only on the error return (no later terminator reachable on that path), `deltasSent` is incremented only after a successful callback so the failing delta is correctly excluded, and `retryState` is re-created per outer attempt (`client.go:3071-3073`, the L4 re-creation). (4) `StreamAbortedError.NonRetryable()` (`models.go:823`) changes no other consumer: the agent loop's TTSR branch (`loop.go:6271`) and construction sites (`loop.go:7923/:7952`) type-assert directly; no generic `NonRetryable` retry/park consumer exists in `internal/agent`.
- **f4f236cb2 / 26c3f4853 content (L10 pre-response metrics row)** — Clean. Row mirrors `doRequest`'s failure shape (`client.go:3394-3424`); goroutine copies `providerID/modelID/ms/logger` (race-safe, same pattern as the success site); `isTransientTransportError` on the raw (unwrapped) error classifies via typed `io.EOF`/`*net.OpError` unwrap; mutually exclusive with the M3 scanner row (pre-200 vs post-200); pin passes at HEAD (`TestChatWithDeltaCallback_PreResponseDeathWritesMetricsRow` green).
- **a980b2f17 (L11 docs)** — Clean, and the refreshed line pins verify at HEAD: `client.go:1007/:1306/:2995` semantic gate sites, exact-only `:1000/:1298/:2992`, `semanticStoreAfterSuccess` :607, `semantic_cache.go:294/:219/:278`, `verifyBehindBand` :262 — all match.
- **60a17005d (L12 tie-break)** — Clean. The new branch `score == bestScore && bestResp != nil && key < bestKey` (`semantic_cache.go:225`) replaces first-visited-wins with key-asc — it *does* change which of two exact-tied entries serves (intended), but the selection is a pure function of (score, storage key), stable across map orders. The threshold seed keeps strict `>` (at-threshold stays out, aligned with the verify band), and the tool-call exemption is checked before crowning, so a tool-call tied entry can never win. Pins construct bit-identical float32 ties (mirrored vectors), stable at `-count=5`; suite green.
- **727abb6c7 / ac3888802 (M7/M8 + L17/L18)** — M7 snapshot (`snapshotGroupTables`, one lock acquisition for both tables) is correct and all former separate-lock readers (`handleList`, `groupsPolicies`, `groupsBindings`) migrated. M8 has R2-1/R2-2 above. L17 (`voice_wiring.go:436` `> 0` guard) and L18 (`messaging_arming.go:51` fail-closed text) verified at HEAD; `TestMessagingSkewNegativeInheritsVoice` green.
- **62c4e648d (mutexio table)** — Analyzer change is additive and types-resolved (`funcHasNoReceiver` gate prevents method false matches); testdata suite green — but see R2-3 for the missing production entries.
- **81f13313a (M11 index)** — Clean. Index placed AFTER the agent_id ALTER/backfill inside `initReviewVerdictSchema` (`review_verdicts.go:156` follows the backfill at :137) — the F9-disclosed ordering bug's fix is present; partial predicate `WHERE scope != 'workflow'` appears verbatim in `reviewVerdictBreakdownSQL` (`review_verdicts.go:466`), so the index is usable and the plan drops the temp GROUP BY B-tree (pinned with teeth in `review_verdicts_agent_plan_test.go`); no breakdown query omits the scope filter (the `IncludeWorkflow` variant intentionally does and never targets this index). Legacy-reopen pin green.
- **55305b0b8 (L1 is_final filter)** — Clean. `payload.IsFinal` gates `RecordReviewResult` (all of completed/pass_rate/revision_rate/escalation_rate/confidence) AND `review.revision_cycles` (`collector.go:454-464`) — the A-5 follow-up is in. No other counter lane counts non-final: the only remaining unconditional emission is `RecordEvent("review.completed", …)` (`collector.go:519`), the human-readable event log, not a counter; the SQL rollups all carry `is_final = 1`. Verdict-row persistence stays unfiltered as claimed (pins assert it).
- **998422ffe (L15 reclaim)** — Clean. Same-pass H7/A3-1 protection intact: the hard band still builds `exclude` from THIS pass's `compressAct.TargetIDs` (`engine.go:427-433`). A row cannot be evicted mid-compression: while its distill job is in flight the row is unflagged, oldest-first selection re-picks it into the next pass's compress set → back into the exclude set; eviction only becomes reachable after the flag is stamped, and the worker stamps it only after a full successful extraction pass (`distill_async.go:447-466`), so evicted rows always have distilled content recoverable from the distilled store (not the R-B4 last resort). Suite green.
- **27841208d (L6 TOCTOU)** — The `AND expiry = ?` guard cannot stall the legit sweep: a row's expiry changes only via the upserting `Put`, which is exactly the concurrent-refresh case the guard exists to protect; a row not re-Put keeps its captured expiry and deletes. Rows with expiry 0 (no-TTL, pre-restore-window) are never collected by `expiredLocked` either way. See R2-4 for the residual fwd-prune gap. Suite green.
- **37e50f597 (L8 tripwire)** — Clean, no false positives on the live schema: a programmatic sweep of every string field in `internal/config` against the widened regex `(interval|duration|window|_ttl|^ttl|timeout|expiry|margin|retention|period|every|cooldown|backoff|stale_after|max_age|grace|delay|wait)` finds exactly the seven registered `stringDurationKeys` members (json5_loader.go:126) and zero unregistered duration-shaped string fields; `go test ./internal/config/` green (the tripwire fails CI on any unregistered discovery, so a silent miss cannot ship). The guardless map-value walk can only over-match into foreign structs' json-tagged fields — cost is one registry line, per the commit's own analysis.

## Verification runs (all at HEAD, `-count=1`)
- `go test ./internal/llm/` (transient/Stage1/Tie/PreResponse subset) — ok
- `go test ./internal/rpc/` (full package, plus `-race` Groups subset) — ok
- `go test ./internal/metrics/ ./internal/memory/...` — ok
- `go test ./internal/security/pii/` — ok
- `go test ./internal/config/` — ok
- `go test ./tools/analyzers/mutexio/...` — ok
- `go test ./internal/daemon/` (skew/arming subset) — ok

## Coverage
- **Commits fully diffed:** 7d045e724, f4f236cb2, 26c3f4853 (carries the L10 content), a980b2f17, 60a17005d, 727abb6c7, ac3888802, 62c4e648d, 81f13313a, 55305b0b8, 998422ffe, 27841208d, 37e50f597.
- **Files read at HEAD:** internal/llm/client.go (transient lane, retry loops, doStreamRequest, savePartialState, metrics rows), models.go, semantic_cache.go, AGENTS.md (llm), internal/llm/AGENTS.md; internal/rpc/groups.go, groups_persist_lock_test.go, reasoning.go; internal/metrics/collector.go, review_verdicts.go (+ new pins); internal/memory/tierpolicy/engine.go, execute.go, demote.go, compress_reclaim_test.go, internal/memory/distill_async.go; internal/security/pii/store.go (+ pin); internal/config/bughunt_a311_pin_test.go, json5_loader.go, schema.go (sweep); internal/daemon/voice_wiring.go, messaging_arming.go; internal/agent/loop.go (TTSR + rotation branches), review_manager.go; tools/analyzers/mutexio/mutexio/analyzer.go; internal/voice/telnyx/signature.go.
- **Not read:** the remaining non-scoped files touched by other lanes' commits in the wave (voice straggler, scheduler fence, sms/consent internals beyond the L10 carrier diff), internal/llm/AGENTS.md truncated middle section (quota/teardown sections, not implicated by these fixes), full internal/voice/AGENTS.md.
