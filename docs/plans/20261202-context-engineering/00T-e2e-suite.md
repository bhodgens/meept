# 00T Root Gate — Context Engineering e2e Suite (Tests Only)

> **DISPATCH INSTRUCTION:** Write TESTS ONLY — no implementation files, no
> production code changes. Tests must fail RED for missing-implementation
> reasons (compile errors on named new symbols are acceptable and expected;
> list them in the RED report). Do NOT commit. Do NOT run git commit or
> git add. Do NOT use read_file on existing source files — explore with
> search_files or terminal cat. After writing a file, do NOT read it back.
> Report the RED list so the orchestrator can validate coverage against the
> root Test Gate matrix (F1-F21).

## Meta

- **Parent:** master.md
- **Depends on:** none (dispatch FIRST, alone)
- **Estimated Context:** 80K
- **Budget:** wall 25m | calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** 0 (alone)

## Goal

Author the hermetic e2e suite that pins all 21 root Test Gate rows before
any implementation dispatches. The suite is the cross-branch agreement
check: contract shapes (C1-C10) are pinned HERE, byte-for-byte, so parallel
branches cannot drift.

## Context

Repo policy (root AGENTS.md): all new feature tests live in the hermetic
e2e tier; no new unit test files for new features. Suite idiom: copy the
harness shapes from `e2e/suites/context_warm/` (real scratch daemon +
FakeLLM) and `e2e/suites/sovereign-parity/` (flag-off byte-identical
controls). FakeLLM records request bodies (`e2e/harness/fakellm.go:516`,
`Requests() []map[string]any`) — byte-stability and payload-field
assertions read recorded bodies, never logs.

Suite layout:

```
e2e/suites/context-engineering/
  suite_test.go        // //go:build e2e; TestMain + daemon/FakeLLM rig
  telemetry_test.go    // F1, F2   (needs C1 Store helpers + client parse)
  append_only_test.go  // F3-F5    (needs C2 option + C3 snapshot)
  masking_test.go      // F6, F7   (needs C4 policy + wiring)
  digest_test.go       // F8       (needs 03-03)
  prefix_test.go       // F9-F12   (needs C5/C6 + 04-04 persistence)
  selection_test.go    // F13-F15  (needs C8)
  ring_test.go         // F16      (needs C7 WorkingMaxTokens)
  kv_tier_test.go      // F17, F18 (needs C9 + fake llama /slots + Warm)
  akv_test.go          // F19      (needs C10)
  flagoff_test.go      // F20      (needs nothing to be RED — asserts
                       //  CURRENT behavior stays byte-identical; this
                       //  file may pass GREEN at gate time and that is
                       //  correct: flag-off controls pin the baseline)
```

## Verified Anchors

