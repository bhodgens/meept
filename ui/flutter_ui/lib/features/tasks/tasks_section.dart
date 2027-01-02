import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/api_models.dart' show Plan, Project, Task;
import '../../models/task_step_detail.dart';
import '../../providers/providers.dart';
import '../../services/sdk_client.dart' show SdkApiException;
import '../../theme/app_palette.dart' show AppPalette;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/error_banner.dart' show ErrorText;
import '../../widgets/loading.dart' show LoadingNote;
import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'tasks_selection.dart' show activeTaskProvider;

/// iOS hit-target floor wrapper: enforces the 44pt minimum box on iOS and
/// returns [child] untouched on desktop (desktop layout stays byte-identical).
Widget _iosTouchBox(Widget child) {
  if (!isIosPlatform) return child;
  return ConstrainedBox(
    constraints: const BoxConstraints(
      minWidth: kIosTouchTarget,
      minHeight: kIosTouchTarget,
    ),
    child: child,
  );
}

/// Rail Tasks section — the owner-picked 302-tree-outline surface
/// (`.scratch/sketches/tasks-visualization/302-tree-outline/index.html`),
/// promoted from the retired drawer tab to the full-width centre pane.
///
/// Layout (mockup `#main`): a state filter strip over a two-pane split —
///   * TREE pane (`#treePane`): goal head -> plan block -> phase sub-groups
///     -> task rows (status glyph, id, name, jobs, live duration for
///     non-terminal tasks), with the selected task's steps nested under it.
///   * DETAIL pane (`#detail`): the task inspector — header (state / agent /
///     plan / phase / started / elapsed), the grouped step table, and the
///     per-step evidence + tool-call timeline block for the inspected step.
/// Keyboard grammar (mockup `document.keydown`): j/k move, enter open, +/-
/// collapse, escape backs the inspector out one level; the same actions are
/// reachable by mouse click on rows, chips and plan/goal heads.
///
/// This is the ONLY tasks surface: the context-drawer Tasks tab and the
/// legacy `features/tasks/tasks_tab.dart` master-detail pane were retired
/// with it (one surface owns tasks), and `section_content.dart` maps
/// [GuiSection.tasks] here.
///
/// Data path — providers only, no new network layer:
///  * project scope: [activeProjectProvider] (explicit pick) else
///    [resolveActiveProjectProvider] (the daemon's active project). The
///    tree shows the tasks whose `project_dir` sits under that project, so
///    switching the active project re-scopes and refetches — a previous
///    project's rows can never leak into the new one.
///  * tree: [taskProvider] (the shell/connection refresh owns the load; a
///    project switch re-reads it) + [planProvider] (auto-seeded on first
///    construction — B-02 — and joined via plan.task_id / goal_id, with the
///    IC2 plan_id/plan_name fallbacks).
///  * phase data: listTasks rows carry no steps, so the tree's phase level
///    comes from a bounded, generation-guarded steps prefetch
///    ([_prefetchPhaseSteps]) armed on the POL-05 activation-timer idiom
///    (1s timer, cancelled on dispose) and re-armed from provider listeners
///    when new task ids arrive. The plain tree renders while it loads; a
///    failure silently falls back to no phase level.
///  * inspector + step detail: one bounded `tasks/{id}/steps` fetch per
///    opened task (fresh on open, deduped in flight, generation guarded),
///    plus one `tasks/steps/{step_id}/tool-calls` ledger fetch per inspected
///    step.
///  * live durations: a single 1s local ticker ([_ticker]) repaints the
///    section; it performs no I/O, so it is gated by TickerMode/visibility
///    only. There is no step poll (the retired drawer's 5s refresh is gone).
class TasksSection extends ConsumerStatefulWidget {
  const TasksSection({super.key, this.clock});

  /// Wall-clock seam for the live duration ticker. Tests inject a
  /// controllable clock so the rendered duration advances deterministically
  /// under `tester.pump(Duration(seconds: 1))`; production uses
  /// [DateTime.now].
  final DateTime Function()? clock;

  @override
  ConsumerState<TasksSection> createState() => _TasksSectionState();
}

/// Sentinel [_TasksSectionState._projectKey] for global scope ("all
/// projects"): distinct from the '' no-project key so a scope switch always
/// clears per-project caches and re-groups every plan.
const String _kGlobalProjectKey = '__global__';

/// Server default page for `GET /api/v1/tasks` (internal/comm/http/api_handlers.go
/// parseIntParam(..., 50, 1, 1000)). A saturated page is disclosed in the tree
/// (B-04) instead of silently dropping project-scoped tasks.
const int _taskPageLimit = 50;

class _TasksSectionState extends ConsumerState<TasksSection> {
  /// State filter ('all' + the real task-state vocabulary, mockup `#filters`).
  String _filter = 'all';

  /// Selected task (the tree row highlight + the detail pane's subject).
  String? _selectedTaskId;

  /// Inspected step id inside the detail pane (level 3 block under the step
  /// table). Null = the plain task inspector.
  String? _inspectedStepId;

  /// Collapse state, keyed by goal key and plan key (mockup
  /// collapsedGoals/collapsedPlans). `+` clears both; `-` collapses the
  /// selected task's plan.
  final Set<String> _collapsedGoals = <String>{};
  final Set<String> _collapsedPlans = <String>{};

  /// Stable per-task focus nodes for the tree rows.
  final Map<String, FocusNode> _taskRowFocusNodes = {};

  /// Keyboard focus for the section's j/k/enter/+/- grammar.
  final FocusNode _sectionFocus = FocusNode(debugLabel: 'tasks-section');

  /// The single local duration ticker (no I/O; visibility-gated).
  Timer? _ticker;

  /// Activation timer for the deferred phase prefetch (POL-05 idiom): the
  /// section performs no HTTP at mount; the bounded steps prefetch starts
  /// after 1s. Re-armed when new task ids arrive; dispose() cancels it.
  Timer? _phaseTimer;

  /// Inspector/step-table steps cache, keyed by task id. Filled only by
  /// [_loadSteps] (fresh on every task open), never by the tree prefetch.
  final Map<String, List<TaskStepDetail>> _stepsCache = {};

  /// Tree-only steps cache for phase grouping. The prefetch fills this so
  /// its snapshot can never suppress or stale the inspector's fetch.
  final Map<String, List<TaskStepDetail>> _phaseStepsCache = {};

  String? _stepsLoading;

  /// Per-task step-fetch error text, keyed by task id so one task's failure
  /// never leaks into another task's inspector.
  final Map<String, String> _stepsErrors = {};
  int _stepsGeneration = 0;

  /// Task ids the bounded phase prefetch already attempted.
  final Set<String> _phaseAttempted = {};
  int _phaseGeneration = 0;

  /// Cap on steps fetches one prefetch pass may issue (bounded on large
  /// task lists). Further passes are re-armed one pass at a time.
  static const int _phasePrefetchLimit = 40;

  /// The project id the current tree was fetched for. A change re-arms the
  /// fetch and clears every per-project cache (cross-project safety).
  String? _projectKey;

  /// A task fetched through the cross-surface seam ([activeTaskProvider])
  /// that is not in the provider's newest-50 page: appended to the scoped
  /// list so the click-through is always visible (B-04 / B-09).
  Task? _externalTask;

  /// Task id to select on the frame after a project-switch reset consumes it
  /// (a click-through that adopts its owning project first).
  String? _pendingSelectAfterSwitch;

