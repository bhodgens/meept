// Modal palette editor dialog (contracts C2 + C3, plan 20261230-palette-editor).
//
// Edits the 19 frozen palette roles with a hex field, a swatch colour picker
// and a clickable miniature shell preview painted from LOCAL edits only:
// the active theme is never touched while the dialog is open (palette_app.dart
// pops PopupRoutes and re-keys MaterialApp on a theme-name change). Save writes
// the variant through [saveUserThemeVariant] (C1) and pops the saved name.
// No export textarea, no download button, no how-to panel.

import 'package:flutter/foundation.dart' show debugPrint, kIsWeb;
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/contrast.dart';
import '../../theme/theme_default.dart';
import '../../theme/tokens_data.dart';
import '../../theme/user_tokens.dart';
import 'palette_picker.dart';
import 'palette_preview.dart';

/// Preview element -> palette roles map (contracts C3 + C8). Element ids are
/// the 02 rail-split shell regions; every one of the 19 frozen roles appears
/// at least once. Tapping an element selects its FIRST role (highlights the
/// row and scrolls it into view); tapping it again while a role from its list
/// is selected advances to the next role.
const Map<String, List<String>> kPreviewElementRoles = {
  'bg': ['background', 'backgroundTint'],
  'brand': ['primary'],
  'topbar-crumb': ['textMuted', 'textPrimary'],
  'topbar-search': ['border', 'surface'],
  'topbar-conn': ['success', 'surface'],
  'rail-active': ['primary', 'surface'],
  'rail-item': ['textMuted', 'background'],
  'rail-rule': ['border', 'background'],
  'session-header': ['textMuted', 'surface'],
  'session-row': ['textPrimary', 'surface'],
  'session-row-selected': ['surfaceAlt', 'primary'],
  'session-dot-run': ['warning'],
  'session-dot-err': ['error'],
  'mainhead': ['surface', 'border'],
  'composer': ['surface', 'textMuted'],
  'composer-accent': ['accent', 'primaryGlow'],
  'send-bright': ['primaryBright', 'primaryDark'],
  'secondary-badge': ['secondary', 'surface'],
  'drawer-tab-active': ['primary', 'primaryDark'],
  'change-card': ['surfaceAlt', 'warning'],
  'status-chip-info': ['info', 'background'],
  'status-terminal': ['terminalGreen', 'terminalAmber'],
};

/// C1 variant-name rule (same regex as `saveUserThemeVariant`).
final RegExp _variantNameRe = RegExp(r'^[a-z0-9][a-z0-9-]{0,31}$');

/// `#RRGGBB` — the only hex form the palette roles accept.
final RegExp _hexRe = RegExp(r'^#[0-9a-fA-F]{6}$');

/// Opens the modal palette editor seeded from [baseVariantName].
///
/// Returns the saved variant name on save, null on cancel or Esc close.
///
/// [useDaemonThemes] selects the save path: true saves through the daemon
/// (`POST /api/v1/themes`) and refreshes the registry from
/// `GET /api/v1/themes`, false writes `~/.meept/theme.json5`. Defaults to
/// [kIsWeb]; tests can pass it explicitly to exercise either path.
Future<String?> showPaletteEditorDialog(
  BuildContext context, {
  required String baseVariantName,
  bool? useDaemonThemes,
}) {
  return showDialog<String>(
    context: context,
    barrierDismissible: false,
    builder: (_) => _PaletteEditorDialog(
      baseVariantName: baseVariantName,
      useDaemonThemes: useDaemonThemes ?? kIsWeb,
    ),
  );
}

class _PaletteEditorDialog extends ConsumerStatefulWidget {
  const _PaletteEditorDialog({
    required this.baseVariantName,
    required this.useDaemonThemes,
  });

  final String baseVariantName;
  final bool useDaemonThemes;

  @override
  ConsumerState<_PaletteEditorDialog> createState() =>
      _PaletteEditorDialogState();
}

