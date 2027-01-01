// Per-surface e2e coverage: CHAT + the HOME/SHELL chrome.
//
// One group per surface row (see the leaf brief):
//   rail      — every GuiSection entry is present, clickable, and selecting it
//               renders its own surface (no blank pane, no error banner).
//   chat      — the composer sends the typed text, the transcript renders a
//               turn, a rejected send and an HTTP 5xx both say WHY (never
//               silence), and the slash autocomplete opens and filters.
//   home      — the session column lists and switches panes, the context
//               drawer renders on every tab, the tools hub opens and returns,
//               the command palette opens and closes, the topbar status is
//               real.
//   honesty   — no generic error copy on the happy path; a failed call names
//               itself instead of leaving a blank pane.
//
// Everything here drives the REAL app: buildRouter + the real provider graph
// with the only DI seam the app itself has (sdkClientProvider /
// websocketProvider re-pointed at the StubDaemon base URL). Section bodies,
// the shell, the drawer, the composer and the chat notifier are production
// code; only the daemon is scripted.
//
// No pumpAndSettle anywhere and no bare sleeps: waits are either (a) a bounded
// poll of provider state inside runAsync (the real socket I/O lands on the
// real event loop — the gui_flows_test.dart discipline) or (b) a pump loop
// that advances the fake clock in fixed steps until the widget appears.
//
// The shared harness (stub_daemon.dart / pump_app.dart) is untouched: the one
// scripted response the stub cannot serve is provided here by _UpstreamProxy,
// a loopback forwarder that answers a few routes itself (a 500 submit, a
// dispatch-trace body, an empty thread list, an empty template list) and
// relays everything else to the StubDaemon.
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/gui_section.dart'
    show GuiSection, kSectionHints, kSectionLabels, kSectionRoutes;
import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart'
    show kContextDrawerSlotKey;
import 'package:meept_ui/features/home/widgets/context_drawer.dart'
    show ContextTab, contextTabBodyKey, contextTabKey;
import 'package:meept_ui/features/home/widgets/drawer_branches_tab.dart'
    show branchPlanTagKey, branchRowKey;
import 'package:meept_ui/features/home/widgets/gui_rail.dart'
    show kRailContainerKey;
import 'package:meept_ui/models/api_models.dart' show Plan, Session;
import 'package:meept_ui/providers/chat_provider.dart' show chatProvider;
import 'package:meept_ui/providers/providers.dart'
    show
        activeSessionProvider,
        connectionStateProvider,
        drawerActivePlanProvider,
        sdkClientProvider,
        sessionProvider,
        ttsProvider,
        websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';
import 'package:meept_ui/theme/colors.dart' show CyberpunkColors;
import 'package:meept_ui/widgets/error_banner.dart' show ErrorBanner;

import '../mocks/fake_tts_notifier.dart';
import 'stub_daemon.dart';

// ---------------------------------------------------------------------------
// one scripted response the StubDaemon has no route for
// ---------------------------------------------------------------------------

/// One route answer for [_UpstreamProxy].
class _Rule {
  const _Rule(this.method, this.path, this.status, this.body);

  final String method;
  final RegExp path;
  final int status;

  /// JSON-encodable body (encoded by the proxy).
  final Object body;
}

/// Loopback HTTP forwarder in front of the [StubDaemon].
///
/// Why: the shared stub is frozen for this work, and three surfaces need wire
/// answers it does not carry (a 5xx submit, a dispatch-trace body, and the
/// thread/template lists whose absence puts "threads unavailable" /
/// "custom commands unavailable" on the CHAT HAPPY PATH). Matching requests
/// get this proxy's own answer; everything else streams through to the stub,
/// so the client still talks to real HTTP with real bodies.
class _UpstreamProxy {
  _UpstreamProxy._(this._upstreamPort, this._rules);

  final int _upstreamPort;
  final List<_Rule> _rules;
  final List<String> seen = [];

  /// `METHOD /path <body>` for every rule-matched request.
  ///
  /// [seen] deliberately records only the route (most assertions are about
  /// which endpoint was hit). Rule-matched requests are drained here anyway,
  /// so the body is free to keep: it lets a test prove what the client SENT
  /// as well as where it sent it - e.g. the scope a scoped search carried.
  final List<String> bodies = [];
  HttpServer? _server;

  static Future<_UpstreamProxy> start({
    required int upstreamPort,
    List<_Rule> rules = const [],
  }) async {
    final proxy = _UpstreamProxy._(upstreamPort, [...rules]);
    proxy._server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    proxy._server!.listen(proxy._handle);
    return proxy;
  }

  int get port => _server?.port ?? 0;

  void addRule(_Rule rule) => _rules.add(rule);

  Future<void> dispose() async {
    await _server?.close(force: true);
    _server = null;
  }

  Future<void> _handle(HttpRequest req) async {
    final key = '${req.method} ${req.uri.path}';
    seen.add(key);
    for (final rule in _rules) {
      if (rule.method == req.method && rule.path.hasMatch(req.uri.path)) {
        // Consume the request body FIRST: replying to a POST whose body has
        // not been read kills the keep-alive connection mid-write and the
        // client never sees the status. Decoding (rather than draining) also
        // records what the client sent, which is how a test proves a search
        // carried its scope.
        final raw = await utf8.decodeStream(req);
        bodies.add('$key $raw');
        req.response.statusCode = rule.status;
        req.response.headers.contentType = ContentType.json;
        req.response.write(jsonEncode(rule.body));
        await req.response.close();
        return;
      }
    }
    // Relay: body in, body out. Only the content headers are copied — a
    // forwarded content-length/transfer-encoding would fight the reply.
    final client = HttpClient();
    try {
      final upstream = await client.openUrl(
        req.method,
        Uri.parse('http://127.0.0.1:$_upstreamPort${req.uri.toString()}'),
      );
      final contentType = req.headers.contentType;
      if (contentType != null) upstream.headers.contentType = contentType;
      await upstream.addStream(req);
      final res = await upstream.close();
      req.response.statusCode = res.statusCode;
      if (res.headers.contentType != null) {
        req.response.headers.contentType = res.headers.contentType;
      }
      await req.response.addStream(res);
    } finally {
      client.close(force: true);
      await req.response.close().catchError((_) {});
    }
  }
}

// ---------------------------------------------------------------------------
// pump + wait helpers
// ---------------------------------------------------------------------------

const Size _desktop = Size(1440, 900);

Session _session(String id, String title) => Session(
  id: id,
  title: title,
  createdAt: DateTime.utc(2026, 12, 19, 10),
  lastActivity: DateTime.utc(2026, 12, 19, 11),
);

