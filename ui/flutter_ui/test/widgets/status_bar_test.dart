import 'dart:ui' show SemanticsAction;

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:meept_ui/models/session.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/providers/acp_status_provider.dart';
import 'package:meept_ui/models/acp_status.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;
import 'package:meept_ui/widgets/status_bar.dart';
import '../mocks/mock_websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

/// A [CurrentProjectNotifier] that skips the SDK call entirely and starts
/// from [CurrentProject.empty]. Tests don't need to call refresh(), so the
/// SDK client is never invoked. We pass a real [SdkApiClient] to satisfy
/// the constructor signature (it's only stored, never used in tests).
class _FakeProjectNotifier extends CurrentProjectNotifier {
  _FakeProjectNotifier() : super(SdkApiClient(host: 'localhost'));
}

Session _session({
  String id = 's1',
  String title = 'test session',
  int? leafMessageId,
  String parentKind = '',
  String parentSessionId = '',
}) => Session(
  id: id,
  title: title,
  createdAt: DateTime(2026, 1, 1),
  leafMessageId: leafMessageId,
  parentKind: parentKind,
  parentSessionId: parentSessionId,
);

/// Wraps the bar with a session-scoped provider override set: everything
/// network-touching is overridden to an already-resolved value so the test
/// stays hermetic. [sessions] seeds the loaded session list the status bar
/// consults to resolve a fork's parent title (ruling 4a).
Widget _wrapWithSession({
  required Session? session,
  List<Session> sessions = const [],
  int? pendingChanges,
  int? pendingClaims,
}) {
  return ProviderScope(
    overrides: [
      verbosityProvider.overrideWith((ref) => VerbosityNotifier()),
      currentProjectProvider.overrideWith((ref) => _FakeProjectNotifier()),
      acpStatusProvider.overrideWith((ref) async => AcpStatusView.disabled),
      activeSessionProvider.overrideWith((ref) => session),
      sessionProvider.overrideWith((ref) {
        final notifier = SessionNotifier(
          sdkClient: HermeticSdkClient(),
          websocket: MockWebSocketService(),
        );
        notifier.updateSessions(sessions);
        return notifier;
      }),
      if (session != null) ...[
        sessionPendingChangesProvider(
          session.id,
        ).overrideWith((ref) => Future<int>.value(pendingChanges ?? 0)),
        memoryReviewPendingProvider.overrideWith(
          (ref) => Future<int>.value(pendingClaims ?? 0),
        ),
      ],
    ],
    child: const MaterialApp(
      home: Scaffold(body: StatusBar(selectedTabIndex: 0)),
    ),
  );
}

/// Wraps the bar with no active session and a given tab (keybind-hint tests).
Widget _wrapNoSession({required int tab}) {
  return ProviderScope(
    overrides: [
      verbosityProvider.overrideWith((ref) => VerbosityNotifier()),
      currentProjectProvider.overrideWith((ref) => _FakeProjectNotifier()),
      acpStatusProvider.overrideWith((ref) async => AcpStatusView.disabled),
      activeSessionProvider.overrideWith((ref) => null),
    ],
    child: MaterialApp(
      home: Scaffold(body: StatusBar(selectedTabIndex: tab)),
    ),
  );
}

/// Finds text inside RichText spans (find.textContaining only sees
/// plain [Text] widgets; StatusBar renders its parts as TextSpans).
Finder findSpanText(String needle) => find.byWidgetPredicate(
  (w) => w is RichText && w.text.toPlainText().contains(needle),
);

