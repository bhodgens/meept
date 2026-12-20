# CompactionBench / APEC — Technical Findings for Agent-Harness Implementers

**Paper:** "Benchmarking Long-Horizon Agent Context Compaction with CompactionBench" — Liu, Qiu, Goiri, Zhou, Fonseca, Bianchini, Lai, Choukse (UIUC + Microsoft Azure Research), preprint. Three contributions: (1) production characterization of compaction over 13.5M GitHub Copilot agentic coding sessions (3.2M users, 760.5M LLM calls, June 2026, VS/VS Code); (2) CompactionBench, a repeated-compaction benchmark built from repository release histories; (3) APEC, an asynchronous progressive compaction mechanism.

## 0. Executive summary

- Compaction is rare but dominant: **7.8%** of production sessions trigger it, and those sessions account for **44.2% of total token consumption** (44.9T prompt tokens total).
- Synchronous compaction is on the critical path: median **22% of turn execution time** (P90 ≈ 34%) and it collapses prefix-cache hit rate from **99.0% → 27.0%** (median drop **57.8 pp**; 34.3% of events erase >90% of cache hits).
- APEC moves summarization off the critical path and appends summaries to a stable, append-only prefix: **77.95%** task accuracy (+8.66 pt over Sync-H), **−25.3% total cost** vs Sync-H, **−9.6% end-to-end time** vs Sync-L, cache hit after compaction **31.3% vs 7.4–9.0%** for monolithic (3.5–4.2×).
- Implementation surface is small: token counting, one background summarization job handle, an append-only summary prefix, two thresholds (**τsoft = 50%, τhard = 90%**). Summarization itself is a black box.

---

## 1. Methodology 1 — Synchronous monolithic compaction (production baseline, Algorithm 2)

**(a) Mechanism.** When the context crosses a static threshold, the harness issues an LLM call that summarizes the *entire* accumulated history, then rebuilds the prompt as `[sysPrompt, summary, tail]` where `tail` is the most recent raw history fitting the remaining budget. This blocks the next foreground LLM call and replaces the cached prefix wholesale, forcing a cache-cold prefill.

**(b) Algorithm (their Algorithm 2, faithful):**

```
1: procedure SYNCCOMPACTCHECK(msg)
2:   if COUNTTOKENS(msg) < threshold then
3:     return msg
4:   end if
5:   summary ← SUMMARIZE(msg, Scap)
6:   H ← max(0, B − COUNTTOKENS(summary))
7:   tail ← RECENTTAIL(msg, H)
8:   return [sysPrompt, summary, tail]
9: end procedure
```

It runs inside the agent loop (their Algorithm 1): `AGENTLOOP` calls `SYNCCOMPACTCHECK(msg)` before every `CALLLLM(msg)` when mode = SYNC.

**(c) Harness-side implementation surface.** State: none beyond the message list. Trigger: checked before each LLM call against a static threshold. Budgets: `Scap` caps summary output; the tail allowance is recomputed per event as `H = max(0, B − COUNTTOKENS(summary))`. In the paper's harness (OpenClaude, Codex-style): trigger at `(400K context − 128K output) × ρ`, with ρ = 90% (Sync-H) or 50% (Sync-L); `Scap = 20K`, `B = 40K` (so H ≤ 20K).

**(d) Quantitative evidence (production traces, June 2026 Copilot).**
- Trigger utilization is heterogeneous — pronounced peaks near **50%, 65–66% (overall median 66%), 80%, and near-100%** of the model limit, reflecting a mixture of model-specific rules.
- Median compaction consumes **22% of total turn execution time**; P90 ≈ 34%.
- Median cache hit rate **99.0% before → 27.0% after** compaction; median cache-hit drop **57.8 pp**; 34.3% of events erase >90% cache hit rate; ~21% nearly empty the cache.
- Median prompt-token drop **72.9%** (P25–P75: 58–81%; 6.1% of events drop ≥90%).
- In the CompactionBench eval (GPT-5.6 Sol): Sync-H accuracy 69.29%, $21.93 total cost, 34.008M input tokens; Sync-L accuracy 73.04%, $18.54, 22.864M input tokens; post-compaction cache hit only **7.4% (Sync-H) / 7.6% (Sync-L)** — essentially only the system prompt stays cached.

**(e) Risks/limits.** Blocking latency on the critical path; total KV-cache invalidation per event; aggressive rewriting (72.9% median token drop) risks information loss; trigger thresholds are static and model-specific, so one global constant misfires across models. Low trigger ratios (Sync-L) improve accuracy/cost but triple compaction frequency (3.35 vs 1.10 events/trial) and multiply foreground stall time (176.8 s vs 60.0 s per trial).

---

## 2. Methodology 2 — APEC: asynchronous progressive compaction (Algorithm 3)

