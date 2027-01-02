// C2/C4 gate tests: iOS section parity for the six non-chat rail sections
// (plans, tasks, agents, overwatch, queue, automations).
//
// Contract pins (master C1/C2/C4):
//   * portrait 390x844  -> IosShell body is 340pt wide (50pt rail);
//   * landscape 844x390 -> IosShell body is 794pt wide;
//   * mounting IosShell(section: s) at both sizes throws no exception
//     (no RenderFlex overflow);
//   * below 760pt content width (portrait) the master/detail splits collapse
//     to list-first: the detail pane is NOT in the tree until a row is
//     selected, and selecting a row surfaces the detail with a back
//     affordance keyed `ios-panel-back` (same key leaf 02 defines for the
//     non-rail panel chrome, >=44pt);
//   * the overwatch drill panes stack vertically below 760pt (mission panes
//     then attention pane), and both states (empty board + drill) mount at
//     both sizes;
//   * primary action controls are >=44pt (kIosTouchTarget) on iOS.
//
// Gate fixture law (wave 2): debugDefaultTargetPlatformOverride is set inside
// the pump helper and cleared with addTearDown; pumps are bounded (no
// pumpAndSettle on chat-mounted trees). The stub SDK client installs a dio
// adapter for the overwatch missions/attention legs and overrides the voice
// service seam so no probe touches real HTTP.
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/features/agents/agents_list_tab.dart'
    show voiceServiceProvider;
import 'package:meept_ui/features/ios/ios_shell.dart';
import 'package:meept_ui/features/ios/ios_shell_state.dart'
    show kIosRailWidth, kIosTouchTarget;
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../support/hermetic_sdk_client.dart';

const Size _portrait = Size(390, 844);
const Size _landscape = Size(844, 390);

const Key _backKey = ValueKey('ios-panel-back');

const String _projectId = 'proj-alpha';
const String _projectPath = '/repo/alpha';

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

Map<String, dynamic> _projectJson() => {
  'id': _projectId,
  'name': 'alpha',
  'mode': 'git',
  'branch': 'main',
  'local_path': _projectPath,
  'status': 'active',
};

Map<String, dynamic> _planJson() => {
  'id': 'p1',
  'title': 'ios parity plan',
  'description': 'gate fixture plan',
  'project_id': _projectId,
  'state': 'executing',
  'created_at': '2026-12-20T10:00:00Z',
  'updated_at': '2026-12-21T10:00:00Z',
  'phases': [
    {
      'id': 'ph1',
      'plan_id': 'p1',
      'name': 'wave one',
      'sequence': 1,
      'total_steps': 2,
      'completed_steps': 1,
      'failed_steps': 0,
      'state': 'executing',
    },
  ],
};

Map<String, dynamic> _rollupJson() => {
  'plans': [
    {
      'plan_id': 'p1',
      'tokens': 1200,
      'cost_usd': 1.25,
      'days': [
        {'date': '2026-12-19', 'tokens': 1200, 'cost_usd': 1.25},
      ],
    },
  ],
  'totals': {'tokens': 1200, 'cost_usd': 1.25},
  'window': {'from': '2026-11-20', 'to': '2026-12-20'},
  'unattributed': {'tokens': 0, 'cost_usd': 0},
};

Map<String, dynamic> _taskJson() => {
  'id': 't1',
  'name': 'first task',
  'description': 'gate fixture task',
  'state': 'completed',
  'project_dir': _projectPath,
  'plan_id': 'p1',
  'plan_name': 'ios parity plan',
  'created_at': '2026-12-20T10:00:00Z',
  'updated_at': '2026-12-20T11:00:00Z',
};

Map<String, dynamic> _agentJson() => {
  'id': 'eve',
  'name': 'Eve',
  'type': 'employee',
  'status': 'idle',
  'active_count': 0,
  'daily_cost_cents': 0,
  'role': 'engineer',
  'description': 'gate fixture employee',
};

Map<String, dynamic> _missionJson() => {
  'project_id': _projectId,
  'project_name': 'alpha',
  'goal': {
    'id': 'g-a1',
    'employee_id': 'forge',
    'state': 'active',
    'objective': 'first mission',
    'autonomy_tier': 2,
    'health': 'ok',
    'max_rounds': 4,
    'rounds_started': 1,
  },
  'plans': const [],
  'tasks': const [],
  'rollup': {
    'cost_usd': 1.0,
    'tokens_sent': 0,
    'tokens_recv': 0,
    'calls': 0,
    'errors': 0,
  },
  'asks': 0,
};

Map<String, dynamic> _queueJobJson() => {
  'id': 'job-1',
  'task_id': 't1',
  'agent_id': '',
  'type': 'one_off',
  'priority': 3,
  'state': 'pending',
  'payload': {'prompt': 'hello world'},
  'max_retries': 3,
  'retry_count': 0,
  'error': '',
  'claimed_by': '',
  'created_at': '2026-12-20T10:00:00Z',
};

