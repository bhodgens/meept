# F13 — daemon LOW batch (L13, L16)

Date: 2026-11-27 · Scope: fix wave, shared tree (main, moving HEAD)
Source findings: 2026-11-27-bughunt.md L13/L16; 04-daemon-rpc-comm.md D-3; 05-voice-tools-others.md T-8.

## L13 / D-3 — eviction-flush log truth — FIXED, commit `4d3de7790`

- File: `internal/daemon/components.go` (`Start()` tiers-disabled branch).
- `StartWorkingTierFlush` returns nil (no goroutine armed) when
  `mmgr.Episodic() == nil` (`tiers_engine.go:462-463`), but `Start()`
  unconditionally logged "working-tier eviction flush started".
- Fix: gate the log on the armed stop func (`c.workingTierFlushStop != nil`).
  Real start keeps the old line; the nil case now logs
  "working-tier eviction flush not armed (no episodic store)".
- Gate: `go test -count=1 ./internal/daemon/` green (45.9s) before commit;
  all 22 pre-commit checks passed.
- Commit: `4d3de7790 fix(daemon): eviction-flush start log reflects whether
  the drain actually armed (bughunt L13/D-3)` — 1 file, +9/-1.

## L16 / T-8 — drainWebhookRounds dead code — DELETED (code on main; attribution anomaly)

- Caller census: zero non-test callers repo-wide (only definition + one
  comment in `webhook_trigger.go`; two uses in `webhook_l11_pins_test.go`).
- Disposition: deleted the `(m *Manager) drainWebhookRounds` method from
  `webhook_trigger.go`; the bounded drain moved into the test file as
  `drainWebhookRoundsForTest(t, m, d)` so both L11 leak pins keep asserting
  exactly what they did (burst-leak pin + shutdown-ctx leak pin). Updated
  the L11(3) comment that referenced the old name. No production rewiring.
- Gate: `go test -count=1 ./internal/employee/` green (36.5s full package;
  webhook subset 1.2s re-verified at final HEAD). gofmt clean, go vet clean;
  deadcode gate at baseline.
- Attribution anomaly: the commit carrying these changes is
  `def376050` ("fix(security): fence dequotes assignment values ..."), NOT a
  dedicated F13/L16 commit. My staged employee files were swept into that
  commit (author "e2e", likely an e2e-rig or sibling process running with
  staged state). The hunks are byte-identical to what this fixer authored
  (verified via `git show def376050 -- internal/employee/`). The change is
  on main and green, but the concern-split commit (b) does not exist as a
  standalone ref and was not rewritten post-landing (shared-tree rule).

## Files touched

- `internal/daemon/components.go` (owned: Start() log site only)
- `internal/employee/webhook_trigger.go` (owned)
- `internal/employee/webhook_l11_pins_test.go` (owned)

Not touched: voice_employee.go (F3's), internal/rpc, internal/comm,
pkg/security, internal/plan.

## Pins

No new pins required (log-truth + dead-code disposition), per task. Existing
suites verified green at final HEAD for both touched packages.
