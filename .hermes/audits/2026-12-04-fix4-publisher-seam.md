# FIXER 4 — loop clone/publisher seam (B-02, B-07) — 2026-12-04

Branch main, HEAD before fix: `43146f44d` (moving; shared tree with sibling fixers).
Commit: **`b2ec596cc`** — `fix(agent): arm refusalEventPublisher post-options on every loop path — clones + registry specialists (B-02); supervisor snapshot closure reads under lock (B-07)`
Paths: `internal/agent/loop.go`, `internal/agent/refusal_publisher_arming_test.go` (new, 226 lines).

## Verification at HEAD (pre-fix)

Both findings confirmed live against the audit
`.hermes/audits/2026-12-04-bughunt-B-llm-daemon-rpc-comm.md`:

- **B-02 HIGH — confirmed.** The bus-closure arming of
  `refusalEventPublisher` sat inside the `WithResolver` option body
  (loop.go:1718 at audit HEAD) and required `l.bus != nil` at
  option-apply time. `ConfigSnapshot` orders `WithResolver` (index 1)
  before `WithMessageBus` (index ~30), and registry `createLoop`
  appended `WithResolver` (registry.go:904) before `WithMessageBus`
  (:937). Only the daemon template stayed armed (components.go orders
  `WithMessageBus` :2487 before `WithResolver` :2523). Net: clones
  (manager/handler/dispatcher/voice/components) and registry
  specialists never armed the publisher → no `agent.model_escalated`
  event on any escalation.
- **B-07 LOW — confirmed.** The ConfigSnapshot supervisor closure read
  `l.supervisor.cfg` raw inside the closure body, which runs when
  `NewAgentLoop` applies the option — after the snapshot's
  `defer l.mu.RUnlock()` released the lock. (The snapshot itself holds
  the RLock at construction time, but the closure executes later.)

## Fixes

### B-02 (root fix)

- Removed the arming block from the `WithResolver` body
  (loop.go:~1718), replaced with a comment explaining the move.
- Added `func (l *AgentLoop) armRefusalEventPublisher()` next to
  `WithResolver` (loop.go:1736): the same bus closure (same
  `models.NewBusMessage(MessageTypeEvent, l.agentID, payload)` shape →
  `busRef.Publish(topic, msg)`), guarded `if l.refusalEventPublisher
  != nil || l.bus == nil { return }` — only-arm-when-nil keeps
  explicit test/daemon setters authoritative; nil-safe (no bus = nil
  publisher = handleRefusal skips).
- Call site: `NewAgentLoop` immediately after `applySchemaModeWithLock`
  (loop.go:3726) — i.e. AFTER the full option slice. Every
  construction path funnels through `NewAgentLoop`, so the bus is
  final regardless of option order:
  - NewAgentLoop direct (daemon template — bus-first order unchanged
    in behavior, arming now identical),
  - ConfigSnapshot clones (manager.GetOrCreateWired, handler.go,
    dispatcher.go, daemon voice_employee.go + components.go clone
    sites) — all apply the snapshot through NewAgentLoop,
  - registry createLoop (registry.go:1127) — calls NewAgentLoop,
  - voice GetOrCreateWired — rides manager.GetOrCreateWired →
    ConfigSnapshot → NewAgentLoop.
  No registry.go change was needed (collision with the fleet fixer
  avoided entirely); option order there is now irrelevant to this
  seam.

### B-07

The ConfigSnapshot supervisor closure now reads through
`supervisorConfig()` (supervisor_judge.go:134), which takes its own
`l.mu.RLock` — the same posture as the adjacent momentRenderer twin —
instead of touching `l.supervisor.cfg` raw:

```go
func(l2 *AgentLoop) {
    if cfg, armed := l.supervisorConfig(); armed {
        l2.SetRefusalSupervisorConfig(cfg)
    }
},
```

A nil supervisor slot returns `armed=false` → no-op closure
(feature-off clone shape unchanged). This preserves both halves of
`TestSupervisorConfigSurvivesClone` (armed template → armed clone;
bare template → unarmed clone) — both still green.

## Pins (internal/agent/refusal_publisher_arming_test.go) — red-proofed

1. `TestRefusalEventPublisherArmedOnClone` — template with bus +
   non-nil resolver; asserts the snapshot's own option ORDER
   (resolver idx < bus idx, by probing each option against a fresh
   `&AgentLoop{}`) so the pin cannot rot into a bus-first shape;
   clone built from the snapshot must report
   `PublishRefusalEvent(...) == true` and the publish must land on
   the real bus (exact-topic subscriber `agent.model_escalated`;
   awaitTotal bounded wait — publish is a non-blocking send).
