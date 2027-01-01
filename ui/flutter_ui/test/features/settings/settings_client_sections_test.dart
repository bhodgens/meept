// F3 (00T): client config store, client sections and typed PATCH persistence.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F3 and contracts C2 (lib/providers/client_config_provider.dart) plus
// leaf 02's clientSettingsSections() in
// lib/features/settings/settings_client_sections.dart:
//   - clientConfigProvider loads, parses JSON5 and reads dotted keys,
//   - setValue builds a nested merge patch, PATCHes and re-reads,
//   - quota timestamps (rendering.time_display) PATCHes the STRING "local",
//   - toggling markdown PATCHes {"rendering":{"markdown":false}} (bool),
//   - the speech engine dropdown PATCHes {"stt":{"engine":"native"}},
//   - the legacy modifier key control is gone.
//
// RED until leaf 02 creates client_config_provider.dart and
// settings_client_sections.dart.

import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_row.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';
import 'package:meept_ui/widgets/command_menu.dart';
import '../../support/hermetic_sdk_client.dart';

/// Stub client copied from test/features/settings/client_prefs_editor_test.dart:
/// serves a JSON5 client config, records every PATCH and applies the
/// merge-patch to the stored text so a re-read observes the write.
class _StubConfigClient extends HermeticSdkClient {
  _StubConfigClient([String? seed])
    : configText = seed ?? _defaultConfigText,
      super(host: 'localhost', port: 8081);

  static const String _defaultConfigText = '''
{
  // client.json5 seed for the F3 client sections gate
  "rendering": {
    "ui_theme": "meept",
    "markdown": true,
    "syntax_highlighting": true,
    "word_wrap": true,
    "sidebar_animation": true,
    "show_header": true,
    "time_display": "daemon",
    "background_image": true,
    "background_image_file": "",
  },
  "chat": {
    "verbosity": "normal",
    "scroll_speed": 3,
    "auto_copy_on_release": false,
    "liveness_timeout": 120,
  },
  "session": { "auto_resume": true, "default_name": "default" },
  "stt": {
    "enabled": false,
    "engine": "whisper",
    "language": "en",
    "auto_send": false,
  },
  "tts": {
    "enabled": false,
    "engine": "piper",
    "voice": "danny-medium",
    "interrupt": false,
    "queue": false,
  },
  "keybindings": { "escape_behavior": "once", "vim_keys": false },
}
''';

  String configText;
  final List<Map<String, dynamic>> patches = [];

