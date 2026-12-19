# Week bughunt — 2026-12-17..19 tail (voice clone ensure + UI view restore)

Date: 2026-12-19. Branch `main`. Audit HEAD: 646437a50 (2026-12-19 00:33).
READ-ONLY. No edits, no commits, no push.

## Window and anchor

- Window: 2026-11-19 .. 2026-12-19. ~1060 commits; most plan/docs.
- Prior audit anchor: f25a46ed6 (2026-12-11), covered by
  .hermes/audits/2026-12-16-week-bughunt-A-omni-providers.md and
  -B-voicechild.md.
- Un-audited gap between anchor and HEAD: one docs-only commit
  (1a1680627, 2026-12-12). No code gap.
- Commits in scope (non-doc code): 7d955f0d1, 3e78c29f8 (voice clone
  ensure leaves 01-04), 241d241d0 (00T test gates), 794653bee
  (TUI view restore), 1d14f82af (Flutter route restore). Plus tracking
  docs 82ffad9b5 / 6e27c9e50 and planning docs 3131f8bff / bcf89ab56 /
  d6886e181 / a8c226d55 / 27f8f8c9d (docs only).

## Baseline gates (real runs, not reads)

- go build ./... exit 0 (with GOCACHE/TMPDIR on the root disk; see
  disclosure: /Volumes/tmp is 100% full, go needs a writable build dir).
- go test -count=1 ./internal/tui/ ok (39s, includes 8 restore tests).
- go test -count=1 ./internal/config/ ok (TestVoicesSchema,
  TestWAVRelativeResolve pass).
- go test -count=1 ./internal/daemon/ ok (107s).
- go test -count=1 ./internal/voicechild/ ok (116s).
- go test -count=1 ./internal/voicechild/providers/ ok (49s).
- go test -count=1 -p 2 on the five packages above: ALL ok.
- flutter test test/services/route_restore_test.dart: 13/13 pass.
- TUI restore tests: 8/8 pass.

## Findings

### F1 (LOW, NEW, real) — TUI view-persist race loses the current view
- internal/tui/view_restore.go:157-161 fires one goroutine per setView;
  persistClientKey (:61-101) is read-modify-write with no mutex. No sync
  primitive exists in the file (grep sync. = 0).
- Consequence: two rapid switches in one tick can interleave, and a
  persist started earlier can finish after a later one, so client.json5
  holds an older view than the app shows. Restart restores the older view.
- Repro model (/Volumes/tmp/race_probe10.go) reproduces the exact
  read-modify-write + rename shape: final persisted view != intended view
  in 9/15 runs with zero artificial delay.
- Existing test gap: TestTUI-PersistLastViewWaitsForView polls until the
  file matches one intended value; it does not exercise rapid concurrent
  switches, so it passes despite the race.
- Fix shape: serialize persists in App (one mutex or a single writer
  queue) around persistClientKey, or persist on the main goroutine via a
  queued cmd.

### F2 (FLAKE, pre-existing) — TestOmniPromptFrameLegacyZero under load
- Fails as "leg degraded to cascade cause=start failed" -> 0 hosted prompt
  frames, want 2, when the package runs under parallel load or -count>1.
- In isolation: 5/5 pass. At the 12-16 anchor (f25a46ed6) the full
  voicechild package ALSO fails at -count=3 with the same panic
  (child_test.go:154, 30s frame deadline). So the flake PREDATES the
  12-17..19 commits and is a test-fixture timing/leak issue, not a
  regression.
- The test file omni_leg_gate_test.go IS touched by tail commits
  (93d3be48b, b6ab43320, 514fd1b14) but the flake reproduces at the
  anchor, so those commits did not introduce it.

### F3 (FLAKE, pre-existing, infra) — parallel full-suite port exhaustion
- Full ./... at default -p intermittently fails agent/llm/services/
  comm/http/daemon/telnyx/tierpolicy/builtin. The failing set VARIES run
  to run. Every package passes alone and with -p 1.
- Cause: tests bind fixed ports (127.0.0.1:8080/8098/8099) and macOS
  ephemeral ports run out under ~98 parallel binaries. Makefile:188-193
  documents this and the proven setting is -p 2.
- At -p 2 (Makefile setting): 166 packages ok, only voicechild failed
  (F2 flake). Tail-commit packages green at -p 2 together.

## Verified clean (end-to-end from source, not just diffs)

