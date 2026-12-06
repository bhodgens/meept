# Issue #235 Phase 1 — Per-suite isolation review of the full-sweep e2e load flake

Date: 2026-12-05 · Author: isolation-review subagent · Issue: #235 (phase 1)
Scope: READ-ONLY diagnosis. Evidence: `/tmp/t5-fullsweep-repro.log` (122-suite sweep, 5 red),
`.hermes/audits/2026-12-04-push{19,20,22,23}.log`, `e2e/manifest.json`,
`e2e/harness/*.go`, `scripts/e2e-affected.sh`, `.githooks/pre-push-e2e`.
No code, gate, or suite files were modified.

## Executive summary

- The "victim set rotates" phenomenon decomposes into FOUR distinct wall-timeout
  classes, each victim failing at EXACTLY its own internal deadline (never early,
  never with a wrong-value assertion). This is a load-vs-wall sizing problem, not a
  correctness bug in any victim suite.
- Starvation hypothesis (later suites red after long suites) is **NOT supported** by
  the only full-sweep log available: the 5 victims all fell in the sweep's opening
  ~15 minutes (alphabetically early), and every suite after `model-rating` —
  including the 447s/445s long suites and everything downstream of them — passed.
- The port-collision story is mostly already mitigated (FreePort + 3-attempt
  boot-retry + 2-daemon slot cap). The UN-mitigated shared resources are: the
  ambient hot `$TMPDIR` (49 `meept-e2e-*` dirs / 26G on a **95%-full disk** right
  now), the per-suite CLI subprocess 30s wall, per-suite webhook/ws client walls of
  5–15s, and the retry wave's "fails twice" verdict, which re-enters a
  near-identical host state ~5s after PASS 1 and therefore confirms load flakes as
  regressions.
- A retry-with-isolation change **already landed** on HEAD (commit `27b5ff189`,
  settle 5s + fresh retry TMPDIR). Section 3 assesses what it changed, what it
  costs, and what it does not fix — including the observed case where a suite
  failed twice *with* isolation (push23, T5 at exactly 240.80s both passes).

---

## 1. Resource map and collision sets

### 1.1 Harness-level shared resources (every suite inherits these)

| Resource | Mechanism (file:line) | Collision behavior |
|---|---|---|
| Daemon HTTP/TLS port | `harness.FreePort` probe `127.0.0.1:0`, rejects 18099/8081 (`e2e/harness/daemon.go:35-47`) | TOCTOU probe; bind conflict detected in daemon log → kill + re-probe + retry, `portConflictRetries=3` (`daemon.go:753-778`) |
| Daemon concurrency | `daemonSlots = chan struct{}, 2` per test process (`daemon.go:31`) | Only bounds INTRA-suite parallel daemons; cross-suite overlap is impossible in serial PASS 1 |
| Scratch bin dir | per-test-PROCESS `os.MkdirTemp("", "meept-e2e-bin")`, builds `meept-daemon`+`meept` fresh for EVERY suite process (`daemon.go:683-706`, `acquire` at `:631`) | ~136 MiB × 2 bins × ~95 suite processes per sweep of TMPDIR write churn; each dir guarded by a DETACHED `/bin/sh` reaper (2s poll, 3s grace, SIGKILL escalation at `daemonKillGrace=10s`) (`daemon.go:460-520, 593-630`) |
| Sandbox + Unix RPC socket | `os.MkdirTemp("", "meept-e2e-*")` under ambient `$TMPDIR` (`daemon.go:213-215`) | Socket + daemon.log + state live in the shared, day-old hot dir; stale-dir sweep is age-floored at 24h (`binSweepAge`, `daemon.go:511-544`) |
| CLI subprocess | `Stack.RunCLI` = `exec.CommandContext` with per-call timeout (`daemon.go:979-997`); `RegisterProject`/`CreateSession` use **30s** (`daemon.go:1001-1016`) | On timeout CommandContext SIGKILLs the CLI → the exact `failed: signal: killed` signature in the logs. NO retry, unlike daemon boot |
| Fake LLM / ext servers | per-Stack ephemeral loopback ports (`fakellm.go:457`, suite-local `httptest.NewServer`) | Same ephemeral-range pool as everything else on the host |
| Boot health wall | `MEEPT_E2E_BOOT_TIMEOUT` env, default **120s** (`daemon.go:731-748`) | env-tunable today (no code change to raise) |
| `WaitFor` walls | `harness.WaitFor(t, timeout, ...)` 250ms poll (`daemon.go:1117+`) — per-suite hardcoded values 60s–4m | sized for quiet load; T5 already widened 120s→4m once and re-hit the new wall (§2) |
| Ambient `$TMPDIR` | shared with ALL prior suites AND sibling sessions | **measured now: 49 `meept-e2e-*` dirs, 26G, disk 880G/927G (95%)** — every sandbox mkdir/socket bind/fsync competes with this |
| Global env | suites inherit hook env; harness sets sandboxed HOME/MEEPT_HOME per Stack; `GIT_DIR` scrub only for the Dart runner (`scripts/e2e-affected.sh:400`) | no known cross-suite env collision in Go suites |

