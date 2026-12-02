# Incomplete worktrees and incompletely-implemented plans - review (2026-12-02)

Repo: /Users/caimlas/git/meept, main @ dc557a886. Evidence gathered from `git worktree list`, `git branch`, per-tree greps, and code-presence checks. Verdicts: GENUINE-DEBT (feature absent or partial in main), STALE-TRACKING (feature landed but the tracking table was never closed), SUPERSEDED (a newer tree owns the scope), ABANDONED-CLEAN (branch merged/deleted, nothing left).

## 1. Worktrees

| Worktree | State | Verdict |
|---|---|---|
| /Users/caimlas/git/meept | main @ dc557a886, clean except a sibling session's live WIP (stt_rumble.go dial log + regenerated docs, `--check` green) | active, not incomplete |
| /private/tmp/meept-swapbuild | directory GONE; was marked prunable | PRUNED this review (git worktree prune). Was the llama-swap build scratch tree; nothing lost. |
| `.hermes/tmp-rg3-base` | removed earlier today with user authorization | closed |
| `.hermes/worktrees/dsh-conv2` (referenced by root NEXT_STEPS.md) | directory and its admin metadata are GONE | the parked tree it held was MERGED (see 3.1) |

Local branches: 5 non-main branches (fix/gh-197-mode-badge, fix/gh-198-nano-sweep, fix/gh-ts-lexical, plan/20261128-voice-turn-streaming, plan/haru-duplex-spike) - ALL verified merged into main. Safe to delete; nothing incomplete on any of them.

## 2. Root-level handoff docs (stale)

| File | Dated | Verdict |
|---|---|---|
| NEXT_STEPS.md | 2026-11-06 | STALE. Describes the parked dsh-convergence tree ("15 commits ahead, live worktree .hermes/worktrees/dsh-conv2"). The branch was subsequently merged (1342e1d03 is an ancestor of main) and the branch + worktree are gone. The doc points at work that no longer exists in the described state. |
| NEXT-STEPS-test-suite-and-repo-health.md | 2026-11-04 | Superseded by subsequent campaigns (multiple bughunt waves + CI greening landed since). |
| NEXT-STEPS-voice-audio-clarity.md | 2026-11-09 | Superseded by the voice sidecar campaigns (11-11 through 11-30 waves addressed the audio-clarity class; the bughunt 2026-11-30 wave re-audited the whole voice path). |
| NEXT-STEPS-session-affinity.md | 2026-10-18 | Self-marks COMPLETE; historical record only. |

## 3. Plan trees - the ones that matter (recent era, 2026-11)

### 3.1 STALE-TRACKING (feature demonstrably in main; tables not closed)

| Tree | Table says | Evidence it landed |
|---|---|---|
| 20261128-voice-turn-streaming | 11 pending-like rows / 3 complete | `streamSayTurn` live in talkloop.go (4 refs); tree base ce7517413 merged; the post-merge streaming-say fix 624d9d372 recorded in the omni tree. Only genuine open item: the H14c agent-bridge early-commit (first-sentence-early still not produced by internal/agent - recorded in the 2026-11-30 fixwave disposition). Deferred-unless-asked item in the tree itself (turn_confirm_ms interplay). |
| 20261128-voice-omni-leg | 16 pending-like / 10 complete (F1/F2 gate rows PENDING) | internal/voice/omni/ exists; the voice-omni e2e suite is registered, implemented, and runs GREEN (158s, verified twice this campaign); 06-e2e-suites row says REVIEWED/MERGED with S4/S6 fixed and red-proven. The F-row PENDINGs are stale. |
| 20261129-haru-voice-leg | 10 pending-like / 11 complete | All 8 leaves merged (verified during the bughunt + fix waves); the campaign FIXED its defects (H2-H6, A8/A9, dial path, telemetry emitter). Residual: agent-bridge streaming (above), TUI HaruStatusToken wiring, MEDs in the fixwave disposition. |
| 20261125-plan-contract-quickplan | grep found no status rows (different format) | The #177 ruling-B wave merged (approve-executes). The sibling quickplan-mode tree's 16 PENDING rows describe the SAME feature set that the rulings wave landed - see 3.3. |
| 20261130-voice-opening-prewarm | 0 pending / 28 complete | CLOSED this campaign (leaf-08 + F1-F13 flipped after running the gates). The only residual: W4's docs re-check landed; nothing open. |

### 3.2 GENUINE-DEBT candidates (feature not in main, table honest)

| Tree | Last touched | What is missing |
|---|---|---|
| 20261121-interactive-usability | ~2026-11-21 | master rows ALL PENDING (18 rows), and ~53 unchecked `- [ ]` boxes across 10+ leaves. HOWEVER: some content landed via other doors (the gh-183..192 + gh-193..197 merges touched identity canonicalization, completion honesty, plan-failure visibility surfaces; the gh186 campaign doc says "10 lanes merged"). NOT reconciled: nobody has mapped tree-leaf -> landed-commit. This is the biggest reconciliation job open. |
| tamper-evident-audit-log | 2026-10-25 | PARTIAL: leaves 01+02 are IN (internal/auditlog exists with anchor/chain/store; emitters wired - PostTurnAuditor, toolgate Emit, employee manager anchor job, agents.audit.verify RPC all found). Leaf 03's remaining surface (CLI --verify flag, docs/workflows page, AGENTS.md rows) was NOT found - grep empty. Table says all 3 PENDING - so the table is stale for 01/02 and roughly honest for 03. |

