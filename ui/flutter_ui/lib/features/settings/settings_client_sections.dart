import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/constants.dart';
import '../../providers/background_prefs_provider.dart';
import '../../providers/client_config_provider.dart';
import '../../services/storage_service.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/palette_provider.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import 'background_picker.dart';
import 'palette_editor_dialog.dart';
import 'settings_hub.dart';
import 'settings_model.dart';
import 'settings_row.dart';
import 'settings_surface_state.dart';

/// Whether the custom `image path` row is revealed under the palette topic
/// (true after choosing `choose image file...`, or while a custom file is
/// stored). Resets to false whenever the active palette changes so a previous
/// palette's `choose image file...` selection cannot leak onto one with a
/// built-in background (D-15).
final backgroundPathVisibleProvider = StateProvider<bool>((ref) {
  ref.watch(paletteNameProvider);
  return false;
});

/// Bumped whenever the connection api token is saved or cleared so the token
/// status row re-reads storage instead of showing the previous state.
final apiKeyRevisionProvider = StateProvider<int>((ref) => 0);

const String _kBuiltInBackgroundOption = 'gui-bg (built in)';
const String _kChooseBackgroundOption = 'choose image file...';

/// Client-side settings sections (C1/C2): connection, appearance, chat,
/// speech, notifications and keybindings.
///
/// Rows whose key contains a dot map straight onto client.json5 and are
/// auto-bound by [SettingsHub] to the shared client config store. Rows whose
/// key has no dot are display-only here (the daemon and connection sections
/// are wired elsewhere).
List<SettingsSection> clientSettingsSections() {
  const tokenStorageHelp = kIsWeb
      ? 'stored in this browser for this device'
      : 'stored in the macOS keychain';
  // Every section is const; the palette row reads the merged theme registry
  // at build time through its rowBuilder, so nothing is baked here.
  return <SettingsSection>[
    const SettingsSection(
      id: 'connection',
      icon: Icons.swap_horiz,
      label: 'connection',
      help: 'daemon address and api token on this machine',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'daemon',
          help: 'where the gui reaches the daemon',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'connection-host',
              label: 'daemon host',
              help:
                  'the address of the daemon. use localhost when the daemon '
                  'runs on this computer',
              hint: 'hostname or ip of the machine running meept',
              kind: SettingKind.text,
              initial: 'localhost',
              rowBuilder: _connectionHostRow,
            ),
            SettingRowSpec(
              key: 'connection-port',
              label: 'daemon port',
              help:
                  'the http port the daemon listens on. change it only if '
                  'the daemon config uses a different port',
              hint: 'api port, default 8081',
              kind: SettingKind.number,
              initial: '8081',
              rowBuilder: _connectionPortRow,
            ),
          ],
        ),
        SettingTopic(
          title: 'api token',
          help: tokenStorageHelp,
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'connection-token',
              label: 'api token',
              help:
                  'the shared secret for this client. generate one with '
                  'meept token generate --save on the daemon host',
              hint: 'required when the daemon has auth enabled',
              kind: SettingKind.secret,
              initial: '',
              rowBuilder: _connectionTokenRow,
            ),
            SettingRowSpec(
              key: 'connection-token-status',
              label: 'token status',
              help:
                  'shows whether a token is saved in the keychain. a default '
                  'dev key warning appears here when the well-known key is '
                  'in use',
              hint: 'no token configured',
              kind: SettingKind.status,
              initial: 'off',
              rowBuilder: _connectionTokenStatusRow,
            ),
          ],
        ),
      ],
    ),
    const SettingsSection(
      id: 'appearance',
      icon: Icons.palette_outlined,
      label: 'appearance',
      help: 'theme palette, markdown rendering, chrome and timestamps',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'palette',
          help: 'colour variant and background image for the whole app',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'rendering.ui_theme',
              label: 'palette',
              help:
                  'the colour variant. meept is the house palette. the change '
                  'applies immediately and is saved for this client',
              hint: 'applies immediately and is saved for this client',
              kind: SettingKind.choice,
              rowBuilder: _paletteRow,
            ),
            SettingRowSpec(
              key: 'palette-editor-open',
              label: 'edit palette',
              help:
                  'opens the palette editor. change the colour roles, give '
                  'the variant a name and save it to your theme file',
              hint: 'open the palette editor for the current variant',
              kind: SettingKind.action,
              rowBuilder: _paletteEditorOpenRow,
            ),
            SettingRowSpec(
              key: 'rendering.background_image',
              label: 'show background image',
              help:
                  'paints the background picture behind the app panels. turn '
                  'off to hide it and keep a plain canvas colour instead',
              hint: 'show the background picture across the whole app',
              kind: SettingKind.toggle,
              initial: 'true',
              rowBuilder: _backgroundShowRow,
            ),
            SettingRowSpec(
              key: 'rendering.background_image_file',
              label: 'background image',
              help:
                  'picks the picture painted behind the app. the built in '
                  'picture belongs to the meept palette only; each palette '
                  'keeps its own images. choose image file lets you point at '
                  'your own png, jpg or webp picture on this computer',
              hint: 'built in picture or one of your own image files',
              kind: SettingKind.choice,
              options: <String>[
                _kBuiltInBackgroundOption,
                _kChooseBackgroundOption,
              ],
              initial: _kBuiltInBackgroundOption,
              rowBuilder: _backgroundSelectRow,
            ),
            SettingRowSpec(
              key: 'background-image-path',
              label: 'image path',
              help:
                  'full path to your own background picture. it is copied '
                  'into the active palette folder under meept backgrounds '
                  'when you confirm it',
              hint: 'path to a png, jpg or webp picture on this computer',
              kind: SettingKind.text,
              initial: '',
              rowBuilder: _backgroundPathRow,
              bindingKey: 'rendering.background_image_file',
            ),
          ],
        ),
        SettingTopic(
          title: 'markdown rendering',
          help: 'how assistant replies render in chat',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'rendering.markdown',
              label: 'markdown rendering',
              help:
                  'render replies as markdown. turn off to read the raw text '
                  'exactly as the model sent it',
              hint: 'headings, lists, code blocks and tables',
              kind: SettingKind.toggle,
              initial: 'true',
            ),
            SettingRowSpec(
              key: 'rendering.syntax_highlighting',
              label: 'syntax highlighting',
              help:
                  'highlights fenced code blocks using the language tag. '
                  'turn off for plain monochrome code',
              hint: 'colour code blocks by language',
              kind: SettingKind.toggle,
              initial: 'true',
            ),
            SettingRowSpec(
              key: 'rendering.word_wrap',
              label: 'word wrap',
              help:
                  'wraps long lines to the column width. turn off to keep '
                  'one line per source line with a horizontal scroll',
              hint: 'wrap long lines instead of scrolling sideways',
              kind: SettingKind.toggle,
              initial: 'true',
            ),
          ],
        ),
        SettingTopic(
          title: 'chrome',
          help: 'header and sidebar panels',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'rendering.show_header',
              label: 'show header',
              help:
                  'shows the session title bar above the conversation. hide '
                  'it to give the messages more vertical space',
              hint: 'session header above the conversation',
              kind: SettingKind.toggle,
              initial: 'true',
              tuiOnly: true,
            ),
            SettingRowSpec(
              key: 'rendering.sidebar_animation',
              label: 'sidebar animation',
              help:
                  'plays the dispatch animation in the sidebar while a turn '
                  'runs. turn off for a static view',
              hint: 'animated dispatch visualisation',
              kind: SettingKind.toggle,
              initial: 'true',
              tuiOnly: true,
            ),
            SettingRowSpec(
              key: 'rendering.sidebar.show_metrics',
              label: 'show metrics sparklines',
              help:
                  'shows small sparkline charts in the sidebar. turn off if '
                  'you do not use the sidebar metrics',
              hint: 'token and cost sparklines in the sidebar',
              kind: SettingKind.toggle,
              initial: 'true',
              tuiOnly: true,
            ),
            SettingRowSpec(
              key: 'rendering.sidebar.show_activity_feed',
              label: 'show activity feed',
              help:
                  'shows the recent event feed in the sidebar. turn off to '
                  'keep only the status panels',
              hint: 'recent events in the sidebar',
              kind: SettingKind.toggle,
              initial: 'true',
              tuiOnly: true,
            ),
          ],
        ),
        SettingTopic(
          title: 'timestamps',
          help: 'time zone used for agent quota times',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'rendering.time_display',
              label: 'quota timestamps',
              help:
                  'chooses which clock the hh:mm quota reset times use. daemon '
                  'is the daemon machine local time and local converts to '
                  'this device',
              hint: 'daemon time is the default; local uses this device zone',
              kind: SettingKind.choice,
              options: <String>['daemon', 'local'],
              initial: 'daemon',
            ),
          ],
        ),
      ],
    ),
    const SettingsSection(
      id: 'chat',
      icon: Icons.chat_bubble_outline,
      label: 'chat',
      help: 'verbosity, scrolling, stalled-turn window and session start',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'progress output',
          help: 'how much detail the chat shows while a turn runs',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'chat.verbosity',
              label: 'verbosity',
              help:
                  'quiet hides progress notes, normal shows the summary and '
                  'verbose shows every step',
              hint: 'quiet, normal or verbose progress output',
              kind: SettingKind.choice,
              options: <String>['quiet', 'normal', 'verbose'],
              initial: 'normal',
            ),
          ],
        ),
        SettingTopic(
          title: 'scrolling',
          help: 'mouse wheel and text selection behaviour',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'chat.scroll_speed',
              label: 'scroll speed',
              help:
                  'how many lines one mouse wheel notch scrolls. the default '
                  'is three lines per notch',
              hint: 'lines moved per mouse wheel step',
              kind: SettingKind.number,
              initial: '3',
              tuiOnly: true,
            ),
            SettingRowSpec(
              key: 'chat.auto_copy_on_release',
              label: 'auto-copy on release',
              help:
                  'copies any text you drag-select to the clipboard on mouse '
                  'release. off by default to avoid overwriting the clipboard',
              hint: 'copy selected text as soon as you release the mouse',
              kind: SettingKind.toggle,
              initial: 'false',
              tuiOnly: true,
            ),
          ],
        ),
        SettingTopic(
          title: 'stalled turns',
          help: 'when the chat flags a turn that produced no output',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'chat.liveness_timeout_seconds',
              label: 'liveness timeout',
              help:
                  'if a submitted turn sends no progress or result for this '
                  'many seconds the chat shows a stalled badge. set zero to '
                  'turn the check off',
              hint: 'seconds before a quiet turn is flagged; 0 disables',
              kind: SettingKind.number,
              initial: '120',
            ),
          ],
        ),
        SettingTopic(
          title: 'session',
          help: 'startup behaviour',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'session.auto_resume',
              label: 'auto-resume last session',
              help:
                  'on launch resumes the most recent session in the current '
                  'project. turn off to always start on a new session',
              hint: 'reopen the most recent session on launch',
              kind: SettingKind.toggle,
              initial: 'true',
            ),
            SettingRowSpec(
              key: 'session.default_name',
              label: 'default session name',
              help:
                  'the name used when you open a new session without typing '
                  'one yourself',
              hint: 'name given to new sessions',
              kind: SettingKind.text,
              initial: 'default',
            ),
          ],
        ),
      ],
    ),
    const SettingsSection(
      id: 'speech',
      icon: Icons.mic_none,
      label: 'speech',
      help: 'speech-to-text and text-to-speech engines',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'speech-to-text',
          help: 'dictate into the composer',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'stt.enabled',
              label: 'enable speech-to-text',
              help:
                  'turns on dictation. the chosen engine and language are '
                  'used when you start a recording',
              hint: 'show the mic control in the composer',
              kind: SettingKind.toggle,
              initial: 'false',
            ),
            SettingRowSpec(
              key: 'stt.engine',
              label: 'engine',
              help:
                  'which speech recogniser runs. whisper and parakeet run on '
                  'the daemon host and native uses the operating system '
                  'recogniser',
              hint: 'whisper, parakeet or the platform recogniser',
              kind: SettingKind.choice,
              options: <String>['whisper', 'parakeet', 'native'],
              initial: 'whisper',
            ),
            SettingRowSpec(
              key: 'stt.language',
              label: 'language',
              help:
                  'the expected spoken language. pick the closest match for '
                  'better recognition accuracy',
              hint: 'spoken language code',
              kind: SettingKind.choice,
              options: <String>['en', 'es', 'fr', 'de', 'en-gb'],
              initial: 'en',
            ),
            SettingRowSpec(
              key: 'stt.auto_send',
              label: 'auto-send transcription',
              help:
                  'when on the transcript is sent as a message immediately. '
                  'when off it lands in the composer so you can edit it',
              hint: 'send the text as soon as recording stops',
              kind: SettingKind.toggle,
              initial: 'false',
            ),
          ],
        ),
        SettingTopic(
          title: 'text-to-speech',
          help: 'read replies aloud',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'tts.enabled',
              label: 'enable text-to-speech',
              help:
                  'turns on spoken replies. each reply is queued or '
                  'interrupted per the behaviour below',
              hint: 'speak assistant replies',
              kind: SettingKind.toggle,
              initial: 'false',
            ),
            SettingRowSpec(
              key: 'tts.engine',
              label: 'engine',
              help:
                  'which voice engine speaks. piper uses the daemon voice '
                  'models and platform uses the operating system voice',
              hint: 'piper or the platform voice',
              kind: SettingKind.choice,
              options: <String>['piper', 'platform'],
              initial: 'piper',
            ),
            SettingRowSpec(
              key: 'tts.voice',
              label: 'voice',
              help:
                  'the voice identity used for speech. voices are registered '
                  'on the daemon host',
              hint: 'voice model name',
              kind: SettingKind.choice,
              options: <String>['danny-medium', 'amy', 'lessac'],
              initial: 'danny-medium',
            ),
            SettingRowSpec(
              key: 'tts.behavior.interrupt_on_new_msg',
              label: 'interrupt on new message',
              help:
                  'when on a new reply cuts off the one being spoken. when '
                  'off the new reply waits its turn',
              hint: 'stop the current speech when a new reply arrives',
              kind: SettingKind.toggle,
              initial: 'false',
            ),
            SettingRowSpec(
              key: 'tts.behavior.queue_messages',
              label: 'queue messages',
              help:
                  'queues replies instead of dropping them while the engine '
                  'is currently speaking aloud',
              hint: 'hold replies and speak them in order',
              kind: SettingKind.toggle,
              initial: 'false',
            ),
          ],
        ),
      ],
    ),
    const SettingsSection(
      id: 'notifications',
      icon: Icons.notifications_none,
      label: 'notifications',
      help: 'local toast behaviour on this client',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'toasts',
          help: 'pop-up notifications from the app',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'notifications.do_not_disturb',
              label: 'do not disturb',
              help:
                  'suppresses local toast pop-ups on this client. it does not '
                  'change the daemon side event emission',
              hint: 'suppress local toast notifications',
              kind: SettingKind.toggle,
              initial: 'false',
              tuiOnly: true,
            ),
          ],
        ),
      ],
    ),
    const SettingsSection(
      id: 'keybindings',
      icon: Icons.keyboard_alt_outlined,
      label: 'keybindings',
      help: 'escape behaviour and vim keys (shared client config)',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'mode',
          help: 'keyboard behaviour in the composer',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'keybindings.escape_behavior',
              label: 'escape behavior',
              help:
                  'what the escape key does in the composer. once clears the '
                  'input and twice also stops a running turn on the second '
                  'press, off does nothing',
              hint: 'once clears input, twice stops the turn',
              kind: SettingKind.choice,
              options: <String>['once', 'twice', 'off'],
              initial: 'once',
              tuiOnly: true,
            ),
            SettingRowSpec(
              key: 'vim.enabled',
              label: 'vim keys',
              help:
                  'turns on vim style editing in the composer. normal, insert '
                  'and visual modes become available',
              hint: 'use vim motions and modes in the composer',
              kind: SettingKind.toggle,
              initial: 'false',
              tuiOnly: true,
            ),
            SettingRowSpec(
              key: 'keybindings.command_mode',
              label: 'command mode key',
              help:
                  'the key chord that enters command mode. leave the default '
                  'unless it clashes with another app',
              hint: 'key that opens command mode',
              kind: SettingKind.text,
              initial: 'ctrl+x',
              tuiOnly: true,
            ),
          ],
        ),
      ],
    ),
  ];
}

