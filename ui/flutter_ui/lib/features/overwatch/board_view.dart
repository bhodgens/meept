/// Overwatch project board + mission card grid (leaf 04, F4).
///
/// Board mode of the shell (leaf 03's `overwatch-board-slot`): a project
/// rail (ALL bucket + one card per project: status dot, name, mode badge,
/// mission count, asks count, $ total) over a wrapping grid of MissionCards
/// for the rail selection. Anatomy mirrors the mockup top-tab strip
/// (sketches/mission-control/mission-commander/index.html): state dot,
/// objective, employee, rounds started/max, cost rollup, amber asks badge.
///
/// Selection contract (frozen surface from leaf 03):
///  * the board's project scope follows the app-wide project scope
///    ([overwatchScopeProjectIdProvider]); a project-card tap writes
///    [activeProjectProvider] so the whole shell agrees, while the ALL
///    bucket flips the app-wide scope to global (no local mirror — B-16);
///  - mission-card tap writes selectedProjectProvider + selectedMission-
///    Provider (plus the app-wide project), which is what flips the shell
///    into drill mode (leaf 05's panes take over there);
///  - asks badges: the mission grid + header + ALL bucket count the scoped
///    combined attention queue the attention pane shows (B-06: never a second
///    count path), while each per-PROJECT rail card counts its own rows of the
///    UNFILTERED attention feed so other projects never read `0 asks` (R1-04).
///
/// Theme: OverwatchColors getters only — zero literal hex colors (the
/// test/e2e/overwatch_no_hex_test.dart gate scans this file). All UI text
/// lowercase per repo convention.
library;

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart' as intl;

import '../../providers/providers.dart' show ProjectScope, projectScopeProvider;
import '../../theme/typography.dart';
import '../../widgets/loading.dart' show LoadBar;
import 'attention_combined_provider.dart';
import 'overwatch_models.dart';
import 'overwatch_provider.dart';
import 'overwatch_theme.dart';

/// Width of one mission card in the auto-wrapping grid (mockup: generous
/// negative space, minimalist frame).
const double _missionCardWidth = 264;

/// Board surface: project rail + mission grid + loading/empty/stale states.
/// Leaf 07 swaps this into overwatch_tab.dart's `overwatch-board-slot`.
class BoardView extends ConsumerStatefulWidget {
  const BoardView({super.key});

  @override
  ConsumerState<BoardView> createState() => _BoardViewState();
}

class _BoardViewState extends ConsumerState<BoardView> {
  /// Keyboard cursor over the visible mission grid (footer hint:
  /// `j/k navigate · enter select`). -1 = nothing selected yet.
  final FocusNode _focusNode = FocusNode(debugLabel: 'overwatch-board');
  int _cursor = -1;

  /// Wall clock of the last fully-successful poll, updated via ref.listen —
  /// drives the stale banner's "showing data from HH:MM" line (T3) without
  /// touching the frozen provider state shape.
  DateTime? _lastGoodAt;

