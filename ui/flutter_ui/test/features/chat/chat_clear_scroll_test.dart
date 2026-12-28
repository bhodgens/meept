import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/features/chat/scroll_state.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/chat_provider.dart';
import 'package:meept_ui/providers/tts_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../mocks/mock_websocket_service.dart';

const _sessionId = 'clear-scroll';

/// Stub SDK client: `getClientConfig` is answered inline so the notifier's
/// best-effort liveness fetch never leaves a pending Dio timer behind.
class _StubSdkClient extends SdkApiClient {
  _StubSdkClient() : super(host: 'localhost', port: 8081);

  @override
  Future<String> getClientConfig() async => '';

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
  }) async => {};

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

class _StubTtsNotifier extends StateNotifier<TtsState> implements TtsNotifier {
  _StubTtsNotifier() : super(TtsState.idle);
  @override
  Future<bool> initialize() async => true;
  @override
  Future<void> speak(String text) async {}
  @override
  Future<void> stop() async {}
  @override
  Future<void> setVolume(double volume) async {}
  @override
  Future<void> setSpeed(double speed) async {}
  @override
  Future<void> setPitch(double pitch) async {}
  @override
  Future<void> setVoice(String voiceName) async {}
  @override
  Future<List<Map<String, dynamic>>> getVoices() async => [];
  @override
  Future<void> setEnabled(bool value) async {}
  @override
  Future<void> setBehaviorSettings({
    required bool interrupt,
    required bool queue,
    int? maxQueueSize,
  }) async {}
  @override
  Future<void> toggleTts() async {}
  @override
  bool get enabled => false;
  @override
  bool get isAvailable => false;
  @override
  bool get isSpeaking => false;
  double get volume => 1.0;
}

/// [ChatNotifier] whose history load is a no-op; tests drive `state` directly.
class _TestChatNotifier extends ChatNotifier {
  _TestChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {
    // No-op — state is set directly by the tests.
  }
}

List<ChatMessage> _manyMessages(int count) => List.generate(
  count,
  (i) => ChatMessage(
    id: 'msg-$i',
    role: i.isEven ? 'user' : 'assistant',
    content: 'clear-scroll body $i\n' * 8,
    timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
  ),
);

ProviderContainer _makeContainer() => ProviderContainer(
  overrides: [
    chatProvider(_sessionId).overrideWith(
      (ref) => _TestChatNotifier(
        sdkClient: _StubSdkClient(),
        websocket: MockWebSocketService(),
        ttsNotifier: _StubTtsNotifier(),
        sessionId: _sessionId,
      ),
    ),
  ],
);

Widget _app(ProviderContainer container) => UncontrolledProviderScope(
  container: container,
  child: MaterialApp(
    theme: ThemeData.dark(),
    home: const Scaffold(
      body: Center(
        child: SizedBox(
          width: 600,
          height: 480,
          child: ChatMessageList(sessionId: _sessionId),
        ),
      ),
    ),
  ),
);

/// Pump a bounded number of frames. Preferred over `pumpAndSettle` because
/// the mid-turn trailing slot hosts an indeterminate progress spinner.
Future<void> _pumpFrames(
  WidgetTester tester, {
  int frames = 6,
  Duration step = const Duration(milliseconds: 50),
}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(step);
  }
}

ScrollController _listController(WidgetTester tester) =>
    tester.widget<ListView>(find.byType(ListView)).controller!;

