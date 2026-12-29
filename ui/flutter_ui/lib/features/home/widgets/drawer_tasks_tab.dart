import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show Plan, Session, Task;
import '../../../models/task_step_detail.dart';
import '../../../providers/providers.dart';
import '../../../services/sdk_client.dart' show SdkApiException;
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/error_banner.dart' show ErrorText;
import '../../../widgets/loading.dart' show LoadingNote;

/// Drawer tasks tab — the picked 302-tree-outline tasks visualization
/// (.scratch/sketches/tasks-visualization/302-tree-outline/index.html,
/// owner pick 2026-12-27), introspection-extended with a task inspector
/// (level 2) and a step evidence drill-down (level 3).
///
/// Data path — the drawer is a VIEW of the tasks surface, not a second
/// fetch path:
///  * tree: [taskProvider] (task.list; the shell/connection refresh owns
///    the load) + [planProvider] (the plan/task join via plan.task_id, with
///    the IC2 plan_name/goal_id fallbacks). The tree groups under plan heads
///    and, when a plan's steps carry >1 distinct phase, phase sub-groups.
///  * phase data: listTasks rows carry no steps, so the tree's phase level
///    comes from a bounded, generation-guarded steps prefetch
///    ([_prefetchPhaseSteps]) armed on the POL-05 activation-timer idiom
///    (1s timer, cancelled on dispose) and re-armed from provider listeners
///    when new task ids arrive or the active session switches. It fills a
///    tree-only cache ([_phaseStepsCache]) so it never suppresses the
///    inspector's own fresh fetch. The plain tree renders while it loads; a
///    failure silently falls back to no phase level.
///  * inspector + step detail: one bounded `tasks/{id}/steps` fetch per
///    opened task (fresh on open, deduped against an in-flight fetch, C-3
///    generation guard — mirrors sessions_detail.dart's trace fetch), and
///    one per-step tool-call fetch (`tasks/steps/{step_id}/tool-calls`) per
///    opened step.
/// Mount stays a pure provider consumption (POL-05): the timer defers both
/// the phase prefetch and the user-tap fetches fire only on interaction.
///
/// Scope (owner ruling): ONLY the tasks associated with the active session.
/// Association is the `linked_sessions` link the daemon ships on task rows
/// (the `session_tasks` join), matched against the session's id and
/// conversation id via [Task.isLinkedToSession]; the legacy `session_id`
/// field is accepted too. No project-wide or goal-join widening: a task from
/// another session never appears here.
///
/// The provider list (taskProvider) is a global newest-N list, so the
/// drawer also fetches the session-scoped list (`GET /api/v1/tasks?
/// session_id=...`, server joins `session_tasks`) after the same 1s
/// activation timer and merges it with the provider's linked rows; a fetch
/// failure falls back silently to the provider rows.
class DrawerTasksTabBody extends ConsumerStatefulWidget {
  const DrawerTasksTabBody({super.key});

  @override
  ConsumerState<DrawerTasksTabBody> createState() => _DrawerTasksTabBodyState();
}

class _DrawerTasksTabBodyState extends ConsumerState<DrawerTasksTabBody> {
  /// Drill-down stack: empty = tree pane; 'task:<id>' = task inspector;
  /// 'step:<taskId>:<stepId>' = step evidence detail (FQ-8: keyed by step
  /// id, never by sequence, so duplicate/legacy sequence values can never
  /// collide or misroute). Escape pops one level; a task click pushes
  /// level 2; a step click pushes level 3. NOT a modal — the pane content
  /// swaps in place (drawer idiom).
  final List<String> _nav = [];

  /// Stable per-task focus nodes for the tree rows (UX-5): kept on the
  /// drawer state so a phase-prefetch rebuild that reparents a row can
  /// re-request focus on the same task after the frame.
  final Map<String, FocusNode> _taskRowFocusNodes = {};

  /// Bounded live refresh while an open pane shows an active step (FQ-5):
  /// polls the OPEN task's steps every [_liveRefreshInterval] so a step that
  /// finishes on the daemon stops ticking as running. Armed only while a
  /// visible pane renders an active step; cancelled when no active step
  /// remains, on back/nav, on session switch, and on dispose.
  Timer? _liveRefreshTimer;
  String? _liveRefreshTaskId;
  bool _liveVisible = true;
  static const Duration _liveRefreshInterval = Duration(seconds: 5);

  /// Activation timer for the tree's phase prefetch (POL-05
  /// activation-timer idiom, same shape as context_drawer.dart's
  /// _ChangesBody): the drawer performs no HTTP at mount; the deferred
  /// bounded steps prefetch starts after 1s so the drawer is a pure provider
  /// consumer on the mount frame. Re-armed from the provider listeners in
  /// [build] when new task ids arrive or the session switches; dispose()
  /// cancels it.
  Timer? _phaseTimer;

  /// Session-scoped task rows fetched from the server after the activation
  /// timer (`GET /api/v1/tasks?session_id=...`). Null until the first fetch
  /// lands; [TaskState.tasks] stays the global provider list and the two are
  /// merged for display by [_displayTasks]. Cleared on session switch.
  List<Task>? _sessionTasks;
  int _sessionTasksGen = 0;

  /// "include lineage" toggle (session-fidelity C-E4): when true the
  /// session-scoped task fetches send `include_lineage=true`, widening the
  /// task list to tasks linked to any ancestor session.
  bool _includeLineage = false;

  @override
  void initState() {
    super.initState();
    _schedulePhasePrefetch();
  }

  /// (Re-)arm the 1s phase-prefetch timer, cancelling any pending one. The
  /// same timer triggers the session-scoped tasks fetch.
  void _schedulePhasePrefetch() {
    _phaseTimer?.cancel();
    _phaseTimer = Timer(const Duration(seconds: 1), () {
      _phaseTimer = null;
      if (!mounted) return;
      unawaited(_prefetchPhaseSteps());
      unawaited(_loadSessionTasks());
    });
  }

