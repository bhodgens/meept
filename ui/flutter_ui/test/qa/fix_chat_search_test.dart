// Fixwave 22 regression tests for GitHub issues #337, #338 and #356.
//
// #337 chat: an in-flight agent turn exposes a visible stop affordance in
//      the pinned 44x44 composer control, routed through ChatNotifier.stopTurn
//      (the same path Escape uses).
// #338 chat: image-only submit sends `(image attached)` as the message plus
//      only image_url parts; the daemon's chat.submit requires a non-empty
//      `message` field, which that fallback satisfies. Pins the parts payload.
// #356 search: task/plan result taps select the matching item in
//      activeTaskProvider / selectedPlanIdProvider before navigating.

import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/features/chat/chat_input.dart';
import 'package:meept_ui/features/plans/plans_tab.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/features/tasks/tasks_section.dart';
import 'package:meept_ui/features/tasks/tasks_selection.dart'
    show activeTaskProvider;
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/plans_surface_providers.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../mocks/mock_websocket_service.dart';
import '../mocks/fake_tts_notifier.dart';
import '../support/hermetic_sdk_client.dart';

/// Pump a bounded number of frames: ChatInput runs an infinite blink
/// animation, so pumpAndSettle would time out.
Future<void> _pumpBounded(WidgetTester tester, {int frames = 6}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

// ---------------------------------------------------------------------
// Chat harness
// ---------------------------------------------------------------------

class _ChatSdkClient extends HermeticSdkClient {
  _ChatSdkClient() : super(host: 'localhost', port: 65451);

  final List<String> steers = <String>[];
  final List<String> uploads = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => [];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<List<Map<String, dynamic>>> listCustomCommands() async => [];

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async =>
      [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => [];

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async => (messages: <Map<String, dynamic>>[], total: 0);

  @override
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async {
    steers.add(message);
    return <String, dynamic>{'status': 'accepted'};
  }

  @override
  Future<Map<String, dynamic>> generateSessionDescription({
    required String sessionId,
    required String firstMessage,
    String projectName = '',
  }) async => {'name': 'test', 'description': 'test session'};

  @override
  Future<Map<String, dynamic>> uploadFile(
    Uint8List bytes,
    String filename,
    String mimeType,
  ) async {
    uploads.add(filename);
    return {
      'uploads': [
        {'id': 'upload-123', 'mime_type': mimeType, 'size_bytes': bytes.length},
      ],
    };
  }
}

class _ConnectedChatWebSocket extends WebSocketService {
  _ConnectedChatWebSocket() : super(host: 'localhost', port: 65451);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => true;

  @override
  Stream<Map<String, dynamic>> subscribeToChat(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToAgentProgress(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToTurnTerminal(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToSessionTitles() =>
      const Stream.empty();
}

/// Chat notifier with no load/send network traffic. Inherited stopTurn ->
/// sendSteer remains real so the stop path is observable through the SDK stub.
class _TestChatNotifier extends ChatNotifier {
  _TestChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {}

  @override
  Future<void> sendMessage({
    required String sessionId,
    required String text,
    String? agentId,
  }) async {}
}

/// Records multimodal sends (image-only contract pin for #338).
class _RecordingPartsChatNotifier extends _TestChatNotifier {
  _RecordingPartsChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  final List<({String text, List<Map<String, dynamic>> parts})> partSends = [];

  @override
  Future<void> sendMessageWithParts({
    required String sessionId,
    required String text,
    required List<Map<String, dynamic>> parts,
    String? agentId,
  }) async {
    partSends.add((text: text, parts: parts));
  }
}

Future<ProviderContainer> _pumpChat(
  WidgetTester tester, {
  required _ChatSdkClient sdk,
  required _TestChatNotifier Function() buildNotifier,
  required ChatState state,
  String sessionId = 'fix-session',
}) async {
  final ws = _ConnectedChatWebSocket();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(sdk),
      websocketProvider.overrideWithValue(ws),
      chatProvider(sessionId).overrideWith((ref) => buildNotifier()),
      agentProvider.overrideWith(
        (ref) => AgentNotifier(sdkClient: sdk)..state = const AgentState(),
      ),
      activeAgentProvider.overrideWith((_) => null),
    ],
  );
  addTearDown(container.dispose);
  container.read(chatProvider(sessionId).notifier).state = state;

  tester.view.physicalSize = const Size(1400, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: Scaffold(body: ChatInput(sessionId: sessionId)),
      ),
    ),
  );
  await _pumpBounded(tester);
  return container;
}

// ---------------------------------------------------------------------
// Search -> tasks/plans harness
// ---------------------------------------------------------------------

class _SearchRouteSdkClient extends HermeticSdkClient {
  _SearchRouteSdkClient({
    required this.results,
    required this.tasks,
    required this.plans,
    this.plansByProject,
    this.projects,
  }) : super(host: 'localhost', port: 65452);

  final List<SearchResultItem> results;
  final List<Map<String, dynamic>> tasks;
  final List<Map<String, dynamic>> plans;
  final Map<String, List<Map<String, dynamic>>>? plansByProject;
  final List<Map<String, dynamic>>? projects;

  @override
  Future<SemanticSearchResults> searchSemantic({
    required String query,
    SearchScope scope = SearchScope.all,
    int limit = 20,
    String? mode,
  }) async =>
      SemanticSearchResults(results: results, mode: 'semantic', err: '');

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => tasks;

  @override
  Future<Map<String, dynamic>> getTask(String id) async =>
      tasks.firstWhere((t) => t['id'] == id, orElse: () => tasks.first);

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async => [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async =>
      projects ??
      const [
        {'id': 'proj-a', 'name': 'meept', 'status': 'active', 'mode': 'local'},
      ];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    final map = plansByProject;
    if (map != null) {
      return map[projectId ?? ''] ?? const <Map<String, dynamic>>[];
    }
    return plans;
  }

  @override
  Future<Map<String, dynamic>> getPlan(String id) async {
    final all = <Map<String, dynamic>>[
      ...plans,
      if (plansByProject != null)
        for (final list in plansByProject!.values) ...list,
    ];
    return all.firstWhere(
      (p) => p['id'] == id,
      orElse: () => all.isEmpty
          ? {'id': id, 'title': '', 'project_id': 'proj-a'}
          : all.first,
    );
  }

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async => null;
}

Map<String, dynamic> _taskJson({
  String id = 'task-42',
  String title = 'Target Task',
}) => {
  'id': id,
  'name': title,
  'description': 'the target task body',
  'state': 'pending',
  'created_at': DateTime.utc(2026, 12, 27).toIso8601String(),
  // The rail Tasks section is project-scoped: without a project_dir the task
  // cannot be attributed (and the section rightly hides it).
  'project_dir': '/tmp/proj-a',
};

Map<String, dynamic> _planJson({
  String id = 'plan-7',
  String title = 'Target Plan',
  String projectId = 'proj-a',
}) => {
  'id': id,
  'title': title,
  'description': 'the target plan body',
  'project_id': projectId,
  'state': 'executing',
  'created_at': DateTime.utc(2026, 12, 20).toIso8601String(),
  'updated_at': DateTime.utc(2026, 12, 26).toIso8601String(),
  'phases': <Map<String, dynamic>>[],
};

Future<({ProviderContainer container, GoRouter router})> _pumpSearchRoutes(
  WidgetTester tester,
  _SearchRouteSdkClient client,
) async {
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      websocketProvider.overrideWithValue(MockWebSocketService()),
      activeSessionProvider.overrideWith((ref) => null),
      activeProjectProvider.overrideWith(
        (ref) => const Project(
          id: 'proj-a',
          name: 'proj-a',
          localPath: '/tmp/proj-a',
        ),
      ),
    ],
  );
  addTearDown(container.dispose);

  final router = GoRouter(
    initialLocation: '/',
    routes: [
      GoRoute(
        path: '/',
        builder: (context, state) => const Scaffold(body: SearchPanel()),
      ),
      GoRoute(
        path: '/tasks',
        builder: (context, state) =>
            const Scaffold(body: TasksSection(key: ValueKey('route-tasks'))),
      ),
      GoRoute(
        path: '/plans',
        builder: (context, state) =>
            const Scaffold(body: PlansTab(key: ValueKey('route-plans'))),
      ),
    ],
  );
  addTearDown(router.dispose);

  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump(const Duration(milliseconds: 50));
  return (container: container, router: router);
}

