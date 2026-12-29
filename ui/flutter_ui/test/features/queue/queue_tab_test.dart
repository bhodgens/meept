import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/queue/queue_detail.dart';
import 'package:meept_ui/features/queue/queue_list.dart';
import 'package:meept_ui/features/queue/queue_tab.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

// ===== SdkApiClient stubs =====

Map<String, dynamic> _jobJson({
  String id = 'job-1',
  String state = 'pending',
  String error = '',
  int retryCount = 0,
}) {
  return {
    'id': id,
    'task_id': 'task-1',
    'type': 'one_off',
    'priority': 3,
    'state': state,
    'payload': {'prompt': 'hello world'},
    'max_retries': 3,
    'retry_count': retryCount,
    'error': error,
    'created_at': '2026-10-15T10:00:00Z',
  };
}

/// Client returning a fixed jobs list and stats payload.
///
/// Stats use the Go field-name keys (`ByState`/`DeadCount`) exactly as
/// `*queue.QueueStats` marshals (no json tags on the struct).
class _QueueSdkClient extends HermeticSdkClient {
  final List<Map<String, dynamic>> jobs;

  _QueueSdkClient(this.jobs) : super(host: 'localhost', port: 65450);

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async => jobs;

  @override
  Future<Map<String, dynamic>> getQueueStats() async {
    return {
      'ByState': {'pending': 2, 'processing': 1, 'completed': 5},
      'DeadCount': 0,
    };
  }
}

/// Client that throws on every call.
class _FailingQueueSdkClient extends HermeticSdkClient {
  _FailingQueueSdkClient() : super(host: 'localhost', port: 65451);

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    throw Exception('connection refused');
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async {
    throw Exception('connection refused');
  }
}

/// Minimal SDK stub for the jobProvider fallback poll wired by QueueTab.
class _StubJobSdk extends HermeticSdkClient {
  _StubJobSdk() : super(host: 'localhost', port: 65452);

  int listJobsCalls = 0;

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    listJobsCalls++;
    return const [];
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async => {'queue_depth': 0};
}

/// Disconnected WebSocket stub so JobNotifier arms its 15s fallback poll
/// without opening a real socket.
class _SilentWebSocket extends WebSocketService {
  _SilentWebSocket() : super(host: 'localhost', port: 65452);

  @override
  bool get isConnected => false;

  @override
  Stream<Map<String, dynamic>> subscribeToJobs() =>
      const Stream<Map<String, dynamic>>.empty();
}

Widget _wrap(List<Override> overrides, {Widget child = const QueueTab()}) {
  return ProviderScope(
    overrides: [
      sdkClientProvider.overrideWith((_) => _StubJobSdk()),
      websocketProvider.overrideWith((_) => _SilentWebSocket()),
      ...overrides,
    ],
    child: MaterialApp(home: Scaffold(body: child)),
  );
}