  /// Fetch the active session's task rows from the server (`session_id`
  /// query = the `session_tasks` join on the daemon) so the pane stays
  /// complete even when the provider's global newest-N list is truncated.
  /// Queries both id shapes (the session id and the conversation id) because
  /// chat-created tasks link under the conversation id while CLI/API-created
  /// ones use the session id. Best-effort: a failure keeps the provider's
  /// session-linked rows. Generation-guarded (C-3): a session switch or
  /// dispose discards the late answer. Runs only after the 1s activation
  /// timer (POL-05), so mount stays HTTP-free.
  Future<void> _loadSessionTasks({bool? revertOnFailureTo}) async {
    final session = ref.read(activeSessionProvider);
    final sessionId = session?.id ?? '';
    if (session == null || sessionId.isEmpty) {
      if (_sessionTasks != null && mounted) {
        setState(() {
          _sessionTasks = null;
        });
      }
      return;
    }
    final conversationId = session.conversationId ?? '';
    final ids = <String>{
      sessionId,
      if (conversationId.isNotEmpty) conversationId,
    };
    final gen = ++_sessionTasksGen;
    final requestedLineage = _includeLineage;
    final client = ref.read(sdkClientProvider);
    final merged = <String, Task>{};
    var anyOk = false;
    for (final id in ids) {
      try {
        final raw = await client.listTasks(
          sessionId: id,
          includeLineage: requestedLineage,
        );
        anyOk = true;
        for (final m in raw) {
          final t = Task.fromJson(m);
          merged.putIfAbsent(t.id, () => t);
        }
      } catch (_) {
        // Best-effort: the provider's session-linked rows still render.
      }
    }
    if (!mounted || gen != _sessionTasksGen) return;
    if (!anyOk) {
      // FQ-1: every session-task fetch failed. Keep the last good rows and
      // revert a toggle that asked for this fetch, so the control can never
      // stay checked over rows the lineage fetch failed to load.
      if (revertOnFailureTo != null && _includeLineage != revertOnFailureTo) {
        setState(() {
          _includeLineage = revertOnFailureTo;
        });
      }
      return;
    }
    final nextList = merged.values.toList(growable: false);
    // Rebuild only when the fetched rows change what the pane shows: an
    // identical answer must not trigger a frame (a TickerMode-disabled pane
    // stays byte-identical while it waits; the duration-ticker pause test
    // pins this). FQ-1: compare the full displayed set both ways, so a
    // removal (toggling include lineage OFF returns a strict subset) triggers
    // a rebuild just like an addition or a status/title delta.
    final providerTasks = ref.read(taskProvider).tasks;
    final activeSession = ref.read(activeSessionProvider);
    final before = _displayTasks(
      providerTasks,
      _sessionTasks,
      activeSession,
      includeLineage: _includeLineage,
    );
    final after = _displayTasks(
      providerTasks,
      nextList,
      activeSession,
      includeLineage: _includeLineage,
    );
    final beforeById = {for (final t in before) t.id: t};
    final adds = after.any((t) => !beforeById.containsKey(t.id));
    var changed = before.length != after.length;
    if (!changed) {
      for (final t in after) {
        final prev = beforeById[t.id];
        if (prev == null) {
          changed = true;
          break;
        }
        if (prev.status != t.status || prev.title != t.title) {
          changed = true;
          break;
        }
      }
    }
    _sessionTasks = nextList;
    if (changed) {
      setState(() {});
    }
    // New session tasks arrived: re-arm the shared activation timer once so
    // the phase prefetch covers them (the second pass sees no new ids).
    if (adds) {
      _schedulePhasePrefetch();
    }
  }

  /// Clear per-session caches when the active session changes so the new
  /// session starts from a clean tree, plain inspector and fresh prefetch.
  void _resetForSessionSwitch() {
    _phaseTimer?.cancel();
    _phaseTimer = null;
    _stopLiveRefresh();
    for (final node in _taskRowFocusNodes.values) {
      node.dispose();
    }
    _taskRowFocusNodes.clear();
    _phaseGeneration++;
    _stepsGeneration++;
    _sessionTasksGen++;
    _sessionTasks = null;
    _phaseStepsCache.clear();
    _phaseAttempted.clear();
    _stepsCache.clear();
    _stepsErrors.clear();
    _stepsLoading = null;
    _nav.clear();
  }

