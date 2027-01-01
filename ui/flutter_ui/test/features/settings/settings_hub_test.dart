// F1 (00T): settings hub left section list and right topic-card pane.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F1. Pins C1 (SettingsSection / SettingsTopic / SettingRowSpec / SettingKind
// in lib/features/settings/settings_model.dart) and the SettingsHub contract
// from leaf 01:
//   - the left list shows only high-level section labels (9 in the mockup),
//   - the right pane renders the selected section's topic cards,
//   - tapping another section swaps the pane to that section only,
//   - no configuration syntax (dotted keys) is rendered.
//
// RED until leaf 01 creates settings_model.dart and settings_hub.dart.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/settings_hub.dart';
import 'package:meept_ui/features/settings/settings_model.dart';
import 'package:meept_ui/widgets/command_menu.dart';

/// The nine high-level section labels from the mockup
/// (sketches/settings-tools/04-variation-c2-sections.html).
const List<String> _sectionLabels = [
  'connection',
  'appearance',
  'chat',
  'speech',
  'orchestrator',
  'notifications',
  'keybindings',
  'config files',
  'users',
];

/// Topic titles per section (mockup catalogue, trimmed to what F1 needs).
const Map<String, List<String>> _topicsBySection = {
  'connection': ['daemon', 'api token'],
  'appearance': ['palette', 'markdown rendering', 'chrome', 'timestamps'],
  'chat': ['progress output', 'scrolling', 'stalled turns', 'session'],
  'speech': ['speech-to-text', 'text-to-speech'],
  'orchestrator': ['planner limits', 'handoff', 'thresholds'],
  'notifications': ['toasts'],
  'keybindings': ['mode'],
  'config files': ['raw editors'],
  'users': ['multi-user'],
};

SettingRowSpec _row(
  String key,
  String label,
  SettingKind kind, {
  String initial = '',
  List<String> options = const [],
}) {
  return SettingRowSpec(
    key: key,
    label: label,
    help: 'plain words help for the $label setting row',
    hint: 'one line hint for the $label setting',
    kind: kind,
    options: options,
    initial: initial,
  );
}

SettingTopic _topic(String title, List<SettingRowSpec> rows) {
  return SettingTopic(
    title: title,
    help: 'plain words topic help for $title',
    rows: rows,
  );
}

