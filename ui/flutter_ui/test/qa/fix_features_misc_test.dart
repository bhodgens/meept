// Regression tests for fixwave-22 feature-misc issues:
//   #354 automations/overwatch footer keyboard hints (`j/k`, `enter`, `a`)
//   #357 metrics polling lifecycle after the panel unmounts
//   #358 prompt/skill card semantics double-announcement
//
// All fixtures are hermetic: fake SDK clients / fake Dio adapter in-process.
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/automations/automations_list.dart';
import 'package:meept_ui/features/metrics/metrics_panel.dart';
import 'package:meept_ui/features/overwatch/mission_panes.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/overwatch/overwatch_tab.dart';
import 'package:meept_ui/features/overwatch/board_view.dart';
import 'package:meept_ui/features/prompts/prompt_panel.dart';
import 'package:meept_ui/features/skills/skill_panel.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/automation_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import 'qa_support.dart';
import '../support/hermetic_sdk_client.dart';

// ===== Shared fixtures =====

Map<String, dynamic> _automationJob(String id, String name) => {
  'id': id,
  'name': name,
  'type': 'agent',
  'schedule': '0 9 * * *',
  'enabled': true,
  'next_run': '2026-12-28T09:00:00-07:00',
  'run_count': 1,
  'is_running': false,
  'timing': {'kind': 'daily', 'time': '09:00:00'},
  'config': {'id': id},
};

/// SDK double serving a fixed scheduler-job list.
class _AutomationsClient extends HermeticSdkClient {
  _AutomationsClient(this.jobs) : super(host: '127.0.0.1', port: 65432);

  final List<Map<String, dynamic>> jobs;

  @override
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async =>
      jobs.map((j) => Map<String, dynamic>.from(j)).toList();

  @override
  Future<Map<String, dynamic>> runSchedulerJob(String id) async => {
    'success': true,
    'job_id': id,
    'error': '',
  };

  @override
  Future<void> pauseSchedulerJob(String id) async {}

  @override
  Future<void> resumeSchedulerJob(String id) async {}

  @override
  Future<void> deleteSchedulerJob(String id) async {}
}

/// Counting metrics client with no network/timer side effects.
class _MetricsCountingClient extends HermeticSdkClient {
  _MetricsCountingClient() : super(host: '127.0.0.1', port: 65432);

  int liveCalls = 0;

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async {
    liveCalls++;
    return {
      'timestamp': '2026-12-27T10:00:00Z',
      'active_agents': 1,
      'requests_per_sec': 1.0,
      'queue_depth': 0,
      'total_jobs': 1,
      'running_jobs': 0,
      'pending_jobs': 0,
    };
  }

  @override
  Future<Map<String, dynamic>> getReviewMetrics({
    String window = '30d',
    String groupBy = 'model',
  }) async => {'window': window, 'group_by': groupBy, 'rows': const []};

  @override
  Future<List<ReviewBreakdownRow>> getReviewBreakdown({
    String window = '24h',
  }) async => const [];
}

/// Permanently disconnected websocket (forces the HTTP poll fallback).
class _DeadMetricsSocket extends WebSocketService {
  _DeadMetricsSocket() : super(host: '127.0.0.1', port: 65432);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;

  @override
  Stream<Map<String, dynamic>> subscribeToMetrics() =>
      const Stream<Map<String, dynamic>>.empty();
}

/// Overwatch fake adapter with two missions in one project.
class _OverwatchAdapter implements HttpClientAdapter {
  static final Map<String, List<String>> _jsonHeaders = {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  };

