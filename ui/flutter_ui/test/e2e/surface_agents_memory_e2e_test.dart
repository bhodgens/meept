// E2E per-surface tier: agents / activity / memory / skills / prompts /
// reflection.
//
// Each group mounts the REAL production surface widget against a loopback
// stub daemon that speaks the wire shapes those surfaces read, and asserts
// RENDERED CONTENT (names, magnitudes, error sentences) — never just widget
// types.
//
// SHARED HARNESS IS READ-ONLY: `stub_daemon.dart` / `pump_app.dart` are not
// extended here. The stub below lives in THIS file and serves only the
// routes these six surfaces need, mirroring the Go handlers' envelopes:
//
//   GET  /api/v1/agents/roster     -> {agents: [...], count: N}   (C1 roster)
//   GET  /api/v1/agents            -> {agents: [...]}             (legacy)
//   GET  /api/v1/agents/{id}/goals -> {goals: [...]}              (employee goals)
//   GET  /api/v1/sessions          -> {sessions: [...], count: N}
//   GET  /api/v1/executions        -> {runs: [...], total: N}
//   GET  /api/v1/executions/histogram -> {cells: [8 ints]}
//   GET  /api/v1/activity          -> {records: [...], total: N}
//   GET  /api/v1/activity/recent   -> {records: [...], dropped, total}
//   GET  /api/v1/activity/overview -> {by_agent: [...], generated_at}
//   GET  /api/v1/activity/findings -> {findings: [...], total: N}
//   GET  /api/v1/memory/recent     -> {memories: [...]}
//   POST /api/v1/memory/query      -> {memories: [...]}
//   POST /api/v1/bus/call          -> {result: {auto_claims, total}} for
//                                     memory.reviewQueue
//   GET  /api/v1/skills            -> {skills: [...]}
//   GET  /api/v1/prompts           -> {prompts: [...]}
//   GET  /api/v1/prompts/{name}    -> prompt detail with content
//   PUT  /api/v1/prompts/{name}    -> {keystatus, path}
//   POST /api/v1/prompts/validate  -> {name, valid}
//   GET  /api/v1/reflection/proposals -> {proposals: [...]}
//   GET  /ws                       -> real WS upgrade (quota badge proof)
//
// Every failure case is injected through [SurfaceStub.fail], which answers
// the SAME route with a 5xx and a distinctive message — the point is that
// the surface repeats that message instead of rendering an empty list.
//
// DO NOT import from production code — test/e2e only.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/features/activity/activity_tab.dart';
import 'package:meept_ui/features/agents/agents_list_tab.dart'
    show voiceServiceProvider;
import 'package:meept_ui/features/agents/agents_surface.dart';
import 'package:meept_ui/features/memory/memory_panel.dart';
import 'package:meept_ui/features/prompts/prompt_panel.dart';
import 'package:meept_ui/features/reflection/reflection_panel.dart';
import 'package:meept_ui/features/skills/skill_panel.dart';
import 'package:meept_ui/features/tools/tools_hub.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import 'stub_daemon.dart' show useRealHttp;

// ---------------------------------------------------------------------------
// Stub daemon (this file only)
// ---------------------------------------------------------------------------

/// One injected failure: answer [path] with [status] and [message].
class _Fault {
  const _Fault(this.status, this.message);

  final int status;
  final String message;
}

/// In-process stub of the daemon routes the six surfaces read.
///
/// Unlike the shared [StubDaemon] this one is FIXTURE-DRIVEN: each field is
/// the exact array a handler would serialize, so a test scripts the daemon
/// state and then asserts the rendered surface.
class SurfaceStub {
  SurfaceStub._(this._server);

  final HttpServer _server;
  final Set<WebSocket> _sockets = {};

  /// Exact-path failures, keyed by `METHOD path`.
  final Map<String, _Fault> _faults = {};

  List<Map<String, dynamic>> rosterAgents = const [];
  List<Map<String, dynamic>> legacyAgents = const [];
  final Map<String, List<Map<String, dynamic>>> goalsByAgent = {};
  List<Map<String, dynamic>> sessions = const [];
  List<Map<String, dynamic>> executionRuns = const [];
  List<int> histogramCells = const [1, 0, 3, 0, 0, 7, 0, 2];

  List<Map<String, dynamic>> activityRecords = const [];
  List<Map<String, dynamic>> recentRecords = const [];
  int recentDropped = 0;
  List<Map<String, dynamic>> overviewAgents = const [];
  List<Map<String, dynamic>> findings = const [];

  List<Map<String, dynamic>> memories = const [];
  List<Map<String, dynamic>> claims = const [];

  List<Map<String, dynamic>> skills = const [];

  List<Map<String, dynamic>> prompts = const [];
  final Map<String, Map<String, dynamic>> promptDetails = {};

  List<Map<String, dynamic>> proposals = const [];

  /// `METHOD path` in arrival order (assertions read this).
  final List<String> requestLog = [];

  /// Bodies received on PUT /api/v1/prompts/{name}.
  final List<({String path, String content})> promptPuts = [];

  /// Bodies received on POST /api/v1/bus/call ({method, params}).
  final List<Map<String, dynamic>> busCalls = [];

