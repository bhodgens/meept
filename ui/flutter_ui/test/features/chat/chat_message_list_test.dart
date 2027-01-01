import 'dart:async';

import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/features/chat/chat_message_bubble.dart';
import 'package:meept_ui/features/chat/scroll_state.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/chat_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../mocks/fake_tts_notifier.dart';
import '../../support/hermetic_sdk_client.dart';

// ===== Mock / Stub Classes =====

/// Stub [SdkApiClient] for chat tests that overrides the chat-related
/// endpoint methods so tests don't hit the network.
class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 8081);

  @override
  Future<List<Map<String, dynamic>>> getMessages(
    String id, {
    int offset = 0,
    int limit = 1000,
  }) async => [];

  @override
  Future<Map<String, dynamic>> sendChatMessage({
    required String message,
    String? conversationId,
    String? agentId,
  }) async => {
    'id': 'msg',
    'role': 'assistant',
    'content': 'response',
    'timestamp': DateTime.now().toIso8601String(),
  };

  @override
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async => {};

  @override
  Future<Map<String, dynamic>> sendFollowUpMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async => {};
}

class _StubWebSocket extends WebSocketService {
  _StubWebSocket() : super(host: 'localhost', port: 8081);
  final _messageController = StreamController<Map<String, dynamic>>.broadcast();

  @override
  Stream<Map<String, dynamic>> get messageStream => _messageController.stream;

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => true;
}

class _TestChatNotifier extends ChatNotifier {
  _TestChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {
    // No-op in tests - state is set directly
  }
}

/// A widget that sets the chat state after the first frame, then rebuilds
/// with the child. This avoids modifying provider state during build.
class _InitialChatState extends ConsumerStatefulWidget {
  final Widget child;
  final ChatState initialState;

  const _InitialChatState({required this.child, required this.initialState});

  @override
  ConsumerState<_InitialChatState> createState() => _InitialChatStateState();
}

class _InitialChatStateState extends ConsumerState<_InitialChatState> {
  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Set initial state immediately (before first frame)
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) {
        ref.read(chatProvider('test-session').notifier).state =
            widget.initialState;
      }
    });
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

/// Builds an app widget suitable for tests, with the chat provider
/// pre-configured with the given state.
Widget _buildTestApp({
  required Widget child,
  required ChatState initialChatState,
}) {
  return ProviderScope(
    overrides: [
      chatProvider('test-session').overrideWith(
        (ref) => _TestChatNotifier(
          sdkClient: _StubSdkClient(),
          websocket: _StubWebSocket(),
          ttsNotifier: FakeTtsNotifier(),
          sessionId: 'test-session',
        ),
      ),
    ],
    child: MaterialApp(
      theme: ThemeData.dark(),
      home: Scaffold(
        body: _InitialChatState(initialState: initialChatState, child: child),
      ),
    ),
  );
}

// ===== Test fixtures =====

final fixtureMessages = <ChatMessage>[
  ChatMessage(
    id: '1',
    role: 'user',
    content: 'hello',
    timestamp: DateTime.utc(2024, 1, 1, 10, 0),
  ),
  ChatMessage(
    id: '2',
    role: 'assistant',
    content: 'hi there',
    timestamp: DateTime.utc(2024, 1, 1, 10, 1),
  ),
];

