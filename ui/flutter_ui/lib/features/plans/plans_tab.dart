import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/api_models.dart';
import '../../models/usage_rollup.dart';
import '../../providers/plans_surface_providers.dart';
import '../../providers/providers.dart';
import '../../models/ws_events.dart' show WsEventTypes;
import '../../theme/colors.dart';
import '../../widgets/command_menu.dart';
import '../../theme/typography.dart';
import '../../widgets/destructive_confirmation_dialog.dart';
import '../../widgets/loading.dart';
import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../ios/ios_shell_state.dart' show kIosTouchTarget;

/// C2 collapse breakpoint: below this content width the master/detail split
/// collapses to list-first navigation (selecting a row opens the detail as a
/// page with a back affordance). Matches the iOS gate pin
/// (`size.width - kIosRailWidth < 760`); the desktop split (400pt detail pane)
/// stays unchanged at desktop widths.
const double kPlansCollapseWidth = 760;

/// Topbar wrap breakpoint: above this width the topbar keeps its single-row
/// desktop layout (fixed 52pt bar); below it the title, mode toggle group and
/// state filter stack so no fixed Row overflows a phone or narrow landscape.
const double kPlansTopbarStackWidth = 860;

/// Compact plan-table breakpoint: below this pane width the table drops the
/// tokens/cost/span columns and shrinks the fixed columns so the title stays
/// readable (and nothing paints past the pane edge).
const double kPlansCompactTableWidth = 460;

/// The plans surface as the 003 projects-overview mockup
/// (plans/20261226-plans-projects-overview leaf 02).
///
/// Layout: topbar (plans title · project dropdown · mode toggle group
/// [hierarchical|flat|burn] with the dependency button disabled · state
/// filter · totals strip · detail chevron) over the plan table, then the
/// chart pane (same 30-day axis in every mode), with the 400px collapsible
/// detail pane on the right. The strategic task-gate cards (approve /
/// compiler draft / wait states) render above the detail pane with their
/// existing wiring preserved verbatim from the pre-rebuild tab.
///
/// Hard rules honored here: ALL text lowercase; AppPalette roles only (zero
/// hex literals — the gui_accent_law/overwatch_no_hex guards walk lib/);
/// NO nested BackgroundImage (gui-bg.png mounts once at the shell root);
/// toggle state lives in app-scope providers (plans_surface_providers.dart),
/// never route-local state; plans fetch = ONE request per project switch,
/// usage rollup = ONE batched request per project switch.
class PlansTab extends ConsumerStatefulWidget {
  const PlansTab({super.key});

  @override
  ConsumerState<PlansTab> createState() => _PlansTabState();
}

class _PlansTabState extends ConsumerState<PlansTab> {
  /// Live gate refresh: a task.pending_approval bus frame arrives as a
  /// job_update (source_topic-tagged) while this tab is mounted, so the
  /// gate card appears without leaving and re-entering the tab (bughunt
  /// wave2 parity with the TUI, which rebuilds gates on the event).
  StreamSubscription<Map<String, dynamic>>? _pendingApprovalSub;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      // The strategic approval gate lives in tasks.db (awaiting_approval
      // TASKS, 06-planning/02 T1): the plans tab needs the task list to
      // render the gate/seal cards alongside the plans.db rows.
      ref.read(taskProvider.notifier).loadTasks();
    });
    _pendingApprovalSub = ref.read(websocketProvider).messageStream.listen((
      msg,
    ) {
      if (msg['type'] != WsEventTypes.jobUpdate) return;
      if (msg['source_topic'] != 'task.pending_approval') return;
      // Cheap full reload; no debounce needed (one frame per gate).
      ref.read(taskProvider.notifier).loadTasks();
    });
  }

  @override
  void dispose() {
    _pendingApprovalSub?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    // The surface follows the app-wide project context. When the active
    // project switches elsewhere (top-bar picker, session column, branches
    // panel, /project-set), drop the plan selection + phase collapse so the
    // new project starts clean.
    ref.listen<AsyncValue<Project?>>(resolveActiveProjectProvider, (
      previous,
      next,
    ) {
      final previousId = previous?.valueOrNull?.id;
      final nextId = next.valueOrNull?.id;
      if (previousId == null || nextId == null || previousId == nextId) {
        return;
      }
      ref.read(selectedPlanIdProvider.notifier).state = null;
      ref.read(planCollapsedProvider.notifier).state = {};
    });
    // A project | global scope switch re-points the plans list the same way
    // a project switch does: clear selection + phase collapse.
    ref.listen<ProjectScope>(projectScopeProvider, (previous, next) {
      if (previous == null || previous == next) return;
      ref.read(selectedPlanIdProvider.notifier).state = null;
      ref.read(planCollapsedProvider.notifier).state = {};
    });
    // R1-06: disclosure line when the scope's plans page came back saturated
    // at the daemon's max row count (same contract as the tasks note).
    final limitNote = ref.watch(plansLimitNoteProvider);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _PlansTopbar(),
        if (limitNote != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(14, 6, 14, 0),
            child: Text(
              limitNote,
              key: const ValueKey('plans-limit-note'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          ),
        Expanded(
          child: LayoutBuilder(
            builder: (context, constraints) {
              // C2: below 760pt content width the master/detail split
              // collapses to list-first; the 400pt desktop detail pane is
              // only rendered alongside the table at desktop widths.
              if (constraints.maxWidth < kPlansCollapseWidth) {
                // Palette-repaint law: the body reads CyberpunkColors.*.
                // ignore: prefer_const_constructors
                return _PlansCollapsedBody();
              }
              return Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  // Chart pane: plan table over the gantt/burn chart.
                  const Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        _PlanTablePane(),
                        Expanded(child: _ChartPane()),
                      ],
                    ),
                  ),
                  _DetailChevronPane(),
                ],
              );
            },
          ),
        ),
      ],
    );
  }
}

/// C2 (below 760pt): list-first body. Without a selected plan only the table
/// over the chart renders — the detail pane is NOT in the tree. Selecting a
/// row swaps in the full-width detail page with a back affordance
/// (`ios-panel-back`, >=44pt); back clears the selection and returns to the
/// list.
class _PlansCollapsedBody extends ConsumerWidget {
  const _PlansCollapsedBody();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final selected = ref.watch(selectedPlanIdProvider);
    if (selected == null) {
      return const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _PlanTablePane(),
          Expanded(child: _ChartPane()),
        ],
      );
    }
    // Palette-repaint law: the page reads CyberpunkColors.*.
    // ignore: prefer_const_constructors
    return _CollapsedDetailPage();
  }
}

/// Full-width detail page for the collapsed (below 760pt) layout. Reuses the
/// same [_DetailPaneBody] as the desktop split, headed by a 44pt back target.
class _CollapsedDetailPage extends ConsumerWidget {
  const _CollapsedDetailPage();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return Container(
      key: const ValueKey('plans-detail-pane'),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: CyberpunkColors.lightGray)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 4),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(color: CyberpunkColors.lightGray),
              ),
            ),
            child: Row(
              children: [
                SizedBox(
                  width: kIosTouchTarget,
                  height: kIosTouchTarget,
                  child: IconButton(
                    key: const ValueKey('ios-panel-back'),
                    tooltip: 'back to plans',
                    padding: EdgeInsets.zero,
                    icon: Icon(
                      Icons.arrow_back,
                      size: 18,
                      color: CyberpunkColors.active.textMuted,
                    ),
                    onPressed: () {
                      ref.read(selectedPlanIdProvider.notifier).state = null;
                    },
                  ),
                ),
                const SizedBox(width: 4),
                Expanded(
                  child: Text(
                    'detail',
                    style: CyberpunkTypography.label.copyWith(
                      color: CyberpunkColors.active.textMuted,
                      fontSize: 10,
                      letterSpacing: 0.8,
                    ),
                  ),
                ),
              ],
            ),
          ),
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.all(14),
              child: _DetailPaneBody(),
            ),
          ),
        ],
      ),
    );
  }
}

// =====================================================================
// Topbar
// =====================================================================

class _PlansTopbar extends ConsumerWidget {
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final projects = ref.watch(projectsListProvider);
    final global = ref.watch(projectScopeProvider) == ProjectScope.global;
    final explicit = ref.watch(activeProjectProvider);
    final selected = ref.watch(effectivePlansProjectIdProvider);
    final filter = ref.watch(planStateFilterProvider);
    final detailHidden = ref.watch(plansDetailHiddenProvider);

    // Read-only context label for the app-wide project (the shell top bar
    // is the ONE project selector). Keeps the 'projects unavailable' /
    // 'no projects' states honest when the catalog cannot be read.
    Widget projectLabel() {
      if (global) {
        return Text(
          'all projects',
          key: const ValueKey('plans-project-context'),
          overflow: TextOverflow.ellipsis,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        );
      }
      if (explicit != null) {
        return Text(
          explicit.name.toLowerCase(),
          key: const ValueKey('plans-project-context'),
          overflow: TextOverflow.ellipsis,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        );
      }
      return projects.when(
        // ignore: prefer_const_constructors
        loading: () => InlineSpinner(size: 12),
        error: (e, _) => Text(
          'projects unavailable',
          key: const ValueKey('plans-project-context'),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.redAlert,
          ),
        ),
        data: (options) {
          if (options.isEmpty) {
            return Text(
              'no projects',
              key: const ValueKey('plans-project-context'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            );
          }
          Project? current;
          for (final p in options) {
            if (p.id == selected) {
              current = p;
              break;
            }
          }
          final label = current?.name;
          if (label == null) return const SizedBox.shrink();
          return Text(
            label.toLowerCase(),
            key: const ValueKey('plans-project-context'),
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          );
        },
      );
    }

    Widget stateFilter() => MeeptSelect<PlansStateFilter>(
      key: const ValueKey('plans-state-filter'),
      tooltip: 'state filter',
      label: 'state',
      value: filter,
      options: [
        for (final f in PlansStateFilter.values)
          MeeptMenuOption<PlansStateFilter>(value: f, label: f.label),
      ],
      onSelected: (f) {
        ref.read(planStateFilterProvider.notifier).state = f;
        _ensureValidSelection(ref);
      },
    );

