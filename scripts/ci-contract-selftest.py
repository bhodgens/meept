#!/usr/bin/env python3
"""Workflow/Makefile contract self-test for the CI immediate-wins plan.

Assertions S7-S12 (docs/plans/20261230-ci-immediate-wins/master.md, C5):

  S7  green-baseline mirror: `bash scripts/fmt-check.sh` and
      `python3 scripts/audit-utf8-byte-arithmetic.py` both exit 0.
  S8  ci.yml `e2e-fast`: 6-shard matrix, matching
      `make e2e-fast-shard CI_SHARD_TOTAL=6 CI_SHARD_INDEX=...` step,
      `timeout-minutes: 20`, matrix length == CI_SHARD_TOTAL.
  S9  ci.yml `go-test` (4 shards) and `go-test-race` (3 shards) matrices
      + steps, toolprov step carries `if: matrix.shard == 1`, both
      `timeout-minutes: 15`.
  S10 ci.yml `misc-gates` job (job-level env + folded gate commands),
      removed ci.yml job ids (python-audits, go-setter-tests,
      pkg-id-tests, census-selftest, ci-shard-selftest) absent at 2-space
      indent, `ci-success` 6-entry `needs:` (exact set, no duplicates,
      `name: CI success`), no whole-tier `make e2e-fast` step anywhere in
      ci.yml, shard jobs `runs-on: ubuntu-latest`, e2e-fast checkout
      `filter: blob:none`.
  S11 Makefile shard targets dry-run (`make -n`), RACE_PACKAGE_PATTERNS
      contains cluster + bus, preserved `e2e-fast` recipe, `test` and
      `test-toolprov` targets.
  S12 code-quality.yml top-level `concurrency:` with
      `cancel-in-progress: true`, removed job ids absent, kept job ids
      (gates, analyzers, build, e2e-gui) present, `build` needs exactly
      {gates, analyzers}, no `needs:` names a removed id, the `gates` job
      carries the folded commands, e2e-gui still runs
      `make e2e-affected-area AREA=gui-flows`.
  S13 linter pins: no `go install` line in either workflow targets
      golangci-lint, gosec, or staticcheck with `@latest`; ci.yml pins
      golangci-lint@v2.16.0 and gosec@v2.31.0; code-quality.yml pins
      staticcheck@2026.2.2 and gosec@v2.31.0.

Stdlib only (no PyYAML): both workflows are scanned as plain text.
Prints one `PASS: S<n> ...` / `FAIL: S<n> ...` line per assertion, runs
all assertions, and exits non-zero if any failed.
"""
import os
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CI_YML = ROOT / ".github" / "workflows" / "ci.yml"
CQ_YML = ROOT / ".github" / "workflows" / "code-quality.yml"
MAKEFILE = ROOT / "Makefile"

JOB_ID_RE = re.compile(r"^  ([A-Za-z0-9_-]+):\s*$")
SHARD_JOB_IDS = ("e2e-fast", "go-test", "go-test-race")
CI_REMOVED_IDS = (
    "python-audits",
    "go-setter-tests",
    "pkg-id-tests",
    "census-selftest",
    "ci-shard-selftest",
)
CQ_REMOVED_IDS = (
    "test",
    "e2e-fast",
    "race-detector",
    "hooks",
    "generated-artifacts",
    "runtime-instrumentation",
)
CQ_KEPT_IDS = ("gates", "analyzers", "build", "e2e-gui")
CI_SUCCESS_NEEDS = {
    "go-static-analysis",
    "misc-gates",
    "go-test-race",
    "go-test",
    "e2e-fast",
    "deadcode",
}
REQUIRED_NEEDS_COUNT = 6
MISC_GATE_COMMANDS = (
    (
        r"python3\s+scripts/audit-utf8-byte-arithmetic\.py\b",
        "`python3 scripts/audit-utf8-byte-arithmetic.py`",
    ),
    (
        r"bash\s+scripts/e2e-census-selftest\.sh\b",
        "`bash scripts/e2e-census-selftest.sh`",
    ),
    (
        r"go\s+test\s+-race\s+-count=3\s+\./pkg/id/\.\.\.",
        "`go test -race -count=3 ./pkg/id/...`",
    ),
    (
        r"go\s+test\s+-count=1\s+-run\s+TestAllSetters\b",
        "`go test -count=1 -run TestAllSetters ...`",
    ),
    (
        r"bash\s+scripts/ci-shard-selftest\.sh\b",
        "`bash scripts/ci-shard-selftest.sh`",
    ),
    (
        r"python3\s+scripts/ci-contract-selftest\.py\b",
        "`python3 scripts/ci-contract-selftest.py`",
    ),
)
CQ_GATES_COMMANDS = (
    "make mcp-pin-check",
    "make agents-check",
    "make graphs-check",
    "make orphan-check",
    "make docs-check",
    "bash scripts/gates-speedup-selftest.sh",
    ".githooks/pre-commit",
    "go test -run TestGossip_SubscriptionDrained ./internal/cluster/",
)
PINNED_LINTER_TOOLS = ("golangci-lint", "gosec", "staticcheck")


