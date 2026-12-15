# Voice Clone-Ensure Gate Tests - Implementation Leaf (00T)

> **For the implementing agent:** You are the gate-test implementer. Write
> TESTS ONLY — no implementation code beyond what tests define. Tests must
> fail RED for missing-implementation reasons (undefined identifiers in
> EXISTING packages — config/voicechild/voice_keys all compile today).
> Do NOT commit. Do NOT use read_file on existing source files — explore
> with search_files or terminal cat. Write each test file once, do not
> read back. Work ONLY in the worktree:
> /Users/caimlas/git/meept/.hermes/worktrees/voice-clone-ensure

## Meta

- **Parent:** ../master.md
- **Scope:** All F1-F6 gate tests + test doubles, committed before implementation leaves exist.
- **Dependencies:** none (runs first)
- **Estimated Context:** 70K
- **Budget:** wall 25m | tool calls 90 | thinking full (test design)
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the clone-ensure surface exactly: schema shape (C1), keysWire fields
+ byte-compat pin (C3), hook behavior (C2/C3), qwen3 client wire (C4),
omni fake-lane test (C4). Mirrors the house tests-first gate idiom
(`git log --oneline | grep "00T"` shows the pattern; see AGENTS.md in
internal/voice for test discipline).

## Context

- C1/C2/C3/C4 live verbatim in ../master.md — copy signatures exactly.
- Test homes: `internal/config/schema.go` (VoiceConfig at :6331),
  `internal/voicechild/` (ProviderConfig in open.go area; keys frames
  `keys.go:30-45` mirror rule; fakes pattern
  `providers/fakedashscope_test.go`, `providers/qwen_gate_test.go`).
- `internal/daemon/voice_keys.go:45` keysWire struct + the byte-exact
  mirror tests already there (grep `TestNoKeyLogs`, keys_frame tests) —
  the empty-fields byte-compat pin (F2) extends that pattern: marshal
  keysWire with clone fields unset and assert bytes match a golden
  captured from HEAD before your commit (`git stash`-free method:
  `go run` a tiny encoder against the PRE-state struct copy embedded as
  golden hex in the test file, or read the existing golden if one
  exists — check `voice_keys_test.go` first).
- Hook call site will be in package voicechild (`ensureCloneVoice`, C3);
  F3 tests belong in `internal/voicechild/clone_test.go`, package
  voicechild (internal tests needed to reach the unexported hook).
- F4: httptest server faking `GET /v1/voices` +
  `POST /v1/clone/register` (C4 shapes).
- RED shape: tests reference `VoiceConfig.Voices`, `VoiceEnsurer`,
  `ensureCloneVoice`, keysWire `CloneWAV` — all undefined today =>
  package-level compile RED, which is this repo's accepted 00T shape
  (docs/plans/20261110-uptractor-ports/00T-gate-tests.md precedent in
  the sibling tree).

## Verified Anchors

- `internal/config/schema.go:6331` - VoiceConfig - F1 target struct
- `internal/config/schema.go:6596-6607` - TTSRefAudio field - C1 tag-style precedent
- `internal/voicechild/keys.go:36-42` - TTSVoice keys field - F2 mirror point
- `internal/daemon/voice_keys.go:45,56` - keysWire struct + TTSVoice tag - F2 target
- `internal/voicechild/keys.go:206` - OpeningArmed omitempty precedent - comment-style model for Clone fields pin
- `internal/voicechild/providers/fakedashscope_test.go` - fake-server pattern - F5 model
- `internal/voicechild/providers/qwen_gate_test.go` - qwen3 adapter test harness - F4 model

## Interface Contracts (From Parent)

### What This Leaf Exposes

Committed RED gate tests + the exact identifier surface leaves 01-04
implement to: `VoiceConfig.Voices map[string]VoiceCloneSource`,
`VoiceCloneSource{WAV, RefText}`, `VoiceEnsurer` (C2),
`ensureCloneVoice` (C3 signature), keysWire `CloneWAV`/`CloneRefText`
(json tags `clone_wav`/`clone_ref`, omitempty).

### What This Leaf Consumes

