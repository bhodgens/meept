import 'dart:async';

import 'package:flutter/foundation.dart' show visibleForTesting;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../core/poll_guard.dart';
import '../models/api_models.dart';
import '../services/sdk_client.dart';
import 'providers.dart';
import '../services/websocket_service.dart';

const _unset = Object();

/// Job update state - contains the latest job updates from the queue
/// (Task 20: Job queue updates)
class JobState {
  final List<JobUpdate> updates;
  final bool isLoading;
  final String? error;
  final int? queueDepth;

  const JobState({
    this.updates = const [],
    this.isLoading = false,
    this.error,
    this.queueDepth,
  });

  JobState copyWith({
    List<JobUpdate>? updates,
    bool? isLoading,
    Object? error = _unset,
    int? queueDepth,
  }) {
    return JobState(
      updates: updates ?? this.updates,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
      queueDepth: queueDepth ?? this.queueDepth,
    );
  }
}

/// Represents a real-time job update from the WebSocket stream
class JobUpdate {
  final String jobId;
  final String type;
  final String status;
  final String? agentId;
  final DateTime timestamp;

  const JobUpdate({
    required this.jobId,
    required this.type,
    required this.status,
    this.agentId,
    required this.timestamp,
  });

  factory JobUpdate.fromJson(Map<String, dynamic> json) {
    final ts = json['timestamp'];
    return JobUpdate(
      jobId: json['job_id'] as String? ?? json['id'] as String? ?? '',
      type: json['type'] as String? ?? '',
      status: json['status'] as String? ?? '',
      agentId: json['agent_id'] as String?,
      timestamp: ts != null
          ? (ts is String
                ? DateTime.parse(ts)
                : DateTime.fromMillisecondsSinceEpoch((ts as num).toInt()))
          : DateTime.now(),
    );
  }
}

/// StateNotifier that manages job queue state via HTTP polling and
/// WebSocket real-time updates (Task 20).
class JobNotifier extends StateNotifier<JobState> {
  JobNotifier({required this.sdkClient, required this.websocket})
    : super(const JobState(isLoading: true)) {
    _init();
  }

  final SdkApiClient sdkClient;
  final WebSocketService websocket;
  StreamSubscription<Map<String, dynamic>>? _jobsSubscription;
  StreamSubscription<bool>? _connectionSubscription;
  Timer? _pollTimer;
  int _fetchGeneration = 0;
  bool _disposed = false;

  /// Visibility gate (FQ-12): starts true so existing direct readers keep the
  /// eager behaviour; a host surface calls [setActive] from its lifecycle so a
  /// hidden queue stops the 15s fallback poll.
  bool _active = true;

  /// True while the 15s HTTP fallback poll timer is armed (test pin).
  @visibleForTesting
  bool get isPollingActive => _pollTimer != null;

  /// Single-flight latch for the REST fetch (delta-audit D-5): a poll tick
  /// that lands while the previous listJobs is unresolved is DROPPED.
  /// [_fetchGeneration] only discards a STALE RESULT — it never stopped the
  /// request from being issued, so at a 15s cadence with a 5 min receive
  /// timeout one wedged socket stacked ~20 listJobs calls.
  final PollGuard _fetchGuard = PollGuard();

  /// True while a jobs fetch is unresolved (test pin).
  @visibleForTesting
  bool get isFetchInFlight => _fetchGuard.inFlight;

  /// Pause/resume the 15s fallback poll (FQ-12). Deactivation cancels the
  /// timer but keeps the WS subscription and cached state; activation
  /// refreshes immediately and re-arms the fallback cadence when disconnected.
  /// Idempotent.
  void setActive(bool active) {
    if (_disposed || _active == active) return;
    _active = active;
    if (!active) {
      _pollTimer?.cancel();
      _pollTimer = null;
      return;
    }
    _fetchJobs();
    if (websocket.isConnected) {
      _subscribeToJobs();
    } else {
      _startPolling();
    }
  }

