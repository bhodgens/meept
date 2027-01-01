/// Shared fork-session dialog.
///
/// Returns the trimmed fork name, or null when the user cancels. An empty
/// submit keeps the dialog open with an inline error, mirroring the rename
/// dialog (M12) so the two name prompts behave identically.
library;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../theme/palette_provider.dart';

/// Show the fork-session dialog, prefilled with [defaultName]
/// (`fork of <session title>`). Resolves to the trimmed name, or null on
/// cancel / dismiss.
Future<String?> showForkSessionDialog(
  BuildContext context, {
  required String defaultName,
}) {
  return showDialog<String>(
    context: context,
    builder: (_) => ForkSessionDialog(defaultName: defaultName),
  );
}

/// Fork dialog: owns its TextEditingController so the controller's lifetime
/// matches the dialog widget's (same reason as [RenameSessionDialog]).
class ForkSessionDialog extends ConsumerStatefulWidget {
  final String defaultName;

  const ForkSessionDialog({super.key, required this.defaultName});

  @override
  ConsumerState<ForkSessionDialog> createState() => _ForkSessionDialogState();
}

class _ForkSessionDialogState extends ConsumerState<ForkSessionDialog> {
  late final TextEditingController _controller;

  /// Inline error shown when the user submits an empty name.
  String? _errorText;

  @override
  void initState() {
    super.initState();
    _controller = TextEditingController(text: widget.defaultName);
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  /// Submit the trimmed name. An empty value keeps the dialog open and
  /// surfaces the inline error instead of closing silently.
  void _submit() {
    final value = _controller.text.trim();
    if (value.isEmpty) {
      setState(() => _errorText = 'name cannot be empty');
      return;
    }
    Navigator.pop(context, value);
  }

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    return AlertDialog(
      backgroundColor: palette.surfaceAlt,
      title: Text('fork session', style: TextStyle(color: palette.primary)),
      content: TextField(
        controller: _controller,
        autofocus: true,
        style: TextStyle(color: palette.textPrimary),
        decoration: InputDecoration(
          isDense: true,
          border: const OutlineInputBorder(),
          errorText: _errorText,
          errorStyle: TextStyle(color: palette.error),
        ),
        onChanged: (_) {
          // Clear the error as soon as the user types again.
          if (_errorText != null) setState(() => _errorText = null);
        },
        onSubmitted: (_) => _submit(),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: Text('cancel', style: TextStyle(color: palette.textMuted)),
        ),
        FilledButton(onPressed: _submit, child: const Text('fork')),
      ],
    );
  }
}
