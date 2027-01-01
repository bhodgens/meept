// F6 (00T): daemon sections + config files disclosure.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F6 and leaf 05's daemonSettingsSections() in
// lib/features/settings/settings_daemon_sections.dart:
//   - orchestrator section shows the planner limits / handoff / thresholds
//     topic headers,
//   - config files shows four file cards and NO raw editor until edit raw is
//     tapped; tapping edit raw reveals the raw editor with the file content,
//   - structured settings render no dotted key ("rendering.") and no "PATCH"
//     text,
//   - the users section shows the multi-user status row.
//
// RED until leaf 05 creates settings_daemon_sections.dart.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_daemon_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_model.dart';
import 'package:meept_ui/features/settings/settings_row.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import '../../support/hermetic_sdk_client.dart';

const String _rawMarker = 'raw-config-marker';

/// Stub client for the daemon sections: answers the orchestrator block, the
/// four raw config files (all carrying [_rawMarker]) and the client config.
class _StubDaemonClient extends HermeticSdkClient {
  _StubDaemonClient() : super(host: 'localhost', port: 8081);

  Map<String, dynamic> orchestrator = <String, dynamic>{
    'max_plan_steps': 20,
    'max_research_steps': 10,
    'planner_timeout': 300,
    'max_steps_per_phase': 10,
    'max_phases': 5,
    'max_handoff_steps': 15,
    'handoff_use_amendment': true,
    'ambiguity_threshold': 0.35,
    'interview_ambiguity_threshold': 0.5,
    'token_budget_alert': 100000,
  };
  Map<String, dynamic>? lastSavedOrchestrator;

  @override
  Future<Map<String, dynamic>> getOrchestratorConfig() async => orchestrator;

  @override
  Future<Map<String, dynamic>> saveOrchestratorConfig(
    Map<String, dynamic> oc,
  ) async {
    lastSavedOrchestrator = oc;
    return oc;
  }

  @override
  Future<String> getClientConfig() async =>
      '{\n  // $_rawMarker\n  "rendering": {"ui_theme": "meept"}\n}';

  @override
  Future<String> getModelsConfig() async =>
      '{\n  // $_rawMarker\n  "default": "deepseek-v4.1-flash"\n}';

  @override
  Future<String> getMenubarConfig() async =>
      '{\n  // $_rawMarker\n  "items": []\n}';

  @override
  Future<MainConfigFile> getMainConfig() async => const MainConfigFile(
    path: '/tmp/meept.json5',
    content:
        '// $_rawMarker\n{\n  "multiuser": { "enabled": false },\n  "orchestrator": { "max_plan_steps": 20 }\n}',
    writable: true,
  );

  @override
  Future<void> saveMainConfig(String content) async {}

  @override
  Future<void> saveModelsConfig(String content) async {}

  @override
  Future<void> saveMenubarConfig(String content) async {}
}

