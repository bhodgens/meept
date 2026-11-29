# Child Leg: Audio-Retention Gate + Transcript `source` Stamping — Implementation Leaf

> **For the implementing agent:** Make the gate T7 cases pass (additive
> rows per amendment A6). Do NOT weaken existing gate tests. Do NOT
> commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Amendment A6 (2026-11-28, owner: "we don't necessarily want
  to retain all audio, only the text transcripts... configurable at the
  agent level and/or for local audio"): honor the resolved audio-
  retention flag on the omni/hosted lane (raw .raw WRITES become config-
  gated; hosted default OFF, local default ON unchanged), and stamp the
  transcript `source` field on hosted rows (C-O9).
- **Dependencies:** 03/01–03 REVIEWED (same files, last in branch sequence)
- **Estimated Context:** 60K
- **Concurrency Group:** A-seq (fourth)

## Goal

Hosted conversations keep their TEXT history unconditionally and their
RAW AUDIO only when the operator asked for it — without touching the
shipped default-on LOCAL recording (commit 85bf112bb) that the owner
requested the same day.

## Context — FROZEN FACTS (grep-verified 2026-11-28)

- Local CLI recording lives in the CLI process: `localFlags.
  resolvedRecordDir` (cmd/meept/voice.go:172-186 — default
  `$MEEPT_HOME/voice_recordings`, `--record DIR` > default > `--no-record`
  ""), `setupLiveSpeaker` (:997, opens `<call>.raw` playback tee +
  `<call>-mic.raw`), `micTee` (:1223). THE LOCAL DEFAULT STAYS ON
  (C-O10: `voice.local.record_audio` default true) — this leaf adds the
  config GATE around the existing default, never flips it.
- Hosted-side retention: the daemon resolves the per-employee value
  (voice.hosted.record_audio default false; AGENT.md frontmatter
  `voice_audio_retention: ""|on|off` override via the ResolveProfile
  row-precedence shape, internal/voice/profile.go:90) and passes it in
  the keys line as `omni_record_audio` (C-O2, additive; stt_key/tts_key
  pattern internal/daemon/voice_keys.go:43-44).
- Transcript source values (C-O9): `"cascade"` | `"omni-native"` |
  `"omni-injected"`; `""` = legacy (omitempty keeps old rows/consumers
  byte-identical — TranscriptLine verified at internal/voice/callstore.go:83-87).
  The CLI mirror `voiceLocalTranscriptResult` (cmd/meept/voice.go:2835)
  surfaces it.

## Verified Anchors

- [cmd/meept/voice.go:172-186] - resolvedRecordDir - the local default-on gate point
- [internal/voice/callstore.go:83-87] - TranscriptLine - where Source lands
- [internal/daemon/voice_keys.go:43-44] - stt_key/tts_key - the omni_record_audio ride-along pattern

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Keys decoder gains `OmniRecordAudio bool` (json `omni_record_audio`,
  zero-value = false = hosted audio NOT retained — the additive default
  is SAFE-by-omission: an old daemon line yields false, matching the new
  hosted default).
- The omni leg's recorder tee opens files ONLY when the flag is true;
  when false: bytes flow, nothing is written, ONE INFO line
  `hosted audio retention off (voice.hosted.record_audio=false)` per call.
- Hosted transcript rows carry `source` values per C-O9.
- Local CLI: `record_audio` config gate around resolvedRecordDir's
  default (explicit `--record DIR` STILL overrides config-off — flag
  beats config at the CLI surface; `--no-record` beats both).

### What This Leaf Consumes

- [C-O2] `omni_record_audio`; [C-O9] source values; [C-O10] defaults;
  04/02 delivers the config fields + resolution helper

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | keys decode additive `OmniRecordAudio` + String()/redact line unchanged (bool carries no material) | Modify: internal/voicechild/keys.go | `go test ./internal/voicechild/ -run TestOmniKeys -count=1` | field undefined | PASS | Given omni_record_audio:true; Then decoder true; absent ⇒ false |
| T2 | Gate the omni-leg recorder tee on the flag; default-off hosted writes ZERO files; when on, existing .raw path/format untouched (C-O6) | Modify: internal/voicechild/omni_leg.go | `go test ./internal/voicechild/ -run TestOmniRetention -count=1` | no gate | PASS | Given flag false + fake audio stream; Then no file created; given true; Then bytes land identical to today's tee |
| T3 | `source` stamping: hosted user row `"omni-native"` (or `"omni-injected"` when a DIRECTOR inject answered), assistant rows likewise; cascade rows unchanged (`""` or "cascade" — minimal-diff choice recorded) | Modify: omni_leg.go + internal/voice/callstore.go TranscriptLine field (1 field + doc) | `go test ./internal/voice/ -run TranscriptSource -count=1` | field absent | PASS | Given omni turn; Then stored JSON has `"source":"omni-native"`; legacy rows byte-identical (omitempty) |
| T4 | CLI local default preserved: `voice.local.record_audio=false` suppresses the default dir but `--record DIR` still wins; `--no-record` still wins | Modify: cmd/meept/voice.go resolvedRecordDir | `go test ./cmd/meept/ -run RecordDir -count=1` | gate absent | PASS | Given config off, no flag; Then recordDir ""; Given config off + --record /tmp/x; Then /tmp/x |

## Self-Verification Checklist

- [ ] Local shipped default unchanged: a default config records to voice_recordings (85bf112bb behavior byte-identical; existing tests green UNMODIFIED)
- [ ] Hosted default OFF proven: omni scenario writes no .raw (gate T2/T7)
- [ ] Transcript rows complete REGARDLESS of audio retention (C-O9 unconditional)
- [ ] Old-row JSON byte-identity golden for TranscriptLine without source (omitempty)
- [ ] ≤3 files per task group; gate diffs additive only

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test outputs incl. the byte-identity goldens;
3. the source-value mapping table as implemented; 4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] Retention gates AUDIO FILES ONLY — never a transcript row (C-O9 vs C-O10 boundary)
- [ ] keys-line old-daemon behavior: absent omni_record_audio ⇒ false on hosted, local CLI unaffected (config-side gate)
- [ ] `--record`/`--no-record` precedence matrix proven (T4)
- [ ] No new sink invented — existing .raw format/paths only (voice-omni-analyze.py compatibility when retention ON)

## Notes

- Phone/signal hosted legs: the same resolved flag concept applies
  (voice.hosted.record_audio); wiring those legs to it is branch 04/02's
  config task + this flag's daemon-side read — record cross-note in the
  tracking table, do not fork a fifth leaf here.
