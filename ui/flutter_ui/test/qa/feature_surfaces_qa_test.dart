// Non-chat GUI feature-surface QA/UAT sweep.
//
// Drives every non-chat surface (plans, tasks, agents, overwatch, queue,
// automations, activity, intake, kanban, memory, reflection, changes,
// prompts, calendar, metrics, search, skills, voice, projects/branches,
// pairing) against fixtures derived from the reusable mock dataset
// (tool/mock_daemon/mock_dataset.json) through the real widgets and
// providers. Covers route reachability, loading/error/empty states (a
// daemon-down failure must render an explicit error), wired actions,
// keyboard/focus/semantics, and palette/copy compliance.
//
// Helper: test/qa/qa_support.dart (dataset loader + SurfaceSdkClient).
import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/activity/activity_list.dart';
import 'package:meept_ui/features/activity/activity_tab.dart';
import 'package:meept_ui/features/agents/agents_tab.dart';
import 'package:meept_ui/features/automations/automation_detail.dart';
import 'package:meept_ui/features/automations/automations_tab.dart';
import 'package:meept_ui/features/calendar/calendar_panel.dart';
import 'package:meept_ui/features/changes/changes_panel.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart';
import 'package:meept_ui/features/intake/intake_tab.dart';
import 'package:meept_ui/features/kanban/board_view.dart';
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart';
import 'package:meept_ui/features/kanban/kanban_service.dart';
import 'package:meept_ui/features/kanban/kanban_tab.dart';
import 'package:meept_ui/features/memory/memory_panel.dart';
import 'package:meept_ui/features/memory/memory_review_panel.dart';
import 'package:meept_ui/features/metrics/metrics_panel.dart';
import 'package:meept_ui/features/overwatch/overwatch_tab.dart';
import 'package:meept_ui/features/pairing/pairing_gate.dart';
import 'package:meept_ui/features/plans/plans_tab.dart';
import 'package:meept_ui/features/projects/branches_panel.dart';
import 'package:meept_ui/features/prompts/prompt_panel.dart';
import 'package:meept_ui/features/queue/queue_tab.dart';
import 'package:meept_ui/features/reflection/reflection_panel.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/features/skills/skill_panel.dart';
import 'package:meept_ui/features/tasks/tasks_section.dart';
import 'package:meept_ui/features/voice/voice_page.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../kanban/fake_kanban_service.dart';
import 'qa_support.dart';

/// Waits for a subtree of async fetches to land without pumpAndSettle (some
/// surfaces hold periodic timers).
Future<void> _pumpFetches(WidgetTester tester, {int rounds = 4}) async {
  for (var i = 0; i < rounds; i++) {
    await tester.pump(const Duration(milliseconds: 30));
  }
}

