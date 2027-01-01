// QA/UAT sweep of the Flutter settings surface against the reusable mock
// dataset (tool/mock_daemon/mock_dataset.json). Every flow drives the real
// widgets (SettingsHub, client/daemon sections, users row, background rows,
// orchestrator body, config file cards) through stub SdkApiClient responses
// shaped like the dataset, so the tests pin what a user sees and what is
// PATCHed/PUT/POSTed.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import '../support/material_finders.dart';

import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/features/settings/background_picker.dart';
import 'package:meept_ui/features/settings/json5_ish.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_daemon_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_model.dart';
import 'package:meept_ui/features/settings/settings_row.dart';
import 'package:meept_ui/features/settings/users_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/tool_exit_guard.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/widgets/command_menu.dart';

import '../support/hermetic_sdk_client.dart';

/// Locates the reusable mock dataset from the Flutter package root (the test
/// CWD is ui/flutter_ui).
Map<String, dynamic> _loadDatasetConfig() {
  var dir = Directory.current;
  for (var i = 0; i < 8; i++) {
    final candidate = File(
      '${dir.path}${Platform.pathSeparator}tool${Platform.pathSeparator}'
      'mock_daemon${Platform.pathSeparator}mock_dataset.json',
    );
    if (candidate.existsSync()) {
      final root = jsonDecode(candidate.readAsStringSync()) as Map;
      return Map<String, dynamic>.from(root['config'] as Map);
    }
    dir = dir.parent;
  }
  throw StateError('tool/mock_daemon/mock_dataset.json not found');
}

late Map<String, dynamic> datasetConfig;
late Map<String, dynamic> datasetClient;
late String datasetMainJson5;
late String datasetModelsJson5;
late String datasetMenubarJson5;
late Map<String, dynamic> datasetOrchestrator;

void _loadDataset() {
  datasetConfig = _loadDatasetConfig();
  datasetClient = decodeJson5Object(datasetConfig['client_json5'] as String);
  datasetMainJson5 = datasetConfig['main_json5'] as String;
  datasetModelsJson5 = datasetConfig['models_json5'] as String;
  datasetMenubarJson5 = datasetConfig['menubar_json5'] as String;
  datasetOrchestrator = Map<String, dynamic>.from(
    datasetConfig['orchestrator'] as Map,
  );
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

/// Stub daemon whose config endpoints serve the mock dataset values.
class _QaConfigClient extends HermeticSdkClient {
  _QaConfigClient()
    : clientJson = jsonEncode(datasetClient),
      mainText = datasetMainJson5,
      modelsText = datasetModelsJson5,
      menubarText = datasetMenubarJson5,
      orchestrator = Map<String, dynamic>.from(datasetOrchestrator),
      super(host: 'localhost', port: 8081);

  String clientJson;
  String mainText;
  String modelsText;
  String menubarText;
  Map<String, dynamic> orchestrator;

  final List<Map<String, dynamic>> patches = [];
  final List<String> savedClientRaws = [];
  Map<String, dynamic>? lastSavedOrchestrator;
  int clientLoads = 0;

  bool failLoad = false;
  bool failPatch = false;
  int patchesToFail = 0;
  bool failOrchestratorLoad = false;
  bool failOrchestratorSave = false;
  SdkApiException? mainSaveError;

  Completer<void>? loadGate;
  Completer<void>? patchGate;

  @override
  Future<String> getClientConfig() async {
    clientLoads++;
    if (loadGate != null && !loadGate!.isCompleted) await loadGate!.future;
    if (failLoad) {
      throw SdkApiException(message: 'daemon unreachable', statusCode: 503);
    }
    return clientJson;
  }

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    patches.add(patch);
    if (patchGate != null && !patchGate!.isCompleted) await patchGate!.future;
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
    final parsed = parseClientConfig(content);
    _deepMerge(parsed, const <String, dynamic>{});
    clientJson = content;
  }

  @override
  Future<String> getModelsConfig() async => modelsText;

  @override
  Future<void> saveModelsConfig(String content) async {
    modelsText = content;
  }

  @override
  Future<String> getMenubarConfig() async => menubarText;

  @override
  Future<void> saveMenubarConfig(String content) async {
    menubarText = content;
  }

  @override
  Future<MainConfigFile> getMainConfig() async => MainConfigFile(
    path: '/Volumes/tmp/meept-mock/meept.json5',
    content: mainText,
    writable: true,
  );

  @override
  Future<void> saveMainConfig(String content) async {
    if (mainSaveError != null) throw mainSaveError!;
    mainText = content;
  }

  @override
  Future<Map<String, dynamic>> getOrchestratorConfig() async {
    if (failOrchestratorLoad) {
      throw SdkApiException(message: 'orchestrator blocked', statusCode: 500);
    }
    return orchestrator;
  }

  @override
  Future<Map<String, dynamic>> saveOrchestratorConfig(
    Map<String, dynamic> oc,
  ) async {
    if (failOrchestratorSave) {
      throw SdkApiException(message: 'orchestrator refused', statusCode: 500);
    }
    lastSavedOrchestrator = oc;
    orchestrator = oc;
    return oc;
  }
}

