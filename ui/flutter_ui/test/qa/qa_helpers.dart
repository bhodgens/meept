// QA/UAT helpers for the GUI shell/navigation sweep (2026-12-27).
//
// The reusable mock dataset lives at tool/mock_daemon/mock_dataset.json; these
// helpers load it directly in-process (no shared mock server, no network) and
// adapt its raw rows into the wire shapes the production SDK client returns.
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, websocketProvider;
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

/// Locate and parse tool/mock_daemon/mock_dataset.json from the test CWD.
Map<String, dynamic> loadMockDataset() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final candidate = File(
      '${dir.path}${Platform.pathSeparator}tool${Platform.pathSeparator}'
      'mock_daemon${Platform.pathSeparator}mock_dataset.json',
    );
    if (candidate.existsSync()) {
      return jsonDecode(candidate.readAsStringSync()) as Map<String, dynamic>;
    }
    dir = dir.parent;
  }
  throw StateError(
    'mock_dataset.json not found from ${Directory.current.path}',
  );
}

/// Cached dataset for the whole test file.
final Map<String, dynamic> mockDataset = loadMockDataset();

/// Offline SDK client: every call the shell chrome can issue resolves empty.
class OfflineSdkClient extends HermeticSdkClient {
  OfflineSdkClient() : super(host: 'localhost', port: 65530);

  @override
  Future<Map<String, dynamic>> getDefaultModel() async => {'model': ''};

  @override
  Future<Map<String, dynamic>> getAcpAgents() async => {};

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    dynamic cancelToken,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<String> getClientConfig() async => '';
}

/// Dead socket: the shell's reconnect listener never fires, so no refresh or
/// poll timer starts. Mirrors gui_key_dispatch_test.dart.
class OfflineWebSocket extends WebSocketService {
  OfflineWebSocket() : super(host: 'localhost', port: 65530);

  @override
  Future<void> connect({String? path}) async {}
  @override
  void disconnect() {}
  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

/// Serves the mock dataset in-process for panels/providers that read through
/// [SdkApiClient]. Real HTTP behaviour (StubDaemon) stays for the flows that
/// need sockets or route-level modal tests.
class DatasetSdkClient extends HermeticSdkClient {
  DatasetSdkClient(
    this.dataset, {
    this.traces = const {},
    this.failTrace = false,
    this.tasksOverride,
    this.plansOverride,
  }) : super(host: 'localhost', port: 8081);

  final Map<String, dynamic> dataset;

  /// sessionId -> dispatch-trace entries. Absent = empty list.
  final Map<String, List<Map<String, dynamic>>> traces;
  bool failTrace;

  List<Map<String, dynamic>>? tasksOverride;
  List<Map<String, dynamic>>? plansOverride;

  /// Recorded calls for assertions.
  final List<String> traceRequests = [];
  final List<String> stepRequests = [];
  final List<String> stepToolCallRequests = [];
  final List<String> messageRequests = [];

  /// sessionId -> raw message rows returned by getMessagesPage.
  final Map<String, List<Map<String, dynamic>>> messageRowsBySession = {};

  List<Map<String, dynamic>> get sessions =>
      (dataset['sessions'] as List).cast<Map<String, dynamic>>();

  List<Map<String, dynamic>> get rawTasks =>
      tasksOverride ?? (dataset['tasks'] as List).cast<Map<String, dynamic>>();

  /// Mock plans adapted to the Plan model's wire keys (source_session from the
  /// fixture's session_id) plus phases derived from the fixture tasks.
  List<Map<String, dynamic>> get rawPlans {
    if (plansOverride != null) return plansOverride!;
    final tasks = rawTasks;
    final plans = (dataset['plans'] as List).cast<Map<String, dynamic>>();
    return [
      for (final plan in plans)
        {
          ...plan,
          'source_session': plan['session_id'] ?? '',
          if (plan['id'] == 'plan-qa-1')
            'phases': [
              {
                'id': 'phase-qa-1',
                'plan_id': 'plan-qa-1',
                'name': 'verify',
                'sequence': 1,
                'total_steps': tasks.length,
                'completed_steps': 1,
                'failed_steps': 0,
                'state': 'executing',
              },
            ],
        },
    ];
  }

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => sessions;

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    final rows = rawTasks;
    if (sessionId == null) return rows;
    return rows.where((t) => t['session_id'] == sessionId).toList();
  }

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async {
    stepRequests.add(id);
    final raw =
        (dataset['task_steps'] as Map)[id] as List? ?? const <dynamic>[];
    final out = <Map<String, dynamic>>[];
    for (var i = 0; i < raw.length; i++) {
      final step = Map<String, dynamic>.from(raw[i] as Map);
      out.add({
        'id': step['id'] ?? 'step-$i',
        'task_id': step['task_id'] ?? id,
        'description': step['description'] ?? step['name'] ?? '',
        'state': step['state'] ?? 'pending',
        'sequence': step['sequence'] ?? i,
        'agent_id': step['agent_id'] ?? 'qa-agent',
        'token_usage': step['token_usage'] ?? 0,
        'created_at': step['created_at'],
        'completed_at': step['completed_at'],
        'result': step['output'],
        // IC2/IC3/IC1 wire fields (tasks-visualization-fidelity): pass the
        // fixture's phase, conversation_id, started_at and tool-call ledger
        // through so the drawer renders the phase level + per-step timeline.
        if (step['phase'] != null) 'phase': step['phase'],
        if (step['conversation_id'] != null)
          'conversation_id': step['conversation_id'],
        if (step['started_at'] != null) 'started_at': step['started_at'],
        if (step['tool_calls'] is List) 'tool_calls': step['tool_calls'],
      });
    }
    return out;
  }

