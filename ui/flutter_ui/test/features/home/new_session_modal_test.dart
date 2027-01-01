// The session column's `+ new` MODAL browser (owner picks, 2026-12-26;
// mockup 203-modal-browser).
//
// Supersedes the deleted new_session_menu_test.dart (dropdown menu — the
// modal replaced it on 2026-12-26). Pins the modal contract end to end:
//
//   * opens on `+ new` (and only then — no create fires on open),
//   * `auto` is the DEFAULT/TOP pickable and creates with a NULL projectId
//     and null cwd (the daemon's detection path decides),
//   * live search filter + `no projects match` empty state,
//   * `no project` dashed card creates with a null projectId,
//   * `+ new project…` flips to the directory browser: starts at
//     projects.base_dir parsed from the config endpoint (or shows the WHY
//     note), navigates in/out, and selecting calls createSession with the
//     chosen directory as the client CWD — the daemon's session create
//     resolves the CWD through ProjectManager.CreateOrResolve (mint/load).
//
// Idiom: the sessions_new_button_test stubs (SdkApiClient subclass +
// MockWebSocketService). The real Dialog is exercised so the keyboard
// contract (arrows + enter, Escape) is the production path.
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

/// Records listProjects/readdir/getMainConfig/browseDirectories/create calls.
class _RecordingClient extends HermeticSdkClient {
  _RecordingClient() : super(host: 'localhost', port: 65441);

  int createCalls = 0;
  final List<String?> createProjectIds = [];
  final List<String?> createCwds = [];
  List<Map<String, dynamic>> projects = [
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
  List<String> recents = const ['/repo/beta'];
  String? mainConfigContent = '''
{
  // meept main config (json5)
  projects: {
    base_dir: "~/.meept/projects",
  },
}
''';
  Map<String, dynamic> browseHome = {
    'path': '/home/daemon',
    'parent': '/home',
    'entries': [
      {'name': 'projects', 'path': '/home/daemon/projects'},
    ],
  };
  Map<String, dynamic>? browseOverride;
  bool failMainConfig = false;
  bool failListProjects = false;

  @override
  Future<List<Map<String, dynamic>>> listProjects() async {
    if (failListProjects) throw Exception('connection refused');
    return projects;
  }

  @override
  Future<Map<String, dynamic>> readdirProject({String? prefix}) async => {
    'recents': recents,
    'matches': const [],
    'git_roots': const [],
  };

  @override
  Future<MainConfigFile> getMainConfig() async {
    if (failMainConfig) throw Exception('config service unavailable');
    return MainConfigFile(
      path: '/home/daemon/.meept/meept.json5',
      content: mainConfigContent ?? '',
      writable: true,
    );
  }

  @override
  Future<Map<String, dynamic>> browseDirectories({String? path}) async {
    if (browseOverride != null && path == null) return browseOverride!;
    if (path == null) return browseHome;
    if (path == '~/.meept/projects' || path == '/home/daemon/.meept/projects') {
      return {
        'path': '/home/daemon/.meept/projects',
        'parent': '/home/daemon',
        'entries': [
          {'name': 'newrepo', 'path': '/home/daemon/.meept/projects/newrepo'},
          {'name': 'oldrepo', 'path': '/home/daemon/.meept/projects/oldrepo'},
        ],
      };
    }
    if (path == '/home/daemon/.meept/projects/newrepo') {
      return {
        'path': '/home/daemon/.meept/projects/newrepo',
        'parent': '/home/daemon/.meept/projects',
        'entries': const [],
      };
    }
    return {'path': path, 'parent': '/', 'entries': const []};
  }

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
    createCwds.add(cwd);
    return Session(
      id: 'created-$createCalls',
      title: title,
      createdAt: DateTime(2026, 12, 26),
    ).toJson();
  }
}

