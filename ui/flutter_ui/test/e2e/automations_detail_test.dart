// Leaf 04/03 gate: the automation detail page — rules tab rows (incl.
// the C4 delivery-floor hint and the C2 pending-creation pill), the
// records tab over the 04/01 history route (newest-first + the exclusive
// message_id `before` cursor + repeat-page dedupe), conversation linkage
// (activeSessionProvider + go('/sessions'), dsh R4 "every run is a chat
// entry"), and the list -> detail row-tap wiring.
//
// Hermetic throughout: fake Dio adapter (idiom: 02's automations_list_test
// / overwatch_option_rationale_test.dart:28) + the real router for the
// navigation cases (idiom: gui_rail_test.dart's pumpShell).
//
// Colors ride the CyberpunkColors getters only (no-hex gate) and every
// rendered string is lowercase (repo UI rule).
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/automations/automation_detail.dart';
import 'package:meept_ui/features/automations/automations_tab.dart';
import 'package:meept_ui/models/api_models.dart' show AutomationJobView;
import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, websocketProvider, activeSessionProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

// ===== Fixtures =====

/// C5 job with the full C1/C4/posture shape + a FUTURE delivery floor.
Map<String, dynamic> _floorJob() => {
  'id': 'j-floor',
  'name': 'nightly audit',
  'type': 'agent',
  'schedule': '0 3 * * *',
  'enabled': true,
  'next_run': '2027-01-01T03:00:00Z',
  'last_run': '2026-12-23T03:00:00Z',
  'run_count': 5,
  'is_running': false,
  'floor_ends_at': DateTime.now()
      .add(const Duration(hours: 2))
      .toIso8601String(),
  'floor_seconds': 120,
  'last_error': 'llm timeout',
  'timing': {'kind': 'daily', 'time': '03:00:00'},
  'target': {'kind': 'session', 'session_id': 'sess-conv-1'},
  'config': {
    'id': 'j-floor',
    'permission': 'read-only',
    'agent_config': {'prompt': 'audit the repo\nsecond line'},
  },
};

/// Legacy minimal payload (pre-C5 daemon): no target/floor/permission.
Map<String, dynamic> _legacyJob() => {
  'id': 'j-legacy',
  'name': 'legacy job',
  'schedule': '@every 1h',
  'enabled': true,
  'next_run': '2027-01-01T10:00:00Z',
  'run_count': 2,
  'is_running': false,
};

/// new_once with no reserved/minted id -> pending creation (C2).
Map<String, dynamic> _pendingOnceJob() => {
  'id': 'j-once-pending',
  'name': 'pending once',
  'schedule': '',
  'enabled': true,
  'next_run': '2027-01-01T11:00:00Z',
  'is_running': false,
  'timing': {'kind': 'after', 'after_seconds': 1800},
  'target': {'kind': 'new_once'},
  'config': {'id': 'j-once-pending'},
};

/// new_once whose session was minted (reserved at create) -> live link.
Map<String, dynamic> _mintedOnceJob() => {
  'id': 'j-once-minted',
  'name': 'minted once',
  'schedule': '',
  'enabled': true,
  'next_run': '2027-01-01T11:00:00Z',
  'is_running': false,
  'timing': {'kind': 'after', 'after_seconds': 1800},
  'target': {'kind': 'new_once', 'session_id': 'sess-once-1'},
  'config': {'id': 'j-once-minted'},
};

/// Floor in the PAST -> the hint must not render.
Map<String, dynamic> _expiredFloorJob() => {
  'id': 'j-floor-old',
  'name': 'expired floor',
  'schedule': '0 3 * * *',
  'enabled': true,
  'is_running': false,
  'floor_ends_at': DateTime.now()
      .subtract(const Duration(hours: 1))
      .toIso8601String(),
  'timing': {'kind': 'daily', 'time': '03:00:00'},
  'config': {'id': 'j-floor-old'},
};

