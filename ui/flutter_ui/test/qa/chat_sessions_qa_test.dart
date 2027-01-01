// QA + UAT for the chat transcript and session column using the reusable
// mock dataset (tool/mock_daemon/mock_dataset.json) with real widgets and the
// real provider graph. Every regression test here pins a finding recorded in
// .scratch/qa-ui-chat-sessions-2026-12-27.md.
import 'dart:async';

import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_input.dart';
import 'package:meept_ui/features/chat/chat_message_bubble.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/features/chat/find_bar.dart';
import 'package:meept_ui/features/home/widgets/drawer_session_tab.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/services/session_notifier.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'qa_chat_sessions_helpers.dart';

class _ChatEnv {
  _ChatEnv({
    required this.dataset,
    required this.client,
    required this.websocket,
    required this.container,
  });

  final QaMockDataset dataset;
  final QaSdkClient client;
  final QaWebSocketService websocket;
  final ProviderContainer container;
}

class _ColumnEnv {
  _ColumnEnv({
    required this.dataset,
    required this.client,
    required this.websocket,
    required this.container,
  });

  final QaMockDataset dataset;
  final QaSdkClient client;
  final QaWebSocketService websocket;
  final ProviderContainer container;
}

Future<void> _waitChatSettled(
  WidgetTester tester,
  ProviderContainer container,
  String sessionId, {
  bool requireMessages = true,
}) async {
  for (var i = 0; i < 60; i++) {
    await tester.pump(const Duration(milliseconds: 20));
    final state = container.read(chatProvider(sessionId));
    if (!state.isLoading && (!requireMessages || state.messages.isNotEmpty)) {
      return;
    }
  }
}

Future<_ChatEnv> _pumpChat(
  WidgetTester tester, {
  String sessionId = 'qa-chat-long',
  QaSdkClient? client,
  bool includeComposer = false,
  Size size = const Size(760, 680),
  bool waitForMessages = true,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final dataset = QaMockDataset.load();
  final sdk = client ?? QaSdkClient(dataset);
  final ws = QaWebSocketService();
  final tts = QaTtsNotifier();
  final container = ProviderContainer(
    overrides: qaOverrides(client: sdk, websocket: ws, tts: tts),
  );
  addTearDown(container.dispose);
  addTearDown(ws.close);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: Scaffold(
          body: includeComposer
              ? Column(
                  children: [
                    Expanded(child: ChatMessageList(sessionId: sessionId)),
                    ChatInput(sessionId: sessionId),
                  ],
                )
              : ChatMessageList(sessionId: sessionId),
        ),
      ),
    ),
  );
  if (waitForMessages) {
    await _waitChatSettled(tester, container, sessionId);
    await pumpQaFrames(tester, frames: 4);
  }
  return _ChatEnv(
    dataset: dataset,
    client: sdk,
    websocket: ws,
    container: container,
  );
}

Future<void> _pumpChatListSurface(
  WidgetTester tester,
  ProviderContainer container,
  String sessionId,
) async {
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: Scaffold(body: ChatMessageList(sessionId: sessionId)),
      ),
    ),
  );
}

Future<void> _pumpComposerSurface(
  WidgetTester tester,
  ProviderContainer container,
  String sessionId,
) async {
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: Scaffold(
          body: Column(
            children: [
              Expanded(child: ChatMessageList(sessionId: sessionId)),
              ChatInput(sessionId: sessionId),
            ],
          ),
        ),
      ),
    ),
  );
}

List<Map<String, dynamic>> _manySessionRows(int count) {
  final base = DateTime.utc(2026, 12, 20, 12);
  return [
    for (var i = 0; i < count; i++)
      {
        'id': 'qa-k-$i',
        'name': 'keyboard session $i',
        'description': 'keyboard session $i',
        'created_at': base.subtract(Duration(hours: i)).toIso8601String(),
        'last_activity': base.subtract(Duration(hours: i)).toIso8601String(),
        'project_id': 'qa-project-1',
        'project_path': '/Volumes/tmp/qa-project-1',
        'origin': 'gui',
        'archived': false,
        'message_count': i,
      },
  ];
}

Future<_ColumnEnv> _pumpColumn(
  WidgetTester tester, {
  QaSdkClient? client,
  List<Map<String, dynamic>>? sessionRowsOverride,
  double height = 900,
  double width = 480,
}) async {
  tester.view.physicalSize = Size(width, height);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final dataset = QaMockDataset.load();
  final sdk = client ?? QaSdkClient(dataset);
  if (sessionRowsOverride != null) {
    sdk.sessionRows = sessionRowsOverride
        .map((s) => Map<String, dynamic>.from(s))
        .toList();
  }
  final ws = QaWebSocketService();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(sdk),
      websocketProvider.overrideWithValue(ws),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(sdkClient: sdk, websocket: ws),
      ),
      activeProjectProvider.overrideWith(
        (_) => Project.fromJson(dataset.projects.first),
      ),
    ],
  );
  addTearDown(container.dispose);
  addTearDown(ws.close);

  await tester.runAsync(() async {
    await container.read(sessionProvider.notifier).loadSessions();
  });

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: Scaffold(
          body: Align(
            alignment: Alignment.topLeft,
            child: SizedBox(
              width: 320,
              height: height,
              child: const SessionColumn(),
            ),
          ),
        ),
      ),
    ),
  );
  await pumpQaFrames(tester, frames: 4);
  return _ColumnEnv(
    dataset: dataset,
    client: sdk,
    websocket: ws,
    container: container,
  );
}

Future<void> _flushStatusTimer(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 3));
}

/// Expire the ChatNotifier liveness (120s) and processing-fallback (45s)
/// timers that a submitted turn arms; keeps the widget-test pending-timer
/// invariant clean without faking a terminal event.
Future<void> _drainTurnTimers(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 130));
  await pumpQaFrames(tester, frames: 6);
}

Finder _bubbleContaining(String needle) => find.byWidgetPredicate(
  (w) => w is ChatMessageBubble && w.message.content.contains(needle),
);

class _SessionSwitchHarness extends ConsumerWidget {
  const _SessionSwitchHarness();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final active = ref.watch(activeSessionProvider);
    return Row(
      children: [
        const SizedBox(
          width: 320,
          height: double.infinity,
          child: SessionColumn(),
        ),
        Expanded(
          child: active == null
              ? const Center(child: Text('no active session'))
              : ChatMessageList(sessionId: active.id),
        ),
      ],
    );
  }
}

