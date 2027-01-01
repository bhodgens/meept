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
import 'package:material_ui/material_ui.dart';
import 'package:go_router/go_router.dart';

import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/command_palette.dart';
import '../tools_dropdown.dart';

/// Apply one palette selection.
///
/// Route items push their route, page items push their screen, and everything
/// else goes to [onDispatch] by label (the section switches, find, new
/// session, edit description, projects). Both entry points — the dialog below
/// and the shell's bare-keystroke handler — call this, so a pressed letter and
/// a clicked row cannot diverge.
///
/// Issue #352 (QA-26): the two former "page" items (`memory review`, `users`)
/// now resolve to registered go_router routes instead of pushing a raw
/// [MaterialPageRoute] with no shared `ToolPanelShell` chrome and no
/// back/Esc control. [palettePageRoutes] is the bridge between the palette's
/// item table (owned by widgets/command_palette.dart) and those routes.
void applyPaletteItem(
  CommandPaletteItem item, {
  required GoRouter router,
  required NavigatorState navigator,
  required ValueChanged<String> onDispatch,
}) {
  final route = paletteRouteFor(item);
  if (route != null) {
    router.push(route);
  } else if (item.page != null) {
    // Fallback for any future page-only item that has no registered route
    // yet. Existing defaultItems page entries are all mapped above.
    navigator.push(MaterialPageRoute<void>(builder: item.page!));
  } else {
    onDispatch(item.label);
  }
}

/// Registered route for the palette items that used to be raw pages.
///
/// Keys are the lowercase palette labels pinned by the palette parity tests
/// (unique across `CommandPalette.defaultItems`). The target mounts the
/// shared [ToolPanelShell] chrome so back/esc and route pop behave like every
/// other tool panel.
///
/// 2026-12-28 (issue #498 / FQ-5): the route strings are resolved through
/// [toolRoutePaths] (the single route resolver) instead of being re-typed
/// here; a tool route rename now touches one map, not two.
///
/// 2026-12-30 (duplicate-surface retirement): `memory review` left this map
/// entirely — the palette item now carries `route: '/overwatch'` itself (the
/// overwatch attention queue; see widgets/command_palette.dart), so the
/// retired MemoryReviewPanel page is no longer reachable from the palette.
final Map<String, String> palettePageRoutes = {
  'users': toolRoutePaths['users']!,
};

/// Resolve the route a palette item should navigate to, or null when the item
/// is host-dispatched or has no registered route.
String? paletteRouteFor(CommandPaletteItem item) {
  final direct = item.route;
  if (direct != null) return direct;
  if (item.page == null) return null;
  return palettePageRoutes[item.label.toLowerCase()];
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
      backgroundColor: CyberpunkColors.active.surface,
      title: Text(
        'command palette',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.active.primary,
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
            // Navigate once the dialog's closing frame has been applied: a
            // synchronous push right after pop trips the navigator lock
            // assertion (the palette item now pushes a go_router route, issue
            // #352).
            WidgetsBinding.instance.addPostFrameCallback((_) {
              applyPaletteItem(
                item,
                router: router,
                navigator: navigator,
                onDispatch: onPick,
              );
            });
          },
        ),
      ),
    ),
  );
}
