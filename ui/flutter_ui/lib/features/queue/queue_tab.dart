import 'dart:async';
import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../models/api_models.dart' show Task;
import '../../providers/providers.dart' show sdkClientProvider;
import '../../services/sdk_client.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import '../tasks/tasks_selection.dart' show activeTaskProvider;
import 'queue_detail.dart';
import 'queue_list.dart';

/// A single queue job rendered in the queue view.
///
/// Parsed from the raw `*queue.Job` JSON returned by `GET /api/v1/queue/jobs`
/// (the OpenAPI spec leaves the Job entity untyped, so the SDK client hands
/// back raw maps — same shape the TUI's `types.QueueJob` mirrors).
class QueueJobView {
  final String id;
  final String type;
  final String state;
  final int priority;
  final String taskId;

  /// Agent the job is pinned to (`agent_id` on the wire). Empty for a wildcard
  /// job any worker may claim.
  final String agentId;
  final int retryCount;
  final int maxRetries;
  final String error;
  final String claimedBy;
  final DateTime? createdAt;
  final DateTime? updatedAt;
  final DateTime? nextRetryAt;
  final Map<String, dynamic>? payload;

  const QueueJobView({
    required this.id,
    required this.type,
    required this.state,
    required this.priority,
    required this.taskId,
    this.agentId = '',
    required this.retryCount,
    required this.maxRetries,
    required this.error,
    required this.claimedBy,
    required this.createdAt,
    this.updatedAt,
    this.nextRetryAt,
    required this.payload,
  });

  factory QueueJobView.fromJson(Map<String, dynamic> json) {
    final created = json['created_at'];
    final updated = json['updated_at'];
    final nextRetry = json['next_retry_at'];
    final payload = json['payload'];
    return QueueJobView(
      id: json['id'] as String? ?? '',
      type: json['type'] as String? ?? '',
      state: json['state'] as String? ?? json['status'] as String? ?? 'pending',
      priority: (json['priority'] as num?)?.toInt() ?? 0,
      taskId: json['task_id'] as String? ?? '',
      agentId: json['agent_id'] as String? ?? '',
      retryCount: (json['retry_count'] as num?)?.toInt() ?? 0,
      maxRetries: (json['max_retries'] as num?)?.toInt() ?? 0,
      error: json['error'] as String? ?? '',
      claimedBy: json['claimed_by'] as String? ?? '',
      createdAt: created is String ? DateTime.tryParse(created) : null,
      updatedAt: updated is String ? DateTime.tryParse(updated) : null,
      nextRetryAt: nextRetry is String ? DateTime.tryParse(nextRetry) : null,
      payload: payload is Map<String, dynamic> ? payload : null,
    );
  }

  /// TUI priority names (internal/tui/models/queue.go updateTable).
  String get priorityName {
    switch (priority) {
      case 1:
        return 'low';
      case 2:
        return 'normal';
      case 3:
        return 'high';
      case 4:
        return 'urgent';
      default:
        return '$priority';
    }
  }

  /// The row's agent column: the pinned agent, falling back to the worker that
  /// claimed the job (a wildcard job carries no agent_id).
  String get agent {
    if (agentId.isNotEmpty) return agentId;
    if (claimedBy.isNotEmpty) return claimedBy;
    return '-';
  }

  /// Short display id, mirroring the TUI's 20-column truncation.
  String get shortId {
    if (id.length > 20) return '${id.substring(0, 17)}...';
    return id;
  }

  /// `n/m` — the attempts column. Its own fixed-width column so it never
  /// wraps (mockup `.retry`).
  String get attempts => '$retryCount/$maxRetries';

  /// The state word. Never omitted: the row's dot is colour only (design
  /// principle 4), so the word beside it carries the meaning.
  String get stateWord => state == 'dead' ? 'dead letter' : state;

  /// Whether the job is finished for good (no retry/cancel offered).
  bool get isTerminal => state == 'completed' || state == 'dead';

  /// Session id from the payload when the enqueue carried one.
  String get sessionId {
    final value = payload?['session_id'];
    return value is String ? value : '';
  }

  /// Project from the payload when the enqueue carried one.
  String get project {
    final value = payload?['project'] ?? payload?['project_id'];
    return value is String ? value : '';
  }
}

