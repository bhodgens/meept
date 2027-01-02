import 'package:material_ui/material_ui.dart';

import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/widgets/context_drawer.dart'
    show
        ContextTab,
        DrawerChangesTabBody,
        DrawerPlansTabBody,
        contextTabBodyKey;
import '../home/widgets/drawer_branches_tab.dart' show DrawerBranchesTabBody;
import '../home/widgets/drawer_session_tab.dart' show DrawerSessionTabBody;
import '../home/widgets/drawer_trace_tab.dart' show DrawerTraceTabBody;
import 'ios_shell_state.dart' show kIosTouchTarget;

/// Fraction of the screen height the context sheet occupies.
const double kIosContextSheetHeightFactor = 0.84;

/// Opens the iOS context sheet: a modal bottom sheet with a drag handle, a
/// `context` header, a close control and the five [ContextTab] tabs.
///
/// The tab bodies are the shared drawer widgets (no forked tab logic); the
/// sheet only supplies the mobile chrome around them.
Future<void> showIosContextSheet(BuildContext context) {
  return showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (_) => const IosContextSheet(),
  );
}

/// The content of the iOS context bottom sheet.
///
/// Tab selection is local to the sheet (the mobile surface has no persisted
/// drawer tab state): the sheet opens on `session`, and tapping a tab swaps
/// the body for that tab's shared drawer body.
class IosContextSheet extends StatefulWidget {
  const IosContextSheet({super.key});

  @override
  State<IosContextSheet> createState() => _IosContextSheetState();
}

class _IosContextSheetState extends State<IosContextSheet> {
  ContextTab _tab = ContextTab.session;

  void _selectTab(ContextTab tab) {
    if (tab == _tab) return;
    setState(() => _tab = tab);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final height =
        MediaQuery.sizeOf(context).height * kIosContextSheetHeightFactor;
    return Container(
      key: const ValueKey('ios-context-sheet'),
      height: height,
      decoration: BoxDecoration(
        color: palette.background,
        borderRadius: const BorderRadius.vertical(top: Radius.circular(16)),
        border: Border.all(color: palette.border),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _handle(),
          _header(context),
          _tabStrip(),
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(12, 8, 12, 16),
              child: KeyedSubtree(
                key: contextTabBodyKey(_tab),
                child: _bodyFor(_tab),
              ),
            ),
          ),
        ],
      ),
    );
  }

  /// Drag handle pill at the top edge (visual cue for drag-to-dismiss; the
  /// modal bottom sheet's own drag gesture dismisses the route).
  Widget _handle() {
    final palette = CyberpunkColors.active;
    return Center(
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Container(
          key: const ValueKey('ios-context-sheet-handle'),
          width: 36,
          height: 4,
          decoration: BoxDecoration(
            color: palette.border,
            borderRadius: BorderRadius.circular(2),
          ),
        ),
      ),
    );
  }

  /// `context` title plus the close control.
  Widget _header(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 8, 4),
      child: Row(
        children: [
          Expanded(
            child: Text(
              'context',
              key: const ValueKey('ios-context-sheet-title'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.headlineSmall.copyWith(
                color: palette.textPrimary,
                fontSize: 15,
              ),
            ),
          ),
          Semantics(
            button: true,
            label: 'close context sheet',
            child: IconButton(
              key: const ValueKey('ios-context-sheet-close'),
              tooltip: 'close',
              iconSize: 18,
              visualDensity: VisualDensity.standard,
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints.tightFor(
                width: kIosTouchTarget,
                height: kIosTouchTarget,
              ),
              icon: Icon(Icons.close, color: palette.textMuted),
              onPressed: () => Navigator.of(context).maybePop(),
            ),
          ),
        ],
      ),
    );
  }

  /// Horizontal segmented strip of the five [ContextTab] labels.
  Widget _tabStrip() {
    final palette = CyberpunkColors.active;
    return Container(
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.fromLTRB(10, 2, 10, 6),
        child: Row(
          children: [
            for (final tab in ContextTab.values)
              Padding(
                padding: const EdgeInsets.only(right: 4),
                child: _SheetTab(
                  key: ValueKey('ios-context-tab-${tab.name}'),
                  label: tab.name,
                  selected: tab == _tab,
                  onTap: () => _selectTab(tab),
                ),
              ),
          ],
        ),
      ),
    );
  }

  /// The shared drawer body for [tab] — the exact widgets the desktop drawer
  /// renders, so the two surfaces can never drift.
  Widget _bodyFor(ContextTab tab) {
    return switch (tab) {
      ContextTab.session => const DrawerSessionTabBody(),
      // Palette-repaint law: this body reads CyberpunkColors.*, so a const
      // instance would freeze its colours.
      // ignore: prefer_const_constructors
      ContextTab.plans => DrawerPlansTabBody(),
      // Palette-repaint law: this body reads CyberpunkColors.*, so a const
      // instance would freeze its colours.
      // ignore: prefer_const_constructors
      ContextTab.branches => DrawerBranchesTabBody(),
      ContextTab.trace => const DrawerTraceTabBody(),
      // ignore: prefer_const_constructors
      ContextTab.changes => const DrawerChangesTabBody(),
    };
  }
}

/// One segmented tab in the sheet strip. `Material` + `InkWell` give the tap
/// ripple, focus ring, and Enter/Space activation.
class _SheetTab extends StatelessWidget {
  const _SheetTab({
    super.key,
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final foreground = selected ? palette.primary : palette.textMuted;

    return Semantics(
      button: true,
      selected: selected,
      label: label,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(10),
          focusColor: palette.primary.withValues(alpha: 0.12),
          child: Container(
            constraints: const BoxConstraints(minHeight: kIosTouchTarget),
            alignment: Alignment.center,
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 3),
            decoration: BoxDecoration(
              color: selected ? palette.surfaceAlt : null,
              borderRadius: BorderRadius.circular(10),
            ),
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: foreground,
                fontSize: 11,
                fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
              ),
            ),
          ),
        ),
      ),
    );
  }
}
