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

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../theme/typography.dart';
import 'overwatch_provider.dart';
import 'overwatch_theme.dart';

/// The Overwatch tab (routed from HomeTab.overwatch in tab_content.dart).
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
    final selectedProject = ref.watch(selectedProjectProvider);
    return Container(
      key: const ValueKey('overwatch-tab'),
      color: OverwatchColors.background,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildHeader(context),
          const _StaleBanner(),
          Expanded(
            child: selectedProject == null || selectedProject.isEmpty
                ? _buildBoard(context)
                : _DrillScaffold(projectId: selectedProject),
          ),
        ],
      ),
    );
  }

  Widget _buildHeader(BuildContext context) {
    final state = ref.watch(overwatchProvider);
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
          if (state.attention.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(right: 12),
              child: Text(
                '${state.attention.length} asks',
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

  /// Board mode: project list. Leaf 04 (board_view.dart) replaces this
  /// placeholder container's internals with the real mission-card grid;
  /// the ValueKey + slot location are part of the shell contract.
  Widget _buildBoard(BuildContext context) {
    final state = ref.watch(overwatchProvider);
    final projectIds = state.resultsByProject.keys.toList()..sort();
    return Center(
      child: Container(
        key: const ValueKey('overwatch-board-slot'),
        child: projectIds.isEmpty
            ? Text(
                state.isLoading ? 'loading projects…' : 'no projects yet',
                style: CyberpunkTypography.bodyMedium.copyWith(
                  color: OverwatchColors.textMuted,
                ),
              )
            : Text(
                '${projectIds.length} projects on board',
                style: CyberpunkTypography.bodyMedium.copyWith(
                  color: OverwatchColors.textPrimary,
                ),
              ),
      ),
    );
  }
}

/// Stale/error banner: the poll keeps the last good data on error (OW-C3),
/// this surfaces that the view may lag the daemon.
class _StaleBanner extends ConsumerWidget {
  const _StaleBanner();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final state = ref.watch(overwatchProvider);
    if (!state.stale || state.error == null) return const SizedBox.shrink();
    return Container(
      key: const ValueKey('overwatch-stale-banner'),
      color: OverwatchColors.staleBanner,
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
      child: Text(
        'stale: ${state.error}',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: OverwatchColors.background,
        ),
      ),
    );
  }
}

/// Drill mode skeleton: goal strip on top, detail + attention panes side by
/// side. Leaves 05 (mission_panes.dart) and 06 (attention_pane.dart) fill
/// the three named slots; the slots stay dumb until then.
class _DrillScaffold extends ConsumerWidget {
  final String projectId;

  const _DrillScaffold({required this.projectId});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final mission = ref.watch(selectedMissionProvider);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Slot: goal strip (leaf 05).
        const _Slot(
          key: ValueKey('overwatch-goal-strip-slot'),
          label: 'goal strip',
        ),
        Expanded(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Slot: mission detail (leaf 05 — GRAPH/COST/VERDICTS panes).
              Expanded(
                flex: 2,
                child: _Slot(
                  key: const ValueKey('overwatch-detail-pane-slot'),
                  label: mission == null
                      ? 'mission detail ($projectId)'
                      : 'mission detail: ${mission.goal.objective}',
                ),
              ),
              // Slot: attention pane (leaf 06 — A/B cards + resolve).
              const Expanded(
                child: _Slot(
                  key: ValueKey('overwatch-attention-pane-slot'),
                  label: 'attention pane',
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }
}

/// Visually inert named slot with a label; 04-06 replace the subtree under
/// the pinned ValueKey while keeping the key (shell-test contract).
class _Slot extends StatelessWidget {
  final String label;

  const _Slot({super.key, required this.label});

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.all(8),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: OverwatchColors.surface,
        border: Border.all(color: OverwatchColors.border),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: OverwatchColors.textMuted,
        ),
      ),
    );
  }
}
