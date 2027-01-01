// Live preview for the palette editor dialog (contract C3 + C8).
//
// A miniature of the 02 rail-split shell (rail, topbar, session column, main,
// drawer, footer) painted ONLY from the dialog's local colour map so editing
// never touches the active theme (palette_app.dart pops PopupRoutes and
// re-keys MaterialApp on a theme-name change). Every element carries a
// `palette-preview-<id>` key matching `kPreviewElementRoles`; tapping an
// element selects its first mapped role, and tapping the same element again
// while the selected role belongs to it advances to the next mapped role.
//
// Every element is a labelled Semantics button with keyboard activation
// (Enter/Space) so screen-reader and keyboard users can reach it (D-06/D-07).

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart' show KeyDownEvent, LogicalKeyboardKey;

import 'palette_editor_dialog.dart' show kPreviewElementRoles;

/// Miniature shell preview. [colors] maps every palette role to
/// the locally edited [Color]; [onSelect] receives a role mapped to the
/// tapped element; [selectedRole] highlights every element that owns it.
class PalettePreview extends StatefulWidget {
  const PalettePreview({
    super.key,
    required this.colors,
    required this.onSelect,
    this.selectedRole,
  });

  final Map<String, Color> colors;
  final ValueChanged<String> onSelect;
  final String? selectedRole;

  @override
  State<PalettePreview> createState() => _PalettePreviewState();
}

class _PalettePreviewState extends State<PalettePreview> {
  /// The element tapped most recently, used to distinguish a first tap
  /// (select its first role) from a repeat tap (advance to its next role).
  String? _lastTappedId;

  Color _c(String role) => widget.colors[role] ?? widget.colors.values.first;

  void _handleTap(String id) {
    final roles = kPreviewElementRoles[id]!;
    final selected = widget.selectedRole;
    if (_lastTappedId == id && selected != null && roles.contains(selected)) {
      final next = roles[(roles.indexOf(selected) + 1) % roles.length];
      widget.onSelect(next);
    } else {
      widget.onSelect(roles.first);
    }
    _lastTappedId = id;
  }

  Widget _el(String id, Widget child) {
    final roles = kPreviewElementRoles[id]!;
    final selected = widget.selectedRole;
    final highlighted = selected != null && roles.contains(selected);
    void activate() => _handleTap(id);
    return Semantics(
      button: true,
      selected: highlighted,
      label: roles.length == 1
          ? '$id preview'
          : '$id preview: ${roles.join(', ')}',
      child: Focus(
        onKeyEvent: (node, event) {
          if (event is KeyDownEvent &&
              (event.logicalKey == LogicalKeyboardKey.enter ||
                  event.logicalKey == LogicalKeyboardKey.numpadEnter ||
                  event.logicalKey == LogicalKeyboardKey.space)) {
            activate();
            return KeyEventResult.handled;
          }
          return KeyEventResult.ignored;
        },
        child: GestureDetector(
          key: ValueKey('palette-preview-$id'),
          behavior: HitTestBehavior.opaque,
          onTap: activate,
          child: Container(
            foregroundDecoration: highlighted
                ? BoxDecoration(
                    border: Border.all(color: _c('primaryBright'), width: 1.5),
                  )
                : null,
            child: child,
          ),
        ),
      ),
    );
  }

  TextStyle _t(String role, double size, {bool bold = false}) => TextStyle(
    fontSize: size,
    color: _c(role),
    height: 1.2,
    fontWeight: bold ? FontWeight.w700 : FontWeight.w400,
  );

