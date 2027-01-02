// C2/C4 gate tests: every non-rail panel renders clean inside the iOS body
// geometry (340 x 796 portrait, 794 x 342 landscape) and its primary action
// controls reach >=44pt (kIosTouchTarget) on iOS.
//
// Panels covered: tools hub, voice, reflection, prompts, calendar, metrics,
// users, kanban, activity, intake.
//
// Geometry (master C1): portrait 390x844 -> IosShell body 340 wide
// (390 - 50pt rail); landscape 844x390 -> 794 wide; the body height is the
// screen height minus the 48pt iOS top bar. Panels are mounted in a
// SizedBox of exactly those content dimensions, inside the iOS platform
// override, so the assertions run against the same constraints the iOS
// chrome (leaf 02) will hand them.
//
// C2 collapse rule pinned here: below 760pt content width the activity
// surface is list-first (its detail panels - ActivityRecentPanel & friends -
// are NOT in the tree until a row is selected); at 794pt the desktop split
// stays. The tools hub's narrow layout gives the tool list the full body
// width (category nav becomes a top strip/dropdown, selecting a tool pushes
// the panel).
//
// Gate fixture law: debugDefaultTargetPlatformOverride is set inside the
// pump helper and cleared with addTearDown; bounded pumps only; every
// widget-owned poll timer is cancelled by unmounting the tree before the
// test ends. The stub SDK client answers the direct-dio legs and the voice /
// kanban service seams are faked so no probe touches real HTTP.
import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/features/activity/activity_list.dart';
import 'package:meept_ui/features/activity/activity_recent_panel.dart';
import 'package:meept_ui/features/activity/activity_tab.dart';
import 'package:meept_ui/features/calendar/calendar_panel.dart';
import 'package:meept_ui/features/home/widgets/gui_topbar.dart'
    show kTopBarHeight;
import 'package:meept_ui/features/intake/intake_tab.dart';
import 'package:meept_ui/features/ios/ios_shell_state.dart'
    show kIosRailWidth, kIosTouchTarget;
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart'
    show kanbanServiceProvider;
import 'package:meept_ui/features/kanban/kanban_service.dart';
import 'package:meept_ui/features/kanban/kanban_tab.dart';
import 'package:meept_ui/features/metrics/metrics_panel.dart';
import 'package:meept_ui/features/prompts/prompt_panel.dart';
import 'package:meept_ui/features/reflection/reflection_panel.dart';
import 'package:meept_ui/features/settings/users_panel.dart';
import 'package:meept_ui/features/tools/tools_hub.dart';
import 'package:meept_ui/features/voice/voice_page.dart'
    show VoicePage, VoicePageNotifier, voiceProvider;
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart' show MainConfigFile;
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../support/hermetic_sdk_client.dart';

// C1 body geometry: screen minus the 50pt rail and the 48pt iOS top bar.
const Size _portraitContent = Size(390 - kIosRailWidth, 844 - kTopBarHeight);
const Size _landscapeContent = Size(844 - kIosRailWidth, 390 - kTopBarHeight);

const double _collapseBreakpoint = 760;

// ---------------------------------------------------------------------------
// Hermetic doubles
// ---------------------------------------------------------------------------

/// Answers the direct-dio overwatch legs so a probe never dials real HTTP.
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
  _GateSdkClient() : super(host: 'localhost', port: 65461) {
    dio.httpClientAdapter = _GateHttpAdapter();
  }

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async => {
    'timestamp': '2026-12-27T10:00:00Z',
    'active_agents': 1,
    'requests_per_sec': 1.0,
    'queue_depth': 0,
    'total_jobs': 1,
    'running_jobs': 0,
    'pending_jobs': 0,
  };

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async => const {
    'events': <dynamic>[],
  };

  @override
  Future<MainConfigFile> getMainConfig() async => const MainConfigFile(
    path: '/tmp/meept.json5',
    content: '{"multiuser":{"enabled":true}}',
    writable: true,
  );
}

class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65461);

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

/// In-memory kanban sidecar: one board, three columns, three cards. No
/// transport is touched (reads overridden; event stream empty).
class _FakeKanbanService extends KanbanService {
  _FakeKanbanService() : super(host: '127.0.0.1', bearerToken: 'gate-token');