  static final intl.DateFormat _clock = intl.DateFormat('HH:mm');

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _focusNode.requestFocus();
    });
  }

  @override
  void dispose() {
    _focusNode.dispose();
    super.dispose();
  }

  void _enterDrill(_MissionEntry entry) {
    final result = ref
        .read(overwatchProvider)
        .resultsByProject[entry.projectId];
    // R1-01 (bughunt 2026-12-31 iter-2): entering a drill from the ALL ("all
    // projects") view must leave global scope — the shared helper switches
    // projectScopeProvider to project and adopts the project, so the drill
    // actually opens instead of being forced back to the board.
    enterOverwatchDrill(
      ref,
      projectId: entry.projectId,
      name: result?.project.name,
      mode: result?.project.mode ?? '',
      status: result?.project.status ?? 'active',
      mission: entry.mission,
    );
  }

  /// Footer hint parity: j/k and the arrow keys move the mission card cursor,
  /// enter opens the selected mission (board -> drill handoff).
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent || !node.hasFocus) {
      return KeyEventResult.ignored;
    }
    final state = ref.read(overwatchProvider);
    final projectIds = state.resultsByProject.keys.toList()..sort();
    final scoped = _scopedMissions(
      projectIds,
      state,
      ref.read(overwatchScopeProjectIdProvider) ?? '',
    );
    if (scoped.isEmpty) return KeyEventResult.ignored;
    final key = event.logicalKey;
    final down =
        key == LogicalKeyboardKey.arrowDown || key == LogicalKeyboardKey.keyJ;
    final up =
        key == LogicalKeyboardKey.arrowUp || key == LogicalKeyboardKey.keyK;
    final select =
        key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter;
    if (!down && !up && !select) return KeyEventResult.ignored;

    final clamped = _cursor.clamp(0, scoped.length - 1);
    final current = _cursor < 0 ? -1 : clamped;
    final int next;
    if (down) {
      next = current < 0 ? 0 : (current + 1).clamp(0, scoped.length - 1);
    } else if (up) {
      next = current < 0 ? 0 : (current - 1).clamp(0, scoped.length - 1);
    } else {
      next = current < 0 ? 0 : current;
    }
    setState(() => _cursor = next);
    if (select) _enterDrill(scoped[next]);
    return KeyEventResult.handled;
  }

  /// Visible mission grid rows: scoped by the overwatch project scope
  /// ('' = ALL local view), unassigned last.
  List<_MissionEntry> _scopedMissions(
    List<String> projectIds,
    OverwatchState state,
    String scopeProjectId,
  ) {
    final scoped = <_MissionEntry>[];
    for (final id in projectIds) {
      if (scopeProjectId.isNotEmpty && id != scopeProjectId) continue;
      for (final mission in state.resultsByProject[id]!.missions) {
        scoped.add(_MissionEntry(id, mission));
      }
    }
    // Unassigned missions (no employee bound) sort to the end of any view.
    scoped.sort((a, b) {
      final au = a.mission.goal.employeeId.isEmpty ? 1 : 0;
      final bu = b.mission.goal.employeeId.isEmpty ? 1 : 0;
      if (au != bu) return au.compareTo(bu);
      return a.goalId.compareTo(b.goalId);
    });
    return scoped;
  }

  @override
  Widget build(BuildContext context) {
    // Wall-clock of the last fully-successful poll. ref.listen lives in
    // build() (flutter_riverpod 2.x asserts it there) — drives the stale
    // banner's "showing data from HH:MM" line (T3) without touching the
    // frozen provider state shape.
    ref.listen(overwatchProvider, (_, next) {
      if (!next.stale &&
          next.error == null &&
          next.resultsByProject.isNotEmpty &&
          _lastGoodAt == null) {
        setState(() => _lastGoodAt = DateTime.now());
      }
    });
    final state = ref.watch(overwatchProvider);
    // Board counts read the SAME scoped combined attention queue the header
    // and the attention pane count (B-06: one count source, never a second
    // query path). Feed rows keep their project/goal ids for per-card and
    // per-mission badges; the ALL bucket counts the whole scoped queue.
    final queue = ref.watch(combinedAttentionProvider).rows;
    final scopeProjectId = ref.watch(overwatchScopeProjectIdProvider) ?? '';

    final projectIds = state.resultsByProject.keys.toList()..sort();

    return Focus(
      focusNode: _focusNode,
      onKeyEvent: _handleKey,
      child: Container(
        key: const ValueKey('overwatch-board-view'),
        color: OverwatchColors.background,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            // Refresh-in-place marker: a poll over existing data paints the
            // thin bar instead of blanking or freezing the board (owner ask:
            // explicit in-flight states on every fetch-driven surface).
            // ignore: prefer_const_constructors
            if (state.isLoading && projectIds.isNotEmpty) LoadBar(),
            if (state.stale && state.error != null) _staleBanner(state),
            Expanded(
              child: projectIds.isEmpty
                  ? _emptyOrLoading(state)
                  : Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        _rail(projectIds, state, queue, scopeProjectId),
                        Expanded(
                          child: _grid(
                            projectIds,
                            state,
                            queue,
                            scopeProjectId,
                          ),
                        ),
                      ],
                    ),
            ),
          ],
        ),
      ),
    );
  }

  // ---------- T3: loading / empty / stale ----------

  /// Error keeps the last payload (OW-C3 contract); this banner surfaces
  /// that the view lags the daemon ("showing data from HH:MM").
  Widget _staleBanner(OverwatchState state) {
    final from = _lastGoodAt == null
        ? ''
        : ' - showing data from ${_clock.format(_lastGoodAt!)}';
    return Container(
      key: const ValueKey('overwatch-board-stale'),
      color: OverwatchColors.staleBanner,
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
      child: Text(
        'stale: ${state.error}$from'.toLowerCase(),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: OverwatchColors.background,
        ),
      ),
    );
  }

  Widget _emptyOrLoading(OverwatchState state) {
    if (state.isLoading && state.resultsByProject.isEmpty) {
      return Center(
        key: const ValueKey('overwatch-board-loading'),
        // Spinner, not shimmer (leaf brief: "loading shimmer-free simple
        // spinner").
        child: SizedBox(
          width: 22,
          height: 22,
          child: CircularProgressIndicator(
            strokeWidth: 2,
            color: OverwatchColors.accent,
          ),
        ),
      );
    }
    return Center(
      child: Container(
        key: const ValueKey('overwatch-board-empty'),
        constraints: const BoxConstraints(maxWidth: 360),
        margin: const EdgeInsets.all(24),
        padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
        decoration: BoxDecoration(
          border: Border.all(color: OverwatchColors.border),
          borderRadius: BorderRadius.circular(6),
        ),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              'no projects on board',
              style: CyberpunkTypography.headlineSmall.copyWith(
                color: OverwatchColors.textPrimary,
              ),
            ),
            const SizedBox(height: 8),
            Text(
              'bind a project to this daemon and the mission grid fills in.',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.textMuted,
              ),
              textAlign: TextAlign.center,
            ),
          ],
        ),
      ),
    );
  }

  // ---------- T1: project rail ----------

  Widget _rail(
    List<String> projectIds,
    OverwatchState state,
    List<AttentionRow> queue,
    String scopeProjectId,
  ) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 4),
      child: Wrap(
        spacing: 10,
        runSpacing: 10,
        children: [
          _projectCard(
            keyPrefix: 'overwatch-all-bucket',
            keyName: 'all',
            label: 'all projects',
            status: '',
            mode: '',
            selected: scopeProjectId.isEmpty,
            missions: projectIds.fold(
              0,
              (n, id) => n + state.resultsByProject[id]!.missions.length,
            ),
            asks: queue.length,
            costUsd: _totalCost(state, projectIds, null),
            onTap: () {
              // ALL = app-wide global scope (the single scope bit; the old
              // local mirror is no longer written — B-16 / A-10).
              ref.read(projectScopeProvider.notifier).state =
                  ProjectScope.global;
              setState(() => _cursor = -1);
            },
          ),
          for (final id in projectIds)
            _projectCard(
              keyPrefix: 'overwatch-project-card',
              label: state.resultsByProject[id]!.project.name,
              status: state.resultsByProject[id]!.project.status,
              mode: state.resultsByProject[id]!.project.mode,
              selected: scopeProjectId == id,
              missions: state.resultsByProject[id]!.missions.length,
              // R1-04 (bughunt 2026-12-31 iter-2): the per-project rail badge
              // counts the UNFILTERED feed rows for this project. Counting
              // the scoped combined queue made every non-active project card
              // read `0 asks` in project scope (the queue only carries the
              // scoped project's rows). The header and the ALL bucket keep
              // the scoped queue.
              asks: _feedAsksFor(state, id),
              costUsd: _totalCost(state, projectIds, id),
              onTap: () {
                final project = state.resultsByProject[id]!.project;
                // A project pick in overwatch IS the app-wide project pick:
                // top bar, plans, tasks and sessions all agree.
                ref.read(projectScopeProvider.notifier).state =
                    ProjectScope.project;
                adoptOverwatchActiveProject(
                  ref,
                  id: id,
                  name: project.name,
                  mode: project.mode,
                  status: project.status,
                );
                setState(() => _cursor = -1);
              },
            ),
        ],
      ),
    );
  }

  /// Per-project asks: the unscoped attention feed rows belonging to
  /// [projectId] (R1-04). Never the scoped combined queue — that one only
  /// holds the active project, so other cards always counted zero.
  static int _feedAsksFor(OverwatchState state, String projectId) =>
      state.attention.where((a) => a.projectId == projectId).length;

  static double _totalCost(
    OverwatchState state,
    List<String> projectIds,
    String? onlyId,
  ) {
    var total = 0.0;
    for (final id in projectIds) {
      if (onlyId != null && id != onlyId) continue;
      for (final m in state.resultsByProject[id]!.missions) {
        total += m.rollup.costUsd;
      }
    }
    return total;
  }

  Widget _projectCard({
    required String keyPrefix,
    required String label,
    String? keyName,
    required String status,
    required String mode,
    required bool selected,
    required int missions,
    required int asks,
    required double costUsd,
    required VoidCallback onTap,
  }) {
    return InkWell(
      key: ValueKey('$keyPrefix-${keyName ?? label}'),
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
        decoration: BoxDecoration(
          color: selected
              ? OverwatchColors.surfaceAlt
              : OverwatchColors.surface,
          border: Border.all(
            color: selected ? OverwatchColors.accent : OverwatchColors.border,
          ),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (status.isNotEmpty) _dot(_statusColor(status)),
                if (status.isNotEmpty) const SizedBox(width: 7),
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 160),
                  child: Text(
                    label,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.label.copyWith(
                      color: selected
                          ? OverwatchColors.textPrimary
                          : OverwatchColors.textMuted,
                    ),
                  ),
                ),
                if (mode.isNotEmpty) ...[
                  const SizedBox(width: 8),
                  Text(
                    mode.toLowerCase(),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: OverwatchColors.info,
                    ),
                  ),
                ],
              ],
            ),
            const SizedBox(height: 4),
            Text(
              '$missions missions · $asks asks · \$${costUsd.toStringAsFixed(2)}',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.textMuted,
              ),
            ),
          ],
        ),
      ),
    );
  }

  // ---------- T2: mission grid ----------

  Widget _grid(
    List<String> projectIds,
    OverwatchState state,
    List<AttentionRow> queue,
    String scopeProjectId,
  ) {
    final scoped = _scopedMissions(projectIds, state, scopeProjectId);
    final selected = _cursor >= scoped.length ? -1 : _cursor;

    if (scoped.isEmpty) {
      return Center(
        key: const ValueKey('overwatch-board-no-missions'),
        child: Text(
          scopeProjectId.isEmpty
              ? 'no missions yet'
              : 'no missions in this project',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: OverwatchColors.textMuted,
          ),
        ),
      );
    }

    return LayoutBuilder(
      builder: (context, constraints) {
        // C2/C5: the grid caps cards at the desktop 264pt width but never
        // exceeds the available content width (16pt gutter each side), so a
        // narrow phone body never overflows horizontally. At desktop widths
        // the computed width is the constant 264 (layout unchanged).
        final contentWidth = constraints.maxWidth - 32;
        final cardWidth = contentWidth < _missionCardWidth
            ? contentWidth.clamp(0.0, _missionCardWidth).toDouble()
            : _missionCardWidth;
        return SingleChildScrollView(
          padding: const EdgeInsets.fromLTRB(16, 10, 16, 32),
          child: Wrap(
            spacing: 14,
            runSpacing: 14,
            children: [
              for (var i = 0; i < scoped.length; i++)
                _missionCard(
                  scoped[i],
                  i,
                  // Asks badge = count of the SAME scoped combined queue for
                  // this goal (T2 same-source pin — never a second query).
                  queue
                      .where(
                        (r) =>
                            r.origin == AttentionOrigin.attention &&
                            r.feed?.goalId == scoped[i].mission.goal.id,
                      )
                      .length,
                  selected: i == selected,
                  width: cardWidth,
                ),
            ],
          ),
        );
      },
    );
  }

  Widget _missionCard(
    _MissionEntry entry,
    int index,
    int asks, {
    required bool selected,
    required double width,
  }) {
    final goal = entry.mission.goal;
    final objective = goal.objective.isEmpty ? goal.id : goal.objective;
    return Semantics(
      selected: selected,
      child: InkWell(
        key: ValueKey('overwatch-mission-card-${goal.id}'),
        onTap: () {
          // Drill handoff: mission tap is what enters drill mode — project
          // first (shell swaps board->drill), then the mission detail focus
          // for leaf 05's panes.
          setState(() => _cursor = index);
          _enterDrill(entry);
        },
        child: Container(
          width: width,
          padding: const EdgeInsets.symmetric(horizontal: 13, vertical: 11),
          decoration: BoxDecoration(
            color: OverwatchColors.surface,
            border: Border.all(
              color: selected ? OverwatchColors.accent : OverwatchColors.border,
            ),
            borderRadius: BorderRadius.circular(4),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  _dot(_statusColor(goal.state)),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      objective,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodyMedium.copyWith(
                        color: OverwatchColors.textPrimary,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  _asksBadge(asks),
                ],
              ),
              const SizedBox(height: 7),
              Row(
                children: [
                  Expanded(
                    flex: 2,
                    child: Text(
                      goal.employeeId.isEmpty ? 'unassigned' : goal.employeeId,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: OverwatchColors.textMuted,
                      ),
                    ),
                  ),
                  Expanded(
                    child: Text(
                      '${goal.roundsStarted}/${goal.maxRounds} rounds',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.right,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: OverwatchColors.textMuted,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 7),
              Row(
                children: [
                  Text(
                    '\$${entry.mission.rollup.costUsd.toStringAsFixed(2)}',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: OverwatchColors.textPrimary,
                    ),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      '${entry.mission.plans.length} plans · ${entry.mission.tasks.length} tasks',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.right,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: OverwatchColors.textMuted,
                      ),
                    ),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// Amber asks badge (mockup .askbadge); faint border + '0' when clear.
  Widget _asksBadge(int asks) {
    final clear = asks == 0;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        border: Border.all(
          color: clear ? OverwatchColors.border : OverwatchColors.attention,
        ),
        borderRadius: BorderRadius.circular(2),
      ),
      child: Text(
        key: const ValueKey('overwatch-asks-badge'),
        '$asks',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: clear ? OverwatchColors.textMuted : OverwatchColors.attention,
        ),
      ),
    );
  }

  Widget _dot(Color color) => Container(
    width: 7,
    height: 7,
    decoration: BoxDecoration(color: color, shape: BoxShape.circle),
  );

  /// State/health string -> semantic role color (theme getters only; the
  /// no-hex gate rejects literals here). Unknown states read as pending.
  static Color _statusColor(String state) {
    final s = state.toLowerCase();
    if (s.contains('fail') || s.contains('error')) {
      return OverwatchColors.stateFailed;
    }
    if (s.contains('complete') || s == 'done' || s == 'closed') {
      return OverwatchColors.stateCompleted;
    }
    if (s.contains('await') ||
        s.contains('blocked') ||
        s.contains('attention')) {
      return OverwatchColors.attention;
    }
    if (s.contains('active') || s.contains('running') || s == 'prog') {
      return OverwatchColors.stateActive;
    }
    return OverwatchColors.statePending;
  }
}

/// Grid-row glue: a mission plus the project it came from (the ALL bucket
/// spans projects, cards still need their project id for the drill handoff).
class _MissionEntry {
  final String projectId;
  final ProjectMission mission;

  const _MissionEntry(this.projectId, this.mission);

  String get goalId => mission.goal.id;
}
