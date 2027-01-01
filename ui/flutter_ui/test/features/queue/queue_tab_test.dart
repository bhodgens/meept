import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/queue/queue_detail.dart';
import 'package:meept_ui/features/queue/queue_list.dart';
import 'package:meept_ui/features/queue/queue_tab.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart' show SdkApiException;
import 'package:meept_ui/services/websocket_service.dart';

import '../../support/hermetic_sdk_client.dart';

// ===== SdkApiClient stubs =====

Map<String, dynamic> _jobJson({
  String id = 'job-1',
  String state = 'pending',
  String error = '',
  int retryCount = 0,
  String agentId = '',
  String claimedBy = '',
}) {
  return {
    'id': id,
    'task_id': 'task-1',
    'agent_id': agentId,
    'type': 'one_off',
    'priority': 3,
    'state': state,
    'payload': {'prompt': 'hello world'},
    'max_retries': 3,
    'retry_count': retryCount,
    'error': error,
    'claimed_by': claimedBy,
    'created_at': '2026-10-15T10:00:00Z',
  };
}

/// Client returning a fixed jobs list and stats payload.
///
/// Stats use the Go field-name keys (`ByState`/`DeadCount`) exactly as
/// `*queue.QueueStats` marshals (no json tags on the struct).
class _QueueSdkClient extends HermeticSdkClient {
  final List<Map<String, dynamic>> jobs;

  /// Every write the surface fired, in order (`retry:<id>`, `fail:<id>`,
  /// `enqueue:<prompt>`), so a test can prove the buttons reach the wire.
  final List<String> writes = [];
  int listJobsCalls = 0;

  _QueueSdkClient(this.jobs) : super(host: 'localhost', port: 65450);

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    listJobsCalls++;
    return jobs;
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async => {
    'ByState': {'pending': 2, 'processing': 1, 'completed': 5},
    'DeadCount': 0,
  };

  @override
  Future<Map<String, dynamic>> enqueueQueueJob({
    required String type,
    required String prompt,
    String? taskId,
    String? sessionId,
    int? priority,
  }) async {
    writes.add('enqueue:$type:$prompt');
    return const {};
  }

  @override
  Future<void> retryQueueJob(String jobId) async => writes.add('retry:$jobId');

  @override
  Future<void> failQueueJob(String jobId, {required String error}) async =>
      writes.add('fail:$jobId:$error');
}

/// Client that throws on every call.
class _FailingQueueSdkClient extends HermeticSdkClient {
  _FailingQueueSdkClient() : super(host: 'localhost', port: 65451);

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    throw SdkApiException(message: 'queue store unavailable', statusCode: 500);
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async {
    throw SdkApiException(message: 'queue store unavailable', statusCode: 500);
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

/// The rendered value of one topbar pill, or null when the pill is absent.
String? _pillValue(WidgetTester tester, String slug) {
  final finder = find.byKey(ValueKey('surface-pill-value-$slug'));
  if (finder.evaluate().isEmpty) return null;
  return tester.widget<Text>(finder).data;
}

void main() {
  group('QueueTab widget', () {
    testWidgets('renders the topbar pills from queue stats', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(_QueueSdkClient([])),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      // Shared topbar: eyebrow + title.
      expect(find.byKey(const ValueKey('surface-topbar')), findsOneWidget);
      expect(find.text('RAIL › QUEUE'), findsOneWidget);
      expect(find.text('job queue'), findsOneWidget);

      // The stats band became topbar pills. depth folds pending+claimed+
      // processing (2+1), running is claimed+processing (1), done is the
      // cumulative completed count.
      expect(_pillValue(tester, 'depth'), '3');
      expect(_pillValue(tester, 'running'), '1');
      expect(_pillValue(tester, 'pending'), '2');
      expect(_pillValue(tester, 'done'), '5');
      expect(_pillValue(tester, 'failed'), '0');
      // Dead count of 0 renders no pill (TUI parity).
      expect(find.text('dead'), findsNothing);
    });

    testWidgets('renders jobs list with id, state and attempts', (
      tester,
    ) async {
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
      // State is never colour-only: the word sits beside the dot.
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('queue-row-aaaaaaaaaaaaaaaaaaaaaaaaa')),
          matching: find.text('pending'),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('queue-row-job-2')),
          matching: find.text('failed'),
        ),
        findsOneWidget,
      );
      // Attempts live in their own column (`n/m`, no `retries:` prefix).
      expect(
        find.byKey(const ValueKey('queue-row-attempts-job-2')),
        findsOneWidget,
      );
      expect(find.text('2/3'), findsOneWidget);
      expect(find.text('0/3'), findsOneWidget);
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

      expect(find.text('select a job'), findsNothing);
      // The detail header renders `id · kind`.
      expect(find.text('job-9 · one_off'), findsOneWidget);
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
      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);
      expect(find.text('no jobs'), findsOneWidget);
      // Nothing to escape to: no "show all" on a genuinely empty queue.
      expect(find.text('show all'), findsNothing);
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