  @override
  Future<String> getClientConfig() async => configText;

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    patches.add(patch);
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

/// Loads the shared client config store and pumps the settings hub with the
/// client sections. Pre-loading keeps the test independent of whether the
/// hub calls load() itself.
Future<ProviderContainer> _pumpClientHub(
  WidgetTester tester,
  _StubConfigClient client, {
  Size size = const Size(1500, 1400),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  await container.read(clientConfigProvider.notifier).load();

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(body: SettingsHub(sections: clientSettingsSections())),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

/// The left-list entry for a section label (the list precedes the pane).
Finder _sectionEntry(String label) {
  final matches = find.text(label);
  expect(matches, findsWidgets, reason: 'section "$label" is missing');
  return matches.first;
}

Future<void> _selectSection(WidgetTester tester, String label) async {
  await tester.tap(_sectionEntry(label));
  await tester.pumpAndSettle();
}

/// The SettingsRow that renders [label] (topic titles never sit in a
/// SettingsRow, so the row label is the one with that ancestor).
Finder _rowFor(String label) {
  final row = find.ancestor(
    of: find.text(label),
    matching: find.byType(SettingsRow),
  );
  expect(row, findsOneWidget, reason: 'no SettingsRow renders "$label"');
  return row;
}

Finder _dropdownWithValue(String value) =>
    find.byWidgetPredicate((w) => w is MeeptSelect<String> && w.value == value);

void main() {
  // Every test starts from the built-in mirror; user-theme tests opt in via
  // loadUserTokens and tear down back to built-ins.
  setUp(resetUserTokens);

  testWidgets('clientConfigProvider loads the config and reads dotted keys', (
    tester,
  ) async {
    final client = _StubConfigClient();
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWithValue(client)],
    );
    addTearDown(container.dispose);

    await container.read(clientConfigProvider.notifier).load();
    final state = container.read(clientConfigProvider);

    expect(state.loading, isFalse);
    expect(state.error, isNull);
    expect(state.read('rendering.markdown'), true);
    expect(state.read('rendering.time_display'), 'daemon');
    expect(state.read('stt.engine'), 'whisper');
    expect(state.read('missing.key'), isNull);
  });

  testWidgets('setValue builds a nested merge patch and re-reads', (
    tester,
  ) async {
    final client = _StubConfigClient();
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWithValue(client)],
    );
    addTearDown(container.dispose);

    await container.read(clientConfigProvider.notifier).load();
    await container
        .read(clientConfigProvider.notifier)
        .setValue('rendering.markdown', false);

    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'markdown': false},
    });
    expect(client.patches.single['rendering']['markdown'], isA<bool>());
    // Re-read after the PATCH landed the new value in the store.
    expect(
      container.read(clientConfigProvider).read('rendering.markdown'),
      false,
    );
    expect(client.configText, contains('"markdown": false'));
  });

  testWidgets('appearance shows the mockup topic headers', (tester) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await _selectSection(tester, 'appearance');

    expect(find.text('palette'), findsWidgets);
    expect(find.text('markdown rendering'), findsWidgets);
    expect(find.text('chrome'), findsWidgets);
    expect(find.text('timestamps'), findsWidgets);
  });

  testWidgets('quota timestamps dropdown PATCHes time_display as a string', (
    tester,
  ) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await _selectSection(tester, 'appearance');

    // The timestamps choice renders as a dropdown whose value is the string
    // "daemon" (the S-2 regression: it must never be a bool toggle).
    final dropdown = _dropdownWithValue('daemon');
    expect(
      dropdown,
      findsOneWidget,
      reason: 'rendering.time_display must be a dropdown showing "daemon"',
    );
    await tester.tap(dropdown);
    await tester.pumpAndSettle();
    await tester.tap(find.text('local').last);
    await tester.pumpAndSettle();

    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'time_display': 'local'},
    });
    expect(
      client.patches.single['rendering']['time_display'],
      isA<String>(),
      reason: 'rendering.time_display is a String "daemon" | "local"',
    );
    expect(client.configText, contains('"time_display": "local"'));
  });

  testWidgets('toggling markdown PATCHes rendering.markdown false and updates '
      'the live rendering prefs', (tester) async {
    final client = _StubConfigClient();
    final container = await _pumpClientHub(tester, client);
    await _selectSection(tester, 'appearance');

    final row = _rowFor('markdown rendering');
    final sw = find.descendant(of: row, matching: find.byType(Switch));
    expect(sw, findsOneWidget);

    await tester.tap(sw);
    await tester.pumpAndSettle();

    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'markdown': false},
    });
    expect(client.patches.single['rendering']['markdown'], isA<bool>());
    // Leaf 02 T5: the live rendering prefs follow the change immediately.
    expect(container.read(renderingPrefsProvider).markdown, isFalse);
  });

  testWidgets('speech engine dropdown PATCHes stt.engine', (tester) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await _selectSection(tester, 'speech');

    final engine = _dropdownWithValue('whisper');
    expect(
      engine,
      findsOneWidget,
      reason: 'the speech-to-text engine must be a dropdown showing "whisper"',
    );
    await tester.tap(engine);
    await tester.pumpAndSettle();
    await tester.tap(find.text('native').last);
    await tester.pumpAndSettle();

    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'stt': {'engine': 'native'},
    });
  });

  testWidgets('connection section carries no legacy modifier key row', (
    tester,
  ) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await _selectSection(tester, 'connection');

    // S-3: the legacy "modifier key" control is removed.
    expect(find.textContaining('modifier'), findsNothing);
  });

  testWidgets('narrow hub swaps the side list for the compact section strip', (
    tester,
  ) async {
    // D-06: below 272px the fixed side list overflowed the row. The narrow
    // layout must lay out without overflow and still switch sections.
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client, size: const Size(360, 800));
    expect(tester.takeException(), isNull);
    await tester.tap(
      find.byKey(const ValueKey('settings-section-compact-appearance')),
    );
    await tester.pumpAndSettle();
    expect(
      find.byKey(const ValueKey('settings-row-rendering.markdown')),
      findsOneWidget,
    );
  });

  // F-1 (bughunt 2026-12-27, scope F): the palette row is registry-driven.
  // A hand-written option list kept only three of ten variants and offered
  // "paper", which is not a registry variant at all — picking it resolved to
  // the house palette and rewrote the stored pref to the fallback name.
  // Pin both halves: every registry variant is offered and reachable in the
  // open menu, and the phantom option is gone.
  testWidgets('palette row offers every registry variant', (tester) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await _selectSection(tester, 'appearance');

    // Ordering + completeness: registry names come from the same merged
    // mirror the palettes are built from, in tokens-file order. The built-in
    // set is all 12 (including sociopath, the light variant, meept and its
    // colour twin meept-clean, and meept-lite, palette B).
    // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
    // 01-01): 11 -> 12 built-ins (`meept-lite` added after `meept-clean`).
    expect(paletteVariantNames, kTokensData.keys.toList());
    expect(paletteVariantNames, hasLength(12));
    expect(
      paletteVariantNames.toSet(),
      {
        'meept',
        'meept-clean',
        'meept-lite',
        'cyberpunk',
        'midnight',
        'solarized',
        'nord',
        'gruvbox',
        'dracula',
        'acid',
        'ember',
        'sociopath',
      },
      reason: 'the dropdown registry must contain every shipped variant',
    );

    final paletteDropdown = find.descendant(
      of: _rowFor('palette'),
      matching: find.byType(MeeptSelect<String>),
    );
    expect(paletteDropdown, findsOneWidget);
    final dropdown = tester.widget<MeeptSelect<String>>(paletteDropdown);
    expect(dropdown.value, 'meept', reason: 'stored variant drives the row');
    expect(
      dropdown.options.map((o) => o.value).toList(),
      paletteVariantNames,
      reason: 'palette options are the merged registry, in tokens-file order',
    );

    await tester.tap(paletteDropdown);
    await tester.pumpAndSettle();
    // Every registry variant is actually present in the open control,
    // including sociopath (last, light) — not just the first three rows.
    for (final name in paletteVariantNames) {
      expect(
        find.text(name),
        findsWidgets,
        reason: 'open palette dropdown is missing registry variant "$name"',
      );
    }
    // ...and the phantom option that rewrote the stored pref is not offered.
    expect(find.text('paper'), findsNothing);

    // The last variant (sociopath) is selectable and PATCHes the pref.
    // 2026-12-31 (V2 command menu): the 12-row palette menu scrolls inside its
    // 380px cap, so scroll the last row into view before tapping it.
    await tester.ensureVisible(find.text('sociopath').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('sociopath').last);
    await tester.pumpAndSettle();
    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'ui_theme': 'sociopath'},
    });
  });

  // C6 surface parity: a valid user variant from ~/.meept/theme.json5 joins
  // the GUI palette dropdown on top of the 12 built-ins, in file order, and
  // is selectable through the real settings control.
  testWidgets('palette row merges user theme variants from theme.json5', (
    tester,
  ) async {
    final dir = Directory.systemTemp.createTempSync('meept_theme_settings_');
    addTearDown(() {
      resetUserTokens();
      try {
        dir.deleteSync(recursive: true);
      } catch (_) {
        // best-effort cleanup; temp dir
      }
    });
    final roles = Map<String, String>.of(kTokensData['meept']!);
    roles['primary'] = '#123456';
    File(
      '${dir.path}${Platform.pathSeparator}theme.json5',
    ).writeAsStringSync(jsonEncode({'paper-lantern': roles}));
    await tester.runAsync(() => loadUserTokens(dir.path));

    // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity leaf
    // 01-01): 12 built-ins + 1 user variant = 13.
    expect(paletteVariantNames, hasLength(13));
    expect(
      paletteVariantNames.last,
      'paper-lantern',
      reason: 'user variants append after the built-ins in file order',
    );
    expect(
      paletteVariantNames.take(12).toList(),
      kTokensData.keys.toList(),
      reason: 'built-in order is preserved ahead of the user variant',
    );

    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await _selectSection(tester, 'appearance');

    final paletteDropdown = find.descendant(
      of: _rowFor('palette'),
      matching: find.byType(MeeptSelect<String>),
    );
    final dropdown = tester.widget<MeeptSelect<String>>(paletteDropdown);
    expect(dropdown.options.map((o) => o.value).toList(), paletteVariantNames);

    await tester.tap(paletteDropdown);
    await tester.pumpAndSettle();
    for (final name in paletteVariantNames) {
      expect(
        find.text(name),
        findsWidgets,
        reason: 'open dropdown missing "$name" (user variant must merge)',
      );
    }
    await tester.ensureVisible(find.text('paper-lantern').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('paper-lantern').last);
    await tester.pumpAndSettle();
    expect(client.patches, hasLength(1));
    expect(client.patches.single, {
      'rendering': {'ui_theme': 'paper-lantern'},
    });
  });

  // D-15: the `image path` reveal flag resets when the palette changes so a
  // previous palette's `choose image file...` selection does not leak.
  test('backgroundPathVisibleProvider resets on palette switch', () {
    final container = ProviderContainer();
    addTearDown(container.dispose);
    final previousTheme = container.read(themeNameProvider);
    addTearDown(() {
      container.read(themeNameProvider.notifier).state = previousTheme;
    });

    container.read(backgroundPathVisibleProvider.notifier).state = true;
    expect(container.read(backgroundPathVisibleProvider), isTrue);

    container.read(themeNameProvider.notifier).state = 'cyberpunk';
    expect(container.read(backgroundPathVisibleProvider), isFalse);
  });
}
