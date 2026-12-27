# GLM-5.2 Findings Round 9 — Deferred Implementation

**Source:** `docs/plans/glm52-findings-9.md`

Round 9's Grand Summary lists 6 deferred items (D1-D6, with D5 a duplicate of D3).
The source document's "Follow-up: Deferred Items Resolution (Session 2)" section records
those items as resolved, plus follow-on latent items D6b and D6c. One additional feature
gap (PTY idle session reaping) was deferred in Run 3 and is not part of the D1-D6
resolution table. Items deferred during Run 2 and resolved during Run 3 are included for
completeness.

## Deferred Items

| ID | Severity | File | Description | Resolution |
|----|----------|------|-------------|------------|
| D1 | Medium | `internal/queue/queue.go:182` | `agent_id` targeting not enforced in `Claim` (passes empty agentID); design gap across `Worker`, `Pool`, `cluster_queue`, `queue_service`, `api_handlers`, tests | Fixed (Session 2) — added `agentID` parameter to `Queue.Claim`, propagated through persistent/cluster queue, worker, pool, services and HTTP handlers; two targeting tests added |
| D2 | Low | `internal/tts/player.go` | `AudioPlayer` never closes oto.Context (feature gap requiring API change and lifecycle wiring) | Fixed (Session 2) — added `Close() error` to `Synthesizer`, implemented on `AudioPlayer`/`PiperEngine`/`PlatformEngine`, wired into `Manager.Close()` and TUI quit paths |
| D3 | N/A (orphan code) | `internal/tts/piper.go:216-241` | Orphan functions `checkPiperAvailable()` and `readPiperConfig()` left per minimal-change policy | Fixed (Session 2) — both functions removed after verifying zero call sites; unused imports removed |
| D4 | N/A (orphan code) | `internal/pty/session.go:450-462` | Orphan exports `WriteToPseudoTerminal()`, `SetPseudoTerminalSize()` | Fixed (Session 2) — both removed after verifying zero call sites |
| D5 | N/A | `internal/tts/piper.go:216-241` | Duplicate of D3 (same orphan functions) | Closed — duplicate of D3 |
| D6 | Low | `internal/comm/http/server.go:399` | Queue (`queue.job.*`) and plan (`plan.*`) events not forwarded to WebSocket clients (pre-existing architectural gap) | Fixed (Session 2) — added `queue.*`, `queue.*.*`, `plan.*`, `plan.*.*` subscriptions; `transformBusEventToWS` maps queue prefix to `job_update` and plan prefix to `plan_update` |
| D6b | Low | `internal/daemon/components.go:1456` / `internal/daemon/daemon.go:711` | `RalphLoop.SetPlanManager` received nil because `PlanManager` is created later in `New()` (latent wiring gap noted in observation 6) | Fixed (Session 2) — added nil-guarded `SetPlanManager`/`PlanManager()` on `RalphLoop` and wired it right after `PlanManager` creation; added to nil-safe setter suite |
| D6c | Low | `internal/daemon/daemon.go:1235` | `metricsStoreWrapper.GetHistoricalMetrics` accepted `ctx` but did not pass it to the underlying store | Fixed (Session 2) — `Store.GetHistoricalMetrics` now takes `ctx` and uses `QueryxContext`; wrapper propagates it |
| PTY-IDLE | Low | `internal/pty/manager.go` | No idle session reaping (feature gap requiring timeout + sweeper design); listed as "Deferred (unchanged from Run 2)" in Run 3 Section C | Open — tracked in `docs/plans/glm52-findings-9.md` (historical audit record); not among the D1-D6 items resolved in Session 2, and current `internal/pty/manager.go` has no idle-reaping logic |
| R2-DOCKER | Medium | `internal/runtime/docker.go:218-249` | I/O under mutex in `DockerBackend.Close()` — `StopContainer`/`RemoveContainer` called while holding `b.mu` (deferred in Run 2) | Fixed in Run 3 (3.6) — snapshot `containerID` and clear it under lock, release lock, then call Docker API |
| R2-LEARNING | Medium | `internal/selfimprove/learning.go:902-908` | `savePatterns()` shallow snapshot data race (deferred in Run 2) | Fixed in Run 3 (3.7) — marshal inside lock in `savePatterns`/`StorePattern`/`Consolidate`; `Close()` uses `deepCopyPatterns()` before marshaling outside the lock |
| R2-TUI-IMPORT | Build break | `internal/tui/models/chat.go:30` | Duplicate `pkg/id` import noted in Run 2 | Resolved in Run 2 — duplicate import removed by the Section 6 subagent |

## Non-deferred notes

The source document also records one "Not fixable" item that is not a deferred item:
`ui/flutter_ui/lib/main.dart:61` (`void onWindowClose() async`) cannot return
`Future<void>` because the `WindowListener` mixin from `window_manager` declares
`void onWindowClose() {}`; the `async` keyword on `void` is the only valid form here.

## Resolution Status

- Items deferred in the Round 9 Grand Summary: 6 (D1-D6; D5 duplicate of D3)
- Resolved in Session 2: D1, D2, D3, D4, D6 (and D5 closed as duplicate) plus D6b, D6c
- Additional open feature gap: PTY-IDLE (not part of D1-D6)
- Run 2 deferrals resolved in Run 3: R2-DOCKER (3.6), R2-LEARNING (3.7), R2-TUI-IMPORT
- Remaining open: PTY-IDLE only
