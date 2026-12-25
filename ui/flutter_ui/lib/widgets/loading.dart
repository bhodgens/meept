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
//   * [LoadingOrContent] — the three-state wrapper: first load (bar + centred
//                        spinner), refresh-in-place (content + top bar), and
//                        error (ErrorText + retry). `hasContent: true` means
//                        stale data is on screen, which flips load to overlay.
//
// Theme: palette roles only through the CyberpunkColors forwarding layer —
// zero literal hex (GUI-C3, pinned by test/e2e/gui_accent_law_test.dart).
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../providers/status_message_provider.dart';
import '../theme/colors.dart';
import '../theme/typography.dart';
import 'error_banner.dart' show ErrorText;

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
/// The centre-pane first-load spinner is [LoadingOrContent]'s job; this is
/// the 12-14px companion that fits a text line.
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

/// The three-state fetch surface: first load, refresh-in-place, error.
///
/// Contract (the reason this widget exists — owner ask 2026-12-25):
///   * NO data yet + in flight  → top [LoadBar] + centred [InlineSpinner]
///     (optionally labelled). The surface never renders blank while it works.
///   * Stale data + in flight   → the CONTENT STAYS and a top [LoadBar]
///     overlays it (refresh-in-place — a poll never blanks the pane).
///   * Error + no data          → [ErrorText] with an optional retry control.
///     Never a bare exception string alone, never a frozen pane.
///   * Error + stale data       → the content stays; callers that surface
///     staleness (the overwatch board's stale banner) render their own marker.
class LoadingOrContent extends StatelessWidget {
  const LoadingOrContent({
    super.key,
    required this.isLoading,
    required this.content,
    this.error,
    this.hasContent = false,
    this.onRetry,
    this.loadingLabel,
  });

  /// True while a fetch is in flight.
  final bool isLoading;

  /// The data surface. Rendered whenever [hasContent] is true or nothing is
  /// in flight.
  final Widget content;

  /// Last error message, or null when the last fetch succeeded.
  final String? error;

  /// True when [content] holds renderable (possibly stale) data. Drives the
  /// first-load vs refresh-in-place split.
  final bool hasContent;

  /// Retry callback rendered under the error state.
  final VoidCallback? onRetry;

  /// Optional lowercase label under the first-load spinner.
  final String? loadingLabel;

  @override
  Widget build(BuildContext context) {
    if (isLoading && !hasContent) {
      return Column(
        key: const ValueKey('loading-or-content-loading'),
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const LoadBar(),
          Expanded(
            child: Center(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  const InlineSpinner(size: 22),
                  if (loadingLabel != null) ...[
                    const SizedBox(height: 8),
                    Text(
                      loadingLabel!,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.midGray,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ],
      );
    }

    if (error != null && !hasContent) {
      return Column(
        key: const ValueKey('loading-or-content-error'),
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(child: ErrorText(message: error!)),
          if (onRetry != null)
            Padding(
              padding: const EdgeInsets.only(bottom: 16),
              child: Center(
                child: FilledButton.tonal(
                  onPressed: onRetry,
                  child: const Text(
                    'retry',
                    style: CyberpunkTypography.bodySmall,
                  ),
                ),
              ),
            ),
        ],
      );
    }

    if (isLoading && hasContent) {
      // Refresh-in-place: keep every pixel of the stale pane, mark the top.
      return Stack(
        key: const ValueKey('loading-or-content-refresh'),
        children: [
          content,
          const Positioned(top: 0, left: 0, right: 0, child: LoadBar()),
        ],
      );
    }

    return content;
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
        const InlineSpinner(),
        const SizedBox(width: 6),
        Text(
          label,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.midGray,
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
