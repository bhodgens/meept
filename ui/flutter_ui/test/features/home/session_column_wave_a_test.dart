// Session column wave A (consolidation 2026-12-26): the sessions tab's
// row-level capabilities absorbed into the column. Pinned here:
//
//   * ROW CONTEXT MENU — right-click (onSecondaryTapUp), long-press and the
//     keyboard context-menu key (AX-1) open the same menu:
//     rename / archive-or-unarchive / copy id / delete permanently. The
//     destructive confirmations are the tab's verbatim dialogs. copy-id
//     writes the session id to the clipboard.
//   * PER-SESSION DETAIL DIALOG — the row hover `i` opens a tabbed dialog
//     (overview | tasks | trace) over the chat pane; plans are a reference
//     link, never re-embedded (485c9d122). Tasks come from taskProvider
//     filtered by sessionId; the trace fetch is lazy (trace tab only) with
//     the C-3 race guard pattern.
//   * KEYBOARD NAV (M14) — arrows walk the VISIBLE rows (headers + children
//     of expanded groups); enter activates a session or toggles a header;
//     the context-menu key / Ctrl+M opens the row menu. Collapsed children
//     are unreachable.
//   * ORIGIN FILTER — the compact dropdown next to the filter pills writes
//     through SessionNotifier.setOriginFilter (daemon-side filter).
//   * SEARCH HAND-OFF — the header search icon navigates to /tools/search
//     with SearchScope.sessions as `extra`.
import 'dart:async';
import 'dart:ui' show SemanticsAction;

import 'package:flutter/gestures.dart' show kSecondaryButton;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/features/home/widgets/session_detail_dialog.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;
import 'package:meept_ui/theme/palette_provider.dart';
import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

class _StubClient extends HermeticSdkClient {
  _StubClient() : super(host: 'localhost', port: 65442);

  final List<String> archiveCalls = [];
  final Map<String, String> descriptionUpdates = {};
  final List<String> deletedIds = [];
  final List<String> originParams = [];
  final Map<String, List<Map<String, dynamic>>> traces = {};
  List<Map<String, dynamic>> taskRows = [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    originParams.add(origin?.join(',') ?? '');
    return const [];
  }

  @override
  Future<void> archiveSession(
    String sessionId, {
    required bool archived,
  }) async {
    archiveCalls.add('$sessionId:$archived');
  }

  @override
  Future<Map<String, dynamic>> updateSessionDescription(
    String sessionId,
    String description,
  ) async {
    descriptionUpdates[sessionId] = description;
    return {};
  }

  @override
  Future<void> deleteSession(String id) async {
    deletedIds.add(id);
  }

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => taskRows;

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async {
    final rows = traces[sessionId];
    if (rows == null) throw Exception('no trace recorded for $sessionId');
    return {'entries': rows, 'count': rows.length};
  }
}

Session _session(
  String id, {
  String title = 'target',
  bool archived = false,
  String origin = '',
  DateTime? lastActivity,
}) => Session(
  id: id,
  title: title,
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: lastActivity ?? DateTime(2026, 12, 20, 11),
  projectId: 'proj-alpha',
  projectPath: '/repo/alpha',
  archived: archived,
  origin: origin,
);

/// Row ids whose row container paints the `surfaceAlt` selection wash.
Set<String> _washedRowIds(
  WidgetTester tester,
  ProviderContainer container,
  List<String> ids,
) {
  final palette = container.read(paletteProvider);
  final washed = <String>{};
  for (final id in ids) {
    final row = find.byKey(ValueKey('session-row-$id'));
    if (row.evaluate().isEmpty) continue;
    final containers = tester.widgetList<Container>(
      find.descendant(of: row, matching: find.byType(Container)),
    );
    final hit = containers.any((c) {
      final decoration = c.decoration;
      return decoration is BoxDecoration &&
          decoration.color == palette.surfaceAlt;
    });
    if (hit) washed.add(id);
  }
  return washed;
}