**(a) Mechanism.** Inspired by LSM trees. Instead of rewriting all history into one summary, APEC partitions history into contiguous segments; each segment exists either as raw messages (active tail) or as its summary (append-only **prefix list**). When total tokens reach an early threshold **τsoft**, the runtime snapshots a segment and launches summarization **in the background** (using the existing prefix as context for the summary call); the foreground agent keeps running on the unmodified context. When the background job reports READY, the summary is appended to the prefix and the tail is reset to only messages created after the snapshot (`snapEnd`). The prefix is append-only, so its KV-cache entries remain valid across compaction boundaries. **Prefix-list epoch behavior:** summaries accumulate in the prefix until `COUNTTOKENS(prefix) ≥ τsoft`; APEC then *stops launching background compactions*, lets context grow to τhard, performs one **synchronous full compaction**, sets `prefix ← [summary]`, and starts a **new append-only epoch** (accumulated-summary cap fixed at 136K in experiments).

**(b) Algorithm (their Algorithm 3, faithful reproduction):**

```
Algorithm 3 APEC.
 1: work ← NONE; prefix ← []
 2: procedure ASYNCCOMPACTCHECK(msg)
 3:   tokens ← COUNTTOKENS(msg)
 4:   if work.status = READY then
 5:     prefix ← prefix ∥ work.summary
 6:     tail ← msg[work.snapEnd+1 ..]
 7:     work ← NONE
 8:     return [sysPrompt, prefix, tail]
 9:   end if
10:   if tokens ≥ τhard then
11:     summary ← SUMMARIZE(msg, Scap)
12:     Hreset ← max(0, B − COUNTTOKENS(summary))
13:     tail ← RECENTTAIL(msg, Hreset)
14:     prefix ← [summary]; work ← NONE
15:     return [sysPrompt, prefix, tail]
16:   end if
17:   if tokens ≥ τsoft
        and COUNTTOKENS(prefix) < τsoft
        and work = NONE then
18:     (segment, tail, snapEnd) ← SPLITFORCOMPACTION(msg, prefix, H)
19:     work ← ASYNCSUMMARIZE(prefix, segment, Scap)
20:     work.snapEnd ← snapEnd
21:   end if
22:   return msg
23: end procedure
```

`SPLITFORCOMPACTION` leaves up to H tokens of recent raw history *outside* the summarized segment; the apply step (lines 5–6) additionally preserves all messages generated after the snapshot. Lines 10–16 are the synchronous fallback when the background work hasn't landed before τhard.

**(c) Harness-side implementation surface.**
- **State:** (i) `prefix` — ordered, append-only list of summary blocks; (ii) `tail` — raw messages after `snapEnd`; (iii) `work` — a background-job handle with `status` (RUNNING/READY), `summary`, and `snapEnd` (message index at snapshot time). In an append-only message store, `snapEnd` is just a sequence ID — no copies needed.
- **Trigger:** `ASYNCCOMPACTCHECK` invoked before *every* LLM call in the agent loop (Algorithm 1 lines 3–7: mode SYNC → SyncCompactCheck, else → AsyncCompactCheck). Conditions: apply-if-READY first, then τhard fallback, then τsoft start (guarded by prefix < τsoft and at most one in-flight job).
- **Thresholds:** **τsoft = 50%, τhard = 90%** of the trigger budget `(contextLimit − outputLimit) × ρ` — i.e., 136K and 244.8K tokens for a 400K/128K model. τsoft trades preparation slack vs compaction frequency: lower = more slack but more triggers; higher = fewer triggers but risk of falling onto the critical path (the τhard fallback).
- **Budgets:** `S` = actual summary-output tokens; `Scap` = configured output cap (default **20K**; 40K ablated); `H` = retained raw-tail token budget, excluding summaries (default **≤ 20K**, ablated 20/40/60K); `B` = combined budget for one new summary + its raw tail (**B = 40K**), excluding the fixed prefix, earlier immutable summaries, and post-snapshot growth. A filled reconstruction satisfies `B = Sret + H`. Synchronous reconstruction derives `H = max(0, B − Sret)`; progressive compaction controls H independently. `Lsnap` = snapshot size (must satisfy `Lsnap > S`; 60K in the cost-model example).

