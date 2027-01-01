// Shared loading-state pattern (owner ask, 2026-12-25: "the UI must show
// state-change spinners with load bars at appropriate locations").
//
// One vocabulary for every fetch-driven surface, so a surface renders an
// explicit in-flight state instead of freezing or silently blanking, and an
// error instead of a bare exception:
//
//   * [LoadBar]        — thin indeterminate linear bar; the top edge of a
//                        surface that is refreshing IN PLACE (content stays).
//   * [InlineSpinner]  — small spinner for tight areas (drawer notes, rows).
//   * [LoadingNote]    — one-line spinner + label for narrow columns.
//   * [TransientStatusLine] — the visible transient status message channel.
//
// AMENDED 2026-12-28 (issue #501 / FQ-8): the `LoadingOrContent` three-state
// wrapper was DELETED — it had zero production callers (every hit under lib/
// was its own declaration; only test/widgets/loading_test.dart exercised it).
// The gate in test/e2e/gui_legacy_removal_test.dart now requires every class
// exported here to have a real call site under lib/features/.
//
// Theme: palette roles only through the CyberpunkColors forwarding layer —
// zero literal hex (GUI-C3, pinned by test/e2e/gui_accent_law_test.dart).
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../providers/status_message_provider.dart';
import '../theme/colors.dart';
import '../theme/typography.dart';

/// Thin indeterminate load bar for a surface that is refreshing in place.
///
/// Rendered at the TOP edge of a pane (a 2px strip) so the change reads as
/// "updating" rather than "empty": the content underneath never leaves.
class LoadBar extends StatelessWidget {
  const LoadBar({super.key, this.minHeight = 2});

  /// Strip height (2px default — visible without displacing content).
  final double minHeight;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      key: const ValueKey('load-bar'),
      width: double.infinity,
      height: minHeight,
      child: LinearProgressIndicator(
        minHeight: minHeight,
        backgroundColor: CyberpunkColors.midGray.withValues(alpha: 0.35),
        color: CyberpunkColors.orangePrimary,
      ),
    );
  }
}

/// Small spinner for tight inline areas (drawer tabs, list rows, buttons).
///
/// The 12-14px companion that fits a text line; [LoadingNote] pairs it with
/// a label.
class InlineSpinner extends StatelessWidget {
  const InlineSpinner({super.key, this.size = 12, this.color});

  /// Square side in logical pixels.
  final double size;

  /// Stroke colour; defaults to the palette primary.
  final Color? color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      key: const ValueKey('inline-spinner'),
      width: size,
      height: size,
      child: CircularProgressIndicator(
        strokeWidth: 2,
        color: color ?? CyberpunkColors.orangePrimary,
      ),
    );
  }
}

/// A `row` spinner + label for narrow surfaces (drawer tabs, notes).
///
/// The drawer bodies render in a 340px column where a centred pane spinner
/// wastes the whole body; this is the one-line in-flight marker.
class LoadingNote extends StatelessWidget {
  const LoadingNote(this.label, {super.key});

  /// Lowercase label (`loading plans`).
  final String label;

  @override
  Widget build(BuildContext context) {
    return Row(
      key: const ValueKey('loading-note'),
      mainAxisSize: MainAxisSize.min,
      children: [
        // ignore: prefer_const_constructors
        InlineSpinner(),
        const SizedBox(width: 6),
        Text(
          label,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.active.textMuted,
            fontSize: 11,
          ),
        ),
      ],
    );
  }
}

/// Slim inline bar that renders the transient [statusMessageProvider] message.
///
/// The rail shell no longer mounts the legacy StatusBar, so every
/// `showStatusMessage` call was invisible app-wide. Mount this line at the top
/// of a surface whose feedback must be visible (the sessions tab mounts it),
/// and any other surface can adopt the same one-liner without a new channel.
class TransientStatusLine extends ConsumerWidget {
  const TransientStatusLine({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final message = ref.watch(statusMessageProvider);
    if (message == null || message.isEmpty) return const SizedBox.shrink();
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('transient-status-line'),
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
      color: palette.surfaceAlt,
      child: Text(
        message.toLowerCase(),
        key: const ValueKey('transient-status-text'),
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textPrimary,
          fontSize: 11,
        ),
      ),
    );
  }
}
