/// Overwatch tab shell (leaf 03, OW-C3).
///
/// Two modes driven by selectedProjectProvider:
///  - BOARD: per-project mission cards (placeholder container here; leaf
///    04 replaces it with board_view.dart's real card list).
///  - DRILL: split layout skeleton with three named slot stubs — goal
///    strip (leaf 05 fills via mission_panes.dart), mission detail pane
///    (leaf 05), attention pane (leaf 06 fills via attention_pane.dart).
///
/// Polling is activation-gated exactly like agents_tab.dart's execution
/// runs (Visibility.of — the main window unmounts inactive tabs, the
/// session overlay keeps them alive in an IndexedStack, and a bare test
/// pump reports visible): the notifier arms its 15s timer only while this
/// widget is mounted+visible and releases it on leave/dispose.
library;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart'
    show ProjectScope, activeProjectProvider, projectScopeProvider;
import '../../theme/typography.dart';
import 'attention_combined_provider.dart';
import 'attention_pane.dart';
import 'board_view.dart';
import 'mission_panes.dart';
import 'overwatch_provider.dart';
import 'overwatch_theme.dart';
import '../../theme/colors.dart';

/// The Overwatch tab (routed from `GuiSection.overwatch` in the section body
/// router).
class OverwatchTab extends ConsumerStatefulWidget {
  const OverwatchTab({super.key});

  @override
  ConsumerState<OverwatchTab> createState() => _OverwatchTabState();
}

class _OverwatchTabState extends ConsumerState<OverwatchTab> {
  /// Held instance (not `ref` in dispose — flutter_riverpod 2.x asserts
  /// not-disposed inside every ref member during teardown; same lesson as
  /// agents_tab.dart's _runsNotifier).
  OverwatchNotifier? _notifier;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _syncPolling());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncPolling();
  }

  void _syncPolling() {
    if (!mounted) return;
    final visible = Visibility.of(context);
    // Deferred past the frame: setPollingActive refreshes immediately, and
    // that state write during didChangeDependencies/build would trip
    // riverpod's "modify a provider while building" assert (agents_tab
    // gets away with it only because its refresh is fully async-first).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final notifier = ref.read(overwatchProvider.notifier);
      _notifier = notifier;
      notifier.setPollingActive(visible);
    });
  }

  @override
  void dispose() {
    // Pause, don't kill: the notifier may outlive this widget (other
    // hosts), and re-entry should show cached data instantly.
    _notifier?.setPollingActive(false);
    _notifier = null;
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scope = ref.watch(projectScopeProvider);
    final rawSelected = ref.watch(selectedProjectProvider);
    // B-08 / A-18: the drill is a sub-view of project scope. Switching the
    // top bar to global (or to another project) must not leave the board and
    // attention pinned to the drilled project.
    ref.listen<ProjectScope>(projectScopeProvider, (_, next) {
      if (next == ProjectScope.global) _clearDrill();
    });
    ref.listen<String?>(activeProjectProvider.select((p) => p?.id), (_, next) {
      final drilled = ref.read(selectedProjectProvider);
      if (drilled != null &&
          drilled.isNotEmpty &&
          next != null &&
          next.isNotEmpty &&
          next != drilled) {
        _clearDrill();
      }
    });
    // B-01: an overwatch pick adopts a Project that can lack localPath until
    // the project catalog (watched by the shell top-bar picker and by the
    // tasks section itself) resolves. The tasks section upgrades the
    // placeholder from the catalog it already watches; no fetch is started
    // from overwatch (that would mount the autoDispose provider per tap).
    final selectedProject = scope == ProjectScope.global ? null : rawSelected;
    // The shell root paints the background image once; the tab stays
    // transparent over it (owner ruling 2026-12-25).
    return Container(
      key: const ValueKey('overwatch-tab'),
      color: CyberpunkColors.blackTransparent(0.0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildHeader(context),
          // No tab-level stale banner here: BoardView (board mode) and
          // AttentionPane (drill mode) each render their OWN stale banner
          // with the "showing data from HH:MM" line. A second banner at this
          // level double-painted one error (the 2026-12-25 screenshot shows
          // the same 429 twice: mixed-case tab banner + lower-cased pane
          // banner) with strictly less information.
          Expanded(
            child: selectedProject == null || selectedProject.isEmpty
                ? _buildBoard(context)
                : _DrillScaffold(projectId: selectedProject),
          ),
        ],
      ),
    );
  }

  void _clearDrill() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      if (ref.read(selectedProjectProvider) != null) {
        ref.read(selectedProjectProvider.notifier).state = null;
      }
      ref.read(selectedMissionProvider.notifier).state = null;
    });
  }

  Widget _buildHeader(BuildContext context) {
    // B-06: header asks count the SAME scoped combined queue the board rail
    // and the attention pane count (one count source).
    final queueTotal = ref.watch(combinedAttentionProvider).total;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
      decoration: BoxDecoration(
        color: OverwatchColors.surface,
        border: Border(bottom: BorderSide(color: OverwatchColors.border)),
      ),
      child: Row(
        children: [
          Text(
            'overwatch',
            style: CyberpunkTypography.headlineSmall.copyWith(
              color: OverwatchColors.textPrimary,
            ),
          ),
          const Spacer(),
          if (queueTotal > 0)
            Padding(
              padding: const EdgeInsets.only(right: 12),
              child: Text(
                '$queueTotal asks',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: OverwatchColors.attention,
                ),
              ),
            ),
          IconButton(
            key: const ValueKey('overwatch-refresh'),
            tooltip: 'refresh',
            onPressed: () {
              ref.read(overwatchProvider.notifier).refresh();
            },
            icon: Icon(
              Icons.refresh,
              color: OverwatchColors.textMuted,
              size: 18,
            ),
          ),
        ],
      ),
    );
  }

  /// Board mode: leaf 04's real board surface (project rail + mission grid
  /// + loading/empty/stale states) in the shell's board slot.
  Widget _buildBoard(BuildContext context) {
    return const BoardView();
  }
}

