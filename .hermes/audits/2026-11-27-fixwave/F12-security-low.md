# F12 — security LOW batch fix wave report (2026-11-27)

Scope: L6 (S-7 SwapStore sweep TOCTOU), L7 (S-8 tokenizer quoted values),
L8 (S-9 duration tripwire map-of-struct walk). Base: main @ 70c79cff.
Branch: main. Concern-split commits, each gated on
`go test -count=1 ./internal/security/ ./pkg/security/` (+ ./internal/config/ for L8).

## Commits

| Commit | Concern | Files |
|--------|---------|-------|
| 27841208d | L6/S-7 — SwapStore sweep TOCTOU | internal/security/pii/store.go, internal/security/pii/bughunt_f12_s7_toput_pin_test.go |
| 94f584490 | L7/S-8 — fence dequote both sides + tokenizer pins | internal/security/fence.go, internal/security/fence_s8_quoted_value_pins_test.go |
| 37e50f597 | L8/S-9 — tripwire map-of-struct walk + name patterns | internal/config/bughunt_a311_pin_test.go, internal/config/bughunt_f12_s9_tripwire_pins_test.go |

## L6 / S-7 — SwapStore sweep TOCTOU (audit 02-security-fence.md S-7)

Root cause confirmed as audited: `Put` collected expired rows under the
lock, then ran an unconditional disk DELETE and a blind mirror prune
after unlocking. A concurrent re-Put of the same (session, token) in that
window upserts the SAME primary key with a fresh expiry; the sweep then
erased the fresh mapping from both disk and memory while the second Put
had already returned nil.

Fix (`internal/security/pii/store.go`):
- Each swept row now carries its captured expiry (`expiredDiskRow`).
- Disk DELETE runs with `AND expiry = ?` — a refreshed row never matches.
- Mirror prune re-checks each key under the lock (`sweepExpiryOf`
  compare) — only still-expired rows are evicted. Sweep stays bounded
  (same single lock pass, one DELETE per swept row).
- The two phases are extracted into `SwapStore.sweepDeleteAndPrune` so
  the pin drives the REAL production code (my first pin replicated the
  phases inline and was vacuous — production reverts did not affect it).
- Prune gate changed from `len(expDisk)` to `len(expMem)+len(expFwd)`,
  closing the audited orphan-fwd hole when `splitStoreKey` fails.

Pin (`TestSwapStore_RePutDuringSweepSurvives_S7`): collect phase
replicated under the lock, re-Put of the swept key, then the REAL
`sweepDeleteAndPrune` — the refreshed row survives in `st.mem`, `st.fwd`,
on disk, and through `Resolve`, while a still-expired sibling is still
evicted. Non-vacuity proven: reverting the guards inside
`sweepDeleteAndPrune` fails the pin on the mirror assertion.

## L7 / S-8 — KEY="a b" tokenizer split (audit S-8)

**Audit headline claim is WRONG at HEAD and was NOT "fixed" as claimed.**
`tokenizeCommand` has been quote-aware since d0733f3d8 (pre-window):
verified live — `KEY="a b"` tokenizes to exactly `["KEY=a b"]`; nothing
splits. No tokenizer change was needed or made; the quote-aware behavior
is now pinned instead.

What WAS real at HEAD is the other half of the finding:
`extractPathFromToken`'s quote trim was one-sided (`strings.TrimLeft`), so
`KEY="'/etc/hosts'"` extracted `/etc/hosts'` and `--out='/tmp/x y'`
extracted `/tmp/x y'` — trailing quote residue in the string the fence
judges. Inert today (checkPath is content-agnostic), but any future
lookup/exists check on the extracted form would judge a nonexistent path.

Fix (`internal/security/fence.go`): the assignment-value dequote strips
BALANCED shell quotes, looping so doubly quoted values fully dequote;
unbalanced openers stay as-is (shell syntax error, never executes);
unquoted values keep every quote character (`weird"name'.txt` is a legal
filename). Splits on the FIRST `=` unchanged.

Pins (`fence_s8_quoted_value_pins_test.go`), both audit directions:
(1) tokenizer keeps quoted values as one token + fence-level verdict on
the full quoted path; (2) dequote correctness table (balanced, doubled,
interior, unquoted). Non-vacuity proven: reverting to TrimLeft fails six
assertions.

## L8 / S-9 — duration tripwire map-of-struct walk (audit S-9)

Root cause confirmed as audited: `walkStringDurationFields` recursed only
through Ptr/Slice/Struct, and `durShapeKey` missed period/every/cooldown/
backoff/stale_after/max_age/grace/delay/wait. Live-schema sweep re-run:
no live miss today (the seven registered keys + otlp `export_interval`,
a `time.Duration`, are all that exists).

Fix (test-only, `internal/config/bughunt_a311_pin_test.go`):
- Map VALUE types that resolve to structs are now walked.
- Trap found while implementing: a `PkgPath() == ""` guard copied from
  the struct-field arm would have silently skipped every same-package
  map leaf — for a NAMED struct type `PkgPath()` returns the package
  path; the empty-string marker only applies to struct-literal field
  types. The map arm deliberately has no PkgPath guard (documented
  in-place).
- Nine name alternates added to `durShapeKey`.

Pins (`bughunt_f12_s9_tripwire_pins_test.go`): the tripwire FIRES on a
synthetic map-of-struct leaf carrying `shutdown_period`/`cooldown`
(discovered AND flagged unregistered, controls invisible), and every
new/pre-existing pattern matches with non-duration names unmatched.
Non-vacuity proven twice: deleting the map arm fails pin 1 (and caught a
second real bug — the PkgPath guard — because the first "fix" passed the
live-schema run while the synthetic pin failed).

## Verification

- `go test -count=1 ./internal/security/ ./pkg/security/ ./internal/config/` — green at each commit.
- `gofmt -l` clean on all touched dirs; `go vet` clean.
- All three pins proven non-vacuous by targeted production-code revert.
- Existing pins kept green: A310 (pii), #179 kv + M3 (fence), A311 (config).

## Shared-tree incidents (for the orchestrator)

- Sibling sessions committed concurrently throughout. My L7 commit
  initially swept in STAGED-but-uncommitted sibling work
  (internal/employee T-8 deadcode + an F15 audit note) because those
  files were sitting in the shared index. Repair attempt: reset+recommit;
  it collided with sibling 16a62cd9f mid-flight (ref moved under the
  pre-commit hook). NET RESULT: no content lost — the employee deadcode
  work landed intact via the sibling's own 16a62cd9f, and 94f584490 now
  carries only fence.go + the S-8 pins **plus one stray file**:
  `.hermes/audits/2026-11-27-fixwave/F15-schedule-fence.md` (the sibling's
  report, committed inside my L7 commit). Cosmetic; content correct;
  left as-is rather than rebase a live shared tree.
- A stale `.git/index.lock` (sibling F14 mid-commit) delayed my L8
  commit ~1 minute; waited it out rather than removing another session's
  lock.

## Observations not acted on

- `checkPath` is content-agnostic (allowlist by prefix), so the S-8
  residue was inert at HEAD; if the fence ever grows an os.Stat/exists
  check on the extracted path, the dequote fix becomes load-bearing.
- `resolve{action:accept}` journal revert applies with no fence and
  `fenceConsult` is nil in the daemon (pre-window, audit observation
  line 168) — unchanged.
- `mergeFSRoots` does no shape validation on admin-supplied fs_roots
  (audit observation line 162) — unchanged.
