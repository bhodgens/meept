// E2E tier: CROSS-SURFACE KIT CONSISTENCY.
//
// Every other surface suite proves ONE surface. Nothing proved that the three
// collection surfaces built on `features/home/surface_kit.dart` still agree
// with each other — so the kit can drift one surface at a time and every
// single-surface test stays green. This file walks queue, automations and
// tools from ONE test body, asserting the same four grammar rules on each:
//
//   eyebrow      `RAIL › <SECTION>`, drawn by the shared `SurfaceTopbar`
//                (`surface-topbar-eyebrow`), never a hand-rolled header.
//   filter strip one shared `SurfaceFilterStrip` (`surface-filter`), with
//                ONE active filter at a time — the kit's chips where the
//                surface has chips (queue, automations), the category nav
//                where the surface replaced them (tools renders zero chips by
//                design, see `_ToolsHubState.build`).
//   empty escape the shared `SurfaceEmptyState` escape re-opens the collection
//                by clearing BOTH the chip/category AND the search text; an
//                escape that only cleared one would leave the surface empty.
//   dot + word   state is a `SurfaceStateDot` PLUS the word beside it, never
//                colour alone (design principle 4).
//
// The rules are asserted per surface and the per-surface rows are asserted to
// EXIST first, so a blank surface cannot satisfy any of them: a `findsNothing`
// check alone would pass on a surface that never rendered.
//
// Hermetic: an in-process HTTP stub on a loopback socket answers only the
// routes these three surfaces read; every wait is a bounded condition poll,
// never a sleep. Same harness idiom as surface_queue_kanban_e2e_test.dart
// (real provider graph, real SdkApiClient, real widgets; only the app's own
// DI seams overridden).
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/semantics.dart' show SemanticsProperties;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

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

const String _apiKey = 'e2e-kit-key';

/// The chip ids each surface's filter strip renders (the kit's `chipId`s).
/// `tools` has none by design — its one-of-N control is the category nav, and
/// `_assertSingleActiveFilter` falls back to it.
const List<String> kQueueChips = [
  'all',
  'running',
  'pending',
  'failed',
  'dead',
];
const List<String> kAutomationChips = ['all', 'enabled', 'paused', 'ended'];
const List<String> kToolCategories = [
  'all',
  'lookup',
  'authoring',
  'dev',
  'connect',
  'observe',
];

/// Dead WebSocket: these surfaces read HTTP only. A silent socket keeps the
/// real reconnect/timer loop out of this tier.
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
// In-process stub for the three surfaces' routes
// ---------------------------------------------------------------------------

class _KitStub {
  _KitStub._(this._server);

  final HttpServer _server;

  List<Map<String, dynamic>> queueJobs = [];
  List<Map<String, dynamic>> schedulerJobs = [];

  /// Raw meept.json5 text served by GET /api/v1/config/main. Users are off
  /// (the default) and kanban is on, so the tools surface has at least one
  /// `off` row and one `ready` kanban row without inventing a state.
  String mainConfig =
      '{"multiuser":{"enabled":false},"kanban":{"enabled":true}}';

  static Future<_KitStub> start() async {
    final stub = _KitStub._(
      await HttpServer.bind(InternetAddress.loopbackIPv4, 0),
    );
    unawaited(stub._serve());
    return stub;
  }

  int get port => _server.port;