def read_text(path):
    return path.read_text(encoding="utf-8")


def one_line(text, limit=240):
    flat = " ".join((text or "").split())
    if len(flat) <= limit:
        return flat
    return flat[: limit - 3] + "..."


def parse_jobs(text):
    """Return {job_id: block_text} for jobs at exactly 2-space indent.

    A job block starts at `^  <job-id>:$` inside the top-level `jobs:`
    section and ends at the next `^  \\S` non-comment line. Comment lines
    at 2-space indent are skipped over (not treated as boundaries).
    """
    jobs = {}
    in_jobs = False
    current = None
    buf = []

    def flush():
        if current is not None:
            jobs[current] = "\n".join(buf)

    for line in text.splitlines():
        stripped = line.strip()
        if not in_jobs:
            if re.match(r"^jobs:\s*$", line):
                in_jobs = True
            continue
        if stripped and not line[0].isspace():
            if stripped.startswith("#"):
                continue
            break
        if re.match(r"^  \S", line) and not stripped.startswith("#"):
            flush()
            m = JOB_ID_RE.match(line)
            if m:
                current = m.group(1)
                buf = [line]
            else:
                current = None
                buf = []
            continue
        if current is not None:
            buf.append(line)
    flush()
    return jobs


def non_comment_lines(block):
    return [
        ln for ln in block.splitlines() if not ln.lstrip().startswith("#")
    ]


def has(block, pattern):
    return re.search(pattern, block, re.MULTILINE) is not None


def steps_of(block):
    """Split a job block's `steps:` list into step texts (6-space items)."""
    lines = block.splitlines()
    start = None
    for idx, ln in enumerate(lines):
        if re.match(r"^\s+steps:\s*(?:#.*)?$", ln):
            start = idx + 1
            break
    if start is None:
        return []
    steps = []
    cur = None
    for ln in lines[start:]:
        if re.match(r"^      -\s", ln):
            if cur is not None:
                steps.append("\n".join(cur))
            cur = [ln]
        elif cur is not None:
            cur.append(ln)
    if cur is not None:
        steps.append("\n".join(cur))
    return steps


def shard_matrix(block):
    """Parse `matrix:`'s `shard: [...]` inside one job block -> list[int]|None."""
    lines = block.splitlines()
    mstart = None
    mindent = None
    for idx, ln in enumerate(lines):
        if ln.lstrip().startswith("#"):
            continue
        m = re.match(r"^(\s+)matrix:\s*(?:#.*)?$", ln)
        if m:
            mstart = idx
            mindent = len(m.group(1))
            break
    if mstart is None:
        return None
    for ln in lines[mstart + 1:]:
        if not ln.strip() or ln.lstrip().startswith("#"):
            continue
        indent = len(ln) - len(ln.lstrip())
        if indent <= mindent:
            break
        m = re.match(r"^\s+shard:\s*\[([^\]]*)\]\s*(?:#.*)?$", ln)
        if m:
            raw = m.group(1).strip()
            if not raw:
                return []
            values = []
            for part in raw.split(","):
                part = part.strip()
                if not re.fullmatch(r"\d+", part):
                    return None
                values.append(int(part))
            return values
    return None