void main() {
  testWidgets(
    'scrolling up, clearing the transcript, then sending a new message '
    'remounts the list at offset 0 with the new message visible and no arrow',
    (tester) async {
      final container = _makeContainer();
      addTearDown(container.dispose);
      final notifier = container.read(chatProvider(_sessionId).notifier);
      notifier.state = ChatState(messages: _manyMessages(14));

      await tester.pumpWidget(_app(container));
      await _pumpFrames(tester);

      expect(_listController(tester).offset, 0.0);
      expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);

      // Scroll up into older history.
      await tester.drag(find.byType(ListView), const Offset(0, 500));
      await _pumpFrames(
        tester,
        frames: 12,
        step: const Duration(milliseconds: 80),
      );
      final staleOffset = _listController(tester).offset;
      expect(staleOffset, greaterThan(200));
      expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);
      expect(
        container.read(chatScrollOffsetProvider(_sessionId)),
        closeTo(staleOffset, 1),
      );

      // /clear with no pending turn: transcript empties, list unmounts.
      notifier.state = notifier.state.copyWith(messages: const []);
      await _pumpFrames(tester, frames: 4);
      expect(find.byType(ListView), findsNothing);
      expect(
        find.byKey(const ValueKey('scroll-to-latest')),
        findsNothing,
        reason: 'the arrow must not linger over the empty placeholder',
      );
      expect(find.text('no messages yet', skipOffstage: false), findsOneWidget);

      // The next message remounts the list; it must mount at the bottom, not
      // at the stale pre-clear seed.
      notifier.state = notifier.state.copyWith(
        messages: [
          ChatMessage(
            id: 'fresh-after-clear',
            role: 'assistant',
            content: 'fresh reply after clear',
            timestamp: DateTime.utc(2024, 1, 2),
          ),
        ],
      );
      await _pumpFrames(tester);

      expect(find.byType(ListView), findsOneWidget);
      expect(
        _listController(tester).offset,
        0.0,
        reason: 'a remount after /clear must not restore the stale seed',
      );
      expect(
        find.textContaining('fresh reply after clear', findRichText: true),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);
      expect(container.read(chatScrollOffsetProvider(_sessionId)), 0);
    },
  );

  testWidgets(
    'mid-turn /clear (list stays mounted while the turn is live) leaves the '
    'list at offset 0, not at an out-of-range blank offset',
    (tester) async {
      final container = _makeContainer();
      addTearDown(container.dispose);
      final notifier = container.read(chatProvider(_sessionId).notifier);
      final turn = PendingTurn(
        turnId: 'turn-mid',
        conversationId: _sessionId,
        sessionId: _sessionId,
        startedAt: DateTime.utc(2024, 1, 1),
        lastProgressAt: DateTime.utc(2024, 1, 1),
      );
      notifier.state = ChatState(
        messages: _manyMessages(14),
        isAgentProcessing: true,
        pendingTurns: {'turn-mid': turn},
      );

      await tester.pumpWidget(_app(container));
      await _pumpFrames(tester);

      await tester.drag(find.byType(ListView), const Offset(0, 500));
      await _pumpFrames(
        tester,
        frames: 12,
        step: const Duration(milliseconds: 80),
      );
      final staleOffset = _listController(tester).offset;
      expect(staleOffset, greaterThan(200));
      expect(find.byKey(const ValueKey('scroll-to-latest')), findsOneWidget);

      // /clear mid-turn: messages emptied, pending turn + processing kept,
      // so the ListView stays mounted.
      notifier.state = notifier.state.copyWith(messages: const []);
      await _pumpFrames(tester, frames: 6);

      expect(
        find.byType(ListView),
        findsOneWidget,
        reason: 'the trailing pending-turn slot keeps the list mounted',
      );
      final controller = _listController(tester);
      final position = controller.position;
      expect(
        controller.offset,
        lessThanOrEqualTo(position.maxScrollExtent + 0.01),
        reason: 'a mid-turn clear must not leave the list out of range',
      );
      expect(controller.offset, 0.0);
      expect(find.byKey(const ValueKey('scroll-to-latest')), findsNothing);
      expect(find.text('running turn …', skipOffstage: false), findsOneWidget);
    },
  );

  testWidgets(
    'a restored seed larger than maxScrollExtent clamps to maxScrollExtent '
    'after first layout',
    (tester) async {
      final container = _makeContainer();
      addTearDown(container.dispose);
      final notifier = container.read(chatProvider(_sessionId).notifier);
      notifier.state = ChatState(messages: _manyMessages(6));
      // Simulate a remembered offset far beyond the current content height.
      container.read(chatScrollOffsetProvider(_sessionId).notifier).state =
          5000;

      await tester.pumpWidget(_app(container));
      await _pumpFrames(tester, frames: 8);

      final controller = _listController(tester);
      final position = controller.position;
      expect(position.maxScrollExtent, greaterThan(0));
      expect(position.maxScrollExtent, lessThan(5000));
      expect(
        controller.offset,
        closeTo(position.maxScrollExtent, 1.0),
        reason: 'the restored seed must clamp to the real content extent',
      );
      expect(
        position.pixels,
        lessThanOrEqualTo(position.maxScrollExtent + 0.01),
      );
    },
  );
}