  @override
  Widget build(BuildContext context) {
    // Re-arm the deferred prefetch when late task rows arrive (provider
    // still loading at t=1s, error-retry reload, new task added) and reset
    // caches when the active session switches. Listeners live before the
    // early returns so they stay registered across loading/error builds.
    ref.listen<TaskState>(taskProvider, (previous, next) {
      if (previous == null) return;
      final previousIds = {for (final t in previous.tasks) t.id};
      final hasNewIds = next.tasks.any((t) => !previousIds.contains(t.id));
      if (hasNewIds) _schedulePhasePrefetch();
    });
    ref.listen<Session?>(activeSessionProvider, (previous, next) {
      if ((previous?.id ?? '') == (next?.id ?? '')) return;
      _resetForSessionSwitch();
      _schedulePhasePrefetch();
    });
    // Mount-time posture (POL-05): pure provider watch, no fetch here.
    // isLoading renders the LoadingNote state; a failed load renders
    // ErrorText + the provider's own retry seam via the refresh affordance.
    final taskState = ref.watch(taskProvider);
    final planState = ref.watch(planProvider);
    final session = ref.watch(activeSessionProvider);
    final sessionId = session?.id;
    final palette = CyberpunkColors.active;

    if (taskState.isLoading && taskState.tasks.isEmpty) {
      return const LoadingNote('loading tasks');
    }
    if (taskState.error != null && taskState.tasks.isEmpty) {
      return Column(
        key: const ValueKey('drawer-tasks-error'),
        mainAxisSize: MainAxisSize.min,
        children: [
          ErrorText(message: taskState.error!),
          TextButton(
            key: const ValueKey('drawer-tasks-retry'),
            onPressed: () => ref.read(taskProvider.notifier).loadTasks(),
            child: const Text('retry', style: CyberpunkTypography.bodySmall),
          ),
        ],
      );
    }

    final plans = planState.plans;
    // Owner scope: ONLY the tasks associated with the active session (the
    // `linked_sessions` wire link, matched on session id + conversation id).
    // No project-wide or goal-join widening.
    final tasks = _displayTasks(
      taskState.tasks,
      _sessionTasks,
      session,
      includeLineage: _includeLineage,
    );

    // Drill-down levels replace the pane content (breadcrumb back, not a
    // modal), matching the drawer idiom.
    final visible = TickerMode.valuesOf(context).enabled;
    for (final entry in _nav.reversed) {
      if (entry.startsWith('step:')) {
        final parsed = _parseStepNav(entry);
        if (parsed == null) continue;
        final step = _stepsFor(
          parsed.$1,
        )?.where((s) => s.id == parsed.$2).firstOrNull;
        if (step != null) {
          _syncLiveRefresh(parsed.$1, visible: visible);
          return _StepDetailPane(
            key: ValueKey('drawer-tasks-step-${step.id}'),
            step: step,
            onBack: () => setState(() {
              if (_nav.isNotEmpty) _nav.removeLast();
            }),
          );
        }
        continue;
      }
      if (entry.startsWith('task:')) {
        final id = entry.substring(5);
        final task = tasks.where((t) => t.id == id).firstOrNull;
        if (task != null) {
          _syncLiveRefresh(id, visible: visible);
          return _TaskInspectorPane(
            key: const ValueKey('drawer-tasks-inspector'),
            task: task,
            plan: _planForTask(plans, task),
            steps: _stepsFor(id),
            stepsLoading: _stepsLoading == id && _stepsFor(id) == null,
            stepsError: _stepsErrors[id],
            onBack: () => setState(() {
              if (_nav.isNotEmpty) _nav.removeLast();
            }),
            onOpenStep: (s) =>
                setState(() => _nav.add('step:${task.id}:${s.id}')),
            onRetrySteps: () => unawaited(_loadSteps(id, force: true)),
          );
        }
        continue;
      }
    }

    // Tree pane: no open task pane to refresh (cancels any live poll).
    _stopLiveRefresh();

    final lineageToggle = _includeLineageToggle();

    if (tasks.isEmpty) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          lineageToggle,
          const SizedBox(height: 6),
          Text(
            sessionId == null || sessionId.isEmpty
                ? 'no active session'
                : 'no tasks on this session',
            key: const ValueKey('drawer-tasks-empty'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          ),
        ],
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        lineageToggle,
        const SizedBox(height: 6),
        _TreePane(
          key: const ValueKey('drawer-tasks-body'),
          tasks: tasks,
          plans: plans,
          stepsByTask: _phaseStepsCache,
          selectedTaskId: _selectedTaskId,
          rowFocusNodes: _taskRowFocusNodes,
          onOpenTask: (task) {
            setState(() {
              _nav.add('task:${task.id}');
            });
            // Opening a task always fetches fresh steps (deduped in-flight) so a
            // prefetched or earlier snapshot can never freeze a running step.
            unawaited(_loadSteps(task.id, force: true));
          },
        ),
      ],
    );
  }

  /// "include lineage" preference row (UX-5/FQ-15): a real Material [Switch]
  /// (toggle semantics role + Enter/Space keyboard path via its internal
  /// FocusableActionDetector), not a hand-rolled checkbox InkWell. The label
  /// merges into the switch's semantics node so assistive tech announces one
  /// "include lineage, switch, on/off" control. Toggling flips the flag and
  /// refetches the session-scoped task list with `include_lineage=true`; a
  /// failed fetch reverts the switch (FQ-1) so it never reads checked over
  /// rows it failed to load.
  ///
  /// UX-5 (#518): the label text is part of the toggle's hit target too —
  /// tapping it flips the switch, so the whole row is clickable again after
  /// the hand-rolled checkbox became a [Switch]. The label uses a sibling
  /// GestureDetector (never an InkWell wrapping the Switch, so the control
  /// stays a plain Material Switch with its own key, toggle semantics,
  /// 48px hit target and keyboard focus path).
  Widget _includeLineageToggle() {
    final palette = CyberpunkColors.active;
    return MergeSemantics(
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Switch(
            key: const ValueKey('drawer-tasks-include-lineage'),
            value: _includeLineage,
            onChanged: _onIncludeLineageChanged,
            activeTrackColor: palette.primary.withValues(alpha: 0.35),
            activeThumbColor: palette.primary,
            inactiveThumbColor: palette.textMuted,
            inactiveTrackColor: palette.surfaceAlt,
          ),
          const SizedBox(width: 4),
          Expanded(
            child: MouseRegion(
              cursor: SystemMouseCursors.click,
              child: GestureDetector(
                key: const ValueKey('drawer-tasks-include-lineage-label'),
                behavior: HitTestBehavior.opaque,
                onTap: () => _onIncludeLineageChanged(!_includeLineage),
                child: ConstrainedBox(
                  constraints: const BoxConstraints(minHeight: 48),
                  child: Align(
                    alignment: Alignment.centerLeft,
                    child: Text(
                      'include lineage',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: _includeLineage
                            ? palette.primary
                            : palette.textMuted,
                        fontSize: 11,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  /// Shared flip path for both the [Switch] and the tappable label: flips
  /// the flag, paints the new state immediately (OFF hides lineage rows on
  /// the same frame — FQ-1 #494), then refetches the session-scoped rows;
  /// a failed fetch reverts to [previous].
  void _onIncludeLineageChanged(bool value) {
    if (value == _includeLineage) return;
    final previous = _includeLineage;
    setState(() {
      _includeLineage = value;
    });
    unawaited(_loadSessionTasks(revertOnFailureTo: previous));
  }

  /// The id of the task inspector currently on top of the nav stack (null
  /// on the tree pane or when a step detail is on top).
  String? get _selectedTaskId {
    for (final entry in _nav.reversed) {
      if (entry.startsWith('step:')) return _parseStepNav(entry)?.$1;
      if (entry.startsWith('task:')) return entry.substring(5);
    }
    return null;
  }

  /// Parse a step nav entry `step:<taskId>:<stepId>` (the step id may itself
  /// contain colons, so only the first separator splits).
  static (String, String)? _parseStepNav(String entry) {
    final rest = entry.substring(5);
    final sep = rest.indexOf(':');
    if (sep <= 0) return null;
    return (rest.substring(0, sep), rest.substring(sep + 1));
  }

  // ---------------------------------------------------------------------
  // bounded live refresh (FQ-5)
  // ---------------------------------------------------------------------

  bool _hasActiveStep(List<TaskStepDetail>? steps) {
    if (steps == null) return false;
    for (final s in steps) {
      if (s.completedAt == null && s.isRunning && s.startedAt != null) {
        return true;
      }
    }
    return false;
  }

  /// Arm/keep the 5s live refresh only while a visible open pane (inspector
  /// or step detail) is showing an active step for [taskId]; otherwise stop
  /// it. Called from build so navigation/back and a terminal refresh cancel
  /// the timer without extra bookkeeping.
  void _syncLiveRefresh(String taskId, {required bool visible}) {
    final shouldRun = visible && _hasActiveStep(_stepsFor(taskId));
    if (shouldRun) {
      _liveRefreshTaskId = taskId;
      _liveVisible = true;
      _liveRefreshTimer ??= Timer.periodic(
        _liveRefreshInterval,
        (_) => _onLiveRefreshTick(),
      );
    } else {
      _stopLiveRefresh();
    }
  }

  void _stopLiveRefresh() {
    _liveRefreshTimer?.cancel();
    _liveRefreshTimer = null;
    _liveRefreshTaskId = null;
    _liveVisible = false;
  }

  void _onLiveRefreshTick() {
    if (!mounted) {
      _stopLiveRefresh();
      return;
    }
    final taskId = _liveRefreshTaskId;
    if (taskId == null || !_liveVisible) {
      _stopLiveRefresh();
      return;
    }
    if (!TickerMode.valuesOf(context).enabled || _selectedTaskId != taskId) {
      _stopLiveRefresh();
      return;
    }
    if (!_hasActiveStep(_stepsFor(taskId))) {
      _stopLiveRefresh();
      return;
    }
    // Silent single-flight refresh: keeps the pane painted and never turns
    // a transient poll failure into an error banner.
    unawaited(_loadSteps(taskId, force: true, silent: true));
  }

  String? _focusedTaskId() {
    final primary = FocusManager.instance.primaryFocus;
    if (primary == null) return null;
    for (final entry in _taskRowFocusNodes.entries) {
      if (identical(entry.value, primary)) return entry.key;
    }
    return null;
  }

  // ---------------------------------------------------------------------
  // steps fetch (bounded, C-3 guarded)
  // ---------------------------------------------------------------------

  /// Inspector/step-detail steps cache, keyed by task id. Filled only by
  /// [_loadSteps] (fresh on every task open), never by the tree prefetch.
  final Map<String, List<TaskStepDetail>> _stepsCache = {};

  /// Tree-only steps cache for phase grouping. The prefetch fills this so
  /// its snapshot can never suppress or stale the inspector's fetch.
  final Map<String, List<TaskStepDetail>> _phaseStepsCache = {};

  String? _stepsLoading;

  /// Per-task inspector error text (FQ-2): keyed by task id so one task's
  /// failure never leaks into another task's inspector.
  final Map<String, String> _stepsErrors = {};
  int _stepsGeneration = 0;

  /// Task ids the bounded phase prefetch already attempted (success or
  /// failure). Keeps the prefetch one-shot per task per pane lifetime.
  final Set<String> _phaseAttempted = {};
  int _phaseGeneration = 0;

  /// Cap on the number of steps fetches the phase prefetch may issue in one
  /// pass; keeps the drawer bounded on very large task lists. Further passes
  /// are re-armed one pass at a time.
  static const int _phasePrefetchLimit = 40;

  List<TaskStepDetail>? _stepsFor(String taskId) => _stepsCache[taskId];

  /// The currently scoped tasks, read from the live providers (same scope as
  /// build: session-linked provider rows unioned with the session-scoped
  /// fetch).
  List<Task> _currentScopedTasks() {
    final session = ref.read(activeSessionProvider);
    return _displayTasks(
      ref.read(taskProvider).tasks,
      _sessionTasks,
      session,
      includeLineage: _includeLineage,
    );
  }

  /// Bounded, generation-guarded phase prefetch for the tree's phase
  /// sub-groups (T2). listTasks rows carry no steps, so the tree can only
  /// learn a task's phase from its steps fetch; this walks the tasks in the
  /// drawer scope once (deduped against [_phaseStepsCache] and
  /// [_phaseAttempted]) and fills [_phaseStepsCache] so the tree rebuilds
  /// with phase heads. Failures are silent: the tree keeps its plain
  /// plan > task layout. C-3 guard: bump [_phaseGeneration] discards
  /// in-flight results after teardown or a session switch.
  Future<void> _prefetchPhaseSteps() async {
    if (!mounted) return;
    final tasks = _currentScopedTasks();
    final pending = <String>[];
    for (final t in tasks) {
      if (_phaseStepsCache.containsKey(t.id) ||
          _phaseAttempted.contains(t.id)) {
        continue;
      }
      if (pending.contains(t.id)) continue;
      pending.add(t.id);
      if (pending.length >= _phasePrefetchLimit) break;
    }
    if (pending.isEmpty) return;
    final gen = ++_phaseGeneration;
    final client = ref.read(sdkClientProvider);
    final focusedTaskId = _focusedTaskId();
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
        // Phase data is best-effort; the plain tree stays (no error crash).
        continue;
      }
    }
    if (!mounted || gen != _phaseGeneration) return;
    if (changed) {
      setState(() {});
      // UX-5: the phase insert reparents task rows (the stable row key keeps
      // identity where possible, but a reparent swaps the element). Restore
      // keyboard focus onto the same task row after the frame, best-effort.
      if (focusedTaskId != null) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted) return;
          final node = _taskRowFocusNodes[focusedTaskId];
          if (node == null || node.context == null) return;
          if (!node.hasFocus) node.requestFocus();
        });
      }
    }
    // More ids than one pass allows: arm the next bounded pass.
    final hasMore = _currentScopedTasks().any(
      (t) =>
          !_phaseStepsCache.containsKey(t.id) &&
          !_phaseAttempted.contains(t.id),
    );
    if (hasMore) _schedulePhasePrefetch();
  }

  /// One bounded steps fetch per task id: an in-flight fetch for the same
  /// task returns immediately, so rebuilds never storm the RPC (same
  /// contract as tasks_detail.dart's hydration latch). Opening a task
  /// passes [force] to always refetch fresh steps (prefetch never suppresses
  /// this); a retry on an errored task refetches the same way.
  ///
  /// C-3 guard: the task id is captured at await entry; after the await,
  /// both apply paths discard when the generation moved (another fetch
  /// superseded, a session switch, or the pane was torn down — dispose bumps
  /// the generation) or the inspector no longer shows this task.
  Future<void> _loadSteps(
    String taskId, {
    bool force = false,
    bool silent = false,
  }) async {
    if (_stepsLoading == taskId) return;
    if (!force &&
        _stepsCache.containsKey(taskId) &&
        !_stepsErrors.containsKey(taskId)) {
      return;
    }
    final gen = ++_stepsGeneration;
    _stepsLoading = taskId;
    if (!silent) _stepsErrors.remove(taskId);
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
        // Mirror into the tree cache so prefetch skips an already-fetched
        // task's phase data.
        _phaseStepsCache[taskId] = steps;
      });
    } catch (e) {
      if (!mounted || gen != _stepsGeneration) return;
      setState(() {
        _stepsLoading = null;
        // A silent live-refresh failure keeps the last rendered steps (and
        // any existing error); only user-driven fetches surface an error.
        if (!silent) {
          _stepsErrors[taskId] = 'steps unavailable: ${_uiErrorText(e)}';
        }
      });
    }
  }

  @override
  void dispose() {
    // In-flight continuation must not apply after teardown (C-3).
    _stepsGeneration++;
    _phaseGeneration++;
    _phaseTimer?.cancel();
    _phaseTimer = null;
    _stopLiveRefresh();
    for (final node in _taskRowFocusNodes.values) {
      node.dispose();
    }
    _taskRowFocusNodes.clear();
    super.dispose();
  }

  // ---------------------------------------------------------------------
  // scoping + joins
  // ---------------------------------------------------------------------

  /// Display list for the pane: the session-scoped fetch (authoritative:
  /// every row the server linked to this session) unioned with the provider
  /// rows that carry the session link, deduped by task id. Empty when no
  /// session is active. A task linked to another session never appears.
  ///
  /// [includeLineage] false (the default, and the OFF state of the toggle):
  /// session-scoped rows are filtered to the CURRENT session link
  /// ([Task.isLinkedToSession] on the session id + conversation id), so an
  /// ancestor row left over from a lineage-inclusive fetch disappears on the
  /// OFF frame itself instead of waiting for the refetch to answer (FQ-1,
  /// #494). True: the session-scoped rows are unioned unfiltered so lineage
  /// rows linked to ancestor sessions stay visible.
  static List<Task> _displayTasks(
    List<Task> providerTasks,
    List<Task>? sessionTasks,
    Session? session, {
    bool includeLineage = false,
  }) {
    final sessionId = session?.id;
    if (session == null || sessionId == null || sessionId.isEmpty) {
      return const [];
    }
    final conversationId = session.conversationId ?? '';
    final byId = <String, Task>{};
    for (final t in sessionTasks ?? const <Task>[]) {
      if (includeLineage ||
          t.isLinkedToSession(sessionId, conversationId: conversationId)) {
        byId.putIfAbsent(t.id, () => t);
      }
    }
    for (final t in providerTasks) {
      if (t.isLinkedToSession(sessionId, conversationId: conversationId)) {
        byId.putIfAbsent(t.id, () => t);
      }
    }
    return byId.values.toList(growable: false);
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
}