  static Future<SurfaceStub> start() async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final stub = SurfaceStub._(server);
    unawaited(stub._serve());
    return stub;
  }

  String get host => _server.address.host;

  int get port => _server.port;

  /// Answer [path] (exact) with a 5xx carrying [message].
  void fail(String path, {int status = 500, required String message}) {
    _faults[path] = _Fault(status, message);
  }

  /// Clear every injected failure.
  void heal() => _faults.clear();

  /// Count of requests whose `METHOD path` equals [entry].
  int requestCount(String entry) => requestLog.where((r) => r == entry).length;

  /// Push a frame to every connected WS client, shaped like the daemon's
  /// bus->WS relay: `{type, data}` (the client flattens `data` upward).
  void broadcast(Map<String, dynamic> frame) {
    final encoded = jsonEncode(frame);
    for (final socket in List.of(_sockets)) {
      try {
        socket.add(encoded);
      } catch (_) {
        _sockets.remove(socket);
      }
    }
  }

  Future<void> dispose() async {
    for (final socket in List.of(_sockets)) {
      try {
        await socket.close();
      } catch (_) {}
    }
    _sockets.clear();
    await _server.close(force: true);
  }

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
    final method = req.method;
    requestLog.add('$method $path');

    final fault = _faults[path];
    if (fault != null) {
      return _json(req, fault.status, {'error': fault.message});
    }

    try {
      if (method == 'GET' && path == '/ws') {
        return await _handleWs(req);
      }
      if (method == 'GET' && path == '/api/v1/agents/roster') {
        return _json(req, 200, {
          'agents': rosterAgents,
          'count': rosterAgents.length,
        });
      }
      if (method == 'GET' && path == '/api/v1/agents') {
        return _json(req, 200, {'agents': legacyAgents});
      }
      final goalsMatch = RegExp(
        r'^/api/v1/agents/([^/]+)/goals$',
      ).firstMatch(path);
      if (method == 'GET' && goalsMatch != null) {
        final goals = goalsByAgent[goalsMatch.group(1)!] ?? const [];
        return _json(req, 200, {'goals': goals});
      }
      if (method == 'GET' && path == '/api/v1/sessions') {
        return _json(req, 200, {
          'sessions': sessions,
          'count': sessions.length,
        });
      }
      if (method == 'GET' && path == '/api/v1/executions') {
        return _json(req, 200, {
          'runs': executionRuns,
          'total': executionRuns.length,
        });
      }
      if (method == 'GET' && path == '/api/v1/executions/histogram') {
        return _json(req, 200, {'cells': histogramCells});
      }
      if (method == 'GET' && path == '/api/v1/activity') {
        return _json(req, 200, {
          'records': activityRecords,
          'total': activityRecords.length,
        });
      }
      if (method == 'GET' && path == '/api/v1/activity/recent') {
        return _json(req, 200, {
          'records': recentRecords,
          'dropped': recentDropped,
          'total': recentRecords.length + recentDropped,
        });
      }
      if (method == 'GET' && path == '/api/v1/activity/overview') {
        return _json(req, 200, {
          'by_agent': overviewAgents,
          'generated_at': '2026-12-29T10:00:00Z',
        });
      }
      if (method == 'GET' && path == '/api/v1/activity/findings') {
        return _json(req, 200, {
          'findings': findings,
          'total': findings.length,
        });
      }
      if (method == 'GET' && path == '/api/v1/memory/recent') {
        return _json(req, 200, {'memories': memories});
      }
      if (method == 'POST' && path == '/api/v1/memory/query') {
        return _json(req, 200, {'memories': memories});
      }
      if (method == 'POST' && path == '/api/v1/bus/call') {
        final body = await _readJson(req);
        busCalls.add(body);
        if (body['method'] == 'memory.reviewQueue') {
          return _json(req, 200, {
            'result': {'auto_claims': claims, 'total': claims.length},
          });
        }
        return _json(req, 200, {'result': <String, dynamic>{}});
      }
      if (method == 'GET' && path == '/api/v1/skills') {
        return _json(req, 200, {'skills': skills});
      }
      if (method == 'GET' && path == '/api/v1/prompts') {
        return _json(req, 200, {'prompts': prompts});
      }
      if (method == 'POST' && path == '/api/v1/prompts/validate') {
        final body = await _readJson(req);
        return _json(req, 200, {'name': body['name'] ?? '', 'valid': true});
      }
      if (path.startsWith('/api/v1/prompts/')) {
        // The client percent-encodes the whole template name, so an embedded
        // '/' may arrive decoded here; prefix matching covers both forms.
        final name = Uri.decodeComponent(
          path.substring('/api/v1/prompts/'.length),
        );
        final detail = promptDetails[name];
        if (method == 'GET') {
          if (detail == null) {
            return _json(req, 404, {'error': 'prompt not found: $name'});
          }
          return _json(req, 200, detail);
        }
        if (method == 'PUT') {
          final body = await _readJson(req);
          final content = '${body['content'] ?? ''}';
          promptPuts.add((path: name, content: content));
          // Mirror the daemon: the override now exists at user tier.
          promptDetails[name] = {
            'name': name,
            'tier': 'user',
            'source_path': '/home/u/.meept/prompts/$name',
            'modified': '2026-12-29T10:05:00Z',
            'content': content,
          };
          return _json(req, 200, {
            'keystatus': 'saved',
            'path': '/home/u/.meept/prompts/$name',
          });
        }
      }
      if (method == 'GET' && path == '/api/v1/reflection/proposals') {
        return _json(req, 200, {'proposals': proposals});
      }
      if (method == 'POST' &&
          path.startsWith('/api/v1/reflection/proposals/')) {
        return _json(req, 200, {'result': <String, dynamic>{}});
      }
      if (method == 'GET' && path == '/api/v1/status') {
        return _json(req, 200, {'status': 'ok'});
      }
      if (method == 'GET' && path == '/api/v1/config/client') {
        return _json(req, 200, {'content': ''});
      }
      return _json(req, 404, {
        'error': 'surface stub: unhandled $method $path',
      });
    } catch (e) {
      try {
        _json(req, 500, {'error': '$e'});
      } catch (_) {}
    }
  }

  void _json(HttpRequest req, int status, Object body) {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    req.response.close();
  }

  Future<Map<String, dynamic>> _readJson(HttpRequest req) async {
    final raw = await utf8.decoder.bind(req).join();
    if (raw.isEmpty) return <String, dynamic>{};
    final decoded = jsonDecode(raw);
    if (decoded is Map) {
      return decoded.map((k, v) => MapEntry('$k', v));
    }
    return <String, dynamic>{};
  }

  Future<void> _handleWs(HttpRequest req) async {
    final socket = await WebSocketTransformer.upgrade(req);
    _sockets.add(socket);
    socket.add(
      jsonEncode({
        'type': 'status',
        'data': {'connected': true},
      }),
    );
    socket.listen(
      (data) {
        if (data is! String) return;
        Map<String, dynamic> msg = {};
        try {
          final decoded = jsonDecode(data);
          if (decoded is Map) {
            msg = decoded.map((k, v) => MapEntry('$k', v));
          }
        } catch (_) {
          return;
        }
        if (msg['type'] == 'ping' && socket.readyState == WebSocket.open) {
          socket.add(jsonEncode({'type': 'pong'}));
        }
      },
      onDone: () => _sockets.remove(socket),
      onError: (_) => _sockets.remove(socket),
      cancelOnError: true,
    );
  }
}