### 1.2 Per-suite resource classes (all 124 implemented suites; 5 `todo` suites skip)

Legend: **C** = spawns meept CLI subprocesses (`CLIPath`/`exec.Command` in suite files);
**V** = voice/webhook family (fakeTelnyx-style signed HTTPS webhook + media WS with
5–15s client walls); **T** = TLS daemon listener; **E** = extra external test servers
(`httptest`/`net.Listen` beyond the fake LLM); **K** = process-kill scenarios
(SIGKILL/SIGSTOP of daemons → reaper-window residue); **2** = two-daemon suite
(consumes the whole slot cap); **O** = OTLP receiver. Derived by scanning every
`*_test.go` in each suite dir (pattern counts in the scan notes at the end).

**Class A — CLI-subprocess-dependent (the `signal: killed` victims):** 43 suites
reference `CLIPath` or `exec.Command`. Highest exposure (multi Spawn + multi
RunCLI): `turn-journal`, `state-restart`, `auth-multiuser`, `daemon-lifecycle`,
`runtime-guards`, `task-queue`, `scheduler`, `goal-completion`, `session-affinity`,
`session-teardown`, `acp-persona-route`, `runtime-hang`, `dynamic-tools`,
`voice-lifecycle`, `voice-bargein`, `voice-concurrency`, `voice-local`,
`voice-omni`, `voice_clips`, `voice_opening`, `haru-leg`, `goals-plans`,
`escalation-resume`, `kanban-board`, `context_warm`, `sovereign-parity`,
`execution-observability`, `kanban`, `llama-swap`, `context-engineering`,
`model-rating`, `project-binding`, `security-tls`, `acp-wire`, `continuity-regressions`,
`cli-surface` — plus every suite that calls `RegisterProject`/`CreateSession`
indirectly through the Stack helpers (effectively ~all daemon-booting suites; the
30s CLI wall is universal, only *additional* CLI calls raise exposure).

**Class B — voice/webhook family (the 10s `context deadline exceeded` victims):**
`voice-lifecycle`, `voice-bargein`, `voice-concurrency`, `voice-local`,
`voice-omni`, `voice_clips`, `voice_opening`, `haru-leg`, `context_warm`,
`llama-swap` (webhook+TLS+kill). These hold: daemon TLS listener + fakeTelnyx
HTTPS webhook poster (`Timeout: 10s`, `fake_telnyx_test.go:243-244`) + media WS
dials (15s) + 180s read goroutines. `llm-hop-tracing` (OTLP) is adjacent but
in-process.

**Class C — two-daemon / slot-cap-consuming:** `daemon-lifecycle`, `llama-swap`,
`continuity-regressions`, `task-queue`, `session-affinity`, `session-teardown`,
`dynamic-tools`, `voice-local`, `voice-omni`, `kanban`, `sovereign-parity`,
`context-engineering` (heuristic scan: ≥2 Stack/daemon constructions; helpers may
hide more). These fill `daemonSlots` (cap 2) entirely; any intra-suite `t.Parallel`
overlap serializes on the slot and can push the SECOND waiter past its own wall.

**Class D — kill-scenario suites (reaper residue on the NEXT suite):** `turn-journal`,
`state-restart`, `auth-multiuser`, `daemon-lifecycle`, `runtime-guards`, `config-reload`,
`cli-surface`, `naive-user-chat`, `continuity-regressions`, `task-queue`, `scheduler`,
`tools-jobs`, `goal-completion`, `session-affinity`, `session-teardown`, `runtime-hang`,
`dynamic-tools`, `goals-plans`, `escalation-resume`, `kanban-board`, `llama-swap`,
`context-engineering`. A killed daemon's reaper window (poll 2s + grace 3s + kill
grace 10s) can overlap the NEXT suite's boot in serial PASS 1 — mitigated only by the
3-attempt port-conflict retry, which does NOT cover the CLI path (Class A has no retry).