    Widget detailChevron() => IconButton(
      key: const ValueKey('plans-detail-chevron'),
      tooltip: detailHidden ? 'show detail pane' : 'hide detail pane',
      icon: Icon(
        detailHidden
            ? Icons.keyboard_double_arrow_left
            : Icons.keyboard_double_arrow_right,
        size: 18,
      ),
      color: CyberpunkColors.active.textMuted,
      constraints: const BoxConstraints(
        minWidth: kIosTouchTarget,
        minHeight: kIosTouchTarget,
      ),
      onPressed: () {
        ref.read(plansDetailHiddenProvider.notifier).state = !detailHidden;
      },
    );

    final title = Text(
      'plans',
      style: CyberpunkTypography.headlineMedium.copyWith(
        color: CyberpunkColors.orangePrimary,
        fontSize: 13,
      ),
    );

    return LayoutBuilder(
      builder: (context, constraints) {
        final width = constraints.maxWidth;
        // The single-row desktop bar only fits above the stack breakpoint;
        // below it (phone portrait + narrow landscape) the controls stack so
        // nothing overflows and the mode toggles stay reachable.
        final stacked = width < kPlansTopbarStackWidth;
        final collapsed = width < kPlansCollapseWidth;
        final Widget child;
        if (!stacked) {
          child = Row(
            children: [
              title,
              const SizedBox(width: 12),
              // Project context (read-only; the shell top bar is the
              // selector).
              Flexible(fit: FlexFit.loose, child: projectLabel()),
              const SizedBox(width: 12),
              // ignore: prefer_const_constructors
              _ModeToggleGroup(),
              const SizedBox(width: 12),
              // State filter (all states / hide completed / in flight only /
              // needs gate) — V2 command menu pill (2026-12-31).
              stateFilter(),
              const SizedBox(width: 12),
              const Expanded(child: _TotalsStrip()),
              // Detail-pane chevron.
              detailChevron(),
            ],
          );
        } else {
          child = Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  title,
                  const SizedBox(width: 12),
                  Expanded(child: projectLabel()),
                  // The chevron only drives the desktop split; in the
                  // collapsed layout the detail is a page, so it is hidden
                  // there and kept for the mid-width split.
                  if (!collapsed) detailChevron(),
                ],
              ),
              const SizedBox(height: 6),
              Row(
                children: [
                  // The mode group scrolls horizontally when a phone width
                  // cannot show all four toggles at once (no clipped Row).
                  const Expanded(
                    child: SingleChildScrollView(
                      scrollDirection: Axis.horizontal,
                      child: _ModeToggleGroup(),
                    ),
                  ),
                  const SizedBox(width: 8),
                  stateFilter(),
                ],
              ),
              const SizedBox(height: 4),
              // Palette-repaint law: the strip reads CyberpunkColors.*.
              // ignore: prefer_const_constructors
              _TotalsStrip(),
            ],
          );
        }
        return Container(
          key: const ValueKey('plans-topbar'),
          height: stacked ? null : 52,
          padding: EdgeInsets.symmetric(
            horizontal: 14,
            vertical: stacked ? 8 : 0,
          ),
          decoration: BoxDecoration(
            border: Border(
              bottom: BorderSide(color: CyberpunkColors.lightGray),
            ),
          ),
          child: child,
        );
      },
    );
  }

  /// After a filter change the selection may point at a hidden plan; move
  /// it to the first visible row (mockup behavior) or clear it.
  static void _ensureValidSelection(WidgetRef ref) {
    final visible = ref.read(visiblePlanRowsProvider);
    final sel = ref.read(selectedPlanIdProvider);
    if (sel != null && visible.any((r) => r.plan.id == sel)) return;
    ref.read(selectedPlanIdProvider.notifier).state = visible.isEmpty
        ? null
        : visible.first.plan.id;
  }
}

extension on PlansStateFilter {
  String get label {
    switch (this) {
      case PlansStateFilter.all:
        return 'all states';
      case PlansStateFilter.hideCompleted:
        return 'hide completed';
      case PlansStateFilter.inFlight:
        return 'in flight only';
      case PlansStateFilter.needsGate:
        return 'needs gate';
    }
  }
}

/// Mode toggle group [hierarchical | flat | burn] with the DEPENDENCY
/// button rendered disabled (tooltip 'needs plan deps - deferred') — the
/// deferred mode is never faked (master.md field contract).
class _ModeToggleGroup extends ConsumerWidget {
  const _ModeToggleGroup();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final mode = ref.watch(planSurfaceModeProvider);
    Widget toggle(String label, PlansSurfaceMode value) {
      final on = mode == value;
      return _TopbarButton(
        key: ValueKey('plans-mode-${value.name}'),
        label: label,
        active: on,
        onPressed: () {
          if (on) return;
          ref.read(planSurfaceModeProvider.notifier).state = value;
        },
      );
    }

    return Container(
      key: const ValueKey('plans-mode-group'),
      decoration: BoxDecoration(
        border: Border.all(color: CyberpunkColors.lightGray),
        borderRadius: BorderRadius.circular(6),
      ),
      clipBehavior: Clip.antiAlias,
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          toggle('hierarchical', PlansSurfaceMode.hierarchical),
          _divider(),
          toggle('flat', PlansSurfaceMode.flat),
          _divider(),
          toggle('burn', PlansSurfaceMode.burn),
          _divider(),
          // Deferred dependency mode: rendered DISABLED with a tooltip,
          // never a mode that synthesizes arrows from guesswork.
          const Tooltip(
            key: ValueKey('plans-mode-dependency-disabled'),
            message: 'needs plan deps - deferred',
            child: _TopbarButton(
              label: 'dependency',
              active: false,
              enabled: false,
              onPressed: null,
            ),
          ),
        ],
      ),
    );
  }

  Widget _divider() => Container(width: 1, color: CyberpunkColors.lightGray);
}

class _TopbarButton extends StatelessWidget {
  final String label;
  final bool active;
  final bool enabled;
  final VoidCallback? onPressed;

  const _TopbarButton({
    super.key,
    required this.label,
    required this.active,
    this.enabled = true,
    required this.onPressed,
  });

  @override
  Widget build(BuildContext context) {
    // C4: on iOS the mode toggles meet the 44pt touch target; desktop keeps
    // the compact 28pt pill (C5 desktop unchanged).
    final touch = isIosPlatform;
    final color = !enabled
        ? CyberpunkColors.active.textMuted.withValues(alpha: 0.6)
        : active
        ? CyberpunkColors.orangePrimary
        : CyberpunkColors.active.textMuted;
    return TextButton(
      onPressed: onPressed,
      style: TextButton.styleFrom(
        foregroundColor: color,
        padding: EdgeInsets.symmetric(
          horizontal: touch ? 12 : 10,
          vertical: touch ? 12 : 4,
        ),
        minimumSize: Size(
          touch ? kIosTouchTarget : 0,
          touch ? kIosTouchTarget : 28,
        ),
        backgroundColor: active
            ? CyberpunkColors.orangePrimary.withValues(alpha: 0.08)
            : CyberpunkColors.blackTransparent(0.0),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(0)),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(color: color),
      ),
    );
  }
}

// =====================================================================
// Totals strip
// =====================================================================

/// plans / tokens / cost / avg % / per-state counts over the FILTERED rows
/// of the effective project; tokens+cost come from the batched rollup.
class _TotalsStrip extends ConsumerWidget {
  const _TotalsStrip();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    // E-2: a failed plans fetch used to be flattened to an empty list
    // (`.value ?? []`), so the strip reported 'plans 0 / tokens 0 / cost
    // $0.00' — a spend figure of zero — while the table showed the
    // error. Branch on the error instead of fabricating zeros.
    final plansState = ref.watch(plansForProjectProvider);
    if (plansState.hasError) {
      return Row(
        key: const ValueKey('plans-totals-strip'),
        mainAxisAlignment: MainAxisAlignment.end,
        children: [
          Text(
            'plans unavailable',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.redAlert,
            ),
          ),
          IconButton(
            key: const ValueKey('plans-totals-retry'),
            tooltip: 'retry plans',
            icon: const Icon(Icons.refresh, size: 14),
            padding: EdgeInsets.zero,
            constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
            onPressed: () {
              ref.invalidate(plansForProjectProvider);
              ref.invalidate(planUsageRollupProvider);
            },
          ),
        ],
      );
    }
    final rows = ref.watch(visiblePlanRowsProvider);
    final rollup = ref.watch(planUsageRollupProvider).value;

    var tokens = 0;
    var cost = 0.0;
    for (final row in rows) {
      if (rollup == null || !rollup.available) continue;
      tokens += rollup.tokensFor(row.plan.id);
      cost += rollup.costFor(row.plan.id);
    }
    final avg = rows.isEmpty
        ? 0
        : (rows.map((r) => r.percentComplete()).reduce((a, b) => a + b) /
                  rows.length)
              .round();
    final byState = <String, int>{};
    for (final row in rows) {
      byState[row.plan.state] = (byState[row.plan.state] ?? 0) + 1;
    }
    final states = byState.keys.toList()..sort();

    final muted = CyberpunkColors.active.textMuted;
    final valueStyle = CyberpunkTypography.bodySmall.copyWith(
      color: CyberpunkColors.veryLightGray,
    );
    String fmtTok(int t) => t >= 1000000
        ? '${(t / 1000000).toStringAsFixed(1)}m'
        : t >= 1000
        ? '${(t / 1000).round()}k'
        : '$t';

    return Wrap(
      key: const ValueKey('plans-totals-strip'),
      spacing: 14,
      runSpacing: 2,
      alignment: WrapAlignment.end,
      children: [
        Text(
          'plans ${rows.length}',
          style: CyberpunkTypography.bodySmall.copyWith(color: muted),
        ),
        Text(
          'tokens ${fmtTok(tokens)}',
          style: CyberpunkTypography.bodySmall.copyWith(color: muted),
        ),
        Text(
          'cost \$${cost.toStringAsFixed(2)}',
          style: CyberpunkTypography.bodySmall.copyWith(color: muted),
        ),
        Text(
          'avg $avg%',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.greenSuccess,
          ),
        ),
        for (final s in states)
          Text(
            '${byState[s]} ${s.replaceAll('_', ' ')}',
            style: CyberpunkTypography.bodySmall.copyWith(color: muted),
          ),
        if (rollup != null && !rollup.available)
          Text(
            rollup.note,
            style: valueStyle.copyWith(
              color: CyberpunkColors.yellowWarning,
              fontSize: 11,
            ),
          ),
      ],
    );
  }
}