- `e2e/manifest.json` — 277 path_map keys; `internal/llm/` maps to
  [daemon-lifecycle, runtime-guards, continuity-regressions,
  session-affinity, session-teardown, dynamic-tools, llm-hop-tracing,
  llm-serving-tiers, context_warm, sovereign-parity] (10 entries at
  authoring — verify count at dispatch, never remove);
  `internal/metrics/` maps to
  [daemon-lifecycle, llm-hop-tracing, llm-serving-tiers, dispatch-trace,
  model-rating]; suites entries carry at minimum
  {"name","dir","status"} plus "diff", "scenarios", "note" (copy one
  real entry's full field set when appending — e.g. memory-defaults).
  ADD `"context-engineering"` suite entry + APPEND to the three path_map
  lists (internal/agent/, internal/llm/, internal/metrics/). Never
  remove existing entries. Manifest edits are part of THIS leaf (wave-0
  rule: later leaves' packages must already be mapped).
- `e2e/harness/fakellm.go:106` — FakeLLM; `:516` Requests(); scripted
  responses incl. HTTPStatusResponse (:220) for the AKV 400 probe.
- `internal/llm/models.go:168-175` — TokenUsage{PromptTokens,
  CompletionTokens, TotalTokens, CachedTokens, ReasoningTokens,
  CacheCreationTokens}.
- `internal/llm/models.go:675` — prompt_tokens_details.cached_tokens wire
  shape (the AKV probe checks this echo region).
- `internal/metrics/store.go:271-273` — llm_calls columns tokens_cached,
  cache_creation_tokens; `:901` RecordLLMCall; `:859` LLMCallRecord.
- `internal/agent/topics.go:14` — TopicTurnTerminal typed topic.
- `internal/llm/warm.go:146` — Client.Warm signature.
- `internal/llm/teardown.go:50` — llamaServerEraseRoute "/slots/0?action=erase".

## Interface Contract (exposes to siblings)

The RED list IS the deliverable. Implementation leaves make it GREEN
without editing this leaf. Contract text to copy verbatim into test-file
headers: C1-C10 from master.md.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Suite dir + TestMain rig (scratch MEEPT_HOME, FakeLLM upstream, short paths per context_warm idiom) | Create: e2e/suites/context-engineering/suite_test.go | `go vet -tags e2e ./e2e/suites/context-engineering/` | package exists but references undefined impl symbols | compiles under e2e tag, RED set enumerated |
| T2 | Telemetry tests F1-F2: scripted TokenUsage with cached_tokens -> assert llm_calls row fields; C1 SessionCacheStats/DetectCacheBreak on seeded metrics.db | Create: telemetry_test.go | `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestSessionCacheStats|TestDetectCacheBreak|TestTelemetryTokensRecorded` | Store.SessionCacheStats/DetectCacheBreak undefined | GREEN |
| T3 | Append-only tests F3-F5: 10-iteration tool turn; assert request bodies 2..N share byte-identical prefix with request 1's prefix + only appended messages; frozen-prompt bypass; transform lane fires once | Create: append_only_test.go | `-run TestTurnPrefixByteStable|TestFirewallFrozenBypass|TestOverflowFallbackRerender|TestLanesFrozenAfterIteration1` | WithFrozenPrompt undefined | GREEN |
| T4 | Masking tests F6-F7: 20-observation turn; assert mask event at step 16 (K=8,K'=16) as one batch; config for THIS scenario: cache_price_ratio=0.5 (default 0.1 cannot pass break-even — C4 note; B<=S makes the rule unsatisfiable at default R<=9); placeholder shape `<<<masked: N tokens>>>` (exact casing; T4's test names TestMaskedPlaceholderShape); second turn at cache_price_ratio 0.03 asserts NO mask (break-even fail) | Create: masking_test.go | `-run TestBatchedMaskingCadence|TestMaskedPlaceholderShape|TestBreakEvenRefusesAtLowC` | MaskingPolicyConfig undefined | GREEN |
| T5 | Digest tests F8: >threshold tool output stored to spill, rendered digest + recall pointer in conversation; recall fetches original bytes | Create: digest_test.go | `-run TestSourceDigestAtEntry|TestSpillRecallPointer` | digest entry hook undefined | GREEN |
| T6 | Prefix tests F9-F12: block render order; background apply measured as NO foreground stall (FakeLLM delay on summarize call, turn latency unchanged); tau_hard fallback fires sync when background lost; epoch rollover at prefix cap; daemon restart restores blocks from SQLite | Create: prefix_test.go | `-run TestPrefixBlockRenderOrder|TestBackgroundApplyNoLatencySpike|TestTauHardFallback|TestEpochRollover|TestPrefixBlocksRestore` | ProgressiveConfig undefined | GREEN |
| T7 | Selection tests F13-F15: budget pressure drops old tool output but never user msgs/anchors/latest-edit; stale-marked block skipped; new request naming a dependency revives it one hop | Create: selection_test.go | `-run TestProtectedSetSurvives|TestSupersessionMark|TestDependencyRevival` | SelectionConfig undefined | GREEN |
| T8 | Ring test F16: agent.context_assembler.working_max_tokens=1000 honored; 0 = derived share (asserts > flat 8192 on a 128k window). CONFIG OVERRIDE REQUIRED IN-SCENARIO: agent.context_assembler.enabled=true (it defaults FALSE — the seam this gate exercises never runs without it; verified context_assembler_wiring.go:73 early-return) | Create: ring_test.go | `-run TestWorkingRingCapacityConfig` | config field undefined | GREEN |
| T9 | KV tests F17-F18: fake llama /slots endpoint; prefix publish -> erase+Warm observed on recorded upstream requests; ObsDrop profile flag off -> no profile fields | Create: kv_tier_test.go | `-run TestRewindAndWarm|TestObsDropProfileFlagOff` | RuntimeManager.EraseSlot undefined | GREEN |
| T10 | AKV tests F19: probe request with reposition against FakeLLM HTTPStatusResponse(400) -> capability off, no further field sends; disabled config -> fields never constructed | Create: akv_test.go | `-run TestAKVProbeFallback|TestAKVDisabledNeverSendsFields` | akv option fields undefined | GREEN |
| T11 | Flag-off controls F20: with every new key false/absent, one golden turn produces request bodies byte-identical to pre-tree behavior (hash pinned in-test from the CURRENT code path at gate time) | Create: flagoff_test.go | `-run TestFlagOffByteIdentical|TestMemoryBudgetRespected` | GREEN from day one (baseline pin); must STAY GREEN through the whole tree | stays GREEN |
| T12 | Manifest registration | Modify: e2e/manifest.json (suites entry + 3 path_map appends) | `python3 -c "import json;json.load(open('e2e/manifest.json'))"` + grep | n/a (config) | parses; suite listed; maps extended |

## Self-Verification Checklist

- [ ] `go vet -tags e2e ./e2e/suites/context-engineering/` compiles; RED
      failures are missing-symbol only (list them)
- [ ] `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1`
      runs; every non-flagoff test RED for implementation reasons
- [ ] flagoff_test.go GREEN (baseline pin) and states the pinned hash
      method in its header comment
- [ ] Manifest parses; no existing path_map entry removed
- [ ] No production `.go` file outside `_test.go` touched (git status proof)
- [ ] No `*{4}` mask bytes in any authored file
      (`grep -oE '\*{4}' <files> | wc -l` == 0)

**DO NOT COMMIT.** Orchestrator lands gate files with branch 01's first
impl leaf (u1000 compiles the staged set; RED gate files cannot commit alone).

## Completion Report Format

1. Files touched; 2. RED list (test -> missing symbol) + verify output
tail; 3. Deviations.

## Review Checklist (orchestrator)

- [ ] Every Test Gate row F1-F20 has a named test; F21 tracked on 08
- [ ] RED verified in-session (orchestrator runs the suite command)
- [ ] Manifest appends only; suite entry well-formed
- [ ] Tests assert behavior (recorded request bodies, file existence,
      latency bounds), never implementation details
- [ ] Delta protocol applied against master Test Gate; log updated

## Notes

- Cache-hit assertions on local llama tier use TTFT deltas only when the
  fake upstream exposes them; FakeLLM records bodies — prefer body evidence.
- The AKV probe test needs a lenient-server scenario too: FakeLLM accepting
  the field but NOT echoing drop_skipped_tokens is a "capability off"
  outcome per C10 — assert fields stop after the first request in that
  scenario as well.
- Keep the suite hermetic: no live network, no real llama-server in THIS
  leaf; the spike branch (08) owns real-model work.