Future<void> _runSearch(WidgetTester tester, String query) async {
  await tester.enterText(find.byType(TextField).first, query);
  await tester.pump(const Duration(milliseconds: 350));
  await tester.pump(const Duration(milliseconds: 50));
}

void main() {
  group('#337 chat composer stop affordance', () {
    const sessionId = 'fix-session';

    testWidgets(
      'in-flight turn shows a 44x44 stop control that stops via stopTurn',
      (tester) async {
        final handle = tester.ensureSemantics();
        final sdk = _ChatSdkClient();
        final container = await _pumpChat(
          tester,
          sdk: sdk,
          sessionId: sessionId,
          buildNotifier: () => _TestChatNotifier(
            sdkClient: sdk,
            websocket: _ConnectedChatWebSocket(),
            ttsNotifier: FakeTtsNotifier(),
            sessionId: sessionId,
          ),
          state: ChatState(
            messages: [
              ChatMessage(
                id: 'seed-1',
                role: 'user',
                content: 'do the thing',
                timestamp: DateTime(2026, 12, 27),
              ),
            ],
            isAgentProcessing: true,
          ),
        );

        // Pinned composer geometry is preserved: the same 44x44 box is reused.
        final sendBox = find.byKey(const ValueKey('composer-send'));
        expect(tester.getSize(sendBox), const Size(44, 44));
        expect(find.byIcon(Icons.stop), findsOneWidget);
        expect(find.byIcon(Icons.arrow_upward), findsNothing);
        expect(find.bySemanticsLabel('stop turn'), findsOneWidget);

        await tester.tap(sendBox);
        await _pumpBounded(tester);

        expect(sdk.steers, ['/stop']);
        final notices = container
            .read(chatProvider(sessionId))
            .messages
            .where((m) => m.role == ChatMessage.noticeRole)
            .map((m) => m.content)
            .toList();
        expect(notices, ['turn cancelled']);

        // Turn end returns the same box to the send arrow.
        container.read(chatProvider(sessionId).notifier).state = container
            .read(chatProvider(sessionId))
            .copyWith(isAgentProcessing: false);
        await _pumpBounded(tester);
        expect(tester.getSize(sendBox), const Size(44, 44));
        expect(find.byIcon(Icons.arrow_upward), findsOneWidget);
        expect(find.byIcon(Icons.stop), findsNothing);
        handle.dispose();
      },
    );
  });

  group('#338 image-only submit contract', () {
    const sessionId = 'fix-session';

    testWidgets(
      'image-only send keeps a non-empty message and emits only image_url parts',
      (tester) async {
        final dir = Directory.systemTemp.createTempSync('meept_fix22_');
        addTearDown(() {
          if (dir.existsSync()) dir.deleteSync(recursive: true);
        });
        final image = File('${dir.path}/shot.png')
          ..writeAsBytesSync(const [137, 80, 78, 71]);

        final sdk = _ChatSdkClient();
        final notifier = _RecordingPartsChatNotifier(
          sdkClient: sdk,
          websocket: _ConnectedChatWebSocket(),
          ttsNotifier: FakeTtsNotifier(),
          sessionId: sessionId,
        );
        await _pumpChat(
          tester,
          sdk: sdk,
          sessionId: sessionId,
          buildNotifier: () => notifier,
          state: const ChatState(),
        );

        // A 3-line paste containing an absolute image path triggers the
        // composer's image upload path. File IO needs the real event loop.
        await tester.runAsync(() async {
          await tester.enterText(
            find.byType(TextField),
            '${image.path}\nline two\nline three',
          );
          await Future<void>.delayed(const Duration(milliseconds: 100));
        });
        await _pumpBounded(tester);
        expect(sdk.uploads, ['shot.png']);
        expect(find.text('[shot.png]'), findsOneWidget);

        // Clear the draft text so only the attachment remains: image-only send.
        await tester.enterText(find.byType(TextField), '');
        await _pumpBounded(tester);
        expect(find.text('[shot.png]'), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('composer-send')));
        await _pumpBounded(tester);

        expect(notifier.partSends, hasLength(1));
        final send = notifier.partSends.single;
        // The daemon's chat.submit (internal/rpc/chat_submit.go buildAck)
        // rejects an empty `message`; `(image attached)` keeps it valid.
        expect(send.text, '(image attached)');
        expect(send.text.trim(), isNotEmpty);
        // No text part is emitted for a pure image send; only image_url.
        expect(send.parts, [
          {
            'type': 'image_url',
            'image_url': {'url': 'file://upload-123'},
          },
        ]);
      },
    );
  });

  group('#356 search result selection', () {
    testWidgets('task result tap selects the matching task before /tasks', (
      tester,
    ) async {
      final client = _SearchRouteSdkClient(
        results: const [
          SearchResultItem(
            type: SearchResultType.task,
            id: 'task-42',
            title: 'target task',
          ),
        ],
        tasks: [_taskJson()],
        plans: const [],
      );
      final env = await _pumpSearchRoutes(tester, client);
      // The rail section CONSUMES taskProvider (the shell owns the load), so
      // seed it before the navigation under test.
      await env.container.read(taskProvider.notifier).loadTasks();

      await _runSearch(tester, 'target');
      expect(find.text('target task'), findsOneWidget);

      await tester.tap(find.text('target task'));
      // No pumpAndSettle: the section's local duration ticker repaints every
      // second while a non-terminal row is on screen.
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));

      expect(env.router.state.uri.path, '/tasks');
      // B-19 (2026-12-31): activeTaskProvider is a one-shot seam — the tasks
      // section consumes it and clears it in a post-frame callback, so the
      // selection is proven by the inspector render below, not by the seam.
      expect(env.container.read(activeTaskProvider), isNull);
      expect(find.byKey(const ValueKey('route-tasks')), findsOneWidget);
      // The detail pane adopts the seam's selection and opens on the task.
      expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
      expect(find.text('target task'), findsWidgets);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    });

    testWidgets('plan result tap selects the matching plan before /plans', (
      tester,
    ) async {
      final client = _SearchRouteSdkClient(
        results: const [
          SearchResultItem(
            type: SearchResultType.plan,
            id: 'plan-7',
            title: 'target plan',
          ),
        ],
        tasks: const [],
        plans: [_planJson()],
      );
      final env = await _pumpSearchRoutes(tester, client);

      await _runSearch(tester, 'target');
      expect(find.text('target plan'), findsOneWidget);

      await tester.tap(find.text('target plan'));
      await tester.pumpAndSettle();
      await tester.pump(const Duration(milliseconds: 100));

      expect(env.router.state.uri.path, '/plans');
      expect(env.container.read(selectedPlanIdProvider), 'plan-7');
      expect(find.byKey(const ValueKey('route-plans')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('plans-row-plan-7-c0')),
        findsOneWidget,
        reason: 'the selected plan row must be rendered and highlighted',
      );
      // The detail pane shows the selected plan title.
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('plans-detail-pane')),
          matching: find.text('target plan'),
        ),
        findsWidgets,
      );
    });

    testWidgets(
      'cross-project plan result switches the plans project before selection',
      (tester) async {
        final client = _SearchRouteSdkClient(
          results: const [
            SearchResultItem(
              type: SearchResultType.plan,
              id: 'plan-b',
              title: 'cross project plan',
            ),
          ],
          tasks: const [],
          plans: const [],
          projects: const [
            {
              'id': 'proj-a',
              'name': 'alpha',
              'status': 'active',
              'mode': 'local',
            },
            {
              'id': 'proj-b',
              'name': 'beta',
              'status': 'active',
              'mode': 'local',
            },
          ],
          plansByProject: {
            'proj-a': const [],
            'proj-b': [
              _planJson(
                id: 'plan-b',
                title: 'cross project plan',
                projectId: 'proj-b',
              ),
            ],
          },
        );
        final env = await _pumpSearchRoutes(tester, client);

        await _runSearch(tester, 'cross');
        expect(find.text('cross project plan'), findsOneWidget);

        await tester.tap(find.text('cross project plan'));
        await tester.pumpAndSettle();
        await tester.pump(const Duration(milliseconds: 100));

        expect(env.router.state.uri.path, '/plans');
        expect(env.container.read(activeProjectProvider)?.id, 'proj-b');
        expect(env.container.read(selectedPlanIdProvider), 'plan-b');
        expect(
          find.byKey(const ValueKey('plans-row-plan-b-c0')),
          findsOneWidget,
          reason: 'the target plan must be visible after its project switch',
        );
      },
    );
  });
}