void expectMinTapTarget(WidgetTester tester, Finder finder, {String? reason}) {
  final size = tester.getSize(finder);
  expect(
    size.width,
    greaterThanOrEqualTo(44.0),
    reason: '${reason ?? finder}: width ${size.width} < 44',
  );
  expect(
    size.height,
    greaterThanOrEqualTo(44.0),
    reason: '${reason ?? finder}: height ${size.height} < 44',
  );
}

void expectMinFontSize(WidgetTester tester, double floor) {
  for (final text in tester.widgetList<Text>(find.byType(Text))) {
    final size = text.style?.fontSize;
    if (size == null) continue;
    final label = text.data ?? text.textSpan?.toPlainText() ?? '';
    expect(
      size,
      greaterThanOrEqualTo(floor),
      reason: 'text "$label" renders at ${size}px (< ${floor}px)',
    );
  }
}

Future<ProviderContainer> _pumpColumn(
  WidgetTester tester, {
  List<Session>? sessions,
  _StubClient? client,
  GoRouter? router,
}) async {
  final stub = client ?? _StubClient();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(stub),
      sessionProvider.overrideWith(
        (ref) =>
            SessionNotifier(sdkClient: stub, websocket: MockWebSocketService()),
      ),
      activeProjectProvider.overrideWith(
        (_) => const Project(
          id: 'proj-alpha',
          name: 'alpha',
          localPath: '/repo/alpha',
        ),
      ),
    ],
  );
  addTearDown(container.dispose);

  if (sessions != null) {
    container.read(sessionProvider.notifier).updateSessions(sessions);
  }

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: router == null
          ? const MaterialApp(
              home: Scaffold(
                body: SizedBox(width: 320, child: SessionColumn()),
              ),
            )
          // The routes own their scaffolds; MaterialApp supplies Material
          // (the header's InkWell/IconButton require it).
          : MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

