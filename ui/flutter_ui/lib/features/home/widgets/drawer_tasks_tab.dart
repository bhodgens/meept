import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show Plan, Session, Task;
import '../../../models/task_step_detail.dart';
import '../../../providers/providers.dart';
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
///    the load) + [planProvider] (the plan/task join via plan.task_id).
///  * inspector + step detail: one bounded `tasks/{id}/steps` fetch per
///    opened task (C-3 generation guard — mirrors sessions_detail.dart's
///    trace fetch).
/// No new endpoints. No mount-time HTTP (POL-05): the pane is a pure
/// provider consumer at mount; the steps fetch fires only on a user tap.
///
/// Scope: the active session's project's tasks (parent-project match per
/// the owner's per-session-context ruling), falling back to session-scoped
/// (the provider's sessionId field) and finally to goal-joined tasks when
/// the project id cannot be resolved. All three scopes read the SAME
/// provider lists.
class DrawerTasksTabBody extends ConsumerStatefulWidget {
  const DrawerTasksTabBody({super.key});

  @override
  ConsumerState<DrawerTasksTabBody> createState() => _DrawerTasksTabBodyState();
}

class _DrawerTasksTabBodyState extends ConsumerState<DrawerTasksTabBody> {
  /// Drill-down stack: empty = tree pane; 'task:<id>' = task inspector;
  /// 'step:<taskId>:<seq>' = step evidence detail. Escape pops one level;
  /// a task click pushes level 2; a step click pushes level 3. NOT a
  /// modal — the pane content swaps in place (drawer idiom).
  final List<String> _nav = [];

