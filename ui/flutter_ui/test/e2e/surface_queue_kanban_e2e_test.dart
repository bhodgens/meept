// E2E per-surface coverage for the queue / automations / intake / search /
// kanban surfaces (the untested tier: kanban had NO tests of its own).
//
// Tier rule (same as search_flow_test.dart / gui_flows_test.dart): the REAL
// provider graph, REAL SdkApiClient / KanbanService and REAL widgets run
// against an in-process HTTP stub over a real loopback socket. Nothing here
// imports a test double for the production classes; the only seams the app
// itself owns are overridden (sdkClientProvider / websocketProvider /
// ttsProvider, plus kanbanServiceProvider's two transport hooks).
//
// Stubs live in THIS file (`_SurfaceStub`): the shared harness
// (test/e2e/stub_daemon.dart) is frozen and does not serve the queue,
// scheduler, intake or kanban routes.
//
// Kanban note: the board's event socket is not dialed here (the connector is
// a silent stream) — the WS subprotocol/bearer lane is pinned by
// test/kanban/kanban_transport_token_test.dart. Everything else on that
// surface is the production path: KanbanService REST over Dio, the real
// `mintKanbanBoardToken` helper over the real daemon HTTP channel, and the
// real board / card / timeline / move widgets.
//
// No sleeps: every wait is a condition poll (`_settle`); no `pumpAndSettle`
// is used to wait on network.

import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:go_router/go_router.dart';

import 'package:meept_ui/features/automations/automations_tab.dart';
import 'package:meept_ui/features/intake/intake_tab.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart';
import 'package:meept_ui/features/kanban/kanban_service.dart';
import 'package:meept_ui/features/kanban/kanban_tab.dart';
import 'package:meept_ui/features/queue/queue_tab.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/plans_surface_providers.dart';
import 'package:meept_ui/providers/providers.dart'
    show
        activeProjectProvider,
        sdkClientProvider,
        ttsProvider,
        websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';
import 'package:meept_ui/widgets/command_menu.dart';

import '../mocks/fake_tts_notifier.dart';
import 'stub_daemon.dart' show useRealHttp;

const String _apiKey = 'e2e-surface-key';

/// Dead WebSocket: these surfaces read HTTP only; a silent socket keeps the
/// real reconnect/timer loop out of the tier (covered by gui_flows_test).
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

/// Silent board-event socket (see the file header): never emits, closes on
/// dispose, never dials.
class _SilentEventSocket implements KanbanEventSocket {
  final StreamController<dynamic> _controller = StreamController<dynamic>();

  @override
  Stream<dynamic> get messages => _controller.stream;

  @override
  Future<void> close() async {
    await _controller.close();
  }
}

// ---------------------------------------------------------------------------
// In-process stub (daemon surface + kanban sidecar surface)
// ---------------------------------------------------------------------------

typedef _StubFailure = ({int status, String message});

class _StubRequest {
  const _StubRequest(this.method, this.path, this.query, this.body);

  final String method;
  final String path;
  final Map<String, String> query;
  final Map<String, dynamic> body;

  @override
  String toString() => '$method $path';
}

/// One HTTP server for every route these five surfaces touch. State is
/// mutable so a test can script a response, act, and assert the follow-up
/// read (e.g. a card move rewrites [cards] and the board reloads from it).
class _SurfaceStub {
  _SurfaceStub._(this._server);

  final HttpServer _server;

  static Future<_SurfaceStub> start() async {
    final stub = _SurfaceStub._(
      await HttpServer.bind(InternetAddress.loopbackIPv4, 0),
    );
    unawaited(stub._serve());
    return stub;
  }

  String get baseUrl => 'http://127.0.0.1:${_server.port}';

  int get port => _server.port;

  /// Path-prefix -> forced failure answer. Checked before any route, so a
  /// test can prove what a surface renders when the daemon lies down.
  final Map<String, _StubFailure> fail = {};

  /// Every handled request, in arrival order.
  final List<_StubRequest> requests = [];

  List<Map<String, dynamic>> queueJobs = [];
  Map<String, dynamic> queueStats = const {};
  List<Map<String, dynamic>> schedulerJobs = [];

  /// Delivery receipts served by `GET /api/v1/scheduler/jobs/{id}/history`.
  List<Map<String, dynamic>> schedulerHistory = [];
  Map<String, dynamic> intakeStatus = const {};
  List<Map<String, dynamic>> searchResults = [];
  String searchErr = '';
  Map<String, dynamic> planDoc = const {};
  Map<String, dynamic> runAnswer = const {'success': true};

  List<Map<String, dynamic>> boards = [];
  final List<Map<String, dynamic>> columns = [];
  final List<Map<String, dynamic>> cards = [];
  List<Map<String, dynamic>> timeline = [];

  /// The projects catalog the kanban PROJECT selector reads (the same list
  /// the drawer / plans surface reads) and the plans page its client-side
  /// attribution is derived from (`card.plan_id` -> `plan.project_id`).
  List<Map<String, dynamic>> projects = [];
  List<Map<String, dynamic>> plans = [];

  /// Requests whose path is exactly [path] and whose method is [method].
  Iterable<_StubRequest> hits(String path, {String method = 'GET'}) =>
      requests.where((r) => r.path == path && r.method == method);

  int count(String path, {String method = 'GET'}) =>
      hits(path, method: method).length;

  Future<void> dispose() async {
    await _server.close(force: true);
  }

  Future<void> _serve() async {
    try {
      await for (final req in _server) {
        unawaited(_route(req));
      }
    } catch (_) {
      // Server force-closed during teardown — expected.
    }
  }