/// Shared state → row tone mapping (queue, automations and tools all read the
/// same four tones).
SurfaceTone queueToneForState(String state) {
  switch (state) {
    case 'claimed':
    case 'processing':
      // The live states get the one glowing dot (mockup `.d-run`).
      return SurfaceTone.warn;
    case 'completed':
      return SurfaceTone.ok;
    case 'failed':
    case 'dead':
    case 'dead_letter':
      return SurfaceTone.bad;
    case 'pending':
    default:
      return SurfaceTone.neutral;
  }
}

/// Compact age for the row's time column and the detail timeline
/// (`42s ago`, `3m ago`, `2h ago`, `5d ago`; future times read `in 2m`).
String formatQueueAge(DateTime? time, {DateTime? now}) {
  if (time == null) return '-';
  final delta = (now ?? DateTime.now()).difference(time);
  final future = delta.isNegative;
  final d = future ? -delta : delta;
  final text = d.inSeconds < 60
      ? '${d.inSeconds}s'
      : d.inMinutes < 60
      ? '${d.inMinutes}m'
      : d.inHours < 24
      ? '${d.inHours}h'
      : '${d.inDays}d';
  return future ? 'in $text' : '$text ago';
}

/// Queue statistics parsed from `GET /api/v1/queue/stats`.
///
/// The endpoint serializes `*queue.QueueStats` (internal/queue/store.go)
/// which has NO json tags, so the wire keys are the Go field names
/// (`ByState`, `DeadCount`). Both casings are accepted so a future tagged
/// response keeps parsing.
class QueueStatsView {
  final Map<String, int> byState;
  final int deadCount;

  const QueueStatsView({required this.byState, required this.deadCount});

  factory QueueStatsView.fromJson(Map<String, dynamic> json) {
    final raw = json['by_state'] ?? json['ByState'];
    final byState = <String, int>{};
    if (raw is Map) {
      raw.forEach((k, v) {
        if (v is num) byState[k.toString()] = v.toInt();
      });
    }
    final dead = (json['dead_count'] ?? json['DeadCount']) as num?;
    return QueueStatsView(byState: byState, deadCount: dead?.toInt() ?? 0);
  }

  int get pending => byState['pending'] ?? 0;
  int get claimed => byState['claimed'] ?? 0;
  int get processing => byState['processing'] ?? 0;
  int get completed => byState['completed'] ?? 0;
  int get failed => byState['failed'] ?? 0;

  /// In-flight depth: everything not yet completed/failed/dead.
  int get depth => pending + claimed + processing;

  /// Jobs a worker holds right now (claimed + processing) — the topbar's
  /// `running` pill.
  int get running => claimed + processing;
}

/// State filter over the queue rows (the mockup's five chips).
///
/// `running` folds claimed+processing and `dead` folds the dead-letter state;
/// the daemon's 'completed' rows are reachable under `all` (the topbar's
/// `done` pill is what surfaces their count).
enum QueueFilter { all, running, pending, failed, dead }

extension QueueFilterLabels on QueueFilter {
  /// Chip id — also the `ValueKey('surface-chip-<id>')` segment.
  String get chipId => name;

  /// Chip label ('dead' reads 'dead letter', like the row's state word).
  String get label => this == QueueFilter.dead ? 'dead letter' : name;

  bool matches(QueueJobView job) {
    switch (this) {
      case QueueFilter.all:
        return true;
      case QueueFilter.running:
        return job.state == 'claimed' || job.state == 'processing';
      case QueueFilter.pending:
        return job.state == 'pending';
      case QueueFilter.failed:
        return job.state == 'failed';
      case QueueFilter.dead:
        return job.state == 'dead' || job.state == 'dead_letter';
    }
  }
}

/// Filter + search in one place so the tab and the list pane agree.
List<QueueJobView> filterQueueJobs(
  List<QueueJobView> jobs,
  QueueFilter filter,
  String query,
) {
  final q = query.trim().toLowerCase();
  return [
    for (final job in jobs)
      if (filter.matches(job) &&
          (q.isEmpty ||
              job.id.toLowerCase().contains(q) ||
              job.type.toLowerCase().contains(q) ||
              job.agent.toLowerCase().contains(q)))
        job,
  ];
}

