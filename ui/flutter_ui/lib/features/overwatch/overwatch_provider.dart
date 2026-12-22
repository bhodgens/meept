/// Overwatch Riverpod state (leaf 03, OW-C3).
///
/// Board state for the Overwatch tab: project mission rollups (OW-C1,
/// `GET /api/v1/projects/{id}/missions`) + the attention feed (OW-C2,
/// `GET /api/v1/attention`), polled every 15s WHILE THE TAB IS ACTIVE
/// only (same visibility-gated cadence pattern as
/// providers/execution_runs_provider.dart — the tab widget arms/releases
/// it, so a hidden tab never burns battery).
///
/// Resilience contract (leaf 03 brief): leaves 01/02 own the endpoints;
/// until they merge these GETs may 404. Every poll leg is best-effort: a
/// failure sets `error` + `stale` and KEEPS the last good data — the UI
/// shows an empty/stale state, it never crashes.
library;

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart' show debugPrint, visibleForTesting;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart' show sdkClientProvider;
import '../../services/sdk_client.dart';
import 'overwatch_models.dart';

/// Poll cadence pinned by OW-C3 (leaf doc task 3).
const overwatchPollInterval = Duration(seconds: 15);

/// Immutable board snapshot.
class OverwatchState {
  /// projectId -> latest OW-C1 payload (empty map until first success).
  final Map<String, ProjectMissionsResult> resultsByProject;

  /// Latest OW-C2 attention feed (unfiltered; attentionProvider filters).
  final List<AttentionItem> attention;

  final bool isLoading;

  /// Last poll error message, or null when the last poll fully succeeded.
  final String? error;

  /// True when the current data is from an older successful poll than the
  /// most recent (failed) one — drives the stale banner (leaf 03: "error
  /// state keeps last data (stale banner flag)").
  final bool stale;

  const OverwatchState({
    this.resultsByProject = const {},
    this.attention = const [],
    this.isLoading = false,
    this.error,
    this.stale = false,
  });

  OverwatchState copyWith({
    Map<String, ProjectMissionsResult>? resultsByProject,
    List<AttentionItem>? attention,
    bool? isLoading,
    Object? error = _unset,
    bool? stale,
  }) {
    return OverwatchState(
      resultsByProject: resultsByProject ?? this.resultsByProject,
      attention: attention ?? this.attention,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
      stale: stale ?? this.stale,
    );
  }
}

const _unset = Object();

class OverwatchNotifier extends StateNotifier<OverwatchState> {
  OverwatchNotifier(this._client) : super(const OverwatchState());

  final SdkApiClient _client;
  Timer? _pollTimer;
  Timer? _initialTimer;
  bool _disposed = false;
  bool _refreshInFlight = false;
  bool _pollingActive = false;

  /// True while the 15s cadence is armed (activation-gate test pin).
  @visibleForTesting
  bool get isPollingActive => _pollingActive;

  /// Tab-driven pause/resume seam. Activation arms the 15s cadence with a
  /// short first tick (1s); deactivation cancels both timers but keeps the
  /// last data so re-entry is instant. Idempotent.
  ///
  /// The first tick is a timer, not a synchronous refresh: the shell gate
  /// test pumps one frame with the real (unstubbed) sdk client, so a
  /// mount-time HTTP call would leave a Dio timeout timer pending at
  /// teardown. A pending fake-async timer that dispose() cancels is clean;
  /// an in-flight request is not.
  void setPollingActive(bool active) {
    if (_disposed || _pollingActive == active) return;
    _pollingActive = active;
    if (active) {
      _initialTimer?.cancel();
      _initialTimer = Timer(const Duration(seconds: 1), () {
        _initialTimer = null;
        unawaited(refresh());
      });
      _pollTimer?.cancel();
      _pollTimer = Timer.periodic(overwatchPollInterval, (_) {
        unawaited(refresh());
      });
    } else {
      _initialTimer?.cancel();
      _initialTimer = null;
      _pollTimer?.cancel();
      _pollTimer = null;
    }
  }

