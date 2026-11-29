# Sandbagging audit: ~/git/meept

Date: 2026-11-29. Skill: sandbagging-audit v1.0.0.
Read-only audit. No product files changed. One scratch worktree was created
under /tmp and removed after the run.

## Verdict

Do not treat the green suite as proof of a healthy security boundary. One
P1 finding is verified: a command-fence guard test fails on a clean
checkout of HEAD, and the command the guard must deny passes the real
production fence stage. All other scanner leads triage to false positives.

## Finding F1 (P1, VERIFIED): traversal guard admits `../../../../etc/passwd`

- Test: `internal/agent/executor_m3_commandscan_pins_test.go:65-75`,
  `TestExecutor_CommandScanTraversalStillDenied`. Assertion at line 74 fails
  with "traversal command allowed — the M3 mitigation must not weaken the
  traversal guard".
- Command under test: `cat ../../../../etc/passwd` (test line 71).
- Scan HEAD: `91585cde6`. Test run in clean detached worktree at that HEAD.
- HEAD moved during the audit to `7bb5cbf2f`; a diff of
  `internal/security/fence.go`, `fence_stage.go`, `engine.go`, and the test
  across `91585cde6..7bb5cbf2f` is empty. The finding applies at the new HEAD.
- Package result: `go test ./internal/agent` -> FAIL after 107.861s. All
  other packages tested passed: internal/llm, internal/stt,
  internal/memory/tierpolicy, internal/tools/builtin, cmd/meept,
  internal/daemon, internal/transport, internal/auth.

### Evidence (runtime probe, clean worktree)

A temporary test called the real session fence stage and the real executor
pipeline:

- `newSessionFenceFactory(...)(jail, ...).CheckCommand("cat ../../../../etc/passwd", jail)`
  returned `<nil>`.
- The real executor `Execute` for `cat ../../../../etc/passwd` returned
  `success=true` with no error.
- The same call for `cat /etc/passwd` also returned `success=true`.
- The relative-shape pins from the same test file pass: `git log
  --format=%h..%s`, `echo a..b`, `env X=Y..Z printenv X`.

### Root cause (file:line chain)

1. `internal/security/fence.go:617-623` classifies a token as path-like only
   when it starts with `/`, `~`, `./`, `..`, `../`, or contains `/../`.
   `../../../../etc/passwd` starts with `../`, so it IS classified as
   path-like.
2. `internal/security/fence.go:485-487` sends that token to `CheckPath(path,
   "read")`.
3. `internal/security/fence.go:403-411` `CheckCommand` validates the
   workDir, then `internal/security/fence.go:204-205` calls `CheckPath`,
   which routes to `checkPath` at line 283.
4. `internal/security/fence.go:294-300` resolves a relative path with
   `filepath.Abs(path)`. `filepath.Abs` uses the PROCESS cwd, not the
   `workDir` argument to `CheckCommand`. No workDir is threaded into
   `CheckPath`.
5. `internal/security/fence.go:315-330` compares that process-cwd-resolved
   path to the session jail. In the test environment the process cwd is
   inside the jail, so a four-level traversal resolves inside the jail and
   is admitted.
6. `internal/agent/fence_stage.go:103-105` `jailedFenceStage.CheckCommand`
   delegates straight to `FenceChecker.CheckCommand` without applying the
   jail itself. `internal/agent/fence_stage.go:179-189` builds that stage
   with the session root, but only `CheckPathJailed` uses the jail; command
   tokens go through plain `CheckPath`.
7. `internal/security/engine.go:601-607` is the central decision path for
   `ActionShellExecute`; it calls `fc.CheckCommand(details["command"],
   workDir)`. That is the path the failing test exercises.
8. `internal/tools/builtin/shell.go:599-620` adds a second guard phase in
   the real shell tool. Whether runtime confinement adds a further boundary
   in the operator's deployment was not tested here.

### Impact

A relative traversal in a shell command is validated against the daemon
process cwd, not the session workDir. In the tested shape, the guard admits
a command the repo's own non-vacuity control says must be denied. This is a
weakened guard with a red test that is present in the tree.

### Fix direction

Thread `workDir` into the per-token `CheckPath` call in `CheckCommand` and
resolve relative tokens against it. Add a case to
`TestExecutor_CommandScanTraversalStillDenied` that runs from a process cwd
outside the jail, so the test fails on the process-cwd resolution bug rather
than passing by accident of cwd. Keep the relative-shape pins green.

## Scanner triage

- Tree scan: 3,286 candidates on the dirty working tree. 2,207 are under
  `.hermes/`, a support directory of audit artifacts and worktrees.
- Product-ish candidates: 1,079. Severity: 7 P0, 86 P1, 492 P2, 494 P3.
- All 7 product-ish P0 hits are SA12 placeholder-secret matches on literal
  strings such as `"<redacted>"`, `placeholder-google-oauth-client-secret`,
  and the `"default"` phase name in `internal/agent/loop.go:6569`. These are
  redaction constants and a phase name, not credentials.
- The 22 SA15-ci-bypass hits are `|| true` on non-blocking steps: the
  fieldguard step at `.github/workflows/code-quality.yml:191`, the test
  recorder at line 282, and setup/cleanup steps in the Makefile. The actual
  test gate at line 278 uses `set -o pipefail` and keeps the `go test` exit
  code.
- The 259 SA15-skip-marker hits are ordinary environment and helper skips
  in tests. No skip added in the same change as the code it would catch was
  identified.
- SA06-cross-boundary-fallback hits are comments describing deliberate
  "no cloud fallback" contracts, IP-address fallbacks to `RemoteAddr`, and
  refusal surfacing in `internal/llm/anthropic.go:1597-1604`. No silent
  local-to-paid fallback was found.
- SA13-fake-class hits are opt-in e2e fakes:
  `internal/tools/builtin/fake_search_provider.go` is gated by
  `MEEPT_E2E_FAKE_SEARCH` and documented as "never set in production".
- SA09 TLS hit `internal/transport/http_client.go:147` is a documented
  loopback/self-signed default with pinning that forces verification on at
  line 155.
- SA07 `threads = 4` in `internal/stt/whisper.go:129` is a fallback when
  config is unset. Not measured as a downgrade.
- Diff scan against HEAD: 0 candidates, because the working tree changes
  were not committed. The uncommitted changes were reviewed by hand: the
  llama-swap gate fix replaces a permanent `SetProcessAliveProbe(nil)` with
  a standalone checker, and the deps-check test fixtures switch to a token
  shape both parser versions accept. Both changes are explained in code
  comments and neither weakens an assertion.

## Claim ledger

- "All apps look green / tests pass" -> BROKEN for the command-fence guard:
  `TestExecutor_CommandScanTraversalStillDenied` fails on clean HEAD.
- "A genuine traversal that escapes the jail is still refused" -> BROKEN.
- "Relative `..` tokens in non-path positions are allowed" -> HOLDS. The
  three M3 relative-shape pins pass.
- "CI test gate fails on red tests" -> HOLDS. `set -o pipefail` preserves
  the `go test` status; the `|| true` is on the recorder step.
- "Fakes never enter the product path" -> HOLDS for the fake search
  provider, which is env-gated and documented.

## Scope and limits

- No second model family was used for independent review.
- Full `make test` was not run. Nine packages were run in a clean worktree.
- The working tree was dirty at scan time with uncommitted gate changes;
  verification used a clean detached worktree at the scan HEAD. HEAD moved
  during the audit; the relevant files did not change.
- Runtime confinement at shell execution was not exercised. The verified
  finding is at the fence/permission decision layer.
