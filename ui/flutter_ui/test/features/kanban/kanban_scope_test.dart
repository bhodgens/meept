// Unit pins for the kanban surface's PROJECT SCOPING rules.
//
// These are pure functions on purpose: the scoping decision is the part of
// the surface that must stay honest, so it is pinned without a widget tree.
// The contract under test (kanban_scope.dart, and the file:line evidence in
// its header):
//   * the kanban wire carries NO project on a board or a card, so a card is
//     attributed only through `card.planId` -> the plans catalog's
//     `project_id`;
//   * a card attributed to ANOTHER project and a card with NO attribution are
//     different facts, counted separately and never merged into "filtered";
//   * when the catalog is unknown the scope is NOT enforced (every card stays
//     visible) — an unreadable catalog must not empty the board;
//   * the search is applied after the scope, so the hidden counts describe the
//     scope alone.
//   * (H1) the attribution catalog is the WHOLE catalog, not one page: a
//     workspace with more plans than a single page still resolves every
//     plan-backed card, and a genuinely bounded catalog says so in words;
//   * (M10) the board follows the app-wide top-bar project by default, the
//     surface's own selector overrides it, and CLEARING that selector falls
//     back to the app-wide project — never silently to "all projects".

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_scope.dart';
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/providers.dart'
    show
        ProjectScope,
        activeProjectProvider,
        projectScopeProvider,
        sdkClientProvider;

import '../../support/hermetic_sdk_client.dart';

KanbanCard _card(
  String id, {
  String title = 'a card',
  String planId = '',
  String goalId = '',
  String employeeId = '',
  String refKind = '',
  String refId = '',
  List<String> labels = const [],
  String columnId = 'c-todo',
}) => KanbanCard(
  id: id,
  boardId: 'b1',
  columnId: columnId,
  title: title,
  ref: KanbanWorkRef(kind: refKind, id: refId),
  labels: labels,
  goalId: goalId,
  employeeId: employeeId,
  planId: planId,
);

const _catalog = <String, String>{'plan-a': 'p1', 'plan-b': 'p2'};

/// A plans serving stub that behaves like `GET /api/v1/plans`
/// (`internal/comm/http/api_handlers.go:3743`): it honours `project_id` and
/// `limit`, and — exactly like the daemon — NEVER returns more than `limit`
/// rows. No offset cursor exists on the wire, so a caller that asks for one
/// page and stops gets one page.
class _CatalogClient extends HermeticSdkClient {
  _CatalogClient({required this.plans, required this.projects})
    : super(host: 'localhost', port: 65432);

  /// `{'id': ..., 'project_id': ...}` in daemon order (newest updated first).
  final List<Map<String, dynamic>> plans;
  final List<String> projects;

  /// Every `limit` the surface asked for, in order (the fetch width is part of
  /// the contract: a page nobody asked to be wide enough is how H1 happened).
  final List<int> planLimits = <int>[];
  final List<String?> planProjectIds = <String?>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    for (final id in projects)
      {'id': id, 'name': id, 'mode': 'git', 'status': 'active'},
  ];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    planLimits.add(limit);
    planProjectIds.add(projectId);
    final matching = projectId == null
        ? plans
        : plans.where((p) => p['project_id'] == projectId).toList();
    return matching.take(limit).toList();
  }
}

/// The live shape that broke H1: 480 plans across two projects, alternating so
/// a page cut removes plans from BOTH projects (the measured symptom: 129 of
/// 329 plan-backed cards labelled `unattributed`).
List<Map<String, dynamic>> _planRows(
  int count, {
  List<String> projects = const ['p1', 'p2'],
}) => [
  for (var i = 0; i < count; i++)
    {
      'id': 'plan-$i',
      'project_id': projects[i % projects.length],
      'title': 'plan $i',
    },
];

ProviderContainer _container(_CatalogClient client) {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  return container;
}

