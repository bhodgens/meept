// Per-surface e2e coverage for the plans, projects, tasks (the 302 section)
// and changes surfaces — driven through the REAL app shell
// (GuiShell / the registered router), the REAL Riverpod provider graph and
// the REAL SdkApiClient/WebSocketService over real loopback sockets.
//
// WHY THIS FILE CARRIES A DAEMON
// ------------------------------
// test/e2e/stub_daemon.dart serves the chat/search/projects/attention/collections
// routes, but it has no plans, usage-rollup, tasks, task-steps, step-tool-calls
// or project-branches routes, and it is closed to extension (`StubDaemon._()`
// private constructor, `_route`/`_writeJson` library-private). The shared
// harness must not be edited, so this file owns a small in-process daemon that
// speaks exactly the wire shapes those routes serve
// (internal/comm/http/api_handlers.go + internal/rpc/project_missions.go +
// the pinned usage-rollup contract). Production code is untouched: the shell,
// router, providers, models and HTTP/WS clients are the real ones — only the
// server end is scripted, which is the same bargain the shared stub makes.
//
// Conventions borrowed from the sibling e2e suites: `useRealHttp()` (the test
// binding's mock HttpOverrides would otherwise eat every socket), runAsync
// around real-socket waits, pump/pumpAndSettle only (no sleeps), and content
// assertions (text/state), never bare widget-type presence.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart'
    show GuiSection, GuiShell, guiDrawerTabProvider;
import 'package:meept_ui/features/home/widgets/context_drawer.dart'
    show ContextTab;
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/tasks/tasks_section.dart' show TasksSection;
import 'package:meept_ui/models/api_models.dart' show Project, Session;
import 'package:meept_ui/providers/plans_surface_providers.dart'
    show selectedPlanIdProvider;
import 'package:meept_ui/providers/providers.dart'
    show
        activeProjectProvider,
        activeSessionProvider,
        connectionStateProvider,
        sdkClientProvider,
        ttsProvider,
        websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../mocks/fake_tts_notifier.dart';
import 'stub_daemon.dart' show useRealHttp;

// ---------------------------------------------------------------------------
// In-process daemon: the plans/tasks/projects/changes wire surface
// ---------------------------------------------------------------------------

/// A scripted HTTP(+WS) daemon for the four surfaces under test.
///
/// Every route below mirrors a Go handler's response envelope; the shapes are
/// the ones the production models decode (`plans` array, `steps` array,
/// `{tasks: []}`, `{branches: []}`, the usage-rollup contract, the OW-C2
/// attention envelope). Failures are injected per route so a 5xx can be
/// asserted to surface a SPECIFIC message rather than a blank pane.
class _Daemon {
  _Daemon._();

  HttpServer? _server;
  final List<WebSocket> _sockets = [];
  bool _disposed = false;

  // --- scripted state ---
  List<Map<String, dynamic>> projects = const [];
  final Map<String, Map<String, dynamic>> projectStatus = {};
  final Map<String, List<Map<String, dynamic>>> branches = {};
  final Map<String, List<Map<String, dynamic>>> plans = {};
  final Map<String, Map<String, dynamic>> rollups = {};
  List<Map<String, dynamic>> tasks = const [];
  final Map<String, List<Map<String, dynamic>>> steps = {};
  final Map<String, Map<String, dynamic>> toolCalls = {};
  List<Map<String, dynamic>> attention = const [];
  final Map<String, List<Map<String, dynamic>>> pendingChanges = {};
  List<Map<String, dynamic>> journal = const [];

  /// route tag -> (status, message) for 5xx injection.
  final Map<String, (int, String)> failures = {};

  // --- request accounting (proofs that a switch refetched, that one fetch
  // happened per mount, and that an open fetched steps/tool calls) ---
  final List<String> requests = [];
  final List<String?> planProjectIds = [];
  final List<String> stepsForTask = [];
  final List<String> toolCallSteps = [];
  int planRequests = 0;
  int taskRequests = 0;
  int projectsRequests = 0;
  int attentionRequests = 0;
  int branchesRequests = 0;

  static Future<_Daemon> start() async {
    final d = _Daemon._();
    d._server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    unawaited(d._serve());
    return d;
  }

  String get baseUrl {
    final s = _server;
    if (s == null) throw StateError('daemon not started');
    return 'http://${s.address.host}:${s.port}';
  }

