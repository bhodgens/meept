// Widget tests for the KANBAN SURFACE (plan tree kanban-board 05/05 +
// surface-kit pass). The surface is `KanbanTab` — topbar (`RAIL › KANBAN` /
// `board` / one pill per column), the shared filter strip (board chips,
// search, PROJECT selector) and the board body (`KanbanBoardView`, which is
// now presentational).
//
// The provider seam (kanbanServiceProvider) is overridden with
// FakeKanbanService — no network, no socket, no dart:io. The projects
// catalog and the plan→project attribution map are overridden at their
// providers so each case scripts exactly what the surface can know.
//
// Covers: column + card rendering with the TUI wip legend, tap-to-move args,
// C10 lease / WIP / forbidden snackbars, the snackbar takeover affordance
// passing the intended target column, card detail (timeline oldest-first +
// comment), the debounced single reload for a burst of boardEvents frames,
// and the project-scoping pins: a project narrows and restores, the scope
// survives a board refresh, the empty state's escape clears BOTH the scope
// and the search, the sheet opens from a filtered card, and every state on
// the surface carries words (never colour alone).

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/kanban/board_view.dart';
import 'package:meept_ui/features/kanban/kanban_errors.dart';
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart';
import 'package:meept_ui/features/kanban/kanban_scope.dart';
import 'package:meept_ui/features/kanban/kanban_tab.dart';
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/providers.dart'
    show activeProjectProvider, projectsListProvider;
import 'package:meept_ui/widgets/command_menu.dart';

import 'fake_kanban_service.dart';

const _todo = KanbanColumn(
  id: 'c-todo',
  boardId: 'b1',
  name: 'Todo',
  position: 0,
  wip: 0,
);
const _doing = KanbanColumn(
  id: 'c-doing',
  boardId: 'b1',
  name: 'Doing',
  position: 1,
  wip: 2,
);
const _done = KanbanColumn(
  id: 'c-done',
  boardId: 'b1',
  name: 'Done',
  position: 2,
  wip: 0,
);

/// The projects catalog the drawer / plans surface reads (overridden at
/// [projectsListProvider]): two real projects.
const _projects = <Project>[
  Project(id: 'p1', name: 'alpha project'),
  Project(id: 'p2', name: 'beta project'),
];

/// The plan→project attribution the surface derives its scope from. The
/// kanban wire has NO project field (see kanban_scope.dart), so this map —
/// `card.planId` → `Plan.project_id` — is the only real edge.
const _planProjects = <String, String>{'plan-a': 'p1', 'plan-b': 'p2'};

const _attribution = PlanAttribution(
  planProjects: _planProjects,
  planCount: 2,
  exhaustive: true,
);

KanbanCard _card(
  String id,
  String columnId, {
  String title = 'tune the engine',
  String employeeId = '',
  List<String> labels = const [],
  String refKind = '',
  String planId = '',
  int order = 0,
}) => KanbanCard(
  id: id,
  boardId: 'b1',
  columnId: columnId,
  title: title,
  ref: refKind.isEmpty
      ? const KanbanWorkRef()
      : KanbanWorkRef(kind: refKind, id: 'r-$id'),
  labels: labels,
  employeeId: employeeId,
  planId: planId,
  order: order,
);

Widget _host(
  FakeKanbanService service, {
  List<Project> projects = _projects,
  PlanAttribution attribution = _attribution,
  String? appWideProject,
}) => ProviderScope(
  overrides: [
    kanbanServiceProvider.overrideWithValue(service),
    projectsListProvider.overrideWith((ref) async => projects),
    kanbanPlanProjectProvider.overrideWith((ref) async => attribution),
    // The app-wide (top-bar) project the board follows by default. `null` is
    // the shell's "all projects" — the board then hides nothing.
    activeProjectProvider.overrideWith(
      (ref) => appWideProject == null
          ? null
          : Project(id: appWideProject, name: appWideProject),
    ),
  ],
  child: const MaterialApp(home: Scaffold(body: KanbanTab())),
);

/// Pump the surface until the initial load settles (fake futures are
/// microtask-immediate, but the surface chains listBoards → listColumns →
/// listCards, and _refresh awaits them).
Future<void> _pumpBoard(WidgetTester tester) async {
  await tester.pumpAndSettle();
}

