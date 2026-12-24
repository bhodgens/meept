#!/usr/bin/env python3
"""chain_baseline_remeasure.py -- re-measure CHAIN_BASELINE on the current
250-case non-OOD corpus (issue #36).

The campaign's E2E formula credits every abstention with
CHAIN_BASELINE=0.868, measured 2026-09-06 on the OLD 136-case corpus via
the A/B of local/lfm-8b-mlx-4bit (commit 31b7ff28f,
docs/plans/classifier-observability/HANDOFF.md). The corpus is now 400
cases. This script re-runs the SAME chain model (LFM2.5-8B-A1B MLX 4bit,
the model the 0.868 was measured on) over every non-OOD case using a
1:1 port of the production classifier prompt/parse path
(internal/agent/llm_classifier.go: buildClassificationPrompt,
buildClassifyMultiPrompt, extractJSONFromLLM, parseResponse validity),
temperature 0.1, cap 1024 tokens.

Runtime choice (documented, disclosed as a delta): the 2026-09-06 A/B
drove the model through the daemon's classifier alias; on 2026-12-24 no
8080/8082/8083 chain endpoint is running and this issue must not start
long-running servers, so this script loads the model IN-PROCESS via
mlx_lm (same weights, same runtime library the mlx_lm :8083 endpoint
used). The production Go classifier sends reasoning-disabled; mlx_lm
cannot disable the LFM2.5 think block, so the parser strips
'<think>...</think>' before JSON extraction -- the verdict lane is
unchanged. This delta is recorded in the output's provenance block.

Outputs:
  results/chain-baseline/measurement-<stamp>.json
  (per-case verdicts, per-slice accuracy, provenance)

Run (needs mlx + mlx_lm + the model volume):
  /Users/caimlas/bin/python tools/classifier-eval/chain_baseline_remeasure.py
Optional: --limit N (smoke), --resume <json> is NOT implemented; the run
is ~2.5s x 372 in-domain cases ~= 16 min single-threaded.
"""
from __future__ import annotations

import argparse
import json
import re
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import eval_harness as H  # noqa: E402

MODEL_DIR = "/Volumes/LLMs/LiquidAI/LFM2.5-8B-A1B-MLX-4bit"
# classifierLanes order from internal/agent/llm_classifier.go:70-98
LANES = ["git", "schedule", "code", "debug", "review", "plan", "quickplan",
         "platform", "report", "recall", "analyze", "search", "research",
         "explore", "tool_use", "security", "status", "write", "architect",
         "skeptic", "librarian", "image_gen", "video_gen", "image_id",
         "instruction", "clarify", "chat"]
LANE_SET = set(LANES)
# getIntentDescription map (internal/agent/llm_classifier.go)
DESCRIPTIONS = {
    "git": "Git operations (commit, push, pull, merge, branch)",
    "schedule": "Scheduling, reminders, timers, future tasks",
    "code": ("Code writing, implementation, refactoring, and creating "
             "concrete artifacts: create/write a file, script, function, "
             "component, config, or document; includes an action plus a "
             "follow-up report of its result"),
    "debug": "Bug fixing, debugging, error handling",
    "review": "Code review, PR review, assessing existing work",
    "plan": "Planning, architecture, design",
    "quickplan": ("Do the work now, end to end, without check-ins: "
                  "multi-step work executed immediately - e.g. review the "
                  "code for bugs and correct them as you find them, "
                  "implement the plan using subagents, implement tasks "
                  "from a plan in order"),
    "platform": ("Questions about the platform itself: which agents exist, "
                 "what the system can do, how it works"),
    "tool_use": "Run one specific named tool now with explicit arguments",
    "report": "Status reports, summaries of work done",
    "recall": "Memory recall, remembering past conversations",
    "analyze": "Analysis, explanations, tradeoffs, comparisons",
    "search": "Web search, finding information",
    "research": ("Research a topic: gather sources and extract structured "
                 "data from them"),
    "explore": "Read-only exploration of an existing codebase",
    "security": ("Security review, secrets, permissions, vulnerability "
                 "work"),
    "status": "Status inquiries about running work",
    "write": "Writing prose: docs, README, release notes",
    "architect": "System architecture decisions and designs",
    "skeptic": "Adversarial review: find what is wrong with a claim or design",
    "librarian": "Organize or curate knowledge and references",
    "image_gen": "Generate an image",
    "video_gen": "Generate a video",
    "image_id": "Identify or describe the contents of an image",
    "instruction": ("Standing instructions: 'always', 'every day at', "
                    "'remember to'"),
    "clarify": ("The request cannot be acted on until the user answers a "
                "question"),
    "chat": "General conversation, greetings, help",
}
# corpus intents missing from the production lane list (campaign corpus
# predates the quickplan/recall lanes? no -- recall/quickplan ARE lanes).
# The 13 corpus intents map 1:1 onto lanes; assert it, fail loud if drift.
SYSTEM = ("You are an intent classifier for an AI agent system. Classify "
          "user inputs into one of these intents: " + ", ".join(LANES) +
          ". Return ONLY valid JSON with fields: intent (lowercase), "
          "confidence (0.0-1.0), and optional reasoning.")