  Uri get uri => Uri.parse(baseUrl);

  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    for (final s in _sockets) {
      try {
        await s.close();
      } catch (_) {}
    }
    _sockets.clear();
    await _server?.close(force: true);
    _server = null;
  }

  Future<void> _serve() async {
    final server = _server;
    if (server == null) return;
    try {
      await for (final req in server) {
        if (_disposed) break;
        unawaited(_route(req));
      }
    } catch (_) {
      // force-close during dispose
    }
  }

  Future<void> _route(HttpRequest req) async {
    final path = req.uri.path;
    final query = req.uri.query.isEmpty ? '' : '?${req.uri.query}';
    requests.add('${req.method} $path$query');
    try {
      if (req.method == 'GET' && path == '/ws') return await _upgrade(req);

      // --- projects ---
      if (req.method == 'GET' && path == '/api/v1/projects') {
        projectsRequests++;
        final fail = failures['projects'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        return await _json(req, 200, {
          'projects': projects,
          'count': projects.length,
        });
      }
      final projectStatusMatch = RegExp(
        r'^/api/v1/projects/([^/]+)/status$',
      ).firstMatch(path);
      if (req.method == 'GET' && projectStatusMatch != null) {
        final id = projectStatusMatch.group(1)!;
        final status = projectStatus[id];
        if (status == null) {
          return await _json(req, 404, {'error': 'project not found: $id'});
        }
        return await _json(req, 200, status);
      }
      final projectBranchesMatch = RegExp(
        r'^/api/v1/projects/([^/]+)/branches$',
      ).firstMatch(path);
      if (req.method == 'GET' && projectBranchesMatch != null) {
        branchesRequests++;
        final fail = failures['branches'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        final rows = branches[projectBranchesMatch.group(1)!] ?? const [];
        return await _json(req, 200, {'branches': rows, 'count': rows.length});
      }
      final projectMissionsMatch = RegExp(
        r'^/api/v1/projects/([^/]+)/missions$',
      ).firstMatch(path);
      if (req.method == 'GET' && projectMissionsMatch != null) {
        final id = projectMissionsMatch.group(1)!;
        return await _json(req, 200, {
          'project': {'id': id, 'name': id, 'mode': 'git', 'status': 'active'},
          'missions': const <Map<String, dynamic>>[],
          'attention': const <Map<String, dynamic>>[],
        });
      }
      if (req.method == 'GET' && path == '/api/v1/missions') {
        return await _json(req, 200, {
          'project': null,
          'missions': const <Map<String, dynamic>>[],
          'attention': const <Map<String, dynamic>>[],
        });
      }

      // --- plans + usage rollup ---
      if (req.method == 'GET' && path == '/api/v1/plans') {
        planRequests++;
        final pid = req.uri.queryParameters['project_id'];
        planProjectIds.add(pid);
        final fail = failures['plans'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        final rows = pid == null
            ? [for (final v in plans.values) ...v]
            : (plans[pid] ?? const <Map<String, dynamic>>[]);
        return await _json(req, 200, {'plans': rows, 'count': rows.length});
      }
      if (req.method == 'GET' && path == '/api/v1/usage/rollup') {
        final pid = req.uri.queryParameters['project_id'] ?? '';
        final fail = failures['rollup'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        final rollup = rollups[pid];
        if (rollup == null) {
          return await _json(req, 404, {'error': 'no rollup for $pid'});
        }
        return await _json(req, 200, rollup);
      }

      // --- tasks ---
      final toolCallsMatch = RegExp(
        r'^/api/v1/tasks/steps/([^/]+)/tool-calls$',
      ).firstMatch(path);
      if (req.method == 'GET' && toolCallsMatch != null) {
        final sid = toolCallsMatch.group(1)!;
        toolCallSteps.add(sid);
        final fail = failures['tool-calls'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        return await _json(
          req,
          200,
          toolCalls[sid] ??
              {
                'step_id': sid,
                'conversation_id': '',
                'calls': const <Map<String, dynamic>>[],
                'source': 'stub',
              },
        );
      }
      final taskStepsMatch = RegExp(
        r'^/api/v1/tasks/([^/]+)/steps$',
      ).firstMatch(path);
      if (req.method == 'GET' && taskStepsMatch != null) {
        final id = taskStepsMatch.group(1)!;
        stepsForTask.add(id);
        final fail = failures['steps'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        final rows = steps[id] ?? const <Map<String, dynamic>>[];
        return await _json(req, 200, {'steps': rows, 'count': rows.length});
      }
      if (req.method == 'GET' && path == '/api/v1/tasks') {
        taskRequests++;
        final fail = failures['tasks'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        return await _json(req, 200, {'tasks': tasks, 'count': tasks.length});
      }
      final taskGetMatch = RegExp(r'^/api/v1/tasks/([^/]+)$').firstMatch(path);
      if (req.method == 'GET' && taskGetMatch != null) {
        final id = taskGetMatch.group(1)!;
        final row = tasks.cast<Map<String, dynamic>?>().firstWhere(
          (t) => t?['id'] == id,
          orElse: () => null,
        );
        if (row == null) {
          return await _json(req, 404, {'error': 'task not found'});
        }
        return await _json(req, 200, row);
      }

      // --- attention feed (change cards) ---
      if (req.method == 'GET' && path == '/api/v1/attention') {
        attentionRequests++;
        final fail = failures['attention'];
        if (fail != null) return await _json(req, fail.$1, {'error': fail.$2});
        final pid = req.uri.queryParameters['project_id'] ?? '';
        final rows = pid.isEmpty
            ? attention
            : attention.where((i) => i['project_id'] == pid).toList();
        return await _json(req, 200, {'items': rows, 'count': rows.length});
      }

      // --- pending changes / journal (the review surface) ---
      final pendingMatch = RegExp(
        r'^/api/v1/sessions/([^/]+)/pending-changes$',
      ).firstMatch(path);
      if (req.method == 'GET' && pendingMatch != null) {
        return await _json(
          req,
          200,
          pendingChanges[pendingMatch.group(1)!] ?? const [],
        );
      }
      if (req.method == 'GET' && path == '/api/v1/changes/journal') {
        return await _json(req, 200, {
          'entries': journal,
          'count': journal.length,
        });
      }
      if (req.method == 'POST' &&
          RegExp(
            r'^/api/v1/pending-changes/[^/]+/(accept|reject)$',
          ).hasMatch(path)) {
        return await _json(req, 200, {'status': 'applied'});
      }

      // --- misc shell plumbing ---
      if (req.method == 'POST' && path == '/api/v1/bus/call') {
        return await _json(req, 200, {'result': <String, dynamic>{}});
      }
      if (req.method == 'GET' && path == '/api/v1/sessions') {
        return await _json(req, 200, {'sessions': const [], 'count': 0});
      }
      final sessionMessagesMatch = RegExp(
        r'^/api/v1/sessions/([^/]+)/messages$',
      ).firstMatch(path);
      if (req.method == 'GET' && sessionMessagesMatch != null) {
        return await _json(req, 200, {
          'messages': const <Map<String, dynamic>>[],
          'total': 0,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/scheduler/jobs') {
        return await _json(req, 200, {'jobs': const [], 'count': 0});
      }
      if (req.method == 'GET' && path == '/api/v1/config/client') {
        return await _json(req, 200, {'content': ''});
      }
      if (req.method == 'GET' && path == '/api/v1/status') {
        return await _json(req, 200, {'status': 'ok'});
      }
      return await _json(req, 404, {'error': 'stub: unhandled $path'});
    } catch (e) {
      try {
        await _json(req, 500, {'error': '$e'});
      } catch (_) {}
    }
  }

  Future<void> _json(HttpRequest req, int status, Object body) async {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    await req.response.close();
  }

  /// Minimal daemon WS: welcome frame + ping/pong + subscribe ack. The surface
  /// tests read state over HTTP; the socket exists so the production client's
  /// connect loop settles instead of retrying on a backoff timer.
  Future<void> _upgrade(HttpRequest req) async {
    final socket = await WebSocketTransformer.upgrade(req);
    _sockets.add(socket);
    void send(Map<String, dynamic> frame) {
      try {
        socket.add(jsonEncode(frame));
      } catch (_) {}
    }

    send({
      'type': 'status',
      'data': {'connected': true},
    });
    socket.listen(
      (data) {
        if (data is! String) return;
        Map<String, dynamic> msg;
        try {
          final decoded = jsonDecode(data);
          if (decoded is! Map) return;
          msg = decoded.map((k, v) => MapEntry('$k', v));
        } catch (_) {
          return;
        }
        switch (msg['type']) {
          case 'ping':
            send({'type': 'pong'});
          case 'subscribe':
            send({
              'type': 'subscribed',
              'data': {'channel': msg['channel'] ?? 'all'},
            });
        }
      },
      onDone: () => _sockets.remove(socket),
      onError: (_) => _sockets.remove(socket),
      cancelOnError: true,
    );
  }
}

// ---------------------------------------------------------------------------
// Wire fixtures
// ---------------------------------------------------------------------------

Session _session(String id) => Session(
  id: id,
  title: 'surface session',
  createdAt: DateTime.utc(2026, 12, 20, 8),
  lastActivity: DateTime.utc(2026, 12, 20, 8, 30),
);

Map<String, dynamic> _projectJson(
  String id, {
  required String name,
  String path = '/tmp/meept',
  String status = 'active',
}) => {
  'id': id,
  'name': name,
  'mode': 'git',
  'branch': 'main',
  'local_path': path,
  'status': status,
};

Project _project(
  String id, {
  required String name,
  String path = '/tmp/meept',
}) => Project(
  id: id,
  name: name,
  mode: 'git',
  branch: 'main',
  localPath: path,
  status: 'active',
);

/// One plan row in the daemon's `plans` array shape
/// (internal/plan/plan.go Plan JSON: id, title, state, created_at,
/// updated_at, project_id, goal_id, phases[]).
Map<String, dynamic> _planJson(
  String id, {
  required String title,
  String state = 'executing',
  String projectId = 'proj-1',
  String? goalId,
  int done = 0,
  int total = 0,
  String description = '',
}) => {
  'id': id,
  'title': title,
  'description': description,
  'state': state,
  'project_id': projectId,
  'created_at': '2026-12-20T00:00:00Z',
  'updated_at': '2026-12-27T00:00:00Z',
  if (goalId != null) 'goal_id': goalId,
  'revision_count': 0,
  'phases': [
    {
      'id': '$id-phase-1',
      'plan_id': id,
      'name': 'build',
      'sequence': 0,
      'total_steps': total,
      'completed_steps': done,
      'failed_steps': 0,
      'state': state,
      'produces': const <Map<String, dynamic>>[],
      'consumes': const <Map<String, dynamic>>[],
    },
  ],
};

/// The pinned rollup contract (plans/20261226-plans-projects-overview leaf 01).
Map<String, dynamic> _rollupJson(List<(String, int, double)> perPlan) {
  var tokens = 0;
  var cost = 0.0;
  final buckets = <Map<String, dynamic>>[];
  for (final row in perPlan) {
    tokens += row.$2;
    cost += row.$3;
    buckets.add({
      'plan_id': row.$1,
      'tokens': row.$2,
      'cost_usd': row.$3,
      'days': [
        {'date': '2026-12-26', 'tokens': row.$2, 'cost_usd': row.$3},
      ],
    });
  }
  return {
    'plans': buckets,
    'totals': {'tokens': tokens, 'cost_usd': cost},
    'window': {'from': '2026-12-01', 'to': '2026-12-30'},
    'unattributed': {'tokens': 0, 'cost_usd': 0.0, 'days': const []},
  };
}

/// One task row in the daemon's `tasks` array shape (internal/task/task.go).
Map<String, dynamic> _taskJson(
  String id, {
  required String name,
  String state = 'executing',
  String? goalId,
  String? planId,
  String? planName,
  String projectDir = '/tmp/meept',
  int totalJobs = 6,
  int completedJobs = 3,
  String? startedAt,
}) => {
  'id': id,
  'name': name,
  'description': '',
  'state': state,
  'created_at': '2026-12-20T08:00:00Z',
  'updated_at': '2026-12-20T09:00:00Z',
  if (startedAt != null) 'started_at': startedAt,
  'project_dir': projectDir,
  if (goalId != null) 'goal_id': goalId,
  if (planId != null) 'plan_id': planId,
  if (planName != null) 'plan_name': planName,
  'total_jobs': totalJobs,
  'completed_jobs': completedJobs,
};

Map<String, dynamic> _stepJson(
  String id, {
  required String taskId,
  required String description,
  String state = 'completed',
  int sequence = 0,
  String? phase,
  String? startedAt,
  String? completedAt,
}) => {
  'id': id,
  'task_id': taskId,
  'description': description,
  'state': state,
  'sequence': sequence,
  if (phase != null) 'phase': phase,
  'created_at': '2026-12-26T08:00:00Z',
  if (startedAt != null) 'started_at': startedAt,
  if (completedAt != null) 'completed_at': completedAt,
};

/// One OW-C2 `changes` attention item (internal/rpc/attention.go wire shape).
Map<String, dynamic> _changesItem({
  String id = 'chg-1',
  String sessionId = 'sess-1',
  String path = 'ui/flutter_ui/lib/theme/a.dart',
}) => {
  'id': 'att:changes:$sessionId:$id',
  'kind': 'changes',
  'project_id': 'proj-1',
  'goal_id': 'goal-1',
  'plan_id': 'p1',
  'task_id': '',
  'step_id': '',
  'question': 'Accept the staged change to $path?',
  'why':
      'session $sessionId staged a write to $path (3 added, 1 removed '
      'lines). accepting applies it; rejecting leaves the file untouched.',
  'options': [
    {'key': 'A', 'label': 'accept change'},
    {
      'key': 'B',
      'label': 'reject change',
      'resolve': {
        'rpc': 'changes.reject',
        'params': {'id': id},
      },
    },
  ],
  'recommendation': {'key': 'A', 'rationale': 'the agent proposed the write'},
  'evidence': [
    {'kind': 'change', 'ref': id},
  ],
  'created_at': '2026-12-20T00:00:00Z',
  'age_secs': 240,
  'resolve': {
    'rpc': 'changes.accept',
    'params': {'id': id},
  },
};

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

class _Harness {
  _Harness(this.container);
  final ProviderContainer container;
}

List<Override> _overrides(_Daemon daemon) {
  final uri = daemon.uri;
  return [
    sdkClientProvider.overrideWith(
      (ref) => SdkApiClient(
        host: uri.host,
        port: uri.port,
        apiKey: 'e2e-surface',
        scheme: 'http',
      ),
    ),
    websocketProvider.overrideWith(
      (ref) => WebSocketService(
        host: uri.host,
        port: uri.port,
        apiKey: 'e2e-surface',
        scheme: 'ws',
      ),
    ),
    ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
  ];
}

/// Pump the real app over [daemon].
///
/// [realLocation] mounts the REGISTERED router at that path (so the route →
/// [_LayoutShell] → GuiShell → SectionContent chain is production code); the
/// alternative is a shell page supplied by the caller, used where the real
/// section mapping cannot carry a test seam (the tasks section's wall-clock
/// [TasksSection.clock]) — the shell, rail, providers and HTTP path stay the
/// same in both cases.
Future<_Harness> _pumpApp(
  WidgetTester tester,
  _Daemon daemon, {
  String? realLocation,
  Widget Function()? page,
  Size size = const Size(1600, 1000),
  Session? session,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(overrides: _overrides(daemon));
  addTearDown(container.dispose);
  if (session != null) {
    container.read(activeSessionProvider.notifier).state = session;
  }

  final GoRouter router;
  if (realLocation != null) {
    router = buildRouter(initialLocation: realLocation);
  } else {
    router = GoRouter(
      initialLocation: '/',
      routes: [GoRoute(path: '/', builder: (context, state) => page!())],
    );
  }
  addTearDown(router.dispose);

  // Unmount + drain the section timers BEFORE the container/socket teardown
  // (LIFO: this runs first because it is registered last). The real-zone
  // drains exist because the sections issue redundant reads (a project
  // resolve re-reads the task list); a continuation landing on a disposed
  // notifier fails the test *after* it has completed.
  addTearDown(() async {
    for (var i = 0; i < 4; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 40)),
      );
      await tester.pump();
    }
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 2));
    for (var i = 0; i < 2; i++) {
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 40)),
      );
      await tester.pump();
    }
  });

  await tester.runAsync(() async {
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp.router(routerConfig: router),
      ),
    );
    await tester.pump();
  });
  await tester.pump();
  return _Harness(container);
}

