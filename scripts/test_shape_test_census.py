"""Offline tests for scripts/shape-test-census.py (C4 census JSON, B3-1 rules).

The census tool does not need to exist for this file to be valid Python: every
test drives it through subprocess on a self-contained temp fixture tree.
"""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("shape-test-census.py")

ROW_KEYS = {"id", "file", "line", "test", "class", "proof", "retirable"}
CLASS_KEYS = ("roundtrip", "defaults", "enum-names", "behavioral", "other")
SHAPE_CLASSES = {"roundtrip", "defaults", "enum-names"}
PROOFS = {"strictjson", "mapany-ratchet", "exhaustive-linter", "none"}

EXPECTED_CLASSES = {
    "roundtrip": 1,
    "defaults": 1,
    "enum-names": 1,
    "behavioral": 2,
    "other": 0,
}

EXPECTED_TESTS = {
    "TestX_JSONRoundTrip",
    "TestDefaultConfig_X",
    "TestEnumConstants",
    "TestHandleWidget_Persists",
    "TestServeWidget_ReturnsCreated",
}

FIXTURE_FILES = {
    "internal/fix/a.go": """package fix

import "net/http"

// Color enumerates the widget color names.
type Color int

const (
\tColorRed Color = iota
\tColorGreen
\tColorBlue
)

// String maps a Color to its wire name. The exhaustive linter guards coverage.
func (c Color) String() string {
\t//exhaustive:enforce
\tswitch c {
\tcase ColorRed:
\t\treturn "red"
\tcase ColorGreen:
\t\treturn "green"
\tcase ColorBlue:
\t\treturn "blue"
\tdefault:
\t\treturn ""
\t}
}

// Widget is the fixture record marshaled by the round-trip test.
type Widget struct {
\tName  string `json:"name"`
\tCount int    `json:"count"`
}

// Config holds the values asserted by the defaults test.
type Config struct {
\tTimeout int
\tRetries int
}

// DefaultConfig returns the fixture defaults.
func DefaultConfig() Config {
\treturn Config{Timeout: 30, Retries: 3}
}

// HandleWidget is the handler invoked by the behavioral test.
func HandleWidget(w http.ResponseWriter, r *http.Request) {
\tw.WriteHeader(http.StatusOK)
}
""",
    "internal/fix/a_test.go": """package fix

import (
\t"encoding/json"
\t"testing"
)

func TestX_JSONRoundTrip(t *testing.T) {
\tin := Widget{Name: "gear", Count: 2}
\traw, err := json.Marshal(in)
\tif err != nil {
\t\tt.Fatalf("marshal: %v", err)
\t}
\tvar out Widget
\tif err := json.Unmarshal(raw, &out); err != nil {
\t\tt.Fatalf("unmarshal: %v", err)
\t}
\tif out != in {
\t\tt.Fatalf("round trip mismatch: got %+v want %+v", out, in)
\t}
}

func TestDefaultConfig_X(t *testing.T) {
\tcfg := DefaultConfig()
\tif cfg.Timeout != 30 {
\t\tt.Fatalf("Timeout = %d, want 30", cfg.Timeout)
\t}
\tif cfg.Retries != 3 {
\t\tt.Fatalf("Retries = %d, want 3", cfg.Retries)
\t}
}

func TestEnumConstants(t *testing.T) {
\tmembers := []Color{ColorRed, ColorGreen, ColorBlue}
\tseen := map[Color]bool{}
\tfor _, c := range members {
\t\tif seen[c] {
\t\t\tt.Fatalf("duplicate enum member %v", c)
\t\t}
\t\tseen[c] = true
\t}
\tif len(seen) != 3 {
\t\tt.Fatalf("member set size = %d, want 3", len(seen))
\t}
}

func TestHandleWidget_Persists(t *testing.T) {
\trec := httptest.NewRecorder()
\treq := httptest.NewRequest("POST", "/widgets", nil)
\tHandleWidget(rec, req)
\tif rec.Code != 200 {
\t\tt.Fatalf("status = %d, want 200", rec.Code)
\t}
}
""",
    "pkg/fix/b_test.go": """package fix

import (
\t"net/http"
\t"net/http/httptest"
\t"testing"
)

func TestServeWidget_ReturnsCreated(t *testing.T) {
\trec := httptest.NewRecorder()
\treq := httptest.NewRequest("POST", "/widgets/create", nil)
\tServeWidget(rec, req)
\tif rec.Code != http.StatusCreated {
\t\tt.Fatalf("status = %d, want 201", rec.Code)
\t}
}
""",
}