### 3.3 SUPERSEDED / ambiguous twins

| Tree | Situation |
|---|---|
| quickplan-mode (15 pending / 6 done) | Duplicates the scope of 20261125-plan-contract-quickplan (the rulings tree, whose wave MERGED). The quickplan contract, approval adjudication, adopt-failure posture all exist in main (adjudication tests, #177 ruling B). The old tree's open rows were executed under the newer tree's commit series. Should be closed as superseded, not implemented. |
| 20260916-async-turn-migration | Landed (turn.terminal is live and pinned; agent/AGENTS.md cites the tree as THE plan). Table never closed - stale-tracking. |
| dsh-convergence (in NEXT_STEPS.md, no tree dir found under docs/plans in this sweep's top listing) | Branch merged (1342e1d03). office_docx/office_workbook tools exist in main. Whether ALL six branches of the tree landed is not reconciled anywhere - the tree's own docs are the only ledger and the branch is gone. Residual risk: any un-merged leaf is now unrecoverable except from the merge commit. |

### 3.4 Old-era trees with large PENDING counts (2026-07/08/09/10 era, last touched 2026-10-25 or earlier)

~25 trees carry 6-26 PENDING rows each (panic-replacement 22, wikiskill 19, output-filters 22, effect-idempotency 21, quota-reset-resilience 18, classifier-outcome-loop 18, chat-dispatch-ux 18, goal-completion 18, agent-routing 18, plan-compiler 17, claim-temporal-validity 17, async-turn, harness-eval, unified-theming, memorystore-compaction, dispatcher-stop-wiring, config-extraction, multiuser-access, oauth-providers, tokscale-ingest, dependency-visibility, research-audit-tools, tiered-iteration, model-alias-enhancements, coverage-completion, phase-frontier-parallel). MANY of these landed (their features are cited as shipped invariants in the package AGENTS.md files - e.g. output-filters' frozen pipeline order, quota-reset-resilience's invariants, chat-dispatch-ux's guards are all live and pinned). The PENDING rows are bookkeeping rot: the campaigns that shipped the features never went back to close the tables. Treat this whole class as stale-tracking until audited one by one; a few (phase-frontier-parallel, effect-idempotency) may hold genuinely unshipped leaves - phase-frontier's `plan.phase_completed` bus event grep found no production code.

## 4. Recommended actions (ranked)

1. Reconcile 20261121-interactive-usability against the gh-183..197 merge history (biggest real unknown; some leaves may be genuinely missing).
2. Close the stale-tracking voice-era tables (voice-turn-streaming, voice-omni-leg, haru-voice-leg, async-turn, quickplan-mode as superseded) - pure bookkeeping, ~1 hour of table edits against evidence already gathered in the campaign dispositions.
3. Finish tamper-evident-audit-log leaf 03 (CLI --verify flag + docs page + AGENTS.md rows) - the expensive parts (01, 02, RPC, AnchorJob) are already live.
4. Decide the fate of the old-era tree class (bulk-close as landed-with-evidence vs one audit wave).
5. Rewrite/retire the four root NEXT_STEPS*.md handoffs (their state descriptions are wrong or historical).
6. Delete the 5 merged local branches.

## Closing addendum (2026-12-02, post-reconciliation)

The R-A (`2026-12-02-reconcile-usability.md`) and R-B
(`2026-12-02-reconcile-oldtrees.md`) reconciliation verdicts SUPERSEDE
this review's sections 2 and 3.4:

- **Section 3.2's biggest unknown (20261121-interactive-usability) is
  resolved as done-stale**: all 10 leaves LANDED on main
  (b16b60823..d01cb475e + bacb4352d, 4e8b37b1d, ancestry-verified); the
  tree's master is marked RECONCILED-2026-12-02 with residual open items
  D-1..D-4. It was never GENUINE-DEBT; the "not reconciled" caveat is
  now closed.
- **tamper-evident-audit-log leaf 03 is LANDED** (271b613ce, hardened
  8fdd47086): CLI --verify, docs page, and AGENTS.md row all verified
  present — this review's section 3.2 "roughly honest for 03" and
  recommended action 3 are stale. Tree closed COMPLETE; the 6
  OPEN-QUESTIONS decisions remain owner items, not blockers.
- **Section 3.4's old-era class is reconciled**: 26/27 trees
  CLOSED-AS-LANDED (including phase-frontier-parallel — the
  `plan.phase_completed` absence was a deliberate dead-event removal,
  not missing work); **2026-09-29-coverage-completion is the ONE
  REAL-DEBT tree** (branch-01 lint/gosec-zero gate unmet at HEAD: 146
  golangci / 85 G115,G123 findings; re-baseline-or-waiver owner
  decision recorded in its master header).
- Section 2's handoff rewrites are done: NEXT_STEPS.md rewritten to the
  current state; the other three marked SUPERSEDED-2026-12-02.

Consolidated open-item list lives in the rewritten `NEXT_STEPS.md`.