  /// One manual/board poll cycle: project roster -> per-project missions +
  /// the attention feed. Each leg is independent and best-effort; failures
  /// keep the previous data and raise the stale flag (never crash — the
  /// OW-C1/OW-C2 endpoints may 404 until backend leaves 01/02 merge).
  Future<void> refresh() async {
    if (_disposed || _refreshInFlight) return;
    _refreshInFlight = true;
    state = state.copyWith(isLoading: true);
    var legFailed = false;
    String? lastError;

    List<String> projectIds;
    try {
      final projects = await _client.listProjects();
      projectIds = projects
          .map((p) => (p['id'] as String? ?? ''))
          .where((id) => id.isNotEmpty)
          .toList(growable: false);
    } catch (e) {
      legFailed = true;
      lastError = _describe(e);
      projectIds = state.resultsByProject.keys.toList(growable: false);
    }

    final results = <String, ProjectMissionsResult>{};
    for (final id in projectIds) {
      try {
        final raw = await _getJson('/api/v1/projects/$id/missions');
        results[id] = ProjectMissionsResult.fromJson(raw);
      } catch (e) {
        // 404 (endpoints not merged yet) or transient error: keep the last
        // good payload for this project rather than dropping the card.
        final previous = state.resultsByProject[id];
        if (previous != null) results[id] = previous;
        legFailed = true;
        lastError = _describe(e);
      }
    }

    List<AttentionItem>? attention;
    try {
      final raw = await _getJson('/api/v1/attention');
      final items = raw['items'];
      attention = items is List
          ? items
                .map((e) => AttentionItem.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const <AttentionItem>[];
    } catch (e) {
      legFailed = true;
      lastError = _describe(e);
    }

    if (_disposed) return;
    state = state.copyWith(
      resultsByProject: results,
      attention: attention,
      isLoading: false,
      error: legFailed ? lastError : null,
      stale: legFailed,
    );
    _refreshInFlight = false;
  }

  /// Resolve action (OW-C3 provider surface): dispatch the item's
  /// `resolve.rpc` (or, leaf-07 option-level wiring, the tapped OPTION's
  /// own resolve envelope when it carries one) through the existing
  /// bus/call RPC proxy, then re-poll so the card clears from the same
  /// source that rendered it (no second count path — master Notes pin).
  /// Returns true on RPC success. Existing item-level callers are
  /// unchanged: [via] null keeps the frozen item.resolve path.
  Future<bool> resolveAttention(
    AttentionItem item, {
    AttentionResolve? via,
  }) async {
    return dispatchResolve(via ?? item.resolve);
  }

  /// Issue #292 budget-continue: raise task [taskId]'s cost cap to
  /// [newCapUsd] and resume the budget-stopped goal [goalId] through the
  /// registered goal.budget_continue RPC, then re-poll the feed (the
  /// attention ask clears from the same source that rendered it — the
  /// master Notes single-count-path rule). Returns true on RPC success;
  /// a failure surfaces the server's user-language refusal in `error`.
  Future<bool> budgetContinue(
    String goalId,
    String taskId,
    double newCapUsd, {
    String reason = 'operator continue from the overwatch drill pane',
  }) {
    return dispatchResolve(
      AttentionResolve(
        rpc: 'goal.budget_continue',
        params: {
          'goal_id': goalId,
          'task_id': taskId,
          'new_cap_usd': newCapUsd,
          'reason': reason,
        },
      ),
    );
  }

  /// Dispatch one resolve envelope, whatever surface read it (the attention
  /// pane's cards and the drawer's change cards both land here), then re-poll
  /// the feed. Returns true on RPC success.
  ///
  /// The journaled strip + card removal ride the re-poll; an option-level
  /// resolve for a NON-item resolve (e.g. task.reject while item resolve is
  /// task.approve) still re-polls the same feed — one refresh covers both the
  /// attention list and the affected mission's asks/step states (leaf 07 T1:
  /// no lingering journaled cards without waiting a poll).
  Future<bool> dispatchResolve(AttentionResolve resolve) async {
    if (resolve.rpc.isEmpty) return false;
    try {
      await _client.dio.post<Map<String, dynamic>>(
        '/api/v1/bus/call',
        data: {'method': resolve.rpc, 'params': resolve.params},
      );
    } on DioException catch (e) {
      if (!_disposed) {
        state = state.copyWith(
          error: 'resolve ${resolve.rpc} failed: ${e.message ?? e.type}',
          stale: true,
        );
      }
      debugPrint('[overwatch] resolve ${resolve.rpc} failed: $e');
      return false;
    } catch (e) {
      if (!_disposed) {
        state = state.copyWith(error: 'resolve failed: $e', stale: true);
      }
      debugPrint('[overwatch] resolve ${resolve.rpc} failed: $e');
      return false;
    }
    unawaited(refresh());
    return true;
  }

  Future<Map<String, dynamic>> _getJson(String path) async {
    final response = await _client.dio.get<dynamic>(path);
    final data = response.data;
    if (data is Map<String, dynamic>) return data;
    throw FormatException('overwatch: non-map JSON body at $path');
  }

  static String _describe(Object e) {
    if (e is DioException) {
      return e.message ?? 'http ${e.response?.statusCode ?? e.type.name}';
    }
    return '$e';
  }

  @override
  void dispose() {
    _disposed = true;
    _initialTimer?.cancel();
    _initialTimer = null;
    _pollTimer?.cancel();
    _pollTimer = null;
    super.dispose();
  }
}

/// Board state (polls while the Overwatch tab is active).
final overwatchProvider =
    StateNotifierProvider<OverwatchNotifier, OverwatchState>((ref) {
      final notifier = OverwatchNotifier(ref.watch(sdkClientProvider));
      // StateNotifierProvider disposes the notifier itself; no extra
      // ref.onDispose (double-dispose asserts in state_notifier).
      return notifier;
    });

/// Currently drilled-into project ('' / null = board mode).
final selectedProjectProvider = StateProvider<String?>((ref) => null);

/// Currently selected mission inside the drilled project (detail pane focus
/// for leaf 05's panes).
final selectedMissionProvider = StateProvider<ProjectMission?>((ref) => null);

/// Leaf-07: the selected mission re-anchored to the LATEST poll. The
/// snapshot above freezes the payload at tap time; this derived view keeps
/// the drill panes honest across refreshes (after a resolve the asks/step
/// states in MissionPanes reflect the re-polled OW-C1 payload, falling
/// back to the snapshot when the mission id is no longer served).
final selectedMissionForProvider =
    StateProvider.family<ProjectMission?, String>((ref, goalId) {
      final snapshot = ref.watch(selectedMissionProvider);
      final byProject = ref.watch(overwatchProvider).resultsByProject;
      for (final result in byProject.values) {
        for (final mission in result.missions) {
          if (mission.goal.id == goalId) return mission;
        }
      }
      if (snapshot?.goal.id == goalId) return snapshot;
      return null;
    });

/// Attention feed scoped to the selected project (all items when no project
/// is selected). Same source as the board asks badges (master Notes: never a
/// second count path).
final attentionProvider = Provider<List<AttentionItem>>((ref) {
  final items = ref.watch(overwatchProvider).attention;
  final projectId = ref.watch(selectedProjectProvider);
  if (projectId == null || projectId.isEmpty) return items;
  return items.where((a) => a.projectId == projectId).toList(growable: false);
});