- [C1] [C2] [C3] [C4] — signatures quoted from master.md, not restated

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | F1 config schema tests | Create: `internal/config/voices_clone_test.go` | `go test ./internal/config/ -run "TestVoices|TestWAVRelative"` | undefined: Voices | pass after 01 | Given json5 voice block with voices map; When load; Then entries populated; Given wav:"x.wav"; When resolved with MEEPT_HOME=/tmp/h; Then path == /tmp/h/voices/x.wav; Given missing file; Then IsConfiguredClone()==false semantics (test the resolver helper 01 must expose: `func (v VoiceConfig) CloneSource(voiceID, home string) (VoiceCloneSource, bool)` — pin THIS signature) |
| T2 | F2 keysWire tests | Create: `internal/daemon/voice_keys_clone_test.go` | `go test ./internal/daemon/ -run TestKeysWireClone` | undefined: CloneWAV | pass after 02 | Given struct with clone fields set; When marshaled; Then json keys clone_wav/clone_ref; Given unset; Then bytes equal a golden marshaled WITHOUT the fields (embed golden in test) |
| T3 | F3 hook tests | Create: `internal/voicechild/clone_test.go` (package voicechild) + `internal/voicechild/testdata/clonestub.wav` (tiny valid RIFF, generate via python one-liner, NOT committed binary bloat — keep under 2KB) | `go test ./internal/voicechild/ -run TestHook` | undefined: ensureCloneVoice | pass after 02 | Using fake ensurer (recorder struct in-test): Given listed=[id]; Then EnsureVoice NOT called; Given listed=[] + Ensure ok; Then called once, cfg.Voice preserved, true; Given Ensure error; Then WARN captured via slog test handler + returned false; Given non-ensurer adapter stub; Then skip, true (voice kept); Given wav==""; Then skip entirely — plus TestEnsureBeforeFirstSynth: hook function exists as a value called from the open path — assert via exported-for-test seam `var EnsureHook = ensureCloneVoice` if needed (pin that name) |
| T4 | F4 qwen3 client tests | Create: `internal/voicechild/providers/qwen_clone_test.go` | `go test ./internal/voicechild/providers/ -run TestQwen3Ensure` | undefined: EnsureVoice impl | pass after 03 | httptest fake per C4: Given GET lists id; Then no POST (record hits); Given GET lacks id; Then POST multipart with field names id/ref_text + file part named wav; Given POST 500; Then ensured=false + err non-nil |
| T5 | F5 omni lane tests | Create: `internal/voice/omni/clone_test.go` (or providers omni file — check where the qwen omni adapter lives first via search_files "omni_vendor" ; it may be internal/voicechild/providers/gemini.go-adjacent; place tests where the VoiceID is sent) | `go test ./internal/voice/omni/ -run TestOmniEnsure` (adjust to chosen package) | undefined | pass after 04 | Given fake enrollment endpoint; Then ensure registers, returns vendor id used on session; Given no clone configured; Then session uses configured omni_voice unchanged (legacy pin) |

## Self-Verification Checklist

- [ ] go build ./... in the worktree still COMPILES non-test code (RED = vet/compile of test packages only)
- [ ] `go vet ./internal/config/ ./internal/daemon/ ./internal/voicechild/...` shows ONLY undefined-symbol RED matching T1-T5 identifiers (report exact list)
- [ ] All referenced helper signatures (CloneSource, EnsureHook var name) written EXACTLY as pinned above
- [ ] No implementation added (grep: no func ensureCloneVoice in non-test files, no Voices field in schema.go)
- [ ] testdata wav < 2KB, valid RIFF header
- [ ] Interface contracts satisfied exactly

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** all created paths
2. **Verify command + output:** `go vet` RED list + one `-run` tail
3. **Deviations:** none / list (esp. if you moved F5's package — report WHERE the omni VoiceID wire lives)

## Review Checklist (For Review Agent)

- [ ] RED reasons are exactly the pinned identifiers (not typos, not import errors)
- [ ] Byte-compat golden in T2 generated against HEAD PRE-state (verify yourself: run the golden producer)
- [ ] Hook tests assert WARN-not-fail posture (F3) and pre-synth ordering
- [ ] No non-test source files created
- [ ] Signatures in tests match master.md C1-C4 verbatim (paraphrase drift = NEEDS_FIXES)

Output: APPROVED or specific gaps with file + line references.

## Notes

- If the omni VoiceID sends from the CHILD side via a different wire than
  keysWire, discover it and report — 04's brief may need a dated addendum.
- Keep test counts tight: F5 may be 2 tests, not 6. Gate coverage matrix
  is the contract; padding tests is scope creep.
