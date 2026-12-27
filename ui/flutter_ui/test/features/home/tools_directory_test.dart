// F7 (00T): tools directory registry.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F7 and contract C4 (lib/features/home/tools_dropdown.dart):
//   - kToolEntries has the mockup tools plus memory review in display order,
//   - groups are recall / work / observe / board with the mockup membership,
//   - settings is NOT a tool entry,
//   - search, branches and skills are present,
//   - every entry keeps a resolvable route through toolRouteFor.
//
// AMENDED 2026-12-27 (issue #355): memory-review added to the recall group and
// the directory total grows from 11 to 12. This is a recorded contract delta
// after QA-33 found the panel had no route or directory/menu entry.
//
// RED until leaf 06 adds ToolEntry and kToolEntries.

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart';

const List<String> _expectedIds = [
  'memory',
  'memory-review',
  'search',
  'reflection',
  'prompts',
  'calendar',
  'changes',
  'branches',
  'skills',
  'metrics',
  'voice',
  'kanban',
];

const Map<String, List<String>> _expectedGroups = {
  'recall': ['memory', 'memory-review', 'search', 'reflection'],
  'work': ['prompts', 'calendar', 'changes', 'branches', 'skills'],
  'observe': ['metrics', 'voice'],
  'board': ['kanban'],
};

void main() {
  test('kToolEntries has the 12 tools in mockup display order', () {
    expect(kToolEntries, hasLength(12));
    expect(kToolEntries.map((e) => e.id).toList(), orderedEquals(_expectedIds));
  });

  test('kToolEntries groups match the mockup recall/work/observe/board '
      'catalogue', () {
    for (final entry in kToolEntries) {
      expect(
        _expectedGroups.keys,
        contains(entry.group),
        reason: '${entry.id} has unknown group "${entry.group}"',
      );
    }
    for (final group in _expectedGroups.entries) {
      final ids = kToolEntries
          .where((e) => e.group == group.key)
          .map((e) => e.id)
          .toList();
      expect(
        ids,
        orderedEquals(group.value),
        reason: 'group "${group.key}" membership drifted from the mockup',
      );
    }
    expect(
      kToolEntries.map((e) => e.group).toSet(),
      equals(_expectedGroups.keys.toSet()),
      reason: 'exactly four groups: recall, work, observe, board',
    );
  });

  test('settings is not a tool entry', () {
    expect(kToolEntries.map((e) => e.id), isNot(contains('settings')));
    expect(kToolEntries.map((e) => e.label), isNot(contains('settings')));
    expect(kToolEntries.map((e) => e.route), isNot(contains('/settings')));
  });

  test('search, branches and skills are in the directory', () {
    final ids = kToolEntries.map((e) => e.id).toSet();
    expect(ids, containsAll(<String>['search', 'branches', 'skills']));
  });

  test(
    'every entry carries label, description, icon and a resolvable route',
    () {
      for (final entry in kToolEntries) {
        expect(entry.label, isNotEmpty, reason: '${entry.id} needs a label');
        expect(
          entry.label,
          entry.label.toLowerCase(),
          reason: 'UI text is lowercase',
        );
        expect(
          entry.description,
          isNotEmpty,
          reason: '${entry.id} needs a description for its tooltip',
        );
        expect(
          entry.description.trim().length,
          greaterThanOrEqualTo(8),
          reason: '${entry.id} description must be plain words, not a stub',
        );
        expect(entry.icon, isA<IconData>());
        expect(entry.route, startsWith('/'));
        // toolRoutePaths stays the single route resolver (C4).
        expect(
          toolRouteFor(entry.id),
          entry.route,
          reason: '${entry.id} route must resolve through toolRouteFor',
        );
      }
    },
  );

  test('every entry route is distinct', () {
    final routes = kToolEntries.map((e) => e.route).toList();
    expect(routes.toSet(), hasLength(kToolEntries.length));
  });
}