  @override
  Widget build(BuildContext context) {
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
    // #350: project-first scoping needs the session list to map each task's
    // session to its project. Only watched when the active session actually
    // carries a project id, so legacy project-less sessions stay a pure
    // session-scope read (and never construct the session notifier).
    final hasProject = (session?.projectId ?? '').isNotEmpty;
    final knownSessions = hasProject
        ? ref.watch(sessionProvider).sessions
        : const <Session>[];
    final tasks = _scopedTasks(
      taskState.tasks,
      plans,
      session: session,
      sessions: knownSessions,
    );

    // Drill-down levels replace the pane content (breadcrumb back, not a
    // modal), matching the drawer idiom.
    for (final entry in _nav.reversed) {
      if (entry.startsWith('step:')) {
        final parts = entry.split(':');
        final seq = int.tryParse(parts.elementAtOrNull(2) ?? '') ?? -1;
        final step = _stepsFor(
          parts[1],
        )?.where((s) => s.sequence == seq).firstOrNull;
        if (step != null) {
          return _StepDetailPane(
            key: ValueKey('drawer-tasks-step-$seq'),
            taskId: parts[1],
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
          return _TaskInspectorPane(
            key: const ValueKey('drawer-tasks-inspector'),
            task: task,
            plan: _planForTask(plans, task),
            steps: _stepsFor(id),
            stepsLoading: _stepsLoading == id,
            stepsError: _stepsError,
            onBack: () => setState(() {
              if (_nav.isNotEmpty) _nav.removeLast();
            }),
            onOpenStep: (s) =>
                setState(() => _nav.add('step:${task.id}:${s.sequence}')),
            onRetrySteps: () => unawaited(_loadSteps(id)),
          );
        }
        continue;
      }
    }

    if (tasks.isEmpty) {
      return Text(
        sessionId == null || sessionId.isEmpty
            ? 'no active session'
            : 'no tasks on this session',
        key: const ValueKey('drawer-tasks-empty'),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }

    return _TreePane(
      key: const ValueKey('drawer-tasks-body'),
      tasks: tasks,
      plans: plans,
      selectedTaskId: _selectedTaskId,
      onOpenTask: (task) => setState(() {
        _nav.add('task:${task.id}');
        unawaited(_loadSteps(task.id));
      }),
    );
  }

  /// The id of the task inspector currently on top of the nav stack (null
  /// on the tree pane or when a step detail is on top).
  String? get _selectedTaskId {
    for (final entry in _nav.reversed) {
      if (entry.startsWith('step:')) return entry.split(':')[1];
      if (entry.startsWith('task:')) return entry.substring(5);
    }
    return null;
  }

  // ---------------------------------------------------------------------
  // steps fetch (bounded, C-3 guarded)
  // ---------------------------------------------------------------------

  final Map<String, List<TaskStepDetail>> _stepsCache = {};
  String? _stepsLoading;
  String? _stepsError;
  int _stepsGeneration = 0;

  List<TaskStepDetail>? _stepsFor(String taskId) => _stepsCache[taskId];

  /// One bounded steps fetch per task id: in-flight or cached returns
  /// immediately, so rebuilds never storm the RPC (same contract as
  /// tasks_detail.dart's hydration latch).
  ///
  /// C-3 guard: the task id is captured at await entry; after the await,
  /// both apply paths discard when the generation moved (another fetch
  /// superseded, or the pane was torn down — dispose bumps the
  /// generation) or the inspector no longer shows this task.
  Future<void> _loadSteps(String taskId) async {
    if (_stepsCache.containsKey(taskId) || _stepsLoading == taskId) return;
    final gen = ++_stepsGeneration;
    _stepsLoading = taskId;
    _stepsError = null;
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getTaskSteps(taskId);
      final steps = [for (final s in raw) TaskStepDetail.fromJson(s)]
        ..sort((a, b) => a.sequence.compareTo(b.sequence));
      if (!mounted || gen != _stepsGeneration) return;
      setState(() {
        _stepsLoading = null;
        _stepsCache[taskId] = steps;
      });
    } catch (e) {
      if (!mounted || gen != _stepsGeneration) return;
      setState(() {
        _stepsLoading = null;
        _stepsError = 'steps unavailable: $e';
      });
    }
  }

  @override
  void dispose() {
    // In-flight continuation must not apply after teardown (C-3).
    _stepsGeneration++;
    super.dispose();
  }

  // ---------------------------------------------------------------------
  // scoping + joins
  // ---------------------------------------------------------------------

  /// Project-first scoping (owner ruling: tasks are per-session context).
  ///  1. tasks whose session's project == the active session's project
  ///     (task.session_id joined through the session list to project_id;
  ///     the active session itself is always part of the mapping)
  ///  2. else tasks bound to the active session (provider sessionId)
  ///  3. else tasks joinable to a plan via goal_id (legacy rows carry no
  ///     session marker but still own a goal)
  /// Never widens beyond those three; always returns the FIRST non-empty
  /// scope so the pane cannot show unrelated projects' work.
  static List<Task> _scopedTasks(
    List<Task> all,
    List<Plan> plans, {
    required Session? session,
    required List<Session> sessions,
  }) {
    final sessionId = session?.id;
    if (sessionId == null || sessionId.isEmpty) return const [];

    // 1. Project scope: any task whose session belongs to the active
    // session's project (the doc'd project-first join; #350).
    final projectId = session?.projectId ?? '';
    if (projectId.isNotEmpty) {
      final projectSessionIds = <String>{
        sessionId,
        for (final s in sessions)
          if ((s.projectId ?? '') == projectId) s.id,
      };
      final projectTasks = all
          .where(
            (t) =>
                t.sessionId != null && projectSessionIds.contains(t.sessionId),
          )
          .toList();
      if (projectTasks.isNotEmpty) return projectTasks;
    }

    // 2. Session scope.
    final sessionTasks = all.where((t) => t.sessionId == sessionId).toList();
    if (sessionTasks.isNotEmpty) return sessionTasks;

    // 3. Goal-joined tasks (plans whose source session is the active session).
    final sessionGoals = plans
        .where((p) => p.sourceSession == sessionId)
        .map((p) => p.goalId)
        .whereType<String>()
        .where((g) => g.isNotEmpty)
        .toSet();
    if (sessionGoals.isNotEmpty) {
      final goalTasks = all
          .where((t) => t.goalId != null && sessionGoals.contains(t.goalId))
          .toList();
      if (goalTasks.isNotEmpty) return goalTasks;
    }
    return const [];
  }

  static Plan? _planForTask(List<Plan> plans, Task task) {
    for (final p in plans) {
      if (p.taskID == task.id) return p;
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
    required this.selectedTaskId,
    required this.onOpenTask,
  });

  final List<Task> tasks;
  final List<Plan> plans;
  final String? selectedTaskId;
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
              plan: group.plan,
              tasks: group.tasks.where(_matches).toList(growable: false),
              totalTaskCount: group.tasks.length,
              selectedTaskId: widget.selectedTaskId,
              onOpenTask: widget.onOpenTask,
            ),
      ],
    );
  }

  /// plan-grouped per the goal_id > plan join (mockup: goal heads → plan
  /// blocks → task rows). Tasks whose goal matches no plan land in a
  /// trailing 'ungrouped' block so no task silently disappears.
  List<_PlanGroupData> _groupPlans(List<Plan> plans) {
    final groups = <_PlanGroupData>[];
    final claimed = <String>{};
    for (final plan in plans) {
      final planTasks = widget.tasks
          .where((t) {
            final goal = t.goalId;
            return (goal != null && goal == plan.goalId) || plan.taskID == t.id;
          })
          .where((t) => !claimed.contains(t.id))
          .toList();
      for (final t in planTasks) {
        claimed.add(t.id);
      }
      if (planTasks.isNotEmpty) {
        groups.add(_PlanGroupData(plan: plan, tasks: planTasks));
      }
    }
    final rest = widget.tasks
        .where((t) => !claimed.contains(t.id))
        .toList(growable: false);
    if (rest.isNotEmpty) {
      groups.add(_PlanGroupData(plan: null, tasks: rest));
    }
    return groups;
  }
}

