# F14 — voice fin-prune answered-leak (L14/T-3) + semantic-cache stage-1 tie-break (L12/L-5)

Fix-wave report, 2026-11-27. Base re-anchored at HEAD 06fb3b657 (task brief said
70c79cff; sibling commits had moved it — both findings re-verified live at the
current HEAD before any edit).

## Commit (a) — L14/T-3: fin prune re-opened the F-2 answered leak

**Commit:** `572d20f34`
**Files:** `internal/voice/dial.go`, `internal/voice/bughunt_1125_voice_pins_test.go`

Note on scope naming: the task brief said "internal/signalleg" — no such
package exists at HEAD. The fin prune lives in `internal/voice/dial.go`
(`finishCall` sweep / `NotifyAnswered` guard, audit T-3 names
`internal/voice/dial.go:1050-1085`). All work stayed inside the brief's
de-facto scope.

**Root cause (verified at HEAD):** A7-1's fin-latch prune deletes `fin[ccid]`
after 1h. A `call.answered` webhook arriving after the prune passes
`NotifyAnswered`'s `!d.fin[ccid]` guard and re-marks `answered[ccid]` — with
no future `finishCall` for that ccid (the call is already terminal), the
marker lived for the daemon's whole life. The old sweep's
`delete(d.answered, id)` rode the `finSeenNano` loop, so it could never reap
a marker whose latch was already pruned (the ccid is not in `finSeenNano`
by construction).

**Fix semantics (documented at `finLatchRetention` + `finishCall` doc
comments):** `NotifyAnswered` stamps `answeredSeenNano[ccid]` on every
re-mark; `finishCall`'s sweep walks `answeredSeenNano` directly and prunes
markers older than the same `finLatchRetention` window. A straggler marker's
bounded life runs from its OWN set-time; fresh re-marks are never pruned
early (the NotifyAnswered-vs-terminal race they guard is still open), and
`answered`/`fin` are never set simultaneously (single-mutex atomicity), so
normal markers keep the keyed-delete lifecycle unchanged. Both maps stay
bounded by dials-plus-late-webhooks within the retention window.

**Pins** (in the existing A7-1 pins file, per no-new-unit-test-files policy):
`TestDialerStragglerAnsweredMarkerPruned` — leak closed AND a fresh straggler
re-mark survives unrelated sweeps. Existing F-2 and A7-1 pins still pass.
**Non-vacuity proven:** disabling the reap loop → pin FAILS; restored
byte-identical (diff-verified).

## Commit (b) — L12/L-5: stage-1 tie-break determinism + operator alignment

**Commit:** `60a17005d`
**Files:** `internal/llm/semantic_cache.go`, `internal/llm/semantic_cache_test.go`

**Root cause (verified at HEAD):** stage-1's `score > bestScore` kept
whichever servable entry the Go map range visited LAST on an exact score
tie. The stage-2 in-band candidate already had the A3-7 fix (da4d74fe);
stage-1 was the remaining map-order-dependent winner.

**Fix:** exact-tie winners resolve by key asc (the entry's stable storage
key — `semanticEntry` carries no cost/alias fields, so the key is the stable
sort identity; same discipline as A3-7 and the spillway's (cost asc,
alias id asc) sort). The `>`-vs-`>=` alignment: the strict-`>` seed
semantics are deliberately kept and now PINNED — a candidate scoring exactly
at Threshold stays out of stage 1, which is the stage-1 form of the verify
band's `>= Threshold` acceptance from below. The VerifyFloor band logic
itself was not touched (da4d74fe owns it).

**Pins:** `TestSemanticCacheStage1ExactTieKeyAsc`,
`TestSemanticCacheStage1TieGoesToBetterScoreNotMapOrder`,
`TestSemanticCacheStage1ThresholdTieStaysOut`.
**Non-vacuity proven twice:** (1) key-desc mutation → tie pin FAILS;
(2) removing the tie-break entirely (original shape) → tie pin FAILS;
(3) seed lowered below threshold → threshold pin FAILS. All restored
byte-identical. Stable at `-count=5` (map-order stress).

## Gates (all run at -count=1, pre-commit, by me)

- `go test -count=1 ./internal/voice/ ./internal/telnyx/` — ok (99.8s / 2.0s)
- `go test -count=1 ./internal/llm/` — ok (48.2s)
- `go test -count=5 ./internal/llm/ -run TestSemanticCacheStage1` — ok
- gofmt clean on all touched files; pre-commit hooks passed on both commits
  (one round-trip: the predictable-ids gate flagged the direct
  `time.Now().UnixNano()` stamp — fixed to the `now := time.Now()` form the
  adjacent A7-1 stamp already uses; no `--no-verify` anywhere).

## Disclosure ledger

- L5 (voice observation) skipped as briefed — re-homed to F9's index work.
- The "signalleg" package named in the brief does not exist; the fix landed
  in `internal/voice/dial.go` where the audit's own T-3 cites it. No
  `internal/signalleg` paths were created.
- No schema doc comment for the fin prune window exists in
  `internal/config` — the window is a package var, not config; its semantics
  are documented at the `finLatchRetention` var and `finishCall` doc
  comments instead (the brief's "schema doc comment" item maps there).
- Sibling-owned dirty files observed and untouched: `docs/generated/*`,
  `internal/config/bughunt_a311_pin_test.go`.
- Unpushed: both commits are local on main (no push authorized).
