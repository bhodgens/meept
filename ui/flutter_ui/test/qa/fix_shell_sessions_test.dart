// Fix-wave 22 regression tests (#339, #340, #348, #349, #350, #353).
//
// Hermetic: in-process stub SDK client + OfflineWebSocket, no shared servers.
import 'dart:math' as math;

import 'package:flutter/gestures.dart' show kSecondaryButton;
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/gui_section.dart' show GuiSection, kSectionRoutes;
import 'package:meept_ui/features/home/gui_shell.dart'
    show GuiShell, kContextColumnWidth;
import 'package:meept_ui/features/home/widgets/change_card.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/home/widgets/gui_footer.dart'
    show footerTurnSummary;
import 'package:meept_ui/features/home/widgets/gui_rail.dart'
    show kRailWidthExpanded;
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/features/tools/tools_hub.dart'
    show ToolsHub, ToolUnavailablePanel, toolPanelFor;
import 'package:meept_ui/features/memory/memory_panel.dart' show MemoryPanel;
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import 'qa_helpers.dart';

/// Minimal stub client for shell/column/footer tests: every call the shell
/// chrome can issue answers immediately (no dio timeout timers).
class _FakeClient extends SdkApiClient {
  _FakeClient({this.sessionRows = const [], this.taskRows = const []})
    : super(host: 'localhost', port: 65431);

  final List<Map<String, dynamic>> sessionRows;
  final List<Map<String, dynamic>> taskRows;
  static const List<Map<String, dynamic>> planRows = [];
  final List<String> originCalls = [];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    originCalls.add(origin?.join(',') ?? '');
    if (origin == null || origin.isEmpty) return sessionRows;
    return sessionRows
        .where((s) => origin.contains(s['origin'] as String? ?? ''))
        .toList();
  }

  @override
  Future<List<Map<String, dynamic>>> listTasks({String? sessionId}) async =>
      taskRows;

  @override
  Future<List<Map<String, dynamic>>> listPlansBySession(
    String sessionId,
  ) async => planRows.where((p) => p['source_session'] == sessionId).toList();

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    int limit = 50,
    String? projectId,
  }) async => planRows;

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => const [];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<Map<String, dynamic>> getAcpAgents() async => {};

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    dynamic cancelToken,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> getDefaultModel() async => {'model': ''};

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async => (messages: const <Map<String, dynamic>>[], total: 0);

  @override
  Future<List<Map<String, dynamic>>> getMessages(
    String id, {
    int offset = 0,
    int limit = 1000,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async => const [];

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': const <Map<String, dynamic>>[],
    'count': 0,
  };
}

Session _session(
  String id, {
  String? projectId,
  String title = 'probe session',
  bool archived = false,
}) => Session(
  id: id,
  title: title,
  createdAt: DateTime.utc(2026, 12, 20, 10),
  lastActivity: DateTime.utc(2026, 12, 20, 11),
  projectId: projectId,
  archived: archived,
);

Session _datasetSession(String id) => Session.fromJson(
  (mockDataset['sessions'] as List).cast<Map<String, dynamic>>().firstWhere(
    (s) => s['id'] == id,
  ),
);

Future<ProviderContainer> _pumpShell(
  WidgetTester tester, {
  Session? session,
  bool stubDrawer = true,
  _FakeClient? client,
}) async {
  tester.view.physicalSize = const Size(1440, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final router = GoRouter(
    initialLocation: '/',
    routes: [
      GoRoute(
        path: kSectionRoutes[GuiSection.chat]!,
        builder: (_, __) => GuiShell(
          section: GuiSection.chat,
          body: const SizedBox.shrink(),
          column: const SizedBox.shrink(),
          drawer: stubDrawer ? const SizedBox.shrink() : null,
        ),
      ),
    ],
  );
  addTearDown(router.dispose);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client ?? _FakeClient()),
      websocketProvider.overrideWithValue(OfflineWebSocket()),
      if (session != null) activeSessionProvider.overrideWith((ref) => session),
    ],
  );
  addTearDown(container.dispose);
  // Simulate the chat surface having mounted for this session (ChatTab
  // creates the family chatProvider in production); the footer only watches
  // an already-existing chat notifier.
  if (session != null) {
    container.read(chatProvider(session.id).notifier);
  }

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump();
  await tester.pump();
  return container;
}

