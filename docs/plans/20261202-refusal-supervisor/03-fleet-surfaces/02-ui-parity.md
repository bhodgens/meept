# UI Parity (TUI + Flutter Supervisor Status) — Implementation Leaf

> **For the implementing agent:** Make the committed gate tests' T3-T4
> rows pass. Do NOT weaken gate tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** One supervisor status element per UI, fed by the C-RS5
  payload key on `agent.model_escalated` => WS `agent_progress`:
  TUI element (bubblezone-clickable, tableutil-sized) + Flutter widget
  (kIsWeb-guarded shared code). Parity: same payload keys, same
  information, lowercase text.
- **Dependencies:** 02/02 REVIEWED (payload key exists)
- **Estimated Context:** 75K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C (parallel with 01 — disjoint files)

## Goal

When a supervisor escalation fires, both UIs show the same fact:
"supervisor: <category>" on the affected agent's status line, clickable
for detail. Non-supervisor escalations render exactly as today.

## Context

- [internal/agent/verification_escalation.go:37] -
  TopicAgentModelEscalated => WS classification agent_progress
  (internal/comm/AGENTS.md rule: no new topic; surfaces consume events)
- [internal/agent/loop_refusal.go:245] - disclosure suffix: the
  transcript-level signal the UI element complements
- [internal/tui/tableutil] - Size/SetRows: TUI table sizing rule (root AGENTS.md)
- [docs/workflows/tui.md, docs/workflows/flutter_gui.md] - parity
  process + deviation-documentation rule
- [docs/generated/bus-topology.md] - the event map the WS relay
  already carries (verify agent_progress covers the topic before
  adding UI code)

## Verified Anchors

- [internal/agent/loop_refusal.go:213] - publisher payload keys
  (agent_id, from_model, to_model, reason, fix_loops)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
TUI: supervisor status element reading payload["supervisor_category"]
  (string, may be absent) + payload["reason"] — renders
  "supervisor: <category>" ONLY when supervisor_category is present.
Flutter: equivalent widget; shared (non-platform) code kIsWeb-guarded
  per root AGENTS.md.
Contract: NO new WS fields; both UIs read ONLY existing payload keys.
```

### What This Leaf Consumes

- [C-RS5] supervisor_category payload key (02/02)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | TUI: map the escalation event into the status model; render element when supervisor_category present; bubblezone id; tableutil sizing if tabular | Modify: internal/tui/ status files (locate via existing agent_progress consumers) | `go test ./internal/tui/ -run TestSupervisorStatus -count=1` | element absent | gate T3 GREEN | Given payload with key; Then "supervisor: <category>" rendered, zone clickable |
| T2 | TUI: absent key => element absent, all existing status goldens byte-identical | Modify: same | `go test ./internal/tui/ -count=1` (existing suite) | n/a | existing suite GREEN untouched | Given normal escalation; Then zero new render output |
| T3 | Flutter: widget + state mapping from the same payload fixture; kIsWeb guard on any dart:io-adjacent import | Modify: ui/flutter_ui/ shared lib files + test | `cd ui/flutter_ui && flutter test test/supervisor_gate_test.dart` | widget absent | gate T4 GREEN | Given fixture; Then widget shows category text |
| T4 | Parity doc: deviations (if any) documented with reason in docs/workflows/flutter_gui.md or tui.md; feature doc gains the UI section | Modify: docs/workflows/refusal-supervisor.md (+ parity doc if deviation) | `grep -c "supervisor" docs/workflows/refusal-supervisor.md` >= 3 | section absent | doc section present | Given reader; Then both surfaces' behavior documented |

## Self-Verification Checklist

- [ ] Lowercase UI text on both surfaces
- [ ] No new WS topics/fields; payload keys only
- [ ] Non-supervisor renders byte-identical (goldens green)
- [ ] Flutter shared code has no unguarded dart:io

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. gate + existing-suite tails; 3. deviations
   (parity doc updates).

## Review Checklist (For Review Agent)

- [ ] TUI element uses bubblezone (default clickable rule, root AGENTS.md)
- [ ] Element text built from payload keys ONLY (no client-side
      category remapping — the server owns semantics)
- [ ] Flutter widget test uses the same fixture map as the TUI gate test

## Notes

- Locate the existing agent_progress consumer in the TUI first — the
  element joins that code path, not a new subscription.
- If Flutter tooling is unavailable in the execution environment,
  follow the 00T note: author + mark T3 SKIP-environment, record in
  tracking notes; orchestrator validates on a capable host.