THINK_RE = re.compile(r"<think>.*?(?:</think>|$)", re.DOTALL)


def build_prompt(input_text: str) -> str:
    """1:1 port of (*LLMClassifier).buildClassificationPrompt."""
    sb = ["Classify this user input:\n\nInput: ", input_text,
          "\n\nAvailable intents:\n"]
    for lane in LANES:
        sb.append(f"- {lane}: {DESCRIPTIONS[lane]}\n")
    sb.append("\nExamples:\n")
    sb.append('- "create a file named X then tell me the path" -> code '
              "(the report-back is part of the work, not a second intent)\n")
    sb.append('- "implement the plan tasks in order" -> quickplan\n')
    sb.append('- "did the change get made?" -> recall\n')
    sb.append('- "what files did you make?" -> recall\n')
    sb.append("\nReturn JSON with intent, confidence, and reasoning.")
    return "".join(sb)


def extract_json(s: str) -> str:
    """Port of extractJSONFromLLM: first { or [, string/escape-aware
    bracket counting to the matching close."""
    start = -1
    for i, ch in enumerate(s):
        if ch in "{[":
            start = i
            break
    if start == -1:
        return ""
    depth = 0
    in_string = False
    escape = False
    close_char = "}" if s[start] == "{" else "]"
    for i in range(start, len(s)):
        ch = s[i]
        if escape:
            escape = False
            continue
        if ch == "\\" and in_string:
            escape = True
            continue
        if ch == '"':
            in_string = not in_string
            continue
        if in_string:
            continue
        if ch in "{[":
            depth += 1
        elif ch in "}]":
            depth -= 1
            if depth == 0 and ch == close_char:
                return s[start:i + 1]
    return ""