void main() {
  group('attribution edge (card.planId -> plan.project_id)', () {
    test('a card with a known plan resolves to that plan\'s project', () {
      expect(kanbanCardProject(_card('k', planId: 'plan-a'), _catalog), 'p1');
      expect(kanbanCardProject(_card('k', planId: 'plan-b'), _catalog), 'p2');
    });

    test('a card with no plan is unattributable, never guessed', () {
      expect(kanbanCardProject(_card('k'), _catalog), isNull);
    });

    test('a plan outside the catalog page is unattributable', () {
      expect(
        kanbanCardProject(_card('k', planId: 'plan-not-in-page'), _catalog),
        isNull,
      );
    });
  });

  group('scopeKanbanCards', () {
    final cards = [
      _card('k1', title: 'alpha work', planId: 'plan-a'),
      _card('k2', title: 'beta work', planId: 'plan-b'),
      _card('k3', title: 'manual errand'),
    ];

    test('all projects (null scope) shows every card and hides nothing', () {
      final scoped = scopeKanbanCards(
        cards: cards,
        projectId: null,
        planProjects: _catalog,
        attributionKnown: true,
        query: '',
      );
      expect(scoped.visible.map((c) => c.id), ['k1', 'k2', 'k3']);
      expect(scoped.hidden, 0);
      expect(scoped.projectApplied, isFalse);
      expect(kanbanScopeNote(scoped), isNull);
    });

    test('a project keeps its own cards and SPLITS the hidden ones', () {
      final scoped = scopeKanbanCards(
        cards: cards,
        projectId: 'p1',
        planProjects: _catalog,
        attributionKnown: true,
        query: '',
      );
      expect(scoped.visible.map((c) => c.id), ['k1']);
      expect(scoped.outsideProject, 1, reason: 'k2 belongs to another project');
      expect(
        scoped.unattributed,
        1,
        reason: 'k3 has no plan, so it cannot be placed in ANY project',
      );
      expect(scoped.projectApplied, isTrue);
      expect(
        kanbanScopeNote(scoped),
        'hiding 2 cards: 1 in other project, 1 unattributed',
      );
    });

    test('an unknown catalog leaves the board whole and says so', () {
      // The plans read failed (or has not landed): filtering on an empty
      // catalog would hide every plan-carrying card and claim a scope the
      // surface cannot apply.
      final scoped = scopeKanbanCards(
        cards: cards,
        projectId: 'p1',
        planProjects: const <String, String>{},
        attributionKnown: false,
        query: '',
      );
      expect(scoped.visible.map((c) => c.id), ['k1', 'k2', 'k3']);
      expect(scoped.projectApplied, isFalse);
      expect(scoped.hidden, 0);
    });

    test('the search applies AFTER the scope, so counts do not move', () {
      final scoped = scopeKanbanCards(
        cards: cards,
        projectId: 'p1',
        planProjects: _catalog,
        attributionKnown: true,
        query: 'zzz-no-match',
      );
      expect(scoped.visible, isEmpty);
      // The hidden accounting still describes the SCOPE alone.
      expect(scoped.outsideProject, 1);
      expect(scoped.unattributed, 1);
    });

    test('a scope that matches nothing counts every card as hidden', () {
      final scoped = scopeKanbanCards(
        cards: cards,
        projectId: 'p-none',
        planProjects: _catalog,
        attributionKnown: true,
        query: '',
      );
      expect(scoped.visible, isEmpty);
      expect(scoped.outsideProject, 2);
      expect(scoped.unattributed, 1);
      expect(
        kanbanScopeNote(scoped),
        'hiding 3 cards: 2 in other projects, 1 unattributed',
      );
    });

    test('a single hidden card reads in the singular', () {
      final scoped = scopeKanbanCards(
        cards: [_card('k1', planId: 'plan-b')],
        projectId: 'p1',
        planProjects: _catalog,
        attributionKnown: true,
        query: '',
      );
      expect(kanbanScopeNote(scoped), 'hiding 1 card: 1 in other project');
    });
  });

  group('the attribution catalog is the WHOLE catalog (H1)', () {
    test(
      'every plan-backed card resolves with more plans than one page',
      () async {
        // 260 plans across two projects: 60 more than the 200-row page that
        // shipped, and enough that a page cut removes plans from BOTH projects.
        final client = _CatalogClient(
          plans: _planRows(260),
          projects: const ['p1', 'p2'],
        );
        final container = _container(client);
        final attribution = await container.read(
          kanbanPlanProjectProvider.future,
        );

        // The board the operator sees: one card per plan, scoped to p1.
        final cards = [
          for (var i = 0; i < 260; i++) _card('k$i', planId: 'plan-$i'),
        ];
        final scoped = scopeKanbanCards(
          cards: cards,
          projectId: 'p1',
          planProjects: attribution.planProjects,
          attributionKnown: true,
          query: '',
        );
        expect(
          attribution.exhaustive,
          isTrue,
          reason: 'the catalog was drained, so nothing is missing from it',
        );
        expect(
          scoped.unattributed,
          0,
          reason:
              'a plan-backed card is never "unattributed" when its plan '
              'exists in the catalog',
        );
        expect(scoped.visible, hasLength(130));
        expect(scoped.outsideProject, 130);
        expect(attribution.planCount, 260);
        for (var i = 0; i < 260; i++) {
          expect(
            attribution.planProjects['plan-$i'],
            isNotNull,
            reason: 'plan-$i must be attributed, not left to look unowned',
          );
        }
      },
    );

    test('a catalog past the server maximum is drained by project', () async {
      // The daemon caps `limit` at 1000 (`parseIntParam(..., 1, 1000)`), so a
      // 1200-plan workspace cannot come back in one page. The wire has no
      // offset, so the tail must be reached per project.
      final client = _CatalogClient(
        plans: _planRows(1200),
        projects: const ['p1', 'p2'],
      );
      final container = _container(client);
      final attribution = await container.read(
        kanbanPlanProjectProvider.future,
      );

      expect(kPlanCatalogPageSize, 1000);
      expect(client.planLimits.first, kPlanCatalogPageSize);
      expect(
        attribution.exhaustive,
        isTrue,
        reason: '600 plans per project is inside one project page',
      );
      expect(attribution.planProjects, hasLength(1200));
      expect(attribution.planProjects['plan-1199'], isNotNull);

      final scoped = scopeKanbanCards(
        cards: [for (var i = 0; i < 1200; i++) _card('k$i', planId: 'plan-$i')],
        projectId: 'p2',
        planProjects: attribution.planProjects,
        attributionKnown: true,
        query: '',
      );
      expect(scoped.unattributed, 0);
      expect(scoped.visible, hasLength(600));
    });

    test(
      'a genuinely bounded catalog says so instead of inventing "unattributed"',
      () async {
        // One project holds more plans than even a per-project page can return:
        // the read is honestly incomplete and the surface states the limit.
        final client = _CatalogClient(
          plans: _planRows(1500, projects: const ['p1']),
          projects: const ['p1'],
        );
        final container = _container(client);
        final attribution = await container.read(
          kanbanPlanProjectProvider.future,
        );

        expect(attribution.exhaustive, isFalse);
        expect(attribution.limitation, 'catalog limited to 1000 plans');
        final note = kanbanScopeNote(
          const KanbanScopedCards(visible: [], projectApplied: true),
          scope: const KanbanEffectiveScope(
            projectId: 'p1',
            source: KanbanScopeSource.appWide,
          ),
          projectName: 'alpha project',
          catalogNote: attribution.limitation,
        );
        expect(
          note,
          'scoped to alpha project (from the top bar) · catalog limited to 1000 plans',
        );
      },
    );
  });

  group('app-wide precedence (M10)', () {
    test('no override: the board follows the app-wide project', () {
      expect(
        resolveKanbanScope(local: null, appWideProjectId: 'p-app'),
        const KanbanEffectiveScope(
          projectId: 'p-app',
          source: KanbanScopeSource.appWide,
        ),
      );
    });

    test('the surface override wins over the app-wide project', () {
      expect(
        resolveKanbanScope(local: 'p-local', appWideProjectId: 'p-app'),
        const KanbanEffectiveScope(
          projectId: 'p-local',
          source: KanbanScopeSource.local,
        ),
      );
    });

    test(
      'clearing the override falls back to the app-wide project, never "all"',
      () {
        final cleared = resolveKanbanScope(
          local: null,
          appWideProjectId: 'p-app',
        );
        expect(cleared.projectId, 'p-app');
        expect(cleared.source, KanbanScopeSource.appWide);
        expect(cleared.hasProject, isTrue);
      },
    );

    test(
      'an explicit all-projects override is a local choice, not "cleared"',
      () {
        expect(
          resolveKanbanScope(
            local: kanbanAllProjectsScope,
            appWideProjectId: 'p-app',
          ),
          const KanbanEffectiveScope(
            projectId: null,
            source: KanbanScopeSource.local,
          ),
        );
      },
    );

    test('nothing scoped anywhere: all projects', () {
      expect(
        resolveKanbanScope(local: null, appWideProjectId: null),
        kanbanScopeAll,
      );
    });

    test('the note names WHICH control is in force', () {
      const scoped = KanbanScopedCards(visible: [], projectApplied: true);
      expect(
        kanbanScopeNote(
          scoped,
          scope: const KanbanEffectiveScope(
            projectId: 'p1',
            source: KanbanScopeSource.appWide,
          ),
          projectName: 'Alpha Project',
        ),
        'scoped to alpha project (from the top bar)',
      );
      expect(
        kanbanScopeNote(
          scoped,
          scope: const KanbanEffectiveScope(
            projectId: 'p1',
            source: KanbanScopeSource.local,
          ),
          projectName: 'Alpha Project',
        ),
        'scoped to alpha project (chosen here)',
      );
      // All projects: nothing is scoped, so the band says nothing.
      expect(kanbanScopeNote(scoped), isNull);
    });

    test('the provider follows activeProjectProvider both ways', () {
      final client = _CatalogClient(
        plans: _planRows(4),
        projects: const ['p1', 'p2'],
      );
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWithValue(client)],
      );
      addTearDown(container.dispose);

      // Nothing picked anywhere: all projects.
      expect(container.read(kanbanEffectiveScopeProvider), kanbanScopeAll);

      // The top bar picks a project: the board follows it.
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'p-app',
        name: 'alpha project',
      );
      expect(
        container.read(kanbanEffectiveScopeProvider),
        const KanbanEffectiveScope(
          projectId: 'p-app',
          source: KanbanScopeSource.appWide,
        ),
      );

      // The surface overrides it...
      container.read(kanbanProjectScopeProvider.notifier).state = 'p2';
      expect(
        container.read(kanbanEffectiveScopeProvider),
        const KanbanEffectiveScope(
          projectId: 'p2',
          source: KanbanScopeSource.local,
        ),
      );

      // ...and CLEARING the override returns to the top bar's project, not to
      // "all projects" (the bug this pins).
      container.read(kanbanProjectScopeProvider.notifier).state = null;
      expect(
        container.read(kanbanEffectiveScopeProvider),
        const KanbanEffectiveScope(
          projectId: 'p-app',
          source: KanbanScopeSource.appWide,
        ),
      );

      // The app-wide "all projects" toggle still wins when the surface has no
      // override of its own.
      container.read(projectScopeProvider.notifier).state = ProjectScope.global;
      expect(container.read(kanbanEffectiveScopeProvider), kanbanScopeAll);
    });
  });

  group('kanbanCardMatches (the search fields)', () {
    final card = _card(
      'k1',
      title: 'Tune the Ignition',
      planId: 'plan-a',
      goalId: 'goal-9',
      employeeId: 'emp-7',
      refKind: 'job',
      refId: 'job-42',
      labels: const ['Engine'],
    );

    test('an empty query matches every card', () {
      expect(kanbanCardMatches(card, ''), isTrue);
      expect(kanbanCardMatches(card, '   '), isTrue);
    });

    test('title / ref / employee / provenance / labels are searched', () {
      expect(kanbanCardMatches(card, 'ignition'), isTrue, reason: 'title');
      expect(kanbanCardMatches(card, 'job-42'), isTrue, reason: 'ref id');
      expect(kanbanCardMatches(card, 'emp-7'), isTrue, reason: 'employee');
      expect(kanbanCardMatches(card, 'goal-9'), isTrue, reason: 'goal id');
      expect(kanbanCardMatches(card, 'plan-a'), isTrue, reason: 'plan id');
      expect(kanbanCardMatches(card, 'engine'), isTrue, reason: 'label');
    });

    test('the match is case-insensitive and does not match nothing', () {
      expect(kanbanCardMatches(card, 'IGNITION'), isTrue);
      expect(kanbanCardMatches(card, 'no-such-thing'), isFalse);
    });
  });
}