// ===========================================================================
// LEVEL 1 — tree pane: plan > task > steps (glyphs, chips, dense rows)
// ===========================================================================

class _TreePane extends ConsumerStatefulWidget {
  const _TreePane({
    super.key,
    required this.tasks,
    required this.plans,
    required this.stepsByTask,
    required this.selectedTaskId,
    required this.rowFocusNodes,
    required this.onOpenTask,
  });

  final List<Task> tasks;
  final List<Plan> plans;

  /// Steps already fetched (shared with the drawer's steps cache); feeds the
  /// phase sub-groups and live step durations. Empty while loading -> plain
  /// plan > task tree.
  final Map<String, List<TaskStepDetail>> stepsByTask;
  final String? selectedTaskId;

  /// Stable per-task focus nodes owned by the drawer state (UX-5).
  final Map<String, FocusNode> rowFocusNodes;
  final ValueChanged<Task> onOpenTask;

  @override
  ConsumerState<_TreePane> createState() => _TreePaneState();
}

class _TreePaneState extends ConsumerState<_TreePane> {
  /// Chips carry the REAL state vocabulary (internal/task/task.go:18):
  /// pending | executing | awaiting_approval | blocked | completed |
  /// failed. 'failed' groups the failed/rejected/cancelled terminals;
  /// 'executing' the executing/testing runners; 'blocked' blocked tasks.
  String _filter = 'all';

