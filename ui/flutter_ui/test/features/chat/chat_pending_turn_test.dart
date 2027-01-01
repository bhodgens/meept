import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/providers/chat_provider.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../mocks/fake_tts_notifier.dart';
import '../../support/hermetic_sdk_client.dart';

class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 8081);
}

class _StubWebSocket extends MockWebSocketService {}

class _TestChatNotifier extends ChatNotifier {
  _TestChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {}
}

Widget _buildTestApp({required Widget child}) {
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
      home: Scaffold(body: child),
    ),
  );
}

Future<void> _pumpBounded(WidgetTester tester, {int frames = 4}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

void main() {
  testWidgets('pending turn renders lowercase "running turn …" row', (
    tester,
  ) async {
    late ProviderContainer container;
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          chatProvider('test-session').overrideWith((ref) {
            final notifier = _TestChatNotifier(
              sdkClient: _StubSdkClient(),
              websocket: _StubWebSocket(),
              ttsNotifier: FakeTtsNotifier(),
              sessionId: 'test-session',
            );
            return notifier;
          }),
        ],
        child: MaterialApp(
          theme: ThemeData.dark(),
          home: const Scaffold(
            body: ChatMessageList(sessionId: 'test-session'),
          ),
        ),
      ),
    );
    container = ProviderScope.containerOf(
      tester.element(find.byType(ChatMessageList)),
    );
    final notifier = container.read(chatProvider('test-session').notifier);
    notifier.state = notifier.state.copyWith(
      pendingTurns: {
        'turn-1': PendingTurn(
          turnId: 'turn-1',
          conversationId: 'test-session',
          sessionId: 'test-session',
          startedAt: DateTime.now(),
          lastProgressAt: DateTime.now(),
        ),
      },
      isAgentProcessing: true,
    );

    await _pumpBounded(tester);

    expect(find.byType(PendingTurnIndicator), findsOneWidget);
    expect(find.text('running turn …'), findsOneWidget);
  });

  testWidgets('stalled turn renders the stalled text; parked renders quota '
      'text', (tester) async {
    late ProviderContainer container;
    await tester.pumpWidget(
      _buildTestApp(child: const ChatMessageList(sessionId: 'test-session')),
    );
    container = ProviderScope.containerOf(
      tester.element(find.byType(ChatMessageList)),
    );
    final notifier = container.read(chatProvider('test-session').notifier);
    notifier.state = notifier.state.copyWith(
      pendingTurns: {
        'turn-s': PendingTurn(
          turnId: 'turn-s',
          conversationId: 'test-session',
          sessionId: 'test-session',
          startedAt: DateTime.now(),
          lastProgressAt: DateTime.now(),
          status: PendingTurnStatus.stalled,
          progressText: 'no progress for 120s - task may still be running',
        ),
        'turn-p': PendingTurn(
          turnId: 'turn-p',
          conversationId: 'test-session',
          sessionId: 'test-session',
          startedAt: DateTime.now(),
          lastProgressAt: DateTime.now(),
          status: PendingTurnStatus.parked,
          progressText:
              'waiting for provider quota - will resume automatically',
        ),
      },
      isAgentProcessing: true,
    );

    await _pumpBounded(tester);

    expect(find.byType(PendingTurnIndicator), findsNWidgets(2));
    expect(
      find.text('no progress for 120s - task may still be running'),
      findsOneWidget,
    );
    expect(
      find.text('waiting for provider quota - will resume automatically'),
      findsOneWidget,
    );
  });
}