/// Immutable view state for the queue tab.
class QueueViewState {
  final List<QueueJobView> jobs;
  final QueueStatsView? stats;
  final bool isLoading;
  final String? error;

  const QueueViewState({
    this.jobs = const [],
    this.stats,
    this.isLoading = false,
    this.error,
  });

  QueueViewState copyWith({
    List<QueueJobView>? jobs,
    QueueStatsView? stats,
    bool? isLoading,
    String? error,
  }) {
    return QueueViewState(
      jobs: jobs ?? this.jobs,
      stats: stats ?? this.stats,
      isLoading: isLoading ?? this.isLoading,
      error: error,
    );
  }
}

/// Fetches queue jobs + stats over the same REST endpoints the jobProvider
/// polls (GET /api/v1/queue/jobs, GET /api/v1/queue/stats), but keeps the
/// full-fidelity job fields (payload, error, retry counts, priority) that
/// the shared JobUpdate projection drops.
///
/// Actions (the mockup's row menu + detail buttons) live here so the list and
/// the detail pane fire the SAME call:
///   * [retry]  — `POST /queue/jobs/{id}/retry` (reversible, one click).
///   * [cancel] — `POST /queue/jobs/{id}/fail` with an operator reason: the
///     daemon exposes no queue cancel, and the state machine has no
///     `cancelled` state, so "cancel" terminates the job as failed rather
///     than inventing a state. The surface confirms before calling it and the
///     store refuses terminal jobs (409).
///   * [enqueue] — `POST /queue/jobs` (the topbar's `+ enqueue`).
class QueueViewController extends StateNotifier<QueueViewState> {
  QueueViewController(this._client)
    : super(const QueueViewState(isLoading: true));

  final SdkApiClient _client;
  int _generation = 0;

  Future<void> load() async {
    final gen = ++_generation;
    try {
      final rawJobs = await _client.listJobs();
      final jobs = rawJobs.map(QueueJobView.fromJson).toList(growable: false);

      // Stats fetch is non-fatal; the header keeps its last known values.
      QueueStatsView? stats;
      try {
        stats = QueueStatsView.fromJson(await _client.getQueueStats());
      } catch (_) {
        stats = state.stats;
      }

      if (!mounted || gen != _generation) return;
      state = state.copyWith(
        jobs: jobs,
        stats: stats,
        isLoading: false,
        error: null,
      );
    } catch (e) {
      if (!mounted || gen != _generation) return;
      state = state.copyWith(
        isLoading: false,
        error: 'failed to load queue: ${surfaceErrorLine(e)}',
      );
    }
  }

  Future<void> refresh() async {
    state = state.copyWith(isLoading: true);
    await load();
  }

  /// Re-queues [job]; returns false (and surfaces the reason in `error`) when
  /// the daemon refuses.
  Future<bool> retry(QueueJobView job) async {
    try {
      await _client.retryQueueJob(job.id);
      await load();
      return true;
    } catch (e) {
      if (!mounted) return false;
      state = state.copyWith(
        error: 'retry ${job.id} failed: ${surfaceErrorLine(e)}',
      );
      return false;
    }
  }

  /// Terminates [job] (see the class doc: this is the fail endpoint).
  Future<bool> cancel(QueueJobView job) async {
    try {
      await _client.failQueueJob(job.id, error: 'cancelled from queue surface');
      await load();
      return true;
    } catch (e) {
      if (!mounted) return false;
      state = state.copyWith(
        error: 'cancel ${job.id} failed: ${surfaceErrorLine(e)}',
      );
      return false;
    }
  }

  /// Enqueues a one-off job and reloads; returns false on refusal.
  Future<bool> enqueue({required String type, required String prompt}) async {
    if (prompt.trim().isEmpty) return false;
    try {
      await _client.enqueueQueueJob(type: type, prompt: prompt.trim());
      await load();
      return true;
    } catch (e) {
      if (!mounted) return false;
      state = state.copyWith(error: 'enqueue failed: ${surfaceErrorLine(e)}');
      return false;
    }
  }
}

/// Queue data controller.
final queueViewProvider =
    StateNotifierProvider<QueueViewController, QueueViewState>((ref) {
      return QueueViewController(ref.watch(sdkClientProvider));
    });