/// Voice status fake: the employee dashboard's calls poll must not reach the
/// network in this tier (the voice plane has its own suite).
class _FakeVoice implements VoiceServiceContract {
  @override
  Future<bool> end(String callId) async => true;

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async => const VoiceLocalEventsResult(callId: '', events: [], cursor: 0);

  @override
  Future<String> mainConfigRaw() async => '';

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async =>
      const VoiceLocalOpenResult(
        callId: '',
        inPath: '',
        outPath: '',
        sessionId: '',
      );

  @override
  Future<List<VoiceSessionRow>> status() async => const [];
}

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

/// Let real socket I/O land and the tree rebuild until [condition] holds.
/// No fixed sleeps: the loop only advances the clock while waiting.
Future<void> _waitFor(
  WidgetTester tester,
  bool Function() condition, {
  Duration timeout = const Duration(seconds: 10),
  String? reason,
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    if (condition()) return;
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 20)),
    );
    await tester.pump(const Duration(milliseconds: 20));
  }
  expect(condition(), isTrue, reason: reason ?? 'condition never held');
}

bool _present(String text) => find.text(text).evaluate().isNotEmpty;

/// The container most recently pumped by [_pumpSurface] — the default target
/// for [_endTest] when a test does not thread it through explicitly.
ProviderContainer? _lastContainer;

bool _presentKey(String key) => find.byKey(ValueKey(key)).evaluate().isNotEmpty;

/// Pump [child] inside the real provider graph pointed at [stub].
///
/// Returns the container so a test can read providers (e.g. the WS service).
Future<ProviderContainer> _pumpSurface(
  WidgetTester tester, {
  required SurfaceStub stub,
  required Widget child,
}) async {
  // Wide enough for the agents grid cells and the employees dashboard; the
  // default 800x600 test view overflows the tile's badge row.
  tester.view.physicalSize = const Size(1800, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  late ProviderContainer container;
  late WebSocketService ws;
  await tester.runAsync(() async {
    ws = WebSocketService(host: '127.0.0.1', port: stub.port, scheme: 'ws');
    container = ProviderContainer(
      overrides: [
        sdkClientProvider.overrideWith(
          (ref) =>
              SdkApiClient(host: '127.0.0.1', port: stub.port, scheme: 'http'),
        ),
        websocketProvider.overrideWith((ref) => ws),
        voiceServiceProvider.overrideWith((ref) => _FakeVoice()),
      ],
    );
    final router = GoRouter(
      initialLocation: '/surface',
      routes: [
        GoRoute(
          path: '/surface',
          builder: (_, __) => Scaffold(body: child),
        ),
        GoRoute(
          path: '/',
          builder: (_, __) => const Scaffold(body: SizedBox.shrink()),
        ),
      ],
    );
    addTearDown(router.dispose);
    container.read(websocketProvider);
    tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp.router(routerConfig: router),
      ),
    );
  });
  addTearDown(() {
    ws.disconnect();
    try {
      container.dispose();
    } catch (_) {
      // already disposed by _endTest
    }
  });
  _lastContainer = container;
  await tester.pump();
  return container;
}

