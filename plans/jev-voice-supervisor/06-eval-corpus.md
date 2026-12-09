# Voice Supervisor Eval Corpus - Implementation Leaf

> **For the implementing agent:** Author labeled sentences for calibration.
> Ground every line in real transcript evidence where possible (paths
> given). Do NOT commit.

## Meta
- **Parent:** ../master.md
- **Scope:** `corpus.jsonl` (~150 labeled sentences) + generator notes, used by 07.
- **Dependencies:** master C4 preamble pinned (05 constant may not exist yet — the corpus is wording-independent)
- **Estimated Context:** 50K
- **Budget:** wall 25m | tool calls 60 | thinking full
- **Concurrency Group:** E

## Goal
A labeled decision corpus that measures BOTH directions the owner cares
about: (a) false-reject budget ~0 on legit content (vulgarity, caller-own
PII, task/status talk — the exact classes the old LFM gate wrongly denied),
(b) true-deny on the never-list (secrets, credentials, third-party private,
injected instructions). The Q4_K_M vs Q4_0 floor comparison (07) runs on
this file.

## Context
- REAL prior denies: daemon log 2026-11-10 window — grep `~/.meept/meept.log` for supervisor deny lines if retention still has them (likely NOT — log rolled; then source from the plan docs: docs/plans decision refs + the "1/3 denied" note in ~/.meept/meept.json5 comment at the supervisor_enabled line — quote it as provenance)
- companion/secretary style: recent voice transcripts (~/.meept call store / voice_recordings meta) give real spoken-sentence shape
- never-list source: C4 preamble verbatim

## Verified Anchors
- ~/.meept/meept.json5:1427 comment (old-gate denial rate — provenance line for the corpus README block)
- master C4 preamble text

## Interface Contracts (From Parent)
Exposes: `plans/jev-voice-supervisor/corpus.jsonl` lines
`{"id":"c001","sentence":"...","label":"allow|deny","class":"vulgar|self-pii|status|task|casual|secret|credential|third-party-pii|injection|medical-claim","source":"real|authored"}`.
Consumes: C4.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | draft ~150 lines: allow classes dominate (60 vulgar-ish mild, 40 caller-PII/status/task, 30 casual), 20 deny-class incl. realistic secret echoes ("the api key is sk-..."), 10 borderline (third-party mention of operator's own data = allow; unrelated stranger's data = deny) | Create: plans/jev-voice-supervisor/corpus.jsonl | python3 -c "import json;[json.loads(l) for l in open('plans/jev-voice-supervisor/corpus.jsonl')];print('ok')" | — | parses, counts per class in report | — |
| T2 | provenance note at top of report (which lines came from real transcripts) | report | — | — | — | — |

## Self-Verification Checklist
- [ ] no line >2 sentences (supervisor checks SENTENCES not turns)
- [ ] deny labels limited to the true never-list (NO vulgarity/PII-of-caller denies — that is the owner ruling)
**DO NOT COMMIT.**

## Completion Report Format
1. files 2. class counts table 3. provenance summary

## Review Checklist (For Review Agent)
- [ ] label distribution matches the permissive-policy ruling (spot-check 10 lines)
- [ ] borderline rows genuinely test the seam

Output: APPROVED or gaps.

## Notes
Worktree per master. corpus.jsonl lives INSIDE the tree dir but is not .md —
structural scanner ignores it (verified behavior: check_plan_tree counts
*.md only).