/// Active state filter (all / running / pending / failed / dead letter).
final queueFilterProvider = StateProvider<QueueFilter>(
  (ref) => QueueFilter.all,
);

/// Free-text search over id / kind / agent.
final queueSearchProvider = StateProvider<String>((ref) => '');

/// Currently selected job shown in the detail pane.
final activeQueueJobProvider = StateProvider<QueueJobView?>((ref) => null);

/// Jumps to the task a job belongs to: writes the cross-surface selection seam
/// ([activeTaskProvider]) then navigates to the tasks section — the same path
/// the search panel and the activity list use.
///
/// A failed task fetch still navigates (the tasks surface opens unselected);
/// with no router (bare widget tests) the selection is written and nothing
/// else happens.
Future<void> openQueueTask(
  BuildContext context,
  WidgetRef ref,
  String taskId,
) async {
  if (taskId.isEmpty) return;
  try {
    final raw = await ref.read(sdkClientProvider).getTask(taskId);
    ref.read(activeTaskProvider.notifier).state = Task.fromJson(raw);
  } catch (_) {
    // Selection is best-effort; the navigation below still happens.
  }
  if (!context.mounted) return;
  GoRouter.maybeOf(context)?.go('/tasks');
}

/// Pretty-printed payload for the detail pane.
String formatQueuePayload(Map<String, dynamic> payload) {
  try {
    const encoder = JsonEncoder.withIndent('  ');
    return encoder.convert(payload);
  } catch (_) {
    return payload.toString();
  }
}

/// Queue tab — shared surface primitives over a master/detail jobs view.
///
/// topbar (`RAIL › QUEUE`, `job queue`, count pills, `+ enqueue`) → shared
/// filter strip (all / running / pending / failed / dead letter + search) →
/// rows on the left, job detail on the right, using the tasks width rule.
class QueueTab extends ConsumerStatefulWidget {
  const QueueTab({super.key});

  @override
  ConsumerState<QueueTab> createState() => _QueueTabState();
}

class _QueueTabState extends ConsumerState<QueueTab> {
  /// Last Visibility value seen, so the poll timer is armed/disarmed only on
  /// an actual visibility change.
  bool? _visible;

  /// Visibility-gated 15s refresh of the surface's OWN data (the queue view
  /// the rows actually read, `queueViewProvider`). R2-18: the unread
  /// `jobProvider` poll is no longer activated from this tab.
  Timer? _queuePollTimer;

