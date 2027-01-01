// E2E tier: FAILURE AND DEGRADED STATES, per kit surface.
//
// Today's new surfaces only ever ran against a happy-path daemon: a 500, an
// offline daemon or a stalled response was nobody's test. This file drives
// each kit surface (queue, automations, tools) into all three and pins WHAT
// THE OPERATOR SEES:
//
//   * the surface states its failure in its OWN frame (`failed to load
//     queue: …`, `error: …`), in ONE bounded line — never a bare exception
//     repr, never a multi-line transport dump;
//   * where the surface documents stale-keeping (queue + automations keep
//     their last rows through a failed refresh — `state.copyWith` never
//     clears `jobs`), the rows ARE still on screen, so an outage shows as
//     "these are the last known rows, plus why the refresh failed" instead of
//     an empty surface that reads as "there are no jobs";
//   * the tools surface has no error line at all — it degrades through the
//     availability WORDS, and an unreadable daemon is explicitly NOT a state
//     (`tools_availability.dart`: "an unreadable config is not a state
//     either"), so every row keeps a word and nothing leaks an exception
//     string into the tree;
//   * a slow response is a loading state, not an error.
//
// Harness: the same in-process HTTP stub idiom as
// surface_queue_kanban_e2e_test.dart (real provider graph, real
// SdkApiClient, real widgets), extended with a `fail` map and a per-prefix
// `delay` map so one stub can play 500, offline and slow. Every wait is a
// bounded condition poll (`_settle`) — no sleeps, no pumpAndSettle on network.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import '../support/material_finders.dart';

import 'package:meept_ui/features/automations/automations_tab.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart' show kToolEntries;
import 'package:meept_ui/features/kanban/kanban_provider.dart'
    show kanbanSidecarDioProvider;
import 'package:meept_ui/features/queue/queue_tab.dart';
import 'package:meept_ui/features/tools/tools_hub.dart';
import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, ttsProvider, websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../mocks/fake_tts_notifier.dart';
import 'stub_daemon.dart' show useRealHttp;

const String _apiKey = 'e2e-errors-key';

/// Upper bound for a surface's error line. A one-line failure that runs to
/// kilobytes is unreadable in a 340px drawer or a 1600px strip alike, and an
/// unbounded line is how a stack trace reaches the operator.
const int kMaxErrorLineLength = 200;

class _NoopWebSocket extends WebSocketService {
  _NoopWebSocket(String host, int port)
    : super(host: host, port: port, apiKey: _apiKey, scheme: 'ws');

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

// ---------------------------------------------------------------------------
// In-process stub: happy routes, plus scripted failure and latency
// ---------------------------------------------------------------------------

typedef _StubFailure = ({int status, String message});

class _ErrorStub {
  _ErrorStub._(this._server);

  final HttpServer _server;

  List<Map<String, dynamic>> queueJobs = [];
  List<Map<String, dynamic>> schedulerJobs = [];

  String mainConfig =
      '{"multiuser":{"enabled":false},"kanban":{"enabled":true}}';

  /// Path-prefix -> forced failure answer. Checked before any route, so one
  /// key (`'/api/v1/'`) can take the whole daemon down.
  final Map<String, _StubFailure> fail = {};

  /// Path-prefix -> artificial latency, applied before the answer.
  final Map<String, Duration> delay = {};

  /// Requests that actually arrived (`METHOD path`), in order. A surface that
  /// never retried a permanent 503 shows up here as a stable count.
  final List<String> requests = [];

  static Future<_ErrorStub> start() async {
    final stub = _ErrorStub._(
      await HttpServer.bind(InternetAddress.loopbackIPv4, 0),
    );
    unawaited(stub._serve());
    return stub;
  }

  int get port => _server.port;

  String get baseUrl => 'http://127.0.0.1:${_server.port}';

  int count(String path) => requests.where((r) => r == path).length;

  Future<void> dispose() => _server.close(force: true);

  Future<void> _serve() async {
    try {
      await for (final req in _server) {
        unawaited(_route(req));
      }
    } catch (_) {
      // force-closed during dispose
    }
  }

