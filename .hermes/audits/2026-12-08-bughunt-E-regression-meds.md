# 2026-12-08 — Auditor E: regression review of the mid-window MED-ledger fixes

Branch main @ eec3656b2. Commits fully diffed: `d4d6167ba` (A-MED-1 + A-MED-2), `1cdc65360` (B6 + A-MED-3 + C-MED), `8fc3b8d1d` (ledger record). Read-only: no code was modified; pins were exercised only by running existing tests (`go test` on internal/agent, internal/security, internal/employee, and `-tags e2e ./e2e/suites/goal-round-restart-pin/` — all green at HEAD).

## Findings

### 1. HIGH — B6 sibling-family carry missed the PRODUCTION client dial: `internal/transport` still floors at TLS 1.2

The fix floors `security.ServerTLSConfig`/`security.ClientTLSConfig` — but grep shows those constructors have **zero production callers** (`grep -rn 'ServerTLSConfig\|ClientTLSConfig' --include='*.go' .` outside the package and its pin returns nothing). The TLS client the binaries actually dial with is `internal/transport`, which keeps its own hand-built `tls.Config` with a **1.2 floor**:

- `internal/transport/http_client.go:57` — `const DefaultTLSMinVersion = tls.VersionTLS12`
- `internal/transport/http_client.go:92` — `c.tlsMinVersion = DefaultTLSMinVersion` (applied when no option is given)
- `internal/transport/http_client.go:85` — `&http.Client{…, Transport: &http.Transport{TLSClientConfig: &tls.Config{}}}` then mutated to 1.2
- `internal/transport/http_client.go:146-151` (`buildTLSConfig`) — `MinVersion: c.tlsMinVersion` (1.2), plus `InsecureSkipVerify: true` by default
- `internal/transport/http_client.go:135` (`applyPinning`) — re-stamps `tlsCfg.MinVersion = c.tlsMinVersion` (1.2) even on the pinned path

This is the exact "partial coverage across parallel implementations" class #230 closed on `internal/comm/http/security.go:94` `BuildTLSConfig` (1.3-floored) and that B6 closed on the security constructors — the live production client was left out of both sweeps. Production users of this dial: `cmd/meept/main.go:305`, `cmd/meept-lite/main.go:47`, `cmd/meept-kanban/main.go:236`, `internal/mcp/server.go:574`. The ledger entry "B6 TLS floor: internal/security/tls.go floored at 1.3 … executed red-proof" is true as written but fixes dead code while the wired path keeps the pre-#230 posture. The loopback/self-signed `InsecureSkipVerify` default may be deliberate (comment says G402 intentional); the 1.2 floor is the unfixed half.

### 2. MEDIUM — A-MED-3 composed state: rehire over a live **tier-3** loop delivers `SetConstitution` but not the escalation gate; the gate keeps enforcing the OLD constitution

`deliverHireConstitutionToLiveLoop` (internal/employee/manager.go:1096-1106) ends at `m.deliverConstitutionToLiveLoop(employeeID, c)` → `loop.SetConstitution(c)` (goal_loop.go:836-846, atomic swap). That covers Assess (goal_loop.go:914-932 reads `l.constitution` under lock each round) and CanExecutePlan (goal_loop.go:67-70). But the tier-3 escalation lane does not read the loop's constitution through `SetConstitution`:

- `internal/daemon/components.go:7907-7920` — `escalationGateForTier` **closes over the construction-time constitution**: `constitution := c; return func(_ *employee.Constitution, cand employee.CandidatePlan) … ShouldEscalate(constitution, cand)`. The first argument the loop passes is explicitly discarded (`_`).
- `internal/employee/goal_loop.go:2445` — `escalate, escalateReason := gate(constitution, candidate)` passes the NEW constitution; the closure ignores it and evaluates `ShouldEscalate` on the OLD one.
- The gate is installed only at construction (`goal_loop_hire.go:134-136`, `WithEscalationGate`); nothing refreshes it on `SetConstitution` (grep: no `SetEscalationGate`; `WithEscalationGate` has no delivery-path caller).

Net composed state after a no-retire tier-3 re-hire: Assess builds prompts from the new charter, but escalation-to-signoff decisions (risk bands, tool/action triggers) still match against the superseded constitution's `Constraints.EscalationTriggers` — the same staleness class A-MED-3 claims to close, surviving in a second seam. The commit message's claim "the loop's own atomic SetConstitution makes the swap safe between rounds" is true for what SetConstitution touches and silent about the gate. Note this residual predates the fix and is shared with the #227 amend path (2634/3302 deliver only SetConstitution too); the fix's pin (`rehire_live_loop_delivery_pins_test.go`) tests tier-1 (`hireConstitution` forces `Tier1Reactive`), so it cannot catch this. No wedge risk found: the gate misjudges, it does not block.