/// Drains a snackbar's auto-dismiss timer so teardown has no pending timer.
/// (No pumpAndSettle: polling surfaces keep scheduling periodic refreshes.)
Future<void> _drainSnackbars(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 5));
  await tester.pump(const Duration(milliseconds: 400));
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  final ds = loadMockDataset();

  // ===================================================================
  // Dataset + registration
  // ===================================================================

  group('mock dataset + surface registration', () {
    test('mock dataset exposes every surface fixture the sweep needs', () {
      expect((ds['tasks'] as List).length, greaterThanOrEqualTo(4));
      expect((ds['plans'] as List).length, greaterThanOrEqualTo(2));
      expect(
        ((ds['agents_roster'] as Map)['agents'] as List).length,
        greaterThanOrEqualTo(4),
      );
      expect((ds['employees'] as List), isNotEmpty);
      expect((ds['skills'] as List).length, 2);
      expect((ds['prompts'] as List), isNotEmpty);
      expect((ds['projects'] as List).length, 2);
      expect((ds['queue_jobs'] as List).length, 2);
      expect((ds['scheduler_jobs'] as List), isNotEmpty);
      expect((ds['memory'] as List), isNotEmpty);
      expect((ds['proposals'] as List), isNotEmpty);
      expect((ds['changes_journal'] as List), isNotEmpty);
      expect((ds['calendar_events'] as List), isNotEmpty);
      expect(ds['intake_status'], isA<Map>());
      expect(ds['metrics_live'], isA<Map>());
    });

    test('every surface route is registered in the shipped router', () {
      final routes = router.configuration.routes
          .whereType<GoRoute>()
          .map((r) => r.path)
          .toSet();
      const expected = [
        '/',
        '/tasks',
        '/plans',
        '/agents',
        '/overwatch',
        '/activity',
        '/intake',
        '/kanban',
        '/queue',
        '/automations',
        '/automations/detail',
        '/settings',
        '/tools',
        '/tools/search',
        '/tools/branches',
        '/tools/skills',
        '/tools/memory',
        '/tools/reflection',
        '/tools/changes',
        '/tools/prompts',
        '/tools/calendar',
        '/tools/metrics',
        '/tools/voice',
      ];
      for (final path in expected) {
        expect(routes, contains(path), reason: 'missing route $path');
      }
    });

    test('tool directory entries resolve to registered routes', () {
      final routes = router.configuration.routes
          .whereType<GoRoute>()
          .map((r) => r.path)
          .toSet();
      for (final entry in kToolEntries) {
        expect(
          toolRouteFor(entry.id),
          entry.route,
          reason: '${entry.id} must resolve through toolRouteFor',
        );
        expect(
          routes,
          contains(entry.route),
          reason: 'tool ${entry.id} route ${entry.route} not registered',
        );
      }
      // Kanban is a route-only tool: reachable from the menu and routed.
      expect(routeOnlyTools.containsKey('kanban'), isTrue);
      expect(toolRouteFor('kanban'), '/kanban');
    });
  });

  // ===================================================================
  // Plans
  // ===================================================================

  group('plans surface', () {
    testWidgets('renders dataset plans and switches state filter', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const PlansTab(), client: client);

      expect(find.text('qa ui sweep'), findsWidgets);
      expect(find.text('settings modal polish'), findsWidgets);
      expect(client.calls, contains('listProjects'));
      expect(client.calls, contains('listPlans'));
      // Dataset has no usage rollup: honest fallback note, never faked data.
      expect(find.textContaining('usage data unavailable'), findsWidgets);

      // hide completed removes the completed plan.
      await tester.tap(find.byKey(const ValueKey('plans-state-filter')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('hide completed').last);
      await tester.pumpAndSettle();
      expect(find.text('qa ui sweep'), findsWidgets);
      expect(find.text('settings modal polish'), findsNothing);
    });

    testWidgets('daemon-down renders the explicit error branch', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const PlansTab(), client: client);
      await _pumpFetches(tester);
      expect(find.text('projects unavailable'), findsOneWidget);
      expect(find.textContaining('connection refused'), findsNothing);
      expect(find.text('no plans match the filter'), findsOneWidget);
    });
  });

  // ===================================================================
  // Tasks
  // ===================================================================

  // The legacy master-detail TasksTab pane (list + status dropdown + cancel
  // actions) RETIRED with the 302-tree-outline ship: the rail Tasks section
  // is the only tasks surface, it is project-scoped, and its list/detail
  // behaviour is pinned in test/features/tasks/tasks_section_test.dart.
  // These cases keep the surface's dataset-level coverage on the new pane.
  group('tasks surface', () {
    // The rail Tasks section is a provider CONSUMER (the shell owns the task
    // load), so the harness seeds taskProvider/planProvider and pins the
    // active project the section scopes by.
    Future<ProviderContainer> pumpTasks(
      WidgetTester tester,
      SurfaceSdkClient client,
    ) async {
      tester.view.physicalSize = const Size(1400, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((ref) => client),
          activeProjectProvider.overrideWith(
            (ref) => const Project(
              id: 'qa-project-1',
              name: 'qa-project-1',
              localPath: '/Volumes/tmp/qa-project-1',
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      await container.read(taskProvider.notifier).loadTasks();
      await container.read(planProvider.notifier).loadPlans();
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: const MaterialApp(home: Scaffold(body: TasksSection())),
        ),
      );
      await tester.pump();
      return container;
    }

    testWidgets('tree renders the project dataset tasks; daemon-down shows '
        'the error branch', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpTasks(tester, client);
      expect(find.text('verify chat scroll restoration'), findsOneWidget);
      expect(find.text('verify tasks drawer tree'), findsOneWidget);
      // task-qa-4 belongs to qa-project-2: out of the project's scope.
      expect(find.text('failed task fixture'), findsNothing);

      final failing = SurfaceSdkClient(ds, fail: true);
      await pumpTasks(tester, failing);
      expect(find.textContaining('error:'), findsOneWidget);
      expect(find.byKey(const ValueKey('tasks-retry')), findsOneWidget);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    });

    testWidgets('selecting a task reads the steps route and renders the '
        'step table + per-step timeline', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpTasks(tester, client);

      await tester.tap(find.byKey(const ValueKey('tasks-task-row-task-qa-1')));
      await tester.pump();
      await tester.pump();
      expect(
        client.calls,
        contains('getTaskSteps'),
        reason:
            'GET /tasks/{id} embeds no steps on the daemon wire; the detail '
            'must read /tasks/{id}/steps',
      );
      expect(find.byKey(const ValueKey('tasks-inspector')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('tasks-step-row-step-qa-1-1')),
        findsOneWidget,
      );

      await tester.tap(
        find.byKey(const ValueKey('tasks-step-row-step-qa-1-1')),
      );
      await tester.pump();
      await tester.pump();
      expect(
        find.byKey(const ValueKey('tasks-step-tool-calls')),
        findsOneWidget,
      );
      expect(find.text('file_write'), findsOneWidget);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 2));
    });
  });

  // ===================================================================
  // Agents
  // ===================================================================

  group('agents surface', () {
    testWidgets('roster renders tiles, goals load on tap and approve fires', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const AgentsTab(), client: client);
      await _pumpFetches(tester);

      expect(find.text('dispatcher'), findsOneWidget);
      expect(find.text('qa-agent'), findsOneWidget);
      expect(find.text('qa-coder'), findsOneWidget);
      expect(find.text('qa-researcher'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('agent-tile-qa-agent')));
      await _pumpFetches(tester, rounds: 6);

      expect(find.text('goals'), findsOneWidget);
      expect(find.text('keep the desk organized'), findsOneWidget);
      // eval/facts/execution sidebar panels render alongside the goals pane.
      expect(find.text('eval runs'), findsOneWidget);
      expect(find.text('executions'), findsOneWidget);
      expect(find.text('memory facts'), findsOneWidget);
      expect(find.text('no eval runs'), findsOneWidget);
      expect(find.text('no facts'), findsOneWidget);

      await tester.tap(find.text('approve').first);
      await _pumpFetches(tester, rounds: 4);
      expect(client.approvedPlans, isNotEmpty);
    });

    testWidgets('j/k keys move the agents grid selection and load goals', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const AgentsTab(), client: client);
      await _pumpFetches(tester);

      // The grid owns focus on mount so the advertised j/k keys work.
      await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
      await _pumpFetches(tester, rounds: 6);
      expect(find.text('goals'), findsOneWidget);
      expect(
        client.calls.where((c) => c.startsWith('listEmployeeGoals')),
        isNotEmpty,
      );

      await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
      await _pumpFetches(tester, rounds: 6);
      expect(
        client.calls.where((c) => c.startsWith('listEmployeeGoals')).length,
        greaterThanOrEqualTo(2),
      );
    });

    testWidgets('pause button calls pauseAgent and daemon-down shows error', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const AgentsTab(), client: client);
      await _pumpFetches(tester);

      await tester.tap(find.byTooltip('pause agent').first);
      await _pumpFetches(tester, rounds: 4);
      expect(client.pausedAgents, isNotEmpty);
      await _drainSnackbars(tester);

      final failing = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const AgentsTab(), client: failing);
      await _pumpFetches(tester, rounds: 6);
      expect(find.textContaining('connection refused'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
    });
  });

  // ===================================================================
  // Queue
  // ===================================================================

  group('queue surface', () {
    testWidgets('renders jobs, stats, filters and detail selection', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const QueueTab(), client: client);
      await _pumpFetches(tester);

      expect(find.text('job-qa-1'), findsOneWidget);
      expect(find.text('job-qa-2'), findsOneWidget);
      // The stats band became shared-topbar pills: depth = pending(1) +
      // processing/running(1) = 2, and the completed count rides `done`.
      expect(find.text('RAIL › QUEUE'), findsOneWidget);
      expect(_pillValue(tester, 'depth'), '2');
      expect(_pillValue(tester, 'running'), '1');
      expect(_pillValue(tester, 'pending'), '1');
      expect(_pillValue(tester, 'done'), '10');

      await tester.tap(find.text('job-qa-1'));
      await tester.pump();
      expect(find.text('payload'), findsOneWidget);
      expect(find.textContaining('fixture'), findsOneWidget);

      // Chips moved into the shared filter strip; a filter with no matches
      // says so AND offers the inline escape.
      await tester.tap(find.byKey(const ValueKey('surface-chip-failed')));
      await tester.pump();
      expect(find.text('no jobs match this filter'), findsOneWidget);
      expect(find.text('show all'), findsOneWidget);
    });

    testWidgets('daemon-down error copy is lowercase and explicit', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const QueueTab(), client: client);
      await _pumpFetches(tester);

      // The error moved from a centred label into the surface error band; the
      // provider's message is the whole copy now (no duplicated `error:`
      // prefix), and it still names the failure instead of a blank state.
      final errorTexts = tester
          .widgetList<Text>(find.byType(Text))
          .map((t) => t.data ?? '')
          .where((s) => s.startsWith('failed to load queue'))
          .toList();
      expect(errorTexts, isNotEmpty);
      expect(
        errorTexts.first,
        startsWith('failed to load queue'),
        reason: 'UI copy prefix must be lowercase',
      );
      expect(find.byKey(const ValueKey('queue-error')), findsOneWidget);
    });

    testWidgets('j/k keyboard navigation selects jobs and detail follows', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const QueueTab(), client: client);
      await _pumpFetches(tester);
      expect(find.text('select a job'), findsOneWidget);

      await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
      await tester.pump();
      expect(find.text('select a job'), findsNothing);
      expect(_detailTitle(tester), contains('job-qa-1'));

      await tester.sendKeyEvent(LogicalKeyboardKey.keyJ);
      await tester.pump();
      expect(_detailTitle(tester), contains('job-qa-2'));

      await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
      await tester.pump();
      expect(_detailTitle(tester), contains('job-qa-1'));

      // Enter selects the current cursor row (no-op selection stays valid).
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(_detailTitle(tester), contains('job-qa-1'));
    });
  });

  // ===================================================================
  // Automations
  // ===================================================================

  group('automations surface', () {
    testWidgets('list renders dataset job, filters, search and row actions', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const AutomationsTab(), client: client);
      await _pumpFetches(tester);

      expect(find.text('nightly qa'), findsOneWidget);
      expect(find.textContaining('0 3 * * *'), findsWidgets);
      // The shared topbar carries the mockup's `next run` pill, and each row's
      // next column is humanised (`in 4m` / `paused` / `ended`).
      expect(
        find.byKey(const ValueKey('surface-pill-value-next-run')),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('automation-sched-qa-1-next')),
            )
            .data,
        isNotEmpty,
      );

      // search narrows the list (shared strip field).
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'nomatch',
      );
      await tester.pump();
      expect(find.text('no automations match this filter'), findsOneWidget);
      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'nightly',
      );
      await tester.pump();
      expect(find.text('nightly qa'), findsOneWidget);

      // row actions menu: run now calls runSchedulerJob.
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-sched-qa-1-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('run now'));
      await _pumpFetches(tester, rounds: 5);
      expect(client.runJobs, ['sched-qa-1']);

      // pause calls pauseSchedulerJob.
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('automation-sched-qa-1-actions')),
          matching: find.text('⋯'),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('pause'));
      await _pumpFetches(tester, rounds: 5);
      expect(client.pausedJobs, ['sched-qa-1']);
    });

    testWidgets('daemon-down shows explicit error', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const AutomationsTab(), client: client);
      await _pumpFetches(tester);
      expect(find.textContaining('error:'), findsOneWidget);
    });

    testWidgets('detail page renders rules and records tabs', (tester) async {
      final client = SurfaceSdkClient(ds);
      final job = AutomationJobView.fromJson(
        Map<String, dynamic>.from((ds['scheduler_jobs'] as List).first as Map),
      );
      await pumpSurface(tester, AutomationDetailPage(job: job), client: client);
      await _pumpFetches(tester, rounds: 5);

      expect(find.text('nightly qa'), findsWidgets);
      expect(find.text('schedule'), findsOneWidget);
      expect(find.textContaining('cron:'), findsWidgets);
      expect(find.text('runs'), findsOneWidget);
      expect(client.calls, contains('getSchedulerJob'));

      await tester.tap(find.text('records'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.text('no deliveries yet'), findsOneWidget);
    });
  });

  // ===================================================================
  // Activity
  // ===================================================================

  group('activity surface', () {
    testWidgets('tab composes list + recent + findings + drift', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const ActivityTab(), client: client);
      // The recent panel now fetches on mount (no 2s wait).
      await tester.pump(const Duration(milliseconds: 12));
      await _pumpFetches(tester, rounds: 4);

      expect(find.byType(ActivityList), findsOneWidget);
      expect(find.text('activity'), findsOneWidget);
      // List tile summary from the dataset record, lowercased.
      expect(find.text('qa-chat-long updated'), findsWidgets);
      // Recent panel already populated on first frame (regression: used to
      // wait one 2s poll tick before the first fetch).
      expect(
        find.textContaining('session: qa-chat-long updated'),
        findsWidgets,
      );
      // Findings + drift render.
      expect(find.text('qa fixture finding'), findsOneWidget);
      expect(find.text('qa-agent'), findsOneWidget);
    });

    testWidgets('sort controls are semantic buttons and keyboard operable', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const ActivityList(), client: client);
      await _pumpFetches(tester);

      final semantics = tester.ensureSemantics();
      final byTask = find.bySemanticsLabel(RegExp(r'sort by task'));
      expect(byTask, findsOneWidget);
      semantics.dispose();

      await tester.tap(find.text('by task'));
      await _pumpFetches(tester);
      expect(client.calls, contains('getActivity(task)'));
    });

    testWidgets('daemon-down: every activity panel renders an explicit error', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const ActivityTab(), client: client);
      await tester.pump(const Duration(seconds: 3));
      await _pumpFetches(tester, rounds: 4);

      expect(find.textContaining('error:'), findsWidgets);
      expect(find.textContaining('activity unavailable'), findsOneWidget);
    });
  });

  // ===================================================================
  // Intake
  // ===================================================================

  group('intake surface', () {
    testWidgets('renders the disabled snapshot from the dataset', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const IntakeTab(), client: client);
      await _pumpFetches(tester);

      expect(find.text('intake status'), findsOneWidget);
      expect(find.text('status'), findsOneWidget);
      expect(find.text('intake disabled in mock dataset'), findsOneWidget);
      expect(find.text('refresh'), findsOneWidget);
    });

    testWidgets('daemon-down shows explicit error with retry', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const IntakeTab(), client: client);
      await _pumpFetches(tester);
      expect(find.textContaining('intake error:'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
    });
  });

  // ===================================================================
  // Kanban
  // ===================================================================

  group('kanban surface', () {
    FakeKanbanService boardFake() {
      final tasks = ((ds['tasks'] as List).cast<Map>());
      return FakeKanbanService()
        ..boards = const [KanbanBoard(id: 'qa-board', name: 'qa board')]
        ..columns = const [
          KanbanColumn(
            id: 'c-todo',
            boardId: 'qa-board',
            name: 'todo',
            position: 1,
            wip: 0,
          ),
          KanbanColumn(
            id: 'c-doing',
            boardId: 'qa-board',
            name: 'doing',
            position: 2,
            wip: 2,
          ),
        ]
        ..cards = [
          KanbanCard(
            id: 'k-qa-1',
            boardId: 'qa-board',
            columnId: 'c-todo',
            title: tasks.first['name'].toString(),
          ),
        ]
        ..timeline = [
          KanbanCardEvent(
            id: 'ev-1',
            cardId: 'k-qa-1',
            kind: 'moved',
            actor: 'human',
            body: 'created',
            createdAt: DateTime(2026, 12, 27, 9),
          ),
        ];
    }

    testWidgets('board renders dataset-derived columns/cards and opens detail '
        'sheet with comment', (tester) async {
      final fake = boardFake();
      await pumpWithOverrides(
        tester,
        const KanbanTab(),
        overrides: [kanbanServiceProvider.overrideWith((_) => fake)],
      );
      await _pumpFetches(tester);

      expect(find.text('kanban board'), findsOneWidget);
      expect(find.text('todo (1)'), findsOneWidget);
      expect(find.text('doing (0/2 wip)'), findsOneWidget);
      expect(find.text('verify chat scroll restoration'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('kanban-card-k-qa-1')));
      await tester.pumpAndSettle();
      expect(find.text('timeline'), findsOneWidget);
      expect(find.textContaining('moved by human'), findsOneWidget);

      await tester.enterText(
        find.byKey(const ValueKey('kanban-comment-input')),
        'qa note',
      );
      await tester.tap(find.byKey(const ValueKey('kanban-comment-send')));
      await tester.pumpAndSettle();
      expect(fake.comments, [('k-qa-1', 'qa note')]);
      await tester.pump(const Duration(seconds: 5));
    });

    testWidgets('sidecar connection failure shows the actionable empty state', (
      tester,
    ) async {
      final fake = _OfflineKanbanService();
      await pumpWithOverrides(
        tester,
        const KanbanBoardView(),
        overrides: [kanbanServiceProvider.overrideWith((_) => fake)],
      );
      await _pumpFetches(tester);

      expect(find.text('sidecar not running'), findsOneWidget);
      expect(find.textContaining('sidecar_enabled=true'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('kanban-connection-retry')),
        findsOneWidget,
      );
    });
  });

  // ===================================================================
  // Memory
  // ===================================================================

  group('memory surface', () {
    testWidgets('renders dataset memories and search works; clearing restores '
        'recent list', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const MemoryPanel(), client: client);
      await _pumpFetches(tester);

      expect(find.text('qa fixture memory entry'), findsOneWidget);

      await tester.enterText(find.byType(TextField), 'nomatch');
      await tester.pump(const Duration(milliseconds: 600));
      await _pumpFetches(tester);
      expect(client.memoryQueries, contains('nomatch'));
      expect(find.text('no memories found'), findsOneWidget);

      // Clearing the query returns to the recent browsing list.
      await tester.enterText(find.byType(TextField), '');
      await tester.pump(const Duration(milliseconds: 600));
      await _pumpFetches(tester);
      expect(
        find.text('qa fixture memory entry'),
        findsOneWidget,
        reason: 'clearing the search must restore the recent memories list',
      );
    });

    testWidgets('daemon-down shows explicit error banner', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const MemoryPanel(), client: client);
      await _pumpFetches(tester);
      expect(find.textContaining('connection refused'), findsOneWidget);
    });

    testWidgets('memory review panel lists claims and promote/reject call', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const MemoryReviewPanel(), client: client);
      await _pumpFetches(tester);

      expect(find.text('memory review'), findsOneWidget);
      expect(find.text('qa auto claim fixture'), findsOneWidget);
      expect(find.textContaining('confidence: 0.82'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('promote-claim-claim-qa-1')));
      await _pumpFetches(tester, rounds: 4);
      expect(client.promotedClaims, ['claim-qa-1']);
      await _drainSnackbars(tester);
    });
  });

  // ===================================================================
  // Reflection
  // ===================================================================

  group('reflection surface', () {
    testWidgets('renders proposal, apply/skip call the API, error branch', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const ReflectionPanel(), client: client);
      await _pumpFetches(tester);

      expect(find.text('reflection proposals'), findsOneWidget);
      expect(find.text('remember the qa dataset.md'), findsOneWidget);
      expect(find.text('suggested memory note'), findsOneWidget);

      await tester.tap(find.text('apply'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.appliedProposals, contains('prop-qa-1'));
      await _drainSnackbars(tester);

      final failing = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const ReflectionPanel(), client: failing);
      await _pumpFetches(tester);
      expect(find.text('failed to load proposals'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
    });
  });

  // ===================================================================
  // Changes
  // ===================================================================

  group('changes surface', () {
    testWidgets('pending accept/reject + journal revert wired to the API', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(
        tester,
        const ChangesPanel(sessionId: 'qa-chat-long'),
        client: client,
      );
      await _pumpFetches(tester);

      expect(find.text('changes'), findsOneWidget);
      expect(find.text('/volumes/tmp/qa-project-1/readme.md'), findsOneWidget);
      expect(find.textContaining('old'), findsOneWidget);

      await tester.tap(find.text('accept'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.acceptedChanges, ['chg-qa-1']);
      await _drainSnackbars(tester);

      await tester.tap(find.text('journal'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.text('/volumes/tmp/qa-project-1/readme.md'), findsOneWidget);
      expect(find.textContaining('sha abcdef12'), findsOneWidget);

      await tester.tap(find.text('revert'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.revertedJournal, ['journal-qa-1']);
      await _drainSnackbars(tester);
    });

    testWidgets('daemon-down shows error banner with retry', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(
        tester,
        const ChangesPanel(sessionId: 'qa-chat-long'),
        client: client,
      );
      await _pumpFetches(tester);
      expect(find.textContaining('connection refused'), findsOneWidget);
      expect(find.byTooltip('retry'), findsWidgets);
    });
  });

  // ===================================================================
  // Prompts
  // ===================================================================

  group('prompts surface', () {
    testWidgets('list + detail + validate/copy/delete actions', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const PromptPanel(), client: client);
      await _pumpFetches(tester);

      expect(find.text('prompts'), findsOneWidget);
      expect(find.text('qa-prompt'), findsOneWidget);
      expect(find.text('project'), findsOneWidget);

      await tester.tap(find.text('qa-prompt'));
      await tester.pumpAndSettle();
      expect(find.text('you are the qa fixture prompt'), findsOneWidget);

      await tester.tap(find.text('validate'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.validatedPrompts, ['qa-prompt']);
      await _drainSnackbars(tester);

      await tester.tap(find.text('copy to override'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.putPrompts, ['qa-prompt']);
      await _drainSnackbars(tester);

      await tester.tap(find.text('delete override'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.deletedPrompts, ['qa-prompt']);
      await _drainSnackbars(tester);
    });

    testWidgets('daemon-down shows explicit error with retry', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const PromptPanel(), client: client);
      await _pumpFetches(tester);
      expect(find.text('failed to load prompts'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
    });
  });

  // ===================================================================
  // Calendar
  // ===================================================================

  group('calendar surface', () {
    testWidgets('renders dataset event and creates a new event', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const CalendarPanel(), client: client);
      await _pumpFetches(tester);

      expect(find.text('calendar'), findsOneWidget);
      expect(find.text('qa review'), findsOneWidget);

      await tester.tap(find.byTooltip('create event'));
      await tester.pumpAndSettle();
      expect(find.text('create event'), findsOneWidget);

      await tester.enterText(find.byType(TextField).first, 'qa follow-up');
      await tester.tap(find.widgetWithText(ElevatedButton, 'create'));
      await _pumpFetches(tester, rounds: 5);
      await tester.pumpAndSettle();

      expect(client.createdEvents, hasLength(1));
      expect(client.createdEvents.single['summary'], 'qa follow-up');
      await _drainSnackbars(tester);
    });

    testWidgets('empty summary create shows validation feedback, no API call', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const CalendarPanel(), client: client);
      await _pumpFetches(tester);

      await tester.tap(find.byTooltip('create event'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(ElevatedButton, 'create'));
      await tester.pumpAndSettle();

      expect(client.createdEvents, isEmpty);
      expect(find.text('enter a summary'), findsOneWidget);
      expect(
        find.byType(AlertDialog),
        findsOneWidget,
        reason: 'blank create must not silently dismiss the dialog',
      );
    });

    testWidgets('daemon-down shows error banner', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const CalendarPanel(), client: client);
      await _pumpFetches(tester);
      expect(find.textContaining('connection refused'), findsOneWidget);
    });
  });

  // ===================================================================
  // Metrics
  // ===================================================================

  group('metrics surface', () {
    testWidgets('renders live tiles, grades and refreshes via API', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const MetricsPanel(), client: client);
      await _pumpFetches(tester, rounds: 5);

      expect(find.text('metrics'), findsOneWidget);
      expect(find.text('active agents'), findsOneWidget);
      expect(find.text('queue depth'), findsOneWidget);
      expect(find.text('live'), findsOneWidget);
      expect(find.text('grades by model'), findsOneWidget);
      expect(find.text('qa-local/qa-model-1'), findsWidgets);

      final before = client.calls.where((c) => c == 'getLiveMetrics').length;
      await tester.tap(find.byTooltip('refresh metrics'));
      await _pumpFetches(tester, rounds: 5);
      expect(
        client.calls.where((c) => c == 'getLiveMetrics').length,
        greaterThan(before),
      );
    });

    testWidgets('daemon-down shows explicit error state', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const MetricsPanel(), client: client);
      await _pumpFetches(tester, rounds: 5);
      expect(find.textContaining('failed to load metrics'), findsOneWidget);
    });
  });

  // ===================================================================
  // Search
  // ===================================================================

  group('search surface', () {
    testWidgets('semantic search renders grouped dataset results; keyword '
        'toggle re-queries; clear resets', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const SearchPanel(), client: client);

      expect(find.text('search'), findsOneWidget);
      expect(
        find.text('search across sessions, tasks, memories, and plans'),
        findsOneWidget,
      );

      await tester.enterText(find.byType(TextField), 'qa');
      await tester.pump(const Duration(milliseconds: 350));
      await _pumpFetches(tester, rounds: 4);

      expect(client.searchedQueries, contains('semantic:qa'));
      expect(find.text('sessions'), findsWidgets);
      expect(find.text('long transcript'), findsOneWidget);

      // Keyword toggle re-runs the search through the keyword endpoint.
      await tester.tap(find.byType(Switch));
      await _pumpFetches(tester, rounds: 4);
      expect(client.searchedQueries, contains('keyword:qa'));

      // Clear resets to the empty prompt.
      await tester.tap(find.byTooltip('clear search'));
      await _pumpFetches(tester, rounds: 2);
      expect(
        find.text('search across sessions, tasks, memories, and plans'),
        findsOneWidget,
      );
    });

    testWidgets('daemon-down shows explicit error state', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const SearchPanel(), client: client);
      await tester.enterText(find.byType(TextField), 'qa');
      await tester.pump(const Duration(milliseconds: 350));
      await _pumpFetches(tester, rounds: 4);
      expect(find.textContaining('connection refused'), findsOneWidget);
    });
  });

  // ===================================================================
  // Skills
  // ===================================================================

  group('skills surface', () {
    testWidgets('lists enabled skills, shows form and executes with params', (
      tester,
    ) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const SkillPanel(), client: client);
      await _pumpFetches(tester);

      expect(find.text('skills'), findsOneWidget);
      expect(find.text('qa skill one'), findsOneWidget);
      expect(find.text('first mock skill'), findsOneWidget);
      // Disabled skill is filtered out of the runnable list.
      expect(find.text('qa skill two'), findsNothing);

      await tester.tap(find.text('qa skill one'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.calls, contains('getSkillUiRaw'));
      expect(find.text('repo *'), findsOneWidget);
      expect(find.text('dry run *'), findsNothing);

      await tester.tap(find.text('execute'));
      await _pumpFetches(tester, rounds: 4);
      expect(client.executedSkills, hasLength(1));
      expect(client.executedSkills.single['slug'], 'qa-skill-one');
      expect(client.executedSkills.single['params'], {
        'repo': 'meept',
        'dry_run': false,
      });
      expect(find.text('skill executed ok'), findsOneWidget);
    });

    testWidgets('daemon-down shows explicit error with retry', (tester) async {
      final client = SurfaceSdkClient(ds, fail: true);
      await pumpSurface(tester, const SkillPanel(), client: client);
      await _pumpFetches(tester);
      expect(find.text('failed to load skills'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
    });
  });

  // ===================================================================
  // Projects / branches
  // ===================================================================

  group('branches surface', () {
    testWidgets('resolves the active project asynchronously and lists '
        'branches; checkout confirm calls the API', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const BranchesPanel(), client: client);
      await _pumpFetches(tester, rounds: 6);

      expect(client.calls, contains('listProjects'));
      expect(
        find.text('main'),
        findsWidgets,
        reason:
            'the panel must wait for the active-project future instead of '
            'reading a null valueOrNull on first build',
      );
      expect(find.text('feature/qa'), findsOneWidget);

      await tester.tap(find.text('feature/qa'));
      await tester.pumpAndSettle();
      expect(find.text('checkout branch'), findsOneWidget);
      await tester.tap(find.widgetWithText(ElevatedButton, 'checkout'));
      await _pumpFetches(tester, rounds: 5);
      expect(client.checkedOutBranches, ['qa-project-1:feature/qa']);
      await _drainSnackbars(tester);
    });

    testWidgets('no registered project shows a clear message', (tester) async {
      final client = _NoProjectsClient(ds);
      await pumpSurface(tester, const BranchesPanel(), client: client);
      await _pumpFetches(tester, rounds: 5);
      expect(
        find.textContaining('no active project registered'),
        findsOneWidget,
      );
    });

    testWidgets('branch fetch failure renders the error state with retry', (
      tester,
    ) async {
      final client = _BranchesFailingClient(ds);
      await pumpSurface(tester, const BranchesPanel(), client: client);
      await _pumpFetches(tester, rounds: 6);
      expect(find.textContaining('branches fetch failed'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
    });
  });

  // ===================================================================
  // Voice (lightweight smoke; voice_page_test covers the deep flows)
  // ===================================================================

  group('voice surface', () {
    testWidgets('renders live calls and end button calls voice.local.end', (
      tester,
    ) async {
      final service = _FakeVoiceService(
        rows: const [
          VoiceSessionRow(
            callId: 'qa-call-1',
            employeeId: 'emp-companion',
            targetDisplay: 'local:desk',
            target: 'desk',
            sinceRfc3339: '2026-12-27T09:00:00Z',
            leg: 'local',
          ),
        ],
      );
      final client = SurfaceSdkClient(ds);
      await pumpWithOverrides(
        tester,
        const VoicePage(),
        overrides: [
          sdkClientProvider.overrideWith((_) => client),
          websocketProvider.overrideWith((_) => stubWebSocketOverrideValue()),
          voiceProvider.overrideWith(
            (ref) => VoicePageNotifier(
              voiceService: service,
              employeeLister: () async => ((ds['employees'] as List).cast()),
            ),
          ),
        ],
      );
      // The page bootstraps on a 1s first tick.
      await tester.pump(const Duration(seconds: 2));
      await _pumpFetches(tester, rounds: 4);

      expect(find.text('voice'), findsOneWidget);
      expect(
        find.textContaining('emp-companion -> local:desk'),
        findsOneWidget,
      );
      expect(find.text('end'), findsOneWidget);

      await tester.tap(find.text('end'));
      await _pumpFetches(tester, rounds: 4);
      expect(service.ended, ['qa-call-1']);
      // Dispose the tree so the 2s poll timer is cancelled before teardown.
      await tester.pumpWidget(const SizedBox());
    });
  });

  // ===================================================================
  // Pairing (light smoke; pairing_gate_test covers the full flow)
  // ===================================================================

  group('pairing surface', () {
    testWidgets('renders the gate and validates an empty code', (tester) async {
      await pumpWithOverrides(
        tester,
        PairingGate(onPaired: () {}),
        overrides: const [],
      );
      expect(find.text('pair with daemon'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'pair'));
      await tester.pump();
      expect(find.text('enter the pairing code'), findsOneWidget);
    });
  });

  // ===================================================================
  // Overwatch (route + smoke; overwatch e2e covers board/attention)
  // ===================================================================

  group('overwatch surface', () {
    testWidgets('tab shell renders header and board container', (tester) async {
      final client = SurfaceSdkClient(ds);
      await pumpSurface(tester, const OverwatchTab(), client: client);
      // Overwatch polls through raw dio; the fake SDK client cannot serve
      // dio paths, so the poll fails and the stale/empty state must render
      // without crashing (best-effort contract).
      await tester.pump(const Duration(seconds: 2));
      expect(find.byKey(const ValueKey('overwatch-tab')), findsOneWidget);
      expect(find.text('overwatch'), findsOneWidget);
      expect(find.byKey(const ValueKey('overwatch-refresh')), findsOneWidget);
      await tester.pumpWidget(const SizedBox());
    });
  });

  // ===================================================================
  // Palette + copy compliance guards (owned feature surfaces)
  // ===================================================================

  group('owned-surface static guards', () {
    List<File> ownedFeatureFiles() {
      var dir = Directory.current;
      for (var i = 0; i < 6; i++) {
        final candidate = Directory(
          '${dir.path}${Platform.pathSeparator}lib'
          '${Platform.pathSeparator}features',
        );
        if (candidate.existsSync()) {
          const owned = [
            'plans',
            'tasks',
            'agents',
            'overwatch',
            'queue',
            'automations',
            'activity',
            'intake',
            'kanban',
            'memory',
            'reflection',
            'changes',
            'prompts',
            'calendar',
            'metrics',
            'search',
            'skills',
            'voice',
            'projects',
            'pairing',
          ];
          final out = <File>[];
          for (final name in owned) {
            final d = Directory(
              '${candidate.path}${Platform.pathSeparator}$name',
            );
            if (!d.existsSync()) continue;
            for (final e in d.listSync(recursive: true)) {
              if (e is File && e.path.endsWith('.dart')) out.add(e);
            }
          }
          return out;
        }
        dir = dir.parent;
      }
      throw StateError('lib/features not found');
    }

    test(
      'no raw Material Colors.* or literal hex in owned feature surfaces',
      () {
        // CyberpunkColors/OverwatchColors are the sanctioned palettes; raw
        // Material color constants are not. The repo's no-hex gate only scans
        // Color(0x literals, so this guard also catches `Colors.orange` etc.
        final rawMaterial = RegExp(
          r'(?<![A-Za-z_.])Colors\.[A-Za-z]+|Color\(0x[0-9a-fA-F]+\)',
        );
        final offenders = <String>[];
        for (final file in ownedFeatureFiles()) {
          final lines = file.readAsLinesSync();
          for (var i = 0; i < lines.length; i++) {
            final line = lines[i];
            if (line.trimLeft().startsWith('//')) continue;
            if (rawMaterial.hasMatch(line)) {
              offenders.add('${file.path}:${i + 1}: ${line.trim()}');
            }
          }
        }
        expect(
          offenders,
          isEmpty,
          reason:
              'use CyberpunkColors / OverwatchColors palette roles instead of '
              'raw Material colors:\n${offenders.join('\n')}',
        );
      },
    );
  });
}

