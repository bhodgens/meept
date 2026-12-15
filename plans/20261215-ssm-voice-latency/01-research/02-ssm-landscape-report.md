# SSM landscape scan - voice-agent fit (meept voice sidecar)

> Research output artifact, not a dispatchable leaf. **Budget:** inherited from its brief. Do NOT commit - the orchestrator handles all git operations.


**Date:** 2026-12-15
**Leaf:** `plans/20261215-ssm-voice-latency/01-research/02-ssm-landscape.md`
**Question:** can a state space model (SSM: Mamba/Mamba-2, RWKV, xLSTM,
linear-attention hybrids) serve as the dialogue brain of the meept voice
sidecar TODAY, and would it cut call response latency?
**License rule applied:** GPL/AGPL fine as subprocess deps, never linked into
shipped binaries (owner rule). All models below are served as separate
processes (llama.cpp / MLX / vLLM), so permissive *model-weight* licenses are
what matter; AGPL *inference code* (e.g. NX-AI's early xlstm repo, see xLSTM
section) stays process-isolated and is acceptable under this rule.

---

## 1. Family survey

### 1.1 Mamba / Mamba-2 (pure SSM)

- **Servable open weights:** original Mamba/Mamba-2 research checkpoints
  (130M-2.8B, paper 2023-2024, e.g. Mamba2-780M used in benchmarks below)
  exist but are base models, not instruction/chat models. No official
  chat-tuned Mamba-2 model with tool calling exists.
- **Hybrid Mamba-2/attention models ARE servable and current** (see Granite
  4.0, Falcon-H1, Qwen3-Next below) - these are the practical form of
  "Mamba" in 2025-2026.