def shard_cmd_matches(block, target, total):
    """Return [(line, total_int)] for `make <target> CI_SHARD_TOTAL=<total> ...`."""
    pat = re.compile(
        r"make\s+"
        + re.escape(target)
        + r"\s+CI_SHARD_TOTAL=(\d+)\s+CI_SHARD_INDEX=\$\{\{\s*matrix\.shard\s*\}\}"
    )
    hits = []
    for ln in non_comment_lines(block):
        m = pat.search(ln)
        if m:
            hits.append((ln, int(m.group(1))))
    return hits


def check_shard_job(jobs, job_id, target, expected_matrix, timeout, label):
    errs = []
    block = jobs.get(job_id)
    if block is None:
        return [f"{label}: job `{job_id}` missing from ci.yml"]
    if not has(block, r"^\s+strategy:\s*(?:#.*)?$"):
        errs.append(f"{label}: missing `strategy:`")
    if not has(block, r"^\s+matrix:\s*(?:#.*)?$"):
        errs.append(f"{label}: missing `matrix:`")
    matrix = shard_matrix(block)
    if matrix != expected_matrix:
        errs.append(f"{label}: shard matrix {matrix!r} != {expected_matrix!r}")
    total = expected_matrix[-1] if expected_matrix else None
    hits = shard_cmd_matches(block, target, total)
    if not hits:
        errs.append(
            f"{label}: missing step `make {target} CI_SHARD_TOTAL={total} "
            "CI_SHARD_INDEX=${{ matrix.shard }}`"
        )
    else:
        for _, found_total in hits:
            if found_total != total:
                errs.append(
                    f"{label}: CI_SHARD_TOTAL={found_total} != {total}"
                )
        if matrix is not None and len(matrix) != total:
            errs.append(
                f"{label}: matrix length {len(matrix)} != CI_SHARD_TOTAL {total}"
            )
    if not has(block, rf"^\s+timeout-minutes:\s*{timeout}\s*(?:#.*)?$"):
        errs.append(f"{label}: missing `timeout-minutes: {timeout}`")
    return errs


def toolprov_step_state(block):
    """Return (found, has_if) for the `make test-toolprov` step in a block."""
    for step in steps_of(block):
        if re.search(
            r"(?m)^\s*(?:-\s*)?run:\s*make\s+test-toolprov\s*(?:#.*)?$", step
        ):
            has_if = (
                re.search(
                    r"(?m)^\s+if:\s*(?:\$\{\{\s*)?matrix\.shard\s*==\s*1"
                    r"\s*(?:\}\})?\s*(?:#.*)?$",
                    step,
                )
                is not None
            )
            return True, has_if
    return False, False


def parse_needs(block):
    """Parse a `needs:` value (block list or inline list) -> list[str]|None."""
    lines = block.splitlines()
    for idx, ln in enumerate(lines):
        m = re.match(r"^(\s+)needs:\s*(.*)$", ln)
        if not m:
            continue
        indent = len(m.group(1))
        rest = m.group(2).strip()
        if rest.startswith("["):
            end = rest.rfind("]")
            inner = rest[1:end] if end != -1 else rest[1:]
            entries = [
                p.strip().strip("'\"")
                for p in inner.split(",")
                if p.strip().strip("'\"")
            ]
            return entries
        entries = []
        j = idx + 1
        while j < len(lines):
            ln2 = lines[j]
            if not ln2.strip() or ln2.lstrip().startswith("#"):
                j += 1
                continue
            mm = re.match(r"^(\s+)-\s*([A-Za-z0-9_-]+)\s*(?:#.*)?$", ln2)
            if mm and len(mm.group(1)) > indent:
                entries.append(mm.group(2))
                j += 1
                continue
            break
        return entries
    return None


def check_s7():
    errs = []
    fmt = subprocess.run(
        ["bash", "scripts/fmt-check.sh"],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
    )
    if fmt.returncode != 0:
        errs.append(
            "fmt-check exit="
            + str(fmt.returncode)
            + ": "
            + one_line((fmt.stdout or "") + " " + (fmt.stderr or ""))
        )
    audit = subprocess.run(
        [sys.executable, "scripts/audit-utf8-byte-arithmetic.py"],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
    )
    if audit.returncode != 0:
        errs.append(
            "utf8 audit exit="
            + str(audit.returncode)
            + ": "
            + one_line((audit.stdout or "") + " " + (audit.stderr or ""))
        )
    if errs:
        return False, "green-baseline mirror (fmt-check + utf8 audit) :: " + "; ".join(errs)
    return True, "green-baseline mirror (fmt-check + utf8 audit)"


