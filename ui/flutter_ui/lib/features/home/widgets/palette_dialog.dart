// Command palette dialog shell.
//
// Lifted verbatim from `features/home/home_screen.dart` (leaf 01-03 of the
// 20261219-gui-rail-shell tree): `_showCommandPalette` became
// [showCommandPalette]. The item source stays `CommandPalette.defaultItems`;
// the dialog keeps the same title, width and padding, and dispatch is the same
// as before - items carrying a route or page navigate directly, everything else
// is handed to the caller by label.
//
// Leaf 01-04 split that dispatch into [applyPaletteItem] so the shell's
// single-key handler (a bare `l`, `p`, `/` …) runs the exact same code as a
// clicked palette row.
import 'package:flutter/material.dart';
import 'package:go_router/go_router.dart';

import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/command_palette.dart';

/// Apply one palette selection.
///
/// Route items push their route, page items push their screen, and everything
/// else goes to [onDispatch] by label (the section switches, find, new
/// session, edit description, projects). Both entry points — the dialog below
/// and the shell's bare-keystroke handler — call this, so a pressed letter and
/// a clicked row cannot diverge.
void applyPaletteItem(
  CommandPaletteItem item, {
  required GoRouter router,
  required NavigatorState navigator,
  required ValueChanged<String> onDispatch,
}) {
  if (item.route != null) {
    router.push(item.route!);
  } else if (item.page != null) {
    navigator.push(MaterialPageRoute<void>(builder: item.page!));
  } else {
    onDispatch(item.label);
  }
}

/// Open the command palette modal.
///
/// [onPick] receives the label of the picked item for the entries the caller
/// dispatches itself (tab switches, find, new session, edit description,
/// projects). Items carrying a route or page target navigate from here, exactly
/// as the old host screen's default branch did.
void showCommandPalette(
  BuildContext context, {
  required ValueChanged<String> onPick,
}) {
  showDialog<void>(
    context: context,
    builder: (dialogContext) => AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'command palette',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      contentPadding: const EdgeInsets.symmetric(vertical: 8),
      content: SizedBox(
        width: 480,
        child: CommandPalette(
          items: CommandPalette.defaultItems,
          onSelected: (item) {
            // Capture the router and navigator before the pop: the dialog's
            // context is gone once the route is removed.
            final router = GoRouter.of(dialogContext);
            final navigator = Navigator.of(dialogContext);
            navigator.pop();
            applyPaletteItem(
              item,
              router: router,
              navigator: navigator,
              onDispatch: onPick,
            );
          },
        ),
      ),
    ),
  );
}