- **Stacks:** llama.cpp has native Mamba-2 support (initial PR
  https://github.com/ggml-org/llama.cpp/pull/9126, completed via the hybrid
  recurrent cache and merged in the Granite Four PR #13550 on 2025-07-11,
  https://github.com/ggml-org/llama.cpp/pull/13550); Falcon-Mamba GGUF runs
  in llama.cpp since 2024-08-21 (PR https://github.com/ggml-org/llama.cpp/pull/9074).
  vLLM v1 mamba2 support merged 2025-06-18 (PR
  https://github.com/vllm-project/vllm/pull/19327); the SSM-in-v1 effort is
  still RFC-tracked with prefix-caching and spec-decode open
  (https://github.com/vllm-project/vllm/issues/17140, updated 2026-06-26).
- **Tool calling:** none for pure-Mamba checkpoints. (No official tool-tuned
  Mamba model found as of this scan.)
- **License (pure research weights):** Apache-2.0 (state-spaces/mamba org on
  HF). Falcon-Mamba-7B is a notable pure-Mamba servable chat model under the
  TII Falcon-Mamba License 2.0 (custom, Apache-based + attribution + AUP;
  https://falconllm.tii.ae/falcon-mamba-7b-terms-and-conditions.html, Aug
  2024; GGUF at https://huggingface.co/tiiuae/falcon-mamba-7b-Q4_K_M-GGUF).

### 1.2 RWKV (v6 / v7 "Goose")

- **Servable open weights:** yes. RWKV-7 Goose World3: 0.19B, 0.4B, 1.5B,
  2.9B, Apache-2.0, released 2025-03 (paper
  https://arxiv.org/abs/2503.14456, v2 dated 2025-03-30; weights
  https://huggingface.co/RWKV/RWKV7-Goose-World3-2.9B-HF). Sizes top out at
  2.9B - there is no 7B+ official RWKV-7 chat model.
- **Stacks:** llama.cpp RWKV-7 support merged 2025-03-17 (PR
  https://github.com/ggml-org/llama.cpp/pull/12412; CPU/CUDA/SYCL/Vulkan/
  Metal). Community GGUF conversions exist (e.g.
  https://huggingface.co/Mungert/RWKV7-Goose-World3-2.9B-HF-GGUF) with a
  2025-07-25 report of degraded output on a 2.9B Q4_K build in that repo's
  discussions - treat GGUF quality as unverified. vLLM: a full RWKV-7 v1
  implementation (PR https://github.com/vllm-project/vllm/pull/41060,
  created 2026-04-27) was **closed unmerged on 2026-07-01** because the
  checkpoints get too few downloads - RWKV-7 is NOT in mainline vLLM.
  MLX: no first-class RWKV support found.
- **Tool calling:** no official RWKV-7 instruct/tool-calling model. The
  distilled ARWKV-R1-7B (https://huggingface.co/RWKV-Red-Team/ARWKV-R1-7B)
  is a reasoning distill of Qwen2.5/DS-R1, not a tool-calling agent model.
  OPEN QUESTION: whether any community RWKV-7 fine-tune does reliable tool
  calls at <=3B.
- **License:** Apache-2.0 (models and code, per the RWKV-7 paper and HF
  card) - clean under the owner rule.
- **Latency data point (community/vendor bench, from the merge PR):**
  ARWKV-7B F16 on an RTX 4090 measured pp512 = 8105 tok/s prefill, tg128 =
  50.6 tok/s decode - described as "way faster than RWKV v6 7B when
  prefilling (still a bit slower than Qwen2.5 7B)" (PR
  https://github.com/ggml-org/llama.cpp/pull/11452, comment 2025-01). That
  is: even RWKV-7 prefill does not beat a tuned transformer at short
  context in llama.cpp.

### 1.3 xLSTM (NX-AI)

- **Servable open weights:** one: xLSTM-7B, released 2025-03-17, pretrained
  on ~2.3T tokens, base (completion) model only, no instruct/chat tune
  (https://huggingface.co/NX-AI/xLSTM-7b;
  https://www.nx-ai.com/en/news/xlstm-7b-nxai-releases-its-new-xlstm-7b-model).
- **Stacks:** PyTorch + NX-AI Triton kernels (mlstm_kernels) only. **No
  llama.cpp / GGUF support** - a third-party support scan of llama.cpp
  v0.6.0 (2026-10) lists xLSTM as NOT supported
  (https://github.com/here-be-dragons-ai/sovereign-models/issues/7,
  updated 2026-10-11); an ollama request has been open since 2025-02-22
  (https://github.com/ollama/ollama/issues/9293). Community MLX port
  ("xLSTM-metal") is linked from the NX-AI README as community-driven,
  not production-verified (https://github.com/NX-AI/xlstm).
- **Tool calling:** none (base model only).
- **License:** weights under the NXAI Community License (Llama-3-style,
  free under EUR 100M annual revenue, attribution "Built with technology
  from NXAI" required for redistributed products;
  https://huggingface.co/NX-AI/xLSTM-7b/blob/main/LICENSE, dated Linz
  2024-12-12). The official xlstm *code* repo is Apache-2.0 today
  (https://github.com/NX-AI/xlstm) but was AGPL-licensed historically
  (per https://github.com/huggingface/transformers/issues/27011 comment,
  2024-06-04) - under the owner rule, keep any xLSTM runtime as a separate
  process, never linked.
- **Verdict-relevant fact:** a 7B F32-only checkpoint (~30 GB) with no
  llama.cpp/MLX path makes xLSTM practically unservable in the meept stack
  today.

### 1.4 Liquid LFM2 / LFM2.5 / LFM3 (hybrid conv + gating + attention) - ALREADY IN THE ROSTER

- **Servable open weights:** yes, and this is the family meept already uses
  (LFM2 d1-3B as voice supervisor decision model). LFM2 released 2025-07-10
  (0.35B/0.7B/1.2B + later 2.6B/4B/8B/19B variants; blog
  https://www.liquid.ai/blog/liquid-foundation-models-v2-our-second-series-of-generative-ai-models).
  LFM2.5 followed in 2026 (per Liquid's own note on the LFM2 blog page:
  "In 2026 we released ... LFM2.5"), including 8B-A1B and 24B-A2B MoE.
  Current model matrix: https://docs.liquid.ai/lfm/models/complete-library
  (page dated 2026-12-11).
- **Stacks:** the best-covered SSM-adjacent family in meept's runtimes.
  llama.cpp first-class (GGUF, official `LiquidAI/*-GGUF` repos), MLX
  official (`LiquidAI/*-MLX` repos), plus vLLM/SGLang/ONNX per the docs
  matrix (https://docs.liquid.ai/lfm/models/complete-library).
- **Tool calling:** yes, uniquely among SSM families at <=1.2B:
  LFM2-1.2B-Tool (https://huggingface.co/LiquidAI/LFM2-1.2B-Tool) with
  Pythonic-call format and official llama.cpp tool-handling support merged
  2025-10-27 (PR https://github.com/ggml-org/llama.cpp/pull/16763, which
  adds system-prompt tool rendering and optional JSON-schema forcing).
- **License:** LFM Open License v1.0 - Apache-2.0-based with a USD $10M
  annual-revenue commercial threshold (attribution, no copyleft;
  https://www.liquid.ai/lfm-license). Fine for the owner's use; not
  GPL/AGPL at all.
- **Audio extension:** LFM2-Audio-1.5B released 2025-10-01 (blog
  https://www.liquid.ai/blog/lfm2-audio-an-end-to-end-audio-foundation-model,
  vendor-claimed end-to-end voice latency "under 100 ms"); LFM2.5-Audio-1.5B
  (https://huggingface.co/LiquidAI/LFM2.5-Audio-1.5B) with llama.cpp GGUFs;
  LFM3-Audio-2B current (see section 3). Details in section 3.

### 1.5 Newcomers 2025-2026 (hybrid SSM/attention, the serious contenders)

- **IBM Granite 4.0 (released 2025-10-02, Apache-2.0).** Hybrid Mamba-2 /
  transformer (9:1), MoE: H-Small 32B(9B active), H-Tiny 7B(1B active),
  H-Micro 3B dense, plus pure-transformer twins (Granite-4.0-Micro, -1B)
  for runtimes that lack hybrid support. Announced with full optimized
  support in vLLM 0.10.2 and Transformers; supported but "work to fully
  optimize throughput ... still ongoing" in llama.cpp and MLX
  (https://www.ibm.com/new/announcements/ibm-granite-4-0-hyper-efficient-high-performance-hybrid-models;
  model table https://www.ibm.com/granite/docs/models/granite4-0).
  Tool calling: yes - "Granite 4.0 Small achieving industry-leading results
  in key agentic tasks like instruction following and function calling"
  (vendor-claimed, https://www.ibm.com/granite/docs/models/granite4-0).
  Vendor-claimed efficiency: "over 70% reduction in RAM ... long inputs and
  multiple concurrent batches" and "2x faster inference" vs similar
  transformers (https://www.ibm.com/granite/docs/models/granite4-0) -
  vendor-claimed, and the 2x is for long-context/multi-session scenarios.
  H-Tiny (7B total, 1B active) is the interesting cascade candidate on
  socrates (V100/3060) IF llama.cpp hybrid-Mamba2 throughput is adequate.
- **Falcon-H1 (TII, released 2025-05-21, sizes 0.5B/1.5B/1.5B-Deep/3B/7B/
  34B).** Parallel attention + Mamba-2 heads per block, 256K context,
  GGUFs published. llama.cpp integration 2025-07-09, MLX 2025-09-22,
  SGLang 2025-10-02 (news list: https://github.com/tiiuae/Falcon-H1).
  Tool calling: instruct models have tool-call chat templates, but a
  2025-05-31 HF discussion reports broken function calling via vLLM
  parsers at that date (https://huggingface.co/tiiuae/Falcon-H1-1.5B-Instruct/discussions/1)
  - OPEN QUESTION whether H1 tool calling works reliably in llama.cpp today.
  License: blog says "permissive license based on Apache 2.0"
  (https://falcon-lm.github.io/blog/falcon-h1/, 2025-05-20); the site links
  the TII Falcon terms (https://falconllm.tii.ae/falcon-terms-and-conditions.html).
- **Qwen3-Next (Alibaba, released 2025-09-11/12, Apache-2.0).** 80B-A3B:
  3:1 Gated DeltaNet (linear attention) : gated full attention + ultra-sparse
  MoE (3B active) + multi-token prediction. >10x throughput vs Qwen3-32B
  beyond 32K context (vendor-claimed,
  https://www.alibabacloud.com/blog/qwen3-next-a-new-generation-of-ultra-efficient-model-architecture-unveiled_602536,
  2025-09-12). Full vLLM support announced 2025-09-11
  (https://vllm.ai/blog/2025-09-11-qwen3-next). Too big for meept local
  hosts; relevant only as evidence the linear-attention direction is now
  mainstream.
- **Kimi Linear (Moonshot AI, released 2025-10-29/30).** 48B total / 3B
  active MoE, Kimi Delta Attention (fine-grained gated delta rule) : MLA
  at 3:1, 1M context. Repo MIT
  (https://github.com/MoonshotAI/Kimi-Linear); weights
  https://huggingface.co/moonshotai/Kimi-Linear-48B-A3B-Instruct (license
  listed as MIT per https://sebastianraschka.com/llm-architecture-gallery/models/kimi-linear-48b-a3b/).
  Vendor-claimed: KV cache down up to 75%, decoding throughput up to 6x at
  1M-token context; TPOT 1.84 ms vs 11.48 ms for MLA at 1M tokens
  (https://arxiv.org/html/2510.26692, v2 dated 2025-11-01). vLLM kernels
  open-sourced in flash-linear-attention. Again far above meept local size;
  no small dense variant released.

**Survey bottom line:** the only SSM-family models that are (a) servable in
meept's stacks (llama.cpp + MLX), (b) <=8B, (c) chat/tool-capable today are
the Liquid LFM2/2.5 family (already in the roster), IBM Granite-4.0-H-Tiny/
H-Micro, and possibly Falcon-H1-3B/7B. Pure Mamba and RWKV-7 lack chat+
tool variants; xLSTM lacks runtimes.

---

## 2. Latency mechanism analysis: where an SSM would and would not cut voice latency

The three latency terms, with cited numbers:

**(a) Time-to-first-token on SHORT voice turns.** A voice turn is a short
prompt (system card + a sentence or two of caller speech: tens to a few
hundred tokens). This is exactly the regime where SSMs are SLOWER, not
faster, because transformer attention prefill is a mature, heavily-optimized
GEMM workload while SSM selective-scan kernels are sequential and
less-optimized. The ISPASS 2026 characterization study (preprint
https://arxiv.org/html/2507.12442, v3 dated 2026-02-24; IEEE version
https://doi.org/10.1109/ispass69572.2026.00013, published 2026-04-26)
measured on an RTX 4090 at batch 1: Qwen2.5-0.5B beats Mamba2-780M by
**1.9x on TTFT and 1.1x on TPOT at short (<8K) sequences**; the advantage
inverts only at ~32K+ context (Mamba2 2.65x TTFT / 3x TPOT faster at 32K).
The same study shows **TPOT stays flat at 7.6 ms (Qwen2.5-0.5B) vs 10.4 ms
(Mamba2-780M)** regardless of context at these sizes - i.e. at short turns
the SSM decodes *slower* per token. Operator-level analysis found SSM
selective-scan kernels account for "over 55% of latency" on edge platforms
due to their sequential element-wise nature
(https://arxiv.org/html/2507.12442v3). The llama.cpp RWKV-7 numbers agree:
7B RWKV-7 prefill (8105 tok/s pp512) is "a bit slower than Qwen2.5 7B"
(https://github.com/ggml-org/llama.cpp/pull/11452, 2025-01). Falcon's own
blog concedes "Transformers are slightly faster at shorter context lengths"
(https://falcon-lm.github.io/blog/falcon-h1/, 2025-05-20).

**(b) Long-call state growth (10+ min calls).** This IS where SSM constant
state helps: a transformer's KV cache grows linearly with call length while
an SSM state is fixed-size. But note what this term actually buys:
*memory* (and avoidance of truncation/recycling), not per-turn response
latency. Vendor claims concentrate here: Granite 4.0's "70% RAM reduction"
and "2x faster inference" are explicitly for "long inputs and multiple
concurrent batches" (https://www.ibm.com/granite/docs/models/granite4-0,
2025-10-02); Kimi Linear's 6x decode speedup is at 1M-token contexts
(https://arxiv.org/html/2510.26692). Meept already bounds this term
architecturally: the haru leg recycles instances at `max_seconds: 600`
(KV-cache growth cap, `docs/workflows/haru-leg.md`) and the cascade keeps
per-call prompts small. So the long-call term is already managed by
policy, and even unmanaged it degrades memory/headroom, not the ~850 ms
response budget.

**(c) On-device decode speed.** On Apple Silicon / V100 / RTX 3060 the
same short-context regime applies: TPOT is dominated by weight-reading
(memory-bound), which depends on model SIZE, not architecture. Mamba2's
TPOT is 1.1x *worse* than Qwen2.5 at short context on a consumer GPU
(https://arxiv.org/html/2507.12442). And the meept voice loop is not
brain-decode-bound anyway: Haru's frame loop runs at ~30 ms per 133 ms
frame (4.4x headroom) and question-end-to-first-audio is ~850 ms median
with the CURRENT models (spike battery, `docs/workflows/haru-leg.md`,
measurements 2026-11) - the budget slack is not sitting in LLM decode.

**Honest negative, stated plainly:** for the dominant voice-latency terms -
small-prefill TTFT and short-context decode - SSMs do NOT help today; the
best-cited measurements show them 1.1-1.9x SLOWER than tuned transformers
at exactly meept's operating point (<1K-token turns, batch 1, local GPU).
The SSM advantage (constant state, flat TPOT) only materializes at ~32K+
context (https://arxiv.org/html/2507.12442), which a <1-min voice turn
never reaches, and meept caps long-call context by session recycling
already. The honest exception is serving *many concurrent calls* on one
host (the 70%-less-RAM / higher-batch claims from IBM/Kimi), which is a
capacity win, not a response-latency win.

---

## 3. Duplex / streamed speech scan (SSM-adjacent)

- **Moshi (Kyutai, released 2024-09-18).** Full-duplex speech-text
  foundation model: 7B Temporal Transformer (Helium) + Mimi codec
  (12.5 Hz, 1.1 kbps, fully streaming, 80 ms frames). Theoretical latency
  160 ms, practical ~200 ms on an L4; runs real-time on an L4 or M3
  MacBook Pro (vendor-claimed). Multi-stream architecture models user +
  agent audio in parallel channels - no explicit turns. Weights CC-BY 4.0;
  code MIT (Python) / Apache (Rust). Backends: PyTorch, **MLX** (Mac),
  Rust/Candle for production
  (https://kyutai.org/blog/2024-09-18-moshi-release/;
  https://github.com/kyutai-labs/moshi). NOT an SSM - the duplex brain is a
  transformer - but it is the runnable full-duplex reference.
- **Kyutai STT (open-sourced 2025-06-19).** Streaming ASR on the Moshi
  delayed-streams architecture: `stt-1b-en_fr` (0.5 s delay, built-in
  semantic VAD) and `stt-2.6b-en` (2.5 s delay); 400 real-time streams on
  one H100 (vendor-claimed); weights CC-BY 4.0
  (https://kyutai.org/blog/2025-06-19-stt-open-source/;
  https://huggingface.co/kyutai/stt-1b-en_fr;
  https://kyutai.org/stt/). Also transformer-based.
- **Delayed Streams Modeling (paper, arXiv 2509.08753, v2 2025-09-29).**
  The general streaming seq2seq formulation behind Moshi/STT/TTS:
  https://arxiv.org/html/2509.08753. Code/demos:
  https://github.com/kyutai-labs/delayed-streams-modeling.
- **Liquid LFM2.5-Audio / LFM3-Audio-2B - the actual SSM-adjacent duplex
  option.** LFM2-Audio-1.5B released 2025-10-01: end-to-end
  speech+text model (LFM2 hybrid backbone + FastConformer encoder + RQ
  audio head), interleaved generation for real-time speech-to-speech,
  vendor-claimed end-to-end voice latency "under 100 ms"
  (https://www.liquid.ai/blog/lfm2-audio-an-end-to-end-audio-foundation-model).
  LFM2.5-Audio-1.5B (https://huggingface.co/LiquidAI/LFM2.5-Audio-1.5B)
  ships llama.cpp-compatible GGUFs. LFM3-Audio-2B is current: voice chat,
  streaming speech, **tool calling**, 18-language speech, LFM Open License
  v1.0 (https://huggingface.co/LiquidAI/LFM3-Audio-2B). llama.cpp landed
  LFM3-Audio/Omni in release v0.8.0 (2026-10-28) with a **`/v1/realtime`
  endpoint** implementing the OpenAI realtime protocol - streaming audio
  in/out, live ASR, interleaved text+speech
  (https://github.com/ggml-org/llama.cpp/releases/tag/v0.8.0;
  https://github.com/ggml-org/llama.cpp/pull/31269, merged 2026-10-28).
  Community numbers for LFM2.5-Audio streaming S2S via audio.cpp:
  end-of-question to first reply audio 73-183 ms on CUDA/Metal,
  205-478 ms CPU (community-measured,
  https://github.com/0xShug0/audio.cpp/blob/main/docs/models/lfm2_audio.md).
  Caveat: this is *half-duplex with low latency* (reply starts when input
  ends), not Moshi-style full-duplex backchanneling.
- **Mamba-audio research (no runnable duplex product).** Speech Slytherin
  (ICASSP 2025-03-12, https://doi.org/10.1109/icassp49660.2025.10889391):
  Mamba competitive with transformers for speech separation/recognition/
  synthesis but "not more efficient ... for speech shorter than the
  threshold duration". Streaming Mamba TTS acoustic model (Interspeech,
  published 2025-08-17, https://doi.org/10.21437/interspeech.2025-1084).
  Chunk-wise attention + selective-SSM streaming ASR (ICASSP 2025-03-12,
  https://doi.org/10.1109/icassp49660.2025.10889802). All papers/labs,
  none ships as a servable duplex model.

---

## 4. Verdict per meept leg class

**Hosted omni: SSM not useful (irrelevant).** The dialogue brain is a
hosted API model; the architecture of a model behind someone else's
endpoint is not meept's choice, and the latency terms meept controls there
(network + provider TTFT) are untouched by SSM research. Nothing to do.

**Local duplex haru (Haru-4B via speech.cpp): OPEN QUESTION, leaning "not
useful now".** Haru-4B is a full-duplex speech model served as GGUF through
speech.cpp with a proven ~30 ms/133 ms frame loop (4.4x headroom) and
~850 ms median question-end-to-first-audio - its measured bottleneck is
NOT brain decode speed, so an SSM brain would buy nothing on the dominant
term. A Moshi-style full-duplex SSM speech model does not exist as a
servable artifact (Kyutai's duplex stack is transformer-based; Mamba-audio
work is papers-only as of 2025-2026). The one concrete alternative worth a
spike is NOT an SSM-replacement but the **LFM3-Audio-2B + llama.cpp
`/v1/realtime`** path (GGUF, tool calling, streaming S2S, 73-183 ms
first-audio on GPU per community measurements), which could substitute for
the *cascade's* STT/TTS legs or become a second duplex engine - with the
caveat that it is turn-taking, not true full-duplex backchanneling, and
its license is LFM Open v1.0 ($10M threshold, fine for owner use). Whether
it can reproduce Haru's continuous listen-and-backchannel behavior is
OPEN QUESTION.

**Turn-based cascade (LLM swap candidate): SSM not useful for latency;
SSM-hybrids useful only for capacity.** For per-turn response latency on
short voice turns, cited measurements show SSMs/hybrids 1.1-1.9x SLOWER
than tuned transformers at <8K context on consumer GPUs
(https://arxiv.org/html/2507.12442) - swapping the cascade brain for an
SSM would not cut response time, and the only <=8B SSM family with real
tool calling is Liquid LFM2/2.5, which meept already runs (d1-3B
supervisor; LFM2-1.2B-Tool with llama.cpp tool support since 2025-10-27).
The genuine SSM payoffs for the cascade are (1) concurrent-call capacity
on socrates/borg (Granite-4.0-H-Tiny 7B/1B-active, Apache-2.0, vLLM
0.10.2-optimized; llama.cpp support present but unoptimized per IBM,
2025-10-02) and (2) very long calls without KV recycling - both capacity/
stability wins, not response-latency wins. Verdict: keep the current
roster; a Granite-H-Tiny concurrency trial is the only SSM experiment with
a plausible payoff, and its hypothesis should be "more calls per host",
not "faster answers".

---

## Source index (primary URLs)

| Claim cluster | URL |
|---|---|
| RWKV-7 models, Apache-2.0, 2025-03 | https://arxiv.org/abs/2503.14456 ; https://huggingface.co/RWKV/RWKV7-Goose-World3-2.9B-HF |
| RWKV-7 llama.cpp merge 2025-03-17 | https://github.com/ggml-org/llama.cpp/pull/12412 |
| RWKV-7 7B prefill/decode bench | https://github.com/ggml-org/llama.cpp/pull/11452 |
| RWKV-7 vLLM PR closed 2026-07-01 | https://github.com/vllm-project/vllm/pull/41060 |
| xLSTM-7B model + license | https://huggingface.co/NX-AI/xLSTM-7b ; https://huggingface.co/NX-AI/xLSTM-7b/blob/main/LICENSE |
| xLSTM no llama.cpp support (2026-10) | https://github.com/here-be-dragons-ai/sovereign-models/issues/7 ; https://github.com/ollama/ollama/issues/9293 |
| LFM2 release 2025-07-10 + license | https://www.liquid.ai/blog/liquid-foundation-models-v2-our-second-series-of-generative-ai-models ; https://www.liquid.ai/lfm-license |
| LFM2-Tool + llama.cpp tool PR 2025-10-27 | https://huggingface.co/LiquidAI/LFM2-1.2B-Tool ; https://github.com/ggml-org/llama.cpp/pull/16763 |
| Liquid model matrix (2026-12-11) | https://docs.liquid.ai/lfm/models/complete-library |
| Granite 4.0 2025-10-02, stacks, claims | https://www.ibm.com/new/announcements/ibm-granite-4-0-hyper-efficient-high-performance-hybrid-models ; https://www.ibm.com/granite/docs/models/granite4-0 ; https://github.com/ggml-org/llama.cpp/pull/13550 |
| Falcon-H1 2025-05-20, stacks, short-context concession | https://falcon-lm.github.io/blog/falcon-h1/ ; https://github.com/tiiuae/Falcon-H1 ; https://huggingface.co/tiiuae/Falcon-H1-1.5B-Instruct/discussions/1 |
| Falcon-Mamba license + GGUF | https://falconllm.tii.ae/falcon-mamba-7b-terms-and-conditions.html ; https://huggingface.co/tiiuae/falcon-mamba-7b-Q4_K_M-GGUF |
| Qwen3-Next 2025-09 | https://vllm.ai/blog/2025-09-11-qwen3-next ; https://www.alibabacloud.com/blog/qwen3-next-a-new-generation-of-ultra-efficient-model-architecture-unveiled_602536 |
| Kimi Linear 2025-10 | https://github.com/MoonshotAI/Kimi-Linear ; https://arxiv.org/html/2510.26692 ; https://huggingface.co/moonshotai/Kimi-Linear-48B-A3B-Instruct |
| SSM vs transformer TTFT/TPOT numbers | https://arxiv.org/html/2507.12442 (ISPASS 2026, https://doi.org/10.1109/ispass69572.2026.00013) |
| Moshi release 2024-09-18, licenses, latency | https://kyutai.org/blog/2024-09-18-moshi-release/ ; https://github.com/kyutai-labs/moshi |
| Kyutai STT 2025-06-19 | https://kyutai.org/blog/2025-06-19-stt-open-source/ ; https://kyutai.org/stt/ ; https://huggingface.co/kyutai/stt-1b-en_fr |
| DSM paper 2025-09 | https://arxiv.org/html/2509.08753 |
| LFM2-Audio 2025-10-01, <100 ms claim | https://www.liquid.ai/blog/lfm2-audio-an-end-to-end-audio-foundation-model |
| LFM2.5/LFM3-Audio + audio.cpp numbers | https://huggingface.co/LiquidAI/LFM2.5-Audio-1.5B ; https://huggingface.co/LiquidAI/LFM3-Audio-2B ; https://github.com/0xShug0/audio.cpp/blob/main/docs/models/lfm2_audio.md |
| llama.cpp v0.8.0 LFM3 + /v1/realtime (2026-10-28) | https://github.com/ggml-org/llama.cpp/releases/tag/v0.8.0 ; https://github.com/ggml-org/llama.cpp/pull/31269 |
| Mamba-audio papers | https://doi.org/10.1109/icassp49660.2025.10889391 ; https://doi.org/10.21437/interspeech.2025-1084 ; https://doi.org/10.1109/icassp49660.2025.10889802 |
| vLLM mamba2 v1 merge 2025-06-18 + SSM RFC | https://github.com/vllm-project/vllm/pull/19327 ; https://github.com/vllm-project/vllm/issues/17140 |
| Meept internal facts (haru latency, recycling, roster) | docs/workflows/haru-leg.md (this repo) |
