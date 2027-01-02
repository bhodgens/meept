// C5 gate tests: the iOS slide-in sidebar tray, its edge-swipe gesture, the
// 26pt strip that pushes content, the << toggle and session-pick closing.
//
// Contract names pinned here (master C5/C7):
//   IosSidebarMode { docked, strip, trayClosed, trayOpen }
//   iosSidebarProvider, kIosRailWidth (50), kIosSessionColumnWidth (280),
//   kIosTrayWidth (280)
//   edge-swipe thresholds: open zone 28pt from the body's left edge (the body
//   starts after the 50pt rail), open drag >= 34pt right, close drag >= 40pt
//   left.
//
// Frozen handles:
//   trayClosed edge handle = ValueKey('ios-sidebar-handle')
//   tray panel in trayOpen  = ValueKey('ios-sidebar-tray')
//   scrim behind the tray   = ValueKey('ios-sidebar-scrim')
//   strip column in strip   = ValueKey('ios-sidebar-strip')
//   (existing handles reused: session-row-<id> and session-column-collapse <<)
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

const Size _landscape = Size(844, 390);
const Key _handleKey = ValueKey('ios-sidebar-handle');
const Key _trayKey = ValueKey('ios-sidebar-tray');
const Key _scrimKey = ValueKey('ios-sidebar-scrim');
const Key _stripKey = ValueKey('ios-sidebar-strip');
const Key _collapseKey = ValueKey('session-column-collapse');

/// Lookup order for one swipe gesture: 10pt increments so the drag accepts on a
/// small move (the drag start position stays inside the 28pt edge zone) and
/// the remaining travel arrives as update deltas.
Future<void> _swipe(WidgetTester tester, Offset start, double dx) async {
  final gesture = await tester.startGesture(start);
  const step = 10.0;
  final steps = (dx.abs() / step).round();
  final direction = dx < 0 ? -1.0 : 1.0;
  for (var i = 0; i < steps; i++) {
    await gesture.moveBy(Offset(step * direction, 0));
    await tester.pump();
  }
  await gesture.up();
  await tester.pump();
}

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

Session _session(String id, {String title = 'probe'}) => Session(
  id: id,
  title: title,
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: DateTime(2026, 12, 20, 11),
  projectId: 'proj-alpha',
  projectPath: '/repo/alpha',
);

