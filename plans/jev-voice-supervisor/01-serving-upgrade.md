# llama.cpp Upgrade + Endpoint Verification - Implementation Leaf

> **For the implementing agent:** MECHANICAL LEAF with ONE owner gate.
> Prepare everything, STOP before the upgrade, report; on re-dispatch after
> owner approval, verify and close. Do NOT run brew install/upgrade yourself
> without the owner having approved the exact command in-session. Do NOT commit.

## Meta
- **Parent:** ../master.md
- **Scope:** llama.cpp 7730 -> >=PR#30110 build with /v1/systemone; prove C1 live.
- **Dependencies:** owner approval (brew upgrade llama.cpp)
- **Estimated Context:** 30K
- **Budget:** wall 15m | tool calls 50 | thinking low
- **Concurrency Group:** S1

## Goal
Unblock the whole tree: installed llama-server (build 7730, d34aa0719)
parses lfm2-d1 GGUF metadata but returns 404 on /v1/systemone (verified
2026-12-07). Upgrade, then confirm the endpoint answers a noul on the
Q4_K_M file already on disk.

## Context
- Verified state (subagent 2026-12-07): /Volumes/LLMs/LiquidAI/d1-3B-GGUF/ holds Q4_K_M (sha 16aff27e...), BF16 (a03fdd5b...), mmproj-Q8_0 (2505920c...), Q4_0-selfbuilt (696760740e...); llama-server 7730; `brew info llama.cpp`: 7730 -> stable 1.1.0 available.
- The meept supervisor's OWN llama-server on 50682 + speech.cpp TTS on 8002/8003 processes must NOT be restarted or killed.

## Verified Anchors
- /tmp/d1-quant.log, prior probe: `POST /v1/systemone -> 404 not_found_error` on 7730
- llama.cpp PR #30110 (merged Oct 7 2026, commit 88dcc46) — endpoint source

## Interface Contracts (From Parent)
Exposes: verified C1 (live request/response transcript pasted in report) + `llama-server --version` post-upgrade. Consumers: 02, 03, 07.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Pre-stage (no upgrade): record pre-version, write /tmp/d1-verify.sh (start server on 8005 with Q4_K_M, poll health, POST the noul from C1, print JSON, kill) | Create: /tmp/d1-verify.sh | bash -n /tmp/d1-verify.sh | — | script ready | Given brew; When owner approves; Then one command does it |
| T2 | STOP: report "awaiting owner: brew upgrade llama.cpp" | — | — | — | — | halt turn, return report |
| T3 (post-approval re-dispatch) | run `brew upgrade llama.cpp` (approved), new version check, bash /tmp/d1-verify.sh | — | script exit 0 | pre-upgrade: 404 | green: answers.noul JSON captured | Given upgraded bottle; When C1 POST; Then 200 + probability float |
| T4 | If endpoint path/schema differs from C1: capture the REAL request/response into the report and flag the C1 addendum (do not rewrite master) | — | — | — | reported | — |

## Self-Verification Checklist
- [ ] No other llama-server processes touched (verify pgrep before/after)
- [ ] Report includes both version strings + raw decision JSON
**DO NOT COMMIT.**

## Completion Report Format
1. Files touched 2. verify output 3. Deviations / C1 addendum if schema differs

## Review Checklist (For Review Agent)
- [ ] Owner approval actually present for the upgrade line before T3 ran

Output: APPROVED or gaps.

## Notes
If brew upgrade is refused/drifts (bottle lag), fallback approved path:
build from source (`brew install --HEAD llama.cpp` or git build) — still an
owner decision; report options, don't pick.