// ---------------------------------------------------------------------------
// Local test doubles
// ---------------------------------------------------------------------------

class _OfflineKanbanService extends FakeKanbanService {
  @override
  Future<List<KanbanBoard>> listBoards() async {
    throw const KanbanConnectionException('connection refused');
  }
}

class _NoProjectsClient extends SurfaceSdkClient {
  _NoProjectsClient(super.ds);

  @override
  Future<List<Map<String, dynamic>>> listProjects() async {
    calls.add('listProjects');
    return const [];
  }
}

class _BranchesFailingClient extends SurfaceSdkClient {
  _BranchesFailingClient(super.ds);

  @override
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async {
    calls.add('listBranches');
    throw SdkApiException(message: 'branches fetch failed', statusCode: 500);
  }
}

class _FakeVoiceService implements VoiceServiceContract {
  _FakeVoiceService({this.rows = const []});

  final List<VoiceSessionRow> rows;
  final List<String> ended = [];

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async =>
      const VoiceLocalOpenResult(
        callId: 'qa-call-open',
        inPath: '',
        outPath: '',
        sessionId: 'qa-session',
      );

  @override
  Future<bool> end(String callId) async {
    ended.add(callId);
    return true;
  }

  @override
  Future<List<VoiceSessionRow>> status() async => rows;

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async => VoiceLocalEventsResult(
    callId: callId,
    events: const [],
    cursor: 0,
    found: true,
  );

