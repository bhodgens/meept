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
import 'package:meept_ui/widgets/command_menu.dart';

import '../../support/hermetic_sdk_client.dart';

const String _rawMarker = 'raw-config-marker';

/// Stub client for the daemon sections: answers the orchestrator block, the
/// four raw config files (all carrying [_rawMarker]) and the client config.
class _StubDaemonClient extends HermeticSdkClient {
  _StubDaemonClient() : super(host: 'localhost', port: 8081) {
    mcpServers.add(<String, dynamic>{
      'config': <String, dynamic>{
        'name': 'alpha',
        'enabled': true,
        'type': 'stdio',
        'command': <String>['npx', '-y', 'alpha-mcp'],
        'description': 'alpha tools',
      },
      'stats': <String, dynamic>{
        'state': 'active',
        'requests': 4,
        'errors': 0,
        'last_error': '',
      },
    });
  }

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
  SdkApiException? mainLoadError;
  SdkApiException? mainSaveError;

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
  Future<MainConfigFile> getMainConfig() async {
    if (mainLoadError != null) throw mainLoadError!;
    return const MainConfigFile(
      path: '/tmp/meept.json5',
      content:
          '// $_rawMarker\n{\n  "multiuser": { "enabled": false },\n  "orchestrator": { "max_plan_steps": 20 }\n}',
      writable: true,
    );
  }

  @override
  Future<void> saveMainConfig(String content) async {
    if (mainSaveError != null) throw mainSaveError!;
  }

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

Future<void> _enterVisible(
  WidgetTester tester,
  Finder finder,
  String text,
) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.enterText(finder, text);
  await tester.pumpAndSettle();
}

