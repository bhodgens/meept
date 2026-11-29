"""brain_client.py — minimal OpenAI-compatible tool-calling brain client
(pre-authored for leaf 02).

SPIKE-LEVEL per the leaf doc: the brain validates the SEAM (probe LLM with
tools), not quality. Verified live endpoint (PREP-FINDINGS.md):
http://127.0.0.1:8080 — LFM2.5-8B-A1B-Q4_K_M llama-server, real tool calls.

Shape:

    bc = BrainClient("http://127.0.0.1:8080")
    bc.register_tool(GET_TIME_TOOL, get_time_impl)
    answer = bc.complete(
        context=[  # recent merged CC trace lines as messages
            {"role": "system", "content": "..."},
            {"role": "user", "content": "what time is it?"},
        ],
        on_start=...,   # optional hooks for CC brain_start/brain_done
        on_done=...,
    )
    # -> {"text": str, "tool_calls": [...], "ms": int}

Tool loop: chat completions with ``tools=``; if the model answers with
tool_calls, each is executed locally (registered impls only — unknown tool
names are refused, never sent back as fabricated results), results posted
back, loop bounded by ``max_tool_rounds``. API key material stays in the
BRAIN_API_KEY env var — never in code or trace (leaf checklist).

Offline selftest (no network — a scripted fake completions transport):

    python3 brain_client.py --selftest
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from typing import Any

DEFAULT_BRAIN_URL = "http://127.0.0.1:8080"
DEFAULT_MODEL = "default"  # llama-server serves one model; /v1/models resolves it
DEFAULT_MAX_TOOL_ROUNDS = 3
DEFAULT_TEMPERATURE = 0.4


class BrainError(RuntimeError):
    """Brain request failed (transport, malformed response, or unknown tool)."""


# ---------------------------------------------------------------------------
# Example tool (leaf T2: "any 1 trivial tool, e.g. time")
# ---------------------------------------------------------------------------

GET_TIME_TOOL: dict[str, Any] = {
    "type": "function",
    "function": {
        "name": "get_time",
        "description": "Get the current local date and time.",
        "parameters": {
            "type": "object",
            "properties": {},
            "required": [],
        },
    },
}


def get_time_impl(_args: dict[str, Any]) -> str:
    import datetime

    now = datetime.datetime.now().astimezone()
    return now.strftime("%A %Y-%m-%d %H:%M:%S %Z")


# ---------------------------------------------------------------------------


class BrainClient:
    def __init__(
        self,
        base_url: str = DEFAULT_BRAIN_URL,
        model: str = DEFAULT_MODEL,
        api_key_env: str = "BRAIN_API_KEY",
        timeout_s: float = 60.0,
        temperature: float = DEFAULT_TEMPERATURE,
        max_tool_rounds: int = DEFAULT_MAX_TOOL_ROUNDS,
    ):
        self.base_url = base_url.rstrip("/")
        self.model = model
        self.api_key = os.environ.get(api_key_env, "")
        self.timeout_s = timeout_s
        self.temperature = temperature
        self.max_tool_rounds = max_tool_rounds
        self._tools: list[dict[str, Any]] = []
        self._impls: dict[str, Callable[[dict[str, Any]], str]] = {}

    # -- tool registry ---------------------------------------------------------

    def register_tool(self, spec: dict[str, Any], impl: Callable[[dict[str, Any]], str]) -> None:
        name = spec.get("function", {}).get("name", "")
        if not name:
            raise BrainError("tool spec missing function.name")
        self._tools.append(spec)
        self._impls[name] = impl

    # -- transport ---------------------------------------------------------------

    def _chat(self, messages: list[dict[str, Any]]) -> dict[str, Any]:
        body: dict[str, Any] = {
            "model": self.model,
            "messages": messages,
            "temperature": self.temperature,
        }
        if self._tools:
            body["tools"] = self._tools
        req = urllib.request.Request(
            f"{self.base_url}/v1/chat/completions",
            data=json.dumps(body).encode("utf-8"),
            headers={
                "Content-Type": "application/json",
                **({"Authorization": f"Bearer {self.api_key}"} if self.api_key else {}),
            },
            method="POST",
        )
        try:
            with urllib.request.urlopen(req, timeout=self.timeout_s) as resp:
                payload = json.loads(resp.read().decode("utf-8"))
        except (urllib.error.URLError, TimeoutError, OSError, json.JSONDecodeError) as e:
            raise BrainError(f"brain request failed ({self.base_url}): {e}") from e
        try:
            return payload["choices"][0]["message"]
        except (KeyError, IndexError, TypeError) as e:
            raise BrainError(f"malformed completions response: {e}") from e

    # -- tool loop ----------------------------------------------------------------

    def complete(
        self,
        context: list[dict[str, Any]],
        on_start: Callable[[str], None] | None = None,
        on_done: Callable[[int, str], None] | None = None,
    ) -> dict[str, Any]:
        """Run the tool loop over ``context`` (OpenAI message dicts).

        ``on_start(question)`` fires before the first request (CC
        brain_start); ``on_done(answer_chars, ms)`` fires after the final
        answer (CC brain_done, ms = wall duration). Returns
        ``{"text", "tool_calls", "ms", "rounds"}``.
        """
        messages = list(context)
        last_user = next((m["content"] for m in reversed(messages) if m.get("role") == "user"), "")
        if on_start is not None:
            on_start(str(last_user))
        t0 = time.monotonic()
        executed: list[dict[str, Any]] = []

        for _round in range(self.max_tool_rounds + 1):
            msg = self._chat(messages)
            tool_calls = msg.get("tool_calls") or []
            if not tool_calls or _round == self.max_tool_rounds:
                text = msg.get("content") or ""
                ms = int(round((time.monotonic() - t0) * 1000))
                if on_done is not None:
                    on_done(len(text), ms)
                return {"text": text, "tool_calls": executed, "ms": ms, "rounds": _round}
            # execute every requested tool, then feed results back
            messages.append(msg)
            for tc in tool_calls:
                fn = tc.get("function", {})
                name = fn.get("name", "")
                raw_args = fn.get("arguments") or "{}"
                try:
                    args = json.loads(raw_args) if isinstance(raw_args, str) else raw_args
                except json.JSONDecodeError:
                    args = {}
                impl = self._impls.get(name)
                if impl is None:
                    result = f"error: tool {name!r} is not registered on this client"
                else:
                    try:
                        result = impl(args)
                    except Exception as e:  # noqa: BLE001 — spike: report, don't crash
                        result = f"error: tool {name!r} raised {e!r}"
                executed.append({"name": name, "args": args, "result": result})
                messages.append(
                    {
                        "role": "tool",
                        "tool_call_id": tc.get("id", name),
                        "content": result,
                    }
                )
        raise BrainError("unreachable tool-loop exit")  # bounds guarantee exit above


# ---------------------------------------------------------------------------
# Trace-context builder (leaf T2: conversation context from CC trace lines)
# ---------------------------------------------------------------------------


def context_from_trace_lines(
    lines: list[dict[str, Any]], system_prompt: str, max_turns: int = 12
) -> list[dict[str, Any]]:
    """Build OpenAI messages from parsed CC trace records (validate_trace_file
    output): merges haru_text/user_partial in t-order as alternating turns.
    duck/inject/brain_* kinds are context metadata, not turns — skipped."""
    turns: list[tuple[int, str, str]] = []
    for rec in lines:
        kind = rec.get("kind")
        if kind == "haru_text":
            turns.append((rec["t"], "assistant", f"[Haru] {rec['text']}"))
        elif kind == "user_partial":
            turns.append((rec["t"], "user", rec["text"]))
    turns.sort(key=lambda x: x[0])
    messages: list[dict[str, Any]] = [{"role": "system", "content": system_prompt}]
    for _t, role, content in turns[-max_turns:]:
        if messages[-1]["role"] == role:
            messages[-1]["content"] += "\n" + content
        else:
            messages.append({"role": role, "content": content})
    return messages


# ---------------------------------------------------------------------------
# --selftest: scripted tool round-trip through a fake transport. No network.
# ---------------------------------------------------------------------------


class _FakeChat:
    """First call returns a tool_call, second returns the final text."""

    def __init__(self, client: BrainClient):
        self.client = client
        self.calls = 0

    def __call__(self, messages: list[dict[str, Any]]) -> dict[str, Any]:
        self.calls += 1
        if self.calls == 1:
            return {
                "role": "assistant",
                "content": None,
                "tool_calls": [
                    {
                        "id": "call_1",
                        "type": "function",
                        "function": {
                            "name": "get_time",
                            "arguments": "{}",
                        },
                    }
                ],
            }
        return {
            "role": "assistant",
            "content": "It is Tuesday, 2026-11-24 at 14:00 MST.",
            "tool_calls": [],
        }


def _selftest() -> int:
    ok = True
    bc = BrainClient("http://invalid.invalid:1")
    bc.register_tool(GET_TIME_TOOL, get_time_impl)

    fake = _FakeChat(bc)
    bc._chat = fake  # noqa: SLF001 — selftest swaps the transport deliberately

    events: list[str] = []
    res = bc.complete(
        context=[{"role": "user", "content": "what time is it?"}],
        on_start=lambda q: events.append(f"start:{q}"),
        on_done=lambda chars, ms: events.append(f"done:{chars}:{ms}"),
    )
    if fake.calls != 2:
        print(f"FAIL: expected 2 transport calls, got {fake.calls}")
        ok = False
    if not res["text"].startswith("It is Tuesday"):
        print(f"FAIL: bad final text {res['text']!r}")
        ok = False
    if len(res["tool_calls"]) != 1 or res["tool_calls"][0]["name"] != "get_time":
        print(f"FAIL: tool_calls wrong: {res['tool_calls']}")
        ok = False
    if (
        not events
        or not events[0].startswith("start:what time")
        or not events[1].startswith("done:")
    ):
        print(f"FAIL: hooks misfired: {events}")
        ok = False

    # unknown tool must be refused, not executed, and fed back as an error
    bc2 = BrainClient("http://invalid.invalid:1")
    seen: list[list[dict[str, Any]]] = []

    def fake2(messages: list[dict[str, Any]]) -> dict[str, Any]:
        seen.append(messages)
        if len(seen) == 1:
            return {
                "role": "assistant",
                "tool_calls": [
                    {
                        "id": "call_x",
                        "type": "function",
                        "function": {"name": "rm_rf", "arguments": "{}"},
                    }
                ],
            }
        return {"role": "assistant", "content": "sorry, I can't do that", "tool_calls": []}

    bc2._chat = fake2  # noqa: SLF001
    res2 = bc2.complete(context=[{"role": "user", "content": "hi"}])
    tool_msg = next(m for m in seen[1] if m.get("role") == "tool")
    if "not registered" not in tool_msg["content"]:
        print(f"FAIL: unknown tool not refused: {tool_msg}")
        ok = False
    if res2["text"] != "sorry, I can't do that":
        ok = False

    # context builder: merges CC lines into alternating roles, skips metadata
    from trace_logger import TraceLogger  # same-dir import, like bridge.py

    import tempfile

    tmp = tempfile.mkdtemp(prefix="brain_selftest_")
    path = f"{tmp}/t.jsonl"
    tr = TraceLogger(path, fsync=False)
    tr.haru_text("hey! how's it going?", frame=1)
    tr.user_partial("what time is it", stt="rumble")
    tr.duck(frames=5, reason="brain")
    tr.brain_start("what time is it")
    tr.brain_done(a_chars=40, ms=300)
    tr.close()
    with open(path, encoding="utf-8") as f:
        lines = [json.loads(ln) for ln in f if ln.strip()]
    msgs = context_from_trace_lines(lines, system_prompt="be brief")
    roles = [m["role"] for m in msgs]
    if roles != ["system", "assistant", "user"]:
        print(f"FAIL: context roles wrong: {roles}")
        ok = False
    if "[Haru]" not in msgs[1]["content"]:
        print(f"FAIL: haru turn not tagged: {msgs[1]}")
        ok = False

    print("brain_client selftest:", "PASS" if ok else "FAIL")
    return 0 if ok else 1


def main() -> int:
    ap = argparse.ArgumentParser(description="OpenAI-compatible brain probe client")
    ap.add_argument("--base-url", default=DEFAULT_BRAIN_URL)
    ap.add_argument("--model", default=DEFAULT_MODEL)
    ap.add_argument("--temperature", type=float, default=DEFAULT_TEMPERATURE)
    ap.add_argument("--max-tool-rounds", type=int, default=DEFAULT_MAX_TOOL_ROUNDS)
    ap.add_argument("--ask", default=None, help="one-shot: send this question and print the answer")
    ap.add_argument(
        "--selftest",
        action="store_true",
        help="offline scripted tool round-trip (no network)",
    )
    args = ap.parse_args()
    if args.selftest:
        return _selftest()
    if args.ask is not None:
        bc = BrainClient(
            args.base_url,
            model=args.model,
            temperature=args.temperature,
            max_tool_rounds=args.max_tool_rounds,
        )
        bc.register_tool(GET_TIME_TOOL, get_time_impl)
        res = bc.complete(
            context=[
                {"role": "system", "content": "Answer briefly. Use tools when they help."},
                {"role": "user", "content": args.ask},
            ]
        )
        print(json.dumps(res, indent=2))
        return 0
    ap.print_help()
    return 2


if __name__ == "__main__":
    sys.exit(main())
