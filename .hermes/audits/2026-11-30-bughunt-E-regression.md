# Auditor E — Regression review of the prior wave's own fixes + haru leg integration seams

**Scope:** READ-ONLY. Part 1: regression review of fix commits that landed after the last
regression review (`.hermes/audits/2026-11-29-regression.md`, HEAD 91585cde6 /
fixwave 6a043beb5). Part 2: integration seams the haru leg cuts into EXISTING
daemon/voice/TUI/Flutter code. No fix applied; no git mutation; no file written
except this report.

**HEAD at open:** `3ebbc467e` (2026-11-30). **HEAD at close:** `20a9ce7fb` — one
docs-only commit landed mid-audit (`git diff --name-only 3ebbc467e..HEAD` on every
file cited below is EMPTY; all findings verified at both SHAs).

**Mode:** read-only. `git status --porcelain` before/after: identical except three
sibling auditors' untracked reports (A/C/F) that appeared mid-audit. Working-tree
sibling WIP (`internal/daemon/components.go`, `internal/llm/*`, sandbagging .md)
was read via `git show HEAD:<path>` only.

## Commands and exit codes

| Command | Exit |
|---|---|
| `go build ./...` | 0 |
| `go vet ./internal/security/ ./internal/daemon/ ./internal/voicechild/ ./internal/voice/haru/ ./internal/tui/` | 0 |
| `go test -p 2 -count=1 ./internal/security/... ./internal/agent/ -run 'Fence\|Jail\|F1\|M3\|VoiceDelta\|CommandScan'` | 0 (security ok, agent ok) |
| `go test -p 2 -count=1 ./internal/daemon/ -run 'Supervisor\|Live\|Keys\|Haru\|GateSnapshot\|Stream'` | 0 |
| `go test -p 2 -count=1 ./internal/llm/llamaswap/ ./internal/voicechild/ ./internal/voice/haru/ ./internal/tui/` | 0 (all 4 ok) |
| `make agents-check` | 0 — `size: 8664/16384 OK; pointers OK; routing OK; coverage: 48 packages listed; no new omissions` |
| Probe (overlay, file in /tmp): `go test -overlay ./internal/security/ -run TestProbeE1*` | **FAIL by design** — reproduced E1/E1c |
| Red-run reproduction: `git archive c87f0b0a9~1` + F1 pin | **FAIL** (RED) — F1 pin is a genuine consequence pin |

**Commits fully diffed:** c87f0b0a9, f65f13cd4, 3d12cdd56, 9f2498ab6, 4d1bcf6eb,
d81fa6f9b, 658bc4792 (test-only), 65812d702 (docs-only), 7ee7be9f5 (e2e+manifest),
65c78a546, 23972c594, dd72e04f2 (cmd hunk), edec4b512 (tui/ui/docs hunks).

## Findings