def check_s8(ci_text):
    jobs = parse_jobs(ci_text)
    errs = check_shard_job(
        jobs,
        "e2e-fast",
        "e2e-fast-shard",
        [1, 2, 3, 4, 5, 6],
        20,
        "S8 e2e-fast",
    )
    if errs:
        return False, "ci.yml e2e-fast 6-shard matrix :: " + "; ".join(errs)
    return True, "ci.yml e2e-fast 6-shard matrix + step + timeout-minutes 20"


def check_s9(ci_text):
    jobs = parse_jobs(ci_text)
    errs = check_shard_job(
        jobs,
        "go-test",
        "go-test-shard",
        [1, 2, 3, 4],
        15,
        "S9 go-test",
    )
    block = jobs.get("go-test")
    if block is not None:
        found, has_if = toolprov_step_state(block)
        if not found:
            errs.append("S9 go-test: missing step `run: make test-toolprov`")
        elif not has_if:
            errs.append(
                "S9 go-test: `make test-toolprov` step lacks `if: matrix.shard == 1`"
            )
    errs += check_shard_job(
        jobs,
        "go-test-race",
        "go-test-race-shard",
        [1, 2, 3],
        15,
        "S9 go-test-race",
    )
    if errs:
        return False, "ci.yml go-test / go-test-race shard matrices :: " + "; ".join(errs)
    return True, "ci.yml go-test 4-shard + go-test-race 3-shard + toolprov if + timeouts 15"


def check_s10(ci_text):
    jobs = parse_jobs(ci_text)
    errs = []

    st = jobs.get("misc-gates")
    if st is None:
        errs.append("job `misc-gates` missing from ci.yml")
    else:
        if not has(st, r"^\s+env:\s*(?:#.*)?$"):
            errs.append("misc-gates: missing job-level `env:`")
        if re.search(
            r"(?m)^\s+MEEPT_SELFTEST_REQUIRE_GO:\s*[\"']1[\"']\s*(?:#.*)?$", st
        ) is None:
            errs.append(
                'misc-gates: missing `MEEPT_SELFTEST_REQUIRE_GO: "1"`'
            )
        cmd_text = "\n".join(non_comment_lines(st))
        for pat, label in MISC_GATE_COMMANDS:
            if re.search(pat, cmd_text) is None:
                errs.append(f"misc-gates: missing {label}")

    for rid in CI_REMOVED_IDS:
        if re.search(rf"(?m)^  {re.escape(rid)}:\s*$", ci_text):
            errs.append(
                f"removed ci.yml job id `{rid}` is still present at 2-space indent"
            )
        elif rid in jobs:
            errs.append(f"removed ci.yml job id `{rid}` still parsed as a job")

    cs = jobs.get("ci-success")
    if cs is None:
        errs.append("job `ci-success` missing from ci.yml")
    else:
        if not has(cs, r"^\s+name:\s*CI success\s*(?:#.*)?$"):
            errs.append("ci-success: missing `name: CI success`")
        needs = parse_needs(cs)
        if needs is None:
            errs.append("ci-success: missing `needs:`")
        else:
            need_set = set(needs)
            if len(needs) != REQUIRED_NEEDS_COUNT:
                errs.append(
                    f"ci-success.needs has {len(needs)} entries, expected {REQUIRED_NEEDS_COUNT} (no duplicates)"
                )
            if need_set != CI_SUCCESS_NEEDS:
                missing = sorted(CI_SUCCESS_NEEDS - need_set)
                extra = sorted(need_set - CI_SUCCESS_NEEDS)
                if missing:
                    errs.append(f"ci-success.needs missing {missing}")
                if extra:
                    errs.append(f"ci-success.needs has extra {extra}")
            if len(set(needs)) != len(needs):
                errs.append("ci-success.needs contains duplicate ids")

    whole_tier = []
    for ln in non_comment_lines(ci_text):
        if re.search(r"\bmake\s+e2e-fast(?!-)", ln):
            whole_tier.append(ln.strip())
    if whole_tier:
        errs.append(
            "whole-tier `make e2e-fast` still present: "
            + "; ".join(whole_tier[:3])
        )

    for jid in SHARD_JOB_IDS:
        blk = jobs.get(jid)
        if blk is None:
            errs.append(f"shard job `{jid}` missing (needed for runs-on check)")
        elif not has(blk, r"^\s+runs-on:\s*ubuntu-latest\s*(?:#.*)?$"):
            errs.append(f"`{jid}`: runs-on is not `ubuntu-latest`")

    e2e = jobs.get("e2e-fast")
    if e2e is not None:
        checkout_ok = False
        for step in steps_of(e2e):
            if "actions/checkout@" in step:
                if has(step, r"^\s+filter:\s*blob:none\s*(?:#.*)?$"):
                    checkout_ok = True
                break
        if not checkout_ok:
            errs.append("e2e-fast: checkout step missing `filter: blob:none`")

    if errs:
        return (
            False,
            "ci.yml misc-gates + ci-success aggregate contract :: "
            + "; ".join(errs),
        )
    return (
        True,
        "ci.yml misc-gates job + removed job ids absent + ci-success 6-id needs + no whole-tier e2e-fast + runs-on + blob:none checkout",
    )


