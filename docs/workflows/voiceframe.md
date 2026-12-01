# Voiceframe

## Overview

`internal/voiceframe` is the shared, stdlib-only definition layer for the voice
sidecar wire: the codec constants and the frame struct that both the daemon
(`internal/voice`) and the sidecar child (`internal/voicechild`) use.

## Problem

The daemon and the child run in separate processes and must agree byte for byte
on the C1 text frames and on audio chunk sizes. A shared package keeps one
definition instead of two copies that drift.

## Behavior

- Codec helpers derive the 20 ms chunk size for the negotiated wire codec
  (L16 at 16 kHz, PCMU at 8 kHz). The child always emits L16 at 16 kHz chunks
  regardless of the wire codec; the wire codec selects only the transcode
  direction.
- `Frame` carries the C1 frame keys. It deliberately has no key or secret
  fields: the keys line is sent raw through the text server so the child can
  decode it without the frame struct ever holding credentials.
- `PrewarmCallIDPrefix` (`"prewarm:"`) is the reserved call id prefix for a
  render-only connection. A `clip_render` whose call id carries the prefix
  renders a clip into the store with no live call pipeline. It is defined here
  so the daemon and the child share one literal; `internal/voice` and
  `internal/voicechild` each alias it rather than copying the string.

## Configuration

None. This package has no configuration surface and reads no files.

## Edge Cases

- The package must stay stdlib-only: it is imported by both processes and by
  the frame tests, so any dependency here becomes a dependency of the child.
- A prewarm call id never registers in the call registry, takes no employee
  slot, and touches no effects or audit records.
- Do not move the prefix constant into either side: two literals would drift
  and a render would silently stop matching.