/// Row builder for the palette topic's `palette` variant dropdown (C4).
///
/// Reads the merged palette registry at build time (never baked into the row
/// spec) and watches [paletteRevisionProvider], so a user variant saved in the
/// palette editor joins the option list immediately.
// The palette law (test/e2e/palette_repaint_law_test.dart) forbids const
// instances of colour-bearing widgets in lib/, so the builder deliberately
// instantiates this row without const.
// ignore: prefer_const_constructors
Widget _paletteRow(BuildContext context) => _PaletteRow();

class _PaletteRow extends ConsumerWidget {
  const _PaletteRow();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    ref.watch(paletteRevisionProvider);
    final binding = SettingsRowScope.maybeOf(context);
    final hasPending = binding?.hasPending ?? false;
    // While a write is pending (or failed and awaiting retry or discard) show
    // the pending value like the generic hub rows do.
    final pendingValue = hasPending ? binding!.pendingValue : null;
    final storedValue = ref
        .watch(clientConfigProvider)
        .read('rendering.ui_theme');
    final current = pendingValue is String
        ? pendingValue
        : (storedValue is String && storedValue.isNotEmpty
              ? storedValue
              : 'meept');
    // Registry-driven: one option per merged palette variant, so every
    // registry variant is reachable and a new tokens.json5 variant needs no
    // edit here. A stored value outside the registry stays visible as the
    // current choice instead of an empty dropdown.
    final registry = paletteVariantNames;
    final options = <String>[
      if (!registry.contains(current)) current,
      ...registry,
    ];
    final optionStyle = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textPrimary,
      fontSize: 11,
    );
    return SettingsRow(
      label: 'palette',
      help:
          'the colour variant. meept is the house palette. the change '
          'applies immediately and is saved for this client',
      hint: 'applies immediately and is saved for this client',
      dirty: hasPending,
      trailing: LayoutBuilder(
        builder: (context, constraints) => DropdownButton<String>(
          // Expanded when the bounded trailing slot is narrower than the
          // option text (D-06: narrow panes must ellipsize, not overflow).
          isExpanded: constraints.maxWidth < 320,
          value: options.contains(current) ? current : null,
          dropdownColor: palette.surfaceAlt,
          style: optionStyle,
          // Selected item renders as RichText so the closed dropdown does not
          // put the option labels into the plain Text finder tree.
          selectedItemBuilder: (context) => [
            for (final option in options)
              Align(
                alignment: Alignment.centerLeft,
                child: RichText(
                  text: TextSpan(text: option, style: optionStyle),
                  overflow: TextOverflow.ellipsis,
                ),
              ),
          ],
          underline: Container(height: 1, color: palette.border),
          iconEnabledColor: palette.textMuted,
          items: [
            for (final option in options)
              DropdownMenuItem<String>(value: option, child: Text(option)),
          ],
          onChanged: binding == null
              ? null
              : (selected) async {
                  if (selected == null) return;
                  await binding.apply(selected);
                },
        ),
      ),
    );
  }
}

