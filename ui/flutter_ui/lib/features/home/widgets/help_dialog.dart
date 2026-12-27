// Keyboard shortcut help dialog.
//
// Lifted verbatim from `features/home/home_screen.dart` (leaf 01-03 of the
// 20261219-gui-rail-shell tree): `_showHelpDialog` plus `_buildHelpRow` became
// [showShortcutHelp] and the private row builder. Rows mirror the bindings the
// shell actually dispatches (core/shortcuts.dart + gui_shell.dart), so the
// reference cannot advertise a chord the app does not have.
import 'package:flutter/material.dart';

import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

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
            _buildHelpRow('ctrl+x', 'command palette'),
            // The rail letters are real bindings (leaf 01-04 single-key
            // dispatch), not decoration: one key switches sections.
            _buildHelpRow('c s l t e o q', 'switch section'),
            _buildHelpRow('a', 'automations (gui only)'),
            _buildHelpRow('ctrl+1..7', 'switch section by rail order'),
            _buildHelpRow('p / w', 'projects / voice'),
            _buildHelpRow('/', 'search'),
            _buildHelpRow('f', 'global search (sessions home)'),
            _buildHelpRow(
              'b i m u v n r',
              'kanban, intake, memory, users, memory review, '
                  'new session, edit description',
            ),
            _buildHelpRow('ctrl+v', 'cycle verbosity'),
            _buildHelpRow('ctrl+k', 'focus input (/)'),
            _buildHelpRow('ctrl+f', 'find in session'),
            _buildHelpRow('ctrl+p', 'fuzzy finder (search)'),
            _buildHelpRow('ctrl+s', 'steer mode / sessions'),
            _buildHelpRow('ctrl+t', 'toggle tts'),
            _buildHelpRow('ctrl+c', 'stop active turn'),
            _buildHelpRow('ctrl+\\', 'toggle context drawer'),
            _buildHelpRow('?', 'this shortcut reference'),
            _buildHelpRow('esc', 'stop turn (composer) / close / dismiss'),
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
