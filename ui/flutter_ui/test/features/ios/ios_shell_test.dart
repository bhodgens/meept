// C4/C7 gate tests: the iOS shell (compact-rail) responsive contract.
//
// Contract names pinned here (master C4/C5/C7):
//   IosShell(section: GuiSection.chat)
//   IosSidebarMode { docked, strip, trayClosed, trayOpen }
//   iosSidebarProvider (default: IosSidebarMode.docked)
//   kIosRailWidth (50), kIosSessionColumnWidth (280), kIosTrayWidth (280),
//   kIosTouchTarget (44)
//
// Layout contract (mockup sketches/ios-app/variant-b-panels):
//   the compact 50pt rail is always present; the body starts at its right
//   edge.
//   portrait 390x844  - the session column fills the body (390 - 50 rail);
//                       an active session pushes ChatView over the body.
//   landscape 844x390 - a 280pt session column sits beside ChatView.
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/features/chat/chat_view.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/features/ios/ios_shell.dart';
import 'package:meept_ui/features/ios/ios_shell_state.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;
import 'package:meept_ui/services/websocket_service.dart';

import '../../mocks/fake_tts_notifier.dart';
import '../../support/hermetic_sdk_client.dart';

const Size _portrait = Size(390, 844);
const Size _landscape = Size(844, 390);

class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 65440);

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
  _OfflineWebSocket() : super(host: 'localhost', port: 65440);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

Session _session(String id, {String title = 'probe'}) => Session(
  id: id,
  title: title,
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: DateTime(2026, 12, 20, 11),
  projectId: 'proj-alpha',
  projectPath: '/repo/alpha',
);

/// Bounded frame pump: the shell mounts ChatInput, whose blinking cursor is a
/// repeating animation, so pumpAndSettle would never settle.
Future<void> _pumpFrames(WidgetTester tester, {int frames = 6}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

/// Mounts [IosShell] at [size] with a seeded session list and active session.
Future<ProviderContainer> _pumpShell(
  WidgetTester tester, {
  required Size size,
  List<Session> sessions = const [],
  Session? active,
}) async {
  // Platform override must be scoped to each testWidgets body: a file-level
  // tearDown runs after binding.postTest's invariant check (flutter 3.50.1),
  // so the override must be cleared via addTearDown inside the test zone.
  debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(() {
    tester.view.resetPhysicalSize();
    tester.view.resetDevicePixelRatio();
  });

  final client = _StubSdkClient();
  final ws = _OfflineWebSocket();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      websocketProvider.overrideWith((ref) => ws),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(sdkClient: client, websocket: ws),
      ),
      activeSessionProvider.overrideWith((ref) => active),
      activeProjectProvider.overrideWith(
        (ref) => const Project(
          id: 'proj-alpha',
          name: 'alpha',
          localPath: '/repo/alpha',
        ),
      ),
      chatProvider('s1').overrideWith(
        (ref) => ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: FakeTtsNotifier(),
          sessionId: 's1',
        ),
      ),
    ],
  );
  addTearDown(container.dispose);
  if (sessions.isNotEmpty) {
    container.read(sessionProvider.notifier).updateSessions(sessions);
  }

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(body: IosShell(section: GuiSection.chat)),
      ),
    ),
  );
  await _pumpFrames(tester);
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('C7 geometry constants', () {
    test('rail 50, session column 280, tray 280, touch target 44', () {
      expect(kIosRailWidth, 50);
      expect(kIosSessionColumnWidth, 280);
      expect(kIosTrayWidth, 280);
      expect(kIosTouchTarget, 44);
    });
  });

  group('C5 sidebar state', () {
    test('IosSidebarMode declares docked, strip, trayClosed, trayOpen', () {
      expect(IosSidebarMode.values.map((m) => m.name).toList(), [
        'docked',
        'strip',
        'trayClosed',
        'trayOpen',
      ]);
    });

    test('iosSidebarProvider defaults to docked', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);
      expect(container.read(iosSidebarProvider), IosSidebarMode.docked);
    });
  });

  group('C4/C7 shell layout', () {
    testWidgets('portrait 390x844: session column fills the body and no chat '
        'is pushed without an active session', (tester) async {
      await _pumpShell(tester, size: _portrait, sessions: [_session('s1')]);

      expect(find.byType(IosShell), findsOneWidget);
      final column = find.byType(SessionColumn);
      expect(column, findsOneWidget);
      final rect = tester.getRect(column);
      expect(rect.left, closeTo(kIosRailWidth, 1.0));
      expect(rect.width, closeTo(_portrait.width - kIosRailWidth, 1.0));
      expect(find.byType(ChatView), findsNothing);
    });

    testWidgets('portrait 390x844: an active session pushes ChatView over the '
        'body at full body width', (tester) async {
      await _pumpShell(
        tester,
        size: _portrait,
        sessions: [_session('s1')],
        active: _session('s1'),
      );

      final chat = find.byType(ChatView);
      expect(chat, findsOneWidget);
      expect(find.byType(SessionColumn), findsNothing);
      final rect = tester.getRect(chat);
      expect(rect.left, closeTo(kIosRailWidth, 1.0));
      expect(rect.width, closeTo(_portrait.width - kIosRailWidth, 1.0));
    });

    testWidgets('landscape 844x390: 280pt session column sits beside chat', (
      tester,
    ) async {
      await _pumpShell(
        tester,
        size: _landscape,
        sessions: [_session('s1')],
        active: _session('s1'),
      );

      expect(find.byType(IosShell), findsOneWidget);
      final columnFinder = find.byType(SessionColumn);
      expect(columnFinder, findsOneWidget);
      final column = tester.getRect(columnFinder);
      expect(column.width, closeTo(kIosSessionColumnWidth, 0.5));
      expect(column.left, closeTo(kIosRailWidth, 1.0));

      final chatFinder = find.byType(ChatView);
      expect(chatFinder, findsOneWidget);
      final chat = tester.getRect(chatFinder);
      expect(chat.left, closeTo(column.right, 1.0));
      expect(chat.right, closeTo(_landscape.width, 1.0));
    });
  });
}
