// Project rebind + mkdir GUI wiring (owner spec, 2026-12-26).
//
// Closes the two GUI-credited gaps against the daemon's new endpoints:
//
//   * POST /api/v1/projects/{id}/rebind (SdkApiClient.rebindProject) —
//     the project info dialog's `change directory...` action opens the
//     shared DirectoryBrowserPane and calls the client method with the
//     selection; success pops the dialog, failure renders inline.
//   * POST /api/v1/projects/mkdir (SdkApiClient.createDirectoryUnderProjects)
//     — the browser pane's optional create-folder input; daemon-side
//     containment, idempotent.
//
// Idiom: the sessions_new_button_test stubs (SdkApiClient subclass +
// MockWebSocketService). The real dialogs are exercised so the production
// wiring is what's under test.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/directory_browser_pane.dart';
import 'package:meept_ui/features/home/widgets/project_info_dialog.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

/// Records rebind/mkdir/browse/config calls (stub-subclass idiom).
class _RecordingClient extends HermeticSdkClient {
  _RecordingClient() : super(host: 'localhost', port: 65441);

  final rebindCalls = <({String projectId, String path})>[];
  final mkdirCalls = <String>[];
  final browsePaths = <String?>[];
  bool failRebind = false;
  bool failMkdir = false;

  Map<String, dynamic> browseFor(String? path) {
    browsePaths.add(path);
    if (path == null) {
      // tilde expansion probe = daemon home.
      return {'path': '/home/daemon', 'parent': '/home', 'entries': const []};
    }
    if (path == '/home/daemon/.meept/projects' || path == '~/.meept/projects') {
      return {
        'path': '/home/daemon/.meept/projects',
        'parent': '/home/daemon',
        'entries': [
          {'name': 'alpha', 'path': '/home/daemon/.meept/projects/alpha'},
        ],
      };
    }
    return {'path': path, 'parent': '/', 'entries': const []};
  }

  @override
  Future<Map<String, dynamic>> rebindProject({
    required String projectId,
    required String path,
  }) async {
    rebindCalls.add((projectId: projectId, path: path));
    if (failRebind) {
      throw Exception(
        'project "p1" has sessions with live work bound — unbind or wait '
        'for them to go idle before rebinding',
      );
    }
    return {
      'status': 'rebound',
      'id': projectId,
      'name': 'alpha',
      'local_path': path,
    };
  }

  @override
  Future<Map<String, dynamic>> createDirectoryUnderProjects({
    required String path,
  }) async {
    mkdirCalls.add(path);
    if (failMkdir) {
      throw Exception('path "../escape" escapes projects.base_dir');
    }
    return {'status': 'created', 'path': '/base/$path'};
  }

  @override
  Future<Map<String, dynamic>> browseDirectories({String? path}) async =>
      browseFor(path);

  @override
  Future<MainConfigFile> getMainConfig() async => const MainConfigFile(
    path: '/home/daemon/.meept/meept.json5',
    content: '''
{
  // meept main config (json5)
  projects: {
    base_dir: "~/.meept/projects",
  },
}
''',
    writable: true,
  );

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    {
      'id': 'p1',
      'name': 'alpha',
      'mode': 'git',
      'local_path': '/home/daemon/.meept/projects/alpha',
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
  }) async => Session(
    id: 'created-1',
    title: title,
    createdAt: DateTime(2026, 12, 26),
  ).toJson();
}