/// Bounded frame pump: ChatInput's cursor blink repeats, so pumpAndSettle
/// would never settle once chat is mounted.
Future<void> _pumpFrames(WidgetTester tester, {int frames = 6}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

/// Mounts [IosShell] in landscape (844x390) with the seeded sessions and an
/// active session, then applies [mode] when given.
Future<ProviderContainer> _pumpShell(
  WidgetTester tester, {
  List<Session> sessions = const [],
  Session? active,
  IosSidebarMode? mode,
}) async {
  // Platform override must be scoped to each testWidgets body: a file-level
  // tearDown runs after binding.postTest's invariant check (flutter 3.50.1),
  // so the override must be cleared via addTearDown inside the test zone.
  debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = _landscape;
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
  if (mode != null) {
    container.read(iosSidebarProvider.notifier).state = mode;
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

  group('trayClosed: handle + trayOpen overlay', () {
    testWidgets('trayClosed shows the edge handle; tapping it opens a 280pt '
        'overlay tray with a scrim (chat stays put)', (tester) async {
      final container = await _pumpShell(
        tester,
        sessions: [_session('s1'), _session('s2')],
        active: _session('s1'),
        mode: IosSidebarMode.trayClosed,
      );

      expect(find.byType(SessionColumn), findsNothing);
      expect(find.byKey(_trayKey), findsNothing);
      expect(find.byKey(_scrimKey), findsNothing);
      final handle = find.byKey(_handleKey);
      expect(handle, findsOneWidget);
      final chatBefore = tester.getRect(find.byType(ChatView));
      expect(chatBefore.left, closeTo(kIosRailWidth, 1.0));

      await tester.tap(handle);
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayOpen);

      final tray = find.byKey(_trayKey);
      expect(tray, findsOneWidget);
      final trayRect = tester.getRect(tray);
      expect(trayRect.width, closeTo(kIosTrayWidth, 0.5));
      expect(trayRect.left, closeTo(kIosRailWidth, 1.0));
      expect(find.byKey(_scrimKey), findsOneWidget);
      expect(find.byType(SessionColumn), findsOneWidget);
      // The tray overlays the conversation: chat did not move right.
      final chatAfter = tester.getRect(find.byType(ChatView));
      expect(chatAfter.left, closeTo(chatBefore.left, 1.0));
    });

    testWidgets('tapping the scrim closes the open tray', (tester) async {
      final container = await _pumpShell(
        tester,
        sessions: [_session('s1')],
        active: _session('s1'),
        mode: IosSidebarMode.trayOpen,
      );
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayOpen);
      expect(find.byKey(_scrimKey), findsOneWidget);

      // Right of the 50..330 tray, inside the scrim area.
      await tester.tapAt(const Offset(700, 195));
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayClosed);
      expect(find.byKey(_trayKey), findsNothing);
      expect(find.byKey(_scrimKey), findsNothing);
    });
  });

  group('edge-swipe gesture', () {
    testWidgets('drag right inside the 28pt edge zone (>=34pt) opens the tray; '
        'a drag outside the zone does not', (tester) async {
      final container = await _pumpShell(
        tester,
        sessions: [_session('s1')],
        active: _session('s1'),
        mode: IosSidebarMode.trayClosed,
      );

      // Outside the zone: body-local x = 44 (> 28) never opens.
      await _swipe(tester, const Offset(kIosRailWidth + 44, 195), 70);
      await _pumpFrames(tester);
      expect(
        container.read(iosSidebarProvider),
        IosSidebarMode.trayClosed,
        reason: 'drag outside the 28pt edge zone must not open the tray',
      );

      // Inside the zone: body-local x = 6, +70pt right opens.
      await _swipe(tester, const Offset(kIosRailWidth + 6, 195), 70);
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayOpen);
      expect(find.byKey(_trayKey), findsOneWidget);
      expect(find.byKey(_scrimKey), findsOneWidget);
    });

    testWidgets('drag left on the open tray (>=40pt) closes it', (
      tester,
    ) async {
      final container = await _pumpShell(
        tester,
        sessions: [_session('s1')],
        active: _session('s1'),
        mode: IosSidebarMode.trayOpen,
      );
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayOpen);

      await _swipe(tester, const Offset(150, 195), -70);
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayClosed);
      expect(find.byKey(_trayKey), findsNothing);
    });
  });

  group('strip mode', () {
    testWidgets('strip is a 26pt layout column that pushes chat right and has '
        'no text label in landscape; tapping it returns to docked', (
      tester,
    ) async {
      final container = await _pumpShell(
        tester,
        sessions: [_session('s1')],
        active: _session('s1'),
        mode: IosSidebarMode.strip,
      );

      final strip = find.byKey(_stripKey);
      expect(strip, findsOneWidget);
      final stripRect = tester.getRect(strip);
      expect(stripRect.width, closeTo(26, 0.5));
      expect(stripRect.left, closeTo(kIosRailWidth, 1.0));
      expect(find.byType(SessionColumn), findsNothing);

      final chat = tester.getRect(find.byType(ChatView));
      expect(
        chat.left,
        closeTo(stripRect.right, 0.5),
        reason: 'strip pushes the chat right (layout column, not overlay)',
      );
      expect(
        find.descendant(of: strip, matching: find.byType(Text)),
        findsNothing,
        reason: 'landscape strip shows only the chevron, no text label',
      );

      await tester.tap(strip);
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.docked);
      expect(find.byType(SessionColumn), findsOneWidget);
    });
  });

  group('<< toggle and session pick', () {
    testWidgets('<< in docked collapses to strip; << on the open tray closes '
        'it', (tester) async {
      final container = await _pumpShell(
        tester,
        sessions: [_session('s1')],
        active: _session('s1'),
      );
      expect(container.read(iosSidebarProvider), IosSidebarMode.docked);
      expect(find.byType(SessionColumn), findsOneWidget);

      final collapse = find.byKey(_collapseKey);
      expect(collapse, findsOneWidget);
      await tester.tap(collapse);
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.strip);
      expect(find.byType(SessionColumn), findsNothing);

      container.read(iosSidebarProvider.notifier).state =
          IosSidebarMode.trayOpen;
      await _pumpFrames(tester);
      final trayCollapse = find.byKey(_collapseKey);
      expect(trayCollapse, findsOneWidget);
      await tester.tap(trayCollapse);
      await _pumpFrames(tester);
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayClosed);
    });

    testWidgets('picking a session closes the open tray', (tester) async {
      final container = await _pumpShell(
        tester,
        sessions: [
          _session('s1'),
          _session('s2', title: 'second'),
        ],
        active: _session('s1'),
        mode: IosSidebarMode.trayOpen,
      );

      final row = find.byKey(const ValueKey('session-row-s2'));
      expect(row, findsOneWidget);
      expect(find.byKey(const ValueKey('session-row-s1')), findsOneWidget);

      await tester.tap(row);
      await _pumpFrames(tester);
      expect(container.read(activeSessionProvider)?.id, 's2');
      expect(container.read(iosSidebarProvider), IosSidebarMode.trayClosed);
    });
  });
}
