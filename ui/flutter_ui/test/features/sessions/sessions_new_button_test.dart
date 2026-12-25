// The 'new' button feedback contract (sessions tab): every branch of
// SessionsList._createQuickSession renders WHY through the visible status
// line — refusal names the exit guard, create failure (including HTTP 429)
// shows the error, success navigates to chat. Before the fix, a refusal was
// a silent return that read as "the button does not work".
//
// Idiom: the existing sessions_list_test stubs (SdkApiClient subclass +
// MockWebSocketService) plus a registered ToolExitGuard for the refusal
// branch.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/features/sessions/sessions_list.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/providers/tool_exit_guard.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';
import '../../mocks/mock_websocket_service.dart';

/// Stub client whose create POST fails with a limiter-shaped error.
class _Create429SdkClient extends SdkApiClient {
  _Create429SdkClient() : super(host: 'localhost', port: 65437);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    throw Exception(
      'DioException [bad response]: rate limit exceeded (HTTP 429)',
    );
  }
}

Future<ProviderContainer> _pumpSessionsTab(
  WidgetTester tester, {
  SdkApiClient? client,
}) async {
  final container = ProviderContainer(
    overrides: [
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client ?? _Create429SdkClient(),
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
        builder: (_, __) =>
            const Scaffold(body: SizedBox(width: 400, child: SessionsList())),
      ),
      GoRoute(path: '/', builder: (_, __) => const Text('chat home')),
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

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('refused exit guard: status line names the block, no create, '
      'no navigation', (tester) async {
    final container = await _pumpSessionsTab(
      tester,
      client: _RecordingNoOpClient(),
    );
    // A tool panel whose guard refuses (unsaved work).
    container.read(toolExitGuardProvider).register(() async => false);

    await tester.tap(find.byIcon(Icons.add));
    await tester.pumpAndSettle();

    // Visible feedback, not a silent no-op.
    expect(container.read(statusMessageProvider), isNotNull);
    expect(
      container.read(statusMessageProvider)!,
      contains('blocked'),
      reason: 'the refusal must render WHY through the status line',
    );
    // Nothing was created and nothing navigated.
    expect(container.read(sessionProvider).sessions, isEmpty);
    expect(container.read(activeSessionProvider), isNull);
    expect(find.text('chat home'), findsNothing);

    // Drain the status-message auto-clear timer.
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('create failure (HTTP 429): status line shows the error, '
      'no navigation', (tester) async {
    final container = await _pumpSessionsTab(tester); // 429-stub client

    await tester.tap(find.byIcon(Icons.add));
    await tester.pumpAndSettle();

    final status = container.read(statusMessageProvider);
    expect(status, isNotNull);
    expect(
      status,
      startsWith('create failed:'),
      reason: 'a 429 must never read as a silent no-op',
    );
    expect(status, contains('429'));
    expect(find.text('chat home'), findsNothing);

    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('success: creates, activates, navigates to chat', (tester) async {
    final container = await _pumpSessionsTab(
      tester,
      client: _RecordingNoOpClient(),
    );

    await tester.tap(find.byIcon(Icons.add));
    await tester.pumpAndSettle();

    final active = container.read(activeSessionProvider);
    expect(active, isNotNull);
    expect(active!.title, 'new session');
    expect(
      container.read(statusMessageProvider),
      isNull,
      reason: 'success navigates; it needs no status line',
    );
    expect(find.text('chat home'), findsOneWidget);
  });

  testWidgets('double-press while a create is in flight fires ONE POST', (
    tester,
  ) async {
    final client = _SlowCreateClient();
    final container = await _pumpSessionsTab(tester, client: client);

    // Two rapid presses before the first create resolves.
    await tester.tap(find.byIcon(Icons.add));
    await tester.tap(find.byIcon(Icons.add));
    await tester.pumpAndSettle();

    expect(client.createCalls, 1, reason: 'single-flight the create itself');
    expect(container.read(activeSessionProvider), isNotNull);
  });
}

/// Stub that records create calls; list + create both succeed.
class _RecordingNoOpClient extends SdkApiClient {
  _RecordingNoOpClient() : super(host: 'localhost', port: 65438);

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async => Session(
    id: 'created-1',
    title: title,
    createdAt: DateTime(2026, 12, 25),
  ).toJson();
}

/// Stub whose create POST takes one microtask round — enough for the
/// double-press race.
class _SlowCreateClient extends SdkApiClient {
  _SlowCreateClient() : super(host: 'localhost', port: 65439);

  int createCalls = 0;

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    createCalls++;
    await Future<void>.delayed(const Duration(milliseconds: 30));
    return Session(
      id: 'created-slow',
      title: title,
      createdAt: DateTime(2026, 12, 25),
    ).toJson();
  }
}
