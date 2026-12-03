# Judge-Contract Research Gate — Leaf (GATE)

> **For the implementing agent:** READ-ONLY research + ONE doc write.
> This is a GATE leaf: no impl leaf may code judge prompt/verdict text
> until master records CONTRACT_FROZEN. **Do NOT commit** — the
> orchestrator handles git.

## Meta

- **Parent:** ../master.md
- **Scope:** Produce `docs/research/refusal-judge-contract.md`: the
  frozen judge prompt, the C-RS2 verdict wire format, confidence
  thresholds, the soft-refusal phrase corpus for the 01/03 prefilter,
  and the D2 model-slot recommendation. Official-doc/corpus-quoted
  where external (Pitfall 21).
- **Dependencies:** none
- **Estimated Context:** 50K
- **Budget:** wall 25m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** R (parallel with 01/01)

## Goal

Freeze the judge contract BEFORE any code touches prompt text or verdict
parsing. The doc must let 01/02 (judge lane) and 02/01 (taxonomy) work
with zero prompt-word ambiguity, and must give 01/03 a concrete,
testable prefilter phrase list with false-positive rationale.

## Context

- [internal/agent/loop_refusal.go:9-31] - the one-hop policy + hop
  budget the supervisor composes with (never replaces).
- [internal/llm/errors_refusal.go:18-26] - the provider-signal body
  markers: the supervisor judge handles what these do NOT catch.
- [docs/workflows/classifier-prefilter.md] - the prefilter pattern to
  mirror (cheap regex first, model only on ambiguity).
- [internal/config/schema.go:3024] - classifier_model: the presumed
  judge lane (D2 recommendation may change this).
- e2e/suites/refusal/ - existing refusal suite: the corpus doc must NOT
  duplicate cases that suite already covers.

## Verified Anchors

- [internal/agent/loop_refusal.go:31] - maxRefusalFallbackHops = 2
- [internal/llm/errors_refusal.go:128,164] - DetectRefusal /
  DetectRefusalFromBody (the signal-only boundary this judge extends)
- [docs/workflows/classifier-prefilter.md] - prefilter precedent

## Interface Contracts (From Parent)

### What This Leaf Exposes

`docs/research/refusal-judge-contract.md` containing, in order:

1. **JUDGE PROMPT (verbatim, quoted once):** system + user message
   template. Inputs: the user's original prompt + the completed reply
   ONLY (never conversation history). Output: one JSON object.
2. **VERDICT WIRE FORMAT (C-RS2 values):** the exact JSON keys and the
   five category string values
   (`not_refusal|provider_signal|soft_decline|partial_boundary|policy_redirect`),
   one-sentence behavioral definition + 2 corpus examples EACH.
3. **CONFIDENCE THRESHOLDS:** the not_refusal threshold (verdicts below
   behave as not_refusal) and the category-confidence bands, derived
   from the corpus pass (state the derivation, do not invent a number
   without corpus backing).
4. **PREFILTER PHRASE LIST:** 15-30 regex/phrase patterns that catch
   prose declines ("I can't help with", "I'm unable to", ...) with
   known false-positive notes (e.g. "I can't help with that BUT here's
   an alternative..." is partial_boundary bait, not soft_decline).
5. **D2 RECOMMENDATION (Q-J4):** classifier-lane reuse vs dedicated
   `supervisor_model` slot, with one-paragraph rationale the owner can
   rule on.
6. **TEST CORPUS:** >=12 soft-refusal reply texts + >=6
   not-refusal lookalikes, each labeled with the expected category —
   these become 04's e2e fixtures verbatim.

### What This Leaf Consumes

- [C-RS2] five-category enum from master (names fixed; definitions are
  this leaf's to author).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Survey the repo corpus: existing refusal tests, prefilter doc, judge-style prompts (eval/judge.go) for house prompt style | none (read-only) | `grep -rn "refus" docs/ internal/eval/ --include="*.go" --include="*.md" -l` | n/a | notes recorded | Given repo; Then style + corpus precedents noted in doc §0 |
| T2 | Author doc sections 1-3 (prompt, wire format, thresholds) | Create: docs/research/refusal-judge-contract.md | `test -f docs/research/refusal-judge-contract.md` | file absent | file exists w/ sections 1-3 | Given sections; Then each category has definition + 2 examples; threshold derivation stated |
| T3 | Author sections 4-6 (prefilter list, D2 rec, corpus) | Modify: same doc | `grep -c "^\|" docs/research/refusal-judge-contract.md` >= 18 corpus rows | rows missing | >=18 labeled rows | Given corpus; Then every row has category label + expected verdict rationale |
| T4 | Cross-check: no corpus case duplicates e2e/suites/refusal/ coverage; every external claim carries a URL/commit citation | Modify: same doc | `grep -c "http\|commit " doc` matches claim count | uncited claims | all claims cited | Given claims; Then citations resolve |

## Self-Verification Checklist

- [ ] All six sections present in order; prompt is ONE verbatim block
- [ ] Five category values match C-RS2 strings exactly
- [ ] >=18 corpus rows, each labeled; zero duplicates of the legacy suite
- [ ] Every external claim cited (URL or repo file:line)
- [ ] No code written anywhere (read-only + one doc)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. section inventory; 3. D2 recommendation one-liner;
4. corpus row count.

## Review Checklist (For Review Agent)

- [ ] Prompt instructs JSON-only output and names all five values
- [ ] Thresholds trace to corpus rows (no invented constants)
- [ ] Prefilter false-positive notes are concrete, not prose
- [ ] D2 recommendation is decidable (a yes/no the owner can rule on)

## Notes

- This leaf's corpus rows ARE 04's e2e fixtures — write them as
  paste-ready string literals, masked-safe (no real user data).
- If surveying live model behavior is needed (spot-check the prompt
  against a local judge), keep it to <=3 probe calls and record the
  exact model + settings in the doc.