/// Row builder for the palette topic's `edit palette` button (C4).
// ignore: prefer_const_constructors
Widget _paletteEditorOpenRow(BuildContext context) => _PaletteEditorOpenRow();

class _PaletteEditorOpenRow extends ConsumerWidget {
  const _PaletteEditorOpenRow();

  static const String _help =
      'opens the palette editor. change the colour roles, give the variant '
      'a name and save it to your theme file';

  Future<void> _open(BuildContext context, WidgetRef ref) async {
    final current = ref.read(paletteProvider).name;
    final saved = await showPaletteEditorDialog(
      context,
      baseVariantName: current,
    );
    if (saved == null || !context.mounted) return;
    final messenger = ScaffoldMessenger.maybeOf(context);
    final notifier = ref.read(clientConfigProvider.notifier);
    ref.read(paletteRevisionProvider.notifier).state++;
    try {
      await notifier.setValue('rendering.ui_theme', saved);
    } catch (e) {
      // R2-07: the revision bump re-keys /settings before this PATCH
      // resolves, so this row's context may be gone; the messenger captured
      // above still surfaces the failure.
      messenger?.showSnackBar(
        SnackBar(
          content: Text(
            'could not save palette choice: ${surfaceErrorLine(e)}',
          ),
        ),
      );
    }
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    return SettingsRow(
      label: 'edit palette',
      help: _help,
      hint: 'open the palette editor for the current variant',
      trailing: OutlinedButton(
        key: const ValueKey('palette-editor-open'),
        onPressed: () => _open(context, ref),
        style: OutlinedButton.styleFrom(
          minimumSize: const Size(120, 44),
          foregroundColor: palette.textPrimary,
          side: BorderSide(color: palette.border),
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
        ),
        child: Text(
          'edit palette',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
            fontSize: 11,
          ),
        ),
      ),
    );
  }
}