- Clone chain: daemon resolves voice.voices[<tts_voice>] and emits
  clone_wav/clone_ref (voice_keys.go:420-422); TtsVoice is the configured
  bare id (profile.go:100,112) matching the voices keys; local lane fires
  the ensure hook before first synth and blanks the voice on failure
  (providers_wiring.go:117); omni hosted lane ensures before Connect and
  rebinds the enrolled id (omni_leg.go:203-215); only the hosted adapter
  implements NewCloneEnsurer (qwen_omni_clone.go:119).
- Ensurers: omni cache is cache-first, operator-prefixed ids zero-POST,
  records only after a successful POST, writes enrolled.json atomically
  (MkdirAll + temp + rename), 10MB cap. Local lane probes GET /v1/voices
  then one multipart POST /v1/clone/register, keyless, wav read before
  POST. Companion shim ~/meept-voice/tts_shim.py implements both routes.
- No double-ensure: lanes are separate. A hosted->cascade degrade re-fires
  the local ensure, which is the degrade path working, not a duplicate.
- Wire shapes: omni sends base64 audio inline (§10); local sends multipart
  (§C4). Intentionally different per lane.
- View restore both sides: TUI persists ui.last_view.tui atomically
  (temp+rename) and preserves sibling keys incl. flutter; restoredStartup
  reads it with an explicit-false gate; applied in NewApp (app.go:368).
  Flutter reads ui.last_view.flutter with the same gate; main.dart:93
  awaits the restore before attaching the persist listener, so the first
  frame does not overwrite it; the PATCH deep-merges nested maps
  (config/merger.go:242).
- No guard was deleted rather than moved in the traced files.

## Coverage ledger (what I did NOT verify)

- No live daemon was running, so the omni ensure path was verified by
  source + unit tests, not by a live call. A live proof needs a daemon
  with a hosted omni vendor and a voice.voices clone entry.
