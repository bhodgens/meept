// Issue #281 — the conversation header's branch chip must render REAL data.
//
// The chip renders the git branch of the project bound to the active
// session. A Session record carries no branch (the daemon stores
// `project_id` only), so the chip reads the same production feed the status
// bar's project part uses: session.projectId -> projectStatusProvider ->
// GET /api/v1/projects + GET /api/v1/projects/{id}/status.
//
// Nothing here stubs a provider: the real provider graph runs against the
// in-process StubDaemon over real HTTP, so a chip on screen means the wired
// path resolved a branch end to end.
//
//   * bound session + git project with a branch -> chip shows that branch,
//     lowercased
//   * session cleared (unbound)                  -> no chip
//   * git project reporting an empty branch      -> no chip
//   * status endpoint down (404)                  -> no chip
//   * an ACTIVE GLOBAL project must NOT create a chip for an UNBOUND session
//     (the chip is session-scoped, never "whichever project sorts first")
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/chat/chat_view.dart';
import 'package:meept_ui/models/api_models.dart' show Session;
import 'package:meept_ui/providers/providers.dart'
    show
        activeSessionProvider,
        chatProvider,
        currentProjectProvider,
        projectStatusProvider;

import 'pump_app.dart';
import 'stub_daemon.dart';

Key k(String name) => ValueKey(name);

/// The session id every stub-daemon flow answers for.
const String _sessionId = 'e2e-session';

/// A project row in the daemon's project.Project wire shape.
Map<String, dynamic> _project({
  String id = 'p1',
  String mode = 'git',
  String branch = 'main',
  String status = 'active',
}) => {
  'id': id,
  'name': 'meept',
  'mode': mode,
  'branch': branch,
  'local_path': '/work/meept',
  'status': status,
};

Session _session({String? projectId, String? projectPath}) => Session(
  id: _sessionId,
  title: 'branch chip',
  createdAt: DateTime.utc(2026, 12, 19, 10),
  lastActivity: DateTime.utc(2026, 12, 19, 10, 20),
  projectId: projectId,
  projectPath: projectPath,
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late StubDaemon daemon;

  setUp(() async {
    daemon = await StubDaemon.start();
    addTearDown(() async => daemon.dispose());
  });

  /// Wait (on the real event loop) for the providers the header depends on:
  /// the chat history page and, when the session is bound, its project status.
  Future<void> awaitRealReads(ProviderContainer container) async {
    final projectId = container.read(activeSessionProvider)?.projectId ?? '';
    final deadline = DateTime.now().add(const Duration(seconds: 10));
    while (DateTime.now().isBefore(deadline)) {
      final chatSettled = !container.read(chatProvider(_sessionId)).isLoading;
      var projectSettled = true;
      if (projectId.isNotEmpty) {
        final status = container.read(projectStatusProvider(projectId));
        projectSettled = status.hasValue || status.hasError;
      }
      if (chatSettled && projectSettled) break;
      await Future<void>.delayed(const Duration(milliseconds: 10));
    }
    // Thread list / client-config reads run beside them; give them the same
    // window so the next frame renders a resolved tree.
    await Future<void>.delayed(const Duration(milliseconds: 50));
  }

  /// Let the REAL HTTP reads the chat surface fires on first build land, then
  /// render one frame. Under the widget-test fake clock dio responses never
  /// arrive (their timeout Timers stay pending and fail teardown), so the
  /// pump happens inside runAsync — the same discipline
  /// gui_conversation_test.dart uses.
  Future<ProviderContainer> pumpChat(
    WidgetTester tester,
    Session session,
  ) async {
    final container = ProviderContainer(
      overrides: [
        ...stubOverrides(daemon),
        activeSessionProvider.overrideWith((ref) => session),
      ],
    );
    addTearDown(container.dispose);

    await tester.runAsync(() async {
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(
            home: Scaffold(body: ChatView(sessionId: _sessionId)),
          ),
        ),
      );
      await awaitRealReads(container);
    });
    await tester.pump();
    return container;
  }

  final chip = find.byKey(k('chat-header-branch'));

  group('chat header branch chip (#281)', () {
    testWidgets(
      'TestChipShowsBoundProjectBranch: a session bound to a git project '
      'renders that project branch, lowercased',
      (tester) async {
        daemon.enqueueProjectList([_project(branch: 'main')]);
        daemon.enqueueProjectStatus('p1', {
          'branch': 'Feature/GUI-Chip',
          'dirty': false,
          'ahead': 0,
          'behind': 0,
          'modified_files': 0,
        });

        await pumpChat(tester, _session(projectId: 'p1'));

        expect(chip, findsOneWidget, reason: 'bound session must show a chip');
        expect(
          find.text('feature/gui-chip'),
          findsOneWidget,
          reason: 'the chip shows the project status branch, lowercased',
        );
      },
    );

    testWidgets(
      'TestChipDisappearsWhenSessionUnbound: clearing the session project '
      'removes the chip — no placeholder, no empty chip',
      (tester) async {
        daemon.enqueueProjectList([_project(branch: 'main')]);
        daemon.enqueueProjectStatus('p1', {'branch': 'main', 'dirty': false});

        final container = await pumpChat(tester, _session(projectId: 'p1'));
        expect(chip, findsOneWidget);

        // Clear the session's project binding on the SAME provider graph.
        await tester.runAsync(() async {
          container.read(activeSessionProvider.notifier).state = _session();
          await Future<void>.delayed(const Duration(milliseconds: 50));
        });
        await tester.pump();

        expect(
          chip,
          findsNothing,
          reason: 'an unbound session renders no branch chip at all',
        );
      },
    );

    testWidgets(
      'TestChipHiddenWithoutBranch: a git project reporting an empty branch '
      'renders no chip',
      (tester) async {
        daemon.enqueueProjectList([_project(branch: '')]);
        daemon.enqueueProjectStatus('p1', {'branch': '', 'dirty': false});

        await pumpChat(tester, _session(projectId: 'p1'));

        expect(chip, findsNothing);
      },
    );

    testWidgets(
      'TestChipHiddenWhenStatusUnavailable: a failing status read degrades to '
      'no chip instead of a placeholder',
      (tester) async {
        // Project list resolves, but no status was scripted for p1: the stub
        // answers 404, exactly like a daemon whose project vanished.
        daemon.enqueueProjectList([_project(branch: 'main')]);

        await pumpChat(tester, _session(projectId: 'p1'));

        expect(chip, findsNothing);
      },
    );

    testWidgets(
      'TestChipIsSessionScoped: an unbound session shows no chip even while a '
      'globally-active project carries a branch',
      (tester) async {
        daemon.enqueueProjectList([_project(branch: 'main')]);
        daemon.enqueueProjectStatus('p1', {'branch': 'main', 'dirty': false});

        final container = await pumpChat(tester, _session());

        // Populate the global active-project feed through its real notifier —
        // the same call gui_shell makes on connect.
        await tester.runAsync(() async {
          await container.read(currentProjectProvider.notifier).refresh();
          await Future<void>.delayed(const Duration(milliseconds: 50));
        });
        await tester.pump();

        expect(
          container.read(currentProjectProvider).branch,
          'main',
          reason: 'the global feed is genuinely populated with a branch',
        );
        expect(
          chip,
          findsNothing,
          reason:
              'the header must name THIS session project, never the first '
              'active project in the daemon list',
        );
      },
    );
  });
}