/// Visible text of every [Text] in the tree, including rich text and
/// SelectableText content (the error banner uses SelectableText).
List<String> _visibleTexts(WidgetTester tester) {
  final out = <String>[];
  for (final t in tester.widgetList<Text>(find.byType(Text))) {
    final data = t.data ?? (t.textSpan?.toPlainText() ?? '');
    if (data.trim().isNotEmpty) out.add(data);
  }
  for (final s in tester.widgetList<SelectableText>(
    find.byType(SelectableText),
  )) {
    final data = s.data ?? '';
    if (data.trim().isNotEmpty) out.add(data);
  }
  return out;
}

/// True when any visible text contains [needle] (case-insensitive).
bool _showsText(WidgetTester tester, String needle) {
  final lower = needle.toLowerCase();
  return _visibleTexts(tester).any((t) => t.toLowerCase().contains(lower));
}

/// Bounded wait on provider state. Pumps in fixed steps: the app schedules
/// its own work behind zero-duration timers (the WS connect loop, the notifier
/// constructor's first fetch), and under the test binding a bare real-time
/// wait inside runAsync never lets those fire — a pump is what starts them.
Future<void> _awaitState(
  WidgetTester tester,
  bool Function() condition, {
  required String reason,
  Duration timeout = const Duration(seconds: 10),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    await tester.pump(const Duration(milliseconds: 50));
    if (condition()) {
      await tester.pump();
      return;
    }
    // One real-event-loop window so a response already on the wire lands.
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 10)),
    );
  }
  await tester.pump();
  expect(condition(), isTrue, reason: reason);
}

/// Let outstanding real I/O finish and fire leftover one-shot timers, so the
/// binding's pending-timer check sees a quiet zone. Cleanup only — never an
/// assertion and never a race-dodge: every value asserted before this point
/// was already waited on.
///
/// The long pump matters: dart:io parks a returned keep-alive connection
/// behind an idle timer, and a response that landed while the test was
/// pumping puts that timer in the fake zone, where only advancing the clock
/// retires it.
Future<void> _settle(WidgetTester tester) async {
  // A frame can start work (a post-frame fetch, a ticker), so alternate: give
  // the real event loop a window for whatever is on the wire, then render it.
  for (var i = 0; i < 3; i++) {
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 150)),
    );
    await tester.pump();
  }
  // Close the transports the way the app does when it tears down: a closed
  // HttpClient destroys its pooled connections, which is what retires the
  // 15s keep-alive idle timers dart:io parks behind returned connections
  // (they are created in the fake zone whenever a response completes inside a
  // pump, so no amount of clock advancing is guaranteed to outrun them).
  final container = _activeContainer;
  _activeContainer = null;
  if (container != null) {
    container.read(sdkClientProvider).dispose();
    container.read(websocketProvider).disconnect();
  }
  await tester.pump();
  await tester.pump(const Duration(seconds: 20));
  await tester.pump();
}

/// Pump in fixed steps (advancing the fake clock, so one-shot timers fire)
/// until [finder] matches, then render the matched frame.
Future<void> _pumpUntilFound(
  WidgetTester tester,
  Finder finder, {
  required String reason,
  Duration timeout = const Duration(seconds: 10),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    await tester.pump(const Duration(milliseconds: 100));
    if (finder.evaluate().isNotEmpty) {
      await tester.pump();
      return;
    }
    // Give real socket I/O a window on the real event loop, then pump the
    // frame its completion scheduled.
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 10)),
    );
  }
  expect(finder, findsWidgets, reason: reason);
}

/// Pump in fixed steps until [condition] holds; for state that resolves through
/// real HTTP but only shows up on a later frame.
Future<void> _pumpUntil(
  WidgetTester tester,
  bool Function() condition, {
  required String reason,
  Duration timeout = const Duration(seconds: 10),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    await tester.pump(const Duration(milliseconds: 100));
    if (condition()) return;
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 10)),
    );
  }
  expect(condition(), isTrue, reason: reason);
}

class _Pumped {
  const _Pumped(this.container, this.router);
  final ProviderContainer container;
  final GoRouter router;
}

/// Pump the REAL shell + router at [location]. [httpPort] lets a test route
/// HTTP through [_UpstreamProxy] while the WebSocket stays on the stub.
Future<_Pumped> _pumpShell(
  WidgetTester tester, {
  required StubDaemon daemon,
  int? httpPort,
  String location = '/',
  Size size = _desktop,
  Session? session,
  List<Override> extraOverrides = const [],
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final uri = Uri.parse(daemon.baseUrl);
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith(
        (ref) => SdkApiClient(
          host: uri.host,
          port: httpPort ?? uri.port,
          apiKey: '',
          scheme: 'http',
        ),
      ),
      websocketProvider.overrideWith(
        (ref) => WebSocketService(
          host: uri.host,
          port: uri.port,
          apiKey: '',
          scheme: 'ws',
        ),
      ),
      ttsProvider.overrideWith((ref) => FakeTtsNotifier()),
      if (session != null) activeSessionProvider.overrideWith((ref) => session),
      ...extraOverrides,
    ],
  );
  addTearDown(container.dispose);
  _activeContainer = container;
  final router = buildRouter(initialLocation: location);
  addTearDown(router.dispose);

  await tester.runAsync(() async {
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: MaterialApp.router(routerConfig: router),
      ),
    );
    await Future<void>.delayed(const Duration(milliseconds: 50));
  });
  await tester.pump();
  return _Pumped(container, router);
}

/// The container the current test pumped. [_settle] closes its transports so
/// dart:io timers cannot outlive the test body.
ProviderContainer? _activeContainer;

/// The centre pane of the shell (everything the section fills).
Finder get _centrePane => find.byKey(const ValueKey('gui-centre-pane'));

/// Non-empty text widgets inside the centre pane — the "not blank" measure.
int _paneTextCount(WidgetTester tester) => tester
    .widgetList<Text>(
      find.descendant(of: _centrePane, matching: find.byType(Text)),
    )
    .where((t) => (t.data ?? t.textSpan?.toPlainText() ?? '').trim().isNotEmpty)
    .length;

