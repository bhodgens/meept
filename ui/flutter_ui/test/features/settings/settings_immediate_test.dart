// Regression tests for the bug-fix wave after the command-hub merge:
//   - client config writes apply optimistically (the GUI flips at once) and
//     roll back when the daemon refuses the write
//   - rendering.ui_theme applies the palette live
//   - the hub shows an error banner and keeps the edit when a write fails
//     (no silent revert)
import 'dart:async';
import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/core/constants.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/storage_service.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../../support/hermetic_sdk_client.dart';

class _StubConfigClient extends HermeticSdkClient {
  _StubConfigClient({this.failPatch = false})
    : super(host: 'localhost', port: 8081);

  bool failPatch;
  Completer<void>? patchGate;

  String configText = '''
{
  "rendering": { "markdown": true, "time_display": "daemon", "ui_theme": "meept" },
  "chat": { "verbosity": "normal" },
  "stt": { "engine": "whisper" }
}
''';
  final List<Map<String, dynamic>> patches = [];

  @override
  Future<String> getClientConfig() async => configText;

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    patches.add(patch);
    if (patchGate != null) await patchGate!.future;
    if (failPatch) {
      throw SdkApiException(
        message: 'daemon refused the patch',
        statusCode: 500,
      );
    }
    final cfg = parseClientConfig(configText);
    _deepMerge(cfg, patch);
    configText = const JsonEncoder.withIndent('  ').convert(cfg);
  }

  void _deepMerge(Map<String, dynamic> base, Map<String, dynamic> patch) {
    for (final e in patch.entries) {
      if (e.value is Map<String, dynamic> &&
          base[e.key] is Map<String, dynamic>) {
        _deepMerge(
          base[e.key] as Map<String, dynamic>,
          e.value as Map<String, dynamic>,
        );
      } else {
        base[e.key] = e.value;
      }
    }
  }
}

Future<ProviderContainer> _loaded(_StubConfigClient client) async {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  await container.read(clientConfigProvider.notifier).load();
  return container;
}

void main() {
  test('setValue applies optimistically before the PATCH finishes', () async {
    final client = _StubConfigClient()..patchGate = Completer<void>();
    final container = await _loaded(client);

    final write = container
        .read(clientConfigProvider.notifier)
        .setValue('rendering.background_image', false);

    // Not awaited yet: the GUI already shows the new value.
    expect(
      container.read(clientConfigProvider).read('rendering.background_image'),
      false,
    );
    expect(container.read(backgroundPrefsProvider).show, isFalse);
    expect(client.patches, hasLength(1));

    client.patchGate!.complete();
    await write;
    expect(
      container.read(clientConfigProvider).read('rendering.background_image'),
      false,
    );
    expect(client.configText, contains('"background_image": false'));
  });

  test('a refused write rolls the optimistic value back', () async {
    final client = _StubConfigClient(failPatch: true);
    final container = await _loaded(client);

    await expectLater(
      container
          .read(clientConfigProvider.notifier)
          .setValue('rendering.markdown', false),
      throwsA(isA<SdkApiException>()),
    );

    expect(
      container.read(clientConfigProvider).read('rendering.markdown'),
      true,
    );
    expect(container.read(renderingPrefsProvider).markdown, isTrue);
    expect(container.read(clientConfigProvider).error, isNotNull);
  });

  test('rendering.ui_theme applies the palette live', () async {
    final client = _StubConfigClient();
    final container = await _loaded(client);

    await container
        .read(clientConfigProvider.notifier)
        .setValue('rendering.ui_theme', 'cyberpunk');

    expect(CyberpunkColors.active.name, AppPalette.forName('cyberpunk').name);
    expect(container.read(themeNameProvider), 'cyberpunk');

    // restore the house palette for later tests in this isolate
    CyberpunkColors.setActive(AppPalette.forName('meept'));
  });

  // D-02: a theme set by the TUI/CLI lands in client.json5; loading the client
  // config must apply it to the live palette, not just show it in settings.
  test(
    'client config load syncs rendering.ui_theme to the live palette',
    () async {
      final client = _StubConfigClient();
      client.configText = '''
{
  "rendering": { "markdown": true, "time_display": "daemon", "ui_theme": "cyberpunk" },
  "chat": { "verbosity": "normal" },
  "stt": { "engine": "whisper" }
}
''';
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWithValue(client)],
      );
      addTearDown(container.dispose);

      await container.read(clientConfigProvider.notifier).load();

      expect(container.read(themeNameProvider), 'cyberpunk');
      expect(CyberpunkColors.active.name, AppPalette.forName('cyberpunk').name);

      // restore the house palette for later tests in this isolate
      CyberpunkColors.setActive(AppPalette.forName('meept'));
      container.read(themeNameProvider.notifier).state = 'meept';
    },
  );

  // R2-06: a config naming an unresolved variant must not persist the
  // house fallback over the stored preference.
  test('client config load does not persist an unresolved fallback palette '
      '(R2-06)', () async {
    TestWidgetsFlutterBinding.ensureInitialized();
    SharedPreferences.setMockInitialValues(<String, Object>{
      AppConstants.uiThemePref: 'not-yet-merged-variant',
    });
    await StorageService.instance.init();

    final client = _StubConfigClient();
    client.configText = '''
{
  "rendering": { "markdown": true, "time_display": "daemon", "ui_theme": "not-yet-merged-variant" },
  "chat": { "verbosity": "normal" },
  "stt": { "engine": "whisper" }
}
''';
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWithValue(client)],
    );
    addTearDown(container.dispose);

    await container.read(clientConfigProvider.notifier).load();

    expect(
      container.read(themeNameProvider),
      AppPalette.forName('meept').name,
      reason: 'an unresolved variant still paints the house fallback',
    );
    expect(
      StorageService.instance.getUiTheme(),
      'not-yet-merged-variant',
      reason: 'the stored preference must survive an unresolved variant',
    );

    // restore the house palette for later tests in this isolate
    CyberpunkColors.setActive(AppPalette.forName('meept'));
    container.read(themeNameProvider.notifier).state = 'meept';
  });

  testWidgets(
    'hub keeps the edit and shows an error banner when the write fails',
    (tester) async {
      tester.view.physicalSize = const Size(1500, 1400);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _StubConfigClient(failPatch: true);
      final container = await _loaded(client);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Scaffold(
              body: SettingsHub(sections: clientSettingsSections()),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // appearance is the second section in the list; open it.
      await tester.tap(
        find.byKey(const ValueKey('settings-section-appearance')),
      );
      await tester.pumpAndSettle();

      final markdownRow = find.byKey(
        const ValueKey('settings-row-rendering.markdown'),
      );
      expect(markdownRow, findsOneWidget);
      await tester.tap(
        find.descendant(of: markdownRow, matching: find.byType(Switch)),
      );
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('settings-error-banner')),
        findsOneWidget,
      );
      expect(find.textContaining('could not save'), findsOneWidget);
    },
  );
}