class _PlanGroupData {
  const _PlanGroupData({required this.plan, required this.tasks});

  /// Null for the trailing ungrouped block.
  final Plan? plan;
  final List<Task> tasks;
}

/// Goal/plan head + task rows (mockup: .goal-head / .plan-head / .task-row).
class _PlanGroup extends StatelessWidget {
  const _PlanGroup({
    required this.plan,
    required this.tasks,
    required this.totalTaskCount,
    required this.selectedTaskId,
    required this.onOpenTask,
  });

  final Plan? plan;
  final List<Task> tasks;
  final int totalTaskCount;
  final String? selectedTaskId;
  final ValueChanged<Task> onOpenTask;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final done = tasks
        .where((t) => t.status.toLowerCase() == 'completed')
        .length;
    final heading = plan == null
        ? 'ungrouped'
        : (plan!.title.isEmpty ? plan!.id : plan!.title.toLowerCase());
    final planState = plan?.state ?? '';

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
                '$done/$totalTaskCount done',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 10,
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
                  fontSize: 10,
                ),
              ),
            )
          else
            for (final task in tasks)
              _TaskRow(
                key: ValueKey('drawer-task-row-${task.id}'),
                task: task,
                selected: task.id == selectedTaskId,
                onTap: () => onOpenTask(task),
              ),
        ],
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
  });

  final Task task;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Semantics(
      button: true,
      label: 'task ${task.title}',
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(4),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 3),
            margin: const EdgeInsets.only(left: 14),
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
      icon = Icon(Icons.check_box_outlined, size: 13, color: color);
    } else if (s == 'executing' ||
        s == 'testing' ||
        s == 'running' ||
        s == 'scheduled') {
      color = palette.warning;
      icon = SizedBox(
        width: 11,
        height: 11,
        child: CircularProgressIndicator(strokeWidth: 1.6, color: color),
      );
    } else if (s == 'awaiting_approval' || s == 'reviewing') {
      color = palette.primary;
      icon = Icon(Icons.lock_outline, size: 12, color: color);
    } else if (s == 'failed' || s == 'rejected' || s == 'cancelled') {
      color = palette.error;
      icon = Icon(Icons.close, size: 13, color: color);
    } else if (s == 'blocked' || s == 'needs_info') {
      color = palette.error;
      icon = Icon(Icons.do_not_disturb_on_outlined, size: 13, color: color);
    } else {
      // pending | ready | planning | draft | queued | legacy
      color = palette.textMuted;
      icon = Icon(Icons.radio_button_unchecked, size: 11, color: color);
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
          fontSize: 10,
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
                fontSize: 10,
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
            (
              'plan',
              plan == null
                  ? '-'
                  : (plan!.title.isEmpty
                        ? plan!.id
                        : plan!.title.toLowerCase()),
            ),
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
            fontSize: 10,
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
              key: ValueKey('drawer-step-row-${step.sequence}'),
              step: step,
              onTap: () => onOpenStep(step),
            ),
      ],
    );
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

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final verdict = step.reviewVerdict;
    return Semantics(
      button: true,
      label: 'step ${step.sequence} ${step.description}',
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
                      fontSize: 10,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
                _StatusGlyph(state: step.status),
                const SizedBox(width: 6),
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
                if (step.duration != null) ...[
                  const SizedBox(width: 6),
                  Text(
                    _fmtDuration(step.duration!),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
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

  static String _fmtDuration(Duration d) {
    if (d.inHours >= 1) return '${d.inHours}h${d.inMinutes % 60}m';
    if (d.inMinutes >= 1) return '${d.inMinutes}m';
    return '${d.inSeconds}s';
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

// ===========================================================================
// LEVEL 3 — step detail: evidence table, review verdict + reason, claims,
// token usage, tool-call timeline (linked_sessions → session transcript)
// ===========================================================================

class _StepDetailPane extends ConsumerStatefulWidget {
  const _StepDetailPane({
    super.key,
    required this.taskId,
    required this.step,
    required this.onBack,
  });

  /// The task the step belongs to; its linked_sessions feed the tool-call
  /// timeline. Never the first task in the provider list — that read picked
  /// an unrelated task's transcript.
  final String taskId;
  final TaskStepDetail step;
  final VoidCallback onBack;

  @override
  ConsumerState<_StepDetailPane> createState() => _StepDetailPaneState();
}

class _StepDetailPaneState extends ConsumerState<_StepDetailPane> {
  // Tool-call timeline (mockup section): reachable ONLY through the task's
  // linked_sessions → session transcript fetch
  // (GET /api/v1/sessions/{id}/messages?include_tool_calls=true — an
  // existing route). C-3 guard: generation token + captured session id,
  // mirroring sessions_detail.dart's trace fetch.
  List<Map<String, dynamic>>? _toolRows;
  bool _toolsLoading = false;
  String? _toolsError;
  int _toolsGeneration = 0;

  @override
  void initState() {
    super.initState();
    // Not a mount-time HTTP in the POL-05 sense: this pane only exists
    // after an explicit user tap (step click); the fetch is the pane's
    // purpose. Still generation-guarded against step switches.
    unawaited(_loadToolCalls());
  }

  @override
  void dispose() {
    _toolsGeneration++;
    super.dispose();
  }

  Future<void> _loadToolCalls() async {
    final tasks = ref.read(taskProvider).tasks;
    final task = tasks.where((t) => t.id == widget.taskId).firstOrNull;
    final linked = task?.linkedSessions;
    if (linked == null || linked.isEmpty) {
      setState(() {
        _toolRows = const [];
      });
      return;
    }
    final sessionId = linked.first;
    final gen = ++_toolsGeneration;
    setState(() {
      _toolsLoading = true;
      _toolsError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final page = await client.getMessagesPage(
        sessionId,
        limit: 200,
        includeToolCalls: true,
      );
      final rows = <Map<String, dynamic>>[];
      for (final m in page.messages) {
        final calls = m['tool_calls'];
        if (calls is! List) continue;
        for (final c in calls) {
          if (c is Map) rows.add(Map<String, dynamic>.from(c));
        }
      }
      if (!mounted || gen != _toolsGeneration) return;
      setState(() {
        _toolsLoading = false;
        _toolRows = rows;
      });
    } catch (e) {
      if (!mounted || gen != _toolsGeneration) return;
      setState(() {
        _toolsLoading = false;
        _toolsError = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final step = widget.step;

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
            (
              'duration',
              step.duration == null ? '-' : _fmtDurationShort(step.duration!),
            ),
          ],
        ),
        // review verdict + reason
        if ((step.reviewVerdict ?? '').isNotEmpty) ...[
          const SizedBox(height: 10),
          Text(
            'review',
            style: CyberpunkTypography.label.copyWith(
              color: palette.primary,
              fontSize: 10,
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
              fontSize: 10,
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
            fontSize: 10,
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
        // tool-call timeline (mockup section). Data source: the task's
        // linked_sessions → session transcript (existing
        // /sessions/{id}/messages route, include_tool_calls). When the
        // task carries no linked session or the fetch fails, the section
        // says so explicitly — never invented rows.
        const SizedBox(height: 10),
        Text(
          'tool calls',
          style: CyberpunkTypography.label.copyWith(
            color: palette.primary,
            fontSize: 10,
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
      return Text(
        'loading tool calls…',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }
    if (_toolsError != null) {
      return Text(
        'unavailable: session transcript fetch failed ($_toolsError)',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }
    final rows = _toolRows;
    if (rows == null) {
      return Text(
        'unavailable: no linked session',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }
    if (rows.isEmpty) {
      return Text(
        'none recorded',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final row in rows)
          Padding(
            padding: const EdgeInsets.only(bottom: 2),
            child: Text(
              '${row['name'] ?? row['tool'] ?? '?'} · '
              '${(row['args_summary'] ?? row['args'] ?? '').toString()}',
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
    );
  }

  static String _fmtDurationShort(Duration d) {
    if (d.inHours >= 1) return '${d.inHours}h${d.inMinutes % 60}m';
    if (d.inMinutes >= 1) return '${d.inMinutes}m';
    return '${d.inSeconds}s';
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
                    fontSize: 9,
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
                    fontSize: 10,
                    fontFamily: 'monospace',
                  ),
                ),
              ),
            ],
          ),
          if (value.isNotEmpty)
            GestureDetector(
              onTap: long ? () => setState(() => _expanded = !_expanded) : null,
              child: Text(
                _expanded || !long ? value : '${value.substring(0, 45)}…',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 10,
                  fontFamily: 'monospace',
                ),
              ),
            ),
          if (e.timestamp.isNotEmpty)
            Text(
              e.timestamp,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 9,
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
                      fontSize: 10,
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