/// Row builder for the palette topic's `show background image` switch.
// ignore: prefer_const_constructors
Widget _backgroundShowRow(BuildContext context) => _BackgroundShowRow();

class _BackgroundShowRow extends ConsumerWidget {
  const _BackgroundShowRow();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final prefs = ref.watch(backgroundPrefsProvider);
    final binding = SettingsRowScope.maybeOf(context);
    // While a background write is pending (or failed and awaiting retry or
    // discard) show the pending value like the generic hub rows do, so a
    // failed write does not snap back under the retry/discard save bar.
    final hasPending = binding?.hasPending ?? false;
    final show = hasPending ? binding!.pendingValue == true : prefs.show;
    return SettingsRow(
      label: 'show background image',
      help:
          'paints the background picture behind the app panels. turn off to '
          'hide it and keep a plain canvas colour instead',
      hint: 'show the background picture across the whole app',
      dirty: hasPending,
      trailing: Switch(
        value: show,
        onChanged: binding == null
            ? null
            : (value) async {
                await binding.apply(value);
              },
        activeTrackColor: palette.primary.withValues(alpha: 0.35),
        activeThumbColor: palette.primary,
        inactiveThumbColor: palette.textMuted,
        inactiveTrackColor: palette.surfaceAlt,
      ),
    );
  }
}

