// F4/F5 (00U): palette editor dialog gate tests for plan 20261230-palette-editor.
//
// Pins contracts C2 (dialog entry + widget keys), C3 (preview element -> role
// selection), C4 (settings appearance entry) from
// plans/20261230-palette-editor/master.md:
//   - T1: showPaletteEditorDialog(baseVariantName: 'meept') renders the dialog
//     with name/save/cancel, 19 role rows, and no export or how-to text.
//   - T2: tapping the 'palette-preview-session-row' element selects its first
//     mapped role ('textPrimary') inside 'palette-role-selected'.
//   - T3: an invalid hex ('zz') in 'palette-role-hex-primary' disables save.
//   - T4: settings appearance offers 'palette-editor-open' which opens the
//     dialog.
//
// RED until leaf 02 creates lib/features/settings/palette_editor_dialog.dart
// and leaf 03 wires the settings row.

import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/client_config_parse.dart';
import 'package:meept_ui/features/settings/palette_editor_dialog.dart';
import 'package:meept_ui/features/settings/palette_picker.dart';
import 'package:meept_ui/features/settings/settings_client_sections.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_row.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/theme/colors.dart';
import 'package:meept_ui/theme/contrast.dart';
import 'package:meept_ui/theme/tokens_data.dart';
import 'package:meept_ui/theme/user_tokens.dart';
import '../../support/hermetic_sdk_client.dart';

/// The 19 frozen palette roles in tokens.json5 order (C1), derived from the
/// built-in mirror so the list tracks the frozen role set.
final List<String> _roles = kTokensData['meept']!.keys.toList();

/// Hermetic client whose daemon save always rejects with a 400 envelope.
class _RejectingThemeClient extends HermeticSdkClient {
  @override
  Future<void> saveUserTheme({
    required String name,
    required Map<String, String> roles,
  }) async {
    throw SdkApiException(message: 'name rejected by daemon', statusCode: 400);
  }
}

/// Stub client copied from test/features/settings/settings_client_sections_test.dart:
/// serves a JSON5 client config, records every PATCH and applies the
/// merge-patch to the stored text so a re-read observes the write.
class _StubConfigClient extends HermeticSdkClient {
  _StubConfigClient([String? seed])
    : configText = seed ?? _defaultConfigText,
      super(host: 'localhost', port: 8081);