2. `TestRefusalEventPublisherArmedOnRegistryLoop` — real
   `createLoop` path via `RegistryConfig{Resolver, MessageBus}`;
   loop must report `PublishRefusalEvent == true` and reach the bus.
3. `TestRefusalEventPublisherExplicitSetterWins` — an explicit
   pre-set publisher survives an `armRefusalEventPublisher()` call
   (function-pointer identity) — only-arm-when-nil precedence.
4. `TestRefusalEventPublisherNilBusStaysNil` — bus-less loop:
   `PublishRefusalEvent` false, no panic (historical bus-less boot
   shape byte-identical).
5. `TestRefusalEventPublisherClosurePublishesBusMessage` — closure
   shape: `MessageTypeEvent`, agentID as `Source`, payload JSON
   rides, delivered to the exact-topic subscriber.

**Red proof (executed):** simulated the pre-fix shape by
short-circuiting `armRefusalEventPublisher` (equivalent to reverting
the arming move back into the WithResolver body — the arm guard then
evaluates against a nil bus in the pins' resolver-before-bus order):
`TestRefusalEventPublisherArmedOnClone` and
`TestRefusalEventPublisherArmedOnRegistryLoop` both FAIL. Restoring
the fix: both PASS. (Simulation reverted before commit; `grep
RED-PROOF` on loop.go = 0 in the committed tree.)

Untouched pins: `TestSupervisorConfigSurvivesClone`,
`TestRegistryFeedsSupervisorConfig`, daemon
`TestSupervisorWiring*` (incl. `TestSupervisorWiringPublisherClosure`),
`TestAgentLoop_GlobalRefusalModelSurvivesClone` — all green.

## Gates

- `go test -count=1 ./internal/agent/` — **ok, full suite green at the
  final tree** (110s; also verified 2x mid-flight with sibling fixers'
  dirty files present). EARLIER 10m-timeout FAILURES were caused by the
  VOICE FIXER's then-uncommitted `voice_delta_killpath_test.go`
  (t.Cleanup deadlocking on `SetVoiceDeltaSink(nil)` when a probe left
  the loop mutex held after a non-returning RunOnce shape, plus a
  nil-map panic in `nudgeClassCounts` — the map is rebuilt per-turn by
  `resetTurnGuards`, so a pre-RunOnce write only survives when the turn
  never resets it). With the voice fixer's test file present at HEAD,
  all three TestVoiceDeltaKillPath* pass in 0.9s and the FULL suite is
  green — the earlier hang was a transient dirty-tree interaction, not
  my commit.
- `go test -count=1 ./internal/daemon/` — full-suite status at final
  tree: 1 FAIL (`TestAdapterGuardTripLatchesPendingClear` in the
  VOICE FIXER's UNTRACKED `voice_adapter_guard_test.go`, which tests
  their uncommitted voice_employee.go C2 hunk — outside my
  ownership; daemon/** is on my DO-NOT-EDIT list). Everything else in
  daemon passes. The subset relevant to this fix —
  `TestSupervisorWiring*` +
  `TestAgentLoop_GlobalRefusalModelSurvivesClone` — passes, and was
  re-run together with my B-02 pins in one command: both packages ok.
- `make agents-check` — OK.
- gofmt clean on both owned files; pre-commit hook (20 checks)
  passed at commit; no `--no-verify`; explicit-path commit.

## Collision log (shared tree)

- loop.go edits confined to the WithResolver / NewAgentLoop
  post-option / ConfigSnapshot supervisor-closure regions. The voice
  fixer's loop.go hunks (voiceDeltaRetractIfStreamed, C1) were
  UNCOMMITTED worktree content during my edit window and got swept
  into my `git add internal/agent/loop.go` snapshot of the file —
  they are now part of commit b2ec596cc's loop.go diff, but their
  test (`internal/agent/voice_delta_killpath_test.go`) remained
  UNTRACKED (the voice fixer committed it later with its own daemon
  hunks). The hunks are complete and compile (loop.go builds green,
  full agent suite passes at the final tree with all three
  TestVoiceDeltaKillPath* tests green in 0.9s). No code conflict: my
  regions and theirs are disjoint (lines ~1710-1745, ~3715-3730,
  ~11474-11490 mine; ~3189-3255, ~7851-7920 theirs).
- registry.go: NOT edited (root fix made it unnecessary); fleet
  fixer's commit `43146f44d` landed cleanly before mine.
- supervisor_wiring_clone_test.go: not modified (no weakening; both
  pins pass unchanged).

## Files

- `internal/agent/loop.go` — modified (arming move + B-07 closure +
  swept voice-fixer C1 hunks, see collision log).
- `internal/agent/refusal_publisher_arming_test.go` — NEW (226
  lines, 5 pins).
- `.hermes/audits/2026-12-04-fix4-publisher-seam.md` — this report.