  @override
  Stream<KanbanBoardEvent> boardEvents() =>
      const Stream<KanbanBoardEvent>.empty();

  @override
  Future<List<KanbanBoard>> listBoards() async => const [
    KanbanBoard(id: 'b1', name: 'delivery'),
  ];

  @override
  Future<List<KanbanColumn>> listColumns(String boardId) async => const [
    KanbanColumn(
      id: 'c-todo',
      boardId: 'b1',
      name: 'todo',
      position: 0,
      wip: 0,
    ),
    KanbanColumn(
      id: 'c-doing',
      boardId: 'b1',
      name: 'doing',
      position: 1,
      wip: 2,
    ),
    KanbanColumn(
      id: 'c-done',
      boardId: 'b1',
      name: 'done',
      position: 2,
      wip: 0,
    ),
  ];

  @override
  Future<List<KanbanCard>> listCards({
    String? boardId,
    String? columnId,
    int? limit,
  }) async => const [
    KanbanCard(
      id: 'card-1',
      boardId: 'b1',
      columnId: 'c-todo',
      title: 'tune the ignition',
      labels: ['engine'],
      employeeId: 'emp-engine',
      order: 0,
    ),
    KanbanCard(
      id: 'card-2',
      boardId: 'b1',
      columnId: 'c-doing',
      title: 'wire the harness',
      order: 0,
    ),
    KanbanCard(
      id: 'card-3',
      boardId: 'b1',
      columnId: 'c-done',
      title: 'ship it',
      order: 0,
    ),
  ];

  @override
  Future<void> dispose() async {}
}

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

Future<void> _pumpFrames(WidgetTester tester, {int frames = 10}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

/// Mounts [panel] at the iOS body content size inside the iOS platform
/// override, runs [body], then unmounts the tree so every widget-owned poll
/// timer is cancelled before the test ends.
Future<void> _runPanel(
  WidgetTester tester, {
  required Size content,
  required Widget panel,
  required Future<void> Function() body,
}) async {
  debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = const Size(390, 844);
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

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: Align(
            alignment: Alignment.topLeft,
            child: SizedBox(
              width: content.width,
              height: content.height,
              child: panel,
            ),
          ),
        ),
      ),
    ),
  );
  await _pumpFrames(tester);
  try {
    await body();
  } finally {
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 50));
  }
}

void _expectNoException(WidgetTester tester, String what) {
  expect(
    tester.takeException(),
    isNull,
    reason: 'no RenderFlex overflow / exception: $what',
  );
}