/// The shell's real connect handshake: the shell refreshes sessions/tasks/
/// agents on every successful connect (`_onConnected`). Flipping the
/// connection state drives exactly that path.
Future<void> _connect(WidgetTester tester, _Harness h) async {
  await _pumpNow(tester, () {
    h.container.read(connectionStateProvider.notifier).state = true;
  });
}

/// Run [body] (a state write, a tap, a key press) and pump INSIDE the real
/// async zone, so every HTTP request a rebuild kicks off is created where the
/// dart:io event loop can service it. A request created under the fake zone
/// never completes and leaves a pending timer behind.
Future<void> _pumpNow(WidgetTester tester, [void Function()? body]) async {
  await tester.runAsync(() async {
    body?.call();
    await tester.pump();
    await tester.pump();
  });
  await tester.pump();
}

/// Tap a widget without starving the real event loop.
Future<void> _tap(WidgetTester tester, Finder finder) async {
  await tester.runAsync(() async {
    await tester.tap(finder);
    await tester.pump();
  });
  await tester.pump();
}

/// Press a key without starving the real event loop.
Future<void> _key(WidgetTester tester, LogicalKeyboardKey key) async {
  await tester.runAsync(() async {
    await tester.sendKeyEvent(key);
    await tester.pump();
  });
  await tester.pump();
}

