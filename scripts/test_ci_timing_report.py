"""Contract tests for scripts/ci-timing-report.py (master C5 + branch B4-1).

The tool is driven via subprocess against the recorded run fixture
scripts/testdata/ci-run-fixture.json, which mirrors the output shape of
`gh run view <id> --json jobs`:
  {"jobs": [{name, status, conclusion, createdAt, startedAt, completedAt, ...}]}

Fixture arithmetic (all timestamps UTC, whole seconds):
  every job createdAt       = 2026-12-29T10:00:00Z (earliest createdAt = run start)
  e2e-fast queued 30s       -> startedAt   10:00:30Z
  e2e-fast ran 1980s        -> completedAt 10:33:30Z (latest finish)
  critical_path_s = 10:33:30Z - 10:00:00Z = 2010s
  The 5% window is 5% of 2010s = 100.5s. The next-latest job, go-test-race,
  finishes at 10:14:00Z, 1170s before e2e-fast, so critical_path_jobs is
  exactly ["e2e-fast"] and every other job ends well over 5% earlier.

Definitions (master C5):
  queue_s         = startedAt - createdAt
  run_s           = completedAt - startedAt
  critical_path_s = latest completedAt in the ci-success needs set
                    - earliest createdAt in the run
  critical_path_jobs = jobs whose completedAt is within 5% of the latest
"""
import json
from datetime import datetime
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
REPO_ROOT = HERE.parent
SCRIPT = HERE / "ci-timing-report.py"
FIXTURE = HERE / "testdata" / "ci-run-fixture.json"

# The ci-success needs set as frozen by the 04/00T leaf (ci.yml:404-415).
CRITICAL_PATH_JOB_NAMES = [
    "go-static-analysis",
    "python-audits",
    "go-test-race",
    "go-test",
    "go-setter-tests",
    "pkg-id-tests",
    "e2e-fast",
    "deadcode",
    "census-selftest",
]
MARKDOWN_HEADER = "| job | status | conclusion | queue_s | run_s | critical_path |"
MARKDOWN_FOOTER = "critical_path_s=2010 jobs=e2e-fast"


def parse_utc(text):
    return datetime.fromisoformat(text.replace("Z", "+00:00"))


def load_fixture_jobs():
    with FIXTURE.open(encoding="utf-8") as handle:
        return json.load(handle)["jobs"]


class TimingReportTestCase(unittest.TestCase):
    def run_tool(self, *args):
        return subprocess.run(
            [sys.executable, str(SCRIPT), *args],
            capture_output=True,
            text=True,
            timeout=60,
            cwd=str(REPO_ROOT),
        )

    def assert_tool_succeeded(self, result):
        self.assertEqual(
            result.returncode,
            0,
            "ci-timing-report.py exited {}\nstdout:\n{}\nstderr:\n{}".format(
                result.returncode, result.stdout, result.stderr
            ),
        )


class JsonOutputTest(TimingReportTestCase):
    def test_schema_and_critical_path(self):
        fixture_jobs = load_fixture_jobs()
        with tempfile.TemporaryDirectory() as tmp:
            out_path = Path(tmp) / "timing.json"
            result = self.run_tool("--input", str(FIXTURE), "--json", str(out_path))
            self.assert_tool_succeeded(result)
            self.assertTrue(
                out_path.exists(),
                "expected --json to write {}".format(out_path),
            )
            report = json.loads(out_path.read_text(encoding="utf-8"))

        self.assertEqual(report.get("schema_version"), 1)
        self.assertIn("run_id", report)
        self.assertIn("workflow", report)
        self.assertIsInstance(report["workflow"], str)

        jobs = report.get("jobs")
        self.assertIsInstance(jobs, list)
        self.assertEqual(len(jobs), len(CRITICAL_PATH_JOB_NAMES))
        by_name = {job["name"]: job for job in jobs}
        self.assertEqual(sorted(by_name), sorted(CRITICAL_PATH_JOB_NAMES))

        fixture_by_name = {job["name"]: job for job in fixture_jobs}
        for name, job in by_name.items():
            for key in ("name", "status", "conclusion", "queue_s", "run_s", "critical_path"):
                self.assertIn(key, job, "job {} missing key {}".format(name, key))
            self.assertIsInstance(job["critical_path"], bool)
            source = fixture_by_name[name]
            expected_queue = int(
                (parse_utc(source["startedAt"]) - parse_utc(source["createdAt"])).total_seconds()
            )
            expected_run = int(
                (parse_utc(source["completedAt"]) - parse_utc(source["startedAt"])).total_seconds()
            )
            self.assertEqual(job["queue_s"], expected_queue, "queue_s for {}".format(name))
            self.assertEqual(job["run_s"], expected_run, "run_s for {}".format(name))
            self.assertEqual(job["status"], "completed")
            self.assertEqual(job["conclusion"], "success")

        e2e = by_name["e2e-fast"]
        self.assertEqual(e2e["queue_s"], 30)
        self.assertEqual(e2e["run_s"], 1980)
        self.assertTrue(e2e["critical_path"])

        self.assertEqual(report.get("critical_path_s"), 2010)
        self.assertEqual(report.get("critical_path_jobs"), ["e2e-fast"])
        flagged = sorted(job["name"] for job in jobs if job["critical_path"])
        self.assertEqual(flagged, ["e2e-fast"])


class MarkdownOutputTest(TimingReportTestCase):
    def test_stdout_table_header_and_footer(self):
        result = self.run_tool("--input", str(FIXTURE))
        self.assert_tool_succeeded(result)
        self.assertIn(MARKDOWN_HEADER, result.stdout)
        self.assertIn(MARKDOWN_FOOTER, result.stdout)


if __name__ == "__main__":
    unittest.main()
