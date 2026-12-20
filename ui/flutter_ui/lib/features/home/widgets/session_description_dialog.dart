// Edit the active session's description.
//
// Lifted from `features/home/home_screen.dart` (leaf 01-02 of the
// 20261219-gui-rail-shell tree) because the command-palette `edit description`
// pick moved from the legacy top-tab shell into [GuiShell]: the dialog has to
// travel with the handler or the palette loses a user-facing action. The
// legacy screen keeps its own private copy until leaf 01-04 deletes it.
import 'package:flutter/material.dart';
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
) {
  final controller = TextEditingController(text: session.description ?? '');
  return showDialog<void>(
    context: context,
    builder: (dialogContext) => AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'edit description',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: TextField(
        controller: controller,
        autofocus: true,
        style: CyberpunkTypography.bodyMedium,
        decoration: InputDecoration(
          hintText: 'session description',
          hintStyle: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.midGray,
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
          onPressed: () => Navigator.of(dialogContext).pop(),
          child: const Text('cancel', style: CyberpunkTypography.bodySmall),
        ),
        TextButton(
          onPressed: () async {
            final description = controller.text.trim();
            Navigator.of(dialogContext).pop();
            try {
              await ref
                  .read(sdkClientProvider)
                  .updateSessionDescription(session.id, description);
              ref.invalidate(sessionDetailFamily(session.id));
              showStatusMessage(ref, 'description updated');
            } catch (e) {
              showStatusMessage(ref, 'update failed: $e');
            }
          },
          child: Text(
            'save',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      ],
    ),
  );
}