      expect(find.textContaining('failed to load queue'), findsOneWidget);
      // C-03: the error line goes through surfaceErrorLine — no exception
      // class name and no HTTP suffix.
      final line = tester
          .widget<Text>(
            find.descendant(
              of: find.byKey(const ValueKey('queue-error')),
              matching: find.byType(Text),
            ),
          )
          .data!;
      expect(line, 'failed to load queue: queue store unavailable');
      expect(line.contains('SdkApiException'), isFalse);
      expect(line.contains('HTTP'), isFalse);
      // A failed load never reads as an empty queue.
      expect(find.text('no jobs'), findsNothing);
    });

    testWidgets('the displayed queue rows refresh on the 15s visibility-gated '
        'cadence (C-07)', (tester) async {
      final queueClient = _QueueSdkClient([_jobJson(id: 'job-poll')]);
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(queueClient),
          ),
        ]),
      );
      await tester.pumpAndSettle();
      final initial = queueClient.listJobsCalls;
      expect(initial, greaterThanOrEqualTo(1));

      await tester.pump(const Duration(seconds: 15));
      await tester.pump();
      expect(
        queueClient.listJobsCalls,
        greaterThan(initial),
        reason: 'the rows the surface renders must poll, not just jobProvider',
      );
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

      // The chips moved into the shared filter strip.
      await tester.tap(find.byKey(const ValueKey('surface-chip-failed')));
      await tester.pumpAndSettle();

      expect(find.text('job-f'), findsOneWidget);
      expect(find.text('job-p'), findsNothing);
    });

    testWidgets('search narrows by id, kind and agent', (tester) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(
              _QueueSdkClient([
                _jobJson(id: 'job-alpha', state: 'pending'),
                _jobJson(
                  id: 'job-beta',
                  state: 'pending',
                  agentId: 'deploy-lane',
                ),
              ]),
            ),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'deploy',
      );
      await tester.pumpAndSettle();

      // Matched on the agent column, not the id.
      expect(find.text('job-beta'), findsOneWidget);
      expect(find.text('job-alpha'), findsNothing);
    });

    testWidgets('empty filter offers the inline show-all escape', (
      tester,
    ) async {
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith(
            (ref) => QueueViewController(
              _QueueSdkClient([_jobJson(id: 'job-p', state: 'pending')]),
            ),
          ),
        ]),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const ValueKey('surface-chip-failed')));
      await tester.pumpAndSettle();

      expect(find.text('no jobs match this filter'), findsOneWidget);
      expect(find.text('show all'), findsOneWidget);

      await tester.tap(find.text('show all'));
      await tester.pumpAndSettle();

      expect(find.text('job-p'), findsOneWidget);
      expect(find.text('no jobs match this filter'), findsNothing);
    });

    testWidgets('+ enqueue posts the prompt to the queue', (tester) async {
      final sdk = _QueueSdkClient([]);
      await tester.pumpWidget(
        _wrap([
          queueViewProvider.overrideWith((ref) => QueueViewController(sdk)),
        ]),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const ValueKey('surface-topbar-action')));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('queue-enqueue-dialog')),
        findsOneWidget,
      );

      await tester.enterText(
        find.byKey(const ValueKey('queue-enqueue-prompt')),
        'summarize the inbox',
      );
      await tester.tap(find.byKey(const ValueKey('queue-enqueue-submit')));
      await tester.pumpAndSettle();

      expect(sdk.writes, ['enqueue:one_off:summarize the inbox']);
    });
  });

  group('QueueTab polling lifecycle (FQ-12/R2-18)', () {
    testWidgets('mount polls queueViewProvider and dispose pauses the poll', (
      tester,
    ) async {
      final queueClient = _QueueSdkClient([_jobJson(id: 'job-poll')]);
      var jobProviderRead = false;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sdkClientProvider.overrideWith((_) => _StubJobSdk()),
            websocketProvider.overrideWith((_) => _SilentWebSocket()),
            jobProvider.overrideWith((_) {
              jobProviderRead = true;
              return JobNotifier(
                sdkClient: _StubJobSdk(),
                websocket: _SilentWebSocket(),
              );
            }),
            queueViewProvider.overrideWith(
              (ref) => QueueViewController(queueClient),
            ),
          ],
          child: const MaterialApp(home: Scaffold(body: QueueTab())),
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(
        jobProviderRead,
        isFalse,
        reason: 'R2-18: the unread jobProvider poll must not be activated',
      );
      final initial = queueClient.listJobsCalls;
      expect(initial, greaterThanOrEqualTo(1));

      await tester.pump(const Duration(seconds: 15));
      await tester.pump();
      expect(queueClient.listJobsCalls, greaterThan(initial));
      final afterTick = queueClient.listJobsCalls;

      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump(const Duration(seconds: 45));
      expect(
        queueClient.listJobsCalls,
        afterTick,
        reason: 'a disposed host must not tick the 15s poll',
      );
    });

    testWidgets('hidden Visibility host stays paused; reveal resumes polling', (
      tester,
    ) async {
      final queueClient = _QueueSdkClient([]);
      var jobProviderRead = false;
      final visible = ValueNotifier<bool>(false);
      addTearDown(visible.dispose);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sdkClientProvider.overrideWith((_) => _StubJobSdk()),
            websocketProvider.overrideWith((_) => _SilentWebSocket()),
            jobProvider.overrideWith((_) {
              jobProviderRead = true;
              return JobNotifier(
                sdkClient: _StubJobSdk(),
                websocket: _SilentWebSocket(),
              );
            }),
            queueViewProvider.overrideWith(
              (ref) => QueueViewController(queueClient),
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
      expect(jobProviderRead, isFalse);
      final callsWhileHidden = queueClient.listJobsCalls;
      expect(callsWhileHidden, 1, reason: 'only the construction load ran');

      await tester.pump(const Duration(seconds: 45));
      expect(
        queueClient.listJobsCalls,
        callsWhileHidden,
        reason: 'hidden host must not tick the 15s poll',
      );

      visible.value = true;
      await tester.pump();
      await tester.pump();
      expect(queueClient.listJobsCalls, greaterThan(callsWhileHidden));
      final callsOnReveal = queueClient.listJobsCalls;

      await tester.pump(const Duration(seconds: 15));
      expect(queueClient.listJobsCalls, callsOnReveal + 1);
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

    test('dead jobs read as a two-word state and are terminal', () {
      final job = QueueJobView.fromJson(_jobJson(state: 'dead'));
      expect(job.stateWord, 'dead letter');
      expect(job.isTerminal, isTrue);
    });
  });
}
