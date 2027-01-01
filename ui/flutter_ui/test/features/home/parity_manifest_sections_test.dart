// Parity manifest - GUI side reader (plans/20261231-rail-shell-theme-parity
// master C5/C7, leaf 04-01).
//
// internal/tui/testdata/gui_inventory.json is the shared TUI/GUI contract.
// Its sections[] rows are the rail model in GUI order:
//   { "id": "<GuiSection.name>", "label": "...", "key": "x", "tui": bool }
// This test pins the GUI's navigation model against every row:
//   - GuiSection.values order equals the manifest id order (7 rows),
//   - kSectionLabels matches each row's label,
//   - kSectionKeys matches each row's key,
//   - any tui:false row (the GUI-only automations rail entry) carries a
//     non-empty deviations entry,
//   - shell_regions and column_contents carry the shared region / column
//     vocabulary.
//
// The Go sibling is internal/tui/parity_test.go TestParitySections, which
// pins the TUI rail (railSections) against the rows with tui:true.

import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/gui_section.dart';

/// Repo root, resolved by walking up from the package CWD until the parity
/// manifest is found (same idiom as test/features/home/tools_directory_test.dart).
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

Map<String, dynamic> _loadManifest() {
  final file = File(
    '${_repoRoot().path}${Platform.pathSeparator}internal'
    '${Platform.pathSeparator}tui${Platform.pathSeparator}testdata'
    '${Platform.pathSeparator}gui_inventory.json',
  );
  return jsonDecode(file.readAsStringSync()) as Map<String, dynamic>;
}

List<Map<String, dynamic>> _manifestSections(Map<String, dynamic> manifest) {
  return (manifest['sections'] as List<dynamic>)
      .map((row) => row as Map<String, dynamic>)
      .toList();
}

void main() {
  test('manifest sections[] has 7 rows in GuiSection order', () {
    final sections = _manifestSections(_loadManifest());
    expect(
      sections,
      hasLength(7),
      reason: 'the GUI rail model has seven sections (master C5)',
    );
    expect(
      sections.map((row) => row['id']).toList(),
      orderedEquals(GuiSection.values.map((s) => s.name).toList()),
      reason: 'manifest ids must match GuiSection declaration order',
    );
  });

  test('kSectionLabels matches every manifest row label exactly', () {
    final sections = _manifestSections(_loadManifest());
    for (final row in sections) {
      final section = GuiSection.values.byName(row['id'] as String);
      expect(
        kSectionLabels[section],
        row['label'],
        reason: '${row['id']} label drifted from the manifest',
      );
      expect(
        row['label'],
        (row['label'] as String).toLowerCase(),
        reason: 'UI text is lowercase',
      );
    }
  });

  test('kSectionKeys matches every manifest row key exactly', () {
    final sections = _manifestSections(_loadManifest());
    for (final row in sections) {
      final section = GuiSection.values.byName(row['id'] as String);
      expect(
        kSectionKeys[section],
        row['key'],
        reason: '${row['id']} key drifted from the manifest',
      );
    }
  });

  test('chat is labelled sessions with key s (2026-12-31 owner directive)', () {
    final sections = _manifestSections(_loadManifest());
    final chat = sections.firstWhere((row) => row['id'] == 'chat');
    expect(chat['label'], 'sessions');
    expect(chat['key'], 's');
    expect(chat['tui'], isTrue);
  });

  test('tui:true rows are the six-row TUI rail; tui:false rows explain '
      'themselves in deviations', () {
    final manifest = _loadManifest();
    final sections = _manifestSections(manifest);
    final tuiIDs = sections
        .where((row) => row['tui'] == true)
        .map((row) => row['id'])
        .toList();
    expect(
      tuiIDs,
      orderedEquals(<String>[
        'chat',
        'plans',
        'tasks',
        'agents',
        'overwatch',
        'queue',
      ]),
      reason: 'the TUI rail is the GUI list minus automations (master C5)',
    );
    final deviations =
        (manifest['deviations'] as Map<String, dynamic>? ??
        <String, dynamic>{});
    for (final row in sections.where((row) => row['tui'] == false)) {
      final id = row['id'] as String;
      final justification = deviations['sections:$id'] as String?;
      expect(
        justification,
        isNotNull,
        reason: 'section "$id" is tui:false and needs a deviations entry',
      );
      expect(
        justification!.trim(),
        isNotEmpty,
        reason: 'section "$id" deviation must give the reason',
      );
    }
  });

  test('shell_regions and column_contents match master C7', () {
    final manifest = _loadManifest();
    expect(
      manifest['shell_regions'],
      orderedEquals(<String>['rail', 'column', 'main', 'panel']),
    );
    expect(
      manifest['column_contents'],
      orderedEquals(<String>['header', 'group', 'dot', 'name', 'age']),
    );
  });
}
