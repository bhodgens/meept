// F7 (00T): tools directory registry.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F7 and contract C4 (lib/features/home/tools_dropdown.dart):
//   - kToolEntries has the mockup tools plus memory review in display order,
//   - categories are lookup / authoring / dev / connect / observe with the
//     mockup membership (the surface's category nav is built from them),
//   - settings is NOT a tool entry,
//   - search, branches and skills are present,
//   - every entry keeps a resolvable route through toolRouteFor.
//
// AMENDED 2026-12-27 (issue #355): memory-review added to the recall group and
// the directory total grows from 11 to 12. This is a recorded contract delta
// after QA-33 found the panel had no route or directory/menu entry.
//
// AMENDED 2026-12-28 (issue #498 / FQ-5): users added to the observe group and
// the directory total grows from 12 to 13 (it was palette-route-only). The
// same wave deleted the test-only knownTools contract (issue #503 / FQ-10) and
// replaced it with live-map completeness assertions over kToolEntries /
// toolRoutePaths / toolPanelFor, plus the palette-target resolver test and the
// gui_inventory.json tools:directory cross-check (issue #504 / FQ-11).
//
// AMENDED 2026-12-30 (duplicate-surface retirement): branches, changes and
// memory-review leave the directory (13 -> 10). Each duplicated a surface that
// lives in a better place - the sessions drawer's branches tab, the drawer's
// changes review body and the overwatch attention queue - so the directory no
// longer lists them. Their `/tools/*` routes stay registered as redirects
// (core/router.dart, pinned in test/e2e/surface_tools_e2e_test.dart), and the
// panel files plus their own tests stay in the tree.

import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart';
import 'package:meept_ui/features/home/widgets/palette_dialog.dart'
    show palettePageRoutes;
import 'package:meept_ui/features/tools/tools_hub.dart'
    show ToolUnavailablePanel, toolPanelFor;
import 'package:meept_ui/widgets/command_palette.dart' show CommandPalette;

const List<String> _expectedIds = [
  'memory',
  'search',
  'reflection',
  'prompts',
  'calendar',
  'skills',
  'metrics',
  'voice',
  'users',
  'kanban',
];

const Map<String, List<String>> _expectedCategories = {
  'lookup': ['memory', 'search', 'prompts'],
  'authoring': ['reflection', 'skills'],
  'dev': ['kanban'],
  'connect': ['calendar', 'users'],
  'observe': ['metrics', 'voice'],
};

/// Repo root, resolved by walking up from the package CWD until the parity
/// manifest is found (same idiom as test/e2e/overwatch_no_hex_test.dart).
Directory _repoRoot() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final manifest = File(
      '${dir.path}${Platform.pathSeparator}internal'
      '${Platform.pathSeparator}tui${Platform.pathSeparator}testdata'
      '${Platform.pathSeparator}gui_inventory.json',
    );
    if (manifest.existsSync()) return dir;
    dir = dir.parent;
  }
  throw StateError('repo root (gui_inventory.json) not found');
}