  @override
  Future<String> mainConfigRaw() async => '{}';
}

/// The stub websocket instance used by the voice override (helper because
/// stubWebSocketOverride returns an Override, not the instance).
WebSocketService stubWebSocketOverrideValue() {
  return _VoiceStubWebSocket();
}

class _VoiceStubWebSocket extends WebSocketService {
  _VoiceStubWebSocket() : super(host: '127.0.0.1', port: 18081);

  @override
  Future<void> connect({String? path}) async {}

  @override
  Future<void> disconnect() async {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;

  @override
  Stream<Map<String, dynamic>> subscribeToAgentProgress(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToExecutionResults() =>
      const Stream.empty();
}

/// The value rendered inside one shared-topbar pill, or null when absent.
///
/// The queue's stats band became pills in the surface-kit rebuild, so the QA
/// assertions scope each number to its own pill key instead of matching a
/// bare `find.text('1')` page-wide.
String? _pillValue(WidgetTester tester, String slug) {
  final finder = find.byKey(ValueKey('surface-pill-value-$slug'));
  if (finder.evaluate().isEmpty) return null;
  return tester.widget<Text>(finder).data;
}

/// The selected job's detail title (`<id> · <kind>`), or '' when the detail
/// pane is showing its empty state.
String _detailTitle(WidgetTester tester) {
  final finder = find.byKey(const ValueKey('queue-detail-title'));
  if (finder.evaluate().isEmpty) return '';
  return tester.widget<Text>(finder).data ?? '';
}
