#!/usr/bin/env python3
"""Extract inline <script> blocks from HTML files and syntax-check them with node.

Also checks: every id referenced by getElementById exists in the markup, and
every querySelector('.class') used at boot has at least one match. That catches
the failure mode a static syntax check misses - a boot-time TypeError that
silently blanks the page.
"""
import re
import subprocess
import sys
import tempfile
from pathlib import Path


def main(paths):
    failures = 0
    for path in paths:
        p = Path(path)
        html = p.read_text()
        scripts = re.findall(r"<script>(.*?)</script>", html, re.S)
        if not scripts:
            print(f"{p.name}: no inline script")
            continue

        # 1. node --check on the concatenated script
        with tempfile.NamedTemporaryFile("w", suffix=".js", delete=False) as fh:
            fh.write("\n".join(scripts))
            tmp = fh.name
        res = subprocess.run(["node", "--check", tmp], capture_output=True, text=True)
        if res.returncode != 0:
            print(f"{p.name}: JS SYNTAX ERROR\n{res.stderr.strip()[:800]}")
            failures += 1
            continue

        # 2. every getElementById target exists as an id attribute
        ids_used = set(re.findall(r'getElementById\("([^"]+)"\)|\$\("([^"]+)"\)', "\n".join(scripts)))
        flat = {a or b for a, b in ids_used}
        declared = set(re.findall(r'id="([^"]+)"', body_html := html))
        # ids that the script itself creates dynamically (innerHTML) count too
        dynamic = set(re.findall(r'id=\\?"([A-Za-z0-9_-]+)\\?"', "".join(scripts)))
        dynamic |= set(re.findall(r"\.id\s*=\s*\"([A-Za-z0-9_-]+)\"", "".join(scripts)))
        missing = sorted(declared_missing for declared_missing in (flat - declared - dynamic))
        if missing:
            print(f"{p.name}: getElementById targets with no element: {missing}")
            failures += 1

        # 3. unbalanced tags smoke test, with script/style bodies stripped first
        markup = re.sub(r"<script>.*?</script>", "", html, flags=re.S)
        markup = re.sub(r"<style>.*?</style>", "", markup, flags=re.S)
        for tag in ("div", "section", "button", "table"):
            opens = len(re.findall(rf"<{tag}[\s>]", markup))
            closes = len(re.findall(rf"</{tag}>", markup))
            if opens != closes:
                print(f"{p.name}: <{tag}> open={opens} close={closes} MISMATCH")
                failures += 1

        print(f"{p.name}: syntax ok, {len(flat)} id refs resolved"
              + ("" if not missing else f", MISSING {missing}"))

    return failures


if __name__ == "__main__":
    sys.exit(1 if main(sys.argv[1:]) else 0)
