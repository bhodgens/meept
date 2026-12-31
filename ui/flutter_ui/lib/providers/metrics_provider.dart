import 'dart:async';

import 'package:flutter/foundation.dart' show visibleForTesting;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../core/poll_guard.dart';
import '../models/api_models.dart';
import '../services/sdk_client.dart';
import 'providers.dart';
import '../services/websocket_service.dart';

const _unset = Object();

/// Single review-window for the whole metrics panel: the grades sections
/// (model / judge) and the model x category breakdown summarize the SAME
/// period, so they can render side by side without drift (bughunt wave2).
const kReviewsWindow = '30d';

/// One-line cause for a failed grades fetch (the clients throw raw
/// multi-line `DioException` essays; the note has room for the cause).
String _describeFailure(Object error) {
  final text = error
      .toString()
      .split('\n')
      .firstWhere(
        (line) => line.trim().isNotEmpty,
        orElse: () => 'unknown error',
      )
      .trim();
  return text.length <= 140 ? text : '${text.substring(0, 139)}...';
}

/// Metrics state for the live metrics panel.
///
/// The `models`, `agents`, and `totals` sections are nullable so the panel
/// can tell "the daemon did not report this" (null -> short lowercase note)
/// apart from "the daemon reported nothing" (empty list -> empty message).
class MetricsState {
  final MetricsSnapshot? current;
  final bool isLoading;
  final String? error;
  final List<ModelUsage>? modelUsage;
  final List<AgentUsage>? agentUsage;
  final MetricsTotals? totals;

  /// Wall-clock time of the last successful payload, used for the panel's
  /// 'updated <time>' stamp. Null until the first successful fetch.
  final DateTime? receivedAt;

  /// Review-verdict grades from GET /api/v1/metrics/reviews, keyed by
  /// group_by (the panel renders a table for `model` and one for `judge`).
  /// Null until the first fetch lands; an entry may hold null rows absent
  /// from a degraded payload.
  final Map<String, ReviewGrades?> reviewGrades;

  /// Per-group_by grades FETCH FAILURES, keyed the same way (bughunt
  /// 2026-12-27 E-8). A failed fetch is kept here and rendered as a
  /// failure; the previous code fabricated an empty payload, which the
  /// panel printed as the factual claim 'no reviews recorded in this
  /// window'. An entry is removed when a later fetch succeeds.
  final Map<String, String> reviewGradeErrors;

  /// Model x category review counts from the same endpoint with
  /// `group_by=model_category`. Null until the first fetch lands; a failure
  /// keeps the previous value intact (best-effort, never blanks tiles) and
  /// records the cause in [reviewBreakdownError].
  final List<ReviewBreakdownRow>? reviewBreakdown;

  /// The breakdown fetch FAILURE, if the last attempt failed (delta-audit
  /// D-6, the E-8 class). Without it a failed fetch and a daemon that
  /// reported nothing rendered the same empty placeholder — a factual claim
  /// about data that never landed. Cleared when a later fetch succeeds.
  final String? reviewBreakdownError;

  const MetricsState({
    this.current,
    this.isLoading = false,
    this.error,
    this.modelUsage,
    this.agentUsage,
    this.totals,
    this.receivedAt,
    this.reviewGrades = const {},
    this.reviewGradeErrors = const {},
    this.reviewBreakdown,
    this.reviewBreakdownError,
  });

  MetricsState copyWith({
    MetricsSnapshot? current,
    bool? isLoading,
    Object? error = _unset,
    Object? modelUsage = _unset,
    Object? agentUsage = _unset,
    Object? totals = _unset,
    Object? reviewGrades = _unset,
    Object? reviewGradeErrors = _unset,
    Object? reviewBreakdown = _unset,
    Object? reviewBreakdownError = _unset,
    DateTime? receivedAt,
  }) {
    return MetricsState(
      current: current ?? this.current,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset)
          ? this.error
          : (error is String ? error : null),
      modelUsage: identical(modelUsage, _unset)
          ? this.modelUsage
          : (modelUsage is List<ModelUsage> ? modelUsage : null),
      agentUsage: identical(agentUsage, _unset)
          ? this.agentUsage
          : (agentUsage is List<AgentUsage> ? agentUsage : null),
      totals: identical(totals, _unset)
          ? this.totals
          : (totals is MetricsTotals ? totals : null),
      reviewGrades: identical(reviewGrades, _unset)
          ? this.reviewGrades
          : (reviewGrades is Map<String, ReviewGrades?>
                ? reviewGrades
                : const {}),
      reviewGradeErrors: identical(reviewGradeErrors, _unset)
          ? this.reviewGradeErrors
          : (reviewGradeErrors is Map<String, String>
                ? reviewGradeErrors
                : const {}),
      reviewBreakdown: identical(reviewBreakdown, _unset)
          ? this.reviewBreakdown
          : (reviewBreakdown is List<ReviewBreakdownRow>
                ? reviewBreakdown
                : null),
      reviewBreakdownError: identical(reviewBreakdownError, _unset)
          ? this.reviewBreakdownError
          : (reviewBreakdownError is String ? reviewBreakdownError : null),
      receivedAt: receivedAt ?? this.receivedAt,
    );
  }
}

