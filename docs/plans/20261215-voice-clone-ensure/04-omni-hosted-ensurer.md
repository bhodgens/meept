# Omni Hosted Clone Ensurer - Implementation Leaf (04)

> **For the implementing agent:** You are the implementer. Gate tests
> committed (see 00T T5 — locate where they landed via
> `git show --stat HEAD` of the gate commit; the 00T implementer chose the
> package and reported it). Make them pass. Never edit gate tests. Do NOT
> commit. Do NOT use read_file on source files. Write once. Work ONLY in:
> /Users/caimlas/git/meept/.hermes/worktrees/voice-clone-ensure

## Meta

- **Parent:** ../master.md
- **Scope:** C4 omni hosted lane — implement VoiceEnsurer for the qwen-omni realtime vendor: enroll clone from wav via the hosted voice API (fake-driven tests; live API calls are owner-gated and OUT of scope).
- **Dependencies:** 02
- **Estimated Context:** 80K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

The hosted omni lane (voice-omni-leg plan; live config shows an already-
enrolled `qwen-omni-vc-caimlas-voice-20261211135444588-0f46` id created
MANUALLY) gains the same ensure semantics: if the configured omni voice
has a `voice.voices` entry and the vendor hasn't enrolled it (or the
repo cannot cheaply probe), enrollment from wav+ref_text happens once
at leg open, id recorded for reuse. Where the vendor API is
probe-able, probe-first (mirror C4 qwen3 rule); where it isn't,
persist enrolled ids locally under `<MEEPT_HOME>/voice/enrolled.json`
so relaunch never re-enrolls blindly.

## Context

- Read FIRST: `docs/plans/20261128-voice-omni-leg/master.md` sections
  named Q-O1 (frozen VoiceID research) — the enrollment endpoint + id
  naming come from THAT tree's research, not invention (paraphrase-drift
  rule: quote, don't guess). omni registry:
  `internal/voice/omni/omni.go:122` (VoiceID), `:170-171` (vendor Name
  registry), `registry.go:27`.
- Child-side omni leg: `internal/voicechild/omni_leg.go` (keysWire omni
  fields per voice_keys.go:45 comment) — decide placement (omni pkg
  adapter vs voicechild leg) where the gate tests landed; report it.
- DashScope fake precedent: `providers/fakedashscope_test.go` — extend
  the same fake style for the enrollment endpoint; NO real network in
  tests (gate F5 depends on this).
- Local enrolled-id cache file if needed: additive JSON, atomic write
  (temp+rename), created only on success.

## Verified Anchors

- `internal/voice/omni/omni.go:122,170-171` - VoiceID + vendor registry
- `docs/plans/20261128-voice-omni-leg/master.md` Q-O1 - hosted clone API shape (source of truth)
- `internal/voicechild/providers/fakedashscope_test.go` - wire-fake pattern
- keysWire omni mirror fields (`internal/voicechild/keys.go:45` comment block)

## Interface Contracts (From Parent)

### What This Leaf Exposes

VoiceEnsurer for the qwen omni vendor adapter; optional enrolled-id
cache semantics documented in code comments.

### What This Leaf Consumes

- [C2] `VoiceEnsurer` - owner 02
- [C3] hook call site (omni legs reach the same hook) - owner 02
- [C4] hosted enrollment wire - owner 04 (research-pinned from Q-O1)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Locate + confirm call path | (research, report only) | `grep -rn "VoiceID" internal/voice/omni/ internal/voicechild/omni_leg.go` | n/a | report names the file:line where omni voice is bound per session | Given employee_leg omni_voice + voices entry; When leg opens; Then hook sees (id, wav, ref) |
| T2 | Enrollment client (fake-tested) | Modify/create per T1 finding (e.g. `internal/voice/omni/qwen_clone.go`) | `go test -count=1 ./internal/voice/omni/ ./internal/voicechild/ -run OmniEnsure` | undefined | green | F5 passes: enroll request wire matches Q-O1 quote; legacy path (no clone configured) byte-identical |
| T3 | Id reuse cache | same | extend tests | n/a | green | Given enrolled.json has id->vendor-id map; Then no re-enroll POST; Given file absent/corrupt; Then rebuild-once behavior, WARN not fail |

## Self-Verification Checklist

- [ ] Gate tests green + untouched; `go build ./...` clean
- [ ] Enrollment wire cited FROM Q-O1 (paste the doc line in the report — no paraphrase)
- [ ] Zero real-network calls in tests (grep the diff for api.domains)
- [ ] Cache atomic-write; no secrets in file (vendor ids only)
- [ ] WARN-only posture preserved (ensure failure => configured omni_voice fallback if present, else skip leg per voice-omni-leg posture rules)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched** 2. **Verify outputs** 3. **T1 path finding + Q-O1 quote** 4. **Deviations**

## Review Checklist (For Review Agent)

- [ ] Wire matches the research doc verbatim (open 20261128-voice-omni-leg/master.md yourself at the cited section)
- [ ] Cache corruption can't brick a launch
- [ ] Hosted lane failure posture matches voice-omni-leg C-O4 interplay (omni_leg_skipped_posture log) — ensure failure must NOT flip an admitted omni call to cascade silently without the existing log discipline
- [ ] No live-API contact anywhere in the leaf's evidence

Output: APPROVED or specific gaps with file + line references.

## Notes

- If Q-O1 shows the hosted API CANNOT list voices (no probe), the
  enrolled.json cache is mandatory, not optional — that's the T3 design
  justification; cite it in code comments.
