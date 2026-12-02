# Bughunt A — HARU VOICE LEG (duplex-front engine pool + adapter)

**Scope:** READ-ONLY audit of the haru voice leg landed in
`4d1bcf6eb..3ebbc467e` on `main`. **HEAD verified:** `3ebbc467efaaa40271fe7daf66e49ecb9f242052`.
No files edited, no git state changed (sibling uncommitted edits in
`internal/daemon/components.go`, `internal/llm/*` untouched). One
throwaway probe test was written to `internal/voicechild/` and deleted in
the same shell invocation (git status clean afterwards); it is recorded
under Refuted R3.

**Commits fully diffed (production hunks read at HEAD):**
`309587107` (schema + keys selectors), `01d01704c` (adapter + registry),
`2c2884345` (engine pool + spawn), `23972c594` (daemon keys emission),
`dd72e04f2` (child leg + cmd mount + pipeline/clear/keys hooks),
`edec4b512` (TUI/GUI status + docs), `0391f147a` (#204 temperature warn),
`e794c281f` + `611152ba8` (socrates shim + launcher, live tests).
Test-only commits `a65561989`, `06db00fc9` read for pin strength.

**Build / tests run (GOTOOLCHAIN=auto, `-p 2`):**

| command | result |
|---|---|
| `go build ./...` | ok |
| `go test -race ./internal/voicechild/providers/ -run Haru` | ok (2.2s) |
| `go test -race -tags e2e ./internal/voicechild/ -run Haru` | **FAIL** — `TestHaruLegSessionErrorReleasesLease` (deterministic, 5/5 runs, with and without `-race`) |
| `go test ./internal/voicechild/ -run Haru` (keys tests, no tag) | ok |
| `go test ./internal/daemon/ -run Haru` | ok |
| `go test ./internal/config/ -run Haru` | ok |
| `go test ./internal/tui/ -run Haru` | ok |
| `go test -race ./internal/voice/haru/` | (live test skips; compile ok) |

---

## Findings

| ID | SEV | commit | file:line @ HEAD | finding |
|---|---|---|---|---|
| A1 | HIGH | 2c2884345 / 23972c594 | `providers/haru_engine.go:217-219`, `daemon/voice_haru.go:130-136`, `voice/haru/speechcpp.go:116-125` | production dial address omits the CA `/v1/dialogue` path; `Connect` dials verbatim → every real-engine attach fails to cascade |
| A2 | HIGH | dd72e04f2 | `voicechild/providers_wiring.go:407-409`, `voicechild/haru_leg.go:186-221`, `child.go:491,550` | `Acquire` + `Connect` run synchronously on the single C1 dispatch loop with a deadline-less ctx; cold F16 load / exhausted pool (up to 10 min) freezes every call on the child |
| A3 | HIGH | dd72e04f2 | `voicechild/haru_leg.go:420-449`, `voice/haru/speechcpp.go:195-200,281-306` | session-error path never tears the leg down: committed gate test RED at HEAD; lease + 2 goroutines leak per dropped session |
| A4 | HIGH | dd72e04f2 | `voicechild/haru_leg.go:212` | `HaruTemperature` passed to the start message unfloored; absent selector → `"temperature":0` → the exact #204 silence (child applies no default) |
| A5 | HIGH | edec4b512 | `tui/haru_status.go:49-122`, `ui/flutter_ui/lib/services/voice_service.dart:578-595` | leaf 06 is a dead seam: `HaruEventLine`/`HaruStatusToken`/kind consts have zero production callers; no haru kind is ever emitted to any feed the TUI/GUI reads |
| A6 | HIGH (vacuous pin) | 23972c594 | `daemon/voice_haru_invariant_test.go:35-84` | absent-invariant "pin" marshals a hand-built empty `keysWire{}`; never drives `sendKeysFrame`; passes if the `haruLegAdmitted` guard were deleted |
| A7 | HIGH (vacuous pin) | dd72e04f2 | `voicechild/haru_e2e_test.go:317-363` | duck zero-feed pin cannot fail: the pacer pads zeros whenever `micQ` is empty and parks real chunks while ducked, so `zeroFrames != 0` holds with `Duck()` as a no-op |
| A8 | MED | 2c2884345 | `providers/haru_engine.go:234-241,289-292` | `retried` is re-declared inside the `for` body — the "ONE lazy respawn per Acquire" bound is dead code; a load-then-die binary spins spawn→dead→spawn until the ctx/10-min cap |
| A9 | MED | dd72e04f2 | `voicechild/pipeline.go:2435-2447`, `haru_leg.go:294-303` | `haruInjectStart()` runs before the gen check; a clear landing between the worker's gen check and `playbackStream` re-opens the duck, `haruInjectEnd(false)` won't close it → Haru muted ≤2.6 s after a barge-in |
| A10 | MED | dd72e04f2 | `voicechild/providers_wiring.go:400-409,410-422` | comment claims attach runs "after startTranscripts so the STT lane is live first"; code runs it BEFORE `constructProviders` and `startTranscripts` — ordering inverted vs. the stated contract |
| A11 | MED | dd72e04f2 | `voicechild/providers_wiring.go:325-368` | `normalizeHaruFlexSelectors` rewrites raw JSON by substring to accept a STRING-typed `haru_temperature`/`haru_max_duck_frames` that no daemon emits — production code shaped around a test-fixture bug |
| A12 | LOW | 2c2884345 | `providers/haru_engine_proc.go:85-89` | `haruSuperviseDisabled` has zero writers (prod or test); the "documented escape hatch" (`supervise: false`) is unreachable for haru |
| A13 | LOW | 0391f147a | `providers/haru_engine_test.go:382-405` | #204 warn test swaps the global `slog.Default()`; racy against any concurrently logging test in the package |
| A14 | LOW | 309587107 | `config/schema.go:6397-6398` | duplicated doc-comment line in `VoiceHostedConfig` |
| A15 | LOW | 611152ba8 | `scripts/haru_shim_launcher.sh:14-16` | committed launcher hardcodes three `/Users/caimlas/...` absolute paths (non-portable; research-only) |

---

### A1 — HIGH — production dial address has no `/v1/dialogue` path

```go
// providers/haru_engine.go:217
func haruAddr(port int) string {
	return "ws://127.0.0.1:" + strconv.Itoa(port)
}
// daemon/voice_haru.go:130
func haruAddr(cfg config.VoiceConfig) string {
	port := cfg.Haru.BasePort
	if port <= 0 { port = config.DefaultHaruBasePort }
	return fmt.Sprintf("ws://127.0.0.1:%d", port)
}
// voice/haru/speechcpp.go:116-125
func (s *speechcppSession) Connect(ctx context.Context, cfg SessionConfig) error {
	addr := cfg.Addr
	if addr == "" { addr = s.defaultAddr }
	...
	c, _, err := websocket.Dial(dialCtx, addr, nil)   // dialed VERBATIM
```

**Why it is a defect.** The frozen CA contract in the same package says
`dial ws://addr/v1/dialogue` (`speechcpp.go:6`, `haru.go:60`) and the
spike confirms the real route (`scripts/haru_spike/bridge.py:68,625`:
`WS_PATH = "/v1/dialogue"`, `ws://{host}:{port}{WS_PATH}`). Both producers
of the address — the pool (`Acquire` return) and the daemon's range-head
selector — emit a bare `ws://127.0.0.1:PORT`, and `Connect` never appends
a path. Every test uses the fake's `addr()` which bakes
`fakeHaruPath = "/v1/dialogue"` into the address, and the socrates shim
added a catch-all route with the comment *"CA dial: any path (meept dials
addr verbatim)"* (`scripts/haru_ca_shim.py:265`) — both hide the mismatch.

