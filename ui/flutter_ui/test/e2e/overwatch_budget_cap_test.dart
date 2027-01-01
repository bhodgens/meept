// Issue #290 pin: the COST pane draws the spent/budget-cap line from the
// rollup's budget_cap_usd (absent key = exactly the pre-#290 rendering),
// and the budget_cap attention kind renders with its resolve wiring —
// option A rides the feed's goal.budget_continue envelope, the resolve
// action posts agents.goals.set_budget_cap with the raised cap, and
// option C seams goal.pause from the item's own goal_id.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/mission_panes.dart';
import 'package:meept_ui/features/overwatch/overwatch_models.dart';
import 'package:meept_ui/features/overwatch/overwatch_theme.dart';

ProjectMission _mission({MissionRollup? rollup}) => ProjectMission(
  goal: MissionGoal(
    id: 'g-290',
    employeeId: 'forge',
    state: 'active',
    objective: 'budget cap fixture',
    autonomyTier: 2,
    health: 'ok',
    maxRounds: 5,
    roundsStarted: 2,
    budgetCapUsd: rollup?.budgetCapUsd,
  ),
  plans: const [
    MissionPlan(id: 'p-1', title: 'plan one', state: 'active', phases: []),
  ],
  tasks: const [
    MissionTask(
      id: 't-a',
      state: 'executing',
      assignedAgent: 'forge',
      goalId: 'g-290',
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
  await tester.tap(find.byKey(const ValueKey('overwatch-pane-tab-cost')));
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('#290 rollup cap parsing', () {
    test('parses budget_cap_usd from the rollup and goal nodes', () {
      final rollup = MissionRollup.fromJson({
        'cost_usd': 12.5,
        'tokens_sent': 100,
        'tokens_recv': 50,
        'calls': 2,
        'errors': 0,
        'budget_cap_usd': 20.0,
      });
      expect(rollup.budgetCapUsd, closeTo(20.0, 1e-9));
      final goal = MissionGoal.fromJson({
        'id': 'g-290',
        'employee_id': 'forge',
        'state': 'active',
        'objective': 'x',
        'autonomy_tier': 2,
        'health': 'ok',
        'max_rounds': 5,
        'rounds_started': 2,
        'budget_cap_usd': 20.0,
      });
      expect(goal.budgetCapUsd, closeTo(20.0, 1e-9));
    });

    test('absent key parses null (never 0)', () {
      final rollup = MissionRollup.fromJson({
        'cost_usd': 12.5,
        'tokens_sent': 100,
        'tokens_recv': 50,
        'calls': 2,
        'errors': 0,
      });
      expect(rollup.budgetCapUsd, isNull);
      final goal = MissionGoal.fromJson({
        'id': 'g-290',
        'employee_id': 'forge',
        'state': 'active',
        'objective': 'x',
        'autonomy_tier': 2,
        'health': 'ok',
        'max_rounds': 5,
        'rounds_started': 2,
      });
      expect(goal.budgetCapUsd, isNull);
    });

    test('toJson mirrors the omitempty posture (null drops, set carries)', () {
      expect(
        const MissionRollup(
          costUsd: 1,
          tokensSent: 0,
          tokensRecv: 0,
          calls: 0,
          errors: 0,
        ).toJson().containsKey('budget_cap_usd'),
        isFalse,
      );
      expect(
        const MissionRollup(
          costUsd: 1,
          tokensSent: 0,
          tokensRecv: 0,
          calls: 0,
          errors: 0,
          budgetCapUsd: 8,
        ).toJson()['budget_cap_usd'],
        8,
      );
    });
  });

  group('#290 COST pane cap line', () {
    testWidgets('cap present: cap figure + spent-over-cap bar render', (
      tester,
    ) async {
      await _pump(
        tester,
        _mission(
          rollup: const MissionRollup(
            costUsd: 25.0,
            tokensSent: 100,
            tokensRecv: 50,
            calls: 2,
            errors: 0,
            budgetCapUsd: 20.0,
          ),
        ),
      );

      // Header cap figure, over-cap flavour text, error color.
      final capText = tester.widget<Text>(
        find.byKey(const ValueKey('overwatch-cost-cap')),
      );
      expect(capText.data, 'cap \$20.00 - spent over cap');
      expect(capText.style?.color, OverwatchColors.error);
      // The spent/cap bar renders with the human spent label.
      expect(
        find.byKey(const ValueKey('overwatch-cost-breakdown-budget cap')),
        findsOneWidget,
      );
      expect(find.text('spent \$25.00 of cap'), findsOneWidget);
      // Over-cap: the headline total turns error-red too.
      final total = tester.widget<Text>(
        find.byKey(const ValueKey('overwatch-cost-total')),
      );
      expect(total.style?.color, OverwatchColors.error);
    });

    testWidgets('cap present, under cap: muted cap line, no over-cap red', (
      tester,
    ) async {
      await _pump(
        tester,
        _mission(
          rollup: const MissionRollup(
            costUsd: 5.0,
            tokensSent: 100,
            tokensRecv: 50,
            calls: 2,
            errors: 0,
            budgetCapUsd: 20.0,
          ),
        ),
      );

      final capText = tester.widget<Text>(
        find.byKey(const ValueKey('overwatch-cost-cap')),
      );
      expect(capText.data, 'cap \$20.00');
      expect(capText.style?.color, OverwatchColors.textMuted);
      expect(
        find.byKey(const ValueKey('overwatch-cost-breakdown-budget cap')),
        findsOneWidget,
      );
      // Bar sized spent/cap (5/20): the info fill, not the error fill.
      expect(find.text('spent \$5.00 of cap'), findsOneWidget);
      final total = tester.widget<Text>(
        find.byKey(const ValueKey('overwatch-cost-total')),
      );
      expect(total.style?.color, OverwatchColors.textPrimary);
    });

    testWidgets('no cap: no cap line, no cap bar (today rendering)', (
      tester,
    ) async {
      await _pump(tester, _mission());

      expect(find.byKey(const ValueKey('overwatch-cost-cap')), findsNothing);
      expect(
        find.byKey(const ValueKey('overwatch-cost-breakdown-budget cap')),
        findsNothing,
      );
      expect(find.textContaining('spent \$'), findsNothing);
      // The mission-level summary still renders unchanged.
      expect(
        find.byKey(const ValueKey('overwatch-cost-total')),
        findsOneWidget,
      );
    });
  });

  group('#290 budget_cap attention kind', () {
    test('option C seams goal.pause from the item goal_id', () {
      final item = AttentionItem.fromJson({
        'id': 'att:budget_cap:g-290',
        'kind': 'budget_cap',
        'project_id': 'alpha',
        'goal_id': 'g-290',
        'plan_id': '',
        'task_id': '',
        'step_id': '',
        'question': 'goal over its budget cap?',
        'why': 'spend crossed the cap',
        'options': [
          {'key': 'C', 'label': 'stop the goal'},
        ],
        'evidence': [],
        'created_at': '2026-12-23T00:00:00Z',
        'age_secs': 10,
        'resolve': {
          'rpc': 'agents.goals.set_budget_cap',
          'params': {'id': 'g-290', 'budget_cap_usd': 40.0},
        },
      });
      final c = item.options.single;
      final via = resolveForOption(item, c);
      expect(via, isNotNull);
      expect(via!.rpc, 'goal.pause');
      expect(via.params, {'goal_id': 'g-290'});
    });

    test('non-budget_cap kinds never get the goal.pause seam', () {
      final item = AttentionItem.fromJson({
        'id': 'att:task_approval:t-1',
        'kind': 'task_approval',
        'project_id': 'alpha',
        'goal_id': 'g-290',
        'plan_id': '',
        'task_id': 't-1',
        'step_id': '',
        'question': 'approve?',
        'why': 'gate',
        'options': [
          {'key': 'C', 'label': 'stop the goal'},
        ],
        'evidence': [],
        'created_at': '2026-12-23T00:00:00Z',
        'age_secs': 10,
        'resolve': {
          'rpc': 'task.approve',
          'params': {'task_id': 't-1'},
        },
      });
      // Option C there matches neither the approve verb nor the
      // rec/recommendation fallback -> stays disabled (unchanged rule).
      expect(resolveForOption(item, item.options.single), isNull);
    });
  });
}
