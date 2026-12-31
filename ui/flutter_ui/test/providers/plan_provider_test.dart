// B-02 / B-03 / B-15 + iter-2 R1-05 pins for the plans provider layer:
//  * PlanNotifier seeds itself on first construction when wired to the
//    websocket (previously nothing in lib/ called loadPlans);
//  * loadPlans asks for the daemon's 1000-row max, not the silent 50 default;
//  * activeDrawerPlan prefers the active session's bound plan over any live
//    plan from another project;
//  * R1-05: a failed auto-seed retries when the connection comes back.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/plan_provider.dart';
import 'package:meept_ui/providers/providers.dart'
    show connectionStateProvider, sdkClientProvider, websocketProvider;

import '../mocks/mock_websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

class _PlansStub extends HermeticSdkClient {
  _PlansStub(this.plans) : super(host: 'localhost', port: 65432);

  final List<Map<String, dynamic>> plans;
  final List<int> limits = [];

  /// Number of leading listPlans calls that throw (cold-start failure).
  int failuresRemaining = 0;

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    limits.add(limit);
    if (failuresRemaining > 0) {
      failuresRemaining--;
      throw Exception('daemon not reachable');
    }
    return plans;
  }
}

Map<String, dynamic> _plan(
  String id, {
  String state = 'executing',
  String? sourceSession,
  String projectId = 'proj-a',
  bool withPhase = true,
}) => {
  'id': id,
  'title': 'plan $id',
  'description': '',
  'project_id': projectId,
  'state': state,
  if (sourceSession != null) 'source_session': sourceSession,
  'created_at': DateTime.utc(2026, 12, 2).toIso8601String(),
  'updated_at': DateTime.utc(2026, 12, 18).toIso8601String(),
  'phases': withPhase
      ? [
          {
            'id': 'ph-1',
            'plan_id': id,
            'name': '01',
            'sequence': 1,
            'state': 'pending',
            'total_steps': 1,
            'completed_steps': 0,
            'failed_steps': 0,
          },
        ]
      : <dynamic>[],
};

void main() {
  test('B-02: PlanNotifier auto-seeds plans when websocket-wired', () async {
    final stub = _PlansStub([_plan('p1')]);
    final notifier = PlanNotifier(
      sdkClient: stub,
      webSocketService: MockWebSocketService(),
    );
    addTearDown(notifier.dispose);

    await pumpEventQueue();
    expect(notifier.state.plans.map((p) => p.id), ['p1']);
    expect(stub.limits, contains(1000), reason: 'B-03: raised limit');
  });

  test('B-03: loadPlans requests the daemon max limit', () async {
    final stub = _PlansStub([_plan('p1')]);
    final notifier = PlanNotifier(sdkClient: stub);
    addTearDown(notifier.dispose);

    await notifier.loadPlans();
    expect(stub.limits, [1000]);
  });

  test('B-15: session-bound plan beats a live plan from another project', () {
    final plans = [
      Plan.fromJson(_plan('live-other', projectId: 'proj-a')),
      Plan.fromJson(
        _plan(
          'session-plan',
          state: 'pending',
          sourceSession: 'sess-1',
          projectId: 'proj-b',
        ),
      ),
    ];
    expect(activeDrawerPlan(plans, 'sess-1')?.id, 'session-plan');
    // Without a session the live plan still wins.
    expect(activeDrawerPlan(plans, null)?.id, 'live-other');
  });

  test('R1-05: retrySeedIfNeeded reloads after a failed seed', () async {
    final stub = _PlansStub([_plan('p1')])..failuresRemaining = 1;
    final notifier = PlanNotifier(
      sdkClient: stub,
      webSocketService: MockWebSocketService(),
    );
    addTearDown(notifier.dispose);

    await pumpEventQueue();
    expect(notifier.state.plans, isEmpty);
    expect(notifier.state.error, isNotNull);

    // Reconnect: the seed is retried and the plans land.
    await notifier.retrySeedIfNeeded();
    expect(notifier.state.plans.map((p) => p.id), ['p1']);
    expect(notifier.state.error, isNull);

    // A healthy notifier is a no-op (no extra request).
    final callsBefore = stub.limits.length;
    await notifier.retrySeedIfNeeded();
    expect(stub.limits.length, callsBefore);
  });

  test(
    'R1-05: planProvider retries the seed when the connection returns',
    () async {
      final stub = _PlansStub([_plan('p1')])..failuresRemaining = 1;
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => stub),
          websocketProvider.overrideWith((_) => MockWebSocketService()),
        ],
      );
      addTearDown(container.dispose);

      // First construction seeds through the microtask and fails.
      container.read(planProvider);
      await pumpEventQueue();
      expect(container.read(planProvider).plans, isEmpty);
      expect(container.read(planProvider).error, isNotNull);

      // Connection comes back (the shell's reconnect refresh): the seed retries.
      container.read(connectionStateProvider.notifier).state = true;
      await pumpEventQueue();
      expect(container.read(planProvider).plans.map((p) => p.id), ['p1']);
      expect(container.read(planProvider).error, isNull);
    },
  );
}