  Future<void> _route(HttpRequest req) async {
    final path = req.uri.path;
    final raw = await utf8.decoder.bind(req).join();
    Map<String, dynamic> body = const {};
    if (raw.isNotEmpty) {
      final decoded = jsonDecode(raw);
      if (decoded is Map) body = decoded.map((k, v) => MapEntry('$k', v));
    }
    requests.add(_StubRequest(req.method, path, req.uri.queryParameters, body));

    for (final entry in fail.entries) {
      if (path.startsWith(entry.key)) {
        return _json(req, entry.value.status, {'error': entry.value.message});
      }
    }

    // ----- queue -----
    if (req.method == 'GET' && path == '/api/v1/queue/jobs') {
      return _json(req, 200, {'jobs': queueJobs, 'count': queueJobs.length});
    }
    if (req.method == 'GET' && path == '/api/v1/queue/stats') {
      return _json(req, 200, queueStats);
    }
    if (req.method == 'POST' && path == '/api/v1/queue/jobs') {
      // Enqueue (the topbar's `+ enqueue`): the daemon answers 201 with the
      // created job.
      return _json(req, 201, {
        'id': 'job-enqueued-1',
        'type': '${body['type'] ?? 'one_off'}',
        'state': 'pending',
        'priority': body['priority'] ?? 2,
        'max_retries': 3,
        'retry_count': 0,
        'created_at': '2026-12-30T10:00:00Z',
      });
    }
    final queueActionMatch = RegExp(
      r'^/api/v1/queue/jobs/([^/]+)/(retry|fail|claim|complete)$',
    ).firstMatch(path);
    if (req.method == 'POST' && queueActionMatch != null) {
      return _json(req, 200, {'status': queueActionMatch.group(2)});
    }

    // ----- automations (scheduler) -----
    if (req.method == 'GET' && path == '/api/v1/scheduler/jobs') {
      return _json(req, 200, {
        'jobs': schedulerJobs,
        'count': schedulerJobs.length,
      });
    }
    final historyMatch = RegExp(r'^/api/v1/scheduler/jobs/([^/]+)/history$')
        .firstMatch(path);
    if (req.method == 'GET' && historyMatch != null) {
      return _json(req, 200, {
        'success': true,
        'job_id': historyMatch.group(1),
        'deliveries': schedulerHistory,
      });
    }
    final jobActionMatch = RegExp(
      r'^/api/v1/scheduler/jobs/([^/]+)/(run|pause|resume)$',
    ).firstMatch(path);
    if (req.method == 'POST' && jobActionMatch != null) {
      final jobId = jobActionMatch.group(1)!;
      final verb = jobActionMatch.group(2);
      if (verb == 'run') {
        return _json(req, 200, {'job_id': jobId, ...runAnswer});
      }
      // pause / resume mutate the served list, so the reload the surface
      // issues afterwards reflects the new enabled state (the toggle and the
      // pill-count assertions read the reload, not the RPC's reply).
      schedulerJobs = [
        for (final job in schedulerJobs)
          job['id'] == jobId
              ? <String, dynamic>{...job, 'enabled': verb == 'resume'}
              : job,
      ];
      return _json(req, 200, {'success': true});
    }
    final jobIdMatch = RegExp(r'^/api/v1/scheduler/jobs/([^/]+)$')
        .firstMatch(path);
    if (req.method == 'DELETE' && jobIdMatch != null) {
      return _json(req, 200, {'success': true});
    }
    if (req.method == 'GET' && jobIdMatch != null) {
      return _json(req, 200, {
        'job': const <String, dynamic>{},
        'config': const <String, dynamic>{},
      });
    }

    // ----- intake -----
    if (req.method == 'GET' && path == '/api/v1/intake/status') {
      return _json(req, 200, intakeStatus);
    }

    // ----- search -----
    if (req.method == 'POST' && path == '/api/v1/search/semantic') {
      return _json(req, 200, {
        'results': searchResults,
        'mode': 'semantic',
        'err': searchErr,
      });
    }
    if (req.method == 'POST' && path == '/api/v1/search') {
      return _json(req, 200, {
        'results': searchResults,
        'count': searchResults.length,
      });
    }
    final planMatch = RegExp(r'^/api/v1/plans/([^/]+)$').firstMatch(path);
    if (req.method == 'GET' && planMatch != null) {
      return _json(req, 200, planDoc);
    }

    // ----- daemon channel (kanban board token mint) -----
    if (req.method == 'POST' && path == '/api/v1/bus/call') {
      final expires = DateTime.now().toUtc().add(const Duration(hours: 1));
      return _json(req, 200, {
        'result': {
          'token': 'board-token-e2e',
          'grants': ['board.read', 'board.mutate', 'board.takeover'],
          'expires_at': expires.toIso8601String(),
        },
      });
    }

    // ----- projects catalog (the kanban PROJECT selector + attribution) -----
    if (req.method == 'GET' && path == '/api/v1/projects') {
      return _json(req, 200, {'projects': projects});
    }
    if (req.method == 'GET' && path == '/api/v1/plans') {
      // The plans page the kanban surface derives plan->project attribution
      // from. `/api/v1/plans/{id}` is matched above and is unaffected.
      return _json(req, 200, {'plans': plans});
    }

    // ----- kanban sidecar (C4 gateway restRoutes) -----
    if (req.method == 'GET' && path == '/api/v1/board/list') {
      return _json(req, 200, {'boards': boards});
    }
    if (req.method == 'GET' && path == '/api/v1/column/list') {
      final boardId = req.uri.queryParameters['board_id'];
      final rows = columns
          .where((c) => boardId == null || c['board_id'] == boardId)
          .toList(growable: false);
      return _json(req, 200, {'columns': rows});
    }
    if (req.method == 'GET' && path == '/api/v1/card/list') {
      final boardId = req.uri.queryParameters['board_id'];
      final rows = cards
          .where((c) => boardId == null || c['board_id'] == boardId)
          .toList(growable: false);
      return _json(req, 200, {'cards': rows});
    }
    if (req.method == 'GET' && path == '/api/v1/card/timeline') {
      return _json(req, 200, {'events': timeline});
    }
    if (req.method == 'POST' && path == '/api/v1/card/move') {
      // Mirror the daemon: the card's column_id changes, so the board's
      // follow-up reload must show it in the target column.
      final cardId = '${body['card_id'] ?? ''}';
      final columnId = '${body['column_id'] ?? ''}';
      for (final card in cards) {
        if (card['id'] == cardId) card['column_id'] = columnId;
      }
      return _json(req, 200, <String, dynamic>{});
    }
    if (req.method == 'POST' && path == '/api/v1/card/takeover') {
      final cardId = '${body['card_id'] ?? ''}';
      final columnId = '${body['to_column_id'] ?? ''}';
      for (final card in cards) {
        if (card['id'] == cardId && columnId.isNotEmpty) {
          card['column_id'] = columnId;
        }
      }
      return _json(req, 200, <String, dynamic>{});
    }
    if (req.method == 'POST' && path == '/api/v1/card/comment') {
      final cardId = '${body['card_id'] ?? ''}';
      final event = {
        'id': 'ev-comment-1',
        'card_id': cardId,
        'kind': 'comment',
        'actor': 'Me',
        'body': '${body['body'] ?? ''}',
        'created_at': '2026-12-29T18:00:00Z',
      };
      return _json(req, 200, {'event': event});
    }

    return _json(req, 404, {'error': 'stub: unhandled ${req.method} $path'});
  }

  void _json(HttpRequest req, int status, Object body) {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    req.response.close();
  }
}

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

class _Harness {
  _Harness({required this.container, required this.client, this.router});

  final ProviderContainer container;
  final SdkApiClient client;
  final GoRouter? router;

  /// Drop the tree first (surface dispose hooks run), then the container
  /// (notifier dispose cancels polls), then drain the fake-async timers the
  /// live HTTP client armed.
  Future<void> dispose(WidgetTester tester) async {
    await tester.pumpWidget(const SizedBox());
    container.dispose();
    router?.dispose();
    client.dispose();
    await tester.pump();
    await tester.pump(const Duration(minutes: 6));
    await tester.pump();
  }
}

/// Live harnesses + extra disposers for the current test.
///
/// Teardown has to happen INSIDE the test body: the binding asserts "no
/// pending timers" at the end of `_runTestBody`, before package:test's
/// teardown callbacks run. [surfaceTest] wraps every case so a failing
/// assertion still drains the tree before the invariant check.
final List<_Harness> _live = [];
final List<Future<void> Function()> _extraDisposers = [];

Future<void> _drain(WidgetTester tester) async {
  for (final dispose in _extraDisposers.toList()) {
    await dispose();
  }
  _extraDisposers.clear();
  for (final harness in _live.toList()) {
    await harness.dispose(tester);
  }
  _live.clear();
}

/// A `testWidgets` that always disposes the provider container, the HTTP
/// client and the service handles before the pending-timer invariant runs.
void surfaceTest(String name, Future<void> Function(WidgetTester tester) body) {
  testWidgets(name, (tester) async {
    try {
      await body(tester);
    } finally {
      await _drain(tester);
    }
  });
}

ProviderContainer _newContainer(
  _SurfaceStub stub, {
  List<Override> overrides = const [],
}) {
  final uri = Uri.parse(stub.baseUrl);
  return ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith(
        (ref) => SdkApiClient(
          host: uri.host,
          port: uri.port,
          apiKey: _apiKey,
          scheme: 'http',
        ),
      ),
      websocketProvider.overrideWith(
        (ref) => _NoopWebSocket(uri.host, uri.port),
      ),
      ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
      ...overrides,
    ],
  );
}

/// Mount [child] on a 1600x1000 surface (the real master/detail layouts need
/// the width) and register teardown.
Future<_Harness> _pumpSurface(
  WidgetTester tester,
  _SurfaceStub stub,
  Widget child, {
  List<Override> overrides = const [],
}) async {
  final container = _newContainer(stub, overrides: overrides);
  final harness = _Harness(
    container: container,
    client: container.read(sdkClientProvider),
  );
  _live.add(harness);

  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    MaterialApp(
      home: UncontrolledProviderScope(
        container: container,
        child: Scaffold(body: child),
      ),
    ),
  );
  await tester.pump();
  return harness;
}

/// Mount [child] behind a [GoRouter] (search navigation assertions).
Future<(_Harness, GoRouter)> _pumpRouted(
  WidgetTester tester,
  _SurfaceStub stub,
  GoRouter router,
) async {
  final container = _newContainer(stub);
  final harness = _Harness(
    container: container,
    client: container.read(sdkClientProvider),
    router: router,
  );
  _live.add(harness);

  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump(const Duration(milliseconds: 50));
  return (harness, router);
}

