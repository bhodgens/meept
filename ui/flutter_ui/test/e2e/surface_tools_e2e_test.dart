// E2E tier: the tools surface (three columns + honest availability).
//
// Pumps the REAL production [ToolsHub] against a loopback HTTP daemon that
// speaks the three routes availability is derived from, and asserts RENDERED
// CONTENT (the state word beside each dot, the topbar counts, the rows that
// survive a filter, which panel is mounted) — never a sleep, every wait is
// bounded by an observed outcome.
//
// What each test pins:
//
//   structure   topbar (`RAIL › TOOLS`, title `tools`, ready / needs config /
//               off pills), the category nav with counts, the tool rows and
//               the panel host all coexist — the panel no longer replaces the
//               list.
//   honesty     `needs config` / `off` appear ONLY where a real signal says
//               so: the calendar's permanent 503 (`calendar service not
//               available`), `multiuser.enabled = false` (users off) and the
//               kanban sidecar being unreachable. A 500 from the calendar is
//               NOT a configuration state: the row stays `ready`.
//   filtering   category narrows and restores; search matches the PURPOSE as
//               well as the name; `clear filters` resets BOTH.
//   selection   selecting a row swaps the right panel while the list stays
//               mounted.
//
// Wire shapes: GET /api/v1/capabilities -> {capabilities:[{id,state,reason,
// checked_at}]} (handleCapabilities, capabilities.go) is the source of truth
// for every row; the older-daemon fallback routes are still scripted here so
// the fallback can be proven: GET /api/v1/config/main -> {path, content,
// writable} (handleGetMainConfig); GET /api/v1/calendar/today -> {events:[...]}
// or the switched-off 503 body; POST /api/v1/bus/call -> the kanban
// board-token mint.
//
// DO NOT import from production code beyond the surfaces under test.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/tools_dropdown.dart' show kToolEntries;
import 'package:meept_ui/features/kanban/kanban_provider.dart'
    show kanbanSidecarDioProvider;
import 'package:meept_ui/features/memory/memory_panel.dart';
import 'package:meept_ui/features/overwatch/attention_pane.dart'
    show AttentionPane;
import 'package:meept_ui/features/overwatch/overwatch_provider.dart'
    show selectedProjectProvider;
import 'package:meept_ui/features/prompts/prompt_panel.dart';
import 'package:meept_ui/features/tools/tools_hub.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import 'stub_daemon.dart' show useRealHttp;

// ---------------------------------------------------------------------------
// Stub daemon (this file only)
// ---------------------------------------------------------------------------

/// Builds a GET /api/v1/capabilities body for every directory tool: `ready`
/// unless [states] names a different state, with [reasons] as the daemon's
/// justification string. Mirrors the Go handler's shape
/// (internal/comm/http/capabilities.go).
Map<String, dynamic> capabilitiesPayload({
  Map<String, String> states = const <String, String>{},
  Map<String, String> reasons = const <String, String>{},
}) => {
  'capabilities': [
    for (final entry in kToolEntries)
      {
        'id': entry.id,
        'state': states[entry.id] ?? 'ready',
        'reason': reasons[entry.id] ?? '',
        'checked_at': '2026-12-30T00:00:00Z',
      },
  ],
};

/// In-process daemon serving the routes the tools surface reads.
class ToolsStub {
  ToolsStub._(this._server);

  final HttpServer _server;
  final Set<WebSocket> _sockets = <WebSocket>{};

  /// Raw meept.json5 text served by GET /api/v1/config/main (the
  /// older-daemon FALLBACK probes read it; a capabilities-serving daemon does
  /// not).
  String mainConfig =
      '{"multiuser":{"enabled":true},"kanban":{"enabled":true}}';

  /// GET /api/v1/capabilities body. Default: every directory tool ready (the
  /// daemon's answer for a healthy install). Set to null to script an OLDER
  /// daemon that predates the endpoint — the stub then answers 404, which is
  /// the client's fallback signal.
  Map<String, dynamic>? capabilitiesBody = capabilitiesPayload();

  /// GET /api/v1/calendar/today answer: 200 by default, or a scripted status
  /// with [calendarError] as the body's `error`.
  int calendarStatus = 200;
  String calendarError = '';

  /// `METHOD path` in arrival order.
  final List<String> requestLog = <String>[];

