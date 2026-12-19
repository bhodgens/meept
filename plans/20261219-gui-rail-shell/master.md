# GUI Rail Shell — Implementation Orchestrator

## Meta

- Tree: `plans/20261219-gui-rail-shell/`
- Kind: code tree (Flutter GUI only, no Go changes)
- Source of truth for visual layout: `sketches/gui-layouts/02-variant-a-rail-split.html`
  (owner-picked variant; committed on branch `gui-layout-explore`, commit `4e99124f2`)
- Secondary reference for the changes card: `sketches/gui-layouts/04-variant-c-command-center.html`
  (its inspector "claim" block defines the anatomy copied in GUI-C4)
- Base commit: `a195d966c` (main, plus the overwatch tree already merged as `bc6a34d34`)
- Isolation worktree: `.hermes/worktrees/gui-rail-shell`, branch `plan/gui-rail-shell`

## Goal

Make the rail + split shell the only Flutter GUI shell, and restyle it so the
conversation uses the available horizontal space. Seven owner requirements drive
every leaf (R1-R7 in Requirement Traceability). The overwatch tab, merged in
`bc6a34d34`, must appear in the rail with the same position it has in the tab bar
today: after agents, before queue.

Non-goals: no backend, RPC or HTTP changes. No token or palette edits (the
theme-variants tree `f6fa24d28` froze those roles; `TestNoHardcodedVariantLists`
guards them). No new light theme. No mobile layout.

## Mockup-to-Feature Map

Every element in the chosen mockup maps to something the client already has.

| mockup element | existing feature it maps to |
|---|---|
| rail sections (7) | `HomeTab` enum + `_tabRoutes` + the 7 `GoRoute` entries in `core/router.dart` |
| top bar breadcrumb | `activeSessionProvider`, per-tab route |
| top bar search field | `CommandPalette` (`widgets/command_palette.dart`) |
| connection chip | `_ConnectionDot` + `_ConnectionDetailsDialog` (`features/home/home_screen.dart`) |
| session column | `_Sidebar` project grouping (`features/home/sidebar_home_screen.dart:688-1045`) |
| session filter pills | `sessionProvider` list state |
| conversation header | `ChatView` header (`features/chat/chat_view.dart:104-127`) |
| thread chip | `ThreadSelector` (`widgets/thread_selector.dart`) |
| mode chips | `steerMode`, `verbosityProvider`, `ttsProvider` |
| composer | `ChatInput` (`features/chat/chat_input.dart`) |
| drawer plan tab | `plans` providers already used by `PlansTab` |
| drawer tools tab | `activeToolProvider` + tool panels |
| drawer changes tab | `sessionPendingChangesProvider` (`widgets/status_bar.dart:17`) reshaped per GUI-C4 |
| footer state | `connectionStateProvider`, `verbosityProvider` |
| footer change chips | `sessionPendingChangesProvider`, `memoryReviewPendingProvider` |

The overwatch board, mission panes and attention cards are NOT rebuilt. The rail
entry routes to the existing `OverwatchTab`. The changes card REUSES the
`AttentionPane` card anatomy (`features/overwatch/attention_pane.dart:230-300`)
so the two surfaces look like one product.

## Architecture

```
lib/
  core/router.dart                      # _LayoutShell -> GuiShell (single shell)
  features/home/
    gui_shell.dart                      # NEW: grid shell (rail | column | main | drawer)
    widgets/gui_rail.dart               # NEW: 7 sections + tools + settings
    widgets/gui_topbar.dart             # NEW: brand, breadcrumb, search, chips
    widgets/gui_footer.dart             # NEW: 3-zone status footer
    widgets/session_column.dart         # NEW: context column, project-grouped
    widgets/context_drawer.dart         # NEW: plan | tools | changes
    widgets/change_card.dart            # NEW: GUI-C4 attention-style card
    home_screen.dart                    # dialogs extracted, shell removed
    tab_content.dart                    # -> section_content.dart
  features/chat/
    chat_view.dart                      # slim header, no orange band
    chat_input.dart                     # full-width composer + mode chips
    chat_message_bubble.dart            # measure fix
```

## Interface Contracts

### GUI-C1: Section model

```dart
/// Single navigation model. Replaces HomeTab for shell purposes.
/// Order is the rail order and the cmd/ctrl+1..7 order.
enum GuiSection { chat, sessions, plans, tasks, agents, overwatch, queue }

const Map<GuiSection, String> kSectionRoutes = {
  GuiSection.chat: '/',
  GuiSection.sessions: '/sessions',
  GuiSection.plans: '/plans',
  GuiSection.tasks: '/tasks',
  GuiSection.agents: '/agents',
  GuiSection.overwatch: '/overwatch',   // exists: router.dart:120
  GuiSection.queue: '/queue',
};
```