  @override
  void initState() {
    super.initState();
    // A link may have set the selection BEFORE this section mounted (search
    // panel / chat bubble / activity list write the seam, then navigate), so
    // adopt the pending request once on the first frame as well.
    final pending = ref.read(activeTaskProvider);
    if (pending != null) {
      _consumeActiveTask(pending);
    }
    // The desktop shell owns the initial task-list load; inside the iOS shell
    // nothing else seeds it, so load once when the provider is still empty.
    // Desktop platforms keep the old behaviour (the shell triggers the load;
    // auto-loading here would flash the error branch in no-route e2e).
    if (isIosPlatform && ref.read(taskProvider).tasks.isEmpty) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        final state = ref.read(taskProvider);
        if (state.tasks.isEmpty && !state.isLoading) {
          unawaited(ref.read(taskProvider.notifier).loadTasks());
        }
      });
    }
    _schedulePhasePrefetch();
  }

  /// B-19: the cross-surface selection is a ONE-SHOT request — clear the
  /// seam once consumed so a later remount never re-opens a stale task.
  void _consumeActiveTask(Task pending) {
    final notifier = ref.read(activeTaskProvider.notifier);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (notifier.state?.id == pending.id) notifier.state = null;
    });
    if (pending.id.isEmpty || _selectedTaskId != null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _selectedTaskId != null) return;
      unawaited(_openFromLink(pending));
    });
  }

  /// Open a task linked from another surface: fetch its document when the
  /// provider page does not carry it, adopt the project that owns its
  /// `project_dir`, then select it (B-09). Never silently lands unselected.
  Future<void> _openFromLink(Task pending) async {
    var task = pending;
    var inProvider = ref
        .read(taskProvider)
        .tasks
        .any((t) => t.id == pending.id);
    if (!inProvider) {
      try {
        final raw = await ref.read(sdkClientProvider).getTask(pending.id);
        if (!mounted) return;
        task = Task.fromJson(raw);
        setState(() => _externalTask = task);
      } catch (e) {
        debugPrint('[tasks] linked task fetch failed for ${pending.id}: $e');
      }
    }
    if (!mounted) return;
    if (!await _adoptProjectForTask(task)) {
      if (!mounted) return;
      _openTask(task.id);
      return;
    }
    if (!mounted) return;
    _pendingSelectAfterSwitch = task.id;
    setState(() {});
  }

  /// Adopt the project whose local path contains [task.projectDir] (project
  /// scope only). Returns true when the active project changed (the project
  /// switch resets the section, so the caller re-selects after the switch).
  Future<bool> _adoptProjectForTask(Task task) async {
    if (ref.read(projectScopeProvider) == ProjectScope.global) return false;
    final dir = _normPath(task.projectDir);
    if (dir.isEmpty) return false;
    try {
      final projects = await ref.read(projectsListProvider.future);
      Project? match;
      var matchLen = -1;
      for (final p in projects) {
        final path = _normPath(p.localPath);
        if (path.isEmpty) continue;
        if ((dir == path || dir.startsWith('$path/')) &&
            path.length > matchLen) {
          match = p;
          matchLen = path.length;
        }
      }
      if (match == null || !mounted) return false;
      final current = ref.read(activeProjectProvider);
      if (current?.id == match.id && (current?.localPath ?? '').isNotEmpty) {
        return false;
      }
      ref.read(activeProjectProvider.notifier).state = match;
      return true;
    } catch (e) {
      debugPrint('[tasks] linked task project lookup failed: $e');
      return false;
    }
  }

  DateTime _now() => (widget.clock ?? DateTime.now)();

  void _schedulePhasePrefetch() {
    _phaseTimer?.cancel();
    _phaseTimer = Timer(const Duration(seconds: 1), () {
      _phaseTimer = null;
      if (!mounted) return;
      unawaited(_prefetchPhaseSteps());
    });
  }

  @override
  void dispose() {
    _stepsGeneration++;
    _phaseGeneration++;
    _phaseTimer?.cancel();
    _phaseTimer = null;
    _ticker?.cancel();
    _ticker = null;
    _sectionFocus.dispose();
    for (final node in _taskRowFocusNodes.values) {
      node.dispose();
    }
    _taskRowFocusNodes.clear();
    super.dispose();
  }

  // ---------------------------------------------------------------------
  // keyboard grammar (mockup: j/k move, enter open, +/- collapse, esc back)
  // ---------------------------------------------------------------------

  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent) return KeyEventResult.ignored;
    final key = event.logicalKey;
    final order = _visibleTaskIds;

    if (key == LogicalKeyboardKey.keyJ || key == LogicalKeyboardKey.arrowDown) {
      _moveSelection(order, 1);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.keyK || key == LogicalKeyboardKey.arrowUp) {
      _moveSelection(order, -1);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter) {
      final id = _selectedTaskId;
      if (id == null) return KeyEventResult.handled;
      if (_inspectedStepId != null) {
        setState(() => _inspectedStepId = null);
      } else {
        _openTask(id);
      }
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.minus ||
        key == LogicalKeyboardKey.underscore) {
      final id = _selectedTaskId;
      if (id == null) return KeyEventResult.handled;
      final task = _findTask(id);
      if (task == null) return KeyEventResult.handled;
      final planKey = _planKeyFor(task);
      if (planKey != null && planKey.isNotEmpty) {
        setState(() => _collapsedPlans.add(planKey));
      }
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.equal || key == LogicalKeyboardKey.add) {
      setState(() {
        _collapsedPlans.clear();
        _collapsedGoals.clear();
      });
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.escape) {
      if (_inspectedStepId != null) {
        setState(() => _inspectedStepId = null);
      } else if (_selectedTaskId != null) {
        setState(() => _selectedTaskId = null);
      }
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  void _moveSelection(List<String> order, int delta) {
    if (order.isEmpty) return;
    final current = _selectedTaskId;
    var index = current == null ? (delta > 0 ? -1 : 0) : order.indexOf(current);
    if (index < 0) index = delta > 0 ? -1 : order.length;
    final next = (index + delta).clamp(0, order.length - 1);
    final id = order[next];
    setState(() {
      _selectedTaskId = id;
      _inspectedStepId = null;
    });
    _taskRowFocusNodes.putIfAbsent(id, () => FocusNode(debugLabel: id));
    // Selection IS the detail pane's subject (mockup: the inspector follows
    // the selection), so a move opens that task's steps like a click does.
    unawaited(_loadSteps(id, force: true));
  }

  Task? _findTask(String id) {
    for (final t in _scopedTasks) {
      if (t.id == id) return t;
    }
    return null;
  }

  // ---------------------------------------------------------------------
  // build
  // ---------------------------------------------------------------------

  /// Tasks in the active project's scope (project_dir under the project
  /// path), unsorted provider order.
  List<Task> _scopedTasks = const [];

  /// Count of provider rows skipped because they carry no attributable
  /// project_dir (rendered as a muted note so rows never vanish silently).
  int _unattributedTasks = 0;

  /// Visible task ids in render order (filtered + not collapsed): the j/k
  /// navigation order and the collapse test's row-count source.
  List<String> _visibleTaskIds = const [];

  /// The tree as last grouped (goal -> plan blocks): the collapse-key lookup
  /// for `-` reads the SAME keys the render used, so a keyboard collapse can
  /// never miss a block a click would hit.
  List<_GoalGroup> _groups = const [];

  @override
  Widget build(BuildContext context) {
    // Re-arm the deferred prefetch when late task rows arrive; re-scope and
    // refetch when the active project switches. Listeners live before the
    // early returns so they stay registered across loading/error builds.
    ref.listen<TaskState>(taskProvider, (previous, next) {
      if (previous == null) return;
      final previousIds = {for (final t in previous.tasks) t.id};
      final hasNewIds = next.tasks.any((t) => !previousIds.contains(t.id));
      if (hasNewIds) _schedulePhasePrefetch();
    });

    // Cross-surface selection (chat bubble / activity / search): those
    // surfaces write [activeTaskProvider] and navigate here; adopt the
    // request as this section's selection and clear the one-shot seam
    // (B-19: it used to remain set and re-open on every remount).
    ref.listen<Task?>(activeTaskProvider, (previous, next) {
      if (next == null) return;
      if (next.id == _selectedTaskId) {
        Future<void>.microtask(() {
          if (!mounted) return;
          if (ref.read(activeTaskProvider)?.id == next.id) {
            ref.read(activeTaskProvider.notifier).state = null;
          }
        });
        return;
      }
      _consumeActiveTask(next);
    });

    final taskState = ref.watch(taskProvider);
    final planState = ref.watch(planProvider);
    final explicitProject = ref.watch(activeProjectProvider);
    // B-10: watch the projects catalog so a failed list renders an explicit
    // 'projects unavailable' state instead of masquerading as 'no active
    // project'. Also watched when an adopted placeholder lacks localPath
    // (B-01: overwatch/search picks) so the full catalog row upgrades it.
    final needsCatalog =
        explicitProject == null || explicitProject.localPath.isEmpty;
    final projectsAsync = needsCatalog ? ref.watch(projectsListProvider) : null;
    // Global scope = every task across all projects, including rows without
    // a project_dir (no project scope filter, no unattributed-hidden note).
    final global = ref.watch(projectScopeProvider) == ProjectScope.global;
    final project = global
        ? null
        : _activeProject(explicitProject, projectsAsync?.valueOrNull);

    // Cross-project safety: a project switch clears every per-project cache
    // and re-reads the task list, so the previous project's tree can never
    // be shown under the new project's head.
    final projectKey = global ? _kGlobalProjectKey : (project?.id ?? '');
    if (_projectKey != projectKey) {
      final previousKey = _projectKey;
      _projectKey = projectKey;
      _resetForProjectSwitch();
      // Re-arm the deferred phase prefetch for the new scope.
      _schedulePhasePrefetch();
      if (previousKey != null) {
        // Deferred one frame: the switch paints the (now empty) tree first,
        // then the provider refetch re-populates it. Never mutate providers
        // during build.
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted) unawaited(_reloadProjectTasks());
        });
      }
    }
    if (_pendingSelectAfterSwitch != null) {
      final pendingId = _pendingSelectAfterSwitch!;
      _pendingSelectAfterSwitch = null;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _selectedTaskId == null) _openTask(pendingId);
      });
    }

    final palette = CyberpunkColors.active;
    if (taskState.isLoading && taskState.tasks.isEmpty) {
      // ignore: prefer_const_constructors
      return LoadingNote('loading tasks');
    }
    if (taskState.error != null && taskState.tasks.isEmpty) {
      return Column(
        key: const ValueKey('tasks-error'),
        mainAxisSize: MainAxisSize.min,
        children: [
          ErrorText(message: taskState.error!),
          TextButton(
            key: const ValueKey('tasks-retry'),
            onPressed: () => ref.read(taskProvider.notifier).loadTasks(),
            child: const Text('retry', style: CyberpunkTypography.bodySmall),
          ),
        ],
      );
    }
    // B-10 + R1-07 (bughunt 2026-12-31 iter-2): the 'projects unavailable'
    // branch only applies when NO project resolves. A failed catalog fetch
    // while [scopedProjectProvider] still resolves an active project (from
    // currentProjectProvider) must render that project's tasks, not hide
    // them behind the catalog error.
    if (!global &&
        explicitProject == null &&
        project == null &&
        projectsAsync?.hasError == true) {
      return Column(
        key: const ValueKey('tasks-projects-error'),
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'projects unavailable',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.error,
              fontSize: 11,
            ),
          ),
          TextButton(
            key: const ValueKey('tasks-projects-retry'),
            onPressed: () {
              ref.invalidate(projectsListProvider);
              ref.invalidate(resolveActiveProjectProvider);
            },
            child: const Text('retry', style: CyberpunkTypography.bodySmall),
          ),
        ],
      );
    }

    // A linked task fetched from outside the provider's newest-50 page rides
    // along so the click-through is visible in scope (B-04 / B-09).
    final scopedSource =
        _externalTask != null &&
            !taskState.tasks.any((t) => t.id == _externalTask!.id)
        ? <Task>[...taskState.tasks, _externalTask!]
        : taskState.tasks;
    if (global) {
      _scopedTasks = scopedSource;
      _unattributedTasks = 0;
    } else {
      _scopedTasks = _scopeTasks(
        scopedSource,
        project,
        out: (skipped) {
          _unattributedTasks = skipped;
        },
      );
    }

    // B-14: the blocked chip also matches tasks with a blocked/needs_info
    // step, which depends on the bounded steps prefetch; expose whether the
    // prefetch has covered the scope so the chip can say it is still loading
    // instead of silently narrowing over time.
    final stepsCoverageComplete = _scopedTasks.every(
      (t) =>
          _phaseStepsCache.containsKey(t.id) || _phaseAttempted.contains(t.id),
    );

    // The tree groups every task in the scoped page; the state filter only
    // narrows the rows, so a filter can never skew a plan's done count or
    // hide a phase head (mockup: filters dim/hide rows, never restructure).
    // A saturated server page (50 by default) is disclosed by _TreePane (B-04).
    final goals = _groupGoals(_scopedTasks, planState.plans);
    _groups = goals;
    _visibleTaskIds = [
      for (final g in goals)
        if (!_collapsedGoals.contains(g.key))
          for (final p in g.plans)
            if (!_collapsedPlans.contains(p.key))
              for (final t in p.tasks)
                if (_matchesFilter(t)) t.id,
    ];

    // Live duration ticker: one local 1s repaint while any visible row or
    // open step is non-terminal and the subtree is visible. No I/O.
    final visible = TickerMode.valuesOf(context).enabled;
    _syncTicker(visible && _hasLiveRows(goals));

    final selected = _selectedTaskId == null
        ? null
        : _scopedTasks.where((t) => t.id == _selectedTaskId).firstOrNull;

    return Focus(
      key: const ValueKey('tasks-section-focus'),
      focusNode: _sectionFocus,
      autofocus: true,
      onKeyEvent: _onKey,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _FilterStrip(
            active: _filter,
            blockedStepsPending: !stepsCoverageComplete,
            onPick: (chip) {
              setState(() => _filter = chip);
              if (chip == 'blocked' && !stepsCoverageComplete) {
                _schedulePhasePrefetch();
              }
            },
          ),
          Expanded(
            child: LayoutBuilder(
              builder: (context, constraints) {
                // Below 760pt content width (phones) the master/detail split
                // collapses to list-first: the detail is only in the tree
                // once a row is selected, rendered as a full-width pushed
                // page with a back affordance. Desktop keeps the 470pt
                // side-by-side split.
                final narrow = constraints.maxWidth < 760;
                final treePane = SingleChildScrollView(
                  key: const ValueKey('tasks-tree-scroll'),
                  padding: const EdgeInsets.fromLTRB(14, 10, 14, 40),
                  child: _TreePane(
                    key: const ValueKey('tasks-tree'),
                    goals: goals,
                    filter: _filter,
                    matches: _matchesFilter,
                    selectedTaskId: _selectedTaskId,
                    collapsedGoals: _collapsedGoals,
                    collapsedPlans: _collapsedPlans,
                    stepsForTask: _treeStepsFor,
                    inspectedStepId: _inspectedStepId,
                    rowFocusNodes: _taskRowFocusNodes,
                    now: _now(),
                    emptyLabel: global
                        ? 'no tasks'
                        : project == null
                        ? 'no active project'
                        : 'no tasks in this project',
                    taskListCapped: taskState.tasks.length >= _taskPageLimit,
                    unattributed: _unattributedTasks,
                    onOpenTask: (task) => _openTask(task.id),
                    onSelectStep: _selectStep,
                    onToggleGoal: (key) => setState(() {
                      _collapsedGoals.contains(key)
                          ? _collapsedGoals.remove(key)
                          : _collapsedGoals.add(key);
                    }),
                    onTogglePlan: (key) => setState(() {
                      _collapsedPlans.contains(key)
                          ? _collapsedPlans.remove(key)
                          : _collapsedPlans.add(key);
                    }),
                  ),
                );
                final detailChild = selected == null
                    ? (_selectedTaskId == null
                          // ignore: prefer_const_constructors (colour-bearing widget; const freezes the palette)
                          ? _EmptyDetail()
                          // ignore: prefer_const_constructors (colour-bearing widget; const freezes the palette)
                          : _OutOfScopeDetail())
                    : _TaskInspectorPane(
                        key: const ValueKey('tasks-inspector'),
                        task: selected,
                        plan: _planForTask(planState.plans, selected),
                        steps: _stepsFor(selected.id),
                        stepsLoading:
                            _stepsLoading == selected.id &&
                            _stepsFor(selected.id) == null,
                        stepsError:
                            _stepsErrors[selected.id] ?? selected.stepsError,
                        inspectedStepId: _inspectedStepId,
                        now: _now(),
                        onInspectStep: _selectStep,
                        onCloseStep: () =>
                            setState(() => _inspectedStepId = null),
                        onRetrySteps: () =>
                            unawaited(_loadSteps(selected.id, force: true)),
                        onClose: () => setState(() {
                          _selectedTaskId = null;
                          _inspectedStepId = null;
                        }),
                      );
                if (narrow) {
                  if (_selectedTaskId == null) return treePane;
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Container(
                        decoration: BoxDecoration(
                          color: palette.surfaceAlt,
                          border: Border(
                            bottom: BorderSide(color: palette.border),
                          ),
                        ),
                        child: Row(
                          children: [
                            _iosTouchBox(
                              IconButton(
                                key: const ValueKey('ios-panel-back'),
                                tooltip: 'back',
                                padding: EdgeInsets.zero,
                                visualDensity: VisualDensity.compact,
                                constraints: const BoxConstraints.tightFor(
                                  width: kIosTouchTarget,
                                  height: kIosTouchTarget,
                                ),
                                icon: Icon(
                                  Icons.arrow_back,
                                  size: 18,
                                  color: palette.textPrimary,
                                ),
                                onPressed: () => setState(() {
                                  _selectedTaskId = null;
                                  _inspectedStepId = null;
                                }),
                              ),
                            ),
                            Expanded(
                              child: Text(
                                _selectedTaskId ?? '',
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: CyberpunkTypography.bodySmall.copyWith(
                                  color: palette.textMuted,
                                  fontSize: 11,
                                  fontFamily: 'monospace',
                                ),
                              ),
                            ),
                            const SizedBox(width: 8),
                          ],
                        ),
                      ),
                      Expanded(
                        child: Container(
                          key: const ValueKey('tasks-detail-pane'),
                          child: SingleChildScrollView(
                            padding: const EdgeInsets.fromLTRB(14, 12, 14, 40),
                            child: detailChild,
                          ),
                        ),
                      ),
                    ],
                  );
                }
                return Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(child: treePane),
                    Container(
                      key: const ValueKey('tasks-detail-pane'),
                      width: 470.0,
                      decoration: BoxDecoration(
                        border: Border(left: BorderSide(color: palette.border)),
                      ),
                      child: SingleChildScrollView(
                        padding: const EdgeInsets.fromLTRB(14, 12, 14, 40),
                        child: detailChild,
                      ),
                    ),
                  ],
                );
              },
            ),
          ),
        ],
      ),
    );
  }

  /// The project this section is scoped to: the explicit app-wide pick wins,
  /// else the shared resolver [scopedProjectProvider] (the same single source
  /// the top bar, plans, agents, kanban and overwatch read — R1-02 removed
  /// the old catalog fallback). A placeholder explicit pick without
  /// `localPath` is upgraded from [catalog] (B-01).
  Project? _activeProject(Project? explicit, List<Project>? catalog) {
    if (explicit != null) {
      if (explicit.localPath.isEmpty && catalog != null) {
        for (final p in catalog) {
          if (p.id == explicit.id && p.localPath.isNotEmpty) return p;
        }
      }
      return explicit;
    }
    return ref.watch(scopedProjectProvider) ??
        ref.watch(resolveActiveProjectProvider).valueOrNull;
  }

  void _openTask(String id) {
    _taskRowFocusNodes.putIfAbsent(id, () => FocusNode(debugLabel: id));
    setState(() {
      _selectedTaskId = id;
      _inspectedStepId = null;
    });
    // Opening a task always fetches fresh steps (deduped in flight) so a
    // prefetched or earlier snapshot can never freeze a running step.
    unawaited(_loadSteps(id, force: true));
  }

  void _selectStep(String taskId, String stepId) {
    setState(() {
      _selectedTaskId = taskId;
      _inspectedStepId = stepId;
    });
    unawaited(_loadSteps(taskId, force: true));
  }

  /// Steps shown nested under the tree rows: the phase prefetch snapshot,
  /// falling back to the inspector cache (kept in sync on open).
  List<TaskStepDetail>? _treeStepsFor(String taskId) =>
      _phaseStepsCache[taskId] ?? _stepsCache[taskId];

  List<TaskStepDetail>? _stepsFor(String taskId) => _stepsCache[taskId];

  // ---------------------------------------------------------------------
  // project scoping + refetch
  // ---------------------------------------------------------------------

  /// Clear every per-project cache on a project switch: selection, nav,
  /// steps, phases, focus nodes and generations (so in-flight answers from
  /// the previous project are discarded).
  void _resetForProjectSwitch() {
    _phaseTimer?.cancel();
    _phaseTimer = null;
    for (final node in _taskRowFocusNodes.values) {
      node.dispose();
    }
    _taskRowFocusNodes.clear();
    _phaseGeneration++;
    _stepsGeneration++;
    _phaseStepsCache.clear();
    _phaseAttempted.clear();
    _stepsCache.clear();
    _stepsErrors.clear();
    _stepsLoading = null;
    _selectedTaskId = null;
    _inspectedStepId = null;
  }

  /// Re-read the task list for the new project through the existing
  /// provider (the same `GET /api/v1/tasks` route the shell loads).
  Future<void> _reloadProjectTasks() async {
    if (!mounted) return;
    await ref.read(taskProvider.notifier).loadTasks();
  }

  /// Project scope: a task belongs when its `project_dir` is the project's
  /// local path or sits under it. Rows without a project_dir cannot be
  /// attributed and are counted (never silently merged across projects).
  static List<Task> _scopeTasks(
    List<Task> tasks,
    Project? project, {
    required void Function(int skipped) out,
  }) {
    final path = _normPath(project?.localPath);
    if (project == null || path.isEmpty) {
      out(0);
      return const [];
    }
    final scoped = <Task>[];
    var skipped = 0;
    for (final t in tasks) {
      final dir = _normPath(t.projectDir);
      if (dir.isEmpty) {
        skipped++;
        continue;
      }
      if (dir == path || dir.startsWith('$path/')) scoped.add(t);
    }
    out(skipped);
    return scoped;
  }

  static String _normPath(String? path) =>
      normaliseProjectMatchPath(path ?? '');

  // ---------------------------------------------------------------------
  // filters + grouping
  // ---------------------------------------------------------------------

  /// Chips carry the REAL state vocabulary (internal/task/task.go:18):
  /// pending | executing | awaiting_approval | blocked | completed |
  /// failed. 'failed' groups the failed/rejected/cancelled terminals;
  /// 'executing' the executing/testing runners; 'blocked' also catches a
  /// task with a blocked/needs_info step (mockup taskMatchesFilter).
  static const Map<String, List<String>> _chips = {
    'pending': ['pending', 'planning'],
    'executing': ['executing', 'testing'],
    'awaiting_approval': ['awaiting_approval'],
    'blocked': ['blocked'],
    'completed': ['completed'],
    'failed': ['failed', 'rejected', 'cancelled'],
  };

  bool _matchesFilter(Task t) {
    if (_filter == 'all') return true;
    final state = t.status.toLowerCase();
    if (_filter == 'blocked') {
      if (state == 'blocked') return true;
      final steps = _treeStepsFor(t.id);
      if (steps == null) return false;
      return steps.any((s) {
        final st = s.status.toLowerCase();
        return st == 'blocked' || st == 'needs_info';
      });
    }
    return _chips[_filter]!.contains(state);
  }

  /// goal head -> plan blocks. Plans scoped to this project (or joined to one
  /// of its tasks) group first; tasks carrying only an IC2 plan_id/plan_name
  /// get a synthetic plan block; the rest land in a trailing 'ungrouped'
  /// block so no task silently disappears.
  List<_GoalGroup> _groupGoals(List<Task> tasks, List<Plan> plans) {
    // Global scope groups every plan (no project filter); project scope
    // keeps plans scoped to this project (or joined to one of its tasks).
    final isGlobal = _projectKey == _kGlobalProjectKey;
    final projectId = isGlobal ? '' : (_projectKey ?? '');
    final planBlocks = <_PlanGroupData>[];
    final claimed = <String>{};
    for (final plan in plans) {
      final planProject = plan.projectID;
      if (!isGlobal &&
          planProject != null &&
          planProject.isNotEmpty &&
          planProject != projectId) {
        continue;
      }
      final planTasks = tasks
          .where((t) {
            final goal = t.goalId;
            final planId = t.planId;
            return (goal != null && goal.isNotEmpty && goal == plan.goalId) ||
                (planId != null && planId.isNotEmpty && planId == plan.id) ||
                plan.taskID == t.id;
          })
          .where((t) => !claimed.contains(t.id))
          .toList();
      for (final t in planTasks) {
        claimed.add(t.id);
      }
      if (planTasks.isNotEmpty) {
        planBlocks.add(
          _PlanGroupData(
            plan: plan,
            planName: _firstPlanName(planTasks),
            tasks: planTasks,
          ),
        );
      }
    }
    final byPlanId = <String, List<Task>>{};
    final planIdOrder = <String>[];
    final rest = <Task>[];
    for (final t in tasks) {
      if (claimed.contains(t.id)) continue;
      final planId = t.planId;
      if (planId != null && planId.isNotEmpty) {
        byPlanId.putIfAbsent(planId, () => []).add(t);
        if (!planIdOrder.contains(planId)) planIdOrder.add(planId);
      } else {
        rest.add(t);
      }
    }
    for (final planId in planIdOrder) {
      final ts = byPlanId[planId]!;
      planBlocks.add(
        _PlanGroupData(planId: planId, planName: _firstPlanName(ts), tasks: ts),
      );
    }
    if (rest.isNotEmpty) {
      planBlocks.add(_PlanGroupData(plan: null, tasks: rest));
    }

    // Group the plan blocks under goal heads (mockup GOALS -> PLANS). A plan
    // whose row carries no goal falls back to its first task's goal_id.
    final goals = <_GoalGroup>[];
    final byGoal = <String, List<_PlanGroupData>>{};
    final goalOrder = <String>[];
    for (final block in planBlocks) {
      final key = _goalKeyForBlock(block);
      if (!byGoal.containsKey(key)) {
        byGoal[key] = [];
        goalOrder.add(key);
      }
      byGoal[key]!.add(block);
    }
    for (final key in goalOrder) {
      goals.add(_GoalGroup(key: key, plans: byGoal[key]!));
    }
    return goals;
  }

  static String _goalKeyForBlock(_PlanGroupData block) {
    final goal = block.plan?.goalId;
    if (goal != null && goal.isNotEmpty) return goal;
    for (final t in block.tasks) {
      final g = t.goalId;
      if (g != null && g.isNotEmpty) return g;
    }
    return '';
  }

  static String? _firstPlanName(List<Task> tasks) {
    for (final t in tasks) {
      final name = t.planName;
      if (name != null && name.isNotEmpty) return name;
    }
    return null;
  }

  /// Collapse key of the plan block that currently renders [task] (`-`
  /// collapses it). Read from the built grouping so it always matches the
  /// rendered block's key.
  String? _planKeyFor(Task task) {
    for (final goal in _groups) {
      for (final block in goal.plans) {
        if (block.tasks.any((t) => t.id == task.id)) return block.key;
      }
    }
    return null;
  }

  static Plan? _planForTask(List<Plan> plans, Task task) {
    for (final p in plans) {
      if (p.taskID == task.id) return p;
      final planId = task.planId;
      if (planId != null && planId.isNotEmpty && p.id == planId) return p;
      final goal = task.goalId;
      if (goal != null && goal.isNotEmpty && p.goalId == goal) return p;
    }
    return null;
  }

  // ---------------------------------------------------------------------
  // live duration ticker (local clock, no polling)
  // ---------------------------------------------------------------------

  bool _hasLiveRows(List<_GoalGroup> goals) {
    for (final g in goals) {
      for (final p in g.plans) {
        for (final t in p.tasks) {
          if (!_isTerminal(t.status) && _startOf(t) != null) return true;
        }
      }
    }
    final id = _selectedTaskId;
    if (id != null) {
      for (final s in _stepsFor(id) ?? const <TaskStepDetail>[]) {
        if (s.liveDurationAt(_now()) != null) return true;
      }
    }
    return false;
  }

  void _syncTicker(bool run) {
    if (run) {
      _ticker ??= Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() {});
      });
    } else {
      _ticker?.cancel();
      _ticker = null;
    }
  }

  static DateTime? _startOf(Task t) => t.startedAt ?? t.createdAt;

  // ---------------------------------------------------------------------
  // steps fetch (bounded, generation guarded)
  // ---------------------------------------------------------------------

  /// One bounded steps fetch per task id: an in-flight fetch for the same
  /// task returns immediately, so rebuilds never storm the RPC. Opening a
  /// task passes [force] to always refetch fresh steps (the prefetch never
  /// suppresses this). Generation guard: after the await, a superseded
  /// fetch, a project switch or teardown discards the answer.
  Future<void> _loadSteps(String taskId, {bool force = false}) async {
    if (_stepsLoading == taskId) return;
    if (!force &&
        _stepsCache.containsKey(taskId) &&
        !_stepsErrors.containsKey(taskId)) {
      return;
    }
    final gen = ++_stepsGeneration;
    _stepsLoading = taskId;
    _stepsErrors.remove(taskId);
    if (mounted) setState(() {});
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getTaskSteps(taskId);
      final steps = [for (final s in raw) TaskStepDetail.fromJson(s)]
        ..sort((a, b) => a.sequence.compareTo(b.sequence));
      if (!mounted || gen != _stepsGeneration) return;
      setState(() {
        _stepsLoading = null;
        _stepsErrors.remove(taskId);
        _stepsCache[taskId] = steps;
        // Mirror into the tree cache so the prefetch skips this task's
        // phase data and the nested tree rows can render durations.
        _phaseStepsCache[taskId] = steps;
      });
    } catch (e) {
      if (!mounted || gen != _stepsGeneration) return;
      setState(() {
        _stepsLoading = null;
        _stepsErrors[taskId] = 'steps unavailable: ${_uiErrorText(e)}';
      });
    }
  }

  /// Bounded, generation-guarded phase prefetch: walks the current scope once
  /// (deduped against the caches) and fills [_phaseStepsCache] so the tree
  /// rebuilds with phase heads. Failures are silent (the plain plan > task
  /// layout stays).
  Future<void> _prefetchPhaseSteps() async {
    if (!mounted) return;
    final pending = <String>[];
    for (final t in _scopedTasks) {
      if (_phaseStepsCache.containsKey(t.id) ||
          _phaseAttempted.contains(t.id)) {
        continue;
      }
      pending.add(t.id);
      if (pending.length >= _phasePrefetchLimit) break;
    }
    if (pending.isEmpty) return;
    final gen = ++_phaseGeneration;
    final client = ref.read(sdkClientProvider);
    var changed = false;
    for (final id in pending) {
      if (!mounted || gen != _phaseGeneration) return;
      _phaseAttempted.add(id);
      if (_phaseStepsCache.containsKey(id)) continue;
      try {
        final raw = await client.getTaskSteps(id);
        final steps = [for (final s in raw) TaskStepDetail.fromJson(s)]
          ..sort((a, b) => a.sequence.compareTo(b.sequence));
        if (!mounted || gen != _phaseGeneration) return;
        _phaseStepsCache[id] = steps;
        changed = true;
      } catch (_) {
        // Phase data is best-effort; the plain tree stays.
        continue;
      }
    }
    if (!mounted || gen != _phaseGeneration) return;
    if (changed) setState(() {});
    final hasMore = _scopedTasks.any(
      (t) =>
          !_phaseStepsCache.containsKey(t.id) &&
          !_phaseAttempted.contains(t.id),
    );
    if (hasMore) _schedulePhasePrefetch();
  }
}