/// Row builder for the palette topic's `background image` select.
Widget _backgroundSelectRow(BuildContext context) =>
    // ignore: prefer_const_constructors
    _BackgroundSelectRow();

class _BackgroundSelectRow extends ConsumerWidget {
  const _BackgroundSelectRow();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final paletteName = ref.watch(paletteProvider).name;
    final prefs = ref.watch(backgroundPrefsProvider);
    final customVisible = ref.watch(backgroundPathVisibleProvider);
    final binding = SettingsRowScope.maybeOf(context);
    final hasPending = binding?.hasPending ?? false;
    final hasBuiltIn = hasBuiltInBackground(paletteName);
    // User files are palette-scoped: list only the active palette folder.
    final userFiles = listUserBackgroundFiles(palette: paletteName);
    // A pending edit (optimistic or failed) drives the shown selection so a
    // failed write stays visible until retried or discarded.
    final pendingValue = hasPending ? binding!.pendingValue : null;
    final stored = pendingValue is String ? pendingValue : prefs.file;
    final selected = stored.isNotEmpty
        ? stored
        : (customVisible || !hasBuiltIn
              ? _kChooseBackgroundOption
              : _kBuiltInBackgroundOption);
    final options = <String>[
      if (hasBuiltIn) _kBuiltInBackgroundOption,
      ...userFiles,
      if (stored.isNotEmpty && !userFiles.contains(stored)) stored,
      _kChooseBackgroundOption,
    ];
    final fallbackOption = hasBuiltIn
        ? _kBuiltInBackgroundOption
        : _kChooseBackgroundOption;
    final optionStyle = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textPrimary,
      fontSize: 11,
    );
    return SettingsRow(
      label: 'background image',
      help:
          'picks the picture painted behind the app. the built in picture '
          'belongs to the meept palette only; each palette keeps its own '
          'images. choose image file lets you point at your own png, jpg or '
          'webp picture on this computer',
      hint: 'built in picture or one of your own image files',
      dirty: hasPending,
      trailing: LayoutBuilder(
        builder: (context, constraints) => DropdownButton<String>(
          // Expanded when the bounded trailing slot is narrower than the
          // option text (D-06: narrow panes must ellipsize, not overflow).
          isExpanded: constraints.maxWidth < 320,
          value: options.contains(selected) ? selected : fallbackOption,
          dropdownColor: palette.surfaceAlt,
          style: optionStyle,
          // Selected item renders as RichText so the closed dropdown does not
          // put the option labels into the plain Text finder tree.
          selectedItemBuilder: (context) => [
            for (final option in options)
              Align(
                alignment: Alignment.centerLeft,
                child: RichText(
                  text: TextSpan(text: option, style: optionStyle),
                  overflow: TextOverflow.ellipsis,
                ),
              ),
          ],
          underline: Container(height: 1, color: palette.border),
          iconEnabledColor: palette.textMuted,
          items: [
            for (final option in options)
              DropdownMenuItem<String>(value: option, child: Text(option)),
          ],
          onChanged: (prefs.show && binding != null)
              ? (value) async {
                  if (value == null) return;
                  if (value == _kBuiltInBackgroundOption) {
                    ref.read(backgroundPathVisibleProvider.notifier).state =
                        false;
                    if (stored.isNotEmpty) {
                      await binding.apply('');
                    }
                  } else if (value == _kChooseBackgroundOption) {
                    ref.read(backgroundPathVisibleProvider.notifier).state =
                        true;
                  } else if (value != stored) {
                    // Selecting a stored user file for this palette.
                    ref.read(backgroundPathVisibleProvider.notifier).state =
                        false;
                    await binding.apply(value);
                  }
                }
              : null,
        ),
      ),
    );
  }
}

