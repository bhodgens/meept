# NEXT-STEPS — TUI rail-split shell and the house palette

Proposal only. No code changed in this pass.

Reference designs:
- `sketches/gui-layouts/05-tui-rail-split.html` — the TUI target (rail 4 / column 24 / main / panel 34).
- `sketches/gui-layouts/02-variant-a-rail-split.html` — the chosen GUI shell.

## Status in one line

The TUI has the new four-region geometry. It paints the old chrome inside it.
The palette registry has one grey ladder. The two rail-split sketches use two
other ladders. The colour picker previews a miniature shell, not the layout.

## What I verified

### A. TUI: new geometry, old contents

1. Geometry landed. `internal/tui/layout.go:20-88`. At 132x43 the widths are
   rail 4, column 35, panel 34, main 59. `TestTUILayoutColumns` passes.
2. The "session column" is the old `SidebarModel`.
   `internal/tui/app.go:1060-1064` sets `sidebarWidth = cols.Column`.
   `internal/tui/app.go:3545-3547` renders `a.sidebar.View()` into the column.
   `SidebarModel.View` (`internal/tui/sidebar.go:1071-1190`) draws:
   - a rounded border box with 2 cells of padding (`:1180-1187`),
   - a full-width orange banner with the version string (`:1098-1105`),
   - eight stacked panels: status, agent activity, workers, tasks, plan,
     memory, metrics, activity feed (`:1114-1122`),
   - a braille animation block pinned to the bottom, padded with 4 extra
     rows (`:1150-1160`).
   Content width is `width - 4` (`:1085`). At 25 to 35 cells the box border
   sits directly beside the rail. The view returns `height` lines including
   the border (`:1163-1167`), and `fitRegion` (`app.go:3729-3744`) clips to the
   section height, so the bottom border is cut. The orange banner is the
   widest bright block in the column. This is the "old sidebar occludes".
3. The header is still the old orange bar. `app.go:3710-3715` renders
   `HeaderBar`: background primary, black text. The 05 sketch wants a
   surface-coloured header row with brand, crumb and three chips.
4. No region has a surface fill or a rule. `railView` (`rail.go:54-74`) and
   `panelView` (`panel.go:71-88`) return plain text lines. `styles.go:226-250`
   sets foreground only. Composition is a bare `JoinHorizontal`
   (`app.go:3555-3566`). The sketch fills rail, column header and panel with
   panel grey, and draws a 1-cell rule between panes.
5. Sketch elements with no TUI code: the composer mode row, the stream plan
   box, the session-list column (group, status dot, name, age).
6. The gates cannot catch this. `internal/tui/layout_shell_test.go:28` checks
   widths only. No full-shell golden exists at 132x43. `go test ./internal/tui
   -run 'TestTUILayout|TestShell|TestRail|TestPanel'` is green today.

### B. Theme tokens: one ladder, three mockup ladders

| source | bg | fill 1 | fill 2 | fill 3 / rule | text | muted | dim |
|---|---|---|---|---|---|---|---|
| 05 TUI sketch | `#000` | panel `#0E0E10` | panel2 `#16161A` | rule `#2C2C31` | `#E0E0E0` | `#8A8F98` | `#5C616B` |
| 02 GUI sketch | `#0B0B0C` | sur `#141519` | sur2 `#1D1F25` | sur3 `#262A32`, bd `#2F333D` | `#E8E9EC` | `#9AA1AE` | - |
| 5 other sketches and `theme/tokens.json5` `meept` | `#000000` | surface `#1A1A1A` | surfaceAlt `#2A2A2A` | border `#333333` | `#E0E0E0` | `#8A93A3` | - |

The other sketches are `session-sidebar-top`, `composer-modes`, `collections`,
`session-citizens` and `settings-tools`.

The registry has 19 frozen roles (`theme/tokens.json5:3`, guarded by
`theme/tokens_test.go` and `theme/tokens_gate_test.go`). Six are neutral:
background, surface, surfaceAlt, border, textPrimary, textMuted. There is no
role for a fill lighter than background and darker than surface, no role for
a selected or raised fill, and no text tier below muted. The sketch ladder
cannot be produced by any palette today, in the TUI or in the GUI.