  static const _chips = <String, List<String>>{
    'pending': ['pending', 'planning'],
    'executing': ['executing', 'testing'],
    'awaiting_approval': ['awaiting_approval'],
    'blocked': ['blocked'],
    'completed': ['completed'],
    'failed': ['failed', 'rejected', 'cancelled'],
  };

  static const _chipOrder = [
    'all',
    'pending',
    'executing',
    'awaiting_approval',
    'blocked',
    'completed',
    'failed',
  ];

  bool _matches(Task t) {
    if (_filter == 'all') return true;
    return _chips[_filter]!.contains(t.status.toLowerCase());
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final planGroups = _groupPlans(widget.plans);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // state filter chips (mockup: #filters)
        Wrap(
          key: const ValueKey('drawer-tasks-filter'),
          spacing: 4,
          runSpacing: 4,
          children: [
            for (final chip in _chipOrder)
              _FilterChip(
                label: chip,
                active: _filter == chip,
                onTap: () => setState(() => _filter = chip),
              ),
          ],
        ),
        const SizedBox(height: 8),
        if (planGroups.isEmpty)
          Text(
            'no plan-bound tasks',
            key: const ValueKey('drawer-tasks-empty'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          )
        else
          for (final group in planGroups)
            _PlanGroup(
              heading: group.heading,
              planState: group.state,
              tasks: group.tasks.where(_matches).toList(growable: false),
              // Done/total and the phase level come from the unfiltered
              // group so a state filter never skews or collapses them.
              allTasks: group.tasks,
              stepsByTask: widget.stepsByTask,
              selectedTaskId: widget.selectedTaskId,
              rowFocusNodes: widget.rowFocusNodes,
              onOpenTask: widget.onOpenTask,
            ),
      ],
    );
  }

  /// plan-grouped per the goal_id > plan join (mockup: goal heads → plan
  /// blocks → task rows), extended by IC2: a task's own plan_id/plan_name
  /// (GET /api/v1/tasks join fields) also groups it when no planProvider row
  /// joined it, and plan_name wins over the plan row title at render time.
  /// Tasks whose goal matches no plan land in a trailing 'ungrouped' block so
  /// no task silently disappears.
  List<_PlanGroupData> _groupPlans(List<Plan> plans) {
    final groups = <_PlanGroupData>[];
    final claimed = <String>{};
    for (final plan in plans) {
      final planTasks = widget.tasks
          .where((t) {
            final goal = t.goalId;
            final planId = t.planId;
            return (goal != null && goal == plan.goalId) ||
                (planId != null && planId.isNotEmpty && planId == plan.id) ||
                plan.taskID == t.id;
          })
          .where((t) => !claimed.contains(t.id))
          .toList();
      for (final t in planTasks) {
        claimed.add(t.id);
      }
      if (planTasks.isNotEmpty) {
        groups.add(
          _PlanGroupData(
            plan: plan,
            planName: _firstPlanName(planTasks),
            tasks: planTasks,
          ),
        );
      }
    }
    // Tasks carrying an IC2 plan_id with no loaded Plan row: group by
    // plan_id so the denormalized plan_name still heads the group.
    final byPlanId = <String, List<Task>>{};
    final planIdOrder = <String>[];
    final rest = <Task>[];
    for (final t in widget.tasks) {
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
      groups.add(
        _PlanGroupData(planId: planId, planName: _firstPlanName(ts), tasks: ts),
      );
    }
    if (rest.isNotEmpty) {
      groups.add(_PlanGroupData(plan: null, tasks: rest));
    }
    return groups;
  }

  static String? _firstPlanName(List<Task> tasks) {
    for (final t in tasks) {
      final name = t.planName;
      if (name != null && name.isNotEmpty) return name;
    }
    return null;
  }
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

  /// Head label precedence (T2): plan_name > plan.title > plan.goal_id >
  /// plan_id > plan.id > 'ungrouped'. Lowercased like the existing titles.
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
}

/// Plan head + task rows (mockup: .goal-head / .plan-head / .task-row),
/// with optional phase sub-groups (T2): rendered only when the plan's tasks'
/// steps carry more than one distinct phase.
class _PlanGroup extends StatelessWidget {
  const _PlanGroup({
    required this.heading,
    required this.planState,
    required this.tasks,
    required this.allTasks,
    required this.stepsByTask,
    required this.selectedTaskId,
    required this.rowFocusNodes,
    required this.onOpenTask,
  });

  final String heading;
  final String planState;

  /// Filtered task rows to render under this plan head.
  final List<Task> tasks;

  /// Unfiltered plan group: done/total and the phase level are computed from
  /// this list so a state filter can never skew the count or collapse the
  /// phase heads (FQ-9).
  final List<Task> allTasks;
  final Map<String, List<TaskStepDetail>> stepsByTask;
  final String? selectedTaskId;
  final Map<String, FocusNode> rowFocusNodes;
  final ValueChanged<Task> onOpenTask;

  /// The distinct non-empty phases in a task's steps, in step order
  /// (deduped case-insensitively, keeping the first raw label).
  static List<String> _phasesForTask(List<TaskStepDetail>? steps) {
    final out = <String>[];
    if (steps == null) return out;
    final seen = <String>{};
    final ordered = _sortSteps(steps);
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
    final done = allTasks
        .where((t) => t.status.toLowerCase() == 'completed')
        .length;
    final total = allTasks.length;

    // Phase sub-groups: collect each task's phases from the (best-effort,
    // cached) steps; a phase level appears only when >1 distinct phase
    // across this plan group's full task list. Keys are normalized
    // case-insensitively; the first raw label displays (UX-3).
    final phasesByTask = <String, List<String>>{};
    final phaseOrder = <String>[];
    final phaseLabels = <String, String>{};
    for (final task in allTasks) {
      final taskKeys = <String>[];
      for (final raw in _phasesForTask(stepsByTask[task.id])) {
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
      padding: const EdgeInsets.only(bottom: 10),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // plan head: title + state chip + done count (dense, one line)
          Row(
            children: [
              Icon(Icons.chevron_right, size: 12, color: palette.textMuted),
              const SizedBox(width: 2),
              Expanded(
                child: Text(
                  heading,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
              if (planState.isNotEmpty) ...[
                const SizedBox(width: 4),
                _StateChip(state: planState),
              ],
              const SizedBox(width: 6),
              Text(
                '$done/$total done',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 11,
                  fontFamily: 'monospace',
                ),
              ),
            ],
          ),
          const SizedBox(height: 2),
          // task rows (dense; indent under the plan head)
          if (tasks.isEmpty)
            Padding(
              padding: const EdgeInsets.only(left: 18, top: 2),
              child: Text(
                'none in this filter',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 11,
                ),
              ),
            )
          else if (!showPhases)
            for (final task in tasks) _taskRow(task)
          else ...{
            // phase heads from the full group; nested rows respect the
            // state filter, but a filter never removes a phase head. UX-4:
            // each task renders ONCE, under the first phase it touches
            // (phasesByTask is in step-sequence order), so a multi-phase
            // task never duplicates its button/tab stop/semantics node.
            for (final phaseKey in phaseOrder)
              Column(
                key: ValueKey('drawer-phase-group-$phaseKey'),
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  _PhaseHead(phase: phaseLabels[phaseKey]!),
                  for (final task in tasks)
                    if ((phasesByTask[task.id]?.firstOrNull) == phaseKey)
                      _taskRow(task, nested: true),
                ],
              ),
            // tasks with no phase on their steps stay visible at plan level.
            for (final task in tasks)
              if (!phasedTaskIds.contains(task.id)) _taskRow(task),
          },
        ],
      ),
    );
  }

  static List<TaskStepDetail> _sortSteps(List<TaskStepDetail> steps) {
    final copy = List<TaskStepDetail>.of(steps);
    copy.sort((a, b) => a.sequence.compareTo(b.sequence));
    return copy;
  }

  Widget _taskRow(Task task, {bool nested = false}) {
    // UX-5: the row key is the stable task id regardless of phase nesting
    // (the phase wrapper Column carries the phase key instead), so the
    // phase insert never swaps the row's identity.
    return _TaskRow(
      key: ValueKey('drawer-task-row-${task.id}'),
      task: task,
      nested: nested,
      selected: task.id == selectedTaskId,
      focusNode: rowFocusNodes.putIfAbsent(
        task.id,
        () => FocusNode(debugLabel: 'drawer-task-row-${task.id}'),
      ),
      onTap: () => onOpenTask(task),
    );
  }
}