### 3. LOW — ledger claim "Gate green at d4d6167ba (166 pkgs, 0 fail)" did not include the e2e-tagged C-MED pin

`8fc3b8d1d`'s `.hermes/audits/2026-12-06-meds-gate.log` is a plain `go test ./...` run: the only `e2e/suites` entries are contact-chain, runtime-hang/fakeserver, voice_opening — the `goal-round-restart-pin` package (build tag `e2e`, `restart_dance_pin_test.go:1`) was not in the claimed gate. The pin suite itself does pass at HEAD (verified: `go test -tags e2e -count=1 ./e2e/suites/goal-round-restart-pin/` → ok, 0.391s, including the self-red-proof `TestPinDetectsInjectedRestartInScratchCopy`), so this is claim precision, not a red pin. The C-MED red-proof claim holds by reading: the injected-restart test runs the real detector against a spliced `rebootForRegistration` wrapper carrying `exec.Command` (lines 235-287) and fails if undetected; a regression of the brace-walk scanner is separately caught by the non-vacuity guards (lines 203-227, `total < 4`).

### 4. LOW — C-MED pin scope is file-list-keyed, so a dance in an unwatched suite escapes it

`restart_dance_pin_test.go:48-53` — `watchedSuites` enumerates exactly 4 files (goals-plans, goal-completion ×2, escalation-resume). The shape detector itself is good (call-shape + transitive in-file helper chain, survives renames; verified by reading `funcTriggersRestart`, lines 146-169 — a renamed wrapper calling `exec.Command`/`Stop(`/`Boot(` in its own body is caught regardless of name). But a reintroduced dance in any other goal-driving suite (e.g. a future `goal-recovery` suite) is out of scope by construction. Documented in-file ("Other suites … are out of scope"); a suite-discovery walk (glob `e2e/suites/*/`) would close it.

### 5. LOW — A-MED-1 INFO line also fires on benign duplicate deliveries

`internal/agent/handler.go:2700-2729` — the suppressed branch logs at INFO for every refused claim, including the ordinary re-published `task.completed` the branch's own comment names as a supported shape (line 2701: "A duplicate task.completed delivery …"). Semantics are correct (no second terminal; `suppressedText` selection is right: `task_failed_relay` → `errMsg`, verified against the caller at 2932-2933 where `relayErr` is already the mapped error text — note the mapping is then applied twice, `relayUserFacingIfTyped(relayUserFacingIfTyped(x))`, which is idempotent because `relayCause` fails to match the rendered prose and returns it byte-identically). Cost is log noise only. Sibling check: `claimFailureRelay` refusal (2860-2863) already logged INFO pre-fix; the same class in `handleTaskRejected`/`task_rejected_relay` (3018) flows through the same fixed branch, so the family is covered.

### 6. LOW — dead code left by the A-MED-2 rewrite: the `exempt` map in `reapplyMaskedFences` is never consulted

`internal/agent/loop_masking.go:380-383` — `exempt := map[int]bool{}; for _, i := range obs[restoreLimit:] { exempt[i] = true }` is built, but the new loop (`for obsPos := 0; obsPos < restoreLimit; obsPos++`, line 384) bounds iteration so `exempt` is never read. Harmless (the bound subsumes it); it will trip a future deadcode/liveness sweep.

## Composed-state answers (questions 1-6)