def make_n_targets(target, total):
    proc = subprocess.run(
        [
            "make",
            "-n",
            target,
            f"CI_SHARD_TOTAL={total}",
            "CI_SHARD_INDEX=1",
        ],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        return (
            None,
            f"make -n {target} exit={proc.returncode}: "
            + one_line((proc.stderr or "") + " " + (proc.stdout or "")),
        )
    out = proc.stdout or ""
    for needle in ("scripts/ci-shard.py select", f"--total {total}", "--index 1"):
        if needle not in out:
            return None, f"make -n {target} stdout missing {needle!r}"
    return out, None


def check_s11():
    errs = []
    makefile = read_text(MAKEFILE)

    for target, total in (
        ("e2e-fast-shard", 6),
        ("go-test-shard", 4),
        ("go-test-race-shard", 3),
    ):
        _, err = make_n_targets(target, total)
        if err:
            errs.append(err)

    m = re.search(r"(?m)^RACE_PACKAGE_PATTERNS\s*:?=\s*(.*)$", makefile)
    if not m:
        errs.append("Missing `^RACE_PACKAGE_PATTERNS :=` line in Makefile")
    else:
        value = m.group(1)
        for pkg in ("./internal/cluster/...", "./internal/bus/..."):
            if pkg not in value:
                errs.append(f"RACE_PACKAGE_PATTERNS missing {pkg}")

    lines = makefile.splitlines()
    e2e_idx = None
    for idx, ln in enumerate(lines):
        if re.match(r"^e2e-fast:", ln):
            e2e_idx = idx
            break
    if e2e_idx is None:
        errs.append("`^e2e-fast:` target missing from Makefile")
    else:
        recipe = []
        for ln in lines[e2e_idx + 1:]:
            if ln.startswith("\t"):
                recipe.append(ln.strip())
            elif ln.startswith(" ") or ln.strip() == "":
                continue
            else:
                break
        expected = "go test -tags e2e -count=1 ./e2e/... -p 2"
        if expected not in recipe:
            errs.append(
                f"`e2e-fast:` recipe line {expected!r} not preserved (found {recipe!r})"
            )

    for target in ("test", "test-toolprov"):
        if re.search(rf"(?m)^{re.escape(target)}:", makefile) is None:
            errs.append(f"`^{target}:` target missing from Makefile")

    if errs:
        return (
            False,
            "Makefile shard targets + RACE_PACKAGE_PATTERNS + preserved targets :: "
            + "; ".join(errs),
        )
    return (
        True,
        "Makefile shard dry-run + RACE_PACKAGE_PATTERNS cluster/bus + preserved e2e-fast/test/test-toolprov",
    )


def check_s12(cq_text):
    errs = []
    lines = cq_text.splitlines()

    conc_idx = None
    for idx, ln in enumerate(lines):
        if re.match(r"^concurrency:\s*(?:#.*)?$", ln):
            conc_idx = idx
            break
    if conc_idx is None:
        errs.append("missing top-level `concurrency:` block")
    else:
        block_lines = []
        for ln in lines[conc_idx + 1:]:
            if ln.strip() and not ln[0].isspace():
                break
            block_lines.append(ln)
        cblock = "\n".join(block_lines)
        if re.search(
            r"(?m)^\s+cancel-in-progress:\s*true\s*(?:#.*)?$", cblock
        ) is None:
            errs.append(
                "top-level concurrency block missing `cancel-in-progress: true`"
            )

    for rid in CQ_REMOVED_IDS:
        if re.search(rf"(?m)^  {re.escape(rid)}:\s*$", cq_text):
            errs.append(f"removed job id `{rid}` is still present at 2-space indent")
    jobs = parse_jobs(cq_text)
    for rid in CQ_REMOVED_IDS:
        if rid in jobs:
            if not any(f"`{rid}`" in e for e in errs):
                errs.append(f"removed job id `{rid}` still parsed as a job")

    for kid in CQ_KEPT_IDS:
        if kid not in jobs:
            errs.append(f"kept job id `{kid}` missing from jobs")

    for jid, block in jobs.items():
        needs = parse_needs(block)
        if needs:
            for entry in needs:
                if entry in CQ_REMOVED_IDS:
                    errs.append(
                        f"job `{jid}` needs removed job id `{entry}`"
                    )

    gui = jobs.get("e2e-gui")
    if gui is None:
        errs.append("job `e2e-gui` missing")
    else:
        if not any(
            re.search(r"make\s+e2e-affected-area\s+AREA=gui-flows\b", ln)
            for ln in non_comment_lines(gui)
        ):
            errs.append(
                "e2e-gui: `make e2e-affected-area AREA=gui-flows` command missing"
            )

    if errs:
        return (
            False,
            "code-quality.yml concurrency + job hygiene contract :: "
            + "; ".join(errs),
        )
    return (
        True,
        "code-quality.yml concurrency + removed/kept job ids + no needs on removed + e2e-gui command",
    )


def check_s13():
    errs = []
    ci_text = read_text(CI_YML)
    cq_text = read_text(CQ_YML)
    pinned = ("golangci-lint", "gosec", "staticcheck")
    for label, text in (("ci.yml", ci_text), ("code-quality.yml", cq_text)):
        for line in text.splitlines():
            stripped = line.strip()
            if "go install" not in stripped:
                continue
            if "@latest" in stripped and any(p in stripped for p in pinned):
                errs.append(f"{label}: @latest install for a pinned tool: {stripped}")
    for needle in ("golangci-lint@v2.16.0", "gosec@v2.31.0"):
        if needle not in ci_text:
            errs.append(f"ci.yml missing pin {needle}")
    for needle in ("staticcheck@2026.2.2", "gosec@v2.31.0"):
        if needle not in cq_text:
            errs.append(f"code-quality.yml missing pin {needle}")
    if errs:
        return (False, "linter pins :: " + "; ".join(errs))
    return (
        True,
        "linter pins: golangci-lint@v2.16.0, gosec@v2.31.0, staticcheck@2026.2.2 pinned; none @latest",
    )


def run_check(fn):
    try:
        return fn()
    except Exception as exc:  # noqa: BLE001 - report, keep running other checks
        return False, f"error: {type(exc).__name__}: {exc}"


def main():
    os.chdir(ROOT)
    ci_text = read_text(CI_YML)
    cq_text = read_text(CQ_YML)

    checks = [
        ("S7", lambda: run_check(check_s7)),
        ("S8", lambda: run_check(lambda: check_s8(ci_text))),
        ("S9", lambda: run_check(lambda: check_s9(ci_text))),
        ("S10", lambda: run_check(lambda: check_s10(ci_text))),
        ("S11", lambda: run_check(check_s11)),
        ("S12", lambda: run_check(lambda: check_s12(cq_text))),
        ("S13", check_s13),
    ]

    failed = 0
    for sid, fn in checks:
        ok, detail = fn()
        if ok:
            print(f"PASS: {sid} {detail}")
        else:
            failed += 1
            print(f"FAIL: {sid} {detail}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