/// The container's WS service, for tests that drive the live relay.
WebSocketService _wsOf(ProviderContainer container) =>
    container.read(websocketProvider);

/// Tear the live tree down BEFORE the binding's pending-timer invariant, then
/// drain the fake-async request/timeout timers armed while it was up.
///
/// Surfaces fire post-frame fetches (goals, review queue, ...) that arm Dio
/// and WS timers in the test's fake-async zone; disposing the container while
/// the tree is already gone is what makes those timers settle instead of
/// tripping `A Timer is still pending`. Same discipline as the sibling e2e
/// tiers (gui_flows_test.dart / search_flow_test.dart).
Future<void> _endTest(
  WidgetTester tester, [
  ProviderContainer? container,
]) async {
  await tester.pumpWidget(const SizedBox());
  final target = container ?? _lastContainer;
  if (target != null) {
    try {
      target.dispose();
    } catch (_) {
      // Tear-down dispose already ran.
    }
  }
  await tester.pump();
  await tester.pump(const Duration(minutes: 6));
  await tester.pump();
}

// ---------------------------------------------------------------------------
// Fixtures (wire shapes copied from the Go handlers / Dart models)
// ---------------------------------------------------------------------------

const List<Map<String, dynamic>> _rosterRows = [
  {
    'id': 'emp-analyst',
    'name': 'Ripple Analyst',
    'type': 'employee',
    'status': 'online',
    'role': 'analyst',
    'active_count': 2,
    'daily_cost_cents': 1250,
    'executor_agent': 'acp-reviewer',
    'drift_score': 0.42,
    'findings_count': 3,
    'last_invocation': '2026-12-29T09:15:00Z',
  },
  {
    'id': 'bot-scout',
    'name': 'Scout Bot',
    'type': 'bot',
    'status': 'idle',
    'active_count': 0,
    'daily_cost_cents': 0,
  },
];

Map<String, dynamic> _activityRecord(
  String kind,
  String summary, {
  String? sessionId,
  String? taskId,
}) => {
  'kind': kind,
  'at': '2026-12-29T09:30:00Z',
  if (sessionId != null) 'session_id': sessionId,
  if (taskId != null) 'task_id': taskId,
  'summary': summary,
};

