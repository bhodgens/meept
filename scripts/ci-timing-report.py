#!/usr/bin/env python3
"""CI timing report (master C5 JSON + branch B4-1 markdown).

Reads a GitHub Actions run's jobs (from `gh run view <id> --json jobs`, or a
saved JSON file via --input) and reports per-job queue/run seconds plus the
critical path through the `ci-success` needs set.

Definitions (master C5):
  queue_s            = startedAt - createdAt
  run_s              = completedAt - startedAt
  critical_path_s    = latest completedAt among completed jobs in the
                       ci-success needs set - earliest createdAt in the run
  critical_path_jobs = critical-set jobs finishing within 5% of the latest
                       critical-set finish
  job.critical_path  = job is in the needs set AND within that 5% window

Addendum 2027-01-01 (supersedes the leaf's 9-job needs list): the needs set
is the CURRENT ci-success needs from .github/workflows/ci.yml (the 6 entries
at ci.yml:491-497). Needs names absent from a given input's jobs are ignored;
jobs[] includes every job present in the input.

Usage:
  python3 scripts/ci-timing-report.py --run <id> [--repo bhodgens/meept] [--json OUT]
  python3 scripts/ci-timing-report.py --input <run.json> [--json OUT]

With --json, only the C5 JSON is written (to OUT, or stdout when OUT is "-").
Without --json, the B4-1 markdown table is printed to stdout.
"""
import argparse
import json
import subprocess
import sys
from datetime import datetime, timezone

SCHEMA_VERSION = 1
DEFAULT_REPO = "bhodgens/meept"
DEFAULT_WORKFLOW = "CI"

# CURRENT ci-success needs set (.github/workflows/ci.yml ci-success, after the
# 6-entry needs list). Names absent from an input's jobs are ignored.
CRITICAL_PATH_JOB_NAMES = [
    "go-static-analysis",
    "misc-gates",
    "go-test-race",
    "go-test",
    "e2e-fast",
    "deadcode",
]

MARKDOWN_HEADER = "| job | status | conclusion | queue_s | run_s | critical_path |"
MARKDOWN_SEPARATOR = "| --- | --- | --- | --- | --- | --- |"


def parse_utc(text):
    """Parse an ISO-8601 timestamp into an aware UTC datetime, or None."""
    if not isinstance(text, str) or not text:
        return None
    value = text.strip()
    if value.endswith(("Z", "z")):
        value = value[:-1] + "+00:00"
    try:
        parsed = datetime.fromisoformat(value)
    except ValueError:
        return None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


def seconds_between(start, end):
    """Whole seconds from start to end, or None when either is missing."""
    if start is None or end is None:
        return None
    return int((end - start).total_seconds())


def build_report(run, run_id, workflow):
    """Build the C5 report dict from a run payload with a 'jobs' list."""
    jobs = run.get("jobs")
    if not isinstance(jobs, list):
        raise ValueError("input JSON must contain a 'jobs' list")

    needs_set = set(CRITICAL_PATH_JOB_NAMES)
    entries = []
    earliest_created = None
    for raw in jobs:
        if not isinstance(raw, dict):
            raise ValueError("each job must be a JSON object")
        name = raw.get("name") or ""
        created = parse_utc(raw.get("createdAt"))
        started = parse_utc(raw.get("startedAt"))
        completed = parse_utc(raw.get("completedAt"))
        if created is not None and (earliest_created is None or created < earliest_created):
            earliest_created = created
        entries.append(
            {
                "name": name,
                "status": raw.get("status") or "",
                "conclusion": raw.get("conclusion") or "",
                "queue_s": seconds_between(created, started),
                "run_s": seconds_between(started, completed),
                "critical_path": False,
                "_completed": completed,
            }
        )

    # Latest finish among COMPLETED jobs in the needs set (absent names ignored).
    critical_finish = None
    for entry in entries:
        if entry["name"] in needs_set and entry["_completed"] is not None:
            finish = entry["_completed"]
            if critical_finish is None or finish > critical_finish:
                critical_finish = finish

    critical_path_s = 0
    if critical_finish is not None and earliest_created is not None:
        critical_path_s = max(0, int((critical_finish - earliest_created).total_seconds()))

    # Within 5% of the latest critical finish (inclusive).
    window_s = critical_path_s * 0.05
    critical_path_jobs = []
    for entry in entries:
        completed = entry["_completed"]
        if entry["name"] in needs_set and completed is not None and critical_finish is not None:
            if (critical_finish - completed).total_seconds() <= window_s:
                entry["critical_path"] = True

    # critical_path_jobs in needs-list order for deterministic output.
    order = {name: index for index, name in enumerate(CRITICAL_PATH_JOB_NAMES)}
    flagged = [entry["name"] for entry in entries if entry["critical_path"]]
    critical_path_jobs = sorted(flagged, key=lambda n: (order.get(n, len(order)), n))

    report_jobs = [
        {key: entry[key] for key in ("name", "status", "conclusion", "queue_s", "run_s", "critical_path")}
        for entry in entries
    ]
    return {
        "schema_version": SCHEMA_VERSION,
        "run_id": run_id,
        "workflow": workflow,
        "jobs": report_jobs,
        "critical_path_s": critical_path_s,
        "critical_path_jobs": critical_path_jobs,
    }