| ID | SEV | commit | file:line at HEAD | finding |
|---|---|---|---|---|
| E1 | HIGH | c87f0b0a9 | internal/security/fence.go:297, :411-503 | F1 fix did NOT thread `workDir` into per-token resolution: `checkPath` still `filepath.Abs`es relative tokens against the PROCESS cwd. (a) With daemon cwd inside the jail (the documented `./bin/meept-daemon -f` posture) the original F1 exploit `cat ../../../../etc/passwd` is STILL ADMITTED (probe reproduced). (b) With cwd outside the jail every legit `./x`, `a/../b`, `> ./out` token is DENIED (over-block). Regression question (d): gate and executor resolve different paths. |
| E2 | HIGH | 9f2498ab6 (+4d1bcf6eb makes redundant) | internal/agent/voice_spoken_guard.go:175-189 | Rewrite-path sink wrap swaps `l.voiceDeltaSink` on shared loop state during a live turn and `defer`s a stale restore — a last-mutation-wins clobber (question c) — AND `SetVoiceDeltaSink` has the side effect of RE-ARMING the one-shot `voiceDeltaFlushed` latch (loop.go:3039-3040) on both entry and exit (question g). After 4d1bcf6eb guarded the commit site itself the wrap is dead weight with no pin (removing lines 182-189 keeps every test green). |
| E4 | HIGH | 23972c594 (daemon) vs dd72e04f2 (child) | internal/daemon/voice_haru.go:70-83 + cmd/meept-voice/main.go:153 | Documented per-employee opt-in (`employee_leg[].haru=true` "admits even when global off", haru-leg.md:92-95, truth table voice_haru.go:22) is DEAD end-to-end: the daemon admits and emits `haru_addr`, but the child mounts the engine pool ONLY on the GLOBAL `cfg.Voice.Haru.Enabled` → pool-less mode dials `ws://127.0.0.1:8100` with nothing listening → Connect fails → silent cascade WARN. Two seams read the same config differently. |
| E5 | HIGH | edec4b512 | internal/tui/haru_status.go:99-122 | Dead seam: `HaruEventLine`, `HaruStatusToken`, `HaruEventRow` and 7 `HaruKind*` consts have ZERO production dot-callers; the daemon's `voice.local.events` ring never appends haru kinds (grep internal/daemon + internal/voice: 0 hits). The file self-discloses "no haru row to render today" (:21-27). The "TUI/GUI parity pin" compares two renderers neither of which is wired to the feed — vacuous parity (question f). Violates "every feature needs a user surface; internal-only code is incomplete". |
| E6 | MED | 23972c594 | internal/daemon/voice_keys.go:380-387 + voice_haru_invariant_test.go:73,115 | The haru emission block in `sendKeysFrame` has no pin through the real function: `TestVoiceKeysHaruAbsent` marshals a hand-built `keysWire{}` (asserts Go's omitempty, not that `sendKeysFrame` leaves the fields zero) and `TestVoiceKeysHaruEmission` hand-assigns the six fields then marshals. Deleting lines 380-387 keeps all four tests green (question f: mirror, not consequence). |
| E3 | MED | 9f2498ab6 | internal/agent/voice_spoken_guard.go:60-65 | `warnVoiceDeltaSinkPanic` logs `"panic", r` with NO stack. internal/daemon/AGENTS.md: "A panic recover that logs no stack makes this class undiagnosable from the log - capture `debug.Stack()` in recovers." The task brief's own bar ("should Warn with stack") is unmet. |
| E7 | MED | c87f0b0a9 | internal/agent/fence_stage.go:88-89; internal/agent/executor_m3_commandscan_pins_test.go:13-16; internal/security/fence.go:636-638 | Three comments at HEAD assert the OPPOSITE of the code: (i) "CheckCommand keeps the plain checker posture" (it now jails); (ii) "CheckPath Abs-anchors relative forms against the command workDir" (it never has — fence.go:297 is process-cwd); (iii) M3 header "relative path-like tokens resolve INSIDE the jail" (they resolve inside the PROCESS cwd). (ii) and (iii) predate this wave but c87f0b0a9 re-ratified the false model by leaving them in place while building on it. |
| E8 | LOW | 3d12cdd56 | e2e/suites/llama-swap/boot_test.go:596-617 | `runtimeStatuses` doc says "polls until the registry is settled" but returns on the FIRST row (`len(rows) > 0`). Safe today (sandbox has one lifecycle provider); a second lifecycle provider registering first makes the one-child assertion spuriously see 0 swap rows. Same intermediate-signal class the skill warns about. |
| E9 | LOW | f65f13cd4 | internal/daemon/llamaswap_registration.go:430 | Stray comment `// llamaswap: provider %s spawn_command has no --port token; cannot route...` inserted before `WriteLlamaSwapConfig`, describing a different code path (the generator's buildCmd). Commit message also claims a "v-prefixed release parse" that is NOT in this commit (it is fa1cd4d2, scripts/ only). |
| E10 | LOW | dd72e04f2 | internal/voicechild/providers_wiring.go:404-409 | Comment says haruAttach "Runs AFTER the cascade providers + transcript session start ... after startTranscripts so the STT lane is live first"; the call at :408 precedes `constructProviders` (:410) and `startTranscripts` (:422). Harmless today (fan-out is pull-based via `haruEnqueueMic` from `pumpAudioIn`) but the stated ordering contract is false. |
| E11 | LOW | d81fa6f9b | internal/daemon/voice_wiring.go:804-818 | Inner supervisor now built `Enabled: true` always → the boot-time Info "voice supervisor disabled: every sentence is allowed without a check" (supervisor.go:150-152) is never emitted even when the operator has `supervisor_enabled=false`; the posture is now only observable per-Check as `Reason:"disabled"`. |
| E12 | LOW | dd72e04f2 | internal/voicechild/providers_wiring.go:381-397 | Omni-fails→cascade fallback (`:385-397`) constructs the cascade WITHOUT consulting `k.HaruAddr`. Unreachable in production today because the daemon guarantees omni+haru are never both set (voice_keys.go:380 `kw.OmniVendor != ""` → refuse), but the child does not enforce the invariant itself — a hand-crafted keys line with both would get omni-or-nothing. Defense-in-depth gap only. |

---

## E1 — HIGH — F1 "fixed" but the root cause named by the audit is untouched

**Commit:** c87f0b0a9 `fix(security): apply session jail to command tokens (F1 sandbagging audit)`

**HEAD code** internal/security/fence.go:

```go
// :284
func (fc *FenceChecker) checkPath(path string, op string, jailRoot string, extraRoots []string) error {
	cfg := fc.snapshot()
	if cfg.NoFence || !cfg.Enabled {
		return nil
	}
	...
	abs, err := filepath.Abs(path)          // :297  <-- PROCESS cwd, workDir never consulted
	...
	if jailRoot != "" || len(extraRoots) > 0 {
		jailed := false
		if jailRoot != "" {
			jailed, err = resolvedPathWithin(abs, jailRoot)   // :314
```

```go
// :411
func (fc *FenceChecker) checkCommand(cmd string, workDir string, jailRoot string, extraRoots []string) error {
	...
	if err := fc.checkPath(workDir, "exec", jailRoot, extraRoots); err != nil {   // :418 workDir checked here
		return err
	}
	...
	tokens := tokenizeCommand(cmd)
	for i, tok := range tokens {
		...
			if err := fc.checkPath(target, "write", jailRoot, extraRoots); err != nil {   // :454 / :473 / :498
```

**What the fix did:** every `fc.CheckPath(...)` in `checkCommand` became
`fc.checkPath(..., jailRoot, extraRoots)` — all four positions (workDir, two
redirect-target branches, plain read). Token-position coverage is COMPLETE. A legit
ABSOLUTE path inside the session root passes (probe: `abs_in_jail -> <nil>`).
The pin IS a consequence pin: I extracted `c87f0b0a9~1` via `git archive`, dropped the
committed pin in, and both subtests went RED (allowed); at HEAD they are GREEN.

**Why it is still a defect:** the sandbagging audit's root cause #4 was
"`filepath.Abs` uses the PROCESS cwd, not the `workDir` argument to `CheckCommand`"
and its Fix direction was "Thread `workDir` into the per-token `CheckPath` call in
`CheckCommand` and resolve relative tokens against it." c87f0b0a9 did neither. It only
changed WHICH root the process-cwd-resolved path is compared against. So:

- **Exploit arm (probe TestProbeE1c, FAIL at HEAD):** daemon cwd =
  `<jail>/a/b/c/d`, `workDir = <jail>`, `CheckCommandJailed("cat ../../../../etc/passwd", jail, jail)`
  → `err=<nil>`. The fence resolves the token to `<jail>/etc/passwd` (inside the
  jail, allowed) while `cmd.Dir = workDir` (shell.go:650/:914) runs it from `<jail>`,
  where four `..` land OUTSIDE the jail. Regression question (d) answered: the gate
  and the executor resolve DIFFERENT paths. The daemon has no `os.Chdir`
  (grep cmd/ + internal/daemon: 0 hits); `./bin/meept-daemon -f` from the repo root
  is the documented Run command and puts cwd inside every session bound to that repo.
- **Over-block arm (probe TestProbeE1, FAIL at HEAD):** daemon cwd outside the jail
  (any user project). `cat ./sub/notes.txt`, `cat sub/../sub/notes.txt`,
  `echo hi > ./out.txt` — all INSIDE the jail relative to `workDir` — are DENIED
  with "outside project root". This arm PRE-EXISTS c87f0b0a9 (plain `CheckCommand`
  against `RootPath` had the same cwd dependence; `fence_test.go:257` literally
  says "allowed when cwd is root" and `t.Chdir`s to make it pass). The fix did not
  introduce it, but it also did not fix it while claiming F1 closed.

**Failure scenario:** operator runs `./bin/meept-daemon -f` from the repo (cwd
inside the jail). A session in that repo asks the model to run
`cat ../../../../etc/passwd` → fence says inside-jail → allowed → shell runs from the
session dir → traversal escapes. Conversely a session in `~/other-project` cannot
run `cat ./README.md` or `go build > ./build.log`.

**Pin that should exist:** `TestExecutor_CommandScanTraversalStillDenied` with
`t.Chdir(jail/a/b/c/d)` and `workDir=jail` asserting denial; plus
`TestExecutor_CommandScanRelativeInJailAllowed` with `t.Chdir(<outside>)` and
`workDir=jail` asserting `cat ./sub/x` passes. Both RED at HEAD (my probes are the
shape). The real fix threads `workDir` into `checkPath` for command tokens:
`if !filepath.IsAbs(path) { path = filepath.Join(workDir, path) }`.

## E2 — HIGH — rewrite-path sink wrap: dead, unpinned, clobbers shared state, re-arms the latch

**Commit:** 9f2498ab6 (introduced) — 4d1bcf6eb (made it redundant)

**HEAD code** internal/agent/voice_spoken_guard.go:

```go
	l.voiceDeltaRearm()                                   // :174  (latch re-arm #1)
	// V3 panic containment: ... Wrap the sink for the duration of THIS turn ...
	l.mu.RLock()
	installedSink := l.voiceDeltaSink                     // :183  snapshot
	l.mu.RUnlock()
	if installedSink != nil {
		guarded := l.guardedVoiceDeltaSink(installedSink)
		l.SetVoiceDeltaSink(guarded)                      // :187  latch re-arm #2 (side effect)
		defer l.SetVoiceDeltaSink(installedSink)           // :188  latch re-arm #3 on EXIT (side effect)
	}
```

internal/agent/loop.go:

```go
func (l *AgentLoop) SetVoiceDeltaSink(fn func(delta string)) {   // :3033
	l.mu.Lock()
	l.voiceDeltaSink = fn
	l.voiceDeltaBuf.Reset()
	l.voiceDeltaFlushed = false        // :3040  <-- the one-shot latch is reset HERE
	l.mu.Unlock()
}
```

```go
// :3124 (4d1bcf6eb)
	if text != "" {
		l.invokeVoiceDeltaSink(l.voiceDeltaSink, text)
	}
```

**Why defect:**
1. **Redundant since 4d1bcf6eb.** The commit-site guard (`invokeVoiceDeltaSink` at
   :3124) contains ANY sink, raw or wrapped. `TestVoiceDeltaPanicContainment_RewriteProductionPath`
   installs a RAW sink and passes purely because of :3124; deleting :182-189 leaves
   it green. The wrap is an unpinned seam with a stale comment ("the unguarded
   `l.voiceDeltaSink(text)` call lost its recover" — it is guarded now).
2. **Last-mutation-wins violated (question c).** `RunVoiceSpokenRewriteRetry` is not
   the only `SetVoiceDeltaSink` writer: `voice_employee.go:952/954` installs and
   clears per call. The rewrite's `defer SetVoiceDeltaSink(installedSink)` restores a
   value captured at entry; any writer that lands during the rewrite is clobbered.
   Today both writers run on the same goroutine so it is latent, but the shape is
   exactly the "claim writer lock under the table lock" class.
3. **Latch reset on exit (question g).** The daemon's per-call `SetVoiceDeltaSink`
   at :952 already arms the latch; `voiceDeltaRearm()` at :174 re-arms for the rewrite
   (intended); :187 re-arms again (harmless duplicate); **:188 re-arms on return**.
   After the rewrite returns, the loop is left with `voiceDeltaFlushed=false` and a
   reset buffer while the sink is still installed — a second `voiceDeltaCommit` on
   the same loop before the daemon's deferred `SetVoiceDeltaSink(nil)` would flush
   AGAIN. No production path does that today (the daemon clears immediately), which is
   why this is HIGH-by-shape rather than a live double-speak. The entry-side re-arm
   at :187 is also a second, unreasoned re-arm of the same latch :174 just re-armed.

**Pin that should exist:** remove :182-189 and require every voice-delta pin to stay
green (proves the seam is dead); OR if the wrap is kept, a pin that calls
`SetVoiceDeltaSink(newSink)` from inside the rewrite's model callback and asserts the
field holds `newSink` after return (RED today), plus a pin asserting
`voiceDeltaFlushed == true` after `RunVoiceSpokenRewriteRetry` returns.

## E4 — HIGH — per-employee haru opt-in is documented but can never attach

**Commits:** 23972c594 (daemon predicate) + dd72e04f2 (child pool mount)

**HEAD code** internal/daemon/voice_haru.go:

```go
// employee_leg[employee].haru == true             -> admit even when global off   (:22)
func (w *VoiceWiring) haruLegAdmitted(cfg config.VoiceConfig, employeeID, leg string, omniAdmitted bool) bool {
	if omniAdmitted { return false }
	for i := range cfg.EmployeeLeg {
		if cfg.EmployeeLeg[i].Employee == employeeID && cfg.EmployeeLeg[i].Haru != nil {
			if !*cfg.EmployeeLeg[i].Haru { return false }
			if cfg.Haru.BinaryPath == "" || cfg.Haru.ModelPath == "" { return false }
			return true                                   // :81  admits with Enabled=false
		}
	}
	if !cfg.Haru.Enabled { return false }
```

cmd/meept-voice/main.go:

```go
	if cfg, err := config.LoadDefault(); err == nil && cfg.Voice.Haru.Enabled && cfg.Voice.Haru.ModelPath != "" {   // :153
		pool := providers.NewHaruEnginePool(...)
		child.SetHaruEngineSource(pool)
```

internal/voicechild/haru_leg.go:

```go
	addr := k.HaruAddr
	release := func() {} // pool-less mode: nothing to return        (:185)
	if src := p.child.haruSourceFor(); src != nil {                   // :186  nil when pool unmounted
		...Acquire...
	}
	...
	if err := sess.Connect(ctx, cfg); err != nil {                    // :215
		p.logger.Warn("voicechild: haru session connect failed; call continues on the cascade leg", ...)
```

**Why defect:** The daemon and the child resolve the SAME config with DIFFERENT
predicates. Daemon: row `haru=true` admits regardless of `Enabled`. Child: pool
mounts only on `Enabled`. With `voice.haru.enabled=false` +
`employee_leg[x].haru=true`, the daemon writes `haru_addr=ws://127.0.0.1:8100`; the
child has no pool, takes pool-less mode, dials 8100 where nothing listens, Connect
fails, and the call silently degrades — for exactly the row the docs
(haru-leg.md:92-95) and the truth table promise. The doc itself is self-contradictory:
:76 says `enabled` "also gates the engine pool mount", :94 says row-true "admits
even when the global flag is off". Neither side is wrong alone; together the feature
row is unreachable. Also: the daemon predicate takes a `leg string` it never reads.

**Failure scenario:** operator wants haru for the receptionist only; sets
`employee_leg[reception].haru=true`, leaves global off (as the doc instructs). Every
reception call logs `haru session connect failed` and runs cascade. No user-visible
error; the feature is silently inert.

**Pin that should exist:** an e2e/unit pin on the CHILD side that mounts the pool
when ANY `employee_leg[].haru == true` even if global `enabled=false` (requires the
child to evaluate the row — today it has no employee id at mount time, which is the
design gap), OR the daemon predicate must ALSO require `cfg.Haru.Enabled` and the
doc row must be deleted. Decide the contract; either way pin it.

## E5 — HIGH — TUI haru surface is a dead seam with a vacuous parity pin

**Commit:** edec4b512

```go
// internal/tui/haru_status.go
// :21-27
// ... The daemon's
// voice.local.events ring does not append them yet, so the live TUI
// status bar has no haru row to render today; this renderer is the
// parity surface the moment the kinds ride any event feed ...
func HaruEventLine(ev HaruEventRow) string {                  // :99
func HaruStatusToken(employee, callID string) string {        // :117
```

**Evidence:** `grep -rn "HaruEventLine\|HaruStatusToken\|tui\.HaruKind\|HaruEventRow"`
over `internal/ cmd/` excluding tests and the defining file: **0 hits**.
`grep -rn "haru_leg_attached\|HaruKind"` over `internal/daemon/ internal/voice/`
non-test: **0 hits** — the daemon never appends haru kinds to the event ring. The
Dart `voiceEventLine` cases are wired (they run on whatever the GUI feed carries)
but the feed never carries these kinds, so both surfaces are unreachable.

**Why defect:** repo rule: "Every feature needs at least one user surface ...
Internal-only code is incomplete." The commit title claims "TUI/GUI status parity";
the parity test compares two string tables, not two rendered surfaces fed by the
same event. This is the "renderer committed ahead of the wire" posture the file
cites from quota_status.go — but there the wire landed; here it has not.

**Pin that should exist:** a daemon-side pin that a haru attach/duck/resume on a live
call appends the matching kind to `voice.local.events`, and a TUI test that drives
`HaruEventLine` from a ring row (not a hand-built `HaruEventRow`).

## E6 — MED — haru keys emission block is unpinned through `sendKeysFrame`

**Commit:** 23972c594

```go
// internal/daemon/voice_keys.go:380-387
	if w.haruLegAdmitted(vcfg, employeeID, leg, kw.OmniVendor != "") {
		kw.HaruAddr = haruAddr(vcfg)
		kw.HaruVoiceRef = vcfg.Haru.VoiceRef
		kw.HaruCard = w.haruCardBlob(vcfg, employeeID)
		kw.HaruTemperature = vcfg.Haru.Temperature
		kw.HaruMaxDuckFrames = vcfg.Haru.MaxDuckFrames
		kw.HaruInjectMode = vcfg.Haru.InjectMode
	}
```

voice_haru_invariant_test.go:73 `line, err := json.Marshal(keysWire{})` and :115-122
hand-assigns the six fields then marshals. Neither calls `sendKeysFrame`. No test in
`internal/daemon/*_test.go` or `e2e/` calls `sendKeysFrame` with a haru config
(grep `haru_addr` in e2e/: 0). Deleting :380-387 is green everywhere. The predicate
(`TestHaruLegAdmitted`) is a real consequence pin for admission; the EMISSION is a
mirror. **Pin:** drive `sendKeysFrame` through the `voice_keys_emit_test.go` harness
with an admitted haru config and assert the six keys on the emitted line; and with
`haru=false` assert byte-identity against a pre-haru golden.

## E3 — MED — recover logs no stack

```go
func (l *AgentLoop) warnVoiceDeltaSinkPanic(r any) {        // voice_spoken_guard.go:60
	if l == nil || l.logger == nil { return }
	l.logger.Warn("voice delta sink panicked", "panic", r)
}
```

`grep debug.Stack internal/agent/voice_spoken_guard.go internal/agent/loop.go` → 0.
The daemon AGENTS.md rule was written for exactly this class (WireMemoryCapture
typed-nil). The pin `hasVoiceDeltaPanic` only checks the message + `panic` attr, so a
stack attr can be added without weakening it.

## Sandbagging-audit F-finding status at HEAD

The committed audit (`git show HEAD:.hermes/audits/2026-11-29-sandbagging-audit.md`)
contains exactly ONE finding, F1. There is no F2+ in the HEAD version; the working
copy adds only an "UPDATE ... F1 is fixed" paragraph (sibling edit, not mine).

| F-id | Status | Evidence |
|---|---|---|
| F1 traversal `../../../../etc/passwd` admitted | **PARTIALLY FIXED by c87f0b0a9 — OPEN at HEAD when process cwd is inside the jail** | jail now applied to all token positions (fence.go:418/454/473/498) and the pin red-runs (my archive reproduction). Root cause — `filepath.Abs` on PROCESS cwd at fence.go:297 with `workDir` never threaded — is UNTOUCHED; probe TestProbeE1c: cwd=`<jail>/a/b/c/d`, workDir=jail → `CheckCommandJailed` returns nil. Over-block arm (cwd outside jail → `./x` denied) also open. The audit's own "Fix direction" (thread workDir) was not implemented. |

Regression-question (e) check for F1: the "Contains instead of HasPrefix" class does
not apply here, but the analogous "all sibling call sites" sweep does — all four
`CheckPath` sites in `checkCommand` were converted, and `CheckPathJailed` /
`CheckCommandJailed` share one body. No sibling left behind within this file. The
`GroupFenceStage.CheckCommand` (fence_stage.go:403) remains un-jailed by design
(group-only lanes) — not a sibling of this conversion.

## Refuted (checked, NOT findings)

- **`haru.Register` has no production caller** → REFUTED: `internal/voice/haru/speechcpp.go:41`
  `func init() { Register(&speechcppAdapter{}) }`; `go list -deps ./cmd/meept-voice`
  includes `internal/voice/haru` (via `internal/voicechild/haru_leg.go:67`). Name() ==
  `"speechcpp"` == `haruAdapterName`. The attach switch's `haru.Lookup` succeeds in production.
- **Omni + haru both emitted for one employee** → REFUTED: `resolveOmniLeg` sets
  `kw.OmniVendor` only after every admission check (voice_keys.go:485); the haru
  predicate refuses on `kw.OmniVendor != ""` (:380). `TestVoiceKeysHaruEmission` pins
  the refuse arm. Child side: `if p.omniSelected() { ...; return nil }` at
  providers_wiring.go:381-399 returns BEFORE the haru block — two strategies cannot
  both be selected; default branch (all flags off) is cascade/local. (Residual
  defense-in-depth gap logged as E12.)
- **Absent-invariant byte shape changes for haru-disabled employees** → REFUTED:
  all six `haru_*` tags are `omitempty` on both wire sides (voice_keys.go:159-175,
  providers_wiring.go:201) and are only written inside the admitted branch. The
  pin for this is a mirror (E6) but the invariant itself holds.
- **`internal/daemon/components.go` haru hunks** → PREMISE REFUTED: HEAD
  `components.go` contains no haru reference (`git show HEAD:internal/daemon/components.go | grep -c -i haru` = 0).
  The sibling WIP diff there is an unrelated swap-completion feed. The haru seam
  into existing daemon code is `sendKeysFrame` only.
- **TUI haru "row" not sized via tableutil** → NOT APPLICABLE: haru_status.go is a
  line/token renderer with no `bubbles/table` viewport; the file documents this at
  :39-42. (The real TUI-seam problem is E5: it has no caller at all.)
- **`voice_service.dart` top-level `dart:io`** → CLEAN: imports are `dart:async`,
  `package:dio`, `package:flutter/foundation.dart`, and two relative files.
- **AGENTS.md row for `internal/voice/haru`** → PRESENT at AGENTS.md:68;
  `make agents-check` exit 0 ("coverage: 48 packages listed; no new omissions").
- **d81fa6f9b snapshot read twice / reload mid-call** → CLEAN: ONE
  `currentVoiceCfg()` read per call inside the `EventSetup` case (voice_wiring.go:1369;
  the F-6 idempotent guard at :1575 prevents re-recording), consumers read the map via
  `snapshotForCall`. The ctx stamp propagates `loopCtx` → talkloop `ctx` → `turnCtx`
  (talkloop.go:1911) → `Run`. Reload mid-call does NOT apply; the doc comment (:1364-1368)
  and the old gate comment both say "next call" — consistent. (Pre-existing, not a
  regression: `loopAcoustics` at :1348 still reads frozen `w.cfg`, outside the
  snapshot's claim.)
- **3d12cdd56 de-flake weakened the assertion** → NO: the one-child contract moved to a
  STRONGER terminal state (`runtime.status` registry count == 1) and the health probe
  became a liveness floor (≥1). Retirements: `TestSwapDispatchObserverFieldsRemainInert`
  was vacuous by the prior review's own D-F2 verdict (asserted two never-written fields
  were nil; the fields were deleted with it); `TestCadenceCarriesStreamFields` was NOT
  deleted — re-labelled honestly as a plumbing pin with the production pin named.
  (Helper doc drift logged as E8.)
- **658bc4792 / 65812d702** → test-only / docs-only; no production hunks to review.
- **65c78a546 `streamedSpeech.voicePlaySeen` latch** → per-turn struct
  (`streamedSpeech{}` at talkloop.go:2040), not a cross-turn latch; question (g) satisfied.
  `p.dispatchedAt` set at pipeline construction (:1924). `emitStreamVoicePlay` has two
  production callers (:2844, :2884).
- **f65f13cd4 port-less skip loses a REAL misconfigured model server** → the skip is
  silent in `Generate`, but 9d37f68fc (later) added `registerDirectUnroutableRuntimes`
  which re-registers every `!Routable` lifecycle provider on the direct path with an
  INFO line, and f65f13cd4's contradictory "keep NO direct endpoint" comment was removed
  by that commit. Only the stray :430 comment remains (E9).
- **Panic containment on the FIRST turn** → FIXED by 4d1bcf6eb: `voiceDeltaCommit`
  calls `invokeVoiceDeltaSink` at loop.go:3124; `TestVoiceDeltaPanicContainment_RawSinkFirstTurn`
  installs a raw sink through the real seam and recovers nothing. Sink close-once is
  the daemon's `defer streamSink.Close()` (voice_employee.go:955), unaffected by a
  contained panic.

## Files read
internal/security/fence.go (full), internal/agent/fence_stage.go (full),
internal/agent/executor_f1_jailed_command_pin_test.go,
internal/agent/executor_m3_commandscan_pins_test.go,
internal/agent/executor_fence_shell_pins_test.go,
internal/security/fence_test.go (chdir sites), fence_kv179_pins_test.go (M3 tests),
internal/agent/voice_spoken_guard.go (:1-190), internal/agent/loop.go (:3033-3130),
internal/agent/voice_delta_panic_pin_test.go, internal/daemon/voice_employee.go
(:771-1000), internal/daemon/voice_wiring.go (:284-330, :800-920, :1267-1400, :1570-1600,
:2100-2110), internal/daemon/voice_keys.go (:164-200, :362-390, :440-570),
internal/daemon/voice_haru.go (full), internal/daemon/voice_haru_invariant_test.go,
internal/daemon/llamaswap_registration.go (:255-345, :430),
internal/llm/llamaswap/generate.go (:85-125, :220-290), generate_test.go (diff),
internal/llm/runtime_manager.go (diff hunk), internal/voice/supervisor.go (:135-170),
internal/voice/talkloop.go (:540-560, :1900-1930, :2030-2045, :2160-2200, :2840-2890),
internal/voice/haru/registry.go (full), speechcpp.go (:40-75),
internal/voicechild/providers_wiring.go (:380-424), internal/voicechild/haru_leg.go
(:70-300), internal/voicechild/child.go (:285-310), internal/voicechild/keys.go (grep),
internal/tools/builtin/shell.go (Dir: sites), cmd/meept-voice/main.go (:130-180),
internal/tui/haru_status.go (full), ui/flutter_ui/lib/services/voice_service.dart
(imports + haru hunk), e2e/manifest.json (parsed: 0 haru entries),
e2e/suites/llama-swap/boot_test.go (:240-290, :440-445, :596-617),
docs/workflows/haru-leg.md (:71-115), .hermes/audits/2026-11-29-sandbagging-audit.md
(HEAD), 2026-11-29-regression.md, 2026-11-29-regression-fixwave.md,
2026-11-30-bughunt-baseline.log, AGENTS.md (:68), internal/agent/AGENTS.md,
internal/daemon/AGENTS.md (recover rule).

## What was NOT read
- The haru FEATURE internals (pool, adapter, shim, speechcpp protocol) beyond the
  seam entry points — auditor A's scope. `internal/voicechild/providers/haru_engine*.go`
  and `internal/voice/haru/speechcpp.go` past :75 were not read.
- `internal/voicechild/haru_e2e_test.go` / `haru_fake_test.go` bodies (1367 lines) —
  only their existence and that neither references the daemon emission.
- The omni leg's own internals beyond `resolveOmniLeg`'s OmniVendor write.
- No live daemon boot, no live llama-swap, no `-race` sweep, no full `go test ./...`
  (the parent's 2026-11-30 baseline log was read, not reproduced).
- Sibling WIP files (`internal/llm/client.go`, `llamaswap_idle.go`,
  `provider_manager.go`, working-copy `components.go`) — only diffed to confirm none
  touch my findings.

## Disclosure ledger
- Probes E1/E1b/E1c were run via `go test -overlay` with the test file in
  `/tmp/audE-probe/` — nothing was written into any package dir. The pre-fix red-run
  used `git archive c87f0b0a9~1` into `/tmp/audE-prefix.Xvvl` (left in place; a
  cleanup `rm -rf` was consent-blocked and not retried — harmless, outside the repo).
- HEAD moved 3ebbc467e → 20a9ce7fb mid-audit (one docs commit, no code files).
- E1's over-block arm pre-dates this wave; it is reported here because c87f0b0a9
  claimed F1 closed while leaving the audit's named root cause in place, and because
  regression question (d) is live for the exploit arm.
- E2/E5/E6 severities reflect the repo's own bar (HIGH = dead seam / vacuous pin on a
  HIGH-risk path / latent clobber); none is a live user-visible failure at HEAD.