/// Tap a drawer pill, scrolling the pill strip to it first: the four pills
/// overflow a 340px drawer, so the last one can be clipped and untappable.
Future<void> _tapDrawerTab(WidgetTester tester, ContextTab tab) async {
  final pill = find.byKey(contextTabKey(tab));
  await tester.ensureVisible(pill);
  await tester.pump();
  await tester.tap(pill);
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
  });

  tearDown(() async {
    await daemon.dispose();
  });

  /// The stub daemon plus the routes it does not carry, so a healthy daemon
  /// looks healthy end to end: thread list, prompt templates and the task
  /// list. Without these the CHAT HAPPY PATH prints "threads unavailable" /
  /// "custom commands unavailable" and the tasks section never leaves its
  /// loading note — neither is a client bug, both are gap responses.
  Future<_UpstreamProxy> fedProxy(
    WidgetTester tester, {
    List<_Rule> extra = const [],
  }) async {
    // Bind inside runAsync: an HttpServer created in the fake zone parks its
    // 2-minute idle-timeout Timer there, where teardown reports it as pending.
    final proxy = await tester.runAsync(
      () => _UpstreamProxy.start(
        upstreamPort: daemon.port,
        rules: [
          _Rule('GET', RegExp(r'^/api/v1/sessions/[^/]+/threads$'), 200, {
            'threads': <Object>[],
            'count': 0,
          }),
          _Rule('GET', RegExp(r'^/api/v1/templates$'), 200, <Object>[]),
          _Rule('GET', RegExp(r'^/api/v1/tasks$'), 200, {
            'tasks': <Object>[],
            'count': 0,
          }),
          ...extra,
        ],
      ),
    );
    addTearDown(proxy!.dispose);
    return proxy;
  }

  // Every string that means "the client gave up and said nothing useful".
  // A surface may only show these when its OWN assertion says so.
  const genericErrorCopy = <String>[
    'failed to load',
    'daemon is busy',
    'something went wrong',
  ];

  // -------------------------------------------------------------------
  // rail: one row per GuiSection
  // -------------------------------------------------------------------
  group('rail: every section entry renders its surface', () {
    // The marker each section paints for itself, and the string a user reads
    // to know which section they landed on. Both are content, not chrome.
    Future<void> assertSectionSurface(
      WidgetTester tester,
      GuiSection section,
    ) async {
      final label = kSectionLabels[section]!;
      // The breadcrumb is `section / session`; with no active session it is
      // the bare label.
      final crumb = find.descendant(
        of: find.byKey(const ValueKey('topbar-breadcrumb')),
        matching: find.text(label),
      );
      expect(
        crumb,
        findsOneWidget,
        reason: 'topbar breadcrumb must read "$label" on ${section.name}',
      );
      // The footer hint is the section's own keybind line (kSectionHints).
      // The key sits ON the Text, so read it directly rather than looking for
      // a Text descendant of itself.
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('footer-hint'))).data,
        kSectionHints[section],
        reason: 'footer hint must be ${section.name}\'s own line',
      );
      // A section-specific widget the user would recognise as "this surface".
      final marker = switch (section) {
        GuiSection.chat => find.text('tap to create one'),
        GuiSection.plans => find.byKey(const ValueKey('plans-topbar')),
        GuiSection.tasks => find.byKey(const ValueKey('tasks-filter')),
        GuiSection.agents => find.text('activity'),
        GuiSection.overwatch => find.text('no projects on board'),
        GuiSection.queue => find.text('job queue'),
        GuiSection.automations => find.text('RAIL › AUTOMATIONS'),
      };
      // Waited, not just sampled: several sections fire their own daemon read
      // on mount and paint a loading note first.
      await _pumpUntilFound(
        tester,
        marker,
        reason: '${section.name} did not render its own surface',
      );
      // No blank pane: the pane paints real content.
      expect(
        _paneTextCount(tester),
        greaterThanOrEqualTo(2),
        reason:
            '${section.name} centre pane must paint content, not an empty '
            'box (texts=${_visibleTexts(tester)})',
      );
      expect(
        tester.getSize(_centrePane).width,
        greaterThan(200),
        reason: '${section.name} centre pane has no usable width',
      );
      // No error banner anywhere: an unfed surface may show its own empty /
      // loading copy, but the red failure banner means a call died.
      expect(
        find.byType(ErrorBanner),
        findsNothing,
        reason:
            '${section.name} rendered the chat error banner — '
            'texts=${_visibleTexts(tester)}',
      );
    }

    testWidgets('TestRailEverySectionEntryRendersItsSurface: each rail entry '
        'is clickable and shows its own surface, highlighted', (tester) async {
      final proxy = await fedProxy(tester);
      final pumped = await _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
      );

      for (final section in GuiSection.values) {
        final entry = find.byKey(ValueKey('rail-${section.name}'));
        expect(
          entry,
          findsOneWidget,
          reason: 'GUI-C1: the rail carries a ${section.name} entry',
        );
        expect(
          find.byKey(const ValueKey('rail-tools')),
          findsOneWidget,
          reason: 'sanity: the rail is mounted',
        );

        await tester.tap(entry);
        // Let the section body's own daemon reads land (each one fires from
        // initState/post-frame).
        await _pumpUntil(
          tester,
          () => pumped.router.state.uri.path == kSectionRoutes[section],
          reason:
              'tapping rail-${section.name} must route to '
              '${kSectionRoutes[section]} (was ${pumped.router.state.uri})',
        );
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 250)),
        );
        await tester.pump();

        expect(
          pumped.router.state.uri.path,
          kSectionRoutes[section],
          reason: 'GUI-C1: rail pick routes to the frozen path',
        );
        await assertSectionSurface(tester, section);

        // The picked entry is the highlighted one: the rail draws the active
        // label in the primary accent and the rest muted. That colour IS the
        // "you are here" signal a user reads, so assert it directly.
        final palette = CyberpunkColors.active;
        for (final other in GuiSection.values) {
          final label = tester.widget<Text>(
            find.descendant(
              of: find.byKey(ValueKey('rail-${other.name}')),
              matching: find.byType(Text),
            ),
          );
          expect(
            label.style?.color,
            other == section ? palette.primary : palette.textMuted,
            reason: other == section
                ? 'the picked entry (${section.name}) must be highlighted'
                : '${other.name} must not look selected while '
                      '${section.name} is',
          );
        }
      }
      await _settle(tester);
    });

    testWidgets('TestRailToolsAndSettingsEntriesExistAndAreInert-Safe: tools '
        'opens the hub, settings is present (no blank rail)', (tester) async {
      final proxy = await fedProxy(tester);
      await _pumpShell(tester, daemon: daemon, httpPort: proxy.port);
      expect(find.byKey(kRailContainerKey), findsOneWidget);
      expect(find.byKey(const ValueKey('rail-tools')), findsOneWidget);
      expect(find.byKey(const ValueKey('rail-settings')), findsOneWidget);
      // The rail renders every section label, so no entry is icon-only at
      // desktop height (a name the user cannot read is a dead entry).
      for (final section in GuiSection.values) {
        expect(
          find.descendant(
            of: find.byKey(ValueKey('rail-${section.name}')),
            matching: find.text(kSectionLabels[section]!),
          ),
          findsOneWidget,
          reason: 'rail entry ${section.name} must carry its label',
        );
      }
      await _settle(tester);
    });
  });

  // -------------------------------------------------------------------
  // chat: composer, send, failure honesty, slash autocomplete
  // -------------------------------------------------------------------
  group('chat: composer and send', () {
    Future<_Pumped> pumpChat(
      WidgetTester tester, {
      required int httpPort,
      String sessionId = 'e2e-session',
      String title = 'alpha session',
    }) async {
      daemon.enqueueSessionMessages(sessionId, const [
        {
          'id': 1,
          'role': 'user',
          'content': 'hello from history',
          'timestamp': '2026-10-01T00:00:01Z',
        },
      ]);
      return _pumpShell(
        tester,
        daemon: daemon,
        httpPort: httpPort,
        session: _session(sessionId, title),
      );
    }

    /// The composer's own text field (inside the keyed composer container).
    Finder composerField() => find.descendant(
      of: find.byKey(const ValueKey('composer')),
      matching: find.byType(TextField),
    );

    /// Wait until the chat notifier holds the scripted history AND has finished
    /// loading — the send control ignores taps while `isLoading`, so a send
    /// fired mid-load is a no-op rather than a submit.
    Future<void> awaitHistory(WidgetTester tester, _Pumped p, String id) =>
        _awaitState(tester, () {
          final st = p.container.read(chatProvider(id));
          return st.messages.isNotEmpty && !st.isLoading;
        }, reason: 'chat history never finished loading from the stub');

    /// Wait for the WebSocket, which the send path requires.
    Future<void> awaitSocket(WidgetTester tester, _Pumped p) => _awaitState(
      tester,
      () => p.container.read(websocketProvider).isConnected,
      reason: 'the chat WebSocket never connected to the stub',
    );

    testWidgets('TestComposerRendersAndAcceptsTyping: the entry box shows its '
        'hint, takes text, and the send control is the enabled accent', (
      tester,
    ) async {
      final proxy = await fedProxy(tester);
      final p = await pumpChat(tester, httpPort: proxy.port);
      await awaitHistory(tester, p, 'e2e-session');

      expect(
        composerField(),
        findsOneWidget,
        reason: 'the chat composer must be mounted on the chat section',
      );
      expect(
        _showsText(tester, 'enter send...'),
        isTrue,
        reason: 'the empty composer advertises its send key',
      );

      await tester.enterText(composerField(), 'draft in the composer');
      await tester.pump();
      expect(
        tester.widget<TextField>(composerField()).controller!.text,
        'draft in the composer',
        reason: 'the composer must accept what the user types',
      );
      expect(
        find.byKey(const ValueKey('composer-send')),
        findsOneWidget,
        reason: 'the send control must be reachable',
      );
      await _settle(tester);
    });

    testWidgets('TestSendPostsTypedTextAndRendersReply: tapping send submits '
        'the typed text for the active session and the turn renders', (
      tester,
    ) async {
      const turnId = 'turn-surface-send-01';
      daemon.enqueueChatTurn(
        turnId: turnId,
        sessionId: 'e2e-session',
        events: const [
          StubSseEvent('agent_progress', {
            'handler_case': 'direct_reply',
            'status': 'completed',
            'reply': 'sent reply from stub',
            'duration_ms': 4,
          }),
        ],
      );
      final proxy = await fedProxy(tester);
      final p = await pumpChat(tester, httpPort: proxy.port);
      await awaitHistory(tester, p, 'e2e-session');
      await awaitSocket(tester, p);

      await tester.enterText(composerField(), 'hello stub');
      await tester.pump();
      await tester.tap(find.byKey(const ValueKey('composer-send')));

      // The reply arrives on the WS relay after the ack — wait for the
      // transcript, then read the request the daemon actually received.
      await _awaitState(
        tester,
        () => p.container
            .read(chatProvider('e2e-session'))
            .messages
            .any((m) => m.content == 'sent reply from stub'),
        reason: 'the terminal reply never landed in the transcript',
      );
      await tester.pump();

      final body = daemon.submittedBodies.last;
      expect(
        body['message'],
        'hello stub',
        reason: 'send must post exactly what the user typed',
      );
      expect(
        body['conversation_id'],
        'e2e-session',
        reason: 'send must address the active session',
      );
      expect(daemon.submitCount, greaterThanOrEqualTo(1));

      final texts = _visibleTexts(tester);
      expect(
        texts,
        contains('hello stub'),
        reason: 'the user turn must render; texts=$texts',
      );
      expect(
        texts,
        contains('sent reply from stub'),
        reason: 'the reply must render; texts=$texts',
      );
      // A sent draft is cleared — leaving it invites a duplicate send.
      expect(
        tester.widget<TextField>(composerField()).controller!.text,
        isEmpty,
        reason: 'the composer must clear after a successful send',
      );
      expect(find.byType(ErrorBanner), findsNothing);
      await _settle(tester);
    });

    testWidgets('TestSendRejectedShowsTheDaemonNote: a rejected submit names '
        'the reason in a banner instead of failing silently', (tester) async {
      // No scripted turn queued: the stub answers accepted=false with a note,
      // which is the daemon's real validation shape.
      final proxy = await fedProxy(tester);
      final p = await pumpChat(tester, httpPort: proxy.port);
      await awaitHistory(tester, p, 'e2e-session');
      await awaitSocket(tester, p);

      await tester.enterText(composerField(), 'please reject me');
      await tester.pump();
      await tester.tap(find.byKey(const ValueKey('composer-send')));
      await _awaitState(
        tester,
        () => p.container.read(chatProvider('e2e-session')).error != null,
        reason: 'a rejected send must set an error, not vanish',
      );
      await tester.pump();

      expect(
        find.byType(ErrorBanner),
        findsOneWidget,
        reason: 'a rejected send must surface a banner',
      );
      final banner = tester
          .widgetList<SelectableText>(
            find.descendant(
              of: find.byType(ErrorBanner),
              matching: find.byType(SelectableText),
            ),
          )
          .map((s) => s.data ?? '')
          .join(' ');
      expect(
        banner,
        contains('no scripted turn queued'),
        reason:
            'the banner must carry the daemon note, not a generic phrase '
            '(was "$banner")',
      );
      // And the user's text is still on screen — the turn is not lost.
      expect(_visibleTexts(tester), contains('please reject me'));
      await _settle(tester);
    });

    testWidgets('TestSendHttp5xxNamesTheFailedCall: a 500 on submit renders '
        'the method+path+status in the banner (no blank pane, no silence)', (
      tester,
    ) async {
      final proxy = await fedProxy(
        tester,
        extra: [
          _Rule('POST', RegExp(r'^/api/v1/chat/submit$'), 500, {
            'error': 'stub submit exploded',
          }),
        ],
      );

      final p = await pumpChat(tester, httpPort: proxy.port);
      await awaitHistory(tester, p, 'e2e-session');
      await awaitSocket(tester, p);

      await tester.enterText(composerField(), 'this will 500');
      await tester.pump();
      await tester.tap(find.byKey(const ValueKey('composer-send')));
      await _awaitState(
        tester,
        () => p.container.read(chatProvider('e2e-session')).error != null,
        reason: 'a 5xx submit must set an error state',
      );
      await tester.pump();

      expect(proxy.seen, contains('POST /api/v1/chat/submit'));
      expect(
        find.byType(ErrorBanner),
        findsOneWidget,
        reason: 'a 5xx submit must surface a banner, not an empty pane',
      );
      final banner = tester
          .widgetList<SelectableText>(
            find.descendant(
              of: find.byType(ErrorBanner),
              matching: find.byType(SelectableText),
            ),
          )
          .map((s) => s.data ?? '')
          .join(' ');
      // The client surfaces the daemon's own reason plus the status: the
      // operator reads what broke, not a generic "failed".
      expect(
        banner,
        contains('stub submit exploded'),
        reason: 'the banner must carry the server\'s reason (was "$banner")',
      );
      expect(
        banner,
        contains('HTTP 500'),
        reason: 'the banner must carry the status (was "$banner")',
      );
      // The transcript is still there underneath — the banner is additive.
      expect(_visibleTexts(tester), contains('hello from history'));
      await _settle(tester);
    });

    testWidgets('TestSlashAutocompleteOpensAndFilters: "/" lists the commands '
        'and a prefix narrows them', (tester) async {
      final proxy = await fedProxy(tester);
      final p = await pumpChat(tester, httpPort: proxy.port);
      await awaitHistory(tester, p, 'e2e-session');

      await tester.enterText(composerField(), '/');
      await tester.pump();
      final all = _visibleTexts(tester);
      expect(
        all,
        contains('/help'),
        reason: 'the slash popup must list commands; texts=$all',
      );
      expect(
        all,
        contains('/model'),
        reason: 'the popup shows the first window of commands; texts=$all',
      );

      await tester.enterText(composerField(), '/he');
      await tester.pump();
      final narrowed = _visibleTexts(tester);
      expect(
        narrowed,
        contains('/help'),
        reason: 'the matching command stays; texts=$narrowed',
      );
      expect(
        narrowed,
        isNot(contains('/model')),
        reason: 'a prefix must filter the list; texts=$narrowed',
      );
      expect(
        narrowed,
        isNot(contains('/new')),
        reason: 'a prefix must filter the list; texts=$narrowed',
      );

      // Clearing the slash closes the popup (no orphan overlay over chat).
      await tester.enterText(composerField(), 'plain words');
      await tester.pump();
      expect(
        _visibleTexts(tester),
        isNot(contains('/help')),
        reason: 'typing plain text must dismiss the slash popup',
      );
      await _settle(tester);
    });

    testWidgets('TestMessageListRendersSeededTurn: history from the daemon '
        'renders as conversation, not a placeholder', (tester) async {
      daemon.enqueueSessionMessages('e2e-session', const [
        {
          'id': 11,
          'role': 'user',
          'content': 'what did the daemon say',
          'timestamp': '2026-10-01T00:00:01Z',
        },
        {
          'id': 12,
          'role': 'assistant',
          'content': 'the daemon said this',
          'timestamp': '2026-10-01T00:00:02Z',
        },
      ]);
      final proxy = await fedProxy(tester);
      final p = await _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
        session: _session('e2e-session', 'alpha session'),
      );
      await _awaitState(
        tester,
        () => p.container
            .read(chatProvider('e2e-session'))
            .messages
            .any((m) => m.content == 'the daemon said this'),
        reason: 'seeded transcript never loaded',
      );
      await tester.pump();

      final texts = _visibleTexts(tester);
      expect(texts, contains('what did the daemon say'));
      expect(texts, contains('the daemon said this'));
      expect(
        texts,
        isNot(contains('no messages yet')),
        reason: 'a loaded transcript must not show the empty-state copy',
      );
      expect(
        find.byKey(const ValueKey('conversation-column')),
        findsOneWidget,
        reason: 'the reading column is the rendered transcript surface',
      );
      await _settle(tester);
    });
  });

  // -------------------------------------------------------------------
  // home shell: session column
  // -------------------------------------------------------------------
  group('home shell: session column', () {
    testWidgets('TestSessionColumnListsSessionsAndSwitchesPane: rows render '
        'and picking one re-points the chat pane at that session', (
      tester,
    ) async {
      daemon.enqueueSessionList([
        {
          'id': 'e2e-session',
          'name': 'alpha session',
          'conversation_id': 'e2e-session',
          'created_at': '2026-10-01T00:00:00Z',
          'last_activity': '2026-10-01T00:05:00Z',
          'archived': false,
        },
        {
          'id': 'session-b',
          'name': 'beta session',
          'conversation_id': 'session-b',
          'created_at': '2026-10-01T00:01:00Z',
          'last_activity': '2026-10-01T00:06:00Z',
          'archived': false,
        },
      ]);
      daemon.enqueueSessionMessages('e2e-session', const [
        {
          'id': 1,
          'role': 'user',
          'content': 'a-only line',
          'timestamp': '2026-10-01T00:00:01Z',
        },
      ]);
      daemon.enqueueSessionMessages('session-b', const [
        {
          'id': 2,
          'role': 'user',
          'content': 'b-only line',
          'timestamp': '2026-10-01T00:01:01Z',
        },
      ]);

      final proxy = await fedProxy(tester);
      final p = await _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
        session: _session('e2e-session', 'alpha session'),
      );
      await _awaitState(
        tester,
        () => p.container
            .read(chatProvider('e2e-session'))
            .messages
            .any((m) => m.content == 'a-only line'),
        reason: 'session A history never loaded',
      );

      // The column is fed the same way the shell feeds it on connect.
      await tester.runAsync(
        () => p.container.read(sessionProvider.notifier).loadSessions(),
      );
      await _pumpUntilFound(
        tester,
        find.byKey(const ValueKey('session-row-session-b')),
        reason: 'the session column must list the daemon\'s sessions',
      );

      expect(
        _visibleTexts(tester),
        contains('alpha session'),
        reason: 'the column renders session names, not ids',
      );
      expect(_visibleTexts(tester), contains('beta session'));
      expect(
        find.byKey(const ValueKey('session-row-e2e-session')),
        findsOneWidget,
      );

      await tester.tap(find.byKey(const ValueKey('session-row-session-b')));
      await tester.pump();
      await _awaitState(
        tester,
        () => p.container
            .read(chatProvider('session-b'))
            .messages
            .any((m) => m.content == 'b-only line'),
        reason: 'picking beta must load beta\'s transcript into the pane',
      );
      await tester.pump();

      final texts = _visibleTexts(tester);
      expect(
        p.container.read(activeSessionProvider)?.id,
        'session-b',
        reason: 'the pick must become the active session',
      );
      expect(
        texts,
        contains('b-only line'),
        reason: 'the pane must show the picked session\'s turn; texts=$texts',
      );
      expect(
        texts,
        isNot(contains('a-only line')),
        reason: 'the previous session\'s transcript must not linger',
      );
      expect(
        texts,
        contains('beta session'),
        reason: 'the chat header/breadcrumb must follow the pick',
      );
      await _settle(tester);
    });

    testWidgets('TestSessionColumnSearchIsScoped: the column search button '
        'opens the search panel already scoped to sessions', (tester) async {
      daemon.enqueueSessionList([
        {
          'id': 'e2e-session',
          'name': 'alpha session',
          'conversation_id': 'e2e-session',
          'created_at': '2026-10-01T00:00:00Z',
          'last_activity': '2026-10-01T00:05:00Z',
          'archived': false,
        },
      ]);
      final proxy = await fedProxy(
        tester,
        extra: [
          // The column search posts to the semantic endpoint; answer it so the
          // request is rule-matched (and therefore body-recorded) instead of
          // being relayed into a 404.
          _Rule(
            'POST',
            RegExp(r'^/api/v1/search/semantic$'),
            200,
            const <String, dynamic>{},
          ),
        ],
      );
      final p = await _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
        session: _session('e2e-session', 'alpha session'),
      );
      await tester.runAsync(
        () => p.container.read(sessionProvider.notifier).loadSessions(),
      );
      await _pumpUntilFound(
        tester,
        find.byKey(const ValueKey('session-row-e2e-session')),
        reason: 'the column must list the session before searching it',
      );

      await tester.tap(find.byKey(const ValueKey('session-search')));
      await _pumpUntilFound(
        tester,
        find.byKey(const ValueKey('session-search-field')),
        reason:
            'owner correction 2026-12-29: the column search button opens the '
            'inline search box, it does not navigate away',
      );

      expect(
        p.router.state.uri.path,
        isNot('/tools/search'),
        reason:
            'the column search narrows the column in place; the /tools/search '
            'hand-off was dropped with the inline search',
      );

      // The hand-off is gone but the SCOPE is not: the sessions lane asks the
      // daemon for a session-scoped semantic search, never an unscoped one.
      await tester.enterText(
        find.byKey(const ValueKey('session-search-field')),
        'alpha',
      );
      await tester.pump();
      await _awaitState(
        tester,
        () => proxy.bodies.any((b) => b.contains('/api/v1/search/semantic')),
        reason: 'typing in the column search must issue a semantic search',
      );
      final semantic = proxy.bodies.firstWhere(
        (b) => b.contains('/api/v1/search/semantic'),
      );
      expect(
        semantic,
        contains('"scope":"sessions"'),
        reason: 'the column search is scoped to sessions, not all surfaces',
      );
      await _settle(tester);
    });
  });

  // -------------------------------------------------------------------
  // home shell: context drawer
  // -------------------------------------------------------------------
  group('home shell: context drawer', () {
    /// Scripted dispatch-trace body: the trace tab's own wire shape
    /// (`{entries: [...]}` from GET /sessions/{id}/dispatch-trace).
    const traceBody = {
      'entries': [
        {
          'input_summary': 'open the plan for the rail audit',
          'intent_type': 'chat_message',
          'classifier_method': 'rule',
          'confidence': 0.91,
          'handler_case': 'direct_reply',
          'task_id': 'task-77',
          'turn_id': 'turn-77',
        },
      ],
    };

    Future<_Pumped> pumpDrawerChat(WidgetTester tester) async {
      daemon.enqueueSessionMessages('e2e-session', const [
        {
          'id': 1,
          'role': 'user',
          'content': 'hello from history',
          'timestamp': '2026-10-01T00:00:01Z',
        },
      ]);
      final proxy = await fedProxy(
        tester,
        extra: [
          _Rule(
            'GET',
            RegExp(r'^/api/v1/sessions/[^/]+/dispatch-trace$'),
            200,
            traceBody,
          ),
        ],
      );
      return _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
        session: _session('e2e-session', 'alpha session'),
      );
    }

    testWidgets('TestDrawerRendersEveryTab: session, plans, trace and changes '
        'each paint their own body', (tester) async {
      final p = await pumpDrawerChat(tester);
      await _awaitState(
        tester,
        () => p.container.read(chatProvider('e2e-session')).messages.isNotEmpty,
        reason: 'chat history never loaded',
      );

      expect(
        find.byKey(kContextDrawerSlotKey),
        findsOneWidget,
        reason: 'the drawer slot must be mounted on the chat section',
      );

      // Every pill is present and readable.
      for (final tab in ContextTab.values) {
        expect(
          find.byKey(contextTabKey(tab)),
          findsOneWidget,
          reason: 'drawer must offer the ${tab.name} tab',
        );
        expect(
          _visibleTexts(tester),
          contains(tab.name),
          reason: 'the ${tab.name} pill must read its own name',
        );
      }

      // session tab: the active session's own overview.
      await _tapDrawerTab(tester, ContextTab.session);
      expect(find.byKey(contextTabBodyKey(ContextTab.session)), findsOneWidget);
      expect(
        find.byKey(const ValueKey('drawer-session-overview')),
        findsOneWidget,
        reason: 'the session tab renders the session overview',
      );
      expect(
        _visibleTexts(tester),
        contains('e2e-session'),
        reason: 'the overview names the active session id',
      );

      // plans tab: an honest empty state (no plan is selected).
      await _tapDrawerTab(tester, ContextTab.plans);
      expect(find.byKey(contextTabBodyKey(ContextTab.plans)), findsOneWidget);
      expect(
        _visibleTexts(tester),
        contains('no active plan'),
        reason: 'the plans tab must say what it is showing (or not)',
      );

      // branches tab: also plan-scoped, so with no plan it says so rather
      // than listing some other project's branches.
      await _tapDrawerTab(tester, ContextTab.branches);
      expect(
        find.byKey(contextTabBodyKey(ContextTab.branches)),
        findsOneWidget,
        reason: 'the branches pill must open the branches body',
      );
      expect(
        find.byKey(const ValueKey('drawer-branches-no-plan')),
        findsOneWidget,
        reason: 'branches are plan-scoped: with no plan the tab states it',
      );
      expect(find.byKey(contextTabBodyKey(ContextTab.plans)), findsNothing);

      // trace tab: the scripted routing evidence renders as rows.
      await _tapDrawerTab(tester, ContextTab.trace);
      await _pumpUntilFound(
        tester,
        find.byKey(const ValueKey('drawer-trace-body')),
        reason:
            'the trace tab must render the dispatch evidence it fetched '
            '(its own 1s one-shot fetch timer, then real HTTP)',
      );
      final traceTexts = _visibleTexts(tester);
      expect(
        traceTexts,
        contains('open the plan for the rail audit'),
        reason: 'the trace row must show the recorded input; texts=$traceTexts',
      );
      expect(
        traceTexts.any((t) => t.contains('intent: chat_message')),
        isTrue,
        reason: 'the trace row must show the classified intent',
      );

      // changes tab: the feed-backed body with its count chip.
      await _tapDrawerTab(tester, ContextTab.changes);
      await _pumpUntil(
        tester,
        () => find
            .byKey(const ValueKey('drawer-changes-body'))
            .evaluate()
            .isNotEmpty,
        reason: 'the changes tab must render its card body',
      );
      expect(
        find.byKey(const ValueKey('drawer-changes-count')),
        findsOneWidget,
        reason: 'the changes tab counts what it shows',
      );
      // Exactly one body at a time: a stale tab body left mounted would put
      // two different panes in the same column.
      expect(find.byKey(contextTabBodyKey(ContextTab.trace)), findsNothing);
      expect(find.byType(ErrorBanner), findsNothing);
      await _settle(tester);
    });

    testWidgets('TestDrawerBranchesTab: the plan project\'s branches render '
        'over real HTTP and the plan\'s branch is tagged THIS PLAN', (
      tester,
    ) async {
      final proxy = await fedProxy(
        tester,
        extra: [
          _Rule('GET', RegExp(r'^/api/v1/projects/proj-e2e/branches$'), 200, {
            'branches': [
              {'name': 'main', 'is_current': false, 'is_head': false},
              {'name': 'feat/x-branches', 'is_current': true, 'is_head': false},
            ],
          }),
          _Rule('GET', RegExp(r'^/api/v1/sessions/sess-plan$'), 200, {
            'id': 'sess-plan',
            'detection_context': {'git_branch': 'main'},
          }),
        ],
      );
      // The plan record carries project_id and source_session — no branch:
      // the pane derives it from the session's recorded git identity.
      final plan = Plan(
        id: 'plan-e2e',
        title: 'Branches Tab E2E',
        projectID: 'proj-e2e',
        state: 'executing',
        sourceSession: 'sess-plan',
        createdAt: DateTime(2026, 12, 20),
        updatedAt: DateTime(2026, 12, 21),
      );
      await _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
        session: _session('e2e-session', 'alpha session'),
        extraOverrides: [drawerActivePlanProvider.overrideWith((ref) => plan)],
      );

      await _tapDrawerTab(tester, ContextTab.branches);
      await _pumpUntilFound(
        tester,
        find.byKey(branchRowKey('main')),
        reason: 'the branches tab must list the project branches it fetched',
      );

      expect(
        find.byKey(contextTabBodyKey(ContextTab.branches)),
        findsOneWidget,
      );
      expect(find.byKey(branchRowKey('feat/x-branches')), findsOneWidget);
      // The session's recorded branch is the plan's mark; the daemon's
      // checked-out branch is only "current". The mark rides a SECOND
      // fetch (GET /sessions/{source_session}) that resolves after the
      // project's branch list, so wait for it rather than sampling once.
      await _pumpUntilFound(
        tester,
        find.byKey(branchPlanTagKey('main')),
        reason: 'the plan branch mark must resolve from the source session',
      );
      expect(find.byKey(branchPlanTagKey('main')), findsOneWidget);
      expect(find.byKey(branchPlanTagKey('feat/x-branches')), findsNothing);
      expect(_visibleTexts(tester), contains('THIS PLAN'));
      expect(_visibleTexts(tester), contains('current'));
      expect(_visibleTexts(tester), contains('proj-e2e'));
      expect(find.byType(ErrorBanner), findsNothing);
      expect(proxy.seen, contains('GET /api/v1/projects/proj-e2e/branches'));
      await _settle(tester);
    });

    testWidgets('TestDrawerCollapsesAndReopens: the close chevron collapses it '
        'to zero width and the strip brings it back', (tester) async {
      await pumpDrawerChat(tester);

      expect(
        tester.getSize(find.byKey(kContextDrawerSlotKey)).width,
        greaterThan(0),
        reason: 'the drawer starts open',
      );
      await tester.tap(find.byKey(const ValueKey('drawer-close')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));

      expect(
        tester.getSize(find.byKey(kContextDrawerSlotKey)).width,
        0,
        reason: 'a collapsed drawer must leave no gap (GUI-C2)',
      );
      expect(
        find.byKey(const ValueKey('context-drawer-reopen')),
        findsOneWidget,
        reason: 'collapsing must leave a visible reopen affordance',
      );
      expect(find.byKey(contextTabKey(ContextTab.session)), findsNothing);

      await tester.tap(find.byKey(const ValueKey('context-drawer-reopen')));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));
      expect(
        find.byKey(contextTabKey(ContextTab.session)),
        findsOneWidget,
        reason: 'the reopen strip must restore the drawer in one click',
      );
      expect(
        tester.getSize(find.byKey(kContextDrawerSlotKey)).width,
        greaterThan(0),
      );
      await _settle(tester);
    });
  });

  // -------------------------------------------------------------------
  // home shell: tools hub, command palette, topbar status
  // -------------------------------------------------------------------
  group('home shell: tools, palette and status', () {
    testWidgets('TestRailToolsOpensHubAndBackReturns: the tools entry opens '
        'the hub, a row selects a tool, back returns to the section', (
      tester,
    ) async {
      final proxy = await fedProxy(tester);
      await _pumpShell(tester, daemon: daemon, httpPort: proxy.port);

      await tester.tap(find.byKey(const ValueKey('rail-tools')));
      await _pumpUntil(
        tester,
        () =>
            find.byKey(const ValueKey('tools-hub-back')).evaluate().isNotEmpty,
        reason: 'the rail tools entry must open the tools hub',
      );

      expect(
        _showsText(tester, 'search tools by name or purpose'),
        isTrue,
        reason: 'the hub exposes its search',
      );
      expect(
        find.byKey(const ValueKey('tool-row-memory')),
        findsOneWidget,
        reason: 'the hub lists the tool directory',
      );
      expect(find.byKey(const ValueKey('tool-row-search')), findsOneWidget);

      // Picking a row re-points the pane's title — the state change a user
      // notices.
      await tester.tap(find.byKey(const ValueKey('tool-row-search')));
      await tester.pump();
      final title = tester
          .widget<Text>(find.byKey(const ValueKey('tools-hub-title')))
          .data;
      expect(
        title,
        'search',
        reason: 'picking a tool must select it (title was "$title")',
      );

      await tester.tap(find.byKey(const ValueKey('tools-hub-back')));
      await _pumpUntil(
        tester,
        () => find.byKey(const ValueKey('tools-hub-back')).evaluate().isEmpty,
        reason: 'the hub back control must leave the hub',
      );
      expect(
        find.byKey(const ValueKey('composer')),
        findsNothing,
        reason:
            'no session active in this fixture, so chat shows its '
            'placeholder rather than a composer',
      );
      expect(
        _showsText(tester, 'tap to create one'),
        isTrue,
        reason: 'back must return to the chat section it came from',
      );
      await _settle(tester);
    });

    testWidgets('TestCommandPaletteOpensAndCloses: the topbar search opens '
        'the palette with section rows, and dismissing closes it', (
      tester,
    ) async {
      final proxy = await fedProxy(tester);
      await _pumpShell(tester, daemon: daemon, httpPort: proxy.port);

      // Scoped to the dialog: the rail behind it also prints section names,
      // so a bare find.text would prove nothing about the palette.
      final dialog = find.byType(AlertDialog);
      List<String> dialogRows() => tester
          .widgetList<Text>(
            find.descendant(of: dialog, matching: find.byType(Text)),
          )
          .map((t) => t.data ?? (t.textSpan?.toPlainText() ?? ''))
          .toList();

      expect(find.text('command palette'), findsNothing);
      await tester.tap(find.text('search sessions, plans, tasks…'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 200));

      expect(
        find.text('command palette'),
        findsOneWidget,
        reason: 'the topbar search affordance opens the command palette',
      );
      expect(dialogRows(), contains('sessions'));
      expect(
        dialogRows(),
        contains('overwatch'),
        reason: 'the palette lists the sections; rows=${dialogRows()}',
      );

      // Typing filters it (same list a user sees).
      await tester.enterText(
        find.descendant(of: dialog, matching: find.byType(TextField)),
        'plans',
      );
      await tester.pump();
      expect(dialogRows(), contains('plans'));
      expect(
        dialogRows(),
        isNot(contains('overwatch')),
        reason:
            'the palette filter must narrow the rows; '
            'rows=${dialogRows()}',
      );

      // Dismiss through the barrier — the way a user backs out.
      await tester.tapAt(const Offset(4, 4));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));
      expect(
        find.text('command palette'),
        findsNothing,
        reason: 'the palette must close on dismiss',
      );
      await _settle(tester);
    });

    testWidgets('TestTopbarStatusTracksConnection: the connection chip reads '
        'disconnected then connected as the state flips', (tester) async {
      final proxy = await fedProxy(tester);
      final p = await _pumpShell(tester, daemon: daemon, httpPort: proxy.port);

      expect(
        _visibleTexts(tester),
        contains('disconnected'),
        reason: 'a client with no live socket must say so',
      );
      expect(_visibleTexts(tester), isNot(contains('connected')));

      p.container.read(connectionStateProvider.notifier).state = true;
      await tester.pump();

      expect(
        _visibleTexts(tester),
        contains('connected'),
        reason: 'the chip must track the real connection state',
      );
      expect(
        _visibleTexts(tester),
        isNot(contains('disconnected')),
        reason: 'the stale chip must not survive the flip',
      );
      await _settle(tester);
      // The brand and breadcrumb are part of the same band.
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('gui-brand-cell')),
          matching: find.text('meept'),
        ),
        findsOneWidget,
      );
    });
  });

  // -------------------------------------------------------------------
  // error honesty
  // -------------------------------------------------------------------
  group('error honesty', () {
    testWidgets('TestChatHappyPathHasNoGenericErrorCopy: a fed chat surface '
        'shows conversation, never "unavailable" / "failed to load"', (
      tester,
    ) async {
      daemon.enqueueSessionMessages('e2e-session', const [
        {
          'id': 1,
          'role': 'user',
          'content': 'a fed turn',
          'timestamp': '2026-10-01T00:00:01Z',
        },
      ]);
      // The stub has no threads/templates routes; without these the chat
      // header says "threads unavailable" and the slash popup advertises
      // "custom commands unavailable" on a perfectly healthy daemon.
      final proxy = await fedProxy(tester);

      final p = await _pumpShell(
        tester,
        daemon: daemon,
        httpPort: proxy.port,
        session: _session('e2e-session', 'alpha session'),
      );
      await _awaitState(
        tester,
        () => p.container.read(chatProvider('e2e-session')).messages.isNotEmpty,
        reason: 'chat history never loaded',
      );
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 300)),
      );
      await tester.pump();

      final texts = _visibleTexts(tester);
      expect(texts, contains('a fed turn'), reason: 'the happy path renders');
      for (final phrase in genericErrorCopy) {
        expect(
          texts.where((t) => t.toLowerCase().contains(phrase)),
          isEmpty,
          reason:
              'the healthy chat surface must not show "$phrase"; '
              'texts=$texts',
        );
      }
      expect(
        texts.any((t) => t.toLowerCase().contains('unavailable')),
        isFalse,
        reason:
            'no surface may claim "unavailable" when every call '
            'succeeded; texts=$texts',
      );
      expect(find.byType(ErrorBanner), findsNothing);

      // And the drawer's session/plans tabs are equally clean.
      await _tapDrawerTab(tester, ContextTab.session);
      await _tapDrawerTab(tester, ContextTab.plans);
      expect(find.byType(ErrorBanner), findsNothing);
      expect(
        _visibleTexts(tester)
            .any((t) => t.toLowerCase().contains('unavailable')),
        isFalse,
        reason: 'the drawer tabs must not show generic failure copy either',
      );
      await _settle(tester);
    });

    testWidgets('TestUnfedSectionStillPaints: a section the daemon cannot '
        'feed renders its own copy rather than an empty pane', (tester) async {
      // /api/v1/tasks is not served: the section must still paint its tree
      // chrome and say what it is doing — a blank pane is the failure mode.
      await _pumpShell(tester, daemon: daemon, location: '/tasks');
      await tester.pump(const Duration(milliseconds: 300));

      expect(find.byKey(const ValueKey('tasks-filter')), findsOneWidget);
      expect(
        _paneTextCount(tester),
        greaterThanOrEqualTo(2),
        reason:
            'the tasks pane paints content even with no task route; '
            'texts=${_visibleTexts(tester)}',
      );
      expect(_visibleTexts(tester).any((t) => t.trim().isNotEmpty), isTrue);
      await _settle(tester);
    });
  });
}
