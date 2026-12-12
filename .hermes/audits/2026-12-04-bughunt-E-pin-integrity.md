# SCOPE E — Pin-Integrity Audit (bughunt 2026-12-04)

- Repo: /Users/caimlas/git/meept (branch main)
- Wave range: `6cf106c7b..HEAD`; **HEAD read = b67ab87eb0d5b1fd69ca5c0f292218aeccf772e6**
  (the task named fb83d990b; two newer commits — b67ab87eb docs regen and its parent wave —
  landed during the audit. All findings re-verified at b67ab87eb. The sibling-dirty hunks
  `config/meept.json5`, `internal/config/schema.go` are excluded per instructions.)
- Method: every commit message in the range read in full (110 commits, no merges included
  in the message census as 110 non-merge count; grep-filtered pin/gate/test claims traced
  to tree artifacts at HEAD). Every named pin symbol grepped at HEAD; suspicious pins read
  in full; a sample of pins/gates actually EXECUTED at HEAD (results quoted below).

## Summary

Pin integrity over the wave is strong: the three RED-by-design gate commits landed and
every one of their tags was lifted by its implementation wave (verified by pickaxe), all
gate tests are in-tree, untagged, compiling, and green at HEAD. Manifest registration is
correct for both new suites. One tagged test was orphaned by its own tag and is
unreachable by any gate; three LOW-grade items noted.

**Findings: 0 HIGH, 1 MED, 3 LOW.**

---

## Findings

### E-1 — MED — `internal/agent/supervisor_prompt_probe_test.go:1` — byte-fidelity probe permanently tagged out of every build (dead gate + commit-message drift)

