// Edit the active session's description.
//
// Lifted from `features/home/home_screen.dart` (leaf 01-02 of the
// 20261219-gui-rail-shell tree) because the command-palette `edit description`
// pick moved from the legacy top-tab shell into [GuiShell]: the dialog has to
// travel with the handler or the palette loses a user-facing action. The
// legacy screen keeps its own private copy until leaf 01-04 deletes it.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show Session;
import '../../../providers/providers.dart';
import '../../../providers/session_detail.dart';
import '../../../providers/status_message_provider.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// Open the description editor for [session] and PATCH it on save.
///
/// Returns a future that completes when the dialog is dismissed, so callers
/// can await the whole interaction (palette dispatch is fire-and-forget).
Future<void> showEditSessionDescription(
  BuildContext context,
  WidgetRef ref,
  Session session,
) async {
  final description = await showDialog<String>(
    context: context,
    builder: (_) => _EditDescriptionDialog(session: session),
  );
  if (description == null) return;
  try {
    await ref
        .read(sdkClientProvider)
        .updateSessionDescription(session.id, description);
    ref.invalidate(sessionDetailFamily(session.id));
    showStatusMessage(ref, 'description updated');
  } catch (e) {
    showStatusMessage(ref, 'update failed: $e');
  }
}

/// Stateful so the [TextEditingController] is owned by the dialog and
/// disposed when it closes (D-09: the old free function leaked one per open).
class _EditDescriptionDialog extends StatefulWidget {
  const _EditDescriptionDialog({required this.session});

  final Session session;

  @override
  State<_EditDescriptionDialog> createState() => _EditDescriptionDialogState();
}

class _EditDescriptionDialogState extends State<_EditDescriptionDialog> {
  late final TextEditingController _controller;

  @override
  void initState() {
    super.initState();
    _controller = TextEditingController(text: widget.session.description ?? '');
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'edit description',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: TextField(
        controller: _controller,
        autofocus: true,
        style: CyberpunkTypography.bodyMedium,
        decoration: InputDecoration(
          hintText: 'session description',
          hintStyle: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.active.textMuted,
          ),
          filled: true,
          fillColor: CyberpunkColors.black,
          border: OutlineInputBorder(
            borderSide: BorderSide(color: CyberpunkColors.orangeDark),
          ),
        ),
        maxLines: 3,
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('cancel', style: CyberpunkTypography.bodySmall),
        ),
        TextButton(
          onPressed: () => Navigator.of(context).pop(_controller.text.trim()),
          child: Text(
            'save',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      ],
    );
  }
}