Future<ProviderContainer> _pumpHost(
  WidgetTester tester, {
  required SdkApiClient client,
  required Widget child,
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

  tester.view.physicalSize = const Size(480, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(home: Scaffold(body: child)),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('SdkApiClient rebind/mkdir client methods', () {
    testWidgets('rebindProject POSTs the rebind endpoint and unwraps the '
        'result', (tester) async {
      final client = _RecordingClient();
      await _pumpHost(tester, client: client, child: const SizedBox());

      final result = await client.rebindProject(
        projectId: 'p1',
        path: '/elsewhere',
      );
      expect(result['status'], 'rebound');
      expect(result['local_path'], '/elsewhere');
      expect(client.rebindCalls.single.projectId, 'p1');
      expect(client.rebindCalls.single.path, '/elsewhere');
    });

    testWidgets('createDirectoryUnderProjects POSTs the mkdir endpoint', (
      tester,
    ) async {
      final client = _RecordingClient();
      await _pumpHost(tester, client: client, child: const SizedBox());

      final result = await client.createDirectoryUnderProjects(path: 'new');
      expect(result['status'], 'created');
      expect(client.mkdirCalls.single, 'new');
    });
  });

  group('browser pane create-folder flow', () {
    testWidgets('the pane starts at projects.base_dir and the create-folder '
        'input calls mkdir then refreshes', (tester) async {
      final client = _RecordingClient();
      await _pumpHost(
        tester,
        client: client,
        child: const DirectoryBrowserPane(allowCreateFolder: true),
      );
      await tester.pumpAndSettle();

      // Started at the tilde-expanded base dir.
      expect(client.browsePaths, contains('/home/daemon/.meept/projects'));
      expect(find.byKey(const ValueKey('browse-entry-alpha')), findsOneWidget);

      // Create-folder input visible (browser spec) and wired.
      await tester.enterText(
        find.byKey(const ValueKey('browser-mkdir-input')),
        'newdir',
      );
      await tester.tap(find.byKey(const ValueKey('browser-mkdir-create')));
      await tester.pumpAndSettle();

      expect(client.mkdirCalls.single, 'newdir');
      // Refresh re-lists the current directory after creation.
      expect(
        client.browsePaths.where((p) => p == '/home/daemon/.meept/projects'),
        hasLength(2),
        reason: 'the pane refreshes the listing after mkdir',
      );
    });

    testWidgets('mkdir failure renders the error inline (daemon containment '
        'refusal surfaces, not swallowed)', (tester) async {
      final client = _RecordingClient()..failMkdir = true;
      await _pumpHost(
        tester,
        client: client,
        child: const DirectoryBrowserPane(allowCreateFolder: true),
      );
      await tester.pumpAndSettle();

      await tester.enterText(
        find.byKey(const ValueKey('browser-mkdir-input')),
        '../escape',
      );
      await tester.tap(find.byKey(const ValueKey('browser-mkdir-create')));
      await tester.pumpAndSettle();

      expect(find.textContaining('escapes projects.base_dir'), findsOneWidget);
    });

    testWidgets('without allowCreateFolder the input is absent '
        '(the new-session browser keeps the select-only shape)', (
      tester,
    ) async {
      final client = _RecordingClient();
      await _pumpHost(
        tester,
        client: client,
        child: const DirectoryBrowserPane(),
      );
      await tester.pumpAndSettle();

      expect(find.byKey(const ValueKey('browser-mkdir-input')), findsNothing);
      expect(
        find.byKey(const ValueKey('browse-use-directory')),
        findsOneWidget,
      );
    });

    testWidgets('`use this directory` resolves the selection', (tester) async {
      final client = _RecordingClient();
      String? selected;
      await _pumpHost(
        tester,
        client: client,
        child: Builder(
          builder: (context) => ElevatedButton(
            onPressed: () => unawaited(
              showDialog<String>(
                context: context,
                builder: (_) => Dialog(
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 460),
                    child: const DirectoryBrowserPane(allowCreateFolder: true),
                  ),
                ),
              ).then((v) => selected = v),
            ),
            child: const Text('open'),
          ),
        ),
      );

      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('browse-use-directory')));
      await tester.pumpAndSettle();

      expect(selected, '/home/daemon/.meept/projects');
    });
  });

  group('project info dialog change-directory flow', () {
    testWidgets('`change directory...` opens the browser, a selection calls '
        'rebind and closes the dialog', (tester) async {
      final client = _RecordingClient();
      await _pumpHost(
        tester,
        client: client,
        child: Builder(
          builder: (context) => ElevatedButton(
            onPressed: () => unawaited(
              showProjectInfoDialog(
                context,
                groupName: 'alpha',
                projectKey: 'p1',
                project: const Project(
                  id: 'p1',
                  name: 'alpha',
                  localPath: '/home/daemon/.meept/projects/alpha',
                ),
                sessions: const [],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      );

      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('project-info-change-directory')),
        findsOneWidget,
      );

      await tester.tap(
        find.byKey(const ValueKey('project-info-change-directory')),
      );
      await tester.pumpAndSettle();

      // The shared browser pane opened (same widget the new-session modal
      // browse mode uses).
      expect(
        find.byKey(const ValueKey('browse-use-directory')),
        findsOneWidget,
      );

      await tester.tap(find.byKey(const ValueKey('browse-use-directory')));
      await tester.pumpAndSettle();

      expect(client.rebindCalls.single.projectId, 'p1');
      // The browser opened seeded at the project's current path, so the
      // selection IS the current dir when nothing was navigated.
      expect(
        client.rebindCalls.single.path,
        '/home/daemon/.meept/projects/alpha',
      );
      // Success closes the project info dialog.
      expect(
        find.byKey(const ValueKey('project-info-change-directory')),
        findsNothing,
      );
    });

    testWidgets('a rebind refusal (live work bound) surfaces inline and '
        'keeps the dialog open', (tester) async {
      final client = _RecordingClient()..failRebind = true;
      await _pumpHost(
        tester,
        client: client,
        child: Builder(
          builder: (context) => ElevatedButton(
            onPressed: () => unawaited(
              showProjectInfoDialog(
                context,
                groupName: 'alpha',
                projectKey: 'p1',
                project: const Project(
                  id: 'p1',
                  name: 'alpha',
                  localPath: '/home/daemon/.meept/projects/alpha',
                ),
                sessions: const [],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      );

      await tester.tap(find.text('open'));
      await tester.pumpAndSettle();
      await tester.tap(
        find.byKey(const ValueKey('project-info-change-directory')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('browse-use-directory')));
      await tester.pumpAndSettle();

      expect(client.rebindCalls, hasLength(1));
      // The daemon's refusal text rides through to the dialog.
      expect(
        find.byKey(const ValueKey('project-info-rebind-error')),
        findsOneWidget,
      );
      expect(find.textContaining('live work bound'), findsOneWidget);
      // Dialog stayed open for another attempt.
      expect(
        find.byKey(const ValueKey('project-info-change-directory')),
        findsOneWidget,
      );
    });
  });
}
