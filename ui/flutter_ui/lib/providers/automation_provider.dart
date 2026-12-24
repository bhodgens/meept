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
}

/// Automations (scheduler jobs) state provider.
final automationProvider =
    StateNotifierProvider<AutomationNotifier, AutomationState>((ref) {
      final client = ref.watch(sdkClientProvider);
      return AutomationNotifier(sdkClient: client);
    });
