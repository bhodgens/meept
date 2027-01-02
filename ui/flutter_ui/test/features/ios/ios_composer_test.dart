// C6 gate tests: IosComposer geometry (the entry fills the icon-rail height in
// both orientations) and the docked / tray / peek modes.
//
// Contract names pinned here (master C6):
//   IosComposer(sessionId: 's1')
//   IosComposerMode { docked, tray, peek }
//   iosComposerProvider (default: IosComposerMode.docked)
//
// Frozen handles:
//   the icon-rail buttons keep the composer keys composer-steer,
//   composer-verbose, composer-tts; the visuals are 30x30 portrait and 26x26
//   landscape, inside hit boxes 44 high portrait with a 4pt gap and 34 high
//   landscape with a 0pt gap (rail height 140 portrait / 102 landscape).
//   the entry is the composer TextField; its height equals the rail height.
//   send = composer-send, mic = composer-mic (44x44 portrait / 38x38
//   landscape, bottom-aligned to the entry).
//   collapsed tray bar = ValueKey('ios-composer-tray') (32 high / 28 landscape)
//   floating peek pill = ValueKey('ios-composer-peek-pill') (38 high)
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/features/ios/ios_composer.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/stt_provider.dart';
import 'package:meept_ui/services/stt_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../mocks/fake_tts_notifier.dart';
import '../../support/hermetic_sdk_client.dart';

const Size _portrait = Size(390, 844);
const Size _landscape = Size(844, 390);

const Key _steerKey = ValueKey('composer-steer');
const Key _verboseKey = ValueKey('composer-verbose');
const Key _ttsKey = ValueKey('composer-tts');
const Key _sendKey = ValueKey('composer-send');
const Key _micKey = ValueKey('composer-mic');
const Key _trayBarKey = ValueKey('ios-composer-tray');
const Key _peekPillKey = ValueKey('ios-composer-peek-pill');

class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 65443);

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
  _OfflineWebSocket() : super(host: 'localhost', port: 65443);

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

/// Bounded frame pump: the composer cursor blink is a repeating animation, so
/// pumpAndSettle would never settle.
Future<void> _pumpFrames(WidgetTester tester, {int frames = 6}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

Finder _entryField() => find.descendant(
  of: find.byType(IosComposer),
  matching: find.byType(TextField),
);

/// Mounts [IosComposer] pinned to the bottom of a full-screen scaffold.
Future<ProviderContainer> _pumpComposer(
  WidgetTester tester, {
  required Size size,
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
      chatProvider('s1').overrideWith(
        (ref) => ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: FakeTtsNotifier(),
          sessionId: 's1',
        ),
      ),
      sttPrefsProvider.overrideWithValue(const SttPrefs(enabled: true)),
      sttProvider.overrideWith((ref) => _FakeSttNotifier()),
    ],
  );
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: Align(
            alignment: Alignment.bottomCenter,
            child: SizedBox(
              width: size.width,
              child: const IosComposer(sessionId: 's1'),
            ),
          ),
        ),
      ),
    ),
  );
  await _pumpFrames(tester);
  return container;
}

/// Top y of the icon-rail button visual for [key].
double _railTop(WidgetTester tester, Key key) =>
    tester.getTopLeft(find.byKey(key)).dy;