**Class E — in-process-only (no daemon, near-zero collision exposure):**
`manifest`, `migrate-eq`, `memory-persistence`, `memory-layered-distill`,
`security-fence`, `config-home`, `quota-park`, `refusal-supervisor`(partial),
`notification-bot`, `voice_tts_stt`, `telnyx-sms`, `signal-sidecar`,
`rpc-ping`, `logrotate`, `seatbelt`, `jev-command-gate`, `config-models`,
`backup-sync`, `audit-chain`, `effects-ledger`, `bridges`, and the fast-tail
suites that consistently run <30s in push logs.

**Outside the Go harness:** `gui-flows` (Dart, `ui/flutter_ui/test/e2e`) runs via the
flutter tool with GIT_DIR scrub; shares nothing with Go suites except the host.

### 1.3 Collision sets (-p 2 and the retry wave)

PASS 1 is **serial across suites** (`scripts/e2e-affected.sh:288-303`, one
`go test` invocation per dir) and `-p 2` only parallelizes package-level work
inside ONE suite dir (each suite is a single package, so in practice `-p 2`
matters for BUILD parallelism, not suite overlap). The AGENTS.md `-p 2` rule
matters for `./e2e/...`-style full-tree invocations, which the gate no longer
does. Real collision sets:

1. **Intra-suite set** (t.Parallel tests in one package): two live daemons max
   (slot cap 2) + their fake LLMs + ext servers ≈ 6-10 loopback listeners at once
   — well inside the ephemeral range; kernel exhaustion is a non-issue at this
   concurrency (contrary to the issue's framing, the 2026-11-24 port-conflict
   class was TOCTOU probe races, already retried).
2. **Suite→suite seam** (serial, but no settle): suite N's kill-scenario reapers
   (Class D) still mid-SIGKILL when suite N+1's first `go test` boots. Port binds
   retry; CLI first calls (`projects add`, `session create`) do NOT — if the
   daemon is slow to answer the Unix socket while the reaper is killing its
   predecessor, the CLI eats the whole 30s wall → `signal: killed`. **This is the
   dispatch-trace/dispatcher victim mechanism** (`t5-fullsweep-repro.log:68-79`).
3. **Retry-wave set** (the only true concurrent suite overlap): up to
   `RETRY_PARALLEL=2` suites at once, each with fresh scratch-bin builds into the
   (now isolated) TMPDIR — 2× 136MiB builds plus 2× full daemon stacks on a
   95%-full disk.
4. **Ambient set** (always on): the shared 26G `$TMPDIR` + 95% disk + bin-reaper
   watchdogs from sibling sessions/gates. Every suite's sandbox and Unix socket
   is created inside this directory.

---

## 2. Starvation analysis

### 2.1 The only full-sweep evidence: `/tmp/t5-fullsweep-repro.log`

122 suites, alphabetical execution, 5 red. Victim positions and walls:

| # | suite (alphabetical pos) | suite wall | symptom | internal wall |
|---|---|---|---|---|
| 1 | acp-persona-route (early) | 295s | ACP child handshake `context deadline exceeded` (30s class) | ~30s handshake |
| 2 | context_warm | 377s | fakeTelnyx webhook post — 10s `Client.Timeout` ×3 tests | 10s |
| 3 | dispatch-trace | 163s | `meept projects add … signal: killed` | 30s RunCLI |
| 4 | dispatcher | 159s | same as above | 30s RunCLI |
| 5 | model-rating | 326s | `analytics reviews: context deadline exceeded` | 60s CLI ctx (`model_rating_test.go:358`) |

Timeline cross-check from in-log daemon timestamps: acp-persona-route's daemon
booted 18:20:43; model-rating's failing surface test ran 18:28–18:33. **All five
victims sit inside the sweep's first ~15 minutes.** Every `ok` after that point —
including the long suites `skills-discovery 447.3s`, `tools-mcp 445.5s`,
`payload-strip 448.6s`, `session-affinity 570.9s`, `sovereign-parity 591.7s` —
passed, and so did every suite DOWNSTREAM of those long suites in execution
order (`tools-memory`, `tools-tasks`, `state-*`, `voice-*` family, etc.).
`inter-agent-coord` itself passed in this run (310.3s).