1. **A-MED-2 age gate on all restore paths: PASS.** The masked bytes have exactly one write site (`recordMaskedFences`, loop_masking.go:437, gated on `rewrote > 0` from `maybeMaskObservations`:306-317, legacy lane only) and one restore site (`reapplyMaskedFences`:358, called at 306 before every legacy-lane candidate pass). There is no retry/resume side door: the cache is turn-scoped (`resetTurnGuards`, loop.go:6594), re-sourced views re-enter the same `reapply` each iteration, and the age + byte-consistency gates are evaluated per restore call (no latch — nothing is consumed on fire; a skipped fence re-masks via the candidate path exactly once, pin (a) verified). Frozen lane never touches the cache (maskSnapshotInPlace persists in the snapshot by design). Red-proof claim checks out: in pin (a)'s freshView the presented bytes equal the recorded original, so byte-consistency alone would NOT block the restore — only the age gate does; removing it fails the pin as claimed.
2. **TLS floor coverage: FAIL — finding 1.** Floor lands on `security.Server/ClientTLSConfig` (both verified floored, `tls_floor_pin_test.go` 5-row table, real cert fixture, pin green at HEAD) and `comm.BuildTLSConfig` was already floored; but `internal/transport`'s hand-built client config (the only production client dial) keeps its own 1.2 floor, and portal supervisor/proxy and e2e harness carry `InsecureSkipVerify: true` literals (proxy.go:56,195; docker.go:53; harness clients.go:61,219; daemon.go:896,1167 — loopback-by-contract, lower concern). No websocket dialer with hand-built TLS found in production packages.
3. **A-MED-3 composition: MOSTLY PASS, one residual — finding 2.** Production dot-caller exists and is wired (`manager.go:1825` inside `Hire` behind `GetGoalLoop != nil`; the injected dep `goalLoopRegistrar` is set by the daemon at `goal_loop_hire.go:253`, not test-only). Retire-then-rehire composes (Retire deletes the loop, manager.go:1993; pin `TestRetireThenRehireRegistersFreshLoop` green). Rehire-then-retire composes (delivery is atomic `SetConstitution`; Retire's delete-then-drain semantics unaffected by which constitution the loop holds). No wedge: delivery never blocks (`RLock` → `SetConstitution` → done), and the redundant same-copy delivery on the fresh-hire path is inert (early-return when `existing == nil`, 1097-1099; on the fresh-registered path it re-sets identical bytes). The residual is the escalation-gate closure (finding 2).
4. **C-MED pin: genuinely shape-keyed, red-proof real** (finding 3's caveat aside). Which assertion fails on regression: `TestGoalRoundSuites_CarryNoRegistrationRestartDance` errors at restart_dance_pin_test.go:193-197 the moment a goal-round-shaped function's in-file helper chain reaches `Restart|Stop\(|Boot\(|exec.Command` or the five historical names; a scanner regression trips the non-vacuity guards (220, 225); a renamed-dance regression trips `TestPinDetectsInjectedRestartInScratchCopy`'s `t.Fatal` at 285. Not a mirror guard — the detector is exercised against a positive it must reject.
5. **Commit-claim drift: LOW items 3 and 5 only.** d4d6167ba's claims match the diff (relayUserFacingIfTyped mapping real at handler.go:2718-2727; keepRecent+originals signature change matches; "original carried forward when re-recording an already-restored fence" matches the guard at loop_masking.go:481-485). 1cdc65360's claims match except the SetConstitution-completeness implication (finding 2) and the B6 red-proof claim ("reverting the server floor fails the pin on 4 rows") is consistent with the 5-row table. 8fc3b8d1d's "all 5 … with executed red-proofs" overstates gate coverage for the e2e-tagged C-MED suite (finding 3).
6. **Sibling-family carry: finding 1 (transport TLS floor — the strongest), finding 2 (gate closure shared with the #227 amend path at manager.go:2634/3302), finding 5 (suppressed-relay family: `claimFailureRelay` refusal was already INFO, now consistent).** No other same-shape instances found: `turnMaskedFences` is the only fence-keyed carry map in the loop packages; no other Debug-level terminal drops remain in handler.go.

## Files read

- internal/agent/loop_masking.go (full, 527 lines), loop.go (masking field 1090-1106, resetTurnGuards 6580-6595, render seams 6838-6922, 7140-7185), handler.go (2654-2774, 2857-3020, relay seams), relay_error_1126.go (150-232), amed_med_fixes_test.go (full), loop_masking_236_test.go (diff), a53/acp listings via grep
- internal/security/tls.go (full), tls_floor_pin_test.go (full)
- internal/employee/manager.go (1035-1235, 1540-1650, 1786-1846, 2600-2645, 3280-3310, 3740-3765, Hire body), rehire_live_loop_delivery_pins_test.go (full), goal_loop.go (constitution/gate/Assess/Decide/decideTier3 seams), enforcement.go (2514-2560)
- internal/daemon/goal_loop_hire.go (full), components.go (escalationGateForTier 7907-7921), AGENTS.md context blocks (agent, comm, daemon, voice)
- internal/transport/http_client.go (full), internal/comm/http/security.go (60-140)
- internal/agent/restart… → e2e/suites/goal-round-restart-pin/restart_dance_pin_test.go (full)
- portal/internal/proxy/proxy.go, portal/internal/supervisor/docker.go, e2e/harness/{clients,daemon}.go (TLS sites only), voicechild/voice TLS greps
- git show (full diffs): d4d6167ba, 1cdc65360, 8fc3b8d1d + ledger/gate log blobs

## Commits fully diffed

d4d6167ba, 1cdc65360, 8fc3b8d1d (all three, every file).

## NOT read

- Full bodies of internal/employee/goal_loop.go (4k+ lines — read the constitution/gate/decide seams only), manager.go beyond the cited ranges, enforcement.go beyond ShouldEscalate
- internal/llm masking-policy internals (runPromptMaskingPass candidate selection) — trusted via pin behavior + prior 12-06 auditor A coverage
- The worktree copy at .hermes/worktrees/jev-voice-supervisor (excluded per scope; grep hits there are mirrors)
- Vendor/portal deep internals beyond the TLS literal sites; e2e suite bodies for goals-plans/goal-completion/escalation-resume (pin reads them as text; I did not re-audit their test logic)
- docs/generated/bus-topology.* working-tree modifications (excluded per instructions; only `git show HEAD:` blobs used where needed)
