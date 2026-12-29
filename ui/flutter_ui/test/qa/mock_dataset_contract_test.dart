// Mock-dataset fixture-contract test (#536 / TH-8).
//
// Standalone replacement for the fixture-completeness sweep that lived in
// test/qa/feature_surfaces_qa_test.dart:85-104. Loads
// tool/mock_daemon/mock_dataset.json and tool/mock_daemon/server.mjs and
// asserts:
//   - every dataset section is present with the expected shape and is
//     consumed by server.mjs (so a renamed/removed section fails here),
//   - DatasetSdkClient reads/adapts each section it serves (no silent drift
//     between the fixture and the QA adapter),
//   - each production fromJson model decodes its fixture rows,
//   - the mock daemon's search routes emit the daemon/client wire shape:
//     `type` (never `kind`), relevance, session_id on message rows, and
//     mode/err on the semantic envelope.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/models/api_models.dart';

import 'qa_helpers.dart';

String _readMockServer() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final candidate = File(
      '${dir.path}${Platform.pathSeparator}tool${Platform.pathSeparator}'
      'mock_daemon${Platform.pathSeparator}server.mjs',
    );
    if (candidate.existsSync()) {
      return candidate.readAsStringSync();
    }
    dir = dir.parent;
  }
  throw StateError('server.mjs not found from ${Directory.current.path}');
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  final ds = loadMockDataset();
  final serverSource = _readMockServer();

  group('mock_dataset.json fixture completeness', () {
    test('every section the QA sweep needs is present and non-empty', () {
      // Ported from feature_surfaces_qa_test.dart:85-104.
      expect((ds['tasks'] as List).length, greaterThanOrEqualTo(4));
      expect((ds['plans'] as List).length, greaterThanOrEqualTo(2));
      expect(
        ((ds['agents_roster'] as Map)['agents'] as List).length,
        greaterThanOrEqualTo(4),
      );
      expect(ds['employees'] as List, isNotEmpty);
      expect((ds['skills'] as List).length, 2);
      expect(ds['prompts'] as List, isNotEmpty);
      expect((ds['projects'] as List).length, 2);
      expect((ds['queue_jobs'] as List).length, 2);
      expect(ds['scheduler_jobs'] as List, isNotEmpty);
      expect(ds['memory'] as List, isNotEmpty);
      expect(ds['proposals'] as List, isNotEmpty);
      expect(ds['changes_journal'] as List, isNotEmpty);
      expect(ds['calendar_events'] as List, isNotEmpty);
      expect(ds['intake_status'], isA<Map>());
      expect(ds['metrics_live'], isA<Map>());
    });

    test('every dataset section has the expected JSON type', () {
      const listSections = [
        'sessions',
        'message_templates',
        'projects',
        'tasks',
        'plans',
        'agents',
        'employees',
        'skills',
        'templates',
        'attention',
        'missions',
        'queue_jobs',
        'scheduler_jobs',
        'memory',
        'proposals',
        'changes_journal',
        'calendar_events',
        'prompts',
      ];
      const mapSections = [
        'meta',
        'config',
        'project_status',
        'task_steps',
        'agents_roster',
        'employee_goals',
        'pending_changes',
        'threads',
        'metrics_live',
        'queue_stats',
        'activity',
        'model_default',
        'intake_status',
        'dnd',
      ];
      for (final key in listSections) {
        expect(ds[key], isA<List>(), reason: '$key must be a JSON array');
        expect(ds[key] as List, isNotEmpty, reason: '$key must not be empty');
      }
      for (final key in mapSections) {
        expect(ds[key], isA<Map>(), reason: '$key must be a JSON object');
      }
      expect(ds['sessions'] as List, hasLength(4));
      expect(ds['task_steps'], isA<Map>());
      expect((ds['task_steps'] as Map)['task-qa-1'], isA<List>());
      expect((ds['pending_changes'] as Map)['qa-chat-long'], isA<List>());
    });

    test('server.mjs consumes every dataset section (except meta)', () {
      final keys = ds.keys.where((k) => k != 'meta').toList();
      for (final key in keys) {
        final pattern = RegExp(
          '\\b(?:dataset|clone)\\.${RegExp.escape(key)}\\b',
        );
        expect(
          pattern.hasMatch(serverSource),
          isTrue,
          reason:
              'server.mjs never reads dataset.$key — stale fixture section?',
        );
      }
    });
  });

  group('DatasetSdkClient adapter matches the fixture', () {
    test('sessions, tasks, plans, projects and pending changes', () async {
      final client = DatasetSdkClient(ds);

      final sessions = await client.listSessions();
      expect(sessions, hasLength(4));
      expect(sessions.map((s) => s['id']), contains('qa-chat-long'));

      expect(client.rawTasks, hasLength(4));
      final longTasks = await client.listTasks(sessionId: 'qa-chat-long');
      expect(longTasks.map((t) => t['id']), ['task-qa-1', 'task-qa-3']);
      expect(await client.listTasks(), hasLength(4));

      // rawPlans adapts source_session and pins plan-qa-1's phase row.
      expect(client.rawPlans, hasLength(2));
      final firstPlan = client.rawPlans.firstWhere(
        (p) => p['id'] == 'plan-qa-1',
      );
      expect(firstPlan['source_session'], 'qa-chat-long');
      final phases = firstPlan['phases'] as List;
      expect(phases, hasLength(1));
      expect((phases.single as Map)['plan_id'], 'plan-qa-1');
      expect(
        (phases.single as Map)['total_steps'],
        (ds['tasks'] as List).length,
      );

      final projectPlans = await client.listPlans(projectId: 'qa-project-1');
      expect(projectPlans, hasLength(2));
      final sessionPlans = await client.listPlansBySession('qa-chat-short');
      expect(sessionPlans.map((p) => p['id']), ['plan-qa-2']);

      final projects = await client.listProjects();
      expect(projects, hasLength(2));
      expect(projects.map((p) => p['id']), ['qa-project-1', 'qa-project-2']);

      expect(await client.listPendingChanges('qa-chat-long'), hasLength(1));
      expect(await client.listPendingChanges('qa-chat-short'), isEmpty);
    });

    test('task steps, tool calls and default model decode', () async {
      final client = DatasetSdkClient(ds);

      final steps = await client.getTaskSteps('task-qa-1');
      expect(steps, hasLength(2));
      expect(steps.first['description'], 'build mock daemon');
      expect(steps.first['phase'], 'build');
      expect(steps.first['sequence'], 0);
      expect(steps.first['tool_calls'], isA<List>());
      expect((steps.first['tool_calls'] as List), hasLength(2));

      final ledger = await client.getStepToolCalls('step-qa-1-1');
      expect(ledger['step_id'], 'step-qa-1-1');
      expect(ledger['source'], 'step-conversation');
      expect(ledger['calls'], hasLength(2));

      final model = await client.getDefaultModel();
      expect(model['alias'], 'qa-local');
      expect(model['model'], 'qa-model-1');
      expect(model['provider'], 'openai-compatible');
    });
  });

  group('production models decode fixture rows', () {
    test('sessions, tasks, plans and projects', () {
      final client = DatasetSdkClient(ds);

      for (final raw in client.sessions) {
        final session = Session.fromJson(raw);
        expect(session.id, raw['id']);
        expect(session.title, isNotEmpty);
      }
      for (final raw in client.rawTasks) {
        final task = Task.fromJson(raw);
        expect(task.id, raw['id']);
        expect(task.title, raw['name']);
        expect(task.status, raw['state']);
      }
      for (final raw in client.rawPlans) {
        final plan = Plan.fromJson(raw);
        expect(plan.id, raw['id']);
        expect(plan.title, raw['title']);
        expect(plan.state, raw['state']);
      }
      for (final raw in ds['projects'] as List) {
        final project = Project.fromJson(Map<String, dynamic>.from(raw as Map));
        expect(project.id, raw['id']);
        expect(project.name, raw['name']);
      }
    });

    test('search wire rows built from fixtures decode through both models', () {
      final rows = <Map<String, dynamic>>[
        {
          'type': 'session',
          'id': 'qa-chat-long',
          'title': 'long transcript',
          'snippet': 'long transcript - scroll and pagination fixture',
          'relevance': 0.8,
        },
        {
          'type': 'message',
          'id': 'qa-chat-short:1',
          'title': 'user',
          'snippet': 'summarize the mock dataset layout',
          'relevance': 0.5,
          'session_id': 'qa-chat-short',
        },
        {
          'type': 'task',
          'id': 'task-qa-1',
          'title': 'verify chat scroll restoration',
          'snippet': 'scroll up, reload session',
          'relevance': 0.4,
        },
        {
          'type': 'memory',
          'id': 'mem-qa-1',
          'title': 'fact',
          'snippet': 'qa fixture memory entry',
          'relevance': 0.9,
        },
        {
          'type': 'plan',
          'id': 'plan-qa-1',
          'title': 'qa ui sweep',
          'snippet': 'qa ui sweep',
          'relevance': 0.4,
        },
      ];

      final keyword = SearchResults.fromJson({
        'results': rows,
        'count': rows.length,
      });
      expect(keyword.results, hasLength(5));
      expect(
        keyword.results.map((r) => r.type).toSet(),
        SearchResultType.values.toSet(),
      );
      expect(keyword.results[1].id, 'qa-chat-short:1');
      // #531 TH-3 / session_id drift: daemon and mock daemon emit the Go
      // json tag `session_id`; the pre-fix decoder read `sessionId` and
      // silently dropped the session link on message hits.
      expect(keyword.results[1].sessionId, 'qa-chat-short');
      expect(keyword.results[0].sessionId, isEmpty);
      expect(keyword.results[1].toJson()['session_id'], 'qa-chat-short');
      expect(keyword.results[1].toJson().containsKey('sessionId'), isFalse);

      final semantic = SemanticSearchResults.fromJson({
        'results': rows,
        'mode': 'keyword',
        'err': '',
      });
      expect(semantic.results, hasLength(5));
      expect(semantic.mode, 'keyword');
      expect(semantic.err, '');
      expect(semantic.results[1].sessionId, 'qa-chat-short');
    });

    test('SearchResultItem codec reads and writes session_id', () {
      final item = SearchResultItem.fromJson(<String, dynamic>{
        'type': 'message',
        'id': 'qa-chat-long:7',
        'title': 'assistant',
        'snippet': 'fixture message',
        'relevance': 0.5,
        'session_id': 'qa-chat-long',
      });
      expect(item.sessionId, 'qa-chat-long');
      final wire = item.toJson();
      expect(wire['session_id'], 'qa-chat-long');
      expect(wire.containsKey('sessionId'), isFalse);
      // A pre-fix camelCase payload must not decode into the session link:
      // the wire contract is the daemon's snake_case key only.
      final legacy = SearchResultItem.fromJson(<String, dynamic>{
        'type': 'message',
        'id': 'qa-chat-long:8',
        'title': 'assistant',
        'snippet': 'fixture message',
        'relevance': 0.5,
        'sessionId': 'qa-chat-long',
      });
      expect(legacy.sessionId, isEmpty);
    });
  });

  group('server.mjs search routes emit the canonical daemon wire', () {
    test('keyword and semantic search shapes, not stale kind/total rows', () {
      // Stale shape from before #531: `{ kind: 'session', ... }`.
      expect(serverSource.contains("kind: 'session'"), isFalse);
      expect(serverSource.contains('{ results: [], total: 0 }'), isFalse);

      final routeStart = serverSource.indexOf(
        "if (m === 'POST' && p === '/api/v1/search')",
      );
      final routeEnd = serverSource.indexOf(
        "if (m === 'GET' && p === '/api/v1/executions')",
      );
      expect(routeStart, greaterThanOrEqualTo(0));
      expect(routeEnd, greaterThan(routeStart));
      final routes = serverSource.substring(routeStart, routeEnd);

      // Keyword route returns {results, count}; semantic returns results
      // plus mode and err, and both reject an empty query.
      expect(routes, contains("p === '/api/v1/search/semantic'"));
      expect(routes, contains('results, count: results.length'));
      expect(routes, contains('mode: resp.mode'));
      expect(routes, contains('err: resp.err'));
      expect(RegExp('writeJson\\(res, 400').allMatches(routes).length, 2);

      // Helpers emit SearchResult fields matching SearchResultItem.fromJson
      // (type, not kind) and Go's session_id on message rows.
      expect(serverSource, contains("type: 'session'"));
      expect(serverSource, contains("type: 'message'"));
      expect(serverSource, contains("type: 'task'"));
      expect(serverSource, contains("type: 'memory'"));
      expect(serverSource, contains("type: 'plan'"));
      expect(serverSource, contains('relevance:'));
      expect(serverSource, contains('session_id: s.id'));
      // Mode and scope are honored: substring switches the message lane.
      expect(serverSource, contains("body.mode === 'substring'"));
      expect(serverSource, contains("scope !== 'tasks'"));
      expect(serverSource, contains('searchMessageLane'));
    });
  });
}