Future<void> _tapVisible(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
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

  testWidgets('orchestrator section renders the remaining fields with daemon '
      'defaults and round-trips nested blocks and durations', (tester) async {
    final client = _StubDaemonClient();
    // The stub returns only the original ten top-level fields; every other
    // field hydrates its daemon default.
    await _pumpHub(tester, client, daemonSettingsSections());
    await _selectSection(tester, 'orchestrator');

    for (final topic in <String>[
      'replan and approval',
      'classifier',
      'prefilter',
      'session drift',
      'burst detection',
      'turn watchdog',
      'sync chat',
    ]) {
      expect(
        find.text(topic),
        findsOneWidget,
        reason: 'orchestrator topic "$topic" must render',
      );
    }

    expect(
      tester
          .widget<TextField>(
            find.byKey(const ValueKey('orch-field-orch-max_replan_extensions')),
          )
          .controller!
          .text,
      '2',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(const ValueKey('orch-field-orch-step_retry_interval')),
          )
          .controller!
          .text,
      '15',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(
              const ValueKey('orch-field-orch-task_approval_step_threshold'),
            ),
          )
          .controller!
          .text,
      '5',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(const ValueKey('orch-field-orch-prefilter-threshold')),
          )
          .controller!
          .text,
      '0.7',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(
              const ValueKey('orch-field-orch-prefilter-centroid_floor'),
            ),
          )
          .controller!
          .text,
      '0.6',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(
              const ValueKey('orch-field-orch-prefilter-centroid_margin'),
            ),
          )
          .controller!
          .text,
      '0.03',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(
              const ValueKey('orch-field-orch-prefilter-timeout_seconds'),
            ),
          )
          .controller!
          .text,
      '2',
    );
    expect(
      tester
          .widget<MeeptSelect<String>>(
            find.byKey(const ValueKey('orch-field-orch-prefilter-head')),
          )
          .value,
      'knn',
    );
    expect(
      tester
          .widget<Switch>(
            find.byKey(
              const ValueKey('orch-field-orch-classifier_boot_fail_fast'),
            ),
          )
          .value,
      isTrue,
    );
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('orch-field-orch-trivial_fast_lane')),
          )
          .value,
      isTrue,
    );
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('orch-field-orch-watchdog-enabled')),
          )
          .value,
      isTrue,
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(
              const ValueKey('orch-field-orch-watchdog-interval_seconds'),
            ),
          )
          .controller!
          .text,
      '30',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(
              const ValueKey('orch-field-orch-watchdog-stale_after_seconds'),
            ),
          )
          .controller!
          .text,
      '600',
    );
    // Durations are edited as seconds; the daemon default of 30 minutes
    // renders as 1800 seconds.
    expect(
      tester
          .widget<TextField>(
            find.byKey(const ValueKey('orch-field-orch-sync_wait_stall')),
          )
          .controller!
          .text,
      '0',
    );
    expect(
      tester
          .widget<TextField>(
            find.byKey(const ValueKey('orch-field-orch-sync_wait_max')),
          )
          .controller!
          .text,
      '1800',
    );
    // Everything renders clean with no save bar until edited.
    expect(find.byKey(const ValueKey('orch-save')), findsNothing);

    // Edit one scalar, one nested text field, one nested toggle and one
    // duration (seconds -> integer nanoseconds on save).
    await _enterVisible(
      tester,
      find.byKey(const ValueKey('orch-field-orch-max_replan_extensions')),
      '4',
    );
    await _enterVisible(
      tester,
      find.byKey(const ValueKey('orch-field-orch-prefilter-base_url')),
      'http://127.0.0.1:8090/v1',
    );
    await _tapVisible(
      tester,
      find.byKey(const ValueKey('orch-field-orch-session_state_upgrade')),
    );
    await _enterVisible(
      tester,
      find.byKey(const ValueKey('orch-field-orch-sync_wait_max')),
      '45',
    );
    await _tapVisible(tester, find.byKey(const ValueKey('orch-save')));

    final saved = client.lastSavedOrchestrator;
    expect(saved, isNotNull);
    expect(saved!['max_replan_extensions'], 4);
    expect(saved['step_retry_interval'], 15);
    expect(saved['task_approval_step_threshold'], 5);
    expect(saved['classifier_fail_fast'], false);
    expect(saved['classifier_boot_fail_fast'], true);
    expect(saved['trivial_fast_lane'], true);
    expect(saved['sync_chat_enabled'], false);
    expect(saved['sync_wait_stall'], 0);
    expect(saved['sync_wait_max'], 45 * 1000000000);
    // Original ten fields are preserved and still typed.
    expect(saved['max_plan_steps'], 20);
    expect(saved['ambiguity_threshold'], 0.35);

    expect(saved['classifier'], <String, dynamic>{
      'session_state_upgrade': true,
    });
    final prefilter = Map<String, dynamic>.from(
      saved['classifier_prefilter'] as Map,
    );
    expect(prefilter['enabled'], false);
    expect(prefilter['base_url'], 'http://127.0.0.1:8090/v1');
    expect(prefilter['model'], '');
    expect(prefilter['dimension'], 0);
    expect(prefilter['threshold'], 0.7);
    expect(prefilter['head'], 'knn');
    expect(prefilter['centroid_floor'], 0.6);
    expect(prefilter['centroid_margin'], 0.03);
    expect(prefilter['assert_only'], false);
    expect(prefilter['centroids_path'], '');
    expect(prefilter['timeout_seconds'], 2);
    expect(prefilter['veto_path'], '');
    expect(
      Map<String, dynamic>.from(saved['session_drift'] as Map),
      <String, dynamic>{
        'enabled': false,
        'window_size': 0,
        'threshold': 0.0,
        'log_only': true,
      },
    );
    expect(
      Map<String, dynamic>.from(saved['burst_detection'] as Map),
      <String, dynamic>{
        'enabled': false,
        'window_size': 0,
        'threshold': 0.0,
        'log_only': true,
      },
    );
    expect(
      Map<String, dynamic>.from(saved['turn_watchdog'] as Map),
      <String, dynamic>{
        'enabled': true,
        'interval_seconds': 30,
        'stale_after_seconds': 600,
      },
    );
  });

  testWidgets('models section sits between session aging and mcp and renders '
      'model slots', (tester) async {
    final sections = daemonSettingsSections();
    final ids = sections.map((section) => section.id).toList();
    expect(ids.indexOf('models'), greaterThan(ids.indexOf('session-aging')));
    expect(ids.indexOf('models'), ids.indexOf('mcp') - 1);
    final models = sections.firstWhere((section) => section.id == 'models');
    expect(models.label, 'models');
    expect(models.icon, Icons.memory_outlined);
    expect(models.bodyBuilder, isNotNull);
    expect(models.help, contains('models.json5'));

    final client = _StubDaemonClient();
    await _pumpHub(tester, client, sections);
    await _selectSection(tester, 'models');

    expect(find.byKey(const ValueKey('models-section')), findsOneWidget);
    expect(find.byKey(const ValueKey('models-save-button')), findsOneWidget);
    expect(find.byKey(const ValueKey('models-slot-model')), findsOneWidget);
  });

  testWidgets('meept.json5 403 copy names transport.http.allow_remote_config '
      'on load and save, and the card hint stays accurate', (tester) async {
    final client = _StubDaemonClient()
      ..mainLoadError = SdkApiException(
        message: 'config read is restricted to loopback clients',
        statusCode: 403,
      );
    await _pumpHub(tester, client, daemonSettingsSections());
    await _selectSection(tester, 'config files');

    // The collapsed card hint names the daemon flag that admits remote
    // clients while keeping the loopback default accurate.
    expect(
      find.textContaining(
        'loopback only unless transport.http.allow_remote_config=true',
      ),
      findsOneWidget,
    );

    await _tapVisible(
      tester,
      find.byKey(const ValueKey('config-file-raw-main')),
    );
    final error = find.byKey(const ValueKey('config-file-error-main'));
    expect(error, findsOneWidget);
    final loadText = tester.widget<Text>(error).data!;
    expect(loadText, contains('serves meept.json5 only to the same host'));
    expect(
      loadText,
      contains('transport.http.allow_remote_config=true in meept.json5'),
    );

    // Non-main config files keep their plain error copy on 403.
    client.mainLoadError = null;
    await tester.tap(find.text('reload from daemon'));
    await tester.pumpAndSettle();
    expect(
      find.byKey(const ValueKey('config-file-raw-text-main')),
      findsOneWidget,
    );

    client.mainSaveError = SdkApiException(
      message: 'config write is restricted to loopback clients',
      statusCode: 403,
    );
    await _tapVisible(
      tester,
      find.byKey(const ValueKey('config-file-save-main')),
    );
    final saveText = tester
        .widget<Text>(find.byKey(const ValueKey('config-file-error-main')))
        .data!;
    expect(
      saveText,
      contains(
        'the daemon accepts config writes only from the same host (loopback)',
      ),
    );
    expect(
      saveText,
      contains('transport.http.allow_remote_config=true in meept.json5'),
    );
  });

  testWidgets('users status row 403 copy names '
      'transport.http.allow_remote_config', (tester) async {
    final client = _StubDaemonClient()
      ..mainLoadError = SdkApiException(
        message: 'config read is restricted to loopback clients',
        statusCode: 403,
      );
    await _pumpHub(tester, client, daemonSettingsSections());
    await _selectSection(tester, 'users');

    final strings = _visibleStrings(tester).toList();
    expect(
      strings.any(
        (s) =>
            s.contains('could not read the daemon main config file') &&
            s.contains(
              'transport.http.allow_remote_config=true in meept.json5',
            ),
      ),
      isTrue,
      reason: 'users row must teach the off-host daemon flag on 403: $strings',
    );
  });

  testWidgets('main config failures other than 403 keep the daemon message', (
    tester,
  ) async {
    final client = _StubDaemonClient()
      ..mainLoadError = SdkApiException(
        message: 'daemon boom',
        statusCode: 500,
      );
    await _pumpHub(tester, client, daemonSettingsSections());
    await _selectSection(tester, 'config files');
    await _tapVisible(
      tester,
      find.byKey(const ValueKey('config-file-raw-main')),
    );
    final text = tester
        .widget<Text>(find.byKey(const ValueKey('config-file-error-main')))
        .data!;
    expect(text, 'daemon boom');
    expect(text, isNot(contains('allow_remote_config')));
  });

  testWidgets('mcp servers section sits before config files and renders '
      'server rows', (tester) async {
    final sections = daemonSettingsSections();
    final ids = sections.map((section) => section.id).toList();
    expect(ids.indexOf('mcp'), greaterThan(ids.indexOf('session-aging')));
    expect(ids.indexOf('mcp'), ids.indexOf('files') - 1);
    final mcp = sections.firstWhere((section) => section.id == 'mcp');
    expect(mcp.label, 'mcp servers');
    expect(mcp.icon, Icons.hub_outlined);
    expect(mcp.bodyBuilder, isNotNull);
    expect(mcp.help, contains('mcp'));

    final client = _StubDaemonClient();
    await _pumpHub(tester, client, sections);
    await _selectSection(tester, 'mcp servers');

    expect(find.byKey(const ValueKey('mcp-servers-section')), findsOneWidget);
    expect(find.byKey(const ValueKey('mcp-add-server')), findsOneWidget);
    final row = find.byKey(const ValueKey('mcp-server-row-alpha'));
    expect(row, findsOneWidget);
    expect(
      find.descendant(of: row, matching: find.text('active')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: row, matching: find.text('alpha tools')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: row, matching: find.text('4 requests, 0 errors')),
      findsOneWidget,
    );
    // Dispose the section so its 5 second poll timer is cancelled.
    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump();
  });
}