  Future<void> _route(HttpRequest req) async {
    final path = req.uri.path;
    requests.add('${req.method} $path');
    try {
      await utf8.decoder.bind(req).join();
      if (req.method == 'GET' && path == '/ws') {
        final socket = await WebSocketTransformer.upgrade(req);
        await socket.close();
        return;
      }
      for (final entry in delay.entries) {
        if (path.startsWith(entry.key)) {
          await Future<void>.delayed(entry.value);
        }
      }
      for (final entry in fail.entries) {
        if (path.startsWith(entry.key)) {
          return _json(req, entry.value.status, {'error': entry.value.message});
        }
      }
      if (req.method == 'GET' && path == '/api/v1/status') {
        return _json(req, 200, {'status': 'ok'});
      }
      if (req.method == 'GET' && path == '/api/v1/queue/jobs') {
        return _json(req, 200, {'jobs': queueJobs, 'count': queueJobs.length});
      }
      if (req.method == 'GET' && path == '/api/v1/queue/stats') {
        return _json(req, 200, {
          'by_state': {'pending': 1, 'completed': 1},
          'dead_count': 0,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/scheduler/jobs') {
        return _json(req, 200, {
          'jobs': schedulerJobs,
          'count': schedulerJobs.length,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/config/main') {
        return _json(req, 200, {
          'path': '/stub/meept.json5',
          'content': mainConfig,
          'writable': true,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/calendar/today') {
        return _json(req, 200, {'events': <Map<String, dynamic>>[]});
      }
      if (req.method == 'GET' && path == '/api/v1/board/list') {
        return _json(req, 200, {'boards': <Map<String, dynamic>>[]});
      }
      if (req.method == 'GET' && path == '/api/v1/projects') {
        return _json(req, 200, {'projects': <Map<String, dynamic>>[]});
      }
      if (req.method == 'GET' && path == '/api/v1/sessions') {
        return _json(req, 200, {
          'sessions': <Map<String, dynamic>>[],
          'count': 0,
        });
      }
      return _json(req, 404, {'error': 'no route: ${req.method} $path'});
    } catch (_) {
      // client hung up mid-response
    }
  }

  void _json(HttpRequest req, int status, Object body) {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    req.response.close();
  }
}

/// A loopback port with nothing listening on it (bind, read, release) — the
/// honest "daemon offline" transport failure, not a mocked exception.
Future<int> _closedPort() async {
  final socket = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
  final port = socket.port;
  await socket.close();
  return port;
}

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

final List<ProviderContainer> _live = [];

Future<void> _drain(WidgetTester tester) async {
  for (final container in _live.toList()) {
    container.dispose();
  }
  _live.clear();
  await tester.pumpWidget(const SizedBox());
  await tester.pump();
  await tester.pump(const Duration(minutes: 6));
  await tester.pump();
}

void errorTest(String name, Future<void> Function(WidgetTester tester) body) {
  testWidgets(name, (tester) async {
    try {
      await body(tester);
    } finally {
      await _drain(tester);
    }
  });
}

Future<ProviderContainer> _mount(
  WidgetTester tester,
  Widget child, {
  required String host,
  required int port,
  required String baseUrl,
}) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith(
        (ref) => SdkApiClient(
          host: host,
          port: port,
          apiKey: _apiKey,
          scheme: 'http',
        ),
      ),
      websocketProvider.overrideWith((ref) => _NoopWebSocket(host, port)),
      ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
      kanbanSidecarDioProvider.overrideWithValue(
        Dio(BaseOptions(baseUrl: baseUrl)),
      ),
    ],
  );
  _live.add(container);

  await tester.pumpWidget(
    MaterialApp(
      home: UncontrolledProviderScope(
        container: container,
        child: Scaffold(body: child),
      ),
    ),
  );
  await tester.pump();
  return container;
}

Future<ProviderContainer> _mountStub(
  WidgetTester tester,
  _ErrorStub stub,
  Widget child,
) => _mount(
  tester,
  child,
  host: '127.0.0.1',
  port: stub.port,
  baseUrl: stub.baseUrl,
);

/// Offline mount: a loopback port with nothing listening on it.
Future<ProviderContainer> _mountOffline(
  WidgetTester tester,
  Widget child, {
  required int port,
}) => _mount(
  tester,
  child,
  host: '127.0.0.1',
  port: port,
  baseUrl: 'http://127.0.0.1:$port',
);

Future<void> _settle(
  WidgetTester tester,
  bool Function() ready, {
  required String reason,
  Duration timeout = const Duration(seconds: 20),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    if (ready()) {
      await tester.pump();
      return;
    }
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 20)),
    );
    await tester.pump(const Duration(milliseconds: 16));
  }
  fail('error-states e2e: timed out waiting for $reason');
}

bool _present(String key) => find.byKey(ValueKey(key)).evaluate().isNotEmpty;

/// The text of every `Text` under [key] (the surfaces key a CONTAINER for
/// their error line, not the `Text` inside it).
String _underKey(WidgetTester tester, String key) {
  final finder = find.descendant(
    of: find.byKey(ValueKey(key)),
    matching: find.byType(Text),
  );
  return finder
      .evaluate()
      .map((element) => (element.widget as Text).data ?? '')
      .join(' ');
}

/// Every string rendered anywhere in the tree — the sweep that proves no
/// exception repr leaked into the UI.
List<String> _allRenderedText(WidgetTester tester) => [
  for (final element in find.byType(Text).evaluate())
    (element.widget as Text).data ?? '',
];

/// The failure shape every surface's error line must have.
void _expectBoundedErrorLine(String surface, String text) {
  expect(
    text.trim(),
    isNotEmpty,
    reason: '$surface: the degradation must SAY something, not render blank',
  );
  expect(
    text.contains('\n'),
    isFalse,
    reason:
        '$surface: the error is ONE line — got a multi-line dump: '
        '${text.length} chars',
  );
  expect(
    text.length,
    lessThanOrEqualTo(kMaxErrorLineLength),
    reason:
        '$surface: the error line is unbounded (${text.length} > '
        '$kMaxErrorLineLength); a server message must not be pasted whole',
  );
  expect(
    text.contains('DioException'),
    isFalse,
    reason:
        '$surface: the raw transport exception leaked into the UI — the '
        'operator must see the surface\'s own words, not dio internals',
  );
  expect(
    text.contains('#0 ') || text.contains('StackTrace'),
    isFalse,
    reason: '$surface: a stack trace is rendered in the surface',
  );
}

Future<void> _tapRefresh(WidgetTester tester) async {
  final refresh = findByTooltip('refresh');
  expect(refresh, findsOneWidget, reason: 'the kit strip carries a refresh');
  await tester.tap(refresh);
  await tester.pump();
}

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

Map<String, dynamic> _queueJob(String id, String state) => {
  'id': id,
  'type': 'intake_poller',
  'state': state,
  'priority': 2,
  'task_id': 'task-$id',
  'agent_id': 'agent-a',
  'retry_count': 0,
  'max_retries': 3,
  'error': '',
  'claimed_by': '',
  'created_at': '2026-12-30T10:00:00Z',
  'payload': {'issue': 1},
};

Map<String, dynamic> _schedulerJob(String id, String name) => {
  'id': id,
  'name': name,
  'type': 'agent',
  'schedule': '0 9 * * *',
  'enabled': true,
  'next_run': '2026-12-31T09:00:00-07:00',
  'last_run': '2026-12-30T09:00:00-07:00',
  'run_count': 1,
  'is_running': false,
  'timing': {'kind': 'daily', 'time': '09:00:00'},
  'target': {'kind': 'session', 'session_id': 'sess-1'},
  'config': {
    'id': id,
    'agent_config': {'prompt': 'do the thing'},
  },
};

late _ErrorStub _stub;

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  setUp(() async {
    _stub = await _ErrorStub.start();
    _stub.queueJobs = [
      _queueJob('job-a', 'pending'),
      _queueJob('job-b', 'completed'),
    ];
    _stub.schedulerJobs = [
      _schedulerJob('rule-1', 'nightly triage'),
      _schedulerJob('rule-2', 'weekly digest'),
    ];
  });

