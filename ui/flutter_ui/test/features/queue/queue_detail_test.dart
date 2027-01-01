import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/queue/queue_detail.dart';
import 'package:meept_ui/features/queue/queue_tab.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../support/hermetic_sdk_client.dart';

/// Detail-pane contract: the pane retargets off the row click, the attempts
/// column never wraps, retry is one click, cancel asks first, and the failure
/// block is bounded.

Map<String, dynamic> _job({
  required String id,
  String state = 'pending',
  String type = 'agent.turn',
  String agentId = 'deploy-lane',
  int retryCount = 0,
  int maxRetries = 3,
  String error = '',
  String taskId = 'task-20261229-0041',
  Map<String, dynamic>? payload,
}) => {
  'id': id,
  'task_id': taskId,
  'agent_id': agentId,
  'type': type,
  'priority': 3,
  'state': state,
  'retry_count': retryCount,
  'max_retries': maxRetries,
  'error': error,
  'created_at': '2026-12-30T10:00:00Z',
  'updated_at': '2026-12-30T10:04:00Z',
  'payload': payload ?? {'prompt': 'do the thing'},
};

class _DetailSdk extends HermeticSdkClient {
  _DetailSdk(this.jobs) : super(host: 'localhost', port: 65460);

  final List<Map<String, dynamic>> jobs;
  final List<String> writes = [];

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async => jobs;

  @override
  Future<Map<String, dynamic>> getQueueStats() async => {
    'ByState': {'pending': 1},
    'DeadCount': 0,
  };

  @override
  Future<void> retryQueueJob(String jobId) async => writes.add('retry:$jobId');

  @override
  Future<void> failQueueJob(String jobId, {required String error}) async =>
      writes.add('fail:$jobId:$error');
}

class _SilentWebSocket extends WebSocketService {
  _SilentWebSocket() : super(host: 'localhost', port: 65460);

  @override
  bool get isConnected => false;

  @override
  Stream<Map<String, dynamic>> subscribeToJobs() =>
      const Stream<Map<String, dynamic>>.empty();
}

Widget _wrap(_DetailSdk sdk, Widget child) => ProviderScope(
  overrides: [
    sdkClientProvider.overrideWith((_) => sdk),
    websocketProvider.overrideWith((_) => _SilentWebSocket()),
  ],
  child: MaterialApp(home: Scaffold(body: child)),
);

/// Pump the full surface at a desktop size (master + detail).
Future<void> _pumpSurface(WidgetTester tester, _DetailSdk sdk) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(_wrap(sdk, const QueueTab()));
  await tester.pumpAndSettle();
}