// =====================================================================
// Plans error note (compressed cause + retry)
// =====================================================================

/// The plans-fetch failure as an operator can read it: one compressed
/// line plus a retry (bughunt 2026-12-27 E-10). The clients throw raw
/// multi-line `DioException` essays, and this surface has no poll to
/// self-heal — the raw `'$e'` + no affordance left the operator stuck.
class _PlansErrorNote extends ConsumerWidget {
  final Object error;

  const _PlansErrorNote({required this.error});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return Padding(
      key: const ValueKey('plans-error-note'),
      padding: const EdgeInsets.all(16),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Text(
              'plans unavailable: ${_shortFailure(error)}',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.redAlert,
              ),
            ),
          ),
          const SizedBox(width: 8),
          TextButton.icon(
            key: const ValueKey('plans-error-retry'),
            onPressed: () {
              // One retry re-arms both batched requests of the switch.
              ref.invalidate(plansForProjectProvider);
              ref.invalidate(planUsageRollupProvider);
            },
            icon: const Icon(Icons.refresh, size: 16),
            label: const Text('retry', style: CyberpunkTypography.bodySmall),
          ),
        ],
      ),
    );
  }
}

// =====================================================================
// Plan table
// =====================================================================

class _PlanTablePane extends ConsumerWidget {
  const _PlanTablePane();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final plans = ref.watch(plansForProjectProvider);
    final visible = ref.watch(visiblePlanRowsProvider);

    return plans.when(
      loading: () => Container(
        constraints: const BoxConstraints(maxHeight: 180),
        padding: const EdgeInsets.all(24),
        child: const Column(
          mainAxisSize: MainAxisSize.min,
          children: [LoadBar(), SizedBox(height: 12), InlineSpinner(size: 18)],
        ),
      ),
      error: (e, _) => _PlansErrorNote(error: e),
      data: (_) {
        if (visible.isEmpty) {
          return Container(
            constraints: const BoxConstraints(maxHeight: 120),
            alignment: Alignment.center,
            padding: const EdgeInsets.all(16),
            child: Text(
              'no plans match the filter',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          );
        }
        return LayoutBuilder(
          builder: (context, constraints) {
            // Narrow panes (phone list, landscape split's table side) drop
            // the secondary columns so the title stays readable and the
            // fixed columns never paint past the pane edge.
            final compact = constraints.maxWidth < kPlansCompactTableWidth;
            return ConstrainedBox(
              constraints: const BoxConstraints(maxHeight: 260),
              child: SingleChildScrollView(
                child: _PlanTable(rows: visible, compact: compact),
              ),
            );
          },
        );
      },
    );
  }
}

class _PlanTable extends ConsumerWidget {
  final List<PlanRow> rows;

  /// Compact mode (narrow pane): title + progress + state only.
  final bool compact;

  const _PlanTable({required this.rows, this.compact = false});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final selected = ref.watch(selectedPlanIdProvider);
    final rollup = ref.watch(planUsageRollupProvider).value;
    final touch = isIosPlatform;
    final headerStyle = CyberpunkTypography.label.copyWith(
      color: CyberpunkColors.active.textMuted,
      fontSize: 10,
      letterSpacing: 0.6,
    );

    Widget cell(String text, {double? width, Color? color, bool mono = false}) {
      return SizedBox(
        width: width,
        child: Padding(
          padding: EdgeInsets.symmetric(
            horizontal: compact ? 6 : 10,
            vertical: 6,
          ),
          child: Text(
            text,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: color ?? CyberpunkColors.active.textMuted,
              fontSize: mono ? 10 : 11,
              fontFamily: mono ? 'SourceCodePro' : null,
            ),
          ),
        ),
      );
    }

    return Table(
      key: const ValueKey('plans-table'),
      columnWidths: compact
          ? const {
              0: FlexColumnWidth(3),
              1: FixedColumnWidth(72),
              2: FixedColumnWidth(76),
            }
          : const {
              0: FlexColumnWidth(3),
              1: FixedColumnWidth(120),
              2: FixedColumnWidth(76),
              3: FixedColumnWidth(64),
              4: FixedColumnWidth(48),
              5: FixedColumnWidth(96),
            },
      border: TableBorder(
        horizontalInside: BorderSide(color: CyberpunkColors.lightGray),
      ),
      children: [
        TableRow(
          decoration: BoxDecoration(
            border: Border(
              bottom: BorderSide(color: CyberpunkColors.lightGray),
            ),
          ),
          children: [
            cell('plan', color: headerStyle.color, width: null),
            cell('progress'),
            if (!compact) cell('tokens'),
            if (!compact) cell('cost'),
            if (!compact) cell('span'),
            cell('state'),
          ],
        ),
        for (final row in rows)
          TableRow(
            key: ValueKey('plans-row-${row.plan.id}'),
            decoration: BoxDecoration(
              color: selected == row.plan.id
                  ? CyberpunkColors.orangePrimary.withValues(alpha: 0.09)
                  : CyberpunkColors.blackTransparent(0.0),
            ),
            children:
                [
                      // Title cell (state dot + lowercase title) — the whole row
                      // selects via the row tap below.
                      Padding(
                        padding: EdgeInsets.symmetric(
                          horizontal: compact ? 6 : 10,
                          vertical: 6,
                        ),
                        child: Row(
                          children: [
                            Container(
                              width: 7,
                              height: 7,
                              margin: const EdgeInsets.only(right: 6),
                              decoration: BoxDecoration(
                                color: planStateColor(row.plan.state),
                                shape: BoxShape.circle,
                              ),
                            ),
                            Expanded(
                              child: Text(
                                row.plan.title.toLowerCase(),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: CyberpunkTypography.bodySmall.copyWith(
                                  color: CyberpunkColors.veryLightGray,
                                ),
                              ),
                            ),
                            // Global scope: tag each row with its project so
                            // the all-projects table stays attributable.
                            if (!compact && row.projectName != null) ...[
                              const SizedBox(width: 6),
                              ConstrainedBox(
                                constraints: const BoxConstraints(
                                  maxWidth: 120,
                                ),
                                child: Text(
                                  row.projectName!.toLowerCase(),
                                  key: ValueKey(
                                    'plans-row-project-${row.plan.id}',
                                  ),
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: CyberpunkTypography.bodySmall.copyWith(
                                    color: CyberpunkColors.active.textMuted,
                                    fontSize: 11,
                                  ),
                                ),
                              ),
                            ],
                          ],
                        ),
                      ),
                      _ProgressCell(row: row, compact: compact),
                      if (!compact)
                        cell(
                          _fmtTok(
                            rollup != null && rollup.available
                                ? rollup.tokensFor(row.plan.id)
                                : row.tokens,
                          ),
                          width: 76,
                          mono: true,
                          color: CyberpunkColors.veryLightGray,
                        ),
                      if (!compact)
                        cell(
                          '\$${(rollup != null && rollup.available ? rollup.costFor(row.plan.id) : row.costUsd).toStringAsFixed(2)}',
                          width: 64,
                          mono: true,
                          color: CyberpunkColors.veryLightGray,
                        ),
                      if (!compact)
                        cell('${row.spanDays()}d', width: 48, mono: true),
                      cell(
                        row.plan.state.replaceAll('_', ' '),
                        width: 96,
                        color: CyberpunkColors.active.textMuted,
                      ),
                    ].indexed
                    .map(
                      (pair) => GestureDetector(
                        key: ValueKey('plans-row-${row.plan.id}-c${pair.$1}'),
                        behavior: HitTestBehavior.opaque,
                        onTap: () =>
                            ref.read(selectedPlanIdProvider.notifier).state =
                                row.plan.id,
                        // C4: iOS rows meet the 44pt touch target height;
                        // desktop keeps the compact row.
                        child: ConstrainedBox(
                          constraints: BoxConstraints(
                            minHeight: touch ? kIosTouchTarget : 0,
                          ),
                          child: Align(
                            alignment: Alignment.centerLeft,
                            child: pair.$2,
                          ),
                        ),
                      ),
                    )
                    .toList(),
          ),
      ],
    );
  }

  static String _fmtTok(int t) => t >= 1000000
      ? '${(t / 1000000).toStringAsFixed(1)}m'
      : t >= 1000
      ? '${(t / 1000).round()}k'
      : '$t';
}

class _ProgressCell extends StatelessWidget {
  final PlanRow row;
  final bool compact;

  const _ProgressCell({required this.row, this.compact = false});

  @override
  Widget build(BuildContext context) {
    final pct = row.percentComplete();
    final color = planStateColor(row.plan.state);
    return Padding(
      padding: EdgeInsets.symmetric(horizontal: compact ? 6 : 10, vertical: 6),
      child: Row(
        children: [
          Expanded(
            child: ClipRRect(
              borderRadius: BorderRadius.circular(3),
              child: SizedBox(
                height: 4,
                child: Stack(
                  children: [
                    Container(
                      color: CyberpunkColors.lightGray.withValues(alpha: 0.2),
                    ),
                    FractionallySizedBox(
                      widthFactor: pct / 100,
                      child: Container(color: color),
                    ),
                  ],
                ),
              ),
            ),
          ),
          const SizedBox(width: 6),
          Text(
            '$pct%',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.active.textMuted,
              fontSize: 11,
              fontFamily: 'SourceCodePro',
            ),
          ),
        ],
      ),
    );
  }
}