**(d) Quantitative evidence.** CompactionBench: 8 release transitions across 4 repos (Conan, Dask, DVC, Pydantic; 315 changelog items), GPT-5.6 Sol, 5 trials/task. APEC vs baselines:
- Accuracy: **APEC 77.95%** > PEC 76.74% > Sync-L 73.04% > Prune-H 72.40% > Prune-L 71.52% > Async-L 70.70% > Sync-H 69.29%.
- Total cost: **$16.37** vs Sync-H $21.93 (−25.3%; abstract states "up to 25.4%"), Sync-L $18.54, Async-L $18.30; PEC lowest at $14.75.
- Input tokens: **22.627M** vs Sync-H 34.008M (−33.5%).
- Time: **27.82 min** (−9.6% vs Sync-L's 30.77; −6.9% vs blocking-progressive PEC's 29.89). Prune-H is fastest (25.55) but worse accuracy/cost.
- Compaction cost: **$0.70** vs $2.68 (Sync-L), a **73.8% reduction**, at comparable trigger count (2.90 vs 3.35 per trial). **85.34% of compaction time overlapped** with foreground execution (Async-L: 98.65%, but no progressiveness).
- Cache hit at compaction boundaries: before ≈ 97.5–99.1% for all; after: Sync-H 7.4%, Sync-L 7.6%, Async-L 9.0%, Prune-H 7.6%, **PEC 33.0%, APEC 31.3%** — a 3.5–4.2× improvement.
- Model sensitivity (GPT-5.4): APEC 60.88% acc vs Sync-H 56.70; APEC 31.729M input vs 42.706M; cost $40.64 vs $41.06; overlap 94.78%.
- Sensitivity (Scap × H, summary-prefix cap 136K): **Scap=40K/H=20K best — 85.81% acc, $14.65, 69.6 min**; Scap=20K/H=40K 78.93%/$15.76; worst Scap=40K/H=60K 68.36%. Most configs still beat Table 3 baselines.
- Analytical cost model (closed form, Eq. 1): representative case S=6K, Scap=20K, B=40K, H=34K, N=500, g=1K, b=4K, T=240K, Lsnap=60K, ℓ=2, prices (πpf, πhit, πdec) = ($5, $0.5, $25)/M → ∆C = **$8.07** ($46.50 sync vs $38.43 APEC, 17.4% saving). Positive ∆C favors APEC; started (ma(0)) vs applied (ma(ℓ)) counts are distinct, so summaries finishing after the workload ends are still charged.

**(e) Risks/limits.**
- Post-compaction cache hit is still only ~31% — each summary append still invalidates the tail region; the win is partial, not total.
- The summary prefix itself consumes context; once it hits τsoft you're forced back into a *synchronous* full compaction (epoch rollover). Sessions with very long horizons pay this repeatedly.
- If background summarization is slower than foreground growth, execution degrades to the τhard blocking path — τsoft must leave enough slack for the slowest realistic summarization latency.
- One in-flight job (`work = NONE` guard) serializes summarization; overlapping segments are left as future work.
- Summary quality is a black box: APEC assumes a competent summarizer; information loss risk is inherited from the operator. APEC is orthogonal/composable with better compression operators (e.g., pruning, learned compression).
- Cost model assumes constant growth g, filled budgets, call-aligned triggers, full cache retention, single epoch; real workloads violate these (variable tool output, cache eviction, retries).
- Evaluation is one harness (OpenClaude) and one model family (GPT-5.6 Sol, GPT-5.4) at extra-high reasoning; results may shift with other operators/models. CompactionBench itself will need longer tasks as context windows grow (1M-window heavy tasks still compact, but margin shrinks).

---

## 3. Extracted reference data

**Exact threshold values.** τsoft = 50%, τhard = 90% (of `(contextLimit − outputLimit)`; 400K−128K = 272K budget → 136K / 244.8K). Baselines: Sync-H/Prune-H at 90%, Sync-L/Prune-L/Async-L/PEC/APEC at 50%. Production trigger peaks: ~50%, 65–66% (median 66%), 80%, ~100% — evidence that real harnesses use multiple model-specific thresholds, so expose ρ as config, not a constant.

**Budget notation.** `S` actual summary tokens; `Scap` configured summary output cap (20K default); `H` retained raw-tail budget (excludes summaries; ≤20K default); `B` combined summary+tail budget (40K; `B = Sret + H` when filled); `Lsnap` snapshot size (> S); `b` fixed initial prefix; `g` per-call growth; `T` sync trigger point; `ℓ` calls between snapshot and apply; `πpf/πhit/πdec` uncached/cached/output prices. Accumulated-summary (prefix) cap: 136K.

**Prefix-list epoch behavior.** Append summaries to `prefix`; block new background jobs when `|prefix| ≥ τsoft`; at τhard do one sync full compaction, `prefix ← [summary]`, begin a new append-only epoch. Within an epoch the prefix's KV-cache entries stay valid; each summary append invalidates only the tail.

**"Harness-agnostic" means:** APEC is a drop-in *policy around the agent loop* — it only requires (1) a hook before each LLM call, (2) token counting, (3) the ability to run one summarization request asynchronously, (4) prompt assembly as `[sysPrompt, prefix-list, tail]`. It does not modify the summarizer (treats it as a black box), the tools, the model API, or the serving stack, and is complementary to agent-serving systems (Pythia, Parrot, CacheTTL, Continuum) that optimize execution/caching below the harness. The paper demonstrates this by implementing it inside one harness (OpenClaude) exactly as Codex-style harnesses structure compaction.

**Mapping to a Go daemon with an append-only SQLite message tree + per-turn goroutines:** store `prefix` as a list of summary message rows and `snapEnd` as the row ID at snapshot time (no physical rewrite — messages stay append-only, only the *view* changes); run the summarizer in a goroutine at τsoft and poll/complete it at the next loop iteration (READY check); guard `work` per session (one in-flight job); keep the τhard synchronous fallback as the correctness floor; keep the feature opt-in by default initially, with ρ/Scap/H/τsoft/τhard as config. The biggest faithfulness risks: forgetting the post-snapshot message preservation on apply (line 6), and letting the prefix exceed τsoft without triggering the epoch rollover.