Today's git history shows the palette was tuned against no single reference:
- `8631574f6` (15:52) retuned `meept` to `#101014/#16161C/#2A2A32/#E8E8EC/#8A8A94`.
- `893f59420` (22:38) reverted `meept` to `#1A1A1A/#2A2A2A/#333333/#E0E0E0/#8A93A3`.
Neither set equals the 02 sketch it was meant to match.

### C. GUI: geometry matches 02, paint does not

- Geometry: rail 68, context column 288, drawer 340, top bar 48, footer 32
  (`ui/flutter_ui/lib/features/home/gui_shell.dart:54-93`, `:393-412`).
  This matches the 02 sketch.
- Fonts: `CyberpunkTypography.primaryFont` is `SourceCodePro` and every text
  style uses it (`ui/flutter_ui/lib/theme/typography.dart:6-7`, `:50-69`).
  The 02 sketch uses a sans body (14px/1.55) and mono for crumbs and labels.
- Shape: cards radius 4, buttons radius 2 (`cyberpunk_theme.dart:104`, `:117`).
  The 02 sketch uses 6.
- Effects: `effects.dart:7-27` builds the glow from `CyberpunkColors` getters,
  so the glow follows the active palette. Only two call sites exist:
  `cyberpunk_theme.dart:174` and `:184`.
- Colours: the house `meept` palette is the third row of the table above.
  The 02 sketch's `#0B0B0C/#141519` family cannot render from it.

### D. Colour picker

1. `palette_editor_dialog.dart:26-48` maps 17 preview ids to the 19 roles. A
   tap selects only the first role of the list (`palette_preview.dart:37-47`).
   Roles that only appear as a second entry (backgroundTint, surfaceAlt,
   textPrimary, primaryDark, terminalAmber, terminalGreen) cannot be reached
   by clicking the preview.
2. The preview is a miniature invented shell (`palette_preview.dart:1-60`). It
   is not the 02 layout and no element carries its real on-screen name.
3. `palette_picker.dart:76-80`: the hex field rejects a value without `#`,
   never reformats, and Apply stays disabled (`:167-171`). The field accepts
   typing but does nothing. `HSVColor.fromColor` also loses the hue for greys,
   so the hue slider resets.
4. Repaint on save was fixed today: `colors.dart:65-72` now compares by value,
   not by name.

## Proposal

Four stages. Each stage is independent and can ship alone.

### Stage 1 — Freeze the paint reference (decision, then one small change)

Pick one grey ladder. Keep the 19 roles frozen. Define the missing tiers as a
documented mix of the existing neutral roles. Recommended table:

| tier | formula | `meept` result |
|---|---|---|
| panel | 55% surface over background | `#0E0E0E` |
| panel2 | 55% surfaceAlt over panel | `#17171B` |
| rule | 70% border over background | `#242424` |
| dim | 55% textMuted over panel | `#575D6B` |

The four values land within a few units of the 05 sketch (`#0E0E10`,
`#16161A`, `#2C2C31`, `#5C616B`). They work for all 11 built-in palettes and
user palettes with no new token. Put the table in `theme/tokens.go` and the
Dart mirror, with one test per row.

If the owner instead wants the 02 sketch greys exact, the `meept` palette must
change to the `#0B0B0C` family. That touches the house-variant pins and the
five other sketches. Pick one of the two, not both.

### Stage 2 — TUI chrome (the biggest visible gap)

1. Give rail, column and panel a panel fill. Draw a 1-cell rule between the
   four regions. Column gets a one-line header (title, count), no rounded box.
2. Replace the column's `SidebarModel` with a session-list column model: group
   label, status dot, name, age. This is the model the 05 sketch draws.
3. Relocate the old sidebar's eight panels. Status/metrics are already in the
   status bar and the overwatch view. Plan and changes are already context
   panel tabs. Workers and agent activity belong to the overwatch view. The
   braille viz block is decorative and has no sketch target.
4. Replace the orange header bar with the 05 header line.
5. Add a full-shell golden at 132x43, 96x30 and 80x24 so the gate checks the
   picture, not only the widths.

### Stage 3 — GUI paint (no layout change)

- Sans body with mono labels, per the 02 sketch.
- Radius 6 for cards and panels.
- Surfaces from the Stage 1 ladder.
- Effects: confirm whether the 02 shell wants glow at all. Today it runs on
  dialogs only.