// =====================================================================
// Chart pane (shared 30-day axis, three modes)
// =====================================================================

class _ChartPane extends ConsumerWidget {
  const _ChartPane();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final rows = ref.watch(visiblePlanRowsProvider);
    // E-2: the chart reads the same flattened rows as the totals strip,
    // so a failed plans fetch drew an empty chart while the table showed
    // the error. Branch on the plans error here too.
    final plansState = ref.watch(plansForProjectProvider);
    final rollupState = ref.watch(planUsageRollupProvider);
    final mode = ref.watch(planSurfaceModeProvider);

    return Container(
      key: const ValueKey('plans-chart-pane'),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: CyberpunkColors.lightGray)),
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final width = constraints.maxWidth;
          final axis = _AxisWindow.forNow();
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _AxisHeader(axis: axis, width: width),
              Expanded(
                child: SingleChildScrollView(
                  child: plansState.hasError
                      ? _PlansErrorNote(error: plansState.error!)
                      : rollupState.when(
                          loading: () => const Padding(
                            padding: EdgeInsets.all(16),
                            child: LoadBar(),
                          ),
                          error: (e, _) => _PlansErrorNote(error: e),
                          data: (rollup) {
                            switch (mode) {
                              case PlansSurfaceMode.hierarchical:
                                return _HierarchicalChart(
                                  rows: rows,
                                  rollup: rollup,
                                  axis: axis,
                                  width: width,
                                );
                              case PlansSurfaceMode.flat:
                                return _FlatChart(
                                  rows: rows,
                                  axis: axis,
                                  width: width,
                                );
                              case PlansSurfaceMode.burn:
                                return _BurnChart(
                                  rows: rows,
                                  rollup: rollup,
                                  axis: axis,
                                  width: width,
                                );
                            }
                          },
                        ),
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

/// The shared axis: last 28 days + 2 forward (the mockup's window), with a
/// today marker at offset 0. Every mode draws on the SAME window.
class _AxisWindow {
  final DateTime today;
  final int startOffset; // -28
  final int days; // 32

  const _AxisWindow({required this.today}) : startOffset = -28, days = 32;

  static _AxisWindow forNow() {
    final now = DateTime.now();
    return _AxisWindow(today: DateTime(now.year, now.month, now.day));
  }

  DateTime dateAt(int offset) => today.add(Duration(days: offset));

  /// Fraction (0..1) of the axis for a day offset.
  double frac(int offset) => (offset - startOffset) / days;

  /// Fraction for an arbitrary date.
  double fracDate(DateTime d) {
    final day = DateTime(d.year, d.month, d.day);
    final offset = day.difference(today).inDays;
    return frac(offset.clamp(startOffset, startOffset + days));
  }

  String label(int offset) {
    if (offset == 0) return 'today';
    return offset < 0 ? '${-offset}d ago' : '+${offset}d';
  }
}

class _AxisHeader extends StatelessWidget {
  final _AxisWindow axis;
  final double width;

  const _AxisHeader({required this.axis, required this.width});

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      key: const ValueKey('plans-axis-header'),
      height: 20,
      child: Row(
        children: [
          for (var d = 0; d + 4 < axis.days; d += 4)
            SizedBox(
              width: width * (4 / axis.days),
              child: Padding(
                padding: const EdgeInsets.only(left: 4),
                child: Text(
                  axis.label(axis.startOffset + d),
                  style: CyberpunkTypography.label.copyWith(
                    color: CyberpunkColors.active.textMuted,
                    fontSize: 10,
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// Vertical grid lines + today marker drawn under every mode.
class _AxisGrid extends StatelessWidget {
  final _AxisWindow axis;
  final double width;

  const _AxisGrid({required this.axis, required this.width});

  @override
  Widget build(BuildContext context) {
    return Positioned.fill(
      child: Stack(
        children: [
          for (var d = 4; d < axis.days; d += 4)
            Positioned(
              left: width * (d / axis.days),
              top: 0,
              bottom: 0,
              width: 1,
              child: Container(
                color: CyberpunkColors.lightGray.withValues(alpha: 0.25),
              ),
            ),
          // today marker at frac(0)
          Positioned(
            left: width * axis.frac(0),
            top: 0,
            bottom: 0,
            width: 1,
            child: Container(
              color: CyberpunkColors.orangePrimary.withValues(alpha: 0.45),
            ),
          ),
        ],
      ),
    );
  }
}

/// One plan bar: outline in state color, progress fill from
/// createdAt -> updatedAt (confirmedAt when complete). Tap selects.
class _PlanBar extends ConsumerWidget {
  final PlanRow row;
  final _AxisWindow axis;
  final double width;
  final double height;

  const _PlanBar({
    required this.row,
    required this.axis,
    required this.width,
    this.height = 14,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final selected = ref.watch(selectedPlanIdProvider) == row.plan.id;
    final color = planStateColor(row.plan.state);
    final left = (width * axis.fracDate(row.plan.createdAt)).clamp(0.0, width);
    final right = (width * axis.fracDate(row.endOfWindow())).clamp(0.0, width);
    final barW = (right - left).clamp(4.0, width - left);
    final pct = row.percentComplete();

    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: () =>
          ref.read(selectedPlanIdProvider.notifier).state = row.plan.id,
      child: Stack(
        clipBehavior: Clip.none,
        children: [
          Container(
            width: barW,
            height: height,
            decoration: BoxDecoration(
              color: CyberpunkColors.lightGray.withValues(alpha: 0.10),
              border: Border.all(
                color: color.withValues(alpha: selected ? 1 : 0.7),
                width: selected ? 2 : 1,
              ),
              borderRadius: BorderRadius.circular(4),
            ),
            child: ClipRRect(
              borderRadius: BorderRadius.circular(3),
              child: FractionallySizedBox(
                alignment: Alignment.centerLeft,
                widthFactor: pct / 100,
                child: ColoredBox(color: color.withValues(alpha: 0.28)),
              ),
            ),
          ),
          Positioned(
            left: left + barW + 6,
            top: 0,
            bottom: 0,
            child: Center(
              child: Text(
                row.plan.title.toLowerCase(),
                style: CyberpunkTypography.label.copyWith(
                  color: CyberpunkColors.active.textMuted,
                  fontSize: 10,
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// hierarchical: one expandable row per plan — bar + collapsible phase
/// sub-bars distributed evenly across the plan window (no phase dates
/// exist in the served Plan JSON; the master's field contract pins the
/// even distribution).
class _HierarchicalChart extends ConsumerWidget {
  final List<PlanRow> rows;
  final UsageRollup rollup;
  final _AxisWindow axis;
  final double width;

  const _HierarchicalChart({
    required this.rows,
    required this.rollup,
    required this.axis,
    required this.width,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final collapsed = ref.watch(planCollapsedProvider);
    return Stack(
      key: const ValueKey('plans-chart-hierarchical'),
      children: [
        _AxisGrid(axis: axis, width: width),
        Column(
          children: [
            for (final row in rows)
              Consumer(
                builder: (context, ref, _) {
                  final isCollapsed = collapsed[row.plan.id] ?? false;
                  final phases = row.plan.phases;
                  final rowHeight = isCollapsed || phases.isEmpty
                      ? 34.0
                      : 30.0 + phases.length * 16.0;
                  return SizedBox(
                    key: ValueKey('plans-gantt-row-${row.plan.id}'),
                    height: rowHeight,
                    child: Stack(
                      children: [
                        // row hover/selection backdrop
                        Positioned.fill(
                          child: Consumer(
                            builder: (context, ref, _) {
                              final sel =
                                  ref.watch(selectedPlanIdProvider) ==
                                  row.plan.id;
                              return sel
                                  ? ColoredBox(
                                      color: CyberpunkColors.orangePrimary
                                          .withValues(alpha: 0.05),
                                    )
                                  : const SizedBox.shrink();
                            },
                          ),
                        ),
                        // collapse chevron
                        Positioned(
                          left: 4,
                          top: 0,
                          bottom: 0,
                          child: Center(
                            child: InkWell(
                              key: ValueKey('plans-gantt-chev-${row.plan.id}'),
                              onTap: () {
                                final next = Map<String, bool>.from(collapsed);
                                next[row.plan.id] = !isCollapsed;
                                ref.read(planCollapsedProvider.notifier).state =
                                    next;
                              },
                              child: Icon(
                                isCollapsed
                                    ? Icons.keyboard_arrow_right
                                    : Icons.keyboard_arrow_down,
                                size: 14,
                                color: CyberpunkColors.active.textMuted,
                              ),
                            ),
                          ),
                        ),
                        // plan bar
                        Positioned(
                          left: 22,
                          top: 8,
                          right: 0,
                          height: 14,
                          child: _PlanBar(
                            row: row,
                            axis: axis,
                            width: width - 22,
                            height: 14,
                          ),
                        ),
                        // phase sub-bars (evenly distributed across the window)
                        if (!isCollapsed)
                          for (var i = 0; i < phases.length; i++)
                            Positioned(
                              left: 22,
                              top: 26.0 + i * 16.0,
                              right: 0,
                              height: 8,
                              child: _PhaseSubBar(
                                row: row,
                                phase: phases[i],
                                index: i,
                                phaseCount: phases.length,
                                axis: axis,
                                width: width - 22,
                              ),
                            ),
                      ],
                    ),
                  );
                },
              ),
          ],
        ),
      ],
    );
  }
}

class _PhaseSubBar extends StatelessWidget {
  final PlanRow row;
  final PlanPhase phase;
  final int index;
  final int phaseCount;
  final _AxisWindow axis;
  final double width;

  const _PhaseSubBar({
    required this.row,
    required this.phase,
    required this.index,
    required this.phaseCount,
    required this.axis,
    required this.width,
  });

  @override
  Widget build(BuildContext context) {
    final color = planStateColor(row.plan.state);
    final startFrac = axis.fracDate(row.plan.createdAt);
    final endFrac = axis.fracDate(row.endOfWindow());
    final span = endFrac - startFrac;
    final left = width * (startFrac + span * index / phaseCount);
    final barW = (width * span / phaseCount)
        .clamp(3.0, width - left)
        .toDouble();
    final done = phase.totalSteps <= 0
        ? 0.0
        : (phase.completedSteps / phase.totalSteps).clamp(0.0, 1.0);

    return Container(
      margin: const EdgeInsets.only(top: 2),
      width: barW,
      decoration: BoxDecoration(
        border: Border.all(color: CyberpunkColors.lightGray),
        borderRadius: BorderRadius.circular(3),
      ),
      child: ClipRRect(
        borderRadius: BorderRadius.circular(2),
        child: FractionallySizedBox(
          alignment: Alignment.centerLeft,
          widthFactor: done,
          child: ColoredBox(color: color.withValues(alpha: 0.35)),
        ),
      ),
    );
  }
}

/// flat: one plain bar per plan, no phases.
class _FlatChart extends StatelessWidget {
  final List<PlanRow> rows;
  final _AxisWindow axis;
  final double width;

  const _FlatChart({
    required this.rows,
    required this.axis,
    required this.width,
  });

  @override
  Widget build(BuildContext context) {
    return Stack(
      key: const ValueKey('plans-chart-flat'),
      children: [
        _AxisGrid(axis: axis, width: width),
        Column(
          children: [
            for (final row in rows)
              SizedBox(
                key: ValueKey('plans-flat-row-${row.plan.id}'),
                height: 30,
                child: Stack(
                  children: [
                    Positioned(
                      left: 22,
                      top: 8,
                      right: 0,
                      height: 12,
                      child: _PlanBar(
                        row: row,
                        axis: axis,
                        width: width - 22,
                        height: 12,
                      ),
                    ),
                  ],
                ),
              ),
          ],
        ),
      ],
    );
  }
}

/// burn: per-plan daily heatmap strips (cell opacity = day tokens) + the
/// bottom burn strip (tok/day bars + cumulative cost line), including the
/// muted 'unattributed' row when the rollup carries one.
class _BurnChart extends StatelessWidget {
  final List<PlanRow> rows;
  final UsageRollup rollup;
  final _AxisWindow axis;
  final double width;

  const _BurnChart({
    required this.rows,
    required this.rollup,
    required this.axis,
    required this.width,
  });

  @override
  Widget build(BuildContext context) {
    final hasUnattributed = rollup.available && rollup.unattributed.tokens > 0;
    return Column(
      key: const ValueKey('plans-chart-burn'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final row in rows)
          SizedBox(
            key: ValueKey('plans-burn-row-${row.plan.id}'),
            height: 26,
            child: _BurnStripRow(
              row: row,
              rollup: rollup,
              axis: axis,
              width: width,
            ),
          ),
        if (hasUnattributed)
          SizedBox(
            key: const ValueKey('plans-burn-unattributed'),
            height: 26,
            child: _UnattributedRow(rollup: rollup, axis: axis, width: width),
          ),
        if (rollup.available) _BurnTotalsRow(rollup: rollup, width: width),
        if (!rollup.available)
          Padding(
            padding: const EdgeInsets.all(12),
            child: Text(
              rollup.note,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.yellowWarning,
              ),
            ),
          ),
      ],
    );
  }
}

/// One heatmap strip: left state dot + title, then per-day cells sized by
/// the axis with opacity scaled to the plan's peak day.
class _BurnStripRow extends ConsumerWidget {
  final PlanRow row;
  final UsageRollup rollup;
  final _AxisWindow axis;
  final double width;

  const _BurnStripRow({
    required this.row,
    required this.rollup,
    required this.axis,
    required this.width,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final color = planStateColor(row.plan.state);
    final days = rollup.available
        ? rollup.daysFor(row.plan.id)
        : const <UsageDay>[];
    final peak = days.isEmpty
        ? 0
        : days.map((d) => d.tokens).reduce((a, b) => a > b ? a : b);
    final cellW = width / axis.days;

    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: () =>
          ref.read(selectedPlanIdProvider.notifier).state = row.plan.id,
      child: Stack(
        children: [
          Positioned(
            left: 6,
            top: 0,
            bottom: 0,
            width: 140,
            child: Row(
              children: [
                Container(
                  width: 7,
                  height: 7,
                  margin: const EdgeInsets.only(right: 5),
                  decoration: BoxDecoration(
                    color: color,
                    shape: BoxShape.circle,
                  ),
                ),
                Expanded(
                  child: Text(
                    row.plan.title.toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.label.copyWith(
                      color: CyberpunkColors.active.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
              ],
            ),
          ),
          for (final day in days)
            if (day.tokens > 0)
              Positioned(
                left: 150 + width * axis.fracDate(_parseDay(day.date)),
                top: 5,
                width: (cellW - 2).clamp(1.0, cellW),
                height: 16,
                child: Consumer(
                  builder: (context, ref, _) {
                    final sel =
                        ref.watch(selectedPlanIdProvider) == row.plan.id;
                    return GestureDetector(
                      onTap: () =>
                          ref.read(selectedPlanIdProvider.notifier).state =
                              row.plan.id,
                      child: Container(
                        decoration: BoxDecoration(
                          color: color.withValues(
                            alpha:
                                (0.12 +
                                        0.8 *
                                            (day.tokens /
                                                (peak <= 0 ? 1 : peak)))
                                    .clamp(0.0, 0.92),
                          ),
                          borderRadius: BorderRadius.circular(2),
                          border: sel
                              ? Border.all(
                                  color: CyberpunkColors.orangePrimary,
                                  width: 1,
                                )
                              : null,
                        ),
                      ),
                    );
                  },
                ),
              ),
        ],
      ),
    );
  }

  static DateTime _parseDay(String date) {
    final parts = date.split('-');
    if (parts.length != 3) return DateTime.now();
    return DateTime.utc(
      int.tryParse(parts[0]) ?? 0,
      int.tryParse(parts[1]) ?? 1,
      int.tryParse(parts[2]) ?? 1,
    );
  }
}

/// The muted 'unattributed' burn row — honest data, same cell geometry.
class _UnattributedRow extends StatelessWidget {
  final UsageRollup rollup;
  final _AxisWindow axis;
  final double width;

  const _UnattributedRow({
    required this.rollup,
    required this.axis,
    required this.width,
  });

  @override
  Widget build(BuildContext context) {
    final days = rollup.unattributed.days;
    final peak = days.isEmpty
        ? 0
        : days.map((d) => d.tokens).reduce((a, b) => a > b ? a : b);
    final cellW = width / axis.days;

    return Stack(
      children: [
        Positioned(
          left: 6,
          top: 0,
          bottom: 0,
          width: 140,
          child: Align(
            alignment: Alignment.centerLeft,
            child: Text(
              'unattributed',
              style: CyberpunkTypography.label.copyWith(
                color: CyberpunkColors.active.textMuted.withValues(alpha: 0.7),
                fontSize: 11,
              ),
            ),
          ),
        ),
        for (final day in days)
          if (day.tokens > 0)
            Positioned(
              left:
                  150 +
                  width * axis.fracDate(_BurnStripRow._parseDay(day.date)),
              top: 5,
              width: (cellW - 2).clamp(1.0, cellW),
              height: 16,
              child: Container(
                decoration: BoxDecoration(
                  color: CyberpunkColors.active.textMuted.withValues(
                    alpha: (0.08 + 0.5 * (day.tokens / (peak <= 0 ? 1 : peak)))
                        .clamp(0.0, 0.6),
                  ),
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
            ),
      ],
    );
  }
}

/// Bottom burn strip: tok/day bars (project-wide) with a cumulative-cost
/// overlay label — geometry matches the heatmap strips; the cumulative
/// line renders as a per-day stacked fill whose height is the running
/// cost share (an SVG-free polyline equivalent in plain containers).
class _BurnTotalsRow extends StatelessWidget {
  final UsageRollup rollup;
  final double width;

  const _BurnTotalsRow({required this.rollup, required this.width});

  @override
  Widget build(BuildContext context) {
    // Aggregate per-day tokens + cumulative cost across all plan buckets.
    final perDay = <String, int>{};
    var totalCost = 0.0;
    for (final b in rollup.plans) {
      totalCost += b.costUsd;
      for (final d in b.days) {
        perDay[d.date] = (perDay[d.date] ?? 0) + d.tokens;
      }
    }
    if (rollup.unattributed.tokens > 0) {
      for (final d in rollup.unattributed.days) {
        perDay[d.date] = (perDay[d.date] ?? 0) + d.tokens;
      }
    }
    final dates = perDay.keys.toList()..sort();
    final peak = perDay.values.isEmpty
        ? 0
        : perDay.values.reduce((a, b) => a > b ? a : b);
    final axis = _AxisWindow.forNow();
    final cellW = width / axis.days;

    // Cumulative cost shares for the running line (day -> cumulative cost).
    final costByDay = <String, double>{};
    for (final b in rollup.plans) {
      for (final d in b.days) {
        costByDay[d.date] = (costByDay[d.date] ?? 0) + d.costUsd;
      }
    }
    final costDates = costByDay.keys.toList()..sort();
    var cum = 0.0;
    final cumPoints = <_CumPoint>[];
    for (final date in costDates) {
      cum += costByDay[date] ?? 0;
      cumPoints.add(_CumPoint(date, totalCost <= 0 ? 0 : cum / totalCost));
    }

    return Container(
      key: const ValueKey('plans-burn-strip'),
      height: 96,
      margin: const EdgeInsets.only(top: 8),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: CyberpunkColors.lightGray)),
      ),
      child: Stack(
        children: [
          Positioned(
            left: 6,
            top: 8,
            width: 140,
            child: Text(
              'burn · 30d',
              style: CyberpunkTypography.label.copyWith(
                color: CyberpunkColors.orangePrimary,
                fontSize: 11,
              ),
            ),
          ),
          // tok/day bars
          for (final date in dates)
            if (perDay[date]! > 0)
              Positioned(
                left:
                    150 + width * axis.fracDate(_BurnStripRow._parseDay(date)),
                bottom: 0,
                width: (cellW - 2).clamp(1.0, cellW),
                height:
                    2 +
                    ((perDay[date]! / (peak <= 0 ? 1 : peak)) * 74).clamp(
                      0.0,
                      74.0,
                    ),
                child: Container(
                  decoration: BoxDecoration(
                    color: CyberpunkColors.orangePrimary.withValues(
                      alpha: 0.75,
                    ),
                    borderRadius: const BorderRadius.vertical(
                      top: Radius.circular(2),
                    ),
                  ),
                ),
              ),
          // cumulative cost line: small markers per day (running share of
          // total cost) — drawn as 2px dots so the ramp is visible.
          for (final p in cumPoints)
            Positioned(
              left:
                  150 +
                  width * axis.fracDate(_BurnStripRow._parseDay(p.date)) -
                  1,
              bottom: 2 + 74 * p.share,
              width: 3,
              height: 3,
              child: Container(
                decoration: BoxDecoration(
                  color: CyberpunkColors.yellowWarning,
                  shape: BoxShape.circle,
                ),
              ),
            ),
          Positioned(
            right: 8,
            top: 8,
            child: Text(
              'tok/day · cum \$ ends \$${rollup.totalCostUsd.toStringAsFixed(2)} · peak ${_fmtTok(peak)}/day',
              style: CyberpunkTypography.label.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 10,
              ),
            ),
          ),
        ],
      ),
    );
  }

  static String _fmtTok(int t) => t >= 1000000
      ? '${(t / 1000000).toStringAsFixed(1)}m'
      : t >= 1000
      ? '${(t / 1000).round()}k'
      : '$t';
}

class _CumPoint {
  final String date;
  final double share; // 0..1 of total cost
  const _CumPoint(this.date, this.share);
}

// =====================================================================
// Detail pane (400px, collapsible)
// =====================================================================

class _DetailChevronPane extends ConsumerWidget {
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final hidden = ref.watch(plansDetailHiddenProvider);
    if (hidden) return const SizedBox.shrink();
    return Container(
      key: const ValueKey('plans-detail-pane'),
      width: 400,
      decoration: BoxDecoration(
        border: Border(left: BorderSide(color: CyberpunkColors.lightGray)),
      ),
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(14),
        child: _DetailPaneBody(),
      ),
    );
  }
}

class _DetailPaneBody extends ConsumerWidget {
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final plansState = ref.watch(plansForProjectProvider);
    final plans = plansState.value ?? const <PlanRow>[];
    final rollup = ref.watch(planUsageRollupProvider).value;
    final sessionId = ref.watch(activeSessionProvider)?.id;
    final selected = ref.watch(selectedPlanIdProvider);
    final global = ref.watch(projectScopeProvider) == ProjectScope.global;

    PlanRow? row;
    if (selected != null) {
      for (final r in plans) {
        if (r.plan.id == selected) {
          row = r;
          break;
        }
      }
    }
    // E-3: a selection that is not in THIS project's fetched list
    // (deleted plan, renamed/moved project, or a cross-project search
    // landing) used to fall through to `plans.first`, silently rendering
    // a DIFFERENT plan's phases, artifacts and gate cards under the
    // operator's selection. Render an explicit state instead. No
    // selection at all still defaults to the first row (mockup
    // behaviour), and while the plans are still loading nothing is
    // claimed either way.
    final selectionMissing =
        selected != null && plansState.hasValue && row == null;
    if (selected == null) {
      row = plans.isEmpty ? null : plans.first;
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'detail',
          style: CyberpunkTypography.label.copyWith(
            color: CyberpunkColors.active.textMuted,
            fontSize: 10,
            letterSpacing: 0.8,
          ),
        ),
        const SizedBox(height: 8),
        // Strategic task-gate cards (approve / compiler draft / wait
        // states) live in tasks.db and render above the plans.db detail,
        // distinct surfaces — preserved from the pre-rebuild tab.
        _TaskGateSection(sessionId: sessionId),
        if (selectionMissing)
          Padding(
            key: const ValueKey('plans-detail-selection-missing'),
            padding: const EdgeInsets.symmetric(vertical: 20),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  global
                      ? 'selection not found'
                      : 'selection not in this project',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.yellowWarning,
                  ),
                ),
                const SizedBox(height: 4),
                Text(
                  global
                      ? 'the selected plan was not found (deleted, replaced, '
                            'or outside this view) - nothing is shown in its '
                            'place'
                      : 'the selected plan is not in this project (deleted, '
                            'moved, or found in another project) - nothing is '
                            'shown in its place',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.textMuted,
                  ),
                ),
                if (plans.isNotEmpty)
                  TextButton(
                    key: const ValueKey('plans-detail-select-first'),
                    onPressed: () {
                      ref.read(selectedPlanIdProvider.notifier).state =
                          plans.first.plan.id;
                    },
                    child: const Text(
                      'select first plan',
                      style: CyberpunkTypography.bodySmall,
                    ),
                  ),
              ],
            ),
          )
        else if (row == null)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 20),
            child: Text(
              'select a plan from the table or chart',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          )
        else ...[
          Text(
            row.plan.title.toLowerCase(),
            style: CyberpunkTypography.headlineMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
              fontSize: 14,
            ),
          ),
          const SizedBox(height: 4),
          _StateBadge(state: row.plan.state),
          if (row.plan.description.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              row.plan.description,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          ],
          const SizedBox(height: 12),
          // progress
          // ignore: prefer_const_constructors
          _DetailLabel('progress'),
          _DetailProgressBar(pct: row.percentComplete()),
          _kv('completion', '${row.percentComplete()}%'),
          if (row.projectName != null)
            _kv('project', row.projectName!.toLowerCase()),
          _kv(
            'window',
            '${_fmtDate(row.plan.createdAt)} -> ${_fmtDate(row.endOfWindow())}',
          ),
          _kv('duration', '${row.spanDays()}d'),
          // tokens / cost split
          // ignore: prefer_const_constructors
          _DetailLabel('tokens / cost split'),
          if (rollup != null && rollup.available) ...[
            _kv('tokens', _fmtTok(rollup.tokensFor(row.plan.id))),
            _kv('cost', '\$${rollup.costFor(row.plan.id).toStringAsFixed(2)}'),
            // Session-fallback portion (heuristic attribution: call
            // session matched the plan's source session, no task).
            if (rollup.viaSessionTokensFor(row.plan.id) > 0)
              _kv(
                'via session*',
                '${_fmtTok(rollup.viaSessionTokensFor(row.plan.id))} '
                    '· \$${rollup.viaSessionCostFor(row.plan.id).toStringAsFixed(2)}',
              ),
            if (rollup.viaSessionTokensFor(row.plan.id) > 0)
              Text(
                '* session-matched spend (heuristic, not task-verified)',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                  fontSize: 10,
                ),
              ),
          ] else
            Text(
              rollup?.note ?? 'usage data unavailable',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.yellowWarning,
                fontSize: 11,
              ),
            ),
          _kv('phases', '${row.plan.phases.length}'),
          // produces / consumes artifacts
          if (row.plan.phases.any((p) => p.produces.isNotEmpty)) ...[
            // ignore: prefer_const_constructors
            _DetailLabel('produces'),
            for (final phase in row.plan.phases)
              for (final artifact in phase.produces)
                _ArtifactLine(artifact: artifact, produces: true),
          ],
          if (row.plan.phases.any((p) => p.consumes.isNotEmpty)) ...[
            // ignore: prefer_const_constructors
            _DetailLabel('consumes'),
            for (final phase in row.plan.phases)
              for (final artifact in phase.consumes)
                _ArtifactLine(artifact: artifact, produces: false),
          ],
          // phases with expand/collapse
          // ignore: prefer_const_constructors
          _DetailLabel('phases'),
          for (var i = 0; i < row.plan.phases.length; i++)
            _PhaseAccordion(phase: row.plan.phases[i], index: i),
        ],
      ],
    );
  }

  Widget _kv(String label, String value) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(
        mainAxisAlignment: MainAxisAlignment.spaceBetween,
        children: [
          Text(
            label,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.active.textMuted,
              fontSize: 11,
            ),
          ),
          Text(
            value,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.veryLightGray,
              fontSize: 11,
              fontFamily: 'SourceCodePro',
            ),
          ),
        ],
      ),
    );
  }

  static String _fmtDate(DateTime d) => '${d.month}/${d.day}';
  static String _fmtTok(int t) => t >= 1000000
      ? '${(t / 1000000).toStringAsFixed(1)}m'
      : t >= 1000
      ? '${(t / 1000).round()}k'
      : '$t';
}

