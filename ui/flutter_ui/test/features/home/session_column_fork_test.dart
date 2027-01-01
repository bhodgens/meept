// GUI fork contract C5 (rulings 3a + 4a): the session column's row context
// menu carries a `fork session` entry. Choosing it prompts for a name
// prefilled `fork of <session title>`, forks the session at its leaf message
// (`session.leafMessageId`), and makes the new fork the active session.
// A session without a leaf message shows the entry disabled.
//
// Gate test for leaf 04-gui-fork/02-fork-thread-actions (T5/T6). RED before
// the row menu entry and the fork dialog exist.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;
import 'package:meept_ui/widgets/command_menu.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

class _StubClient extends HermeticSdkClient {
  _StubClient() : super(host: 'localhost', port: 65442);

  /// Every forkSession call recorded as `sessionId:fromMessageId:name`.
  final List<String> forkCalls = [];
  Session? forked;

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const [];

  @override
  Future<Session> forkSession(
    String sessionId,
    int fromMessageId, {
    String? name,
  }) async {
    forkCalls.add('$sessionId:$fromMessageId:${name ?? ''}');
    forked = Session(
      id: 'fork-$sessionId',
      title: name ?? 'fork of $sessionId',
      createdAt: DateTime(2026, 12, 30, 12),
      parentSessionId: sessionId,
      parentKind: 'fork',
      parentMessageId: fromMessageId,
      leafMessageId: fromMessageId,
    );
    return forked!;
  }
}

Session _session(
  String id, {
  String title = 'target',
  int? leafMessageId = 7,
}) => Session(
  id: id,
  title: title,
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: DateTime(2026, 12, 20, 11),
  projectId: 'proj-alpha',
  projectPath: '/repo/alpha',
  leafMessageId: leafMessageId,
);

Future<ProviderContainer> _pumpColumn(
  WidgetTester tester, {
  required List<Session> sessions,
  required _StubClient client,
}) async {
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client,
          websocket: MockWebSocketService(),
        ),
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
  container.read(sessionProvider.notifier).updateSessions(sessions);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(body: SizedBox(width: 320, child: SessionColumn())),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

MeeptMenuOption<Object?> _forkMenuItem(WidgetTester tester) {
  final finder = find.ancestor(
    of: find.text('fork session'),
    matching: find.byWidgetPredicate((w) => w is MeeptMenuRow),
  );
  expect(finder, findsOneWidget, reason: 'exactly one fork session menu item');
  final row = tester.widget<MeeptMenuRow>(finder);
  return row.option as MeeptMenuOption<Object?>;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('row menu fork session prompts with the default name, forks at '
      'the leaf message, and opens the fork', (tester) async {
    tester.view.physicalSize = const Size(480, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final client = _StubClient();
    final container = await _pumpColumn(
      tester,
      sessions: [_session('s1', title: 'target', leafMessageId: 7)],
      client: client,
    );

    await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
    await tester.pumpAndSettle();
    expect(
      find.text('fork session'),
      findsOneWidget,
      reason: 'the row context menu must offer fork session',
    );

    await tester.tap(find.text('fork session'));
    await tester.pumpAndSettle();

    expect(
      find.byType(AlertDialog),
      findsOneWidget,
      reason: 'choosing fork session prompts for the fork name',
    );
    final field = tester.widget<TextField>(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.byType(TextField),
      ),
    );
    expect(
      field.controller?.text,
      'fork of target',
      reason: 'the prompt is prefilled "fork of <session title>"',
    );

    final confirm = find.descendant(
      of: find.byType(AlertDialog),
      matching: find.byType(FilledButton),
    );
    expect(confirm, findsOneWidget);
    await tester.tap(confirm);
    await tester.pumpAndSettle();

    expect(client.forkCalls, [
      's1:7:fork of target',
    ], reason: 'the row menu forks at session.leafMessageId');
    expect(
      container.read(activeSessionProvider)?.id,
      'fork-s1',
      reason: 'after a successful fork the new session becomes active',
    );

    // Flush the status-message auto-clear and any staggered pending-change
    // debounce timers the rebuilt column armed.
    await tester.pump(const Duration(seconds: 5));
  });

  testWidgets('row menu fork session is disabled when the session has no leaf '
      'message', (tester) async {
    tester.view.physicalSize = const Size(480, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    final client = _StubClient();
    await _pumpColumn(
      tester,
      sessions: [_session('s1', title: 'empty', leafMessageId: null)],
      client: client,
    );

    await tester.longPress(find.byKey(const ValueKey('session-row-s1')));
    await tester.pumpAndSettle();

    expect(find.text('fork session'), findsOneWidget);
    expect(
      _forkMenuItem(tester).enabled,
      isFalse,
      reason: 'no leaf message means there is nothing to fork at',
    );

    await tester.tap(find.text('fork session'));
    await tester.pumpAndSettle();
    expect(find.byType(AlertDialog), findsNothing);
    expect(client.forkCalls, isEmpty);

    await tester.pump(const Duration(seconds: 5));
  });
}