  String get baseUrl => 'http://127.0.0.1:${_server.port}';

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
    try {
      await utf8.decoder.bind(req).join();
      if (req.method == 'GET' && path == '/ws') {
        final socket = await WebSocketTransformer.upgrade(req);
        await socket.close();
        return;
      }
      if (req.method == 'GET' && path == '/api/v1/status') {
        return _json(req, 200, {'status': 'ok'});
      }
      if (req.method == 'GET' && path == '/api/v1/queue/jobs') {
        return _json(req, 200, {'jobs': queueJobs, 'count': queueJobs.length});
      }
      if (req.method == 'GET' && path == '/api/v1/queue/stats') {
        // *queue.QueueStats has no json tags, so the wire keys are the Go
        // field names; the client accepts both casings.
        return _json(req, 200, {
          'by_state': {
            'pending': 1,
            'claimed': 1,
            'processing': 0,
            'completed': 4,
            'failed': 1,
            'dead': 1,
          },
          'dead_count': 1,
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
        // A switched-off calendar is the ONE wire signal the tools surface
        // turns into `needs config`.
        return _json(req, 503, {'error': 'calendar service not available'});
      }
      if (req.method == 'GET' && path == '/api/v1/board/list') {
        // Kanban sidecar UP: the availability probe reads this as `ready`.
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

// ---------------------------------------------------------------------------
// Harness (same shape as the other surface e2e files)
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

/// A `testWidgets` that always tears the provider graph down BEFORE the
/// binding's pending-timer invariant runs.
void kitTest(String name, Future<void> Function(WidgetTester tester) body) {
  testWidgets(name, (tester) async {
    try {
      await body(tester);
    } finally {
      await _drain(tester);
    }
  });
}

/// Mount one surface on a 1600x1000 window with the REAL provider graph
/// pointed at [stub].
Future<ProviderContainer> _mount(
  WidgetTester tester,
  _KitStub stub,
  Widget child,
) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final uri = Uri.parse(stub.baseUrl);
  final container = ProviderContainer(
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
      kanbanSidecarDioProvider.overrideWithValue(
        Dio(BaseOptions(baseUrl: stub.baseUrl)),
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
  fail('kit e2e: timed out waiting for $reason');
}

bool _present(String key) => find.byKey(ValueKey(key)).evaluate().isNotEmpty;

String _textOf(WidgetTester tester, String key) {
  final finder = find.byKey(ValueKey(key));
  if (finder.evaluate().isEmpty) return '';
  final widget = tester.widget(finder);
  return widget is Text ? (widget.data ?? '') : '';
}

/// The [Semantics] the kit wraps around [keyed] (the shared chip puts it
/// INSIDE the keyed widget, the tools category nav puts it OUTSIDE), so both
/// layouts are read the same way.
///
/// The kit publishes the active chip/category through Semantics rather than
/// through a colour comparison, so this is the only honest way to read "which
/// one is active" without re-implementing the palette.
/// Read one Semantics FLAG off the control keyed by [keyed].
///
/// Both kit layouts are covered: the shared chip/filter widgets put their
/// `Semantics` INSIDE the keyed widget, while the tools category nav and the
/// automations toggle put the keyed control inside a `Semantics`. So the
/// search runs nearest-descendants first, then the ancestor chain, and takes
/// the first node that actually carries the flag (InkWell contributes its own
/// flagless Semantics, which must not shadow the control's).
bool? _semanticsFlag(
  WidgetTester tester,
  Finder keyed,
  bool? Function(SemanticsProperties properties) read,
) {
  if (keyed.evaluate().isEmpty) return null;
  for (final finder in [
    find.descendant(of: keyed, matching: find.byType(Semantics)),
    find.ancestor(of: keyed, matching: find.byType(Semantics)),
  ]) {
    for (final element in finder.evaluate()) {
      final value = read((element.widget as Semantics).properties);
      if (value != null) return value;
    }
  }
  return null;
}

/// The kit publishes the active chip/category through Semantics rather than
/// through a colour comparison, so this is the only honest way to read "which
/// one is active" without re-implementing the palette.
bool? _semanticsSelected(WidgetTester tester, Finder keyed) =>
    _semanticsFlag(tester, keyed, (properties) => properties.selected);

/// `toggled` for a control whose state is its position (the automations
/// enable/disable switch).
bool? _semanticsToggled(WidgetTester tester, Finder keyed) =>
    _semanticsFlag(tester, keyed, (properties) => properties.toggled);

/// The ids of the controls that currently report themselves as active.
List<String> _activeOf(
  WidgetTester tester,
  List<String> ids,
  String keyPrefix,
) => [
  for (final id in ids)
    if (_semanticsSelected(tester, find.byKey(ValueKey('$keyPrefix$id'))) ==
        true)
      id,
];

/// The kit's one-active-at-a-time rule, asserted for a surface's chips or (for
/// tools) its category nav.
void _assertSingleActive(
  WidgetTester tester, {
  required String surface,
  required List<String> ids,
  required String keyPrefix,
  required String expected,
}) {
  final active = _activeOf(tester, ids, keyPrefix);
  expect(
    active,
    [expected],
    reason:
        'kit grammar ($surface): exactly ONE filter may be active, and it '
        'must be "$expected"; got $active',
  );
}

/// The search field the shared strip renders (a `TextField` keyed
/// `surface-filter-search`), read back through its own controller.
String _searchText(WidgetTester tester) {
  final finder = find.byKey(const ValueKey('surface-filter-search'));
  if (finder.evaluate().isEmpty) return '<no search field>';
  final field = tester.widget<TextField>(finder);
  return field.controller?.text ?? '';
}

Future<void> _typeSearch(WidgetTester tester, String text) async {
  await tester.enterText(
    find.byKey(const ValueKey('surface-filter-search')),
    text,
  );
  await tester.pump();
}

Future<void> _tap(WidgetTester tester, String key) async {
  await tester.tap(find.byKey(ValueKey(key)));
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
  'retry_count': 1,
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
  'run_count': 2,
  'is_running': false,
  'timing': {'kind': 'daily', 'time': '09:00:00'},
  'target': {'kind': 'session', 'session_id': 'sess-1'},
  'config': {
    'id': id,
    'agent_config': {'prompt': 'do the thing'},
  },
};

/// The one stub for the file, started in `setUp` on the REAL event loop (an
/// `HttpServer` created inside a fake-async test body never completes its
/// bind, so every e2e suite in this tier starts its stub in setUp).
late _KitStub _stub;

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  setUp(() async {
    _stub = await _KitStub.start();
    _stub.queueJobs = [
      _queueJob('job-pending', 'pending'),
      _queueJob('job-failed', 'failed'),
      _queueJob('job-dead', 'dead'),
    ];
    _stub.schedulerJobs = [
      _schedulerJob('rule-1', 'nightly triage'),
      _schedulerJob('rule-2', 'weekly digest'),
    ];
  });

  tearDown(() async {
    await _stub.dispose();
  });

  kitTest(
    'TestKitEyebrowAndSingleActiveFilter: queue, automations and tools all '
    'render `RAIL › X` and exactly one active filter',
    (tester) async {
      // ----- queue -----
      await _mount(tester, _stub, const QueueTab());
      await _settle(
        tester,
        () => _present('queue-row-job-pending'),
        reason: 'the queue rows',
      );
      expect(
        _textOf(tester, 'surface-topbar-eyebrow'),
        'RAIL › QUEUE',
        reason: 'the eyebrow is the kit\'s, uppercased from the section name',
      );
      expect(_textOf(tester, 'surface-topbar-title'), 'job queue');
      expect(
        _present('surface-filter'),
        isTrue,
        reason: 'the shared filter strip is the kit\'s, not a hand-rolled row',
      );
      _assertSingleActive(
        tester,
        surface: 'queue',
        ids: kQueueChips,
        keyPrefix: 'surface-chip-',
        expected: 'all',
      );
      await _tap(tester, 'surface-chip-failed');
      _assertSingleActive(
        tester,
        surface: 'queue',
        ids: kQueueChips,
        keyPrefix: 'surface-chip-',
        expected: 'failed',
      );
      // The chip actually filtered: the pending row is gone, the failed one
      // stayed. (A single-active check alone would pass on a dead chip.)
      expect(_present('queue-row-job-failed'), isTrue);
      expect(_present('queue-row-job-pending'), isFalse);

      // ----- automations -----
      await _mount(tester, _stub, const AutomationsTab());
      await _settle(
        tester,
        () => _present('automation-rule-1'),
        reason: 'the automation rows',
      );
      expect(
        _textOf(tester, 'surface-topbar-eyebrow'),
        'RAIL › AUTOMATIONS',
        reason: 'a full eyebrow is used verbatim, uppercased — same shape',
      );
      expect(_textOf(tester, 'surface-topbar-title'), 'automations');
      expect(_present('surface-filter'), isTrue);
      _assertSingleActive(
        tester,
        surface: 'automations',
        ids: kAutomationChips,
        keyPrefix: 'surface-chip-',
        expected: 'all',
      );
      await _tap(tester, 'surface-chip-paused');
      _assertSingleActive(
        tester,
        surface: 'automations',
        ids: kAutomationChips,
        keyPrefix: 'surface-chip-',
        expected: 'paused',
      );
      expect(
        _present('automation-rule-1'),
        isFalse,
        reason: 'both fixture rules are enabled, so `paused` filters them out',
      );

      // ----- tools -----
      await _mount(tester, _stub, const ToolsHub());
      await _settle(
        tester,
        () => _present('tool-row-memory'),
        reason: 'the tools rows',
      );
      expect(
        _textOf(tester, 'surface-topbar-eyebrow'),
        'RAIL › TOOLS',
        reason: 'the third kit surface uses the same eyebrow grammar',
      );
      expect(_textOf(tester, 'surface-topbar-title'), 'tools');
      expect(
        _present('surface-filter'),
        isTrue,
        reason: 'tools still uses the kit strip (its chips are simply empty)',
      );
      expect(
        _activeOf(tester, kToolCategories, 'surface-chip-'),
        isEmpty,
        reason: 'tools renders no chips — its one-of-N control is the nav',
      );
      _assertSingleActive(
        tester,
        surface: 'tools',
        ids: kToolCategories,
        keyPrefix: 'tools-category-',
        expected: 'all',
      );
      await _tap(tester, 'tools-category-lookup');
      _assertSingleActive(
        tester,
        surface: 'tools',
        ids: kToolCategories,
        keyPrefix: 'tools-category-',
        expected: 'lookup',
      );
      expect(
        _present('tool-row-memory'),
        isTrue,
        reason: 'memory is a `lookup` tool, so the narrowed list keeps it',
      );
      expect(
        _present('tool-row-reflection'),
        isFalse,
        reason:
            'the category pick really narrows the rows: reflection is an '
            '`authoring` tool, so `lookup` hides it',
      );
    },
  );

  kitTest(
    'TestKitEmptyStateEscapeClearsChipAndSearch: every surface re-opens from '
    'one escape that resets BOTH the filter and the search text',
    (tester) async {
      /// The shared escape: an empty state with a live `surface-empty-escape`.
      Future<void> expectEscape(String surface) async {
        await _settle(
          tester,
          () => _present('surface-empty'),
          reason: '$surface empty state',
        );
        expect(
          _textOf(tester, 'surface-empty-message'),
          isNotEmpty,
          reason: '$surface: the empty state is a sentence, not a blank box',
        );
        expect(
          _present('surface-empty-escape'),
          isTrue,
          reason: '$surface: a filtered-empty surface must offer the escape',
        );
      }

      // ----- queue: chip + search together -----
      await _mount(tester, _stub, const QueueTab());
      await _settle(
        tester,
        () => _present('queue-row-job-pending'),
        reason: 'the queue rows',
      );
      await _tap(tester, 'surface-chip-dead');
      await _typeSearch(tester, 'no-such-job');
      await expectEscape('queue');
      await _tap(tester, 'surface-empty-escape');
      expect(
        _searchText(tester),
        '',
        reason: 'the queue escape must clear the search text too',
      );
      _assertSingleActive(
        tester,
        surface: 'queue',
        ids: kQueueChips,
        keyPrefix: 'surface-chip-',
        expected: 'all',
      );
      expect(
        _present('queue-row-job-pending'),
        isTrue,
        reason: 'the escape brings the rows back — it is not a dead label',
      );

      // ----- automations: same escape, same two resets -----
      await _mount(tester, _stub, const AutomationsTab());
      await _settle(
        tester,
        () => _present('automation-rule-1'),
        reason: 'the automation rows',
      );
      await _tap(tester, 'surface-chip-paused');
      await _typeSearch(tester, 'no-such-rule');
      await expectEscape('automations');
      await _tap(tester, 'surface-empty-escape');
      expect(
        _searchText(tester),
        '',
        reason: 'the automations escape must clear the search text too',
      );
      _assertSingleActive(
        tester,
        surface: 'automations',
        ids: kAutomationChips,
        keyPrefix: 'surface-chip-',
        expected: 'all',
      );
      expect(_present('automation-rule-1'), isTrue);

      // ----- tools: the escape clears the category AND the search -----
      await _mount(tester, _stub, const ToolsHub());
      await _settle(
        tester,
        () => _present('tool-row-memory'),
        reason: 'the tools rows',
      );
      await _tap(tester, 'tools-category-observe');
      await _typeSearch(tester, 'no-such-tool');
      await expectEscape('tools');
      await _tap(tester, 'surface-empty-escape');
      expect(
        _searchText(tester),
        '',
        reason: 'the tools escape must clear the search text too',
      );
      _assertSingleActive(
        tester,
        surface: 'tools',
        ids: kToolCategories,
        keyPrefix: 'tools-category-',
        expected: 'all',
      );
      expect(_present('tool-row-memory'), isTrue);
    },
  );

  kitTest(
    'TestKitDotAndWord: every state is a dot PLUS its word — never colour '
    'alone — on all three surfaces',
    (tester) async {
      // ----- queue: dot + word per row -----
      await _mount(tester, _stub, const QueueTab());
      await _settle(
        tester,
        () => _present('queue-row-job-pending'),
        reason: 'the queue rows',
      );
      const queueWords = {
        'job-pending': 'pending',
        'job-failed': 'failed',
        'job-dead': 'dead letter',
      };
      for (final entry in queueWords.entries) {
        expect(
          _present('queue-row-dot-${entry.key}'),
          isTrue,
          reason:
              'queue row ${entry.key}: the dot is the kit\'s SurfaceStateDot',
        );
        expect(
          _textOf(tester, 'queue-row-state-${entry.key}'),
          entry.value,
          reason:
              'queue row ${entry.key}: the WORD beside the dot carries the '
              'state (`dead` reads `dead letter`)',
        );
      }

      // ----- tools: dot + availability word per row -----
      await _mount(tester, _stub, const ToolsHub());
      // Wait for the availability PROBE, not just the rows: the words come
      // from three daemon signals that land after the static directory paints.
      await _settle(
        tester,
        () => _textOf(tester, 'tool-row-state-users') == 'off',
        reason: 'the tools availability probe',
      );
      // CONTRACT DELTA 2026-12-30 (fix/v-caps): this stub serves no
      // /api/v1/capabilities (404 -> local fallback probes), and `memory` has
      // no local probe, so its honest word is `unknown`. It used to read
      // `ready`, which was the invented state the fix removed.
      const toolWords = {
        'memory': 'unknown',
        'calendar': 'needs config',
        'users': 'off',
      };
      for (final entry in toolWords.entries) {
        expect(
          _present('tool-row-dot-${entry.key}'),
          isTrue,
          reason: 'tool row ${entry.key}: dot present',
        );
        expect(
          _textOf(tester, 'tool-row-state-${entry.key}'),
          entry.value,
          reason:
              'tool row ${entry.key}: the availability word is rendered, so '
              'the tone is never the only signal',
        );
      }
      // No row may exist without its word (a dot-only row is the exact bug
      // principle 4 forbids).
      for (final entry in kToolEntries) {
        expect(
          _textOf(tester, 'tool-row-state-${entry.id}'),
          isNotEmpty,
          reason: 'every rendered tool row must carry a state word',
        );
      }

      // ----- automations: word-only rows, the documented divergence -----
      // The automations row has NO SurfaceStateDot: its state channel is the
      // enable/disable TOGGLE (position + Semantics.toggled) plus the
      // outcome/next-run words. That is still "never colour alone", but it is
      // NOT the kit's dot+word anatomy — recorded in the report as a
      // cross-surface divergence rather than asserted as sameness.
      await _mount(tester, _stub, const AutomationsTab());
      await _settle(
        tester,
        () => _present('automation-rule-1'),
        reason: 'the automation rows',
      );
      for (final id in const ['rule-1', 'rule-2']) {
        final outcome = _textOf(tester, 'automation-$id-outcome');
        expect(
          const ['ok', 'failed', 'running', 'never'],
          contains(outcome),
          reason: 'automation $id: the last-outcome column spells its state',
        );
        expect(
          _textOf(tester, 'automation-$id-next'),
          isNotEmpty,
          reason: 'automation $id: the next-run column spells its state too',
        );
        final toggle = find.byKey(ValueKey('automation-$id-toggle'));
        expect(
          toggle,
          findsOneWidget,
          reason: 'automation $id: the toggle is the state control',
        );
        final toggled = _semanticsToggled(
          tester,
          find.byKey(ValueKey('automation-$id-toggle')),
        );
        expect(
          toggled,
          isNotNull,
          reason:
              'automation $id: the toggle must publish its state to assistive '
              'tech — its position alone is a visual signal',
        );
        expect(
          find.byKey(ValueKey('automation-$id-dot')),
          findsNothing,
          reason:
              'automations carries no SurfaceStateDot — recorded divergence '
              'from the kit row anatomy, not silently tolerated',
        );
      }
    },
  );
}
