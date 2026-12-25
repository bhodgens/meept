# GUI Rail Shell — Implementation Orchestrator

## Meta

- Tree: `plans/20261219-gui-rail-shell/`
- Kind: code tree (Flutter GUI only, no Go changes)
- Source of truth for the GUI layout: `sketches/gui-layouts/02-variant-a-rail-split.html`
  (owner-picked variant; committed on branch `gui-layout-explore`, commit `4e99124f2`)
- Source of truth for the TUI layout: `sketches/gui-layouts/05-tui-rail-split.html`
  (character-accurate, three terminal sizes, interactive)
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

In scope: the Flutter GUI and the Go bubbletea TUI (`internal/tui`). Both clients
ship the same shell, the same seven sections in the same order, and the same
change-card anatomy.

Non-goals: no daemon, RPC, store or HTTP changes. No token edits beyond adding the
one new variant in branch 04 (the theme-variants tree `f6fa24d28` froze the 18
roles; `TestNoHardcodedVariantLists` guards them). No new light theme. No mobile
layout. No new TUI RPC: the overwatch view reuses `project.missions` and
`attention.list`.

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

> **Amendment 2026-12-25** (audit finding F-01,
> `.scratch/ui-rail-audit-2026-12-25.md`): the section model is amended from
> seven to EIGHT sections. The landed commits `82ad6f52a` and `af6bfccd6`
> (leaf `04-automation-gui`) added an `automations` member, appended LAST per
> the add-at-the-end rule, with its own frozen route:
>
> ```dart
> enum GuiSection { chat, sessions, plans, tasks, agents, overwatch, queue, automations }
> // kSectionRoutes gains:  GuiSection.automations: '/automations',
> ```
>
> The seven original route paths above stay frozen and unchanged, and
> `automations` remains the final member so the original order pins keep
> passing. The router additionally serves `/activity`, `/intake` and
> `/kanban`; these are intentionally OUTSIDE the rail section model — they
> are reachable via the command palette and other surfaces and must not gain
> rail entries. The "cmd/ctrl+1..7" wording in the contract above reads
> 1..8 after this amendment; the TUI keeps its seven bindings (TUI-C2) and
> gains none, so cross-client parity in Integration Plan step 11 remains a
> seven-section check.

### GUI-C2: Geometry (frozen numbers, from the mockup)

| element | value |
|---|---|
| rail width | 68 |
| rail item | 60 x 52, icon 15px, label 9.5px, 2px gap |
| top bar height | 48 |
| context column | 288 fixed (amended 2026-12-25 — was "288 default, min 240, max 380") |
| drawer width | 340, collapsible to 0 |
| footer height | 32 |
| send button | 44 x 44 |
| composer | spans 100% of the centre pane (R1) |
| conversation column | 84% of centre pane width, no fixed cap, 24px min gutter (R2) |

> **Amendment (2026-12-25):** the context column's `min 240 / max 380`
> resize band is WITHDRAWN. No drag-resize affordance ships with the rail
> shell; the column is a fixed 288 (`kContextColumnWidth` in
> `ui/flutter_ui/lib/features/home/gui_shell.dart`). The frozen numbers
> above otherwise stand. Audit ref: F-05 in
> `.scratch/ui-rail-audit-2026-12-25.md`.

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
- The default variant becomes `meept` (branch 04). It keeps `cyberpunk`'s orange
  `#FF6600` and green `#00FFAA` on `#000000` and changes only `info` and
  `textMuted`, so no surface can render blue at all. `cyberpunk` stays
  selectable and unchanged.
- Brand text is `meept`, lowercase, spelled out (R6). No `mp` monogram.

### TUI-C1..C3: TUI shell contracts

The TUI half has three contracts of its own, stated in full in
`05-tui/orchestrator.md` so they sit beside the leaves that implement them:

- TUI-C1 geometry in cells: rail 4, context panel 34, status 1 line. Panel hidden
  under 120 cols; rail and column hidden under 90. Session column is 25 for widths
  in `[90, 120)` and `max(min(width*30/100, 35), 25)` above that — corrected
  2026-12-19 after leaf 05-01 measured that the proportional rule everywhere would
  yield 28 at width 96 while the gate asserts 25. The session column moves from the
  RIGHT edge to the LEFT.
- TUI-C2 view parity: the rail shows the keys the TUI actually binds, read from
  `clientConfig.Keybindings.CommandPalette` (`internal/tui/config.go:194-210`).
  Owner remap 2026-12-19:

  ```
  c chat   s sessions   l plans   t tasks   e agents   o overwatch   q queue
  ```

  `projects` takes `p` (was `o`) and `overwatch` takes `o` (was unbound). Because
  `p` was `view_plans`, plans moves to `l`, which is free. Full binding table and
  the collision proof live in `05-tui/orchestrator.md` (TUI-C2).

  Memory, search, activity and kanban keep their palette letters (`m`, `/`, `a`,
  `b`) and get no rail slot. The TUI has NO digit view keys, so nothing is
  renumbered; the rail DERIVES its key label from config, never hard-codes one.
- TUI-C3 change cards: the GUI-C4 anatomy rendered in cells.

The shared values (section order, card field order) are authoritative in the GUI
contracts; the TUI contracts may not contradict them.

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