/// Let real socket I/O progress, then paint. `runAsync` is required: the
/// flutter_test binding's fake clock never completes a real socket future.
/// The pumps run INSIDE the real zone so a rebuild that kicks off a fetch
/// creates it where the event loop can service it.
Future<void> _settle(
  WidgetTester tester, {
  Duration step = const Duration(milliseconds: 60),
}) async {
  await tester.runAsync(() async {
    await tester.pump();
    await Future<void>.delayed(step);
    await tester.pump();
  });
  await tester.pump();
}

/// Bounded poll on real I/O — never a fixed sleep: it returns as soon as the
/// expected content exists and fails loudly in the caller when it never does.
Future<void> _pumpUntil(
  WidgetTester tester,
  Finder finder, {
  int tries = 50,
  Duration step = const Duration(milliseconds: 60),
}) async {
  for (var i = 0; i < tries; i++) {
    if (finder.evaluate().isNotEmpty) return;
    await _settle(tester, step: step);
  }
}

/// [_pumpUntil] for a non-widget condition (a request that must have reached
/// the daemon, a provider value).
Future<void> _waitFor(
  WidgetTester tester,
  bool Function() ready, {
  int tries = 50,
  Duration step = const Duration(milliseconds: 60),
}) async {
  for (var i = 0; i < tries; i++) {
    if (ready()) return;
    await _settle(tester, step: step);
  }
}

/// Content finder that also reads SelectableText/TextSpan payloads (the
/// daemon's error strings render through SelectableText in ErrorText and in
/// the changes panel's diff body).
Finder _contains(String needle) => find.byWidgetPredicate((w) {
  if (w is Text) {
    final text = w.data ?? w.textSpan?.toPlainText() ?? '';
    return text.contains(needle);
  }
  if (w is SelectableText) return (w.data ?? '').contains(needle);
  return false;
});

int _tasksTaskRows(WidgetTester tester) => tester
    .widgetList(
      find.byWidgetPredicate(
        (w) =>
            w.key is ValueKey<String> &&
            (w.key! as ValueKey<String>).value.startsWith('tasks-task-row-'),
      ),
    )
    .length;