/// Row builder for the conditional `image path` row revealed when the user
/// selects `choose image file...`.
Widget _backgroundPathRow(BuildContext context) => const _BackgroundPathRow();

class _BackgroundPathRow extends ConsumerStatefulWidget {
  const _BackgroundPathRow();

  @override
  ConsumerState<_BackgroundPathRow> createState() => _BackgroundPathRowState();
}

class _BackgroundPathRowState extends ConsumerState<_BackgroundPathRow> {
  final TextEditingController _controller = TextEditingController();
  String? _error;

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  Future<void> _applyPath(String path) async {
    final paletteName = ref.read(paletteProvider).name;
    String? stored;
    try {
      stored = await storeBackgroundImagePath(path, palette: paletteName);
    } catch (_) {
      stored = null;
    }
    if (!mounted) return;
    if (stored == null || stored.isEmpty) {
      setState(
        () => _error = 'that path is not a readable png, jpg or webp picture',
      );
      return;
    }
    final binding = SettingsRowScope.maybeOf(context);
    if (binding == null) {
      setState(
        () => _error = 'could not save background image: no settings hub',
      );
      return;
    }
    setState(() => _error = null);
    // The write travels through the hub's dirty model so a failure leaves a
    // retry/discard save-bar entry naming the error instead of failing
    // silently.
    await binding.apply(stored);
  }

  Future<void> _browse() async {
    final current = ref.read(backgroundPrefsProvider).file;
    final paletteName = ref.read(paletteProvider).name;
    String? stored;
    try {
      stored = await pickBackgroundImage(
        context,
        current: current,
        palette: paletteName,
      );
    } catch (e) {
      if (!mounted) return;
      setState(
        () => _error =
            'could not open the image picker: '
            '${friendlySettingsError(e)}',
      );
      return;
    }
    if (!mounted || stored == null) return;
    final binding = SettingsRowScope.maybeOf(context);
    if (binding == null) {
      setState(
        () => _error = 'could not save background image: no settings hub',
      );
      return;
    }
    setState(() => _error = null);
    await binding.apply(stored);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final binding = SettingsRowScope.maybeOf(context);
    final visible =
        ref.watch(backgroundPathVisibleProvider) ||
        ref.watch(backgroundPrefsProvider).file.isNotEmpty ||
        (binding?.hasPending ?? false);
    if (!visible) return const SizedBox.shrink();
    const help =
        'full path to your own background picture. it is copied into the '
        'active palette folder under meept backgrounds when you confirm it';
    if (kIsWeb) {
      return SettingsRow(
        label: 'image path',
        help: help,
        hint:
            'custom image files are native only. the web app keeps the built '
            'in picture',
        trailing: Text(
          'native only',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 11,
          ),
        ),
      );
    }
    return SettingsRow(
      label: 'image path',
      help: help,
      hint: _error ?? 'path to a png, jpg or webp picture on this computer',
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          SizedBox(
            width: 160,
            child: Tooltip(
              message:
                  'type the full path to a png, jpg or webp picture and press '
                  'enter to copy it into meept',
              child: TextField(
                controller: _controller,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
                decoration: InputDecoration(
                  isDense: true,
                  contentPadding: const EdgeInsets.symmetric(
                    horizontal: 9,
                    vertical: 8,
                  ),
                  hintText: 'picture path',
                  filled: true,
                  fillColor: palette.background,
                  enabledBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(6),
                    borderSide: BorderSide(color: palette.border),
                  ),
                  focusedBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(6),
                    borderSide: BorderSide(color: palette.primary),
                  ),
                ),
                onSubmitted: _applyPath,
              ),
            ),
          ),
          const SizedBox(width: 6),
          Tooltip(
            message: 'open the picker dialog to choose a background picture',
            child: OutlinedButton(
              onPressed: _browse,
              style: OutlinedButton.styleFrom(
                foregroundColor: palette.textPrimary,
                side: BorderSide(color: palette.border),
                padding: const EdgeInsets.symmetric(
                  horizontal: 10,
                  vertical: 8,
                ),
                shape: RoundedRectangleBorder(
                  borderRadius: BorderRadius.circular(6),
                ),
              ),
              child: Text(
                'choose file',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// Connection rows: persisted to local storage (host, port, keychain token).
// Saved on Enter so the settings page never lists an unpersistable row in its
// save bar (the old single panel had a separate 'save connection' button).
// While a draft differs from the stored value the row shows a dirty dot and a
// hint, and registers itself with [settingsNestedDirtyProvider] so the hub's
// exit guard and section-switch guard warn before a draft is dropped.
// ---------------------------------------------------------------------------

Widget _connectionHostRow(BuildContext context) => const _ConnectionHostRow();

class _ConnectionHostRow extends ConsumerStatefulWidget {
  const _ConnectionHostRow();

  @override
  ConsumerState<_ConnectionHostRow> createState() => _ConnectionHostRowState();
}

class _ConnectionHostRowState extends ConsumerState<_ConnectionHostRow> {
  static const String _dirtySource = 'connection-host';

  late final SettingsNestedDirtyTracker _dirtyTracker;
  late final TextEditingController _controller;
  late String _savedValue;
  String? _note;

  bool get _dirty => _controller.text.trim() != _savedValue;

  @override
  void initState() {
    super.initState();
    _dirtyTracker = ref.read(settingsNestedDirtyProvider);
    _controller = TextEditingController(
      text: StorageService.instance.getApiHost() ?? 'localhost',
    );
    _savedValue = _controller.text.trim();
  }

  @override
  void dispose() {
    _dirtyTracker.setDirty(_dirtySource, false);
    _controller.dispose();
    super.dispose();
  }

  void _onChanged(String _) {
    _dirtyTracker.setDirty(_dirtySource, _dirty);
    setState(() {
      if (_note != null) _note = null;
    });
  }

  Future<void> _save(String raw) async {
    final host = raw.trim();
    if (host.isEmpty) {
      setState(() => _note = 'host is required');
      return;
    }
    try {
      await StorageService.instance.setApiHost(host);
    } catch (e) {
      if (!mounted) return;
      setState(
        () => _note = 'could not save host: ${friendlySettingsError(e)}',
      );
      return;
    }
    if (!mounted) return;
    _savedValue = host;
    _dirtyTracker.setDirty(_dirtySource, false);
    setState(() => _note = 'saved $host - restart or reconnect to apply');
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final dirty = _dirty;
    return SettingsRow(
      label: 'daemon host',
      help:
          'the address of the daemon. use localhost when the daemon runs on '
          'this computer',
      hint:
          _note ??
          (dirty
              ? 'unsaved change - press enter to save'
              : 'hostname or ip of the machine running meept'),
      dirty: dirty,
      trailing: SizedBox(
        width: 180,
        child: TextField(
          controller: _controller,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
            fontSize: 11,
          ),
          decoration: InputDecoration(
            isDense: true,
            contentPadding: const EdgeInsets.symmetric(
              horizontal: 9,
              vertical: 8,
            ),
            hintText: 'localhost',
            filled: true,
            fillColor: palette.background,
            enabledBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.border),
            ),
            focusedBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.primary),
            ),
          ),
          onChanged: _onChanged,
          onSubmitted: _save,
        ),
      ),
    );
  }
}

