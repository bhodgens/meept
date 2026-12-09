# Voice Agent Visibility + Menubar Roster Parity - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 7 documents (2 gate leaves, 5 implementation leaves)
- **Scope:** (A) voice agents are invisible as voice agents on every surface: the roster lists `companion`/`secretary` but nothing shows their `voice.employee_leg` bindings (leg, tts_voice id, haru). Add additive roster keys + display on TUI, Flutter GUI, menubar. (B) the menubar app lists a different population than TUI/GUI: `AgentsView` uses `GET /api/v1/agents` (employees only) and `ConfigService.getAgentsList` uses `GET /api/v1/config/agents` (registry agents only, no employees). Switch the menubar agent list to `GET /api/v1/agents/roster`.
- **Execution worktree:** check for live sibling sessions first (owner rule 2026-12-03). Sibling evidence at authoring time (2026-12-08): a `pre-push-bench-*` worktree daemon is running, but that is a bench harness, not an editing session. If no sibling session edits this repo, work on branch `plan/voice-agent-visibility` in the primary checkout; otherwise `git worktree add .hermes/worktrees/voice-agent-visibility -b plan/voice-agent-visibility`. All dispatch briefs name the chosen absolute dir as the working directory.

## Goal

Two verified defects, one fix each:

1. **Voice identity gap.** `vc_nicodemus` / `vc_secretary` are TTS voice ids bound to employees via `voice.employee_leg` config rows (`internal/config/schema.go:6632` `EmployeeLeg []EmployeeLegConfig`, block at `:7392`). The unified roster (`agents.roster`, `internal/rpc/roster.go`) carries no voice information, so TUI (`internal/tui/agents_panel.go:910`) and GUI (`ui/flutter_ui/lib/providers/agent_provider.dart:178`) list `companion`/`secretary` as plain employees. Deliverable: roster rows for voice-bound employees carry their leg bindings (C1), rendered on all three surfaces (C2, C3, C4).

2. **Menubar population gap.** `menubar/MeeptMenuBar/Services/APIClient.swift:167` (`listAgents`) calls `/api/v1/agents` (2 employee rows, no registry agents); `menubar/MeeptMenuBar/Services/ConfigService.swift:63` calls `/api/v1/config/agents` (29 registry rows, no employees). Neither sees the unified 31-row roster the TUI/GUI see. Deliverable: the menubar Agents view lists the roster (agents + bots + employees) with a type label, and shows the voice marker for voice-bound rows (C4).

Verified live 2026-12-08: roster = 31 rows (29 `agent` + `secretary`/`companion` as `employee`); REST `/api/v1/agents/roster` answers 200 on the running daemon.

## Architecture

The roster extension follows the frozen M11 additive pattern (`internal/rpc/roster.go:55-64`): new keys are zero-omitted, so a fleet without voice config marshals byte-identically to today's rows. Data source is the resolved daemon config (`c.Config.Voice.EmployeeLeg`), matched by employee id — never the constitution (routing config lives in `[voice]` by design, see the schema comment at `:7387`). Registry-agent and bot rows never carry the key.

Display is conditional on every surface, mirroring the TUI's `showExec` precedent (`agents_panel.go:747`): the column/badge appears only when at least one row carries voice data, so legacy pins and empty fleets stay unchanged.

The menubar keeps its detail fetch on `/api/v1/agents/{id}` (constitution rendering needs it); only the LIST switches to the roster endpoint.

## Interface Contracts

### C1: roster voice keys (additive, zero-omitted)

```go
// internal/rpc/roster.go, added to RosterEntry:
VoiceLegs []RosterVoiceLeg `json:"voice_legs,omitempty"`

// new exported type, same package:
type RosterVoiceLeg struct {
    Leg      string `json:"leg"`                  // "local" | "phone" | "signal" | "link"
    TTSVoice string `json:"tts_voice,omitempty"`  // voice id, e.g. "vc_nicodemus"
    Haru     *bool  `json:"haru,omitempty"`       // tri-state passthrough; nil = inherit
}
```

Wire shape on an employee row (source: `voice.employee_leg` rows in
`~/.meept/meept.json5`, live example):

```json
{"id":"companion","type":"employee", "...":"...",
 "voice_legs":[{"leg":"local","tts_voice":"vc_nicodemus","haru":true}]}
```