// ===========================================================================
// filter strip (mockup: #filters)
// ===========================================================================

const List<String> _chipOrder = [
  'all',
  'pending',
  'executing',
  'awaiting_approval',
  'blocked',
  'completed',
  'failed',
];

class _FilterStrip extends StatelessWidget {
  const _FilterStrip({
    required this.active,
    required this.onPick,
    this.blockedStepsPending = false,
  });

  final String active;
  final ValueChanged<String> onPick;

  /// B-14: the blocked chip also matches blocked/needs_info steps, which are
  /// fetched asynchronously (bounded prefetch). Until coverage completes the
  /// chip says so instead of presenting an incomplete result as final.
  final bool blockedStepsPending;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final label = Text(
      'state:',
      style: CyberpunkTypography.bodySmall.copyWith(
        color: palette.textMuted,
        fontSize: 11,
      ),
    );
    final chips = Wrap(
      spacing: 6,
      runSpacing: 4,
      children: [
        for (final chip in _chipOrder)
          _FilterChip(
            key: ValueKey('tasks-filter-chip-$chip'),
            label: chip == 'blocked' && blockedStepsPending
                ? 'blocked (steps loading…)'
                : chip,
            active: active == chip,
            onTap: () => onPick(chip),
          ),
      ],
    );
    return Container(
      key: const ValueKey('tasks-filter'),
      padding: const EdgeInsets.fromLTRB(14, 7, 14, 7),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          // Below 760pt content width (phones) the keyboard keyhint is
          // hidden and the filter chips wrap on their own row; the desktop
          // strip keeps its single-row label + chips + keyhint layout.
          if (constraints.maxWidth < 760) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [label, const SizedBox(height: 4), chips],
            );
          }
          return Row(
            children: [
              label,
              Expanded(child: chips),
              const SizedBox(width: 8),
              Text(
                'j/k select · enter open · +/- collapse',
                key: const ValueKey('tasks-keyhint'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 10,
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

// ===========================================================================
// TREE pane: goal > plan > phase > task (+ nested steps)
// ===========================================================================

class _GoalGroup {
  const _GoalGroup({required this.key, required this.plans});

  /// goal id, '' for the ungrouped bucket.
  final String key;
  final List<_PlanGroupData> plans;

  int get taskCount => plans.fold(0, (sum, p) => sum + p.tasks.length);

  int get doneCount => plans.fold(
    0,
    (sum, p) =>
        sum +
        p.tasks.where((t) => t.status.toLowerCase() == 'completed').length,
  );

  String get label => key.isEmpty ? 'ungrouped' : key;
}

class _PlanGroupData {
  const _PlanGroupData({
    this.plan,
    this.planId,
    this.planName,
    required this.tasks,
  });

  /// Null for the synthetic task-only group or the trailing ungrouped block.
  final Plan? plan;
  final String? planId;

  /// IC2 denormalized plan name carried on the task rows; wins over
  /// [Plan.title] when present.
  final String? planName;
  final List<Task> tasks;

  /// Collapse key (lowercased): plan.id > plan_id > goal_id > 'ungrouped'.
  String get key {
    final p = plan;
    if (p != null && p.id.isNotEmpty) return p.id.toLowerCase();
    final pid = planId;
    if (pid != null && pid.isNotEmpty) return pid.toLowerCase();
    final goal = p?.goalId;
    if (goal != null && goal.isNotEmpty) return goal.toLowerCase();
    return 'ungrouped';
  }

  /// Head label precedence: plan_name > plan.title > plan.goal_id > plan_id >
  /// plan.id > 'ungrouped'. Lowercased like the existing titles.
  String get heading {
    final name = planName;
    if (name != null && name.isNotEmpty) return name.toLowerCase();
    final p = plan;
    if (p != null) {
      if (p.title.isNotEmpty) return p.title.toLowerCase();
      final goal = p.goalId;
      if (goal != null && goal.isNotEmpty) return goal.toLowerCase();
      return p.id.toLowerCase();
    }
    final pid = planId;
    if (pid != null && pid.isNotEmpty) return pid.toLowerCase();
    return 'ungrouped';
  }

  String get state => plan?.state ?? '';

  int get stepCount {
    if (plan == null) return 0;
    return plan!.phases.fold(0, (sum, ph) => sum + ph.totalSteps);
  }
}

class _TreePane extends StatelessWidget {
  const _TreePane({
    super.key,
    required this.goals,
    required this.filter,
    required this.matches,
    required this.selectedTaskId,
    required this.collapsedGoals,
    required this.collapsedPlans,
    required this.stepsForTask,
    required this.inspectedStepId,
    required this.rowFocusNodes,
    required this.now,
    required this.emptyLabel,
    required this.unattributed,
    this.taskListCapped = false,
    required this.onOpenTask,
    required this.onSelectStep,
    required this.onToggleGoal,
    required this.onTogglePlan,
  });

  final List<_GoalGroup> goals;
  final String filter;

  /// State-filter predicate: rows honour it, group heads never do.
  final bool Function(Task) matches;
  final String? selectedTaskId;
  final Set<String> collapsedGoals;
  final Set<String> collapsedPlans;
  final List<TaskStepDetail>? Function(String taskId) stepsForTask;
  final String? inspectedStepId;
  final Map<String, FocusNode> rowFocusNodes;
  final DateTime now;
  final String emptyLabel;
  final int unattributed;

  /// True when the provider page is saturated at the server's default limit,
  /// so the tree discloses that older tasks may be outside the page (B-04).
  final bool taskListCapped;
  final ValueChanged<Task> onOpenTask;
  final void Function(String taskId, String stepId) onSelectStep;
  final ValueChanged<String> onToggleGoal;
  final ValueChanged<String> onTogglePlan;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    if (goals.isEmpty) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            filter == 'all' ? emptyLabel : 'no tasks match this filter',
            key: const ValueKey('tasks-empty'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          ),
          if (unattributed > 0)
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Text(
                '$unattributed task(s) without project_dir hidden',
                key: const ValueKey('tasks-unattributed'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 11,
                ),
              ),
            ),
          if (taskListCapped)
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Text(
                'tasks limited to $_taskPageLimit (newest first)',
                key: const ValueKey('tasks-limit-note'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 11,
                ),
              ),
            ),
        ],
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (taskListCapped)
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Text(
              'tasks limited to $_taskPageLimit (newest first)',
              key: const ValueKey('tasks-limit-note'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
              ),
            ),
          ),
        if (unattributed > 0)
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Text(
              '$unattributed task(s) without project_dir hidden',
              key: const ValueKey('tasks-unattributed'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
              ),
            ),
          ),
        for (final goal in goals)
          _GoalHead(
            key: ValueKey('tasks-goal-head-${goal.key}'),
            group: goal,
            collapsed: collapsedGoals.contains(goal.key),
            onTap: () => onToggleGoal(goal.key),
            children: [
              for (final plan in goal.plans)
                _PlanBlock(
                  key: ValueKey('tasks-plan-head-${plan.key}'),
                  block: plan,
                  matches: matches,
                  collapsed: collapsedPlans.contains(plan.key),
                  selectedTaskId: selectedTaskId,
                  stepsForTask: stepsForTask,
                  inspectedStepId: inspectedStepId,
                  rowFocusNodes: rowFocusNodes,
                  now: now,
                  onOpenTask: onOpenTask,
                  onSelectStep: onSelectStep,
                  onTogglePlan: () => onTogglePlan(plan.key),
                ),
            ],
          ),
      ],
    );
  }
}

