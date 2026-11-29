F5 fix wave — internal/llm transient-lane hardening (M2, L9, L10, L11)
Date: 2026-11-27
Findings source: .hermes/audits/2026-11-27-bughunt.md + 2026-11-27-bughunt/03-llm-transient-cache.md
Anchor at dispatch: 70c79cff; landed on top of sibling lanes (merge 3f628d4f, employee fix 503bb350).

## Fixes

### M2 — partial-state save on the onDelta error exit + StreamAbortedError NonRetryable
- internal/llm/client.go (doStreamRequest, ~:3602): the onDelta-error exit now
  calls savePartialState() before returning, mirroring the scanner.Err and ctx
  error exits. Without it the transient lane's duplication guard saw zero
  delivered deltas on that exit and re-dialed any callback error whose message
  carried a transport marker.
- internal/llm/models.go: added (*StreamAbortedError).NonRetryable() bool { true }
  next to Error() so the lane's L3 belt-and-braces guard (isTransientTransportError,
  client.go:265) blocks the re-dial regardless of the rule-condition text.
  internal/agent/loop.go:7908 construction site unchanged — the method lands on
  the type, so both construction sites (streaming + full-response) get it.
- Chosen shape: BOTH audit options applied (save + NonRetryable). Note: NonRetryable
  alone leaves a live re-dial hazard for non-TTSR caller errors (a dead WS
  consumer writing "broken pipe" into its error message); the save closes that
  lane. Probe evidence: with only the save removed, a caller error carrying a
  transport marker after one delta re-dialed 3 times (4 provider hits).

### L9 — substring narrowing (CHOSEN: drop the bare "EOF" marker)
- internal/llm/client.go isTransientTransportError (~:281-293): removed the bare
  3-char "EOF" substring marker; kept "unexpected EOF" (the real wrapped wire
  shape of the uvicorn worker-kill), "connection reset", "broken pipe", and the
  client's own wrapper prefixes. Typed io.EOF / io.ErrUnexpectedEOF still classify
  through the errors.Is checks ABOVE the substring block, so no real transport
  shape regresses: the wire death is (a) typed EOF via ClientError.Unwrap, or
  (b) *net.OpError, or (c) a url.Error ("request failed: Post ...") whose text
  still matches "request failed: Post" — verified against the four producer
  sites (client.go:2392, :2397, :3388, :3686) and the historical producer commit
  (741ba819, the lane itself; no other emitter of a bare-EOF untyped shape).
  The other audit option (require typed causes before substrings) was NOT needed:
  the L3 NonRetryable guard plus the M2 save already neutralize the only two
  reachable user-controlled shapes (StreamAbortedError, caller errors).

### L10 — pre-response transport-death metrics row
- internal/llm/client.go doStreamRequest (~:3386): the httpClient.Do error exit
  now records the failure-shaped provider_requests row (ErrorType via
  metrics.ClassifyError + ErrorTypeNetwork when isTransientTransportError,
  HTTPStatus 0, zero tokens), mirroring the M3 mid-body branch and the
  doRequest non-streaming failure row. Previously the founding-incident shape
  (proxy worker killed before answering) was dark in the ledger; each re-dial
  now also leaves a row.

### L11 — doc drift
- internal/llm/models.go:309 guard list: now counts content, reasoning, AND
  tool-call deltas (matches the client.go:363 guard).
- internal/llm/semantic_cache.go:68: "Default FALSE (opt-in)" -> "Default TRUE
  (opt-out ... audit-P4 owner ruling, a727464e)".
- internal/daemon/semantic_cache_wiring.go:139: stale "Opt-in default false"
  -> explicit-disabled branch comment noting the shipped default-on posture.
- internal/llm/AGENTS.md cache-site line pins refreshed to HEAD:
  client.go:1007/:1306/:2995 semantic gate sites; exact-only sites :1000/:1298/:2992;
  semanticStoreAfterSuccess :586 -> :607; semantic_cache.go :293/:217/:276 ->
  :294/:219/:278; verifyBehindBand :260 -> :262. (schema.go pins :1451/:1487-1488/
  :1501 verified still accurate at HEAD — unchanged.)

## Pins (internal/llm/client_transient_retry_test.go, appended)
- TestStreamLane_TTSRAbortAfterDeltaNotRedialed — mid-stream TTSR abort (EOF in
  the rule condition) through the REAL ChatWithDeltaCallback lane over httptest:
  exactly 1 provider hit, deltas delivered exactly once, error surfaces as
  *StreamAbortedError.
- TestStreamLane_CallerErrorWithTransportMarkerAfterDeltaNotRedialed — caller-side
  onDelta error with "broken pipe" in the message after one delta: exactly 1 hit
  (the saved partial state is the only guard for this shape).
- TestStreamLane_TTSRAbortIsNotRetriedAsTransport — NonRetryable declaration at
  the classification seam (isTransientTransportError false + errors.As reaches
  NonRetryableError).
- TestTransientTransportError_StreamAbortedErrorNeverTransient — L9 classification
  table: bare-EOF untyped messages no longer transient; "unexpected EOF" (bare +
  wrapped), typed io.EOF/ErrUnexpectedEOF still transient; TTSR abort not transient.
