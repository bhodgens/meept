import 'dart:async';

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../models/api_models.dart';
import '../services/sdk_client.dart';
import '../services/websocket_service.dart';
import 'providers.dart';

const _unset = Object();

class PlanState {
  final List<Plan> plans;
  final bool isLoading;
  final String? error;

  const PlanState({this.plans = const [], this.isLoading = false, this.error});

  PlanState copyWith({
    List<Plan>? plans,
    bool? isLoading,
    Object? error = _unset,
  }) {
    return PlanState(
      plans: plans ?? this.plans,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
    );
  }
}

class PlanNotifier extends StateNotifier<PlanState> {
  PlanNotifier({required this.sdkClient, this.webSocketService})
    : super(const PlanState()) {
    if (webSocketService != null) {
      try {
        _plansSubscription = webSocketService!.subscribeToPlans().listen((_) {
          // Refresh plans using the same filter as the last loadPlans call.
          loadPlans(sessionID: _lastSessionID, projectID: _lastProjectID);
        });
      } catch (e) {
        debugPrint('[warn] PlanNotifier WebSocket subscribe failed: $e');
      }
      // B-02 (bughunt 2026-12-31): the WS plan event was the ONLY load
      // trigger, and no snapshot is sent on subscribe — a fresh GUI showed
      // `no active plan` in the drawer and an unjoined Tasks tree until a
      // plan-update frame happened to arrive. Seed once on first construction
      // (production always passes the websocket; test notifiers that seed
      // through loadPlans() or override the provider opt out).
      unawaited(
        Future<void>.microtask(() {
          if (mounted && state.plans.isEmpty && !state.isLoading) {
            return loadPlans();
          }
        }),
      );
    }
  }

  final SdkApiClient sdkClient;
  final WebSocketService? webSocketService;

  StreamSubscription<Map<String, dynamic>>? _plansSubscription;

  // Store the params from the last loadPlans() call so that a
  // WebSocket-triggered refresh uses the same filter.
  String? _lastSessionID;
  String? _lastProjectID;

  Future<void> loadPlans({String? sessionID, String? projectID}) async {
    _lastSessionID = sessionID;
    _lastProjectID = projectID;
    state = state.copyWith(isLoading: true, error: null);
    try {
      // SdkApiClient.listPlansBySession/listPlans return the raw `plans`
      // arrays — callers deserialize each entry via Plan.fromJson because
      // the OpenAPI spec leaves the Plan entity untyped.
      final rawPlans = sessionID != null
          ? await sdkClient.listPlansBySession(sessionID)
          : await sdkClient.listPlans(
              projectId: projectID,
              limit: kListEndpointMaxLimit,
            );
      final plans = rawPlans
          .map((p) => Plan.fromJson(p))
          .toList(growable: false);
      state = state.copyWith(plans: plans, isLoading: false);
    } catch (e) {
      state = state.copyWith(isLoading: false, error: e.toString());
    }
  }

  Future<void> approvePlan(String planID, {String? sessionID}) async {
    try {
      await sdkClient.approvePlan(
        planID,
        sessionID: sessionID,
        by: 'flutter_ui',
      );
      await loadPlans(sessionID: sessionID);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  Future<void> rejectPlan(
    String planID, {
    String? sessionID,
    String? reason,
  }) async {
    try {
      await sdkClient.rejectPlan(
        planID,
        sessionID: sessionID,
        by: 'flutter_ui',
        reason: reason,
      );
      await loadPlans(sessionID: sessionID);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  Future<void> confirmPlan(String planID, {String? sessionID}) async {
    try {
      await sdkClient.confirmPlan(
        planID,
        sessionID: sessionID,
        by: 'flutter_ui',
      );
      await loadPlans(sessionID: sessionID);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  Future<void> revisePlan(
    String planID, {
    String? sessionID,
    String? feedback,
  }) async {
    try {
      await sdkClient.revisePlan(
        planID,
        sessionID: sessionID,
        feedback: feedback,
      );
      await loadPlans(sessionID: sessionID);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  void clearError() {
    state = state.copyWith(error: null);
  }

  /// R1-05 (bughunt 2026-12-31 iter-2): the one-shot seed has no retry — if
  /// the first [loadPlans] fails (daemon not reachable yet on cold start) the
  /// state keeps `error` and empty plans until a WS plan event happens to
  /// arrive. Called when the shell's connection reaches the daemon again:
  /// reload only when the seed never landed (plans empty or an error kept).
  Future<void> retrySeedIfNeeded() async {
    if (!mounted || state.isLoading) return;
    if (state.plans.isNotEmpty && state.error == null) return;
    await loadPlans(sessionID: _lastSessionID, projectID: _lastProjectID);
  }

  @override
  void dispose() {
    _plansSubscription?.cancel();
    _plansSubscription = null;
    super.dispose();
  }
}

final planProvider = StateNotifierProvider<PlanNotifier, PlanState>((ref) {
  final client = ref.watch(sdkClientProvider);
  final ws = ref.watch(websocketProvider);
  final notifier = PlanNotifier(sdkClient: client, webSocketService: ws);
  // R1-05: a failed auto-seed (daemon not yet reachable) had no retry — the
  // shell's reconnect refresh never touched planProvider. Retry the seed when
  // the connection (re)establishes; a healthy notifier returns immediately.
  ref.listen<bool>(connectionStateProvider, (_, next) {
    if (next) unawaited(notifier.retrySeedIfNeeded());
  });
  return notifier;
});

/// The plan the context drawer describes.
///
/// ONE derivation for every drawer tab that needs "the selected plan"
/// (plans, branches): the drawer has no row-selection state of its own, so
/// the selection is the [planProvider] roster narrowed by the active
/// session. Extracted from the plans tab's local helper so the branches tab
/// can never name a different plan than the pane above it.
final drawerActivePlanProvider = Provider<Plan?>((ref) {
  final plans = ref.watch(planProvider).plans;
  final sessionId = ref.watch(activeSessionProvider)?.id;
  return activeDrawerPlan(plans, sessionId);
});

/// The plan the drawer describes: when a session is active its bound plan
/// wins, then a live plan, then the first plan at all. (B-15: a live plan
/// from another project used to beat the active session's own plan, so the
/// drawer described the wrong project in session context.)
Plan? activeDrawerPlan(List<Plan> plans, String? sessionId) {
  if (plans.isEmpty) return null;
  if (sessionId != null && sessionId.isNotEmpty) {
    for (final plan in plans) {
      if (plan.sourceSession == sessionId) return plan;
    }
  }
  const live = {'executing', 'approved', 'pending_approval', 'completed'};
  for (final plan in plans) {
    if (live.contains(plan.state) && plan.phases.isNotEmpty) return plan;
  }
  return plans.first;
}