class _GoalHead extends StatelessWidget {
  const _GoalHead({
    super.key,
    required this.group,
    required this.collapsed,
    required this.onTap,
    required this.children,
  });

  final _GoalGroup group;
  final bool collapsed;
  final VoidCallback onTap;
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Semantics(
            button: true,
            expanded: !collapsed,
            label: 'goal ${group.label}',
            child: Material(
              type: MaterialType.transparency,
              child: InkWell(
                key: ValueKey('tasks-goal-toggle-${group.key}'),
                onTap: onTap,
                borderRadius: BorderRadius.circular(4),
                child: Container(
                  constraints: BoxConstraints(
                    minHeight: isIosPlatform ? kIosTouchTarget : 0,
                  ),
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 5,
                  ),
                  decoration: BoxDecoration(
                    color: palette.surface,
                    border: Border.all(color: palette.border),
                    borderRadius: BorderRadius.circular(4),
                  ),
                  child: Row(
                    children: [
                      Icon(
                        collapsed ? Icons.chevron_right : Icons.expand_more,
                        size: 14,
                        color: palette.textMuted,
                      ),
                      const SizedBox(width: 4),
                      Expanded(
                        child: Text(
                          group.label,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: palette.textPrimary,
                            fontSize: 12,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ),
                      Text(
                        '${group.doneCount}/${group.taskCount} tasks done',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 11,
                          fontFamily: 'monospace',
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
          if (!collapsed) ...children,
        ],
      ),
    );
  }
}

/// One plan block: head (title + state chip + phases/steps meta) then, when
/// the plan's steps carry more than one distinct phase, phase sub-groups.
class _PlanBlock extends StatelessWidget {
  const _PlanBlock({
    super.key,
    required this.block,
    required this.matches,
    required this.collapsed,
    required this.selectedTaskId,
    required this.stepsForTask,
    required this.inspectedStepId,
    required this.rowFocusNodes,
    required this.now,
    required this.onOpenTask,
    required this.onSelectStep,
    required this.onTogglePlan,
  });

  final _PlanGroupData block;

  /// State-filter predicate (rows only; phase heads and counts ignore it).
  final bool Function(Task) matches;
  final bool collapsed;
  final String? selectedTaskId;
  final List<TaskStepDetail>? Function(String taskId) stepsForTask;
  final String? inspectedStepId;
  final Map<String, FocusNode> rowFocusNodes;
  final DateTime now;
  final ValueChanged<Task> onOpenTask;
  final void Function(String taskId, String stepId) onSelectStep;
  final VoidCallback onTogglePlan;

  /// The distinct non-empty phases in a task's steps, in step order
  /// (deduped case-insensitively, keeping the first raw label).
  static List<String> _phasesForTask(List<TaskStepDetail>? steps) {
    final out = <String>[];
    if (steps == null) return out;
    final seen = <String>{};
    final ordered = List<TaskStepDetail>.of(steps)
      ..sort((a, b) => a.sequence.compareTo(b.sequence));
    for (final s in ordered) {
      final p = s.phase;
      if (p == null || p.isEmpty) continue;
      final key = _phaseKey(p);
      if (key.isEmpty || !seen.add(key)) continue;
      out.add(p);
    }
    return out;
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final rows = block.tasks.where(matches).toList(growable: false);
    final phasesByTask = <String, List<String>>{};
    final phaseOrder = <String>[];
    final phaseLabels = <String, String>{};
    for (final task in block.tasks) {
      final taskKeys = <String>[];
      for (final raw in _phasesForTask(stepsForTask(task.id))) {
        final key = _phaseKey(raw);
        if (key.isEmpty || taskKeys.contains(key)) continue;
        taskKeys.add(key);
        if (!phaseLabels.containsKey(key)) {
          phaseLabels[key] = raw;
          phaseOrder.add(key);
        }
      }
      phasesByTask[task.id] = taskKeys;
    }
    final showPhases = phaseOrder.length > 1;
    final phasedTaskIds = <String>{};
    if (showPhases) {
      for (final entry in phasesByTask.entries) {
        if (entry.value.isNotEmpty) phasedTaskIds.add(entry.key);
      }
    }

    return Padding(
      padding: const EdgeInsets.only(left: 16, bottom: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Semantics(
            button: true,
            expanded: !collapsed,
            label: 'plan ${block.heading}',
            child: Material(
              type: MaterialType.transparency,
              child: InkWell(
                key: ValueKey('tasks-plan-toggle-${block.key}'),
                onTap: onTogglePlan,
                borderRadius: BorderRadius.circular(4),
                child: Container(
                  constraints: BoxConstraints(
                    minHeight: isIosPlatform ? kIosTouchTarget : 0,
                  ),
                  padding: const EdgeInsets.symmetric(
                    horizontal: 6,
                    vertical: 3,
                  ),
                  child: Row(
                    children: [
                      Icon(
                        collapsed ? Icons.chevron_right : Icons.expand_more,
                        size: 13,
                        color: palette.textMuted,
                      ),
                      const SizedBox(width: 3),
                      Text(
                        'plan',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 11,
                        ),
                      ),
                      const SizedBox(width: 6),
                      Flexible(
                        child: Text(
                          block.heading,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: palette.textPrimary,
                            fontSize: 11,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ),
                      if (block.state.isNotEmpty) ...[
                        const SizedBox(width: 6),
                        _StateChip(state: block.state),
                      ],
                      const SizedBox(width: 6),
                      Flexible(
                        child: Text(
                          block.plan == null
                              ? '${block.tasks.length} tasks'
                              : '${block.plan!.phases.length} phases · '
                                    '${block.stepCount} steps',
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: palette.textMuted,
                            fontSize: 10,
                            fontFamily: 'monospace',
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
          if (!collapsed) ...[
            if (rows.isEmpty)
              Padding(
                padding: const EdgeInsets.only(left: 24, top: 2),
                child: Text(
                  'none in this filter',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 11,
                  ),
                ),
              )
            else if (!showPhases)
              for (final task in rows) _taskRow(task)
            else ...[
              // Phase heads come from the full block; a state filter never
              // removes a phase head. Each task renders ONCE, under the
              // first phase it touches.
              for (final phaseKey in phaseOrder)
                Column(
                  key: ValueKey('tasks-phase-group-$phaseKey'),
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    _PhaseHead(phase: phaseLabels[phaseKey]!),
                    for (final task in rows)
                      if ((phasesByTask[task.id]?.firstOrNull) == phaseKey)
                        _taskRow(task, nested: true),
                  ],
                ),
              for (final task in rows)
                if (!phasedTaskIds.contains(task.id)) _taskRow(task),
            ],
          ],
        ],
      ),
    );
  }

  Widget _taskRow(Task task, {bool nested = false}) {
    return Column(
      key: ValueKey('tasks-task-block-${task.id}'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _TaskRow(
          key: ValueKey('tasks-task-row-${task.id}'),
          task: task,
          nested: nested,
          selected: task.id == selectedTaskId,
          focusNode: rowFocusNodes.putIfAbsent(
            task.id,
            () => FocusNode(debugLabel: 'tasks-task-row-${task.id}'),
          ),
          now: now,
          onTap: () => onOpenTask(task),
        ),
        // The selected task's steps nest under it (mockup .steps), each row
        // inspectable into the detail pane.
        if (task.id == selectedTaskId) _nestedSteps(task),
      ],
    );
  }

  Widget _nestedSteps(Task task) {
    final steps = stepsForTask(task.id);
    if (steps == null || steps.isEmpty) return const SizedBox.shrink();
    final palette = CyberpunkColors.active;
    return Container(
      key: ValueKey('tasks-nested-steps-${task.id}'),
      margin: const EdgeInsets.only(left: 30, top: 2, bottom: 4),
      padding: const EdgeInsets.only(left: 12),
      decoration: BoxDecoration(
        border: Border(left: BorderSide(color: palette.border, width: 1)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (final step in steps)
            _TreeStepRow(
              key: ValueKey('tasks-tree-step-${step.id}'),
              step: step,
              inspected: step.id == inspectedStepId,
              now: now,
              onTap: () => onSelectStep(task.id, step.id),
            ),
        ],
      ),
    );
  }
}

class _PhaseHead extends StatelessWidget {
  const _PhaseHead({required this.phase});

  final String phase;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Semantics(
      header: true,
      child: Padding(
        padding: const EdgeInsets.only(left: 26, top: 2, bottom: 2),
        child: Row(
          key: ValueKey('tasks-phase-head-${_phaseKey(phase)}'),
          children: [
            Icon(
              Icons.subdirectory_arrow_right,
              size: 11,
              color: palette.textMuted,
            ),
            const SizedBox(width: 3),
            Expanded(
              child: Text(
                _phaseKey(phase),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.primary,
                  fontSize: 11,
                  fontFamily: 'monospace',
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// One dense task row (mockup .task-row): status glyph, id, name, jobs, and
/// the live duration for a non-terminal task (a local-clock tick, never a
/// poll) or the static terminal duration.
class _TaskRow extends StatelessWidget {
  const _TaskRow({
    super.key,
    required this.task,
    required this.selected,
    required this.onTap,
    required this.now,
    this.focusNode,
    this.nested = false,
  });

  final Task task;
  final bool selected;
  final VoidCallback onTap;
  final DateTime now;
  final FocusNode? focusNode;

  /// True when the row is nested under a phase sub-group head.
  final bool nested;

  static String _semanticsLabel(Task task) {
    final title = task.title;
    final status = task.status.trim().toLowerCase();
    if (status.isEmpty) return 'task $title';
    return 'task $title, $status';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final duration = _taskDurationLabel(task, now);
    // The palette law bans raw `Colors.*` in owned surfaces, so an unselected
    // row's 1px frame is the border token at zero alpha (identical paint).
    final rowBorder = selected
        ? palette.primary
        : palette.border.withValues(alpha: 0);
    return Semantics(
      button: true,
      selected: selected,
      label: _semanticsLabel(task),
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          focusNode: focusNode,
          borderRadius: BorderRadius.circular(4),
          child: Container(
            key: ValueKey('tasks-row-${selected ? 'sel' : 'unsel'}-${task.id}'),
            constraints: BoxConstraints(
              minHeight: isIosPlatform ? kIosTouchTarget : 0,
            ),
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 3),
            margin: EdgeInsets.only(left: nested ? 30 : 14),
            decoration: BoxDecoration(
              color: selected ? palette.surfaceAlt : null,
              border: Border.all(color: rowBorder),
              borderRadius: BorderRadius.circular(4),
            ),
            child: Row(
              children: [
                _StatusGlyph(state: task.status),
                const SizedBox(width: 4),
                Text(
                  task.id,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 10,
                    fontFamily: 'monospace',
                  ),
                ),
                const SizedBox(width: 4),
                Icon(
                  Icons.chevron_right,
                  size: 11,
                  color: selected ? palette.primary : palette.textMuted,
                ),
                const SizedBox(width: 4),
                _StateChip(state: task.status),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    task.title.isEmpty ? task.id : task.title.toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                    ),
                  ),
                ),
                if (duration.isNotEmpty) ...[
                  const SizedBox(width: 6),
                  Text(
                    duration,
                    key: ValueKey('tasks-task-duration-${task.id}'),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ],
                if ((task.totalJobs ?? 0) > 0) ...[
                  const SizedBox(width: 6),
                  Text(
                    '${task.completedJobs ?? 0}/${task.totalJobs} jobs',
                    key: ValueKey('tasks-task-jobs-${task.id}'),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: (task.failedJobs ?? 0) > 0
                          ? palette.error
                          : palette.textMuted,
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// One nested step row under the selected task (mockup .step-row): sequence,
/// glyph, description, agent, state, duration.
class _TreeStepRow extends StatelessWidget {
  const _TreeStepRow({
    super.key,
    required this.step,
    required this.inspected,
    required this.now,
    required this.onTap,
  });

  final TaskStepDetail step;
  final bool inspected;
  final DateTime now;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final duration = _stepDurationLabel(step, now);
    return Semantics(
      button: true,
      selected: inspected,
      label: 'inspect step ${step.sequence} ${step.description}',
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(3),
          child: Container(
            constraints: BoxConstraints(
              minHeight: isIosPlatform ? kIosTouchTarget : 0,
            ),
            padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
            child: Row(
              children: [
                SizedBox(
                  width: 26,
                  child: Text(
                    '#${step.sequence.toString().padLeft(2, '0')}',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
                _StatusGlyph(state: step.status),
                const SizedBox(width: 5),
                Expanded(
                  child: Text(
                    step.description.toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: inspected
                          ? palette.textPrimary
                          : palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
                if (duration.isNotEmpty) ...[
                  const SizedBox(width: 6),
                  Text(
                    duration,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ],
                const SizedBox(width: 6),
                Text(
                  step.status.toLowerCase(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 10,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

// ===========================================================================
// DETAIL pane: task inspector (level 2) + inspected step block (level 3)
// ===========================================================================

class _EmptyDetail extends StatelessWidget {
  const _EmptyDetail();

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Column(
      key: const ValueKey('tasks-detail-empty'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const SizedBox(height: 24),
        Text(
          'select a task',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 12,
          ),
        ),
        Text(
          '[j / k / enter]',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 11,
            fontFamily: 'monospace',
          ),
        ),
      ],
    );
  }
}

/// B-09: a selected task that is not in the current scope/tree (e.g. a link
/// whose project could not be adopted, or a row outside the page) renders a
/// visible explanation instead of-looking like no selection at all.
class _OutOfScopeDetail extends StatelessWidget {
  const _OutOfScopeDetail();

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Column(
      key: const ValueKey('tasks-detail-out-of-scope'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const SizedBox(height: 24),
        Text(
          'selected task is outside this project scope',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 12,
          ),
        ),
      ],
    );
  }
}

class _TaskInspectorPane extends StatelessWidget {
  const _TaskInspectorPane({
    super.key,
    required this.task,
    required this.plan,
    required this.steps,
    required this.stepsLoading,
    required this.stepsError,
    required this.inspectedStepId,
    required this.now,
    required this.onInspectStep,
    required this.onCloseStep,
    required this.onRetrySteps,
    required this.onClose,
  });

  final Task task;
  final Plan? plan;
  final List<TaskStepDetail>? steps;
  final bool stepsLoading;
  final String? stepsError;
  final String? inspectedStepId;
  final DateTime now;
  final void Function(String taskId, String stepId) onInspectStep;
  final VoidCallback onCloseStep;
  final VoidCallback onRetrySteps;
  final VoidCallback onClose;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final start = task.startedAt ?? task.createdAt;
    final terminal = _isTerminal(task.status);
    final end = task.completedAt;
    final elapsed = terminal
        ? end?.difference(start)
        : now.toUtc().difference(start.toUtc());
    final phase = _activePhaseLabel(steps);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // breadcrumb (mockup .crumbs): tasks > id, close on the right
        Row(
          children: [
            Text(
              'tasks',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.primary,
                fontSize: 11,
              ),
            ),
            Icon(Icons.chevron_right, size: 12, color: palette.textMuted),
            Expanded(
              child: Text(
                task.id,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                  fontFamily: 'monospace',
                ),
              ),
            ),
            Semantics(
              button: true,
              label: 'close inspector',
              child: IconButton(
                key: const ValueKey('tasks-inspector-close'),
                tooltip: 'close inspector',
                iconSize: 13,
                visualDensity: VisualDensity.compact,
                padding: EdgeInsets.zero,
                constraints: BoxConstraints.tightFor(
                  width: isIosPlatform ? kIosTouchTarget : 32,
                  height: isIosPlatform ? kIosTouchTarget : 32,
                ),
                icon: Icon(Icons.close, color: palette.textMuted),
                onPressed: onClose,
              ),
            ),
          ],
        ),
        const SizedBox(height: 4),
        Row(
          children: [
            _StatusGlyph(state: task.status),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                task.title.isEmpty ? task.id : task.title.toLowerCase(),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 13,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            _StateChip(state: task.status),
          ],
        ),
        const SizedBox(height: 8),
        _KV(
          rows: [
            ('state', task.status.toLowerCase()),
            ('agent', (task.agentId ?? '').isEmpty ? '-' : task.agentId!),
            ('plan', _planLabel(task, plan)),
            ('phase', phase ?? '-'),
            (
              'started',
              start.toUtc().toIso8601String().replaceFirst('.000Z', 'Z'),
            ),
            ('elapsed', elapsed == null ? '-' : _fmtStepDuration(elapsed)),
            (
              'jobs',
              '${task.completedJobs ?? 0}/${task.totalJobs ?? 0} jobs'
                  ' · ${task.failedJobs ?? 0} failed',
            ),
            ('tokens', _formatTokens(task.tokenUsage ?? 0)),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          'steps · click to inspect',
          key: const ValueKey('tasks-step-table-title'),
          style: CyberpunkTypography.label.copyWith(
            color: palette.primary,
            fontSize: 11,
            letterSpacing: 0.8,
          ),
        ),
        const SizedBox(height: 4),
        if (stepsLoading)
          // ignore: prefer_const_constructors
          LoadingNote('loading steps')
        else if (stepsError != null)
          Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              ErrorText(
                key: const ValueKey('tasks-steps-error'),
                message: stepsError!,
              ),
              TextButton(
                key: const ValueKey('tasks-steps-retry'),
                onPressed: onRetrySteps,
                child: const Text(
                  'retry',
                  style: CyberpunkTypography.bodySmall,
                ),
              ),
            ],
          )
        else if (steps == null || steps!.isEmpty)
          Text(
            'no steps recorded',
            key: const ValueKey('tasks-steps-empty'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          )
        else
          // grouped: active | queued | done (mockup stepGroup)
          for (final group in _stepGroups(steps!))
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Padding(
                  padding: const EdgeInsets.only(top: 4, bottom: 2),
                  child: Text(
                    '${group.label} (${group.steps.length})',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: group.label == 'failed'
                          ? palette.error
                          : palette.textMuted,
                      fontSize: 10,
                      letterSpacing: 0.5,
                    ),
                  ),
                ),
                for (final step in group.steps) ...[
                  _StepRow(
                    key: ValueKey('tasks-step-row-${step.id}'),
                    step: step,
                    inspected: step.id == inspectedStepId,
                    now: now,
                    onTap: () => onInspectStep(task.id, step.id),
                  ),
                  if (step.id == inspectedStepId)
                    _StepInspectBlock(
                      key: ValueKey('tasks-step-inspect-${step.id}'),
                      step: step,
                      task: task,
                      onClose: onCloseStep,
                    ),
                ],
              ],
            ),
        if ((task.linkedSessions ?? const []).isNotEmpty) ...[
          const SizedBox(height: 10),
          Text(
            'linked sessions (${task.linkedSessions!.length})',
            style: CyberpunkTypography.label.copyWith(
              color: palette.primary,
              fontSize: 11,
              letterSpacing: 0.8,
            ),
          ),
          const SizedBox(height: 2),
          for (final sid in task.linkedSessions!)
            Text(
              sid,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
                fontFamily: 'monospace',
              ),
            ),
        ],
      ],
    );
  }

  static String _planLabel(Task task, Plan? plan) {
    final name = task.planName;
    if (name != null && name.isNotEmpty) return name.toLowerCase();
    if (plan != null) {
      if (plan.title.isNotEmpty) return plan.title.toLowerCase();
      final goal = plan.goalId;
      if (goal != null && goal.isNotEmpty) return goal.toLowerCase();
      return plan.id.toLowerCase();
    }
    final pid = task.planId;
    if (pid != null && pid.isNotEmpty) return pid.toLowerCase();
    return '-';
  }

  /// The phase the task sits in: the first non-terminal step's phase, else
  /// the first step's phase. Null when the steps carry no phase (legacy).
  static String? _activePhaseLabel(List<TaskStepDetail>? steps) {
    if (steps == null || steps.isEmpty) return null;
    final ordered = List<TaskStepDetail>.of(steps)
      ..sort((a, b) => a.sequence.compareTo(b.sequence));
    for (final s in ordered) {
      final p = s.phase;
      if (p == null || p.isEmpty) continue;
      if (!_isTerminal(s.status)) return _phaseKey(p);
    }
    for (final s in ordered) {
      final p = s.phase;
      if (p != null && p.isNotEmpty) return _phaseKey(p);
    }
    return null;
  }

  static String _formatTokens(int n) {
    if (n <= 0) return '-';
    if (n >= 1000) return '${(n / 1000).toStringAsFixed(1)}k';
    return '$n';
  }

  static List<({String label, List<TaskStepDetail> steps})> _stepGroups(
    List<TaskStepDetail> steps,
  ) {
    final active = <TaskStepDetail>[];
    final failed = <TaskStepDetail>[];
    final queued = <TaskStepDetail>[];
    final done = <TaskStepDetail>[];
    for (final s in steps) {
      final st = s.status.toLowerCase();
      if (st == 'failed' ||
          st == 'rejected' ||
          st == 'cancelled' ||
          st == 'skipped' ||
          st == 'needs_info' ||
          st == 'error') {
        // B-13: failed/rejected/skipped/needs_info are errors, never "queued".
        failed.add(s);
      } else if (st == 'completed' || st == 'approved') {
        done.add(s);
      } else if (st == 'running' ||
          st == 'scheduled' ||
          st == 'executing' ||
          st == 'testing' ||
          st == 'reviewing') {
        active.add(s);
      } else {
        queued.add(s);
      }
    }
    return [
      if (active.isNotEmpty) (label: 'active', steps: active),
      if (failed.isNotEmpty) (label: 'failed', steps: failed),
      if (queued.isNotEmpty) (label: 'queued', steps: queued),
      if (done.isNotEmpty) (label: 'done', steps: done),
    ];
  }
}

/// One row of the inspector's step table.
class _StepRow extends StatelessWidget {
  const _StepRow({
    super.key,
    required this.step,
    required this.inspected,
    required this.now,
    required this.onTap,
  });

  final TaskStepDetail step;
  final bool inspected;
  final DateTime now;
  final VoidCallback onTap;

  static String _semanticsLabel(TaskStepDetail step) {
    final status = step.status.trim().toLowerCase();
    if (status.isEmpty) return 'step ${step.sequence} ${step.description}';
    return 'step ${step.sequence} ${step.description}, $status';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final verdict = step.reviewVerdict;
    return Semantics(
      button: true,
      selected: inspected,
      label: _semanticsLabel(step),
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(4),
          child: Container(
            constraints: BoxConstraints(
              minHeight: isIosPlatform ? kIosTouchTarget : 0,
            ),
            padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 3),
            decoration: BoxDecoration(
              color: inspected ? palette.surfaceAlt : null,
              borderRadius: BorderRadius.circular(4),
            ),
            child: Row(
              children: [
                Icon(
                  inspected ? Icons.expand_more : Icons.chevron_right,
                  size: 12,
                  color: inspected ? palette.primary : palette.textMuted,
                ),
                SizedBox(
                  width: 26,
                  child: Text(
                    '#${step.sequence.toString().padLeft(2, '0')}',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
                _StatusGlyph(state: step.status),
                const SizedBox(width: 5),
                Expanded(
                  child: Text(
                    step.description.toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                    ),
                  ),
                ),
                if ((step.agentId ?? '').isNotEmpty) ...[
                  const SizedBox(width: 6),
                  Flexible(
                    child: Text(
                      step.agentId!,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 10,
                        fontFamily: 'monospace',
                      ),
                    ),
                  ),
                ],
                if (verdict != null && verdict.isNotEmpty) ...[
                  const SizedBox(width: 6),
                  _VerdictChip(verdict: verdict),
                ],
                const SizedBox(width: 6),
                Text(
                  step.status.toLowerCase(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 10,
                  ),
                ),
                const SizedBox(width: 6),
                Text(
                  _stepDurationLabel(step, now),
                  key: ValueKey('tasks-step-duration-${step.id}'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 10,
                    fontFamily: 'monospace',
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Level 3: the inspected step's block — review verdict, claims, evidence
/// table and the per-step tool-call timeline (IC1 ledger route).
class _StepInspectBlock extends ConsumerStatefulWidget {
  const _StepInspectBlock({
    super.key,
    required this.step,
    required this.task,
    required this.onClose,
  });

  final TaskStepDetail step;
  final Task task;
  final VoidCallback onClose;

  @override
  ConsumerState<_StepInspectBlock> createState() => _StepInspectBlockState();
}

class _StepInspectBlockState extends ConsumerState<_StepInspectBlock> {
  List<StepToolCall>? _toolRows;
  bool _toolsLoading = false;
  String? _toolsError;
  int _toolsGeneration = 0;

  @override
  void initState() {
    super.initState();
    // Interaction-driven (the block exists only after the owner inspects a
    // step), so this is not a mount-time HTTP in the POL-05 sense. Still
    // generation-guarded against step switches.
    unawaited(_loadToolCalls(initial: true));
  }

  @override
  void didUpdateWidget(covariant _StepInspectBlock oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.step.id != widget.step.id) {
      _toolsGeneration++;
      _toolRows = null;
      _toolsError = null;
      unawaited(_loadToolCalls(initial: true));
    }
  }

  @override
  void dispose() {
    _toolsGeneration++;
    super.dispose();
  }

  Future<void> _loadToolCalls({bool initial = false}) async {
    final stepId = widget.step.id;
    final gen = ++_toolsGeneration;
    // initState cannot setState (the frame is still building); every later
    // call (retry) repaints through setState.
    if (initial) {
      _toolsLoading = true;
      _toolsError = null;
    } else {
      setState(() {
        _toolsLoading = true;
        _toolsError = null;
      });
    }
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getStepToolCalls(stepId);
      if (!mounted || gen != _toolsGeneration) return;
      final callsRaw = raw['calls'];
      final calls = <StepToolCall>[
        if (callsRaw is List)
          for (final c in callsRaw)
            if (c is Map) StepToolCall.fromJson(Map<String, dynamic>.from(c)),
      ];
      setState(() {
        _toolsLoading = false;
        _toolRows = calls;
      });
    } catch (e) {
      if (!mounted || gen != _toolsGeneration) return;
      setState(() {
        _toolsLoading = false;
        _toolsError = _uiErrorText(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final step = widget.step;
    return Container(
      margin: const EdgeInsets.only(left: 14, top: 2, bottom: 6),
      padding: const EdgeInsets.only(left: 10),
      decoration: BoxDecoration(
        border: Border(left: BorderSide(color: palette.primary, width: 2)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  step.description.toLowerCase(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                  ),
                ),
              ),
              Semantics(
                button: true,
                label: 'close step inspector',
                child: InkWell(
                  key: const ValueKey('tasks-step-inspect-close'),
                  onTap: widget.onClose,
                  borderRadius: BorderRadius.circular(3),
                  child: Container(
                    constraints: isIosPlatform
                        ? const BoxConstraints(
                            minWidth: kIosTouchTarget,
                            minHeight: kIosTouchTarget,
                          )
                        : null,
                    alignment: isIosPlatform ? Alignment.center : null,
                    padding: const EdgeInsets.all(2),
                    child: Icon(
                      Icons.close,
                      size: 12,
                      color: palette.textMuted,
                    ),
                  ),
                ),
              ),
            ],
          ),
          if ((step.reviewVerdict ?? '').isNotEmpty) ...[
            const SizedBox(height: 4),
            Row(
              children: [
                _VerdictChip(verdict: step.reviewVerdict!),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    (step.reviewReason ?? '').toLowerCase(),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
              ],
            ),
          ],
          if (step.claims.isNotEmpty) ...[
            const SizedBox(height: 4),
            _label('claims', palette),
            for (final claim in step.claims)
              Text(
                '· ${claim.toLowerCase()}',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
              ),
          ],
          const SizedBox(height: 6),
          _label('evidence (${step.evidence.length})', palette),
          if (step.evidence.isEmpty)
            Text(
              'none recorded',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
              ),
            )
          else
            for (final e in step.evidence)
              _EvidenceRow(key: ValueKey('ev-${e.source}-${e.type}'), e: e),
          const SizedBox(height: 6),
          _label('tool calls', palette),
          _buildToolCalls(palette),
          const SizedBox(height: 4),
          Text(
            'tokens (step): ${step.tokenUsage} · task total: '
            '${widget.task.tokenUsage ?? 0}'
            '${(step.conversationId ?? '').isEmpty ? '' : ' · conversation ${step.conversationId}'}',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 10,
              fontFamily: 'monospace',
            ),
          ),
        ],
      ),
    );
  }

  Widget _label(String text, AppPalette palette) => Padding(
    padding: const EdgeInsets.only(bottom: 2),
    child: Text(
      text,
      style: CyberpunkTypography.label.copyWith(
        color: palette.primary,
        fontSize: 10,
        letterSpacing: 0.8,
      ),
    ),
  );

  Widget _buildToolCalls(AppPalette palette) {
    if (_toolsLoading) {
      // ignore: prefer_const_constructors
      return LoadingNote('loading tool calls');
    }
    if (_toolsError != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'tool calls unavailable: $_toolsError',
            key: const ValueKey('tasks-step-tool-calls-unavailable'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          ),
          TextButton(
            key: const ValueKey('tasks-step-tool-calls-retry'),
            onPressed: () => unawaited(_loadToolCalls()),
            child: const Text('retry', style: CyberpunkTypography.bodySmall),
          ),
        ],
      );
    }
    final calls = _toolRows;
    if (calls == null || calls.isEmpty) {
      return Text(
        'no tool calls recorded for this step',
        key: const ValueKey('tasks-step-tool-calls-empty'),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }
    return Container(
      key: const ValueKey('tasks-step-tool-calls'),
      margin: const EdgeInsets.only(left: 3),
      padding: const EdgeInsets.only(left: 10),
      decoration: BoxDecoration(
        border: Border(left: BorderSide(color: palette.border, width: 2)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (var i = 0; i < calls.length; i++)
            _ToolCallRow(
              key: ValueKey('tasks-tool-call-row-$i'),
              index: i,
              call: calls[i],
            ),
        ],
      ),
    );
  }
}

/// One row of the per-step tool-call timeline (mockup .tl-item): tNN index,
/// tool name (primary), args_summary, then the meta line with result size,
/// duration and the error in the palette error role.
class _ToolCallRow extends StatelessWidget {
  const _ToolCallRow({super.key, required this.index, required this.call});

  final int index;
  final StepToolCall call;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final err = call.hasError;
    // Session-fallback ledger rows carry result_size=0/duration_ms=0 as
    // "not measured": render the placeholder instead of a measured 0b/0ms.
    final measured = call.resultSize > 0 || call.durationMs > 0;
    final meta = [
      if (measured) '→ ${_fmtResultSize(call.resultSize)}',
      if (measured) _fmtToolDuration(call.durationMs),
      if (err) call.error,
      if (!measured && !err) '-',
    ].join(' · ');
    return Padding(
      padding: const EdgeInsets.only(bottom: 5),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: 3),
            child: Container(
              width: 7,
              height: 7,
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: err ? palette.error : palette.border,
                border: Border.all(color: palette.surface),
              ),
            ),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      't${(index + 1).toString().padLeft(2, '0')}',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 10,
                        fontFamily: 'monospace',
                      ),
                    ),
                    const SizedBox(width: 5),
                    Flexible(
                      child: Text(
                        call.tool.isEmpty ? '?' : call.tool,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.primary,
                          fontSize: 11,
                          fontFamily: 'monospace',
                        ),
                      ),
                    ),
                    if (call.argsSummary.isNotEmpty) ...[
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          call.argsSummary,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: palette.textPrimary,
                            fontSize: 11,
                            fontFamily: 'monospace',
                          ),
                        ),
                      ),
                    ],
                  ],
                ),
                Padding(
                  padding: const EdgeInsets.only(left: 22),
                  child: Text(
                    meta,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: err ? palette.error : palette.textMuted,
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// One evidence row: type badge, source tool, subject mono, value
/// truncated-expandable, timestamp.
class _EvidenceRow extends StatefulWidget {
  const _EvidenceRow({super.key, required this.e});

  final StepEvidence e;

  @override
  State<_EvidenceRow> createState() => _EvidenceRowState();
}

class _EvidenceRowState extends State<_EvidenceRow> {
  bool _expanded = false;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final e = widget.e;
    final value = e.value;
    final long = value.length > 48;
    final shown = _expanded || !long ? value : '${value.substring(0, 45)}…';
    final valueStyle = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textMuted,
      fontSize: 11,
      fontFamily: 'monospace',
    );
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
                decoration: BoxDecoration(
                  color: palette.surfaceAlt,
                  border: Border.all(color: palette.border),
                  borderRadius: BorderRadius.circular(3),
                ),
                child: Text(
                  e.type,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.secondary,
                    fontSize: 10,
                    fontFamily: 'monospace',
                  ),
                ),
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  '${e.source.isEmpty ? '?' : e.source} · ${e.subject}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    fontFamily: 'monospace',
                  ),
                ),
              ),
            ],
          ),
          if (value.isNotEmpty)
            if (long)
              Semantics(
                button: true,
                label:
                    '${_expanded ? 'collapse' : 'expand'} evidence value '
                    '${e.source} ${e.subject}',
                child: Material(
                  type: MaterialType.transparency,
                  child: InkWell(
                    key: ValueKey(
                      'tasks-evidence-toggle-${e.source}-${e.type}',
                    ),
                    onTap: () => setState(() => _expanded = !_expanded),
                    borderRadius: BorderRadius.circular(3),
                    child: _iosTouchBox(Text(shown, style: valueStyle)),
                  ),
                ),
              )
            else
              Text(shown, style: valueStyle),
          if (e.timestamp.isNotEmpty)
            Text(
              e.timestamp,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 10,
                fontFamily: 'monospace',
              ),
            ),
        ],
      ),
    );
  }
}

/// label / value grid for the inspector header (mockup .kv).
class _KV extends StatelessWidget {
  const _KV({required this.rows});