Widget _bubbleApp(Widget child) => ProviderScope(
  child: MaterialApp(
    theme: ThemeData.dark(),
    home: Scaffold(
      body: SingleChildScrollView(
        child: Container(
          constraints: const BoxConstraints(maxWidth: 600),
          child: child,
        ),
      ),
    ),
  ),
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  SharedPreferences.setMockInitialValues(<String, Object>{});
  setUpAll(() async {
    await StorageService.instance.init();
  });
  setUp(() async {
    // Each test starts from a clean persisted scroll position; tests that
    // exercise persistence set their own offsets after setUp.
    final prefs = await SharedPreferences.getInstance();
    for (final key
        in prefs
            .getKeys()
            .where((k) => k.startsWith('chat_scroll_offset_'))
            .toList()) {
      await prefs.remove(key);
    }
  });

  // ---------------------------------------------------------------------
  // Mock dataset fixtures
  // ---------------------------------------------------------------------
  group('mock dataset fixtures', () {
    test('expands the qa sessions exactly like the mock daemon', () {
      final dataset = QaMockDataset.load();
      expect(dataset.messagesFor('qa-chat-long'), hasLength(420));
      expect(
        dataset.messagesFor('qa-chat-long').last['content'],
        contains('fixture message 420 of 420'),
      );
      expect(dataset.messagesFor('qa-chat-short'), hasLength(6));
      expect(dataset.messagesFor('qa-chat-empty'), isEmpty);
      expect(dataset.messagesFor('qa-chat-voice'), hasLength(2));
      expect(
        dataset.session('qa-chat-long').title,
        contains('long transcript'),
      );
      expect(dataset.session('qa-chat-voice').archived, isTrue);
      expect(dataset.session('qa-chat-long').messageCount, 420);
    });
  });

  // ---------------------------------------------------------------------
  // Chat transcript: initial load, scrollbar, restore, pagination
  // ---------------------------------------------------------------------
  group('chat transcript scroll behavior (UAT)', () {
    testWidgets(
      'async initial history load paints the list visible at the bottom on '
      'its very first frame (no blank/glitch frame)',
      (tester) async {
        final dataset = QaMockDataset.load();
        final client = QaSdkClient(dataset);
        final gate = Completer<void>();
        client.messagesGate = gate;

        final env = await _pumpChat(
          tester,
          client: client,
          waitForMessages: false,
        );

        // While the fetch is parked the loading placeholder owns the pane:
        // spinner visible, no misleading "no messages yet" copy, no list.
        await tester.pump(const Duration(milliseconds: 30));
        expect(find.text('no messages yet', skipOffstage: false), findsNothing);
        expect(find.byType(ListView), findsNothing);

        gate.complete();
        var sawList = false;
        for (var i = 0; i < 6; i++) {
          await tester.pump();
          if (find.byType(ListView).evaluate().isNotEmpty) {
            sawList = true;
            break;
          }
        }
        expect(sawList, isTrue, reason: 'history must render once loaded');

        // The first frame that carries the ListView already renders the
        // transcript at the bottom — there is no opacity-hiding wrapper.
        expect(
          find.ancestor(
            of: find.byType(ListView),
            matching: find.byType(Opacity),
          ),
          findsNothing,
        );
        final list = tester.widget<ListView>(find.byType(ListView));
        expect(list.reverse, isTrue);
        expect(list.controller!.offset, 0.0);
        expect(
          find.textContaining('fixture message 420 of 420', findRichText: true),
          findsOneWidget,
        );
        env.container.read(chatProvider('qa-chat-long'));
      },
    );

    testWidgets(
      'scrollbar is hover-gated, interactive, gains a track on hover, and '
      'uses palette-role thumb/track colours',
      (tester) async {
        await _pumpChat(tester);

        final scrollbar = tester.widget<Scrollbar>(
          find.byType(Scrollbar).first,
        );
        // Hover-gated since 2026-12-31 (owner request): no persistent bar.
        expect(
          scrollbar.thumbVisibility,
          isFalse,
          reason: 'the transcript scrollbar is hidden until hovered',
        );
        expect(scrollbar.trackVisibility, isFalse);
        expect(scrollbar.interactive, isTrue);

        final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
        await mouse.addPointer(location: Offset.zero);
        addTearDown(mouse.removePointer);
        await mouse.moveTo(
          tester.getCenter(find.byKey(const ValueKey('conversation-column'))),
        );
        await tester.pumpAndSettle();
        final hovered = tester.widget<Scrollbar>(find.byType(Scrollbar).first);
        expect(hovered.thumbVisibility, isTrue);
        expect(hovered.trackVisibility, isTrue);

        final theme = tester.widget<ScrollbarTheme>(
          find
              .ancestor(
                of: find.byType(Scrollbar).first,
                matching: find.byType(ScrollbarTheme),
              )
              .first,
        );
        expect(
          theme.data.thumbColor!.resolve(<WidgetState>{}),
          CyberpunkColors.active.primary,
        );
        expect(
          theme.data.trackBorderColor!.resolve(<WidgetState>{}),
          CyberpunkColors.active.border,
        );
      },
    );

    testWidgets(
      'scrolling up shows the arrow, tapping it lands at bottom with the '
      'arrow hidden and the newest message visible',
      (tester) async {
        final env = await _pumpChat(tester);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;

        await tester.drag(find.byType(ListView), const Offset(0, 600));
        await tester.pump();
        await pumpQaFrames(tester);
        expect(controller.offset, greaterThan(100));
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('scroll-to-latest')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 300));
        await pumpQaFrames(tester, frames: 4);

        expect(controller.offset, 0.0);
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);
        expect(env.container.read(chatScrollOffsetProvider('qa-chat-long')), 0);
        expect(
          find.textContaining('fixture message 420 of 420', findRichText: true),
          findsOneWidget,
        );
      },
    );

    testWidgets(
      'interrupting the scroll-to-latest animation keeps the arrow honest and '
      'remembers the settled offset instead of claiming bottom',
      (tester) async {
        final env = await _pumpChat(tester);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        controller.jumpTo(600);
        await tester.pump();
        await pumpQaFrames(tester);
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);

        await tester.tap(find.byKey(const ValueKey('scroll-to-latest')));
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 30));
        // User drags / jumps away mid-animation.
        controller.jumpTo(400);
        await tester.pump();
        await pumpQaFrames(tester, frames: 10);

        expect(controller.offset, closeTo(400, 1));
        expect(
          find.byKey(const ValueKey('scroll-to-latest')),
          findsOneWidget,
          reason: 'an interrupted scroll must not hide the arrow',
        );
        expect(
          env.container.read(chatScrollOffsetProvider('qa-chat-long')),
          closeTo(400, 1),
        );
      },
    );

    testWidgets(
      'remembered offset survives session switch and is restored per session, '
      'while a new session opens at its bottom',
      (tester) async {
        final env = await _pumpChat(tester);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        controller.jumpTo(720);
        await tester.pump();
        await pumpQaFrames(tester);
        final longOffset = controller.offset;
        expect(longOffset, closeTo(720, 1));

        // Switch to the short session: bottom-anchored, arrow hidden.
        await _pumpChatListSurface(tester, env.container, 'qa-chat-short');
        await _waitChatSettled(tester, env.container, 'qa-chat-short');
        await pumpQaFrames(tester, frames: 6);
        final shortList = tester.widget<ListView>(find.byType(ListView));
        expect(shortList.key, const ValueKey('chat-list-qa-chat-short'));
        expect(shortList.controller!.offset, 0.0);
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);
        expect(
          find.textContaining('smoke test passed', findRichText: true),
          findsOneWidget,
        );

        // Switch back to the long session: remembered reading position.
        await _pumpChatListSurface(tester, env.container, 'qa-chat-long');
        await pumpQaFrames(tester, frames: 8);
        final longAgain = tester.widget<ListView>(find.byType(ListView));
        expect(longAgain.controller!.offset, closeTo(longOffset, 1));
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);
      },
    );

    testWidgets(
      'older-history pagination prepends pages in the reversed list without '
      'jumping the viewport, walking 420 -> 400 -> 420 messages',
      (tester) async {
        final env = await _pumpChat(tester);
        final state0 = env.container.read(chatProvider('qa-chat-long'));
        expect(state0.messages, hasLength(200));
        expect(state0.messages.first.id, '221');
        expect(state0.messages.last.id, '420');

        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        final oldMax = controller.position.maxScrollExtent;
        controller.jumpTo(oldMax);
        await tester.pump();
        for (var i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          if (env.container
                  .read(chatProvider('qa-chat-long'))
                  .messages
                  .length ==
              400) {
            break;
          }
        }
        final state1 = env.container.read(chatProvider('qa-chat-long'));
        expect(state1.messages, hasLength(400));
        expect(state1.messages.first.id, '21');
        expect(state1.messages.last.id, '420');
        // Prepending older rows extends the far end of the reversed list, so
        // the offset measured from the newest message stays anchored in place.
        expect(controller.offset, closeTo(oldMax, 2));
        expect(
          controller.position.maxScrollExtent,
          greaterThan(oldMax),
          reason: 'older history extends the far end of the reversed list',
        );

        controller.jumpTo(controller.position.maxScrollExtent);
        await tester.pump();
        for (var i = 0; i < 40; i++) {
          await tester.pump(const Duration(milliseconds: 20));
          if (env.container
                  .read(chatProvider('qa-chat-long'))
                  .messages
                  .length ==
              420) {
            break;
          }
        }
        final state2 = env.container.read(chatProvider('qa-chat-long'));
        expect(state2.messages, hasLength(420));
        expect(state2.messages.first.id, '1');
      },
    );

    testWidgets(
      'follow mode keeps the viewport pinned to the bottom when new messages '
      'arrive at bottom, but never yanks a scrolled-up reader',
      (tester) async {
        final env = await _pumpChat(tester);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        final notifier = env.container.read(
          chatProvider('qa-chat-long').notifier,
        );

        notifier.state = notifier.state.copyWith(
          messages: [
            ...notifier.state.messages,
            ChatMessage(
              id: 'qa-new-at-bottom',
              role: 'assistant',
              content: 'new reply while pinned',
              timestamp: DateTime.now(),
              sessionId: 'qa-chat-long',
            ),
          ],
        );
        await pumpQaFrames(tester, frames: 6);
        expect(controller.offset, 0.0);
        expect(
          find.textContaining('new reply while pinned', findRichText: true),
          findsOneWidget,
        );
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);

        // Scroll up, then append another message: offset must stay put.
        controller.jumpTo(600);
        await tester.pump();
        await pumpQaFrames(tester);
        expect(controller.offset, closeTo(600, 1));

        notifier.state = notifier.state.copyWith(
          messages: [
            ...notifier.state.messages,
            ChatMessage(
              id: 'qa-new-while-up',
              role: 'assistant',
              content: 'new reply while reading older history',
              timestamp: DateTime.now(),
              sessionId: 'qa-chat-long',
            ),
          ],
        );
        await pumpQaFrames(tester, frames: 6);
        expect(controller.offset, closeTo(600, 1));
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);
      },
    );

    testWidgets(
      'pending turn + streaming preview stay pinned at bottom, grow there, '
      'and turn-end settles at the final reply',
      (tester) async {
        final env = await _pumpChat(tester);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        final notifier = env.container.read(
          chatProvider('qa-chat-long').notifier,
        );

        notifier.state = notifier.state.copyWith(
          pendingTurns: {
            'qa-t1': PendingTurn(
              turnId: 'qa-t1',
              conversationId: 'qa-chat-long',
              sessionId: 'qa-chat-long',
              startedAt: DateTime.now(),
              lastProgressAt: DateTime.now(),
              status: PendingTurnStatus.progress,
              progressText: 'working',
            ),
          },
          isAgentProcessing: true,
          currentProgress: AgentProgress(
            agentId: 'qa-agent',
            message: 'streaming',
            timestamp: DateTime.now(),
            tier: 1,
            stage: 'streaming',
            textSoFar: 'partial streaming text',
          ),
        );
        await pumpQaFrames(tester, frames: 6);

        expect(find.byKey(const ValueKey('pending-turns')), findsOneWidget);
        expect(
          find.byKey(const ValueKey('streaming-preview')),
          findsOneWidget,
          reason: 'streaming preview must not be hidden behind pendingTurns',
        );
        expect(
          find.textContaining('partial streaming text', findRichText: true),
          findsOneWidget,
        );
        expect(controller.offset, 0.0);
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);

        // Stream grows: still pinned at the bottom.
        notifier.state = notifier.state.copyWith(
          currentProgress: AgentProgress(
            agentId: 'qa-agent',
            message: 'streaming',
            timestamp: DateTime.now(),
            tier: 1,
            stage: 'streaming',
            textSoFar: 'partial streaming text\n\nmore lines arrived',
          ),
        );
        await pumpQaFrames(tester, frames: 6);
        expect(controller.offset, 0.0);
        expect(
          find.textContaining('more lines arrived', findRichText: true),
          findsOneWidget,
        );

        // Turn ends: pending/streaming removed, final reply appended.
        notifier.state = notifier.state.copyWith(
          messages: [
            ...notifier.state.messages,
            ChatMessage(
              id: 'qa-final-reply',
              role: 'assistant',
              content: 'settled final reply',
              timestamp: DateTime.now(),
              sessionId: 'qa-chat-long',
            ),
          ],
          pendingTurns: const {},
          isAgentProcessing: false,
          currentProgress: null,
        );
        await pumpQaFrames(tester, frames: 8);
        expect(controller.offset, 0.0);
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);
        expect(find.byKey(const ValueKey('streaming-preview')), findsNothing);
        expect(
          find.textContaining('settled final reply', findRichText: true),
          findsOneWidget,
        );
      },
    );

    testWidgets(
      'streaming growth while scrolled up does not yank the reader; turn-end '
      'leaves the arrow visible',
      (tester) async {
        final env = await _pumpChat(tester);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        final notifier = env.container.read(
          chatProvider('qa-chat-long').notifier,
        );
        controller.jumpTo(700);
        await tester.pump();
        await pumpQaFrames(tester);

        notifier.state = notifier.state.copyWith(
          messages: [
            ...notifier.state.messages,
            ChatMessage(
              id: 'qa-final-2',
              role: 'assistant',
              content: 'turn end while scrolled up',
              timestamp: DateTime.now(),
              sessionId: 'qa-chat-long',
            ),
          ],
          isAgentProcessing: true,
        );
        await pumpQaFrames(tester, frames: 6);
        expect(controller.offset, closeTo(700, 1));
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);
      },
    );

    testWidgets(
      'pending scroll-to-message clears post-frame without mutating providers '
      'during build and reveals a deep target',
      (tester) async {
        final env = await _pumpChat(tester);
        final container = env.container;

        container
                .read(pendingScrollMessageProvider('qa-chat-long').notifier)
                .state =
            '230';
        // The transcript consumes a pending request on its next build (the
        // route/search navigation rebuild in production). Repump the surface
        // to trigger that build.
        await _pumpChatListSurface(tester, container, 'qa-chat-long');
        await tester.pump();
        await pumpQaFrames(tester, frames: 12);
        await tester.pump(const Duration(milliseconds: 400));
        await pumpQaFrames(tester, frames: 6);

        expect(
          container.read(pendingScrollMessageProvider('qa-chat-long')),
          '',
          reason: 'the request is consumed once the target message is found',
        );
        expect(tester.takeException(), isNull);
        expect(
          _bubbleContaining('fixture message 230 of 420'),
          findsOneWidget,
          reason: 'the pending scroll must reveal the real target bubble',
        );
      },
    );

    testWidgets('pending scroll for a missing message stays queued', (
      tester,
    ) async {
      final env = await _pumpChat(tester, sessionId: 'qa-chat-short');
      env.container
              .read(pendingScrollMessageProvider('qa-chat-short').notifier)
              .state =
          'does-not-exist';
      await pumpQaFrames(tester);
      expect(
        env.container.read(pendingScrollMessageProvider('qa-chat-short')),
        'does-not-exist',
      );
    });

    testWidgets(
      'find bar auto-scrolls to the current match, does not snap back after a '
      'manual scroll, and wraps an out-of-range cursor',
      (tester) async {
        final env = await _pumpChat(tester);
        final container = env.container;
        container.read(findBarVisibleProvider('qa-chat-long').notifier).state =
            true;
        container.read(findQueryProvider('qa-chat-long').notifier).state =
            'fixture message 230 of 420';
        await tester.pump();
        await pumpQaFrames(tester, frames: 12);
        await tester.pump(const Duration(milliseconds: 400));
        await pumpQaFrames(tester, frames: 6);

        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        expect(controller.offset, greaterThan(0));
        expect(
          _bubbleContaining('fixture message 230 of 420'),
          findsOneWidget,
          reason: 'find match auto-scroll must reveal the matching bubble',
        );

        // Manual scroll away while find stays open: a rebuild caused by the
        // arrow visibility change must not re-snap to the match.
        final offsetAtMatch = controller.offset;
        controller.jumpTo(0);
        await tester.pump();
        await pumpQaFrames(tester, frames: 6);
        expect(controller.offset, 0.0);

        // Out-of-range cursor resolves modulo the match count (no RangeError,
        // current match index stays in range).
        container.read(findQueryProvider('qa-chat-long').notifier).state =
            'fixture message 420 of 420';
        await tester.pump();
        await pumpQaFrames(tester, frames: 4);
        container.read(findCursorProvider('qa-chat-long').notifier).state = 7;
        await tester.pump();
        await pumpQaFrames(tester, frames: 6);
        final bubbles = tester
            .widgetList<ChatMessageBubble>(find.byType(ChatMessageBubble))
            .toList();
        expect(bubbles, isNotEmpty);
        for (final bubble in bubbles) {
          expect(bubble.currentRangeAbsIndex, 0);
        }
        expect(offsetAtMatch, greaterThan(0));
      },
    );

    testWidgets(
      'empty session shows the placeholder, not a spinner, and does not mount '
      'a transcript list',
      (tester) async {
        await _pumpChat(tester, sessionId: 'qa-chat-empty');
        expect(
          find.text('no messages yet', skipOffstage: false),
          findsOneWidget,
        );
        expect(
          find.text('start the conversation', skipOffstage: false),
          findsOneWidget,
        );
        expect(find.byType(ListView), findsNothing);
        expect(find.byType(CircularProgressIndicator), findsNothing);
      },
    );

    testWidgets(
      'history load failure surfaces the error banner with retry and dismiss',
      (tester) async {
        final dataset = QaMockDataset.load();
        final client = QaSdkClient(dataset)..failMessages = true;
        await _pumpChat(tester, client: client, sessionId: 'qa-chat-short');
        expect(
          find.textContaining('history endpoint unavailable'),
          findsWidgets,
        );
        expect(find.byIcon(Icons.refresh), findsOneWidget);
        expect(find.byIcon(Icons.close), findsOneWidget);
        expect(find.text('transcript unavailable'), findsOneWidget);
        expect(find.text('no messages yet', skipOffstage: false), findsNothing);
        expect(
          find.text('start the conversation', skipOffstage: false),
          findsNothing,
        );
      },
    );

    testWidgets(
      'find bar advertises and implements alt+c (case) and alt+r (regex)',
      (tester) async {
        final container = ProviderContainer();
        addTearDown(container.dispose);
        const sessionId = 'qa-find-keys';
        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(
                body: FindBar(sessionId: sessionId, matchCount: 0),
              ),
            ),
          ),
        );
        await tester.pump();
        await tester.tap(find.byType(TextField));
        await tester.pump();

        await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
        await tester.sendKeyEvent(LogicalKeyboardKey.keyC);
        await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
        await tester.pump();
        expect(container.read(findCaseSensitiveProvider(sessionId)), isTrue);

        await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
        await tester.sendKeyEvent(LogicalKeyboardKey.keyR);
        await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
        await tester.pump();
        expect(container.read(findRegexProvider(sessionId)), isTrue);
      },
    );
  });

  // ---------------------------------------------------------------------
  // Storage persistence across an app reload
  // ---------------------------------------------------------------------
  group('chat scroll offset persistence (app reload)', () {
    tearDown(() async {
      final prefs = await SharedPreferences.getInstance();
      await prefs.remove('chat_scroll_offset_qa-chat-long');
    });

    testWidgets(
      'a remembered offset in shared preferences is restored by a fresh '
      'provider container',
      (tester) async {
        await StorageService.instance.setChatScrollOffset('qa-chat-long', 320);
        final env = await _pumpChat(tester);
        await pumpQaFrames(tester, frames: 6);
        final controller = tester
            .widget<ListView>(find.byType(ListView))
            .controller!;
        expect(controller.offset, closeTo(320, 2));
        expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);
        expect(
          env.container.read(chatScrollOffsetProvider('qa-chat-long')),
          320,
        );
      },
    );

    testWidgets('disposing the transcript writes the current offset to shared '
        'preferences', (tester) async {
      await StorageService.instance.setChatScrollOffset('qa-chat-long', 0);
      final env = await _pumpChat(tester);
      final controller = tester
          .widget<ListView>(find.byType(ListView))
          .controller!;
      controller.jumpTo(350);
      await tester.pump();
      await pumpQaFrames(tester);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(milliseconds: 20));
      await tester.runAsync(() async {
        await Future<void>.delayed(const Duration(milliseconds: 20));
      });
      expect(
        StorageService.instance.getChatScrollOffset('qa-chat-long'),
        closeTo(350, 2),
      );
      env.container.read(chatProvider('qa-chat-long'));
    });
  });

  // ---------------------------------------------------------------------
  // Message bubbles, markdown, tool calls
  // ---------------------------------------------------------------------
  group('message bubble UAT', () {
    testWidgets(
      'qa-chat-short renders markdown, code block and the inline tool-call '
      'evidence from the mock dataset',
      (tester) async {
        await _pumpChat(tester, sessionId: 'qa-chat-short');
        await pumpQaFrames(tester, frames: 6);
        expect(find.byType(ChatMessageBubble), findsNWidgets(6));
        expect(
          find.textContaining(
            'sessions: long, short, empty, voice',
            findRichText: true,
          ),
          findsOneWidget,
        );
        expect(
          find.textContaining('final answer = 42;', findRichText: true),
          findsOneWidget,
        );
        expect(find.byKey(const ValueKey('bubble-tool-calls')), findsOneWidget);
        expect(find.textContaining('run_smoke'), findsWidgets);
        expect(find.textContaining('12 passed'), findsOneWidget);
      },
    );

    testWidgets('correlated reply renders each correlation chip exactly once', (
      tester,
    ) async {
      final message = ChatMessage.fromJson({
        'id': 'qa-corr',
        'role': 'assistant',
        'content': 'correlated reply',
        'timestamp': DateTime.utc(2026, 12, 27, 12).toIso8601String(),
        'session_id': 'qa-chat-long',
        'task_id': 'task-qa-1',
        'intent_type': 'code',
        'handler_case': 'task_dispatch',
        'classified_by': 'llm',
        'suggested_mode': 'direct',
      });
      await tester.pumpWidget(_bubbleApp(ChatMessageBubble(message: message)));
      await tester.pump();

      expect(find.text('task task-qa-1'), findsOneWidget);
      expect(find.text('direct'), findsOneWidget);
      expect(find.text('task_dispatch'), findsOneWidget);
      expect(find.text('trace'), findsOneWidget);
      expect(find.text('route'), findsOneWidget);
    });

    testWidgets('bubble timestamp renders in local time, not UTC', (
      tester,
    ) async {
      final ts = DateTime.utc(2026, 12, 27, 12, 30);
      final message = ChatMessage(
        id: 'qa-ts',
        role: 'assistant',
        content: 'timestamp check',
        timestamp: ts,
      );
      final local = ts.toLocal();
      final expected =
          '${local.hour.toString().padLeft(2, '0')}:'
          '${local.minute.toString().padLeft(2, '0')}';
      await tester.pumpWidget(_bubbleApp(ChatMessageBubble(message: message)));
      await tester.pump();
      expect(find.text(expected), findsOneWidget);
    });
  });

  // ---------------------------------------------------------------------
  // Composer UAT: send / steer / stop / verbose / tts / draft isolation
  // ---------------------------------------------------------------------
  group('composer UAT', () {
    testWidgets(
      'typing then tapping send submits the message, clears the composer and '
      'shows the user bubble in the transcript',
      (tester) async {
        final env = await _pumpChat(
          tester,
          sessionId: 'qa-chat-short',
          includeComposer: true,
        );
        await tester.enterText(find.byType(TextField).first, 'qa send flow');
        await pumpQaFrames(tester);
        await tester.tap(find.byKey(const ValueKey('composer-send')));
        await pumpQaFrames(tester, frames: 10);

        expect(env.client.submitted, ['qa send flow']);
        expect(
          tester
              .widget<TextField>(find.byType(TextField).first)
              .controller!
              .text,
          '',
        );
        expect(
          find.textContaining('qa send flow', findRichText: true),
          findsWidgets,
        );
        await _drainTurnTimers(tester);
      },
    );

    testWidgets(
      'Enter sends after the debounce, while double-Enter routes a steer',
      (tester) async {
        final env = await _pumpChat(
          tester,
          sessionId: 'qa-chat-short',
          includeComposer: true,
        );

        await tester.enterText(find.byType(TextField).first, 'single enter');
        await pumpQaFrames(tester);
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump(const Duration(milliseconds: 350));
        await pumpQaFrames(tester, frames: 6);
        expect(env.client.submitted, ['single enter']);

        await tester.enterText(find.byType(TextField).first, 'steer me');
        await pumpQaFrames(tester);
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump(const Duration(milliseconds: 60));
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await pumpQaFrames(tester, frames: 6);
        expect(env.client.steers, ['steer me']);
        expect(env.client.submitted, ['single enter']);
        await _drainTurnTimers(tester);
      },
    );

    testWidgets(
      'steer chip toggles steer mode and a normal send routes through steer '
      'and disarms',
      (tester) async {
        final env = await _pumpChat(
          tester,
          sessionId: 'qa-chat-short',
          includeComposer: true,
          size: const Size(900, 760),
        );

        await tester.tap(find.byKey(const ValueKey('composer-steer')));
        await pumpQaFrames(tester);
        expect(env.container.read(statusMessageProvider), 'steer mode: on');

        await tester.enterText(find.byType(TextField).first, 'armed steer');
        await pumpQaFrames(tester);
        await tester.tap(find.byKey(const ValueKey('composer-send')));
        await pumpQaFrames(tester, frames: 8);

        expect(env.client.steers, ['armed steer']);
        expect(env.client.submitted, isEmpty);
        final chatNotifier = env.container.read(
          chatProvider('qa-chat-short').notifier,
        );
        expect(chatNotifier.steerModeArmed, isFalse);
        await _flushStatusTimer(tester);
      },
    );

    testWidgets(
      'escape while a turn is in flight stops through /stop steer and records '
      'a turn cancelled notice',
      (tester) async {
        final env = await _pumpChat(
          tester,
          sessionId: 'qa-chat-short',
          includeComposer: true,
        );

        await tester.enterText(find.byType(TextField).first, 'start turn');
        await pumpQaFrames(tester);
        await tester.tap(find.byKey(const ValueKey('composer-send')));
        await pumpQaFrames(tester, frames: 10);
        expect(env.client.submitted, ['start turn']);
        expect(
          env.container.read(chatProvider('qa-chat-short')).isAgentProcessing,
          isTrue,
        );

        await tester.tap(find.byType(TextField).first);
        await pumpQaFrames(tester, frames: 3);
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await pumpQaFrames(tester, frames: 8);

        expect(env.client.steers, ['/stop']);
        final messages = env.container
            .read(chatProvider('qa-chat-short'))
            .messages;
        expect(
          messages.any(
            (m) =>
                m.role == ChatMessage.noticeRole &&
                m.content == 'turn cancelled',
          ),
          isTrue,
        );
        expect(
          messages.any((m) => m.content == '/stop'),
          isFalse,
          reason: 'the raw /stop protocol string must never echo as a bubble',
        );
        await _drainTurnTimers(tester);
      },
    );

    testWidgets(
      'verbose chip cycles normal -> verbose -> quiet with a live status '
      'message and updates the label',
      (tester) async {
        final env = await _pumpChat(
          tester,
          sessionId: 'qa-chat-short',
          includeComposer: true,
          size: const Size(900, 760),
        );

        String verboseTip() {
          final tip = tester.widget<Tooltip>(
            find.ancestor(
              of: find.byKey(const ValueKey('composer-verbose')),
              matching: find.byType(Tooltip),
            ),
          );
          return tip.message ?? '';
        }

        expect(verboseTip(), contains('reply verbosity: normal'));
        await tester.tap(find.byKey(const ValueKey('composer-verbose')));
        await pumpQaFrames(tester);
        expect(verboseTip(), contains('reply verbosity: verbose'));
        expect(env.container.read(statusMessageProvider), 'verbosity: verbose');
        expect(env.container.read(verbosityProvider), 2);

        await tester.tap(find.byKey(const ValueKey('composer-verbose')));
        await pumpQaFrames(tester);
        expect(verboseTip(), contains('reply verbosity: quiet'));
        expect(env.container.read(statusMessageProvider), 'verbosity: quiet');
        expect(env.container.read(verbosityProvider), 0);
        await _flushStatusTimer(tester);
      },
    );

    testWidgets('tts chip toggles the tts notifier and reports on/off status', (
      tester,
    ) async {
      final env = await _pumpChat(
        tester,
        sessionId: 'qa-chat-short',
        includeComposer: true,
        size: const Size(900, 760),
      );

      await tester.tap(find.byKey(const ValueKey('composer-tts')));
      await pumpQaFrames(tester);
      expect(env.container.read(ttsProvider), TtsState.idle);
      expect(env.container.read(ttsProvider.notifier).enabled, isTrue);
      expect(env.container.read(statusMessageProvider), 'tts: on');

      await tester.tap(find.byKey(const ValueKey('composer-tts')));
      await pumpQaFrames(tester);
      expect(env.container.read(ttsProvider.notifier).enabled, isFalse);
      expect(env.container.read(statusMessageProvider), 'tts: off');
      await _flushStatusTimer(tester);
    });

    testWidgets(
      'switching sessions swaps composer drafts per session (no cross-session '
      'leak)',
      (tester) async {
        tester.view.physicalSize = const Size(900, 760);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        final dataset = QaMockDataset.load();
        final sdk = QaSdkClient(dataset);
        final ws = QaWebSocketService();
        final container = ProviderContainer(
          overrides: qaOverrides(
            client: sdk,
            websocket: ws,
            tts: QaTtsNotifier(),
          ),
        );
        addTearDown(container.dispose);
        addTearDown(ws.close);

        await _pumpComposerSurface(tester, container, 'qa-chat-short');
        await _waitChatSettled(tester, container, 'qa-chat-short');
        await pumpQaFrames(tester);

        await tester.enterText(find.byType(TextField).first, 'draft for short');
        await pumpQaFrames(tester);
        expect(
          tester
              .widget<TextField>(find.byType(TextField).first)
              .controller!
              .text,
          'draft for short',
        );

        await _pumpComposerSurface(tester, container, 'qa-chat-empty');
        await _waitChatSettled(
          tester,
          container,
          'qa-chat-empty',
          requireMessages: false,
        );
        await pumpQaFrames(tester);
        expect(
          tester
              .widget<TextField>(find.byType(TextField).first)
              .controller!
              .text,
          '',
          reason: 'the short session draft must not leak into the empty one',
        );

        await _pumpComposerSurface(tester, container, 'qa-chat-short');
        await pumpQaFrames(tester, frames: 6);
        expect(
          tester
              .widget<TextField>(find.byType(TextField).first)
              .controller!
              .text,
          'draft for short',
        );
      },
    );
  });

  // ---------------------------------------------------------------------
  // Session column UAT
  // ---------------------------------------------------------------------
  group('session column UAT', () {
    testWidgets(
      'mock dataset sessions group by project, sort by recency, and render '
      'their message counts',
      (tester) async {
        await _pumpColumn(tester);
        expect(find.byKey(const ValueKey('session-column')), findsOneWidget);
        expect(
          find.byKey(const ValueKey('session-group-qa-project-1')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-empty')),
          findsOneWidget,
        );

        // Order by last_activity desc: long > short > empty.
        double y(String id) =>
            tester.getRect(find.byKey(ValueKey('session-row-$id'))).top;
        expect(y('qa-chat-long'), lessThan(y('qa-chat-short')));
        expect(y('qa-chat-short'), lessThan(y('qa-chat-empty')));

        // Rows show message counts from the list payload.
        expect(find.textContaining('420 msgs'), findsOneWidget);
        expect(find.textContaining('6 msgs'), findsOneWidget);
        expect(find.textContaining(RegExp(r'^0 msgs')), findsOneWidget);
        // Contract delta 2026-12-28 (session-citizens decision B3): voice
        // sessions no longer render in the session column — they live on the
        // employee page calls tab. The fixture stays in the fetch, hidden here.
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-voice')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('session-row-archived-qa-chat-voice')),
          findsNothing,
        );
      },
    );

    testWidgets(
      'clicking a row selects it and the active filter narrows to it',
      (tester) async {
        final env = await _pumpColumn(tester);
        await tester.tap(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
        );
        await pumpQaFrames(tester);
        expect(env.container.read(activeSessionProvider)?.id, 'qa-chat-short');

        // Header rework 2026-12-29 (C4): the status filter lives in the popover.
        await tester.tap(find.byKey(const ValueKey('session-filter-button')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('session-filter-active')));
        await pumpQaFrames(tester);
        await tester.tap(find.byKey(const ValueKey('session-filter-close')));
        await tester.pumpAndSettle();
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-empty')),
          findsNothing,
        );
      },
    );

    testWidgets(
      'collapsing a project group hides its rows and aggregates badges, then '
      'expands back',
      (tester) async {
        final env = await _pumpColumn(tester);
        env.container.read(sessionRunStatusProvider.notifier).state = const {
          'qa-chat-long': SessionRunStatus.running,
          'qa-chat-short': SessionRunStatus.error,
        };
        await pumpQaFrames(tester);

        await tester.tap(
          find.byKey(const ValueKey('session-group-qa-project-1-collapse')),
        );
        await pumpQaFrames(tester);
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('session-group-qa-project-1')),
          findsOneWidget,
        );
        expect(
          find.byKey(
            const ValueKey('session-group-qa-project-1-badge-running'),
          ),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-group-qa-project-1-badge-error')),
          findsOneWidget,
        );

        await tester.tap(
          find.byKey(const ValueKey('session-group-qa-project-1-collapse')),
        );
        await pumpQaFrames(tester);
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
          findsOneWidget,
        );
      },
    );

    testWidgets(
      'default origin view excludes voice from the column; human still '
      'narrows the fetch and all refetches everything',
      (tester) async {
        final env = await _pumpColumn(tester, height: 1100);
        // #340 default is 'all'; contract delta 2026-12-28 (session-citizens
        // decision B3): voice rows live on the employee page calls tab, so
        // they never render in the session column at any origin filter.
        expect(env.container.read(sessionProvider).originFilter, 'all');
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-voice')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('session-row-archived-qa-chat-voice')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('session-row-archived-qa-chat-long')),
          findsNothing,
        );

        // Narrow to human: the fetch is narrowed server-side. Header rework
        // 2026-12-29 (C4): the origin control lives in the filter popover.
        await tester.tap(find.byKey(const ValueKey('session-filter-button')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('session-origin-filter')));
        await pumpQaFrames(tester);
        await tester.tap(find.text('origin: human').last);
        await tester.pumpAndSettle();
        await pumpQaFrames(tester, frames: 8);
        expect(env.client.originCalls, contains('tui,cli,gui'));
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-voice')),
          findsNothing,
        );

        // Close the popover (a nested origin menu selection keeps it open),
        // then reopen for the second selection.
        await tester.tap(find.byKey(const ValueKey('session-filter-close')));
        await tester.pumpAndSettle();

        // Back to all: refetches everything; voice stays out of the column.
        await tester.tap(find.byKey(const ValueKey('session-filter-button')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('session-origin-filter')));
        await pumpQaFrames(tester);
        await tester.tap(find.text('origin: all').last);
        await tester.pumpAndSettle();
        await pumpQaFrames(tester, frames: 8);
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-voice')),
          findsNothing,
        );
        expect(
          find.byKey(const ValueKey('session-row-archived-qa-chat-voice')),
          findsNothing,
        );
      },
    );

    testWidgets(
      'needs review filter shows the session with staged pending changes',
      (tester) async {
        await _pumpColumn(tester);
        // Header rework 2026-12-29 (C4): filters live in the filter popover.
        await tester.tap(find.byKey(const ValueKey('session-filter-button')));
        await tester.pumpAndSettle();
        await tester.tap(
          find.byKey(const ValueKey('session-filter-needs-review')),
        );
        await tester.pump();
        // Dismiss the popover so the list is unobstructed.
        await tester.tap(find.byKey(const ValueKey('session-filter-close')));
        await tester.pumpAndSettle();
        // Staggered pending-changes timers resolve within ~4.5s.
        await tester.pump(const Duration(seconds: 5));
        await pumpQaFrames(tester, frames: 8);

        expect(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
          findsNothing,
        );
        // Flush any remaining stagger timers at teardown.
        await tester.pump(const Duration(seconds: 5));
      },
    );

    testWidgets(
      'hovering anywhere on a row reveals the info affordance and opens the '
      'session detail dialog',
      (tester) async {
        final env = await _pumpColumn(tester);
        final row = find.byKey(const ValueKey('session-row-qa-chat-long'));
        final info = find.descendant(
          of: row,
          matching: find.byKey(const ValueKey('session-row-info')),
        );
        expect(info, findsOneWidget);
        AnimatedOpacity opacityOf() => tester.widget<AnimatedOpacity>(
          find.ancestor(of: info, matching: find.byType(AnimatedOpacity)),
        );
        expect(opacityOf().opacity, 0.0);

        final gesture = await tester.createGesture(
          kind: PointerDeviceKind.mouse,
        );
        await gesture.addPointer(location: Offset.zero);
        addTearDown(gesture.removePointer);
        await gesture.moveTo(tester.getCenter(row));
        await tester.pump();
        await pumpQaFrames(tester, frames: 4);
        expect(
          opacityOf().opacity,
          1.0,
          reason: 'row hover must reveal the info button, not only hover on i',
        );

        await tester.tap(info);
        await pumpQaFrames(tester, frames: 8);
        expect(
          find.byKey(const ValueKey('session-detail-dialog')),
          findsOneWidget,
        );
        expect(
          tester
              .widget<Text>(find.byKey(const ValueKey('session-detail-name')))
              .data,
          contains('long transcript'),
        );
        expect(
          env.container.read(activeSessionProvider),
          isNull,
          reason: 'opening details must not change the selection',
        );
        await tester.tap(find.byKey(const ValueKey('session-detail-close')));
        await pumpQaFrames(tester, frames: 6);
        expect(
          find.byKey(const ValueKey('session-detail-dialog')),
          findsNothing,
        );
      },
    );

    testWidgets(
      'rename through the row context menu updates the mock session title',
      (tester) async {
        final env = await _pumpColumn(tester);
        final row = find.byKey(const ValueKey('session-row-qa-chat-long'));
        await tester.longPress(row);
        await pumpQaFrames(tester, frames: 6);
        await tester.tap(find.text('rename'));
        await pumpQaFrames(tester, frames: 6);
        expect(find.text('rename session'), findsOneWidget);
        await tester.enterText(find.byType(TextField).first, 'qa renamed');
        await tester.tap(find.text('rename').last);
        await pumpQaFrames(tester, frames: 10);

        expect(env.client.renamed, ['qa-chat-long:qa renamed']);
        expect(find.text('qa renamed'), findsOneWidget);
        expect(
          env.container.read(statusMessageProvider),
          'renamed: qa renamed',
        );
        await _flushStatusTimer(tester);
      },
    );

    testWidgets(
      'archive confirms, marks the row archived, and unarchive restores it',
      (tester) async {
        final env = await _pumpColumn(tester, height: 1100);
        await tester.longPress(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
        );
        await pumpQaFrames(tester, frames: 6);
        await tester.tap(find.text('archive'));
        await pumpQaFrames(tester, frames: 6);
        expect(find.text('archive session?'), findsOneWidget);
        await tester.tap(find.text('archive').last);
        await pumpQaFrames(tester, frames: 10);

        expect(env.client.archiveCalls, ['qa-chat-short:true']);
        expect(
          find.byKey(const ValueKey('session-row-archived-qa-chat-short')),
          findsOneWidget,
        );
        expect(
          env.container.read(statusMessageProvider),
          'archived: short transcript - markdown and tool-call bubbles',
        );
        await _flushStatusTimer(tester);

        await tester.longPress(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
        );
        await pumpQaFrames(tester, frames: 6);
        expect(find.text('unarchive'), findsOneWidget);
        await tester.tap(find.text('unarchive'));
        await pumpQaFrames(tester, frames: 10);
        expect(env.client.archiveCalls, contains('qa-chat-short:false'));
        expect(
          find.byKey(const ValueKey('session-row-archived-qa-chat-short')),
          findsNothing,
        );
        await _flushStatusTimer(tester);
      },
    );

    testWidgets(
      'delete permanently confirms and removes the row from the column',
      (tester) async {
        final env = await _pumpColumn(tester);
        await tester.longPress(
          find.byKey(const ValueKey('session-row-qa-chat-empty')),
        );
        await pumpQaFrames(tester, frames: 6);
        await tester.tap(find.text('delete permanently'));
        await pumpQaFrames(tester, frames: 6);
        expect(find.text('delete permanently?'), findsOneWidget);
        await tester.tap(find.text('delete'));
        await pumpQaFrames(tester, frames: 10);

        expect(env.client.deleted, ['qa-chat-empty']);
        expect(
          find.byKey(const ValueKey('session-row-qa-chat-empty')),
          findsNothing,
        );
        expect(
          env.container.read(statusMessageProvider),
          'deleted: empty session - placeholder state',
        );
        await _flushStatusTimer(tester);
      },
    );

    testWidgets(
      'new-session modal creates a session in qa-project-1 and activates it',
      (tester) async {
        final env = await _pumpColumn(tester);
        await tester.tap(find.byKey(const ValueKey('session-new')));
        await pumpQaFrames(tester, frames: 10);
        expect(
          find.byKey(const ValueKey('new-session-project-qa-project-1')),
          findsOneWidget,
        );
        // Owner copy rule: lowercase section labels, hyphens not em-dashes.
        expect(find.text('all projects'), findsOneWidget);
        expect(find.text('ALL PROJECTS'), findsNothing);
        expect(find.text('RECENT'), findsNothing);
        expect(
          find.textContaining('unbound scratch session - nothing to tie it to'),
          findsOneWidget,
        );
        await tester.tap(
          find.byKey(const ValueKey('new-session-project-qa-project-1')),
        );
        await pumpQaFrames(tester, frames: 12);

        expect(env.client.created, hasLength(1));
        expect(env.client.created.single['project_id'], 'qa-project-1');
        expect(env.container.read(activeSessionProvider)?.id, 'qa-created-1');
        await pumpQaFrames(tester, frames: 8);
        expect(
          find.byKey(const ValueKey('session-row-qa-created-1')),
          findsOneWidget,
        );
      },
    );

    testWidgets(
      'project group info dialog shows the dataset project path/id/count',
      (tester) async {
        await _pumpColumn(tester);
        await tester.tap(
          find.byKey(const ValueKey('session-group-qa-project-1-info')),
        );
        await pumpQaFrames(tester, frames: 8);
        expect(
          tester
              .widget<Text>(find.byKey(const ValueKey('project-info-path')))
              .data,
          '/Volumes/tmp/qa-project-1',
        );
        expect(
          tester
              .widget<Text>(find.byKey(const ValueKey('project-info-id')))
              .data,
          'qa-project-1',
        );
        expect(
          tester
              .widget<Text>(find.byKey(const ValueKey('project-info-count')))
              .data,
          '3',
        );
        await tester.tap(find.byKey(const ValueKey('project-info-close')));
        await pumpQaFrames(tester);
      },
    );

    testWidgets(
      'project group info dialog renders just-now activity without "just now ago"',
      (tester) async {
        final now = DateTime.now().toUtc().toIso8601String();
        await _pumpColumn(
          tester,
          sessionRowsOverride: [
            {
              'id': 'qa-recent',
              'name': 'recent session',
              'description': 'recent session',
              'created_at': now,
              'last_activity': now,
              'project_id': 'qa-project-1',
              'project_path': '/Volumes/tmp/qa-project-1',
              'origin': 'gui',
              'archived': false,
              'message_count': 1,
            },
          ],
        );
        await tester.tap(
          find.byKey(const ValueKey('session-group-qa-project-1-info')),
        );
        await pumpQaFrames(tester, frames: 8);
        expect(
          tester
              .widget<Text>(find.byKey(const ValueKey('project-info-activity')))
              .data,
          'just now',
        );
      },
    );

    testWidgets(
      'selecting sessions in the column switches the transcript, holds each '
      'session bottom-anchored, and restores the departed session offset',
      (tester) async {
        tester.view.physicalSize = const Size(1100, 800);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        final dataset = QaMockDataset.load();
        final sdk = QaSdkClient(dataset);
        final ws = QaWebSocketService();
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWithValue(sdk),
            websocketProvider.overrideWithValue(ws),
            sessionProvider.overrideWith(
              (ref) => SessionNotifier(sdkClient: sdk, websocket: ws),
            ),
            activeProjectProvider.overrideWith(
              (_) => Project.fromJson(dataset.projects.first),
            ),
            ttsProvider.overrideWith((ref) => QaTtsNotifier()),
          ],
        );
        addTearDown(container.dispose);
        addTearDown(ws.close);
        await tester.runAsync(() async {
          await container.read(sessionProvider.notifier).loadSessions();
        });
        container.read(activeSessionProvider.notifier).state = dataset.session(
          'qa-chat-long',
        );

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(body: _SessionSwitchHarness()),
            ),
          ),
        );
        await _waitChatSettled(tester, container, 'qa-chat-long');
        await pumpQaFrames(tester, frames: 6);

        var controller = tester
            .widget<ListView>(
              find.byKey(const ValueKey('chat-list-qa-chat-long')),
            )
            .controller!;
        controller.jumpTo(500);
        await tester.pump();
        await pumpQaFrames(tester);

        // Column click switches the transcript to the short session at bottom.
        await tester.tap(
          find.byKey(const ValueKey('session-row-qa-chat-short')),
        );
        await _waitChatSettled(tester, container, 'qa-chat-short');
        await pumpQaFrames(tester, frames: 8);
        controller = tester
            .widget<ListView>(
              find.byKey(const ValueKey('chat-list-qa-chat-short')),
            )
            .controller!;
        expect(controller.offset, 0.0);
        expect(_bubbleContaining('smoke test passed'), findsOneWidget);

        // Switching back restores the long session's remembered offset.
        await tester.tap(
          find.byKey(const ValueKey('session-row-qa-chat-long')),
        );
        await pumpQaFrames(tester, frames: 12);
        controller = tester
            .widget<ListView>(
              find.byKey(const ValueKey('chat-list-qa-chat-long')),
            )
            .controller!;
        expect(controller.offset, closeTo(500, 2));
      },
    );

    testWidgets(
      'keyboard navigation scrolls the cursor row into view on a tall list',
      (tester) async {
        await _pumpColumn(
          tester,
          sessionRowsOverride: _manySessionRows(15),
          height: 420,
        );
        final focus = tester.widget<Focus>(
          find.byKey(const ValueKey('session-column-focus')),
        );
        focus.focusNode!.requestFocus();
        await tester.pump();

        for (var i = 0; i < 20; i++) {
          await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
          await tester.pump(const Duration(milliseconds: 30));
        }
        await tester.pump(const Duration(milliseconds: 400));
        await pumpQaFrames(tester, frames: 6);

        final lastRow = find.byKey(const ValueKey('session-row-qa-k-14'));
        expect(
          lastRow,
          findsOneWidget,
          reason: 'keyboard cursor must bring the last row into the tree',
        );
        final columnRect = tester.getRect(
          find.byKey(const ValueKey('session-column')),
        );
        final rowRect = tester.getRect(lastRow);
        expect(rowRect.top, greaterThanOrEqualTo(columnRect.top));
        expect(rowRect.bottom, lessThanOrEqualTo(columnRect.bottom + 1));
      },
    );
  });

  // ---------------------------------------------------------------------
  // Drawer session tab copy regression
  // ---------------------------------------------------------------------
  group('drawer session tab copy', () {
    testWidgets(
      'points at the row i as session details (not project info) and shows '
      'the cached default model',
      (tester) async {
        final dataset = QaMockDataset.load();
        final sdk = QaSdkClient(dataset);
        final ws = QaWebSocketService();
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWithValue(sdk),
            websocketProvider.overrideWithValue(ws),
          ],
        );
        addTearDown(container.dispose);
        addTearDown(ws.close);
        container.read(activeSessionProvider.notifier).state = dataset.session(
          'qa-chat-long',
        );

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(
                body: SizedBox(width: 320, child: DrawerSessionTabBody()),
              ),
            ),
          ),
        );
        await tester.pump(const Duration(seconds: 2));
        await pumpQaFrames(tester, frames: 4);

        expect(
          find.textContaining("'i' opens session details"),
          findsOneWidget,
        );
        expect(find.textContaining('opens project info'), findsNothing);
        expect(find.textContaining('qa-model-1'), findsOneWidget);
      },
    );
  });
}
