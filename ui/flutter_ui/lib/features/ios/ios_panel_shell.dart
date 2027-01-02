// C3: iOS chrome for non-rail desktop routes.
//
// Every desktop route that is not a rail section (/tools, /tools/<panel>,
// /kanban, /activity, /intake, /automations/detail) mounts inside the iOS
// shell on iOS: the compact 50pt rail stays visible, a back affordance keyed
// `ios-panel-back` (>=44pt, `kIosTouchTarget`) pops or returns to a rail
// section, and the panel body renders in the 340/794pt body. The desktop
// rendering is never touched: `IosPanelShell` is only constructed on iOS.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/gui_section.dart';
import '../home/tools_dropdown.dart' show toolReturnPathProvider;
import 'ios_shell.dart';

/// iOS panel chrome: [IosShell] with a back affordance and an ellipsizing
/// [title] over [child].
class IosPanelShell extends ConsumerWidget {
  const IosPanelShell({
    super.key,
    required this.title,
    required this.child,
    this.onBack,
  });

  /// Lowercase panel title shown in the iOS top bar (ellipsized).
  final String title;

  /// Panel body.
  final Widget child;

  /// Optional custom back handler; defaults to popping the route, or going to
  /// the remembered rail section when the panel route is the only entry
  /// (deep link / restored location).
  final VoidCallback? onBack;

  void _defaultBack(BuildContext context, WidgetRef ref) {
    final router = GoRouter.maybeOf(context);
    if (router == null) return;
    if (router.canPop()) {
      router.pop();
      return;
    }
    final remembered = ref.read(toolReturnPathProvider);
    final target =
        remembered != null && kSectionRoutes.values.contains(remembered)
        ? remembered
        : kSectionRoutes[GuiSection.chat]!;
    router.go(target);
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final back = onBack;
    return IosShell.panel(
      panelTitle: title,
      panelChild: child,
      onPanelBack: back ?? () => _defaultBack(context, ref),
    );
  }
}
