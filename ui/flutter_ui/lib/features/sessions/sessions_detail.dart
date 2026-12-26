import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../models/api_models.dart';
import '../../providers/providers.dart';
import '../../providers/session_detail.dart';
import '../../widgets/loading.dart' show LoadingNote;

/// Session detail pane - displays in-depth session information with tasks and plans
class SessionsDetailPane extends ConsumerStatefulWidget {
  final Session session;

  /// Optional: when provided, the pane refreshes from [sessionDetailFamily].
  /// Falls back to [session] while loading or on error.
  final String? sessionId;

  const SessionsDetailPane({super.key, required this.session, this.sessionId});

  @override
  ConsumerState<SessionsDetailPane> createState() => _SessionsDetailPaneState();
}

class _SessionsDetailPaneState extends ConsumerState<SessionsDetailPane> {
  bool _loading = false;
  String? _error;

  // 09-cli-affordances task 6 GUI slice (D-2): the dispatch-trace panel,
  // lazily hydrated like the chat bubble's route popover - fetched once
  // per expand, never eagerly (the pane must not issue an RPC while the
  // user is only reading tasks/plans).
  bool _traceExpanded = false;
  bool _traceLoading = false;
  String? _traceError;
  List<Map<String, dynamic>>? _traceRows;

  @override
  void initState() {
    super.initState();
    // Defer to next frame so we don't modify providers during the build
    // phase (initState runs inside the build lifecycle). Without this,
    // tests and strict mode throw "Tried to modify a provider while the
    // widget tree was building."
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _fetchRelatedItems();
    });
  }

  @override
  void didUpdateWidget(covariant SessionsDetailPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    // Re-fetch related items when the session changes so the detail pane
    // doesn't show stale tasks/plans from the previously-selected session.
    // Check both the passed-in session and the sessionId (if any).
    final oldId = oldWidget.sessionId ?? oldWidget.session.id;
    final newId = widget.sessionId ?? widget.session.id;
    if (oldId != newId) {
      // Defer to next frame so we don't modify providers during the build
      // phase (didUpdateWidget runs inside the build lifecycle). Without
      // this, Riverpod throws _debugCanModifyProviders because loadTasks()
      // sets state synchronously.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _fetchRelatedItems();
      });
      // The trace panel is per-session too: drop the stale rows so the
      // previously-selected session's routing evidence never leaks into
      // the new session's pane. The C-3 generation guard in _loadTrace
      // discards the in-flight fetch's result when it resolves (the
      // captured id no longer matches), so the old session's response
      // cannot repopulate this reset pane.
      setState(() {
        _traceRows = null;
        _traceError = null;
        _traceLoading = false;
        _traceExpanded = false;
      });
    }
  }

  Future<void> _fetchRelatedItems() async {
    setState(() => _loading = true);
    try {
      // Fetch tasks and plans for this session
      await ref.read(taskProvider.notifier).loadTasks();
      await ref
          .read(planProvider.notifier)
          .loadPlans(sessionID: widget.sessionId ?? widget.session.id);
      if (mounted) {
        setState(() {
          _loading = false;
          // Clear stale error on successful retry so the error banner
          // does not persist visually after the underlying issue is fixed.
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _loading = false;
          _error = e.toString();
        });
      }
    }
  }

  /// The pane's CURRENT session id (both widget sources, same precedence
  /// the fetch path uses). The C-3 guard compares captured fetch ids
  /// against this.
  String get _currentSessionId => widget.sessionId ?? widget.session.id;

  void _toggleTrace() {
    setState(() => _traceExpanded = !_traceExpanded);
    if (_traceExpanded && _traceRows == null && !_traceLoading) {
      unawaited(_loadTrace());
    }
  }

  /// One dispatch-trace fetch for this session: the same C5 route the
  /// chat bubble's "why this route" popover uses
  /// (GET /api/v1/sessions/{id}/dispatch-trace). Failures render an
  /// inline error row - the pane never invents routing evidence.
  ///
  /// C-3 guard: the session id is captured at await entry; after the
  /// await, both apply paths discard the result when the captured id no
  /// longer matches the pane's current session (a fetch for session A
  /// resolving after a switch to session B must leave B's pane empty).
  /// The loading flag is cleared on the discard path too: the switch
  /// reset already set it false, but a same-session refetch racing a
  /// reset must not leave a stuck spinner.
  Future<void> _loadTrace() async {
    final sessionId = _currentSessionId;
    setState(() {
      _traceLoading = true;
      _traceError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getDispatchTrace(sessionId);
      final entries = (raw['entries'] as List?)?.whereType<Map>() ?? const [];
      final rows = entries.map((e) => Map<String, dynamic>.from(e)).toList();
      if (!mounted || sessionId != _currentSessionId) return;
      setState(() {
        _traceLoading = false;
        _traceRows = rows;
      });
    } catch (e) {
      if (!mounted || sessionId != _currentSessionId) return;
      setState(() {
        _traceLoading = false;
        _traceError = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    // If a sessionId is provided, prefer the cached detail family's value
    // (falls back to the passed-in session while loading or on error).
    Session session = widget.session;
    if (widget.sessionId != null) {
      final cached = ref.watch(sessionDetailFamily(widget.sessionId!));
      if (cached.hasValue) {
        session = cached.value!;
      }
    }

    final taskState = ref.watch(taskProvider);
    final planState = ref.watch(planProvider);

    // Filter tasks and plans for this session
    final sessionTasks = taskState.tasks
        .where((t) => t.sessionId == session.id)
        .toList();
    final sessionPlans = planState.plans
        .where((p) => p.sourceSession == session.id || p.taskID == session.id)
        .toList();

    return Container(
      padding: const EdgeInsets.all(24),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'session details',
            style: CyberpunkTypography.headlineMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
          const SizedBox(height: 24),
          _buildDetailRow('title', session.title.toLowerCase()),
          _buildDetailRow('id', session.id),
          _buildDetailRow('created', _formatDateTime(session.createdAt)),
          if (session.lastActivity != null)
            _buildDetailRow(
              'last activity',
              _formatDateTime(session.lastActivity!),
            ),
          const SizedBox(height: 24),

          // Tasks section
          Text(
            'associated tasks',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
              fontWeight: FontWeight.bold,
            ),
          ),
          const SizedBox(height: 8),
          if (_loading)
            const LoadingNote('loading tasks')
          else if (sessionTasks.isEmpty)
            Text(
              'no tasks',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
                fontStyle: FontStyle.italic,
              ),
            )
          else
            ...sessionTasks.map((t) => _buildTaskRow(t)),

          const SizedBox(height: 16),

          // Plans section
          Text(
            'associated plans',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
              fontWeight: FontWeight.bold,
            ),
          ),
          const SizedBox(height: 8),
          if (_loading)
            const LoadingNote('loading plans')
          else if (sessionPlans.isEmpty)
            Text(
              'no plans',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
                fontStyle: FontStyle.italic,
              ),
            )
          else
            ...sessionPlans.map((p) => _buildPlanRow(p)),

          const SizedBox(height: 16),

          // Dispatch trace section (09-cli-affordances task 6 GUI slice,
          // D-2): the same C5 routing evidence the chat bubble's route
          // popover shows, surfaced from the sessions view. Lazily
          // fetched on expand - never eagerly.
          Text(
            'dispatch trace',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
              fontWeight: FontWeight.bold,
            ),
          ),
          const SizedBox(height: 4),
          TextButton(
            onPressed: _toggleTrace,
            child: Text(
              _traceExpanded ? 'hide trace' : 'show trace',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.orangePrimary,
              ),
            ),
          ),
          if (_traceExpanded) _buildTracePanel(),

          if (_error != null) ...[
            const SizedBox(height: 16),
            Text(
              'error: ${_shortError(_error!)}',
              key: const ValueKey('session-detail-error'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.redAlert,
              ),
            ),
          ],

          const Spacer(),
        ],
      ),
    );
  }

  Widget _buildDetailRow(String label, String value) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 16),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 100,
            child: Text(label, style: CyberpunkTypography.bodySmall),
          ),
          Expanded(
            child: Text(
              value,
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.greenSuccess,
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildTaskRow(Task task) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Row(
        children: [
          _getStateIcon(task.status),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              task.title.toLowerCase(),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              overflow: TextOverflow.ellipsis,
            ),
          ),
          if ((task.completedJobs ?? 0) > 0 || (task.totalJobs ?? 0) > 0)
            Text(
              '${task.completedJobs}/${task.totalJobs}',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
                fontSize: 9,
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildPlanRow(Plan plan) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Row(
        children: [
          _getPlanStateIcon(plan.state),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              (plan.title.isEmpty ? plan.id : plan.title).toLowerCase(),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }

  /// The expanded dispatch-trace panel: one block per routing decision
  /// (the frozen C5 row shape), the same fields the chat bubble's route
  /// popover renders. loading / error / empty / rows.
  Widget _buildTracePanel() {
    final rows = _traceRows;
    return Container(
      margin: const EdgeInsets.only(top: 4),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray.withValues(alpha: 0.5),
        border: Border.all(color: CyberpunkColors.lightGray, width: 1),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (_traceLoading)
            Text(
              'loading dispatch trace...',
              style: TextStyle(
                color: CyberpunkColors.veryLightGray.withValues(alpha: 0.7),
                fontSize: 11,
              ),
            )
          else if (_traceError != null)
            Text(
              'dispatch trace unavailable',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
                fontStyle: FontStyle.italic,
              ),
            )
          else if (rows == null || rows.isEmpty)
            Text(
              'no dispatch evidence recorded',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
                fontStyle: FontStyle.italic,
              ),
            )
          else
            for (final row in rows)
              Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if ((row['input_summary'] as String? ?? '').isNotEmpty)
                      Text(
                        row['input_summary'] as String,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: CyberpunkColors.lightGray,
                        ),
                      ),
                    Text(
                      'intent: ${row['intent_type'] ?? ''}  '
                      'method: ${row['classifier_method'] ?? ''}  '
                      'confidence: ${row['confidence'] ?? ''}',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.greenSuccess,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                    Text(
                      'handler: ${row['handler_case'] ?? ''}  '
                      'task: ${row['task_id'] ?? ''}  '
                      'turn: ${row['turn_id'] ?? ''}',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.midGray,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ],
                ),
              ),
        ],
      ),
    );
  }

  Widget _getStateIcon(String state) {
    IconData icon;
    Color color;
    switch (state) {
      case 'completed':
        icon = Icons.check_circle;
        color = CyberpunkColors.greenSuccess;
        break;
      case 'failed':
        icon = Icons.error;
        color = CyberpunkColors.redAlert;
        break;
      case 'executing':
      case 'planning':
        icon = Icons.pending;
        color = CyberpunkColors.orangePrimary;
        break;
      default:
        icon = Icons.circle_outlined;
        color = CyberpunkColors.midGray;
    }
    return Icon(icon, size: 14, color: color);
  }

  Widget _getPlanStateIcon(String state) {
    IconData icon;
    Color color;
    switch (state) {
      case 'confirmed':
      case 'completed':
        icon = Icons.check_circle;
        color = CyberpunkColors.greenSuccess;
        break;
      case 'failed':
        icon = Icons.error;
        color = CyberpunkColors.redAlert;
        break;
      case 'executing':
      case 'approved':
        icon = Icons.pending;
        color = CyberpunkColors.orangePrimary;
        break;
      default:
        icon = Icons.circle_outlined;
        color = CyberpunkColors.midGray;
    }
    return Icon(icon, size: 14, color: color);
  }

  String _formatDateTime(DateTime date) {
    return '${date.year}-${date.month.toString().padLeft(2, '0')}-${date.day.toString().padLeft(2, '0')}';
  }

  /// One-line error: a 429 from the limiter arrives wrapped in Dio's
  /// multi-sentence validateStatus essay; the first line is the useful one.
  static String _shortError(String raw) {
    var s = raw.trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 160) s = '${s.substring(0, 157)}…';
    return s;
  }
}