Rules:
- Employee rows ONLY (agents/bots never carry the key; the field list is
  built once per roster invocation from config, keyed by employee id).
- Empty/absent for unbound employees: `omitempty` on the slice means a
  voice-less fleet's rows stay byte-identical (M11 contract).
- Multiple rows for the same employee (one per leg) all appear, in config
  order.
- No persona name: the roster carries the voice id (`vc_nicodemus`), not
  "Nicodemus" — persona text lives in constitution charter prose and is not
  reliably extractable. Ruling pinned; do not "improve" it.

// Owner: 01-daemon-roster-keys.md; Consumers: 02, 03, 04, 05, gate leaves

### C2: TUI voice column (conditional)

```
AgentSummary (internal/tui/agents_panel.go:139) gains:
    VoiceLegs []rpc.RosterVoiceLeg  // or a local twin struct
    (json tag voice_legs)
showVoice() bool: true when ANY cached row has len(VoiceLegs) > 0
    — mirrors showExec (agents_panel.go:747); column refit follows the
    exec-column resize pattern (updateAgentsTable refits on shape flip).
Column title: "voice", placed between "type" and "active".
Cell render (frozen): per leg `tts_voice·leg` when tts_voice non-empty,
    else bare `leg`; legs joined by ","; haru=true appends "+haru" to
    that leg's token. Example: `vc_nicodemus·local+haru, vc_secretary·phone`.
    Truncate to the fitted column width (existing `truncate` helper).
    When showVoice is false the column is ABSENT entirely — never an
    "n/a" fill.
Detail view: when the selected agent has voice legs, add a lowercase line
    using the SAME frozen token format as the column, prefixed `voice: `
    (e.g. `voice: vc_nicodemus·local+haru`).
```

// Owner: 02-tui-voice-column.md; Consumers: 05, e2e pins

### C3: GUI voice badge

```
Agent model (ui/flutter_ui/lib/models/api_models.dart, freezed) gains:
    @JsonKey(name: 'voice_legs') const List<VoiceLeg> voiceLegs,
new freezed model:
    class VoiceLeg { leg, ttsVoice ('tts_voice'), haru }  // defaults: '', '', null
    Agent.voiceLegs defaults to const [] (absent key -> empty list).
Card render (agents_tab.dart _buildAgentCard): a trailing Icons.mic
    badge + tooltip using the SHARED C2 token format
    'voice: <tts_voice>·<leg> (+haru)' (multi-leg: ', ' joined) when
    agent.voiceLegs.isNotEmpty; the C1 roster line gains
    'voice: <tts_voice>·<leg>' segments in the same text style as the
    existing 'type: employee' line. Absent voice data -> zero visual
    change (parity with the conditional TUI column).
Regenerate freezed/json_serializable output (run build_runner) — the
.generated files land in the SAME leaf, never a separate commit.
```

// Owner: 03-gui-voice-badge.md; Consumers: 05

### C4: menubar roster switch

```
APIClient.listAgents(): GET /api/v1/agents/roster (was /api/v1/agents).
New wire decode (Models/Agent.swift): RosterWire struct mirroring the C1
    + M11 keys — ALL fields optional (forward-compat Codable, the
    EmployeeWire pattern at Models/Agent.swift:27):
    id, name, type, status, role, description, enabled, active_count,
    daily_cost_cents, drift_score, findings_count, executor_agent,
    voice_legs [{leg, tts_voice, haru}].
Employee init(from: RosterWire): name ?? id; role = type-derived prefix
    ("agent" -> role field, "employee" -> role, "bot" -> 'bot'); tier
    stays 'unknown' on roster rows (no constitution on the wire — the
    DETAIL fetch (/api/v1/agents/{id}) still fills tier/charter for
    employees); status maps through the existing vocabulary.
AgentsView card: show the type label lowercase + a speaker SF Symbol
    ('speaker.wave.2.fill') when voice_legs non-empty, accessibilityLabel
    using the SHARED C2 token format 'voice: <tts_voice>·<leg>'.
ConfigService.getAgentsList stays on /api/v1/config/agents (it powers the
    config editor, not the agent population view) — documented in the
    leaf, do not switch it.
```

// Owner: 04-menubar-roster-switch.md; Consumers: 05

### C5: docs + parity claims