void main() {
  test('kToolEntries has the 10 tools in mockup display order', () {
    expect(kToolEntries, hasLength(10));
    expect(kToolEntries.map((e) => e.id).toList(), orderedEquals(_expectedIds));
  });

  test('the retired duplicate ids never come back to the directory', () {
    // 2026-12-30: branches/changes/memory-review duplicate the drawer tabs and
    // the overwatch attention queue. A re-added entry is a dead duplicate.
    for (final id in const ['branches', 'changes', 'memory-review']) {
      expect(
        kToolEntries.map((e) => e.id),
        isNot(contains(id)),
        reason: '$id is retired from the tools directory',
      );
      expect(
        toolRoutePaths,
        isNot(contains(id)),
        reason: '$id resolves by redirect in core/router.dart, not here',
      );
      expect(
        toolPanelFor(id),
        isA<ToolUnavailablePanel>(),
        reason: '$id has no directory panel any more',
      );
    }
  });

  test('kToolEntries categories match the mockup lookup/authoring/dev/'
      'connect/observe catalogue', () {
    for (final entry in kToolEntries) {
      expect(
        _expectedCategories.keys,
        contains(entry.category),
        reason: '${entry.id} has unknown category "${entry.category}"',
      );
    }
    for (final category in _expectedCategories.entries) {
      final ids = kToolEntries
          .where((e) => e.category == category.key)
          .map((e) => e.id)
          .toList();
      expect(
        ids,
        orderedEquals(category.value),
        reason: 'category "${category.key}" membership drifted from the mockup',
      );
    }
    expect(
      kToolEntries.map((e) => e.category).toSet(),
      equals(_expectedCategories.keys.toSet()),
      reason:
          'exactly five categories: lookup, authoring, dev, connect, '
          'observe',
    );
    // The surface's category nav order is the one list, `all` first.
    expect(
      kToolCategoryOrder,
      orderedEquals(<String>['all', ..._expectedCategories.keys]),
      reason: 'the nav must render every category, in mockup order',
    );
  });

  test('settings is not a tool entry', () {
    expect(kToolEntries.map((e) => e.id), isNot(contains('settings')));
    expect(kToolEntries.map((e) => e.label), isNot(contains('settings')));
    expect(kToolEntries.map((e) => e.route), isNot(contains('/settings')));
  });

  test('search and skills are in the directory', () {
    final ids = kToolEntries.map((e) => e.id).toSet();
    expect(ids, containsAll(<String>['search', 'skills']));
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

  test('every directory id has a toolRoutePaths entry and a real toolPanelFor '
      'case (FQ-10 single-source completeness)', () {
    for (final entry in kToolEntries) {
      expect(
        toolRoutePaths[entry.id],
        entry.route,
        reason: '${entry.id} missing from the derived route resolver',
      );
      expect(
        toolPanelFor(entry.id),
        isNot(isA<ToolUnavailablePanel>()),
        reason: '${entry.id} has no toolPanelFor case',
      );
    }
    // Rail-only settings stays resolvable even though it is no directory
    // entry (deliberately absent above).
    expect(toolRoutePaths['settings'], '/settings');
  });

  test('every palette tool target resolves in toolRoutePaths, kToolEntries and '
      'toolPanelFor (FQ-5)', () {
    // FQ-5 missing test: iterate palettePageRoutes targets plus every
    // defaultItems tool route (top-level views like /activity and /intake
    // are not tools; kanban is a route-only tool and must resolve too).
    //
    // 2026-12-30 (duplicate-surface retirement): a palette row may now target
    // a non-tool home - `memory review` points at the overwatch attention
    // queue - so only `/tools/*` and `/kanban` targets belong in this
    // resolver test. The overwatch target is pinned by
    // test/qa/fix_routes_palette_test.dart instead.
    final targets = <String>{
      ...palettePageRoutes.values.where(
        (path) => path.startsWith('/tools/') || path == '/kanban',
      ),
      for (final item in CommandPalette.defaultItems)
        if (item.route != null &&
            (item.route!.startsWith('/tools/') || item.route == '/kanban'))
          item.route!,
    };
    expect(targets, isNotEmpty);
    expect(targets, containsAll(<String>['/tools/users']));
    for (final path in targets) {
      final ids = toolRoutePaths.entries
          .where((e) => e.value == path)
          .map((e) => e.key)
          .toList();
      expect(ids, isNotEmpty, reason: '$path is not a value in toolRoutePaths');
      for (final id in ids) {
        expect(toolRoutePaths.containsKey(id), isTrue);
        expect(
          kToolEntries.any((e) => e.id == id && e.route == path),
          isTrue,
          reason: '$id ($path) is missing from kToolEntries',
        );
        expect(
          toolPanelFor(id),
          isNot(isA<ToolUnavailablePanel>()),
          reason: '$id has no toolPanelFor case',
        );
      }
    }
  });

  test('gui_inventory.json tools:directory deviation matches kToolEntries '
      '(FQ-11)', () {
    final manifest = File(
      '${_repoRoot().path}${Platform.pathSeparator}internal'
      '${Platform.pathSeparator}tui${Platform.pathSeparator}testdata'
      '${Platform.pathSeparator}gui_inventory.json',
    );
    final json =
        jsonDecode(manifest.readAsStringSync()) as Map<String, dynamic>;
    final deviations = json['deviations'] as Map<String, dynamic>;
    final text = deviations['tools:directory'] as String;
    expect(text, isNotNull);
    expect(
      text,
      contains('${kToolEntries.length} tools'),
      reason: 'deviation must name the live directory count',
    );
    for (final entry in kToolEntries) {
      expect(
        RegExp('\\b${RegExp.escape(entry.id)}\\b').hasMatch(text),
        isTrue,
        reason: 'tools:directory deviation omits ${entry.id}',
      );
    }
  });
}
