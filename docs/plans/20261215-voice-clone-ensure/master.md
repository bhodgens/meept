# Voice Clone-Ensure - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 5 leaf documents (00T, 01, 02, 03, 04, 05)
- **Scope:** Core voice-sidecar capability: at agent launch, if the resolved TTS voice is a configured clone that the upstream engine doesn't know yet, register (ensure) it from its wav + ref_text — for every clone-capable lane (local qwen3, qwen-omni hosted, future vendors).
- **Execution tree:** worktree `/Users/caimlas/git/meept/.hermes/worktrees/voice-clone-ensure`, branch `plan/voice-clone-ensure` (created 2026-12-15 off `fada95296`). Sibling sessions are live in main (`omni_fixwork` worktree, `internal/tts/player.go` WIP) — ALL dispatch and commits happen in the worktree path below. Never touch the primary checkout.

## Goal

Today a clone voice exists only if someone pre-registered it in the
engine's private registry (`~/meept-voice/tts/voices.json` or a manual
hosted enrollment like `qwen-omni-vc-caimlas-voice-…`). Owner intent:
meept's config associates each agent voice with a wav + its transcript
under `~/.meept`, and the sidecar ENSURES that clone exists on the
upstream voice model at agent launch — send the wav, create the clone,
use the id; no-op when it already exists. Lane-agnostic: any provider
that supports cloned voices implements the capability; providers that
don't are untouched.

## Architecture

Two new seams, no refactor (verified 2026-12-15 — the seams already
exist and accept additions):

1. **Config:** `voice.voices = { "<voice-id>": { wav, ref_text } }` in
   VoiceConfig (`internal/config/schema.go:6331`, json5/toml tags per
   house style; `TTSRefAudio` :6596-6607 is the closest single-value
   precedent). An agent's `employee_leg[].tts_voice` value that matches
   a `voice.voices` key is a CLONE ID; the resolver chain in
   `internal/voice/profile.go:100-115` stays unchanged — it already
   produces the final `TtsVoice` string.
2. **Sidecar ensure hook:** the daemon passes clone source (wav path +
   ref_text) to the voice child on the existing keys frame
   (`internal/daemon/voice_keys.go:56` keysWire `TTSVoice` field;
   additive omitempty fields mirror the house pattern at
   `internal/voicechild/keys.go:206`). At child open, after ProviderConfig
   is built and BEFORE first synthesis, an `ensureCloneVoice` hook checks
   whether the adapter implements the optional `VoiceEnsurer` interface
   and whether the engine already lists the id; missing => register from
   wav. Providers implement per lane: qwen3 local (`providers.go:46-49`
   TTSVendorQwen3 dispatch) gets a registry POST; omni hosted vendors
   (`internal/voice/omni/omni.go:170-171` Name registry, :122 VoiceID)
   get enrollment where the vendor API allows.

Failure posture (frozen): ensure is BEST-EFFORT. Any failure logs a loud
WARN and proceeds with the server-default voice; a call NEVER fails
because a clone couldn't be made. Non-clone voices (presets, already-
registered ids, empty) skip the hook entirely, byte-identical legacy.

## Interface Contracts

### C1: Config schema addition

```go
// internal/config/schema.go, inside VoiceConfig (json5 block "voice"):
//   "voices": { "<id>": { "wav": "...", "ref_text": "..." } }
type VoiceCloneSource struct {
    WAV     string `json:"wav" toml:"wav"`
    RefText string `json:"ref_text" toml:"ref_text"`
}
// VoiceConfig gains:
//   Voices map[string]VoiceCloneSource `json:"voices" toml:"voices"`
// WAV resolution: absolute, or ~-prefixed, or RELATIVE = under
// config.MeeptHome()/voices/ (so "caimlas" voice can live at
// ~/.meept/voices/caimlas.wav). Missing file at resolve time => the
// voice is treated as NOT a configured clone (WARN at launch, skip hook).
// Owner: 01; Consumers: 02 (daemon fills keysWire), 00T (schema tests)
```