class _DetailLabel extends StatelessWidget {
  final String text;
  const _DetailLabel(this.text);

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(top: 14, bottom: 6),
      child: Text(
        text,
        style: CyberpunkTypography.label.copyWith(
          color: CyberpunkColors.active.textMuted,
          fontSize: 10,
          letterSpacing: 0.8,
        ),
      ),
    );
  }
}

class _DetailProgressBar extends StatelessWidget {
  final int pct;
  const _DetailProgressBar({required this.pct});

  @override
  Widget build(BuildContext context) {
    return ClipRRect(
      borderRadius: BorderRadius.circular(3),
      child: SizedBox(
        height: 6,
        child: Stack(
          children: [
            Container(color: CyberpunkColors.lightGray.withValues(alpha: 0.2)),
            FractionallySizedBox(
              widthFactor: pct / 100,
              child: Container(color: CyberpunkColors.orangePrimary),
            ),
          ],
        ),
      ),
    );
  }
}

class _ArtifactLine extends StatelessWidget {
  final PlanArtifact artifact;
  final bool produces;

  const _ArtifactLine({required this.artifact, required this.produces});

  @override
  Widget build(BuildContext context) {
    final color = produces
        ? CyberpunkColors.greenSuccess
        : CyberpunkColors.orangePrimary;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 1),
      child: Text.rich(
        TextSpan(
          children: [
            TextSpan(
              text: produces ? '✓ ' : '▸ ',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: color,
                fontSize: 11,
              ),
            ),
            TextSpan(
              text: artifact.name.toLowerCase(),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: color,
                fontSize: 11,
              ),
            ),
            TextSpan(
              text:
                  ' (${artifact.kind.toLowerCase()}${artifact.required ? ', required' : ''})',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 11,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Detail phases with expand/collapse (mockup `.phase.open`).
class _PhaseAccordion extends ConsumerStatefulWidget {
  final PlanPhase phase;
  final int index;

  const _PhaseAccordion({required this.phase, required this.index});

  @override
  ConsumerState<_PhaseAccordion> createState() => _PhaseAccordionState();
}

class _PhaseAccordionState extends ConsumerState<_PhaseAccordion> {
  bool _open = false;

  @override
  Widget build(BuildContext context) {
    final phase = widget.phase;
    final pct = phase.totalSteps <= 0
        ? 0
        : ((phase.completedSteps / phase.totalSteps) * 100).round().clamp(
            0,
            100,
          );
    return Container(
      key: ValueKey('plans-phase-${widget.index}'),
      margin: const EdgeInsets.only(bottom: 6),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        border: Border.all(color: CyberpunkColors.lightGray),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          InkWell(
            onTap: () => setState(() => _open = !_open),
            child: ConstrainedBox(
              // C4: iOS accordion header meets the 44pt touch target height.
              constraints: BoxConstraints(
                minHeight: isIosPlatform ? kIosTouchTarget : 0,
              ),
              child: Row(
                children: [
                  Icon(
                    _open
                        ? Icons.keyboard_arrow_down
                        : Icons.keyboard_arrow_right,
                    size: 12,
                    color: CyberpunkColors.active.textMuted,
                  ),
                  const SizedBox(width: 6),
                  Text(
                    '${widget.index + 1}',
                    style: CyberpunkTypography.label.copyWith(
                      color: CyberpunkColors.orangePrimary,
                      fontSize: 11,
                    ),
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      phase.name.toLowerCase(),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.veryLightGray,
                      ),
                    ),
                  ),
                  Text(
                    '${phase.completedSteps}/${phase.totalSteps} steps · $pct%',
                    style: CyberpunkTypography.label.copyWith(
                      color: CyberpunkColors.active.textMuted,
                      fontSize: 11,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                ],
              ),
            ),
          ),
          if (_open) ...[
            const SizedBox(height: 6),
            ClipRRect(
              borderRadius: BorderRadius.circular(3),
              child: SizedBox(
                height: 4,
                child: Stack(
                  children: [
                    Container(
                      color: CyberpunkColors.lightGray.withValues(alpha: 0.2),
                    ),
                    FractionallySizedBox(
                      widthFactor: pct / 100,
                      child: Container(color: CyberpunkColors.orangePrimary),
                    ),
                  ],
                ),
              ),
            ),
            const SizedBox(height: 4),
            Text(
              'steps done ${phase.completedSteps} / ${phase.totalSteps}',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 11,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _StateBadge extends StatelessWidget {
  final String state;
  const _StateBadge({required this.state});

  @override
  Widget build(BuildContext context) {
    final color = planStateColor(state);
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.15),
        border: Border.all(color: color, width: 1),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Text(
        state.replaceAll('_', ' '),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontFamily: 'SourceCodePro',
          fontSize: 10,
        ),
      ),
    );
  }
}

// =====================================================================
// State color mapping (mockup STATE_COLOR over palette roles only)
// =====================================================================

Color planStateColor(String state) {
  switch (state) {
    case 'completed':
    case 'confirmed':
    case 'merged':
      return CyberpunkColors.greenSuccess;
    case 'pending_approval':
    case 'awaiting_approval':
    case 'awaiting_gate':
      return CyberpunkColors.orangePrimary;
    case 'approved':
    case 'executing':
      return CyberpunkColors.yellowWarning;
    case 'cancelled':
    case 'failed':
      return CyberpunkColors.redAlert;
    default:
      return CyberpunkColors.active.textMuted; // draft / paused / unknown
  }
}

// =====================================================================
// Visible rows (filter + selection-consistency helper)
// =====================================================================

final visiblePlanRowsProvider = Provider<List<PlanRow>>((ref) {
  final plans = ref.watch(plansForProjectProvider).value ?? const <PlanRow>[];
  final filter = ref.watch(planStateFilterProvider);
  return plans.where((r) => r.matchesFilter(filter)).toList(growable: false);
});

// =====================================================================
// Strategic task-gate cards — PORTED VERBATIM from the pre-rebuild
// plans_tab.dart (approve/reject/revise + seal + wait states, session
// scoping, WS-triggered reload in PlansTab.initState). Behavior unchanged.
// =====================================================================

/// Compress a fetch failure into its first line for inline notes. The
/// clients throw raw multi-line `DioException` essays (the overwatch
/// provider's `_describe` exists for the same reason), and an inline row
/// has room for the cause, not the stack.
String _shortFailure(Object error) {
  final text = error
      .toString()
      .split('\n')
      .firstWhere(
        (line) => line.trim().isNotEmpty,
        orElse: () => 'unknown error',
      )
      .trim();
  return text.length <= 140 ? text : '${text.substring(0, 139)}...';
}

/// Lists the awaiting_approval / compiler-draft / wait-state tasks and
/// renders one actionable card per gate. Read-only until the user acts:
/// no card ever calls approveTask/rejectTask/sealTask by itself.
class _TaskGateSection extends ConsumerWidget {
  final String? sessionId;

  const _TaskGateSection({this.sessionId});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final taskState = ref.watch(taskProvider);
    final tasks = taskState.tasks;
    // E-7 (bughunt 2026-12-27): this section read only `.tasks`, so a
    // failed loadTasks (fired from PlansTab.initState) rendered exactly
    // what "no pending approvals" renders — the most consequential false
    // negative on this surface. With no rows to show, name the failure and
    // offer the retry instead of an empty result.
    if (tasks.isEmpty) {
      final error = taskState.error;
      if (error != null) {
        return Padding(
          key: const ValueKey('plans-gate-error'),
          padding: const EdgeInsets.only(bottom: 12),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  'task list unavailable - retry to load the gates',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                  ),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              TextButton.icon(
                key: const ValueKey('plans-gate-error-retry'),
                onPressed: () => ref.read(taskProvider.notifier).loadTasks(),
                icon: const Icon(Icons.refresh, size: 16),
                label: const Text(
                  'retry',
                  style: CyberpunkTypography.bodySmall,
                ),
              ),
            ],
          ),
        );
      }
    }
    // Session scoping (TUI parity, internal/tui/models/plans.go
    // pendingTaskGatesForFilter): an empty filter shows every gate, a
    // task with an empty/null session id (legacy publisher / rebind
    // window) shows in every filter, and only an explicit FOREIGN
    // session id is dropped.
    final filter = sessionId ?? '';
    final scoped = tasks.where((t) {
      if (filter.isEmpty) return true;
      final taskSession = t.sessionId ?? '';
      return taskSession.isEmpty || taskSession == filter;
    });
    final pendingApproval = scoped
        .where((t) => t.status == 'awaiting_approval')
        .toList(growable: false);
    final drafts = scoped
        .where((t) => t.status == 'planning' && _draftMarkdownOf(t) != null)
        .toList(growable: false);
    final waiting = scoped
        .where((t) => _waitStateCopy(t.status) != null)
        .toList(growable: false);

    if (pendingApproval.isEmpty && drafts.isEmpty && waiting.isEmpty) {
      return const SizedBox.shrink();
    }

    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      padding: const EdgeInsets.only(bottom: 12),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (final task in pendingApproval) ...[
            _ApprovalTaskCard(task: task, sessionId: sessionId),
            const SizedBox(width: 12),
          ],
          for (final task in drafts) ...[
            _SealTaskCard(task: task),
            const SizedBox(width: 12),
          ],
          for (final task in waiting) ...[
            _WaitStateCard(task: task),
            const SizedBox(width: 12),
          ],
        ],
      ),
    );
  }

  /// Actionable copy for wait states that used to render as silent gray
  /// badges (T3): hostile review skipped and await-seal are WAITING ON
  /// THE USER, not dead ends.
  static String? _waitStateCopy(String status) {
    switch (status) {
      case 'hostile_skipped':
        return 'hostile review skipped - configure a critique model to '
            'harden this plan before it runs';
      case 'await_seal':
        return 'awaiting your seal - review the compiled draft and seal '
            'it to start execution';
      case 'compile_failed':
        return 'compile failed - fix the draft and seal again';
      default:
        return null;
    }
  }
}

