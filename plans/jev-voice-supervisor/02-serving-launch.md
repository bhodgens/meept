# d1 Launch Integration - Implementation Leaf

> **For the implementing agent:** MECHANICAL LEAF. Extend the voice stack
> script so d1 starts/stops/statuses like the other endpoints. Drafted
> ~/.meept additions only via --print-style report, never applied to the
> operator home. Do NOT commit. Write once.

## Meta
- **Parent:** ../master.md
- **Scope:** `~/bin/meept-voice.sh` gains d1-8004; models.json5 d1-local provider STANZAS emitted for the owner.
- **Dependencies:** 01 (post-upgrade llama-server with the endpoint)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking low
- **Concurrency Group:** A

## Goal
One command brings d1 up beside rumble/tts for voice work; health +
a sample noul answer prove it; the models.json5 stanza (provider
`d1-local`, baseURL http://127.0.0.1:8004/v1, noAuth, model
`d1-3B-q4k`, decision_type per Q3) is REPORTED for owner application,
not applied.

## Context
- `~/bin/meept-voice.sh` (operator file, NOT git): port_of/pattern_of/start_one helpers, existing endpoints 8000/8001/8002/8003 — mirror shape (setsid nohup, health poll, log to ~/meept-voice/logs/)
- model file paths from 01's report (/Volumes/LLMs/LiquidAI/d1-3B-GGUF/d1-3B-Q4_K_M.gguf)

## Verified Anchors
- 01 report: post-upgrade version + C1 transcript
- `~/bin/meept-voice.sh` helpers (grep start_one / port_of before editing)

## Interface Contracts (From Parent)
Exposes: running 8004 (contract-C1-compatible), script diff, stanza snippet.
Consumes C1 verbatim.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | add `d1` endpoint to the script (start/stop/status/restart arms) | Modify: ~/bin/meept-voice.sh | `bash ~/bin/meept-voice.sh status` shows d1 row; start/stop round-trip | d1 absent | up on 8004, health ok | Given stop->start; When POST C1 noul; Then float answer |
| T2 | emit models.json5 stanza snippet in report (no operator edits) | report only | — | — | snippet in report | — |

## Self-Verification Checklist
- [ ] Existing 4 endpoints unaffected by script change (status still correct for them)
- [ ] --help/usage text updated for the new arm
- [ ] No writes outside the script file
**DO NOT COMMIT.**

## Completion Report Format
1. files touched 2. status/start/verify output 3. models.json5 snippet 4. deviations

## Review Checklist (For Review Agent)
- [ ] script idempotent (double-start warns, no orphan); stop kills cleanly

Output: APPROVED or gaps.

## Notes
Port 8004 chosen (free today; 8000-8003 voice stack, 8100 haru). If 8004
occupied at exec time, use 8005 and record the choice in the report —
master C1/C4 get an addendum line from the orchestrator.
