// Keyboard shortcut help dialog.
//
// Lifted verbatim from `features/home/home_screen.dart` (leaf 01-03 of the
// 20261219-gui-rail-shell tree): `_showHelpDialog` plus `_buildHelpRow` became
// [showShortcutHelp] and the private row builder. Rows mirror the bindings the
// shell actually dispatches (core/shortcuts.dart + gui_shell.dart), so the
// reference cannot advertise a chord the app does not have.
//
// AMENDED 2026-12-31 (owner directive: both surfaces bind sessions = s,
// collections = c): the chat section moved from 'c' to 's' (kSectionKeys), the
// section row is `s l t e o q` again, and the palette-only collections lane is
// `c`. The rows are extracted to [kHelpRows] so a test can pin them against
// kSectionKeys / CommandPalette.keyIndex instead of only checking the title.
import 'package:material_ui/material_ui.dart';

import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// Key/description rows rendered by the shortcut reference, in display order.
///
/// Every key here must be a live binding: a row is either a kSectionKeys
/// letter, a CommandPalette.keyIndex letter, a shortcut in core/shortcuts.dart
/// + gui_shell.dart, or the shell's `?` help trigger. The section letters are
/// `s l t e o q` (the TUI letters); `c` is the collections palette row.
const List<({String keys, String description})> kHelpRows = [
  (keys: 'ctrl+x', description: 'command palette'),
  // The rail letters are real bindings (leaf 01-04 single-key dispatch),
  // not decoration: one key switches sections. Sessions = 's' (2026-12-31
  // owner directive); automations' rail-only 'a' has its own row below.
  (keys: 's l t e o q', description: 'switch section'),
  (keys: 'a', description: 'automations (gui only)'),
  (keys: 'c', description: 'collections lane'),
  (keys: 'ctrl+1..7', description: 'switch section by rail order'),
  (keys: 'p / w', description: 'projects / voice'),
  (keys: '/', description: 'search'),
  (keys: 'f', description: 'global search (sessions home)'),
  (
    keys: 'b i m u v n r',
    description:
        'kanban, intake, memory, users, memory review, '
        'new session, edit description',
  ),
  (keys: 'ctrl+v', description: 'cycle verbosity'),
  (keys: 'ctrl+k', description: 'focus input (/)'),
  (keys: 'ctrl+f', description: 'find in session'),
  (keys: 'ctrl+p', description: 'fuzzy finder (search)'),
  (keys: 'ctrl+s', description: 'steer mode / sessions'),
  (keys: 'ctrl+t', description: 'toggle tts'),
  (keys: 'ctrl+c', description: 'stop active turn'),
  (keys: 'ctrl+\\', description: 'toggle context drawer'),
  (keys: '?', description: 'this shortcut reference'),
  (keys: 'esc', description: 'stop turn (composer) / close / dismiss'),
];

/// Open the keyboard shortcut reference dialog.
void showShortcutHelp(BuildContext context) {
  showDialog(
    context: context,
    builder: (context) => AlertDialog(
      backgroundColor: CyberpunkColors.active.surface,
      title: Text(
        'keyboard shortcuts',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.active.primary,
        ),
      ),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (final row in kHelpRows)
              _buildHelpRow(row.keys, row.description),
            const SizedBox(height: 8),
            Text(
              'ctrl is used on every platform (tui parity). '
              'cmd+\\ also toggles the context drawer on mac.',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 10,
              ),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: Text(
            'close',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.active.primary,
            ),
          ),
        ),
      ],
    ),
  );
}

Widget _buildHelpRow(String key, String description) {
  final palette = CyberpunkColors.active;
  return Padding(
    padding: const EdgeInsets.symmetric(vertical: 3),
    child: Row(
      children: [
        SizedBox(
          width: 100,
          child: Text(
            key,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.primary,
              fontFamily: 'SourceCodePro',
            ),
          ),
        ),
        Expanded(
          child: Text(
            description,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
            ),
          ),
        ),
      ],
    ),
  );
}
