import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../providers/providers.dart';
import '../../models/api_models.dart';
import '../../services/sdk_client.dart';
import 'tasks_tab.dart' show activeTaskProvider;

/// Task detail pane - displays task info with status controls.
///
/// 05-navigation T2: the detail hydrates its steps through the SDK
/// `getTask` seam (the daemon embeds `steps` on the task document). The
/// fetch is bounded: at most one attempt per selected task id, so
/// rebuilds never cause an RPC storm.
class TasksDetail extends ConsumerStatefulWidget {
  const TasksDetail({super.key});

  @override
  ConsumerState<TasksDetail> createState() => _TasksDetailState();
}

class _TasksDetailState extends ConsumerState<TasksDetail> {
  Task? _hydrated;
  String? _fetchedId;
  bool _fetchInFlight = false;

  // ERR-04 (2026-12-25): hydration errors used to be discarded
  // (`catch (_) {}`), so a failed getTask looked identical to a task with
  // no steps. The error is kept and rendered as an inline row with a
  // re-fetch affordance; a loading state covers the in-flight fetch.
  String? _hydrateError;

  void _hydrateFor(Task active) {
    // Bounded fetch: at most one attempt per selected id, and a SETTLED
    // failure counts as settled (bughunt 2026-12-27 E-1). Leaving the
    // latch open on the error path made every rebuild re-issue the
    // request (measured: 26 getTask calls in 25 frames) against the very
    // endpoint that was failing. Only the explicit retry affordance (or a
    // different active task) re-arms it.
    if (_fetchedId == active.id &&
        (_hydrated != null || _fetchInFlight || _hydrateError != null)) {
      return;
    }
    _fetchedId = active.id;
    _hydrated = null;
    _hydrateError = null;
    _fetchInFlight = true;
    final client = ref.read(sdkClientProvider);
    _hydrate(active, client);
  }