Future<void> _pumpDetail(
  WidgetTester tester,
  _DetailSdk sdk,
  QueueJobView job, {
  double width = 470,
}) async {
  await tester.pumpWidget(
    _wrap(
      sdk,
      Align(
        alignment: Alignment.topLeft,
        child: SizedBox(
          width: width,
          height: 900,
          child: QueueDetail(selected: job),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  group('queue detail pane', () {
    testWidgets('a row click retargets the detail', (tester) async {
      final sdk = _DetailSdk([
        _job(id: 'job-alpha', type: 'agent.turn'),
        _job(id: 'job-beta', type: 'intake.poll', agentId: 'scheduler'),
      ]);
      await _pumpSurface(tester, sdk);

      expect(find.text('select a job'), findsOneWidget);

      await tester.tap(find.text('job-alpha'));
      await tester.pumpAndSettle();
      expect(find.text('job-alpha · agent.turn'), findsOneWidget);
      expect(find.text('job-beta · intake.poll'), findsNothing);

      // The second row retargets the SAME pane (no replacing navigation).
      await tester.tap(find.text('job-beta'));
      await tester.pumpAndSettle();
      expect(find.text('job-beta · intake.poll'), findsOneWidget);
      expect(find.text('job-alpha · agent.turn'), findsNothing);
      expect(find.byType(QueueDetail), findsOneWidget);
    });

    testWidgets('the attempts column is a fixed, single-line column', (
      tester,
    ) async {
      final sdk = _DetailSdk([
        _job(
          id: 'job-retried',
          state: 'failed',
          retryCount: 12,
          maxRetries: 12,
        ),
      ]);
      await _pumpSurface(tester, sdk);

      final attempts = tester.widget<Text>(
        find.byKey(const ValueKey('queue-row-attempts-job-retried')),
      );
      expect(attempts.data, '12/12');
      // Its own column that never wraps or reflows.
      expect(attempts.maxLines, 1);
      expect(attempts.softWrap, isFalse);
      expect(attempts.textAlign, TextAlign.right);
      // The column keeps the whole `12/12` on one rendered line.
      final size = tester.getSize(
        find.byKey(const ValueKey('queue-row-attempts-job-retried')),
      );
      expect(size.height, lessThan(20));
      expect(tester.takeException(), isNull);
    });

    testWidgets('retry is one click and reaches the controller', (
      tester,
    ) async {
      final sdk = _DetailSdk([
        _job(id: 'job-failed', state: 'failed', retryCount: 2, error: 'boom'),
      ]);
      await _pumpSurface(tester, sdk);
      await tester.tap(find.text('job-failed'));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const ValueKey('queue-action-retry')));
      await tester.pumpAndSettle();

      expect(sdk.writes, ['retry:job-failed']);
      // Reversible: no confirm dialog stood in the way.
      expect(find.byKey(const ValueKey('queue-cancel-dialog')), findsNothing);
    });

    testWidgets('cancel asks first, then calls the controller', (tester) async {
      final sdk = _DetailSdk([_job(id: 'job-running', state: 'processing')]);
      await _pumpSurface(tester, sdk);
      await tester.tap(find.text('job-running'));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const ValueKey('queue-action-cancel')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('queue-cancel-dialog')), findsOneWidget);

      // Dismissing writes nothing.
      await tester.tap(find.byKey(const ValueKey('queue-cancel-dismiss')));
      await tester.pumpAndSettle();
      expect(sdk.writes, isEmpty);

      // Confirming writes the fail (the queue's only terminating verb).
      await tester.tap(find.byKey(const ValueKey('queue-action-cancel')));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('queue-cancel-confirm')));
      await tester.pumpAndSettle();
      expect(sdk.writes, ['fail:job-running:cancelled from queue surface']);
    });

    testWidgets('the row kebab offers retry and cancel for live jobs only', (
      tester,
    ) async {
      final sdk = _DetailSdk([
        _job(id: 'job-done', state: 'completed'),
        _job(id: 'job-pending', state: 'pending'),
      ]);
      await _pumpSurface(tester, sdk);

      await tester.tap(find.byKey(const ValueKey('queue-row-kebab-job-done')));
      await tester.pumpAndSettle();
      // A finished job cannot be retried or cancelled: only open-task.
      expect(find.byKey(const ValueKey('surface-menu-retry')), findsNothing);
      expect(find.byKey(const ValueKey('surface-menu-cancel')), findsNothing);
      expect(
        find.byKey(const ValueKey('surface-menu-open-task')),
        findsOneWidget,
      );
      await tester.tapAt(const Offset(10, 10));
      await tester.pumpAndSettle();

      await tester.tap(
        find.byKey(const ValueKey('queue-row-kebab-job-pending')),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('surface-menu-retry')), findsOneWidget);
      expect(find.byKey(const ValueKey('surface-menu-cancel')), findsOneWidget);

      // Menu retry fires the same controller call as the detail button.
      await tester.tap(find.byKey(const ValueKey('surface-menu-retry')));
      await tester.pumpAndSettle();
      expect(sdk.writes, ['retry:job-pending']);
    });

    testWidgets('a failure renders in a bounded block', (tester) async {
      final longError = List.filled(
        40,
        'SdkApiException: endpoint 503',
      ).join('\n');
      final sdk = _DetailSdk([
        _job(
          id: 'job-failed',
          state: 'failed',
          retryCount: 3,
          error: longError,
        ),
      ]);
      await _pumpSurface(tester, sdk);
      await tester.tap(find.text('job-failed'));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('queue-detail-failure')),
        findsOneWidget,
      );
      final body = tester.getSize(
        find.byKey(const ValueKey('queue-detail-failure-body')),
      );
      // Capped: 40 lines of stack trace cannot push the actions off-pane.
      expect(body.height, lessThanOrEqualTo(120));
      expect(tester.takeException(), isNull);
    });

    testWidgets('context reads task, session, project and priority', (
      tester,
    ) async {
      final job = QueueJobView.fromJson(
        _job(
          id: 'job-ctx',
          payload: {
            'prompt': 'x',
            'session_id': 'session-9f2c',
            'project': '~/git/meept',
          },
        ),
      );
      final sdk = _DetailSdk([_job(id: 'job-ctx')]);
      await _pumpDetail(tester, sdk, job);

      expect(
        find.byKey(const ValueKey('queue-detail-context')),
        findsOneWidget,
      );
      expect(find.text('task-20261229-0041'), findsOneWidget);
      expect(find.text('session-9f2c'), findsOneWidget);
      expect(find.text('~/git/meept'), findsOneWidget);
      expect(find.text('high'), findsOneWidget);
    });

    testWidgets('dead letter state word fits its column without ellipsis '
        '(C-08/R2-20)', (tester) async {
      final sdk = _DetailSdk([_job(id: 'job-dead', state: 'dead')]);
      await _pumpSurface(tester, sdk);

      final stateFinder = find.byKey(
        const ValueKey('queue-row-state-job-dead'),
      );
      final stateText = tester.widget<Text>(stateFinder);
      expect(stateText.data, 'dead letter');
      expect(stateText.maxLines, 1);
      expect(stateText.overflow, TextOverflow.ellipsis);
      // C-08/R2-20: the label must fit the widened 82px column at the real
      // 11px monospace font. (A TextPainter measurement is useless here:
      // flutter_test renders with the Ahem test font where every glyph is a
      // full em wide, so 11 chars measure 121px regardless of the real font.)
      expect(stateText.style?.fontSize, 11);
      expect(tester.getSize(stateFinder).width, greaterThanOrEqualTo(82));
      expect(tester.takeException(), isNull);
    });

    testWidgets('the attempts timeline does not repeat an attempt number '
        '(C-16)', (tester) async {
      final job = QueueJobView.fromJson(_job(id: 'job-fresh'));
      final sdk = _DetailSdk([_job(id: 'job-fresh')]);
      await _pumpDetail(tester, sdk, job);

      expect(find.text('attempts'), findsOneWidget);
      // The clock rows are labelled without the duplicate `#1` index.
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('queue-detail')),
          matching: find.textContaining('#'),
        ),
        findsNothing,
      );
      expect(find.text('created'), findsOneWidget);
      expect(find.text('last update · pending'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('queue-detail-attempt-0')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('queue-detail-attempt-1')),
        findsOneWidget,
      );
      // R2-11: the dead 52px attempt-number gutter is gone.
      final attemptRow = find.byKey(const ValueKey('queue-detail-attempt-0'));
      expect(
        find.descendant(
          of: attemptRow,
          matching: find.byWidgetPredicate(
            (w) => w is SizedBox && w.width == 52,
          ),
        ),
        findsNothing,
        reason: 'attempt rows must not reserve a blank 52px column',
      );
    });

    testWidgets('the state word rides beside the badge colour', (tester) async {
      final job = QueueJobView.fromJson(
        _job(id: 'job-dead', state: 'dead', error: 'retried 3 times'),
      );
      final sdk = _DetailSdk([]);
      await _pumpDetail(tester, sdk, job);

      expect(
        find.descendant(
          of: find.byKey(const ValueKey('queue-detail-badge')),
          matching: find.text('dead letter'),
        ),
        findsOneWidget,
      );
    });
  });
}