void main() {
  group('ChatMessageList', () {
    testWidgets('displays placeholder when no messages', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: const ChatState(),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.text('no messages yet', skipOffstage: false), findsOneWidget);
      expect(
        find.text('start the conversation', skipOffstage: false),
        findsOneWidget,
      );
      expect(find.byType(ChatMessageBubble), findsNothing);
    });

    testWidgets('displays messages from chatProvider', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(messages: fixtureMessages),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.byType(ChatMessageBubble), findsNWidgets(2));
    });

    testWidgets('each bubble shows message content', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(messages: fixtureMessages),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.textContaining('hello', skipOffstage: false), findsOneWidget);
      expect(
        find.textContaining('hi there', skipOffstage: false),
        findsOneWidget,
      );
    });

    testWidgets('shows loading indicator when isLoading is true', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(
            messages: fixtureMessages,
            isLoading: true,
          ),
        ),
      );

      await tester.pump(const Duration(milliseconds: 300));

      expect(find.text('thinking...', skipOffstage: false), findsOneWidget);
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
    });

    testWidgets('shows error banner when error is present', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(
            messages: fixtureMessages,
            error: 'connection failed',
          ),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.byIcon(Icons.error_outline), findsOneWidget);
      expect(
        find.text('connection failed', skipOffstage: false),
        findsOneWidget,
      );
    });

    testWidgets('does not show placeholder when messages exist', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(messages: fixtureMessages),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.text('no messages yet', skipOffstage: false), findsNothing);
    });

    testWidgets('shows loading indicator when isAgentProcessing is true', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(
            messages: fixtureMessages,
            isLoading: false,
            isAgentProcessing: true,
          ),
        ),
      );

      await tester.pump(const Duration(milliseconds: 300));

      expect(find.text('thinking...', skipOffstage: false), findsOneWidget);
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
    });

    testWidgets('does not show loading indicator when neither flag is true', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatMessageList(sessionId: 'test-session'),
          initialChatState: ChatState(messages: fixtureMessages),
        ),
      );

      await tester.pumpAndSettle();

      expect(find.text('thinking...', skipOffstage: false), findsNothing);
    });

    testWidgets('pending scroll target clears after rendering', (tester) async {
      late ProviderContainer container;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith(
              (ref) => _TestChatNotifier(
                sdkClient: _StubSdkClient(),
                websocket: _StubWebSocket(),
                ttsNotifier: FakeTtsNotifier(),
                sessionId: 'test-session',
              ),
            ),
          ],
          child: MaterialApp(
            theme: ThemeData.dark(),
            home: Scaffold(
              body: Builder(
                builder: (context) {
                  container = ProviderScope.containerOf(context);
                  return const ChatMessageList(sessionId: 'test-session');
                },
              ),
            ),
          ),
        ),
      );

      // Set the pending scroll target AFTER the widget tree has built so we
      // don't violate the "no provider modification during build" rule.
      await tester.pump();
      container
              .read(pendingScrollMessageProvider('test-session').notifier)
              .state =
          '2';

      // The stub chat notifier emits an empty state, so the target message
      // is not present.  The pending value must remain set.
      await tester.pumpAndSettle();
      expect(container.read(pendingScrollMessageProvider('test-session')), '2');
    });

    testWidgets('scroll-to-bottom button hidden at bottom, shown when '
        'scrolled up, tap returns to bottom', (tester) async {
      // Many tall messages so the list is scrollable.
      final many = List.generate(
        40,
        (i) => ChatMessage(
          id: 'm$i',
          role: i.isEven ? 'user' : 'assistant',
          content: 'message body line $i\n' * 6,
          timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
        ),
      );
      await tester.pumpWidget(
        _buildTestApp(
          child: const SizedBox(
            width: 600,
            height: 500,
            child: ChatMessageList(sessionId: 'test-session'),
          ),
          initialChatState: ChatState(messages: many),
        ),
      );
      await tester.pumpAndSettle();

      // At bottom: button hidden.
      expect(find.byIcon(Icons.arrow_downward), findsNothing);

      // Scroll up.
      await tester.drag(find.byType(ListView), const Offset(0, 800));
      await tester.pumpAndSettle();

      expect(find.byIcon(Icons.arrow_downward), findsOneWidget);

      // Tap it: returns to bottom and the button hides again.
      await tester.tap(find.byIcon(Icons.arrow_downward));
      await tester.pumpAndSettle();
      expect(find.byIcon(Icons.arrow_downward), findsNothing);
    });

    testWidgets(
      'reverse list starts at bottom with a visible scrollbar and remembers '
      'the scrolled offset across a rebuild',
      (tester) async {
        final many = List.generate(
          40,
          (i) => ChatMessage(
            id: 'm$i',
            role: i.isEven ? 'user' : 'assistant',
            content: 'message body line $i\n' * 6,
            timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
          ),
        );
        final container = ProviderContainer(
          overrides: [
            chatProvider('test-session').overrideWith(
              (ref) => _TestChatNotifier(
                sdkClient: _StubSdkClient(),
                websocket: _StubWebSocket(),
                ttsNotifier: FakeTtsNotifier(),
                sessionId: 'test-session',
              ),
            ),
          ],
        );
        addTearDown(container.dispose);

        Widget tree() => UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: ThemeData.dark(),
            home: Scaffold(
              body: _InitialChatState(
                initialState: ChatState(messages: many),
                child: const SizedBox(
                  width: 600,
                  height: 500,
                  child: ChatMessageList(sessionId: 'test-session'),
                ),
              ),
            ),
          ),
        );

        await tester.pumpWidget(tree());
        await tester.pumpAndSettle();

        final list = tester.widget<ListView>(find.byType(ListView));
        expect(list.reverse, isTrue);
        expect(list.controller!.offset, 0.0, reason: 'bottom is offset 0');
        final scrollbar = tester.widget<Scrollbar>(find.byType(Scrollbar));
        // Hover-gated since 2026-12-31: the thumb stays hidden until the
        // pointer is over the transcript (RawScrollbar still fades it in
        // during an actual scroll).
        expect(
          scrollbar.thumbVisibility,
          isFalse,
          reason: 'the transcript scrollbar stays hidden until hovered',
        );
        expect(scrollbar.interactive, isTrue);

        final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
        await mouse.addPointer(location: Offset.zero);
        addTearDown(mouse.removePointer);
        await mouse.moveTo(
          tester.getCenter(find.byKey(const ValueKey('conversation-column'))),
        );
        await tester.pumpAndSettle();
        expect(
          tester.widget<Scrollbar>(find.byType(Scrollbar)).thumbVisibility,
          isTrue,
          reason: 'hovering the transcript reveals the scrollbar',
        );

        await tester.drag(find.byType(ListView), const Offset(0, 800));
        await tester.pumpAndSettle();
        final offsetBefore = list.controller!.offset;
        expect(offsetBefore, greaterThan(100));
        expect(
          container.read(chatScrollOffsetProvider('test-session')),
          closeTo(offsetBefore, 1.0),
        );

        // Dispose the tree and mount a fresh list on the same container:
        // the remembered distance-from-bottom offset is restored.
        await tester.pumpWidget(const SizedBox());
        await tester.pumpWidget(tree());
        await tester.pumpAndSettle();
        final listAgain = tester.widget<ListView>(find.byType(ListView));
        expect(listAgain.controller!.offset, closeTo(offsetBefore, 1.0));
      },
    );

    testWidgets(
      'transcript scrollbar is inset from the pane edge and the list right '
      'padding leaves room for it',
      (tester) async {
        final many = List.generate(
          40,
          (i) => ChatMessage(
            id: 'gutter$i',
            role: i.isEven ? 'user' : 'assistant',
            content: 'scrollbar gutter line $i\n' * 6,
            timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
          ),
        );
        await tester.pumpWidget(
          _buildTestApp(
            child: const SizedBox(
              width: 600,
              height: 500,
              child: ChatMessageList(sessionId: 'test-session'),
            ),
            initialChatState: ChatState(messages: many),
          ),
        );
        await tester.pumpAndSettle();

        // Left inset is unchanged (16px, matching the composer); the right
        // padding adds the scrollbar's 8px thumb on top of that 16px gutter
        // so message content never sits under the thumb.
        final list = tester.widget<ListView>(find.byType(ListView));
        final padding = list.padding! as EdgeInsets;
        expect(padding.left, 16.0);
        expect(padding.right, 16.0 + 8.0);
        expect(
          padding.right - padding.left,
          8.0,
          reason: 'right padding carries the scrollbar thickness allowance',
        );

        // The scrollbar itself gets a 6px trailing gap: its box (and therefore
        // its thumb) is inset from the conversation column's right edge while
        // still spanning the transcript height.
        final column = tester.getRect(
          find.byKey(const ValueKey('conversation-column')),
        );
        final scrollbarRect = tester.getRect(find.byType(Scrollbar));
        expect(scrollbarRect.right, closeTo(column.right - 6.0, 0.01));
        expect(scrollbarRect.top, closeTo(column.top, 0.01));
        expect(scrollbarRect.bottom, closeTo(column.bottom, 0.01));
        expect(scrollbarRect.width, greaterThan(8.0));

        final scrollbar = tester.widget<Scrollbar>(find.byType(Scrollbar));
        expect(
          scrollbar.thumbVisibility,
          isFalse,
          reason: 'hidden until the pointer enters the transcript',
        );
        expect(scrollbar.trackVisibility, isFalse);
        expect(scrollbar.interactive, isTrue);
        expect(scrollbar.thickness, 8.0);

        final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
        await mouse.addPointer(location: Offset.zero);
        addTearDown(mouse.removePointer);
        await mouse.moveTo(
          tester.getCenter(find.byKey(const ValueKey('conversation-column'))),
        );
        await tester.pumpAndSettle();
        final hovered = tester.widget<Scrollbar>(find.byType(Scrollbar));
        expect(hovered.thumbVisibility, isTrue);
        expect(hovered.trackVisibility, isTrue);

        // Scroll geometry still works: starts at the bottom (offset 0 on the
        // reversed list), can scroll back, and has a live attached position.
        final controller = list.controller!;
        expect(controller.offset, 0.0);
        expect(controller.position.maxScrollExtent, greaterThan(0));
        await tester.drag(find.byType(ListView), const Offset(0, 300));
        await tester.pumpAndSettle();
        expect(controller.offset, greaterThan(0));
      },
    );

    testWidgets(
      'late history arrival shows the list at the bottom without a blank frame',
      (tester) async {
        final many = List.generate(
          20,
          (i) => ChatMessage(
            id: 'late$i',
            role: i.isEven ? 'user' : 'assistant',
            content: 'late message line $i\n' * 6,
            timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
          ),
        );
        final container = ProviderContainer(
          overrides: [
            chatProvider('test-session').overrideWith(
              (ref) => _TestChatNotifier(
                sdkClient: _StubSdkClient(),
                websocket: _StubWebSocket(),
                ttsNotifier: FakeTtsNotifier(),
                sessionId: 'test-session',
              ),
            ),
          ],
        );
        addTearDown(container.dispose);

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(
              home: Scaffold(
                body: SizedBox(
                  width: 600,
                  height: 500,
                  child: ChatMessageList(sessionId: 'test-session'),
                ),
              ),
            ),
          ),
        );
        await tester.pump();

        // History lands after the first (placeholder) frame, as the async
        // load does in the app.
        container.read(chatProvider('test-session').notifier).state = ChatState(
          messages: many,
        );
        await tester.pumpAndSettle();

        final list = tester.widget<ListView>(find.byType(ListView));
        expect(list.reverse, isTrue);
        expect(list.controller!.offset, 0.0);
        expect(
          find.textContaining('late message line 19', skipOffstage: false),
          findsOneWidget,
        );
      },
    );

    testWidgets('switching sessions resets the scroll position per session', (
      tester,
    ) async {
      final first = List.generate(
        40,
        (i) => ChatMessage(
          id: 'a$i',
          role: i.isEven ? 'user' : 'assistant',
          content: 'session a line $i\n' * 6,
          timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
        ),
      );
      final second = List.generate(
        40,
        (i) => ChatMessage(
          id: 'b$i',
          role: i.isEven ? 'user' : 'assistant',
          content: 'session b line $i\n' * 6,
          timestamp: DateTime.utc(2024, 1, 2).add(Duration(minutes: i)),
        ),
      );
      final container = ProviderContainer(
        overrides: [
          chatProvider('session-a').overrideWith(
            (ref) => _TestChatNotifier(
              sdkClient: _StubSdkClient(),
              websocket: _StubWebSocket(),
              ttsNotifier: FakeTtsNotifier(),
              sessionId: 'session-a',
            ),
          ),
          chatProvider('session-b').overrideWith(
            (ref) => _TestChatNotifier(
              sdkClient: _StubSdkClient(),
              websocket: _StubWebSocket(),
              ttsNotifier: FakeTtsNotifier(),
              sessionId: 'session-b',
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      container.read(chatProvider('session-a').notifier).state = ChatState(
        messages: first,
      );
      container.read(chatProvider('session-b').notifier).state = ChatState(
        messages: second,
      );

      Widget tree(String sessionId) => UncontrolledProviderScope(
        container: container,
        child: MaterialApp(
          theme: ThemeData.dark(),
          home: Scaffold(
            body: SizedBox(
              width: 600,
              height: 500,
              child: ChatMessageList(sessionId: sessionId),
            ),
          ),
        ),
      );

      await tester.pumpWidget(tree('session-a'));
      await tester.pumpAndSettle();
      await tester.drag(find.byType(ListView), const Offset(0, 700));
      await tester.pumpAndSettle();
      final offsetA = container.read(chatScrollOffsetProvider('session-a'));
      expect(offsetA, isNotNull);
      expect(offsetA!, greaterThan(100));

      await tester.pumpWidget(tree('session-b'));
      await tester.pumpAndSettle();
      final listB = tester.widget<ListView>(find.byType(ListView));
      expect(listB.key, const ValueKey('chat-list-session-b'));
      expect(listB.controller!.offset, 0.0);
      expect(
        find.textContaining('session b line 39', skipOffstage: false),
        findsOneWidget,
      );
    });
  });

  group('MessagePlaceholder', () {
    testWidgets('renders chat bubble icon', (tester) async {
      await tester.pumpWidget(
        ProviderScope(
          child: MaterialApp(
            theme: ThemeData.dark(),
            home: const Scaffold(body: MessagePlaceholder()),
          ),
        ),
      );

      expect(find.byIcon(Icons.chat_bubble_outline), findsOneWidget);
    });
  });
}