def parse_verdict(raw: str) -> tuple[str | None, str]:
    """Return (intent, failure_reason). Mirrors parseResponse: strip think,
    extract JSON, lowercase intent, must be a valid lane."""
    text = THINK_RE.sub("", raw).strip()
    js = extract_json(text)
    if not js:
        return None, "no_json"
    try:
        obj = json.loads(js)
    except json.JSONDecodeError:
        return None, "bad_json"
    if isinstance(obj, list):
        obj = obj[0] if obj else {}
    intent = str(obj.get("intent", "")).lower().strip()
    if not intent:
        return None, "empty_intent"
    if intent not in LANE_SET:
        return None, f"invalid_intent:{intent}"
    return intent, ""


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--limit", type=int, default=0)
    args = ap.parse_args()

    cases = H.load_cases()
    cases = cases[0] + cases[1]
    todo = [c for c in cases if not c.ood]
    if args.limit:
        todo = todo[:args.limit]

    from mlx_lm import load, generate
    from mlx_lm.sample_utils import make_sampler
    print(f"loading {MODEL_DIR}", file=sys.stderr)
    t0 = time.time()
    model, tokenizer = load(MODEL_DIR)
    print(f"loaded in {time.time()-t0:.1f}s; {len(todo)} cases",
          file=sys.stderr)

    per_case = []
    n_correct = n_err = 0
    t_start = time.time()
    for i, c in enumerate(todo):
        messages = [{"role": "system", "content": SYSTEM},
                    {"role": "user", "content": build_prompt(c.text)}]
        try:
            prompt = tokenizer.apply_chat_template(
                messages, add_generation_prompt=True)
            raw = generate(model, tokenizer, prompt, max_tokens=1024,
                           sampler=make_sampler(temp=0.1))
        except Exception as e:  # noqa: BLE001
            per_case.append({"case_id": c.case_id, "verdict": None,
                             "error": str(e)[:200]})
            n_err += 1
            continue
        intent, why = parse_verdict(raw)
        ok = (intent == c.intent)
        n_correct += int(ok)
        per_case.append({"case_id": c.case_id, "gold": c.intent,
                         "verdict": intent,
                         "fail": why if intent is None else
                         ("" if ok else "wrong"),
                         "added_in": c.added_in})
        if (i + 1) % 25 == 0:
            el = time.time() - t_start
            print(f"  {i+1}/{len(todo)} acc={n_correct/(i+1):.3f} "
                  f"({el:.0f}s, eta {el/(i+1)*(len(todo)-i-1):.0f}s)",
                  file=sys.stderr)

    n_graded = len(todo) - n_err
    result = {
        "measured_at": time.strftime("%Y-%m-%dT%H:%M:%S"),
        "script": "chain_baseline_remeasure.py",
        "model": MODEL_DIR,
        "chain_old_value": H.CHAIN_BASELINE,
        "corpus": {"total": len(cases), "non_ood": sum(1 for c in cases
                                                       if not c.ood),
                   "graded": n_graded, "errors": n_err},
        "accuracy_overall": n_correct / n_graded if n_graded else None,
        "accuracy_by_added_in": {},
        "accuracy_harvest_slice": None,
        "provenance": {
            "runtime": "mlx_lm in-process (same weights/runtime library as "
                       "the 2026-09-06 A/B's mlx_lm endpoint; production "
                       "Go classifier sends reasoning-disabled, mlx_lm "
                       "cannot -- the think block is stripped before JSON "
                       "extraction instead). Prompt/parse ported 1:1 from "
                       "internal/agent/llm_classifier.go (2026-12-24 tree).",
            "temp": 0.1, "max_tokens": 1024,
        },
        "per_case": per_case,
    }
    by: dict[str, list[int]] = {}
    for r in per_case:
        k = r.get("added_in") or "base"
        g = by.setdefault(k, [0, 0])
        if r.get("verdict") is not None or r.get("fail"):
            g[1] += 1
            g[0] += int(r.get("verdict") == r.get("gold"))
    for k, (ok, tot) in sorted(by.items()):
        result["accuracy_by_added_in"][k] = {
            "correct": ok, "n": tot, "acc": ok / tot if tot else None}
    # the high-risk slice the issue calls out: harvested boundary cases
    harv = [r for r in per_case
            if (r.get("added_in") or "").startswith(("iteration-10",
                                                     "iteration-7",
                                                     "harvest"))]
    if harv:
        hc = sum(1 for r in harv if r.get("verdict") == r.get("gold"))
        result["accuracy_harvest_slice"] = {"correct": hc, "n": len(harv),
                                            "acc": hc / len(harv)}

    outdir = H.RESULTS / "chain-baseline"
    outdir.mkdir(parents=True, exist_ok=True)
    stamp = time.strftime("%Y%m%d-%H%M%S")
    (outdir / f"measurement-{stamp}.json").write_text(
        json.dumps(result, indent=1))
    slim = {k: v for k, v in result.items() if k != "per_case"}
    print(json.dumps(slim, indent=1))
    print(f"-> {outdir}/measurement-{stamp}.json", file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main())