/// Asserts the icon-rail geometry and returns the computed rail height.
double _expectRailGeometry(
  WidgetTester tester, {
  required double visualSize,
  required double buttonHeight,
  required double gap,
}) {
  final expected = Size(visualSize, visualSize);
  const railKeys = <Key>[_steerKey, _verboseKey, _ttsKey];
  for (var i = 0; i < railKeys.length; i++) {
    final finder = find.byKey(railKeys[i]);
    expect(finder, findsOneWidget, reason: 'rail button $i');
    expect(tester.getSize(finder), expected, reason: 'visual $i');
  }
  final steerTop = _railTop(tester, _steerKey);
  final verboseTop = _railTop(tester, _verboseKey);
  final ttsTop = _railTop(tester, _ttsKey);
  expect(
    verboseTop - steerTop,
    closeTo(buttonHeight + gap, 0.5),
    reason: 'rail pitch portrait 44+4 / landscape 34+0',
  );
  expect(
    ttsTop - verboseTop,
    closeTo(buttonHeight + gap, 0.5),
    reason: 'rail pitch is uniform',
  );
  final railHeight = ttsTop - steerTop + buttonHeight;
  expect(
    railHeight,
    closeTo(3 * buttonHeight + 2 * gap, 0.5),
    reason: '3 stacked buttons + 2 gaps',
  );
  return railHeight;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('C6 composer state', () {
    test('iosComposerProvider defaults to docked; modes are docked, tray, '
        'peek', () {
      final container = ProviderContainer();
      addTearDown(container.dispose);
      expect(container.read(iosComposerProvider), IosComposerMode.docked);
      expect(IosComposerMode.values.map((m) => m.name).toList(), [
        'docked',
        'tray',
        'peek',
      ]);
    });
  });

  group('C6 portrait geometry (390x844)', () {
    testWidgets('rail buttons 44 high with 30x30 visuals, gap 4; entry fills '
        'the 140pt rail; send/mic 44x44 bottom-aligned', (tester) async {
      await _pumpComposer(tester, size: _portrait);

      final railHeight = _expectRailGeometry(
        tester,
        visualSize: 30,
        buttonHeight: 44,
        gap: 4,
      );
      expect(railHeight, closeTo(140, 0.5));

      final entry = _entryField();
      expect(entry, findsOneWidget, reason: 'one composer entry field');
      expect(tester.getSize(entry).height, closeTo(railHeight, 2.0));

      final send = find.byKey(_sendKey);
      final mic = find.byKey(_micKey);
      expect(send, findsOneWidget);
      expect(mic, findsOneWidget);
      expect(tester.getSize(send), const Size(44, 44));
      expect(tester.getSize(mic), const Size(44, 44));
      final entryBottom = tester.getBottomLeft(entry).dy;
      expect(tester.getBottomLeft(send).dy, closeTo(entryBottom, 1.0));
      expect(tester.getBottomLeft(mic).dy, closeTo(entryBottom, 1.0));
    });
  });

  group('C6 landscape geometry (844x390)', () {
    testWidgets('rail compacts to 34pt buttons, 26x26 visuals, gap 0; entry '
        'fills the 102pt rail; send/mic 38x38 bottom-aligned', (tester) async {
      await _pumpComposer(tester, size: _landscape);

      final railHeight = _expectRailGeometry(
        tester,
        visualSize: 26,
        buttonHeight: 34,
        gap: 0,
      );
      expect(railHeight, closeTo(102, 0.5));

      final entry = _entryField();
      expect(entry, findsOneWidget, reason: 'one composer entry field');
      expect(tester.getSize(entry).height, closeTo(railHeight, 2.0));

      final send = find.byKey(_sendKey);
      final mic = find.byKey(_micKey);
      expect(send, findsOneWidget);
      expect(mic, findsOneWidget);
      expect(tester.getSize(send), const Size(38, 38));
      expect(tester.getSize(mic), const Size(38, 38));
      final entryBottom = tester.getBottomLeft(entry).dy;
      expect(tester.getBottomLeft(send).dy, closeTo(entryBottom, 1.0));
      expect(tester.getBottomLeft(mic).dy, closeTo(entryBottom, 1.0));
    });

    testWidgets('tray mode bar is 28pt high in landscape', (tester) async {
      final container = await _pumpComposer(tester, size: _landscape);
      container.read(iosComposerProvider.notifier).state = IosComposerMode.tray;
      await _pumpFrames(tester);

      final trayBar = find.byKey(_trayBarKey);
      expect(trayBar, findsOneWidget);
      expect(tester.getSize(trayBar).height, closeTo(28, 0.5));
    });
  });

  group('C6 modes', () {
    testWidgets('tray mode collapses the composer to a 32pt bar; tapping the '
        'bar restores docked', (tester) async {
      final container = await _pumpComposer(tester, size: _portrait);

      container.read(iosComposerProvider.notifier).state = IosComposerMode.tray;
      await _pumpFrames(tester);
      expect(_entryField(), findsNothing);
      expect(find.byKey(_sendKey), findsNothing);
      final trayBar = find.byKey(_trayBarKey);
      expect(trayBar, findsOneWidget);
      expect(tester.getSize(trayBar).height, closeTo(32, 0.5));

      await tester.tap(trayBar);
      await _pumpFrames(tester);
      expect(container.read(iosComposerProvider), IosComposerMode.docked);
      expect(_entryField(), findsOneWidget);
      expect(find.byKey(_sendKey), findsOneWidget);
    });

    testWidgets('peek mode hides the composer and shows the 38pt floating '
        'pill; tapping the pill opens the composer', (tester) async {
      final container = await _pumpComposer(tester, size: _portrait);

      container.read(iosComposerProvider.notifier).state = IosComposerMode.peek;
      await _pumpFrames(tester);
      expect(_entryField(), findsNothing);
      expect(find.byKey(_sendKey), findsNothing);
      final pill = find.byKey(_peekPillKey);
      expect(pill, findsOneWidget);
      expect(tester.getSize(pill).height, closeTo(38, 0.5));

      await tester.tap(pill);
      await _pumpFrames(tester);
      expect(container.read(iosComposerProvider), IosComposerMode.docked);
      expect(_entryField(), findsOneWidget);
      expect(find.byKey(_sendKey), findsOneWidget);
    });
  });
}
