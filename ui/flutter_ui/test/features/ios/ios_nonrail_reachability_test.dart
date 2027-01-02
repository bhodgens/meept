// C3 gate tests: every non-rail desktop route renders inside the iOS chrome
// (IosShell rail + a back affordance keyed `ios-panel-back`, >=44pt) on iOS,
// never the desktop GuiShell; back returns to a rail section. On desktop the
// iOS chrome is absent and the existing desktop rendering (GuiShell for the
// shell routes) is unchanged.
//
// Routes covered:
//   * /tools, /activity, /intake, /automations/detail, /tools/voice;
//   * every entry of kToolEntries (memory, search, reflection, prompts,
//     calendar, skills, metrics, voice, users, kanban).
//
// Harness: builds the real router (`buildRouter(initialLocation: route)`)
// under the iOS (or macOS) platform override, sets the device size, pumps a
// bounded number of frames (no pumpAndSettle), and asserts on the widget
// tree + router location. The stub SDK client answers the direct-dio legs and
// the voice/kanban service seams are faked so no probe touches real HTTP.
// Panel-body exceptions (layout overflow fixed by the panel-parity leaves)
// are drained so this gate pins chrome only; the frozen chrome assertions
// fail the test if the iOS chrome itself is missing.
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/core/gui_section.dart' show kSectionRoutes;
import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/home/gui_shell.dart' show GuiShell;
import 'package:meept_ui/features/home/tools_dropdown.dart' show kToolEntries;
import 'package:meept_ui/features/ios/ios_shell.dart';
import 'package:meept_ui/features/ios/ios_shell_state.dart'
    show kIosTouchTarget;
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart'
    show kanbanServiceProvider;
import 'package:meept_ui/features/kanban/kanban_service.dart';
import 'package:meept_ui/features/voice/voice_page.dart'
    show VoicePageNotifier, voiceProvider;
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../support/hermetic_sdk_client.dart';

const Size _iosSize = Size(390, 844);
const Size _desktopSize = Size(1440, 900);

const Key _backKey = ValueKey('ios-panel-back');

/// Routes that render the desktop GuiShell today (C5: unchanged on desktop).
const Set<String> _desktopGuiShellRoutes = {
  '/tools',
  '/activity',
  '/intake',
  '/kanban',
};

/// Fixed non-rail routes plus one route per kToolEntries panel, in order.
List<String> _nonRailRoutes() {
  final routes = <String>{
    '/tools',
    '/activity',
    '/intake',
    '/automations/detail',
    '/tools/voice',
    for (final entry in kToolEntries) entry.route,
  };
  return routes.toList(growable: false);
}

// ---------------------------------------------------------------------------
// Hermetic doubles
// ---------------------------------------------------------------------------

class _GateHttpAdapter implements HttpClientAdapter {
  static final Map<String, List<String>> _jsonHeaders = {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  };

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final Map<String, dynamic> body;
    switch (options.uri.path) {
      case '/api/v1/missions':
        body = const {'missions': <dynamic>[]};
      case '/api/v1/attention':
        body = const {'items': <dynamic>[]};
      default:
        body = const <String, dynamic>{};
    }
    return ResponseBody.fromString(
      jsonEncode(body),
      200,
      headers: _jsonHeaders,
    );
  }

  @override
  void close({bool force = false}) {}
}

class _GateSdkClient extends HermeticSdkClient {
  _GateSdkClient() : super(host: 'localhost', port: 65462) {
    dio.httpClientAdapter = _GateHttpAdapter();
  }
}

class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65462);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

class _FakeVoiceService implements VoiceServiceContract {
  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async =>
      const VoiceLocalOpenResult(
        callId: 'c1',
        inPath: '/sock/c1.in',
        outPath: '/sock/c1.out',
        sessionId: 's1',
      );

  @override
  Future<bool> end(String callId) async => true;

  @override
  Future<List<VoiceSessionRow>> status() async => const <VoiceSessionRow>[];

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async => VoiceLocalEventsResult(
    callId: callId,
    events: const [],
    cursor: cursor ?? 0,
  );

  @override
  Future<String> mainConfigRaw() async => '';
}

class _FakeKanbanService extends KanbanService {
  _FakeKanbanService() : super(host: '127.0.0.1', bearerToken: 'gate-token');

  @override
  Stream<KanbanBoardEvent> boardEvents() =>
      const Stream<KanbanBoardEvent>.empty();

  @override
  Future<List<KanbanBoard>> listBoards() async => const <KanbanBoard>[];

  @override
  Future<List<KanbanColumn>> listColumns(String boardId) async =>
      const <KanbanColumn>[];

