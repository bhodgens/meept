# Leaf 02-02 — Full-width composer with mode chips

## DISPATCH INSTRUCTION

Implementer: make the message entry area span the entire centre pane (R1) and
surface the hidden modes as visible toggles. Do NOT commit. Do NOT run
`git add`.

## Meta

- Parent: `orchestrator.md` (branch 02)
- Scope: `ui/flutter_ui/lib/features/chat/chat_input.dart`.
- Dependencies: root test gate validated.
- Estimated context: 45K.

## Goal

Make the composer span the whole centre pane and surface the hidden modes as real toggles.

**Budget:** 25 min wall | 80 tool calls | thinking tier: full

## Tasks

### 1. Width

The composer currently sits inside the same constrained column as the message
list. Remove that constraint: the composer row is a direct child of the pane with
`width: double.infinity`, 16px horizontal padding, and no `maxWidth`. The
message list keeps its own 84% column (leaf 02-03).

### 2. Mode chips

Above the input row, add a wrap of four toggle chips, each reflecting real
provider state:

| chip | source | on tap |
|---|---|---|
| `steer mode` | `chatProvider(sid).isAgentProcessing` + steer armed state | `toggleSteerMode()` |
| `verbose` | `verbosityProvider` | `cycle()` |
| `tts` | `ttsProvider` | `toggleTts()` |
| `share context` | existing share-context provider if present; otherwise omit the chip and report it |

Each chip: 26px tall, radius 99, `outlined` when off, `primary` border and 10%
`primary` fill when on, `Semantics(toggled: on)`. Use `secondary` for the
active-positive state instead of `primary` for `tts` on, so green marks "on"
(R3).

### 3. Send button

44x44, `primary` background, radius 4, arrow glyph. Focus ring on keyboard focus.
Enter sends, shift+enter newlines (unchanged).

### 4. Keybind hints

Below the row, a single line of 11px monospace hints: `enter send`,
`shift+enter newline`, `cmd+\ context panel`, `esc stop turn`. The line must not
wrap at 1100px; drop the last hint instead of wrapping.

## Interface Contract

`ChatInput` keeps `ChatInput({required String sessionId})`. Exposes no new widget.

## Self-Verification Checklist

- [ ] `TestComposerSpansCentrePane` and `TestSendButtonSize` pass.
- [ ] All four chips (or three plus a reported omission) toggle real provider
      state, verified by reading the provider after the tap in a widget test.
- [ ] Slash autocomplete still works (send `/` and confirm the menu opens).
- [ ] No `info` role, no hex literal.

## Review Checklist

- [ ] Composer width equals pane width within 1 logical pixel at 1440 and 1100.
- [ ] Mode chips reflect state on first build, not only after a tap.
- [ ] Nothing regressed in the slash-command path.

## Do NOT commit
