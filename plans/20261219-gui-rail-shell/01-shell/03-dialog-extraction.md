# Leaf 01-03 — Dialog extraction from the old shell

## DISPATCH INSTRUCTION

Implementer: lift the four dialogs and the connection indicator out of
`home_screen.dart` into their own widget files, so leaf 04 can delete the shell
without losing behaviour. Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 01)
- Scope: `features/home/home_screen.dart` becomes a thin file; three new widgets.
- Dependencies: leaf 01-01 (`GuiShell` exists to host them).
- Estimated context: 40K.

## Goal

Lift the palette, help and connection dialogs out of the old shell so it can be deleted safely.

**Budget:** 20 min wall | 60 tool calls | thinking tier: low

## Tasks

### 1. Move the connection indicator

`home_screen.dart:24-97` holds `_ConnectionDetailsDialog`; `:104-189` holds
`_ConnectionDot`. Move both into
`ui/flutter_ui/lib/features/home/widgets/connection_status.dart` as
`ConnectionStatusButton` and `ConnectionDetailsDialog` (drop the leading
underscore). Keep the popup menu items verbatim: `details`, `disconnect`,
`reconnect`.

### 2. Move the help dialog

`home_screen.dart:606-680` holds `_showHelpDialog` and `_buildHelpRow`. Move to
`ui/flutter_ui/lib/features/home/widgets/help_dialog.dart` as
`showShortcutHelp(BuildContext)`. Keep the seven shortcut rows and the
`ctrl = cmd on mac` note verbatim.

### 3. Move the command palette dialog

`home_screen.dart:517-595` holds `_showCommandPalette` plus
`_handlePaletteSelection`. Move the dialog shell to
`ui/flutter_ui/lib/features/home/widgets/palette_dialog.dart` as
`showCommandPalette(BuildContext, {required ValueChanged<String> onPick})`.
Keep `CommandPalette.defaultItems` as the item source.

### 4. Rewire the shell

`GuiTopBar.onConnectionTap` calls `showConnectionStatus(context)`.
`GuiShell` binds `onSearch` to `showCommandPalette`, and the `?` key to
`showShortcutHelp`. No new strings.

### 5. Reduce home_screen.dart

After the moves, `home_screen.dart` keeps ONLY the `_HomeScreenState` body that
branch leaf 02 is replacing. Add a `// DEPRECATED: deleted by leaf 04` header so
leaf 04 knows the file is disposable.

## Interface Contract

Exposes `ConnectionStatusButton`, `ConnectionDetailsDialog`,
`showShortcutHelp(BuildContext)`, `showCommandPalette(BuildContext, {ValueChanged<String> onPick})`.
Consumes nothing new from siblings.

## Self-Verification Checklist

- [ ] `flutter analyze` clean.
- [ ] `flutter test test/e2e/gui_flows_test.dart` green.
- [ ] Connection popup still offers details / disconnect / reconnect.
- [ ] Help dialog lists all seven shortcuts.
- [ ] Palette filters and Enter still dispatch.
- [ ] No duplicate class names remain in `home_screen.dart`.

## Review Checklist

- [ ] Behaviour identical to before the move (same menu items, same strings).
- [ ] No copy-paste drift in the shortcut table.
- [ ] No `info` role introduced.
- [ ] New files carry doc comments explaining their origin.

## Do NOT commit

Report moved symbols, test output, and any behaviour you could not preserve.
