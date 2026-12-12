# Bughunt wave-2 disposition - 2026-12-04 (subsequent pass)

Anchor: 0f56fbaa1 (wave 1's last fix commit). Range 0f56fbaa1..HEAD was EMPTY at wave-2 dispatch - no new feature commits landed, so wave 2 worked the residuals wave 1 explicitly carried forward, re-verified at HEAD, plus two fresh sweeps.

## Coverage map

| Scope | Read | Adds over wave 1 |
|---|---|---|
| W2-A supervisor residuals | 0f56fbaa1 state of R1-2..R1-5 + wave-1 items 6-7 + R3-3/R3-5 | re-verified + fixed |
| W2-B daemon/llm residuals | R2-3..R2-6 + fresh sweeps: usage-gate consumer completeness, SendSay wiring correctness | re-verified + fixed + 2 sweep-negatives |
| W2-C mid-wave gap + timestamps | fb83d990b..0f56fbaa1 commits R1-R3 did not name (5 docs/test commits), sibling WIP self-consistency, D-04/D-05 spot-checks, hang-check on the 2 wave-1 test files | closed the mid-wave blind spot |

## Findings -> commits

| Finding | Sev | Disposition | Commit |
|---|---|---|---|
| W2-A-1 L6 refund keyed on error-message substrings; a 4th producer carried no refund key at all (silent budget leak) | LOW | FIXED: typed supervisorJudgeSkipError + errors.As, all four no-dial producers carry the marker; pin red-proven | 9fa6dcf35 |
| W2-A-2 hops_used logs the epoch, not the hop count (2 sites) | LOW | FIXED: hop counter under hops_used, epoch under stream_epoch | 9fa6dcf35 |
| W2-A-4 sanitize pre-bumps the stream epoch on degrade-to-disclose | LOW | FIXED: executor bumps once post-serve; 5 degrade exits bump zero times | 9fa6dcf35 |
| W2-A-3 served one_hop pin-without-staging divergence | LOW | verified BENIGN; comment added at the arm site | 9fa6dcf35 |
| W2-A-7 sanitize client credential surface had no direct pin | LOW | FIXED: TestSupervisorServedRetryClientConfig_CarriesCredentialSurface + deep-copy/nil twins, red-proven vs the old 3-field shape | 9fa6dcf35 |
| W2-A-8 supervisorJudgeClientConfig / supervisorServedRetryClientConfig byte-equivalent duplicates | LOW | FIXED: consolidated to supervisorClientConfigCopy; 8 call sites rewired; deadcode gate blocked the transitional alias so full deletion | 9fa6dcf35 |
| W2-B-1 stale usageWaitMu comments (anthropic.go:201, codex.go:245) | LOW | FIXED: comments rewritten to the usage_gate contract | cef6cb017 |
| W2-B-2 adapterRetracted plain bool across goroutines | LOW | RESOLVED BY PROOF: write and read proven same-goroutine (invokeVoiceDeltaSink synchronous; inline SSE callbacks); invariant comment + atomic.Bool tripwire; -race clean 194.6s | cef6cb017 |
| W2-B-3 B-04 pin fixed 300ms sleep | LOW | FIXED: bounded waitFor poll (predicate: fresh spawn RUNNING pid>0; a vacuous proc!=nil draft was caught and corrected); assertions byte-identical, 4 cases <60ms | cef6cb017 |
| W2-A-5 TUI isHaruVoiceEventKind drops haru_said/stt_deaf (CLI+Dart carry them) | LOW | FIXED: whitelist extended, payload threaded end-to-end, CLI-exact lines rendered, parity doc updated; red-proven (whitelist reverted -> poll pin fails) | de287d631 |
| R2-6 targeted -race over usage-gate tests | (was LOW/unverified) | SWEEP-NEGATIVE: green | - |
| usage-gate consumer bypass sweep | - | SWEEP-NEGATIVE: every recordUsageStore path gate-tracked, no fire-and-forget bypass | - |
| SendSay wiring correctness sweep | - | SWEEP-NEGATIVE: right call_id shape; post-teardown clear degrades to error, never panic/block | - |
| Mid-wave gap (5 unreviewed docs/test commits) | - | ALL CLEAN: generated-doc shifts resolve to live sites; e2e S1/S3 rewrite non-vacuous | - |
| W2-6 recover sites in supervisor files | LOW-candidate | VERIFIED CLEAN: zero recover() sites there | - |
| D-05 double-pad safety + +00:00 offset form | - | CLEAN: length!=24 guard double-pad safe (empirically verified); +00:00 converts through production drivers | - |
| Voice test hang reports from wave 1 | (was suspected HIGH) | NEGATIVE: both files tracked (voice_adapter_guard_test.go lives in internal/daemon), 6/6 pass at 60s timeouts | - |
| R3-4 sibling WIP (proactive_compression + compaction flips) | MED environment | NOT OURS: sibling-owned dirty files; self-consistent per W2-C, but landing without regen leaves 3 stale generated-doc lines (config.md:3652, context-firewall.md:68, context-management.md:164) | - |
| D-04 14 unconditional backfill call sites / 12 files | LOW | UNCHANGED (2 gated sites total); migration-gating remains deferred owner work | - |

## Final gate

2026-12-04-wave2-final-gate.log (result recorded on completion; prior wave-2 package gates: internal/agent 105s ok, internal/tui 39s ok, internal/llm + internal/daemon ok, -race clean on internal/daemon).

## Remaining (deferred, owner calls)

1. Sibling WIP commit-or-revert (R3-4) + docs/reference/generated regen when it lands (3 stale lines named above).
2. G-2: commented refusal_supervisor block in shipped config/meept.json5 - blocked on the same sibling WIP.
3. D-04: version-gating the 14 unconditional backfills.
4. A-L3: watchdog alert channels have no consumer (needs a surface decision).
5. A-L4: legit >30min non-streaming call killed as llm_stalled (tuning decision).
6. C4 residual: closed by de287d631 (this wave).
