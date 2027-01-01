// Shared support for the non-chat GUI feature-surface QA/UAT sweep.
//
// The single source of mock data is tool/mock_daemon/mock_dataset.json (the
// reusable QA dataset). The fake SDK client below serves dataset-derived
// fixtures through the SAME SdkApiClient methods the panels call, shaped
// like the daemon's wire contracts (the dataset is a bit terser than the
// Go structs; every normalization is marked with a DATASET GAP comment and
// reported in .scratch/qa-ui-feature-surfaces-2026-12-27.md).
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../mocks/mock_websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

/// Loads tool/mock_daemon/mock_dataset.json relative to the package root.
Map<String, dynamic> loadMockDataset() {
  var dir = Directory.current;
  for (var i = 0; i < 6; i++) {
    final candidate = File(
      '${dir.path}${Platform.pathSeparator}tool${Platform.pathSeparator}'
      'mock_daemon${Platform.pathSeparator}mock_dataset.json',
    );
    if (candidate.existsSync()) {
      return jsonDecode(candidate.readAsStringSync()) as Map<String, dynamic>;
    }
    dir = dir.parent;
  }
  throw StateError('tool/mock_daemon/mock_dataset.json not found');
}

/// Mutable dataset-backed SdkApiClient double.
///
/// Every override serves the dataset in the daemon's wire shape (so the
/// production widgets/providers parse it) unless marked DATASET GAP.
class SurfaceSdkClient extends HermeticSdkClient {
  SurfaceSdkClient(this.ds, {this.fail = false})
    : super(host: '127.0.0.1', port: 18081);

  final Map<String, dynamic> ds;

  /// When true every fetch/mutation throws an SdkApiException (daemon-down).
  bool fail;

  final List<String> calls = <String>[];
  final List<Map<String, dynamic>> updatedTasks = [];
  final List<String> cancelledTasks = [];
  final List<String> approvedTasks = [];
  final List<String> rejectedTasks = [];
  final List<String> pausedAgents = [];
  final List<String> resumedAgents = [];
  final List<String> approvedPlans = [];
  final List<String> rejectedPlans = [];
  final List<String> acceptedChanges = [];
  final List<String> rejectedChanges = [];
  final List<String> revertedJournal = [];
  final List<String> appliedProposals = [];
  final List<String> skippedProposals = [];
  final List<String> checkedOutBranches = [];
  final List<Map<String, dynamic>> createdEvents = [];
  final List<Map<String, dynamic>> createdTasks = [];
  final List<Map<String, dynamic>> executedSkills = [];
  final List<String> putPrompts = [];
  final List<String> deletedPrompts = [];
  final List<String> validatedPrompts = [];
  final List<String> runJobs = [];
  final List<String> pausedJobs = [];
  final List<String> resumedJobs = [];
  final List<String> deletedJobs = [];
  final List<String> memoryQueries = [];
  final List<String> promotedClaims = [];
  final List<String> rejectedClaims = [];
  final List<String> searchedQueries = [];

  /// Ids removed by a mutation so a refetch after the action reflects it.
  final Set<String> removedProposals = <String>{};
  final Set<String> removedPendingChanges = <String>{};
  final Set<String> removedJobs = <String>{};

  void _hit(String name) {
    calls.add(name);
    if (fail) {
      throw SdkApiException(message: 'connection refused', statusCode: 0);
    }
  }

  List<Map<String, dynamic>> _list(Object? raw) => ((raw as List?) ?? const [])
      .whereType<Map>()
      .map((e) => Map<String, dynamic>.from(e))
      .toList(growable: false);

  List<Map<String, dynamic>> get tasks => _list(ds['tasks']);
  List<Map<String, dynamic>> get projects => _list(ds['projects']);
  List<Map<String, dynamic>> get agentsRoster =>
      _list((ds['agents_roster'] as Map?)?['agents']);
  List<Map<String, dynamic>> get employees => _list(ds['employees']);
  List<Map<String, dynamic>> get schedulerJobs => _list(ds['scheduler_jobs']);

