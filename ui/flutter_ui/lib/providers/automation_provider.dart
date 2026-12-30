import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../models/api_models.dart';
import '../services/sdk_client.dart';
import 'providers.dart';

const _unset = Object();

/// State tracked by [AutomationNotifier] — the scheduler-job list surface
/// for the automations section (leaf 04/02).
class AutomationState {
  final List<AutomationJobView> jobs;
  final bool isLoading;
  final String? error;

  const AutomationState({
    this.jobs = const [],
    this.isLoading = false,
    this.error,
  });

  AutomationState copyWith({
    List<AutomationJobView>? jobs,
    bool? isLoading,
    Object? error = _unset,
  }) {
    return AutomationState(
      jobs: jobs ?? this.jobs,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
    );
  }
}

/// StateNotifier over the scheduler jobs (mirrors TaskNotifier's idiom:
/// `required this.sdkClient`, mutate + re-list).
class AutomationNotifier extends StateNotifier<AutomationState> {
  AutomationNotifier({required this.sdkClient})
    : super(const AutomationState());

  final SdkApiClient sdkClient;

  /// Client-side error pins per job id. Run-now refusals (the C4 delivery
  /// floor text) are stored here and stamped onto the matching view as
  /// `last_action_error` on every reload, so the row keeps showing the
  /// refusal until a later action on that id succeeds (leaf 04/02:
  /// "runNow failure stores the error string on the job view so the UI can
  /// toast/show it (floor refusal rides this path)").
  final Map<String, String> _pinnedErrors = {};

  /// Fetch all scheduler jobs from `GET /api/v1/scheduler/jobs`.
  Future<void> refresh() async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      final rawJobs = await sdkClient.listSchedulerJobs();
      final jobs = rawJobs
          .map((j) => AutomationJobView.fromJson(j))
          .toList(growable: false);
      for (final job in jobs) {
        final pinned = _pinnedErrors[job.id];
        if (pinned != null) job.lastActionError = pinned;
      }
      state = state.copyWith(jobs: jobs, isLoading: false);
    } catch (e) {
      state = state.copyWith(isLoading: false, error: e.toString());
    }
  }

  Future<void> pause(String id) => _mutate(id, sdkClient.pauseSchedulerJob);
  Future<void> resume(String id) => _mutate(id, sdkClient.resumeSchedulerJob);
  Future<void> delete(String id) => _mutate(id, sdkClient.deleteSchedulerJob);

  /// Trigger a run-now through the C4 floor. On refusal the verbatim error
  /// text is pinned to the job view (never thrown to the widget layer),
  /// then the list reloads to pick up any server-side state change.
  Future<void> runNow(String id) async {
    try {
      final result = await sdkClient.runSchedulerJob(id);
      // The run envelope answers {success, job_id, error} — a handled 409
      // floor refusal arrives as success:false with the refusal text.
      if (result['success'] == false) {
        _pinnedErrors[id] = result['error'] as String? ?? 'run refused';
      } else {
        _pinnedErrors.remove(id);
      }
    } catch (e) {
      _pinnedErrors[id] = e.toString();
    }
    await refresh();
  }

  Future<void> _mutate(String id, Future<void> Function(String id) call) async {
    try {
      await call(id);
      _pinnedErrors.remove(id);
      state = state.copyWith(error: null);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
    await refresh();
  }

  /// Creates a rule (`POST /api/v1/scheduler/jobs`, the `+ new automation`
  /// path) and reloads. Failures surface through [state]'s error, like every
  /// other mutation.
  Future<void> create({
    required String name,
    required String schedule,
    required String prompt,
  }) async {
    try {
      await sdkClient.addSchedulerJob(
        name: name,
        schedule: schedule,
        prompt: prompt,
      );
      state = state.copyWith(error: null);
    } catch (e) {
      state = state.copyWith(error: e.toString());
      rethrow;
    } finally {
      await refresh();
    }
  }
}

/// Automations (scheduler jobs) state provider.
final automationProvider =
    StateNotifierProvider<AutomationNotifier, AutomationState>((ref) {
      final client = ref.watch(sdkClientProvider);
      return AutomationNotifier(sdkClient: client);
    });

// ===== Leaf 04/03: detail + records state (append-only seam) =====

/// One delivery receipt, parsed from the verbatim
/// `internal/scheduler/receipts.go` wire keys (`schedule_id`,
/// `scheduled_at`, `delivered_at`, `message_id`, `target_session_id`,
/// `prompt`, `status`, `recovery_note`). Tolerant: never throws on a
/// missing key or an unparseable timestamp.
class AutomationRecord {
  final String messageId;
  final String scheduleId;
  final DateTime? scheduledAt;
  final DateTime? deliveredAt;
  final String targetSessionId;
  final String prompt;
  final String status;
  final String recoveryNote;

  const AutomationRecord({
    this.messageId = '',
    this.scheduleId = '',
    this.scheduledAt,
    this.deliveredAt,
    this.targetSessionId = '',
    this.prompt = '',
    this.status = '',
    this.recoveryNote = '',
  });

  static DateTime? _date(Object? raw) =>
      raw is String ? DateTime.tryParse(raw) : null;

  factory AutomationRecord.fromJson(Map<String, dynamic> json) =>
      AutomationRecord(
        messageId: json['message_id'] as String? ?? '',
        scheduleId: json['schedule_id'] as String? ?? '',
        scheduledAt: _date(json['scheduled_at']),
        deliveredAt: _date(json['delivered_at']),
        targetSessionId: json['target_session_id'] as String? ?? '',
        prompt: json['prompt'] as String? ?? '',
        status: json['status'] as String? ?? '',
        recoveryNote: json['recovery_note'] as String? ?? '',
      );