/// C2 strategic-gate card: step summary + approve/reject wired to
/// approveTask/rejectTask (task endpoints, never the plans.db gate).
/// Reject opens a reason dialog and forwards the full reason; it can
/// never reach the approve seam.
class _ApprovalTaskCard extends ConsumerWidget {
  final Task task;
  final String? sessionId;

  const _ApprovalTaskCard({required this.task, this.sessionId});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final notifier = ref.read(taskProvider.notifier);
    return _GateCardShell(
      icon: Icons.gavel,
      color: CyberpunkColors.orangePrimary,
      title: 'strategic approval: ${task.title.toLowerCase()}',
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (task.description.isNotEmpty) ...[
            Text(
              task.description,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textPrimary,
              ),
            ),
            const SizedBox(height: 6),
          ],
          _StepSummary(task: task),
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              _ActionButton(
                label: 'approve',
                color: CyberpunkColors.greenSuccess,
                onPressed: () => _confirmApprove(context, ref),
              ),
              _ActionButton(
                label: 'reject',
                color: CyberpunkColors.redAlert,
                onPressed: () => _showTaskRejectDialog(context, notifier),
              ),
            ],
          ),
        ],
      ),
    );
  }

  /// E-6 (bughunt 2026-12-27): approving authorizes execution of a parked
  /// task and cannot be undone, so it confirms first through the repo's
  /// destructive-action dialog (sibling `reject` already opens a reason
  /// dialog) and surfaces a refusal instead of discarding the bool result.
  Future<void> _confirmApprove(BuildContext context, WidgetRef ref) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => DestructiveConfirmationDialog(
        response: {
          'action': 'approve task',
          'summary':
              'approve "${task.title.toLowerCase()}"? approving authorizes '
              'execution of this task and cannot be undone.',
          'reversible': false,
        },
      ),
    );
    if (confirmed != true || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    final ok = await ref.read(taskProvider.notifier).approveTask(task.id);
    if (ok) return;
    final cause = ref.read(taskProvider).error;
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          cause == null || cause.isEmpty
              ? 'failed to approve task'
              : 'failed to approve task: ${_shortFailure(cause)}',
        ),
        backgroundColor: CyberpunkColors.redAlert,
      ),
    );
  }

  void _showTaskRejectDialog(BuildContext context, TaskNotifier notifier) {
    // The controller lives in the dialog's own State (disposed when the
    // route unmounts), NOT via whenComplete on the showDialog future:
    // that future completes at pop() while the exit transition is still
    // rebuilding the TextField, which throws "controller used after
    // being disposed".
    showDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: const Text(
          'reject task',
          style: CyberpunkTypography.headlineMedium,
        ),
        content: _RejectReasonField(
          onSubmit: (reason) {
            notifier.rejectTask(task.id, reason: reason);
            Navigator.pop(ctx);
          },
        ),
      ),
    );
  }
}