### C2: VoiceEnsurer optional interface (voicechild)

```go
// internal/voicechild (canonical, e.g. open.go or new clone.go):
type VoiceEnsurer interface {
    // EnsureVoice registers id from wavPath/refText on this engine.
    // Returns ensured=true when the voice exists after the call
    // (created now or already present), false+err otherwise.
    EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error)
}
// NOT added to the TTS/streaming interfaces — adapters opt in by
// implementing it; type-assert at the hook. Zero changes to STT and
// non-clone TTS adapters.
// Owner: 02 (hook); Implementers: 03 (qwen3), 04 (omni qwen hosted)
```

### C3: Keys-frame fields + hook call site

```go
// internal/daemon/voice_keys.go keysWire (mirror tags BYTE-EXACT with
// internal/voicechild/keys.go, the house rule at keys.go:45 comment):
CloneWAV     string `json:"clone_wav,omitempty"`
CloneRefText string `json:"clone_ref,omitempty"`
// Daemon side (voice_keys.go:340 area): when resolved TtsVoice has a
// voice.voices[C1] entry, fill both with resolved values; else leave
// empty (omitempty => wire bytes identical to today — keys.go:206
// precedent, pinned by a byte-compat test).
// Child side hook:
func ensureCloneVoice(ctx context.Context, ens any, cfg ProviderConfig, wav, ref string, log *slog.Logger) bool
// call site: after adapter construction at child open, before first
// synth. ens implements VoiceEnsurer and wav != "" => probe+ensure.
// WARN-only failure posture (see Architecture). Returns whether the
// Voice should stay set in ProviderConfig (false => blank the voice,
// fall back to engine default).
// Owner: 02; Consumers: 03, 04, 00T
```

### C4: Engine registry probes (per lane)

