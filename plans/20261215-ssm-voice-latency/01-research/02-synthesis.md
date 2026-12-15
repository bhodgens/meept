# Synthesis - decision doc leaf (docs)

> **For the implementing agent:** read the three sibling reports plus
> this brief. Write exactly ONE output file. Do NOT commit. Do NOT
> modify source files. Working directory: /Users/caimlas/git/meept.

## Meta

- **Parent:** ../master.md
- **Scope:** Merge the three Phase-0 reports into one decision doc with
  per-leg verdicts and a ranked action list.
- **Dependencies:** the three REVIEWED reports in this directory.
- **Estimated Context:** ~60K (three reports ~70K chars total + brief)
- **Budget:** wall 15m | tool calls 20 | thinking full
- **Concurrency Group:** B

## Goal

Write `02-synthesis-report.md` in this directory:

1. **Answer the owner question up front** (one paragraph, plain): are
   SSMs useful for meept voice call response latency? Expected answer
   from reports: NO for response latency (they are 1.1-1.9x slower at
   short context); YES only for concurrent-call capacity (Granite-4.0-
   H-Tiny trial) and long-call memory - capacity, not speed.
2. **Where the latency actually goes** (cite report 01 rows): endpoint
   wait 500 + whisper cold start 350 + confirm window 900 (+re-arms) +
   LLM TTFT + supervisor 400 + TTS first audio 370 = the serial chain.
   The top terms are WAIT-state plumbing, not model decode.
3. **Ranked action list** (merged from report 01 ranks + report 03
   cross-leg table), each: action | legs | expected ms | risk | config
   vs code | evidence pointer. Config-only free wins first (whisper
   server, Deepgram endpoint + Flux eager EOT, context warm, router
   timeout, smart-turn fixtures path, haru warm instance).
4. **Model-swap menu** (report 03): per leg, the top candidates and
   their integration cost - for owner selection, not auto-approved.
5. **OPEN QUESTIONs** consolidated (one table, all 15+ from the three
   reports), each with what measurement or probe would close it.
6. **Recommended next step** - a measurement/probe plan, NOT
   implementation: which config flips to stage in scratch first, what
   to A/B, and expected delta measurement method.

Rules: cite report row numbers / doc paths for every claim; no new
unsourced numbers; honest negatives stay verdicts (NO-GO is a valid
outcome); hyphens not em-dashes in prose.

## Tasks

| Task | Objective | Verify |
|------|-----------|--------|
| S1 | Owner-question answer paragraph | cites reports 01+02 |
| S2 | Latency-budget breakdown | cites report 01 seam rows |
| S3 | Ranked action list | merges 01 ranks + 03 table |
| S4 | Model-swap menu | cites report 03 sections |
| S5 | OPEN QUESTION consolidation | table with closing probes |
| S6 | Next-step probe plan | no implementation dispatches |
