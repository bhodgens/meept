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

import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/kanban/kanban_models.dart';
import 'package:meept_ui/features/kanban/kanban_scope.dart';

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