### Stage 4 — Colour picker

1. Replace the miniature preview with the real 02 shell regions, each with a
   visible name: rail, session list, topbar, crumb, search, connection chip,
   main header, composer, drawer tabs, change card, status zones.
2. Let every one of the 19 roles be selectable. A tap selects the element's
   first role; the element shows all its roles and cycles on repeat tap.
3. Show the role name under the pointer.
4. Hex field: accept an optional `#`, 3 or 6 digits, reformat on blur, keep
   the row's other fields in sync.
5. Add a widget test that saves a variant and samples one rendered widget
   colour, so "saved but did not repaint" cannot regress.

## Q1 — grey-reference mockups

Six interactive files under `sketches/palette-compare/`, open `index.html`
first. Each file has the same geometry; only the colours change. The palette
name is printed in a 22px strip at the top of each file. PNGs are in
`sketches/palette-compare/shots/`.

| file | grey reference | bg | panel | panel2 | rule | text | muted | dim |
|---|---|---|---|---|---|---|---|---|
| `tui-a.html`, `gui-a.html` | A: house `meept` today + derived tiers | `#000000` | `#0E0E0E` | `#1D1D1D` | `#242424` | `#E0E0E0` | `#8A93A3` | `#525760` |
| `tui-b.html`, `gui-b.html` | B: 02 rail-split family | `#0B0B0C` | `#141519` | `#1D1F25` | `#2F333D` | `#E8E9EC` | `#9AA1AE` | `#5C6068` |
| `tui-c.html`, `gui-c.html` | C: 05 TUI sketch family | `#000000` | `#0E0E10` | `#16161A` | `#2C2C31` | `#E0E0E0` | `#8A8F98` | `#5C616B` |

What to look for:
- A and C are close. The 05 sketch was drawn on the house neutral ramp with
  two fills darkened. C is A with a slight blue cast and two steps added.
- B is the 02 sketch family: the background is not pure black (`#0B0B0C`), the
  fills are cooler (`#141519`, `#1D1F25`), the rules are brighter
  (`#2F333D`), and the status accents move (`#00D9A0`, `#FFC44D`, `#FF4D72`,
  `#59A6FF`).
- The `gui-b.html` file uses the 02 `--sur3` value `#262A32` as drawn. The
  registry has six neutral roles and the 02 sketch has seven steps, so under
  the derived-tier plan that seventh step becomes a derived hover tier.

## Q2 — why derive tiers instead of adding roles

Reasons for the derived-tier default (2a):
1. The 19 roles are frozen in three places: `theme/tokens_test.go`,
   `theme/tokens_gate_test.go`, and the Dart mirror parity and house-variant
   tests. `colors.dart:9` states about 1,100 Dart call sites compile against
   the frozen member names.
2. Adding roles to the registry (2b) requires four new hex values for each of
   the 11 built-in palettes. Each new value needs a contrast check against the
   beds it sits on; the gate tests compute those ratios.
3. User theme files under `~/.meept/theme.json5` validate the full role set
   (`theme/user.go`). A 19-role user file would become invalid or need a
   migration.
4. A derived ladder works for every existing palette, every user palette and
   every future palette at no extra data. With 2b a palette that omits the new
   roles has no ladder.

Cost of the derived default, stated plainly: hand-picked values cannot be
reproduced exactly. The 05 rule `#2C2C31` and the 02 `sur3` `#262A32` are
hand-picked. The mixes land within about three to six hex units. If the owner
wants exact control of those two steps, 2b is the only exact path.

## Q3 — the sidebar, its panels, and the braille block

- The old sidebar is `SidebarModel` (`internal/tui/sidebar.go`). It toggles
  with `ctrl+x y` (default key `y`, `config.go:144`). Today the same widget is
  rendered as the shell's "session column" (`app.go:3545`). Deleting the
  sidebar deletes the column's current content.
- The braille block is `internal/tui/viz`, an animated braille-art widget
  pinned to the bottom of the old sidebar (`sidebar.go:167`, `:280-283`). The
  `sidebar.txt` golden shows it on lines 19 to 24. It is decoration only. It
  reacts to bus events and shows no data.
- Proposal: delete `SidebarModel` and the viz. Make the column the session
  list from the 05 sketch. Every datum the old sidebar showed already has a
  view or a shell zone:

| sidebar panel | data | exists today at |
|---|---|---|
| status | connection, uptime, agents, tasks | status bar left zone (`app.go:3839`), agents view, tasks view |
| agent activity, workers | live agents | agents view, overwatch view |
| tasks | task list | tasks view |
| plan | plan state | plans view, context panel plan tab (`panel.go:119`) |
| recent memory | memory | memory view |
| metrics | queue depth, token sparkline | queue view |
| activity feed | bus events | activity view |
| viz | decoration | none |

Question 3 therefore reduces to: confirm that the sidebar and the viz are
deleted with no replacement.

## TUI drift from the GUI (new finding)

1. The TUI rail still has seven sections including a separate `sessions`
   (`internal/tui/rail.go:41-49`) and still binds `s` (`config.go:219`).
2. The GUI retired the sessions section on 2026-12-27 (`a87bef438`). The chat
   section is labelled `sessions`, key `s` is unbound, and the rail is chat,
   plans, tasks, agents, overwatch, queue, automations
   (`ui/flutter_ui/lib/core/gui_section.dart:24-38`, `:52-71`). The TUI has no
   automations view, recorded as a deviation at `gui_section.dart:73-80`.
3. Why the drift happened:
   - The TUI contract predates the GUI change. `plans/20261219-gui-rail-shell/
     05-tui/orchestrator.md` TUI-C2 lists `s sessions`, and the TUI test gate
     `05-tui/00T-tui-gate.md` section 2 requires exactly the seven old
     sections. The TUI test gate pins the stale model.
   - TUI-C1 specified column widths and the side flip only, never the column
     contents. Leaf 05-01 reused `a.sidebar.View()` and still passed the gate.
   - The shared parity manifest covers palette rows, shortcuts and status
     elements only (`internal/tui/testdata/gui_inventory.json`: 19 palette
     rows, 8 shortcuts, 5 status elements). It has no sections, no shell
     regions and no column contents. `internal/tui/parity_test.go:13-22`
     records that the manifest is hand-maintained because the GUI has no Go
     test runner.
4. Fix: add rail sections (id, order, label, key), shell regions and column
   contents to the shared manifest. Pin the TUI with a Go test and the GUI with
   a Dart test that reads the same file (the pattern exists:
   `ui/flutter_ui/test/features/home/tools_directory_test.dart:72`). Update
   the TUI contract and gate in the same change.

## Decisions

Owner ruling (2026-12-30): palette C becomes the `meept` house variant; palette
B becomes the `meept-lite` theme.

| # | question | options | recommendation |
|---|---|---|---|
| 1 | which grey reference becomes the house standard | a A house + derived; b B 02 family; c C 05 family | a or c: answered as **C for `meept`** |
| 2 | where do the missing grey tiers come from | a derive from the six neutral roles; b add roles to the registry | **2a**. Under C only two values are missing: `dim` and the hover rule. C's six roles are exactly the 05 panel, panel2 and rule. |
| 3 | confirm: delete `SidebarModel` and the viz, make the column the session list | yes or no | **yes**. Every sidebar datum has an existing view. |
| 4 | work order | a TUI wave first (column, section merge, manifest), then GUI paint, then picker; b palette first | **4a**. The palette change is mechanical; the TUI is the user-visible gap. |

Open question from the ruling: `meept-lite` is the minimal CLI client
(`cmd/meept-lite`, its own 256-colour palette at
`internal/sharedclient/colors.go`). The token registry has no `meept-lite`
variant; its second house variant is `meept-clean` (byte-identical twin of
`meept`, no background image, pinned by `TestMeeptCleanDuplicatesMeept`).
Two readings to confirm:
- (i) palette B paints the meept-lite CLIENT (`internal/sharedclient/colors.go`
  converted to nearest 256-colour values), and `meept-clean` stays a C twin.
- (ii) a new registry variant named `meept-lite` carries B, and the client
  reads it.

Contrast check on the chosen ladders (WCAG 2.x, computed):