  static Future<ToolsStub> start() async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final stub = ToolsStub._(server);
    unawaited(stub._serve());
    return stub;
  }

  int get port => _server.port;

  int requestCount(String entry) =>
      requestLog.where((entry_) => entry_ == entry).length;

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
    try {
      if (method == 'GET' && path == '/ws') {
        final socket = await WebSocketTransformer.upgrade(req);
        _sockets.add(socket);
        return;
      }
      if (method == 'GET' && path == '/api/v1/status') {
        return await _json(req, 200, {'status': 'ok'});
      }
      if (method == 'GET' && path == '/api/v1/config/main') {
        return await _json(req, 200, {
          'path': '/stub/meept.json5',
          'content': mainConfig,
          'writable': true,
        });
      }
      if (method == 'GET' && path == '/api/v1/capabilities') {
        final body = capabilitiesBody;
        if (body == null) {
          return await _json(req, 404, {'error': 'no route: GET $path'});
        }
        return await _json(req, 200, body);
      }
      if (method == 'GET' && path == '/api/v1/calendar/today') {
        if (calendarStatus == 200) {
          return await _json(req, 200, {'events': <Map<String, dynamic>>[]});
        }
        return await _json(req, calendarStatus, {'error': calendarError});
      }
      if (method == 'GET' && path == '/api/v1/board/list') {
        // KanbanService.listBoards: the sidecar is UP (the availability probe
        // reads this as `ready`).
        return await _json(req, 200, {'boards': <Map<String, dynamic>>[]});
      }
      if (method == 'POST' && path == '/api/v1/bus/call') {
        // Kanban board-token mint (kanban.token.mint).
        return await _json(req, 200, {
          'result': {
            'token': 'board-token-e2e',
            'grants': ['board.read'],
            'expires_at': DateTime.now()
                .toUtc()
                .add(const Duration(minutes: 5))
                .toIso8601String(),
          },
        });
      }
      return await _json(req, 404, {'error': 'no route: $method $path'});
    } catch (_) {
      // Client hung up mid-response; nothing to report.
    }
  }

  Future<void> _json(HttpRequest req, int status, Object body) async {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    await req.response.close();
  }
}

// ---------------------------------------------------------------------------
// Pump / wait helpers
// ---------------------------------------------------------------------------

/// Pump [child] inside the REAL provider graph pointed at [stub].
///
/// The mount runs inside [WidgetTester.runAsync] (like the other surface e2e
/// suites): the panels' first fetches must be real I/O, not fake-async timers
/// that are still pending when the test ends.
Future<ProviderContainer> pumpTools(
  WidgetTester tester, {
  required ToolsStub stub,
  required Widget child,

  /// The sidecar lane the kanban probe dials. Defaults to a Dio pointed at
  /// [stub] (a live sidecar answering GET /api/v1/board/list); pass
  /// [closedPortDio] to script the `sidecar not running` signal.
  Dio? sidecarDio,
  List<Override> overrides = const [],
}) async {
  // Wide enough for three columns plus a panel body.
  tester.view.physicalSize = const Size(1600, 1100);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith(
        (ref) =>
            SdkApiClient(host: '127.0.0.1', port: stub.port, scheme: 'http'),
      ),
      kanbanSidecarDioProvider.overrideWithValue(
        sidecarDio ??
            Dio(BaseOptions(baseUrl: 'http://127.0.0.1:${stub.port}')),
      ),
      ...overrides,
    ],
  );
  await tester.runAsync(() async {
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp(home: Scaffold(body: child)),
      ),
    );
  });
  await tester.pump();

  // Tear down in the same order the real app does: unmount, dispose the
  // graph, then let any transport timer expire so the binding has nothing
  // pending.
  addTearDown(() async {
    await tester.pumpWidget(const SizedBox());
    container.dispose();
    await tester.pump();
    await tester.pump(const Duration(minutes: 6));
    await tester.pump();
  });
  return container;
}

/// Yield REAL time while pumping frames until [ready] holds, bounded.
Future<void> waitForOutcome(
  WidgetTester tester,
  bool Function() ready, {
  String describe = 'outcome',
  Duration timeout = const Duration(seconds: 15),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    if (ready()) return;
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 20)),
    );
    await tester.pump(const Duration(milliseconds: 20));
  }
  expect(ready(), isTrue, reason: 'tools e2e: $describe never rendered');
}