  /// Strip-owned search text; the "show all" escape clears it too.
  final TextEditingController _search = TextEditingController();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(queueViewProvider.notifier).load();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncQueuePolling();
  }

  /// FQ-12 (#505): the queue view is not autoDispose, so the tab gates its
  /// 15s refresh poll on real visibility + mount lifetime (same
  /// `Visibility.of` pattern as agents_list_tab / metrics_panel). Hosts that
  /// keep the tab alive while hidden (IndexedStack) report hidden via
  /// Visibility.of; the main window unmounts inactive sections and dispose
  /// pauses the poll. With no Visibility ancestor (bare widget tests)
  /// Visibility.of returns true, so a direct mount polls as before.
  void _syncQueuePolling() {
    if (!mounted) return;
    final visible = Visibility.of(context);
    if (visible == _visible) return;
    final wasVisible = _visible;
    _visible = visible;
    _setQueuePollTimer(visible);
    // Reveal after a hidden stretch refreshes the rows too.
    if (visible && wasVisible == false) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        unawaited(ref.read(queueViewProvider.notifier).load());
      });
    }
  }

  /// Turn the rendered-data refresh on/off with visibility. 15s cadence
  /// serves the rows the surface actually renders (`queueViewProvider`).
  void _setQueuePollTimer(bool visible) {
    if (!visible) {
      _queuePollTimer?.cancel();
      _queuePollTimer = null;
      return;
    }
    _queuePollTimer ??= Timer.periodic(const Duration(seconds: 15), (_) {
      if (!mounted) return;
      unawaited(ref.read(queueViewProvider.notifier).load());
    });
  }

  @override
  void dispose() {
    _queuePollTimer?.cancel();
    _queuePollTimer = null;
    _search.dispose();
    super.dispose();
  }

  /// The empty state's escape hatch (mockup "show all"): drop the chip filter
  /// AND the search text, so the escape actually brings rows back.
  void _showAll() {
    _search.clear();
    ref.read(queueSearchProvider.notifier).state = '';
    ref.read(queueFilterProvider.notifier).state = QueueFilter.all;
  }

  Future<void> _enqueue() async {
    final prompt = await showDialog<String>(
      context: context,
      builder: (_) => const _EnqueueDialog(),
    );
    if (prompt == null || prompt.trim().isEmpty) return;
    await ref
        .read(queueViewProvider.notifier)
        .enqueue(type: 'one_off', prompt: prompt);
  }

  @override
  Widget build(BuildContext context) {
    // The shell root paints the background image once; this body stays
    // transparent over it (owner ruling 2026-12-25: one whole-app mount).
    final view = ref.watch(queueViewProvider);
    final filter = ref.watch(queueFilterProvider);
    final query = ref.watch(queueSearchProvider);
    final jobs = filterQueueJobs(view.jobs, filter, query);
    final active = ref.watch(activeQueueJobProvider);

    // The selection only follows rows that are still visible: a filter change
    // that hides the selected job falls back to the "select a job" detail.
    final selected = active == null
        ? null
        : jobs.where((job) => job.id == active.id).firstOrNull;

    return Container(
      color: CyberpunkColors.blackTransparent(0.0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SurfaceTopbar(
            eyebrow: 'queue',
            title: 'job queue',
            pills: _pills(view),
            primaryAction: SurfaceTopbarAction(
              label: '+ enqueue',
              onPressed: _enqueue,
            ),
          ),
          SurfaceFilterStrip(
            chips: [
              for (final filter in QueueFilter.values)
                SurfaceFilterChip(filter.chipId, filter.label),
            ],
            active: filter.chipId,
            onPick: (id) {
              ref.read(queueFilterProvider.notifier).state = QueueFilter.values
                  .firstWhere((f) => f.chipId == id);
            },
            searchHint: 'filter by id, kind, agent…',
            searchController: _search,
            onSearch: (value) =>
                ref.read(queueSearchProvider.notifier).state = value,
            trailing: [
              // ERR-12 honesty: a stats fetch that never lands says so, in
              // the strip beside the chips, instead of spinning forever.
              if (view.stats == null)
                Text(
                  view.isLoading
                      ? 'loading statistics...'
                      : 'stats unavailable',
                  key: const ValueKey('queue-stats-notice'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontSize: 10,
                    color: CyberpunkColors.active.textMuted,
                  ),
                ),
              IconButton(
                tooltip: 'refresh',
                icon: const Icon(Icons.refresh, size: 16),
                padding: EdgeInsets.zero,
                // C4: 44pt touch floor on iOS, compact 28pt on desktop.
                constraints: BoxConstraints(
                  minWidth: isIosPlatform ? kIosTouchTarget : 28,
                  minHeight: isIosPlatform ? kIosTouchTarget : 28,
                ),
                color: CyberpunkColors.active.textMuted,
                onPressed: view.isLoading
                    ? null
                    : () => ref.read(queueViewProvider.notifier).refresh(),
              ),
            ],
          ),
          if (view.error != null)
            Container(
              key: const ValueKey('queue-error'),
              width: double.infinity,
              padding: const EdgeInsets.fromLTRB(14, 6, 14, 6),
              color: CyberpunkColors.active.error.withValues(alpha: 0.08),
              child: Text(
                view.error!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: CyberpunkColors.active.error,
                ),
              ),
            ),
          Expanded(
            child: LayoutBuilder(
              builder: (context, constraints) {
                // C2: below 760pt content width (phones) the master/detail
                // split collapses to list-first: the detail pane is absent
                // until a row is selected, then takes the full body with a
                // 44pt `ios-panel-back` affordance. Desktop keeps the 470pt
                // side-by-side split.
                final narrow = constraints.maxWidth < 760;
                final list = QueueList(
                  jobs: jobs,
                  filterActive: filter != QueueFilter.all,
                  searchActive: query.trim().isNotEmpty,
                  isLoading: view.isLoading,
                  hasError: view.error != null,
                  onShowAll: _showAll,
                );
                if (narrow) {
                  if (selected == null) return list;
                  return _QueueCollapsedDetail(job: selected);
                }
                return Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(child: list),
                    Container(
                      key: const ValueKey('queue-detail-pane'),
                      width: 470.0,
                      decoration: BoxDecoration(
                        border: Border(
                          left: BorderSide(
                            color: CyberpunkColors.active.border,
                          ),
                        ),
                      ),
                      child: QueueDetail(selected: selected),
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

  /// Topbar counts. `done` is the cumulative completed count — the wire's
  /// stats carry no time window, so the mockup's "done 24h" label would claim
  /// a window the data does not have.
  List<SurfacePill> _pills(QueueViewState view) {
    final stats = view.stats;
    if (stats == null) return const [];
    return [
      SurfacePill('depth', '${stats.depth}'),
      SurfacePill('running', '${stats.running}', tone: SurfaceTone.warn),
      SurfacePill('pending', '${stats.pending}'),
      SurfacePill('done', '${stats.completed}', tone: SurfaceTone.ok),
      SurfacePill('failed', '${stats.failed}', tone: SurfaceTone.bad),
      // TUI parity: the dead count only shows when non-zero.
      if (stats.deadCount > 0)
        SurfacePill('dead', '${stats.deadCount}', tone: SurfaceTone.bad),
    ];
  }
}

/// C2 (below 760pt): full-width job detail page with a 44pt back affordance
/// keyed `ios-panel-back`. Back clears the selection and returns to the list.
class _QueueCollapsedDetail extends ConsumerWidget {
  const _QueueCollapsedDetail({required this.job});

  final QueueJobView job;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('queue-detail-pane'),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            decoration: BoxDecoration(
              color: palette.surfaceAlt,
              border: Border(bottom: BorderSide(color: palette.border)),
            ),
            child: Row(
              children: [
                IconButton(
                  key: const ValueKey('ios-panel-back'),
                  tooltip: 'back to queue',
                  padding: EdgeInsets.zero,
                  constraints: const BoxConstraints.tightFor(
                    width: kIosTouchTarget,
                    height: kIosTouchTarget,
                  ),
                  icon: Icon(
                    Icons.arrow_back,
                    size: 18,
                    color: palette.textMuted,
                  ),
                  onPressed: () =>
                      ref.read(activeQueueJobProvider.notifier).state = null,
                ),
                Expanded(
                  child: Text(
                    job.shortId.toLowerCase(),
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
          Expanded(child: QueueDetail(selected: job)),
        ],
      ),
    );
  }
}

/// Enqueue prompt dialog. Owns its controller so it is disposed with the
/// route, never mid exit-animation (a controller disposed under a live
/// TextField throws "used after being disposed").
class _EnqueueDialog extends StatefulWidget {
  const _EnqueueDialog();

  @override
  State<_EnqueueDialog> createState() => _EnqueueDialogState();
}

class _EnqueueDialogState extends State<_EnqueueDialog> {
  final TextEditingController _prompt = TextEditingController();

  @override
  void dispose() {
    _prompt.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return AlertDialog(
      key: const ValueKey('queue-enqueue-dialog'),
      backgroundColor: palette.surface,
      title: Text(
        'enqueue a job',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.textPrimary,
        ),
      ),
      content: SizedBox(
        width: 420,
        child: TextField(
          key: const ValueKey('queue-enqueue-prompt'),
          controller: _prompt,
          autofocus: true,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
          ),
          decoration: InputDecoration(
            isDense: true,
            hintText: 'prompt…',
            hintStyle: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
            ),
            border: OutlineInputBorder(
              borderSide: BorderSide(color: palette.border),
            ),
          ),
          onSubmitted: (value) => Navigator.of(context).pop(value),
        ),
      ),
      actions: [
        TextButton(
          key: const ValueKey('queue-enqueue-cancel'),
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('cancel'),
        ),
        TextButton(
          key: const ValueKey('queue-enqueue-submit'),
          onPressed: () => Navigator.of(context).pop(_prompt.text),
          child: const Text('enqueue'),
        ),
      ],
    );
  }
}
