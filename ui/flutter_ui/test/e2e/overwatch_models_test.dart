// Gate T-G2 / F2+F1 model pins (plans/20261218-overwatch-tab/master.md):
// the Dart models must parse the OW-C2 attention item and OW-C1
// project.missions JSON VERBATIM — snake_case wire keys exactly as pinned
// in the master doc's Interface Contracts. Copying the shapes below is the
// contract; any key rename in leaf 03's models breaks this gate.
//
// RED state (test-first gate): package:meept_ui/features/overwatch/
// overwatch_models.dart does not exist yet (leaf 03 decides api_models vs
// feature-local models and pins it; the gate pins the feature-local path
// from OW-C3's wording), so this file fails at COMPILE. The model class
// names below (AttentionItem, ProjectMissionsResult) are the pinned names
// leaf 03 must provide with fromJson(Map<String, dynamic>).
//
// Pure-data test: no pumping, no network — safe under the hermetic
// flutter_test_config.dart network guard.
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/overwatch/overwatch_models.dart';

/// OW-C2 item sample — keys verbatim from master.md OW-C2 block.
const owC2ItemJson = '''
{
  "id": "att:task_approval:t-101",
  "kind": "task_approval",
  "project_id": "p-7",
  "goal_id": "g1",
  "plan_id": "p1",
  "task_id": "t-101",
  "step_id": "s4",
  "question": "Approve t-101 step s4 plan revision?",
  "why": "auditor flagged s3; revision chain open",
  "options": [
    {"key": "A", "label": "approve revision"},
    {"key": "B", "label": "reject and replan"}
  ],
  "recommendation": {"key": "A", "rationale": "s4 strictly supersedes s3"},
  "evidence": [
    {"kind": "verdict", "ref": "mrv-88"},
    {"kind": "journal", "ref": "j-901"}
  ],
  "created_at": "2026-12-18T21:04:11Z",
  "age_secs": 412,
  "resolve": {"rpc": "task.approve", "params": {"task_id": "t-101", "step_id": "s4"}}
}
''';

/// OW-C2 item with the null-recommendation case (master: recommendation
/// "may be null").
const owC2ItemNoRecommendationJson = '''
{
  "id": "att:gate_approval:gate-3",
  "kind": "gate_approval",
  "project_id": "p-7",
  "goal_id": "g1",
  "plan_id": "",
  "task_id": "",
  "step_id": "",
  "question": "Gate 03 needs your sign-off.",
  "why": "approval-type gate parked",
  "options": [
    {"key": "A", "label": "approve gate"},
    {"key": "B", "label": "reject"}
  ],
  "recommendation": null,
  "evidence": [{"kind": "gate", "ref": "gate-3"}],
  "created_at": "2026-12-18T21:09:00Z",
  "age_secs": 60,
  "resolve": {"rpc": "agents.goals.approve_gate", "params": {"gate_id": "gate-3"}}
}
''';

/// OW-C1 project.missions result sample — keys verbatim from master.md
/// OW-C1 block, reusing the foundation C3 goal/plan/task block field names.
const owC1MissionsJson = '''
{
  "project": {"id": "p-7", "name": "atlas", "mode": "plan", "status": "active"},
  "missions": [
    {
      "goal": {
        "id": "g1",
        "employee_id": "e1",
        "state": "active",
        "objective": "ship atlas v1",
        "autonomy_tier": 3,
        "health": "ok",
        "max_rounds": 5,
        "rounds_started": 2
      },
      "plans": [
        {
          "id": "p1",
          "title": "atlas rollout",
          "state": "in_progress",
          "phases": [
            {"name": "01", "state": "completed", "depends_on": ["00"]}
          ]
        }
      ],
      "tasks": [
        {
          "id": "t1",
          "state": "executing",
          "assigned_agent": "coder",
          "goal_id": "g1",
          "progress": {"completed": 3, "total": 7},
          "steps": [
            {"id": "s1", "state": "approved", "depends_on": ["s0"], "revision_of": ""}
          ]
        }
      ],
      "rollup": {
        "cost_usd": 1.23,
        "tokens_sent": 45000,
        "tokens_recv": 9000,
        "calls": 42,
        "errors": 1
      },
      "asks": 2
    }
  ],
  "attention": []
}
''';

Map<String, dynamic> _decode(String src) =>
    jsonDecode(src) as Map<String, dynamic>;

