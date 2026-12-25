/// Overwatch feature-local JSON models (leaf 03, plan 20261218-overwatch-tab).
///
/// FROZEN CONTRACT for leaves 04/05/06: the class names and wire keys below
/// parse OW-C1 (`GET /api/v1/projects/{id}/missions`) and OW-C2
/// (`GET /api/v1/attention`) verbatim from
/// plans/20261218-overwatch-tab/master.md. Gate pin: test/e2e/
/// overwatch_models_test.dart asserts every key set; any rename there breaks
/// the gate. Needed model changes must be escalated to the orchestrator,
/// not silently edited by downstream leaves.
library;

// ===== OW-C2: attention item =====

/// OW-C2 kind tag for staged file changes (issue #287): the pending-changes
/// registry bridged into the feed, session-scoped at the source and
/// project-attributed through the session binding.
const String attentionKindChanges = 'changes';

/// OW-C2 kind tag for the per-goal budget-cap trip (issue #290): a goal
/// whose recorded spend crossed its persisted budget_cap_usd. The item
/// resolves through agents.goals.set_budget_cap (raise/re-arm); option C
/// (stop the goal) rides the client-seamed goal.pause envelope below.
const String attentionKindBudgetCap = 'budget_cap';

/// One option in an attention card's A/B choice (`options[]`).
/// `resolve` is the leaf-07 option-level wiring: when the option names an
/// action with a real backend rpc (today task_approval's reject ->
/// task.reject), the feed carries THAT option's resolve envelope and the
/// pane dispatches it; null means the option has no server action (stays
/// disabled with the documented tooltip). Older payloads without the key
/// parse as null (backward shape tolerance — the item-level resolve stays).
/// `rationale` is the #288 pro/con fold-in (additive key, optional): the
/// server's one-line why for this option; '' on older payloads (backward
/// shape tolerance — the row then renders label-only, never an invented
/// line).
class AttentionOption {
  final String key;
  final String label;
  final AttentionResolve? resolve;
  final String rationale;

  const AttentionOption({
    required this.key,
    required this.label,
    this.resolve,
    this.rationale = '',
  });