  @override
  Future<List<KanbanCard>> listCards({
    String? boardId,
    String? columnId,
    int? limit,
  }) async => const <KanbanCard>[];

  @override
  Future<void> dispose() async {}
}

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

Future<void> _pumpFrames(WidgetTester tester, {int frames = 8}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

/// Drains any pending framework exception so panel-body layout failures
/// (owned by the panel-parity leaves) do not mask the chrome assertions.
void _drainExceptions(WidgetTester tester) {
  for (var i = 0; i < 8; i++) {
    if (tester.takeException() == null) return;
  }
}

/// Builds the real router at [route] under [platform], mounts it, runs
/// [body], then unmounts the tree so every widget-owned poll timer is
/// cancelled before the test ends.
Future<void> _runRoute(
  WidgetTester tester, {
  required String route,
  required TargetPlatform platform,
  required Size size,
  required Future<void> Function(GoRouter router) body,
}) async {
  debugDefaultTargetPlatformOverride = platform;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final client = _GateSdkClient();
  final ws = _OfflineWebSocket();
  final voice = _FakeVoiceService();
  final kanban = _FakeKanbanService();
  addTearDown(kanban.dispose);
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      websocketProvider.overrideWithValue(ws),
      voiceProvider.overrideWith(
        (ref) => VoicePageNotifier(
          voiceService: voice,
          employeeLister: () async => const <Map<String, dynamic>>[],
        ),
      ),
      kanbanServiceProvider.overrideWithValue(kanban),
    ],
  );
  addTearDown(container.dispose);

  final router = buildRouter(initialLocation: route);
  addTearDown(router.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await _pumpFrames(tester);
  try {
    await body(router);
  } finally {
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 50));
  }
}

void _expectBackAffordance(WidgetTester tester, String route) {
  final back = find.byKey(_backKey);
  expect(
    back,
    findsOneWidget,
    reason: 'C3: $route must carry the iOS back affordance (ios-panel-back)',
  );
  final size = tester.getSize(back);
  expect(
    size.height,
    greaterThanOrEqualTo(kIosTouchTarget),
    reason: 'ios-panel-back height ${size.height} < $kIosTouchTarget',
  );
  expect(
    size.width,
    greaterThanOrEqualTo(kIosTouchTarget),
    reason: 'ios-panel-back width ${size.width} < $kIosTouchTarget',
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  final routes = _nonRailRoutes();

  group('C3 iOS chrome for non-rail routes', () {
    for (final route in routes) {
      testWidgets('$route renders inside IosShell with a back affordance and '
          'pops back to a rail section', (tester) async {
        await _runRoute(
          tester,
          route: route,
          platform: TargetPlatform.iOS,
          size: _iosSize,
          body: (router) async {
            _drainExceptions(tester);
            expect(
              find.byType(IosShell),
              findsOneWidget,
              reason: 'C3: $route must render inside the iOS chrome (IosShell)',
            );
            expect(
              find.byType(GuiShell),
              findsNothing,
              reason: 'C3: $route must never mount the desktop GuiShell on iOS',
            );
            _expectBackAffordance(tester, route);

            await tester.tap(find.byKey(_backKey));
            await _pumpFrames(tester, frames: 10);
            _drainExceptions(tester);

            expect(
              kSectionRoutes.values.contains(router.state.uri.path),
              isTrue,
              reason:
                  'C3: back from $route must return to a rail section, '
                  'got ${router.state.uri.path}',
            );
            expect(
              find.byType(IosShell),
              findsOneWidget,
              reason: 'the rail section after popping still uses IosShell',
            );
          },
        );
      });
    }
  });

  group('C5 desktop routes keep their desktop rendering', () {
    for (final route in routes) {
      testWidgets('$route on macOS keeps GuiShell and has no iOS chrome', (
        tester,
      ) async {
        await _runRoute(
          tester,
          route: route,
          platform: TargetPlatform.macOS,
          size: _desktopSize,
          body: (router) async {
            _drainExceptions(tester);
            expect(
              find.byType(IosShell),
              findsNothing,
              reason: 'C5: $route must not mount IosShell on desktop',
            );
            expect(
              find.byKey(_backKey),
              findsNothing,
              reason: 'C5: no iOS back affordance leaks onto desktop $route',
            );
            if (_desktopGuiShellRoutes.contains(route)) {
              expect(
                find.byType(GuiShell),
                findsOneWidget,
                reason: 'C5: $route keeps the desktop GuiShell',
              );
            }
          },
        );
      });
    }
  });
}
