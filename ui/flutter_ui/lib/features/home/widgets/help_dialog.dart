// Keyboard shortcut help dialog.
//
// Lifted verbatim from `features/home/home_screen.dart` (leaf 01-03 of the
// 20261219-gui-rail-shell tree): `_showHelpDialog` plus `_buildHelpRow` became
// [showShortcutHelp] and the private row builder. Every shortcut row and the
// `ctrl = cmd on mac` note are unchanged.
import 'package:flutter/material.dart';

import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// Open the keyboard shortcut reference dialog.
void showShortcutHelp(BuildContext context) {
  showDialog(
    context: context,
    builder: (context) => AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'keyboard shortcuts',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            _buildHelpRow('cmd+x / ctrl+x', 'command palette'),
            // The rail letters are real bindings (leaf 01-04 single-key
            // dispatch), not decoration: one key switches sections.
            _buildHelpRow('c s l t e o q', 'switch section'),
            _buildHelpRow('p / w', 'projects / voice'),
            _buildHelpRow('/', 'search'),
            _buildHelpRow('ctrl+v', 'cycle verbosity'),
            _buildHelpRow('cmd+k / ctrl+k', 'focus input (/)'),
            _buildHelpRow('cmd+f / ctrl+f', 'find in session'),
            _buildHelpRow('f', 'global search (sessions tab)'),
            _buildHelpRow('esc', 'stop turn (composer) / close / dismiss'),
            const SizedBox(height: 8),
            Text(
              'ctrl = cmd on mac; ctrl+v matches TUI on all platforms',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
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
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      ],
    ),
  );
}

Widget _buildHelpRow(String key, String description) {
  return Padding(
    padding: const EdgeInsets.symmetric(vertical: 3),
    child: Row(
      children: [
        SizedBox(
          width: 100,
          child: Text(
            key,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
              fontFamily: 'SourceCodePro',
            ),
          ),
        ),
        Expanded(
          child: Text(
            description,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.lightGray,
            ),
          ),
        ),
      ],
    ),
  );
}
