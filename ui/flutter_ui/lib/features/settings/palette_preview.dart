// Live preview for the palette editor dialog (contract C3).
//
// A miniature meept shell painted ONLY from the dialog's local colour map so
// editing never touches the active theme (palette_app.dart pops PopupRoutes
// and re-keys MaterialApp on a theme-name change). Every element carries a
// `palette-preview-<id>` key matching `kPreviewElementRoles` and, when
// tapped, reports its first mapped role to the dialog, which selects and
// scrolls the matching role row into view.

import 'package:flutter/material.dart';

import '../../theme/colors.dart';
import 'palette_editor_dialog.dart' show kPreviewElementRoles;

/// Stateless miniature shell preview. [colors] maps every palette role to
/// the locally edited [Color]; [onSelect] receives the first role mapped to
/// the tapped element; [selectedRole] highlights the element that owns it.
class PalettePreview extends StatelessWidget {
  const PalettePreview({
    super.key,
    required this.colors,
    required this.onSelect,
    this.selectedRole,
  });

  final Map<String, Color> colors;
  final ValueChanged<String> onSelect;
  final String? selectedRole;

  Color _c(String role) => colors[role] ?? CyberpunkColors.active.background;

  Widget _el(String id, Widget child) {
    final roles = kPreviewElementRoles[id]!;
    final highlighted = selectedRole != null && roles.first == selectedRole;
    return GestureDetector(
      key: ValueKey('palette-preview-$id'),
      behavior: HitTestBehavior.opaque,
      onTap: () => onSelect(roles.first),
      child: Container(
        foregroundDecoration: highlighted
            ? BoxDecoration(
                border: Border.all(color: _c('primaryBright'), width: 1.5),
              )
            : null,
        child: child,
      ),
    );
  }

  TextStyle _t(String role, double size) =>
      TextStyle(fontSize: size, color: _c(role), height: 1.2);

  @override
  Widget build(BuildContext context) {
    return SingleChildScrollView(
      child: _el(
        'bg',
        Container(
          decoration: BoxDecoration(
            gradient: LinearGradient(
              begin: Alignment.topLeft,
              end: Alignment.bottomRight,
              colors: [_c('background'), _c('backgroundTint')],
            ),
          ),
          padding: const EdgeInsets.all(6),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _rail(),
              const SizedBox(width: 6),
              _sessions(),
              const SizedBox(width: 6),
              Expanded(child: _main()),
            ],
          ),
        ),
      ),
    );
  }

  Widget _rail() {
    Widget item(String label) => Padding(
      padding: const EdgeInsets.symmetric(vertical: 3),
      child: Center(child: Text(label, style: _t('textMuted', 9))),
    );
    return SizedBox(
      width: 48,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _el(
            'glow-ring',
            Center(
              child: Container(
                width: 26,
                height: 26,
                decoration: BoxDecoration(
                  shape: BoxShape.circle,
                  color: _c('surface'),
                  border: Border.all(color: _c('primaryGlow'), width: 2),
                ),
                alignment: Alignment.center,
                child: Text('m', style: _t('primaryGlow', 10)),
              ),
            ),
          ),
          const SizedBox(height: 6),
          _el(
            'rail-active',
            Container(
              color: _c('primary'),
              padding: const EdgeInsets.symmetric(vertical: 4),
              alignment: Alignment.center,
              child: Text('chat', style: _t('background', 9)),
            ),
          ),
          item('plans'),
          item('tasks'),
          item('agents'),
        ],
      ),
    );
  }

  Widget _sessions() {
    return SizedBox(
      width: 112,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(bottom: 4),
            child: Row(
              children: [
                Text('sessions', style: _t('textPrimary', 10)),
                const Spacer(),
                Text('37', style: _t('textMuted', 9)),
              ],
            ),
          ),
          _el(
            'accent-chip',
            Container(
              color: _c('accent'),
              padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 2),
              child: Text('+ new', style: _t('background', 9)),
            ),
          ),
          const SizedBox(height: 4),
          _el(
            'tab-active',
            Container(
              decoration: BoxDecoration(
                border: Border.all(color: _c('primary')),
              ),
              padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 2),
              child: Text('chats', style: _t('textMuted', 9)),
            ),
          ),
          const SizedBox(height: 4),
          for (final title in const [
            'palette editor sketch',
            'flaky gate triage',
            'nightly ingest failure',
            'voice call recap',
          ])
            Container(
              color: _c('surface'),
              margin: const EdgeInsets.only(bottom: 3),
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
              width: double.infinity,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(title, style: _t('textPrimary', 8)),
                  Text('meept', style: _t('textMuted', 7)),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _main() {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            _el(
              'bright-accent',
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(width: 2, height: 12, color: _c('primaryDark')),
                  const SizedBox(width: 4),
                  Text(
                    'sessions / palette editor',
                    style: _t('primaryBright', 10),
                  ),
                ],
              ),
            ),
            const Spacer(),
            _el(
              'secondary-badge',
              Container(
                color: _c('secondary'),
                padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 2),
                child: Text('daemon', style: _t('surface', 9)),
              ),
            ),
          ],
        ),
        const SizedBox(height: 4),
        _el(
          'divider',
          Container(
            color: _c('surface'),
            padding: const EdgeInsets.symmetric(vertical: 3),
            child: Container(height: 1, color: _c('border')),
          ),
        ),
        const SizedBox(height: 4),
        _el(
          'bubble',
          Container(
            color: _c('surface'),
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('meept - 2m ago', style: _t('textMuted', 8)),
                Text('palette sketch is ready.', style: _t('textPrimary', 9)),
              ],
            ),
          ),
        ),
        const SizedBox(height: 4),
        _el(
          'bubble-user',
          Align(
            alignment: Alignment.centerRight,
            child: Container(
              color: _c('surfaceAlt'),
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
              child: Text('save this variant?', style: _t('primary', 9)),
            ),
          ),
        ),
        const SizedBox(height: 4),
        _el(
          'terminal',
          Container(
            color: _c('background'),
            padding: const EdgeInsets.all(4),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'ok parse theme/tokens.json5',
                  style: _t('terminalGreen', 8),
                ),
                Text('warn contrast advisory', style: _t('terminalAmber', 8)),
              ],
            ),
          ),
        ),
        const SizedBox(height: 4),
        Wrap(
          spacing: 6,
          runSpacing: 3,
          children: [
            _el(
              'success-text',
              Container(
                color: _c('background'),
                padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
                child: Text('ready', style: _t('success', 8)),
              ),
            ),
            _el(
              'warning-text',
              Container(
                color: _c('background'),
                padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
                child: Text('context 84%', style: _t('warning', 8)),
              ),
            ),
            _el(
              'error-text',
              Container(
                color: _c('background'),
                padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
                child: Text('turn 7 failed', style: _t('error', 8)),
              ),
            ),
            _el(
              'info-text',
              Container(
                color: _c('background'),
                padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
                child: Text('live', style: _t('info', 8)),
              ),
            ),
          ],
        ),
        const SizedBox(height: 4),
        _el(
          'muted-text',
          Container(
            color: _c('surface'),
            padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
            child: Text('queued behind turn 7', style: _t('textMuted', 8)),
          ),
        ),
        const SizedBox(height: 4),
        Row(
          children: [
            Expanded(
              child: Container(
                color: _c('surfaceAlt'),
                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
                child: Text('message meept', style: _t('textMuted', 9)),
              ),
            ),
            const SizedBox(width: 4),
            _el(
              'primary-button',
              Container(
                color: _c('primary'),
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                child: Text('send', style: _t('background', 9)),
              ),
            ),
          ],
        ),
      ],
    );
  }
}