**Conclusion: the "suites after the long suites starve" hypothesis is refuted by
this run.** The victim set correlates with sweep STARTUP conditions (cold state,
prior gate residue, ambient reapers, disk still hot from the previous activity),
not with long-suite adjacency. In manifest-order terms the victims are #2
(model-rating), #18 (dispatcher), #74 (acp-persona-route), #108 (context_warm),
#114 (dispatch-trace) — scattered, but all early in the ACTUAL alphabetical
execution.

### 2.2 Push-gate evidence (push19/20/22/23): the recurring single victim

These gates ran ~96 affected suites each with SHORT walls (10–70s typical —
hot cache, and the affected list did not include skills-discovery/tools-mcp),
so the "long suite before it" precondition was absent there too. The victim in
all four runs was `inter-agent-coord` `TestT5_StructuredScanBlockAllow`, failing
at **exactly its internal WaitFor wall** every time:

- push19/20/22: suite wall 141.8–145.2s vs the then-120s internal wall.
- push23 (after widening commit `b78403833`, wall 120s→4m): suite wall
  264.3s/261.6s, test at **240.80s = the new 4m wall, in BOTH PASS 1 and the
  retry** (`push23.log:106-107, 157-158`).

Two critical readings:

1. **The wall always absorbs the entire failure**: the suite dies at wall + ~20s
   overhead, regardless of wall size. Widening the wall moved the failure time,
   not the outcome — under gate load the awaited daemon-log line lands past
   whatever wall is set (the suite's own comment records 9/9 quiet-load passes
   at the same SHA). This is a deadline-vs-load proportional stall, most
   consistent with the collaboration session's async log flush being starved by
   host load, not by a fixed +20s penalty.
2. **The retry did not save it even WITH the landed isolation** (settle+fresh
   TMPDIR): the retry started ~5s after PASS 1 finished, into a host state still
   shaped by the 96-suite PASS 1 (page cache, reaper tails, build-cache churn),
   and re-hit the wall. The gate then classified a load flake as "failed TWICE —
   a real regression".

### 2.3 Positional summary across all logs

| run | victims | position pattern |
|---|---|---|
| t5 full sweep | acp-persona-route, context_warm, dispatch-trace, dispatcher, model-rating | first ~15 min of sweep; none after 18:33 |
| push19/20/22 | inter-agent-coord (×1 each, retried) | mid-list (~36/96); preceded only by short suites |
| push23 | inter-agent-coord (×2 incl. retry) | same |
| 2026-12-04-push/push8/push9 | voice_opening, voice_clips | mid-list |
| 2026-12-05-push17 | voice_tts_stt | late-list |

No run shows a victim immediately after `skills-discovery`/`tools-mcp`. The
long suites are slow but NOT starvation sources in the available evidence.

---

## 3. Retry-with-isolation assessment

### 3.1 Current state of the retry (HEAD includes commit `27b5ff189`)

Location: `scripts/e2e-affected.sh`, PASS 2 inside the `if [ -n "$run_dirs" ]`
block (`:305-357`), invoked by `.githooks/pre-push-e2e:153`
(`MEEPT_E2E_SCOPE=full scripts/e2e-affected.sh < changed-paths`). Mechanics:

- PASS 1: serial per-suite `go test -tags e2e -count=1 -p 2` (`:288-303`);
  failures classified — build-class failures skip retry (`:295-298`), others
  queue into `$retry_dirs`.
- Retry wave: settle `RETRY_SETTLE_SECS=5` (>`binReaperPollInterval`2s+`binReaperGrace`3s,
  but **< `daemonKillGrace`=10s** — a SIGKILL-escalation tail can still overlap),
  fresh `TMPDIR` per wave (default `MEEPT_E2E_RETRY_ISOLATED_TMPDIR=1`),
  up to `RETRY_PARALLEL=2` suites concurrently (`:318-339`), `wait`, verdict
  loop: rc2==0 → flake (pass), rc2!=0 → "failed TWICE", gate blocks (`:340-356`).

**A retry-with-isolation change has therefore partially ALREADY LANDED.** What a
FURTHER change would touch, precisely:

- File: `scripts/e2e-affected.sh` only (no hook change needed; the hook just
  propagates the exit code).
- Loop: the retry-wave spawn loop (`:318-339`) and the settle constant
  (`:76`, default at `:309-310`).
- Candidate deltas: (i) `RETRY_SETTLE_SECS` 5→≥10 (cover `daemonKillGrace`),
  (ii) `RETRY_PARALLEL` 2→1 (retry suites serially = quiet-load conditions),
  (iii) retry only failure classes whose log shows a deadline/killed/WaitFor
  signature (assertion mismatches fail fast without retry).

