# Attention-Proxy Spike — Research Leaf

> **For the implementing agent:** You are the SPIKE implementer. Deliverable
> = a verdict + evidence + a /tmp harness. NO production code. NO commits.
> NO repo file changes outside this leaf's own notes (which stay in /tmp).
> Local model runs allowed on existing binaries/models only; downloading
> ANYTHING requires the user's explicit OK — if the right model is absent,
> STOP and report that as the verdict-blocking fact.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Prove or refute: per-message-block attention statistics are
  harvestable TODAY on this machine (Mac M2 Ultra, /Volumes/LLMs models,
  existing llama.cpp/MLX installs) for a 0.6-1B model over a rendered
  agent turn, mappable to block boundaries.
- **Dependencies:** branch 05 COMPLETE (the seam this would feed)
- **Estimated Context:** 70K + local runs
- **Budget:** wall 40m | calls 150 | thinking full
- **Budget exceptions:** bounded local model runs (~10m each; declare each
  run in the report)
- **Concurrency Group:** A (branch runs alone)

## Goal

Answer three questions with artifacts (all under /tmp/meept-ctx-spike/):

1. CAN: does an existing local inference path emit (or let you extract)
   attention weights per token for a small model on this machine — via
   llama.cpp server flags, an MLX hook script, or another existing binary?
2. MAPPING: can harvested token attention be aggregated to MESSAGE-BLOCK
   boundaries (the rendered turn's messages) with the tokenizer's
   offset map?
3. COST: wall time + memory for one turn replay (target: <10s and <4GB
   for a ~4K-token turn on the M2 Ultra).

Verdict rule: PASS = all three answered yes with artifacts. PARTIAL =
CAN+MAPPING yes but cost too high — verdict FAIL with the cost table
(the orchestrator decides whether cost is acceptable; default FAIL).
Any answer requiring an INSTALL or DOWNLOAD = that item is NO (user
rule); record what would be needed.

## Context (machine facts)

- Mac M2 Ultra 64GB; models live at /Volumes/LLMs (inventory them first:
  ls /Volumes/LLMs — find any 0.5-2B GGUF or MLX model; Qwen2.5/Qwen3
  0.5B-1.5B class preferred; a 1-3B fallback is acceptable for the
  spike with a note).
- Existing binaries: check `which llama-server llama-cli`; check for MLX
  (`python3 -c "import mlx.core"`; mlx_lm presence). Do NOT install.
- llama.cpp attention output: inspect the LOCAL build's help
  (`llama-server --help 2>&1 | grep -i attn`) — flag names vary by
  build date; also check llama-cli. If the local build lacks
  attention-output, that path is NO (do not rebuild — that is an
  install-class action).
- MLX path: a small python script loading the model with
  einsum/attention capture (mlx exposes attention in
  nn.layers.attention — you can wrap/capture per-layer attention by
  hooking the module call). This likely works WITHOUT installs if
  mlx + mlx_lm import.
- Block mapping: tokenize the rendered turn with the SAME tokenizer the
  model uses; aggregate token attention into per-message spans by char
  offsets (chars->tokens via the tokenizer's offsets or a running count).

## Verified Anchors

- /Volumes/LLMs — model inventory (list at run time; cite what you found)
- Local binaries: llama-server/llama-cli/MLX presence (cite versions)
- Report methodology 1c: layer band 0.33-0.83 of depth (fraction rule)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- /tmp/meept-ctx-spike/ containing: spike_report.md (verdict + evidence
  + numbers), harvest harness (script(s)), sample outputs (attention
  matrices / block-score JSON for at least 2 turns), cost table.
- Nothing in the repo.

### What This Leaf Consumes

- Local binaries/models; a rendered sample turn (synthesize one —
  system + 6 messages incl. 2 tool results with file content).

## Tasks

| Task ID | Objective | Output | Verify | RED reason | PASS state |
|---------|-----------|--------|--------|------------|------------|
| T1 | Inventory: list local models (0.5-3B class) + binaries (llama.cpp flags re attention, MLX import) — record versions | spike_report.md section 1 | ls outputs captured | n/a | inventory recorded |
| T2 | CAN: extract per-token attention for one short prompt via the best available path (try llama.cpp flags; else MLX hook). Artifact: raw attention dump (shape [layers x tokens] or [heads x tokens] for the chosen band) | /tmp/meept-ctx-spike/attn_dump.npz|json + script | dump exists; shapes recorded | no install allowed => item NO if blocked | dump present |
| T3 | MAPPING: aggregate to message blocks (>=4 blocks) via tokenizer offsets; emit block_scores.json (block idx -> mean attention over chosen band); sanity: the block containing the final user question should rank top-3 on a coherent turn (attention sanity check) | block_scores.json + mapper script | scores file valid json; sanity pass/fail recorded | mapping impossible | scores + verdict |
| T4 | COST: time + peak memory for a ~4K-token turn replay (time + /usr/bin/time -l or resource module); table for 1 run + note on stability | spike_report.md cost table | numbers recorded | n/a | table present |
| T5 | VERDICT: PASS / PARTIAL / FAIL per the rule; one paragraph evidence; what production integration would need (package shape, wiring point: replace-discard lane feeding C8 importance seam) | spike_report.md final section | orchestrator review | n/a | verdict recorded |

## Self-Verification Checklist

- [ ] All artifacts under /tmp/meept-ctx-spike/ (nothing in the repo)
- [ ] Every local run declared (command + duration)
- [ ] No installs, no downloads, no network fetches of models/code
- [ ] Verdict follows the rule; evidence paragraphs cite file paths

**DO NOT COMMIT. Nothing lands in the repo from this leaf.**
**Discovered issues:** report every NEW problem found with evidence.

## Completion Report Format

1. Verdict (one line) + the three answers (CAN/MAPPING/COST);
2. Artifact paths; 3. Runs declared; 4. Blockers named (installs needed,
absent models) if any.

## Review Checklist (For Orchestrator)

- [ ] Verdict justified by artifacts (run one harness command yourself
      as spot-check)
- [ ] User rules honored (no install/download; local only)
- [ ] PASS => 01/02 dispatchable; FAIL => branch closure text drafted

Output: APPROVED (verdict accepted) or gaps.

## Notes

- gpt-oss/Qwen GGUFs at /Volumes/LLMs: the paper validated Qwen3-0.6B
  and cross-family gpt-oss — any small model is fine for the spike;
  production model choice is OPEN-QUESTIONS Q1 (user decides later).
- If BOTH llama.cpp and MLX lack attention export, the honest verdict is
  FAIL with "requires upstream feature or a Go GGUF inference dep" —
  name the exact upstream issue/flag so the user can decide.