/// StateNotifier that manages metrics from both HTTP polling and
/// WebSocket updates for live metrics display (Task 19).
class MetricsNotifier extends StateNotifier<MetricsState> {
  MetricsNotifier({required this.sdkClient, required this.websocket})
    : super(const MetricsState(isLoading: true)) {
    _init();
  }

  final SdkApiClient sdkClient;
  final WebSocketService websocket;
  StreamSubscription<Map<String, dynamic>>? _metricsSubscription;
  StreamSubscription<bool>? _connectionSubscription;
  Timer? _pollTimer;
  bool _disposed = false;

  /// Whether a host surface is currently visible. Starts true so direct
  /// readers (and the existing notifier lifecycle tests) keep the original
  /// eager behaviour; [MetricsPanel] calls [setActive] from its
  /// Visibility/lifecycle hooks so leaving the panel stops the poll timer.
  bool _active = true;

  /// True while the 10s HTTP fallback poll timer is armed (test pin).
  @visibleForTesting
  bool get isPollingActive => _pollTimer != null;

  /// Single-flight latch for the live-metrics fetch (rl-polls / delta-audit
  /// D-4): a poll tick that lands while the previous `getLiveMetrics` is
  /// unresolved is DROPPED instead of stacking another request. `_active`
  /// gates *visibility*, not overlap — with `receiveTimeout` at 5 min and a
  /// 10s tick, an unguarded fetch stacks ~30 requests on one wedged socket.
  final PollGuard _fetchGuard = PollGuard();

  /// True while a live-metrics fetch is unresolved (test pin).
  @visibleForTesting
  bool get isFetchInFlight => _fetchGuard.inFlight;

  /// Pause/resume the poll timer and WS subscription. Deactivation keeps the
  /// last payload cached so re-entry paints immediately (issue #357: the
  /// provider is not autoDispose, so an unmounted panel must not keep polling
  /// for the app lifetime). Idempotent.
  void setActive(bool active) {
    if (_disposed || _active == active) return;
    _active = active;
    if (!active) {
      _pollTimer?.cancel();
      _pollTimer = null;
      _metricsSubscription?.cancel();
      _metricsSubscription = null;
      return;
    }
    _fetchMetrics();
    if (websocket.isConnected) {
      _subscribeToMetrics();
    } else {
      _startPolling();
    }
  }

  void _checkMounted() {
    // Guard against using StateNotifier after dispose
    assert(() {
      if (_disposed) {
        throw StateError('MetricsNotifier was used after dispose');
      }
      return true;
    }());
  }

  void _init() {
    // Initial fetch from HTTP
    _fetchMetrics();
    unawaited(fetchReviewGrades(window: kReviewsWindow, groupBy: 'model'));
    unawaited(fetchReviewGrades(window: kReviewsWindow, groupBy: 'judge'));
    unawaited(fetchReviewBreakdown(window: kReviewsWindow));

    // Subscribe to WebSocket metrics updates
    if (websocket.isConnected) {
      _subscribeToMetrics();
    } else {
      // Start polling as fallback if WS not connected yet
      _startPolling();
    }

    // Listen for WS connection state changes
    _connectionSubscription = websocket.connectionStream.listen((connected) {
      if (_disposed || !_active) return;
      if (connected) {
        _pollTimer?.cancel();
        _pollTimer = null;
        _subscribeToMetrics();
      } else {
        _metricsSubscription?.cancel();
        _metricsSubscription = null;
        _startPolling();
      }
    });
  }

  /// Build a fresh state from one payload.
  ///
  /// Every optional section is parsed with absent-aware helpers; a missing
  /// or malformed `models` / `agents` / `totals` leaves that state field
  /// null rather than throwing, so the existing tiles keep rendering.
  MetricsState _stateFromPayload(Map<String, dynamic> data) {
    return MetricsState(
      current: MetricsSnapshot.fromJson(data),
      modelUsage: ModelUsage.parseList(data['models']),
      agentUsage: AgentUsage.parseList(data['agents']),
      totals: MetricsTotals.parse(data['totals']),
      receivedAt: DateTime.now(),
      isLoading: false,
      error: null,
      // Preserve already-fetched review grades: the live payload does not
      // carry them (separate endpoint), so a fresh state must not reset
      // the grades sections back to 'fetching...'.
      reviewGrades: state.reviewGrades,
      reviewGradeErrors: state.reviewGradeErrors,
      reviewBreakdown: state.reviewBreakdown,
      reviewBreakdownError: state.reviewBreakdownError,
    );
  }

  /// One live-metrics fetch behind the single-flight latch: every caller
  /// (init, the 10s fallback tick, [setActive], [refresh]) goes through here
  /// so a stalled request can never be stacked on (delta-audit D-4).
  Future<void> _fetchMetrics() async {
    await _fetchGuard.run(_fetchMetricsOnce);
  }