/// Verbatim ScheduleDeliveryReceipt wire keys (receipts.go:36-51).
Map<String, dynamic> _receipt(
  String messageId, {
  String? sessionId,
  String status = 'delivered',
  String prompt = 'run the thing',
  String? recoveryNote,
  int hour = 9,
}) => {
  'schedule_id': 'j-floor',
  'scheduled_at':
      '2026-12-2${hour % 9 + 1}T${hour.toString().padLeft(2, '0')}:00:00Z',
  'occurrence_at':
      '2026-12-2${hour % 9 + 1}T${hour.toString().padLeft(2, '0')}:00:00Z',
  'delivered_at':
      '2026-12-2${hour % 9 + 1}T${hour.toString().padLeft(2, '0')}:00:05Z',
  'message_id': messageId,
  'target_session_id': sessionId ?? '',
  'prompt': prompt,
  'status': status,
  if (recoveryNote != null) 'recovery_note': recoveryNote,
};

// ===== Fake adapter =====

class _DetailAdapter implements HttpClientAdapter {
  _DetailAdapter({
    required this.jobs,
    Map<String, List<Map<String, dynamic>>>? historyPages,
    this.session,
  }) : historyPages = historyPages ?? const {};

  final List<Map<String, dynamic>> jobs;

  /// History keyed by the requested `before` cursor ('' = first page).
  final Map<String, List<Map<String, dynamic>>> historyPages;

  /// Raw session map served for any GET /api/v1/sessions/<id>; null -> 404.
  final Map<String, dynamic>? session;

  /// Set post-construction to make POST .../run answer 409 with this text.
  String? runRefusal;

  final List<String> calls = [];

  static final Map<String, List<String>> _jsonHeaders = {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  };

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final method = options.method;
    final uri = options.uri;
    final path = uri.path;
    // Query string rides along so paging assertions can see `before=...`.
    final query = uri.query;
    calls.add('$method $path${query.isEmpty ? '' : '?$query'}');

    if (method == 'GET' && path == '/api/v1/scheduler/jobs') {
      return _json(200, {'jobs': jobs, 'count': jobs.length});
    }
    final historyMatch = RegExp(
      r'^/api/v1/scheduler/jobs/([^/]+)/history$',
    ).firstMatch(path);
    if (method == 'GET' && historyMatch != null) {
      final before = uri.queryParameters['before'] ?? '';
      final deliveries = historyPages[before] ?? const [];
      final nextBefore = deliveries.isNotEmpty
          ? deliveries.last['message_id'] as String? ?? ''
          : '';
      return _json(200, {
        'success': true,
        'job_id': historyMatch.group(1),
        'deliveries': deliveries,
        'next_before': nextBefore,
        'earlier_records_unavailable': false,
        'error': '',
      });
    }
    final jobMatch = RegExp(
      r'^/api/v1/scheduler/jobs/([^/]+)$',
    ).firstMatch(path);
    if (method == 'GET' && jobMatch != null) {
      final id = jobMatch.group(1)!;
      final match = jobs.where((j) => j['id'] == id).firstOrNull;
      if (match == null) return _json(404, {'error': 'job not found: $id'});
      // C5 single-GET envelope: {job, config}.
      return _json(200, {'job': match, 'config': match['config']});
    }
    final runMatch = RegExp(
      r'^/api/v1/scheduler/jobs/([^/]+)/run$',
    ).firstMatch(path);
    if (method == 'POST' && runMatch != null) {
      if (runRefusal != null) {
        return _json(409, {
          'success': false,
          'job_id': runMatch.group(1),
          'error': runRefusal,
        });
      }
      return _json(200, {'success': true, 'job_id': runMatch.group(1)});
    }
    final pauseMatch = RegExp(
      r'^/api/v1/scheduler/jobs/([^/]+)/pause$',
    ).firstMatch(path);
    if (method == 'POST' && pauseMatch != null) {
      _setEnabled(pauseMatch.group(1)!, false);
      return _json(200, {'status': 'paused'});
    }
    final resumeMatch = RegExp(
      r'^/api/v1/scheduler/jobs/([^/]+)/resume$',
    ).firstMatch(path);
    if (method == 'POST' && resumeMatch != null) {
      _setEnabled(resumeMatch.group(1)!, true);
      return _json(200, {'status': 'resumed'});
    }
    if (method == 'DELETE') {
      final deleteMatch = RegExp(
        r'^/api/v1/scheduler/jobs/([^/]+)$',
      ).firstMatch(path);
      if (deleteMatch != null) {
        jobs.removeWhere((j) => j['id'] == deleteMatch.group(1));
        return _json(200, {'status': 'removed'});
      }
    }
    if (method == 'GET' &&
        path != '/api/v1/sessions' &&
        path.startsWith('/api/v1/sessions/')) {
      if (session == null) {
        return _json(404, {'error': 'session not found'});
      }
      final served = session;
      return _json(200, served!);
    }
    // Catch-all empty envelope: every list-shaped boot call the shell and
    // the sessions surface make resolves to "no rows" instead of throwing.
    return _json(200, {
      'sessions': const [],
      'tasks': const [],
      'plans': const [],
      'projects': const [],
      'jobs': const [],
      'content': '',
    });
  }

  void _setEnabled(String id, bool enabled) {
    for (final job in jobs) {
      if (job['id'] == id) job['enabled'] = enabled;
    }
  }

  ResponseBody _json(int status, Map<String, dynamic> body) =>
      ResponseBody.fromString(jsonEncode(body), status, headers: _jsonHeaders);

  @override
  void close({bool force = false}) {}
}

