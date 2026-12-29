import 'dart:async';
import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/providers/job_provider.dart';
import 'package:meept_ui/services/websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

/// Stub SDK client counting the queue fallback poll's REST calls.
class _StubJobsSdk extends HermeticSdkClient {
  _StubJobsSdk() : super(host: 'localhost', port: 8081);

  int listJobsCalls = 0;

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    listJobsCalls++;
    return const [];
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async => {'queue_depth': 0};
}

/// Holds every listJobs call open until the test resolves it — the
/// single-flight pin for delta-audit D-5.
class _HoldingJobsSdk extends HermeticSdkClient {
  _HoldingJobsSdk() : super(host: 'localhost', port: 8081);

  int listJobsCalls = 0;
  final List<Completer<List<Map<String, dynamic>>>> held = [];

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) {
    listJobsCalls++;
    final c = Completer<List<Map<String, dynamic>>>();
    held.add(c);
    return c.future;
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async => {'queue_depth': 0};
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
  bool _testJobsSubscribed = false;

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

  @override
  Stream<Map<String, dynamic>> subscribeToJobs() {
    if (!_testJobsSubscribed) {
      send({'type': 'subscribe', 'channel': 'jobs'});
      _testJobsSubscribed = true;
    }
    return _messageController.stream.where((m) => m['type'] == 'job_update');
  }
}

void main() {
  group('JobUpdate', () {
    test('parses from JSON', () {
      final json = {
        'job_id': 'job-123',
        'type': 'agent.chat',
        'status': 'running',
        'agent_id': 'coder',
        'timestamp': '2024-01-01T10:00:00Z',
      };

      final update = JobUpdate.fromJson(json);

      expect(update.jobId, 'job-123');
      expect(update.status, 'running');
      expect(update.agentId, 'coder');
    });

    test('handles missing fields gracefully', () {
      final json = <String, dynamic>{};

      final update = JobUpdate.fromJson(json);

      expect(update.jobId, '');
      expect(update.status, '');
    });

    test('maps id field to jobId', () {
      final json = {'id': 'job-456', 'status': 'completed'};

      final update = JobUpdate.fromJson(json);

      expect(update.jobId, 'job-456');
    });
  });

  group('JobNotifier WebSocket subscription', () {
    test('subscribeToJobs sends correct subscribe message', () {
      final ws = _TestWebSocket();

      ws.subscribeToJobs();

      // Expect a subscribe message for jobs channel
      expect(
        ws.sentMessages,
        anyElement(equals({'type': 'subscribe', 'channel': 'jobs'})),
      );
    });

    test('JobUpdate receives messages from WS stream', () {
      final ws = _TestWebSocket();
      final jobsStream = ws.subscribeToJobs();
      final received = <JobUpdate>[];

      final sub = jobsStream.listen((msg) {
        received.add(JobUpdate.fromJson(msg));
      });

      // Push a job update message (already flattened by WebSocketService)
      ws.pushMessage(<String, dynamic>{
        'type': 'job_update',
        'job_id': 'job-1',
        'job_type': 'agent.chat',
        'status': 'running',
        'timestamp': DateTime.now().toIso8601String(),
      });

      expect(received, hasLength(1));
      expect(received[0].jobId, 'job-1');
      expect(received[0].status, 'running');

      sub.cancel();
    });

    test('fallback poll pauses when the host surface is hidden (FQ-12)', () {
      fakeAsync((async) {
        final client = _StubJobsSdk();
        final ws = _TestWebSocket(); // disconnected -> fallback poll armed
        final notifier = JobNotifier(sdkClient: client, websocket: ws);
        async.flushMicrotasks();
        expect(client.listJobsCalls, 1, reason: 'initial load runs once');
        expect(notifier.isPollingActive, isTrue);

        notifier.setActive(false);
        expect(notifier.isPollingActive, isFalse);
        async.elapse(const Duration(seconds: 60));
        async.flushMicrotasks();
        expect(
          client.listJobsCalls,
          1,
          reason: 'hidden surface must not tick the 15s fallback poll',
        );

        notifier.dispose();
      });
    });

    test('a 15s fallback tick landing on an unresolved listJobs is dropped '
        '(single-flight, delta-audit D-5)', () {
      fakeAsync((async) {
        final client = _HoldingJobsSdk();
        final ws = _TestWebSocket(); // disconnected -> fallback poll armed
        final notifier = JobNotifier(sdkClient: client, websocket: ws);
        async.flushMicrotasks();
        expect(client.listJobsCalls, 1, reason: 'initial load runs once');
        expect(
          notifier.isFetchInFlight,
          isTrue,
          reason: 'the held fetch must leave the latch engaged',
        );

        // Three cadence windows with the request still open: the generation
        // guard alone discards the RESULT but still issues the request, so
        // unguarded this is 4 calls.
        async.elapse(const Duration(seconds: 45));
        async.flushMicrotasks();
        expect(
          client.listJobsCalls,
          1,
          reason: 'ticks must not stack while a fetch is unresolved',
        );
        expect(client.held, hasLength(1));

        // Resolving reopens the latch: the next tick goes through.
        client.held.single.complete(const []);
        async.flushMicrotasks();
        expect(notifier.isFetchInFlight, isFalse);

        async.elapse(const Duration(seconds: 15));
        async.flushMicrotasks();
        expect(
          client.listJobsCalls,
          2,
          reason: 'the latch must reopen after the request resolves',
        );

        notifier.dispose();
      });
    });

    test(
      're-entry refreshes immediately and resumes the 15s cadence (FQ-12)',
      () {
        fakeAsync((async) {
          final client = _StubJobsSdk();
          final ws = _TestWebSocket();
          final notifier = JobNotifier(sdkClient: client, websocket: ws);
          async.flushMicrotasks();
          expect(client.listJobsCalls, 1);

          notifier.setActive(false);
          async.elapse(const Duration(seconds: 45));
          async.flushMicrotasks();
          expect(client.listJobsCalls, 1);

          notifier.setActive(true);
          async.flushMicrotasks();
          expect(
            client.listJobsCalls,
            2,
            reason: 'activation refreshes immediately',
          );
          expect(notifier.isPollingActive, isTrue);

          async.elapse(const Duration(seconds: 15));
          async.flushMicrotasks();
          expect(client.listJobsCalls, 3, reason: 'poll cadence resumes');

          notifier.dispose();
        });
      },
    );

    test('messages without job_update type are filtered out', () {
      final ws = _TestWebSocket();
      final jobsStream = ws.subscribeToJobs();
      final received = <JobUpdate>[];

      final sub = jobsStream.listen((msg) {
        received.add(JobUpdate.fromJson(msg));
      });

      ws.pushMessage({
        'type': 'chat_message',
        'role': 'assistant',
        'content': 'hello',
      });

      // Should still be empty because type is 'chat_message'
      expect(received, isEmpty);

      sub.cancel();
    });
  });
}