  /// First line of the prompt (the records row is one line deep).
  String get promptFirstLine {
    final nl = prompt.indexOf('\n');
    return (nl < 0 ? prompt : prompt.substring(0, nl)).trim();
  }
}

/// State for one automation's detail page (leaf 04/03): the freshly
/// fetched job view + the paged records list.
class AutomationDetailState {
  final AutomationJobView? job;
  final bool isLoading;
  final String? error;
  final List<AutomationRecord> records;
  final bool isLoadingHistory;
  final bool hasMore;
  final String? historyError;

  const AutomationDetailState({
    this.job,
    this.isLoading = false,
    this.error,
    this.records = const [],
    this.isLoadingHistory = false,
    this.hasMore = false,
    this.historyError,
  });

  AutomationDetailState copyWith({
    AutomationJobView? job,
    bool? isLoading,
    Object? error = _unset,
    List<AutomationRecord>? records,
    bool? isLoadingHistory,
    bool? hasMore,
    Object? historyError = _unset,
  }) {
    return AutomationDetailState(
      job: job ?? this.job,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
      records: records ?? this.records,
      isLoadingHistory: isLoadingHistory ?? this.isLoadingHistory,
      hasMore: hasMore ?? this.hasMore,
      historyError: identical(historyError, _unset)
          ? this.historyError
          : historyError as String?,
    );
  }
}

/// Detail-side notifier (seam from leaf 04/03; the list notifier above
/// stays untouched). Paging note: the server's `before` cursor is an
/// exclusive MESSAGE_ID into the newest-first page walk (see
/// `JobHistory` in internal/services/scheduler_service.go), so the older
/// page is requested with the OLDEST rendered record's message_id. The
/// 04/02 client method returns only the deliveries array (next_before is
/// not surfaced), so `hasMore` is inferred from a full page + at least
/// one unseen row, and repeats dedupe by message_id — a repeated page
/// collapses `hasMore` and cannot loop.
class AutomationDetailNotifier extends StateNotifier<AutomationDetailState> {
  AutomationDetailNotifier({required this.sdkClient, required this.jobId})
    : super(const AutomationDetailState());

  final SdkApiClient sdkClient;
  final String jobId;

  /// History page size; the server clamps to 100 and defaults to 20.
  static const int pageLimit = 20;

  final Set<String> _seenKeys = {};
  int _anonSeq = 0;
  bool _historyRequested = false;

  /// Seed with the list row's view so the page paints immediately; the
  /// [fetchDetail] answer replaces it when it lands.
  void seed(AutomationJobView job) {
    if (state.job == null) state = state.copyWith(job: job);
  }

  /// `GET /api/v1/scheduler/jobs/{id}` -> `{job, config}` envelope
  /// (04/01, C5 single GET). The merged map keeps `config` nested so
  /// AutomationJobView's config pass-through (permission, tags, prompt,
  /// one_shot_fired_at) reads it.
  Future<void> fetchDetail() async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      final raw = await sdkClient.getSchedulerJob(jobId);
      final jobMap = raw['job'] is Map
          ? Map<String, dynamic>.from(raw['job'] as Map)
          : Map<String, dynamic>.from(raw);
      if (raw.containsKey('config')) jobMap['config'] = raw['config'];
      final id = jobMap['id'];
      if (id == null || (id is String && id.isEmpty)) jobMap['id'] = jobId;
      state = state.copyWith(
        job: AutomationJobView.fromJson(jobMap),
        isLoading: false,
      );
    } catch (e) {
      state = state.copyWith(isLoading: false, error: e.toString());
    }
    if (!_historyRequested) await loadHistory();
  }

  /// One history page (newest-first). [older] requests the page BEFORE
  /// the oldest record rendered so far (exclusive message_id cursor).
  Future<void> loadHistory({bool older = false}) async {
    if (state.isLoadingHistory) return;
    _historyRequested = true;
    state = state.copyWith(isLoadingHistory: true, historyError: null);
    String? before;
    if (older && state.records.isNotEmpty) {
      final oldest = state.records.last.messageId;
      if (oldest.isEmpty) {
        // No cursor on an anonymous row — stop paging instead of looping.
        state = state.copyWith(isLoadingHistory: false, hasMore: false);
        return;
      }
      before = oldest;
    }
    try {
      final page = await sdkClient.getSchedulerJobHistory(
        jobId,
        limit: pageLimit,
        before: before,
      );
      final added = <AutomationRecord>[];
      for (final row in page) {
        final record = AutomationRecord.fromJson(row);
        final key = record.messageId.isEmpty
            ? 'anon-${_anonSeq++}'
            : record.messageId;
        if (!_seenKeys.add(key)) continue;
        added.add(record);
      }
      // The provider is autoDispose and the detail pane can unmount while the
      // page is in flight: never touch `state` after dispose.
      if (!mounted) return;
      state = state.copyWith(
        records: [...state.records, ...added],
        isLoadingHistory: false,
        // Server pages newest-first, so a short page means the tail was
        // reached; a full page with zero new rows is a repeat -> stop.
        hasMore: page.length >= pageLimit && added.isNotEmpty,
      );
    } catch (e) {
      if (!mounted) return;
      state = state.copyWith(
        isLoadingHistory: false,
        historyError: e.toString(),
      );
    }
  }
}

/// Per-job detail state (autoDispose: leaving the detail page drops the
/// records cache; the page re-seeds from the list row on the next visit).
final automationDetailProvider = StateNotifierProvider.autoDispose
    .family<AutomationDetailNotifier, AutomationDetailState, String>((
      ref,
      jobId,
    ) {
      return AutomationDetailNotifier(
        sdkClient: ref.watch(sdkClientProvider),
        jobId: jobId,
      );
    });