Map<String, dynamic> _automationJobJson() => {
  'id': 'j-daily',
  'name': 'daily standup',
  'type': 'agent',
  'schedule': '0 9 * * *',
  'enabled': true,
  'next_run': '2026-12-29T09:00:00-07:00',
  'last_run': '2026-12-28T09:00:00-07:00',
  'run_count': 3,
  'is_running': false,
  'timing': {
    'kind': 'daily',
    'time': '09:00:00',
    'time_zone': 'America/Denver',
  },
  'target': {'kind': 'session', 'session_id': 'sess-7'},
  'config': {
    'id': 'j-daily',
    'permission': 'read-only',
    'agent_config': {'prompt': 'post the standup summary'},
    'tags': ['standup'],
  },
};

// ---------------------------------------------------------------------------
// Hermetic doubles
// ---------------------------------------------------------------------------

/// Answers the two overwatch legs that bypass SdkApiClient (the notifier calls
/// `client.dio.get('/api/v1/missions')` and `/api/v1/attention` directly), so
/// a probe never dials real HTTP.
class _GateHttpAdapter implements HttpClientAdapter {
  _GateHttpAdapter({this.overwatchEmpty = false});

  final bool overwatchEmpty;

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
        body = overwatchEmpty
            ? const {'missions': <dynamic>[]}
            : {
                'missions': [_missionJson()],
              };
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
  _GateSdkClient({bool overwatchEmpty = false})
    : super(host: 'localhost', port: 65460) {
    dio.httpClientAdapter = _GateHttpAdapter(overwatchEmpty: overwatchEmpty);
  }

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [_projectJson()];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => [_planJson()];

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async => _rollupJson();

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => [_taskJson()];

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async => {
    'agents': [_agentJson()],
  };

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => [_agentJson()];

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async => [
    _queueJobJson(),
  ];

  @override
  Future<Map<String, dynamic>> getQueueStats() async => {
    'ByState': {'pending': 2, 'processing': 1, 'completed': 5},
    'DeadCount': 0,
  };

  @override
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async => [
    _automationJobJson(),
  ];
}

class _OfflineWebSocket extends WebSocketService {
  _OfflineWebSocket() : super(host: 'localhost', port: 65460);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

/// Fake voice service: the agents roster tab polls live calls on a 2s ticker,
/// so the contract must answer locally (no bus/HTTP traffic).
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

// ---------------------------------------------------------------------------
// Harness
// ---------------------------------------------------------------------------

/// Bounded frame pump. 14 x 100ms advances the fake clock past the 1s first
/// tick of the overwatch/metrics pollers without tripping pumpAndSettle.
Future<void> _pumpFrames(WidgetTester tester, {int frames = 14}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

/// Mounts [IosShell] on iOS at [size], runs [body], then unmounts the tree so
/// every widget-owned poll timer is cancelled before the test ends.
Future<void> _runShell(
  WidgetTester tester, {
  required GuiSection section,
  required Size size,
  bool overwatchEmpty = false,
  required Future<void> Function(ProviderContainer container) body,
}) async {
  // Platform override scoped to the testWidgets body; addTearDown runs inside
  // the test zone (wave-2 gate fixture lesson).
  debugDefaultTargetPlatformOverride = TargetPlatform.iOS;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final client = _GateSdkClient(overwatchEmpty: overwatchEmpty);
  final ws = _OfflineWebSocket();
  final voice = _FakeVoiceService();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      websocketProvider.overrideWithValue(ws),
      activeProjectProvider.overrideWith(
        (ref) => const Project(
          id: _projectId,
          name: 'alpha',
          localPath: _projectPath,
        ),
      ),
      projectScopeProvider.overrideWith((ref) => ProjectScope.project),
      // The agents roster + voice panel seams must never build a real
      // VoiceService (it would talk HTTP to the daemon).
      voiceServiceProvider.overrideWithValue(voice),
    ],
  );
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(body: IosShell(section: section)),
      ),
    ),
  );
  await _pumpFrames(tester);
  try {
    await body(container);
  } finally {
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump(const Duration(milliseconds: 50));
  }
}

/// Asserts [finder] exists and measures at least the iOS touch target.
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