/// Nine-section fixture built straight from the C1 model. The real client /
/// daemon catalogues live in leaves 02 and 05; F1 isolates the hub itself by
/// handing it its own sections.
List<SettingsSection> _fixtureSections() {
  final sections = <SettingsSection>[
    SettingsSection(
      id: 'connection',
      icon: Icons.swap_horiz,
      label: 'connection',
      help: 'daemon address and api token on this machine',
      advanced: false,
      topics: [
        _topic('daemon', [
          _row(
            'connection.host',
            'daemon host',
            SettingKind.text,
            initial: 'localhost',
          ),
          _row(
            'connection.port',
            'daemon port',
            SettingKind.number,
            initial: '8081',
          ),
        ]),
        _topic('api token', [
          _row('connection.token', 'api token', SettingKind.secret),
          _row(
            'connection.token_status',
            'token status',
            SettingKind.status,
            initial: 'off',
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'appearance',
      icon: Icons.palette,
      label: 'appearance',
      help: 'theme palette, markdown rendering, chrome and timestamps',
      advanced: false,
      topics: [
        _topic('palette', [
          _row(
            'rendering.ui_theme',
            'palette',
            SettingKind.choice,
            initial: 'meept',
            options: ['meept', 'cyberpunk', 'midnight', 'paper'],
          ),
          _row(
            'rendering.background_image',
            'show background image',
            SettingKind.toggle,
            initial: 'true',
          ),
          _row(
            'rendering.background_image_file',
            'background image',
            SettingKind.choice,
            initial: 'gui-bg (built in)',
            options: ['gui-bg (built in)', 'choose image file...'],
          ),
        ]),
        _topic('markdown rendering', [
          _row(
            'rendering.markdown',
            'markdown rendering',
            SettingKind.toggle,
            initial: 'true',
          ),
          _row(
            'rendering.syntax_highlighting',
            'syntax highlighting',
            SettingKind.toggle,
            initial: 'true',
          ),
          _row(
            'rendering.word_wrap',
            'word wrap',
            SettingKind.toggle,
            initial: 'true',
          ),
        ]),
        _topic('chrome', [
          _row(
            'rendering.show_header',
            'show header',
            SettingKind.toggle,
            initial: 'true',
          ),
          _row(
            'rendering.sidebar_animation',
            'sidebar animation',
            SettingKind.toggle,
            initial: 'true',
          ),
        ]),
        _topic('timestamps', [
          _row(
            'rendering.time_display',
            'quota timestamps',
            SettingKind.choice,
            initial: 'daemon',
            options: ['daemon', 'local'],
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'chat',
      icon: Icons.chat_bubble_outline,
      label: 'chat',
      help: 'verbosity, scrolling, stalled-turn window and session start',
      advanced: false,
      topics: [
        _topic('progress output', [
          _row(
            'chat.verbosity',
            'verbosity',
            SettingKind.choice,
            initial: 'normal',
            options: ['quiet', 'normal', 'verbose'],
          ),
        ]),
        _topic('scrolling', [
          _row(
            'chat.scroll_speed',
            'scroll speed',
            SettingKind.number,
            initial: '3',
          ),
          _row(
            'chat.auto_copy_on_release',
            'auto-copy on release',
            SettingKind.toggle,
            initial: 'false',
          ),
        ]),
        _topic('stalled turns', [
          _row(
            'chat.liveness_timeout',
            'liveness timeout',
            SettingKind.number,
            initial: '120',
          ),
        ]),
        _topic('session', [
          _row(
            'session.auto_resume',
            'auto-resume last session',
            SettingKind.toggle,
            initial: 'true',
          ),
          _row(
            'session.default_name',
            'default session name',
            SettingKind.text,
            initial: 'default',
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'speech',
      icon: Icons.mic_none,
      label: 'speech',
      help: 'speech-to-text and text-to-speech engines',
      advanced: false,
      topics: [
        _topic('speech-to-text', [
          _row(
            'stt.enabled',
            'enable speech-to-text',
            SettingKind.toggle,
            initial: 'false',
          ),
          _row(
            'stt.engine',
            'engine',
            SettingKind.choice,
            initial: 'whisper',
            options: ['whisper', 'parakeet', 'native'],
          ),
        ]),
        _topic('text-to-speech', [
          _row(
            'tts.enabled',
            'enable text-to-speech',
            SettingKind.toggle,
            initial: 'false',
          ),
          _row(
            'tts.engine',
            'engine',
            SettingKind.choice,
            initial: 'piper',
            options: ['piper', 'platform'],
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'orchestrator',
      icon: Icons.account_tree_outlined,
      label: 'orchestrator',
      help: 'planner limits, handoff and thresholds (daemon config)',
      advanced: false,
      topics: [
        _topic('planner limits', [
          _row(
            'orchestrator.max_plan_steps',
            'max plan steps',
            SettingKind.number,
            initial: '20',
          ),
          _row(
            'orchestrator.max_phases',
            'max phases',
            SettingKind.number,
            initial: '5',
          ),
        ]),
        _topic('handoff', [
          _row(
            'orchestrator.max_handoff_steps',
            'max handoff steps',
            SettingKind.number,
            initial: '15',
          ),
          _row(
            'orchestrator.handoff_use_amendment',
            'handoff uses amendment',
            SettingKind.toggle,
            initial: 'true',
          ),
        ]),
        _topic('thresholds', [
          _row(
            'orchestrator.ambiguity_threshold',
            'ambiguity threshold',
            SettingKind.number,
            initial: '0.35',
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'notifications',
      icon: Icons.notifications_none,
      label: 'notifications',
      help: 'local toast behaviour on this client',
      advanced: false,
      topics: [
        _topic('toasts', [
          _row(
            'notifications.do_not_disturb',
            'do not disturb',
            SettingKind.toggle,
            initial: 'false',
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'keybindings',
      icon: Icons.keyboard_alt_outlined,
      label: 'keybindings',
      help: 'escape behaviour and vim keys (shared client config)',
      advanced: false,
      topics: [
        _topic('mode', [
          _row(
            'keybindings.escape_behavior',
            'escape behavior',
            SettingKind.choice,
            initial: 'once',
            options: ['once', 'twice', 'off'],
          ),
          _row(
            'keybindings.vim_keys',
            'vim keys',
            SettingKind.toggle,
            initial: 'false',
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'files',
      icon: Icons.description_outlined,
      label: 'config files',
      help: 'raw file editing for advanced use',
      advanced: true,
      topics: [
        _topic('raw editors', [
          _row(
            'files.client',
            'client.json5',
            SettingKind.file,
            initial: 'client.json5',
          ),
          _row(
            'files.models',
            'models.json5',
            SettingKind.file,
            initial: 'models.json5',
          ),
          _row(
            'files.menubar',
            'menubar.json5',
            SettingKind.file,
            initial: 'menubar.json5',
          ),
          _row(
            'files.meept',
            'meept.json5',
            SettingKind.file,
            initial: 'meept.json5',
          ),
        ]),
      ],
    ),
    SettingsSection(
      id: 'users',
      icon: Icons.people_outline,
      label: 'users',
      help: 'multi-user status (awareness only)',
      advanced: false,
      topics: [
        _topic('multi-user', [
          _row(
            'users.multi_user',
            'multi-user',
            SettingKind.status,
            initial: 'off',
          ),
        ]),
      ],
    ),
  ];
  return sections;
}

Future<void> _pumpHub(
  WidgetTester tester,
  List<SettingsSection> sections,
) async {
  tester.view.physicalSize = const Size(1400, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      child: MaterialApp(
        home: Scaffold(body: SettingsHub(sections: sections)),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// The left-list entry for [label]. The list is rendered before the right
/// pane (mockup: rail | list | main), so the first text match is the list row
/// even when the selected section's title renders the same label in the pane.
Finder _sectionEntry(String label) {
  final matches = find.text(label);
  expect(
    matches,
    findsWidgets,
    reason: 'section "$label" is missing from the left list',
  );
  return matches.first;
}

Future<void> _select(WidgetTester tester, String label) async {
  await tester.tap(_sectionEntry(label));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('renders the nine high-level section labels and no dotted keys', (
    tester,
  ) async {
    await _pumpHub(tester, _fixtureSections());

    // R4: the left list is the nine high-level sections only.
    for (final label in _sectionLabels) {
      expect(
        find.text(label),
        findsWidgets,
        reason: 'section "$label" must render in the left list',
      );
    }

    // R3: configuration syntax never renders in structured settings.
    expect(find.textContaining('rendering.'), findsNothing);
    expect(find.textContaining('chat.'), findsNothing);
    expect(find.textContaining('stt.'), findsNothing);
  });

  testWidgets('selecting appearance shows palette, markdown rendering, '
      'chrome and timestamps topic headers', (tester) async {
    await _pumpHub(tester, _fixtureSections());

    await _select(tester, 'appearance');

    for (final topic in _topicsBySection['appearance']!) {
      expect(
        find.text(topic),
        findsWidgets,
        reason: 'appearance must render the "$topic" topic card',
      );
    }
    // Another section's topics are not rendered.
    expect(find.text('progress output'), findsNothing);
    expect(find.text('toasts'), findsNothing);
    expect(find.text('speech-to-text'), findsNothing);
  });

  testWidgets('tapping chat swaps the right pane to the chat topics only', (
    tester,
  ) async {
    await _pumpHub(tester, _fixtureSections());

    await _select(tester, 'chat');

    for (final topic in _topicsBySection['chat']!) {
      expect(
        find.text(topic),
        findsWidgets,
        reason: 'chat must render the "$topic" topic card',
      );
    }
    // The previously selected appearance pane is gone.
    expect(find.text('palette'), findsNothing);
    expect(find.text('markdown rendering'), findsNothing);
    expect(find.text('chrome'), findsNothing);
    expect(find.text('timestamps'), findsNothing);

    // Swapping back restores the appearance pane.
    await _select(tester, 'appearance');
    expect(find.text('palette'), findsWidgets);
    expect(find.text('markdown rendering'), findsWidgets);
    expect(find.text('progress output'), findsNothing);
  });

  testWidgets('every section renders its own topic headers', (tester) async {
    await _pumpHub(tester, _fixtureSections());

    for (final label in _sectionLabels) {
      await _select(tester, label);
      for (final topic in _topicsBySection[label]!) {
        expect(
          find.text(topic),
          findsWidgets,
          reason: 'section "$label" must render the "$topic" topic card',
        );
      }
      // No other section's topic titles leak into this pane.
      // 2026-12-31 (V2 command menu): a MeeptSelect trigger shows its current
      // value as real text (the old DropdownButton hid it behind RichText), so
      // a stored value that happens to equal another section's topic word
      // (rendering.time_display = 'daemon') is data, not a leaked topic card.
      for (final other in _sectionLabels) {
        if (other == label) continue;
        for (final topic in _topicsBySection[other]!) {
          if (_topicsBySection[label]!.contains(topic)) continue;
          final leaks = find
              .text(topic)
              .evaluate()
              .where(
                (e) =>
                    e.findAncestorWidgetOfExactType<MeeptSelect<String>>() ==
                    null,
              )
              .toList();
          expect(
            leaks,
            isEmpty,
            reason: '"$topic" from "$other" must not render under "$label"',
          );
        }
      }
    }
  });
}
