# Fixer W2-C — TUI haru ring parity (W2-A-5) — 2026-12-04

- Repo: `/Users/caimlas/git/meept` (branch `main`, SHARED tree)
- Verified first at HEAD `0f56fbaa1` (== the audit's anchor sha; `0f56fbaa1..HEAD` empty at start).
- Finding: `.hermes/audits/2026-12-04-wave2-A-supervisor-residuals.md` W2-A-5 — CONFIRMED at HEAD before fixing.
- Result: **1 finding fixed, 1 commit** (`de287d631`), gates green, red-proof recorded.

## Fix (commit de287d631)

`internal/tui/models/voice.go` `isHaruVoiceEventKind` whitelisted only the seven
name-only haru engine kinds, so `haru_said` / `stt_deaf` ring rows were dropped at
BOTH TUI gates (the `PollHaruEvents` continue at ~:374 and `ApplyHaruEvent`'s early
return at ~:467) while the CLI (`cmd/meept/voice.go:1650-1668`) and the Dart mirror
(`voice_service.dart:641-655`) render both.

Changes (all in owned files):
- `internal/tui/models/voice.go` — whitelist extended with
  `tuiHaruKindSaid` ("haru_said") / `tuiHaruKindSttDeaf` ("stt_deaf");
  `VoiceHaruEventMsg` gains `Text` (haru_said's speech segment); the model's
  `lastHaru*` state / `PollHaruEvents` / `ApplyHaruEvent` / `HaruEventRow` /
  `stopLocked` thread `Text` end-to-end; the frozen-seven comments updated (the
  seven NAME-ONLY names stay frozen; the two payload kinds ride the same C3
  additive convention per `internal/voiceframe/frame.go`).
- `internal/tui/haru_status.go` — `HaruKindSaid` / `HaruKindSttDeaf` constants;
  `HaruEventRow` gains `Text`; `HaruEventLine` renders the CLI's EXACT lines:
  `"HH:MM:SS [haru] said: <text>"` with the honest `(no text)` marker
  (`haruSaidTextOrMissing`, mirrors CLI `saidTextOrMissing`), and
  `"HH:MM:SS STT UNAVAILABLE (deaf call): <lowercase reason>"` with the CLI's
  default reason `"stt stream open permanently failed"` when the row omits one;
  header KIND SOURCES comment updated.
- `internal/tui/app.go` — status-bar render passes `Text` through to
  `HaruEventLine` (one line).
- `internal/tui/haru_status_test.go` — new `TestHaruEventLinePayloadKinds`
  (said/deaf/default-reason/no-text shapes); `TestHaruLineDartParitySource`
  extended with the two mirror needles `[haru] said: ` /
  `STT UNAVAILABLE (deaf call): `.
- `internal/tui/models/voice_test.go` — new
  `TestVoiceModelPollDeliversPayloadKinds`: poll delivers both kinds as
  `VoiceHaruEventMsg` with Text/Reason intact (non-haru kinds still skipped),
  `ApplyHaruEvent` commits them, non-haru kind still cannot overwrite the row.
- `docs/workflows/haru-leg.md` — "TUI / GUI status surface" paragraph extended
  with the payload-kinds note (parity rule satisfied).

## Dart mirror check

`ui/flutter_ui/lib/services/voice_service.dart` ALREADY carries both kinds
(`haru_said` / `stt_deaf` cases in `voiceEventLine`, lines 641-655) and the
subscription test pins them — **no Dart change needed**; `flutter analyze` on
touched dirs not applicable (zero Dart files touched).

## Verification

- Gate: `go test -count=1 ./internal/tui/` → `ok ... 39.382s` (full package, green).
- `gofmt -l internal/tui/` → clean; `go vet ./internal/tui/...` → clean.
- Pre-commit: all 23 checks PASS (build, vet, mutexio, U1000, gosec, deadcode,
  agents-check, ascii, doc check). Commit `de287d63148989c48e786633d127c581e1f7f722`
  with explicit paths only; siblings' dirty files untouched
  (`config/meept.json5`, `internal/config/schema.go`, `internal/agent/**`, etc.).
- **Red-proof (whitelist revert):** temporarily reverted the whitelist extension
  (seven kinds only) → `TestVoiceModelPollDeliversPayloadKinds` FAILS:
  `poll delivered haru_said=0 stt_deaf=0, want 1/1` — proving the pin is
  non-vacuous and gates both payload kinds at the poll gate. Whitelist restored,
  pins green again. The apply-path half of the same pin is gated by the same
  whitelist (ApplyHaruEvent's early return), asserted in the same test.
- UI text rule: rendered lines keep the CLI's established shapes verbatim
  (`STT UNAVAILABLE (deaf call):` is CLI/Dart-pinned byte-exact text — the reason
  itself is lowercased per the repo rule).

## Not done / notes

- The audit's alternative fix shape (document the TUI exclusion) was rejected —
  the fix restores parity, which the parity rule prefers.
- `voice_eventRow.Words/Ms` remain unread in the TUI haru render (C4 name-only
  kinds carry them empty; haru_said/stt_deaf don't use them either) — unchanged.
- No files outside the owned set were edited.