/// Phase sub-group head (T2): lowercase phase label, indented under the plan
/// head and above its nested task rows.
class _PhaseHead extends StatelessWidget {
  const _PhaseHead({required this.phase});

  final String phase;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Semantics(
      header: true,
      child: Padding(
        padding: const EdgeInsets.only(left: 20, top: 2, bottom: 2),
        child: Row(
          key: ValueKey('drawer-phase-head-${_phaseKey(phase)}'),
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

/// One dense task row: status glyph + id + name + jobs meta (mockup
/// .task-row: glyph, tid, tname, tmeta).
class _TaskRow extends StatelessWidget {
  const _TaskRow({
    super.key,
    required this.task,
    required this.selected,
    required this.onTap,
    this.focusNode,
    this.nested = false,
  });

  final Task task;
  final bool selected;
  final VoidCallback onTap;
  final FocusNode? focusNode;

  /// True when the row is nested under a phase sub-group head.
  final bool nested;

  /// Row semantics label (UX-15): includes the state word so a screen reader
  /// hears "task fix the build, executing", not just the title.
  static String _taskSemanticsLabel(Task task) {
    final title = task.title;
    final status = task.status.trim().toLowerCase();
    if (status.isEmpty) return 'task $title';
    return 'task $title, $status';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Semantics(
      button: true,
      label: _taskSemanticsLabel(task),
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          focusNode: focusNode,
          borderRadius: BorderRadius.circular(4),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 3),
            margin: EdgeInsets.only(left: nested ? 30 : 14),
            decoration: BoxDecoration(
              color: selected ? palette.surfaceAlt : null,
              border: Border.all(
                color: selected ? palette.primary : palette.border,
              ),
              borderRadius: BorderRadius.circular(4),
            ),
            child: Row(
              children: [
                _StatusGlyph(state: task.status),
                const SizedBox(width: 4),
                _StateChip(state: task.status),
                const SizedBox(width: 4),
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
                if ((task.totalJobs ?? 0) > 0) ...[
                  const SizedBox(width: 6),
                  Text(
                    '${task.completedJobs ?? 0}/${task.totalJobs}',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: (task.failedJobs ?? 0) > 0
                          ? palette.error
                          : palette.textMuted,
                      fontSize: 11,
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

// ---------------------------------------------------------------------------
// glyphs + chips (mockup: GLYPH map; palette roles only — no new hex)
// ---------------------------------------------------------------------------

/// Status glyph per the mockup map: checkbox (done) / spinner (running) /
/// lock (awaiting approval) / red-x (failed family) / blocked-slash /
/// dashed circle (pending family).
class _StatusGlyph extends StatelessWidget {
  const _StatusGlyph({required this.state});

  final String state;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final s = state.toLowerCase();
    final Widget icon;
    final Color color;
    if (s == 'completed' || s == 'approved') {
      color = palette.secondary;
      icon = Icon(
        Icons.check_box_outlined,
        size: 13,
        color: color,
        semanticLabel: s,
      );
    } else if (s == 'executing' ||
        s == 'testing' ||
        s == 'running' ||
        s == 'scheduled') {
      // Static glyph (not an indeterminate spinner): the drawer renders many
      // task rows at once and a perpetual animation keeps every
      // pumpAndSettle-based widget test (and the compositor) busy.
      color = palette.warning;
      icon = Icon(Icons.autorenew, size: 13, color: color, semanticLabel: s);
    } else if (s == 'awaiting_approval' || s == 'reviewing') {
      color = palette.primary;
      icon = Icon(Icons.lock_outline, size: 12, color: color, semanticLabel: s);
    } else if (s == 'failed' || s == 'rejected' || s == 'cancelled') {
      color = palette.error;
      icon = Icon(Icons.close, size: 13, color: color, semanticLabel: s);
    } else if (s == 'blocked' || s == 'needs_info') {
      color = palette.error;
      icon = Icon(
        Icons.do_not_disturb_on_outlined,
        size: 13,
        color: color,
        semanticLabel: s,
      );
    } else {
      // pending | ready | planning | draft | queued | legacy
      color = palette.textMuted;
      icon = Icon(
        Icons.radio_button_unchecked,
        size: 11,
        color: color,
        semanticLabel: s,
      );
    }
    return SizedBox(width: 14, height: 14, child: Center(child: icon));
  }
}

/// Real-state chip (task states render verbatim; the inspector header uses
/// the same). Colors map to the palette roles, never new hex.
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
          fontSize: 11,
        ),
      ),
    );
  }
}

/// Filter chip (mockup: .chip / .chip.active — primary-bordered when
/// active, muted otherwise).
class _FilterChip extends StatelessWidget {
  const _FilterChip({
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
            padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
            decoration: BoxDecoration(
              color: active ? palette.primary.withValues(alpha: 0.08) : null,
              border: Border.all(
                color: active ? palette.primary : palette.border,
              ),
              borderRadius: BorderRadius.circular(10),
            ),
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
    );
  }
}

// ===========================================================================
// LEVEL 2 — task inspector: header + full step list (drawer-embedded, NOT
// a modal; breadcrumb back replaces the pane content)
// ===========================================================================

class _TaskInspectorPane extends StatelessWidget {
  const _TaskInspectorPane({
    super.key,
    required this.task,
    required this.plan,
    required this.steps,
    required this.stepsLoading,
    required this.stepsError,
    required this.onBack,
    required this.onOpenStep,
    required this.onRetrySteps,
  });

  final Task task;
  final Plan? plan;
  final List<TaskStepDetail>? steps;
  final bool stepsLoading;
  final String? stepsError;
  final VoidCallback onBack;
  final ValueChanged<TaskStepDetail> onOpenStep;
  final VoidCallback onRetrySteps;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // breadcrumb back (drawer idiom: replace content, no modal)
        Semantics(
          button: true,
          label: 'back to tasks tree',
          child: Material(
            type: MaterialType.transparency,
            child: InkWell(
              onTap: onBack,
              borderRadius: BorderRadius.circular(4),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 2),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.chevron_left, size: 14, color: palette.primary),
                    const SizedBox(width: 2),
                    Text(
                      'tasks',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.primary,
                        fontSize: 11,
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
        const SizedBox(height: 6),
        // header: name + state chip
        Row(
          children: [
            _StatusGlyph(state: task.status),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                task.title.isEmpty ? task.id : task.title.toLowerCase(),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 12,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            _StateChip(state: task.status),
          ],
        ),
        const SizedBox(height: 6),
        // kv grid: plan / agent / progress / tokens / age
        _KV(
          rows: [
            ('plan', _planLabel(task, plan)),
            ('agent', task.agentId ?? '-'),
            (
              'progress',
              '${task.completedJobs ?? 0}/${task.totalJobs ?? 0} jobs'
                  ' · ${task.failedJobs ?? 0} failed',
            ),
            ('tokens', _formatTokens(task.tokenUsage ?? 0)),
            ('age', _age(task.createdAt)),
          ],
        ),
        const SizedBox(height: 10),
        Text(
          'steps',
          style: CyberpunkTypography.label.copyWith(
            color: palette.primary,
            fontSize: 11,
            letterSpacing: 0.8,
          ),
        ),
        const SizedBox(height: 4),
        if (stepsLoading)
          const LoadingNote('loading steps')
        else if (stepsError != null)
          Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              ErrorText(
                key: const ValueKey('drawer-tasks-steps-error'),
                message: stepsError!,
              ),
              TextButton(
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
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          )
        else
          for (final step in steps!)
            _InspectorStepRow(
              key: ValueKey('drawer-step-row-${step.id}'),
              step: step,
              onTap: () => onOpenStep(step),
            ),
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

  static String _formatTokens(int n) {
    if (n <= 0) return '-';
    if (n >= 1000) return '${(n / 1000).toStringAsFixed(1)}k';
    return '$n';
  }

  /// Compact age: `4d` / `3h` / `12m` since creation.
  static String _age(DateTime? createdAt) {
    if (createdAt == null) return '-';
    final d = DateTime.now().toUtc().difference(createdAt.toUtc());
    if (d.inDays >= 1) return '${d.inDays}d';
    if (d.inHours >= 1) return '${d.inHours}h';
    return '${d.inMinutes}m';
  }
}

/// Inspector step row: sequence, glyph, description, agent, verdict chip.
class _InspectorStepRow extends StatelessWidget {
  const _InspectorStepRow({super.key, required this.step, required this.onTap});

  final TaskStepDetail step;
  final VoidCallback onTap;

  /// Step row semantics label (UX-15): includes the state word so a screen
  /// reader hears "step 3 run tests, running".
  static String _stepSemanticsLabel(TaskStepDetail step) {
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
      label: _stepSemanticsLabel(step),
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(4),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 3),
            child: Row(
              children: [
                SizedBox(
                  width: 26,
                  child: Text(
                    '#${step.sequence.toString().padLeft(2, '0')}',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
                _StatusGlyph(state: step.status),
                const SizedBox(width: 6),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        step.description.toLowerCase(),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textPrimary,
                          fontSize: 11,
                        ),
                      ),
                      if (_stepProvenance(step).isNotEmpty)
                        Text(
                          _stepProvenance(step),
                          key: ValueKey('drawer-step-provenance-${step.id}'),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: palette.textMuted,
                            fontSize: 11,
                            fontFamily: 'monospace',
                          ),
                        ),
                    ],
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
                        fontSize: 11,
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
                _StepDurationText(
                  key: ValueKey('drawer-step-duration-${step.id}'),
                  step: step,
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
    );
  }

  /// Compact step provenance (session-fidelity C-E2/C-E4): the step's
  /// owning session id and conversation id, when present on the wire.
  static String _stepProvenance(TaskStepDetail step) {
    final parts = <String>[
      if ((step.sessionId ?? '').isNotEmpty) 'session ${step.sessionId}',
      if ((step.conversationId ?? '').isNotEmpty)
        'conversation ${step.conversationId}',
    ];
    return parts.join(' · ');
  }
}

/// Duration text for a step row (T3, IC3): terminal = completed_at -
/// started_at (legacy fallback created_at); running with started_at = now -
/// started_at, ticking on a 1s timer ONLY while the widget is mounted and
/// visible (the drawer unmounts the pane when hidden; dispose cancels the
/// timer, and TickerMode disables it when the subtree is off-screen).
/// Pending / timestamp-less steps render '-'.
class _StepDurationText extends StatefulWidget {
  const _StepDurationText({super.key, required this.step, required this.style});

  final TaskStepDetail step;
  final TextStyle style;

  @override
  State<_StepDurationText> createState() => _StepDurationTextState();
}

class _StepDurationTextState extends State<_StepDurationText> {
  Timer? _ticker;

  bool get _live =>
      widget.step.completedAt == null &&
      widget.step.isRunning &&
      widget.step.startedAt != null;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncTicker();
  }

  @override
  void didUpdateWidget(covariant _StepDurationText oldWidget) {
    super.didUpdateWidget(oldWidget);
    _syncTicker();
  }

  void _syncTicker() {
    final visible = TickerMode.valuesOf(context).enabled;
    if (visible && _live) {
      _ticker ??= Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() {});
      });
    } else {
      _ticker?.cancel();
      _ticker = null;
    }
  }

  @override
  void dispose() {
    _ticker?.cancel();
    _ticker = null;
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final step = widget.step;
    final d = _live ? step.liveDurationAt(DateTime.now()) : step.duration;
    return Text(d == null ? '-' : _fmtStepDuration(d), style: widget.style);
  }
}

/// Compact step duration: `2h5m` / `26m` / `45s`.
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

/// User-facing error text for fetch failures: keeps the daemon message and
/// HTTP status but strips exception wrapper classes (`SdkApiException:`,
/// `Exception:`, dio's multi-line detail) so banners never leak raw wrappers.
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

/// Case-insensitive phase identity used for grouping and widget keys (UX-3):
/// phases differing only by case collapse into one group while the first raw
/// label is kept for display.
String _phaseKey(String phase) => phase.trim().toLowerCase();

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
          fontSize: 11,
        ),
      ),
    );
  }
}