| pair | C (`meept`) | B (`meept-lite`) |
|---|---|---|
| textPrimary on surface | 14.61 | 15.03 |
| textMuted on surface | 5.94 | 7.02 |
| textMuted on surfaceAlt | 5.55 | 6.34 |
| primary on surface | 6.57 | 6.21 |
| error on surfaceAlt | 5.08 | 5.14 |
| success on surface | 14.59 | 9.93 |
| warning on surfaceAlt | 11.93 | 10.40 |
| info on surfaceAlt | 9.49 | 6.53 |
| border on background | 1.51 | 1.56 |
| dim on surface | 3.10 | 2.89 |

All body-text pairs pass 4.5:1. `border` fails the 3:1 non-text rule in both
ladders; it is a decorative rule, not a control boundary. `dim` is below 4.5:1
in both; it may only carry non-essential hint text.


## Executed 2026-12-31 - plan 20261231-rail-shell-theme-parity

Status: all 17 leaves + 2 follow-ups implemented and committed on branch
`plan/rail-shell-theme-parity` in worktree `.hermes/worktrees/rail-shell-theme`.
NOT merged to main yet: the primary checkout on main has another session's
uncommitted WIP touching the same files (docs/configuration/theming.md,
docs/workflows/tui.md, e2e/suites/tui-flows/, docs/generated/llms-readme-full.txt).

Commits on the branch:

    4aa20750f test(theme,tui,gui): RED gate tests for plan 20261231-rail-shell-theme-parity
    7b6b49586 feat(theme): palette C for meept/meept-clean, palette B for meept-lite, derived neutral tiers
    74a9415d6 feat(tui): rail shell parity - 6-row rail, session column, sidebar removed, surface paint
    70168b5aa feat(gui): sans body typography, radius 6, real-shell palette preview, hex picker
    a087a761c docs(sketches): repaint six house sketches to palette C; plan tree
    ae54e7bd9 docs(plan): mark leaves complete

Gates run at the branch tip (worktree):

- `go build ./...` clean
- `go test ./theme/ ./internal/sharedclient/` ok (MEEPT_HOME unset: theme tests isolate HOME)
- `MEEPT_HOME=$(mktemp -d) go test ./internal/tui/ -count=1` ok (41s)
- `go vet -tags e2e ./e2e/...` clean; `go test -tags e2e ./e2e/suites/tui-flows/` ok (47s, with temp MEEPT_HOME)
- `dart format --set-exit-if-changed lib test` clean; `flutter analyze` 6 pre-existing infos in test/e2e only
- `flutter test test/theme test/features/settings test/features/home/parity_manifest_sections_test.dart test/features/home/tools_directory_test.dart` 189 pass
- `flutter test test/qa/shell_navigation_qa_test.dart test/e2e/surface_coverage_test.dart` 50 pass
- `make docs-check` clean

Merge runbook (run when the primary checkout is clean, from /Users/caimlas/git/meept):

    git merge plan/rail-shell-theme-parity          # resolve drift on theming.md/tui.md/llms-readme
    go run ./cmd/llmdoc -output docs/generated/llms-readme-full.txt
    make docs-check
    go build ./... && go test ./theme/ ./internal/sharedclient/
    MEEPT_HOME=$(mktemp -d) go test ./internal/tui/ -count=1
    cd ui/flutter_ui && flutter test test/theme test/features/settings test/features/home
    git worktree remove .hermes/worktrees/rail-shell-theme && git worktree prune
    git branch -d plan/rail-shell-theme-parity

Open observations from execution (not fixed in this tree):

1. TUI collections lane lost its surface: the sessions view was its only render
   path; `internal/tui/models/collections.go` lane/dialog logic is now dead and
   `e2e/manifest.json` no longer lists `tui-collections-01`. The GUI still has
   the lane; TUI/GUI parity gap. Needs an owner ruling (new TUI surface or
   accept GUI-only with a deviation entry).
2. `SidebarConfig` / `Rendering.SidebarAnimation` remain readable config knobs
   with no TUI consumer (`internal/configui` still edits them).
3. `events.go` MetricsCollector and EventStream.RecentEvents lost their only
   consumer with the sidebar deletion; watch the deadcode baseline.
4. The TUI shell header renders the session UUID when the session has no name.
5. InputDecoration theme borders stay at radius 2 (not part of the C8 radius
   contract).
6. This machine's `~/.meept/theme.json5` overrides the built-in `meept` variant;
   update or delete it to see palette C locally.
