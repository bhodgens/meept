// iOS chat surface tests: compact header, branch chip, shared message list,
// and IosComposer wiring (ChatView platform split).
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/features/chat/chat_input.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/features/chat/chat_view.dart';
import 'package:meept_ui/features/ios/ios_chat_surface.dart';
import 'package:meept_ui/features/ios/ios_composer.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/stt_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../mocks/fake_tts_notifier.dart';
import '../../support/hermetic_sdk_client.dart';

const Size _portrait = Size(390, 844);

class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 65444);

  @override
  Future<List<Map<String, dynamic>>> listAgents() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async =>
      const <Map<String, dynamic>>[];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const <Map<String, dynamic>>[];

  @override
  Future<String> getClientConfig() async => '';
}

class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65444);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

class _FakeSttNotifier extends SttNotifier {
  _FakeSttNotifier()
    : super(SttService(), prefs: const SttPrefs(enabled: true));

  @override
  Future<void> startRecording({
    String? language,
    required Function(String) onResult,
    Function(String)? onError,
  }) async {
    state = SttState.recording;
  }

  @override
  Future<String> stopRecording() async {
    state = SttState.idle;
    return '';
  }
}

Session _session(String id) => Session(
  id: id,
  title: 'branch chip session',
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: DateTime(2026, 12, 20, 11),
  projectId: 'p1',
  projectPath: '/repo/meept',
);

/// Bounded frame pump: ChatInput's blinking cursor is a repeating animation,
/// so pumpAndSettle would never settle on a chat-mounted tree.
Future<void> _pumpFrames(WidgetTester tester, {int frames = 6}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

ProviderContainer _buildContainer(Session session) {
  final client = _StubSdkClient();
  final ws = _OfflineWebSocket();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      websocketProvider.overrideWith((ref) => ws),
      activeSessionProvider.overrideWith((ref) => session),
      projectStatusProvider(session.projectId!).overrideWith(
        (ref) async => const CurrentProject(
          id: 'p1',
          name: 'meept',
          mode: 'git',
          branch: 'Feature/Test',
          dirty: false,
          localPath: '/repo/meept',
        ),
      ),
      chatProvider(session.id).overrideWith(
        (ref) => ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: FakeTtsNotifier(),
          sessionId: session.id,
        ),
      ),
      sttPrefsProvider.overrideWithValue(const SttPrefs(enabled: true)),
      sttProvider.overrideWith((ref) => _FakeSttNotifier()),
    ],
  );
  return container;
}

Future<ProviderContainer> _pumpWidget(
  WidgetTester tester,
  Widget child, {
  Session? session,
}) async {
  tester.view.physicalSize = _portrait;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(() {
    tester.view.resetPhysicalSize();
    tester.view.resetDevicePixelRatio();
  });

  final container = _buildContainer(session ?? _session('s1'));
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(home: Scaffold(body: child)),
    ),
  );
  await _pumpFrames(tester);
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('IosChatSurface', () {
    testWidgets('renders title, branch chip, message list and IosComposer', (
      tester,
    ) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      addTearDown(() {
        debugDefaultTargetPlatformOverride = null;
      });

      await _pumpWidget(tester, const IosChatSurface(sessionId: 's1'));

      expect(find.text('branch chip session'), findsOneWidget);
      expect(find.byKey(const ValueKey('chat-header-title')), findsOneWidget);
      final chip = find.byKey(const ValueKey('chat-header-branch'));
      expect(chip, findsOneWidget, reason: 'bound git project shows a chip');
      expect(find.text('feature/test'), findsOneWidget);
      expect(find.byType(ChatMessageList), findsOneWidget);
      expect(find.byType(IosComposer), findsOneWidget);

      final header = tester.getSize(find.byKey(const ValueKey('chat-header')));
      expect(header.height, lessThanOrEqualTo(44));
      expect(find.byKey(const ValueKey('ios-chat-back')), findsNothing);
    });

    testWidgets('showBack renders a 44pt back control that fires onBack', (
      tester,
    ) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      addTearDown(() {
        debugDefaultTargetPlatformOverride = null;
      });

      var backFired = 0;
      await _pumpWidget(
        tester,
        IosChatSurface(
          sessionId: 's1',
          showBack: true,
          onBack: () => backFired++,
        ),
      );

      final back = find.byKey(const ValueKey('ios-chat-back'));
      expect(back, findsOneWidget);
      final size = tester.getSize(back);
      expect(size.width, greaterThanOrEqualTo(44));
      expect(size.height, greaterThanOrEqualTo(44));

      await tester.tap(back);
      await _pumpFrames(tester);
      expect(backFired, 1);
    });
  });

  group('ChatView platform wiring', () {
    testWidgets('iOS builds IosChatSurface with IosComposer', (tester) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
      addTearDown(() {
        debugDefaultTargetPlatformOverride = null;
      });

      await _pumpWidget(tester, const ChatView(sessionId: 's1'));

      expect(find.byType(IosChatSurface), findsOneWidget);
      expect(find.byType(IosComposer), findsOneWidget);
      final header = tester.getSize(find.byKey(const ValueKey('chat-header')));
      expect(header.height, lessThanOrEqualTo(44));
    });

    testWidgets('desktop builds the desktop ChatInput without IosComposer', (
      tester,
    ) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.macOS;
      addTearDown(() {
        debugDefaultTargetPlatformOverride = null;
      });

      await _pumpWidget(tester, const ChatView(sessionId: 's1'));

      expect(find.byType(IosChatSurface), findsNothing);
      expect(find.byType(IosComposer), findsNothing);
      expect(find.byType(ChatInput), findsOneWidget);
      final header = tester.getSize(find.byKey(const ValueKey('chat-header')));
      expect(header.height, 48);
    });
  });
}