  static const String _defaultConfigText = '''
{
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

/// Pumps a bare MaterialApp with a button that opens the palette editor
/// dialog for [baseVariantName], then taps it so the dialog is on screen.
///
/// [useDaemonThemes] is forwarded to [showPaletteEditorDialog] so tests can
/// exercise the daemon-backed save path on the VM; [sdkClient] overrides
/// [sdkClientProvider] for that path.
Future<void> _openDialog(
  WidgetTester tester, {
  required String baseVariantName,
  bool? useDaemonThemes,
  SdkApiClient? sdkClient,
}) async {
  tester.view.physicalSize = const Size(1400, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        if (sdkClient != null) sdkClientProvider.overrideWithValue(sdkClient),
      ],
      child: MaterialApp(
        home: Scaffold(
          body: Builder(
            builder: (context) => Center(
              child: ElevatedButton(
                key: const ValueKey('open-palette-editor'),
                onPressed: () => showPaletteEditorDialog(
                  context,
                  baseVariantName: baseVariantName,
                  useDaemonThemes: useDaemonThemes,
                ),
                child: const Text('open'),
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();

  await tester.tap(find.byKey(const ValueKey('open-palette-editor')));
  await tester.pumpAndSettle();
}

/// Pumps the settings hub with the client sections, mirroring
/// _pumpClientHub in test/features/settings/settings_client_sections_test.dart.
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

/// The ButtonStyleButton behind [key], whether the key sits on the button
/// itself or on a wrapper around it.
ButtonStyleButton _buttonForKey(WidgetTester tester, String key) {
  final target = find.byKey(ValueKey(key));
  expect(target, findsOneWidget, reason: 'missing key "$key"');
  final widget = tester.widget(target);
  if (widget is ButtonStyleButton) return widget;
  final inner = find.descendant(
    of: target,
    matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
  );
  expect(inner, findsOneWidget, reason: '"$key" does not wrap a button');
  return tester.widget<ButtonStyleButton>(inner);
}

void main() {
  setUp(resetUserTokens);

  // T1 (C2): the dialog opens directly with the required keys, 19 role rows,
  // and no export or how-to text.
  testWidgets('dialog renders keys, 19 role rows, no export or how-to', (
    tester,
  ) async {
    expect(_roles, hasLength(19));

    await _openDialog(tester, baseVariantName: 'meept');

    final dialog = find.byKey(const ValueKey('palette-editor-dialog'));
    expect(dialog, findsOneWidget);
    expect(find.byKey(const ValueKey('palette-editor-name')), findsOneWidget);
    expect(find.byKey(const ValueKey('palette-editor-save')), findsOneWidget);
    expect(find.byKey(const ValueKey('palette-editor-cancel')), findsOneWidget);

    // Exactly one role row per frozen role, in the dialog subtree.
    for (final role in _roles) {
      expect(
        find.descendant(
          of: dialog,
          matching: find.byKey(ValueKey('palette-role-$role')),
        ),
        findsOneWidget,
        reason: 'role row "palette-role-$role" is missing',
      );
    }
    final roleRows = find.descendant(
      of: dialog,
      matching: find.byWidgetPredicate((w) {
        final key = w.key;
        if (key is! ValueKey<String>) return false;
        return key.value.startsWith('palette-role-') &&
            _roles.contains(key.value.substring('palette-role-'.length));
      }),
    );
    expect(
      roleRows.evaluate().map((e) => (e.widget.key! as ValueKey<String>).value),
      _roles.map((r) => 'palette-role-$r'),
      reason: 'dialog must render exactly the 19 frozen role rows in order',
    );

    // No export textarea, download button or how-to panel (R3).
    for (final word in ['export', 'how to']) {
      expect(
        find.descendant(
          of: dialog,
          matching: find.textContaining(RegExp(word, caseSensitive: false)),
        ),
        findsNothing,
        reason: 'dialog must not contain text matching "$word"',
      );
    }
  });

  // T2 (C3): clicking the preview session row selects its first mapped role
  // ('textPrimary', per kPreviewElementRoles['session-row']) and the selected
  // wrapper contains that role row.
  testWidgets('tapping preview session row selects the textPrimary role row', (
    tester,
  ) async {
    await _openDialog(tester, baseVariantName: 'meept');

    const id = 'session-row';
    final expectedRole = kPreviewElementRoles[id]!.first;
    final element = find.byKey(const ValueKey('palette-preview-$id'));
    expect(element, findsOneWidget);

    await tester.tap(element);
    await tester.pumpAndSettle();

    final selected = find.byKey(const ValueKey('palette-role-selected'));
    expect(selected, findsWidgets, reason: 'no selected role wrapper rendered');
    expect(
      find.descendant(
        of: selected,
        matching: find.byKey(ValueKey('palette-role-$expectedRole')),
      ),
      findsOneWidget,
      reason: 'preview $id must select the $expectedRole role row',
    );
  });

  // T3 (C2): an invalid hex value disables the save button.
  testWidgets('invalid hex in primary disables save', (tester) async {
    await _openDialog(tester, baseVariantName: 'meept');

    final hexField = find.byKey(const ValueKey('palette-role-hex-primary'));
    expect(hexField, findsOneWidget);

    await tester.enterText(hexField, 'zz');
    await tester.pumpAndSettle();

    final save = _buttonForKey(tester, 'palette-editor-save');
    expect(
      save.onPressed,
      isNull,
      reason: 'save must be disabled while palette-role-hex-primary is "zz"',
    );
  });

  // T4 (C4): the settings appearance section offers 'edit palette' which
  // opens the dialog.
  testWidgets('settings appearance edit palette opens the dialog', (
    tester,
  ) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);

    await tester.tap(find.text('appearance').first);
    await tester.pumpAndSettle();

    final open = find.byKey(const ValueKey('palette-editor-open'));
    expect(open, findsOneWidget, reason: 'palette-editor-open row is missing');

    await tester.tap(open);
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('palette-editor-dialog')), findsOneWidget);
  });

  // Web save path: saves through the daemon client and refreshes the registry.
  testWidgets('daemon save path calls saveUserTheme, merges, and pops', (
    tester,
  ) async {
    final client = HermeticSdkClient();
    await _openDialog(
      tester,
      baseVariantName: 'meept',
      useDaemonThemes: true,
      sdkClient: client,
    );

    await tester.enterText(
      find.byKey(const ValueKey('palette-editor-name')),
      'my-web-theme',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('palette-editor-save')));
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('palette-editor-dialog')), findsNothing);
    expect(client.userThemes.containsKey('my-web-theme'), isTrue);
    expect(client.userThemes['my-web-theme'], kTokensData['meept']);
    expect(mergedTokensData.containsKey('my-web-theme'), isTrue);
  });

  // Daemon rejection: inline error, dialog stays open, no pop.
  testWidgets('daemon save rejection shows inline error and stays open', (
    tester,
  ) async {
    await _openDialog(
      tester,
      baseVariantName: 'meept',
      useDaemonThemes: true,
      sdkClient: _RejectingThemeClient(),
    );

    await tester.enterText(
      find.byKey(const ValueKey('palette-editor-name')),
      'my-web-theme',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('palette-editor-save')));
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('palette-editor-dialog')), findsOneWidget);
    expect(find.textContaining('name rejected by daemon'), findsOneWidget);
    expect(mergedTokensData.containsKey('my-web-theme'), isFalse);
  });

  // D-06: activating a multi-role preview element again cycles to the
  // secondary roles (backgroundTint, primaryDark, textPrimary, terminalAmber)
  // and the element stays highlighted for any of its roles.
  testWidgets('preview cycles to secondary roles', (tester) async {
    await _openDialog(tester, baseVariantName: 'meept');

    Future<void> activate(String element, String role) async {
      final finder = find.byKey(ValueKey('palette-preview-$element'));
      if (element == 'bg') {
        // The bg element wraps the whole rail-split shell (topbar, rail,
        // column, main, drawer, footer), so every hit point belongs to a
        // child detector; invoke bg's own detector directly and then assert
        // the highlight through the same selection state.
        final bgGesture = tester.widget<GestureDetector>(finder);
        bgGesture.onTap!();
      } else {
        await tester.tap(finder);
      }
      await tester.pumpAndSettle();
      final selected = find.byKey(const ValueKey('palette-role-selected'));
      expect(
        find.descendant(
          of: selected,
          matching: find.byKey(ValueKey('palette-role-$role')),
        ),
        findsOneWidget,
        reason: '$element should select $role',
      );
    }

    await activate('bg', 'background');
    await activate('bg', 'backgroundTint');
    final bgContainer = tester.widget<Container>(
      find
          .descendant(
            of: find.byKey(const ValueKey('palette-preview-bg')),
            matching: find.byType(Container),
          )
          .first,
    );
    expect(
      bgContainer.foregroundDecoration,
      isNotNull,
      reason: 'bg must highlight for its secondary role backgroundTint',
    );
    await activate('send-bright', 'primaryBright');
    await activate('send-bright', 'primaryDark');
    await activate('mainhead', 'surface');
    await activate('topbar-crumb', 'textMuted');
    await activate('topbar-crumb', 'textPrimary');
    await activate('status-terminal', 'terminalGreen');
    await activate('status-terminal', 'terminalAmber');
  });

  // D-07: preview elements and the role swatch are labelled Semantics buttons
  // with keyboard focus, and the swatch tap target is at least 44x44.
  testWidgets('preview and swatch expose semantics and 44px swatch target', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await _openDialog(tester, baseVariantName: 'meept');

    final swatch = find.byKey(const ValueKey('palette-role-swatch-primary'));
    final size = tester.getSize(swatch);
    expect(size.width, greaterThanOrEqualTo(44));
    expect(size.height, greaterThanOrEqualTo(44));
    expect(find.bySemanticsLabel('primary swatch'), findsOneWidget);
    expect(find.bySemanticsLabel(RegExp('topbar-crumb preview')), findsWidgets);
    expect(
      find.ancestor(
        of: find.byKey(const ValueKey('palette-preview-topbar-crumb')),
        matching: find.byType(Focus),
      ),
      findsWidgets,
    );
    // The semantics handle must be disposed BEFORE the test ends (a
    // tearDown runs after the framework's end-of-test verification).
    handle.dispose();
  });

  // D-08: contrast badge uses the per-role floor (error 4.0) and shows `-`
  // for non-text roles.
  testWidgets('contrast badge uses role floor and skips non-text roles', (
    tester,
  ) async {
    await _openDialog(tester, baseVariantName: 'meept');

    final errorBadge = tester.widget<Text>(
      find.byKey(const ValueKey('palette-role-contrast-error')),
    );
    // 2026-12-31: the meept neutral ramp was retuned (palette C), so the
    // measured worst ratio for error moved off the old ramp's 4.0:1. The
    // badge contract is the MEASURED ratio coloured by the role floor, so
    // derive the expected string from the frozen tokens.
    final meept = kTokensData['meept']!;
    final expectedErrorWorst = kContrastBeds
        .map((bed) => contrastRatio(meept['error']!, meept[bed]!))
        .reduce((a, b) => a < b ? a : b);
    expect(expectedErrorWorst, greaterThanOrEqualTo(kAaErrorFloor));
    expect(errorBadge.data, '${expectedErrorWorst.toStringAsFixed(1)}:1');
    expect(errorBadge.style?.color, CyberpunkColors.active.success);

    final backgroundBadge = tester.widget<Text>(
      find.byKey(const ValueKey('palette-role-contrast-background')),
    );
    expect(backgroundBadge.data, '-');

    final surfaceBadge = tester.widget<Text>(
      find.byKey(const ValueKey('palette-role-contrast-surface')),
    );
    expect(surfaceBadge.data, '-');
  });

  // D-09: hex input accepts optional #, 3-digit shorthand and shows a hint
  // instead of silently refusing input.
  test('normalizeHexInput accepts optional # and 3-digit shorthand', () {
    expect(normalizeHexInput('FF6600'), '#FF6600');
    expect(normalizeHexInput('#fff'), '#FFFFFF');
    expect(normalizeHexInput('  abc  '), '#AABBCC');
    expect(normalizeHexInput('#12345'), isNull);
    expect(normalizeHexInput('zzz'), isNull);
  });

  testWidgets('picker normalises hex input, hints on invalid, applies', (
    tester,
  ) async {
    await _openDialog(tester, baseVariantName: 'meept');

    await tester.tap(find.byKey(const ValueKey('palette-role-swatch-primary')));
    await tester.pumpAndSettle();
    final field = find.byKey(const ValueKey('palette-picker-hex-primary'));

    await tester.enterText(field, 'zz');
    await tester.pumpAndSettle();
    expect(find.textContaining('3 or 6 hex digits'), findsOneWidget);
    final disabled = tester.widget<FilledButton>(
      find.byKey(const ValueKey('palette-picker-apply-primary')),
    );
    expect(disabled.onPressed, isNull);

    await tester.enterText(field, 'ff6600');
    await tester.pumpAndSettle();
    await tester.tap(
      find.byKey(const ValueKey('palette-picker-apply-primary')),
    );
    await tester.pumpAndSettle();

    final hex = tester.widget<TextField>(
      find.byKey(const ValueKey('palette-role-hex-primary')),
    );
    expect(hex.controller!.text, '#FF6600');
  });

  // D-10: built-in base prefills a fresh non-builtin name, and the dirty
  // counter includes name edits.
  testWidgets('editor prefills a non-builtin name and counts name changes', (
    tester,
  ) async {
    await _openDialog(tester, baseVariantName: 'meept');

    final nameField = tester.widget<TextField>(
      find.byKey(const ValueKey('palette-editor-name')),
    );
    expect(nameField.controller!.text, 'meept-custom');
    expect(kTokensData.containsKey(nameField.controller!.text), isFalse);
    expect(find.text('0 of 20 changes'), findsOneWidget);

    await tester.enterText(
      find.byKey(const ValueKey('palette-editor-name')),
      'my-variant',
    );
    await tester.pumpAndSettle();
    expect(find.text('1 of 20 changes'), findsOneWidget);
  });

  // D-11: no literal hex fallback in the editor (palette-law compliance).
  test('palette editor has no literal #000000 fallback', () {
    final source = File(
      'lib/features/settings/palette_editor_dialog.dart',
    ).readAsStringSync();
    expect(source.contains("'#000000'"), isFalse);
  });

  // D-12: palette row help matches the immediate-apply behaviour.
  testWidgets('palette row help says applies immediately, not press save', (
    tester,
  ) async {
    final client = _StubConfigClient();
    await _pumpClientHub(tester, client);
    await tester.tap(find.text('appearance').first);
    await tester.pumpAndSettle();

    final row = tester.widget<SettingsRow>(
      find.descendant(
        of: find.byKey(const ValueKey('settings-row-rendering.ui_theme')),
        matching: find.byType(SettingsRow),
      ),
    );
    expect(row.help, contains('applies immediately'));
    expect(row.help, isNot(contains('press save')));
  });
}