### 3.2 Cost

- Wall time: one extra full suite wall per retried suite. Measured suite walls
  range 20s (hot, small) to 500s (full-sweep load). Worst realistic wave today:
  2 retries × ~300s / 2 concurrent ≈ +5 min; with `RETRY_PARALLEL=1` and 2
  retries ≈ +10 min; a full-sweep 5-flake wave with T5-class walls ≈ +25-40 min
  serial. Settle increase is negligible (+5s).
- The selftest pins (`scripts/gates-speedup-selftest.sh` [3] cases, sibling's
  `2026-12-05-fix-235-sweep-isolation.md`) would need updating for any knob
  default change — they assert the settle marker and isolated-TMPDIR behavior.

### 3.3 What retry-with-isolation does NOT fix

1. **T5-class persistent-under-load failures**: push23 proves a load flake can
   fail BOTH passes despite settle+fresh-TMPDIR. The retry's host state after a
   96-suite PASS 1 is not "quiet"; only TIME (or explicitly idling the box)
   makes it quiet, and the gate cannot control co-tenants.
2. **The ambient 26G / 49-dir hot `$TMPDIR`** — the retry gets a fresh dir, but
   PASS 1's ~95 sandbox+socket dirs are still minted inside the day-old shared
   directory on a **95%-full disk**. `binSweepAge=24h` means yesterday's churn
   is today's headwind for EVERY pass, not just retries.
3. **The 30s RunCLI wall, 10s webhook wall, 15s WS dial, 60s analytics ctx** —
   hardcoded per-suite/per-harness values with no env knob (unlike
   `MEEPT_E2E_BOOT_TIMEOUT`). A retry re-enters the same walls.
4. **Misclassification risk in the opposite direction**: "failed TWICE" blocks
   as a real regression; conversely a genuine intermittent product bug that
   passes on retry is waved through. The verdict loop reads only rc, never
   diffs the two logs' failure signatures.
5. **Port-range reality**: nothing about retry isolation changes ephemeral-port
   or TOCTOU behavior; those are already handled by `FreePort`+boot-retry and
   were never the dominant class in the logs (zero `bind: address already in
   use` failures in the evidence).

---

## 4. Ranked options

### Option 1 (RECOMMENDED): Sweep-level scratch hygiene + per-suite fresh TMPDIR for ALL passes + load-aware wall knobs

Three small, independent pieces:

1. **Per-suite TMPDIR in PASS 1**: in the `e2e-affected.sh` suite loop
   (`:288-303`), mint and export a fresh `TMPDIR` per suite exactly as the
   retry wave already does (`:313-316, 328-330`) — reuse the same mechanism,
   reap via the existing EXIT-trap pattern (per-suite dirs need their own trap
   or a sweep-level list). Effect: each suite's sandbox/socket/scratch-bin
   churn lands in an empty dir instead of the 26G hot one.
2. **Reclaim the ambient scratch at sweep start**: shrink `binSweepAge` (24h →
   e.g. 6h) in `e2e/harness/daemon.go:511` or run the equivalent
   `sweepStaleBinDirs` logic from the script before PASS 1 (owner sign-off
   required — harness is production-.go; the script-side variant needs care to
   keep the age floor as the sole safety gate, per the `scratchSweepPrefixes`
   comment). Frees up to 26G on a 95%-full disk.
3. **Expose the two hottest walls as env knobs** (mirroring
   `MEEPT_E2E_BOOT_TIMEOUT`): `RunCLI` per-call timeout (default 30s) and a
   WaitFor-scaling factor, then set them in the gate invocation for full-scope
   runs (e.g. CLI 60s). No assertion semantics change; pure margin.

- Effort: S-M (script loop + one harness constant + two knob wirings + selftest
  pins). No suite edits, no assertion edits.
- Evidence for: measured 26G/49 dirs/95% disk (§1.1); webhook/CLI victims all
  deadline-at-wall (§2.1); the fresh-TMPDIR mechanism is already written,
  pinned, and red-proofed by the landed retry fix — this extends a proven
  pattern to the pass that actually runs 95 suites.
- Does NOT fix: T5-class WaitFor proportional stalls (still needs §Option 2's
  margin policy for that one suite family) and co-tenant load.

### Option 2: Systematic deadline-margin policy for wall-bearing suites