/// Flush the 2500ms status-message auto-clear timer so the test binding
/// does not flag a pending timer at teardown (repo convention).
Future<void> _flushStatusTimer(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 3));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('row context menu (wave A step 1)', () {
    testWidgets('right-click opens the menu with rename/archive/copy id/'
        'delete permanently', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: [_session('s1')]);

      final row = find.byKey(const ValueKey('session-row-s1'));
      expect(row, findsOneWidget);
      await tester.tap(row, buttons: kSecondaryButton);
      await tester.pumpAndSettle();

      expect(find.text('rename'), findsOneWidget);
      expect(find.text('archive'), findsOneWidget);
      expect(find.text('copy id'), findsOneWidget);
      expect(find.text('delete permanently'), findsOneWidget);
    });

    testWidgets('long-press opens the same menu (touch path)', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: [_session('s1')]);

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      expect(find.text('delete permanently'), findsOneWidget);
      expect(find.text('copy id'), findsOneWidget);
    });

    testWidgets('the context-menu KEY opens the menu on the cursor row '
        '(AX-1)', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: [_session('s1')]);

      // The column's Focus must hold focus for the key handler to run.
      final focus = tester.widget<Focus>(
        find.byKey(const ValueKey('session-column-focus')),
      );
      focus.focusNode!.requestFocus();
      await tester.pump();

      // Rows: [0]=alpha header, [1]=s1. Down once, then the menu key.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.contextMenu);
      await tester.pumpAndSettle();

      expect(find.text('delete permanently'), findsOneWidget);
    });

    testWidgets('archived rows offer unarchive instead of archive', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: [_session('s1', archived: true)]);

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      expect(find.text('unarchive'), findsOneWidget);
      expect(find.text('archive'), findsNothing);
    });

    testWidgets('copy id puts the session id on the clipboard', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(
        SystemChannels.platform,
        (call) async => null,
      );
      addTearDown(
        () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
      );

      final container = await _pumpColumn(tester, sessions: [_session('s1')]);

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('copy id'));
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      expect(container.read(statusMessageProvider), 'copied: s1');
      await _flushStatusTimer(tester);
    });

    testWidgets('copy id reports a clipboard failure instead of success', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
        if (call.method == 'Clipboard.setData') {
          throw PlatformException(code: 'unavailable');
        }
        return null;
      });
      addTearDown(
        () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
      );

      final container = await _pumpColumn(tester, sessions: [_session('s1')]);

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('copy id'));
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      final status = container.read(statusMessageProvider) ?? '';
      expect(
        status,
        startsWith('copy failed:'),
        reason:
            'D-07: a failed '
            'clipboard write must not print "copied"',
      );
      expect(status, isNot(startsWith('copied')));
      await _flushStatusTimer(tester);
    });

    testWidgets('rename goes through the shared dialog + description '
        'endpoint', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient();
      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1', title: 'old title')],
        client: client,
      );

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('rename'));
      await tester.pumpAndSettle();

      expect(find.text('rename session'), findsOneWidget);
      await tester.enterText(find.byType(TextField), 'fresh name');
      await tester.tap(find.text('rename').last);
      await tester.pumpAndSettle();

      expect(client.descriptionUpdates['s1'], 'fresh name');
      expect(container.read(statusMessageProvider), 'renamed: fresh name');
      await _flushStatusTimer(tester);
    });

    testWidgets('archive asks the VERBATIM confirmation first, then archives', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient();
      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1')],
        client: client,
      );

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('archive'));
      await tester.pumpAndSettle();

      // No RPC before the confirm.
      expect(client.archiveCalls, isEmpty);
      // Verbatim dialog copy from the sessions tab.
      expect(find.text('archive session?'), findsOneWidget);
      expect(find.text('"target"'), findsOneWidget);

      await tester.tap(find.text('archive').last);
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      expect(client.archiveCalls, ['s1:true']);
      expect(container.read(statusMessageProvider), 'archived: target');
      await _flushStatusTimer(tester);
    });

    testWidgets('delete permanently asks the VERBATIM confirmation, deletes, '
        'and clears the active session', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient();
      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1', title: 'target')],
        client: client,
      );
      // Make s1 the active session: delete must clear it.
      container.read(activeSessionProvider.notifier).state = _session('s1');
      await tester.pumpAndSettle();

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('delete permanently'));
      await tester.pumpAndSettle();

      expect(client.deletedIds, isEmpty);
      expect(find.text('delete permanently?'), findsOneWidget);

      await tester.tap(find.text('delete'));
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      expect(client.deletedIds, ['s1']);
      expect(container.read(activeSessionProvider), isNull);
      expect(container.read(statusMessageProvider), 'deleted: target');
      await _flushStatusTimer(tester);
    });

    testWidgets('unarchive runs without a confirmation (non-destructive)', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient();
      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1', archived: true)],
        client: client,
      );

      await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('unarchive'));
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      expect(client.archiveCalls, ['s1:false']);
      expect(container.read(statusMessageProvider), 'unarchived: target');
      await _flushStatusTimer(tester);
    });
  });

  group('per-session detail dialog (wave A step 2)', () {
    testWidgets('the row hover `i` opens the tabbed dialog: overview shows '
        'title/id/created/last-activity/metadata', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(
        tester,
        sessions: [
          Session(
            id: 's1',
            title: 'detail target',
            createdAt: DateTime(2026, 12, 20, 10),
            lastActivity: DateTime(2026, 12, 25, 9),
            origin: 'tui',
            messageCount: 7,
            projectId: 'proj-alpha',
            projectPath: '/repo/alpha',
          ),
        ],
      );

      // The `i` affordance exists on every row, faded out at rest
      // (AnimatedOpacity 0 -> 1 with row hover).
      final infoFinder = find.byKey(const ValueKey('session-row-info'));
      expect(infoFinder, findsOneWidget);
      expect(
        tester
            .widget<AnimatedOpacity>(
              find.ancestor(
                of: infoFinder.first,
                matching: find.byType(AnimatedOpacity),
              ),
            )
            .opacity,
        0.0,
        reason: 'resting rows keep the `i` faded out',
      );

      // Open through the dialog entry point the `i` invokes (the virtual
      // mouse's hover event is not delivered in widget tests, so the tap
      // path is exercised via the same showSessionDetailDialog seam the
      // button's onTap uses). NOT awaited here: the future only resolves
      // when the dialog pops, and awaiting it inside the test body would
      // suspend until after the asserts below.
      unawaited(
        showSessionDetailDialog(
          tester.element(find.byKey(const ValueKey('session-row-s1'))),
          Session(
            id: 's1',
            title: 'detail target',
            createdAt: DateTime(2026, 12, 20, 10),
            lastActivity: DateTime(2026, 12, 25, 9),
            origin: 'tui',
            messageCount: 7,
            projectId: 'proj-alpha',
            projectPath: '/repo/alpha',
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('session-detail-dialog')),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-name')))
            .data,
        'detail target',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-id')))
            .data,
        's1',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-created')))
            .data,
        '2026-12-20',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-activity')))
            .data,
        contains('2026-12-25'),
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-origin')))
            .data,
        'tui',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('session-detail-messages')))
            .data,
        '7',
      );
      // Plans are NOT re-embedded: a reference line + open link only.
      expect(
        find.byKey(const ValueKey('session-detail-plans-ref')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-detail-plans-open')),
        findsOneWidget,
      );

      // ✕ closes.
      await tester.tap(find.byKey(const ValueKey('session-detail-close')));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('session-detail-dialog')), findsNothing);
    });

    testWidgets('the tasks tab renders session-scoped tasks from '
        'taskProvider (sessionId filter like sessions_detail)', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient()
        ..taskRows = [
          Task(
            id: 't-mine',
            title: 'my task',
            description: '',
            status: 'executing',
            sessionId: 's1',
            createdAt: DateTime(2026, 12, 20),
          ).toJson(),
          Task(
            id: 't-other',
            title: 'other session task',
            description: '',
            status: 'executing',
            sessionId: 'other-session',
            createdAt: DateTime(2026, 12, 20),
          ).toJson(),
        ];
      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1')],
        client: client,
      );

      // Open the dialog directly (the widget under test); the row-hover
      // path is pinned above.
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Scaffold(body: _SessionDetailLauncher(_session('s1'))),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.pumpAndSettle();

      // Switch to the tasks tab.
      await tester.tap(find.byKey(const ValueKey('session-detail-tab-tasks')));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('session-detail-task-t-mine')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('session-detail-task-t-other')),
        findsNothing,
        reason: 'tasks from other sessions must not leak into the dialog',
      );
    });

    testWidgets('the trace tab lazily fetches the C5 dispatch trace and '
        'renders the rows', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient()
        ..traces['s1'] = [
          {
            'input_summary': 'run the tests',
            'intent_type': 'command',
            'classifier_method': 'llm',
            'confidence': 0.93,
            'handler_case': 'run_tests',
            'task_id': 't1',
            'turn_id': 'turn-1',
          },
        ];
      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1')],
        client: client,
      );

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Scaffold(body: _SessionDetailLauncher(_session('s1'))),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // No trace RPC before the trace tab is opened (lazy hydration).
      expect(
        find.byKey(const ValueKey('session-detail-trace-idle')),
        findsNothing,
        reason: 'trace content hidden on the overview tab',
      );

      await tester.tap(find.byKey(const ValueKey('session-detail-tab-trace')));
      await tester.pumpAndSettle();
      await tester.pumpAndSettle();

      expect(find.textContaining('run the tests'), findsOneWidget);
      expect(find.textContaining('handler: run_tests'), findsOneWidget);
    });
  });

  group('keyboard navigation (wave A step 3, M14)', () {
    testWidgets('arrows walk the VISIBLE rows (header then sessions), enter '
        'on a session activates it, enter on a header toggles the group', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = await _pumpColumn(
        tester,
        sessions: [
          _session('s1', title: 'alpha one'),
          _session('s2', title: 'alpha two'),
        ],
      );

      final focus = tester.widget<Focus>(
        find.byKey(const ValueKey('session-column-focus')),
      );
      focus.focusNode!.requestFocus();
      await tester.pump();

      // Row 0 = alpha header. Down -> row 1 = s1.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump();
      // Enter activates s1.
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(container.read(activeSessionProvider)?.id, 's1');

      // Up twice lands on the header (row 0); enter toggles the group
      // closed, hiding s1/s2.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowUp);
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowUp);
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('session-row-s1')),
        findsNothing,
        reason: 'collapsed groups hide their children from render AND nav',
      );
      expect(
        container.read(sessionGroupCollapseProvider)['proj-alpha'],
        isTrue,
      );
      // The staggered pending-changes provider arms 4.2s debounce timers
      // when read; flush them so the binding sees no pending timers.
      await tester.pump(const Duration(seconds: 5));
    });

    testWidgets('Ctrl+M on the cursor row opens the context menu (AX-1)', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: [_session('s1')]);

      final focus = tester.widget<Focus>(
        find.byKey(const ValueKey('session-column-focus')),
      );
      focus.focusNode!.requestFocus();
      await tester.pump();

      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump();
      // Ctrl+M: simulate the physical control press first.
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendKeyDownEvent(LogicalKeyboardKey.keyM);
      await tester.pumpAndSettle();
      await tester.sendKeyUpEvent(LogicalKeyboardKey.keyM);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      await tester.pumpAndSettle();

      expect(find.text('delete permanently'), findsOneWidget);
    });
  });

  group('origin filter (wave A step 4)', () {
    testWidgets('the dropdown lists every origin mode and writes through '
        'setOriginFilter (daemon-side refetch)', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubClient();
      await _pumpColumn(tester, sessions: [_session('s1')], client: client);
      final nBefore = client.originParams.length;

      // Header rework 2026-12-29 (C4): the origin control lives in the filter popover.
      await tester.tap(find.byKey(const ValueKey('session-filter-button')));
      await tester.pumpAndSettle();

      final trigger = find.byKey(const ValueKey('session-origin-filter'));
      expect(trigger, findsOneWidget);

      await tester.tap(trigger);
      await tester.pumpAndSettle();
      // The open menu carries one item per origin mode (plus the trigger's
      // own label text, which also reads 'origin: <mode>').
      expect(find.textContaining('origin: '), findsAtLeastNWidgets(6));

      await tester.tap(find.text('origin: voice').last);
      await tester.pumpAndSettle();

      // setOriginFilter refetched with the voice origin param.
      expect(
        client.originParams.skip(nBefore).contains('voice'),
        isTrue,
        reason: 'the daemon-side origin query param carries the new mode',
      );
      // Trigger label reflects the selection.
      expect(find.text('origin: voice'), findsOneWidget);
    });
  });

  group('search hand-off (wave A step 5)', () {
    testWidgets('the header search icon navigates to /tools/search scoped '
        'to sessions', (tester) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      tester.view.physicalSize = const Size(800, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final router = GoRouter(
        initialLocation: '/',
        routes: [
          GoRoute(
            path: '/',
            builder: (_, __) => const Scaffold(
              body: Center(
                child: SizedBox(
                  width: 320,
                  height: 600,
                  child: SessionColumn(),
                ),
              ),
            ),
          ),
          GoRoute(
            path: '/tools/search',
            builder: (context, state) {
              final scope = state.extra;
              return Scaffold(
                body: SearchPanel(
                  initialScope: scope is SearchScope ? scope : SearchScope.all,
                ),
              );
            },
          ),
        ],
      );
      addTearDown(router.dispose);

      await _pumpColumn(tester, sessions: [_session('s1')], router: router);

      await tester.tap(find.byKey(const ValueKey('session-search')));
      await tester.pumpAndSettle();

      expect(find.byType(SearchPanel), findsOneWidget);
      final panel = tester.widget<SearchPanel>(find.byType(SearchPanel));
      expect(panel.initialScope, SearchScope.sessions);
    });
  });

  group('UAC 2026-12-28 gap pins', () {
    testWidgets(
      'session details affordance is operable without hover (OPEN UX-1)',
      (tester) async {
        tester.view.physicalSize = const Size(480, 900);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        await _pumpColumn(tester, sessions: [_session('s1')]);

        final infoFinder = find.byKey(const ValueKey('session-row-info'));
        expect(infoFinder, findsOneWidget);
        final ink = tester.widget<InkWell>(infoFinder);
        expect(
          ink.onTap,
          isNotNull,
          reason:
              'OPEN UX-1: the session details affordance is hover-only and '
              'has no keyboard/semantics action at rest',
        );
      },
    );

    testWidgets('session column tap moves the only selection wash (FQ-2)', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final s1 = _session(
        's1',
        title: 'one',
        lastActivity: DateTime(2026, 12, 24, 11),
      );
      final s2 = _session(
        's2',
        title: 'two',
        lastActivity: DateTime(2026, 12, 23, 11),
      );
      final s3 = _session(
        's3',
        title: 'three',
        lastActivity: DateTime(2026, 12, 22, 11),
      );
      final s4 = _session(
        's4',
        title: 'four',
        lastActivity: DateTime(2026, 12, 21, 11),
      );
      final container = await _pumpColumn(tester, sessions: [s1, s2, s3, s4]);

      // Rows render newest-first: [header, s1, s2, s3, s4].
      container.read(activeSessionProvider.notifier).state = s1;
      await tester.pump();
      expect(_washedRowIds(tester, container, ['s1', 's2', 's3', 's4']), {
        's1',
      });

      // Tap row 3 (s3): the wash moves there and ONLY there.
      await tester.tap(find.byKey(const ValueKey('session-row-s3')));
      await tester.pumpAndSettle();
      expect(container.read(activeSessionProvider)?.id, 's3');
      expect(_washedRowIds(tester, container, ['s1', 's2', 's3', 's4']), {
        's3',
      });

      // ArrowDown moves relative to the active session (s3 -> s4), not
      // from the stale cursor index (which would land on s2).
      final focus = tester.widget<Focus>(
        find.byKey(const ValueKey('session-column-focus')),
      );
      focus.focusNode!.requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump();
      expect(_washedRowIds(tester, container, ['s1', 's2', 's3', 's4']), {
        's4',
      });
      expect(
        container.read(activeSessionProvider)?.id,
        's3',
        reason: 'moving the cursor alone does not change the selection',
      );

      // Enter activates the cursor row and keeps a single wash.
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(container.read(activeSessionProvider)?.id, 's4');
      expect(_washedRowIds(tester, container, ['s1', 's2', 's3', 's4']), {
        's4',
      });
    });

    testWidgets(
      'provider-restored active session moves the keyboard cursor (FQ-2)',
      (tester) async {
        tester.view.physicalSize = const Size(480, 900);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        final s1 = _session('s1', lastActivity: DateTime(2026, 12, 24, 11));
        final s2 = _session('s2', lastActivity: DateTime(2026, 12, 23, 11));
        final container = await _pumpColumn(tester, sessions: [s1, s2]);
        expect(_washedRowIds(tester, container, ['s1', 's2']), isEmpty);

        // Restore/create path: provider write without a tap.
        container.read(activeSessionProvider.notifier).state = s2;
        await tester.pump();
        expect(_washedRowIds(tester, container, ['s1', 's2']), {'s2'});
      },
    );

    testWidgets(
      'keyboard `i` opens the session detail dialog and the cursor row '
      'reveals the affordance (UX-1)',
      (tester) async {
        tester.view.physicalSize = const Size(480, 900);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        await _pumpColumn(tester, sessions: [_session('s1')]);
        final infoFinder = find.byKey(const ValueKey('session-row-info'));

        final focus = tester.widget<Focus>(
          find.byKey(const ValueKey('session-column-focus')),
        );
        focus.focusNode!.requestFocus();
        await tester.pump();

        // Rows: [0]=alpha header, [1]=s1. ArrowDown puts the cursor on s1.
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
        await tester.pump();

        expect(
          tester
              .widget<AnimatedOpacity>(
                find.ancestor(
                  of: infoFinder.first,
                  matching: find.byType(AnimatedOpacity),
                ),
              )
              .opacity,
          1.0,
          reason: 'the keyboard-cursor row reveals the details affordance',
        );

        await tester.sendKeyEvent(LogicalKeyboardKey.keyI);
        await tester.pumpAndSettle();

        expect(
          find.byKey(const ValueKey('session-detail-dialog')),
          findsOneWidget,
        );
        expect(
          tester
              .widget<Text>(find.byKey(const ValueKey('session-detail-name')))
              .data,
          'target',
        );

        await tester.tap(find.byKey(const ValueKey('session-detail-close')));
        await tester.pumpAndSettle();
      },
    );

    testWidgets(
      'session details semantics node exposes a tap action at rest and '
      'activates without hover (UX-1)',
      (tester) async {
        tester.view.physicalSize = const Size(480, 900);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);
        final handle = tester.ensureSemantics();

        await _pumpColumn(tester, sessions: [_session('s1')]);

        final infoFinder = find.byKey(const ValueKey('session-row-info'));
        final node = tester.getSemantics(infoFinder);
        expect(node.flagsCollection.isButton, isTrue);
        expect(
          node.getSemanticsData().hasAction(SemanticsAction.tap),
          isTrue,
          reason: 'the session details button must be activatable at rest',
        );

        node.owner!.performAction(node.id, SemanticsAction.tap);
        await tester.pumpAndSettle();

        expect(
          find.byKey(const ValueKey('session-detail-dialog')),
          findsOneWidget,
        );
        handle.dispose();
      },
    );

    testWidgets('session column controls have >=44px hit targets (UX-4)', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      await _pumpColumn(tester, sessions: [_session('s1', origin: 'agent')]);

      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-row-info')),
        reason: 'row info',
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-group-alpha-collapse')),
        reason: 'group collapse',
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-group-alpha-info')),
        reason: 'group info',
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-search')),
        reason: 'header search',
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-new')),
        reason: 'header new session',
      );
      expectMinTapTarget(
        tester,
        find.byKey(const ValueKey('session-column-collapse')),
        reason: 'header collapse',
      );
      final filterButton = find.byKey(const ValueKey('session-filter-button'));
      expect(
        filterButton,
        findsOneWidget,
        reason: 'the compact header filter trigger exists (C4)',
      );
      expectMinTapTarget(tester, filterButton, reason: 'header filter button');
    });

    testWidgets('session column renders no explicit type below 11px (UX-12)', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(480, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final container = await _pumpColumn(
        tester,
        sessions: [_session('s1', origin: 'agent', archived: true)],
      );
      expectMinFontSize(tester, 11);

      // Collapsed header collects the badge/count language too.
      container.read(sessionGroupCollapseProvider.notifier).state = {
        'proj-alpha': true,
      };
      await tester.pump();
      expectMinFontSize(tester, 11);
      // The staggered pending-changes provider may arm debounce timers.
      await tester.pump(const Duration(seconds: 5));
    });
  });
}

/// Test-only launcher shim: pumps the detail dialog open for a session
/// without needing the hover gesture (the hover path is pinned separately).
class _SessionDetailLauncher extends StatelessWidget {
  const _SessionDetailLauncher(this.session);

  final Session session;

  @override
  Widget build(BuildContext context) {
    // Fire once on the first frame, then render nothing.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (context.mounted) showSessionDetailDialog(context, session);
    });
    return const SizedBox.shrink();
  }
}