/// Reject-reason input + confirm/cancel actions for the strategic task
/// gate. Owns its TextEditingController for its full element lifetime.
class _RejectReasonField extends StatefulWidget {
  final ValueChanged<String> onSubmit;

  const _RejectReasonField({required this.onSubmit});

  @override
  State<_RejectReasonField> createState() => _RejectReasonFieldState();
}

class _RejectReasonFieldState extends State<_RejectReasonField> {
  final controller = TextEditingController();

  @override
  void dispose() {
    controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TextField(
          controller: controller,
          maxLines: 3,
          decoration: const InputDecoration(
            hintText: 'reason for rejection...',
            hintStyle: CyberpunkTypography.bodySmall,
          ),
        ),
        const SizedBox(height: 12),
        Row(
          mainAxisAlignment: MainAxisAlignment.end,
          children: [
            TextButton(
              onPressed: () => Navigator.pop(context),
              child: const Text(
                'cancel',
                style: CyberpunkTypography.bodyMedium,
              ),
            ),
            // LOAD-BEARING: the only action is rejectTask -> task.reject.
            // Rejecting can never approve or execute the task.
            FilledButton(
              style: FilledButton.styleFrom(
                backgroundColor: CyberpunkColors.redAlert,
              ),
              onPressed: () => widget.onSubmit(controller.text),
              child: const Text(
                'reject',
                style: CyberpunkTypography.bodyMedium,
              ),
            ),
          ],
        ),
      ],
    );
  }
}