`HomeTab` is deleted. Every `switch (selectedTab)` becomes `switch (section)`.
The 7 route paths MUST NOT change — persisted routes and deep links depend on
them (`route_restore.dart`, `deep_link_listener.dart`).

### GUI-C2: Geometry (frozen numbers, from the mockup)

| element | value |
|---|---|
| rail width | 68 |
| rail item | 60 x 52, icon 15px, label 9.5px, 2px gap |
| top bar height | 48 |
| context column | 288 default, min 240, max 380 |
| drawer width | 340, collapsible to 0 |
| footer height | 32 |
| send button | 44 x 44 |
| composer | spans 100% of the centre pane (R1) |
| conversation column | 84% of centre pane width, no fixed cap, 24px min gutter (R2) |

R2 rationale: 84% sits inside the owner's 3/4 to 5/6 band. The mockup's
`max-width: 760px` cap is what produced dead space at wide window sizes; the cap
is removed rather than raised.

### GUI-C3: Theme and accent law (R3)

- Accents come from `AppPalette` roles only: `primary` (active nav, primary
  action), `secondary` (positive state, in-progress accents, tool traces),
  `background` (chrome), `surface`/`surfaceAlt` (panels), `border`.
- The `info` role is BANNED in the new shell. In the `cyberpunk` variant `info`
  is `#3399FF` (blue), which the owner excluded. Tool traces and informational
  marks use `secondary` instead.
- Zero new hex literals in `lib/`. The existing zero-hex e2e guard
  (`test/e2e/overwatch_no_hex_test.dart`) is extended to the new files.
- Default variant stays `cyberpunk` (already `#FF6600` orange and `#00FFAA`
  green on `#000000`). No palette or token edits in this tree.
- Brand text is `meept`, lowercase, spelled out (R6). No `mp` monogram.

### GUI-C4: Change card anatomy (R4)

Copied from `04-variant-c-command-center.html` inspector block, which the
AttentionPane already implements. Fields, in render order:

```
[kind tag: file change]  [age]
question      one line, operator-facing
why           facts, dim, left rule
recommendation  key + rationale   (may be absent)
options       rows: key chip | label | primary marker
```

Widget contract:

```dart
class ChangeCard extends StatelessWidget {
  const ChangeCard({super.key, required this.card, required this.onResolve});
  final ChangeCardModel card;
  final void Function(String optionKey) onResolve;
}

class ChangeCardModel {
  final String id;          // 'chg:<session_id>:<path-hash>'
  final String question;    // 'approve 3 changes in ui/flutter_ui/lib/theme/?'
  final String why;         // '3 files · +41/-0 · oldest 4m'
  final List<ChangeOption> options;   // [{key:'A',label:'approve all'},{key:'B',label:'review one by one'}]
  final String? recommendationKey;
  final String? recommendationRationale;
  final int ageSecs;
}
```

### GUI-C5: Change card projection (frontend only)

`sessionPendingChangesProvider` returns a count today. This tree adds a
projection that reads the pending set and builds `ChangeCardModel`s. No RPC
change. `option A` resolves through the existing approve path. `option B` opens
the existing changes tool panel. If the count is 0 the drawer renders the empty
state, never a card.

## Child Index

| # | document | kind | depends on | est. context |
|---|---|---|---|---|
| 00T | `00T-gui-test-gate.md` | leaf (gate) | — | 45K |
| 01 | `01-shell/orchestrator.md` | branch | 00T | — |
| 01-01 | `01-shell/01-gui-shell-scaffold.md` | leaf | 00T | 55K |
| 01-02 | `01-shell/02-navigation-model.md` | leaf | 01-01 | 50K |
| 01-03 | `01-shell/03-dialog-extraction.md` | leaf | 01-01 | 40K |
| 01-04 | `01-shell/04-legacy-removal.md` | leaf | 01-02, 01-03, 02-*, 03-01 | 45K |
| 02 | `02-conversation/orchestrator.md` | branch | 00T | — |
| 02-01 | `02-conversation/01-chat-header.md` | leaf | 00T | 40K |
| 02-02 | `02-conversation/02-composer.md` | leaf | 00T | 45K |
| 02-03 | `02-conversation/03-reading-measure.md` | leaf | 00T | 35K |
| 03 | `03-context-panels/orchestrator.md` | branch | 00T | — |
| 03-01 | `03-context-panels/01-session-column.md` | leaf | 00T | 60K |
| 03-02 | `03-context-panels/02-attention-cards.md` | leaf | 03-03 | 55K |
| 03-03 | `03-context-panels/03-context-drawer.md` | leaf | 01-01 | 50K |