void main() {
  group('QueueTab widget', () {
    testWidgets('renders stats header counts from queue stats', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(_QueueSdkClient([])),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      expect(find.text('depth: 3'), findsOneWidget);
      expect(find.text('pending: 2'), findsOneWidget);
      expect(find.text('processing: 1'), findsOneWidget);
      expect(find.text('completed: 5'), findsOneWidget);
      // Dead count of 0 is hidden, matching the TUI stats panel.
      expect(find.textContaining('dead:'), findsNothing);
    });

    testWidgets('renders jobs list with id, state and retries', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(
              _QueueSdkClient([
                _jobJson(id: 'aaaaaaaaaaaaaaaaaaaaaaaaa', state: 'pending'),
                _jobJson(
                  id: 'job-2',
                  state: 'failed',
                  error: 'boom',
                  retryCount: 2,
                ),
              ]),
            ),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      // Long ids are truncated like the TUI (17 chars + '...').
      expect(find.text('aaaaaaaaaaaaaaaaa...'), findsOneWidget);
      expect(find.text('job-2'), findsOneWidget);
      expect(find.text('pending'), findsWidgets);
      expect(find.text('failed'), findsWidgets);
      expect(find.text('retries: 2/3'), findsOneWidget);
    });

    testWidgets('tapping a job opens the detail pane', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) =>
                QueueViewController(_QueueSdkClient([_jobJson(id: 'job-9')])),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      expect(find.byType(QueueDetail), findsOneWidget);
      expect(find.text('select a job'), findsOneWidget);

      await tester.tap(find.text('job-9'));
      await tester.pumpAndSettle();

      expect(find.text('job-9'), findsNWidgets(2)); // list row + detail title
      expect(find.text('payload'), findsOneWidget);
      expect(find.textContaining('hello world'), findsOneWidget);
    });

    testWidgets('shows empty state when no jobs', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(_QueueSdkClient([])),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      expect(find.byType(QueueList), findsOneWidget);
      expect(find.text('no jobs'), findsOneWidget);
    });

    testWidgets('shows error state when fetch fails', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(_FailingQueueSdkClient()),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      expect(find.textContaining('error:'), findsOneWidget);
    });

    testWidgets('filter chips narrow the jobs list', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(
              _QueueSdkClient([
                _jobJson(id: 'job-p', state: 'pending'),
                _jobJson(id: 'job-f', state: 'failed'),
              ]),
            ),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      expect(find.text('job-p'), findsOneWidget);
      expect(find.text('job-f'), findsOneWidget);

      await tester.tap(find.widgetWithText(ChoiceChip, 'failed'));
      await tester.pumpAndSettle();

      expect(find.text('job-f'), findsOneWidget);
      expect(find.text('job-p'), findsNothing);
    });
  });

  group('QueueTab job polling lifecycle (FQ-12)', () {
    testWidgets('mount activates the jobProvider poll and dispose pauses it', (
      tester,
    ) async {
      final sdk = _StubJobSdk();
      late JobNotifier notifier;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sdkClientProvider.overrideWith((_) => sdk),
            websocketProvider.overrideWith((_) => _SilentWebSocket()),
            jobProvider.overrideWith((_) {
              notifier = JobNotifier(
                sdkClient: sdk,
                websocket: _SilentWebSocket(),
              );
              return notifier;
            }),
            queueViewProvider.overrideWith(
              (ref) => QueueViewController(_QueueSdkClient([])),
            ),
          ],
          child: const MaterialApp(home: Scaffold(body: QueueTab())),
        ),
      );
      await tester.pump();
      expect(notifier.isPollingActive, isTrue);
      expect(sdk.listJobsCalls, 1);

      await tester.pumpWidget(const SizedBox.shrink());
      expect(notifier.isPollingActive, isFalse);

      await tester.pump(const Duration(seconds: 45));
      expect(
        sdk.listJobsCalls,
        1,
        reason: 'a disposed host must not tick the 15s fallback poll',
      );
    });

    testWidgets('hidden Visibility host stays paused; reveal resumes polling', (
      tester,
    ) async {
      final sdk = _StubJobSdk();
      late JobNotifier notifier;
      final visible = ValueNotifier<bool>(false);
      addTearDown(visible.dispose);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sdkClientProvider.overrideWith((_) => sdk),
            websocketProvider.overrideWith((_) => _SilentWebSocket()),
            jobProvider.overrideWith((_) {
              notifier = JobNotifier(
                sdkClient: sdk,
                websocket: _SilentWebSocket(),
              );
              return notifier;
            }),
            queueViewProvider.overrideWith(
              (ref) => QueueViewController(_QueueSdkClient([])),
            ),
          ],
          child: MaterialApp(
            home: Scaffold(
              body: ValueListenableBuilder<bool>(
                valueListenable: visible,
                builder: (_, value, __) => Visibility(
                  visible: value,
                  maintainState: true,
                  child: const QueueTab(),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(notifier.isPollingActive, isFalse);
      final callsWhileHidden = sdk.listJobsCalls;
      expect(callsWhileHidden, 1, reason: 'only the construction load ran');

      await tester.pump(const Duration(seconds: 45));
      expect(
        sdk.listJobsCalls,
        callsWhileHidden,
        reason: 'hidden host must not tick the 15s fallback poll',
      );

      visible.value = true;
      await tester.pump();
      await tester.pump();
      expect(notifier.isPollingActive, isTrue);
      expect(sdk.listJobsCalls, greaterThan(callsWhileHidden));
      final callsOnReveal = sdk.listJobsCalls;

      await tester.pump(const Duration(seconds: 15));
      expect(sdk.listJobsCalls, callsOnReveal + 1);
    });
  });

  group('QueueJobView parsing', () {
    test('priority names map like the TUI', () {
      expect(
        QueueJobView.fromJson(_jobJson()..['priority'] = 1).priorityName,
        'low',
      );
      expect(
        QueueJobView.fromJson(_jobJson()..['priority'] = 4).priorityName,
        'urgent',
      );
      expect(
        QueueJobView.fromJson(_jobJson()..['priority'] = 9).priorityName,
        '9',
      );
    });

    test('long ids truncate to the TUI column width', () {
      final job = QueueJobView.fromJson(
        _jobJson(id: '0123456789012345678901234'),
      );
      expect(job.shortId, '01234567890123456...');
      expect(job.shortId.length, 20);
    });
  });
}