  final List<(String, String)> rows;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final row in rows)
          Padding(
            padding: const EdgeInsets.only(bottom: 3),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: 60,
                  child: Text(
                    row.$1,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
                Expanded(
                  child: Text(
                    row.$2,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
              ],
            ),
          ),
      ],
    );
  }
}

// ---------------------------------------------------------------------------
// glyphs + chips (mockup GLYPH map; palette roles only — no hex)
// ---------------------------------------------------------------------------

/// Status glyph: checkbox (done) / spinner-ish (running) / lock (awaiting
/// approval) / red-x (failed family) / blocked-slash / dashed circle.
class _StatusGlyph extends StatelessWidget {
  const _StatusGlyph({required this.state});

  final String state;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final s = state.toLowerCase();
    final Widget icon;
    if (s == 'completed' || s == 'approved') {
      icon = Icon(
        Icons.check_box_outlined,
        size: 13,
        color: palette.secondary,
        semanticLabel: s,
      );
    } else if (s == 'executing' ||
        s == 'testing' ||
        s == 'running' ||
        s == 'scheduled') {
      // Static glyph (not an indeterminate spinner): many rows render at
      // once and a perpetual animation keeps every widget test busy.
      icon = Icon(
        Icons.autorenew,
        size: 13,
        color: palette.warning,
        semanticLabel: s,
      );
    } else if (s == 'awaiting_approval' || s == 'reviewing') {
      icon = Icon(
        Icons.lock_outline,
        size: 12,
        color: palette.primary,
        semanticLabel: s,
      );
    } else if (s == 'failed' || s == 'rejected' || s == 'cancelled') {
      icon = Icon(
        Icons.close,
        size: 13,
        color: palette.error,
        semanticLabel: s,
      );
    } else if (s == 'blocked' || s == 'needs_info') {
      icon = Icon(
        Icons.do_not_disturb_on_outlined,
        size: 13,
        color: palette.error,
        semanticLabel: s,
      );
    } else {
      // pending | ready | planning | draft | queued | legacy
      icon = Icon(
        Icons.radio_button_unchecked,
        size: 11,
        color: palette.textMuted,
        semanticLabel: s,
      );
    }
    return SizedBox(width: 14, height: 14, child: Center(child: icon));
  }
}