## Dispatch Protocol

Read this section, then execute it literally.

**Wave 0 — test gate (mandatory, blocks everything).**
1. Dispatch `00T-gui-test-gate.md` as a subagent. Brief: write tests ONLY, no
   implementation, tests must be RED for missing-symbol reasons.
2. Validate the returned tests in-session (main model) against the Test Gate
   coverage matrix. On any delta the lesser artifact (plan or tests) updates to
   match the greater.
3. Commit the gate. Mark every branch `TESTS_VALIDATED`.

**Wave 1 — parallel, file-disjoint.** One `delegate_task` call with five tasks:
`01-01`, `02-01`, `02-02`, `02-03`, `03-01`. Each task context names the
worktree absolute path and `Do NOT commit. Do NOT run git add.`

**Wave 2.** `01-02` and `03-03` in one call.

**Wave 3.** `01-03` and `03-02` in one call.

**Wave 4.** `01-04` alone (it deletes files the others touched).

**Per leaf, after the implementer returns:**
1. Review in-session (main model, never a delegated reviewer). Read the changed
   files, check the contract, run the scoped tests.
2. Re-dispatch with specific feedback if incomplete. Max 3 iterations; reset
   status to IN_PROGRESS on every re-dispatch.
3. Commit only after review passes: stage the leaf's exact files, message
   `feat(gui): <leaf name>`. The orchestrator commits; implementers never do.
4. Update the tracking table. Parent decides completion.

**Discovered issues:** every implementer reports new problems with evidence. File
each as a GitHub issue at discovery time. Never leave one in a transcript.

**Do NOT commit is absolute for subagents.** If a hook rejects an orchestrator
commit, fix the staged set; never `--no-verify` for `.dart` files.

## Review Checklist

- [ ] Every `switch` over sections is exhaustive; no `default:` swallowing a
      new section.
- [ ] All 7 route paths unchanged; `route_restore` still restores.
- [ ] No `info` role, no new hex literal, no palette edit (GUI-C3).
- [ ] Rail labels visible on every entry, not icon-only.
- [ ] Focus rings visible on rail, chips, composer, drawer tabs.
- [ ] Composer spans the full centre pane; conversation column is 84%.
- [ ] Changes cards show question + why + options; empty state when count is 0.
- [ ] Settings rail entry routes to `/settings`.
- [ ] Brand reads `meept`.
- [ ] No debug prints, no TODO, no placeholder text.
- [ ] Docs updated: `docs/workflows/flutter_gui.md` gains a shell section.

## Coding Conventions

- Flutter/Dart: 2-space indent, `dart format` clean, `flutter analyze` clean.
- All UI text lowercase (repo rule, `AGENTS.md`).
- Theme access through `CyberpunkColors` / `AppPalette` getters only.
- Riverpod: one `ref.watch` per provider per widget; `ref.listen` in `build`.
- No `dart:io` outside `kIsWeb` guards.
- Widgets <= 200 lines; split into subwidgets rather than nesting.
- Every new feature test lives in `test/e2e/` (repo invariant). No new unit
  test files for new features.

## Requirement Traceability

| Req | Owner requirement (verbatim intent) | Leaves |
|---|---|---|
| R1 | message entry area wider, fills the entire bottom middle pane | 02-02 |
| R2 | conversation text fills ~3/4 to 5/6 of horizontal space, minimize dead space | 02-03 |
| R3 | default theme uses existing orange + green (+ black), no blue | 01-01, 02-01, 03-03, 01-04 |
| R4 | pending changes get the command-center "claim" layout: clarity on what is being done | 03-02 |
| R5 | settings reachable from the sidebar, icon beneath the tools icon | 01-01 |
| R6 | "meept" spelled out fully upper left | 01-01 |
| R7 | variant A becomes the new default look | all |
| R8 | overwatch tab survives the shell change (merged in bc6a34d34) | 01-02, 00T |

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 00T gate | PENDING | — | — |
| 01-01 shell scaffold | PENDING | — | — |
| 01-02 navigation model | PENDING | — | — |
| 01-03 dialog extraction | PENDING | — | — |
| 01-04 legacy removal | PENDING | — | — |
| 02-01 chat header | PENDING | — | — |
| 02-02 composer | PENDING | — | — |
| 02-03 reading measure | PENDING | — | — |
| 03-01 session column | PENDING | — | — |
| 03-02 attention cards | PENDING | — | — |
| 03-03 context drawer | PENDING | — | — |

