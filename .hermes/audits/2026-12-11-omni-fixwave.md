# Omni-leg fix wave 2026-12-10/11 (call-out enablement) — disposition

Trigger: create a "call-out" employee (secretary copy) on the local
install using qwen3.8-omni-flash-realtime; the debugging surfaced two
production bugs in the omni leg, both fixed, pinned, and shipped to
main. Installed config (user overlay ~/.meept/*) is NOT repo content.

## Landed commits (main)

| Item | Commit | Verdict |
|---|---|---|
| ResolveOmni ignored the employee_leg omni_voice row (row read cfg.OmniVoice only) — row-configured clone ids never reached the keys line, legs spoke the adapter vendor default "Tina" | f7db594d0 | FIX-APPLIED: row > global per schema.go:7488; pin TestOmniVoiceRowOverridesGlobal in a NEW untagged file (the old gate file's omni_director_pending tag is unreachable by any make target — pin-in-tag trap documented); red-proof executed (pre-fix shape FAILS). |
| Hosted omni output lane never resampled: adapter emits 24 kHz (qwen + gemini frozen rates), .out socket negotiated 16 kHz — every hosted answer played 1.5x slow / low pitch | f25a46ed6 | FIX-APPLIED: omniOutReader builds one Resampler seam per segment stream by the session's NegotiatedOutputRate() vs p.sampleRt; no-seam/failed-build -> passthrough + ONE WARN per stream; retention tee moved post-hop so <ccid>.raw keeps its documented 16k shape. Pins: TestOmniHostedLaneResamplesVendorRate (RED pre-fix, executed) + TestOmniHostedLanePassthroughWithoutResampler. Full voicechild suite green (92s). |
| gofmt drift from the red-proof restore cycle | 3fccf21f9 | FIX-APPLIED. |

## Live end-to-end proofs (installed binaries built from f25a46ed6)

- Voice enrollment: qwen-voice-enrollment POST on the workspace endpoint
  (sk-ws key) -> voice qwen-omni-vc-caimlas-voice-20261211135444588-0f46
  bound to target_model qwen3.8-omni-flash-realtime, reference = the
  local qwen3-TTS clone wav (vc_secretary.wav, byte-identical to
  vc_ce7d47c6.wav).
- Demo recordings: /Volumes/tmp/qwen-omni-caimlas.wav (PWA direct, 4.0s),
  /Volumes/tmp/callout-fixed.wav (meept voice local post-fix, 3.84s
  @16k, pitch ~110 Hz — pre-fix tee held raw 24k bytes = 1.5x stretch).
- Post-fix call log: omni turn round-trip ~1.5-1.7s, no paraphrase WARNs
  (omni_inject_mode=verbatim set on the leg row for the C-O5 hybrid —
  the qwen adapter has no hosted text-turn, Q-O2 gap: default paraphrase
  dropped ALL daemon-side speech; that config discovery motivated the
  row-voice bug report).

## Enrolled-voice config recap (user overlay, for reinstall)

- ~/.meept/models.json5: "qwen" provider row (row id MUST be "qwen" =
  adapter registry key), baseURL wss://ap-southeast-1.maas.qwencloudapi.com/
  api-ws/v1/realtime?model=qwen3.8-omni-flash-realtime, apiKey
  ${QWEN_REALTIME_KEY}.
- ~/.meept/meept.json5: voice.employee_leg row call-out {omni_provider
  qwen, omni_model ..., omni_voice qwen-omni-vc-caimlas-..., omni_inject_mode
  verbatim}; secrets.sources.qwen_api_key {env QWEN_REALTIME_KEY}.
- ~/.meept/employee-defs/call-out.json5 (definition file).

## Carried to next wave

- Gemini leg shares the frozen 24k output rate; the new pin covers the
  seam generically, but no live gemini-hosted call was recorded post-fix
  (harness pins both vendors via the same seam).
- docs/agents/voice-invariants.md update: a sibling session (plan/
  omni-fixwave, HEAD f25a46ed6) holds live WIP on the voice-omni-leg
  orchestrator docs + new pin tests (internal/tui/omni_status.go,
  *_pin_test.go, 2026-12-11-omni-leg-audit.md) — THEIRS to commit;
  this wave left every one of those files untouched.
- omni_router auto currently fail-opens to native on classifier error
  (observed live 22:57); fine posture, but unmeasured against real
  classifier load — note for the next voice wave.