  Future<void> _fetchMetricsOnce() async {
    try {
      _checkMounted();
      final data = await sdkClient.getLiveMetrics();
      if (_disposed) return;
      final snapshotData = Map<String, dynamic>.from(data);
      if (_disposed) return;
      state = _stateFromPayload(snapshotData);
    } catch (e) {
      if (_disposed) return;
      state = state.copyWith(
        error: 'failed to load metrics: ${_describeFailure(e)}',
        isLoading: false,
      );
    }
  }

  void _subscribeToMetrics() {
    if (_disposed || !_active || _metricsSubscription != null) return;

    _metricsSubscription = websocket.subscribeToMetrics().listen((msg) {
      if (_disposed) return;
      // The websocket subscription filters for type == 'metrics_update'
      // and the message is already flattened by WebSocketService
      try {
        state = _stateFromPayload(msg);
      } catch (e) {
        state = state.copyWith(
          error: 'failed to parse metrics: ${_describeFailure(e)}',
        );
      }
    });
  }

  void _startPolling() {
    _pollTimer?.cancel();
    _pollTimer = null;
    if (_disposed || !_active) return;
    _pollTimer = Timer.periodic(const Duration(seconds: 10), (_) {
      if (_disposed || !_active) return;
      _fetchMetrics();
    });
  }

  /// Refresh metrics manually
  Future<void> refresh() async {
    state = state.copyWith(isLoading: true);
    await _fetchMetrics();
    await fetchReviewGrades(window: kReviewsWindow, groupBy: 'model');
    await fetchReviewGrades(window: kReviewsWindow, groupBy: 'judge');
    await fetchReviewBreakdown(window: kReviewsWindow);
  }

  /// Fetch review-verdict grades for one group_by and merge the decoded
  /// payload into [MetricsState.reviewGrades] under that key. Errors
  /// degrade to an empty-rows entry so the grades section always renders;
  /// they never fail the live-metrics refresh.
  Future<void> fetchReviewGrades({
    String window = kReviewsWindow,
    required String groupBy,
  }) async {
    try {
      _checkMounted();
      final data = await sdkClient.getReviewMetrics(
        window: window,
        groupBy: groupBy,
      );
      if (_disposed) return;
      final decoded = ReviewGrades.fromJson(Map<String, dynamic>.from(data));
      if (_disposed) return;
      state = state.copyWith(
        reviewGrades: {...state.reviewGrades, groupBy: decoded},
        // A success clears any earlier failure for this group_by.
        reviewGradeErrors: {...state.reviewGradeErrors}..remove(groupBy),
      );
    } catch (e) {
      if (_disposed) return;
      // E-8 (bughunt 2026-12-27): keep the FAILURE. Fabricating an empty
      // payload here made the panel state that zero reviews were recorded
      // in the window — a factual claim about a fetch that never landed.
      state = state.copyWith(
        reviewGrades: {...state.reviewGrades}..remove(groupBy),
        reviewGradeErrors: {
          ...state.reviewGradeErrors,
          groupBy: _describeFailure(e),
        },
      );
    }
  }

  /// Fetch the model x category breakdown (same endpoint, `group_by=
  /// model_category`) and store the rows. Best-effort: on failure the
  /// previous value (or null before the first success) is kept, so the
  /// breakdown section never blanks the existing tiles.
  ///
  /// The failure is RECORDED (delta-audit D-6, the E-8 class): swallowing it
  /// made a failed fetch indistinguishable from a daemon that reported no
  /// breakdown rows at all — the panel printed the empty placeholder as a
  /// fact. [fetchReviewGrades] records its failures the same way; this is
  /// the sibling tile for the same window.
  Future<void> fetchReviewBreakdown({String window = kReviewsWindow}) async {
    try {
      _checkMounted();
      final rows = await sdkClient.getReviewBreakdown(window: window);
      if (_disposed) return;
      state = state.copyWith(
        reviewBreakdown: rows,
        // A success clears any earlier failure.
        reviewBreakdownError: null,
      );
    } catch (e) {
      // Degraded: keep whatever rows we had and keep the FAILURE, so the
      // section can say the fetch failed instead of implying "no rows".
      if (_disposed) return;
      state = state.copyWith(reviewBreakdownError: _describeFailure(e));
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _connectionSubscription?.cancel();
    _connectionSubscription = null;
    _metricsSubscription?.cancel();
    _metricsSubscription = null;
    _pollTimer?.cancel();
    _pollTimer = null;
    super.dispose();
  }
}

/// Metrics provider
final metricsProvider = StateNotifierProvider<MetricsNotifier, MetricsState>((
  ref,
) {
  final client = ref.watch(sdkClientProvider);
  final websocket = ref.watch(websocketProvider);
  return MetricsNotifier(sdkClient: client, websocket: websocket);
});
