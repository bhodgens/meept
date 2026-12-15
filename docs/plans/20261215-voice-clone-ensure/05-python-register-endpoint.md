# Python Clone-Register Endpoint - Implementation Leaf (05)

> **For the implementing agent:** You are the implementer. Add the
> register endpoint to the qwen3 clone engine. Extend the committed
> offline suite (`test_auto_register.py`) as this leaf's gate (it is the
> 00T for python-side work; write new checks BEFORE the endpoint,
> observe them fail, then implement). Do NOT commit (not a git repo).
> Do NOT restart the live engine. Work in:
> /Users/bhodgens/meept-voice/tts  (stdlib-only python; the venv at
> ~/meept-voice/rumble/.venv is the runner; pip installs are FORBIDDEN)

## Meta

- **Parent:** ../master.md (tree lives in the meept worktree; this leaf's files are outside that repo — flagged unversioned)
- **Scope:** C4 qwen3 server side — `POST /v1/clone/register` (multipart id/ref_text/wav) + keep `GET /v1/voices` shape.
- **Dependencies:** none (wire frozen in C4; Go client lands in 03 independently)
- **Estimated Context:** 45K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

The clone engine (tts_mlx_server.py, :8003, the MLX qwen3 clone server
that owns voices.json) accepts runtime registration so the sidecar can
ensure voices at agent launch instead of dir-scan-at-boot. Registration
persists (write voices.json) so restarts keep it — same durability the
dir auto-register feature established 2026-12-15.

## Context

- `tts_mlx_server.py` current state: `auto_register_from_dir()` at :145,
  startup hook :354-360, env overrides VOICES_JSON/VOICE_DIR/MEEPT_CONFIG
  (added 2026-12-15 for scratch testing). FastAPI app.
- Wire (C4, MUST match 03 exactly): `POST /v1/clone/register`,
  multipart/form-data — text fields `id`, `ref_text`; file field name
  `wav`. Response 200 `{"ensured": true, "id": "<id>"}`. Validation
  failures 400; collision with EXISTING id: if same wav content hash =>
  200 ensured (idempotent); if DIFFERENT wav => 409.
- Voices registry entry shape: match existing voices.json entries
  `{name?, wav, ref_text, seconds}` — compute seconds from the wav
  (`_wav_duration` helper exists). Register copies the uploaded wav into
  VOICE_DIR as `<id>.wav` (never reference callers' paths).
- Sanitize `id`: `^[a-z0-9][a-z0-9_-]{0,63}$` (reject path chars).
- Persistence: add entry then rewrite voices.json atomically (tmp+rename).
- Concurrency: registration during an active session — guard with the
  file's existing lock pattern if any, else an asyncio.Lock around the
  register function; model reload NOT triggered by register (voices are
  data, engine lazy-loads ref at synth time — verify by reading how
  existing voices are consumed in the synth path; if the engine caches
  loaded refs keyed by path, the new entry must not poison the cache).

## Verified Anchors

- `tts_mlx_server.py:145` - auto_register_from_dir - registry-write pattern to reuse
- `tts_mlx_server.py:98` - _json5_strip - (config read precedent)
- `tts_mlx_server.py` _wav_duration - seconds computation
- `test_auto_register.py` - scratch harness (env overrides, /Volumes/tmp dirs) — extend THIS file
- `~/meept-voice/tts_shim.py:47` - voice_is_clone — after registration the shim's clone routing for bare ids must keep working (it queries GET /v1/voices — no shim change needed; verify and report)

## Interface Contracts (From Parent)

### What This Leaf Exposes

`POST /v1/clone/register` per C4; voices.json entry durability; GET
/v1/voices unchanged shape.

### What This Leaf Consumes

- [C4] - owner master (client 03 meets this server at the same frozen wire)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | New checks first (RED) | Modify: `test_auto_register.py` (add section F: register endpoint) | `rumble/.venv/bin/python tts/test_auto_register.py` | no route / 404 assertion fails | green after T2 | Given scratch env (VOICES_JSON/VOICE_DIR to /Volumes/tmp); When POST valid register; Then 200+entry in voices.json+wav copied+GET lists id; Given bad id; 400; Given existing-same-hash; 200; Given existing-diff-hash; 409 |
| T2 | Implement endpoint | Modify: `tts_mlx_server.py` | same | n/a | green | all F checks pass; model-load path untouched |
| T3 | Synth-lane proof | none | scratch engine run on FREE port: register 'probeid', then hit the synth endpoint with voice=probeid if the engine can synth in scratch mode cheaply; ELSE assert the synth code path reads registry per-call (cite line) | n/a | proof or citation in report | clone id is immediately usable without restart |

## Self-Verification Checklist

- [ ] Full test_auto_register.py green (incl. the 2026-12-15 19 checks — zero regressions)
- [ ] No pip installs, stdlib + existing deps only; py_compile clean
- [ ] Live files untouched: `git`? no repo — verify by mtime: voices.json + vc_*.wavs mtimes unchanged, :8003 process NOT restarted (pgrep check in report)
- [ ] Wire field names byte-match C4 (id/ref_text/wav) — paste the parsed-field assertions in report

**DO NOT COMMIT (no repo).** Leave files in place; report exact paths.

## Completion Report Format

1. **Files touched** 2. **Test tail output** 3. **T3 evidence** 4. **Deviations**

## Review Checklist (For Review Agent)

- [ ] Idempotency by CONTENT HASH not just id presence (03 relies on probe-first, but double POST must not 500)
- [ ] Atomic writes; bad upload (non-wav bytes) rejected with 400, not crash
- [ ] Registry entry shape identical to existing vc_* entries
- [ ] 409-on-different-wav does NOT overwrite existing reference
- [ ] Live engine verifiably untouched

Output: APPROVED or specific gaps with file + line references.

## Notes

- Recommendation for orchestrator at Phase 4: git-init ~/meept-voice/tts
  so this + the 2026-12-15 auto-register work are versioned (owner asked;
  decision pending).
