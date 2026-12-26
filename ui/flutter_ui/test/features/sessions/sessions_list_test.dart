import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/dialogs/project_prompt_dialog.dart';
import 'package:meept_ui/features/sessions/sessions_list.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/services/session_notifier.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/services/sdk_client.dart';
import '../../mocks/mock_websocket_service.dart';

void main() {
  group('SessionsList widget', () {
    testWidgets('displays loading indicator when loading', (tester) async {
      final client = _SlowLoadSdkClient();

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(
                sdkClient: client,
                websocket: MockWebSocketService(),
              ),
            ),
          ],
          child: const MaterialApp(home: Scaffold(body: SessionsList())),
        ),
      );

      // initState callback fires after addPostFrameCallback (first pump)
      // _SlowLoadSdkClient has a 50ms initial delay, so we pump once to trigger load
      await tester.pump();
      expect(find.byType(CircularProgressIndicator), findsOneWidget);

      // Advance past the 50ms delay + settle
      await tester.pumpAndSettle();
    });

    testWidgets('displays "no sessions" when load succeeds but list is empty', (
      tester,
    ) async {
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(
                sdkClient: _TestSdkClient([]),
                websocket: MockWebSocketService(),
              ),
            ),
          ],
          child: const MaterialApp(home: Scaffold(body: SessionsList())),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.text('no sessions'), findsOneWidget);
    });

    testWidgets('displays session tiles when sessions exist', (tester) async {
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith((ref) {
              final notifier = SessionNotifier(
                sdkClient: _TestSdkClient(_testSessions),
                websocket: MockWebSocketService(),
              );
              return notifier;
            }),
          ],
          child: const MaterialApp(home: Scaffold(body: SessionsList())),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.text('test session'), findsOneWidget);
      expect(find.text('another session'), findsOneWidget);
    });

    testWidgets(
      'selects session on tap, verifies activeSessionProvider updated',
      (tester) async {
        final session = Session(
          id: '1',
          title: 'Test Session',
          createdAt: DateTime.now(),
          // Bound project => _activateSession takes the no-dialog fast path.
          projectPath: '/tmp/project',
        );

        // GoRouter so `context.go('/')` in _doActivateSession doesn't throw.
        final router = GoRouter(
          initialLocation: '/sessions',
          routes: [
            GoRoute(
              path: '/sessions',
              builder: (_, __) => const Scaffold(
                body: SizedBox(height: 400, child: SessionsList()),
              ),
            ),
            GoRoute(
              path: '/',
              builder: (_, __) => const Scaffold(body: SizedBox.shrink()),
            ),
          ],
        );

        // Use a ProviderContainer so we can assert provider state after
        // navigation replaces the list page.
        final container = ProviderContainer(
          overrides: [
            sessionProvider.overrideWith((ref) {
              return SessionNotifier(
                sdkClient: _TestSdkClient([session]),
                websocket: MockWebSocketService(),
              );
            }),
          ],
        );
        addTearDown(container.dispose);

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: MaterialApp.router(routerConfig: router),
          ),
        );

        await tester.pumpAndSettle();

        // Initially no active session
        expect(container.read(activeSessionProvider), isNull);

        // Tap on the session tile text to select it
        await tester.tap(find.text('test session'));
        // InkWell delays onTap when onDoubleTap is present; pump past the double-tap window
        await tester.pump(const Duration(milliseconds: 350));
        await tester.pump();

        // The unbound-session project prompt appears; decline it so
        // activation proceeds without binding a project.
        if (find.byType(ProjectPromptDialog).evaluate().isNotEmpty) {
          await tester.tap(find.text('No'));
          await tester.pump();
        }
        await tester.pumpAndSettle();

        // Activation sets the session and navigates to the chat route; the
        // retired tabActivationProvider is gone with the legacy shells.
        expect(container.read(activeSessionProvider)?.id, '1');
      },
    );

    testWidgets('double-tap activates the session', (tester) async {
      final session = Session(
        id: 'dbl1',
        title: 'double tap me',
        createdAt: DateTime.now(),
        // Bound project => _activateSession takes the no-dialog fast path.
        projectPath: '/tmp/project',
      );

      // Use a ProviderContainer so we can read providers directly after the
      // widget tree is torn down.
      final container = ProviderContainer(
        overrides: [
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: _TestSdkClient([session]),
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      // GoRouter so `context.go('/')` in onDoubleTap doesn't throw.
      final router = GoRouter(
        initialLocation: '/sessions',
        routes: [
          GoRoute(
            path: '/sessions',
            builder: (_, __) => const Scaffold(
              body: SizedBox(width: 400, child: SessionsList()),
            ),
          ),
          GoRoute(
            path: '/',
            builder: (_, __) => const Scaffold(body: SizedBox.shrink()),
          ),
        ],
      );

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();

      // Double-tap the session title
      await tester.tap(find.text('double tap me'));
      await tester.pump(const Duration(milliseconds: 50));
      await tester.tap(find.text('double tap me'));
      await tester.pumpAndSettle();

      expect(container.read(activeSessionProvider)?.id, 'dbl1');
    });

    testWidgets('+ button quick-creates a session (no title dialog)', (
      tester,
    ) async {
      // The + button now quick-creates a placeholder-titled session
      // instead of showing a dialog; titles are auto-derived from the
      // first user message. Verify the session appears in state.
      final router = GoRouter(
        initialLocation: '/sessions',
        routes: [
          GoRoute(
            path: '/sessions',
            builder: (_, __) => const Scaffold(body: SessionsList()),
          ),
          GoRoute(path: '/', builder: (_, __) => const Scaffold()),
        ],
      );
      final container = ProviderContainer(
        overrides: [
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: _TestSdkClient([]),
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();

      expect(container.read(sessionProvider).sessions, isEmpty);

      await tester.tap(find.byIcon(Icons.add));
      await tester.pumpAndSettle();

      // No dialog appears — the session is created directly with a
      // placeholder title and becomes the active session.
      expect(find.byType(AlertDialog), findsNothing);
      final active = container.read(activeSessionProvider);
      expect(active?.title, 'new session');
    });

    testWidgets('quick-creates a session when + button is pressed '
        '(no dialog; titles auto-derive from first message)', (tester) async {
      // _createQuickSession navigates via context.go('/'), which requires
      // a GoRouter — same setup as the double-tap test.
      final container = ProviderContainer(
        overrides: [
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: _TestSdkClient([]),
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      final router = GoRouter(
        initialLocation: '/sessions',
        routes: [
          GoRoute(
            path: '/sessions',
            builder: (_, __) => const Scaffold(
              body: SizedBox(width: 400, child: SessionsList()),
            ),
          ),
          GoRoute(
            path: '/',
            builder: (_, __) => const Scaffold(body: SizedBox.shrink()),
          ),
        ],
      );

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();

      expect(container.read(sessionProvider).sessions, isEmpty);

      await tester.tap(find.byIcon(Icons.add));
      await tester.pumpAndSettle();

      // No dialog appears — the session is created directly with a
      // placeholder title and becomes the active session.
      expect(find.byType(AlertDialog), findsNothing);
      final active = container.read(activeSessionProvider);
      expect(active?.title, 'new session');
    });

    testWidgets('archive confirmation shows when archive icon pressed', (
      tester,
    ) async {
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith((ref) {
              final notifier = SessionNotifier(
                sdkClient: _TestSdkClient([
                  Session(
                    id: '1',
                    title: 'Archive Me',
                    createdAt: DateTime.now(),
                  ),
                ]),
                websocket: MockWebSocketService(),
              );
              return notifier;
            }),
          ],
          child: const MaterialApp(home: Scaffold(body: SessionsList())),
        ),
      );

      await tester.pumpAndSettle();

      await tester.tap(find.byIcon(Icons.archive_outlined));
      // InkWell delays onTap when onDoubleTap is present; pump past the double-tap window
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      expect(find.byType(AlertDialog), findsOneWidget);
      expect(find.text('archive session?'), findsOneWidget);
    });

    // Regression: archive status message must NOT fire synchronously before
    // the RPC resolves. If the RPC fails, the user should see an error
    // status, never a premature "archived: X". Parity with TUI's
    // SessionArchivedMsg-based async-status pattern.
    testWidgets('archive failure does not show premature success status', (
      tester,
    ) async {
      final container = ProviderContainer(
        overrides: [
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: _ArchiveThrowingSdkClient(),
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: SessionsList())),
        ),
      );
      await tester.pumpAndSettle();

      // Open archive dialog and tap "archive".
      await tester.tap(find.byIcon(Icons.archive_outlined));
      await tester.pump(const Duration(milliseconds: 350));
      await tester.pumpAndSettle();

      // Before tapping, no status message should be set.
      expect(container.read(statusMessageProvider), isNull);

      await tester.tap(find.widgetWithText(FilledButton, 'archive'));
      await tester.pumpAndSettle();

      // After RPC fails, status must reflect failure, NOT "archived: ...".
      final status = container.read(statusMessageProvider);
      expect(status, isNotNull);
      expect(
        status!.startsWith('archived:'),
        isFalse,
        reason: 'status must not report success when RPC failed',
      );
      expect(status.contains('failed'), isTrue);

      // Advance past the 2.5s auto-clear Timer so the test framework's
      // "no pending timers" assertion doesn't fire.
      await tester.pump(const Duration(seconds: 3));
    });

    // Regression: delete status message must NOT fire synchronously before
    // the RPC resolves. Parity with TUI SessionDeletedMsg fix.
    testWidgets('delete failure does not show premature success status', (
      tester,
    ) async {
      // Use a client that succeeds on listSessions but throws on delete.
      final container = ProviderContainer(
        overrides: [
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: _DeleteThrowingSdkClient(),
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: SessionsList())),
        ),
      );
      await tester.pumpAndSettle();

      // Long-press to open context menu, then tap "delete permanently".
      await tester.longPress(find.text('archive me'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('delete permanently'));
      await tester.pumpAndSettle();

      expect(container.read(statusMessageProvider), isNull);

      await tester.tap(find.widgetWithText(FilledButton, 'delete'));
      await tester.pumpAndSettle();

      final status = container.read(statusMessageProvider);
      expect(status, isNotNull);
      expect(
        status!.startsWith('deleted:'),
        isFalse,
        reason: 'status must not report success when RPC failed',
      );
      expect(status.contains('failed'), isTrue);

      // Advance past the 2.5s auto-clear Timer.
      await tester.pump(const Duration(seconds: 3));
    });
  });

  // M14: keyboard navigation must index the VISIBLE rows (bucket headers +
  // children of expanded buckets), never the flat session list — arrows /
  // enter used to reach sessions hidden inside a collapsed bucket.
  group('SessionsList keyboard navigation (visible rows, M14)', () {
    /// Two buckets: proj-a (s-a1, s-a2) then proj-b (s-b1). All sessions
    /// are project-bound so activation takes the no-dialog fast path.
    final kbSessions = [
      Session(
        id: 's-a1',
        title: 'alpha one',
        createdAt: DateTime(2026, 1, 1),
        projectId: 'proj-a',
        projectPath: '/tmp/a',
      ),
      Session(
        id: 's-a2',
        title: 'alpha two',
        createdAt: DateTime(2026, 1, 2),
        projectId: 'proj-a',
        projectPath: '/tmp/a',
      ),
      Session(
        id: 's-b1',
        title: 'beta one',
        createdAt: DateTime(2026, 1, 3),
        projectId: 'proj-b',
        projectPath: '/tmp/b',
      ),
    ];

    Future<ProviderContainer> pumpList(WidgetTester tester) async {
      tester.view.devicePixelRatio = 1.0;
      tester.view.physicalSize = const Size(600, 900);
      addTearDown(tester.view.reset);

      final container = ProviderContainer(
        overrides: [
          sessionProvider.overrideWith(
            (ref) => SessionNotifier(
              sdkClient: _TestSdkClient(kbSessions),
              websocket: MockWebSocketService(),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      final router = GoRouter(
        initialLocation: '/sessions',
        routes: [
          GoRoute(
            path: '/sessions',
            builder: (_, __) => const Scaffold(
              body: SizedBox(width: 400, child: SessionsList()),
            ),
          ),
          GoRoute(
            path: '/',
            builder: (_, __) => const Scaffold(body: SizedBox.shrink()),
          ),
        ],
      );
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
      await tester.pumpAndSettle();
      return container;
    }

    testWidgets('enter on the first row toggles the bucket, not a session', (
      tester,
    ) async {
      final container = await pumpList(tester);

      // Cursor starts on the proj-a HEADER (row 0). Enter collapses it —
      // the old flat-list code activated sessions[0] here instead.
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();

      expect(container.read(activeSessionProvider), isNull);
      // Children of the collapsed bucket are gone from the render.
      expect(find.text('alpha one'), findsNothing);
      expect(find.text('alpha two'), findsNothing);
      expect(find.text('beta one'), findsOneWidget);
    });

    testWidgets('arrows skip children of a collapsed bucket', (tester) async {
      final container = await pumpList(tester);

      // Collapse proj-a via its header (cursor stays on the header).
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();

      // Down: proj-b header. Down again: s-b1 (s-a1/s-a2 are hidden and
      // must be unreachable). Enter activates s-b1, never a hidden row.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();

      expect(container.read(activeSessionProvider)?.id, 's-b1');
    });

    testWidgets('expanded buckets navigate header then children in order', (
      tester,
    ) async {
      final container = await pumpList(tester);

      // Visible rows: [proj-a header, s-a1, s-a2, proj-b header, s-b1].
      // Down once -> s-a1; enter activates it.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();

      expect(container.read(activeSessionProvider)?.id, 's-a1');
    });

    testWidgets('mouse collapse is honored by keyboard navigation', (
      tester,
    ) async {
      final container = await pumpList(tester);

      // Collapse proj-a by tapping its header (ExpansionTile owns the
      // mouse path; onExpansionChanged mirrors it into the nav state).
      await tester.tap(find.text('proj-a'));
      await tester.pumpAndSettle();
      expect(find.text('alpha one'), findsNothing);

      // Cursor stayed on the proj-a header (it was valid before the
      // collapse). Down -> proj-b header, down -> s-b1, enter activates.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();

      expect(container.read(activeSessionProvider)?.id, 's-b1');
    });

    // AX-1 (qa-theme-ux-findings.md): the rename/archive/delete context menu
    // was long-press-only. Keyboard users now reach it with the context-menu
    // key (or Ctrl+M) on the cursor row; desktop users with right-click.
    testWidgets('context-menu key opens the rename/archive/delete menu on the '
        'cursor row', (tester) async {
      final container = await pumpList(tester);

      // Row 0 is the proj-a header; one down lands on session s-a1.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.contextMenu);
      await tester.pumpAndSettle();

      // The SAME menu long-press opens — not an activation.
      expect(container.read(activeSessionProvider), isNull);
      expect(find.text('rename'), findsOneWidget);
      expect(find.text('archive'), findsOneWidget);
      expect(find.text('delete permanently'), findsOneWidget);
    });

    testWidgets('ctrl+M opens the context menu on the cursor row', (
      tester,
    ) async {
      await pumpList(tester);

      // Row 0 is the proj-a header (no session there); one down lands on
      // session s-a1. Then hold ctrl and press m: the handler reads
      // HardwareKeyboard.instance.isControlPressed, which reflects
      // currently-held modifier keys.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.keyM);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      await tester.pumpAndSettle();

      expect(find.text('rename'), findsOneWidget);
      expect(find.text('archive'), findsOneWidget);
      expect(find.text('delete permanently'), findsOneWidget);
    });

    testWidgets('right-click (secondary tap) opens the context menu', (
      tester,
    ) async {
      await pumpList(tester);

      final tile = find.text('alpha one');
      expect(tile, findsOneWidget);
      final center = tester.getCenter(tile);
      final gesture = await tester.startGesture(
        center,
        buttons: kSecondaryMouseButton,
      );
      await tester.pump();
      await gesture.up();
      await tester.pumpAndSettle();

      expect(find.text('rename'), findsOneWidget);
      expect(find.text('archive'), findsOneWidget);
      expect(find.text('delete permanently'), findsOneWidget);
    });
  });

  group('SessionNotifier', () {
    test('state starts empty', () {
      final notifier = SessionNotifier(
        sdkClient: _TestSdkClient([]),
        websocket: MockWebSocketService(),
      );
      expect(notifier.state.sessions, isEmpty);
      expect(notifier.state.isLoading, isFalse);
      expect(notifier.state.error, isNull);
    });

    test('loadSessions populates sessions', () async {
      final notifier = SessionNotifier(
        sdkClient: _TestSdkClient(_testSessions),
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();

      expect(notifier.state.sessions, hasLength(_testSessions.length));
      expect(notifier.state.isLoading, isFalse);
      expect(notifier.state.error, isNull);
    });

    test('loadSessions sets error on failure', () async {
      final notifier = SessionNotifier(
        sdkClient: _ThrowingSdkClient(),
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();

      expect(notifier.state.sessions, isEmpty);
      expect(notifier.state.isLoading, isFalse);
      expect(notifier.state.error, isNotNull);
    });

    test('createSession appends new session', () async {
      final client = _TestSdkClient(_testSessions);
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();

      final count = notifier.state.sessions.length;
      await notifier.createSession('New Session');
      expect(notifier.state.sessions.length, count + 1);
    });

    test('deleteSession removes session', () async {
      final client = _TestSdkClient(_testSessions);
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();

      final firstId = _testSessions[0].id;
      await notifier.deleteSession(firstId);
      expect(notifier.state.sessions, hasLength(_testSessions.length - 1));
    });

    // Regression: stale error must be cleared on every success path.
    // SessionState.copyWith uses an _unset sentinel, so omitting `error:`
    // preserves any prior error — once a banner shows it stays stuck.
    test('deleteSession clears prior error on success', () async {
      final client = _TestSdkClient(_testSessions);
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      // Seed an error via a failing load.
      final throwing = SessionNotifier(
        sdkClient: _ThrowingSdkClient(),
        websocket: MockWebSocketService(),
      );
      await throwing.loadSessions();
      expect(throwing.state.error, isNotNull);
      // Simulate error carrying over by copying state into `notifier`.
      notifier.state = notifier.state.copyWith(error: throwing.state.error);
      expect(notifier.state.error, isNotNull);

      await notifier.deleteSession(_testSessions[0].id);
      expect(notifier.state.error, isNull);
    });

    test('archiveSession clears prior error on success', () async {
      final client = _TestSdkClient(_testSessions);
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();
      // Seed an error.
      notifier.state = notifier.state.copyWith(error: 'prior failure');
      expect(notifier.state.error, isNotNull);

      await notifier.archiveSession(_testSessions[0].id);
      expect(notifier.state.error, isNull);
    });

    test('unarchiveSession clears prior error on success', () async {
      final client = _TestSdkClient(_testSessions);
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();
      // Seed an error.
      notifier.state = notifier.state.copyWith(error: 'prior failure');
      expect(notifier.state.error, isNotNull);

      await notifier.unarchiveSession(_testSessions[0].id);
      expect(notifier.state.error, isNull);
    });

    // ===== session-origin-views C4 =====

    test('state defaults: origin filter human, group mode project', () {
      final notifier = SessionNotifier(
        sdkClient: _OriginCapturingClient(),
        websocket: MockWebSocketService(),
      );
      expect(notifier.state.originFilter, 'human');
      expect(notifier.state.groupMode, 'project');
    });

    test('loadSessions passes the human allow-list by default', () async {
      final client = _OriginCapturingClient();
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();
      expect(client.lastOrigin, humanOrigins);
    });

    test('setOriginFilter reloads with the server-side list', () async {
      final client = _OriginCapturingClient();
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.setOriginFilter('voice');
      expect(notifier.state.originFilter, 'voice');
      expect(client.lastOrigin, ['voice']);

      // 'all' and 'other' send NO param (other filters client-side).
      await notifier.setOriginFilter('all');
      expect(client.lastOrigin, isNull);
      await notifier.setOriginFilter('other');
      expect(client.lastOrigin, isNull);
    });

    test("'other' mode client-drops known origins, keeps unknown", () async {
      final notifier = SessionNotifier(
        sdkClient: _OriginCapturingClient(seedRows: true),
        websocket: MockWebSocketService(),
      );
      await notifier.setOriginFilter('all');
      expect(notifier.state.sessions, hasLength(5));
      await notifier.setOriginFilter('other');
      expect(notifier.state.sessions.map((s) => s.id).toList(), [
        'mcp',
        'legacy',
      ]);
    });

    test('setGroupMode is client-side (no refetch)', () async {
      final client = _OriginCapturingClient();
      final notifier = SessionNotifier(
        sdkClient: client,
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();
      final callsBefore = client.calls;
      notifier.setGroupMode('employee');
      expect(notifier.state.groupMode, 'employee');
      expect(client.calls, callsBefore, reason: 'group mode never refetches');
    });

    test('restore helpers ignore the active origin filter', () async {
      // Seeded rows: most-recent has history but origin 'voice' (hidden by
      // the default human filter); an older gui row has no history.
      final notifier = SessionNotifier(
        sdkClient: _OriginCapturingClient(seedRows: true),
        websocket: MockWebSocketService(),
      );
      await notifier.loadSessions();
      // Filtered view: human origins only.
      expect(notifier.state.sessions.map((s) => s.origin).toSet(), {
        'tui',
        'gui',
      });
      expect(notifier.findMostRecentSessionWithHistory()?.id, 'gui-empty-hist');

      // Restore path must still find the voice session with real history.
      final restored = await notifier.findMostRecentSessionForRestore();
      expect(restored?.id, 'voice-latest');

      final reusable = await notifier.findReusableEmptyForRestore();
      expect(
        reusable?.id,
        'tui-plain',
        reason: 'first non-archived row without history',
      );
    });
  });

  group('SessionsList dropdown reload (C4)', () {
    testWidgets('dropdown selection drives a filtered refetch', (tester) async {
      final client = _OriginCapturingClient(seedRows: true);
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(
                sdkClient: client,
                websocket: MockWebSocketService(),
              ),
            ),
          ],
          child: const MaterialApp(
            home: Scaffold(
              body: SizedBox(width: 300, height: 600, child: SessionsList()),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // Only human-origin rows visible under the default filter.
      expect(find.text('gui row'), findsOneWidget);
      expect(find.text('voice row'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('session-origin-filter')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('origin: all').last);
      await tester.pumpAndSettle();

      expect(client.lastOrigin, isNull);
      expect(find.text('voice row'), findsOneWidget);
    });
  });
}

// ===== Test helpers =====

final _testSessions = [
  Session(
    id: '1',
    title: 'Test Session',
    createdAt: DateTime(2025, 1, 1),
    lastActivity: DateTime(2025, 1, 15),
  ),
  Session(
    id: '2',
    title: 'Another Session',
    createdAt: DateTime(2025, 2, 1),
    lastActivity: DateTime(2025, 2, 10),
  ),
];

/// Test SdkApiClient that returns a predefined list of sessions.
/// `_sessions` is returned verbatim; `_localSessions` is mutated by
/// create/delete so the create-then-list flow has deterministic behavior.
class _TestSdkClient extends SdkApiClient {
  final List<Session> _sessions;
  final List<Session> _localSessions = [];

  _TestSdkClient(this._sessions) : super(host: 'localhost', port: 65432);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    return [..._sessions, ..._localSessions].map((s) => s.toJson()).toList();
  }

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    final session = Session(
      id: 'new-${_localSessions.length + 1}',
      title: title,
      createdAt: DateTime.now(),
    );
    _localSessions.add(session);
    return session.toJson();
  }

  @override
  Future<void> deleteSession(String id) async {
    _localSessions.removeWhere((s) => s.id == id);
    // Also allow deletion from the seed list (tests assert length shrink).
    // No-op for seed list here because _sessions is final; tests that need
    // delete-from-seed semantics build a client with the seed and rely on
    // the notifier filtering locally.
  }

  @override
  Future<void> archiveSession(
    String sessionId, {
    required bool archived,
  }) async {
    // No-op: the notifier flips the flag locally. Tests only assert state.
  }
}

/// Client with a short delay to simulate async load.
class _SlowLoadSdkClient extends SdkApiClient {
  _SlowLoadSdkClient() : super(host: 'localhost', port: 65431);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    // 50ms delay so loading state is visible
    await Future.delayed(const Duration(milliseconds: 50));
    return [];
  }
}

/// Client that throws on listSessions.
class _ThrowingSdkClient extends SdkApiClient {
  _ThrowingSdkClient() : super(host: 'localhost', port: 65433);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    throw Exception('connection refused');
  }
}

/// Client that throws on archiveSession — used to verify the UI does NOT
/// report success prematurely when the RPC fails (parity with TUI).
class _ArchiveThrowingSdkClient extends SdkApiClient {
  _ArchiveThrowingSdkClient() : super(host: 'localhost', port: 65434);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    return [
      Session(
        id: '1',
        title: 'archive me',
        createdAt: DateTime(2025, 1, 1),
      ).toJson(),
    ];
  }

  @override
  Future<void> archiveSession(
    String sessionId, {
    required bool archived,
  }) async {
    throw Exception('archive rpc failed');
  }
}

/// Client that throws on deleteSession — used to verify the UI does NOT
/// report success prematurely when the RPC fails (parity with TUI).
class _DeleteThrowingSdkClient extends SdkApiClient {
  _DeleteThrowingSdkClient() : super(host: 'localhost', port: 65435);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    return [
      Session(
        id: '1',
        title: 'archive me',
        createdAt: DateTime(2025, 1, 1),
      ).toJson(),
    ];
  }

  @override
  Future<void> deleteSession(String id) async {
    throw Exception('delete rpc failed');
  }
}

/// Origin-aware stub: records the allow-list and call count; with
/// [seedRows] returns five rows across origins (voice row is most recent
/// WITH history, gui row older with history, plus an empty legacy set) so
/// filter/restore semantics are testable without a daemon.
class _OriginCapturingClient extends SdkApiClient {
  _OriginCapturingClient({this.seedRows = false})
    : super(host: 'localhost', port: 65436);

  List<String>? lastOrigin;
  int calls = 0;
  final bool seedRows;

  static final _rows = <Map<String, dynamic>>[
    {
      'id': 'voice-latest',
      'name': 'voice row',
      'created_at': '2026-01-01T00:00:00Z',
      'last_activity': '2026-01-05T00:00:00Z',
      'origin': 'voice',
      'leaf_message_id': 12,
    },
    {
      'id': 'gui-empty-hist',
      'name': 'gui row',
      'created_at': '2026-01-01T00:00:00Z',
      'last_activity': '2026-01-04T00:00:00Z',
      'origin': 'gui',
      'leaf_message_id': 7,
    },
    {
      'id': 'tui-plain',
      'name': 'tui row',
      'created_at': '2026-01-01T00:00:00Z',
      'last_activity': '2026-01-03T00:00:00Z',
      'origin': 'tui',
      'leaf_message_id': null,
    },
    {
      'id': 'mcp',
      'name': 'mcp row',
      'created_at': '2026-01-01T00:00:00Z',
      'last_activity': '2026-01-02T00:00:00Z',
      'origin': 'mcp',
      'leaf_message_id': 3,
    },
    {
      'id': 'legacy',
      'name': 'legacy row',
      'created_at': '2026-01-01T00:00:00Z',
      'last_activity': '2026-01-01T00:00:00Z',
      'origin': '',
      'leaf_message_id': 2,
    },
  ];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    calls++;
    lastOrigin = origin;
    if (!seedRows) return const [];
    if (origin == null) return _rows;
    return _rows.where((r) => origin.contains(r['origin'])).toList();
  }
}