Map<String, dynamic> _memory({
  required String id,
  required String content,
  String type = 'episodic',
  String category = 'deploy',
  double relevance = 0.92,
  String source = 'turn:s1',
  String? sessionId,
}) => {
  'memory': {
    'id': id,
    'content': content,
    'type': type,
    'category': category,
    'created_at': '2026-12-29T08:00:00Z',
    if (sessionId != null) 'session_id': sessionId,
  },
  'relevance_score': relevance,
  'source': source,
};

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late SurfaceStub stub;

  setUp(() async {
    stub = await SurfaceStub.start();
  });

  tearDown(() async {
    await stub.dispose();
  });

  // =========================================================================
  // AGENTS
  // =========================================================================
  group('agents', () {
    testWidgets('roster rows and both top tabs render from the daemon', (
      tester,
    ) async {
      stub.rosterAgents = _rosterRows;
      final container = await _pumpSurface(
        tester,
        stub: stub,
        child: const AgentsSurface(),
      );

      await _waitFor(
        tester,
        () => _presentKey('agent-roster-row-emp-analyst'),
        reason: 'roster row never rendered',
      );

      expect(
        find.byKey(const ValueKey('agent-roster-row-emp-analyst')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('agent-roster-row-bot-scout')),
        findsOneWidget,
      );
      // Rendered CONTENT, lowercased per the repo UI rule.
      expect(find.text('ripple analyst'), findsWidgets);
      expect(find.text('scout bot'), findsWidgets);
      // Type roll-up in the surface header: 1 employee, 0 role agents, 1 bot.
      expect(find.text('employees 1 · agents 0 · bots 1'), findsOneWidget);
      // Both tabs exist (list is the default, activity is the grid).
      expect(
        find.byKey(const ValueKey('agents-top-tab-activity')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('agents-top-tab-list')), findsOneWidget);
      // Happy path is honest: no empty/"unavailable" text.
      expect(find.textContaining('no agents available'), findsNothing);
      expect(find.textContaining('failed to load'), findsNothing);
      expect(find.textContaining('unavailable'), findsNothing);

      await _endTest(tester, container);
    });

    testWidgets('tapping a roster row opens the employee dashboard + goals', (
      tester,
    ) async {
      stub.rosterAgents = _rosterRows;
      stub.goalsByAgent['emp-analyst'] = [
        {
          'id': 'g-deploy',
          'title': 'Ship the E2E surface',
          'health': 'healthy',
          'gate': {'command': 'make test'},
        },
      ];
      final container = await _pumpSurface(
        tester,
        stub: stub,
        child: const AgentsSurface(),
      );
      await _waitFor(tester, () => _presentKey('agent-roster-row-emp-analyst'));

      await tester.tap(
        find.byKey(const ValueKey('agent-roster-row-emp-analyst')),
      );
      await tester.pump();

      // Dashboard tabs are the detail surface.
      expect(
        find.byKey(const ValueKey('agent-dash-tab-overview')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('agent-dash-tab-goals')),
        findsOneWidget,
      );
      expect(find.textContaining('employee · analyst'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('agent-dash-tab-goals')));
      await _waitFor(
        tester,
        () => _presentKey('agent-goal-card-g-deploy'),
        reason: 'goal card never rendered from /agents/{id}/goals',
      );

      // Content from the goals route, lowercased.
      expect(find.text('ship the e2e surface'), findsOneWidget);
      expect(find.text('healthy'), findsOneWidget);
      expect(find.text('gate: make test'), findsOneWidget);
      expect(
        stub.requestCount('GET /api/v1/agents/emp-analyst/goals'),
        greaterThan(0),
      );

      await _endTest(tester, container);
    });

    testWidgets('a quota episode raises the tile badge over the live WS', (
      tester,
    ) async {
      // Compact roster for the GRID: the tile is a fixed 260px card, so the
      // fixture keeps names/badges short (a long name + the ACP badge
      // overflows the card's inner row in this layout).
      stub.rosterAgents = const [
        {
          'id': 'emp-analyst',
          'name': 'Ripple',
          'type': 'employee',
          'status': 'online',
          'active_count': 0,
          'daily_cost_cents': 0,
        },
        {'id': 'bot-scout', 'name': 'Scout', 'type': 'bot', 'status': 'idle'},
      ];
      final container = await _pumpSurface(
        tester,
        stub: stub,
        child: const AgentsSurface(),
      );
      await _waitFor(
        tester,
        () => _presentKey('agents-top-tab-activity'),
        reason: 'surface tabs never rendered',
      );

      // Real WS upgrade against the stub, then the grid tab.
      final ws = _wsOf(container);
      await tester.runAsync(() async => ws.connect());
      await _waitFor(
        tester,
        () => ws.isConnected,
        reason: 'ws never connected',
      );

      await tester.tap(find.byKey(const ValueKey('agents-top-tab-activity')));
      await tester.pump();
      await _waitFor(
        tester,
        () => _presentKey('agent-tile-emp-analyst'),
        reason: 'agents grid tile never rendered',
      );
      // No badge before the episode exists.
      expect(find.textContaining('quota_wait · reset'), findsNothing);

      // Daemon-shaped agent_progress relay frame (QuotaEvent on
      // agent.quota_wait): unblock_at is RFC3339 with a Z offset, so the
      // daemon-local label is byte-deterministic (12:00 UTC shifted by 0).
      stub.broadcast({
        'type': 'agent_progress',
        'data': {
          'session_id': 'e2e-session',
          'agent_id': 'emp-analyst',
          'to': 'quota_wait',
          'unblock_at': '2026-12-30T12:00:00Z',
          'wait_class': 'quota',
          'message': 'quota wait',
        },
      });

      await _waitFor(
        tester,
        () => _present('quota_wait · reset 12:00'),
        reason: 'quota badge never rendered from the WS frame',
      );
      // THE BADGE asserts the text (not the 30s countdown timer), and it
      // appears exactly once: the episode belongs to one agent only.
      expect(find.text('quota_wait · reset 12:00'), findsOneWidget);
      // The unaffected bot tile still carries no badge.
      expect(find.textContaining('quota_wait · reset'), findsOneWidget);
      expect(find.textContaining('throttle retry'), findsNothing);

      await _endTest(tester, container);
    });

    testWidgets('a stubbed 5xx on the roster shows a specific error', (
      tester,
    ) async {
      stub.fail('/api/v1/agents/roster', message: 'roster store offline');
      final container = await _pumpSurface(
        tester,
        stub: stub,
        child: const AgentsSurface(),
      );

      await _waitFor(
        tester,
        () => find.textContaining('roster store offline').evaluate().isNotEmpty,
        reason: 'roster failure never surfaced',
      );
      expect(find.textContaining('roster store offline'), findsOneWidget);
      // The failure is NOT dressed up as an empty roster.
      expect(find.textContaining('no agents available'), findsNothing);

      await _endTest(tester, container);
    });
  });

  // =========================================================================
  // ACTIVITY
  // =========================================================================
  group('activity', () {
    testWidgets('recent, findings and drift panels render daemon rows', (
      tester,
    ) async {
      stub.activityRecords = [
        _activityRecord(
          'task_step',
          'Rebuilt the deploy lane',
          sessionId: 'e2e-session',
          taskId: 'task-7',
        ),
      ];
      stub.recentRecords = [
        _activityRecord('bus_event', 'Quota episode parked'),
        _activityRecord('session_message', 'Analyst replied'),
      ];
      stub.recentDropped = 3;
      stub.overviewAgents = [
        {'agent_id': 'emp-analyst', 'active_tasks': 2, 'drift_score': 0.42},
      ];
      stub.findings = [
        {
          'id': 'f-1',
          'severity': 'warning',
          'summary': 'Drift in tool calls',
          'resolved': false,
        },
      ];

      await _pumpSurface(tester, stub: stub, child: const ActivityTab());

      // Left list: summary + kind badge, lowercased.
      await _waitFor(
        tester,
        () => _present('rebuilt the deploy lane'),
        reason: 'activity list row never rendered',
      );
      expect(find.text('task_step'), findsOneWidget);

      // Recent panel rows (kind: summary, lowercased).
      await _waitFor(
        tester,
        () => _present('bus_event: quota episode parked'),
        reason: 'recent activity row never rendered',
      );
      expect(find.text('session_message: analyst replied'), findsOneWidget);
      expect(find.text('dropped: 3'), findsOneWidget);

      // Findings panel: severity chip + summary + open marker.
      await _waitFor(
        tester,
        () => _present('drift in tool calls'),
        reason: 'finding row never rendered',
      );
      expect(find.text('warning'), findsOneWidget);
      expect(find.text('open'), findsOneWidget);

      // Drift panel: agent id + 2-dp score.
      await _waitFor(
        tester,
        () => _present('emp-analyst'),
        reason: 'drift row never rendered',
      );
      expect(find.text('0.42'), findsOneWidget);
      expect(find.textContaining('unavailable'), findsNothing);
      expect(find.textContaining('failed to load'), findsNothing);

      await _endTest(tester);
    });

    testWidgets(
      'a failed activity fetch shows the message, not an empty list',
      (tester) async {
        // The ERR-03 regression: a failing fetch used to render the same
        // 'no recent events' / empty list a quiet feed renders.
        stub.fail('/api/v1/activity', message: 'activity store offline');
        stub.fail('/api/v1/activity/recent', message: 'recent feed offline');
        stub.fail(
          '/api/v1/activity/findings',
          message: 'findings index offline',
        );
        stub.fail(
          '/api/v1/activity/overview',
          message: 'overview rollup offline',
        );

        await _pumpSurface(tester, stub: stub, child: const ActivityTab());

        await _waitFor(
          tester,
          () => find
              .textContaining('activity store offline')
              .evaluate()
              .isNotEmpty,
          reason: 'activity list failure never surfaced',
        );
        expect(
          find.textContaining('error: SdkApiException: activity store offline'),
          findsOneWidget,
        );
        expect(find.text('no activity records'), findsNothing);

        // The recent feed keeps its own sentence and never claims "no events".
        await _waitFor(
          tester,
          () => find
              .textContaining('activity unavailable:')
              .evaluate()
              .isNotEmpty,
          reason: 'recent-panel failure never surfaced',
        );
        expect(find.textContaining('recent feed offline'), findsOneWidget);
        expect(find.text('no recent events'), findsNothing);

        // Findings + drift carry their messages too.
        expect(find.textContaining('findings index offline'), findsOneWidget);
        expect(find.textContaining('overview rollup offline'), findsOneWidget);
        expect(find.text('no findings'), findsNothing);
        expect(find.text('no agent data'), findsNothing);

        await _endTest(tester);
      },
    );
  });

  // =========================================================================
  // MEMORY
  // =========================================================================
  group('memory', () {
    testWidgets('the memory panel lists entries from /memory/recent', (
      tester,
    ) async {
      stub.memories = [
        _memory(
          id: 'm-1',
          content: 'Deploys land on Tuesdays',
          relevance: 0.92,
          sessionId: 'e2e-session',
        ),
        _memory(
          id: 'm-2',
          content: 'Gate must be green before merge',
          type: 'task',
          category: 'process',
          relevance: 0.61,
          source: 'manual',
        ),
      ];

      await _pumpSurface(tester, stub: stub, child: const MemoryPanel());

      await _waitFor(
        tester,
        () => _present('Deploys land on Tuesdays'),
        reason: 'memory content never rendered',
      );
      expect(find.text('Gate must be green before merge'), findsOneWidget);
      // Relevance + source + category chips are rendered content.
      expect(find.text('92%'), findsOneWidget);
      expect(find.text('61%'), findsOneWidget);
      expect(find.text('turn:s1'), findsOneWidget);
      expect(find.text('deploy'), findsOneWidget);
      expect(find.text('process'), findsOneWidget);
      expect(find.text('session'), findsOneWidget);
      expect(stub.requestCount('GET /api/v1/memory/recent'), greaterThan(0));
      expect(find.textContaining('unavailable'), findsNothing);

      await _endTest(tester);
    });

    testWidgets('an empty store renders the empty state, not an error', (
      tester,
    ) async {
      stub.memories = const [];
      await _pumpSurface(tester, stub: stub, child: const MemoryPanel());

      await _waitFor(
        tester,
        () => _present('search or browse memories'),
        reason: 'empty state never rendered',
      );
      expect(find.text('search or browse memories'), findsOneWidget);
      expect(find.text('no memories found'), findsNothing);
      expect(find.textContaining('unavailable'), findsNothing);

      await _endTest(tester);
    });

    testWidgets('the review panel opens from the tools hub with claims', (
      tester,
    ) async {
      stub.claims = [
        {
          'id': 'c-1',
          'content': 'user prefers go tests first',
          'category': 'preference',
          'metadata': {'confidence': 0.9},
        },
      ];

      await _pumpSurface(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'memory'),
      );

      // The hub starts on `memory`; its filter row is the entry point.
      await _waitFor(tester, () => _presentKey('tool-row-memory-review'));
      await tester.tap(find.byKey(const ValueKey('tool-row-memory-review')));
      await tester.pump();

      await _waitFor(
        tester,
        () => _presentKey('review-claim-c-1'),
        reason: 'review claim never rendered from memory.reviewQueue',
      );
      // The hub title follows the selection (memory review is open): the
      // panel header names the tool and its purpose.
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('tools-hub-title'))).data,
        'memory review',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('tools-hub-description')))
            .data,
        'review queued memory claims with apply or reject',
      );
      expect(find.text('user prefers go tests first'), findsOneWidget);
      expect(find.text('confidence: 0.90'), findsOneWidget);
      // The verdict went through the ONE bus/call bridge.
      final reviewCall = stub.busCalls.firstWhere(
        (c) => c['method'] == 'memory.reviewQueue',
      );
      expect((reviewCall['params'] as Map)['limit'], 50);
      expect(find.text('no pending claims'), findsNothing);
      expect(find.textContaining('unavailable'), findsNothing);

      await _endTest(tester);
    });

    testWidgets('the review panel with no claims says so', (tester) async {
      stub.claims = const [];
      await _pumpSurface(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'memory-review'),
      );
      await _waitFor(
        tester,
        () => _present('no pending claims'),
        reason: 'empty review state never rendered',
      );
      expect(find.text('no pending claims'), findsOneWidget);
      expect(find.textContaining('unavailable'), findsNothing);

      await _endTest(tester);
    });
  });

  // =========================================================================
  // SKILLS
  // =========================================================================
  group('skills', () {
    testWidgets('installed skills render; the filter narrows the surface', (
      tester,
    ) async {
      stub.skills = [
        {
          'slug': 'deploy',
          'name': 'Deploy Lane',
          'description': 'ship the build',
          'category': 'ops',
          'tags': ['deploy'],
          'enabled': true,
        },
        {
          'slug': 'triage',
          'name': 'Triage',
          'description': 'sort the queue',
          'category': 'ops',
          'enabled': true,
        },
        {
          'slug': 'legacy',
          'name': 'Legacy Tool',
          'description': 'switched off',
          'enabled': false,
        },
      ];

      await _pumpSurface(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'skills'),
      );

      // Installed (enabled) skills list, names lowercased.
      await _waitFor(
        tester,
        () => _present('deploy lane'),
        reason: 'skill rows never rendered',
      );
      expect(find.text('triage'), findsOneWidget);
      expect(find.text('deploy'), findsOneWidget); // tag chip
      // The disabled skill is filtered out of the list: the panel narrows to
      // enabled skills only (production `s.enabled` filter).
      expect(find.text('legacy tool'), findsNothing);

      // The hub's search field narrows the tool list to matching entries.
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'memory',
      );
      await tester.pump();
      expect(find.byKey(const ValueKey('tool-row-skills')), findsNothing);
      expect(find.byKey(const ValueKey('tool-row-memory')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('tool-row-memory-review')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('tool-row-prompts')), findsNothing);

      await _endTest(tester);
    });

    testWidgets('a failed load says the load failed, not "no skills"', (
      tester,
    ) async {
      stub.skills = const [];
      stub.fail('/api/v1/skills', message: 'skill registry offline');

      await _pumpSurface(tester, stub: stub, child: const SkillPanel());

      await _waitFor(
        tester,
        () => _present('failed to load skills'),
        reason: 'skills failure state never rendered',
      );
      expect(find.text('failed to load skills'), findsOneWidget);
      expect(find.textContaining('skill registry offline'), findsOneWidget);
      // Crucially NOT the empty state.
      expect(find.text('no skills available'), findsNothing);

      await _endTest(tester);
    });
  });

  // =========================================================================
  // PROMPTS
  // =========================================================================
  group('prompts', () {
    const planer = 'planner/decompose.md';
    const reviewer = 'review/code.md';

    void scriptPrompts(SurfaceStub stub) {
      stub.prompts = [
        {
          'name': planer,
          'tier': 'bundled',
          'source_path': 'config/prompts/$planer',
        },
        {
          'name': reviewer,
          'tier': 'user',
          'source_path': '/home/u/.meept/prompts/$reviewer',
        },
      ];
      stub.promptDetails[planer] = {
        'name': planer,
        'tier': 'bundled',
        'source_path': 'config/prompts/$planer',
        'modified': '2026-12-20T10:00:00Z',
        'content': 'Break the goal into ordered, testable steps.',
      };
      stub.promptDetails[reviewer] = {
        'name': reviewer,
        'tier': 'user',
        'source_path': '/home/u/.meept/prompts/$reviewer',
        'modified': '2026-12-21T10:00:00Z',
        'content': 'Review for defects, not style nits.',
      };
    }

    testWidgets(
      'templates list, a selection previews, and save is dispatched',
      (tester) async {
        scriptPrompts(stub);
        await _pumpSurface(tester, stub: stub, child: const PromptPanel());

        await _waitFor(
          tester,
          () => _present(planer),
          reason: 'prompt rows never rendered',
        );
        expect(find.text(reviewer), findsOneWidget);
        // Tier badges are rendered content (user sorts first).
        expect(find.text('user'), findsOneWidget);
        expect(find.text('bundled'), findsOneWidget);

        // Selecting a template fetches and PREVIEWS its content.
        await tester.tap(find.text(planer));
        await _waitFor(
          tester,
          () => _present('Break the goal into ordered, testable steps.'),
          reason: 'prompt content never previewed',
        );
        expect(
          find.text('Break the goal into ordered, testable steps.'),
          findsOneWidget,
        );
        expect(find.text('copy to override'), findsOneWidget);

        // Edit/save path: copy-to-override dispatches the PUT with the content
        // the daemon served (proof the call was made, not just a snackbar).
        await tester.tap(find.text('copy to override'));
        await _waitFor(
          tester,
          () => stub.promptPuts.isNotEmpty,
          reason: 'PUT /api/v1/prompts/{name} never dispatched',
        );
        expect(stub.promptPuts.single.path, planer);
        expect(
          stub.promptPuts.single.content,
          'Break the goal into ordered, testable steps.',
        );
        await _waitFor(
          tester,
          () => find
              .textContaining('copied to user override')
              .evaluate()
              .isNotEmpty,
          reason: 'save confirmation never rendered',
        );
        expect(find.textContaining('copied to user override'), findsWidgets);
        // Exactly ONE save was dispatched — the confirmation is not evidence of
        // a double submit.
        expect(stub.promptPuts, hasLength(1));

        await _endTest(tester);
      },
    );

    testWidgets('a failed load is specific, never an empty library', (
      tester,
    ) async {
      stub.fail('/api/v1/prompts', message: 'prompt store unreadable');
      await _pumpSurface(tester, stub: stub, child: const PromptPanel());

      await _waitFor(
        tester,
        () => _present('failed to load prompts'),
        reason: 'prompts failure state never rendered',
      );
      expect(find.text('failed to load prompts'), findsOneWidget);
      expect(find.textContaining('prompt store unreadable'), findsOneWidget);
      // The empty-library copy must NOT stand in for a failure.
      expect(find.text('no prompt templates found'), findsNothing);

      await _endTest(tester);
    });
  });

  // =========================================================================
  // REFLECTION
  // =========================================================================
  group('reflection', () {
    testWidgets('proposals render with target, justification and confidence', (
      tester,
    ) async {
      stub.proposals = [
        {
          'id': 'p-1',
          'type': 'skill_create',
          'target': '.meept/skills/deploy/SKILL.md',
          'change': '# deploy',
          'justification': 'Operators repeat the same deploy sequence',
          'confidence': 0.81,
          'source': 'turn:s1',
          'status': 'pending',
          'created_at': '2026-12-29T07:00:00Z',
        },
      ];

      await _pumpSurface(tester, stub: stub, child: const ReflectionPanel());

      await _waitFor(
        tester,
        () => _present('.meept/skills/deploy/skill.md'),
        reason: 'proposal target never rendered',
      );
      expect(find.text('.meept/skills/deploy/skill.md'), findsOneWidget);
      expect(
        find.text('Operators repeat the same deploy sequence'),
        findsOneWidget,
      );
      expect(find.text('0.81 confidence'), findsOneWidget);
      expect(find.text('turn:s1'), findsOneWidget);
      // Verdict affordances ride the card.
      expect(find.text('apply'), findsOneWidget);
      expect(find.text('skip'), findsOneWidget);
      expect(find.text('no pending proposals'), findsNothing);
      expect(find.textContaining('unavailable'), findsNothing);

      await _endTest(tester);
    });

    testWidgets('an empty queue renders the empty state', (tester) async {
      stub.proposals = const [];
      await _pumpSurface(tester, stub: stub, child: const ReflectionPanel());

      await _waitFor(
        tester,
        () => _present('no pending proposals'),
        reason: 'reflection empty state never rendered',
      );
      expect(find.text('no pending proposals'), findsOneWidget);
      expect(find.text('reflection lessons will appear here'), findsOneWidget);
      expect(find.textContaining('failed to load'), findsNothing);

      await _endTest(tester);
    });

    testWidgets('a stubbed 5xx is specific about the failure', (tester) async {
      stub.fail(
        '/api/v1/reflection/proposals',
        message: 'proposal queue sealed',
      );
      await _pumpSurface(tester, stub: stub, child: const ReflectionPanel());

      await _waitFor(
        tester,
        () => _present('failed to load proposals'),
        reason: 'reflection failure state never rendered',
      );
      expect(find.text('failed to load proposals'), findsOneWidget);
      expect(find.textContaining('proposal queue sealed'), findsOneWidget);
      expect(find.text('no pending proposals'), findsNothing);

      await _endTest(tester);
    });
  });
}
