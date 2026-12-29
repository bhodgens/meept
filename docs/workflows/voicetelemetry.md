# Voice telemetry rendering

**Status**: Implemented
**Date**: 2026-12-29 (delta audit D-7,
`.hermes/audits/2026-12-28-delta-D-flutter-tui.md`)

`internal/voicetelemetry` renders ONE `voice.local.events` ring row as the
operator telemetry line — `HH:MM:SS <lowercase body>` — for every Go
surface. It exists so the CLI feed and the TUI status bar cannot drift:
the function body *is* the CLI's `voiceEventRender`, moved out of
`cmd/meept/voice.go` (which now delegates), plus the TUI's new dispatcher.

## Overview

The ring (`internal/voice/events.go`) carries many kinds per call: the
heard/said/turn-timing lines, the link turn-taking lines (floor release,
park flush, backchannel soften/drop, margin re-arm), the haru and omni
leg-degrade kinds, the echo-drop marker and `call_ended`. Three surfaces
render it: the CLI feed, the GUI voice page, and the TUI status bar.

## Problem

Before delta audit D-7 the audit found the TUI dropped **every**
non-haru kind (`internal/tui/models/voice.go`, the `isHaruVoiceEventKind`
filter in `PollHaruEvents`), while the GUI listed every kind and the CLI
printed every kind. A TUI operator on a live call saw nothing of the
conversation telemetry — no `heard`, no `said`, no `replied`, no degrade
marker — and the parity manifest
(`internal/tui/testdata/gui_inventory.json`) recorded the gap nowhere.
A second, latent problem: two full copies of the renderer (CLI and TUI)
would have to be kept byte-identical by hand.

## Behavior

- `voicetelemetry.Line(Row)` is the single implementation: a pure,
  state-free switch on `kind` producing the line body. Unknown kinds
  render the raw kind name (a future daemon-side kind never disappears
  silently).
- `models.VoiceSessionModel.PollHaruEvents` delivers a
  `VoiceHaruEventMsg` for **every** well-formed ring row, carrying
  `kind/at/text/words/ms/reason/source`.
- `ApplyHaruEvent` commits the last row of any kind; the haru leg column
  in `StatusLine()` still flips only on a real `haru_leg_attached` row.
- `internal/tui/voice_feed.go` dispatches by family: omni kinds →
  `OmniEventLine`, haru kinds → `HaruEventLine` (both keep their
  byte-exact Dart parity pins), everything else →
  `voicetelemetry.Line`. The status-bar chip is clipped to 72 cells
  (`voiceTelemetryChipCells`) because status chips are never truncated
  downstream.

### Key Components

| Path | Responsibility |
|---|---|
| `internal/voicetelemetry/line.go` | The renderer + `ClockStamp` / `SaidTextOrMissing` / `LowerReasonOr` helpers |
| `internal/tui/voice_feed.go` | Family dispatch (`VoiceTelemetryLine`, `IsHaruStatusKind`) + the status-bar chip clip |
| `internal/tui/models/voice.go` | Poll chain that delivers every ring kind; last-row model state |
| `cmd/meept/voice.go` | `voiceEventRender` / `clockStamp` / `saidTextOrMissing` delegates |
| `ui/flutter_ui/lib/services/voice_service.dart` | The Dart mirror (`voiceEventLine`) — same strings, same kinds |

### Configuration

None: the renderer is selected by the ring row's kind. No config knob,
no env var, no feature flag.

### Observability

The renderer is the observable surface (it is what an operator reads).
Parity is enforced by tests, not by logging:

- `internal/tui/voice_feed_test.go` —
  `TestAppRendersNonHaruTelemetryKinds` drives the real poll chain
  through `App.Update` and asserts the turn line in the status bar;
  `TestVoiceTelemetryLineMatchesFamilyRenderers` pins the family
  renderers to the shared strings;
  `TestParityVoiceTelemetryDocumented` requires the manifest entry.
- `internal/tui/models/voice_test.go` —
  `TestVoiceModelPollDeliversEveryRingKind`.
- `cmd/meept/voice_events_test.go`, `voice_local_record_test.go` — the
  original string tables (they now exercise the shared implementation
  through the delegate).
- `internal/tui/omni_status_test.go` — greps the shared file for the
  omni strings (tri-surface parity with the Dart mirror).

## Edge Cases

- **Empty kind**: rejected by `ApplyHaruEvent` (nothing to render).
- **Old daemon / truncated row**: `SaidTextOrMissing` keeps the honest
  `(no text)` marker so a said line never renders bare; a short
  unparseable stamp passes through unchanged.
- **Long rows**: the status bar clips the chip to 72 cells with an
  ellipsis; the parity line itself is unclipped (the GUI lists it in
  full).
- **Family drift**: if a haru/omni line changes, both the family
  renderer and `voicetelemetry.Line` must change together or
  `TestVoiceTelemetryLineMatchesFamilyRenderers` fails.
- **No scrollback**: the TUI keeps ONE slot (the last row). The GUI's
  scrolling feed is the record of the whole call; the shape delta is
  documented in `gui_inventory.json` under `status:voice telemetry`.