/// Real-state chip (task states render verbatim).
class _StateChip extends StatelessWidget {
  const _StateChip({required this.state});

  final String state;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final s = state.toLowerCase();
    final color = switch (s) {
      'completed' || 'approved' => palette.secondary,
      'executing' || 'testing' || 'running' || 'scheduled' => palette.warning,
      'awaiting_approval' || 'reviewing' => palette.primary,
      'failed' ||
      'rejected' ||
      'cancelled' ||
      'blocked' ||
      'needs_info' => palette.error,
      _ => palette.textMuted,
    };
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        s,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontSize: 10,
        ),
      ),
    );
  }
}

/// Filter chip (mockup .chip / .chip.active).
class _FilterChip extends StatelessWidget {
  const _FilterChip({
    super.key,
    required this.label,
    required this.active,
    required this.onTap,
  });

  final String label;
  final bool active;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final touch = isIosPlatform ? kIosTouchTarget : 0.0;
    return Semantics(
      button: true,
      selected: active,
      label: 'filter $label',
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(10),
          child: Container(
            constraints: BoxConstraints(minWidth: touch, minHeight: touch),
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
            decoration: BoxDecoration(
              color: active ? palette.primary.withValues(alpha: 0.08) : null,
              border: Border.all(
                color: active ? palette.primary : palette.border,
              ),
              borderRadius: BorderRadius.circular(10),
            ),
            child: Center(
              widthFactor: 1,
              heightFactor: 1,
              child: Text(
                label,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: active ? palette.primary : palette.textMuted,
                  fontSize: 11,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// review verdict chip (`approved` green / `rejected` red / `needs_info`
/// warning).
class _VerdictChip extends StatelessWidget {
  const _VerdictChip({required this.verdict});

  final String verdict;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final color = switch (verdict.toLowerCase()) {
      'approved' => palette.secondary,
      'rejected' => palette.error,
      'needs_info' => palette.warning,
      _ => palette.textMuted,
    };
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        verdict.toLowerCase(),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontSize: 10,
        ),
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// formatters
// ---------------------------------------------------------------------------

/// Duration label for a step: live `now - started_at` for a running step,
/// `completed_at - started_at` for a terminal one, '' when neither applies.
String _stepDurationLabel(TaskStepDetail step, DateTime now) {
  final live = step.liveDurationAt(now);
  final d = live ?? step.duration;
  return d == null ? '' : _fmtStepDuration(d);
}

/// Duration label for a task row / inspector header: live `now - start` for a
/// non-terminal task, `completed_at - start` once terminal, '' when the row
/// carries no timestamps.
String _taskDurationLabel(Task task, DateTime now) {
  final start = task.startedAt ?? task.createdAt;
  if (_isTerminal(task.status)) {
    final end = task.completedAt;
    if (end == null) return '';
    final d = end.difference(start);
    return d.isNegative ? '' : _fmtStepDuration(d);
  }
  final d = now.toUtc().difference(start.toUtc());
  return _fmtStepDuration(d.isNegative ? Duration.zero : d);
}

/// Compact duration: `2h5m` / `26m` / `45s`.
String _fmtStepDuration(Duration d) {
  if (d.inHours >= 1) return '${d.inHours}h${d.inMinutes % 60}m';
  if (d.inMinutes >= 1) return '${d.inMinutes}m';
  return '${d.inSeconds}s';
}

/// Compact tool-call duration: `612ms` / `1.9s` / `1m2.5s`.
String _fmtToolDuration(int ms) {
  if (ms < 1000) return '${ms < 0 ? 0 : ms}ms';
  final s = ms / 1000;
  if (s < 60) return '${s.toStringAsFixed(1)}s';
  final minutes = ms ~/ 60000;
  final secs = ((ms % 60000) / 1000).toStringAsFixed(1);
  return '${minutes}m${secs}s';
}

/// Compact result size in bytes: `820b` / `4.0kb` / `1.2mb`.
String _fmtResultSize(int bytes) {
  if (bytes <= 0) return '0b';
  if (bytes < 1024) return '${bytes}b';
  if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)}kb';
  return '${(bytes / (1024 * 1024)).toStringAsFixed(1)}mb';
}

/// User-facing error text: keeps the daemon message and HTTP status but
/// strips exception wrapper classes so banners never leak raw wrappers.
String _uiErrorText(Object error) {
  if (error is SdkApiException) {
    final message = error.message.trim();
    if (message.isEmpty) {
      return error.statusCode > 0
          ? 'HTTP ${error.statusCode}'
          : 'request failed';
    }
    return error.statusCode > 0
        ? '$message (HTTP ${error.statusCode})'
        : message;
  }
  var text = '$error'.trim();
  final newline = text.indexOf('\n');
  if (newline >= 0) text = text.substring(0, newline).trim();
  final wrapper = RegExp(
    r'^(?:[A-Za-z_][A-Za-z0-9_.]*)?(?:Exception|Error)\b[^:]*:\s*',
  ).firstMatch(text);
  if (wrapper != null) text = text.substring(wrapper.end).trim();
  if (text.isEmpty) return 'request failed';
  return text;
}

/// Case-insensitive phase identity for grouping and widget keys.
String _phaseKey(String phase) => phase.trim().toLowerCase();

/// True for the terminal task states (no live duration).
bool _isTerminal(String state) {
  final s = state.toLowerCase();
  return s == 'completed' ||
      s == 'failed' ||
      s == 'rejected' ||
      s == 'cancelled';
}