Evidence (line 1, unchanged since cfaed55d3):
```go
//go:build supervisor_pending
```
Mechanism: cfaed55d3 ("supervisor judge lane … prompt VERBATIM from
docs/research/refusal-judge-contract.md §1 (byte-fidelity probe, fence-match fixed)")
added the two-test probe (`TestSupervisorPromptByteFidelity`,
`TestSupervisorPromptSubstitutions`) under the transient `supervisor_pending` RED-by-design
tag and no commit ever lifted it (`git log --all -S "supervisor_pending" -- <file>` shows
only add + the doubles-file comment). Nothing compiles it: grep over `Makefile`,
`.github/`, `scripts/`, `.githooks/`, `e2e/manifest.json`, and the plan tree finds zero
references to the tag; it is not the `e2e` tag, so `make e2e-fast` (Makefile:1799,
`go test -tags e2e ./e2e/...`) never builds it. The plan table does NOT name the probe
(01-supervisor-core/00T-gate-tests.md T7 names `TestSupervisorPrompt`, which lives in the
untagged gate file) — so this is not the HIGH "plan table marks an unreachable gate" shape,
but the commit message presents the probe as landed protection while it is dead code that
runs only if a human remembers the tag. Drift protection actually shipped is the weaker
`TestSupervisorPrompt` (supervisor_gate_test.go:446: asserts the five category strings +
both substitutions, not byte-fidelity against the research doc). Verified live: the probe
compiles and PASSES under its tag at HEAD (`go test -tags supervisor_pending -run
'TestSupervisorPromptByteFidelity|TestSupervisorPromptSubstitutions' ./internal/agent/` →
ok 0.870s) — it is salvageable by a one-line tag deletion, not broken.

### E-2 — LOW — `e2e/manifest.json:1037-1038` — refusal-supervisor suite path_map covers only half its import surface

Evidence: path_map keys selecting `refusal-supervisor` are exactly
`internal/agent/` and `e2e/suites/refusal-supervisor`; the suite's test files also import
`internal/config` (suite_test.go:40, s9_wiring_test.go:36), `internal/llm`
(suite_test.go:41), `internal/bus`, `pkg/security` — none of `internal/config/`,
`internal/llm/`, `internal/bus/`, `pkg/security/` list the suite. Mechanism: the
reachability gate (`TestEverySuiteIsReachableFromSomePath`, manifest_completeness_test.go:156)
only requires ≥1 key, so the suite is registered and visible (task-3 check PASSES —
suite key + path_map key + 9 scenario rows all present, `make e2e-affected-area
AREA=refusal-supervisor` works); but under `scripts/e2e-affected.sh` direct/`full` scope,
a config-schema or judge-resolver change selects the refusal suites via the older
`refusal` key path, NOT via refusal-supervisor — the suite most sensitive to a
`RefusalSupervisorConfig` default flip is not selected by a config change. Informational
coverage gap, not a registration defect.

### E-3 — LOW — `internal/agent/prompt_section_telemetry_pins_test.go:145,152` — the "red proof" pin contains a duplicated dead condition and never runs the emitter against the bypassed state

Evidence:
```go
if unrecorded == 0 {
    t.Fatal("red proof inconclusive: no non-empty sections to bypass")
}
…
if unrecorded == 0 {
    t.Fatal("red proof inconclusive: bypassed state recorded rows — …")
}
```
Mechanism: `TestPromptSectionTelemetryRedProof` builds the bypassed state WITHOUT calling
`recordPromptSections`, then re-derives `unrecorded > 0` from its own construction — the
second guard (line 152) is the identical condition to line 145 and is unreachable-as-fatal;
the test structurally cannot fail while its own fixture holds, i.e. the in-test "red proof"
is self-referential rather than a live emitter-vs-bypass comparison. Vacuity class:
weaker than claimed. Mitigation: the real emission path IS covered by a separate live test
(`TestPromptSectionTelemetry`, prompt_ambient_context_test.go:160 — drives the real
`buildSystemPromptWithContextAndSkills` and asserts one non-zero row per section), which
IS non-vacuous (bypassing the emission call makes it fail: zero rows). Net effect is
 LOW: one redundant guard, not a missing pin.

### E-4 — LOW (informational, task 4) — e2e voice fixtures carry shipped config defaults left unset; a future default flip breaks them the same way a719d6ead fixed

Evidence: a719d6ead pinned `"greeting": ""` ONLY in
`e2e/suites/voice_opening/compose_render_test.go:71`. Unpinned shipped-default reliance
found at HEAD:
- `e2e/suites/voice_opening/testdata/legacy_keys_golden.json:1` — golden pins
  `turn_confirm_ms: 900`, `caller_hot_ms: 300`, and the full `exempt_phrases` list,
  all shipped defaults (schema.go:5479, 5490s); a default flip fails the golden the same
  way the greeting flip failed compose_render.
- `bootOpeningStack` fixtures that never set a greeting (`absent_legacy_test.go:35` with
  `extras=nil`, `branch_test.go:42`, `gate_order_test.go:96`, `prewarm_test.go:44`) —
  a greeting default change renders an extra say into their frame streams; branch_test
  tolerates it ("plain greeting says … are legal and not counted"), the others were saved
  only by not counting says exactly.
- `[voice].filler` default ("Hold on, let me check.", schema.go:5456) and the frozen
  farewell pool (schema.go:5476) are unset in the opening-stack fixtures (voice-lifecycle
  and friends set `"filler"` explicitly at fake_telnyx_test.go:179; voice_clips sets both).
- `context_warm` sets `turn_confirm_ms` explicitly (900) — same golden-fragility class.
List is informational; the mechanism (config-defaults-level change silently re-arming
fixture behavior) is exactly the a719d6ead incident shape.

### Checked, NO finding (explicitly verified)

- **t.Parallel + package-global overrides**: of the 48 test files ADDED in the wave, zero
  combine `t.Parallel()` with `t.Setenv`/`slog.SetDefault`/global setters (grep across the
  added-file list: NONE). The `slog.SetDefault` swap helpers that exist
  (tts_conn_hygiene_test.go:28 `captureDefaultSlog`, haru_engine_test.go:488,
  gemini_gate_test.go:486) are t.Cleanup-guarded and serial.
- **Shared-log-sink races**: no new test file contains a bare `bytes.Buffer` slog sink
  (grep over the 48 added files: zero hits). The package's capture helper
  (`internal/voicechild/logcapture_test.go:11 captureLogger`) is mutex-guarded and is what
  the new pins use (`TestSttDeafFrameOnPermanentFailure` now waits on
  `logger.contains(...)` — the 31aca0bc3 fix is in-tree at haru_said_sttdeaf_test.go:131).
  `internal/voice` uses `recordSink` (talkloop_test.go:23, mutex-guarded) and `syncBuffer`
  (link_test.go:1047); talkloop_stream_test.go re-captures `frames.says()` after the waits
  (the 7e6da2229/f54eac178 fix, lines 148-157).
- **Nil-logger panics on bare struct literals**: the new pins construct loops through
  `NewAgentLoop`/`NewComponents` and read via the nil-safe accessors
  (`SupervisorArmedConfig` → `supervisorConfig()` nil-returns, supervisor_judge.go:134-141;
  `PublishRefusalEvent` nil-publisher returns false, supervisor_judge.go:160-168;
  `SetRefusalSupervisorConfig` lazily allocates the slot, supervisor_judge.go:73-80). No
  bare-struct construction of logger-carrying types found in the new files.
- **fb83d990b's "panic-recovery pin is red until they land"** — the hunks and pin both
  landed in that commit; `TestPromptSectionTelemetryRecorderPanicRecovered` passes at HEAD
  (executed: ok).

---

## Task table: commit -> claimed pin -> in-tree? -> non-vacuous? -> reachable?

RED-by-design gates (task 2):

| Commit | Claimed pin | In-tree @HEAD? | Non-vacuous? | Reachable? |
|---|---|---|---|---|
| 21e8059c7 | supervisor_gate_test.go (T1/T3-T7, `supervisor_pending`) + config gate (T2) | YES — both files untagged at HEAD (tag lifted by cfaed55d3/2d2bc9651, verified via `git log -S`) | YES — e.g. TestSupervisorInert asserts byte-identical reply + judge-call COUNT == 0 + cumulative chatter == 2 (supervisor_gate_test.go:141-181) | YES — untagged, compiled by every `go test`; executed at HEAD: agent/config/tui/cmd all `ok` |
| de9bcf49f | supervisor_policy_gate_test.go (T1-T7, `supervisor_policy_pending`) | YES — tag lifted by 94104d398 | YES — T3/T6 rows assert wire-model sequences + budget +1/epoch +1 total | YES — untagged; executed: `go test -run TestSupervisor ./internal/agent/` ok |
| bd30b1acb | fleet/doctor/TUI/Dart gates (`supervisor_fleet_pending` ×3 + Dart) | YES — tags lifted by ea1f38f37 (doctor), 90acdf996 (TUI), e91e805c0 (fleet); Dart gate superseded by shipped supervisor_status.dart + mirror tests | YES — T1 asserts 3-tier precedence incl. nil-spec guard | YES — untagged; executed: TestSupervisorFleetPrecedence/TestSupervisorResultCheck/TestSupervisorStatus/TestDoctorSupervisor all `ok` |
| cfaed55d3 | byte-fidelity probe (`supervisor_pending`) | YES but **tag never lifted** | Untestable in default build (passes under its tag — executed) | **NO — nothing compiles this tag** → finding E-1 |

Manifest registration (task 3):

| Commit | Claimed pin | In-tree? | Non-vacuous? | Reachable? |
|---|---|---|---|---|
| fea0e5b2b | refusal-supervisor S1-S8 | YES — suite_test.go S01-S08 + 3 S08 variants; executed `go test -tags e2e ./e2e/suites/refusal-supervisor/` → ok 1.544s | YES — S6 asserts judge-call COUNT == 0, S2 asserts exact C-RS5 suffix bytes | YES — `//go:build e2e` compiled by `make e2e-fast` (Makefile:1799) and CI e2e-fast job (ci.yml:314) |
| 7a9cb520a | manifest row S1-S8 + path_map | YES — suites[] entry + 9 scenario rows (incl. S9) + path_map keys (manifest.json:1037-38, 1990-2005); manifest gate executed: ok | n/a (registration) | YES — TestEverySuiteIsReachableFromSomePath green; but partial import coverage → E-2 |
| 09926c2e6 | usability-gates suite (4 scenarios) + path_map | YES — suite + 4 scenarios + keys (`internal/agent/`, `internal/plan/`, `internal/daemon/components.go`, own dir); manifest gate ok | YES — e.g. strict session_messages Fatal at usability_gates_test.go:380 (ed3a3d726), executed: TestPlannerInterviewGate ok 19s | YES — compiled by make e2e-fast |
| 4a3b87aab/d05cbba33 | merge resolution kept both suites | Verified: 128 suites, both present, manifest tests green | n/a | YES |

Other pin-claiming commits (representative; full list in §count):

| Commit | Claimed pin | In-tree? | Non-vacuous? |
|---|---|---|---|
| 51f9d9e7c | wiring pins a/a-off/b/b-nil | YES — supervisor_wiring_test.go; executed ok | YES — pin (a) fails on nil slot if wiring removed; (b) publishes onto a real bus subscription and checks payload keys |
| 28d2edfe8 | TestSupervisorConfigSurvivesClone | YES; executed ok | YES — armed-clone inherits LOADED block verbatim + unarmed twin stays nil |
| ed3a3d726 | strict session_messages pin | YES (usability_gates_test.go:380 hard Fatalf, fallback branch deleted); executed ok | YES |
| f2d6b50af | O4 sweep-isolation pins ×3 | YES — runtime_manager_isolation_test.go:39 + runtime_sweep_env_isolation_test.go | YES — real nohup ppid==1 fixture, real process-table sweep |
| 8de3a36f8 / e35175eaf / fec4d53a7 | rumble dial pins | YES — stt_rumble_test.go:281/339/404/477 + stt_rumble_dialhang_test.go | YES — each asserts dial count/first-chunk timing/out-close, red-proven via -overlay per commit |
| a719d6ead | compose-render greeting pin | YES (":71"); executed TestOpeningComposeRender → ok 20.6s | YES |
| 7663e9006 / 059f49dd6 | recency pins | YES — names drifted: commit says `RecencyWriteFormatPinned` etc., tree has `TestSQLiteStore_RecencyWriteFormatPinned` (store_sqlite_test.go:2123) and `TestSQLiteThreadStore_*` (thread_store_recency_test.go:46,128) — present, name drift only | YES — same-second ordering + padding backfill through real stores |
| #224/#198 Nano-pad series (c466cff99, 87727dbcb, 789e9ab0b, 2e9f3b9c6, 5473d06c3, 33ffba465, e8f9c7453, 02962dfcb) | fixed-width writer + padding pins | ALL YES — *_nano_pad_pin_test.go / decision_log_nano_pad_pin_test.go found per store; sms/nano_pad_pin_test.go + project/nano_pad_pin_test.go present for 02962dfcb | YES — each seeds raw old-writer rows, reopens, asserts order repaired + byte-stable second reopen (read; per-commit red-proof runs quoted in messages) |
| bab37202a | greeting collision pins | YES — voice_greeting_215_test.go:25,51 | YES — non-empty + vocabulary-scan guard explicitly anti-vacuous (line 30-32) |
| 799595002 | TestProjectsFenceKnobRemoved_Issue195 | YES — config_test.go:476 | YES |
| 12015a2da | hire goal-loop pins ×4 | YES — hire_goalloop_pin_test.go:45,104,136,164 | YES |
| 531410ad2 | interview sink pins ×3 | YES — planner_interview_sink_wiring_test.go | YES |
| c8318c34a | OTLP strict pins ×2 | YES — bughunt_1126_otlp_parent_pin_test.go | YES — decodes the exported OTLP protobuf, asserts parent_span_id equality |
| 618ec74c7 / d690459d6 / 04f7c59c1 / 7cb64b76a / b8ac041a8 / b57201308 / 566102558 | relay/L2/attribution/typed-nil/blame pins | YES — issue223_notification_relay_test.go, bughunt_1126_relay_errortyping_test.go, token_cache_l2_metadata_test.go, bughunt_1126_cachehit_deepcopy_test.go, runtime_manager_216_{orfold,attribution_internal}_test.go, bughunt_1126_lowbatch_test.go (comm/http+slack), bughunt_1126_blame_join_race_test.go:169 | YES per file reads (consequence assertions, not error-only) |
| d865307a2 | telemetry pins + red proof | YES | Partially — E-3 |
| fb83d990b / aaef02f6f | TUI cmd-discard grep pin | YES — chat_update_cmd_discard_pin_test.go; executed ok | YES — source re-read, blind-detector guard, marker-with-reason rule |

## Task 6 — pin-claim count vs tree (delta)

- Commit messages read: all 110 non-merge commits in `6cf106c7b..b67ab87eb`.
- Commits making explicit pin/gate/test claims: **56**.
- Distinct pin/test claims enumerated from those messages: **~95**.
- Verified present in tree at HEAD: **92 of 95** (68/70 name-checked symbols grep-verified;
  the remainder are file-level pins verified by file+content read).
- Delta: **~3, all name-drift or honestly declared, zero missing**:
  1. `RecencyWriteFormatPinned`/`RecencySubSecondListOrder`/`RecencyCrossFormatOrdering`
     (7663e9006) exist with the `TestSQLiteStore_` prefix — name drift, present.
  2. 02962dfcb's "PART 2 (config-key census gate) deliberately NOT built" is declared
     non-shipped in the message itself — honest negative.
  3. One in-test "red proof" (E-3) is self-referential — present but weaker than claimed.

## Verification runs executed at HEAD (b67ab87eb)

- `go vet ./internal/agent/` clean; `go vet -tags supervisor_pending ./internal/agent/` clean.
- `go test -run TestSupervisor* ./internal/agent/ ./internal/config/ ./internal/tui/ ./cmd/meept/` — all ok.
- `go test -run TestSupervisorWiring ./internal/daemon/` ok; `-run
  'TestSupervisorConfigSurvivesClone|TestRegistryFeedsSupervisorConfig' ./internal/agent/` ok.
- `go test -tags e2e ./e2e/suites/refusal-supervisor/` ok 1.544s;
  `./e2e/suites/usability-gates/ -run TestPlannerInterviewGate` ok 19s;
  `./e2e/suites/manifest/` ok; `./e2e/suites/voice_opening/ -run TestOpeningComposeRender` ok 20.6s.
- `go test -run 'TestPromptSectionTelemetry' ./internal/agent/` ok;
  `-run TestAppGoChatUpdateDiscardsAreExplicit ./internal/tui/` ok.

## Files read (primary evidence)

internal/agent/supervisor_gate_test.go, supervisor_policy_gate_test.go,
supervisor_fleet_gate_test.go, supervisor_gate_doubles_test.go (tag comment),
supervisor_prompt_probe_test.go, supervisor_wiring_clone_test.go,
prompt_section_telemetry_pins_test.go, prompt_ambient_context_test.go (pin half),
voice_delta_midstream_test.go, loop.go (wiring/clone seam), supervisor_judge.go,
chat_update_cmd_discard_pin_test.go; internal/daemon/supervisor_wiring_test.go,
planner_interview_sink_wiring_test.go, bughunt_1126_otlp_parent_pin_test.go,
components.go (grep), AGENTS.md; internal/config/supervisor_gate_test.go,
voice_greeting_215_test.go, config_test.go:476-506, schema.go (voice defaults block);
internal/tui/supervisor_gate_test.go; cmd/meept/supervisor_doctor_gate_test.go;
internal/voice/talkloop_stream_test.go, talkloop_test.go (recordSink), clientaudio_test.go
(grep), answer_class_gate_test.go/talkloop_opening_gate_test.go (grep),
AGENTS.md; internal/voicechild/logcapture_test.go, haru_said_sttdeaf_test.go,
providers/{stt_rumble_test.go, stt_rumble_dialhang_test.go, tts_conn_hygiene_test.go,
haru_engine_test.go (grep)}; internal/session/store_sqlite_test.go (grep),
thread_store_recency_test.go, AGENTS.md; internal/employee/hire_goalloop_pin_test.go;
internal/llm/runtime_manager_isolation_test.go (head), AGENTS.md;
e2e/manifest.json (parsed: path_map, suites, scenarios), e2e/suites/refusal-supervisor/*
(3 files), e2e/suites/usability-gates/usability_gates_test.go (grep + head),
e2e/suites/manifest/manifest_completeness_test.go (reachability gate),
e2e/suites/voice_opening/{compose_render_test.go, absent_legacy_test.go, helpers_test.go
(bootOpeningStack), branch_test.go (grep)}, scripts/e2e-affected.sh, Makefile (e2e targets),
.github/workflows/ci.yml (grep), docs/plans/20261202-refusal-supervisor/00T-gate-tests.md
(×3 branches, grep/head), docs/research/refusal-judge-contract.md (existence);
full `git log --format=…%b` bodies for all 110 commits.

## Commits checked

110 non-merge commits in `6cf106c7b..b67ab87eb` (all message bodies); 56 traced claim-by-claim;
pickaxe verification (`git log -S`) on all three gate-tag lifetimes and the probe tag.

## What was NOT read

- The Dart gate file's current content (`ui/flutter_ui/test/supervisor_gate_test.dart` was
  read only via `git show bd30b1acb`; its post-lift state at HEAD was not opened — the
  Dart mirror tests were verified by file existence
  (ui/flutter_ui/lib/features/agents/supervisor_status.dart) and commit messages only).
- The ~54 non-pin-claiming commits in the range only at message level (bodies read; their
  diffs not opened): docs/plans/generation commits, docs(generated) refreshes, CI timeout
  bump, merge commits' resolution contents beyond manifest.
- Full bodies of the #224/#198 Nano-pad pin tests (one per store read in summary via
  commit quotes + symbol grep; only the audit/security one read beyond grep).
- No test execution of the full e2e-fast tier, -race across the new packages, or the Dart
  tests (single-pin spot executions only, listed above).
- Sibling-dirty working-tree hunks (config/meept.json5, internal/config/schema.go) —
  excluded per instructions; all tree greps/pins were verified against the committed state
  via git-object reads where the dirty flag could matter (schema.go defaults read via
  `sed` on the working file — its dirty hunk is the known WIP; the voice-defaults block
  quoted above matches the committed state per f54eac178's clean-regen note; flagging for
  the orchestrator in case the WIP schema flip touches `[voice]` defaults).