  static Map<String, dynamic> _mission(String goalId, String objective) => {
    'project_id': 'alpha',
    'project_name': 'alpha',
    'goal': {
      'id': goalId,
      'employee_id': 'forge',
      'state': 'active',
      'objective': objective,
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

  static final Map<String, dynamic> _routes = {
    '/api/v1/missions': {
      'project': null,
      'missions': [
        _mission('g-a1', 'first mission'),
        _mission('g-b2', 'second mission'),
      ],
    },
    '/api/v1/attention': {'items': const []},
  };

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<List<int>>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final body = _routes[options.uri.path];
    if (body == null) {
      return ResponseBody.fromString('{}', 404, headers: _jsonHeaders);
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

SdkApiClient _overwatchClient(_OverwatchAdapter adapter) {
  final client = SdkApiClient(host: '127.0.0.1', port: 65432);
  client.dio.httpClientAdapter = adapter;
  return client;
}

// ===== #354: keyboard navigation =====

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('#354 automations keyboard', () {
    testWidgets(
      'j/k move selection, enter opens detail, a opens the actions menu',
      (tester) async {
        tester.view.physicalSize = const Size(1200, 900);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        final client = _AutomationsClient([
          _automationJob('j-1', 'first automation'),
          _automationJob('j-2', 'second automation'),
        ]);
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);

        final opened = <String>[];
        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: MaterialApp(
              home: Scaffold(
                body: Column(
                  children: [
                    AutomationsList(onOpenDetail: (job) => opened.add(job.id)),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.runAsync(
          () => container.read(automationProvider.notifier).refresh(),
        );
        await tester.pump();
        await tester.pump();
        expect(find.byKey(const ValueKey('automation-j-1')), findsOneWidget);

        // j selects first, enter opens it.
        await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
        await tester.pump();
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();
        expect(opened, ['j-1']);

        // j moves to second, enter opens second.
        await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
        await tester.pump();
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();
        expect(opened, ['j-1', 'j-2']);

        // k moves back to first.
        await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
        await tester.pump();
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();
        expect(opened, ['j-1', 'j-2', 'j-1']);

        // a opens the selected row's actions menu (same menu pointer opens).
        await tester.sendKeyEvent(LogicalKeyboardKey.keyA);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 400));
        expect(
          find.byKey(const ValueKey('surface-menu-pause')),
          findsOneWidget,
        );
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 400));

        // Arrow keys mirror j/k.
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
        await tester.pump();
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();
        expect(opened, ['j-1', 'j-2', 'j-1', 'j-2']);
      },
    );
  });

  group('#354 overwatch keyboard', () {
    testWidgets(
      'j/k move mission selection and enter opens drill for the selected '
      'mission',
      (tester) async {
        tester.view.physicalSize = const Size(1500, 1000);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWith(
              (_) => _overwatchClient(_OverwatchAdapter()),
            ),
          ],
        );
        addTearDown(container.dispose);

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(home: Scaffold(body: OverwatchTab())),
          ),
        );
        await tester.runAsync(
          () => container.read(overwatchProvider.notifier).refresh(),
        );
        await tester.pump();
        await tester.pump();
        expect(find.byType(BoardView), findsOneWidget);
        expect(
          find.byKey(const ValueKey('overwatch-mission-card-g-a1')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('overwatch-mission-card-g-b2')),
          findsOneWidget,
        );

        // j once -> first mission (g-a1); j again -> second (g-b2).
        await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
        await tester.pump();
        await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
        await tester.pump();
        await tester.sendKeyEvent(LogicalKeyboardKey.enter);
        await tester.pump();

        expect(container.read(selectedProjectProvider), 'alpha');
        expect(container.read(selectedMissionProvider)?.goal.id, 'g-b2');
        expect(find.byType(MissionPanes), findsOneWidget);
        expect(find.byType(BoardView), findsNothing);

        // Unmount to release the tab's poll timers cleanly.
        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pump();
      },
    );
  });

  // ===== #357: metrics polling lifecycle =====

  group('#357 metrics lifecycle', () {
    test('setActive pauses and resumes the fallback poll timer', () {
      final notifier = MetricsNotifier(
        sdkClient: _MetricsCountingClient(),
        websocket: _DeadMetricsSocket(),
      );
      expect(notifier.isPollingActive, isTrue);
      notifier.setActive(false);
      expect(notifier.isPollingActive, isFalse);
      notifier.setActive(true);
      expect(notifier.isPollingActive, isTrue);
      notifier.dispose();
      expect(notifier.isPollingActive, isFalse);
    });

    testWidgets('polling stops when the metrics panel unmounts', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1400, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _MetricsCountingClient();
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => client),
          websocketProvider.overrideWith((_) => _DeadMetricsSocket()),
        ],
      );
      addTearDown(container.dispose);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: MetricsPanel())),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 30));

      final notifier = container.read(metricsProvider.notifier);
      expect(notifier.isPollingActive, isTrue);
      final initial = client.liveCalls;
      expect(initial, greaterThan(0));

      // While mounted the 10s fallback poll keeps firing.
      await tester.pump(const Duration(seconds: 25));
      expect(client.liveCalls, greaterThan(initial));

      // Leaving the panel cancels the timer; no further polls after unmount.
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump();
      expect(notifier.isPollingActive, isFalse);
      final stopped = client.liveCalls;
      await tester.pump(const Duration(seconds: 35));
      expect(client.liveCalls, stopped);
    });
  });

  // ===== #358: prompt/skill semantics =====

  group('#358 semantics', () {
    testWidgets('prompt card announces one clean button label, no child text', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      final client = SurfaceSdkClient(loadMockDataset());
      await pumpSurface(tester, const PromptPanel(), client: client);
      await tester.pump(const Duration(milliseconds: 50));

      final card = find.bySemanticsLabel('open prompt qa-prompt');
      expect(card, findsOneWidget);
      final data = tester.getSemantics(card).getSemanticsData();
      expect(data.label, 'open prompt qa-prompt');
      expect(data.hasAction(SemanticsAction.tap), isTrue);

      // Decorative child text (tier badge + source path chip) is excluded so
      // it cannot double-announce alongside the card label.
      expect(find.bySemanticsLabel('project'), findsNothing);
      expect(
        find.bySemanticsLabel('config/prompts/qa-prompt.md'),
        findsNothing,
      );
      handle.dispose();
    });

    testWidgets('prompt detail action button announces a single clean label', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      final client = SurfaceSdkClient(loadMockDataset());
      await pumpSurface(tester, const PromptPanel(), client: client);
      await tester.pump(const Duration(milliseconds: 50));

      await tester.tap(find.text('qa-prompt'));
      await tester.pumpAndSettle(const Duration(milliseconds: 200));

      final validate = find.bySemanticsLabel('validate');
      expect(validate, findsOneWidget);
      final data = tester.getSemantics(validate).getSemanticsData();
      expect(data.label, 'validate');
      expect(data.hasAction(SemanticsAction.tap), isTrue);
      handle.dispose();
    });

    testWidgets('skill card announces one clean button label, no child text', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      final client = SurfaceSdkClient(loadMockDataset());
      await pumpSurface(tester, const SkillPanel(), client: client);
      await tester.pump(const Duration(milliseconds: 50));

      final card = find.bySemanticsLabel('open skill qa skill one');
      expect(card, findsOneWidget);
      final data = tester.getSemantics(card).getSemanticsData();
      expect(data.label, 'open skill qa skill one');
      expect(data.hasAction(SemanticsAction.tap), isTrue);
      expect(find.bySemanticsLabel('first mock skill'), findsNothing);
      handle.dispose();
    });
  });
}