**Failure scenario.** Operator enables `voice.haru` with a real
`speech serve` on 8100. Every call: pool leases, `Connect` dials
`ws://127.0.0.1:8100`, the server has no websocket at `/` → dial fails →
`haru session connect failed; call continues on the cascade leg`. The
feature degrades on 100% of calls while every gate stays green.

**Pin that should exist.** A `speechcpp.Connect` test against a fake
whose dialogue handler is registered at exactly `/v1/dialogue` (no
catch-all), driven with the address `haruAddr(port)` produces, asserting
`EventReady`. Or: `Connect` normalizes a path-less addr to
`/v1/dialogue`, pinned both ways.

---

### A2 — HIGH — `Acquire`/`Connect` block the single C1 dispatch loop

```go
// child.go:491,550 — the ONE frame loop
case line := <-lineCh:
	c.handleLine(readCtx, line)
...
case "keys":
	c.failCall(frame.CallID, c.handleKeysFrame(line), "keys")

// providers_wiring.go:407
if k.HaruAddr != "" {
	p.haruAttach(k)
}
// haru_leg.go:183-221
ctx, cancel := context.WithCancel(p.ctx)          // NO deadline
...
	acquired, rel, err := src.Acquire(ctx)         // cold F16 load: minutes; exhausted: up to 10 min
...
if err := sess.Connect(ctx, cfg); err != nil {    // 10 s dial + "started" wait
```