class _PaletteEditorDialogState extends ConsumerState<_PaletteEditorDialog> {
  late final TextEditingController _nameController;
  final Map<String, TextEditingController> _hexControllers = {};
  final Map<String, GlobalKey> _rowKeys = {};
  final ScrollController _scrollController = ScrollController();

  late Map<String, String> _base;
  late Map<String, String> _values;
  late String _initialName;

  String? _selectedRole;
  String? _error;
  bool _saving = false;

  /// D-10: never prefill a built-in variant name — saving over one writes a
  /// user-file variant that shadows the built-in forever (C6 user-wins). A
  /// built-in base gets a fresh `<name>-custom` suggestion (deduped against
  /// the registry); an existing user variant keeps its name so editing it
  /// updates the same entry.
  static String _suggestName(String base) {
    final trimmed = base.trim();
    final baseName = _variantNameRe.hasMatch(trimmed)
        ? trimmed
        : kDefaultPaletteName;
    if (!kTokensData.containsKey(baseName)) return baseName;
    String fit(String value) =>
        value.length <= 32 ? value : value.substring(0, 32);
    var candidate = fit('$baseName-custom');
    var n = 2;
    while (mergedTokensData.containsKey(candidate)) {
      final suffix = '-$n';
      final stem = baseName.length + suffix.length > 32
          ? baseName.substring(0, 32 - suffix.length)
          : baseName;
      candidate = '$stem$suffix';
      n++;
    }
    return candidate;
  }

  @override
  void initState() {
    super.initState();
    final resolved = mergedTokensData.containsKey(widget.baseVariantName)
        ? widget.baseVariantName
        : kDefaultPaletteName;
    _base = Map<String, String>.of(mergedTokensData[resolved]!);
    _values = Map<String, String>.of(_base);
    _nameController = TextEditingController(
      text: _suggestName(widget.baseVariantName),
    );
    _initialName = _nameController.text;
    for (final role in kPaletteRoles) {
      _hexControllers[role] = TextEditingController(text: _values[role]!);
      _rowKeys[role] = GlobalKey();
    }
    _selectedRole = kPaletteRoles.first;
  }

  @override
  void dispose() {
    _nameController.dispose();
    for (final controller in _hexControllers.values) {
      controller.dispose();
    }
    _scrollController.dispose();
    super.dispose();
  }

  bool get _nameValid => _variantNameRe.hasMatch(_nameController.text.trim());

  bool get _allHexValid =>
      kPaletteRoles.every((role) => _hexRe.hasMatch(_values[role] ?? ''));

  bool get _canSave => _nameValid && _allHexValid && !_saving;

  bool get _nameDirty => _nameController.text.trim() != _initialName;

  int get _dirtyCount {
    var count = _nameDirty ? 1 : 0;
    for (final role in kPaletteRoles) {
      final value = _values[role] ?? '';
      if (value.toUpperCase() != (_base[role] ?? '').toUpperCase()) count++;
    }
    return count;
  }

  Map<String, Color> get _previewColors => {
    for (final role in kPaletteRoles)
      role:
          parseHexColor(_values[role] ?? '') ??
          CyberpunkColors.active.background,
  };