/// Drill mode (leaf 07 composition): back affordance, then MissionPanes
/// (leaf 05 — goal header + GRAPH/COST/VERDICTS tabs) on the left and the
/// AttentionPane (leaf 06 — decision queue) on the right, split per the
/// mockup (detail 2/3, attention 1/3). Board -> drill -> board is driven
/// purely by selectedProjectProvider: mission-card taps write it (via
/// board_view.dart), the back button clears it + selectedMissionProvider.
class _DrillScaffold extends ConsumerWidget {
  final String projectId;

  const _DrillScaffold({required this.projectId});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final state = ref.watch(overwatchProvider);
    final projectName =
        state.resultsByProject[projectId]?.project.name ?? projectId;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        InkWell(
          key: const ValueKey('overwatch-back'),
          onTap: () {
            // Back to the board: clearing the project flips the shell's
            // mode (build() above); the mission selection rides along.
            ref.read(selectedProjectProvider.notifier).state = null;
            ref.read(selectedMissionProvider.notifier).state = null;
          },
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 4),
            child: Row(
              children: [
                Icon(
                  Icons.arrow_back,
                  size: 14,
                  color: OverwatchColors.textMuted,
                ),
                const SizedBox(width: 6),
                Text(
                  'board',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: OverwatchColors.textMuted,
                  ),
                ),
                const SizedBox(width: 10),
                Text(
                  '/ $projectName'.toLowerCase(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: OverwatchColors.textPrimary,
                  ),
                ),
              ],
            ),
          ),
        ),
        Expanded(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Detail: leaf 05's goal header + GRAPH/COST/VERDICTS panes
              // over selectedMissionProvider (the tapped mission card).
              const Expanded(flex: 2, child: MissionPanes()),
              // Attention: leaf 06's decision queue — the single
              // attentionProvider watch site lives inside it (drift rule).
              Expanded(
                child: Container(
                  decoration: BoxDecoration(
                    border: Border(
                      left: BorderSide(color: OverwatchColors.border),
                    ),
                  ),
                  child: const AttentionPane(),
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }
}