- The historical RED proofs (7d955f0d1 says "RED proven at
  95b1f84ad") were not re-proved; audit is at HEAD.
- The 18 non-doc commits that landed 646437a50..e2de479d9 while this
  audit ran (mission-control-foundation: goal RPC, metrics cost columns,
  task reopen, compress.saved publisher, MCP respawn, agent retry lane)
  are OUTSIDE this window and not audited here. New HEAD builds and
  ./internal/rpc ./internal/metrics ./internal/task ./internal/agent all
  pass, but that is a smoke check, not an audit.
- The uncommitted theme-variants doc edits (00:37-00:52 today) are active
  work from another session (box runs ~55 hermes processes). Docs-only,
  no code. Left alone.

## Disposition

- F1: real, low severity, small fix. Not applied (report-only).
- F2: pre-existing flake, not a regression. Fix is a test-fixture timeout
  bump or a fake-connect retry; not applied.
- F3: test-infra parallelism, documented in Makefile. Not a code issue.

## Recommended next steps

1. Fix F1: serialize TUI view persists (one mutex in App around
   persistClientKey, or a single-writer queue). Low risk, small diff.
2. Fix F2: raise testPollDeadline (30s, child_test.go:769) or add a
   retry to the fake omni connect. Pre-existing, unrelated to this window.
3. Run full ./... with -p 2 (the Makefile setting) in CI to avoid F3.
4. If a live omni proof is wanted: start a daemon with a hosted omni
   vendor plus voice.voices clone and place one call.## Addendum 2026-12-19 (after repo advanced to e2de479d9)

- Repo advanced 646437a50 -> e2de479d9 while this audit ran: 18 non-doc
  commits (mission-control-foundation: goal RPC, metrics cost columns,
  task reopen, compress.saved publisher, MCP respawn, agent retry lane,
  llm error_record/usage threads). All ancestors of the new HEAD. New
  HEAD builds; ./internal/rpc ./internal/metrics ./internal/task
  ./internal/agent pass; e2e mission-goals/mission-cost/mission-wiring/
  mission-reopen pass under plain -tags e2e. OUTSIDE the 12-17..19 window,
  not audited here (smoke checks only).
- Full -p 2 runs: run A 166 ok + llm 11 teardown/runtime-manager tests
  fail. run B 145 ok + llm TestClientChat_Bare429Exhaustion... fails.
  The llm failing test VARIES between runs. Root cause: parallel-load
  collateral, not a defect. llm passes alone (count=1, count=2) and passes
  at -p 2 alongside ./internal/daemon and ./internal/voicechild (all ok).
  The failing llm tests spawn runtime processes / bind ports and collide
  under the full suite's ~98 parallel binaries. Same class as the fixed
  port flakes and the 30s frame-deadline panic.
- telnyx/transport/acp/cluster/services from earlier default -p runs:
  same load class; each passes alone and at -p 2.
- 12-17..19 tail findings stand: F1 TUI persist race (real, LOW, 9/15
  repro), F2 OmniPromptFrameLegacyZero flake (pre-existing, reproduces at
  12-16 anchor), F3 parallel-load port exhaustion (Makefile-documented).
## Final full-suite stability (4 runs, -p 2, current HEAD e2de479d9)

- Run A: 166 ok, internal/llm fails 11 teardown/runtime-manager tests.
- Run B: 145 ok (aborted), internal/llm TestClientChat_Bare429Exhaustion fails.
- Run C: 139 ok, internal/daemon TestWorkingTierFlushDeliversToEpisodic fails.
- Run D: 166 ok, internal/voicechild TestOmniRetention fails.
- The failing package+test VARIES every run. Each of those packages passes
  alone (count=1) and voicechild passes count=1 but fails count=3 with the
  leaked-goroutine 30s panic (child_test.go:154). Conclusion: parallel-load
  collateral and a pre-existing in-package flake. No stable code defect in
  the full suite. The 12-17..19 tail commits are green in isolation and in
  the -p 2 package matrix (tui/config/daemon/voicechild/providers all ok).

## Definitive flake classification (all background results reconciled)

- Four full -p 2 ./... runs at HEAD e2de479d9, 166 packages each:
  A: llm 11 teardown/runtime-manager tests. B: llm TestClientChat_Bare429.
  C: daemon TestWorkingTierFlushDeliversToEpisodic + llm 429. D: voicechild
  TestOmniRetention. The failing package+test varies every run.
- llm full package alone at -p 2 = ok. llm+daemon+voicechild+tools/builtin
  at -p 2 = all ok. The llm failures need the full suite's ~98 parallel
  binaries, not a 4-package load. The 429 tests pass alone count=3 and
  pass in the 4-package parallel run.
- voicechild count=1 ok, count=3 fails with the leaked-goroutine 30s panic
  (child_test.go:154); pre-existing, reproduces at the 12-16 anchor.
- Conclusion: full-suite single-package failures are parallel-load
  collateral at scale (process spawn + fixed ports + 30s test deadlines
  under ~98 binaries). No stable code defect. Tail commits (12-17..19)
  are green in isolation and in the -p 2 package matrix.

- HEAD advanced again to f4c5f5af2 (docs-only plan ledger, #261/#262).
  No code since e2de479d9. Tail packages (voicechild/tui/config) re-verified
  green at f4c5f5af2. Build exit 0. The audit's 12-17..19 findings stand.

## Subagent cross-check (deleg_0ea58ca4 task-1, 2026-12-19)

Task-1 (voice leg after anchor) completed independently; task-0 (12-17..19
clone/view-restore) died on context limit after 4006 calls — its report
is void, I re-audited that window directly (see findings above).

Cross-check of task-1's findings against source:
- N1 (omni re-arm unguarded, omni_leg.go:923-926): CONFIRMED.
  omniActivePipe (omni_leg.go:866-926) installs a new stream whenever
  omniStream==nil with no interrupted/dropQueued check, and the install
  site resets dropQueued/interrupted unconditionally. omniCloseStream sets
  omniStream=nil (omni_leg.go:1141). So a vendor chunk between
  omniInterrupted (omni_leg.go:1194) and the daemon clear re-installs and
  un-latches the barge-in. The pin (omni_leg_gate_test.go:2119-2130)
  sequences clear BEFORE the next burst, so it cannot catch the
  interleaving. HIGH stands.
- N2 (qwen tool pairing, qwen.go:471-560): DOWNGRADED MEDIUM->LOW/INFO.
  The daemon's tool_response carries NO tool call id (internal/voice/
  talkloop.go:2249 sends only ccid + text), and the child pops the FIFO
  head (qwen.go RespondToolResult). BUT the talk loop Run (talkloop.go
  :1681) is a SINGLE sequential consumer: each EventToolCall runs
  ToolExec then Send inline, no goroutine. So tools are answered in
  arrival order and FIFO pairing holds for the sequential case. N2 would
  only matter if the daemon parallelized tool execution or duplicated a
  tool_response — neither happens today. Edge case, not a current defect.
- N3 (per-call fallback timers, qwen.go:168-190): bounded by concurrent
  in-flight calls, stopped on Close/reconnect. INFO, no action.
- N4 (845e4e722 recorder doc nit + inherited B2 sawtooth): the recorder
  comment is stale (player fades the same slice after the file write) but
  benign; memory safety clean (all callers pass fresh slices). B2 is PRIOR
  and inherited, not new.
- (b) No byte-exact frame altered by 578005c78/182930f93. CONFIRMED.
- (c) No guard deleted in b6ab43320 (test-only) / b3d5b7f4c (moves only).
  CONFIRMED.
- (d) Keys wire preset byte-identity holds; TestKeysWireEmptyByteIdentical
  passes; no e2e sets voice.voices. CONFIRMED.
- TUI view-restore: no overlap with the b3d5b7f4c renderStatusBar hunk.
  CONFIRMED.

Net: N1 HIGH stands (open, needs a barge-in stamp). N2 downgraded to
LOW/INFO edge case. Everything else clean. This matches my direct audit.

## N1 pin-gap confirmation (2026-12-19)

TestOmniBargeInLatchRearmsOnNextStream (omni_leg_gate_test.go:2096) sequences:
pushInterrupted -> sendRaw(clear) -> wait dropQueued -> pushAudio.
pushAudio lands AFTER clear is acked, so the interleaving (audio between
omniInterrupted and the daemon clear) is never exercised. It is the only
pushInterrupted test site (2120). The code path at omni_leg.go:866-926
installs and un-latches on any chunk with omniStream==nil. So N1 is live
AND unpinned. Fix: (1) stamp the barge-in (lastBargeInAt) and gate the
reset; (2) add a pin that pushes audio between pushInterrupted and clear.

## Disposition 2026-12-19 (N1 + F1 fix wave, commit b173eab83)

N1 (omni barge-in ghost tail) — FIXED.
- Root shape: a vendor EventInterrupted latches `interrupted` and retires the
  stream via omniCloseStream, but the daemon `clear` (which sets `dropQueued`
  and bumps playGen) has not landed yet. A vendor chunk in that gap hit
  omniActivePipe with omniStream==nil, installed a stream, and reset the
  latch, so the interrupted turn's tail played on .out.
- Fix: hold (close the pipe, return the closed writer) while
  `interrupted && !dropQueued`. The daemon sends EventClear on every
  interrupt (internal/voice/talkloop.go handleInterrupt / HandleBargeIn), so
  the hold is bounded by IPC latency. Once `dropQueued` lands, the existing
  install re-arm resumes exactly as before (no design change).
- Pin: TestOmniBargeInInterleavedAudioHeldUntilClear. RED with the hold
  disabled (the interleaved chunk reaches .out), GREEN with it.
- TestOmniGapWatcherOwnsItsStream updated to send the production clear before
  stream B (interrupt -> clear -> next answer). The stale-watcher property is
  unchanged; the old sequence (bare chunk after interrupt, no clear) is the
  exact shape the fix now rejects, so keeping it would have tested a bug.

F1 (TUI view-persist race) — FIXED.
- Root shape: setView spawned one read-modify-write goroutine per switch with
  no lock. A slow earlier write could land after a newer one; client.json5
  then held an older view than the app shows.
- Fix: coalesced persist under one mutex (viewPersistMu / viewPersistWant /
  viewPersistLast / viewPersistOK). A writer that started on an older view
  loops and lands the newest before releasing the lock; the key handler never
  blocks on I/O.
- Pin: TestTUIRapidViewSwitchesPersistLastView. 3/100 failing runs with the
  unserialized writer, 0/100 with the fix.

Rejected approach (recorded so it is not repeated): re-arming the omni latch
only on omniTurnStart, with a discarding writer and a changed omniActivePipe
signature. It required a TurnStart that production does not guarantee before
the next answer, so it reintroduced the deafness wedge; it also edited two
existing pins to inject a TurnStart (masking the regression). Reverted before
commit.

Gates: go build ./... ; go vet internal/voicechild internal/tui ;
go test -count=1 internal/voicechild (118s) internal/tui (40s)
internal/daemon (108s) ; gofmt clean on the six touched files.