Audit every internal wall against its observed worst-case under `-p 2`
full-sweep load and size it above that (the discipline the T5 comment already
states), starting with the four victim classes: RunCLI 30s (43 suites
inherit), fakeTelnyx webhook 10s + WS 15s (10 suites), ACP handshake ~30s,
model-rating 60s ctx, T5 4m (re-examine: it has consumed two widenings).
Env-knob first (Option 1.3), suite-local constants only where the wall is
load-proportional (T5 may need a "quiet-load gate" guard instead of another
widening — e.g. skip/skip-warn when an ambient-load probe says the box is hot).

- Effort: M (several suites + harness), and it is whack-a-mole-prone: push23
  proves a widened wall re-fails under sufficient load.
- Evidence for: 100% of observed victims died at exactly their internal wall;
  T5 re-failed at its new wall.

### Option 3: Retry-wave hardening (settle ≥10s, RETRY_PARALLEL=1, failure-class gating)

Precise change in §3.1. Cost: +5–40 min wall on flaky pushes. Evidence for:
push23 shows the 5s settle < `daemonKillGrace` 10s and the 2-concurrent retry
is not quiet load. Evidence against as a PRIMARY fix: push23 also shows
isolation alone did not flip the verdict; this only reduces the retry's own
load contribution. Cheap, worth doing alongside Option 1, insufficient alone.

### Option 4: Per-suite port-range partitioning — NOT recommended

The evidence does not support port collision as a live failure class: every
port consumer probes ephemeral `:0` (with reserved-18099/8081 avoidance), bind
conflicts are already retried 3× at boot, PASS 1 is serial, intra-suite
concurrency is capped at 2 daemons, and the logs contain zero bind-conflict
failures. Kernel ephemeral-range pressure cannot be partitioned per suite
anyway; the only true overlap (retry wave, 2 suites) is bounded. Effort would
be M with no observed failure it prevents.

### Option 5: Move the full sweep off the push boundary (CI-only full scope; push gate runs affected-only)

Structural: the push gate forces `MEEPT_E2E_SCOPE=full` by design (`pre-push-e2e:19-25`);
a 96-122-suite serial sweep on a laptop-class host IS the load generator that
manufactures these flakes. Running full scope only in CI (`e2e-fast` job
already exists) and affected-scope at push would eliminate the host-load class
entirely — but that is a gate-policy decision weakening the local boundary,
and explicitly out of scope for this review's constraints. Listed for
completeness; requires owner sign-off on the gate's stated philosophy.

---

## 5. Classification gaps

- **Two-daemon (Class C) flags are scan-derived** (Stack/daemon-construction
  pattern counts, including `helpers_test.go`); a suite using deep harness
  indirection (e.g. a shared two-daemon helper behind another name) could be
  miscounted in either direction. Spot-verify any suite before acting on its
  Class C membership: `grep -rn "harness.NewStack\|NewDaemon" e2e/suites/<name>/`.
- **`gui-flows`** is Dart-runner-based; its resource profile (flutter test,
  pub solve, GIT_DIR sensitivity) was classified by runner inspection only.
- **`inter-agent-coord`'s T5 stall root cause** (why the awaited daemon-log
  line lands past ANY wall under gate load) is NOT explained by this review —
  it is a proportional stall in the collaboration path whose mechanism (log
  flush vs. session scheduling under CPU contention) needs its own
  investigation with `MEEPT_E2E_KEEP=1` evidence from a failing gate run.
- Five `todo` suites (`skills-refresh-origin`, `contact-chain`,
  `signal-sidecar`, `telnyx-sms`, `inter-agent-coord`) are skipped by the gate
  today, yet `inter-agent-coord` and `skills-refresh-origin` DID run in the
  t5 sweep and push logs — their test files exist and pass `go test` directly;
  the gate's affected-mapping may be selecting them by path even with
  `status: todo` (worth a separate one-line check by the owner; the t5 sweep
  ran 122 dirs, i.e. more than the 124-implemented minus todo arithmetic).

## 6. Scan provenance

Per-suite flags were derived programmatically (regex counts over every suite's
`*_test.go`): `CLIPath|exec.Command` → C; `webhook|fakeTelnyx|media ws` → V;
`tls.Listen|InsecureSkipVerify` → T; `httptest.NewServer|net.Listen(` → E;
`SIGKILL|SIGSTOP|Signal(` → K; `MEEPT_E2E_BOOT_TIMEOUT|slot cap|daemons` → slot;
`/v1/traces|OTLP` → O. Full table available on request; the report's class
groupings are the actionable distillation.