/// The tilde in base_dir resolves through browseDirectories() (empty path =
/// daemon home, answered with the absolute path). Stub it to a home the
/// config's `~/.meept/projects` expands into.
class _TildeClient extends _RecordingClient {
  @override
  Future<Map<String, dynamic>> browseDirectories({String? path}) async {
    if (path == null) {
      return {'path': '/home/daemon', 'parent': '/home', 'entries': const []};
    }
    if (path == '/home/daemon/.meept/projects') {
      return {
        'path': '/home/daemon/.meept/projects',
        'parent': '/home/daemon',
        'entries': [
          {'name': 'minted', 'path': '/home/daemon/.meept/projects/minted'},
        ],
      };
    }
    return {'path': path, 'parent': '/', 'entries': const []};
  }
}

Future<ProviderContainer> _pumpColumn(
  WidgetTester tester, {
  required SdkApiClient client,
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
    ],
  );
  addTearDown(container.dispose);

  // Default widget-test surface is 266x200 LOGICAL (800x600 @ dpr 3): the
  // modal's lazy ListView would never build rows below the fold. A tall
  // surface keeps every entry in the tree for finders.
  tester.view.physicalSize = const Size(480, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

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

Future<void> _openModal(WidgetTester tester) async {
  await tester.tap(find.byKey(const ValueKey('session-new')));
  await tester.pumpAndSettle();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('modal opens on `+ new` with auto first and no create fired', (
    tester,
  ) async {
    final client = _RecordingClient();
    await _pumpColumn(tester, client: client);
    await _openModal(tester);

    expect(find.text('new session'), findsOneWidget);
    expect(find.byKey(const ValueKey('new-session-auto')), findsOneWidget);
    expect(find.text('auto'), findsOneWidget);
    expect(
      find.text('let meept pick or mint the project'),
      findsOneWidget,
      reason: 'the default explains itself',
    );
    expect(find.text('recommended'), findsOneWidget);
    expect(client.createCalls, 0, reason: 'opening never creates');
  });

  testWidgets('the search filter narrows live and shows the no-match state', (
    tester,
  ) async {
    await _pumpColumn(tester, client: _RecordingClient());
    await _openModal(tester);

    // Type a query matching nothing: auto stays, everything else collapses
    // into the `no projects match` empty state.
    await tester.enterText(find.byType(TextField), 'zzz-none');
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('new-session-no-match')), findsOneWidget);
    expect(find.text('no projects match'), findsOneWidget);
    expect(
      find.byKey(const ValueKey('new-session-project-alpha')),
      findsNothing,
    );

    // Clearing restores the full list.
    await tester.enterText(find.byType(TextField), 'alpha');
    await tester.pumpAndSettle();
    expect(
      find.byKey(const ValueKey('new-session-project-alpha')),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('new-session-no-match')), findsNothing);
  });

  testWidgets('`auto` (Enter on the default highlight) creates with a null '
      'projectId and null cwd', (tester) async {
    final client = _RecordingClient();
    final container = await _pumpColumn(tester, client: client);
    await _openModal(tester);

    // Enter on the initial highlight (auto) creates.
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();

    expect(client.createCalls, 1);
    expect(client.createProjectIds.single, isNull);
    expect(client.createCwds.single, isNull);
    expect(container.read(activeSessionProvider)!.id, 'created-1');
    // Column select semantics: no navigation.
    expect(find.byType(SessionColumn), findsOneWidget);
  });

  testWidgets('`no project` card creates with a null projectId', (
    tester,
  ) async {
    final client = _RecordingClient();
    await _pumpColumn(tester, client: client);
    await _openModal(tester);

    await tester.tap(find.byKey(const ValueKey('new-session-no-project')));
    await tester.pumpAndSettle();

    expect(client.createCalls, 1);
    expect(client.createProjectIds.single, isNull);
    expect(client.createCwds.single, isNull);
  });

  testWidgets('picking a project passes its projectId', (tester) async {
    final client = _RecordingClient();
    await _pumpColumn(tester, client: client);
    await _openModal(tester);

    await tester.tap(find.byKey(const ValueKey('new-session-project-alpha')));
    await tester.pumpAndSettle();

    expect(client.createCalls, 1);
    expect(client.createProjectIds.single, 'proj-alpha');
    expect(client.createCwds.single, isNull);
  });

  testWidgets('project fetch failure still opens the modal with the error '
      'visible', (tester) async {
    final client = _RecordingClient()..failListProjects = true;
    await _pumpColumn(tester, client: client);
    await _openModal(tester);

    expect(find.textContaining('projects unavailable'), findsOneWidget);
    expect(find.textContaining('connection refused'), findsOneWidget);
    // auto survives (creation stays possible).
    expect(find.byKey(const ValueKey('new-session-auto')), findsOneWidget);
  });

  testWidgets('Escape closes the modal without creating anything', (
    tester,
  ) async {
    final client = _RecordingClient();
    await _pumpColumn(tester, client: client);
    await _openModal(tester);
    expect(find.text('new session'), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();

    expect(find.text('new session'), findsNothing);
    expect(client.createCalls, 0);
  });

  group('directory browser (+ new project…)', () {
    testWidgets('opens from projects.base_dir parsed out of the config, '
        'navigates in/out, and creates with the selected directory as cwd', (
      tester,
    ) async {
      final client = _RecordingClient();
      await _pumpColumn(tester, client: client);
      await _openModal(tester);

      await tester.tap(find.byKey(const ValueKey('new-session-new-project')));
      await tester.pumpAndSettle();

      // base_dir `~/.meept/projects` expanded to the daemon home (the
      // shared pane's note key is `browser-basedir-note`).
      expect(
        find.byKey(const ValueKey('browse-entry-newrepo')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('browse-entry-oldrepo')),
        findsOneWidget,
      );

      // Into a directory, then back out via the parent link.
      await tester.tap(find.byKey(const ValueKey('browse-entry-newrepo')));
      await tester.pumpAndSettle();
      expect(find.text('no subdirectories'), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('browse-parent')));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('browse-entry-newrepo')),
        findsOneWidget,
      );

      // Select this directory: createSession carries the PATH as the client
      // CWD (the daemon's CreateOrResolve mints/loads the project from it)
      // and NO projectId.
      await tester.tap(find.byKey(const ValueKey('browse-use-directory')));
      await tester.pumpAndSettle();

      expect(client.createCalls, 1);
      expect(client.createProjectIds.single, isNull);
      expect(client.createCwds.single, '/home/daemon/.meept/projects');
    });

    testWidgets('the config endpoint failing degrades to the daemon home '
        'with the WHY note', (tester) async {
      final client = _RecordingClient()..failMainConfig = true;
      await _pumpColumn(tester, client: client);
      await _openModal(tester);

      await tester.tap(find.byKey(const ValueKey('new-session-new-project')));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('browser-basedir-note')),
        findsOneWidget,
      );
      expect(
        find.textContaining('projects.base_dir unavailable'),
        findsOneWidget,
      );
      // Still browsable: the daemon-home listing rendered.
      expect(
        find.byKey(const ValueKey('browse-entry-projects')),
        findsOneWidget,
      );
    });

    testWidgets('a tilde base_dir resolves through the daemon home answer', (
      tester,
    ) async {
      final client = _TildeClient();
      await _pumpColumn(tester, client: client);
      await _openModal(tester);

      await tester.tap(find.byKey(const ValueKey('new-session-new-project')));
      await tester.pumpAndSettle();

      expect(find.byKey(const ValueKey('browse-entry-minted')), findsOneWidget);
    });

    testWidgets('create failure (429-shaped) surfaces through the status '
        'message', (tester) async {
      final client = _FailingCreateClient();
      final container = await _pumpColumn(tester, client: client);
      await _openModal(tester);

      await tester.tap(find.byKey(const ValueKey('new-session-auto')));
      await tester.pumpAndSettle();

      final status = container.read(statusMessageProvider);
      expect(status, startsWith('create failed:'));
      expect(status, contains('429'));
      expect(container.read(activeSessionProvider), isNull);
      // Drain the status auto-clear Timer (fires at 2.5 s against the
      // container-backed reader — safe after the modal unmounted).
      await tester.pump(const Duration(seconds: 3));
    });
  });
}

/// createSession fails with a limiter-shaped error (HTTP 429).
class _FailingCreateClient extends _RecordingClient {
  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    createCalls++;
    createProjectIds.add(projectId);
    createCwds.add(cwd);
    throw Exception(
      'DioException [bad response]: rate limit exceeded (HTTP 429)',
    );
  }
}
