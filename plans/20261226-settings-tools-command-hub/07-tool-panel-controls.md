# tool panel controls - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests exist and must be made to pass;
> never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Fix the control-type violations inside tool panels: search scope
  dropdown + semantic switch (T-5), skills boolean switch (T-4), voice single
  picker (T-6), prompt detail inside ToolPanelShell (T-3).
- **Dependencies:** 06
- **Estimated Context:** 26K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Bring the tool panels in line with the control rule (switch for booleans,
dropdown for choices) and the one-exit idiom, with tooltips on the changed
controls. No behaviour change to RPC calls.

## Context

- `ui/flutter_ui/lib/features/search/search_panel.dart:140-300` - scope chips
  (6 values) and semantic chip
- `ui/flutter_ui/lib/features/skills/skill_panel.dart:674-750` - boolean box
  and select
- `ui/flutter_ui/lib/features/voice/voice_page.dart:547-570, 719-807` - zones
  and start row
- `ui/flutter_ui/lib/features/prompts/prompt_panel.dart:529-547` - detail page

## Verified Anchors

- `ui/flutter_ui/lib/models/api_models.dart:1316-1326` - `SearchScope` (6)
- `ui/flutter_ui/lib/features/search/search_panel.dart:203-234` - scope chips
- `ui/flutter_ui/lib/features/search/search_panel.dart:246-279` - mode chip
- `ui/flutter_ui/lib/features/skills/skill_panel.dart:674-711` - boolean box
- `ui/flutter_ui/lib/features/voice/voice_page.dart:719-777` - start row
- `ui/flutter_ui/lib/features/prompts/prompt_panel.dart:529-547` - detail
  Scaffold+AppBar

## Interface Contracts (From Parent)

### What This Leaf Exposes

No new public types. Behavioural contract only:
- search scope is a `DropdownButton<SearchScope>` (6 options)
- semantic mode is a `Switch`
- skill boolean fields are `Switch`
- voice employee choice is one `DropdownButton<String>` with a `manual id...`
  option that reveals the text field
- prompt detail renders inside `ToolPanelShell`

### What This Leaf Consumes

- Existing providers and SDK calls; `ToolPanelShell`; `SettingsRow`/`InfoTip`
  optional (may reuse for row layout).

## Tasks

| Task ID | Behaviour now | Verify command | PASS state |
|---------|---------------|----------------|------------|
| T1 | `search_panel.dart`: replace scope chips with a labelled dropdown; replace semantic chip with a Switch and tooltip | `flutter test test/features/search` | scope changes still trigger `_search`; semantic toggle still sets mode |
| T2 | `skill_panel.dart`: `_buildBooleanField` renders `Switch` row with label, Semantics and tooltip | `flutter test test/features/skills` | boolean option toggles `_boolValues` and renders a Switch |
| T3 | `voice_page.dart`: one employee dropdown (roster + `manual id...`); manual choice reveals the id field; row wraps; add zone headings as cards with tooltips | `flutter test test/features/voice` | selecting manual shows the text field; start uses chosen id; narrow width does not overflow |
| T4 | `prompt_panel.dart`: detail page uses `ToolPanelShell` (title = prompt name) and removes the local Scaffold/AppBar back button | `flutter test test/features/prompts` | detail has one back control; esc reaches the shell |

Given search scope `sessions`, when selected, then the results request uses
scope sessions and the control shows `sessions`. Given a skill with a boolean
field, when rendered, then a `Switch` is present and toggling changes the
execute payload.

## Self-Verification Checklist

- [ ] All four panels: switch for bool, dropdown for choice
- [ ] Every changed control has a tooltip and Semantics
- [ ] Prompt detail no longer has a second back button
- [ ] Gate tests for F8 untouched and passing

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub`, per-feature tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] No RPC payload shape changes
- [ ] No overflow at 600px width for the voice row
- [ ] No hex literals; lowercase labels
