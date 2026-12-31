import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../features/home/surface_kit.dart' show surfaceErrorLine;
import '../models/api_models.dart';
import '../services/sdk_client.dart';
import 'providers.dart';

const _unset = Object();

/// State tracked by TaskNotifier
class TaskState {
  final List<Task> tasks;
  final bool isLoading;
  final String? error;

  const TaskState({this.tasks = const [], this.isLoading = false, this.error});

  TaskState copyWith({
    List<Task>? tasks,
    bool? isLoading,
    Object? error = _unset,
  }) {
    return TaskState(
      tasks: tasks ?? this.tasks,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
    );
  }
}

/// StateNotifier that manages task loading
class TaskNotifier extends StateNotifier<TaskState> {
  TaskNotifier({required this.sdkClient}) : super(const TaskState());

  final SdkApiClient sdkClient;

  /// Fetch the global task list from the server. `SdkApiClient.listTasks`
  /// calls GET /api/v1/tasks with no session filter, and the daemon serves
  /// "all tasks, limit 50" (E-11: the old comment claimed "for the active
  /// session"). Callers that need one session filter client-side: plans_tab
  /// re-scopes its gates by session, and the drawer tasks tab filters to the
  /// session-linked tasks.
  Future<void> loadTasks() async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      // SdkApiClient.listTasks returns the raw `tasks` array — callers
      // deserialize each entry via Task.fromJson because the OpenAPI spec
      // leaves the Task entity untyped.
      final rawTasks = await sdkClient.listTasks();
      final tasks = rawTasks
          .map((t) => Task.fromJson(t))
          .toList(growable: false);
      state = state.copyWith(tasks: tasks, isLoading: false);
    } catch (e) {
      state = state.copyWith(isLoading: false, error: surfaceErrorLine(e));
    }
  }

  /// Create a new task
  Future<Task?> createTask({required String title, String? sessionId}) async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      final raw = await sdkClient.createTask(
        title: title,
        sessionId: sessionId,
      );
      final task = Task.fromJson(raw);
      state = state.copyWith(tasks: [...state.tasks, task], isLoading: false);
      return task;
    } catch (e) {
      state = state.copyWith(isLoading: false, error: surfaceErrorLine(e));
      return null;
    }
  }

  /// Update the state of a single task and refresh the list
  Future<bool?> updateTaskStatus(String id, String newStatus) async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      await sdkClient.updateTask(id, state: newStatus);
      // Refresh the full list from server
      await loadTasks();
      return true;
    } catch (e) {
      state = state.copyWith(isLoading: false, error: surfaceErrorLine(e));
      return false;
    }
  }

  /// Cancel a task and refresh the list
  Future<bool> cancelTask(String id) async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      await sdkClient.cancelTask(id);
      await loadTasks();
      return true;
    } catch (e) {
      state = state.copyWith(isLoading: false, error: surfaceErrorLine(e));
      return false;
    }
  }

  // ----- C2 strategic-gate twins (06-planning/02 T1) -----
  //
  // The strategic approval gate lives in tasks.db (awaiting_approval
  // TASKS), NOT in plans.db: these forward to the C2 HTTP twins via
  // SdkApiClient.approveTask/rejectTask and are deliberately distinct
  // from PlanNotifier.approvePlan/rejectPlan. rejectTask never reaches
  // the approve seam on any transport (the daemon maps reject solely to
  // task.reject); a rejected task lands in its terminal state on the
  // post-call reload.

  /// Approve an awaiting_approval task through the C2 gate, then reload.
  Future<bool> approveTask(String id) async {
    try {
      await sdkClient.approveTask(id);
      await loadTasks();
      return true;
    } catch (e) {
      state = state.copyWith(error: surfaceErrorLine(e));
      return false;
    }
  }

  /// Reject an awaiting_approval task with the full reason forwarded.
  /// LOAD-BEARING: reject must never execute/approve the task.
  Future<bool> rejectTask(String id, {String? reason}) async {
    try {
      await sdkClient.rejectTask(id, reason: reason);
      await loadTasks();
      return true;
    } catch (e) {
      state = state.copyWith(error: surfaceErrorLine(e));
      return false;
    }
  }
}

/// Task state provider
final taskProvider = StateNotifierProvider<TaskNotifier, TaskState>((ref) {
  final client = ref.watch(sdkClientProvider);
  return TaskNotifier(sdkClient: client);
});