```
- make docs-generate after the Go exported surface changes (RosterVoiceLeg
  is exported; docs-check is a hard CI gate).
- docs/reference/http-api-complete.md: roster row key table gains
  voice_legs; /api/v1/agents note that menubar now uses roster.
- ui/flutter_ui/lib/features/agents/agents_tab.dart:26 header comment:
  the "Both surfaces query the same REST API" claim becomes TRUE once 04
  lands; update the sentence to name /api/v1/agents/roster for the list
  and /api/v1/agents/{id} for menubar detail.
- docs/workflows/tui.md + flutter_gui.md: one line each on the voice
  column/badge being conditional (absent when no employee_leg rows).
```

// Owner: 05-docs-parity-sweep.md

## Child Document Index

| # | Document | Type | Depends on | Est. context |
|---|----------|------|-----------|--------------|
| 00T-go | `00T-go-gate-tests.md` | gate leaf | none (RED) | 45K |
| 00T-dart | `00T-dart-gate-tests.md` | gate leaf | none (RED) | 40K |
| 01-daemon | `01-daemon-roster-keys.md` | leaf | 00T-go | 60K |
| 02-tui | `02-tui-voice-column.md` | leaf | 00T-go, C1 | 55K |
| 03-gui | `03-gui-voice-badge.md` | leaf | 00T-dart, C1 | 55K |
| 04-menubar | `04-menubar-roster-switch.md` | leaf | C1, C4 | 50K |
| 05-docs | `05-docs-parity-sweep.md` | leaf | 01-04 | 35K |

Dependency graph (acyclic):

```
00T-go ──► 01-daemon ──► (live wire) ──► 02-tui ─┐
00T-dart ──► 03-gui  ───────────────────────────┤─► 05-docs
C4 (pinned here) ──► 04-menubar ────────────────┘
```

02/03/04 are contract-dependent on C1 only, not code-dependent — the
frozen wire shape lets them run in parallel with 01. 05 is strictly last.

## Dispatch Protocol

### Phase 0: Test Gate (before ANY implementation dispatch)

1. Dispatch `00T-go-gate-tests.md` and `00T-dart-gate-tests.md` in
   parallel (file-disjoint: Go tree vs `ui/flutter_ui/`). Brief: "Write
   tests ONLY, no implementation. Tests must fail RED for
   missing-implementation reasons. Do NOT commit."
2. Control agent (orchestrator, main model, IN-SESSION) validates both
   against C1-C4 and the Coverage Matrix below. On any delta, update the
   LESSER artifact (plan or test) to reflect the GREATER.
3. When every row is VALIDATED: commit the gate tests, mark
   TESTS_VALIDATED.

### Phase 1: Dispatch Concurrency Group A (parallel, file-disjoint)