  /// Per-step tool-call ledger (IC1 route): serves the fixture step's
  /// tool_calls array; unknown steps surface the daemon's 404 as an error.
  @override
  Future<Map<String, dynamic>> getStepToolCalls(String stepId) async {
    stepToolCallRequests.add(stepId);
    final steps = dataset['task_steps'] as Map;
    for (final entry in steps.values) {
      if (entry is! List) continue;
      for (final raw in entry) {
        if (raw is! Map || raw['id'] != stepId) continue;
        return {
          'step_id': stepId,
          'conversation_id': raw['conversation_id'] ?? '',
          'calls': raw['tool_calls'] is List
              ? raw['tool_calls'] as List
              : const <dynamic>[],
          'source': 'step-conversation',
        };
      }
    }
    throw Exception('step not found: $stepId');
  }

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async {
    traceRequests.add(sessionId);
    if (failTrace) throw Exception('daemon down');
    final entries = traces[sessionId] ?? const <Map<String, dynamic>>[];
    return {'entries': entries, 'count': entries.length};
  }

  @override
  Future<Map<String, dynamic>> getDefaultModel() async =>
      Map<String, dynamic>.from(dataset['model_default'] as Map);

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    dynamic cancelToken,
  }) async {
    final changes = (dataset['pending_changes'] as Map)[sessionId];
    if (changes is List) {
      return changes.cast<Map<String, dynamic>>();
    }
    return const [];
  }

  @override
  Future<List<Map<String, dynamic>>> listProjects() async =>
      (dataset['projects'] as List).cast<Map<String, dynamic>>();

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    final plans = rawPlans;
    if (projectId == null) return plans;
    return plans.where((p) => p['project_id'] == projectId).toList();
  }

  @override
  Future<List<Map<String, dynamic>>> listPlansBySession(
    String sessionId,
  ) async => rawPlans.where((p) => p['source_session'] == sessionId).toList();

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async {
    messageRequests.add(id);
    final rows = messageRowsBySession[id] ?? const <Map<String, dynamic>>[];
    return (messages: rows, total: rows.length);
  }

  @override
  Future<List<Map<String, dynamic>>> getMessages(
    String id, {
    int offset = 0,
    int limit = 1000,
  }) async {
    messageRequests.add(id);
    return messageRowsBySession[id] ?? const <Map<String, dynamic>>[];
  }
}

/// Pump [router] with a provider container over [overrides] at [size].
Future<ProviderContainer> pumpRouter(
  WidgetTester tester, {
  required GoRouter router,
  required List<Override> overrides,
  Size size = const Size(1440, 900),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(overrides: overrides);
  addTearDown(container.dispose);
  addTearDown(router.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump();
  return container;
}

/// Offline overrides for hermetic shell tests.
List<Override> offlineOverrides() => [
  sdkClientProvider.overrideWithValue(OfflineSdkClient()),
  websocketProvider.overrideWithValue(OfflineWebSocket()),
];

/// One bare key press followed by a generous pump so a route switch mounts.
Future<void> pressKey(WidgetTester tester, LogicalKeyboardKey key) async {
  await tester.sendKeyEvent(key);
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 350));
}

/// Ctrl+[key] chord (press ctrl down, key down/up, ctrl up).
Future<void> pressCtrl(
  WidgetTester tester,
  LogicalKeyboardKey key, {
  String platform = 'linux',
}) async {
  await tester.sendKeyDownEvent(
    LogicalKeyboardKey.controlLeft,
    platform: platform,
  );
  await tester.sendKeyDownEvent(key, platform: platform);
  await tester.sendKeyUpEvent(key, platform: platform);
  await tester.sendKeyUpEvent(
    LogicalKeyboardKey.controlLeft,
    platform: platform,
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 350));
}

/// Read the selected flag of a rail entry's Semantics wrapper.
bool railEntrySelected(WidgetTester tester, String keyName) {
  final entry = find.byKey(ValueKey('rail-$keyName'));
  final semantics = tester.widget<Semantics>(
    find.descendant(of: entry, matching: find.byType(Semantics)).first,
  );
  return semantics.properties.selected ?? false;
}

/// Shared test harness for the settings modal flows: real router + StubDaemon.
typedef RealPump =
    Future<GoRouter> Function(
      WidgetTester tester,
      String location, {
      Size size,
    });
