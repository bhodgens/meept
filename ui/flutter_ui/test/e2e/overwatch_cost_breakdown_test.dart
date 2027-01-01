// Issue #291 pin: the COST tab renders per-task / per-plan USD bars
// under the mission summary when the payload carries the additive
// per_task/per_plan rollup maps, and stays mission-level-only when it
// does not (older daemons / unattributed goals).
//
// Pure widget test over MissionPanes with an explicit mission fixture —
// no network, no provider polling needed (the widget takes [mission]).
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/mission_panes.dart';
import 'package:meept_ui/features/overwatch/overwatch_models.dart';

ProjectMission _mission({MissionRollup? rollup}) => ProjectMission(
  goal: const MissionGoal(
    id: 'g-291',
    employeeId: 'forge',
    state: 'active',
    objective: 'cost breakdown fixture',
    autonomyTier: 2,
    health: 'ok',
    maxRounds: 5,
    roundsStarted: 2,
  ),
  plans: const [
    MissionPlan(id: 'p-1', title: 'plan one', state: 'active', phases: []),
  ],
  tasks: const [
    MissionTask(
      id: 't-a',
      state: 'executing',
      assignedAgent: 'forge',
      goalId: 'g-291',
      progress: TaskProgress(completed: 0, total: 0),
      steps: [],
    ),
    MissionTask(
      id: 't-b',
      state: 'executing',
      assignedAgent: 'forge',
      goalId: 'g-291',
      progress: TaskProgress(completed: 0, total: 0),
      steps: [],
    ),
  ],
  rollup:
      rollup ??
      const MissionRollup(
        costUsd: 2.0,
        tokensSent: 100,
        tokensRecv: 50,
        calls: 2,
        errors: 0,
      ),
  asks: 0,
);

Future<void> _pump(WidgetTester tester, ProjectMission mission) async {
  tester.view.physicalSize = const Size(1200, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(width: 720, child: MissionPanes(mission: mission)),
        ),
      ),
    ),
  );
  await tester.pump();
}

void main() {
  testWidgets('breakdown maps parse from the additive rollup keys', (
    tester,
  ) async {
    final rollup = MissionRollup.fromJson({
      'cost_usd': 2.0,
      'tokens_sent': 100,
      'tokens_recv': 50,
      'calls': 2,
      'errors': 0,
      'per_task': {'t-a': 1.25, 't-b': 0.75},
      'per_plan': {'p-1': 2.0},
    });
    expect(rollup.perTask['t-a'], closeTo(1.25, 1e-9));
    expect(rollup.perTask['t-b'], closeTo(0.75, 1e-9));
    expect(rollup.perPlan['p-1'], closeTo(2.0, 1e-9));
  });

  testWidgets('older payloads without the maps parse empty', (tester) async {
    final rollup = MissionRollup.fromJson({
      'cost_usd': 2.0,
      'tokens_sent': 100,
      'tokens_recv': 50,
      'calls': 2,
      'errors': 0,
    });
    expect(rollup.perTask, isEmpty);
    expect(rollup.perPlan, isEmpty);
  });

  group('COST tab breakdown bars', () {
    testWidgets('per-task and per-plan sections render a bar per key', (
      tester,
    ) async {
      await _pump(
        tester,
        _mission(
          rollup: const MissionRollup(
            costUsd: 2.0,
            tokensSent: 100,
            tokensRecv: 50,
            calls: 2,
            errors: 0,
            perTask: {'t-a': 1.25, 't-b': 0.75},
            perPlan: {'p-1': 2.0},
          ),
        ),
      );
      // Open the COST tab.
      await tester.tap(find.byKey(const ValueKey('overwatch-pane-tab-cost')));
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-cost-breakdown-per task')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-cost-bar-t-a')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-cost-bar-t-b')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('overwatch-cost-bar-p-1')),
        findsOneWidget,
      );
      // Exact USD values render on the bars. $2.00 appears on the
      // summary total AND the per-plan bar (p-1 owns the full spend in
      // this fixture), so it matches >= 2 sites; the per-task bars match
      // exactly one each.
      expect(find.text('\$1.25'), findsOneWidget);
      expect(find.text('\$0.75'), findsOneWidget);
      expect(find.text('\$2.00'), findsAtLeastNWidgets(2));
    });

    testWidgets('no maps -> mission-level pane only (no breakdown)', (
      tester,
    ) async {
      await _pump(tester, _mission());
      await tester.tap(find.byKey(const ValueKey('overwatch-pane-tab-cost')));
      await tester.pump();

      expect(
        find.byKey(const ValueKey('overwatch-cost-breakdown-per task')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('overwatch-cost-breakdown-per plan')),
        findsNothing,
      );
      // The mission-level summary still renders.
      expect(
        find.byKey(const ValueKey('overwatch-cost-total')),
        findsOneWidget,
      );
    });
  });
}