Dispatch 01-daemon, 02-tui, 03-gui, 04-menubar in ONE batch (4 tasks):
- 01 owns `internal/rpc/roster*.go` + `internal/daemon/roster_rpc*.go`.
- 02 owns `internal/tui/agents_panel*.go` only (NOT the gate test files —
  make the gate's tests pass; editing them needs a dated delta comment).
- 03 owns `ui/flutter_ui/lib/models/api_models*.{dart,...}` +
  `features/agents/agents_tab.dart` + its own widget test file.
- 04 owns `menubar/MeeptMenuBar/**` only.
File-ownership check first: `git status` in the worktree — if a sibling
session holds any owned file staged, serialize that leaf (order: 01 -> 02
-> 03 -> 04), do not disturb it.

### Phase 2: Review and Commit Each Child

Per leaf on return: orchestrator reads the diff in-session, verifies the
C1 wire shape byte-for-byte against the contract, runs the leaf's verify
commands, then `git add <exact files>` + commit `feat(scope): ...`. On
gaps: re-dispatch with specific feedback (max 3 iterations; reset status
to IN_PROGRESS on re-dispatch).

### Phase 3: Integration Review

Gate set on the merged tree (see Integration Test Plan). Then 05-docs.
Then merge protocol per repo rules (pre-push gates vet the WORKING TREE;
poll `go vet ./...` + `go vet -tags e2e ./e2e/...` clean twice before the
push; run the push as a tracked background process).

## Review Checklist

- [ ] C1 shape byte-identical: `voice_legs` omitted entirely when empty
      (round-trip a zero-value RosterEntry and diff against the nine-key
      + M11 baseline).
- [ ] No persona-name extraction anywhere in the diff (charter parsing is
      out of scope, C1 ruling).
- [ ] TUI column absent (not "n/a"-filled) for voice-less fleets —
      existing tui-flows width pins untouched.
- [ ] GUI: `.freezed.dart` / `.g.dart` regenerated, not hand-edited.
- [ ] Menubar: detail view still uses `/api/v1/agents/{id}`; only the
      list moved.
- [ ] `ConfigService.getAgentsList` untouched (config-editor lane).
- [ ] Docs regenerated (`make docs-check` green) and the
      agents_tab.dart:26 comment corrected in 05.
- [ ] No debug artifacts, no TODOs; gofmt + dart format clean.
- [ ] Unwired = not COMPLETE: every new field has a rendering caller on
      each surface it is added to (pitfall-49).

## Coding Conventions

- Go: match `internal/rpc/roster.go` house style — heavy doc comments
  citing the plan/bughunt provenance; `omitempty` additive keys;
  `omitzero` only for time.Time. Tests table-driven, in the same package.
- GDScript: n/a. Dart: freezed models only for data classes; run
  `dart format`. Swift: existing optional-Codable pattern
  (`EmployeeWire`), lowercase UI strings per repo rule.
- Every user-visible string on TUI/GUI is lowercase (CLAUDE.md UI
  convention).

## Requirement Traceability

| Req | Requirement | Leaf(s) |
|-----|-------------|---------|
| R1 | Voice-bound employees visibly marked on the TUI agents tab | 00T-go, 01, 02 |
| R2 | Voice-bound employees visibly marked on the Flutter GUI agents tab | 00T-dart, 01, 03 |
| R3 | Voice-bound employees visibly marked in the menubar agents list | 04 |
| R4 | Menubar lists the same population as TUI/GUI (roster) | 04 |
| R5 | Voice-less fleets render byte-identically on all surfaces | 00T-go, 01, 02, 03, 04 |
| R6 | Docs + generated references reflect the new keys | 05 |

## Completion Tracking Table

| Doc | Status | Notes |
|-----|--------|-------|
| 00T-go | TESTS_VALIDATED | returned 2026-12-08, RED verified in-session; uncommitted (pre-commit hook compiles test pkgs — pitfall-22a: gates commit WITH their impl leaf: rpc/daemon set rides 01, tui set rides 02) |
| 00T-dart | TESTS_VALIDATED | returned 2026-12-08, RED verified (VoiceLeg missing-symbol); committed WITH 03 |
| 01-daemon | COMPLETE | commit 66dc6d3e4 (gate rpc/daemon riding along); 2 delta-commented fixture repairs verified legit |
| 02-tui | COMPLETE | commit 40a0ee5ed; full internal/tui suite green; goldens untouched |
| 03-gui | COMPLETE | commit 5b21ece6c; 15/15 re-verified post dart-format; analyze new 0 |
| 04-menubar | COMPLETE | commit 9e7101bd5; SPM build clean; decode proof on 3 fixtures |
| 05-docs | COMPLETE | commit 14dcd3bbc; docs-check green (regeneration carried +72 pre-existing editguard lines from 649a9efa0 — on-branch drift, noted in commit msg) |

Integration gates (2026-12-08, worktree): go vet ./... + vet -tags e2e
clean; go test -p 2 rpc/daemon/tui/employee/comm-http all ok; e2e
tui-flows green (one flake of TestRestoreMarksInterruptedWorkOnResume in
the first full run, green on x2 re-runs + main repro -> issue #245);
flutter full suite 950/950; make menubar clean; make lint red ONLY on
pre-existing gosec G202 (store_sqlite.go:959, repros on main -> issue
#244). Live proof (scratch daemon, copied stores + pinned employee_leg
config): agents.roster returns type=employee rows carrying
`"voice_legs":[{"leg":"local","tts_voice":"vc_nicodemus","haru":true}]`
(companion) and `[{"leg":"phone","tts_voice":"vc_secretary"}]`
(secretary); unbound agents carry no key. Scratch home /tmp/
vav-scratch-home left on disk for owner inspection.
PENDING: merge to main (owner go — sibling session holds a staged
editguard set in the primary checkout, no file overlap with this tree).

Discovered-issue filings (standing rule): #243 (roster per-employee COUNT x
menubar 5s poll). Leaf-02 mid-rune truncation edge was mitigated in-commit
(min column width 13) — no issue needed.

## Execution Budgets

| Leaf | Wall (p50) | Tool calls | Thinking | Gate exceptions |
|------|-----------|------------|----------|-----------------|
| 00T-go | 20m | 60 | full (test design) | none |
| 00T-dart | 20m | 60 | full | none |
| 01-daemon | 25m | 80 | full | none |
| 02-tui | 25m | 80 | low (wiring to pinned C2) | none |
| 03-gui | 25m | 90 | low (wiring to pinned C3) | `dart run build_runner build` ~5m declared sweep |
| 04-menubar | 25m | 70 | full (decode-shape judgment) | `make menubar` build ~5m |
| 05-docs | 20m | 50 | low | `make docs-generate` ~3m |

Dispatch policy: children run under the no-progress stall watchdog, not a
wall-clock cap; steer at ~1.5x wall, audit at 2x tool calls, re-dispatch a
subset past 2x. Wave width: fill the concurrency cap — group A is 4 leaves
in one call.

## Integration Test Plan

After all impl leaves commit, on the merged tree:

1. `go test ./internal/rpc/ ./internal/daemon/ ./internal/tui/ -p 2`
2. `go test ./...` scoped to touched packages (repo gate; full sweep only
   if time allows — pre-push runs it anyway)
3. `cd ui/flutter_ui && flutter analyze && flutter test`
4. `make menubar` (SPM build) — zero new warnings
5. `make lint` and `make docs-check`
6. Scratch-daemon live proof (the acceptance the owner grades by PLAYING):
   start the built daemon against `~/.meept`, run `./bin/meept agents
   list`, then open the TUI agents tab and the GUI agents tab:
   companion/secretary rows must show the voice marker
   (`vc_nicodemus`/`vc_secretary`); the menubar must list 31 rows.
   Record the outputs in the leaf-completion notes.

## Test Gate

Coverage matrix (feature -> unit gate -> integration proof):

| Feature | Gate test | Surface proof | Status |
|---------|-----------|---------------|--------|
| C1 keys present for bound employees | 00T-go T1-T3 (rpc marshal + daemon closure) | scratch daemon roster call | PENDING |
| C1 absent-key byte-identity (R5) | 00T-go T4 | roster diff vs live capture | PENDING |
| TUI conditional column (R1, R5) | 00T-go T5 (render test) | tab screenshot-less golden | PENDING |
| GUI model + badge (R2) | 00T-dart widget tests | widget test render | PENDING |
| Menubar roster decode (R3, R4) | 04 embeds a decode unit test (no Swift test runner in repo — declared deviation) | `make menubar` + live check | N/A unit, PENDING |

Gate leaves cover BOTH languages' testable halves; the Swift leaf carries
its own decode test because the repo has no Swift test target (verified:
`menubar/` builds via SPM/xcodebuild only). This is a documented
deviation, not an omission.

## Frozen Documents

- `internal/rpc/roster.go` C1/M11 key history comments — additive only.
- `internal/tui/testdata/gui_inventory.json` — keys manifest; untouched
  (no new key bindings in this tree).

## Open Questions

- Q1: Should the TUI/GUI also surface the voice PERSONA (charter-derived
      "Nicodemus")? Ruled out for this tree (C1: no persona extraction —
      charter prose is unreliable to parse). Revisit only if the owner
      wants persona identity.
- Q2: Does the menubar 5s poll's per-employee COUNT cost matter at fleet
      scale (04 Notes)? File as an issue with evidence if observed.

## Notes

- Post-merge ops (NOT a leaf): rebuild the stale GUI binary
  (`ui/flutter_ui/build/.../Debug` is from Jul 8, pre-roster — cause of
  the "no employees in GUI" report if that build was launched) and
  reinstall (`make install` or `make build-gui-dist`), rebuild/reinstall
  the menubar (`make menubar-install-app-bundle`). The owner runs these
  after the merge; list them in the closeout report.
- The GUI voice page (`features/voice/voice_page.dart`) already lists
  employees via `/api/v1/agents` and needs no change — verified.
- Live daemon at authoring time is a Dec 6 build; the tree's code is
  HEAD `a0d0050bd` (Dec 7) + this plan. Re-verify anchors before
  dispatch (line refs drift).