/// The C2 detail back affordance: key `ios-panel-back`, >=44pt on iOS.
void _expectBackAffordance(WidgetTester tester, String section) {
  final back = find.byKey(_backKey);
  expect(
    back,
    findsOneWidget,
    reason: 'C2/C3: $section detail must offer a back affordance',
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

void _expectNoException(WidgetTester tester, String what) {
  expect(
    tester.takeException(),
    isNull,
    reason: 'no RenderFlex overflow / exception: $what',
  );
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  // C2: every section mounts at both sizes with no exception/overflow.
  final sizes = <(String, Size)>[
    ('portrait 390x844', _portrait),
    ('landscape 844x390', _landscape),
  ];
  const railSections = <GuiSection>[
    GuiSection.plans,
    GuiSection.tasks,
    GuiSection.agents,
    GuiSection.overwatch,
    GuiSection.queue,
    GuiSection.automations,
  ];

  for (final (label, size) in sizes) {
    group('C2 mount clean - $label', () {
      for (final section in railSections) {
        testWidgets('${section.name} renders without exception/overflow', (
          tester,
        ) async {
          await _runShell(
            tester,
            section: section,
            size: size,
            body: (container) async {
              _expectNoException(tester, '${section.name} @ $label');
              expect(find.byType(IosShell), findsOneWidget);
            },
          );
        });
      }

      testWidgets('overwatch empty board renders without exception', (
        tester,
      ) async {
        await _runShell(
          tester,
          section: GuiSection.overwatch,
          size: size,
          overwatchEmpty: true,
          body: (container) async {
            _expectNoException(tester, 'overwatch empty board @ $label');
            expect(
              find.byKey(const ValueKey('overwatch-board-empty')),
              findsOneWidget,
            );
          },
        );
      });
    });
  }

  // C4: primary action controls are >=44pt on iOS at both sizes.
  group('C4 primary actions >=44pt', () {
    for (final (label, size) in sizes) {
      testWidgets('plans mode toggle is 44pt @ $label', (tester) async {
        await _runShell(
          tester,
          section: GuiSection.plans,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'plans @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('plans-mode-hierarchical')),
              'plans mode toggle',
            );
          },
        );
      });

      testWidgets('tasks filter chip is 44pt @ $label', (tester) async {
        await _runShell(
          tester,
          section: GuiSection.tasks,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'tasks @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('tasks-filter-chip-all')),
              'tasks filter chip',
            );
          },
        );
      });

      testWidgets('agents actions are 44pt @ $label', (tester) async {
        await _runShell(
          tester,
          section: GuiSection.agents,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'agents @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('agents-new-employee')),
              'agents new employee',
            );
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('agents-list-refresh')),
              'agents refresh',
            );
          },
        );
      });

      testWidgets('overwatch refresh is 44pt @ $label', (tester) async {
        await _runShell(
          tester,
          section: GuiSection.overwatch,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'overwatch @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('overwatch-refresh')),
              'overwatch refresh',
            );
          },
        );
      });

      testWidgets('queue primary action is 44pt @ $label', (tester) async {
        await _runShell(
          tester,
          section: GuiSection.queue,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'queue @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('surface-topbar-action')),
              'queue primary action',
            );
          },
        );
      });

      testWidgets('automations primary action is 44pt @ $label', (
        tester,
      ) async {
        await _runShell(
          tester,
          section: GuiSection.automations,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'automations @ $label');
            _expectMinTouch(
              tester,
              find.byKey(const ValueKey('surface-topbar-action')),
              'automations primary action',
            );
          },
        );
      });
    }
  });

  // C2: below 760pt content width (the 340pt portrait body) master/detail
  // splits collapse to list-first; selecting a row surfaces the detail with
  // a back affordance.
  group('C2 portrait master/detail collapses (340pt body)', () {
    testWidgets('plans: detail absent until a row is selected, then opens '
        'with back', (tester) async {
      await _runShell(
        tester,
        section: GuiSection.plans,
        size: _portrait,
        body: (container) async {
          _expectNoException(tester, 'plans portrait');
          const detail = ValueKey('plans-detail-pane');
          expect(
            find.byKey(detail),
            findsNothing,
            reason: 'C2: below 760pt the plans detail pane is list-first',
          );
          expect(
            find.byKey(const ValueKey('plans-row-p1-c0')),
            findsOneWidget,
            reason: 'seeded plan row must be visible in the table',
          );
          await tester.tap(find.byKey(const ValueKey('plans-row-p1-c0')));
          await _pumpFrames(tester, frames: 6);

          expect(
            find.byKey(const ValueKey('plans-phase-0')),
            findsOneWidget,
            reason: 'selecting a plan opens its detail (phase list visible)',
          );
          _expectBackAffordance(tester, 'plans');
        },
      );
    });

    testWidgets('tasks: detail absent until a row is selected, then opens '
        'with back', (tester) async {
      await _runShell(
        tester,
        section: GuiSection.tasks,
        size: _portrait,
        body: (container) async {
          _expectNoException(tester, 'tasks portrait');
          const detail = ValueKey('tasks-detail-pane');
          expect(
            find.byKey(detail),
            findsNothing,
            reason: 'C2: below 760pt the tasks detail pane is list-first',
          );
          final row = find.byKey(const ValueKey('tasks-row-unsel-t1'));
          expect(row, findsOneWidget, reason: 'seeded task row must render');
          await tester.tap(row);
          await _pumpFrames(tester, frames: 6);

          expect(
            find.byKey(const ValueKey('tasks-inspector')),
            findsOneWidget,
            reason: 'selecting a task opens the inspector pane/sheet',
          );
          _expectBackAffordance(tester, 'tasks');
        },
      );
    });

    testWidgets('agents: dashboard absent until an agent is selected, then '
        'opens with back', (tester) async {
      await _runShell(
        tester,
        section: GuiSection.agents,
        size: _portrait,
        body: (container) async {
          _expectNoException(tester, 'agents portrait');
          const dashboard = ValueKey('agent-overview-now');
          expect(
            find.byKey(dashboard),
            findsNothing,
            reason: 'C2: below 760pt the agents dashboard is list-first',
          );
          final row = find.byKey(const ValueKey('agent-roster-row-eve'));
          expect(row, findsOneWidget, reason: 'seeded roster row must render');
          await tester.tap(row);
          await _pumpFrames(tester, frames: 6);

          expect(
            find.byKey(dashboard),
            findsOneWidget,
            reason: 'selecting an agent opens its dashboard',
          );
          _expectBackAffordance(tester, 'agents');
        },
      );
    });

    testWidgets('queue: detail absent until a row is selected, then opens '
        'with back', (tester) async {
      await _runShell(
        tester,
        section: GuiSection.queue,
        size: _portrait,
        body: (container) async {
          _expectNoException(tester, 'queue portrait');
          const detail = ValueKey('queue-detail-pane');
          expect(
            find.byKey(detail),
            findsNothing,
            reason: 'C2: below 760pt the queue detail pane is list-first',
          );
          final row = find.byKey(const ValueKey('queue-row-tap-job-1'));
          expect(row, findsOneWidget, reason: 'seeded queue row must render');
          await tester.tap(row);
          await _pumpFrames(tester, frames: 6);

          expect(
            find.byKey(const ValueKey('queue-detail')),
            findsOneWidget,
            reason: 'selecting a job opens its detail pane/sheet',
          );
          _expectBackAffordance(tester, 'queue');
        },
      );
    });

    testWidgets('automations: detail absent until a row is selected, then '
        'opens with back', (tester) async {
      await _runShell(
        tester,
        section: GuiSection.automations,
        size: _portrait,
        body: (container) async {
          _expectNoException(tester, 'automations portrait');
          const detail = ValueKey('automation-detail-pane');
          expect(
            find.byKey(detail),
            findsNothing,
            reason:
                'C2: below 760pt the automations detail pane is '
                'list-first',
          );
          final row = find.byKey(const ValueKey('automation-row-j-daily'));
          expect(
            row,
            findsOneWidget,
            reason: 'seeded automation row must render',
          );
          await tester.tap(row);
          await _pumpFrames(tester, frames: 6);

          expect(
            find.byKey(const ValueKey('automation-detail-j-daily')),
            findsOneWidget,
            reason: 'selecting an automation opens its detail pane/sheet',
          );
          _expectBackAffordance(tester, 'automations');
        },
      );
    });
  });

  // C2: the overwatch drill state at both sizes; below 760pt the drill panes
  // stack vertically (mission panes then attention pane).
  group('C2 overwatch drill state', () {
    for (final (label, size) in sizes) {
      testWidgets('drill mounts clean and shows both panes @ $label', (
        tester,
      ) async {
        await _runShell(
          tester,
          section: GuiSection.overwatch,
          size: size,
          body: (container) async {
            _expectNoException(tester, 'overwatch board @ $label');
            final card = find.byKey(
              const ValueKey('overwatch-mission-card-g-a1'),
            );
            expect(card, findsOneWidget, reason: 'seeded mission card');
            await tester.tap(card);
            await _pumpFrames(tester, frames: 8);
            _expectNoException(tester, 'overwatch drill @ $label');

            final missionPanes = find.byKey(
              const ValueKey('overwatch-mission-panes'),
            );
            final attention = find.byKey(
              const ValueKey('overwatch-attention-pane'),
            );
            expect(missionPanes, findsOneWidget);
            expect(attention, findsOneWidget);

            if (size.width - kIosRailWidth < 760) {
              final missionRect = tester.getRect(missionPanes);
              final attentionRect = tester.getRect(attention);
              expect(
                attentionRect.top,
                greaterThanOrEqualTo(missionRect.bottom - 1.0),
                reason:
                    'C2: below 760pt the drill stacks mission panes then '
                    'attention pane (attention top ${attentionRect.top} vs '
                    'mission bottom ${missionRect.bottom})',
              );
            }
          },
        );
      });
    }
  });
}