Widget _connectionPortRow(BuildContext context) => const _ConnectionPortRow();

class _ConnectionPortRow extends ConsumerStatefulWidget {
  const _ConnectionPortRow();

  @override
  ConsumerState<_ConnectionPortRow> createState() => _ConnectionPortRowState();
}

class _ConnectionPortRowState extends ConsumerState<_ConnectionPortRow> {
  static const String _dirtySource = 'connection-port';

  late final SettingsNestedDirtyTracker _dirtyTracker;
  late final TextEditingController _controller;
  late String _savedValue;
  String? _note;

  bool get _dirty => _controller.text.trim() != _savedValue;

  @override
  void initState() {
    super.initState();
    _dirtyTracker = ref.read(settingsNestedDirtyProvider);
    _controller = TextEditingController(
      text: '${StorageService.instance.getApiPort() ?? 8081}',
    );
    _savedValue = _controller.text.trim();
  }

  @override
  void dispose() {
    _dirtyTracker.setDirty(_dirtySource, false);
    _controller.dispose();
    super.dispose();
  }

  void _onChanged(String _) {
    _dirtyTracker.setDirty(_dirtySource, _dirty);
    setState(() {
      if (_note != null) _note = null;
    });
  }

  Future<void> _save(String raw) async {
    final port = int.tryParse(raw.trim());
    if (port == null || port < 1 || port > 65535) {
      setState(() => _note = 'port must be a number between 1 and 65535');
      return;
    }
    try {
      await StorageService.instance.setApiPort(port);
    } catch (e) {
      if (!mounted) return;
      setState(
        () => _note = 'could not save port: ${friendlySettingsError(e)}',
      );
      return;
    }
    if (!mounted) return;
    _savedValue = '$port';
    _dirtyTracker.setDirty(_dirtySource, false);
    setState(() => _note = 'saved port $port - restart or reconnect to apply');
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final dirty = _dirty;
    return SettingsRow(
      label: 'daemon port',
      help:
          'the http port the daemon listens on. change it only if the daemon '
          'config uses a different port',
      hint:
          _note ??
          (dirty
              ? 'unsaved change - press enter to save'
              : 'api port, default 8081'),
      dirty: dirty,
      trailing: SizedBox(
        width: 90,
        child: TextField(
          controller: _controller,
          keyboardType: TextInputType.number,
          textAlign: TextAlign.right,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
            fontSize: 11,
          ),
          decoration: InputDecoration(
            isDense: true,
            contentPadding: const EdgeInsets.symmetric(
              horizontal: 9,
              vertical: 8,
            ),
            filled: true,
            fillColor: palette.background,
            enabledBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.border),
            ),
            focusedBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.primary),
            ),
          ),
          onChanged: _onChanged,
          onSubmitted: _save,
        ),
      ),
    );
  }
}

Widget _connectionTokenRow(BuildContext context) => const _ConnectionTokenRow();

class _ConnectionTokenRow extends ConsumerStatefulWidget {
  const _ConnectionTokenRow();

  @override
  ConsumerState<_ConnectionTokenRow> createState() =>
      _ConnectionTokenRowState();
}