bool presentKey(String key) => find.byKey(ValueKey(key)).evaluate().isNotEmpty;

/// Tap a keyed control inside [WidgetTester.runAsync]: a tap that mounts a
/// panel starts real I/O, which must not become a pending fake-async timer.
Future<void> tapRow(WidgetTester tester, String key) async {
  await tester.runAsync(() async {
    await tester.tap(find.byKey(ValueKey(key)));
    await tester.pump();
  });
  await tester.pump();
}

/// The rendered state word of one tool row.
String rowState(WidgetTester tester, String id) =>
    tester.widget<Text>(find.byKey(ValueKey('tool-row-state-$id'))).data!;

/// The rendered value of one topbar pill.
String pillValue(WidgetTester tester, String slug) =>
    tester.widget<Text>(find.byKey(ValueKey('surface-pill-value-$slug'))).data!;

/// A Dio pointed at a loopback port with nothing listening: a real transport
/// refusal, so [KanbanService] maps it to its `sidecar not running` error
/// instead of the test inventing the state.
Dio closedPortDio() {
  return Dio(
    BaseOptions(
      baseUrl: 'http://127.0.0.1:1',
      connectTimeout: const Duration(seconds: 2),
    ),
  );
}

// ---------------------------------------------------------------------------

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late ToolsStub stub;

  setUp(() async {
    stub = await ToolsStub.start();
  });

  tearDown(() async {
    await stub.dispose();
  });

  group('tools surface structure', () {
    testWidgets('topbar, category nav, rows and the panel host all render '
        'together, with counts derived from real signals', (tester) async {
      await pumpTools(tester, stub: stub, child: const ToolsHub());

      await waitForOutcome(
        tester,
        () =>
            presentKey('tool-row-state-calendar') &&
            rowState(tester, 'calendar') == 'ready',
        describe: 'the tool rows after the daemon answered',
      );

      // Topbar: eyebrow, title, honest counts (nothing is wrong in this
      // daemon, so every tool the daemon answered is ready). 10, not 13: the
      // 2026-12-30 duplicate-surface retirement removed branches, changes and
      // memory-review from the directory (their surfaces are the sessions
      // drawer's branches/changes tabs and the overwatch attention queue).
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('surface-topbar-eyebrow')))
            .data,
        'RAIL › TOOLS',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('surface-topbar-title')))
            .data,
        'tools',
      );
      expect(pillValue(tester, 'ready'), '10');
      expect(pillValue(tester, 'needs-config'), '0');
      expect(pillValue(tester, 'off'), '0');

      // Three columns: the category nav (with counts), the rows, the panel.
      for (final category in <String>[
        'all',
        'lookup',
        'authoring',
        'dev',
        'connect',
        'observe',
      ]) {
        expect(
          presentKey('tools-category-$category'),
          isTrue,
          reason: 'category "$category" must be in the nav',
        );
      }
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('tools-category-count-all')),
            )
            .data,
        '10',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('tools-category-count-authoring')),
            )
            .data,
        '2',
        reason: 'authoring is reflection + skills',
      );
      expect(presentKey('tools-rows'), isTrue);
      expect(presentKey('tools-hub-card'), isTrue);
      // The list and the panel coexist (the old hub replaced the list).
      expect(presentKey('tool-row-memory'), isTrue);
      expect(find.byType(MemoryPanel), findsOneWidget);

      // 2026-12-30 duplicate-surface retirement: the three ids that used to
      // duplicate the drawer / overwatch surfaces have no directory row.
      for (final retired in const ['branches', 'changes', 'memory-review']) {
        expect(
          presentKey('tool-row-$retired'),
          isFalse,
          reason: '$retired is retired from the directory',
        );
      }

      // Every row carries the state WORD beside its dot (never colour alone).
      expect(rowState(tester, 'memory'), 'ready');
      expect(rowState(tester, 'calendar'), 'ready');
    });

    testWidgets('the search field narrows on the PURPOSE line too, and the '
        'category nav counts stay registry-wide', (tester) async {
      await pumpTools(tester, stub: stub, child: const ToolsHub());
      await waitForOutcome(
        tester,
        () => presentKey('tool-row-state-calendar'),
        describe: 'the tool rows',
      );

      // 'agenda' appears only in calendar's purpose ("agenda and create
      // event") — not in any name or id. (The old probe used branches'
      // 'checkout' purpose; branches left the directory 2026-12-30.)
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'agenda',
      );
      await tester.pump();
      expect(presentKey('tool-row-calendar'), isTrue);
      expect(presentKey('tool-row-memory'), isFalse);
      expect(presentKey('tool-row-prompts'), isFalse);
      expect(presentKey('surface-empty'), isFalse);

      // A name match still works.
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'prompts',
      );
      await tester.pump();
      expect(presentKey('tool-row-prompts'), isTrue);
      expect(presentKey('tool-row-calendar'), isFalse);
    });

    testWidgets('the category filter narrows the rows and restores them', (
      tester,
    ) async {
      await pumpTools(tester, stub: stub, child: const ToolsHub());
      await waitForOutcome(
        tester,
        () => presentKey('tool-row-state-memory'),
        describe: 'the tool rows',
      );

      await tapRow(tester, 'tools-category-authoring');
      expect(presentKey('tool-row-skills'), isTrue);
      expect(presentKey('tool-row-reflection'), isTrue);
      expect(presentKey('tool-row-memory'), isFalse);
      expect(presentKey('tool-row-kanban'), isFalse);
      // The nav stays put: it is the filter, not part of the list.
      expect(presentKey('tools-category-all'), isTrue);

      await tapRow(tester, 'tools-category-all');
      expect(presentKey('tool-row-memory'), isTrue);
      expect(presentKey('tool-row-kanban'), isTrue);
    });

    testWidgets('selecting a tool swaps the panel and the list stays mounted', (
      tester,
    ) async {
      await pumpTools(tester, stub: stub, child: const ToolsHub());
      await waitForOutcome(
        tester,
        () => presentKey('tool-row-state-prompts'),
        describe: 'the tool rows',
      );

      // Opens on the first directory entry (memory).
      expect(find.byType(MemoryPanel), findsOneWidget);
      expect(find.byType(PromptPanel), findsNothing);
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('tools-hub-title'))).data,
        'memory',
      );

      await tapRow(tester, 'tool-row-prompts');
      await waitForOutcome(
        tester,
        () => find.byType(PromptPanel).evaluate().isNotEmpty,
        describe: 'the prompts panel',
      );

      // The right pane swapped...
      expect(find.byType(PromptPanel), findsOneWidget);
      expect(find.byType(MemoryPanel), findsNothing);
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('tools-hub-title'))).data,
        'prompts',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('tools-hub-description')))
            .data,
        'prompt library and detail',
      );
      // ...and the list did NOT go away (the old hub replaced the whole pane).
      expect(presentKey('tools-rows'), isTrue);
      expect(presentKey('tool-row-memory'), isTrue);
      expect(presentKey('tool-row-calendar'), isTrue);
      expect(presentKey('tools-category-nav'), isTrue);
    });

    testWidgets('the empty state offers one escape that resets the category '
        'AND the search', (tester) async {
      await pumpTools(tester, stub: stub, child: const ToolsHub());
      await waitForOutcome(
        tester,
        () => presentKey('tool-row-state-memory'),
        describe: 'the tool rows',
      );

      // authoring + "calendar" cannot match: reflection/skills carry neither.
      await tapRow(tester, 'tools-category-authoring');
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'calendar',
      );
      await tester.pump();

      expect(presentKey('surface-empty'), isTrue);
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('surface-empty-message')))
            .data,
        'no tools match this filter',
      );
      expect(presentKey('surface-empty-escape'), isTrue);
      expect(
        tester
            .widget<Text>(
              find.descendant(
                of: find.byKey(const ValueKey('surface-empty-escape')),
                matching: find.byType(Text),
              ),
            )
            .data,
        'clear filters',
      );

      await tapRow(tester, 'surface-empty-escape');

      // Both halves are reset: the search field is empty AND the category is
      // back to `all` (memory is a lookup tool, so it can only reappear when
      // the category reset).
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('surface-filter-search')),
            )
            .controller!
            .text,
        '',
      );
      expect(presentKey('tool-row-memory'), isTrue);
      expect(presentKey('tool-row-calendar'), isTrue);
      expect(presentKey('surface-empty'), isFalse);
    });
  });

  group('honest availability', () {
    testWidgets('every state comes from the daemon capabilities answer: the '
        'client asks the endpoint and never re-derives the rows itself', (
      tester,
    ) async {
      // Calendar needs config, users off, kanban needs config, voice unknown —
      // the daemon's answer, scripted exactly as internal/comm/http serves it.
      stub.capabilitiesBody = capabilitiesPayload(
        states: {
          'calendar': 'needs_config',
          'users': 'off',
          'kanban': 'needs_config',
        },
        reasons: {
          'calendar': 'calendar service not available',
          'users': 'multiuser.enabled = false',
          'kanban': 'kanban sidecar not reachable (connection refused)',
          'voice': 'unknown: no capability probe',
        },
      );

      await pumpTools(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'kanban'),
        // A live sidecar lane would ALSO answer; the point of this test is
        // that the client never dials it for availability any more.
        sidecarDio: closedPortDio(),
      );

      await waitForOutcome(
        tester,
        () =>
            rowState(tester, 'calendar') == 'needs config' &&
            rowState(tester, 'users') == 'off' &&
            rowState(tester, 'kanban') == 'needs config',
        describe: 'the three availability signals',
      );

      // The counts follow the daemon's answer: 10 tools, 2 needing config
      // (calendar, kanban), 1 off (users), 7 ready.
      expect(pillValue(tester, 'ready'), '7');
      expect(pillValue(tester, 'needs-config'), '2');
      expect(pillValue(tester, 'off'), '1');

      // The panel header names WHY, in the daemon's own terms.
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('tools-hub-state-note')))
            .data,
        contains('kanban sidecar not reachable'),
      );
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('tools-hub-state'))).data,
        'needs config',
      );

      // A tool the daemon reports no probe for is still `ready`, and its
      // reason says nobody checked — never an invented state.
      expect(rowState(tester, 'voice'), 'ready');
      expect(rowState(tester, 'memory'), 'ready');
      expect(rowState(tester, 'metrics'), 'ready');

      // The daemon owns the answer: the endpoint was asked, and the local
      // probes (config document / calendar 503) were NOT.
      expect(stub.requestCount('GET /api/v1/capabilities'), 1);
      expect(stub.requestCount('GET /api/v1/config/main'), 0);
      expect(stub.requestCount('GET /api/v1/calendar/today'), 0);
    });

    testWidgets('an absent endpoint (older daemon) falls back to the local '
        'probes without an error', (tester) async {
      // No capabilities route: the stub answers 404, the pre-endpoint
      // daemon's behaviour.
      stub.capabilitiesBody = null;
      stub.calendarStatus = 503;
      stub.calendarError = 'calendar service not available';
      stub.mainConfig =
          '{"multiuser":{"enabled":false},"kanban":{"enabled":true,'
          '"sidecar_enabled":true}}';

      await pumpTools(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'kanban'),
        // The sidecar lane throws a real transport refusal (nothing listens
        // on 127.0.0.1:1), which is the fallback's `sidecar not running`
        // signal.
        sidecarDio: closedPortDio(),
      );

      await waitForOutcome(
        tester,
        () =>
            rowState(tester, 'calendar') == 'needs config' &&
            rowState(tester, 'users') == 'off' &&
            rowState(tester, 'kanban') == 'needs config',
        describe: 'the fallback availability signals',
      );

      // The three probed states are the same ones the surface showed before
      // the endpoint existed — but the OTHER seven tools have no local signal,
      // and a tool nobody checked reads `unknown`, never `ready` by
      // construction.
      expect(pillValue(tester, 'ready'), '0');
      expect(pillValue(tester, 'needs-config'), '2');
      expect(pillValue(tester, 'off'), '1');
      expect(pillValue(tester, 'unknown'), '7');

      // The endpoint was attempted first, and the fallback really ran.
      expect(stub.requestCount('GET /api/v1/capabilities'), 1);
      expect(
        stub.requestCount('GET /api/v1/config/main'),
        greaterThan(0),
        reason: 'the older-daemon fallback reads the config document',
      );
      expect(
        stub.requestCount('GET /api/v1/calendar/today'),
        greaterThan(0),
        reason: 'the older-daemon fallback keeps the calendar 503 probe',
      );

      // No error surface: the rows rendered from the fallback answer.
      expect(presentKey('tools-rows'), isTrue);
      expect(
        rowState(tester, 'memory'),
        'unknown',
        reason:
            'the fallback has no signal for memory, so it cannot claim ready',
      );
    });

    testWidgets('fallback: a config flag alone decides a tool without dialing '
        'it — kanban.enabled = false', (tester) async {
      stub.capabilitiesBody = null;
      stub.mainConfig = '{"kanban":{"enabled":false}}';

      await pumpTools(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'kanban'),
        // If the probe dialled the sidecar anyway, this would refuse.
        sidecarDio: closedPortDio(),
      );

      await waitForOutcome(
        tester,
        () =>
            rowState(tester, 'kanban') == 'needs config' &&
            rowState(tester, 'users') == 'off',
        describe: 'kanban / users availability',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('tools-hub-state-note')))
            .data,
        contains('kanban is switched off'),
      );
    });

    testWidgets('fallback: a 500 is a failure, not a configuration state — '
        'the calendar row is unknown, not ready', (tester) async {
      stub.capabilitiesBody = null;
      stub.calendarStatus = 500;
      stub.calendarError = 'calendar backend crashed: ical feed unreadable';

      await pumpTools(tester, stub: stub, child: const ToolsHub());
      await waitForOutcome(
        tester,
        () => presentKey('tool-row-state-calendar'),
        describe: 'the tool rows',
      );
      // Wait for the fallback pass to PUBLISH (users is config-driven, so it
      // is set by the same pass that sets calendar): a request that merely
      // started is not an answer.
      await waitForOutcome(
        tester,
        () => rowState(tester, 'users') == 'ready',
        describe: 'the published fallback state',
      );
      expect(stub.requestCount('GET /api/v1/calendar/today'), greaterThan(0));
      await tester.pump();

      expect(
        rowState(tester, 'calendar'),
        'unknown',
        reason: 'a 500 is not a config signal, and it is not health either',
      );
      expect(pillValue(tester, 'needs-config'), '0');
      expect(pillValue(tester, 'off'), '0');
      expect(
        pillValue(tester, 'unknown'),
        '8',
        reason: 'calendar plus the seven OTHER tools with no local signal',
      );
    });

    testWidgets('fallback: an unreadable config is unknown for the tools that '
        'depend on it, never ready', (tester) async {
      stub.capabilitiesBody = null;
      // Not valid JSON5: the fallback reads nothing and must not guess.
      stub.mainConfig = 'this is not a config document';
      stub.calendarStatus = 200;

      // Select `users` so the panel note under assertion is that row's.
      await pumpTools(
        tester,
        stub: stub,
        child: const ToolsHub(initialToolId: 'users'),
      );
      await waitForOutcome(
        tester,
        () => rowState(tester, 'calendar') == 'ready',
        describe: 'the fallback state published',
      );
      await tester.pump();

      // users and kanban depend on the document: nobody could read it, so
      // neither can claim a state. The users panel's own default is OFF, so a
      // `ready` here contradicted it — that was the bug.
      expect(rowState(tester, 'users'), 'unknown');
      expect(rowState(tester, 'kanban'), 'unknown');
      expect(pillValue(tester, 'ready'), '1'); // calendar answered 200
      expect(pillValue(tester, 'needs-config'), '0');
      expect(pillValue(tester, 'off'), '0');
      expect(pillValue(tester, 'unknown'), '9');
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('tools-hub-state-note')))
            .data,
        contains('main config unreadable'),
        reason: 'the reason is rendered, not just the word',
      );
    });

    testWidgets('the daemon answer is asked again on refresh, never derived', (
      tester,
    ) async {
      await pumpTools(tester, stub: stub, child: const ToolsHub());
      await waitForOutcome(
        tester,
        () => stub.requestCount('GET /api/v1/capabilities') >= 1,
        describe: 'the capabilities probe',
      );
      // Wait for the FIRST probe to be applied before tapping refresh: the
      // probe() single-flight guard drops a refresh that arrives while the
      // initial request is still in flight (requestCount counts arrival).
      await waitForOutcome(
        tester,
        () =>
            presentKey('tool-row-state-calendar') &&
            rowState(tester, 'calendar') == 'ready',
        describe: 'the initial capabilities answer applied',
      );

      stub.capabilitiesBody = capabilitiesPayload(
        states: {'calendar': 'needs_config'},
        reasons: {'calendar': 'calendar service not available'},
      );

      await tester.runAsync(() async {
        await tester.tap(find.byKey(const ValueKey('tools-hub-refresh')));
        await tester.pump();
      });

      await waitForOutcome(
        tester,
        () => rowState(tester, 'calendar') == 'needs config',
        describe: 'the refreshed calendar state',
      );
      expect(stub.requestCount('GET /api/v1/capabilities'), 2);
      expect(stub.requestCount('GET /api/v1/config/main'), 0);
    });
  });

  // -------------------------------------------------------------------------
  // 2026-12-30 duplicate-surface retirement
  //
  // `branches`, `changes` and `memory-review` left the tools directory because
  // each duplicated a surface that lives somewhere better: the sessions
  // drawer's branches tab (ContextTab.branches), the drawer's changes review
  // body (_ChangesBody) and the overwatch attention queue (AttentionPane).
  // These pins are the retirement contract in BOTH directions:
  //   * the ids must NOT come back to the directory (re-adding one is red), and
  //   * the legacy routes must still RESOLVE — as redirects to those homes,
  //     never a 404 (dropping a redirect is red).
  // -------------------------------------------------------------------------
  group('retired duplicate entries', () {
    test('the three retired ids are absent from the directory registry', () {
      const retired = ['branches', 'changes', 'memory-review'];
      expect(kToolEntries.map((e) => e.id), isNot(contains(anyOf(retired))));
      expect(
        kToolEntries,
        hasLength(10),
        reason: '13 entries minus the 3 retired duplicates',
      );
    });

    /// Pump the real router at [location] against [stub] and return it.
    Future<GoRouter> pumpRoute(
      WidgetTester tester,
      String location,
      ToolsStub stub, {
      List<Override> overrides = const [],
    }) async {
      tester.view.physicalSize = const Size(1600, 1100);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith(
            (ref) => SdkApiClient(
              host: '127.0.0.1',
              port: stub.port,
              scheme: 'http',
            ),
          ),
          // These tests pin the redirect/routing contract, not plan loading.
          // B-02's PlanNotifier auto-seeds plans when constructed with a
          // websocket; build it without one here so no plans HTTP starts
          // inside the fake-async zone.
          planProvider.overrideWith(
            (ref) => PlanNotifier(sdkClient: ref.watch(sdkClientProvider)),
          ),
          kanbanSidecarDioProvider.overrideWithValue(
            Dio(BaseOptions(baseUrl: 'http://127.0.0.1:${stub.port}')),
          ),
          ...overrides,
        ],
      );
      final router = buildRouter(initialLocation: location);
      await tester.runAsync(() async {
        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: MaterialApp.router(routerConfig: router),
          ),
        );
      });
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 20));

      addTearDown(() async {
        await tester.pumpWidget(const SizedBox());
        router.dispose();
        container.dispose();
        await tester.pump();
        await tester.pump(const Duration(minutes: 6));
        await tester.pump();
      });
      return router;
    }

    for (final home in const [
      (route: '/tools/branches', tab: 'branches'),
      (route: '/tools/changes', tab: 'changes'),
    ]) {
      testWidgets('${home.route} redirects to the sessions drawer on the '
          '${home.tab} tab', (tester) async {
        final router = await pumpRoute(tester, home.route, stub);

        // A redirect, not a second copy of the page and not a 404.
        expect(router.state.uri.path, '/');
        expect(router.state.uri.queryParameters['drawer'], home.tab);
        expect(find.text('404'), findsNothing);
        // The drawer is the surface: its tab and the requested body render.
        expect(presentKey('drawer-tab-${home.tab}'), isTrue);
        expect(presentKey('drawer-body-${home.tab}'), isTrue);
      });
    }

    testWidgets('/tools/memory-review redirects to the overwatch attention '
        'queue', (tester) async {
      // The attention queue is the overwatch tab's drill-mode right pane, so
      // select a project: that is the state a user reaches the queue in.
      final router = await pumpRoute(
        tester,
        '/tools/memory-review',
        stub,
        overrides: [selectedProjectProvider.overrideWith((ref) => 'proj-1')],
      );

      expect(router.state.uri.path, '/overwatch');
      expect(find.text('404'), findsNothing);
      expect(presentKey('overwatch-tab'), isTrue);
      expect(find.byType(AttentionPane), findsOneWidget);
    });
  });
}