class CensusToolTest(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.tmp = Path(self._tmp.name)
        self.root = self.tmp / "repo"
        for rel, content in FIXTURE_FILES.items():
            path = self.root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8")

    def run_census(self, out_name="census.json"):
        out = self.tmp / out_name
        result = subprocess.run(
            [sys.executable, str(SCRIPT), "--root", str(self.root), "--out", str(out)],
            capture_output=True, text=True, timeout=60)
        return result, out

    def census(self, out_name="census.json"):
        result, out = self.run_census(out_name)
        self.assertEqual(
            result.returncode, 0,
            msg="census tool failed rc=%d: %s" % (result.returncode, result.stderr.strip()))
        self.assertTrue(out.is_file(), "census --out file was not written: %s" % out)
        data = json.loads(out.read_text(encoding="utf-8"))
        return data, result

    def rows_by_test(self, data):
        return {row["test"]: row for row in data["rows"]}

    def test_t1_schema_and_totals(self):
        data, _ = self.census()
        self.assertEqual(data["schema_version"], 1)
        self.assertEqual(data["scope"], ["internal", "pkg", "cmd"])
        self.assertEqual(data["totals"], {"test_files": 2, "tests": 5})
        self.assertEqual(data["classes"], EXPECTED_CLASSES)
        self.assertEqual(sum(data["classes"].values()), data["totals"]["tests"])
        self.assertEqual(len(data["rows"]), 5)
        for row in data["rows"]:
            self.assertEqual(set(row), ROW_KEYS, msg="row keys: %s" % sorted(row))
            self.assertIsInstance(row["id"], str)
            self.assertTrue(row["id"], "row id is empty")
            self.assertIsInstance(row["line"], int)
            self.assertGreater(row["line"], 0)
            self.assertIn(row["class"], CLASS_KEYS)
            self.assertIn(row["proof"], PROOFS)
            self.assertIsInstance(row["retirable"], bool)
            file = row["file"]
            self.assertIsInstance(file, str)
            self.assertFalse(os.path.isabs(file), "row file is absolute: %s" % file)
            self.assertNotIn(str(self.root), file,
                             "row file is not repo-relative: %s" % file)
            self.assertTrue((self.root / file).is_file(),
                            "row file does not resolve under root: %s" % file)
        self.assertEqual(len({row["id"] for row in data["rows"]}), 5,
                         "row ids are not unique")
        self.assertEqual({row["file"] for row in data["rows"]},
                         {"internal/fix/a_test.go", "pkg/fix/b_test.go"})
        self.assertEqual(set(self.rows_by_test(data)), EXPECTED_TESTS)

    def test_t2_proof_attribution_and_retirable(self):
        data, _ = self.census()
        rows = self.rows_by_test(data)
        self.assertEqual(set(rows), EXPECTED_TESTS)

        roundtrip = rows["TestX_JSONRoundTrip"]
        self.assertEqual(roundtrip["class"], "roundtrip")
        self.assertEqual(roundtrip["proof"], "none")
        self.assertIs(roundtrip["retirable"], False)

        enum_names = rows["TestEnumConstants"]
        self.assertEqual(enum_names["class"], "enum-names")
        self.assertEqual(enum_names["proof"], "exhaustive-linter")
        self.assertIs(enum_names["retirable"], True)

        defaults = rows["TestDefaultConfig_X"]
        self.assertEqual(defaults["class"], "defaults")
        self.assertEqual(defaults["proof"], "none")
        self.assertIs(defaults["retirable"], False)

        for name in ("TestHandleWidget_Persists", "TestServeWidget_ReturnsCreated"):
            row = rows[name]
            self.assertEqual(row["class"], "behavioral")
            self.assertIs(row["retirable"], False)

        for row in data["rows"]:
            expected = row["class"] in SHAPE_CLASSES and row["proof"] != "none"
            self.assertIs(row["retirable"], expected,
                          msg="retirable mismatch for row %s" % row["id"])

    def test_t3_determinism_and_summary_line(self):
        result_a, out_a = self.run_census("first.json")
        result_b, out_b = self.run_census("second.json")
        for result in (result_a, result_b):
            self.assertEqual(
                result.returncode, 0,
                msg="census tool failed rc=%d: %s" % (result.returncode, result.stderr.strip()))
        self.assertTrue(out_a.is_file(), "first --out file was not written")
        self.assertTrue(out_b.is_file(), "second --out file was not written")
        self.assertEqual(out_a.read_bytes(), out_b.read_bytes(),
                         "census JSON differs between two runs on the same fixture")

        lines = [line for line in result_a.stdout.splitlines() if line.strip()]
        self.assertEqual(len(lines), 1,
                         msg="expected exactly one summary line on stdout, got: %r" % lines)
        self.assertRegex(lines[0], re.compile(r"(?<!\d)5(?!\d)"),
                         "summary line does not contain the total test count: %r" % lines[0])


if __name__ == "__main__":
    unittest.main()
