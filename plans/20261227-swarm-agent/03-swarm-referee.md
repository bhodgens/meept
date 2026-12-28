# Two-Gate Referee and Numeric Stretch Targets - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch runs a tests-first gate:
> the failing tests ALREADY EXIST and are committed - your job is to make
> them pass; do NOT delete, skip, weaken, or rewrite any gate test (report
> suspected-wrong gate tests to the orchestrator instead). Do NOT commit -
> the orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or terminal
> cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** internal/swarm/referee.go: the stateless Two-Gate referee (CONTINUE/RESET verdict) and the tiered numeric stretch-target generator. LLM access via injected CompletionFunc only.
- **Dependencies:** leaf 01 (consumes C1 Plan types - coded against the contract)
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B (same package as sibling 02 - NEVER create or edit internal/swarm/eval.go; own referee.go only)
- **Issues:** bhodgens/meept#483 (epic #480)
- **Audit references:** master.md contract C4

## Goal

Two stateless LLM calls give the swarm its forgetting behavior: the referee
decides CONTINUE/RESET from score history + recent activity alone (no agent
conversation, no memory), and the stretch-target call emits ONE concrete
number with zero algorithmic advice. Same-package sibling leaf 02 owns
eval.go - do not create or edit that file.

## Context

The referee prompt is a CONTRACT, not a suggestion. Its wording encodes the
empirical finding that premature resets are the worst failure mode, so the
prompt must carry, verbatim:
1. Gate 1: "past initial exploration: the agent has completed full
   build-and-test work beyond an initial probe"
2. Gate 2: "locked into local tuning: repeating parameter or seed sweeps on
   a frozen architecture"
3. The doubt clause: "Because premature resets are much more damaging than
   continuing a bit longer, choose CONTINUE whenever there is reasonable
   doubt."
4. RESET validity rule: decision==RESET is honored only when
   PlateauScore >= threshold (default 80, never lowered on stalls).

- internal/swarm/plan.go (leaf 01) - Direction constants, Plan fields
- master.md contract C4 - exact RefereeVerdict JSON field names

## Verified Anchors

- internal/swarm/plan.go - [Direction, Plan] - inputs to prompt building (contract C1)
- plans/20261227-swarm-agent/master.md - contract C4 - verdict shape + tier percentages

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
type CompletionFunc func(ctx context.Context, systemPrompt, userPrompt string) (string, error)
type RefereeVerdict struct{ PlateauScore int `json:"plateau_score"`; Decision string `json:"decision"`; Reason string `json:"reason"` }
type RefereeInput struct{ Goal string; KeepFiles []string; Direction Direction; Baseline, StartScore, BestScore float64; EvalEvents []EvalEvent; RecentSteps []string; ElapsedSecs float64 }
type Referee struct{...}
func NewReferee(complete CompletionFunc, threshold int) *Referee
func (r *Referee) Check(ctx context.Context, in RefereeInput) (*RefereeVerdict, error)
func (r *Referee) StretchTarget(ctx context.Context, scores []float64, best float64, tier Tier) (float64, error)
type Tier string // "tight" | "medium" | "bold"
func BuildRefereePrompt(in RefereeInput) string // exported for the gate prompt-contract test
```

EvalEvent is a shared type YOU define in referee.go:
`type EvalEvent struct{ Score float64; AtSecs float64; Improved bool }`
(leaf 04 consumes it by name - field names are contract).

### What This Leaf Consumes

- C1 Plan/Direction - master.md contract - owning leaf 01

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Referee verdict parse | Create: internal/swarm/referee.go | `go test ./internal/swarm/ -run TestRefereeParse -count=1` | TestRefereeParse fails | CompletionFunc returning valid JSON `{"plateau_score":85,"decision":"RESET","reason":"x"}` parses to Verdict; markdown-fenced or prose-wrapped JSON still extracts the object; garbage errors clearly | Given raw `{"plateau_score":85,"decision":"RESET","reason":"tuning"}`; When Check; Then PlateauScore==85, Decision=="RESET" |
| T2 | Threshold gate: RESET below bar is CONTINUE | Modify: internal/swarm/referee.go | `go test ./internal/swarm/ -run TestRefereeThreshold -count=1` | no threshold test | decision=RESET + plateau=79 with threshold 80 -> Check returns Decision==RESET but a `ShouldReset()` helper (or documented call-site rule) honors it ONLY when plateau>=threshold; assert the helper | Given verdict {plateau:79, RESET} threshold 80; When should-reset evaluation; Then false. Plateau 80/RESET -> true |
| T3 | Prompt contract | Create: internal/swarm/referee.go (prompt builder) | `go test ./internal/swarm/ -run TestRefereePromptContract -count=1` | prompt builder missing | BuildRefereePrompt output contains BOTH gate questions and the verbatim doubt clause; includes score history lines and RecentSteps window | Given RefereeInput with 3 eval events; When BuildRefereePrompt; Then output contains "reasonable doubt" and "frozen architecture" and all 3 scores |
| T4 | Stretch tiers | Create: internal/swarm/referee.go | `go test ./internal/swarm/ -run TestStretchTiers -count=1` | TestStretchTiers fails | StretchTarget with a stub CompletionFunc returning `{"target": 850.0}` parses the number; prompt given to the completion contains the tier guidance (tight/medium/bold percentage bands from C4) and NO algorithmic-advice request; output is ONE number, zero prose | Given tier=bold, scores [1000,980]; When StretchTarget; Then prompt mentions "8%–12%" and returned target==850 |
| T5 | Stretch fallback | Modify: internal/swarm/referee.go | `go test ./internal/swarm/ -run TestStretchFallback -count=1` | no fallback test | CompletionFunc error/garbage -> mechanical fallback: tight 2%, medium 5%, bold 10% step in the plan direction (caller passes direction via scores ordering or param - keep the C4 signature and take Direction from the Referee's configured plan direction field) | Given tier=medium best=1000 completion fails; When StretchTarget; Then 950 (minimize) |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] Interface contracts satisfied exactly (C4 shapes; EvalEvent field names)
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - no eval.go, no loop.go, no daemon wiring

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate tests untouched and GREEN
- [ ] Doubt clause + both gates VERBATIM in BuildRefereePrompt
- [ ] Tier percentage bands match C4 (tight ~1.5–3%, medium ~4–6%, bold ~8–12%)
- [ ] Fallback targets are mechanical (no LLM), direction-correct
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Referee + stretch calls are STATELESS: never persist them, never attach a
  session id, never read memory. The injected CompletionFunc receives fully
  self-contained prompts.
- JSON extraction must tolerate fenced/prose-wrapped model output (extract
  the first JSON object) - models wrap JSON more often than not.
- Threshold default 80 lives in the config (leaf 01); Referee takes it as a
  constructor arg. It NEVER lowers on consecutive stalls (nanoclimb keeps
  the bar fixed and widens headroom instead - v1 just fixes the bar).