/// TTS notifier stub that records every live-sync call.
class _RecordingTtsNotifier extends StateNotifier<TtsState>
    implements TtsNotifier {
  _RecordingTtsNotifier() : super(TtsState.idle);

  final List<String> calls = <String>[];
  bool _enabled = false;

  @override
  bool get enabled => _enabled;
  @override
  bool get isAvailable => false;
  @override
  bool get isSpeaking => false;

  @override
  Future<bool> initialize() async => true;
  @override
  Future<void> speak(String text) async {}
  @override
  Future<void> stop() async {}
  @override
  Future<void> setVolume(double volume) async {}
  @override
  Future<void> setSpeed(double speed) async {}
  @override
  Future<void> setPitch(double pitch) async {}
  @override
  Future<void> setVoice(String voiceName) async {
    calls.add('voice:$voiceName');
  }

  @override
  Future<List<Map<String, dynamic>>> getVoices() async => [];
  @override
  Future<void> setEnabled(bool value) async {
    _enabled = value;
    calls.add('enabled:$value');
  }

  @override
  Future<void> setBehaviorSettings({
    required bool interrupt,
    required bool queue,
    int? maxQueueSize,
  }) async {
    calls.add('behavior:$interrupt:$queue');
  }

  @override
  Future<void> toggleTts() async {}
}

Future<ProviderContainer> _pumpHub(
  WidgetTester tester,
  _QaConfigClient client, {
  List<SettingsSection>? sections,
  List<Override> overrides = const <Override>[],
}) async {
  tester.view.physicalSize = const Size(1600, 1600);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client), ...overrides],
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
  return container;
}

Future<void> _selectSection(WidgetTester tester, String id) async {
  await tester.tap(find.byKey(ValueKey('settings-section-$id')));
  await tester.pumpAndSettle();
}

Finder _row(String key) => find.byKey(ValueKey('settings-row-$key'));

Finder _fieldIn(WidgetTester tester, String rowKey) =>
    find.descendant(of: _row(rowKey), matching: find.byType(TextField));

Finder _switchIn(String rowKey) =>
    find.descendant(of: _row(rowKey), matching: find.byType(Switch));

String _textValue(WidgetTester tester, String rowKey) {
  final fields = tester
      .widgetList<TextField>(_fieldIn(tester, rowKey))
      .toList();
  return fields.single.controller?.text ?? '';
}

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