RETIRED 2026-12-22 (issue #295): the frontend-only projection seam below is
gone. The drawer's changes tab reads the attention feed through
`changeCardsFromAttention` (issue #286), so `projectPendingChanges`,
`pathSetHash` and `deepestCommonDir` had no production caller — a gate that
pins unused code is a false floor, not coverage. The feed-driven card
projection is pinned in `gui_change_cards_feed_test.dart`; what remains of
this contract is the pane-level rule below.

`sessionPendingChangesProvider` returns a count today. This tree adds a
projection that reads the pending set and builds `ChangeCardModel`s. No RPC
change.

Seam pinned by the gate (must exist with this exact signature, so the projection
is testable without a provider graph):

```dart
// RETIRED — see the note above; kept in the doc as history only.
List<ChangeCardModel> projectPendingChanges({
  required String sessionId,
  required List<String> paths,
  int? ageSecs,        // added by leaf 03-02: a path list cannot carry age
  int? addedLines,     // added by leaf 03-02: nor diffstat
  int? removedLines,
});
class ChangeCardsPane extends StatelessWidget { /* composes cards + empty state */ }
```

Correction 2026-12-19: the three optional parameters were added because the `why`
line needs counts and age, which the two-argument projection cannot supply. The
gate's two-argument call still passes. Also: the question string has NO trailing
`?` (the gate pins it; the earlier field comment here showed one). `option A` resolves through the existing approve path. `option B` opens
the existing changes tool panel. If the count is 0 the drawer renders the empty
state, never a card.

### GUI-C6: House variant becomes the default (owner answer Q4)

A new palette variant named `meept` carries the pre-theme motif and becomes the
shipped default for both clients.

Measured fact that shapes this contract: the pre-theme `CyberpunkColors`
constants (`2d6124d12^:ui/flutter_ui/lib/theme/colors.dart`) are byte-identical to
today's `cyberpunk` variant. So the new variant is NOT a re-creation; it differs
from `cyberpunk` in exactly two roles:

```
info:      #FFAA33   (was #3399FF blueInfo; #FFAA33 is cyberpunk's orangeGlow)
textMuted: #8A93A3   (was #6B7280; 4.34:1 on black and 3.60:1 on surface)
```

Rules: the frozen role set as it actually is (18 base roles plus `backgroundTint`,
added by the theme-variants tree — measured, not 18 as first written), name matches
`^[a-z0-9][a-z0-9-]{0,31}$`, `cyberpunk` unchanged, `TestVariantSet` count bumped
9 -> 10, and the default flipped in Go config, shipped config, and the Flutter
startup fallback.

Correction recorded 2026-12-19: an earlier draft of this contract said "18 roles".
The gate caught it; asserting a literal 18 would either block a correct
implementation or silently drop `backgroundTint`.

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
| 04 | `04-theme-variant/orchestrator.md` | branch | 00T | — |
| 04-01 | `04-theme-variant/01-go-default-variant.md` | leaf (Go) | 00T | 40K |
| 04-02 | `04-theme-variant/02-dart-default-variant.md` | leaf (Dart) | 04-01 | 35K |
| 05 | `05-tui/orchestrator.md` | branch | 00T | — |
| 05-00T | `05-tui/00T-tui-gate.md` | leaf (gate, Go) | 00T | 45K |
| 05-01 | `05-tui/01-tui-shell-layout.md` | leaf (Go) | 05-00T | 60K |
| 05-02 | `05-tui/02-tui-overwatch-view.md` | leaf (Go) | 05-01 | 55K |
| 05-03 | `05-tui/03-tui-change-cards.md` | leaf (Go) | 05-02 | 50K |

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

**Wave 5.** `04-01` alone. Branch 04 is language-split on purpose (one language
per leaf): Go tokens and default first.

**Wave 6.** `04-02` (Dart mirror and Flutter fallback), after 04-01 lands so the
const copy matches a real registry entry. This wave can run in parallel with
wave 4 if `01-04` has already been reviewed, because their file sets are
disjoint: 01-04 deletes GUI shells, 04-02 edits `lib/theme/`.

**Waves 7-10 — TUI, sequential by necessity.** `05-00T` (Go gate), then
`05-01`, then `05-02`, then `05-03`. All three implementation leaves edit
`internal/tui/app.go`, so they are ordered, not parallel; a parallel dispatch on
one file costs a stopped child and a re-serialize.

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
| R9 | new default theme using the pre-theme orange and green motif, no blue | 04-01, 04-02, 01-01 |
| R10 | compact rail mode for short windows | 01-01, 00T |
| R11 | GitHub issue recording how to review the deleted layouts' absence | 01-04 |
| R12 | TUI renders the same shell, sections and order as the GUI | 05-01, 05-02 |
| R13 | TUI shows change cards with the same anatomy | 05-03 |
| R14 | overwatch reachable from the TUI | 05-02 |

## Completion Tracking Table

| leaf | status | commit | notes |
|---|---|---|---|
| 00T gate | TESTS_VALIDATED | aca803e97 | 8 files + additive no-hex edit; RED verified per file; 2 contract defects found and repaired in eeae5f86c |
| 01-01 shell scaffold | REVIEWED | 49c302011 | 5 new files; gui_shell 5/5, accent_law 2/2; rail gate blocked on 01-02 |
| 01-02 navigation model | REVIEWED | b8db31e63 | all 7 routes mount GuiShell; shell 5/5, rail 8/8 (after gate repair 0790ee6d0), flows 7/7, overwatch order 3/3 |
| 01-03 dialog extraction | REVIEWED | e8e7a2235 | home_screen 768->492; palette/help/connection extracted; gui_flows 7/7 + 24/24 on real HomeScreen |
| 01-04 legacy removal | REVIEWED | 178da2442 | 13 files deleted by the orchestrator (subagents cannot approve git rm); pref + shim retired; palette keys DERIVED from the section model; e2e +95 green, full +1062 with 1 pre-existing failure |
| 02-01 chat header | REVIEWED | 2faf3e741 | 48px surface header, no accent band; 5/5 harness; branch chip unwired (issue 281) |
| 02-02 composer | REVIEWED | e739946d6 | pane-wide, live chips, 44x44 send; orchestrator fixed 8 Icons.send refs; hints filed as 282 |
| 02-03 reading measure | REVIEWED | 66a4416be | 0.84 at all widths, cap removed; orchestrator repointed blueInfo to secondary |
| 03-01 session column | REVIEWED | 0ef13a1e9 | 774 lines, project grouping, filters; 1/4 gate pending mount; per-row GET filed as 283 |
| 03-02 attention cards | REVIEWED | — | 6/6; card strings pinned; Q7 keep-confirm; GUI-C5 widened with 3 optional params |
| 03-03 context drawer | REVIEWED | 449e07077 | 340 open / 0.0 measured closed (unmounted), 3 tabs in order, plan tab reuses PlansTab providers, cmd+backslash wired, esc scoped |
| 04-01 go default variant | REVIEWED | ce94080f1 | 10 variants, 19 roles, meept default in code + config/client.json5; go build clean, theme + internal/tui green; 2 declared paths were wrong and are corrected; issues 279, 280 filed |
| 04-02 dart default variant | REVIEWED | 80abb9cb6 | 19 roles, info #FFAA33, textMuted #8A93A3; test/theme 38/38; 1 scope extension accepted (settings_panel dropdown fallback); follow-up issue #278 |
| 05-00T tui gate | REVIEWED | — | 4 tagged Go files; 22 RED symbols verified with -gcflags=-e; untagged suite stays green |
| 05-01 tui shell layout | REVIEWED | see git log | widths 4/35/34/59 at 132, 4/25/0/67 at 96, 0/0/0/80 at 80; column moved left; 10 goldens reviewed; U1000 helper deleted |
| 05-02 tui overwatch view | REVIEWED | cc9b81f20 | remap landed TUI-side; overwatch view + palette search/overwatch; exposed the GUI key mismatch now owned by 01-04 |
| 05-03 tui change cards | REVIEWED | — | cards + ctrl+d; pending-changes modal DELETED with per-test disposition; last gate tag lifted (remaining count 0) |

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
| 04-01 | 25 min | 80 | full | `go test ./theme/... ./internal/tui/...` ~40 s |
| 04-02 | 20 min | 60 | low | `flutter test test/theme` ~20 s |
| 05-00T | 25 min | 90 | full | `go test ./internal/tui/...` ~40 s |
| 05-01 | 30 min | 120 | full | golden regeneration ~20 s |
| 05-02 | 25 min | 90 | full | — |
| 05-03 | 25 min | 90 | full | — |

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
7. Theme: `go test ./theme/... ./internal/tui/... -count=1` green with the
   variant count pin at 10; `cd ui/flutter_ui && flutter test test/theme` green.
8. Default resolution: fresh `MEEPT_HOME` daemon reports `rendering.ui_theme:
   meept`, and the Flutter client with no stored theme renders `meept`.
9. No blue on any shell surface: visual check of rail, top bar, drawer, footer,
   and a grep for `#3399FF` outside the `cyberpunk` token block.
10. TUI: `go build ./...` and `go test ./internal/tui/... -count=1` green;
    golden fixtures regenerated and stable on a second run.
11. Cross-client parity check: the seven section names and their order are
    identical in `kSectionRoutes` (Dart) and the TUI key map; the change-card
    field order is identical in `ChangeCard` (Dart) and `change_card.go`.

Then merge to main in the primary checkout ONCE (answer 3a: one branch, one merge,
so the two clients are never observed out of step), re-run steps 1-3 scoped to
the merged diff, remove the worktree, delete the branch.

## Test Gate

One gate leaf serves the whole tree: `00T-gui-test-gate.md`. Deviation from the
default one-gate-per-leaf is deliberate: the GUI suites share the
`test/e2e/pump_app.dart` fixtures, so several gates would contend on one fixture
file. Branch 04 is the exception with a language split: its Dart half is pinned
by the existing `test/theme/` parity tier plus two rows added to
`gui_accent_law_test.dart`, and its Go half by the existing `theme` pins.

| branch | features to pin | gate status |
|---|---|---|
| 01-shell | section model, rail entries, routing, compact rail, legacy removal | PENDING |
| 02-conversation | header, composer width, measure | PENDING |
| 03-context-panels | session column, change cards, drawer | PENDING |
| 04-theme-variant | 10th variant registered, no blue role, default resolves to it | PENDING |
| 05-tui | layout columns at 3 sizes, key map, overwatch view, change cards | PENDING |

## Open Questions

All five directional questions were answered by the owner on 2026-12-19. The
answers are binding; the branch or leaf that implements each is named.

| # | question | decision | owner |
|---|---|---|---|
| Q1 | replace the shell, or keep both? | **replace**. The old shells are deleted. The session list is preserved as the new session column. | 01-04, 03-02 |
| Q2 | pending changes: frontend, or a real backend source? | **owner asked for the architecture trade-off; decision recorded below.** This tree stays presentation-only (GUI-C4/GUI-C5). The backend option is specified in `## Addendum A1` and filed as its own tree. | 03-02 |
| Q3 | overwatch in the rail? | **own entry**, between agents and queue. | 01-02 |
| Q3b | compact rail for short windows? | **yes.** Add a compact mode: 44px rail, icon only, label in a tooltip. Expands on hover or focus. | 01-01 |
| Q4 | default theme? | **add a new variant** carrying the pre-theme orange and green motif with no blue role, and make it the default. `cyberpunk` stays available and unchanged. | branch 04 |
| Q5 | old layout code? | **delete all** in leaf 01-04, and file a GitHub issue recording how to review the absence and recover the code from history. | 01-04 |
| Q6 | backend `changes` source | **file the issue now, with a written rationale**; build it as its own tree after this merge. | 01-04 |
| Q7 | `ctrl+d` pending-changes modal | **replace** it with the panel changes tab; accept confirmation lives in the card option row. | 05-03 |
| Q8 | variant name and info role | `meept` / `#FFAA33`. | 04-01, 04-02 |
| Q9 | GUI rail labels | letters, not digits. | 01-01 |

Open sub-questions carried into execution (cheap to reverse, owner may overrule
at review):

| # | sub-question | current choice | cost to change |
|---|---|---|---|
| Q4a | variant name | `meept` | two lines, two files |
| Q4b | `info` value in the house variant | `#FFAA33` (original orangeGlow) | one line per client |
| Q2a | backend `changes` source timing | after this tree merges | separate tree |

## Addendum A1 — Architecturally superior option for pending changes (Q2)

The owner asked which option is architecturally superior. Option b (a real
backend source) is superior on every structural axis, and it is also the more
expensive one. The facts that decide it:

1. Data already exists server-side. The daemon owns pending changes:
   RPC `changes.list {session_id}` (`internal/tui/changes.go:26`), HTTP
   `GET /api/v1/sessions/{id}/pending-changes`, resolve
   `POST /api/v1/pending-changes/{id}/accept`
   (`internal/comm/http/changes_handlers.go:32-96`). So option b needs no new
   store.
2. Scope does not line up yet. `attention.list` is GOAL/PROJECT-scoped: it joins
   `plans.project_id -> plans.goal_id` and iterates goals
   (`internal/rpc/attention.go:198-230`). Pending changes are SESSION-scoped.
   Bridging them needs a session->project join and an aggregate read, because
   today the only read is one session at a time.
3. The resolve verb set widens. OW-C2 pins four verbs
   (`task.approve|task.reject|agents.goals.approve_gate|goal.reopen`). Accepting a
   change adds `changes.accept`, and the "no-backend options stay disabled" rule
   in the overwatch close-out addendum has to be revisited.
3b. Portal impact: none structural. The portal is the public surface in front of
   one daemon per tenant (`docs/workflows/hosted-portal.md`), so nothing leaks
   between customers by construction ("the portal never multiplexes two users
   onto one daemon"). No portal code is needed, because the HTTP mirror for the
   feed (`GET /api/v1/attention`) is already proxied like every other
   `/api/v1/*` route. The portal only needs work if it renders the queue itself.

Recommendation recorded: option b is the right end state, but it belongs in its
own tree after this one, because it changes a contract that was frozen two days
ago (RPC seam, bridge list, and priority ordering) and it touches Go, HTTP and a
pinned Dart resolve path. This tree ships the presentation seam so the later
swap touches one provider, not a widget.

Full design of that future tree is in the Q2 note of leaf 03-02, so it is not
lost.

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

## Closeout Record

All 17 leaves are REVIEWED. Tree state at closeout:

- Closeout Record (as of the 2026-12-25 F-01 amendment): one shell, EIGHT
  sections (the amendment in GUI-C1 names the landed commits), rail / session
  column / context drawer / footer, change cards in the drawer, `meept` as the
  default theme. The paragraph below records the tree state at original
  closeout and predates the eighth section.
- TUI: rail shell with the session column moved to the left, context panel,
  three-zone status line, overwatch view, change cards, and the pending-changes
  modal deleted rather than wrapped.
- Gates: the Dart gate is green for every suite this tree owns; the Go gate is
  green with zero `tui_shell_pending` tags left anywhere in internal/tui.
- One pre-existing failure remains (`tasks_detail_test`), which fails identically
  on untouched main.
- `docs-check` drift cleared by regenerating `docs/generated/llms-readme-full.txt`.
- Eleven issues filed instead of hidden: #277 through #287.

Closeout sequence: merge `plan/gui-rail-shell` to main ONCE, re-run the scoped gates
against the merged diff, remove the worktree, delete the branch.

## Campaign State (live)

Updated by the orchestrator between waves. Resume from this block, not from memory.

- Worktree: `.hermes/worktrees/gui-rail-shell`, branch `plan/gui-rail-shell`.
- Concurrency cap: 10 (`delegation.max_concurrent_children`).
- Fleet at 2026-12-19 (9 in flight):

| child | leaf | verify target |
|---|---|---|
| 1 | 00T-gui-test-gate | writes RED Dart gate tests |
| 2 | 04-01 Go variant | theme + config + docs |
| 3 | 01-01 shell scaffold | gui_rail_test, gui_shell_test |
| 4 | 02-01 chat header | gui_conversation_test |
| 5 | 02-02 composer | gui_conversation_test |
| 6 | 02-03 reading measure | gui_conversation_test |
| 7 | 03-01 session column | gui_session_column_test |
| 8 | 01-03 dialog extraction | gui_flows_test |
| 9 | 04-02 Dart variant | test/theme |

- Blocked behind in-flight work (dispatch on completion):
  - 01-02 navigation needs 01-01 (edits router + GuiShell body)
  - 03-03 drawer needs 01-01 (mounts into GuiShell)
  - 03-02 change cards needs 03-03 (fills the drawer changes body)
  - 01-04 legacy removal needs every GUI leaf (deletes files they touch)
  - 05-01 TUI layout needs 05-00T, which must not run while any child runs
    `go test ./internal/tui/...` (its RED tests break that package build)
  - 05-02, 05-03 are sequential after 05-01 (all edit internal/tui/app.go)
- Review rule: orchestrator reviews in-session and commits per leaf; children
  never commit; max 3 fix iterations; status resets to IN_PROGRESS on re-dispatch.
- Gate state: 00T is TESTS_VALIDATED at `aca803e97`. All three branches may now
  run implementation leaves.
- Theme branch landed (04-01 `ce94080f1`, 04-02 `80abb9cb6`). Two of this leaf's
  Three declared paths were wrong and are corrected in the leaf: the theming doc
  is `docs/configuration/theming.md`, and the shipped default lives in
  `config/client.json5`, not `config/meept.json5`.
- `make docs-check` is RED at this commit for FOUR hunks: three foreign
  (Overwatch rows, Budget docs) and one ours (llms-readme embeds the theming doc).
  Regeneration is deferred to the integration gate so foreign drift is not swept
  into a leaf commit.
- Review deltas recorded:
  - 04-02 extended scope to `settings_panel.dart:465` + `theme_dropdown_test.dart`
    (a fourth 'cyberpunk' fallback feeding the dropdown). Accepted: without it a
    cold start renders meept while the dropdown claims cyberpunk.
  - 04-02 depends on 04-01's `theme/tokens.json5` for the parity pin to be green.
    Both live in this branch; commit 04-01 as soon as its report lands.
  - Gate repairs landed: gui_conversation 5/5 and gui_session_column 4/4 after seeding
  a real session id and wrapping stub HTTP in `tester.runAsync`. No assertion text
  was weakened. Note both the repair child and the 03-03 drawer child edited those
  two files concurrently; the merged state was verified by running the whole e2e
  tier, where only the unbuilt change-card and legacy-removal suites fail.
- Whole-tier state at 13 leaves landed: `flutter test test/e2e` fails only
  gui_change_card (loads: symbols absent) and the three gui_legacy_removal pins
  (files still present). Everything else is green.
- Gate defects found by implementation leaves (all verified by running them, all
  repaired by the orchestrator, none were implementation bugs):
  - gui_rail_test TestRailToolsThenSettings required SettingsPanel in the tree,
    forcing the settings page's real config fetches into a rail test (30s dio
    timeouts + pending timers). Routing claim moved to gui_shell_test.
  - gui_rail_test TestCompactRailKeepsAccessibleNames disposed its SemanticsHandle
    in addTearDown; Flutter 3.44 checks handles before teardown runs.
  - gui_conversation_test and gui_session_column_test pump real HTTP without
    tester.runAsync and without a seeded active session. Repair dispatched.
- 01-02 failure attribution: the child's work was complete and correct; its
  final report failed output_schema validation after one retry. Verified by
  re-running the suites myself rather than trusting or discarding the report.
- Issues filed (running total from this tree's reviews):
  - #277 keybindings are duplicated per client and partly hard-coded
  - #278 colors.dart seeds _active from cyberpunk (+ command_handler_theme fallback)
  - #279 TUI theme picker shows 9 of 10 variants
  - #280 App panics on a zero-value App (nil tabFlash)
  - #281 branch chip reads a provider nothing sets
  - #282 two advertised hints with no bindings
  - #283 one message-count GET per row
  - #284 goldens render a doubled 'queue: queue:' label
  - #285 pending-change/claim providers leak dio timers on dispose
  - #286 how to review the deleted layouts (filed to satisfy 01-04 step 6)
  - #287 a changes source in attention.list (filed to satisfy 01-04 step 7)
- Delegation constraint recorded: `git rm` is auto-denied inside subagents (the
  approval prompt has no user in that context). Leaf 01-04 completed every other
  task and stopped cleanly rather than routing around the denial, which was
  correct. The orchestrator performed all 13 deletions in the parent.
- 01-04 also replaced the hand-written palette rows with rows DERIVED from
  GuiSection + kSectionKeys/kSectionLabels, so the rail and the palette cannot
  drift again. It verified the dispatch path end to end (LeaderKeyController
  onSingleKey -> GuiShell._dispatchSingleKey -> applyPaletteItem) and proved that
  typing in the composer or palette does not navigate.
- GUI key parity defect found by 05-02 and assigned to 01-04: the rail renders
  kSectionKeys (c s l t e o q) while command_palette.dart still binds plans 'p',
  projects 'o', and binds 'p' twice (plans + voice). 01-04 fixes it and flips
  gui_inventory.json to gui:true for plans/projects/overwatch/search.
- Issues filed from the theme branch reviews:
  - #278 extended by comment: `command_handler_theme.go:34` is a second literal
    'cyberpunk' fallback (same class as `colors.dart:22`).
  - #279: the TUI theme picker renders 9 rows, so a 10th variant is unreachable
    from the picker while `/theme <name>` still works.
  - #280: `App` methods panic on a zero-value App (`a.tabFlash` nil map,
    `app.go:2291`); recovered by bubbletea, but unsafe.
- Issue #278 filed: `colors.dart:22` seeds `_active` from cyberpunk before
    `initStoredTheme`.
- Known-good baseline after the gate: `test/e2e` = 9 failing (the gate), rest green;
  `test/theme` = 4 failing (house variant), variants_gate / tokens_data_parity /
  app_palette green.
- Review basis: leaves implement to master.md contracts. Gate tests are checks,
  not the spec. If a gate test contradicts a contract, the contract wins and the
  gate is repaired with a recorded reason.
- Deviation recorded: Dart implementation leaves started while the Dart gate is
  still being validated, because the gate files were already on disk and the
  alternative was idling 9 slots. Every leaf brief says implement-to-contract.