  tearDown(() async {
    await _stub.dispose();
  });

  errorTest(
    'TestQueue500: a 500 shows one bounded line in the surface\'s own frame '
    'and keeps the last known rows',
    (tester) async {
      await _mountStub(tester, _stub, const QueueTab());
      await _settle(
        tester,
        () => _present('queue-row-job-a'),
        reason: 'the queue rows',
      );

      // The daemon starts lying: the jobs route answers 500 with its own text.
      _stub.fail['/api/v1/queue/jobs'] = (
        status: 500,
        message: 'queue store unavailable',
      );
      await _tapRefresh(tester);
      await _settle(
        tester,
        () => _present('queue-error'),
        reason: 'the queue error line',
      );

      final line = _underKey(tester, 'queue-error');
      _expectBoundedErrorLine('queue', line);
      expect(
        line,
        startsWith('failed to load queue:'),
        reason:
            'the line is framed by the surface ("failed to load queue: …"), '
            'not a bare exception repr; got: $line',
      );
      expect(
        line.toLowerCase(),
        contains('queue store unavailable'),
        reason:
            'the daemon\'s own words are the useful half of the message — '
            'they must survive into the line; got: $line',
      );

      // Stale-keeping: the rows the surface last loaded are still there.
      expect(
        _present('queue-row-job-a'),
        isTrue,
        reason:
            'queue documents stale-keeping — a failed refresh must not empty '
            'the list (an empty list reads as "no jobs")',
      );
      expect(_present('queue-row-job-b'), isTrue);

      // A second explicit refresh clears the line while the retry is in
      // flight (refresh() resets `error`) and then re-states it — the surface
      // is not frozen on the first failure.
      await _tapRefresh(tester);
      await _settle(
        tester,
        () => _present('queue-error'),
        reason: 'the re-stated queue error line after a second failed refresh',
      );
      _expectBoundedErrorLine(
        'queue (second refresh)',
        _underKey(tester, 'queue-error'),
      );
      expect(_present('queue-row-job-a'), isTrue);
    },
  );

