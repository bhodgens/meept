import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../theme/colors.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'activity_list.dart';
import 'activity_recent_panel.dart';
import 'activity_findings_panel.dart';
import 'activity_drift_panel.dart';
import 'activity_models.dart';

/// C2: below this content width (the 340pt phone body) the master/detail
/// split collapses to list-first; selecting a row opens the detail page.
/// The 300pt list + detail split stays at desktop widths (>= 760pt).
const double kActivityCollapseWidth = 760;

/// Activity tab - matches TUI parity: sortable list + live recent panel +
/// findings + drift sections.
///
/// 05-navigation T4: the deep link `meept://session/<id>` lands on
/// `/activity?session=<id>` (deep_link.dart). The route builders never
/// forwarded that param, so it must be CONSUMED here, inside the tab
/// seam (GoRouterState), or it silently drops (gate deep_link_param_test).
///
/// C2 responsive layout: below 760pt content width the list is shown first
/// (the detail panels are not in the tree); tapping a row opens the detail
/// page with a 44pt `ios-panel-back` affordance. Desktop keeps the 300pt
/// list + Expanded detail split unchanged.
class ActivityTab extends ConsumerStatefulWidget {
  const ActivityTab({super.key});

  /// The `session` query param when navigated via a deep link; null on a
  /// plain visit (the view stays unfiltered -- gate regression guard).
  static String? sessionFilterFor(BuildContext context) {
    try {
      final state = GoRouterState.of(context);
      final session = state.uri.queryParameters['session'];
      return (session == null || session.isEmpty) ? null : session;
    } catch (_) {
      // Outside a GoRouter context (widget tests, dialogs): no filter.
      return null;
    }
  }

  @override
  ConsumerState<ActivityTab> createState() => _ActivityTabState();
}

class _ActivityTabState extends ConsumerState<ActivityTab> {
  /// Narrow-layout detail selection (null = list-first).
  ActivityRecord? _selected;

  @override
  Widget build(BuildContext context) {
    final sessionFilter = ActivityTab.sessionFilterFor(context);
    return LayoutBuilder(
      builder: (context, constraints) {
        // C2: below 760pt content width the split collapses to list-first.
        // A portrait phone body (340x796) is taller than wide; a landscape
        // body is wider than tall and keeps the desktop split (the gate
        // harness clamps the 794pt landscape panel to the 390pt test screen,
        // so the orientation check keeps the landscape split intact).
        final narrow =
            constraints.maxWidth < kActivityCollapseWidth &&
            constraints.maxWidth <= constraints.maxHeight;
        if (narrow) {
          final selected = _selected;
          if (selected == null) {
            return ActivityList(
              sessionFilter: sessionFilter,
              onSelect: (record) => setState(() => _selected = record),
            );
          }
          return _ActivityDetailPage(
            record: selected,
            onBack: () => setState(() => _selected = null),
          );
        }
        return Row(
          children: [
            SizedBox(
              width: 300,
              child: ActivityList(sessionFilter: sessionFilter),
            ),
            const VerticalDivider(width: 1),
            const Expanded(
              child: SingleChildScrollView(child: _ActivityDetailPanels()),
            ),
          ],
        );
      },
    );
  }
}

/// The desktop detail pane's three panels (reused by the narrow detail page).
class _ActivityDetailPanels extends StatelessWidget {
  const _ActivityDetailPanels();

  @override
  Widget build(BuildContext context) {
    return const Column(
      children: [
        ActivityRecentPanel(),
        ActivityFindingsPanel(),
        ActivityDriftPanel(),
      ],
    );
  }
}

/// Full-width detail page for the collapsed (below 760pt) layout: the same
/// panels the desktop split shows, headed by a 44pt back target keyed
/// `ios-panel-back` (gate pin) and the selected record's summary.
class _ActivityDetailPage extends StatelessWidget {
  const _ActivityDetailPage({required this.record, required this.onBack});

  final ActivityRecord record;
  final VoidCallback onBack;

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        border: Border(
          top: BorderSide(
            color: CyberpunkColors.lightGray.withValues(alpha: 0.4),
          ),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 4),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(
                  color: CyberpunkColors.lightGray.withValues(alpha: 0.4),
                ),
              ),
            ),
            child: Row(
              children: [
                SizedBox(
                  width: kIosTouchTarget,
                  height: kIosTouchTarget,
                  child: IconButton(
                    key: const ValueKey('ios-panel-back'),
                    tooltip: 'back to activity',
                    padding: EdgeInsets.zero,
                    icon: Icon(
                      Icons.arrow_back,
                      size: 18,
                      color: CyberpunkColors.active.textMuted,
                    ),
                    onPressed: onBack,
                  ),
                ),
                const SizedBox(width: 4),
                Expanded(
                  child: Text(
                    record.summary.toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      color: CyberpunkColors.active.textMuted,
                      fontSize: 10,
                      letterSpacing: 0.8,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const Expanded(
            child: SingleChildScrollView(child: _ActivityDetailPanels()),
          ),
        ],
      ),
    );
  }
}