class _ConnectionTokenRowState extends ConsumerState<_ConnectionTokenRow> {
  static const String _dirtySource = 'connection-token';

  late final SettingsNestedDirtyTracker _dirtyTracker;
  final TextEditingController _controller = TextEditingController();
  String _savedValue = '';
  String? _note;

  bool get _dirty => _controller.text.trim() != _savedValue;

  @override
  void initState() {
    super.initState();
    _dirtyTracker = ref.read(settingsNestedDirtyProvider);
  }

  @override
  void dispose() {
    _dirtyTracker.setDirty(_dirtySource, false);
    _controller.dispose();
    super.dispose();
  }

  void _onChanged(String _) {
    _dirtyTracker.setDirty(_dirtySource, _dirty);
    setState(() {
      if (_note != null) _note = null;
    });
  }

  Future<void> _save(String raw) async {
    final token = raw.trim();
    if (token.isNotEmpty && token.length < 8) {
      setState(() => _note = 'token must be at least 8 characters');
      return;
    }
    try {
      await StorageService.instance.setApiKey(token);
    } catch (e) {
      if (!mounted) return;
      setState(
        () => _note = 'could not save token: ${friendlySettingsError(e)}',
      );
      return;
    }
    if (!mounted) return;
    _savedValue = token;
    _dirtyTracker.setDirty(_dirtySource, false);
    ref.read(apiKeyRevisionProvider.notifier).state++;
    final savedNote = token.isEmpty
        ? 'token cleared - no token configured'
        : (kIsWeb
              ? 'saved token in this browser'
              : 'saved token to the keychain');
    setState(() => _note = savedNote);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final dirty = _dirty;
    return SettingsRow(
      label: 'api token',
      help:
          'the shared secret for this client. generate one with meept token '
          'generate --save on the daemon host',
      hint:
          _note ??
          (dirty
              ? 'unsaved change - press enter to save'
              : 'required when the daemon has auth enabled'),
      dirty: dirty,
      trailing: SizedBox(
        width: 180,
        child: TextField(
          controller: _controller,
          obscureText: true,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
            fontSize: 11,
          ),
          decoration: InputDecoration(
            isDense: true,
            contentPadding: const EdgeInsets.symmetric(
              horizontal: 9,
              vertical: 8,
            ),
            hintText: 'enter API token',
            filled: true,
            fillColor: palette.background,
            enabledBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.border),
            ),
            focusedBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.primary),
            ),
          ),
          onChanged: _onChanged,
          onSubmitted: _save,
        ),
      ),
    );
  }
}

Widget _connectionTokenStatusRow(BuildContext context) =>
    const _ConnectionTokenStatusRow();

class _ConnectionTokenStatusRow extends ConsumerStatefulWidget {
  const _ConnectionTokenStatusRow();

  @override
  ConsumerState<_ConnectionTokenStatusRow> createState() =>
      _ConnectionTokenStatusRowState();
}

class _ConnectionTokenStatusRowState
    extends ConsumerState<_ConnectionTokenStatusRow> {
  String? _status;
  bool _isDefaultKey = false;
  bool _keychainReadFailed = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    String? key;
    var readFailed = false;
    try {
      key = await StorageService.instance.getApiKeyAsync();
    } catch (_) {
      // Secure storage can be unavailable (web without a secure context, a
      // missing plugin, a locked keychain). Fall back to the local copy so
      // the status still reflects a token instead of sitting on 'checking'.
      readFailed = true;
      key = StorageService.instance.getApiKey();
    }
    if (!mounted) return;
    setState(() {
      _status = key != null && key.isNotEmpty
          ? 'token configured'
          : 'no token configured';
      _isDefaultKey =
          key != null &&
          key.isNotEmpty &&
          AppConstants.defaultApiKey.isNotEmpty &&
          key == AppConstants.defaultApiKey;
      _keychainReadFailed = readFailed;
    });
  }

  String get _hint {
    if (_isDefaultKey) {
      return 'using the default dev api key - run meept token generate --save';
    }
    if (_keychainReadFailed) {
      return 'keychain read unavailable - checked local storage instead';
    }
    if (kIsWeb) return 'the token is stored in this browser for this device';
    return 'the token is stored in the macOS keychain, never in config';
  }

  @override
  Widget build(BuildContext context) {
    ref.listen<int>(apiKeyRevisionProvider, (previous, next) => _load());
    final palette = CyberpunkColors.active;
    return SettingsRow(
      label: 'token status',
      help: kIsWeb
          ? 'shows whether a token is saved in this browser for this device. '
                'a default dev key warning appears here when the well-known '
                'key is in use'
          : 'shows whether a token is saved in the keychain. a default dev '
                'key warning appears here when the well-known key is in use',
      hint: _hint,
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Flexible(
            child: Text(
              _status ?? 'checking',
              overflow: TextOverflow.ellipsis,
              maxLines: 1,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: _isDefaultKey ? palette.warning : palette.textMuted,
                fontSize: 11,
              ),
            ),
          ),
          const SizedBox(width: 4),
          IconButton(
            visualDensity: VisualDensity.compact,
            iconSize: 14,
            tooltip: 'refresh token status',
            icon: Icon(Icons.refresh, size: 14, color: palette.textMuted),
            onPressed: _load,
          ),
        ],
      ),
    );
  }
}