  errorTest(
    'TestQueueOffline: an unreachable daemon is the same bounded line, not a '
    'transport dump',
    (tester) async {
      // The bind must complete on the REAL event loop: a socket future
      // awaited inside the fake-async test body never settles.
      final port = (await tester.runAsync(_closedPort))!;
      await _mountOffline(tester, const QueueTab(), port: port);
      await _settle(
        tester,
        () => _present('queue-error'),
        reason: 'the queue error line with no daemon',
      );

      final line = _underKey(tester, 'queue-error');
      _expectBoundedErrorLine('queue (offline)', line);
      expect(
        line.toLowerCase(),
        contains('cannot connect to daemon'),
        reason:
            'the client\'s own offline wording must reach the surface; '
            'got: $line',
      );
      // No rows exist to keep, and the surface must NOT fake an empty state:
      // the error line is the only story told.
      expect(
        _present('queue-row-job-a'),
        isFalse,
        reason: 'there is no last-known row to keep on a cold offline mount',
      );
      expect(
        _present('surface-empty'),
        isFalse,
        reason:
            'a failed load must not render the "no jobs match" empty state — '
            'that would claim the queue is empty',
      );
    },
  );

  errorTest(
    'TestQueueSlow: a stalled jobs read is a loading state, never an error',
    (tester) async {
      _stub.delay['/api/v1/queue/jobs'] = const Duration(milliseconds: 1200);
      await _mountStub(tester, _stub, const QueueTab());

      // While the read is in flight: a spinner, and NO error line.
      await _settle(
        tester,
        () => find.byType(CircularProgressIndicator).evaluate().isNotEmpty,
        reason: 'the queue loading spinner',
      );
      expect(
        _present('queue-error'),
        isFalse,
        reason: 'a slow response is not a failure',
      );

      // Then the rows land and the surface is healthy.
      await _settle(
        tester,
        () => _present('queue-row-job-a'),
        reason: 'the queue rows after the slow read',
        timeout: const Duration(seconds: 30),
      );
      expect(_present('queue-error'), isFalse);
      expect(
        find.byType(CircularProgressIndicator).evaluate(),
        isEmpty,
        reason: 'the spinner clears once the data lands',
      );
    },
  );

  errorTest(
    'TestAutomations500: the automations surface states its failure in one '
    'line and keeps the last known rules',
    (tester) async {
      await _mountStub(tester, _stub, const AutomationsTab());
      await _settle(
        tester,
        () => _present('automation-rule-1'),
        reason: 'the automation rows',
      );

      _stub.fail['/api/v1/scheduler/jobs'] = (
        status: 500,
        message: 'scheduler unavailable',
      );
      await _tapRefresh(tester);
      await _settle(
        tester,
        () => _present('automation-error'),
        reason: 'the automation error line',
      );

      final line = _underKey(tester, 'automation-error');
      _expectBoundedErrorLine('automations', line);
      expect(
        line,
        startsWith('error:'),
        reason:
            'the automations surface frames its failure ("error: …"); got: '
            '$line',
      );
      expect(
        _present('automation-rule-1'),
        isTrue,
        reason:
            'automations keeps its last rows through a failed refresh '
            '(state.copyWith never clears jobs)',
      );
      expect(_present('automation-rule-2'), isTrue);
    },
  );

  errorTest(
    'TestAutomationsOffline: no daemon is one bounded line and no fabricated '
    'rows',
    (tester) async {
      // The bind must complete on the REAL event loop: a socket future
      // awaited inside the fake-async test body never settles.
      final port = (await tester.runAsync(_closedPort))!;
      await _mountOffline(tester, const AutomationsTab(), port: port);
      await _settle(
        tester,
        () => _present('automation-error'),
        reason: 'the automation error line with no daemon',
      );
      final line = _underKey(tester, 'automation-error');
      _expectBoundedErrorLine('automations (offline)', line);
      expect(line.toLowerCase(), contains('cannot connect to daemon'));
      expect(_present('automation-rule-1'), isFalse);
      expect(
        _present('surface-empty'),
        isFalse,
        reason: 'a failed load must not claim there are no automations',
      );
    },
  );