  factory AttentionOption.fromJson(Map<String, dynamic> json) {
    final resolveRaw = json['resolve'];
    return AttentionOption(
      key: json['key'] as String? ?? '',
      label: json['label'] as String? ?? '',
      resolve: resolveRaw is Map<String, dynamic>
          ? AttentionResolve.fromJson(resolveRaw)
          : null,
      rationale: json['rationale'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'key': key,
    'label': label,
    if (rationale.isNotEmpty) 'rationale': rationale,
    if (resolve != null) 'resolve': resolve!.toJson(),
  };
}

/// The recommendation attached to an attention item; may be absent/null
/// (master OW-C2: "may be null").
class AttentionRecommendation {
  final String key;
  final String rationale;

  const AttentionRecommendation({required this.key, required this.rationale});

  factory AttentionRecommendation.fromJson(Map<String, dynamic> json) {
    return AttentionRecommendation(
      key: json['key'] as String? ?? '',
      rationale: json['rationale'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {'key': key, 'rationale': rationale};
}

/// One evidence pointer (`evidence[]`): kind is gate|bench|journal|verdict.
class AttentionEvidence {
  final String kind;
  final String ref;

  const AttentionEvidence({required this.kind, required this.ref});

  factory AttentionEvidence.fromJson(Map<String, dynamic> json) {
    return AttentionEvidence(
      kind: json['kind'] as String? ?? '',
      ref: json['ref'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {'kind': kind, 'ref': ref};
}

/// `resolve{rpc,params}` — the RPC call the resolve action dispatches
/// through the bus/call proxy (task.approve, agents.goals.approve_gate, ...).
class AttentionResolve {
  final String rpc;
  final Map<String, dynamic> params;

  const AttentionResolve({required this.rpc, required this.params});

  factory AttentionResolve.fromJson(Map<String, dynamic> json) {
    final params = json['params'];
    return AttentionResolve(
      rpc: json['rpc'] as String? ?? '',
      params: params is Map<String, dynamic>
          ? params
          : const <String, dynamic>{},
    );
  }

  Map<String, dynamic> toJson() => {'rpc': rpc, 'params': params};
}

/// OW-C2 attention item — a question the operator must answer.
class AttentionItem {
  final String id;
  final String kind; // gate_approval|task_approval|budget|reopen|blocked
  final String projectId;
  final String goalId;
  final String planId;
  final String taskId;
  final String stepId;
  final String question;
  final String why;
  final List<AttentionOption> options;
  final AttentionRecommendation? recommendation;
  final List<AttentionEvidence> evidence;
  final String createdAt;
  final int ageSecs;
  final AttentionResolve resolve;

  const AttentionItem({
    required this.id,
    required this.kind,
    required this.projectId,
    required this.goalId,
    required this.planId,
    required this.taskId,
    required this.stepId,
    required this.question,
    required this.why,
    required this.options,
    required this.recommendation,
    required this.evidence,
    required this.createdAt,
    required this.ageSecs,
    required this.resolve,
  });

  factory AttentionItem.fromJson(Map<String, dynamic> json) {
    final optionsRaw = json['options'];
    final recRaw = json['recommendation'];
    final evidenceRaw = json['evidence'];
    final resolveRaw = json['resolve'];
    return AttentionItem(
      id: json['id'] as String? ?? '',
      kind: json['kind'] as String? ?? '',
      projectId: json['project_id'] as String? ?? '',
      goalId: json['goal_id'] as String? ?? '',
      planId: json['plan_id'] as String? ?? '',
      taskId: json['task_id'] as String? ?? '',
      stepId: json['step_id'] as String? ?? '',
      question: json['question'] as String? ?? '',
      why: json['why'] as String? ?? '',
      options: optionsRaw is List
          ? optionsRaw
                .map((e) => AttentionOption.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
      recommendation: recRaw is Map<String, dynamic>
          ? AttentionRecommendation.fromJson(recRaw)
          : null,
      evidence: evidenceRaw is List
          ? evidenceRaw
                .map(
                  (e) => AttentionEvidence.fromJson(e as Map<String, dynamic>),
                )
                .toList(growable: false)
          : const [],
      createdAt: json['created_at'] as String? ?? '',
      ageSecs: (json['age_secs'] as num?)?.toInt() ?? 0,
      resolve: resolveRaw is Map<String, dynamic>
          ? AttentionResolve.fromJson(resolveRaw)
          : const AttentionResolve(rpc: '', params: {}),
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'kind': kind,
    'project_id': projectId,
    'goal_id': goalId,
    'plan_id': planId,
    'task_id': taskId,
    'step_id': stepId,
    'question': question,
    'why': why,
    'options': options.map((e) => e.toJson()).toList(),
    'recommendation': recommendation?.toJson(),
    'evidence': evidence.map((e) => e.toJson()).toList(),
    'created_at': createdAt,
    'age_secs': ageSecs,
    'resolve': resolve.toJson(),
  };
}

/// The resolve envelope an option dispatches, or null when the option names
/// no server action (the caller renders it disabled with a tooltip — the
/// leaf-07 disabled-option rule).
///
/// Option-level `options[].resolve` wins: the feed names the rpc THAT option
/// runs (task_approval's reject -> `task.reject`, the `changes` kind's
/// reject -> `changes.reject`). Otherwise the frozen leaf-06 item-level rule
/// decides: the item's `resolve.rpc` verb matched against the option label
/// selects the live button, unknown verbs fall back to the recommendation
/// key, then option 'A' — never a call the item itself did not name.
///
/// One rule, two callers: the overwatch attention pane and the drawer's
/// change cards (which project feed `changes` items) both read it here, so a
/// paired option cannot be live on one surface and dead on the other.
AttentionResolve? resolveForOption(AttentionItem item, AttentionOption opt) {
  final own = opt.resolve;
  if (own != null && own.rpc.isNotEmpty) return own;
  // Issue #290: budget_cap option C ("stop the goal") names goal.pause but
  // the feed deliberately carries no envelope for it (server-side
  // restraint: pause is an existing global RPC, not a per-item one). The
  // client seam supplies it from the item's own goal_id — the same
  // posture as the drawer's change-card seams, never an invented call
  // for any other kind.
  if (item.kind == attentionKindBudgetCap &&
      opt.key == 'C' &&
      item.goalId.isNotEmpty) {
    return AttentionResolve(
      rpc: 'goal.pause',
      params: {'goal_id': item.goalId},
    );
  }
  if (!isLiveOption(item, opt)) return null;
  return item.resolve.rpc.isEmpty ? null : item.resolve;
}

/// The frozen leaf-06 live-option rule: item-level `resolve.rpc` verb matched
/// against the option label selects the live button; unknown rpc verbs fall
/// back to the recommendation key, then option 'A'.
bool isLiveOption(AttentionItem item, AttentionOption opt) {
  final rpc = item.resolve.rpc.toLowerCase();
  if (rpc.isEmpty) return false;
  final verb = rpc.split('.').last;
  final label = opt.label.toLowerCase();
  if (verb.contains('cancel') || verb.contains('stop')) {
    return label.contains('cancel') || label.contains('stop');
  }
  if (verb.contains('reject')) return label.contains('reject');
  if (verb.contains('approve')) return label.contains('approve');
  if (verb.contains('reopen')) return label.contains('reopen');
  final rec = item.recommendation?.key ?? '';
  if (rec.isNotEmpty) return opt.key == rec;
  return opt.key == 'A';
}

// ===== OW-C1: project.missions =====

/// The `project` block of an OW-C1 result (project.Project verbatim:
/// {id,name,mode,status}). Named OverwatchProject to avoid colliding with
/// the shared api_models Project on import sites.
class OverwatchProject {
  final String id;
  final String name;
  final String mode;
  final String status;

  const OverwatchProject({
    required this.id,
    required this.name,
    required this.mode,
    required this.status,
  });

  factory OverwatchProject.fromJson(Map<String, dynamic> json) {
    return OverwatchProject(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? json['id'] as String? ?? '',
      mode: json['mode'] as String? ?? '',
      status: json['status'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'name': name,
    'mode': mode,
    'status': status,
  };
}

/// Goal block (foundation C3 field names verbatim).
class MissionGoal {
  final String id;
  final String employeeId;
  final String state;
  final String objective;
  final int autonomyTier;
  final String health;
  final int maxRounds;
  final int roundsStarted;

  /// Issue #290: the goal's per-goal USD budget cap (additive, omitempty
  /// on the wire). Null == no cap set / older daemon — never 0.
  final double? budgetCapUsd;

  const MissionGoal({
    required this.id,
    required this.employeeId,
    required this.state,
    required this.objective,
    required this.autonomyTier,
    required this.health,
    required this.maxRounds,
    required this.roundsStarted,
    this.budgetCapUsd,
  });

  factory MissionGoal.fromJson(Map<String, dynamic> json) {
    return MissionGoal(
      id: json['id'] as String? ?? '',
      employeeId: json['employee_id'] as String? ?? '',
      state: json['state'] as String? ?? '',
      objective: json['objective'] as String? ?? '',
      autonomyTier: (json['autonomy_tier'] as num?)?.toInt() ?? 0,
      health: json['health'] as String? ?? '',
      maxRounds: (json['max_rounds'] as num?)?.toInt() ?? 0,
      roundsStarted: (json['rounds_started'] as num?)?.toInt() ?? 0,
      budgetCapUsd: (json['budget_cap_usd'] as num?)?.toDouble(),
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'employee_id': employeeId,
    'state': state,
    'objective': objective,
    'autonomy_tier': autonomyTier,
    'health': health,
    'max_rounds': maxRounds,
    'rounds_started': roundsStarted,
    if (budgetCapUsd != null) 'budget_cap_usd': budgetCapUsd,
  };
}

/// Plan phase block (`plans[].phases[]`).
class MissionPhase {
  final String name;
  final String state;
  final List<String> dependsOn;

  const MissionPhase({
    required this.name,
    required this.state,
    required this.dependsOn,
  });

  factory MissionPhase.fromJson(Map<String, dynamic> json) {
    return MissionPhase(
      name: json['name'] as String? ?? '',
      state: json['state'] as String? ?? '',
      dependsOn: _stringList(json['depends_on']),
    );
  }

  Map<String, dynamic> toJson() => {
    'name': name,
    'state': state,
    'depends_on': dependsOn,
  };
}

/// Plan block (`missions[].plans[]`).
class MissionPlan {
  final String id;
  final String title;
  final String state;
  final List<MissionPhase> phases;

  const MissionPlan({
    required this.id,
    required this.title,
    required this.state,
    required this.phases,
  });

  factory MissionPlan.fromJson(Map<String, dynamic> json) {
    final phasesRaw = json['phases'];
    return MissionPlan(
      id: json['id'] as String? ?? '',
      title: json['title'] as String? ?? '',
      state: json['state'] as String? ?? '',
      phases: phasesRaw is List
          ? phasesRaw
                .map((e) => MissionPhase.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'title': title,
    'state': state,
    'phases': phases.map((e) => e.toJson()).toList(),
  };
}

/// Task progress counter (`tasks[].progress`).
class TaskProgress {
  final int completed;
  final int total;

  const TaskProgress({required this.completed, required this.total});

  factory TaskProgress.fromJson(Map<String, dynamic> json) {
    return TaskProgress(
      completed: (json['completed'] as num?)?.toInt() ?? 0,
      total: (json['total'] as num?)?.toInt() ?? 0,
    );
  }

  Map<String, dynamic> toJson() => {'completed': completed, 'total': total};
}

/// Step block (`tasks[].steps[]`).
class MissionStep {
  final String id;
  final String state;
  final List<String> dependsOn;
  final String revisionOf;

  const MissionStep({
    required this.id,
    required this.state,
    required this.dependsOn,
    required this.revisionOf,
  });

  factory MissionStep.fromJson(Map<String, dynamic> json) {
    return MissionStep(
      id: json['id'] as String? ?? '',
      state: json['state'] as String? ?? '',
      dependsOn: _stringList(json['depends_on']),
      revisionOf: json['revision_of'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'state': state,
    'depends_on': dependsOn,
    'revision_of': revisionOf,
  };
}

/// Task block with steps (foundation C3 task block verbatim).
class MissionTask {
  final String id;
  final String state;
  final String assignedAgent;
  final String goalId;
  final TaskProgress progress;
  final List<MissionStep> steps;

  const MissionTask({
    required this.id,
    required this.state,
    required this.assignedAgent,
    required this.goalId,
    required this.progress,
    required this.steps,
  });

  factory MissionTask.fromJson(Map<String, dynamic> json) {
    final progressRaw = json['progress'];
    final stepsRaw = json['steps'];
    return MissionTask(
      id: json['id'] as String? ?? '',
      state: json['state'] as String? ?? '',
      assignedAgent: json['assigned_agent'] as String? ?? '',
      goalId: json['goal_id'] as String? ?? '',
      progress: progressRaw is Map<String, dynamic>
          ? TaskProgress.fromJson(progressRaw)
          : const TaskProgress(completed: 0, total: 0),
      steps: stepsRaw is List
          ? stepsRaw
                .map((e) => MissionStep.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
    );
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'state': state,
    'assigned_agent': assignedAgent,
    'goal_id': goalId,
    'progress': progress.toJson(),
    'steps': steps.map((e) => e.toJson()).toList(),
  };
}

/// Cost rollup (`missions[].rollup`).
class MissionRollup {
  final double costUsd;
  final int tokensSent;
  final int tokensRecv;
  final int calls;
  final int errors;

  /// Issue #291 breakdown maps (additive keys, optional): per-task and
  /// per-plan USD costs over the goal's llm_calls. Empty on older
  /// daemons / goals without attributed rows — the bar list then renders
  /// mission-level only, never invented rows.
  final Map<String, double> perTask;
  final Map<String, double> perPlan;

  /// Issue #290: the goal's per-goal USD budget cap. Null-safe additive
  /// key — omitempty on the wire means ABSENT == no cap set, so null is
  /// distinct from 0 and the COST pane renders no cap line at all
  /// (never "cap \$0.00") for older payloads.
  final double? budgetCapUsd;

  const MissionRollup({
    required this.costUsd,
    required this.tokensSent,
    required this.tokensRecv,
    required this.calls,
    required this.errors,
    this.perTask = const {},
    this.perPlan = const {},
    this.budgetCapUsd,
  });

  factory MissionRollup.fromJson(Map<String, dynamic> json) {
    Map<String, double> costMapOf(Object? raw) {
      if (raw is! Map) return const {};
      return {
        for (final e in raw.entries)
          if (e.value is num) e.key.toString(): (e.value as num).toDouble(),
      };
    }

    return MissionRollup(
      costUsd: (json['cost_usd'] as num?)?.toDouble() ?? 0,
      tokensSent: (json['tokens_sent'] as num?)?.toInt() ?? 0,
      tokensRecv: (json['tokens_recv'] as num?)?.toInt() ?? 0,
      calls: (json['calls'] as num?)?.toInt() ?? 0,
      errors: (json['errors'] as num?)?.toInt() ?? 0,
      perTask: costMapOf(json['per_task']),
      perPlan: costMapOf(json['per_plan']),
      // omitempty: absent key (or a non-num) parses null, never 0.
      budgetCapUsd: (json['budget_cap_usd'] as num?)?.toDouble(),
    );
  }

  Map<String, dynamic> toJson() => {
    'cost_usd': costUsd,
    'tokens_sent': tokensSent,
    'tokens_recv': tokensRecv,
    'calls': calls,
    'errors': errors,
    if (perTask.isNotEmpty) 'per_task': perTask,
    if (perPlan.isNotEmpty) 'per_plan': perPlan,
    // Mirror the wire's omitempty posture: null drops, a set cap carries.
    if (budgetCapUsd != null) 'budget_cap_usd': budgetCapUsd,
  };
}

/// One model-review verdict (`missions[].verdicts[]`) — the C3
/// GoalGraphVerdict block reused verbatim (leaf 07 gap-1 fold-in: master.md
/// Leaf 05 addendum). `subjectId` is the graded step id; `verdict` carries
/// the frozen category vocabulary ("pass" plus the defect categories).
class MissionVerdict {
  final String subjectId;
  final String verdict;
  final String judgeModelId;
  final String createdAt;

  const MissionVerdict({
    required this.subjectId,
    required this.verdict,
    required this.judgeModelId,
    required this.createdAt,
  });

  factory MissionVerdict.fromJson(Map<String, dynamic> json) {
    return MissionVerdict(
      subjectId: json['subject_id'] as String? ?? '',
      verdict: json['verdict'] as String? ?? '',
      judgeModelId: json['judge_model_id'] as String? ?? '',
      createdAt: json['created_at'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'subject_id': subjectId,
    'verdict': verdict,
    'judge_model_id': judgeModelId,
    'created_at': createdAt,
  };
}

/// One mission: goal + its plans + its tasks + rollup + open asks count
/// + (leaf 07) its model-review verdicts.
///
/// `projectId`/`projectName` are the per-mission attribution keys the
/// all-scope batched payload (`GET /api/v1/missions`, project_id "")
/// carries on EVERY mission (additive keys; the scoped
/// /api/v1/projects/{id}/missions form predates them and simply parses
/// ''). The batched poll groups on projectId — empty means the frozen
/// "Unassigned" bucket (projectName reads "Unassigned" there).
class ProjectMission {
  final MissionGoal goal;
  final List<MissionPlan> plans;
  final List<MissionTask> tasks;
  final MissionRollup rollup;
  final int asks;
  final List<MissionVerdict> verdicts;
  final String projectId;
  final String projectName;

  const ProjectMission({
    required this.goal,
    required this.plans,
    required this.tasks,
    required this.rollup,
    required this.asks,
    this.verdicts = const [],
    this.projectId = '',
    this.projectName = '',
  });

  factory ProjectMission.fromJson(Map<String, dynamic> json) {
    final goalRaw = json['goal'];
    final plansRaw = json['plans'];
    final tasksRaw = json['tasks'];
    final rollupRaw = json['rollup'];
    return ProjectMission(
      goal: goalRaw is Map<String, dynamic>
          ? MissionGoal.fromJson(goalRaw)
          : const MissionGoal(
              id: '',
              employeeId: '',
              state: '',
              objective: '',
              autonomyTier: 0,
              health: '',
              maxRounds: 0,
              roundsStarted: 0,
            ),
      plans: plansRaw is List
          ? plansRaw
                .map((e) => MissionPlan.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
      tasks: tasksRaw is List
          ? tasksRaw
                .map((e) => MissionTask.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
      rollup: rollupRaw is Map<String, dynamic>
          ? MissionRollup.fromJson(rollupRaw)
          : const MissionRollup(
              costUsd: 0,
              tokensSent: 0,
              tokensRecv: 0,
              calls: 0,
              errors: 0,
            ),
      asks: (json['asks'] as num?)?.toInt() ?? 0,
      // Leaf 07 gap-1 fold-in: additive key — payloads from a daemon
      // predating it simply yield an empty list (VERDICTS tab then falls
      // back to its state-derived rows).
      verdicts: json['verdicts'] is List
          ? (json['verdicts'] as List)
                .map((e) => MissionVerdict.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
      // Batched (all-scope) payloads attribute each mission; the scoped
      // per-project form omits both keys -> '' (the caller knows the
      // project there).
      projectId: json['project_id'] as String? ?? '',
      projectName: json['project_name'] as String? ?? '',
    );
  }

  Map<String, dynamic> toJson() => {
    'goal': goal.toJson(),
    'plans': plans.map((e) => e.toJson()).toList(),
    'tasks': tasks.map((e) => e.toJson()).toList(),
    'rollup': rollup.toJson(),
    'asks': asks,
    'verdicts': verdicts.map((e) => e.toJson()).toList(),
    'project_id': projectId,
    'project_name': projectName,
  };
}

/// Full OW-C1 result for `GET /api/v1/projects/{id}/missions`.
class ProjectMissionsResult {
  final OverwatchProject project;
  final List<ProjectMission> missions;
  final List<AttentionItem> attention;

  const ProjectMissionsResult({
    required this.project,
    required this.missions,
    required this.attention,
  });

  factory ProjectMissionsResult.fromJson(Map<String, dynamic> json) {
    final projectRaw = json['project'];
    final missionsRaw = json['missions'];
    final attentionRaw = json['attention'];
    return ProjectMissionsResult(
      project: projectRaw is Map<String, dynamic>
          ? OverwatchProject.fromJson(projectRaw)
          : const OverwatchProject(id: '', name: '', mode: '', status: ''),
      missions: missionsRaw is List
          ? missionsRaw
                .map((e) => ProjectMission.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
      attention: attentionRaw is List
          ? attentionRaw
                .map((e) => AttentionItem.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const [],
    );
  }

  Map<String, dynamic> toJson() => {
    'project': project.toJson(),
    'missions': missions.map((e) => e.toJson()).toList(),
    'attention': attention.map((e) => e.toJson()).toList(),
  };
}

List<String> _stringList(Object? raw) {
  if (raw is! List) return const [];
  return raw.map((e) => e.toString()).toList(growable: false);
}
