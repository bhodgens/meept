import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:material_ui/material_ui.dart';

import '../../core/platform/platform_helpers.dart';
import '../../providers/background_prefs_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';

export '../../providers/background_prefs_provider.dart'
    show kBackgroundsDirName;

/// Validates [path] for a custom background and copies it into
/// `~/.meept/backgrounds/<palette>/<safe-name>.<ext>` for the active palette
/// (or [palette] when given). Returns the stored file name, or null when the
/// path is rejected (empty, traversal, unsupported extension, missing file,
/// unsafe palette name) or when running on web.
Future<String?> storeBackgroundImagePath(String path, {String? palette}) async {
  if (kIsWeb) return null;
  final trimmed = path.trim();
  if (trimmed.isEmpty) return null;
  if (trimmed.contains('..')) return null;
  if (!isSupportedBackgroundFile(trimmed)) return null;
  final paletteName = palette ?? CyberpunkColors.active.name;
  if (!isSafeBackgroundPaletteName(paletteName)) return null;
  return copyBackgroundFileNative(
    trimmed,
    kBackgroundsDirName,
    palette: paletteName,
  );
}

/// Lists the user background file names stored for [palette] (active palette
/// when omitted). Files live under `~/.meept/backgrounds/<palette>/`; the
/// `meept` palette also lists legacy flat files directly under
/// `~/.meept/backgrounds/` (deduped by name, subdirectories excluded). Web
/// has no local filesystem so it returns an empty list.
List<String> listUserBackgroundFiles({String? palette}) {
  if (kIsWeb) return const <String>[];
  final paletteName = palette ?? CyberpunkColors.active.name;
  if (!isSafeBackgroundPaletteName(paletteName)) return const <String>[];
  return listBackgroundFilesNative(kBackgroundsDirName, palette: paletteName);
}

/// Opens the background image picker dialog.
///
/// The dialog has a path field plus cancel and confirm actions. Confirming a
/// valid png/jpg/webp path copies the file into the active palette's
/// backgrounds folder and returns the stored file name. Invalid paths stay in
/// the dialog with a visible error; cancel (or web, which has no local
/// filesystem) returns null.
Future<String?> pickBackgroundImage(
  BuildContext context, {
  String current = '',
  String? palette,
}) async {
  if (kIsWeb) return null;
  return showDialog<String>(
    context: context,
    builder: (dialogContext) => _BackgroundPickerDialog(
      current: current,
      palette: palette ?? CyberpunkColors.active.name,
    ),
  );
}

class _BackgroundPickerDialog extends StatefulWidget {
  const _BackgroundPickerDialog({required this.current, required this.palette});

  final String current;
  final String palette;

  @override
  State<_BackgroundPickerDialog> createState() =>
      _BackgroundPickerDialogState();
}

class _BackgroundPickerDialogState extends State<_BackgroundPickerDialog> {
  late final TextEditingController _controller;
  String? _error;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _controller = TextEditingController(text: widget.current);
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  Future<void> _confirm() async {
    final path = _controller.text.trim();
    if (path.isEmpty) {
      setState(
        () => _error = 'enter the full path to a png, jpg or webp picture',
      );
      return;
    }
    if (path.contains('..')) {
      setState(() => _error = 'the path cannot contain .. segments');
      return;
    }
    if (!isSupportedBackgroundFile(path)) {
      setState(
        () => _error = 'only png, jpg, jpeg and webp pictures are supported',
      );
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    final stored = await storeBackgroundImagePath(
      path,
      palette: widget.palette,
    );
    if (!mounted) return;
    if (stored == null || stored.isEmpty) {
      setState(() {
        _busy = false;
        _error = 'could not read that picture. check the path and try again';
      });
      return;
    }
    Navigator.of(context).pop(stored);
  }

  @override
  Widget build(BuildContext context) {
    final activePalette = CyberpunkColors.active;
    final palette = widget.palette;
    return AlertDialog(
      backgroundColor: activePalette.surface,
      title: Text(
        'choose background image',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: activePalette.textPrimary,
        ),
      ),
      content: SizedBox(
        width: 420,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Tooltip(
              message:
                  'full path to a png, jpg or webp picture. it is copied '
                  'into the $palette backgrounds folder',
              child: TextField(
                controller: _controller,
                enabled: !_busy,
                autofocus: true,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: activePalette.textPrimary,
                ),
                decoration: InputDecoration(
                  hintText: 'path to a png, jpg or webp picture',
                  errorText: _error,
                  filled: true,
                  fillColor: activePalette.background,
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(6),
                    borderSide: BorderSide(color: activePalette.border),
                  ),
                ),
                onSubmitted: (_) => _confirm(),
              ),
            ),
            const SizedBox(height: 8),
            Text(
              'the picture is copied into '
              '~/.meept/$kBackgroundsDirName/$palette',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: activePalette.textMuted,
                fontSize: 10.5,
              ),
            ),
          ],
        ),
      ),
      actions: [
        Tooltip(
          message: 'close the picker without changing the background picture',
          child: TextButton(
            onPressed: _busy ? null : () => Navigator.of(context).pop(),
            child: Text(
              'cancel',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: activePalette.textMuted,
              ),
            ),
          ),
        ),
        Tooltip(
          message:
              'copy the picture into the $palette backgrounds folder and use '
              'it',
          child: FilledButton(
            onPressed: _busy ? null : _confirm,
            style: FilledButton.styleFrom(
              backgroundColor: activePalette.primary,
              foregroundColor: activePalette.background,
            ),
            child: Text(
              'use image',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: activePalette.background,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
        ),
      ],
    );
  }
}
