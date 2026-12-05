# Context-Engineering: status (2026-12-04, post gap-tree)

All branches 01-07 LANDED. F6 gap tree (docs/plans/20261204-f6-wireloss-gap)
COMPLETE: full context-eng e2e suite green (27/27), unit pins green.

## F6 resolution record

The F6 "wire loss" was a test-evidence bug, not a transport bug: the
suite's mustJSON helper used json.Marshal, whose default HTML escaping
turned `<<<masked:` into `\u003c...` so the gate's strings.Contains
needles could never match. The provider chain (loop -> firewall ->
ProviderManager -> client serialization) is a verbatim passthrough; the
placeholder bytes were on the wire the whole time. Fix: SetEscapeHTML(false)
in e2e/suites/context-engineering/suite_test.go.

Follow-up fixes landed in the same tree (integration-gate blockers):
- R1: ToolDigestConfig + SpillService threaded through
  AgentRegistry.createLoop/RegistryConfig (digest-at-entry hook was
  template-loop-only; task-scoped loops ran inert).
- R2: AKV strict-400 outcome-B retry mirrored into the streaming path
  (ChatWithDeltaCallback/ChatWithProgress), and RecordAliasFailure no
  longer counts 400/413/422 request faults toward alias endpoint-blocking
  (C5 contract conformance).
- TestAKVProbeFallback fixture repaired to real strict-server semantics
  (400 only on requests carrying the AKV fields) and its assertion
  regrouped by prompt_cache_key session scope (the task lane runs each
  step under an ephemeral conversation id; the pinned cache key is
  (host, session), so per-step re-probes are correct behavior).

## Discovered issues filed

- #236: legacy lane re-sources windowed messages with original bytes each
  iteration (masked spans do not persist across iterations).
- #237: ambient classifier harness noise (no JSON array + step-not-found).
