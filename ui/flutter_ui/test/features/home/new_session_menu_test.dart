// The session column `+ new` menu (owner decision 2026-12-26).
//
// The button used to arm createSessionRequestProvider, whose only listener
// lived on the /sessions tab — on chat the press was a dead no-op. Now the
// button drops a project menu: projects from GET /api/v1/projects plus a
// `no project` entry on top, create via SessionNotifier.createSession with
// the picked project_id, activate via activeSessionProvider — WITHOUT
// navigating (the column's select semantics: the chat pane follows the
// provider; the column never routes).
//
// Idiom: the sessions_new_button_test stubs (SdkApiClient subclass +
// MockWebSocketService). The real showMenu popup is exercised so the
// keyboard contract (arrows + enter, Escape) is the production path.
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/new_session_menu.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';
import '../../mocks/mock_websocket_service.dart';

/// Records listProjects + createSession calls; both succeed.
class _RecordingClient extends SdkApiClient {
  _RecordingClient() : super(host: 'localhost', port: 65441);

  int createCalls = 0;
  final List<String?> createProjectIds = [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    {
      'id': 'proj-alpha',
      'name': 'alpha',
      'mode': 'git',
      'local_path': '/repo/alpha',
      'status': 'active',
    },
    {
      'id': 'proj-beta',
      'name': 'beta',
      'mode': 'local',
      'local_path': '/repo/beta',
      'status': 'active',
    },
  ];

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
    createProjectIds.add(projectId);
    return Session(
      id: 'created-1',
      title: title,
      createdAt: DateTime(2026, 12, 26),
    ).toJson();
  }
}

/// listProjects fails; create is never expected to fire.
class _ProjectsFailClient extends _RecordingClient {
  @override
  Future<List<Map<String, dynamic>>> listProjects() async =>
      throw Exception('connection refused');
}

/// createSession fails with a limiter-shaped error (HTTP 429).
class _Create429Client extends _RecordingClient {
  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    createCalls++;
    createProjectIds.add(projectId);
    throw Exception(
      'DioException [bad response]: rate limit exceeded (HTTP 429)',
    );
  }
}

Future<ProviderContainer> _pumpColumn(
  WidgetTester tester, {
  required SdkApiClient client,
  Project? activeProject,
}) async {
  final container = ProviderContainer(
    overrides: [
      // The menu reads sdkClientProvider directly for the project fetch —
      // override BOTH seams (the notifier's client AND the fetch's).
      sdkClientProvider.overrideWithValue(client),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client,
          websocket: MockWebSocketService(),
        ),
      ),
      if (activeProject != null)
        activeProjectProvider.overrideWith((_) => activeProject),
    ],
  );
  addTearDown(container.dispose);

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

Future<void> _openMenu(WidgetTester tester) async {
  await tester.tap(find.byKey(const ValueKey('session-new')));
  await tester.pumpAndSettle();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('menu opens on press and lists projects + no project on top', (
    tester,
  ) async {
    await _pumpColumn(tester, client: _RecordingClient());
    await _openMenu(tester);

    // The menu is up: `no project` first, then the two stubbed projects
    // by name, in the showMenu overlay (find.byType is exact-runtimeType,
    // so entry counting goes through PopupMenuItem<String>).
    final entries = tester
        .widgetList<PopupMenuEntry<String>>(find.byType(PopupMenuItem<String>))
        .toList();
    expect(
      (entries.first as PopupMenuItem<String>).value,
      kNewSessionNoProject,
    );
    expect(
      find.byWidgetPredicate((w) => w is Text && w.data == 'no project'),
      findsOneWidget,
    );
    expect(entries.length, 3, reason: 'no project + two stubbed projects');
  });

  testWidgets('picking a project calls createSession with that projectId, '
      'activates the session, and never navigates', (tester) async {
    final client = _RecordingClient();
    final container = await _pumpColumn(tester, client: client);
    await _openMenu(tester);

    await tester.tap(find.text('alpha'));
    await tester.pumpAndSettle();

    expect(client.createCalls, 1);
    expect(client.createProjectIds.single, 'proj-alpha');
    final active = container.read(activeSessionProvider);
    expect(active, isNotNull);
    expect(active!.id, 'created-1');
    // No navigation happened: the SessionColumn is still the mounted home
    // (a go_router push would have replaced it — the column's select
    // semantics stay on chat).
    expect(find.byType(SessionColumn), findsOneWidget);
  });

  testWidgets('picking `no project` passes a null projectId', (tester) async {
    final client = _RecordingClient();
    final container = await _pumpColumn(tester, client: client);
    await _openMenu(tester);

    await tester.tap(find.text('no project'));
    await tester.pumpAndSettle();

    expect(client.createCalls, 1);
    expect(client.createProjectIds.single, isNull);
    expect(container.read(activeSessionProvider)!.id, 'created-1');
    expect(find.byType(SessionColumn), findsOneWidget);
  });

  testWidgets('empty project list: the menu shows just `no project`', (
    tester,
  ) async {
    final client = _EmptyProjectsClient();
    await _pumpColumn(tester, client: client);
    await _openMenu(tester);

    final entries = tester
        .widgetList<PopupMenuEntry<String>>(find.byType(PopupMenuItem<String>))
        .toList();
    expect(entries, hasLength(1));
    expect(
      (entries.single as PopupMenuItem<String>).value,
      kNewSessionNoProject,
    );
    expect(find.text('no project'), findsOneWidget);
  });

  testWidgets('project fetch failure: the menu still opens with a visible '
      'error line', (tester) async {
    await _pumpColumn(tester, client: _ProjectsFailClient());
    await _openMenu(tester);

    // `no project` survived (creation stays possible) and the WHY is shown.
    expect(find.text('no project'), findsOneWidget);
    expect(find.textContaining('projects unavailable'), findsOneWidget);
    expect(find.textContaining('connection refused'), findsOneWidget);
  });

  testWidgets('Escape closes the menu without creating anything', (
    tester,
  ) async {
    final client = _RecordingClient();
    await _pumpColumn(tester, client: client);
    await _openMenu(tester);
    expect(find.text('no project'), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();

    expect(find.text('no project'), findsNothing);
    expect(client.createCalls, 0);
  });

  testWidgets('create failure (HTTP 429): visible feedback through the '
      'status message, no active session', (tester) async {
    final client = _Create429Client();
    final container = await _pumpColumn(tester, client: client);
    await _openMenu(tester);

    await tester.tap(find.text('no project'));
    await tester.pumpAndSettle();

    final status = container.read(statusMessageProvider);
    expect(status, isNotNull, reason: 'a 429 must never read as a no-op');
    expect(status, startsWith('create failed:'));
    expect(status, contains('429'));
    expect(container.read(activeSessionProvider), isNull);
    // And the column renders it: it mounts the transient feedback line.
    expect(find.byKey(const ValueKey('transient-status-line')), findsOneWidget);

    // Drain the status-message auto-clear timer.
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('the currently active project is marked in the menu', (
    tester,
  ) async {
    await _pumpColumn(
      tester,
      client: _RecordingClient(),
      activeProject: const Project(id: 'proj-beta', name: 'beta'),
    );
    await _openMenu(tester);

    expect(
      find.byIcon(Icons.check),
      findsOneWidget,
      reason: 'the active project row carries the check mark',
    );
  });
}

/// Stub returning an empty project list (fresh daemon, no projects yet).
class _EmptyProjectsClient extends _RecordingClient {
  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];
}