SdkApiClient _clientWith(_DetailAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  return client;
}

/// Dead connection: no socket, no reconnect/poll timers outlive the test
/// (idiom: automations_list_test.dart's _RailOfflineWebSocket).
class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65531);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

/// Pump the REAL router at [initialLocation] with the fake adapter, so
/// row-tap -> detail and conversation-link -> /sessions ride production
/// navigation. Returns (router, container).
Future<(GoRouter, ProviderContainer)> _pumpAutomations(
  WidgetTester tester,
  _DetailAdapter adapter, {
  String initialLocation = '/automations',
}) async {
  tester.view.physicalSize = const Size(1400, 1600);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((_) => _clientWith(adapter)),
      websocketProvider.overrideWith((_) => _OfflineWebSocket()),
    ],
  );
  addTearDown(container.dispose);
  final router = buildRouter(initialLocation: initialLocation);
  _lastRouter = router;
  addTearDown(router.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  // Drain the tab's post-frame refresh against the fake adapter on the
  // FAKE clock: every hop of this stack (dio -> fake adapter -> provider ->
  // setState) is a microtask or a fake timer, so frame pumps are enough and
  // the result cannot depend on how busy the machine is.
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
  await tester.pump();
  return (router, container);
}

/// The router the last [_pumpAutomations] mounted.
late GoRouter _lastRouter;

/// Open one rule's FULL-SCREEN detail page through the production seam —
/// `go('/automations/detail', extra: job)`, exactly what the session column's
/// automation rows do.
///
/// The automations surface itself no longer routes on row tap: it retargets
/// its inline detail pane (master/detail, mockup 02-automations). This page's
/// own suite therefore enters it the way the app's other entry point does,
/// instead of through the collection row that used to own the navigation.
Future<void> _openDetail(
  WidgetTester tester,
  _DetailAdapter adapter,
  String id,
) async {
  final job = AutomationJobView.fromJson(
    Map<String, dynamic>.from(adapter.jobs.firstWhere((j) => j['id'] == id)),
  );
  _lastRouter.go('/automations/detail', extra: job);
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

/// Tap and settle one fake-adapter round trip (popup close + dio) and
/// finish any route transition the tap started, so finders see only the
/// settled page.
Future<void> tapAndSettle(WidgetTester tester, Finder target) async {
  await tester.tap(target);
  // Popup/menu close + route transition, then the fake-adapter round trip
  // (microtasks) and the page rebuild - all fake-clock work, so the number
  // of frames is deterministic and the wall clock is never consulted.
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 500));
  await tester.pump(const Duration(milliseconds: 500));
}