**Why it is a defect.** `handleLine` is the single serialized frame
dispatcher for every call on the child. `haruAttach` runs on it and
calls `HaruEnginePool.Acquire` with a deadline-less ctx, so the pool's
own caps govern: `haruReadyMaxWait = 10 * time.Minute` (cold model load)
and `haruAcquireMaxWait = 10 * time.Minute` (all leases held). This is
exactly the class `internal/voice/AGENTS.md` forbids under "ASYNC
ANALYZER INIT (bughunt 2026-11-18)": *"the ONNX dlopen/session load must
never block the single C1 frame dispatch loop (it delayed `setup` and
queued every other call's say/clear/end behind the load)."* The omni
`Connect` is also on-loop but is a cloud WS dial (hundreds of ms); haru's
is a model load measured in minutes.

**Failure scenario.** Two local calls are live; `max_instances=1` and
the engine is cold (or leased by call A). Call B's keys frame arrives →
the loop parks in `Acquire` for up to 10 minutes. Call A's `say`,
`clear`, `end`, and `clip_render` frames all queue behind it: A's
barge-in `clear` never lands, A's hangup `end` never lands, the daemon's
2 s write deadline errors and the call silently dies on the daemon side
while the child is stuck. Default `max_instances=1` makes the exhausted
arm the common case under any concurrency.

**Pin that should exist.** A child test with a `HaruEngineSource` whose
`Acquire` blocks on a gate; while blocked, a second call's `say` frame
must reach its pipeline (and an `end` must tear it down) within the
normal bound. Fix shape: attach on a goroutine (the `analyzerInit`
WaitGroup posture) with the attach-then-store race closed by a
`haruInit` barrier in `close()`.

---

### A3 — HIGH — session-error path never tears the leg down (gate test RED at HEAD)

```go
// haru_leg.go:420-436
func (l *haruLeg) consumeEvents() {
	for {
		select {
		case <-l.ctx.Done():
			return
		case ev := <-l.events:
			switch ev.Kind {
			case haru.EventClosed:
				...
				l.teardown()
				return
// speechcpp.go:195-200
func (s *speechcppSession) pump(ctx context.Context) {
	for {
		typ, data, err := s.conn.Read(ctx)
		if err != nil {
			s.emitClosed(err)
			return
```

**Evidence.** `go test -count=1 -tags e2e ./internal/voicechild/ -run
TestHaruLegSessionErrorReleasesLease` → `--- FAIL ... condition not met
within 5s: error-path release`, **5/5 runs, with and without `-race`**.
The child log for that run shows NO `haru session ended` line; instead
the pacer kept ticking and fired `haru_duck_cap_reengaged` at 130 frames
and `haru_resume` ~2.6 s after `CloseClientConnections()` — i.e. the
pump never produced `EventClosed`, the pacer's `Feed` kept "succeeding",
and `teardown()` was never reached.

**Why it is a defect.** `teardown()` (session `Close` + lease `release`,
exactly once) is reachable only via `EventClosed` or the pipeline's
`close()`. When the engine's socket dies without a clean WS close frame
(crash, `kill -9`, OOM after load — the common failure for a 10 GB F16
process), the pump's `Read` does not return and nothing tears the leg
down for the life of the call. Consequences: (1) the pool lease stays in
`live` → with `max_instances=1` every later haru call is
`haru_pool_unavailable` until that call ends or the child exits; (2) the
`pacer` and `consumeEvents` goroutines run for the call's life; (3) the
pacer keeps `Feed`-ing into a dead socket every 20 ms, warn-once.

**Pin that should exist.** The committed test IS the pin; it is RED.
Fix shape: a `Feed` error (or N consecutive errors) must call
`teardown()`, or the pacer must observe `pumpDone` (closed by the pump
on exit) rather than only `ctx.Done()`.

---

### A4 — HIGH — `haru_temperature` absent → start message `0` → the #204 silence

```go
// haru_leg.go:208-214
cfg := haru.SessionConfig{
	Addr:        addr,
	VoiceRef:    k.HaruVoiceRef,
	Card:        k.HaruCard,
	Temperature: k.HaruTemperature,     // 0 when absent — no floor
	Language:    haruCardLanguage(k.HaruCard),
}
// speechcpp.go:134-141
start := startMessage{
	...
	Temperature: cfg.Temperature,        // `"temperature":0` on the wire
```

**Why it is a defect.** Issue #204 (commit `0391f147a`) established that
the speak/not-speak head renders 100% silence at low temperature and
that the *cold default* is the trap. The #204 fix added a WARN at pool
construction (`normalizeHaruEngineConfig`) — but the **pool's
temperature never reaches the session**. The session temperature comes
from `k.HaruTemperature`, and `haruAttach` applies no default: an
absent selector (omitempty on `float64` zero, or a daemon whose
`[voice].haru` block skipped `NormalizeVoiceAcousticDefaults`'s
`<= 0 → 0.6` pass, or any hand-built daemon) decodes to `0` and the start
message carries `"temperature":0` — exactly the silent-engine value the
issue named. The keys.go comment (`HaruTemperature ... Absent = daemon
default`) asserts a default that does not exist on the consuming side.
The duck/inject selectors get `capFrames <= 0 → 130` and the card gets
`language == "" → "en"` at the attach site; temperature is the one
selector left unfloored. The #204 warn fires at `cmd/meept-voice` pool
construction only, so an operator sees a healthy boot and a silent leg.

**Failure scenario.** `[voice].haru` enabled with `temperature` unset
and a daemon config path that skipped normalization (or an older
daemon): the child spawns the engine at 0.6 (pool default, no warn),
the session starts it at 0, Haru never speaks, no WARN anywhere.

**Pin that should exist.** `haruAttach` with `KeysFrame{HaruAddr: ...}`
and `HaruTemperature: 0` must produce a start message with
`temperature == 0.6` (frozen default) or refuse the attach with a WARN —
never `0`. Pin at the fake server's recorded start JSON.

---

### A5 — HIGH — leaf 06 TUI/GUI status is a dead seam

```go
// tui/haru_status.go:20-27 (the file's own header)
// ... The daemon's
// voice.local.events ring does not append them yet, so the live TUI
// status bar has no haru row to render today; this renderer is the
// parity surface the moment the kinds ride any event feed ...
// haru_status.go:99,117
func HaruEventLine(ev HaruEventRow) string { ... }
func HaruStatusToken(employee, callID string) string { ... }
```

**Evidence.** `grep -rn "HaruEventLine\|HaruStatusToken\|HaruEventRow\|HaruKind"`
over non-test `.go` files returns only the defining file. The seven kinds
exist in production solely as slog INFO *message names*
(`p.logger.Info("voicechild: haru_leg_attached", ...)`,
`haru_leg.go:242,301,332,349,350,357,429`) — never appended to
`TelemetryRing`, never on the WS event feed. The Dart `voiceEventLine`
cases (`voice_service.dart:578-595`) cannot match any produced `kind`.
The AGENTS.md parity claim ("the TUI/GUI render layer pins the lowercase
line strings ... parity-tested both directions") describes parity of
unreachable strings.

**Why it is a defect.** The repo rule: *"Every feature needs at least
one user surface (CLI, TUI, GUI, or HTTP)... Internal-only code is
incomplete."* Leaf 06 is the haru leg's declared user surface and ships
a feature that does nothing. The parity tests (`haru_status_test.go`,
Dart `voice_events_subscription_test.dart`) are non-vacuous for string
equality but guard dead code.

**Pin that should exist.** An e2e that attaches a leg and asserts the
`voice.local.events` RPC returns a `haru_leg_attached` row, then the
TUI/GUI line renders from that row.

---

### A6 — HIGH (vacuous pin) — daemon absent-invariant never exercises the emission path

```go
// voice_haru_invariant_test.go:69-81
w := &VoiceWiring{logger: discardLogger()}
if w.haruLegAdmitted(tc.cfg, "reception", "phone", false) {
	t.Fatalf("non-admitted config admitted (case %s)", tc.name)
}
line, err := json.Marshal(keysWire{})          // hand-built EMPTY struct
...
for _, k := range haruWireKeyNames {
	if strings.Contains(string(line), `"`+k+`"`) {
```

**Why it is vacuous.** `keysWire{}` with every haru field at its zero
value omitempty-marshals to no haru keys by construction — the
assertion cannot fail regardless of `sendKeysFrame`. The header
admits it: *"unit-pinned here since the emission block lives in
sendKeysFrame and the predicate is the seam."* No test in
`internal/daemon` drives haru through `sendKeysFrame` (grep: only
`voice_keys_emit_test.go` / omni posture tests call it, none set
`Haru`). Deleting `if w.haruLegAdmitted(...)` at `voice_keys.go:380`
and populating `kw.HaruAddr` unconditionally leaves every daemon test
green while every non-haru call's keys line grows `haru_*` selectors —
the CH2 byte-identity contract broken silently.

**Pin that should exist.** A `sendKeysFrame` test through a wired
`VoiceWiring` with `Haru.Enabled=false` that captures the raw
`SendRaw` line and asserts `!strings.Contains(line, "haru_")`; and the
admitted twin asserting all six present.

---

### A7 — HIGH (vacuous pin) — duck zero-feed pin cannot fail

```go
// haru_e2e_test.go:340-349
framesBefore, _ := rec.feedStats()
writeMicChunk(t, h.micIn, 5)
fakeHaruAwait(t, 5*time.Second, "duck-window feed frames ...", func() bool {
	f, _ := rec.feedStats()
	return f > framesBefore+3
})
f, zero := rec.feedStats()
if zero == 0 {
	t.Fatalf("duck window fed %d frames, ALL with audio content ...")
}
// haru_leg.go:389-404 (production pacer)
ducked := l.ducked
var payload []byte
if !ducked {                       // while ducked, micQ is NOT read
	select { case ch := <-l.micQ: payload = ch; default: }
}
l.legMu.Unlock()
...
if payload == nil {
	payload = zeros                  // empty queue → zero-payload frame
}
```

**Why it is vacuous.** The test never calls `Duck()`/`Resume()` and
only requires `zeroFrames != 0`. The pacer emits a zero frame every
20 ms tick the queue is empty — and the test writes 8 chunks total
(160 ms of audio) against a 5 s window, so >90% of frames are zero
by the empty-queue branch alone. With `speechcppSession.Duck` reduced
to `return nil` the assertion still holds. The "Resume restores real
feed" half (`z < fr`) is likewise satisfied by the attach-time duck cap
firing on its own at 130 frames, not by any `Resume` call. The gate
test for the spike's central OQ2 finding proves nothing about Duck.

**Pin that should exist.** Fill `micQ` with non-zero chunks (write
continuously at ≥ real-time), assert pre-duck frames are all non-zero,
call `openDuck()`, then assert the NEXT N frames at the fake are all
zero while the queue is non-empty; `closeDuck` → non-zero resumes.

---

### A8 — MED — `retried` respawn bound is dead code

```go
// haru_engine.go:234-241
for {
	var (
		reuse    *haruInstance
		recycle  *haruInstance
		slot     = -1
		retried  bool        // <-- re-zeroed EVERY iteration
		notified <-chan struct{}
	)
...
// :289-292
	if errors.Is(err, errHaruInstanceDead) && ctx.Err() == nil && !retried {
		retried = true   // discarded on continue
		continue
	}
```

**Why it is a defect.** The variable is scoped inside the loop body, so
`!retried` is always true; the comment's *"ONE lazy respawn per Acquire
(bounded: a binary that dies at exec cannot spin spawn->dead->spawn
forever)"* describes a bound that does not exist. A model that loads
partially then dies (OOM on a 10 GB F16, corrupt GGUF that survives the
first seconds) spins exec→load→die→exec until the caller's ctx or
`haruReadyMaxWait`. `TestHaruEnginePoolAcquireCtxBounded` tolerates
`errHaruInstanceDead` as a valid outcome and so never counts the spins.

**Failure scenario.** Combined with A2 (no deadline on the attach ctx):
a bad model file re-execs a 10 GB binary in a tight loop on the
dispatch loop for 10 minutes per call, starving the host.

**Pin that should exist.** A spawnFn that returns a proc dying on its
first `IsRunning()` poll; assert `spawned <= 2` after `Acquire` returns.

---

### A9 — MED — stale-gen `playbackStream` re-opens the duck after a clear

```go
// pipeline.go:2435-2447
p.haruInjectStart()                      // opens duck BEFORE the gen check
defer func() { p.haruInjectEnd(drained) }()
...
p.playMu.Lock()
if p.playGen != gen {
	p.playMu.Unlock()
	return false                       // drained=false → haruInjectEnd no-ops
}
// haru_leg.go:298-303
if leg == nil || !drained { return }
```

**Failure scenario.** Worker passes the `genRetired` check at
`pipeline.go:2331`; a barge-in `clear()` lands (bumps gen,
`closeDuck("barge-in clear")`); `playbackStream` starts, `haruInjectStart`
re-opens the duck, the gen check fails, return false. Nobody closes the
window: Haru stays muted until the 130-frame cap (2.6 s). The user
interrupted and hears Haru silent for 2.6 s. Bounded by the cap → MED.

**Pin that should exist.** Clear-then-stale-stream ordering: after
`clear()`, drive a `playbackStream` with a stale gen; assert
`haru_duck_start` is NOT logged after the clear's `haru_resume`.

---

### A10 — MED — attach ordering inverted vs. the stated contract

```go
// providers_wiring.go:400-422
// ... Runs AFTER the cascade providers + transcript session start
// below-ordered hook: the attach happens after startTranscripts so
// the STT lane is live first (the cascade owns content dispatch).
if k.HaruAddr != "" {
	p.haruAttach(k)
}
if err := c.constructProviders(p); err != nil { ... }
...
p.startTranscripts()
return nil
```

**Why it is a defect.** The comment states the attach runs after the
cascade is live; the code runs it first. With A2 this means a
multi-minute `Acquire` completes BEFORE this call's own STT provider is
even constructed — the cascade the contract says is "authoritative and
untouched" is delayed by the haru attach. The doc/code drift is itself
a defect under the repo's design-consistency rule.

**Pin that should exist.** Assert ordering at the log: `providers
constructed` / `startTranscripts` precede `haru_leg_attached` for a
keys frame with `haru_addr`.

---

### A11 — MED — raw-JSON substring rewrite to accept a fixture-only string shape

```go
// providers_wiring.go:325-368
func (w *keysWire) UnmarshalJSON(data []byte) error {
	type alias keysWire
	flexed := normalizeHaruFlexSelectors(data)
	return json.Unmarshal(flexed, (*alias)(w))
}
func normalizeHaruFlexSelectors(data []byte) []byte {
	s := string(data)
	for _, key := range []string{"haru_temperature", "haru_max_duck_frames"} {
		quoted := `"` + key + `":"`
		idx := strings.Index(s, quoted)
		...
		s = s[:idx] + `"` + key + `":` + replacement + s[start+end+1:]
```

**Why it is a defect.** The daemon emits NUMBERS; the CH2 contract says
numbers; the leaf-01 round-trip test pins numbers. The only producer of
the quoted form is the e2e fixture `haruKeysLine`
(`haru_fake_test.go:666`, `json.Marshal(v)` over a `map[string]string`).
Rather than fix the fixture, leaf 04 added a custom `UnmarshalJSON` that
rewrites the raw line by substring match. Risks: (a) a hand-rolled JSON
rewrite on the one line that carries every provider secret; (b) a
quoted-but-empty or non-numeric value is left as a string → the
fixed-type decode errors → the whole keys frame fails → `failCall` tears
down the call (whereas the number path would have been a zero default);
(c) it is the exact "workaround shipped as the final solution" shape
the repo forbids.

**Pin that should exist.** None should — the fixture should emit
numbers and the custom unmarshal be removed.

---

### A12 — LOW — `haruSuperviseDisabled` is unreachable

`haru_engine_proc.go:89` declares it as *"the documented escape hatch
(per-endpoint `supervise: false`)"*; there is no config field, flag, or
test that writes it. The haru engine cannot be spawned unsupervised.

### A13 — LOW — #204 test swaps the global logger

`haru_engine_test.go:385-387` `slog.SetDefault(h)` for the test body;
any parallel test in `providers` logging during the window races the
swap (and leaks haru's WARN text into another test's handler). Pass a
handler into `normalizeHaruEngineConfig` instead.

### A14 — LOW — duplicated comment line

`config/schema.go:6397-6398` — `// (opt-in retention): text transcripts (C-O9) stay unconditional` twice (introduced in `309587107`).

### A15 — LOW — launcher hardcodes user paths

`scripts/haru_shim_launcher.sh:14-16` execs
`/Users/caimlas/.hermes/hermes-agent/venv/bin/python` with two more
`/Users/caimlas/git/meept/...` paths. Research-only, but committed.

---

## Refuted (checked, NOT defects — do not re-check)

- **R1 — mic chunk aliasing in `haruEnqueueMic`.** `pumpAudioIn` copies
  every read (`pipeline.go:1834-1835` `data := make(...); copy`), so the
  slice pushed to `micQ` is never the reused read buffer. Safe.
- **R2 — pid-file TOCTOU / stale-pid reuse / symlink (class d).** The
  pool never touches pid files; it delegates to `llm.RuntimeProcess`
  (ownership token, `ErrRuntimeNotOwned`, sweep-only reaping) per
  `internal/daemon/AGENTS.md`. The spawn guard `haruPortInUse` is a
  pre-exec probe only; a TOCTOU between probe and exec would surface as
  the engine failing to bind → `IsRunning()==false` → lazy respawn
  (bounded by A8's bug, not a new one). No new pid-file surface.
- **R3 — flex rewrite corrupts a card containing the literal key.**
  Probed: `"haru_card":"{\"persona\":\"set haru_max_duck_frames\":\"5\" ok\"}"`
  decodes with `HaruMaxDuckFrames=130`, card intact — the inner quotes
  are backslash-escaped so `strings.Index` on `"key":"` does not match.
  (Throwaway probe, deleted; tree clean.)
- **R4 — `SetHaruEngineSource` typed-nil.** `src == nil` does miss a
  nil `*HaruEnginePool` boxed in the interface, but the only production
  caller passes a freshly-constructed non-nil pool and `Acquire` has
  its own `p == nil` guard. No crash path.
- **R5 — attach/teardown race leaks the lease via `close()`.** `close()`
  cancels `p.ctx` so the leg goroutines exit, but `teardown()` would be
  skipped if the leg pointer stored after `haruTeardown()` ran. Every
  trigger of `close()` for a given call (`handleEnd`, `failCall`) is
  serialized on the same dispatch loop as `handleKeys`, so the window
  is unreachable *because* of A2's blocking. Collapses into A2/A3.
- **R6 — omni + haru double-attach.** `pumpAudioIn` `continue`s on
  `omniSelected()` before the haru fan-out (`pipeline.go:1897`), and
  `haruLegAdmitted` refuses when `kw.OmniVendor != ""`. Both halves hold.
- **R7 — `haru_voice_ref` path as a privilege boundary.** It reaches the
  local engine's start JSON only, from the token-authenticated daemon
  over the unix text socket; same trust domain as the child's own
  config file. Not a boundary.
- **R8 — I/O under a mutex.** `haruSourceFor` takes `c.mu` with no I/O;
  `handleKeys` holds no `c.mu`; `clear()` snapshots `p.haru` under
  `playMu` and resumes off-lock; `openDuck`/`closeDuck` do session I/O
  after `legMu` release. Clean.
- **R9 — duck/played/barge-in/cap tests (T3', T4, T7, T8, T6).**
  `TestE2EHaruDuckCap`, `TestE2EHaruBargeIn`, `TestE2EKeysLineHaru`,
  `TestE2ECascadeNoHaru` drive the real pipeline through `handleSay` /
  `handleClear` and assert on the fake's recorded frames and the
  captured log — reverting `capReengage`, the clear→`closeDuck`, or the
  `HaruAddr != ""` switch fails them. Non-vacuous. (T3 duck is the
  exception — A7.)

---

**Files read:** `internal/voice/AGENTS.md`, `docs/agents/voice-invariants.md`,
`internal/voice/haru/{doc,haru,registry,speechcpp}.go`,
`internal/voicechild/providers/{haru_engine,haru_engine_proc}.go`,
`internal/voicechild/haru_leg.go`, `internal/voicechild/providers_wiring.go`
(full), `internal/voicechild/keys.go` (haru hunk), `internal/voicechild/child.go`
(serve/handleLine/handleEnd/setter), `internal/voicechild/pipeline.go`
(pumpAudioIn, playbackWorker, playbackStream, clear, close),
`internal/voicechild/omni_leg.go` (startOmniLeg, for comparison),
`internal/daemon/voice_haru.go`, `internal/daemon/voice_keys.go` (keysWire +
sendKeysFrame), `internal/config/schema.go` (haru hunk + normalize),
`internal/tui/haru_status.go`, `ui/flutter_ui/lib/services/voice_service.dart`
(haru hunk), `cmd/meept-voice/main.go` (mount), `scripts/haru_ca_shim.py`
(routes), `scripts/haru_shim_launcher.sh`, `scripts/haru_spike/bridge.py`
(route constants); tests: `haru_engine_test.go`, `haru_leg_lifecycle_test.go`,
`haru_e2e_test.go`, `haru_fake_test.go` (addr/feedStats/haruKeysLine),
`voice_haru_invariant_test.go`, `haru_status_test.go` (parity grep),
`live_shim_test.go`, `live_pool_dialogue_test.go`.

**NOT read:** `docs/workflows/haru-leg.md` beyond a grep for ordering
claims; `internal/config/haru_schema_test.go` and
`internal/voicechild/keys_haru_test.go` in full (commit `06db00fc9`;
the keys round-trip/redaction tests passed and are not on a HIGH path);
`internal/voice/haru/speechcpp_test.go` in full; the Dart test file beyond
the haru block; `internal/llm/runtime_process.go` body (trusted per the
daemon AGENTS.md delegation contract — R2); `ui/flutter_ui` parity test
execution (no Flutter toolchain run).