- TestChatWithDeltaCallback_PreResponseDeathWritesMetricsRow — two pre-response
  hijack deaths + recovery: RequestCount 3, ErrorCount 2 (exactly one failure row
  per dead dial), recovery answer intact.
- Budget math pin: TestTransientRetryBudgetWiredFromModelDef (existing) passes
  unchanged.

## Non-vacuity probes (break-fix-restore, all verified)
- M2 save removed: CallerErrorWithTransportMarker pin FAILS (4 provider hits,
  prefix re-emitted 3x). Restored: passes.
- L9 marker + NonRetryable removed: classification pin FAILS on the two
  bare-EOF cases ("read TCP: EOF", "context mojo EOF vibes" = true).
  With NonRetryable restored and only the marker restored: classification pin
  still FAILS on the same two cases (isolates the L9 substring fix).
- NonRetryable removed entirely: build failure at the pin's abort.NonRetryable()
  call (linkage proof; TTSRAbortAfterDeltaNotRedialed probe separately blocked
  by this compile error — run in a second stage with the method present).
- All fixes restored and verified byte-identical to the fix state before commit
  (diff reviewed hunk by hunk).

## Gates
- go vet ./internal/llm clean.
- go test -count=1 ./internal/llm/ ./internal/agent/ — see commit messages for
  the exact per-commit gate evidence (run before each commit).

## Commits (concern-split)
- (a) 7d045e72 — M2 + L9: internal/llm/client.go, internal/llm/models.go,
      internal/llm/client_transient_retry_test.go — retry-lane hardening + pins.
      IMPURITY (disclosed): the L10 pin test rode in this commit's test file
      (single test file, sequential staging); it fails at this commit's tree
      until (b) lands one commit later. Concern split is otherwise clean —
      (a)'s production diff carries only M2+L9 hunks.
- (b) f4f236cb — L10: internal/llm/client.go (metrics block only) — pre-response
      metrics row + implementation note in the message.
- (c) a980b2f17 — L11: internal/llm/models.go (doc comment), internal/llm/semantic_cache.go,
      internal/daemon/semantic_cache_wiring.go, internal/llm/AGENTS.md — docs.
- Landing environment: siblings were committing continuously (employee, metrics,
  sms/contact, daemon/config, agent M6 lanes); three index.lock waits and one
  sibling `go clean -cache`-style build-cache eviction (hook gate 1 failed with
  missing cache entries mid-read; recovered by re-run, no --no-verify used) —
  commit (c) needed a serial-mode retry after the cache rebuilt.
- Post-landing verification at a980b2f17: full internal/llm suite ok (54s,
  -count=1); all five new pins pass; go vet clean; my owned files carry zero
  uncommitted hunks.

## Environment / shared-tree notes
- A live sibling MERGE_HEAD (71dec58b, fix/gh-186 blame-join race) was present at
  dispatch; all commits HELD until it resolved (cleared as 3f628d4f). No stashes.
- Sibling lanes were concurrently editing internal/daemon (sms/voice/employee) and
  internal/agent; my commits carry explicit pathspecs only (owned files).
- The patch tool warned that sibling 'sa-0-87f3ac3a' had touched
  internal/llm/AGENTS.md and semantic_cache_wiring.go; diffs were re-read and
  verified to contain only my hunks before staging.

## Disclosure ledger
- L9 chose the marker-drop option, not the typed-cause-requirement option — see
  the M2/L9 section for the evidence trail.
- L10's row writes cfg.ProviderID/ModelID from the doStreamRequest closure; if a
  future lane adds request-scoped model overrides INSIDE doStreamRequest (they are
  folded earlier, at buildChatRequest), the row attribution must follow — noted,
  no action today.
- docs/workflows/llm-routing-quality.md: no file:line cache pins found needing
  refresh at HEAD (grep verified) — no edit required.
- Pre-existing L-5 (stage-1 tie-break map order) NOT touched — out of F5 scope.
- internal/agent/loop.go:7908 (the M2 construction site) was NOT edited: the
  NonRetryable method lands on the *llm.StreamAbortedError type, so both
  construction sites get it without touching internal/agent. Disclosed per the
  brief ("+ nothing else").
- The gate's internal/agent failures at commit time (TestDeliverInterviewAnswer_*
  + TestColdInterview*, plus a build break on SkillContextEagerBodies in
  prompt_ambient_context_test.go) belong to the sibling H5/L2 lanes' IN-FLIGHT
  uncommitted WIP (their loop.go inversion + the not-yet-updated old-default
  pin). Zero F5 hunks in internal/agent — my commits carry explicit llm-only
  pathspecs. A user-denied edit blocked me from repairing that stale test file;
  left for the owning lane.
- Post-landing clock-boundary flake observed (NOT introduced by F5): sibling
  throttle tests TestClientChat/TestAnthropicChatWithProgress_Bare429Exhaustion
  ReturnsThrottleBackoff intermittently fail at -count=3 under concurrent gate
  load (RetryAt 1.4ms past the assertion window). Passes at -count=1 and in the
  full -count=1 suite run. Owner: the throttle/backoff lane.
