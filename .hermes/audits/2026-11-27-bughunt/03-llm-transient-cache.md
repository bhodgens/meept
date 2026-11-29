# Audit 03 — internal/llm transient_retries lane, cacheHitResponse deep copy, semantic-cache default-on, VerifyFloor determinism

Window: `944b0f48..70c79cff` (HEAD = 70c79cff). READ-ONLY audit; no tree edits, no git mutations.
Package baseline at HEAD: `go test -count=1 ./internal/llm` ok (49.0s), `go vet ./internal/llm` clean,
`go test -count=1 -run Semantic ./internal/config` ok.

Commits in scope (all diffed):

| commit | what |
|---|---|
| 7b0e6f6d | feat(llm): per-model transient_retries lane (first landing) |
| ef898cc2 | revert(llm): drop the lane (operator ruling) |
| da4d74fe | fix(llm): semantic-cache VerifyFloor band deterministic (A3-7) |
| 741ba819 | revert(llm): re-land the lane (#174) — verified byte-faithful to 7b0e6f6d (only `errors.As`→`errors.AsType` differs) |
| 0e429d46 | fix(llm): harden the lane — H7, M1, M2, M3, L3, L4 |
| a727464e | feat(config): semantic cache default-on (audit P4) |
| 1d365913 | docs(llm): record default-on + contracts |
| 599a5039 | fix(llm): cacheHitResponse deep-copies ToolCalls and Metadata (#192) |
| 06bdd865 | (pre-window) context warm posture-cleared skip — no window commit touches warm.go / resolver.go / context_firewall.go / voice_wiring_contextwarm.go; unaffected |

Net `git diff --stat 944b0f48 70c79cff -- internal/llm`: AGENTS.md, client.go (+157), models.go, semantic_cache.go, two test files, one new test file.

---

## Findings

### L-1 — MEDIUM — Transient lane can re-dial a mid-stream TTSR abort and bypass it (duplication guard blind on the `onDelta`-error path)

**Where (HEAD):**
- `internal/llm/client.go:3602-3606` — `onDelta(delta)` error return closes the body and returns WITHOUT `savePartialState()`:
  ```go
  if err := onDelta(delta); err != nil {
      resp.Body.Close()
      return nil, 0, err
  }
  ```
- `internal/llm/client.go:3511` and `:3641` — the other two error exits DO call `savePartialState()`.
- `internal/llm/client.go:363` — the guard reads only `retryState.{accumulated,toolCallAccums,reasoning}`.
- `internal/llm/client.go:281-293` — `isTransientTransportError` falls back to substring markers on `err.Error()` for any untyped error; the list includes the 3-char marker `"EOF"`, `"broken pipe"`, `"connection reset"`.
- `internal/agent/loop.go:7908-7912` — the loop's `wrappedOnDelta` returns `&llm.StreamAbortedError{RuleName: rule.Name, Reason: fmt.Sprintf("pattern %q matched in delta", rule.Condition)}`; `StreamAbortedError.Error()` (`models.go:809-814`) embeds `RuleName` and `Reason` verbatim. `rule.Condition` is a user-authored regex (`internal/agent/ttsr.go:21`).

**Why it bites:** `StreamAbortedError` is not `NonRetryable`, carries no `*APIError`, so it reaches the marker block. If a TTSR rule's `condition` (or `name`) contains `EOF` / `broken pipe` / `connection reset` (e.g. a heredoc-terminator guard `\bEOF\b`), the abort classifies as transient. Because the callback-error exit skipped `savePartialState()`, `retryState` is still empty on that attempt (L4 made it fresh per outer attempt), so the duplication guard sees zero deltas and the lane RE-DIALS. The server restarts from scratch: every content delta already delivered before the abort is re-emitted (duplicated text to the WS/TTS consumer), and since `MarkInjected` (`loop.go:7907`) was already called, a "once"-policy rule does not re-fire on the re-dial — the abort is bypassed and the offending content ships. Budget: up to `TransientRetries` re-dials per attempt, each re-delivering the prefix.

Pre-feature (≤ 944b0f48) the callback error hit `Classify(0)` → default → immediate return; no re-dial. So the window made this live. L3's belt-and-braces only covers errors that DECLARE `NonRetryable()`; `StreamAbortedError` does not.

**Introducing commit:** 741ba819 (lane) — not closed by 0e429d46 (L3/L4 hardening).
**Not pinned:** no test covers a callback-error return through `doStreamRequestRetryTransport`.

**Fix shape (choose one, both is best):**
1. `doStreamRequest:3602-3606` — call `savePartialState()` before returning the callback error (makes the guard see what was delivered; a callback error after ANY delta must never re-dial).
2. Make the lane's transient classification structural, not textual: in `doStreamRequestRetryTransport` / `doRequestRetryTransport`, only re-dial when the error unwraps to `io.ErrUnexpectedEOF` / `io.EOF` / `*net.OpError` / `*url.Error` (drop the substring block for the lane, or require `errors.AsType[*ClientError]` with `Message ∈ {"stream read failed","request failed","failed to read response"}` AND a transport-typed cause). Additionally give `StreamAbortedError` a `NonRetryable() bool { return true }` so L3 catches it regardless of message.
3. Pin: `TestStreamLane_CallbackErrorAfterDeltaNotRedialed` (callback returns an error whose message contains "EOF" after one delta → exactly 1 dial) and `TestStreamLane_CallbackErrorBeforeDeltaNotRedialed` (same, zero deltas → still 1 dial; a callback abort is never a transport flake).

---

### L-2 — LOW — `isTransientTransportError` substring fallback is over-broad for ANY untyped error (root of L-1; also OAuth-token and pacer wrappers)

**Where:** `client.go:278-293`. Markers: `"stream read failed"`, `"failed to read response"`, `"request failed: Post"`, `"EOF"`, `"connection reset"`, `"broken pipe"`.
**Reachable non-transport error shapes that fall to this block** (no status, not NonRetryable):
- `StreamAbortedError` (L-1).
- `client.go:2332` / `:3369` `ClientError{failed to resolve OAuth token, Cause: err}` — a token-resolver transport failure containing "EOF" re-dials the whole chat request; benign (it re-resolves) but it spends transient budget on an auth-layer death that the pre-feature code surfaced immediately.
- `ErrToolCallInvalid` (`stream_toolcheck.go:82`, message "llm: tool call failed validation") — currently contains no marker; safe by accident only.
**Introducing commit:** 741ba819. **Fix shape:** as L-1 (2). Severity LOW on its own because today only L-1's path has a user-controlled substring.

---

### L-3 — LOW — Pre-response streaming transport death writes NO `provider_requests` row (M3 covers only the mid-body `scanner.Err()` path)

**Where:** `client.go:3385-3389`:
```go
resp, err := c.httpClient.Do(req)
if err != nil {
    c.logger.Debug("stream request failed", "error", err)
    return nil, 0, &ClientError{Message: "request failed", Cause: err}
}
```
No `metricsStore.Record` on this exit, whereas the non-streaming twin `doRequest:2362-2389` records a failure row on every non-200/err dial. The M3 commit message claims the streaming death row "mirrors the doRequest non-streaming failure row", but only the `scanner.Err()` branch (`:3639-3687`) does. The exact shape the lane exists for (proxy worker killed before answering — the `flakyEOFHandler` test fixture, `client_transient_retry_test.go:32-54`) is dark in `provider_requests`. Each re-dial is also dark.
**Introducing commit:** pre-existing gap; 0e429d46 (M3) documented/claimed the mirror but left this exit out, so the invariant text ("a died streaming attempt writes a failure-shaped metrics row") is over-broad.
**Fix shape:** record the same failure row in the `:3386` branch (ErrorType via `metrics.ClassifyError(err,0)` + `ErrorTypeNetwork` when `isTransientTransportError`). Pin: extend `TestChatWithDeltaCallback_StreamDeathWritesMetricsRow` with a pre-response hijack fixture (kill before headers) and assert `RequestCount==1+N`.

---

### L-4 — LOW — Doc drift in window commits

- `internal/llm/models.go:309-311` (TransientRetries doc, 0e429d46): "re-dials ONLY when zero content OR reasoning deltas were delivered" — omits tool-call deltas, which the guard DOES count (`client.go:363`). AGENTS.md:39-41 has the correct three-item list.
- `internal/llm/semantic_cache.go:68-70` (`SemanticCacheConfig.Enabled`): "Default FALSE (opt-in per docs/agents/opt-in-defaults.md)". a727464e's message says it "corrected stale 'the default' posture comments" in this file but missed this field comment; the struct is now default TRUE. Misleading at the type's own definition.
- `internal/llm/AGENTS.md:376-379` (1d365913): cache-site line pins `client.go:986 non-streaming, :1285 with-progress, :2974 streaming-delta; … :996, :1266, :2650 stay exact-only` and `:536/:586/:556`, `semantic_cache.go:293/:217/:276`. At HEAD the sites are `:1007`, `:1306`, `:2995` (semantic) and `:536`, `:607`, `:556`; `semantic_cache.go:295/:219/:278`. 599a5039 (+21 lines) and 0e429d46 shifted them after the doc was written. Every `file:line` pin in that paragraph is off by 9-21 lines.
- `internal/daemon/semantic_cache_wiring.go:139` comment inside the `!sc.Enabled` branch: "Opt-in default false: zero behavior" — stale after default-on.

**Fix shape:** text-only edits; consider `make agents-check` extension that validates `file:line` pins in AGENTS.md (out of scope here).

---

### L-5 — LOW — Semantic-cache stage-1 (above-threshold) tie-break is still map-order dependent; band vs stage-1 threshold compare is inconsistent (`>` vs `>=`)

**Where:** `semantic_cache.go:214` `if score := cosineSimilarity(vec, e.vector); score > bestScore` with `bestScore` initialised to `Threshold` (`:186`) — two entries with identical float32 score above threshold are selected by Go map range order (first-visited wins). da4d74fe made the in-band selection deterministic (score desc, key asc, `:234`) but not the stage-1 winner. Also `verifyBehindBand:282` serves on `>= Threshold` while stage-1 requires strictly `> Threshold` ("exact ties stay out", `:185`): a candidate at exactly Threshold is served through the band path but not through stage-1.
**Introducing commit:** pre-existing (leaf 02/03); da4d74fe scoped to the band. Not made live by the window, but the AGENTS.md:398-400 invariant "Band selection is DETERMINISTIC … never Go map order" reads as if the whole lookup is.
**Fix shape:** apply the same `(score, key)` ordering to stage-1 (`score > bestScore || (score == bestScore && key < bestKey)`); pick one of `>`/`>=` for both stages and pin it.

---

### Observation (not a finding) — cache write-side still aliases the live response

`tokenCache.go:197-211` (`Put` stores `response` pointer) and `semantic_cache.go:294-317` (`Store` stores `response` pointer) both alias the object returned to the caller; 599a5039 fixed the READ side only. No live writer today: grep of `internal/agent/*.go`, `provider_manager.go` for post-return field writes on `resp.*` is empty; the only writer is `tier_policy.go:179-184` (`stampMetadata` writes NEW keys into `resp.Metadata` after the client's `Put`), which lands in the stored entry's map. With the read-side clone each hit now gets an isolated copy that still carries the original rotation's `llm_tier*` keys (stale tier signaling on a hit; only when `llm.tiers.enabled && signal_degraded`). Pre-existing; cheap follow-up is to `Put`/`Store` a `cacheHitResponse`-style clone (minus the CostUSD zeroing).

---

## CLEAN verifications (with evidence)

**C-1 — Quota / refusal / overflow / NonRetryable are never re-dialed by the lane.**
`isTransientTransportError` (`client.go:251-295`) order: ctx errors → `NonRetryableError` guard (L3, `:265`) → HTTP status (`:269`) → typed causes → substrings. `QuotaResetError`/`RateLimitError`/`ContextOverflowError`/`RefusalError`(with Cause) all carry `*APIError` via `Cause`, so `errorStatusAndHeader` (`:3869-3880`) returns ≠0 → excluded. `QuotaResetError`, `RefusalError`, `ContextOverflowError`, `ContextTooSmallError`, `TierFloorError`, `BudgetExceededError` all implement `NonRetryable() bool` (errors_quota.go:69, errors_refusal.go:68, errors_overflow.go:53, admission.go:75, errors_tier.go:65, budget.go:1054). A refusal from `finish_reason` (streaming `DetectRefusal`, `client.go:3804`, nil Cause) has status 0 but is caught by the L3 guard. Pinned: `TestTransientTransportError_NonRetryableBeatsSubstringMarkers` (PASS).

**C-2 — ctx.Canceled / DeadlineExceeded are never re-dialed.**
`client.go:256-258` (`errors.Is` on ctx errors through the `*url.Error` wrap) plus the loop condition `ctx.Err() == nil` (`:320`, `:356`). Pinned: `TestChat_CtxCancelDoesNotRedial` (hits==0, PASS), table row "wrapped ctx deadline" in `TestTransientTransportErrorClassification` (PASS).

**C-3 — Duplication guard counts content, reasoning AND tool-call deltas; `savePartialState` saves all three.**
`client.go:363` checks `accumulated.Len()`, `len(toolCallAccums)`, `reasoning.Len()`; `savePartialState` (`:3485-3504`) writes all three plus `usage` and `deltasSent`. Both mid-body exits (`:3511` ctx, `:3641` scanner.Err) call it. Pinned: `TestChatWithDeltaCallback_MidStreamKillDoesNotRedial` (hits==1, callback=="part", PASS), `TestStreamLane_ReasoningOnlyDeathNotRedialed`, `TestChatWithDeltaCallback_ReasoningStreamKillDoesNotRedial` (hits==1, PASS). (Exception: the callback-error exit — L-1.)

**C-4 — Budget math: inner loop bounded, worst case shortRetries×(1+N), exhaustion returns the transport error unwrapped by the outer `ClientError`.**
`doRequestRetryTransport:320` and `doStreamRequestRetryTransport:356` are `for left > 0 && …` with `left = cfg.TransientRetries` re-armed per outer attempt (call sites `:1070`, `:1379`, `:3090`). On exhaustion the error enters the classification switch; `Classify(0,…)` → `default` → `return nil, err` (`:1200`, `:3302`) — the raw `ClientError{request failed|stream read failed, Cause: transport}` from `doRequest`/`doStreamRequest`, never the outer `All N attempts failed` / `streaming failed after N attempts` wrapper (`:1248`, `:3306`), exactly as pre-feature. Alias failure is recorded only by the PM/loop on the returned error, so no mid-lane `RecordAliasFailure`. Pinned: `TestChat_TransientRetriesExhaustedSurfacesTransportError` (hits==3 = 1+2, PASS), `TestTransientLaneRespectsBackoffCeiling` (PASS), `TestChat_TransientRetriesZeroIsPassThrough` (hits==1, PASS — default 0 is byte-identical).

**C-5 — TransientRetries follows the SERVING model on every selection lane.**
`WithResolvedModel:1790` and `WithModelOverride:1813` carry it; `withRequestModelOverride:1916/:1920` folds it for both lanes; the user-directive→alias fall-through (`:1861`) lands on the alias lane which also sets it; `!ok` leaves the client's own `ModelConfig` (PM builds one client per model via `createChatterFor:468`, so `c.config.TransientRetries` IS that model's). Daemon wiring `components.go:9850` and `providers.go` `modelConfigFrom` both populate it. Context-warm carries it via `WithResolvedModel` (`voice_wiring_contextwarm.go:156`) but `Warm` uses `sendWarmRequest` (own transport; no lane, no cache, no metrics — grep of `warm.go:250-339` for `metricsStore|recordUsage|doRequestRetryTransport|semanticCache|tokenCache` is empty). Pinned: `TestWithRequestModelOverride_CarriesTransientRetries` (incl. zero-is-real), `TestChatWithDeltaCallback_AliasSelectedBudgetGovernsLane`, `TestTransientRetryBudgetWiredFromModelDef` (all PASS).

**C-6 — retryState is re-created per outer attempt (L4) and this is behavior-preserving for the B-03 resume path.**
`client.go:3061-3069`. Verified at 944b0f48 that every outer-`continue` path (`FailureThrottle`/`FailureServerError` via pre-scanner HTTP-status errors; `ErrEmptyResponse` at stream end) carried an EMPTY retryState, because `doStreamRequest` only returns status errors before the SSE scanner starts (comment `:3048-3052`) and `ErrEmptyResponse` is returned without `savePartialState`. Mid-stream deaths always returned immediately (default branch). So no live outer-retry ever consumed saved partial state pre-window; `lastEventID` is never assigned anywhere (dead field, pre-existing). Fresh-per-attempt cannot regress resume; it only makes the guard honest. Pinned: `TestChatWithDeltaCallback_EmptyRetryThenTransportDeathRedialed`, `TestStreamLane_StaleStateBlocksButFreshAttemptStateRedialed` (PASS).

**C-7 — Metrics rows: one `provider_requests` row per dial, one `llm_calls` row per exhausted turn (no double-write).**
Non-streaming: `doRequest:2362-2389` records per dial (so a 1+N storm = 1+N rows, each a real provider request); `recordUsageStore` only on outer exhaustion (`:1252`, `:1557`). Streaming mid-body death: `doStreamRequest:3651-3684` records once per dial; outer default branch writes no second provider row; `llm_calls` only at `:3310`. Success after re-dial: one failure row (dial 1) + one success row (dial 2) — correct, two requests. Pinned: `TestChatWithDeltaCallback_StreamDeathWritesMetricsRow` (PASS). (Gap: L-3.)

**C-8 — `cacheHitResponse` deep copy is complete for the `Response` shape.**
`Response` (`models.go:178-213`) reference fields are exactly `ToolCalls []ToolCall` and `Metadata map[string]any`; `ToolCall`/`ToolCallFunction` are string-only value types (`:134-144`), `Usage` is a value struct, `Reasoning`/`Content` immutable strings. `cacheHitResponse:585-601` clones the slice (`append([]ToolCall(nil), …)`) and top-clones the map, zeroes `CostUSD`, preserves nil-ness. Metadata values are the scalar `llm_tier*` set (`tier_policy.go:182-184`). No aliasing hazard remains on the read side. Pinned: 4 tests in `bughunt_1126_cachehit_deepcopy_test.go` + `TestCacheHitZeroesCostUSD` (all PASS).

**C-9 — Semantic cache default-on: blast radius is narrow and the gate order is correct.**
Gate order on all three chat variants: exact-key `Get` → `semanticLookupBehindMiss` → budget gate → admission → loop (`client.go:998-1010` then `:1013`; `:1296-1310` then `:1313`; `:2990-2998` then `:3006`). A hit returns before `budget.CheckBudgetWithScope`, before `recordUsageStore`, with `CostUSD=0` → consumes no budget, writes no `llm_calls` row, no `provider_requests` row, TTFT stays -1. The tier only arms when BOTH `llm.cache.enabled` (ships false, `config/meept.json5:166`) AND an embedder resolves (`memory.embeddings.enabled` ships false, `:208`; `components.go:1282-1290` leaves `embedder` nil → `buildSemanticCacheTier:144` returns nil with one Warn). It is attached ONLY to the bare `c.LLMClient` (`components.go:1413-1414`); PM per-model clients (`provider_manager.go:456-468`) and every auxiliary client (`createAuxiliaryLLMClientWithResolver:8500-8504`: classifier/intent analyzer, summarizer, extract, planner, critic) get neither `WithTokenCache` nor `WithSemanticCache` — so the classifier "same prompt, different expected answer" concern is moot: it never touches any cache tier. Warm bypasses via `WithNoCache` (`warm.go:214`), honored by both seams (`client.go:537`, `:608`). Tool-call-bearing responses: never stored (`semantic_cache.go:295`), never served (`:219`, `:278`, `client.go:556`) — no tool-call-id collision possible from the semantic tier. Config pairing: `DefaultConfig` `Enabled: true` (schema.go), template `"enabled": true` (meept.json5:179), pins `TestSemanticCacheAbsentKeyDefaultsOn`, `TestSemanticCacheExplicitFalseSurvivesLoad`, `TestSemanticCacheShippedTemplate` — `go test -run Semantic ./internal/config` ok. `providers_config_test.go` carries no semantic-cache expectations (only `--cache-reuse` spawn pins) — nothing to pair there.

**C-10 — VerifyFloor band is deterministic and time-independent.**
`semantic_cache.go:234`: `!inBandFound || score > inBandScore || (score == inBandScore && key < inBandKey)` — total order on (score desc, key asc); `key` is `sha256(partition+prompt)` hex (`:397-400`). No `time.Now` participates in selection; expiry (`:210`) removes entries and is order-independent (removed rows are skipped either way). Stage-2 re-check (`:269-280`) revalidates existence/partition/expiry/tool-calls after the lock window. Tool-call rows excluded as band candidates (`:226`). Pinned: `TestSemanticCacheVerifyBandDeterministicWinner`, `TestSemanticCacheVerifyBandExactTieKeyAsc`, `-count=5` PASS. (Residual: L-5.)

---

## Test pins — which test FAILS if each fix is reverted

| fix | reverting breaks |
|---|---|
| 741ba819 lane (whole) | `TestChat_TransientRetriesRedialsSameProvider`, `TestChatWithDeltaCallback_StreamRedialsBeforeFirstDelta`, `TestChatWithDeltaCallback_AliasSelectedBudgetGovernsLane`, e2e `TestTransientRetryAbsorbsConnectionKillSameProvider` |
| 0e429d46 H7 (reasoning in guard + savePartialState + replay) | `TestStreamLane_ReasoningOnlyDeathNotRedialed`, `TestChatWithDeltaCallback_ReasoningStreamKillDoesNotRedial` (hits would be 2), `TestDoStreamRequest_ResumedAttemptReplaysSavedReasoning` |
| 0e429d46 M1 (carry on selection lanes) | `TestWithRequestModelOverride_CarriesTransientRetries`, `TestChatWithDeltaCallback_AliasSelectedBudgetGovernsLane` |
| 0e429d46 L3 (NonRetryable before substrings) | `TestTransientTransportError_NonRetryableBeatsSubstringMarkers` |
| 0e429d46 L4 (fresh retryState) | `TestChatWithDeltaCallback_EmptyRetryThenTransportDeathRedialed` (passes either way per C-6 reasoning — the attempt-1 empty completion leaves state empty; this pin is weaker than its name), `TestStreamLane_StaleStateBlocksButFreshAttemptStateRedialed` (unit twin — tests the wrapper, not the loop; reverting L4 does not fail it) |
| 0e429d46 M3 (stream-death row) | `TestChatWithDeltaCallback_StreamDeathWritesMetricsRow` |
| 0e429d46 M2 | docs only — no test |
| 599a5039 deep copy | `TestCacheHitResponseDoesNotShareToolCallBackingArray`, `TestCacheHitResponseDoesNotShareMetadataMap`, `TestCacheHitResponseTwoCopiesAreIndependent` |
| a727464e default-on | `TestSemanticCacheDefaults`, `TestSemanticCacheAbsentKeyDefaultsOn`, `TestSemanticCacheShippedTemplate` (internal/config) |
| da4d74fe band determinism | `TestSemanticCacheVerifyBandDeterministicWinner`, `TestSemanticCacheVerifyBandExactTieKeyAsc` |

Note on L4 pins: neither test observes the loop's per-attempt construction directly. A stronger pin would drive a ctx-cancel-with-deltas on attempt 1 → but that path returns immediately (C-6), so the scenario the L4 comment describes ("after a ctx-cancel … left accumulated content, a LATER … re-dial was suppressed") is not reachable through the public API; L4 is defensive hardening, not a live-fix. Recommend amending the L4 comment in `client.go:3054-3060` to say so.

---

## Files read
- `internal/llm/AGENTS.md` (full), root `AGENTS.md`, `internal/daemon/AGENTS.md`, `internal/agent/AGENTS.md` (auto-loaded excerpts)
- `internal/llm/client.go` 225-454, 500-750, 955-1560, 1640-1940, 2154-2168, 2284-2483, 2960-3948 (all retry loops, lanes, cache sites, doRequest/doStreamRequest, options)
- `internal/llm/client_transient_retry_test.go` (full), `bughunt_1126_cachehit_deepcopy_test.go` (full)
- `internal/llm/semantic_cache.go` (full), `semantic_cache_test.go` (test names), `token_cache.go` 190-260, `models.go` (Response/ToolCall/TokenUsage/ModelConfig excerpts), `errors.go` 150-220, `tier_policy.go` 140-185, `warm.go` 195-339, `stream_toolcheck.go:82`
- `internal/llm/provider_manager.go` 400-470 (createChatterFor), grep of WithResolvedModel/WithModelOverride/semanticCache/tokenCache
- `internal/config/schema.go` (SemanticCacheConfig, DefaultConfig excerpts via grep), `schema_semantic_test.go` (test list + template test)
- `internal/daemon/components.go` 1280-1420, 8462-8541; `semantic_cache_wiring.go` (full)
- `internal/agent/loop.go` 7820-7975; `intent_analyzer.go` 375-435; `ttsr.go` (Rule struct)
- `config/meept.json5` cache/embeddings blocks; `docs/configuration/llm.md` transient_retries section; `docs/agents/opt-in-defaults.md` semantic section (grep)
- `e2e/suites/continuity-regressions/transient_retry_test.go` (test names/assertions), `e2e/harness/fakellm.go` (Status -1 lane, grep)

## Commits diffed
`git show --stat` for all 9 in-scope commits; full diffs: 741ba819 (models.go/providers.go/config.go/components.go), 0e429d46 (client.go, models.go), da4d74fe (semantic_cache.go), a727464e (semantic_cache.go, semantic_cache_wiring.go, meept.json5, schema.go); 7b0e6f6d vs 741ba819 client.go hunk diff (faithful); 944b0f48 client.go retryState/outer-loop grep (L4 behavior-preservation); `git diff --stat 944b0f48 70c79cff -- internal/llm`; `git log 944b0f48..70c79cff -- warm.go resolver.go context_firewall.go voice_wiring_contextwarm.go` (empty).

## Not read
- `internal/llm/anthropic.go`, `codex.go` (lane not wired there by contract; grep for `TransientRetries|isTransientTransportError` empty)
- `internal/llm/cache_key_builder.go` body (only method signatures; exact-key scope is pre-existing)
- `e2e/suites/continuity-regressions/transient_retry_test.go` body beyond assertions; `e2e/manifest.json` entries
- `docs/reference/generated/*.md`, `docs/workflows/llm-routing-quality.md`
- `internal/llm/resolver.go`, `context_firewall.go`, `internal/daemon/voice_wiring_contextwarm.go` (06bdd865 — untouched by window, not re-audited)
- `internal/config/schema.go` `NormalizeSemanticCacheDefaults` body (pinned by `TestNormalizeSemanticCacheDefaults`, passing)