/// Planned-step rollout summary for the gated task (steps render).
class _StepSummary extends StatelessWidget {
  final Task task;
  const _StepSummary({required this.task});

  @override
  Widget build(BuildContext context) {
    final style = CyberpunkTypography.bodySmall.copyWith(
      color: CyberpunkColors.orangeBright,
    );
    if (task.steps != null && task.steps!.isNotEmpty) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('planned steps (${task.steps!.length}):', style: style),
          for (final step in task.steps!.take(6))
            Text('- ${step.description}', style: style),
        ],
      );
    }
    final jobs = task.totalJobs ?? 0;
    return Text(
      jobs > 0
          ? '$jobs planned steps await your approval'
          : 'plan steps '
                'await your approval',
      style: style,
    );
  }
}

/// Seal surface for a compiler draft: renders the draft markdown inline,
/// warns on raw scaffolds, and offers an explicit seal action. NEVER
/// auto-seals -- sealTask fires only from the button. Compile problems
/// come back as a RESULT and render inline (line + message); the draft
/// stays a draft.
class _SealTaskCard extends ConsumerStatefulWidget {
  final Task task;

  const _SealTaskCard({required this.task});

  @override
  ConsumerState<_SealTaskCard> createState() => _SealTaskCardState();
}

class _SealTaskCardState extends ConsumerState<_SealTaskCard> {
  bool _sealing = false;
  List<Map<String, dynamic>> _problems = const [];
  Map<String, dynamic>? _sealed;
  String? _sealError;

  Future<void> _seal() async {
    // Explicit user action only. No route to this method runs at render.
    setState(() {
      _sealing = true;
      _problems = const [];
      _sealed = null;
      _sealError = null;
    });
    try {
      final result = await ref.read(sdkClientProvider).sealTask(widget.task.id);
      if (!mounted) return;
      setState(() {
        _sealing = false;
        if (result['status'] == 'problems') {
          // Problems are a result, not an error: render inline, stay draft.
          _problems = (result['problems'] as List? ?? const [])
              .whereType<Map>()
              .map((p) => Map<String, dynamic>.from(p))
              .toList(growable: false);
        } else {
          _sealed = result;
        }
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _sealing = false;
        _sealError = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final task = widget.task;
    final markdown = _draftMarkdownOf(task) ?? '';
    final rawScaffold = _isRawScaffold(markdown);

    return _GateCardShell(
      icon: Icons.verified_outlined,
      color: CyberpunkColors.orangeBright,
      title: 'compiler draft: ${task.title.toLowerCase()}',
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (rawScaffold && _sealed == null) ...[
            Text(
              'warning: raw scaffold - Decisions and Phases are empty; '
              'sealing this draft will fail to compile',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.redAlert,
              ),
            ),
            const SizedBox(height: 6),
          ],
          ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 220, maxWidth: 420),
            child: SingleChildScrollView(
              child: SelectableText(
                markdown,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textPrimary,
                  fontFamily: 'SourceCodePro',
                ),
              ),
            ),
          ),
          const SizedBox(height: 10),
          if (_sealed != null)
            Text(
              'sealed (${_sealed!['mode'] ?? 'flat'}, hash '
              '${_sealed!['hash'] ?? '?'}) - execution dispatched',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.greenSuccess,
              ),
            )
          else ...[
            Wrap(
              spacing: 8,
              runSpacing: 8,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                _ActionButton(
                  label: 'seal',
                  color: CyberpunkColors.orangeBright,
                  onPressed: _sealing ? null : () => _seal(),
                ),
                if (_sealing)
                  SizedBox(
                    width: 14,
                    height: 14,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      valueColor: AlwaysStoppedAnimation(
                        CyberpunkColors.orangeBright,
                      ),
                    ),
                  ),
              ],
            ),
            if (_problems.isNotEmpty) ...[
              const SizedBox(height: 8),
              Text(
                'compile problems (${_problems.length}) - draft stays a '
                'draft:',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.redAlert,
                  fontWeight: FontWeight.bold,
                ),
              ),
              for (final p in _problems)
                Text(
                  'line ${p['line'] ?? '?'}: ${p['message'] ?? ''}',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                    fontFamily: 'SourceCodePro',
                  ),
                ),
            ],
            if (_sealError != null)
              Text(
                _sealError!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.redAlert,
                ),
              ),
          ],
        ],
      ),
    );
  }
}

/// T3: actionable wait state (never a silent gray badge).
class _WaitStateCard extends StatelessWidget {
  final Task task;

  const _WaitStateCard({required this.task});

  @override
  Widget build(BuildContext context) {
    final copy = _TaskGateSection._waitStateCopy(task.status) ?? task.status;
    return _GateCardShell(
      icon: Icons.hourglass_bottom,
      color: CyberpunkColors.orangePrimary,
      title: 'waiting: ${task.title.toLowerCase()}',
      child: Text(
        copy,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.orangeBright,
        ),
      ),
    );
  }
}

class _GateCardShell extends StatelessWidget {
  final IconData icon;
  final Color color;
  final String title;
  final Widget child;

  const _GateCardShell({
    required this.icon,
    required this.color,
    required this.title,
    required this.child,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      width: 460,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray,
        border: Border.all(color: color, width: 1),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(icon, size: 16, color: color),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  title,
                  style: CyberpunkTypography.bodyMedium.copyWith(color: color),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          child,
        ],
      ),
    );
  }
}

class _ActionButton extends StatelessWidget {
  final String label;
  final Color color;
  final VoidCallback? onPressed;

  const _ActionButton({
    required this.label,
    required this.color,
    required this.onPressed,
  });

  @override
  Widget build(BuildContext context) {
    return FilledButton(
      style: FilledButton.styleFrom(backgroundColor: color),
      onPressed: onPressed,
      child: Text(
        label,
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.black,
        ),
      ),
    );
  }
}

/// Extract the compiler draft markdown from task metadata
/// (`plan_draft.markdown`), mirroring the plan.draft get shape.
String? _draftMarkdownOf(Task task) {
  final draft = task.metadata?['plan_draft'];
  if (draft is Map) {
    final md = draft['markdown'];
    if (md is String && md.isNotEmpty) return md;
  }
  return null;
}

/// A freshly seeded scaffold has empty Decisions AND empty Phases
/// sections -- not ready to compile; the seal surface warns before any
/// explicit seal.
bool _isRawScaffold(String markdown) {
  if (markdown.isEmpty) return false;
  return _sectionBody(markdown, 'Decisions').isEmpty &&
      _sectionBody(markdown, 'Phases').isEmpty;
}

/// Body text (non-blank lines) of a `## Heading` section.
String _sectionBody(String markdown, String heading) {
  final out = <String>[];
  var inSection = false;
  for (final line in markdown.split('\n')) {
    final trimmed = line.trim();
    if (trimmed.startsWith('## ')) {
      if (inSection) break;
      inSection =
          trimmed.substring(3).trim().toLowerCase() == heading.toLowerCase();
      continue;
    }
    if (inSection && trimmed.isNotEmpty) out.add(trimmed);
  }
  return out.join(' ');
}

// Plan actions (approve/reject/confirm/revise) remain reachable through
// the existing planProvider wiring: pending_approval plans still render
// their gate affordances via the strategic-gate cards above, and the
// plan actions live on the plan detail of the session-info overlay and
// the drawer. (Preserved wiring — no behavior change to the actions
// themselves.)