## Execution Budgets

| leaf | wall (p50) | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 00T | 30 min | 120 | full | `flutter test test/e2e` ~4 min |
| 01-01 | 25 min | 90 | full | — |
| 01-02 | 25 min | 80 | full | — |
| 01-03 | 20 min | 60 | low | — |
| 01-04 | 25 min | 90 | full | `flutter analyze` full sweep ~2 min |
| 02-01 | 20 min | 60 | low | — |
| 02-02 | 25 min | 80 | full | — |
| 02-03 | 20 min | 60 | low | — |
| 03-01 | 30 min | 110 | full | `flutter test test/e2e` ~4 min |
| 03-02 | 25 min | 90 | full | — |
| 03-03 | 25 min | 80 | full | — |

Dispatch policy: children run under the no-progress stall watchdog, not a
wall-clock cap. Steer at 1.5x p50, re-dispatch a subset past 2x. Long sweeps are
declared above so a silent build is not mistaken for a hang.

## Integration Test Plan

After wave 4, in the worktree, all must pass on the merged tree:

1. `cd ui/flutter_ui && flutter analyze` — zero issues.
2. `flutter test test/e2e` — whole e2e tier green, including the extended
   no-hex guard and the new shell suite.
3. `flutter test` — full Dart suite (unit + widget + e2e) green.
4. Manual matrix at 1440x900, 1280x800 and 1024x768:
   - all 7 rail entries route correctly, overwatch renders the board
   - composer spans the centre pane at every width
   - conversation column holds 84% with the drawer open and closed
   - settings opens from the rail
   - changes tab shows cards, approve removes one, empty state after last
5. `grep -rn "0x[0-9A-Fa-f]\{8\}"` over the new files returns zero.
6. `grep -rn "'toptabs'\|'sidebar'"` over `lib/` returns zero after 01-04.

Then merge to main in the primary checkout, re-run steps 1-3 scoped to the
merged diff, remove the worktree, delete the branch.

## Test Gate

One gate leaf serves the whole tree: `00T-gui-test-gate.md`. Deviation from the
default one-gate-per-leaf is deliberate — the tree is single-language and the
suites share `test/e2e/pump_app.dart` fixtures, so three gates would contend on
one fixture file. Coverage matrix lives in that leaf.

| branch | features to pin | gate status |
|---|---|---|
| 01-shell | section model, rail entries, routing, legacy removal | PENDING |
| 02-conversation | header, composer width, measure | PENDING |
| 03-context-panels | session column, change cards, drawer | PENDING |

## Open Questions

The owner was asked five directional questions; they timed out unanswered, so
this tree proceeds on the recommended default for each. Each is reversible with a
plan amendment; the owning leaf is named.

| # | question | assumed answer | owner leaf |
|---|---|---|---|
| Q1 | replace the top-tabs shell, or keep it selectable? | replace; `guiLayoutProvider` retired | 01-04 |
| Q2 | pending changes: restyle only, or a new Go source? | frontend only (GUI-C5); backend source filed as a follow-up issue | 03-02 |
| Q3 | overwatch in the rail? | own entry, between agents and queue | 01-02 |
| Q4 | default theme? | keep `cyberpunk`; use only its roles; ban `info` | 01-01 |
| Q5 | what happens to `layout_1..5`, `main_layout_preview`, `sidebar_home_screen`? | delete all in this tree | 01-04 |

## Frozen Documents

Do not edit inside this tree:

- `ui/flutter_ui/lib/theme/tokens_data.dart` and anything under `lib/theme/`
  except reading role getters.
- `ui/flutter_ui/lib/features/overwatch/*` — the shell consumes it, never
  modifies it.
- Route paths in `kSectionRoutes` (deep links and route restore depend on them).
- `plans/20261218-overwatch-tab/` and `plans/20261219-theme-variants/`.

## Notes

- The mockup HTML uses `#000000` chrome and surface panels; the Flutter port
  must use `CyberpunkColors.background` / `.darkGray` equivalents, not the
  mockup's raw hexes.
- `sessionPendingChangesProvider` currently lives at
  `widgets/status_bar.dart:17`. Leaf 03-02 moves it to
  `providers/session_changes.dart` and re-exports, so `status_bar.dart` keeps
  compiling until 01-04.
- The overlay-style tool panels (`ToolPanelShell`) stay as they are. The drawer
  hosts the plan/tools/changes views; it does not replace tool panels.