// ===========================================================================
// LEVEL 3 — step detail: evidence table, review verdict + reason, claims,
// token usage, per-step tool-call timeline (IC1 route)
// ===========================================================================

class _StepDetailPane extends ConsumerStatefulWidget {
  const _StepDetailPane({super.key, required this.step, required this.onBack});

  final TaskStepDetail step;
  final VoidCallback onBack;

  @override
  ConsumerState<_StepDetailPane> createState() => _StepDetailPaneState();
}

class _StepDetailPaneState extends ConsumerState<_StepDetailPane> {
  // Per-step tool-call timeline (IC1): GET /api/v1/tasks/steps/{step_id}/
  // tool-calls. C-3 guard: generation token + mounted check, mirroring the
  // steps fetch and sessions_detail.dart's trace fetch.
  List<StepToolCall>? _toolRows;
  bool _toolsLoading = false;
  String? _toolsError;
  int _toolsGeneration = 0;

  /// 1s ticker for the live step duration (T3), armed only while the step is
  /// running with a started_at and the pane is visible. The drawer unmounts
  /// the pane when hidden; dispose cancels the timer.
  Timer? _durationTicker;
  bool _visible = true;

  bool get _liveDuration =>
      widget.step.completedAt == null &&
      widget.step.isRunning &&
      widget.step.startedAt != null;

