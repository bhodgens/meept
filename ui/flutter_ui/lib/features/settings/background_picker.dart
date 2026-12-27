import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';

import '../../core/platform/platform_helpers.dart';
import '../../providers/background_prefs_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';

/// Folder under `~/.meept` that holds copied custom background pictures.
const String kBackgroundsDirName = 'backgrounds';

/// Validates [path] for a custom background and copies it into
/// `~/.meept/backgrounds/<safe-name>.<ext>`. Returns the stored file name, or
/// null when the path is rejected (empty, traversal, unsupported extension,
/// missing file) or when running on web.
Future<String?> storeBackgroundImagePath(String path) async {
  if (kIsWeb) return null;
  final trimmed = path.trim();
  if (trimmed.isEmpty) return null;
  if (trimmed.contains('..')) return null;
  if (!isSupportedBackgroundFile(trimmed)) return null;
  return copyBackgroundFileNative(trimmed, kBackgroundsDirName);
}

/// Opens the background image picker dialog.
///
/// The dialog has a path field plus cancel and confirm actions. Confirming a
/// valid png/jpg/webp path copies the file into `~/.meept/backgrounds` and
/// returns the stored file name. Invalid paths stay in the dialog with a
/// visible error; cancel (or web, which has no local filesystem) returns null.
Future<String?> pickBackgroundImage(
  BuildContext context, {
  String current = '',
}) async {
  if (kIsWeb) return null;
  return showDialog<String>(
    context: context,
    builder: (dialogContext) => _BackgroundPickerDialog(current: current),
  );
}

class _BackgroundPickerDialog extends StatefulWidget {
  const _BackgroundPickerDialog({required this.current});

  final String current;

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
    final stored = await storeBackgroundImagePath(path);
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
    final palette = CyberpunkColors.active;
    return AlertDialog(
      backgroundColor: palette.surface,
      title: Text(
        'choose background image',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.textPrimary,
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
                  'into the meept backgrounds folder',
              child: TextField(
                controller: _controller,
                enabled: !_busy,
                autofocus: true,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                ),
                decoration: InputDecoration(
                  hintText: 'path to a png, jpg or webp picture',
                  errorText: _error,
                  filled: true,
                  fillColor: palette.background,
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(6),
                    borderSide: BorderSide(color: palette.border),
                  ),
                ),
                onSubmitted: (_) => _confirm(),
              ),
            ),
            const SizedBox(height: 8),
            Text(
              'the picture is copied into ~/.meept/$kBackgroundsDirName',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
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
                color: palette.textMuted,
              ),
            ),
          ),
        ),
        Tooltip(
          message:
              'copy the picture into the meept backgrounds folder and use it',
          child: FilledButton(
            onPressed: _busy ? null : _confirm,
            style: FilledButton.styleFrom(
              backgroundColor: palette.primary,
              foregroundColor: palette.background,
            ),
            child: Text(
              'use image',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.background,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
        ),
      ],
    );
  }
}
