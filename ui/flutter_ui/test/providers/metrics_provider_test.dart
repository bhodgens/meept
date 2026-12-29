import 'dart:async';
import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/providers/metrics_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';
import 'package:meept_ui/models/api_models.dart';
import '../support/hermetic_sdk_client.dart';

// ===== Mock / Stub Classes =====

/// SDK client whose reads fail the way a dead daemon does.
///
/// [SdkApiClient] uses private `_get`/`_post` helpers that cannot be overridden
/// by subclasses, so this used to "point at a closed port" and rely on the real
/// dio path failing fast. That made the error test depend on real socket
/// timing, and it stopped working at all once the fakes moved onto the hermetic
/// base (2026-12-29): an un-overridden read now answers empty instead of
/// issuing a request. Failures are thrown explicitly here so the error and
/// lifecycle paths stay deterministic - no socket, no clock.
class _FailingSdkClient extends HermeticSdkClient {
  _FailingSdkClient() : super(host: 'localhost', port: 12345);

  SdkApiException _refused() => SdkApiException(
    message: 'connection refused (localhost:12345)',
    statusCode: 503,
  );

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async => throw _refused();

  @override
  Future<Map<String, dynamic>> getReviewMetrics({
    String window = '30d',
    String groupBy = 'model',
  }) async => throw _refused();

  @override
  Future<List<ReviewBreakdownRow>> getReviewBreakdown({
    String window = '30d',
  }) async => throw _refused();
}

/// Holds every live-metrics fetch open until the test resolves it, so a
/// second poll tick lands while the first request is still unresolved — the
/// single-flight pin for delta-audit D-4.
class _HoldingSdkClient extends HermeticSdkClient {
  _HoldingSdkClient() : super(host: 'localhost', port: 12345);

  int liveMetricsCalls = 0;
  final List<Completer<Map<String, dynamic>>> held = [];

  @override
  Future<Map<String, dynamic>> getLiveMetrics() {
    liveMetricsCalls++;
    final c = Completer<Map<String, dynamic>>();
    held.add(c);
    return c.future;
  }

  // The review fetches are separate endpoints; they stay unresolved too so
  // they never resolve the metrics latch indirectly.
  @override
  Future<Map<String, dynamic>> getReviewMetrics({
    String window = '30d',
    String groupBy = 'model',
  }) => Completer<Map<String, dynamic>>().future;

  @override
  Future<List<ReviewBreakdownRow>> getReviewBreakdown({
    String window = '30d',
  }) => Completer<List<ReviewBreakdownRow>>().future;
}

class _TestWebSocket extends WebSocketService {
  _TestWebSocket()
    : _messageController = StreamController<Map<String, dynamic>>.broadcast(
        sync: true,
      ),
      super(host: 'localhost', port: 8081);

  final StreamController<Map<String, dynamic>> _messageController;
  bool _connected = false;
  final List<Map<String, dynamic>> _sentMessages = [];

  @override
  Future<void> connect({String? path}) async {
    _connected = true;
  }

  @override
  void disconnect() {
    _connected = false;
  }

  @override
  void send(Map<String, dynamic> message) {
    _sentMessages.add(message);
  }

  @override
  Stream<Map<String, dynamic>> get messageStream => _messageController.stream;

  @override
  bool get isConnected => _connected;

  List<Map<String, dynamic>> get sentMessages =>
      List.unmodifiable(_sentMessages);

  void pushMessage(Map<String, dynamic> message) {
    _messageController.add(message);
  }
}

void main() {
  group('MetricsNotifier', () {
    test('initially isLoading', () {
      final ws = _TestWebSocket();
      final notifier = MetricsNotifier(
        sdkClient: _FailingSdkClient(),
        websocket: ws,
      );
      expect(notifier.state.isLoading, isTrue);
    });

    test('sets error when fetch fails', () async {
      // Use an SDK client that throws (connection refused to port 12345)
      final client = _FailingSdkClient();
      final ws = _TestWebSocket();
      final notifier = MetricsNotifier(sdkClient: client, websocket: ws);

      // Poll for the async fetch to land instead of a fixed 100ms wait
      // (load-flaky: the connection-refused error can take longer under
      // full-suite load; bughunt 2026-11-19 observation).
      final deadline = DateTime.now().add(const Duration(seconds: 5));
      while (notifier.state.error == null &&
          DateTime.now().isBefore(deadline)) {
        await Future.delayed(const Duration(milliseconds: 20));
      }

      expect(notifier.state.error, isNotNull);
    });

    test('a 10s poll tick landing on an unresolved fetch is dropped '
        '(single-flight, delta-audit D-4)', () {
      fakeAsync((async) {
        final client = _HoldingSdkClient();
        final notifier = MetricsNotifier(
          sdkClient: client,
          websocket: _TestWebSocket(), // disconnected -> 10s poll armed
        );
        async.flushMicrotasks();
        expect(client.liveMetricsCalls, 1, reason: 'initial fetch runs once');
        expect(
          notifier.isFetchInFlight,
          isTrue,
          reason: 'the held fetch must leave the latch engaged',
        );

        // Three poll windows with the request still open: every tick is
        // dropped instead of stacking another GET (unguarded this is 4).
        async.elapse(const Duration(seconds: 30));
        async.flushMicrotasks();
        expect(
          client.liveMetricsCalls,
          1,
          reason: 'ticks must not stack while a fetch is unresolved',
        );
        expect(client.held, hasLength(1));

        // Resolving reopens the latch: the next tick goes through.
        client.held.single.complete(<String, dynamic>{
          'timestamp': '2024-01-01T10:00:00Z',
        });
        async.flushMicrotasks();
        expect(notifier.isFetchInFlight, isFalse);

        async.elapse(const Duration(seconds: 10));
        async.flushMicrotasks();
        expect(
          client.liveMetricsCalls,
          2,
          reason: 'the latch must reopen after the request resolves',
        );

        notifier.dispose();
      });
    });

    test('disposes subscriptions', () {
      final ws = _TestWebSocket();
      final notifier = MetricsNotifier(
        sdkClient: _FailingSdkClient(),
        websocket: ws,
      );

      notifier.dispose();
      // Should not throw
    });
  });

  group('MetricsSnapshot', () {
    test('parses from API response', () {
      final json = {
        'timestamp': '2024-01-01T10:00:00Z',
        'active_agents': 3,
        'requests_per_sec': 2.5,
        'token_usage_rate': 100.0,
        'queue_depth': 5,
        'total_sessions': 10,
        'total_jobs': 20,
        'running_jobs': 2,
        'pending_jobs': 5,
        'version': '1.0.0',
      };

      final snapshot = MetricsSnapshot.fromJson(json);

      expect(snapshot.activeAgents, 3);
      expect(snapshot.queueDepth, 5);
      expect(snapshot.requestsPerSec, 2.5);
      expect(snapshot.version, '1.0.0');
    });

    test('defaults to zero for missing fields', () {
      final json = {'timestamp': '2024-01-01T10:00:00Z'};

      final snapshot = MetricsSnapshot.fromJson(json);

      expect(snapshot.activeAgents, 0);
      expect(snapshot.queueDepth, 0);
      expect(snapshot.requestsPerSec, 0.0);
    });
  });
}