  @override
  void initState() {
    super.initState();
    // Not a mount-time HTTP in the POL-05 sense: this pane only exists
    // after an explicit user tap (step click); the fetch is the pane's
    // purpose. Still generation-guarded against step switches.
    unawaited(_loadToolCalls());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _visible = TickerMode.valuesOf(context).enabled;
    _syncDurationTicker();
  }

  @override
  void didUpdateWidget(covariant _StepDetailPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.step.id != widget.step.id) {
      _toolsGeneration++;
      _toolRows = null;
      _toolsError = null;
      unawaited(_loadToolCalls());
    }
    _syncDurationTicker();
  }

  void _syncDurationTicker() {
    if (_visible && _liveDuration) {
      _durationTicker ??= Timer.periodic(const Duration(seconds: 1), (_) {
        if (mounted) setState(() {});
      });
    } else {
      _durationTicker?.cancel();
      _durationTicker = null;
    }
  }

  @override
  void dispose() {
    _toolsGeneration++;
    _durationTicker?.cancel();
    _durationTicker = null;
    super.dispose();
  }

  Future<void> _loadToolCalls() async {
    final stepId = widget.step.id;
    final gen = ++_toolsGeneration;
    _toolsLoading = true;
    _toolsError = null;
    if (mounted) setState(() {});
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

  String _durationLabel(TaskStepDetail step) {
    final d = _liveDuration
        ? step.liveDurationAt(DateTime.now())
        : step.duration;
    return d == null ? '-' : _fmtStepDuration(d);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final step = widget.step;
    final durationLabel = _durationLabel(step);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // breadcrumb back to the inspector
        Semantics(
          button: true,
          label: 'back to task inspector',
          child: Material(
            type: MaterialType.transparency,
            child: InkWell(
              onTap: widget.onBack,
              borderRadius: BorderRadius.circular(4),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 2),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.chevron_left, size: 14, color: palette.primary),
                    const SizedBox(width: 2),
                    Text(
                      'task',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.primary,
                        fontSize: 11,
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
        const SizedBox(height: 6),
        Row(
          children: [
            _StatusGlyph(state: step.status),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                'step ${step.sequence} - ${step.description.toLowerCase()}',
                semanticsLabel:
                    'step ${step.sequence} ${step.description.toLowerCase()}, '
                    '${step.status.toLowerCase()}',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 12,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 6),
        _KV(
          rows: [
            ('agent', step.agentId ?? '-'),
            ('state', step.status),
            ('tokens', '${step.tokenUsage}'),
            ('duration', durationLabel),
            ('session', step.sessionId ?? '-'),
            ('conversation', step.conversationId ?? '-'),
          ],
        ),
        // review verdict + reason
        if ((step.reviewVerdict ?? '').isNotEmpty) ...[
          const SizedBox(height: 10),
          Text(
            'review',
            style: CyberpunkTypography.label.copyWith(
              color: palette.primary,
              fontSize: 11,
              letterSpacing: 0.8,
            ),
          ),
          const SizedBox(height: 2),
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
        // claims
        if (step.claims.isNotEmpty) ...[
          const SizedBox(height: 10),
          Text(
            'claims',
            style: CyberpunkTypography.label.copyWith(
              color: palette.primary,
              fontSize: 11,
              letterSpacing: 0.8,
            ),
          ),
          const SizedBox(height: 2),
          for (final claim in step.claims)
            Padding(
              padding: const EdgeInsets.only(bottom: 2),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    '· ',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                  Expanded(
                    child: Text(
                      claim.toLowerCase(),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textPrimary,
                        fontSize: 11,
                      ),
                    ),
                  ),
                ],
              ),
            ),
        ],
        // evidence table
        const SizedBox(height: 10),
        Text(
          'evidence (${step.evidence.length})',
          style: CyberpunkTypography.label.copyWith(
            color: palette.primary,
            fontSize: 11,
            letterSpacing: 0.8,
          ),
        ),
        const SizedBox(height: 2),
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
        // per-step tool-call timeline (mockup L3). Data source: the IC1 route
        // GET /api/v1/tasks/steps/{step_id}/tool-calls (per-step ledger with
        // a session-messages fallback server-side). Fetch errors and empty
        // ledgers each render an explicit line — never invented rows, never
        // blank.
        const SizedBox(height: 10),
        Text(
          'tool calls',
          style: CyberpunkTypography.label.copyWith(
            color: palette.primary,
            fontSize: 11,
            letterSpacing: 0.8,
          ),
        ),
        const SizedBox(height: 2),
        _buildToolCalls(palette),
      ],
    );
  }

  Widget _buildToolCalls(palette) {
    if (_toolsLoading) {
      return const LoadingNote('loading tool calls');
    }
    if (_toolsError != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'tool calls unavailable: $_toolsError',
            key: const ValueKey('drawer-step-tool-calls-unavailable'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          ),
          TextButton(
            key: const ValueKey('drawer-step-tool-calls-retry'),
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
        key: const ValueKey('drawer-step-tool-calls-empty'),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }
    return Container(
      key: const ValueKey('drawer-step-tool-calls'),
      margin: const EdgeInsets.only(left: 5),
      padding: const EdgeInsets.only(left: 12),
      decoration: BoxDecoration(
        border: Border(left: BorderSide(color: palette.border, width: 2)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (var i = 0; i < calls.length; i++)
            _ToolCallRow(
              key: ValueKey('drawer-tool-call-row-$i'),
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
    // "not measured" (FQ-10): render the placeholder instead of a measured
    // 0b / 0ms when both are zero and there is no error.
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
                        fontSize: 11,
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
                      fontSize: 11,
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
  final FocusNode _valueFocusNode = FocusNode(
    debugLabel: 'drawer-evidence-value',
  );

  @override
  void dispose() {
    _valueFocusNode.dispose();
    super.dispose();
  }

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
              // type badge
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
                    fontSize: 11,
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
              // UX-11: truncated-value expand/collapse is an interactive
              // affordance: real button semantics + focusable InkWell with
              // the Enter/Space ActivateIntent keyboard path.
              Semantics(
                button: true,
                label:
                    '${_expanded ? 'collapse' : 'expand'} evidence value '
                    '${e.source} ${e.subject}',
                child: Material(
                  type: MaterialType.transparency,
                  child: InkWell(
                    key: ValueKey(
                      'drawer-evidence-toggle-${e.source}-${e.type}',
                    ),
                    focusNode: _valueFocusNode,
                    onTap: () => setState(() => _expanded = !_expanded),
                    borderRadius: BorderRadius.circular(3),
                    child: Text(shown, style: valueStyle),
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
                fontSize: 11,
                fontFamily: 'monospace',
              ),
            ),
        ],
      ),
    );
  }
}

/// label / value grid for the inspector header (mockup .kv), 52px label
/// column like the drawer's own _KeyValueGrid.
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
                  width: 52,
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