/// Let real HTTP replies land and the tree rebuild until [ready] holds.
Future<void> _settle(
  WidgetTester tester,
  bool Function() ready, {
  required String reason,
  Duration timeout = const Duration(seconds: 15),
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
  fail('timed out waiting for: $reason');
}

/// Row-scoped finders: the filter chips share their labels with the state
/// pills ("failed" / "paused" / "ended"), so assertion text must be scoped to
/// a rendered row, never matched page-wide.
Finder _queueRow(String jobId) =>
    find.ancestor(of: find.text(jobId), matching: find.byType(InkWell)).first;

/// The value rendered inside one shared-topbar pill
/// (`surface-pill-value-<slug>`), or null when the pill is absent. Numbers are
/// scoped to their pill: the surface renders several counts at once, so a bare
/// `find.text('1')` would match whichever rendered first.
String? _pillValue(WidgetTester tester, String slug) {
  final finder = find.byKey(ValueKey('surface-pill-value-$slug'));
  if (finder.evaluate().isEmpty) return null;
  return tester.widget<Text>(finder).data;
}

Finder _automationRow(String id, Finder matching) => find.descendant(
  of: find.byKey(ValueKey('automation-$id')),
  matching: matching,
);

/// The surface has finished its first load: no spinner left. Waiting on this
/// (instead of on the expected error text) makes an honesty regression fail
/// at the assertion below with the WRONG text named, not on a timeout.
bool _loadFinished() =>
    find.byType(CircularProgressIndicator).evaluate().isEmpty;

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

Map<String, dynamic> _queueJob({
  required String id,
  required String state,
  String type = 'intake_poller',
  int priority = 2,
  int retryCount = 0,
  int maxRetries = 3,
  String error = '',
  String claimedBy = '',
}) => {
  'id': id,
  'type': type,
  'state': state,
  'priority': priority,
  'task_id': 'task-$id',
  'retry_count': retryCount,
  'max_retries': maxRetries,
  'error': error,
  'claimed_by': claimedBy,
  'created_at': '2026-12-29T10:00:00Z',
  'payload': {'issue': 540},
};

Map<String, dynamic> _dailyJob() => {
  'id': 'j-daily',
  'name': 'daily standup',
  'type': 'agent',
  'schedule': '0 9 * * *',
  'enabled': true,
  'next_run': '2026-12-30T09:00:00-07:00',
  'last_run': '2026-12-29T09:00:00-07:00',
  'run_count': 3,
  'is_running': false,
  'timing': {
    'kind': 'daily',
    'time': '09:00:00',
    'time_zone': 'America/Denver',
  },
  'target': {'kind': 'session', 'session_id': 'sess-7'},
  'config': {
    'id': 'j-daily',
    'permission': 'read-only',
    'agent_config': {'prompt': 'post the standup summary'},
    'tags': ['standup'],
  },
};

Map<String, dynamic> _pausedJob() => {
  'id': 'j-paused',
  'name': 'weekly digest',
  'type': 'agent',
  'schedule': '0 8 * * 1',
  'enabled': false,
  'run_count': 1,
  'is_running': false,
  'timing': {
    'kind': 'weekly',
    'time': '08:00:00',
    'weekdays': [1],
  },
  'config': {
    'id': 'j-paused',
    'tags': ['digest'],
  },
};

Map<String, dynamic> _endedJob() => {
  'id': 'j-ended',
  'name': 'one shot reminder',
  'type': 'reminder',
  'schedule': '',
  'enabled': false,
  'is_running': false,
  'run_count': 1,
  'one_shot_failed': true,
  'timing': {'kind': 'at', 'at': '2026-12-20T15:00:00-07:00'},
  'config': {'id': 'j-ended'},
};

Map<String, dynamic> _intakeEnabled() => {
  'enabled': true,
  'watch_repo': 'acme/widgets',
  'poll_interval': '5m0s',
  'required_labels': ['factory', 'intake'],
  'done_label': 'shipped',
  'default_employee': 'builder-01',
  'gate_command': 'make check',
  'project_number': 7,
  'poller_scheduled': true,
  'note': 'intake enabled',
};

Map<String, dynamic> _kanbanColumn(
  String id,
  String name,
  int position, {
  int wip = 0,
}) => {
  'id': id,
  'board_id': 'b1',
  'name': name,
  'position': position,
  'wip': wip,
};

Map<String, dynamic> _kanbanCard(
  String id,
  String columnId,
  String title, {
  List<String> labels = const [],
  String employeeId = '',
  String refKind = '',
  String refId = '',
  String planId = '',
  int order = 0,
}) => {
  'id': id,
  'board_id': 'b1',
  'column_id': columnId,
  'title': title,
  'ref': {'kind': refKind, 'id': refId},
  'labels': labels,
  'employee_id': employeeId,
  'plan_id': planId,
  'order': order,
};

void _scriptBoard(_SurfaceStub stub) {
  stub.boards = [
    {'id': 'b1', 'name': 'Delivery'},
  ];
  // The catalog the PROJECT selector offers, and the plans page the surface
  // attributes cards with (`card.plan_id` -> `plan.project_id`). The kanban
  // wire itself carries no project on a board or a card (kanban_scope.dart).
  stub.projects = [
    {'id': 'p-alpha', 'name': 'alpha project', 'mode': 'git'},
    {'id': 'p-beta', 'name': 'beta project', 'mode': 'git'},
  ];
  stub.plans = [
    {'id': 'plan-alpha', 'project_id': 'p-alpha'},
    {'id': 'plan-beta', 'project_id': 'p-beta'},
  ];
  stub.columns
    ..clear()
    ..addAll([
      _kanbanColumn('c-todo', 'Todo', 0),
      _kanbanColumn('c-doing', 'Doing', 1, wip: 2),
      _kanbanColumn('c-done', 'Done', 2),
    ]);
  stub.cards
    ..clear()
    ..addAll([
      _kanbanCard(
        'card-1',
        'c-todo',
        'tune the ignition',
        labels: const ['Engine'],
        employeeId: 'emp-engine',
        refKind: 'goal',
        refId: 'g-9',
        planId: 'plan-alpha',
      ),
      _kanbanCard('card-2', 'c-doing', 'wire the harness', planId: 'plan-beta'),
      // No plan provenance: the surface can never place this card in a
      // project, so a scoped board must count it as unattributed.
      _kanbanCard('card-3', 'c-done', 'ship it'),
    ]);
  stub.timeline = [
    {
      'id': 'ev-1',
      'card_id': 'card-1',
      'kind': 'comment',
      'actor': 'Jane',
      'body': 'added the harness',
      'created_at': '2026-12-29T16:00:00Z',
    },
  ];
}

/// A real [KanbanService] talking HTTP to [stub]; the mint call rides the
/// real daemon channel through [client], the event socket is silent.
KanbanService _kanbanService(SdkApiClient client, _SurfaceStub stub) {
  return KanbanService(
    host: '127.0.0.1',
    port: KanbanService.defaultSidecarPort,
    dio: Dio(
      BaseOptions(
        baseUrl: stub.baseUrl,
        connectTimeout: const Duration(seconds: 5),
        // Same posture as production: the bridge maps statuses itself.
        validateStatus: (status) => status != null && status < 500,
      ),
    ),
    tokenMinter: () => mintKanbanBoardToken(client),
    eventConnector: (uri, protocols) async => _SilentEventSocket(),
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late _SurfaceStub stub;

  setUp(() async {
    stub = await _SurfaceStub.start();
  });

  tearDown(() async {
    await stub.dispose();
  });

  // =========================================================================
  // QUEUE
  // =========================================================================
  group('queue surface', () {
    surfaceTest('renders jobs with state, retries and the stats band', (
      tester,
    ) async {
      stub.queueJobs = [
        _queueJob(id: 'job-pending-0001', state: 'pending'),
        _queueJob(
          id: 'job-failed-0002',
          state: 'failed',
          type: 'intake_poller',
          priority: 3,
          retryCount: 2,
          error: 'bolt lock timeout while claiming the job',
          claimedBy: 'agent-7',
        ),
      ];
      stub.queueStats = {
        'by_state': {'pending': 1, 'processing': 2, 'failed': 1},
        'dead_count': 1,
      };

      await _pumpSurface(tester, stub, const QueueTab());
      await _settle(
        tester,
        () => find.text('job-pending-0001').evaluate().isNotEmpty,
        reason: 'queue rows to render',
      );

      // Shared topbar: `RAIL › QUEUE` eyebrow + title + count pills. The old
      // stats band's per-state text became pills, so each number is asserted
      // inside its own pill (same datum, new host).
      expect(find.byKey(const ValueKey('surface-topbar')), findsOneWidget);
      expect(find.text('RAIL › QUEUE'), findsOneWidget);
      expect(find.text('job queue'), findsOneWidget);
      // depth = pending 1 + processing 2; running = claimed 0 + processing 2;
      // done = completed 0; the dead count rides its own pill at non-zero.
      expect(_pillValue(tester, 'depth'), '3');
      expect(_pillValue(tester, 'running'), '2');
      expect(_pillValue(tester, 'pending'), '1');
      expect(_pillValue(tester, 'done'), '0');
      expect(_pillValue(tester, 'failed'), '1');
      expect(_pillValue(tester, 'dead'), '1');

      // Rows: id, state word, attempts column, kind column.
      expect(find.text('job-pending-0001'), findsOneWidget);
      expect(find.text('job-failed-0002'), findsOneWidget);
      expect(
        find.descendant(
          of: _queueRow('job-pending-0001'),
          matching: find.text('pending'),
        ),
        findsOneWidget,
        reason: 'the pending row carries its own state word beside the dot',
      );
      expect(
        find.descendant(
          of: _queueRow('job-failed-0002'),
          matching: find.text('failed'),
        ),
        findsOneWidget,
      );
      // Attempts are their own `n/m` column (the old `retries: n/m` label is
      // gone; the datum is unchanged).
      expect(
        find.descendant(
          of: _queueRow('job-pending-0001'),
          matching: find.text('0/3'),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: _queueRow('job-failed-0002'),
          matching: find.text('2/3'),
        ),
        findsOneWidget,
      );
      // The old `kind · priority` line split: kind keeps the row column,
      // priority moved into the detail's context grid (asserted below).
      expect(
        find.descendant(
          of: _queueRow('job-pending-0001'),
          matching: find.text('intake_poller'),
        ),
        findsOneWidget,
      );

      // Master/detail: nothing selected yet, then the failed job's error.
      expect(find.text('select a job'), findsOneWidget);
      await tester.tap(find.text('job-failed-0002'));
      await tester.pump();
      expect(find.text('select a job'), findsNothing);
      expect(
        find.textContaining('bolt lock timeout while claiming the job'),
        findsOneWidget,
      );
      // The agent now shows in the row's agent column AND in the detail
      // header; both are asserted where they live.
      expect(
        find.descendant(
          of: _queueRow('job-failed-0002'),
          matching: find.text('agent-7'),
        ),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('queue-detail-pane')),
          matching: find.text('agent-7'),
        ),
        findsOneWidget,
      );
      expect(find.text('task-job-failed-0002'), findsOneWidget);
      // The priority that used to sit on the row line is in the context grid.
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('queue-detail-context')),
          matching: find.text('high'),
        ),
        findsOneWidget,
        reason: 'priority moved from the row line into the detail context',
      );

      // Happy path must not read as an error.
      expect(find.textContaining('error:'), findsNothing);
      expect(find.textContaining('no jobs'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('state filter chips narrow the visible jobs', (tester) async {
      stub.queueJobs = [
        _queueJob(id: 'job-pending-0001', state: 'pending'),
        _queueJob(id: 'job-failed-0002', state: 'failed', retryCount: 2),
        _queueJob(id: 'job-done-0003', state: 'completed'),
        _queueJob(id: 'job-running-0004', state: 'processing'),
      ];
      stub.queueStats = {
        'by_state': {
          'pending': 1,
          'completed': 1,
          'failed': 1,
          'processing': 1,
        },
      };

      await _pumpSurface(tester, stub, const QueueTab());
      await _settle(
        tester,
        () => find.text('job-done-0003').evaluate().isNotEmpty,
        reason: 'all four queue rows',
      );
      expect(find.text('job-pending-0001'), findsOneWidget);
      expect(find.text('job-failed-0002'), findsOneWidget);
      expect(find.text('job-done-0003'), findsOneWidget);
      expect(find.text('job-running-0004'), findsOneWidget);

      // Chips moved into the shared filter strip (accent-border grammar, not
      // a Material ChoiceChip), so they are addressed by their stable key.
      await tester.tap(find.byKey(const ValueKey('surface-chip-failed')));
      await tester.pump();
      expect(find.text('job-failed-0002'), findsOneWidget);
      expect(find.text('job-pending-0001'), findsNothing);
      expect(find.text('job-done-0003'), findsNothing);
      expect(find.text('job-running-0004'), findsNothing);

      // `running` folds the live states (claimed + processing) — the chip set
      // is the mockup's five, so this replaces the retired `completed` chip
      // with the equivalent "a chip narrows to exactly its state group".
      await tester.tap(find.byKey(const ValueKey('surface-chip-running')));
      await tester.pump();
      expect(find.text('job-running-0004'), findsOneWidget);
      expect(find.text('job-failed-0002'), findsNothing);
      expect(find.text('job-pending-0001'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('surface-chip-pending')));
      await tester.pump();
      expect(find.text('job-pending-0001'), findsOneWidget);
      expect(find.text('job-running-0004'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('surface-chip-all')));
      await tester.pump();
      expect(find.text('job-pending-0001'), findsOneWidget);
      expect(find.text('job-failed-0002'), findsOneWidget);
      expect(find.text('job-done-0003'), findsOneWidget);
      expect(find.text('job-running-0004'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('search narrows by id, kind and agent', (tester) async {
      stub.queueJobs = [
        _queueJob(
          id: 'job-pending-0001',
          state: 'pending',
          type: 'queue.sweep',
        ),
        _queueJob(
          id: 'job-failed-0002',
          state: 'failed',
          type: 'intake_poller',
          error: 'worker lease lost',
        ),
      ];
      stub.queueStats = {
        'by_state': {'pending': 1, 'failed': 1},
      };

      await _pumpSurface(tester, stub, const QueueTab());
      await _settle(
        tester,
        () => find.text('job-failed-0002').evaluate().isNotEmpty,
        reason: 'both queue rows',
      );

      // Search reads id / kind / agent only: 'lease' appears in the failed
      // job's ERROR text, which is not searched, so nothing matches.
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'lease',
      );
      await tester.pump();
      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);

      // 'poller' matches the kind column of the failed job.
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'poller',
      );
      await tester.pump();
      // ignore: avoid_print
      expect(find.text('job-failed-0002'), findsOneWidget);
      expect(find.text('job-pending-0001'), findsNothing);

      // 'job-pending' matches the id of the other one.
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'job-pending',
      );
      await tester.pump();
      expect(find.text('job-pending-0001'), findsOneWidget);
      expect(find.text('job-failed-0002'), findsNothing);

      // A filter that matches nothing offers the inline escape, and taking it
      // clears the search too (not just the chip).
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'no-such-job',
      );
      await tester.pump();
      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);
      expect(find.text('no jobs match this filter'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('surface-empty-escape')));
      await tester.pump();
      expect(find.text('job-pending-0001'), findsOneWidget);
      expect(find.text('job-failed-0002'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('retry fires from the detail and the row menu', (tester) async {
      stub.queueJobs = [
        _queueJob(
          id: 'job-failed-0002',
          state: 'failed',
          retryCount: 2,
          error: 'bolt lock timeout',
        ),
      ];
      stub.queueStats = {
        'by_state': {'failed': 1},
      };

      await _pumpSurface(tester, stub, const QueueTab());
      await _settle(
        tester,
        () => find.text('job-failed-0002').evaluate().isNotEmpty,
        reason: 'the failed row',
      );

      await tester.tap(find.text('job-failed-0002'));
      await tester.pump();
      final before = stub.count(
        '/api/v1/queue/jobs/job-failed-0002/retry',
        method: 'POST',
      );
      await tester.tap(find.byKey(const ValueKey('queue-action-retry')));
      await _settle(
        tester,
        () =>
            stub.count(
              '/api/v1/queue/jobs/job-failed-0002/retry',
              method: 'POST',
            ) >
            before,
        reason: 'POST /queue/jobs/{id}/retry from the detail action',
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('refresh re-issues the jobs + stats calls', (tester) async {
      stub.queueJobs = [_queueJob(id: 'job-pending-0001', state: 'pending')];
      stub.queueStats = {
        'by_state': {'pending': 1},
      };

      await _pumpSurface(tester, stub, const QueueTab());
      await _settle(
        tester,
        () => find.text('job-pending-0001').evaluate().isNotEmpty,
        reason: 'first queue load',
      );

      final jobsBefore = stub.count('/api/v1/queue/jobs');
      final statsBefore = stub.count('/api/v1/queue/stats');
      expect(jobsBefore, greaterThanOrEqualTo(1));
      expect(statsBefore, greaterThanOrEqualTo(1));

      await tester.tap(findByTooltip('refresh'));
      await _settle(
        tester,
        () =>
            stub.count('/api/v1/queue/jobs') > jobsBefore &&
            stub.count('/api/v1/queue/stats') > statsBefore,
        reason: 'refresh to re-issue GET /queue/jobs and /queue/stats',
      );
      expect(stub.count('/api/v1/queue/jobs'), greaterThan(jobsBefore));
      expect(
        stub.count('/api/v1/queue/stats'),
        greaterThan(statsBefore),
        reason: 'the stats band reloads with the rows',
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a 5xx names the failure and never reads as "no jobs"', (
      tester,
    ) async {
      stub.fail['/api/v1/queue/jobs'] = (
        status: 500,
        message: 'queue store unavailable: bolt lock timeout',
      );

      await _pumpSurface(tester, stub, const QueueTab());
      await _settle(
        tester,
        _loadFinished,
        reason: 'the queue load to finish (rows, error or empty state)',
      );

      expect(find.textContaining('failed to load queue'), findsOneWidget);
      expect(
        find.textContaining('queue store unavailable: bolt lock timeout'),
        findsOneWidget,
      );
      // Honesty: a failed load must not look like an empty queue, and the
      // stats band must say it has nothing instead of spinning forever.
      expect(find.text('no jobs'), findsNothing);
      expect(find.text('stats unavailable'), findsOneWidget);
      expect(find.textContaining('loading statistics'), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });

  // =========================================================================
  // AUTOMATIONS
  // =========================================================================
  group('automations surface', () {
    surfaceTest(
      'renders the shared topbar, pills, every rule and its humanised schedule',
      (tester) async {
        stub.schedulerJobs = [_dailyJob(), _pausedJob(), _endedJob()];

        await _pumpSurface(tester, stub, const AutomationsTab());
        await _settle(
          tester,
          () => find.text('daily standup').evaluate().isNotEmpty,
          reason: 'automation rows',
        );

        // Topbar (shared kit): eyebrow, title, the three mockup pills.
        expect(find.text('automations'), findsOneWidget);
        expect(find.text('RAIL › AUTOMATIONS'), findsOneWidget);
        // enabled / paused counts cover the live rules only (the ended
        // one-shot is neither); next run is humanised, not a timestamp.
        expect(_pillValue(tester, 'enabled'), '1');
        expect(_pillValue(tester, 'paused'), '1');
        expect(_pillValue(tester, 'next-run'), isNot('-'));
        // The default chip is `all` (the mockup's strip), so every rule shows.
        expect(find.text('daily standup'), findsOneWidget);
        expect(find.text('weekly digest'), findsOneWidget);
        expect(find.text('one shot reminder'), findsOneWidget);
        // Humanised schedules (mockup vocabulary).
        expect(find.text('daily at 09:00'), findsOneWidget);
        expect(find.text('mon 08:00'), findsOneWidget);
        expect(find.text('one-shot'), findsOneWidget);
        // The state word rides the row (never colour-only): the ended rule
        // spells `ended` in its next-run column, the live rule counts down.
        expect(
          tester
              .widget<Text>(
                find.byKey(const ValueKey('automation-j-ended-next')),
              )
              .data,
          'ended',
        );
        expect(
          tester
              .widget<Text>(
                find.byKey(const ValueKey('automation-j-daily-next')),
              )
              .data,
          matches(RegExp(r'^(in |\d+[smhd] ago)')),
        );
        expect(find.text('no automations match this filter'), findsNothing);
        expect(find.textContaining('error:'), findsNothing);

        // The list only knows what the wire gave it.
        expect(
          stub.count('/api/v1/scheduler/jobs'),
          greaterThanOrEqualTo(1),
          reason: 'the tab refreshes the scheduler list on mount',
        );
        expect(tester.takeException(), isNull);
      },
    );

    surfaceTest('filter chips and the search field narrow the rules', (
      tester,
    ) async {
      stub.schedulerJobs = [_dailyJob(), _pausedJob(), _endedJob()];

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'automation rows',
      );

      // Shared strip chips (`surface-chip-<id>`), not local ChoiceChips.
      await tester.tap(find.byKey(const ValueKey('surface-chip-all')));
      await _settle(
        tester,
        () => find.text('one shot reminder').evaluate().isNotEmpty,
        reason: 'all bucket to show every rule',
      );
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);
      expect(
        _automationRow('j-ended', find.text('one shot reminder')),
        findsOneWidget,
        reason: 'the ended rule carries its own row',
      );

      await tester.tap(find.byKey(const ValueKey('surface-chip-ended')));
      await tester.pump();
      expect(find.text('one shot reminder'), findsOneWidget);
      expect(find.text('daily standup'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('surface-chip-paused')));
      await tester.pump();
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsNothing);
      expect(find.text('mon 08:00'), findsOneWidget);

      // Search rule (mockup set: name / target / schedule).
      await tester.tap(find.byKey(const ValueKey('surface-chip-all')));
      await tester.pump();
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'standup',
      );
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);
      expect(find.text('one shot reminder'), findsNothing);

      // Target text reaches the search too (j-daily targets session sess-7).
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'sess-7',
      );
      await tester.pump();
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.text('weekly digest'), findsNothing);

      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'no-such-rule',
      );
      await tester.pump();
      expect(find.text('no automations match this filter'), findsOneWidget);
      expect(find.textContaining('no automations yet'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('E-7: a failed rule load never reads as "no automations yet"', (
      tester,
    ) async {
      stub.fail['/api/v1/scheduler/jobs'] = (
        status: 500,
        message: 'scheduler backend down: boltdb lock timeout',
      );

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        _loadFinished,
        reason: 'the scheduler load to finish (rows, error or empty state)',
      );

      // The E-7 class: a load that FAILED must not render the same text a
      // healthy-but-empty daemon renders.
      expect(find.textContaining('error:'), findsOneWidget);
      expect(
        find.textContaining('scheduler backend down: boltdb lock timeout'),
        findsOneWidget,
      );
      expect(find.textContaining('no automations yet'), findsNothing);
      expect(find.text('no automations match this filter'), findsNothing);

      // ... and a retry that succeeds replaces the error with rows.
      stub.fail.remove('/api/v1/scheduler/jobs');
      stub.schedulerJobs = [_dailyJob()];
      await tester.tap(findByTooltip('refresh'));
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'retry to load the rule list',
      );
      expect(find.text('daily standup'), findsOneWidget);
      expect(find.textContaining('error:'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('run now issues POST .../run and pins a floor refusal', (
      tester,
    ) async {
      stub.schedulerJobs = [_dailyJob()];
      stub.runAnswer = {
        'success': false,
        'error': 'run refused: floor ends in 4m',
      };

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'automation row',
      );

      // The shared kebab renders `⋯` (no icon): open it from its row key, then
      // pick the shared menu item (`surface-menu-<id>`).
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-j-daily-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('surface-menu-run')));
      await _settle(
        tester,
        () => find
            .textContaining('run refused: floor ends in 4m')
            .evaluate()
            .isNotEmpty,
        reason: 'the floor refusal pinned onto the row',
      );

      expect(
        stub.count('/api/v1/scheduler/jobs/j-daily/run', method: 'POST'),
        1,
        reason: 'the row action must POST the run endpoint for THAT job id',
      );
      expect(
        _automationRow('j-daily', find.textContaining('run refused')),
        findsOneWidget,
        reason: 'the refusal is pinned on the row that owns the rule',
      );
      // The row survives the reload, still naming the rule.
      expect(find.text('daily standup'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('the inline toggle flips enabled and updates the pill count', (
      tester,
    ) async {
      stub.schedulerJobs = [_dailyJob(), _pausedJob(), _endedJob()];

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'automation rows',
      );
      expect(_pillValue(tester, 'enabled'), '1');
      expect(_pillValue(tester, 'paused'), '1');

      await tester.tap(find.byKey(const ValueKey('automation-j-daily-toggle')));
      // The reload is what carries the new state: settle on the pill count
      // moving, not on the row simply still being there.
      await _settle(
        tester,
        () => _pillValue(tester, 'enabled') == '0',
        reason: 'the pause to land and the enabled pill to drop',
      );

      expect(
        stub.count('/api/v1/scheduler/jobs/j-daily/pause', method: 'POST'),
        1,
        reason: 'the toggle must POST the pause endpoint for THAT job id',
      );
      expect(_pillValue(tester, 'paused'), '2');
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('automation-j-daily-next')))
            .data,
        'paused',
        reason: 'the row says `paused` in words, not just by colour',
      );

      // Flip it back: resume, and the count returns.
      await tester.tap(find.byKey(const ValueKey('automation-j-daily-toggle')));
      await _settle(
        tester,
        () => _pillValue(tester, 'enabled') == '1',
        reason: 'the resume to land and the pill to recover',
      );
      expect(
        stub.count('/api/v1/scheduler/jobs/j-daily/resume', method: 'POST'),
        1,
      );
      expect(_pillValue(tester, 'paused'), '1');
      expect(tester.takeException(), isNull);
    });

    surfaceTest('row select retargets the detail pane', (tester) async {
      stub.schedulerJobs = [_dailyJob(), _pausedJob(), _endedJob()];

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'automation rows',
      );

      // Nothing selected on mount.
      expect(find.text('select an automation'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('automation-j-daily')));
      await _settle(
        tester,
        () => find
            .byKey(const ValueKey('automation-detail-j-daily'))
            .evaluate()
            .isNotEmpty,
        reason: 'the detail pane to follow the row',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('automation-detail-title')))
            .data,
        'daily standup',
      );
      // The RULE block reads the wire only.
      expect(
        (tester.widget<SelectableText>(
          find.byKey(const ValueKey('automation-detail-rule-trigger')),
        )).data,
        'daily at 09:00',
      );
      expect(
        (tester.widget<SelectableText>(
          find.byKey(const ValueKey('automation-detail-rule-target')),
        )).data,
        'session sess-7',
      );
      expect(
        (tester.widget<SelectableText>(
          find.byKey(const ValueKey('automation-detail-rule-permissions')),
        )).data,
        'read-only',
      );
      // No retry-policy field exists on the scheduler wire: `-`, never a
      // plausible invention.
      expect(
        (tester.widget<SelectableText>(
          find.byKey(const ValueKey('automation-detail-rule-on failure')),
        )).data,
        '-',
      );
      // The history route the detail pane reads (settled on, because the page
      // is issued in a post-frame callback and lands asynchronously).
      await _settle(
        tester,
        () => stub.count('/api/v1/scheduler/jobs/j-daily/history') >= 1,
        reason: 'the first history page for the selected rule',
      );

      await tester.tap(find.byKey(const ValueKey('automation-j-paused')));
      await _settle(
        tester,
        () => find
            .byKey(const ValueKey('automation-detail-j-paused'))
            .evaluate()
            .isNotEmpty,
        reason: 'the detail pane to retarget',
      );
      expect(
        find.byKey(const ValueKey('automation-detail-j-daily')),
        findsNothing,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('automation-detail-title')))
            .data,
        'weekly digest',
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('the detail pane renders the recent records from the wire', (
      tester,
    ) async {
      stub.schedulerJobs = [_dailyJob()];
      // Receipts as the daemon writes them (internal/scheduler/receipts.go):
      // scheduled_at / delivered_at / status / prompt / message_id.
      stub.schedulerHistory = [
        {
          'message_id': 'msg-1',
          'schedule_id': 'j-daily',
          'scheduled_at': '2026-12-29T09:00:00-07:00',
          'delivered_at': '2026-12-29T09:00:07-07:00',
          'status': 'delivered',
          'target_session_id': 'sess-7',
          'prompt': 'post the standup summary',
        },
        {
          'message_id': 'msg-2',
          'schedule_id': 'j-daily',
          'scheduled_at': '2026-12-29T08:00:00-07:00',
          'status': 'in_flight',
          'target_session_id': 'sess-7',
          'prompt': 'post the standup summary',
          'recovery_note': 'redelivered after crash',
        },
      ];

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'automation rows',
      );
      await tester.tap(find.byKey(const ValueKey('automation-j-daily')));
      await _settle(
        tester,
        () => find
            .byKey(const ValueKey('automation-record-msg-2'))
            .evaluate()
            .isNotEmpty,
        reason: 'the receipts page to render in the detail pane',
      );

      // Row 1: delivered -> the ok word, the 7s delivery latency, and the
      // prompt's first line as the result.
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('automation-record-outcome-msg-1')),
            )
            .data,
        'ok',
      );
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('automation-detail-j-daily')),
          matching: find.textContaining('7s'),
        ),
        findsOneWidget,
        reason: 'the duration column is the delivery latency (7s here)',
      );
      expect(
        find.text('post the standup summary'),
        findsWidgets,
        reason: 'the receipt prompt is the records result column',
      );
      // Row 2: in flight -> its word (never colour-only) + the recovery note.
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('automation-record-outcome-msg-2')),
            )
            .data,
        'in flight',
      );
      expect(find.text('redelivered after crash'), findsOneWidget);
      // The section says what its duration column really is.
      expect(
        find.byKey(const ValueKey('automation-records-note')),
        findsOneWidget,
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('show all clears both the chip filter and the search text', (
      tester,
    ) async {
      stub.schedulerJobs = [_dailyJob(), _pausedJob(), _endedJob()];

      await _pumpSurface(tester, stub, const AutomationsTab());
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'automation rows',
      );

      // A chip FILTER plus a SEARCH that match nothing together.
      await tester.tap(find.byKey(const ValueKey('surface-chip-paused')));
      await tester.pump();
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'no-such-rule',
      );
      await tester.pump();
      expect(find.text('no automations match this filter'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('surface-empty-escape')));
      await _settle(
        tester,
        () => find.text('daily standup').evaluate().isNotEmpty,
        reason: 'the escape to restore the rows',
      );

      // The search field is cleared, not just the chip...
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('surface-filter-search')),
            )
            .controller
            ?.text,
        isEmpty,
        reason: 'show all clears the search field too',
      );
      // ...and every rule is back.
      expect(find.text('weekly digest'), findsOneWidget);
      expect(find.text('one shot reminder'), findsOneWidget);
      expect(find.text('no automations match this filter'), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });

  // =========================================================================
  // INTAKE
  // =========================================================================
  group('intake surface', () {
    surfaceTest('renders the status report rows from the bridge', (
      tester,
    ) async {
      stub.intakeStatus = _intakeEnabled();

      await _pumpSurface(tester, stub, const IntakeTab());
      await _settle(
        tester,
        () => find.text('watch_repo').evaluate().isNotEmpty,
        reason: 'the intake report rows',
      );

      expect(find.text('intake status'), findsOneWidget);
      // Label -> value pairs (the report IS the list on this surface).
      expect(find.text('enabled'), findsWidgets);
      expect(find.text('watch_repo'), findsOneWidget);
      expect(find.text('acme/widgets'), findsOneWidget);
      expect(find.text('interval'), findsOneWidget);
      expect(find.text('5m0s'), findsOneWidget);
      expect(find.text('labels'), findsOneWidget);
      expect(find.text('factory, intake'), findsOneWidget);
      expect(find.text('done_label'), findsOneWidget);
      expect(find.text('shipped'), findsOneWidget);
      expect(find.text('employee'), findsOneWidget);
      expect(find.text('builder-01'), findsOneWidget);
      expect(find.text('gate'), findsOneWidget);
      expect(find.text('make check'), findsOneWidget);
      expect(find.text('project'), findsOneWidget);
      expect(find.text('#7'), findsOneWidget);
      expect(find.text('poll job'), findsOneWidget);
      expect(find.text('scheduled (intake_poller)'), findsOneWidget);

      expect(
        stub.count('/api/v1/intake/status'),
        greaterThanOrEqualTo(1),
        reason: 'the tab loads intake.status on mount',
      );
      expect(find.textContaining('intake error'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a disabled intake collapses to its note, not empty rows', (
      tester,
    ) async {
      stub.intakeStatus = {
        'enabled': false,
        'note': 'No [intake] block configured',
      };

      await _pumpSurface(tester, stub, const IntakeTab());
      await _settle(
        tester,
        () => find.text('status').evaluate().isNotEmpty,
        reason: 'the disabled intake note',
      );

      expect(find.text('status'), findsOneWidget);
      expect(find.text('no [intake] block configured'), findsOneWidget);
      expect(find.text('watch_repo'), findsNothing);
      expect(find.text('poll job'), findsNothing);
      expect(find.textContaining('intake error'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a 5xx shows the specific intake error and retries clean', (
      tester,
    ) async {
      stub.fail['/api/v1/intake/status'] = (
        status: 500,
        message: 'intake bridge unavailable: rpc timeout',
      );

      await _pumpSurface(tester, stub, const IntakeTab());
      await _settle(
        tester,
        _loadFinished,
        reason: 'the intake load to finish (snapshot or error)',
      );

      expect(find.textContaining('intake error'), findsOneWidget);
      expect(find.textContaining('rpc timeout'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
      expect(find.text('intake status'), findsOneWidget);

      stub.fail.remove('/api/v1/intake/status');
      stub.intakeStatus = _intakeEnabled();
      await tester.tap(find.text('retry'));
      await _settle(
        tester,
        () => find.text('acme/widgets').evaluate().isNotEmpty,
        reason: 'retry to load the intake snapshot',
      );
      expect(find.text('acme/widgets'), findsOneWidget);
      expect(find.textContaining('intake error'), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });

  // =========================================================================
  // SEARCH
  // =========================================================================
  group('search surface', () {
    GoRouter router() => GoRouter(
      initialLocation: '/tools/search',
      routes: [
        GoRoute(
          path: '/tools/search',
          builder: (context, state) => const Scaffold(body: SearchPanel()),
        ),
        GoRoute(
          path: '/plans',
          builder: (context, state) => Scaffold(
            body: Consumer(
              builder: (context, ref, _) {
                final project = ref.watch(activeProjectProvider)?.id;
                final plan = ref.watch(selectedPlanIdProvider);
                return Text(
                  'plans route project=$project plan=$plan',
                  key: const ValueKey('plans-route'),
                );
              },
            ),
          ),
        ),
      ],
    );

    surfaceTest('a query hits /search/semantic and renders grouped results', (
      tester,
    ) async {
      stub.searchResults = [
        {
          'type': 'session',
          'id': 'session-e2e-1',
          'title': 'e2e search hit',
          'snippet': 'match snippet',
          'relevance': 0.9,
        },
        {
          'type': 'task',
          'id': 'task-e2e-1',
          'title': 'e2e task hit',
          'snippet': '',
          'relevance': 0.5,
        },
      ];

      await _pumpRouted(tester, stub, router());
      await tester.enterText(find.byType(TextField).first, 'e2e');
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pump();

      await _settle(
        tester,
        () => find.text('e2e search hit').evaluate().isNotEmpty,
        reason: 'search results to render',
      );

      expect(find.text('e2e search hit'), findsOneWidget);
      expect(find.text('match snippet'), findsOneWidget);
      expect(find.text('relevance: 90%'), findsOneWidget);
      expect(find.text('e2e task hit'), findsOneWidget);
      // Group headers are per type.
      expect(find.text('sessions'), findsOneWidget);
      expect(find.text('tasks'), findsOneWidget);
      expect(find.text('mode: semantic'), findsOneWidget);

      final body = stub
          .hits('/api/v1/search/semantic', method: 'POST')
          .single
          .body;
      expect(body['query'], 'e2e');
      expect(body['scope'], '');
      expect(body.containsKey('mode'), isFalse);
      expect(stub.count('/api/v1/search', method: 'POST'), 0);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('no matches shows the empty state, not an error', (
      tester,
    ) async {
      stub.searchResults = const [];

      await _pumpRouted(tester, stub, router());
      await tester.enterText(find.byType(TextField).first, 'zzz-nothing');
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pump();

      await _settle(
        tester,
        () => find.textContaining('no results for').evaluate().isNotEmpty,
        reason: 'the no-results empty state',
      );

      expect(find.text('no results for "zzz-nothing"'), findsOneWidget);
      expect(find.textContaining('search failed'), findsNothing);
      expect(
        find.text('search across sessions, tasks, memories, and plans'),
        findsNothing,
        reason: 'the idle hint is not the no-match state',
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a plan result from another project lands on that project', (
      tester,
    ) async {
      stub.searchResults = [
        {
          'type': 'plan',
          'id': 'plan-e2e-7',
          'title': 'cross project plan',
          'snippet': 'lives in proj-other',
          'relevance': 0.8,
        },
      ];
      stub.planDoc = {
        'id': 'plan-e2e-7',
        'project_id': 'proj-other',
        'name': 'cross project plan',
      };

      final (_, routed) = await _pumpRouted(tester, stub, router());
      await tester.enterText(find.byType(TextField).first, 'cross');
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pump();

      await _settle(
        tester,
        () => find.text('cross project plan').evaluate().isNotEmpty,
        reason: 'the cross-project plan result',
      );
      await tester.tap(find.text('cross project plan'));

      await _settle(
        tester,
        () =>
            routed.state.uri.path == '/plans' &&
            find.byKey(const ValueKey('plans-route')).evaluate().isNotEmpty,
        reason: 'navigation to the plans surface',
      );

      expect(routed.state.uri.path, '/plans');
      expect(
        find.text('plans route project=proj-other plan=plan-e2e-7'),
        findsOneWidget,
        reason: 'the result must select BOTH the plan and its owning project',
      );
      expect(
        stub.count('/api/v1/plans/plan-e2e-7'),
        1,
        reason: 'the owning project is resolved from the plan document',
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a 5xx names the search failure instead of "no results"', (
      tester,
    ) async {
      stub.fail['/api/v1/search/semantic'] = (
        status: 500,
        message: 'search index is rebuilding (fts5)',
      );

      await _pumpRouted(tester, stub, router());
      await tester.enterText(find.byType(TextField).first, 'e2e');
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pump();

      await _settle(
        tester,
        () =>
            find
                .textContaining('search index is rebuilding')
                .evaluate()
                .isNotEmpty ||
            find.textContaining('no results for').evaluate().isNotEmpty,
        reason: 'the search request to resolve (error or empty state)',
      );

      expect(
        find.textContaining('search index is rebuilding (fts5)'),
        findsOneWidget,
      );
      expect(find.textContaining('no results for'), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });

  // =========================================================================
  // KANBAN (the surface with zero coverage before this file)
  // =========================================================================
  group('kanban surface', () {
    Future<_Harness> pumpBoard(
      WidgetTester tester, {
      KanbanService? service,
    }) async {
      final containerProbe = _newContainer(stub);
      final client = containerProbe.read(sdkClientProvider);
      containerProbe.dispose();
      final boardService = service ?? _kanbanService(client, stub);
      final harness = await _pumpSurface(
        tester,
        stub,
        const KanbanTab(),
        overrides: [kanbanServiceProvider.overrideWithValue(boardService)],
      );
      // Dispose inside the drain, before the pending-timer invariant.
      _extraDisposers.add(boardService.dispose);
      return harness;
    }

    /// One row of the OPEN move menu. The strip's column pills carry the same
    /// column words, so a target is addressed inside the menu.
    Finder menuWord(String word) => find.descendant(
      of: find.byType(MeeptMenuRow<String>),
      matching: find.text(word),
    );

    surfaceTest('board renders columns with the wip legend and their cards', (
      tester,
    ) async {
      _scriptBoard(stub);

      await pumpBoard(tester);
      await _settle(
        tester,
        () => find.text('tune the ignition').evaluate().isNotEmpty,
        reason: 'board columns and cards',
      );

      // The surface is on the shared kit: `RAIL › KANBAN` / `board` + one
      // pill per column counted from the visible board (the old bespoke
      // `kanban board` header and its dropdown are gone; every datum stays).
      expect(find.byKey(const ValueKey('surface-topbar')), findsOneWidget);
      expect(find.text('RAIL › KANBAN'), findsOneWidget);
      expect(find.text('board'), findsOneWidget);
      expect(_pillValue(tester, 'todo'), '1');
      expect(_pillValue(tester, 'doing'), '1/2');
      expect(_pillValue(tester, 'done'), '1');
      // Header legends mirror the TUI columnLegend().
      expect(find.text('todo (1)'), findsOneWidget);
      expect(find.text('doing (1/2 wip)'), findsOneWidget);
      expect(find.text('done (1)'), findsOneWidget);

      // Card content: title verbatim, ref kind + employee lowercased, labels
      // lowercased at render.
      expect(find.text('tune the ignition'), findsOneWidget);
      expect(find.text('goal'), findsOneWidget);
      expect(find.text('emp emp-engine'), findsOneWidget);
      expect(find.text('engine'), findsOneWidget);
      expect(find.text('wire the harness'), findsOneWidget);
      expect(find.text('ship it'), findsOneWidget);

      // Transport: the board, its columns, its cards and the event socket's
      // mint all came over real HTTP.
      expect(stub.count('/api/v1/board/list'), greaterThanOrEqualTo(1));
      expect(stub.hits('/api/v1/column/list').single.query['board_id'], 'b1');
      expect(stub.hits('/api/v1/card/list').single.query['board_id'], 'b1');
      expect(
        stub.count('/api/v1/bus/call', method: 'POST'),
        greaterThanOrEqualTo(1),
        reason: 'the bridge mints a board-only token through the daemon',
      );
      // The board carries no per-surface project selector (B-17): it follows
      // the app-wide top-bar picker only, so nothing is scoped yet.
      expect(find.byKey(const ValueKey('surface-scope')), findsNothing);
      expect(find.textContaining('kanban error'), findsNothing);
      expect(find.text('sidecar not running'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest(
      'the board follows the app-wide top-bar project, never a local override',
      (tester) async {
        _scriptBoard(stub);

        final harness = await pumpBoard(tester);
        await _settle(
          tester,
          () => find.text('tune the ignition').evaluate().isNotEmpty,
          reason: 'board columns and cards',
        );
        expect(find.text('wire the harness'), findsOneWidget);
        expect(find.text('ship it'), findsOneWidget);
        expect(
          find.byKey(const ValueKey('surface-scope')),
          findsNothing,
          reason: 'B-17: no per-surface project override selector',
        );

        // The app-wide top-bar project is the ONLY scope control: narrowing it
        // reads the plans catalog (the only real card->project edge) and
        // filters client-side.
        harness.container.read(activeProjectProvider.notifier).state =
            const Project(id: 'p-alpha', name: 'alpha project');
        await _settle(
          tester,
          () =>
              find.text('wire the harness').evaluate().isEmpty &&
              find.text('tune the ignition').evaluate().isNotEmpty,
          reason: 'the board to narrow to the app-wide alpha project',
        );
        expect(
          stub.count('/api/v1/plans'),
          greaterThanOrEqualTo(1),
          reason: 'attribution comes from the plans catalog, not a guess',
        );
        // The beta card is another project's; the plan-less card cannot be
        // attributed at all — both are hidden and BOTH are counted in words.
        expect(find.text('tune the ignition'), findsOneWidget);
        expect(find.text('wire the harness'), findsNothing);
        expect(find.text('ship it'), findsNothing);
        expect(_pillValue(tester, 'todo'), '1');
        expect(_pillValue(tester, 'doing'), '0/2');
        expect(_pillValue(tester, 'done'), '0');
        final note = tester
            .widget<Text>(find.byKey(const ValueKey('kanban-scope-note')))
            .data;
        expect(note, contains('hiding 2 cards'));
        expect(note, contains('1 in other project'));
        expect(note, contains('1 unattributed'));

        // ... and clearing the app-wide project restores the whole board.
        harness.container.read(activeProjectProvider.notifier).state = null;
        await _settle(
          tester,
          () => find.text('wire the harness').evaluate().isNotEmpty,
          reason: 'every card back under all projects',
        );
        expect(find.text('ship it'), findsOneWidget);
        expect(find.byKey(const ValueKey('kanban-scope-note')), findsNothing);
        expect(tester.takeException(), isNull);
      },
    );

    surfaceTest('a card tap opens the detail sheet with its timeline', (
      tester,
    ) async {
      _scriptBoard(stub);

      await pumpBoard(tester);
      await _settle(
        tester,
        () => find.text('tune the ignition').evaluate().isNotEmpty,
        reason: 'the board to render',
      );

      await tester.tap(find.byKey(const ValueKey('kanban-card-card-1')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      await _settle(
        tester,
        () => find
            .textContaining('comment by jane added the harness')
            .evaluate()
            .isNotEmpty,
        reason: 'the sheet to load the card timeline',
      );

      expect(find.text('timeline'), findsOneWidget);
      expect(
        find.text('in todo · ref goal/g-9 · emp emp-engine'),
        findsOneWidget,
        reason: 'the sheet names the card column and provenance',
      );
      expect(
        find.textContaining('comment by jane added the harness'),
        findsOneWidget,
      );
      expect(
        stub.hits('/api/v1/card/timeline').single.query['card_id'],
        'card-1',
      );

      // Commenting is the sheet's only mutation: assert the exact call.
      await tester.enterText(
        find.byKey(const ValueKey('kanban-comment-input')),
        'picked up the thread',
      );
      await tester.tap(find.byKey(const ValueKey('kanban-comment-send')));
      await _settle(
        tester,
        () => find
            .textContaining('comment by me picked up the thread')
            .evaluate()
            .isNotEmpty,
        reason: 'the posted comment to join the timeline',
      );

      final comment = stub
          .hits('/api/v1/card/comment', method: 'POST')
          .single
          .body;
      expect(comment['card_id'], 'card-1');
      expect(comment['body'], 'picked up the thread');
      expect(
        find.textContaining('comment by me picked up the thread'),
        findsOneWidget,
      );
      expect(find.textContaining('comment failed'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('moving a card issues POST /card/move and re-reads the board', (
      tester,
    ) async {
      _scriptBoard(stub);

      await pumpBoard(tester);
      await _settle(
        tester,
        () => find.text('tune the ignition').evaluate().isNotEmpty,
        reason: 'the board to render',
      );
      expect(find.text('todo (1)'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('kanban-move-card-1')));
      await tester.pumpAndSettle();
      await tester.tap(menuWord('doing'));
      await _settle(
        tester,
        () => find.text('doing (2/2 wip)').evaluate().isNotEmpty,
        reason: 'the board to reload with the moved card',
      );

      final move = stub.hits('/api/v1/card/move', method: 'POST').single.body;
      expect(move['card_id'], 'card-1');
      expect(move['column_id'], 'c-doing');
      expect(
        move.containsKey('actor'),
        isFalse,
        reason: 'the view moves as the human actor, no override is sent',
      );

      // The follow-up read is the source of truth: legends moved with it.
      expect(find.text('todo (0)'), findsOneWidget);
      expect(find.text('doing (2/2 wip)'), findsOneWidget);
      expect(find.text('done (1)'), findsOneWidget);
      expect(
        find.text('moved "tune the ignition" to doing'),
        findsOneWidget,
        reason: 'the move is confirmed in the surface, not silently',
      );
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a lease-held move offers takeover and posts the takeover', (
      tester,
    ) async {
      _scriptBoard(stub);
      stub.fail['/api/v1/card/move'] = (
        status: 502,
        message: 'lease held by episode-7 since 2026-12-29T08:00:00Z',
      );

      await pumpBoard(tester);
      await _settle(
        tester,
        () => find.text('tune the ignition').evaluate().isNotEmpty,
        reason: 'the board to render',
      );

      await tester.tap(find.byKey(const ValueKey('kanban-move-card-1')));
      await tester.pumpAndSettle();
      await tester.tap(menuWord('doing'));
      await _settle(
        tester,
        () => find.textContaining('lease held by').evaluate().isNotEmpty,
        reason: 'the C10 lease refusal snackbar',
      );

      expect(find.textContaining('lease held by episode-7'), findsOneWidget);
      expect(find.text('takeover'), findsOneWidget);

      // The snackbar is still sliding in when the text first appears; let the
      // entrance animation finish or the action's tap target is off-screen.
      await tester.pump(const Duration(milliseconds: 400));
      await tester.tap(find.text('takeover'));
      await _settle(
        tester,
        () => stub.hits('/api/v1/card/takeover', method: 'POST').isNotEmpty,
        reason: 'the takeover call',
      );

      final takeover = stub
          .hits('/api/v1/card/takeover', method: 'POST')
          .single
          .body;
      expect(takeover['card_id'], 'card-1');
      expect(takeover['to_column_id'], 'c-doing');
      expect(tester.takeException(), isNull);
    });

    surfaceTest('an empty board renders the explicit empty states', (
      tester,
    ) async {
      // 1. A board with columns but no cards: per-column empty state.
      _scriptBoard(stub);
      stub.cards.clear();

      await pumpBoard(tester);
      await _settle(
        tester,
        () => find.text('todo (0)').evaluate().isNotEmpty,
        reason: 'the columns to render empty',
      );
      expect(find.text('no cards'), findsNWidgets(3));
      expect(find.text('todo (0)'), findsOneWidget);
      expect(find.textContaining('no boards found'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('an account with no boards says so instead of a blank pane', (
      tester,
    ) async {
      stub.boards = const [];
      stub.columns.clear();
      stub.cards.clear();

      await pumpBoard(tester);
      await _settle(
        tester,
        () => find.text('no boards yet').evaluate().isNotEmpty,
        reason: 'the no-boards empty state',
      );

      // C-19: an empty collection is an empty state, not a failure.
      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);
      expect(find.text('no boards yet'), findsOneWidget);
      expect(find.textContaining('kanban error'), findsNothing);
      expect(find.text('retry'), findsNothing);
      expect(find.text('no columns yet'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('a 5xx from the sidecar names the upstream failure', (
      tester,
    ) async {
      _scriptBoard(stub);
      stub.fail['/api/v1/board/list'] = (
        status: 502,
        message: 'rpc: kanban.board.list failed: store is locked',
      );

      await pumpBoard(tester);
      await _settle(
        tester,
        () =>
            find.textContaining('store is locked').evaluate().isNotEmpty ||
            find.text('no columns yet').evaluate().isNotEmpty ||
            find.text('no cards').evaluate().isNotEmpty,
        reason: 'the board load to resolve (error or empty board)',
      );

      expect(
        find.text(
          'kanban error: rpc: kanban.board.list failed: store is locked',
        ),
        findsOneWidget,
      );
      // A 5xx is not a transport failure: do not tell the operator to
      // enable a sidecar that answered.
      expect(find.text('sidecar not running'), findsNothing);
      expect(find.text('retry'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    surfaceTest('an unreachable sidecar points at the opt-in setting', (
      tester,
    ) async {
      _scriptBoard(stub);
      final containerProbe = _newContainer(stub);
      final client = containerProbe.read(sdkClientProvider);
      containerProbe.dispose();
      // Port 1: nothing listens, so the bridge hits a real refused connect.
      final deadService = KanbanService(
        host: '127.0.0.1',
        port: KanbanService.defaultSidecarPort,
        dio: Dio(
          BaseOptions(
            baseUrl: 'http://127.0.0.1:1',
            connectTimeout: const Duration(seconds: 2),
            validateStatus: (status) => status != null && status < 500,
          ),
        ),
        tokenMinter: () => mintKanbanBoardToken(client),
        eventConnector: (uri, protocols) async => _SilentEventSocket(),
      );

      await pumpBoard(tester, service: deadService);
      await _settle(
        tester,
        () => find.text('sidecar not running').evaluate().isNotEmpty,
        reason: 'the actionable connection empty state',
      );
      _extraDisposers.add(deadService.dispose);

      expect(find.text('sidecar not running'), findsOneWidget);
      expect(
        find.textContaining('set [kanban].enabled=true'),
        findsOneWidget,
        reason: 'a dead sidecar is actionable, not a generic error',
      );
      expect(
        find.byKey(const ValueKey('kanban-connection-retry')),
        findsOneWidget,
      );
      expect(find.textContaining('kanban error'), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });
}