Future<void> _pumpColumn(
  WidgetTester tester, {
  required _FakeClient client,
}) async {
  tester.view.physicalSize = const Size(480, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      websocketProvider.overrideWithValue(OfflineWebSocket()),
    ],
  );
  addTearDown(container.dispose);
  await container.read(sessionProvider.notifier).loadSessions();

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: const Scaffold(
          body: Align(
            alignment: Alignment.topLeft,
            child: SizedBox(width: 320, height: 860, child: SessionColumn()),
          ),
        ),
      ),
    ),
  );
  await tester.pump();
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  // ---------------------------------------------------------------------
  // #339 right-click context menu anchoring
  // ---------------------------------------------------------------------
  group('#339 session context menu anchoring', () {
    testWidgets(
      'right-click near the column edge opens the menu beside the pointer, '
      'not squeezed by a mirrored inset',
      (tester) async {
        final client = _FakeClient(
          sessionRows: [
            {
              'id': 's1',
              'name': 'edge probe',
              'created_at': '2026-12-20T10:00:00Z',
              'last_activity': '2026-12-20T11:00:00Z',
              'origin': 'gui',
              'message_count': 2,
            },
          ],
        );
        await _pumpColumn(tester, client: client);
        final row = find.byKey(const ValueKey('session-row-s1'));
        expect(row, findsOneWidget);
        final rowRect = tester.getRect(row);
        final pointer = Offset(rowRect.right - 6, rowRect.center.dy);

        await tester.tapAt(pointer, buttons: kSecondaryButton);
        await tester.pumpAndSettle();
        expect(find.text('rename'), findsOneWidget);

        final items = find.byWidgetPredicate((w) => w is PopupMenuItem);
        expect(items, findsNWidgets(4));
        final rects = [
          for (var i = 0; i < items.evaluate().length; i++)
            tester.getRect(items.at(i)),
        ];
        final left = rects.map((r) => r.left).reduce(math.min);
        final top = rects.map((r) => r.top).reduce(math.min);
        final right = rects.map((r) => r.right).reduce(math.max);
        final bottom = rects.map((r) => r.bottom).reduce(math.max);

        // The pointer is on the right half of the 480px overlay, so the menu
        // grows LEFT with its right edge anchored at the pointer (not mirrored
        // to the far-left/squeezed).
        expect(
          (right - pointer.dx).abs(),
          lessThanOrEqualTo(1),
          reason: 'menu right edge should anchor at the pointer (rects=$rects)',
        );
        expect(
          (left - pointer.dx).abs(),
          greaterThan(1),
          reason: 'mirrored-inset regression would leave the menu unanchored',
        );
        expect(top, greaterThanOrEqualTo(pointer.dy - 1));
        expect(left, greaterThanOrEqualTo(0));
        expect(right, lessThanOrEqualTo(480));
        expect(bottom, lessThanOrEqualTo(900));
        expect(
          right - left,
          greaterThan(80),
          reason: 'menu must not be squeezed by the panel width',
        );
      },
    );
  });

  // ---------------------------------------------------------------------
  // #348 footer state/turn wiring
  // ---------------------------------------------------------------------
  group('#348 footer state and turn counter', () {
    test('footerTurnSummary counts distinct turn ids and legacy rows as 0', () {
      final now = DateTime.utc(2026, 12, 27);
      ChatMessage msg(String id, String turnId) => ChatMessage(
        id: id,
        role: 'assistant',
        content: 'x',
        timestamp: now,
        turnId: turnId,
      );
      expect(footerTurnSummary(const ChatState()), (state: 'idle', turn: 0));
      expect(
        footerTurnSummary(
          ChatState(
            messages: [msg('m1', 't1'), msg('m2', 't1'), msg('m3', 't2')],
          ),
        ),
        (state: 'idle', turn: 2),
      );
      expect(
        footerTurnSummary(ChatState(messages: [msg('m1', ''), msg('m2', '')])),
        (state: 'idle', turn: 0),
        reason: 'legacy rows without turn ids do not invent a count',
      );
    });

    testWidgets(
      'shell footer shows idle / working / waiting and the turn count',
      (tester) async {
        final session = _session('s-footer', title: 'footer probe');
        final container = await _pumpShell(tester, session: session);
        String stateText() => tester
            .widget<Text>(find.byKey(const ValueKey('footer-state')))
            .data!;

        // Let the initial auto-load settle, then drive the chat state directly.
        final notifier = container.read(chatProvider('s-footer').notifier);
        notifier.state = const ChatState();
        await tester.pump();
        expect(stateText(), 'idle · turn 0');

        final now = DateTime.utc(2026, 12, 27);
        final pending = PendingTurn(
          turnId: 'turn-1',
          conversationId: 'conv-1',
          sessionId: 's-footer',
          startedAt: now,
          lastProgressAt: now,
        );
        notifier.state = ChatState(
          isAgentProcessing: true,
          pendingTurns: {'turn-1': pending},
        );
        await tester.pump();
        expect(stateText(), 'working · turn 1');

        notifier.state = ChatState(
          messages: [
            ChatMessage(
              id: 'm1',
              role: 'assistant',
              content: 'one',
              timestamp: now,
              turnId: 'turn-1',
            ),
            ChatMessage(
              id: 'm2',
              role: 'assistant',
              content: 'two',
              timestamp: now,
              turnId: 'turn-2',
            ),
          ],
        );
        await tester.pump();
        expect(stateText(), 'idle · turn 2');

        notifier.state = ChatState(
          pendingConfirmation: const {'action': 'needs user'},
          messages: [
            ChatMessage(
              id: 'm1',
              role: 'assistant',
              content: 'one',
              timestamp: now,
              turnId: 'turn-1',
            ),
          ],
        );
        await tester.pump();
        expect(stateText(), 'waiting · turn 1');
      },
    );
  });

  // ---------------------------------------------------------------------
  // #349 44px touch targets
  // ---------------------------------------------------------------------
  group('#349 44px touch targets', () {
    testWidgets(
      'reopen strips, drawer close and topbar icons have >=44px hit targets '
      'while keeping visual geometry',
      (tester) async {
        await _pumpShell(tester, stubDrawer: false);

        // Top bar icons: 44x44 hit target, bar stays 48 high.
        for (final tooltip in ['find', 'context drawer']) {
          final size = tester.getSize(find.byTooltip(tooltip));
          expect(size.width, greaterThanOrEqualTo(44), reason: tooltip);
          expect(size.height, greaterThanOrEqualTo(44), reason: tooltip);
        }
        expect(
          tester.getRect(find.byKey(const ValueKey('gui-topbar'))).height,
          48,
        );

        // Drawer close chevron: >=44x44 hit target (48x48 with Material's
        // padded tap target; the glyph stays 14).
        final close = find.byKey(const ValueKey('drawer-close'));
        expect(close, findsOneWidget);
        final closeSize = tester.getSize(close);
        expect(closeSize.width, greaterThanOrEqualTo(44));
        expect(closeSize.height, greaterThanOrEqualTo(44));
        expect(closeSize.height, lessThanOrEqualTo(48));

        // Session-column collapse strip: 44 hit width, 18 visual width,
        // pinned at the column edge.
        final collapse = find.byKey(const ValueKey('session-column-collapse'));
        expect(collapse, findsOneWidget);
        final collapseRect = tester.getRect(collapse);
        expect(collapseRect.width, greaterThanOrEqualTo(44));
        expect(collapseRect.left, kRailWidthExpanded + kContextColumnWidth);
        final collapseVisual = find.descendant(
          of: collapse,
          matching: find.byType(Container),
        );
        expect(tester.getSize(collapseVisual.first).width, 18);

        // Tap drawer close -> reopen strip appears with 44 hit width and an
        // 18px visual strip hugging the right edge.
        await tester.tap(close);
        await tester.pump();
        final reopen = find.byKey(const ValueKey('context-drawer-reopen'));
        expect(reopen, findsOneWidget);
        final reopenRect = tester.getRect(reopen);
        expect(reopenRect.width, greaterThanOrEqualTo(44));
        expect(reopenRect.right, 1440);
        final reopenVisual = tester.getRect(
          find.descendant(of: reopen, matching: find.byType(Container)).first,
        );
        expect(reopenVisual.width, 18);
        expect(reopenVisual.right, reopenRect.right);
        // The widened hit area still opens the drawer on tap.
        await tester.tap(reopen);
        await tester.pump();
        expect(find.byKey(const ValueKey('drawer-close')), findsOneWidget);
      },
    );

    testWidgets('change-card option rows have a 44px hit target', (
      tester,
    ) async {
      String? picked;
      const card = ChangeCardModel(
        id: 'card-349',
        question: 'approve the staged change?',
        why: '1 file',
        options: [
          ChangeOption(key: 'A', label: 'accept change'),
          ChangeOption(key: 'B', label: 'reject change'),
        ],
      );
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: SizedBox(
              width: 340,
              child: ChangeCard(card: card, onResolve: (k) => picked = k),
            ),
          ),
        ),
      );
      final rowA = find.byKey(const ValueKey('card-option-A'));
      final rowB = find.byKey(const ValueKey('card-option-B'));
      expect(tester.getSize(rowA).height, greaterThanOrEqualTo(44));
      expect(tester.getSize(rowB).height, greaterThanOrEqualTo(44));
      await tester.tap(rowA);
      expect(picked, 'A');
    });
  });

  // ---------------------------------------------------------------------
  // #350 drawer tasks project-first scoping
  // ---------------------------------------------------------------------
  group('#350 drawer tasks project-first scoping', () {
    testWidgets(
      'a session with no bound tasks shows its project\'s tasks (mock dataset '
      'project -> session -> task join)',
      (tester) async {
        final client = DatasetSdkClient(mockDataset);
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWithValue(client),
            websocketProvider.overrideWithValue(OfflineWebSocket()),
            activeSessionProvider.overrideWith(
              (ref) => _datasetSession('qa-chat-short'),
            ),
          ],
        );
        addTearDown(container.dispose);
        await container.read(sessionProvider.notifier).loadSessions();
        await container.read(taskProvider.notifier).loadTasks();
        await container.read(planProvider.notifier).loadPlans();

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(
                body: SizedBox(
                  width: 340,
                  child: ContextDrawer(
                    tab: ContextTab.tasks,
                    onTab: _noopTab,
                    onClose: _noopClose,
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pump();

        // qa-chat-short's project is qa-project-1: tasks from qa-chat-long
        // (same project) become visible, but the qa-project-2 voice task does
        // not.
        expect(
          find.byKey(const ValueKey('drawer-task-row-task-qa-2')),
          findsOneWidget,
          reason: 'session-bound task stays in scope',
        );
        expect(
          find.byKey(const ValueKey('drawer-task-row-task-qa-1')),
          findsOneWidget,
          reason: 'same-project core task is in project scope',
        );
        expect(
          find.byKey(const ValueKey('drawer-task-row-task-qa-3')),
          findsOneWidget,
          reason: 'same-project task is in project scope',
        );
        expect(
          find.byKey(const ValueKey('drawer-task-row-task-qa-4')),
          findsNothing,
          reason: 'other project task must stay out of scope',
        );
      },
    );

    testWidgets(
      'project-less active session still falls back to session scope',
      (tester) async {
        final session = _session('s-active');
        final client = _FakeClient(
          sessionRows: [
            {
              'id': 's-active',
              'name': 'active',
              'created_at': '2026-12-20T10:00:00Z',
            },
            {
              'id': 's-other',
              'name': 'other',
              'created_at': '2026-12-20T10:00:00Z',
            },
          ],
          taskRows: [
            {
              'id': 't-session',
              'name': 'session task',
              'description': '',
              'state': 'executing',
              'session_id': 's-active',
              'created_at': '2026-12-20T10:00:00Z',
            },
            {
              'id': 't-other',
              'name': 'other task',
              'description': '',
              'state': 'executing',
              'session_id': 's-other',
              'created_at': '2026-12-20T10:00:00Z',
            },
          ],
        );
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWithValue(client),
            websocketProvider.overrideWithValue(OfflineWebSocket()),
            activeSessionProvider.overrideWith((ref) => session),
          ],
        );
        addTearDown(container.dispose);
        await container.read(taskProvider.notifier).loadTasks();

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(
                body: SizedBox(
                  width: 340,
                  child: ContextDrawer(
                    tab: ContextTab.tasks,
                    onTab: _noopTab,
                    onClose: _noopClose,
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        expect(
          find.byKey(const ValueKey('drawer-task-row-t-session')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('drawer-task-row-t-other')),
          findsNothing,
        );
      },
    );
  });

  // ---------------------------------------------------------------------
  // #353 tools hub unknown tool id
  // ---------------------------------------------------------------------
  group('#353 unknown tool id placeholder', () {
    testWidgets('toolPanelFor unknown id returns the unavailable placeholder', (
      tester,
    ) async {
      await tester.pumpWidget(
        MaterialApp(home: Scaffold(body: toolPanelFor('ghost'))),
      );
      expect(find.byKey(const ValueKey('tool-unavailable')), findsOneWidget);
      expect(find.byType(ToolUnavailablePanel), findsOneWidget);
      expect(find.text('tool unavailable: ghost'), findsOneWidget);
      expect(find.byType(MemoryPanel), findsNothing);
    });

    testWidgets('tools hub with an unknown initialToolId renders unavailable', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        const MaterialApp(
          home: Scaffold(body: ToolsHub(initialToolId: 'ghost')),
        ),
      );
      await tester.pump();
      expect(find.byKey(const ValueKey('tool-unavailable')), findsOneWidget);
      expect(find.byType(MemoryPanel), findsNothing);
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('tools-hub-title'))).data,
        'ghost',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('tools-hub-description')))
            .data,
        'not in the tools directory',
      );
    });
  });
}

void _noopTab(ContextTab _) {}
void _noopClose() {}