  void _init() {
    _fetchJobs();

    if (websocket.isConnected) {
      _subscribeToJobs();
    } else {
      _startPolling();
    }

    _connectionSubscription = websocket.connectionStream.listen((connected) {
      if (connected) {
        _pollTimer?.cancel();
        _pollTimer = null;
        _subscribeToJobs();
      } else {
        _jobsSubscription?.cancel();
        _jobsSubscription = null;
        if (_active) _startPolling();
      }
    });
  }

  /// One REST fetch behind the single-flight latch. The generation bump lives
  /// INSIDE the guarded body: a dropped tick must not bump the generation,
  /// or it would discard the result of the request that is still in flight.
  Future<void> _fetchJobs() async {
    await _fetchGuard.run(_fetchJobsOnce);
  }

  Future<void> _fetchJobsOnce() async {
    final gen = ++_fetchGeneration;
    try {
      // SdkApiClient.listJobs returns the raw `jobs` array — callers
      // deserialize each entry via Job.fromJson because the OpenAPI spec
      // leaves the Job entity untyped.
      final rawJobs = await sdkClient.listJobs();
      final jobs = rawJobs.map((j) => Job.fromJson(j)).toList(growable: false);

      // Stats fetch is non-fatal; keep last known queueDepth on failure.
      int? depth;
      try {
        final stats = await sdkClient.getQueueStats();
        depth = stats['queue_depth'] as int? ?? stats['depth'] as int? ?? 0;
      } catch (_) {
        // Stats fetch is non-fatal; keep last known queueDepth.
      }

      if (_disposed || gen != _fetchGeneration) return;
      state = state.copyWith(
        updates: jobs
            .map(
              (j) => JobUpdate(
                jobId: j.id,
                type: j.type,
                status: j.status,
                agentId: j.agentId,
                timestamp: j.createdAt,
              ),
            )
            .toList(),
        queueDepth: depth ?? state.queueDepth,
        isLoading: false,
        error: null,
      );
    } catch (e) {
      if (_disposed || gen != _fetchGeneration) return;
      state = state.copyWith(
        error: 'Failed to load jobs: ${e.toString()}',
        isLoading: false,
      );
    }
  }

  void _subscribeToJobs() {
    if (_jobsSubscription != null) return;

    _jobsSubscription = websocket.subscribeToJobs().listen((msg) {
      if (_disposed) return;
      try {
        final update = JobUpdate.fromJson(msg);

        // Prepend new update to the front of the list, keeping max 50
        final newUpdates = [update, ...state.updates];
        if (newUpdates.length > 50) {
          state = state.copyWith(
            updates: newUpdates.sublist(0, 50),
            error: null,
          );
        } else {
          state = state.copyWith(updates: newUpdates, error: null);
        }

        // Update queue depth if present
        if (msg['queue_depth'] != null) {
          final depth = (msg['queue_depth'] as num).toInt();
          state = state.copyWith(queueDepth: depth);
        }
      } catch (e) {
        state = state.copyWith(
          error: 'Failed to parse job update: ${e.toString()}',
        );
      }
    });
  }

  void _startPolling() {
    _pollTimer?.cancel();
    _pollTimer = null;
    if (_disposed || !_active) return;
    _pollTimer = Timer.periodic(const Duration(seconds: 15), (_) {
      if (!_active) return;
      _fetchJobs();
    });
  }

  Future<void> refresh() async {
    state = state.copyWith(isLoading: true);
    await _fetchJobs();
  }

  @override
  void dispose() {
    _disposed = true;
    _connectionSubscription?.cancel();
    _connectionSubscription = null;
    _jobsSubscription?.cancel();
    _jobsSubscription = null;
    _pollTimer?.cancel();
    _pollTimer = null;
    super.dispose();
  }
}

/// Job queue provider
final jobProvider = StateNotifierProvider<JobNotifier, JobState>((ref) {
  final client = ref.watch(sdkClientProvider);
  final websocket = ref.watch(websocketProvider);
  return JobNotifier(sdkClient: client, websocket: websocket);
});
