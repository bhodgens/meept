#!/usr/bin/env python3
"""Inject the built-in palettes from theme/tokens.json5 into the configurator.

Reads ../theme/tokens.json5 (the single source of truth), strips // line
comments with a string-aware stripper (same rule as the Dart/Go loaders),
drops trailing commas, validates the frozen 19-role set, and bakes the map
into index.html from index.template.html.

Usage: python3 sketches/theme-configurator/build.py
"""
import json
import re
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
TOKENS = ROOT / "theme" / "tokens.json5"
TEMPLATE = HERE / "index.template.html"
OUT = HERE / "index.html"
PLACEHOLDER = "/*__TOKENS__*/"

ROLES = [
    "primary", "primaryBright", "primaryDark", "primaryGlow", "accent", "secondary",
    "success", "warning", "error", "info", "background", "surface", "surfaceAlt",
    "border", "textPrimary", "textMuted", "terminalGreen", "terminalAmber", "backgroundTint",
]
HEX_RE = re.compile(r"^#[0-9A-Fa-f]{6}$")
NAME_RE = re.compile(r"^[a-z0-9][a-z0-9-]{0,31}$")


def strip_line_comments(src: str) -> str:
    out = []
    in_string = False
    escaped = False
    i = 0
    n = len(src)
    while i < n:
        ch = src[i]
        if in_string:
            out.append(ch)
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_string = False
            i += 1
            continue
        if ch == '"':
            in_string = True
            out.append(ch)
            i += 1
            continue
        if ch == "/" and i + 1 < n and src[i + 1] == "/":
            j = src.find("\n", i)
            if j == -1:
                break
            i = j
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def load_tokens(path: Path):
    raw = path.read_text(encoding="utf-8")
    stripped = strip_line_comments(raw)
    stripped = re.sub(r",(\s*[}\]])", r"\1", stripped)
    data = json.loads(stripped)
    if not isinstance(data, dict) or not data:
        raise SystemExit("tokens.json5: expected a non-empty variant map")
    for name, roles in data.items():
        if not NAME_RE.match(name):
            raise SystemExit(f"tokens.json5: bad variant name {name!r}")
        if list(roles.keys()) != ROLES:
            raise SystemExit(f"tokens.json5: {name} role keys/order drifted: {list(roles.keys())}")
        for role, value in roles.items():
            if not isinstance(value, str) or not HEX_RE.match(value):
                raise SystemExit(f"tokens.json5: {name}.{role} is not #RRGGBB: {value!r}")
    return data


def main() -> int:
    tokens = load_tokens(TOKENS)
    template = TEMPLATE.read_text(encoding="utf-8")
    if PLACEHOLDER not in template:
        raise SystemExit(f"template missing placeholder {PLACEHOLDER}")
    payload = json.dumps(tokens, ensure_ascii=True, separators=(",", ":"))
    if "</" in payload:
        raise SystemExit("token payload contains a closing tag sequence")
    html = template.replace(PLACEHOLDER, payload, 1)
    OUT.write_text(html, encoding="utf-8")
    print(f"wrote {OUT.relative_to(ROOT)}: {len(tokens)} variants, {len(ROLES)} roles each, {len(html)} bytes")
    return 0


if __name__ == "__main__":
    sys.exit(main())
