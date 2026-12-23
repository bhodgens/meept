# deleted gui layouts: how to review them, and how to recover them

issue #286. the gui-rail-shell consolidation deleted the legacy shells and the
layout previews. the files are gone from `main`, but git history still holds
every one. this page shows how to read them and how to bring one back.

## what was deleted

one commit removed all of it: `178da2442`
("feat(gui): leaf 01-04 - legacy shells deleted, GUI keys derived from the
section model", 2026-12-19). its parent `c0855fee5` is the last tree that
contains every deleted file.

| deleted path | replaced by |
|---|---|
| `ui/flutter_ui/lib/features/home/home_screen.dart` | `GuiShell` + rail + top bar + footer |
| `ui/flutter_ui/lib/features/home/sidebar_home_screen.dart` | `features/home/widgets/session_column.dart` |
| `ui/flutter_ui/lib/layouts/layout_1_classic_sidebar.dart` | nothing — was never reachable from the app |
| `ui/flutter_ui/lib/layouts/layout_2_bottom_nav.dart` | nothing — was never reachable from the app |
| `ui/flutter_ui/lib/layouts/layout_3_radial_hub.dart` | nothing — was never reachable from the app |
| `ui/flutter_ui/lib/layouts/layout_4_top_tabs_panels.dart` | nothing — was never reachable from the app |
| `ui/flutter_ui/lib/layouts/layout_5_grid_dashboard.dart` | nothing — was never reachable from the app |
| `ui/flutter_ui/lib/main_layout_preview.dart` | nothing — dev-only preview entry point |

also deleted in the same commit, and covered by the same recipes:
`providers/tab_activation_provider.dart`, `widgets/tab_bar.dart`, and the
tests `test/e2e/overwatch_tab_order_test.dart`,
`test/features/home/sidebar_guarded_navigation_test.dart`,
`test/layouts/layouts_smoke_test.dart`.

the five `layouts/layout_N_*.dart` files date from `fb56fbdd2`
("feat(flutter): sidebar home screen, layout previews, session info overlay",
2026-07-09). they were only ever reachable through
`main_layout_preview.dart`, run directly as a flutter target:

```
flutter run -d macos --target=lib/main_layout_preview.dart
```

of the two legacy shells, only the rail-shell side (variant a) was kept; the
sidebar home screen was the variant that lost the comparison.

## how to review them today

all recipes use `178da2442^` — the last tree holding the files. substitute
any path from the table above.

read one file in the pager:

```
git show 178da2442^:ui/flutter_ui/lib/features/home/home_screen.dart
```

read the sidebar variant:

```
git show 178da2442^:ui/flutter_ui/lib/features/home/sidebar_home_screen.dart
```

read one of the five preview layouts:

```
git show 178da2442^:ui/flutter_ui/lib/layouts/layout_3_radial_hub.dart
```

diff a deleted file against its current replacement:

```
git diff 178da2442^:ui/flutter_ui/lib/features/home/home_screen.dart \
         HEAD:ui/flutter_ui/lib/features/home/gui_shell.dart
```

list everything that existed in the deleted trees:

```
git ls-tree -r --name-only 178da2442^:ui/flutter_ui/lib/layouts
git ls-tree -r --name-only 178da2442^:ui/flutter_ui/lib/features/home
```

find any other commit that touched (or deleted) a given path:

```
git log --oneline --all --follow -- ui/flutter_ui/lib/layouts/layout_1_classic_sidebar.dart
git log --oneline --all --diff-filter=D -- ui/flutter_ui/lib/features/home/
```

no-code visual comparison, without touching git: the html reconstructions in
`sketches/gui-layouts/` (open `01-current.html` in a browser;
`shots/01-current.png` for a screenshot) and `sketches/mission-control/`.

## how to recover a layout

recover into a scratch branch, never onto `main` directly — the current
`GuiShell` section model is the only supported shell, and a restored layout
will not compile against it unmodified.

```
# 1. branch off main
git switch -c scratch/layout-3

# 2. bring the file (and its preview entry point) back
git checkout 178da2442^ -- ui/flutter_ui/lib/layouts/layout_3_radial_hub.dart \
                            ui/flutter_ui/lib/main_layout_preview.dart

# 3. run it the way it was meant to run
flutter run -d macos --target=lib/main_layout_preview.dart
```

adapting a layout to the current shell: the deleted files predate the
`GuiShell` section model. `gui_shell.dart` drives every section from a
`GuiSection` declaration list (rail order = declaration order; section keys
are derived, not hard-coded — see `docs/workflows/flutter_gui.md`, "shell"
section). to port a variant look:

1. keep the layout's body/column composition as a widget.
2. wrap it in `GuiShell` and register it as a new section or a dev-only
   route — do not reintroduce a second top-level shell; the repo enforces
   exactly one (`docs/workflows/flutter_gui.md`: "there is exactly ONE
   shell").
3. derive any menu/rail keys from the section model the way the live
   sections do.

for the sidebar variant specifically, the session list already has a
supported successor: `features/home/widgets/session_column.dart`. prefer
extending that over restoring `sidebar_home_screen.dart`.

## what replaced them

one shell, `lib/features/home/gui_shell.dart`: a 68px rail (44px icon-only
under 720 tall), top bar, per-section body, context column, footer. sections
come from `section_content.dart`; rail letters and gui key bindings are
derived from the section list. full details live in
`docs/workflows/flutter_gui.md` (shell, rail, and section-model sections).
