# Qwen3 Local Clone Ensurer - Implementation Leaf (03)

> **For the implementing agent:** You are the implementer. Gate tests
> committed: `internal/voicechild/providers/qwen_clone_test.go`. Make them
> pass. Never edit gate tests. Do NOT commit. Do NOT use read_file on
> source files. Write once. Work ONLY in:
> /Users/caimlas/git/meept/.hermes/worktrees/voice-clone-ensure

## Meta

- **Parent:** ../master.md
- **Scope:** C4 qwen3 lane — implement VoiceEnsurer on the local qwen3 TTS adapter: probe `GET /v1/voices`, register `POST /v1/clone/register` (multipart: id, ref_text, file "wav").
- **Dependencies:** 02 (interface + hook exist)
- **Estimated Context:** 75K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

The primary production lane (user's local stack: daemon -> shim :8001 ->
speech.cpp :8002, clone engine tts_mlx_server.py :8003) gains
clone-ensure: first use of a configured clone id creates it from its
wav, subsequent uses skip. The engine-side endpoint exists after leaf
05; this leaf writes the Go client against C4's frozen wire and the
httptest gate fake. A scratch-live proof (Integration Test Plan 3) is
PART of this leaf's completion report.

## Context

- The qwen3 TTS adapter: `internal/voicechild/providers/tts_qwen3.go`
  (search `TTSVendorQwen3` dispatch in providers.go:46-49 to confirm
  entry points; BaseURL is cfg.BaseURL, required for qwen3 per the struct
  comment).
- Hook contract: your adapter must implement
  `EnsureVoice(ctx, id, wavPath, refText) (bool, error)` — the hook
  (02) calls it only when clone fields are populated.
- Probe shape: `GET {BaseURL}/v1/voices` -> `{"voices":[{"id":...}]}`
  (live engine already answers this shape — verified 2026-12-14 via
  curl). NOTE: BaseURL for qwen3 is the SHIM (:8001), which forwards
  clone voices to the clone engine (:8003); the shim gained
  voice_is_clone awareness on 2026-12-15. Decide via reading
  ~/meept-voice/tts_shim.py whether probe/register should hit the shim
  or the engine URL directly: the shim currently does NOT proxy
  /v1/clone/register. Simplest correct answer: config key `voice.
  clone_engine_url` OPTIONAL fallback = tts_base_url; report the choice
  as a Deviation with rationale either way — orchestrator adjudicates.
- Wire (C4): POST multipart/form-data, fields `id`, `ref_text`, file
  part named `wav`. 200 `{"ensured":true}`. 409/400 => error.
- Reuse house HTTP hygiene: follow the adapter's existing client patterns
  (timeouts! no default http.Client; check tts_qwen3.go's own client
  setup and copy it).
- Scratch-live proof: `VOICES_JSON=/Volumes/tmp/meept-voice-cloneproof/
  voices.json VOICE_DIR=/Volumes/tmp/meept-voice-cloneproof/voices
  <venv python> tts_mlx_server.py` on a FREE port (probe with lsof;
  engine start loads a slow model — run bounded, kill after; NEVER
  :8003; never touch live files). If engine startup is too heavy, the
  acceptable substitute is running JUST the registry functions via
  test_auto_register.py — state which you did.

## Verified Anchors

- `internal/voicechild/providers/providers.go:46-49` - TTSVendorQwen3 const - dispatch point
- `internal/voicechild/providers/tts_qwen3.go` - adapter struct + client patterns
- `internal/voicechild/clone.go` (from 02) - VoiceEnsurer + hook
- `~/meept-voice/tts_shim.py:47` - voice_is_clone routing - read for probe-vs-register URL decision
- `~/meept-voice/tts/test_auto_register.py` - scratch harness precedent (env overrides exist since 2026-12-15)

## Interface Contracts (From Parent)

### What This Leaf Exposes

`(*qwen3 adapter).EnsureVoice` satisfying
`voicechild.VoiceEnsurer` for vendor "qwen3".

### What This Leaf Consumes

- [C2] `VoiceEnsurer` - owner 02
- [C4] probe/register wire - owner 05 (server), pinned here as client

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Probe + register client | Modify: `internal/voicechild/providers/tts_qwen3.go` (or new `tts_qwen3_clone.go` if file is large) | `go test ./internal/voicechild/providers/ -run TestQwen3Ensure` | does not satisfy / undefined | green | F4 passes: listed=>no POST; missing=>POST multipart exact field names; POST 500=>(false, err) |
| T2 | Non-blocking hygiene | same files | `go test -count=1 ./internal/voicechild/...` | n/a | green | bounded ctx (derive from caller ctx + own 10s cap), no retry storms (one attempt; the hook's failure posture is WARN+default) |
| T3 | Scratch-live proof | none (script commands only, /Volumes/tmp) | the Context block's scratch run OR test_auto_register.py extended | n/a | proof in report | register id via Go-identical curl POST against scratch engine => id appears in GET /v1/voices; second POST idempotent |

## Self-Verification Checklist

- [ ] Gate tests green, `git diff` on them empty
- [ ] http client has explicit timeout; multipart field names byte-exact
- [ ] URL decision (shim vs engine) documented with rationale
- [ ] Full providers package suite green; `go build ./...` clean
- [ ] No live-stack contact (grep your own commands: no un-prefixed :8003, no live voices.json paths in any proof command)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched** 2. **Verify outputs** 3. **T3 proof transcript** 4. **Deviations incl. URL decision**

## Review Checklist (For Review Agent)

- [ ] Multipart matches C4 exactly (re-read leaf 05's server-side parser in report diff — the two MUST meet; this is the cross-lane seam)
- [ ] Idempotency: existing id never POSTs (F4 hit-count assertion)
- [ ] Failure => (false, err), never panic, never retries >1
- [ ] Scratch proof used /Volumes/tmp only; live files untouched

Output: APPROVED or specific gaps with file + line references.

## Notes

- If you conclude the shim SHOULD proxy /v1/clone/register (keeping
  tts_base_url single), propose it in the report; that would be a dated
  addendum to this tree (extra python edit), not your job to do.