  // ---------------- tasks ----------------

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    _hit('listTasks');
    final all = [...tasks, ...createdTasks];
    if (sessionId == null) return all;
    return all.where((t) => t['session_id'] == sessionId).toList();
  }

  /// Real daemon GET /tasks/{id} returns the Task document with NO steps
  /// field (internal/task/task.go has no Steps json key); steps live on
  /// GET /tasks/{id}/steps.
  @override
  Future<Map<String, dynamic>> getTask(String id) async {
    _hit('getTask');
    final all = [...tasks, ...createdTasks];
    return Map<String, dynamic>.from(
      all.firstWhere((t) => t['id'] == id, orElse: () => tasks.first),
    );
  }

  /// Wire TaskStep rows use description/result. DATASET GAP: the dataset's
  /// task_steps entries use name/output instead.
  @override
  /// Per-step ledger (IC1 route). The old harness let this fall through to a
  /// real HTTP call, which the section rendered as the honest
  /// 'tool calls unavailable' branch; serve the dataset's `tool_calls`
  /// instead so the timeline path is exercised.
  @override
  Future<Map<String, dynamic>> getStepToolCalls(String stepId) async {
    _hit('getStepToolCalls');
    for (final entry in (ds['task_steps'] as Map? ?? {}).entries) {
      for (final s in _list(entry.value)) {
        if (s['id'] == stepId) {
          return {
            'step_id': stepId,
            'conversation_id': s['conversation_id'] ?? '',
            'calls': _list(s['tool_calls']),
            'source': 'step-conversation',
          };
        }
      }
    }
    return {
      'step_id': stepId,
      'conversation_id': '',
      'calls': const <Map<String, dynamic>>[],
      'source': 'step-conversation',
    };
  }

  @override
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async {
    _hit('getTaskSteps');
    final raw = _list((ds['task_steps'] as Map?)?[id]);
    return raw
        .map(
          (s) => {
            'id': s['id'],
            'task_id': s['task_id'] ?? id,
            'description': s['description'] ?? s['name'] ?? '',
            'state': s['state'] ?? 'pending',
            'result': s['result'] ?? s['output'] ?? '',
            if (s['created_at'] != null) 'created_at': s['created_at'],
          },
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> createTask({
    required String title,
    String? sessionId,
  }) async {
    _hit('createTask');
    final task = <String, dynamic>{
      'id': 'task-qa-new-${createdTasks.length + 1}',
      'name': title,
      'description': '',
      'state': 'pending',
      'session_id': sessionId ?? '',
      'created_at': DateTime.utc(2026, 12, 27).toIso8601String(),
      'updated_at': DateTime.utc(2026, 12, 27).toIso8601String(),
    };
    createdTasks.add(task);
    return task;
  }

  @override
  Future<Map<String, dynamic>> updateTask(
    String id, {
    String? name,
    String? state,
  }) async {
    _hit('updateTask');
    updatedTasks.add({'id': id, 'name': name, 'state': state});
    return {'id': id, 'name': name, 'state': state};
  }

  @override
  Future<void> cancelTask(String id) async {
    _hit('cancelTask');
    cancelledTasks.add(id);
  }

  @override
  Future<Map<String, dynamic>> approveTask(String id) async {
    _hit('approveTask');
    approvedTasks.add(id);
    return {'status': 'approved'};
  }

  @override
  Future<Map<String, dynamic>> rejectTask(String id, {String? reason}) async {
    _hit('rejectTask');
    rejectedTasks.add(id);
    return {'status': 'rejected'};
  }

  // ---------------- plans ----------------

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    _hit('listPlans');
    final all = _list(ds['plans']);
    if (projectId == null || projectId.isEmpty) return all;
    return all.where((p) => p['project_id'] == projectId).toList();
  }

  @override
  Future<List<Map<String, dynamic>>> listPlansBySession(
    String sessionId,
  ) async {
    _hit('listPlansBySession');
    return _list(ds['plans'])
        .where((p) => p['session_id'] == sessionId)
        .toList();
  }

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async {
    _hit('getUsageRollup');
    // The dataset carries no usage rollup; panels degrade to the honest
    // 'usage data unavailable' note.
    return null;
  }

  @override
  Future<Map<String, dynamic>> approvePlan(
    String planId, {
    String? sessionID,
    String? by,
  }) async {
    _hit('approvePlan');
    approvedPlans.add(planId);
    return {'status': 'approved'};
  }

  @override
  Future<Map<String, dynamic>> rejectPlan(
    String planId, {
    String? sessionID,
    String? by,
    String? reason,
  }) async {
    _hit('rejectPlan');
    rejectedPlans.add(planId);
    return {'status': 'rejected'};
  }

  // ---------------- agents ----------------

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async {
    _hit('getAgentsRoster');
    return {'agents': agentsRoster, 'count': agentsRoster.length};
  }

  @override
  Future<List<Map<String, dynamic>>> listAgents() async {
    _hit('listAgents');
    return _list(ds['agents']);
  }

  @override
  Future<List<Map<String, dynamic>>> listEmployees() async {
    _hit('listEmployees');
    return employees;
  }

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(
    String employeeId,
  ) async {
    _hit('listEmployeeGoals($employeeId)');
    final goals = _list((ds['employee_goals'] as Map?)?[employeeId]);
    if (goals.isNotEmpty) return goals;
    // DATASET GAP: the dataset's only goals belong to emp-companion, which
    // is absent from agents_roster, so the agents tab's goals pane cannot
    // reach them. Derive the same goal shape for any roster agent.
    final seed = _list((ds['employee_goals'] as Map?)?['emp-companion']);
    return seed
        .map(
          (g) => {
            ...g,
            'id': '${g['id']}-$employeeId',
            'employee_id': employeeId,
            'title': g['title'],
            // A goal with an active plan renders approve/reject gates.
            'active_plan_id': 'plan-qa-1',
          },
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> pauseAgent(String agentId) async {
    _hit('pauseAgent');
    pausedAgents.add(agentId);
    return {'id': agentId, 'status': 'paused'};
  }

  @override
  Future<Map<String, dynamic>> resumeAgent(String agentId) async {
    _hit('resumeAgent');
    resumedAgents.add(agentId);
    return {'id': agentId, 'status': 'resumed'};
  }

  @override
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) async {
    _hit('getExecutionRuns');
    return {'runs': const [], 'total': 0};
  }

  @override
  Future<Map<String, dynamic>> getExecutionHistogram(String agentId) async {
    _hit('getExecutionHistogram');
    return {
      'agent_id': agentId,
      'cells': [0, 1, 2, 3, 4, 5, 6, 7],
    };
  }

  @override
  Future<List<Map<String, dynamic>>> listEvalRuns() async {
    _hit('listEvalRuns');
    return const [];
  }

  @override
  Future<List<Map<String, dynamic>>> listMemoryFacts({
    String? kind,
    String? query,
  }) async {
    _hit('listMemoryFacts');
    return const [];
  }

  // ---------------- queue ----------------

  @override
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    _hit('listJobs');
    final all = _list(ds['queue_jobs']);
    if (agentId == null) return all;
    return all.where((j) => j['agent_id'] == agentId).toList();
  }

  @override
  Future<Map<String, dynamic>> getQueueStats() async {
    _hit('getQueueStats');
    // DATASET GAP: dataset queue_stats is flat {pending, running, ...};
    // the daemon marshals *queue.QueueStats with ByState/DeadCount keys.
    final qs = Map<String, dynamic>.from(ds['queue_stats'] as Map? ?? {});
    return {
      'ByState': {
        'pending': qs['pending'] ?? 0,
        'processing': qs['running'] ?? 0,
        'completed': qs['completed'] ?? 0,
        'failed': qs['failed'] ?? 0,
      },
      'DeadCount': qs['dead'] ?? 0,
    };
  }

  // ---------------- automations ----------------

  @override
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async {
    _hit('listSchedulerJobs');
    return schedulerJobs
        .where((j) => !removedJobs.contains(j['id']))
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> getSchedulerJob(String id) async {
    _hit('getSchedulerJob');
    final job = schedulerJobs.firstWhere(
      (j) => j['id'] == id,
      orElse: () => {'id': id},
    );
    return {'job': job, 'config': const <String, dynamic>{}};
  }

  @override
  Future<List<Map<String, dynamic>>> getSchedulerJobHistory(
    String id, {
    int limit = 50,
    String? before,
  }) async {
    _hit('getSchedulerJobHistory');
    return const [];
  }

  @override
  Future<Map<String, dynamic>> runSchedulerJob(String id) async {
    _hit('runSchedulerJob');
    runJobs.add(id);
    return {'success': true, 'job_id': id, 'error': ''};
  }

  @override
  Future<void> pauseSchedulerJob(String id) async {
    _hit('pauseSchedulerJob');
    pausedJobs.add(id);
  }

  @override
  Future<void> resumeSchedulerJob(String id) async {
    _hit('resumeSchedulerJob');
    resumedJobs.add(id);
  }

  @override
  Future<void> deleteSchedulerJob(String id) async {
    _hit('deleteSchedulerJob');
    deletedJobs.add(id);
    removedJobs.add(id);
  }

  // ---------------- activity ----------------

  List<Map<String, dynamic>> _activityRecords() {
    // DATASET GAP: dataset activity.recent rows are
    // {id, kind, message, timestamp}; the daemon activity.query/recent
    // contract is {records: [{kind, at, summary, ...}], total}.
    return _list((ds['activity'] as Map?)?['recent'])
        .map(
          (r) => {
            'kind': r['kind'] ?? 'session',
            'at': r['timestamp'] ?? r['at'] ?? '2026-12-27T09:30:00Z',
            'summary': r['message'] ?? r['summary'] ?? '',
            'session_id': r['session_id'] ?? 'qa-chat-long',
            'task_id': r['task_id'],
            'id': r['id'],
          },
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> getActivity({
    String? since,
    String? until,
    String? sort,
    String? taskId,
    String? planId,
    String? agentId,
    List<String>? kinds,
    int? limit,
    int? offset,
  }) async {
    _hit('getActivity(${sort ?? ''})');
    final records = _activityRecords();
    return {'records': records, 'total': records.length};
  }

  @override
  Future<Map<String, dynamic>> getActivityRecent({int? limit}) async {
    _hit('getActivityRecent');
    final records = _activityRecords();
    return {'records': records, 'dropped': 0, 'total': records.length};
  }

  @override
  Future<Map<String, dynamic>> getActivityOverview() async {
    _hit('getActivityOverview');
    // DATASET GAP: dataset activity.overview is summary counts
    // {total_sessions, total_tasks, active_agents}; the daemon contract is
    // {by_agent: [...], generated_at}. Derive by_agent from the roster.
    final driftByAgent = <String, double>{'qa-agent': 0.42};
    return {
      'by_agent': [
        for (final a in agentsRoster)
          {
            'agent_id': a['id'],
            'active_tasks': a['active_count'] ?? 0,
            'drift_score': driftByAgent[a['id']] ?? 0.1,
            'open_findings': a['findings_count'] ?? 0,
            'last_activity': '2026-12-27T09:00:00Z',
          },
      ],
      'generated_at': '2026-12-27T10:00:00Z',
    };
  }

  @override
  Future<Map<String, dynamic>> getActivityFindings({
    String? employeeId,
    String? since,
    String? severity,
    bool? resolved,
    int? limit,
    int? offset,
  }) async {
    _hit('getActivityFindings');
    // DATASET GAP: dataset activity.findings is empty; seed one fixture from
    // the employee finding count so the rendering branch is exercised.
    return {
      'findings': [
        {
          'id': 'finding-qa-1',
          'employee_id': 'emp-companion',
          'severity': 'warning',
          'summary': 'qa fixture finding',
          'resolved': false,
          'created_at': '2026-12-27T09:00:00Z',
        },
      ],
      'total': 1,
    };
  }

  // ---------------- intake ----------------

  @override
  Future<Map<String, dynamic>> getIntakeStatus() async {
    _hit('getIntakeStatus');
    return Map<String, dynamic>.from(ds['intake_status'] as Map? ?? {});
  }

  // ---------------- metrics ----------------

  @override
  Future<Map<String, dynamic>> getLiveMetrics() async {
    _hit('getLiveMetrics');
    final live = Map<String, dynamic>.from(ds['metrics_live'] as Map? ?? {});
    final overview = Map<String, dynamic>.from(
      (ds['activity'] as Map?)?['overview'] as Map? ?? {},
    );
    final stats = Map<String, dynamic>.from(ds['queue_stats'] as Map? ?? {});
    // DATASET GAP: dataset metrics_live carries tokens_per_minute /
    // requests_per_minute / active_sessions; MetricsSnapshot reads
    // active_agents / requests_per_sec / queue_depth / job counts.
    return {
      'timestamp': live['timestamp'] ?? '2026-12-27T10:00:00Z',
      'active_agents': overview['active_agents'] ?? 0,
      'requests_per_sec':
          ((live['requests_per_minute'] as num?)?.toDouble() ?? 0) / 60.0,
      'queue_depth': stats['pending'] ?? 0,
      'total_jobs':
          ((stats['pending'] as num?) ?? 0) +
          ((stats['running'] as num?) ?? 0) +
          ((stats['completed'] as num?) ?? 0),
      'running_jobs': stats['running'] ?? 0,
      'pending_jobs': stats['pending'] ?? 0,
      'total_sessions': overview['total_sessions'] ?? 0,
    };
  }

  @override
  Future<Map<String, dynamic>> getReviewMetrics({
    String window = '30d',
    String groupBy = 'model',
  }) async {
    _hit('getReviewMetrics($groupBy)');
    return {
      'window': window,
      'group_by': groupBy,
      'rows': [
        {
          'group': groupBy == 'judge' ? 'code-reviewer' : 'qa-local/qa-model-1',
          'verdicts': 4,
          'defects': 1,
          'pass_rate': 0.75,
          'label': groupBy == 'judge' ? 'code reviewer' : '',
        },
      ],
      'workflow_excluded': 0,
    };
  }

  @override
  Future<List<ReviewBreakdownRow>> getReviewBreakdown({
    String window = '24h',
  }) async {
    _hit('getReviewBreakdown');
    return const [
      ReviewBreakdownRow(model: 'qa-model-1', category: 'qa', count: 3),
    ];
  }

  // ---------------- memory ----------------

  List<Map<String, dynamic>> _memoryResults() {
    // DATASET GAP: dataset memory rows are flat
    // {id, content, kind, created_at, score}; the daemon MemoryResult is
    // {memory: {...}, relevance_score, source}.
    return _list(ds['memory'])
        .map(
          (m) => {
            'memory': {
              'id': m['id'],
              'content': m['content'],
              'type': m['type'] ?? m['kind'] ?? 'fact',
              'category': m['category'] ?? m['kind'] ?? 'qa',
              'created_at': m['created_at'],
              if (m['session_id'] != null) 'session_id': m['session_id'],
            },
            'relevance_score': m['score'] ?? m['relevance_score'] ?? 0.9,
            'source': m['source'] ?? 'qa-fixture',
          },
        )
        .toList(growable: false);
  }

  @override
  Future<List<Map<String, dynamic>>> getRecentMemoriesRaw({
    int limit = 10,
  }) async {
    _hit('getRecentMemoriesRaw');
    return _memoryResults();
  }

  @override
  Future<List<Map<String, dynamic>>> queryMemoryRaw({
    required String query,
    int limit = 10,
    String? category,
  }) async {
    _hit('queryMemoryRaw');
    memoryQueries.add(query);
    final needle = query.toLowerCase();
    return _memoryResults()
        .where(
          (m) => (m['memory'] as Map)['content']
              .toString()
              .toLowerCase()
              .contains(needle),
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async {
    _hit('listMemoryReviewQueue');
    return {
      'auto_claims': [
        {
          'id': 'claim-qa-1',
          'content': 'qa auto claim fixture',
          'category': 'fact',
          'metadata': {'confidence': 0.82, 'status': 'auto'},
        },
      ],
      'total': 1,
    };
  }

  @override
  Future<Map<String, dynamic>> promoteClaim({
    required String id,
    bool confirmed = false,
    String reason = '',
  }) async {
    _hit('promoteClaim');
    promotedClaims.add(id);
    return {'status': 'promoted'};
  }

  @override
  Future<Map<String, dynamic>> rejectClaim({
    required String id,
    bool confirmed = false,
    String reason = '',
  }) async {
    _hit('rejectClaim');
    rejectedClaims.add(id);
    return {'status': 'rejected'};
  }

  // ---------------- reflection ----------------

  @override
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async {
    _hit('getReflectionProposalsRaw');
    // DATASET GAP: dataset proposals are
    // {id, title, summary, state, created_at}; the daemon
    // ReflectionProposal is {id, type, target, change, justification,
    // confidence, source, status, created_at}.
    return _list(ds['proposals'])
        .where((p) => !removedProposals.contains(p['id']))
        .map(
          (p) => {
            'id': p['id'],
            'type': 'project_instruction',
            'target': p['target'] ?? '${p['title'] ?? 'proposal'}.md',
            'change': p['change'] ?? '',
            'justification': p['justification'] ?? p['summary'] ?? '',
            'confidence': p['confidence'] ?? 0.8,
            'source': p['source'] ?? 'manual:/remember',
            'status': (p['status'] ?? p['state']) == 'open'
                ? 'pending'
                : (p['status'] ?? p['state'] ?? 'pending'),
            'created_at': p['created_at'] ?? '2026-12-26T09:00:00Z',
          },
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> applyReflectionProposal(String id) async {
    _hit('applyReflectionProposal');
    appliedProposals.add(id);
    removedProposals.add(id);
    return {'status': 'applied', 'id': id};
  }

  @override
  Future<Map<String, dynamic>> skipReflectionProposal(String id) async {
    _hit('skipReflectionProposal');
    skippedProposals.add(id);
    removedProposals.add(id);
    return {'status': 'skipped', 'id': id};
  }

  // ---------------- changes ----------------

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    dynamic cancelToken,
  }) async {
    _hit('listPendingChanges');
    return _list((ds['pending_changes'] as Map?)?[sessionId])
        .where((c) => !removedPendingChanges.contains(c['id']))
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> acceptPendingChange(String id) async {
    _hit('acceptPendingChange');
    acceptedChanges.add(id);
    removedPendingChanges.add(id);
    return {'status': 'applied'};
  }

  @override
  Future<Map<String, dynamic>> rejectPendingChange(String id) async {
    _hit('rejectPendingChange');
    rejectedChanges.add(id);
    removedPendingChanges.add(id);
    return {'status': 'rejected'};
  }

  @override
  Future<List<Map<String, dynamic>>> listChangesJournal({
    String? sessionId,
    int? limit,
  }) async {
    _hit('listChangesJournal');
    // DATASET GAP: dataset changes_journal rows are
    // {id, file_path, action, created_at}; ChangeJournalEntry reads
    // session_id/post_sha/applied_at/change_ids/pre_image_size.
    return _list(ds['changes_journal'])
        .map(
          (j) => {
            'id': j['id'],
            'session_id': j['session_id'] ?? 'qa-chat-long',
            'file_path': j['file_path'],
            'post_sha': j['post_sha'] ?? 'abcdef1234567890',
            'applied_at': j['applied_at'] ?? j['created_at'],
            'change_ids': j['change_ids'] ?? const ['chg-qa-1'],
            'pre_image_size': j['pre_image_size'] ?? 1024,
          },
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> revertJournalEntry(String id) async {
    _hit('revertJournalEntry');
    revertedJournal.add(id);
    return {'restored_path': '/Volumes/tmp/qa-project-1/README.md'};
  }

  // ---------------- prompts ----------------

  @override
  Future<List<Map<String, dynamic>>> listPromptsRaw() async {
    _hit('listPromptsRaw');
    // DATASET GAP: dataset prompts are {name, title, description, content}
    // with no tier/source_path (PromptSummary reads tier + source_path).
    return _list(ds['prompts'])
        .map(
          (p) => {
            'name': p['name'],
            'tier': putPrompts.contains(p['name'])
                ? 'user'
                : (p['tier'] ?? 'project'),
            'source_path': putPrompts.contains(p['name'])
                ? 'user:${p['name']}.md'
                : (p['source_path'] ?? 'config/prompts/${p['name']}.md'),
            'modified': p['modified'] ?? '2026-12-20T09:00:00Z',
          },
        )
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> getPromptRaw(String path) async {
    _hit('getPromptRaw');
    final all = _list(ds['prompts']);
    final match = all.firstWhere(
      (p) => p['name'] == path || '${p['name']}.md' == path,
      orElse: () => all.isEmpty ? <String, dynamic>{} : all.first,
    );
    final name = (match['name'] ?? path).toString();
    final isUser = putPrompts.contains(name);
    return {
      'name': name,
      'tier': isUser ? 'user' : (match['tier'] ?? 'project'),
      'source_path': isUser ? 'user:$name.md' : 'config/prompts/$name.md',
      'content': match['content'] ?? '',
      'modified': '2026-12-20T09:00:00Z',
    };
  }

  @override
  Future<Map<String, dynamic>> putPromptRaw(String path, String content) async {
    _hit('putPromptRaw');
    putPrompts.add(path);
    return {'status': 'saved', 'path': path};
  }

  @override
  Future<void> deletePromptRaw(String path) async {
    _hit('deletePromptRaw');
    deletedPrompts.add(path);
    putPrompts.remove(path);
  }

  @override
  Future<Map<String, dynamic>> validatePromptRaw(String? name) async {
    _hit('validatePromptRaw');
    validatedPrompts.add(name ?? '');
    return {'name': name ?? '', 'valid': true, 'error': ''};
  }

  // ---------------- calendar ----------------

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async {
    _hit('getCalendarTodayRaw');
    final events = _list(ds['calendar_events']);
    // DATASET GAP: dataset calendar_events rows are
    // {id, title, start: <string>, end: <string>}; the calendar service
    // returns Google-style {summary, start: {dateTime}, end: {dateTime}}.
    return {
      'events': [
        ...events.map(
          (e) => {
            'id': e['id'],
            'summary': e['summary'] ?? e['title'] ?? '',
            'start': {
              'dateTime': e['start'] is Map
                  ? (e['start'] as Map)['dateTime']
                  : e['start'],
            },
            'end': {
              'dateTime': e['end'] is Map
                  ? (e['end'] as Map)['dateTime']
                  : e['end'],
            },
            if (e['description'] != null) 'description': e['description'],
          },
        ),
        ...createdEvents,
      ],
      'count': events.length + createdEvents.length,
    };
  }

  @override
  Future<void> createCalendarEvent({
    required String summary,
    required DateTime start,
    required DateTime end,
    String? description,
  }) async {
    _hit('createCalendarEvent');
    createdEvents.add({
      'id': 'cal-qa-new-${createdEvents.length + 1}',
      'summary': summary,
      'start': {'dateTime': start.toIso8601String()},
      'end': {'dateTime': end.toIso8601String()},
      if (description != null) 'description': description,
    });
  }

  // ---------------- projects / branches ----------------

  @override
  Future<List<Map<String, dynamic>>> listProjects() async {
    _hit('listProjects');
    return projects;
  }

  @override
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async {
    _hit('listBranches($projectId)');
    return const [
      {'name': 'main', 'is_current': true, 'is_head': false},
      {'name': 'feature/qa', 'is_current': false, 'is_head': false},
    ];
  }

  @override
  Future<void> checkoutBranch(String projectId, String branch) async {
    _hit('checkoutBranch');
    checkedOutBranches.add('$projectId:$branch');
  }

  // ---------------- search ----------------

  List<SearchResultItem> _searchFixtures(SearchScope scope) {
    final items = <SearchResultItem>[];
    if (scope == SearchScope.all || scope == SearchScope.sessions) {
      for (final s in _list(ds['sessions'])) {
        items.add(
          SearchResultItem(
            type: SearchResultType.session,
            id: s['id'] as String,
            title: (s['name'] ?? s['id']) as String,
            snippet: (s['description'] ?? '') as String,
          ),
        );
      }
    }
    if (scope == SearchScope.all || scope == SearchScope.tasks) {
      for (final t in tasks) {
        items.add(
          SearchResultItem(
            type: SearchResultType.task,
            id: t['id'] as String,
            title: (t['name'] ?? t['id']) as String,
            snippet: (t['description'] ?? '') as String,
          ),
        );
      }
    }
    if (scope == SearchScope.all || scope == SearchScope.memories) {
      for (final m in _list(ds['memory'])) {
        items.add(
          SearchResultItem(
            type: SearchResultType.memory,
            id: m['id'] as String,
            title: 'memory ${m['id']}',
            snippet: (m['content'] ?? '') as String,
            relevance: 0.8,
          ),
        );
      }
    }
    if (scope == SearchScope.all || scope == SearchScope.plans) {
      for (final p in _list(ds['plans'])) {
        items.add(
          SearchResultItem(
            type: SearchResultType.plan,
            id: p['id'] as String,
            title: (p['title'] ?? p['id']) as String,
          ),
        );
      }
    }
    return items;
  }

  @override
  Future<SearchResults> searchWithScope({
    required String query,
    SearchScope scope = SearchScope.all,
    String? mode,
  }) async {
    _hit('searchWithScope');
    searchedQueries.add('keyword:$query');
    final key = query.toLowerCase();
    final results = _searchFixtures(scope)
        .where((r) => r.title.toLowerCase().contains(key) || key.isNotEmpty);
    return SearchResults(results: results.toList());
  }

  @override
  Future<SemanticSearchResults> searchSemantic({
    required String query,
    SearchScope scope = SearchScope.all,
    int limit = 20,
    String? mode,
  }) async {
    _hit('searchSemantic');
    searchedQueries.add('semantic:$query');
    return SemanticSearchResults(
      results: _searchFixtures(scope).take(limit).toList(),
      mode: 'semantic',
    );
  }

  // ---------------- skills ----------------

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async {
    _hit('getSkillsRaw');
    return _list(ds['skills']);
  }

  @override
  Future<Map<String, dynamic>> getSkillUiRaw(String slug) async {
    _hit('getSkillUiRaw');
    return {
      'ui_type': 'form',
      'form_fields': [
        {
          'name': 'repo',
          'label': 'repo',
          'type': 'text',
          'required': true,
          'default_value': 'meept',
        },
        {
          'name': 'dry_run',
          'label': 'dry run',
          'type': 'boolean',
          'default_value': 'false',
        },
      ],
      'actions': ['execute'],
    };
  }

  @override
  Future<Map<String, dynamic>> executeSkillWithParamsRaw({
    required String slug,
    required Map<String, dynamic> params,
  }) async {
    _hit('executeSkillWithParamsRaw');
    executedSkills.add({'slug': slug, 'params': params});
    return {'output': 'skill executed ok', 'success': true};
  }
}

class _StubWebSocket extends WebSocketService {
  _StubWebSocket() : super(host: '127.0.0.1', port: 18081);

  @override
  Future<void> connect({String? path}) async {}

  @override
  Future<void> disconnect() async {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;

  @override
  Stream<Map<String, dynamic>> subscribeToExecutionResults() =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToAgentProgress(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToChat(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToPlans() => const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToMetrics() => const Stream.empty();
}

/// Pumps [child] inside a ProviderScope wired to [client] with a real
/// MaterialApp/Scaffold and a 1500x950 viewport (the panels are
/// desktop-sized splits).
Future<void> pumpSurface(
  WidgetTester tester,
  Widget child, {
  required SurfaceSdkClient client,
  List<Override> extraOverrides = const [],
  WebSocketService? ws,
  Size size = const Size(1500, 950),
  bool settle = true,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  // Drop any previous tree first so a second pump in the same test gets a
  // FRESH ProviderScope (otherwise Flutter reuses the element/container and
  // provider state from the first client leaks into the second mount).
  await tester.pumpWidget(const SizedBox.shrink());

  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWith((_) => client),
        websocketProvider.overrideWith((_) => ws ?? _StubWebSocket()),
        ...extraOverrides,
      ],
      child: MaterialApp(home: Scaffold(body: child)),
    ),
  );
  // Let post-frame fetches resolve.
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 30));
  await tester.pump(const Duration(milliseconds: 30));
  if (settle) {
    await tester.pump(const Duration(milliseconds: 60));
  }
}

/// Same as [pumpSurface] but accepts the raw override list (FakeKanbanService,
/// fake voice service, etc.). The sdk/ws overrides still apply.
Future<void> pumpWithOverrides(
  WidgetTester tester,
  Widget child, {
  required List<Override> overrides,
  Size size = const Size(1500, 950),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(const SizedBox.shrink());
  await tester.pumpWidget(
    ProviderScope(
      overrides: overrides,
      child: MaterialApp(home: Scaffold(body: child)),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 30));
  await tester.pump(const Duration(milliseconds: 30));
  await tester.pump(const Duration(milliseconds: 60));
}

/// Shared websocket override for tests that need one.
Override stubWebSocketOverride() =>
    websocketProvider.overrideWith((_) => MockWebSocketService());
