// F5 (00T): speech-to-text wiring.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F5 and contract C5 (lib/providers/stt_provider.dart):
//   - SttPrefs + sttPrefsFrom parse stt.* from a client config map,
//   - defaults hold when the keys are absent,
//   - the composer mic control is hidden when stt.enabled is false and
//     visible when stt.enabled is true.
//
// RED until leaf 04 adds SttPrefs/sttPrefsFrom and the composer mic control.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_input.dart';
import 'package:meept_ui/providers/client_config_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/stt_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

class _StubConfigClient extends SdkApiClient {
  _StubConfigClient(this.configText) : super(host: 'localhost', port: 8081);

  final String configText;

  @override
  Future<String> getClientConfig() async => configText;

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {}

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => [];
}

class _StubWebSocket extends WebSocketService {
  _StubWebSocket() : super(host: 'localhost', port: 8081);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}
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

String _config({required bool enabled}) =>
    '''
{
  "stt": {
    "enabled": $enabled,
    "engine": "whisper",
    "language": "en",
    "auto_send": false,
  },
  "tts": { "enabled": false },
}
''';

/// The mic control added to the composer action row: a Material mic icon
/// (Icons.mic or Icons.mic_none).
Finder _micControl() => find.byWidgetPredicate(
  (w) => w is Icon && (w.icon == Icons.mic || w.icon == Icons.mic_none),
);

/// ChatInput is pumped with the same mock harness chat_input_test.dart uses;
/// the client config store is pre-loaded so the mic decision is independent
/// of whether the composer triggers load itself.
Future<ProviderContainer> _pumpComposer(
  WidgetTester tester, {
  required bool enabled,
}) async {
  final client = _StubConfigClient(_config(enabled: enabled));
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      chatProvider('test-session').overrideWith(
        (ref) => ChatNotifier(
          sdkClient: client,
          websocket: _StubWebSocket(),
          ttsNotifier: _StubTtsNotifier(),
          sessionId: 'test-session',
        ),
      ),
      agentProvider.overrideWith(
        (ref) =>
            AgentNotifier(sdkClient: client)
              ..state = const AgentState(agents: [], isLoading: false),
      ),
      activeAgentProvider.overrideWith((_) => null),
    ],
  );
  addTearDown(container.dispose);
  await container.read(clientConfigProvider.notifier).load();

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        theme: ThemeData.dark(),
        home: const Scaffold(body: ChatInput(sessionId: 'test-session')),
      ),
    ),
  );
  // Bounded pumps: ChatInput runs an infinite blink animation, so
  // pumpAndSettle would time out.
  for (var i = 0; i < 6; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
  return container;
}

void main() {
  test('sttPrefsFrom defaults when the stt block is absent', () {
    final prefs = sttPrefsFrom(const {});

    expect(prefs.enabled, isFalse);
    expect(prefs.engine, 'whisper');
    expect(prefs.language, 'en');
    expect(prefs.autoSend, isFalse);
  });

  test('sttPrefsFrom reads explicit stt values', () {
    final config = <String, dynamic>{
      'stt': <String, dynamic>{
        'enabled': true,
        'engine': 'native',
        'language': 'es',
        'auto_send': true,
      },
    };
    final prefs = sttPrefsFrom(config);

    expect(prefs.enabled, isTrue);
    expect(prefs.engine, 'native');
    expect(prefs.language, 'es');
    expect(prefs.autoSend, isTrue);
  });

  test('sttPrefsFrom has no side effects on the config map', () {
    final stt = <String, dynamic>{
      'enabled': true,
      'engine': 'parakeet',
      'language': 'fr',
      'auto_send': true,
    };
    final config = <String, dynamic>{'stt': stt};
    final prefs = sttPrefsFrom(config);

    expect(prefs.engine, 'parakeet');
    expect(config['stt'], same(stt));
    expect(stt, {
      'enabled': true,
      'engine': 'parakeet',
      'language': 'fr',
      'auto_send': true,
    });
  });

  testWidgets('the composer mic control is hidden when stt.enabled is false', (
    tester,
  ) async {
    await _pumpComposer(tester, enabled: false);

    expect(
      _micControl(),
      findsNothing,
      reason: 'stt.enabled=false must hide the composer mic control',
    );
  });

  testWidgets('the composer mic control is visible when stt.enabled is true '
      'and carries a semantics label', (tester) async {
    final handle = tester.ensureSemantics();
    await _pumpComposer(tester, enabled: true);

    expect(
      _micControl(),
      findsOneWidget,
      reason: 'stt.enabled=true must render the composer mic control',
    );
    final data = tester.getSemantics(_micControl()).getSemanticsData();
    expect(
      data.label.isNotEmpty || data.tooltip.isNotEmpty,
      isTrue,
      reason: 'the mic control must carry a Semantics label or tooltip',
    );
    handle.dispose();
  });
}