Future<ProviderContainer> _pumpHub(
  WidgetTester tester,
  _StubDaemonClient client,
  List<SettingsSection> sections,
) async {
  tester.view.physicalSize = const Size(1500, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  // Pre-load the shared client store (harmless if the hub loads it too).
  try {
    await container.read(clientConfigProvider.notifier).load();
  } catch (_) {
    // The store is optional for the daemon sections; ignore a load error.
  }

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(body: SettingsHub(sections: sections)),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

Finder _sectionEntry(String label) {
  final matches = find.text(label);
  expect(matches, findsWidgets, reason: 'section "$label" is missing');
  return matches.first;
}

Future<void> _selectSection(WidgetTester tester, String label) async {
  await tester.tap(_sectionEntry(label));
  await tester.pumpAndSettle();
}

/// Every visible string in the tree: Text widgets (plain or rich) and the
/// live text of any editable field.
Iterable<String> _visibleStrings(WidgetTester tester) sync* {
  for (final t in tester.widgetList<Text>(find.byType(Text))) {
    final data = t.data ?? t.textSpan?.toPlainText();
    if (data != null && data.isNotEmpty) yield data;
  }
  for (final e in tester.widgetList<EditableText>(find.byType(EditableText))) {
    if (e.controller.text.isNotEmpty) yield e.controller.text;
  }
}

void main() {
  testWidgets('orchestrator section shows planner limits, handoff and '
      'thresholds topic headers', (tester) async {
    final client = _StubDaemonClient();
    await _pumpHub(tester, client, daemonSettingsSections());

    await _selectSection(tester, 'orchestrator');

    expect(find.text('planner limits'), findsOneWidget);
    expect(find.text('handoff'), findsOneWidget);
    expect(find.text('thresholds'), findsOneWidget);

    // Rows from the mockup catalogue render their labels.
    expect(find.text('max plan steps'), findsWidgets);
    expect(find.text('max phases'), findsWidgets);
    expect(find.text('max handoff steps'), findsWidgets);
    expect(find.text('ambiguity threshold'), findsWidgets);

    // No dotted config keys leak into the structured orchestrator settings.
    expect(find.textContaining('orchestrator.'), findsNothing);
    for (final s in _visibleStrings(tester)) {
      expect(
        s,
        isNot(contains('orchestrator.')),
        reason: 'dotted key leaked into the orchestrator section: "$s"',
      );
    }
  });

  testWidgets('config files shows four file cards with no raw editor until '
      'edit raw is tapped', (tester) async {
    final client = _StubDaemonClient();
    await _pumpHub(tester, client, daemonSettingsSections());

    await _selectSection(tester, 'config files');

    // Four file cards, one per raw config file.
    expect(find.text('client.json5'), findsOneWidget);
    expect(find.text('models.json5'), findsOneWidget);
    expect(find.text('menubar.json5'), findsOneWidget);
    expect(find.text('meept.json5'), findsOneWidget);
    expect(find.text('edit raw'), findsNWidgets(4));

    // The raw editors are collapsed: no raw content and no extra text field.
    final fieldsBefore = tester
        .widgetList<TextField>(find.byType(TextField))
        .length;
    expect(
      find.textContaining(_rawMarker),
      findsNothing,
      reason: 'raw JSON5 must stay hidden until edit raw is tapped',
    );

    await tester.tap(find.text('edit raw').first);
    await tester.pumpAndSettle();

    final fieldsAfter = tester
        .widgetList<TextField>(find.byType(TextField))
        .length;
    expect(
      fieldsAfter,
      fieldsBefore + 1,
      reason: 'tapping edit raw reveals exactly one raw editor',
    );
    expect(
      find.textContaining(_rawMarker),
      findsOneWidget,
      reason: 'the revealed raw editor shows the file content',
    );
  });

  testWidgets('structured settings contain no dotted keys and no PATCH text', (
    tester,
  ) async {
    final client = _StubDaemonClient();
    final sections = <SettingsSection>[
      ...clientSettingsSections(),
      ...daemonSettingsSections(),
    ];
    await _pumpHub(tester, client, sections);

    for (final section in sections) {
      await _selectSection(tester, section.label);
      for (final s in _visibleStrings(tester)) {
        expect(
          s,
          isNot(contains('rendering.')),
          reason: 'dotted key leaked in "${section.label}": "$s"',
        );
        expect(
          s,
          isNot(contains('PATCH')),
          reason: 'patch text leaked in "${section.label}": "$s"',
        );
        expect(
          s,
          isNot(contains('{"')),
          reason: 'JSON snippet leaked in "${section.label}": "$s"',
        );
      }
    }
  });

  testWidgets('users section renders the read-only multi-user status row', (
    tester,
  ) async {
    final client = _StubDaemonClient();
    await _pumpHub(tester, client, daemonSettingsSections());

    await _selectSection(tester, 'users');

    // The row is a SettingsRow (no control, status only).
    final row = find.ancestor(
      of: find.text('multi-user'),
      matching: find.byType(SettingsRow),
    );
    expect(
      row,
      findsWidgets,
      reason: 'users section must render a multi-user SettingsRow',
    );
    // multiuser.enabled is false in the stub main config.
    final rowStrings = _visibleStrings(tester).toList();
    expect(
      rowStrings.any((s) => s.contains('off')),
      isTrue,
      reason: 'disabled multi-user status must read "off"',
    );
  });
}