/// Point the section's keyboard grammar at its own Focus node (in the shell
/// the root shortcut Focus takes autofocus, exactly as it does for a user who
/// has not clicked the pane yet).
Future<void> _focusTasksSection(WidgetTester tester) async {
  final focus = tester.widget<Focus>(
    find.byKey(const ValueKey('tasks-section-focus')),
  );
  focus.focusNode!.requestFocus();
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late _Daemon daemon;

  setUp(() async {
    daemon = await _Daemon.start();
  });

  tearDown(() async {
    await daemon.dispose();
  });

  // =========================================================================
  // plans
  // =========================================================================
  group('plans', () {
    void seedPlans() {
      daemon.projects = [
        _projectJson('proj-1', name: 'meept', path: '/tmp/meept'),
      ];
      daemon.plans['proj-1'] = [
        _planJson(
          'p1',
          title: 'port the ledger writer',
          done: 3,
          total: 6,
          description: 'move the writer behind the ledger seam',
          goalId: 'g1',
        ),
        _planJson(
          'p2',
          title: 'land the analyzer',
          state: 'completed',
          done: 1,
          total: 3,
          goalId: 'g1',
        ),
      ];
      daemon.rollups['proj-1'] = _rollupJson([
        ('p1', 12000, 0.40),
        ('p2', 3000, 0.10),
      ]);
      daemon.projectStatus['proj-1'] = {
        'branch': 'main',
        'dirty': false,
        'ahead': 0,
        'behind': 0,
        'modified_files': const <String>[],
      };
    }

    testWidgets(
      'TestPlansListRenders: /plans renders the plan table, chart and detail '
      'pane from one plans fetch',
      (tester) async {
        seedPlans();
        final h = await _pumpApp(
          tester,
          daemon,
          realLocation: '/plans',
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-p1-c0')));

        expect(
          find.byKey(const ValueKey('plans-row-p1-c0')),
          findsOneWidget,
          reason: 'the first plan owns a table row',
        );
        expect(find.byKey(const ValueKey('plans-row-p2-c0')), findsOneWidget);
        // Content, not widget types: the lowercase title + the state word +
        // the real progress percentage (3/6 steps).
        expect(find.text('port the ledger writer'), findsWidgets);
        expect(find.text('land the analyzer'), findsWidgets);
        expect(find.text('50%'), findsWidgets);
        expect(find.text('33%'), findsWidgets);
        expect(find.text('executing'), findsWidgets);
        expect(find.text('completed'), findsWidgets);
        // The chart pane drew its 30-day axis, and the detail pane followed
        // the default first-row selection.
        expect(find.byKey(const ValueKey('plans-axis-header')), findsOneWidget);
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('plans-detail-pane')),
            matching: find.text('port the ledger writer'),
          ),
          findsOneWidget,
        );
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('plans-detail-pane')),
            matching: find.text('completion'),
          ),
          findsOneWidget,
        );
        // One batched fetch per mount, scoped to the effective project.
        expect(daemon.planRequests, 1, reason: 'one plans fetch per mount');
        expect(daemon.planProjectIds, ['proj-1']);
      },
    );

    testWidgets(
      'TestPlansTotalsStripRealNumbers: the totals strip reports the served '
      'plan count, rollup tokens/cost, avg % and per-state counts',
      (tester) async {
        seedPlans();
        final h = await _pumpApp(
          tester,
          daemon,
          realLocation: '/plans',
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-p1-c0')));

        final strip = find.byKey(const ValueKey('plans-totals-strip'));
        expect(strip, findsOneWidget);
        Finder inStrip(String text) =>
            find.descendant(of: strip, matching: find.text(text));

        expect(inStrip('plans 2'), findsOneWidget);
        expect(
          inStrip('tokens 15k'),
          findsOneWidget,
          reason: '12k + 3k from the batched rollup bucket, not a zero',
        );
        expect(inStrip('cost \$0.50'), findsOneWidget);
        expect(inStrip('avg 42%'), findsOneWidget);
        expect(inStrip('1 completed'), findsOneWidget);
        expect(inStrip('1 executing'), findsOneWidget);
      },
    );

    testWidgets(
      'TestPlansFetchErrorIsSpecific: a 5xx plans fetch names the failure and '
      'never fabricates "plans 0"',
      (tester) async {
        seedPlans();
        daemon.failures['plans'] = (500, 'plans store offline: db busy');
        final h = await _pumpApp(
          tester,
          daemon,
          realLocation: '/plans',
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('plans-error-note')),
        );

        expect(
          _contains('plans store offline: db busy'),
          findsWidgets,
          reason: 'the daemon cause must reach the operator verbatim',
        );
        expect(
          find.text('plans 0'),
          findsNothing,
          reason: 'a failed fetch must not report a zero spend figure',
        );
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('plans-totals-strip')),
            matching: find.text('plans unavailable'),
          ),
          findsOneWidget,
        );

        // Retry re-arms both batched requests: the table fills in.
        daemon.failures.remove('plans');
        await _tap(
          tester,
          find.byKey(const ValueKey('plans-error-retry')).first,
        );
        await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-p1-c0')));
        expect(find.byKey(const ValueKey('plans-row-p1-c0')), findsOneWidget);
        expect(find.byKey(const ValueKey('plans-error-note')), findsNothing);
      },
    );

    testWidgets(
      'TestPlansStaleSelectionState: a selection outside this project renders '
      'the explicit "not in this project" state, never another plan',
      (tester) async {
        seedPlans();
        final h = await _pumpApp(
          tester,
          daemon,
          realLocation: '/plans',
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-p1-c0')));

        // The cross-project search landing / deleted-plan seam: the selection
        // names a plan id this project's fetch does not contain.
        await _pumpNow(tester, () {
          h.container.read(selectedPlanIdProvider.notifier).state = 'p-deleted';
        });

        final detail = find.byKey(const ValueKey('plans-detail-pane'));
        final missing = find.byKey(
          const ValueKey('plans-detail-selection-missing'),
        );
        expect(missing, findsOneWidget);
        expect(
          find.descendant(
            of: detail,
            matching: find.text('selection not in this project'),
          ),
          findsOneWidget,
        );
        expect(
          find.descendant(
            of: detail,
            matching: find.textContaining('nothing is shown in its place'),
          ),
          findsOneWidget,
        );
        // The stale selection must not fall through to ANOTHER plan's body:
        // no phases section is rendered under it.
        expect(
          find.descendant(of: detail, matching: find.text('phases')),
          findsNothing,
          reason: 'a missing selection shows nothing in its place',
        );

        // The recovery affordance selects the first row and renders its body.
        await _tap(
          tester,
          find.byKey(const ValueKey('plans-detail-select-first')),
        );
        expect(missing, findsNothing);
        expect(
          find.descendant(of: detail, matching: find.text('phases')),
          findsWidgets,
          reason: 'the selected plan body renders again',
        );
      },
    );
  });

  // =========================================================================
  // projects
  // =========================================================================
  group('projects', () {
    void seedTwoProjects() {
      daemon.projects = [
        _projectJson('proj-1', name: 'meept', path: '/tmp/meept'),
        _projectJson(
          'proj-2',
          name: 'strategist usa',
          path: '/tmp/strategist-usa',
        ),
      ];
      daemon.plans['proj-1'] = [
        _planJson('p1', title: 'port the ledger writer', done: 3, total: 6),
      ];
      daemon.plans['proj-2'] = [
        _planJson(
          'q1',
          title: 'score the ballot measures',
          projectId: 'proj-2',
          done: 1,
          total: 4,
        ),
      ];
      daemon.rollups['proj-1'] = _rollupJson([('p1', 12000, 0.40)]);
      daemon.rollups['proj-2'] = _rollupJson([('q1', 800, 0.02)]);
    }

    testWidgets(
      'TestProjectListRenders: the plans context names the effective project '
      'and the app-wide top bar picker lists the daemon projects by name',
      (tester) async {
        seedTwoProjects();
        final h = await _pumpApp(
          tester,
          daemon,
          realLocation: '/plans',
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-p1-c0')));

        // Plans has no project dropdown any more: it renders a read-only
        // context label and the shell top bar is the ONE selector.
        expect(
          find.byKey(const ValueKey('plans-project-dropdown')),
          findsNothing,
        );
        final label = find.byKey(const ValueKey('plans-project-context'));
        expect(label, findsOneWidget);
        expect(
          tester.widget<Text>(label).data,
          'meept',
          reason: 'the label names the effective project',
        );

        await _tap(tester, find.byKey(const ValueKey('topbar-project-picker')));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('project-option-proj-2')),
        );
        expect(
          find.byKey(const ValueKey('project-option-proj-1')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('project-option-proj-2')),
          findsOneWidget,
        );
        expect(daemon.projectsRequests, greaterThanOrEqualTo(1));
      },
    );

    testWidgets('TestProjectSwitchRefetches: picking another project in the '
        'app-wide top bar re-issues GET /plans?project_id=<new> and repaints '
        'the surface', (tester) async {
      seedTwoProjects();
      final h = await _pumpApp(
        tester,
        daemon,
        realLocation: '/plans',
        session: _session('sess-1'),
      );
      await _connect(tester, h);
      await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-p1-c0')));
      expect(find.text('port the ledger writer'), findsWidgets);

      await _tap(tester, find.byKey(const ValueKey('topbar-project-picker')));
      await _pumpUntil(
        tester,
        find.byKey(const ValueKey('project-option-proj-2')),
      );
      await tester.runAsync(() async {
        await tester.tap(find.byKey(const ValueKey('project-option-proj-2')));
        await tester.pump();
        // Advance the dialog dismissal transition AND let the rebuild that
        // writes the active project kick off its fetch inside the real zone.
        await tester.pump(const Duration(milliseconds: 120));
        await Future<void>.delayed(const Duration(milliseconds: 120));
        await tester.pump();
      });
      await tester.pump();
      expect(
        h.container.read(activeProjectProvider)?.id,
        'proj-2',
        reason: 'the top bar pick writes the app-wide active project',
      );
      await _pumpUntil(tester, find.byKey(const ValueKey('plans-row-q1-c0')));

      expect(
        daemon.planProjectIds,
        contains('proj-2'),
        reason: 'the switch must fetch the new project scope',
      );
      expect(find.byKey(const ValueKey('plans-row-q1-c0')), findsOneWidget);
      expect(
        find.text('score the ballot measures'),
        findsWidgets,
        reason: 'the new project plan is on screen',
      );
      expect(
        find.text('port the ledger writer'),
        findsNothing,
        reason: "the previous project's plans must not survive the switch",
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('plans-project-context')))
            .data,
        'strategist usa',
        reason: 'the read-only context label follows the app-wide switch',
      );
    });

    testWidgets(
      'TestBranchesPanelRenders: /tools/branches REDIRECTS to the sessions '
      "drawer's branches tab (its new home), never a standalone page",
      (tester) async {
        seedTwoProjects();
        daemon.branches['proj-1'] = [
          {'name': 'main', 'is_current': true},
          {'name': 'fix/e-e2e2'},
        ];
        final h = await _pumpApp(
          tester,
          daemon,
          realLocation: '/tools/branches',
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('drawer-body-branches')),
        );

        // 2026-12-30 (duplicate-surface retirement): the branches surface is
        // the sessions drawer's tab (ContextTab.branches), so the legacy route
        // redirects to the chat section with that tab open. The tab's own
        // listing/checkout behaviour is pinned by
        // test/features/home/context_drawer_branches_tab_test.dart.
        expect(
          h.container.read(guiDrawerTabProvider),
          ContextTab.branches,
          reason: 'the redirect must select the branches drawer tab',
        );
        expect(
          find.byKey(const ValueKey('drawer-body-branches')),
          findsOneWidget,
          reason: 'the drawer renders the branches body, not a second page',
        );
        expect(find.text('404'), findsNothing);
      },
    );

    testWidgets('TestProjectListErrorNamesTheFailure: a 5xx projects feed says '
        '"projects unavailable", not "no projects"', (tester) async {
      seedTwoProjects();
      daemon.failures['projects'] = (
        500,
        'project registry offline: git config unreadable',
      );
      final h = await _pumpApp(
        tester,
        daemon,
        realLocation: '/plans',
        session: _session('sess-1'),
      );
      await _connect(tester, h);
      await _pumpUntil(tester, find.text('projects unavailable'));

      expect(find.text('projects unavailable'), findsOneWidget);
      expect(
        find.text('no projects'),
        findsNothing,
        reason: 'an empty list and a failed list must read differently',
      );
    });
  });

  // =========================================================================
  // tasks (the 302 tree-outline section)
  // =========================================================================
  group('tasks', () {
    void seedTasks() {
      daemon.projects = [
        _projectJson('proj-a', name: 'meept', path: '/tmp/meept'),
      ];
      daemon.projectStatus['proj-a'] = {
        'branch': 'main',
        'dirty': false,
        'ahead': 0,
        'behind': 0,
        'modified_files': const <String>[],
      };
      daemon.tasks = [
        _taskJson(
          't1',
          name: 'port the reader',
          state: 'executing',
          goalId: 'g1',
          planId: 'pl-1',
          planName: 'Plan Alpha',
        ),
        _taskJson(
          't2',
          name: 'seal the migration',
          state: 'completed',
          goalId: 'g1',
          planId: 'pl-1',
          planName: 'Plan Alpha',
        ),
      ];
      daemon.steps['t1'] = [
        _stepJson(
          's-0',
          taskId: 't1',
          description: 'enumerate call sites',
          phase: 'build',
          startedAt: '2026-12-26T08:14:02Z',
          completedAt: '2026-12-26T08:40:02Z',
        ),
        _stepJson(
          's-1',
          taskId: 't1',
          description: 'port the predicate',
          state: 'running',
          sequence: 1,
          phase: 'verify',
          startedAt: '2026-12-26T08:41:05Z',
        ),
      ];
      daemon.toolCalls['s-0'] = {
        'step_id': 's-0',
        'conversation_id': 'phase-build-s-0',
        'calls': [
          {
            'tool': 'fs.read',
            'args_summary': 'internal/bus/relay.go',
            'result_size': 4096,
            'duration_ms': 830,
            'timestamp': '2026-12-26T08:15:00Z',
          },
          {
            'tool': 'shell',
            'args_summary': 'go test ./internal/bus',
            'result_size': 512,
            'duration_ms': 1900,
            'error': 'exit 1',
            'timestamp': '2026-12-26T08:16:00Z',
          },
        ],
        'source': 'step-conversation',
      };
    }

    Widget tasksPage() =>
        const GuiShell(section: GuiSection.tasks, body: TasksSection());

    Future<_Harness> pumpTasks(WidgetTester tester) async {
      final h = await _pumpApp(
        tester,
        daemon,
        page: tasksPage,
        size: const Size(1440, 900),
        session: _session('sess-1'),
      );
      await _connect(tester, h);
      await _pumpUntil(tester, find.byKey(const ValueKey('tasks-task-row-t1')));
      return h;
    }

    testWidgets(
      'TestTasksFilterNarrowsAndAllRestores: a state chip hides the other '
      'rows and "all" brings them back',
      (tester) async {
        seedTasks();
        await pumpTasks(tester);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-task-row-t2')),
        );

        expect(_tasksTaskRows(tester), 2);
        expect(find.text('port the reader'), findsOneWidget);
        expect(find.text('seal the migration'), findsOneWidget);
        // The filter strip carries the daemon's real state vocabulary.
        expect(
          find.byKey(const ValueKey('tasks-filter-chip-all')),
          findsOneWidget,
        );

        await _tap(
          tester,
          find.byKey(const ValueKey('tasks-filter-chip-completed')),
        );
        expect(_tasksTaskRows(tester), 1);
        expect(find.text('port the reader'), findsNothing);
        expect(find.text('seal the migration'), findsOneWidget);

        await _tap(tester, find.byKey(const ValueKey('tasks-filter-chip-all')));
        expect(_tasksTaskRows(tester), 2);
        expect(find.text('port the reader'), findsOneWidget);
        expect(find.text('seal the migration'), findsOneWidget);
      },
    );

    testWidgets(
      'TestTasksSelectLoadsDetail: clicking a row loads the inspector and its '
      'step table from GET /tasks/{id}/steps',
      (tester) async {
        seedTasks();
        await pumpTasks(tester);

        expect(
          find.byKey(const ValueKey('tasks-detail-empty')),
          findsOneWidget,
        );

        await _tap(tester, find.byKey(const ValueKey('tasks-task-row-t1')));
        await _waitFor(tester, () => daemon.stepsForTask.contains('t1'));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-step-row-s-0')),
        );

        expect(
          daemon.stepsForTask,
          contains('t1'),
          reason: 'opening a task reads its steps over HTTP',
        );
        expect(
          find.byKey(const ValueKey('tasks-step-row-s-0')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('tasks-step-row-s-1')),
          findsOneWidget,
        );
        expect(find.text('enumerate call sites'), findsWidgets);
        expect(find.text('port the predicate'), findsWidgets);
        // The inspector header names the real task + its agent/state facts.
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('tasks-inspector')),
            matching: find.text('port the reader'),
          ),
          findsWidgets,
        );
        expect(find.text('elapsed'), findsOneWidget);
      },
    );

    testWidgets(
      'TestTasksKeyboardGrammar: j/k move the selection and enter opens the '
      'task in the shell',
      (tester) async {
        seedTasks();
        await pumpTasks(tester);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-task-row-t2')),
        );
        await _focusTasksSection(tester);

        await _key(tester, LogicalKeyboardKey.keyJ);
        expect(
          find.byKey(const ValueKey('tasks-row-sel-t1')),
          findsOneWidget,
          reason: 'j from no selection lands on the first row',
        );

        await _key(tester, LogicalKeyboardKey.keyJ);
        expect(find.byKey(const ValueKey('tasks-row-sel-t2')), findsOneWidget);

        await _key(tester, LogicalKeyboardKey.keyK);
        expect(find.byKey(const ValueKey('tasks-row-sel-t1')), findsOneWidget);

        await _key(tester, LogicalKeyboardKey.enter);
        await _waitFor(tester, () => daemon.stepsForTask.contains('t1'));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-step-row-s-0')),
        );
        expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
        expect(daemon.stepsForTask, contains('t1'));
      },
    );

    testWidgets(
      'TestTasksCollapseKeys: - collapses the selected plan block and + '
      'restores every row',
      (tester) async {
        seedTasks();
        await pumpTasks(tester);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-task-row-t2')),
        );
        await _focusTasksSection(tester);
        expect(_tasksTaskRows(tester), 2);

        await _key(tester, LogicalKeyboardKey.keyJ);
        await _key(tester, LogicalKeyboardKey.minus);
        expect(
          _tasksTaskRows(tester),
          0,
          reason: 'the selected task plan block collapsed',
        );
        expect(
          find.text('plan alpha'),
          findsWidgets,
          reason: 'the collapsed plan head stays visible',
        );

        await _key(tester, LogicalKeyboardKey.equal);
        expect(_tasksTaskRows(tester), 2);

        // The mouse path toggles the same block.
        await _tap(
          tester,
          find.byKey(const ValueKey('tasks-plan-toggle-pl-1')),
        );
        expect(_tasksTaskRows(tester), 0);
      },
    );

    testWidgets(
      'TestTaskLiveStepDurationAdvances: a running step ticks on the wall '
      'clock while a terminal step stays put',
      (tester) async {
        seedTasks();
        // The section's clock seam: production passes DateTime.now.
        var now = DateTime.utc(2026, 12, 26, 10, 0, 0);
        daemon.steps['t1'] = [
          _stepJson(
            's-live',
            taskId: 't1',
            description: 'running step',
            state: 'running',
            startedAt: '2026-12-26T09:59:30Z',
          ),
          _stepJson(
            's-done',
            taskId: 't1',
            description: 'finished step',
            sequence: 1,
            startedAt: '2026-12-26T09:58:00Z',
            completedAt: '2026-12-26T09:59:00Z',
          ),
        ];
        // The section's clock seam: production passes DateTime.now. The page
        // carries a TickerMode switch so this test can re-arm the 1s ticker
        // from the FAKE zone (the harness pumps real-zone builds so the HTTP
        // round trips land) and drive it with `pump(Duration)`.
        final tickerMode = ValueNotifier<bool>(true);
        addTearDown(tickerMode.dispose);
        final h = await _pumpApp(
          tester,
          daemon,
          page: () => ValueListenableBuilder<bool>(
            valueListenable: tickerMode,
            builder: (context, enabled, _) => GuiShell(
              section: GuiSection.tasks,
              body: TickerMode(
                enabled: enabled,
                child: TasksSection(clock: () => now),
              ),
            ),
          ),
          size: const Size(1440, 900),
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-task-row-t1')),
        );

        await _tap(tester, find.byKey(const ValueKey('tasks-task-row-t1')));
        await _waitFor(tester, () => daemon.stepsForTask.contains('t1'));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-step-duration-s-live')),
        );

        String duration(String stepId) => tester
            .widget<Text>(find.byKey(ValueKey('tasks-step-duration-$stepId')))
            .data!;
        expect(duration('s-live'), '30s');
        expect(duration('s-done'), '1m');

        // Re-arm the ticker under the fake clock: freeze (the build cancels
        // the real-zone ticker), then re-enable from the fake zone.
        tickerMode.value = false;
        await tester.pump();
        await tester.pump();
        tickerMode.value = true;
        await tester.pump();

        // The 1s ticker repaints from the injected clock: the live step moves,
        // the terminal step does not.
        now = now.add(const Duration(seconds: 5));
        await tester.pump(const Duration(seconds: 1));
        expect(duration('s-live'), '35s');
        expect(duration('s-done'), '1m');
      },
    );

    testWidgets(
      'TestStepToolCallTimeline: inspecting a step renders the per-step tool '
      'ledger from GET /tasks/steps/{id}/tool-calls',
      (tester) async {
        seedTasks();
        await pumpTasks(tester);

        await _tap(tester, find.byKey(const ValueKey('tasks-task-row-t1')));
        await _waitFor(tester, () => daemon.stepsForTask.contains('t1'));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-step-row-s-0')),
        );

        await _tap(tester, find.byKey(const ValueKey('tasks-step-row-s-0')));
        await _waitFor(tester, () => daemon.toolCallSteps.contains('s-0'));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-step-tool-calls')),
        );

        expect(
          daemon.toolCallSteps,
          contains('s-0'),
          reason: 'the ledger route is read for the inspected step',
        );
        expect(
          find.byKey(const ValueKey('tasks-tool-call-row-0')),
          findsOneWidget,
        );
        expect(find.text('fs.read'), findsOneWidget);
        expect(_contains('830ms'), findsWidgets);
        expect(find.text('shell'), findsOneWidget);
        expect(_contains('1.9s'), findsWidgets);
        expect(
          _contains('exit 1'),
          findsWidgets,
          reason: 'the failed call keeps its error text',
        );
      },
    );

    testWidgets('TestTasksProjectSwitchIsolation: switching the active project '
        'refetches and never shows the previous tree', (tester) async {
      daemon.projects = [
        _projectJson('proj-a', name: 'meept', path: '/tmp/meept'),
        _projectJson(
          'proj-b',
          name: 'strategist usa',
          path: '/tmp/strategist-usa',
        ),
      ];
      daemon.tasks = [
        _taskJson(
          'a1',
          name: 'task a1',
          goalId: 'ga',
          planId: 'pl-a',
          planName: 'Plan A',
          projectDir: '/tmp/meept',
        ),
        _taskJson(
          'b1',
          name: 'task b1',
          goalId: 'gb',
          planId: 'pl-b',
          planName: 'Plan B',
          projectDir: '/tmp/strategist-usa',
        ),
      ];
      await pumpTasks(tester);

      expect(find.text('task a1'), findsOneWidget);
      expect(find.text('task b1'), findsNothing);
      final before = daemon.taskRequests;

      // The app-wide project pick (the seam the session column's project
      // chooser writes) — tasks re-scope + re-read on it.
      final container = ProviderScope.containerOf(
        tester.element(find.byType(TasksSection)),
      );
      await _pumpNow(tester, () {
        container.read(activeProjectProvider.notifier).state = _project(
          'proj-b',
          name: 'strategist usa',
          path: '/tmp/strategist-usa',
        );
      });
      await _pumpUntil(tester, find.text('task b1'));
      await _waitFor(tester, () => daemon.taskRequests > before);

      expect(
        daemon.taskRequests,
        greaterThan(before),
        reason: 'a project switch must re-read GET /api/v1/tasks',
      );
      expect(find.text('task b1'), findsOneWidget);
      expect(
        find.text('task a1'),
        findsNothing,
        reason: "the previous project's rows must not leak across",
      );
    });

    testWidgets(
      'TestTasksFetchErrorIsSpecific: a 5xx task list renders the daemon '
      'cause with a retry, not a blank tree',
      (tester) async {
        seedTasks();
        daemon.failures['tasks'] = (500, 'task store offline: wal stuck');
        final h = await _pumpApp(
          tester,
          daemon,
          page: tasksPage,
          size: const Size(1440, 900),
          session: _session('sess-1'),
        );
        await _connect(tester, h);
        await _pumpUntil(tester, find.byKey(const ValueKey('tasks-error')));

        expect(
          _contains('task store offline: wal stuck'),
          findsWidgets,
          reason: 'the operator sees the cause, not "failed to load"',
        );
        expect(find.byKey(const ValueKey('tasks-retry')), findsOneWidget);

        // Retry with the failure cleared: the tree lands.
        daemon.failures.remove('tasks');
        await _tap(tester, find.byKey(const ValueKey('tasks-retry')));
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('tasks-task-row-t1')),
        );
        expect(find.byKey(const ValueKey('tasks-error')), findsNothing);
        expect(find.text('port the reader'), findsOneWidget);
      },
    );
  });

  // =========================================================================
  // changes
  // =========================================================================
  group('changes', () {
    Future<_Harness> pumpChanges(WidgetTester tester) async {
      final h = await _pumpApp(
        tester,
        daemon,
        realLocation: '/',
        size: const Size(1440, 900),
        session: _session('sess-1'),
      );
      // The drawer remembers the operator's tab; park it on changes before
      // the first frame (app-scope provider, exactly as the shell leaves it).
      await _pumpNow(tester, () {
        h.container.read(guiDrawerTabProvider.notifier).state =
            ContextTab.changes;
      });
      await _connect(tester, h);
      return h;
    }

    testWidgets(
      'TestChangeCardFeedRendersAndReviews: the feed renders a file row and '
      'reviews it in place; the drawer is the one changes surface',
      (tester) async {
        daemon.projects = [
          _projectJson('proj-1', name: 'meept', path: '/tmp/meept'),
        ];
        daemon.attention = [_changesItem()];
        daemon.pendingChanges['sess-1'] = [
          {
            'id': 'chg-1',
            'file_path': 'ui/flutter_ui/lib/theme/a.dart',
            'diff':
                '@@ -1,3 +1,4 @@\n+final accent = CyberpunkColors.orangePrimary;',
            'created_at': '2026-12-20T00:00:00Z',
            'expires_at': '2026-12-20T00:30:00Z',
          },
        ];
        await pumpChanges(tester);

        const rowKey = ValueKey('drawer-change-row-chg-1');
        await _pumpUntil(tester, find.byKey(rowKey));
        // Let the drawer's deferred (1s, activation-timer) reads land — the
        // feed, then the registry join that supplies the diff bytes.
        await tester.pump(const Duration(seconds: 1));
        await _pumpUntil(tester, find.byKey(rowKey));

        expect(find.byKey(rowKey), findsOneWidget);
        expect(
          find.byKey(const ValueKey('drawer-change-path-chg-1')),
          findsOneWidget,
          reason: 'the row names the staged file',
        );
        expect(
          find.byKey(const ValueKey('drawer-change-status-chg-1')),
          findsOneWidget,
          reason: 'the row carries a status word',
        );
        // The detail pane opens on the first row and shows its diff bytes.
        expect(
          find.byKey(const ValueKey('drawer-changes-detail')),
          findsOneWidget,
        );
        expect(
          _contains('+final accent = CyberpunkColors.orangePrimary;'),
          findsWidgets,
          reason: 'the diff body renders verbatim in the drawer',
        );
        expect(
          find.byKey(const ValueKey('drawer-change-accept')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('drawer-change-reject')),
          findsOneWidget,
        );

        // 2026-12-30 (duplicate-surface retirement): the drawer IS the changes
        // review surface now. `/tools/changes` redirects back here, so the old
        // `open changes panel` escape hatch is gone and the drawer's own bulk
        // control is the whole list.
        expect(
          find.byKey(const ValueKey('changes-bulk-approve')),
          findsOneWidget,
          reason: 'accept all lives in the drawer, its one review surface',
        );
        expect(
          find.byKey(const ValueKey('changes-bulk-review')),
          findsNothing,
          reason: 'the panel escape hatch retired with /tools/changes',
        );
      },
    );

    testWidgets(
      'TestChangeFeedEmptyState: a feed with no changes items renders the '
      'empty line, never an error',
      (tester) async {
        daemon.projects = [
          _projectJson('proj-1', name: 'meept', path: '/tmp/meept'),
        ];
        daemon.attention = const [];
        await pumpChanges(tester);
        await tester.pump(const Duration(seconds: 1));
        await _pumpUntil(tester, find.byKey(const ValueKey('changes-empty')));

        expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
        expect(find.text('nothing pending for this session.'), findsOneWidget);
        expect(
          find.byKey(const ValueKey('drawer-changes-error')),
          findsNothing,
        );
        expect(_contains('unavailable'), findsNothing);
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('drawer-changes-count')),
            matching: find.text('0 changes'),
          ),
          findsOneWidget,
        );
      },
    );

    testWidgets(
      'TestChangeFeedErrorNamesTheCause: a 5xx attention feed renders a '
      'specific message instead of an empty queue',
      (tester) async {
        daemon.projects = [
          _projectJson('proj-1', name: 'meept', path: '/tmp/meept'),
        ];
        daemon.failures['attention'] = (
          500,
          'attention store offline: index rebuild',
        );
        final h = await pumpChanges(tester);
        await _pumpUntil(
          tester,
          find.byKey(const ValueKey('drawer-changes-error')),
        );

        expect(
          find.byKey(const ValueKey('drawer-changes-error')),
          findsOneWidget,
        );
        expect(
          _contains('attention store offline: index rebuild'),
          findsWidgets,
          reason: 'the daemon cause is named, not swallowed',
        );
        expect(
          find.byKey(const ValueKey('changes-empty')),
          findsNothing,
          reason: 'a failed read must not masquerade as an empty queue',
        );
        expect(
          h.container.read(overwatchProvider).error,
          isNotNull,
          reason: 'the provider carries the failure, not a zero-item feed',
        );
      },
    );
  });
}