void _expectMinTouch(WidgetTester tester, Finder finder, String reason) {
  expect(finder, findsOneWidget, reason: '$reason must exist');
  final size = tester.getSize(finder);
  expect(
    size.height,
    greaterThanOrEqualTo(kIosTouchTarget),
    reason: '$reason height ${size.height} < $kIosTouchTarget',
  );
  expect(
    size.width,
    greaterThanOrEqualTo(kIosTouchTarget),
    reason: '$reason width ${size.width} < $kIosTouchTarget',
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  final sizes = <(String, Size)>[
    ('portrait 340x796', _portraitContent),
    ('landscape 794x342', _landscapeContent),
  ];

  group('C2/C4 tools hub', () {
    for (final (label, content) in sizes) {
      testWidgets('tools hub renders clean at $label with 44pt refresh', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const ToolsHub(),
          body: () async {
            _expectNoException(tester, 'tools hub @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('tools-hub-refresh')),
              'tools hub refresh',
            );
            if (content.width < _collapseBreakpoint) {
              final row = find.byKey(const ValueKey('tool-row-memory'));
              expect(
                row,
                findsOneWidget,
                reason: 'tool rows render in the hub list',
              );
              expect(
                tester.getSize(row).width,
                greaterThanOrEqualTo(content.width - 40),
                reason:
                    'C2: below 760pt the tool list takes the full body '
                    'width (category nav becomes a strip/dropdown)',
              );
            }
          },
        );
      });
    }
  });

  group('C2/C4 voice page', () {
    for (final (label, content) in sizes) {
      testWidgets('voice page renders clean at $label with 44pt actions', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const VoicePage(),
          body: () async {
            _expectNoException(tester, 'voice page @ $label');
            _expectMinTouch(
              tester,
              find.byTooltip('refresh status'),
              'voice refresh',
            );
          },
        );
      });
    }
  });

  group('C2/C4 reflection panel', () {
    for (final (label, content) in sizes) {
      testWidgets('reflection renders clean at $label with 44pt refresh', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const ReflectionPanel(),
          body: () async {
            _expectNoException(tester, 'reflection @ $label');
            _expectMinTouch(
              tester,
              find.byTooltip('refresh'),
              'reflection refresh',
            );
          },
        );
      });
    }
  });

  group('C2/C4 prompts panel', () {
    for (final (label, content) in sizes) {
      testWidgets('prompts render clean at $label with 44pt reload', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const PromptPanel(),
          body: () async {
            _expectNoException(tester, 'prompts @ $label');
            _expectMinTouch(
              tester,
              find.byTooltip('reload prompts'),
              'prompts reload',
            );
          },
        );
      });
    }
  });

  group('C2/C4 calendar panel', () {
    for (final (label, content) in sizes) {
      testWidgets('calendar renders clean at $label with 44pt actions', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const CalendarPanel(),
          body: () async {
            _expectNoException(tester, 'calendar @ $label');
            _expectMinTouch(
              tester,
              find.byTooltip('refresh'),
              'calendar refresh',
            );
            _expectMinTouch(
              tester,
              find.byTooltip('create event'),
              'calendar create event',
            );
          },
        );
      });
    }
  });

  group('C2/C4 metrics panel', () {
    for (final (label, content) in sizes) {
      testWidgets('metrics renders clean at $label with 44pt refresh', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const MetricsPanel(),
          body: () async {
            _expectNoException(tester, 'metrics @ $label');
            _expectMinTouch(
              tester,
              find.byTooltip('refresh metrics'),
              'metrics refresh',
            );
          },
        );
      });
    }
  });

  group('C2/C4 users panel', () {
    for (final (label, content) in sizes) {
      testWidgets('users renders clean at $label with 44pt refresh', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const UsersPanel(),
          body: () async {
            _expectNoException(tester, 'users @ $label');
            _expectMinTouch(tester, find.byTooltip('refresh'), 'users refresh');
          },
        );
      });
    }
  });

  group('C2/C4 kanban tab', () {
    for (final (label, content) in sizes) {
      testWidgets('kanban board renders clean at $label with 44pt refresh', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const KanbanTab(),
          body: () async {
            expect(
              find.text('tune the ignition'),
              findsOneWidget,
              reason: 'seeded kanban card must render',
            );
            _expectNoException(tester, 'kanban @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('kanban-refresh')),
              'kanban refresh',
            );
          },
        );
      });
    }
  });

  group('C2/C4 activity tab', () {
    for (final (label, content) in sizes) {
      testWidgets('activity renders clean at $label with 44pt sort controls '
          'and the C2 collapse rule', (tester) async {
        await _runPanel(
          tester,
          content: content,
          panel: const ActivityTab(),
          body: () async {
            _expectNoException(tester, 'activity @ $label');
            expect(
              find.byType(ActivityList),
              findsOneWidget,
              reason: 'activity list renders',
            );
            final sortChrono = find
                .ancestor(
                  of: find.text('chrono'),
                  matching: find.byType(InkWell),
                )
                .first;
            _expectMinTouch(tester, sortChrono, 'activity sort chrono');
            if (content.width < _collapseBreakpoint) {
              expect(
                find.byType(ActivityRecentPanel),
                findsNothing,
                reason:
                    'C2: below 760pt activity is list-first (the detail '
                    'panels are not in the tree until a row is selected)',
              );
            } else {
              expect(
                find.byType(ActivityRecentPanel),
                findsOneWidget,
                reason: 'above 760pt the desktop list + detail split stays',
              );
            }
          },
        );
      });
    }
  });

  group('C2/C4 intake tab', () {
    for (final (label, content) in sizes) {
      testWidgets('intake renders clean at $label with 44pt refresh', (
        tester,
      ) async {
        await _runPanel(
          tester,
          content: content,
          panel: const IntakeTab(),
          body: () async {
            _expectNoException(tester, 'intake @ $label');
            _expectMinTouch(
              tester,
              find.widgetWithText(TextButton, 'refresh'),
              'intake refresh',
            );
          },
        );
      });
    }
  });
}