/// Scroll the records list so the trailing load-more button is built and
/// visible (ListView.builder never builds off-screen rows).
Future<void> scrollToRecordsEnd(WidgetTester tester) async {
  final list = find.byKey(const ValueKey('automation-records-list'));
  await tester.drag(list, const Offset(0, -600));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

/// Switch to one of the detail page's tabs.
Future<void> openTab(WidgetTester tester, String label) async {
  await tester.tap(find.text(label));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('rules tab (03a)', () {
    testWidgets('floor hint, posture, cron, next/last run all render', (
      tester,
    ) async {
      final adapter = _DetailAdapter(jobs: [_floorJob()]);
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      expect(find.byType(AutomationDetailPage), findsOneWidget);
      // friendly label + raw cron in its own muted row.
      expect(find.text('daily at 03:00'), findsOneWidget);
      expect(find.text('0 3 * * *'), findsOneWidget);
      // Label + local-timestamp value render as separate texts (the exact
      // local clock rendering is TZ-dependent, so pin the label rows).
      expect(find.text('next run'), findsOneWidget);
      expect(find.text('last run'), findsOneWidget);
      // permission posture verbatim; last error muted.
      expect(find.text('read-only'), findsOneWidget);
      expect(find.textContaining('llm timeout'), findsOneWidget);
      // C4 floor: future floor_ends_at -> the lock hint (RunNow refuses
      // while now < FloorEndsAt).
      expect(
        find.byKey(const ValueKey('automation-detail-floor-hint')),
        findsOneWidget,
      );
      // Label + a formatted local timestamp: the year is wall-clock (the
      // fixture floor is now+2h), so a hardcoded year rots at the year
      // boundary (2027-01-01 CI run failed on 'until 2026-').
      expect(
        find.textContaining('delivery floor: locked until '),
        findsOneWidget,
      );
      // target kind + short session id link.
      expect(find.text('session sess-con'), findsOneWidget);
    });

    testWidgets('past floor => no hint; legacy payload renders (tolerant)', (
      tester,
    ) async {
      final adapter = _DetailAdapter(jobs: [_expiredFloorJob(), _legacyJob()]);
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor-old');
      expect(
        find.byKey(const ValueKey('automation-detail-floor-hint')),
        findsNothing,
      );
      expect(find.byType(AutomationDetailPage), findsOneWidget);
      // Permission unset -> inherit posture row (contract), target absent.
      expect(find.text('inherit'), findsOneWidget);

      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-detail-back')),
      );
      expect(find.byType(AutomationsTab), findsOneWidget);
      await _openDetail(tester, adapter, 'j-legacy');
      expect(find.byType(AutomationDetailPage), findsOneWidget);
      // No target/floor/permission keys at all: the page still paints,
      // cron label shows, no floor hint, no null leakage.
      expect(find.text('cron: @every 1h'), findsWidgets);
      expect(
        find.byKey(const ValueKey('automation-detail-floor-hint')),
        findsNothing,
      );
      expect(find.textContaining('null'), findsNothing);
    });

    testWidgets('new_once pre-mint -> pending creation pill; minted -> link', (
      tester,
    ) async {
      final adapter = _DetailAdapter(
        jobs: [_pendingOnceJob(), _mintedOnceJob()],
      );
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-once-pending');
      expect(
        find.byKey(const ValueKey('automation-detail-pending-creation')),
        findsOneWidget,
      );
      expect(find.text('pending creation'), findsOneWidget);

      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-detail-back')),
      );
      await _openDetail(tester, adapter, 'j-once-minted');
      expect(
        find.byKey(const ValueKey('automation-detail-pending-creation')),
        findsNothing,
      );
      expect(find.text('session sess-onc'), findsOneWidget);
    });
  });

  group('records tab (03b/03c)', () {
    testWidgets('receipts render newest-first with pills and links', (
      tester,
    ) async {
      final adapter = _DetailAdapter(
        jobs: [_floorJob()],
        historyPages: {
          '': [
            // Server order: newest-first, verbatim (04/01).
            _receipt(
              'm3',
              hour: 9,
              sessionId: 'sess-conv-1',
              status: 'delivered',
            ),
            _receipt(
              'm2',
              hour: 8,
              sessionId: 'sess-conv-1',
              status: 'in_flight',
            ),
            _receipt(
              'm1',
              hour: 7,
              sessionId: 'sess-conv-1',
              status: 'pending',
              recoveryNote: 're-delivered after crash',
            ),
          ],
        },
      );
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await openTab(tester, 'records');
      expect(
        _callsInclude(adapter, 'GET /api/v1/scheduler/jobs/j-floor/history'),
        isTrue,
      );
      for (final id in ['m1', 'm2', 'm3']) {
        expect(
          find.byKey(ValueKey('automation-record-$id')),
          findsOneWidget,
          reason: 'receipt $id row',
        );
      }
      // Newest-first: the m3 row sits above the m1 row.
      final m3Top = tester.getTopLeft(
        find.byKey(const ValueKey('automation-record-m3')),
      );
      final m1Top = tester.getTopLeft(
        find.byKey(const ValueKey('automation-record-m1')),
      );
      expect(m3Top.dy, lessThan(m1Top.dy));
      // recovery_note surfaces; status pills surface.
      expect(
        find.textContaining('recovery: re-delivered after crash'),
        findsOneWidget,
      );
      expect(find.text('in_flight'), findsOneWidget);
      // short page -> no load-more affordance.
      expect(
        find.byKey(const ValueKey('automation-records-load-more')),
        findsNothing,
      );
    });

    testWidgets('empty history -> lowercase empty state', (tester) async {
      final adapter = _DetailAdapter(jobs: [_floorJob()], historyPages: {});
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await openTab(tester, 'records');
      expect(find.text('no deliveries yet'), findsOneWidget);
    });

    testWidgets('load more sends before=<oldest message id> and appends', (
      tester,
    ) async {
      final page1 = [
        for (var i = 20; i >= 1; i--)
          _receipt('m$i', hour: i % 9, sessionId: 'sess-conv-1'),
      ];
      final adapter = _DetailAdapter(
        jobs: [_floorJob()],
        historyPages: {
          '': page1,
          // Server pages on the exclusive message_id cursor.
          'm1': [
            _receipt('m0', hour: 5, sessionId: 'sess-conv-1'),
            _receipt('m-1', hour: 4, sessionId: 'sess-conv-1'),
          ],
        },
      );
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await openTab(tester, 'records');
      // Full first page -> the load-more button shows (after scrolling to
      // the end — off-screen rows are never built).
      await scrollToRecordsEnd(tester);
      expect(
        find.byKey(const ValueKey('automation-records-load-more')),
        findsOneWidget,
      );
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-records-load-more')),
      );
      expect(
        _callsInclude(adapter, 'GET /api/v1/scheduler/jobs/j-floor/history'),
        isTrue,
      );
      expect(
        adapter.calls.any(
          (c) => c.contains('history') && c.contains('before=m1'),
        ),
        isTrue,
        reason:
            'before cursor = oldest rendered message id; calls: ${adapter.calls}',
      );
      expect(
        find.byKey(const ValueKey('automation-record-m0')),
        findsOneWidget,
      );
      await scrollToRecordsEnd(tester);
      expect(
        find.byKey(const ValueKey('automation-record-m-1')),
        findsOneWidget,
      );
      // Short second page -> no more records, button gone (no loop).
      await scrollToRecordsEnd(tester);
      expect(
        find.byKey(const ValueKey('automation-records-load-more')),
        findsNothing,
      );
    });

    testWidgets('repeat page dedupes and stops paging', (tester) async {
      final page1 = [
        for (var i = 20; i >= 1; i--)
          _receipt('m$i', hour: i % 9, sessionId: 'sess-conv-1'),
      ];
      final adapter = _DetailAdapter(
        jobs: [_floorJob()],
        // A broken server that repeats page 1 under any cursor.
        historyPages: {'': page1, 'm1': page1},
      );
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await openTab(tester, 'records');
      await scrollToRecordsEnd(tester);
      expect(
        find.byKey(const ValueKey('automation-records-load-more')),
        findsOneWidget,
      );
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-records-load-more')),
      );
      // 20 rows total — the repeats were deduped by message_id — and the
      // button is gone, so no infinite loop.
      expect(
        find.byKey(const ValueKey('automation-record-m1')),
        findsOneWidget,
      );
      await scrollToRecordsEnd(tester);
      expect(
        find.byKey(const ValueKey('automation-records-load-more')),
        findsNothing,
      );
      final historyCalls = adapter.calls
          .where((c) => c.contains('/history'))
          .length;
      expect(historyCalls, 2);
    });

    testWidgets('record link sets activeSessionProvider and opens /sessions', (
      tester,
    ) async {
      final adapter = _DetailAdapter(
        jobs: [_floorJob()],
        historyPages: {
          '': [_receipt('m9', sessionId: 'sess-conv-1')],
        },
        session: {
          'id': 'sess-conv-1',
          'name': 'audit conversation',
          'created_at': '2026-12-20T08:00:00Z',
        },
      );
      final (router, container) = await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await openTab(tester, 'records');
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-record-m9-session')),
      );
      // R4: the record opened its conversation via the existing sessions
      // surface (no deep-link route exists; the detail pane is state-driven).
      expect(container.read(activeSessionProvider)?.id, 'sess-conv-1');
      expect(router.state.uri.path, '/sessions');
    });

    testWidgets('unfetchable session -> snack bar, never throws, no nav', (
      tester,
    ) async {
      final adapter = _DetailAdapter(
        jobs: [_floorJob()],
        historyPages: {
          '': [_receipt('m8', sessionId: 'sess-gone')],
        },
        session: null, // every getSession answers 404
      );
      final (router, _) = await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await openTab(tester, 'records');
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-record-m8-session')),
      );
      expect(
        find.byKey(const ValueKey('automation-session-missing-snack')),
        findsOneWidget,
      );
      expect(
        find.textContaining('session sess-gone not available'),
        findsOneWidget,
      );
      expect(router.state.uri.path, '/automations/detail');
      expect(find.byType(AutomationDetailPage), findsOneWidget);
    });
  });

  group('detail actions + wiring (03d)', () {
    testWidgets('pause from the detail menu calls the client and refreshes', (
      tester,
    ) async {
      final adapter = _DetailAdapter(jobs: [_floorJob()]);
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-j-floor-detail-actions')),
      );
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-j-floor-detail-pause')),
      );
      expect(
        adapter.calls,
        contains('POST /api/v1/scheduler/jobs/j-floor/pause'),
      );
      // The rules pill flips to paused after the refetch.
      expect(find.text('paused'), findsWidgets);
    });

    testWidgets('run-now refusal on the detail page pins the verbatim error', (
      tester,
    ) async {
      final adapter = _DetailAdapter(jobs: [_floorJob()]);
      adapter.runRefusal = 'delivery floor active until 2026-12-25T05:00:00Z';
      await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-j-floor-detail-actions')),
      );
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-j-floor-detail-run')),
      );
      expect(
        find.textContaining('delivery floor active until'),
        findsOneWidget,
      );
    });

    testWidgets('delete confirms, deletes, and returns to the list', (
      tester,
    ) async {
      final adapter = _DetailAdapter(jobs: [_floorJob()]);
      final (router, _) = await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await tester.tap(
        find.byKey(const ValueKey('automation-j-floor-detail-actions')),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(
        find.byKey(const ValueKey('automation-j-floor-detail-delete')),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      // Confirm-first: dialog up, nothing deleted yet.
      expect(find.text('delete automation'), findsOneWidget);
      expect(adapter.calls.where((c) => c.startsWith('DELETE ')), isEmpty);
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-delete-confirm')),
      );
      expect(adapter.calls, contains('DELETE /api/v1/scheduler/jobs/j-floor'));
      expect(find.byType(AutomationDetailPage), findsNothing);
      expect(router.state.uri.path, '/automations');
      expect(find.byKey(const ValueKey('automation-j-floor')), findsNothing);
    });

    testWidgets('route is registered and serves the full detail page', (
      tester,
    ) async {
      final r = buildRouter(initialLocation: '/');
      addTearDown(r.dispose);
      final paths = r.configuration.routes
          .whereType<GoRoute>()
          .map((route) => route.path)
          .toSet();
      expect(paths, contains('/automations/detail'));

      // The session column's automation rows still open the page through the
      // route; the collection surface keeps its master/detail pane instead.
      final adapter = _DetailAdapter(jobs: [_floorJob()]);
      await _pumpAutomations(tester, adapter);
      expect(find.byType(AutomationDetailPage), findsNothing);
      await _openDetail(tester, adapter, 'j-floor');
      expect(find.byType(AutomationDetailPage), findsOneWidget);

      // ...and the row tap that used to navigate now retargets the surface's
      // own detail pane (no route change).
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-detail-back')),
      );
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-j-floor')),
      );
      expect(find.byType(AutomationDetailPage), findsNothing);
      expect(
        find.byKey(const ValueKey('automation-detail-j-floor')),
        findsOneWidget,
      );
    });

    testWidgets('detail back control returns to the automations tab', (
      tester,
    ) async {
      final adapter = _DetailAdapter(jobs: [_floorJob()]);
      final (router, _) = await _pumpAutomations(tester, adapter);
      await _openDetail(tester, adapter, 'j-floor');
      await tapAndSettle(
        tester,
        find.byKey(const ValueKey('automation-detail-back')),
      );
      expect(find.byType(AutomationsTab), findsOneWidget);
      expect(router.state.uri.path, '/automations');
    });
  });
}

bool _callsInclude(_DetailAdapter adapter, String prefix) =>
    adapter.calls.any((c) => c.startsWith(prefix));
