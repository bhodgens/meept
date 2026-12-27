// Regression tests for issues #341-#347 on the Flutter settings surface.
//
// 2026-12-27 fixwave 22 (settings lane). Each group names the issue it pins:
//   #341 tui-only client config keys marked disabled with a hint,
//   #342 legacy SettingsPanel raw meept.json5 save refreshes sibling editors,
//   #343 legacy panel dead STT fields removed, token storage calls guarded,
//        client_prefs_editor rolls choice values back on a failed save,
//   #344 background rows use the hub dirty model with save-bar retry/discard,
//   #345 connection rows carry dirty state and guard exit/section switches,
//   #346 a partial orchestrator payload hydrates daemon defaults, clean,
//   #347 a non-schema stored choice value renders with an explicit hint.
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_form_builder/flutter_form_builder.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/features/settings/main_config_editor.dart';
import 'package:meept_ui/features/settings/orchestrator_config_editor.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_daemon_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_model.dart';
import 'package:meept_ui/features/settings/settings_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/tool_exit_guard.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:shared_preferences/shared_preferences.dart';

const List<String> _tuiOnlyKeys = <String>[
  'notifications.do_not_disturb',
  'keybindings.escape_behavior',
  'keybindings.command_mode',
  'vim.enabled',
  'rendering.show_header',
  'rendering.sidebar_animation',
  'rendering.sidebar.show_metrics',
  'rendering.sidebar.show_activity_feed',
  'chat.scroll_speed',
  'chat.auto_copy_on_release',
];

const Map<String, dynamic> _defaultClientConfig = <String, dynamic>{
  'rendering': <String, dynamic>{
    'ui_theme': 'meept',
    'background_image': true,
    'background_image_file': '',
    'markdown': true,
    'syntax_highlighting': true,
    'word_wrap': true,
    'show_header': true,
    'sidebar_animation': true,
    'sidebar': <String, dynamic>{
      'show_metrics': true,
      'show_activity_feed': true,
    },
    'time_display': 'daemon',
  },
  'chat': <String, dynamic>{
    'verbosity': 'normal',
    'liveness_timeout_seconds': 120,
    'scroll_speed': 3,
    'auto_copy_on_release': false,
  },
  'session': <String, dynamic>{'auto_resume': true, 'default_name': 'default'},
  'stt': <String, dynamic>{
    'enabled': false,
    'engine': 'whisper',
    'language': 'en',
    'auto_send': false,
  },
  'tts': <String, dynamic>{
    'enabled': false,
    'engine': 'piper',
    'voice': 'default',
    'behavior': <String, dynamic>{
      'interrupt_on_new_msg': false,
      'queue_messages': false,
    },
  },
  'keybindings': <String, dynamic>{
    'escape_behavior': 'cancel',
    'command_mode': 'ctrl',
  },
  'vim': <String, dynamic>{'enabled': false},
  'notifications': <String, dynamic>{'do_not_disturb': false},
};

const Map<String, dynamic> _fullOrchestrator = <String, dynamic>{
  'max_plan_steps': 12,
  'max_research_steps': 6,
  'planner_timeout': 180,
  'max_steps_per_phase': 8,
  'max_phases': 4,
  'max_handoff_steps': 10,
  'handoff_use_amendment': true,
  'ambiguity_threshold': 0.25,
  'interview_ambiguity_threshold': 0.35,
  'token_budget_alert': 50000,
};

/// Stub daemon covering every config endpoint the settings surface reads or
/// writes. PATCH failures are switchable so failure/retry flows are real.
class _FixClient extends SdkApiClient {
  _FixClient({
    String? clientJson,
    String? mainText,
    Map<String, dynamic>? orchestrator,
  }) : clientJson = clientJson ?? jsonEncode(_defaultClientConfig),
       mainText =
           mainText ??
           '{\n  "log_level": "info",\n  "multiuser": {"enabled": false}\n}',
       orchestrator = Map<String, dynamic>.from(
         orchestrator ?? _fullOrchestrator,
       ),
       super(host: 'localhost', port: 8081);

  String clientJson;
  String mainText;
  Map<String, dynamic> orchestrator;

  final List<Map<String, dynamic>> patches = <Map<String, dynamic>>[];
  bool failPatch = false;
  int patchesToFail = 0;
  int currentPatches = 0;

  final List<String> savedClientRaws = <String>[];
  Map<String, dynamic>? lastSavedOrchestrator;

