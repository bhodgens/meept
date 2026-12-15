# Config Voice Map - Implementation Leaf (01)

> **For the implementing agent:** You are the implementer. The gate tests
> for this leaf exist and are committed (`internal/config/voices_clone_test.go`).
> Make them pass. Do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit. Do NOT use read_file on existing source files — explore
> with search_files or terminal cat. Write once, do not read back. Work
> ONLY in: /Users/caimlas/git/meept/.hermes/worktrees/voice-clone-ensure

## Meta

- **Parent:** ../master.md
- **Scope:** C1 — VoiceConfig clone-voices map + resolution helper.
- **Dependencies:** 00T (TESTS_VALIDATED)
- **Estimated Context:** 55K
- **Budget:** wall 15m | tool calls 50 | thinking low — mechanical wiring to C1, do not re-derive pinned contracts
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Add `voice.voices` to the config schema so an agent's configured
`tts_voice` id can be associated with a clone source (wav + ref_text)
inside `~/.meept`, with relative-path resolution under
`<MEEPT_HOME>/voices/`. Pure config layer: no behavior, no sidecar logic.

## Context

- `internal/config/schema.go:6331` VoiceConfig; :6596-6607 `TTSRefAudio` shows the json/toml tag + doc-comment house style. Field blocks here are heavily commented — match density.
- Loader tests precedent: grep `TestVoice` in `internal/config/*_test.go` for how a json5 voice block is parsed in tests.
- Gate test pins the helper: `func (v VoiceConfig) CloneSource(voiceID, home string) (VoiceCloneSource, bool)` — returns ok only when id has an entry AND the resolved wav exists on disk (stat at call time; config load must NOT stat — a missing file degrades to not-a-clone at launch time, per master C1).

## Verified Anchors

- `internal/config/schema.go:6331` - VoiceConfig struct - insert field
- `internal/config/schema.go:6596-6607` - TTSRefAudio - style model
- `internal/config/voices_clone_test.go` - gate spec (read fully first)
- `internal/config/config.go:524` - EnvMeeptHome override pattern - helper's home arg comes from CALLER, not os.Getenv (daemon passes config.MeeptHome())

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
type VoiceCloneSource struct {
    WAV     string `json:"wav" toml:"wav"`
    RefText string `json:"ref_text" toml:"ref_text"`
}
func (v VoiceConfig) CloneSource(voiceID, home string) (VoiceCloneSource, bool)
```

### What This Leaf Consumes

- [C1] full text — owner 01 (implements)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Struct + field | Modify: `internal/config/schema.go` | `go test ./internal/config/ -run TestVoicesSchema` | undefined: VoiceConfig.Voices | green | Given voice block with "voices" map; When hujson load; Then entries; Given no voices key; Then nil map, zero behavior change |
| T2 | CloneSource helper | Modify: `internal/config/schema.go` (or adjacent new `voiceclone.go` if block is huge — orchestrator accepts either, keep package config) | `go test ./internal/config/ -run TestWAVRelativeResolve` | undefined | green | Given wav "caimlas.wav", home "/tmp/h"; Then "/tmp/h/voices/caimlas.wav"; Given "/abs/x.wav"; Then unchanged; Given "~/x.wav"; Then $HOME-expanded; Given absent file; Then ok=false |

## Self-Verification Checklist

- [ ] `go test -count=1 ./internal/config/` fully green; `git diff` vs gate commit touches NO *_test.go
- [ ] Struct doc comment explains the clone-ensure relationship + points at voice.voices usage
- [ ] No behavior added anywhere except config package; no daemon/voicechild edits
- [ ] `go build ./...` clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched** 2. **Verify command + output** 3. **Deviations** (none / rationale)

## Review Checklist (For Review Agent)

- [ ] Signatures byte-match C1 + gate tests
- [ ] stat-at-CloneSource (not at load) — re-read helper to confirm no load-time I/O
- [ ] Comment style matches schema.go density; tags exactly json+toml pair
- [ ] No test edits; no scope creep

Output: APPROVED or specific gaps with file + line references.

## Notes

- configui (`internal/configui/sections_voice.go:83` precedent) may want
  an editor row for voices; OUT OF SCOPE here — file as a follow-up note
  in your report if you see it's trivially addable, do not add it.