void main() {
  group('OW-C2 attention item JSON pin', () {
    final item = _decode(owC2ItemJson);

    test('every OW-C2 key is present in the fixture (verbatim wire keys)', () {
      const requiredKeys = [
        'id',
        'kind',
        'project_id',
        'goal_id',
        'plan_id',
        'task_id',
        'step_id',
        'question',
        'why',
        'options',
        'recommendation',
        'evidence',
        'created_at',
        'age_secs',
        'resolve',
      ];
      expect(item.keys.toSet(), equals(requiredKeys.toSet()));
      // Nested key sets pinned too — models must carry these shapes.
      for (final opt in item['options'] as List) {
        expect((opt as Map).keys.toSet(), equals({'key', 'label'}));
      }
      expect(
        (item['recommendation'] as Map).keys.toSet(),
        equals({'key', 'rationale'}),
      );
      for (final ev in item['evidence'] as List) {
        expect((ev as Map).keys.toSet(), equals({'kind', 'ref'}));
      }
      // resolve{rpc,params} pin.
      final resolve = item['resolve'] as Map;
      expect(resolve.keys.toSet(), equals({'rpc', 'params'}));
      expect(resolve['rpc'], isA<String>());
      expect(resolve['params'], isA<Map<String, dynamic>>());
    });

    test('AttentionItem.fromJson parses the OW-C2 sample', () {
      final model = AttentionItem.fromJson(item);
      expect(model.id, 'att:task_approval:t-101');
      expect(model.kind, 'task_approval');
      expect(model.ageSecs, 412);
      expect(model.options.length, 2);
      expect(model.recommendation, isNotNull);
      expect(model.recommendation!.key, 'A');
      expect(model.resolve.rpc, 'task.approve');
      expect(model.resolve.params['task_id'], 't-101');
    });

    test('recommendation null case parses', () {
      final nullRec = _decode(owC2ItemNoRecommendationJson);
      expect(nullRec.containsKey('recommendation'), isTrue);
      expect(nullRec['recommendation'], isNull);
      final model = AttentionItem.fromJson(nullRec);
      expect(model.recommendation, isNull);
      expect(model.resolve.rpc, 'agents.goals.approve_gate');
    });
  });

  group('OW-C1 project.missions JSON pin', () {
    final result = _decode(owC1MissionsJson);

    test('top-level and per-mission keys are present (verbatim wire keys)', () {
      expect(result.keys.toSet(), equals({'project', 'missions', 'attention'}));
      expect(
        (result['project'] as Map).keys.toSet(),
        equals({'id', 'name', 'mode', 'status'}),
      );
      final mission = (result['missions'] as List).first as Map;
      expect(
        mission.keys.toSet(),
        equals({'goal', 'plans', 'tasks', 'rollup', 'asks'}),
      );
      // C3 block field names reused verbatim.
      expect(
        (mission['goal'] as Map).keys.toSet(),
        equals({
          'id',
          'employee_id',
          'state',
          'objective',
          'autonomy_tier',
          'health',
          'max_rounds',
          'rounds_started',
        }),
      );
      final plan = (mission['plans'] as List).first as Map;
      expect(plan.keys.toSet(), equals({'id', 'title', 'state', 'phases'}));
      final phase = (plan['phases'] as List).first as Map;
      expect(phase.keys.toSet(), equals({'name', 'state', 'depends_on'}));
      final task = (mission['tasks'] as List).first as Map;
      expect(
        task.keys.toSet(),
        equals({
          'id',
          'state',
          'assigned_agent',
          'goal_id',
          'progress',
          'steps',
        }),
      );
      final progress = task['progress'] as Map;
      expect(progress.keys.toSet(), equals({'completed', 'total'}));
      final step = (task['steps'] as List).first as Map;
      expect(
        step.keys.toSet(),
        equals({'id', 'state', 'depends_on', 'revision_of'}),
      );
      expect(
        (mission['rollup'] as Map).keys.toSet(),
        equals({'cost_usd', 'tokens_sent', 'tokens_recv', 'calls', 'errors'}),
      );
    });

    test('ProjectMissionsResult.fromJson parses the OW-C1 sample', () {
      final parsed = ProjectMissionsResult.fromJson(result);
      expect(parsed.project.id, 'p-7');
      expect(parsed.missions.length, 1);
      expect(parsed.missions.first.asks, 2);
      expect(parsed.missions.first.rollup.costUsd, closeTo(1.23, 1e-9));
      expect(parsed.missions.first.goal.id, 'g1');
      expect(parsed.attention, isEmpty);
    });
  });
}
