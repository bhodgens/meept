# Menubar Roster Switch - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. No
> gate test file exists for Swift (the repo has no Swift test target —
> declared deviation in the master's Test Gate table); this leaf ships
> its own decode unit test IF an SPM test target already exists, else a
> compile-time-proof fixture (see T4). Do NOT commit. Do NOT run
> `git add`. Report results; the orchestrator commits.

## Meta

- **Role:** Leaf
- **Parent:** `plans/voice-agent-visibility/master.md`
- **Scope:** The macOS menubar agents list switches from
  `GET /api/v1/agents` (employees only) to `GET /api/v1/agents/roster`
  (unified population, C4), plus a voice marker per row (C1 keys).
- **Dependencies:** C1 + C4 (pinned shapes; no code wait on 01)
- **Estimated context:** 50K
- **Budget:** wall 25m | tool calls 70 | thinking full
- **Budget exceptions:** `make menubar` SPM build (~5m, declared sweep).

## Goal

The menubar shows the same 31-row population as TUI/GUI (29 agents +
bots + employees), labels each row's type, and marks voice-bound rows —
closing the "no voice agents/employees are listed" report on this
surface.

## Context

- List fetch: `menubar/MeeptMenuBar/Services/APIClient.swift:167`
  `listAgents()` -> `/api/v1/agents`, decodes `EmployeeListResponse`
  (`Models/Agent.swift:20`) of `EmployeeWire` (:27), mapped via
  `Employee(from:)` (:87).
- View: `menubar/MeeptMenuBar/Views/AgentsView.swift` — list at :63,
  card rows render name/role/tier/status/health; view model refresh
  :375-390 (5s poll).
- Detail path: keep `agents/{id}` fetches as-is (pause/resume/trigger
  endpoints take the same ids — roster ids ARE the employee ids).
- ConfigService.getAgentsList (`ConfigService.swift:63`,
  /api/v1/config/agents): UNTOUCHED — config-editor lane (C4 ruling).

## Verified Anchors

- `APIClient.swift:164-175`, `Models/Agent.swift:20-110`,
  `AgentsView.swift:42-70` (empty/error/list branches)
Re-verify before editing.

## Interface Contracts (From Parent)

C4 verbatim: list moves to `/api/v1/agents/roster`; new `RosterWire`
decode (all-optional Codable, mirrors `EmployeeWire` style):

```swift
struct RosterListResponse: Codable { let agents: [RosterWire] }
struct RosterWire: Codable {
    let id: String
    let name: String?
    let type: String?        // "agent" | "bot" | "employee"
    let status: String?      // running | paused | error | stopped | quota_wait
    let role: String?
    let description: String?
    let enabled: Bool?
    let activeCount: Int?    // CodingKeys: active_count
    let dailyCostCents: Int? // daily_cost_cents
    let driftScore: Double?  // drift_score
    let findingsCount: Int?  // findings_count
    let executorAgent: String? // executor_agent
    let voiceLegs: [RosterVoiceLegWire]? // voice_legs
}
struct RosterVoiceLegWire: Codable {
    let leg: String?
    let ttsVoice: String?    // tts_voice
    let haru: Bool?
}
```

Employee model mapping (roster -> existing `Employee` card model, keep
the struct, add fields only if needed):
- `name = wire.name ?? wire.id`
- `role = wire.role ?? wire.description ?? wire.type ?? ""`
- `status = wire.status ?? (wire.enabled == false ? "paused" : "running")`
- `tier = "unknown"` on roster rows (no constitution on the wire; the
  detail fetch fills tier for employees — verify AgentsView detail
  still calls the per-id endpoint and merge there if the card showed
  tier from the list model).
- `health = "unknown"` (roster has no goal health; detail view keeps
  its own goals fetch).
- `driftScore / dailyCostCents / findingsCount` ride the M11 keys.
- NEW on Employee: `voiceLegs: [RosterVoiceLegWire]` (default []) +
  `kind: String` (type).

Card render: type label lowercase text + `speaker.wave.2.fill` SF
Symbol when voiceLegs non-empty, accessibilityLabel
`voice: <tts_voice>·<leg>` (shared C2 token format; 'unknown voice'
when tts_voice empty).

### What This Leaf Exposes

- Menubar list population + voice marker (consumers: 05 docs).

### What This Leaf Consumes

- Roster wire keys (C1 + M11 — read from the LIVE daemon response while
  authoring the decoder: `curl -k -H "Authorization: Bearer $(cat
  ~/.meept/dev_key)" https://127.0.0.1:8081/api/v1/agents/roster`).

## Tasks

### T1: decode

1. Add the wire structs to `Models/Agent.swift` (explicit CodingKeys
   where snake_case differs).
2. `APIClient.listAgents()` -> path `/api/v1/agents/roster`, decode
   `RosterListResponse`, map to `[Employee]` per the C4 rules.
3. Keep the function name `listAgents` (callers unchanged) — rename
   internally only if a caller breaks (grep `listAgents()`).

### T2: view

1. `AgentsView.swift` card: add the lowercase type label and the
   speaker symbol per C4 (accessibility label exact).
2. Empty-state copy 'no agents configured' stays; error path unchanged.

### T3: behavior check without a runner

1. `make menubar` (or `swift build` in the menubar dir — check the
   Makefile target) must compile clean.
2. Live decode proof: run the built binary against the live daemon if
   feasible headless (it's a GUI app — if launch requires a session,
   instead add a tiny `#if DEBUG` fixture parse OR a standalone swift
   script in /tmp that decodes a SAVED roster JSON captured via curl
   into the new structs and prints counts; paste its output). Choose
   the /tmp-script route by default — cheap, verifiable, no residue in
   the repo.

### T4: docs note

Update the comment at `agents_tab.dart:26`? NO — that file belongs to
03. The claim correction lives in 05 (it also owns docs/). Note it in
your report as HANDOFF.

## Self-Verification Checklist

- [ ] Roster decode handles a voice-less row AND a voice_legs row
      (script fixture covers both; unknown future keys must not break
      Codable — all-optional fields achieve that).
- [ ] Detail/pause/resume flows still function (same id space).
- [ ] No change to ConfigService or /api/v1/agents call sites other
      than listAgents.
- [ ] `make menubar` builds clean.

## Completion Report Format

```
FILES: <paths>
BUILD: make menubar result (verbatim tail)
DECODE PROOF: script output — rows parsed, employees found, voice rows
  listed (paste)
HANDOFF: the agents_tab.dart:26 comment correction for 05
DELTAS / DISCOVERED ISSUES: evidence
```

## Review Checklist (For Review Agent)

- [ ] CodingKeys snake_case byte-exact vs C1/M11 keys.
- [ ] Voice marker visible for companion/secretary in decode proof.
- [ ] Employee card model didn't lose any field the detail view reads.
- [ ] Tier shows 'unknown' honestly on list rows (no fabricated tier).

## Notes

- The menubar README (`menubar/README.md`) documents endpoints — update
  the agents row there (endpoints table), it is inside menubar/ (this
  leaf's file ownership), NOT the repo docs/ set 05 owns.
- If AgentsView polls 5s and roster's per-call COUNT queries feel heavy
  on live use, note it as a DISCOVERED ISSUE (audit-store load per
  employee per poll); do not change the interval yourself.