  void _selectRole(String role, {bool scroll = true}) {
    setState(() => _selectedRole = role);
    if (!scroll) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final ctx = _rowKeys[role]?.currentContext;
      if (ctx == null) return;
      Scrollable.ensureVisible(
        ctx,
        alignment: 0.4,
        duration: const Duration(milliseconds: 150),
      );
    });
  }

  void _onHexChanged(String role, String text) {
    setState(() => _values[role] = text.trim());
  }

  Future<void> _openPicker(String role) async {
    final current = _values[role] ?? '';
    // D-11: no literal hex fallback outside lib/theme — seed from the base
    // variant's role value (or the active palette background).
    final fallback =
        parseHexColor(_base[role] ?? '') ?? CyberpunkColors.active.background;
    final picked = await showPaletteColorPicker(
      context,
      role: role,
      initialHex: _hexRe.hasMatch(current) ? current : formatHexColor(fallback),
    );
    if (!mounted || picked == null) return;
    setState(() {
      _values[role] = picked;
      _hexControllers[role]!.text = picked;
      _selectedRole = role;
    });
  }

  Future<void> _save() async {
    final name = _nameController.text.trim();
    final roles = {for (final role in kPaletteRoles) role: _values[role]!};
    setState(() {
      _saving = true;
      _error = null;
    });
    if (widget.useDaemonThemes) {
      try {
        final client = ref.read(sdkClientProvider);
        await client.saveUserTheme(name: name, roles: roles);
        try {
          final themes = await client.listUserThemes();
          mergeUserVariants(themes);
        } catch (e) {
          // The save already succeeded; refresh the registry from the local
          // values so the saved variant resolves even if the list call fails.
          debugPrint('[theme] refresh after daemon save failed: $e');
          mergeUserVariants({name: roles});
        }
      } catch (e) {
        if (!mounted) return;
        setState(() {
          _saving = false;
          _error = e is SdkApiException ? e.message : 'could not save theme';
        });
        return;
      }
      if (!mounted) return;
      Navigator.of(context).pop(name);
      return;
    }
    final status = await saveUserThemeVariant(name: name, roles: roles);
    if (!mounted) return;
    if (status == PaletteSaveStatus.saved) {
      Navigator.of(context).pop(name);
      return;
    }
    setState(() {
      _saving = false;
      _error = switch (status) {
        PaletteSaveStatus.saved => null,
        PaletteSaveStatus.unsupportedWeb =>
          'saving is not available in this build',
        PaletteSaveStatus.invalidName =>
          'name must be lowercase a-z, 0-9 and hyphens, up to 32 chars',
        PaletteSaveStatus.invalidRoles =>
          'every role needs a #rrggbb hex value',
        PaletteSaveStatus.ioError => 'could not write the theme file',
        PaletteSaveStatus.existingUnparseable =>
          'the existing ~/.meept/theme.json5 is not valid JSON5; fix or '
              'remove it before saving',
      };
    });
  }

  double? _worstRatio(String value) {
    if (!_hexRe.hasMatch(value)) return null;
    double? worst;
    for (final bed in kContrastBeds) {
      final bedHex = _values[bed];
      if (bedHex == null || !_hexRe.hasMatch(bedHex)) continue;
      final ratio = contrastRatio(value, bedHex);
      if (worst == null || ratio < worst) worst = ratio;
    }
    return worst;
  }

  @override
  Widget build(BuildContext context) {
    final p = CyberpunkColors.active;
    return Shortcuts(
      shortcuts: const <ShortcutActivator, Intent>{
        SingleActivator(LogicalKeyboardKey.escape): DismissIntent(),
      },
      child: Actions(
        actions: <Type, Action<Intent>>{
          DismissIntent: CallbackAction<DismissIntent>(
            onInvoke: (_) {
              if (!_saving) Navigator.of(context).pop();
              return null;
            },
          ),
        },
        child: Focus(
          autofocus: true,
          child: Dialog(
            key: const ValueKey('palette-editor-dialog'),
            insetPadding: const EdgeInsets.all(24),
            backgroundColor: p.surface,
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(8),
              side: BorderSide(color: p.border),
            ),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 1100, maxHeight: 720),
              child: SizedBox(
                width: 1100,
                height: 720,
                child: Padding(
                  padding: const EdgeInsets.all(16),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      _header(p),
                      const SizedBox(height: 8),
                      Expanded(
                        child: Row(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Expanded(flex: 5, child: _rolesPane(p)),
                            const SizedBox(width: 12),
                            Expanded(flex: 6, child: _previewPane(p)),
                          ],
                        ),
                      ),
                      const SizedBox(height: 8),
                      _footer(p),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  Widget _header(AppPalette p) {
    return Row(
      children: [
        Text(
          'palette editor',
          style: TextStyle(
            fontSize: 15,
            fontWeight: FontWeight.w600,
            color: p.primary,
          ),
        ),
        const SizedBox(width: 16),
        Text(
          'variant name',
          style: TextStyle(fontSize: 11, color: p.textMuted),
        ),
        const SizedBox(width: 6),
        SizedBox(
          width: 240,
          child: TextField(
            key: const ValueKey('palette-editor-name'),
            controller: _nameController,
            style: TextStyle(fontSize: 12, color: p.textPrimary),
            decoration: InputDecoration(
              isDense: true,
              contentPadding: const EdgeInsets.symmetric(
                horizontal: 8,
                vertical: 8,
              ),
              border: const OutlineInputBorder(),
              hintText: 'lowercase a-z, 0-9 and hyphens',
              hintStyle: TextStyle(fontSize: 11, color: p.textMuted),
            ),
            onChanged: (_) => setState(() {}),
          ),
        ),
        const Spacer(),
        Text(
          '$_dirtyCount of ${kPaletteRoles.length + 1} changes',
          style: TextStyle(fontSize: 11, color: p.textMuted),
        ),
      ],
    );
  }

  Widget _rolesPane(AppPalette p) {
    return Container(
      decoration: BoxDecoration(
        color: p.background,
        border: Border.all(color: p.border),
        borderRadius: BorderRadius.circular(4),
      ),
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.only(bottom: 4),
            child: Row(
              children: [
                Text(
                  'roles',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: p.textPrimary,
                  ),
                ),
                const Spacer(),
                Text(
                  'text contrast on bg / sf / alt',
                  style: TextStyle(fontSize: 10, color: p.textMuted),
                ),
              ],
            ),
          ),
          Expanded(
            child: Scrollbar(
              controller: _scrollController,
              child: SingleChildScrollView(
                controller: _scrollController,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    for (final role in kPaletteRoles) _rowFor(role, p),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _rowFor(String role, AppPalette p) {
    final value = _values[role] ?? '';
    final valid = _hexRe.hasMatch(value);
    final color = parseHexColor(value) ?? CyberpunkColors.active.background;
    final dirty =
        valid && value.toUpperCase() != (_base[role] ?? '').toUpperCase();
    final selected = _selectedRole == role;

    final row = Container(
      key: ValueKey('palette-role-$role'),
      child: InkWell(
        onTap: () => _selectRole(role),
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 4, horizontal: 2),
          child: Row(
            children: [
              _roleSwatch(role, color, p),
              const SizedBox(width: 6),
              SizedBox(
                width: 102,
                child: Text(
                  role,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 11,
                    fontFamily: 'monospace',
                    color: selected ? p.primary : p.textPrimary,
                    fontWeight: dirty ? FontWeight.w700 : FontWeight.w400,
                  ),
                ),
              ),
              SizedBox(
                width: 92,
                child: TextField(
                  key: ValueKey('palette-role-hex-$role'),
                  controller: _hexControllers[role],
                  style: TextStyle(
                    fontSize: 11,
                    fontFamily: 'monospace',
                    color: p.textPrimary,
                  ),
                  decoration: InputDecoration(
                    isDense: true,
                    contentPadding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 6,
                    ),
                    border: const OutlineInputBorder(),
                    enabledBorder: OutlineInputBorder(
                      borderSide: BorderSide(color: valid ? p.border : p.error),
                    ),
                    focusedBorder: OutlineInputBorder(
                      borderSide: BorderSide(
                        color: valid ? p.primary : p.error,
                      ),
                    ),
                  ),
                  onChanged: (text) => _onHexChanged(role, text),
                ),
              ),
              const SizedBox(width: 6),
              _contrastBadge(role, _worstRatio(value), p),
            ],
          ),
        ),
      ),
    );

    final keyed = KeyedSubtree(key: _rowKeys[role], child: row);
    if (!selected) return keyed;
    return Container(
      key: const ValueKey('palette-role-selected'),
      decoration: BoxDecoration(
        color: p.surfaceAlt,
        border: Border(left: BorderSide(color: p.primary, width: 2)),
      ),
      child: keyed,
    );
  }

  /// D-07: 44x44 focusable, labelled tap target around the 24x24 colour
  /// swatch (project convention: Semantics label + keyboard activation on
  /// every control, >=44 tap targets).
  Widget _roleSwatch(String role, Color color, AppPalette p) {
    return Semantics(
      button: true,
      label: '$role swatch',
      child: Focus(
        onKeyEvent: (node, event) {
          if (event is KeyDownEvent &&
              (event.logicalKey == LogicalKeyboardKey.enter ||
                  event.logicalKey == LogicalKeyboardKey.numpadEnter ||
                  event.logicalKey == LogicalKeyboardKey.space)) {
            _openPicker(role);
            return KeyEventResult.handled;
          }
          return KeyEventResult.ignored;
        },
        child: GestureDetector(
          key: ValueKey('palette-role-swatch-$role'),
          behavior: HitTestBehavior.opaque,
          onTap: () => _openPicker(role),
          child: SizedBox(
            width: 44,
            height: 44,
            child: Center(
              child: Container(
                width: 24,
                height: 24,
                decoration: BoxDecoration(
                  color: color,
                  border: Border.all(color: p.border),
                  borderRadius: BorderRadius.circular(3),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  /// D-08: per-role floors — text roles use [kTextRoleFloors] (4.5:1 body,
  /// 4.0:1 error floor, 3.0:1 UI-only marks) and non-text roles show `-`
  /// instead of a meaningless ratio against the beds they render as.
  Widget _contrastBadge(String role, double? ratio, AppPalette p) {
    final floor = kTextRoleFloors[role];
    if (floor == null || ratio == null) {
      return SizedBox(
        width: 44,
        child: Text(
          '-',
          key: ValueKey('palette-role-contrast-$role'),
          textAlign: TextAlign.right,
          style: TextStyle(fontSize: 10, color: p.textMuted),
        ),
      );
    }
    final Color color;
    if (ratio >= floor) {
      color = p.success;
    } else if (ratio >= kAaUiFloor) {
      color = p.warning;
    } else {
      color = p.error;
    }
    return SizedBox(
      width: 44,
      child: Text(
        '${ratio.toStringAsFixed(1)}:1',
        key: ValueKey('palette-role-contrast-$role'),
        textAlign: TextAlign.right,
        style: TextStyle(fontSize: 9, fontFamily: 'monospace', color: color),
      ),
    );
  }

  Widget _previewPane(AppPalette p) {
    return Container(
      decoration: BoxDecoration(
        color: p.background,
        border: Border.all(color: p.border),
        borderRadius: BorderRadius.circular(4),
      ),
      padding: const EdgeInsets.all(6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.only(bottom: 4),
            child: Row(
              children: [
                Text(
                  'live preview',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: p.textPrimary,
                  ),
                ),
                const Spacer(),
                Text(
                  'tap an element to select its role',
                  style: TextStyle(fontSize: 10, color: p.textMuted),
                ),
              ],
            ),
          ),
          Expanded(
            child: PalettePreview(
              colors: _previewColors,
              selectedRole: _selectedRole,
              onSelect: _selectRole,
            ),
          ),
        ],
      ),
    );
  }

  Widget _footer(AppPalette p) {
    final name = _nameController.text.trim();
    final hint =
        _error ??
        (!_nameValid
            ? 'name must be lowercase a-z, 0-9 and hyphens'
            : (kTokensData.containsKey(name)
                  ? 'this name shadows the built-in palette for your user'
                  : ''));
    return Row(
      children: [
        Expanded(
          child: Text(
            hint,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 11, color: p.error),
          ),
        ),
        TextButton(
          key: const ValueKey('palette-editor-cancel'),
          onPressed: _saving ? null : () => Navigator.of(context).pop(),
          style: TextButton.styleFrom(foregroundColor: p.textPrimary),
          child: const Text('cancel'),
        ),
        const SizedBox(width: 8),
        FilledButton(
          key: const ValueKey('palette-editor-save'),
          onPressed: _canSave ? _save : null,
          style: FilledButton.styleFrom(
            backgroundColor: p.primary,
            foregroundColor: p.background,
            disabledBackgroundColor: p.surfaceAlt,
            disabledForegroundColor: p.textMuted,
          ),
          child: Text(_saving ? 'saving...' : 'save'),
        ),
      ],
    );
  }
}