  @override
  Future<String> getClientConfig() async => clientJson;

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    patches.add(patch);
    currentPatches = patches.length;
    if (failPatch || patchesToFail > 0) {
      if (patchesToFail > 0) patchesToFail--;
      throw SdkApiException(
        message: 'daemon refused the patch',
        statusCode: 500,
      );
    }
    final cfg = parseClientConfig(clientJson);
    _deepMerge(cfg, patch);
    clientJson = jsonEncode(cfg);
  }

  @override
  Future<void> saveClientConfig(String content) async {
    savedClientRaws.add(content);
    clientJson = content;
  }

  @override
  Future<String> getModelsConfig() async => '{"default": "qa-local"}';

  @override
  Future<void> saveModelsConfig(String content) async {}

  @override
  Future<String> getMenubarConfig() async => '{"items": []}';

  @override
  Future<void> saveMenubarConfig(String content) async {}

  @override
  Future<MainConfigFile> getMainConfig() async => MainConfigFile(
    path: '/tmp/meept.json5',
    content: mainText,
    writable: true,
  );

  @override
  Future<void> saveMainConfig(String content) async {
    mainText = content;
    try {
      final parsed = jsonDecode(content);
      if (parsed is Map) {
        final orch = parsed['orchestrator'];
        if (orch is Map) {
          orchestrator = <String, dynamic>{
            ...orchestrator,
            ...Map<String, dynamic>.from(orch),
          };
        }
      }
    } catch (_) {
      // The legacy stub only needs the JSON-shaped test payloads.
    }
  }

  @override
  Future<Map<String, dynamic>> getOrchestratorConfig() async =>
      Map<String, dynamic>.from(orchestrator);

  @override
  Future<Map<String, dynamic>> saveOrchestratorConfig(
    Map<String, dynamic> oc,
  ) async {
    lastSavedOrchestrator = Map<String, dynamic>.from(oc);
    orchestrator = Map<String, dynamic>.from(oc);
    return oc;
  }

  void _deepMerge(Map<String, dynamic> base, Map<String, dynamic> patch) {
    for (final entry in patch.entries) {
      final value = entry.value;
      if (value is Map<String, dynamic> &&
          base[entry.key] is Map<String, dynamic>) {
        _deepMerge(base[entry.key] as Map<String, dynamic>, value);
      } else {
        base[entry.key] = value;
      }
    }
  }
}

const MethodChannel _secureChannel = MethodChannel(
  'plugins.it_nomads.com/flutter_secure_storage',
);

String? _storedKey;
bool _throwOnSecureRead = false;
bool _failSecureWrites = false;

Future<ProviderContainer> _pumpHub(
  WidgetTester tester,
  _FixClient client, {
  List<SettingsSection>? sections,
  bool load = true,
}) async {
  tester.view.physicalSize = const Size(1600, 1600);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: SettingsHub(
            sections:
                sections ??
                <SettingsSection>[
                  ...clientSettingsSections(),
                  ...daemonSettingsSections(),
                ],
          ),
        ),
      ),
    ),
  );
  await tester.pump();
  if (load) {
    await container.read(clientConfigProvider.notifier).load();
    await tester.pumpAndSettle();
  }
  return container;
}

Future<void> _selectSection(WidgetTester tester, String id) async {
  await tester.tap(find.byKey(ValueKey('settings-section-$id')));
  await tester.pumpAndSettle();
}

Finder _row(String key) => find.byKey(ValueKey('settings-row-$key'));

Finder _fieldIn(String rowKey) =>
    find.descendant(of: _row(rowKey), matching: find.byType(TextField));

Finder _switchIn(String rowKey) =>
    find.descendant(of: _row(rowKey), matching: find.byType(Switch));