  @override
  Widget build(BuildContext context) {
    return _el(
      'bg',
      Container(
        color: _c('background'),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _topbar(),
            Expanded(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _rail(),
                  _sessionColumn(),
                  Expanded(child: _main()),
                  _drawer(),
                ],
              ),
            ),
            _footer(),
          ],
        ),
      ),
    );
  }

  Widget _topbar() {
    return Container(
      height: 30,
      decoration: BoxDecoration(
        color: _c('surface'),
        border: Border(bottom: BorderSide(color: _c('border'))),
      ),
      child: Row(
        children: [
          _el(
            'brand',
            SizedBox(
              width: 44,
              child: Center(
                child: Text('m', style: _t('primary', 12, bold: true)),
              ),
            ),
          ),
          const SizedBox(width: 6),
          Flexible(
            child: _el(
              'topbar-crumb',
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text('sessions', style: _t('textMuted', 8)),
                  const SizedBox(width: 3),
                  Text('/', style: _t('border', 8)),
                  const SizedBox(width: 3),
                  Flexible(
                    child: Text(
                      'palette editor',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: _t('textPrimary', 8),
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: _el(
              'topbar-search',
              Container(
                height: 18,
                padding: const EdgeInsets.symmetric(horizontal: 5),
                decoration: BoxDecoration(
                  color: _c('surface'),
                  border: Border.all(color: _c('border')),
                  borderRadius: BorderRadius.circular(3),
                ),
                alignment: Alignment.centerLeft,
                child: Text('search', style: _t('textMuted', 7)),
              ),
            ),
          ),
          const SizedBox(width: 6),
          _el(
            'topbar-conn',
            Container(
              height: 18,
              padding: const EdgeInsets.symmetric(horizontal: 5),
              decoration: BoxDecoration(
                color: _c('surface'),
                border: Border.all(color: _c('border')),
                borderRadius: BorderRadius.circular(9),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(
                    width: 5,
                    height: 5,
                    decoration: BoxDecoration(
                      shape: BoxShape.circle,
                      color: _c('success'),
                    ),
                  ),
                  const SizedBox(width: 3),
                  Text('live', style: _t('textPrimary', 7)),
                ],
              ),
            ),
          ),
          const SizedBox(width: 4),
          _el(
            'secondary-badge',
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
              color: _c('secondary'),
              child: Text('daemon', style: _t('surface', 7)),
            ),
          ),
          const SizedBox(width: 6),
        ],
      ),
    );
  }

  Widget _rail() {
    return Container(
      width: 44,
      decoration: BoxDecoration(
        color: _c('surface'),
        border: Border(right: BorderSide(color: _c('border'))),
      ),
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _el(
            'rail-active',
            Container(
              margin: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
              padding: const EdgeInsets.symmetric(vertical: 5),
              decoration: BoxDecoration(
                color: _c('primary'),
                borderRadius: BorderRadius.circular(3),
              ),
              alignment: Alignment.center,
              child: Text('chat', style: _t('background', 7)),
            ),
          ),
          _el(
            'rail-item',
            Container(
              margin: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
              padding: const EdgeInsets.symmetric(vertical: 5),
              color: _c('background'),
              alignment: Alignment.center,
              child: Text('plans', style: _t('textMuted', 7)),
            ),
          ),
          const SizedBox(height: 4),
          _el(
            'rail-rule',
            Container(
              height: 3,
              margin: const EdgeInsets.symmetric(horizontal: 4),
              color: _c('background'),
              child: Center(child: Container(height: 1, color: _c('border'))),
            ),
          ),
        ],
      ),
    );
  }

  Widget _sessionColumn() {
    return Container(
      width: 106,
      decoration: BoxDecoration(
        color: _c('background'),
        border: Border(right: BorderSide(color: _c('border'))),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _el(
            'session-header',
            Container(
              color: _c('surface'),
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      'sessions',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: _t('textMuted', 7),
                    ),
                  ),
                  Text('37', style: _t('textMuted', 7)),
                ],
              ),
            ),
          ),
          _el(
            'session-row',
            Container(
              color: _c('surface'),
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'flaky gate triage',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: _t('textPrimary', 7),
                  ),
                  Text('meept', style: _t('textMuted', 6)),
                ],
              ),
            ),
          ),
          _el(
            'session-row-selected',
            Container(
              decoration: BoxDecoration(
                color: _c('surfaceAlt'),
                border: Border(
                  left: BorderSide(color: _c('primary'), width: 2),
                ),
              ),
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'palette editor sketch',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: _t('textPrimary', 7),
                  ),
                  Text('meept', style: _t('textMuted', 6)),
                ],
              ),
            ),
          ),
          const SizedBox(height: 4),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 6),
            child: Row(
              children: [
                _el(
                  'session-dot-run',
                  Container(
                    width: 10,
                    height: 10,
                    decoration: BoxDecoration(
                      shape: BoxShape.circle,
                      color: _c('warning'),
                    ),
                  ),
                ),
                const SizedBox(width: 6),
                _el(
                  'session-dot-err',
                  Container(
                    width: 10,
                    height: 10,
                    decoration: BoxDecoration(
                      shape: BoxShape.circle,
                      color: _c('error'),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _main() {
    return Container(
      color: _c('background'),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _el(
            'mainhead',
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
              decoration: BoxDecoration(
                color: _c('surface'),
                border: Border(bottom: BorderSide(color: _c('border'))),
              ),
              child: Text(
                'palette editor',
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: _t('textPrimary', 9),
              ),
            ),
          ),
          Expanded(
            child: Padding(
              padding: const EdgeInsets.all(8),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'meept - 2m ago',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: _t('textMuted', 7),
                  ),
                  const SizedBox(height: 4),
                  Text(
                    'palette sketch is ready.',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: _t('textPrimary', 8),
                  ),
                ],
              ),
            ),
          ),
          _el(
            'composer',
            Container(
              margin: const EdgeInsets.all(6),
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
              decoration: BoxDecoration(
                color: _c('surface'),
                border: Border.all(color: _c('border')),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Row(
                children: [
                  _el(
                    'composer-accent',
                    Container(
                      width: 3,
                      height: 14,
                      decoration: BoxDecoration(
                        color: _c('accent'),
                        border: Border.all(color: _c('primaryGlow')),
                      ),
                    ),
                  ),
                  const SizedBox(width: 5),
                  Expanded(
                    child: Text(
                      'message meept',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: _t('textMuted', 7),
                    ),
                  ),
                  const SizedBox(width: 4),
                  _el(
                    'send-bright',
                    Container(
                      width: 20,
                      height: 20,
                      decoration: BoxDecoration(
                        color: _c('primaryBright'),
                        border: Border.all(color: _c('primaryDark')),
                        borderRadius: BorderRadius.circular(3),
                      ),
                      alignment: Alignment.center,
                      child: Text('send', style: _t('background', 6)),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _drawer() {
    return Container(
      width: 108,
      decoration: BoxDecoration(
        color: _c('surface'),
        border: Border(left: BorderSide(color: _c('border'))),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: _c('border'))),
            ),
            child: Row(
              children: [
                _el(
                  'drawer-tab-active',
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 5,
                      vertical: 3,
                    ),
                    decoration: BoxDecoration(
                      color: _c('primaryDark'),
                      borderRadius: BorderRadius.circular(3),
                    ),
                    child: Text('changes', style: _t('primary', 7)),
                  ),
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.all(6),
            child: _el(
              'change-card',
              Container(
                padding: const EdgeInsets.all(5),
                decoration: BoxDecoration(
                  color: _c('surfaceAlt'),
                  border: Border.all(color: _c('warning')),
                  borderRadius: BorderRadius.circular(3),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'palette.json5',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: _t('textPrimary', 7),
                    ),
                    Text('3 changes', style: _t('warning', 6)),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _footer() {
    return Container(
      height: 26,
      padding: const EdgeInsets.symmetric(horizontal: 6),
      decoration: BoxDecoration(
        color: _c('surface'),
        border: Border(top: BorderSide(color: _c('border'))),
      ),
      child: Row(
        children: [
          _el(
            'status-chip-info',
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
              color: _c('background'),
              child: Text('live', style: _t('info', 7)),
            ),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: _el(
              'status-terminal',
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
                color: _c('background'),
                child: Row(
                  children: [
                    Flexible(
                      child: Text(
                        'ok parse theme',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: _t('terminalGreen', 7),
                      ),
                    ),
                    const SizedBox(width: 4),
                    Flexible(
                      child: Text(
                        'warn contrast',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: _t('terminalAmber', 7),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}