```
qwen3 local:  GET  {tts_base_url}/v1/voices  -> {"voices":[{"id":...}]}
              POST {tts_base_url}/v1/clone/register
                   multipart: id, ref_text, wav file  (NEW endpoint,
                   implemented in ~/meept-voice by leaf 05; idempotent:
                   existing id -> 200 ensured=true)
omni qwen hosted: enrollment per the vendor voice-clone API; the repo
              already fakes dashscope (providers/fakedashscope_test.go) —
              04 mirrors that fake's wire for the test lane. Hosted clone
              ids carry the vendor naming (qwen-omni-vc-<name>-<ts>) —
              04 pins the exact request/response from
              docs/plans/20261128-voice-omni-leg Q-O1 research.
Owner: 05 (python) + 03/04 (Go clients); probe MUST precede register
call in both lanes (already-registered => zero POST).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-voice-clone-gates.md | leaf (gate) | none | 70K | A |
| 01 | 01-config-voices-map.md | leaf | 00T | 55K | B |
| 02 | 02-keysframe-and-hook.md | leaf | 01 | 85K | C |
| 03 | 03-qwen3-ensurer.md | leaf | 02 | 75K | D |
| 04 | 04-omni-hosted-ensurer.md | leaf | 02 | 80K | D |
| 05 | 05-python-register-endpoint.md | leaf | none (python, independent repo-less dir) | 45K | D |

## Dispatch Protocol

### Phase 0: Test Gate (before ANY implementation dispatch)

Dispatch 00T: tests only, RED via undefined symbols (package exists;
new identifiers don't). Validate in-session against the Test Gate matrix;
delta protocol; commit gate tests on the plan branch; mark TESTS_VALIDATED.

### Phase 1: Config

Dispatch 01 alone (schema addition is the root dependency).

### Phase 2: Keys frame + hook

Dispatch 02 alone. Its tests (from 00T) pin the byte-compat pin and
hook posture.

### Phase 3: Lanes (parallel wave D)

Dispatch 03 + 04 + 05 simultaneously — file-disjoint (03 owns
providers/ qwen3 lane, 04 owns omni/ + voicechild omni_leg, 05 owns
~/meept-voice/tts/tts_mlx_server.py + test file; 03 CONSUMES 05's
endpoint shape from C4, not its code). 03's live-engine integration
check may run against a SCRATCH copy (VOICES_JSON/VOICE_DIR env
overrides exist in tts_mlx_server.py since 2026-12-15) — NEVER the
live :8003.

### Phase 4: Integration review

After ALL children REVIEWED: `go build ./... && go vet ./...`, run the
affected suites, then full `go test ./internal/config/ ./internal/voicechild/... ./internal/voice/...` with -count=1.
Merge `plan/voice-clone-ensure` to main per multi-agent coordination
rules (check sibling tree first). Register scenario-pack Q1 resolution
(see Notes) after merge.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (signatures, types, paths)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows project conventions (AGENTS.md of internal/voice applies)
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print debugging, TODOs, placeholders)
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] Legacy byte-compat: omitempty keys frame proven unchanged by the
      pin test when clone fields are empty (02, 03, 04)

## Coding Conventions

- **Language/Framework:** Go 1.25; json5 config via tailscale/hujson; python stdlib-only in ~/meept-voice (its venv has no json5 pkg; installs forbidden).
- **Naming:** `Clone*`/`VoiceEnsurer` per C2/C3; json wire tags exactly as pinned (byte-exact daemon<->child mirror rule).
- **Imports:** follow existing package blocks; providers must not import config.
- **Error handling:** ensure failures wrap + WARN, never abort a call leg.
- **Testing:** house gate-test idiom (committed RED first); fakes in-package (fakedashscope pattern); no network in unit tests.
- **Formatting tool:** gofmt; `make lint-ci` is the repo gate at merge time (orchestrator runs it, not leaves).

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element | Verified by |
|-----|---------------------------------------------|--------------|-------------|
| R1 | "meept's voice sidecar to send whichever wav is in .meept associated with the config'd agent to the upstream voice model to create a clone, if one does not yet exist" | C1 (voices map), C3 (hook at child open before first synth) | 00T TestHookEnsuresMissingClone / TestHookSkipsExisting |
| R2 | "at agent launch" | C3 call site: child open path | 00T TestEnsureBeforeFirstSynth ordering |
| R3 | "part of core voice sidecar capability, tracked with meept" | This tree in ~/git/meept; C2 lives in internal/voicechild | merge to main (Phase 4) |
| R4 | "true for any model that can have cloned voices - whether it's local qwen, rumble, or qwen-omni or some future model" | C2 optional-interface design (adapters opt in; no shared-interface change) + C4 per-lane probes | 00T TestNonEnsurerSkips; lane leaves 03/04 |
| R5 | "This should be a part of core ... capability" incl. ref_text from config | C1.ref_text + C3.CloneRefText | TestKeysCarryRefText |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-voice-clone-gates.md | COMPLETE | 2 | landed IN 7d955f0d1 alongside impl (repo test-first rule: RED proven pre-dispatch at 95b1f84ad, sha-pinned, diff-verified intact at commit) |
| 01-config-voices-map.md | COMPLETE | 1 | 7d955f0d1; gauntlet 23/23 green after disk recovery (GOTMPDIR/GOCACHE off /Volumes/tmp) |
| 02-keysframe-and-hook.md | COMPLETE | 1 | 7d955f0d1; adapter-rebuild deviation accepted; daemon suite green |
| 03-qwen3-ensurer.md | COMPLETE | 1 | 3e78c29f8; orchestrator drainBody+cache-branch repairs; providers suite green un-overlaid |
| 04-omni-hosted-ensurer.md | COMPLETE | 1 | 3e78c29f8; Q-O1 §10/§11 quoted wire, enrolled.json cache, omni_leg hook, legacy pin green; connAt clamp + mutex-safe fake accepted |
| 05-python-register-endpoint.md | COMPLETE | 1 | ~/meept-voice/tts/tts_mlx_server.py:339 (unversioned); 28/28 offline, content-hash idempotent, synth lazy-load proven; shim proxy addendum 2026-12-17 (tts_shim.py:155, proof 12/12) |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T reaches TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-voice-clone-gates.md | 25m | 90 | full (test design) | none |
| 01-config-voices-map.md | 15m | 50 | low — mechanical wiring to C1 | none |
| 02-keysframe-and-hook.md | 25m | 110 | full | none |
| 03-qwen3-ensurer.md | 20m | 80 | full | none |
| 04-omni-hosted-ensurer.md | 25m | 90 | full | none |
| 05-python-register-endpoint.md | 15m | 50 | full | none |

Dispatch policy: one `delegate_task` call per wave; wave D is 3 tasks in
one call; every brief names the ABSOLUTE worktree path as working dir
(except 05, which works in /Users/caimlas/meept-voice/tts).

## Integration Test Plan

1. `go build ./... && go vet ./internal/config/... ./internal/voicechild/... ./internal/voice/...` (worktree).
2. `go test -count=1 ./internal/config/ ./internal/voicechild/... ./internal/voice/omni/` green, gate tests untouched (`git diff` empty vs gate commit).
3. Scratch-engine live proof (leaf 03): run `tts_mlx_server.py` with `VOICES_JSON`/`VOICE_DIR` pointed at /Volumes/tmp copies on a FREE port; drive the Go adapter against it; assert clone appears after first ensure, absent POST on second.
4. e2e: existing voice suites (`make e2e-fast-area` on a voice suite) still green — proves keys frame compat under real child boot.
5. `make lint-ci` at merge (orchestrator).

## Test Gate

Test leaves: 00T-voice-clone-gates.md — dispatched in Phase 0, validated
by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | voice.voices config map + WAV resolution | C1 / 01 | TestVoicesSchema, TestWAVRelativeResolve | n/a — config unit surface | PENDING |
| F2 | keysWire clone fields + byte-compat when empty | C3 / 02 | TestKeysWireCloneFields, TestKeysWireEmptyByteIdentical | TestVoiceChildBootsWithEmptyCloneFields (existing boot suite) | PENDING |
| F3 | Hook: ensure-on-missing, skip-on-existing, skip-non-ensurer, WARN-fallback | C2/C3 / 02 | TestHookEnsuresMissingClone, TestHookSkipsExisting, TestHookNonEnsurerSkips, TestHookFailureWarnsAndBlanksVoice, TestEnsureBeforeFirstSynth | n/a — fakes in-package | PENDING |
| F4 | qwen3 lane probe+register client | C4 / 03 | TestQwen3EnsureVoice (httptest engine fake), TestQwen3AlreadyListedNoPOST | scratch-live proof in Integration Test Plan 3 | PENDING |
| F5 | omni hosted enrollment client | C4 / 04 | TestOmniQwenEnsureVoice via fakedashscope pattern | n/a — hosted lane is live-gated, documented | PENDING |
| F6 | python register endpoint | C4 / 05 | test_auto_register.py additions (idempotent POST, collision precedence) | scratch server run (03's proof) | PENDING |

Statuses: PENDING | DELTA | VALIDATED

Delta log: (none yet)

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Cross-tree link: the sibling uptractor repo's scenario-packs tree
  (docs/plans/20261214-scenario-packs, commit 5fdc31e) pins voice ids
  `vc_nicodemus`/`vc_secretary` pending this feature. After merge +
  engine restart, scenario packs may switch to bare clone ids configured
  via `voice.voices` — record the switch as an addendum there; that
  tree's C4/Q1 already anticipates it.
- ~/meept-voice is NOT a git repo; leaf 05's edits are unversioned (flag
  to owner at Phase 4; a git-init recommendation rides the merge report).
- Never restart the live voice stack from any leaf (owner rule).
- Hosted enrollment (04) must NOT call the real DashScope API in tests;
  live validation is a separate owner decision (cost/credentials).
