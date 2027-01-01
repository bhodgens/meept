// Parity manifest - GUI context-tabs reader (delta audit D-05).
//
// internal/tui/testdata/gui_inventory.json is the shared TUI/GUI contract.
// Its context_tabs block carries:
//   - gui:          the ordered GUI ContextTab enum names
//   - tui_sections: the ordered TUI panel tab labels per ViewType wire id
//
// This test pins the GUI half against the manifest:
//   - ContextTab.values order equals the manifest gui list (5 tabs),
//   - both deviation keys (context_tabs:gui-only, context_tabs:tui-only)
//     exist and carry a non-empty justification.
//
// The Go sibling is internal/tui/parity_context_tabs_test.go
// TestParityContextTabs, which pins the TUI panelTabsFor labels against
// tui_sections for every ViewType.

import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';

/// Repo root, resolved by walking up from the package CWD until the parity
/// manifest is found (same idiom as parity_manifest_sections_test.dart).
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

Map<String, dynamic> _contextTabs(Map<String, dynamic> manifest) {
  final block = manifest['context_tabs'];
  expect(
    block,
    isA<Map<String, dynamic>>(),
    reason: 'manifest context_tabs block is missing',
  );
  return block as Map<String, dynamic>;
}

void main() {
  test('manifest context_tabs.gui equals ContextTab.values names in order', () {
    final tabs = _contextTabs(_loadManifest());
    final gui = (tabs['gui'] as List<dynamic>).cast<String>();
    expect(
      gui,
      orderedEquals(ContextTab.values.map((t) => t.name).toList()),
      reason: 'manifest gui list must match ContextTab declaration order',
    );
  });

  test('manifest context_tabs.tui_sections exists for every TUI view id', () {
    final tabs = _contextTabs(_loadManifest());
    final sections = tabs['tui_sections'];
    expect(
      sections,
      isA<Map<String, dynamic>>(),
      reason: 'manifest context_tabs.tui_sections block is missing',
    );
    final map = sections as Map<String, dynamic>;
    for (final id in const [
      'chat',
      'plans',
      'tasks',
      'agents',
      'overwatch',
      'queue',
      'memory',
      'activity',
      'kanban',
      'search',
    ]) {
      expect(
        map.containsKey(id),
        isTrue,
        reason: 'tui_sections missing TUI view id $id',
      );
      expect(
        map[id],
        isA<List<dynamic>>(),
        reason: 'tui_sections[$id] must be a list of tab labels',
      );
    }
    expect(
      map['search'],
      isEmpty,
      reason: 'the TUI search view has no context panel tabs',
    );
  });

  test('context_tabs deviations are documented with non-empty reasons', () {
    final deviations = (_loadManifest()['deviations'] as Map<String, dynamic>);
    for (final key in const [
      'context_tabs:gui-only',
      'context_tabs:tui-only',
    ]) {
      expect(
        deviations.containsKey(key),
        isTrue,
        reason: 'deviations missing $key',
      );
      expect(
        (deviations[key] as String?)?.trim() ?? '',
        isNotEmpty,
        reason: 'deviations[$key] must carry a factual justification',
      );
    }
  });
}
