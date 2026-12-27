# tools directory - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks using TDD. Gate tests exist and must be made to pass;
> never edit gate tests. Do NOT commit, do NOT run git add. Do NOT use
> read_file on source files; explore with search_files or terminal cat. After
> writing a file do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** One tool registry with groups, icons, descriptions and tooltips;
  tools view in the hub (left grouped tool list, right tool pane); rail tools
  entry opens the tools view; settings removed from the tools list; search,
  branches and skills added.
- **Dependencies:** none (owns C4)
- **Estimated Context:** 24K
- **Budget:** wall 20m | tool calls 90 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Replace the flat text popup (T-1) with a tool directory that matches mockup
C2: grouped list (recall / work / observe / board) of 11 tools, each with
icon, label and description, and a right pane that mounts the existing tool
panel. Exiting a tool returns to the section the user came from (T-2) while
keeping the rail shell visible.

## Context

- `ui/flutter_ui/lib/features/home/tools_dropdown.dart:12-98` - routes, names,
  `openToolFromMenu`
- `ui/flutter_ui/lib/features/home/gui_shell.dart:272, 675-704` - rail tools
  callback and the popup to replace
- `ui/flutter_ui/lib/core/router.dart:211-300` - `/tools/*` routes
- `ui/flutter_ui/lib/widgets/tool_panel_shell.dart` - panel chrome

## Verified Anchors

- `ui/flutter_ui/lib/features/home/tools_dropdown.dart:37-65` - `knownTools`
  and `routeOnlyTools`
- `ui/flutter_ui/lib/features/home/gui_shell.dart:675-704` - `_openToolsMenu`
- `ui/flutter_ui/lib/core/router.dart:212-288` - tool route path/builder pairs
- `ui/flutter_ui/test/features/home/tools_menu_test.dart:182-225` - existing
  pins on the menu list and shared back control

## Interface Contracts (From Parent)

### What This Leaf Exposes

```dart
// lib/features/home/tools_dropdown.dart  (C4)
class ToolEntry { final String id, label, description, group, route; final IconData icon; }
const List<ToolEntry> kToolEntries = [ /* 11 entries, groups recall|work|observe|board */ ];
```

### What This Leaf Consumes

- Existing routes; `ToolPanelShell`; `toolExitGuardProvider`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Tool registry | Modify `ui/flutter_ui/lib/features/home/tools_dropdown.dart`: add `ToolEntry` and `kToolEntries` (memory, search, reflection, prompts, calendar, changes, branches, skills, metrics, voice, kanban) with group, icon, description, route; keep `toolRoutePaths` resolution; seed tooltips from description | `flutter test test/features/home/tools_directory_test.dart` | `kToolEntries` missing | 11 entries; 4 groups; no settings; search/branches/skills present |
| T2 | Tools view in hub | Create `ui/flutter_ui/lib/features/tools/tools_hub.dart`: left grouped list with filter, right pane header (title, description, refresh) plus the tool's existing panel body; switching tools swaps the right pane | same test | view missing | groups and rows render; selecting a tool shows its panel |
| T3 | Rail entry + route | Modify `ui/flutter_ui/lib/features/home/gui_shell.dart` (`onTools` -> navigate to `/tools` view) and `ui/flutter_ui/lib/core/router.dart` (add `/tools` route inside the shell; keep `/tools/<name>` routes resolvable and inside the shell where possible) | same test + `flutter test test/features/home/tools_menu_test.dart` | popup still opens | rail tools opens the tools view; popup removed; settings not listed |
| T4 | Return-to-origin | Hub remembers the route the user came from; back and esc return there instead of `/` | same test | `exitToolPanel` always goes `/` | from plans -> tools -> back lands on plans |

Given the tools view, when it builds, then 11 tool rows render in 4 group
headings and no settings row exists. Given the user opens tools from plans,
when they press back, then the plans route is active.

## Self-Verification Checklist

- [ ] C4 matches exactly; existing tool route paths unchanged
- [ ] Rail remains visible in the tools view
- [ ] Existing tool panels still render inside the right pane
- [ ] Gate tests for F7 untouched and passing

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** list
2. **Verify command + output:** `flutter analyze --no-pub`, tools tests
3. **Deviations:** none or list

## Review Checklist (For Review Agent)

- [ ] Registry has the 11 tools with the mockup groups
- [ ] No settings duplication; search/branches/skills reachable
- [ ] Old popup code removed with no leftovers
- [ ] No hex literals; lowercase labels