void main() {
  setUpAll(_loadDataset);

  group('data sweep', () {
    test('section and topic copy is lowercase with hyphens, not em dashes', () {
      final allSections = <SettingsSection>[
        ...clientSettingsSections(),
        ...daemonSettingsSections(),
      ];
      final visible = <String>[];
      for (final section in allSections) {
        visible.addAll([section.label, section.help]);
        for (final topic in section.topics) {
          visible.addAll([topic.title, topic.help]);
          for (final row in topic.rows) {
            visible.add(row.label);
            visible.add(row.help);
            if (row.hint != null) visible.add(row.hint!);
            visible.addAll(row.options);
          }
        }
      }
      for (final text in visible) {
        expect(text.trim(), isNotEmpty);
        expect(
          text.contains('—') || text.contains('–'),
          isFalse,
          reason: 'em/en dash in UI copy: "$text"',
        );
        expect(
          text.trimLeft().startsWith(RegExp('[A-Z]')),
          isFalse,
          reason: 'UI copy should start lowercase: "$text"',
        );
      }
    });

    test('row keys are unique, dotted bindable rows patch client config', () {
      final keys = <String>{};
      for (final section in <SettingsSection>[
        ...clientSettingsSections(),
        ...daemonSettingsSections(),
      ]) {
        for (final topic in section.topics) {
          for (final row in topic.rows) {
            expect(
              keys.add(row.key),
              isTrue,
              reason: 'duplicate row key ${row.key} in ${section.id}',
            );
            if (section.id == 'connection' ||
                section.id == 'appearance' ||
                section.id == 'chat' ||
                section.id == 'speech' ||
                section.id == 'notifications' ||
                section.id == 'keybindings') {
              expect(
                row.key.contains('.') ||
                    row.rowBuilder != null ||
                    row.key.startsWith('connection-') ||
                    row.key.startsWith('background-'),
                isTrue,
                reason: 'client row ${row.key} has no binding',
              );
            }
            if (row.kind == SettingKind.choice && row.initial != null) {
              expect(
                row.options.contains(row.initial),
                isTrue,
                reason:
                    'initial "${row.initial}" missing from options for '
                    '${row.key}',
              );
            }
          }
        }
      }
    });

    test('every editable client row carries help copy for its info badge', () {
      for (final section in clientSettingsSections()) {
        for (final topic in section.topics) {
          for (final row in topic.rows) {
            expect(row.help.trim(), isNotEmpty);
          }
        }
      }
    });
  });

  group('json5 decoder', () {
    test('parses the mock dataset json5 configs', () {
      expect(datasetClient['rendering']['ui_theme'], 'meept');
      expect(datasetClient['session']['default_name'], 'new session');
      final main = decodeJson5Object(datasetMainJson5);
      expect(main['multiuser']['enabled'], isFalse);
      expect(main['orchestrator']['max_plan_steps'], 12);
      final models = decodeJson5Object(datasetModelsJson5);
      expect(models['default'], 'qa-local');
      final menubar = decodeJson5Object(datasetMenubarJson5);
      expect((menubar['items'] as List).length, 2);
    });

    test('keeps comment markers inside quoted strings', () {
      final parsed = decodeJson5Object('''
{
  // leading comment
  endpoint: 'http://127.0.0.1:9000/v1', // trailing
  /* block */
  "note": "a // b /* c */", /* tail */
}
''');
      expect(parsed['endpoint'], 'http://127.0.0.1:9000/v1');
      expect(parsed['note'], 'a // b /* c */');
    });

    test('rejects a non-object', () {
      expect(() => decodeJson5Object('[1, 2]'), throwsFormatException);
      expect(() => decodeJson5Object('not json'), throwsFormatException);
    });
  });

  group('hub load lifecycle', () {
    testWidgets('text and number fields follow stored values loaded after '
        'first paint', (tester) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      expect(
        find.byKey(const ValueKey('settings-loading-strip')),
        findsNothing,
      );

      // Build the chat and keybindings fields BEFORE the load resolves, as
      // SettingsPage does (load is kicked off in a post-mount microtask).
      await _selectSection(tester, 'chat');
      await _selectSection(tester, 'keybindings');
      expect(_textValue(tester, 'keybindings.command_mode'), 'ctrl+x');

      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();

      // Stored dataset values replace the row fallbacks.
      expect(_textValue(tester, 'keybindings.command_mode'), 'ctrl');
      await _selectSection(tester, 'chat');
      expect(_textValue(tester, 'session.default_name'), 'new session');
      expect(_textValue(tester, 'chat.scroll_speed'), '3');
      expect(_textValue(tester, 'chat.liveness_timeout_seconds'), '120');
    });

    testWidgets('shows a loading strip, then a retryable load error banner '
        'when the daemon is unreachable', (tester) async {
      final client = _QaConfigClient()
        ..loadGate = Completer<void>()
        ..failLoad = true;
      final container = await _pumpHub(tester, client);

      final pending = container.read(clientConfigProvider.notifier).load();
      await tester.pump();
      expect(
        find.byKey(const ValueKey('settings-loading-strip')),
        findsOneWidget,
      );
      expect(find.text('loading saved settings...'), findsOneWidget);

      client.loadGate!.complete();
      await pending;
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('settings-loading-strip')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('settings-load-error-banner')),
        findsOneWidget,
      );
      expect(
        find.textContaining(
          'could not load saved settings: daemon unreachable',
        ),
        findsOneWidget,
      );

      // Retry succeeds and clears the banner.
      client.failLoad = false;
      await tester.tap(find.text('retry'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('settings-load-error-banner')),
        findsNothing,
      );
    });

    testWidgets('stored choice values outside the offered list still render', (
      tester,
    ) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();

      await _selectSection(tester, 'keybindings');
      final escape = tester.widget<MeeptSelect<String>>(
        find.descendant(
          of: _row('keybindings.escape_behavior'),
          matching: find.byType(MeeptSelect<String>),
        ),
      );
      expect(escape.value, 'cancel');

      await _selectSection(tester, 'speech');
      final voice = tester.widget<MeeptSelect<String>>(
        find.descendant(
          of: _row('tts.voice'),
          matching: find.byType(MeeptSelect<String>),
        ),
      );
      expect(voice.value, 'default');
    });
  });

  group('hub write model', () {
    testWidgets('a failed toggle keeps the edit visible, names the failure, '
        'and discard restores the stored value', (tester) async {
      final client = _QaConfigClient()..failPatch = true;
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'appearance');

      await _tapVisible(tester, _switchIn('rendering.markdown'));

      expect(
        find.byKey(const ValueKey('settings-error-banner')),
        findsOneWidget,
      );
      expect(
        find.textContaining(
          'could not save markdown rendering: daemon refused the patch',
        ),
        findsOneWidget,
      );
      expect(find.text('1 unsaved change'), findsOneWidget);
      // No silent revert: the hub keeps the optimistic edit visible.
      expect(
        tester.widget<Switch>(_switchIn('rendering.markdown')).value,
        isFalse,
      );

      await _tapVisible(tester, find.widgetWithText(TextButton, 'discard'));
      expect(
        tester.widget<Switch>(_switchIn('rendering.markdown')).value,
        isTrue,
      );
      expect(find.text('1 unsaved change'), findsNothing);
      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
    });

    testWidgets('the save bar retries a failed write and clears it', (
      tester,
    ) async {
      final client = _QaConfigClient()..failPatch = true;
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'appearance');

      await _tapVisible(tester, _switchIn('rendering.word_wrap'));
      expect(find.text('1 unsaved change'), findsOneWidget);

      client.failPatch = false;
      await _tapVisible(tester, find.widgetWithText(FilledButton, 'save'));
      expect(find.text('1 unsaved change'), findsNothing);
      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
      expect(client.patches.last, {
        'rendering': {'word_wrap': false},
      });
      expect(
        tester.widget<Switch>(_switchIn('rendering.word_wrap')).value,
        isFalse,
      );
    });

    testWidgets('a superseded failed write does not raise a stale banner over '
        'a newer edit', (tester) async {
      final client = _QaConfigClient()
        ..patchGate = Completer<void>()
        ..patchesToFail = 1;
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'appearance');

      final sw = _switchIn('rendering.markdown');
      await _tapVisible(tester, sw);
      await _tapVisible(tester, sw);
      client.patchGate!.complete();
      await tester.pumpAndSettle();

      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
      expect(find.text('1 unsaved change'), findsNothing);
      expect(tester.widget<Switch>(sw).value, isTrue);
    });

    testWidgets('a failed background write reports the error in the hub '
        'banner and keeps the edit under the save bar', (tester) async {
      final client = _QaConfigClient()..failPatch = true;
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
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
      // 2026-12-27 (issue #344): background rows now travel through the hub
      // dirty model. A failed write keeps the optimistic value visible with a
      // save-bar entry (retry/discard) instead of snapping back silently.
      expect(
        tester.widget<Switch>(_switchIn('rendering.background_image')).value,
        isFalse,
      );
      expect(find.text('1 unsaved change'), findsOneWidget);

      // Save retries the pending bool and clears the banner and save bar.
      client.failPatch = false;
      await _tapVisible(tester, find.widgetWithText(FilledButton, 'save'));
      expect(find.byKey(const ValueKey('settings-error-banner')), findsNothing);
      expect(find.text('1 unsaved change'), findsNothing);
      expect(client.patches.last, {
        'rendering': {'background_image': false},
      });
      expect(
        tester.widget<Switch>(_switchIn('rendering.background_image')).value,
        isFalse,
      );
    });

    test('overlapping edits for one key keep the newest value', () async {
      final client = _QaConfigClient()..patchGate = Completer<void>();
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWithValue(client)],
      );
      addTearDown(container.dispose);
      await container.read(clientConfigProvider.notifier).load();

      final notifier = container.read(clientConfigProvider.notifier);
      final first = notifier.setValue('session.default_name', 'a');
      final second = notifier.setValue('session.default_name', 'ab');
      // Both are visible optimistically right away; the newest wins and only
      // one PATCH has been sent (the older one is superseded, not raced).
      expect(
        container.read(clientConfigProvider).read('session.default_name'),
        'ab',
      );
      expect(client.patches, hasLength(1));

      client.patchGate!.complete();
      await first;
      await second;

      expect(
        container.read(clientConfigProvider).read('session.default_name'),
        'ab',
      );
      expect(client.clientJson, contains('"default_name":"ab"'));
      expect(client.patches.last, {
        'session': {'default_name': 'ab'},
      });
    });

    test(
      'a failed older write never rolls back a newer pending edit',
      () async {
        final client = _QaConfigClient()
          ..patchGate = Completer<void>()
          ..patchesToFail = 1;
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWithValue(client)],
        );
        addTearDown(container.dispose);
        await container.read(clientConfigProvider.notifier).load();

        final notifier = container.read(clientConfigProvider.notifier);
        final first = notifier.setValue('session.default_name', 'stale');
        final second = notifier.setValue('session.default_name', 'fresh');
        expect(client.patches, hasLength(1));
        client.patchGate!.complete();

        await expectLater(first, throwsA(isA<SdkApiException>()));
        await second;

        expect(
          container.read(clientConfigProvider).read('session.default_name'),
          'fresh',
        );
        expect(client.clientJson, contains('"default_name":"fresh"'));
      },
    );
  });

  group('client sections', () {
    testWidgets('appearance controls PATCH their schema types', (tester) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'appearance');

      // Palette dropdown uses the stored variant and applies the palette live.
      final palette = find.descendant(
        of: _row('rendering.ui_theme'),
        matching: find.byType(MeeptSelect<String>),
      );
      expect(tester.widget<MeeptSelect<String>>(palette).value, 'meept');
      await _tapVisible(tester, palette);
      await tester.tap(find.text('midnight').last);
      await tester.pumpAndSettle();
      expect(client.patches.last, {
        'rendering': {'ui_theme': 'midnight'},
      });
      expect(container.read(themeNameProvider), 'midnight');
      CyberpunkColors.setActive(AppPalette.forName('meept'));

      // Quota timestamps is a string choice (dataset stores "local").
      final timestamps = find.descendant(
        of: _row('rendering.time_display'),
        matching: find.byType(MeeptSelect<String>),
      );
      expect(tester.widget<MeeptSelect<String>>(timestamps).value, 'local');
      await _tapVisible(tester, timestamps);
      await tester.tap(find.text('daemon').last);
      await tester.pumpAndSettle();
      expect(client.patches.last, {
        'rendering': {'time_display': 'daemon'},
      });

      // Chrome and markdown toggles PATCH bools.
      // 2026-12-27 (issue #341): rendering.show_header has no GUI consumer and
      // is now marked tui-only (disabled control + hint), so it no longer
      // PATCHes a no-op. The GUI-consumed toggles still PATCH bools.
      expect(client.patches, hasLength(2));
      expect(
        tester.widget<Switch>(_switchIn('rendering.show_header')).onChanged,
        isNull,
      );
      expect(
        find.descendant(
          of: _row('rendering.show_header'),
          matching: find.textContaining('tui only'),
        ),
        findsOneWidget,
      );
      expect(client.patches, hasLength(2));
      await _tapVisible(tester, _switchIn('rendering.syntax_highlighting'));
      expect(client.patches.last, {
        'rendering': {'syntax_highlighting': false},
      });
    });

    testWidgets('background select reveals the custom path row on native', (
      tester,
    ) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'appearance');

      expect(find.text('image path'), findsNothing);
      final select = find.descendant(
        of: _row('rendering.background_image_file'),
        matching: find.byType(MeeptSelect<String>),
      );
      await _tapVisible(tester, select);
      await tester.tap(find.text('choose image file...').last);
      await tester.pumpAndSettle();

      expect(find.text('image path'), findsOneWidget);
      expect(
        find.descendant(
          of: _row('background-image-path'),
          matching: find.byType(TextField),
        ),
        findsOneWidget,
      );
    });

    testWidgets('chat numeric and text controls PATCH typed values', (
      tester,
    ) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'chat');

      // 2026-12-27 (issue #341): chat.scroll_speed and
      // chat.auto_copy_on_release are terminal-client keys with no GUI
      // consumer; they are tui-only now (disabled + hint) and never PATCH.
      expect(
        tester.widget<TextField>(_fieldIn(tester, 'chat.scroll_speed')).enabled,
        isFalse,
      );
      expect(
        tester.widget<Switch>(_switchIn('chat.auto_copy_on_release')).onChanged,
        isNull,
      );
      expect(
        find.descendant(
          of: _row('chat.scroll_speed'),
          matching: find.textContaining('tui only'),
        ),
        findsOneWidget,
      );

      await _enterVisible(
        tester,
        _fieldIn(tester, 'chat.liveness_timeout_seconds'),
        '90',
      );
      expect(client.patches.last, {
        'chat': {'liveness_timeout_seconds': 90},
      });

      await _enterVisible(
        tester,
        _fieldIn(tester, 'session.default_name'),
        'qa session',
      );
      expect(client.patches.last, {
        'session': {'default_name': 'qa session'},
      });

      await _tapVisible(tester, _switchIn('session.auto_resume'));
      expect(client.patches.last, {
        'session': {'auto_resume': false},
      });
    });

    testWidgets('speech settings patch STT/TTS keys and drive live providers', (
      tester,
    ) async {
      final client = _QaConfigClient();
      final tts = _RecordingTtsNotifier();
      final container = await _pumpHub(
        tester,
        client,
        overrides: [ttsProvider.overrideWith((_) => tts)],
      );
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'speech');

      await _tapVisible(tester, _switchIn('stt.enabled'));
      expect(client.patches.last, {
        'stt': {'enabled': true},
      });
      expect(container.read(sttPrefsProvider).enabled, isTrue);

      await _tapVisible(tester, _switchIn('tts.enabled'));
      expect(client.patches.last, {
        'tts': {'enabled': true},
      });
      expect(tts.calls, contains('enabled:true'));

      final voice = find.descendant(
        of: _row('tts.voice'),
        matching: find.byType(MeeptSelect<String>),
      );
      await _tapVisible(tester, voice);
      await tester.tap(find.text('amy').last);
      await tester.pumpAndSettle();
      expect(client.patches.last, {
        'tts': {'voice': 'amy'},
      });
      expect(tts.calls, contains('voice:amy'));

      // Interrupt on new message is stored true in the dataset.
      await _tapVisible(tester, _switchIn('tts.behavior.interrupt_on_new_msg'));
      expect(client.patches.last, {
        'tts': {
          'behavior': {'interrupt_on_new_msg': false},
        },
      });
      expect(tts.calls, contains('behavior:false:false'));
    });

    testWidgets('notifications and keybindings rows are marked tui-only and '
        'never PATCH', (tester) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();

      // 2026-12-27 (issue #341): notifications.do_not_disturb and all three
      // keybindings rows are terminal-client keys with no GUI consumer. They
      // stay in the catalogue (config keys intact) but render disabled with a
      // tui-only hint, so this surface never PATCHes a no-op.
      await _selectSection(tester, 'notifications');
      expect(
        tester
            .widget<Switch>(_switchIn('notifications.do_not_disturb'))
            .onChanged,
        isNull,
      );
      expect(
        find.descendant(
          of: _row('notifications.do_not_disturb'),
          matching: find.textContaining('tui only'),
        ),
        findsOneWidget,
      );
      expect(client.patches, isEmpty);

      await _selectSection(tester, 'keybindings');
      expect(
        tester
            .widget<MeeptSelect<String>>(
              find.descendant(
                of: _row('keybindings.escape_behavior'),
                matching: find.byType(MeeptSelect<String>),
              ),
            )
            .enabled,
        isFalse,
      );
      expect(tester.widget<Switch>(_switchIn('vim.enabled')).onChanged, isNull);
      expect(
        tester
            .widget<TextField>(_fieldIn(tester, 'keybindings.command_mode'))
            .enabled,
        isFalse,
      );
      expect(client.patches, isEmpty);
    });

    testWidgets('connection rows validate host, port and token', (
      tester,
    ) async {
      final client = _QaConfigClient();
      await _pumpHub(tester, client);
      // The connection section is the default selection.
      expect(find.text('token status'), findsOneWidget);
      expect(find.text('no token configured'), findsOneWidget);

      final host = _fieldIn(tester, 'connection-host');
      await _enterVisible(tester, host, '');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.text('host is required'), findsOneWidget);

      final port = _fieldIn(tester, 'connection-port');
      await _enterVisible(tester, port, '99999');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(
        find.text('port must be a number between 1 and 65535'),
        findsOneWidget,
      );

      final token = _fieldIn(tester, 'connection-token');
      await _enterVisible(tester, token, 'short');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.text('token must be at least 8 characters'), findsOneWidget);
    });
  });

  group('orchestrator section', () {
    testWidgets('loads dataset values, validates input, saves PUT block', (
      tester,
    ) async {
      final client = _QaConfigClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'orchestrator');

      final field = find.byKey(
        const ValueKey('orch-field-orch-max_plan_steps'),
      );
      expect(tester.widget<TextField>(field).controller!.text, '12');
      expect(find.text('orchestrator settings saved'), findsNothing);

      // Invalid input blocks save with inline + save-row errors.
      await _enterVisible(tester, field, 'not-a-number');
      await tester.pump();
      expect(find.text('enter a whole number'), findsOneWidget);
      await _tapVisible(tester, find.byKey(const ValueKey('orch-save')));
      expect(
        find.text('invalid numeric value in one or more fields'),
        findsOneWidget,
      );
      expect(client.lastSavedOrchestrator, isNull);

      // Valid edit saves the whole typed block.
      await _enterVisible(tester, field, '20');
      await tester.pump();
      await _tapVisible(tester, find.byKey(const ValueKey('orch-save')));
      expect(client.lastSavedOrchestrator?['max_plan_steps'], 20);
      expect(client.lastSavedOrchestrator?['ambiguity_threshold'], 0.25);
      expect(client.lastSavedOrchestrator?['handoff_use_amendment'], true);
      expect(find.byKey(const ValueKey('orch-save-notice')), findsOneWidget);
    });

    testWidgets('a save failure is named without the exception wrapper and '
        'keeps the edit dirty', (tester) async {
      final client = _QaConfigClient()..failOrchestratorSave = true;
      await _pumpHub(tester, client);
      await _selectSection(tester, 'orchestrator');

      final field = find.byKey(
        const ValueKey('orch-field-orch-max_plan_steps'),
      );
      await _enterVisible(tester, field, '30');
      await tester.pump();
      await _tapVisible(tester, find.byKey(const ValueKey('orch-save')));

      final error = find.byKey(const ValueKey('orch-save-error'));
      expect(error, findsOneWidget);
      expect(tester.widget<Text>(error).data, 'orchestrator refused');
      expect(
        tester.widget<Text>(error).data,
        isNot(contains('SdkApiException')),
      );
      expect(find.byKey(const ValueKey('orch-save')), findsOneWidget);
    });

    testWidgets('load error shows retry and recovers', (tester) async {
      final client = _QaConfigClient()..failOrchestratorLoad = true;
      await _pumpHub(tester, client);
      await _selectSection(tester, 'orchestrator');

      expect(
        find.textContaining(
          'could not load orchestrator settings: '
          'orchestrator blocked',
        ),
        findsOneWidget,
      );
      client.failOrchestratorLoad = false;
      await tester.tap(find.widgetWithText(OutlinedButton, 'retry'));
      await tester.pumpAndSettle();
      expect(find.text('planner limits'), findsOneWidget);
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-max_plan_steps')),
            )
            .controller!
            .text,
        '12',
      );
    });
  });

  group('config files section', () {
    testWidgets('raw editors stay collapsed until edit raw is tapped', (
      tester,
    ) async {
      final client = _QaConfigClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'files');

      expect(find.text('client.json5'), findsOneWidget);
      expect(find.text('models.json5'), findsOneWidget);
      expect(find.text('menubar.json5'), findsOneWidget);
      expect(find.text('meept.json5'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('config-file-raw-text-client')),
        findsNothing,
      );

      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-raw-client')),
      );
      final raw = find.byKey(const ValueKey('config-file-raw-text-client'));
      expect(raw, findsOneWidget);
      expect(
        tester.widget<TextField>(raw).controller!.text,
        contains('session'),
      );
    });

    testWidgets('meept.json5 save errors show the 400 parser message and the '
        '403 loopback copy', (tester) async {
      final client = _QaConfigClient()
        ..mainSaveError = SdkApiException(
          message: 'invalid json5: line 2 column 4',
          statusCode: 400,
        );
      await _pumpHub(tester, client);
      await _selectSection(tester, 'files');
      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-raw-main')),
      );
      final raw = find.byKey(const ValueKey('config-file-raw-text-main'));
      await tester.enterText(raw, '{ broken }');
      await tester.pump();
      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-save-main')),
      );
      expect(
        find.text(
          'the daemon rejected the json5: invalid json5: line 2 column 4',
        ),
        findsOneWidget,
      );

      client.mainSaveError = SdkApiException(
        message: 'config write is restricted to loopback clients',
        statusCode: 403,
      );
      await tester.tap(find.byKey(const ValueKey('config-file-save-main')));
      await tester.pumpAndSettle();
      expect(
        find.textContaining(
          'the daemon accepts config writes only from the '
          'same host (loopback)',
        ),
        findsOneWidget,
      );

      // Reloading while edits are unsaved warns before discarding them.
      await tester.tap(find.text('reload from daemon'));
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsOneWidget);
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('config-file-raw-text-main')),
            )
            .controller!
            .text,
        '{ broken }',
      );
    });

    testWidgets('hiding a dirty raw editor warns and discards on confirm', (
      tester,
    ) async {
      final client = _QaConfigClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'files');
      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-raw-client')),
      );
      final raw = find.byKey(const ValueKey('config-file-raw-text-client'));
      await tester.enterText(raw, '{"edited": true}');
      await tester.pump();
      expect(find.text('unsaved changes'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('config-file-raw-client')));
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsOneWidget);
      expect(
        find.textContaining('hiding the raw editor discards them'),
        findsOneWidget,
      );
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('config-file-raw-text-client')),
        findsOneWidget,
      );
      expect(find.text('unsaved changes'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('config-file-raw-client')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('discard'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('config-file-raw-text-client')),
        findsNothing,
      );
    });

    testWidgets('saving client.json5 raw refreshes the shared client config '
        'store', (tester) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'files');
      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-raw-client')),
      );
      final raw = find.byKey(const ValueKey('config-file-raw-text-client'));
      final next = jsonEncode(<String, dynamic>{
        ...datasetClient,
        'session': <String, dynamic>{
          'auto_resume': true,
          'default_name': 'raw saved session',
        },
      });
      await tester.enterText(raw, next);
      await tester.pump();
      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-save-client')),
      );

      expect(
        container.read(clientConfigProvider).read('session.default_name'),
        'raw saved session',
      );
    });
  });

  group('users section', () {
    testWidgets('multi-user status decodes the raw json5 main config', (
      tester,
    ) async {
      final client = _QaConfigClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'users');

      final status = find.byKey(const ValueKey('users-multi_user-status'));
      expect(
        find.descendant(of: status, matching: find.text('off')),
        findsOneWidget,
      );
      expect(find.textContaining('multi-user auth is off'), findsOneWidget);

      // Flipping multiuser.enabled in the json5 file updates on refresh.
      client.mainText =
          '{\n  // enabled now\n  multiuser: { enabled: true },\n}';
      await tester.tap(findByTooltip('refresh the multi-user status'));
      await tester.pumpAndSettle();
      expect(
        find.descendant(of: status, matching: find.text('on')),
        findsOneWidget,
      );
    });

    testWidgets('the command-palette UsersPanel decodes the same json5', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1000, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);
      final client = _QaConfigClient();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWithValue(client)],
          child: const MaterialApp(
            home: Scaffold(body: SingleChildScrollView(child: UsersPanel())),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('multi-user: off'), findsOneWidget);
      expect(find.textContaining('multi-user is disabled'), findsOneWidget);
    });
  });

  group('exit guard', () {
    testWidgets('unsaved orchestrator edits ask before exit; saving clears '
        'the guard', (tester) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await _selectSection(tester, 'orchestrator');

      final registry = container.read(toolExitGuardProvider);
      expect(await registry.guard!(), isTrue);

      final field = find.byKey(
        const ValueKey('orch-field-orch-max_plan_steps'),
      );
      await _enterVisible(tester, field, '33');
      await tester.pump();

      final pending = registry.requestExit();
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsOneWidget);
      expect(find.text('discard unsaved edits?'), findsOneWidget);
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(await pending, isFalse);

      await _tapVisible(tester, find.byKey(const ValueKey('orch-save')));
      expect(await registry.guard!(), isTrue);
      expect(find.byType(AlertDialog), findsNothing);
    });

    testWidgets('switching sections with unsaved orchestrator edits asks and '
        'cancel keeps the edits', (tester) async {
      final client = _QaConfigClient();
      await _pumpHub(tester, client);
      await _selectSection(tester, 'orchestrator');

      final field = find.byKey(
        const ValueKey('orch-field-orch-max_plan_steps'),
      );
      await _enterVisible(tester, field, '44');
      await tester.pump();

      await tester.tap(find.byKey(const ValueKey('settings-section-files')));
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsOneWidget);
      expect(
        find.textContaining('switching sections discards them'),
        findsOneWidget,
      );
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(find.text('planner limits'), findsOneWidget);
      expect(tester.widget<TextField>(field).controller!.text, '44');

      await tester.tap(find.byKey(const ValueKey('settings-section-files')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('discard'));
      await tester.pumpAndSettle();
      expect(find.text('client.json5'), findsOneWidget);
      // The abandoned orchestrator edits are gone when it remounts.
      await _selectSection(tester, 'orchestrator');
      expect(
        tester
            .widget<TextField>(
              find.byKey(const ValueKey('orch-field-orch-max_plan_steps')),
            )
            .controller!
            .text,
        '12',
      );
    });

    testWidgets('unsaved raw editor edits guard exit and clear on save', (
      tester,
    ) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await _selectSection(tester, 'files');

      final registry = container.read(toolExitGuardProvider);
      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-raw-models')),
      );
      final raw = find.byKey(const ValueKey('config-file-raw-text-models'));
      await tester.enterText(raw, '{"default": "changed"}');
      await tester.pump();

      final pending = registry.requestExit();
      await tester.pumpAndSettle();
      expect(find.byType(AlertDialog), findsOneWidget);
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(await pending, isFalse);

      await _tapVisible(
        tester,
        find.byKey(const ValueKey('config-file-save-models')),
      );
      expect(client.modelsText, '{"default": "changed"}');
      expect(await registry.guard!(), isTrue);
    });
  });

  group('background picker guard', () {
    test('rejects traversal and unsupported extensions', () async {
      expect(await storeBackgroundImagePath(''), isNull);
      expect(await storeBackgroundImagePath('../escape.png'), isNull);
      expect(await storeBackgroundImagePath('/tmp/notes.txt'), isNull);
      expect(isSafeBackgroundFileName('sunset.png'), isTrue);
      expect(isSafeBackgroundFileName('../sunset.png'), isFalse);
    });

    testWidgets('info badges render on every settings row', (tester) async {
      final client = _QaConfigClient();
      final container = await _pumpHub(tester, client);
      await container.read(clientConfigProvider.notifier).load();
      await tester.pumpAndSettle();
      await _selectSection(tester, 'appearance');
      expect(find.byType(InfoTip), findsWidgets);
      expect(find.byType(SettingsRow), findsWidgets);
    });
  });
}