Future<void> _tapVisible(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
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

Finder _orchField(String label) => find.byWidgetPredicate(
  (w) => w is TextField && w.decoration?.labelText == label,
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUpAll(() async {
    SharedPreferences.setMockInitialValues(<String, Object>{
      'api_host': 'localhost',
      'api_port': 8081,
    });
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(_secureChannel, (call) async {
          switch (call.method) {
            case 'read':
              if (_throwOnSecureRead) {
                throw PlatformException(
                  code: 'unavailable',
                  message: 'secure storage unavailable',
                );
              }
              return _storedKey;
            case 'write':
              if (_failSecureWrites) {
                throw PlatformException(
                  code: 'unavailable',
                  message: 'secure storage unavailable',
                );
              }
              final args = Map<String, dynamic>.from(call.arguments as Map);
              _storedKey = args['value'] as String?;
              return null;
            case 'delete':
              _storedKey = null;
              return null;
            case 'deleteAll':
              _storedKey = null;
              return null;
            case 'containsKey':
              return _storedKey != null;
            case 'readAll':
              return <String, String>{
                if (_storedKey != null) 'api_key': _storedKey!,
              };
          }
          return null;
        });
    await StorageService.instance.init();
  });

  setUp(() {
    _throwOnSecureRead = false;
    _failSecureWrites = false;
  });

  // -------------------------------------------------------------------------
  // #341 - tui-only client config keys
  // -------------------------------------------------------------------------
  group('#341 tui-only client keys', () {
    test(
      'the ten terminal-client keys stay in the catalogue marked tuiOnly',
      () {
        final rows = <String, SettingRowSpec>{};
        for (final section in clientSettingsSections()) {
          for (final topic in section.topics) {
            for (final row in topic.rows) {
              rows[row.key] = row;
            }
          }
        }
        for (final key in _tuiOnlyKeys) {
          expect(
            rows.containsKey(key),
            isTrue,
            reason: '$key must stay listed',
          );
          expect(
            rows[key]!.tuiOnly,
            isTrue,
            reason: '$key has no GUI consumer and must be tui-only',
          );
        }
        // Config keys are intact: the row key is still the dotted client key.
        for (final key in _tuiOnlyKeys) {
          expect(rows[key]!.key, key);
        }
        // A GUI-consumed row is not marked tui-only.
        expect(rows['rendering.markdown']!.tuiOnly, isFalse);
      },
    );

    testWidgets('tui-only rows render disabled with an explicit hint', (
      tester,
    ) async {
      final client = _FixClient();
      await _pumpHub(
        tester,
        client,
        sections: clientSettingsSections(),
        load: true,
      );
      for (final section in clientSettingsSections()) {
        await _selectSection(tester, section.id);
        for (final topic in section.topics) {
          for (final row in topic.rows) {
            if (!row.tuiOnly) continue;
            final rowFinder = _row(row.key);
            await tester.ensureVisible(rowFinder);
            await tester.pumpAndSettle();
            expect(
              find.descendant(
                of: rowFinder,
                matching: find.textContaining('tui only'),
              ),
              findsOneWidget,
              reason: '${row.key} must carry the tui-only hint',
            );
            final switchFinder = find.descendant(
              of: rowFinder,
              matching: find.byType(Switch),
            );
            if (switchFinder.evaluate().isNotEmpty) {
              expect(
                tester.widget<Switch>(switchFinder).onChanged,
                isNull,
                reason: '${row.key} switch must be disabled',
              );
            }
            final dropdownFinder = find.descendant(
              of: rowFinder,
              matching: find.byType(DropdownButton<String>),
            );
            if (dropdownFinder.evaluate().isNotEmpty) {
              expect(
                tester.widget<DropdownButton<String>>(dropdownFinder).onChanged,
                isNull,
                reason: '${row.key} dropdown must be disabled',
              );
            }
            final fieldFinder = find.descendant(
              of: rowFinder,
              matching: find.byType(TextField),
            );
            if (fieldFinder.evaluate().isNotEmpty) {
              expect(
                tester.widget<TextField>(fieldFinder).enabled,
                isFalse,
                reason: '${row.key} text field must be disabled',
              );
            }
          }
        }
      }
      expect(client.patches, isEmpty);
    });
  });

  // -------------------------------------------------------------------------
  // #342 - legacy panel main-config save refreshes sibling editors
  // -------------------------------------------------------------------------
  group('#342 legacy panel sibling refresh', () {
    testWidgets('saving meept.json5 updates the mounted orchestrator and users '
        'editors', (tester) async {
      tester.view.physicalSize = const Size(1200, 5000);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final client = _FixClient();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: const MaterialApp(
            home: Scaffold(body: SizedBox(width: 1100, child: SettingsPanel())),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(find.byType(OrchestratorConfigEditor), findsOneWidget);
      final orchStateBefore = tester.state(
        find.byType(OrchestratorConfigEditor),
      );
      expect(
        tester.widget<TextField>(_orchField('max plan steps')).controller?.text,
        '12',
      );
      expect(find.text('multi-user: off'), findsOneWidget);

      // Switch the panel to the raw meept.json5 editor and save a file that
      // changes both the orchestrator block and multiuser.enabled.
      await tester.tap(find.text('meept.json5'));
      await tester.pumpAndSettle();
      final next = jsonEncode(<String, dynamic>{
        'log_level': 'debug',
        'multiuser': {'enabled': true},
        'orchestrator': {'max_plan_steps': 25},
      });
      await tester.enterText(find.byKey(mainConfigTextKey), next);
      await tester.pump();
      await tester.tap(find.byKey(mainConfigSaveKey));
      await tester.pumpAndSettle();

      // Same mounted editor state: the refresh is a reload, not a remount.
      expect(
        identical(
          tester.state(find.byType(OrchestratorConfigEditor)),
          orchStateBefore,
        ),
        isTrue,
      );
      expect(
        tester.widget<TextField>(_orchField('max plan steps')).controller?.text,
        '25',
      );
      expect(find.text('multi-user: on'), findsOneWidget);
    });
  });

  // -------------------------------------------------------------------------
  // #343 - legacy remnants
  // -------------------------------------------------------------------------
  group('#343 legacy panel remnants', () {
    testWidgets('dead speech-to-text controls are gone and token storage '
        'failures are guarded', (tester) async {
      tester.view.physicalSize = const Size(1200, 5000);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final client = _FixClient();

      // A throwing keychain read must not crash the panel (issue #343).
      _throwOnSecureRead = true;
      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: const MaterialApp(
            home: Scaffold(body: SizedBox(width: 1100, child: SettingsPanel())),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('connection'), findsOneWidget);
      // Dead STT fields from the retired form section are gone.
      expect(find.text('speech-to-text'), findsNothing);
      expect(find.text('auto-send'), findsNothing);
      expect(find.text('stt_enabled'), findsNothing);
      _throwOnSecureRead = false;

      // A throwing keychain write shows a snackbar instead of throwing.
      _failSecureWrites = true;
      final tokenField = find.byWidgetPredicate(
        (w) => w is FormBuilderTextField && w.name == SettingsFields.apiKey,
      );
      await tester.ensureVisible(tokenField);
      await tester.pumpAndSettle();
      await tester.enterText(tokenField, 'valid-token-1234');
      await tester.pump();
      final saveToken = find.widgetWithText(ElevatedButton, 'save token');
      await tester.ensureVisible(saveToken);
      await tester.pumpAndSettle();
      await tester.tap(saveToken);
      await tester.pumpAndSettle();
      expect(find.textContaining('could not save token:'), findsOneWidget);
      _failSecureWrites = false;
    });
  });

  // -------------------------------------------------------------------------
  // #344 - background rows use the hub dirty model
  // -------------------------------------------------------------------------
  group('#344 background rows retry/discard', () {
    testWidgets('a failed background show write can be discarded', (
      tester,
    ) async {
      final client = _FixClient()..failPatch = true;
      await _pumpHub(tester, client, sections: clientSettingsSections());
      await _selectSection(tester, 'appearance');

      await _tapVisible(tester, _switchIn('rendering.background_image'));
      expect(
        find.byKey(const ValueKey('settings-error-banner')),
        findsOneWidget,
      );
      expect(
        find.textContaining(
          'could not save show background image: daemon refused the patch',
        ),
        findsOneWidget,
      );
      expect(find.text('1 unsaved change'), findsOneWidget);
      // Optimistic value stays visible while the failed write awaits retry.
      expect(
        tester.widget<Switch>(_switchIn('rendering.background_image')).value,
        isFalse,
      );

      await _tapVisible(tester, find.widgetWithText(TextButton, 'discard'));
      expect(find.text('1 unsaved change'), findsNothing);
      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
      expect(
        tester.widget<Switch>(_switchIn('rendering.background_image')).value,
        isTrue,
      );
      // Only the refused PATCH was attempted; discard wrote nothing more.
      expect(client.patches, hasLength(1));
    });

    testWidgets('a failed background select clear retries through the save '
        'bar', (tester) async {
      final config = jsonDecode(jsonEncode(_defaultClientConfig)) as Map;
      (config['rendering'] as Map)['background_image_file'] = 'sunset.png';
      final client = _FixClient(clientJson: jsonEncode(config))
        ..failPatch = true;
      await _pumpHub(tester, client, sections: clientSettingsSections());
      await _selectSection(tester, 'appearance');

      final select = find.descendant(
        of: _row('rendering.background_image_file'),
        matching: find.byType(DropdownButton<String>),
      );
      expect(tester.widget<DropdownButton<String>>(select).value, 'sunset.png');
      await _tapVisible(tester, select);
      await tester.tap(find.text('gui-bg (built in)').last);
      await tester.pumpAndSettle();

      expect(
        find.textContaining(
          'could not save background image: daemon refused the patch',
        ),
        findsOneWidget,
      );
      expect(find.text('1 unsaved change'), findsOneWidget);
      expect(
        tester.widget<DropdownButton<String>>(select).value,
        'gui-bg (built in)',
      );

      client.failPatch = false;
      await _tapVisible(tester, find.widgetWithText(FilledButton, 'save'));
      expect(client.patches.last, {
        'rendering': {'background_image_file': ''},
      });
      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
      expect(find.text('1 unsaved change'), findsNothing);
      expect(
        tester.widget<DropdownButton<String>>(select).value,
        'gui-bg (built in)',
      );
    });
  });

  // -------------------------------------------------------------------------
  // #345 - connection rows dirty state + exit/section guard
  // -------------------------------------------------------------------------
  group('#345 connection dirty guard', () {
    testWidgets('a typed host shows a dirty hint, guards exit, and saves on '
        'enter', (tester) async {
      final client = _FixClient();
      final container = await _pumpHub(
        tester,
        client,
        sections: clientSettingsSections(),
      );
      final registry = container.read(toolExitGuardProvider);
      expect(await registry.guard!(), isTrue);

      final hostField = _fieldIn('connection-host');
      await _enterVisible(tester, hostField, 'dirty-host.example');
      expect(find.text('unsaved change - press enter to save'), findsOneWidget);
      expect(find.textContaining('unsaved change'), findsOneWidget);

      final pending = registry.requestExit();
      await tester.pumpAndSettle();
      expect(find.text('discard unsaved edits?'), findsOneWidget);
      expect(
        find.textContaining('you have unsaved changes in settings'),
        findsOneWidget,
      );
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(await pending, isFalse);
      expect(
        tester
            .widget<EditableText>(
              find.descendant(
                of: hostField,
                matching: find.byType(EditableText),
              ),
            )
            .controller
            .text,
        'dirty-host.example',
      );

      // Enter saves and clears the dirty guard.
      await tester.enterText(hostField, 'dirty-host.example');
      await tester.pump();
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.textContaining('saved dirty-host.example'), findsOneWidget);
      expect(find.text('unsaved change - press enter to save'), findsNothing);
      expect(await registry.guard!(), isTrue);
    });

    testWidgets('a typed port guards a section switch and cancel keeps the '
        'draft', (tester) async {
      final client = _FixClient();
      await _pumpHub(tester, client, sections: clientSettingsSections());
      final currentPort = StorageService.instance.getApiPort() ?? 8081;
      final draft = currentPort == 9090 ? 9091 : 9090;
      final portField = _fieldIn('connection-port');
      await _enterVisible(tester, portField, '$draft');
      expect(
        tester
            .widget<EditableText>(
              find.descendant(
                of: portField,
                matching: find.byType(EditableText),
              ),
            )
            .controller
            .text,
        '$draft',
      );

      await tester.tap(
        find.byKey(const ValueKey('settings-section-appearance')),
      );
      await tester.pumpAndSettle();
      expect(
        find.textContaining('switching sections discards them'),
        findsOneWidget,
      );
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('settings-section-connection')),
        findsOneWidget,
      );
      expect(
        tester
            .widget<EditableText>(
              find.descendant(
                of: portField,
                matching: find.byType(EditableText),
              ),
            )
            .controller
            .text,
        '$draft',
      );

      // Discarding switches sections and drops the draft.
      await tester.tap(
        find.byKey(const ValueKey('settings-section-appearance')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('discard'));
      await tester.pumpAndSettle();
      expect(find.text('palette'), findsWidgets);
    });

    testWidgets('a typed token also guards exit until saved or cleared', (
      tester,
    ) async {
      final client = _FixClient();
      final container = await _pumpHub(
        tester,
        client,
        sections: clientSettingsSections(),
      );
      final tokenField = _fieldIn('connection-token');
      await _enterVisible(tester, tokenField, 'valid-token-1234');
      expect(find.text('unsaved change - press enter to save'), findsOneWidget);
      final registry = container.read(toolExitGuardProvider);
      final pending = registry.requestExit();
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsOneWidget);
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(await pending, isFalse);
    });
  });

  // -------------------------------------------------------------------------
  // #346 - partial orchestrator payload
  // -------------------------------------------------------------------------
  group('#346 partial orchestrator payload', () {
    testWidgets('missing keys hydrate daemon defaults without dirty/error '
        'state', (tester) async {
      final client = _FixClient(
        orchestrator: <String, dynamic>{
          'max_plan_steps': 15,
          'ambiguity_threshold': 0.4,
        },
      );
      await _pumpHub(tester, client);
      await _selectSection(tester, 'orchestrator');

      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-max_plan_steps')),
            )
            .controller!
            .text,
        '15',
      );
      // Missing keys render their daemon defaults.
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-max_research_steps')),
            )
            .controller!
            .text,
        '3',
      );
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-planner_timeout')),
            )
            .controller!
            .text,
        '120',
      );
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-token_budget_alert')),
            )
            .controller!
            .text,
        '5000',
      );
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-ambiguity_threshold')),
            )
            .controller!
            .text,
        '0.4',
      );
      // No inline validation error, no dirty save bar on load.
      expect(find.text('enter a number'), findsNothing);
      expect(find.text('enter a whole number'), findsNothing);
      expect(find.byKey(const ValueKey('orch-save')), findsNothing);

      // Saving an edited field writes the hydrated defaults with it.
      await _enterVisible(
        tester,
        find.byKey(const ValueKey('orch-field-orch-max_plan_steps')),
        '20',
      );
      await tester.pump();
      await _tapVisible(tester, find.byKey(const ValueKey('orch-save')));
      expect(client.lastSavedOrchestrator?['max_plan_steps'], 20);
      expect(client.lastSavedOrchestrator?['max_research_steps'], 3);
      expect(client.lastSavedOrchestrator?['planner_timeout'], 120);
      expect(client.lastSavedOrchestrator?['ambiguity_threshold'], 0.4);
      expect(client.lastSavedOrchestrator?['handoff_use_amendment'], false);
      expect(client.lastSavedOrchestrator?['token_budget_alert'], 5000);
    });
  });

  // -------------------------------------------------------------------------
  // #347 - non-schema stored choice values
  // -------------------------------------------------------------------------
  group('#347 stored choice values outside the schema', () {
    testWidgets('a non-schema choice shows an explicit hint and is replaced by '
        'a supported pick', (tester) async {
      final client = _FixClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'speech');

      final voiceRow = _row('tts.voice');
      final voice = find.descendant(
        of: voiceRow,
        matching: find.byType(DropdownButton<String>),
      );
      expect(tester.widget<DropdownButton<String>>(voice).value, 'default');
      expect(
        find.descendant(
          of: voiceRow,
          matching: find.textContaining(
            "stored value 'default' is not a supported option",
          ),
        ),
        findsOneWidget,
      );
      // Tolerant pass-through: loading never rewrites the stored value.
      expect(client.patches, isEmpty);

      await _tapVisible(tester, voice);
      await tester.tap(find.text('amy').last);
      await tester.pumpAndSettle();
      expect(client.patches.last, {
        'tts': {'voice': 'amy'},
      });
      expect(tester.widget<DropdownButton<String>>(voice).value, 'amy');
      expect(
        find.textContaining("stored value 'default' is not a supported option"),
        findsNothing,
      );
    });

    testWidgets('a tui-only non-schema choice carries both markers and stays '
        'disabled', (tester) async {
      final client = _FixClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'keybindings');
      final escapeRow = _row('keybindings.escape_behavior');
      final escapeHint = find.descendant(
        of: escapeRow,
        matching: find.textContaining('tui only'),
      );
      expect(escapeHint, findsOneWidget);
      expect(
        tester.widget<Text>(escapeHint).data,
        contains("stored value 'cancel' is not a supported option"),
      );
      expect(
        tester
            .widget<DropdownButton<String>>(
              find.descendant(
                of: escapeRow,
                matching: find.byType(DropdownButton<String>),
              ),
            )
            .onChanged,
        isNull,
      );
      expect(client.patches, isEmpty);
    });
  });
}