  errorTest(
    'TestToolsDaemon500: the tools surface degrades through availability '
    'WORDS — no error line, no exception text, no invented state',
    (tester) async {
      // The whole daemon 500s: the config, the calendar probe and the kanban
      // sidecar probe all fail.
      _stub.fail['/api/v1/'] = (status: 500, message: 'daemon internal error');
      await _mountStub(tester, _stub, const ToolsHub());
      await _settle(
        tester,
        () => _present('tool-row-memory'),
        reason: 'the tools rows',
      );

      // The directory is client-side data: every row still renders, and every
      // row still carries its state WORD (never a dot alone).
      for (final entry in kToolEntries) {
        expect(
          _present('tool-row-${entry.id}'),
          isTrue,
          reason: 'tool row ${entry.id} renders from the static directory',
        );
        expect(
          find
              .descendant(
                of: find.byKey(ValueKey('tool-row-${entry.id}')),
                matching: find.byType(Semantics),
              )
              .evaluate(),
          isNotEmpty,
          reason: 'tool row ${entry.id} is a real rendered row',
        );
      }
      // CONTRACT DELTA 2026-12-30 (fix/v-caps): `unknown` is now a first-class
      // availability state on the wire AND on the row. A 500 the surface cannot
      // name used to be painted `ready` beside an "unknown:" note; that read as
      // a healthy daemon, so the row says `unknown` instead. The pin's intent
      // is unchanged: never invent `off`/`needs config` from a failed read.
      expect(
        (find
                .descendant(
                  of: find.byKey(const ValueKey('tool-row-users')),
                  matching: find.byType(Text),
                )
                .evaluate()
                .map((e) => (e.widget as Text).data ?? '')
                .toList())
            .join(' '),
        contains('unknown'),
        reason:
            'a 500 on the config read is not "users off" — no signal means no '
            'invented state, and `unknown` is the honest word for it',
      );

      // The topbar pills still total the directory: nothing was silently
      // dropped while the daemon was failing. Every tool lands in the
      // `unknown` bucket (nothing was ever observed), and the `ready` pill
      // is empty — a failed probe no longer counts as ready.
      final ready = tester
          .widget<Text>(find.byKey(const ValueKey('surface-pill-value-ready')))
          .data;
      expect(
        ready,
        '0',
        reason: 'no probe answered, so nothing may count as ready',
      );
      final unknown = tester
          .widget<Text>(
            find.byKey(const ValueKey('surface-pill-value-unknown')),
          )
          .data;
      expect(
        unknown,
        '${kToolEntries.length}',
        reason: 'every tool counts as unknown when no probe could name a state',
      );

      // No exception repr anywhere in the tree — the sweep that a keyed
      // assertion would miss (a panel body could print one).
      final leaked = [
        for (final text in _allRenderedText(tester))
          if (text.contains('SdkApiException') ||
              text.contains('DioException') ||
              text.contains('HTTP 500'))
            text,
      ];
      expect(
        leaked,
        isEmpty,
        reason: 'exception text leaked into the tools surface: $leaked',
      );
    },
  );

  errorTest(
    'TestToolsOffline: an unreachable daemon still renders the directory with '
    'a word per row',
    (tester) async {
      // The bind must complete on the REAL event loop: a socket future
      // awaited inside the fake-async test body never settles.
      final port = (await tester.runAsync(_closedPort))!;
      await _mountOffline(tester, const ToolsHub(), port: port);
      await _settle(
        tester,
        () => _present('tool-row-memory'),
        reason: 'the tools rows with no daemon',
      );
      expect(
        (find
                .descendant(
                  of: find.byKey(const ValueKey('tool-row-memory')),
                  matching: find.byType(Text),
                )
                .evaluate()
                .map((e) => (e.widget as Text).data ?? '')
                .toList())
            .join(' '),
        contains('unknown'),
        reason:
            'CONTRACT DELTA 2026-12-30 (fix/v-caps): a transport failure is not '
            'a state the surface can name, so the row says `unknown` — it used '
            'to say `ready`, which claimed a daemon nobody could reach was fine',
      );
      final leaked = [
        for (final text in _allRenderedText(tester))
          if (text.contains('SdkApiException') ||
              text.contains('DioException') ||
              text.contains('Cannot connect'))
            text,
      ];
      expect(
        leaked,
        isEmpty,
        reason: 'transport text leaked into the tools surface: $leaked',
      );
    },
  );
}