  /// Fetches the authoritative task document and its steps.
  ///
  /// GET /tasks/{id} carries no steps on the daemon wire (the Task struct has
  /// no Steps field); steps live on GET /tasks/{id}/steps. Older stubs and
  /// some daemons inline `steps` on the document, so prefer embedded steps
  /// when present and otherwise hydrate from the steps endpoint.
  Future<void> _hydrate(Task active, SdkApiClient client) async {
    try {
      final raw = await client.getTask(active.id);
      var parsed = Task.fromJson(raw);
      final embedded = parsed.steps;
      if (embedded == null || embedded.isEmpty) {
        final rawSteps = await client.getTaskSteps(active.id);
        final steps = rawSteps.map(TaskStep.fromJson).toList(growable: false);
        parsed = parsed.copyWith(steps: steps);
      }
      if (!mounted) return;
      setState(() {
        _fetchInFlight = false;
        _hydrated = parsed;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _fetchInFlight = false;
        _hydrateError = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final active = ref.watch(activeTaskProvider);
    if (active == null) {
      return const Center(child: SizedBox.shrink());
    }

    // Re-resolve task from the live provider so we always show fresh data
    final tasks = ref.watch(taskProvider).tasks;
    final listed = tasks.where((t) => t.id == active.id).firstOrNull;
    // Prefer the hydrated (steps-bearing) document over the list stub.
    final hydrated = _hydrated;
    final task = (hydrated != null && hydrated.id == active.id)
        ? hydrated
        : (listed ?? active);

    // Detail is reachable from BOTH seams: list tap and reply-chip
    // selection (activeTaskProvider). The authoritative document (and
    // its steps) always come through the getTask seam -- the list row
    // can be stale -- bounded to one fetch per selected id so rebuilds
    // never storm the RPC.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _hydrateFor(active);
    });

    return Container(
      padding: const EdgeInsets.all(24),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              _buildStatusIndicator(task.status),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  task.title.toLowerCase(),
                  style: CyberpunkTypography.headlineLarge.copyWith(
                    color: CyberpunkColors.orangePrimary,
                  ),
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
          ),
          const SizedBox(height: 16),
          // Status selector
          Row(
            children: [
              Text(
                'status',
                style: CyberpunkTypography.label.copyWith(
                  color: CyberpunkColors.orangePrimary,
                ),
              ),
              const SizedBox(width: 16),
              Expanded(child: _buildStatusDropdown(context, ref, task)),
            ],
          ),
          if (!_isTerminal(task.status)) ...[
            const SizedBox(height: 12),
            Row(
              children: [
                Text(
                  'cancel',
                  style: CyberpunkTypography.label.copyWith(
                    color: CyberpunkColors.redAlert,
                  ),
                ),
                const Spacer(),
                TextButton.icon(
                  onPressed: () => _showCancelConfirm(context, ref, task),
                  icon: const Icon(Icons.cancel, size: 16),
                  label: const Text(
                    'cancel task',
                    style: CyberpunkTypography.bodySmall,
                  ),
                  style: TextButton.styleFrom(
                    foregroundColor: CyberpunkColors.redAlert,
                  ),
                ),
              ],
            ),
          ],
          const SizedBox(height: 24),
          Text(
            'description',
            style: CyberpunkTypography.label.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
          const SizedBox(height: 8),
          Text(
            task.description.toLowerCase(),
            style: CyberpunkTypography.bodyMedium,
          ),
          const SizedBox(height: 24),
          // ERR-04 (2026-12-25): hydration is async — show it. A failed
          // getTask renders an inline error row with re-fetch instead of
          // silently looking like a task with no steps.
          if (_fetchInFlight && _fetchedId == active.id)
            const Padding(
              padding: EdgeInsets.only(bottom: 12),
              child: Row(
                children: [
                  SizedBox(
                    width: 14,
                    height: 14,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  SizedBox(width: 8),
                  Text(
                    'loading steps...',
                    style: CyberpunkTypography.bodySmall,
                  ),
                ],
              ),
            ),
          if (!_fetchInFlight &&
              _fetchedId == active.id &&
              _hydrateError != null)
            Padding(
              padding: const EdgeInsets.only(bottom: 12),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      'step hydration failed: $_hydrateError',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.redAlert,
                      ),
                      overflow: TextOverflow.ellipsis,
                      maxLines: 2,
                    ),
                  ),
                  TextButton.icon(
                    onPressed: () => setState(() {
                      // Reset the bounded-fetch latch so the next build
                      // re-runs _hydrateFor for the same id.
                      _fetchedId = null;
                    }),
                    icon: const Icon(Icons.refresh, size: 16),
                    label: const Text(
                      'retry',
                      style: CyberpunkTypography.bodySmall,
                    ),
                  ),
                ],
              ),
            ),
          // 05-navigation T2: hydrated steps render here (title/state/
          // result per gate tasks_detail_test).
          ..._buildSteps(task),
          const Spacer(),
        ],
      ),
    );
  }

  /// Step rows from the hydrated task document.
  List<Widget> _buildSteps(Task task) {
    final steps = task.steps;
    if (steps == null || steps.isEmpty) return const [];
    return [
      Text(
        'steps',
        style: CyberpunkTypography.label.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      const SizedBox(height: 8),
      Flexible(
        child: ListView(
          shrinkWrap: true,
          children: [
            for (final step in steps)
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    _buildStatusIndicator(step.status),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            step.description.toLowerCase(),
                            style: CyberpunkTypography.bodySmall.copyWith(
                              color: CyberpunkColors.greenSuccess,
                            ),
                          ),
                          if (step.output != null && step.output!.isNotEmpty)
                            Text(
                              step.output!.toLowerCase(),
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: CyberpunkColors.lightGray,
                              ),
                            ),
                        ],
                      ),
                    ),
                    Text(
                      step.status.toLowerCase(),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.lightGray,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ],
                ),
              ),
          ],
        ),
      ),
    ];
  }

  Widget _buildStatusDropdown(BuildContext context, WidgetRef ref, Task task) {
    final colors = _allStatusColors();
    final transitions = _validTransitions(task.status);
    final statusColor =
        colors[task.status.toLowerCase()] ?? CyberpunkColors.midGray;

    if (transitions.isEmpty) {
      // Terminal state — show static text instead of a dropdown
      return Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(
          color: statusColor.withValues(alpha: 0.2),
          borderRadius: BorderRadius.circular(3),
        ),
        child: Text(
          task.status.toLowerCase(),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: statusColor,
            fontFamily: 'SourceCodePro',
          ),
        ),
      );
    }

    return DropdownButton<String>(
      value: task.status.toLowerCase(),
      isDense: true,
      isExpanded: true,
      style: CyberpunkTypography.bodySmall.copyWith(
        color: CyberpunkColors.greenSuccess,
        fontFamily: 'SourceCodePro',
      ),
      dropdownColor: CyberpunkColors.darkGray,
      underline: const SizedBox(),
      iconEnabledColor:
          colors[task.status.toLowerCase()] ?? CyberpunkColors.midGray,
      items: [task.status.toLowerCase(), ..._validTransitions(task.status)].map(
        (status) {
          final color = colors[status.toLowerCase()] ?? CyberpunkColors.midGray;
          return DropdownMenuItem<String>(
            value: status.toLowerCase(),
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
              decoration: BoxDecoration(
                color: color.withValues(alpha: 0.2),
                borderRadius: BorderRadius.circular(3),
              ),
              child: Text(
                status.toLowerCase(),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: color,
                  fontFamily: 'SourceCodePro',
                ),
              ),
            ),
          );
        },
      ).toList(),
      onChanged: (value) async {
        if (value == null || value == task.status.toLowerCase()) return;
        final result = await ref
            .read(taskProvider.notifier)
            .updateTaskStatus(task.id, value);
        if (result == false && context.mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: const Text('failed to update task status'),
              backgroundColor: CyberpunkColors.redAlert,
            ),
          );
          // Refetch to restore correct state
          ref.read(taskProvider.notifier).loadTasks();
        }
      },
    );
  }

  /// Show a confirmation dialog before cancelling.
  void _showCancelConfirm(BuildContext context, WidgetRef ref, Task task) {
    showDialog(
      context: context,
      builder: (context) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: const Text(
          'cancel task',
          style: CyberpunkTypography.headlineMedium,
        ),
        content: Text(
          'are you sure you want to cancel "${task.title}"?',
          style: CyberpunkTypography.bodyMedium,
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('dismiss', style: CyberpunkTypography.bodyMedium),
          ),
          TextButton(
            onPressed: () async {
              final messenger = ScaffoldMessenger.of(context);
              Navigator.pop(context);
              final result = await ref
                  .read(taskProvider.notifier)
                  .cancelTask(task.id);
              if (result) {
                // The refreshed task list/provider should update automatically
                messenger.showSnackBar(
                  SnackBar(
                    content: const Text('task cancelled'),
                    backgroundColor: CyberpunkColors.orangePrimary,
                  ),
                );
              } else {
                messenger.showSnackBar(
                  SnackBar(
                    content: const Text('failed to cancel task'),
                    backgroundColor: CyberpunkColors.redAlert,
                  ),
                );
              }
            },
            style: TextButton.styleFrom(
              foregroundColor: CyberpunkColors.redAlert,
            ),
            child: const Text('cancel', style: CyberpunkTypography.bodyMedium),
          ),
        ],
      ),
    );
  }

  Widget _buildStatusIndicator(String status) {
    final color = _getStatusColor(status);
    return Container(
      width: 10,
      height: 10,
      decoration: BoxDecoration(color: color, shape: BoxShape.circle),
    );
  }

  Color _getStatusColor(String status) {
    switch (status.toLowerCase()) {
      case 'pending':
        return CyberpunkColors.yellowWarning;
      case 'in_progress':
      case 'running':
        return CyberpunkColors.blueInfo;
      case 'completed':
        return CyberpunkColors.greenSuccess;
      case 'failed':
        return CyberpunkColors.redAlert;
      default:
        return CyberpunkColors.midGray;
    }
  }

  /// Returns all status colors for use in dropdown
  Map<String, Color> _allStatusColors() {
    return {
      'pending': CyberpunkColors.yellowWarning,
      'in_progress': CyberpunkColors.blueInfo,
      'running': CyberpunkColors.blueInfo,
      'completed': CyberpunkColors.greenSuccess,
      'failed': CyberpunkColors.redAlert,
    };
  }

  /// True when [status] is TERMINAL (completed / failed): no further
  /// transition is possible, so the cancel affordance is hidden
  /// (`if (!_isTerminal(...))`). Named for what it returns — the previous
  /// `_canTransition` meant the opposite of its name (bughunt E-13).
  bool _isTerminal(String status) {
    final s = status.toLowerCase();
    return s == 'completed' || s == 'failed';
  }

  /// Valid next statuses based on current state.
  List<String> _validTransitions(String currentStatus) {
    final lower = currentStatus.toLowerCase();
    switch (lower) {
      case 'pending':
        return ['in_progress', 'completed', 'failed'];
      case 'in_progress':
      case 'running':
        return ['completed', 'failed'];
      case 'completed':
      case 'failed':
        return [];
      default:
        return ['in_progress', 'completed', 'failed'];
    }
  }
}