void main() {
  testWidgets('renders verbosity + connection', (tester) async {
    await tester.pumpWidget(_wrapNoSession(tab: 0));
    await tester.pump();
    expect(findSpanText('verbosity'), findsOneWidget);
  });

  testWidgets('renders transient status message when set, hides other parts', (
    tester,
  ) async {
    final container = ProviderContainer(
      overrides: [
        verbosityProvider.overrideWith((ref) => VerbosityNotifier()),
        currentProjectProvider.overrideWith((ref) => _FakeProjectNotifier()),
        acpStatusProvider.overrideWith((ref) async => AcpStatusView.disabled),
      ],
    );
    addTearDown(container.dispose);
    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(body: StatusBar(selectedTabIndex: 0)),
        ),
      ),
    );
    await tester.pump();
    container.read(statusMessageProvider.notifier).state = 'session archived';
    await tester.pump();
    expect(find.text('session archived'), findsOneWidget);
    // L15: verbosity stays visible during the transient window (TUI keeps
    // `verbosity:` outside the status-message branch).
    expect(findSpanText('verbosity'), findsOneWidget);
  });

  testWidgets('keybind hint shows sessions-specific text on sessions tab', (
    tester,
  ) async {
    await tester.pumpWidget(_wrapNoSession(tab: 1));
    await tester.pump();
    // Two assertions guard against a session title like "archive-test"
    // leaking into the session-part and false-matching the keybind hint.
    expect(findSpanText('dbl-click'), findsOneWidget);
    expect(findSpanText('archive'), findsOneWidget);
  });

  testWidgets('keybind hint shows chat-specific text on chat tab', (
    tester,
  ) async {
    await tester.pumpWidget(_wrapNoSession(tab: 0));
    await tester.pump();
    expect(findSpanText('focus'), findsOneWidget);
    expect(findSpanText('verbosity'), findsOneWidget);
  });

  testWidgets('shows acp:N when live agents exist', (tester) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          verbosityProvider.overrideWith((ref) => VerbosityNotifier()),
          currentProjectProvider.overrideWith((ref) => _FakeProjectNotifier()),
          acpStatusProvider.overrideWith(
            (ref) async => AcpStatusView.fromJson({
              'enabled': true,
              'agents': [
                {
                  'id': 'codex',
                  'enabled': true,
                  'running': true,
                  'state': 'ready',
                  'uptime_s': 0,
                },
              ],
            }),
          ),
        ],
        child: const MaterialApp(
          home: Scaffold(body: StatusBar(selectedTabIndex: 0)),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('acp:1'), findsOneWidget);
  });

  testWidgets('renders no thread branch label even when the session has a '
      'leaf message (thread UI removed)', (tester) async {
    await tester.pumpWidget(
      _wrapWithSession(session: _session(leafMessageId: 42)),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('branch:'), findsNothing);
  });

  testWidgets('shows the fork lineage label for a forked session (ruling 4a)', (
    tester,
  ) async {
    final parent = _session(id: 'p-main', title: 'main');
    final fork = _session(
      id: 's1',
      title: 'experiment',
      leafMessageId: 42,
      parentKind: 'fork',
      parentSessionId: 'p-main',
    );
    await tester.pumpWidget(
      _wrapWithSession(session: fork, sessions: [parent, fork]),
    );
    await tester.pump();
    await tester.pump();
    expect(
      findSpanText('fork of main'),
      findsOneWidget,
      reason: 'a fork names its parent session title from the loaded list',
    );
    expect(
      findSpanText('branch:'),
      findsNothing,
      reason: 'the fork label replaces the removed thread label slot',
    );
  });

  testWidgets('hides the fork lineage label for non-fork sessions', (
    tester,
  ) async {
    final parent = _session(id: 'p-main', title: 'main');
    final child = _session(
      id: 's1',
      title: 'delegated',
      parentKind: 'delegate',
      parentSessionId: 'p-main',
    );
    await tester.pumpWidget(
      _wrapWithSession(session: child, sessions: [parent, child]),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('fork of'), findsNothing);
  });

  testWidgets('shows pending changes count when > 0', (tester) async {
    await tester.pumpWidget(
      _wrapWithSession(session: _session(), pendingChanges: 3),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('3 pending changes'), findsOneWidget);
  });

  testWidgets('hides pending changes span when 0', (tester) async {
    await tester.pumpWidget(
      _wrapWithSession(session: _session(), pendingChanges: 0),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('pending changes'), findsNothing);
  });

  testWidgets('shows claims-to-review count when > 0', (tester) async {
    await tester.pumpWidget(
      _wrapWithSession(session: _session(), pendingClaims: 2),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('2 claims to review'), findsOneWidget);
  });

  testWidgets('hides claims-to-review span when 0', (tester) async {
    await tester.pumpWidget(
      _wrapWithSession(session: _session(), pendingClaims: 0),
    );
    await tester.pump();
    await tester.pump();
    expect(findSpanText('claims to review'), findsNothing);
  });

  testWidgets('hides all conditional spans without an active session', (
    tester,
  ) async {
    await tester.pumpWidget(_wrapNoSession(tab: 0));
    await tester.pump();
    expect(findSpanText('branch:'), findsNothing);
    expect(findSpanText('pending changes'), findsNothing);
    expect(findSpanText('claims to review'), findsNothing);
  });

  testWidgets(
    'connection indicator is a button with a keyboard path to the dialog',
    (tester) async {
      final handle = tester.ensureSemantics();
      await tester.pumpWidget(_wrapNoSession(tab: 0));
      await tester.pump();

      final connection = find.byKey(const ValueKey('status-bar-connection'));
      expect(connection, findsOneWidget);
      final node = tester.getSemantics(connection);
      final data = node.getSemanticsData();
      expect(data.label, contains('connection status'));
      expect(node.flagsCollection.isButton, isTrue);
      expect(data.hasAction(SemanticsAction.tap), isTrue);
      handle.dispose();

      Focus.of(
        tester.element(
          find.descendant(of: connection, matching: find.byType(Text)).first,
        ),
      ).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      await tester.pump();

      expect(find.byType(AlertDialog), findsOneWidget);
      expect(find.text('connection'), findsOneWidget);
    },
  );
}
