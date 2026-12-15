# Keys Frame + Ensure Hook - Implementation Leaf (02)

> **For the implementing agent:** You are the implementer. Gate tests
> committed: `internal/daemon/voice_keys_clone_test.go`,
> `internal/voicechild/clone_test.go`. Make them pass. Never edit gate
> tests. Do NOT commit. Do NOT use read_file on source files — search_files
> or terminal cat. Write once. Work ONLY in:
> /Users/caimlas/git/meept/.hermes/worktrees/voice-clone-ensure

## Meta

- **Parent:** ../master.md
- **Scope:** C2 + C3 — VoiceEnsurer interface, keysWire clone fields (daemon + child mirror), ensureCloneVoice hook + its call site at child open before first synth, daemon-side population from CloneSource.
- **Dependencies:** 01 (CloneSource helper exists)
- **Estimated Context:** 85K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Plumb the clone association end-to-end WITHOUT any lane logic yet:
the daemon resolves `voice.voices[tts_voice]` (01) into two additive
omitempty keysWire fields; the child receives them; at open, after the
TTS adapter is constructed and before the first synthesis call,
`ensureCloneVoice` type-asserts `VoiceEnsurer` and runs probe-then-
register. With no lane implementing VoiceEnsurer yet (03/04 land after),
the hook's skip paths are the whole tested behavior — legacy is
byte-identical, which the F2 pin proves.

## Context

- keysWire: `internal/daemon/voice_keys.go:45-56`; populated near :340
  (`TTSVoice: p.TtsVoice` line — that function has the profile p; find it
  via search_files `TTSVoice:` in internal/daemon).
- Child-side keys struct: `internal/voicechild/keys.go:36-42` — MIRROR
  rule (byte-exact tags, comment at :45 says so). Add the same two
  omitempty fields with mirror comments (precedent: OpeningArmed at
  keys.go:206 — "ADDITIVE + OMITEMPTY").
- Hook target package: voicechild. Adapter construction point: search
  `NewTTS` in `internal/voicechild/providers_wiring.go` (the C3 factory)
  and the open path in `internal/voicechild/open.go` / `child.go` — place
  the call after construction, before the pipeline starts speaking. The
  gate pins an exported-for-test seam `var EnsureHook = ensureCloneVoice`.
- WARN-only posture: on ensure error, log via the child's slog logger
  (TestNoKeyLogs pins logging hygiene — do not log wav contents; path +
  voice id + vendor are fine) and BLANK cfg.Voice so the engine uses its
  server default (master: false => blank the voice).
- Voice-not-configured fast path: wav=="" => return true without touching
  the adapter (zero behavior change).

## Verified Anchors

- `internal/daemon/voice_keys.go:45` - keysWire struct - add fields
- `internal/daemon/voice_keys.go:340` - population site (TTSVoice: p.TtsVoice) - add CloneWAV/CloneRefText fill
- `internal/voicechild/keys.go:36-42` - child mirror struct
- `internal/voicechild/keys.go:206` - OpeningArmed additive/omitempty precedent comment style
- `internal/voicechild/providers_wiring.go` - NewTTS factory (C2/C3 dispatch: providers.go:46-49 vendor consts)
- daemon profile resolution: search `CloneSource` consumers + `TTSRefAudio` usage in voice_clip_planner.go:473-498 (hash pattern — same home-path flavor of stat)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
type VoiceEnsurer interface {
    EnsureVoice(ctx context.Context, id, wavPath, refText string) (bool, error)
}
func ensureCloneVoice(ctx context.Context, ens any, cfg ProviderConfig, wav, ref string, log *slog.Logger) bool
var EnsureHook = ensureCloneVoice  // exported-for-test seam, pinned by gate
```
Plus keysWire fields: `CloneWAV json:"clone_wav,omitempty"`,
`CloneRefText json:"clone_ref,omitempty"` (daemon + child mirrors).

### What This Leaf Consumes

- [C1] `VoiceConfig.CloneSource(voiceID, home)` — owner 01
- [C2] [C3] signatures — owner 02 (implements)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | keysWire + mirror fields | Modify: `internal/daemon/voice_keys.go`, `internal/voicechild/keys.go` | `go test ./internal/daemon/ -run TestKeysWireClone` | undefined: CloneWAV | green | F2 pins pass incl. empty-bytes golden |
| T2 | VoiceEnsurer + hook + seam | Create: `internal/voicechild/clone.go` | `go test ./internal/voicechild/ -run TestHook` | undefined: ensureCloneVoice | green | all five F3 hook tests pass (ensured/skip-existing/non-ensurer/warn-blank/skip-empty) |
| T3 | Call site at child open | Modify: `internal/voicechild/open.go` or wherever TTS adapter is constructed+used first (verify placement per Context) | `go test ./internal/voicechild/ -run TestEnsureBeforeFirstSynth` + existing suite green | hook never called | green | F3 ordering test passes; `go test -count=1 ./internal/voicechild/...` fully green |
| T4 | Daemon population | Modify: `internal/daemon/voice_keys.go` (use profile p + config access available at the site; if VoiceConfig isn't in scope there, trace how TTSRefAudio reaches this code path and ride the same channel) | full daemon pkg: `go test -count=1 ./internal/daemon/ -run "TestKeys|TestVoice"` | n/a | green | Given employee_leg tts_voice with a voices entry (test fixture); Then keysWire clone fields populated with resolved absolute wav + ref_text; Given preset voice id "serena"; Then fields empty |

## Self-Verification Checklist

- [ ] `go test -count=1 ./internal/config/ ./internal/daemon/ ./internal/voicechild/...` green
- [ ] Gate tests untouched (`git diff HEAD -- '*_test.go'` empty — you commit nothing; report status)
- [ ] Byte-compat: with clone fields unset, marshaled keysWire == pre-change golden (F2 proves; confirm you didn't reorder fields)
- [ ] No lane logic added (no HTTP in voicechild/clone.go; ensure clients come in 03/04)
- [ ] WARN path logs no wav bytes; build clean: `go build ./...`

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched** 2. **Verify outputs** (3 command tails) 3. **Exact call-site line chosen for T3** + why before-first-synth is guaranteed there 4. **Deviations**

## Review Checklist (For Review Agent)

- [ ] Hook placement actually precedes first synth in the real child boot path (read the open path yourself; don't trust the report's line number)
- [ ] Daemon mirror tags byte-exact both structs
- [ ] Blank-on-failure semantics match master (false => cfg.Voice blanked, call proceeds)
- [ ] No edits to any lane provider; gate diff empty
- [ ] No artifacts, no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- If keysWire travels through a versioned frame (voiceframe pkg exists),
  the omitempty JSON test still covers it — but check `grep -rn
  keysWire internal/voiceframe` before assuming; report findings as
  Deviations if the wire is elsewhere than expected.
