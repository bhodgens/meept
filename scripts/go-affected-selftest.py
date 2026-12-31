#!/usr/bin/env python3
"""go-affected-selftest.py - offline unit tests for scripts/go-affected.py.

Pure Python: loads the selector module and feeds fabricated package graphs to
compute_selection(). No Go toolchain and no git repository state are needed,
so it runs in the misc-gates CI job beside the other selftests.

Exit 0 when every case passes, 1 on any failure.
"""

import importlib.util
import os
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TARGET = os.path.join(ROOT, "scripts", "go-affected.py")


def load_module():
    spec = importlib.util.spec_from_file_location("go_affected", TARGET)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def fixture_graph():
    def pkg(d, deps, test_imports=(), has_tests=True):
        return {
            "dir": d,
            "deps": set(deps),
            "test_imports": set(test_imports),
            "has_tests": has_tests,
        }

    return {
        "example.com/m/internal/a": pkg("internal/a", ["example.com/m/internal/a"], ["testing"]),
        "example.com/m/internal/b": pkg("internal/b", ["example.com/m/internal/b", "example.com/m/internal/a"]),
        "example.com/m/internal/c": pkg("internal/c", ["example.com/m/internal/c"]),
        "example.com/m/internal/d": pkg("internal/d", ["example.com/m/internal/d"], ["example.com/m/internal/a"]),
        "example.com/m/internal/e": pkg("internal/e", ["example.com/m/internal/e"], (), False),
        "example.com/m/internal/f": pkg("internal/f", ["example.com/m/internal/f", "example.com/m/internal/e"]),
        "example.com/m/internal/newp": pkg("internal/newp", ["example.com/m/internal/newp"]),
    }


A = "example.com/m/internal/a"
B = "example.com/m/internal/b"
C = "example.com/m/internal/c"
D = "example.com/m/internal/d"
F = "example.com/m/internal/f"
NEWP = "example.com/m/internal/newp"


def main():
    mod = load_module()
    g = fixture_graph()
    failures = []

    def case(name, got, want):
        if got != want:
            failures.append("%s: got %r want %r" % (name, got, want))
            print("FAIL: %s: got %r want %r" % (name, got, want))
        else:
            print("PASS: %s" % name)

    # 1. direct change selects the package and its importers (incl. test-only importers)
    r = mod.compute_selection(g, ["internal/a/a.go"])
    case("direct+importers", r["selected"], sorted([A, B, D]))
    case("direct mode", r["mode"], "selected")

    # 2. changed package without tests selects dependents with tests
    r = mod.compute_selection(g, ["internal/e/e.go"])
    case("no-test pkg selects dependents", r["selected"], [F])

    # 3. non-Go file inside a package dir (testdata) maps to that package
    r = mod.compute_selection(g, ["internal/a/testdata/fixture.json"])
    case("testdata maps to package", r["selected"], sorted([A, B, D]))

    # 4. doc-only change selects nothing
    r = mod.compute_selection(g, ["docs/notes.md"])
    case("docs only", (r["mode"], r["selected"]), ("none", []))

    # 5. unknown file at repo root fails open to every tested package
    r = mod.compute_selection(g, ["Makefile"])
    case("root Makefile fail-open", r["mode"], "full")
    case(
        "full selects all tested",
        r["selected"],
        sorted([A, B, C, D, F, NEWP]),
    )

    # 6. ignored e2e path does not force a full run
    r = mod.compute_selection(g, ["e2e/suites/smoke/smoke_test.go"])
    case("e2e path ignored", (r["mode"], r["selected"]), ("none", []))

    # 7. ignored flutter path does not force a full run
    r = mod.compute_selection(g, ["ui/flutter_ui/lib/main.dart"])
    case("flutter path ignored", (r["mode"], r["selected"]), ("none", []))

    # 8. unignored non-package path fails open
    r = mod.compute_selection(g, ["scripts/ci-shard.py"])
    case("scripts path fail-open", r["mode"], "full")

    # 9. new package with tests selects itself
    r = mod.compute_selection(g, ["internal/newp/newp.go"])
    case("new pkg selects itself", r["selected"], [NEWP])

    # 10. empty diff selects nothing
    r = mod.compute_selection(g, [])
    case("empty diff", (r["mode"], r["selected"]), ("none", []))

    # 11. canary rate 1.0 adds every skipped package
    r = mod.compute_selection(g, ["internal/a/a.go"], canary_rate=1.0, seed="run-1")
    case("canary 1.0", r["selected"], sorted([A, B, C, D, F, NEWP]))

    # 12. canary deterministic for a seed, and 0.0 is a no-op
    r0 = mod.compute_selection(g, ["internal/a/a.go"], canary_rate=0.0, seed="run-1")
    case("canary 0.0 no-op", r0["selected"], sorted([A, B, D]))
    r1 = mod.compute_selection(g, ["internal/a/a.go"], canary_rate=0.5, seed="run-1")
    r2 = mod.compute_selection(g, ["internal/a/a.go"], canary_rate=0.5, seed="run-1")
    case("canary deterministic", r1["selected"], r2["selected"])

    # 13. trailing-newline / ./ normalisation
    r = mod.compute_selection(g, ["./internal/a/a.go"])
    case("dot-slash normalised", r["selected"], sorted([A, B, D]))

    # 14. custom ignore prefix is honoured
    r = mod.compute_selection(g, ["custom/x.txt"], ignore_prefixes=("custom",))
    case("custom ignore", (r["mode"], r["selected"]), ("none", []))

    if failures:
        print("go-affected-selftest: %d failure(s)" % len(failures))
        return 1
    print("go-affected-selftest: all cases passed")
    return 0


if __name__ == "__main__":
    sys.exit(main())