def render_markdown(report):
    """Render the B4-1 markdown table plus footer (input job order)."""
    lines = [MARKDOWN_HEADER, MARKDOWN_SEPARATOR]
    for job in report["jobs"]:
        lines.append(
            "| {name} | {status} | {conclusion} | {queue} | {run} | {cp} |".format(
                name=job["name"],
                status=job["status"],
                conclusion=job["conclusion"],
                queue=_num(job["queue_s"]),
                run=_num(job["run_s"]),
                cp="true" if job["critical_path"] else "false",
            )
        )
    lines.append("")
    lines.append(
        "critical_path_s={} jobs={}".format(
            report["critical_path_s"], ",".join(report["critical_path_jobs"])
        )
    )
    return "\n".join(lines) + "\n"


def _num(value):
    return "-" if value is None else str(value)


def load_run_from_gh(run_id, repo):
    """Fetch the jobs payload for a run id via `gh run view --json jobs`."""
    cmd = ["gh", "run", "view", str(run_id), "--repo", repo, "--json", "jobs"]
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, timeout=120)
    except FileNotFoundError:
        raise RuntimeError("gh CLI not found; cannot fetch run {}".format(run_id))
    except subprocess.TimeoutExpired:
        raise RuntimeError("gh run view timed out for run {}".format(run_id))
    if proc.returncode != 0:
        detail = (proc.stderr or proc.stdout or "").strip()
        raise RuntimeError(
            "gh run view failed for run {} (exit {}): {}".format(run_id, proc.returncode, detail)
        )
    try:
        return json.loads(proc.stdout)
    except json.JSONDecodeError as exc:
        raise RuntimeError("gh run view returned invalid JSON: {}".format(exc))


def load_run_from_input(path):
    try:
        with open(path, encoding="utf-8") as handle:
            return json.load(handle)
    except OSError as exc:
        raise RuntimeError("cannot read --input {}: {}".format(path, exc))
    except json.JSONDecodeError as exc:
        raise RuntimeError("--input {} is not valid JSON: {}".format(path, exc))


def main(argv=None):
    parser = argparse.ArgumentParser(description="CI timing report (C5 JSON + B4-1 markdown)")
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--run", help="GitHub Actions run id (fetched via gh run view)")
    source.add_argument("--input", help="path to a saved `gh run view --json jobs` JSON file")
    parser.add_argument("--repo", default=DEFAULT_REPO, help="owner/repo for --run (default %s)" % DEFAULT_REPO)
    parser.add_argument("--json", dest="json_out", metavar="OUT", help="write C5 JSON to OUT ('-' for stdout)")
    args = parser.parse_args(argv)

    try:
        if args.run is not None:
            try:
                run_id = int(args.run)
            except ValueError:
                raise RuntimeError("--run must be a numeric run id, got {!r}".format(args.run))
            run = load_run_from_gh(run_id, args.repo)
            workflow = DEFAULT_WORKFLOW
        else:
            run = load_run_from_input(args.input)
            raw_id = run.get("run_id", 0) if isinstance(run, dict) else 0
            try:
                run_id = int(raw_id) if raw_id is not None else 0
            except (TypeError, ValueError):
                run_id = 0
            workflow = run.get("workflow") if isinstance(run, dict) and isinstance(run.get("workflow"), str) else DEFAULT_WORKFLOW

        report = build_report(run, run_id, workflow)
    except (RuntimeError, ValueError) as exc:
        print("ci-timing-report: error: {}".format(exc), file=sys.stderr)
        return 1

    if args.json_out:
        payload = json.dumps(report, indent=2, sort_keys=False) + "\n"
        if args.json_out == "-":
            sys.stdout.write(payload)
        else:
            try:
                with open(args.json_out, "w", encoding="utf-8") as handle:
                    handle.write(payload)
            except OSError as exc:
                print("ci-timing-report: error: cannot write --json {}: {}".format(args.json_out, exc), file=sys.stderr)
                return 1
    else:
        sys.stdout.write(render_markdown(report))
    return 0


if __name__ == "__main__":
    sys.exit(main())