/// Pick the app-wide (top-bar) project: the ONLY scope control the board
/// follows (B-17). `null` is the shell's "all projects".
Future<void> _setAppWide(WidgetTester tester, String? id) async {
  final container = ProviderScope.containerOf(
    tester.element(find.byType(KanbanTab)),
  );
  container.read(activeProjectProvider.notifier).state = id == null
      ? null
      : Project(id: id, name: id);
  await tester.pumpAndSettle();
}

/// One row of the OPEN move menu. The filter strip's column pills carry the
/// same column words, so a move target must be addressed inside the menu.
Finder _menuWord(String word) => find.descendant(
  of: find.byType(MeeptMenuRow<String>),
  matching: find.text(word),
);

/// Pick the move menu's [word] target and let the reload settle.
Future<void> _moveTo(WidgetTester tester, String word) async {
  await tester.tap(_menuWord(word));
  await _pumpBoard(tester);
}

void main() {
  late FakeKanbanService service;

  setUp(() {
    service = FakeKanbanService()
      ..columns = const [_todo, _doing, _done]
      ..cards = [
        _card('k1', 'c-todo', title: 'write the brief', refKind: 'goal'),
        _card(
          'k2',
          'c-doing',
          title: 'ship the bridge',
          employeeId: 'emp-7',
          labels: const ['urgent'],
        ),
      ];
  });

  group('board rendering', () {
    testWidgets('columns and cards render with the wip legend', (tester) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      // Shared topbar: `RAIL › KANBAN` eyebrow + the `board` title (the old
      // bespoke `kanban board` header is gone; the datum is unchanged).
      expect(find.byKey(const ValueKey('surface-topbar')), findsOneWidget);
      expect(find.text('RAIL › KANBAN'), findsOneWidget);
      expect(find.text('board'), findsOneWidget);

      // Column legends match TUI semantics: "doing (1/2 wip)" for the column
      // holding 1 of 2 cards.
      expect(find.text('todo (1)'), findsOneWidget);
      expect(find.text('doing (1/2 wip)'), findsOneWidget);
      expect(find.text('done (0)'), findsOneWidget);

      // The topbar counts every column, from the cards the board shows.
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('surface-pill-value-todo')))
            .data,
        '1',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('surface-pill-value-doing')),
            )
            .data,
        '1/2',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('surface-pill-value-done')))
            .data,
        '0',
      );

      // card content: title, ref kind, employee, labels
      expect(find.text('write the brief'), findsOneWidget);
      expect(find.text('goal'), findsOneWidget);
      expect(find.text('ship the bridge'), findsOneWidget);
      expect(find.text('emp emp-7'), findsOneWidget);
      expect(find.text('urgent'), findsOneWidget);

      // columns scroll horizontally: the off-screen done column is there
      final board = tester.widget<ListView>(
        find
            .descendant(
              of: find.byType(KanbanBoardView),
              matching: find.byType(ListView),
            )
            .first,
      );
      expect(board.scrollDirection, Axis.horizontal);
      expect(tester.takeException(), isNull);
    });

    testWidgets('every state on the surface is spelled out in words', (
      tester,
    ) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      // The column heading (the card's state) and the wip limit are WORDS;
      // the pill repeats the same datum, so a colour-blind operator loses
      // nothing (design principle 4: state is never colour-only).
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('kanban-column-legend-c-doing')),
            )
            .data,
        'doing (1/2 wip)',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('surface-pill-label-doing')),
            )
            .data,
        'doing',
        reason: 'the pill is labelled with the column WORD, not a bare hue',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('surface-pill-value-doing')),
            )
            .data,
        '1/2',
      );
      // The board carries NO project-override selector (B-17): the app-wide
      // top-bar picker is the only scope control. With no app-wide project
      // the board is not silently pre-filtered.
      expect(find.byKey(const ValueKey('surface-scope')), findsNothing);
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('surface-pill-value-doing')),
            )
            .data,
        '1/2',
      );
      expect(tester.takeException(), isNull);
    });

    testWidgets('a failed refresh marks the loaded board stale (C-04)', (
      tester,
    ) async {
      final flaky = _FlakyLoadService()
        ..columns = const [_todo, _doing, _done]
        ..cards = [
          _card('k1', 'c-todo', title: 'write the brief', refKind: 'goal'),
        ];
      await tester.pumpWidget(_host(flaky));
      await _pumpBoard(tester);
      expect(find.text('write the brief'), findsOneWidget);
      expect(find.byKey(const ValueKey('kanban-stale')), findsNothing);

      // The sidecar starts failing while the board stays loaded.
      flaky.loadError = const KanbanUpstreamException(
        'rpc failed: board.list',
        rpc: 'kanban.board.list',
      );
      await tester.tap(find.byKey(const ValueKey('kanban-refresh')));
      await tester.pumpAndSettle();

      expect(find.byKey(const ValueKey('kanban-stale')), findsOneWidget);
      expect(
        tester.widget<Text>(find.byKey(const ValueKey('kanban-stale'))).data,
        'stale - last refresh failed: rpc failed: board.list',
      );
      // The last known board is kept (and now marked stale).
      expect(find.text('write the brief'), findsOneWidget);
    });

    testWidgets('an empty board collection renders an empty state, not an '
        'error (C-19)', (tester) async {
      service.boards = const [];
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);
      expect(find.text('no boards yet'), findsOneWidget);
      expect(find.textContaining('kanban error'), findsNothing);
      expect(find.text('retry'), findsNothing);
    });

    testWidgets('embedded mode suppresses only the kit topbar, keeping the '
        'filter strip (C-02/R2-03)', (tester) async {
      service.columns = const [_todo, _doing, _done];
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            kanbanServiceProvider.overrideWithValue(service),
            projectsListProvider.overrideWith((ref) async => _projects),
            kanbanPlanProjectProvider.overrideWith((ref) async => _attribution),
          ],
          child: const MaterialApp(
            home: Scaffold(body: KanbanTab(embedded: true)),
          ),
        ),
      );
      await _pumpBoard(tester);

      expect(find.byKey(const ValueKey('surface-topbar')), findsNothing);
      // R2-03: the board chips / card search / refresh stay reachable.
      expect(find.byKey(const ValueKey('surface-filter')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('surface-filter-search')),
        findsOneWidget,
      );
      expect(find.byType(KanbanBoardView), findsOneWidget);
    });

    testWidgets(
      'non-connection load failure surfaces a lowercase error + retry',
      (tester) async {
        service.boardLoads = 0;
        final broken = _ThrowingService(
          const KanbanUpstreamException(
            'rpc failed: board.list',
            rpc: 'kanban.board.list',
          ),
        );
        await tester.pumpWidget(_host(broken));
        await _pumpBoard(tester);
        expect(
          find.textContaining('kanban error: rpc failed: board.list'),
          findsOneWidget,
        );
        // not the connection empty state
        expect(find.text('sidecar not running'), findsNothing);
        expect(find.text('retry'), findsOneWidget);
      },
    );

    testWidgets(
      'connection failure shows the actionable sidecar empty state (gap #9)',
      (tester) async {
        final broken = _ThrowingService(
          const KanbanConnectionException('sidecar offline (127.0.0.1:8790)'),
        );
        await tester.pumpWidget(_host(broken));
        await _pumpBoard(tester);
        // actionable lowercase empty state, not the generic error
        expect(find.text('sidecar not running'), findsOneWidget);
        expect(
          find.text(
            'set [kanban].enabled=true and [kanban].sidecar_enabled=true, then restart the daemon',
          ),
          findsOneWidget,
        );
        expect(find.textContaining('kanban error:'), findsNothing);
        expect(find.text('sidecar offline (127.0.0.1:8790)'), findsOneWidget);
        // retry re-runs the initial load: the button is wired to _refresh, so
        // once the fake recovers, tapping it renders the board.
        expect(
          find.byKey(const ValueKey('kanban-connection-retry')),
          findsOneWidget,
        );
        broken.error = null;
        broken.boards = const [KanbanBoard(id: 'b1', name: 'default')];
        broken.columns = const [_todo];
        broken.cards = [_card('k1', 'c-todo')];
        await tester.tap(find.byKey(const ValueKey('kanban-connection-retry')));
        await _pumpBoard(tester);
        expect(find.text('sidecar not running'), findsNothing);
        expect(find.text('todo (1)'), findsOneWidget);
      },
    );
  });

  group('project scope (honest client-side scoping)', () {
    setUp(() {
      // Three cards: one plan attributed to p1, one to p2, one the wire
      // cannot attribute at all (no plan provenance).
      service.cards = [
        _card('k1', 'c-todo', title: 'alpha work', planId: 'plan-a'),
        _card('k2', 'c-doing', title: 'beta work', planId: 'plan-b'),
        _card('k3', 'c-todo', title: 'manual errand'),
      ];
    });

    testWidgets('a project narrows the board and all projects restores it', (
      tester,
    ) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      // Default scope hides nothing — the board is not silently pre-filtered.
      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsOneWidget);
      expect(find.text('manual errand'), findsOneWidget);
      expect(find.byKey(const ValueKey('kanban-scope-note')), findsNothing);

      await _setAppWide(tester, 'p1');
      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsNothing);
      expect(find.text('manual errand'), findsNothing);

      // The counts follow the visible board, and the hidden cards are
      // ACCOUNTED FOR — split into "another project" vs "unattributed",
      // never one blanket "filtered" claim.
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('surface-pill-value-todo')))
            .data,
        '1',
      );
      expect(
        tester
            .widget<Text>(
              find.byKey(const ValueKey('surface-pill-value-doing')),
            )
            .data,
        '0/2',
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('kanban-scope-note')))
            .data,
        contains('hiding 2 cards'),
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('kanban-scope-note')))
            .data,
        contains('1 in other project'),
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('kanban-scope-note')))
            .data,
        contains('1 unattributed'),
      );

      // Restore: clearing the app-wide project brings every card back.
      await _setAppWide(tester, null);
      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsOneWidget);
      expect(find.text('manual errand'), findsOneWidget);
      expect(find.byKey(const ValueKey('kanban-scope-note')), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets('the scope survives a board refresh', (tester) async {
      await tester.pumpWidget(_host(service, appWideProject: 'p1'));
      await _pumpBoard(tester);
      expect(find.text('beta work'), findsNothing);

      final loadsBefore = service.boardLoads;
      // A live board frame coalesces into one reload.
      service.emit(const KanbanBoardEvent({'board_id': 'b1'}));
      await tester.pump(const Duration(milliseconds: 300));
      await _pumpBoard(tester);

      expect(service.boardLoads, greaterThan(loadsBefore));
      // The reload re-read the wire; the SCOPE is app state and did not
      // reset with the data.
      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsNothing);
      expect(find.text('manual errand'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets('the empty state escape clears the search', (tester) async {
      await tester.pumpWidget(_host(service, appWideProject: 'p1'));
      await _pumpBoard(tester);

      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'no-such-card',
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);
      expect(find.text('no cards match this filter'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('surface-empty-escape')));
      await _pumpBoard(tester);

      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('surface-filter-search')),
            )
            .controller
            ?.text,
        isEmpty,
        reason: 'show all clears the search field',
      );
      expect(find.byKey(const ValueKey('surface-empty')), findsNothing);
      // The app-wide project scope is unchanged by the surface escape.
      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets('the card sheet opens from a filtered card', (tester) async {
      service.timeline = [
        KanbanCardEvent(
          id: 'e1',
          cardId: 'k1',
          kind: 'comment',
          actor: 'human',
          body: 'looks good',
          createdAt: DateTime(2026, 11, 15, 8),
        ),
      ];
      await tester.pumpWidget(_host(service, appWideProject: 'p1'));
      await _pumpBoard(tester);

      await tester.tap(find.byKey(const ValueKey('kanban-card-k1')));
      await _pumpBoard(tester);

      expect(service.timelineRequests, ['k1']);
      expect(find.text('timeline'), findsOneWidget);
      expect(find.textContaining('looks good'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('an unavailable catalog never claims a scope it cannot apply', (
      tester,
    ) async {
      // The plans catalog fails: attribution is unknown, so the surface must
      // keep every card visible and SAY so instead of emptying the board.
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            kanbanServiceProvider.overrideWithValue(service),
            projectsListProvider.overrideWith((ref) async => _projects),
            kanbanPlanProjectProvider.overrideWith(
              (ref) async => throw const KanbanApiException('plans down'),
            ),
            activeProjectProvider.overrideWith(
              (ref) => const Project(id: 'p1', name: 'alpha project'),
            ),
          ],
          child: const MaterialApp(home: Scaffold(body: KanbanTab())),
        ),
      );
      await _pumpBoard(tester);

      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsOneWidget);
      expect(find.text('manual errand'), findsOneWidget);
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('kanban-scope-note')))
            .data,
        contains('attribution unavailable'),
      );
      expect(find.byKey(const ValueKey('surface-empty')), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });

  group('app-wide project scope (B-17)', () {
    setUp(() {
      service.cards = [
        _card('k1', 'c-todo', title: 'alpha work', planId: 'plan-a'),
        _card('k2', 'c-doing', title: 'beta work', planId: 'plan-b'),
        _card('k3', 'c-todo', title: 'manual errand'),
      ];
    });

    testWidgets('the board follows the top-bar project and has no override '
        'selector', (tester) async {
      // The shell's app-wide picker is on alpha project (p1).
      await tester.pumpWidget(_host(service, appWideProject: 'p1'));
      await _pumpBoard(tester);

      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsNothing);
      expect(find.text('manual errand'), findsNothing);
      expect(
        find.byKey(const ValueKey('surface-scope')),
        findsNothing,
        reason: 'B-17: the board has no per-surface project override',
      );
      final note = tester
          .widget<Text>(find.byKey(const ValueKey('kanban-scope-note')))
          .data!;
      expect(note, contains('scoped to alpha project (from the top bar)'));
      expect(
        note,
        contains('hiding 2 cards: 1 in other project, 1 unattributed'),
      );
      expect(tester.takeException(), isNull);
    });

    testWidgets('a top-bar change re-scopes the board', (tester) async {
      await tester.pumpWidget(_host(service, appWideProject: 'p1'));
      await _pumpBoard(tester);
      expect(find.text('alpha work'), findsOneWidget);
      expect(find.text('beta work'), findsNothing);

      // The operator switches the app-wide picker; the board follows.
      final container = ProviderScope.containerOf(
        tester.element(find.byType(KanbanTab)),
      );
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'p2',
        name: 'beta project',
      );
      await _pumpBoard(tester);

      expect(find.text('beta work'), findsOneWidget);
      expect(find.text('alpha work'), findsNothing);
      expect(tester.takeException(), isNull);
    });
  });

  group('tap-to-move', () {
    testWidgets('move menu calls moveCard with card + target column', (
      tester,
    ) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      await tester.tap(find.byKey(const ValueKey('kanban-move-k1')));
      await tester.pumpAndSettle();
      // menu lists the OTHER columns, lowercase
      expect(_menuWord('doing'), findsOneWidget);
      expect(_menuWord('done'), findsOneWidget);
      expect(_menuWord('todo'), findsNothing); // never its own column

      await _moveTo(tester, 'done');

      expect(service.moves, [('k1', 'c-done')]);
      expect(
        find.textContaining('moved "write the brief" to done'),
        findsOneWidget,
      );
    });

    testWidgets('lease-held refusal shows holder + age + takeover hint', (
      tester,
    ) async {
      service.moveError = KanbanLeaseHeldException(
        'lease held by ep-42 since 2026-11-15T09:00:00Z',
        holder: 'ep-42',
        since: DateTime.now().subtract(const Duration(minutes: 12)),
      );
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      await tester.tap(find.byKey(const ValueKey('kanban-move-k2')));
      await tester.pumpAndSettle();
      await _moveTo(tester, 'done');

      expect(find.textContaining('lease held by ep-42 ('), findsOneWidget);
      expect(find.textContaining('12m'), findsOneWidget);
      expect(find.textContaining('takeover overrides'), findsOneWidget);
      // the takeover affordance lives in the snackbar action
      expect(find.text('takeover'), findsOneWidget);

      // pressing takeover targets the intended column
      await tester.tap(find.text('takeover'));
      await _pumpBoard(tester);
      expect(service.takeovers, [('k2', 'c-done')]);
      expect(
        find.textContaining('took over and moved to done'),
        findsOneWidget,
      );
    });

    testWidgets('wip-full refusal names column + limit', (tester) async {
      service.moveError = const KanbanWipFullException(
        'WIP limit reached for column c-doing: 2',
        columnId: 'c-doing',
        limit: 2,
      );
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      await tester.tap(find.byKey(const ValueKey('kanban-move-k1')));
      await tester.pumpAndSettle();
      await _moveTo(tester, 'doing');

      expect(
        find.textContaining('wip full: column doing limit 2'),
        findsOneWidget,
      );
    });

    testWidgets('forbidden refusal names the grant', (tester) async {
      service.moveError = const KanbanForbiddenException(
        'missing grant board.mutate',
        grant: 'board.mutate',
      );
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      await tester.tap(find.byKey(const ValueKey('kanban-move-k1')));
      await tester.pumpAndSettle();
      await _moveTo(tester, 'done');

      expect(
        find.textContaining(
          'forbidden: token is missing the board.mutate grant',
        ),
        findsOneWidget,
      );
    });
  });

  group('reactive refresh (C8 interim boardEvents)', () {
    testWidgets('a burst of 5 frames coalesces into ONE reload', (
      tester,
    ) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);
      final loadsBefore = service.boardLoads;

      for (var i = 0; i < 5; i++) {
        service.emit(const KanbanBoardEvent({'type': 'agent_progress'}));
      }
      // debounce not yet elapsed: still exactly the initial loads
      await tester.pump(const Duration(milliseconds: 100));
      expect(service.boardLoads, loadsBefore);

      // after the ~250 ms window, exactly one reload fires
      await tester.pump(const Duration(milliseconds: 250));
      expect(service.boardLoads, loadsBefore + 1);
      await _pumpBoard(tester);
      expect(service.boardLoads, loadsBefore + 1);
    });

    testWidgets('frames for another board are ignored', (tester) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);
      final loadsBefore = service.boardLoads;

      service.emit(const KanbanBoardEvent({'board_id': 'other-board'}));
      await tester.pump(const Duration(milliseconds: 400));
      expect(service.boardLoads, loadsBefore);
    });

    testWidgets('linkError frames show the note, no reload', (tester) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);
      final loadsBefore = service.boardLoads;

      service.emit(
        const KanbanBoardEvent(
          {},
          linkError: 'board events reconnecting (attempt 1/3)',
        ),
      );
      await tester.pump();
      await tester.pump();
      expect(find.textContaining('board events reconnecting'), findsOneWidget);
      await tester.pump(const Duration(milliseconds: 400));
      expect(service.boardLoads, loadsBefore);
    });
  });

  group('card detail', () {
    setUp(() {
      service.timeline = [
        KanbanCardEvent(
          id: 'e2',
          cardId: 'k1',
          kind: 'moved',
          actor: 'emp-7',
          body: '',
          createdAt: DateTime(2026, 11, 15, 9),
        ),
        KanbanCardEvent(
          id: 'e1',
          cardId: 'k1',
          kind: 'comment',
          actor: 'human',
          body: 'looks good',
          createdAt: DateTime(2026, 11, 15, 8),
        ),
      ];
    });

    testWidgets('tap opens detail with timeline oldest-first + comment box', (
      tester,
    ) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);

      await tester.tap(find.byKey(const ValueKey('kanban-card-k1')));
      await _pumpBoard(tester);

      expect(service.timelineRequests, ['k1']);
      // comment input + send exist
      expect(
        find.byKey(const ValueKey('kanban-comment-input')),
        findsOneWidget,
      );
      expect(find.text('comment'), findsOneWidget);

      // timeline rows: the older comment row precedes the newer moved row
      final rows = find.descendant(
        of: find.byKey(const ValueKey('kanban-timeline')),
        matching: find.byType(Text),
      );
      expect(rows, findsNWidgets(2));
      final firstRowRect = tester.getTopLeft(rows.at(0));
      final secondRowRect = tester.getTopLeft(rows.at(1));
      expect(firstRowRect.dy, lessThan(secondRowRect.dy));
      // oldest row content: 08:00 comment "looks good"
      expect(tester.widget<Text>(rows.at(0)).data, contains('looks good'));
    });

    testWidgets('comment posts through the service and lands in the timeline', (
      tester,
    ) async {
      await tester.pumpWidget(_host(service));
      await _pumpBoard(tester);
      await tester.tap(find.byKey(const ValueKey('kanban-card-k1')));
      await _pumpBoard(tester);

      await tester.enterText(
        find.byKey(const ValueKey('kanban-comment-input')),
        'ship it',
      );
      await tester.tap(find.byKey(const ValueKey('kanban-comment-send')));
      await _pumpBoard(tester);

      expect(service.comments, [('k1', 'ship it')]);
      // the new comment appears as a third timeline row (newest last)
      final rows = find.descendant(
        of: find.byKey(const ValueKey('kanban-timeline')),
        matching: find.byType(Text),
      );
      expect(rows, findsNWidgets(3));
      expect(tester.widget<Text>(rows.at(2)).data, contains('ship it'));
    });
  });
}

/// Fails every read so the error path renders. The thrown exception is
/// configurable so the connection / non-connection branches can be pinned
/// separately; set [error] to null to make the service recover.
class _ThrowingService extends FakeKanbanService {
  _ThrowingService([this.error]);

  Object? error;

  @override
  Future<List<KanbanBoard>> listBoards() async {
    if (error != null) throw error!;
    return super.listBoards();
  }
}

/// Succeeds on the first load and fails once [loadError] is set, so the
/// stale-after-refresh path (C-04) can be pinned.
class _FlakyLoadService extends FakeKanbanService {
  Object? loadError;

  @override
  Future<List<KanbanBoard>> listBoards() async {
    if (loadError != null) {
      boardLoads++;
      throw loadError!;
    }
    return super.listBoards();
  }
}
